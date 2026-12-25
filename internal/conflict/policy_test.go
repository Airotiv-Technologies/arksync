package conflict

import (
	"errors"
	"testing"
	"time"

	"arksync/internal/model"
)

// newConflictAction builds a synthetic DecisionConflict model.SyncAction,
// fully populated the way internal/syncengine's BuildPlan produces one (see
// plan.go: RomID/Slot/LocalSave/RemoteSaveID/RemoteHash/RemoteModifiedAt are
// all set on a conflict action, same as any other decision).
func newConflictAction(game string, romID int64, slot string) *model.SyncAction {
	local := model.Save{
		Platform:    "snes",
		MatchKey:    game,
		RomID:       romID,
		Slot:        slot,
		Paths:       []string{"/easyroms/snes/" + game + ".srm"},
		ContentHash: "localhash",
		ModifiedAt:  time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC),
		SizeBytes:   1234,
	}
	return &model.SyncAction{
		Decision:         model.DecisionConflict,
		Game:             game,
		Platform:         "snes",
		RomID:            romID,
		Slot:             slot,
		LocalSave:        local,
		RemoteSaveID:     99,
		RemoteHash:       "remotehash",
		RemoteModifiedAt: time.Date(2026, 10, 21, 9, 0, 0, 0, time.UTC),
		Status:           model.ActionPending,
		Conflict: &model.Conflict{
			Game:             game,
			Platform:         "snes",
			RomID:            romID,
			Slot:             slot,
			LocalSave:        local,
			RemoteModifiedAt: time.Date(2026, 10, 21, 9, 0, 0, 0, time.UTC),
			RemoteHash:       "remotehash",
			RemoteSaveID:     99,
			Resolution:       model.ResolutionPending,
		},
	}
}

func newNonConflictAction(decision model.SyncDecision, game string) *model.SyncAction {
	return &model.SyncAction{
		Decision: decision,
		Game:     game,
		Platform: "gba",
		Status:   model.ActionPending,
	}
}

func buildPlan(actions ...*model.SyncAction) *model.SyncPlan {
	plan := &model.SyncPlan{Device: model.Device{ID: "dev-1", SessionID: 1}}
	for _, a := range actions {
		plan.Actions = append(plan.Actions, *a)
	}
	return plan
}

func TestResolve_PolicyKeepLocal(t *testing.T) {
	conflict := newConflictAction("Zelda", 1, "default")
	other := newNonConflictAction(model.DecisionUpload, "Mario")
	plan := buildPlan(conflict, other)

	conflicts := plan.Conflicts()
	if len(conflicts) != 1 {
		t.Fatalf("expected 1 pending conflict, got %d", len(conflicts))
	}

	if err := Resolve(conflicts, PolicyKeepLocal, nil); err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	got := &plan.Actions[0]
	if got.Decision != model.DecisionUpload {
		t.Errorf("Decision = %v, want DecisionUpload", got.Decision)
	}
	if got.Conflict.Resolution != model.ResolutionKeepLocal {
		t.Errorf("Resolution = %v, want ResolutionKeepLocal", got.Conflict.Resolution)
	}
	if got.Status != model.ActionPending {
		t.Errorf("Status = %v, want ActionPending (so Execute still attempts it)", got.Status)
	}
	// Execute needs these fields to perform the upload; confirm Apply
	// didn't clobber anything BuildPlan already set.
	if got.RomID != 1 || got.Slot != "default" {
		t.Errorf("RomID/Slot changed unexpectedly: %d/%q", got.RomID, got.Slot)
	}
	if len(got.LocalSave.Paths) != 1 {
		t.Errorf("LocalSave.Paths lost: %v", got.LocalSave.Paths)
	}

	// The non-conflict action must be untouched.
	if plan.Actions[1].Decision != model.DecisionUpload || plan.Actions[1].Game != "Mario" {
		t.Errorf("unrelated action was mutated: %+v", plan.Actions[1])
	}

	// Resolved conflicts must no longer be reported as pending.
	if remaining := plan.Conflicts(); len(remaining) != 0 {
		t.Errorf("plan.Conflicts() still reports %d pending after resolution", len(remaining))
	}
}

func TestResolve_PolicyKeepRemote(t *testing.T) {
	conflict := newConflictAction("Metroid", 2, "default")
	plan := buildPlan(conflict)

	if err := Resolve(plan.Conflicts(), PolicyKeepRemote, nil); err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	got := &plan.Actions[0]
	if got.Decision != model.DecisionDownload {
		t.Errorf("Decision = %v, want DecisionDownload", got.Decision)
	}
	if got.Conflict.Resolution != model.ResolutionKeepRemote {
		t.Errorf("Resolution = %v, want ResolutionKeepRemote", got.Conflict.Resolution)
	}
	if got.Status != model.ActionPending {
		t.Errorf("Status = %v, want ActionPending", got.Status)
	}
	// Execute's performDownload needs RemoteSaveID/RemoteHash, which must
	// survive the adaptation unchanged.
	if got.RemoteSaveID != 99 || got.RemoteHash != "remotehash" {
		t.Errorf("RemoteSaveID/RemoteHash changed unexpectedly: %d/%q", got.RemoteSaveID, got.RemoteHash)
	}
}

func TestResolve_PolicySkip(t *testing.T) {
	conflict := newConflictAction("Chrono", 3, "default")
	plan := buildPlan(conflict)

	if err := Resolve(plan.Conflicts(), PolicySkip, nil); err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	got := &plan.Actions[0]
	// Decision is deliberately left as DecisionConflict: Execute's switch
	// checks Status == ActionSkipped before Decision == DecisionConflict,
	// so pre-setting Status is what makes Execute leave this action's Err
	// alone instead of overwriting it with its own generic message.
	if got.Decision != model.DecisionConflict {
		t.Errorf("Decision = %v, want it left as DecisionConflict", got.Decision)
	}
	if got.Status != model.ActionSkipped {
		t.Errorf("Status = %v, want ActionSkipped", got.Status)
	}
	if got.Err == "" {
		t.Error("Err should explain why this was skipped")
	}
	if got.Conflict.Resolution != model.ResolutionSkip {
		t.Errorf("Resolution = %v, want ResolutionSkip", got.Conflict.Resolution)
	}
	if remaining := plan.Conflicts(); len(remaining) != 0 {
		t.Errorf("plan.Conflicts() still reports %d pending after skip", len(remaining))
	}
}

func TestResolve_PolicyAsk(t *testing.T) {
	a1 := newConflictAction("Zelda", 1, "default")
	a2 := newConflictAction("Metroid", 2, "default")
	a3 := newConflictAction("Chrono", 3, "default")
	plan := buildPlan(a1, a2, a3)

	answers := map[string]model.ConflictResolution{
		"Zelda":   model.ResolutionKeepLocal,
		"Metroid": model.ResolutionKeepRemote,
		"Chrono":  model.ResolutionSkip,
	}
	var seen []string
	prompt := func(info ConflictInfo) (model.ConflictResolution, error) {
		seen = append(seen, info.Game)
		return answers[info.Game], nil
	}

	if err := Resolve(plan.Conflicts(), PolicyAsk, prompt); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(seen) != 3 {
		t.Fatalf("expected prompt called 3 times, got %d: %v", len(seen), seen)
	}

	if plan.Actions[0].Decision != model.DecisionUpload {
		t.Errorf("Zelda: Decision = %v, want DecisionUpload", plan.Actions[0].Decision)
	}
	if plan.Actions[1].Decision != model.DecisionDownload {
		t.Errorf("Metroid: Decision = %v, want DecisionDownload", plan.Actions[1].Decision)
	}
	if plan.Actions[2].Status != model.ActionSkipped {
		t.Errorf("Chrono: Status = %v, want ActionSkipped", plan.Actions[2].Status)
	}
}

func TestResolve_PolicyAskRequiresPrompt(t *testing.T) {
	conflict := newConflictAction("Zelda", 1, "default")
	plan := buildPlan(conflict)

	err := Resolve(plan.Conflicts(), PolicyAsk, nil)
	if err == nil {
		t.Fatal("expected an error for PolicyAsk with a nil prompt")
	}
}

func TestResolve_InvalidPolicy(t *testing.T) {
	conflict := newConflictAction("Zelda", 1, "default")
	plan := buildPlan(conflict)

	err := Resolve(plan.Conflicts(), ResolutionPolicy("yolo"), nil)
	if err == nil {
		t.Fatal("expected an error for an unknown policy")
	}
}

func TestResolve_PromptErrorStopsResolution(t *testing.T) {
	a1 := newConflictAction("Zelda", 1, "default")
	a2 := newConflictAction("Metroid", 2, "default")
	plan := buildPlan(a1, a2)

	wantErr := errors.New("boom")
	calls := 0
	prompt := func(info ConflictInfo) (model.ConflictResolution, error) {
		calls++
		return "", wantErr
	}

	err := Resolve(plan.Conflicts(), PolicyAsk, prompt)
	if err == nil {
		t.Fatal("expected an error")
	}
	if calls != 1 {
		t.Errorf("expected prompt to stop after the first error, called %d times", calls)
	}
	// Neither action should have been mutated.
	if plan.Actions[0].Conflict.Resolution != model.ResolutionPending {
		t.Errorf("Zelda's resolution should remain pending after a prompt error, got %v", plan.Actions[0].Conflict.Resolution)
	}
}

func TestResolve_PromptReturnsInvalidResolution(t *testing.T) {
	conflict := newConflictAction("Zelda", 1, "default")
	plan := buildPlan(conflict)

	prompt := func(info ConflictInfo) (model.ConflictResolution, error) {
		return model.ResolutionPending, nil // not a real choice
	}

	if err := Resolve(plan.Conflicts(), PolicyAsk, prompt); err == nil {
		t.Fatal("expected an error when the prompt returns ResolutionPending")
	}
}

func TestApply_NilConflict(t *testing.T) {
	action := newNonConflictAction(model.DecisionUpload, "Mario")
	if err := Apply(action, model.ResolutionKeepLocal); err == nil {
		t.Fatal("expected an error applying a resolution to an action with no Conflict")
	}
}

func TestApply_NilAction(t *testing.T) {
	if err := Apply(nil, model.ResolutionKeepLocal); err == nil {
		t.Fatal("expected an error applying a resolution to a nil action")
	}
}

// TestDecide_UnknownPolicyHitsDefaultBranch exercises decide's default
// switch case directly. Resolve itself can never reach it (it rejects an
// invalid policy via policy.Valid() before ever calling decide), but decide
// is unexported and in the same package, so we can call it straight with a
// policy value that isn't one of the four known constants -- covering the
// defensive default branch honestly rather than leaving it to a `default:`
// comment's word alone.
func TestDecide_UnknownPolicyHitsDefaultBranch(t *testing.T) {
	action := newConflictAction("Zelda", 1, "default")
	_, err := decide(action, ResolutionPolicy("yolo"), nil)
	if err == nil {
		t.Fatal("expected an error from decide's default branch for an unknown policy")
	}
}

func TestParsePolicy(t *testing.T) {
	cases := map[string]ResolutionPolicy{
		"":            PolicyAsk,
		"ask":         PolicyAsk,
		"keep-local":  PolicyKeepLocal,
		"keep-remote": PolicyKeepRemote,
		"skip":        PolicySkip,
	}
	for in, want := range cases {
		got, err := ParsePolicy(in)
		if err != nil {
			t.Errorf("ParsePolicy(%q): unexpected error: %v", in, err)
		}
		if got != want {
			t.Errorf("ParsePolicy(%q) = %q, want %q", in, got, want)
		}
	}

	if _, err := ParsePolicy("nonsense"); err == nil {
		t.Error("expected an error for an unknown --on-conflict value")
	}
}
