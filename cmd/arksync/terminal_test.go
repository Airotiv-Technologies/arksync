package main

import (
	"os"
	"testing"
)

// TestStdinIsTerminal_FalseForARegularFile covers the ordinary (non-error)
// path returning false: a plain regular file is never a character device.
// go test's own stdin/stdout may or may not be a real terminal depending on
// how the test binary was invoked (e.g. this harness's own Bash tool can
// attach a real pty), so this swaps in a temp file rather than relying on
// the ambient environment to exercise the "info.Mode()&os.ModeCharDevice !=
// 0" return deterministically.
func TestStdinIsTerminal_FalseForARegularFile(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "not-a-tty")
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	defer f.Close()

	orig := os.Stdin
	os.Stdin = f
	defer func() { os.Stdin = orig }()

	if stdinIsTerminal() {
		t.Fatal("want false: a regular file is not a character device")
	}
}

func TestStdoutIsTerminal_FalseForARegularFile(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "not-a-tty")
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	defer f.Close()

	orig := os.Stdout
	os.Stdout = f
	defer func() { os.Stdout = orig }()

	if stdoutIsTerminal() {
		t.Fatal("want false: a regular file is not a character device")
	}
}

// TestStdinIsTerminal_StatErrorReturnsFalse covers the os.Stdin.Stat()
// error branch, which a real terminal/pipe/redirected-file stdin never
// actually hits — the only honest way to exercise it is to swap os.Stdin
// (a mutable package-level var in the standard library, restored via
// defer) for a file this test has already closed, so Stat() fails with
// "file already closed".
func TestStdinIsTerminal_StatErrorReturnsFalse(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "closed-stdin")
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	f.Close()

	orig := os.Stdin
	os.Stdin = f
	defer func() { os.Stdin = orig }()

	if stdinIsTerminal() {
		t.Fatal("want false when os.Stdin.Stat() fails")
	}
}

// TestStdoutIsTerminal_StatErrorReturnsFalse is stdinIsTerminal's own test
// mirrored for os.Stdout.
func TestStdoutIsTerminal_StatErrorReturnsFalse(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "closed-stdout")
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	f.Close()

	orig := os.Stdout
	os.Stdout = f
	defer func() { os.Stdout = orig }()

	if stdoutIsTerminal() {
		t.Fatal("want false when os.Stdout.Stat() fails")
	}
}
