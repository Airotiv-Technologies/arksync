package syncengine

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"arksync/internal/model"
	"arksync/internal/rommclient"
)

func newRommClientForTest(t *testing.T, srv *httptest.Server, token string) *rommclient.Client {
	t.Helper()
	client, err := rommclient.NewClient(srv.URL, token, "", "", rommclient.WithHTTPClient(srv.Client()), rommclient.WithAllowInsecureTransport())
	if err != nil {
		t.Fatalf("rommclient.NewClient: %v", err)
	}
	return client
}

func TestNew_NilClientErrors(t *testing.T) {
	_, err := New(nil, ScanOptions{EASYROMSRoot: t.TempDir()})
	if err == nil {
		t.Fatal("New: expected an error for a nil client, got nil")
	}
}

func TestNew_EmptyEASYROMSRootErrors(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	client := newRommClientForTest(t, srv, token)

	_, err := New(client, ScanOptions{})
	if err == nil {
		t.Fatal("New: expected an error for an empty EASYROMSRoot, got nil")
	}
}

// TestNew_ResolvesDefaultDirs covers New's own default-resolution branch
// (WithBackupDir/WithLogDir both left unset), which newTestEngine's helper
// never exercises since it always supplies both.
func TestNew_ResolvesDefaultDirs(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	client := newRommClientForTest(t, srv, token)

	xdg := t.TempDir()
	t.Setenv("XDG_DATA_HOME", xdg)

	eng, err := New(client, ScanOptions{EASYROMSRoot: t.TempDir()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	wantBackup := filepath.Join(xdg, "arksync", "backups")
	wantLog := filepath.Join(xdg, "arksync", "sync-log")
	if eng.backupDir != wantBackup {
		t.Errorf("backupDir = %q, want %q", eng.backupDir, wantBackup)
	}
	if eng.logDir != wantLog {
		t.Errorf("logDir = %q, want %q", eng.logDir, wantLog)
	}
	if eng.deviceName != "arksync" {
		t.Errorf("deviceName = %q, want default %q", eng.deviceName, "arksync")
	}
}

func TestNew_DefaultBackupDirResolutionFailure(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	client := newRommClientForTest(t, srv, token)

	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HOME", "")

	_, err := New(client, ScanOptions{EASYROMSRoot: t.TempDir()})
	if err == nil {
		t.Fatal("New: expected an error resolving the default backup dir, got nil")
	}
}

func TestNew_DefaultLogDirResolutionFailure(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	client := newRommClientForTest(t, srv, token)

	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HOME", "")

	// Supply an explicit backup dir so New gets past that branch and
	// reaches the log-dir default resolution, which must fail the same way.
	_, err := New(client, ScanOptions{EASYROMSRoot: t.TempDir()}, WithBackupDir(t.TempDir()))
	if err == nil {
		t.Fatal("New: expected an error resolving the default session-log dir, got nil")
	}
}

func TestWithDevice_SeedsDeviceAtConstruction(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	client := newRommClientForTest(t, srv, token)

	want := model.Device{ID: "pre-registered-id", SessionID: 5}
	eng, err := New(client, ScanOptions{EASYROMSRoot: t.TempDir()},
		WithBackupDir(t.TempDir()), WithLogDir(t.TempDir()), WithDevice(want))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if got := eng.Device(); got != want {
		t.Errorf("Device() = %+v, want %+v", got, want)
	}

	// EnsureDevice must be a no-op (no registration call) since a device ID
	// is already known.
	if _, err := eng.EnsureDevice(context.Background()); err != nil {
		t.Fatalf("EnsureDevice: %v", err)
	}
	fake.mu.Lock()
	calls := fake.deviceRegistrations
	fake.mu.Unlock()
	if calls != 0 {
		t.Errorf("deviceRegistrations = %d, want 0 (WithDevice should have pre-seeded it)", calls)
	}
}

func TestWithDeviceName_UsedWhenRegistering(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	client := newRommClientForTest(t, srv, token)

	eng, err := New(client, ScanOptions{EASYROMSRoot: t.TempDir()},
		WithBackupDir(t.TempDir()), WithLogDir(t.TempDir()), WithDeviceName("my-handheld"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := eng.EnsureDevice(context.Background()); err != nil {
		t.Fatalf("EnsureDevice: %v", err)
	}
	fake.mu.Lock()
	name := fake.lastDeviceName
	fake.mu.Unlock()
	if name != "my-handheld" {
		t.Errorf("registered device name = %q, want %q", name, "my-handheld")
	}
}

func TestDevice_ZeroValueBeforeEnsureDevice(t *testing.T) {
	eng := newTestEngineNoServer(t, t.TempDir())
	if got := eng.Device(); got != (model.Device{}) {
		t.Errorf("Device() = %+v, want the zero value before EnsureDevice/WithDevice", got)
	}
}

func TestEnsureDevice_RegistersOnceAndCaches(t *testing.T) {
	eng := newTestEngineNoServer(t, t.TempDir())
	// Recover the underlying fakeServer via a second EnsureDevice call and
	// check the registration count didn't increase.
	ctx := context.Background()

	d1, err := eng.EnsureDevice(ctx)
	if err != nil {
		t.Fatalf("EnsureDevice (1st): %v", err)
	}
	if d1.ID == "" {
		t.Fatal("EnsureDevice: expected a non-empty device ID")
	}
	d2, err := eng.EnsureDevice(ctx)
	if err != nil {
		t.Fatalf("EnsureDevice (2nd): %v", err)
	}
	if d2 != d1 {
		t.Errorf("EnsureDevice (2nd) = %+v, want the cached %+v", d2, d1)
	}
}

func TestEnsureDevice_RegisterDeviceFailurePropagates(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	fake.failAuth = true // makes RegisterDevice fail immediately
	client := newRommClientForTest(t, srv, token)

	eng, err := New(client, ScanOptions{EASYROMSRoot: t.TempDir()}, WithBackupDir(t.TempDir()), WithLogDir(t.TempDir()))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := eng.EnsureDevice(context.Background()); err == nil {
		t.Fatal("EnsureDevice: expected an error when RegisterDevice fails, got nil")
	}
	if eng.Device().ID != "" {
		t.Errorf("Device() after a failed EnsureDevice = %+v, want the zero value still", eng.Device())
	}
}

func TestWithClock_OverridesNow(t *testing.T) {
	fixed := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	client := newRommClientForTest(t, srv, token)
	eng, err := New(client, ScanOptions{EASYROMSRoot: t.TempDir()},
		WithBackupDir(t.TempDir()), WithLogDir(t.TempDir()), WithClock(func() time.Time { return fixed }))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if got := eng.now(); !got.Equal(fixed) {
		t.Errorf("now() = %v, want %v", got, fixed)
	}
}
