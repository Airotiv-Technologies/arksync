package rommclient

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---- Config.Validate (config.go:200, previously 57.1%) ----

func TestConfig_Validate_MissingURL(t *testing.T) {
	c := &Config{Token: "tok"}
	err := c.Validate()
	if err == nil || !strings.Contains(err.Error(), `missing "url"`) {
		t.Fatalf("err = %v, want a missing-url error", err)
	}
}

func TestConfig_Validate_MissingToken(t *testing.T) {
	c := &Config{URL: "https://x"}
	err := c.Validate()
	if err == nil || !strings.Contains(err.Error(), `missing "token"`) {
		t.Fatalf("err = %v, want a missing-token error", err)
	}
}

func TestConfig_Validate_BothPinnedCertFieldsSet(t *testing.T) {
	c := &Config{URL: "https://x", Token: "tok", PinnedCertPath: "/a", PinnedCertSHA256: "deadbeef"}
	err := c.Validate()
	if err == nil || !strings.Contains(err.Error(), "cannot set both pinned_cert_path and pinned_cert_sha256") {
		t.Fatalf("err = %v, want a mutual-exclusion error", err)
	}
}

func TestConfig_Validate_OK(t *testing.T) {
	c := &Config{URL: "https://x", Token: "tok"}
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
}

// ---- DefaultConfigPath (config.go:231, previously 0%) ----

func TestDefaultConfigPath_Success(t *testing.T) {
	path, err := DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath: %v", err)
	}
	if !strings.HasSuffix(path, filepath.Join("arksync", "config.local.json")) {
		t.Fatalf("path = %q, want it to end with arksync/config.local.json", path)
	}
}

func TestDefaultConfigPath_NoUserConfigDir(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")
	_, err := DefaultConfigPath()
	if err == nil {
		t.Fatal("expected an error when neither XDG_CONFIG_HOME nor HOME is set")
	}
}

// ---- LoadConfig (config.go:246, previously 71.4%) ----

func TestLoadConfig_NonexistentFile(t *testing.T) {
	_, err := LoadConfig(filepath.Join(t.TempDir(), "missing.json"))
	if err == nil {
		t.Fatal("expected an error for a nonexistent config file")
	}
	if !os.IsNotExist(underlyingNotExist(err)) {
		t.Fatalf("err = %v, want it to unwrap to a not-exist error", err)
	}
}

func TestLoadConfig_UnreadableFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: file permission checks don't apply")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := os.WriteFile(path, []byte(`{}`), 0o000); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	_, err := LoadConfig(path)
	if err == nil || !strings.Contains(err.Error(), "reading config file") {
		t.Fatalf("err = %v, want a reading-config-file error", err)
	}
}

func TestLoadConfig_InvalidJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := os.WriteFile(path, []byte(`{not json`), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	_, err := LoadConfig(path)
	if err == nil || !strings.Contains(err.Error(), "is not valid JSON") {
		t.Fatalf("err = %v, want a not-valid-JSON error", err)
	}
}

func TestLoadConfig_ValidJSONButFailsValidate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := os.WriteFile(path, []byte(`{"url":""}`), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	_, err := LoadConfig(path)
	if err == nil || !strings.Contains(err.Error(), `missing "url"`) {
		t.Fatalf("err = %v, want Validate's missing-url error to surface", err)
	}
}

// ---- LoadConfigWithEnvOverrides (config.go:287, previously 0%) ----

func TestLoadConfigWithEnvOverrides_MissingFile_EnvProvidesConfig(t *testing.T) {
	t.Setenv("ROMM_SYNC_URL", "https://env.example")
	t.Setenv("ROMM_SYNC_TOKEN", "env-token")
	cfg, err := LoadConfigWithEnvOverrides(filepath.Join(t.TempDir(), "missing.json"))
	if err != nil {
		t.Fatalf("LoadConfigWithEnvOverrides: %v", err)
	}
	if cfg.URL != "https://env.example" || cfg.Token != "env-token" {
		t.Fatalf("cfg = %+v, want env-derived URL/Token", cfg)
	}
}

func TestLoadConfigWithEnvOverrides_MissingFile_NoEnv_FailsValidate(t *testing.T) {
	t.Setenv("ROMM_SYNC_URL", "")
	t.Setenv("ROMM_SYNC_TOKEN", "")
	_, err := LoadConfigWithEnvOverrides(filepath.Join(t.TempDir(), "missing.json"))
	if err == nil {
		t.Fatal("expected an error: no config file and no env overrides")
	}
}

func TestLoadConfigWithEnvOverrides_ExistingFile_EnvOverridesURL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := SaveConfig(path, &Config{URL: "https://file.example", Token: "file-token"}); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	t.Setenv("ROMM_SYNC_URL", "https://env-override.example")
	t.Setenv("ROMM_SYNC_TOKEN", "")
	cfg, err := LoadConfigWithEnvOverrides(path)
	if err != nil {
		t.Fatalf("LoadConfigWithEnvOverrides: %v", err)
	}
	if cfg.URL != "https://env-override.example" || cfg.Token != "file-token" {
		t.Fatalf("cfg = %+v, want URL overridden by env, Token kept from file", cfg)
	}
}

func TestLoadConfigWithEnvOverrides_PropagatesNonNotExistError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: file permission checks don't apply")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := os.WriteFile(path, []byte(`{"url":"https://x","token":"y"}`), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	t.Setenv("ROMM_SYNC_URL", "https://env.example")
	t.Setenv("ROMM_SYNC_TOKEN", "env-token")
	_, err := LoadConfigWithEnvOverrides(path)
	if err == nil || !strings.Contains(err.Error(), "more permissive") {
		t.Fatalf("err = %v, want the 0600-permission error to propagate even though env vars are set", err)
	}
}

// ---- underlyingNotExist (config.go:309, previously 0%) ----

func TestUnderlyingNotExist(t *testing.T) {
	leaf := os.ErrNotExist
	wrapped := fmt.Errorf("outer: %w", fmt.Errorf("middle: %w", leaf))
	if got := underlyingNotExist(wrapped); got != leaf {
		t.Errorf("underlyingNotExist(multiply-wrapped) = %v, want %v", got, leaf)
	}

	plain := errors.New("plain, no Unwrap")
	if got := underlyingNotExist(plain); got != plain {
		t.Errorf("underlyingNotExist(plain) = %v, want itself", got)
	}

	nu := nilUnwrapper{}
	if got := underlyingNotExist(nu); got != error(nu) {
		t.Errorf("underlyingNotExist(nilUnwrapper) = %v, want itself", got)
	}
}

// ---- SaveConfig (config.go:328, previously 64.7%) ----

func TestSaveConfig_ValidateFails(t *testing.T) {
	err := SaveConfig(filepath.Join(t.TempDir(), "c.json"), &Config{})
	if err == nil {
		t.Fatal("expected a Validate error for an empty config")
	}
}

func TestSaveConfig_MkdirAllFails(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	// blocker is a regular file, not a directory: MkdirAll(blocker/sub, ...)
	// must fail since a path component already exists and isn't a directory.
	path := filepath.Join(blocker, "sub", "config.json")
	err := SaveConfig(path, &Config{URL: "https://x", Token: "tok"})
	if err == nil || !strings.Contains(err.Error(), "creating config dir") {
		t.Fatalf("err = %v, want a creating-config-dir error", err)
	}
}

func TestSaveConfig_OpenFileFails_PathIsDirectory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "configAsDir")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	err := SaveConfig(path, &Config{URL: "https://x", Token: "tok"})
	if err == nil || !strings.Contains(err.Error(), "opening config file") {
		t.Fatalf("err = %v, want an opening-config-file error", err)
	}
}

func TestSaveConfig_WriteFails_DevFull(t *testing.T) {
	if fi, err := os.Stat("/dev/full"); err != nil || fi.Mode()&os.ModeDevice == 0 {
		t.Skip("/dev/full not available on this platform")
	}
	err := SaveConfig("/dev/full", &Config{URL: "https://x", Token: "tok"})
	if err == nil || !strings.Contains(err.Error(), "writing config file") {
		t.Fatalf("err = %v, want a writing-config-file error (ENOSPC from /dev/full)", err)
	}
}
