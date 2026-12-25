package gui

// Run starts the Fyne desktop GUI: builds the app and its single main
// window (starting on the workspace screen) and blocks running the Fyne
// event loop until the window is closed.
//
// detectCard resolves the EASYROMS card's mount point — main.go passes its
// own DetectCard; this package can't import it directly (package main
// can't be imported) so it's injected instead, same as tui.Run.
//
// autoStart, when true, starts a sync immediately once the window is built,
// the same as if the user had just tapped the Workspace screen's
// "Sincronizar" button — this is what `watch run --on-insert=gui` passes
// (see cmd/arksync/watch_cmd.go), so picking "Sync now" on the card-insert
// notification doesn't also require a manual click once the GUI opens. A
// plain `arksync gui` launch passes false, since nothing there has already
// expressed an intent to sync right now.
//
// This function drives a real window/event loop, so unlike the rest of
// this package it isn't unit-tested — see tui/run.go's doc comment for the
// same reasoning applied there.
func Run(version string, detectCard func() (string, error), autoStart bool) error {
	a := newApp()
	mw := newMainWindow(a, version, detectCard, autoStart)
	mw.win.ShowAndRun()
	return nil
}
