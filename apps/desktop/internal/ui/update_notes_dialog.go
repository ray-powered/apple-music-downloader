package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/updater"
	"amdl/apps/desktop/locales"
	"amdl/internal/buildinfo"
)

// OpenUpdateNotes opens the in-app structured release notes modal for the
// currently available (or staged) desktop update.
func (a *App) OpenUpdateNotes() {
	if a.Updater == nil || a.Updater.Available == nil {
		return
	}
	a.updateNotesOpen = true
	a.Sync()
}

// CloseUpdateNotes dismisses the in-app release notes modal.
func (a *App) CloseUpdateNotes() {
	if !a.updateNotesOpen {
		return
	}
	a.updateNotesOpen = false
	a.Sync()
}

func (a *App) updateNotesDialog() {
	a.ensureSignals()
	ui.Watch(a.sig.updateNotesOpen.Get, func(open, _ bool) {
		if !open {
			a.updateNotesOpen = false
		}
	})
	ui.Watch(func() bool {
		if !a.sig.updateNotesOpen.Get() {
			return false
		}
		_ = a.sig.revUpdater.Get()
		_ = a.sig.appRuntime.Get()
		return a.Updater == nil || a.Updater.Available == nil
	}, func(invalid, _ bool) {
		if invalid {
			a.updateNotesOpen = false
			a.sig.updateNotesOpen.Set(false)
		}
	})
	a.dialogBase(a.sig.updateNotesOpen, func(_, panel ui.Element) {
		panel.Key("update-notes-dialog").Label(func() string {
			_ = a.sig.revUpdater.Get()
			if a.Updater != nil && a.Updater.Available != nil && a.Updater.Available.Version != "" {
				return "AMDL v" + a.Updater.Available.Version
			}
			return locales.SettingsNavUpdates()
		}).Style(
			a.dialogWidth(640),
			style.MaxHeight(style.Percent(86)),
			style.Padding(0),
			style.Gap(0),
			style.Overflow(style.Clip),
		)

		// Per-open locale selector index, initialized from the active UI locale
		// and updated via ui.Watch when the release version or UI locale changes.
		initLang := 0
		if a.Updater != nil && a.Updater.Available != nil {
			initLang = preferredNotesLocaleIndex(a.Updater.Available.ParsedNotes().AvailableLocales(), locales.Current())
		}
		langIdx := ui.NewSignal(initLang)
		type langSyncKey struct {
			ver string
			loc string
		}
		ui.Watch(func() langSyncKey {
			_ = a.sig.revUpdater.Get()
			_ = a.sig.appRuntime.Get()
			ver := ""
			if a.Updater != nil && a.Updater.Available != nil {
				ver = a.Updater.Available.Version
			}
			return langSyncKey{ver: ver, loc: locales.Current()}
		}, func(next, _ langSyncKey) {
			if a.Updater == nil || a.Updater.Available == nil {
				langIdx.Set(0)
				return
			}
			avail := a.Updater.Available.ParsedNotes().AvailableLocales()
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
			_ = a.sig.revUpdater.Get()
			_ = a.sig.appRuntime.Get()
			u := a.Updater
			if u == nil || u.Available == nil {
				return notesDialogKey{uiLocale: locales.Current(), phone: a.isPhone()}
			}
			rel := u.Available
			parsed := rel.ParsedNotes()
			skipped := rel.Version != "" && strings.TrimPrefix(strings.TrimSpace(a.Settings.SkippedVersion), "v") == rel.Version
			return notesDialogKey{
				version:     rel.Version,
				state:       u.State,
				canInstall:  u.CanInstall,
				hasInstall:  rel.Install != nil,
				skipped:     skipped,
				autoBlocked: u.AutoInstallBlocked || (a.Settings.AutoDownloadUpdates && u.CanInstall && parsed.RequiresManualInstall()),
				level:       parsed.Level,
				manualOnly:  parsed.RequiresManualInstall(),
				uiLocale:    locales.Current(),
				phone:       a.isPhone(),
			}
		}, func(k notesDialogKey) {
			u := a.Updater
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
				style.BorderColor(adaptiveInk.Line),
			).Children(func() {
				ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(4)).Children(func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
						ui.Text("AMDL v"+rel.Version).Role(ui.RoleHeading).Level(2).Style(
							style.FontSize(17), style.FontWeight(700), style.SingleLine(true),
						)
						releaseLevelPill(parsed.Level)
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
						style.TextColor(adaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"),
					)
				})
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					if len(availLocs) > 1 {
						labels := make([]string, len(availLocs))
						for i, code := range availLocs {
							labels[i] = notesLocaleLabel(code)
						}
						uikit.Segmented("update-notes-lang", langIdx, labels, nil)
					}
					ui.ButtonBase().Key("update-notes-close").Label(locales.ActionClose()).Style(
						style.Width(28), style.Height(28), style.Radius(radiusControl),
						style.Align(style.Center), style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(adaptiveInk.Track)),
						style.Pressed(style.Background(adaptiveInk.TrackPressed)),
					).OnClick(a.CloseUpdateNotes).Children(func() {
						ui.Icon(icCross).Style(style.FontSize(14), style.TextColor(adaptiveInk.Muted))
					})
				})
			})

			// 2. Breaking / auto-install-paused callout banner
			if parsed.RequiresManualInstall() {
				tone, border, iconCol, ic := bannerBad, adaptiveInk.Bad.Alpha(0.28), adaptiveInk.Bad, icWarn
				bannerText := locales.UpdatesBreakingBanner()
				switch {
				case parsed.HasBreaking() && k.autoBlocked:
					bannerText = locales.UpdatesBreakingBannerAutoPaused()
				case parsed.HasBreaking():
					bannerText = locales.UpdatesBreakingBanner()
				default:
					tone, border, iconCol, ic = bannerWarn, adaptiveInk.Warn.Alpha(0.28), adaptiveInk.Warn, icInfo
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
							style.TextColor(adaptiveInk.Fg), style.Grow(1), style.Shrink(1), style.MinWidth(0),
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
			a.bindScrollbar(sc)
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
							uikit.InlineBanner("update-notes-empty", bannerNeutral,
								style.Padding(14, 16),
								style.BorderWidth(1),
								style.BorderColor(adaptiveInk.Line),
							).Children(func() {
								ui.Icon(icInfo).Style(style.FontSize(15), style.TextColor(adaptiveInk.Muted), style.NoShrink(true))
								ui.Text(locales.UpdatesNotesEmpty()).Style(
									style.FontSize(12.5), style.LineHeight(1.45),
									style.TextColor(adaptiveInk.Muted), style.Grow(1), style.Shrink(1), style.MinWidth(0),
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
								style.BorderColor(adaptiveInk.Line),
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
				style.BorderColor(adaptiveInk.Line),
			).Children(func() {
				if !readOnlyAvailable {
					button(buttonGhost, locales.UpdatesViewOnGitHub(), icLink).Key("update-notes-github").OnClick(func() {
						a.Act.OpenURL(u.ReleaseURL())
					})
				}
				ui.Spacer()
				switch k.state {
				case updater.PhaseAvailable:
					if rel.Version != "" && !k.skipped {
						button(buttonGhost, locales.ActionSkip(), nil).Key("update-notes-skip").OnClick(func() {
							next := a.Settings
							next.SkippedVersion = rel.Version
							a.set.draft.SkippedVersion = rel.Version
							a.Act.ApplySettings(next)
							a.CloseUpdateNotes()
						})
					}
					button(buttonPlain, locales.ActionClose(), nil).Key("update-notes-dismiss").OnClick(a.CloseUpdateNotes)
					if canInstallNow {
						if k.manualOnly {
							btn := button(buttonPrimary, locales.UpdatesInstallManually(), icDown).Key("update-notes-install-manual")
							if parsed.HasBreaking() {
								btn.Style(style.Background(adaptiveInk.Bad))
							}
							btn.OnClick(func() {
								u.Install()
								a.updateNotesOpen = false
								a.GoSettings("updates")
							})
						} else {
							button(buttonPrimary, locales.UpdatesInstall(), icDown).Key("update-notes-install").OnClick(func() {
								u.Install()
								a.updateNotesOpen = false
								a.GoSettings("updates")
							})
						}
					} else {
						button(buttonPrimary, locales.UpdatesOpenOnGitHub(), icLink).Key("update-notes-open-github").OnClick(func() {
							a.Act.OpenURL(u.ReleaseURL())
						})
					}
				case updater.PhaseDownloading:
					button(buttonGhost, locales.ActionCancel(), nil).OnClick(func() {
						u.Cancel()
						a.Sync()
					})
					button(buttonPlain, locales.ActionClose(), nil).OnClick(a.CloseUpdateNotes)
				case updater.PhaseReadyToRestart:
					button(buttonPlain, locales.ActionClose(), nil).OnClick(a.CloseUpdateNotes)
					button(buttonPrimary, locales.UpdatesRestartNow(), nil).OnClick(func() {
						u.Restart()
						a.Sync()
					})
				default:
					button(buttonPlain, locales.ActionClose(), nil).OnClick(a.CloseUpdateNotes)
				}
			})
		})
	})
}

func releaseLevelPill(level updater.ReleaseLevel) ui.Element {
	switch level {
	case updater.LevelBreaking:
		return uikit.Pill(pillBad, icWarn, locales.UpdatesLevelBreaking())
	case updater.LevelImportant:
		return uikit.Pill(pillWarn, icInfo, locales.UpdatesLevelImportant())
	default:
		return uikit.Pill(pillRun, icDown, locales.UpdatesLevelStandard())
	}
}

func renderReleaseSectionCard(idx int, sec updater.ReleaseSection, mdOpts *markdown.Options) {
	var (
		tone    = bannerNeutral
		border  = adaptiveInk.Line
		titleFg = adaptiveInk.Fg
		iconFg  = adaptiveInk.Muted
		ic      = icInfo
		weight  = style.Weight(650)
	)
	switch sec.Kind {
	case updater.ChangeBreaking:
		tone = bannerBad
		border = adaptiveInk.Bad.Alpha(0.28)
		titleFg = adaptiveInk.Bad
		iconFg = adaptiveInk.Bad
		ic = icWarn
		weight = 700
	case updater.ChangeMigration:
		tone = bannerWarn
		border = adaptiveInk.Warn.Alpha(0.28)
		titleFg = adaptiveInk.Warn
		iconFg = adaptiveInk.Warn
		ic = icBolt
	case updater.ChangeSecurity:
		iconFg = adaptiveInk.Accent
		ic = icLock
	case updater.ChangeFeatures:
		iconFg = adaptiveInk.Accent
		ic = icPlus
	case updater.ChangeImprovements:
		iconFg = adaptiveInk.Muted
		ic = icSliders
	case updater.ChangeFixes:
		iconFg = adaptiveInk.OK
		ic = icCheck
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

func (a *App) releaseNotesMarkdownOptions() *markdown.Options {
	return &markdown.Options{
		WrapCode: true,
		Theme: &markdown.Theme{
			FontSize:            13,
			CodeFont:            MonoFont,
			LineHeight:          1.55,
			CodeLineHeight:      1.4,
			Text:                adaptiveInk.Fg,
			Muted:               adaptiveInk.Muted,
			Link:                adaptiveInk.Accent,
			Strong:              adaptiveInk.Fg,
			StrongWeight:        style.Semibold,
			Code:                adaptiveInk.Fg,
			CodeBackground:      adaptiveInk.Track,
			CodeSize:            0.88,
			InlineCodeMargin:    0.125,
			BlockSpacing:        0.5,
			ItemSpacing:         0.28,
			ListIndent:          1.5,
			QuoteBar:            adaptiveInk.Line2,
			QuoteText:           adaptiveInk.Muted,
			QuoteBarWidth:       3,
			Rule:                adaptiveInk.Line,
			CodeBlockBackground: adaptiveInk.Ground,
			CodeBlockBorder:     adaptiveInk.Line,
			CodeBlockRadius:     radiusInner,
			CodeBlockPadding:    0.75,
			TableBorder:         adaptiveInk.Line,
			TableHeader:         adaptiveInk.Track,
			Mark:                adaptiveInk.WarnSoft,
			Checkbox:            adaptiveInk.Accent,
		},
		OnLink: func(dest string) bool {
			if strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "http://") {
				a.Act.OpenURL(dest)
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

func notesLocaleLabel(code string) string {
	switch code {
	case "zh-Hans":
		return "简体中文"
	case "en":
		return "English"
	default:
		return code
	}
}
