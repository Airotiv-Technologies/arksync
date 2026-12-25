package main

import "testing"

func TestShouldUseTUI(t *testing.T) {
	cases := []struct {
		name string
		in   tuiRouteInput
		want bool
	}{
		{
			name: "activates on a real terminal with a subcommand",
			in:   tuiRouteInput{args: []string{"sync"}, stdinIsTTY: true, stdoutIsTTY: true},
			want: true,
		},
		{
			name: "activates for a bare invocation on a real terminal",
			in:   tuiRouteInput{args: nil, stdinIsTTY: true, stdoutIsTTY: true},
			want: true,
		},
		{
			name: "stays off when stdin is not a terminal",
			in:   tuiRouteInput{args: []string{"sync"}, stdinIsTTY: false, stdoutIsTTY: true},
			want: false,
		},
		{
			name: "stays off when stdout is not a terminal",
			in:   tuiRouteInput{args: []string{"sync"}, stdinIsTTY: true, stdoutIsTTY: false},
			want: false,
		},
		{
			name: "stays off when --json is passed",
			in:   tuiRouteInput{args: []string{"sync", "--json"}, stdinIsTTY: true, stdoutIsTTY: true},
			want: false,
		},
		{
			name: "stays off when -json (single dash) is passed",
			in:   tuiRouteInput{args: []string{"sync", "-json"}, stdinIsTTY: true, stdoutIsTTY: true},
			want: false,
		},
		{
			name: "stays off when --json=true is passed",
			in:   tuiRouteInput{args: []string{"sync", "--json=true"}, stdinIsTTY: true, stdoutIsTTY: true},
			want: false,
		},
		{
			name: "stays off when --no-tui is passed",
			in:   tuiRouteInput{args: []string{"sync", "--no-tui"}, stdinIsTTY: true, stdoutIsTTY: true},
			want: false,
		},
		{
			name: "stays off when ARKSYNC_NO_TUI env is set",
			in:   tuiRouteInput{args: []string{"sync"}, stdinIsTTY: true, stdoutIsTTY: true, noTUIEnv: "1"},
			want: false,
		},
		{
			name: "stays off for the gui subcommand, even on a real terminal",
			in:   tuiRouteInput{args: []string{"gui"}, stdinIsTTY: true, stdoutIsTTY: true},
			want: false,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := shouldUseTUI(c.in); got != c.want {
				t.Errorf("shouldUseTUI(%+v) = %v, want %v", c.in, got, c.want)
			}
		})
	}
}

func TestStripNoTUIFlag(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want []string
	}{
		{name: "no flag present", args: []string{"sync", "--dry-run"}, want: []string{"sync", "--dry-run"}},
		{name: "double-dash form removed", args: []string{"sync", "--no-tui", "--dry-run"}, want: []string{"sync", "--dry-run"}},
		{name: "single-dash form removed", args: []string{"sync", "-no-tui"}, want: []string{"sync"}},
		{name: "nil args", args: nil, want: nil},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := stripNoTUIFlag(c.args)
			if len(got) != len(c.want) {
				t.Fatalf("stripNoTUIFlag(%v) = %v, want %v", c.args, got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Fatalf("stripNoTUIFlag(%v) = %v, want %v", c.args, got, c.want)
				}
			}
		})
	}
}
