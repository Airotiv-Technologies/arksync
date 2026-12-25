package i18n

import (
	"strings"
	"testing"
	"time"
)

func TestFormatDateTime_EveryLocaleProducesNonEmptyDistinctText(t *testing.T) {
	sample := time.Date(2026, time.March, 5, 15, 4, 0, 0, time.UTC)
	seen := map[string]Lang{}
	for _, l := range Supported() {
		out := FormatDateTime(l, sample)
		if out == "" {
			t.Errorf("FormatDateTime(%q, ...) returned an empty string", l)
		}
		if other, ok := seen[out]; ok {
			t.Errorf("FormatDateTime(%q, ...) = %q, identical to locale %q's output — expected each locale to render its own month name/word order", l, out, other)
		}
		seen[out] = l
	}
}

func TestFormatDateTime_EnglishMatchesOriginalLayout(t *testing.T) {
	sample := time.Date(2026, time.October, 20, 18, 30, 0, 0, time.UTC)
	got := FormatDateTime(English, sample)
	want := sample.Format("Jan 2, 2006 at 3:04 PM")
	// FormatDateTime spells the month out in full ("October") rather than
	// abbreviated ("Oct") — compare the rest of the shape instead of an exact
	// match.
	if !strings.Contains(got, "20, 2026 at 6:30 PM") {
		t.Errorf("FormatDateTime(English, ...) = %q, want it to contain the day/year/time portion of %q", got, want)
	}
}

func TestFormatDateTime_JapaneseUsesNumericMonth(t *testing.T) {
	sample := time.Date(2026, time.March, 5, 9, 5, 0, 0, time.UTC)
	got := FormatDateTime(Japanese, sample)
	want := "2026年3月5日 09:05"
	if got != want {
		t.Errorf("FormatDateTime(Japanese, ...) = %q, want %q", got, want)
	}
}

// TestFormatDateTime_UnsupportedLangFallsBackToEnglishMonths covers the
// defensive "no monthNames entry for this Lang" branch: a Lang that isn't
// one of the five Supported() values (so not in the monthNames map at all)
// must still render using English month names and the English layout
// (falling through the switch's default case too), rather than leaving the
// month blank.
func TestFormatDateTime_UnsupportedLangFallsBackToEnglishMonths(t *testing.T) {
	sample := time.Date(2026, time.March, 5, 15, 4, 0, 0, time.UTC)
	got := FormatDateTime(Lang("zz"), sample)
	want := FormatDateTime(English, sample)
	if got != want {
		t.Errorf("FormatDateTime(unsupported lang, ...) = %q, want it to fall back to English's %q", got, want)
	}
}

// TestFormatDateTime_EnglishMidnightIs12AM covers the hour12 == 0 ->12
// wraparound branch (English is the only locale that renders a 12-hour
// clock with AM/PM) — every other FormatDateTime test uses an afternoon
// sample, which never exercises this.
func TestFormatDateTime_EnglishMidnightIs12AM(t *testing.T) {
	sample := time.Date(2026, time.March, 5, 0, 7, 0, 0, time.UTC)
	got := FormatDateTime(English, sample)
	want := "March 5, 2026 at 12:07 AM"
	if got != want {
		t.Errorf("FormatDateTime(English, midnight) = %q, want %q", got, want)
	}
}

// TestFormatDateTime_EnglishMorningIsAM covers the ampm == "AM" branch
// (every other English-locale test above uses a PM sample).
func TestFormatDateTime_EnglishMorningIsAM(t *testing.T) {
	sample := time.Date(2026, time.March, 5, 9, 15, 0, 0, time.UTC)
	got := FormatDateTime(English, sample)
	want := "March 5, 2026 at 9:15 AM"
	if got != want {
		t.Errorf("FormatDateTime(English, morning) = %q, want %q", got, want)
	}
}
