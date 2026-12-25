package rommclient

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Config holds everything needed to talk to one RomM instance: the base URL
// and the Client API Token, plus the optional self-signed-cert pinning
// fields and the device_id this installation registered with (so
// RegisterDevice only needs to be called once).
//
// Config is the JSON shape of the on-disk credential file (API01.2). It is
// deliberately a plain struct with json tags rather than anything fancier,
// so there is exactly one place (this file) that touches the token on disk.
type Config struct {
	// URL is the RomM server's base URL, e.g. "https://romm.example.lan".
	// No trailing slash required; NewClient normalizes it.
	URL string `json:"url"`

	// Token is the Client API Token, sent as "Authorization: Bearer
	// <Token>" on every request. Never logged, never printed, never
	// accepted as a normal-use CLI flag — see SECURITY.md section 1 and
	// this package's redact/redactToken helpers in errors.go.
	Token string `json:"token"`

	// DeviceID is this installation's device_id, returned once by
	// RegisterDevice and then persisted here so subsequent syncs don't
	// re-register. Empty until the first successful RegisterDevice call.
	DeviceID string `json:"device_id,omitempty"`

	// PinnedCertPath, if set, is a filesystem path to a PEM-encoded
	// certificate that is trusted for URL's host IN ADDITION TO nothing
	// else from the system trust store for that connection — i.e. when
	// set, this becomes the exclusive trust anchor for the RomM host. This
	// is the mechanism SECURITY.md section 2 calls for to support a
	// self-signed LAN RomM instance without ever setting
	// InsecureSkipVerify. Mutually exclusive with PinnedCertSHA256 (set at
	// most one).
	PinnedCertPath string `json:"pinned_cert_path,omitempty"`

	// PinnedCertSHA256, if set, is the hex-encoded SHA-256 fingerprint of
	// the RomM host's leaf certificate. When set, the TLS connection is
	// accepted if and only if the presented leaf certificate's SHA-256
	// fingerprint matches, independent of the system trust store or normal
	// chain validation. This is the "pin a fingerprint" variant of the same
	// mechanism as PinnedCertPath, for users who'd rather paste a
	// fingerprint than manage a cert file.
	PinnedCertSHA256 string `json:"pinned_cert_sha256,omitempty"`

	// Accounts is every RomM user this installation knows about, beyond the
	// single implicit one URL/Token describes. A RomM Client API Token is
	// permanently bound to the one user who issued it — there is no API to
	// act as a different user with the same token (see
	// docs-work/romm-user-separation.md) — so each entry with a Token was
	// added by someone pasting that specific user's own token. An entry
	// with no Token is a placeholder: a username known to exist on the
	// server (typically discovered in bulk via another account's
	// admin-scoped ListUsers call) but not yet usable for sync. Empty for
	// every installation that hasn't opted into multi-account support — the
	// legacy single URL/Token shape above keeps working completely
	// unchanged.
	Accounts []Account `json:"accounts,omitempty"`

	// ActiveUsername, when set, names the Accounts entry "sync" uses
	// without asking — the persisted answer to "always sync this account?".
	// Only meaningful once Accounts is non-empty; "config users default"
	// and sync's own account picker are what set it. Must name an Accounts
	// entry that HasToken(), but a stale/invalid value is treated as unset
	// by ResolveSyncAccount rather than as an error.
	ActiveUsername string `json:"active_username,omitempty"`
}

// Account is one RomM user this installation knows about: a username,
// plus — once added — that user's own Client API Token.
type Account struct {
	Username string `json:"username"`
	UserID   int64  `json:"user_id,omitempty"`
	Token    string `json:"token,omitempty"`
}

// HasToken reports whether this account can actually be used for sync, as
// opposed to being a known-but-not-yet-configured placeholder.
func (a Account) HasToken() bool {
	return strings.TrimSpace(a.Token) != ""
}

// AccountFor returns the named account, or (Account{}, false) if unknown.
func (c *Config) AccountFor(username string) (Account, bool) {
	for _, a := range c.Accounts {
		if a.Username == username {
			return a, true
		}
	}
	return Account{}, false
}

// SetAccount adds username as a newly known Account, or updates an
// existing one's UserID/Token. A zero userID or empty token leaves that
// field of an existing entry untouched — this is also how a
// ListUsers-discovered placeholder gets merged in (userID known, token
// empty) without ever clobbering a token someone already added for that
// username.
func (c *Config) SetAccount(username string, userID int64, token string) {
	for i, a := range c.Accounts {
		if a.Username == username {
			if userID != 0 {
				c.Accounts[i].UserID = userID
			}
			if token != "" {
				c.Accounts[i].Token = token
			}
			return
		}
	}
	c.Accounts = append(c.Accounts, Account{Username: username, UserID: userID, Token: token})
}

// UsableAccounts returns every Account with a Token — the ones sync can
// actually pick between, as opposed to known-but-tokenless placeholders.
func (c *Config) UsableAccounts() []Account {
	var usable []Account
	for _, a := range c.Accounts {
		if a.HasToken() {
			usable = append(usable, a)
		}
	}
	return usable
}

// SetActiveAccount sets username as the account "sync" uses without
// asking — the persisted answer to "always sync this account?" — and
// mirrors its Token onto the legacy single-account Token field so every
// existing code path that still reads Config.Token directly (config show's
// display, a config file hand-inspected on disk, ...) keeps showing
// "whichever account is currently active." Fails without changing c if
// username isn't a known account with a Token already set.
func (c *Config) SetActiveAccount(username string) error {
	a, ok := c.AccountFor(username)
	if !ok {
		return fmt.Errorf("rommclient: unknown account %q", username)
	}
	if !a.HasToken() {
		return fmt.Errorf("rommclient: account %q has no token yet", username)
	}
	c.ActiveUsername = username
	c.Token = a.Token
	return nil
}

// ResolveSyncAccount decides which Account "sync" should use, for a config
// that has opted into multi-account support (len(c.Accounts) > 0 — callers
// must check that themselves; a legacy config with no Accounts at all has
// nothing for this method to resolve and should keep using Token directly).
//
// requestedUsername, if non-empty, wins outright (ok is false if it names
// an unknown or tokenless account — an explicit request is never silently
// substituted). Otherwise the persisted ActiveUsername is used, if it still
// resolves to a usable account. Otherwise, if there is exactly one usable
// account, that's an unambiguous implicit choice. Anything else — zero
// usable accounts, or two or more with no default picked — is genuinely
// ambiguous and ok is false: the caller needs a human to decide (an
// interactive picker, or an error pointing at -account / `config users
// default`).
func (c *Config) ResolveSyncAccount(requestedUsername string) (Account, bool) {
	if requestedUsername != "" {
		a, ok := c.AccountFor(requestedUsername)
		if !ok || !a.HasToken() {
			return Account{}, false
		}
		return a, true
	}
	if c.ActiveUsername != "" {
		if a, ok := c.AccountFor(c.ActiveUsername); ok && a.HasToken() {
			return a, true
		}
	}
	usable := c.UsableAccounts()
	if len(usable) == 1 {
		return usable[0], true
	}
	return Account{}, false
}

// WithToken returns a shallow copy of c with Token replaced by tok — how a
// resolved Account's token gets fed to NewClientFromConfig for one sync run
// without persisting it as the new default and without mutating the
// caller's own Config.
func (c *Config) WithToken(tok string) *Config {
	cp := *c
	cp.Token = tok
	return &cp
}

// Validate checks that Config has the minimum fields needed to build a
// Client, without making any network call.
func (c *Config) Validate() error {
	if strings.TrimSpace(c.URL) == "" {
		return fmt.Errorf("rommclient: config is missing \"url\"")
	}
	if strings.TrimSpace(c.Token) == "" {
		return fmt.Errorf("rommclient: config is missing \"token\"")
	}
	if c.PinnedCertPath != "" && c.PinnedCertSHA256 != "" {
		return fmt.Errorf("rommclient: config cannot set both pinned_cert_path and pinned_cert_sha256, pick one")
	}
	return nil
}

// configFileMode is the exact permission bits required/enforced for the
// credential config file, per SECURITY.md section 1 ("Config file
// permissions must be 0600 ... set explicitly ... don't rely on the
// umask").
const configFileMode = 0o600

// DefaultConfigPath returns the standard per-user location for arksync's
// credential config file: "<user config dir>/arksync/config.local.json".
// The "config.local.*" naming matches the repo's existing .gitignore
// pattern (see SECURITY.md section 1) and os.UserConfigDir() gives the
// right OS-specific directory ($XDG_CONFIG_HOME or ~/.config on Linux,
// %AppData% on Windows, ~/Library/Application Support on macOS).
//
// This file lives outside the project's own directory (it's a per-user
// credential, not project source), so it can never be accidentally
// committed regardless of the repo's .gitignore. A later task (LIN01) may
// still support a project-local config.local.json for development
// convenience via LoadConfig(path) with an explicit path.
func DefaultConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("rommclient: could not determine user config dir: %w", err)
	}
	return filepath.Join(dir, "arksync", "config.local.json"), nil
}

// LoadConfig reads and validates the credential config file at path.
//
// Per SECURITY.md section 1, if the file's permissions are more permissive
// than 0600 (readable/writable by group or other), LoadConfig refuses to
// use it rather than silently trusting a world-readable secrets file. The
// caller (CLI/GUI, built later) is expected to surface this as an
// actionable error telling the user to chmod the file.
func LoadConfig(path string) (*Config, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("rommclient: config file %s: %w", path, err)
	}
	if info.Mode().Perm()&^configFileMode != 0 {
		return nil, fmt.Errorf(
			"rommclient: config file %s has permissions %#o, which is more permissive than the required %#o; refusing to use it (run: chmod 600 %s)",
			path, info.Mode().Perm(), configFileMode, path,
		)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("rommclient: reading config file %s: %w", path, err)
	}

	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		// Deliberately not including `data` in the error: a malformed
		// config file found via a wrong path could theoretically be
		// something else entirely; don't echo arbitrary file contents.
		return nil, fmt.Errorf("rommclient: config file %s is not valid JSON: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// LoadConfigWithEnvOverrides calls LoadConfig(path) and then applies
// ROMM_SYNC_URL / ROMM_SYNC_TOKEN environment variable overrides if set,
// matching SECURITY.md section 1's preference order for how a token may
// reach the app (interactive prompt > config file > env var; never a normal
// CLI flag). If path does not exist and both env vars are set, a file-less
// Config is still returned.
//
// This is a convenience for the CLI (LIN01) layered on top of the two
// primitives above; it is not itself a secret-handling decision point since
// it never writes anything and the token in the resulting Config stays
// subject to the same redact/APIError rules as a file-loaded one.
func LoadConfigWithEnvOverrides(path string) (*Config, error) {
	cfg, err := LoadConfig(path)
	if err != nil {
		if !os.IsNotExist(underlyingNotExist(err)) {
			return nil, err
		}
		cfg = &Config{}
	}
	if v := os.Getenv("ROMM_SYNC_URL"); v != "" {
		cfg.URL = v
	}
	if v := os.Getenv("ROMM_SYNC_TOKEN"); v != "" {
		cfg.Token = v
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// underlyingNotExist best-efforts unwrapping to the *PathError so
// os.IsNotExist works through LoadConfig's fmt.Errorf wrapping.
func underlyingNotExist(err error) error {
	for {
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return err
		}
		next := u.Unwrap()
		if next == nil {
			return err
		}
		err = next
	}
}

// SaveConfig writes cfg to path as JSON with mode 0600, creating the parent
// directory (mode 0700) if needed. Permissions are set explicitly via
// os.OpenFile's mode argument and reaffirmed with an explicit os.Chmod
// after writing, per SECURITY.md section 1 — never relying on the process
// umask alone.
func SaveConfig(path string, cfg *Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("rommclient: creating config dir %s: %w", dir, err)
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("rommclient: encoding config: %w", err)
	}

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, configFileMode)
	if err != nil {
		return fmt.Errorf("rommclient: opening config file %s: %w", path, err)
	}
	defer f.Close()

	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("rommclient: writing config file %s: %w", path, err)
	}
	// Explicit, not umask-dependent: a pre-existing file at path (e.g. a
	// stale 0644 file from a previous bug) would otherwise keep its old,
	// wider permissions since O_CREATE only applies mode on actual creation.
	if err := os.Chmod(path, configFileMode); err != nil {
		return fmt.Errorf("rommclient: chmod config file %s: %w", path, err)
	}
	return nil
}
