package mapping

import "testing"

func TestMatchKeyFromFilename(t *testing.T) {
	cases := []struct {
		name     string
		wantKey  string
		wantHash string
	}{
		{"Advanced Military Commander.4b5bca8b510508a7121e2a96b45ee4ac.sav", "Advanced Military Commander", "4b5bca8b510508a7121e2a96b45ee4ac"},
		{"Super Mario World.srm", "Super Mario World", ""},
		{"Pokemon - Gold Version.rtc", "Pokemon - Gold Version", ""},
		{"mslug.nv", "mslug", ""},
		{"Zelda - A Link to the Past.4B5BCA8B510508A7121E2A96B45EE4AC.sav", "Zelda - A Link to the Past", "4b5bca8b510508a7121e2a96b45ee4ac"}, // uppercase hash
		{"Game.With.Dots.In.Name.srm", "Game.With.Dots.In.Name", ""},                                                                          // dots that aren't a hash segment must survive
		{"short.sav", "short", ""},
	}
	for _, c := range cases {
		key, hash := MatchKeyFromFilename(c.name)
		if key != c.wantKey {
			t.Errorf("MatchKeyFromFilename(%q) key = %q, want %q", c.name, key, c.wantKey)
		}
		if hash != c.wantHash {
			t.Errorf("MatchKeyFromFilename(%q) hash = %q, want %q", c.name, hash, c.wantHash)
		}
	}
}

func TestMatchKeyFromFilename_NotFooledByAlmostHash(t *testing.T) {
	// 31 hex chars (one short) must NOT be treated as a hash segment.
	key, hash := MatchKeyFromFilename("Game.4b5bca8b510508a7121e2a96b45ee4a.sav")
	if hash != "" {
		t.Errorf("expected no hash match for a 31-char segment, got %q", hash)
	}
	if key != "Game.4b5bca8b510508a7121e2a96b45ee4a" {
		t.Errorf("unexpected key: %q", key)
	}
}

func TestIsSaveStateFile(t *testing.T) {
	stateFiles := []string{"Game.state", "Game.state.auto", "Game.state1", "Game.state23"}
	for _, f := range stateFiles {
		if !isSaveStateFile(f) {
			t.Errorf("isSaveStateFile(%q) = false, want true", f)
		}
	}
	notStateFiles := []string{"Game.srm", "Game.sav", "Game.statement", "Game.nv"}
	for _, f := range notStateFiles {
		if isSaveStateFile(f) {
			t.Errorf("isSaveStateFile(%q) = true, want false", f)
		}
	}
}
