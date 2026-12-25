package syncengine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"arksync/internal/model"
)

// sessionLogTimestampLayout names each session-log file so a directory
// listing sorts chronologically and each run gets its own file. The
// nanosecond-ish fractional-second component keeps filenames unique even
// for two runs started within the same second (e.g. a BuildPlan
// immediately followed by Execute).
const sessionLogTimestampLayout = "20060102T150405.000000000Z0700"

// actionLogEntry is one model.SyncAction's on-disk record within a
// SessionLog. It deliberately carries a flattened, JSON-stable subset of
// SyncAction/Save/Conflict rather than embedding those types directly, so
// this package's on-disk log format doesn't silently change shape if
// internal/model's types grow fields later.
type actionLogEntry struct {
	Decision         model.SyncDecision `json:"decision,omitempty"`
	Game             string             `json:"game"`
	Platform         string             `json:"platform"`
	RomID            int64              `json:"rom_id"`
	Slot             string             `json:"slot,omitempty"`
	LocalPaths       []string           `json:"local_paths,omitempty"`
	LocalHash        string             `json:"local_hash,omitempty"`
	RemoteSaveID     int64              `json:"remote_save_id,omitempty"`
	RemoteHash       string             `json:"remote_hash,omitempty"`
	RemoteModifiedAt time.Time          `json:"remote_modified_at,omitempty"`
	Conflict         bool               `json:"conflict,omitempty"`
	Status           model.ActionStatus `json:"status"`
	Err              string             `json:"error,omitempty"`
	BackupPath       string             `json:"backup_path,omitempty"`
}

// SessionLog is the on-disk JSON shape of one sync run's record (MOT01.4).
// See docs-work/DOC-MOT01.md's "Session log" section for the full format
// documentation and the exact default location.
type SessionLog struct {
	// Kind is "planned" (BuildPlan was called but Execute wasn't — a dry
	// run) or "executed" (Execute ran, successfully or not).
	Kind      string           `json:"kind"`
	Timestamp time.Time        `json:"timestamp"`
	Device    model.Device     `json:"device"`
	Summary   *ExecuteResult   `json:"summary,omitempty"`
	Actions   []actionLogEntry `json:"actions"`
}

// writeSessionLog persists one SessionLog record to e.logDir as
// "<timestamp>.json" (0600 — this file can reveal which games a user plays
// and roughly when, so it gets the same "not world-readable" treatment as
// the credential config file, even though it holds no secret). summary is
// nil for a "planned" (dry-run) log. Each action's BackupPath (set directly
// on the action by Execute, not passed separately) is empty unless that
// action actually performed an overwrite.
func (e *Engine) writeSessionLog(plan *model.SyncPlan, kind string, summary *ExecuteResult) (string, error) {
	log := SessionLog{
		Kind:      kind,
		Timestamp: e.now(),
		Device:    plan.Device,
		Summary:   summary,
		Actions:   make([]actionLogEntry, len(plan.Actions)),
	}
	for i, a := range plan.Actions {
		entry := actionLogEntry{
			Decision:         a.Decision,
			Game:             a.Game,
			Platform:         a.Platform,
			RomID:            a.RomID,
			Slot:             a.Slot,
			LocalPaths:       a.LocalSave.Paths,
			LocalHash:        a.LocalSave.ContentHash,
			RemoteSaveID:     a.RemoteSaveID,
			RemoteHash:       a.RemoteHash,
			RemoteModifiedAt: a.RemoteModifiedAt,
			Conflict:         a.Conflict != nil,
			Status:           a.Status,
			Err:              a.Err,
			BackupPath:       a.BackupPath,
		}
		log.Actions[i] = entry
	}

	if err := os.MkdirAll(e.logDir, 0o700); err != nil {
		return "", fmt.Errorf("creating session log dir %s: %w", e.logDir, err)
	}
	name := log.Timestamp.UTC().Format(sessionLogTimestampLayout) + ".json"
	path := filepath.Join(e.logDir, name)

	data, err := json.MarshalIndent(log, "", "  ")
	if err != nil {
		return "", fmt.Errorf("encoding session log: %w", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", fmt.Errorf("writing session log %s: %w", path, err)
	}
	return path, nil
}
