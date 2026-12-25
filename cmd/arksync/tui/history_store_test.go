package tui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestDefaultHistoryPath_UsesXDGStateHomeWhenSet(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "/custom/state")

	got, err := defaultHistoryPath()
	if err != nil {
		t.Fatalf("defaultHistoryPath: %v", err)
	}
	want := filepath.Join("/custom/state", "arksync", "shell_history")
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestDefaultHistoryPath_FallsBackToHomeDotLocalState(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "/home/someone")

	got, err := defaultHistoryPath()
	if err != nil {
		t.Fatalf("defaultHistoryPath: %v", err)
	}
	want := filepath.Join("/home/someone", ".local", "state", "arksync", "shell_history")
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestDefaultHistoryPath_NoHomeOrXDGState_ReturnsError(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "")

	if _, err := defaultHistoryPath(); err == nil {
		t.Fatal("expected an error when neither $XDG_STATE_HOME nor $HOME is set")
	}
}

// TestLoadHistoryFile_EmptyFile_ReturnsEmptyNoError covers the "file exists
// but contains only blank lines" branch, distinct from a missing file.
func TestLoadHistoryFile_EmptyFile_ReturnsEmptyNoError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shell_history")
	if err := os.WriteFile(path, []byte("\n\n"), 0o600); err != nil {
		t.Fatalf("setup: %v", err)
	}

	got, err := loadHistoryFile(path)
	if err != nil {
		t.Fatalf("loadHistoryFile: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("got %v, want empty", got)
	}
}

// TestLoadHistoryFile_UnreadableFile_ReturnsNonNotExistError covers
// loadHistoryFile's own non-ErrNotExist error branch — a directory can't be
// read as a file, but os.Stat/Open don't report that as ErrNotExist.
func TestLoadHistoryFile_UnreadableFile_ReturnsNonNotExistError(t *testing.T) {
	path := t.TempDir() // a directory, not a file

	if _, err := loadHistoryFile(path); err == nil {
		t.Fatal("expected an error reading a directory as a history file")
	}
}

// TestSaveHistoryFile_MkdirAllFails_ReturnsError covers saveHistoryFile's
// own MkdirAll error branch: the history file's parent directory can't be
// created because a plain file already occupies that path.
func TestSaveHistoryFile_MkdirAllFails_ReturnsError(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("setup: %v", err)
	}
	path := filepath.Join(blocker, "shell_history")

	err := saveHistoryFile(path, []string{"sync"})
	if err == nil {
		t.Fatal("expected an error when the parent directory can't be created")
	}
	if !strings.Contains(err.Error(), "blocker") {
		t.Fatalf("err = %v, want it to mention the blocking path", err)
	}
}

func TestLoadHistoryFile_MissingFile_ReturnsEmptyNoError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "does-not-exist")

	got, err := loadHistoryFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("got %v, want empty", got)
	}
}

func TestSaveThenLoadHistoryFile_RoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shell_history")
	want := []string{"sync", "config show", "devices"}

	if err := saveHistoryFile(path, want); err != nil {
		t.Fatalf("saveHistoryFile: %v", err)
	}

	got, err := loadHistoryFile(path)
	if err != nil {
		t.Fatalf("loadHistoryFile: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("entry %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestSaveHistoryFile_CapsAtMaxHistoryEntries_KeepingNewest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shell_history")

	var entries []string
	for i := 0; i < maxHistoryEntries+10; i++ {
		entries = append(entries, "cmd")
	}
	// make each entry unique so "keeping newest" is actually checkable
	for i := range entries {
		entries[i] = entries[i] + "-" + strconv.Itoa(i)
	}

	if err := saveHistoryFile(path, entries); err != nil {
		t.Fatalf("saveHistoryFile: %v", err)
	}

	got, err := loadHistoryFile(path)
	if err != nil {
		t.Fatalf("loadHistoryFile: %v", err)
	}
	if len(got) != maxHistoryEntries {
		t.Fatalf("got %d entries, want %d", len(got), maxHistoryEntries)
	}
	want := entries[len(entries)-maxHistoryEntries:]
	if got[0] != want[0] || got[len(got)-1] != want[len(want)-1] {
		t.Fatalf("got first/last %q/%q, want first/last %q/%q", got[0], got[len(got)-1], want[0], want[len(want)-1])
	}
}

func TestSaveHistoryFile_WritesWithPrivatePermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shell_history")

	if err := saveHistoryFile(path, []string{"sync"}); err != nil {
		t.Fatalf("saveHistoryFile: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		t.Fatalf("history file permissions = %o, want no access for group/other", perm)
	}
}
