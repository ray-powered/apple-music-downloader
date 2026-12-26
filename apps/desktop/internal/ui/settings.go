package ui

import (
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/updater"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

// settingsForm is the Settings screen's state between frames.
type settingsForm struct {
	// page is the section the navigation marks: "" for the status board, a
	// section of the backend, or one of the app's own. The
	// sections run as one page; page follows its scroll.
	page string
	// tops are the sections' tops in the window, and areaTop the scroll
	// area's, as the last frame laid them out at scroll laidY.
	tops    map[string]float32
	areaTop float32
	laidY   float32
	// pin is a section held at the top until the user scrolls (while pinSet
	// is true, allowing "" to pin Status), while the sections above it may
	// still grow as their state arrives; pinY is where it put the scroll last.
	// gliding is a navigation click's smooth scroll to it, which glideTo is
	// the end of.
	pin        string
	pinSet     bool
	pinY       float32
	pinPending bool
	// pinOff is how far below the pinned section's top the page stays: 0
	// for the navigation's pin, where the user had scrolled for a pin that
	// holds their place across a reconnect.
	pinOff float32
	// pinMax is the scroll's end when the pin last placed it: a scroll that
	// moved because the page's length changed is not the user's.
	pinMax       float32
	gliding      bool
	glidePending bool
	// full is whether the backend's sections were all laid out with what it
	// read, the last frame; a change (a reconnect drops them and brings them
	// back) pins the section the user is in, so the page keeps its place.
	full, laid bool
	glideTo    float32
	// draft holds the app's connection settings until Apply, since
	// applying them connects again. syncedRemoteURL tracks the last live
	// RemoteURL absorbed from a.Settings so external switches (Setup) replace
	// the draft while cancelling Setup or unrelated edits keep unsaved text.
	loaded          bool
	draft           mode.Settings
	syncedRemoteURL string
	theme           int
	testing         bool
	testSeq         uint64
	// testFrom is when the running test started.
	testFrom     time.Time
	checks       []mode.Check
	tested       string
	testedChecks map[string][]mode.Check
	testedSeq    map[string]uint64
	inFlight     map[string]int
	edit         fieldEdit
	login        loginForm
	order        orderDrag
	codecField   *configField
	drmOrder     drmOrderDrag
	// syncGuide is the open library-sync onboarding confirmation sheet.
	syncGuide *syncGuideState
	// flacMigratePrompt shows an inline migration-guide shortcut under
	// download.lossless_format after switching from ALAC to FLAC in this
	// Settings session until dismissed or switched back to ALAC.
	flacMigratePrompt bool
	// flacPNGWarnDismissed hides the inline FLAC + PNG cover warning for the
	// current Settings session until the user changes a related setting.
	flacPNGWarnDismissed bool
	// alacRepairPromptDismissed hides the inline ALAC repair banner until re-enabled.
	alacRepairPromptDismissed bool
	// cdnOptOpen expands the inline Apple media CDN edge optimizer drawer
	// beneath download.media_cdn_ip; cdnOptNodesOpen expands the raw node table.
	cdnOptOpen             bool
	cdnOptRetried          bool
	cdnOptNodesOpen        bool
	cdnOptAlternativesOpen bool
	// Diagnostic bundle export state in Settings -> Logs.
	exporting        bool
	exportSince      time.Time
	exportPath       string
	exportErr        string
	exportCopiedPath string
	exportCopiedAt   time.Time
	// Portable configuration export/import state in Settings -> Server.
	cfgExporting    bool
	cfgExportSince  time.Time
	cfgImporting    bool
	cfgImportSince  time.Time
	cfgFeedback     string
	cfgFeedbackTone int // 0=none, 1=ok, 2=warn, 3=bad
	// Desktop-bundled `amdl` CLI install state in Settings -> Appearance.
	cliBusy       bool
	cliBusyAction string
	cliErr        string
	// Bundled macOS Share Extension toggle state in Settings -> Appearance.
	shareExtBusy       bool
	shareExtBusyEnable bool
	shareExtErr        string
	cliCopiedAt        time.Time
	// Legacy Wrapper / Native Lite account import state in Settings -> Migrations.
	wrapperImport wrapperImportState

	// First-entry warm gate: hold the previous screen briefly while initial
	// Server/Config state is fetched so fast local/Wasm answers land directly
	// on populated Settings without flashing a skeleton frame.
	warming    bool
	warmCancel func()

	// The opening layout grows around the first visible section. Remember
	// that section, the offset into it and the last one in view for Back.
	opening *settingsWindow
	resume  settingsViewport

	// Reactive signals and mounted element references.
	pageSig          *ui.Signal[string]
	themeSig         *ui.Signal[int]
	remoteURLSig     *ui.Signal[string]
	lyricSizeDraft   *ui.Signal[string]
	lyricSizeDirty   *ui.Signal[bool]
	lyricSizeInvalid *ui.Signal[bool]
	demoVersion      *ui.Signal[string]
	demoDatabase     *ui.Signal[string]
	demoWisp         *ui.Signal[string]
	demoSaveError    *ui.Signal[bool]
	browserFiles     *ui.Signal[BrowserFileStatus]
	syncGuideOpen    *ui.Signal[bool]
	followTick       *ui.Signal[uint64]
	secEls           map[string]ui.Element
	secHeads         map[string]ui.Element
	secSizes         map[string]ui.Reader[ui.Size]
	focusSection     string
	focusSectionKey  bool
	focusSectionSeq  uint64
}

func (f *settingsForm) ensureSignals() {
	if f.pageSig == nil {
		f.pageSig = ui.NewSignal(f.page)
	}
	if f.themeSig == nil {
		f.themeSig = ui.NewSignal(f.theme)
	}
	if f.remoteURLSig == nil {
		f.remoteURLSig = ui.NewSignal(f.draft.RemoteURL)
	}
	if f.lyricSizeDraft == nil {
		f.lyricSizeDraft = ui.NewSignal("")
	}
	if f.lyricSizeDirty == nil {
		f.lyricSizeDirty = ui.NewSignal(false)
	}
	if f.lyricSizeInvalid == nil {
		f.lyricSizeInvalid = ui.NewSignal(false)
	}
	if f.syncGuideOpen == nil {
		f.syncGuideOpen = ui.NewSignal(f.syncGuide != nil && f.syncGuide.open)
	}
	if f.followTick == nil {
		f.followTick = ui.NewSignal(uint64(0))
	}
	if f.secEls == nil {
		f.secEls = map[string]ui.Element{}
	}
	if f.secHeads == nil {
		f.secHeads = map[string]ui.Element{}
	}
	if f.secSizes == nil {
		f.secSizes = map[string]ui.Reader[ui.Size]{}
	}
	if f.tops == nil {
		f.tops = map[string]float32{}
	}
}

// statusDelay is how long a request runs before the screen says it is under
// way: one that answers sooner shows its answer alone, with no flash of the
// waiting state.
const statusDelay = 250 * time.Millisecond

// settingsWarmCap bounds how long a first entry into Settings waits on the
// previous screen for the initial Server/Config snapshot before falling through
// to Settings' isomorphic skeleton. Local and LAN/Wasm backends typically
// answer in 5–30ms (1–2 frames), well within this cap.
const settingsWarmCap = 150 * time.Millisecond

var waitedTick = ui.NewSignal(uint64(0))

// waited reports whether the request that is on its way (active) left at
// since at least statusDelay ago: only then does the screen show its waiting
// state, grey a control or dim the last results. Until then it schedules a
// reactive wakeup at statusDelay, so a quick answer shows its result alone.
func (a *App) waited(active bool, since time.Time) bool {
	if !active {
		return false
	}
	_ = waitedTick.Get()
	c := a.uiCtx()
	d := c.Now().Sub(since)
	if d >= statusDelay {
		return true
	}
	cancel := c.After(statusDelay-d, func() {
		waitedTick.Set(waitedTick.Peek() + 1)
	})
	ui.OnCleanup(cancel)
	return false
}

// settingsPage is a page of Settings' navigation.
type settingsPage struct {
	id    string
	label func() string
	icon  *ui.SVG
}

// Navigation, reading order and scroll tracking all use this list. Keep
// section IDs stable: menus and status tiles open them directly.
type settingsNavGroup struct {
	title   func() string
	backend bool
	pages   []settingsPage
}

var settingsNav = []settingsNavGroup{
	{pages: []settingsPage{{"", locales.SettingsNavStatus, icSystem}}},
	{title: locales.SettingsNavMusic, backend: true, pages: []settingsPage{
		{"account", locales.SettingsNavAccount, icPerson},
		{"library_sync", locales.SettingsNavLibrarySync, icSync},
	}},
	{title: locales.SettingsNavDownloads, backend: true, pages: []settingsPage{
		{"quality", locales.SettingsNavQuality, icNote},
		{"music_video", locales.SettingsNavMusicVideo, icVideo},
		{"files", locales.SettingsNavFiles, icDisk},
		{"lyrics_artwork", locales.SettingsNavLyricsArtwork, icLibrary},
		{"jobs", locales.SettingsNavJobs, icQueue},
		{"rules", locales.SettingsNavRules, icSliders},
		{"hooks", locales.SettingsNavHooks, icLink},
	}},
	{title: locales.SettingsNavMaintenance, backend: true, pages: []settingsPage{
		{"network", locales.FieldGroupNetwork, icGlobe},
		{"server", locales.SettingsNavServer, icServer},
		{"logging", locales.SettingsNavLogging, icClock},
		{"migrations", locales.SettingsNavMigrations, icBolt},
	}},
	{title: locales.SettingsNavThisApp, pages: []settingsPage{
		{"connection", locales.SettingsNavConnection, icLaptop},
		{"appearance", locales.SettingsNavAppearance, icSettings},
		{"playback", locales.PlayerTitle, icHeadset},
		{"updates", locales.SettingsNavUpdates, icDown},
		{"about", locales.SettingsNavAbout, icInfo},
	}},
}

var themeNames = []string{"system", "light", "dark"}

// GoSettings opens Settings at page.
func (a *App) GoSettings(page string) {
	if a.SetupBlocksNavigation() {
		return
	}
	a.goSettingsAllowed(page)
}

func (a *App) goSettingsAllowed(page string) {
	a.showSection(page)
	target := page
	if target == "status" {
		if a.isPhoneNow() {
			target = "status"
		} else {
			target = ""
		}
	} else if target == "" && a.isPhoneNow() && a.Settings.Mode == "" {
		target = "connection"
	}
	a.mobileSettingsPending = target
	a.setMobileSettingsSection(target)
	a.goScreenAllowed(ScreenSettings, a.autoFocusHome())
}

// showSection brings section id to the top of Settings' page and holds it
// there until the user scrolls.
func (a *App) showSection(id string) {
	a.cancelPendingRouteJob()
	if id == "status" {
		id = ""
	}
	f := &a.set
	f.pinSection(id)
	if m := f.opening; m != nil && a.Screen == ScreenSettings {
		r := m.span.Peek()
		if i, ok := m.order[id]; ok && (i < r.start || i >= r.end || f.tops[id] > m.st.MaxY()+.5) {
			// Even a mounted heading may not reach the top yet. Glide
			// as the form grows instead of jumping to each temporary end.
			f.gliding, f.glidePending, f.glideTo = true, true, -1
		}
	}
	a.Sync()
}

// The desktop settings window uses pin (not just the navigation highlight)
// to choose the sections it mounts on the first frame.
func (f *settingsForm) pinSection(id string) {
	f.page, f.pin, f.pinSet, f.pinY, f.pinPending, f.pinOff, f.gliding, f.glidePending = id, id, true, -1, false, 0, false, false
	if f.pageSig != nil {
		f.pageSig.Set(id)
	}
}

// warmSettings kicks off Settings' server and config fetches when reachable and
// unloaded (or invalidated), so hovering a sidebar entry or opening Settings
// lands directly on live data instead of flashing an empty skeleton.
func (a *App) warmSettings() {
	if a.Store == nil || a.isUnreachable() {
		return
	}
	if a.Store.Server.Read.IsZero() || a.Store.Server.Stale() {
		a.Store.WatchServer()
	}
	if a.Store.Config.Values == nil || a.Store.Config.Stale() {
		a.Store.WatchConfig()
	}
	if !a.Store.DRM.Loaded && !a.Store.DRM.Loading {
		a.Store.LoadDRM()
	}
}

func (a *App) settingsNeedsWarm() bool {
	if a.Store == nil || a.isUnreachable() {
		return false
	}
	serverCold := a.Store.Server.Read.IsZero()
	configCold := a.Store.Config.Values == nil && a.Store.Config.Err == ""
	return serverCold || configCold
}

func (a *App) beginSettingsWarm() {
	a.cancelPendingRouteJob()
	a.warmSettings()
	if a.set.warming {
		return
	}
	a.set.warming = true
	if a.sig.ctx != nil {
		a.set.warmCancel = a.sig.ctx.After(settingsWarmCap, a.finishSettingsWarm)
	}
	a.Sync()
}

func (a *App) cancelSettingsWarm() {
	if a.set.warmCancel != nil {
		a.set.warmCancel()
		a.set.warmCancel = nil
	}
	a.set.warming = false
	a.mobileSettingsPending = ""
}

func (a *App) finishSettingsWarm() {
	if !a.set.warming {
		return
	}
	pending := a.mobileSettingsPending
	a.cancelSettingsWarm()
	if pending != "" {
		a.setMobileSettingsSection(pending)
		if a.set.pageSig != nil {
			if pending == "status" {
				a.set.pageSig.Set("")
			} else {
				a.set.pageSig.Set(pending)
			}
		}
	}
	a.enterScreenNow(ScreenSettings, false)
}

func (a *App) isUnreachable() bool {
	s := a.Store
	return a.Act.StartErr() != "" || s.Client() == nil || s.Conn.Phase == client.Offline
}

const mobileSettingsPadX float32 = 16

func (a *App) settingsPadX() float32 {
	// Take spare room for the margins gradually. A step at 900 DIP
	// would shrink the content by 23 DIP when the pane grows by one.
	const regularWidth = 900
	return max(settingsCompactPad, settingsPad-max(0, regularWidth-a.pageWidth())/2)
}

func (a *App) settingsWidth() float32 {
	if a.isPhone() {
		return max(0, a.pageWidth()-2*mobileSettingsPadX)
	}
	pad := a.settingsPadX()
	return min(max(a.pageWidth()-settingsNavWidth-2*pad, 320), settingsMaxWidth)
}

func (a *App) settings() {
	a.ensureSignals()
	f := &a.set
	f.edit.init()
	if !f.loaded {
		f.loaded, f.draft = true, a.Settings
		f.syncedRemoteURL = a.Settings.RemoteURL
		f.theme = 0
		for i, n := range themeNames {
			if n == a.Settings.Theme {
				f.theme = i
			}
		}
	}
	f.ensureSignals()

	if a.BrowserFiles != nil && a.BrowserFiles.Watch != nil {
		f.browserFiles = a.BrowserFiles.sharedStatus()
	}
	width := a.settingsWidth
	available := ui.NewMemo(a.settingsBackendAvailable)
	ui.DynamicOn(a.isPhone, func(phone bool) {
		if phone {
			// Phone uses a 2-level drill-down and bypasses settingsWindow /
			// followSections completely so nothing gets clipped or staged.
			f.opening = nil
			ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
				a.mobileSettings(width, available.Get)
				a.restartBar(width)
			})
			return
		}
		// Follow both navigation clicks and scroll-driven changes. The
		// phone index and the explicit Status detail share desktop id "".
		ui.Watch(f.pageSig.Get, func(id, _ string) {
			if id == "" && a.sig.mobileSettingsSection.Peek() == "status" {
				return
			}
			a.setMobileSettingsSection(id)
		})
		var area, contentEl ui.Element
		ui.Row().Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
			a.settingsNavigation(available.Get)
			ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
				area = a.scrollPane("settings", 0, func(sc scrollViewport) {
					ui.Column().Style(
						style.Width(style.Fill), style.Align(style.Center),
						style.Dynamic(func() style.Attr {
							pad := a.settingsPadX()
							return style.Padding(settingsPinRoom, pad, settingsBottomRoom, pad)
						}),
					).Children(func() {
						contentEl = ui.Column().Style(
							style.Width(func() style.Length { return style.Px(width()) }),
							style.Gap(settingsSectionGap),
						)
						contentEl.Children(func() { a.settingsSections(width, available.Get, sc) })
					})
				}).Style(style.Grow(1), style.MinHeight(0))
				a.restartBar(width)
			})
		})
		a.followSections(area, contentEl)
	})
	a.confirmDialog()
	a.syncGuideDialog()
}

// findSettingsPage resolves a mobile Settings drill-down key ("status" maps to
// the desktop Status page id "") and reports its group and host-adjusted label/icon.
func (a *App) findSettingsPage(sec string) (settingsPage, settingsNavGroup, bool) {
	id := sec
	if id == "status" {
		id = ""
	}
	for _, group := range settingsNav {
		for _, p := range group.pages {
			if p.id == id && a.showSettingsPage(p) {
				return a.settingsPageForHost(p), group, true
			}
		}
	}
	return settingsPage{}, settingsNavGroup{}, false
}

func (a *App) mobileSettings(width func() float32, available func() bool) {
	a.watchSettingsPolling()
	ui.Watch(a.mobileSettingsSection, func(sec, _ string) {
		if sec == "" {
			a.set.pinSection("")
		} else if page, _, ok := a.findSettingsPage(sec); ok {
			a.set.pinSection(page.id)
		}
	})
	ui.DynamicOn(a.mobileSettingsSection, func(sec string) {
		if sec == "" {
			a.mobileSettingsIndex(available)
			return
		}
		page, group, ok := a.findSettingsPage(sec)
		if !ok {
			a.mobileSettingsIndex(available)
			return
		}
		a.mobileSettingsDetail(sec, page, group.backend, width, available)
	})
}

func (a *App) mobileSettingsIndex(available func() bool) {
	sc := a.scrollArea("settings-mobile-index", 0, func() {
		ui.Column().Style(
			style.Width(style.Fill),
			style.Dynamic(func() style.Attr {
				return style.Padding(12, mobileSettingsPadX, a.pageBottomInset()+24, mobileSettingsPadX)
			}),
			style.Gap(14),
		).Children(func() {
			uikit.Display(locales.NavSettings(), 24).Role(ui.RoleHeading).Level(1).Style(style.SingleLine(true))
			ui.Show(a.mobileSettingsUtilityVisible, a.mobileSettingsUtilityCard)
			settingsGroups(available, func(group settingsNavGroup) {
				var pages []settingsPage
				for _, p := range group.pages {
					if a.showSettingsPage(p) {
						pages = append(pages, a.settingsPageForHost(p))
					}
				}
				if len(pages) == 0 {
					return
				}
				ui.Column().Style(style.Gap(6)).Children(func() {
					if group.title != nil {
						ui.Text(group.title()).Role(ui.RoleHeading).Level(2).Style(
							style.FontSize(11.5), style.FontWeight(600), style.TextColor(adaptiveInk.Muted),
							style.SingleLine(true), style.Padding(4, 4, 0, 4),
						)
					}
					uikit.SettingsCard().Style(style.Padding(0), style.Gap(0), style.Overflow(style.Clip)).Children(func() {
						ui.Column().Style(style.Width(style.Fill)).Dividers(style.Rule{Width: 1, Color: adaptiveInk.Line}).Children(func() {
							for _, p := range pages {
								a.mobileSettingsNavRow(p)
							}
						})
					})
				})
			})
		})
	})
	sc.Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill))
}

func (a *App) mobileSettingsUtilityVisible() bool {
	if a.BrowserDemo == nil && a.BrowserFiles == nil {
		return true
	}
	if a.BrowserDemo != nil || (a.BrowserConsole && a.SwitchToClassicConsole != nil) {
		return true
	}
	if !a.isBrowserHost() && a.Updater != nil {
		_ = a.sig.revUpdater.Get()
		if a.Updater.HasPrompt() {
			return true
		}
	}
	if st := a.browserFilesStatus(); st != nil {
		s := st.Get()
		if s.Supported && s.State == "prompt" {
			return true
		}
	}
	return false
}

func (a *App) mobileSettingsUtilityCard() {
	type utilUpdateKey struct {
		show      bool
		title     string
		sub       string
		breaking  bool
		available bool
		demo      bool
	}
	readUpdate := func() utilUpdateKey {
		_ = a.sig.revUpdater.Get()
		if !a.isBrowserHost() {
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
				return utilUpdateKey{show: true, title: title, sub: sub, breaking: breaking, available: available}
			}
		}
		if d := a.BrowserDemo; d != nil && d.AvailableUpdate != nil {
			if upd := d.AvailableUpdate(); upd != nil && upd.Version != "" {
				return utilUpdateKey{show: true, title: locales.SidebarUpdateAvailable(), sub: upd.Version, demo: true}
			}
		}
		return utilUpdateKey{}
	}
	stateFn := func() serverStatus {
		_ = a.sig.revConn.Get()
		_ = a.sig.revServer.Get()
		_ = a.sig.appRuntime.Get()
		return a.serverState()
	}

	uikit.SettingsCard().Key("settings-mobile-utility").Style(style.Padding(0), style.Gap(0), style.Overflow(style.Clip)).Children(func() {
		ui.Column().Style(style.Width(style.Fill)).Dividers(style.Rule{Width: 1, Color: adaptiveInk.Line}).Children(func() {
			// Server connection status row.
			if a.BrowserDemo == nil && a.BrowserFiles == nil {
				srv := ui.ButtonBase().Key("mobile-util-server").Label(locales.SidebarConnectionSettings()).Style(
					style.Width(style.Fill), style.MinHeight(56), style.Padding(10, 14), style.Gap(12),
					style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer),
					style.Hover(style.Background(adaptiveInk.Track)),
					style.Pressed(style.Background(adaptiveInk.TrackPressed)),
				)
				srv.OnClick(func() {
					if activeAccountIssue(a.Store.Server.Accounts) != accountIssueNone {
						a.setMobileSettingsSection("account")
						return
					}
					a.setMobileSettingsSection("connection")
				})
				srv.Children(func() {
					ui.Box().Style(
						style.Width(34), style.Height(34), style.Radius(radiusInner), style.NoShrink(true),
						style.Background(func() style.Color { return stateFn().soft }),
						style.Align(style.Center), style.Justify(style.Center),
					).Children(func() {
						ui.Icon(func() *ui.SVG { return stateFn().icon }).Style(
							style.FontSize(16),
							style.TextColor(func() style.Color { return stateFn().fg }),
						)
					})
					ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(func() string { return stateFn().host }).Style(
							style.FontSize(14), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"),
						)
						ui.Text(func() string { return stateFn().word }).Style(
							style.FontSize(12), style.FontWeight(550), style.SingleLine(true), style.Ellipsis("…"),
							style.TextColor(func() style.Color { return stateFn().fg }),
						)
					})
					ui.Icon(icForward).Style(style.FontSize(13), style.TextColor(adaptiveInk.Faint), style.NoShrink(true))
				})
			}

			// Update prompt row when an update is available.
			ui.Show(func() bool { return readUpdate().show }, func() {
				ui.DynamicOn(readUpdate, func(uk utilUpdateKey) {
					if !uk.show {
						return
					}
					softBg, badgeBg, iconFg, accentFg, ic := adaptiveInk.AccentSoft, adaptiveInk.Accent, adaptiveInk.AccentInk, adaptiveInk.Accent, icDown
					if uk.breaking {
						softBg, badgeBg, iconFg, accentFg, ic = adaptiveInk.BadSoft, adaptiveInk.Bad, adaptiveInk.Raise, adaptiveInk.Bad, icWarn
					}
					upd := ui.ButtonBase().Key("mobile-util-update").Label(uk.title).Style(
						style.Width(style.Fill), style.MinHeight(52), style.Padding(9, 14), style.Gap(12),
						style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer),
						style.Background(softBg),
						style.Hover(style.Background(adaptiveInk.Track)),
						style.Pressed(style.Background(adaptiveInk.TrackPressed)),
					)
					upd.OnClick(func() {
						if uk.demo {
							a.setMobileSettingsSection("connection")
						} else {
							a.setMobileSettingsSection("updates")
							if uk.available {
								a.OpenUpdateNotes()
							}
						}
					})
					upd.Children(func() {
						ui.Box().Style(
							style.Width(32), style.Height(32), style.Radius(radiusInner), style.NoShrink(true),
							style.Background(badgeBg), style.Align(style.Center), style.Justify(style.Center),
						).Children(func() {
							ui.Icon(ic).Style(style.FontSize(15), style.TextColor(iconFg))
						})
						ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
							ui.Text(uk.title).Style(style.FontSize(13.5), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
							if uk.sub != "" {
								uikit.MetaText(uk.sub, 11.5).Style(style.TextColor(accentFg), style.SingleLine(true), style.Ellipsis("…"))
							}
						})
						ui.Icon(icForward).Style(style.FontSize(13), style.TextColor(accentFg), style.NoShrink(true))
					})
				})
			})

			// Browser folder permission recovery row (e.g. Android Chromium resets
			// File System Access grants between sessions).
			if files := a.BrowserFiles; files != nil && files.Watch != nil {
				c := ui.Current()
				bfStatus := files.sharedStatus()
				op, _ := files.ensureState()
				resume := files.runAction(c, files.Resume)
				ui.Show(func() bool {
					s := bfStatus.Get()
					return s.Supported && s.State == "prompt"
				}, func() {
					row := ui.ButtonBase().Key("mobile-util-browser-files").Label(locales.BrowserFilesResume()).Style(
						style.Width(style.Fill), style.MinHeight(52), style.Padding(9, 14), style.Gap(12),
						style.Align(style.Center), style.Justify(style.Start), uikit.StPointerCursor,
						style.Background(adaptiveInk.WarnSoft),
						style.Hover(style.Background(adaptiveInk.Track)),
						style.Pressed(style.Background(adaptiveInk.TrackPressed)),
					).Disabled(func() bool { return op.Get().busy })
					row.OnClick(resume)
					row.Children(func() {
						ui.Box().Style(
							style.Width(32), style.Height(32), style.Radius(radiusInner), style.NoShrink(true),
							style.Background(adaptiveInk.Warn), style.Align(style.Center), style.Justify(style.Center),
						).Children(func() {
							ui.Icon(icDisk).Style(style.FontSize(15), style.TextColor(adaptiveInk.Raise))
						})
						ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
							ui.Text(func() string { return locales.BrowserFilesPromptBannerTitle(bfStatus.Get().Name) }).Style(
								style.FontSize(13.5), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"),
							)
							ui.Text(locales.BrowserFilesPromptBannerBody()).Style(
								style.FontSize(11.5), style.TextColor(adaptiveInk.Warn), style.SingleLine(true), style.Ellipsis("…"),
							)
						})
						ui.Icon(icForward).Style(style.FontSize(13), style.TextColor(adaptiveInk.Warn), style.NoShrink(true))
					})
				})
			}

			// Browser demo mode row.
			if a.BrowserDemo != nil {
				title := a.BrowserDemo.title()
				demo := ui.ButtonBase().Key("mobile-util-demo").Label(title).Style(
					style.Width(style.Fill), style.MinHeight(50), style.Padding(8, 14), style.Gap(12),
					style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer),
					style.Hover(style.Background(adaptiveInk.Track)),
					style.Pressed(style.Background(adaptiveInk.TrackPressed)),
				)
				demo.OnClick(func() { a.setMobileSettingsSection("connection") })
				demo.Children(func() {
					ui.Box().Style(
						style.Width(32), style.Height(32), style.Radius(radiusInner), style.NoShrink(true),
						style.Background(adaptiveInk.AccentSoft), style.Align(style.Center), style.Justify(style.Center),
					).Children(func() {
						ui.Icon(icSliders).Style(style.FontSize(15), style.TextColor(adaptiveInk.Accent))
					})
					ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(title).Style(style.FontSize(13.5), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
						if a.BrowserDemo.Label != "" {
							ui.Text(a.BrowserDemo.Label).Style(
								style.FontSize(11.5), style.FontFeatures("tnum"),
								style.TextColor(adaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"),
							)
						}
					})
					ui.Icon(icForward).Style(style.FontSize(13), style.TextColor(adaptiveInk.Faint), style.NoShrink(true))
				})
			}

			// Classic web console escape hatch in browser console mode.
			if a.BrowserConsole && a.SwitchToClassicConsole != nil {
				btn := ui.ButtonBase().Key("mobile-util-classic").Label(locales.SidebarClassicConsole()).Style(
					style.Width(style.Fill), style.MinHeight(46), style.Padding(0, 14), style.Gap(12),
					style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer),
					style.Hover(style.Background(adaptiveInk.Track)),
					style.Pressed(style.Background(adaptiveInk.TrackPressed)),
				)
				btn.OnClick(a.SwitchToClassicConsole)
				btn.Children(func() {
					ui.Icon(icBack).Style(style.FontSize(15), style.TextColor(adaptiveInk.Muted), style.NoShrink(true))
					ui.Text(locales.SidebarClassicConsole()).Style(
						style.FontSize(13.5), style.FontWeight(550), style.TextColor(adaptiveInk.Muted),
						style.Grow(1), style.SingleLine(true), style.Ellipsis("…"),
					)
				})
			}
		})
	})
}

func (a *App) mobileSettingsNavRow(p settingsPage) {
	target := p.id
	if target == "" {
		target = "status"
	}
	title := p.label()
	it := ui.ButtonBase().Key("mobile-nav-"+target).Label(title).Style(
		style.Width(style.Fill), style.MinHeight(46), style.Padding(0, 14), style.Gap(12),
		style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer),
		style.Hover(style.Background(adaptiveInk.Track)),
		style.Pressed(style.Background(adaptiveInk.TrackPressed)),
	)
	it.OnClick(func() {
		a.setMobileSettingsSection(target)
	})
	it.Children(func() {
		ui.Icon(p.icon).Style(style.FontSize(16), style.TextColor(adaptiveInk.Muted), style.NoShrink(true))
		ui.Text(title).Style(
			style.FontSize(14), style.FontWeight(550), style.TextColor(adaptiveInk.Fg),
			style.Grow(1), style.Shrink(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"),
		)
		type navMarkKey struct {
			ic  *ui.SVG
			col style.Color
		}
		ui.DynamicOn(func() navMarkKey {
			ic, mark := a.navMark(p.id)
			return navMarkKey{ic: ic, col: mark}
		}, func(mk navMarkKey) {
			if mk.ic != nil {
				ui.Icon(mk.ic).Style(style.FontSize(13), style.TextColor(mk.col), style.NoShrink(true))
			}
		})
		ui.Icon(icForward).Style(style.FontSize(13), style.TextColor(adaptiveInk.Faint), style.NoShrink(true))
	})
}

func (a *App) mobileSettingsDetail(sec string, page settingsPage, isBackend bool, width func() float32, available func() bool) {
	var right func()
	if page.id == "connection" && !a.BrowserConsole && a.BrowserDemo == nil {
		right = func() {
			ui.Show(func() bool {
				_ = a.sig.appRuntime.Get()
				return a.Settings.Mode != ""
			}, func() {
				btn := button(buttonGhost, locales.SettingsSetupChecks(), nil).Style(style.Height(32), style.NoShrink(true))
				a.bindReturnFocus("setup-checks", btn)
				btn.OnClick(func() {
					a.rememberSetupReturn("setup-checks", btn.FocusVisible())
					a.OpenSetup(a.Settings.Mode)
				})
			})
		}
	}
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
		a.mobileHeaderBar("settings-mobile-head", locales.NavSettings(), page.label(), func() {
			a.setMobileSettingsSection("")
		}, right)
		sc := a.scrollArea("settings-mobile-detail-"+sec, 0, func() {
			ui.Column().Style(
				style.Width(style.Fill),
				style.Dynamic(func() style.Attr {
					return style.Padding(14, mobileSettingsPadX, a.pageBottomInset()+24, mobileSettingsPadX)
				}),
				style.Gap(settingsBodyGap),
			).Children(func() {
				if isBackend {
					ui.Show(available, func() {
						a.renderSettingsPageBody(page.id, width, available)
					}, a.settingsUnavailable)
					return
				}
				a.renderSettingsPageBody(page.id, width, available)
			})
		})
		sc.Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill))
	})
}

func (a *App) renderSettingsPageBody(id string, width func() float32, available func() bool) {
	switch id {
	case "":
		ui.Show(available, func() { a.statusBoard(width) }, a.settingsUnavailable)
	case "connection":
		a.connectionSettings()
	case "appearance":
		a.appearanceSettings()
	case "playback":
		a.playerSettings()
	case "updates":
		a.updatesSettings()
	case "about":
		a.aboutSettings()
	case "migrations":
		a.migrationsSettings()
	default:
		a.backendSection(id)
	}
}

func (a *App) settingsBackendAvailable() bool {
	_ = a.sig.revServer.Get()
	_ = a.sig.revConn.Get()
	_ = a.sig.revSettingsForm.Get()
	_ = a.sig.appRuntime.Get()
	return !a.Store.Server.Read.IsZero() || !a.isUnreachable()
}

// The pane and the index must agree while connecting and reconnecting.
// Leave the local controls mounted so a pending address survives both.
func settingsGroups(available func() bool, build func(settingsNavGroup)) {
	for _, group := range settingsNav {
		if group.backend {
			ui.Show(available, func() { build(group) })
		} else {
			build(group)
		}
	}
}

func (a *App) showSettingsPage(p settingsPage) bool {
	if a.BrowserFiles != nil {
		// The in-page backend has no listener, native proxy/CDN routing,
		// external processes, disk migrations or desktop updater.
		switch p.id {
		case "server", "network", "hooks", "migrations", "updates":
			return false
		case "connection":
			return a.BrowserDemo != nil
		}
	}
	return !(a.BrowserConsole && p.id == "updates" || p.id == "playback" && a.Player == nil)
}

// Keep the connection anchor for deep links and staged settings layout.
func (a *App) settingsPageForHost(p settingsPage) settingsPage {
	if a.BrowserDemo != nil && p.id == "connection" {
		p.label, p.icon = a.BrowserDemo.title, icSliders
	}
	return p
}

func (a *App) settingsNavigation(available func() bool) {
	c := ui.Current()
	navSt := a.scrollState("settings-nav")
	// The extent changes on resize and when a connection adds sections.
	// Isolate it from the scroll offset so users can still browse the index.
	navExtent := ui.NewMemo(navSt.MaxY)
	pageSel := ui.NewSelector(a.set.pageSig)
	bpMemo := ui.NewMemo(func() wallpaperBackdropPalette {
		return a.wallpaperBackdropPalette(c)
	})
	// These labels sit directly over the wallpaper. Strengthen or invert just
	// their ink instead of covering the page with a second dimming slab.
	idle := ui.NewMemo(func() style.Color {
		bp := bpMemo.Get()
		if bp.inverted {
			return bp.muted
		}
		if a.tokens().HasWallpaper {
			return adaptiveInk.Fg.Alpha(0.9)
		}
		return adaptiveInk.Muted
	})
	const navPadTop, navPadBottom float32 = 4, 12
	ui.Column().Style(
		style.Width(settingsNavWidth),
		style.NoShrink(true),
		style.BorderColor(func() style.Color { return bpMemo.Get().line }),
		style.BorderWidth(0, 1, 0, 0),
	).Children(func() {
		ui.Text(locales.NavSettings()).Style(
			style.Padding(12, 20, 8, 20), style.FontSize(16), style.FontWeight(650),
			style.TextColor(func() style.Color { return bpMemo.Get().fg }),
		)
		ui.Box().Style(style.Grow(1), style.MinHeight(0)).Children(func() {
			nav := ui.ScrollView().Key("settings-nav").Style(
				style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
			).TrackScroll(navSt)
			a.bindScrollbar(nav)
			nav.Children(func() {
				ui.Column().Role(ui.RoleNavigation).Label(locales.NavSettings()).FocusGroup(ui.Vertical).Style(style.Padding(navPadTop, 10, navPadBottom, 10), style.Gap(2)).Children(func() {
					settingsGroups(available, func(group settingsNavGroup) {
						if group.title != nil {
							ui.Text(group.title()).Role(ui.RoleHeading).Level(2).Style(
								style.FontSize(11.5), style.FontWeight(600), style.TextColor(idle.Get),
								style.SingleLine(true), style.Padding(12, 10, 3, 10))
						}
						for _, p := range group.pages {
							if a.showSettingsPage(p) {
								a.settingsNavItem(nav, navSt, pageSel, navExtent, idle.Get, bpMemo.Get, a.settingsPageForHost(p))
							}
						}
					})
				})
			})
			a.scrollGlassEdgeFade("settings-nav", nav, navSt, navPadTop, navPadBottom)
		})
	})
	a.watchScroll("settings-nav", navSt)
}

// Settings' page, in DIPs: the navigation's width, the room either side of
// the sections (tightened on compact/tablet panes), and the widest they grow.
const settingsNavWidth, settingsPad, settingsCompactPad, settingsMaxWidth = 196, 28, 16, 1160

// settingsPinRoom is how far below the page's top a section the navigation
// brings up stops, and where the first one sits: clear of the band the top
// edge fades in (scrollFade), so its title shows whole.
const settingsPinRoom, settingsBottomRoom = scrollFade, 64

const settingsHeadingHeight, settingsBodyGap, settingsSectionGap = 28, 14, 34

// restartBarWidth is the widest the restart bar grows; restartBarBottom
// keeps it inside the 64 DIPs the sections leave below themselves.
const restartBarWidth, restartBarHeight, restartBarBottom = 520, 44, 12

// restartBar offers the restart that applies the saved keys waiting for one
// (Config.PendingRestart) as a non-overlapping docked footer below the
// Settings scroll pane so it never covers controls in mid-scroll sections
// (w12-desk-cli-collision-11). A backend this app runs restarts by itself
// (Store.AutoRestart) and offers none.
func (a *App) restartBar(width func() float32) {
	s := a.Store
	cf := &s.Config
	ui.Show(func() bool {
		_ = a.sig.revConfig.Get()
		_ = a.sig.revServer.Get()
		return len(cf.PendingRestart) > 0 && !s.AutoRestart && !s.Server.Read.IsZero()
	}, func() {
		ui.Row().Key("restart-lane").Style(
			style.NoShrink(true),
			style.Width(style.Fill),
			style.BorderColor(adaptiveInk.Line), style.BorderWidth(1, 0, 0, 0),
			style.Dynamic(func() style.Attr {
				if a.isPhone() {
					return style.Padding(8, mobileSettingsPadX, restartBarBottom+a.pageBottomInset(), mobileSettingsPadX)
				}
				pad := a.settingsPadX()
				return style.Padding(8, pad, restartBarBottom, pad)
			}),
			style.Justify(style.Center),
		).Children(func() {
			ui.Box().Style(
				style.Dynamic(func() style.Attr {
					if a.isPhone() {
						return style.Of(style.Width(style.Fill), style.MaxWidth(restartBarWidth))
					}
					return style.Of(style.Width(style.Px(min(width(), restartBarWidth))))
				}),
				style.Height(restartBarHeight),
			).Children(func() {
				bar := ui.Row().Key("restart-bar").Style(
					style.Width(style.Fill),
					style.Height(style.Fill), style.Padding(7), style.PaddingStart(16), style.Gap(12),
					style.Radius(radiusFull), style.Align(style.Center),
					style.BorderWidth(1), style.BorderColor(adaptiveInk.Line),
				).Material(glass.Glass{})
				bar.Children(func() {
					ui.Text(func() string {
						_ = a.sig.revConfig.Get()
						names := strings.Join(pendingLabels(cf.PendingRestart), locales.SettingsListSeparator())
						return locales.SettingsRestartToApply(names)
					}).Style(style.FontSize(13), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.Shrink(1), style.MinWidth(0))
					ui.DynamicOn(func() bool {
						_ = a.sig.revConfig.Get()
						return cf.Restarting
					}, func(restarting bool) {
						text := locales.ActionRestart()
						if restarting {
							text = locales.ActionRestarting()
						}
						uikit.ButtonRoom(buttonPrimary, text, locales.ActionRestarting(), nil, restarting).OnClick(func() {
							if !cf.Restarting {
								s.RestartServer()
								a.Sync()
							}
						})
					})
				})
			})
		})
	})
}

// settingsSections are Settings' sections, one after another in the
// navigation's order: the status board, the backend's, then the app's. A
// backend that cannot be read says so once, in place of its sections.
func (a *App) watchSettingsPolling() {
	c := ui.Current()
	s := a.Store
	hidden := c.WindowHidden()
	pollTick := ui.NewSignal(uint64(0))
	var cancelPoll func()
	ui.OnCleanup(func() {
		if cancelPoll != nil {
			cancelPoll()
		}
	})
	type pollModeKey struct {
		restarting   bool
		needConfig   bool
		needServer   bool
		serverInvSeq uint64
		configInvSeq uint64
		running      bool
		live         bool
	}
	ui.Watch(func() pollModeKey {
		_ = a.sig.revConfig.Get()
		_ = a.sig.revServer.Get()
		_ = a.sig.revConn.Get()
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revSettingsForm.Get()
		_ = a.sig.appRuntime.Get()
		cf, sv := &s.Config, &s.Server
		return pollModeKey{
			restarting:   cf.Restarting,
			needConfig:   cf.Values == nil || cf.Restarting || cf.Stale(),
			needServer:   sv.Read.IsZero() || sv.Stale(),
			serverInvSeq: sv.InvSeq(),
			configInvSeq: cf.InvSeq(),
			running:      s.Counts.Running > 0,
			live:         s.Conn.Phase == client.Live,
		}
	}, func(next, prev pollModeKey) {
		if hidden.Peek() {
			return
		}
		if (next.restarting && !prev.restarting) ||
			(next.needConfig && !prev.needConfig) ||
			(next.needServer && !prev.needServer) ||
			(next.serverInvSeq != prev.serverInvSeq) ||
			(next.configInvSeq != prev.configInvSeq) ||
			(next.running != prev.running) ||
			(next.live != prev.live) {
			s.WatchServer()
			s.WatchConfig()
			if !s.DRM.Loaded && !s.DRM.Loading {
				s.LoadDRM()
			}
			pollTick.Set(pollTick.Peek() + 1)
		}
	})
	ui.Effect(func() {
		_ = pollTick.Get()
		if cancelPoll != nil {
			cancelPoll()
			cancelPoll = nil
		}
		if !hidden.Get() {
			s.WatchServer()
			s.WatchConfig()
			if !s.DRM.Loaded && !s.DRM.Loading {
				s.LoadDRM()
			}
			every := store.ServerEvery
			if s.Config.Restarting {
				every = 200 * time.Millisecond
			} else if s.Conn.Phase == client.Live && !s.Server.HasFailedDomains() {
				every = s.ServerDriftEvery()
			}
			cancelPoll = c.After(every, func() {
				pollTick.Set(pollTick.Peek() + 1)
			})
		}
	})
}

func (a *App) settingsSections(width func() float32, available func() bool, sc scrollViewport) {
	a.watchSettingsPolling()

	mount := a.settingsSection
	window := a.openSettingsWindow(sc, available)
	if window != nil {
		mount = window.mount
	}
	settingsGroups(available, func(group settingsNavGroup) {
		for _, page := range group.pages {
			if !a.showSettingsPage(page) {
				continue
			}
			mount(a.settingsPageForHost(page), func() {
				a.renderSettingsPageBody(page.id, width, available)
			})
		}
	})
	if window != nil {
		window.marker = ui.Box().PassThrough(true).Style(
			style.Position(style.Absolute), style.Left(0), style.Width(1), style.Top(0), style.Bottom(0),
		).Placer(window)
	}
}

func (a *App) settingsUnavailable() {
	s := a.Store
	type downKey struct {
		mode     mode.Kind
		remote   string
		starting bool
		startErr string
		noClient bool
		phase    client.Phase
	}
	ui.DynamicOn(func() downKey {
		_ = a.sig.revConn.Get()
		_ = a.sig.revSettingsForm.Get()
		_ = a.sig.appRuntime.Get()
		return downKey{
			mode:     a.Settings.Mode,
			remote:   a.Settings.RemoteURL,
			starting: a.Act.Starting(),
			startErr: a.Act.StartErr(),
			noClient: s.Client() == nil,
			phase:    s.Conn.Phase,
		}
	}, func(_ downKey) {
		a.unreachable()
	})
}

// settingsSection is one section of Settings' page: its name over its
// content. Its top is kept for the navigation.
func (a *App) settingsSection(p settingsPage, body func()) {
	f := &a.set
	f.ensureSignals()
	sec := ui.Column().Key("section-" + p.id).Style(style.Gap(settingsBodyGap))
	f.secEls[p.id] = sec
	f.secSizes[p.id] = sec.Size()
	ui.OnCleanup(func() {
		if cur, ok := f.secEls[p.id]; ok && cur == sec {
			delete(f.secEls, p.id)
			delete(f.secSizes, p.id)
			delete(f.tops, p.id)
		}
	})
	if p.id != "" && p.id != "connection" {
		// Clip non-edge sections with a square hardware scissor so off-screen
		// sections cache O(1) ink bounds and skip painting during scroll.
		// NoShrink prevents flex-shrink rounding triggered by non-visible
		// overflow. Leave Status board (planet outer glow) and Connection
		// (edge-aligned mode cards and "Setup checks" focus rings) unclipped.
		sec.Style(style.Overflow(style.Clip), style.NoShrink(true))
	}
	sec.Children(func() {
		c := ui.Current()
		bpMemo := ui.NewMemo(func() wallpaperBackdropPalette {
			return a.wallpaperBackdropPalette(c)
		})
		ui.Row().Style(style.Height(settingsHeadingHeight), style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Icon(p.icon).Style(style.FontSize(16), style.TextColor(func() style.Color { return bpMemo.Get().muted }))
			head := uikit.Display(p.label(), 20).Role(ui.RoleHeading).Level(1).TabStop(false).Style(
				style.SingleLine(true),
				style.TextColor(func() style.Color { return bpMemo.Get().fg }),
			)
			f.secHeads[p.id] = head
			ui.OnCleanup(func() {
				if cur, ok := f.secHeads[p.id]; ok && cur == head {
					delete(f.secHeads, p.id)
				}
			})
			if f.focusSection == p.id && f.focusSectionKey {
				wantSeq := f.focusSectionSeq
				f.focusSection = ""
				f.focusSectionKey = false
				uikit.AfterNextFrame(func() {
					if a.inputSeq != wantSeq || a.Screen != ScreenSettings || (c != nil && c.FocusInOverlay()) {
						return
					}
					if head.Valid() {
						head.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
					}
				})
			}
			if p.id == "connection" && !a.BrowserConsole && a.BrowserDemo == nil {
				ui.Show(func() bool {
					_ = a.sig.appRuntime.Get()
					return a.Settings.Mode != ""
				}, func() {
					ui.Box().Style(style.Grow(1))
					btn := ui.ButtonBase().Group().Style(
						uikit.StBtnGhost,
						style.Dynamic(func() style.Attr {
							bp := bpMemo.Get()
							if !bp.inverted {
								return style.Attr{}
							}
							return style.Of(
								style.Hover(style.Background(bp.hoverBg)),
								style.Pressed(style.Background(bp.activeBg)),
							)
						}),
					)
					btn.Children(func() {
						ui.Text(locales.SettingsSetupChecks()).Style(
							style.FontSize(12.5), style.FontWeight(500), style.SingleLine(true),
							style.Dynamic(func() style.Attr {
								bp := bpMemo.Get()
								if !bp.inverted {
									return uikit.StGhostChildInk
								}
								return style.Of(
									style.TextColor(bp.muted),
									style.GroupHover(style.TextColor(bp.fg)),
									style.GroupPressed(style.TextColor(bp.fg)),
								)
							}),
						)
					})
					a.bindReturnFocus("setup-checks", btn)
					btn.OnClick(func() {
						a.rememberSetupReturn("setup-checks", btn.FocusVisible())
						a.OpenSetup(a.Settings.Mode)
					})
				})
			}
		})
		body()
	})
}

func (f *settingsForm) refreshBounds(area, contentEl ui.Element) {
	if !area.Valid() || !contentEl.Valid() {
		return
	}
	view := area.Bounds()
	f.areaTop = view.Y
	contentTop := contentEl.Bounds().Y
	for id, el := range f.secEls {
		if !el.Valid() {
			delete(f.tops, id)
			continue
		}
		if b := el.Bounds(); b.H > 0 {
			// Scroll-invariant offset from contentEl's top (which already sits
			// settingsPinRoom below area's top), so f.tops[id] is directly the
			// scroll Y that pins section id at settingsPinRoom.
			f.tops[id] = b.Y - contentTop
		} else {
			delete(f.tops, id)
		}
	}
}

// Remember the visible range from content-relative measurements. Scroll
// events never need to walk the element tree for window coordinates.
func (f *settingsForm) rememberViewport(y, height float32) {
	nearest, furthest := float32(-1), float32(-math.MaxFloat32)
	for id, start := range f.tops {
		if start <= y && start > nearest {
			nearest = start
			f.resume.first, f.resume.offset = id, y-start
		}
		if start+settingsPinRoom < y+height && start > furthest {
			furthest = start
			f.resume.last = id
		}
	}
}

// A long jump across sections should finish on its last moving frame.
// A spring can sit on the penultimate pixel before settling on the target.
var settingsGlide = ui.Animation{Duration: 360 * time.Millisecond, Ease: uikit.RevealEase}

// followSections keeps a pinned section at the top until the user scrolls,
// and else marks in the navigation the section at the top of the page.
func (a *App) followSections(area, contentEl ui.Element) {
	f := &a.set
	st := a.scrollState("settings")
	areaSize := area.Size()
	contentSize := contentEl.Size()
	ui.WatchFunc(func() struct{} {
		_ = a.sig.revSettingsForm.Get()
		_ = areaSize.Get()
		_ = contentSize.Get()
		for _, sz := range f.secSizes {
			_ = sz.Get()
		}
		return struct{}{}
	}, func(_, _ struct{}) {
		f.refreshBounds(area, contentEl)
		bumpSignal(f.followTick)
	}, nil)

	ui.WatchFunc(func() struct{} {
		_ = a.sig.screen.Get()
		_ = a.sig.appRuntime.Get()
		_ = st.Y()
		_ = st.MaxY()
		_ = st.Scrolling()
		_ = f.followTick.Get()
		return struct{}{}
	}, func(_, _ struct{}) {
		if a.sig.screen.Peek() != ScreenSettings {
			return
		}
		yNow, maxY, scrolling := st.Y(), st.MaxY(), st.Scrolling()
		f.rememberViewport(yNow, areaSize.Peek().Height)
		down := a.Store.Server.Read.IsZero() && a.isUnreachable()
		full := !down && !a.Store.Server.Read.IsZero()
		if f.laid && full != f.full && f.page != "" && !f.pinSet {
			var off float32
			if top, ok := f.tops[f.page]; ok {
				off = yNow - top
			}
			f.pin, f.pinSet, f.pinY, f.pinPending, f.pinOff, f.gliding, f.glidePending = f.page, true, -1, false, off, false, false
		}
		f.laid, f.full = true, full
		f.laidY = yNow

		if f.pinSet {
			top, ok := f.tops[f.pin]
			if !ok && f.gliding && !down && maxY > 0 {
				// Move towards the requested section even while it's outside
				// the mounted span. Retarget as more of the form is measured.
				top, ok = maxY, true
				if opening := f.opening; opening != nil && opening.order[f.pin] < opening.span.Peek().start {
					top = 0
				}
			}
			if f.pinPending && math.Abs(float64(yNow-f.pinY)) < 0.5 {
				f.pinPending = false
			}
			switch {
			case f.gliding && !f.glidePending && !scrolling && math.Abs(float64(yNow-min(f.glideTo, maxY))) > 1:
				// The wheel or a drag interrupted ScrollTo before its target.
				// A later layout must not take control back from the user.
				f.pin, f.pinSet, f.gliding = "", false, false
			case !f.pinPending && f.pinY >= 0 && math.Abs(float64(yNow-f.pinY)) > 0.5 && maxY == f.pinMax:
				// The user scrolled: the pin lets go.
				f.pin, f.pinSet = "", false
			case !ok:
				// Not laid out yet; watching area/content/section sizes re-runs
				// followSections once layout places the section.
				return
			default:
				y := max(0, min(top+f.pinOff, maxY))
				f.page = f.pin
				f.pageSig.Set(f.page)
				if f.gliding {
					if scrolling {
						f.glidePending = false
					}
					if scrolling || f.glidePending && math.Abs(float64(y-yNow)) > 0.5 {
						// Retarget when sections above the destination grow.
						if f.glideTo < 0 || math.Abs(float64(y-f.glideTo)) > 1 {
							st.ScrollTo(0, y, a.tune.slowed(settingsGlide))
							f.glideTo = y
						}
						return
					}
					if m := f.opening; m != nil && f.glidePending && top > maxY+.5 && m.span.Peek().end < len(m.order) {
						return
					}
					f.gliding, f.glidePending = false, false
				}
				if math.Abs(float64(y-yNow)) > 0.5 {
					st.ScrollTo(0, y)
					f.pinY, f.pinMax, f.pinPending = y, maxY, true
					return
				}
				f.pinY, f.pinMax, f.pinPending = yNow, maxY, false
				return
			}
		}
		if scrolling {
			return
		}
		cur := a.sectionAtScroll(yNow, maxY)
		f.page = cur
		f.pageSig.Set(cur)
	}, nil)
}

// sectionAtScroll returns the section under the reading line, advancing the
// probe smoothly across tail sections that cannot scroll to the top.
func (a *App) sectionAtScroll(yNow, maxY float32) string {
	const readingTop float32 = 96
	f, cur := &a.set, ""
	var lastTop float32
	hasLast := false
	for _, group := range settingsNav {
		for _, p := range group.pages {
			if top, ok := f.tops[p.id]; ok {
				if top+settingsPinRoom-yNow <= readingTop {
					cur = p.id
				}
				lastTop, hasLast = top, true
			}
		}
	}
	deficit := lastTop + settingsPinRoom - maxY - readingTop
	if !hasLast || maxY <= 1 || deficit <= 0 {
		return cur
	}
	if m := f.opening; m != nil && (m.span.Peek().end < len(m.order) || len(m.pending) > 0) {
		return cur
	}
	tailStart := max(0, maxY-deficit)
	if yNow <= tailStart && yNow < maxY-1 {
		return cur
	}
	probe := readingTop + deficit + 2
	if span := maxY - tailStart; span > 1 && yNow < maxY-1 {
		probe = readingTop + max(0, min((yNow-tailStart)/span, 1))*deficit
	}
	for _, group := range settingsNav {
		for _, p := range group.pages {
			if top, ok := f.tops[p.id]; ok && top+settingsPinRoom-yNow <= probe {
				cur = p.id
			}
		}
	}
	return cur
}

func (a *App) settingsNavItem(nav ui.Element, navSt *ui.ScrollState, pageSel *ui.Selector[string], navExtent *ui.Memo[float32], idle func() style.Color, bp func() wallpaperBackdropPalette, p settingsPage) {
	f := &a.set
	title := p.label()
	active := func() bool {
		return pageSel.Is(p.id)
	}
	it := ui.ButtonBase().Key("nav-"+p.id).Label(title).TooltipTruncated().Style(
		style.Height(30), style.Padding(0, 10, 0, 10), style.Gap(9),
		style.Radius(radiusControl), style.Align(style.Center),
		style.Cursor(style.CursorPointer),
		style.Dynamic(func() style.Attr {
			pal := bp()
			if active() {
				return style.Background(pal.activeBg)
			}
			return style.Hover(style.Background(pal.hoverBg))
		}),
	)
	// A deep link or a scroll of the main pane can select a row well
	// outside a short navigation pane. Keep it clear of edge fades while
	// leaving manual nav scrolling alone.
	ui.Effect(func() {
		if active() {
			maxY := navExtent.Get()
			it.Current(ui.CurrentLocation)
			nb, ib := nav.LayoutBounds(), it.LayoutBounds()
			if nb.H > 0 && ib.H > 0 && maxY > 0 {
				y := ui.Untrack(navSt.Y)
				margin := min(scrollFade, max(0, (nb.H-ib.H)/2))
				var dy float32
				if ib.Y < nb.Y+margin {
					dy = ib.Y - (nb.Y + margin)
				} else if ib.Y+ib.H > nb.Y+nb.H-margin {
					dy = (ib.Y + ib.H) - (nb.Y + nb.H - margin)
				}
				if target := max(0, min(y+dy, maxY)); math.Abs(float64(target-y)) > 0.5 {
					navSt.ScrollTo(0, target)
				}
			} else {
				it.ScrollIntoView(ui.ScrollIntoViewOptions{NearestContainer: true})
			}
		} else {
			it.Current(ui.CurrentNone)
		}
	})
	it.OnClick(func() {
		keyed := it.FocusVisible()
		if !keyed {
			if c := a.uiCtx(); c != nil && c.FocusTakesText() {
				c.Blur()
			}
		}
		f.page, f.pin, f.pinSet, f.pinY, f.pinPending, f.pinOff = p.id, p.id, true, -1, false, 0
		f.pageSig.Set(p.id)
		if st := a.scrolls["settings"]; st != nil {
			top, ok := f.tops[p.id]
			limit := st.MaxY()
			target := max(0, min(top, limit))
			switch {
			case a.PageMotion && (!ok || f.opening != nil && top > limit+.5 && st.Y() >= limit-.5):
				// Even a mounted heading may be beyond the temporary
				// end. Start gliding as the next controls are laid out.
				f.gliding, f.glidePending, f.glideTo = true, true, -1
			case a.PageMotion && (st.Scrolling() || math.Abs(float64(target-st.Y())) > .5):
				f.gliding, f.glidePending, f.glideTo = true, true, target
				st.ScrollTo(0, target, a.tune.slowed(settingsGlide))
			case ok:
				f.gliding, f.glidePending = false, false
				st.ScrollTo(0, target)
				if math.Abs(float64(target-st.Y())) <= .5 && !st.Scrolling() {
					f.pinY, f.pinMax, f.pinPending = target, limit, false
				}
			}
		}
		if keyed {
			wantSeq := a.inputSeq
			if head, ok := f.secHeads[p.id]; ok && head.Valid() {
				f.focusSection = ""
				f.focusSectionKey = false
				if c := a.uiCtx(); c != nil {
					c.Post(func() {
						if a.inputSeq != wantSeq || a.Screen != ScreenSettings || c.FocusInOverlay() {
							return
						}
						if head.Valid() {
							head.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
						}
					})
				} else {
					head.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
				}
			} else {
				f.focusSection = p.id
				f.focusSectionKey = true
				f.focusSectionSeq = wantSeq
			}
		}
	})
	col := func() style.Color {
		if active() {
			return bp().fg
		}
		return idle()
	}
	weight := func() style.Weight {
		if active() {
			return 600
		}
		return 500
	}
	it.Children(func() {
		ui.Icon(p.icon).Style(style.FontSize(15), style.TextColor(func() style.Color {
			if active() {
				return bp().accent
			}
			return idle()
		}))
		ui.Text(title).Style(style.FontSize(13), style.FontWeight(weight), style.TextColor(col), style.Grow(1), style.SingleLine(true))
		type navMarkKey struct {
			ic  *ui.SVG
			col style.Color
		}
		ui.DynamicOn(func() navMarkKey {
			ic, mark := a.navMark(p.id)
			return navMarkKey{ic: ic, col: mark}
		}, func(mk navMarkKey) {
			if mk.ic != nil {
				ui.Icon(mk.ic).Style(style.FontSize(13), style.TextColor(mk.col))
			}
		})
	})
}

// navMark is a page's mark in the navigation: the board and the section
// heads carry the values, so the navigation shows only what needs a look.
func (a *App) navMark(page string) (*ui.SVG, style.Color) {
	if page == "updates" {
		_ = a.sig.revUpdater.Get()
		if a.Updater != nil && a.Updater.HasPrompt() {
			if a.Updater.IsBreakingUpdate() {
				return icWarn, adaptiveInk.Bad
			}
			return icDown, adaptiveInk.Accent
		}
	}
	if page == "connection" && a.BrowserDemo != nil && a.BrowserDemo.AvailableUpdate != nil {
		_ = a.sig.revUpdater.Get()
		if upd := a.BrowserDemo.AvailableUpdate(); upd != nil && upd.Version != "" {
			return icDown, adaptiveInk.Accent
		}
	}
	if page == "files" {
		if st := a.browserFilesStatus(); st != nil {
			s := st.Get()
			if s.MirrorError != "" || s.ZipError != "" {
				return icCross, adaptiveInk.Bad
			}
			if s.Supported && s.State == "prompt" {
				return icWarn, adaptiveInk.Warn
			}
		}
	}
	_ = a.sig.revConfig.Get()
	for key := range a.Store.Config.Failed {
		for i := range configFields {
			if configFields[i].key == key && configFields[i].section == page {
				return icCross, adaptiveInk.Bad
			}
		}
	}
	if page != "account" && page != "server" {
		return nil, style.Color{}
	}
	_ = a.sig.revServer.Get()
	sv := &a.Store.Server
	if sv.Read.IsZero() {
		return nil, style.Color{}
	}
	switch page {
	case "account":
		if st := accountState(sv.Wrapper, sv.WrapperErr); st.kind == pillBad {
			return icCross, adaptiveInk.Bad
		} else if st.problem != "" || activeAccountIssue(sv.Accounts) != accountIssueNone {
			return icWarn, adaptiveInk.Warn
		}
	case "server":
		if sv.Health == nil || sv.Health.Status != "ok" {
			return icWarn, adaptiveInk.Warn
		}
	}
	return nil, style.Color{}
}

func (a *App) consoleURL() string {
	if a.Store.Client() == nil {
		return "/console/"
	}
	return a.Store.Client().Base() + "/console/"
}

// fieldBox is a one-line text input in the design's look: the box and the
// input inside it.
func fieldBox(key string, value *ui.Signal[string], placeholder string, monoFace bool) (box ui.Element, in *ui.TextInputElement) {
	return fieldBoxUnitLabeled(key, placeholder, value, placeholder, monoFace, "")
}

// fieldBoxLabeled is fieldBox with an explicit accessible label distinct from
// its example placeholder text.
func fieldBoxLabeled(key, label string, value *ui.Signal[string], placeholder string, monoFace bool) (box ui.Element, in *ui.TextInputElement) {
	return fieldBoxUnitLabeled(key, label, value, placeholder, monoFace, "")
}

// A field's room either side of its text, and between its text and its unit,
// in DIPs.
const fieldPadX, fieldUnitGap = 10, 6

// fieldBoxAdornment wraps a non-focusable prefix/suffix inside an input box
// (such as a unit label or search icon) at full inner height so clicking it
// focuses the text input without stealing focus or adding a Tab stop.
func fieldBoxAdornment(focus func(), pad style.Edges, children func()) ui.Element {
	return ui.Row().Role(ui.RoleNone).KeepFocus().OnClick(focus).Style(
		style.Height(style.Fill),
		style.Align(style.Center),
		style.Padding(pad),
		style.NoShrink(true),
		uikit.StTextCursor,
	).Children(children)
}

// fieldBoxShell shares the outer inputRowBox frame, full-height TextInputBase
// setup, and focus-frame reveal binding across fieldBox, fieldBoxUnit, and
// fieldBoxSecret.
func fieldBoxShell(key, label string, value *ui.Signal[string], placeholder string, monoFace bool, inPad, boxPad style.Edges, trailing func(ui.Element, *ui.TextInputElement)) (box ui.Element, in *ui.TextInputElement) {
	box = inputRowBox("",
		style.Grow(1),
		style.Height(func() style.Length {
			if uikit.PhoneLayout() {
				return style.Px(40)
			}
			return style.Px(32)
		}),
		style.Padding(boxPad),
	)
	box.Children(func() {
		in = ui.TextInputBase(value).Placeholder(placeholder)
		fontAttr := style.FontSize(13)
		if monoFace {
			fontAttr = style.Of(style.Font(MonoFont), style.FontSize(12))
		}
		in.Key(key).FocusRing(false).Style(
			uikit.StSingleLineInput,
			style.Padding(inPad),
			fontAttr,
		)
		if label != "" {
			in.Label(label)
		}
		if trailing != nil {
			trailing(box, in)
		}
	})
	uikit.BindInputFocusFrame(box, in.Element, radiusControl, inputFrameBorderHitSlop, in.Focused)
	return box, in
}

// fieldBoxUnit is fieldBox with unit, when there is one, at its right.
func fieldBoxUnit(key string, value *ui.Signal[string], placeholder string, monoFace bool, unit string) (box ui.Element, in *ui.TextInputElement) {
	return fieldBoxUnitLabeled(key, placeholder, value, placeholder, monoFace, unit)
}

// fieldBoxUnitLabeled is fieldBoxUnit with an explicit accessible label.
func fieldBoxUnitLabeled(key, label string, value *ui.Signal[string], placeholder string, monoFace bool, unit string) (box ui.Element, in *ui.TextInputElement) {
	if unit == "" {
		return fieldBoxShell(key, label, value, placeholder, monoFace, style.Pad(0, fieldPadX, 0, fieldPadX), style.Pad(0), nil)
	}
	c := ui.Current()
	return fieldBoxShell(key, label, value, placeholder, monoFace, style.Pad(0, fieldUnitGap, 0, fieldPadX), style.Pad(0), func(box ui.Element, in *ui.TextInputElement) {
		fieldBoxAdornment(func() { uikit.FocusInputFrame(c, box, in) }, style.Pad(0, fieldPadX, 0, 0), func() {
			ui.Text(unit).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted), style.SingleLine(true))
		})
	})
}

// fieldBoxSecret is fieldBox with an inline eye toggle button at its right edge
// so secrets stay masked by default but can be revealed on demand.
func fieldBoxSecret(key string, value *ui.Signal[string], shown *ui.Signal[bool], placeholder string, monoFace bool) (box ui.Element, in *ui.TextInputElement) {
	return fieldBoxSecretLabeled(key, placeholder, value, shown, placeholder, monoFace)
}

// fieldBoxSecretLabeled is fieldBoxSecret with an explicit accessible label.
func fieldBoxSecretLabeled(key, label string, value *ui.Signal[string], shown *ui.Signal[bool], placeholder string, monoFace bool) (box ui.Element, in *ui.TextInputElement) {
	box, in = fieldBoxShell(key, label, value, placeholder, monoFace, style.Pad(0, 4, 0, fieldPadX), style.Pad(0, 4, 0, 0), func(_ ui.Element, _ *ui.TextInputElement) {
		ui.DynamicOn(func() bool { return shown.Get() }, func(vis bool) {
			ic := icEye
			lbl := locales.ActionShow()
			if vis {
				ic = icEyeOff
				lbl = locales.ActionHide()
			}
			ui.ButtonBase().Key(key+"-eye").Label(lbl).Style(
				style.Dynamic(func() style.Attr {
					if uikit.PhoneLayout() {
						return style.Of(style.Width(34), style.Height(34))
					}
					return style.Of(style.Width(26), style.Height(26))
				}),
				style.Radius(radiusInner),
				style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
				uikit.StPointerCursor, style.Hover(style.Background(adaptiveInk.Wash)),
			).OnClick(func() {
				shown.Set(!shown.Peek())
			}).Children(func() {
				ui.Icon(ic).Style(style.FontSize(14), style.TextColor(adaptiveInk.Muted))
			})
		})
	})
	in.Password(func() bool { return !shown.Get() })
	return box, in
}

// field is fieldBox's input.
func field(key string, value *ui.Signal[string], placeholder string, monoFace bool) *ui.TextInputElement {
	_, in := fieldBox(key, value, placeholder, monoFace)
	return in
}

// fieldLabeled is fieldBoxLabeled's input.
func fieldLabeled(key, label string, value *ui.Signal[string], placeholder string, monoFace bool) *ui.TextInputElement {
	_, in := fieldBoxLabeled(key, label, value, placeholder, monoFace)
	return in
}
