package watcher

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

const (
	testDrive        = dbus.ObjectPath("/org/freedesktop/UDisks2/drives/R36S_card")
	testOtherDrive   = dbus.ObjectPath("/org/freedesktop/UDisks2/drives/unrelated_usb")
	testEasyromsPath = dbus.ObjectPath("/org/freedesktop/UDisks2/block_devices/sdb3")
	testBootPath     = dbus.ObjectPath("/org/freedesktop/UDisks2/block_devices/sdb1")
	testRootPath     = dbus.ObjectPath("/org/freedesktop/UDisks2/block_devices/sdb2")
)

func blockEntry(label string, drive dbus.ObjectPath) map[string]map[string]dbus.Variant {
	return map[string]map[string]dbus.Variant{
		udisksBlockIface: {
			udisksPropIdLabel: dbus.MakeVariant(label),
			udisksPropDrive:   dbus.MakeVariant(drive),
		},
	}
}

func TestFindEASYROMSWithSibling_BootAndRootSiblings(t *testing.T) {
	objects := managedObjects{
		testEasyromsPath: blockEntry("EASYROMS", testDrive),
		testBootPath:     blockEntry("BOOT", testDrive),
		testRootPath:     blockEntry("root", testDrive),
	}

	path, drive, ok := findEASYROMSWithSibling(objects)
	if !ok {
		t.Fatal("expected a match")
	}
	if path != testEasyromsPath {
		t.Errorf("path = %v, want %v", path, testEasyromsPath)
	}
	if drive != testDrive {
		t.Errorf("drive = %v, want %v", drive, testDrive)
	}
}

func TestFindEASYROMSWithSibling_OnlyBootSibling(t *testing.T) {
	objects := managedObjects{
		testEasyromsPath: blockEntry("EASYROMS", testDrive),
		testBootPath:     blockEntry("BOOT", testDrive),
	}

	if _, _, ok := findEASYROMSWithSibling(objects); !ok {
		t.Fatal("expected a match with only one sibling present")
	}
}

func TestFindEASYROMSWithSibling_NoEASYROMSDevice(t *testing.T) {
	objects := managedObjects{
		testBootPath: blockEntry("BOOT", testDrive),
		testRootPath: blockEntry("root", testDrive),
	}

	if _, _, ok := findEASYROMSWithSibling(objects); ok {
		t.Fatal("expected no match without an EASYROMS device")
	}
}

func TestFindEASYROMSWithSibling_EASYROMSLabelAlone(t *testing.T) {
	objects := managedObjects{
		testEasyromsPath: blockEntry("EASYROMS", testOtherDrive),
	}

	if _, _, ok := findEASYROMSWithSibling(objects); ok {
		t.Fatal("expected no match for an EASYROMS label with no BOOT/root sibling (e.g. an unrelated USB stick reusing the label)")
	}
}

func TestFindEASYROMSWithSibling_SiblingOnDifferentDrive(t *testing.T) {
	objects := managedObjects{
		testEasyromsPath: blockEntry("EASYROMS", testDrive),
		testBootPath:     blockEntry("BOOT", testOtherDrive),
	}

	if _, _, ok := findEASYROMSWithSibling(objects); ok {
		t.Fatal("expected no match when the BOOT-labeled device is on a different drive")
	}
}

func TestFindEASYROMSWithSibling_IgnoresNonBlockInterfaces(t *testing.T) {
	objects := managedObjects{
		testEasyromsPath: blockEntry("EASYROMS", testDrive),
		testBootPath:     blockEntry("BOOT", testDrive),
		"/org/freedesktop/UDisks2/manager": {
			"org.freedesktop.UDisks2.Manager": {},
		},
	}

	path, _, ok := findEASYROMSWithSibling(objects)
	if !ok || path != testEasyromsPath {
		t.Fatalf("expected the manager object to be ignored, got ok=%v path=%v", ok, path)
	}
}

func TestBlockLabelAndDrive_MissingProperties(t *testing.T) {
	interfaces := map[string]map[string]dbus.Variant{
		udisksBlockIface: {
			udisksPropIdLabel: dbus.MakeVariant("EASYROMS"),
			// Drive missing.
		},
	}
	if _, _, ok := blockLabelAndDrive(interfaces); ok {
		t.Fatal("expected ok=false when Drive is missing")
	}
}

func TestBlockLabelAndDrive_WrongTypes(t *testing.T) {
	interfaces := map[string]map[string]dbus.Variant{
		udisksBlockIface: {
			udisksPropIdLabel: dbus.MakeVariant(42),
			udisksPropDrive:   dbus.MakeVariant("not-a-path"),
		},
	}
	if _, _, ok := blockLabelAndDrive(interfaces); ok {
		t.Fatal("expected ok=false for mistyped properties, not a panic")
	}
}

func TestIsInterfacesAdded(t *testing.T) {
	if isInterfacesAdded(nil) {
		t.Error("nil signal should not be InterfacesAdded")
	}
	if !isInterfacesAdded(&dbus.Signal{Name: interfacesAddedSignal}) {
		t.Error("expected the real signal name to match")
	}
	if isInterfacesAdded(&dbus.Signal{Name: interfacesRemovedSignal}) {
		t.Error("InterfacesRemoved must not match isInterfacesAdded")
	}
}

func TestRemovedObjectPath(t *testing.T) {
	path, ok := removedObjectPath(&dbus.Signal{
		Name: interfacesRemovedSignal,
		Body: []any{testEasyromsPath, []string{udisksBlockIface}},
	})
	if !ok || path != testEasyromsPath {
		t.Fatalf("got path=%v ok=%v, want %v/true", path, ok, testEasyromsPath)
	}

	if _, ok := removedObjectPath(&dbus.Signal{Name: interfacesAddedSignal}); ok {
		t.Error("expected ok=false for a signal with the wrong name")
	}
	if _, ok := removedObjectPath(&dbus.Signal{Name: interfacesRemovedSignal, Body: []any{}}); ok {
		t.Error("expected ok=false for an empty body")
	}
}
