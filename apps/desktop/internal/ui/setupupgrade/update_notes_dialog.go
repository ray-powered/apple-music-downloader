package setupupgrade

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/updater"
	"amdl/apps/desktop/locales"
	"amdl/internal/buildinfo"
)

// OpenUpdateNotes opens the in-app structured release notes modal for the
// currently available (or staged) desktop update.
func (a View) OpenUpdateNotes() {
	if a.Updater() == nil || a.Updater().Available == nil {
		return
	}
	a.SetNotesVisible(true)
	a.Sync()
}

// CloseUpdateNotes dismisses the in-app release notes modal.
func (a View) CloseUpdateNotes() {
	if !a.NotesVisible() {
		return
	}
	a.SetNotesVisible(false)
	a.Sync()
}

func (a View) UpdateNotesDialog() {
	a.EnsureSignals()
	ui.Watch(a.UpdateNotesOpen().Get, func(open, _ bool) {
		if !open {
			a.SetNotesVisible(false)
		}
	})
	ui.Watch(func() bool {
		if !a.UpdateNotesOpen().Get() {
			return false
		}
		_ = a.RevUpdater().Get()
		_ = a.RuntimeSettings()
		return a.Updater() == nil || a.Updater().Available == nil
	}, func(invalid, _ bool) {
		if invalid {
			a.SetNotesVisible(false)
			a.UpdateNotesOpen().Set(false)
		}
	})
	a.DialogBase(a.UpdateNotesOpen(), func(_, panel ui.Element) {
		panel.Key("update-notes-dialog").Label(func() string {
			_ = a.RevUpdater().Get()
			if a.Updater() != nil && a.Updater().Available != nil && a.Updater().Available.Version != "" {
				return "AMDL v" + a.Updater().Available.Version
			}
			return locales.SettingsNavUpdates()
		}).Style(
			a.DialogWidth(640),
			style.MaxHeight(style.Percent(86)),
			style.Padding(0),
			style.Gap(0),
			style.Overflow(style.Clip),
		)

		// Per-open locale selector index, initialized from the active UI locale
		// and updated via ui.Watch when the release version or UI locale changes.
		initLang := 0
		if a.Updater() != nil && a.Updater().Available != nil {
			initLang = preferredNotesLocaleIndex(a.Updater().Available.ParsedNotes().AvailableLocales(), locales.Current())
		}
		langIdx := ui.NewSignal(initLang)
		type langSyncKey struct {
			ver string
			loc string
		}
		ui.Watch(func() langSyncKey {
			_ = a.RevUpdater().Get()
			_ = a.RuntimeSettings()
			ver := ""
			if a.Updater() != nil && a.Updater().Available != nil {
				ver = a.Updater().Available.Version
			}
			return langSyncKey{ver: ver, loc: locales.Current()}
		}, func(next, _ langSyncKey) {
			if a.Updater() == nil || a.Updater().Available == nil {
				langIdx.Set(0)
				return
			}
			avail := a.Updater().Available.ParsedNotes().AvailableLocales()
			langIdx.Set(preferredNotesLocaleIndex(avail, next.loc))
		})

		type notesDialogKey struct {
			version     string
			state       updater.Phase
			canInstall  bool
			hasInstall  bool
			skipped     bool
			autoBlocked bool
			level       updater.ReleaseLevel
			manualOnly  bool
			uiLocale    string
			phone       bool
		}

		ui.DynamicOn(func() notesDialogKey {
			_ = a.RevUpdater().Get()
			_ = a.RuntimeSettings()
			u := a.Updater()
			if u == nil || u.Available == nil {
				return notesDialogKey{uiLocale: locales.Current(), phone: a.IsPhone()}
			}
			rel := u.Available
			parsed := rel.ParsedNotes()
			skipped := rel.Version != "" && strings.TrimPrefix(strings.TrimSpace(a.Settings().SkippedVersion), "v") == rel.Version
			return notesDialogKey{
				version:     rel.Version,
				state:       u.State,
				canInstall:  u.CanInstall,
				hasInstall:  rel.Install != nil,
				skipped:     skipped,
				autoBlocked: u.AutoInstallBlocked || (a.Settings().AutoDownloadUpdates && u.CanInstall && parsed.RequiresManualInstall()),
				level:       parsed.Level,
				manualOnly:  parsed.RequiresManualInstall(),
				uiLocale:    locales.Current(),
				phone:       a.IsPhone(),
			}
		}, func(k notesDialogKey) {
			u := a.Updater()
			if u == nil || u.Available == nil {
				return
			}
			rel := u.Available
			parsed := rel.ParsedNotes()
			availLocs := parsed.AvailableLocales()

			curVer := u.Current
			if curVer == "" {
				curVer = buildinfo.Get().Version
			}

			// 1. Header
			padX := float32(20)
			if k.phone {
				padX = 16
			}
			ui.Row().Style(
				style.Width(style.Fill),
				style.Padding(16, padX, 14, padX),
				style.Gap(12),
				style.Align(style.Center),
				style.NoShrink(true),
				style.BorderWidth(0, 0, 1, 0),
				style.BorderColor(uitheme.AdaptiveInk.Line),
			).Children(func() {
				ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(4)).Children(func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
						ui.Text("AMDL v"+rel.Version).Role(ui.RoleHeading).Level(2).Style(
							style.FontSize(17), style.FontWeight(700), style.SingleLine(true),
						)
						ReleaseLevelPill(parsed.Level)
					})
					var metaParts []string
					metaParts = append(metaParts, updater.DisplayVersion(curVer)+" → v"+rel.Version)
					if !rel.Date.IsZero() {
						metaParts = append(metaParts, rel.Date.Local().Format("2006-01-02"))
					}
					if len(parsed.Versions) > 1 {
						metaParts = append(metaParts, locales.UpdatesNotesMultiVersion(fmt.Sprint(len(parsed.Versions))))
					}
					uikit.MetaText(strings.Join(metaParts, " · "), 11.5).Style(
						style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"),
					)
				})
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					if len(availLocs) > 1 {
						labels := make([]string, len(availLocs))
						for i, code := range availLocs {
							labels[i] = NotesLocaleLabel(code)
						}
						uikit.Segmented("update-notes-lang", langIdx, labels, nil)
					}
					ui.ButtonBase().Key("update-notes-close").Label(locales.ActionClose()).Style(
						style.Width(28), style.Height(28), style.Radius(uitheme.RadiusControl),
						style.Align(style.Center), style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(uitheme.AdaptiveInk.Track)),
						style.Pressed(style.Background(uitheme.AdaptiveInk.TrackPressed)),
					).OnClick(a.CloseUpdateNotes).Children(func() {
						ui.Icon(uitheme.IcCross).Style(style.FontSize(14), style.TextColor(uitheme.AdaptiveInk.Muted))
					})
				})
			})

			// 2. Breaking / auto-install-paused callout banner
			if parsed.RequiresManualInstall() {
				tone, border, iconCol, ic := uikit.BannerBad, uitheme.AdaptiveInk.Bad.Alpha(0.28), uitheme.AdaptiveInk.Bad, uitheme.IcWarn
				bannerText := locales.UpdatesBreakingBanner()
				switch {
				case parsed.HasBreaking() && k.autoBlocked:
					bannerText = locales.UpdatesBreakingBannerAutoPaused()
				case parsed.HasBreaking():
					bannerText = locales.UpdatesBreakingBanner()
				default:
					tone, border, iconCol, ic = uikit.BannerWarn, uitheme.AdaptiveInk.Warn.Alpha(0.28), uitheme.AdaptiveInk.Warn, uitheme.IcInfo
					bannerText = locales.UpdatesManualInstallBannerAutoPaused()
				}
				ui.Box().Style(style.Width(style.Fill), style.Padding(12, padX, 0, padX), style.NoShrink(true)).Children(func() {
					uikit.InlineBanner("update-notes-breaking-banner", tone,
						style.Padding(10, 12),
						style.BorderWidth(1),
						style.BorderColor(border),
					).Children(func() {
						ui.Icon(ic).Style(style.FontSize(15), style.TextColor(iconCol), style.NoShrink(true))
						ui.Text(bannerText).Style(
							style.FontSize(12.5), style.FontWeight(550), style.LineHeight(1.45),
							style.TextColor(uitheme.AdaptiveInk.Fg), style.Grow(1), style.Shrink(1), style.MinWidth(0),
						)
					})
				})
			}

			// 3. Scrollable structured release notes body
			mdOpts := a.releaseNotesMarkdownOptions()
			sc := ui.ScrollView().Key("update-notes-scroll").Style(
				style.Width(style.Fill),
				style.Shrink(1),
				style.MinHeight(0),
			)
			a.BindScrollbar(sc)
			sc.Children(func() {
				ui.Column().Style(
					style.Width(style.Fill),
					style.Padding(14, padX, 18, padX),
					style.Gap(12),
				).Children(func() {
					ui.DynamicOn(func() int {
						if len(availLocs) == 0 {
							return -1
						}
						idx := langIdx.Get()
						if idx < 0 || idx >= len(availLocs) {
							return 0
						}
						return idx
					}, func(idx int) {
						if parsed.Empty() || idx < 0 || idx >= len(availLocs) {
							uikit.InlineBanner("update-notes-empty", uikit.BannerNeutral,
								style.Padding(14, 16),
								style.BorderWidth(1),
								style.BorderColor(uitheme.AdaptiveInk.Line),
							).Children(func() {
								ui.Icon(uitheme.IcInfo).Style(style.FontSize(15), style.TextColor(uitheme.AdaptiveInk.Muted), style.NoShrink(true))
								ui.Text(locales.UpdatesNotesEmpty()).Style(
									style.FontSize(12.5), style.LineHeight(1.45),
									style.TextColor(uitheme.AdaptiveInk.Muted), style.Grow(1), style.Shrink(1), style.MinWidth(0),
								)
							})
							return
						}
						loc := parsed.Locales[availLocs[idx]]
						if loc == nil {
							return
						}
						if strings.TrimSpace(loc.Summary) != "" {
							ui.Box().Style(style.Width(style.Fill), style.Padding(0, 2, 2, 2)).Children(func() {
								markdown.View(loc.Summary, mdOpts)
							})
						}
						if len(loc.Sections) > 0 {
							for i, sec := range loc.Sections {
								renderReleaseSectionCard(i, sec, mdOpts)
							}
						} else if strings.TrimSpace(loc.Raw) != "" && strings.TrimSpace(loc.Summary) == "" {
							uikit.InsetWell("update-notes-raw",
								style.Width(style.Fill),
								style.Padding(12, 14),
								style.BorderWidth(1),
								style.BorderColor(uitheme.AdaptiveInk.Line),
							).Children(func() {
								markdown.View(loc.Raw, mdOpts)
							})
						}
					})
				})
			})

			// 4. Footer actions
			canInstallNow := k.state == updater.PhaseAvailable && k.canInstall && k.hasInstall
			readOnlyAvailable := k.state == updater.PhaseAvailable && !canInstallNow
			ui.Row().Style(
				style.Width(style.Fill),
				style.Padding(12, padX, 14, padX),
				style.Gap(8),
				style.Wrap(true),
				style.Align(style.Center),
				style.NoShrink(true),
				style.BorderWidth(1, 0, 0, 0),
				style.BorderColor(uitheme.AdaptiveInk.Line),
			).Children(func() {
				if !readOnlyAvailable {
					uikit.Button(uikit.ButtonGhost, locales.UpdatesViewOnGitHub(), uitheme.IcLink).Key("update-notes-github").OnClick(func() {
						a.Actions().OpenURL(u.ReleaseURL())
					})
				}
				ui.Spacer()
				switch k.state {
				case updater.PhaseAvailable:
					if rel.Version != "" && !k.skipped {
						uikit.Button(uikit.ButtonGhost, locales.ActionSkip(), nil).Key("update-notes-skip").OnClick(func() {
							next := a.Settings()
							next.SkippedVersion = rel.Version
							a.SetSkippedVersion(rel.Version)
							a.Actions().ApplySettings(next)
							a.CloseUpdateNotes()
						})
					}
					uikit.Button(uikit.ButtonPlain, locales.ActionClose(), nil).Key("update-notes-dismiss").OnClick(a.CloseUpdateNotes)
					if canInstallNow {
						if k.manualOnly {
							btn := uikit.Button(uikit.ButtonPrimary, locales.UpdatesInstallManually(), uitheme.IcDown).Key("update-notes-install-manual")
							if parsed.HasBreaking() {
								btn.Style(style.Background(uitheme.AdaptiveInk.Bad))
							}
							btn.OnClick(func() {
								u.Install()
								a.SetNotesVisible(false)
								a.GoSettings("updates")
							})
						} else {
							uikit.Button(uikit.ButtonPrimary, locales.UpdatesInstall(), uitheme.IcDown).Key("update-notes-install").OnClick(func() {
								u.Install()
								a.SetNotesVisible(false)
								a.GoSettings("updates")
							})
						}
					} else {
						uikit.Button(uikit.ButtonPrimary, locales.UpdatesOpenOnGitHub(), uitheme.IcLink).Key("update-notes-open-github").OnClick(func() {
							a.Actions().OpenURL(u.ReleaseURL())
						})
					}
				case updater.PhaseDownloading:
					uikit.Button(uikit.ButtonGhost, locales.ActionCancel(), nil).OnClick(func() {
						u.Cancel()
						a.Sync()
					})
					uikit.Button(uikit.ButtonPlain, locales.ActionClose(), nil).OnClick(a.CloseUpdateNotes)
				case updater.PhaseReadyToRestart:
					uikit.Button(uikit.ButtonPlain, locales.ActionClose(), nil).OnClick(a.CloseUpdateNotes)
					uikit.Button(uikit.ButtonPrimary, locales.UpdatesRestartNow(), nil).OnClick(func() {
						u.Restart()
						a.Sync()
					})
				default:
					uikit.Button(uikit.ButtonPlain, locales.ActionClose(), nil).OnClick(a.CloseUpdateNotes)
				}
			})
		})
	})
}

func ReleaseLevelPill(level updater.ReleaseLevel) ui.Element {
	switch level {
	case updater.LevelBreaking:
		return uikit.Pill(uikit.PillBad, uitheme.IcWarn, locales.UpdatesLevelBreaking())
	case updater.LevelImportant:
		return uikit.Pill(uikit.PillWarn, uitheme.IcInfo, locales.UpdatesLevelImportant())
	default:
		return uikit.Pill(uikit.PillRun, uitheme.IcDown, locales.UpdatesLevelStandard())
	}
}

func renderReleaseSectionCard(idx int, sec updater.ReleaseSection, mdOpts *markdown.Options) {
	var (
		tone    = uikit.BannerNeutral
		border  = uitheme.AdaptiveInk.Line
		titleFg = uitheme.AdaptiveInk.Fg
		iconFg  = uitheme.AdaptiveInk.Muted
		ic      = uitheme.IcInfo
		weight  = style.Weight(650)
	)
	switch sec.Kind {
	case updater.ChangeBreaking:
		tone = uikit.BannerBad
		border = uitheme.AdaptiveInk.Bad.Alpha(0.28)
		titleFg = uitheme.AdaptiveInk.Bad
		iconFg = uitheme.AdaptiveInk.Bad
		ic = uitheme.IcWarn
		weight = 700
	case updater.ChangeMigration:
		tone = uikit.BannerWarn
		border = uitheme.AdaptiveInk.Warn.Alpha(0.28)
		titleFg = uitheme.AdaptiveInk.Warn
		iconFg = uitheme.AdaptiveInk.Warn
		ic = uitheme.IcBolt
	case updater.ChangeSecurity:
		iconFg = uitheme.AdaptiveInk.Accent
		ic = uitheme.IcLock
	case updater.ChangeFeatures:
		iconFg = uitheme.AdaptiveInk.Accent
		ic = uitheme.IcPlus
	case updater.ChangeImprovements:
		iconFg = uitheme.AdaptiveInk.Muted
		ic = uitheme.IcSliders
	case updater.ChangeFixes:
		iconFg = uitheme.AdaptiveInk.OK
		ic = uitheme.IcCheck
	}

	uikit.InlineBannerColumn(fmt.Sprintf("notes-sec-%d-%s", idx, sec.Kind), tone,
		style.Padding(12, 14),
		style.Gap(8),
		style.BorderWidth(1),
		style.BorderColor(border),
	).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Icon(ic).Style(style.FontSize(14), style.TextColor(iconFg), style.NoShrink(true))
			ui.Text(sec.Title).Style(
				style.FontSize(13.5), style.FontWeight(weight), style.TextColor(titleFg),
				style.Grow(1), style.Shrink(1), style.MinWidth(0),
			)
			if sec.Version != "" {
				uikit.Chip("v"+sec.Version, titleFg)
			}
		})
		markdown.View(sec.Markdown, mdOpts)
	})
}

func (a View) releaseNotesMarkdownOptions() *markdown.Options {
	return &markdown.Options{
		WrapCode: true,
		Theme: &markdown.Theme{
			FontSize:            13,
			CodeFont:            uitheme.MonoFont,
			LineHeight:          1.55,
			CodeLineHeight:      1.4,
			Text:                uitheme.AdaptiveInk.Fg,
			Muted:               uitheme.AdaptiveInk.Muted,
			Link:                uitheme.AdaptiveInk.Accent,
			Strong:              uitheme.AdaptiveInk.Fg,
			StrongWeight:        style.Semibold,
			Code:                uitheme.AdaptiveInk.Fg,
			CodeBackground:      uitheme.AdaptiveInk.Track,
			CodeSize:            0.88,
			InlineCodeMargin:    0.125,
			BlockSpacing:        0.5,
			ItemSpacing:         0.28,
			ListIndent:          1.5,
			QuoteBar:            uitheme.AdaptiveInk.Line2,
			QuoteText:           uitheme.AdaptiveInk.Muted,
			QuoteBarWidth:       3,
			Rule:                uitheme.AdaptiveInk.Line,
			CodeBlockBackground: uitheme.AdaptiveInk.Ground,
			CodeBlockBorder:     uitheme.AdaptiveInk.Line,
			CodeBlockRadius:     uitheme.RadiusInner,
			CodeBlockPadding:    0.75,
			TableBorder:         uitheme.AdaptiveInk.Line,
			TableHeader:         uitheme.AdaptiveInk.Track,
			Mark:                uitheme.AdaptiveInk.WarnSoft,
			Checkbox:            uitheme.AdaptiveInk.Accent,
		},
		OnLink: func(dest string) bool {
			if strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "http://") {
				a.Actions().OpenURL(dest)
			}
			return true
		},
		Resolve: func(in parser.Inline) (string, bool) {
			if in.Kind == parser.Reference {
				repo, num := in.Ref()
				if num > 0 {
					if repo == "" {
						repo = updater.DefaultRepo
					}
					return fmt.Sprintf("https://github.com/%s/issues/%d", repo, num), true
				}
			}
			return "", false
		},
	}
}

func preferredNotesLocaleIndex(avail []string, uiLocale string) int {
	if len(avail) == 0 {
		return 0
	}
	norm := strings.ToLower(strings.TrimSpace(uiLocale))
	want := "en"
	if strings.HasPrefix(norm, "zh") {
		want = "zh-Hans"
	}
	for i, code := range avail {
		if code == want {
			return i
		}
	}
	return 0
}

func NotesLocaleLabel(code string) string {
	switch code {
	case "zh-Hans":
		return "简体中文"
	case "en":
		return "English"
	default:
		return code
	}
}
