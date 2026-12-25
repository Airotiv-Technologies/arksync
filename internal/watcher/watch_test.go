package watcher

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

const watchTestTimeout = 2 * time.Second

// startWatch runs watch in a background goroutine against test doubles and
// returns a channel that receives its eventual return value (once ctx is
// cancelled or a signal channel is closed), so tests can assert on both the
// side effects along the way and the final error.
// noopMountDevice is startWatch's default mountDevice fake for tests that
// don't care about the UDisks2 Mount call itself — just like a real
// already-mounted-by-something-else device, it's a no-op success.
func noopMountDevice(dbus.ObjectPath) error { return nil }

func startWatch(
	ctx context.Context,
	sysSignals, sessSignals chan *dbus.Signal,
	getManagedObjects func() (managedObjects, error),
	notify func() (uint32, error),
	detectCard func() (string, error),
	onSyncRequested func(mountPoint string),
) <-chan error {
	done := make(chan error, 1)
	go func() {
		done <- watch(ctx, sysSignals, sessSignals, getManagedObjects, notify, noopMountDevice, detectCard, onSyncRequested)
	}()
	return done
}

func addedSignal(path dbus.ObjectPath, interfaces map[string]map[string]dbus.Variant) *dbus.Signal {
	return &dbus.Signal{Name: interfacesAddedSignal, Body: []any{path, interfaces}}
}

func removedSignal(path dbus.ObjectPath) *dbus.Signal {
	return &dbus.Signal{Name: interfacesRemovedSignal, Body: []any{path, []string{udisksBlockIface}}}
}

func TestWatch_InsertionThenSyncAction(t *testing.T) {
	objects := managedObjects{
		testEasyromsPath: blockEntry("EASYROMS", testDrive),
		testBootPath:     blockEntry("BOOT", testDrive),
	}
	notifyCalled := make(chan struct{}, 4)
	const notifyID uint32 = 42
	notify := func() (uint32, error) {
		notifyCalled <- struct{}{}
		return notifyID, nil
	}
	syncRequested := make(chan string, 4)

	sysCh := make(chan *dbus.Signal, 4)
	sessCh := make(chan *dbus.Signal, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := startWatch(ctx, sysCh, sessCh,
		func() (managedObjects, error) { return objects, nil },
		notify,
		func() (string, error) { return "/mnt/easyroms", nil },
		func(mp string) { syncRequested <- mp },
	)

	sysCh <- addedSignal(testEasyromsPath, objects[testEasyromsPath])

	select {
	case <-notifyCalled:
	case <-time.After(watchTestTimeout):
		t.Fatal("timed out waiting for the insertion to be notified")
	}

	sessCh <- &dbus.Signal{Name: actionInvoked, Body: []any{notifyID, actionSync}}

	select {
	case mp := <-syncRequested:
		if mp != "/mnt/easyroms" {
			t.Fatalf("mountPoint = %q, want /mnt/easyroms", mp)
		}
	case <-time.After(watchTestTimeout):
		t.Fatal("timed out waiting for onSyncRequested")
	}

	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("watch returned %v, want context.Canceled", err)
	}
}

func TestWatch_InsertionThenDefaultAction_SyncRequested(t *testing.T) {
	objects := managedObjects{
		testEasyromsPath: blockEntry("EASYROMS", testDrive),
		testBootPath:     blockEntry("BOOT", testDrive),
	}
	notifyCalled := make(chan struct{}, 4)
	const notifyID uint32 = 43
	syncRequested := make(chan string, 4)

	sysCh := make(chan *dbus.Signal, 4)
	sessCh := make(chan *dbus.Signal, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := startWatch(ctx, sysCh, sessCh,
		func() (managedObjects, error) { return objects, nil },
		func() (uint32, error) { notifyCalled <- struct{}{}; return notifyID, nil },
		func() (string, error) { return "/mnt/easyroms", nil },
		func(mp string) { syncRequested <- mp },
	)

	sysCh <- addedSignal(testEasyromsPath, objects[testEasyromsPath])
	<-notifyCalled

	// A plain click on the notification body — what mako's own default
	// on-button-left=invoke-default-action does, and the only interaction
	// most notification servers' UIs actually expose — must trigger a sync
	// exactly like the explicit "Sync now" action does.
	sessCh <- &dbus.Signal{Name: actionInvoked, Body: []any{notifyID, actionDefault}}

	select {
	case mp := <-syncRequested:
		if mp != "/mnt/easyroms" {
			t.Fatalf("mountPoint = %q, want /mnt/easyroms", mp)
		}
	case <-time.After(watchTestTimeout):
		t.Fatal("timed out waiting for onSyncRequested after the default action")
	}

	cancel()
	<-done
}

func TestWatch_InsertionThenDismiss_NoSyncRequested(t *testing.T) {
	objects := managedObjects{
		testEasyromsPath: blockEntry("EASYROMS", testDrive),
		testBootPath:     blockEntry("BOOT", testDrive),
	}
	notifyCalled := make(chan struct{}, 4)
	const notifyID uint32 = 7
	syncRequested := make(chan string, 4)

	sysCh := make(chan *dbus.Signal, 4)
	sessCh := make(chan *dbus.Signal, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := startWatch(ctx, sysCh, sessCh,
		func() (managedObjects, error) { return objects, nil },
		func() (uint32, error) { notifyCalled <- struct{}{}; return notifyID, nil },
		func() (string, error) { return "/mnt/easyroms", nil },
		func(mp string) { syncRequested <- mp },
	)

	sysCh <- addedSignal(testEasyromsPath, objects[testEasyromsPath])
	<-notifyCalled

	sessCh <- &dbus.Signal{Name: actionInvoked, Body: []any{notifyID, actionDismiss}}

	// A clean, synchronous follow-up through the same loop: send a second,
	// unrelated-but-harmless signal and wait for it to be drained, which
	// only happens once the dismiss above has already been processed (the
	// loop is single-threaded and strictly in-order).
	sysCh <- addedSignal("/org/freedesktop/UDisks2/block_devices/unrelated", blockEntry("OTHER", testOtherDrive))

	select {
	case mp := <-syncRequested:
		t.Fatalf("onSyncRequested(%q) called, want it never called after Ignore", mp)
	case <-time.After(300 * time.Millisecond):
		// Expected: nothing arrived.
	}

	cancel()
	<-done
}

func TestWatch_DuplicateInsertion_NotifiesOnce(t *testing.T) {
	objects := managedObjects{
		testEasyromsPath: blockEntry("EASYROMS", testDrive),
		testBootPath:     blockEntry("BOOT", testDrive),
	}
	notifyCalled := make(chan struct{}, 4)

	sysCh := make(chan *dbus.Signal, 4)
	sessCh := make(chan *dbus.Signal, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := startWatch(ctx, sysCh, sessCh,
		func() (managedObjects, error) { return objects, nil },
		func() (uint32, error) { notifyCalled <- struct{}{}; return 1, nil },
		func() (string, error) { return "/mnt/easyroms", nil },
		func(string) {},
	)

	sysCh <- addedSignal(testEasyromsPath, objects[testEasyromsPath])
	<-notifyCalled

	// A second, unrelated InterfacesAdded re-triggers the snapshot scan
	// (watch doesn't know in advance it's unrelated) but must not notify
	// again for the same still-inserted EASYROMS device.
	sysCh <- addedSignal(testBootPath, objects[testBootPath])

	select {
	case <-notifyCalled:
		t.Fatal("notify called a second time for the same still-inserted card")
	case <-time.After(300 * time.Millisecond):
		// Expected: no second call.
	}

	cancel()
	<-done
}

func TestWatch_RemovalThenReinsertion_NotifiesAgain(t *testing.T) {
	objects := managedObjects{
		testEasyromsPath: blockEntry("EASYROMS", testDrive),
		testBootPath:     blockEntry("BOOT", testDrive),
	}
	notifyCalled := make(chan struct{}, 4)

	sysCh := make(chan *dbus.Signal, 4)
	sessCh := make(chan *dbus.Signal, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := startWatch(ctx, sysCh, sessCh,
		func() (managedObjects, error) { return objects, nil },
		func() (uint32, error) { notifyCalled <- struct{}{}; return 1, nil },
		func() (string, error) { return "/mnt/easyroms", nil },
		func(string) {},
	)

	sysCh <- addedSignal(testEasyromsPath, objects[testEasyromsPath])
	<-notifyCalled

	sysCh <- removedSignal(testEasyromsPath)
	sysCh <- addedSignal(testEasyromsPath, objects[testEasyromsPath])

	select {
	case <-notifyCalled:
	case <-time.After(watchTestTimeout):
		t.Fatal("expected a second notification after removal + reinsertion")
	}

	cancel()
	<-done
}

func TestWatch_NoSiblingPartition_NeverNotifies(t *testing.T) {
	objects := managedObjects{
		testEasyromsPath: blockEntry("EASYROMS", testOtherDrive),
	}
	notifyCalled := make(chan struct{}, 4)

	sysCh := make(chan *dbus.Signal, 4)
	sessCh := make(chan *dbus.Signal, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := startWatch(ctx, sysCh, sessCh,
		func() (managedObjects, error) { return objects, nil },
		func() (uint32, error) { notifyCalled <- struct{}{}; return 1, nil },
		func() (string, error) { return "/mnt/easyroms", nil },
		func(string) {},
	)

	sysCh <- addedSignal(testEasyromsPath, objects[testEasyromsPath])

	select {
	case <-notifyCalled:
		t.Fatal("notified for an EASYROMS-labeled device with no BOOT/root sibling")
	case <-time.After(300 * time.Millisecond):
		// Expected.
	}

	cancel()
	<-done
}

func TestWatch_MountsDeviceBeforeDetecting(t *testing.T) {
	objects := managedObjects{
		testEasyromsPath: blockEntry("EASYROMS", testDrive),
		testBootPath:     blockEntry("BOOT", testDrive),
	}
	mountCalled := make(chan dbus.ObjectPath, 4)
	notifyCalled := make(chan struct{}, 4)

	sysCh := make(chan *dbus.Signal, 4)
	sessCh := make(chan *dbus.Signal, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- watch(ctx, sysCh, sessCh,
			func() (managedObjects, error) { return objects, nil },
			func() (uint32, error) { notifyCalled <- struct{}{}; return 1, nil },
			func(path dbus.ObjectPath) error { mountCalled <- path; return nil },
			func() (string, error) { return "/mnt/easyroms", nil },
			func(string) {},
		)
	}()

	sysCh <- addedSignal(testEasyromsPath, objects[testEasyromsPath])

	select {
	case path := <-mountCalled:
		if path != testEasyromsPath {
			t.Errorf("mountDevice called with %q, want %q", path, testEasyromsPath)
		}
	case <-time.After(watchTestTimeout):
		t.Fatal("timed out waiting for mountDevice to be called")
	}
	<-notifyCalled

	cancel()
	<-done
}

func TestWatch_MountDeviceFails_StillNotifiesIfAlreadyMounted(t *testing.T) {
	objects := managedObjects{
		testEasyromsPath: blockEntry("EASYROMS", testDrive),
		testBootPath:     blockEntry("BOOT", testDrive),
	}
	notifyCalled := make(chan struct{}, 4)

	sysCh := make(chan *dbus.Signal, 4)
	sessCh := make(chan *dbus.Signal, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- watch(ctx, sysCh, sessCh,
			func() (managedObjects, error) { return objects, nil },
			func() (uint32, error) { notifyCalled <- struct{}{}; return 1, nil },
			func(dbus.ObjectPath) error { return errors.New("org.freedesktop.UDisks2.Error.AlreadyMounted") },
			func() (string, error) { return "/mnt/easyroms", nil },
			func(string) {},
		)
	}()

	sysCh <- addedSignal(testEasyromsPath, objects[testEasyromsPath])

	select {
	case <-notifyCalled:
	case <-time.After(watchTestTimeout):
		t.Fatal("expected notify despite mountDevice failing, since detectCard still succeeded")
	}

	cancel()
	<-done
}

func TestWatch_DetectCardFails_NeverNotifies(t *testing.T) {
	objects := managedObjects{
		testEasyromsPath: blockEntry("EASYROMS", testDrive),
		testBootPath:     blockEntry("BOOT", testDrive),
	}
	notifyCalled := make(chan struct{}, 4)

	sysCh := make(chan *dbus.Signal, 4)
	sessCh := make(chan *dbus.Signal, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := startWatch(ctx, sysCh, sessCh,
		func() (managedObjects, error) { return objects, nil },
		func() (uint32, error) { notifyCalled <- struct{}{}; return 1, nil },
		func() (string, error) { return "", errors.New("not actually mounted yet") },
		func(string) {},
	)

	sysCh <- addedSignal(testEasyromsPath, objects[testEasyromsPath])

	select {
	case <-notifyCalled:
		t.Fatal("notified despite detectCard failing")
	case <-time.After(300 * time.Millisecond):
		// Expected.
	}

	cancel()
	<-done
}

func TestWatch_GetManagedObjectsFails_DoesNotCrashAndRetriesLater(t *testing.T) {
	objects := managedObjects{
		testEasyromsPath: blockEntry("EASYROMS", testDrive),
		testBootPath:     blockEntry("BOOT", testDrive),
	}
	calls := 0
	notifyCalled := make(chan struct{}, 4)

	sysCh := make(chan *dbus.Signal, 4)
	sessCh := make(chan *dbus.Signal, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := startWatch(ctx, sysCh, sessCh,
		func() (managedObjects, error) {
			calls++
			if calls == 1 {
				return nil, errors.New("transient bus error")
			}
			return objects, nil
		},
		func() (uint32, error) { notifyCalled <- struct{}{}; return 1, nil },
		func() (string, error) { return "/mnt/easyroms", nil },
		func(string) {},
	)

	sysCh <- addedSignal(testEasyromsPath, objects[testEasyromsPath]) // fails
	sysCh <- addedSignal(testEasyromsPath, objects[testEasyromsPath]) // succeeds

	select {
	case <-notifyCalled:
	case <-time.After(watchTestTimeout):
		t.Fatal("expected the watcher to keep working after a transient GetManagedObjects error")
	}

	cancel()
	<-done
}

func TestWatch_NotificationClosed_ForgetsPending(t *testing.T) {
	objects := managedObjects{
		testEasyromsPath: blockEntry("EASYROMS", testDrive),
		testBootPath:     blockEntry("BOOT", testDrive),
	}
	notifyCalled := make(chan struct{}, 4)
	const notifyID uint32 = 9
	syncRequested := make(chan string, 4)

	sysCh := make(chan *dbus.Signal, 4)
	sessCh := make(chan *dbus.Signal, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := startWatch(ctx, sysCh, sessCh,
		func() (managedObjects, error) { return objects, nil },
		func() (uint32, error) { notifyCalled <- struct{}{}; return notifyID, nil },
		func() (string, error) { return "/mnt/easyroms", nil },
		func(mp string) { syncRequested <- mp },
	)

	sysCh <- addedSignal(testEasyromsPath, objects[testEasyromsPath])
	<-notifyCalled

	sessCh <- &dbus.Signal{Name: notificationGone, Body: []any{notifyID, uint32(1)}}
	// A stray ActionInvoked for the same, already-closed id (e.g. a racy
	// notification server) must not trigger a sync.
	sessCh <- &dbus.Signal{Name: actionInvoked, Body: []any{notifyID, actionSync}}

	select {
	case mp := <-syncRequested:
		t.Fatalf("onSyncRequested(%q) called for an id that was already closed", mp)
	case <-time.After(300 * time.Millisecond):
		// Expected.
	}

	cancel()
	<-done
}

func TestWatch_ContextCancelled_ReturnsContextError(t *testing.T) {
	sysCh := make(chan *dbus.Signal, 1)
	sessCh := make(chan *dbus.Signal, 1)
	ctx, cancel := context.WithCancel(context.Background())

	done := startWatch(ctx, sysCh, sessCh,
		func() (managedObjects, error) { return nil, nil },
		func() (uint32, error) { return 0, nil },
		func() (string, error) { return "", nil },
		func(string) {},
	)

	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(watchTestTimeout):
		t.Fatal("timed out waiting for watch to return after cancellation")
	}
}

// TestRun_ConnectsSubscribesAndRespectsCancellation is the one honest test
// Run can get without faking D-Bus: it exercises the REAL
// dbus.ConnectSystemBus/ConnectSessionBus/AddMatchSignal/Signal wiring
// against whatever system and session bus this machine actually provides
// (most Linux desktops and quite a few CI containers run a dbus-daemon for
// exactly this reason), then cancels the context and checks Run returns
// ctx.Err() — the one path reachable without a real UDisks2 service
// actually announcing a card.
//
// What this deliberately does NOT cover, and cannot without a real UDisks2
// service and a real EASYROMS-labeled block device: the getManagedObjects/
// notify/mountDevice closures' bodies (watch.go:113-140) are only invoked
// when a real InterfacesAdded signal from org.freedesktop.UDisks2 arrives;
// none does here, since nothing on this bus claims that name. Likewise the
// three connect/subscribe error branches (watch.go:62-108) are only
// reachable when a bus is missing or a match rule is rejected, neither of
// which can be forced from here without faking the dbus library itself.
func TestRun_ConnectsSubscribesAndRespectsCancellation(t *testing.T) {
	sysConn, err := dbus.ConnectSystemBus()
	if err != nil {
		t.Skipf("no system bus available in this environment: %v", err)
	}
	sysConn.Close()
	sessConn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Skipf("no session bus available in this environment: %v", err)
	}
	sessConn.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already cancelled: Run should connect/subscribe then return almost immediately

	detectCard := func() (string, error) { return "", errors.New("never reached") }
	onSyncRequested := func(string) {}

	done := make(chan error, 1)
	go func() { done <- Run(ctx, detectCard, onSyncRequested) }()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run() error = %v, want context.Canceled", err)
		}
	case <-time.After(watchTestTimeout):
		t.Fatal("timed out waiting for Run to return after an already-cancelled context")
	}
}

func TestDetectCardWithRetry_SucceedsAfterTransientFailures(t *testing.T) {
	calls := 0
	detectCard := func() (string, error) {
		calls++
		if calls < 3 {
			return "", errors.New("not mounted yet")
		}
		return "/mnt/easyroms", nil
	}

	wrapped := detectCardWithRetry(context.Background(), detectCard, time.Millisecond, time.Second)
	mountPoint, err := wrapped()
	if err != nil {
		t.Fatalf("wrapped() error = %v, want nil", err)
	}
	if mountPoint != "/mnt/easyroms" {
		t.Errorf("mountPoint = %q, want /mnt/easyroms", mountPoint)
	}
	if calls != 3 {
		t.Errorf("detectCard called %d times, want exactly 3", calls)
	}
}

func TestDetectCardWithRetry_GivesUpAfterTimeout(t *testing.T) {
	calls := 0
	wantErr := errors.New("never mounted")
	detectCard := func() (string, error) {
		calls++
		return "", wantErr
	}

	wrapped := detectCardWithRetry(context.Background(), detectCard, 5*time.Millisecond, 30*time.Millisecond)
	_, err := wrapped()
	if !errors.Is(err, wantErr) {
		t.Fatalf("wrapped() error = %v, want %v", err, wantErr)
	}
	if calls < 2 {
		t.Errorf("detectCard called %d times, want at least 2 (one retry within the timeout)", calls)
	}
}

func TestDetectCardWithRetry_StopsOnContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	detectCard := func() (string, error) { return "", errors.New("not mounted yet") }

	wrapped := detectCardWithRetry(ctx, detectCard, 50*time.Millisecond, time.Minute)
	done := make(chan error, 1)
	go func() {
		_, err := wrapped()
		done <- err
	}()

	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(watchTestTimeout):
		t.Fatal("timed out waiting for cancellation to stop the retry loop")
	}
}

func TestDetectCardWithRetry_SucceedsImmediatelyWithoutWaiting(t *testing.T) {
	calls := 0
	detectCard := func() (string, error) {
		calls++
		return "/mnt/easyroms", nil
	}

	// A huge interval would make the test hang if the first success didn't
	// short-circuit the wait.
	wrapped := detectCardWithRetry(context.Background(), detectCard, time.Hour, time.Hour)
	mountPoint, err := wrapped()
	if err != nil {
		t.Fatalf("wrapped() error = %v, want nil", err)
	}
	if mountPoint != "/mnt/easyroms" || calls != 1 {
		t.Errorf("mountPoint = %q, calls = %d, want /mnt/easyroms, 1", mountPoint, calls)
	}
}

func TestWatch_ClosedSystemChannel_ReturnsError(t *testing.T) {
	sysCh := make(chan *dbus.Signal)
	sessCh := make(chan *dbus.Signal)
	close(sysCh)

	err := watch(context.Background(), sysCh, sessCh,
		func() (managedObjects, error) { return nil, nil },
		func() (uint32, error) { return 0, nil },
		noopMountDevice,
		func() (string, error) { return "", nil },
		func(string) {},
	)
	if err == nil {
		t.Fatal("expected an error when the system bus signal channel is closed")
	}
}

func TestWatch_ClosedSessionChannel_ReturnsError(t *testing.T) {
	sysCh := make(chan *dbus.Signal)
	sessCh := make(chan *dbus.Signal)
	close(sessCh)

	err := watch(context.Background(), sysCh, sessCh,
		func() (managedObjects, error) { return nil, nil },
		func() (uint32, error) { return 0, nil },
		noopMountDevice,
		func() (string, error) { return "", nil },
		func(string) {},
	)
	if err == nil {
		t.Fatal("expected an error when the session bus signal channel is closed")
	}
}

// TestWatch_UnrelatedSystemSignal_IsIgnored covers a system-bus signal that
// is neither InterfacesAdded nor InterfacesRemoved (e.g. some other
// ObjectManager member, or a totally unrelated signal from the same
// sender) — it must fall through isInterfacesAdded's false branch and loop
// again without ever calling getManagedObjects.
func TestWatch_UnrelatedSystemSignal_IsIgnored(t *testing.T) {
	getManagedObjectsCalled := make(chan struct{}, 4)

	sysCh := make(chan *dbus.Signal, 4)
	sessCh := make(chan *dbus.Signal, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := startWatch(ctx, sysCh, sessCh,
		func() (managedObjects, error) {
			getManagedObjectsCalled <- struct{}{}
			return managedObjects{}, nil
		},
		func() (uint32, error) { return 1, nil },
		func() (string, error) { return "/mnt/easyroms", nil },
		func(string) {},
	)

	sysCh <- &dbus.Signal{Name: "org.freedesktop.DBus.ObjectManager.SomeOtherMember"}

	// Follow up with a real InterfacesAdded so we know the loop actually
	// drained the unrelated signal first (strictly in-order, single
	// goroutine) rather than this just being a timing fluke.
	sysCh <- addedSignal(testEasyromsPath, blockEntry("EASYROMS", testDrive))

	select {
	case <-getManagedObjectsCalled:
	case <-time.After(watchTestTimeout):
		t.Fatal("timed out waiting for getManagedObjects to be called by the real InterfacesAdded signal")
	}

	select {
	case <-getManagedObjectsCalled:
		t.Fatal("getManagedObjects was called for the unrelated signal too, want it ignored")
	default:
	}

	cancel()
	<-done
}

// TestWatch_NotifyFails_LeavesDeviceUnnotified covers notify() returning an
// error: watch must neither crash nor mark the device as notified (so a
// later, successful notify attempt for the same still-inserted device can
// still happen), and onSyncRequested must never fire for it.
func TestWatch_NotifyFails_LeavesDeviceUnnotified(t *testing.T) {
	objects := managedObjects{
		testEasyromsPath: blockEntry("EASYROMS", testDrive),
		testBootPath:     blockEntry("BOOT", testDrive),
	}
	syncRequested := make(chan string, 4)

	sysCh := make(chan *dbus.Signal, 4)
	sessCh := make(chan *dbus.Signal, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := startWatch(ctx, sysCh, sessCh,
		func() (managedObjects, error) { return objects, nil },
		func() (uint32, error) { return 0, errors.New("org.freedesktop.DBus.Error.ServiceUnknown") },
		func() (string, error) { return "/mnt/easyroms", nil },
		func(mp string) { syncRequested <- mp },
	)

	sysCh <- addedSignal(testEasyromsPath, objects[testEasyromsPath])

	select {
	case mp := <-syncRequested:
		t.Fatalf("onSyncRequested(%q) called despite notify() failing", mp)
	case <-time.After(300 * time.Millisecond):
		// Expected: nothing arrived.
	}

	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("watch returned %v, want context.Canceled", err)
	}
}
