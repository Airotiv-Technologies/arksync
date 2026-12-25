package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"arksync/internal/model"
)

// TestBuildSyncJSONActions_NoConflict covers the common case: an action with
// no Conflict at all produces no "conflict" field.
func TestBuildSyncJSONActions_NoConflict(t *testing.T) {
	actions := []model.SyncAction{
		{Decision: model.DecisionUpload, Game: "Zelda.zip", Platform: "snes", Status: model.ActionSucceeded},
	}
	out := buildSyncJSONActions(actions)
	if len(out) != 1 {
		t.Fatalf("got %d actions, want 1", len(out))
	}
	if out[0].Conflict != nil {
		t.Fatalf("got a non-nil Conflict for an action with none: %+v", out[0].Conflict)
	}
}

// TestBuildSyncJSONActions_ConflictWithBothTimestamps covers both
// LocalModifiedAt and RemoteModifiedAt being set.
func TestBuildSyncJSONActions_ConflictWithBothTimestamps(t *testing.T) {
	local := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	remote := time.Date(2026, 2, 2, 0, 0, 0, 0, time.UTC)
	actions := []model.SyncAction{
		{
			Decision: model.DecisionConflict, Game: "Metroid.zip", Platform: "snes",
			Conflict: &model.Conflict{
				LocalSave:        model.Save{ModifiedAt: local},
				RemoteModifiedAt: remote,
				Resolution:       model.ResolutionPending,
			},
		},
	}
	out := buildSyncJSONActions(actions)
	if out[0].Conflict == nil {
		t.Fatal("expected a non-nil Conflict")
	}
	if out[0].Conflict.LocalModifiedAt == nil || !out[0].Conflict.LocalModifiedAt.Equal(local) {
		t.Fatalf("LocalModifiedAt = %v, want %v", out[0].Conflict.LocalModifiedAt, local)
	}
	if out[0].Conflict.RemoteModifiedAt == nil || !out[0].Conflict.RemoteModifiedAt.Equal(remote) {
		t.Fatalf("RemoteModifiedAt = %v, want %v", out[0].Conflict.RemoteModifiedAt, remote)
	}
}

// TestBuildSyncJSONActions_ConflictWithOnlyLocalTimestamp covers
// RemoteModifiedAt being the IsZero one (LocalSave.ModifiedAt set, remote
// not) — the opposite combination from the existing render tests, which
// always set at least RemoteModifiedAt.
func TestBuildSyncJSONActions_ConflictWithOnlyLocalTimestamp(t *testing.T) {
	local := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	actions := []model.SyncAction{
		{
			Decision: model.DecisionConflict, Game: "Metroid.zip", Platform: "snes",
			Conflict: &model.Conflict{
				LocalSave:  model.Save{ModifiedAt: local},
				Resolution: model.ResolutionPending,
			},
		},
	}
	out := buildSyncJSONActions(actions)
	if out[0].Conflict == nil {
		t.Fatal("expected a non-nil Conflict")
	}
	if out[0].Conflict.LocalModifiedAt == nil || !out[0].Conflict.LocalModifiedAt.Equal(local) {
		t.Fatalf("LocalModifiedAt = %v, want %v", out[0].Conflict.LocalModifiedAt, local)
	}
	if out[0].Conflict.RemoteModifiedAt != nil {
		t.Fatalf("RemoteModifiedAt = %v, want nil (IsZero source)", out[0].Conflict.RemoteModifiedAt)
	}
}

func TestWriteJSON_IndentsOutput(t *testing.T) {
	var buf bytes.Buffer
	if err := writeJSON(&buf, map[string]string{"a": "b"}); err != nil {
		t.Fatalf("writeJSON: %v", err)
	}
	if !strings.Contains(buf.String(), "\n") {
		t.Fatalf("writeJSON output = %q, want indented (multi-line) JSON", buf.String())
	}
}
