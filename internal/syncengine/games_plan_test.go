package syncengine

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"arksync/internal/model"
)

func TestScanLocalGames_FindsROMsAcrossPlatforms(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "snes", "Super Mario World.zip"), []byte("rom"))
	writeFile(t, filepath.Join(root, "snes", "Super Mario World.srm"), []byte("save")) // excluded
	writeFile(t, filepath.Join(root, "mame2003", "mslug.zip"), []byte("rom"))
	writeFile(t, filepath.Join(root, "mame2003", "nvram", "mslug.nv"), []byte("save")) // excluded
	writeFile(t, filepath.Join(root, "bios", "scph1001.bin"), []byte("bios"))          // unknown folder, excluded
	writeFile(t, filepath.Join(root, "ports", "doom.sh"), []byte("script"))            // RomMSlug "", excluded
	writeFile(t, filepath.Join(root, "dreamcast", "Game.gdi"), []byte("gdi"))          // deliberately excluded

	games, errs := ScanLocalGames(ScanOptions{EASYROMSRoot: root})
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(games) != 2 {
		t.Fatalf("got %d games, want 2: %+v", len(games), games)
	}
	byKey := map[string]model.Game{}
	for _, g := range games {
		byKey[g.MatchKey] = g
	}
	if g, ok := byKey["Super Mario World"]; !ok || g.Platform != "snes" {
		t.Errorf("missing/misattributed Super Mario World: %+v (ok=%v)", g, ok)
	}
	if g, ok := byKey["mslug"]; !ok || g.Platform != "arcade" {
		t.Errorf("missing/misattributed mslug: %+v (ok=%v)", g, ok)
	}
}

func TestScanLocalGames_MissingRoot(t *testing.T) {
	_, errs := ScanLocalGames(ScanOptions{EASYROMSRoot: filepath.Join(t.TempDir(), "does-not-exist")})
	if len(errs) != 1 {
		t.Fatalf("expected exactly one fatal error, got %v", errs)
	}
}

func TestBuildGamePlan_UploadDownloadNoOp(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	// Present locally and on RomM: no_op.
	writeFile(t, filepath.Join(root, "snes", "Chrono Trigger.zip"), []byte("rom"))
	// Present locally only: upload.
	writeFile(t, filepath.Join(root, "snes", "Homebrew Demo.zip"), []byte("rom"))

	fake.roms = []romWire{
		{ID: 1, Platform: "snes", FileName: "Chrono Trigger.zip"},
		// Present on RomM only: download.
		{ID: 2, Platform: "snes", FileName: "Secret of Mana.zip"},
	}

	fixedNow := time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC)
	eng := newTestEngine(t, srv, token, root, func() time.Time { return fixedNow })

	result, err := eng.BuildGamePlan(context.Background())
	if err != nil {
		t.Fatalf("BuildGamePlan: %v", err)
	}
	if len(result.Plan.Actions) != 3 {
		t.Fatalf("got %d actions, want 3: %+v", len(result.Plan.Actions), result.Plan.Actions)
	}

	byGame := map[string]model.GameAction{}
	for _, a := range result.Plan.Actions {
		byGame[a.Game] = a
	}

	noOp, ok := byGame["Chrono Trigger"]
	if !ok || noOp.Decision != model.DecisionNoOp || noOp.RomID != 1 {
		t.Errorf("Chrono Trigger: got %+v, want no_op/rom_id=1", noOp)
	}
	upload, ok := byGame["Homebrew Demo"]
	if !ok || upload.Decision != model.DecisionUpload || upload.RomID != 0 {
		t.Errorf("Homebrew Demo: got %+v, want upload/rom_id=0", upload)
	}
	if upload.LocalGame.Path == "" {
		t.Errorf("Homebrew Demo: LocalGame.Path not populated")
	}
	download, ok := byGame["Secret of Mana.zip"]
	if !ok || download.Decision != model.DecisionDownload || download.RomID != 2 {
		t.Errorf("Secret of Mana: got %+v, want download/rom_id=2", download)
	}
}

func TestBuildGamePlan_NoLocalROMsAllDownloads(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	fake.roms = []romWire{
		{ID: 1, Platform: "gba", FileName: "Pokemon Emerald.zip"},
	}

	eng := newTestEngine(t, srv, token, root, time.Now)
	result, err := eng.BuildGamePlan(context.Background())
	if err != nil {
		t.Fatalf("BuildGamePlan: %v", err)
	}
	if len(result.Plan.Actions) != 1 || result.Plan.Actions[0].Decision != model.DecisionDownload {
		t.Fatalf("got %+v, want a single download action", result.Plan.Actions)
	}
}

func TestBuildGamePlan_ExcludesDreamcastDownloads(t *testing.T) {
	const token = "rmm_test_token"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	fake.roms = []romWire{
		{ID: 1, Platform: "dc", FileName: "Shenmue.gdi"},
	}

	eng := newTestEngine(t, srv, token, root, time.Now)
	result, err := eng.BuildGamePlan(context.Background())
	if err != nil {
		t.Fatalf("BuildGamePlan: %v", err)
	}
	if len(result.Plan.Actions) != 0 {
		t.Fatalf("got %+v, want no actions (dreamcast is excluded)", result.Plan.Actions)
	}
}
