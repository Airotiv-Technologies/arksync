package watcher

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/godbus/dbus/v5"
)

// detectCardRetryInterval/detectCardRetryTimeout bound how long
// detectCardWithRetry keeps retrying a failing detectCard before giving up.
// Insertion and automount are two independent events (UDisks2 announces the
// device the instant udev sees it; actually mounting it is whatever the
// desktop's own automount daemon does, at its own pace, or not at all) — this
// window exists so watch doesn't lose that race on every single insertion,
// on every desktop, even ones that do mount automatically.
const (
	detectCardRetryInterval = 500 * time.Millisecond
	detectCardRetryTimeout  = 10 * time.Second
)

// detectCardWithRetry wraps detectCard so a single call retries internally —
// every detectCardRetryInterval — until it succeeds or detectCardRetryTimeout
// elapses (or ctx is cancelled), instead of giving up after one attempt. This
// keeps watch's own single-call-per-insertion logic unchanged; only how long
// that one call is willing to wait moves.
func detectCardWithRetry(ctx context.Context, detectCard func() (string, error), interval, timeout time.Duration) func() (string, error) {
	return func() (string, error) {
		deadline := time.Now().Add(timeout)
		for {
			mountPoint, err := detectCard()
			if err == nil {
				return mountPoint, nil
			}
			if !time.Now().Before(deadline) {
				return "", err
			}
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(interval):
			}
		}
	}
}

// Run connects to the system bus (for UDisks2) and the session bus (for
// desktop notifications), subscribes to exactly the signals watch needs,
// and drives it until ctx is cancelled or a bus connection is lost.
//
// detectCard resolves the EASYROMS card's actual mount point once an
// insertion is confirmed — callers pass their own (cmd/arksync's
// DetectCard), so this package never re-derives a mount point from
// /proc/mounts itself; UDisks2 only tells it a drive was inserted, not
// where arksync should actually look for saves/games.
//
// onSyncRequested is invoked, with that mount point, exactly when the user
// picks "Sync now" on the notification — never for "Ignore," a timeout, or
// the notification being dismissed any other way.
func Run(ctx context.Context, detectCard func() (string, error), onSyncRequested func(mountPoint string)) error {
	sysConn, err := dbus.ConnectSystemBus()
	if err != nil {
		return fmt.Errorf("watcher: connecting to the system bus (needed for UDisks2): %w", err)
	}
	defer sysConn.Close()

	sessConn, err := dbus.ConnectSessionBus()
	if err != nil {
		return fmt.Errorf("watcher: connecting to the session bus (needed for desktop notifications): %w", err)
	}
	defer sessConn.Close()

	// WithMatchSender restricts delivery to UDisks2's own well-known name —
	// the system bus is shared with every other service on the machine, and
	// nothing should treat an ObjectManager signal from some unrelated
	// sender as a card insertion.
	if err := sysConn.AddMatchSignal(
		dbus.WithMatchInterface(objectManagerIface),
		dbus.WithMatchMember(interfacesAddedMember),
		dbus.WithMatchSender(udisksBusName),
	); err != nil {
		return fmt.Errorf("watcher: subscribing to UDisks2 InterfacesAdded: %w", err)
	}
	if err := sysConn.AddMatchSignal(
		dbus.WithMatchInterface(objectManagerIface),
		dbus.WithMatchMember(interfacesRemovedMember),
		dbus.WithMatchSender(udisksBusName),
	); err != nil {
		return fmt.Errorf("watcher: subscribing to UDisks2 InterfacesRemoved: %w", err)
	}
	sysSignals := make(chan *dbus.Signal, 16)
	sysConn.Signal(sysSignals)
	defer sysConn.RemoveSignal(sysSignals)

	// WithMatchSender here mirrors the UDisks2 subscriptions above: the
	// session bus is shared by every process running as this OS user, so
	// without it, any local process could emit a forged ActionInvoked
	// signal and trigger a sync as if the user had clicked "Sync now" (see
	// docs-work/SEC02-REPORT.md finding #2). The bus daemon resolves
	// notifyBusName to whichever connection currently owns it and matches
	// every signal's real sender against that, the same mechanism already
	// relied on for udisksBusName.
	if err := sessConn.AddMatchSignal(
		dbus.WithMatchInterface(notifyIface),
		dbus.WithMatchMember("ActionInvoked"),
		dbus.WithMatchSender(notifyBusName),
	); err != nil {
		return fmt.Errorf("watcher: subscribing to notification ActionInvoked: %w", err)
	}
	if err := sessConn.AddMatchSignal(
		dbus.WithMatchInterface(notifyIface),
		dbus.WithMatchMember("NotificationClosed"),
		dbus.WithMatchSender(notifyBusName),
	); err != nil {
		return fmt.Errorf("watcher: subscribing to notification NotificationClosed: %w", err)
	}
	sessSignals := make(chan *dbus.Signal, 16)
	sessConn.Signal(sessSignals)
	defer sessConn.RemoveSignal(sessSignals)

	getManagedObjects := func() (managedObjects, error) {
		var objects managedObjects
		call := sysConn.Object(udisksBusName, udisksRootPath).Call(getManagedObjectsMethod, 0)
		if call.Err != nil {
			return nil, call.Err
		}
		if err := call.Store(&objects); err != nil {
			return nil, err
		}
		return objects, nil
	}

	notify := func() (uint32, error) {
		var id uint32
		call := sessConn.Object(notifyBusName, notifyObjPath).Call(notifyMethod, 0, notifyArgs()...)
		if call.Err != nil {
			return 0, call.Err
		}
		if err := call.Store(&id); err != nil {
			return 0, err
		}
		return id, nil
	}

	mountDevice := func(path dbus.ObjectPath) error {
		call := sysConn.Object(udisksBusName, path).Call(mountMethod, 0, map[string]dbus.Variant{})
		return call.Err
	}

	return watch(ctx, sysSignals, sessSignals, getManagedObjects, notify, mountDevice,
		detectCardWithRetry(ctx, detectCard, detectCardRetryInterval, detectCardRetryTimeout),
		onSyncRequested)
}

// watch is Run's testable core: every D-Bus interaction is injected as a
// plain function or channel, so tests drive the whole
// detect-notify-act/ignore flow with synthetic signals and fakes instead of
// a real system/session bus.
func watch(
	ctx context.Context,
	sysSignals <-chan *dbus.Signal,
	sessSignals <-chan *dbus.Signal,
	getManagedObjects func() (managedObjects, error),
	notify func() (uint32, error),
	mountDevice func(path dbus.ObjectPath) error,
	detectCard func() (string, error),
	onSyncRequested func(mountPoint string),
) error {
	// notified tracks which EASYROMS block devices have already produced a
	// notification, so re-scanning the snapshot on every unrelated
	// InterfacesAdded (a USB mouse, another drive, anything) doesn't spam
	// the user with duplicate notifications for the same still-inserted
	// card. Cleared on InterfacesRemoved so a real reinsertion notifies
	// again.
	notified := make(map[dbus.ObjectPath]bool)

	// pending maps a notification id to the mount point it was raised for,
	// until the user acts on it (or it's closed/dismissed/expires).
	pending := make(map[uint32]string)

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()

		case sig, ok := <-sysSignals:
			if !ok {
				return errors.New("watcher: system bus signal channel closed")
			}
			if removedPath, removed := removedObjectPath(sig); removed {
				delete(notified, removedPath)
				continue
			}
			if !isInterfacesAdded(sig) {
				continue
			}
			objects, err := getManagedObjects()
			if err != nil {
				// A transient bus hiccup must never bring the whole watcher
				// down — the next insertion-related signal retries.
				continue
			}
			blockPath, _, found := findEASYROMSWithSibling(objects)
			if !found || notified[blockPath] {
				continue
			}
			// Best-effort: don't depend on the desktop having its own
			// automount daemon (many window-manager-only setups have none
			// at all). An error here is expected and fine — "already
			// mounted" (by this call racing someone else's automount) is
			// the most common one — detectCard below is still the real
			// arbiter of whether a usable mount exists.
			_ = mountDevice(blockPath)
			mountPoint, err := detectCard()
			if err != nil {
				// Not actually mountable/readable by arksync's own
				// criteria yet (see cmd/arksync.DetectCard) — stay quiet
				// rather than notifying about a card it can't sync.
				continue
			}
			id, err := notify()
			if err != nil {
				continue
			}
			notified[blockPath] = true
			pending[id] = mountPoint

		case sig, ok := <-sessSignals:
			if !ok {
				return errors.New("watcher: session bus signal channel closed")
			}
			if id, action, isAction := parseActionInvoked(sig); isAction {
				mountPoint, known := pending[id]
				delete(pending, id)
				// actionDefault (a plain click on the notification body,
				// which is the only interaction most notification servers'
				// UIs actually expose) is treated identically to the
				// explicit "Sync now" button.
				if known && (action == actionSync || action == actionDefault) {
					onSyncRequested(mountPoint)
				}
				continue
			}
			if id, closed := parseNotificationClosed(sig); closed {
				delete(pending, id)
			}
		}
	}
}
