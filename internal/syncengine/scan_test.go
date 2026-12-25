package syncengine

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"arksync/internal/model"
)

// duckstationImageFixture / emptyRootImageFixture reuse the REAL ext4
// images already built for internal/mapping/ext4 and internal/mapping (see
// those packages' own test files for how they were generated) rather than
// hand-crafting a second copy — these are read-only fixtures this package
// doesn't own, just reads.
func duckstationImageFixture(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("..", "mapping", "ext4", "testdata", "duckstation_root.img"))
	if err != nil {
		t.Fatalf("resolving fixture path: %v", err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("fixture not found at %s: %v", p, err)
	}
	return p
}

func emptyRootImageFixture(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("..", "mapping", "testdata", "empty_root.img"))
	if err != nil {
		t.Fatalf("resolving fixture path: %v", err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("fixture not found at %s: %v", p, err)
	}
	return p
}

func TestScanLocal_MissingRootIsFatal(t *testing.T) {
	saves, errs := ScanLocal(ScanOptions{EASYROMSRoot: filepath.Join(t.TempDir(), "does-not-exist")})
	if saves != nil {
		t.Errorf("saves = %v, want nil on a fatal error", saves)
	}
	if len(errs) != 1 {
		t.Fatalf("errs = %v, want exactly one fatal error", errs)
	}
}

func TestScanLocal_SkipsNonDirTopLevelEntries(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "stray-file.txt"), []byte("not a platform folder"))

	saves, errs := ScanLocal(ScanOptions{EASYROMSRoot: root})
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(saves) != 0 {
		t.Fatalf("saves = %v, want none", saves)
	}
}

func TestScanLocal_SkipsUnknownFolders(t *testing.T) {
	root := t.TempDir()
	// "bios" isn't in mapping.PlatformTable at all.
	writeFile(t, filepath.Join(root, "bios", "scph1001.bin"), []byte("bios"))

	saves, errs := ScanLocal(ScanOptions{EASYROMSRoot: root})
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(saves) != 0 {
		t.Fatalf("saves = %v, want none for an unmapped folder", saves)
	}
}

func TestScanLocal_SkipsKnownFolderWithNoSaveConvention(t *testing.T) {
	root := t.TempDir()
	// "scummvm" is in PlatformTable with Conventions: nil — a known folder
	// that deliberately has no save convention to scan.
	writeFile(t, filepath.Join(root, "scummvm", "gamelist.xml"), []byte("<xml/>"))

	saves, errs := ScanLocal(ScanOptions{EASYROMSRoot: root})
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(saves) != 0 {
		t.Fatalf("saves = %v, want none for a no-convention folder", saves)
	}
}

func TestScanLocal_FindsArcadeShortNameSaves(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "mame2003", "mslug.nv"), []byte("arcade-save"))

	saves, errs := ScanLocal(ScanOptions{EASYROMSRoot: root})
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(saves) != 1 || saves[0].Platform != "arcade" {
		t.Fatalf("saves = %+v, want one arcade save", saves)
	}
}

func TestScanLocal_FindsPPSSPPSaveDataSaves(t *testing.T) {
	root := t.TempDir()
	// psp/ uses both ConventionRetroArchFlat and ConventionPPSSPPSaveData;
	// this exercises the latter's scanner specifically.
	writeFile(t, filepath.Join(root, "psp", "ppsspp", "PSP", "SAVEDATA", "ULUS12345GAME", "DATA.BIN"), []byte("savedata"))

	saves, errs := ScanLocal(ScanOptions{EASYROMSRoot: root})
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	found := false
	for _, s := range saves {
		if s.Convention == model.ConventionPPSSPPSaveData {
			found = true
		}
	}
	if !found {
		t.Fatalf("saves = %+v, want at least one PPSSPPSaveData save", saves)
	}
}

func TestScanLocal_FindsRetroArchFlatSaves(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "snes", "Game.srm"), []byte("save-bytes"))

	saves, errs := ScanLocal(ScanOptions{EASYROMSRoot: root})
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(saves) != 1 || saves[0].Platform != "snes" {
		t.Fatalf("saves = %+v, want one snes save", saves)
	}
}

// TestScanLocal_PermissionDeniedFileIsAWarningNotFatal covers the
// non-fatal-warning path (DOC-SYN01.md 7.1): one unreadable save file must
// not hide every other save on the card.
func TestScanLocal_PermissionDeniedFileIsAWarningNotFatal(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root; permission bits don't block traversal")
	}
	root := t.TempDir()
	blockedDir := filepath.Join(root, "snes", "locked")
	writeFile(t, filepath.Join(blockedDir, "Game.srm"), []byte("save-bytes"))
	writeFile(t, filepath.Join(root, "gba", "Other.srm"), []byte("other-save"))

	if err := os.Chmod(blockedDir, 0o000); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	defer os.Chmod(blockedDir, 0o755)

	saves, errs := ScanLocal(ScanOptions{EASYROMSRoot: root})
	if len(errs) == 0 {
		t.Fatal("expected a non-fatal warning for the unreadable subfolder, got none")
	}
	found := false
	for _, s := range saves {
		if s.Platform == "gba" {
			found = true
		}
	}
	if !found {
		t.Fatalf("saves = %+v, want the gba save still found despite the snes error", saves)
	}
}

func TestScanLocal_RootPartitionImageDisabledByDefault(t *testing.T) {
	root := t.TempDir()
	saves, errs := ScanLocal(ScanOptions{EASYROMSRoot: root})
	if len(errs) != 0 || len(saves) != 0 {
		t.Fatalf("saves=%v errs=%v, want none with no RootPartitionImage configured", saves, errs)
	}
}

func TestScanLocal_RootPartitionImage_RealFixtureAddsDuckStationSaves(t *testing.T) {
	root := t.TempDir()
	saves, errs := ScanLocal(ScanOptions{EASYROMSRoot: root, RootPartitionImage: duckstationImageFixture(t)})
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(saves) != 2 {
		t.Fatalf("saves = %+v, want 2 DuckStation resume saves", saves)
	}
	keys := []string{saves[0].MatchKey, saves[1].MatchKey}
	sort.Strings(keys)
	if keys[0] != "SCUS-94424" || keys[1] != "SLCS-12345" {
		t.Fatalf("MatchKeys = %v, want the two fixture disc serials", keys)
	}
	for _, s := range saves {
		if s.Convention != model.ConventionDuckStationResume {
			t.Errorf("Convention = %q, want duckstation_resume", s.Convention)
		}
		if s.Platform != duckStationPlatformSlug {
			t.Errorf("Platform = %q, want %q", s.Platform, duckStationPlatformSlug)
		}
	}
}

func TestScanLocal_RootPartitionImage_EmptyRootIsNotAnError(t *testing.T) {
	root := t.TempDir()
	saves, errs := ScanLocal(ScanOptions{EASYROMSRoot: root, RootPartitionImage: emptyRootImageFixture(t)})
	if len(errs) != 0 {
		t.Fatalf("unexpected errors for a card where DuckStation was never used: %v", errs)
	}
	if len(saves) != 0 {
		t.Fatalf("saves = %v, want none", saves)
	}
}

func TestScanLocal_RootPartitionImage_NonexistentIsAWarningNotFatal(t *testing.T) {
	root := t.TempDir()
	saves, errs := ScanLocal(ScanOptions{EASYROMSRoot: root, RootPartitionImage: filepath.Join(t.TempDir(), "no-such-image.img")})
	if saves != nil {
		t.Errorf("saves = %v, want nil", saves)
	}
	if len(errs) != 1 {
		t.Fatalf("errs = %v, want exactly one warning (not fatal to the whole scan)", errs)
	}
}

// --- scanRootPartition (called directly, since RootPartitionImage == "" ---
// means ScanLocal never calls it at all) --------------------------------

func TestScanRootPartition_NonexistentImage(t *testing.T) {
	saves, errs := scanRootPartition(filepath.Join(t.TempDir(), "missing.img"))
	if saves != nil {
		t.Errorf("saves = %v, want nil", saves)
	}
	if len(errs) != 1 {
		t.Fatalf("errs = %v, want exactly one error", errs)
	}
}

func TestScanRootPartition_NotAnExt4Image(t *testing.T) {
	path := filepath.Join(t.TempDir(), "garbage.img")
	writeFile(t, path, []byte("not an ext4 filesystem, just some bytes"))

	saves, errs := scanRootPartition(path)
	if saves != nil {
		t.Errorf("saves = %v, want nil", saves)
	}
	if len(errs) != 1 {
		t.Fatalf("errs = %v, want exactly one error", errs)
	}
}

func TestScanRootPartition_RealFixtureSucceeds(t *testing.T) {
	saves, errs := scanRootPartition(duckstationImageFixture(t))
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(saves) != 2 {
		t.Fatalf("saves = %+v, want 2", saves)
	}
}

func TestScanRootPartition_EmptyRootNoSavesNoErrors(t *testing.T) {
	saves, errs := scanRootPartition(emptyRootImageFixture(t))
	if len(saves) != 0 || len(errs) != 0 {
		t.Fatalf("saves=%v errs=%v, want both empty", saves, errs)
	}
}
