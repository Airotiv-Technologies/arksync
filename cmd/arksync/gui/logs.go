package gui

import (
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
)

// sessionLogTimestampFormat renders a session's timestamp in plain language
// (DOC-INT01.md section 6) rather than RFC3339.
const sessionLogTimestampFormat = "Jan 2, 2006 at 3:04 PM"

// sessionSummaryBadgeKind maps one session's outcome onto the badgeKind its
// row shows: any failed action makes the whole session a badgeError,
// otherwise it's a badgeSuccess.
func sessionSummaryBadgeKind(s sessionLogSummary) badgeKind {
	if s.Failed == 0 {
		return badgeSuccess
	}
	return badgeError
}

// sessionLogRows builds one session's header line (timestamp, outcome
// counts, badgeColor-colored dot) followed by one line per action
// (game, platform, status).
func sessionLogRows(entry sessionLogSummary) []fyne.CanvasObject {
	badge := canvas.NewCircle(badgeColor(sessionSummaryBadgeKind(entry)))
	badge.Resize(fyne.NewSize(12, 12))
	header := widget.NewLabel(fmt.Sprintf("%s — %s",
		entry.Timestamp.Format(sessionLogTimestampFormat),
		formatSyncSummary(entry.Succeeded, entry.Failed, entry.Skipped)))

	rows := []fyne.CanvasObject{container.NewBorder(nil, nil, nil, badge, header)}
	for _, a := range entry.Actions {
		text := fmt.Sprintf("    %s (%s): %s", a.Game, a.Platform, formatActionStatus(a.Status))
		if a.Err != "" {
			text += " — " + a.Err
		}
		rows = append(rows, widget.NewLabel(text))
	}
	return rows
}

// newSessionLogList renders logs as a widget.List, one item per session.
// Each item holds a variable number of rows (a header plus one line per
// action), so the default single-height-for-all-items template (based on
// whatever CreateItem's returned object measures) won't fit every item;
// SetItemHeight overrides the height per item from its actual, populated
// content instead.
func newSessionLogList(logs []sessionLogSummary) fyne.CanvasObject {
	var list *widget.List
	list = widget.NewList(
		func() int { return len(logs) },
		func() fyne.CanvasObject {
			return container.NewVBox(sessionLogRows(sessionLogSummary{})...)
		},
		func(id widget.ListItemID, o fyne.CanvasObject) {
			vbox := o.(*fyne.Container)
			vbox.Objects = sessionLogRows(logs[id])
			vbox.Refresh()
			list.SetItemHeight(id, vbox.MinSize().Height)
		},
	)
	return list
}

// newLogsScreen builds the session-logs screen — the "histórico" of past
// sync runs called for by INT01.1 (docs-work/DOC-INT01.md section 2,
// "Session Logs"): it reads past sync-session records once at construction
// and renders them as a simple history list, newest first, inside a card
// matching the rest of the app's section styling.
func newLogsScreen(nav navigator) fyne.CanvasObject {
	var logs []sessionLogSummary
	var loadErr error

	if dir, err := defaultSessionLogDir(); err != nil {
		loadErr = err
	} else {
		logs, loadErr = readSessionLogs(dir)
	}

	var body fyne.CanvasObject
	switch {
	case loadErr != nil:
		body = widget.NewLabel(fmt.Sprintf("Não foi possível carregar o histórico de sincronizações: %v", loadErr))
	case len(logs) == 0:
		body = widget.NewLabel("Ainda não há histórico de sincronizações.")
	default:
		body = newSessionLogList(logs)
	}

	card := newCard("Histórico de sincronizações", nil, body)
	return container.NewPadded(card)
}
