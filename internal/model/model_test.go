package model

import "testing"

// TestSyncDecision_Valid exercises every known SyncDecision value plus a
// handful of unknown ones, matching decision.go's doc comment that Valid
// exists specifically to defensively reject an unexpected value from the
// server.
func TestSyncDecision_Valid(t *testing.T) {
	cases := []struct {
		name string
		d    SyncDecision
		want bool
	}{
		{"upload", DecisionUpload, true},
		{"download", DecisionDownload, true},
		{"conflict", DecisionConflict, true},
		{"delete", DecisionDelete, true},
		{"no_op", DecisionNoOp, true},
		{"empty", SyncDecision(""), false},
		{"unknown", SyncDecision("something_else"), false},
		{"case_mismatch", SyncDecision("Upload"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.d.Valid(); got != tc.want {
				t.Errorf("SyncDecision(%q).Valid() = %v, want %v", string(tc.d), got, tc.want)
			}
		})
	}
}

// TestSyncPlan_Conflicts_Empty covers a plan with no actions at all: out
// should stay nil (len 0), not a non-nil empty slice -- not strictly
// contractual, but documents the current zero-conflicts shape.
func TestSyncPlan_Conflicts_Empty(t *testing.T) {
	plan := &SyncPlan{}
	if got := plan.Conflicts(); len(got) != 0 {
		t.Errorf("Conflicts() on an empty plan = %v, want empty", got)
	}
}

// TestSyncPlan_Conflicts_FiltersNonConflictDecisions ensures actions whose
// Decision isn't DecisionConflict are never returned, regardless of their
// Conflict field.
func TestSyncPlan_Conflicts_FiltersNonConflictDecisions(t *testing.T) {
	plan := &SyncPlan{
		Actions: []SyncAction{
			{Decision: DecisionUpload, Game: "Mario"},
			{Decision: DecisionDownload, Game: "Luigi"},
			{Decision: DecisionNoOp, Game: "Peach"},
			{Decision: DecisionDelete, Game: "Toad"},
		},
	}
	if got := plan.Conflicts(); len(got) != 0 {
		t.Errorf("Conflicts() = %v, want none (no action is DecisionConflict)", got)
	}
}

// TestSyncPlan_Conflicts_FiltersNilConflict ensures a DecisionConflict
// action whose Conflict pointer is nil is excluded rather than panicking or
// being returned.
func TestSyncPlan_Conflicts_FiltersNilConflict(t *testing.T) {
	plan := &SyncPlan{
		Actions: []SyncAction{
			{Decision: DecisionConflict, Game: "Zelda", Conflict: nil},
		},
	}
	if got := plan.Conflicts(); len(got) != 0 {
		t.Errorf("Conflicts() = %v, want none (Conflict is nil)", got)
	}
}

// TestSyncPlan_Conflicts_FiltersAlreadyResolved ensures a DecisionConflict
// action whose Conflict.Resolution has already been set away from
// ResolutionPending (e.g. after a previous Resolve pass) is excluded.
func TestSyncPlan_Conflicts_FiltersAlreadyResolved(t *testing.T) {
	plan := &SyncPlan{
		Actions: []SyncAction{
			{Decision: DecisionConflict, Game: "Zelda", Conflict: &Conflict{Resolution: ResolutionKeepLocal}},
			{Decision: DecisionConflict, Game: "Metroid", Conflict: &Conflict{Resolution: ResolutionKeepRemote}},
			{Decision: DecisionConflict, Game: "Chrono", Conflict: &Conflict{Resolution: ResolutionSkip}},
		},
	}
	if got := plan.Conflicts(); len(got) != 0 {
		t.Errorf("Conflicts() = %v, want none (all already resolved)", got)
	}
}

// TestSyncPlan_Conflicts_ReturnsPendingAndAliasesPlan covers the main
// success path: a mix of pending-conflict, resolved-conflict, and
// non-conflict actions, confirming only the pending conflict comes back --
// and confirming the doc comment's claim that the returned pointers alias
// p.Actions, so mutating through them updates the plan in place.
func TestSyncPlan_Conflicts_ReturnsPendingAndAliasesPlan(t *testing.T) {
	plan := &SyncPlan{
		Actions: []SyncAction{
			{Decision: DecisionUpload, Game: "Mario"},
			{Decision: DecisionConflict, Game: "Zelda", Conflict: &Conflict{Resolution: ResolutionPending}},
			{Decision: DecisionConflict, Game: "Metroid", Conflict: &Conflict{Resolution: ResolutionKeepLocal}},
			{Decision: DecisionConflict, Game: "Chrono", Conflict: &Conflict{Resolution: ResolutionPending}},
		},
	}

	got := plan.Conflicts()
	if len(got) != 2 {
		t.Fatalf("Conflicts() returned %d actions, want 2: %+v", len(got), got)
	}
	if got[0].Game != "Zelda" || got[1].Game != "Chrono" {
		t.Errorf("Conflicts() = [%q, %q], want [Zelda, Chrono] in plan order", got[0].Game, got[1].Game)
	}

	// Mutate through the returned pointer and confirm the plan itself
	// changed (pointers alias p.Actions, per Conflicts's doc comment).
	got[0].Conflict.Resolution = ResolutionKeepRemote
	if plan.Actions[1].Conflict.Resolution != ResolutionKeepRemote {
		t.Errorf("mutating through Conflicts()'s pointer did not update the plan in place: %v", plan.Actions[1].Conflict.Resolution)
	}

	// After resolving Zelda directly, only Chrono should remain pending.
	if remaining := plan.Conflicts(); len(remaining) != 1 || remaining[0].Game != "Chrono" {
		t.Errorf("Conflicts() after resolving Zelda = %+v, want only Chrono", remaining)
	}
}

// TestZeroValueTypesCompile exercises the package's plain data types with
// zero and populated values, since model has no business logic beyond
// Valid/Conflicts -- this documents the intended field shapes (e.g. that
// SaveConvention/ActionStatus/ConflictResolution are just typed strings)
// and would catch an accidental field removal/rename.
func TestZeroValueTypesCompile(t *testing.T) {
	var s Save
	if s.Slot != "" {
		t.Errorf("zero-value Save.Slot = %q, want empty (archival sentinel)", s.Slot)
	}

	d := Device{ID: "dev-1", SessionID: 42}
	if d.ID != "dev-1" || d.SessionID != 42 {
		t.Errorf("Device fields not set as expected: %+v", d)
	}

	g := Game{Platform: "snes", MatchKey: "zelda", FileName: "zelda.zip", Path: "/roms/zelda.zip", SizeBytes: 100}
	if g.MatchKey != "zelda" {
		t.Errorf("Game.MatchKey = %q, want zelda", g.MatchKey)
	}

	ga := GameAction{Decision: DecisionUpload, Game: "Zelda", Platform: "snes"}
	if ga.Decision != DecisionUpload {
		t.Errorf("GameAction.Decision = %v, want DecisionUpload", ga.Decision)
	}

	gp := GamePlan{Actions: []GameAction{ga}}
	if len(gp.Actions) != 1 {
		t.Errorf("GamePlan.Actions = %v, want 1 entry", gp.Actions)
	}

	conventions := []SaveConvention{
		ConventionRetroArchFlat,
		ConventionDraStic,
		ConventionArcadeShortName,
		ConventionPPSSPPSaveData,
		ConventionDuckStationResume,
	}
	for _, c := range conventions {
		if c == "" {
			t.Errorf("SaveConvention constant is unexpectedly empty")
		}
	}

	statuses := []ActionStatus{ActionPending, ActionSucceeded, ActionFailed, ActionSkipped}
	seen := map[ActionStatus]bool{}
	for _, st := range statuses {
		if st == "" {
			t.Errorf("ActionStatus constant is unexpectedly empty")
		}
		if seen[st] {
			t.Errorf("ActionStatus constant %q is duplicated", string(st))
		}
		seen[st] = true
	}

	resolutions := []ConflictResolution{ResolutionKeepLocal, ResolutionKeepRemote, ResolutionSkip}
	for _, r := range resolutions {
		if r == "" {
			t.Errorf("non-pending ConflictResolution constant is unexpectedly empty")
		}
	}
	if ResolutionPending != "" {
		t.Errorf("ResolutionPending = %q, want empty string (the zero value)", string(ResolutionPending))
	}
}
