// Package watcher is VIG01: the auto-trigger watcher that notices when the
// R36S's EASYROMS card is inserted and offers to sync, without the user
// having to remember to open arksync themselves. See
// docs-work/DOC-VIG01.md for the full design writeup and
// docs-work/TODO-CONTEXT.md's VIG01 section for the original brief.
//
// Three pieces, matching the brief's phases:
//
//   - udisks.go (VIG01.1) — detects the card via the system bus's UDisks2
//     service, filtering for a block device labeled EASYROMS that has a
//     sibling BOOT/root partition on the same physical drive (per
//     docs-work/ARKOS-SD-CARD-NOTES.md), so an unrelated USB stick or SD
//     card never triggers a false notification.
//   - notify.go (VIG01.2) — sends a desktop notification via the session
//     bus's org.freedesktop.Notifications service, with "Sync now"/"Ignore"
//     actions, and parses the server's response signals.
//   - watch.go (VIG01.3) ties the two together: Run connects to both buses
//     and drives watch, the testable core loop; a confirmed "Sync now"
//     invokes the caller's onSyncRequested callback with the card's mount
//     point (resolved via the caller's own detectCard, the same one
//     cmd/arksync.DetectCard already uses — this package never re-derives a
//     mount point itself).
//   - service.go (VIG01.4) installs/uninstalls the systemd --user service
//     that keeps a "watch run" process alive in the background; shared by
//     both the CLI (`arksync watch install`) and the TUI shell's own "watch
//     install" command (SHE01), so neither re-implements the unit file or
//     systemctl plumbing.
//
// VIG01.5 — Linux-only in v1: this package talks to UDisks2 and
// org.freedesktop.Notifications over D-Bus, and installs a systemd --user
// service. None of that exists on Windows or macOS. An equivalent mechanism
// for those platforms (e.g. a native filesystem-watch API plus each OS's own
// notification center and service manager) is out of scope for v1 and not
// started — see docs-work/DOC-VIG01.md's own "Linux-only" section, which
// DOC01's public README/SECURITY.md should surface prominently once that
// task exists.
package watcher
