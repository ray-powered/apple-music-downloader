package setupupgrade

import (
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/setup"
	"amdl/apps/desktop/internal/store"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

// ServerEvery is how often the setup screen refreshes while waiting on local startup.
const ServerEvery = 2 * time.Second

// setupLocal is the primary native welcome & setup experience on this computer:
// centered hero, direct Apple ID sign-in or connected summary, downloads folder,
// and a prominent primary action button.
func (a View) setupLocal() {
	c := ui.Current()
	f := a.SetupForm()
	f.EnsureSignals()

	hidden := c.WindowHidden()
	appliedMemo := ui.NewMemo(func() bool {
		_ = a.RevSetup().Get()
		_ = a.RevServer().Get()
		_ = a.RevLogin().Get()
		_ = a.RevConfig().Get()
		_ = a.RuntimeSettings()
		return a.LocalApplied()
	})
	clientMemo := ui.NewMemo(func() *client.Client {
		_ = a.RevSetup().Get()
		_ = a.RevServer().Get()
		_ = a.RevLogin().Get()
		_ = a.RevConfig().Get()
		_ = a.RuntimeSettings()
		return a.Store().Client()
	})
	pollTick := ui.NewSignal(uint64(0))
	var cancelPoll func()
	ui.OnCleanup(func() {
		if cancelPoll != nil {
			cancelPoll()
		}
	})
	type setupWatchKey struct {
		active bool
		srvSeq uint64
		accSeq uint64
	}
	ui.Watch(func() setupWatchKey {
		_ = a.RevSetup().Get()
		_ = a.RevServer().Get()
		_ = a.RevLogin().Get()
		_ = a.RevConfig().Get()
		_ = a.RevConn().Get()
		_ = a.RuntimeSettings()
		return setupWatchKey{
			active: appliedMemo.Peek() && clientMemo.Peek() != nil,
			srvSeq: a.Store().Server.InvSeq(),
			accSeq: a.Store().AccountsInvSeq(),
		}
	}, func(next, prev setupWatchKey) {
		if next.active && (next.srvSeq != prev.srvSeq || next.accSeq != prev.accSeq) && !hidden.Peek() {
			a.Store().WatchSetup(ServerEvery)
			pollTick.Set(pollTick.Peek() + 1)
		}
	})
	setupReadyMemo := ui.NewMemo(func() bool {
		_ = a.RevServer().Get()
		_ = a.RevConn().Get()
		sv := &a.Store().Server
		return sv.Wrapper != nil && sv.Wrapper.Ready && sv.System != nil && a.Store().Conn.Phase == client.Live
	})
	ui.Effect(func() {
		applied := appliedMemo.Get()
		cl := clientMemo.Get()
		ready := setupReadyMemo.Get()
		_ = pollTick.Get()
		if cancelPoll != nil {
			cancelPoll()
			cancelPoll = nil
		}
		if applied && cl != nil && !hidden.Get() {
			a.Store().WatchSetup(ServerEvery)
			if !ready {
				cancelPoll = c.After(ServerEvery, func() {
					pollTick.Set(pollTick.Peek() + 1)
				})
			}
		}
	})

	ui.WatchFunc(func() struct{} {
		_ = a.RevSetup().Get()
		_ = a.RevServer().Get()
		_ = a.RevLogin().Get()
		_ = a.RevConfig().Get()
		_ = a.RuntimeSettings()
		return struct{}{}
	}, func(_, _ struct{}) {
		f.Login.Settle(a.Store().Login)
		f.Login.SyncSignals()
	}, nil)

	a.setupHeroFn(false, func() (string, string) {
		_ = a.RevSetup().Get()
		_ = a.RevServer().Get()
		_ = a.RevLogin().Get()
		_ = a.RevConfig().Get()
		_ = a.RuntimeSettings()
		kind := a.setupAccountMode()
		title, sub := locales.SetupWelcomeTitle(), locales.SetupWelcomeSubtitle()
		switch {
		case kind == SetupAccountReady:
			title, sub = locales.SetupReadyTitle(), locales.SetupReadySubtitle()
			if w := a.Store().Server.Wrapper; len(a.Store().Server.Accounts) == 0 && w != nil && w.Remote != nil && w.Remote.Active && w.Remote.Ready {
				sub = locales.SetupReadyRemoteWrapperSubtitle()
			}
		case kind == setupAccountCredentials && f.RemoteWrapperMode:
			title, sub = locales.SetupRemoteWrapperTitle(), locales.SetupRemoteWrapperSubtitle()
		case (kind == SetupAccountStarting || kind == setupAccountChecking) && a.BrowserMode() && a.HasWrapperURL():
			// Keep neutral welcome copy while probing a pre-filled remote wrapper.
		case kind == setupAccountCredentials || kind == setupAccountCode || kind == SetupAccountStarting || kind == setupAccountChecking || kind == setupAccountStartErr:
			title, sub = locales.SetupSignInTitle(), locales.SetupSignInSubtitle()
		}
		return title, sub
	})

	ui.DynamicOn(func() SetupAccountKind {
		_ = a.RevSetup().Get()
		_ = a.RevServer().Get()
		_ = a.RevLogin().Get()
		_ = a.RevConfig().Get()
		_ = a.RuntimeSettings()
		kind := a.setupAccountMode()
		if kind == setupAccountCode {
			return setupAccountCredentials
		}
		return kind
	}, func(layoutKind SetupAccountKind) {
		if layoutKind == setupAccountCredentials {
			a.setupSignInCard()
			a.SetupFolderCard(a.LocalApplied)
			return
		}
		uikit.Card().Style(
			style.Padding(0), style.Gap(0), style.Radius(uitheme.RadiusTile),
			style.BorderWidth(1), style.BorderColor(uitheme.AdaptiveInk.Line),
		).Dividers(style.Rule{Width: 1, Color: uitheme.AdaptiveInk.Line}).Children(func() {
			a.accountSummaryRow(layoutKind)
			a.folderRow(a.LocalApplied)
		})
		a.SetupLocalCTA(layoutKind)
	})
}

func (a View) SetupLocalCTA(kind SetupAccountKind) {
	switch kind {
	case SetupAccountUnchecked:
		uikit.Button(uikit.ButtonPrimary, locales.ActionStart(), nil).Style(
			style.Width(style.Fill), style.Height(42), style.Radius(uitheme.RadiusMenu),
		).OnClick(func() {
			a.StartLocal()
		})
	case SetupAccountReady:
		uikit.Button(uikit.ButtonPrimary, locales.ActionOpenAMDL(), nil).Style(
			style.Width(style.Fill), style.Height(42), style.Radius(uitheme.RadiusMenu),
		).OnClick(func() {
			a.FinishFirstSetup()
		})
	default:
		uikit.Button(uikit.ButtonPlain, locales.SetupFinishLater(), nil).Style(
			style.Width(style.Fill), style.Height(42), style.Radius(uitheme.RadiusMenu),
		).OnClick(func() {
			if a.SetupForm().First {
				a.FinishFirstSetup()
				return
			}
			a.CloseSetup()
		})
	}
}

func (a View) LocalApplied() bool {
	return a.Settings().Mode == mode.Standalone
}

func (a View) StartLocal() {
	prevMode := a.Settings().Mode
	next := a.Settings()
	next.Mode = mode.Standalone
	a.SetSettings(next)
	if prevMode != mode.Standalone && a.Store() != nil {
		// Drop any stale remote server snapshot synchronously so frame 0 on
		// This computer falls back to the persisted local downloads_dir rather
		// than flashing the previous remote server's storage paths.
		a.Store().Server.System = nil
		a.Store().Server.Read = time.Time{}
	}
	a.Actions().ApplySettings(next)
	a.SyncConnectionSettings(next)
	a.Sync()
}

type SetupAccountKind int

const (
	SetupAccountUnchecked SetupAccountKind = iota
	SetupAccountStarting
	setupAccountStartErr
	setupAccountChecking
	SetupAccountReady
	setupAccountCode
	setupAccountCredentials
)

func (a View) localBackendReady() bool {
	w := a.Store().Server.Wrapper
	return !a.Actions().Starting() && a.Actions().StartErr() == "" && w != nil && w.Ready
}

func (a View) setupAccountMode() SetupAccountKind {
	applied := a.Settings().Mode == mode.Standalone
	w := a.Store().Server.Wrapper
	l := &a.Store().Login
	hasPresetWrapper := a.BrowserMode() && a.HasWrapperURL()
	switch {
	case !applied:
		return SetupAccountUnchecked
	case a.Actions().StartErr() != "":
		return setupAccountStartErr
	case l.LoginID != "":
		return setupAccountCode
	case a.SetupForm().ForceSignIn && len(a.Store().Server.Accounts) == 0:
		return setupAccountCredentials
	case w != nil && w.Ready && w.LoggedIn:
		return SetupAccountReady
	case a.Actions().Starting():
		if a.SetupForm().First && !hasPresetWrapper {
			return setupAccountCredentials
		}
		return SetupAccountStarting
	case w == nil || !w.Ready:
		if a.SetupForm().First && !hasPresetWrapper {
			return setupAccountCredentials
		}
		return setupAccountChecking
	default:
		return setupAccountCredentials
	}
}

func (a View) accountSummaryRow(kind SetupAccountKind) {
	title := locales.AccountAppleID()
	switch kind {
	case SetupAccountUnchecked:
		setupInfoRow("account", uitheme.IcPerson, uitheme.AdaptiveInk.AccentSoft, uitheme.AdaptiveInk.Accent, title, locales.SetupStartAccountHint(), false, nil)
	case SetupAccountStarting:
		rowIc, rowTitle := uitheme.IcPerson, title
		if a.BrowserMode() && a.HasWrapperURL() {
			rowIc, rowTitle = uitheme.IcServer, locales.FieldGroupRemoteWrapper()
		}
		setupInfoRow("account", rowIc, uitheme.AdaptiveInk.Wash, uitheme.AdaptiveInk.Muted, rowTitle, locales.SetupStartingAMDL(), false, func() {
			ui.Spinner().Style(style.FontSize(16), style.TextColor(uitheme.AdaptiveInk.Accent))
		})
	case setupAccountChecking:
		rowIc, rowTitle := uitheme.IcPerson, title
		if a.BrowserMode() && a.HasWrapperURL() {
			rowIc, rowTitle = uitheme.IcServer, locales.FieldGroupRemoteWrapper()
		}
		setupInfoRow("account", rowIc, uitheme.AdaptiveInk.Wash, uitheme.AdaptiveInk.Muted, rowTitle, locales.SetupStartingAMDL(), false, func() {
			ui.Spinner().Style(style.FontSize(16), style.TextColor(uitheme.AdaptiveInk.Accent))
		})
	case setupAccountStartErr:
		ui.Dynamic(func() {
			_ = a.RevSetup().Get()
			_ = a.RevServer().Get()
			_ = a.RevLogin().Get()
			_ = a.RevConfig().Get()
			_ = a.RuntimeSettings()
			setupInfoRow("account", uitheme.IcWarn, uitheme.AdaptiveInk.BadSoft, uitheme.AdaptiveInk.Bad, "AMDL", a.Actions().StartErr(), false, func() {
				uikit.Button(uikit.ButtonPlain, locales.ActionRestart(), nil).Style(style.Height(30)).OnClick(func() {
					a.Actions().Reconnect()
					a.Sync()
				})
			})
		})
	case SetupAccountReady:
		ui.Dynamic(func() {
			_ = a.RevSetup().Get()
			_ = a.RevServer().Get()
			_ = a.RevLogin().Get()
			_ = a.RevConfig().Get()
			_ = a.RuntimeSettings()
			w := a.Store().Server.Wrapper
			var regions []string
			if w != nil {
				regions = w.Regions
			}
			if len(a.Store().Server.Accounts) == 0 && w != nil && w.Remote != nil && w.Remote.Active && w.Remote.Ready {
				sub := w.Remote.Address
				if len(w.Remote.Regions) > 0 {
					sub += " · " + locales.RemoteWrapperRegionsCount(len(w.Remote.Regions))
				}
				setupInfoRow("account", uitheme.IcServer, uitheme.AdaptiveInk.OKSoft, uitheme.AdaptiveInk.OK, locales.FieldGroupRemoteWrapper(), sub, true, func() {
					uikit.Pill(uikit.PillOK, uitheme.IcCheck, locales.RemoteWrapperConnected())
				})
				return
			}
			sub := setup.AccountText(a.Store().Server.Accounts, regions)
			if w != nil && w.Remote != nil && w.Remote.Active && w.Remote.Ready && len(w.Remote.Regions) > 0 {
				sub += " · " + locales.RemoteWrapperExtraRegions(len(w.Remote.Regions))
			}
			setupInfoRow("account", uitheme.IcPerson, uitheme.AdaptiveInk.OKSoft, uitheme.AdaptiveInk.OK, title, sub, false, func() {
				uikit.Pill(uikit.PillOK, uitheme.IcCheck, locales.StatusSignedIn())
			})
		})
	}
}

type signInCardFace int

const (
	signInFaceCredentials signInCardFace = iota
	signInFaceRemoteWrapper
	signInFaceCode
)

func (a View) setupSignInCard() {
	c := ui.Current()
	f := a.SetupForm()
	faceFn := func() signInCardFace {
		_ = a.RevSetup().Get()
		_ = a.RevServer().Get()
		_ = a.RevLogin().Get()
		_ = a.RevConfig().Get()
		_ = a.RuntimeSettings()
		if a.setupAccountMode() == setupAccountCode {
			return signInFaceCode
		}
		if f.RemoteWrapperMode {
			return signInFaceRemoteWrapper
		}
		return signInFaceCredentials
	}
	contentFade := ui.NewAnimated(1, ui.Animation{
		Duration: 180 * time.Millisecond,
		Ease:     ui.EaseOut,
	})
	ui.Watch(faceFn, func(_, _ signInCardFace) {
		if !a.NoMotion() && !c.Preferences().ReduceMotion {
			contentFade.Jump(0.25)
			contentFade.Set(1)
		}
	})

	uikit.Card().Key("account").Style(
		style.Padding(0), style.Gap(0), style.Radius(uitheme.RadiusTile),
		style.BorderWidth(1), style.BorderColor(uitheme.AdaptiveInk.Line),
	).Children(func() {
		a.setupAnimatedHeight("setup-signin-clip", func() {
			ui.Column().Style(
				style.Width(style.Fill),
				style.Dynamic(func() style.Attr {
					if a.IsPhone() {
						return style.Padding(16)
					}
					return style.Padding(20)
				}),
				style.Gap(12),
				ui.LiveOpacity(func() float32 { return contentFade.Get() }),
			).Children(func() {
				ui.DynamicOn(faceFn, func(face signInCardFace) {
					switch face {
					case signInFaceCode:
						a.setupCode()
					case signInFaceRemoteWrapper:
						a.setupRemoteWrapper()
					default:
						a.setupCredentials()
					}
					if face != signInFaceRemoteWrapper {
						a.LoginErrorBlock(12, false, func() (string, string) {
							_ = a.RevSetup().Get()
							_ = a.RevServer().Get()
							_ = a.RevLogin().Get()
							_ = a.RevConfig().Get()
							_ = a.RuntimeSettings()
							return a.Store().Login.Code, a.Store().Login.Err
						})
					}
				})
			})
		})
	})
}

func (a View) setupCredentials() {
	f := &a.SetupForm().Login
	l := &a.Store().Login
	f.EnsureSignals()
	waitFn := func() bool {
		_ = a.RevSetup().Get()
		_ = a.RevServer().Get()
		_ = a.RevLogin().Get()
		_ = a.RevConfig().Get()
		_ = a.RuntimeSettings()
		return a.Waited(l.Busy, l.Since)
	}
	readyFn := func() bool {
		_ = a.RevSetup().Get()
		_ = a.RevServer().Get()
		_ = a.RevLogin().Get()
		_ = a.RevConfig().Get()
		_ = a.RuntimeSettings()
		return a.localBackendReady()
	}
	submit := func() {
		u, p := f.UserSig.Peek(), f.PassSig.Peek()
		f.User, f.Pass = u, p
		if u == "" || p == "" || l.Busy || !a.localBackendReady() {
			return
		}
		a.Store().StartLogin(u, p)
		f.Sent = true
		a.Sync()
	}
	ui.Column().Style(style.Gap(10)).Children(func() {
		userBox, user := uikit.FieldBox("setup-apple-id", f.UserSig, locales.AccountAppleID(), false)
		userBox.Style(style.Height(38), style.Width(style.Fill))
		user.OnChange(func() {
			f.User = f.UserSig.Peek()
			a.Sync()
		}).OnSubmit(submit)
		user.Disabled(waitFn)

		box, pass := uikit.FieldBox("setup-password", f.PassSig, locales.AccountPassword(), false)
		box.Style(style.Height(38), style.Width(style.Fill))
		pass.Password(true).OnChange(func() {
			f.Pass = f.PassSig.Peek()
			a.Sync()
		}).OnSubmit(submit)
		pass.Disabled(waitFn)

		ui.Row().Style(style.Gap(8), style.Wrap(true), style.Padding(4, 0, 0, 0)).Children(func() {
			ui.DynamicOn(waitFn, func(wait bool) {
				text := locales.ActionLogIn()
				if wait {
					text = locales.ActionLoggingIn()
				}
				uikit.Button(uikit.ButtonPrimary, text, nil).Disabled(func() bool {
					return f.UserSig.Get() == "" || f.PassSig.Get() == "" || waitFn() || !readyFn()
				}).Style(style.Grow(1), style.Height(40), style.Radius(uitheme.RadiusControl)).OnClick(submit)
			})
			ui.Show(waitFn, func() {
				uikit.Button(uikit.ButtonPlain, locales.ActionCancel(), nil).Style(style.Height(40), style.Radius(uitheme.RadiusControl)).OnClick(func() {
					a.Store().CancelLogin()
					a.Sync()
				})
			})
		})
	})
}

const SetupRemoteWrapperProbeKey = "setup.wrapper.address"

func (a View) setupRemoteWrapper() {
	f := a.SetupForm()
	cf := &a.Store().Config
	f.EnsureSignals()
	busyFn := func() bool {
		_ = a.RevSetup().Get()
		_ = a.RevServer().Get()
		_ = a.RevLogin().Get()
		_ = a.RevConfig().Get()
		_ = a.RuntimeSettings()
		return f.RwSaving
	}
	readyFn := func() bool {
		_ = a.RevSetup().Get()
		_ = a.RevServer().Get()
		_ = a.RevLogin().Get()
		_ = a.RevConfig().Get()
		_ = a.RuntimeSettings()
		return a.localBackendReady()
	}
	runTest := func() {
		addr := strings.TrimSpace(f.RwAddrSig.Peek())
		tok := strings.TrimSpace(f.rwTokenSig.Peek())
		f.RwAddr, f.rwToken = addr, tok
		if addr == "" || !a.localBackendReady() {
			return
		}
		f.rwErr = ""
		a.Store().TestNetworkWithToken(SetupRemoteWrapperProbeKey, "remote_wrapper", addr, tok)
		a.Sync()
	}
	submit := func() {
		addr := strings.TrimSpace(f.RwAddrSig.Peek())
		tok := strings.TrimSpace(f.rwTokenSig.Peek())
		f.RwAddr, f.rwToken = addr, tok
		if addr == "" || f.RwSaving || !a.localBackendReady() {
			return
		}
		f.RwSeq++
		seq := f.RwSeq
		f.RwSaving = true
		f.rwErr = ""
		a.Store().SetRemoteWrapper(addr, tok, func(errMsg string) {
			if f.RwSeq != seq {
				return
			}
			f.RwSaving = false
			if errMsg != store.ErrSaveSuperseded {
				f.rwErr = errMsg
			}
			a.Sync()
		})
		a.Sync()
	}
	type rwTestVisual struct {
		state   int // 0=idle, 1=testing, 2=ok, 3=fail
		latency int64
		detail  string
		err     string
	}
	testVisualFn := func() rwTestVisual {
		_ = a.RevSetup().Get()
		_ = a.RevServer().Get()
		_ = a.RevLogin().Get()
		_ = a.RevConfig().Get()
		_ = a.RuntimeSettings()
		p, ok := cf.Probes[SetupRemoteWrapperProbeKey]
		if ok && p.Testing {
			return rwTestVisual{state: 1}
		}
		if ok && p.Done && p.Value == strings.TrimSpace(f.RwAddr) {
			if p.Succeeded {
				return rwTestVisual{state: 2, latency: p.LatencyMS, detail: p.Detail}
			}
			return rwTestVisual{state: 3, err: p.Err}
		}
		return rwTestVisual{state: 0}
	}
	testColorAnim := ui.Animate(&ui.Transition{
		Colors:    true,
		Animation: ui.Animation{Duration: 320 * time.Millisecond, Ease: ui.EaseOut},
	})

	ui.Column().Style(style.Gap(10)).Children(func() {
		renderURLAndTest := func(stacked bool) {
			urlBox, urlIn := uikit.FieldBoxLabeled("setup-rw-addr", locales.FieldWrapperAddressLabel(), f.RwAddrSig, "https://wrapper.example.com", true)
			if stacked {
				urlBox.Style(style.Height(38), style.Width(style.Fill))
			} else {
				urlBox.Style(style.Height(38), style.Grow(1))
			}
			urlIn.OnChange(func() {
				f.RwAddr = f.RwAddrSig.Peek()
				f.rwErr = ""
				cf.ClearProbe(SetupRemoteWrapperProbeKey)
				a.Sync()
			}).OnSubmit(submit)
			urlIn.Disabled(busyFn)

			testAttrs := []style.Attr{
				style.Height(38), style.MinWidth(88),
				style.Padding(0, 12, 0, 12), style.Gap(5),
				style.Radius(uitheme.RadiusControl), style.Align(style.Center), style.Justify(style.Center),
				uikit.StPointerCursor,
				style.BorderWidth(1),
				style.Background(func() style.Color {
					switch testVisualFn().state {
					case 1:
						return uitheme.AdaptiveInk.Raise2
					case 2:
						return uitheme.AdaptiveInk.OKSoft
					case 3:
						return uitheme.AdaptiveInk.BadSoft
					default:
						return uitheme.AdaptiveInk.Raise
					}
				}),
				style.BorderColor(func() style.Color {
					switch testVisualFn().state {
					case 2:
						return uitheme.AdaptiveInk.OK.Alpha(0.32)
					case 3:
						return uitheme.AdaptiveInk.Bad.Alpha(0.32)
					default:
						return uitheme.AdaptiveInk.Line2
					}
				}),
				style.TextColor(func() style.Color {
					switch testVisualFn().state {
					case 1:
						return uitheme.AdaptiveInk.Muted
					case 2:
						return uitheme.AdaptiveInk.OK
					case 3:
						return uitheme.AdaptiveInk.Bad
					default:
						return uitheme.AdaptiveInk.Fg
					}
				}),
				style.Hover(style.Opacity(0.9)),
				style.Disabled(style.Opacity(0.45)),
				testColorAnim,
			}
			if stacked {
				testAttrs = append(testAttrs, style.Width(style.Fill))
			} else {
				testAttrs = append(testAttrs, style.NoShrink(true))
			}
			testBtn := ui.ButtonBase().Key("setup-rw-test").Label(locales.ActionTest()).Style(testAttrs...).Disabled(func() bool {
				return strings.TrimSpace(f.RwAddrSig.Get()) == "" || busyFn() || testVisualFn().state == 1 || !readyFn()
			}).Tooltip(func() string {
				v := testVisualFn()
				switch v.state {
				case 2:
					msg := strconv.FormatInt(v.latency, 10) + " ms"
					if v.detail != "" {
						msg += " · " + v.detail
					}
					return msg
				case 3:
					return v.err
				default:
					return ""
				}
			}).OnClick(runTest)
			testBtn.Children(func() {
				ui.DynamicOn(testVisualFn, func(v rwTestVisual) {
					switch v.state {
					case 1:
						ui.Text(locales.ActionTesting()).Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true))
					case 2:
						ui.Icon(uitheme.IcCheck).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.OK), style.NoShrink(true))
						ui.Text(strconv.FormatInt(v.latency, 10)+" ms").Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(uitheme.AdaptiveInk.OK), style.SingleLine(true))
					case 3:
						ui.Icon(uitheme.IcCross).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Bad), style.NoShrink(true))
						ui.Text(locales.ActionTestFailed()).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(uitheme.AdaptiveInk.Bad), style.SingleLine(true))
					default:
						ui.Text(locales.ActionTest()).Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(uitheme.AdaptiveInk.Fg), style.SingleLine(true))
					}
				})
			})
		}

		ui.DynamicOn(a.IsPhone, func(phone bool) {
			if phone {
				ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					renderURLAndTest(true)
				})
				return
			}
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				renderURLAndTest(false)
			})
		})

		tokShown := ui.NewSignal(false)
		tokBox, tokIn := uikit.FieldBoxSecretLabeled("setup-rw-token", locales.FieldRemoteWrapperTokenLabel(), f.rwTokenSig, tokShown, locales.SetupRemoteWrapperTokenPlaceholder(), true)
		tokBox.Style(style.Height(38), style.Width(style.Fill))
		tokIn.OnChange(func() {
			f.rwToken = f.rwTokenSig.Peek()
			f.rwErr = ""
			cf.ClearProbe(SetupRemoteWrapperProbeKey)
			a.Sync()
		}).OnSubmit(submit)
		tokIn.Disabled(busyFn)

		ui.Row().Style(style.Width(style.Fill), style.Padding(4, 0, 0, 0)).Children(func() {
			ui.DynamicOn(busyFn, func(saving bool) {
				text := locales.ActionConnect()
				if saving {
					text = locales.ActionConnecting()
				}
				uikit.Button(uikit.ButtonPrimary, text, nil).Disabled(func() bool {
					return strings.TrimSpace(f.RwAddrSig.Get()) == "" || saving || !readyFn()
				}).Style(style.Width(style.Fill), style.Height(40), style.Radius(uitheme.RadiusControl)).OnClick(submit)
			})
		})

		ui.DynamicOn(func() string {
			_ = a.RevSetup().Get()
			_ = a.RevServer().Get()
			_ = a.RevLogin().Get()
			_ = a.RevConfig().Get()
			_ = a.RuntimeSettings()
			if f.rwErr != "" {
				return f.rwErr
			}
			if v := testVisualFn(); v.state == 3 {
				return v.err
			}
			return ""
		}, func(errText string) {
			if errText == "" {
				return
			}
			ui.Row().Style(style.Gap(5), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
				ui.Icon(uitheme.IcCross).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Bad), style.NoShrink(true))
				ui.Text(errText).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Bad), style.LineHeight(1.4), style.Grow(1), style.MinWidth(0))
			})
		})
	})
}

func (a View) setupCode() {
	f := &a.SetupForm().Login
	l := &a.Store().Login
	f.EnsureSignals()
	waitFn := func() bool {
		_ = a.RevSetup().Get()
		_ = a.RevServer().Get()
		_ = a.RevLogin().Get()
		_ = a.RevConfig().Get()
		_ = a.RuntimeSettings()
		return a.Waited(l.Busy, l.Since)
	}
	submit := func() {
		code := f.CodeSig.Peek()
		f.Code = code
		if !SixDigits(code) || l.Busy {
			return
		}
		a.Store().SubmitCode(code)
		f.Sent = true
		a.Sync()
	}
	ui.Column().Style(style.Gap(10)).Children(func() {
		ui.Text(locales.AccountCodePrompt()).Style(style.FontSize(13), style.FontWeight(600))
		box, in := uikit.FieldBox("setup-code", f.CodeSig, locales.AccountSixDigitCode(), true)
		box.Style(style.Height(40), style.Width(style.Fill))
		in.OnChange(func() {
			f.Code = f.CodeSig.Peek()
			a.Sync()
		}).OnSubmit(submit)
		in.Disabled(waitFn)

		ui.Row().Style(style.Gap(8), style.Wrap(true), style.Padding(4, 0, 0, 0)).Children(func() {
			ui.DynamicOn(waitFn, func(wait bool) {
				text := locales.ActionVerify()
				if wait {
					text = locales.ActionVerifying()
				}
				uikit.Button(uikit.ButtonPrimary, text, nil).Disabled(func() bool {
					return !SixDigits(f.CodeSig.Get()) || waitFn()
				}).Style(style.Grow(1), style.MinWidth(120), style.Height(40), style.Radius(uitheme.RadiusControl)).OnClick(submit)
				again := locales.ActionStartOver()
				if wait {
					again = locales.ActionCancel()
				}
				uikit.ButtonRooms(uikit.ButtonPlain, again, nil, false, locales.ActionStartOver(), locales.ActionCancel()).Style(style.Height(40), style.Radius(uitheme.RadiusControl)).OnClick(func() {
					a.Store().CancelLogin()
					f.Code = ""
					f.CodeSig.Set("")
					a.Sync()
				})
			})
		})
	})
}

func (a View) SetupFolderCard(appliedFn func() bool) {
	uikit.Card().Style(
		style.Padding(0), style.Gap(0), style.Radius(uitheme.RadiusTile),
		style.BorderWidth(1), style.BorderColor(uitheme.AdaptiveInk.Line),
	).Children(func() {
		a.folderRow(appliedFn)
	})
}

// folderRow is where downloads go and the room left there, as the running
// backend reports it. In browser standalone mode it binds directly to the
// browser's File System Access folder picker (or ZIP export fallback).
func (a View) folderRow(appliedFn func() bool) {
	if a.BrowserFiles() != nil {
		a.browserSetupFolderRow(a.BrowserFiles())
		return
	}
	title := locales.SetupDownloads()
	type folderRowKey struct {
		locked bool
		path   string
		state  setup.State
		text   string
	}
	ui.DynamicOn(func() folderRowKey {
		_ = a.RevSetup().Get()
		_ = a.RevServer().Get()
		_ = a.RevLogin().Get()
		_ = a.RevConfig().Get()
		_ = a.RuntimeSettings()
		var st client.Storage
		if sys := a.Store().Server.System; appliedFn() && sys != nil {
			for _, s := range sys.Storage {
				if s.Name == "downloads_dir" {
					st = s
				}
			}
		}
		if st.Path == "" {
			dir := a.LocalDownloadsDir()
			if dir == "" {
				dir = filepath.Join(a.Dirs().Music, "AMDL")
			}
			return folderRowKey{state: setup.Unchecked, text: dir}
		}
		line := setup.FolderLine(st)
		return folderRowKey{path: st.Path, state: line.State, text: line.Text, locked: a.Store().Config.LockedBy("download.downloads_dir") != ""}
	}, func(fk folderRowKey) {
		if fk.path == "" {
			setupInfoRow("folder", uitheme.IcDisk, uitheme.AdaptiveInk.Wash, uitheme.AdaptiveInk.Muted, title, fk.text, true, nil)
			return
		}
		wellBg, icColor := uitheme.AdaptiveInk.Wash, uitheme.AdaptiveInk.Muted
		if fk.state == setup.Failed {
			wellBg, icColor = uitheme.AdaptiveInk.BadSoft, uitheme.AdaptiveInk.Bad
		}
		setupInfoRow("folder", uitheme.IcDisk, wellBg, icColor, title, fk.text, false, func() {
			uikit.ButtonOff(uikit.ButtonGhost, locales.ActionChangeEllipsis(), nil, fk.locked).Style(style.Height(30)).OnClick(func() {
				a.ChooseLocalFolder("download.downloads_dir", fk.path, func(dir string) {
					a.Store().SetConfig("download.downloads_dir", dir)
					a.Sync()
				})
			})
		})
	})
}

func (a View) browserSetupFolderRow(files *BrowserFiles) {
	title := locales.SetupDownloads()
	if files.Watch == nil {
		setupInfoRow("folder", uitheme.IcDisk, uitheme.AdaptiveInk.Wash, uitheme.AdaptiveInk.Muted, title, locales.BrowserFilesUnavailable(), false, nil)
		return
	}
	c := ui.Current()
	status := files.SharedStatus()
	op, _ := files.EnsureState()
	busy := func() bool { return op.Get().Busy }
	run := func(action func(func(error))) func() {
		return files.RunAction(c, action)
	}
	type browserFolderKey struct {
		supported bool
		state     string
		text      string
		failed    bool
	}
	ui.DynamicOn(func() browserFolderKey {
		s := status.Get()
		o := op.Get()
		failed := o.Failure != "" || s.MirrorError != "" || s.ZipError != ""
		text := s.Help()
		if o.Failure != "" {
			text = locales.BrowserFilesFailed()
		}
		return browserFolderKey{
			supported: s.Supported,
			state:     s.State,
			text:      text,
			failed:    failed,
		}
	}, func(fk browserFolderKey) {
		wellBg, icColor := uitheme.AdaptiveInk.Wash, uitheme.AdaptiveInk.Muted
		if fk.failed {
			wellBg, icColor = uitheme.AdaptiveInk.BadSoft, uitheme.AdaptiveInk.Bad
		} else if fk.state == "granted" {
			wellBg, icColor = uitheme.AdaptiveInk.OKSoft, uitheme.AdaptiveInk.OK
		}
		var right func()
		if fk.supported {
			right = func() {
				ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
					label := locales.BrowserFilesChoose()
					if fk.state == "granted" || fk.state == "prompt" {
						label = locales.FieldConfirmFolderVerb()
					}
					uikit.ButtonRooms(uikit.ButtonGhost, label, nil, false, locales.BrowserFilesChoose(), locales.FieldConfirmFolderVerb()).
						Style(style.Height(30), style.Padding(0, 10)).
						Disabled(busy).
						OnClick(run(files.Pick))
					if fk.state == "prompt" {
						uikit.Button(uikit.ButtonPrimary, locales.BrowserFilesResume(), nil).
							Style(style.Height(30), style.Padding(0, 10)).
							Disabled(busy).
							OnClick(run(files.Resume))
					}
				})
			}
		}
		setupInfoRow("folder", uitheme.IcDisk, wellBg, icColor, title, fk.text, false, right)
	})
}
