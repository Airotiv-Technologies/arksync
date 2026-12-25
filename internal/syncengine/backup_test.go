package syncengine

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBackupPathFor_MirrorsRelativeStructure(t *testing.T) {
	root := "/mnt/EASYROMS"
	src := filepath.Join(root, "snes", "Game.srm")
	when := time.Date(2026, 10, 29, 15, 30, 0, 0, time.UTC)

	got := BackupPathFor(root, "/backups", src, when)
	want := filepath.Join("/backups", "snes", "Game.srm.20261029T153000Z.bak")
	if got != want {
		t.Errorf("BackupPathFor = %q, want %q", got, want)
	}
}

// TestBackupPathFor_FallsBackWhenOutsideRoot covers the defensive fallback:
// a srcPath that isn't under root at all (shouldn't happen for anything
// this package itself produces) still gets a flat, basename-only backup
// path rather than an error or a nonsensical path.
func TestBackupPathFor_FallsBackWhenOutsideRoot(t *testing.T) {
	root := "/mnt/EASYROMS"
	src := "/completely/unrelated/Game.srm"
	when := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	got := BackupPathFor(root, "/backups", src, when)
	want := filepath.Join("/backups", "Game.srm.20260101T000000Z.bak")
	if got != want {
		t.Errorf("BackupPathFor = %q, want %q (flat fallback)", got, want)
	}
}

func TestBackupExisting_NoExistingFileIsNotAnError(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)

	backupPath, err := eng.backupExisting(filepath.Join(root, "snes", "DoesNotExist.srm"))
	if err != nil {
		t.Fatalf("backupExisting: unexpected error: %v", err)
	}
	if backupPath != "" {
		t.Errorf("backupExisting: backupPath = %q, want empty for a nonexistent destPath", backupPath)
	}
}

func TestBackupExisting_PermissionDeniedOpeningSource(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root; permission bits don't block access")
	}
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)

	destPath := filepath.Join(root, "snes", "Game.srm")
	writeFile(t, destPath, []byte("secret"))
	if err := os.Chmod(destPath, 0o000); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	defer os.Chmod(destPath, 0o600)

	_, err := eng.backupExisting(destPath)
	if err == nil {
		t.Fatal("backupExisting: expected a permission error, got nil")
	}
}

func TestBackupExisting_MkdirAllFailsWhenBackupDirParentIsAFile(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)

	destPath := filepath.Join(root, "snes", "Game.srm")
	writeFile(t, destPath, []byte("content"))

	// Make the backup dir's parent a regular file, so MkdirAll(dir) fails.
	blocker := filepath.Join(t.TempDir(), "blocker")
	writeFile(t, blocker, []byte("not a directory"))
	eng.backupDir = filepath.Join(blocker, "backups")

	_, err := eng.backupExisting(destPath)
	if err == nil {
		t.Fatal("backupExisting: expected an error creating the backup dir, got nil")
	}
}

func TestBackupExisting_CollidingBackupFileAlreadyExists(t *testing.T) {
	root := t.TempDir()
	fixedNow := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	eng := newTestEngineNoServer(t, root)
	eng.now = func() time.Time { return fixedNow }

	destPath := filepath.Join(root, "snes", "Game.srm")
	writeFile(t, destPath, []byte("content"))

	expectedBackup := BackupPathFor(root, eng.backupDir, destPath, fixedNow)
	writeFile(t, expectedBackup, []byte("already there"))

	_, err := eng.backupExisting(destPath)
	if err == nil {
		t.Fatal("backupExisting: expected an error when the backup path already exists (O_EXCL), got nil")
	}
}

func TestBackupThenRename_RenameFailureLeavesBackupButReturnsErr(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)

	destPath := filepath.Join(root, "snes", "Game.srm")
	writeFile(t, destPath, []byte("original"))

	backupPath, err := eng.backupThenRename(destPath, filepath.Join(root, "snes", "does-not-exist-tmp"))
	if err == nil {
		t.Fatal("backupThenRename: expected a rename error, got nil")
	}
	if backupPath == "" {
		t.Fatal("backupThenRename: expected a non-empty backupPath even though rename failed (the backup itself succeeded)")
	}
	if _, statErr := os.Stat(backupPath); statErr != nil {
		t.Fatalf("backupThenRename: backup file not actually on disk: %v", statErr)
	}
	// destPath itself must be untouched (os.Rename never partially applies).
	if got := readFile(t, destPath); string(got) != "original" {
		t.Fatalf("destPath was modified despite the rename failing: got %q", got)
	}
}

func TestOverwriteLocalFile_Success(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)

	destPath := filepath.Join(root, "snes", "Game.srm")
	writeFile(t, destPath, []byte("old content"))

	backupPath, err := eng.OverwriteLocalFile(root, destPath, []byte("new content"))
	if err != nil {
		t.Fatalf("OverwriteLocalFile: %v", err)
	}
	if backupPath == "" {
		t.Fatal("OverwriteLocalFile: expected a non-empty backupPath for an existing file")
	}
	if got := readFile(t, destPath); string(got) != "new content" {
		t.Fatalf("destPath content = %q, want %q", got, "new content")
	}
	if got := readFile(t, backupPath); string(got) != "old content" {
		t.Fatalf("backup content = %q, want %q", got, "old content")
	}
}

func TestOverwriteLocalFile_NoPriorFileStillSucceeds(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)
	destDir := filepath.Join(root, "snes")
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	destPath := filepath.Join(destDir, "New.srm")

	backupPath, err := eng.OverwriteLocalFile(root, destPath, []byte("fresh content"))
	if err != nil {
		t.Fatalf("OverwriteLocalFile: %v", err)
	}
	if backupPath != "" {
		t.Errorf("backupPath = %q, want empty (nothing existed to back up)", backupPath)
	}
	if got := readFile(t, destPath); string(got) != "fresh content" {
		t.Fatalf("destPath content = %q, want %q", got, "fresh content")
	}
}

func TestOverwriteLocalFile_RejectsPathOutsideRoot(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)

	outside := filepath.Join(t.TempDir(), "Escape.srm")
	if _, err := eng.OverwriteLocalFile(root, outside, []byte("x")); err == nil {
		t.Fatal("OverwriteLocalFile: expected a path-safety error for a destPath outside root, got nil")
	}
}

func TestOverwriteLocalFile_TempFileCreateFails(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)

	// destPath's directory doesn't exist, so CreateTemp(dir, ...) fails.
	destPath := filepath.Join(root, "does-not-exist-dir", "Game.srm")
	if _, err := eng.OverwriteLocalFile(root, destPath, []byte("x")); err == nil {
		t.Fatal("OverwriteLocalFile: expected an error creating the temp file, got nil")
	}
}

func TestOverwriteLocalFile_BackupFailurePropagatesWrappedError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root; permission bits don't block access")
	}
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)

	destPath := filepath.Join(root, "snes", "Game.srm")
	writeFile(t, destPath, []byte("secret"))
	if err := os.Chmod(destPath, 0o000); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	defer os.Chmod(destPath, 0o600)

	_, err := eng.OverwriteLocalFile(root, destPath, []byte("new"))
	if err == nil {
		t.Fatal("OverwriteLocalFile: expected the backup failure to propagate as an error, got nil")
	}
}
