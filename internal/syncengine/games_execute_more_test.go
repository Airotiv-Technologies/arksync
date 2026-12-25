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

func TestExecuteGamesWithProgress_NilPlanErrors(t *testing.T) {
	eng := newTestEngineNoServer(t, t.TempDir())
	if _, err := eng.ExecuteGamesWithProgress(context.Background(), nil, nil); err == nil {
		t.Fatal("expected an error for a nil plan")
	}
}

func TestExecuteGamesWithProgress_UnrecognizedDecisionIsSkipped(t *testing.T) {
	eng := newTestEngineNoServer(t, t.TempDir())
	plan := &model.GamePlan{Actions: []model.GameAction{{Decision: model.SyncDecision("something-new"), Status: model.ActionPending}}}

	result, err := eng.ExecuteGames(context.Background(), plan)
	if err != nil {
		t.Fatalf("ExecuteGames: %v", err)
	}
	if result.Skipped != 1 {
		t.Fatalf("result = %+v, want 1 skipped", result)
	}
	if !strings.Contains(plan.Actions[0].Err, "unrecognized decision") {
		t.Fatalf("Err = %q, want an 'unrecognized decision' message", plan.Actions[0].Err)
	}
}

func TestExecuteGamesWithProgress_CallsProgressCallback(t *testing.T) {
	eng := newTestEngineNoServer(t, t.TempDir())
	plan := &model.GamePlan{Actions: []model.GameAction{{Decision: model.DecisionNoOp, Status: model.ActionPending}}}

	var seen []model.GameAction
	result, err := eng.ExecuteGamesWithProgress(context.Background(), plan, func(a *model.GameAction) {
		seen = append(seen, *a)
	})
	if err != nil {
		t.Fatalf("ExecuteGamesWithProgress: %v", err)
	}
	if len(seen) != 1 || seen[0].Status != model.ActionSucceeded {
		t.Fatalf("seen = %+v, result = %+v", seen, result)
	}
}

func TestPerformGameUpload_NoLocalPathErrors(t *testing.T) {
	eng := newTestEngineNoServer(t, t.TempDir())
	action := &model.GameAction{LocalGame: model.Game{Platform: "snes"}}
	err := eng.performGameUpload(context.Background(), map[string]int64{"snes": 1}, action)
	if err == nil || !strings.Contains(err.Error(), "no local path") {
		t.Fatalf("err = %v, want a no-local-path error", err)
	}
}

func TestPerformGameUpload_RejectsPathOutsideRoot(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)
	outside := filepath.Join(t.TempDir(), "Escape.zip")
	writeFile(t, outside, []byte("x"))

	action := &model.GameAction{LocalGame: model.Game{Platform: "snes", Path: outside, SizeBytes: 1}}
	err := eng.performGameUpload(context.Background(), map[string]int64{"snes": 1}, action)
	if err == nil {
		t.Fatal("expected a path-safety error")
	}
}

func TestPerformGameUpload_StatFailsForMissingFile(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)
	action := &model.GameAction{LocalGame: model.Game{Platform: "snes", Path: filepath.Join(root, "snes", "Missing.zip"), SizeBytes: 1}}

	err := eng.performGameUpload(context.Background(), map[string]int64{"snes": 1}, action)
	if err == nil || !strings.Contains(err.Error(), "stat local ROM") {
		t.Fatalf("err = %v, want a stat error", err)
	}
}

func TestPerformGameUpload_RejectsDirectoryAsROM(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)
	dirPath := filepath.Join(root, "snes", "NotAFile")
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	action := &model.GameAction{LocalGame: model.Game{Platform: "snes", Path: dirPath, SizeBytes: 0}}
	err := eng.performGameUpload(context.Background(), map[string]int64{"snes": 1}, action)
	if err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("err = %v, want a not-a-regular-file error", err)
	}
}

func TestPerformGameUpload_OpenFailsForUnreadableFile(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root; permission bits don't block access")
	}
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)
	path := filepath.Join(root, "snes", "Game.zip")
	content := []byte("rom-bytes")
	writeFile(t, path, content)
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	defer os.Chmod(path, 0o644)

	action := &model.GameAction{LocalGame: model.Game{Platform: "snes", Path: path, SizeBytes: int64(len(content))}}
	err := eng.performGameUpload(context.Background(), map[string]int64{"snes": 1}, action)
	if err == nil || !strings.Contains(err.Error(), "opening local ROM") {
		t.Fatalf("err = %v, want an opening error", err)
	}
}

func TestPerformGameDownload_RequiresRemoteFileName(t *testing.T) {
	eng := newTestEngineNoServer(t, t.TempDir())
	_, err := eng.performGameDownload(context.Background(), &model.GameAction{Platform: "snes"})
	if err == nil || !strings.Contains(err.Error(), "no remote file name") {
		t.Fatalf("err = %v, want a no-remote-file-name error", err)
	}
}

func TestPerformGameDownload_UnknownPlatformErrors(t *testing.T) {
	eng := newTestEngineNoServer(t, t.TempDir())
	_, err := eng.performGameDownload(context.Background(), &model.GameAction{Platform: "not-a-real-platform", RemoteFileName: "Game.zip"})
	if err == nil || !strings.Contains(err.Error(), "no known ArkOS folder") {
		t.Fatalf("err = %v, want an unknown-platform error", err)
	}
}

func TestPerformGameDownload_RejectsEscapingRemoteFileName(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)
	_, err := eng.performGameDownload(context.Background(), &model.GameAction{Platform: "snes", RemoteFileName: "../../escape.zip"})
	if err == nil {
		t.Fatal("expected a path-safety error for an escaping remote file name")
	}
}

func TestPerformGameDownload_MkdirAllFailsWhenDestDirParentIsAFile(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)
	// "snes" resolves to a folder directly under root; block it with a
	// regular file so os.MkdirAll(destDir, ...) itself fails.
	writeFile(t, filepath.Join(root, "snes"), []byte("blocking file, not a dir"))

	_, err := eng.performGameDownload(context.Background(), &model.GameAction{Platform: "snes", RemoteFileName: "Game.zip"})
	if err == nil || !strings.Contains(err.Error(), "creating platform folder") {
		t.Fatalf("err = %v, want a platform-folder creation error", err)
	}
}

func TestPerformGameDownload_BackupCollisionWraps(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	fixedNow := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	eng := newTestEngine(t, srv, token, root, func() time.Time { return fixedNow })
	fake.romContent[1] = []byte("rom-bytes")

	destPath := filepath.Join(root, "snes", "Game.zip")
	writeFile(t, destPath, []byte("already-there"))
	collision := BackupPathFor(root, eng.backupDir, destPath, fixedNow)
	writeFile(t, collision, []byte("pre-existing backup"))

	_, err := eng.performGameDownload(context.Background(), &model.GameAction{RomID: 1, Platform: "snes", RemoteFileName: "Game.zip"})
	if err == nil || !strings.Contains(err.Error(), "replacing") {
		t.Fatalf("err = %v, want a wrapped 'replacing' error", err)
	}
}

func TestPerformGameDownload_CreateTempFailsWhenDirUnwritable(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root; permission bits don't block writes")
	}
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)
	destDir := filepath.Join(root, "snes")
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.Chmod(destDir, 0o500); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	defer os.Chmod(destDir, 0o755)

	_, err := eng.performGameDownload(context.Background(), &model.GameAction{Platform: "snes", RemoteFileName: "Game.zip"})
	if err == nil || !strings.Contains(err.Error(), "creating temp file") {
		t.Fatalf("err = %v, want a temp-file creation error", err)
	}
}

func TestPerformGameDownload_FetchFailurePropagates(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	eng := newTestEngine(t, srv, token, t.TempDir(), time.Now)

	// No romContent registered for rom_id 1 -> fake server 404s.
	_, err := eng.performGameDownload(context.Background(), &model.GameAction{RomID: 1, Platform: "snes", RemoteFileName: "Game.zip"})
	if err == nil || !strings.Contains(err.Error(), "downloading ROM") {
		t.Fatalf("err = %v, want a wrapped download error", err)
	}
}

func TestPerformGameDownload_CancelledRightAfterVerification_DiscardsResult(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	root := t.TempDir()
	eng := newTestEngine(t, srv, token, root, time.Now)
	fake.romContent[1] = []byte("rom-bytes")

	_, err := eng.performGameDownload(alwaysErrCtx{context.Background()}, &model.GameAction{RomID: 1, Platform: "snes", RemoteFileName: "Game.zip"})
	if err == nil {
		t.Fatal("expected the cancellation to be surfaced as an error")
	}
	if _, statErr := os.Stat(filepath.Join(root, "snes", "Game.zip")); statErr == nil {
		t.Fatal("the ROM must not have been placed despite cancellation at the finish line")
	}
}
