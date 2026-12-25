package mapping

import (
	"path/filepath"
	"testing"
)

func TestScanArcadeShortName_NvramSubfolder(t *testing.T) {
	folder := t.TempDir()
	writeFile(t, filepath.Join(folder, "nvram", "mslug.nv"), "nvram-data")
	writeFile(t, filepath.Join(folder, "hi", "mslug.hi"), "hiscore-data") // must be excluded
	writeFile(t, filepath.Join(folder, "mslug.zip"), "rom")

	saves, errs := ScanArcadeShortName(folder, "arcade")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(saves) != 1 {
		t.Fatalf("got %d saves, want 1 (hi/ must be excluded): %+v", len(saves), saves)
	}
	if saves[0].MatchKey != "mslug" {
		t.Errorf("MatchKey = %q, want the short/set name \"mslug\"", saves[0].MatchKey)
	}
}

func TestScanArcadeShortName_TopLevelCPS(t *testing.T) {
	folder := t.TempDir()
	writeFile(t, filepath.Join(folder, "sf2.nv"), "cps1-nvram")
	writeFile(t, filepath.Join(folder, "ssf2t.fs"), "cps3-flash")

	saves, errs := ScanArcadeShortName(folder, "arcade")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(saves) != 2 {
		t.Fatalf("got %d saves, want 2", len(saves))
	}
}

func TestScanArcadeShortName_ZeroByteSaveSkippedWithError(t *testing.T) {
	folder := t.TempDir()
	writeFile(t, filepath.Join(folder, "mslug.nv"), "") // 0 bytes: unwritten placeholder

	saves, errs := ScanArcadeShortName(folder, "arcade")
	if len(saves) != 0 {
		t.Fatalf("got %d saves, want 0 (0-byte save must be skipped): %+v", len(saves), saves)
	}
	if len(errs) != 1 {
		t.Fatalf("got %d errs, want 1 explaining the skip: %v", len(errs), errs)
	}
}

func TestScanArcadeShortName_FolderIsAFile(t *testing.T) {
	// Passing a path that exists but is a regular file (not a directory)
	// makes os.ReadDir fail with an error that is NOT os.IsNotExist,
	// exercising the "reading %s" error-reporting branch distinct from
	// the "missing folder, not an error" case.
	root := t.TempDir()
	notADir := filepath.Join(root, "not-a-dir")
	writeFile(t, notADir, "actually a file")

	saves, errs := ScanArcadeShortName(notADir, "arcade")
	if len(saves) != 0 {
		t.Fatalf("got %d saves, want 0: %+v", len(saves), saves)
	}
	if len(errs) == 0 {
		t.Fatal("expected at least one error reading a folder path that is actually a file")
	}
}

func TestScanArcadeShortName_MatchKeyIsNotDisplayName(t *testing.T) {
	// The whole point of this convention: the match key is the short/zip
	// name, never a "pretty" display name — there is no display name
	// anywhere in this scanner's input at all, which is itself the point.
	folder := t.TempDir()
	writeFile(t, filepath.Join(folder, "nvram", "kof98.nv"), "x")
	saves, _ := ScanArcadeShortName(folder, "arcade")
	if len(saves) != 1 || saves[0].MatchKey != "kof98" {
		t.Fatalf("got %+v", saves)
	}
}
