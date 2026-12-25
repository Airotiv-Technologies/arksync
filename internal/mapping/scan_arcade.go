package mapping

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"arksync/internal/model"
	"arksync/internal/pathsafe"
)

// arcadeSaveExtensions are the save-progress file extensions found for
// arcade/MAME-family boards, per ARKOS-SD-CARD-NOTES.md: .nv (nvram,
// mame2003/cps1/cps2) and .fs (flash saves, cps3/neogeo).
//
// Deliberately excluded (documented, not hidden):
//   - .hi (hiscore tables, mame2003/hi/) — these are shared high-score
//     tables, not per-player save progress, and are arguably not even
//     "this player's data" to sync in the same sense a memory save is.
//   - memcard/ and diff/ (CHD diffs) subfolder contents — CHD diffs in
//     particular can be very large (full disc-sized) and are an
//     optimization/caching artifact of running CHD-based arcade games, not
//     meaningfully "a save" to sync to RomM.
//
// Revisit these exclusions if real-world usage shows they matter; v1 scope
// is the two extensions above.
var arcadeSaveExtensions = map[string]bool{
	".nv": true,
	".fs": true,
}

// ScanArcadeShortName scans an arcade-family ArkOS folder (e.g.
// "<EASYROMS>/mame2003", "<EASYROMS>/cps1", "<EASYROMS>/neogeo") for
// ConventionArcadeShortName saves. Per ARKOS-SD-CARD-NOTES.md, these appear
// in two shapes on the same card:
//   - in a dedicated nvram/ subfolder (mame2003/nvram/<setname>.nv), or
//   - directly at the platform-folder top level (cps1/<setname>.nv,
//     cps3/<setname>.fs, neogeo/<setname>.fs).
//
// Both shapes are scanned. The match key is the arcade ROM set's short/zip
// name (the filename stem) — explicitly NOT a "pretty" display name; MAP01.6
// is responsible for whatever lookup turns that short name into a RomM
// rom_id, which this scanner does not attempt.
func ScanArcadeShortName(folder, platformSlug string) ([]model.Save, []error) {
	var saves []model.Save
	var errs []error

	scanDir := func(dir string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if !os.IsNotExist(err) {
				errs = append(errs, fmt.Errorf("reading %s: %w", dir, err))
			}
			return
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			ext := strings.ToLower(filepath.Ext(name))
			if !arcadeSaveExtensions[ext] {
				continue
			}
			safePath, serr := pathsafe.Join(dir, name)
			if serr != nil {
				errs = append(errs, serr)
				continue
			}
			setName := strings.TrimSuffix(name, filepath.Ext(name))
			hash, size, modTime, herr := hashFileInfo(safePath)
			if herr != nil {
				errs = append(errs, herr)
				continue
			}
			saves = append(saves, model.Save{
				Platform:    platformSlug,
				MatchKey:    setName,
				Slot:        defaultSyncSlot,
				Convention:  model.ConventionArcadeShortName,
				Paths:       []string{safePath},
				ContentHash: hash,
				ModifiedAt:  modTime,
				SizeBytes:   size,
			})
		}
	}

	// Top-level (cps1/cps2/cps3/neogeo style).
	scanDir(folder)

	// nvram/ subfolder (mame2003 style). Skip other known subfolders
	// (hi, memcard, diff) entirely — see arcadeSaveExtensions doc comment.
	if nvramDir, err := pathsafe.Join(folder, "nvram"); err == nil {
		scanDir(nvramDir)
	}

	return saves, errs
}
