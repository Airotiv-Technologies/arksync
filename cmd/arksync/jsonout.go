package main

import (
	"encoding/json"
	"io"
	"time"

	"arksync/internal/model"
)

// LIN01.2 — the JSON output shape for `sync --json`.
//
// This is a wire format arksync owns itself (not constrained by RomM's
// API or anything else upstream) — see docs-work/DOC-LIN01.md for the full,
// documented shape. Kept deliberately simple and flat: one JSON object per
// invocation, written to stdout, whether the run succeeded, partially
// failed, or hit an error before a plan could even be built.
type syncJSONResult struct {
	// OK is true only when the command is exiting with ExitSuccess (0).
	OK bool `json:"ok"`

	// Username is set only for MAR01.4's multi-user sync (a card marked —
	// via internal/cardmarker — with 2+ RomM accounts): one complete
	// syncJSONResult object is written per marked user, in sequence, each
	// tagged with which account it describes, so `sync --json` emits
	// several top-level JSON values on stdout instead of one (a caller reads
	// them with a streaming decoder, e.g. json.NewDecoder(stdout).Decode()
	// in a loop). Left empty (and therefore omitted) for every pre-MAR01
	// case — no Accounts configured at all, or an unambiguous single
	// account — so existing single-object `sync --json` consumers see
	// byte-identical output to before this field existed.
	Username string `json:"username,omitempty"`

	// Mode is "dry_run" for a --dry-run invocation (nothing executed) or
	// "executed" once Execute was actually called. Empty if the command
	// failed before a plan was built at all.
	Mode string `json:"mode,omitempty"`

	DeviceID  string `json:"device_id,omitempty"`
	SessionID int64  `json:"session_id,omitempty"`
	LogPath   string `json:"log_path,omitempty"`

	Actions []syncJSONAction `json:"actions,omitempty"`

	// Summary is present only for Mode == "executed".
	Summary *syncJSONSummary `json:"summary,omitempty"`

	// GameActions/GameSummary are the ROM (games) sync counterpart to
	// Actions/Summary (COR01.2) — a separate list/summary rather than
	// merged into Actions/Summary, since a model.GameAction isn't a
	// model.SyncAction (no Slot, no RemoteSaveID/Conflict) and games sync
	// has no server-negotiated session of its own to report.
	GameActions []syncJSONGameAction `json:"game_actions,omitempty"`
	GameSummary *syncJSONSummary     `json:"game_summary,omitempty"`

	// Warnings carries BuildResult.Warnings (non-fatal issues while
	// scanning/matching, e.g. a corrupted save file or an unreadable root
	// ext4 image) as plain strings.
	Warnings []string `json:"warnings,omitempty"`

	// UnresolvedConflicts counts conflicts still pending at the time the
	// command stopped (e.g. in dry-run mode, where conflicts are shown but
	// never resolved; see docs-work/DOC-LIN01.md).
	UnresolvedConflicts int `json:"unresolved_conflicts"`

	// Error is a human-readable message, set whenever OK is false.
	Error string `json:"error,omitempty"`

	// ExitCode mirrors the process's actual exit code, so a caller
	// inspecting only the JSON (e.g. piped through `jq`, exit code
	// discarded by the pipeline) can still recover it.
	ExitCode int `json:"exit_code"`
}

type syncJSONAction struct {
	Decision   string            `json:"decision"`
	Game       string            `json:"game"`
	Platform   string            `json:"platform"`
	RomID      int64             `json:"rom_id,omitempty"`
	Slot       string            `json:"slot,omitempty"`
	Status     string            `json:"status"`
	Err        string            `json:"error,omitempty"`
	BackupPath string            `json:"backup_path,omitempty"`
	Conflict   *syncJSONConflict `json:"conflict,omitempty"`
}

type syncJSONConflict struct {
	LocalModifiedAt  *time.Time `json:"local_modified_at,omitempty"`
	RemoteModifiedAt *time.Time `json:"remote_modified_at,omitempty"`
	Resolution       string     `json:"resolution"`
}

type syncJSONSummary struct {
	Succeeded int `json:"succeeded"`
	Failed    int `json:"failed"`
	Skipped   int `json:"skipped"`
}

// syncJSONGameAction is a model.GameAction's JSON wire shape — the games
// counterpart to syncJSONAction (COR01.2).
type syncJSONGameAction struct {
	Decision   string `json:"decision"`
	Game       string `json:"game"`
	Platform   string `json:"platform"`
	RomID      int64  `json:"rom_id,omitempty"`
	Status     string `json:"status"`
	Err        string `json:"error,omitempty"`
	BackupPath string `json:"backup_path,omitempty"`
}

// buildSyncJSONGameActions converts a game plan's actions into the JSON wire
// shape, the games counterpart to buildSyncJSONActions.
func buildSyncJSONGameActions(actions []model.GameAction) []syncJSONGameAction {
	out := make([]syncJSONGameAction, 0, len(actions))
	for _, a := range actions {
		out = append(out, syncJSONGameAction{
			Decision:   string(a.Decision),
			Game:       a.Game,
			Platform:   a.Platform,
			RomID:      a.RomID,
			Status:     string(a.Status),
			Err:        a.Err,
			BackupPath: a.BackupPath,
		})
	}
	return out
}

// buildSyncJSONActions converts a plan's actions into the JSON wire shape.
func buildSyncJSONActions(actions []model.SyncAction) []syncJSONAction {
	out := make([]syncJSONAction, 0, len(actions))
	for _, a := range actions {
		ja := syncJSONAction{
			Decision:   string(a.Decision),
			Game:       a.Game,
			Platform:   a.Platform,
			RomID:      a.RomID,
			Slot:       a.Slot,
			Status:     string(a.Status),
			Err:        a.Err,
			BackupPath: a.BackupPath,
		}
		if a.Conflict != nil {
			jc := &syncJSONConflict{Resolution: string(a.Conflict.Resolution)}
			if !a.Conflict.LocalSave.ModifiedAt.IsZero() {
				t := a.Conflict.LocalSave.ModifiedAt
				jc.LocalModifiedAt = &t
			}
			if !a.Conflict.RemoteModifiedAt.IsZero() {
				t := a.Conflict.RemoteModifiedAt
				jc.RemoteModifiedAt = &t
			}
			ja.Conflict = jc
		}
		out = append(out, ja)
	}
	return out
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
