package syncengine

import (
	"errors"
	"fmt"
	"os"

	"arksync/internal/mapping"
	"arksync/internal/mapping/ext4"
	"arksync/internal/model"
	"arksync/internal/pathsafe"
)

// duckStationPlatformSlug is the RomM platform slug DuckStation resume
// saves are matched against: always "psx", per internal/mapping's own
// ScanDuckStationResume doc comment — a resume save state still belongs to
// a PSX game, the same platform as the ordinary EASYROMS psx/ scan, just a
// different save unit (a state, not a memory-card save).
const duckStationPlatformSlug = "psx"

// ScanLocal walks opts.EASYROMSRoot per internal/mapping's PlatformTable,
// running whichever scanner(s) each present ArkOS folder's PlatformMapping
// calls for, and — if opts.RootPartitionImage is set — also reads the root
// ext4 partition for DuckStation's resume save state.
//
// Errors are split into a fatal error (returned alone, with nil saves, when
// opts.EASYROMSRoot itself cannot even be listed) and non-fatal warnings
// (everything else: one unreadable save file, an unrecognized convention, a
// missing or malformed root-partition image). Per
// docs-work/DOC-SYN01.md section 7.1, a single bad file or an
// absent/corrupt root partition must never hide every other save on the
// card — only a completely unreadable EASYROMSRoot is fatal, since without
// it there is nothing at all to scan.
func ScanLocal(opts ScanOptions) ([]model.Save, []error) {
	var warnings []error

	topLevel, err := os.ReadDir(opts.EASYROMSRoot)
	if err != nil {
		return nil, []error{fmt.Errorf("syncengine: reading EASYROMS root %s: %w", opts.EASYROMSRoot, err)}
	}

	var saves []model.Save
	for _, entry := range topLevel {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		pm, ok := mapping.LookupFolder(name)
		if !ok || len(pm.Conventions) == 0 {
			// Unknown folder (bios/themes/tools/...) or a known folder with
			// no save convention at all (scummvm, ports, dreamcast, gamecube
			// — see PlatformTable's own documentation of these rows). Not
			// an error: these are expected, documented non-save folders.
			continue
		}
		folderPath, jerr := pathsafe.Join(opts.EASYROMSRoot, name)
		if jerr != nil {
			warnings = append(warnings, jerr)
			continue
		}
		for _, conv := range pm.Conventions {
			var (
				found []model.Save
				errs  []error
			)
			switch conv {
			case model.ConventionRetroArchFlat:
				found, errs = mapping.ScanRetroArchFlat(folderPath, pm.RomMSlug)
			case model.ConventionDraStic:
				found, errs = mapping.ScanDraStic(folderPath, pm.RomMSlug)
			case model.ConventionArcadeShortName:
				found, errs = mapping.ScanArcadeShortName(folderPath, pm.RomMSlug)
			case model.ConventionPPSSPPSaveData:
				found, errs = mapping.ScanPPSSPPSaveData(folderPath, pm.RomMSlug)
			case model.ConventionDuckStationResume:
				// Handled separately below, via the root ext4 image — this
				// convention is never found under an EASYROMS folder.
				continue
			default:
				warnings = append(warnings, fmt.Errorf("syncengine: folder %s: unrecognized save convention %q", name, conv))
				continue
			}
			saves = append(saves, found...)
			warnings = append(warnings, errs...)
		}
	}

	if opts.RootPartitionImage != "" {
		found, errs := scanRootPartition(opts.RootPartitionImage)
		saves = append(saves, found...)
		warnings = append(warnings, errs...)
	}

	return saves, warnings
}

// scanRootPartition opens opts.RootPartitionImage read-only and reads
// DuckStation's resume save state via internal/mapping's ext4-backed
// scanner. Every failure here — the image itself being unreadable, the
// ext4 reader rejecting its on-disk layout (ext4.ErrUnsupportedLayout), or
// any other ext4-level error — is surfaced as a warning, never fatal to the
// overall scan: per the MOT01 brief, "this one save source isn't available
// on this card" is the correct interpretation, not "abort the whole sync."
func scanRootPartition(imagePath string) ([]model.Save, []error) {
	f, err := os.Open(imagePath)
	if err != nil {
		return nil, []error{fmt.Errorf("syncengine: opening root partition image %s (DuckStation resume saves unavailable): %w", imagePath, err)}
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return nil, []error{fmt.Errorf("syncengine: stat root partition image %s (DuckStation resume saves unavailable): %w", imagePath, err)}
	}

	fsys, err := ext4.Open(f, st.Size())
	if err != nil {
		return nil, []error{fmt.Errorf("syncengine: opening ext4 image %s (DuckStation resume saves unavailable): %w", imagePath, err)}
	}

	saves, errs := mapping.ScanDuckStationResume(fsys, duckStationPlatformSlug)
	for i, e := range errs {
		if errors.Is(e, ext4.ErrUnsupportedLayout) {
			errs[i] = fmt.Errorf("syncengine: root partition uses an ext4 layout this reader doesn't support, DuckStation resume saves unavailable: %w", e)
		}
	}
	return saves, errs
}
