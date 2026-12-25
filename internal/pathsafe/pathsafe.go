// Package pathsafe is the single, shared bounds-check used anywhere a
// destination or source path is built from untrusted input (a scanned SD
// card, a server-supplied filename) before it's opened on disk.
//
// internal/mapping and internal/syncengine each used to carry their own,
// independently maintained copy of this logic. Drift between two copies of
// a security-critical check is a realistic failure mode — a future
// hardening (symlink-escape handling, a case-insensitive-filesystem check)
// applied to one copy and not the other would silently leave the other
// package less safe without either test suite calling it out (SEC01
// finding #3) — so both packages now import this one.
package pathsafe

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Join joins root with the given relative path components and verifies the
// result is still inside root before returning it — the zip-slip/path-
// traversal check SECURITY.md section 4 requires.
func Join(root string, elems ...string) (string, error) {
	cleanRoot := filepath.Clean(root)
	full := filepath.Join(append([]string{cleanRoot}, elems...)...)
	full = filepath.Clean(full)

	rel, err := filepath.Rel(cleanRoot, full)
	if err != nil {
		return "", fmt.Errorf("pathsafe: path %q cannot be related to root %q: %w", full, cleanRoot, err)
	}
	// rel == "." means full == cleanRoot exactly, which is fine. Anything
	// starting with ".." means full escaped root — reject outright rather
	// than attempting to sanitize it back into place.
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("pathsafe: path %q escapes root %q (rejected, not sanitized)", full, cleanRoot)
	}
	return full, nil
}

// WithinRoot checks that an already-constructed absolute path (e.g. one
// produced earlier by Join) is still within root. This is defense in
// depth: such a path should already be safe by construction, but the cost
// of re-checking before any write is negligible — per SECURITY.md section
// 4, "never build a destination path ... without first checking the
// result."
func WithinRoot(root, path string) error {
	cleanRoot := filepath.Clean(root)
	cleanPath := filepath.Clean(path)
	rel, err := filepath.Rel(cleanRoot, cleanPath)
	if err != nil {
		return fmt.Errorf("pathsafe: path %q cannot be related to root %q: %w", cleanPath, cleanRoot, err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("pathsafe: refusing to write outside %q: %q", cleanRoot, cleanPath)
	}
	return nil
}
