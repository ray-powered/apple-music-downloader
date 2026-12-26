package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

func (a *App) recognizeEditionControl(h client.SearchHit) {
	itemName := uikit.FirstNonEmptyStr(h.AlbumName, h.Name)
	pointed := ui.NewSignal(false)
	ui.DynamicOn(func() tileControlKey {
		mark, wait := a.recognizeHitState(h)
		return tileControlKey{Mark: mark, Wait: wait}
	}, func(ck tileControlKey) {
		look := markLook{glass: true, interactive: true, ic: icDown, fg: adaptiveInk.Fg}
		label, tip := locales.ActionDownload()+" · "+itemName, locales.ActionDownload()
		switch {
		case ck.Wait:
			look = markLook{glass: true, fg: adaptiveInk.Fg}
			label, tip = a.tileActionLabel(tileLabelStarting, itemName), locales.LinkStarting()
		case ck.Mark == store.MarkActive:
			look = markLook{bg: adaptiveInk.Accent, fg: adaptiveInk.AccentInk, ic: icDown}
			label, tip = a.tileActionLabel(tileLabelInQueue, itemName), locales.TileInQueue()
		case ck.Mark == store.MarkPaused:
			look = markLook{bg: adaptiveInk.Raise2, fg: adaptiveInk.Fg, ic: icPause, interactive: true}
			label, tip = a.tileActionLabel(tileLabelPaused, itemName), locales.TilePaused()
		case ck.Mark == store.MarkDone:
			look.ok, look.check = adaptiveInk.OK, 1
			label, tip = a.tileActionLabel(tileLabelInLibraryAgain, itemName), locales.ActionDownloadAgain()
		}
		download := tileCorner().Label(label).Tooltip(tip).
			Style(style.Cursor(style.CursorPointer)).
			OnHover(func(in bool) { pointed.Set(in) }).
			OnClick(func() {
				if !ck.Wait {
					a.openOrDownload(h)
					a.Sync()
				}
			})
		ui.OnCleanup(func() { pointed.Set(false) })
		look.style(download)
		download.Children(func() {
			look.glyph()
			if ck.Mark == store.MarkDone {
				ui.Show(func() bool { return !pointed.Get() }, func() { look.doneCheck() })
			}
		})
	})
}
