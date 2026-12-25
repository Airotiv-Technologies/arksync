// Package rommclient implements a Go client for RomM's "Device Sync
// Protocol" (per docs.romm.app -> developers/device-sync-protocol), plus the
// config/credential handling and error classification that the rest of
// arksync needs to use it safely.
//
// # Status: validated against the project owner's real RomM instance (2026-10-29)
//
// Every endpoint and wire shape in this package was corrected against the
// real openapi.json fetched live from the project owner's own RomM instance
// (saved at docs-work/romm-openapi-reference.json) — see
// docs-work/DOC-SYN01.md section 10 for the full findings and
// docs-work/DOC-API01.md for what's confirmed vs. what remains genuinely
// open (a short, explicit list — e.g. the "optimistic" download flag's exact
// behavior, and RomM's own save_target/save_target_layout metadata, out of
// scope for this pass). Wire structs in this package should now be read as
// "confirmed contract," not "best guess" — any remaining open question is
// called out explicitly rather than silently assumed.
//
// # Flow
//
//  1. RegisterDevice — POST /api/devices once per installation, returns a
//     device_id. Persist it (e.g. via Config.DeviceID) and reuse it.
//  2. Negotiate — POST /api/sync/negotiate with the local save inventory.
//     RomM already does conflict detection server-side (hash + updated_at
//     vs. its stored baseline); this client does not reimplement that
//     logic, it only reports the decision the server returns
//     (model.SyncDecision: upload/download/conflict/delete/no_op) back to
//     the caller (internal/syncengine, built later).
//  3. UploadSave — POST /api/saves for each decision == upload.
//  4. DownloadSave + ConfirmDownload — GET /api/saves/{id}/content then
//     POST /api/saves/{id}/downloaded, for each decision == download.
//  5. CompleteSession — POST /api/sync/sessions/{session_id}/complete once
//     all actions for the session are done.
//  6. FetchROMContent — GET /api/roms/{rom_id}/content/{file_name}, used
//     when a convention needs the ROM itself (not just the save).
//
// # Security
//
// See SECURITY.md sections 1, 2 and 6, and this package's
// docs-work/DOC-API01.md "Cybersecurity considerations" section for the
// specifics of what's implemented here: explicit per-call timeouts,
// response-size limits, same-host-only redirects, no InsecureSkipVerify
// (self-signed certs are supported via Config's pinned-cert fields
// instead), and a redaction helper used on every error-formatting path so
// the bearer token and sensitive query parameters never reach a log line,
// `--json` output, or a panic.
package rommclient
