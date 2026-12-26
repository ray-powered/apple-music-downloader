package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
)

type clearKind int

const (
	clearKindQueue clearKind = iota + 1
	clearKindCompleted
	clearKindFailed
	clearKindAll
)

type queueClearAsk struct {
	kind           clearKind
	count          int
	running        int
	includeRunning bool
}

// clearMenuButton renders the Queue toolbar's Clear popover menu button when
// there is at least one queued, running, or historical entry to clear.
func (a *App) clearMenuButton(compact func() bool) {
	ui.Show(func() bool {
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revQueue.Get()
		counts := a.Store.QueueClearCounts()
		queuedTotal := counts.Queued + counts.Pending
		hasQueue := queuedTotal > 0 || counts.Running > 0
		hasHistory := counts.Done > 0 || counts.Failed > 0 || counts.History > 0
		return hasQueue || hasHistory
	}, func() {
		menu := func(m *ui.Menu) {
			counts := a.Store.QueueClearCounts()
			queuedTotal := counts.Queued + counts.Pending
			hasQueue := queuedTotal > 0 || counts.Running > 0
			if counts.Done > 0 {
				done := counts.Done
				m.Item(locales.QueueClearCompletedItem(done)).OnClick(func() {
					a.askClear(queueClearAsk{kind: clearKindCompleted, count: done})
				})
			}
			if counts.Failed > 0 {
				failed := counts.Failed
				m.Item(locales.QueueClearFailedItem(failed)).OnClick(func() {
					a.askClear(queueClearAsk{kind: clearKindFailed, count: failed})
				})
			}
			if queuedTotal > 0 {
				running := counts.Running
				m.Item(locales.QueueClearQueueItem(queuedTotal)).OnClick(func() {
					a.askClear(queueClearAsk{kind: clearKindQueue, count: queuedTotal, running: running})
				})
			} else if counts.Running > 0 {
				running := counts.Running
				m.Item(locales.QueueStopRunningItem(running)).OnClick(func() {
					a.askClear(queueClearAsk{kind: clearKindQueue, count: running, running: running, includeRunning: true})
				})
			}
			if counts.History > 0 {
				if counts.Done > 0 || counts.Failed > 0 || hasQueue {
					m.Separator()
				}
				hist := counts.History
				m.Item(locales.QueueClearAllHistoryItem(hist)).OnClick(func() {
					a.askClear(queueClearAsk{kind: clearKindAll, count: hist})
				})
			}
		}
		b := ui.ButtonBase().Key("queue-clear").Style(
			s.Dynamic(func() s.Attr {
				if a.isPhone() {
					return s.Of(s.Height(32), s.Padding(0, 8, 0, 8))
				}
				return s.Of(s.Height(30), s.Padding(0, 10, 0, 10))
			}),
			s.Gap(5), s.Radius(radiusControl),
			s.Align(s.Center), s.Justify(s.Center),
			s.Background(adaptiveInk.Raise), s.BorderWidth(1), s.BorderColor(adaptiveInk.Line2),
			s.Hover(s.Opacity(0.92)), s.Cursor(s.CursorPointer),
		).Label(locales.ActionClear())
		b.PopoverMenuButton(menu)
		b.Children(func() {
			ui.Icon(icTrash).Style(s.FontSize(13), s.TextColor(adaptiveInk.Muted))
			ui.Show(func() bool { return !compact() }, func() {
				ui.Text(locales.ActionClear()).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(adaptiveInk.Fg), s.SingleLine(true))
			})
			ui.Icon(icChevron).Style(s.FontSize(11), s.TextColor(adaptiveInk.Muted))
		})
	})
}

func (a *App) askClear(ask queueClearAsk) {
	a.clearAsk = &ask
	a.clearOpen = true
	a.Sync()
}

// clearDialog confirms a bulk queue or history clear action; files on disk
// are never deleted.
func (a *App) clearDialog() {
	a.ensureSignals()
	ui.Watch(a.sig.clearOpen.Get, func(open, _ bool) {
		if !open {
			a.clearOpen = false
			a.clearAsk = nil
		}
	})
	a.dialogBase(a.sig.clearOpen, func(_, panel ui.Element) {
		ask := a.clearAsk
		if ask == nil {
			return
		}
		includeSig := ui.NewSignal(ask.includeRunning)
		ui.Watch(includeSig.Get, func(v, _ bool) { ask.includeRunning = v })

		panelAttrs := []s.Attr{a.dialogWidth(440)}
		if a.PageMotion {
			c := ui.Current()
			panelAttrs = append(panelAttrs, s.Dynamic(func() s.Attr {
				_ = a.sig.revTune.Get()
				if c.Preferences().ReduceMotion {
					return s.Attr{}
				}
				tr := a.tune.slowedTransition(ui.Transition{
					Animation:    ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut},
					Opacity:      true,
					Pose:         true,
					ExitDuration: 110 * time.Millisecond,
					ExitEase:     ui.EaseOut,
				})
				gone := s.Of(s.Opacity(0), s.Scale(0.97))
				return s.Of(s.Enter(gone), s.Exit(gone), ui.Animate(&tr))
			}))
		}
		panel.Key("clear-queue-history").Style(panelAttrs...)

		var title, body, confirmLabel string
		counts := a.Store.QueueClearCounts()
		switch ask.kind {
		case clearKindQueue:
			if ask.count == ask.running && ask.includeRunning && counts.Queued+counts.Pending == 0 {
				title = locales.QueueStopRunningTitle(ask.running)
				confirmLabel = locales.QueueClearConfirmStop()
			} else {
				title = locales.QueueClearQueueTitle(ask.count)
				confirmLabel = locales.QueueClearConfirmQueue()
			}
			body = locales.QueueClearQueueBody()
		case clearKindCompleted:
			title = locales.QueueClearCompletedTitle(ask.count)
			body = locales.QueueClearHistoryBody()
			confirmLabel = locales.QueueClearConfirmCount(ask.count)
		case clearKindFailed:
			title = locales.QueueClearFailedTitle(ask.count)
			body = locales.QueueClearHistoryBody()
			confirmLabel = locales.QueueClearConfirmCount(ask.count)
		case clearKindAll:
			title = locales.QueueClearAllHistoryTitle(ask.count)
			body = locales.QueueClearHistoryBody()
			confirmLabel = locales.QueueClearConfirmCount(ask.count)
		}

		panel.Role(ui.RoleAlertDialog).Label(title)
		ui.Text(title).Style(s.FontSize(15), s.FontWeight(650), s.MaxLines(2), s.Ellipsis("…"))
		bodyEl := ui.Text(body).Style(s.FontSize(12.5), s.TextColor(adaptiveInk.Muted), s.LineHeight(1.5))
		panel.DescribedBy(bodyEl)

		if ask.kind == clearKindQueue && ask.running > 0 && counts.Queued+counts.Pending > 0 {
			uikit.InsetRow("").Children(func() {
				ui.Text(locales.QueueClearIncludeRunning(ask.running)).Style(s.FontSize(12.5), s.TextColor(adaptiveInk.Fg), s.Grow(1), s.Shrink(1), s.MinWidth(0))
				uikit.Toggle("clear-include-running", includeSig, locales.QueueClearIncludeRunning(ask.running))
			})
		}

		ui.Row().Style(s.Gap(8), s.Wrap(true), s.Justify(s.End), s.Padding(6, 0, 0, 0)).Children(func() {
			button(buttonPlain, locales.ActionCancel(), nil).OnClick(func() {
				a.clearOpen = false
				a.clearAsk = nil
				a.Sync()
			})
			button(buttonPrimary, confirmLabel, nil).Style(s.Background(adaptiveInk.Bad)).OnClick(func() {
				if a.PageMotion {
					a.beginMotionCapture("Queue clear", 380*time.Millisecond)
				}
				switch ask.kind {
				case clearKindQueue:
					a.Store.ClearQueue(includeSig.Peek())
					a.resetQueueScroll()
				case clearKindCompleted:
					a.Store.ClearHistory("completed")
				case clearKindFailed:
					a.Store.ClearHistory("failed")
				case clearKindAll:
					a.Store.ClearHistory("all")
					a.resetQueueScroll()
				}
				a.clearOpen = false
				a.clearAsk = nil
				a.Sync()
			})
		})
	})
}
