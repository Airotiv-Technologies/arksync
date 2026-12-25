package gui

import (
	"image/color"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

func TestArksyncTheme_BackgroundIsNearBlack(t *testing.T) {
	th := arksyncTheme{}
	got := th.Color(theme.ColorNameBackground, theme.VariantDark)
	want := color.NRGBA{R: 0x03, G: 0x07, B: 0x12, A: 0xff} // gray-950 #030712
	if got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestArksyncTheme_PrimaryIsEmerald(t *testing.T) {
	th := arksyncTheme{}
	got := th.Color(theme.ColorNamePrimary, theme.VariantDark)
	want := color.NRGBA{R: 0x05, G: 0x96, B: 0x69, A: 0xff} // emerald-600 #059669
	if got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// TestArksyncTheme_ColorAllNamesBothVariants drives every named
// fyne.ThemeColorName constant (not just the handful arksyncTheme.Color
// overrides) across both light and dark variants, so every branch of its
// switch — the overridden names and the "delegate to fallbackTheme" default
// case — gets exercised. It only asserts the result is a non-nil color; the
// specific values for the overridden names are already pinned by the two
// tests above.
func TestArksyncTheme_ColorAllNamesBothVariants(t *testing.T) {
	th := arksyncTheme{}
	names := []fyne.ThemeColorName{
		theme.ColorNameBackground, theme.ColorNamePrimary, theme.ColorNameForeground,
		theme.ColorNameInputBackground, theme.ColorNameMenuBackground, theme.ColorNameOverlayBackground,
		theme.ColorNameHeaderBackground, theme.ColorNameInputBorder, theme.ColorNameSeparator,
		theme.ColorNameScrollBarBackground, theme.ColorNameButton, theme.ColorNameDisabledButton,
		theme.ColorNameDisabled, theme.ColorNamePlaceHolder, theme.ColorNameHover, theme.ColorNamePressed,
		theme.ColorNameFocus, theme.ColorNameSelection, theme.ColorNameSuccess, theme.ColorNameWarning,
		theme.ColorNameError,
		// Not one of arksyncTheme's overridden names: falls through to the
		// default case, which delegates to theme.DefaultTheme().
		theme.ColorNameShadow,
	}
	for _, name := range names {
		for _, variant := range []fyne.ThemeVariant{theme.VariantLight, theme.VariantDark} {
			if got := th.Color(name, variant); got == nil {
				t.Errorf("Color(%v, %v) = nil, want a color", name, variant)
			}
		}
	}

	// The default case specifically must delegate to fallbackTheme, not
	// invent its own value.
	want := fallbackTheme.Color(theme.ColorNameShadow, theme.VariantDark)
	if got := th.Color(theme.ColorNameShadow, theme.VariantDark); got != want {
		t.Fatalf("Color(ColorNameShadow, VariantDark) = %v, want delegated fallback %v", got, want)
	}
}

// TestArksyncTheme_IconDelegatesToFallbackTheme drives every named
// fyne.ThemeIconName constant through arksyncTheme.Icon, asserting it
// returns exactly what fallbackTheme.Icon(name) would — the doc-commented
// "delegates everything else ... to fallbackTheme" behavior. fallbackTheme
// is deliberately theme.DarkTheme(), not theme.DefaultTheme() (see
// theme.go's fallbackTheme doc comment and
// docs-work/SEC02-REPORT.md finding #4): DefaultTheme() can consult a local
// theme.json that names an http(s) icon/font URI, which Fyne will then
// actually fetch over the network, bypassing every HTTP safeguard this app
// otherwise enforces through rommclient.
func TestArksyncTheme_IconDelegatesToFallbackTheme(t *testing.T) {
	th := arksyncTheme{}
	names := []fyne.ThemeIconName{
		theme.IconNameCancel, theme.IconNameConfirm, theme.IconNameDelete, theme.IconNameSearch,
		theme.IconNameHome, theme.IconNameSettings, theme.IconNameInfo, theme.IconNameError,
		theme.IconNameWarning, theme.IconNameComputer, theme.IconNameDocumentSave, theme.IconNameHistory,
		theme.IconNameMediaPlay, theme.IconNameStorage, theme.IconNameViewRefresh,
	}
	for _, name := range names {
		want := fallbackTheme.Icon(name)
		got := th.Icon(name)
		if got != want {
			t.Errorf("Icon(%v) = %v, want delegated fallback %v", name, got, want)
		}
	}
}

// TestArksyncTheme_FontDelegatesToFallbackTheme drives arksyncTheme.Font
// across every fyne.TextStyle combination that matters (regular, bold,
// italic, monospace, bold+italic), asserting delegation to fallbackTheme.
func TestArksyncTheme_FontDelegatesToFallbackTheme(t *testing.T) {
	th := arksyncTheme{}
	styles := []fyne.TextStyle{
		{},
		{Bold: true},
		{Italic: true},
		{Bold: true, Italic: true},
		{Monospace: true},
	}
	for _, style := range styles {
		want := fallbackTheme.Font(style)
		got := th.Font(style)
		if got != want {
			t.Errorf("Font(%+v) = %v, want delegated fallback %v", style, got, want)
		}
	}
}

// TestArksyncTheme_SizeDelegatesToFallbackTheme drives arksyncTheme.Size
// across every named fyne.ThemeSizeName constant, asserting delegation to
// fallbackTheme.
func TestArksyncTheme_SizeDelegatesToFallbackTheme(t *testing.T) {
	th := arksyncTheme{}
	names := []fyne.ThemeSizeName{
		theme.SizeNamePadding, theme.SizeNameInlineIcon, theme.SizeNameScrollBar,
		theme.SizeNameScrollBarSmall, theme.SizeNameSeparatorThickness, theme.SizeNameText,
		theme.SizeNameHeadingText, theme.SizeNameSubHeadingText, theme.SizeNameCaptionText,
		theme.SizeNameInputBorder, theme.SizeNameInputRadius, theme.SizeNameSelectionRadius,
	}
	for _, name := range names {
		want := fallbackTheme.Size(name)
		got := th.Size(name)
		if got != want {
			t.Errorf("Size(%v) = %v, want delegated fallback %v", name, got, want)
		}
	}
}

func TestBadgeColor_AllFourKinds(t *testing.T) {
	cases := map[badgeKind]color.NRGBA{
		badgeSuccess:  {R: 0x10, G: 0xb9, B: 0x81, A: 0xff}, // emerald-500 #10b981
		badgeInfo:     {R: 0x3b, G: 0x82, B: 0xf6, A: 0xff}, // blue-500 #3b82f6
		badgeConflict: {R: 0xf5, G: 0x9e, B: 0x0b, A: 0xff}, // amber-500 #f59e0b
		badgeError:    {R: 0xef, G: 0x44, B: 0x44, A: 0xff}, // red-500 #ef4444
	}
	for kind, want := range cases {
		if got := badgeColor(kind); got != want {
			t.Errorf("badgeColor(%v) = %v, want %v", kind, got, want)
		}
	}
}

// TestBadgeColor_UnknownKindFallsBackToOpaqueDefault covers the switch's
// default case: a badgeKind value outside the four named constants (which
// can't occur through this package's own code, but the function has no way
// to statically rule it out) returns an opaque black rather than a zero
// (fully transparent) color.
func TestBadgeColor_UnknownKindFallsBackToOpaqueDefault(t *testing.T) {
	want := color.NRGBA{A: 0xff}
	if got := badgeColor(badgeKind(99)); got != want {
		t.Fatalf("badgeColor(99) = %v, want %v", got, want)
	}
}
