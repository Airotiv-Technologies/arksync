package rommclient

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"arksync/internal/model"
)

// fakeRomM is a minimal, in-memory stand-in for a RomM server implementing
// just enough of the real Device Sync Protocol (confirmed wire shapes, per
// docs-work/romm-openapi-reference.json and docs-work/DOC-SYN01.md section
// 10) to exercise every Client method. It never talks to a real RomM
// instance.
type fakeRomM struct {
	mu sync.Mutex

	token         string
	devices       map[string]bool
	saves         map[int64][]byte // save_id -> content
	nextSaveID    int64
	uploadedSaves map[string][]byte // "romID:slot" -> content extracted from the "saveFile" multipart part

	// lastUploadContentType captures the Content-Type header of the most
	// recent /api/saves POST, so tests can assert it was multipart/form-data
	// with a boundary, not application/octet-stream.
	lastUploadContentType string

	// negotiateResp lets each test control what Negotiate returns.
	negotiateResp negotiateResponseWire

	// failAuth, when true, makes every request return 401.
	failAuth bool

	// romsPages lets each test control what ListROMs pages back, keyed by
	// offset. A missing offset returns an empty page.
	romsPages map[int]listROMsResponseWire

	// confirmDownloadBodies records the decoded JSON body of every
	// /api/saves/{id}/downloaded POST, keyed by save_id, so tests can assert
	// on the real wire shape (device_id + content_hash) being sent.
	confirmDownloadBodies map[int64]confirmDownloadRequestWire

	// completeSessionPath/completeSessionBody record the most recent
	// /api/sync/sessions/{session_id}/complete call, so tests can assert
	// session_id was sent as a path parameter and the body carried the real
	// operations_completed/operations_failed shape.
	completeSessionPath string
	completeSessionBody syncCompletePayloadWire

	// platforms backs ListPlatforms (GET /api/platforms).
	platforms []platformWire

	// currentUser backs CurrentUser (GET /api/users/me); currentUserErr, if
	// set, makes that endpoint return 403 instead (an auth-scope failure,
	// not a wrong-token one — checkAuth already covers the wrong-token
	// case).
	currentUser    userWire
	currentUserErr bool

	// users backs ListUsers (GET /api/users); usersErr, if set, makes that
	// endpoint return 403 — the "this token lacks users.read" case
	// ListUsers's callers treat as best-effort, not fatal.
	users    []userWire
	usersErr bool

	// uploads backs the chunked ROM upload flow (POST
	// /api/roms/upload/start, PUT .../{id}, POST .../{id}/complete,
	// POST .../{id}/cancel), keyed by upload_id.
	uploads      map[string]*fakeUpload
	nextUploadID int
}

// fakeUpload is one in-progress or finished chunked ROM upload session,
// as tracked by fakeRomM — enough state for tests to assert on the request
// headers StartROMUpload sent, the assembled content UploadROM streamed
// chunk-by-chunk, and whether Complete/Cancel was ultimately called.
type fakeUpload struct {
	platformID  int64
	fileName    string // from the JSON body's "filename", not the header
	totalSize   int64
	totalChunks int
	chunks      map[int][]byte
	completed   bool
	cancelled   bool
}

func newFakeRomM(token string) *fakeRomM {
	return &fakeRomM{
		token:                 token,
		devices:               map[string]bool{},
		saves:                 map[int64][]byte{},
		uploadedSaves:         map[string][]byte{},
		nextSaveID:            100,
		confirmDownloadBodies: map[int64]confirmDownloadRequestWire{},
		uploads:               map[string]*fakeUpload{},
	}
}

func strPtr(s string) *string { return &s }

func (f *fakeRomM) handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/devices", func(w http.ResponseWriter, r *http.Request) {
		if !f.checkAuth(w, r) {
			return
		}
		var req registerDeviceRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		deviceID := "dev-1"
		f.devices[deviceID] = true
		f.mu.Unlock()
		writeJSON(w, http.StatusOK, registerDeviceResponse{DeviceID: deviceID})
	})

	mux.HandleFunc("/api/sync/negotiate", func(w http.ResponseWriter, r *http.Request) {
		if !f.checkAuth(w, r) {
			return
		}
		var req negotiateRequestWire
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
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
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		f.mu.Lock()
		f.lastUploadContentType = r.Header.Get("Content-Type")
		f.mu.Unlock()

		if err := r.ParseMultipartForm(32 << 20); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("not multipart: " + err.Error()))
			return
		}
		file, _, err := r.FormFile("saveFile")
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("missing saveFile part: " + err.Error()))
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
		f.uploadedSaves[key] = body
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
			content, ok := f.saves[saveID]
			f.mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(content)
		case suffix == "downloaded" && r.Method == http.MethodPost:
			var body confirmDownloadRequestWire
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.mu.Lock()
			f.confirmDownloadBodies[saveID] = body
			f.mu.Unlock()
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	mux.HandleFunc("/api/sync/sessions/", func(w http.ResponseWriter, r *http.Request) {
		if !f.checkAuth(w, r) {
			return
		}
		var body syncCompletePayloadWire
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.completeSessionPath = r.URL.Path
		f.completeSessionBody = body
		f.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"session": map[string]any{}})
	})

	mux.HandleFunc("/api/roms", func(w http.ResponseWriter, r *http.Request) {
		if !f.checkAuth(w, r) {
			return
		}
		var offset int
		_, _ = fmt.Sscanf(r.URL.Query().Get("offset"), "%d", &offset)
		f.mu.Lock()
		page, ok := f.romsPages[offset]
		f.mu.Unlock()
		if !ok {
			page = listROMsResponseWire{Items: nil}
		}
		writeJSON(w, http.StatusOK, page)
	})

	mux.HandleFunc("/api/roms/", func(w http.ResponseWriter, r *http.Request) {
		if !f.checkAuth(w, r) {
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("fake-rom-bytes"))
	})

	mux.HandleFunc("POST /api/roms/upload/start", func(w http.ResponseWriter, r *http.Request) {
		if !f.checkAuth(w, r) {
			return
		}
		var platformID int64
		_, _ = fmt.Sscanf(r.Header.Get("x-upload-platform"), "%d", &platformID)
		var totalSize int64
		_, _ = fmt.Sscanf(r.Header.Get("x-upload-total-size"), "%d", &totalSize)
		var totalChunks int
		_, _ = fmt.Sscanf(r.Header.Get("x-upload-total-chunks"), "%d", &totalChunks)

		var body uploadTargetPayloadWire
		_ = json.NewDecoder(r.Body).Decode(&body)
		fileName := r.Header.Get("x-upload-filename")
		if body.Filename != nil {
			fileName = *body.Filename
		}

		f.mu.Lock()
		f.nextUploadID++
		uploadID := fmt.Sprintf("up-%d", f.nextUploadID)
		f.uploads[uploadID] = &fakeUpload{
			platformID:  platformID,
			fileName:    fileName,
			totalSize:   totalSize,
			totalChunks: totalChunks,
			chunks:      map[int][]byte{},
		}
		f.mu.Unlock()

		writeJSON(w, http.StatusCreated, startUploadResponseWire{UploadID: uploadID})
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
		up, ok := f.uploads[uploadID]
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
		up, ok := f.uploads[uploadID]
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
		up, ok := f.uploads[uploadID]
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

	mux.HandleFunc("/api/platforms", func(w http.ResponseWriter, r *http.Request) {
		if !f.checkAuth(w, r) {
			return
		}
		f.mu.Lock()
		platforms := f.platforms
		f.mu.Unlock()
		writeJSON(w, http.StatusOK, platforms)
	})

	mux.HandleFunc("/api/users/me", func(w http.ResponseWriter, r *http.Request) {
		if !f.checkAuth(w, r) {
			return
		}
		f.mu.Lock()
		me, failErr := f.currentUser, f.currentUserErr
		f.mu.Unlock()
		if failErr {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		writeJSON(w, http.StatusOK, me)
	})

	mux.HandleFunc("/api/users", func(w http.ResponseWriter, r *http.Request) {
		if !f.checkAuth(w, r) {
			return
		}
		f.mu.Lock()
		users, failErr := f.users, f.usersErr
		f.mu.Unlock()
		if failErr {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		writeJSON(w, http.StatusOK, users)
	})

	return mux
}

// assembledUpload concatenates a completed fakeUpload's chunks in order
// (0..totalChunks-1), for tests to compare against the original content
// UploadROM was asked to send.
func (f *fakeRomM) assembledUpload(uploadID string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	up, ok := f.uploads[uploadID]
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

// soleUploadID returns the single upload_id fakeRomM has seen, for tests
// that only ever drive one upload at a time and don't want to hardcode
// "up-1".
func (f *fakeRomM) soleUploadID() (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.uploads) != 1 {
		return "", false
	}
	for id := range f.uploads {
		return id, true
	}
	return "", false
}

func (f *fakeRomM) checkAuth(w http.ResponseWriter, r *http.Request) bool {
	f.mu.Lock()
	failAuth := f.failAuth
	f.mu.Unlock()
	if failAuth {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid token"}`))
		return false
	}
	auth := r.Header.Get("Authorization")
	if auth != "Bearer "+f.token {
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

func newTestClient(t *testing.T, srv *httptest.Server, token string) *Client {
	t.Helper()
	c, err := NewClient(srv.URL, token, "", "", WithHTTPClient(srv.Client()), WithAllowInsecureTransport())
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c
}

func TestHappyPath_FullSyncFlow(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeRomM(token)
	content := []byte("save-file-bytes")
	hash := md5.Sum(content)
	saveID := int64(200)
	fake.saves[saveID] = content
	fake.negotiateResp = negotiateResponseWire{
		SessionID: 42,
		Operations: []negotiateDecisionWire{
			{RomID: 1, Slot: strPtr("default"), Action: "upload", FileName: "Upload.srm", Reason: "local save is new"},
			{RomID: 2, Slot: strPtr("default"), Action: "download", FileName: "Download.srm", SaveID: &saveID, ServerContentHash: strPtr(hex.EncodeToString(hash[:])), Reason: "server save is newer"},
			{RomID: 3, Slot: strPtr("default"), Action: "no_op", FileName: "NoOp.srm", Reason: "already in sync"},
		},
		TotalUpload:   1,
		TotalDownload: 1,
		TotalNoOp:     1,
	}

	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	c := newTestClient(t, srv, token)
	ctx := context.Background()

	dev, err := c.RegisterDevice(ctx, "test-machine")
	if err != nil {
		t.Fatalf("RegisterDevice: %v", err)
	}
	if dev.ID == "" {
		t.Fatalf("RegisterDevice: empty device id")
	}

	result, err := c.Negotiate(ctx, dev.ID, []NegotiateSaveInput{
		{RomID: 1, FileName: "Upload.srm", Slot: "default", ContentHash: "aaa", UpdatedAt: time.Now(), FileSizeBytes: 10},
	}, NegotiateOptions{RomIDs: []int64{1}, RestoreUnlisted: true})
	if err != nil {
		t.Fatalf("Negotiate: %v", err)
	}
	if result.SessionID != 42 {
		t.Fatalf("SessionID = %d, want 42", result.SessionID)
	}
	if len(result.Decisions) != 3 {
		t.Fatalf("len(Decisions) = %d, want 3", len(result.Decisions))
	}
	if result.Decisions[0].Decision != model.DecisionUpload {
		t.Errorf("Decisions[0].Decision = %v, want upload", result.Decisions[0].Decision)
	}
	if result.Decisions[0].Reason == "" {
		t.Errorf("Decisions[0].Reason should be populated from the server's reason field")
	}
	if result.Decisions[1].Decision != model.DecisionDownload {
		t.Errorf("Decisions[1].Decision = %v, want download", result.Decisions[1].Decision)
	}
	// COR01.1 follow-up regression: file_name was being decoded off the wire
	// and then silently discarded (no field to land in) before
	// NegotiateDecision.RemoteFileName existed.
	if result.Decisions[1].RemoteFileName != "Download.srm" {
		t.Errorf("Decisions[1].RemoteFileName = %q, want %q", result.Decisions[1].RemoteFileName, "Download.srm")
	}
	if result.TotalUpload != 1 || result.TotalDownload != 1 || result.TotalNoOp != 1 {
		t.Errorf("unexpected totals: %+v", result)
	}

	// Upload: exercises the real multipart/form-data body shape.
	uploadContent := []byte("local-save-content")
	uploadHash := md5.Sum(uploadContent)
	err = c.UploadSave(ctx, dev.ID, result.SessionID, 1, "default", hex.EncodeToString(uploadHash[:]), bytes.NewReader(uploadContent), int64(len(uploadContent)))
	if err != nil {
		t.Fatalf("UploadSave: %v", err)
	}
	if got := fake.uploadedSaves["1:default"]; !bytes.Equal(got, uploadContent) {
		t.Errorf("uploaded content = %q, want %q", got, uploadContent)
	}
	if !strings.HasPrefix(fake.lastUploadContentType, "multipart/form-data") {
		t.Errorf("upload Content-Type = %q, want multipart/form-data with a boundary", fake.lastUploadContentType)
	}

	// Download + verify + confirm
	var buf bytes.Buffer
	if err := c.DownloadSave(ctx, dev.ID, result.SessionID, result.Decisions[1].RemoteSaveID, &buf); err != nil {
		t.Fatalf("DownloadSave: %v", err)
	}
	gotHash := md5.Sum(buf.Bytes())
	if hex.EncodeToString(gotHash[:]) != result.Decisions[1].RemoteHash {
		t.Fatalf("downloaded content hash mismatch: got %x want %s", gotHash, result.Decisions[1].RemoteHash)
	}
	verifiedHash := hex.EncodeToString(gotHash[:])
	if err := c.ConfirmDownload(ctx, dev.ID, result.SessionID, result.Decisions[1].RemoteSaveID, verifiedHash); err != nil {
		t.Fatalf("ConfirmDownload: %v", err)
	}
	confirmBody := fake.confirmDownloadBodies[result.Decisions[1].RemoteSaveID]
	if confirmBody.DeviceID != dev.ID {
		t.Errorf("ConfirmDownload body device_id = %q, want %q", confirmBody.DeviceID, dev.ID)
	}
	if confirmBody.ContentHash == nil || *confirmBody.ContentHash != verifiedHash {
		t.Errorf("ConfirmDownload body content_hash = %v, want %q", confirmBody.ContentHash, verifiedHash)
	}

	// ROM content fetch
	var romBuf bytes.Buffer
	if err := c.FetchROMContent(ctx, 1, "game.zip", &romBuf); err != nil {
		t.Fatalf("FetchROMContent: %v", err)
	}
	if romBuf.String() != "fake-rom-bytes" {
		t.Errorf("rom content = %q", romBuf.String())
	}

	// Complete session: session_id is a path parameter, and a body is sent.
	if err := c.CompleteSession(ctx, result.SessionID, 2, 0); err != nil {
		t.Fatalf("CompleteSession: %v", err)
	}
	if want := "/api/sync/sessions/42/complete"; fake.completeSessionPath != want {
		t.Errorf("CompleteSession path = %q, want %q", fake.completeSessionPath, want)
	}
	if fake.completeSessionBody.OperationsCompleted != 2 || fake.completeSessionBody.OperationsFailed != 0 {
		t.Errorf("CompleteSession body = %+v, want {OperationsCompleted:2 OperationsFailed:0}", fake.completeSessionBody)
	}
}

func TestNegotiate_ConflictDecision(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeRomM(token)
	remoteModified := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	fake.negotiateResp = negotiateResponseWire{
		SessionID: 7,
		Operations: []negotiateDecisionWire{
			{
				RomID:             9,
				Slot:              strPtr("default"),
				Action:            "conflict",
				FileName:          "Game.srm",
				SaveID:            int64Ptr(55),
				ServerContentHash: strPtr("deadbeef"),
				ServerUpdatedAt:   strPtr(remoteModified.Format(time.RFC3339)),
				Reason:            "both sides changed",
			},
		},
	}

	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	c := newTestClient(t, srv, token)

	result, err := c.Negotiate(context.Background(), "dev-1", []NegotiateSaveInput{
		{RomID: 9, FileName: "Game.srm", Slot: "default", ContentHash: "localhash", UpdatedAt: time.Now(), FileSizeBytes: 5},
	}, NegotiateOptions{RomIDs: []int64{9}, RestoreUnlisted: true})
	if err != nil {
		t.Fatalf("Negotiate: %v", err)
	}
	if len(result.Decisions) != 1 {
		t.Fatalf("len(Decisions) = %d, want 1", len(result.Decisions))
	}
	d := result.Decisions[0]
	if d.Decision != model.DecisionConflict {
		t.Fatalf("Decision = %v, want conflict", d.Decision)
	}
	if !d.Decision.Valid() {
		t.Error("expected conflict decision to be Valid()")
	}
	if d.RemoteSaveID != 55 || d.RemoteHash != "deadbeef" {
		t.Errorf("unexpected conflict detail: %+v", d)
	}
	if !d.RemoteModifiedAt.Equal(remoteModified) {
		t.Errorf("RemoteModifiedAt = %v, want %v", d.RemoteModifiedAt, remoteModified)
	}
	if d.Reason == "" {
		t.Errorf("Reason should be populated")
	}
}

func int64Ptr(n int64) *int64 { return &n }

func TestNegotiate_NullSlotSendsJSONNull(t *testing.T) {
	const token = "rmm_test_token"

	var capturedBody []byte
	mux := http.NewServeMux()
	mux.HandleFunc("/api/sync/negotiate", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		capturedBody = b
		writeJSON(w, http.StatusOK, negotiateResponseWire{SessionID: 1})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := newTestClient(t, srv, token)

	_, err := c.Negotiate(context.Background(), "dev-1", []NegotiateSaveInput{
		{RomID: 1, FileName: "Resume.sav", Slot: "", ContentHash: "aaa", UpdatedAt: time.Now(), FileSizeBytes: 5},
	}, NegotiateOptions{})
	if err != nil {
		t.Fatalf("Negotiate: %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(capturedBody, &decoded); err != nil {
		t.Fatalf("decoding captured negotiate body: %v", err)
	}
	saves, _ := decoded["saves"].([]any)
	if len(saves) != 1 {
		t.Fatalf("expected 1 save in request body, got %d", len(saves))
	}
	saveObj, _ := saves[0].(map[string]any)
	if slotVal, ok := saveObj["slot"]; !ok || slotVal != nil {
		t.Errorf("expected slot to be JSON null for an archival (\"\") Slot, got %v (present=%v)", slotVal, ok)
	}
}

// TestNegotiate_SendsRomIDsAndRestoreUnlisted is COR01.1's regression test:
// before this fix, NegotiateOptions didn't exist and the request never sent
// rom_ids/restore_unlisted at all, which — per docs-work/DOC-SYN01.md
// section 10's confirmed field semantics ("rom_ids[] ... scopes which ROMs
// are offered as downloads") — plausibly explains a real-world report that
// sync only ever flowed Ark -> RomM: the server had no documented way to
// know it should ever consider offering a "download" decision.
func TestNegotiate_SendsRomIDsAndRestoreUnlisted(t *testing.T) {
	const token = "rmm_test_token"

	var capturedBody []byte
	mux := http.NewServeMux()
	mux.HandleFunc("/api/sync/negotiate", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		capturedBody = b
		writeJSON(w, http.StatusOK, negotiateResponseWire{SessionID: 1})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := newTestClient(t, srv, token)

	_, err := c.Negotiate(context.Background(), "dev-1", []NegotiateSaveInput{
		{RomID: 1, FileName: "Game.srm", Slot: "default", ContentHash: "aaa", UpdatedAt: time.Now(), FileSizeBytes: 5},
	}, NegotiateOptions{RomIDs: []int64{1, 2}, RestoreUnlisted: true})
	if err != nil {
		t.Fatalf("Negotiate: %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(capturedBody, &decoded); err != nil {
		t.Fatalf("decoding captured negotiate body: %v", err)
	}
	romIDs, _ := decoded["rom_ids"].([]any)
	if len(romIDs) != 2 {
		t.Fatalf("expected rom_ids = [1, 2] in request body, got %v", decoded["rom_ids"])
	}
	if restoreUnlisted, _ := decoded["restore_unlisted"].(bool); !restoreUnlisted {
		t.Errorf("expected restore_unlisted = true in request body, got %v", decoded["restore_unlisted"])
	}
}

func TestAuthFailure_ProducesDistinctKindAuthError(t *testing.T) {
	fake := newFakeRomM("correct-token")
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	c := newTestClient(t, srv, "wrong-token")
	_, err := c.RegisterDevice(context.Background(), "test-machine")
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	if !errors.Is(err, ErrAuthentication) {
		t.Fatalf("errors.Is(err, ErrAuthentication) = false; err = %v", err)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("errors.As(err, &APIError) = false; err = %v", err)
	}
	if apiErr.Kind != KindAuth {
		t.Errorf("Kind = %v, want KindAuth", apiErr.Kind)
	}
	if apiErr.StatusCode != http.StatusUnauthorized {
		t.Errorf("StatusCode = %d, want 401", apiErr.StatusCode)
	}
	// The error string must never contain the token we sent, nor a raw
	// "Authorization:" header fragment, per SECURITY.md section 1.
	if containsToken(err.Error(), "wrong-token") {
		t.Errorf("error string leaked the token: %q", err.Error())
	}
}

func TestNetworkError_ConnectionRefused(t *testing.T) {
	// A server that is immediately closed leaves a port nobody is
	// listening on, producing a connection-refused network error distinct
	// from a timeout.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()

	c, err := NewClient(url, "rmm_test_token", "", "", WithAllowInsecureTransport())
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	_, err = c.RegisterDevice(context.Background(), "test-machine")
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	if !errors.Is(err, ErrNetwork) {
		t.Fatalf("errors.Is(err, ErrNetwork) = false; err = %v", err)
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Kind != KindNetwork {
		t.Errorf("Kind = %v, want KindNetwork", apiErr.Kind)
	}
}

func TestNetworkError_Timeout(t *testing.T) {
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-block // never respond within the test's timeout
	}))
	// Deferred LIFO: close(block) must run BEFORE srv.Close(), otherwise
	// srv.Close() blocks forever waiting for the still-blocked handler
	// goroutine to return (httptest.Server.Close waits for in-flight
	// handlers). Deferring srv.Close() first makes close(block) run first.
	defer srv.Close()
	defer close(block)

	c, err := NewClient(srv.URL, "rmm_test_token", "", "", WithHTTPClient(srv.Client()), WithTimeouts(50*time.Millisecond, 50*time.Millisecond), WithAllowInsecureTransport())
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	_, err = c.RegisterDevice(context.Background(), "test-machine")
	if err == nil {
		t.Fatal("expected a timeout error, got nil")
	}
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("errors.Is(err, ErrTimeout) = false; err = %v", err)
	}
}

func TestServerError_Returns5xxKind(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("boom"))
	}))
	defer srv.Close()

	c := newTestClient(t, srv, "rmm_test_token")
	_, err := c.RegisterDevice(context.Background(), "test-machine")
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	if !errors.Is(err, ErrServer) {
		t.Fatalf("errors.Is(err, ErrServer) = false; err = %v", err)
	}
}

func TestRedactToken_StripsSensitiveValues(t *testing.T) {
	token := "rmm_supersecret123"
	cases := []struct {
		in   string
		want string
	}{
		{"Authorization: Bearer rmm_supersecret123", "Authorization: [REDACTED_TOKEN]"},
		{"failed request to /api/saves?device_id=1&session_id=2&token=rmm_supersecret123", "failed request to /api/saves?[REDACTED_QUERY]"},
		{"plain text with rmm_supersecret123 embedded", "plain text with [REDACTED_TOKEN] embedded"},
	}
	for _, tc := range cases {
		got := redactToken(tc.in, token)
		if containsToken(got, token) {
			t.Errorf("redactToken(%q) = %q, still contains token", tc.in, got)
		}
		if got != tc.want {
			t.Errorf("redactToken(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestNewClient_RejectsPlainHTTPByDefault(t *testing.T) {
	_, err := NewClient("http://romm.example.lan", "rmm_test_token", "", "")
	if err == nil {
		t.Fatal("expected NewClient to reject a plain http:// base URL by default")
	}
}

func TestNewClient_AllowsPlainHTTPWithExplicitOptIn(t *testing.T) {
	c, err := NewClient("http://romm.example.lan", "rmm_test_token", "", "", WithAllowInsecureTransport())
	if err != nil {
		t.Fatalf("NewClient with WithAllowInsecureTransport() should accept http://, got: %v", err)
	}
	if c == nil {
		t.Fatal("expected a non-nil client")
	}
}

func TestNewClient_AllowsHTTPSWithoutOptIn(t *testing.T) {
	_, err := NewClient("https://romm.example.lan", "rmm_test_token", "", "")
	if err != nil {
		t.Fatalf("NewClient should accept https:// without any opt-in, got: %v", err)
	}
}

func TestLoadConfig_RejectsPermissiveFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := os.WriteFile(path, []byte(`{"url":"https://romm.example","token":"rmm_x"}`), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	_, err := LoadConfig(path)
	if err == nil {
		t.Fatal("expected LoadConfig to refuse a 0644 file")
	}
}

func TestSaveConfig_ThenLoadConfig_RoundTrips(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	cfg := &Config{URL: "https://romm.example.lan", Token: "rmm_abc123"}
	if err := SaveConfig(path, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("config file mode = %#o, want 0600", perm)
	}
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.URL != cfg.URL || loaded.Token != cfg.Token {
		t.Errorf("loaded config = %+v, want %+v", loaded, cfg)
	}
}

func containsToken(s, token string) bool {
	return len(token) > 0 && bytes.Contains([]byte(s), []byte(token))
}

func TestListROMs_SinglePage(t *testing.T) {
	f := newFakeRomM("secret-token")
	f.romsPages = map[int]listROMsResponseWire{
		0: {Total: 2, Items: []romItemWire{
			{ID: 1, Platform: "snes", FileName: "Chrono Trigger.zip"},
			{ID: 2, Platform: "megadrive", FileName: "Advanced Military Commander.zip"},
		}},
	}
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	c := newTestClient(t, srv, "secret-token")

	roms, err := c.ListROMs(context.Background())
	if err != nil {
		t.Fatalf("ListROMs: %v", err)
	}
	if len(roms) != 2 {
		t.Fatalf("len(roms) = %d, want 2", len(roms))
	}
	if roms[0].RomID != 1 || roms[0].Platform != "snes" || roms[0].FileName != "Chrono Trigger.zip" {
		t.Errorf("roms[0] = %+v, unexpected", roms[0])
	}
}

func TestListROMs_UsesFsNameField(t *testing.T) {
	// Regression test for the fs_name (not file_name) wire-field correction:
	// a raw JSON response using the real field name must decode correctly.
	mux := http.NewServeMux()
	mux.HandleFunc("/api/roms", func(w http.ResponseWriter, r *http.Request) {
		offset := r.URL.Query().Get("offset")
		if offset != "0" {
			writeJSON(w, http.StatusOK, map[string]any{"items": []any{}, "total": 1})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[{"id":1,"platform_slug":"snes","fs_name":"Chrono Trigger.zip"}],"total":1}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := newTestClient(t, srv, "secret-token")

	roms, err := c.ListROMs(context.Background())
	if err != nil {
		t.Fatalf("ListROMs: %v", err)
	}
	if len(roms) != 1 || roms[0].FileName != "Chrono Trigger.zip" {
		t.Fatalf("roms = %+v, want one ROM with FileName from fs_name", roms)
	}
}

func TestListROMs_PaginatesUntilShortPage(t *testing.T) {
	f := newFakeRomM("secret-token")
	fullPage := func(offset int) []romItemWire {
		items := make([]romItemWire, romListPageSize)
		for i := range items {
			items[i] = romItemWire{ID: int64(offset + i), Platform: "gba", FileName: fmt.Sprintf("Game%d.zip", offset+i)}
		}
		return items
	}
	f.romsPages = map[int]listROMsResponseWire{
		0:               {Items: fullPage(0)},
		romListPageSize: {Items: []romItemWire{{ID: int64(romListPageSize), Platform: "gba", FileName: "Last.zip"}}},
	}
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	c := newTestClient(t, srv, "secret-token")

	roms, err := c.ListROMs(context.Background())
	if err != nil {
		t.Fatalf("ListROMs: %v", err)
	}
	if len(roms) != romListPageSize+1 {
		t.Fatalf("len(roms) = %d, want %d", len(roms), romListPageSize+1)
	}
	if roms[len(roms)-1].FileName != "Last.zip" {
		t.Errorf("last rom = %+v, expected Last.zip", roms[len(roms)-1])
	}
}

func TestListROMs_AuthFailure(t *testing.T) {
	f := newFakeRomM("secret-token")
	f.failAuth = true
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	c := newTestClient(t, srv, "wrong-token")

	_, err := c.ListROMs(context.Background())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != KindAuth {
		t.Fatalf("ListROMs error = %v, want *APIError{Kind: KindAuth}", err)
	}
}

func TestListROMs_SizeHashMultiFile(t *testing.T) {
	f := newFakeRomM("secret-token")
	hash := "d41d8cd98f00b204e9800998ecf8427e"
	f.romsPages = map[int]listROMsResponseWire{
		0: {Items: []romItemWire{
			{ID: 1, Platform: "psx", FileName: "Game.zip", SizeBytes: 12345, MD5Hash: &hash, HasMultipleFiles: true},
			{ID: 2, Platform: "psx", FileName: "Other.zip", SizeBytes: 99},
		}},
	}
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	c := newTestClient(t, srv, "secret-token")

	roms, err := c.ListROMs(context.Background())
	if err != nil {
		t.Fatalf("ListROMs: %v", err)
	}
	if len(roms) != 2 {
		t.Fatalf("len(roms) = %d, want 2", len(roms))
	}
	if roms[0].SizeBytes != 12345 || roms[0].MD5Hash != hash || !roms[0].MultiFile {
		t.Errorf("roms[0] = %+v, unexpected", roms[0])
	}
	if roms[1].SizeBytes != 99 || roms[1].MD5Hash != "" || roms[1].MultiFile {
		t.Errorf("roms[1] = %+v, want zero-value MD5Hash/MultiFile for a null/omitted wire value", roms[1])
	}
}

func TestListPlatforms_ReturnsIDAndSlug(t *testing.T) {
	f := newFakeRomM("secret-token")
	f.platforms = []platformWire{
		{ID: 1, Slug: "snes"},
		{ID: 2, Slug: "gba"},
	}
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	c := newTestClient(t, srv, "secret-token")

	platforms, err := c.ListPlatforms(context.Background())
	if err != nil {
		t.Fatalf("ListPlatforms: %v", err)
	}
	if len(platforms) != 2 || platforms[0] != (Platform{ID: 1, Slug: "snes"}) || platforms[1] != (Platform{ID: 2, Slug: "gba"}) {
		t.Fatalf("platforms = %+v, unexpected", platforms)
	}
}

func TestCurrentUser_ReturnsIDAndUsername(t *testing.T) {
	f := newFakeRomM("secret-token")
	f.currentUser = userWire{ID: 7, Username: "alice"}
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	c := newTestClient(t, srv, "secret-token")

	me, err := c.CurrentUser(context.Background())
	if err != nil {
		t.Fatalf("CurrentUser: %v", err)
	}
	if me != (User{ID: 7, Username: "alice"}) {
		t.Fatalf("CurrentUser() = %+v, want {7 alice}", me)
	}
}

func TestCurrentUser_Forbidden_ReturnsError(t *testing.T) {
	f := newFakeRomM("secret-token")
	f.currentUserErr = true
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	c := newTestClient(t, srv, "secret-token")

	if _, err := c.CurrentUser(context.Background()); err == nil {
		t.Fatal("expected CurrentUser to fail when the server returns 403")
	}
}

func TestListUsers_ReturnsEveryUser(t *testing.T) {
	f := newFakeRomM("secret-token")
	f.users = []userWire{
		{ID: 1, Username: "alice"},
		{ID: 2, Username: "bob"},
	}
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	c := newTestClient(t, srv, "secret-token")

	users, err := c.ListUsers(context.Background())
	if err != nil {
		t.Fatalf("ListUsers: %v", err)
	}
	if len(users) != 2 || users[0] != (User{ID: 1, Username: "alice"}) || users[1] != (User{ID: 2, Username: "bob"}) {
		t.Fatalf("users = %+v, unexpected", users)
	}
}

func TestListUsers_Forbidden_ReturnsError(t *testing.T) {
	f := newFakeRomM("secret-token")
	f.usersErr = true
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	c := newTestClient(t, srv, "secret-token")

	if _, err := c.ListUsers(context.Background()); err == nil {
		t.Fatal("expected ListUsers to fail when this token lacks users.read (server returns 403)")
	}
}

func TestUploadROM_ChunksReassembleCorrectly(t *testing.T) {
	f := newFakeRomM("secret-token")
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	c := newTestClient(t, srv, "secret-token")

	// Larger than one romUploadChunkBytes-sized chunk, and not an exact
	// multiple of it, to exercise both the full-chunk and partial-last-chunk
	// paths.
	content := bytes.Repeat([]byte("abcdefgh"), (romUploadChunkBytes/8)+100)

	err := c.UploadROM(context.Background(), 7, "Game.zip", int64(len(content)), bytes.NewReader(content))
	if err != nil {
		t.Fatalf("UploadROM: %v", err)
	}

	uploadID, ok := f.soleUploadID()
	if !ok {
		t.Fatalf("expected exactly one upload session, got %d", len(f.uploads))
	}
	f.mu.Lock()
	up := f.uploads[uploadID]
	f.mu.Unlock()
	if up.platformID != 7 {
		t.Errorf("platformID = %d, want 7", up.platformID)
	}
	if up.fileName != "Game.zip" {
		t.Errorf("fileName = %q, want %q", up.fileName, "Game.zip")
	}
	if up.totalSize != int64(len(content)) {
		t.Errorf("totalSize = %d, want %d", up.totalSize, len(content))
	}
	if !up.completed {
		t.Errorf("expected the upload to be marked completed")
	}
	if up.cancelled {
		t.Errorf("expected the upload NOT to be cancelled on success")
	}

	assembled, ok := f.assembledUpload(uploadID)
	if !ok || !bytes.Equal(assembled, content) {
		t.Fatalf("assembled upload content did not match what was sent (ok=%v, len=%d want %d)", ok, len(assembled), len(content))
	}
}

func TestUploadROM_NonLatin1FilenameUsesBodyNotHeader(t *testing.T) {
	// The JSON body's "filename" carries the real name; the header is
	// Latin-1-only, so it must fall back to a placeholder rather than
	// mangling or failing to send the request at all.
	f := newFakeRomM("secret-token")
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	c := newTestClient(t, srv, "secret-token")

	const realName = "ファイナルファンタジー.zip" // non-Latin-1 filename
	content := []byte("rom-bytes")

	if err := c.UploadROM(context.Background(), 1, realName, int64(len(content)), bytes.NewReader(content)); err != nil {
		t.Fatalf("UploadROM: %v", err)
	}

	uploadID, ok := f.soleUploadID()
	if !ok {
		t.Fatalf("expected exactly one upload session")
	}
	f.mu.Lock()
	up := f.uploads[uploadID]
	f.mu.Unlock()
	if up.fileName != realName {
		t.Errorf("fileName = %q, want the real name %q (from the JSON body, not the header)", up.fileName, realName)
	}
}

func TestUploadROM_CancelsOnChunkFailure(t *testing.T) {
	f := newFakeRomM("secret-token")
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	c := newTestClient(t, srv, "secret-token")

	// Content shorter than the declared size: UploadROM will fail reading a
	// later chunk (io.ReadFull hits EOF early), after the upload session was
	// already started — it must then cancel that session rather than leave
	// it dangling.
	declaredSize := int64(romUploadChunkBytes) * 3
	short := bytes.NewReader(make([]byte, romUploadChunkBytes)) // only 1 chunk's worth

	err := c.UploadROM(context.Background(), 1, "Truncated.zip", declaredSize, short)
	if err == nil {
		t.Fatalf("expected an error for a reader shorter than the declared size")
	}

	uploadID, ok := f.soleUploadID()
	if !ok {
		t.Fatalf("expected exactly one upload session")
	}
	f.mu.Lock()
	up := f.uploads[uploadID]
	f.mu.Unlock()
	if !up.cancelled {
		t.Errorf("expected the upload session to be cancelled after a chunk read failure")
	}
	if up.completed {
		t.Errorf("a cancelled upload must never also be marked completed")
	}
}

func TestUploadROM_RejectsNonPositiveSize(t *testing.T) {
	f := newFakeRomM("secret-token")
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	c := newTestClient(t, srv, "secret-token")

	if err := c.UploadROM(context.Background(), 1, "Empty.zip", 0, bytes.NewReader(nil)); err == nil {
		t.Fatalf("expected an error for a zero-byte ROM")
	}
	if len(f.uploads) != 0 {
		t.Fatalf("expected no upload session to be started for a rejected size, got %d", len(f.uploads))
	}
}

func TestHeaderSafeFilename(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"Chrono Trigger.zip", "Chrono Trigger.zip"},
		{"café.zip", "café.zip"}, // é (U+00E9) fits in Latin-1
		{"ファイナルファンタジー.zip", "upload.zip"},
		{"ファイナルファンタジー", "upload"},
	}
	for _, tc := range cases {
		if got := headerSafeFilename(tc.in); got != tc.want {
			t.Errorf("headerSafeFilename(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
