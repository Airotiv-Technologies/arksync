package mapping

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"regexp"
	"time"
)

// maxSaveFileBytes is a sanity cap applied when reading a candidate save
// file to hash it. Real saves/save-states are at most a few MB; a
// multi-gigabyte "save file" on a corrupted or weird card is a sign
// something is wrong, not something to read into memory wholesale
// (SECURITY.md section 3's "never trust a length to be reasonable
// implicitly" principle applies just as much to exFAT file sizes as to
// ext4 structure fields, even though exFAT reads go through Go's trusted
// stdlib rather than hand-rolled sector parsing).
const maxSaveFileBytes = 64 * 1024 * 1024

// defaultSyncSlot is the stable slot name this package's scanners send for
// every save-file convention that represents an ongoing memory-card-style
// save meant to be kept in sync across syncs (RetroArch, DraStic, arcade,
// PPSSPP) — see model.Save.Slot's doc comment for the confirmed protocol
// semantics this is built against: a non-null, stable slot name is what
// pairs a save with the same server-side save across negotiations.
//
// Design decision (API01.5 correction pass, 2026-10-29, see
// docs-work/DOC-MAP01.md section 2.7): every convention in this package
// produces exactly one save file (or file-set) per game today — there is no
// existing concept of multiple alternate save slots for the same game on
// this card (e.g. no "slot 1"/"slot 2" save selection surfaced by any
// scanner here) — so one constant, shared stable slot name is sufficient
// for all of them rather than inventing per-convention slot naming that
// nothing on the card actually distinguishes. "default" was chosen as a
// descriptive, unambiguous name; RomM's own docs use "autosave" as their
// example, but nothing about these conventions is specifically an
// autosave-named concept, so a more neutral name was preferred.
//
// ConventionDuckStationResume is deliberately NOT included here — see
// duckstation.go's own comment on why that convention sends "" (archival)
// instead.
const defaultSyncSlot = "default"

// DefaultSyncSlot exports defaultSyncSlot for internal/syncengine's
// resolveRestoreDestination (COR01.1 follow-up, 2026-10-31 — found against a
// real card/server, see docs-work/DOC-MAP01.md section 2.7's "RomM's own
// docs use 'autosave' as their example" note above): every convention in
// this package produces saves under this one slot name only, so a RomM
// decision for any OTHER slot (e.g. "autosave," which this package never
// produces and which turned out to be a distinct, separately-versioned save
// on a real server) has no scanner-produced destination to restore into.
// Resolving a destination for it anyway guesses the same path the real
// "default" save already owns under ConventionRetroArchFlat (same ROM, same
// directory, same basename) — a real run hit exactly this: two decisions
// (slot "default" and slot "autosave") for one ROM both resolved to the
// identical local .srm path, and whichever executed second silently
// clobbered the other, discarding a real, newer save with a stale one.
const DefaultSyncSlot = defaultSyncSlot

// metadataNames are EmulationStation/ArkOS bookkeeping files that live
// alongside ROMs but are never save data — scanners must skip them rather
// than risk treating e.g. gamelist.xml as some unrecognized save extension.
var metadataNames = map[string]bool{
	"gamelist.xml":     true,
	"gamelist.xml.old": true,
}

// metadataDirNames are directories that hold ES-DE/ArkOS metadata (box art,
// etc.), never save data. Scanners skip descending into these entirely.
var metadataDirNames = map[string]bool{
	"downloaded_images": true,
	"images":            true,
	"videos":            true,
	"manuals":           true,
}

// saveStateExtPattern recognizes RetroArch/DraStic save-STATE files
// (.state, .state.auto, .state1, .state2, ...) as distinct from actual
// memory-card/battery saves (.srm, .sav, .dsv, ...).
//
// Scope decision (documented in docs-work/DOC-MAP01.md, driven by the open
// question recorded in ARKOS-SD-CARD-NOTES.md "Still open"): save states
// are explicitly OUT OF SCOPE for the scanners in this package for v1. It
// is still not confirmed whether RomM's Device Sync Protocol has any
// first-class concept of a "save state" distinct from a memory-card "save"
// at all — slot *nullability* semantics are now confirmed (see
// model.Save.Slot's doc comment), but that's a separate question from
// whether a RetroArch .state file should be treated as the same kind of
// sync unit as a memory-card .srm at all. The one confirmed exception,
// DuckStation's resume file, is handled by its own dedicated
// convention/scanner in duckstation.go, deliberately sent with a null/""
// slot rather than a stable one (see that file's comment). Scanning and
// attempting to sync every RetroArch .state/.state.auto/.state1 file as if
// it had the same semantics as a memory-card save would still be guessing
// at an unresolved protocol question; better to not produce them at all
// than to guess.
var saveStateExtPattern = regexp.MustCompile(`(?i)\.state(\.auto|[0-9]+)?$`)

func isSaveStateFile(name string) bool {
	return saveStateExtPattern.MatchString(name)
}

// hashFileInfo stats and MD5-hashes a candidate save file, applying
// maxSaveFileBytes as a hard cap. Returns an error (not a panic) for
// anything unreadable, oversized, empty, or not a regular file — callers
// should skip the entry and keep scanning rather than abort the whole walk.
//
// The empty-file rejection exists because a 0-byte save is never real save
// data on any convention this package scans: RetroArch (and other cores)
// create the save file as soon as a game is loaded, before anything has
// actually been written to it, so a 0-byte file on disk means "no save yet"
// rather than "an empty save." Treating it as a real Save would let it
// silently overwrite a non-empty save on RomM (via upload, if the local
// side were considered newer) or a non-empty local save on another device
// (via download) with nothing — found against a real card where a 0-byte
// placeholder .srm synced clean (valid MD5 round-trip both ways) and
// clobbered the on-disk file despite RomM still holding the real 128KB
// save. Skipping it here instead means the matcher/planner see "no local
// save," and the existing RestoreUnlisted path (resolveRestoreDestination,
// ConventionRetroArchFlat) downloads RomM's real copy next to the ROM
// instead.
func hashFileInfo(path string) (hash string, size int64, modTime time.Time, err error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", 0, time.Time{}, fmt.Errorf("stat %s: %w", path, err)
	}
	if !st.Mode().IsRegular() {
		return "", 0, time.Time{}, fmt.Errorf("%s: not a regular file", path)
	}
	if st.Size() == 0 {
		return "", 0, time.Time{}, fmt.Errorf("%s: 0 bytes — not a real save (likely an unwritten placeholder), skipping", path)
	}
	if st.Size() > maxSaveFileBytes {
		return "", 0, time.Time{}, fmt.Errorf("%s: %d bytes exceeds %d byte cap for a save file", path, st.Size(), maxSaveFileBytes)
	}

	f, err := os.Open(path)
	if err != nil {
		return "", 0, time.Time{}, fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()

	h := md5.New()
	// io.LimitReader as defense in depth even though Stat already checked
	// size above — guards against a file growing between stat and read.
	if _, err := io.Copy(h, io.LimitReader(f, maxSaveFileBytes+1)); err != nil {
		return "", 0, time.Time{}, fmt.Errorf("hashing %s: %w", path, err)
	}
	return hex.EncodeToString(h.Sum(nil)), st.Size(), st.ModTime(), nil
}
