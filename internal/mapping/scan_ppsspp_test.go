package mapping

import (
	"os"
	"path/filepath"
	"testing"

	"arksync/internal/model"
)

func TestScanPPSSPPSaveData_Basic(t *testing.T) {
	pspFolder := t.TempDir()
	saveDir := filepath.Join(pspFolder, "ppsspp", "PSP", "SAVEDATA", "ULUS10015GUI")
	writeFile(t, filepath.Join(saveDir, "DATA.bin"), "save-data")
	writeFile(t, filepath.Join(saveDir, "PARAM.SFO"), "param-data")
	// ROM stays flat in psp/, not under SAVEDATA — unrelated to this scan.
	writeFile(t, filepath.Join(pspFolder, "Some Game.iso"), "rom")

	saves, errs := ScanPPSSPPSaveData(pspFolder, "psp")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(saves) != 1 {
		t.Fatalf("got %d saves, want 1: %+v", len(saves), saves)
	}
	s := saves[0]
	if s.MatchKey != "ULUS10015" {
		t.Errorf("MatchKey = %q, want GameID \"ULUS10015\" (slot suffix stripped)", s.MatchKey)
	}
	if s.Convention != model.ConventionPPSSPPSaveData {
		t.Errorf("Convention = %q", s.Convention)
	}
	if len(s.Paths) != 2 {
		t.Errorf("Paths = %v, want 2 files", s.Paths)
	}
}

func TestScanPPSSPPSaveData_NoSavedataTree(t *testing.T) {
	pspFolder := t.TempDir()
	saves, errs := ScanPPSSPPSaveData(pspFolder, "psp")
	if len(saves) != 0 || len(errs) != 0 {
		t.Fatalf("expected nothing when SAVEDATA/ doesn't exist, got saves=%v errs=%v", saves, errs)
	}
}

func TestScanPPSSPPSaveData_UnrecognizedFolderNameStillScanned(t *testing.T) {
	pspFolder := t.TempDir()
	saveDir := filepath.Join(pspFolder, "ppsspp", "PSP", "SAVEDATA", "WeirdFolderName")
	writeFile(t, filepath.Join(saveDir, "data.bin"), "x")

	saves, errs := ScanPPSSPPSaveData(pspFolder, "psp")
	if len(saves) != 1 {
		t.Fatalf("got %d saves, want 1 even for a non-title-ID-shaped folder name", len(saves))
	}
	if saves[0].MatchKey != "WeirdFolderName" {
		t.Errorf("MatchKey = %q, want fallback to full folder name", saves[0].MatchKey)
	}
	if len(errs) != 1 {
		t.Errorf("expected one informational error about the unrecognized title-ID shape, got %v", errs)
	}
}

func TestScanPPSSPPSaveData_SavedataPathIsAFile(t *testing.T) {
	pspFolder := t.TempDir()
	saveDataParent := filepath.Join(pspFolder, "ppsspp", "PSP")
	if err := os.MkdirAll(saveDataParent, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(saveDataParent, "SAVEDATA"), "not a directory")

	saves, errs := ScanPPSSPPSaveData(pspFolder, "psp")
	if len(saves) != 0 {
		t.Fatalf("got %d saves, want 0: %+v", len(saves), saves)
	}
	if len(errs) != 1 {
		t.Fatalf("got %d errs, want 1 explaining SAVEDATA isn't a directory: %v", len(errs), errs)
	}
}

func TestScanPPSSPPSaveData_OversizedSaveDataSkippedButOthersStillFound(t *testing.T) {
	pspFolder := t.TempDir()
	hugeDir := filepath.Join(pspFolder, "ppsspp", "PSP", "SAVEDATA", "ULUS10015HUGE")
	hugeFile := filepath.Join(hugeDir, "DATA.bin")
	writeFile(t, hugeFile, "x")
	// Inflate via Truncate (sparse) rather than writing real bytes — the
	// cap is checked against the running total size as files are read,
	// well before maxPPSSPPSaveBytes worth of real content would matter.
	if err := os.Truncate(hugeFile, maxPPSSPPSaveBytes+1); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	// A sibling, normal save-slot folder must still be found.
	okDir := filepath.Join(pspFolder, "ppsspp", "PSP", "SAVEDATA", "ULUS99999OK")
	writeFile(t, filepath.Join(okDir, "DATA.bin"), "fine")

	saves, errs := ScanPPSSPPSaveData(pspFolder, "psp")
	if len(errs) != 1 {
		t.Fatalf("got %d errs, want 1 for the oversized save-data folder: %v", len(errs), errs)
	}
	if len(saves) != 1 || saves[0].MatchKey != "ULUS99999" {
		t.Fatalf("got %+v, want exactly the sibling ULUS99999 save", saves)
	}
}

func TestScanPPSSPPSaveData_SkipsSymlinkToDirectoryInsideSaveSlot(t *testing.T) {
	pspFolder := t.TempDir()
	saveDir := filepath.Join(pspFolder, "ppsspp", "PSP", "SAVEDATA", "ULUS10015GUI")
	writeFile(t, filepath.Join(saveDir, "DATA.bin"), "real-data")
	otherDir := t.TempDir()
	if err := os.Symlink(otherDir, filepath.Join(saveDir, "weird-subdir")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	saves, errs := ScanPPSSPPSaveData(pspFolder, "psp")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(saves) != 1 || len(saves[0].Paths) != 1 {
		t.Fatalf("got %+v, want exactly 1 save with 1 path (the symlinked dir must be skipped, not read as a file)", saves)
	}
}

func TestScanPPSSPPSaveData_SkipsTopLevelFileInSavedata(t *testing.T) {
	pspFolder := t.TempDir()
	saveDataDir := filepath.Join(pspFolder, "ppsspp", "PSP", "SAVEDATA")
	writeFile(t, filepath.Join(saveDataDir, "stray-file.txt"), "not a save-slot folder")
	writeFile(t, filepath.Join(saveDataDir, "ULUS10015GUI", "DATA.bin"), "save")

	saves, errs := ScanPPSSPPSaveData(pspFolder, "psp")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(saves) != 1 || saves[0].MatchKey != "ULUS10015" {
		t.Fatalf("got %+v, want exactly one save (the stray top-level file must be skipped)", saves)
	}
}

func TestHashSaveDataDir_SkipsRealSubdirectory(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "DATA.bin"), "save")
	if err := os.MkdirAll(filepath.Join(root, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "subdir", "nested.bin"), "should not be included")

	paths, _, _, _, err := hashSaveDataDir(root)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(paths) != 1 {
		t.Fatalf("got %d paths, want 1 (a real subdirectory must be skipped): %v", len(paths), paths)
	}
}

func TestHashSaveDataDir_BrokenSymlinkReportsStatError(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink(filepath.Join(root, "does-not-exist"), filepath.Join(root, "broken")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	_, _, _, _, err := hashSaveDataDir(root)
	if err == nil {
		t.Fatal("expected a stat error for a broken symlink")
	}
}

func TestHashSaveDataDir_UnreadableFileReportsReadError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: permission bits don't block root's own open()")
	}
	root := t.TempDir()
	path := filepath.Join(root, "DATA.bin")
	writeFile(t, path, "save")
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { os.Chmod(path, 0o644) })

	_, _, _, _, err := hashSaveDataDir(root)
	if err == nil {
		t.Fatal("expected a read error for a file with no read permission")
	}
}

func TestHashSaveDataDir_NonexistentDir(t *testing.T) {
	root := t.TempDir()
	_, _, _, _, err := hashSaveDataDir(filepath.Join(root, "does-not-exist"))
	if err == nil {
		t.Fatal("expected an error for a nonexistent save-data directory")
	}
}

func TestScanPPSSPPSaveData_EmptySlotFolderSkipped(t *testing.T) {
	pspFolder := t.TempDir()
	saveDir := filepath.Join(pspFolder, "ppsspp", "PSP", "SAVEDATA", "ULUS10015EMPTY")
	if err := os.MkdirAll(saveDir, 0o755); err != nil {
		t.Fatal(err)
	}
	saves, errs := ScanPPSSPPSaveData(pspFolder, "psp")
	if len(saves) != 0 || len(errs) != 0 {
		t.Fatalf("expected an empty slot folder to be skipped silently, got saves=%v errs=%v", saves, errs)
	}
}
