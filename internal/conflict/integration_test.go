package conflict

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"arksync/internal/model"
	"arksync/internal/rommclient"
	"arksync/internal/syncengine"
)

// This is the integration test called for by the RES01 brief: a synthetic
// model.SyncPlan with conflicts, resolved via this package, handed to the
// REAL internal/syncengine.Execute (against a minimal fake RomM server, the
// same pattern internal/syncengine's own tests use), confirming the
// resolved actions end up in the state Execute actually acts on — and that
// the integration decision documented in doc.go (adapting Decision/Status
// rather than changing Execute) produces a correct, backed-up, hash-
// verified result end to end.

// fakeRomM is a minimal stand-in for a RomM server, covering only the
// endpoints a resolved-conflict upload/download actually calls (no
// negotiate/roms endpoints — this test builds its model.SyncPlan by hand,
// bypassing BuildPlan, since RES01 only needs to prove what happens after a
// plan already has conflicts in it).
type fakeRomM struct {
	uploaded       []byte
	downloadSaveID int64
	downloadBody   []byte
	confirmedID    int64
}

func (f *fakeRomM) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/saves", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		file, _, err := r.FormFile("saveFile")
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer file.Close()
		buf := make([]byte, 0, 256)
		tmp := make([]byte, 256)
		for {
			n, rerr := file.Read(tmp)
			buf = append(buf, tmp[:n]...)
			if rerr != nil {
				break
			}
		}
		f.uploaded = buf
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("/api/saves/", func(w http.ResponseWriter, r *http.Request) {
		var saveID int64
		var suffix string
		if _, err := fmt.Sscanf(r.URL.Path, "/api/saves/%d/%s", &saveID, &suffix); err != nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch {
		case suffix == "content" && r.Method == http.MethodGet:
			if saveID != f.downloadSaveID {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(f.downloadBody)
		case suffix == "downloaded" && r.Method == http.MethodPost:
			f.confirmedID = saveID
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	mux.HandleFunc("/api/sync/sessions/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	return mux
}

func md5hex(b []byte) string {
	sum := md5.Sum(b)
	return hex.EncodeToString(sum[:])
}

func TestIntegration_ResolvedConflictsExecuteAndBackUp(t *testing.T) {
	easyroms := t.TempDir()
	backupDir := t.TempDir()
	logDir := t.TempDir()

	if err := os.MkdirAll(filepath.Join(easyroms, "snes"), 0o755); err != nil {
		t.Fatal(err)
	}

	// --- Conflict 1: resolved keep-local -> should become an upload.
	zeldaPath := filepath.Join(easyroms, "snes", "Zelda.srm")
	zeldaContent := []byte("LOCAL-ZELDA-CONTENT")
	if err := os.WriteFile(zeldaPath, zeldaContent, 0o644); err != nil {
		t.Fatal(err)
	}

	// --- Conflict 2: resolved keep-remote -> should become a download,
	// overwriting the existing local file (and backing it up).
	metroidPath := filepath.Join(easyroms, "snes", "Metroid.srm")
	metroidOldContent := []byte("OLD-LOCAL-METROID-CONTENT")
	if err := os.WriteFile(metroidPath, metroidOldContent, 0o644); err != nil {
		t.Fatal(err)
	}
	metroidNewContent := []byte("NEW-REMOTE-METROID-CONTENT")

	fake := &fakeRomM{
		downloadSaveID: 42,
		downloadBody:   metroidNewContent,
	}
	server := httptest.NewServer(fake.handler())
	defer server.Close()

	client, err := rommclient.NewClient(server.URL, "rmm_test_token", "", "", rommclient.WithAllowInsecureTransport())
	if err != nil {
		t.Fatalf("rommclient.NewClient: %v", err)
	}

	fixedNow := time.Date(2026, 10, 29, 15, 30, 0, 0, time.UTC)
	eng, err := syncengine.New(client, syncengine.ScanOptions{EASYROMSRoot: easyroms},
		syncengine.WithDevice(model.Device{ID: "dev-1", SessionID: 7}),
		syncengine.WithBackupDir(backupDir),
		syncengine.WithLogDir(logDir),
		syncengine.WithClock(func() time.Time { return fixedNow }),
	)
	if err != nil {
		t.Fatalf("syncengine.New: %v", err)
	}

	zeldaAction := model.SyncAction{
		Decision: model.DecisionConflict,
		Game:     "Zelda",
		Platform: "snes",
		RomID:    1,
		Slot:     "default",
		LocalSave: model.Save{
			Platform:    "snes",
			MatchKey:    "Zelda",
			RomID:       1,
			Slot:        "default",
			Paths:       []string{zeldaPath},
			ContentHash: md5hex(zeldaContent),
			ModifiedAt:  fixedNow.Add(-time.Hour),
			SizeBytes:   int64(len(zeldaContent)),
		},
		RemoteSaveID:     10,
		RemoteHash:       "remote-does-not-matter-for-upload",
		RemoteModifiedAt: fixedNow.Add(-2 * time.Hour),
		Status:           model.ActionPending,
		Conflict: &model.Conflict{
			Game: "Zelda", Platform: "snes", RomID: 1, Slot: "default",
			Resolution: model.ResolutionPending,
		},
	}

	metroidAction := model.SyncAction{
		Decision: model.DecisionConflict,
		Game:     "Metroid",
		Platform: "snes",
		RomID:    2,
		Slot:     "default",
		LocalSave: model.Save{
			Platform:    "snes",
			MatchKey:    "Metroid",
			RomID:       2,
			Slot:        "default",
			Paths:       []string{metroidPath},
			ContentHash: md5hex(metroidOldContent),
			ModifiedAt:  fixedNow.Add(-time.Hour),
			SizeBytes:   int64(len(metroidOldContent)),
		},
		RemoteSaveID:     42,
		RemoteHash:       md5hex(metroidNewContent),
		RemoteModifiedAt: fixedNow.Add(-time.Minute),
		Status:           model.ActionPending,
		Conflict: &model.Conflict{
			Game: "Metroid", Platform: "snes", RomID: 2, Slot: "default",
			Resolution: model.ResolutionPending,
		},
	}

	plan := &model.SyncPlan{
		Device:    model.Device{ID: "dev-1", SessionID: 7},
		CreatedAt: fixedNow,
		Actions:   []model.SyncAction{zeldaAction, metroidAction},
	}

	conflicts := plan.Conflicts()
	if len(conflicts) != 2 {
		t.Fatalf("expected 2 pending conflicts, got %d", len(conflicts))
	}

	resolutions := map[string]model.ConflictResolution{
		"Zelda":   model.ResolutionKeepLocal,
		"Metroid": model.ResolutionKeepRemote,
	}
	prompt := func(info ConflictInfo) (model.ConflictResolution, error) {
		return resolutions[info.Game], nil
	}
	if err := Resolve(conflicts, PolicyAsk, prompt); err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	// Sanity: no conflicts should remain pending.
	if remaining := plan.Conflicts(); len(remaining) != 0 {
		t.Fatalf("expected 0 pending conflicts after Resolve, got %d", len(remaining))
	}

	result, err := eng.Execute(context.Background(), plan)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.Succeeded != 2 {
		t.Fatalf("expected 2 succeeded actions, got %+v", result)
	}

	zeldaResult := plan.Actions[0]
	if zeldaResult.Status != model.ActionSucceeded {
		t.Errorf("Zelda action status = %v, err = %q", zeldaResult.Status, zeldaResult.Err)
	}
	if string(fake.uploaded) != string(zeldaContent) {
		t.Errorf("uploaded content = %q, want %q", fake.uploaded, zeldaContent)
	}

	metroidResult := plan.Actions[1]
	if metroidResult.Status != model.ActionSucceeded {
		t.Errorf("Metroid action status = %v, err = %q", metroidResult.Status, metroidResult.Err)
	}
	gotLocal, err := os.ReadFile(metroidPath)
	if err != nil {
		t.Fatalf("reading Metroid's local file: %v", err)
	}
	if string(gotLocal) != string(metroidNewContent) {
		t.Errorf("local Metroid content = %q, want the downloaded %q", gotLocal, metroidNewContent)
	}
	if fake.confirmedID != 42 {
		t.Errorf("expected ConfirmDownload called for save_id 42, got %d", fake.confirmedID)
	}

	// --- RES01.4: the backup must have happened (syncengine's job) and
	// this package must be able to surface it from the action's own
	// BackupPath field (set directly by Execute).
	if result.LogPath == "" {
		t.Fatal("expected a non-empty session log path")
	}
	backupPath := metroidResult.BackupPath
	if backupPath == "" {
		t.Fatal("expected a non-empty backup path for the overwritten Metroid save")
	}
	gotBackup, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatalf("reading backup file %s: %v", backupPath, err)
	}
	if string(gotBackup) != string(metroidOldContent) {
		t.Errorf("backup content = %q, want the pre-overwrite %q", gotBackup, metroidOldContent)
	}

	msg := DescribeBackup(&metroidResult, backupPath)
	if msg == "" {
		t.Fatal("expected a non-empty backup description")
	}
	t.Logf("backup message: %s", msg)

	// Zelda (keep-local/upload) never overwrote a local file, so it must
	// have no backup path.
	if zeldaResult.BackupPath != "" {
		t.Errorf("expected no backup path for the upload action, got %q", zeldaResult.BackupPath)
	}
}
