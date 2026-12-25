package mapping

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"time"

	"arksync/internal/mapping/ext4"
	"arksync/internal/model"
)

// duckStationSavestatesPath is the one fixed, well-known directory on the
// ArkOS root (ext4) partition that MAP01.4 reads — per
// ARKOS-SD-CARD-NOTES.md's "Root partition re-checked" finding, it is the
// ONLY thing on the root partition relevant to sync; everything else
// (ScummVM, DuckStation's own memory-card saves) is redirected to EASYROMS
// by ArkOS's own per-emulator config and is already covered by the EASYROMS
// scanners in this package.
const duckStationSavestatesPath = "/home/ark/.config/duckstation/savestates"

// duckStationResumeFilePattern matches "<disc-serial>_resume.sav", e.g.
// "SCUS-94424_resume.sav". The serial format itself (region prefix + dash
// + digits) is a PlayStation disc-serial convention, not something this
// project invented.
var duckStationResumeFilePattern = regexp.MustCompile(`^([A-Za-z]{3,4}-[0-9]{3,5})_resume\.sav$`)

// ScanDuckStationResume lists duckStationSavestatesPath on the given ext4
// filesystem (the ArkOS root partition, opened read-only via ext4.Open) and
// returns one model.Save per "<serial>_resume.sav" file found. It does NOT
// know the set of serials ahead of time — it discovers them by listing the
// directory, which is why MAP01.4 needed ext4.FS.ReadDir, not just
// ext4.FS.ReadFile against a single hardcoded path.
//
// platformSlug should be the RomM slug for PlayStation (psx) — the same
// platform the regular EASYROMS psx/ scan uses, since a resume save state
// still belongs to a PSX game, just a different save unit (a state, not a
// memory-card save) than ConventionRetroArchFlat/the psx/ folder scan.
//
// Convention is always model.ConventionDuckStationResume; MatchKey is the
// disc serial, exactly as it appears in the filename (no case-folding —
// RomM's own serial format, if it tracks one at all, is unconfirmed; see
// MAP01.6).
//
// A missing savestates directory (this user has never played DuckStation,
// or ArkOS wasn't even configured with it) is not an error — it returns
// (nil, nil). A directory that exists but is empty likewise returns no
// saves without error. Any other ext4-level error (corrupt image, path
// resolves to something unexpected) is returned for the caller to decide
// whether to treat it as fatal or just log it; this function never panics
// regardless of what the image contains (see ext4 package's own bounds
// checking).
func ScanDuckStationResume(fs *ext4.FS, platformSlug string) ([]model.Save, []error) {
	entries, err := fs.ReadDir(duckStationSavestatesPath)
	if err != nil {
		// A missing directory is the common, non-error case (DuckStation
		// never used on this card). Any other error (permission-shaped,
		// corruption-shaped) is still reported, not swallowed — but this
		// function has no reliable way to distinguish "not found" from
		// "corrupt" purely from the ext4 package's error without depending
		// on its internal sentinel, which it does expose (ext4.ErrNotFound).
		if errors.Is(err, ext4.ErrNotFound) {
			return nil, nil
		}
		return nil, []error{fmt.Errorf("listing %s: %w", duckStationSavestatesPath, err)}
	}

	var saves []model.Save
	var errs []error
	for _, e := range entries {
		if e.IsDir {
			continue
		}
		m := duckStationResumeFilePattern.FindStringSubmatch(e.Name)
		if m == nil {
			continue // not a resume file (e.g. some other stray config file)
		}
		serial := m[1]

		filePath := duckStationSavestatesPath + "/" + e.Name
		content, rerr := fs.ReadFile(filePath)
		if rerr != nil {
			errs = append(errs, fmt.Errorf("reading %s: %w", filePath, rerr))
			continue
		}

		sum := md5.Sum(content)
		saves = append(saves, model.Save{
			Platform:   platformSlug,
			MatchKey:   serial,
			Convention: model.ConventionDuckStationResume,
			// Slot is deliberately left "" (archival/no slot), NOT
			// defaultSyncSlot — design decision from the API01.5 correction
			// pass (2026-10-29, see docs-work/DOC-MAP01.md section 2.7). A
			// resume save state is a one-shot snapshot of "where the player
			// currently is mid-disc," overwritten wholesale on every sync
			// rather than meaningfully "kept in sync" slot-to-slot the way a
			// memory-card save is — and per model.Save.Slot's doc comment, a
			// null/"" slot always negotiates as "upload," which matches this
			// convention's actual use (push the current resume state up)
			// better than pairing it with a stable server-side slot would.
			Slot:        "",
			Paths:       []string{filePath}, // a path on the ext4 image, NOT a host filesystem path — see docs-work/DOC-MAP01.md
			ContentHash: hex.EncodeToString(sum[:]),
			// ext4 inodes do carry mtime (ctime/atime/mtime fields parsed by
			// the reader are not currently surfaced through ReadFile/ReadDir
			// — only content). Until that's exposed, ModifiedAt is left zero
			// here rather than guessed; see docs-work/DOC-MAP01.md's open
			// questions. Callers that need a timestamp for negotiate should
			// treat a zero ModifiedAt for this one convention as "unknown",
			// not "epoch."
			ModifiedAt: time.Time{},
			SizeBytes:  int64(len(content)),
		})
	}
	return saves, errs
}
