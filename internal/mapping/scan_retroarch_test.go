package mapping

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"arksync/internal/model"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestScanRetroArchFlat_BasicPairing(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "Super Mario World.zip"), "rom-bytes")
	writeFile(t, filepath.Join(root, "Super Mario World.srm"), "save-bytes")
	writeFile(t, filepath.Join(root, "Super Mario World.state"), "state-bytes") // must be excluded
	writeFile(t, filepath.Join(root, "gamelist.xml"), "<xml/>")                 // metadata, must be excluded

	saves, errs := ScanRetroArchFlat(root, "snes")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(saves) != 1 {
		t.Fatalf("got %d saves, want 1: %+v", len(saves), saves)
	}
	s := saves[0]
	if s.MatchKey != "Super Mario World" {
		t.Errorf("MatchKey = %q, want %q", s.MatchKey, "Super Mario World")
	}
	if s.Platform != "snes" {
		t.Errorf("Platform = %q, want snes", s.Platform)
	}
	if s.Convention != model.ConventionRetroArchFlat {
		t.Errorf("Convention = %q, want retroarch_flat", s.Convention)
	}
	if s.SizeBytes != int64(len("save-bytes")) {
		t.Errorf("SizeBytes = %d, want %d", s.SizeBytes, len("save-bytes"))
	}
}

func TestScanRetroArchFlat_RecursesIntoCuratedSubfolders(t *testing.T) {
	// Per ARKOS-SD-CARD-NOTES.md: curated sub-collections (e.g.
	// "gba/Pokemon - (Germany)/") nest ROMs+saves at depth, and the
	// same-directory-same-basename pairing still holds there.
	root := t.TempDir()
	nested := filepath.Join(root, "Pokemon - (Germany)", "Deeper Still")
	writeFile(t, filepath.Join(nested, "Pokemon Red.zip"), "rom")
	writeFile(t, filepath.Join(nested, "Pokemon Red.sav"), "save")

	saves, errs := ScanRetroArchFlat(root, "gba")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(saves) != 1 || saves[0].MatchKey != "Pokemon Red" {
		t.Fatalf("got %+v, want one save matching \"Pokemon Red\"", saves)
	}
}

func TestScanRetroArchFlat_HashSuffixedMegadriveSave(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "Advanced Military Commander.zip"), "rom")
	writeFile(t, filepath.Join(root, "Advanced Military Commander.4b5bca8b510508a7121e2a96b45ee4ac.sav"), "save")

	saves, errs := ScanRetroArchFlat(root, "genesis")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(saves) != 1 {
		t.Fatalf("got %d saves, want 1", len(saves))
	}
	if saves[0].MatchKey != "Advanced Military Commander" {
		t.Errorf("MatchKey = %q, want hash-stripped basename", saves[0].MatchKey)
	}
}

func TestScanRetroArchFlat_SkipsMetadataImageDirs(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "downloaded_images", "Game.srm"), "should-not-be-scanned-but-even-if-walked-this-has-a-save-ext")
	writeFile(t, filepath.Join(root, "Game.srm"), "real-save")

	saves, _ := ScanRetroArchFlat(root, "snes")
	if len(saves) != 1 {
		t.Fatalf("got %d saves, want exactly 1 (downloaded_images/ must be skipped entirely)", len(saves))
	}
	if saves[0].Paths[0] != filepath.Join(root, "Game.srm") {
		t.Errorf("unexpected path matched: %s", saves[0].Paths[0])
	}
}

func TestScanRetroArchFlat_SkipsZeroByteSave(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "Pokemon - FireRed Version (USA, Europe).gba"), "rom-bytes")
	writeFile(t, filepath.Join(root, "Pokemon - FireRed Version (USA, Europe).srm"), "") // 0 bytes: unwritten placeholder, not a real save

	saves, errs := ScanRetroArchFlat(root, "gba")
	if len(saves) != 0 {
		t.Fatalf("got %d saves, want 0 (a 0-byte save must be skipped, not treated as real save data): %+v", len(saves), saves)
	}
	if len(errs) != 1 {
		t.Fatalf("got %d errs, want 1 explaining the skip: %v", len(errs), errs)
	}
}

func TestScanRetroArchFlat_AllExtensionsFromCensus(t *testing.T) {
	root := t.TempDir()
	exts := []string{".srm", ".sav", ".rtc", ".fs"}
	for i, ext := range exts {
		name := filepath.Join(root, sprintfGame(i)+ext)
		writeFile(t, name, "x")
	}
	saves, errs := ScanRetroArchFlat(root, "test")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(saves) != len(exts) {
		t.Fatalf("got %d saves, want %d (one per known extension)", len(saves), len(exts))
	}
}

func sprintfGame(i int) string {
	names := []string{"GameA", "GameB", "GameC", "GameD"}
	return names[i]
}

func TestScanRetroArchFlat_UnreadableSubdirReportsErrorAndContinues(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: permission bits don't block root's own readdir")
	}
	root := t.TempDir()
	blocked := filepath.Join(root, "blocked")
	writeFile(t, filepath.Join(blocked, "Game.srm"), "save-in-blocked-dir")
	if err := os.Chmod(blocked, 0o000); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { os.Chmod(blocked, 0o755) })
	// A sibling, readable save must still be found — one bad subdirectory
	// must not hide everything else on the card.
	writeFile(t, filepath.Join(root, "Other Game.srm"), "save")

	saves, errs := ScanRetroArchFlat(root, "snes")
	if len(errs) == 0 {
		t.Fatal("expected a walk error for the unreadable subdirectory")
	}
	found := false
	for _, s := range saves {
		if s.MatchKey == "Other Game" {
			found = true
		}
	}
	if !found {
		t.Errorf("got %+v, want the sibling save to still be found despite the blocked subdir", saves)
	}
}

func TestScanRetroArchFlat_EmptyRoot(t *testing.T) {
	root := t.TempDir()
	saves, errs := ScanRetroArchFlat(root, "snes")
	if len(saves) != 0 || len(errs) != 0 {
		t.Fatalf("expected no saves/errors for an empty folder, got saves=%v errs=%v", saves, errs)
	}
}

func TestIsRetroArchSaveExtension(t *testing.T) {
	cases := map[string]bool{
		".srm": true,
		".sav": true,
		".rtc": true,
		".fs":  true,
		".SRM": true, // case-insensitive
		".bin": false,
		"":     false,
	}
	for ext, want := range cases {
		if got := IsRetroArchSaveExtension(ext); got != want {
			t.Errorf("IsRetroArchSaveExtension(%q) = %v, want %v", ext, got, want)
		}
	}
}

func TestScanRetroArchFlat_SkipsOldGamelistVariant(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "gamelist.xml.old"), "<xml/>")
	writeFile(t, filepath.Join(root, "Game.srm"), "save")

	saves, errs := ScanRetroArchFlat(root, "snes")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(saves) != 1 {
		t.Fatalf("got %d saves, want 1 (gamelist.xml.old must be excluded as metadata)", len(saves))
	}
}

func TestMustRel_FallsBackToOriginalPathOnError(t *testing.T) {
	// filepath.Rel errors when one path is absolute and the other is
	// relative (on Linux, there's no other realistic way to make it fail —
	// two absolute paths can always be related via "../../..." chains).
	// mustRel's documented fallback for that case is to return path
	// unchanged, letting pathsafe.Join be the thing that ultimately
	// rejects it if it's not actually inside root.
	got := mustRel("relative/root", "/absolute/path")
	if got != "/absolute/path" {
		t.Errorf("mustRel fallback = %q, want the original path unchanged", got)
	}
}

func TestMustRel_Success(t *testing.T) {
	got := mustRel("/a/b", "/a/b/c/d.srm")
	if got != filepath.Join("c", "d.srm") {
		t.Errorf("mustRel = %q, want %q", got, filepath.Join("c", "d.srm"))
	}
}

func TestScanRetroArchFlat_DeterministicSortableOutput(t *testing.T) {
	// Not a strict ordering guarantee from the scanner itself, but callers
	// should be able to sort by MatchKey deterministically — this just
	// double-checks the field is populated sanely for that purpose.
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "B Game.srm"), "b")
	writeFile(t, filepath.Join(root, "A Game.srm"), "a")
	saves, _ := ScanRetroArchFlat(root, "snes")
	keys := []string{}
	for _, s := range saves {
		keys = append(keys, s.MatchKey)
	}
	sort.Strings(keys)
	if len(keys) != 2 || keys[0] != "A Game" || keys[1] != "B Game" {
		t.Fatalf("unexpected keys: %v", keys)
	}
}
