package gui

import (
	"fmt"
	"os/user"
	"strings"

	"arksync/internal/model"
)

// This file holds every plain-language, non-visual string the Sync
// Workspace and Session Logs screens show (INT01.5 — DOC-INT01.md section
// 6): no raw Go error text leaking into a user-facing label, no mixed
// English/Portuguese technical labels like "Succeeded/Failed/Skipped" or
// "EASYROMS card", and no jargon a non-technical person wouldn't recognize.
// Kept separate from workspace.go/logs.go (which only wire these strings
// into widgets) so the wording itself is unit-testable without any Fyne
// dependency.

// formatCardStatus renders the EASYROMS card's current detection state in
// plain language. A non-technical user doesn't know what "EASYROMS" means —
// they know it as "the R36S's memory card" — and doesn't need the raw
// detection error (a symlink/mount-point detail), only that the card isn't
// there and what to do about it.
func formatCardStatus(path string, err error) string {
	if err != nil {
		return "Cartão do R36S: não encontrado. Liga o cartão ao computador e tenta novamente."
	}
	return "Cartão do R36S: encontrado em " + redactUsername(path)
}

// redactUsername replaces the current OS account's username with the
// generic placeholder "user" wherever it appears as its own path segment
// (e.g. "/run/media/<username>/EASYROMS"), so the detected card path shown
// on screen doesn't leak the machine's real account name.
func redactUsername(path string) string {
	u, err := user.Current()
	if err != nil || u.Username == "" {
		return path
	}
	segments := strings.Split(path, "/")
	for i, seg := range segments {
		if seg == u.Username {
			segments[i] = "user"
		}
	}
	return strings.Join(segments, "/")
}

// formatSyncSummary renders one completed sync run's outcome counts in
// plain Portuguese instead of the raw "Succeeded/Failed/Skipped" labels.
// All-zero is its own case ("nothing to sync") rather than a summary line
// that reads like three silent zeros — Review Focus item 3 of
// PLAN-INT01.md Task 2: a plan with no actions must look deliberately
// "nothing to do," not like a broken/empty result.
func formatSyncSummary(succeeded, failed, skipped int) string {
	if succeeded == 0 && failed == 0 && skipped == 0 {
		return "Não havia nada para sincronizar — já estava tudo atualizado."
	}
	return fmt.Sprintf(
		"Sincronização concluída: %d sincronizado(s), %d com erro, %d ignorado(s)",
		succeeded, failed, skipped,
	)
}

// formatSyncError renders a sync run's failure as a plain-language lead-in
// sentence, with the underlying detail kept alongside it rather than
// hidden — it's not written in jargon-free prose itself (that would require
// recognizing and translating every possible underlying error, out of
// scope for this task), but it no longer reads as a bare "Erro:" code-style
// prefix.
func formatSyncError(err error) string {
	return fmt.Sprintf("Não foi possível sincronizar: %v", err)
}

// formatActionStatus renders one sync action's status
// (model.ActionStatus's string values, also how internal/syncengine's
// session-log JSON spells them) in plain Portuguese.
func formatActionStatus(status string) string {
	switch status {
	case "succeeded":
		return "sincronizado"
	case "failed":
		return "falhou"
	case "skipped":
		return "ignorado"
	case "pending":
		return "pendente"
	default:
		return status
	}
}

// actionStatusText renders one plan action's current state for the
// Workspace screen's live action list, before/during/after execution.
// a.Status is only populated by the plan executor (MOT01.2) — before a
// sync has reached this action, it's the zero value, so this fills in
// "Por resolver" (unresolved conflict) or "Pendente" (not yet executed)
// instead of formatActionStatus's bare default-case fallthrough on "".
func actionStatusText(a model.SyncAction) string {
	if a.Status != "" {
		return formatActionStatus(string(a.Status))
	}
	if a.Decision == model.DecisionConflict && a.Conflict != nil && a.Conflict.Resolution == model.ResolutionPending {
		return "Por resolver"
	}
	return "Pendente"
}
