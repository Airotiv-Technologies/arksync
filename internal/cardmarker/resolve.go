package cardmarker

import (
	"fmt"
	"strings"

	"arksync/internal/rommclient"
)

// Resolution is ResolveCardOwners' outcome — see its doc comment for the
// full decision table.
type Resolution struct {
	// Usernames is who MAR01.4 should sync, once resolved. Empty when
	// NeedsPrompt is true (nothing settled yet) or when cfg hasn't opted
	// into multi-account support at all (len(cfg.Accounts) == 0) — that
	// legacy case has no "owner" concept for this package to resolve;
	// callers should fall back to their pre-MAR01 single-account behavior
	// completely unchanged (see ResolveCardOwners' doc comment).
	Usernames []string

	// NeedsPrompt is true when neither an explicit request, the card's
	// marker, nor cfg's own ResolveSyncAccount could settle this
	// automatically: the caller must ask interactively (MAR01.3's
	// multi-select, with an "all" shortcut) and then call Save with the
	// answer. PromptCandidates is what to build that prompt from.
	NeedsPrompt      bool
	PromptCandidates []rommclient.Account

	// FromMarker is true when Usernames came from the card's own marker
	// file rather than from cfg's existing single/active-account
	// resolution.
	FromMarker bool

	// Warnings surfaces a corrupt/unusable marker file, or a marker naming
	// usernames this installation has no usable local account for, without
	// making the whole resolution fail — callers should print these (e.g.
	// as "warning: ...") rather than treat them as fatal.
	Warnings []string
}

// Multi is a convenience for callers that just need to know whether
// Usernames names more than one person — MAR01.4's per-user loop vs. the
// single pre-MAR01 run.
func (r Resolution) Multi() bool {
	return len(r.Usernames) > 1
}

// ResolveCardOwners decides which RomM account(s) should be synced for the
// card at cardRoot, implementing MAR01.2's decision table:
//
//  1. cfg hasn't opted into multi-account support at all
//     (len(cfg.Accounts) == 0): there is no "owner" concept — return the
//     zero Resolution, which callers must recognize as "do exactly what you
//     did before MAR01, using cfg.Token directly."
//  2. requestedUsername is set (the existing --account/-account flag): it
//     wins outright, same as Config.ResolveSyncAccount's own "explicit
//     request is never silently substituted" rule — and bypasses the
//     marker entirely, for exactly one run.
//  3. The card has a marker naming at least one username this installation
//     has a usable account for: those usernames win (FromMarker = true),
//     regardless of what cfg.ResolveSyncAccount("") would have picked on
//     its own — the marker is this card's own, portable answer, more
//     specific than this installation's general default.
//  4. No usable marker: fall back to the existing
//     cfg.ResolveSyncAccount("") (today's exact "1 account = automatic, a
//     persisted default = automatic" behavior).
//  5. Still unresolved: NeedsPrompt.
//
// This function does no I/O beyond reading the marker file (via Load); it
// never writes one — see Save for persisting a prompt's answer (MAR01.2's
// "the answer writes the marker" step).
func ResolveCardOwners(cardRoot string, cfg *rommclient.Config, requestedUsername string) (Resolution, error) {
	if len(cfg.Accounts) == 0 {
		return Resolution{}, nil
	}
	if requestedUsername != "" {
		return Resolution{Usernames: []string{requestedUsername}}, nil
	}

	var warnings []string
	marker, err := Load(cardRoot)
	if err != nil {
		warnings = append(warnings, fmt.Sprintf("card marker: %v (ignoring, falling back to account resolution)", err))
		marker = nil
	}

	if marker != nil {
		usable := make(map[string]bool, len(cfg.Accounts))
		for _, a := range cfg.UsableAccounts() {
			usable[a.Username] = true
		}
		var owners, unusable []string
		for _, u := range UsernamesOf(marker) {
			if usable[u] {
				owners = append(owners, u)
			} else {
				unusable = append(unusable, u)
			}
		}
		if len(unusable) > 0 {
			warnings = append(warnings, fmt.Sprintf(
				"this card's marker also names %s, but no usable local account matches; run `arksync config users` to add a token for them",
				strings.Join(unusable, ", "),
			))
		}
		if len(owners) > 0 {
			return Resolution{Usernames: owners, FromMarker: true, Warnings: warnings}, nil
		}
		warnings = append(warnings, "this card has a marker, but it names no usable local account; falling back to account resolution")
	}

	if acct, ok := cfg.ResolveSyncAccount(""); ok {
		return Resolution{Usernames: []string{acct.Username}, Warnings: warnings}, nil
	}

	return Resolution{
		NeedsPrompt:      true,
		PromptCandidates: cfg.UsableAccounts(),
		Warnings:         warnings,
	}, nil
}
