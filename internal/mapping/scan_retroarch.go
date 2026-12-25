package mapping

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"arksync/internal/model"
	"arksync/internal/pathsafe"
)

// retroArchSaveExtensions are the known memory-card/battery-save file
// extensions produced by libretro cores on ArkOS, per
// ARKOS-SD-CARD-NOTES.md's "Extension census": .srm is the most common,
// .sav also appears (gba), .rtc appears for RTC-chip games (Pokémon
// Gold/Silver on gbc), .fs appears for neogeo/cps3 flash saves (also
// reused by the arcade-short-name convention at the platform-folder top
// level — see scan_arcade.go).
var retroArchSaveExtensions = map[string]bool{
	".srm": true,
	".sav": true,
	".rtc": true,
	".fs":  true,
}

// IsRetroArchSaveExtension reports whether ext (as filepath.Ext would
// return it, e.g. ".srm") is one of this package's known RetroArch
// memory-card/battery-save extensions. Exported for internal/syncengine's
// COR01.1 follow-up (restoring a RomM-only save next to an already-present
// local ROM, ConventionRetroArchFlat only): it must recognize a save
// extension the same way this scanner does, rather than hard-coding its own
// separate guess at what counts as a real save extension.
func IsRetroArchSaveExtension(ext string) bool {
	return retroArchSaveExtensions[strings.ToLower(ext)]
}

// ScanRetroArchFlat scans root (an ArkOS platform folder, e.g.
// "<EASYROMS>/snes") for ConventionRetroArchFlat saves: a save file sitting
// next to its ROM, same directory, same basename (modulo an optional
// embedded hash segment — see MatchKeyFromFilename).
//
// Per ARKOS-SD-CARD-NOTES.md's confirmed finding, the scan is recursive:
// curated sub-collection folders (e.g. "gba/Pokemon - (Germany)/") can
// nest arbitrarily deep, and the same-directory-same-basename pairing rule
// holds at any depth — so this walks the full subtree under root, not just
// its immediate children.
//
// Save-STATE files (.state/.state.auto/.state1/...) are deliberately NOT
// produced — see common.go's isSaveStateFile doc comment for why. Errors
// reading an individual candidate file (unreadable, oversized, racing with
// a concurrent write) are collected and returned alongside whatever saves
// were successfully found, rather than aborting the whole scan — a single
// bad file must not hide every other save on the card.
func ScanRetroArchFlat(root, platformSlug string) ([]model.Save, []error) {
	var saves []model.Save
	var errs []error

	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			errs = append(errs, fmt.Errorf("walking %s: %w", path, err))
			return nil // keep scanning siblings
		}
		if d.IsDir() {
			if path != root && metadataDirNames[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}

		name := d.Name()
		if metadataNames[name] {
			return nil
		}
		if isSaveStateFile(name) {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		if !retroArchSaveExtensions[ext] {
			return nil // not a recognized save extension (probably the ROM itself, or an unrelated file)
		}

		safePath, serr := pathsafe.Join(root, mustRel(root, path))
		if serr != nil {
			errs = append(errs, serr)
			return nil
		}

		matchKey, _ := MatchKeyFromFilename(name)
		hash, size, modTime, herr := hashFileInfo(safePath)
		if herr != nil {
			errs = append(errs, herr)
			return nil
		}

		saves = append(saves, model.Save{
			Platform:    platformSlug,
			MatchKey:    matchKey,
			Slot:        defaultSyncSlot,
			Convention:  model.ConventionRetroArchFlat,
			Paths:       []string{safePath},
			ContentHash: hash,
			ModifiedAt:  modTime,
			SizeBytes:   size,
		})
		return nil
	})
	if walkErr != nil {
		errs = append(errs, fmt.Errorf("walking %s: %w", root, walkErr))
	}
	return saves, errs
}

// mustRel computes path relative to root for re-validation through
// safeJoin. It can only fail if path is not actually under root, which
// filepath.WalkDir guarantees by construction (every path it yields is
// root joined with path segments) — so an error here means something has
// gone unexpectedly wrong with the walk itself, not attacker input; it is
// surfaced to the caller as a plain string rather than panicking.
func mustRel(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		// Fall back to the absolute path; safeJoin will reject it if it's
		// not actually inside root, which is the safe failure mode here.
		return path
	}
	return rel
}
