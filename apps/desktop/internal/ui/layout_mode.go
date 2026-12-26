package ui

import (
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	playerui "amdl/apps/desktop/internal/ui/player"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
)

// winWidth returns the reactive window width in DIPs when mounted, falling
// back to the last recorded App.winW. Never panics when called outside a
// mounted window context.
func (a *App) winWidth() float32 {
	if a.sig.ready && a.sig.ctx != nil {
		if w := a.sig.ctx.Size().Get().Width; w > 0 {
			return w
		}
	}
	return a.winW
}

// winHeight returns the reactive window height in DIPs when mounted.
func (a *App) winHeight() float32 {
	if a.sig.ready && a.sig.ctx != nil {
		if h := a.sig.ctx.Size().Get().Height; h > 0 {
			return h
		}
	}
	return 0
}

func (a *App) layoutMode() LayoutMode { return uikit.LayoutModeFor(a.winWidth()) }
func (a *App) isPhone() bool          { return a.layoutMode() == LayoutPhone }
func (a *App) isTablet() bool         { return a.layoutMode() == LayoutTablet }
func (a *App) isDesktop() bool        { return a.layoutMode() == LayoutDesktop }

// isPhoneNow reports phone layout without subscribing to reactive signals or
// calling ui.Current(), safe for imperative helpers and event handlers.
func (a *App) isPhoneNow() bool {
	if a.sig.ctx != nil {
		if w := a.sig.ctx.Size().Peek().Width; w > 0 {
			return uikit.LayoutModeFor(w) == LayoutPhone
		}
	}
	return uikit.LayoutModeFor(a.winW) == LayoutPhone
}

// isTouchNow is the non-reactive counterpart to isTouch for imperative
// navigation and pointer/drag handlers.
func (a *App) isTouchNow() bool {
	if a.isPhoneNow() {
		return true
	}
	if a.sig.ctx != nil {
		return !a.sig.ctx.Preferences().Hover()
	}
	return false
}

// isTouch reports whether hover-only affordances should yield to touch-first
// controls (always visible primary actions, hidden desktop shortcut hints).
func (a *App) isTouch() bool {
	if a.isPhone() {
		return true
	}
	if a.sig.ready && a.sig.ctx != nil {
		return !a.sig.ctx.Preferences().Hover()
	}
	return false
}

// contentPadX returns the horizontal page gutter in DIPs for the active width.
func (a *App) contentPadX() float32 {
	switch {
	case a.isPhone():
		return 16
	case a.isCompact():
		return 20
	default:
		return 32
	}
}

// SetWebSafeArea updates safe-area and unshrunk virtual-keyboard insets
// measured from browser CSS env(safe-area-inset-*) and visualViewport.
func (a *App) SetWebSafeArea(in ui.Insets) {
	a.ensureSignals()
	a.sig.webSafeArea.Set(in)
}

func (a *App) webSafeArea() ui.Insets {
	if !a.sig.ready || a.sig.webSafeArea == nil {
		return ui.Insets{}
	}
	return a.sig.webSafeArea.Get()
}

// effectiveSafeArea returns the active platform + browser safe-area insets in
// window coordinates (used by full-window ui.Overlay / ui.DialogBase layers).
func (a *App) effectiveSafeArea() ui.Insets {
	var plat ui.Insets
	if a.sig.ready && a.sig.ctx != nil {
		plat = a.sig.ctx.SafeArea().Get()
	}
	web := a.webSafeArea()
	return ui.Insets{
		Top:    max(plat.Top, web.Top),
		Right:  max(plat.Right, web.Right),
		Bottom: max(plat.Bottom, web.Bottom),
		Left:   max(plat.Left, web.Left),
	}
}

// unappliedSafeArea returns only the portion of webSafeArea not already
// applied as root padding by MyGo's Context.SafeArea(). On native/Tester
// where SetInsets pads e.root, this is zero so insets are never double-counted.
func (a *App) unappliedSafeArea() ui.Insets {
	var plat ui.Insets
	if a.sig.ready && a.sig.ctx != nil {
		plat = a.sig.ctx.SafeArea().Get()
	}
	web := a.webSafeArea()
	return ui.Insets{
		Top:    max(0, web.Top-plat.Top),
		Right:  max(0, web.Right-plat.Right),
		Bottom: max(0, web.Bottom-plat.Bottom),
		Left:   max(0, web.Left-plat.Left),
	}
}

// sidebarPushOpen reports whether the desktop push sidebar is open and takes
// horizontal layout space from main.
func (a *App) sidebarPushOpen() bool {
	if !a.isDesktop() {
		return false
	}
	if a.sig.ready && a.sig.screen.Get() == ScreenSetup {
		return false
	}
	return a.sidebarOpen()
}

// sidebarDrawerOpen reports whether the tablet overlay sidebar drawer is open.
func (a *App) sidebarDrawerOpen() bool {
	if !a.isTablet() || !a.sig.ready {
		return false
	}
	if a.sig.screen.Get() == ScreenSetup {
		return false
	}
	return a.sig.drawerOpen.Get()
}

func (a *App) closeSidebarDrawer() {
	if a.sig.ready && a.sig.drawerOpen != nil && a.sig.drawerOpen.Peek() {
		a.sig.drawerOpen.Set(false)
	}
}

func (a *App) sidebarToggleAction() {
	if a.Screen == ScreenSetup {
		return
	}
	switch a.layoutMode() {
	case LayoutPhone:
		// Phone uses the bottom tab bar instead of a sidebar.
		return
	case LayoutTablet:
		a.ensureSignals()
		a.sig.drawerOpen.Set(!a.sig.drawerOpen.Peek())
	default:
		a.ToggleSidebar()
	}
}

// titlePlayerAllowed reports whether the centered title-bar mini player may
// mount. Phone always uses the floating bottom mini player instead.
func (a *App) titlePlayerAllowed() bool {
	return !a.isPhone() && !a.sidebarPushOpen() && !a.sidebarDrawerOpen()
}

// keyboardOpen reports whether a soft virtual keyboard is currently occluding
// the lower portion of the viewport (hardware home indicators stay <= 48 DIP
// while mobile soft keyboards are typically 220-360 DIP).
func (a *App) keyboardOpen() bool {
	return a.effectiveSafeArea().Bottom >= 120
}

// mobileTabBarShown reports whether the dedicated phone floating bottom tab
// capsule is rendered over the bottom of the shell. It yields while the virtual
// keyboard is open so bottom navigation never rides on top of the keyboard
// and crushes search/form content.
func (a *App) mobileTabBarShown() bool {
	if !a.isPhone() || a.keyboardOpen() {
		return false
	}
	if a.sig.ready {
		return a.sig.screen.Get() != ScreenSetup
	}
	return a.Screen != ScreenSetup
}

// mobilePlayerVisible reports whether the floating bottom mini-player pill is
// rendered above the phone tab bar.
func (a *App) mobilePlayerVisible() bool {
	return a.mobileTabBarShown() && a.Player != nil && a.Player.Active()
}

// pageBottomInset returns the extra bottom clearance needed inside page scroll
// containers and page-relative docks/bars (e.g. Home link dock, Settings
// restart bar) to stay clear of the floating Liquid Glass bottom tab bar and
// optional floating mini player above it.
func (a *App) pageBottomInset() float32 {
	if !a.mobileTabBarShown() {
		return 0
	}
	inset := a.unappliedSafeArea().Bottom + mobileTabBarBottom + mobileTabBarHeight
	if a.mobilePlayerVisible() {
		inset += mobilePlayerBarGap + mobilePlayerBarHeight
	}
	return inset
}

// overlayBottomInset returns the bottom offset in window coordinates for
// full-window ui.Overlay elements (toast, tunePanel) so they clear safe areas,
// the floating phone bottom tab bar, and the floating mini player without
// colliding.
func (a *App) overlayBottomInset() float32 {
	base := a.effectiveSafeArea().Bottom
	if a.playerExpanded() {
		if a.Player.Pane.Get() == spatialPane && !a.Player.Current().IsVideo {
			if playerui.NarrowPlayer(a.uiCtx().Size().Get()) {
				base += portraitSpatialInset
			}
			if a.isSpatialEC3Active() {
				base += spatialRibbonHeight
			}
		}
		return base + deckBottom + 8
	}
	if a.mobileTabBarShown() {
		base += mobileTabBarBottom + mobileTabBarHeight
		if a.mobilePlayerVisible() {
			base += mobilePlayerBarGap + mobilePlayerBarHeight
		}
	}
	return base
}

// mobileSettingsSection returns the active phone Settings drill-down category
// ("" shows the Settings category index).
func (a *App) mobileSettingsSection() string {
	if !a.sig.ready || a.sig.mobileSettingsSection == nil {
		return ""
	}
	return a.sig.mobileSettingsSection.Get()
}

func (a *App) setMobileSettingsSection(sec string) {
	a.ensureSignals()
	prev := a.sig.mobileSettingsSection.Peek()
	a.sig.mobileSettingsSection.Set(sec)
	if a.isPhoneNow() && prev == "account" && sec != "account" {
		a.dismissAccountSectionDialogs()
		a.SyncStore()
	}
}

// albumMobilePane returns the active lower tab on phone Album Detail
// (0 = Tracks, 1 = Activity).
func (a *App) albumMobilePane() int {
	if !a.sig.ready || a.sig.albumMobilePane == nil {
		return 0
	}
	return a.sig.albumMobilePane.Get()
}

func (a *App) setAlbumMobilePane(pane int) {
	a.ensureSignals()
	a.sig.albumMobilePane.Set(pane)
}

// mobileTabBar renders the dedicated narrow-screen floating Liquid Glass
// capsule navigation bar (Home, Queue with active count badge, Library when
// enabled, Settings with connection/update attention indicator), reusing the
// same glass.Glass capsule chrome as the floating link dock and restart bar.
func (a *App) mobileTabBar() {
	ui.Show(a.mobileTabBarShown, func() {
		c := ui.Current()
		activeScreen := ui.NewMemo(func() Screen {
			_ = a.sig.screen.Get()
			return a.navScreen()
		})
		navSel := ui.NewSelector(activeScreen)
		tabEls := map[Screen]ui.Element{}
		phase := ui.NewAnimated(1, uikit.SegmentSlide)
		var from ui.Rect
		var bar ui.Element
		local := func(scr Screen) ui.Rect {
			el, ok := tabEls[scr]
			if !ok || !el.Valid() || !bar.Valid() {
				return ui.Rect{}
			}
			r, parent := el.LayoutBounds(), bar.LayoutBounds()
			if r.Empty() || parent.Empty() {
				return ui.Rect{}
			}
			r.X -= parent.X
			r.Y -= parent.Y
			return r
		}
		ui.Watch(activeScreen.Get, func(next, prev Screen) {
			start := local(prev)
			if phase.Peek() < 1 && !start.Empty() {
				start = uikit.SelectionBox(from, start, phase.Peek())
			}
			from = start
			target := local(next)
			if from.Empty() || target.Empty() || from == target {
				phase.Jump(1)
				return
			}
			phase.Jump(0)
			phase.Animate(1, uikit.ControlMotion(c, "MobileTab", uikit.SegmentSlide))
		})
		still := ui.NewMemo(func() bool { return phase.Get() >= 1 })

		ui.Row().Key("mobile-tab-bar-lane").Style(
			style.Position(style.Absolute),
			style.Left(0), style.Right(0),
			style.Dynamic(func() style.Attr {
				sb := a.unappliedSafeArea().Bottom
				return style.Of(
					style.Bottom(mobileTabBarBottom+sb),
					style.Padding(0, 16),
				)
			}),
			style.Justify(style.Center),
		).PassThrough(true).Children(func() {
			ui.Box().Style(
				style.Width(style.Fill),
				style.MaxWidth(mobileTabBarMaxWidth),
				style.Height(mobileTabBarHeight),
			).Children(func() {
				widgets.ShowSoftShadowStatic(widgets.SoftShadow{
					OffsetY: 18,
					Blur:    40,
					Spread:  -14,
					Radius:  mobileTabBarHeight / 2,
					Color:   style.RGBA(0, 0, 0, 0.4),
					Ground:  style.Transparent,
				})
				bar = ui.Row().Key("mobile-tab-bar").Style(
					style.Width(style.Fill),
					style.Height(style.Fill),
					style.Padding(4),
					style.Gap(2),
					style.Align(style.Stretch),
					style.Radius(radiusFull),
					style.BorderWidth(1), style.BorderColor(adaptiveInk.Line),
				).Material(glass.Glass{})
				ui.Effect(func() {
					_ = phase.Get()
					bar.Repaint()
				})
				bar.Draw(func(p *ui.Painter, at ui.Rect) {
					t := phase.Peek()
					if t >= 1 {
						return
					}
					target := local(activeScreen.Peek())
					if target.Empty() {
						return
					}
					r := uikit.SelectionBox(from, target, t)
					r.X += at.X
					r.Y += at.Y
					p.Fill(r, adaptiveInk.Track, radiusFull)
				})
				bar.Children(func() {
					a.mobileTabItem(navSel, still.Get, tabEls, ScreenHome, icHome, "mobile-tab-home", locales.NavHome(), nil, nil)
					a.mobileTabItem(navSel, still.Get, tabEls, ScreenQueue, icQueue, "mobile-tab-queue", locales.NavQueue(), func() string {
						_ = a.sig.revJobStatus.Get()
						return countText(a.Store.Count(store.TabActive))
					}, nil)
					ui.Show(func() bool {
						_ = a.sig.revServer.Get()
						return a.Store != nil && a.Store.AppleLibraryOn()
					}, func() {
						a.mobileTabItem(navSel, still.Get, tabEls, ScreenLibrary, icShelf, "mobile-tab-library", locales.NavLibrary(), nil, nil)
					})
					a.mobileTabItem(navSel, still.Get, tabEls, ScreenRecognize, icRecognize, "mobile-tab-recognize", locales.NavRecognize(), nil, nil)
					a.mobileTabItem(navSel, still.Get, tabEls, ScreenSettings, icSettings, "mobile-tab-settings", locales.NavSettings(), nil, func() (style.Color, bool) {
						_ = a.sig.revConn.Get()
						_ = a.sig.revServer.Get()
						_ = a.sig.revUpdater.Get()
						_ = a.sig.appRuntime.Get()
						if st := a.serverState(); st.Tone != toneOK {
							return st.Fg, true
						}
						if u := a.Updater; u != nil && u.HasPrompt() {
							if u.IsBreakingUpdate() {
								return adaptiveInk.Bad, true
							}
							return adaptiveInk.Accent, true
						}
						if d := a.BrowserDemo; d != nil && d.AvailableUpdate != nil {
							if upd := d.AvailableUpdate(); upd != nil && upd.Version != "" {
								return adaptiveInk.Accent, true
							}
						}
						if st := a.browserFilesStatus(); st != nil {
							s := st.Get()
							if s.MirrorError != "" || s.ZipError != "" {
								return adaptiveInk.Bad, true
							}
							if s.Supported && s.State == "prompt" {
								return adaptiveInk.Warn, true
							}
						}
						return style.Color{}, false
					})
				})
			})
		})
	})
}

func (a *App) mobileTabItem(
	navSel *ui.Selector[Screen],
	still func() bool,
	tabEls map[Screen]ui.Element,
	target Screen,
	ic *ui.SVG,
	key, name string,
	badge func() string,
	dot func() (style.Color, bool),
) {
	isOn := func() bool { return navSel.Is(target) }
	btn := ui.ButtonBase().Key(key).Label(name).Style(
		style.Grow(1), style.Basis(0), style.MinWidth(0),
		style.Height(style.Fill),
		style.Radius(radiusFull),
		style.Align(style.Center), style.Justify(style.Center),
		style.Cursor(style.CursorPointer),
		style.When(func() bool { return isOn() && still() }, style.Background(adaptiveInk.Track)),
		style.Pressed(style.Background(adaptiveInk.TrackPressed)),
	)
	tabEls[target] = btn
	ui.OnCleanup(func() {
		if tabEls[target] == btn {
			delete(tabEls, target)
		}
	})
	btn.OnClick(func() {
		if target == ScreenSettings {
			a.mobileSettingsPending = ""
			a.setMobileSettingsSection("")
		}
		if a.Screen == ScreenAlbum || a.Screen != target || (target == ScreenHome && a.Store != nil && a.Store.Search.Artist.ID != "") {
			a.goScreen(target, false)
		}
	})
	btn.Children(func() {
		ui.Column().Style(style.Align(style.Center), style.Justify(style.Center), style.Gap(2)).Children(func() {
			ui.Box().Style(style.Width(26), style.Height(22), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Icon(ic).Style(style.FontSize(18), style.TextColor(func() style.Color {
					if isOn() {
						return adaptiveInk.Accent
					}
					return adaptiveInk.Muted
				}))
				if badge != nil {
					ui.Show(func() bool { return badge() != "" }, func() {
						ui.Box().Style(
							style.Position(style.Absolute), style.Top(-3), style.Right(-8),
							style.MinWidth(15), style.Height(15), style.Padding(0, 4),
							style.Radius(radiusFull), style.Background(adaptiveInk.Accent),
							style.Align(style.Center), style.Justify(style.Center),
						).Children(func() {
							ui.Text(badge).Style(
								style.FontSize(9.5), style.FontWeight(700),
								style.FontFeatures("tnum"), style.SingleLine(true),
								style.TextColor(adaptiveInk.AccentInk),
							)
						})
					})
				}
				if dot != nil {
					ui.Show(func() bool {
						_, ok := dot()
						return ok
					}, func() {
						ui.Box().Style(
							style.Position(style.Absolute), style.Top(-1), style.Right(-2),
							style.Width(7), style.Height(7), style.Radius(radiusFull),
							style.Background(func() style.Color {
								col, _ := dot()
								return col
							}),
						)
					})
				}
			})
			ui.Text(name).Style(
				style.FontSize(10.5),
				style.FontWeight(600),
				style.SingleLine(true),
				style.Ellipsis("…"),
				style.TextColor(func() style.Color {
					if isOn() {
						return adaptiveInk.Accent
					}
					return adaptiveInk.Muted
				}),
			)
		})
	})
}

// mobileHeaderBar renders a compact 48 DIP top navigation strip with a back
// button, centered/leading title, and optional trailing actions for mobile
// sub-views (e.g. Settings category detail).
func (a *App) mobileHeaderBar(key, backLabel, title string, onBack func(), right func()) {
	ui.Row().Key(key).Style(
		style.Width(style.Fill),
		style.Height(mobileTopBarHeight),
		style.Padding(0, 12, 0, 8),
		style.Gap(8),
		style.Align(style.Center),
		style.BorderColor(adaptiveInk.Line),
		style.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		back := button(buttonGhost, backLabel, icBack).Key(key+"-back").Style(
			style.Height(40), style.NoShrink(true),
		)
		back.OnClick(onBack)
		ui.Text(title).Style(
			style.FontSize(15), style.FontWeight(650),
			style.Grow(1), style.Shrink(1), style.MinWidth(0),
			style.SingleLine(true), style.Ellipsis("…"),
			style.TextColor(adaptiveInk.Fg),
		)
		if right != nil {
			right()
		}
	})
}

// sidebarDrawer renders the tablet overlay sidebar (640 <= winW < 820) over
// main content with a tap-to-dismiss scrim so opening navigation never crushes
// the active page.
func (a *App) sidebarDrawer(vib ui.Reader[bool], drawer *ui.Animated) {
	ui.Show(func() bool { return a.isTablet() && drawer.Get() >= 0.5 }, func() {
		progress := func() float32 {
			return min(1, max(0, drawer.Get()/sidebarWidth))
		}
		ui.Box().Key("sidebar-drawer-layer").Style(
			style.Position(style.Absolute),
			style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
		).Children(func() {
			scrim := ui.ButtonBase().Key("sidebar-drawer-scrim").Label(locales.SidebarHide()).Style(
				style.Position(style.Absolute),
				style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
				style.Background(func() style.Color {
					return style.RGBA(0, 0, 0, 0.36*progress())
				}),
			)
			scrim.OnClick(a.closeSidebarDrawer)

			panel := ui.Column().Key("sidebar-drawer").Style(
				style.Position(style.Absolute),
				style.Top(0), style.Bottom(0),
				style.Left(func() style.Length { return style.Px(drawer.Get() - sidebarWidth) }),
				style.Width(sidebarWidth),
				style.Overflow(style.Clip),
				style.Shadow(style.BoxShadow{X: 8, Y: 0, Blur: 28, Spread: 0, Color: style.RGBA(0, 0, 0, 0.32)}),
			)
			panel.Children(func() {
				a.sidebarContent(vib, true)
			})
		})
	})
}
