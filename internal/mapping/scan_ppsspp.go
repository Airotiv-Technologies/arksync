package mapping

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"sort"
	"time"

	"arksync/internal/model"
	"arksync/internal/pathsafe"
)

// pspTitleIDPattern recognizes a PSP title ID prefix: four uppercase
// letters followed by five digits (e.g. "ULUS10015", "ULES01234",
// "NPUG80000"), per Sony's own PSP title-ID convention. PPSSPP names each
// save-data folder starting with the owning game's title ID, with the
// remainder of the folder name being a game-chosen save slot/tag (e.g.
// "ULUS10015GUI").
var pspTitleIDPattern = regexp.MustCompile(`^([A-Z]{4}[0-9]{5})(.*)$`)

// maxPPSSPPSaveBytes caps the total size this scanner will hash for one
// SAVEDATA folder (a save unit can be several files: save data, an icon,
// a screenshot). Generous but finite, per SECURITY.md section 3's
// "explicit sanity cap before allocating/reading" principle.
const maxPPSSPPSaveBytes = 32 * 1024 * 1024

// ScanPPSSPPSaveData scans pspFolder (the ArkOS "psp" platform folder) for
// ConventionPPSSPPSaveData saves: pspFolder/ppsspp/PSP/SAVEDATA/<folder>/,
// one folder per game+save-slot, named starting with the PSP title ID.
// Unlike every other convention in this package, the "save" here is a
// directory of files treated as one unit (param.sfo metadata, the actual
// save binary, often an icon/screenshot) — Save.Paths lists every file in
// that directory.
//
// PROVISIONAL: Save.ContentHash for this convention is NOT a hash of a
// single uploaded file the way it is for every other convention — it is an
// aggregate hash computed by hashing, in sorted-filename order, each
// file's relative name and content together. This is sufficient for local
// change detection (if anything inside the folder changes, the aggregate
// hash changes) but is almost certainly NOT what RomM's real
// content_hash/upload model expects for a multi-file save unit — whether
// RomM wants these zipped into one blob, uploaded as multiple separate
// saves, or something else entirely is unconfirmed and depends on API01.5
// validating against a real instance. See docs-work/DOC-MAP01.md.
//
// Save-states (PSP/PPSSPP_STATE/) and cheats (PSP/Cheats/<GameID>.ini) are
// not scanned — out of scope for the same reason as every other
// save-state exclusion in this package (see common.go).
func ScanPPSSPPSaveData(pspFolder, platformSlug string) ([]model.Save, []error) {
	saveDataDir, err := pathsafe.Join(pspFolder, "ppsspp", "PSP", "SAVEDATA")
	if err != nil {
		return nil, []error{err}
	}

	entries, err := os.ReadDir(saveDataDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, []error{fmt.Errorf("reading %s: %w", saveDataDir, err)}
	}

	var saves []model.Save
	var errs []error
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		folderName := e.Name()
		saveDir, serr := pathsafe.Join(saveDataDir, folderName)
		if serr != nil {
			errs = append(errs, serr)
			continue
		}

		matchKey := folderName
		if m := pspTitleIDPattern.FindStringSubmatch(folderName); m != nil {
			matchKey = m[1] // the GameID portion; the slot suffix (m[2]) is discarded for matching purposes, see doc comment
		} else {
			errs = append(errs, fmt.Errorf("%s: folder name does not look like a PSP title ID; using the full name as match key", folderName))
		}

		paths, hash, size, modTime, herr := hashSaveDataDir(saveDir)
		if herr != nil {
			errs = append(errs, herr)
			continue
		}
		if len(paths) == 0 {
			continue // empty save-slot folder, nothing to sync
		}

		saves = append(saves, model.Save{
			Platform:    platformSlug,
			MatchKey:    matchKey,
			Slot:        defaultSyncSlot,
			Convention:  model.ConventionPPSSPPSaveData,
			Paths:       paths,
			ContentHash: hash,
			ModifiedAt:  modTime,
			SizeBytes:   size,
		})
	}
	return saves, errs
}

// hashSaveDataDir walks one SAVEDATA/<folder> directory (non-recursively —
// PPSSPP does not nest further here) and returns every regular file's
// absolute path, an aggregate content hash, the total size, and the
// latest modification time among them.
func hashSaveDataDir(dir string) (paths []string, hash string, totalSize int64, latest time.Time, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, "", 0, time.Time{}, fmt.Errorf("reading %s: %w", dir, err)
	}

	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)

	h := md5.New()
	for _, name := range names {
		p, serr := pathsafe.Join(dir, name)
		if serr != nil {
			return nil, "", 0, time.Time{}, serr
		}
		st, serr := os.Stat(p)
		if serr != nil {
			return nil, "", 0, time.Time{}, fmt.Errorf("stat %s: %w", p, serr)
		}
		if !st.Mode().IsRegular() {
			continue
		}
		totalSize += st.Size()
		if totalSize > maxPPSSPPSaveBytes {
			return nil, "", 0, time.Time{}, fmt.Errorf("%s: total save-data size exceeds %d byte cap", dir, maxPPSSPPSaveBytes)
		}
		if st.ModTime().After(latest) {
			latest = st.ModTime()
		}

		content, rerr := os.ReadFile(p)
		if rerr != nil {
			return nil, "", 0, time.Time{}, fmt.Errorf("read %s: %w", p, rerr)
		}
		h.Write([]byte(name))
		h.Write([]byte{0})
		h.Write(content)

		paths = append(paths, p)
	}
	return paths, hex.EncodeToString(h.Sum(nil)), totalSize, latest, nil
}
