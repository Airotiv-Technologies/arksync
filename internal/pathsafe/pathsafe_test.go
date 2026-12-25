package pathsafe

import (
	"path/filepath"
	"testing"
)

func TestJoin_StaysInsideRoot(t *testing.T) {
	root := t.TempDir()
	p, err := Join(root, "sub", "file.srm")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := filepath.Join(root, "sub", "file.srm")
	if p != want {
		t.Errorf("Join = %q, want %q", p, want)
	}
}

func TestJoin_RejectsEscape(t *testing.T) {
	root := t.TempDir()
	_, err := Join(root, "..", "..", "etc", "passwd")
	if err == nil {
		t.Fatal("expected an error for a path escaping root, got nil")
	}
}

func TestJoin_RejectsEscapeViaEmbeddedDotDot(t *testing.T) {
	root := t.TempDir()
	_, err := Join(root, "sub", "..", "..", "outside")
	if err == nil {
		t.Fatal("expected an error for a path that nets out above root")
	}
}

func TestJoin_RootItselfIsFine(t *testing.T) {
	root := t.TempDir()
	p, err := Join(root)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if p != filepath.Clean(root) {
		t.Errorf("Join(root) = %q, want %q", p, filepath.Clean(root))
	}
}

func TestWithinRoot_AcceptsPathInsideRoot(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "sub", "file.srm")
	if err := WithinRoot(root, p); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestWithinRoot_RejectsPathOutsideRoot(t *testing.T) {
	root := t.TempDir()
	if err := WithinRoot(root, filepath.Join(root, "..", "outside")); err == nil {
		t.Fatal("expected an error for a path outside root, got nil")
	}
}

func TestWithinRoot_RejectsExactParent(t *testing.T) {
	// Unlike TestWithinRoot_RejectsPathOutsideRoot (which nets out to
	// root's-parent-plus-a-component, matching the ".."+separator prefix
	// check), this path cleans to exactly root's parent -- i.e. rel == ".."
	// with no further path segments -- exercising the other half of the
	// `rel == ".." || strings.HasPrefix(rel, "../")` condition.
	root := t.TempDir()
	parent := filepath.Dir(root)
	if err := WithinRoot(root, parent); err == nil {
		t.Fatal("expected an error for a path that is exactly root's parent")
	}
}

func TestWithinRoot_AcceptsRootItself(t *testing.T) {
	root := t.TempDir()
	if err := WithinRoot(root, root); err != nil {
		t.Errorf("unexpected error for root compared against itself: %v", err)
	}
}

// TestWithinRoot_RelErrorOnMismatchedAbsoluteness exercises the
// filepath.Rel error branch directly: Rel returns an error when one path
// is absolute and the other relative (it would need the current working
// directory to relate them), which is reachable here because root and path
// are independent caller-supplied arguments -- unlike Join, where the
// candidate path is always derived from root itself and therefore always
// shares its absoluteness (see the Join tests' comment on the equivalent,
// unreachable branch in Join).
func TestWithinRoot_RelErrorOnMismatchedAbsoluteness(t *testing.T) {
	root := t.TempDir() // absolute
	if err := WithinRoot(root, "relative/path"); err == nil {
		t.Fatal("expected an error when path cannot be related to an absolute root without the cwd")
	}
}

func TestJoin_RejectsExactParentWithNoTrailingSegments(t *testing.T) {
	// Covers the `rel == ".."` exact-match half of the condition (as
	// opposed to the "../something" prefix case already covered by
	// TestJoin_RejectsEscape/TestJoin_RejectsEscapeViaEmbeddedDotDot): a
	// single ".." element nets out to exactly root's parent, with nothing
	// appended after it.
	root := t.TempDir()
	if _, err := Join(root, ".."); err == nil {
		t.Fatal("expected an error for a path that is exactly root's parent")
	}
}

// NOTE on the one remaining uncovered branch in Join (the `if err != nil`
// handling filepath.Rel's error, pathsafe.go lines 29-31): it is
// unreachable through Join as written, and left uncovered rather than
// faked. filepath.Rel only errors when its two arguments have mismatched
// absoluteness (one absolute, one relative) in a way that would require
// knowing the current working directory. In Join, the second argument
// ("full") is always produced by filepath.Join(cleanRoot, elems...), and
// filepath.Join never changes a path's absoluteness relative to its first
// element (an absolute first element stays absolute; a relative one stays
// relative, even if an element in elems looks absolute -- confirmed
// experimentally: filepath.Join("foo", "/bar") == "foo/bar", not "/bar").
// So cleanRoot and full always agree on absoluteness for every string
// root/elems combination, and filepath.Rel(cleanRoot, full) can never hit
// that error path on this (or any POSIX) platform. WithinRoot's identical-
// looking branch *is* reachable (and is covered above) because its two
// arguments are independent, caller-supplied strings rather than one being
// derived from the other.
