package syncengine

import (
	"path/filepath"
	"testing"
)

func TestScanLocalGames_SkipsNonDirTopLevelEntries(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "stray-file.txt"), []byte("not a platform folder"))

	games, errs := ScanLocalGames(ScanOptions{EASYROMSRoot: root})
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(games) != 0 {
		t.Fatalf("games = %v, want none", games)
	}
}
