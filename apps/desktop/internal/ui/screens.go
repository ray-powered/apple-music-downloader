package ui

import (
	"runtime"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/locales"
)

// screenLayer is a screen's layer over the main column, by which it keeps
// its identity whichever screen is built beside it.
type screenLayer Screen

// screens builds the screen shown, and while the album page moves, the
// page over the screen it came from. While on ScreenAlbum, the underlying
// screen stays mounted (Hidden(true) at rest) so entering/leaving Album never
// tears down and rebuilds the entire underlying screen on Back/Esc, while
// top-level tab switches still unmount inactive tabs cleanly.
func (a *App) screens(page func() float32) {
	c := ui.Current()
	bar := c.TitleBar()
	barTop := func() style.Length {
		if a.isPhone() {
			return style.Px(bar.Get().Height)
		}
		return style.Px(max(52, bar.Get().Height))
	}
	f := &a.fly
	layer := func(s Screen, top func() style.Length) ui.Element {
		return ui.Column().Key(screenLayer(s)).Style(style.Position(style.Absolute), style.Top(top), style.Left(0), style.Right(0), style.Bottom(0))
	}

	underScreen := func() Screen {
		_ = a.sig.fly.Get()
		sc := a.sig.screen.Get()
		if sc == ScreenAlbum {
			return f.under
		}
		return sc
	}
	showUnder := func() bool {
		_ = a.sig.fly.Get()
		sc := a.sig.screen.Get()
		u := underScreen()
		return u != ScreenAlbum && (sc != ScreenAlbum || f.moving)
	}

	ui.Show(func() bool { return underScreen() != ScreenAlbum }, func() {
		c := ui.Current()
		ui.DynamicOn(underScreen, func(u Screen) {
			l := layer(u, barTop)
			l.Hidden(func() bool { return !showUnder() })
			l.Style(ui.LiveOpacity(func() float32 {
				_ = a.sig.fly.Get()
				if f.moving && !f.growing() {
					_ = a.sig.revThemes.Get()
					_ = a.sig.revThemeDraft.Get()
					return f.underLayerOpacity(a.hasWallpaper(c))
				}
				return 1
			}))
			if runtime.GOOS != "js" {
				l.Blur(func() float64 {
					_ = a.sig.fly.Get()
					if f.moving && !f.growing() && !f.out && !f.still && !f.grow {
						_ = a.sig.revThemes.Get()
						_ = a.sig.revThemeDraft.Get()
						op := f.underLayerOpacity(a.hasWallpaper(c))
						if op > 0 && op < 1 {
							return flightBlurRadius(op)
						}
					}
					return 0
				})
			}
			l.Children(func() {
				a.inScreen(u, func() { a.screen(u, page) })
			})
			ui.AfterFrame(func() {
				if a.Screen != u || a.fly.moving || a.pendingDetailReturn == nil || a.pendingDetailReturnTo != u {
					return
				}
				ret := *a.pendingDetailReturn
				a.pendingDetailReturn = nil
				if a.inputSeq != ret.seq || c.FocusInOverlay() {
					return
				}
				if u == ScreenHome && ret.hitKey != "" && ret.keyed {
					a.searchSel = ret.hitKey
					a.searchKeyed = true
					a.requestGridFocus()
					return
				}
				opts := ui.FocusOptions{PreventScroll: true, FocusVisible: ret.keyed, NoRing: !ret.keyed}
				if ret.el.Valid() {
					ret.el.Focus(opts)
					if ret.el.Focused() {
						return
					}
				}
				if nav, ok := a.sidebarNavEl[u]; ok && nav.Valid() {
					nav.Focus(opts)
				}
			})
		})
	})

	// A page that grows is built over the whole column (growSurface).
	ui.Show(func() bool {
		_ = a.sig.fly.Get()
		sc := a.sig.screen.Get()
		return (sc == ScreenAlbum || f.moving) && !f.grow
	}, func() {
		l := layer(ScreenAlbum, func() style.Length {
			if a.isStandaloneVideoScreen() {
				return style.Px(0)
			}
			if a.isPhone() {
				return style.Px(max(mobileTopBarHeight, bar.Get().Height))
			}
			return barTop()
		})
		l.Style(style.Invisible(func() bool {
			_ = a.sig.fly.Get()
			return !f.ready
		}))
		l.Children(func() { a.albumScreen(ui.Untrack(page)) })
	})

	ui.Show(func() bool {
		_ = a.sig.fly.Get()
		return f.moving && !f.grow
	}, func() {
		a.flightGuard()
	})
}

// flightGuard keeps the pointer from both screens while the page moves;
// Back and Escape still turn it round, and so does a click, while it goes
// out, where its cover lands: the screen under it shows that cover's place
// before it takes the pointer again. A page that grows is above the
// screens, so its guard is built over it (growSurface's caller).
func (a *App) flightGuard() {
	f := &a.fly
	guard := ui.Box().Key("guard").Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0))
	guard.Children(func() {
		ui.Show(func() bool {
			_ = a.sig.fly.Get()
			return a.sig.screen.Get() != ScreenAlbum && f.lostAt == 0 && f.src[partCover].Ok
		}, func() {
			again := ui.ButtonBase().Key("reopen").Label(locales.ActionOpenAgain()).Style(
				style.Position(style.Absolute),
				style.Left(func() style.Length {
					_ = a.sig.fly.Get()
					return style.Offset(f.src[partCover].Box.X - guard.LayoutBounds().X)
				}),
				style.Top(func() style.Length {
					_ = a.sig.fly.Get()
					return style.Offset(f.src[partCover].Box.Y - guard.LayoutBounds().Y)
				}),
				style.Width(func() style.Length {
					_ = a.sig.fly.Get()
					return style.Px(f.src[partCover].Box.W)
				}),
				style.Height(func() style.Length {
					_ = a.sig.fly.Get()
					return style.Px(f.src[partCover].Box.H)
				}),
				style.Cursor(style.CursorPointer),
			)
			again.OnClick(func() {
				a.reopen()
			})
		})
	})
}

// reopen turns the album page going out back in, from where it is: its
// download is still open until it is gone.
func (a *App) reopen() {
	a.fly.closeDetail = false
	a.push(ScreenAlbum)
}

// screen builds s.
func (a *App) screen(s Screen, page func() float32) {
	switch s {
	case ScreenSettings:
		a.settings()
	case ScreenAlbum:
		a.albumScreen(ui.Untrack(page))
	case ScreenQueue:
		a.queueScreen(a.compact)
	case ScreenLibrary:
		a.libraryScreen(a.compact)
	case ScreenRecognize:
		a.recognizeScreen()
	default:
		a.home(page)
	}
}
