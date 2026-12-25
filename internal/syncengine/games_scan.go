package syncengine

import (
	"fmt"
	"os"

	"arksync/internal/mapping"
	"arksync/internal/model"
	"arksync/internal/pathsafe"
)

// gameScanExcludedFolders are ArkOS folders present in
// mapping.PlatformTable that ScanLocalGames deliberately does not scan for
// ROM files, even though they have a non-empty RomMSlug:
//
//   - "dreamcast": GDI/CDI-style dumps are a disc image split across an
//     index file plus several per-track files, not mapping.ScanGames'
//     assumed one-file-per-game shape — scanning it would produce one bogus
//     "game" per track file. Matches this folder's existing out-of-scope
//     status for saves (see mapping.PlatformTable's dreamcast row), for the
//     same "better to not produce them at all than to guess" reasoning.
//   - "gamecube": mapping.PlatformTable's own row notes no scanner targets
//     this folder at all (not realistically used on ArkOS-class hardware).
//   - "scummvm": a ScummVM game is a folder of the original game's files,
//     not a single ROM file — mapping.PlatformTable's own row notes no
//     actual content exists for it on the reference card either.
//
// Folders with an empty RomMSlug (e.g. "ports") are already excluded by
// ScanLocalGames without needing to be listed here.
var gameScanExcludedFolders = map[string]bool{
	"dreamcast": true,
	"gamecube":  true,
	"scummvm":   true,
}

// gameScanExcludedSlugs is gameScanExcludedFolders' RomM-platform-slug
// counterpart (mapping.PlatformTable's dreamcast/gamecube/scummvm rows'
// RomMSlug values), used by BuildGamePlan to also skip proposing a download
// for a remote ROM on one of these platforms — see that function's doc
// comment for why.
var gameScanExcludedSlugs = map[string]bool{
	"dc":      true,
	"ngc":     true,
	"scummvm": true,
}

// ScanLocalGames walks opts.EASYROMSRoot per internal/mapping's
// PlatformTable, running mapping.ScanGames against every present ArkOS
// folder that maps to a RomM platform (SIN01.1) — except
// gameScanExcludedFolders, which are documented, deliberate exclusions
// rather than oversights. Unlike ScanLocal, it never reads the root ext4
// partition: DuckStation's resume save state is the only root-partition
// content this project reads, and it is a save, not a ROM.
//
// Errors are split the same way ScanLocal splits them: a fatal error
// (returned alone, with nil games) when opts.EASYROMSRoot itself cannot be
// listed, and non-fatal warnings for everything else (one unreadable file
// must never hide every other ROM on the card).
func ScanLocalGames(opts ScanOptions) ([]model.Game, []error) {
	var warnings []error

	topLevel, err := os.ReadDir(opts.EASYROMSRoot)
	if err != nil {
		return nil, []error{fmt.Errorf("syncengine: reading EASYROMS root %s: %w", opts.EASYROMSRoot, err)}
	}

	var games []model.Game
	for _, entry := range topLevel {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if gameScanExcludedFolders[name] {
			continue
		}
		pm, ok := mapping.LookupFolder(name)
		if !ok || pm.RomMSlug == "" {
			// Unknown folder (bios/themes/tools/...) or a known folder with
			// no RomM platform at all (e.g. "ports" — see PlatformTable).
			continue
		}
		folderPath, jerr := pathsafe.Join(opts.EASYROMSRoot, name)
		if jerr != nil {
			warnings = append(warnings, jerr)
			continue
		}
		found, errs := mapping.ScanGames(folderPath, pm.RomMSlug)
		games = append(games, found...)
		warnings = append(warnings, errs...)
	}

	return games, warnings
}
