package syncengine

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"arksync/internal/model"
	"arksync/internal/rommclient"
)

// --- a small, self-contained fake RomM server ------------------------------
//
// This package cannot import internal/rommclient's own test-only fakeRomM
// (it's unexported to that package's _test.go file), so it gets its own
// minimal stand-in here, matching the same confirmed wire shapes
// rommclient itself implements (see rommclient's negotiate.go/roms.go/
// saves.go/session.go — these shapes are a direct copy of those, confirmed
// against docs-work/romm-openapi-reference.json).

type romWire struct {
	ID               int64   `json:"id"`
	Platform         string  `json:"platform_slug"`
	FileName         string  `json:"fs_name"`
	SizeBytes        int64   `json:"fs_size_bytes"`
	MD5Hash          *string `json:"md5_hash"`
	HasMultipleFiles bool    `json:"has_multiple_files"`
}

type platformWireForTest struct {
	ID   int64  `json:"id"`
	Slug string `json:"slug"`
}

type startUploadRespForTest struct {
	UploadID string `json:"upload_id"`
}

type romsListWire struct {
	Items []romWire `json:"items"`
	Total int       `json:"total"`
}

type negotiateDecisionWire struct {
	RomID             int64   `json:"rom_id"`
	Slot              *string `json:"slot"`
	Action            string  `json:"action"`
	SaveID            *int64  `json:"save_id,omitempty"`
	FileName          string  `json:"file_name,omitempty"`
	Reason            string  `json:"reason,omitempty"`
	ServerContentHash *string `json:"server_content_hash,omitempty"`
	ServerUpdatedAt   *string `json:"server_updated_at,omitempty"`
}

type negotiateRespWire struct {
	SessionID  int64                   `json:"session_id"`
	Operations []negotiateDecisionWire `json:"operations"`
}

// strPtr/int64Ptr are small test helpers for building the nullable wire
// fields above.
func strPtr(s string) *string { return &s }
func int64Ptr(n int64) *int64 { return &n }

type fakeServer struct {
	mu sync.Mutex

	token string

	// failAuth, when true, makes every request return 401 from here on —
	// for tests that need a call made mid-run (e.g. ExecuteGames' lazy
	// ListPlatforms fetch) to start failing without rebuilding the client.
	failAuth bool

	// failNegotiate, when true, makes only /api/sync/negotiate return 500 —
	// for tests that need ListROMs to succeed but Negotiate itself to fail
	// (failAuth would fail both, which isn't what those tests want).
	failNegotiate bool

	// failConfirmDownload, when true, makes POST /api/saves/{id}/downloaded
	// return 500 — for tests covering performDownload's "applied
	// successfully but confirming receipt failed" warning path, which needs
	// DownloadSave itself to keep succeeding.
	failConfirmDownload bool

	// deviceRegistrations counts /api/devices calls, and lastDeviceName
	// captures the most recent request's device name — for tests asserting
	// EnsureDevice/WithDeviceName/caching behavior.
	deviceRegistrations int
	lastDeviceName      string

	roms          []romWire
	negotiateResp negotiateRespWire

	// lastNegotiateBody captures the raw JSON body of the most recent
	// /api/sync/negotiate request, so tests can assert on request-side
	// fields (rom_ids, restore_unlisted — COR01.1) that negotiateRespWire
	// has no reason to echo back.
	lastNegotiateBody []byte

	saveContent   map[int64][]byte // save_id -> content served by GET .../content
	downloadDelay map[int64]time.Duration

	uploaded         map[string][]byte // "romID:slot" -> uploaded content
	confirmed        map[int64]bool
	completedSession string

	// romContent backs FetchROMContent (GET /api/roms/{id}/content/{name}),
	// keyed by rom_id.
	romContent map[int64][]byte

	// platforms backs ListPlatforms (GET /api/platforms).
	platforms []platformWireForTest

	// romUploads backs the chunked ROM upload flow, keyed by upload_id — the
	// games-sync (SIN01.3) counterpart to fakeRomM's identically-shaped
	// field in internal/rommclient's own test file (this package can't
	// import that unexported test type, so it gets its own copy, same as
	// every other fake-server shape in this file).
	romUploads      map[string]*fakeROMUpload
	nextROMUploadID int
}

type fakeROMUpload struct {
	platformID  int64
	fileName    string
	totalChunks int
	chunks      map[int][]byte
	completed   bool
	cancelled   bool
}

func newFakeServer(token string) *fakeServer {
	return &fakeServer{
		token:         token,
		saveContent:   map[int64][]byte{},
		downloadDelay: map[int64]time.Duration{},
		uploaded:      map[string][]byte{},
		confirmed:     map[int64]bool{},
		romContent:    map[int64][]byte{},
		romUploads:    map[string]*fakeROMUpload{},
	}
}

func (f *fakeServer) handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/devices", func(w http.ResponseWriter, r *http.Request) {
		if !f.checkAuth(w, r) {
			return
		}
		var body struct {
			Name string `json:"name"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.deviceRegistrations++
		f.lastDeviceName = body.Name
		f.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]string{"device_id": "dev-1"})
	})

	mux.HandleFunc("/api/sync/negotiate", func(w http.ResponseWriter, r *http.Request) {
		if !f.checkAuth(w, r) {
			return
		}
		f.mu.Lock()
		failNegotiate := f.failNegotiate
		f.mu.Unlock()
		if failNegotiate {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.lastNegotiateBody = body
		resp := f.negotiateResp
		if resp.SessionID == 0 {
			resp.SessionID = 1
		}
		f.mu.Unlock()
		writeJSON(w, http.StatusOK, resp)
	})

	mux.HandleFunc("/api/saves", func(w http.ResponseWriter, r *http.Request) {
		if !f.checkAuth(w, r) {
			return
		}
		// Real body is multipart/form-data with a required "saveFile" part
		// (see rommclient.UploadSave) — not a raw octet-stream body.
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		file, _, err := r.FormFile("saveFile")
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer file.Close()
		body, err := io.ReadAll(file)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		key := r.URL.Query().Get("rom_id") + ":" + r.URL.Query().Get("slot")
		f.mu.Lock()
		f.uploaded[key] = body
		f.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	})

	mux.HandleFunc("/api/saves/", func(w http.ResponseWriter, r *http.Request) {
		if !f.checkAuth(w, r) {
			return
		}
		var saveID int64
		var suffix string
		if _, err := fmt.Sscanf(r.URL.Path, "/api/saves/%d/%s", &saveID, &suffix); err != nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch {
		case suffix == "content" && r.Method == http.MethodGet:
			f.mu.Lock()
			content, ok := f.saveContent[saveID]
			delay := f.downloadDelay[saveID]
			f.mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if delay > 0 {
				select {
				case <-time.After(delay):
				case <-r.Context().Done():
					return
				}
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(content)
		case suffix == "downloaded" && r.Method == http.MethodPost:
			f.mu.Lock()
			failConfirm := f.failConfirmDownload
			if !failConfirm {
				f.confirmed[saveID] = true
			}
			f.mu.Unlock()
			if failConfirm {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	mux.HandleFunc("/api/sync/sessions/", func(w http.ResponseWriter, r *http.Request) {
		if !f.checkAuth(w, r) {
			return
		}
		f.mu.Lock()
		f.completedSession = r.URL.Path
		f.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/roms", func(w http.ResponseWriter, r *http.Request) {
		if !f.checkAuth(w, r) {
			return
		}
		offset := 0
		_, _ = fmt.Sscanf(r.URL.Query().Get("offset"), "%d", &offset)
		f.mu.Lock()
		defer f.mu.Unlock()
		if offset >= len(f.roms) {
			writeJSON(w, http.StatusOK, romsListWire{})
			return
		}
		writeJSON(w, http.StatusOK, romsListWire{Items: f.roms[offset:], Total: len(f.roms)})
	})

	mux.HandleFunc("GET /api/roms/{id}/content/{name}", func(w http.ResponseWriter, r *http.Request) {
		if !f.checkAuth(w, r) {
			return
		}
		var romID int64
		_, _ = fmt.Sscanf(r.PathValue("id"), "%d", &romID)
		f.mu.Lock()
		content, ok := f.romContent[romID]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(content)
	})

	mux.HandleFunc("/api/platforms", func(w http.ResponseWriter, r *http.Request) {
		if !f.checkAuth(w, r) {
			return
		}
		f.mu.Lock()
		platforms := f.platforms
		f.mu.Unlock()
		writeJSON(w, http.StatusOK, platforms)
	})

	mux.HandleFunc("POST /api/roms/upload/start", func(w http.ResponseWriter, r *http.Request) {
		if !f.checkAuth(w, r) {
			return
		}
		var platformID int64
		_, _ = fmt.Sscanf(r.Header.Get("x-upload-platform"), "%d", &platformID)
		var totalChunks int
		_, _ = fmt.Sscanf(r.Header.Get("x-upload-total-chunks"), "%d", &totalChunks)
		var body struct {
			Filename *string `json:"filename"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		fileName := r.Header.Get("x-upload-filename")
		if body.Filename != nil {
			fileName = *body.Filename
		}

		f.mu.Lock()
		f.nextROMUploadID++
		uploadID := fmt.Sprintf("up-%d", f.nextROMUploadID)
		f.romUploads[uploadID] = &fakeROMUpload{
			platformID:  platformID,
			fileName:    fileName,
			totalChunks: totalChunks,
			chunks:      map[int][]byte{},
		}
		f.mu.Unlock()
		writeJSON(w, http.StatusCreated, startUploadRespForTest{UploadID: uploadID})
	})

	mux.HandleFunc("PUT /api/roms/upload/{upload_id}", func(w http.ResponseWriter, r *http.Request) {
		if !f.checkAuth(w, r) {
			return
		}
		uploadID := r.PathValue("upload_id")
		var chunkIndex int
		_, _ = fmt.Sscanf(r.Header.Get("x-chunk-index"), "%d", &chunkIndex)
		data, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		up, ok := f.romUploads[uploadID]
		if ok {
			up.chunks[chunkIndex] = data
		}
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{})
	})

	mux.HandleFunc("POST /api/roms/upload/{upload_id}/complete", func(w http.ResponseWriter, r *http.Request) {
		if !f.checkAuth(w, r) {
			return
		}
		uploadID := r.PathValue("upload_id")
		f.mu.Lock()
		up, ok := f.romUploads[uploadID]
		if ok {
			up.completed = true
		}
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{})
	})

	mux.HandleFunc("POST /api/roms/upload/{upload_id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		if !f.checkAuth(w, r) {
			return
		}
		uploadID := r.PathValue("upload_id")
		f.mu.Lock()
		up, ok := f.romUploads[uploadID]
		if ok {
			up.cancelled = true
		}
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	return mux
}

// assembledROMUpload concatenates a completed fakeROMUpload's chunks in
// order, for tests to compare against the original content UploadROM was
// asked to send.
func (f *fakeServer) assembledROMUpload(uploadID string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	up, ok := f.romUploads[uploadID]
	if !ok {
		return nil, false
	}
	var out []byte
	for i := 0; i < up.totalChunks; i++ {
		chunk, ok := up.chunks[i]
		if !ok {
			return nil, false
		}
		out = append(out, chunk...)
	}
	return out, true
}

// soleROMUploadID returns the single upload_id this fakeServer has seen.
func (f *fakeServer) soleROMUploadID() (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.romUploads) != 1 {
		return "", false
	}
	for id := range f.romUploads {
		return id, true
	}
	return "", false
}

func (f *fakeServer) checkAuth(w http.ResponseWriter, r *http.Request) bool {
	f.mu.Lock()
	failAuth := f.failAuth
	f.mu.Unlock()
	if failAuth || r.Header.Get("Authorization") != "Bearer "+f.token {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid token"}`))
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func newTestEngine(t *testing.T, srv *httptest.Server, token, easyromsRoot string, clock func() time.Time) *Engine {
	t.Helper()
	client, err := rommclient.NewClient(srv.URL, token, "", "", rommclient.WithHTTPClient(srv.Client()), rommclient.WithAllowInsecureTransport())
	if err != nil {
		t.Fatalf("rommclient.NewClient: %v", err)
	}
	eng, err := New(client, ScanOptions{EASYROMSRoot: easyromsRoot},
		WithBackupDir(filepath.Join(t.TempDir(), "backups")),
		WithLogDir(filepath.Join(t.TempDir(), "sync-log")),
		WithClock(clock),
	)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return eng
}

// newTestEngineNoServer builds an Engine backed by a throwaway fake RomM
// server that the test never actually talks to — for tests exercising
// purely local filesystem behavior (backups, path resolution, local
// scanning) that still need a non-nil *rommclient.Client to satisfy New's
// required-argument check.
func newTestEngineNoServer(t *testing.T, root string) *Engine {
	t.Helper()
	const token = "unused-token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	t.Cleanup(srv.Close)
	return newTestEngine(t, srv, token, root, time.Now)
}

// newTestEngineWithScanOptions is newTestEngineNoServer's counterpart for
// tests that need a non-default ScanOptions (e.g. RootPartitionImage set)
// — still backed by a throwaway fake RomM server the test never talks to.
func newTestEngineWithScanOptions(t *testing.T, scan ScanOptions) *Engine {
	t.Helper()
	const token = "unused-token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	t.Cleanup(srv.Close)
	client, err := rommclient.NewClient(srv.URL, token, "", "", rommclient.WithHTTPClient(srv.Client()), rommclient.WithAllowInsecureTransport())
	if err != nil {
		t.Fatalf("rommclient.NewClient: %v", err)
	}
	eng, err := New(client, scan,
		WithBackupDir(filepath.Join(t.TempDir(), "backups")),
		WithLogDir(filepath.Join(t.TempDir(), "sync-log")),
		WithClock(time.Now),
	)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return eng
}

func md5hex(b []byte) string {
	sum := md5.Sum(b)
	return hex.EncodeToString(sum[:])
}

func writeFile(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return b
}

// --- tests ------------------------------------------------------------------

func TestBuildAndExecute_HappyPath(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	uploadContent := []byte("upload-me")
	writeFile(t, filepath.Join(root, "snes", "Upload.srm"), uploadContent)

	oldDownloadContent := []byte("old-download-content")
	writeFile(t, filepath.Join(root, "snes", "Download.srm"), oldDownloadContent)

	conflictContent := []byte("conflict-local-content")
	writeFile(t, filepath.Join(root, "snes", "Conflict.srm"), conflictContent)

	// No corresponding ROM for this one: must surface as a skipped,
	// unmatched action rather than vanish.
	writeFile(t, filepath.Join(root, "snes", "NoGame.srm"), []byte("orphan"))

	fake.roms = []romWire{
		{ID: 1, Platform: "snes", FileName: "Upload.zip"},
		{ID: 2, Platform: "snes", FileName: "Download.zip"},
		{ID: 3, Platform: "snes", FileName: "Conflict.zip"},
	}

	newDownloadContent := []byte("new-server-content")
	const downloadSaveID = int64(501)
	fake.saveContent[downloadSaveID] = newDownloadContent

	fake.negotiateResp = negotiateRespWire{
		SessionID: 100,
		Operations: []negotiateDecisionWire{
			{RomID: 1, Slot: strPtr("default"), Action: "upload"},
			{RomID: 2, Slot: strPtr("default"), Action: "download", SaveID: int64Ptr(downloadSaveID), ServerContentHash: strPtr(md5hex(newDownloadContent))},
			{RomID: 3, Slot: strPtr("default"), Action: "conflict", ServerContentHash: strPtr("deadbeef"), ServerUpdatedAt: strPtr(time.Now().Format(time.RFC3339))},
		},
	}

	fixedNow := time.Date(2026, 10, 29, 15, 30, 0, 0, time.UTC)
	eng := newTestEngine(t, srv, token, root, func() time.Time { return fixedNow })

	ctx := context.Background()
	if _, err := eng.EnsureDevice(ctx); err != nil {
		t.Fatalf("EnsureDevice: %v", err)
	}

	br, err := eng.BuildPlan(ctx)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	if br.LogPath == "" {
		t.Fatalf("BuildPlan: expected a session log path")
	}
	if _, err := os.Stat(br.LogPath); err != nil {
		t.Fatalf("BuildPlan: session log not written: %v", err)
	}
	if len(br.Plan.Actions) != 4 {
		t.Fatalf("expected 4 actions, got %d: %+v", len(br.Plan.Actions), br.Plan.Actions)
	}

	var unmatched *model.SyncAction
	for i := range br.Plan.Actions {
		a := &br.Plan.Actions[i]
		if a.Game == "orphan" || (a.LocalSave.MatchKey == "NoGame") {
			unmatched = a
		}
	}
	if unmatched == nil {
		t.Fatalf("expected an unmatched action for NoGame.srm, actions: %+v", br.Plan.Actions)
	}
	if unmatched.Status != model.ActionSkipped || unmatched.Err == "" {
		t.Fatalf("unmatched action should be Skipped with an explanatory Err, got %+v", unmatched)
	}

	if confs := br.Plan.Conflicts(); len(confs) != 1 {
		t.Fatalf("expected 1 pending conflict before Execute, got %d", len(confs))
	}

	execResult, err := eng.Execute(ctx, br.Plan)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if execResult.Succeeded != 2 || execResult.Skipped != 2 || execResult.Failed != 0 {
		t.Fatalf("unexpected result counts: %+v", execResult)
	}
	if execResult.LogPath == "" {
		t.Fatalf("Execute: expected a session log path")
	}

	// Upload: server should have received the exact original bytes.
	fake.mu.Lock()
	got, ok := fake.uploaded["1:default"]
	fake.mu.Unlock()
	if !ok || string(got) != string(uploadContent) {
		t.Fatalf("upload: server received %q, want %q (ok=%v)", got, uploadContent, ok)
	}

	// Download: local file now has the server's content, and the old
	// content was backed up first.
	if got := readFile(t, filepath.Join(root, "snes", "Download.srm")); string(got) != string(newDownloadContent) {
		t.Fatalf("download: local file = %q, want %q", got, newDownloadContent)
	}
	expectedBackup := BackupPathFor(root, eng.backupDir, filepath.Join(root, "snes", "Download.srm"), fixedNow)
	if got := readFile(t, expectedBackup); string(got) != string(oldDownloadContent) {
		t.Fatalf("backup: %s = %q, want %q", expectedBackup, got, oldDownloadContent)
	}
	fake.mu.Lock()
	confirmed := fake.confirmed[downloadSaveID]
	fake.mu.Unlock()
	if !confirmed {
		t.Fatalf("ConfirmDownload was not called for the successful download")
	}

	// Conflict: never touched, local file unchanged, still pending
	// resolution so internal/conflict can find it later.
	if got := readFile(t, filepath.Join(root, "snes", "Conflict.srm")); string(got) != string(conflictContent) {
		t.Fatalf("conflict: local file changed, got %q want %q", got, conflictContent)
	}
	var conflictAction *model.SyncAction
	for i := range br.Plan.Actions {
		if br.Plan.Actions[i].Decision == model.DecisionConflict {
			conflictAction = &br.Plan.Actions[i]
		}
	}
	if conflictAction == nil {
		t.Fatalf("expected a conflict action to still be present after Execute")
	}
	if conflictAction.Status != model.ActionSkipped {
		t.Fatalf("conflict action status = %v, want ActionSkipped", conflictAction.Status)
	}
	if conflictAction.Conflict == nil || conflictAction.Conflict.Resolution != model.ResolutionPending {
		t.Fatalf("conflict action's Conflict should remain ResolutionPending after Execute, got %+v", conflictAction.Conflict)
	}
	if confs := br.Plan.Conflicts(); len(confs) != 1 {
		t.Fatalf("expected the conflict to still be reported by Conflicts() after Execute, got %d", len(confs))
	}
}

// TestBuildPlan_SendsRomIDsAndRestoreUnlisted is COR01.1's regression test at
// the syncengine level (client_test.go's TestNegotiate_SendsRomIDsAndRestoreUnlisted
// covers the same fix one layer down, at the wire-encoding level): BuildPlan
// must actually pass every matched RomID and RestoreUnlisted=true into
// Negotiate, not just the rommclient.Client plumbing being capable of it.
func TestBuildPlan_SendsRomIDsAndRestoreUnlisted(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "snes", "Game.srm"), []byte("content"))
	fake.roms = []romWire{{ID: 1, Platform: "snes", FileName: "Game.zip"}}
	fake.negotiateResp = negotiateRespWire{SessionID: 1}

	eng := newTestEngine(t, srv, token, root, time.Now)
	ctx := context.Background()
	if _, err := eng.EnsureDevice(ctx); err != nil {
		t.Fatalf("EnsureDevice: %v", err)
	}
	if _, err := eng.BuildPlan(ctx); err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}

	fake.mu.Lock()
	body := fake.lastNegotiateBody
	fake.mu.Unlock()
	if body == nil {
		t.Fatalf("expected a negotiate request to have been sent")
	}
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("decoding negotiate request body: %v", err)
	}
	romIDs, _ := decoded["rom_ids"].([]any)
	if len(romIDs) != 1 || romIDs[0].(float64) != 1 {
		t.Errorf("expected rom_ids = [1], got %v", decoded["rom_ids"])
	}
	if restoreUnlisted, _ := decoded["restore_unlisted"].(bool); !restoreUnlisted {
		t.Errorf("expected restore_unlisted = true, got %v", decoded["restore_unlisted"])
	}
}

// TestBuildPlan_RestoreUnlisted_SurfacesRemoteOnlySaveAsSkippedAction is
// COR01.1's other regression test: a save that exists on RomM but has no
// local file at all (the card was just flashed, or the game was only ever
// played on another device) must show up in the plan as its own visible
// action, not be silently discarded the way it was before this fix (an
// internal-only BuildResult.Warnings entry the CLI/TUI never rendered).
// Downloading it to a brand-new local path isn't implemented yet (see
// plan.go's comment on why), so it's Status == ActionSkipped — but it must
// be visible, which is the actual bug being fixed here.
func TestBuildPlan_RestoreUnlisted_SurfacesRemoteOnlySaveAsSkippedAction(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	// No local save file at all for this ROM — the scenario restore_unlisted
	// exists to cover.
	fake.roms = []romWire{{ID: 42, Platform: "snes", FileName: "OnlyOnServer.zip"}}
	fake.negotiateResp = negotiateRespWire{
		SessionID: 1,
		Operations: []negotiateDecisionWire{
			{RomID: 42, Slot: strPtr("default"), Action: "download", SaveID: int64Ptr(999), ServerContentHash: strPtr("deadbeef")},
		},
	}

	eng := newTestEngine(t, srv, token, root, time.Now)
	ctx := context.Background()
	if _, err := eng.EnsureDevice(ctx); err != nil {
		t.Fatalf("EnsureDevice: %v", err)
	}
	br, err := eng.BuildPlan(ctx)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}

	if len(br.Plan.Actions) != 1 {
		t.Fatalf("expected 1 action for the remote-only save, got %d: %+v", len(br.Plan.Actions), br.Plan.Actions)
	}
	a := br.Plan.Actions[0]
	if a.RomID != 42 || a.Decision != model.DecisionDownload {
		t.Fatalf("unexpected action: %+v", a)
	}
	if a.Status != model.ActionSkipped || a.Err == "" {
		t.Fatalf("expected the remote-only save to be a visible Skipped action with an explanatory Err, got %+v", a)
	}
	if a.Game != "OnlyOnServer.zip" {
		t.Errorf("Game = %q, want the RomM-reported file name", a.Game)
	}
}

// TestBuildPlan_RestoreUnlisted_DownloadsWhenROMAlreadyLocal is COR01.1's
// follow-up regression test (2026-10-31, user report: "RomM has saves Ark
// doesn't, and sync doesn't bring them down" persisted even after the first
// COR01.1 fix). The common, actionable case for a RestoreUnlisted-only
// decision is the ROM is already on the card (the user has played it) but
// no local save exists yet (deleted, or never produced one) — this must
// become a real, executable download next to the ROM, not just a visible
// skip.
func TestBuildPlan_RestoreUnlisted_DownloadsWhenROMAlreadyLocal(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	// The ROM is already on the card; no save file sits next to it.
	writeFile(t, filepath.Join(root, "snes", "Game.zip"), []byte("rom-bytes"))
	fake.roms = []romWire{{ID: 77, Platform: "snes", FileName: "Game.zip"}}

	remoteContent := []byte("restored-save-content")
	const remoteSaveID = int64(555)
	fake.saveContent[remoteSaveID] = remoteContent
	fake.negotiateResp = negotiateRespWire{
		SessionID: 1,
		Operations: []negotiateDecisionWire{
			{
				RomID:             77,
				Slot:              strPtr("default"),
				Action:            "download",
				FileName:          "Game.srm",
				SaveID:            int64Ptr(remoteSaveID),
				ServerContentHash: strPtr(md5hex(remoteContent)),
			},
		},
	}

	eng := newTestEngine(t, srv, token, root, time.Now)
	ctx := context.Background()
	if _, err := eng.EnsureDevice(ctx); err != nil {
		t.Fatalf("EnsureDevice: %v", err)
	}
	br, err := eng.BuildPlan(ctx)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	if len(br.Plan.Actions) != 1 {
		t.Fatalf("expected 1 action, got %d: %+v", len(br.Plan.Actions), br.Plan.Actions)
	}
	a := br.Plan.Actions[0]
	wantPath := filepath.Join(root, "snes", "Game.srm")
	if a.Decision != model.DecisionDownload || a.Status != model.ActionPending {
		t.Fatalf("expected a pending download action, got %+v", a)
	}
	if len(a.LocalSave.Paths) != 1 || a.LocalSave.Paths[0] != wantPath {
		t.Fatalf("LocalSave.Paths = %v, want [%q] (next to the local ROM, same basename)", a.LocalSave.Paths, wantPath)
	}
	if a.LocalSave.Convention != model.ConventionRetroArchFlat {
		t.Fatalf("LocalSave.Convention = %v, want ConventionRetroArchFlat", a.LocalSave.Convention)
	}

	result, err := eng.Execute(ctx, br.Plan)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.Succeeded != 1 || result.Failed != 0 {
		t.Fatalf("unexpected result: %+v", result)
	}
	if got := readFile(t, wantPath); string(got) != string(remoteContent) {
		t.Fatalf("restored save content = %q, want %q", got, remoteContent)
	}
}

// TestBuildPlan_RestoreUnlisted_IgnoresNonDefaultSlotDownload is the real
// bug found against an actual RomM server: a ROM can have decisions for
// MORE THAN ONE slot (e.g. RomM's own "autosave" example slot, alongside
// this package's "default" slot that every scanner actually produces).
// resolveRestoreDestination used to resolve a destination for ANY slot,
// which meant both decisions pointed at the exact same local .srm path
// (ConventionRetroArchFlat has no slot in its filename) — whichever
// executed second silently clobbered whatever the first one (or the user's
// own newer local save) had just written. Only "default" may be restored;
// any other slot must fall back to the honest "not supported" skip instead
// of guessing a colliding destination.
func TestBuildPlan_RestoreUnlisted_IgnoresNonDefaultSlotDownload(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "gba", "Game.gba"), []byte("rom-bytes"))
	// No local .srm: both slots are "RestoreUnlisted" candidates.
	fake.roms = []romWire{{ID: 1, Platform: "gba", FileName: "Game.gba"}}

	staleContent := []byte("stale-autosave-content")
	const staleSaveID = int64(3)
	fake.saveContent[staleSaveID] = staleContent
	fake.negotiateResp = negotiateRespWire{
		SessionID: 1,
		Operations: []negotiateDecisionWire{
			{
				RomID:  1,
				Slot:   strPtr("default"),
				Action: "delete", // the real save slot has nothing to offer right now
			},
			{
				RomID:             1,
				Slot:              strPtr("autosave"),
				Action:            "download",
				FileName:          "Game.srm",
				SaveID:            int64Ptr(staleSaveID),
				ServerContentHash: strPtr(md5hex(staleContent)),
			},
		},
	}

	eng := newTestEngine(t, srv, token, root, time.Now)
	ctx := context.Background()
	if _, err := eng.EnsureDevice(ctx); err != nil {
		t.Fatalf("EnsureDevice: %v", err)
	}
	br, err := eng.BuildPlan(ctx)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}

	wantPath := filepath.Join(root, "gba", "Game.srm")
	for _, a := range br.Plan.Actions {
		if a.RomID != 1 {
			continue
		}
		if a.Slot == "autosave" {
			if len(a.LocalSave.Paths) == 1 && a.LocalSave.Paths[0] == wantPath {
				t.Fatalf("the autosave-slot decision must not resolve to the real save's path %q — this is the slot-collision bug: %+v", wantPath, a)
			}
			if a.Status != model.ActionSkipped {
				t.Fatalf("expected the autosave-slot decision to be skipped (not restorable, no colliding guess), got %+v", a)
			}
		}
	}

	// Executing the plan must never write wantPath at all — nothing should
	// have touched the (nonexistent) local save.
	if _, err := eng.Execute(ctx, br.Plan); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if _, statErr := os.Stat(wantPath); statErr == nil {
		t.Fatalf("%s must not have been created by the stale autosave-slot decision", wantPath)
	}
}

// TestBuildPlan_RestoreUnlisted_DownloadsOverZeroByteLocalSave is the same
// scenario as DownloadsWhenROMAlreadyLocal, except the local .srm already
// exists but is 0 bytes — the real-world shape of the bug found against an
// actual card (RetroArch creates the save file on load, before anything is
// actually written to it; arksync then round-tripped that empty file
// through RomM as if it were real save data, verifying clean because an
// empty file's MD5 matches itself on both legs). hashFileInfo now rejects
// 0-byte files during scanning, so BuildPlan must see "no local save" here
// exactly as it would if the file didn't exist at all, and restore RomM's
// real content over it rather than treating the 0-byte file as the save to
// keep.
func TestBuildPlan_RestoreUnlisted_DownloadsOverZeroByteLocalSave(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "gba", "Game.gba"), []byte("rom-bytes"))
	writeFile(t, filepath.Join(root, "gba", "Game.srm"), nil) // 0-byte placeholder, not a real save
	fake.roms = []romWire{{ID: 77, Platform: "gba", FileName: "Game.gba"}}

	remoteContent := []byte("the-real-128kb-save-content")
	const remoteSaveID = int64(555)
	fake.saveContent[remoteSaveID] = remoteContent
	fake.negotiateResp = negotiateRespWire{
		SessionID: 1,
		Operations: []negotiateDecisionWire{
			{
				RomID:             77,
				Slot:              strPtr("default"),
				Action:            "download",
				FileName:          "Game.srm",
				SaveID:            int64Ptr(remoteSaveID),
				ServerContentHash: strPtr(md5hex(remoteContent)),
			},
		},
	}

	eng := newTestEngine(t, srv, token, root, time.Now)
	ctx := context.Background()
	if _, err := eng.EnsureDevice(ctx); err != nil {
		t.Fatalf("EnsureDevice: %v", err)
	}
	br, err := eng.BuildPlan(ctx)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	if len(br.Plan.Actions) != 1 {
		t.Fatalf("expected 1 action, got %d: %+v", len(br.Plan.Actions), br.Plan.Actions)
	}
	a := br.Plan.Actions[0]
	wantPath := filepath.Join(root, "gba", "Game.srm")
	if a.Decision != model.DecisionDownload || a.Status != model.ActionPending {
		t.Fatalf("expected a pending download action (the 0-byte local file must not count as a real save), got %+v", a)
	}

	result, err := eng.Execute(ctx, br.Plan)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.Succeeded != 1 || result.Failed != 0 {
		t.Fatalf("unexpected result: %+v", result)
	}
	if got := readFile(t, wantPath); string(got) != string(remoteContent) {
		t.Fatalf("restored save content = %q, want %q (real RomM content must win over the 0-byte placeholder)", got, remoteContent)
	}
}

// TestBuildPlan_RestoreUnlisted_SkipsWhenConventionIsNotRetroArchFlat
// confirms the documented scope boundary: a platform whose folder uses any
// convention other than exactly ConventionRetroArchFlat (DraStic's backup/
// subfolder, PPSSPP's virtual tree, arcade's nvram/hi subfolders, ...) still
// falls back to the honest "not supported yet" skip, even when the ROM is
// present locally — resolveRestoreDestination must not guess a destination
// for a convention it doesn't understand.
func TestBuildPlan_RestoreUnlisted_SkipsWhenConventionIsNotRetroArchFlat(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	// "nds" (DraStic) uses ConventionDraStic, not ConventionRetroArchFlat.
	writeFile(t, filepath.Join(root, "nds", "Game.nds"), []byte("rom-bytes"))
	fake.roms = []romWire{{ID: 88, Platform: "nds", FileName: "Game.nds"}}
	fake.negotiateResp = negotiateRespWire{
		SessionID: 1,
		Operations: []negotiateDecisionWire{
			{RomID: 88, Slot: strPtr("default"), Action: "download", FileName: "Game.dsv", SaveID: int64Ptr(1), ServerContentHash: strPtr("deadbeef")},
		},
	}

	eng := newTestEngine(t, srv, token, root, time.Now)
	ctx := context.Background()
	if _, err := eng.EnsureDevice(ctx); err != nil {
		t.Fatalf("EnsureDevice: %v", err)
	}
	br, err := eng.BuildPlan(ctx)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	if len(br.Plan.Actions) != 1 {
		t.Fatalf("expected 1 action, got %d: %+v", len(br.Plan.Actions), br.Plan.Actions)
	}
	a := br.Plan.Actions[0]
	if a.Status != model.ActionSkipped || a.Err == "" {
		t.Fatalf("expected the DraStic-convention case to stay an honest skip, got %+v", a)
	}
}

// TestBuildPlan_RestoreUnlisted_FindsLocalROMViaLooseMatch is COR01.1's
// second follow-up regression test (2026-10-31, found by a real --dry-run
// run against a real card/server): the local-ROM lookup inside
// resolveRestoreDestination used to be a hand-rolled exact (platform,
// matchKey) map, built independently of mapping.Matcher — so it missed
// exactly the cases mapping.Matcher's own loose (region-tag-stripped,
// case-folded) fallback exists to absorb. On a real card, RomM's reported
// fs_name for a ROM is not always byte-for-byte identical to the on-disk
// filename (different casing, an extra revision tag, stray whitespace);
// mapping.Matcher.Match already tries loose as a fallback and succeeds
// (confirmed independently by BuildGamePlan's "Games:" dry-run section
// showing the game as a correct no_op match) — but the save-restore path's
// own separate exact-only index did not, so it fell back to the inert skip
// instead of downloading. Local ROM on disk: "game.zip" (lowercase);
// RomM reports "Game.zip" (capitalized) for the same rom_id — same
// mismatch class as scenario B from the external --dry-run investigation.
func TestBuildPlan_RestoreUnlisted_FindsLocalROMViaLooseMatch(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	// Local ROM filename's casing deliberately differs from what RomM
	// reports below ("Game.zip") — exact-string matching must not be
	// required for this to resolve, the same way mapping.Matcher doesn't
	// require it.
	writeFile(t, filepath.Join(root, "snes", "game.zip"), []byte("rom-bytes"))
	fake.roms = []romWire{{ID: 99, Platform: "snes", FileName: "Game.zip"}}

	remoteContent := []byte("restored-save-content")
	const remoteSaveID = int64(777)
	fake.saveContent[remoteSaveID] = remoteContent
	fake.negotiateResp = negotiateRespWire{
		SessionID: 1,
		Operations: []negotiateDecisionWire{
			{
				RomID:             99,
				Slot:              strPtr("default"),
				Action:            "download",
				FileName:          "Game.srm",
				SaveID:            int64Ptr(remoteSaveID),
				ServerContentHash: strPtr(md5hex(remoteContent)),
			},
		},
	}

	eng := newTestEngine(t, srv, token, root, time.Now)
	ctx := context.Background()
	if _, err := eng.EnsureDevice(ctx); err != nil {
		t.Fatalf("EnsureDevice: %v", err)
	}
	br, err := eng.BuildPlan(ctx)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	if len(br.Plan.Actions) != 1 {
		t.Fatalf("expected 1 action, got %d: %+v", len(br.Plan.Actions), br.Plan.Actions)
	}
	a := br.Plan.Actions[0]
	wantPath := filepath.Join(root, "snes", "game.srm") // local ROM's own basename, "game" not "Game"
	if a.Decision != model.DecisionDownload || a.Status != model.ActionPending {
		t.Fatalf("expected a pending download action despite the casing mismatch, got %+v", a)
	}
	if len(a.LocalSave.Paths) != 1 || a.LocalSave.Paths[0] != wantPath {
		t.Fatalf("LocalSave.Paths = %v, want [%q]", a.LocalSave.Paths, wantPath)
	}

	result, err := eng.Execute(ctx, br.Plan)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.Succeeded != 1 || result.Failed != 0 {
		t.Fatalf("unexpected result: %+v", result)
	}
	if got := readFile(t, wantPath); string(got) != string(remoteContent) {
		t.Fatalf("restored save content = %q, want %q", got, remoteContent)
	}
}

func TestExecuteWithProgress_CallbackPerAction(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "snes", "Upload.srm"), []byte("upload-me"))

	fake.roms = []romWire{{ID: 1, Platform: "snes", FileName: "Upload.zip"}}
	fake.negotiateResp = negotiateRespWire{
		Operations: []negotiateDecisionWire{
			{RomID: 1, Slot: strPtr("default"), Action: "upload"},
		},
	}

	eng := newTestEngine(t, srv, token, root, time.Now)
	ctx := context.Background()
	if _, err := eng.EnsureDevice(ctx); err != nil {
		t.Fatalf("EnsureDevice: %v", err)
	}
	br, err := eng.BuildPlan(ctx)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	if len(br.Plan.Actions) != 1 {
		t.Fatalf("expected 1 action, got %d", len(br.Plan.Actions))
	}

	var seen []model.SyncAction
	result, err := eng.ExecuteWithProgress(ctx, br.Plan, func(a *model.SyncAction) {
		// Copy, not the pointer: a progress callback that kept the pointer
		// around instead of copying would be reading/racing with Execute's
		// own in-place mutation of the next action — this is exactly the
		// contract ProgressFunc's doc comment asks callers to honor.
		seen = append(seen, *a)
	})
	if err != nil {
		t.Fatalf("ExecuteWithProgress: %v", err)
	}
	if len(seen) != 1 {
		t.Fatalf("expected 1 progress callback, got %d", len(seen))
	}
	if seen[0].Status != model.ActionSucceeded {
		t.Fatalf("progress callback's action status = %v, want ActionSucceeded", seen[0].Status)
	}
	if seen[0].Status != br.Plan.Actions[0].Status || result.Succeeded != 1 {
		t.Fatalf("ExecuteWithProgress result/plan mismatch: result=%+v plan action=%+v", result, br.Plan.Actions[0])
	}

	// Execute (no callback) must behave identically — same call, nil
	// onProgress, proven here instead of only by existing passing tests
	// that happen to call Execute instead.
	br2, err := eng.BuildPlan(ctx)
	if err != nil {
		t.Fatalf("BuildPlan (2nd): %v", err)
	}
	result2, err := eng.Execute(ctx, br2.Plan)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result2.Succeeded != result.Succeeded {
		t.Fatalf("Execute vs ExecuteWithProgress(nil) diverged: %+v vs %+v", result2, result)
	}
}

func TestExecute_CorruptedDownloadRejected(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	original := []byte("ORIGINAL-CONTENT")
	destPath := filepath.Join(root, "snes", "Game.srm")
	writeFile(t, destPath, original)

	fake.roms = []romWire{{ID: 1, Platform: "snes", FileName: "Game.zip"}}

	const saveID = int64(601)
	// Server claims one hash in the negotiate decision but actually serves
	// different bytes — simulating transfer corruption or a lying server
	// (SECURITY.md section 5 is written directly against this).
	claimedHash := md5hex([]byte("EXPECTED-CONTENT"))
	fake.saveContent[saveID] = []byte("TAMPERED-CONTENT")

	fake.negotiateResp = negotiateRespWire{
		Operations: []negotiateDecisionWire{
			{RomID: 1, Slot: strPtr("default"), Action: "download", SaveID: int64Ptr(saveID), ServerContentHash: strPtr(claimedHash)},
		},
	}

	eng := newTestEngine(t, srv, token, root, time.Now)
	ctx := context.Background()
	if _, err := eng.EnsureDevice(ctx); err != nil {
		t.Fatalf("EnsureDevice: %v", err)
	}
	br, err := eng.BuildPlan(ctx)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	if len(br.Plan.Actions) != 1 {
		t.Fatalf("expected 1 action, got %d", len(br.Plan.Actions))
	}

	result, err := eng.Execute(ctx, br.Plan)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.Failed != 1 || result.Succeeded != 0 {
		t.Fatalf("expected the download to fail, got %+v", result)
	}
	action := &br.Plan.Actions[0]
	if action.Status != model.ActionFailed {
		t.Fatalf("action status = %v, want ActionFailed", action.Status)
	}

	// Most important assertion: local content must be byte-for-byte
	// unchanged — the corrupted/mismatched content must never be applied.
	if got := readFile(t, destPath); string(got) != string(original) {
		t.Fatalf("local file was modified despite hash mismatch: got %q, want %q", got, original)
	}

	fake.mu.Lock()
	confirmed := fake.confirmed[saveID]
	fake.mu.Unlock()
	if confirmed {
		t.Fatalf("ConfirmDownload must not be called when content verification fails")
	}
}

func TestExecute_CancellationMidRun_NoPartialFile(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	oldContent := []byte("OLD-CONTENT")
	zzzPath := filepath.Join(root, "snes", "ZZZ.srm")
	writeFile(t, zzzPath, oldContent)
	writeFile(t, filepath.Join(root, "snes", "AAA.srm"), []byte("aaa-content"))

	fake.roms = []romWire{
		{ID: 1, Platform: "snes", FileName: "AAA.zip"},
		{ID: 2, Platform: "snes", FileName: "ZZZ.zip"},
	}

	const slowSaveID = int64(701)
	fake.saveContent[slowSaveID] = []byte("NEW-CONTENT-NEVER-APPLIED")
	// Long enough that a short context deadline will fire mid-transfer.
	fake.downloadDelay[slowSaveID] = 300 * time.Millisecond

	fake.negotiateResp = negotiateRespWire{
		Operations: []negotiateDecisionWire{
			// Sorted "AAA" before "ZZZ" by BuildPlan, and no_op completes
			// instantly (no network call), so it's guaranteed to finish
			// before the short deadline below fires.
			{RomID: 1, Slot: strPtr("default"), Action: "no_op"},
			{RomID: 2, Slot: strPtr("default"), Action: "download", SaveID: int64Ptr(slowSaveID), ServerContentHash: strPtr(md5hex([]byte("NEW-CONTENT-NEVER-APPLIED")))},
		},
	}

	eng := newTestEngine(t, srv, token, root, time.Now)
	bgCtx := context.Background()
	if _, err := eng.EnsureDevice(bgCtx); err != nil {
		t.Fatalf("EnsureDevice: %v", err)
	}
	br, err := eng.BuildPlan(bgCtx)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	if len(br.Plan.Actions) != 2 {
		t.Fatalf("expected 2 actions, got %d", len(br.Plan.Actions))
	}

	ctx, cancel := context.WithTimeout(bgCtx, 50*time.Millisecond)
	defer cancel()

	result, err := eng.Execute(ctx, br.Plan)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	var aaa, zzz *model.SyncAction
	for i := range br.Plan.Actions {
		switch br.Plan.Actions[i].RomID {
		case 1:
			aaa = &br.Plan.Actions[i]
		case 2:
			zzz = &br.Plan.Actions[i]
		}
	}
	if aaa.Status != model.ActionSucceeded {
		t.Fatalf("AAA (no_op) should have completed before cancellation, got status %v", aaa.Status)
	}
	if zzz.Status == model.ActionSucceeded {
		t.Fatalf("ZZZ (download) must not be marked succeeded when cancelled mid-transfer")
	}
	if result.Succeeded != 1 {
		t.Fatalf("expected exactly 1 succeeded action, got %+v", result)
	}

	// The local file must be byte-for-byte unchanged — no partial write in
	// place of the good original.
	if got := readFile(t, zzzPath); string(got) != string(oldContent) {
		t.Fatalf("ZZZ.srm was modified despite cancellation: got %q, want %q", got, oldContent)
	}

	// No leftover temp file in the directory.
	entries, err := os.ReadDir(filepath.Join(root, "snes"))
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, e := range entries {
		if len(e.Name()) >= len(".arksync-tmp-") && e.Name()[:len(".arksync-tmp-")] == ".arksync-tmp-" {
			t.Fatalf("leftover temp file after cancellation: %s", e.Name())
		}
	}
}
