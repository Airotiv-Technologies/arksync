// Package mapping is MAP01: it knows how ArkOS lays out save files on the
// EASYROMS (exFAT) partition and on the root (ext4) partition, how to find
// them, and how to derive the key used to match a found save to a RomM
// game. See docs-work/DOC-MAP01.md for the full design writeup; this file
// is MAP01.1, the ArkOS-folder -> RomM-platform table.
package mapping

import "arksync/internal/model"

// PlatformMapping is one row of the ArkOS-folder -> RomM-platform table.
// It is deliberately data, not a chain of if/else in a scanner function —
// MAP01.5 cross-checks it against Grout's table, and DOC01.4 ("how to add
// a new platform") is written against this shape: adding support for a new
// ArkOS folder means adding a row here (and, if it needs a save convention
// not yet covered, writing a new scanner), not editing scanning logic
// scattered across the package.
type PlatformMapping struct {
	// ArkOSFolder is the EASYROMS top-level folder name (ES-DE/ArkOS slug),
	// e.g. "snes", "famicom", "mame2003".
	ArkOSFolder string

	// RomMSlug is the RomM platform slug this folder's content is believed
	// to belong to.
	//
	// PROVISIONAL: these slugs are our best-effort reading of Grout's own
	// ArkOS platform table (see Source/grout below) cross-checked against
	// IGDB naming conventions RomM is known to follow, not something
	// confirmed against a live RomM instance's actual configured platform
	// list. SYN01.2/API01.5 validating against the real API may require
	// renaming some of these — see docs-work/DOC-MAP01.md.
	RomMSlug string

	// Conventions lists which SaveConvention(s) apply when scanning this
	// ArkOS folder. Most folders have exactly one; a couple (see psp) need
	// more than one scanner run against different subpaths of the same
	// folder.
	Conventions []model.SaveConvention

	// EmptyAlias marks a folder that is a known-empty sibling of another
	// folder on real cards (e.g. genesis/ is empty while megadrive/ holds
	// the actual library) — both folders map to the same RomMSlug. The
	// scanner must not conclude "this platform has no saves" just because
	// the EmptyAlias folder itself is empty; it must also check every
	// other PlatformMapping row sharing the same RomMSlug.
	EmptyAlias bool

	// Source documents where this row's RomMSlug/Conventions came from:
	//   - "card": directly observed on the reference card
	//     (ARKOS-SD-CARD-NOTES.md) with content present.
	//   - "grout": present in Grout's ArkOS platform table
	//     (https://grout.romm.app/platforms/arkos/, MIT-licensed project
	//     github.com/rommapp/grout) but not present/populated on the
	//     reference card — included per MAP01.5 to extend coverage beyond
	//     this one card.
	//   - "card+grout": observed on the card AND confirmed by Grout's
	//     table (the strongest-confidence rows).
	//   - "inferred": not directly confirmed by either source — a
	//     best-effort guess, flagged PROVISIONAL, documented in
	//     docs-work/DOC-MAP01.md with the reasoning.
	Source string

	// Notes carries anything a future contributor needs to know about this
	// specific row (discrepancies, open questions, why a slug was chosen).
	Notes string
}

// Grout's ArkOS platform mapping table
// (https://grout.romm.app/platforms/arkos/) is MIT-licensed
// (github.com/rommapp/grout, copyright the Grout/RomM contributors). The
// rows below marked Source "grout" or "card+grout" reproduce mapping DATA
// (RomM platform slug <-> ArkOS folder name) read from that page on
// 2026-10-29, used here per MIT's attribution requirement — this comment
// block is that attribution. Per MAP01.5's instruction (and IDEA.md's
// warning that earlier web-research summaries in this project were
// sometimes unreliable), every row below was cross-checked against this
// project's own ground truth (ARKOS-SD-CARD-NOTES.md, a real card's direct
// census) wherever the two sources overlap, rather than trusted blindly;
// see docs-work/DOC-MAP01.md's "Grout cross-check" section for the one
// confirmed discrepancy found (the "sfc" folder, present on the reference
// card but absent from Grout's table) and how it was resolved.
var PlatformTable = []PlatformMapping{
	// --- Platforms confirmed populated on the reference card ---------
	{ArkOSFolder: "gba", RomMSlug: "gba", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "card+grout"},
	{ArkOSFolder: "gbc", RomMSlug: "gbc", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "card+grout"},
	{ArkOSFolder: "nes", RomMSlug: "nes", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "card+grout"},
	{
		ArkOSFolder: "famicom", RomMSlug: "famicom",
		Conventions: []model.SaveConvention{model.ConventionRetroArchFlat},
		Source:      "card+grout",
		Notes: "Grout's table treats Famicom as its OWN RomM platform slug " +
			"(\"famicom\"), distinct from \"nes\" — NOT merged with nes/. " +
			"This matches the reference card: nes/ (512 files, raw .nes) and " +
			"famicom/ (1287 files, .zip) are both independently populated " +
			"libraries, not a legacy/active split of one platform. Treat " +
			"nes/famicom as two separate 1:1 rows, not a many-to-one merge.",
	},
	{ArkOSFolder: "snes", RomMSlug: "snes", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "card+grout"},
	{
		ArkOSFolder: "sfc", RomMSlug: "sfam",
		Conventions: []model.SaveConvention{model.ConventionRetroArchFlat},
		Source:      "inferred",
		Notes: "PROVISIONAL / discrepancy: the reference card has a separate, " +
			"independently-populated sfc/ folder (328 files, .smc/.sfc) " +
			"alongside snes/ (885 files, .zip) — but Grout's table does NOT " +
			"list an ArkOS folder named \"sfc\" at all; it maps both its " +
			"\"snes\" and \"sfam\" (Super Famicom) RomM slugs to the single " +
			"ArkOS folder \"snes\". This row is this project's own best-effort " +
			"resolution, not confirmed by either source: since RomM/IGDB treats " +
			"Super Famicom (sfam) as a platform distinct from Super Nintendo " +
			"(snes), and the card's sfc/ folder's raw .smc/.sfc format is the " +
			"classic Super Famicom dump convention, mapping sfc/ -> \"sfam\" is " +
			"the most plausible reading — but needs confirming against a real " +
			"RomM instance's configured platform list (depends on API01.5).",
	},
	{
		ArkOSFolder: "genesis", RomMSlug: "genesis",
		Conventions: []model.SaveConvention{model.ConventionRetroArchFlat},
		EmptyAlias:  true,
		Source:      "card+grout",
		Notes: "Empty on the reference card (and Grout's table doesn't even " +
			"list \"genesis\" as an ArkOS folder name for the \"genesis\" " +
			"RomM slug — it only lists \"megadrive\"). Kept as an explicit " +
			"EmptyAlias row anyway: some ArkOS builds/versions are known to " +
			"use genesis/ as the folder name, so a scanner that only checked " +
			"megadrive/ would silently miss saves on a card shaped that way.",
	},
	{
		ArkOSFolder: "megadrive", RomMSlug: "genesis",
		Conventions: []model.SaveConvention{model.ConventionRetroArchFlat},
		Source:      "card+grout",
		Notes: "Has the real content on the reference card (1111 files). " +
			"Genesis Plus GX embeds a content-hash segment in some save " +
			"filenames here — see MAP01.3 (StripHashSuffix).",
	},
	{ArkOSFolder: "n64", RomMSlug: "n64", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "card+grout"},
	{ArkOSFolder: "psx", RomMSlug: "psx", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "card+grout",
		Notes: "DuckStation's standalone memory-card saves also land here " +
			"(redirected by ArkOS's duckstation settings.ini to /roms/psx), " +
			"following the same flat convention — see ARKOS-SD-CARD-NOTES.md. " +
			"That is separate from ConventionDuckStationResume (MAP01.4), " +
			"which is the resume save STATE on the root ext4 partition, not " +
			"anything in this folder."},
	{
		ArkOSFolder: "nds", RomMSlug: "nds",
		Conventions: []model.SaveConvention{model.ConventionDraStic},
		Source:      "card+grout",
	},
	{
		ArkOSFolder: "psp", RomMSlug: "psp",
		Conventions: []model.SaveConvention{model.ConventionRetroArchFlat, model.ConventionPPSSPPSaveData},
		Source:      "card+grout",
		Notes: "ROM files (.iso/.cso) stay flat in psp/ with RetroArch-style " +
			"saves alongside them for the libretro PPSSPP core; the nested " +
			"psp/ppsspp/PSP/SAVEDATA tree (ConventionPPSSPPSaveData) is only " +
			"populated if the user also ran the standalone PPSSPP app. Both " +
			"must be scanned; on the reference card only the flat one had " +
			"content (standalone ppsspp config dir was empty/unused).",
	},
	{
		ArkOSFolder: "mame2003", RomMSlug: "arcade",
		Conventions: []model.SaveConvention{model.ConventionArcadeShortName},
		Source:      "card",
		Notes: "Grout's table has no per-MAME-driver-version folder entries " +
			"(mame2003, mame2010, etc.) — only a generic \"arcade\" RomM slug " +
			"mapping to ArkOS folders \"arcade, mame, fbneo, neogeo\". Mapped " +
			"to \"arcade\" here as the best available generic bucket; see " +
			"MAP01.6 for why per-set platform disambiguation (is this set " +
			"CPS1 vs. CPS2 vs. generic MAME) is deferred to rom_id matching " +
			"time rather than solved at the folder-mapping level.",
	},
	{
		ArkOSFolder: "cps1", RomMSlug: "arcade",
		Conventions: []model.SaveConvention{model.ConventionArcadeShortName},
		Source:      "card",
		Notes:       "Saves found directly at the cps1/ top level, not a nvram/ subfolder — see MAP01.2's arcade scanner.",
	},
	{
		ArkOSFolder: "cps2", RomMSlug: "arcade",
		Conventions: []model.SaveConvention{model.ConventionArcadeShortName},
		Source:      "card",
	},
	{
		ArkOSFolder: "cps3", RomMSlug: "arcade",
		Conventions: []model.SaveConvention{model.ConventionArcadeShortName},
		Source:      "card",
		Notes:       "Flash saves (.fs) at the top level, not nvram/.",
	},
	{
		ArkOSFolder: "neogeo", RomMSlug: "arcade",
		Conventions: []model.SaveConvention{model.ConventionArcadeShortName},
		Source:      "card",
		Notes: "Grout's table maps ArkOS folder \"neogeo\" to THREE different " +
			"RomM slugs depending on cart type (arcade, neogeoaes, neogeomvs) " +
			"— folder name alone can't disambiguate AES vs. MVS. Defaulted to " +
			"the generic \"arcade\" slug here; see MAP01.6 notes on this open " +
			"question.",
	},
	{
		ArkOSFolder: "scummvm", RomMSlug: "scummvm",
		Conventions: nil,
		Source:      "card",
		Notes: "No save files exist in this folder on the reference card " +
			"(gamelist.xml + a helper script only) — ArkOS redirects " +
			"standalone ScummVM's savepath here via scummvm.ini. Listed with " +
			"nil Conventions deliberately: a RetroArch-flat-shaped scan would " +
			"find nothing to pair against anyway since ScummVM's own save " +
			"format isn't a same-basename sibling of the game file. Revisit " +
			"if/when real ScummVM saves are observed on a card.",
	},

	// --- Explicitly out of scope (see docs-work/DOC-MAP01.md) ----------
	{
		ArkOSFolder: "dreamcast", RomMSlug: "dc",
		Conventions: nil,
		Source:      "card+grout",
		Notes: "OUT OF SCOPE for v1, deliberately. Dreamcast saves live in " +
			"shared VMU memory-card images (bios/dc/vmu_save_A2.bin etc.) " +
			"that can each hold multiple games' save data — there is no " +
			"1:1 save-per-game file here, which breaks RomM's rom_id+slot " +
			"sync model. No scanner is implemented for this folder. " +
			"Revisit only if RomM's protocol grows a concept of a " +
			"multi-game save container.",
	},

	// --- Extending beyond the reference card, per MAP01.5 (Grout-only) --
	{ArkOSFolder: "gb", RomMSlug: "gb", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "atari2600", RomMSlug: "atari2600", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "atari7800", RomMSlug: "atari7800", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "colecovision", RomMSlug: "colecovision", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout", Notes: "Grout row: \"ColecoVision | colecovision | coleco\"."},
	{ArkOSFolder: "coleco", RomMSlug: "colecovision", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout", Notes: "Folder name used by Grout's own table for ColecoVision content."},
	{ArkOSFolder: "mastersystem", RomMSlug: "sms", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "gamegear", RomMSlug: "gamegear", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "sega32x", RomMSlug: "sega32", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "segacd", RomMSlug: "segacd", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "saturn", RomMSlug: "saturn", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "pcengine", RomMSlug: "tg16", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout", Notes: "Grout: TurboGrafx-16 (tg16) folders include pcengine, tg16, tg16cd."},
	{ArkOSFolder: "pcenginecd", RomMSlug: "turbografx-cd", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "sgfx", RomMSlug: "supergrafx", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "atarilynx", RomMSlug: "lynx", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "atarijaguar", RomMSlug: "jaguar", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "wonderswan", RomMSlug: "wonderswan", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "wonderswancolor", RomMSlug: "wonderswan-color", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "ngp", RomMSlug: "neo-geo-pocket", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "ngpc", RomMSlug: "neo-geo-pocket-color", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "pokemini", RomMSlug: "pokemon-mini", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "virtualboy", RomMSlug: "virtualboy", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "gamecube", RomMSlug: "ngc", Conventions: nil, Source: "grout", Notes: "Not a libretro-flat-save platform in practice on ArkOS-class hardware (Dolphin is too heavy for RK3326); included for table completeness only, no scanner targets it."},
	{ArkOSFolder: "3do", RomMSlug: "3do", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "amstradcpc", RomMSlug: "acpc", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "c64", RomMSlug: "c64", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "channelf", RomMSlug: "fairchild-channel-f", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "intellivision", RomMSlug: "intellivision", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "vectrex", RomMSlug: "vectrex", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "gameandwatch", RomMSlug: "g-and-w", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},
	{ArkOSFolder: "fds", RomMSlug: "fds", Conventions: []model.SaveConvention{model.ConventionRetroArchFlat}, Source: "grout"},

	// --- Explicitly out of scope: not ROM-based, not game content -------
	{
		ArkOSFolder: "ports", RomMSlug: "",
		Conventions: nil,
		Source:      "card",
		Notes: "OUT OF SCOPE for v1, deliberately. PortMaster native Linux " +
			"ports, not ROM-based content — RomM has no sync story for " +
			"these (no rom_id to match against). No scanner is implemented.",
	},
}

// folderIndex and sourceSlugIndex are built once from PlatformTable by
// init() so repeated lookups (one per folder encountered while walking
// EASYROMS) don't linearly scan the table.
var (
	folderIndex   = map[string]PlatformMapping{}
	slugToFolders = map[string][]string{}
)

func init() {
	for _, pm := range PlatformTable {
		folderIndex[pm.ArkOSFolder] = pm
		if pm.RomMSlug != "" {
			slugToFolders[pm.RomMSlug] = append(slugToFolders[pm.RomMSlug], pm.ArkOSFolder)
		}
	}
}

// LookupFolder returns the PlatformMapping row for an ArkOS top-level
// folder name, and whether one was found. An unknown folder (e.g. "bios",
// "themes", "tools", or a platform this table hasn't been extended to
// cover yet) returns ok == false — callers should skip it, not guess.
func LookupFolder(arkosFolder string) (PlatformMapping, bool) {
	pm, ok := folderIndex[arkosFolder]
	return pm, ok
}

// FoldersForRomMSlug returns every ArkOS folder name mapped to the given
// RomM platform slug. Used to implement the many-to-one case correctly:
// before concluding a RomM platform has no local saves, a caller must check
// every folder this returns, not just the one the user happened to look at
// (e.g. "genesis" alone is always empty on real cards; "megadrive" is the
// one that matters, and this function is what lets calling code discover
// that relationship from data instead of a hardcoded special case).
func FoldersForRomMSlug(slug string) []string {
	return append([]string(nil), slugToFolders[slug]...)
}

// PreferredWriteFolderForRomMSlug returns the one ArkOS folder new content
// for the given RomM platform slug should be written into (SIN01.3: where a
// downloaded ROM lands), and whether a usable folder was found at all.
//
// Unlike FoldersForRomMSlug (which a caller must check every result of to
// read everything that might exist), writing needs exactly one answer: among
// the folders mapped to slug, this picks the first row that is not an
// EmptyAlias (e.g. "megadrive", never "genesis", for the "genesis" RomM
// slug — see that row's own Notes) — an EmptyAlias folder is a known-empty
// sibling some ArkOS builds use instead of the real one, never where this
// project's own scanners expect to find content, so writing a freshly
// downloaded ROM there would make it invisible to ScanLocalGames on the very
// next run. Falls back to the first mapped folder at all if every row for
// slug happens to be marked EmptyAlias (shouldn't occur in practice — every
// EmptyAlias row has a populated sibling — but this must still return
// something rather than nothing in that case).
func PreferredWriteFolderForRomMSlug(slug string) (string, bool) {
	folders, ok := slugToFolders[slug]
	if !ok || len(folders) == 0 {
		return "", false
	}
	for _, f := range folders {
		if pm, ok := folderIndex[f]; ok && !pm.EmptyAlias {
			return f, true
		}
	}
	return folders[0], true
}

// ValidateTable performs self-consistency checks on PlatformTable and
// returns a human-readable issue for each problem found (empty slice means
// the table is internally consistent). It exists so a unit test can assert
// the table itself — not just individual lookups — stays well-formed as
// rows are added (DOC01.4's "how to add a platform" guide points
// contributors at this function).
func ValidateTable() []string {
	var issues []string
	seen := map[string]bool{}
	for _, pm := range PlatformTable {
		if pm.ArkOSFolder == "" {
			issues = append(issues, "row with empty ArkOSFolder")
			continue
		}
		if seen[pm.ArkOSFolder] {
			issues = append(issues, "duplicate ArkOSFolder entry: "+pm.ArkOSFolder)
		}
		seen[pm.ArkOSFolder] = true
		if pm.RomMSlug == "" && pm.Notes == "" {
			issues = append(issues, "row "+pm.ArkOSFolder+" has no RomMSlug and no explanatory Notes")
		}
		if pm.Source == "" {
			issues = append(issues, "row "+pm.ArkOSFolder+" has no Source")
		}
	}
	return issues
}
