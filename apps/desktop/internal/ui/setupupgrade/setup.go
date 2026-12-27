package setupupgrade

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/brand"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/setup"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
)

// The setup screen: where downloads run, then a checklist of what that mode
// needs, each missing part with the action that fixes it. It opens on the
// first launch, when Settings switches modes, and from Settings to check
// again. It changes the settings only through its own buttons: Start for
// this computer, Use this server for a remote one.

// setupWidth is the focused welcome card column's width; setupUpgradeWidth
// gives the unified multi-version upgrade pipeline spacious macOS-style room.
const (
	setupWidth        = 456
	setupUpgradeWidth = 620
)

// statusLine is the height of a row's one-line status, whichever face it is
// in.
const statusLine = 17

// SetupForm is what the setup screen holds between frames.
type SetupForm struct {
	// first is set on the first launch, which has nowhere to go back to;
	// back is the screen a later setup returns to.
	First bool
	Back  uikit.Screen
	// mode is the mode the screen shows, which applies with its button.
	Mode mode.Kind
	// serverAddr is the remote server address typed here.
	ServerAddr string
	// serverFrom is when the test of serverAddr that is running began.
	serverFrom time.Time
	Login      LoginForm

	// remoteWrapperMode flips the sign-in card in place to connect a remote
	// wrapper (wrapper-lite, native-lite, or multi-region relay) instead of
	// signing into a local Apple ID.
	RemoteWrapperMode bool
	// forceSignIn lets a user whose remote wrapper is already connected opt
	// into signing in with their own Apple ID from the setup ready screen.
	ForceSignIn bool
	RwAddr      string
	rwToken     string
	RwSaving    bool
	RwSeq       uint64
	rwErr       string

	// upgrade holds pre-2.4 local wrapper leftovers when the one-time v2.3 ->
	// v2.4 migration guide is shown before starting the embedded backend.
	Upgrade     *mode.LegacyWrapper
	UpgradeBusy bool
	UpgradeErr  string

	// upgradeStages drives a single unified multi-version upgrade pipeline
	// (e.g. [legacy-wrapper, faststart-m4a] for v2.3 -> v2.5+ upgraders) so
	// users step through every pending upgrade linearly without resets.
	UpgradeStages      []UpgradePipelineStage
	UpgradeStageIdx    int
	UpgradeSession     uint64
	upgradeWelcomeFlow bool
	upgradeTools       bool
	UpgradeStep        int
	UpgradeScope       string
	UpgradeDir         string
	upgradeMtime       bool
	upgradeCoverMode   string
	UpgradePreviewTab  string

	ServerAddrSig       *ui.Signal[string]
	RwAddrSig           *ui.Signal[string]
	rwTokenSig          *ui.Signal[string]
	upgradeMtimeSig     *ui.Signal[bool]
	UpgradeScopeSig     *ui.Signal[int]
	upgradeDirSig       *ui.Signal[string]
	UpgradeCoverModeSig *ui.Signal[int]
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

func (f *SetupForm) EnsureSignals() {
	if f.ServerAddrSig == nil {
		f.ServerAddrSig = ui.NewSignal(f.ServerAddr)
	}
	if f.RwAddrSig == nil {
		f.RwAddrSig = ui.NewSignal(f.RwAddr)
	}
	if f.rwTokenSig == nil {
		f.rwTokenSig = ui.NewSignal(f.rwToken)
	}
	if f.upgradeMtimeSig == nil {
		f.upgradeMtimeSig = ui.NewSignal(f.upgradeMtime)
	}
	if f.UpgradeScopeSig == nil {
		idx := 0
		if f.UpgradeScope == "dir" {
			idx = 1
		}
		f.UpgradeScopeSig = ui.NewSignal(idx)
	}
	if f.upgradeDirSig == nil {
		f.upgradeDirSig = ui.NewSignal(f.UpgradeDir)
	}
	if f.UpgradeCoverModeSig == nil {
		f.UpgradeCoverModeSig = ui.NewSignal(coverModeToIndex(f.upgradeCoverMode))
	}
	f.Login.EnsureSignals()
}

func (f *SetupForm) SyncSignals() {
	f.EnsureSignals()
	f.ServerAddrSig.Set(f.ServerAddr)
	f.RwAddrSig.Set(f.RwAddr)
	f.rwTokenSig.Set(f.rwToken)
	f.upgradeMtimeSig.Set(f.upgradeMtime)
	idx := 0
	if f.UpgradeScope == "dir" {
		idx = 1
	}
	f.UpgradeScopeSig.Set(idx)
	f.upgradeDirSig.Set(f.UpgradeDir)
	f.UpgradeCoverModeSig.Set(coverModeToIndex(f.upgradeCoverMode))
	f.Login.SyncSignals()
}

// OpenFirstSetup shows the first-launch standalone setup flow (Apple ID sign-in
// and downloads folder) even when Settings.Mode is already Standalone, such as
// a self-hosted standalone browser app on its first visit.
func (a View) OpenFirstSetup() {
	a.OpenSetup(mode.Standalone)
	a.SetupForm().First = true
	a.Sync()
}

// SetupBlocksNavigation reports whether ScreenSetup currently blocks external
// navigation (first-run setup or a locked upgrade wizard).
func (a View) SetupBlocksNavigation() bool {
	if a.Screen() != uikit.ScreenSetup {
		return false
	}
	return a.SetupForm().First || a.Settings().Mode == "" || a.UpgradeWizardLocked()
}

func (a View) cancelPendingSetupLogin() {
	if a.Store() == nil || (!a.Store().Login.Busy && a.Store().Login.LoginID == "") {
		return
	}
	a.Store().CancelLogin()
	a.SetupForm().Login.Code = ""
	a.SetupForm().Login.Sent = false
	if a.SetupForm().Login.CodeSig != nil {
		a.SetupForm().Login.CodeSig.Set("")
	}
}

// FinishFirstSetup leaves the first-run setup screen for Home and marks
// browser standalone first-run setup complete when applicable.
func (a View) FinishFirstSetup() {
	a.cancelPendingSetupLogin()
	a.SetupForm().RwSaving = false
	a.SetupForm().RwSeq++
	if a.MarkBrowserSetupDone() != nil {
		a.MarkBrowserSetupDone()()
	}
	a.LeaveSetup(uikit.ScreenHome)
}

// CloseSetup leaves the setup screen for where it was opened from, or home.
func (a View) CloseSetup() {
	a.cancelPendingSetupLogin()
	a.SetupForm().RwSaving = false
	a.SetupForm().RwSeq++
	back := a.SetupForm().Back
	if a.SetupForm().First || a.Settings().Mode == "" {
		back = uikit.ScreenHome
	}
	a.LeaveSetup(back)
}

func (a View) SetupScreen() {
	c := ui.Current()
	a.EnsureSignals()
	f := a.SetupForm()
	f.EnsureSignals()

	bar := c.TitleBar()
	ui.Shortcut(0, ui.KeyEscape, func() {
		if a.UpgradePipelineActive() && !a.UpgradeWizardLocked() {
			if a.stepUpgradePipelineBack() {
				return
			}
		}
		// On first-run subpages, Esc steps back to the parent choice instead of
		// stranding the user in remote server or remote wrapper entry.
		if f.First && !a.UpgradePipelineActive() {
			if f.Mode == mode.Remote && !a.Demo() {
				f.Mode = mode.Standalone
				a.Sync()
				return
			}
			if f.RemoteWrapperMode {
				f.RemoteWrapperMode = false
				f.RwSaving = false
				f.RwSeq++
				f.rwErr = ""
				a.Sync()
				return
			}
		}
		if !f.First && !a.UpgradeWizardLocked() {
			(*a.SetupCloseKeyed()) = true
			a.CloseSetup()
		}
	})

	ui.WatchFunc(func() struct{} {
		_ = a.RevSetup().Get()
		_ = a.RevServer().Get()
		return struct{}{}
	}, func(_, _ struct{}) {
		f.SyncSignals()
	}, nil)

	setupRoot := ui.Box().Key("setup-screen").Style(style.Grow(1), style.Width(style.Fill), style.Height(style.Fill), style.Overflow(style.Clip))
	if !a.SetupForm().First {
		setupRoot.Role(ui.RoleDialog).Label(func() string {
			_ = a.RevSetup().Get()
			if a.UpgradePipelineActive() {
				return locales.SettingsNavMigrations()
			}
			return locales.SettingsSetupChecks()
		})
	}
	setupRoot.Children(func() {
		widgets.ShowPrismBackdrop(uitheme.AdaptiveInk.Ground, a.FlatBackdrop())

		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Row().Style(
				style.Height(func() style.Length { return style.Px(max(52, bar.Get().Height)) }),
				style.PaddingStart(func() float32 { return uikit.TitleBarInset(bar.Get().Left, 12) }),
				style.PaddingEnd(func() float32 { return uikit.TitleBarInset(bar.Get().Right, 18) }),
				style.Align(style.Center), style.Justify(style.SpaceBetween),
			).DragWindow().Children(func() {
				if a.Demo() && a.DemoScenario() != nil {
					a.demoUpgradeScenarioBar()
				} else {
					ui.Box()
				}
				ui.DynamicOn(func() string {
					_ = a.RevSetup().Get()
					_ = a.RevServer().Get()
					if !a.SetupForm().First {
						return "close"
					}
					st := a.CurrentUpgradeStage()
					onFinalWelcomeStep := st == UpgradeStageChanges && a.SetupForm().UpgradeStageIdx >= len(a.SetupForm().UpgradeStages)-1 && a.SetupForm().UpgradeStep >= st.stepCount()-1
					if a.SetupForm().upgradeWelcomeFlow && !a.UpgradeWizardLocked() && st != UpgradeStageLegacy && !onFinalWelcomeStep && st != UpgradeStageWASMWelcome {
						return "skip-welcome"
					}
					return ""
				}, func(action string) {
					switch action {
					case "close":
						closeBtn := uikit.Button(uikit.ButtonGhost, locales.ActionClose(), nil).Key("setup-close").Style(style.Height(30))
						closeBtn.OnClick(func() {
							(*a.SetupCloseKeyed()) = closeBtn.FocusVisible()
							a.CloseSetup()
						})
						keyed := a.SetupReturnKeyed()
						wantSeq := a.SetupFocusSeq()
						setupCtx := ui.Current()
						uikit.AfterNextFrame(func() {
							if a.InputSeq() != wantSeq || (setupCtx != nil && setupCtx.FocusInOverlay()) {
								return
							}
							if a.Screen() == uikit.ScreenSetup && !a.SetupForm().First && closeBtn.Valid() && !setupRoot.FocusWithin() {
								closeBtn.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: keyed, NoRing: !keyed})
							}
						})
					case "skip-welcome":
						uikit.Button(uikit.ButtonGhost, locales.UpgradeWelcomeSkip(), nil).Style(style.Height(30)).OnClick(func() {
							a.MarkReleaseWelcomeSeen()
							a.ExitUpgradeGuide()
						})
					}
				})
			})
			renderSetupContent := func(padTop, padBottom float32) {
				widthAttr := style.Dynamic(func() style.Attr {
					_ = a.RevSetup().Get()
					target := float32(setupWidth)
					if a.UpgradePipelineActive() {
						target = setupUpgradeWidth
					}
					if a.IsPhone() {
						return style.Of(style.Width(style.Fill), style.MaxWidth(style.Px(target)))
					}
					return style.Of(style.Width(target), style.MaxWidth(style.Percent(100)))
				})
				ui.Column().Style(
					style.Width(style.Fill),
					style.Align(style.Center), style.Justify(style.Center),
					style.Dynamic(func() style.Attr {
						padX := float32(32)
						if a.IsPhone() {
							padX = 16
						}
						attrs := []style.Attr{style.Padding(padTop, padX, padBottom, padX)}
						if a.IsPhone() || (a.WinHeight() > 0 && a.WinHeight() < 640) {
							attrs = append(attrs, style.MinHeight(max(0, a.WinHeight()-max(52, bar.Get().Height))))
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
							_ = a.RevSetup().Get()
							_ = a.RevServer().Get()
							return setupBodyKey{mode: f.Mode, pipeline: a.UpgradePipelineActive()}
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
				_ = a.RevSetup().Get()
				h := a.WinHeight()
				return setupViewportMode{
					scrollable: a.IsPhone() || (h > 0 && h < 640),
					pipeline:   a.UpgradePipelineActive(),
				}
			}, func(vm setupViewportMode) {
				if vm.scrollable && vm.pipeline {
					// On short/phone viewports, pin the upgrade wizard footer
					// outside the scroll container so primary actions ("Back /
					// Skip / Continue") stay permanently visible and never get
					// bisected at the bottom edge, while only the body scrolls.
					padX := func() float32 {
						if a.IsPhone() {
							return 16
						}
						return 32
					}
					widthAttr := style.Dynamic(func() style.Attr {
						if a.IsPhone() {
							return style.Of(style.Width(style.Fill), style.MaxWidth(style.Px(setupUpgradeWidth)))
						}
						return style.Of(style.Width(setupUpgradeWidth), style.MaxWidth(style.Percent(100)))
					})
					ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
						ui.Box().Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
							st := ui.NewScrollState()
							sc := uikit.DialogScroll("setup-scroll",
								style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
							).TrackScroll(st)
							a.BindScrollbar(sc)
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
							a.FadeEdges(sc, st)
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
					a.BindScrollbar(sc)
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

func (a View) setupHero(remote bool, title, subtitle string) {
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

func (a View) setupHeroFn(remote bool, copyFn func() (title, subtitle string)) {
	ui.Column().Style(style.Align(style.Center), style.Gap(10), style.Padding(0, 8, 4, 8)).Children(func() {
		if remote {
			ui.Box().Style(
				style.Width(60), style.Height(60), style.Radius(uitheme.RadiusCover),
				style.Align(style.Center), style.Justify(style.Center),
				style.BorderWidth(1), style.BorderColor(style.RGB(255, 255, 255).Alpha(0.16)),
				ui.GradientFill(ui.LinearGradient{From: widgets.IconIndigo, To: style.Hex("#425ad4"), Angle: 145}),
			).Children(func() {
				ui.Icon(uitheme.IcServer).Style(style.FontSize(26), style.TextColor(style.RGB(255, 255, 255)))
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
						ui.Text(v[1]).Style(style.FontSize(13), style.TextColor(uitheme.AdaptiveInk.Muted), style.TextAlign(style.Center), style.LineHeight(1.5))
					}
				})
			})
		})
	})
}

// setupAnimatedHeight wraps a setup card body in a clipped spring-animated
// height container (matching Settings -> Account's 280ms inline login drawer)
// so step switches and inline status/error lines glide smoothly without jumping.
func (a View) setupAnimatedHeight(key string, body func()) {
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
			if !seeded.Get() || a.NoMotion() || c.Preferences().ReduceMotion || h <= 0 {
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
			if !seeded.Peek() || a.NoMotion() || c.Preferences().ReduceMotion {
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
				attrs := []style.Attr{style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…")}
				if monoSub {
					attrs = append(attrs, style.Font(uitheme.MonoFont), style.FontSize(11.5))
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
		style.Padding(4, 6), style.Radius(uitheme.RadiusControl), style.Cursor(style.CursorPointer),
		style.Hover(style.Background(uitheme.AdaptiveInk.Raise)),
	).OnClick(onClick).Children(func() {
		ui.Text(label).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Faint), style.SingleLine(true))
	})
}

// setupModeFootnote keeps local standalone setup as the primary flow and
// groups all secondary footer actions (Finish later, Apple ID <-> remote
// wrapper switch, and remote AMDL server switch) into one quiet centered row.
func (a View) setupModeFootnote() {
	f := a.SetupForm()
	type footKey struct {
		mode            mode.Kind
		kind            SetupAccountKind
		remoteWrapper   bool
		remoteOnlyReady bool
		pipeline        bool
	}
	ui.DynamicOn(func() footKey {
		_ = a.RevSetup().Get()
		_ = a.RevServer().Get()
		if a.UpgradePipelineActive() {
			return footKey{pipeline: true}
		}
		var kind SetupAccountKind
		if f.Mode != mode.Remote {
			kind = a.setupAccountMode()
		}
		w := a.Store().Server.Wrapper
		remoteOnlyReady := kind == SetupAccountReady &&
			len(a.Store().Server.Accounts) == 0 &&
			w != nil && w.Remote != nil && w.Remote.Active && w.Remote.Ready
		return footKey{
			mode:            f.Mode,
			kind:            kind,
			remoteWrapper:   kind == setupAccountCredentials && f.RemoteWrapperMode,
			remoteOnlyReady: remoteOnlyReady,
		}
	}, func(fk footKey) {
		if fk.pipeline || (fk.mode == mode.Remote && a.Demo()) {
			return
		}
		var items []setupFootItem
		if fk.mode == mode.Remote {
			if f.First {
				items = append(items, setupFootItem{
					key:   "setup-finish-later",
					label: locales.SetupFinishLater(),
					onClick: func() {
						a.FinishFirstSetup()
					},
				})
			}
			items = append(items, setupFootItem{
				key:   "setup-switch-" + string(mode.Standalone),
				label: locales.SetupUseLocalLink(),
				onClick: func() {
					if f.Mode != mode.Standalone {
						f.Mode = mode.Standalone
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
						f.ForceSignIn = true
						f.RemoteWrapperMode = false
						a.Sync()
					},
				})
			}
			if f.First && (fk.kind == setupAccountCredentials || fk.kind == setupAccountCode) {
				items = append(items, setupFootItem{
					key:   "setup-finish-later",
					label: locales.SetupFinishLater(),
					onClick: func() {
						a.FinishFirstSetup()
					},
				})
			}
			if fk.kind == setupAccountCredentials {
				if fk.remoteWrapper {
					items = append(items, setupFootItem{
						key:   "setup-back-apple-id",
						label: locales.SetupBackToAppleIDLink(),
						onClick: func() {
							f.RemoteWrapperMode = false
							f.RwSaving = false
							f.RwSeq++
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
							f.RemoteWrapperMode = true
							f.rwErr = ""
							a.Sync()
						},
					})
				}
			}
			if !a.BrowserMode() {
				items = append(items, setupFootItem{
					key:   "setup-switch-" + string(mode.Remote),
					label: locales.SetupUseRemoteLink(),
					onClick: func() {
						if f.Mode != mode.Remote {
							a.cancelPendingSetupLogin()
							(*a.FolderPickSeq())++
							f.RwSaving = false
							f.RwSeq++
							f.Mode = mode.Remote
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
					ui.Text("·").Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Faint))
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
					tAttrs := []style.Attr{style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Faint), style.LineHeight(1.4)}
					if mono {
						tAttrs = append(tAttrs, style.Font(uitheme.MonoFont), style.FontSize(11.5))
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
					if uikit.LayoutModeFor(ui.Current().Size().Get().Width) == uikit.LayoutPhone {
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
	box := ui.Box().Style(style.Width(20), style.Height(20), style.Radius(uitheme.RadiusFull), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true))
	switch st {
	case setup.Ready:
		box.Style(style.Background(uitheme.AdaptiveInk.OK)).Children(func() {
			ui.Icon(uitheme.IcCheck).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Raise))
		})
	case setup.Missing:
		box.Style(style.BorderWidth(2), style.BorderColor(uitheme.AdaptiveInk.Warn)).Children(func() {
			ui.Icon(uitheme.IcWarn).Style(style.FontSize(13), style.TextColor(uitheme.AdaptiveInk.Warn))
		})
	case setup.Failed:
		box.Style(style.Background(uitheme.AdaptiveInk.Bad)).Children(func() {
			ui.Icon(uitheme.IcCross).Style(style.FontSize(11), style.TextColor(uitheme.AdaptiveInk.Raise))
		})
	case setup.Working, setup.Checking:
		box.Children(func() {
			ui.Spinner().Style(style.FontSize(18), style.TextColor(uitheme.AdaptiveInk.Accent))
		})
	default:
		box.Style(style.BorderWidth(2), style.BorderColor(uitheme.AdaptiveInk.Line2))
	}
}
