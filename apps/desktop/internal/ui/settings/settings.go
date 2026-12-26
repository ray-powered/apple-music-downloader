package settings

import (
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/cdnopt"
	"amdl/apps/desktop/internal/ui/orderlist"
	"amdl/apps/desktop/internal/ui/setupupgrade"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	wallpaperui "amdl/apps/desktop/internal/ui/wallpaper"
	"amdl/apps/desktop/internal/updater"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

// SettingsForm is the Settings screen's state between frames.
type SettingsForm struct {
	// page is the section the navigation marks: "" for the status board, a
	// section of the backend, or one of the app's own. The
	// sections run as one page; page follows its scroll.
	Page string
	// tops are the sections' tops in the window, and areaTop the scroll
	// area's, as the last frame laid them out at scroll laidY.
	Tops    map[string]float32
	AreaTop float32
	laidY   float32
	// pin is a section held at the top until the user scrolls (while pinSet
	// is true, allowing "" to pin Status), while the sections above it may
	// still grow as their state arrives; pinY is where it put the scroll last.
	// gliding is a navigation click's smooth scroll to it, which glideTo is
	// the end of.
	Pin        string
	PinSet     bool
	PinY       float32
	PinPending bool
	// pinOff is how far below the pinned section's top the page stays: 0
	// for the navigation's pin, where the user had scrolled for a pin that
	// holds their place across a reconnect.
	pinOff float32
	// pinMax is the scroll's end when the pin last placed it: a scroll that
	// moved because the page's length changed is not the user's.
	pinMax       float32
	Gliding      bool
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
	Loaded          bool
	Draft           mode.Settings
	syncedRemoteURL string
	theme           int
	Testing         bool
	testSeq         uint64
	// testFrom is when the running test started.
	testFrom     time.Time
	Checks       []mode.Check
	Tested       string
	testedChecks map[string][]mode.Check
	testedSeq    map[string]uint64
	inFlight     map[string]int
	Edit         fieldEdit
	Login        setupupgrade.LoginForm
	Order        orderlist.Drag
	CodecField   *ConfigField
	DrmOrder     orderlist.DrmOrderDrag
	// syncGuide is the open library-sync onboarding confirmation sheet.
	setupupgrade.GuideFields
	// flacMigratePrompt shows an inline migration-guide shortcut under
	// download.lossless_format after switching from ALAC to FLAC in this
	// Settings session until dismissed or switched back to ALAC.
	FlacMigratePrompt bool
	// flacPNGWarnDismissed hides the inline FLAC + PNG cover warning for the
	// current Settings session until the user changes a related setting.
	FlacPNGWarnDismissed bool
	// alacRepairPromptDismissed hides the inline ALAC repair banner until re-enabled.
	alacRepairPromptDismissed bool
	cdnopt.State
	// Diagnostic bundle export state in Settings -> Logs.
	Exporting        bool
	ExportSince      time.Time
	ExportPath       string
	ExportErr        string
	ExportCopiedPath string
	ExportCopiedAt   time.Time
	// Portable configuration export/import state in Settings -> Server.
	CfgExporting    bool
	CfgExportSince  time.Time
	CfgImporting    bool
	CfgImportSince  time.Time
	CfgFeedback     string
	CfgFeedbackTone int // 0=none, 1=ok, 2=warn, 3=bad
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
	WrapperImport wrapperImportState

	// First-entry warm gate: hold the previous screen briefly while initial
	// Server/Config state is fetched so fast local/Wasm answers land directly
	// on populated Settings without flashing a skeleton frame.
	Warming    bool
	warmCancel func()

	// The opening layout grows around the first visible section. Remember
	// that section, the offset into it and the last one in view for Back.
	Opening *settingsWindow
	resume  settingsViewport

	// Reactive signals and mounted element references.
	PageSig          *ui.Signal[string]
	themeSig         *ui.Signal[int]
	RemoteURLSig     *ui.Signal[string]
	LyricSizeDraft   *ui.Signal[string]
	LyricSizeDirty   *ui.Signal[bool]
	LyricSizeInvalid *ui.Signal[bool]
	demoVersion      *ui.Signal[string]
	DemoDatabase     *ui.Signal[string]
	demoWisp         *ui.Signal[string]
	demoSaveError    *ui.Signal[bool]
	BrowserFiles     *ui.Signal[setupupgrade.BrowserFileStatus]

	followTick      *ui.Signal[uint64]
	SecEls          map[string]ui.Element
	secHeads        map[string]ui.Element
	secSizes        map[string]ui.Reader[ui.Size]
	FocusSection    string
	FocusSectionKey bool
	FocusSectionSeq uint64
}

func (f *SettingsForm) EnsureSignals() {
	if f.PageSig == nil {
		f.PageSig = ui.NewSignal(f.Page)
	}
	if f.themeSig == nil {
		f.themeSig = ui.NewSignal(f.theme)
	}
	if f.RemoteURLSig == nil {
		f.RemoteURLSig = ui.NewSignal(f.Draft.RemoteURL)
	}
	if f.LyricSizeDraft == nil {
		f.LyricSizeDraft = ui.NewSignal("")
	}
	if f.LyricSizeDirty == nil {
		f.LyricSizeDirty = ui.NewSignal(false)
	}
	if f.LyricSizeInvalid == nil {
		f.LyricSizeInvalid = ui.NewSignal(false)
	}
	if f.SyncGuideOpen == nil {
		f.SyncGuideOpen = ui.NewSignal(f.SyncGuide != nil && f.SyncGuide.Open)
	}
	if f.followTick == nil {
		f.followTick = ui.NewSignal(uint64(0))
	}
	if f.SecEls == nil {
		f.SecEls = map[string]ui.Element{}
	}
	if f.secHeads == nil {
		f.secHeads = map[string]ui.Element{}
	}
	if f.secSizes == nil {
		f.secSizes = map[string]ui.Reader[ui.Size]{}
	}
	if f.Tops == nil {
		f.Tops = map[string]float32{}
	}
}

// SettingsWarmCap bounds how long a first entry into Settings waits on the
// previous screen for the initial Server/Config snapshot before falling through
// to Settings' isomorphic skeleton. Local and LAN/Wasm backends typically
// answer in 5–30ms (1–2 frames), well within this cap.
const SettingsWarmCap = 150 * time.Millisecond

// Waited reports whether the request that is on its way (active) left at
// since at least statusDelay ago: only then does the screen show its waiting
// state, grey a control or dim the last results. Until then it schedules a
// reactive wakeup at statusDelay, so a quick answer shows its result alone.
func (a View) Waited(active bool, since time.Time) bool {
	if !active {
		return false
	}
	_ = uikit.WaitedTick.Get()
	c := a.UiCtx()
	d := c.Now().Sub(since)
	if d >= uikit.StatusDelay {
		return true
	}
	cancel := c.After(uikit.StatusDelay-d, func() {
		uikit.WaitedTick.Set(uikit.WaitedTick.Peek() + 1)
	})
	ui.OnCleanup(cancel)
	return false
}

// SettingsPage is a page of Settings' navigation.
type SettingsPage struct {
	Id    string
	Label func() string
	Icon  *ui.SVG
}

// Navigation, reading order and scroll tracking all use this list. Keep
// section IDs stable: menus and status tiles open them directly.
type settingsNavGroup struct {
	Title   func() string
	backend bool
	Pages   []SettingsPage
}

var SettingsNav = []settingsNavGroup{
	{Pages: []SettingsPage{{"", locales.SettingsNavStatus, uitheme.IcSystem}}},
	{Title: locales.SettingsNavMusic, backend: true, Pages: []SettingsPage{
		{"account", locales.SettingsNavAccount, uitheme.IcPerson},
		{"library_sync", locales.SettingsNavLibrarySync, uitheme.IcSync},
	}},
	{Title: locales.SettingsNavDownloads, backend: true, Pages: []SettingsPage{
		{"quality", locales.SettingsNavQuality, uitheme.IcNote},
		{"music_video", locales.SettingsNavMusicVideo, uitheme.IcVideo},
		{"files", locales.SettingsNavFiles, uitheme.IcDisk},
		{"lyrics_artwork", locales.SettingsNavLyricsArtwork, uitheme.IcLibrary},
		{"jobs", locales.SettingsNavJobs, uitheme.IcQueue},
		{"rules", locales.SettingsNavRules, uitheme.IcSliders},
		{"hooks", locales.SettingsNavHooks, uitheme.IcLink},
	}},
	{Title: locales.SettingsNavMaintenance, backend: true, Pages: []SettingsPage{
		{"network", locales.FieldGroupNetwork, uitheme.IcGlobe},
		{"server", locales.SettingsNavServer, uitheme.IcServer},
		{"logging", locales.SettingsNavLogging, uitheme.IcClock},
		{"migrations", locales.SettingsNavMigrations, uitheme.IcBolt},
	}},
	{Title: locales.SettingsNavThisApp, Pages: []SettingsPage{
		{"connection", locales.SettingsNavConnection, uitheme.IcLaptop},
		{"appearance", locales.SettingsNavAppearance, uitheme.IcSettings},
		{"playback", locales.PlayerTitle, uitheme.IcHeadset},
		{"updates", locales.SettingsNavUpdates, uitheme.IcDown},
		{"about", locales.SettingsNavAbout, uitheme.IcInfo},
	}},
}

var themeNames = []string{"system", "light", "dark"}

// GoSettings opens Settings at page.
func (a View) GoSettings(page string) {
	if a.SetupBlocksNavigation() {
		return
	}
	a.GoSettingsAllowed(page)
}

func (a View) GoSettingsAllowed(page string) {
	a.ShowSection(page)
	target := page
	if target == "status" {
		if a.IsPhoneNow() {
			target = "status"
		} else {
			target = ""
		}
	} else if target == "" && a.IsPhoneNow() && a.Settings().Mode == "" {
		target = "connection"
	}
	(*a.MobileSettingsPending()) = target
	a.SetMobileSettingsSection(target)
	a.GoScreenAllowed(uikit.ScreenSettings, a.AutoFocusHome())
}

// ShowSection brings section id to the top of Settings' page and holds it
// there until the user scrolls.
func (a View) ShowSection(id string) {
	a.CancelPendingRouteJob()
	if id == "status" {
		id = ""
	}
	f := a.Form()
	f.pinSection(id)
	if m := f.Opening; m != nil && a.Screen() == uikit.ScreenSettings {
		r := m.span.Peek()
		if i, ok := m.order[id]; ok && (i < r.start || i >= r.end || f.Tops[id] > m.St.MaxY()+.5) {
			// Even a mounted heading may not reach the top yet. Glide
			// as the form grows instead of jumping to each temporary end.
			f.Gliding, f.glidePending, f.glideTo = true, true, -1
		}
	}
	a.Sync()
}

// The desktop settings window uses pin (not just the navigation highlight)
// to choose the sections it mounts on the first frame.
func (f *SettingsForm) pinSection(id string) {
	f.Page, f.Pin, f.PinSet, f.PinY, f.PinPending, f.pinOff, f.Gliding, f.glidePending = id, id, true, -1, false, 0, false, false
	if f.PageSig != nil {
		f.PageSig.Set(id)
	}
}

// WarmSettings kicks off Settings' server and config fetches when reachable and
// unloaded (or invalidated), so hovering a sidebar entry or opening Settings
// lands directly on live data instead of flashing an empty skeleton.
func (a View) WarmSettings() {
	if a.Store() == nil || a.isUnreachable() {
		return
	}
	if a.Store().Server.Read.IsZero() || a.Store().Server.Stale() {
		a.Store().WatchServer()
	}
	if a.Store().Config.Values == nil || a.Store().Config.Stale() {
		a.Store().WatchConfig()
	}
	if !a.Store().DRM.Loaded && !a.Store().DRM.Loading {
		a.Store().LoadDRM()
	}
}

func (a View) SettingsNeedsWarm() bool {
	if a.Store() == nil || a.isUnreachable() {
		return false
	}
	serverCold := a.Store().Server.Read.IsZero()
	configCold := a.Store().Config.Values == nil && a.Store().Config.Err == ""
	return serverCold || configCold
}

func (a View) BeginSettingsWarm() {
	a.CancelPendingRouteJob()
	a.WarmSettings()
	if a.Form().Warming {
		return
	}
	a.Form().Warming = true
	if a.Ctx() != nil {
		a.Form().warmCancel = a.Ctx().After(SettingsWarmCap, a.FinishSettingsWarm)
	}
	a.Sync()
}

func (a View) CancelSettingsWarm() {
	if a.Form().warmCancel != nil {
		a.Form().warmCancel()
		a.Form().warmCancel = nil
	}
	a.Form().Warming = false
	(*a.MobileSettingsPending()) = ""
}

func (a View) FinishSettingsWarm() {
	if !a.Form().Warming {
		return
	}
	pending := (*a.MobileSettingsPending())
	a.CancelSettingsWarm()
	if pending != "" {
		a.SetMobileSettingsSection(pending)
		if a.Form().PageSig != nil {
			if pending == "status" {
				a.Form().PageSig.Set("")
			} else {
				a.Form().PageSig.Set(pending)
			}
		}
	}
	a.EnterScreenNow(uikit.ScreenSettings, false)
}

func (a View) isUnreachable() bool {
	s := a.Store()
	return a.Actions().StartErr() != "" || s.Client() == nil || s.Conn.Phase == client.Offline
}

func (a View) settingsPadX() float32 {
	// Take spare room for the margins gradually. A step at 900 DIP
	// would shrink the content by 23 DIP when the pane grows by one.
	const regularWidth = 900
	return max(settingsCompactPad, settingsPad-max(0, regularWidth-a.PageWidth())/2)
}

func (a View) SettingsWidth() float32 {
	if a.IsPhone() {
		return max(0, a.PageWidth()-2*uikit.MobileSettingsPadX)
	}
	pad := a.settingsPadX()
	return min(max(a.PageWidth()-SettingsNavWidth-2*pad, 320), settingsMaxWidth)
}

func (a View) Render() {
	a.EnsureSignals()
	f := a.Form()
	f.Edit.Init()
	if !f.Loaded {
		f.Loaded, f.Draft = true, a.Settings()
		f.syncedRemoteURL = a.Settings().RemoteURL
		f.theme = 0
		for i, n := range themeNames {
			if n == a.Settings().Theme {
				f.theme = i
			}
		}
	}
	f.EnsureSignals()

	if a.BrowserFiles() != nil && a.BrowserFiles().Watch != nil {
		f.BrowserFiles = a.BrowserFiles().SharedStatus()
	}
	width := a.SettingsWidth
	available := ui.NewMemo(a.settingsBackendAvailable)
	ui.DynamicOn(a.IsPhone, func(phone bool) {
		if phone {
			// Phone uses a 2-level drill-down and bypasses settingsWindow /
			// followSections completely so nothing gets clipped or staged.
			f.Opening = nil
			ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
				a.mobileSettings(width, available.Get)
				a.restartBar(width)
			})
			return
		}
		// Follow both navigation clicks and scroll-driven changes. The
		// phone index and the explicit Status detail share desktop id "".
		ui.Watch(f.PageSig.Get, func(id, _ string) {
			if id == "" && a.MobileSettingsSectionSignal().Peek() == "status" {
				return
			}
			a.SetMobileSettingsSection(id)
		})
		var area, contentEl ui.Element
		ui.Row().Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
			a.settingsNavigation(available.Get)
			ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
				area = a.ScrollPane("settings", 0, func(sc uikit.ScrollViewport) {
					ui.Column().Style(
						style.Width(style.Fill), style.Align(style.Center),
						style.Dynamic(func() style.Attr {
							pad := a.settingsPadX()
							return style.Padding(SettingsPinRoom, pad, settingsBottomRoom, pad)
						}),
					).Children(func() {
						contentEl = ui.Column().Style(
							style.Width(func() style.Length { return style.Px(width()) }),
							style.Gap(SettingsSectionGap),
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
	a.SyncGuideDialog()
}

// findSettingsPage resolves a mobile Settings drill-down key ("status" maps to
// the desktop Status page id "") and reports its group and host-adjusted label/icon.
func (a View) findSettingsPage(sec string) (SettingsPage, settingsNavGroup, bool) {
	id := sec
	if id == "status" {
		id = ""
	}
	for _, group := range SettingsNav {
		for _, p := range group.Pages {
			if p.Id == id && a.ShowSettingsPage(p) {
				return a.SettingsPageForHost(p), group, true
			}
		}
	}
	return SettingsPage{}, settingsNavGroup{}, false
}

func (a View) mobileSettings(width func() float32, available func() bool) {
	a.watchSettingsPolling()
	ui.Watch(a.MobileSettingsSection, func(sec, _ string) {
		if sec == "" {
			a.Form().pinSection("")
		} else if page, _, ok := a.findSettingsPage(sec); ok {
			a.Form().pinSection(page.Id)
		}
	})
	ui.DynamicOn(a.MobileSettingsSection, func(sec string) {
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

func (a View) mobileSettingsIndex(available func() bool) {
	sc := a.ScrollArea("settings-mobile-index", 0, func() {
		ui.Column().Style(
			style.Width(style.Fill),
			style.Dynamic(func() style.Attr {
				return style.Padding(12, uikit.MobileSettingsPadX, a.PageBottomInset()+24, uikit.MobileSettingsPadX)
			}),
			style.Gap(14),
		).Children(func() {
			uikit.Display(locales.NavSettings(), 24).Role(ui.RoleHeading).Level(1).Style(style.SingleLine(true))
			ui.Show(a.mobileSettingsUtilityVisible, a.mobileSettingsUtilityCard)
			settingsGroups(available, func(group settingsNavGroup) {
				var pages []SettingsPage
				for _, p := range group.Pages {
					if a.ShowSettingsPage(p) {
						pages = append(pages, a.SettingsPageForHost(p))
					}
				}
				if len(pages) == 0 {
					return
				}
				ui.Column().Style(style.Gap(6)).Children(func() {
					if group.Title != nil {
						ui.Text(group.Title()).Role(ui.RoleHeading).Level(2).Style(
							style.FontSize(11.5), style.FontWeight(600), style.TextColor(uitheme.AdaptiveInk.Muted),
							style.SingleLine(true), style.Padding(4, 4, 0, 4),
						)
					}
					uikit.SettingsCard().Style(style.Padding(0), style.Gap(0), style.Overflow(style.Clip)).Children(func() {
						ui.Column().Style(style.Width(style.Fill)).Dividers(style.Rule{Width: 1, Color: uitheme.AdaptiveInk.Line}).Children(func() {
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

func (a View) mobileSettingsUtilityVisible() bool {
	if a.BrowserDemo() == nil && a.BrowserFiles() == nil {
		return true
	}
	if a.BrowserDemo() != nil || (a.BrowserConsole() && a.SwitchToClassicConsole() != nil) {
		return true
	}
	if !a.IsBrowserHost() && a.Updater() != nil {
		_ = a.RevUpdater().Get()
		if a.Updater().HasPrompt() {
			return true
		}
	}
	if st := a.BrowserFilesStatus(); st != nil {
		s := st.Get()
		if s.Supported && s.State == "prompt" {
			return true
		}
	}
	return false
}

func (a View) mobileSettingsUtilityCard() {
	type utilUpdateKey struct {
		show      bool
		title     string
		sub       string
		breaking  bool
		available bool
		demo      bool
	}
	readUpdate := func() utilUpdateKey {
		_ = a.RevUpdater().Get()
		if !a.IsBrowserHost() {
			if u := a.Updater(); u != nil && u.HasPrompt() {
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
		if d := a.BrowserDemo(); d != nil && d.AvailableUpdate != nil {
			if upd := d.AvailableUpdate(); upd != nil && upd.Version != "" {
				return utilUpdateKey{show: true, title: locales.SidebarUpdateAvailable(), sub: upd.Version, demo: true}
			}
		}
		return utilUpdateKey{}
	}
	stateFn := func() uikit.ServerStatus {
		_ = a.RevConn().Get()
		_ = a.RevServer().Get()
		_ = a.RuntimeSettings()
		return a.ServerState()
	}

	uikit.SettingsCard().Key("settings-mobile-utility").Style(style.Padding(0), style.Gap(0), style.Overflow(style.Clip)).Children(func() {
		ui.Column().Style(style.Width(style.Fill)).Dividers(style.Rule{Width: 1, Color: uitheme.AdaptiveInk.Line}).Children(func() {
			// Server connection status row.
			if a.BrowserDemo() == nil && a.BrowserFiles() == nil {
				srv := ui.ButtonBase().Key("mobile-util-server").Label(locales.SidebarConnectionSettings()).Style(
					style.Width(style.Fill), style.MinHeight(56), style.Padding(10, 14), style.Gap(12),
					style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer),
					style.Hover(style.Background(uitheme.AdaptiveInk.Track)),
					style.Pressed(style.Background(uitheme.AdaptiveInk.TrackPressed)),
				)
				srv.OnClick(func() {
					if ActiveAccountIssue(a.Store().Server.Accounts) != AccountIssueNone {
						a.SetMobileSettingsSection("account")
						return
					}
					a.SetMobileSettingsSection("connection")
				})
				srv.Children(func() {
					ui.Box().Style(
						style.Width(34), style.Height(34), style.Radius(uitheme.RadiusInner), style.NoShrink(true),
						style.Background(func() style.Color { return stateFn().Soft }),
						style.Align(style.Center), style.Justify(style.Center),
					).Children(func() {
						ui.Icon(func() *ui.SVG { return stateFn().Icon }).Style(
							style.FontSize(16),
							style.TextColor(func() style.Color { return stateFn().Fg }),
						)
					})
					ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(func() string { return stateFn().Host }).Style(
							style.FontSize(14), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"),
						)
						ui.Text(func() string { return stateFn().Word }).Style(
							style.FontSize(12), style.FontWeight(550), style.SingleLine(true), style.Ellipsis("…"),
							style.TextColor(func() style.Color { return stateFn().Fg }),
						)
					})
					ui.Icon(uitheme.IcForward).Style(style.FontSize(13), style.TextColor(uitheme.AdaptiveInk.Faint), style.NoShrink(true))
				})
			}

			// Update prompt row when an update is available.
			ui.Show(func() bool { return readUpdate().show }, func() {
				ui.DynamicOn(readUpdate, func(uk utilUpdateKey) {
					if !uk.show {
						return
					}
					softBg, badgeBg, iconFg, accentFg, ic := uitheme.AdaptiveInk.AccentSoft, uitheme.AdaptiveInk.Accent, uitheme.AdaptiveInk.AccentInk, uitheme.AdaptiveInk.Accent, uitheme.IcDown
					if uk.breaking {
						softBg, badgeBg, iconFg, accentFg, ic = uitheme.AdaptiveInk.BadSoft, uitheme.AdaptiveInk.Bad, uitheme.AdaptiveInk.Raise, uitheme.AdaptiveInk.Bad, uitheme.IcWarn
					}
					upd := ui.ButtonBase().Key("mobile-util-update").Label(uk.title).Style(
						style.Width(style.Fill), style.MinHeight(52), style.Padding(9, 14), style.Gap(12),
						style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer),
						style.Background(softBg),
						style.Hover(style.Background(uitheme.AdaptiveInk.Track)),
						style.Pressed(style.Background(uitheme.AdaptiveInk.TrackPressed)),
					)
					upd.OnClick(func() {
						if uk.demo {
							a.SetMobileSettingsSection("connection")
						} else {
							a.SetMobileSettingsSection("updates")
							if uk.available {
								a.OpenUpdateNotes()
							}
						}
					})
					upd.Children(func() {
						ui.Box().Style(
							style.Width(32), style.Height(32), style.Radius(uitheme.RadiusInner), style.NoShrink(true),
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
						ui.Icon(uitheme.IcForward).Style(style.FontSize(13), style.TextColor(accentFg), style.NoShrink(true))
					})
				})
			})

			// Browser folder permission recovery row (e.g. Android Chromium resets
			// File System Access grants between sessions).
			if files := a.BrowserFiles(); files != nil && files.Watch != nil {
				c := ui.Current()
				bfStatus := files.SharedStatus()
				op, _ := files.EnsureState()
				resume := files.RunAction(c, files.Resume)
				ui.Show(func() bool {
					s := bfStatus.Get()
					return s.Supported && s.State == "prompt"
				}, func() {
					row := ui.ButtonBase().Key("mobile-util-browser-files").Label(locales.BrowserFilesResume()).Style(
						style.Width(style.Fill), style.MinHeight(52), style.Padding(9, 14), style.Gap(12),
						style.Align(style.Center), style.Justify(style.Start), uikit.StPointerCursor,
						style.Background(uitheme.AdaptiveInk.WarnSoft),
						style.Hover(style.Background(uitheme.AdaptiveInk.Track)),
						style.Pressed(style.Background(uitheme.AdaptiveInk.TrackPressed)),
					).Disabled(func() bool { return op.Get().Busy })
					row.OnClick(resume)
					row.Children(func() {
						ui.Box().Style(
							style.Width(32), style.Height(32), style.Radius(uitheme.RadiusInner), style.NoShrink(true),
							style.Background(uitheme.AdaptiveInk.Warn), style.Align(style.Center), style.Justify(style.Center),
						).Children(func() {
							ui.Icon(uitheme.IcDisk).Style(style.FontSize(15), style.TextColor(uitheme.AdaptiveInk.Raise))
						})
						ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
							ui.Text(func() string { return locales.BrowserFilesPromptBannerTitle(bfStatus.Get().Name) }).Style(
								style.FontSize(13.5), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"),
							)
							ui.Text(locales.BrowserFilesPromptBannerBody()).Style(
								style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.Warn), style.SingleLine(true), style.Ellipsis("…"),
							)
						})
						ui.Icon(uitheme.IcForward).Style(style.FontSize(13), style.TextColor(uitheme.AdaptiveInk.Warn), style.NoShrink(true))
					})
				})
			}

			// Browser demo mode row.
			if a.BrowserDemo() != nil {
				title := a.BrowserDemo().Title()
				demo := ui.ButtonBase().Key("mobile-util-demo").Label(title).Style(
					style.Width(style.Fill), style.MinHeight(50), style.Padding(8, 14), style.Gap(12),
					style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer),
					style.Hover(style.Background(uitheme.AdaptiveInk.Track)),
					style.Pressed(style.Background(uitheme.AdaptiveInk.TrackPressed)),
				)
				demo.OnClick(func() { a.SetMobileSettingsSection("connection") })
				demo.Children(func() {
					ui.Box().Style(
						style.Width(32), style.Height(32), style.Radius(uitheme.RadiusInner), style.NoShrink(true),
						style.Background(uitheme.AdaptiveInk.AccentSoft), style.Align(style.Center), style.Justify(style.Center),
					).Children(func() {
						ui.Icon(uitheme.IcSliders).Style(style.FontSize(15), style.TextColor(uitheme.AdaptiveInk.Accent))
					})
					ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(title).Style(style.FontSize(13.5), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
						if a.BrowserDemo().Label != "" {
							ui.Text(a.BrowserDemo().Label).Style(
								style.FontSize(11.5), style.FontFeatures("tnum"),
								style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"),
							)
						}
					})
					ui.Icon(uitheme.IcForward).Style(style.FontSize(13), style.TextColor(uitheme.AdaptiveInk.Faint), style.NoShrink(true))
				})
			}

			// Classic web console escape hatch in browser console mode.
			if a.BrowserConsole() && a.SwitchToClassicConsole() != nil {
				btn := ui.ButtonBase().Key("mobile-util-classic").Label(locales.SidebarClassicConsole()).Style(
					style.Width(style.Fill), style.MinHeight(46), style.Padding(0, 14), style.Gap(12),
					style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer),
					style.Hover(style.Background(uitheme.AdaptiveInk.Track)),
					style.Pressed(style.Background(uitheme.AdaptiveInk.TrackPressed)),
				)
				btn.OnClick(a.SwitchToClassicConsole())
				btn.Children(func() {
					ui.Icon(uitheme.IcBack).Style(style.FontSize(15), style.TextColor(uitheme.AdaptiveInk.Muted), style.NoShrink(true))
					ui.Text(locales.SidebarClassicConsole()).Style(
						style.FontSize(13.5), style.FontWeight(550), style.TextColor(uitheme.AdaptiveInk.Muted),
						style.Grow(1), style.SingleLine(true), style.Ellipsis("…"),
					)
				})
			}
		})
	})
}

func (a View) mobileSettingsNavRow(p SettingsPage) {
	target := p.Id
	if target == "" {
		target = "status"
	}
	title := p.Label()
	it := ui.ButtonBase().Key("mobile-nav-"+target).Label(title).Style(
		style.Width(style.Fill), style.MinHeight(46), style.Padding(0, 14), style.Gap(12),
		style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer),
		style.Hover(style.Background(uitheme.AdaptiveInk.Track)),
		style.Pressed(style.Background(uitheme.AdaptiveInk.TrackPressed)),
	)
	it.OnClick(func() {
		a.SetMobileSettingsSection(target)
	})
	it.Children(func() {
		ui.Icon(p.Icon).Style(style.FontSize(16), style.TextColor(uitheme.AdaptiveInk.Muted), style.NoShrink(true))
		ui.Text(title).Style(
			style.FontSize(14), style.FontWeight(550), style.TextColor(uitheme.AdaptiveInk.Fg),
			style.Grow(1), style.Shrink(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"),
		)
		type navMarkKey struct {
			ic  *ui.SVG
			col style.Color
		}
		ui.DynamicOn(func() navMarkKey {
			ic, mark := a.NavMark(p.Id)
			return navMarkKey{ic: ic, col: mark}
		}, func(mk navMarkKey) {
			if mk.ic != nil {
				ui.Icon(mk.ic).Style(style.FontSize(13), style.TextColor(mk.col), style.NoShrink(true))
			}
		})
		ui.Icon(uitheme.IcForward).Style(style.FontSize(13), style.TextColor(uitheme.AdaptiveInk.Faint), style.NoShrink(true))
	})
}

func (a View) mobileSettingsDetail(sec string, page SettingsPage, isBackend bool, width func() float32, available func() bool) {
	var right func()
	if page.Id == "connection" && !a.BrowserConsole() && a.BrowserDemo() == nil {
		right = func() {
			ui.Show(func() bool {
				_ = a.RuntimeSettings()
				return a.Settings().Mode != ""
			}, func() {
				btn := uikit.Button(uikit.ButtonGhost, locales.SettingsSetupChecks(), nil).Style(style.Height(32), style.NoShrink(true))
				a.BindReturnFocus("setup-checks", btn)
				btn.OnClick(func() {
					a.RememberSetupReturn("setup-checks", btn.FocusVisible())
					a.OpenSetup(a.Settings().Mode)
				})
			})
		}
	}
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
		a.MobileHeaderBar("settings-mobile-head", locales.NavSettings(), page.Label(), func() {
			a.SetMobileSettingsSection("")
		}, right)
		sc := a.ScrollArea("settings-mobile-detail-"+sec, 0, func() {
			ui.Column().Style(
				style.Width(style.Fill),
				style.Dynamic(func() style.Attr {
					return style.Padding(14, uikit.MobileSettingsPadX, a.PageBottomInset()+24, uikit.MobileSettingsPadX)
				}),
				style.Gap(SettingsBodyGap),
			).Children(func() {
				if isBackend {
					ui.Show(available, func() {
						a.renderSettingsPageBody(page.Id, width, available)
					}, a.settingsUnavailable)
					return
				}
				a.renderSettingsPageBody(page.Id, width, available)
			})
		})
		sc.Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill))
	})
}

func (a View) renderSettingsPageBody(id string, width func() float32, available func() bool) {
	switch id {
	case "":
		ui.Show(available, func() { a.StatusBoard(width) }, a.settingsUnavailable)
	case "connection":
		a.connectionSettings()
	case "appearance":
		a.AppearanceSettings()
	case "playback":
		a.PlayerSettings()
	case "updates":
		a.updatesSettings()
	case "about":
		a.AboutSettings()
	case "migrations":
		a.migrationsSettings()
	default:
		a.BackendSection(id)
	}
}

func (a View) settingsBackendAvailable() bool {
	_ = a.RevServer().Get()
	_ = a.RevConn().Get()
	_ = a.RevSettingsForm().Get()
	_ = a.RuntimeSettings()
	return !a.Store().Server.Read.IsZero() || !a.isUnreachable()
}

// The pane and the index must agree while connecting and reconnecting.
// Leave the local controls mounted so a pending address survives both.
func settingsGroups(available func() bool, build func(settingsNavGroup)) {
	for _, group := range SettingsNav {
		if group.backend {
			ui.Show(available, func() { build(group) })
		} else {
			build(group)
		}
	}
}

func (a View) ShowSettingsPage(p SettingsPage) bool {
	if a.BrowserFiles() != nil {
		// The in-page backend has no listener, native proxy/CDN routing,
		// external processes, disk migrations or desktop updater.
		switch p.Id {
		case "server", "network", "hooks", "migrations", "updates":
			return false
		case "connection":
			return a.BrowserDemo() != nil
		}
	}
	return !(a.BrowserConsole() && p.Id == "updates" || p.Id == "playback" && a.Player() == nil)
}

// Keep the connection anchor for deep links and staged settings layout.
func (a View) SettingsPageForHost(p SettingsPage) SettingsPage {
	if a.BrowserDemo() != nil && p.Id == "connection" {
		p.Label, p.Icon = a.BrowserDemo().Title, uitheme.IcSliders
	}
	return p
}

func (a View) settingsNavigation(available func() bool) {
	c := ui.Current()
	navSt := a.ScrollState("settings-nav")
	// The extent changes on resize and when a connection adds sections.
	// Isolate it from the scroll offset so users can still browse the index.
	navExtent := ui.NewMemo(navSt.MaxY)
	pageSel := ui.NewSelector(a.Form().PageSig)
	bpMemo := ui.NewMemo(func() wallpaperui.WallpaperBackdropPalette {
		return a.WallpaperBackdropPalette(c)
	})
	// These labels sit directly over the wallpaper. Strengthen or invert just
	// their ink instead of covering the page with a second dimming slab.
	idle := ui.NewMemo(func() style.Color {
		bp := bpMemo.Get()
		if bp.Inverted {
			return bp.Muted
		}
		if a.Tokens().HasWallpaper {
			return uitheme.AdaptiveInk.Fg.Alpha(0.9)
		}
		return uitheme.AdaptiveInk.Muted
	})
	const navPadTop, navPadBottom float32 = 4, 12
	ui.Column().Style(
		style.Width(SettingsNavWidth),
		style.NoShrink(true),
		style.BorderColor(func() style.Color { return bpMemo.Get().Line }),
		style.BorderWidth(0, 1, 0, 0),
	).Children(func() {
		ui.Text(locales.NavSettings()).Style(
			style.Padding(12, 20, 8, 20), style.FontSize(16), style.FontWeight(650),
			style.TextColor(func() style.Color { return bpMemo.Get().Fg }),
		)
		ui.Box().Style(style.Grow(1), style.MinHeight(0)).Children(func() {
			nav := ui.ScrollView().Key("settings-nav").Style(
				style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
			).TrackScroll(navSt)
			a.BindScrollbar(nav)
			nav.Children(func() {
				ui.Column().Role(ui.RoleNavigation).Label(locales.NavSettings()).FocusGroup(ui.Vertical).Style(style.Padding(navPadTop, 10, navPadBottom, 10), style.Gap(2)).Children(func() {
					settingsGroups(available, func(group settingsNavGroup) {
						if group.Title != nil {
							ui.Text(group.Title()).Role(ui.RoleHeading).Level(2).Style(
								style.FontSize(11.5), style.FontWeight(600), style.TextColor(idle.Get),
								style.SingleLine(true), style.Padding(12, 10, 3, 10))
						}
						for _, p := range group.Pages {
							if a.ShowSettingsPage(p) {
								a.SettingsNavItem(nav, navSt, pageSel, navExtent, idle.Get, bpMemo.Get, a.SettingsPageForHost(p))
							}
						}
					})
				})
			})
			a.ScrollGlassEdgeFade("settings-nav", nav, navSt, navPadTop, navPadBottom)
		})
	})
	a.WatchScroll("settings-nav", navSt)
}

// Settings' page, in DIPs: the navigation's width, the room either side of
// the sections (tightened on compact/tablet panes), and the widest they grow.
const SettingsNavWidth, settingsPad, settingsCompactPad, settingsMaxWidth = 196, 28, 16, 1160

// SettingsPinRoom is how far below the page's top a section the navigation
// brings up stops, and where the first one sits: clear of the band the top
// edge fades in (scrollFade), so its title shows whole.
const SettingsPinRoom, settingsBottomRoom = uitheme.ScrollFade, 64

const SettingsHeadingHeight, SettingsBodyGap, SettingsSectionGap = 28, 14, 34

// restartBarWidth is the widest the restart bar grows; restartBarBottom
// keeps it inside the 64 DIPs the sections leave below themselves.
const restartBarWidth, restartBarHeight, restartBarBottom = 520, 44, 12

// restartBar offers the restart that applies the saved keys waiting for one
// (Config.PendingRestart) as a non-overlapping docked footer below the
// Settings scroll pane so it never covers controls in mid-scroll sections
// (w12-desk-cli-collision-11). A backend this app runs restarts by itself
// (Store.AutoRestart) and offers none.
func (a View) restartBar(width func() float32) {
	s := a.Store()
	cf := &s.Config
	ui.Show(func() bool {
		_ = a.RevConfig().Get()
		_ = a.RevServer().Get()
		return len(cf.PendingRestart) > 0 && !s.AutoRestart && !s.Server.Read.IsZero()
	}, func() {
		ui.Row().Key("restart-lane").Style(
			style.NoShrink(true),
			style.Width(style.Fill),
			style.BorderColor(uitheme.AdaptiveInk.Line), style.BorderWidth(1, 0, 0, 0),
			style.Dynamic(func() style.Attr {
				if a.IsPhone() {
					return style.Padding(8, uikit.MobileSettingsPadX, restartBarBottom+a.PageBottomInset(), uikit.MobileSettingsPadX)
				}
				pad := a.settingsPadX()
				return style.Padding(8, pad, restartBarBottom, pad)
			}),
			style.Justify(style.Center),
		).Children(func() {
			ui.Box().Style(
				style.Dynamic(func() style.Attr {
					if a.IsPhone() {
						return style.Of(style.Width(style.Fill), style.MaxWidth(restartBarWidth))
					}
					return style.Of(style.Width(style.Px(min(width(), restartBarWidth))))
				}),
				style.Height(restartBarHeight),
			).Children(func() {
				bar := ui.Row().Key("restart-bar").Style(
					style.Width(style.Fill),
					style.Height(style.Fill), style.Padding(7), style.PaddingStart(16), style.Gap(12),
					style.Radius(uitheme.RadiusFull), style.Align(style.Center),
					style.BorderWidth(1), style.BorderColor(uitheme.AdaptiveInk.Line),
				).Material(glass.Glass{})
				bar.Children(func() {
					ui.Text(func() string {
						_ = a.RevConfig().Get()
						names := strings.Join(PendingLabels(cf.PendingRestart), locales.SettingsListSeparator())
						return locales.SettingsRestartToApply(names)
					}).Style(style.FontSize(13), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.Shrink(1), style.MinWidth(0))
					ui.DynamicOn(func() bool {
						_ = a.RevConfig().Get()
						return cf.Restarting
					}, func(restarting bool) {
						text := locales.ActionRestart()
						if restarting {
							text = locales.ActionRestarting()
						}
						uikit.ButtonRoom(uikit.ButtonPrimary, text, locales.ActionRestarting(), nil, restarting).OnClick(func() {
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
func (a View) watchSettingsPolling() {
	c := ui.Current()
	s := a.Store()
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
		_ = a.RevConfig().Get()
		_ = a.RevServer().Get()
		_ = a.RevConn().Get()
		_ = a.RevJobStatus().Get()
		_ = a.RevSettingsForm().Get()
		_ = a.RuntimeSettings()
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

func (a View) settingsSections(width func() float32, available func() bool, sc uikit.ScrollViewport) {
	a.watchSettingsPolling()

	mount := a.settingsSection
	window := a.openSettingsWindow(sc, available)
	if window != nil {
		mount = window.mount
	}
	settingsGroups(available, func(group settingsNavGroup) {
		for _, page := range group.Pages {
			if !a.ShowSettingsPage(page) {
				continue
			}
			mount(a.SettingsPageForHost(page), func() {
				a.renderSettingsPageBody(page.Id, width, available)
			})
		}
	})
	if window != nil {
		window.marker = ui.Box().PassThrough(true).Style(
			style.Position(style.Absolute), style.Left(0), style.Width(1), style.Top(0), style.Bottom(0),
		).Placer(window)
	}
}

func (a View) settingsUnavailable() {
	s := a.Store()
	type downKey struct {
		mode     mode.Kind
		remote   string
		starting bool
		startErr string
		noClient bool
		phase    client.Phase
	}
	ui.DynamicOn(func() downKey {
		_ = a.RevConn().Get()
		_ = a.RevSettingsForm().Get()
		_ = a.RuntimeSettings()
		return downKey{
			mode:     a.Settings().Mode,
			remote:   a.Settings().RemoteURL,
			starting: a.Actions().Starting(),
			startErr: a.Actions().StartErr(),
			noClient: s.Client() == nil,
			phase:    s.Conn.Phase,
		}
	}, func(_ downKey) {
		a.Unreachable()
	})
}

// settingsSection is one section of Settings' page: its name over its
// content. Its top is kept for the navigation.
func (a View) settingsSection(p SettingsPage, body func()) {
	f := a.Form()
	f.EnsureSignals()
	sec := ui.Column().Key("section-" + p.Id).Style(style.Gap(SettingsBodyGap))
	f.SecEls[p.Id] = sec
	f.secSizes[p.Id] = sec.Size()
	ui.OnCleanup(func() {
		if cur, ok := f.SecEls[p.Id]; ok && cur == sec {
			delete(f.SecEls, p.Id)
			delete(f.secSizes, p.Id)
			delete(f.Tops, p.Id)
		}
	})
	if p.Id != "" && p.Id != "connection" {
		// Clip non-edge sections with a square hardware scissor so off-screen
		// sections cache O(1) ink bounds and skip painting during scroll.
		// NoShrink prevents flex-shrink rounding triggered by non-visible
		// overflow. Leave Status board (planet outer glow) and Connection
		// (edge-aligned mode cards and "Setup checks" focus rings) unclipped.
		sec.Style(style.Overflow(style.Clip), style.NoShrink(true))
	}
	sec.Children(func() {
		c := ui.Current()
		bpMemo := ui.NewMemo(func() wallpaperui.WallpaperBackdropPalette {
			return a.WallpaperBackdropPalette(c)
		})
		ui.Row().Style(style.Height(SettingsHeadingHeight), style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Icon(p.Icon).Style(style.FontSize(16), style.TextColor(func() style.Color { return bpMemo.Get().Muted }))
			head := uikit.Display(p.Label(), 20).Role(ui.RoleHeading).Level(1).TabStop(false).Style(
				style.SingleLine(true),
				style.TextColor(func() style.Color { return bpMemo.Get().Fg }),
			)
			f.secHeads[p.Id] = head
			ui.OnCleanup(func() {
				if cur, ok := f.secHeads[p.Id]; ok && cur == head {
					delete(f.secHeads, p.Id)
				}
			})
			if f.FocusSection == p.Id && f.FocusSectionKey {
				wantSeq := f.FocusSectionSeq
				f.FocusSection = ""
				f.FocusSectionKey = false
				uikit.AfterNextFrame(func() {
					if a.InputSeq() != wantSeq || a.Screen() != uikit.ScreenSettings || (c != nil && c.FocusInOverlay()) {
						return
					}
					if head.Valid() {
						head.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
					}
				})
			}
			if p.Id == "connection" && !a.BrowserConsole() && a.BrowserDemo() == nil {
				ui.Show(func() bool {
					_ = a.RuntimeSettings()
					return a.Settings().Mode != ""
				}, func() {
					ui.Box().Style(style.Grow(1))
					btn := ui.ButtonBase().Group().Style(
						uikit.StBtnGhost,
						style.Dynamic(func() style.Attr {
							bp := bpMemo.Get()
							if !bp.Inverted {
								return style.Attr{}
							}
							return style.Of(
								style.Hover(style.Background(bp.HoverBg)),
								style.Pressed(style.Background(bp.ActiveBg)),
							)
						}),
					)
					btn.Children(func() {
						ui.Text(locales.SettingsSetupChecks()).Style(
							style.FontSize(12.5), style.FontWeight(500), style.SingleLine(true),
							style.Dynamic(func() style.Attr {
								bp := bpMemo.Get()
								if !bp.Inverted {
									return uikit.StGhostChildInk
								}
								return style.Of(
									style.TextColor(bp.Muted),
									style.GroupHover(style.TextColor(bp.Fg)),
									style.GroupPressed(style.TextColor(bp.Fg)),
								)
							}),
						)
					})
					a.BindReturnFocus("setup-checks", btn)
					btn.OnClick(func() {
						a.RememberSetupReturn("setup-checks", btn.FocusVisible())
						a.OpenSetup(a.Settings().Mode)
					})
				})
			}
		})
		body()
	})
}

func (f *SettingsForm) refreshBounds(area, contentEl ui.Element) {
	if !area.Valid() || !contentEl.Valid() {
		return
	}
	view := area.Bounds()
	f.AreaTop = view.Y
	contentTop := contentEl.Bounds().Y
	for id, el := range f.SecEls {
		if !el.Valid() {
			delete(f.Tops, id)
			continue
		}
		if b := el.Bounds(); b.H > 0 {
			// Scroll-invariant offset from contentEl's top (which already sits
			// settingsPinRoom below area's top), so f.tops[id] is directly the
			// scroll Y that pins section id at settingsPinRoom.
			f.Tops[id] = b.Y - contentTop
		} else {
			delete(f.Tops, id)
		}
	}
}

// Remember the visible range from content-relative measurements. Scroll
// events never need to walk the element tree for window coordinates.
func (f *SettingsForm) rememberViewport(y, height float32) {
	nearest, furthest := float32(-1), float32(-math.MaxFloat32)
	for id, start := range f.Tops {
		if start <= y && start > nearest {
			nearest = start
			f.resume.first, f.resume.offset = id, y-start
		}
		if start+SettingsPinRoom < y+height && start > furthest {
			furthest = start
			f.resume.last = id
		}
	}
}

// A long jump across sections should finish on its last moving frame.
// A spring can sit on the penultimate pixel before settling on the target.
var SettingsGlide = ui.Animation{Duration: 360 * time.Millisecond, Ease: uikit.RevealEase}

// followSections keeps a pinned section at the top until the user scrolls,
// and else marks in the navigation the section at the top of the page.
func (a View) followSections(area, contentEl ui.Element) {
	f := a.Form()
	st := a.ScrollState("settings")
	areaSize := area.Size()
	contentSize := contentEl.Size()
	ui.WatchFunc(func() struct{} {
		_ = a.RevSettingsForm().Get()
		_ = areaSize.Get()
		_ = contentSize.Get()
		for _, sz := range f.secSizes {
			_ = sz.Get()
		}
		return struct{}{}
	}, func(_, _ struct{}) {
		f.refreshBounds(area, contentEl)
		uikit.BumpSignal(f.followTick)
	}, nil)

	ui.WatchFunc(func() struct{} {
		_ = a.ScreenSignal().Get()
		_ = a.RuntimeSettings()
		_ = st.Y()
		_ = st.MaxY()
		_ = st.Scrolling()
		_ = f.followTick.Get()
		return struct{}{}
	}, func(_, _ struct{}) {
		if a.ScreenSignal().Peek() != uikit.ScreenSettings {
			return
		}
		yNow, maxY, scrolling := st.Y(), st.MaxY(), st.Scrolling()
		f.rememberViewport(yNow, areaSize.Peek().Height)
		down := a.Store().Server.Read.IsZero() && a.isUnreachable()
		full := !down && !a.Store().Server.Read.IsZero()
		if f.laid && full != f.full && f.Page != "" && !f.PinSet {
			var off float32
			if top, ok := f.Tops[f.Page]; ok {
				off = yNow - top
			}
			f.Pin, f.PinSet, f.PinY, f.PinPending, f.pinOff, f.Gliding, f.glidePending = f.Page, true, -1, false, off, false, false
		}
		f.laid, f.full = true, full
		f.laidY = yNow

		if f.PinSet {
			top, ok := f.Tops[f.Pin]
			if !ok && f.Gliding && !down && maxY > 0 {
				// Move towards the requested section even while it's outside
				// the mounted span. Retarget as more of the form is measured.
				top, ok = maxY, true
				if opening := f.Opening; opening != nil && opening.order[f.Pin] < opening.span.Peek().start {
					top = 0
				}
			}
			if f.PinPending && math.Abs(float64(yNow-f.PinY)) < 0.5 {
				f.PinPending = false
			}
			switch {
			case f.Gliding && !f.glidePending && !scrolling && math.Abs(float64(yNow-min(f.glideTo, maxY))) > 1:
				// The wheel or a drag interrupted ScrollTo before its target.
				// A later layout must not take control back from the user.
				f.Pin, f.PinSet, f.Gliding = "", false, false
			case !f.PinPending && f.PinY >= 0 && math.Abs(float64(yNow-f.PinY)) > 0.5 && maxY == f.pinMax:
				// The user scrolled: the pin lets go.
				f.Pin, f.PinSet = "", false
			case !ok:
				// Not laid out yet; watching area/content/section sizes re-runs
				// followSections once layout places the section.
				return
			default:
				y := max(0, min(top+f.pinOff, maxY))
				f.Page = f.Pin
				f.PageSig.Set(f.Page)
				if f.Gliding {
					if scrolling {
						f.glidePending = false
					}
					if scrolling || f.glidePending && math.Abs(float64(y-yNow)) > 0.5 {
						// Retarget when sections above the destination grow.
						if f.glideTo < 0 || math.Abs(float64(y-f.glideTo)) > 1 {
							st.ScrollTo(0, y, a.Slowed(SettingsGlide))
							f.glideTo = y
						}
						return
					}
					if m := f.Opening; m != nil && f.glidePending && top > maxY+.5 && m.span.Peek().end < len(m.order) {
						return
					}
					f.Gliding, f.glidePending = false, false
				}
				if math.Abs(float64(y-yNow)) > 0.5 {
					st.ScrollTo(0, y)
					f.PinY, f.pinMax, f.PinPending = y, maxY, true
					return
				}
				f.PinY, f.pinMax, f.PinPending = yNow, maxY, false
				return
			}
		}
		if scrolling {
			return
		}
		cur := a.sectionAtScroll(yNow, maxY)
		f.Page = cur
		f.PageSig.Set(cur)
	}, nil)
}

// sectionAtScroll returns the section under the reading line, advancing the
// probe smoothly across tail sections that cannot scroll to the top.
func (a View) sectionAtScroll(yNow, maxY float32) string {
	const readingTop float32 = 96
	f, cur := a.Form(), ""
	var lastTop float32
	hasLast := false
	for _, group := range SettingsNav {
		for _, p := range group.Pages {
			if top, ok := f.Tops[p.Id]; ok {
				if top+SettingsPinRoom-yNow <= readingTop {
					cur = p.Id
				}
				lastTop, hasLast = top, true
			}
		}
	}
	deficit := lastTop + SettingsPinRoom - maxY - readingTop
	if !hasLast || maxY <= 1 || deficit <= 0 {
		return cur
	}
	if m := f.Opening; m != nil && (m.span.Peek().end < len(m.order) || len(m.pending) > 0) {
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
	for _, group := range SettingsNav {
		for _, p := range group.Pages {
			if top, ok := f.Tops[p.Id]; ok && top+SettingsPinRoom-yNow <= probe {
				cur = p.Id
			}
		}
	}
	return cur
}

func (a View) SettingsNavItem(nav ui.Element, navSt *ui.ScrollState, pageSel *ui.Selector[string], navExtent *ui.Memo[float32], idle func() style.Color, bp func() wallpaperui.WallpaperBackdropPalette, p SettingsPage) {
	f := a.Form()
	title := p.Label()
	active := func() bool {
		return pageSel.Is(p.Id)
	}
	it := ui.ButtonBase().Key("nav-"+p.Id).Label(title).TooltipTruncated().Style(
		style.Height(30), style.Padding(0, 10, 0, 10), style.Gap(9),
		style.Radius(uitheme.RadiusControl), style.Align(style.Center),
		style.Cursor(style.CursorPointer),
		style.Dynamic(func() style.Attr {
			pal := bp()
			if active() {
				return style.Background(pal.ActiveBg)
			}
			return style.Hover(style.Background(pal.HoverBg))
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
				margin := min(uitheme.ScrollFade, max(0, (nb.H-ib.H)/2))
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
			if c := a.UiCtx(); c != nil && c.FocusTakesText() {
				c.Blur()
			}
		}
		f.Page, f.Pin, f.PinSet, f.PinY, f.PinPending, f.pinOff = p.Id, p.Id, true, -1, false, 0
		f.PageSig.Set(p.Id)
		if st := a.Scrolls()["settings"]; st != nil {
			top, ok := f.Tops[p.Id]
			limit := st.MaxY()
			target := max(0, min(top, limit))
			switch {
			case a.PageMotion() && (!ok || f.Opening != nil && top > limit+.5 && st.Y() >= limit-.5):
				// Even a mounted heading may be beyond the temporary
				// end. Start gliding as the next controls are laid out.
				f.Gliding, f.glidePending, f.glideTo = true, true, -1
			case a.PageMotion() && (st.Scrolling() || math.Abs(float64(target-st.Y())) > .5):
				f.Gliding, f.glidePending, f.glideTo = true, true, target
				st.ScrollTo(0, target, a.Slowed(SettingsGlide))
			case ok:
				f.Gliding, f.glidePending = false, false
				st.ScrollTo(0, target)
				if math.Abs(float64(target-st.Y())) <= .5 && !st.Scrolling() {
					f.PinY, f.pinMax, f.PinPending = target, limit, false
				}
			}
		}
		if keyed {
			wantSeq := a.InputSeq()
			if head, ok := f.secHeads[p.Id]; ok && head.Valid() {
				f.FocusSection = ""
				f.FocusSectionKey = false
				if c := a.UiCtx(); c != nil {
					c.Post(func() {
						if a.InputSeq() != wantSeq || a.Screen() != uikit.ScreenSettings || c.FocusInOverlay() {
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
				f.FocusSection = p.Id
				f.FocusSectionKey = true
				f.FocusSectionSeq = wantSeq
			}
		}
	})
	col := func() style.Color {
		if active() {
			return bp().Fg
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
		ui.Icon(p.Icon).Style(style.FontSize(15), style.TextColor(func() style.Color {
			if active() {
				return bp().Accent
			}
			return idle()
		}))
		ui.Text(title).Style(style.FontSize(13), style.FontWeight(weight), style.TextColor(col), style.Grow(1), style.SingleLine(true))
		type navMarkKey struct {
			ic  *ui.SVG
			col style.Color
		}
		ui.DynamicOn(func() navMarkKey {
			ic, mark := a.NavMark(p.Id)
			return navMarkKey{ic: ic, col: mark}
		}, func(mk navMarkKey) {
			if mk.ic != nil {
				ui.Icon(mk.ic).Style(style.FontSize(13), style.TextColor(mk.col))
			}
		})
	})
}

// NavMark is a page's mark in the navigation: the board and the section
// heads carry the values, so the navigation shows only what needs a look.
func (a View) NavMark(page string) (*ui.SVG, style.Color) {
	if page == "updates" {
		_ = a.RevUpdater().Get()
		if a.Updater() != nil && a.Updater().HasPrompt() {
			if a.Updater().IsBreakingUpdate() {
				return uitheme.IcWarn, uitheme.AdaptiveInk.Bad
			}
			return uitheme.IcDown, uitheme.AdaptiveInk.Accent
		}
	}
	if page == "connection" && a.BrowserDemo() != nil && a.BrowserDemo().AvailableUpdate != nil {
		_ = a.RevUpdater().Get()
		if upd := a.BrowserDemo().AvailableUpdate(); upd != nil && upd.Version != "" {
			return uitheme.IcDown, uitheme.AdaptiveInk.Accent
		}
	}
	if page == "files" {
		if st := a.BrowserFilesStatus(); st != nil {
			s := st.Get()
			if s.MirrorError != "" || s.ZipError != "" {
				return uitheme.IcCross, uitheme.AdaptiveInk.Bad
			}
			if s.Supported && s.State == "prompt" {
				return uitheme.IcWarn, uitheme.AdaptiveInk.Warn
			}
		}
	}
	_ = a.RevConfig().Get()
	for key := range a.Store().Config.Failed {
		for i := range ConfigFields {
			if ConfigFields[i].Key == key && ConfigFields[i].section == page {
				return uitheme.IcCross, uitheme.AdaptiveInk.Bad
			}
		}
	}
	if page != "account" && page != "server" {
		return nil, style.Color{}
	}
	_ = a.RevServer().Get()
	sv := &a.Store().Server
	if sv.Read.IsZero() {
		return nil, style.Color{}
	}
	switch page {
	case "account":
		if st := uikit.AccountState(sv.Wrapper, sv.WrapperErr); st.Kind == uikit.PillBad {
			return uitheme.IcCross, uitheme.AdaptiveInk.Bad
		} else if st.Problem != "" || ActiveAccountIssue(sv.Accounts) != AccountIssueNone {
			return uitheme.IcWarn, uitheme.AdaptiveInk.Warn
		}
	case "server":
		if sv.Health == nil || sv.Health.Status != "ok" {
			return uitheme.IcWarn, uitheme.AdaptiveInk.Warn
		}
	}
	return nil, style.Color{}
}

func (a View) consoleURL() string {
	if a.Store().Client() == nil {
		return "/console/"
	}
	return a.Store().Client().Base() + "/console/"
}
