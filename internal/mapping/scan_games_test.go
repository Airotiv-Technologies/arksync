package mapping

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"arksync/internal/model"
)

func TestScanGames_BasicDiscovery(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "Super Mario World.zip"), "rom-bytes")
	writeFile(t, filepath.Join(root, "Super Mario World.srm"), "save-bytes") // must be excluded
	writeFile(t, filepath.Join(root, "Super Mario World.state"), "state")   // must be excluded
	writeFile(t, filepath.Join(root, "gamelist.xml"), "<xml/>")             // metadata, must be excluded

	games, errs := ScanGames(root, "snes")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(games) != 1 {
		t.Fatalf("got %d games, want 1: %+v", len(games), games)
	}
	g := games[0]
	if g.MatchKey != "Super Mario World" {
		t.Errorf("MatchKey = %q, want %q", g.MatchKey, "Super Mario World")
	}
	if g.FileName != "Super Mario World.zip" {
		t.Errorf("FileName = %q, want %q", g.FileName, "Super Mario World.zip")
	}
	if g.Platform != "snes" {
		t.Errorf("Platform = %q, want snes", g.Platform)
	}
	if g.SizeBytes != int64(len("rom-bytes")) {
		t.Errorf("SizeBytes = %d, want %d", g.SizeBytes, len("rom-bytes"))
	}
}

func TestScanGames_RecursesIntoCuratedSubfolders(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "Pokemon - (Germany)", "Deeper Still")
	writeFile(t, filepath.Join(nested, "Pokemon Red.zip"), "rom")

	games, errs := ScanGames(root, "gba")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(games) != 1 || games[0].MatchKey != "Pokemon Red" {
		t.Fatalf("got %+v, want one game matching \"Pokemon Red\"", games)
	}
}

func TestScanGames_SkipsArcadeSaveSubfoldersAndTopLevelExtensions(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "mslug.zip"), "rom")
	writeFile(t, filepath.Join(root, "nvram", "mslug.nv"), "save")
	writeFile(t, filepath.Join(root, "hi", "mslug.hi"), "hiscore")
	writeFile(t, filepath.Join(root, "cps1set.zip"), "rom2")
	writeFile(t, filepath.Join(root, "cps1set.nv"), "save-at-top-level")

	games, errs := ScanGames(root, "arcade")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	keys := gameMatchKeys(games)
	if len(keys) != 2 || keys[0] != "cps1set" || keys[1] != "mslug" {
		t.Fatalf("got %v, want exactly [cps1set mslug]", keys)
	}
}

func TestScanGames_SkipsDraSticSubfolders(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "Pokemon Diamond.nds"), "rom")
	writeFile(t, filepath.Join(root, "backup", "Pokemon Diamond.dsv"), "save")
	writeFile(t, filepath.Join(root, "savestates", "Pokemon Diamond_0.dss"), "state")
	writeFile(t, filepath.Join(root, "cheats", "Pokemon Diamond.ini"), "cheat")

	games, errs := ScanGames(root, "nds")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(games) != 1 || games[0].MatchKey != "Pokemon Diamond" {
		t.Fatalf("got %+v, want exactly one game \"Pokemon Diamond\"", games)
	}
}

func TestScanGames_SkipsPPSSPPSaveDataTree(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "Some Game.iso"), "rom")
	writeFile(t, filepath.Join(root, "ppsspp", "PSP", "SAVEDATA", "ULUS10015GUI", "param.sfo"), "save")

	games, errs := ScanGames(root, "psp")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(games) != 1 || games[0].MatchKey != "Some Game" {
		t.Fatalf("got %+v, want exactly one game \"Some Game\"", games)
	}
}

func TestScanGames_SkipsMetadataImageDirs(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "downloaded_images", "Game.png"), "img")
	writeFile(t, filepath.Join(root, "Game.zip"), "rom")

	games, _ := ScanGames(root, "snes")
	if len(games) != 1 || games[0].Path != filepath.Join(root, "Game.zip") {
		t.Fatalf("got %+v, want exactly one game at %s", games, filepath.Join(root, "Game.zip"))
	}
}

func TestScanGames_SkipsSymlinkToDirectory(t *testing.T) {
	root := t.TempDir()
	targetDir := t.TempDir()
	writeFile(t, filepath.Join(root, "Real Game.zip"), "rom")
	linkPath := filepath.Join(root, "weird-link.zip")
	if err := os.Symlink(targetDir, linkPath); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	games, errs := ScanGames(root, "snes")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(games) != 1 || games[0].MatchKey != "Real Game" {
		t.Fatalf("got %+v, want exactly the real game (a symlink resolving to a directory must be skipped, not treated as a ROM)", games)
	}
}

func TestScanGames_BrokenSymlinkReportsStatError(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "Real Game.zip"), "rom")
	linkPath := filepath.Join(root, "broken-link.zip")
	if err := os.Symlink(filepath.Join(root, "does-not-exist"), linkPath); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	games, errs := ScanGames(root, "snes")
	if len(errs) == 0 {
		t.Fatal("expected an error for a broken symlink's failed stat")
	}
	if len(games) != 1 || games[0].MatchKey != "Real Game" {
		t.Fatalf("got %+v, want the real game still found despite the broken symlink", games)
	}
}

func TestScanGames_UnreadableSubdirReportsErrorAndContinues(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: permission bits don't block root's own readdir")
	}
	root := t.TempDir()
	blocked := filepath.Join(root, "blocked")
	writeFile(t, filepath.Join(blocked, "Hidden Game.zip"), "rom")
	if err := os.Chmod(blocked, 0o000); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { os.Chmod(blocked, 0o755) })
	writeFile(t, filepath.Join(root, "Other Game.zip"), "rom")

	games, errs := ScanGames(root, "snes")
	if len(errs) == 0 {
		t.Fatal("expected a walk error for the unreadable subdirectory")
	}
	found := false
	for _, g := range games {
		if g.MatchKey == "Other Game" {
			found = true
		}
	}
	if !found {
		t.Errorf("got %+v, want the sibling game still found despite the blocked subdir", games)
	}
}

func TestScanGames_EmptyRoot(t *testing.T) {
	root := t.TempDir()
	games, errs := ScanGames(root, "snes")
	if len(games) != 0 || len(errs) != 0 {
		t.Fatalf("expected no games/errors for an empty folder, got games=%v errs=%v", games, errs)
	}
}

func gameMatchKeys(games []model.Game) []string {
	keys := make([]string, 0, len(games))
	for _, g := range games {
		keys = append(keys, g.MatchKey)
	}
	sort.Strings(keys)
	return keys
}
