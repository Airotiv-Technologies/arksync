package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"arksync/cmd/arksync/gui"
	"arksync/internal/i18n"
	"arksync/internal/watcher"
)

// cmdWatch dispatches `watch`'s subcommands (VIG01, building on LIN01.1's
// command structure): `install`/`uninstall` manage the systemd --user
// service, `run` is what that service actually executes (also runnable in
// the foreground directly, e.g. for manual testing).
func cmdWatch(args []string, stdout, stderr io.Writer) int {
	t := i18n.T()
	if len(args) == 0 {
		fmt.Fprintln(stderr, t.UsageWatch)
		return ExitGeneralError
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "install":
		return cmdWatchInstall(rest, stdout, stderr)
	case "uninstall":
		return cmdWatchUninstall(rest, stdout, stderr)
	case "run":
		return cmdWatchRun(rest, stdout, stderr)
	default:
		fmt.Fprintf(stderr, t.MsgUnknownSubcommandFmt+"\n", "watch", sub, "install, uninstall, run")
		return ExitGeneralError
	}
}

// parseOnInsert parses the flags shared by `watch install` and `watch run`
// — must agree exactly, since install bakes them into the unit file's
// ExecStart and run is what interprets them later: --on-insert, plus the
// same -g/-s/--all flags `sync` itself takes, pre-extracted the same way
// parseSyncFlags does before the rest reaches a flag.FlagSet.
//
// handled reports whether the caller should return immediately with code
// (either -h/--help was given, or parsing/validation failed); when handled
// is false, onInsert is a valid, exact "gui", "tui", or "sync", and syncArgs
// is the exact argv (e.g. []string{"-s"}) built from -g/-s/--all, for the
// caller to use as it sees fit: --on-insert=sync forwards it straight to the
// automatic sync, --on-insert=tui bakes it into the pre-run sync command the
// TUI opens with (see runTUIInTerminal), and --on-insert=gui currently has
// no use for it (the GUI doesn't support a scoped sync yet) but accepts and
// stores it anyway, so installing --on-insert=gui -s today doesn't have to
// be redone once the GUI catches up.
func parseOnInsert(fs *flag.FlagSet, args []string, stderr io.Writer, cmdName string) (onInsert string, syncArgs []string, code int, handled bool) {
	gamesTypes, gamesPresent, args := extractOptionalMultiValueFlag(args, "g")
	savesTypes, savesPresent, args := extractOptionalMultiValueFlag(args, "s")
	allTypes, allPresent, args := extractOptionalMultiValueFlag(args, "all")

	fs.SetOutput(stderr)
	fs.StringVar(&onInsert, "on-insert", "gui", i18n.T().FlagOnInsertUsage)
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage of %s:\n", cmdName)
		fs.PrintDefaults()
		fmt.Fprintln(stderr, "  -g [type...]")
		fmt.Fprintln(stderr, "    \trestrict to games, the same as sync's own -g (e.g. -g gba, -g gba gbc, or -g gba,gbc); with --on-insert=sync restricts the automatic sync, with --on-insert=tui restricts the sync the TUI opens with (--on-insert=gui accepts this but doesn't use it yet)")
		fmt.Fprintln(stderr, "  -s [type...]")
		fmt.Fprintln(stderr, "    \trestrict to saves, the same as sync's own -s (e.g. -s snes, -s snes gba, or -s snes,gba); with --on-insert=sync restricts the automatic sync, with --on-insert=tui restricts the sync the TUI opens with (--on-insert=gui accepts this but doesn't use it yet)")
		fmt.Fprintln(stderr, "  --all [romm|ark]")
		fmt.Fprintln(stderr, "    \trestrict the games phase to one direction, the same as sync's own --all; with --on-insert=sync restricts the automatic sync, with --on-insert=tui restricts the sync the TUI opens with (--on-insert=gui accepts this but doesn't use it yet)")
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return "", nil, ExitSuccess, true
		}
		return "", nil, ExitGeneralError, true
	}
	if onInsert != "gui" && onInsert != "tui" && onInsert != "sync" {
		fmt.Fprintf(stderr, i18n.T().MsgOnInsertInvalidFmt+"\n", cmdName, onInsert)
		return "", nil, ExitGeneralError, true
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "%s: unexpected argument(s): %v\n", cmdName, fs.Args())
		return "", nil, ExitGeneralError, true
	}

	if !gamesPresent && !savesPresent && !allPresent {
		return onInsert, nil, ExitSuccess, false
	}
	if gamesPresent {
		norm, err := normalizeSyncPlatformTypes(gamesTypes)
		if err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", cmdName, err)
			return "", nil, ExitGeneralError, true
		}
		syncArgs = append(syncArgs, "-g")
		syncArgs = append(syncArgs, norm...)
	}
	if savesPresent {
		norm, err := normalizeSyncPlatformTypes(savesTypes)
		if err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", cmdName, err)
			return "", nil, ExitGeneralError, true
		}
		syncArgs = append(syncArgs, "-s")
		syncArgs = append(syncArgs, norm...)
	}
	if allPresent {
		syncArgs = append(syncArgs, "--all")
		switch len(allTypes) {
		case 0:
			// Bare --all: both directions, same as sync's own default.
		case 1:
			dir, err := normalizeSyncDirection(allTypes[0])
			if err != nil {
				fmt.Fprintf(stderr, "%s: %v\n", cmdName, err)
				return "", nil, ExitGeneralError, true
			}
			syncArgs = append(syncArgs, dir)
		default:
			fmt.Fprintf(stderr, "%s: --all takes at most one origin, got %v\n", cmdName, allTypes)
			return "", nil, ExitGeneralError, true
		}
	}
	return onInsert, syncArgs, ExitSuccess, false
}

func cmdWatchInstall(args []string, stdout, stderr io.Writer) int {
	return cmdWatchInstallWith(args, stdout, stderr, os.Executable, watcher.DefaultServiceDeps())
}

// cmdWatchInstallWith is cmdWatchInstall's testable core: executable and
// deps are injected (mirroring card.go's detectCard), so tests exercise the
// real flag-parsing/error-reporting logic without ever writing a unit file
// to this machine's real ~/.config/systemd/user or shelling out to a real
// systemctl.
func cmdWatchInstallWith(args []string, stdout, stderr io.Writer, executable func() (string, error), deps watcher.ServiceDeps) int {
	fs := flag.NewFlagSet("watch install", flag.ContinueOnError)
	onInsert, syncArgs, code, handled := parseOnInsert(fs, args, stderr, "watch install")
	if handled {
		return code
	}

	t := i18n.T()
	execPath, err := executable()
	if err != nil {
		fmt.Fprintf(stderr, t.MsgWatchInstallExecPathFailedFmt+"\n", err)
		return ExitGeneralError
	}

	log, err := watcher.Install(execPath, watcher.InstallOptions{OnInsert: onInsert, SyncArgs: syncArgs}, deps)
	fmt.Fprint(stdout, log)
	if err != nil {
		fmt.Fprintf(stderr, t.MsgCommandErrorFmt+"\n", "watch install", err)
		return ExitGeneralError
	}
	return ExitSuccess
}

func cmdWatchUninstall(args []string, stdout, stderr io.Writer) int {
	return cmdWatchUninstallWith(args, stdout, stderr, watcher.DefaultServiceDeps())
}

func cmdWatchUninstallWith(args []string, stdout, stderr io.Writer, deps watcher.ServiceDeps) int {
	fs := flag.NewFlagSet("watch uninstall", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitSuccess
		}
		return ExitGeneralError
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, i18n.T().MsgWatchExecArgFmt+"\n", fs.Arg(0))
		return ExitGeneralError
	}

	log, err := watcher.Uninstall(deps)
	fmt.Fprint(stdout, log)
	if err != nil {
		fmt.Fprintf(stderr, i18n.T().MsgCommandErrorFmt+"\n", "watch uninstall", err)
		return ExitGeneralError
	}
	return ExitSuccess
}

func cmdWatchRun(args []string, stdout, stderr io.Writer) int {
	return cmdWatchRunWith(args, stdout, stderr, os.Stdin, watcher.Run, DetectCard, gui.Run, runTUIInTerminal, cmdSync)
}

// watchRunNeverInteractive is always passed as the isTerminal seam to
// cmdSync from cmdWatchRunWith: VIG01's watcher triggers "sync" unattended,
// on card insertion, with nobody watching a terminal to answer a MAR01.3
// prompt — a card with no owner marker yet and 2+ ambiguous RomM accounts
// must fail fast with an actionable error (per cardmarker.ResolveCardOwners'
// NeedsPrompt branch) rather than hang, the same rule
// --on-conflict=ask+non-terminal-stdin already enforces elsewhere.
func watchRunNeverInteractive() bool { return false }

// cmdWatchRunWith is cmdWatchRun's testable core. Every external effect —
// the actual D-Bus watch loop, card detection, opening the GUI, running a
// sync — is injected, so tests can drive the "gui" vs "sync" branch of
// onSyncRequested deterministically (via a fake runWatcher that just calls
// its onSyncRequested argument once) without a real system/session bus, a
// real GUI window, or a real RomM server.
func cmdWatchRunWith(
	args []string,
	stdout, stderr io.Writer,
	stdin io.Reader,
	runWatcher func(ctx context.Context, detectCard func() (string, error), onSyncRequested func(mountPoint string)) error,
	detectCard func() (string, error),
	runGUI func(version string, detectCard func() (string, error), autoStart bool) error,
	runTUI func(mountPoint string, syncArgs []string) error,
	runSync func(args []string, stdout, stderr io.Writer, stdin io.Reader, isTerminal func() bool) int,
) int {
	fs := flag.NewFlagSet("watch run", flag.ContinueOnError)
	onInsert, syncArgs, code, handled := parseOnInsert(fs, args, stderr, "watch run")
	if handled {
		return code
	}

	t := i18n.T()
	onSyncRequested := func(mountPoint string) {
		switch onInsert {
		case "sync":
			fmt.Fprintf(stdout, t.MsgWatchDetectedSyncFmt+"\n", mountPoint)
			runSync(append([]string{"--card", mountPoint}, syncArgs...), stdout, stderr, stdin, watchRunNeverInteractive)
		case "tui":
			fmt.Fprintf(stdout, t.MsgWatchDetectedTUIFmt+"\n", mountPoint)
			if err := runTUI(mountPoint, syncArgs); err != nil {
				fmt.Fprintf(stderr, t.MsgWatchTUIErrorFmt+"\n", err)
			}
		default:
			fmt.Fprintf(stdout, t.MsgWatchDetectedGUIFmt+"\n", mountPoint)
			if err := runGUI(version, func() (string, error) { return mountPoint, nil }, true); err != nil {
				fmt.Fprintf(stderr, t.MsgWatchGUIErrorFmt+"\n", err)
			}
		}
	}

	fmt.Fprintln(stdout, t.MsgWatchWatching)

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	if err := runWatcher(ctx, detectCard, onSyncRequested); err != nil && ctx.Err() == nil {
		fmt.Fprintf(stderr, t.MsgCommandErrorFmt+"\n", "watch run", err)
		return ExitGeneralError
	}
	return ExitSuccess
}
