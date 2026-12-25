package conflict

import (
	"bufio"
	"fmt"
	"io"
	"strings"
	"time"

	"arksync/internal/i18n"
	"arksync/internal/model"
)

// ConflictInfo is everything PromptFunc needs to describe one conflict to a
// user, deliberately excluding anything hash- or protocol-shaped (no
// ContentHash, no RomID, no SyncDecision string) — per TODO-CONTEXT.md's
// RES01 bar ("clear enough for someone non-technical to understand what and
// why before choosing"), a prompt should never need to show
// "content_hash mismatch"; it should say "this game was played on both
// sides since the last sync."
type ConflictInfo struct {
	// Game and Platform are human-readable display names (see
	// model.Conflict.Game's own doc comment).
	Game     string
	Platform string

	// LocalModifiedAt and RemoteModifiedAt are each side's last-changed
	// time, for a plain "last played/changed" comparison — not hashes.
	LocalModifiedAt  time.Time
	RemoteModifiedAt time.Time
}

// NewConflictInfo extracts the display-safe subset of action's
// model.Conflict. Panics only if action.Conflict is nil, which would be a
// caller bug (every action this package is ever handed via
// model.SyncPlan.Conflicts() has a non-nil Conflict by construction).
func NewConflictInfo(action *model.SyncAction) ConflictInfo {
	c := action.Conflict
	return ConflictInfo{
		Game:             c.Game,
		Platform:         c.Platform,
		LocalModifiedAt:  c.LocalSave.ModifiedAt,
		RemoteModifiedAt: c.RemoteModifiedAt,
	}
}

// DescribeConflict renders a plain-language explanation of one conflict:
// what happened and why the user is being asked, with both sides'
// last-changed times and no hash/decision jargon. Used by TerminalPrompt
// and available standalone for a future GUI's conflict detail view
// (RES01.3) to render identical facts to the CLI's.
func DescribeConflict(info ConflictInfo) string {
	t := i18n.T()
	var b strings.Builder
	fmt.Fprintf(&b, t.ConflictPlayedOnBothFmt, info.Game, info.Platform)
	fmt.Fprintf(&b, t.ConflictLocalChangedFmt, formatTime(info.LocalModifiedAt))
	fmt.Fprintf(&b, t.ConflictRemoteChangedFmt, formatTime(info.RemoteModifiedAt))
	b.WriteString(t.ConflictOverwriteNote)
	return b.String()
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return i18n.T().ConflictTimeUnknown
	}
	return i18n.FormatDateTime(i18n.CurrentLang(), t.Local())
}

// TerminalPrompt returns a PromptFunc that presents one conflict on out and
// reads the user's choice from in, re-prompting on invalid input until it
// gets 1, 2, or 3 (or an input error, which it returns immediately). This
// is RES01.2's interactive-by-default CLI flow; LIN01 is expected to wire
// this (or an equivalent) to os.Stdin/os.Stdout for the real `ask` policy,
// and tests exercise it against an in-memory io.Reader/io.Writer instead of
// real stdin/stdout.
func TerminalPrompt(in io.Reader, out io.Writer) PromptFunc {
	scanner := bufio.NewScanner(in)
	return func(info ConflictInfo) (model.ConflictResolution, error) {
		t := i18n.T()
		fmt.Fprintln(out)
		fmt.Fprint(out, DescribeConflict(info))
		fmt.Fprintln(out, t.ConflictWhatToDo)
		fmt.Fprintln(out, t.ConflictOptionKeepLocal)
		fmt.Fprintln(out, t.ConflictOptionKeepRemote)
		fmt.Fprintln(out, t.ConflictOptionSkip)

		for {
			fmt.Fprint(out, "> ")
			if !scanner.Scan() {
				if err := scanner.Err(); err != nil {
					return "", fmt.Errorf("conflict: reading answer: %w", err)
				}
				return "", fmt.Errorf("conflict: no answer given (input closed)")
			}
			switch strings.TrimSpace(scanner.Text()) {
			case "1":
				return model.ResolutionKeepLocal, nil
			case "2":
				return model.ResolutionKeepRemote, nil
			case "3":
				return model.ResolutionSkip, nil
			default:
				fmt.Fprintln(out, t.ConflictInvalidChoice)
			}
		}
	}
}
