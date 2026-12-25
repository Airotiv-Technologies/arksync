package mapping

import (
	"path/filepath"
	"regexp"
	"strings"
)

// hashSuffixPattern matches a trailing ".{32 hex chars}" segment on a
// filename stem — the pattern Genesis Plus GX (and other libretro cores
// that hash-suffix their save filenames to avoid collisions) uses, e.g.
// "Advanced Military Commander.4b5bca8b510508a7121e2a96b45ee4ac.sav". Once
// the file extension itself has already been stripped, this pattern
// recognizes an embedded 32-hex-character segment (MD5-sized, though this
// code does not assume it necessarily validates as MD5 of anything in
// particular — it only needs to recognize the shape) and strips it too, to
// recover the real game basename as the match key.
var hashSuffixPattern = regexp.MustCompile(`^(.*)\.([0-9a-fA-F]{32})$`)

// MatchKeyFromFilename derives the RomM-matching key (MAP01.6 input) from a
// save file's base name, for the RetroArch-flat and DraStic conventions
// (where the key is "the ROM's basename", optionally hash-suffixed).
//
// It returns the stripped basename and, if one was found and removed, the
// hash segment itself (lowercased) as the second return value — callers
// that want to log/inspect the hash (e.g. to detect two different ROM
// dumps saving under the same display name) can use it; MAP01.6's matching
// only needs the first.
//
// This only strips ONE trailing extension (the save file's own, e.g.
// ".sav") before checking for a hash segment — it does not try to guess
// which of several dots in a name is "the real" extension when the display
// name itself legitimately contains dots (e.g. "Mr. Driller"), since only
// the hash segment immediately before the save extension is a convention
// this project has confirmed (see ARKOS-SD-CARD-NOTES.md).
func MatchKeyFromFilename(filename string) (matchKey string, hash string) {
	base := filepath.Base(filename)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)

	if m := hashSuffixPattern.FindStringSubmatch(stem); m != nil {
		return m[1], strings.ToLower(m[2])
	}
	return stem, ""
}
