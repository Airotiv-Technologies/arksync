package syncengine

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"arksync/internal/model"
)

func TestExecuteGames_UploadDownloadNoOp(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	uploadContent := []byte("homebrew-rom-bytes")
	writeFile(t, filepath.Join(root, "snes", "Homebrew Demo.zip"), uploadContent)
	writeFile(t, filepath.Join(root, "snes", "Chrono Trigger.zip"), []byte("already-synced"))

	downloadContent := []byte("secret-of-mana-bytes")
	fake.roms = []romWire{
		{ID: 1, Platform: "snes", FileName: "Chrono Trigger.zip"},
		{ID: 2, Platform: "snes", FileName: "Secret of Mana.zip"},
	}
	fake.romContent[2] = downloadContent
	fake.platforms = []platformWireForTest{{ID: 42, Slug: "snes"}}

	eng := newTestEngine(t, srv, token, root, time.Now)

	buildResult, err := eng.BuildGamePlan(context.Background())
	if err != nil {
		t.Fatalf("BuildGamePlan: %v", err)
	}
	if len(buildResult.Plan.Actions) != 3 {
		t.Fatalf("got %d actions, want 3: %+v", len(buildResult.Plan.Actions), buildResult.Plan.Actions)
	}

	result, err := eng.ExecuteGames(context.Background(), buildResult.Plan)
	if err != nil {
		t.Fatalf("ExecuteGames: %v", err)
	}
	if result.Succeeded != 3 || result.Failed != 0 || result.Skipped != 0 {
		t.Fatalf("result = %+v, want 3 succeeded", result)
	}

	// Upload: verify the chunked-upload fake received the exact content and
	// was told the resolved RomM platform_id (42, not the slug).
	uploadID, ok := fake.soleROMUploadID()
	if !ok {
		t.Fatalf("expected exactly one upload session")
	}
	assembled, ok := fake.assembledROMUpload(uploadID)
	if !ok || !bytes.Equal(assembled, uploadContent) {
		t.Fatalf("uploaded content = %q (ok=%v), want %q", assembled, ok, uploadContent)
	}
	fake.mu.Lock()
	up := fake.romUploads[uploadID]
	fake.mu.Unlock()
	if up.platformID != 42 {
		t.Errorf("uploaded platformID = %d, want 42", up.platformID)
	}
	if up.fileName != "Homebrew Demo.zip" {
		t.Errorf("uploaded fileName = %q, want %q", up.fileName, "Homebrew Demo.zip")
	}
	if !up.completed {
		t.Errorf("expected the upload session to be completed")
	}

	// Download: verify the file landed on disk with the right content.
	downloadedPath := filepath.Join(root, "snes", "Secret of Mana.zip")
	got, err := os.ReadFile(downloadedPath)
	if err != nil {
		t.Fatalf("reading downloaded ROM: %v", err)
	}
	if !bytes.Equal(got, downloadContent) {
		t.Fatalf("downloaded content = %q, want %q", got, downloadContent)
	}

	// No-op action must not have touched anything.
	for i := range buildResult.Plan.Actions {
		a := &buildResult.Plan.Actions[i]
		if a.Decision == model.DecisionNoOp && a.Status != model.ActionSucceeded {
			t.Errorf("no_op action %q: Status = %q, want succeeded", a.Game, a.Status)
		}
	}
}

func TestExecuteGames_DownloadVerifiesMD5(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	content := []byte("verified-content")
	fake.roms = []romWire{{ID: 1, Platform: "gba", FileName: "Pokemon Emerald.zip"}}
	fake.romContent[1] = content

	eng := newTestEngine(t, srv, token, root, time.Now)
	buildResult, err := eng.BuildGamePlan(context.Background())
	if err != nil {
		t.Fatalf("BuildGamePlan: %v", err)
	}
	// Corrupt the expected hash on the one download action so the
	// post-transfer check must reject it.
	for i := range buildResult.Plan.Actions {
		buildResult.Plan.Actions[i].RemoteMD5Hash = "deadbeefdeadbeefdeadbeefdeadbeef"
	}

	result, err := eng.ExecuteGames(context.Background(), buildResult.Plan)
	if err != nil {
		t.Fatalf("ExecuteGames: %v", err)
	}
	if result.Failed != 1 || result.Succeeded != 0 {
		t.Fatalf("result = %+v, want 1 failed (hash mismatch)", result)
	}
	if _, err := os.Stat(filepath.Join(root, "gba", "Pokemon Emerald.zip")); !os.IsNotExist(err) {
		t.Fatalf("a hash-mismatched download must never be written to disk")
	}
}

func TestExecuteGames_SkipsMultiFileDownload(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	fake.roms = []romWire{{ID: 1, Platform: "psx", FileName: "Multi Disc Game.zip", HasMultipleFiles: true}}

	eng := newTestEngine(t, srv, token, root, time.Now)
	buildResult, err := eng.BuildGamePlan(context.Background())
	if err != nil {
		t.Fatalf("BuildGamePlan: %v", err)
	}

	result, err := eng.ExecuteGames(context.Background(), buildResult.Plan)
	if err != nil {
		t.Fatalf("ExecuteGames: %v", err)
	}
	if result.Skipped != 1 || result.Succeeded != 0 || result.Failed != 0 {
		t.Fatalf("result = %+v, want 1 skipped", result)
	}
	if buildResult.Plan.Actions[0].Err == "" {
		t.Errorf("expected a human-readable reason for skipping a multi-file ROM")
	}
}

func TestExecuteGames_UploadFailsWithoutMatchingPlatform(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "snes", "Homebrew.zip"), []byte("rom"))
	// No matching platform configured on RomM for "snes".
	fake.platforms = []platformWireForTest{{ID: 1, Slug: "gba"}}

	eng := newTestEngine(t, srv, token, root, time.Now)
	buildResult, err := eng.BuildGamePlan(context.Background())
	if err != nil {
		t.Fatalf("BuildGamePlan: %v", err)
	}
	result, err := eng.ExecuteGames(context.Background(), buildResult.Plan)
	if err != nil {
		t.Fatalf("ExecuteGames: %v", err)
	}
	if result.Failed != 1 {
		t.Fatalf("result = %+v, want 1 failed (no RomM platform for snes)", result)
	}
	if len(fake.romUploads) != 0 {
		t.Fatalf("expected no upload session to be started when the platform can't be resolved")
	}
}

func TestExecuteGames_UploadRejectsChangedLocalFile(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	path := filepath.Join(root, "snes", "Homebrew.zip")
	writeFile(t, path, []byte("original"))
	fake.platforms = []platformWireForTest{{ID: 1, Slug: "snes"}}

	eng := newTestEngine(t, srv, token, root, time.Now)
	buildResult, err := eng.BuildGamePlan(context.Background())
	if err != nil {
		t.Fatalf("BuildGamePlan: %v", err)
	}

	// Mutate the file on disk after the plan was built but before executing.
	writeFile(t, path, []byte("a completely different, longer length of content"))

	result, err := eng.ExecuteGames(context.Background(), buildResult.Plan)
	if err != nil {
		t.Fatalf("ExecuteGames: %v", err)
	}
	if result.Failed != 1 {
		t.Fatalf("result = %+v, want 1 failed (size changed since plan was built)", result)
	}
}

func TestExecuteGames_PlatformListFailure_PreservesOtherActionsResults(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	// A download (no platform lookup needed) alongside a local-only ROM
	// (needs a platform lookup, which this test makes fail by never
	// registering /api/platforms' auth-protected response — checkAuth
	// rejects every request once failAuth is set).
	writeFile(t, filepath.Join(root, "snes", "Homebrew.zip"), []byte("rom"))
	fake.roms = []romWire{{ID: 1, Platform: "gba", FileName: "Game.zip"}}
	fake.romContent[1] = []byte("content")

	eng := newTestEngine(t, srv, token, root, time.Now)
	buildResult, err := eng.BuildGamePlan(context.Background())
	if err != nil {
		t.Fatalf("BuildGamePlan: %v", err)
	}
	if len(buildResult.Plan.Actions) != 2 {
		t.Fatalf("got %d actions, want 2", len(buildResult.Plan.Actions))
	}

	fake.mu.Lock()
	fake.failAuth = true // makes ListPlatforms (and everything else) fail from here on
	fake.mu.Unlock()

	result, err := eng.ExecuteGames(context.Background(), buildResult.Plan)
	if err != nil {
		t.Fatalf("ExecuteGames: %v (must not abort the whole run over one action's platform lookup failing)", err)
	}
	// The download action also fails here (failAuth rejects FetchROMContent
	// too), but the point under test is that ExecuteGames still returns a
	// real result with both actions individually marked, rather than
	// discarding everything via a top-level error return.
	if result.Failed != 2 {
		t.Fatalf("result = %+v, want 2 failed (both actions individually marked, not a nil result)", result)
	}
	for i := range buildResult.Plan.Actions {
		a := &buildResult.Plan.Actions[i]
		if a.Status != model.ActionFailed || a.Err == "" {
			t.Errorf("action %q: Status=%q Err=%q, want ActionFailed with a reason", a.Game, a.Status, a.Err)
		}
	}
}

func TestExecuteGames_CancellationStopsBeforeNextAction(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	fake.roms = []romWire{{ID: 1, Platform: "gba", FileName: "Game.zip"}}
	fake.romContent[1] = []byte("content")

	eng := newTestEngine(t, srv, token, root, time.Now)
	buildResult, err := eng.BuildGamePlan(context.Background())
	if err != nil {
		t.Fatalf("BuildGamePlan: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := eng.ExecuteGames(ctx, buildResult.Plan)
	if err != nil {
		t.Fatalf("ExecuteGames: %v", err)
	}
	if result.Succeeded != 0 || result.Failed != 0 || result.Skipped != 0 {
		t.Fatalf("result = %+v, want nothing attempted after cancellation", result)
	}
	if buildResult.Plan.Actions[0].Status != model.ActionPending {
		t.Errorf("action Status = %q, want still pending (never started)", buildResult.Plan.Actions[0].Status)
	}
}
