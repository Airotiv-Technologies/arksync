package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestCmdVersion_TextOutput(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdVersion(nil, &stdout, &stderr)
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if !strings.Contains(stdout.String(), "arksync "+version) {
		t.Fatalf("stdout = %q, want it to mention the version", stdout.String())
	}
}

func TestCmdVersion_JSON(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdVersion([]string{"--json"}, &stdout, &stderr)
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	var parsed map[string]string
	if err := json.Unmarshal(stdout.Bytes(), &parsed); err != nil {
		t.Fatalf("output was not valid JSON: %v (%s)", err, stdout.String())
	}
	if parsed["version"] != version {
		t.Fatalf("got version %q, want %q", parsed["version"], version)
	}
}

func TestCmdVersion_Help(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdVersion([]string{"--help"}, &stdout, &stderr)
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
}

func TestCmdVersion_RejectsUnknownFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdVersion([]string{"--does-not-exist"}, &stdout, &stderr)
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
}
