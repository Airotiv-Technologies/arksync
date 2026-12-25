package mapping

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHashFileInfo_Success(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "save.srm")
	writeFile(t, path, "hello-save-bytes")

	hash, size, modTime, err := hashFileInfo(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if hash == "" {
		t.Error("hash is empty")
	}
	if size != int64(len("hello-save-bytes")) {
		t.Errorf("size = %d, want %d", size, len("hello-save-bytes"))
	}
	if modTime.IsZero() {
		t.Error("modTime is zero, want the file's real mtime")
	}
}

func TestHashFileInfo_StatError_NonexistentFile(t *testing.T) {
	root := t.TempDir()
	_, _, _, err := hashFileInfo(filepath.Join(root, "does-not-exist.srm"))
	if err == nil {
		t.Fatal("expected an error for a nonexistent file")
	}
}

func TestHashFileInfo_NotRegularFile(t *testing.T) {
	root := t.TempDir()
	dirPath := filepath.Join(root, "a-directory.srm")
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		t.Fatal(err)
	}
	_, _, _, err := hashFileInfo(dirPath)
	if err == nil {
		t.Fatal("expected an error for a directory passed as a candidate save file")
	}
}

func TestHashFileInfo_OversizedFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "huge.srm")
	writeFile(t, path, "x")
	// Inflate via Truncate (sparse) rather than actually writing
	// maxSaveFileBytes+1 real bytes — the cap check happens at Stat time,
	// before any read, so the file's actual content never matters here.
	if err := os.Truncate(path, maxSaveFileBytes+1); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	_, _, _, err := hashFileInfo(path)
	if err == nil {
		t.Fatal("expected an error for a file exceeding maxSaveFileBytes")
	}
}

func TestHashFileInfo_OpenPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: permission bits don't block root's own open()")
	}
	root := t.TempDir()
	path := filepath.Join(root, "noperm.srm")
	writeFile(t, path, "some-bytes")
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { os.Chmod(path, 0o644) })

	_, _, _, err := hashFileInfo(path)
	if err == nil {
		t.Fatal("expected an error opening a file with no read permission")
	}
}
