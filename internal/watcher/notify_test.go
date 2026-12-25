package watcher

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestParseActionInvoked_Sync(t *testing.T) {
	id, action, ok := parseActionInvoked(&dbus.Signal{
		Name: actionInvoked,
		Body: []any{uint32(7), actionSync},
	})
	if !ok || id != 7 || action != actionSync {
		t.Fatalf("got id=%d action=%q ok=%v, want 7/%q/true", id, action, ok, actionSync)
	}
}

func TestParseActionInvoked_Dismiss(t *testing.T) {
	_, action, ok := parseActionInvoked(&dbus.Signal{
		Name: actionInvoked,
		Body: []any{uint32(1), actionDismiss},
	})
	if !ok || action != actionDismiss {
		t.Fatalf("got action=%q ok=%v, want %q/true", action, ok, actionDismiss)
	}
}

func TestParseActionInvoked_WrongSignalOrShape(t *testing.T) {
	cases := []*dbus.Signal{
		nil,
		{Name: notificationGone, Body: []any{uint32(1), actionSync}},
		{Name: actionInvoked, Body: []any{uint32(1)}},
		{Name: actionInvoked, Body: []any{"not-a-uint32", actionSync}},
		{Name: actionInvoked, Body: []any{uint32(1), 42}},
	}
	for i, sig := range cases {
		if _, _, ok := parseActionInvoked(sig); ok {
			t.Errorf("case %d: expected ok=false, got true", i)
		}
	}
}

func TestParseNotificationClosed(t *testing.T) {
	id, ok := parseNotificationClosed(&dbus.Signal{
		Name: notificationGone,
		Body: []any{uint32(3), uint32(2)},
	})
	if !ok || id != 3 {
		t.Fatalf("got id=%d ok=%v, want 3/true", id, ok)
	}

	if _, ok := parseNotificationClosed(&dbus.Signal{Name: actionInvoked}); ok {
		t.Error("expected ok=false for the wrong signal name")
	}
	if _, ok := parseNotificationClosed(nil); ok {
		t.Error("expected ok=false for a nil signal")
	}
}

func TestNotifyArgs_Shape(t *testing.T) {
	args := notifyArgs()
	if len(args) != 8 {
		t.Fatalf("len(args) = %d, want 8 (per org.freedesktop.Notifications.Notify's signature)", len(args))
	}
	actions, ok := args[5].([]string)
	if !ok || len(actions)%2 != 0 {
		t.Fatalf("actions = %#v, want an even-length []string of key/label pairs", args[5])
	}
	if actions[0] != actionDefault || actions[2] != actionSync || actions[4] != actionDismiss {
		t.Fatalf("actions = %v, want default/sync/dismiss keys in order", actions)
	}
}

func TestParseActionInvoked_Default(t *testing.T) {
	id, action, ok := parseActionInvoked(&dbus.Signal{
		Name: actionInvoked,
		Body: []any{uint32(9), actionDefault},
	})
	if !ok || id != 9 || action != actionDefault {
		t.Fatalf("got id=%d action=%q ok=%v, want 9/%q/true", id, action, ok, actionDefault)
	}
}
