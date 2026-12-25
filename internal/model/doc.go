// Package model holds the shared data types for arksync: the local save
// representation, the RomM device/session concept, the Device Sync
// Protocol's per-save decision, conflict data, and the sync plan/action
// types the sync engine builds and executes.
//
// This package has NO business logic — no HTTP calls, no filesystem
// scanning, no sync decision-making, no conflict-resolution UX. It exists
// purely so that the four packages that need these concepts agree on one
// definition instead of inventing competing ones:
//
//   - internal/rommclient (API01): the RomM HTTP client, which sends/
//     receives these types over the wire.
//   - internal/mapping (MAP01): the ArkOS save-file scanner/matcher, which
//     produces Save values.
//   - internal/syncengine (MOT01): builds a SyncPlan from a negotiate
//     response and executes it.
//   - internal/conflict (RES01): the conflict-resolution UX shared by the
//     CLI and GUI, which consumes Conflict values.
//
// All four depend on this package; none of them depend on each other. That
// keeps the import graph a star instead of a mesh and avoids import cycles.
//
// Several fields below are marked PROVISIONAL in their doc comments. That
// means the field name/shape is the best current understanding from
// IDEA.md's research into RomM's Device Sync Protocol, but is NOT yet
// confirmed against a real RomM instance (blocked on SYN01.2/SYN01.3, which
// require the project owner's own RomM server and API token). Treat
// provisional fields as "shaped like the docs we have," not "guaranteed
// correct" — API01.5 is the task that closes this out.
package model
