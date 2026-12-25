package mapping

import (
	"path/filepath"
	"strings"
)

// maxUsernameSuffixLen caps how much of a username MAR01.5's renamed ROM
// copy embeds — long enough for any real RomM username to stay readable in
// a file manager/ArkOS launcher, short enough that a pathological username
// can't produce an absurdly long file name.
const maxUsernameSuffixLen = 32

// SanitizeUsernameForFilename returns username made safe to embed in a local
// file name (MAR01.5's per-user ROM duplicate/rename). It strips path
// separators, NUL, and other filesystem-hostile characters, trims the
// result, and caps its length — the result never contains "/", "\", or a
// ".." segment, so it can never turn RenamedROMFileName's output into a
// path-traversal-capable value, even though a username ultimately comes
// from the card's own marker file (internal/cardmarker), which — unlike
// this installation's own config — travels with the card and could, in
// principle, have been written by a different/compromised installation.
// internal/cardmarker already rejects such usernames at load time; this is
// the second, independent check at the point a username actually becomes
// part of a file name, per SECURITY.md's "never build a destination path
// without checking it" rule.
func SanitizeUsernameForFilename(username string) string {
	var b strings.Builder
	for _, r := range username {
		switch {
		case r == '/' || r == '\\' || r == 0:
			continue
		case r < 0x20 || r == 0x7f:
			continue
		default:
			b.WriteRune(r)
		}
	}
	safe := strings.TrimSpace(b.String())
	safe = strings.Trim(safe, ".") // avoid an all-dots segment ("..", ".")
	if len(safe) > maxUsernameSuffixLen {
		safe = safe[:maxUsernameSuffixLen]
	}
	if safe == "" {
		safe = "user"
	}
	return safe
}

// RenamedROMFileName returns the per-user duplicate file name for
// originalFileName, used when MAR01.5 detects that two or more of a card's
// marked users have (or would have) a save tied to the same rom_id: the
// sanitized username is inserted before the file extension, e.g.
// ("Pokemon FireRed.zip", "gui") -> "Pokemon FireRed_gui.zip". The result is
// always a bare file name (no path separators) — safe to join under the
// original file's own directory via internal/pathsafe.Join, which callers
// must still do rather than trusting this output blindly (defense in
// depth).
//
// Renaming the ROM — rather than the save — is the chosen fix (see
// docs-work/TODO-CONTEXT.md's MAR01 section): every internal/mapping save
// scanner derives a save's on-disk path from the ROM's own file name by
// convention, so giving each user's copy of the ROM a distinct name
// automatically gives them a distinct save path too, without any scanner
// needing to know about per-user ownership at all.
func RenamedROMFileName(originalFileName, username string) string {
	safe := SanitizeUsernameForFilename(username)
	ext := filepath.Ext(originalFileName)
	base := strings.TrimSuffix(originalFileName, ext)
	return base + "_" + safe + ext
}
