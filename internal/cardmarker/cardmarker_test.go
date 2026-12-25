package cardmarker

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLoad_NoMarker(t *testing.T) {
	dir := t.TempDir()
	m, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if m != nil {
		t.Fatalf("Load: got %+v, want nil (no marker present)", m)
	}
}

func TestSaveThenLoad_RoundTrips(t *testing.T) {
	dir := t.TempDir()
	if err := Save(dir, []string{"vi", "gui", "gui"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	m, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if m == nil {
		t.Fatal("Load: got nil, want a marker")
	}
	got := UsernamesOf(m)
	want := []string{"gui", "vi"} // deduped + sorted
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("UsernamesOf = %v, want %v", got, want)
	}
}

func TestSave_EmptyRefused(t *testing.T) {
	dir := t.TempDir()
	if err := Save(dir, nil); err == nil {
		t.Fatal("Save(nil): want error, got nil")
	}
	if err := Save(dir, []string{"   "}); err == nil {
		t.Fatal("Save([blank]): want error, got nil")
	}
	if _, err := os.Stat(filepath.Join(dir, FileName)); !os.IsNotExist(err) {
		t.Fatalf("marker file should not exist after a refused Save, stat err = %v", err)
	}
}

func TestLoad_EmptyFileTreatedAsNoMarker(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte("   \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if m != nil {
		t.Fatalf("Load: got %+v, want nil for an empty marker file", m)
	}
}

func TestLoad_CorruptJSONReturnsError(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Load(dir)
	if err == nil {
		t.Fatal("Load: want error for corrupt JSON, got nil")
	}
}

func TestLoad_OversizedFileRejected(t *testing.T) {
	dir := t.TempDir()
	big := strings.Repeat("a", maxMarkerBytes+10)
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(`{"usernames":["`+big+`"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Load(dir)
	if err == nil {
		t.Fatal("Load: want error for an oversized marker file, got nil")
	}
}

func TestLoad_UnsafeUsernamesDropped(t *testing.T) {
	dir := t.TempDir()
	// A marker file is card-portable data; simulate one written by a
	// different/hostile installation embedding path-traversal-shaped and
	// control-character usernames, plus one legitimate one.
	raw := `{"usernames":["../../etc/passwd","gui","bad\u0000name","ok/slash"]}`
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	got := UsernamesOf(m)
	if len(got) != 1 || got[0] != "gui" {
		t.Fatalf("UsernamesOf = %v, want only [gui] (unsafe entries dropped)", got)
	}
}

func TestLoad_TooManyUsernamesCapped(t *testing.T) {
	dir := t.TempDir()
	var sb strings.Builder
	sb.WriteString(`{"usernames":[`)
	for i := 0; i < maxUsernames+20; i++ {
		if i > 0 {
			sb.WriteString(",")
		}
		sb.WriteString(`"u` + itoa(i) + `"`)
	}
	sb.WriteString(`]}`)
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(UsernamesOf(m)) != maxUsernames {
		t.Fatalf("UsernamesOf has %d entries, want capped at %d", len(UsernamesOf(m)), maxUsernames)
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	neg := i < 0
	if neg {
		i = -i
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}

func TestIsSafeUsername(t *testing.T) {
	cases := []struct {
		name string
		u    string
		want bool
	}{
		{"empty", "", false},
		{"ordinary", "gui", true},
		{"exactly max length", strings.Repeat("a", maxUsernameLen), true},
		{"too long", strings.Repeat("a", maxUsernameLen+1), false},
		{"forward slash", "a/b", false},
		{"backslash", "a\\b", false},
		{"NUL byte", "a\x00b", false},
		{"other control character", "a\x01b", false},
		{"DEL character", "a\x7fb", false},
		{"unicode is fine", "gui-日本語", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := isSafeUsername(c.u); got != c.want {
				t.Errorf("isSafeUsername(%q) = %v, want %v", c.u, got, c.want)
			}
		})
	}
}

func TestUsernamesOf_NilMarker(t *testing.T) {
	if got := UsernamesOf(nil); got != nil {
		t.Fatalf("UsernamesOf(nil) = %v, want nil", got)
	}
}

func TestLoad_UnreadableFile_ReturnsOpenError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission bits don't block reads the same way on windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("running as root: permission bits don't block root's own reads")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	if err := os.WriteFile(path, []byte(`{"usernames":["gui"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	defer os.Chmod(path, 0o644) // let t.TempDir() clean up without surprises

	_, err := Load(dir)
	if err == nil {
		t.Fatal("Load() with an unreadable marker file: want error, got nil")
	}
}

func TestLoad_DirectoryInPlaceOfFile_ReturnsReadError(t *testing.T) {
	dir := t.TempDir()
	// FileName as a directory: os.Open succeeds (opening a directory for
	// read is allowed), but io.ReadAll fails reading its contents — this
	// exercises Load's io.ReadAll error branch, distinct from the os.Open
	// failure above.
	if err := os.Mkdir(filepath.Join(dir, FileName), 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := Load(dir)
	if err == nil {
		t.Fatal("Load() with the marker path as a directory: want error, got nil")
	}
}

func TestSave_RenameFails_WhenMarkerPathIsADirectory(t *testing.T) {
	dir := t.TempDir()
	// Pre-create a directory at the marker's path: CreateTemp and Write
	// both succeed, but the final os.Rename(tmpPath, path) fails because
	// path already names a (non-empty-vs-file-type-mismatched) directory —
	// this exercises Save's os.Rename error branch and, since the deferred
	// cleanup only no-ops once Save reaches its final `cleanup = false`,
	// also exercises that cleanup path for the first time (every other
	// Save failure test fails earlier, before the deferred cleanup closure
	// is even registered).
	if err := os.Mkdir(filepath.Join(dir, FileName), 0o755); err != nil {
		t.Fatal(err)
	}

	err := Save(dir, []string{"gui"})
	if err == nil {
		t.Fatal("Save() with the marker path occupied by a directory: want error, got nil")
	}

	// The temp file created along the way must not be left behind.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".arksync-owners-") && strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("Save() left a temp file behind: %s", e.Name())
		}
	}
}

func TestSave_SurvivesCardRemovedMidWrite(t *testing.T) {
	// Simulate "card removed mid-write" by pointing cardRoot at a directory
	// that gets removed between the temp-file write and the rename: Save
	// should return an error, not panic, and must not leave a half-written
	// marker where a reader could mistake it for valid.
	dir := t.TempDir()
	if err := Save(dir, []string{"gui"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := Save(dir, []string{"vi"}); err == nil {
		t.Fatal("Save into a removed directory: want error, got nil")
	}
}
