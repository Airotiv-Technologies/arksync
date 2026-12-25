package gui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"

	"arksync/assets"
)

// navigator is the seam screens use to switch which tab is selected and to
// reach the underlying fyne.Window (for dialogs, etc.), without each screen
// importing *mainWindow directly. mainWindow is the only implementation;
// screens receive a navigator so they stay testable against a fake if that's
// ever needed.
type navigator interface {
	ShowWorkspace()
	ShowConfig()
	ShowLogs()
	Window() fyne.Window
}

// mainWindow owns the single top-level fyne.Window. Its content is a native
// container.AppTabs with three tabs — Sync Workspace, Server Configuration,
// Session Logs — the same three real surfaces INT01 has always consolidated
// the 5 mocked screens in docs-work/gui-inspiration/template.html down to
// (progress/conflicts live inside the Workspace tab, never their own tab;
// see docs-work/TODO-CONTEXT.md's INT01 notes). AppTabs is Fyne's own native
// tab-navigation widget — not an attempt to recreate the mockup's web/
// Electron menubar+tab chrome — but it gives the app the same at-a-glance
// "which screen am I on" navigation the mockup's tab bar does.
type mainWindow struct {
	win       fyne.Window
	tabs      *container.AppTabs
	workspace fyne.CanvasObject
	config    fyne.CanvasObject
	logs      fyne.CanvasObject
}

func newMainWindow(a fyne.App, version string, detectCard func() (string, error), autoStart bool) *mainWindow {
	mw := &mainWindow{}
	mw.win = a.NewWindow("arksync — Sincronização R36S")
	mw.workspace = newWorkspaceScreen(mw, version, detectCard, autoStart)
	mw.config = newConfigScreen(mw)
	mw.logs = newLogsScreen(mw)

	mw.tabs = container.NewAppTabs(
		container.NewTabItemWithIcon("Sincronização", theme.StorageIcon(), mw.workspace),
		container.NewTabItemWithIcon("Configuração do servidor", theme.SettingsIcon(), mw.config),
		container.NewTabItemWithIcon("Registo de sessões", theme.HistoryIcon(), mw.logs),
	)
	mw.win.SetContent(mw.tabs)
	mw.win.Resize(fyne.NewSize(980, 680))
	return mw
}

func (m *mainWindow) Window() fyne.Window { return m.win }

func (m *mainWindow) ShowWorkspace() { m.tabs.SelectIndex(0) }
func (m *mainWindow) ShowConfig()    { m.tabs.SelectIndex(1) }
func (m *mainWindow) ShowLogs()      { m.tabs.SelectIndex(2) }

var _ navigator = (*mainWindow)(nil)

// newApp creates the Fyne application and installs arksync's theme and
// icon. SetIcon covers the window/taskbar icon on Linux and Windows and
// the Dock icon on macOS while the app is running; it's independent of
// the Windows .exe resource icon and the macOS .app bundle icon, which
// are embedded at build time (see .goreleaser.yaml and release.yml).
func newApp() fyne.App {
	a := app.NewWithID("dev.arksync.gui")
	a.Settings().SetTheme(arksyncTheme{})
	a.SetIcon(fyne.NewStaticResource("icon.png", assets.IconPNG))
	return a
}
