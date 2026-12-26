package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/domain"
)

func (a *App) hookProgressSlot() {
	ui.Effect(func() {
		_ = a.sig.revConn.Get()
		_ = a.sig.revHooks.Get()
		if a.Store != nil && !a.Demo {
			a.Store.WatchHookRuns()
		}
	})
	runs := func() []domain.ActiveRun {
		_ = a.sig.revHooks.Get()
		if h := a.Store.Server.Hooks; h != nil {
			return h.ActiveRuns
		}
		return nil
	}
	ui.Show(func() bool { return len(runs()) > 0 }, func() {
		ui.Box().Key("hook-slot-wrap").Style(style.Padding(0, 0, 8, 0), a.revealMotion()).Children(func() {
			btn := ui.ButtonBase().Key("sidebar-hook-slot").Label(locales.SettingsNavHooks()).Style(style.Width(style.Fill), style.Padding(9, 10), style.Gap(10), style.Radius(radiusControl), style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer))
			uikit.PaintSideFill(btn, adaptiveInk.AccentSoft, adaptiveInk.Track)
			btn.OnClick(func() {
				if r := runs(); len(r) > 0 && r[0].JobID != "" {
					a.OpenJob(r[0].JobID)
					return
				}
				a.GoSettings("hooks")
			})
			btn.Children(func() {
				ui.Box().Style(style.Width(30), style.Height(30), style.Radius(radiusInner), style.NoShrink(true), style.Background(adaptiveInk.Accent), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Icon(icTerminal).Style(style.FontSize(14), style.TextColor(adaptiveInk.AccentInk))
				})
				ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(4), style.Align(style.Center)).Children(func() {
						ui.Text(func() string {
							r := runs()
							if len(r) > 1 {
								return locales.HookRunCount(len(r))
							}
							if len(r) == 1 {
								return r[0].Hook
							}
							return ""
						}).Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.FontSize(12.5), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
						ui.Text(func() string {
							if r := runs(); len(r) > 0 && r[0].Total > 0 {
								return fmt.Sprintf("%d/%d", r[0].Current, r[0].Total)
							}
							return ""
						}).Style(style.FontSize(11), style.FontFeatures("tnum"), style.SingleLine(true), style.Ellipsis("…"))
					})
					ui.Text(func() string {
						r := runs()
						if len(r) == 0 {
							return ""
						}
						msg := strings.Join(strings.Fields(r[0].Message), " ")
						if len(r) > 1 {
							return r[0].Hook + uikit.Pick(msg != "", " · "+msg, "")
						}
						if msg == "" {
							return locales.HookRunning()
						}
						return msg
					}).Style(style.FontSize(11), style.TextColor(adaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"))
				})
			})
		})
	})
}
