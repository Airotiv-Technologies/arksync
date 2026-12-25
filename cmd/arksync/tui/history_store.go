package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// maxHistoryEntries caps what gets persisted, same spirit as the project's
// other "never trust an unbounded size" rules (SECURITY.md section 3): an
// unbounded history file would grow forever across a long-lived install.
const maxHistoryEntries = 500

// defaultHistoryPath is where the shell's command history lives across
// sessions. XDG_STATE_HOME is the correct base for this kind of
// non-essential-but-nice-to-keep runtime state, with the traditional
// ~/.local/state fallback when it's unset (most Linux systems today).
func defaultHistoryPath() (string, error) {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "arksync", "shell_history"), nil
}

// loadHistoryFile reads a newline-separated history file, oldest entry
// first. A missing file is not an error — it just means no history yet.
func loadHistoryFile(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	content := strings.TrimRight(string(data), "\n")
	if content == "" {
		return nil, nil
	}
	return strings.Split(content, "\n"), nil
}

// saveHistoryFile writes entries (oldest first), capped to the newest
// maxHistoryEntries, with permissions matching the project's existing
// local-config convention (SECURITY.md section 1: nothing readable by
// anyone but the owner) — this file is a plain list of commands someone
// ran, not a secret, but there's no reason to make it group/other-readable
// either.
func saveHistoryFile(path string, entries []string) error {
	if len(entries) > maxHistoryEntries {
		entries = entries[len(entries)-maxHistoryEntries:]
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	content := strings.Join(entries, "\n")
	if content != "" {
		content += "\n"
	}
	return os.WriteFile(path, []byte(content), 0o600)
}
