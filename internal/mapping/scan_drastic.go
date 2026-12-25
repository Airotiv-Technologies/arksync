package mapping

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"arksync/internal/model"
	"arksync/internal/pathsafe"
)

// draSticSaveExt is DraStic's own save-file extension, per
// ARKOS-SD-CARD-NOTES.md: nds/backup/<Game Name>.dsv.
const draSticSaveExt = ".dsv"

// ScanDraStic scans ndsFolder (the ArkOS "nds" platform folder) for
// ConventionDraStic saves, which live in a dedicated nds/backup/ subfolder
// rather than flat next to the ROM. Save STATES
// (nds/savestates/<name>_0.dss) are deliberately not scanned — same
// out-of-scope-for-v1 reasoning as RetroArch .state files, see common.go.
// Other DraStic subfolders (nds/cheats, nds/bg, nds/slot2, nds/optional)
// are not save data at all and are never visited.
func ScanDraStic(ndsFolder, platformSlug string) ([]model.Save, []error) {
	backupDir, err := pathsafe.Join(ndsFolder, "backup")
	if err != nil {
		return nil, []error{err}
	}

	entries, err := os.ReadDir(backupDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil // no backup/ folder at all: nothing to scan, not an error
		}
		return nil, []error{fmt.Errorf("reading %s: %w", backupDir, err)}
	}

	var saves []model.Save
	var errs []error
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.ToLower(filepath.Ext(name)) != draSticSaveExt {
			continue
		}
		safePath, serr := pathsafe.Join(backupDir, name)
		if serr != nil {
			errs = append(errs, serr)
			continue
		}
		matchKey, _ := MatchKeyFromFilename(name)
		hash, size, modTime, herr := hashFileInfo(safePath)
		if herr != nil {
			errs = append(errs, herr)
			continue
		}
		saves = append(saves, model.Save{
			Platform:    platformSlug,
			MatchKey:    matchKey,
			Slot:        defaultSyncSlot,
			Convention:  model.ConventionDraStic,
			Paths:       []string{safePath},
			ContentHash: hash,
			ModifiedAt:  modTime,
			SizeBytes:   size,
		})
	}
	return saves, errs
}
