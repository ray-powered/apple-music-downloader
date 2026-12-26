package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/textmorph"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/format"
)

// backendSection is one of the backend's sections in Settings: what was
// fixed at startup, its fields and its actions. Its state is its tile on
// the status board above.
func (a *App) backendSection(id string) {
	switch id {
	case "account":
		a.accountSession()
	case "music_video":
		a.musicVideoSettings()
		return
	case "rules":
		a.rulesList()
	case "hooks":
		a.hookList()
	}
	a.facts(id)
	a.sectionFields(id)
	switch id {
	case "logging":
		a.logExportRow()
	case "server":
		a.set.opening.afterGroup(id, a.configFile)
	}
}

// pendingLabels are the labels of the keys in pending, in its order; a key
// with no label keeps its dotted name.
func pendingLabels(pending []string) []string {
	out := make([]string, 0, len(pending))
	for _, key := range pending {
		label := key
		for i := range configFields {
			if configFields[i].key == key {
				label = configFields[i].Label()
			}
		}
		out = append(out, label)
	}
	return out
}

type sectionFieldsKey struct {
	loaded bool
	hasErr bool
	hidden uint64
}

// localAccountSectionNotice renders the shared top-of-section notice for
// settings sections that require a signed-in local Apple account (e.g.
// Library sync), paired with a direct Sign in shortcut.
func (a *App) localAccountSectionNotice(key string) {
	a.sectionAccountNotice(key, a.localAccountMissing)
}

func (a *App) sectionAccountNotice(key string, show func() bool) {
	ui.Show(show, func() {
		allDisabled := func() bool {
			_ = a.sig.revServer.Get()
			return a.localAccountState() == localAccountAllDisabled
		}
		uikit.SettingsNoticeRow(key, func() {
			ui.Icon(icInfo).Style(style.FontSize(14), style.TextColor(adaptiveInk.Muted), style.NoShrink(true))
			ui.Text(func() string {
				if allDisabled() {
					return locales.SettingsAllLocalAccountsDisabled()
				}
				return locales.SettingsRequiresLocalAccount()
			}).TooltipTruncated().Style(
				style.Grow(1), style.Shrink(1), style.MinWidth(0),
				style.FontSize(13), style.FontWeight(500), style.TextColor(adaptiveInk.Fg), style.SingleLine(true), style.Ellipsis("…"),
			)
			ui.DynamicOn(allDisabled, func(disabled bool) {
				lbl := locales.PlayerVideoPreviewSignIn()
				if disabled {
					lbl = locales.ActionManageAccounts()
				}
				button(buttonPlain, lbl, nil).Key(key + "-signin").Style(style.NoShrink(true)).OnClick(func() {
					a.GoSettings("account")
				})
			})
		})
	})
}

// sectionStageIndex assigns a stable frame-stagger slot for below-the-fold
// settings sections when config first lands after mount (e.g. proxy recovery).
func sectionStageIndex(id string) int {
	switch id {
	case "account":
		return 1
	case "quality":
		return 2
	case "files":
		return 3
	case "jobs":
		return 4
	case "library_sync":
		return 5
	case "network":
		return 6
	case "logging":
		return 7
	case "server":
		return 8
	default:
		return 1
	}
}

// sectionFields are the section's fields: those of no group first, then a
// card per group under its name.
func (a *App) sectionFields(id string) {
	c := ui.Current()
	cf := &a.Store.Config
	allFields := fieldsOf(id)
	if len(allFields) == 0 {
		return
	}
	// When backend config transitions from nil -> loaded while Settings is open,
	// stagger below-the-fold sections across frames so proxy recovery doesn't
	// synchronously mount 400+ form nodes in one frame.
	initialLoaded := ui.Untrack(func() bool { return cf.Values != nil })
	readySig := ui.NewSignal(initialLoaded)
	if !initialLoaded {
		var cancelReady func()
		ui.OnCleanup(func() {
			if cancelReady != nil {
				cancelReady()
				cancelReady = nil
			}
		})
		ui.Watch(func() bool {
			_ = a.sig.revConfig.Get()
			return cf.Values != nil
		}, func(loaded, _ bool) {
			if cancelReady != nil {
				cancelReady()
				cancelReady = nil
			}
			if !loaded {
				readySig.Set(false)
				return
			}
			curPage := ""
			if a.set.pageSig != nil {
				curPage = a.set.pageSig.Peek()
			}
			if !a.PageMotion || curPage == id || curPage == "" {
				readySig.Set(true)
				return
			}
			delay := time.Duration(sectionStageIndex(id)) * 32 * time.Millisecond
			if delay == 0 {
				readySig.Set(true)
				return
			}
			cancelReady = c.After(delay, func() {
				cancelReady = nil
				readySig.Set(true)
			})
		})
	}
	ui.DynamicOn(func() sectionFieldsKey {
		_ = a.sig.revConfig.Get()
		_ = a.sig.revServer.Get()
		_ = a.sig.appRuntime.Get()
		var mask uint64
		for i, f := range allFields {
			if i < 64 && a.fieldHidden(f) {
				mask |= 1 << uint(i)
			}
		}
		loaded := cf.Values != nil && (initialLoaded || readySig.Get())
		return sectionFieldsKey{
			loaded: loaded,
			hasErr: cf.Err != "",
			hidden: mask,
		}
	}, func(key sectionFieldsKey) {
		var fields []*configField
		for i, f := range allFields {
			if i < 64 && key.hidden&(1<<uint(i)) != 0 {
				continue
			}
			fields = append(fields, f)
		}
		if len(fields) == 0 {
			return
		}
		if !key.loaded {
			if id == "library_sync" {
				a.syncAccounts()
			}
			if key.hasErr {
				ui.Text(func() string {
					_ = a.sig.revConfig.Get()
					return locales.SettingsCouldNotRead(cf.Err)
				}).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Bad))
				return
			}
			uikit.SkeletonCard().Style(style.Radius(radiusTile), style.Gap(12)).Children(func() {
				pulse := a.settingsSkeletonPulse(id)
				for i := range min(len(fields), 6) {
					ui.Box().Key(i).Style(
						style.Height(14), style.Width(style.Percent(float32(40+9*(i%3)))),
						style.Radius(radiusInner), style.Background(adaptiveInk.Track),
						pulse,
					)
				}
			})
			return
		}
		var groups []string
		for _, f := range fields {
			if f.group != "" && !containsString(groups, f.group) {
				groups = append(groups, f.group)
			}
		}
		if id == "library_sync" {
			a.localAccountSectionNotice("sync-local-account-notice")
		}
		build := func(g string, in []*configField) {
			a.set.edit.init()
			ui.Column().Key("group-" + g).Style(style.Gap(8)).Children(func() {
				if len(in) == 1 && in[0].kind == fieldTags {
					a.groupHeading(in[0].Label(), in)
					a.tagSettings(in[0])
					return
				}
				if g != "" && g != "Lyrics" {
					uikit.SettingsHeading(fieldGroupLabel(g))
				}
				switch g {
				case "Lyrics":
					a.lyricsSettings(in)
				case "Artwork":
					a.dependentFields(g, in, "download.embed_cover_size")
				case "Motion":
					a.dependentFields(g, in, "download.motion_cover_quality")
				case "Integrity":
					a.integritySettings(in)
				case "AutoDownload":
					a.dependentFields(g, in, "library_sync.interval_minutes")
				case "Remote wrapper":
					uikit.SettingsGroupCard("fields-" + g).Children(func() {
						a.remoteWrapperStatusRow()
						a.remoteWrapperFields(in)
					})
				default:
					if g == "Library" {
						uikit.SettingsHelp(locales.FieldGroupSyncHint)
					}
					uikit.SettingsGroup("fields-"+g, func() {
						if id == "quality" && g == "" {
							a.codecSettings(in)
							return
						}
						for _, f := range in {
							if f.key == mediaCDNAutoKey {
								a.mediaCDNAutoRow(f)
							} else {
								a.fieldRow(f)
							}
						}
					})
				}
			})
			if g == "AutoDownload" {
				a.syncAccounts()
			}
		}
		// The account list above the editors is already a group of its
		// own. Its heading can be visible with all editors below the fold.
		first := id != "account"
		for _, g := range append([]string{""}, groups...) {
			var in []*configField
			for _, f := range fields {
				if f.group == g {
					in = append(in, f)
				}
			}
			if len(in) == 0 {
				continue
			}
			if first {
				build(g, in)
				first = false
			} else {
				a.set.opening.afterGroup(id, func() { build(g, in) })
			}
		}
	})
}

func (a *App) remoteWrapperEnabled() bool {
	if v, ok := a.configVal("wrapper.enabled").(bool); ok {
		return v
	}
	return true
}

// A new connection has no status switch yet. Keep both inputs reachable
// until the server reports a configured wrapper.
func (a *App) remoteWrapperFields(fields []*configField) {
	configured := ui.NewMemo(func() bool {
		_ = a.sig.revServer.Get()
		w := a.Store.Server.Wrapper
		return w != nil && w.Remote != nil && w.Remote.Configured
	}).Get
	// Only the guide depends on the first status reply. Recreating the fields
	// here would steal focus from someone entering a token after the URL.
	ui.Show(func() bool { return !configured() || a.remoteWrapperEnabled() }, func() {
		ui.Column().Style(a.settingsReveal(), style.PaddingLeft(func() float32 {
			return uikit.Pick(configured(), float32(settingsChildInset), float32(0))
		})).Children(func() {
			ui.Show(configured, uikit.SettingsChildGuide)
			uikit.SettingsRows(func() {
				for _, f := range fields {
					switch f.key {
					case "wrapper.enabled":
						continue
					case "wrapper.max_requests_per_second":
						rateField := f
						ui.Show(configured, func() {
							ui.Column().Style(a.settingsReveal()).Children(func() {
								a.fieldRow(rateField)
							})
						})
					default:
						a.fieldRow(f)
					}
				}
			})
		})
	})
}

func (a *App) remoteWrapperStatusRow() {
	type rwStatusKey struct {
		show          bool
		active        bool
		ready         bool
		address       string
		regionsText   string
		regionCount   int
		clientCount   int
		degraded      int
		compactKey    bool
		capsSummary   string
		limitsSummary string
		errText       string
		toggleErr     string
	}
	readStatus := func() rwStatusKey {
		_ = a.sig.revServer.Get()
		_ = a.sig.revConfig.Get()
		w := a.Store.Server.Wrapper
		if w == nil || w.Remote == nil || !w.Remote.Configured {
			return rwStatusKey{}
		}
		r := w.Remote
		regions := make([]string, 0, len(r.Regions))
		for _, reg := range r.Regions {
			if reg != "" {
				regions = append(regions, strings.ToUpper(reg))
			}
		}
		preview := ""
		if len(regions) > 8 {
			preview = strings.Join(regions[:8], ", ") + "…"
		} else if len(regions) > 0 {
			preview = strings.Join(regions, ", ")
		}
		var capTokens []string
		if r.Ready && r.Capabilities != nil {
			if r.Capabilities.WebPlayback && (r.Capabilities.MVFairPlayKey || remoteCapsSupportsLicense(r.Capabilities)) {
				capTokens = append(capTokens, "MV")
			}
			if r.Capabilities.WebPlayback && remoteCapsSupportsLicense(r.Capabilities) {
				capTokens = append(capTokens, "DRM")
			}
			if r.Capabilities.Classic {
				capTokens = append(capTokens, "Classic")
			}
		}
		var limitTokens []string
		if r.Ready && r.Limits != nil && r.Limits.MaxConcurrency > 0 {
			limitTokens = append(limitTokens, locales.RemoteWrapperLimitsConcurrency(r.Limits.MaxConcurrency))
		}
		enabled := a.remoteWrapperEnabled()
		return rwStatusKey{
			show:          true,
			active:        r.Active && enabled,
			ready:         r.Ready,
			address:       r.Address,
			regionsText:   preview,
			regionCount:   len(regions),
			clientCount:   r.ClientCount,
			degraded:      r.Degraded,
			compactKey:    r.CompactKey,
			capsSummary:   strings.Join(capTokens, " · "),
			limitsSummary: strings.Join(limitTokens, " · "),
			errText:       r.Error,
			toggleErr:     a.Store.Config.Failed["wrapper.enabled"],
		}
	}
	isOpen := func() bool { return readStatus().show }
	rwHeightAnim := ui.Animation{Duration: 280 * time.Millisecond, Ease: uikit.SettingsRevealEase}
	rwFadeAnim := ui.Animation{Duration: 280 * time.Millisecond, Ease: uikit.RevealEase}
	a.revealDrawer("remote-wrapper-status-clip", isOpen, rwHeightAnim, rwFadeAnim, style.Attr{}, func(openProg func() float32) {
		cf := &a.Store.Config
		var lastShown rwStatusKey
		if initKey := ui.Untrack(readStatus); initKey.show {
			lastShown = initKey
		}
		enabledSig := ui.NewSignal(ui.Untrack(a.remoteWrapperEnabled))
		ui.Watch(a.remoteWrapperEnabled, func(v, _ bool) {
			enabledSig.Set(v)
		})
		clearLockedFn := func() bool {
			_ = a.sig.revConfig.Get()
			return cf.LockedBy("wrapper.address") != "" || cf.LockedBy("wrapper.token") != ""
		}
		enabledLockedFn := func() bool {
			_ = a.sig.revConfig.Get()
			return cf.LockedBy("wrapper.enabled") != ""
		}
		hasEnabledFn := func() bool {
			_, ok := a.configVal("wrapper.enabled").(bool)
			return ok
		}
		ui.Row().Key("remote-wrapper-status").Style(
			style.Padding(12, 0, 12, 0), style.Gap(12),
			style.Dynamic(func() style.Attr {
				if a.isPhone() {
					return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch), style.Gap(8))
				}
				return style.Of(style.Direction(style.Horizontal), style.Align(style.Center))
			}),
			ui.LiveOpacity(func() float32 {
				return textmorph.Smoothstep(0.15, 0.80, openProg())
			}),
		).Children(func() {
			ui.Column().Style(style.MinWidth(0), style.Gap(4), style.Dynamic(func() style.Attr {
				if a.isPhone() {
					return style.Of(style.Grow(0), style.Shrink(0), style.Width(style.Fill))
				}
				return style.Of(style.Grow(1), style.Shrink(1))
			})).Children(func() {
				ui.DynamicOn(func() rwStatusKey {
					cur := readStatus()
					if cur.show {
						lastShown = cur
						return cur
					}
					return lastShown
				}, func(rk rwStatusKey) {
					if !rk.show {
						return
					}
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						dotCol := adaptiveInk.OK
						titleCol := adaptiveInk.Fg
						stateText := locales.RemoteWrapperConnected()
						switch {
						case !rk.active:
							dotCol = adaptiveInk.Faint
							titleCol = adaptiveInk.Muted
							stateText = locales.RemoteWrapperPaused()
						case !rk.ready:
							dotCol = adaptiveInk.Bad
							stateText = locales.RemoteWrapperUnavailable()
						}
						ui.Box().Style(style.Width(7), style.Height(7), style.Radius(radiusFull), style.Background(dotCol), style.NoShrink(true))
						ui.Text(stateText).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(titleCol), style.NoShrink(true))
						if rk.active {
							var meta []string
							if rk.compactKey {
								meta = append(meta, "aes128cbc")
							}
							if rk.clientCount > 0 {
								meta = append(meta, locales.RemoteWrapperNodes(rk.clientCount, rk.degraded))
							}
							if rk.capsSummary != "" {
								meta = append(meta, rk.capsSummary)
							}
							if rk.limitsSummary != "" {
								meta = append(meta, rk.limitsSummary)
							}
							if len(meta) > 0 {
								ui.Text("· "+strings.Join(meta, " · ")).Style(
									style.FontSize(12), style.TextColor(adaptiveInk.Muted),
									style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0),
								)
							}
						}
					})
					switch {
					case rk.toggleErr != "":
						ui.Text(rk.toggleErr).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Bad), style.LineHeight(1.45), style.SingleLine(true), style.Ellipsis("…"))
					case !rk.active:
						ui.Text(locales.RemoteWrapperPausedDetail()).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.45), style.SingleLine(true), style.Ellipsis("…"))
					case !rk.ready && rk.errText != "":
						ui.Text(rk.errText).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Bad), style.LineHeight(1.45))
					case rk.regionCount > 0:
						summary := locales.RemoteWrapperRegionsCount(rk.regionCount)
						if rk.regionsText != "" {
							summary += " · " + rk.regionsText
						}
						ui.Text(summary).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.45), style.SingleLine(true), style.Ellipsis("…"))
					case rk.address != "":
						ui.Text(rk.address).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.45), style.SingleLine(true), style.Ellipsis("…"))
					}
				})
			})
			ui.Row().Style(style.Gap(10), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				clearBtn := button(buttonGhost, locales.ActionClear(), nil).KeepFocus().Disabled(clearLockedFn).Style(style.Height(30), style.NoShrink(true))
				clearBtn.OnClick(func() {
					if !ui.Untrack(isOpen) || clearLockedFn() {
						return
					}
					for _, key := range []string{"wrapper.address", "wrapper.token", "wrapper.max_requests_per_second"} {
						a.clearFieldDraft(key)
					}
					clearBtn.Focus(ui.FocusOptions{PreventScroll: true, NoRing: true})
					a.Store.ClearRemoteWrapper()
					a.Sync()
				})
				ui.Show(hasEnabledFn, func() {
					sw := uikit.Toggle("wrapper.enabled", enabledSig, locales.FieldWrapperEnabledLabel()).Disabled(enabledLockedFn).OnChange(func() {
						if !ui.Untrack(isOpen) || enabledLockedFn() {
							enabledSig.Set(a.remoteWrapperEnabled())
							return
						}
						a.Store.SetConfig("wrapper.enabled", enabledSig.Peek())
						a.Sync()
					})
					sw.Tooltip(func() string {
						_ = a.sig.revConfig.Get()
						if src := cf.LockedBy("wrapper.enabled"); src != "" {
							return lockTooltip(src)
						}
						return ""
					})
				})
			})
		})
	})
}

func containsString(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// fact is a value fixed while the backend runs: from its config.yaml,
// built in, or neither, as its version.
type fact struct {
	label, value string
	from         factSource
	mono         bool
}

type factSource int

const (
	fromConfig factSource = iota
	fromBuild
	fromRun
)

// facts are the section's startup values. A value the backend did not
// report is left out rather than shown as a dash.
func (a *App) facts(id string) {
	if id != "server" {
		return
	}
	type factsKey struct {
		n          int
		items      [4]fact
		configPath string
	}
	ui.DynamicOn(func() factsKey {
		_ = a.sig.revServer.Get()
		sv := &a.Store.Server
		sys, st := sv.System, sv.Startup
		var fk factsKey
		if st != nil {
			fk.configPath = st.ConfigPath
		}
		add := func(f fact) {
			if f.value != "" && fk.n < len(fk.items) {
				fk.items[fk.n] = f
				fk.n++
			}
		}
		if sys != nil {
			add(fact{label: locales.SettingsFactVersion(), value: versionText(sys.Version, sys.Commit), from: fromRun, mono: true})
			add(fact{label: locales.SettingsFactStarted(), value: locales.FormatDateTime(sys.StartedAt.Local()), from: fromRun})
		}
		if st != nil {
			if a.Settings.Mode == mode.Standalone {
				add(fact{label: locales.SettingsFactDatabase(), value: st.DatabasePath, from: fromRun, mono: true})
			} else {
				add(fact{label: locales.SettingsFactListenAddr(), value: st.Listen, mono: true})
				add(fact{label: locales.SettingsFactDatabase(), value: st.DatabasePath, mono: true})
			}
		}
		return fk
	}, func(fk factsKey) {
		if fk.n == 0 {
			return
		}
		uikit.SettingsGroup("facts", func() {
			for _, f := range fk.items[:fk.n] {
				ui.Row().Key(f.label).Style(style.Height(40), style.Gap(12), style.Align(style.Center)).Children(func() {
					// The value takes the room the label leaves, so a long path
					// shortens instead of pushing the label out.
					ui.Text(f.label).Style(style.FontSize(13), style.FontWeight(500), style.NoShrink(true), style.SingleLine(true))
					vAttrs := []style.Attr{
						style.FontSize(12.5), style.TextColor(adaptiveInk.Muted), style.Grow(1),
						style.Basis(0), style.MinWidth(0), style.TextAlign(style.End),
						style.SingleLine(true), style.Ellipsis("…"),
					}
					if f.mono {
						vAttrs = append(vAttrs, style.Font(MonoFont), style.FontSize(11.5))
					}
					ui.Text(f.value).Style(vAttrs...)
					switch f.from {
					case fromBuild:
						uikit.Chip(locales.SettingsBuiltIn(), style.Color{}).Style(style.NoShrink(true))
					case fromConfig:
						lbl := locales.SettingsStartup()
						if fk.configPath != "" {
							lbl = "config.yaml"
						}
						ui.Row().Style(style.NoShrink(true), style.Gap(4), style.Align(style.Center)).Tooltip(locales.SettingsConfigTooltip()).Children(func() {
							ui.Icon(icLock).Style(style.FontSize(11), style.TextColor(adaptiveInk.Faint))
							uikit.Mono(lbl, 10.5).Style(style.TextColor(adaptiveInk.Faint))
						})
					}
				})
			}
		})
	})
}

// folderState is the free space of a saved folder, or why it cannot be
// read, placed directly under the field title to keep the uniform
// title -> description -> input order across Settings.
func (a *App) folderState(key string) {
	type folderKey struct {
		text string
		warn bool
	}
	ui.DynamicOn(func() folderKey {
		_ = a.sig.revServer.Get()
		sv := &a.Store.Server
		st := sv.DownloadsStorage()
		if key == "download.temp_dir" {
			st = sv.TempStorage()
		}
		sameVol, sameKnown := sv.SameVolume()
		switch {
		case st == nil:
			return folderKey{}
		case st.Error != "":
			return folderKey{text: locales.SettingsCantReadFolder(st.Error), warn: true}
		case key == "download.temp_dir" && sameKnown && sameVol:
			return folderKey{text: locales.SettingsSameVolumeAsDownloads()}
		case st.TotalBytes > 0:
			return folderKey{text: locales.SettingsFreeOfTotal(format.Bytes(st.FreeBytes), format.Bytes(st.TotalBytes))}
		}
		return folderKey{}
	}, func(fk folderKey) {
		ui.Row().Style(style.Height(18), style.Align(style.Center)).Children(func() {
			if fk.text == "" {
				return
			}
			col := adaptiveInk.Faint
			if fk.warn {
				col = adaptiveInk.Warn
			}
			ui.Text(fk.text).Style(style.FontSize(11.5), style.TextColor(col), style.LineHeight(1.45), style.SingleLine(true), style.Ellipsis("…"))
		})
	})
}

func formatMBps(v float64) string {
	if v <= 0 {
		return ""
	}
	if v >= 100 {
		return fmt.Sprintf("%.0f MB/s", v)
	}
	return fmt.Sprintf("%.1f MB/s", v)
}

func boolPtrEqual(a, b *bool) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// storageAdviceCard renders the cross-volume topology & speed-probe advisory
// directly beneath the Temporary folder field.
func (a *App) storageAdviceCard() {
	type adviceKey struct {
		show      bool
		title     string
		body      string
		metrics   string
		probeErr  string
		suggested string
		warn      bool
		canProbe  bool
		canMove   bool
		testing   bool
	}
	ui.DynamicOn(func() adviceKey {
		_ = a.sig.revServer.Get()
		_ = a.sig.revConfig.Get()
		sv := &a.Store.Server
		if sv.System == nil || sv.System.StorageRelation == nil {
			return adviceKey{}
		}
		dl, tmp := sv.DownloadsStorage(), sv.TempStorage()
		if dl == nil || tmp == nil || dl.Error != "" || tmp.Error != "" {
			return adviceKey{}
		}
		rel := sv.System.StorageRelation
		var probe *client.StorageProbeResult
		if p := sv.StorageProbe.Result; p != nil &&
			p.Downloads.Path == dl.Path &&
			p.Temp.Path == tmp.Path &&
			(p.Downloads.VolumeID == "" || dl.VolumeID == "" || p.Downloads.VolumeID == dl.VolumeID) &&
			(p.Temp.VolumeID == "" || tmp.VolumeID == "" || p.Temp.VolumeID == tmp.VolumeID) &&
			boolPtrEqual(p.SameVolume, rel.SameVolume) &&
			boolPtrEqual(p.SamePhysicalDisk, rel.SamePhysicalDisk) {
			probe = p
		} else if rel.CachedProbe != nil {
			probe = rel.CachedProbe
		}
		rec := rel.Recommendation
		if probe != nil && probe.Recommendation != "" {
			rec = probe.Recommendation
		}
		if rec == "" || rec == "same_volume" || rec == "unknown" {
			return adviceKey{}
		}
		// Always use the freshly evaluated suggested_temp_dir from /system rather
		// than an older cached probe's snapshot.
		suggested := rel.SuggestedTempDir
		canMove := suggested != "" && a.Store.Config.LockedBy("download.temp_dir") == ""
		dlNet := dl.IsNetwork != nil && *dl.IsNetwork
		sameFS := rel.SameFilesystem != nil && *rel.SameFilesystem
		sameVol := rel.SameVolume != nil && *rel.SameVolume

		var ak adviceKey
		ak.show = true
		ak.suggested = suggested
		switch rec {
		case "move_temp_same_disk":
			ak.warn = true
			ak.title = locales.StorageSameDiskTitle()
			if sameFS && !sameVol {
				ak.body = locales.StorageSameFSBody()
			} else {
				ak.body = locales.StorageSameDiskBody()
			}
			ak.canMove = canMove
		case "keep_fast_temp":
			if dlNet {
				ak.title = locales.StorageKeepNetworkTempTitle()
				ak.body = locales.StorageKeepNetworkTempBody()
			} else {
				ak.title = locales.StorageKeepFastTempTitle()
				ak.body = locales.StorageKeepFastTempBody()
				ak.canProbe = true
			}
		case "move_temp_to_downloads":
			ak.warn = true
			ak.title = locales.StorageMoveToDownloadsTitle()
			ak.body = locales.StorageMoveToDownloadsBody()
			ak.canProbe = true
			ak.canMove = canMove
		case "cross_volume_untested":
			ak.title = locales.StorageUntestedTitle()
			ak.body = locales.StorageUntestedBody()
			ak.canProbe = true
			ak.canMove = canMove
		default:
			return adviceKey{}
		}

		if probe != nil && probe.Downloads.WriteMBps > 0 && probe.Temp.WriteMBps > 0 {
			ak.metrics = locales.StorageProbeMetrics(
				formatMBps(probe.Temp.WriteMBps),
				formatMBps(probe.Temp.ReadMBps),
				formatMBps(probe.Downloads.WriteMBps),
				formatMBps(probe.Downloads.ReadMBps),
			)
			if probe.ActiveDownloads {
				ak.metrics = locales.StorageProbeActiveNote(ak.metrics)
			}
		}
		ak.probeErr = sv.StorageProbe.Err
		if ak.probeErr == "" && probe != nil {
			if probe.Downloads.Error != "" {
				ak.probeErr = probe.Downloads.Error
			} else if probe.Temp.Error != "" {
				ak.probeErr = probe.Temp.Error
			}
		}
		ak.testing = sv.StorageProbe.Testing
		return ak
	}, func(ak adviceKey) {
		if !ak.show {
			return
		}
		sv := &a.Store.Server
		bg := adaptiveInk.Raise2
		border := adaptiveInk.Line
		ic := icInfo
		icCol := adaptiveInk.Muted
		if ak.warn {
			bg = adaptiveInk.Warn.Alpha(0.10)
			border = adaptiveInk.Warn.Alpha(0.32)
			ic = icWarn
			icCol = adaptiveInk.Warn
		}

		tone := bannerNeutral
		if ak.warn {
			tone = bannerWarn
		}
		uikit.InlineBannerColumn("storage-advice", tone,
			style.Background(bg), style.BorderWidth(1), style.BorderColor(border),
		).Children(func() {
			ui.Row().Style(style.Gap(7), style.Align(style.Center)).Children(func() {
				ui.Icon(ic).Style(style.FontSize(13), style.TextColor(icCol), style.NoShrink(true))
				ui.Text(ak.title).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(adaptiveInk.Fg), style.Grow(1), style.Shrink(1))
			})
			ui.Text(ak.body).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.45))
			if ak.metrics != "" {
				uikit.Mono(ak.metrics, 11.5).Style(style.TextColor(adaptiveInk.Faint), a.revealMotion())
			}
			if ak.probeErr != "" {
				ui.Text(ak.probeErr).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Bad), style.LineHeight(1.4), a.revealMotion())
			}
			if ak.canMove || ak.canProbe {
				ui.Row().Style(style.Gap(8), style.Padding(2, 0, 0, 0), style.Align(style.Center), style.Wrap(true)).Children(func() {
					if ak.canMove {
						button(buttonPlain, locales.StorageActionMoveTemp(), nil).Style(style.Height(28)).OnClick(func() {
							a.confirmMoveTempDir(ak.suggested)
						})
					}
					if ak.canProbe {
						verb := locales.StorageActionTestSpeed()
						if ak.testing {
							verb = locales.StorageActionTesting()
						} else if ak.metrics != "" {
							verb = locales.StorageActionRetestSpeed()
						}
						force := ak.metrics != ""
						uikit.ButtonRooms(buttonGhost, verb, nil, ak.testing, locales.StorageActionTestSpeed(), locales.StorageActionRetestSpeed(), locales.StorageActionTesting()).Style(style.Height(28)).OnClick(func() {
							if !sv.StorageProbe.Testing {
								a.Store.ProbeStorage(force)
								a.Sync()
							}
						})
					}
				})
			}
		})
	})
}

// logExportRow renders the one-click sanitized diagnostic bundle export card
// below logging.level in Settings -> Logs.
func (a *App) logExportRow() {
	f := &a.set
	type exportKey struct {
		wait      bool
		exporting bool
		savedPath string
		errText   string
		canCopy   bool
		canReveal bool
	}
	ui.DynamicOn(func() exportKey {
		_ = a.sig.revSettingsForm.Get()
		_ = a.sig.appRuntime.Get()
		isBrowser := a.isBrowserHost()
		return exportKey{
			wait:      a.waited(f.exporting, f.exportSince),
			exporting: f.exporting,
			savedPath: f.exportPath,
			errText:   f.exportErr,
			canCopy:   !isBrowser && f.exportPath != "",
			canReveal: !isBrowser && !a.Demo && f.exportPath != "",
		}
	}, func(ek exportKey) {
		uikit.SettingsCard().Key("log-export").Children(func() {
			ui.Row().Style(style.Gap(12), style.Dynamic(func() style.Attr {
				if uikit.SettingsRowStacked() {
					return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch), style.Gap(8))
				}
				return style.Of(style.Direction(style.Horizontal), style.Align(style.Center))
			})).Children(func() {
				ui.Column().Style(style.MinWidth(0), style.Gap(3), uikit.SettingsRowLabelColStyle()).Children(func() {
					ui.Text(locales.SettingsExportLogsTitle()).Style(style.FontSize(13), style.FontWeight(600))
					ui.Text(locales.SettingsExportLogsHelp()).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Faint), style.LineHeight(1.45))
				})
				verb, room := locales.ActionExportLogs(), locales.ActionExporting()
				if ek.wait {
					verb, room = room, locales.ActionExportLogs()
				}
				uikit.ButtonRoom(buttonPlain, verb, room, nil, ek.wait || ek.exporting).Style(style.NoShrink(true)).OnClick(func() {
					if f.exporting || a.Act == nil {
						return
					}
					f.exporting = true
					f.exportSince = a.uiCtx().Now()
					f.exportErr = ""
					a.Sync()
					a.Act.ExportDiagnostics(func(savedPath, errText string) {
						f.exporting = false
						if errText != "" {
							f.exportErr = errText
						} else if savedPath != "" {
							f.exportPath = savedPath
							f.exportErr = ""
							f.exportCopiedPath = ""
							f.exportCopiedAt = time.Time{}
						}
						a.Sync()
					})
				})
			})
			if ek.errText != "" {
				ui.Text(ek.errText).Style(style.FontSize(12), style.TextColor(adaptiveInk.Bad), style.LineHeight(1.45), a.revealMotion())
			} else if ek.savedPath != "" {
				savedPath := ek.savedPath
				ui.Row().Key("log-export-saved").Style(style.Gap(8), style.Align(style.Center), a.revealMotion()).Children(func() {
					ui.Text(locales.SettingsExportLogsSaved(filepath.Base(savedPath))).Style(
						style.FontSize(11.5), style.TextColor(adaptiveInk.Muted),
						style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.Shrink(1), style.MinWidth(0),
					)
					if ek.canCopy || ek.canReveal {
						ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
							if ek.canCopy {
								// Keep copy feedback in its own DynamicOn so toggling
								// "Copy path" / "Copied" never remounts the saved row's
								// revealMotion wrapper.
								ui.DynamicOn(func() bool {
									_ = a.sig.revSettingsForm.Get()
									return f.exportCopiedPath == savedPath &&
										!f.exportCopiedAt.IsZero() &&
										a.uiCtx().Now().Sub(f.exportCopiedAt) < 1500*time.Millisecond
								}, func(copied bool) {
									copyVerb := locales.ActionCopyPath()
									if copied {
										copyVerb = locales.ActionCopied()
									}
									uikit.ButtonRooms(buttonGhost, copyVerb, nil, false, locales.ActionCopyPath(), locales.ActionCopied()).
										Style(style.Height(26), style.NoShrink(true)).
										Tooltip(savedPath).
										OnClick(func() {
											if a.Act == nil || savedPath == "" {
												return
											}
											c := a.uiCtx()
											a.Act.CopyText(savedPath)
											now := c.Now()
											f.exportCopiedPath = savedPath
											f.exportCopiedAt = now
											a.Sync()
											c.After(1500*time.Millisecond, func() {
												if f.exportCopiedPath == savedPath && f.exportCopiedAt.Equal(now) {
													f.exportCopiedPath = ""
													f.exportCopiedAt = time.Time{}
													a.Sync()
												}
											})
										})
								})
							}
							if ek.canReveal {
								button(buttonGhost, revealLabel(), nil).Style(style.Height(26), style.NoShrink(true)).OnClick(func() {
									a.Act.Reveal(savedPath)
								})
							}
						})
					}
				})
			}
		})
	})
}

// configFile is Server's Configuration group: portable preference export and
// import (available in both standalone and remote modes), plus config.yaml
// storage status and reload when connected to a remote server.
func (a *App) configFile() {
	cf := &a.Store.Config
	type configFileKey struct {
		hasValues  bool
		showReload bool
		persisted  bool
		configPath string
		wait       bool
		reloadErr  string
	}
	ui.DynamicOn(func() configFileKey {
		_ = a.sig.revConfig.Get()
		_ = a.sig.revServer.Get()
		_ = a.sig.appRuntime.Get()
		if cf.Values == nil {
			return configFileKey{}
		}
		cfgPath := ""
		if st := a.Store.Server.Startup; st != nil {
			cfgPath = st.ConfigPath
		}
		return configFileKey{
			hasValues:  true,
			showReload: a.Settings.Mode != mode.Standalone,
			persisted:  cf.Persisted,
			configPath: cfgPath,
			wait:       a.waited(cf.Reloading, cf.ReloadSince),
			reloadErr:  cf.ReloadErr,
		}
	}, func(ck configFileKey) {
		if !ck.hasValues {
			return
		}
		ui.Column().Style(style.Gap(8)).Children(func() {
			uikit.SettingsHeading(locales.SettingsConfigFile())
			uikit.SettingsGroup("config-file", func() {
				a.portableConfigRow()
				if ck.showReload {
					ui.Column().Key("config-reload-row").Children(func() {
						ui.Row().Style(style.Gap(12), style.MinHeight(settingsHelpHeight), style.Dynamic(func() style.Attr {
							if uikit.SettingsRowStacked() {
								return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch), style.Padding(10, 0), style.Gap(8))
							}
							if uikit.SettingsHelpWraps() {
								return style.Of(style.Direction(style.Horizontal), style.Align(style.Center), style.Padding(8, 0))
							}
							return style.Of(style.Direction(style.Horizontal), style.Align(style.Center))
						})).Children(func() {
							ui.Column().Style(style.MinWidth(0), style.Gap(3), uikit.SettingsRowLabelColStyle()).Children(func() {
								ui.Text(locales.SettingsReloadFromFile()).TooltipTruncated().Style(uikit.SettingsRowTitleStyle())
								var sub string
								switch {
								case !ck.persisted:
									sub = locales.SettingsNoConfigFile()
								case ck.configPath != "":
									sub = locales.SettingsSavedInDB() + " · " + ck.configPath
								default:
									sub = locales.SettingsSavedInDB()
								}
								ui.Text(sub).Tooltip(sub).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted), uikit.SettingsHelpTextStyle())
							})
							text := locales.ActionReload()
							if ck.wait {
								text = locales.ActionReloading()
							}
							uikit.ButtonRooms(buttonPlain, text, nil, ck.wait, locales.ActionReload(), locales.ActionReloading()).Style(style.NoShrink(true)).OnClick(func() {
								if !cf.Reloading {
									a.Store.ReloadConfig()
									a.Sync()
								}
							})
						})
						if ck.reloadErr != "" {
							ui.Row().Style(style.Padding(0, 0, 12, 0), a.revealMotion()).Children(func() {
								ui.Text(locales.SettingsConfigNotUsed(ck.reloadErr)).Style(style.FontSize(12), style.TextColor(adaptiveInk.Bad), style.LineHeight(1.45))
							})
						}
					})
				}
			})
		})
	})
}

const (
	cfgToneNone = 0
	cfgToneOK   = 1
	cfgToneWarn = 2
	cfgToneBad  = 3
)

func (a *App) portableConfigRow() {
	f := &a.set
	type portableKey struct {
		exportWait bool
		importWait bool
		busy       bool
		feedback   string
		tone       int
	}
	ui.DynamicOn(func() portableKey {
		_ = a.sig.revSettingsForm.Get()
		_ = a.sig.appRuntime.Get()
		return portableKey{
			exportWait: a.waited(f.cfgExporting, f.cfgExportSince),
			importWait: a.waited(f.cfgImporting, f.cfgImportSince),
			busy:       f.cfgExporting || f.cfgImporting,
			feedback:   f.cfgFeedback,
			tone:       f.cfgFeedbackTone,
		}
	}, func(pk portableKey) {
		sub := locales.SettingsPortableConfigHelp()
		subColor := adaptiveInk.Muted
		if pk.feedback != "" {
			sub = pk.feedback
			switch pk.tone {
			case cfgToneOK:
				subColor = adaptiveInk.OK
			case cfgToneWarn:
				subColor = adaptiveInk.Warn
			case cfgToneBad:
				subColor = adaptiveInk.Bad
			}
		}
		ui.Row().Key("portable-config-row").Style(style.Gap(12), style.MinHeight(settingsHelpHeight), style.Dynamic(func() style.Attr {
			if uikit.SettingsRowStacked() {
				return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch), style.Padding(10, 0), style.Gap(8))
			}
			if uikit.SettingsHelpWraps() {
				return style.Of(style.Direction(style.Horizontal), style.Align(style.Center), style.Padding(8, 0))
			}
			return style.Of(style.Direction(style.Horizontal), style.Align(style.Center))
		})).Children(func() {
			ui.Column().Style(style.MinWidth(0), style.Gap(3), uikit.SettingsRowLabelColStyle()).Children(func() {
				ui.Text(locales.SettingsPortableConfigTitle()).TooltipTruncated().Style(uikit.SettingsRowTitleStyle())
				ui.Text(sub).Tooltip(sub).Style(style.FontSize(12), style.TextColor(subColor), uikit.SettingsHelpTextStyle())
			})
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true), style.Dynamic(func() style.Attr {
				if uikit.SettingsRowStacked() {
					return style.Of(style.Width(style.Fill))
				}
				return style.Of(style.NoShrink(true))
			})).Children(func() {
				expLabel := locales.ActionExportConfig()
				if pk.exportWait {
					expLabel = locales.ActionExportingConfig()
				}
				uikit.ButtonRooms(buttonPlain, expLabel, nil, pk.exportWait, locales.ActionExportConfig(), locales.ActionExportingConfig()).
					Disabled(pk.busy || a.Act == nil).
					OnClick(func() {
						if f.cfgExporting || f.cfgImporting || a.Act == nil {
							return
						}
						f.cfgExporting = true
						f.cfgExportSince = a.uiCtx().Now()
						f.cfgFeedback = ""
						f.cfgFeedbackTone = cfgToneNone
						a.Sync()
						a.Act.ExportPortableConfig(func(savedName, errText string) {
							f.cfgExporting = false
							switch {
							case errText != "":
								f.cfgFeedback = errText
								f.cfgFeedbackTone = cfgToneBad
							case savedName != "":
								f.cfgFeedback = locales.SettingsConfigExported(savedName)
								f.cfgFeedbackTone = cfgToneOK
							}
							a.Sync()
						})
					})

				impLabel := locales.ActionImportConfig()
				if pk.importWait {
					impLabel = locales.ActionImportingConfig()
				}
				uikit.ButtonRooms(buttonPlain, impLabel, nil, pk.importWait, locales.ActionImportConfig(), locales.ActionImportingConfig()).
					Disabled(pk.busy || a.Act == nil).
					OnClick(func() {
						if f.cfgExporting || f.cfgImporting || a.Act == nil {
							return
						}
						f.cfgImporting = true
						f.cfgImportSince = a.uiCtx().Now()
						f.cfgFeedback = ""
						f.cfgFeedbackTone = cfgToneNone
						a.Sync()
						a.Act.ImportPortableConfig(func(res client.ConfigImportResult, cancelled bool, errText string) {
							f.cfgImporting = false
							switch {
							case errText != "":
								f.cfgFeedback = errText
								f.cfgFeedbackTone = cfgToneBad
							case !cancelled:
								f.cfgFeedback, f.cfgFeedbackTone = formatPortableImportFeedback(res)
							}
							a.Sync()
						})
					})
			})
		})
	})
}

func formatPortableImportFeedback(res client.ConfigImportResult) (string, int) {
	applied := len(res.AppliedKeys)
	skipped := len(res.SkippedLockedKeys)
	switch {
	case applied > 0 && skipped > 0:
		return locales.SettingsConfigImportedSkipped(applied, skipped), cfgToneWarn
	case applied > 0:
		return locales.SettingsConfigImported(applied), cfgToneOK
	case skipped > 0:
		return locales.SettingsConfigImportedOnlySkipped(skipped), cfgToneWarn
	default:
		return locales.SettingsConfigImportedUnchanged(), cfgToneOK
	}
}

// logsCard is the backend's errors of the last day, by hour.
func (a *App) logsCard(sv *store.Server, span int) ui.Element {
	type logsSnap struct {
		mode  int // 0=nil, 1=off, 2=active, 3=loadFailed
		count int
		full  bool
		last  string
		top   int
		per   [24]int
	}
	lm := ui.NewMemo(func() logsSnap {
		_ = a.sig.revServer.Get()
		e := sv.Errors
		switch {
		case e == nil && (sv.ErrorsErr != "" || (sv.Health == nil && sv.HealthErr != "")):
			return logsSnap{mode: 3}
		case e == nil:
			return logsSnap{mode: 0}
		case e.Off:
			return logsSnap{mode: 1}
		}
		ls := logsSnap{
			mode:  2,
			count: len(e.Times),
			full:  e.Full,
			last:  e.Last,
			top:   1,
		}
		now := time.Now()
		for _, t := range e.Times {
			if h := 23 - int(now.Sub(t).Hours()); h >= 0 && h < 24 {
				ls.per[h]++
				ls.top = max(ls.top, ls.per[h])
			}
		}
		return ls
	})
	modeMemo := ui.NewMemo(func() int { return lm.Get().mode })
	hasErrMemo := ui.NewMemo(func() bool { return lm.Get().count > 0 })
	countMemo := ui.NewMemo(func() int { return lm.Get().count })
	plusMemo := ui.NewMemo(func() string {
		if lm.Get().full {
			return "+"
		}
		return ""
	})
	return statusCard("logs", span, icClock, locales.SettingsNavLogging(), func() {
		uikit.Chip(locales.SettingsLogs24h(), style.Color{}).Style(style.Shrink(1), style.MinWidth(0))
	}, func() {
		ui.DynamicOn(modeMemo.Get, func(mode int) {
			switch mode {
			case 3:
				uikit.BigValue("—", "", 30)
				ui.Box().Style(style.Height(barsHeight))
				cardFoot(locales.StatusLoadFailed())
			case 0:
				uikit.BigValue("—", "", 30)
				ui.Box().Style(style.Height(barsHeight))
				cardFoot(locales.SettingsLogsNoSay())
			case 1:
				uikit.Display(locales.SettingsLogsOff(), 24)
				ui.Box().Style(style.Height(barsHeight))
				cardFoot(locales.SettingsLogsBufferZero())
			default:
				ui.Show(hasErrMemo.Get, func() {
					ui.Row().Style(style.Align(style.Baseline), style.Gap(3)).Children(func() {
						ui.Textf("%d%s", countMemo, plusMemo).Style(uikit.DisplayStyle(30), style.SingleLine(true))
						ui.Text(func() string { return locales.SettingsLogsErrorsUnit(countMemo.Get()) }).Style(style.FontSize(30*0.44), style.FontWeight(600), style.TextColor(adaptiveInk.Muted), style.SingleLine(true))
					})
					barsLive(24, adaptiveInk.Bad, func(slot int) (float64, bool) {
						ls := lm.Get()
						return float64(ls.per[slot]) / float64(max(ls.top, 1)), true
					})
					cardFootFn(func() string {
						if last := lm.Get().last; last != "" {
							return locales.SettingsLogsLastError(last)
						}
						return ""
					})
				}, func() {
					uikit.Display(locales.SettingsLogsNoErrors(), 26)
				})
			}
		})
	})
}

// codecName is a codec of download.quality_priority in a word.
func codecName(v string) string {
	return locales.CodecName(v)
}
