package watcher

import "github.com/godbus/dbus/v5"

// UDisks2 bus names/paths/interfaces this package talks to. Kept as
// constants rather than magic strings sprinkled through watch.go/service.go
// so the exact D-Bus surface this package depends on is visible in one
// place.
const (
	udisksBusName         = "org.freedesktop.UDisks2"
	udisksRootPath        = dbus.ObjectPath("/org/freedesktop/UDisks2")
	udisksBlockIface      = "org.freedesktop.UDisks2.Block"
	udisksFilesystemIface = "org.freedesktop.UDisks2.Filesystem"
	mountMethod           = udisksFilesystemIface + ".Mount"

	objectManagerIface      = "org.freedesktop.DBus.ObjectManager"
	interfacesAddedMember   = "InterfacesAdded"
	interfacesRemovedMember = "InterfacesRemoved"
	interfacesAddedSignal   = objectManagerIface + "." + interfacesAddedMember
	interfacesRemovedSignal = objectManagerIface + "." + interfacesRemovedMember
	getManagedObjectsMethod = objectManagerIface + ".GetManagedObjects"

	udisksPropIdLabel = "IdLabel"
	udisksPropDrive   = "Drive"

	easyromsLabel = "EASYROMS"
)

// arkosSiblingLabels are the ArkOS partition labels that must appear
// alongside EASYROMS on the same physical drive before this package treats
// an insertion as "the R36S card" (per docs-work/ARKOS-SD-CARD-NOTES.md:
// mmcblk0p1 "BOOT", mmcblk0p2 "root", mmcblk0p3 "EASYROMS"). This is the
// filter the brief calls for ("para não disparar com qualquer pen/cartão
// qualquer") — a label match on EASYROMS alone isn't enough, since nothing
// stops an unrelated USB stick from reusing that label.
var arkosSiblingLabels = map[string]bool{
	"BOOT": true,
	"root": true,
}

// managedObjects is the decoded shape of UDisks2's
// ObjectManager.GetManagedObjects reply: object path -> interface name ->
// property name -> value.
type managedObjects = map[dbus.ObjectPath]map[string]map[string]dbus.Variant

// blockLabelAndDrive extracts a block device's IdLabel and Drive properties
// from one entry of a managedObjects map (or a single InterfacesAdded
// signal's interface set, which has the same shape). ok is false whenever
// the object isn't a block device at all, or is missing either property —
// both are always present on a real UDisks2 block device, but this is
// untrusted bus data (see cmd/arksync/card.go's own caution about not
// trusting card-adjacent data blindly), so a malformed/partial entry is
// skipped rather than causing a panic via a bad type assertion.
func blockLabelAndDrive(interfaces map[string]map[string]dbus.Variant) (label string, drive dbus.ObjectPath, ok bool) {
	block, present := interfaces[udisksBlockIface]
	if !present {
		return "", "", false
	}
	labelVariant, hasLabel := block[udisksPropIdLabel]
	driveVariant, hasDrive := block[udisksPropDrive]
	if !hasLabel || !hasDrive {
		return "", "", false
	}
	label, labelOK := labelVariant.Value().(string)
	drive, driveOK := driveVariant.Value().(dbus.ObjectPath)
	if !labelOK || !driveOK {
		return "", "", false
	}
	return label, drive, true
}

// findEASYROMSWithSibling scans a full UDisks2 object snapshot for a block
// device labeled EASYROMS that has at least one sibling block device (same
// Drive, different object path) labeled BOOT or root. Recomputing from the
// full snapshot — rather than reacting only to the single signal that
// triggered the lookup — means this doesn't depend on which of the three
// partitions udev happens to announce first.
//
// Pure and D-Bus-connection-free by design: every case this needs to
// distinguish (right label alone, right label with a wrong-drive sibling,
// right label with no sibling at all, no EASYROMS device present) is a unit
// test here, with no system bus involved.
func findEASYROMSWithSibling(objects managedObjects) (easyromsPath, drive dbus.ObjectPath, ok bool) {
	found := false
	for path, interfaces := range objects {
		label, d, isBlock := blockLabelAndDrive(interfaces)
		if !isBlock || label != easyromsLabel {
			continue
		}
		easyromsPath, drive, found = path, d, true
		break
	}
	if !found {
		return "", "", false
	}

	for path, interfaces := range objects {
		if path == easyromsPath {
			continue
		}
		label, d, isBlock := blockLabelAndDrive(interfaces)
		if !isBlock || d != drive {
			continue
		}
		if arkosSiblingLabels[label] {
			return easyromsPath, drive, true
		}
	}
	return "", "", false
}

// isInterfacesAdded reports whether sig is UDisks2's ObjectManager
// announcing a new object (any object — watch's caller still has to check
// whether it's a block device it cares about via the object snapshot).
func isInterfacesAdded(sig *dbus.Signal) bool {
	return sig != nil && sig.Name == interfacesAddedSignal
}

// removedObjectPath extracts the object path from an InterfacesRemoved
// signal, so watch can forget a since-removed EASYROMS device and allow a
// future reinsertion to notify again.
func removedObjectPath(sig *dbus.Signal) (dbus.ObjectPath, bool) {
	if sig == nil || sig.Name != interfacesRemovedSignal || len(sig.Body) < 1 {
		return "", false
	}
	path, ok := sig.Body[0].(dbus.ObjectPath)
	return path, ok
}
