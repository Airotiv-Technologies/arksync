// Package cardmarker implements MAR01.1/MAR01.2: a small marker file written
// at the root of the EASYROMS card itself (not just this installation's own
// config.local.json) naming which RomM accounts the card belongs to, so
// inserting the same card into a different machine/installation doesn't ask
// the "which account(s)?" question again.
//
// This package deliberately knows nothing about the TUI/CLI prompt UI or the
// sync engine — see ResolveCardOwners for the one piece of decision logic it
// does own (MAR01.2's "no marker yet" fallback), which both frontends (CLI
// and TUI) call into so that logic exists exactly once.
package cardmarker

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"arksync/internal/pathsafe"
)

// FileName is the marker file's name at the card's root. Leading dot: it's
// metadata about the card, not a game/save/ROM a scanner or an emulator
// should ever look at — every internal/mapping scanner only ever descends
// into named platform folders, never the EASYROMS root's own loose files, so
// this is in no danger of being mistaken for ROM/save content.
const FileName = ".arksync-owners.json"

// maxMarkerBytes caps how much of the marker file this package will ever
// read — a defensive ceiling (SECURITY.md's general posture toward
// card-adjacent data, applied here the same way cmd/arksync/card.go caps
// /proc/mounts), not a realistic expectation: a real marker is a short JSON
// array of usernames.
const maxMarkerBytes = 64 * 1024

// maxUsernames caps how many usernames a single marker file can name, for
// the same reason as maxMarkerBytes: nothing about this feature needs more
// than a handful of people sharing one card.
const maxUsernames = 64

// maxUsernameLen is the longest a single username is accepted as, once
// read back from a marker file — long enough for any real RomM username,
// short enough to keep MAR01.5's renamed-ROM filenames (which embed the
// username) sane.
const maxUsernameLen = 64

// Marker is the on-disk JSON shape of the card's owner marker file.
type Marker struct {
	// Usernames is every RomM account this card has been marked as
	// belonging to (MAR01.1's "list of users, not a single owner" decision).
	Usernames []string `json:"usernames"`
}

// Path returns the marker file's path under cardRoot, bounds-checked via
// internal/pathsafe the same way every other on-card path this codebase
// builds is (SECURITY.md section 4) — cardRoot itself is trusted (it is
// this installation's own resolved EASYROMS mount point), but routing it
// through pathsafe.Join costs nothing and keeps this package consistent with
// the rest of the codebase's "never build an on-card path any other way"
// rule.
func Path(cardRoot string) (string, error) {
	return pathsafe.Join(cardRoot, FileName)
}

// isSafeUsername reports whether a username read back from a marker file is
// safe to trust: non-empty once trimmed, within maxUsernameLen, and free of
// path separators, NUL, and other control characters. A marker file travels
// with the card across machines/installations — unlike this installation's
// own config.local.json, it could in principle have been written (or
// tampered with) by a different, possibly compromised, installation — so
// every username coming out of Load is validated before any caller can use
// it, in particular before MAR01.5 ever embeds one in a locally-generated
// ROM file name.
func isSafeUsername(u string) bool {
	if u == "" || len(u) > maxUsernameLen {
		return false
	}
	if strings.ContainsAny(u, "/\\\x00") {
		return false
	}
	for _, r := range u {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// normalizeUsernames trims, drops unsafe/duplicate/empty entries, caps the
// result at maxUsernames, and returns it in a stable (sorted) order — both
// for Load (defending against a corrupt/hostile marker) and Save (so the
// file on disk is deterministic rather than depending on caller-supplied
// order, which makes this package's own tests and any manual inspection of
// the file simpler).
func normalizeUsernames(raw []string) []string {
	seen := make(map[string]bool, len(raw))
	var out []string
	for _, u := range raw {
		u = strings.TrimSpace(u)
		if !isSafeUsername(u) || seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
		if len(out) >= maxUsernames {
			break
		}
	}
	sort.Strings(out)
	return out
}

// Load reads and parses cardRoot's marker file. A missing marker file is not
// an error: it returns (nil, nil), the normal "this card has never been
// marked" case. A present-but-corrupt/oversized/empty-after-validation
// marker is also not fatal — it returns (nil, nil) as well, since a marker
// is a convenience, not a security boundary or the only copy of anything:
// MAR01.2's existing-ResolveSyncAccount fallback (or, failing that, a fresh
// prompt) is always a safe, available next step, so Load never asks a
// caller to abort a sync over a marker file it can't make sense of. The
// returned error is reserved for propagating why, so callers can still
// surface a warning about it instead of silently proceeding as if nothing
// was ever written there.
func Load(cardRoot string) (*Marker, error) {
	path, err := Path(cardRoot)
	if err != nil {
		return nil, err
	}

	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("cardmarker: opening %s: %w", path, err)
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxMarkerBytes+1))
	if err != nil {
		return nil, fmt.Errorf("cardmarker: reading %s: %w", path, err)
	}
	if len(data) > maxMarkerBytes {
		return nil, fmt.Errorf("cardmarker: %s is larger than %d bytes; refusing to parse (looks corrupted)", path, maxMarkerBytes)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		// An empty file (e.g. truncated by a card pulled mid-write before
		// MAR01.2's atomic Save existed, or hand-created by a user) is
		// treated the same as "no marker", not a parse error.
		return nil, nil
	}

	var m Marker
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("cardmarker: %s is not valid JSON: %w", path, err)
	}

	m.Usernames = normalizeUsernames(m.Usernames)
	return &m, nil
}

// Save writes usernames to cardRoot's marker file, deduplicated/validated
// via normalizeUsernames. Writing is a write-to-temp-then-rename (same
// pattern internal/syncengine uses for every on-card overwrite —
// SECURITY.md section 4): if the card is pulled mid-write, the result is
// either the old marker (untouched) or no marker at all, never a
// half-written/corrupt one.
//
// usernames must not be empty once normalized — an "owned by nobody" marker
// would defeat the entire feature (the next insertion would have nothing to
// resolve automatically) — callers should not call Save with an empty
// selection in the first place (MAR01.3's prompt refuses to resolve one).
func Save(cardRoot string, usernames []string) error {
	normalized := normalizeUsernames(usernames)
	if len(normalized) == 0 {
		return fmt.Errorf("cardmarker: refusing to write a marker with no usernames")
	}

	path, err := Path(cardRoot)
	if err != nil {
		return err
	}

	data, err := json.MarshalIndent(Marker{Usernames: normalized}, "", "  ")
	if err != nil {
		return fmt.Errorf("cardmarker: encoding marker: %w", err)
	}

	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".arksync-owners-*.tmp")
	if err != nil {
		return fmt.Errorf("cardmarker: creating temp file in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		return fmt.Errorf("cardmarker: writing %s: %w", tmpPath, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("cardmarker: closing %s: %w", tmpPath, err)
	}
	// Not secret data (just a list of usernames already visible in this
	// installation's own config), so no special permission bits are needed
	// beyond the process umask — unlike rommclient.SaveConfig's credential
	// file.
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("cardmarker: replacing %s: %w", path, err)
	}
	cleanup = false
	return nil
}

// UsernamesOf returns m's usernames, nil-safe (a nil Marker — "no marker was
// ever loaded" — reports no usernames rather than panicking).
func UsernamesOf(m *Marker) []string {
	if m == nil {
		return nil
	}
	return m.Usernames
}
