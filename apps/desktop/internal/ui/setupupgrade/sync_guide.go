package setupupgrade

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

type SyncGuideSource int

const (
	SyncGuideFromMaster SyncGuideSource = iota
	SyncGuideFromAccount
)

// SyncGuideState holds the open library-sync onboarding confirmation sheet.
type SyncGuideState struct {
	source     SyncGuideSource
	accountID  string
	Selected   map[string]bool
	alsoMaster bool
	startMode  int // 0 = start fresh (reset stale anchors), 1 = continue from last checkpoint
	Open       bool
}

func (a View) syncAnchorSize(accountID string) int {
	sv := &a.Store().Server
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

func (a View) masterLibrarySyncEnabled() (on, known bool) {
	cf := &a.Store().Config
	if cf.Values == nil {
		return false, false
	}
	v, _ := cf.Value("library_sync.enabled").(bool)
	return v, true
}

func (a View) activeAccounts() []client.Account {
	var out []client.Account
	for _, acc := range a.Store().Server.Accounts {
		if acc.State == client.AccountActive && uikit.IsUsableLocalAccount(acc) {
			out = append(out, acc)
		}
	}
	return out
}

// ShouldGuideAccountLibrarySync reports whether turning on Library sync for
// account id should open the onboarding/confirmation dialog: always when the
// account holds an existing checkpoint (backfill risk), when the master switch
// is currently off, or when no account has Library sync enabled yet.
func (a View) ShouldGuideAccountLibrarySync(id string) bool {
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

func (a View) syncGuideLegacyUnlisted() bool {
	if a.Store() == nil || a.Store().Server.Accounts != nil || a.Store().Server.Wrapper == nil {
		return false
	}
	w := a.Store().Server.Wrapper
	return w.LoggedIn && (w.Remote == nil || !w.Remote.Active)
}

func (a View) syncGuideTargetValid(g *SyncGuideState) bool {
	if g == nil || a.Store() == nil {
		return false
	}
	active := a.activeAccounts()
	if g.source == SyncGuideFromAccount {
		return g.accountID != "" && slices.ContainsFunc(active, func(acc client.Account) bool { return acc.ID == g.accountID })
	}
	return len(active) > 0 || a.syncGuideLegacyUnlisted()
}

// OpenSyncGuide opens the library-sync onboarding confirmation sheet.
func (a View) OpenSyncGuide(source SyncGuideSource, accountID string) {
	if a.Store() == nil || a.Store().LibrarySyncEnabling() {
		return
	}
	f := a.Guide()
	a.EnsureSettingsSignals()
	selected := map[string]bool{}
	active := a.activeAccounts()
	switch source {
	case SyncGuideFromAccount:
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
	g := &SyncGuideState{
		source:     source,
		accountID:  accountID,
		Selected:   selected,
		alsoMaster: source == SyncGuideFromAccount && known && !masterOn,
		startMode:  0, // safe default: start fresh from now
		Open:       true,
	}
	f.SyncGuide = g
	a.Sync()
	f.SyncGuideOpen.Set(true)
}

func (a View) closeSyncGuide() {
	a.Guide().DismissSyncGuide()
	a.Sync()
}

func (f *GuideFields) DismissSyncGuide() {
	if f.SyncGuide != nil {
		f.SyncGuide.Open = false
		f.SyncGuide = nil
	}
	if f.SyncGuideOpen != nil {
		f.SyncGuideOpen.Set(false)
	}
}

// SyncGuideDialog guides users when turning on or resuming Library sync so they
// understand that existing library items are not downloaded automatically, can
// coordinate master & account switches together, and choose safely when a
// previous checkpoint exists.
func (a View) SyncGuideDialog() {
	f := a.Guide()
	a.EnsureSettingsSignals()
	ui.Watch(func() bool {
		g := a.SyncGuide().Get()
		return g != nil && g.Open
	}, func(open, _ bool) {
		f.SyncGuideOpen.Set(open)
	})
	ui.Watch(f.SyncGuideOpen.Get, func(open, prev bool) {
		if prev && !open && f.SyncGuide != nil {
			f.SyncGuide.Open = false
			f.SyncGuide = nil
			a.Sync()
		}
	})
	ui.Watch(func() bool {
		g := a.SyncGuide().Get()
		if g == nil || !g.Open {
			return false
		}
		_ = a.RevServer().Get()
		return !a.syncGuideTargetValid(g)
	}, func(invalid, _ bool) {
		if invalid {
			f.SyncGuideOpen.Set(false)
		}
	})
	a.DialogBase(f.SyncGuideOpen, func(_, panel ui.Element) {
		panel.Key("sync-guide").Label(locales.SyncGuideTitle()).Style(a.DialogWidth(460), style.Gap(16))
		ui.DynamicOn(a.SyncGuide().Get, func(g *SyncGuideState) {
			if g == nil {
				return
			}
			selTick := ui.NewSignal(uint64(0))
			alsoMasterSig := ui.NewSignal(g.alsoMaster)
			startModeSig := ui.NewSignal(g.startMode)
			ui.Watch(alsoMasterSig.Get, func(v, _ bool) { g.alsoMaster = v })
			ui.Watch(startModeSig.Get, func(v, _ int) { g.startMode = v })

			selectedIDs := func() []string {
				_ = a.RevServer().Get()
				_ = selTick.Get()
				return a.syncGuideAffectedIDs(g, false)
			}
			hasStaleAnchor := func() bool {
				_ = a.RevServer().Get()
				_ = a.RevConfig().Get()
				_ = selTick.Get()
				masterOn, _ := a.masterLibrarySyncEnabled()
				willEnableMaster := g.source == SyncGuideFromMaster || (alsoMasterSig.Get() && !masterOn)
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
				ui.Text(locales.SyncGuideHowItWorks()).Style(style.FontSize(12.5), style.TextColor(uitheme.AdaptiveInk.Muted), style.LineHeight(1.45))
			})

			// Tier 2: Hairline-delimited account list or master-switch row (no nested cards or pills).
			activeKey := func() string {
				_ = a.RevServer().Get()
				if g.source != SyncGuideFromMaster {
					return ""
				}
				var sb strings.Builder
				for _, acc := range a.activeAccounts() {
					sb.WriteString(acc.ID)
					sb.WriteByte(0)
					sb.WriteString(uikit.AccountLabel(acc))
					sb.WriteByte('\n')
				}
				return sb.String()
			}
			showMasterRow := func() bool {
				_ = a.RevConfig().Get()
				masterOn, masterKnown := a.masterLibrarySyncEnabled()
				return g.source == SyncGuideFromAccount && masterKnown && !masterOn
			}

			ui.DynamicOn(activeKey, func(key string) {
				if key == "" {
					return
				}
				ui.Column().Style(style.Gap(8)).Children(func() {
					uikit.Label(locales.SyncGuideAccountsLabel())
					ui.Column().Key("sync-guide-accounts").Style(
						style.BorderWidth(1, 0, 1, 0), style.BorderColor(uitheme.AdaptiveInk.Line),
					).Dividers(style.Rule{Width: 1, Color: uitheme.AdaptiveInk.Line}).Children(func() {
						for _, account := range a.activeAccounts() {
							acc := account
							accSig := ui.NewSignal(g.Selected[acc.ID])
							name := uikit.AccountLabel(acc)
							ui.Row().Key("guide-acc-"+acc.ID).Style(style.Height(42), style.Gap(10), style.Align(style.Center)).Children(func() {
								ui.Text(name).Style(style.FontSize(13), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.Shrink(1), style.MinWidth(0))
								ui.Show(func() bool {
									_ = a.RevServer().Get()
									_ = a.RevConfig().Get()
									return a.syncAnchorSize(acc.ID) > 0
								}, func() {
									ui.Text(locales.SyncGuideHasAnchorBadge()).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(uitheme.AdaptiveInk.Warn), style.SingleLine(true), style.NoShrink(true))
								})
								uikit.Toggle("guide-toggle-"+acc.ID, accSig, name).Style(style.NoShrink(true)).OnChange(func() {
									g.Selected[acc.ID] = accSig.Peek()
									selTick.Set(selTick.Peek() + 1)
								})
							})
						}
					})
				})
			})

			ui.Show(showMasterRow, func() {
				ui.Row().Key("sync-guide-master-row").Style(
					style.BorderWidth(1, 0, 1, 0), style.BorderColor(uitheme.AdaptiveInk.Line),
					style.Padding(12, 0), style.Gap(12), style.Align(style.Center),
				).Children(func() {
					ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
						ui.Text(locales.SyncGuideAlsoEnableMaster()).Style(style.FontSize(13), style.FontWeight(600))
						ui.Text(locales.SyncGuideAlsoEnableMasterHelp()).Style(style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.Muted), style.LineHeight(1.4))
					})
					uikit.Toggle("sync-guide-master", alsoMasterSig, locales.SyncGuideAlsoEnableMaster()).Style(style.NoShrink(true))
				})
			})

			// Tier 2b: Starting-point choice whenever any affected account has a saved checkpoint.
			ui.Show(hasStaleAnchor, func() {
				ui.Column().Key("sync-guide-stale").Style(
					style.Gap(8),
					style.BorderColor(uitheme.AdaptiveInk.Line),
					style.Dynamic(func() style.Attr {
						if activeKey() == "" && !showMasterRow() {
							return style.Of(style.BorderWidth(1, 0, 1, 0), style.Padding(14, 0, 14, 0))
						}
						return style.Of(style.BorderWidth(0, 0, 1, 0), style.Padding(0, 0, 14, 0))
					}),
					a.RevealMotion(),
				).Children(func() {
					uikit.Label(locales.SyncGuideStaleTitle())
					ui.DynamicOn(a.IsPhone, func(phone bool) {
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
					}).Style(style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.Muted), style.LineHeight(1.4))
				})
			})

			// Tier 3: Footer actions.
			ui.Row().Style(style.Gap(8), style.Wrap(true), style.Justify(style.End), style.Padding(2, 0, 0, 0)).Children(func() {
				uikit.Button(uikit.ButtonPlain, locales.ActionCancel(), nil).OnClick(func() {
					a.closeSyncGuide()
				})
				uikit.Button(uikit.ButtonPrimary, locales.SyncGuideConfirm(), nil).Disabled(func() bool {
					if a.LibrarySyncBusy() || !a.syncGuideTargetValid(g) {
						return true
					}
					return g.source == SyncGuideFromMaster && len(selectedIDs()) == 0 && !a.syncGuideLegacyUnlisted()
				}).OnClick(func() {
					a.ApplySyncGuide(g)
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
func (a View) syncGuideAffectedIDs(g *SyncGuideState, willEnableMaster bool) []string {
	var ids []string
	active := a.activeAccounts()
	switch g.source {
	case SyncGuideFromAccount:
		if g.accountID != "" && g.Selected[g.accountID] && slices.ContainsFunc(active, func(acc client.Account) bool { return acc.ID == g.accountID }) {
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
			if g.Selected[acc.ID] {
				ids = append(ids, acc.ID)
			}
		}
	}
	return ids
}

func (a View) ApplySyncGuide(g *SyncGuideState) {
	if g == nil || !g.Open || a.Guide().SyncGuide != g || a.Store() == nil || a.Store().LibrarySyncEnabling() || !a.syncGuideTargetValid(g) {
		return
	}
	var enableAccounts, disableAccounts, resetAccounts []string
	resetStale := g.startMode == 0
	masterOn, _ := a.masterLibrarySyncEnabled()
	enableMaster := g.source == SyncGuideFromMaster || (g.alsoMaster && !masterOn)

	switch g.source {
	case SyncGuideFromAccount:
		if g.accountID != "" {
			enableAccounts = append(enableAccounts, g.accountID)
		}
	default:
		selectedCount := 0
		for _, acc := range a.activeAccounts() {
			want := g.Selected[acc.ID]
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
	g.Open = false
	if resetStale {
		for _, id := range a.syncGuideAffectedIDs(g, enableMaster) {
			if a.syncAnchorSize(id) > 0 {
				resetAccounts = append(resetAccounts, id)
			}
		}
	}

	a.Store().EnableLibrarySync(enableMaster, enableAccounts, disableAccounts, resetAccounts)
}

// GuideFields keeps the dialog and its visibility signal with the settings form.
type GuideFields struct {
	SyncGuide     *SyncGuideState
	SyncGuideOpen *ui.Signal[bool]
}
