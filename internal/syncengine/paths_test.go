package syncengine

import (
	"path/filepath"
	"testing"
)

// TestDefaultDataDir_XDGSet covers the primary Linux branch: XDG_DATA_HOME
// set, used verbatim with "/arksync" appended.
func TestDefaultDataDir_XDGSet(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_DATA_HOME", xdg)

	got, err := defaultDataDir()
	if err != nil {
		t.Fatalf("defaultDataDir: %v", err)
	}
	want := filepath.Join(xdg, "arksync")
	if got != want {
		t.Errorf("defaultDataDir = %q, want %q", got, want)
	}
}

// TestDefaultDataDir_FallsBackToHomeLocalShare covers the no-XDG-set
// fallback: ~/.local/share/arksync.
func TestDefaultDataDir_FallsBackToHomeLocalShare(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HOME", home)

	got, err := defaultDataDir()
	if err != nil {
		t.Fatalf("defaultDataDir: %v", err)
	}
	want := filepath.Join(home, ".local", "share", "arksync")
	if got != want {
		t.Errorf("defaultDataDir = %q, want %q", got, want)
	}
}

// TestDefaultDataDir_HomeDirUnresolvable covers the error path: no
// XDG_DATA_HOME and no resolvable home directory at all.
func TestDefaultDataDir_HomeDirUnresolvable(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HOME", "")
	// os.UserHomeDir on non-Windows also consults $HOME only on most
	// platforms; clearing it is enough on Linux (this suite's target OS)
	// to make os.UserHomeDir fail.

	if _, err := defaultDataDir(); err == nil {
		t.Fatal("defaultDataDir: expected an error with no HOME/XDG_DATA_HOME set, got nil")
	}
}

func TestDefaultBackupDir_AppendsBackupsSuffix(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_DATA_HOME", xdg)

	got, err := defaultBackupDir()
	if err != nil {
		t.Fatalf("defaultBackupDir: %v", err)
	}
	want := filepath.Join(xdg, "arksync", "backups")
	if got != want {
		t.Errorf("defaultBackupDir = %q, want %q", got, want)
	}
}

func TestDefaultBackupDir_PropagatesDataDirError(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HOME", "")
	if _, err := defaultBackupDir(); err == nil {
		t.Fatal("defaultBackupDir: expected an error, got nil")
	}
}

func TestDefaultLogDir_AppendsSyncLogSuffix(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_DATA_HOME", xdg)

	got, err := defaultLogDir()
	if err != nil {
		t.Fatalf("defaultLogDir: %v", err)
	}
	want := filepath.Join(xdg, "arksync", "sync-log")
	if got != want {
		t.Errorf("defaultLogDir = %q, want %q", got, want)
	}
}

func TestDefaultLogDir_PropagatesDataDirError(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HOME", "")
	if _, err := defaultLogDir(); err == nil {
		t.Fatal("defaultLogDir: expected an error, got nil")
	}
}
