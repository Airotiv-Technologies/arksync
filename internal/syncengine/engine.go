package syncengine

import (
	"context"
	"fmt"
	"time"

	"arksync/internal/model"
	"arksync/internal/rommclient"
)

// ScanOptions configures where Engine looks for local saves.
type ScanOptions struct {
	// EASYROMSRoot is the absolute path to the EASYROMS exFAT partition's
	// mount point (or any directory laid out the same way, e.g. a test
	// fixture) — the root ScanLocal walks per internal/mapping's
	// PlatformTable.
	EASYROMSRoot string

	// RootPartitionImage, if non-empty, is a path to the raw root ext4
	// partition device or image file, opened read-only to find
	// DuckStation's resume save state (see internal/mapping/ext4 and
	// docs-work/DOC-SYN01.md section 5). Leaving it empty simply disables
	// that one save source — not a fatal condition, since most of a sync
	// run's content lives on EASYROMS regardless.
	RootPartitionImage string
}

// Engine orchestrates one RomM device's sync: MOT01.1 (negotiate -> plan),
// MOT01.2/MOT01.5 (execute, with content-integrity verification, backup-
// before-overwrite, and cancellation safety), and MOT01.4 (session
// logging). It has zero UI-specific code — see the package doc comment.
type Engine struct {
	client *rommclient.Client
	scan   ScanOptions

	device     model.Device
	deviceName string

	backupDir string
	logDir    string

	// now is the engine's clock, overridable via WithClock so session-log
	// timestamps and backup filenames are deterministic in tests.
	now func() time.Time
}

// Option configures an Engine at construction time.
type Option func(*Engine)

// WithDevice seeds the Engine with an already-registered device (e.g.
// loaded from rommclient.Config.DeviceID by the caller), so EnsureDevice
// doesn't re-register.
func WithDevice(d model.Device) Option {
	return func(e *Engine) { e.device = d }
}

// WithDeviceName sets the human-readable label EnsureDevice registers this
// installation under if it isn't already registered. Defaults to
// "arksync" if never set.
func WithDeviceName(name string) Option {
	return func(e *Engine) { e.deviceName = name }
}

// WithBackupDir overrides the default backup directory. See
// docs-work/DOC-MOT01.md's "Backup scheme" section for the default and its
// exact layout.
func WithBackupDir(dir string) Option {
	return func(e *Engine) { e.backupDir = dir }
}

// WithLogDir overrides the default session-log directory. See
// docs-work/DOC-MOT01.md's "Session log" section for the default.
func WithLogDir(dir string) Option {
	return func(e *Engine) { e.logDir = dir }
}

// WithClock overrides the engine's time source — a test seam so session
// logs and backup filenames are deterministic in tests. Defaults to
// time.Now.
func WithClock(now func() time.Time) Option {
	return func(e *Engine) { e.now = now }
}

// New builds an Engine for one RomM Client and one local-save-scanning
// configuration. Both are required; everything else has a sensible default
// (see the Option functions above) and the defaults are resolved here, once,
// so every later call sees a fully-configured Engine.
func New(client *rommclient.Client, scan ScanOptions, opts ...Option) (*Engine, error) {
	if client == nil {
		return nil, fmt.Errorf("syncengine: client is nil")
	}
	if scan.EASYROMSRoot == "" {
		return nil, fmt.Errorf("syncengine: scan.EASYROMSRoot is required")
	}

	e := &Engine{
		client:     client,
		scan:       scan,
		deviceName: "arksync",
		now:        time.Now,
	}
	for _, opt := range opts {
		opt(e)
	}

	if e.backupDir == "" {
		dir, err := defaultBackupDir()
		if err != nil {
			return nil, fmt.Errorf("syncengine: resolving default backup dir: %w", err)
		}
		e.backupDir = dir
	}
	if e.logDir == "" {
		dir, err := defaultLogDir()
		if err != nil {
			return nil, fmt.Errorf("syncengine: resolving default session-log dir: %w", err)
		}
		e.logDir = dir
	}

	return e, nil
}

// Device returns the device this Engine is currently using — the zero
// value until EnsureDevice (or WithDevice at construction) has set it.
func (e *Engine) Device() model.Device { return e.device }

// EnsureDevice registers this installation with RomM (POST /api/devices,
// via rommclient.Client.RegisterDevice) if it hasn't already been given a
// device ID via WithDevice, and caches the result for subsequent calls.
// Callers (the CLI/GUI, built later) are responsible for persisting the
// returned Device.ID (e.g. into rommclient.Config.DeviceID) so future runs
// can pass it back in via WithDevice instead of re-registering — RomM has
// no documented way to deduplicate repeated registrations from the same
// installation (see rommclient.RegisterDevice's own PROVISIONAL note).
//
// Safe to call on every run regardless: if a device ID is already known
// (from WithDevice or a previous EnsureDevice call on this Engine), this is
// a no-op that returns it unchanged.
func (e *Engine) EnsureDevice(ctx context.Context) (model.Device, error) {
	if e.device.ID != "" {
		return e.device, nil
	}
	dev, err := e.client.RegisterDevice(ctx, e.deviceName)
	if err != nil {
		return model.Device{}, err
	}
	e.device = dev
	return e.device, nil
}
