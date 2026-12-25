// Package gui implements the Fyne desktop frontend (INT01) over arksync's
// shared sync engine, alongside the existing CLI (cmd/arksync) and TUI
// (cmd/arksync/tui). See docs-work/DOC-INT01.md for the full design.
package gui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// fallbackTheme backs every arksyncTheme method this file doesn't override
// itself. It is deliberately theme.DarkTheme(), not theme.DefaultTheme():
// DefaultTheme() lazily consults the desktop's own system theme, which on
// Linux means opening and parsing a local $XDG_CONFIG_HOME/fyne/theme.json
// if one exists — and that file's Icons/Fonts entries can name an
// "http://"/"https://" URI, which Fyne's own URI-repository dispatch will
// then fetch with a real, unbounded, un-pinned HTTP(S) request, completely
// outside rommclient's HTTP client and every TLS/timeout/size-limit rule in
// SECURITY.md §2/§6 (see docs-work/SEC02-REPORT.md finding #4).
// theme.DarkTheme() builds a plain built-in theme directly, with no such
// lookup — also a better fit than DefaultTheme() regardless, since this app
// always renders the one fixed dark design DOC-INT01.md section 4
// specifies, never following the desktop's light/dark preference.
var fallbackTheme = theme.DarkTheme()

// arksyncTheme is a dark, near-black theme with an emerald primary color
// (DOC-INT01.md section 4). It overrides only the colors the design spec
// calls out and delegates everything else — icons, fonts, sizes, and any
// other color name — to fallbackTheme.
type arksyncTheme struct{}

var _ fyne.Theme = arksyncTheme{}

func (arksyncTheme) Color(name fyne.ThemeColorName, variant fyne.ThemeVariant) color.Color {
	switch name {
	case theme.ColorNameBackground:
		return color.NRGBA{R: 0x03, G: 0x07, B: 0x12, A: 0xff} // gray-950 #030712
	case theme.ColorNamePrimary:
		return color.NRGBA{R: 0x05, G: 0x96, B: 0x69, A: 0xff} // emerald-600 #059669
	case theme.ColorNameForeground:
		return color.NRGBA{R: 0xe5, G: 0xe7, B: 0xeb, A: 0xff} // gray-200 #e5e7eb
	case theme.ColorNameInputBackground, theme.ColorNameMenuBackground, theme.ColorNameOverlayBackground, theme.ColorNameHeaderBackground:
		return colorCardBackground
	case theme.ColorNameInputBorder, theme.ColorNameSeparator, theme.ColorNameScrollBarBackground:
		return colorCardBorder
	case theme.ColorNameButton:
		return colorInsetBorder
	case theme.ColorNameDisabledButton:
		return colorCardBackground
	case theme.ColorNameDisabled, theme.ColorNamePlaceHolder:
		return colorMutedText
	case theme.ColorNameHover, theme.ColorNamePressed, theme.ColorNameFocus, theme.ColorNameSelection:
		return color.NRGBA{R: 0x05, G: 0x96, B: 0x69, A: 0x40} // translucent emerald
	case theme.ColorNameSuccess:
		return badgeColor(badgeSuccess)
	case theme.ColorNameWarning:
		return badgeColor(badgeConflict)
	case theme.ColorNameError:
		return badgeColor(badgeError)
	default:
		return fallbackTheme.Color(name, variant)
	}
}

func (arksyncTheme) Icon(name fyne.ThemeIconName) fyne.Resource {
	return fallbackTheme.Icon(name)
}

func (arksyncTheme) Font(style fyne.TextStyle) fyne.Resource {
	return fallbackTheme.Font(style)
}

func (arksyncTheme) Size(name fyne.ThemeSizeName) float32 {
	return fallbackTheme.Size(name)
}

// Card/inset palette (docs-work/gui-inspiration/ mockups + template.html):
// cards sit one shade lighter than the near-black window background, with a
// visible border; inset tiles (small fact boxes inside a card, e.g. one
// stat in the SD-card status row) sit darker again, matching the mockups'
// "recessed" look. Kept as plain package vars (not part of fyne.Theme)
// since only widgets.go's card/tile helpers use them directly.
var (
	colorCardBackground  = color.NRGBA{R: 0x11, G: 0x18, B: 0x27, A: 0xff} // gray-900 #111827
	colorCardBorder      = color.NRGBA{R: 0x37, G: 0x41, B: 0x51, A: 0xff} // gray-700 #374151
	colorInsetBackground = color.NRGBA{R: 0x03, G: 0x07, B: 0x12, A: 0xff} // gray-950 #030712
	colorInsetBorder     = color.NRGBA{R: 0x1f, G: 0x29, B: 0x37, A: 0xff} // gray-800 #1f2937
	colorMutedText       = color.NRGBA{R: 0x9c, G: 0xa3, B: 0xaf, A: 0xff} // gray-400 #9ca3af
)

// badgeKind identifies the status-badge colors used across the workspace
// and logs screens (DOC-INT01.md section 4). It isn't part of the
// fyne.Theme interface — it's a plain package-level helper those screens
// call directly.
type badgeKind int

const (
	badgeSuccess badgeKind = iota
	badgeInfo
	badgeConflict
	badgeError
)

// badgeColor returns the fixed color for a given badge kind.
func badgeColor(k badgeKind) color.Color {
	switch k {
	case badgeSuccess:
		return color.NRGBA{R: 0x10, G: 0xb9, B: 0x81, A: 0xff} // emerald-500 #10b981
	case badgeInfo:
		return color.NRGBA{R: 0x3b, G: 0x82, B: 0xf6, A: 0xff} // blue-500 #3b82f6
	case badgeConflict:
		return color.NRGBA{R: 0xf5, G: 0x9e, B: 0x0b, A: 0xff} // amber-500 #f59e0b
	case badgeError:
		return color.NRGBA{R: 0xef, G: 0x44, B: 0x44, A: 0xff} // red-500 #ef4444
	default:
		return color.NRGBA{A: 0xff}
	}
}
