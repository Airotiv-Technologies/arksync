package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"arksync/internal/i18n"
)

// LIN01.3 — EASYROMS card auto-detection.
//
// On Linux, udev creates a stable symlink at easyromsSymlinkPath pointing at
// whichever block device currently carries a filesystem labeled EASYROMS
// (the R36S's SD card, inserted via a PC card reader). Resolving that
// symlink gives a device node (e.g. "/dev/sdb1"); cross-referencing
// /proc/mounts then gives that device's current mount point, which is what
// internal/syncengine.ScanOptions.EASYROMSRoot needs.
//
// Per SECURITY.md's general caution about not trusting card-adjacent data
// blindly (the same spirit as internal/mapping's bounds-checking of on-card
// structures, even though /proc/mounts itself is kernel-authored, not
// attacker-controlled): this code caps how much of /proc/mounts it will
// read and how many lines it will parse, rejects malformed lines instead of
// panicking, and never treats the resolved mount point as trusted without
// confirming it actually exists as a directory before handing it to the
// sync engine.
const (
	easyromsSymlinkPath = "/dev/disk/by-label/EASYROMS"
	procMountsPath      = "/proc/mounts"

	// maxProcMountsBytes caps how much of /proc/mounts this code will ever
	// read. A real /proc/mounts is a few KB at most even with dozens of
	// mounts; this is a defensive ceiling, not a realistic expectation.
	maxProcMountsBytes = 1 << 20 // 1 MiB

	// maxProcMountsLines caps how many lines are parsed, independent of
	// byte size, so a pathological single-very-long-line or
	// many-short-lines file can't force unbounded work.
	maxProcMountsLines = 10000
)

// statDirFunc matches os.Stat's shape, narrowed to "does this path exist and
// is it a directory" — injected so tests don't need a real filesystem.
type statDirFunc func(path string) error

func osStatDir(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s exists but is not a directory", path)
	}
	return nil
}

// DetectCard attempts to auto-detect the EASYROMS card's current mount point
// on this (Linux) machine. It returns a clear, actionable error — never a
// stack trace — if detection fails for any reason; callers should treat
// that as "the user needs to use --card explicitly," not retry silently.
func DetectCard() (string, error) {
	return detectCard(os.Readlink, openProcMounts, osStatDir)
}

func openProcMounts() (io.ReadCloser, error) {
	return os.Open(procMountsPath)
}

// detectCard is DetectCard's testable core: every OS interaction is
// injected, so tests exercise the real resolution/parsing/validation logic
// against fake data instead of depending on the test machine actually having
// an EASYROMS card inserted.
func detectCard(readlink func(string) (string, error), openMounts func() (io.ReadCloser, error), statDir statDirFunc) (string, error) {
	t := i18n.T()
	devPath, err := readlink(easyromsSymlinkPath)
	if err != nil {
		return "", fmt.Errorf(t.ErrCardSymlinkMissingFmt, easyromsSymlinkPath, err)
	}
	devPath = strings.TrimSpace(devPath)
	if devPath == "" {
		return "", fmt.Errorf(t.ErrCardSymlinkEmptyFmt, easyromsSymlinkPath)
	}
	// os.Readlink on a relative symlink target returns it relative to the
	// symlink's own directory, not the cwd. by-label symlinks are always
	// relative (e.g. "../../sdb1"); resolve it the same way the kernel/udev
	// would, anchored at the symlink's directory, without assuming the
	// target is already absolute.
	devPath = resolveRelativeTo(easyromsSymlinkPath, devPath)

	mounts, err := openMounts()
	if err != nil {
		return "", fmt.Errorf(t.ErrCardMountsUnreadableFmt, procMountsPath, easyromsSymlinkPath, devPath, err)
	}
	defer mounts.Close()

	mountPoint, err := findMountPoint(mounts, devPath)
	if err != nil {
		return "", err
	}

	if err := statDir(mountPoint); err != nil {
		return "", fmt.Errorf(t.ErrCardNotUsableDirFmt, devPath, mountPoint, err)
	}

	return mountPoint, nil
}

// resolveRelativeTo anchors a (possibly relative) symlink target at the
// symlink's own directory, mirroring how the kernel resolves it — without
// pulling in a full filepath.EvalSymlinks (which would also happily follow
// further symlinks we don't need to; by-label targets are one hop).
func resolveRelativeTo(symlinkPath, target string) string {
	if strings.HasPrefix(target, "/") {
		return target
	}
	dir := symlinkPath
	if idx := strings.LastIndex(symlinkPath, "/"); idx >= 0 {
		dir = symlinkPath[:idx]
	}
	return cleanJoin(dir, target)
}

// cleanJoin is a tiny, dependency-free path join + clean (equivalent to
// filepath.Join for the forward-slash paths this function always deals
// with), kept local so this file's logic is easy to unit test without
// involving filepath's OS-specific separator handling.
func cleanJoin(dir, rel string) string {
	parts := append(strings.Split(dir, "/"), strings.Split(rel, "/")...)
	var stack []string
	for _, p := range parts {
		switch p {
		case "", ".":
			continue
		case "..":
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		default:
			stack = append(stack, p)
		}
	}
	return "/" + strings.Join(stack, "/")
}

// findMountPoint scans a /proc/mounts-shaped stream for a line whose device
// field matches device exactly, returning its mount-point field. It is the
// unit-testable heart of LIN01.3: tests feed it a fake fixture reader
// instead of the real /proc/mounts.
//
// /proc/mounts format (see proc(5), fstab(5)): whitespace-separated fields
// "device mountpoint fstype opts freq passno", with spaces/tabs/backslashes
// in device or mountpoint names escaped as \040 / \011 / \134 respectively.
// Malformed lines (too few fields, bad escapes) are skipped, not fatal —
// consistent with SECURITY.md's general posture of not letting one
// corrupted/weird line abort the whole operation.
func findMountPoint(r io.Reader, device string) (string, error) {
	limited := io.LimitReader(r, maxProcMountsBytes+1)
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 0, 4096), 64*1024)

	lines := 0
	for scanner.Scan() {
		lines++
		if lines > maxProcMountsLines {
			return "", fmt.Errorf("%s has more than %d lines; refusing to parse further (looks corrupted)", procMountsPath, maxProcMountsLines)
		}
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		dev := unescapeMountField(fields[0])
		if dev != device {
			continue
		}
		mnt := unescapeMountField(fields[1])
		if mnt == "" {
			continue
		}
		return mnt, nil
	}
	if err := scanner.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return "", fmt.Errorf("%s contains a line longer than expected; refusing to parse further (looks corrupted)", procMountsPath)
		}
		return "", fmt.Errorf("reading %s: %w", procMountsPath, err)
	}
	return "", fmt.Errorf("device %s is not currently mounted according to %s", device, procMountsPath)
}

// unescapeMountField reverses the \NNN octal escaping /proc/mounts uses for
// spaces, tabs, newlines, and backslashes within a field. An invalid/
// truncated escape sequence is left as-is rather than causing an error —
// this is a best-effort cosmetic unescape, not a security boundary (the
// result is only used to look up a mount point and stat it afterward, which
// independently validates it's a real directory).
func unescapeMountField(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
