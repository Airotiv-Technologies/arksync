package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRun_NoArgs(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run(nil, &stdout, &stderr, strings.NewReader(""))
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
	if stderr.Len() == 0 {
		t.Fatal("expected usage text on stderr, got none")
	}
}

func TestRun_UnknownCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"frobnicate"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
	if !strings.Contains(stderr.String(), "frobnicate") {
		t.Fatalf("expected the unknown command name in stderr, got: %s", stderr.String())
	}
}

func TestRun_Help(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"help"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d", code, ExitSuccess)
	}
	if stdout.Len() == 0 {
		t.Fatal("expected usage text on stdout, got none")
	}
}

func TestRun_VersionRoutes(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"version"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d", code, ExitSuccess)
	}
	if !strings.Contains(stdout.String(), "arksync") {
		t.Fatalf("expected version output to mention arksync, got: %s", stdout.String())
	}
}

// TestRun_WatchRoutesAndStubsFail used to cover "watch install"/"watch
// uninstall" as deliberate stubs. Since VIG01 replaced those with the real
// systemd --user service management, that behavior is now covered by
// watch_cmd_test.go's cmdWatchInstallWith/cmdWatchUninstallWith tests
// instead — those inject a fake watcher.ServiceDeps so tests never touch
// this machine's real ~/.config/systemd/user or shell out to a real
// systemctl. run() itself is deliberately never exercised with "watch
// install"/"watch uninstall": doing so would call the real
// watcher.DefaultServiceDeps().

func TestRun_WatchRunRequiresNoBareInvocationSideEffects(t *testing.T) {
	// "watch" with no subcommand must fail fast, before ever reaching
	// install/uninstall/run's real dependencies.
	var stdout, stderr bytes.Buffer
	code := run([]string{"watch"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
	if !strings.Contains(stderr.String(), "usage: arksync watch") {
		t.Fatalf("stderr = %q, want a usage message", stderr.String())
	}
}

func TestRun_WatchUnknownSubcommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"watch", "frobnicate"}, &stdout, &stderr, strings.NewReader(""))
	if code == ExitSuccess {
		t.Fatal("expected a nonzero exit code for an unknown watch subcommand")
	}
}

func TestRun_ConfigRequiresSubcommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"config"}, &stdout, &stderr, strings.NewReader(""))
	if code == ExitSuccess {
		t.Fatal("expected a nonzero exit code when config is called with no subcommand")
	}
}

func TestRun_DevicesRoutesToConfigError_WhenConfigMissing(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"devices", "--config", "/nonexistent/path/config.local.json"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError)", code, ExitConfigError)
	}
}

// TestRun_NonInteractiveParity_UnaffectedByTUIRouting is SHE01.5's explicit
// regression test. SHE01 added shouldUseTUI (tui_route.go) in front of run's
// classic dispatch switch above, but that switch itself — cmdSync, cmdConfig,
// etc. — was deliberately left untouched: shouldUseTUI only ever hands off
// to tui.Run when it decides this invocation is an interactive human at a
// real terminal, and falls through to the exact same pre-TUI dispatch
// otherwise. This test doesn't re-verify shouldUseTUI's own truth table
// (tui_route_test.go already covers every flag/env/tty combination) or any
// one subcommand's own output (each has its own tests) — it exists purely so
// that a future change to tui_route.go's precedence, that lets some
// non-interactive case slip through and start routing to the TUI, fails
// here with a message pointing straight at this guarantee, rather than
// surfacing as a confusing, hard-to-place failure somewhere else (or, worse,
// a hung test binary from tui.Run trying to read a real terminal that isn't
// there).
func TestRun_NonInteractiveParity_UnaffectedByTUIRouting(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string // substring; empty means "don't care"
		wantStderr string // substring; empty means "don't care"
	}{
		{name: "no args", args: []string{}, wantCode: ExitGeneralError, wantStderr: "Usage:"},
		{
			name:       "sync --json with no config, fails fast and predictably",
			args:       []string{"sync", "--json", "--config", filepath.Join(t.TempDir(), "does-not-exist.json")},
			wantCode:   ExitConfigError,
			wantStderr: "config error:",
		},
		{name: "version", args: []string{"version"}, wantCode: ExitSuccess, wantStdout: "arksync"},
		{name: "help", args: []string{"help"}, wantCode: ExitSuccess, wantStdout: "Usage:"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Check the routing guarantee directly, before ever calling
			// run(): under go test's own non-terminal stdin/stdout (or this
			// case's explicit --json opt-out even if it somehow weren't),
			// shouldUseTUI must say no. Failing here, rather than letting
			// run() actually hand off to tui.Run, also avoids the test
			// binary blocking on a terminal program that isn't attached to
			// one.
			in := tuiRouteInput{
				args:        c.args,
				stdinIsTTY:  stdinIsTerminal(),
				stdoutIsTTY: stdoutIsTerminal(),
				noTUIEnv:    os.Getenv("ARKSYNC_NO_TUI"),
			}
			if shouldUseTUI(in) {
				t.Fatalf("SHE01.5 violated: shouldUseTUI(%+v) = true for a non-interactive invocation; "+
					"tui_route.go must never route a non-tty/--json run through the TUI", in)
			}

			var stdout, stderr bytes.Buffer
			code := run(c.args, &stdout, &stderr, strings.NewReader(""))

			if code != c.wantCode {
				t.Errorf("run(%v) exit code = %d, want %d (stdout=%q stderr=%q)", c.args, code, c.wantCode, stdout.String(), stderr.String())
			}
			if c.wantStdout != "" && !strings.Contains(stdout.String(), c.wantStdout) {
				t.Errorf("run(%v) stdout = %q, want it to contain %q", c.args, stdout.String(), c.wantStdout)
			}
			if c.wantStderr != "" && !strings.Contains(stderr.String(), c.wantStderr) {
				t.Errorf("run(%v) stderr = %q, want it to contain %q", c.args, stderr.String(), c.wantStderr)
			}
		})
	}
}
