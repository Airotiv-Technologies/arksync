package gui

import (
	"errors"
	"strings"
	"testing"

	"arksync/internal/model"
)

func TestFormatCardStatus_Detected(t *testing.T) {
	got := formatCardStatus("/mnt/EASYROMS", nil)
	if !strings.Contains(got, "/mnt/EASYROMS") {
		t.Fatalf("expected the path in the message, got %q", got)
	}
	if strings.Contains(strings.ToLower(got), "easyroms card") {
		t.Fatalf("expected no raw EASYROMS jargon, got %q", got)
	}
}

func TestFormatCardStatus_NotDetected(t *testing.T) {
	got := formatCardStatus("", errors.New("could not find an EASYROMS card: /dev/x does not exist or is not a symlink"))
	if strings.Contains(got, "symlink") {
		t.Fatalf("expected the raw technical detection error not to leak through, got %q", got)
	}
	if got == "" {
		t.Fatal("expected a non-empty plain-language message")
	}
}

func TestFormatSyncSummary_NothingToSync(t *testing.T) {
	got := formatSyncSummary(0, 0, 0)
	if !strings.Contains(got, "Não havia nada para sincronizar") {
		t.Fatalf("expected an explicit nothing-to-sync message, got %q", got)
	}
}

func TestFormatSyncSummary_WithResults(t *testing.T) {
	got := formatSyncSummary(3, 1, 2)
	for _, want := range []string{"3", "1", "2"} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected count %q in %q", want, got)
		}
	}
	if strings.Contains(got, "Succeeded") || strings.Contains(got, "Failed") || strings.Contains(got, "Skipped") {
		t.Fatalf("expected no raw English technical labels, got %q", got)
	}
}

func TestFormatSyncError_IncludesUnderlyingDetail(t *testing.T) {
	err := errors.New("dial tcp: connection refused")
	got := formatSyncError(err)
	if !strings.Contains(got, "connection refused") {
		t.Fatalf("expected underlying detail preserved, got %q", got)
	}
	if strings.HasPrefix(got, "Erro:") {
		t.Fatalf("expected a plain-language lead-in rather than a bare code-style prefix, got %q", got)
	}
}

func TestFormatActionStatus_KnownValues(t *testing.T) {
	cases := map[string]string{
		"succeeded": "sincronizado",
		"failed":    "falhou",
		"skipped":   "ignorado",
		"pending":   "pendente",
	}
	for in, want := range cases {
		if got := formatActionStatus(in); got != want {
			t.Errorf("formatActionStatus(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFormatActionStatus_UnknownPassesThrough(t *testing.T) {
	if got := formatActionStatus("something-new"); got != "something-new" {
		t.Errorf("expected unknown status to pass through unchanged, got %q", got)
	}
}

func TestActionStatusText_ExecutedStatusUsesFormatActionStatus(t *testing.T) {
	a := model.SyncAction{Status: model.ActionSucceeded}
	if got := actionStatusText(a); got != "sincronizado" {
		t.Errorf("actionStatusText(%+v) = %q, want %q", a, got, "sincronizado")
	}
}

func TestActionStatusText_UnresolvedConflictIsPorResolver(t *testing.T) {
	a := model.SyncAction{
		Decision: model.DecisionConflict,
		Conflict: &model.Conflict{Resolution: model.ResolutionPending},
	}
	if got := actionStatusText(a); got != "Por resolver" {
		t.Errorf("actionStatusText(%+v) = %q, want %q", a, got, "Por resolver")
	}
}

func TestActionStatusText_NotYetExecutedIsPendente(t *testing.T) {
	a := model.SyncAction{Decision: model.DecisionDownload}
	if got := actionStatusText(a); got != "Pendente" {
		t.Errorf("actionStatusText(%+v) = %q, want %q", a, got, "Pendente")
	}
}
