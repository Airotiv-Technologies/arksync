package conflict

import (
	"fmt"

	"arksync/internal/model"
)

// ResolutionPolicy selects how Resolve handles every unresolved conflict it
// is given. The values intentionally mirror the CLI's planned
// --on-conflict=ask|keep-local|keep-remote|skip flag (RES01.2) one-to-one,
// but this package never parses a flag itself — LIN01 owns flag parsing and
// is expected to map its flag's string value onto one of these constants
// (ParsePolicy below does exactly that mapping, for LIN01 to reuse instead
// of re-deriving it).
type ResolutionPolicy string

const (
	// PolicyAsk means prompt the user once per conflict via the PromptFunc
	// given to Resolve. This is the CLI's interactive default (RES01.2) and
	// the shape a future GUI (RES01.3) drives too, with its own PromptFunc
	// implementation instead of a terminal one.
	PolicyAsk ResolutionPolicy = "ask"

	// PolicyKeepLocal resolves every conflict to model.ResolutionKeepLocal
	// without prompting — for scripted/unattended use (e.g. VIG01's
	// watcher calling sync without a human present).
	PolicyKeepLocal ResolutionPolicy = "keep-local"

	// PolicyKeepRemote resolves every conflict to model.ResolutionKeepRemote
	// without prompting.
	PolicyKeepRemote ResolutionPolicy = "keep-remote"

	// PolicySkip resolves every conflict to model.ResolutionSkip without
	// prompting: every conflicting save is left untouched on both sides and
	// will be offered again on a future sync.
	PolicySkip ResolutionPolicy = "skip"
)

// Valid reports whether p is one of the known ResolutionPolicy values.
func (p ResolutionPolicy) Valid() bool {
	switch p {
	case PolicyAsk, PolicyKeepLocal, PolicyKeepRemote, PolicySkip:
		return true
	default:
		return false
	}
}

// ParsePolicy maps a CLI-style flag value onto a ResolutionPolicy. It is a
// thin convenience for LIN01 (which owns actual flag parsing/registration)
// so the string spelling of --on-conflict's values lives in exactly one
// place. An empty string is treated as "ask" (the documented interactive
// default), not an error.
func ParsePolicy(s string) (ResolutionPolicy, error) {
	if s == "" {
		return PolicyAsk, nil
	}
	p := ResolutionPolicy(s)
	if !p.Valid() {
		return "", fmt.Errorf("conflict: unknown --on-conflict value %q (want one of: ask, keep-local, keep-remote, skip)", s)
	}
	return p, nil
}

// PromptFunc asks the user to resolve one conflict and returns their
// choice. It is the seam that keeps this package UI-agnostic and testable
// without real stdin/stdout: the CLI (RES01.2) supplies TerminalPrompt (or
// its own), a future GUI (RES01.3) supplies one backed by a dialog/button
// click, and tests supply a fake that returns a canned answer.
//
// A PromptFunc must return one of model.ResolutionKeepLocal,
// model.ResolutionKeepRemote, or model.ResolutionSkip — never
// model.ResolutionPending (Resolve treats that, or any other value, as an
// error rather than silently leaving the conflict unresolved).
type PromptFunc func(info ConflictInfo) (model.ConflictResolution, error)

// Resolve walks conflicts (as returned by model.SyncPlan.Conflicts()) and
// resolves each one according to policy, mutating the underlying
// model.SyncPlan in place (the slice holds pointers that alias the plan —
// see model.SyncPlan.Conflicts's own doc comment). After Resolve returns
// with a nil error, every action in conflicts has its Conflict.Resolution
// set to something other than model.ResolutionPending, and its
// Decision/Status adapted so internal/syncengine's Execute will act on it
// correctly (see this package's doc comment for the exact mapping).
//
// policy == PolicyAsk requires a non-nil prompt; every other policy ignores
// prompt entirely (it may be nil) since the resolution is already decided
// without asking anyone.
//
// Resolve stops and returns the first error it encounters (an invalid
// policy, a nil prompt under PolicyAsk, a prompt error, or a prompt
// returning an unrecognized resolution) — any conflicts already resolved
// before the error keep their resolution; conflicts not yet reached are
// left exactly as given (still ResolutionPending), so a caller can inspect
// plan.Conflicts() again after a partial failure to see what's left.
func Resolve(conflicts []*model.SyncAction, policy ResolutionPolicy, prompt PromptFunc) error {
	if !policy.Valid() {
		return fmt.Errorf("conflict: unknown resolution policy %q", string(policy))
	}
	if policy == PolicyAsk && prompt == nil {
		return fmt.Errorf("conflict: PolicyAsk requires a non-nil PromptFunc")
	}

	for _, action := range conflicts {
		resolution, err := decide(action, policy, prompt)
		if err != nil {
			return err
		}
		if err := Apply(action, resolution); err != nil {
			return err
		}
	}
	return nil
}

func decide(action *model.SyncAction, policy ResolutionPolicy, prompt PromptFunc) (model.ConflictResolution, error) {
	switch policy {
	case PolicyKeepLocal:
		return model.ResolutionKeepLocal, nil
	case PolicyKeepRemote:
		return model.ResolutionKeepRemote, nil
	case PolicySkip:
		return model.ResolutionSkip, nil
	case PolicyAsk:
		resolution, err := prompt(NewConflictInfo(action))
		if err != nil {
			return "", fmt.Errorf("conflict: prompting for %q: %w", action.Game, err)
		}
		return resolution, nil
	default:
		// Unreachable: policy.Valid() was already checked by Resolve.
		return "", fmt.Errorf("conflict: unknown resolution policy %q", string(policy))
	}
}

// Apply sets action's conflict resolution and adapts its Decision/Status so
// internal/syncengine's Execute acts on it correctly (see this package's
// doc comment for the exact mapping and why it's done this way). It is
// exported separately from Resolve so a GUI's single "keep this version"
// button click (RES01.3), or a test, can apply one resolution directly
// without going through Resolve's whole-slice/single-policy loop.
//
// Apply returns an error if action has no pending conflict to resolve
// (action.Conflict == nil) or resolution is not one of the three real
// choices (model.ResolutionPending is rejected too — a prompt or caller
// must make an actual decision, not leave it pending).
func Apply(action *model.SyncAction, resolution model.ConflictResolution) error {
	if action == nil || action.Conflict == nil {
		return fmt.Errorf("conflict: action has no pending conflict to resolve")
	}

	switch resolution {
	case model.ResolutionKeepLocal:
		action.Conflict.Resolution = resolution
		action.Decision = model.DecisionUpload
	case model.ResolutionKeepRemote:
		action.Conflict.Resolution = resolution
		action.Decision = model.DecisionDownload
	case model.ResolutionSkip:
		action.Conflict.Resolution = resolution
		action.Status = model.ActionSkipped
		action.Err = "left unresolved by user choice; will be offered again on a future sync"
	default:
		return fmt.Errorf("conflict: %q is not a resolution a user can choose (want keep_local, keep_remote, or skip)", string(resolution))
	}
	return nil
}
