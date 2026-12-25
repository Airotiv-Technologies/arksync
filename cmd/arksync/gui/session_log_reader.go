package gui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// defaultSessionLogDir returns "<data dir>/sync-log", the same path
// internal/syncengine's (unexported) defaultLogDir computes. That function
// and the defaultDataDir formula it builds on are both unexported, and this
// package must not reach into internal/syncengine's unexported internals
// (Global Constraints), so this duplicates the ~10-line path *convention*
// here instead — the same approach cmd/arksync/tui/history_store.go already
// takes for its own, unrelated history-file directory.
func defaultSessionLogDir() (string, error) {
	var base string
	if runtime.GOOS == "linux" {
		if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
			base = filepath.Join(xdg, "arksync")
		} else {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			base = filepath.Join(home, ".local", "share", "arksync")
		}
	} else {
		dir, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(dir, "arksync")
	}
	return filepath.Join(base, "sync-log"), nil
}

// sessionLogSummary is this screen's in-memory view of one past sync run,
// decoded from a session-log JSON file.
type sessionLogSummary struct {
	Timestamp time.Time
	Kind      string
	Succeeded int
	Failed    int
	Skipped   int
	Actions   []sessionLogAction
}

// sessionLogAction is one action within a sessionLogSummary.
type sessionLogAction struct {
	Game, Platform, Status, Err string
}

// onDiskSessionLog is this package's own, read-only mirror of the subset of
// internal/syncengine/synclog.go's (unexported) SessionLog shape this
// screen displays. It intentionally does not import or decode fields that
// package's SessionLog carries but this screen never shows (e.g. Device,
// LogPath, each action's rom_id/backup_path) — see session_log_reader.go's
// package-level Context in the task brief for why this can't just import
// those unexported types directly.
type onDiskSessionLog struct {
	Kind      string                `json:"kind"`
	Timestamp time.Time             `json:"timestamp"`
	Summary   *onDiskSessionSummary `json:"summary"`
	Actions   []onDiskSessionAction `json:"actions"`
}

// onDiskSessionSummary mirrors the Succeeded/Failed/Skipped fields of
// internal/syncengine's ExecuteResult, which (like actionLogEntry) is
// serialized with its exported Go field names as-is (no json tags), hence
// the capitalized tags here. Summary is nil for a "planned" (dry-run) log.
type onDiskSessionSummary struct {
	Succeeded int `json:"Succeeded"`
	Failed    int `json:"Failed"`
	Skipped   int `json:"Skipped"`
}

// onDiskSessionAction mirrors the subset of
// internal/syncengine/synclog.go's actionLogEntry this screen needs.
type onDiskSessionAction struct {
	Game     string `json:"game"`
	Platform string `json:"platform"`
	Status   string `json:"status"`
	Err      string `json:"error"`
}

// readSessionLogs reads every "*.json" session-log file in dir and returns
// their parsed summaries, newest (by Timestamp) first. A missing dir reads
// as "no sessions yet" (nil, nil), not an error — the common case on a
// fresh install before any sync has run. A file that fails to parse is
// skipped rather than failing the whole call, so one corrupt log doesn't
// hide every other session's history.
func readSessionLogs(dir string) ([]sessionLogSummary, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var logs []sessionLogSummary
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		var raw onDiskSessionLog
		if err := json.Unmarshal(data, &raw); err != nil {
			continue
		}

		summary := sessionLogSummary{
			Timestamp: raw.Timestamp,
			Kind:      raw.Kind,
		}
		if raw.Summary != nil {
			summary.Succeeded = raw.Summary.Succeeded
			summary.Failed = raw.Summary.Failed
			summary.Skipped = raw.Summary.Skipped
		}
		for _, a := range raw.Actions {
			summary.Actions = append(summary.Actions, sessionLogAction{
				Game:     a.Game,
				Platform: a.Platform,
				Status:   a.Status,
				Err:      a.Err,
			})
		}
		logs = append(logs, summary)
	}

	sort.Slice(logs, func(i, j int) bool {
		return logs[i].Timestamp.After(logs[j].Timestamp)
	})
	return logs, nil
}
