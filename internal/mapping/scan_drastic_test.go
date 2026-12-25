package mapping

import (
	"path/filepath"
	"testing"

	"arksync/internal/model"
)

func TestScanDraStic_Basic(t *testing.T) {
	ndsRoot := t.TempDir()
	writeFile(t, filepath.Join(ndsRoot, "Pokemon - Diamond.nds"), "rom")
	writeFile(t, filepath.Join(ndsRoot, "backup", "Pokemon - Diamond.dsv"), "save")
	// Save states and other subfolders must not be scanned.
	writeFile(t, filepath.Join(ndsRoot, "savestates", "Pokemon - Diamond_0.dss"), "state")
	writeFile(t, filepath.Join(ndsRoot, "cheats", "Pokemon - Diamond.cheat"), "cheat")

	saves, errs := ScanDraStic(ndsRoot, "nds")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(saves) != 1 {
		t.Fatalf("got %d saves, want 1: %+v", len(saves), saves)
	}
	s := saves[0]
	if s.MatchKey != "Pokemon - Diamond" {
		t.Errorf("MatchKey = %q", s.MatchKey)
	}
	if s.Convention != model.ConventionDraStic {
		t.Errorf("Convention = %q, want drastic", s.Convention)
	}
}

func TestScanDraStic_NoBackupDir(t *testing.T) {
	ndsRoot := t.TempDir()
	saves, errs := ScanDraStic(ndsRoot, "nds")
	if len(saves) != 0 || len(errs) != 0 {
		t.Fatalf("expected no saves/errors when backup/ doesn't exist, got saves=%v errs=%v", saves, errs)
	}
}

func TestScanDraStic_SkipsSubdirAndNonDsvFilesInBackup(t *testing.T) {
	ndsRoot := t.TempDir()
	writeFile(t, filepath.Join(ndsRoot, "backup", "Pokemon - Diamond.dsv"), "save")
	writeFile(t, filepath.Join(ndsRoot, "backup", "subdir", "nested.dsv"), "should not be scanned (non-recursive)")
	writeFile(t, filepath.Join(ndsRoot, "backup", "notes.txt"), "not a save")

	saves, errs := ScanDraStic(ndsRoot, "nds")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(saves) != 1 || saves[0].MatchKey != "Pokemon - Diamond" {
		t.Fatalf("got %+v, want exactly one save (subdir and non-.dsv files must be skipped)", saves)
	}
}

func TestScanDraStic_ZeroByteSaveSkippedWithError(t *testing.T) {
	ndsRoot := t.TempDir()
	writeFile(t, filepath.Join(ndsRoot, "backup", "Empty Game.dsv"), "")

	saves, errs := ScanDraStic(ndsRoot, "nds")
	if len(saves) != 0 {
		t.Fatalf("got %d saves, want 0 (0-byte save must be skipped): %+v", len(saves), saves)
	}
	if len(errs) != 1 {
		t.Fatalf("got %d errs, want 1 explaining the skip: %v", len(errs), errs)
	}
}

func TestScanDraStic_BackupPathIsAFile(t *testing.T) {
	ndsRoot := t.TempDir()
	// backup/ exists but is a regular file, not a directory: os.ReadDir
	// fails with an error that is NOT os.IsNotExist.
	writeFile(t, filepath.Join(ndsRoot, "backup"), "not a directory")

	saves, errs := ScanDraStic(ndsRoot, "nds")
	if len(saves) != 0 {
		t.Fatalf("got %d saves, want 0: %+v", len(saves), saves)
	}
	if len(errs) != 1 {
		t.Fatalf("got %d errs, want 1 explaining backup/ isn't a directory: %v", len(errs), errs)
	}
}
