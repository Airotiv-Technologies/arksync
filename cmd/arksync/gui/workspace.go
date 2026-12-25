package gui

import (
	"context"
	"fmt"

	"arksync/internal/conflict"
	"arksync/internal/model"
	"arksync/internal/rommclient"
	"arksync/internal/syncengine"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// actionBadgeKind maps one action's Status/Decision onto the badgeKind its
// row should render, per this task's spec: pending/unresolved-conflict ->
// badgeConflict, succeeded -> badgeSuccess, failed -> badgeError, an
// in-flight download -> badgeInfo.
func actionBadgeKind(a model.SyncAction) badgeKind {
	switch a.Status {
	case model.ActionSucceeded:
		return badgeSuccess
	case model.ActionFailed:
		return badgeError
	}
	if a.Decision == model.DecisionConflict && a.Conflict != nil && a.Conflict.Resolution == model.ResolutionPending {
		return badgeConflict
	}
	if a.Decision == model.DecisionDownload {
		return badgeInfo
	}
	return badgeConflict
}

// resolutionOptions is the Portuguese wording the three conflict-resolution
// buttons use, copied verbatim from cmd/arksync/tui/sync.go's
// tryResolveSelectedConflict.
var resolutionOptions = []struct {
	label      string
	resolution model.ConflictResolution
}{
	{"Manter a versão deste dispositivo", model.ResolutionKeepLocal},
	{"Manter a versão do servidor", model.ResolutionKeepRemote},
	{"Deixar por resolver (volta a perguntar na próxima sync)", model.ResolutionSkip},
}

// syncRunGate is called, on startSync's background goroutine (below), right
// before it calls controller.Start — production's no-op default lets it
// through immediately. TestNewWorkspaceScreen_AutoStartTriggersSyncImmediately
// overrides it to block until the test has already made its assertions:
// without that gate, nothing stops this goroutine from racing those
// assertions — on a detectCard that fails instantly it reliably wins that
// race, reaching back into the very widgets (statusLabel, syncButton) the
// test is about to inspect via fyne.Do before the test ever reads them.
//
// syncRunDone is called once that same goroutine's controller.Start call
// returns. Production never sets it; the test above does, pairing it with
// syncRunGate so it can release the gate and then wait for the goroutine to
// actually finish before returning — otherwise that goroutine would be left
// running loose to race whatever the next test does with Fyne, since Fyne's
// renderer/font-metrics caches are process-global (see git history for the
// data race this avoids).
var (
	syncRunGate = func() {}
	syncRunDone func()
)

// workspaceEngineBuilder overrides the syncController's engine builder for
// tests, the same seam/purpose as syncRunGate/syncRunDone above: production
// never sets it, so startSync's controller.newEngine assignment below is a
// nil-to-nil no-op (newSyncController already leaves newEngine nil by
// default, meaning "use newRealEngine") and behavior is unchanged. A test
// that wants to drive a full sync run through newWorkspaceScreen's own
// startSync — exercising OnPlanBuilt/OnConflict/OnProgress/OnDone, which
// have no other injection point at the screen level — sets this to a fake
// engine builder instead of newRealEngine's real network/filesystem access.
var workspaceEngineBuilder func(cfg *rommclient.Config, cardPath string) (syncEngine, error)

// conflictDialogShown is called, on the background sync goroutine, right
// after showConflictDialog's d.Show() returns — production's no-op default
// does nothing. A test driving a real conflict through startSync needs to
// know when the dialog (and its resolution buttons) are actually in
// nav.Window()'s canvas overlay stack before it can safely read that
// canvas from the test's own goroutine: without this signal, the test
// goroutine's read and this goroutine's Show()-triggered write to the same
// canvas/overlay-stack state have no happens-before edge between them, a
// genuine data race (caught by `go test -race`) even though the two
// goroutines don't actually step on each other in practice. Closing a
// channel from this hook gives that edge for free, the same role
// syncRunGate/syncRunDone play for "goroutine hasn't started yet" /
// "goroutine has fully finished."
var conflictDialogShown = func() {}

// newWorkspaceScreen builds the main sync-workspace screen (INT01.1): a
// card-style layout inspired by docs-work/gui-inspiration/template.html's
// "Sync Workspace" mockup — an SD-card status card, a sync-controls card,
// and an execution/action-list card that doubles as the progress log and
// conflict surface (INT01.3/INT01.4/RES01.3 all live here, never a separate
// screen — a conflict opens a modal dialog, one at a time, same as before).
func newWorkspaceScreen(nav navigator, version string, detectCard func() (string, error), autoStart bool) fyne.CanvasObject {
	cardStatus := widget.NewLabel("")
	updateCardStatus := func() {
		path, err := detectCard()
		cardStatus.SetText(formatCardStatus(path, err))
		if err != nil {
			cardStatus.Importance = widget.DangerImportance
		} else {
			cardStatus.Importance = widget.SuccessImportance
		}
		cardStatus.Refresh()
	}
	updateCardStatus()

	rescanButton := widget.NewButtonWithIcon("Verificar novamente", theme.ViewRefreshIcon(), func() {
		updateCardStatus()
	})
	cardStatusCard := newCard("Armazenamento do cartão do R36S", rescanButton, newStatTile("Estado do cartão", cardStatus))

	// actions is this screen's own, UI-owned copy of the current plan's
	// actions — never an alias into a *model.SyncPlan's backing array.
	// While a sync is running, internal/syncengine's engine mutates that
	// array concurrently from the background goroutine
	// sync_controller.go's Start runs on (see its ExecuteWithProgress
	// callback); reading the live array from here instead — the Fyne UI
	// goroutine, via a closure deferred through fyne.Do — would be an
	// unsynchronized, racy read against those writes. Every assignment to
	// `actions`/`nextProgress` below is therefore built from a copy made
	// synchronously, on whichever goroutine first receives the data (see
	// OnPlanBuilt/OnProgress's own comments), with only that already-safe
	// copy ever captured inside a fyne.Do closure.
	var actions []model.SyncAction
	nextProgress := 0 // the next index in `actions` an OnProgress call updates, tracking plan order (actions never change position once planned).

	planList := widget.NewList(
		func() int { return len(actions) },
		func() fyne.CanvasObject {
			platform := widget.NewLabel("")
			platform.Importance = widget.LowImportance
			game := widget.NewLabel("")
			left := container.NewVBox(platform, game)

			dot := canvas.NewCircle(badgeColor(badgeConflict))
			dot.Resize(fyne.NewSize(10, 10))
			status := widget.NewLabel("")
			right := container.NewHBox(container.NewGridWrap(fyne.NewSize(10, 10), dot), status)

			return container.NewBorder(nil, nil, nil, right, left)
		},
		func(id widget.ListItemID, o fyne.CanvasObject) {
			row := o.(*fyne.Container)
			left := row.Objects[0].(*fyne.Container)
			platform := left.Objects[0].(*widget.Label)
			game := left.Objects[1].(*widget.Label)
			right := row.Objects[1].(*fyne.Container)
			dotWrap := right.Objects[0].(*fyne.Container)
			dot := dotWrap.Objects[0].(*canvas.Circle)
			status := right.Objects[1].(*widget.Label)

			a := actions[id]
			platform.SetText(a.Platform)
			game.SetText(a.Game)
			status.SetText(actionStatusText(a))
			dot.FillColor = badgeColor(actionBadgeKind(a))
			dot.Refresh()
		},
	)
	actionsCard := newCard("Registo de execução", nil, planList)

	statusLabel := widget.NewLabel("")

	syncButton := widget.NewButtonWithIcon("Sincronizar", theme.MediaPlayIcon(), nil)
	syncButton.Importance = widget.HighImportance

	// showConflictDialog reads action's fields (Game, Conflict) on whatever
	// goroutine calls it — normally the Fyne UI goroutine, since OnConflict
	// below defers this call via fyne.Do. That deferred read is safe
	// specifically because sync_controller.go's resolveConflicts blocks the
	// background sync goroutine on a channel receive from the moment it
	// calls OnConflict until resolve is invoked here — i.e. nothing mutates
	// action concurrently with this function reading it. Do not read action
	// again after calling resolve: resolving unblocks the background
	// goroutine, which may immediately go on to mutate the plan.
	showConflictDialog := func(action *model.SyncAction, resolve func(model.ConflictResolution)) {
		message := widget.NewLabel(conflict.DescribeConflict(conflict.NewConflictInfo(action)))
		message.Wrapping = fyne.TextWrapWord

		var d dialog.Dialog
		buttons := container.NewVBox()
		for _, opt := range resolutionOptions {
			opt := opt
			buttons.Add(widget.NewButton(opt.label, func() {
				d.Hide()
				resolve(opt.resolution)
			}))
		}
		content := container.NewVBox(message, buttons)
		d = dialog.NewCustomWithoutButtons(fmt.Sprintf("Conflito: %s", action.Game), content, nav.Window())
		d.Show()
		conflictDialogShown()
	}

	// startSync drives one full sync run, the same whether it was triggered
	// by the user tapping "Sincronizar" or by autoStart below (watch run
	// --on-insert=gui, once the user already picked "Sync now" on the
	// card-insert notification — see gui.Run's doc comment).
	startSync := func() {
		syncButton.Disable()
		statusLabel.SetText("A sincronizar...")

		controller := newSyncController(detectCard, syncCallbacks{
			OnPlanBuilt: func(p *model.SyncPlan) {
				// Copied synchronously here, on whichever goroutine calls
				// OnPlanBuilt (sync_controller.go's background Start
				// goroutine), before crossing to the UI goroutine via
				// fyne.Do below: once Start finds zero pending conflicts it
				// proceeds straight into ExecuteWithProgress, which begins
				// mutating p.Actions concurrently from that very same
				// goroutine. Deferring this copy into the fyne.Do closure
				// instead would risk it running after that mutation has
				// already started, racing against it — see `actions`'s own
				// doc comment above.
				snapshot := append([]model.SyncAction(nil), p.Actions...)
				fyne.Do(func() {
					actions = snapshot
					nextProgress = 0
					planList.Refresh()
				})
			},
			OnConflict: func(action *model.SyncAction, resolve func(model.ConflictResolution)) {
				fyne.Do(func() {
					showConflictDialog(action, resolve)
				})
			},
			OnProgress: func(a *model.SyncAction) {
				// a is already an independent snapshot sync_controller.go
				// made synchronously in its own background goroutine (see
				// its ExecuteWithProgress callback's comment) — never a
				// pointer aliasing the live plan. Dereferencing it here,
				// before fyne.Do, rather than capturing `a` itself in the
				// closure, means this code's safety never depends on that
				// upstream guarantee holding.
				cp := *a
				fyne.Do(func() {
					if nextProgress < len(actions) {
						actions[nextProgress] = cp
						nextProgress++
					}
					planList.Refresh()
				})
			},
			OnDone: func(r *syncengine.ExecuteResult) {
				fyne.Do(func() {
					statusLabel.SetText(formatSyncSummary(r.Succeeded, r.Failed, r.Skipped))
					if r.Failed > 0 {
						statusLabel.Importance = widget.DangerImportance
					} else {
						statusLabel.Importance = widget.SuccessImportance
					}
					statusLabel.Refresh()
					syncButton.Enable()
					updateCardStatus()
				})
			},
			OnError: func(err error) {
				fyne.Do(func() {
					statusLabel.SetText(formatSyncError(err))
					statusLabel.Importance = widget.DangerImportance
					statusLabel.Refresh()
					syncButton.Enable()
				})
			},
		})
		controller.newEngine = workspaceEngineBuilder
		go func() {
			syncRunGate()
			controller.Start(context.Background())
			if syncRunDone != nil {
				syncRunDone()
			}
		}()
	}
	syncButton.OnTapped = startSync

	historyButton := widget.NewButtonWithIcon("Ver histórico", theme.HistoryIcon(), func() {
		nav.ShowLogs()
	})

	settingsButton := widget.NewButtonWithIcon("Configuração", theme.SettingsIcon(), func() {
		nav.ShowConfig()
	})

	toolbar := container.NewBorder(nil, nil, nil, container.NewHBox(historyButton, settingsButton), syncButton)
	syncCard := newCard("Sincronizar com o RomM", nil, container.NewVBox(toolbar, statusLabel))

	// versionLabel is secondary, low-emphasis text (DOC-INT01.md section 4:
	// lighter gray over near-black) — not something a non-technical user
	// needs to act on, just a quiet "what build is this" marker, matching
	// `arksync version`'s own output on the CLI/TUI side.
	versionLabel := widget.NewLabel("arksync " + version)
	versionLabel.Importance = widget.LowImportance

	top := container.NewVBox(cardStatusCard, syncCard, versionLabel)

	if autoStart {
		startSync()
	}

	return container.NewPadded(container.NewBorder(top, nil, nil, nil, actionsCard))
}
