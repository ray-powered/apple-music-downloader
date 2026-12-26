package ui

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/region"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/credstore"
)

// loginForm is what the Account section's form holds between frames. The
// password stays only until its answer is in: what was typed stays on screen
// until then, so a step that answers within a frame moves nothing.
type loginForm struct {
	user, pass, code string
	// sent is set when a step left, and ends with its answer (settle).
	sent bool
	// logout is the Apple ID typed to log out an account the wrapper does
	// not name; logoutOpen shows its dialog and logoutAsk keeps the input
	// visible while the user types.
	logout     string
	logoutAsk  bool
	logoutOpen bool
	// adding shows the login while accounts are logged in, until one more
	// is.
	adding bool

	userSig       *ui.Signal[string]
	passSig       *ui.Signal[string]
	codeSig       *ui.Signal[string]
	logoutSig     *ui.Signal[string]
	logoutOpenSig *ui.Signal[bool]
}

func (f *loginForm) ensureSignals() {
	if f.userSig == nil {
		f.userSig = ui.NewSignal(f.user)
	}
	if f.passSig == nil {
		f.passSig = ui.NewSignal(f.pass)
	}
	if f.codeSig == nil {
		f.codeSig = ui.NewSignal(f.code)
	}
	if f.logoutSig == nil {
		f.logoutSig = ui.NewSignal(f.logout)
	}
	if f.logoutOpenSig == nil {
		f.logoutOpenSig = ui.NewSignal(f.logoutOpen)
	}
}

func (f *loginForm) syncSignals() {
	f.ensureSignals()
	f.userSig.Set(f.user)
	f.passSig.Set(f.pass)
	f.codeSig.Set(f.code)
	f.logoutSig.Set(f.logout)
	f.logoutOpenSig.Set(f.logoutOpen)
}

// settle forgets the password and the code once the step they went with has
// its answer, and closes Add account (clearing the Apple ID draft) once the
// login is through.
func (f *loginForm) settle(l store.Login) {
	if f.sent && !l.Busy {
		if l.Err == "" && l.LoginID == "" {
			f.adding = false
			f.user = ""
		}
		f.pass, f.code, f.sent = "", "", false
	}
}

type loginCardMode int

const (
	loginCardNone loginCardMode = iota
	loginCardCode
	loginCardCreds
	loginCardCredsAdding
	loginCardSignedIn
	loginCardErrOnly
)

// accountSession is the Account section's accounts and sign-in: the list
// of accounts, then the login form and its two-step code where the wrapper
// logs in over the API, for the first account or one more. A backend
// without the list offers log out by Apple ID; otherwise the next step is
// on the wrapper's machine.
func (a *App) accountSession() {
	sv := &a.Store.Server
	l := &a.Store.Login
	f := &a.set.login
	f.settle(a.Store.Login)
	f.userSig = ui.NewSignal(f.user)
	f.passSig = ui.NewSignal(f.pass)
	f.codeSig = ui.NewSignal(f.code)
	ui.WatchFunc(func() struct{} {
		_ = a.sig.revLogin.Get()
		_ = a.sig.revSettingsForm.Get()
		return struct{}{}
	}, func(_, _ struct{}) {
		f.settle(a.Store.Login)
		f.syncSignals()
	}, nil)

	ui.Show(func() bool {
		_ = a.sig.revServer.Get()
		return len(sv.Accounts) > 0
	}, func() {
		a.accountList(func() bool {
			_ = a.sig.revServer.Get()
			w := sv.Wrapper
			if w == nil {
				return false
			}
			return w.LoginSupported
		})
	})

	ui.DynamicOn(func() loginCardMode {
		_ = a.sig.revServer.Get()
		_ = a.sig.revLogin.Get()
		_ = a.sig.revSettingsForm.Get()
		w := sv.Wrapper
		if w == nil {
			return loginCardNone
		}
		st := accountState(w, sv.WrapperErr)
		listed := len(sv.Accounts) > 0
		if listed {
			return loginCardNone
		}
		remoteActive := w.Remote != nil && w.Remote.Active && w.Remote.Ready
		unlisted := w.LoggedIn && w.LoginSupported && !remoteActive
		switch {
		case l.LoginID != "":
			return loginCardCode
		case st.signIn || (remoteActive && w.LoginSupported):
			return loginCardCreds
		case unlisted:
			return loginCardSignedIn
		case l.Err != "":
			return loginCardErrOnly
		default:
			return loginCardNone
		}
	}, func(m loginCardMode) {
		if m == loginCardNone {
			return
		}
		uikit.SettingsCard().Key("account-login").Style(style.Gap(12)).Children(func() {
			switch m {
			case loginCardCode:
				a.codeStep()
			case loginCardCreds:
				a.credentials(false)
			case loginCardSignedIn:
				a.signedIn()
			}
			a.loginErrorBlock(12.5, true, func() (string, string) {
				_ = a.sig.revLogin.Get()
				return l.Code, l.Err
			})
		})
	})
	a.accountProtectionIndicator()
	a.logoutDialog()
	a.deviceSlotsDialog()
}

func (a *App) canManageLocalCredentials() bool {
	return a.Act != nil && a.Act.CanManageLocalCredentials()
}

func (a *App) startAccountBundleImport() {
	if !a.canManageLocalCredentials() {
		return
	}
	var handle func(res AccountImportResult)
	handle = func(res AccountImportResult) {
		switch {
		case res.Cancelled:
			return
		case res.Err != "":
			a.Store.AccountNotice(res.Err, true)
			a.Sync()
		case res.Exists && res.RetryOverwrite != nil:
			retry := res.RetryOverwrite
			a.openConfirm(&pendingChange{
				Open:   true,
				Danger: true,
				Verb:   locales.ActionOverwrite(),
				Title:  locales.AccountImportOverwriteTitle(),
				Body:   locales.AccountImportOverwriteBody(),
				Apply: func() {
					retry(handle)
				},
			})
		default:
			lbl := region.Label(res.AccountName, res.Region, res.AccountID)
			a.Store.AccountNotice(locales.AccountImportSuccess(lbl), false)
			a.Sync()
		}
	}
	a.Act.ImportAccountBundle(handle)
}

type protectionBadgeSnap struct {
	present        bool
	mode           string
	encrypted      bool
	degradedReason string
}

func credentialProtectionCopy(mode string, encrypted bool, degradedReason string) (text string, iconColor style.Color) {
	if encrypted {
		switch credstore.ProtectionMode(mode) {
		case credstore.ModeKeychainDataProtection:
			return locales.AccountProtectionKeychain(), adaptiveInk.OK
		case credstore.ModeWindowsCredManager:
			return locales.AccountProtectionWinCred(), adaptiveInk.OK
		case credstore.ModeLinuxSecretService:
			return locales.AccountProtectionLinuxKeyring(), adaptiveInk.OK
		case credstore.ModeEnvKey:
			return locales.AccountProtectionEnvKey(), adaptiveInk.OK
		}
	}
	switch degradedReason {
	case "":
		return locales.AccountProtectionFile(), adaptiveInk.Muted
	case "vault_unsupported":
		return locales.AccountProtectionFileUnsupported(), adaptiveInk.Warn
	case "vault_canceled":
		return locales.AccountProtectionFileCanceled(), adaptiveInk.Warn
	default:
		return locales.AccountProtectionFileDegraded(), adaptiveInk.Warn
	}
}

// accountProtectionIndicator renders a read-only single-line credential
// protection status row inside Settings → Account (no toggle).
func (a *App) accountProtectionIndicator() {
	ui.DynamicOn(func() protectionBadgeSnap {
		_ = a.sig.revServer.Get()
		w := a.Store.Server.Wrapper
		if w == nil || w.CredentialProtection == nil {
			return protectionBadgeSnap{}
		}
		cp := w.CredentialProtection
		return protectionBadgeSnap{
			present:        true,
			mode:           cp.Mode,
			encrypted:      cp.Encrypted,
			degradedReason: cp.DegradedReason,
		}
	}, func(snap protectionBadgeSnap) {
		if !snap.present {
			return
		}
		text, icCol := credentialProtectionCopy(snap.mode, snap.encrypted, snap.degradedReason)
		uikit.SettingsNoticeRow("account-credential-protection", func() {
			ui.Icon(icLock).Style(style.FontSize(14), style.TextColor(icCol), style.NoShrink(true))
			ui.Text(text).TooltipTruncated().Style(
				style.Grow(1), style.Shrink(1), style.MinWidth(0),
				style.FontSize(12.5), style.TextColor(adaptiveInk.Muted),
				style.LineHeight(1.45), style.SingleLine(true), style.Ellipsis("…"),
			)
		})
	})
}

func (a *App) openAccountLogin(appleID string, reopenDevices bool) {
	a.Store.CancelLogin()
	if reopenDevices {
		a.Store.ArmReopenDeviceSlots()
	}
	f := &a.set.login
	f.ensureSignals()
	f.adding, f.user, f.pass, f.code, f.sent = true, appleID, "", "", false
	f.userSig.Set(appleID)
	f.passSig.Set("")
	f.codeSig.Set("")
	a.Sync()
}

func (a *App) cancelAccountAdd() {
	f := &a.set.login
	f.ensureSignals()
	a.Store.CancelLogin()
	f.adding, f.user, f.pass, f.code, f.sent = false, "", "", "", false
	f.userSig.Set("")
	f.passSig.Set("")
	f.codeSig.Set("")
	a.Sync()
}

// accountInlineLoginBody renders the credentials/2FA step and errors inside
// the expanded drawer of account-list when accounts are already listed.
func (a *App) accountInlineLoginBody() {
	sv := &a.Store.Server
	l := &a.Store.Login
	f := &a.set.login
	lastMode := loginCardNone
	ui.DynamicOn(func() loginCardMode {
		_ = a.sig.revServer.Get()
		_ = a.sig.revLogin.Get()
		_ = a.sig.revSettingsForm.Get()
		w := sv.Wrapper
		if w == nil {
			return lastMode
		}
		adding := f.adding && w.LoginSupported
		var m loginCardMode
		switch {
		case l.LoginID != "":
			m = loginCardCode
		case adding:
			m = loginCardCredsAdding
		case l.Err != "":
			m = loginCardErrOnly
		default:
			// Keep the previous face mounted while the drawer collapses out so
			// inputs fade and slide away instead of popping blank on frame 0;
			// accounts.go unmounts the drawer once drawerProg settles to 0.
			return lastMode
		}
		lastMode = m
		return m
	}, func(m loginCardMode) {
		switch m {
		case loginCardCode:
			a.codeStep()
		case loginCardCredsAdding:
			a.credentials(true)
		}
		a.loginErrorBlock(12.5, true, func() (string, string) {
			_ = a.sig.revLogin.Get()
			return l.Code, l.Err
		})
	})
}

// credentials is the login's first step; another names a login while
// accounts are logged in, which Cancel closes.
func (a *App) credentials(another bool) {
	f := &a.set.login
	l := &a.Store.Login
	f.ensureSignals()
	waitFn := func() bool {
		_ = a.sig.revLogin.Get()
		return a.waited(l.Busy, l.Since)
	}
	submit := func() {
		u, p := f.userSig.Peek(), f.passSig.Peek()
		f.user, f.pass = u, p
		if u == "" || p == "" || l.Busy {
			return
		}
		a.Store.StartLogin(u, p)
		f.sent = true
		a.Sync()
	}
	if !another {
		ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.Text(locales.AccountLoginPrompt()).Style(style.FontSize(13), style.FontWeight(600), style.Grow(1), style.Shrink(1), style.MinWidth(0))
			ui.Show(func() bool {
				_ = a.sig.appRuntime.Get()
				return a.canManageLocalCredentials()
			}, func() {
				button(buttonPlain, locales.AccountImportCredentialsEllipsis(), nil).Key("account-empty-import-btn").Style(style.NoShrink(true)).OnClick(func() {
					a.startAccountBundleImport()
				})
			})
		})
	}
	ui.Row().Style(style.Gap(8), style.Dynamic(func() style.Attr {
		if a.isPhone() {
			return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch), style.Width(style.Fill))
		}
		return style.Of(style.Direction(style.Horizontal), style.Align(style.Center))
	})).Children(func() {
		user := uikit.Field("apple-id", f.userSig, locales.AccountAppleID(), false)
		user.OnChange(func() {
			f.user = f.userSig.Peek()
			a.Sync()
		}).OnSubmit(submit)
		user.Disabled(waitFn)
		box, pass := fieldBox("password", f.passSig, locales.AccountPassword(), false)
		pass.Password(true).OnChange(func() {
			f.pass = f.passSig.Peek()
			a.Sync()
		}).OnSubmit(submit)
		pass.Disabled(waitFn)
		box.Style(style.Grow(1))
		// When adding another account inside account-list, the header button
		// already switched to "Cancel sign-in", so only show the inline Cancel
		// button for an in-flight slow request on the standalone first-login card.
		ui.Row().Style(style.Gap(8), style.Wrap(true), style.Align(style.Center), style.Dynamic(func() style.Attr {
			if a.isPhone() {
				return style.Of(style.Justify(style.End))
			}
			return style.Of(style.NoShrink(true))
		})).Children(func() {
			ui.Show(func() bool {
				return waitFn() && !another
			}, func() {
				button(buttonGhost, locales.ActionCancel(), nil).Style(style.Height(32)).OnClick(func() {
					if l.Busy {
						a.Store.CancelLogin()
					}
					a.Sync()
				})
			})
			ui.DynamicOn(waitFn, func(wait bool) {
				text := locales.ActionLogIn()
				if wait {
					text = locales.ActionLoggingIn()
				}
				uikit.ButtonRooms(buttonPrimary, text, nil, false, locales.ActionLogIn(), locales.ActionLoggingIn()).Disabled(func() bool {
					return f.userSig.Get() == "" || f.passSig.Get() == "" || waitFn()
				}).Style(style.Height(32)).OnClick(submit)
			})
		})
	})
}

func (a *App) codeStep() {
	f := &a.set.login
	l := &a.Store.Login
	f.ensureSignals()
	waitFn := func() bool {
		_ = a.sig.revLogin.Get()
		return a.waited(l.Busy, l.Since)
	}
	submit := func() {
		code := f.codeSig.Peek()
		f.code = code
		if !sixDigits(code) || l.Busy {
			return
		}
		a.Store.SubmitCode(code)
		f.sent = true
		a.Sync()
	}
	ui.Text(locales.AccountCodePrompt()).Style(style.FontSize(13), style.FontWeight(600))
	ui.Row().Style(style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
		box, in := fieldBox("code", f.codeSig, locales.AccountSixDigitCode(), true)
		box.Style(style.Dynamic(func() style.Attr {
			if a.isPhone() {
				return style.Of(style.Grow(1), style.Width(style.Fill), style.MaxWidth(style.Percent(100)), style.MinWidth(120))
			}
			return style.Of(style.Grow(0), style.Width(160))
		}))
		in.OnChange(func() {
			f.code = f.codeSig.Peek()
			a.Sync()
		}).OnSubmit(submit)
		in.Disabled(waitFn)
		ui.DynamicOn(waitFn, func(wait bool) {
			text := locales.ActionVerify()
			if wait {
				text = locales.ActionVerifying()
			}
			uikit.ButtonRooms(buttonPrimary, text, nil, false, locales.ActionVerify(), locales.ActionVerifying()).Disabled(func() bool {
				return !sixDigits(f.codeSig.Get()) || waitFn()
			}).Style(style.Height(32)).OnClick(submit)
			// While the code is checked, Cancel ends that check; either way the
			// next login starts from the password.
			again := locales.ActionStartOver()
			if wait {
				again = locales.ActionCancel()
			}
			uikit.ButtonRooms(buttonGhost, again, nil, false, locales.ActionStartOver(), locales.ActionCancel()).Style(style.Height(32)).OnClick(func() {
				a.Store.CancelLogin()
				f.code = ""
				f.codeSig.Set("")
				a.Sync()
			})
		})
	})
}

// signedIn is a logged-in wrapper's log out where the backend does not list
// the accounts: the Apple ID is typed.
func (a *App) signedIn() {
	f := &a.set.login
	l := &a.Store.Login
	f.ensureSignals()
	waitFn := func() bool {
		_ = a.sig.revLogin.Get()
		return a.waited(l.Busy, l.Since)
	}
	ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
		ui.Text(locales.AccountLoggedIn()).Style(style.FontSize(13), style.Grow(1))
		button(buttonPlain, locales.ActionLogOutEllipsis(), nil).Disabled(waitFn).OnClick(func() {
			f.logout, f.logoutAsk, f.logoutOpen = "", true, true
			f.logoutSig.Set("")
			f.logoutOpenSig.Set(true)
			a.Sync()
		})
	})
}

// logoutDialog confirms a log out; the wrapper names no account, so the
// Apple ID is typed when it is not known.
func (a *App) logoutDialog() {
	f := &a.set.login
	f.ensureSignals()
	ui.Watch(f.logoutOpenSig.Get, func(open, prev bool) {
		if prev && !open && f.logoutOpen {
			f.logoutOpen = false
			a.Sync()
		}
	})
	a.dialogBase(f.logoutOpenSig, func(_, panel ui.Element) {
		named := !f.logoutAsk && f.logout != ""
		title := locales.AccountLogOutTitle()
		if named {
			title = locales.AccountLogOutUserTitle(f.logout)
		}
		panel.Key("logout").Role(ui.RoleAlertDialog).Label(title).Style(a.dialogWidth(440))
		ui.Text(title).Style(style.FontSize(15), style.FontWeight(650))
		bodyEl := ui.Text(locales.AccountLogOutBody()).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Muted))
		panel.DescribedBy(bodyEl)
		submit := func() {
			id := f.logoutSig.Peek()
			f.logout = id
			if id == "" {
				return
			}
			a.Store.Logout(id)
			f.logoutOpen = false
			f.logoutOpenSig.Set(false)
			a.Sync()
		}
		if !named {
			in := uikit.Field("logout-id", f.logoutSig, locales.AccountAppleID(), false)
			in.OnChange(func() {
				f.logout = f.logoutSig.Peek()
				a.Sync()
			}).OnSubmit(submit)
		}
		ui.Row().Style(style.Gap(8), style.Wrap(true), style.Justify(style.End), style.Padding(6, 0, 0, 0)).Children(func() {
			button(buttonPlain, locales.ActionCancel(), nil).OnClick(func() {
				f.logoutOpen = false
				f.logoutOpenSig.Set(false)
				a.Sync()
			})
			button(buttonPrimary, locales.ActionLogOut(), nil).Disabled(func() bool {
				return f.logoutSig.Get() == ""
			}).Style(style.Background(adaptiveInk.Bad)).OnClick(submit)
		})
	})
}

// deviceSlotsDialog lists the Apple ID's remote device slots (10 max) and lets
// the user unbind removable devices without leaving Settings -> Account.
func (a *App) deviceSlotsDialog() {
	openSig := ui.NewSignal(a.Store.DeviceSlots.Open)
	ui.WatchFunc(func() bool {
		_ = a.sig.revServer.Get()
		return a.Store.DeviceSlots.Open
	}, func(open, _ bool) {
		if openSig.Peek() != open {
			openSig.Set(open)
		}
	}, nil)
	ui.Watch(openSig.Get, func(open, prev bool) {
		if prev && !open && a.Store.DeviceSlots.Open {
			a.Store.CloseDeviceSlots()
			a.Sync()
		}
	})
	a.dialogBase(openSig, func(_, panel ui.Element) {
		panel.Key("device-slots").Label(func() string {
			_ = a.sig.revServer.Get()
			return locales.AccountDevicesTitle(a.Store.DeviceSlots.Label)
		}).Style(a.dialogWidth(540))
		ui.Dynamic(func() {
			_ = a.sig.revServer.Get()
			ds := a.Store.DeviceSlots
			ui.Text(locales.AccountDevicesTitle(ds.Label)).Style(style.FontSize(15), style.FontWeight(650))
			if ds.List != nil {
				ui.Text(locales.AccountDevicesSummary(ds.List.Total, ds.List.Limit)).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.45))
			}
			if ds.Err != "" {
				errColor := adaptiveInk.Bad
				if ds.ReauthRequired {
					errColor = adaptiveInk.Warn
				}
				ui.Text(ds.Err).Style(style.FontSize(12.5), style.TextColor(errColor), style.LineHeight(1.45))
			}
			switch {
			case ds.Loading && ds.List == nil:
				ui.Text(locales.AccountDevicesLoading()).Style(style.FontSize(13), style.TextColor(adaptiveInk.Muted), style.Padding(12, 0))
			case ds.List != nil && len(ds.List.Slots) == 0:
				ui.Text(locales.AccountDevicesEmpty()).Style(style.FontSize(13), style.TextColor(adaptiveInk.Muted), style.Padding(12, 0))
			case ds.List != nil:
				dialogScroll("account-devices-scroll", style.MaxHeight(320)).Children(func() {
					ui.Column().Style(style.Gap(6)).Children(func() {
						for _, slot := range ds.List.Slots {
							sl := slot
							a.deviceSlotRow(sl, ds.RemovingGUID)
						}
					})
				})
			}
			ui.Row().Style(style.Gap(8), style.Wrap(true), style.Justify(style.End), style.Padding(4, 0, 0, 0)).Children(func() {
				if ds.ReauthRequired {
					appleID := ds.AppleID
					button(buttonPrimary, locales.AccountReauthAction(), nil).OnClick(func() {
						a.openAccountLogin(appleID, true)
						openSig.Set(false)
					})
				}
				button(buttonPlain, locales.ActionRefresh(), nil).Disabled(func() bool {
					_ = a.sig.revServer.Get()
					return a.Store.DeviceSlots.Loading || a.Store.DeviceSlots.RemovingGUID != ""
				}).OnClick(func() {
					a.Store.RefreshDeviceSlots()
					a.Sync()
				})
				closeKind := buttonPrimary
				if ds.ReauthRequired {
					closeKind = buttonPlain
				}
				button(closeKind, locales.ActionClose(), nil).OnClick(func() {
					a.Store.CloseDeviceSlots()
					openSig.Set(false)
					a.Sync()
				})
			})
		})
	})
}

func (a *App) deviceSlotRow(sl client.DeviceSlot, removingGUID string) {
	title := strings.TrimSpace(sl.DeviceName)
	if title == "" {
		title = strings.TrimSpace(sl.ProductName)
	}
	if title == "" {
		title = sl.GUID
	}
	var meta []string
	if sl.ProductName != "" && !strings.EqualFold(sl.ProductName, title) {
		meta = append(meta, sl.ProductName)
	}
	if sl.RegisterDate != "" {
		meta = append(meta, sl.RegisterDate)
	}
	if len(meta) == 0 {
		meta = append(meta, sl.GUID)
	}
	ui.Row().Key("slot-"+sl.GUID).Style(
		style.Padding(8, 10), style.Gap(10),
		style.Dynamic(func() style.Attr {
			if a.isPhone() {
				return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch))
			}
			return style.Of(style.Direction(style.Horizontal), style.Align(style.Center))
		}),
		style.Radius(radiusControl), style.BorderWidth(1), style.BorderColor(adaptiveInk.Line),
	).Children(func() {
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
				ui.Text(title).Style(style.FontSize(13), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
				if sl.IsCurrentDevice {
					uikit.Chip(locales.AccountDeviceCurrent(), adaptiveInk.OK).Style(style.NoShrink(true))
				}
				if !sl.Removable {
					uikit.Chip(locales.AccountDeviceLocked(sl.DaysRemaining), adaptiveInk.Warn).Style(style.NoShrink(true))
				}
			})
			ui.Text(strings.Join(meta, " · ")).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"))
		})
		if sl.Removable {
			busy := removingGUID == sl.GUID
			label := locales.AccountDeviceUnbind()
			if busy {
				label = locales.AccountDeviceUnbinding()
			}
			uikit.ButtonRooms(buttonPlain, label, nil, false, locales.AccountDeviceUnbind(), locales.AccountDeviceUnbinding()).Disabled(func() bool {
				return removingGUID != ""
			}).OnClick(func() {
				a.Store.RemoveDeviceSlot(sl.GUID, title)
				a.Sync()
			})
		}
	})
}

type loginErrDisplay struct {
	summary string
	detail  string
}

func (a *App) loginErrorBlock(fontSize float32, animate bool, read func() (code, reason string)) {
	ui.DynamicOn(func() loginErrDisplay {
		code, reason := read()
		if reason == "" {
			return loginErrDisplay{}
		}
		summary, detail := loginErrorParts(code, reason)
		return loginErrDisplay{summary: summary, detail: detail}
	}, func(d loginErrDisplay) {
		if d.summary == "" && d.detail == "" {
			return
		}
		attrs := []style.Attr{style.Gap(3), style.Width(style.Fill)}
		if animate {
			attrs = append(attrs, a.revealMotion())
		}
		ui.Column().Style(attrs...).Children(func() {
			if d.summary != "" {
				ui.Text(d.summary).Style(style.FontSize(fontSize), style.TextColor(adaptiveInk.Bad), style.LineHeight(1.45))
			}
			if d.detail != "" {
				uikit.Mono(d.detail, fontSize-1).Style(
					style.TextColor(adaptiveInk.Muted),
					style.LineHeight(1.4),
					style.Width(style.Fill),
					style.MinWidth(0),
					style.MaxLines(3),
					style.Ellipsis("…"),
				).Tooltip(d.detail)
			}
		})
	})
}

// loginErrorParts splits a failed login step into its localized user summary
// and any cleaned backend diagnostic detail that adds actionable context
// (Apple rejection codes, TLS/network failures, provisioning errors) beyond
// generic sentinel wrappers.
func loginErrorParts(code, reason string) (summary, detail string) {
	switch code {
	case "authentication_failed":
		return locales.LoginErrInvalid(), cleanLoginErrorDetail(reason,
			"authentication failed",
			"amcore: authentication failed",
			"amcore",
		)
	case "session_expired":
		return locales.LoginErrSessionExpired(), cleanLoginErrorDetail(reason,
			"session expired",
			"amcore: session expired",
			"amcore",
		)
	case "device_limit_reached":
		return locales.LoginErrDeviceLimit(), cleanLoginErrorDetail(reason,
			"device slot limit reached",
			"amcore: device slot limit reached",
			"amcore",
		)
	case "already_logged_in":
		return locales.LoginErrAlreadyIn(), ""
	case "login_pending":
		return locales.LoginErrInProgress(), ""
	case "login_not_found":
		return locales.LoginErrExpired(), ""
	case "login_unsupported":
		return locales.LoginErrLocalOnly(), ""
	case "wrapper_unavailable":
		return locales.LoginErrWrapperStopped(), cleanLoginErrorDetail(reason,
			"native Apple Music engine unavailable",
			"amcore",
		)
	}
	return strings.TrimSpace(reason), ""
}

func cleanLoginErrorDetail(reason string, redundantPrefixes ...string) string {
	s := strings.TrimSpace(reason)
	for s != "" {
		trimmed := false
		lower := strings.ToLower(s)
		for _, p := range redundantPrefixes {
			lp := strings.ToLower(p)
			if lower == lp {
				return ""
			}
			if strings.HasPrefix(lower, lp+":") {
				s = strings.TrimSpace(s[len(p)+1:])
				trimmed = true
				break
			}
		}
		if !trimmed {
			break
		}
	}
	return s
}

// sixDigits reports a two-step code as Apple sends it.
func sixDigits(s string) bool {
	if len(s) != 6 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
