package tui

import (
	"strings"
	"testing"
)

func TestRunInitial_BlankLine_DoesNothing(t *testing.T) {
	m := New()

	m = m.RunInitial("   ")

	if m.transcriptContent != "" {
		t.Fatalf("expected no output for a blank initial line, got %q", m.transcriptContent)
	}
}

func TestRunInitial_RunsAndEchoesLikeASubmittedCommand(t *testing.T) {
	m := New()
	m.version = "v1.2.3"

	m = m.RunInitial("version")

	if !strings.Contains(m.transcriptContent, "> version") {
		t.Fatalf("transcript = %q, want it to echo the initial command", m.transcriptContent)
	}
	if !strings.Contains(m.transcriptContent, "arksync v1.2.3") {
		t.Fatalf("transcript = %q, want the version command's output", m.transcriptContent)
	}
	if got := m.history.Entries(); len(got) != 1 || got[0] != "version" {
		t.Fatalf("history = %v, want [\"version\"]", got)
	}
}

func TestWithHistory_SeedsNavigableHistory(t *testing.T) {
	m := New().WithHistory([]string{"sync", "devices"})

	got, ok := m.history.Prev()
	if !ok || got != "devices" {
		t.Fatalf("Prev() = %q, %v; want %q, true", got, ok, "devices")
	}
}

func TestHistoryEntries_ReflectsSubmittedCommands(t *testing.T) {
	m := New()
	m, _ = typeString(m, "sync")
	m, _ = m.submit()

	got := m.HistoryEntries()
	if len(got) != 1 || got[0] != "sync" {
		t.Fatalf("HistoryEntries() = %v, want [\"sync\"]", got)
	}
}
