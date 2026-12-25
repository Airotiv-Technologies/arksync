package i18n

import (
	"fmt"
	"time"
)

// monthNames gives each locale's month names, January first — needed
// because Go's time.Format only ever renders English month names (its
// reference layout "Jan"/"January" has no locale awareness at all); this is
// the smallest amount of code that lets FormatDateTime show a real local
// month name instead of silently leaving every locale in English.
var monthNames = map[Lang][12]string{
	English: {
		"January", "February", "March", "April", "May", "June",
		"July", "August", "September", "October", "November", "December",
	},
	Portuguese: {
		"janeiro", "fevereiro", "março", "abril", "maio", "junho",
		"julho", "agosto", "setembro", "outubro", "novembro", "dezembro",
	},
	French: {
		"janvier", "février", "mars", "avril", "mai", "juin",
		"juillet", "août", "septembre", "octobre", "novembre", "décembre",
	},
	German: {
		"Januar", "Februar", "März", "April", "Mai", "Juni",
		"Juli", "August", "September", "Oktober", "November", "Dezember",
	},
	// Japanese dates conventionally use the numeric month (see
	// FormatDateTime's ja case below), so this entry exists only so every
	// locale has one (completeness) — it's never read.
	Japanese: {
		"1月", "2月", "3月", "4月", "5月", "6月",
		"7月", "8月", "9月", "10月", "11月", "12月",
	},
}

// FormatDateTime renders t in l's own conventional "clear enough for someone
// non-technical" date/time format — the same bar TODO-CONTEXT.md's RES01
// section sets for internal/conflict's DescribeConflict, now applied per
// language instead of assuming English phrasing (INT02). Callers pass
// t.Local() themselves if they want local-timezone display (this function
// just formats whatever Time it's given); internal/conflict's formatTime
// does that already.
func FormatDateTime(l Lang, t time.Time) string {
	months := monthNames[l]
	if months == [12]string{} {
		months = monthNames[English]
	}
	month := months[int(t.Month())-1]

	hour12 := t.Hour() % 12
	if hour12 == 0 {
		hour12 = 12
	}
	ampm := "AM"
	if t.Hour() >= 12 {
		ampm = "PM"
	}

	switch l {
	case Portuguese:
		return fmt.Sprintf("%d de %s de %d às %02d:%02d", t.Day(), month, t.Year(), t.Hour(), t.Minute())
	case French:
		return fmt.Sprintf("%d %s %d à %02d:%02d", t.Day(), month, t.Year(), t.Hour(), t.Minute())
	case German:
		return fmt.Sprintf("%d. %s %d um %02d:%02d", t.Day(), month, t.Year(), t.Hour(), t.Minute())
	case Japanese:
		return fmt.Sprintf("%d年%d月%d日 %02d:%02d", t.Year(), int(t.Month()), t.Day(), t.Hour(), t.Minute())
	default: // English
		return fmt.Sprintf("%s %d, %d at %d:%02d %s", month, t.Day(), t.Year(), hour12, t.Minute(), ampm)
	}
}
