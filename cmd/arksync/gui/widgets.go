package gui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
)

// newCard groups a bold title (optional, pass "" to omit) and body
// content inside a bordered, rounded panel one shade lighter than the
// window background — the recurring section container every screen in
// docs-work/gui-inspiration/template.html uses ("Target Handheld SD
// Storage", "Synchronize RomM Library", "RomM Server & Authentication",
// ...). trailing, if non-nil, is placed at the right edge of the title
// row (e.g. a "Rescan"/"Test Connection" button) — matching those same
// mockups' per-card action button.
func newCard(title string, trailing fyne.CanvasObject, body fyne.CanvasObject) fyne.CanvasObject {
	bg := canvas.NewRectangle(colorCardBackground)
	bg.StrokeColor = colorCardBorder
	bg.StrokeWidth = 1
	bg.CornerRadius = 6

	// top is nil when there's no title, so a title-less card's body gets
	// the card's entire area (newStatTile-style inline use). top uses
	// Border (not VBox) for the card itself so body — a widget.List in the
	// Workspace screen's execution-log card — can stretch to fill
	// remaining space when this card is its parent's expanding element,
	// instead of being squeezed to its own MinSize the way VBox would.
	var top fyne.CanvasObject
	if title != "" {
		heading := widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
		var headerRow fyne.CanvasObject = heading
		if trailing != nil {
			headerRow = container.NewBorder(nil, nil, heading, trailing)
		}
		top = container.NewVBox(headerRow, widget.NewSeparator())
	}

	inner := container.NewPadded(container.NewBorder(top, nil, nil, nil, body))
	return container.NewStack(bg, inner)
}

// newStatTile renders one labeled fact (e.g. "Estado de deteção") as a
// small dark inset box with a muted uppercase-ish caption and a value
// below it — the 3-column fact grid in template.html's "Target Handheld
// SD Storage" card. valueLabel carries its own color via
// widget.Label.Importance (success/warning/danger/medium), kept as a
// *widget.Label rather than canvas.Text so its text stays reachable by
// the same tree-walking tests the rest of this package already uses.
func newStatTile(caption string, valueLabel *widget.Label) fyne.CanvasObject {
	bg := canvas.NewRectangle(colorInsetBackground)
	bg.StrokeColor = colorInsetBorder
	bg.StrokeWidth = 1
	bg.CornerRadius = 4

	captionLabel := widget.NewLabel(caption)
	captionLabel.Importance = widget.LowImportance
	captionLabel.TextStyle = fyne.TextStyle{Bold: true}

	inner := container.NewPadded(container.NewVBox(captionLabel, valueLabel))
	return container.NewStack(bg, inner)
}

// newBadgeLabel renders a small colored-dot-plus-text status pill, the
// recurring "PENDING"/"DEFAULT"/status-badge element across every screen
// in template.html. Used wherever a plain widget.Label.Importance color
// isn't enough (e.g. a dot next to free-form text).
func newBadgeLabel(text string, kind badgeKind) fyne.CanvasObject {
	dot := canvas.NewCircle(badgeColor(kind))
	dot.Resize(fyne.NewSize(10, 10))
	dotBox := container.NewGridWrap(fyne.NewSize(10, 10), dot)
	label := widget.NewLabel(text)
	return container.NewHBox(dotBox, label)
}

// newFactRow lays out a muted label on the left and a value widget on the
// right, flush to opposite edges of the row — the "Unique Device ID:
// dev_rk3326_8f92a4e1" and similar key/value lines in template.html.
func newFactRow(label string, value fyne.CanvasObject) fyne.CanvasObject {
	l := widget.NewLabel(label)
	l.Importance = widget.LowImportance
	return container.NewBorder(nil, nil, l, nil, value)
}

// newSimpleTableHeader renders a bold, low-emphasis header row for a
// grid-based table-like listing (accounts, last-run summary) — paired
// with plain container.New(layout.NewGridLayoutWithColumns(len(headers)),
// ...) rows built by the caller, since each table in this package has
// different per-cell content (colored labels, badges) a fully generic
// row-building helper can't express cleanly.
func newSimpleTableHeader(headers ...string) fyne.CanvasObject {
	cells := make([]fyne.CanvasObject, len(headers))
	for i, h := range headers {
		l := widget.NewLabel(h)
		l.Importance = widget.LowImportance
		l.TextStyle = fyne.TextStyle{Bold: true}
		cells[i] = l
	}
	return container.New(layout.NewGridLayoutWithColumns(len(headers)), cells...)
}
