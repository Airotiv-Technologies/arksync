// Package i18n is arksync's human-facing text catalog (INT02): English
// (default/canonical), Portuguese, French, German, and Japanese translations
// for the TUI (cmd/arksync/tui), the plain CLI's readable output
// (cmd/arksync's other files), and internal/conflict's user-facing prompts.
//
// Scope, deliberately: this package is never consulted by `--json` output
// (cmd/arksync/jsonout.go) or by exit codes (cmd/arksync/exitcode.go) — those
// are the machine interface and stay in English, structurally stable,
// regardless of which language a human picked for the interactive/readable
// surfaces. Command and flag names themselves (e.g. "sync", "--dry-run",
// "keep-local-all") are not translated either: they're the protocol a person
// types, not prose.
//
// Why a plain struct catalog instead of a message-catalog library like
// go-i18n (already an indirect dependency via bubbletea/Fyne, see go.mod):
// arksync has a few hundred fixed UI strings with simple %s/%d/%q
// placeholders across exactly five known locales, no runtime-loaded
// translation files, and no plural-sensitive ICU-style messages. A struct of
// exported string fields gives every call site compile-time safety (a typo'd
// field name is a build error, not a silently-empty runtime lookup), needs no
// file parsing/bundle loading at startup, and its completeness across
// locales is trivially checked by the reflection-based test in
// catalog_test.go. Promoting go-i18n to a direct dependency would add CLDR
// plural-rule machinery and a TOML/JSON loading layer this project has no
// use for yet; if arksync ever needs real pluralization rules or
// crowdsourced translation file workflows, that's the point to reconsider.
package i18n

import "strings"

// Lang identifies one of arksync's five supported UI languages.
type Lang string

// The five supported languages. English is explicitly the default (the
// user's own request for INT02): an unset flag/env var, or a value that
// doesn't resolve to one of these, falls back to it.
const (
	English    Lang = "en"
	Portuguese Lang = "pt"
	French     Lang = "fr"
	German     Lang = "de"
	Japanese   Lang = "ja"
)

// Default is arksync's default UI language when nothing else says
// otherwise.
const Default = English

// order lists every supported language, English first — Supported()'s
// result and the order completeness tests walk.
var order = []Lang{English, Portuguese, French, German, Japanese}

// Supported returns every supported language code, English first.
func Supported() []Lang {
	out := make([]Lang, len(order))
	copy(out, order)
	return out
}

// names gives each language its own name, in that language — used to build
// a one-line "available languages" hint (see FlagHelp in catalog.go) without
// hardcoding English names for languages that aren't English.
var names = map[Lang]string{
	English:    "English",
	Portuguese: "Português",
	French:     "Français",
	German:     "Deutsch",
	Japanese:   "日本語",
}

// Name returns l's own name, in that language (e.g. "Deutsch" for German) —
// falls back to the bare code for anything not in Supported().
func Name(l Lang) string {
	if n, ok := names[l]; ok {
		return n
	}
	return string(l)
}

// ParseLang resolves a flag/env value to one of the five supported
// languages. It accepts the bare two-letter code case-insensitively, and
// also a BCP-47-ish tag with a region/script subtag (e.g. "pt-BR", "en_US",
// "ja-JP") by matching on the primary subtag only, so a locale the OS/shell
// happens to export (e.g. $LANG=pt_PT.UTF-8-shaped values trimmed of their
// encoding suffix by the caller) still resolves to one of arksync's five
// catalogs instead of silently falling back.
//
// ok is false for an empty string (meaning "unset", not "invalid") or any
// value that still doesn't match a supported language; Lang is always
// Default in that case, so callers can use the returned value directly
// without a separate nil-check, while still being able to tell "unset" and
// "invalid" apart (e.g. to warn only about the latter).
func ParseLang(s string) (Lang, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Default, false
	}
	primary := s
	if i := strings.IndexAny(s, "-_."); i >= 0 {
		primary = s[:i]
	}
	primary = strings.ToLower(primary)
	for _, l := range order {
		if string(l) == primary {
			return l, true
		}
	}
	return Default, false
}
