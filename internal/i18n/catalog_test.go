package i18n

import (
	"reflect"
	"sort"
	"testing"
)

// TestCatalog_Completeness guards against an orphaned/missing translation:
// every locale must set every field English sets, and set nothing English
// leaves at its zero value. A struct literal that typos a field name is
// already a compile error (that's the whole point of a struct catalog over a
// map); what this catches is a field quietly left unset (empty string) when
// a new key is added to Catalog but a translation file isn't updated.
func TestCatalog_Completeness(t *testing.T) {
	locales := map[Lang]*Catalog{
		English:    &en,
		Portuguese: &pt,
		French:     &fr,
		German:     &de,
		Japanese:   &ja,
	}
	for _, l := range Supported() {
		if _, ok := locales[l]; !ok {
			t.Errorf("Supported() lists %q but catalog_test.go's locales map doesn't know it", l)
		}
	}

	refType := reflect.TypeOf(Catalog{})
	for l, cat := range locales {
		v := reflect.ValueOf(*cat)
		for i := 0; i < refType.NumField(); i++ {
			field := refType.Field(i)
			if v.Field(i).String() == "" {
				t.Errorf("locale %q: field %s is empty", l, field.Name)
			}
		}
	}
}

// fmtVerbs extracts every fmt placeholder from s, normalized to just its
// verb letter (so "%[2]s" and "%s" both record as "s") but keeping a count
// per verb letter, order-independent — a translation is free to reorder
// placeholders (e.g. via explicit argument indices) to fit the target
// language's grammar, as long as it uses the same verb for the same
// argument index somewhere. "%%" (a literal percent sign, not a
// placeholder) is excluded.
func fmtVerbs(s string) map[byte]int {
	counts := map[byte]int{}
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			continue
		}
		j := i + 1
		if j < len(s) && s[j] == '%' {
			i = j // literal "%%": not a placeholder, skip both bytes
			continue
		}
		if j < len(s) && s[j] == '[' {
			for j < len(s) && s[j] != ']' {
				j++
			}
			j++ // skip the ']'
		}
		if j < len(s) {
			counts[s[j]]++
			i = j
		}
	}
	return counts
}

func verbCountsEqual(a, b map[byte]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// TestCatalog_VerbParity checks every locale's field uses the same set of
// fmt verbs (by letter and count, not position — see fmtVerbs) as English's
// own field. A translation that drops a %s, turns a %d into a %s, or
// duplicates a placeholder would otherwise only surface at runtime, as a
// "%!s(MISSING)"/"%!s(int=5)" artifact in the rendered text or (for a %w
// used outside fmt.Errorf) a broken error chain — this catches it at test
// time instead, across all five locales at once.
func TestCatalog_VerbParity(t *testing.T) {
	locales := map[Lang]*Catalog{
		Portuguese: &pt,
		French:     &fr,
		German:     &de,
		Japanese:   &ja,
	}

	refType := reflect.TypeOf(Catalog{})
	enVal := reflect.ValueOf(en)

	var names []Lang
	for l := range locales {
		names = append(names, l)
	}
	sort.Slice(names, func(i, j int) bool { return names[i] < names[j] })

	for _, l := range names {
		cat := locales[l]
		v := reflect.ValueOf(*cat)
		for i := 0; i < refType.NumField(); i++ {
			field := refType.Field(i)
			wantVerbs := fmtVerbs(enVal.Field(i).String())
			gotVerbs := fmtVerbs(v.Field(i).String())
			if !verbCountsEqual(wantVerbs, gotVerbs) {
				t.Errorf("locale %q field %s: fmt verbs %v, want %v (English: %q, got: %q)",
					l, field.Name, gotVerbs, wantVerbs, enVal.Field(i).String(), v.Field(i).String())
			}
		}
	}
}

// TestParseLang covers the flag/env resolution rules: bare codes, case
// insensitivity, region/script subtags, and the unset-vs-invalid distinction
// ParseLang's doc comment promises.
func TestParseLang(t *testing.T) {
	cases := []struct {
		in     string
		want   Lang
		wantOK bool
	}{
		{"", Default, false},
		{"  ", Default, false},
		{"en", English, true},
		{"EN", English, true},
		{"pt", Portuguese, true},
		{"PT-BR", Portuguese, true},
		{"pt_PT", Portuguese, true},
		{"fr", French, true},
		{"fr-FR", French, true},
		{"de", German, true},
		{"de_DE.UTF-8", German, true},
		{"ja", Japanese, true},
		{"ja-JP", Japanese, true},
		{"xx", Default, false},
		{"klingon", Default, false},
	}
	for _, c := range cases {
		got, ok := ParseLang(c.in)
		if got != c.want || ok != c.wantOK {
			t.Errorf("ParseLang(%q) = (%q, %v), want (%q, %v)", c.in, got, ok, c.want, c.wantOK)
		}
	}
}

// TestName covers Name's own-language lookup for every supported language
// plus its bare-code fallback for an unsupported one.
func TestName(t *testing.T) {
	cases := []struct {
		lang Lang
		want string
	}{
		{English, "English"},
		{Portuguese, "Português"},
		{French, "Français"},
		{German, "Deutsch"},
		{Japanese, "日本語"},
		{Lang("zz"), "zz"}, // not in Supported(): falls back to the bare code
	}
	for _, c := range cases {
		if got := Name(c.lang); got != c.want {
			t.Errorf("Name(%q) = %q, want %q", c.lang, got, c.want)
		}
	}
}

// TestSetLangAndT covers the global SetLang/T/CurrentLang seam: T() always
// reflects the last SetLang call, and an unsupported Lang falls back to
// English rather than a wall of empty strings.
func TestSetLangAndT(t *testing.T) {
	defer SetLang(Default) // restore so other tests in this package/process aren't affected

	SetLang(Portuguese)
	if CurrentLang() != Portuguese {
		t.Fatalf("CurrentLang() = %q, want %q", CurrentLang(), Portuguese)
	}
	if T().Yes != pt.Yes {
		t.Fatalf("T().Yes = %q, want the Portuguese catalog's %q", T().Yes, pt.Yes)
	}

	SetLang(Lang("xx"))
	if T() != &en {
		t.Fatal("SetLang with an unsupported Lang must fall back to the English catalog")
	}

	SetLang(English)
	if T() != &en {
		t.Fatal("SetLang(English) must select the English catalog")
	}
}

// TestForLang_EveryLocale drives forLang directly (via SetLang, its only
// caller) for every supported language plus the unsupported-fallback case,
// so each of its switch branches — not just Portuguese/English, which
// TestSetLangAndT already exercises — is covered.
func TestForLang_EveryLocale(t *testing.T) {
	defer SetLang(Default)

	cases := []struct {
		lang Lang
		want *Catalog
	}{
		{English, &en},
		{Portuguese, &pt},
		{French, &fr},
		{German, &de},
		{Japanese, &ja},
		{Lang("zz"), &en}, // unsupported: falls back to English
	}
	for _, c := range cases {
		SetLang(c.lang)
		if got := T(); got != c.want {
			t.Errorf("forLang(%q) via SetLang/T = %p, want %p", c.lang, got, c.want)
		}
	}
}
