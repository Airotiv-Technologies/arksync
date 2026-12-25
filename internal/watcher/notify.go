package watcher

import "github.com/godbus/dbus/v5"

// org.freedesktop.Notifications (the desktop notification spec every major
// Linux desktop implements) bus names/paths/interfaces, plus the two
// actions VIG01.2 offers on the insertion notification.
const (
	notifyBusName    = "org.freedesktop.Notifications"
	notifyObjPath    = dbus.ObjectPath("/org/freedesktop/Notifications")
	notifyIface      = "org.freedesktop.Notifications"
	notifyMethod     = notifyIface + ".Notify"
	actionInvoked    = notifyIface + ".ActionInvoked"
	notificationGone = notifyIface + ".NotificationClosed"

	// actionSync/actionDismiss are the action keys passed to Notify and
	// matched back out of ActionInvoked. The notification spec pairs each
	// key with a human-readable label; the label is what the user actually
	// sees on the notification's buttons.
	actionSync    = "sync"
	actionDismiss = "dismiss"

	// actionDefault is the notification spec's reserved action id for
	// whatever a plain click on the notification body does — most desktops
	// invoke it that way (and some notification servers, e.g. mako's
	// default on-button-left=invoke-default-action, only ever invoke an
	// action literally named "default", nothing else, no matter what other
	// actions exist). Without this, the only way to trigger "sync" is to
	// land a click precisely on the "Sync now" button/label some servers
	// render separately — on servers that don't render one, nothing the
	// user clicks ever does anything. Treated identically to actionSync by
	// whatever reads the ActionInvoked signal (see watch.go).
	actionDefault = "default"

	notifySummary = "EASYROMS card detected"
	notifyBody    = "Sync this R36S card with your RomM server now?"
	notifyAppName = "arksync"
	notifyIcon    = "drive-removable-media"

	// notifyExpireNever (0, per the spec) keeps the notification on screen
	// until the user acts on it or the notification server's own UI lets
	// them dismiss it — never auto-expiring, since "the user wasn't looking
	// when it appeared" is exactly the case VIG01 exists for in the first
	// place.
	notifyExpireNever int32 = 0

	// notifyReplacesNone (0, per the spec) means "this is a new
	// notification," not a replacement of an earlier one.
	notifyReplacesNone uint32 = 0
)

// notifyActions is the flat [key1, label1, key2, label2, ...] array the
// Notify method expects. actionDefault is listed first, matching the
// convention well-behaved notification servers already follow for a
// "default" entry: it's what a plain click invokes, not rendered as its own
// separate button the way actionSync/actionDismiss's labels are.
var notifyActions = []string{
	actionDefault, "Sync now",
	actionSync, "Sync now",
	actionDismiss, "Ignore",
}

// notifyArgs returns the exact argument list for a Notify call, so both the
// real implementation (service.go's dbus wiring) and any future caller build
// it identically.
func notifyArgs() []any {
	return []any{
		notifyAppName,
		notifyReplacesNone,
		notifyIcon,
		notifySummary,
		notifyBody,
		notifyActions,
		map[string]dbus.Variant{},
		notifyExpireNever,
	}
}

// parseActionInvoked extracts the notification id and chosen action key
// from an ActionInvoked signal. ok is false for anything else, or a
// malformed signal body — this is untrusted bus data, same caution as
// udisks.go's blockLabelAndDrive.
func parseActionInvoked(sig *dbus.Signal) (id uint32, action string, ok bool) {
	if sig == nil || sig.Name != actionInvoked || len(sig.Body) < 2 {
		return 0, "", false
	}
	id, idOK := sig.Body[0].(uint32)
	action, actionOK := sig.Body[1].(string)
	if !idOK || !actionOK {
		return 0, "", false
	}
	return id, action, true
}

// parseNotificationClosed extracts the notification id from a
// NotificationClosed signal (sent whether the user dismissed it, it timed
// out, or the server closed it for any other reason — watch.go treats all
// of those the same way: forget the pending notification, do nothing).
func parseNotificationClosed(sig *dbus.Signal) (id uint32, ok bool) {
	if sig == nil || sig.Name != notificationGone || len(sig.Body) < 1 {
		return 0, false
	}
	id, ok = sig.Body[0].(uint32)
	return id, ok
}
