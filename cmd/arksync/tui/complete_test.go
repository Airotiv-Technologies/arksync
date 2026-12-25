package tui

import (
	"reflect"
	"testing"
)

func TestMatchCommands(t *testing.T) {
	universe := []string{"sync", "config show", "config init", "config set-token", "devices", "version", "quit"}

	cases := []struct {
		name  string
		query string
		want  []string
	}{
		{
			name:  "empty query matches nothing",
			query: "",
			want:  nil,
		},
		{
			name:  "prefix match ranked before substring-only match",
			query: "s",
			want:  []string{"sync", "config show", "config set-token", "devices", "version"},
		},
		{
			name:  "substring not at start still matches",
			query: "oken",
			want:  []string{"config set-token"},
		},
		{
			name:  "case-insensitive",
			query: "SYNC",
			want:  []string{"sync"},
		},
		{
			name:  "no match returns nil",
			query: "zzz",
			want:  nil,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := matchCommands(c.query, universe)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("matchCommands(%q) = %v, want %v", c.query, got, c.want)
			}
		})
	}
}
