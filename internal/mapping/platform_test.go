package mapping

import (
	"strings"
	"testing"

	"arksync/internal/model"
)

func TestValidateTable_NoIssues(t *testing.T) {
	if issues := ValidateTable(); len(issues) > 0 {
		t.Fatalf("PlatformTable has consistency issues: %v", issues)
	}
}

// TestValidateTable_DetectsIssues exercises every issue-generating branch
// of ValidateTable (empty ArkOSFolder, duplicate ArkOSFolder, missing
// RomMSlug+Notes, missing Source). ValidateTable reads the package-level
// PlatformTable directly rather than taking a parameter, so this swaps in
// a synthetic table for the duration of the test (restored via defer)
// instead of editing platform.go's real table.
func TestValidateTable_DetectsIssues(t *testing.T) {
	orig := PlatformTable
	t.Cleanup(func() { PlatformTable = orig })

	PlatformTable = []PlatformMapping{
		{ArkOSFolder: "", RomMSlug: "x", Source: "card"},                      // empty ArkOSFolder
		{ArkOSFolder: "dup", RomMSlug: "a", Source: "card"},                   // first of a duplicate pair
		{ArkOSFolder: "dup", RomMSlug: "b", Source: "card"},                   // duplicate ArkOSFolder
		{ArkOSFolder: "no-slug-no-notes", RomMSlug: "", Notes: "", Source: "card"}, // no slug, no notes
		{ArkOSFolder: "no-source", RomMSlug: "x", Source: ""},                 // no source
		{ArkOSFolder: "fine", RomMSlug: "x", Source: "card"},                  // well-formed row, no issue
	}

	issues := ValidateTable()
	if len(issues) != 4 {
		t.Fatalf("got %d issues, want 4: %v", len(issues), issues)
	}

	joined := strings.Join(issues, " | ")
	for _, want := range []string{
		"empty ArkOSFolder",
		"duplicate ArkOSFolder entry: dup",
		"no-slug-no-notes has no RomMSlug and no explanatory Notes",
		"no-source has no Source",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("issues = %v, want one containing %q", issues, want)
		}
	}
}

func TestLookupFolder_KnownFolders(t *testing.T) {
	cases := []struct {
		folder   string
		wantSlug string
	}{
		{"gba", "gba"},
		{"gbc", "gbc"},
		{"nes", "nes"},
		{"famicom", "famicom"},
		{"snes", "snes"},
		{"sfc", "sfam"},
		{"genesis", "genesis"},
		{"megadrive", "genesis"},
		{"n64", "n64"},
		{"psx", "psx"},
		{"nds", "nds"},
		{"mame2003", "arcade"},
		{"cps1", "arcade"},
		{"cps2", "arcade"},
		{"cps3", "arcade"},
		{"neogeo", "arcade"},
		{"psp", "psp"},
	}
	for _, c := range cases {
		pm, ok := LookupFolder(c.folder)
		if !ok {
			t.Errorf("LookupFolder(%q): not found", c.folder)
			continue
		}
		if pm.RomMSlug != c.wantSlug {
			t.Errorf("LookupFolder(%q).RomMSlug = %q, want %q", c.folder, pm.RomMSlug, c.wantSlug)
		}
	}
}

func TestLookupFolder_Unknown(t *testing.T) {
	if _, ok := LookupFolder("bios"); ok {
		t.Error("LookupFolder(\"bios\") should not be found — it's not a platform folder")
	}
	if _, ok := LookupFolder("themes"); ok {
		t.Error("LookupFolder(\"themes\") should not be found")
	}
}

func TestLookupFolder_OutOfScopeStillPresent(t *testing.T) {
	// Dreamcast and ports/ are explicitly out of scope for scanning, but
	// MUST still appear in the table (documented, not hidden) with nil
	// Conventions.
	for _, folder := range []string{"dreamcast", "ports"} {
		pm, ok := LookupFolder(folder)
		if !ok {
			t.Fatalf("LookupFolder(%q): expected a documented-but-out-of-scope row, found nothing", folder)
		}
		if pm.Conventions != nil {
			t.Errorf("LookupFolder(%q).Conventions = %v, want nil (out of scope)", folder, pm.Conventions)
		}
		if pm.Notes == "" {
			t.Errorf("LookupFolder(%q) has no Notes explaining the exclusion", folder)
		}
	}
}

func TestFoldersForRomMSlug_ManyToOne(t *testing.T) {
	folders := FoldersForRomMSlug("genesis")
	if len(folders) != 2 {
		t.Fatalf("FoldersForRomMSlug(\"genesis\") = %v, want exactly 2 folders (genesis, megadrive)", folders)
	}
	has := map[string]bool{}
	for _, f := range folders {
		has[f] = true
	}
	if !has["genesis"] || !has["megadrive"] {
		t.Errorf("FoldersForRomMSlug(\"genesis\") = %v, want both genesis and megadrive", folders)
	}
}

func TestFoldersForRomMSlug_NesAndFamicomAreSeparatePlatforms(t *testing.T) {
	// Per the Grout cross-check (MAP01.5): nes and famicom are two
	// DISTINCT RomM platform slugs, not a many-to-one merge, even though
	// TODO-CONTEXT.md's original phrasing could be read either way. See
	// platform.go's Notes on the "famicom" row.
	if got := FoldersForRomMSlug("nes"); len(got) != 1 || got[0] != "nes" {
		t.Errorf("FoldersForRomMSlug(\"nes\") = %v, want exactly [\"nes\"]", got)
	}
	if got := FoldersForRomMSlug("famicom"); len(got) != 1 || got[0] != "famicom" {
		t.Errorf("FoldersForRomMSlug(\"famicom\") = %v, want exactly [\"famicom\"]", got)
	}
}

func TestPreferredWriteFolderForRomMSlug_SkipsEmptyAlias(t *testing.T) {
	folder, ok := PreferredWriteFolderForRomMSlug("genesis")
	if !ok || folder != "megadrive" {
		t.Fatalf("PreferredWriteFolderForRomMSlug(\"genesis\") = (%q, %v), want (\"megadrive\", true)", folder, ok)
	}
}

func TestPreferredWriteFolderForRomMSlug_SingleFolder(t *testing.T) {
	folder, ok := PreferredWriteFolderForRomMSlug("snes")
	if !ok || folder != "snes" {
		t.Fatalf("PreferredWriteFolderForRomMSlug(\"snes\") = (%q, %v), want (\"snes\", true)", folder, ok)
	}
}

// TestPreferredWriteFolderForRomMSlug_AllEmptyAliasFallsBackToFirst covers
// the "every row for this slug happens to be marked EmptyAlias" fallback
// branch. No real PlatformTable row is shaped this way today (every
// EmptyAlias row has a populated sibling, which is the whole point of that
// flag) — so this test temporarily swaps in a synthetic folderIndex/
// slugToFolders pair for the duration of the test (restored via defer)
// rather than editing PlatformTable itself, which would require touching
// platform.go (a non-test file) for a scenario the real data never hits.
func TestPreferredWriteFolderForRomMSlug_AllEmptyAliasFallsBackToFirst(t *testing.T) {
	origFolderIndex := folderIndex
	origSlugToFolders := slugToFolders
	t.Cleanup(func() {
		folderIndex = origFolderIndex
		slugToFolders = origSlugToFolders
	})

	folderIndex = map[string]PlatformMapping{
		"synthetic-a": {ArkOSFolder: "synthetic-a", RomMSlug: "synthetic-slug", EmptyAlias: true, Source: "card"},
		"synthetic-b": {ArkOSFolder: "synthetic-b", RomMSlug: "synthetic-slug", EmptyAlias: true, Source: "card"},
	}
	slugToFolders = map[string][]string{
		"synthetic-slug": {"synthetic-a", "synthetic-b"},
	}

	folder, ok := PreferredWriteFolderForRomMSlug("synthetic-slug")
	if !ok || folder != "synthetic-a" {
		t.Fatalf("PreferredWriteFolderForRomMSlug(\"synthetic-slug\") = (%q, %v), want (\"synthetic-a\", true) — the first mapped folder, since every row is EmptyAlias", folder, ok)
	}
}

func TestPreferredWriteFolderForRomMSlug_UnknownSlug(t *testing.T) {
	if _, ok := PreferredWriteFolderForRomMSlug("not-a-real-slug"); ok {
		t.Fatalf("PreferredWriteFolderForRomMSlug(\"not-a-real-slug\") = ok, want not found")
	}
}

func TestPlatformTable_ConventionsAreKnownConstants(t *testing.T) {
	known := map[model.SaveConvention]bool{
		model.ConventionRetroArchFlat:     true,
		model.ConventionDraStic:           true,
		model.ConventionArcadeShortName:   true,
		model.ConventionPPSSPPSaveData:    true,
		model.ConventionDuckStationResume: true,
	}
	for _, pm := range PlatformTable {
		for _, c := range pm.Conventions {
			if !known[c] {
				t.Errorf("row %q uses unknown SaveConvention %q", pm.ArkOSFolder, c)
			}
		}
	}
}
