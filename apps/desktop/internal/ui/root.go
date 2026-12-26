package ui

import (
	"runtime"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

// shortcutLabel names the field's shortcut as the platform writes it.
var shortcutLabel = map[bool]string{true: "⌘L", false: "Ctrl L"}[runtime.GOOS == "darwin"]

// WatchChrome runs fn whenever theme, sidebar visibility, setup containment, or
// UI locale changes so the host window can sync native appearance and menus.
func (a *App) WatchChrome(fn func()) {
	a.ensureSignals()
	c := ui.Current()
	ui.Effect(func() {
		_ = a.sig.theme.Get()
		_ = a.sig.sidebar.Get()
		_ = a.sig.screen.Get()
		_ = a.sig.setupBlocks.Get()
		_ = c.Locale()
		fn()
	})
}

var appsByContext sync.Map // map[*ui.Context]*App

func bindWindowApp(c *ui.Context, a *App) {
	if c == nil || a == nil {
		return
	}
	appsByContext.Store(c, a)
	ui.OnCleanup(func() {
		appsByContext.Delete(c)
	})
}

// windowApp resolves the main window for shared controls. Standalone
// widgets and secondary panels need not have an App.
func windowApp(c *ui.Context) *App {
	v, _ := appsByContext.Load(c)
	a, _ := v.(*App)
	return a
}

// View builds the main window.
func (a *App) View() {
	a.ensureSignals()
	if a.Screen == ScreenAlbum && a.Store != nil {
		a.followAlbumJob()
	}
	c := ui.Current()
	a.attachCtx(c)
	bindWindowApp(c, a)
	widgets.BindMotionScaler(c, a.tune.slowed)
	a.syncTextsLocale()
	winSize := c.Size()
	vib := c.Vibrancy()
	hidden := c.WindowHidden()

	a.shortcuts()
	if a.PageMotion && a.Screen != ScreenSetup {
		a.primePageText(c)
	}

	ui.Effect(func() {
		_ = c.Locale()
		a.syncTextsLocale()
	})

	ui.Effect(func() {
		_ = a.sig.revLogin.Get()
		a.set.login.settle(a.Store.Login)
		a.su.login.settle(a.Store.Login)
	})

	// Follow window width for sidebar auto-collapse and compact layout.
	ui.Watch(func() float32 { return winSize.Get().Width }, func(w, _ float32) {
		a.followWidth(w)
		a.sig.sidebar.Set(a.SidebarShown())
	})
	a.followWidth(winSize.Peek().Width)

	// Pause high-frequency Store domain fanout while the main window is hidden.
	ui.Watch(hidden.Get, func(h, _ bool) {
		a.SetWindowHidden(h)
	})
	a.watchRecognizePlayback()

	// Redirect away from Library if the last Apple Library account is disabled.
	ui.Watch(func() bool {
		_ = a.sig.revServer.Get()
		return a.sig.screen.Get() == ScreenLibrary && a.Store.Server.Accounts != nil && !a.Store.AppleLibraryOn()
	}, func(leave, _ bool) {
		if leave {
			a.Go(ScreenHome)
		}
	})

	// Release a deferred first entry into Settings the moment its initial
	// Server/Config snapshot arrives (or if the backend becomes unreachable).
	ui.OnCleanup(a.cancelSettingsWarm)
	ui.Watch(func() bool {
		_ = a.sig.revSettingsForm.Get()
		_ = a.sig.revServer.Get()
		_ = a.sig.revConfig.Get()
		_ = a.sig.revConn.Get()
		_ = a.sig.appRuntime.Get()
		return a.set.warming && !a.settingsNeedsWarm()
	}, func(ready, _ bool) {
		if ready {
			a.finishSettingsWarm()
		}
	})

	// Keep sidebar accounts synced via SSE push invalidation when visible and
	// past setup; only fall back to periodic polling while the SSE feed is not
	// live.
	var cancelPoll func()
	ui.OnCleanup(func() {
		if cancelPoll != nil {
			cancelPoll()
		}
	})
	type accountsWatchKey struct {
		visible bool
		live    bool
		invSeq  uint64
	}
	accountsWatch := ui.NewMemo(func() accountsWatchKey {
		_ = a.sig.revConn.Get()
		_ = a.sig.revServer.Get()
		return accountsWatchKey{
			visible: a.sig.screen.Get() != ScreenSetup && !hidden.Get(),
			live:    a.Store.Conn.Phase == client.Live,
			invSeq:  a.Store.AccountsInvSeq(),
		}
	})
	ui.Effect(func() {
		k := accountsWatch.Get()
		if cancelPoll != nil {
			cancelPoll()
			cancelPoll = nil
		}
		if !k.visible {
			return
		}
		a.Store.WatchAccounts()
		if !k.live {
			var poll func()
			poll = func() {
				a.Store.WatchAccounts()
				cancelPoll = c.After(store.ServerEvery, poll)
			}
			cancelPoll = c.After(store.ServerEvery, poll)
		}
	})

	// Refresh running jobs' speed and ETA every 2s so stalled downloads age
	// and clear even when no new progress events arrive.
	const etaRefreshEvery = 2 * time.Second
	var cancelETA func()
	ui.OnCleanup(func() {
		if cancelETA != nil {
			cancelETA()
		}
	})
	nowRunning := ui.NewMemo(func() bool {
		_ = a.sig.revJobStatus.Get()
		return a.Store != nil && a.Store.Now() != nil
	})
	ui.Effect(func() {
		running := nowRunning.Get()
		isHidden := hidden.Get()
		if cancelETA != nil {
			cancelETA()
			cancelETA = nil
		}
		if running && !isHidden {
			var tick func()
			tick = func() {
				a.bumpETA()
				cancelETA = c.After(etaRefreshEvery, tick)
			}
			cancelETA = c.After(etaRefreshEvery, tick)
		}
	})

	ui.OnCleanup(func() { a.forgetTheme(c) })
	a.syncTheme(c)
	ui.Watch(func() struct {
		mode     string
		themes   uint64
		draft    uint64
		osAccent s.Color
		font     string
	} {
		_ = c.Locale()
		_ = a.sig.revSettingsForm.Get()
		_ = a.sig.appRuntime.Get()
		return struct {
			mode     string
			themes   uint64
			draft    uint64
			osAccent s.Color
			font     string
		}{
			mode:     a.sig.theme.Get(),
			themes:   a.sig.revThemes.Get(),
			draft:    a.sig.revThemeDraft.Get(),
			osAccent: c.Preferences().Accent,
			font:     a.effectiveUIFont(),
		}
	}, func(_, _ struct {
		mode     string
		themes   uint64
		draft    uint64
		osAccent s.Color
		font     string
	}) {
		a.syncTheme(c)
	})
	a.registerDarkMemo(c)
	a.bindNowHandoff(c)
	a.bindBrowserFiles()

	shown := func() bool {
		return a.sidebarPushOpen()
	}
	type sideState struct {
		open     bool
		measured bool
		inSetup  bool
	}
	readSide := func() sideState {
		return sideState{
			open:     shown(),
			measured: winSize.Get().Width > 0,
			inSetup:  a.sig.screen.Get() == ScreenSetup,
		}
	}
	initSideState := ui.Untrack(readSide)
	initSide := float32(0)
	if initSideState.open {
		initSide = sidebarWidth
	}
	side := ui.NewAnimated(initSide, ui.Animation{Duration: sidebarSlide, Ease: ui.EaseOut})
	ui.Watch(readSide, func(next, prev sideState) {
		target := float32(0)
		if next.open {
			target = sidebarWidth
		}
		if (!prev.measured && next.measured) || !a.isDesktop() || next.inSetup || prev.inSetup {
			// Initial viewport measurement (e.g. WASM before first ResizeObserver /
			// drawFrame), entering narrow tiers, or transitioning into/out of
			// full-screen Setup settles the push sidebar immediately so frame 0
			// never displays a split sidebar alongside Setup.
			side.Jump(target)
			return
		}
		side.Animate(target, a.tune.slowed(ui.Animation{Duration: sidebarSlide, Ease: ui.EaseOut}))
	})

	drawer := ui.NewAnimated(0, ui.Animation{Duration: sidebarSlide, Ease: ui.EaseOut})
	ui.Watch(a.sidebarDrawerOpen, func(open, _ bool) {
		target := float32(0)
		if open {
			target = sidebarWidth
		}
		if !a.isTablet() || !a.PageMotion || a.NoMotion || c.Preferences().ReduceMotion {
			drawer.Jump(target)
			return
		}
		drawer.Animate(target, a.tune.slowed(ui.Animation{Duration: sidebarSlide, Ease: ui.EaseOut}))
	})

	ui.Effect(func() {
		_ = a.isCompact()
	})
	sideWidth := func() float32 {
		if !a.isDesktop() {
			return 0
		}
		sw := side.Get()
		if sw < 0.5 {
			return 0
		}
		return sw
	}
	a.sideWidthFn = sideWidth
	ui.OnCleanup(func() {
		a.sideWidthFn = nil
	})
	pageWidth := func() float32 {
		return max(0, winSize.Get().Width-sideWidth())
	}
	titleClear := &titleClearance{
		leftW:  ui.NewSignal(float32(0)),
		rightW: ui.NewSignal(float32(0)),
	}

	root := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill))
	a.rootEl = root
	ui.OnCleanup(func() {
		if a.rootEl == root {
			a.rootEl = ui.Element{}
		}
	})
	root.ObserveInput(a.observeUserInput)
	a.linkTarget(root)
	a.fileTarget(root)
	a.bindOrderRoot(root)
	a.bindDRMOrderRoot(root)
	a.bindQueueRoot(root)
	a.flightQ(root)

	root.Children(func() {
		a.wallpaperLayer()
		shell := ui.Column().Key("shell").Style(
			s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0),
			s.Dynamic(func() s.Attr {
				ua := a.unappliedSafeArea()
				bottom := ua.Bottom
				if a.mobileTabBarShown() {
					// mobileTabBar extends its background into the home-indicator strip.
					bottom = 0
				}
				return s.Padding(ua.Top, ua.Right, bottom, ua.Left)
			}),
		)
		shell.Children(func() {
			page := ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0), s.Align(s.Stretch))
			page.Children(func() {
				a.sidebar(vib, side)
				main := ui.Box().Style(
					s.Grow(1), s.Shrink(1), s.MinWidth(0),
					s.Background(func() s.Color {
						_ = a.sig.revThemes.Get()
						_ = a.sig.revThemeDraft.Get()
						if a.hasWallpaper(c) {
							return s.Transparent
						}
						return adaptiveInk.Ground
					}),
					s.Overflow(func() s.OverflowMode {
						_ = a.sig.fly.Get()
						if !a.fly.overSidebar() {
							return s.Clip
						}
						return s.Visible
					}),
				)
				mainSize := main.Size()
				ui.Watch(mainSize.Get, func(sz, _ ui.Size) {
					a.fly.main = main.LayoutBounds()
					a.sig.mainSize.Set(sz)
				})
				ui.Effect(func() {
					_ = mainSize.Get()
					_ = a.sig.fly.Get()
					a.fly.main = main.LayoutBounds()
				})
				main.Children(func() {
					// Absolute children paint above the flow, in the order they
					// are built, so the content is a layer of its own over the
					// backdrop.
					a.backdrop()
					content := ui.Box().Key("content").Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0))
					a.growUnder(content)
					content.Children(func() {
						ui.Show(func() bool { return a.sig.screen.Get() == ScreenSetup }, func() {
							ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0)).Children(func() {
								a.setupScreen()
							})
						}, func() {
							a.titleBar(sideWidth, func() bool {
								_ = a.sig.fly.Get()
								return !a.fly.grow
							}, titleClear)
							ui.Box().Style(
								s.Position(s.Absolute),
								s.Top(0),
								s.Left(0), s.Right(0), s.Bottom(0),
							).Children(func() { a.screens(pageWidth) })
						})
					})
					ui.Show(func() bool {
						_ = a.sig.fly.Get()
						sc := a.sig.screen.Get()
						return a.fly.grow && sc != ScreenSetup && (sc == ScreenAlbum || a.fly.moving)
					}, func() {
						a.growDim()
						a.growSurface(sideWidth, pageWidth, titleClear)
						ui.Show(func() bool {
							_ = a.sig.fly.Get()
							return a.fly.moving
						}, func() {
							a.flightGuard()
						})
					})
				})
			})
			a.mobileTabBar()
			a.sidebarDrawer(vib, drawer)
			a.wallpaperTopEdgeFeather(sideWidth)
			ui.Show(func() bool { return a.sig.screen.Get() != ScreenSetup }, func() {
				a.sidebarToggle()
				a.playerTitleSlot(func() bool { return !a.titlePlayerAllowed() }, titleClear)
				a.mobilePlayerBar()
			})
			// Home's field is where links land there; elsewhere a card
			// over the whole shell (including tablet drawer) shows it.
			ui.Show(func() bool {
				return a.sig.linkOver.Get() && a.sig.screen.Get() != ScreenHome && a.sig.screen.Get() != ScreenSetup
			}, func() {
				a.dropZone()
			})
			ui.Show(func() bool {
				return a.sig.fileOver.Get() && !a.sig.cloudOpen.Get() && a.sig.screen.Get() != ScreenSetup
			}, func() {
				a.fileDropZone()
			})
		})
		a.codecDragGhost()
		a.drmDragGhost()
		a.queueDragGhost()
		a.playerOverlay(shell)
	})
	a.cloudDialog()
	a.deleteDialog()
	a.removeDialog()
	a.clearDialog()
	a.artistConfirmDialog()
	a.downloadSheet()
	a.hookDialog()
	a.ruleDialog()
	a.updateNotesDialog()
	a.wrapperConnectDialog()
	a.toast()
	a.tunePanel()
	a.scrollbars()
	// Last: keep root transparent when vibrancy paints behind the sidebar.
	c.Root().Style(s.Background(func() s.Color {
		if vib.Get() {
			return s.Transparent
		}
		return adaptiveInk.Ground
	}))
}

// shortcuts are the window's keys: Cmd+1 home, Cmd+2 the queue, Cmd+3 the
// library, Cmd+, settings, Cmd+L home's field from any screen, and the
// sidebar's, which the View menu holds on macOS (sidebarKey).
func (a *App) shortcuts() {
	a.ensureSignals()
	k := &a.keys
	if k.home == nil {
		k.toggle, k.field = a.sidebarToggleAction, a.FocusField
		k.home = func() { a.Go(ScreenHome) }
		k.queue = func() { a.Go(ScreenQueue) }
		k.library = func() {
			if a.Store.AppleLibraryOn() {
				a.Go(ScreenLibrary)
			}
		}
		k.settings = func() { a.Go(ScreenSettings) }
		k.tune = func() {
			a.SetTuneOpen(!a.tune.open)
		}
	}
	ui.Show(func() bool { return a.sig.screen.Get() != ScreenSetup }, func() {
		if runtime.GOOS != "darwin" {
			ui.Shortcut(sidebarMods, ui.KeyS, k.toggle)
		}
		ui.Shortcut(ui.Cmd, ui.KeyL, k.field)
		ui.Shortcut(ui.Cmd, ui.Key1, k.home)
		ui.Shortcut(ui.Cmd, ui.Key2, k.queue)
		ui.Shortcut(ui.Cmd, ui.Key3, k.library)
		ui.Shortcut(ui.Cmd, ui.KeyComma, k.settings)
	})
	ui.Shortcut(ui.Ctrl|ui.Alt, ui.KeyM, k.tune)
	ui.Show(func() bool { return a.sig.screen.Get() == ScreenAlbum && !a.playerExpanded() }, func() {
		ui.Shortcut(0, ui.KeyEscape, func() {
			if a.tune.rec.viewing {
				a.exitMotionPlayback()
				return
			}
			a.backKeyedReturn = true
			a.Back()
		})
	})
	ui.Show(func() bool { return a.sig.screen.Get() == ScreenHome && !a.playerExpanded() }, func() {
		a.homeKeys()
	})
}

// captionGap is the room kept between the title bar's buttons and the window
// buttons at its right. Windows' caption buttons are 46 wide and take
// the hover over their whole box, so a button 8 from them is a slip away
// from Close; the other systems' controls are small and round.
var captionGap = captionGapFor(runtime.GOOS)

func captionGapFor(goos string) float32 {
	if goos == "windows" {
		return 16
	}
	return 8
}

// titleClearance tracks the active album title bar's leading (Back) and
// trailing (actions) widths so the centered title-bar mini player can stay
// fixed at window center whenever space permits and yield cleanly only when
// narrow windows would otherwise collide with the buttons.
type titleClearance struct {
	leftOwner, rightOwner ui.Element
	leftW, rightW         *ui.Signal[float32]
}

// titleBar is the content's top strip, which drags the window, clear of
// the window controls; with the sidebar closed it keeps the traffic lights
// and the sidebar button (sidebarToggle) on the content's own ground, and
// smoothly follows the animated sidebar width as it opens or closes.
func (a *App) titleBar(sideWidth func() float32, page func() bool, tc *titleClearance) {
	c := ui.Current()
	bar := c.TitleBar()
	album := func() bool {
		_ = a.sig.fly.Get()
		return page() && (a.sig.screen.Get() == ScreenAlbum || a.fly.moving)
	}
	// On phone root tabs (Home, Queue, Library, Settings), omit the empty
	// 52 DIP desktop drag strip so content starts cleanly near the top.
	ui.Show(func() bool { return !a.isPhone() || album() }, func() {
		ui.Row().Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.ZIndex(2),
			s.Height(func() s.Length {
				if a.isPhone() {
					return s.Px(mobileTopBarHeight)
				}
				return s.Px(max(52, bar.Get().Height))
			}),
			s.PaddingStart(func() float32 {
				if a.isPhone() {
					return 10
				}
				minPad := float32(18)
				if a.isStandaloneVideoScreen() {
					minPad = a.videoDetailPadX()
				}
				return max(minPad, toggleRight(bar.Get())+10-sideWidth())
			}),
			s.PaddingEnd(func() float32 {
				if a.isPhone() {
					return 12
				}
				if r := bar.Get().Right; r > 0 {
					return r + captionGap
				}
				if a.isStandaloneVideoScreen() {
					return a.videoDetailPadX()
				}
				return 18
			}),
			s.Gap(10), s.Align(s.Center),
		).DragWindow().Children(func() {
			// Back and the page's buttons come and go with the page, Back
			// naming where it went.
			ui.Show(album, func() {
				backWrap := ui.Row().Style(s.Align(s.Center), s.MinWidth(0), s.Shrink(1))
				if tc != nil {
					tc.leftOwner = backWrap
					backSize := backWrap.Size()
					ui.Watch(backSize.Get, func(sz, _ ui.Size) {
						if tc.leftOwner == backWrap {
							tc.leftW.Set(sz.Width)
						}
					})
					ui.OnCleanup(func() {
						if tc.leftOwner == backWrap {
							tc.leftOwner = ui.Element{}
							tc.leftW.Set(0)
						}
					})
				}
				backWrap.Children(func() {
					type backKey struct {
						in           bool
						phone        bool
						text         string
						videoTheater bool
					}
					ui.DynamicOn(func() backKey {
						_ = a.sig.revSearch.Get()
						_ = a.sig.revArtist.Get()
						in := a.sig.screen.Get() == ScreenAlbum
						if in {
							a.fly.back = a.backLabel()
						}
						return backKey{in: in, phone: a.isPhone(), text: a.fly.back, videoTheater: a.isStandaloneVideoScreen()}
					}, func(bk backKey) {
						label := bk.text
						if bk.phone {
							label = clip(label, 14)
						}
						var b ui.Element
						if bk.videoTheater {
							b = videoTheaterTopBtn(label, icBack, false).Label(label)
						} else {
							b = button(buttonGhost, label, icBack)
						}
						if bk.phone {
							b.Style(s.Height(40))
						}
						a.flyFade(b)
						b.OnClick(func() {
							if a.Screen == ScreenAlbum {
								a.backKeyedReturn = b.FocusVisible()
								a.Back()
							}
						})
						if bk.in {
							a.albumBackEl = b
							ui.OnCleanup(func() {
								if a.albumBackEl == b {
									a.albumBackEl = ui.Element{}
								}
							})
							ui.AfterFrame(func() {
								if !a.focusAlbumBack || a.Screen != ScreenAlbum || !b.Valid() {
									return
								}
								if a.PageMotion && !a.fly.ready {
									return
								}
								a.focusAlbumBack = false
								if a.inputSeq != a.albumFocusSeq || c.FocusInOverlay() {
									return
								}
								keyed := a.albumOpenedByKeys
								b.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: keyed, NoRing: !keyed})
							})
						}
					})
				})
			})
			ui.Spacer()
			ui.Show(album, func() {
				acts := ui.Row().Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true))
				if tc != nil {
					tc.rightOwner = acts
					actsSize := acts.Size()
					ui.Watch(actsSize.Get, func(sz, _ ui.Size) {
						if tc.rightOwner == acts {
							tc.rightW.Set(sz.Width)
						}
					})
					ui.OnCleanup(func() {
						if tc.rightOwner == acts {
							tc.rightOwner = ui.Element{}
							tc.rightW.Set(0)
						}
					})
				}
				a.flyFadeClear(acts)
				acts.Children(func() {
					a.titleActionsBar(func() bool { return a.sig.screen.Get() == ScreenAlbum })
				})
			})
		})
	})
}

// toast shows the store's latest notice for a few seconds.
func (a *App) toast() {
	c := ui.Current()
	tick := ui.NewSignal(uint64(0))
	var cancel func()
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	ui.Effect(func() {
		_ = a.sig.revNotice.Get()
		_ = a.sig.dropping.Get()
		_ = a.sig.dropSinceNano.Get()
		_ = tick.Get()
		if cancel != nil {
			cancel()
			cancel = nil
		}
		var nextWait time.Duration
		if a.dropping != "" && !a.dropSince.IsZero() {
			if age := c.Now().Sub(a.dropSince); age < statusDelay {
				nextWait = statusDelay - age
			}
		}
		n := a.Store.Notice
		if n.Text != "" {
			if age := c.Now().Sub(n.At); age < 4*time.Second {
				rem := 4*time.Second - age
				if nextWait == 0 || rem < nextWait {
					nextWait = rem
				}
			}
		}
		if nextWait > 0 {
			cancel = c.After(nextWait, func() { tick.Set(tick.Peek() + 1) })
		}
	})
	currentLocale := func() string {
		if loc := c.Locale(); loc != "" {
			return loc
		}
		return locales.Current()
	}
	// Permanently clear any pre-formatted (non-Format) toast when the UI
	// language changes so switching A -> B -> A within 4s never resurrects it,
	// while Format-backed toasts continue re-translating live.
	ui.Effect(func() {
		loc := currentLocale()
		_ = a.sig.revNotice.Get()
		if a.Store == nil {
			a.lastToastLocale = loc
			return
		}
		n := a.Store.Notice
		localeChanged := a.lastToastLocale != "" && a.lastToastLocale != loc
		noticeMismatch := n.Locale != "" && n.Locale != loc
		if (localeChanged || noticeMismatch) && n.Format == nil && n.Text != "" {
			a.Store.ClearStaticNotice()
		}
		a.lastToastLocale = loc
	})
	noticeText := func(n store.Notice) string {
		if n.Format != nil {
			return n.Format()
		}
		if n.Text == "" {
			return ""
		}
		loc := currentLocale()
		if (n.Locale != "" && n.Locale != loc) || (a.lastToastLocale != "" && a.lastToastLocale != loc) {
			return ""
		}
		return n.Text
	}
	ui.Show(func() bool {
		_ = c.Locale()
		_ = a.sig.revNotice.Get()
		_ = a.sig.dropping.Get()
		_ = a.sig.dropSinceNano.Get()
		_ = tick.Get()
		if a.waited(a.dropping != "", a.dropSince) {
			return true
		}
		n := a.Store.Notice
		return noticeText(n) != "" && c.Now().Sub(n.At) < 4*time.Second
	}, func() {
		ui.Overlay(func() {
			type toastKey struct {
				text     string
				kind     store.NoticeKind
				errKind  store.ErrorKind
				dropping bool
				dock     bool
			}
			ui.DynamicOn(func() toastKey {
				_ = c.Locale()
				_ = a.sig.revNotice.Get()
				_ = a.sig.dropping.Get()
				_ = a.sig.dropSinceNano.Get()
				_ = a.sig.screen.Get()
				_ = a.sig.revOmni.Get()
				_ = a.sig.artistActive.Get()
				_ = tick.Get()
				dropping := a.waited(a.dropping != "", a.dropSince)
				n := a.Store.Notice
				txt := noticeText(n)
				activeNotice := txt != "" && c.Now().Sub(n.At) < 4*time.Second
				kind := n.Kind
				if n.Error {
					kind = store.NoticeError
				}
				showErr := activeNotice && kind == store.NoticeError
				showDropping := dropping && !showErr
				text := txt
				if showDropping {
					text = locales.ToastLookingUpLink()
				}
				errKind := store.ErrKindUnknown
				if !showDropping && kind == store.NoticeError {
					errKind = n.ErrKind
				}
				return toastKey{text: text, kind: kind, errKind: errKind, dropping: showDropping, dock: a.dockShown()}
			}, func(tk toastKey) {
				if tk.text == "" {
					return
				}
				ic, col := icCheck, adaptiveInk.ToastOK
				switch tk.kind {
				case store.NoticeError:
					ic, col = icCross, adaptiveInk.ToastBad
				case store.NoticeWarn:
					ic, col = icWarn, adaptiveInk.ToastWarn
				case store.NoticePending:
					ic, col = icSync, adaptiveInk.ToastAccent
				}
				if tk.dropping {
					ic, col = icLink, adaptiveInk.ToastAccent
				}
				winSize := c.Size()
				ui.Row().Style(
					s.Attach(s.AnchorBottom, s.AnchorBottom),
					s.Bottom(func() s.Length {
						inset := a.overlayBottomInset()
						if tk.dock && !a.playerExpanded() {
							return s.Px(dockBottom + dockHeight + 12 + inset)
						}
						if inset > 0 {
							return s.Px(inset + 12)
						}
						return s.Px(24)
					}),
					s.MaxWidth(func() s.Length {
						if w := winSize.Get().Width; w > 0 {
							return s.Px(max(180, w-32))
						}
						return s.Auto
					}),
					s.Padding(9, 14, 9, 14), s.Gap(8), s.Radius(radiusFull), s.Align(s.Center),
					s.Background(adaptiveInk.Pill),
					s.Shadow(s.BoxShadow{X: 0, Y: 12, Blur: 32, Spread: 0, Color: s.RGBA(0, 0, 0, 0.35)}),
				).Children(func() {
					ui.Icon(ic).Style(s.FontSize(13), s.TextColor(col), s.NoShrink(true))
					ui.Text(tk.text).Style(
						s.FontSize(12.5), s.FontWeight(600), s.TextColor(adaptiveInk.PillInk),
						s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
					)
					if tk.errKind == store.ErrKindAccount && !tk.dropping {
						ui.ButtonBase().Key("toast-signin-action").Label(locales.ActionLogIn()).Style(
							s.Padding(3, 9), s.Radius(radiusFull), s.NoShrink(true),
							s.Background(adaptiveInk.Accent), s.Cursor(s.CursorPointer),
							s.Hover(s.Background(adaptiveInk.Accent.Alpha(0.88))),
						).OnClick(func() {
							a.GoSettings("account")
						}).Children(func() {
							ui.Text(locales.ActionLogIn()).Style(
								s.FontSize(11.5), s.FontWeight(600), s.TextColor(adaptiveInk.AccentInk), s.SingleLine(true),
							)
						})
					}
				})
			})
		})
	})
}

// jobPalette is the palette of the asset a job shows: its motion cover's
// while that plays, else the still cover's. Pairing a motion asset with the
// still's palette puts dark text on a dark video (domain.Job).
func jobPalette(j *store.Job, motion bool) Palette {
	if motion && j.MotionArtworkURL != "" && j.MotionArtworkBgColor != "" {
		return ParsePalette(j.MotionArtworkBgColor, j.MotionArtworkTextColor1, j.MotionArtworkTextColor2, j.MotionArtworkTextColor3, j.MotionArtworkTextColor4)
	}
	return ParsePalette(j.ArtworkBgColor, j.ArtworkTextColor1, j.ArtworkTextColor2, j.ArtworkTextColor3, j.ArtworkTextColor4)
}
