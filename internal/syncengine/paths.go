package syncengine

import (
	"os"
	"path/filepath"
	"runtime"
)

// defaultDataDir returns the base per-user data directory arksync uses for
// backups and session logs: $XDG_DATA_HOME or ~/.local/share on Linux (this
// project's primary target platform, per docs-work/DOC-SYN01.md section 4),
// falling back to os.UserConfigDir() on other OSes — not a fully
// XDG-faithful data directory there, but v1's primary target is Linux and a
// perfectly cross-platform data dir isn't worth extra platform-specific code
// yet (EMP01's problem if/when Windows/macOS packaging is pursued).
func defaultDataDir() (string, error) {
	if runtime.GOOS == "linux" {
		if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
			return filepath.Join(xdg, "arksync"), nil
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, ".local", "share", "arksync"), nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "arksync"), nil
}

// defaultBackupDir returns "<data dir>/backups" — see docs-work/DOC-MOT01.md
// "Backup scheme" for the full layout under this directory.
func defaultBackupDir() (string, error) {
	base, err := defaultDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "backups"), nil
}

// defaultLogDir returns "<data dir>/sync-log" — see docs-work/DOC-MOT01.md
// "Session log" for the file naming/format within this directory.
func defaultLogDir() (string, error) {
	base, err := defaultDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "sync-log"), nil
}
