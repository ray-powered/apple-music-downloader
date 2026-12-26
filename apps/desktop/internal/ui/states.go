package ui

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/format"
)

// skeletonPulse returns a shared breathing opacity attribute for skeleton
// placeholders, falling back to a steady opacity under ReduceMotion or when
// the window is hidden.
func skeletonPulse() style.Attr {
	if c := ui.Current(); c != nil && ui.Untrack(func() bool { return c.Preferences().ReduceMotion || c.WindowHidden().Get() }) {
		return style.Opacity(0.75)
	}
	pulse := ui.Loop(1400*time.Millisecond, ui.Bounce(ui.EaseInOut))
	return ui.LiveOpacity(func() float32 { return 0.55 + 0.45*pulse.Get() })
}

// settingsSkeletonPulse avoids spinning 60fps skeleton loops on offscreen
// settings sections or while another screen/modal covers Settings.
func (a *App) settingsSkeletonPulse(sectionID string) style.Attr {
	c := ui.Current()
	if c == nil {
		return style.Opacity(0.75)
	}
	visible := ui.Untrack(func() bool {
		if c.Preferences().ReduceMotion || c.WindowHidden().Get() {
			return false
		}
		if a.sig.screen.Get() != ScreenSettings || a.playerExpanded() {
			return false
		}
		if a.set.pageSig != nil {
			cur := a.set.pageSig.Get()
			return cur == sectionID
		}
		return false
	})
	if !visible {
		return style.Opacity(0.75)
	}
	return skeletonPulse()
}

// skeleton is a translucent, shimmering placeholder bar. All skeleton shapes
// derive from foreground-alpha ink (Wash / Track) rather than opaque surface
// tokens (Raise) so they blend uniformly over both solid and wallpaper themes.
func skeleton(w, h float32) ui.Element {
	widthAttr := style.Width(style.Fill)
	if w > 0 {
		widthAttr = style.Width(w)
	}
	return ui.Box().Style(
		widthAttr, style.Height(h), style.Radius(radiusInner), style.Background(adaptiveInk.Track),
		skeletonPulse(),
	)
}

// skeletonCard is a translucent card-shaped skeleton container matching card()'s
// padding and radius without using opaque adaptiveInk.Raise.
func skeletonCard() ui.Element {
	return ui.Column().Style(
		style.Padding(padCard), style.Gap(10), style.Radius(radiusCard),
		style.Background(adaptiveInk.Wash),
	)
}

// loadingState holds the queue's place while the first list loads: rows
// keep their height so nothing jumps when covers and titles arrive.
func (a *App) loadingState() {
	ui.DynamicOn(func() string {
		_ = a.sig.appRuntime.Get()
		return a.Act.StartErr()
	}, func(startErr string) {
		if startErr != "" {
			a.startFailed()
			return
		}
		ui.Column().Style(style.Grow(1)).Children(func() {
			ui.Row().Style(style.Padding(18, 28), style.Gap(18), style.Align(style.Center)).Children(func() {
				skeleton(120, 120).Style(style.Radius(radiusCover))
				ui.Column().Style(style.Grow(1), style.Gap(10)).Children(func() {
					skeleton(140, 10)
					skeleton(360, 22)
					skeleton(0, 8)
				})
			})
			ui.Row().Style(style.Padding(14, 18, 10, 18), style.Gap(10), style.Align(style.Center)).Children(func() {
				uikit.Display(locales.NavQueue(), 22)
				ui.DynamicOn(func() bool {
					_ = a.sig.appRuntime.Get()
					return a.Act.Starting()
				}, func(starting bool) {
					text := locales.SidebarConnecting()
					if starting {
						text = locales.StateStartingBackend()
					}
					uikit.Pill(pillWait, nil, text)
				})
			})
			for i := 0; i < 5; i++ {
				ui.Row().Key(i).Style(style.Padding(10, 18), style.Gap(14), style.Align(style.Center), style.BorderColor(adaptiveInk.Line), style.BorderWidth(1, 0, 0, 0)).Children(func() {
					skeleton(44, 44)
					ui.Column().Style(style.Grow(1), style.Gap(7)).Children(func() {
						skeleton(float32(120+i*37%140), 10)
						skeleton(0, 5)
					})
				})
			}
		})
	})
}

// offlineBanner says the backend stopped answering, when it is tried next,
// and how old the list below it is.
func (a *App) offlineBanner() {
	c := ui.Current()
	s := a.Store
	where := hostOf(a.Settings.RemoteURL)
	heading := locales.StateCantReachServer()
	if a.Settings.Mode == mode.Standalone {
		heading, where = locales.StateCantReachBackend(), locales.StateThisComputerLower()
	}
	tick := ui.NewSignal(uint64(0))
	var cancel func()
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	ui.Effect(func() {
		_ = a.sig.revConn.Get()
		_ = tick.Get()
		if cancel != nil {
			cancel()
			cancel = nil
		}
		if wait := s.Conn.RetryAt.Sub(c.Now()); wait > 0 {
			cancel = c.After(time.Second, func() { tick.Set(tick.Peek() + 1) })
		}
	})
	ui.Box().Key("offline-banner-wrap").Style(
		style.Padding(10, 18, 0, 18),
		a.revealMotion(),
	).Children(func() {
		ui.Column().Style(style.Padding(padCard), style.Gap(8), style.Radius(radiusCard), style.Background(adaptiveInk.BadSoft)).Children(func() {
			ui.Text(heading).Style(style.FontWeight(600), style.TextColor(adaptiveInk.Bad))
			ui.Text(func() string {
				_ = a.sig.revConn.Get()
				_ = tick.Get()
				msg := locales.StateNoAnswerFrom(where)
				if wait := s.Conn.RetryAt.Sub(c.Now()); wait > 0 {
					msg += " " + locales.StateTryingAgainIn(int(wait.Seconds()+0.99))
				}
				if !s.LastLive.IsZero() {
					msg += " " + locales.StateListFromTime(format.Clock(s.LastLive))
				}
				return msg
			}).Style(style.FontSize(12.5))
			if a.canChangeServer() {
				ui.Row().Style(style.Gap(8)).Children(func() {
					button(buttonPlain, locales.StateChangeServer(), nil).OnClick(func() {
						a.GoSettings("connection")
					})
				})
			}
		})
	})
}

func (a *App) canChangeServer() bool {
	return !a.BrowserConsole && a.BrowserFiles == nil && a.BrowserDemo == nil
}

// startFailed explains why the standalone backend did not start.
func (a *App) startFailed() {
	ui.Column().Style(style.Margin(18), style.Padding(padCard), style.Gap(8), style.Radius(radiusCard), style.Background(adaptiveInk.BadSoft)).Children(func() {
		ui.Text(locales.StateBackendDidNotStart()).Style(style.FontWeight(600), style.TextColor(adaptiveInk.Bad))
		ui.Text(a.Act.StartErr()).Style(style.FontSize(12.5), style.Font(MonoFont))
		button(buttonPlain, locales.ActionCheckSetup(), nil).Style(style.AlignSelf(style.Start)).OnClick(func() {
			a.OpenSetup(a.Settings.Mode)
		})
	})
}

// narrowTab reports whether the queue shows only finished or only failed
// jobs, where an empty list says nothing about what downloads.
func (a *App) narrowTab() bool {
	t := store.Tab(a.Tab)
	if a.sig.ready && a.sig.tab != nil {
		t = store.Tab(a.sig.tab.Get())
	}
	return t == store.TabDone || t == store.TabFailed
}

// emptyQueue is the first launch, or a tab with nothing in it. quiet leaves
// out the drawing, under a hero that already holds the eye.
func (a *App) emptyQueue(quiet bool) {
	if quiet {
		ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(6), style.Padding(24)).Children(func() {
			ui.Text(func() string {
				_ = a.sig.tab.Get()
				if a.narrowTab() {
					return locales.LibraryNothingHere()
				}
				return locales.StateNothingDownloading()
			}).Style(style.FontSize(15), style.FontWeight(650))
		})
		return
	}
	ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(14), style.Padding(24)).Children(func() {
		stack := ui.Box().Style(style.Width(150), style.Height(110))
		stack.Children(func() {
			tops := []float32{18, 6, 18}
			rots := []float32{-8, 0, 8}
			for i, x := range []float32{0, 32, 64} {
				attrs := []style.Attr{
					style.Width(86), style.Height(86), style.Radius(radiusControl),
					style.Position(style.Absolute), style.Left(x), style.Top(tops[i]),
					style.Rotate(rots[i]),
				}
				if i == 2 {
					attrs = append(attrs, ui.GradientFill(ui.LinearGradient{From: style.Hex("#7d93bd"), To: style.Hex("#05104b"), Angle: 160}))
				} else {
					attrs = append(attrs, style.BorderWidth(1.5), style.BorderColor(adaptiveInk.Line2), style.BorderStyle(style.Dashed))
				}
				ui.Box().Key(i).Style(attrs...)
			}
		})
		ui.Show(func() bool {
			_ = a.sig.tab.Get()
			return a.narrowTab()
		}, func() {
			uikit.Display(locales.LibraryNothingHere(), 24)
		}, func() {
			uikit.Display(locales.StateNothingDownloading(), 24)
			signedOut := func() bool {
				_ = a.sig.revServer.Get()
				w := a.Store.Server.Wrapper
				return w != nil && w.Ready && !w.LoggedIn
			}
			ui.DynamicOn(signedOut, func(out bool) {
				if out {
					button(buttonPrimary, locales.PlayerVideoPreviewSignIn(), nil).Style(style.Height(36), style.Padding(0, 16, 0, 16)).OnClick(func() {
						a.GoSettings("account")
					})
					return
				}
				button(buttonPrimary, locales.StateNewDownload(), nil).Style(style.Height(36), style.Padding(0, 16, 0, 16)).OnClick(func() {
					a.Go(ScreenHome)
				})
			})
		})
	})
}

// unreachable stands in for a screen that reads the backend and has read
// nothing yet, when the backend did not start or does not answer. It
// reports whether it showed anything.
func (a *App) unreachable() bool {
	s := a.Store
	switch {
	case a.Act.StartErr() != "":
		a.startFailed()
	case s.Client() == nil:
		ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(12)).Children(func() {
			text := locales.SidebarNotConnected()
			if a.Act.Starting() {
				text = locales.StateStartingBackend()
			}
			uikit.Pill(pillWait, nil, text)
			if a.Settings.Mode == "" {
				button(buttonPrimary, locales.StateSetUpAMDL(), nil).OnClick(func() {
					a.OpenSetup("")
				})
			}
		})
	case s.Conn.Phase == client.Offline:
		a.offlineBanner()
	default:
		return false
	}
	return true
}
