package tui

import "testing"

func TestHistory_PrevAfterAdd_ReturnsMostRecentFirst(t *testing.T) {
	h := newHistory(nil)
	h.Add("sync")
	h.Add("config show")

	got, ok := h.Prev()
	if !ok || got != "config show" {
		t.Fatalf("Prev() = %q, %v; want %q, true", got, ok, "config show")
	}

	got, ok = h.Prev()
	if !ok || got != "sync" {
		t.Fatalf("second Prev() = %q, %v; want %q, true", got, ok, "sync")
	}
}

func TestHistory_PrevAtOldestEntry_StaysThere(t *testing.T) {
	h := newHistory(nil)
	h.Add("sync")

	h.Prev()
	got, ok := h.Prev()
	if !ok || got != "sync" {
		t.Fatalf("Prev() past the oldest entry = %q, %v; want %q, true", got, ok, "sync")
	}
}

func TestHistory_PrevWithNoEntries_ReturnsFalse(t *testing.T) {
	h := newHistory(nil)

	if _, ok := h.Prev(); ok {
		t.Fatal("Prev() on empty history should return false")
	}
}

func TestHistory_NextAfterPrev_ReturnsTowardNewest(t *testing.T) {
	h := newHistory(nil)
	h.Add("sync")
	h.Add("config show")

	h.Prev() // -> "config show"
	h.Prev() // -> "sync"

	got, ok := h.Next()
	if !ok || got != "config show" {
		t.Fatalf("Next() = %q, %v; want %q, true", got, ok, "config show")
	}
}

func TestHistory_NextPastNewest_ReturnsEmptyLine(t *testing.T) {
	h := newHistory(nil)
	h.Add("sync")

	h.Prev() // -> "sync"
	got, ok := h.Next()
	if !ok || got != "" {
		t.Fatalf("Next() past the newest entry = %q, %v; want \"\", true (back to a blank line)", got, ok)
	}
}

func TestHistory_Reset_PutsCursorBackPastNewest(t *testing.T) {
	h := newHistory(nil)
	h.Add("sync")
	h.Prev()
	h.Reset()

	got, ok := h.Prev()
	if !ok || got != "sync" {
		t.Fatalf("Prev() after Reset = %q, %v; want %q, true", got, ok, "sync")
	}
}

func TestHistory_ConsecutiveDuplicatesNotStoredTwice(t *testing.T) {
	h := newHistory(nil)
	h.Add("sync")
	h.Add("sync")

	got, _ := h.Prev()
	if got != "sync" {
		t.Fatalf("Prev() = %q, want %q", got, "sync")
	}
	if n := len(h.Entries()); n != 1 {
		t.Fatalf("expected exactly one stored entry for consecutive duplicate Adds, got %d", n)
	}
}

func TestNewHistory_SeedsFromExistingEntries(t *testing.T) {
	h := newHistory([]string{"sync", "devices"})

	got, ok := h.Prev()
	if !ok || got != "devices" {
		t.Fatalf("Prev() = %q, %v; want %q, true", got, ok, "devices")
	}
}

// TestHistory_NextWithNoEntriesAtAll_ReturnsFalse covers Next's own
// "nothing to navigate at all" case — cursor is already 0 (never browsed)
// and there is no history at all, unlike
// TestHistory_NextPastNewest_ReturnsEmptyLine, which has entries.
func TestHistory_NextWithNoEntriesAtAll_ReturnsFalse(t *testing.T) {
	h := newHistory(nil)

	if _, ok := h.Next(); ok {
		t.Fatal("Next() on empty history should return false")
	}
}

func TestHistory_Entries_ReturnsAllInAddOrder(t *testing.T) {
	h := newHistory(nil)
	h.Add("sync")
	h.Add("devices")

	got := h.Entries()
	want := []string{"sync", "devices"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("Entries() = %v, want %v", got, want)
	}
}
