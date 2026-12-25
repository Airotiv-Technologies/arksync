package syncengine

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"arksync/internal/model"
)

// alwaysErrCtx wraps a real context, passing Deadline/Done/Value through
// unchanged (so an in-flight HTTP request behaves completely normally and
// is never itself cancelled — propagateCancel never links a derived
// context to a parent whose Done() channel never fires), but always
// reports a non-nil Err(). This is a deliberate test seam for the
// "succeeded, but ctx was already Done right at the finish line" branches
// in performDownload/performGameDownload/DuplicateROMForUser, which are a
// genuine (if narrow) race window in production and not otherwise
// reproducible without a flaky sleep-based race.
type alwaysErrCtx struct{ context.Context }

func (alwaysErrCtx) Err() error { return context.Canceled }

func TestReadLocalSaveContent_DuckStationResume_NotConfigured(t *testing.T) {
	eng := newTestEngineNoServer(t, t.TempDir())
	_, err := eng.readLocalSaveContent(model.Save{
		Convention: model.ConventionDuckStationResume,
		Paths:      []string{"/home/ark/.config/duckstation/savestates/SCUS-94424_resume.sav"},
	})
	if err == nil || !strings.Contains(err.Error(), "root partition image not configured") {
		t.Fatalf("err = %v, want a 'not configured' error", err)
	}
}

func TestReadLocalSaveContent_DuckStationResume_ImageMissing(t *testing.T) {
	eng := newTestEngineWithScanOptions(t, ScanOptions{
		EASYROMSRoot:       t.TempDir(),
		RootPartitionImage: filepath.Join(t.TempDir(), "missing.img"),
	})
	_, rerr := eng.readLocalSaveContent(model.Save{
		Convention: model.ConventionDuckStationResume,
		Paths:      []string{"/home/ark/.config/duckstation/savestates/SCUS-94424_resume.sav"},
	})
	if rerr == nil {
		t.Fatal("expected an error opening a missing root partition image")
	}
}

func TestReadLocalSaveContent_DuckStationResume_NotAnExt4Image(t *testing.T) {
	imgPath := filepath.Join(t.TempDir(), "garbage.img")
	writeFile(t, imgPath, []byte("not ext4"))
	eng := newTestEngineWithScanOptions(t, ScanOptions{
		EASYROMSRoot:       t.TempDir(),
		RootPartitionImage: imgPath,
	})
	_, rerr := eng.readLocalSaveContent(model.Save{
		Convention: model.ConventionDuckStationResume,
		Paths:      []string{"/home/ark/.config/duckstation/savestates/SCUS-94424_resume.sav"},
	})
	if rerr == nil || !strings.Contains(rerr.Error(), "opening ext4 image") {
		t.Fatalf("err = %v, want an 'opening ext4 image' error", rerr)
	}
}

func TestReadLocalSaveContent_DuckStationResume_PathNotFound(t *testing.T) {
	eng := newTestEngineWithScanOptions(t, ScanOptions{
		EASYROMSRoot:       t.TempDir(),
		RootPartitionImage: duckstationImageFixture(t),
	})
	_, rerr := eng.readLocalSaveContent(model.Save{
		Convention: model.ConventionDuckStationResume,
		Paths:      []string{"/home/ark/.config/duckstation/savestates/NOPE-00000_resume.sav"},
	})
	if rerr == nil {
		t.Fatal("expected an error for a nonexistent path inside the image")
	}
}

func TestReadLocalSaveContent_DuckStationResume_Success(t *testing.T) {
	eng := newTestEngineWithScanOptions(t, ScanOptions{
		EASYROMSRoot:       t.TempDir(),
		RootPartitionImage: duckstationImageFixture(t),
	})
	data, rerr := eng.readLocalSaveContent(model.Save{
		Convention: model.ConventionDuckStationResume,
		Paths:      []string{"/home/ark/.config/duckstation/savestates/SCUS-94424_resume.sav"},
	})
	if rerr != nil {
		t.Fatalf("readLocalSaveContent: %v", rerr)
	}
	if string(data) != "FAKE_DUCKSTATION_RESUME_SAVE_STATE_BYTES_0123456789ABCDEF" {
		t.Fatalf("unexpected content: %q", data)
	}
}

func TestReadLocalSaveContent_RejectsPathOutsideRoot(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)
	outside := filepath.Join(t.TempDir(), "Escape.srm")
	writeFile(t, outside, []byte("x"))

	_, err := eng.readLocalSaveContent(model.Save{Paths: []string{outside}})
	if err == nil {
		t.Fatal("expected a path-safety error for a save outside EASYROMSRoot")
	}
}

func TestReadLocalSaveContent_OpenFailsForMissingFile(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)
	_, err := eng.readLocalSaveContent(model.Save{Paths: []string{filepath.Join(root, "snes", "NoSuchFile.srm")}})
	if err == nil {
		t.Fatal("expected an error opening a nonexistent save file")
	}
}

func TestReadLocalSaveContent_ExceedsReadCap(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)
	path := filepath.Join(root, "snes", "Huge.srm")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := f.Truncate(maxLocalReadBytes + 1); err != nil {
		f.Close()
		t.Fatalf("truncate: %v", err)
	}
	f.Close()

	_, rerr := eng.readLocalSaveContent(model.Save{Paths: []string{path}})
	if rerr == nil || !strings.Contains(rerr.Error(), "exceeds") {
		t.Fatalf("err = %v, want an 'exceeds ... byte read cap' error", rerr)
	}
}

func TestReadLocalSaveContent_SuccessReadsRealFile(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)
	path := filepath.Join(root, "snes", "Game.srm")
	writeFile(t, path, []byte("hello-save"))

	got, err := eng.readLocalSaveContent(model.Save{Paths: []string{path}})
	if err != nil {
		t.Fatalf("readLocalSaveContent: %v", err)
	}
	if string(got) != "hello-save" {
		t.Fatalf("got %q, want %q", got, "hello-save")
	}
}

func TestPerformUpload_RejectsMultiFileSaveUnit(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)
	plan := &model.SyncPlan{Device: model.Device{ID: "d1"}}
	action := &model.SyncAction{LocalSave: model.Save{Paths: []string{"a", "b"}}}

	err := eng.performUpload(context.Background(), plan, action)
	if err == nil || !strings.Contains(err.Error(), "isn't supported yet") {
		t.Fatalf("err = %v, want a multi-file-unsupported error", err)
	}
}

func TestPerformUpload_ReadFailurePropagates(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)
	plan := &model.SyncPlan{Device: model.Device{ID: "d1"}}
	action := &model.SyncAction{LocalSave: model.Save{Paths: []string{filepath.Join(root, "snes", "Missing.srm")}}}

	err := eng.performUpload(context.Background(), plan, action)
	if err == nil || !strings.Contains(err.Error(), "reading local save") {
		t.Fatalf("err = %v, want a wrapped read error", err)
	}
}

func TestPerformUpload_HashMismatchRejectsStaleContent(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)
	path := filepath.Join(root, "snes", "Game.srm")
	writeFile(t, path, []byte("current content on disk"))

	plan := &model.SyncPlan{Device: model.Device{ID: "d1"}}
	action := &model.SyncAction{LocalSave: model.Save{Paths: []string{path}, ContentHash: "deadbeefdeadbeefdeadbeefdeadbeef"}}

	err := eng.performUpload(context.Background(), plan, action)
	if err == nil || !strings.Contains(err.Error(), "changed since the plan was built") {
		t.Fatalf("err = %v, want a hash-mismatch error", err)
	}
}

func TestPerformDownload_RejectsDuckStationResumeDestination(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)
	plan := &model.SyncPlan{Device: model.Device{ID: "d1"}}
	action := &model.SyncAction{LocalSave: model.Save{Convention: model.ConventionDuckStationResume, Paths: []string{"/some/path"}}}

	_, err := eng.performDownload(context.Background(), plan, action)
	if err == nil || !strings.Contains(err.Error(), "read-only by design") {
		t.Fatalf("err = %v, want a DuckStation-resume-read-only error", err)
	}
}

func TestPerformDownload_RejectsMultiFileLocalSave(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)
	plan := &model.SyncPlan{Device: model.Device{ID: "d1"}}
	action := &model.SyncAction{LocalSave: model.Save{Paths: []string{"a", "b"}}}

	_, err := eng.performDownload(context.Background(), plan, action)
	if err == nil || !strings.Contains(err.Error(), "no single local destination path") {
		t.Fatalf("err = %v, want a no-single-destination error", err)
	}
}

func TestPerformDownload_RejectsPathOutsideRoot(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)
	plan := &model.SyncPlan{Device: model.Device{ID: "d1"}}
	action := &model.SyncAction{LocalSave: model.Save{Paths: []string{filepath.Join(t.TempDir(), "Escape.srm")}}}

	_, err := eng.performDownload(context.Background(), plan, action)
	if err == nil {
		t.Fatal("expected a path-safety error")
	}
}

func TestPerformDownload_CreateTempFailsWhenDirMissing(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)
	plan := &model.SyncPlan{Device: model.Device{ID: "d1"}}
	action := &model.SyncAction{LocalSave: model.Save{Paths: []string{filepath.Join(root, "no-such-dir", "Game.srm")}}}

	_, err := eng.performDownload(context.Background(), plan, action)
	if err == nil || !strings.Contains(err.Error(), "creating temp file") {
		t.Fatalf("err = %v, want a temp-file creation error", err)
	}
}

func TestPerformDownload_DownloadSaveFailurePropagates(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	eng := newTestEngine(t, srv, token, root, time.Now)
	writeFile(t, filepath.Join(root, "snes", "Game.srm"), []byte("original"))

	plan := &model.SyncPlan{Device: model.Device{ID: "d1"}}
	// No saveContent registered for save_id 999 -> fake server 404s.
	action := &model.SyncAction{RemoteSaveID: 999, LocalSave: model.Save{Paths: []string{filepath.Join(root, "snes", "Game.srm")}}}

	_, err := eng.performDownload(context.Background(), plan, action)
	if err == nil || !strings.Contains(err.Error(), "downloading save") {
		t.Fatalf("err = %v, want a wrapped download error", err)
	}
}

func TestPerformDownload_HashMismatchDirectCall(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	eng := newTestEngine(t, srv, token, root, time.Now)
	destPath := filepath.Join(root, "snes", "Game.srm")
	writeFile(t, destPath, []byte("original"))

	const saveID = int64(42)
	fake.saveContent[saveID] = []byte("server content")

	plan := &model.SyncPlan{Device: model.Device{ID: "d1"}}
	action := &model.SyncAction{RemoteSaveID: saveID, RemoteHash: "deadbeefdeadbeefdeadbeefdeadbeef", LocalSave: model.Save{Paths: []string{destPath}}}

	_, err := eng.performDownload(context.Background(), plan, action)
	if err == nil || !strings.Contains(err.Error(), "hash mismatch") {
		t.Fatalf("err = %v, want a hash-mismatch error", err)
	}
	if got := readFile(t, destPath); string(got) != "original" {
		t.Fatalf("destPath modified despite hash mismatch: %q", got)
	}
}

// TestPerformDownload_CancelledRightAfterVerification_DiscardsResult
// exercises the narrow "verified, but ctx was cancelled right at the
// finish line" branch using the alwaysErrCtx seam described above.
func TestPerformDownload_CancelledRightAfterVerification_DiscardsResult(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	eng := newTestEngine(t, srv, token, root, time.Now)
	destPath := filepath.Join(root, "snes", "Game.srm")
	writeFile(t, destPath, []byte("original"))

	content := []byte("server content")
	const saveID = int64(43)
	fake.saveContent[saveID] = content

	plan := &model.SyncPlan{Device: model.Device{ID: "d1"}}
	action := &model.SyncAction{RemoteSaveID: saveID, RemoteHash: md5hex(content), LocalSave: model.Save{Paths: []string{destPath}}}

	backupPath, err := eng.performDownload(alwaysErrCtx{context.Background()}, plan, action)
	if err == nil {
		t.Fatal("expected the cancellation to be surfaced as an error")
	}
	if backupPath != "" {
		t.Errorf("backupPath = %q, want empty (never applied)", backupPath)
	}
	if got := readFile(t, destPath); string(got) != "original" {
		t.Fatalf("destPath modified despite cancellation at the finish line: %q", got)
	}
	entries, rerr := os.ReadDir(filepath.Join(root, "snes"))
	if rerr != nil {
		t.Fatalf("ReadDir: %v", rerr)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".arksync-tmp-") {
			t.Fatalf("leftover temp file: %s", e.Name())
		}
	}
}

func TestPerformDownload_BackupCollisionWraps(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	fixedNow := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	eng := newTestEngine(t, srv, token, root, func() time.Time { return fixedNow })
	destPath := filepath.Join(root, "snes", "Game.srm")
	writeFile(t, destPath, []byte("original"))

	content := []byte("server content")
	const saveID = int64(44)
	fake.saveContent[saveID] = content

	collision := BackupPathFor(root, eng.backupDir, destPath, fixedNow)
	writeFile(t, collision, []byte("pre-existing backup"))

	plan := &model.SyncPlan{Device: model.Device{ID: "d1"}}
	action := &model.SyncAction{RemoteSaveID: saveID, RemoteHash: md5hex(content), LocalSave: model.Save{Paths: []string{destPath}}}

	_, err := eng.performDownload(context.Background(), plan, action)
	if err == nil || !strings.Contains(err.Error(), "replacing") {
		t.Fatalf("err = %v, want a wrapped 'replacing' error", err)
	}
}

func TestPerformDownload_ConfirmFailureIsWarningNotFailure(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	eng := newTestEngine(t, srv, token, root, time.Now)
	destPath := filepath.Join(root, "snes", "Game.srm")
	writeFile(t, destPath, []byte("original"))

	content := []byte("server content")
	const saveID = int64(45)
	fake.saveContent[saveID] = content
	fake.failConfirmDownload = true

	plan := &model.SyncPlan{Device: model.Device{ID: "d1"}}
	action := &model.SyncAction{RemoteSaveID: saveID, RemoteHash: md5hex(content), LocalSave: model.Save{Paths: []string{destPath}}}

	backupPath, err := eng.performDownload(context.Background(), plan, action)
	if err != nil {
		t.Fatalf("performDownload: %v (confirm failure must not fail the download itself)", err)
	}
	if backupPath == "" {
		t.Error("expected a non-empty backupPath")
	}
	if got := readFile(t, destPath); string(got) != string(content) {
		t.Fatalf("destPath = %q, want %q (content must still be applied)", got, content)
	}
	if action.Err == "" {
		t.Error("expected action.Err to carry a note about the failed confirm")
	}
}

// --- ExecuteWithProgress-level edge cases -------------------------------

func TestExecuteWithProgress_NilPlanErrors(t *testing.T) {
	eng := newTestEngineNoServer(t, t.TempDir())
	if _, err := eng.Execute(context.Background(), nil); err == nil {
		t.Fatal("Execute(nil): expected an error, got nil")
	}
}

func TestExecuteWithProgress_DeleteDecisionIsSkippedNotExecuted(t *testing.T) {
	eng := newTestEngineNoServer(t, t.TempDir())
	plan := &model.SyncPlan{Actions: []model.SyncAction{{Decision: model.DecisionDelete, Status: model.ActionPending}}}

	result, err := eng.Execute(context.Background(), plan)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.Skipped != 1 || result.Succeeded != 0 || result.Failed != 0 {
		t.Fatalf("result = %+v, want 1 skipped", result)
	}
	if plan.Actions[0].Status != model.ActionSkipped || plan.Actions[0].Err == "" {
		t.Fatalf("action = %+v, want Skipped with an explanatory Err", plan.Actions[0])
	}
}

func TestExecuteWithProgress_UnrecognizedDecisionIsSkipped(t *testing.T) {
	eng := newTestEngineNoServer(t, t.TempDir())
	plan := &model.SyncPlan{Actions: []model.SyncAction{{Decision: model.SyncDecision("something-new"), Status: model.ActionPending}}}

	result, err := eng.Execute(context.Background(), plan)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.Skipped != 1 {
		t.Fatalf("result = %+v, want 1 skipped", result)
	}
	if !strings.Contains(plan.Actions[0].Err, "unrecognized decision") {
		t.Fatalf("action.Err = %q, want an 'unrecognized decision' message", plan.Actions[0].Err)
	}
}

func TestExecuteWithProgress_ZeroSessionIDSkipsCompleteSession(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	eng := newTestEngine(t, srv, token, t.TempDir(), time.Now)

	plan := &model.SyncPlan{Device: model.Device{ID: "d1", SessionID: 0}, Actions: []model.SyncAction{{Decision: model.DecisionNoOp, Status: model.ActionPending}}}
	if _, err := eng.Execute(context.Background(), plan); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	fake.mu.Lock()
	completed := fake.completedSession
	fake.mu.Unlock()
	if completed != "" {
		t.Errorf("CompleteSession was called (%q) despite SessionID == 0", completed)
	}
}

func TestExecuteWithProgress_PreCancelledContextStopsBeforeFirstAction(t *testing.T) {
	eng := newTestEngineNoServer(t, t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	plan := &model.SyncPlan{Actions: []model.SyncAction{{Decision: model.DecisionNoOp, Status: model.ActionPending}}}
	result, err := eng.Execute(ctx, plan)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.Succeeded != 0 || result.Failed != 0 || result.Skipped != 0 {
		t.Fatalf("result = %+v, want nothing attempted", result)
	}
	if plan.Actions[0].Status != model.ActionPending {
		t.Errorf("action Status = %q, want still pending (never started)", plan.Actions[0].Status)
	}
}

// TestExecuteWithProgress_UploadFailureDispatchedThroughExecute exercises
// the DecisionUpload case's own failure branch as reached through
// Execute's dispatch switch (not performUpload called directly), which the
// direct performUpload tests never exercise.
func TestExecuteWithProgress_UploadFailureDispatchedThroughExecute(t *testing.T) {
	eng := newTestEngineNoServer(t, t.TempDir())
	plan := &model.SyncPlan{Actions: []model.SyncAction{{
		Decision:  model.DecisionUpload,
		Status:    model.ActionPending,
		LocalSave: model.Save{Paths: []string{filepath.Join(t.TempDir(), "Missing.srm")}},
	}}}

	result, err := eng.Execute(context.Background(), plan)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.Failed != 1 || result.Succeeded != 0 {
		t.Fatalf("result = %+v, want 1 failed", result)
	}
	if plan.Actions[0].Status != model.ActionFailed || plan.Actions[0].Err == "" {
		t.Fatalf("action = %+v, want Failed with an explanatory Err", plan.Actions[0])
	}
}

func TestReadLocalSaveContent_ReadFailsForDirectoryPath(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)
	dirPath := filepath.Join(root, "snes", "NotAFile")
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	_, err := eng.readLocalSaveContent(model.Save{Paths: []string{dirPath}})
	if err == nil {
		t.Fatal("expected a read error for a directory passed as a save path")
	}
}

func TestExecuteWithProgress_NonZeroSessionIDCallsCompleteSession(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	eng := newTestEngine(t, srv, token, t.TempDir(), time.Now)

	plan := &model.SyncPlan{Device: model.Device{ID: "d1", SessionID: 7}, Actions: []model.SyncAction{{Decision: model.DecisionNoOp, Status: model.ActionPending}}}
	if _, err := eng.Execute(context.Background(), plan); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	fake.mu.Lock()
	completed := fake.completedSession
	fake.mu.Unlock()
	if completed == "" {
		t.Error("expected CompleteSession to be called when SessionID != 0")
	}
}
