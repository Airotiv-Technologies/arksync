package tui

import "strings"

// knownCommands is the universe matchCommands suggests from: every full
// invocation the shell understands (SHE01.3). "config" has four distinct
// subcommands, each listed separately — a bare "config" isn't itself
// runnable, so it isn't offered as a suggestion.
var knownCommands = []string{
	"sync",
	"keep-local-all",
	"keep-remote-all",
	"skip-all",
	"config show",
	"config init",
	"config set-token",
	"config users",
	"devices",
	"version",
	"help",
	"quit",
}

// matchCommands returns the entries of universe containing query as a
// case-insensitive substring — not just a prefix, per the user's explicit
// request during brainstorming. Prefix matches are ranked first (the
// common case: typing the start of what you want), then substring-only
// matches in universe's original order. Returns nil for an empty query or
// no match, so there's nothing to show.
func matchCommands(query string, universe []string) []string {
	if query == "" {
		return nil
	}
	q := strings.ToLower(query)

	var prefixMatches, substringMatches []string
	for _, entry := range universe {
		lower := strings.ToLower(entry)
		switch {
		case strings.HasPrefix(lower, q):
			prefixMatches = append(prefixMatches, entry)
		case strings.Contains(lower, q):
			substringMatches = append(substringMatches, entry)
		}
	}

	if prefixMatches == nil && substringMatches == nil {
		return nil
	}
	return append(prefixMatches, substringMatches...)
}
