package gui

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/widget"
)

// TestNewBadgeLabel_RendersColoredDotAndText constructs the widget and
// walks its tree (same walkObjects helper workspace_test.go/logs_test.go
// already use) to assert both its visible pieces: the colored dot (a
// canvas.Circle filled with the kind's badgeColor) and the label text.
func TestNewBadgeLabel_RendersColoredDotAndText(t *testing.T) {
	obj := newBadgeLabel("PENDENTE", badgeConflict)
	if obj == nil {
		t.Fatal("expected non-nil content")
	}

	var dot *canvas.Circle
	var label *widget.Label
	walkObjects(obj, func(o fyne.CanvasObject) {
		switch v := o.(type) {
		case *canvas.Circle:
			dot = v
		case *widget.Label:
			label = v
		}
	})

	if dot == nil {
		t.Fatal("expected a canvas.Circle status dot")
	}
	if dot.FillColor != badgeColor(badgeConflict) {
		t.Fatalf("dot.FillColor = %v, want %v", dot.FillColor, badgeColor(badgeConflict))
	}
	if label == nil {
		t.Fatal("expected a widget.Label")
	}
	if label.Text != "PENDENTE" {
		t.Fatalf("label.Text = %q, want %q", label.Text, "PENDENTE")
	}
}

// TestNewBadgeLabel_EachKindGetsItsOwnColor is a table check across all four
// badgeKind values, confirming newBadgeLabel always wires the dot to
// badgeColor(kind) rather than a fixed color.
func TestNewBadgeLabel_EachKindGetsItsOwnColor(t *testing.T) {
	kinds := []badgeKind{badgeSuccess, badgeInfo, badgeConflict, badgeError}
	for _, kind := range kinds {
		obj := newBadgeLabel("x", kind)
		var dot *canvas.Circle
		walkObjects(obj, func(o fyne.CanvasObject) {
			if c, ok := o.(*canvas.Circle); ok {
				dot = c
			}
		})
		if dot == nil {
			t.Fatalf("kind %v: expected a status dot", kind)
		}
		if dot.FillColor != badgeColor(kind) {
			t.Errorf("kind %v: dot.FillColor = %v, want %v", kind, dot.FillColor, badgeColor(kind))
		}
	}
}
