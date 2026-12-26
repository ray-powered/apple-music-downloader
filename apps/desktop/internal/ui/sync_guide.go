package ui

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

type syncGuideSource int

const (
	syncGuideFromMaster syncGuideSource = iota
	syncGuideFromAccount
)

// syncGuideState holds the open library-sync onboarding confirmation sheet.
type syncGuideState struct {
	source     syncGuideSource
	accountID  string
	selected   map[string]bool
	alsoMaster bool
	startMode  int // 0 = start fresh (reset stale anchors), 1 = continue from last checkpoint
	open       bool
}

func (a *App) syncAnchorSize(accountID string) int {
	sv := &a.Store.Server
	if sv.Sync == nil {
		return 0
	}
	for _, e := range sv.Sync.Accounts {
		if e.AccountID == accountID {
			return e.AnchorSize
		}
	}
	return 0
}

func (a *App) masterLibrarySyncEnabled() (on, known bool) {
	cf := &a.Store.Config
	if cf.Values == nil {
		return false, false
	}
	v, _ := cf.Value("library_sync.enabled").(bool)
	return v, true
}

func (a *App) activeAccounts() []client.Account {
	var out []client.Account
	for _, acc := range a.Store.Server.Accounts {
		if acc.State == client.AccountActive && isUsableLocalAccount(acc) {
			out = append(out, acc)
		}
	}
	return out
}

// shouldGuideAccountLibrarySync reports whether turning on Library sync for
// account id should open the onboarding/confirmation dialog: always when the
// account holds an existing checkpoint (backfill risk), when the master switch
// is currently off, or when no account has Library sync enabled yet.
func (a *App) shouldGuideAccountLibrarySync(id string) bool {
	if a.syncAnchorSize(id) > 0 {
		return true
	}
	if masterOn, known := a.masterLibrarySyncEnabled(); known && !masterOn {
		return true
	}
	for _, acc := range a.activeAccounts() {
		if acc.LibrarySync {
			return false
		}
	}
	return true
}

func (a *App) syncGuideLegacyUnlisted() bool {
	if a.Store == nil || a.Store.Server.Accounts != nil || a.Store.Server.Wrapper == nil {
		return false
	}
	w := a.Store.Server.Wrapper
	return w.LoggedIn && (w.Remote == nil || !w.Remote.Active)
}

func (a *App) syncGuideTargetValid(g *syncGuideState) bool {
	if g == nil || a.Store == nil {
		return false
	}
	active := a.activeAccounts()
	if g.source == syncGuideFromAccount {
		return g.accountID != "" && slices.ContainsFunc(active, func(acc client.Account) bool { return acc.ID == g.accountID })
	}
	return len(active) > 0 || a.syncGuideLegacyUnlisted()
}

// openSyncGuide opens the library-sync onboarding confirmation sheet.
func (a *App) openSyncGuide(source syncGuideSource, accountID string) {
	if a.Store == nil || a.Store.LibrarySyncEnabling() {
		return
	}
	f := &a.set
	f.ensureSignals()
	selected := map[string]bool{}
	active := a.activeAccounts()
	switch source {
	case syncGuideFromAccount:
		if accountID == "" || !slices.ContainsFunc(active, func(acc client.Account) bool { return acc.ID == accountID }) {
			return
		}
		selected[accountID] = true
	default:
		if len(active) == 0 && !a.syncGuideLegacyUnlisted() {
			return
		}
		anyOn := false
		for _, acc := range active {
			if acc.LibrarySync {
				selected[acc.ID] = true
				anyOn = true
			}
		}
		if !anyOn && len(active) > 0 {
			selected[active[0].ID] = true
		}
	}
	masterOn, known := a.masterLibrarySyncEnabled()
	g := &syncGuideState{
		source:     source,
		accountID:  accountID,
		selected:   selected,
		alsoMaster: source == syncGuideFromAccount && known && !masterOn,
		startMode:  0, // safe default: start fresh from now
		open:       true,
	}
	f.syncGuide = g
	a.Sync()
	f.syncGuideOpen.Set(true)
}

func (a *App) closeSyncGuide() {
	a.set.dismissSyncGuide()
	a.Sync()
}

func (f *settingsForm) dismissSyncGuide() {
	if f.syncGuide != nil {
		f.syncGuide.open = false
		f.syncGuide = nil
	}
	if f.syncGuideOpen != nil {
		f.syncGuideOpen.Set(false)
	}
}

// syncGuideDialog guides users when turning on or resuming Library sync so they
// understand that existing library items are not downloaded automatically, can
// coordinate master & account switches together, and choose safely when a
// previous checkpoint exists.
func (a *App) syncGuideDialog() {
	f := &a.set
	f.ensureSignals()
	ui.Watch(func() bool {
		g := a.sig.syncGuide.Get()
		return g != nil && g.open
	}, func(open, _ bool) {
		f.syncGuideOpen.Set(open)
	})
	ui.Watch(f.syncGuideOpen.Get, func(open, prev bool) {
		if prev && !open && f.syncGuide != nil {
			f.syncGuide.open = false
			f.syncGuide = nil
			a.Sync()
		}
	})
	ui.Watch(func() bool {
		g := a.sig.syncGuide.Get()
		if g == nil || !g.open {
			return false
		}
		_ = a.sig.revServer.Get()
		return !a.syncGuideTargetValid(g)
	}, func(invalid, _ bool) {
		if invalid {
			f.syncGuideOpen.Set(false)
		}
	})
	a.dialogBase(f.syncGuideOpen, func(_, panel ui.Element) {
		panel.Key("sync-guide").Label(locales.SyncGuideTitle()).Style(a.dialogWidth(460), style.Gap(16))
		ui.DynamicOn(a.sig.syncGuide.Get, func(g *syncGuideState) {
			if g == nil {
				return
			}
			selTick := ui.NewSignal(uint64(0))
			alsoMasterSig := ui.NewSignal(g.alsoMaster)
			startModeSig := ui.NewSignal(g.startMode)
			ui.Watch(alsoMasterSig.Get, func(v, _ bool) { g.alsoMaster = v })
			ui.Watch(startModeSig.Get, func(v, _ int) { g.startMode = v })

			selectedIDs := func() []string {
				_ = a.sig.revServer.Get()
				_ = selTick.Get()
				return a.syncGuideAffectedIDs(g, false)
			}
			hasStaleAnchor := func() bool {
				_ = a.sig.revServer.Get()
				_ = a.sig.revConfig.Get()
				_ = selTick.Get()
				masterOn, _ := a.masterLibrarySyncEnabled()
				willEnableMaster := g.source == syncGuideFromMaster || (alsoMasterSig.Get() && !masterOn)
				for _, id := range a.syncGuideAffectedIDs(g, willEnableMaster) {
					if a.syncAnchorSize(id) > 0 {
						return true
					}
				}
				return false
			}

			// Tier 1: Title + concise subtitle grouped tightly (matches libraryBulkDownloadDialog).
			ui.Column().Style(style.Gap(5)).Children(func() {
				ui.Text(func() string {
					if hasStaleAnchor() {
						return locales.SyncGuideResumeTitle()
					}
					return locales.SyncGuideTitle()
				}).Style(style.FontSize(15.5), style.FontWeight(650))
				ui.Text(locales.SyncGuideHowItWorks()).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.45))
			})

			// Tier 2: Hairline-delimited account list or master-switch row (no nested cards or pills).
			activeKey := func() string {
				_ = a.sig.revServer.Get()
				if g.source != syncGuideFromMaster {
					return ""
				}
				var sb strings.Builder
				for _, acc := range a.activeAccounts() {
					sb.WriteString(acc.ID)
					sb.WriteByte(0)
					sb.WriteString(accountLabel(acc))
					sb.WriteByte('\n')
				}
				return sb.String()
			}
			showMasterRow := func() bool {
				_ = a.sig.revConfig.Get()
				masterOn, masterKnown := a.masterLibrarySyncEnabled()
				return g.source == syncGuideFromAccount && masterKnown && !masterOn
			}

			ui.DynamicOn(activeKey, func(key string) {
				if key == "" {
					return
				}
				ui.Column().Style(style.Gap(8)).Children(func() {
					uikit.Label(locales.SyncGuideAccountsLabel())
					ui.Column().Key("sync-guide-accounts").Style(
						style.BorderWidth(1, 0, 1, 0), style.BorderColor(adaptiveInk.Line),
					).Dividers(style.Rule{Width: 1, Color: adaptiveInk.Line}).Children(func() {
						for _, account := range a.activeAccounts() {
							acc := account
							accSig := ui.NewSignal(g.selected[acc.ID])
							name := accountLabel(acc)
							ui.Row().Key("guide-acc-"+acc.ID).Style(style.Height(42), style.Gap(10), style.Align(style.Center)).Children(func() {
								ui.Text(name).Style(style.FontSize(13), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.Shrink(1), style.MinWidth(0))
								ui.Show(func() bool {
									_ = a.sig.revServer.Get()
									_ = a.sig.revConfig.Get()
									return a.syncAnchorSize(acc.ID) > 0
								}, func() {
									ui.Text(locales.SyncGuideHasAnchorBadge()).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(adaptiveInk.Warn), style.SingleLine(true), style.NoShrink(true))
								})
								uikit.Toggle("guide-toggle-"+acc.ID, accSig, name).Style(style.NoShrink(true)).OnChange(func() {
									g.selected[acc.ID] = accSig.Peek()
									selTick.Set(selTick.Peek() + 1)
								})
							})
						}
					})
				})
			})

			ui.Show(showMasterRow, func() {
				ui.Row().Key("sync-guide-master-row").Style(
					style.BorderWidth(1, 0, 1, 0), style.BorderColor(adaptiveInk.Line),
					style.Padding(12, 0), style.Gap(12), style.Align(style.Center),
				).Children(func() {
					ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
						ui.Text(locales.SyncGuideAlsoEnableMaster()).Style(style.FontSize(13), style.FontWeight(600))
						ui.Text(locales.SyncGuideAlsoEnableMasterHelp()).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.4))
					})
					uikit.Toggle("sync-guide-master", alsoMasterSig, locales.SyncGuideAlsoEnableMaster()).Style(style.NoShrink(true))
				})
			})

			// Tier 2b: Starting-point choice whenever any affected account has a saved checkpoint.
			ui.Show(hasStaleAnchor, func() {
				ui.Column().Key("sync-guide-stale").Style(
					style.Gap(8),
					style.BorderColor(adaptiveInk.Line),
					style.Dynamic(func() style.Attr {
						if activeKey() == "" && !showMasterRow() {
							return style.Of(style.BorderWidth(1, 0, 1, 0), style.Padding(14, 0, 14, 0))
						}
						return style.Of(style.BorderWidth(0, 0, 1, 0), style.Padding(0, 0, 14, 0))
					}),
					a.revealMotion(),
				).Children(func() {
					uikit.Label(locales.SyncGuideStaleTitle())
					ui.DynamicOn(a.isPhone, func(phone bool) {
						renderSeg := func() {
							uikit.Segmented("sync-guide-start", startModeSig, []string{
								locales.SyncGuideStartFresh(),
								locales.SyncGuideContinueOld(),
							}, nil)
						}
						if phone {
							uikit.ScrollXStrip("sync-guide-start-scroll", renderSeg).Style(style.Width(style.Fill))
							return
						}
						ui.Row().Children(renderSeg)
					})
					ui.Text(func() string {
						if startModeSig.Get() == 0 {
							return locales.SyncGuideStartFreshDesc()
						}
						return locales.SyncGuideContinueOldDesc()
					}).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.4))
				})
			})

			// Tier 3: Footer actions.
			ui.Row().Style(style.Gap(8), style.Wrap(true), style.Justify(style.End), style.Padding(2, 0, 0, 0)).Children(func() {
				button(buttonPlain, locales.ActionCancel(), nil).OnClick(func() {
					a.closeSyncGuide()
				})
				button(buttonPrimary, locales.SyncGuideConfirm(), nil).Disabled(func() bool {
					if a.librarySyncBusy() || !a.syncGuideTargetValid(g) {
						return true
					}
					return g.source == syncGuideFromMaster && len(selectedIDs()) == 0 && !a.syncGuideLegacyUnlisted()
				}).OnClick(func() {
					a.applySyncGuide(g)
					a.closeSyncGuide()
				})
			})
		})
	})
}

// syncGuideAffectedIDs returns every active account that will be polling once
// g is confirmed. When triggered from an account row with master-switch
// coordination enabled, other active accounts whose LibrarySync switch is
// already on will also start polling and must be included in stale-checkpoint
// checks and resets.
func (a *App) syncGuideAffectedIDs(g *syncGuideState, willEnableMaster bool) []string {
	var ids []string
	active := a.activeAccounts()
	switch g.source {
	case syncGuideFromAccount:
		if g.accountID != "" && g.selected[g.accountID] && slices.ContainsFunc(active, func(acc client.Account) bool { return acc.ID == g.accountID }) {
			ids = append(ids, g.accountID)
		}
		if willEnableMaster {
			for _, acc := range active {
				if acc.LibrarySync && !slices.Contains(ids, acc.ID) {
					ids = append(ids, acc.ID)
				}
			}
		}
	default:
		for _, acc := range active {
			if g.selected[acc.ID] {
				ids = append(ids, acc.ID)
			}
		}
	}
	return ids
}

func (a *App) applySyncGuide(g *syncGuideState) {
	if g == nil || !g.open || a.set.syncGuide != g || a.Store == nil || a.Store.LibrarySyncEnabling() || !a.syncGuideTargetValid(g) {
		return
	}
	var enableAccounts, disableAccounts, resetAccounts []string
	resetStale := g.startMode == 0
	masterOn, _ := a.masterLibrarySyncEnabled()
	enableMaster := g.source == syncGuideFromMaster || (g.alsoMaster && !masterOn)

	switch g.source {
	case syncGuideFromAccount:
		if g.accountID != "" {
			enableAccounts = append(enableAccounts, g.accountID)
		}
	default:
		selectedCount := 0
		for _, acc := range a.activeAccounts() {
			want := g.selected[acc.ID]
			if want {
				selectedCount++
				if !acc.LibrarySync {
					enableAccounts = append(enableAccounts, acc.ID)
				}
			} else if acc.LibrarySync {
				disableAccounts = append(disableAccounts, acc.ID)
			}
		}
		if selectedCount == 0 && !a.syncGuideLegacyUnlisted() {
			return
		}
	}
	g.open = false
	if resetStale {
		for _, id := range a.syncGuideAffectedIDs(g, enableMaster) {
			if a.syncAnchorSize(id) > 0 {
				resetAccounts = append(resetAccounts, id)
			}
		}
	}

	a.Store.EnableLibrarySync(enableMaster, enableAccounts, disableAccounts, resetAccounts)
}
