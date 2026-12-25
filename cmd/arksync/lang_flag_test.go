package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"arksync/internal/i18n"
)

func TestExtractLangFlag_BareFlagWithValue(t *testing.T) {
	value, rest := extractLangFlag([]string{"--lang", "pt", "sync"})
	if value != "pt" {
		t.Fatalf("value = %q, want pt", value)
	}
	if !slices.Equal(rest, []string{"sync"}) {
		t.Fatalf("rest = %v, want [sync]", rest)
	}
}

func TestExtractLangFlag_ShortBareFlagWithValue(t *testing.T) {
	value, rest := extractLangFlag([]string{"-lang", "ja", "version"})
	if value != "ja" {
		t.Fatalf("value = %q, want ja", value)
	}
	if !slices.Equal(rest, []string{"version"}) {
		t.Fatalf("rest = %v, want [version]", rest)
	}
}

func TestExtractLangFlag_EqualsForm(t *testing.T) {
	value, rest := extractLangFlag([]string{"--lang=de", "sync"})
	if value != "de" {
		t.Fatalf("value = %q, want de", value)
	}
	if !slices.Equal(rest, []string{"sync"}) {
		t.Fatalf("rest = %v, want [sync]", rest)
	}
}

func TestExtractLangFlag_ShortEqualsForm(t *testing.T) {
	value, rest := extractLangFlag([]string{"-lang=fr", "version"})
	if value != "fr" {
		t.Fatalf("value = %q, want fr", value)
	}
	if !slices.Equal(rest, []string{"version"}) {
		t.Fatalf("rest = %v, want [version]", rest)
	}
}

// TestExtractLangFlag_BareFlagAsLastArgument covers "--lang" given with no
// following value at all (i+1 >= len(args)): the token itself must still be
// dropped from rest (it isn't a real flag any subcommand's own FlagSet
// knows), even though there's nothing after it to use as a value.
func TestExtractLangFlag_BareFlagAsLastArgument(t *testing.T) {
	value, rest := extractLangFlag([]string{"sync", "--lang"})
	if value != "" {
		t.Fatalf("value = %q, want empty (no value followed --lang)", value)
	}
	if !slices.Equal(rest, []string{"sync"}) {
		t.Fatalf("rest = %v, want [sync] (--lang itself still removed)", rest)
	}
}

func TestExtractLangFlag_RepeatedFlag_LastOneWins(t *testing.T) {
	value, _ := extractLangFlag([]string{"--lang", "pt", "--lang", "ja"})
	if value != "ja" {
		t.Fatalf("value = %q, want ja (last occurrence wins)", value)
	}
}

func TestExtractLangFlag_NoLangFlag_PassesArgsThrough(t *testing.T) {
	value, rest := extractLangFlag([]string{"sync", "--json"})
	if value != "" {
		t.Fatalf("value = %q, want empty", value)
	}
	if !slices.Equal(rest, []string{"sync", "--json"}) {
		t.Fatalf("rest = %v, want args unchanged", rest)
	}
}

func TestResolveLang_ExplicitFlagWins(t *testing.T) {
	defer i18n.SetLang(i18n.Default)
	var stderr bytes.Buffer
	got := resolveLang("ja", &stderr)
	if got != i18n.Japanese {
		t.Fatalf("got %v, want Japanese", got)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want no warning for a valid --lang", stderr.String())
	}
}

func TestResolveLang_InvalidFlagValue_WarnsAndFallsBackToDefault(t *testing.T) {
	defer i18n.SetLang(i18n.Default)
	var stderr bytes.Buffer
	got := resolveLang("klingon", &stderr)
	if got != i18n.Default {
		t.Fatalf("got %v, want the default language", got)
	}
	if !strings.Contains(stderr.String(), "klingon") {
		t.Fatalf("stderr = %q, want it to mention the rejected value", stderr.String())
	}
	if !strings.Contains(stderr.String(), "en") {
		t.Fatalf("stderr = %q, want it to list supported languages", stderr.String())
	}
}

func TestResolveLang_NoFlag_FallsBackToEnvVar(t *testing.T) {
	defer i18n.SetLang(i18n.Default)
	t.Setenv(langEnvVar, "de")
	var stderr bytes.Buffer
	got := resolveLang("", &stderr)
	if got != i18n.German {
		t.Fatalf("got %v, want German from %s", got, langEnvVar)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want no warning for a valid env value", stderr.String())
	}
}

func TestResolveLang_NoFlag_InvalidEnvVar_WarnsAndFallsBackToDefault(t *testing.T) {
	defer i18n.SetLang(i18n.Default)
	t.Setenv(langEnvVar, "not-a-real-lang")
	var stderr bytes.Buffer
	got := resolveLang("", &stderr)
	if got != i18n.Default {
		t.Fatalf("got %v, want the default language", got)
	}
	if !strings.Contains(stderr.String(), langEnvVar) || !strings.Contains(stderr.String(), "not-a-real-lang") {
		t.Fatalf("stderr = %q, want it to mention %s and the rejected value", stderr.String(), langEnvVar)
	}
}

func TestResolveLang_NoFlagNoEnvVar_UsesDefault(t *testing.T) {
	defer i18n.SetLang(i18n.Default)
	t.Setenv(langEnvVar, "")
	var stderr bytes.Buffer
	got := resolveLang("", &stderr)
	if got != i18n.Default {
		t.Fatalf("got %v, want the default language", got)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want no warning when neither flag nor env var is set", stderr.String())
	}
}

func TestSupportedLangList_ListsEveryLanguageCommaSeparated(t *testing.T) {
	got := supportedLangList()
	for _, l := range i18n.Supported() {
		if !strings.Contains(got, string(l)) {
			t.Errorf("supportedLangList() = %q, missing %q", got, l)
		}
	}
	if !strings.Contains(got, ", ") {
		t.Errorf("supportedLangList() = %q, want a comma-separated list", got)
	}
}
