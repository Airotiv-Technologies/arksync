package watcher

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// serviceUnitName is the systemd --user unit VIG01.4 installs/uninstalls.
const serviceUnitName = "arksync-watch.service"

// InstallOptions configures Install. OnInsert controls what the installed
// service does when the user picks "Sync now" on the insertion notification
// (VIG01.3): "gui" (the default — anything unrecognized is treated as "gui"
// too) opens the GUI with the card already selected, "tui" opens the TUI (in
// a new terminal window, since the service itself has none) with the same,
// "sync" runs a sync immediately with no UI.
//
// SyncArgs is baked into the unit file's ExecStart as extra argv tokens
// (e.g. []string{"-s"} or []string{"-g", "gba", "gbc"}), the same way
// they'd restrict a manual `arksync sync` call. What `watch run` does with
// them depends on OnInsert: with "sync" they're forwarded verbatim to the
// automatic sync; with "tui" they scope the sync the TUI pre-runs when it
// opens; with "gui" they're currently inert (the GUI doesn't support a
// scoped sync yet) but still stored, so installing them now doesn't need to
// be redone once the GUI catches up.
type InstallOptions struct {
	OnInsert string
	SyncArgs []string
}

// onInsertMode normalizes OnInsert to exactly "gui", "tui", or "sync" — the
// only three values `arksync watch run` understands — so an empty/
// unrecognized value never silently becomes something `watch run` would
// then reject.
func (o InstallOptions) onInsertMode() string {
	switch o.OnInsert {
	case "sync":
		return "sync"
	case "tui":
		return "tui"
	default:
		return "gui"
	}
}

// ServiceDeps bundles every OS interaction Install/Uninstall perform,
// exactly as cmd/arksync/card.go injects readlink/openProcMounts/statDir —
// so tests exercise the real unit-file-and-systemctl logic without touching
// this machine's actual ~/.config/systemd/user or its real systemd --user
// session.
type ServiceDeps struct {
	// UserConfigDir resolves the directory systemd --user unit files live
	// under (".../systemd/user" is appended by this package).
	UserConfigDir func() (string, error)
	MkdirAll      func(path string, perm os.FileMode) error
	WriteFile     func(path string, data []byte, perm os.FileMode) error
	Remove        func(path string) error

	// RunSystemctl runs `systemctl --user <args...>`, returning its
	// combined stdout+stderr so Install/Uninstall can fold it into the log
	// string they return. A non-nil error means the command failed (nonzero
	// exit or couldn't even start, e.g. systemctl isn't installed).
	RunSystemctl func(args ...string) (output string, err error)
}

// DefaultServiceDeps returns the real, OS-backed ServiceDeps — what
// production code (cmd/arksync's `watch install`/`watch uninstall` and the
// TUI shell's own "watch install"/"watch uninstall" commands) always uses.
func DefaultServiceDeps() ServiceDeps {
	return ServiceDeps{
		UserConfigDir: os.UserConfigDir,
		MkdirAll:      os.MkdirAll,
		WriteFile:     os.WriteFile,
		Remove:        os.Remove,
		RunSystemctl: func(args ...string) (string, error) {
			cmd := exec.Command("systemctl", append([]string{"--user"}, args...)...)
			out, err := cmd.CombinedOutput()
			return string(out), err
		},
	}
}

// unitFilePath resolves where the unit file lives under a given
// UserConfigDir, so Install and Uninstall always agree on the path.
func unitFilePath(deps ServiceDeps) (string, error) {
	configDir, err := deps.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolving the user config directory: %w", err)
	}
	return filepath.Join(configDir, "systemd", "user", serviceUnitName), nil
}

// systemdQuoteArg quotes a single ExecStart= argv token per systemd's own
// command-line grammar (systemd.service(5) "Command Lines"), which is
// neither a shell nor a no-op: systemd splits/unescapes ExecStart= itself
// (double quotes, backslash escapes) and then independently expands "%"
// specifiers (%h, %u, %n, ...) in each resulting word, specifier expansion
// happening regardless of quoting. Every token is wrapped in double quotes
// and has '\\', '"', and '%' escaped, so a value systemd didn't generate
// itself — concretely execPath, which comes from os.Executable() and could
// contain a space or a literal '%' depending on where arksync is installed
// — can never break word-splitting or be misread as a specifier (see
// docs-work/SEC02-REPORT.md finding #3). SyncArgs tokens are also quoted
// this way for defense-in-depth even though the caller already restricts
// them to a fixed whitelist before Install is reached.
func systemdQuoteArg(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '%':
			b.WriteString("%%")
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// unitFileContents builds the systemd --user unit that runs `<execPath>
// watch run --on-insert=<mode> [SyncArgs...]` for as long as the user's
// graphical session is active, restarting it if it ever crashes. Every
// argv token is individually quoted by systemdQuoteArg before being joined
// with spaces.
func unitFileContents(execPath string, opts InstallOptions) string {
	tokens := append([]string{execPath, "watch", "run", "--on-insert=" + opts.onInsertMode()}, opts.SyncArgs...)
	quoted := make([]string, len(tokens))
	for i, t := range tokens {
		quoted[i] = systemdQuoteArg(t)
	}
	execStart := strings.Join(quoted, " ")
	return fmt.Sprintf(`[Unit]
Description=arksync EASYROMS card auto-sync watcher
After=graphical-session.target

[Service]
ExecStart=%s
Restart=on-failure
RestartSec=5

[Install]
WantedBy=graphical-session.target
`, execStart)
}

// Install writes the unit file, reloads the systemd --user daemon, and
// enables+starts the service (VIG01.4). execPath should be this
// installation's own absolute executable path (os.Executable()) — the unit
// re-execs it with `watch run` whenever the user's session starts.
//
// Returns a human-readable log of what happened (unit file path plus every
// systemctl command's output), suitable to print (CLI) or append to the
// transcript (TUI) as-is; a non-nil error means installation did not fully
// succeed, and the log still describes what was attempted.
func Install(execPath string, opts InstallOptions, deps ServiceDeps) (string, error) {
	path, err := unitFilePath(deps)
	if err != nil {
		return "", err
	}
	if err := deps.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("creating %s: %w", filepath.Dir(path), err)
	}
	if err := deps.WriteFile(path, []byte(unitFileContents(execPath, opts)), 0o644); err != nil {
		return "", fmt.Errorf("writing %s: %w", path, err)
	}

	log := fmt.Sprintf("wrote %s\n", path)

	reloadOut, err := deps.RunSystemctl("daemon-reload")
	log += reloadOut
	if err != nil {
		return log, fmt.Errorf("systemctl --user daemon-reload: %w", err)
	}

	enableOut, err := deps.RunSystemctl("enable", "--now", serviceUnitName)
	log += enableOut
	if err != nil {
		return log, fmt.Errorf("systemctl --user enable --now %s: %w", serviceUnitName, err)
	}

	detail := opts.onInsertMode()
	if len(opts.SyncArgs) > 0 {
		detail += " " + strings.Join(opts.SyncArgs, " ")
	}
	log += fmt.Sprintf("%s installed and started (on card insertion: %s)\n", serviceUnitName, detail)
	return log, nil
}

// Uninstall disables+stops the service, removes the unit file, and reloads
// the systemd --user daemon (VIG01.4). Disabling a service that was never
// installed is reported in the returned log (systemctl says so on stderr)
// but is not treated as a fatal error — removal must still proceed so a
// half-installed state can always be cleaned up.
func Uninstall(deps ServiceDeps) (string, error) {
	path, err := unitFilePath(deps)
	if err != nil {
		return "", err
	}

	log := ""
	disableOut, disableErr := deps.RunSystemctl("disable", "--now", serviceUnitName)
	log += disableOut

	if err := deps.Remove(path); err != nil && !os.IsNotExist(err) {
		return log, fmt.Errorf("removing %s: %w", path, err)
	}
	log += fmt.Sprintf("removed %s\n", path)

	reloadOut, reloadErr := deps.RunSystemctl("daemon-reload")
	log += reloadOut
	if reloadErr != nil {
		return log, fmt.Errorf("systemctl --user daemon-reload: %w", reloadErr)
	}
	if disableErr != nil {
		log += fmt.Sprintf("note: systemctl --user disable --now %s reported an error (likely already not running): %v\n", serviceUnitName, disableErr)
	}

	log += fmt.Sprintf("%s uninstalled\n", serviceUnitName)
	return log, nil
}
