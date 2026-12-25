package mapping

import "testing"

func TestSanitizeUsernameForFilename(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"plain", "gui", "gui"},
		{"slash stripped", "a/b", "ab"},
		{"backslash stripped", `a\b`, "ab"},
		{"nul stripped", "a\x00b", "ab"},
		{"control chars stripped", "a\nb\tc", "abc"},
		{"dots trimmed", "..", "user"},
		{"leading/trailing dots trimmed", ".gui.", "gui"},
		{"empty becomes placeholder", "", "user"},
		{"whitespace only becomes placeholder", "   ", "user"},
		{"long username capped", stringsRepeat("a", 100), stringsRepeat("a", maxUsernameSuffixLen)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := SanitizeUsernameForFilename(c.input)
			if got != c.want {
				t.Errorf("SanitizeUsernameForFilename(%q) = %q, want %q", c.input, got, c.want)
			}
		})
	}
}

func TestRenamedROMFileName(t *testing.T) {
	cases := []struct {
		name     string
		original string
		username string
		want     string
	}{
		{"simple zip", "Pokemon FireRed.zip", "gui", "Pokemon FireRed_gui.zip"},
		{"no extension", "gamefile", "vi", "gamefile_vi"},
		{"path-traversal username neutralized", "Chrono Trigger.sfc", "../../etc", "Chrono Trigger_etc.sfc"},
		{"multiple dots keeps last extension", "archive.tar.gz", "gui", "archive.tar_gui.gz"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := RenamedROMFileName(c.original, c.username)
			if got != c.want {
				t.Errorf("RenamedROMFileName(%q, %q) = %q, want %q", c.original, c.username, got, c.want)
			}
			if containsPathSeparator(got) {
				t.Errorf("RenamedROMFileName(%q, %q) = %q contains a path separator", c.original, c.username, got)
			}
		})
	}
}

func containsPathSeparator(s string) bool {
	for _, r := range s {
		if r == '/' || r == '\\' {
			return true
		}
	}
	return false
}

func stringsRepeat(s string, n int) string {
	out := make([]byte, 0, len(s)*n)
	for i := 0; i < n; i++ {
		out = append(out, s...)
	}
	return string(out)
}
