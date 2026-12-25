package main

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// fakeLookPath builds an exec.LookPath-shaped function that only "finds"
// the given names, each resolving to "/usr/bin/<name>" — so tests control
// exactly which terminal emulators are "installed" without touching the
// real $PATH.
func fakeLookPath(installed ...string) func(string) (string, error) {
	set := map[string]bool{}
	for _, name := range installed {
		set[name] = true
	}
	return func(name string) (string, error) {
		if set[name] {
			return "/usr/bin/" + name, nil
		}
		return "", errors.New("executable file not found in $PATH")
	}
}

func TestFindTerminal_PrefersTERMINALEnvWhenRunnable(t *testing.T) {
	lookPath := fakeLookPath("alacritty", "xterm")
	binary, argsFor, err := findTerminal(lookPath, "alacritty")
	if err != nil {
		t.Fatalf("findTerminal error = %v", err)
	}
	if binary != "/usr/bin/alacritty" {
		t.Errorf("binary = %q, want /usr/bin/alacritty", binary)
	}
	if got := argsFor([]string{"arksync", "sync"}); !equalStrings(got, []string{"-e", "arksync", "sync"}) {
		t.Errorf("args = %v, want [-e arksync sync]", got)
	}
}

func TestFindTerminal_TERMINALEnvNotRunnable_FallsBackToList(t *testing.T) {
	lookPath := fakeLookPath("kitty")
	binary, argsFor, err := findTerminal(lookPath, "not-installed-terminal")
	if err != nil {
		t.Fatalf("findTerminal error = %v", err)
	}
	if binary != "/usr/bin/kitty" {
		t.Errorf("binary = %q, want /usr/bin/kitty", binary)
	}
	if got := argsFor([]string{"arksync"}); !equalStrings(got, []string{"arksync"}) {
		t.Errorf("args = %v, want command passed straight through for kitty", got)
	}
}

func TestFindTerminal_TERMINALEnvUnknownButRunnable_PassesThrough(t *testing.T) {
	lookPath := fakeLookPath("my-custom-term")
	binary, argsFor, err := findTerminal(lookPath, "my-custom-term")
	if err != nil {
		t.Fatalf("findTerminal error = %v", err)
	}
	if binary != "/usr/bin/my-custom-term" {
		t.Errorf("binary = %q, want /usr/bin/my-custom-term", binary)
	}
	if got := argsFor([]string{"arksync"}); !equalStrings(got, []string{"arksync"}) {
		t.Errorf("args = %v, want the command passed straight through", got)
	}
}

func TestFindTerminal_NoEnvVar_PicksFirstInstalledFromList(t *testing.T) {
	lookPath := fakeLookPath("xterm", "gnome-terminal")
	binary, argsFor, err := findTerminal(lookPath, "")
	if err != nil {
		t.Fatalf("findTerminal error = %v", err)
	}
	if binary != "/usr/bin/gnome-terminal" {
		t.Errorf("binary = %q, want gnome-terminal (earlier in preference order than xterm)", binary)
	}
	if got := argsFor([]string{"arksync", "sync"}); !equalStrings(got, []string{"--", "arksync", "sync"}) {
		t.Errorf("args = %v, want [-- arksync sync]", got)
	}
}

// TestFindTerminal_Wezterm_UsesStartDoubleDash covers wezterm's own argsFor
// closure ("start --"), the one terminalLaunchers entry no other test here
// exercises the body of.
func TestFindTerminal_Wezterm_UsesStartDoubleDash(t *testing.T) {
	lookPath := fakeLookPath("wezterm")
	binary, argsFor, err := findTerminal(lookPath, "")
	if err != nil {
		t.Fatalf("findTerminal error = %v", err)
	}
	if binary != "/usr/bin/wezterm" {
		t.Errorf("binary = %q, want /usr/bin/wezterm", binary)
	}
	if got := argsFor([]string{"arksync", "sync"}); !equalStrings(got, []string{"start", "--", "arksync", "sync"}) {
		t.Errorf("args = %v, want [start -- arksync sync]", got)
	}
}

// TestFindTerminal_XfceTerminal_UsesWithXFlag covers withXFlag (xfce4-
// terminal and terminator both use it, via terminalLaunchers), which no
// other findTerminal test exercises (they only cover kitty/alacritty/
// gnome-terminal/a custom passthrough binary).
func TestFindTerminal_XfceTerminal_UsesWithXFlag(t *testing.T) {
	lookPath := fakeLookPath("xfce4-terminal")
	binary, argsFor, err := findTerminal(lookPath, "")
	if err != nil {
		t.Fatalf("findTerminal error = %v", err)
	}
	if binary != "/usr/bin/xfce4-terminal" {
		t.Errorf("binary = %q, want /usr/bin/xfce4-terminal", binary)
	}
	if got := argsFor([]string{"arksync", "sync"}); !equalStrings(got, []string{"-x", "arksync", "sync"}) {
		t.Errorf("args = %v, want [-x arksync sync]", got)
	}
}

func TestFindTerminal_NoneInstalled_ReturnsClearError(t *testing.T) {
	lookPath := fakeLookPath()
	_, _, err := findTerminal(lookPath, "")
	if err == nil {
		t.Fatal("expected an error when no terminal emulator is found")
	}
	if !strings.Contains(err.Error(), "$TERMINAL") {
		t.Errorf("error = %q, want it to mention $TERMINAL as a way to fix this", err.Error())
	}
}

// TestRunTUIInTerminal_LaunchesRealProcess exercises runTUIInTerminal end to
// end — the one honestly testable thing about it, since neither
// os.Executable nor exec.Command are injected here the way findTerminal's
// own lookPath is (see findTerminal's own tests for full coverage of the
// terminal-selection logic itself). $TERMINAL is pointed at the real `true`
// coreutil (present on any Unix test runner): findTerminal resolves it via
// the real exec.LookPath, takes the "$TERMINAL set to something not in the
// table above" passThrough branch (since "true" isn't one of
// terminalLaunchers' own names), and `true` itself exits 0 immediately —
// so this never opens an actual terminal window or GUI.
func TestRunTUIInTerminal_LaunchesRealProcess(t *testing.T) {
	truePath, err := exec.LookPath("true")
	if err != nil {
		t.Skip("no `true` coreutil on $PATH; can't exercise runTUIInTerminal safely")
	}
	t.Setenv("TERMINAL", truePath)

	if err := runTUIInTerminal("/mnt/easyroms", []string{"-s"}); err != nil {
		t.Fatalf("runTUIInTerminal: %v", err)
	}
}

// Deliberately NOT tested: runTUIInTerminal's "no terminal emulator found"
// branch. Forcing it would require $TERMINAL to resolve to nothing AND
// none of terminalLaunchers' own names (kitty, foot, alacritty, wezterm,
// gnome-terminal, konsole, xfce4-terminal, terminator, xterm) to be
// installed on whatever machine runs this suite — unlike the "true"
// coreutil case above, that fallback path can't be steered deterministically
// without a lookPath seam (findTerminal has one; runTUIInTerminal calls it
// with the real exec.LookPath, not injected). An earlier version of this
// test tried to force the failure by pointing $TERMINAL at a bogus name,
// but on any machine where one of those terminals actually happens to be
// installed (the common case for a real dev workstation), findTerminal's
// own documented fallback-to-the-list behavior still finds and resolves a
// real one — which means runTUIInTerminal truly launches it (a real GUI
// window popping up on someone's desktop), not a no-op. That's a genuine,
// unacceptable side effect for a test, so this branch is left uncovered
// rather than risking it.
