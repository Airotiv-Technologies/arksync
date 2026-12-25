package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"arksync/internal/rommclient"
)

func TestCmdDevices_ShowsRegisteredDevice(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{
		URL: "https://romm.example.lan", Token: "rmm_x", DeviceID: "dev-42",
	}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdDevices([]string{"--config", path}, &stdout, &stderr)
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if !strings.Contains(stdout.String(), "dev-42") {
		t.Fatalf("expected device ID in output: %s", stdout.String())
	}
}

func TestCmdDevices_JSONShape(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{
		URL: "https://romm.example.lan", Token: "rmm_x", DeviceID: "dev-42",
	}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdDevices([]string{"--config", path, "--json"}, &stdout, &stderr)
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	var parsed map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &parsed); err != nil {
		t.Fatalf("output was not valid JSON: %v (%s)", err, stdout.String())
	}
	if parsed["device_id"] != "dev-42" || parsed["registered"] != true {
		t.Fatalf("unexpected JSON shape: %+v", parsed)
	}
}

func TestCmdDevices_NotYetRegistered(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{
		URL: "https://romm.example.lan", Token: "rmm_x",
	}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdDevices([]string{"--config", path}, &stdout, &stderr)
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if !strings.Contains(stdout.String(), "none yet") {
		t.Fatalf("expected a clear 'not registered' message: %s", stdout.String())
	}
}

func TestCmdDevices_MissingConfigIsConfigError(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdDevices([]string{"--config", "/nonexistent/config.local.json"}, &stdout, &stderr)
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError)", code, ExitConfigError)
	}
}

func TestCmdDevices_Help(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdDevices([]string{"--help"}, &stdout, &stderr)
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
}

func TestCmdDevices_RejectsUnknownFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdDevices([]string{"--does-not-exist"}, &stdout, &stderr)
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
}
