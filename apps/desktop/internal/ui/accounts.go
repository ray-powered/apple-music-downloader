package ui

import (
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/region"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/textmorph"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/format"
)

// accountSwitchWidth is the room of each sub-switch column of the account
// list, its heading's included.
const accountSwitchWidth = 104

// accountLabel names an account: its Apple ID and region, either alone, or
// its id when the backend knows neither yet.
func accountLabel(a client.Account) string { return region.Label(a.Name, a.Region, a.ID) }

type accountIssue uint8

const (
	accountIssueNone accountIssue = iota
	accountIssueNeedsLogin
	accountIssueDeviceLimit
	accountIssueLocked
)

// activeAccountIssue returns the highest-priority warning across active,
// enabled accounts (locked, then device limit, then needs-login), skipping
// disabled or non-active entries so navigation badges, click routing, and
// Account settings stay consistent.
func activeAccountIssue(accounts []client.Account) accountIssue {
	var hasDeviceLimit, hasNeedsLogin bool
	for _, acc := range accounts {
		if acc.State != client.AccountActive || !acc.Enabled {
			continue
		}
		if acc.Locked {
			return accountIssueLocked
		}
		if acc.DeviceLimitReached {
			hasDeviceLimit = true
		}
		if acc.NeedsLogin {
			hasNeedsLogin = true
		}
	}
	if hasDeviceLimit {
		return accountIssueDeviceLimit
	}
	if hasNeedsLogin {
		return accountIssueNeedsLogin
	}
	return accountIssueNone
}

func accountIssueLabel(issue accountIssue) string {
	switch issue {
	case accountIssueLocked:
		return locales.SidebarAccountLocked()
	case accountIssueDeviceLimit:
		return locales.SidebarAccountDeviceLimit()
	case accountIssueNeedsLogin:
		return locales.SidebarAccountNeedsLogin()
	default:
		return ""
	}
}

func accountStatusVisual(state string, enabled, locked, deviceLimitReached, needsLogin bool) (dot style.Color, text string, fg style.Color) {
	dot, text, fg = adaptiveInk.OK, locales.AccountStatusActive(), adaptiveInk.Fg
	switch {
	case state != client.AccountActive:
		dot, text, fg = adaptiveInk.Faint, locales.AccountStatusMissing(), adaptiveInk.Muted
	case locked:
		dot, text = adaptiveInk.Warn, locales.AccountStatusLocked()
	case !enabled:
		dot, text, fg = adaptiveInk.Faint, locales.AccountStatusDisabled(), adaptiveInk.Muted
	case deviceLimitReached:
		dot, text = adaptiveInk.Warn, locales.AccountStatusDeviceLimit()
	case needsLogin:
		dot, text = adaptiveInk.Warn, locales.AccountStatusNeedsLogin()
	}
	return dot, text, fg
}

// openAccountDevicesForJob jumps to Settings → Account and opens the Manage
// Devices modal for the account implicated by a failed download (when one can
// be identified), so the user can unbind unused devices or re-authenticate and
// auto-reopen the device list in one guided flow.
func (a *App) openAccountDevicesForJob(j *store.Job, acctHint string) {
	a.GoSettings("account")
	if acc, ok := a.pickAccountForDeviceIssue(j, acctHint); ok {
		a.Store.OpenDeviceSlots(acc.ID, accountLabel(acc), acc.Name)
	}
	a.Sync()
}

func (a *App) pickAccountForDeviceIssue(j *store.Job, acctHint string) (client.Account, bool) {
	accts := a.Store.Server.Accounts
	if len(accts) == 0 {
		return client.Account{}, false
	}
	if acctHint != "" {
		for token := range strings.SplitSeq(acctHint, ",") {
			want := strings.TrimSpace(token)
			if want == "" {
				continue
			}
			for _, acc := range accts {
				if acc.State != client.AccountActive {
					continue
				}
				if strings.EqualFold(acc.Name, want) || strings.EqualFold(acc.ID, want) {
					return acc, true
				}
			}
		}
	}
	sf := ""
	if j != nil {
		sf = strings.TrimSpace(j.Storefront)
	}
	if sf != "" {
		for _, pred := range []func(client.Account) bool{
			func(acc client.Account) bool { return acc.DeviceLimitReached },
			func(acc client.Account) bool { return acc.NeedsLogin },
			func(client.Account) bool { return true },
		} {
			for _, acc := range accts {
				if acc.State == client.AccountActive && strings.EqualFold(acc.Region, sf) && pred(acc) {
					return acc, true
				}
			}
		}
	}
	for _, pred := range []func(client.Account) bool{
		func(acc client.Account) bool { return acc.DeviceLimitReached },
		func(acc client.Account) bool { return acc.NeedsLogin },
	} {
		for _, acc := range accts {
			if acc.State == client.AccountActive && pred(acc) {
				return acc, true
			}
		}
	}
	return client.Account{}, false
}

// accountList is the wrapper's accounts, the default first: each with its
// state, its library sync and Apple library switches, and in its menu Make
// default and Remove. canToggleAdd offers Add account / Cancel sign-in, which
// smoothly expands or collapses the inline login drawer inside this same card.
func (a *App) accountList(canToggleAdd func() bool) {
	f := &a.set.login
	l := &a.Store.Login
	sv := &a.Store.Server

	inlineOpen := func() bool {
		_ = a.sig.revServer.Get()
		_ = a.sig.revLogin.Get()
		_ = a.sig.revSettingsForm.Get()
		w := sv.Wrapper
		if w == nil {
			return false
		}
		adding := f.adding && w.LoginSupported
		return adding || l.LoginID != "" || l.Err != ""
	}
	isAdding := func() bool {
		_ = a.sig.revServer.Get()
		_ = a.sig.revLogin.Get()
		_ = a.sig.revSettingsForm.Get()
		w := sv.Wrapper
		if w == nil {
			return false
		}
		return (f.adding && w.LoginSupported) || l.LoginID != ""
	}

	uikit.SettingsCard().Key("account-list").Style(style.Padding(4, 0), style.Gap(0)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(0, padCard)).Children(func() {
			ui.Column().Key("account-rows").Style(style.Width(style.Fill)).Dividers(style.Rule{Width: 1, Color: adaptiveInk.Line}).Children(func() {
				ui.Row().Key("account-head").Style(style.Height(44), style.Gap(12), style.Align(style.Center)).Children(func() {
					ui.Show(canToggleAdd, func() {
						addLbl := locales.AccountAdd()
						cancelLbl := locales.AccountCancelSignIn()
						ui.DynamicOn(isAdding, func(adding bool) {
							if adding {
								uikit.ButtonRoom(buttonPlain, cancelLbl, addLbl, icCross, false).OnClick(func() {
									a.cancelAccountAdd()
								})
								return
							}
							uikit.ButtonRoom(buttonPlain, addLbl, cancelLbl, icPlus, false).OnClick(func() {
								a.openAccountLogin("", false)
							})
						})
					})
					ui.Show(func() bool {
						_ = a.sig.revServer.Get()
						_ = a.sig.appRuntime.Get()
						return a.canManageLocalCredentials()
					}, func() {
						button(buttonPlain, locales.AccountImportCredentialsEllipsis(), nil).Key("account-import-btn").OnClick(func() {
							a.startAccountBundleImport()
						})
					})
					ui.Show(func() bool { return !a.isPhone() }, func() {
						ui.Spacer()
						for _, h := range []struct{ title, tip string }{
							{locales.AccountLibrarySync(), locales.AccountLibrarySyncTip()},
							{locales.AccountAppleLibrary(), locales.AccountAppleLibraryTip()},
						} {
							ui.Text(h.title).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(adaptiveInk.Faint), style.Width(accountSwitchWidth), style.TextAlign(style.Center), style.SingleLine(true)).Tooltip(h.tip)
						}
						ui.Box().Style(style.Width(28), style.Height(28))
					})
				})
				// Reconcile flat account snapshots into a bounded ui.Store so
				// toggling LibrarySync/AppleLibrary updates only that row's
				// switch with ui.Snappy instead of waking sibling rows.
				ui.ForStore(a.accountsListStore(), func(acc accountSnap) string {
					return acc.ID
				}, func(item *ui.Store[accountSnap]) {
					a.accountListRow(item, func() bool {
						return canToggleAdd() && !isAdding()
					})
				})
			})
			ui.DynamicOn(func() accountIssue {
				_ = a.sig.revServer.Get()
				return activeAccountIssue(a.Store.Server.Accounts)
			}, func(kind accountIssue) {
				if kind == accountIssueNone {
					return
				}
				msg := locales.AccountNoticeNeedsLogin()
				switch kind {
				case accountIssueLocked:
					msg = locales.AccountNoticeLocked()
				case accountIssueDeviceLimit:
					msg = locales.AccountNoticeDeviceLimit()
				}
				ui.Row().Key("account-issue-hint").Style(
					style.Width(style.Fill), style.Padding(10, 0), style.Gap(8),
					style.Align(style.Center),
					style.BorderColor(adaptiveInk.Line), style.BorderWidth(1, 0, 0, 0),
					a.revealMotion(),
				).Children(func() {
					ui.Icon(icWarn).Style(style.FontSize(14), style.TextColor(adaptiveInk.Warn), style.NoShrink(true))
					ui.Text(msg).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.45), style.Grow(1), style.Shrink(1), style.MinWidth(0))
				})
			})
		})
		accountHeightAnim := ui.Animation{Duration: 280 * time.Millisecond, Ease: uikit.SettingsRevealEase}
		accountFadeAnim := ui.Animation{Duration: 280 * time.Millisecond, Ease: uikit.RevealEase}
		a.revealDrawer("account-inline-login", inlineOpen, accountHeightAnim, accountFadeAnim, style.Padding(0, padCard), func(openProg func() float32) {
			// Own the top hairline inside the clipped drawer so it fades
			// smoothly with openProg rather than lingering at full
			// opacity near the card's bottom edge and popping on unmount.
			ui.Box().Key("account-inline-divider").Style(
				style.Width(style.Fill),
				style.Height(1),
				style.Background(adaptiveInk.Line),
				ui.LiveOpacity(func() float32 {
					return textmorph.Smoothstep(0.12, 0.55, openProg())
				}),
			)
			ui.Column().Style(
				style.Width(style.Fill),
				style.Padding(12, 0, 12, 0),
				style.Gap(10),
				ui.LiveOpacity(func() float32 {
					return textmorph.Smoothstep(0.15, 0.80, openProg())
				}),
			).Children(func() {
				a.accountInlineLoginBody()
			})
		})
	})
}

func accountSnapLabel(a accountSnap) string { return region.Label(a.Name, a.Region, a.ID) }

func (a *App) accountListRow(item *ui.Store[accountSnap], canAdd func() bool) {
	s := a.Store
	initAcc := item.Peek()
	id := initAcc.ID
	canCheckSub := func(acc accountSnap) bool {
		return acc.State == client.AccountActive && acc.Enabled && !acc.NeedsLogin && !acc.Locked
	}
	if canCheckSub(initAcc) {
		ui.Current().Post(func() {
			s.EnsureAccountSubscription(id, false)
		})
	}
	canSubMemo := item.Select(func(acc *accountSnap) bool { return canCheckSub(*acc) })
	ui.Watch(canSubMemo.Get, func(ready, wasReady bool) {
		if ready && !wasReady {
			s.EnsureAccountSubscription(id, false)
		}
	})
	syncSig := ui.NewSignal(initAcc.Enabled && initAcc.LibrarySync)
	appleSig := ui.NewSignal(initAcc.Enabled && initAcc.AppleLibrary)
	switchesMemo := item.Select(func(acc *accountSnap) [3]bool {
		return [3]bool{acc.Enabled, acc.LibrarySync, acc.AppleLibrary}
	})
	ui.Watch(switchesMemo.Get, func(v, _ [3]bool) {
		syncSig.Set(v[0] && v[1])
		appleSig.Set(v[0] && v[2])
	})
	enabledMemo := item.Select(func(acc *accountSnap) bool { return acc.Enabled })
	lockedMemo := item.Select(func(acc *accountSnap) bool { return acc.State == client.AccountActive && acc.Locked })
	subDisabled := func() bool { return !enabledMemo.Get() || lockedMemo.Get() }
	disabledBadgeMemo := item.Select(func(acc *accountSnap) bool {
		return acc.State == client.AccountActive && !acc.Enabled
	})

	type accStatusSnap struct {
		state              string
		enabled            bool
		locked             bool
		deviceLimitReached bool
		needsLogin         bool
	}
	statusKeyMemo := item.Select(func(acc *accountSnap) accStatusSnap {
		return accStatusSnap{
			state:              acc.State,
			enabled:            acc.Enabled,
			locked:             acc.Locked,
			deviceLimitReached: acc.DeviceLimitReached,
			needsLogin:         acc.NeedsLogin,
		}
	})
	labelMemo := item.Select(func(acc *accountSnap) string { return accountSnapLabel(*acc) })
	monoIDMemo := item.Select(func(acc *accountSnap) bool { return acc.Name == "" && acc.Region == "" })
	isDefaultMemo := item.Select(func(acc *accountSnap) bool { return acc.IsDefaultRow })
	subInfoMemo := item.Select(func(acc *accountSnap) struct {
		kind    uint8
		expNano int64
	} {
		if !acc.Enabled {
			return struct {
				kind    uint8
				expNano int64
			}{}
		}
		return struct {
			kind    uint8
			expNano int64
		}{kind: acc.SubKind, expNano: acc.SubExpiresNano}
	})
	manageMemo := item.Select(func(acc *accountSnap) bool {
		return acc.State == client.AccountActive && acc.Enabled && !acc.Locked && (acc.DeviceLimitReached || acc.NeedsLogin)
	})
	reloginMemo := item.Select(func(acc *accountSnap) bool { return acc.Enabled && !acc.Locked && acc.NeedsLogin })

	renderStatusDot := func(statusFn func() (style.Color, string, style.Color)) {
		stateText := func() string {
			_, st, _ := statusFn()
			return st
		}
		ui.Box().Label(stateText).Tooltip(stateText).Style(
			style.Width(8), style.Height(8), style.Radius(radiusFull), style.NoShrink(true),
			style.Background(func() style.Color {
				dot, _, _ := statusFn()
				return dot
			}),
		)
	}
	renderIdentity := func(statusFn func() (style.Color, string, style.Color), wrap bool) {
		ui.Row().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(8), style.Align(style.Center), style.Wrap(wrap)).Children(func() {
			ui.Text(labelMemo.Get).Style(
				style.FontSize(13), style.FontWeight(600),
				style.TextColor(func() style.Color {
					_, _, fg := statusFn()
					return fg
				}),
				style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0),
				style.Dynamic(func() style.Attr {
					if monoIDMemo.Get() {
						return style.Of(style.Font(MonoFont), style.FontSize(12))
					}
					return style.Of()
				}),
			)
			ui.Show(isDefaultMemo.Get, func() {
				uikit.Chip(locales.AccountDefault(), adaptiveInk.Accent).Style(style.NoShrink(true), style.Background(adaptiveInk.AccentSoft))
			})
			ui.Show(disabledBadgeMemo.Get, func() {
				uikit.Chip(locales.AccountStatusDisabled(), adaptiveInk.Faint).Style(style.NoShrink(true), style.Background(adaptiveInk.Wash))
			})
			ui.Show(lockedMemo.Get, func() {
				uikit.Chip(locales.AccountStatusLocked(), adaptiveInk.Warn).Style(style.NoShrink(true))
			})
			ui.Show(func() bool {
				_ = a.sig.appRuntime.Get()
				return lockedMemo.Get() && a.canManageLocalCredentials()
			}, func() {
				button(buttonPlain, locales.AccountResetAndSignIn(), nil).Label(func() string {
					return locales.AccountResetAndSignInFor(labelMemo.Get())
				}).OnClick(func() {
					acc := item.Peek()
					name := accountSnapLabel(acc)
					appleID := acc.Name
					a.openConfirm(&pendingChange{
						open:   true,
						danger: true,
						verb:   locales.AccountResetConfirmVerb(),
						title:  locales.AccountResetLockedTitle(name),
						body:   locales.AccountResetLockedBody(),
						apply: func() {
							a.Act.ResetLockedAccount(id, func(errText string) {
								if errText != "" {
									a.Store.AccountNotice(errText, true)
									a.Sync()
									return
								}
								a.openAccountLogin(appleID, false)
							})
						},
					})
				})
			})
			ui.DynamicOn(subInfoMemo.Get, func(sub struct {
				kind    uint8
				expNano int64
			}) {
				if sub.kind == accountSubNone {
					return
				}
				var label string
				var color style.Color
				switch sub.kind {
				case accountSubActive:
					label, color = locales.AccountSubActive(), adaptiveInk.OK
				case accountSubExpired:
					label, color = locales.AccountSubExpired(), adaptiveInk.Bad
				default:
					label, color = locales.AccountSubInactive(), adaptiveInk.Warn
				}
				c := uikit.Chip(label, color).Style(style.NoShrink(true))
				if sub.expNano != 0 {
					c.Tooltip(locales.AccountSubExpiresTip(time.Unix(0, sub.expNano).Local().Format("2006-01-02")))
				}
			})
			ui.Show(manageMemo.Get, func() {
				button(buttonPlain, locales.AccountManageDevices(), nil).Label(func() string {
					return locales.AccountManageDevicesFor(labelMemo.Get())
				}).OnClick(func() {
					acc := item.Peek()
					s.OpenDeviceSlots(id, accountSnapLabel(acc), acc.Name)
					a.Sync()
				})
			})
			ui.Show(func() bool {
				return reloginMemo.Get() && canAdd()
			}, func() {
				button(buttonPlain, locales.AccountLogInAgain(), nil).Label(func() string {
					return locales.AccountLogInAgainLabel(labelMemo.Get())
				}).OnClick(func() {
					acc := item.Peek()
					a.openAccountLogin(acc.Name, false)
				})
			})
		})
	}
	subOpacity := ui.LiveOpacity(func() float32 {
		if subDisabled() {
			return 0.35
		}
		return 1
	})
	subCursor := style.Cursor(func() style.CursorShape {
		if subDisabled() {
			return style.CursorDefault
		}
		return style.CursorPointer
	})
	renderSyncToggle := func() {
		syncOff := func() bool { return subDisabled() || a.librarySyncBusy() }
		uikit.Toggle("sync-"+id, syncSig, locales.AccountLibrarySyncFor(accountSnapLabel(initAcc))).
			Label(func() string {
				return locales.AccountLibrarySyncFor(labelMemo.Get())
			}).
			Disabled(syncOff).
			Style(subCursor).
			OnChange(func() {
				if syncOff() {
					acc := item.Peek()
					syncSig.Set(acc.Enabled && acc.LibrarySync)
					return
				}
				next := syncSig.Peek()
				if next && a.shouldGuideAccountLibrarySync(id) {
					syncSig.Set(false)
					a.openSyncGuide(syncGuideFromAccount, id)
					return
				}
				s.SetAccountLibrarySync(id, next)
				a.Sync()
			})
	}
	renderAppleToggle := func() {
		uikit.Toggle("apple-"+id, appleSig, locales.AccountAppleLibraryFor(accountSnapLabel(initAcc))).
			Label(func() string {
				return locales.AccountAppleLibraryFor(labelMemo.Get())
			}).
			Disabled(subDisabled).
			Style(subCursor).
			OnChange(func() {
				if subDisabled() {
					appleSig.Set(false)
					return
				}
				s.SetAccountAppleLibrary(id, appleSig.Peek())
				a.Sync()
			})
	}
	renderMore := func() {
		uikit.MoreIconButton("more-"+id, func(m *ui.Menu) {
			acc := item.Peek()
			name := accountSnapLabel(acc)
			first := acc.Default || acc.Position == 0
			if acc.Enabled {
				m.Item(locales.AccountDisable()).OnClick(func() {
					s.SetAccountEnabled(id, false)
					a.Sync()
				})
			} else {
				m.Item(locales.AccountEnable()).OnClick(func() {
					s.SetAccountEnabled(id, true)
					a.Sync()
				})
			}
			if acc.Enabled && !first && !acc.Locked {
				m.Item(locales.AccountMakeDefault()).OnClick(func() {
					s.SetDefaultAccount(id)
					a.Sync()
				})
			}
			if acc.State == client.AccountActive && !acc.Locked {
				m.Separator()
				m.Item(locales.AccountManageDevicesEllipsis()).OnClick(func() {
					s.OpenDeviceSlots(id, name, acc.Name)
					a.Sync()
				})
				if a.canManageLocalCredentials() {
					m.Item(locales.AccountExportCredentialsEllipsis()).OnClick(func() {
						a.openConfirm(&pendingChange{
							open:   true,
							danger: true,
							verb:   locales.ActionExport(),
							title:  locales.AccountExportTitle(name),
							body:   locales.AccountExportBody(),
							apply: func() {
								a.Act.ExportAccountBundle(id, acc.Name, func(savedName, errText string) {
									switch {
									case errText != "":
										a.Store.AccountNotice(errText, true)
									case savedName != "":
										a.Store.AccountNotice(locales.AccountExportSaved(savedName), false)
									}
									a.Sync()
								})
							},
						})
					})
				}
			}
			if !acc.Locked {
				m.Separator()
				m.Item(locales.AccountRemoveEllipsis()).OnClick(func() {
					a.openConfirm(&pendingChange{open: true, danger: true, verb: locales.ActionRemove(),
						title: locales.AccountRemoveTitle(name),
						body:  locales.AccountRemoveBody(),
						apply: func() { s.DeleteAccount(id, name) },
					})
				})
			}
		}).Label(func() string {
			return locales.AccountMoreActionsFor(labelMemo.Get())
		})
	}
	statusFn := func() (dot style.Color, state string, fg style.Color) {
		st := statusKeyMemo.Get()
		return accountStatusVisual(st.state, st.enabled, st.locked, st.deviceLimitReached, st.needsLogin)
	}
	ui.DynamicOn(a.isPhone, func(phone bool) {
		if phone {
			ui.Column().Key("account-"+id).Style(style.Width(style.Fill), style.Padding(12, 0), style.Gap(10)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
					renderStatusDot(statusFn)
					renderIdentity(statusFn, true)
					renderMore()
				})
				ui.Box().Style(
					style.Width(style.Fill),
					style.Columns(style.Repeat(2, style.Fr(1))),
					style.Gap(16),
					style.Padding(8, 0, 0, 0),
					style.BorderColor(adaptiveInk.Line), style.BorderWidth(1, 0, 0, 0),
					subOpacity,
				).Children(func() {
					ui.Row().Style(
						style.MinHeight(34), style.Gap(8),
						style.Align(style.Center), style.Justify(style.SpaceBetween), style.MinWidth(0),
					).Children(func() {
						ui.Text(locales.AccountLibrarySync()).Style(style.FontSize(12.5), style.FontWeight(550), style.TextColor(adaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
						renderSyncToggle()
					})
					ui.Row().Style(
						style.MinHeight(34), style.Gap(8),
						style.Align(style.Center), style.Justify(style.SpaceBetween), style.MinWidth(0),
					).Children(func() {
						ui.Text(locales.AccountAppleLibrary()).Style(style.FontSize(12.5), style.FontWeight(550), style.TextColor(adaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
						renderAppleToggle()
					})
				})
			})
			return
		}
		ui.Row().Key("account-"+id).Style(style.Height(52), style.Gap(12), style.Align(style.Center)).Children(func() {
			renderStatusDot(statusFn)
			renderIdentity(statusFn, false)
			ui.Row().Style(style.Width(accountSwitchWidth), style.Justify(style.Center), subOpacity).Children(renderSyncToggle)
			ui.Row().Style(style.Width(accountSwitchWidth), style.Justify(style.Center), subOpacity).Children(renderAppleToggle)
			renderMore()
		})
	})
}

// syncShown are the library sync's entries a view shows: those of the
// accounts whose switch is on, or the one account there is.
func syncShown(l *client.LibrarySync) []client.LibrarySyncAccount {
	if l == nil {
		return nil
	}
	if len(l.Accounts) == 1 {
		return l.Accounts
	}
	var on []client.LibrarySyncAccount
	for _, e := range l.Accounts {
		if e.Enabled {
			on = append(on, e)
		}
	}
	return on
}

// syncText is an account's last pass of the library sync in a few words.
func syncText(e client.LibrarySyncAccount) string {
	switch {
	case e.LastError != "":
		return e.LastError
	case e.LastPollAt == nil:
		return locales.AccountNotPolledYet()
	case e.LastSubmitted == 0:
		return locales.AccountLastPassNothing(format.Clock(*e.LastPollAt))
	}
	return locales.AccountLastPassQueued(format.Clock(*e.LastPollAt), locales.CountAlbums(e.LastSubmitted))
}

// syncLabel names a library sync entry's account.
func syncLabel(e client.LibrarySyncAccount) string {
	return region.Label(e.Name, e.Region, e.AccountID)
}

func (a *App) syncAccountCanReset(accountID string) bool {
	if a.computeLocalAccountMissing() {
		return false
	}
	for _, acc := range a.Store.Server.Accounts {
		if acc.ID == accountID {
			return isUsableLocalAccount(acc)
		}
	}
	return true
}

// syncAccounts is the library sync section's line per account, with Start
// over for an account that has seen albums.
func (a *App) syncAccounts() {
	ui.DynamicOn(func() string {
		_ = a.sig.revServer.Get()
		shown := syncShown(a.Store.Server.Sync)
		var sb strings.Builder
		for _, e := range shown {
			sb.WriteString(e.AccountID)
			sb.WriteByte(':')
			sb.WriteString(syncLabel(e))
			sb.WriteByte(':')
			sb.WriteString(syncText(e))
			sb.WriteByte(':')
			if e.AnchorSize > 0 {
				sb.WriteByte('1')
			} else {
				sb.WriteByte('0')
			}
			if a.syncAccountCanReset(e.AccountID) {
				sb.WriteByte('1')
			} else {
				sb.WriteByte('0')
			}
			sb.WriteByte(':')
			sb.WriteString(e.LastError)
			sb.WriteByte(';')
		}
		return sb.String()
	}, func(sig string) {
		if sig == "" {
			return
		}
		shown := syncShown(a.Store.Server.Sync)
		startOver := func(e client.LibrarySyncAccount) {
			id := e.AccountID
			body := locales.AccountSyncResetBody()
			if len(shown) > 1 {
				body = locales.AccountSyncResetAccountBody(syncLabel(e))
			}
			a.openConfirm(&pendingChange{open: true,
				title: locales.AccountSyncResetTitle(), verb: locales.ActionStartOver(), danger: true,
				body:  body,
				apply: func() { a.Store.ResetLibrarySync(id) },
			})
		}
		if len(shown) == 0 {
			return
		}
		settingsGroup("sync-accounts", func() {
			for _, entry := range shown {
				e := entry
				canReset := a.syncAccountCanReset(e.AccountID)
				ui.DynamicOn(a.isPhone, func(phone bool) {
					col := adaptiveInk.Muted
					if e.LastError != "" {
						col = adaptiveInk.Bad
					}
					anchored := e.AnchorSize > 0
					if phone {
						ui.Column().Key("sync-"+e.AccountID).Style(style.Width(style.Fill), style.Padding(10, 0), style.Gap(6)).Children(func() {
							ui.Text(syncLabel(e)).Style(style.FontSize(13), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
							ui.Text(syncText(e)).Style(style.FontSize(12), style.TextColor(col), style.LineHeight(1.4))
							if anchored {
								ui.Row().Style(style.Justify(style.End)).Children(func() {
									b := uikit.ButtonOff(buttonGhost, locales.ActionStartOverEllipsis(), nil, !canReset).Label(locales.AccountStartOverFor(syncLabel(e)))
									if canReset {
										b.OnClick(func() { startOver(e) })
									}
								})
							}
						})
						return
					}
					ui.Row().Key("sync-"+e.AccountID).Style(style.Height(48), style.Gap(12), style.Align(style.Center)).Children(func() {
						ui.Text(syncLabel(e)).Style(style.FontSize(13), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
						ui.Text(syncText(e)).Style(style.FontSize(12), style.TextColor(col), style.Grow(1), style.Basis(0), style.MinWidth(0), style.TextAlign(style.End), style.SingleLine(true), style.Ellipsis("…"))
						// Every row keeps the button's room, so the lines end in a
						// column.
						b := uikit.ButtonOff(buttonGhost, locales.ActionStartOverEllipsis(), nil, !anchored || !canReset).Label(locales.AccountStartOverFor(syncLabel(e)))
						if !anchored {
							b.Style(style.Invisible(true))
						} else if canReset {
							b.OnClick(func() { startOver(e) })
						}
					})
				})
			}
		})
	})
}

// syncFoot is the library sync tile's last line: one account's last pass,
// or, of several, the first error, else the latest pass and what they
// queued in it.
func syncFoot(shown []client.LibrarySyncAccount) string {
	switch len(shown) {
	case 0:
		return locales.AccountSyncOffAll()
	case 1:
		return syncText(shown[0])
	}
	var last *time.Time
	queued := 0
	for _, e := range shown {
		if e.LastError != "" {
			return syncLabel(e) + ": " + e.LastError
		}
		if e.LastPollAt != nil && (last == nil || e.LastPollAt.After(*last)) {
			last = e.LastPollAt
		}
		queued += e.LastSubmitted
	}
	n := locales.CountAccounts(len(shown))
	switch {
	case last == nil:
		return locales.AccountSyncCountNotPolled(n)
	case queued == 0:
		return locales.AccountSyncCountNothing(n, format.Clock(*last))
	}
	return locales.AccountSyncCountQueued(n, format.Clock(*last), locales.CountAlbums(queued))
}
