package ui

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/brand"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/setup"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
)

// setupWidth is the focused welcome card column's width; setupUpgradeWidth
// gives the unified multi-version upgrade pipeline spacious macOS-style room.
const (
	setupWidth        = 456
	setupUpgradeWidth = 620
)

// statusLine is the height of a row's one-line status, whichever face it is
// in.
const statusLine = 17

// setupForm is what the setup screen holds between frames.
type setupForm struct {
	// first is set on the first launch, which has nowhere to go back to;
	// back is the screen a later setup returns to.
	first bool
	back  Screen
	// mode is the mode the screen shows, which applies with its button.
	mode mode.Kind
	// serverAddr is the remote server address typed here.
	serverAddr string
	// serverFrom is when the test of serverAddr that is running began.
	serverFrom time.Time
	login      loginForm

	// remoteWrapperMode flips the sign-in card in place to connect a remote
	// wrapper (wrapper-lite, native-lite, or multi-region relay) instead of
	// signing into a local Apple ID.
	remoteWrapperMode bool
	// forceSignIn lets a user whose remote wrapper is already connected opt
	// into signing in with their own Apple ID from the setup ready screen.
	forceSignIn bool
	rwAddr      string
	rwToken     string
	rwSaving    bool
	rwSeq       uint64
	rwErr       string

	// upgrade holds pre-2.4 local wrapper leftovers when the one-time v2.3 ->
	// v2.4 migration guide is shown before starting the embedded backend.
	upgrade     *mode.LegacyWrapper
	upgradeBusy bool
	upgradeErr  string

	// upgradeStages drives a single unified multi-version upgrade pipeline
	// (e.g. [legacy-wrapper, faststart-m4a] for v2.3 -> v2.5+ upgraders) so
	// users step through every pending upgrade linearly without resets.
	upgradeStages      []upgradePipelineStage
	upgradeStageIdx    int
	upgradeSession     uint64
	upgradeWelcomeFlow bool
	upgradeTools       bool
	upgradeStep        int
	upgradeScope       string
	upgradeDir         string
	upgradeMtime       bool
	upgradeCoverMode   string
	upgradePreviewTab  string

	serverAddrSig       *ui.Signal[string]
	rwAddrSig           *ui.Signal[string]
	rwTokenSig          *ui.Signal[string]
	upgradeMtimeSig     *ui.Signal[bool]
	upgradeScopeSig     *ui.Signal[int]
	upgradeDirSig       *ui.Signal[string]
	upgradeCoverModeSig *ui.Signal[int]
}

func coverModeToIndex(m string) int {
	switch m {
	case "oversized":
		return 1
	case "none":
		return 2
	default:
		return 0
	}
}

func coverModeFromIndex(idx int) string {
	switch idx {
	case 1:
		return "oversized"
	case 2:
		return "none"
	default:
		return "all_jpeg"
	}
}

func (f *setupForm) ensureSignals() {
	if f.serverAddrSig == nil {
		f.serverAddrSig = ui.NewSignal(f.serverAddr)
	}
	if f.rwAddrSig == nil {
		f.rwAddrSig = ui.NewSignal(f.rwAddr)
	}
	if f.rwTokenSig == nil {
		f.rwTokenSig = ui.NewSignal(f.rwToken)
	}
	if f.upgradeMtimeSig == nil {
		f.upgradeMtimeSig = ui.NewSignal(f.upgradeMtime)
	}
	if f.upgradeScopeSig == nil {
		idx := 0
		if f.upgradeScope == "dir" {
			idx = 1
		}
		f.upgradeScopeSig = ui.NewSignal(idx)
	}
	if f.upgradeDirSig == nil {
		f.upgradeDirSig = ui.NewSignal(f.upgradeDir)
	}
	if f.upgradeCoverModeSig == nil {
		f.upgradeCoverModeSig = ui.NewSignal(coverModeToIndex(f.upgradeCoverMode))
	}
	f.login.ensureSignals()
}

func (f *setupForm) syncSignals() {
	f.ensureSignals()
	f.serverAddrSig.Set(f.serverAddr)
	f.rwAddrSig.Set(f.rwAddr)
	f.rwTokenSig.Set(f.rwToken)
	f.upgradeMtimeSig.Set(f.upgradeMtime)
	idx := 0
	if f.upgradeScope == "dir" {
		idx = 1
	}
	f.upgradeScopeSig.Set(idx)
	f.upgradeDirSig.Set(f.upgradeDir)
	f.upgradeCoverModeSig.Set(coverModeToIndex(f.upgradeCoverMode))
	f.login.syncSignals()
}

// OpenSetup shows the setup screen for m; an empty m opens directly in local
// Standalone mode (or Remote in demo builds) so local Apple ID sign-in is the
// primary flow.
func (a *App) OpenSetup(m mode.Kind) {
	a.folderPickSeq++
	f := &a.su
	back := a.Screen
	if back == ScreenSetup || back == ScreenAlbum {
		back = ScreenSettings
	}
	if m == "" {
		if a.Demo {
			m = mode.Remote
		} else {
			m = mode.Standalone
		}
	}
	*f = setupForm{first: a.Settings.Mode == "", back: back, mode: m,
		serverAddr: a.Settings.RemoteURL, rwSeq: f.rwSeq + 1, upgradeSession: f.upgradeSession + 1}
	if a.Setup != nil {
		a.Setup.ForgetServer()
	}
	f.ensureSignals()
	a.setupFocusSeq = a.inputSeq
	a.Store.CloseDetail()
	a.setScreen(ScreenSetup)
	a.Sync()
}

// OpenFirstSetup shows the first-launch standalone setup flow (Apple ID sign-in
// and downloads folder) even when Settings.Mode is already Standalone, such as
// a self-hosted standalone browser app on its first visit.
func (a *App) OpenFirstSetup() {
	a.OpenSetup(mode.Standalone)
	a.su.first = true
	a.Sync()
}

// SetupBlocksNavigation reports whether ScreenSetup currently blocks external
// navigation (first-run setup or a locked upgrade wizard).
func (a *App) SetupBlocksNavigation() bool {
	if a.Screen != ScreenSetup {
		return false
	}
	return a.su.first || a.Settings.Mode == "" || a.upgradeWizardLocked()
}

// leaveSetup exits ScreenSetup after an authorized setup completion or
// dismissal hook has run.
func (a *App) leaveSetup(s Screen) {
	wasFirst := a.su.first
	a.su.first = false
	if !wasFirst {
		retKey := a.setupReturnKey
		retKeyed := a.setupReturnKeyed || a.setupCloseKeyed
		a.setupReturnKey = ""
		a.setupReturnKeyed = false
		a.setupCloseKeyed = false
		if retKey != "" {
			a.pendingReturnKey = retKey
			a.pendingReturnKeyed = retKeyed
			a.pendingReturnSeq = a.inputSeq
		} else if s == ScreenSettings {
			a.set.focusSection = a.set.page
			a.set.focusSectionKey = retKeyed
			a.set.focusSectionSeq = a.inputSeq
		}
	}
	a.goScreenAllowed(s, a.autoFocusHome())
}

func (a *App) cancelPendingSetupLogin() {
	if a.Store == nil || (!a.Store.Login.Busy && a.Store.Login.LoginID == "") {
		return
	}
	a.Store.CancelLogin()
	a.su.login.code = ""
	a.su.login.sent = false
	if a.su.login.codeSig != nil {
		a.su.login.codeSig.Set("")
	}
}

// finishFirstSetup leaves the first-run setup screen for Home and marks
// browser standalone first-run setup complete when applicable.
func (a *App) finishFirstSetup() {
	a.cancelPendingSetupLogin()
	a.su.rwSaving = false
	a.su.rwSeq++
	if a.MarkBrowserSetupDone != nil {
		a.MarkBrowserSetupDone()
	}
	a.leaveSetup(ScreenHome)
}

// closeSetup leaves the setup screen for where it was opened from, or home.
func (a *App) closeSetup() {
	a.cancelPendingSetupLogin()
	a.su.rwSaving = false
	a.su.rwSeq++
	back := a.su.back
	if a.su.first || a.Settings.Mode == "" {
		back = ScreenHome
	}
	a.leaveSetup(back)
}

func (a *App) setupScreen() {
	c := ui.Current()
	a.ensureSignals()
	f := &a.su
	f.ensureSignals()

	bar := c.TitleBar()
	ui.Shortcut(0, ui.KeyEscape, func() {
		if a.upgradePipelineActive() && !a.upgradeWizardLocked() {
			if a.stepUpgradePipelineBack() {
				return
			}
		}
		// On first-run subpages, Esc steps back to the parent choice instead of
		// stranding the user in remote server or remote wrapper entry.
		if f.first && !a.upgradePipelineActive() {
			if f.mode == mode.Remote && !a.Demo {
				f.mode = mode.Standalone
				a.Sync()
				return
			}
			if f.remoteWrapperMode {
				f.remoteWrapperMode = false
				f.rwSaving = false
				f.rwSeq++
				f.rwErr = ""
				a.Sync()
				return
			}
		}
		if !f.first && !a.upgradeWizardLocked() {
			a.setupCloseKeyed = true
			a.closeSetup()
		}
	})

	ui.WatchFunc(func() struct{} {
		_ = a.sig.revSetup.Get()
		_ = a.sig.revServer.Get()
		return struct{}{}
	}, func(_, _ struct{}) {
		f.syncSignals()
	}, nil)

	setupRoot := ui.Box().Key("setup-screen").Style(style.Grow(1), style.Width(style.Fill), style.Height(style.Fill), style.Overflow(style.Clip))
	if !a.su.first {
		setupRoot.Role(ui.RoleDialog).Label(func() string {
			_ = a.sig.revSetup.Get()
			if a.upgradePipelineActive() {
				return locales.SettingsNavMigrations()
			}
			return locales.SettingsSetupChecks()
		})
	}
	setupRoot.Children(func() {
		widgets.ShowPrismBackdrop(adaptiveInk.Ground, a.FlatBackdrop)

		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Row().Style(
				style.Height(func() style.Length { return style.Px(max(52, bar.Get().Height)) }),
				style.PaddingStart(func() float32 { return bar.Get().Left + 12 }),
				style.PaddingEnd(18), style.Align(style.Center), style.Justify(style.SpaceBetween),
			).DragWindow().Children(func() {
				if a.Demo && a.DemoScenario != nil {
					a.demoUpgradeScenarioBar()
				} else {
					ui.Box()
				}
				ui.DynamicOn(func() string {
					_ = a.sig.revSetup.Get()
					_ = a.sig.revServer.Get()
					if !a.su.first {
						return "close"
					}
					st := a.currentUpgradeStage()
					onFinalWelcomeStep := st == upgradeStageChanges && a.su.upgradeStageIdx >= len(a.su.upgradeStages)-1 && a.su.upgradeStep >= st.stepCount()-1
					if a.su.upgradeWelcomeFlow && !a.upgradeWizardLocked() && st != upgradeStageLegacy && !onFinalWelcomeStep && st != upgradeStageWASMWelcome {
						return "skip-welcome"
					}
					return ""
				}, func(action string) {
					switch action {
					case "close":
						closeBtn := button(buttonGhost, locales.ActionClose(), nil).Key("setup-close").Style(style.Height(30))
						closeBtn.OnClick(func() {
							a.setupCloseKeyed = closeBtn.FocusVisible()
							a.closeSetup()
						})
						keyed := a.setupReturnKeyed
						wantSeq := a.setupFocusSeq
						setupCtx := ui.Current()
						uikit.AfterNextFrame(func() {
							if a.inputSeq != wantSeq || (setupCtx != nil && setupCtx.FocusInOverlay()) {
								return
							}
							if a.Screen == ScreenSetup && !a.su.first && closeBtn.Valid() && !setupRoot.FocusWithin() {
								closeBtn.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: keyed, NoRing: !keyed})
							}
						})
					case "skip-welcome":
						button(buttonGhost, locales.UpgradeWelcomeSkip(), nil).Style(style.Height(30)).OnClick(func() {
							a.markReleaseWelcomeSeen()
							a.leaveUpgradeGuide()
						})
					}
				})
			})
			renderSetupContent := func(padTop, padBottom float32) {
				widthAttr := style.Dynamic(func() style.Attr {
					_ = a.sig.revSetup.Get()
					target := float32(setupWidth)
					if a.upgradePipelineActive() {
						target = setupUpgradeWidth
					}
					if a.isPhone() {
						return style.Of(style.Width(style.Fill), style.MaxWidth(style.Px(target)))
					}
					return style.Of(style.Width(target), style.MaxWidth(style.Percent(100)))
				})
				ui.Column().Style(
					style.Width(style.Fill),
					style.Align(style.Center), style.Justify(style.Center),
					style.Dynamic(func() style.Attr {
						padX := float32(32)
						if a.isPhone() {
							padX = 16
						}
						attrs := []style.Attr{style.Padding(padTop, padX, padBottom, padX)}
						if a.isPhone() || (a.winHeight() > 0 && a.winHeight() < 640) {
							attrs = append(attrs, style.MinHeight(max(0, a.winHeight()-max(52, bar.Get().Height))))
						} else {
							attrs = append(attrs, style.Grow(1))
						}
						return style.Of(attrs...)
					}),
				).Children(func() {
					ui.Column().Style(widthAttr, style.Gap(20), style.Align(style.Stretch)).Children(func() {
						type setupBodyKey struct {
							mode     mode.Kind
							pipeline bool
						}
						ui.DynamicOn(func() setupBodyKey {
							_ = a.sig.revSetup.Get()
							_ = a.sig.revServer.Get()
							return setupBodyKey{mode: f.mode, pipeline: a.upgradePipelineActive()}
						}, func(bk setupBodyKey) {
							switch {
							case bk.pipeline:
								a.setupUpgradePipeline()
							case bk.mode == mode.Remote:
								a.setupHero(true, locales.SetupRemoteTitle(), locales.SetupRemoteSubtitle())
								a.setupRemote()
							default:
								a.setupLocal()
							}
						})
					})
					a.setupModeFootnote()
				})
			}

			type setupViewportMode struct {
				scrollable bool
				pipeline   bool
			}
			ui.DynamicOn(func() setupViewportMode {
				_ = a.sig.revSetup.Get()
				h := a.winHeight()
				return setupViewportMode{
					scrollable: a.isPhone() || (h > 0 && h < 640),
					pipeline:   a.upgradePipelineActive(),
				}
			}, func(vm setupViewportMode) {
				if vm.scrollable && vm.pipeline {
					// On short/phone viewports, pin the upgrade wizard footer
					// outside the scroll container so primary actions ("Back /
					// Skip / Continue") stay permanently visible and never get
					// bisected at the bottom edge, while only the body scrolls.
					padX := func() float32 {
						if a.isPhone() {
							return 16
						}
						return 32
					}
					widthAttr := style.Dynamic(func() style.Attr {
						if a.isPhone() {
							return style.Of(style.Width(style.Fill), style.MaxWidth(style.Px(setupUpgradeWidth)))
						}
						return style.Of(style.Width(setupUpgradeWidth), style.MaxWidth(style.Percent(100)))
					})
					ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
						ui.Box().Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
							st := ui.NewScrollState()
							sc := dialogScroll("setup-scroll",
								style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
							).TrackScroll(st)
							a.bindScrollbar(sc)
							sc.Children(func() {
								ui.Column().Style(
									style.Width(style.Fill),
									style.Align(style.Center),
									style.Dynamic(func() style.Attr {
										px := padX()
										return style.Padding(12, px, 16, px)
									}),
								).Children(func() {
									ui.Column().Style(widthAttr, style.Gap(14), style.Align(style.Stretch)).Children(func() {
										a.setupUpgradePipelineBody()
									})
								})
							})
							a.fadeEdges(sc, st)
						})
						ui.Column().Key("setup-pinned-footer").Style(
							style.NoShrink(true),
							style.Width(style.Fill),
							style.Align(style.Center),
							style.Dynamic(func() style.Attr {
								px := padX()
								return style.Padding(0, px, 12, px)
							}),
						).Children(func() {
							ui.Column().Style(widthAttr, style.Align(style.Stretch)).Children(func() {
								a.setupUpgradePipelineFooter()
							})
						})
					})
					return
				}
				if vm.scrollable {
					st := ui.NewScrollState()
					sc := ui.ScrollView().Key("setup-scroll").Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).TrackScroll(st)
					a.bindScrollbar(sc)
					sc.Children(func() {
						renderSetupContent(16, 24)
					})
					return
				}
				renderSetupContent(0, 36)
			})
		})
	})
}

func (a *App) setupHero(remote bool, title, subtitle string) {
	a.setupHeroFn(remote, func() (string, string) { return title, subtitle })
}

// appBrandMark renders AMDL's adaptive light (Apple Ceramic) / dark (Anodized
// Matte) five-mark squircle icon inside the UI at the requested DIP size.
func appBrandMark(size, opacity float32, extra ...style.Attr) ui.Element {
	attrs := make([]style.Attr, 0, len(extra)+4)
	attrs = append(attrs, style.Width(size), style.Height(size), style.NoShrink(true))
	if opacity < 1 {
		attrs = append(attrs, style.Opacity(opacity))
	}
	attrs = append(attrs, extra...)
	return ui.Box().Style(attrs...).Draw(func(p *ui.Painter, r ui.Rect) {
		if src := brand.MarkImage(p.Theme().Dark); src != nil {
			p.Image(src, r, ui.Contain)
		}
	})
}

func (a *App) setupHeroFn(remote bool, copyFn func() (title, subtitle string)) {
	ui.Column().Style(style.Align(style.Center), style.Gap(10), style.Padding(0, 8, 4, 8)).Children(func() {
		if remote {
			ui.Box().Style(
				style.Width(60), style.Height(60), style.Radius(radiusCover),
				style.Align(style.Center), style.Justify(style.Center),
				style.BorderWidth(1), style.BorderColor(style.RGB(255, 255, 255).Alpha(0.16)),
				ui.GradientFill(ui.LinearGradient{From: widgets.IconIndigo, To: style.Hex("#425ad4"), Angle: 145}),
			).Children(func() {
				ui.Icon(icServer).Style(style.FontSize(26), style.TextColor(style.RGB(255, 255, 255)))
			})
		} else {
			// Adaptive light/dark AMDL five-mark app icon.
			appBrandMark(60, 1)
		}
		a.setupAnimatedHeight("setup-hero-copy", func() {
			ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10)).Children(func() {
				ui.DynamicOn(func() [2]string {
					t, sub := copyFn()
					return [2]string{t, sub}
				}, func(v [2]string) {
					uikit.Display(v[0], 24).Style(style.TextAlign(style.Center), style.Padding(4, 0, 0, 0))
					if v[1] != "" {
						ui.Text(v[1]).Style(style.FontSize(13), style.TextColor(adaptiveInk.Muted), style.TextAlign(style.Center), style.LineHeight(1.5))
					}
				})
			})
		})
	})
}

// setupAnimatedHeight wraps a setup card body in a clipped spring-animated
// height container (matching Settings -> Account's 280ms inline login drawer)
// so step switches and inline status/error lines glide smoothly without jumping.
func (a *App) setupAnimatedHeight(key string, body func()) {
	c := ui.Current()
	heightAnim := ui.NewAnimated(0, ui.Animation{
		Spring: ui.SpringOptions{Duration: 280 * time.Millisecond, Precision: 0.2},
	})
	seeded := ui.NewSignal(false)

	clip := ui.Column().Key(key).Style(
		style.Width(style.Fill),
		style.Overflow(style.Clip),
		style.Height(func() style.Length {
			h := heightAnim.Get()
			if !seeded.Get() || a.NoMotion || c.Preferences().ReduceMotion || h <= 0 {
				return style.Auto
			}
			return style.Px(uikit.SnapAnimatedHeight(c, h, heightAnim.Target()))
		}),
	)
	clip.Children(func() {
		inner := ui.Column().Style(
			style.Width(style.Fill),
			style.NoShrink(true),
		)
		innerSize := inner.Size()
		inner.Children(body)

		ui.Watch(func() float32 {
			return innerSize.Get().Height
		}, func(h, _ float32) {
			if h <= 0 {
				return
			}
			if !seeded.Peek() || a.NoMotion || c.Preferences().ReduceMotion {
				heightAnim.Jump(h)
				seeded.Set(true)
				return
			}
			heightAnim.Set(h)
		})
	})
}

// setupInfoRow renders a clean macOS-style welcome list item with a soft-tinted
// icon well, title + subtitle, and optional right-side action or status badge.
func setupInfoRow(key string, ic *ui.SVG, wellBg, icColor style.Color, title, sub string, monoSub bool, right func()) {
	ui.Row().Key(key).Style(style.MinHeight(64), style.Padding(12, 16, 12, 16), style.Gap(14), style.Align(style.Center)).Children(func() {
		uikit.IconWell(36, wellBg).Children(func() {
			ui.Icon(ic).Style(style.FontSize(16), style.TextColor(icColor))
		})
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Text(title).Style(style.FontSize(13.5), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
			if sub != "" {
				attrs := []style.Attr{style.FontSize(12), style.TextColor(adaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…")}
				if monoSub {
					attrs = append(attrs, style.Font(MonoFont), style.FontSize(11.5))
				}
				ui.Text(sub).Style(attrs...)
			}
		})
		if right != nil {
			right()
		}
	})
}

func setupFootnoteLink(key, label string, onClick func()) {
	ui.ButtonBase().Key(key).Label(label).Style(
		style.Padding(4, 6), style.Radius(radiusControl), style.Cursor(style.CursorPointer),
		style.Hover(style.Background(adaptiveInk.Raise)),
	).OnClick(onClick).Children(func() {
		ui.Text(label).Style(style.FontSize(12), style.TextColor(adaptiveInk.Faint), style.SingleLine(true))
	})
}

// setupModeFootnote keeps local standalone setup as the primary flow and
// groups all secondary footer actions (Finish later, Apple ID <-> remote
// wrapper switch, and remote AMDL server switch) into one quiet centered row.
func (a *App) setupModeFootnote() {
	f := &a.su
	type footKey struct {
		mode            mode.Kind
		kind            setupAccountKind
		remoteWrapper   bool
		remoteOnlyReady bool
		pipeline        bool
	}
	ui.DynamicOn(func() footKey {
		_ = a.sig.revSetup.Get()
		_ = a.sig.revServer.Get()
		if a.upgradePipelineActive() {
			return footKey{pipeline: true}
		}
		var kind setupAccountKind
		if f.mode != mode.Remote {
			kind = a.setupAccountMode()
		}
		w := a.Store.Server.Wrapper
		remoteOnlyReady := kind == setupAccountReady &&
			len(a.Store.Server.Accounts) == 0 &&
			w != nil && w.Remote != nil && w.Remote.Active && w.Remote.Ready
		return footKey{
			mode:            f.mode,
			kind:            kind,
			remoteWrapper:   kind == setupAccountCredentials && f.remoteWrapperMode,
			remoteOnlyReady: remoteOnlyReady,
		}
	}, func(fk footKey) {
		if fk.pipeline || (fk.mode == mode.Remote && a.Demo) {
			return
		}
		var items []setupFootItem
		if fk.mode == mode.Remote {
			if f.first {
				items = append(items, setupFootItem{
					key:   "setup-finish-later",
					label: locales.SetupFinishLater(),
					onClick: func() {
						a.finishFirstSetup()
					},
				})
			}
			items = append(items, setupFootItem{
				key:   "setup-switch-" + string(mode.Standalone),
				label: locales.SetupUseLocalLink(),
				onClick: func() {
					if f.mode != mode.Standalone {
						f.mode = mode.Standalone
						a.Sync()
					}
				},
			})
		} else {
			if fk.remoteOnlyReady {
				items = append(items, setupFootItem{
					key:   "setup-signin-own-apple-id",
					label: locales.SetupSignInOwnAppleIDLink(),
					onClick: func() {
						f.forceSignIn = true
						f.remoteWrapperMode = false
						a.Sync()
					},
				})
			}
			if f.first && (fk.kind == setupAccountCredentials || fk.kind == setupAccountCode) {
				items = append(items, setupFootItem{
					key:   "setup-finish-later",
					label: locales.SetupFinishLater(),
					onClick: func() {
						a.finishFirstSetup()
					},
				})
			}
			if fk.kind == setupAccountCredentials {
				if fk.remoteWrapper {
					items = append(items, setupFootItem{
						key:   "setup-back-apple-id",
						label: locales.SetupBackToAppleIDLink(),
						onClick: func() {
							f.remoteWrapperMode = false
							f.rwSaving = false
							f.rwSeq++
							f.rwErr = ""
							a.Sync()
						},
					})
				} else {
					items = append(items, setupFootItem{
						key:   "setup-use-remote-wrapper",
						label: locales.SetupUseRemoteWrapperLink(),
						onClick: func() {
							a.cancelPendingSetupLogin()
							f.remoteWrapperMode = true
							f.rwErr = ""
							a.Sync()
						},
					})
				}
			}
			if a.BrowserDemo == nil {
				items = append(items, setupFootItem{
					key:   "setup-switch-" + string(mode.Remote),
					label: locales.SetupUseRemoteLink(),
					onClick: func() {
						if f.mode != mode.Remote {
							a.cancelPendingSetupLogin()
							a.folderPickSeq++
							f.rwSaving = false
							f.rwSeq++
							f.mode = mode.Remote
							a.Sync()
						}
					},
				})
			}
		}
		if len(items) == 0 {
			return
		}
		ui.Row().Style(
			style.Width(style.Fill), style.Justify(style.Center), style.Align(style.Center),
			style.Gap(4), style.Wrap(true), style.Padding(16, 0, 0, 0),
		).Children(func() {
			for i, it := range items {
				if i > 0 {
					ui.Text("·").Style(style.FontSize(12), style.TextColor(adaptiveInk.Faint))
				}
				setupFootnoteLink(it.key, it.label, it.onClick)
			}
		})
	})
}

// setupRow is one requirement: its state, title and status, the action at
// its right, and below it, when body is set, what it needs now.
func setupRow(key string, st setup.State, title, status string, mono bool, action, body func()) {
	var statusFn func() string
	if status != "" {
		statusFn = func() string { return status }
	}
	setupRowFn(key, st, title, statusFn, mono, action, body)
}

func setupRowFn(key string, st setup.State, title string, statusFn func() string, mono bool, action, body func()) {
	ui.Column().Key(key).Children(func() {
		attrs := []style.Attr{style.MinHeight(60), style.Padding(12, 16, 12, 16), style.Gap(12), style.Align(style.Center)}
		if st == setup.Unchecked {
			attrs = append(attrs, style.Opacity(0.45))
		}
		ui.Row().Style(attrs...).Children(func() {
			setupGlyph(st)
			ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(title).Style(style.FontSize(13.5), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
				if statusFn != nil {
					tAttrs := []style.Attr{style.FontSize(12), style.TextColor(adaptiveInk.Faint), style.LineHeight(1.4)}
					if mono {
						tAttrs = append(tAttrs, style.Font(MonoFont), style.FontSize(11.5))
					}
					// A failure's reason is read whole; the other states
					// keep to one line of one height, in either face, so a
					// row that changes state does not move the rows below.
					if st != setup.Failed {
						tAttrs = append(tAttrs, style.SingleLine(true), style.Ellipsis("…"), style.Height(statusLine))
					}
					ui.Text(statusFn).Style(tAttrs...)
				}
			})
			if action != nil {
				action()
			}
		})
		if body != nil {
			ui.Column().Style(
				style.Dynamic(func() style.Attr {
					padStart := float32(48)
					if uikit.LayoutModeFor(ui.Current().Size().Get().Width) == LayoutPhone {
						padStart = 16
					}
					return style.Padding(0, 16, 16, padStart)
				}),
				style.Gap(10),
			).Children(body)
		}
	})
}

// setupGlyph is a requirement's state as a mark: met, needs an action,
// failed, under way, or waiting on one before it.
func setupGlyph(st setup.State) {
	box := ui.Box().Style(style.Width(20), style.Height(20), style.Radius(radiusFull), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true))
	switch st {
	case setup.Ready:
		box.Style(style.Background(adaptiveInk.OK)).Children(func() {
			ui.Icon(icCheck).Style(style.FontSize(12), style.TextColor(adaptiveInk.Raise))
		})
	case setup.Missing:
		box.Style(style.BorderWidth(2), style.BorderColor(adaptiveInk.Warn)).Children(func() {
			ui.Icon(icWarn).Style(style.FontSize(13), style.TextColor(adaptiveInk.Warn))
		})
	case setup.Failed:
		box.Style(style.Background(adaptiveInk.Bad)).Children(func() {
			ui.Icon(icCross).Style(style.FontSize(11), style.TextColor(adaptiveInk.Raise))
		})
	case setup.Working, setup.Checking:
		box.Children(func() {
			ui.Spinner().Style(style.FontSize(18), style.TextColor(adaptiveInk.Accent))
		})
	default:
		box.Style(style.BorderWidth(2), style.BorderColor(adaptiveInk.Line2))
	}
}
