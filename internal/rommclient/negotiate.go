package rommclient

import (
	"context"
	"net/http"
	"time"

	"arksync/internal/model"
)

// NegotiateSaveInput is one local save's inventory entry sent to
// POST /api/sync/negotiate, matching the real ClientSaveState wire schema
// confirmed from the project owner's RomM instance
// (docs-work/romm-openapi-reference.json, see docs-work/DOC-SYN01.md
// section 10). Built by internal/syncengine from model.Save values
// discovered by internal/mapping.
type NegotiateSaveInput struct {
	RomID int64

	// FileName is the save file's name on the client. Required by the real
	// API (ClientSaveState.file_name) — previously missing entirely from
	// this type.
	FileName string

	// Slot identifies which save slot this is. Confirmed semantics: saves
	// are paired between client and server on (rom_id, slot), so a stable,
	// non-null slot name (e.g. "autosave") keeps a save in sync across
	// negotiations. The empty string is this package's in-process sentinel
	// for "no slot" (archival/manual-upload) — translated to a JSON null on
	// the wire (negotiateSaveWire.Slot *string), never sent as the literal
	// string "". A null-slot save always negotiates as "upload", even if an
	// identical file already exists on the server under a slot. See
	// model.Save.Slot's doc comment for the full design rationale.
	Slot string

	// Emulator is the emulator that produced the save, if known. Optional;
	// the empty string omits it from the wire (sent as JSON null).
	Emulator string

	ContentHash   string
	UpdatedAt     time.Time
	FileSizeBytes int64
}

// NegotiateDecision is the server's per-save verdict from a negotiate
// response: which model.SyncDecision applies, plus whatever remote-side
// details are needed to act on it (RemoteSaveID for download/confirm,
// RemoteHash/RemoteModifiedAt for conflict display) and the server's own
// human-readable Reason for the decision.
type NegotiateDecision struct {
	RomID    int64
	Slot     string
	Decision model.SyncDecision

	// Reason is the server's human-readable explanation of why this
	// operation was chosen (SyncOperationSchema.reason, always present) —
	// worth surfacing directly in dry-run/CLI output instead of re-deriving
	// an explanation client-side.
	Reason string

	// RemoteSaveID is the save_id to use in DownloadSave/ConfirmDownload.
	// Zero when there is no remote save yet (e.g. a fresh upload or a
	// delete).
	RemoteSaveID int64

	// RemoteHash and RemoteModifiedAt mirror the server's reported state
	// for this save — populated for download/conflict decisions
	// (server_content_hash/server_updated_at on the wire, both nullable;
	// zero-value Go types when the server sent null).
	RemoteHash       string
	RemoteModifiedAt time.Time

	// RemoteFileName is the save's own file_name as RomM reports it
	// (SyncOperationSchema.file_name) — was being decoded off the wire and
	// then silently discarded before COR01.1's follow-up fix (it has no
	// field here to land in). internal/syncengine uses it to derive a
	// save extension when restoring a RestoreUnlisted-discovered save that
	// has no local file yet (see plan.go's resolveRestoreDestination).
	RemoteFileName string
}

// NegotiateResult is the full response of one negotiate call: the integer
// session_id minted for this sync run (threaded through every subsequent
// call), the per-save decisions, and the server's own summary counts.
type NegotiateResult struct {
	SessionID int64
	Decisions []NegotiateDecision

	// TotalUpload/TotalDownload/TotalConflict/TotalNoOp/TotalDelete mirror
	// the response's top-level counts — a free summary for dry-run/CLI
	// display without re-counting Decisions client-side.
	TotalUpload   int
	TotalDownload int
	TotalConflict int
	TotalNoOp     int
	TotalDelete   int
}

// NegotiateOptions carries POST /api/sync/negotiate's top-level scoping
// fields, beyond the per-save inventory in Saves — see
// docs-work/DOC-SYN01.md section 10's confirmed finding on
// rom_ids/restore_unlisted.
//
// Wired up by COR01.1, after a real-world bug report that save sync only
// ever flowed Ark -> RomM, never RomM -> Ark. Reading the negotiate request
// this client was actually sending showed RomIDs and RestoreUnlisted were
// never set (see this type's previous incarnation as a comment-only,
// deliberately-unwired note on negotiateRequestWire) — per the documented
// field semantics ("rom_ids[] ... scopes which ROMs are offered as
// downloads"), that plausibly means the server never had a reason to
// consider returning a "download" decision at all, no matter how stale the
// client's reported content_hash was for an already-matched save.
type NegotiateOptions struct {
	// RomIDs should list every rom_id this device knows about locally (i.e.
	// every save this negotiate call matched to a RomM game), so the server
	// has a reason to compare its own stored state for those ROMs and
	// offer a download when its side is newer. The real API caps this at
	// 500 entries; internal/syncengine's BuildPlan is the only caller and
	// does not currently chunk beyond that (left as follow-up work if a
	// real library ever needs it — see docs-work/TODO-CONTEXT.md's COR01
	// notes).
	RomIDs []int64

	// RestoreUnlisted, when true, asks the server to also offer download
	// decisions for saves this device never mentioned in Saves or RomIDs at
	// all — e.g. a save that exists on RomM for a game this device has
	// never produced a local save file for yet (a fresh card, or a game
	// only ever played on another device). Without it, such a save is
	// invisible to negotiate no matter what else is sent.
	RestoreUnlisted bool
}

// negotiateRequestWire / negotiateSaveWire / negotiateResponseWire /
// negotiateDecisionWire are the JSON wire shapes for POST
// /api/sync/negotiate, confirmed against the real RomM instance's
// openapi.json (ClientSaveState / SyncNegotiatePayload / SyncOperationSchema
// / SyncNegotiateResponse — see docs-work/DOC-SYN01.md section 10 and
// docs-work/romm-openapi-reference.json). UpdatedAt uses RFC 3339 via Go's
// time.Time default JSON marshaling, matching the schema's
// "format": "date-time" on ClientSaveState.updated_at.
type negotiateRequestWire struct {
	DeviceID string              `json:"device_id,omitempty"`
	Saves    []negotiateSaveWire `json:"saves"`

	// RomIDs/RestoreUnlisted mirror NegotiateOptions — see its doc comment.
	// Emulators (documented, optional, scopes by emulator) remains
	// deliberately unwired: nothing in this project's v1 flow needs it yet,
	// unlike the other two, which COR01.1 confirmed are load-bearing for
	// the download direction to work at all.
	RomIDs          []int64 `json:"rom_ids,omitempty"`
	RestoreUnlisted bool    `json:"restore_unlisted,omitempty"`
}

type negotiateSaveWire struct {
	RomID         int64     `json:"rom_id"`
	FileName      string    `json:"file_name"`
	Slot          *string   `json:"slot"`
	Emulator      *string   `json:"emulator,omitempty"`
	ContentHash   string    `json:"content_hash,omitempty"`
	UpdatedAt     time.Time `json:"updated_at"`
	FileSizeBytes int64     `json:"file_size_bytes"`
}

type negotiateResponseWire struct {
	SessionID     int64                   `json:"session_id"`
	Operations    []negotiateDecisionWire `json:"operations"`
	TotalUpload   int                     `json:"total_upload"`
	TotalDownload int                     `json:"total_download"`
	TotalConflict int                     `json:"total_conflict"`
	TotalNoOp     int                     `json:"total_no_op"`
	TotalDelete   int                     `json:"total_delete"`
}

type negotiateDecisionWire struct {
	Action            string  `json:"action"`
	RomID             int64   `json:"rom_id"`
	SaveID            *int64  `json:"save_id"`
	FileName          string  `json:"file_name"`
	Slot              *string `json:"slot"`
	Emulator          *string `json:"emulator"`
	Reason            string  `json:"reason"`
	ServerUpdatedAt   *string `json:"server_updated_at"`
	ServerContentHash *string `json:"server_content_hash"`
}

// Negotiate sends the local save inventory to POST /api/sync/negotiate and
// returns the server's per-save decisions plus the session_id for this sync
// run. The server already performs conflict detection (hash + updated_at
// vs. its stored baseline) — this method does not re-derive or second-guess
// the decision, it only parses and returns it.
//
// An unrecognized decision string from the server is surfaced as a decision
// whose model.SyncDecision.Valid() returns false, rather than being
// dropped or causing the whole call to fail — callers (internal/syncengine)
// should check Valid() per decision and treat an invalid one defensively
// (e.g. skip + log), matching model.SyncDecision's own documented contract.
//
// opts carries the request's top-level scoping fields (RomIDs/
// RestoreUnlisted) — see NegotiateOptions' doc comment for why these matter
// for the download direction to work at all (COR01.1).
func (c *Client) Negotiate(ctx context.Context, deviceID string, saves []NegotiateSaveInput, opts NegotiateOptions) (NegotiateResult, error) {
	wireSaves := make([]negotiateSaveWire, 0, len(saves))
	for _, s := range saves {
		var slotPtr *string
		if s.Slot != "" {
			slot := s.Slot
			slotPtr = &slot
		}
		var emulatorPtr *string
		if s.Emulator != "" {
			emulator := s.Emulator
			emulatorPtr = &emulator
		}
		wireSaves = append(wireSaves, negotiateSaveWire{
			RomID:         s.RomID,
			FileName:      s.FileName,
			Slot:          slotPtr,
			Emulator:      emulatorPtr,
			ContentHash:   s.ContentHash,
			UpdatedAt:     s.UpdatedAt,
			FileSizeBytes: s.FileSizeBytes,
		})
	}

	var resp negotiateResponseWire
	err := c.do(ctx, "Negotiate", requestOptions{
		method: http.MethodPost,
		path:   "/api/sync/negotiate",
		jsonBody: negotiateRequestWire{
			DeviceID:        deviceID,
			Saves:           wireSaves,
			RomIDs:          opts.RomIDs,
			RestoreUnlisted: opts.RestoreUnlisted,
		},
	}, &resp, nil)
	if err != nil {
		return NegotiateResult{}, err
	}

	result := NegotiateResult{
		SessionID:     resp.SessionID,
		Decisions:     make([]NegotiateDecision, 0, len(resp.Operations)),
		TotalUpload:   resp.TotalUpload,
		TotalDownload: resp.TotalDownload,
		TotalConflict: resp.TotalConflict,
		TotalNoOp:     resp.TotalNoOp,
		TotalDelete:   resp.TotalDelete,
	}
	for _, d := range resp.Operations {
		var slot string
		if d.Slot != nil {
			slot = *d.Slot
		}
		var remoteSaveID int64
		if d.SaveID != nil {
			remoteSaveID = *d.SaveID
		}
		var remoteHash string
		if d.ServerContentHash != nil {
			remoteHash = *d.ServerContentHash
		}
		result.Decisions = append(result.Decisions, NegotiateDecision{
			RomID:            d.RomID,
			Slot:             slot,
			Decision:         model.SyncDecision(d.Action),
			Reason:           d.Reason,
			RemoteSaveID:     remoteSaveID,
			RemoteHash:       remoteHash,
			RemoteModifiedAt: parseOptionalTime(d.ServerUpdatedAt),
			RemoteFileName:   d.FileName,
		})
	}
	return result, nil
}

// parseOptionalTime best-effort parses a nullable wire timestamp as RFC
// 3339, returning the zero time.Time for nil/empty/unparseable input rather
// than failing the whole Negotiate call over a display-only field
// (server_updated_at is informational — used for conflict display, not for
// any correctness decision this client makes itself).
func parseOptionalTime(s *string) time.Time {
	if s == nil || *s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, *s)
	if err != nil {
		return time.Time{}
	}
	return t
}
