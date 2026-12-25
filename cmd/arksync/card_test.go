package main

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

const fakeProcMounts = `/dev/sda1 / ext4 rw,relatime 0 0
tmpfs /tmp tmpfs rw,nosuid,nodev 0 0
/dev/sdb1 /media/user/EASYROMS exfat rw,relatime 0 0
/dev/sdb2 /media/user/MY\040CARD vfat rw 0 0
`

func TestFindMountPoint_FindsMatchingDevice(t *testing.T) {
	mnt, err := findMountPoint(strings.NewReader(fakeProcMounts), "/dev/sdb1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if mnt != "/media/user/EASYROMS" {
		t.Fatalf("got mount point %q, want /media/user/EASYROMS", mnt)
	}
}

func TestFindMountPoint_UnescapesOctalSpaces(t *testing.T) {
	mnt, err := findMountPoint(strings.NewReader(fakeProcMounts), "/dev/sdb2")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if mnt != "/media/user/MY CARD" {
		t.Fatalf("got mount point %q, want \"/media/user/MY CARD\" (unescaped)", mnt)
	}
}

func TestFindMountPoint_DeviceNotMounted(t *testing.T) {
	_, err := findMountPoint(strings.NewReader(fakeProcMounts), "/dev/sdz9")
	if err == nil {
		t.Fatal("expected an error for an unmounted device, got nil")
	}
}

func TestFindMountPoint_SkipsMalformedLines(t *testing.T) {
	data := "garbage-line-with-one-field\n/dev/sdb1 /media/user/EASYROMS exfat rw 0 0\n"
	mnt, err := findMountPoint(strings.NewReader(data), "/dev/sdb1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if mnt != "/media/user/EASYROMS" {
		t.Fatalf("got %q, want /media/user/EASYROMS", mnt)
	}
}

func TestFindMountPoint_RefusesTooManyLines(t *testing.T) {
	var b strings.Builder
	for i := 0; i < maxProcMountsLines+10; i++ {
		b.WriteString("/dev/x /mnt/x ext4 rw 0 0\n")
	}
	_, err := findMountPoint(strings.NewReader(b.String()), "/dev/sdb1")
	if err == nil {
		t.Fatal("expected an error when the fixture exceeds the line cap, got nil")
	}
}

func TestFindMountPoint_RefusesOversizedInput(t *testing.T) {
	// A single enormous line (no newline) should be rejected rather than
	// buffered without bound — this is the SECURITY.md-style sanity cap
	// the real /proc/mounts would never need, but a corrupted/hostile
	// source might.
	huge := strings.Repeat("a", 200*1024)
	_, err := findMountPoint(strings.NewReader(huge), "/dev/sdb1")
	if err == nil {
		t.Fatal("expected an error for an oversized line, got nil")
	}
}

// failingReaderAfterOneChunk returns data once (deliberately with no
// trailing newline, so bufio.Scanner must ask for more), then a plain
// non-EOF, non-ErrTooLong error — exercising findMountPoint's generic
// "reading %s: %w" branch, as opposed to the io.EOF "device not mounted"
// case or the oversized-line ErrTooLong case (both already covered above).
type failingReaderAfterOneChunk struct {
	data []byte
	sent bool
	err  error
}

func (r *failingReaderAfterOneChunk) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		return copy(p, r.data), nil
	}
	return 0, r.err
}

func TestFindMountPoint_GenericReadError(t *testing.T) {
	r := &failingReaderAfterOneChunk{data: []byte("no-newline-yet"), err: errors.New("simulated device read failure")}
	_, err := findMountPoint(r, "/dev/sdb1")
	if err == nil {
		t.Fatal("expected an error when the underlying reader fails")
	}
	if !strings.Contains(err.Error(), "simulated device read failure") {
		t.Fatalf("err = %v, want it to wrap the underlying read error", err)
	}
}

// Note: findMountPoint's "if mnt == \"\" { continue }" branch (card.go,
// skipping a matched device line whose mount-point field decoded to an
// empty string) is not covered by any test here. strings.Fields never
// yields an empty field to begin with, and unescapeMountField can only
// shrink a non-empty input to a shorter non-empty one (every \NNN escape
// collapses 4 source bytes into exactly 1 decoded byte) — so there is no
// real /proc/mounts-shaped input that reaches this branch with mnt == "".
// It's defensive dead code given those two invariants, not a missing test.

func TestResolveRelativeTo_AbsoluteTargetUnchanged(t *testing.T) {
	got := resolveRelativeTo("/dev/disk/by-label/EASYROMS", "/dev/sdb1")
	if got != "/dev/sdb1" {
		t.Fatalf("got %q, want /dev/sdb1", got)
	}
}

func TestResolveRelativeTo_RelativeTargetAnchoredAtSymlinkDir(t *testing.T) {
	got := resolveRelativeTo("/dev/disk/by-label/EASYROMS", "../../sdb1")
	if got != "/dev/sdb1" {
		t.Fatalf("got %q, want /dev/sdb1", got)
	}
}

// fakeReadCloser wraps a Reader so it satisfies io.ReadCloser for tests.
type fakeReadCloser struct {
	io.Reader
}

func (fakeReadCloser) Close() error { return nil }

func TestDetectCard_HappyPath(t *testing.T) {
	readlink := func(path string) (string, error) {
		if path != easyromsSymlinkPath {
			t.Fatalf("unexpected readlink path %q", path)
		}
		return "../../sdb1", nil
	}
	openMounts := func() (io.ReadCloser, error) {
		return fakeReadCloser{strings.NewReader(fakeProcMounts)}, nil
	}
	var statted string
	statDir := func(path string) error {
		statted = path
		return nil
	}

	got, err := detectCard(readlink, openMounts, statDir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "/media/user/EASYROMS" {
		t.Fatalf("got %q, want /media/user/EASYROMS", got)
	}
	if statted != "/media/user/EASYROMS" {
		t.Fatalf("statDir was not called with the resolved mount point (got %q)", statted)
	}
}

func TestDetectCard_NoSymlink(t *testing.T) {
	readlink := func(string) (string, error) { return "", errors.New("no such file") }
	openMounts := func() (io.ReadCloser, error) {
		t.Fatal("openMounts should not be called when the symlink doesn't resolve")
		return nil, nil
	}
	statDir := func(string) error {
		t.Fatal("statDir should not be called when the symlink doesn't resolve")
		return nil
	}

	_, err := detectCard(readlink, openMounts, statDir)
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
}

func TestDetectCard_NotMounted(t *testing.T) {
	readlink := func(string) (string, error) { return "/dev/sdz9", nil }
	openMounts := func() (io.ReadCloser, error) {
		return fakeReadCloser{strings.NewReader(fakeProcMounts)}, nil
	}
	statDir := func(string) error {
		t.Fatal("statDir should not be called when the device isn't mounted")
		return nil
	}

	_, err := detectCard(readlink, openMounts, statDir)
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
}

func TestDetectCard_MountPointNotADirectory(t *testing.T) {
	readlink := func(string) (string, error) { return "/dev/sdb1", nil }
	openMounts := func() (io.ReadCloser, error) {
		return fakeReadCloser{strings.NewReader(fakeProcMounts)}, nil
	}
	statDir := func(string) error { return errors.New("not a directory") }

	_, err := detectCard(readlink, openMounts, statDir)
	if err == nil {
		t.Fatal("expected an error when the resolved mount point fails the directory sanity check, got nil")
	}
}

func TestDetectCard_EmptySymlinkTarget(t *testing.T) {
	readlink := func(string) (string, error) { return "   ", nil }
	openMounts := func() (io.ReadCloser, error) {
		t.Fatal("openMounts should not be called when the symlink target is empty")
		return nil, nil
	}
	statDir := func(string) error {
		t.Fatal("statDir should not be called when the symlink target is empty")
		return nil
	}

	_, err := detectCard(readlink, openMounts, statDir)
	if err == nil {
		t.Fatal("expected an error for an empty (whitespace-only) symlink target")
	}
}

func TestDetectCard_OpenMountsFails(t *testing.T) {
	readlink := func(string) (string, error) { return "/dev/sdb1", nil }
	openMounts := func() (io.ReadCloser, error) { return nil, errors.New("permission denied") }
	statDir := func(string) error {
		t.Fatal("statDir should not be called when /proc/mounts can't be opened")
		return nil
	}

	_, err := detectCard(readlink, openMounts, statDir)
	if err == nil {
		t.Fatal("expected an error when opening /proc/mounts fails")
	}
}

// --- osStatDir ---------------------------------------------------------

func TestOsStatDir_ExistingDirectory(t *testing.T) {
	if err := osStatDir(t.TempDir()); err != nil {
		t.Fatalf("osStatDir on a real directory: %v", err)
	}
}

func TestOsStatDir_PathIsARegularFile(t *testing.T) {
	path := t.TempDir() + "/not-a-dir"
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatalf("setup: %v", err)
	}
	err := osStatDir(path)
	if err == nil {
		t.Fatal("expected an error when path exists but is not a directory")
	}
	if !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("err = %v, want it to mention \"not a directory\"", err)
	}
}

func TestOsStatDir_NonexistentPath(t *testing.T) {
	err := osStatDir("/this/path/really/should/not/exist/arksync-test")
	if err == nil {
		t.Fatal("expected an error for a nonexistent path")
	}
}

// --- openProcMounts ------------------------------------------------------

// TestOpenProcMounts_OpensRealFile is the one honestly-testable thing about
// this OS-facing wrapper: on any Linux machine (the only platform this
// project targets), /proc/mounts always exists and is readable, so this
// confirms openProcMounts wires os.Open to the right path without needing to
// fake /proc itself (there's no injectable-path seam for a kernel pseudo-file
// — see detectCard's own doc comment for why every *other* OS interaction in
// this file is injected instead).
func TestOpenProcMounts_OpensRealFile(t *testing.T) {
	rc, err := openProcMounts()
	if err != nil {
		t.Fatalf("openProcMounts: %v (unexpected on Linux, where /proc/mounts always exists)", err)
	}
	defer rc.Close()
	buf := make([]byte, 1)
	if _, err := rc.Read(buf); err != nil && err != io.EOF {
		t.Fatalf("reading from /proc/mounts: %v", err)
	}
}

// --- DetectCard ----------------------------------------------------------

// TestDetectCard_RealOSPath_NoCardPresent exercises the real (non-injected)
// DetectCard wrapper end to end. This test machine has no EASYROMS card
// plugged in (there is no /dev/disk/by-label/EASYROMS symlink in this
// sandboxed environment, and there never honestly will be one in CI), so the
// only thing that can be asserted is that it fails cleanly — no panic, a
// non-nil, actionable error — exactly the contract DetectCard's own doc
// comment promises for "detection fails for any reason". detectCard's own
// logic (the interesting, environment-independent part) already has full
// branch coverage via the injected-fakes tests above.
func TestDetectCard_RealOSPath_NoCardPresent(t *testing.T) {
	if _, err := os.Lstat(easyromsSymlinkPath); err == nil {
		t.Skipf("unexpected: %s exists on this machine; DetectCard's happy path isn't exercised by this test", easyromsSymlinkPath)
	}
	_, err := DetectCard()
	if err == nil {
		t.Fatal("expected DetectCard to fail cleanly when no EASYROMS card is present")
	}
}

func TestUnescapeMountField(t *testing.T) {
	cases := map[string]string{
		`MY\040CARD`:  "MY CARD",
		`plain`:       "plain",
		`tab\011here`: "tab\there",
		`bad\`:        `bad\`, // truncated escape left as-is, not panicking
	}
	for in, want := range cases {
		if got := unescapeMountField(in); got != want {
			t.Errorf("unescapeMountField(%q) = %q, want %q", in, got, want)
		}
	}
}
