package gui

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// writeTestLog writes content to <dir>/<name>, failing the test on error.
func writeTestLog(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatalf("writing test log %s: %v", name, err)
	}
}

func TestReadSessionLogs_EmptyWhenDirMissing(t *testing.T) {
	got, err := readSessionLogs(filepath.Join(t.TempDir(), "does-not-exist"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected 0 entries, got %d", len(got))
	}
}

func TestReadSessionLogs_ParsesAndSortsNewestFirst(t *testing.T) {
	dir := t.TempDir()
	writeTestLog(t, dir, "20260101T000000.000000000Z.json", `{"kind":"executed","timestamp":"2026-01-01T00:00:00Z","summary":{"Succeeded":1,"Failed":0,"Skipped":0},"actions":[{"game":"Zelda","platform":"snes","status":"succeeded"}]}`)
	writeTestLog(t, dir, "20260102T000000.000000000Z.json", `{"kind":"executed","timestamp":"2026-01-02T00:00:00Z","summary":{"Succeeded":0,"Failed":1,"Skipped":0},"actions":[{"game":"Metroid","platform":"snes","status":"failed","error":"boom"}]}`)
	got, err := readSessionLogs(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(got))
	}
	if got[0].Actions[0].Game != "Metroid" {
		t.Fatalf("expected newest (2026-01-02) first, got %+v", got[0])
	}
}

func TestReadSessionLogs_SkipsUnparsableFileWithoutFailing(t *testing.T) {
	dir := t.TempDir()
	writeTestLog(t, dir, "broken.json", `not json`)
	writeTestLog(t, dir, "20260101T000000.000000000Z.json", `{"kind":"executed","timestamp":"2026-01-01T00:00:00Z","actions":[]}`)
	got, err := readSessionLogs(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected the 1 valid entry, got %d", len(got))
	}
}

// TestReadSessionLogs_SkipsSubdirectoriesAndNonJSONFiles covers the
// entry.IsDir() || !strings.HasSuffix(..., ".json") skip condition: a
// subdirectory and a non-.json file must both be ignored, while the one
// real session log is still read.
func TestReadSessionLogs_SkipsSubdirectoriesAndNonJSONFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "a-subdirectory.json"), 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	writeTestLog(t, dir, "notes.txt", "not a session log")
	writeTestLog(t, dir, "20260101T000000.000000000Z.json", `{"kind":"executed","timestamp":"2026-01-01T00:00:00Z","actions":[]}`)

	got, err := readSessionLogs(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected the 1 real session log, got %d: %+v", len(got), got)
	}
}

// TestReadSessionLogs_SkipsUnreadableFileWithoutFailing covers the
// os.ReadFile error branch: a file that exists in the directory listing but
// can't be read (permissions revoked after ReadDir, or — as modeled here —
// simply mode 0000) is skipped, same as an unparsable one, rather than
// failing the whole call.
func TestReadSessionLogs_SkipsUnreadableFileWithoutFailing(t *testing.T) {
	dir := t.TempDir()
	unreadable := filepath.Join(dir, "unreadable.json")
	writeTestLog(t, dir, "unreadable.json", `{"kind":"executed","timestamp":"2026-01-02T00:00:00Z","actions":[]}`)
	if err := os.Chmod(unreadable, 0o000); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	t.Cleanup(func() { os.Chmod(unreadable, 0o600) })
	writeTestLog(t, dir, "20260101T000000.000000000Z.json", `{"kind":"executed","timestamp":"2026-01-01T00:00:00Z","actions":[]}`)

	got, err := readSessionLogs(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected only the 1 readable session log, got %d: %+v", len(got), got)
	}
}

// TestReadSessionLogs_PropagatesNonNotExistReadDirError covers the "err !=
// nil but not os.IsNotExist" branch: passing a path that is a regular file
// (not a directory) makes os.ReadDir fail with an ENOTDIR-style error,
// which readSessionLogs must return as-is rather than swallowing it as "no
// sessions yet."
func TestReadSessionLogs_PropagatesNonNotExistReadDirError(t *testing.T) {
	dir := t.TempDir()
	notADir := filepath.Join(dir, "not-a-directory")
	if err := os.WriteFile(notADir, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	_, err := readSessionLogs(notADir)
	if err == nil {
		t.Fatal("expected a non-nil error when dir is actually a regular file")
	}
	if os.IsNotExist(err) {
		t.Fatalf("expected an error other than \"not exist\", got %v", err)
	}
}

// TestDefaultSessionLogDir_XDGDataHomeOverride covers the XDG_DATA_HOME-set
// branch (mirroring the CLI/TUI's own env-var-override config path
// functions): when set, it wins outright over $HOME.
func TestDefaultSessionLogDir_XDGDataHomeOverride(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("defaultSessionLogDir's XDG_DATA_HOME branch is Linux-specific")
	}
	xdg := t.TempDir()
	t.Setenv("XDG_DATA_HOME", xdg)

	got, err := defaultSessionLogDir()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := filepath.Join(xdg, "arksync", "sync-log")
	if got != want {
		t.Fatalf("defaultSessionLogDir() = %q, want %q", got, want)
	}
}

// TestDefaultSessionLogDir_FallsBackToHomeWhenXDGUnset covers the "no
// XDG_DATA_HOME" branch: $HOME/.local/share/arksync/sync-log.
func TestDefaultSessionLogDir_FallsBackToHomeWhenXDGUnset(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("defaultSessionLogDir's $HOME fallback branch is Linux-specific")
	}
	t.Setenv("XDG_DATA_HOME", "")
	home := t.TempDir()
	t.Setenv("HOME", home)

	got, err := defaultSessionLogDir()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := filepath.Join(home, ".local", "share", "arksync", "sync-log")
	if got != want {
		t.Fatalf("defaultSessionLogDir() = %q, want %q", got, want)
	}
}

// TestDefaultSessionLogDir_ErrorsWhenNeitherXDGNorHomeIsSet covers the
// os.UserHomeDir() error branch: with both XDG_DATA_HOME and HOME unset,
// os.UserHomeDir() itself fails ("$HOME is not defined" on Linux), and
// defaultSessionLogDir must propagate that error rather than panicking or
// returning a bogus path.
func TestDefaultSessionLogDir_ErrorsWhenNeitherXDGNorHomeIsSet(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("this exact error path depends on Linux's os.UserHomeDir() implementation")
	}
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HOME", "")

	_, err := defaultSessionLogDir()
	if err == nil {
		t.Fatal("expected an error when neither XDG_DATA_HOME nor HOME is set")
	}
}
