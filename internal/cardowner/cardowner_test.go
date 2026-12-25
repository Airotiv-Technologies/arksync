package cardowner

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestUsername_NoOwnerFile_ReturnsEmptyNoError(t *testing.T) {
	dir := t.TempDir()

	got, err := Username(dir)

	if err != nil {
		t.Fatalf("Username() error = %v, want nil", err)
	}
	if got != "" {
		t.Fatalf("Username() = %q, want empty", got)
	}
}

func TestUsername_ReadsFirstLineTrimmed(t *testing.T) {
	dir := t.TempDir()
	writeOwnerFile(t, dir, "  alice  \n")

	got, err := Username(dir)

	if err != nil {
		t.Fatalf("Username() error = %v, want nil", err)
	}
	if got != "alice" {
		t.Fatalf("Username() = %q, want %q", got, "alice")
	}
}

func TestUsername_IgnoresLinesAfterFirst(t *testing.T) {
	dir := t.TempDir()
	writeOwnerFile(t, dir, "bob\nsome other note\n")

	got, err := Username(dir)

	if err != nil {
		t.Fatalf("Username() error = %v, want nil", err)
	}
	if got != "bob" {
		t.Fatalf("Username() = %q, want %q", got, "bob")
	}
}

func TestUsername_EmptyFile_ReturnsEmptyNoError(t *testing.T) {
	dir := t.TempDir()
	writeOwnerFile(t, dir, "")

	got, err := Username(dir)

	if err != nil {
		t.Fatalf("Username() error = %v, want nil", err)
	}
	if got != "" {
		t.Fatalf("Username() = %q, want empty", got)
	}
}

func TestUsername_BlankFirstLine_SkipsToNextNonBlankLine(t *testing.T) {
	dir := t.TempDir()
	writeOwnerFile(t, dir, "   \n\ncarol\n")

	got, err := Username(dir)

	if err != nil {
		t.Fatalf("Username() error = %v, want nil", err)
	}
	if got != "carol" {
		t.Fatalf("Username() = %q, want %q", got, "carol")
	}
}

func TestUsername_UnreadableFile_ReturnsError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission bits don't block reads the same way on windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("running as root: permission bits don't block root's own reads")
	}
	dir := t.TempDir()
	writeOwnerFile(t, dir, "alice\n")
	path := filepath.Join(dir, "owner.md")
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	defer os.Chmod(path, 0o644) // let t.TempDir() clean up without surprises

	_, err := Username(dir)
	if err == nil {
		t.Fatal("Username() with an unreadable owner.md: want error, got nil")
	}
}

func TestUsername_DirectoryInPlaceOfFile_ReturnsScanError(t *testing.T) {
	dir := t.TempDir()
	// owner.md as a directory: os.Open succeeds (opening a directory for
	// read is allowed), but reading its contents via the scanner fails —
	// this exercises Username's scanner.Err() branch, distinct from the
	// os.Open failure above.
	if err := os.Mkdir(filepath.Join(dir, "owner.md"), 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := Username(dir)
	if err == nil {
		t.Fatal("Username() with owner.md as a directory: want error, got nil")
	}
}

func writeOwnerFile(t *testing.T, dir, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "owner.md"), []byte(contents), 0o644); err != nil {
		t.Fatalf("writing owner.md: %v", err)
	}
}
