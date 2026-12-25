package model

// Device represents this installation's registration with a RomM server
// plus the active sync session, per the Device Sync Protocol:
//
//   - POST /api/devices registers the device once and returns a device_id.
//   - device_id and session_id are then threaded through nearly every sync
//     call (negotiate, upload, download, confirm-download, complete).
//
// Confirmed against the real RomM instance's openapi.json
// (docs-work/romm-openapi-reference.json, see docs-work/DOC-SYN01.md
// section 10): session_id is minted by Negotiate (an integer, not a
// string — SessionID's type was corrected from string to int64
// accordingly) and threaded through UploadSave/DownloadSave/
// ConfirmDownload/CompleteSession.
type Device struct {
	// ID is the device_id returned by POST /api/devices. Stable across
	// sync runs; persisted locally after first registration.
	ID string

	// SessionID is the integer session_id for the current sync session,
	// minted by Negotiate. Scoped to one sync run (negotiate -> ... ->
	// /api/sync/sessions/{session_id}/complete). Zero before Negotiate has
	// been called.
	SessionID int64
}
