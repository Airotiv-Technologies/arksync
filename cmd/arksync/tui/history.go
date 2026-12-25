package tui

// history is the shell's navigable command history (SHE01.3): ↑/↓ cycles
// through entries, newest first, the same way a shell history does. It's
// pure in-memory logic — loading/saving it to a file across sessions is
// historyStore's job, not this type's.
type history struct {
	entries []string
	// cursor indexes into entries counting back from the end: 0 means "not
	// browsing history" (a fresh/blank line), 1 means the newest entry, 2
	// the one before that, and so on up to len(entries).
	cursor int
}

// newHistory seeds a history from previously persisted entries (oldest
// first, the same order historyStore loads them in), or starts empty when
// seed is nil.
func newHistory(seed []string) *history {
	return &history{entries: append([]string(nil), seed...)}
}

// Add appends an entry and resets the browse cursor, exactly as pressing
// Enter on a real shell does. A repeat of the immediately previous entry is
// not stored again — scrolling through ten consecutive "sync"s is noise.
func (h *history) Add(entry string) {
	if n := len(h.entries); n > 0 && h.entries[n-1] == entry {
		h.cursor = 0
		return
	}
	h.entries = append(h.entries, entry)
	h.cursor = 0
}

// Prev moves one step further into the past and returns that entry. It
// reports false only when there is no history at all; at the oldest entry,
// it keeps returning that same entry rather than failing.
func (h *history) Prev() (string, bool) {
	if len(h.entries) == 0 {
		return "", false
	}
	if h.cursor < len(h.entries) {
		h.cursor++
	}
	return h.entries[len(h.entries)-h.cursor], true
}

// Next moves one step back toward the present. Moving past the newest
// entry returns "" (a blank line, like a real shell), still reporting true
// since that is a valid, meaningful position — false would mean "nothing to
// navigate at all," which isn't the case here.
func (h *history) Next() (string, bool) {
	if h.cursor == 0 {
		return "", len(h.entries) > 0
	}
	h.cursor--
	if h.cursor == 0 {
		return "", true
	}
	return h.entries[len(h.entries)-h.cursor], true
}

// Reset returns the browse cursor to "not browsing," as if the user had
// just started typing a brand new line.
func (h *history) Reset() {
	h.cursor = 0
}

// Entries returns every stored entry, oldest first — what historyStore
// persists to disk.
func (h *history) Entries() []string {
	return h.entries
}
