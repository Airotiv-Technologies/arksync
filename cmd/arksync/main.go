// Command arksync is the CLI frontend (LIN01) over arksync's shared
// sync engine (internal/syncengine) and conflict-resolution flow
// (internal/conflict). It is built for scripting/automation first: every
// command has a documented exit code (see exitcode.go and
// docs-work/DOC-LIN01.md), and `sync` supports --json for machine-readable
// output. This is the surface a human runs from a terminal, and also the
// surface VIG01's auto-trigger watcher (`watch run`, see watch_cmd.go) calls
// unattended when the user picks "Sync now" with --on-insert=sync.
package main

import (
	"fmt"
	"io"
	"os"

	"arksync/cmd/arksync/gui"
	"arksync/cmd/arksync/tui"
	"arksync/internal/i18n"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, os.Stdin))
}

// run dispatches to the right subcommand and returns the process exit code.
// Factored out from main so command routing is unit-testable without
// calling os.Exit (which would kill the test binary).
func run(args []string, stdout, stderr io.Writer, stdin io.Reader) int {
	// INT02.4: resolve the UI language once, up front, before anything else
	// reads it (tui.Run's own command dispatch included) — "--lang"/"-lang"
	// isn't owned by any one subcommand's flag.FlagSet (same reasoning as
	// "--no-tui"), so it's extracted here regardless of which path (TUI or
	// classic dispatch) this invocation ends up taking. --json/exit codes
	// never consult i18n (see internal/i18n's package doc), so this has no
	// effect on either.
	langValue, args := extractLangFlag(args)
	resolveLang(langValue, stderr)

	if shouldUseTUI(tuiRouteInput{
		args:        args,
		stdinIsTTY:  stdinIsTerminal(),
		stdoutIsTTY: stdoutIsTerminal(),
		noTUIEnv:    os.Getenv("ARKSYNC_NO_TUI"),
	}) {
		if err := tui.Run(args, version, DetectCard); err != nil {
			fmt.Fprintf(stderr, i18n.T().MsgTUIErrorFmt+"\n", err)
			return ExitGeneralError
		}
		return ExitSuccess
	}

	args = stripNoTUIFlag(args)
	if len(args) == 0 {
		printUsage(stderr)
		return ExitGeneralError
	}

	cmd, rest := args[0], args[1:]
	switch cmd {
	case "sync":
		return cmdSync(rest, stdout, stderr, stdin, stdinIsTerminal)
	case "config":
		return cmdConfig(rest, stdout, stderr, stdin)
	case "devices":
		return cmdDevices(rest, stdout, stderr)
	case "watch":
		return cmdWatch(rest, stdout, stderr)
	case "version":
		return cmdVersion(rest, stdout, stderr)
	case "gui":
		if err := gui.Run(version, DetectCard, false); err != nil {
			fmt.Fprintf(stderr, i18n.T().MsgGUIErrorFmt+"\n", err)
			return ExitGeneralError
		}
		return ExitSuccess
	case "help", "-h", "--help":
		printUsage(stdout)
		return ExitSuccess
	default:
		fmt.Fprintf(stderr, i18n.T().MsgUnknownCommandFmt+"\n", cmd)
		printUsage(stderr)
		return ExitGeneralError
	}
}

// printUsage's own text is split between literal command/flag syntax (never
// translated, same as any other flag name) and surrounding descriptive
// prose (from the active i18n catalog) — "Usage:" itself stays a fixed
// literal across every locale, since TestRun_NonInteractiveParity_
// UnaffectedByTUIRouting (main_test.go) and TestRun_Help both check for it
// regardless of which language happens to be active.
func printUsage(w io.Writer) {
	t := i18n.T()
	fmt.Fprintf(w, "%s\n\n", t.AppTagline)
	fmt.Fprint(w, `Usage:
  arksync [--lang LANG] <command> [flags]
  arksync sync [-g [TYPE...]] [-s [TYPE...]] [--all [romm|ark]] [--card PATH] [--dry-run] [--on-conflict=ask|keep-local|keep-remote|skip] [--json] [--config PATH] [--device-name NAME] [--account USERNAME]
`)
	fmt.Fprintf(w, "      %s\n", t.UsageGDescFmt)
	fmt.Fprint(w, `      --all restricts games sync to one direction: romm = downloads only, ark = uploads only
  arksync config show [--config PATH] [--json]
  arksync config init --url URL [--token TOKEN] [--pinned-cert-path PATH] [--pinned-cert-sha256 HEX] [--config PATH]
  arksync config set-token [--token TOKEN] [--config PATH]
  arksync config users [--config PATH] [--json]
  arksync config users refresh [--token TOKEN] [--config PATH]
  arksync config users set-token USERNAME [--token TOKEN] [--config PATH]
  arksync config users default USERNAME [--config PATH]
  arksync devices [--config PATH] [--json]
  arksync watch install [--on-insert=gui|tui|sync] [-g [TYPE...]] [-s [TYPE...]] [--all [romm|ark]]
      -g/-s/--all restrict the sync the same way they restrict "sync" itself
      (e.g. --on-insert=sync -s syncs only saves on card insertion;
      --on-insert=tui -s opens the TUI already scoped to saves only).
      Accepted with --on-insert=gui too, but have no effect yet (the GUI
      doesn't support a scoped sync).
  arksync watch uninstall
  arksync watch run [--on-insert=gui|tui|sync] [-g [TYPE...]] [-s [TYPE...]] [--all [romm|ark]]
`)
	fmt.Fprintf(w, "      %s\n", t.WatchRunNote)
	fmt.Fprint(w, `  arksync version [--json]
  arksync gui

`)
	fmt.Fprintf(w, "%s\n\n", t.UsageLangLine)
	fmt.Fprintf(w, "%s\n", t.UsageSeeDocsFmt)
}
