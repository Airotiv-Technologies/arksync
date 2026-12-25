// INT02.4's language selection: a "--lang"/"-lang" flag (optionally
// "=value", like every other flag.FlagSet-style flag this CLI accepts)
// resolved before any other argument parsing, since it isn't owned by any
// one subcommand's own flag.FlagSet — same reason "--no-tui" is extracted
// up front in tui_route.go rather than registered on each subcommand.
package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"arksync/internal/i18n"
)

// langEnvVar is the environment variable ResolveLang falls back to when
// "--lang"/"-lang" isn't given on the command line.
const langEnvVar = "ARKSYNC_LANG"

// extractLangFlag scans args for "--lang"/"-lang" (bare followed by a
// value, or "=value"), returning its value (the last occurrence wins, same
// as flag.FlagSet's own behavior for a repeated flag) and args with every
// matched token removed — "--lang"/"-lang" isn't a flag any subcommand's own
// flag.FlagSet knows about, so leaving it in place would fail with "flag
// provided but not defined" the same way a stray "--no-tui" would (see
// stripNoTUIFlag).
func extractLangFlag(args []string) (value string, rest []string) {
	rest = make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--lang" || a == "-lang":
			if i+1 < len(args) {
				value = args[i+1]
				i++
			}
		case strings.HasPrefix(a, "--lang="):
			value = strings.TrimPrefix(a, "--lang=")
		case strings.HasPrefix(a, "-lang="):
			value = strings.TrimPrefix(a, "-lang=")
		default:
			rest = append(rest, a)
		}
	}
	return value, rest
}

// resolveLang settles which language the rest of this process run uses
// (INT02.4): an explicit "--lang"/"-lang" value wins outright; otherwise
// ARKSYNC_LANG; otherwise i18n.Default (English, per the user's explicit
// request). A value that doesn't match a supported language (see
// i18n.ParseLang) falls back to English too, with a one-line warning on
// stderr — always in English, deliberately: the requested language failed
// to resolve, so there is no "current language" yet to phrase the warning
// in. It also calls i18n.SetLang, so callers just need the returned flag
// value's "rest" to continue dispatching.
func resolveLang(flagValue string, stderr io.Writer) i18n.Lang {
	lang, ok := i18n.ParseLang(flagValue)
	if !ok && flagValue != "" {
		fmt.Fprintf(stderr, "arksync: unrecognized --lang %q, falling back to %s (supported: %s)\n",
			flagValue, i18n.Default, supportedLangList())
	}
	if !ok {
		lang, ok = i18n.ParseLang(os.Getenv(langEnvVar))
		if !ok && os.Getenv(langEnvVar) != "" {
			fmt.Fprintf(stderr, "arksync: unrecognized %s=%q, falling back to %s (supported: %s)\n",
				langEnvVar, os.Getenv(langEnvVar), i18n.Default, supportedLangList())
		}
	}
	i18n.SetLang(lang)
	return lang
}

// supportedLangList renders i18n.Supported() as a comma-separated list for
// resolveLang's fallback warnings.
func supportedLangList() string {
	langs := i18n.Supported()
	names := make([]string, len(langs))
	for i, l := range langs {
		names[i] = string(l)
	}
	return strings.Join(names, ", ")
}
