package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/updater"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/format"
)

// sidebar is the window's left column (Pulse, MyGo 云音乐): the traffic
// lights and the sidebar button over its top, the sections with bare
// icons and live readings, and at its foot the job downloading now over
// the connection, which opens Settings. It is w wide as it slides open or closed; its content keeps its
// width meanwhile, clipped, so nothing in it reflows.
//
// Where the window shows its material (vib), the sidebar paints no ground
// of its own, as MyGo 云音乐's: the system's sidebar material, which
// follows the appearance and blurs the desktop behind the window, is the
// ground, and what sits on it fills with neutral washes (Wash, Track)
// that darken or lighten it rather than cover it. Secondary text is Muted,
// not Faint, to read over the material's darkest and lightest.
func (a *App) sidebar(vib ui.Reader[bool], side *ui.Animated) {
	ui.Show(func() bool { return a.isDesktop() && side.Get() >= 0.5 }, func() {
		ui.Column().Key("sidebar").Style(
			style.Width(func() style.Length { return style.Px(side.Get()) }),
			style.Overflow(style.Clip),
		).Children(func() {
			a.sidebarContent(vib, false)
		})
	})
}

func (a *App) sidebarContent(vib ui.Reader[bool], isDrawer bool) {
	c := ui.Current()
	bar := c.TitleBar()
	shell := ui.Box().Style(
		style.Width(sidebarWidth), style.Grow(1),
	)
	shell.Children(func() {
		// Keep the wallpaper shader off the animated controls. For ordinary
		// themes paint the background and border together on the column so
		// their shared edge is blended only once.
		if !isDrawer {
			bg := ui.Box().PassThrough(true).Style(
				style.Position(style.Absolute),
				style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
			)
			a.glassTintSurface(bg, func() style.Color {
				return a.effectiveSidebarBg(c, a.activeThemeDef(), a.isDark(c))
			})
		}
		col := ui.Column().Style(
			style.Position(style.Absolute),
			style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
			style.Padding(0, 10, 12, 10),
			style.BorderColor(adaptiveInk.Line), style.BorderWidth(0, 1, 0, 0),
			style.Dynamic(func() style.Attr {
				_ = a.sig.revThemes.Get()
				_ = a.sig.revThemeDraft.Get()
				th := a.activeThemeDef()
				if isDrawer {
					return style.Background(adaptiveInk.SidebarDrawer)
				}
				if a.wallpaperCards() && !c.PreparingGPU() {
					return style.Attr{}
				}
				dark := a.isDark(c)
				if ThemeHasWallpaperFor(th, dark) {
					return style.Background(a.effectiveSidebarBg(c, th, dark))
				}
				solid := false
				if th != nil {
					switch th.SidebarMaterial {
					case "solid":
						solid = true
					case "vibrancy":
						// Keep system vibrancy unless wallpaper is shown.
					default:
						if th.ID != "default" {
							solid = true
						}
					}
				}
				if !vib.Get() || a.sig.opaque.Get() || solid {
					return style.Background(adaptiveInk.SidebarBg)
				}
				return style.Attr{}
			}),
		)
		col.Children(func() {
			// The band of the traffic lights and the sidebar button
			// (sidebarToggle), which drags the window.
			ui.Box().Style(
				style.Height(func() style.Length { return style.Px(controlsBand(bar.Get())) }),
				style.Margin(0, -10, 4, -10),
			).DragWindow()
			navSel := ui.NewSelector(ui.NewMemo(func() Screen {
				_ = a.sig.screen.Get()
				return a.navScreen()
			}))
			ui.Column().Style(style.Gap(2)).Children(func() {
				a.navItem(navSel, ScreenHome, icHome, "home", locales.NavHome(), nil)
				a.navItem(navSel, ScreenQueue, icQueue, "queue", locales.NavQueue(), func() string {
					_ = a.sig.revJobStatus.Get()
					return countText(a.Store.Count(store.TabActive))
				})
				ui.Show(func() bool {
					_ = a.sig.revServer.Get()
					return a.Store.AppleLibraryOn()
				}, func() {
					ui.Column().Style(a.revealMotion()).Children(func() {
						a.navItem(navSel, ScreenLibrary, icShelf, "library", locales.NavLibrary(), nil)
					})
				})
				a.navItem(navSel, ScreenRecognize, icRecognize, "recognize", locales.NavRecognize(), nil)
				a.navItem(navSel, ScreenSettings, icSettings, "settings", locales.NavSettings(), nil)
			})
			// Let this gap contract at minimum height when a download,
			// maintenance and an update share the sidebar with the player.
			gap := ui.Spacer().Style(style.MinHeight(4))
			// A fading player leaves layout immediately. Keep it relative to
			// the full sidebar, not the footer that shrinks beneath it.
			a.playerSlot(gap)
			ui.Column().Children(func() {
				a.cloudNowSlot()
				a.nowSlot()
				a.hookProgressSlot()
				a.upgradeProgressSlot()
				a.updateSlot()
				if a.BrowserDemo != nil {
					a.browserDemoCard()
				} else {
					a.classicConsoleSlot()
					a.serverCard()
				}
			})
		})
	})
}

// sidebarMods with S open and close the sidebar where no View menu holds
// the key: Ctrl+Shift+S. On macOS the menu's Control-Command-S does.
var sidebarMods = ui.Ctrl | ui.Shift

// controlsBand is the height of the band the window controls sit in, and
// the sidebar button beside them: the title bar's band, or the content
// title bar's height where the controls hide (full screen) or draw none.
func controlsBand(bar ui.TitleBar) float32 {
	if bar.Height > 0 {
		return bar.Height
	}
	return 52
}

// toggleRight is where the sidebar button ends, from the window's left:
// beside the traffic lights, or in from the edge where there are none.
func toggleRight(bar ui.TitleBar) float32 {
	return toggleLeft(bar) + toggleSize
}

func toggleLeft(bar ui.TitleBar) float32 {
	if bar.Left > 0 {
		return bar.Left + 4
	}
	return 12
}

// toggleSize is the sidebar button's side.
const toggleSize = 28

// sidebarToggle is the sidebar button. It floats over the window's top-left
// corner beside the traffic lights, so it stays put while the sidebar
// opens and closes under it, as the system apps' does.
func (a *App) sidebarToggle() {
	c := ui.Current()
	bar := c.TitleBar()
	ui.Show(func() bool { return !a.isPhone() }, func() {
		isOpen := func() bool {
			return a.sidebarPushOpen() || a.sidebarDrawerOpen()
		}
		labelFn := func() string {
			if isOpen() {
				return locales.SidebarHide()
			}
			return locales.SidebarShow()
		}
		tooltipFn := func() string {
			if a.sig.suppressHoverTip != nil && a.sig.suppressHoverTip.Get() {
				return ""
			}
			_ = a.sig.revConn.Get()
			_ = a.sig.revServer.Get()
			_ = a.sig.appRuntime.Get()
			if !isOpen() {
				if st := a.serverState(); st.tone != toneOK {
					return st.host + ": " + st.word
				}
			}
			return labelFn()
		}
		b := ui.ButtonBase().Key("sidebar-toggle").Label(labelFn).Tooltip(tooltipFn).
			TooltipPlacement(ui.Placement{Side: ui.SideRight, Align: style.Center, Offset: 8}).
			OnHover(func(in bool) {
				if in && a.sig.suppressHoverTip != nil && a.sig.suppressHoverTip.Peek() {
					a.sig.suppressHoverTip.Set(false)
				}
			}).
			Style(
				style.Width(toggleSize), style.Height(toggleSize),
				style.Radius(radiusControl), style.Align(style.Center), style.Justify(style.Center),
				style.Position(style.Absolute),
				style.Left(func() style.Length { return style.Px(toggleLeft(bar.Get())) }),
				style.Top(func() style.Length { return style.Px((controlsBand(bar.Get()) - toggleSize) / 2) }),
				style.Hover(style.Background(adaptiveInk.Track)),
				style.Pressed(style.Background(adaptiveInk.TrackPressed)),
				style.Cursor(style.CursorPointer),
			)
		b.OnClick(func() {
			a.sidebarToggleAction()
		})
		b.Children(func() {
			ui.Icon(icSidebar).Style(style.FontSize(18), style.TextColor(adaptiveInk.Muted))
			ui.Show(func() bool {
				_ = a.sig.revConn.Get()
				_ = a.sig.revServer.Get()
				_ = a.sig.appRuntime.Get()
				return !isOpen() && a.serverState().tone != toneOK
			}, func() {
				ui.Box().Style(
					style.Width(7), style.Height(7), style.Radius(radiusFull),
					style.Background(func() style.Color {
						_ = a.sig.revConn.Get()
						_ = a.sig.revServer.Get()
						_ = a.sig.appRuntime.Get()
						return a.serverState().fg
					}),
					style.BorderWidth(1.5), style.BorderColor(adaptiveInk.Ground),
					style.Position(style.Absolute), style.Top(3), style.Right(2),
				)
			})
		})
	})
}

// followWidth keeps the window's width, and lets the sidebar close by
// itself as the window narrows past sidebarFits: an opening the user asked
// for in a narrow window lasts until the window is wide again.
func (a *App) followWidth(w float32) {
	a.winW = w
	if w >= sidebarFits {
		a.openNarrow = false
	}
	if uikit.LayoutModeFor(w) != LayoutTablet {
		a.closeSidebarDrawer()
	}
}

// SidebarShown reports whether the sidebar is open: as the user last left
// it, unless the window is too narrow for it and the user has not opened it
// there.
func (a *App) SidebarShown() bool {
	if a.Settings.HideSidebar {
		return false
	}
	return a.winW >= sidebarFits || a.openNarrow
}

// ToggleSidebar opens or closes the sidebar, and keeps the choice for the
// next launch.
func (a *App) ToggleSidebar() {
	if a.Screen == ScreenSetup {
		return
	}
	if a.SidebarShown() {
		a.Settings.HideSidebar, a.openNarrow = true, false
	} else {
		a.Settings.HideSidebar = false
		a.openNarrow = a.winW < sidebarFits
	}
	a.Act.ApplySettings(a.Settings)
	a.Sync()
}

func countText(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprint(n)
}

// navItem is a section of the sidebar: its icon bare, as Settings' own
// navigation draws them, and its reading.
func (a *App) navItem(navSel *ui.Selector[Screen], s Screen, ic *ui.SVG, key, name string, reading func() string) {
	isOn := func() bool {
		return navSel.Is(s)
	}
	item := ui.ButtonBase().Key(key).Label(name).Style(
		style.Height(28), style.Padding(0, 10, 0, 10), style.Gap(10),
		style.Radius(radiusControl), style.Align(style.Center), style.Justify(style.Start),
		style.Cursor(style.CursorPointer),
		style.Pressed(style.Background(adaptiveInk.TrackPressed)),
		style.When(isOn, style.Background(adaptiveInk.Track)),
		style.When(func() bool { return !isOn() }, style.Hover(style.Background(adaptiveInk.Wash))),
	)
	a.registerSidebarNavFocus(s, item)
	item.OnClick(func() {
		a.Go(s)
	})
	if s == ScreenSettings {
		item.OnHover(func(in bool) {
			if in {
				a.warmSettings()
			}
		})
	}
	item.Children(func() {
		ui.Box().Style(style.Width(22), style.Height(22), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Icon(ic).Style(style.FontSize(14), style.TextColor(func() style.Color {
				if isOn() {
					return adaptiveInk.Fg
				}
				return adaptiveInk.Muted
			}))
		})
		ui.Text(name).Style(style.FontSize(13), style.TextColor(adaptiveInk.Fg), style.Grow(1), style.SingleLine(true))
		if reading != nil {
			ui.Show(func() bool { return reading() != "" }, func() {
				ui.Text(reading).Style(style.Font(MonoFont), style.FontSize(11), style.FontWeight(500), style.FontFeatures("tnum"), style.SingleLine(true), style.TextColor(adaptiveInk.Muted))
			})
		}
	})
}

// connTone is how the connection stands.
type connTone int

const (
	toneOK connTone = iota
	toneWait
	toneBad
)

// serverStatus is what the sidebar's connection card shows: where
// downloads run, whether that place answers, and whether an account must
// log in again; the rest of the accounts' state is left to Settings.
type serverStatus struct {
	icon       *ui.SVG
	host, word string
	tone       connTone
	fg, soft   style.Color
}

func (a *App) serverState() serverStatus {
	st := serverStatus{icon: icServer, word: locales.SidebarLive(), tone: toneOK}
	switch a.Settings.Mode {
	case mode.Remote:
		st.host = hostOf(a.Settings.RemoteURL)
	case mode.Standalone:
		st.icon, st.host = icLaptop, locales.SidebarThisComputer()
		if a.Act.Shared() != "" {
			st.word = locales.SidebarShared()
		}
	default:
		st.host, st.word, st.tone = locales.SidebarNotConnected(), locales.SidebarSetUp(), toneBad
	}
	sv := &a.Store.Server
	issue := activeAccountIssue(sv.Accounts)
	allDisabled := allLocalAccountsDisabled(sv.Accounts, sv.Wrapper)
	signedOut := sv.Wrapper != nil && sv.Wrapper.Ready && !sv.Wrapper.LoggedIn
	switch {
	case st.tone == toneBad:
	case a.Act.StartErr() != "":
		st.word, st.tone = locales.SidebarDidNotStart(), toneBad
	case a.Act.Starting():
		st.word, st.tone = locales.SidebarStarting(), toneWait
	case a.Store.Conn.Phase == client.Offline:
		st.word, st.tone = locales.SidebarOffline(), toneBad
	case a.Store.Conn.Phase == client.Connecting:
		st.word, st.tone = locales.SidebarConnecting(), toneWait
	case sv.Health == nil && sv.HealthErr != "":
		st.word, st.tone = locales.StatusUnreachable(), toneBad
	case issue == accountIssueLocked:
		st.word, st.tone = locales.SidebarAccountLocked(), toneWait
	case issue == accountIssueDeviceLimit:
		st.word, st.tone = locales.SidebarAccountDeviceLimit(), toneWait
	case issue == accountIssueNeedsLogin:
		st.word, st.tone = locales.SidebarAccountNeedsLogin(), toneWait
	case allDisabled:
		st.word, st.tone = locales.SidebarAccountDisabled(), toneWait
	case signedOut:
		st.word, st.tone = locales.StatusSignedOut(), toneWait
	case sv.Health != nil && sv.Health.Status != "ok":
		st.word, st.tone = locales.SidebarCheck(), toneWait
	}
	st.fg, st.soft = adaptiveInk.OK, adaptiveInk.OKSoft
	switch st.tone {
	case toneWait:
		st.fg, st.soft = adaptiveInk.Warn, adaptiveInk.WarnSoft
	case toneBad:
		st.fg, st.soft = adaptiveInk.Bad, adaptiveInk.BadSoft
	}
	return st
}

// updateSlot shows a compact card above the connection card when an
// unskipped desktop update is available or installed and waiting for a
// restart. Clicking opens Settings → Updates.
func (a *App) updateSlot() {
	type updateKey struct {
		title     string
		sub       string
		breaking  bool
		available bool
		demo      bool
	}
	readKey := func() (updateKey, bool) {
		_ = a.sig.revUpdater.Get()
		if u := a.Updater; u != nil && u.HasPrompt() {
			title, sub := locales.SidebarUpdateAvailable(), ""
			breaking := u.IsBreakingUpdate()
			available := u.State == updater.PhaseAvailable && u.Available != nil
			if u.State == updater.PhaseReadyToRestart {
				title = locales.SidebarUpdateReady()
				sub = locales.SidebarRestartForVersion(u.Installed)
			} else if u.Available != nil {
				if breaking {
					title = locales.SidebarBreakingUpdate()
				}
				sub = "v" + u.Available.Version
			}
			return updateKey{title: title, sub: sub, breaking: breaking, available: available}, true
		}
		if d := a.BrowserDemo; d != nil && d.AvailableUpdate != nil {
			if upd := d.AvailableUpdate(); upd != nil && upd.Version != "" {
				return updateKey{title: locales.SidebarUpdateAvailable(), sub: upd.Version, demo: true}, true
			}
		}
		return updateKey{}, false
	}
	ui.Show(func() bool {
		_, ok := readKey()
		return ok
	}, func() {
		lastKey := ui.Untrack(func() updateKey {
			uk, _ := readKey()
			return uk
		})
		ui.Box().Key("update-slot-wrap").Style(
			style.Dynamic(func() style.Attr {
				if a.sidebarCompact() {
					return style.Padding(0, 0, 6, 0)
				}
				return style.Padding(0, 0, 8, 0)
			}),
			a.revealMotion(),
		).Children(func() {
			ui.DynamicOn(func() updateKey {
				if uk, ok := readKey(); ok {
					lastKey = uk
				}
				return lastKey
			}, func(uk updateKey) {
				if uk.title == "" {
					return
				}
				softBg, badgeBg, iconFg, subFg, ic := adaptiveInk.AccentSoft, adaptiveInk.Accent, adaptiveInk.AccentInk, adaptiveInk.Accent, icDown
				if uk.breaking {
					softBg, badgeBg, iconFg, subFg, ic = adaptiveInk.BadSoft, adaptiveInk.Bad, adaptiveInk.Raise, adaptiveInk.Bad, icWarn
				}
				card := ui.ButtonBase().Key("update-prompt").Style(a.sidebarCardPadding(), style.Gap(10), style.Radius(radiusControl), style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer)).Label(uk.title)
				paintSideFill(card, softBg, adaptiveInk.Track)
				card.OnClick(func() {
					if uk.demo {
						a.GoSettings("connection")
					} else {
						a.GoSettings("updates")
						if uk.available {
							a.OpenUpdateNotes()
						}
					}
				})
				card.OnHover(func(in bool) {
					if in {
						a.warmSettings()
					}
				})
				card.Children(func() {
					ui.Box().Style(style.Width(30), style.Height(30), style.Radius(radiusInner), style.Background(badgeBg), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						ui.Icon(ic).Style(style.FontSize(15), style.TextColor(iconFg))
					})
					ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(uk.title).Style(style.FontSize(12.5), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
						if uk.sub != "" {
							uikit.MetaText(uk.sub, 10.5).Style(style.TextColor(subFg), style.SingleLine(true), style.Ellipsis("…"))
						}
					})
				})
			})
		})
	})
}

func (a *App) browserDemoCard() {
	title := a.BrowserDemo.title()
	card := ui.ButtonBase().Key("browser-demo").Label(title).Style(
		style.Height(50), style.Padding(0, 10), style.Gap(10), style.Radius(radiusControl),
		style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer),
	)
	a.registerSidebarFooterFocus(card)
	paintSideFill(card, adaptiveInk.Wash, adaptiveInk.Track)
	card.OnClick(func() { a.GoSettings("connection") })
	card.OnHover(func(in bool) {
		if in {
			a.warmSettings()
		}
	})
	label := a.BrowserDemo.Label
	if label != "" {
		card.Tooltip(label)
	}
	card.Children(func() {
		ui.Box().Style(
			style.Width(30), style.Height(30), style.Radius(radiusInner),
			style.Background(adaptiveInk.AccentSoft), style.Align(style.Center), style.Justify(style.Center),
		).Children(func() {
			ui.Icon(icSliders).Style(style.FontSize(15), style.TextColor(adaptiveInk.Accent))
		})
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(title).Style(style.FontSize(12.5), style.FontWeight(600), style.SingleLine(true))
			if label != "" {
				ui.Text(label).Style(style.FontSize(10.5), style.FontFeatures("tnum"),
					style.TextColor(adaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"))
			}
		})
	})
}

// classicConsoleSlot offers a one-click return to the classic web console when
// running as the production /wasm/ console in a browser.
func (a *App) classicConsoleSlot() {
	if !a.BrowserConsole || a.SwitchToClassicConsole == nil {
		return
	}
	btn := ui.ButtonBase().Key("classic-console").
		Label(locales.SidebarClassicConsole()).
		Style(
			style.Padding(7, 10), style.Margin(0, 0, 6, 0), style.Gap(8),
			style.Radius(radiusControl), style.Align(style.Center), style.Justify(style.Start),
			style.Cursor(style.CursorPointer),
		)
	paintSideFill(btn, adaptiveInk.Wash, adaptiveInk.Track)
	btn.OnClick(func() {
		a.SwitchToClassicConsole()
	})
	btn.Children(func() {
		ui.Icon(icBack).Style(style.FontSize(13), style.TextColor(adaptiveInk.Muted))
		ui.Text(locales.SidebarClassicConsole()).Style(style.FontSize(12), style.FontWeight(550), style.TextColor(adaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"))
	})
}

// serverCard says where downloads run and whether that place answers; it
// opens Settings at the connection, and shows selected while Settings is
// up, as the sidebar's way there.
func (a *App) serverCard() {
	stateMemo := ui.NewMemo(func() serverStatus {
		_ = a.sig.revConn.Get()
		_ = a.sig.revServer.Get()
		_ = a.sig.appRuntime.Get()
		return a.serverState()
	})
	stateFn := stateMemo.Get
	card := ui.ButtonBase().Key("server").Style(a.sidebarCardPadding(), style.Gap(10), style.Radius(radiusControl), style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer)).
		Label(locales.SidebarConnectionSettings()).
		Value(func() string {
			st := stateFn()
			if st.host == "" {
				return st.word
			}
			return st.host + " · " + st.word
		})
	a.registerSidebarFooterFocus(card)
	paintSideFill(card, adaptiveInk.Wash, adaptiveInk.Track)
	card.OnClick(func() {
		sv := &a.Store.Server
		if activeAccountIssue(sv.Accounts) != accountIssueNone ||
			allLocalAccountsDisabled(sv.Accounts, sv.Wrapper) ||
			(sv.Wrapper != nil && sv.Wrapper.Ready && !sv.Wrapper.LoggedIn) {
			a.GoSettings("account")
			return
		}
		a.GoSettings("connection")
	})
	card.OnHover(func(in bool) {
		if in {
			a.warmSettings()
		}
	})
	card.Children(func() {
		ui.Box().Style(
			style.Width(30), style.Height(30), style.Radius(radiusInner),
			style.Background(func() style.Color { return stateFn().soft }),
			style.Align(style.Center), style.Justify(style.Center),
		).Children(func() {
			ui.Icon(func() *ui.SVG { return stateFn().icon }).Style(
				style.FontSize(15),
				style.TextColor(func() style.Color { return stateFn().fg }),
			)
		})
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(func() string { return stateFn().host }).Style(style.FontSize(12.5), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
			metaTextFn(func() string { return stateFn().word }, 10.5).Style(
				style.TextColor(func() style.Color {
					st := stateFn()
					if st.tone != toneOK {
						return st.fg
					}
					return adaptiveInk.Muted
				}),
				style.SingleLine(true),
			)
		})
	})
}

func hostOf(u string) string {
	u = strings.TrimSpace(u)
	if i := strings.Index(u, "://"); i >= 0 {
		u = u[i+3:]
	}
	return strings.TrimSuffix(u, "/")
}

// sidebarCompact reports when the window is near its 560 DIP minimum height
// so the footer cards (connection, update, maintenance) trim vertical padding
// and keep the worst-case 5-nav + mini-player + 4-card stack inside 560 DIP
// across taller DirectWrite and CJK fonts without altering taller windows.
func (a *App) sidebarCompact() bool {
	h := a.winHeight()
	return h > 0 && h < 600
}

func (a *App) sidebarCardPadding() style.Attr {
	return style.Dynamic(func() style.Attr {
		if a.sidebarCompact() {
			return style.Padding(5, 10)
		}
		return style.Padding(9, 10)
	})
}

// nowHeight is the height of the card of the job downloading now, and
// nowGap the room between it and the connection card under it: its slot
// opens and closes over both, upward into the empty room under the
// sections, so neither the sections nor the connection card move.
const nowHeight, nowGap = 56, 8

// Keep the last reading mounted through the closing slide. Within a batch
// a change of lead album only updates bindings, not the card or its height.
func (a *App) nowSlot() {
	current := ui.NewMemo(func() store.Batch {
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revNowHandoff.Get()
		b := a.Store.Batch()
		if b.Total() < 2 && b.Running == 0 {
			if j := a.effectiveNowJob(); j != nil {
				b.Running = 1
				b.Covers[0] = j
				return b
			}
			return store.Batch{}
		}
		return b
	})
	live := func() bool { return current.Get().Covers[0] != nil }
	reading := ui.NewSignal(ui.Untrack(current.Get))
	a.nowShown = reading.Peek().Covers[0]
	shown := ui.AnimateTo(func() float32 {
		if live() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: sidebarSlide, Ease: ui.EaseOut})

	ui.Watch(current.Get, func(b, _ store.Batch) {
		if j := b.Covers[0]; j != nil {
			a.nowShown = j
			reading.Set(b)
		}
	})
	ui.Watch(func() bool {
		return !live() && (shown.Get() < 0.01 || a.nowShown == nil)
	}, func(clear, _ bool) {
		if clear {
			a.nowShown = nil
			reading.Set(store.Batch{})
		}
	})

	slot := ui.Column().Key("now-slot").Style(
		style.Overflow(style.Clip),
		style.Height(func() style.Length {
			if reading.Get().Covers[0] == nil {
				return style.Px(0)
			}
			return style.Px((nowHeight + nowGap) * shown.Get())
		}),
		ui.LiveOpacity(shown),
	)
	slot.Children(func() {
		type cardKey struct {
			batch bool
			job   *store.Job
		}
		ui.DynamicOn(func() cardKey {
			b := reading.Get()
			if b.Total() > 1 {
				return cardKey{batch: true}
			}
			return cardKey{job: b.Covers[0]}
		}, func(k cardKey) {
			if k.batch {
				a.batchCard(reading.Get, live)
			} else if k.job != nil {
				a.nowCard(k.job)
			}
		})
	})
}

func nowButton() ui.Element {
	card := ui.ButtonBase().Key("now").Style(style.Height(nowHeight), style.Padding(8), style.Gap(10), style.Radius(radiusControl), style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer)).Label(locales.SidebarDownloadingNow())
	paintSideFill(card, adaptiveInk.Wash, adaptiveInk.Track)
	return card
}

func (a *App) nowCard(j *store.Job) {
	c := ui.Current()
	card := nowButton()
	a.flySourceCard(card, "now:"+j.ID, radiusControl)
	card.OnClick(func() {
		a.openingFrom("now:" + j.ID)
		a.OpenJob(j.ID)
	})
	card.Children(func() {
		cover := widgets.ShowCover(func() widgets.Cover {
			_ = a.sig.revJobStatus.Get()
			cur := a.Store.Job(j.ID)
			if cur == nil {
				cur = j
			}
			p := jobPalette(cur, false)
			return widgets.Cover{
				ArtTemplate: cur.ArtworkURL,
				ArtPx:       80,
				HoldArt:     a.holdArt,
				ArtKey:      artKey,
				Placeholder: p.Bg,
				Size:        40,
				Radius:      radiusInner,
				Color:       1,
			}
		})
		a.flySourceCoverShown(cover, "now:"+j.ID, radiusInner)
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(func() string {
				_ = a.sig.revJobStatus.Get()
				if cur := a.Store.Job(j.ID); cur != nil {
					return cur.Name()
				}
				return j.Name()
			}).Style(style.FontSize(12), style.FontWeight(600), style.Ellipsis("…"), style.SingleLine(true))
			subLine := ui.NewMemo(func() string {
				_ = a.jobRev(j.ID)
				_ = a.sig.revJobStatus.Get()
				_ = a.sig.etaTick.Get()
				cur := a.Store.Job(j.ID)
				if cur == nil {
					cur = j
				}
				line := locales.SidebarTracksProgress(cur.Done(), cur.TotalItems)
				if sp := cur.ShownSpeed(c.Now()); sp > 0 {
					line += " · " + format.Rate(sp)
				}
				return line
			})
			ui.Text(subLine.Get).Style(style.FontSize(10.5), style.FontWeight(500), style.FontFeatures("tnum"), style.SingleLine(true), style.TextColor(adaptiveInk.Muted), style.Margin(0, 0, 4, 0))
			widgets.ShowAlbumBar("now-bar", func() widgets.AlbumBar {
				_ = a.jobRev(j.ID)
				_ = a.sig.revJobStatus.Get()
				cur := a.Store.Job(j.ID)
				if cur == nil {
					cur = j
				}
				pal := jobPalette(cur, false)
				al, resolving := a.jobAlbum(cur)
				return widgets.AlbumBar{Album: al, Completed: adaptiveInk.OK, Skipped: adaptiveInk.Skip, Failed: adaptiveInk.Bad, Cancelled: adaptiveInk.Muted, Working: AccentFor(pal, a.rawTokens(c)),
					Live: adaptiveInk.Fg.Alpha(0.32), Track: adaptiveInk.Track, Resolving: resolving, Still: a.scrolling(), Height: 3}
			})
		})
	})
}

// paintSideFill paints a sidebar row or card's resting, hover, and pressed
// fills in a Draw callback so pointer movement across sidebar items takes
// MyGo's paint-only fast path without rebuilding the whole view.
func paintSideFill(b ui.Element, rest, hover style.Color) {
	uikit.PaintHoverBg(b, rest, hover, adaptiveInk.TrackPressed, radiusControl)
}
