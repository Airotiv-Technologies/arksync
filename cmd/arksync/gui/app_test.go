package gui

import (
	"testing"

	"fyne.io/fyne/v2/test"
)

func TestNewMainWindow_StartsOnWorkspace(t *testing.T) {
	a := test.NewApp()
	mw := newMainWindow(a, "dev", func() (string, error) { return "/mnt/card", nil }, false)
	if mw.tabs.Selected().Content != mw.workspace {
		t.Fatal("expected workspace to be the initially selected tab")
	}
}

// TestMainWindow_WindowReturnsTheUnderlyingFyneWindow exercises the
// navigator interface's Window() method directly — every existing test
// drives it through a fakeNavigator instead, so this one is the only
// coverage of mainWindow's own (trivial) implementation.
func TestMainWindow_WindowReturnsTheUnderlyingFyneWindow(t *testing.T) {
	a := test.NewApp()
	mw := newMainWindow(a, "dev", func() (string, error) { return "/mnt/card", nil }, false)
	if mw.Window() != mw.win {
		t.Fatal("expected Window() to return the mainWindow's own fyne.Window")
	}
}

func TestMainWindow_NavigatesBetweenAllThreeTabs(t *testing.T) {
	a := test.NewApp()
	mw := newMainWindow(a, "dev", func() (string, error) { return "/mnt/card", nil }, false)

	mw.ShowConfig()
	if mw.tabs.Selected().Content != mw.config {
		t.Fatal("expected config screen after ShowConfig")
	}
	mw.ShowLogs()
	if mw.tabs.Selected().Content != mw.logs {
		t.Fatal("expected logs screen after ShowLogs")
	}
	mw.ShowWorkspace()
	if mw.tabs.Selected().Content != mw.workspace {
		t.Fatal("expected workspace screen after ShowWorkspace")
	}
}
