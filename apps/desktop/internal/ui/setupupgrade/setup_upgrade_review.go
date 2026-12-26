package setupupgrade

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

const (
	FlacReviewTabDamaged  = "damaged"
	FlacReviewTabExisting = "existing"
	FlacReviewTabSync     = "sync"
)

// setupFLACReviewStep renders ALAC -> FLAC Step 4 (pre-conversion preview &
// confirm): unboxed summary metrics, a pre-conversion attention list showing
// Apple Music source-damaged ALAC files (with a clear explanation that
// transcoded FLAC is not strictly lossless), pre-existing sibling .flac skips,
// and hook-converted DB path sync candidates.
func (a View) setupFLACReviewStep(kicker string) {
	f := a.SetupForm()
	ui.Dynamic(func() {
		_ = a.RevSetup().Get()
		_ = a.RevServer().Get()

		t := a.UpgradeTool(client.UpgradeToolALACToFLAC)
		var probe *client.UpgradeProbeSummary
		if t != nil {
			probe = t.Probe
		}

		sub := locales.UpgradeFLACReviewSubClean()
		if probe != nil && probe.DamagedSources > 0 {
			sub = locales.UpgradeFLACReviewSubDamaged()
		}

		ui.Column().Key(client.UpgradeToolALACToFLAC+"-step-3").Style(style.Width(style.Fill), style.Gap(18)).Children(func() {
			upgradePipelineHeader(false, kicker, locales.UpgradeFLACReviewTitle(), sub)
			a.setupFLACReviewMetrics(probe)
			a.setupFLACReviewFindings(probe)
			a.setupFLACReviewOptionsRecap(probe, f)
		})
	})
}

type flacReviewMetric struct {
	label string
	value string
	extra string
	color style.Color
}

func (a View) setupFLACReviewMetrics(probe *client.UpgradeProbeSummary) {
	var metrics []flacReviewMetric
	if probe == nil {
		metrics = append(metrics, flacReviewMetric{
			label: locales.UpgradeFLACMetricConvert(),
			value: locales.UpgradeScanningStat(),
			color: uitheme.AdaptiveInk.Faint,
		})
	} else {
		convColor := uitheme.AdaptiveInk.Accent
		convExtra := ""
		if probe.Actionable == 0 {
			convColor = uitheme.AdaptiveInk.OK
		} else if probe.EstimatedBytes > 0 {
			convExtra = formatUpgradeBytes(probe.EstimatedBytes)
		}
		metrics = append(metrics, flacReviewMetric{
			label: locales.UpgradeFLACMetricConvert(),
			value: locales.UpgradeFLACCountUnit(probe.Actionable),
			extra: convExtra,
			color: convColor,
		})
		if probe.DamagedSources > 0 {
			metrics = append(metrics, flacReviewMetric{
				label: locales.UpgradeFLACMetricDamaged(),
				value: locales.UpgradeFLACCountUnit(probe.DamagedSources),
				color: uitheme.AdaptiveInk.Warn,
			})
		}
		if probe.ExistingFLAC > 0 {
			metrics = append(metrics, flacReviewMetric{
				label: locales.UpgradeFLACMetricExisting(),
				value: locales.UpgradeFLACCountUnit(probe.ExistingFLAC),
				color: uitheme.AdaptiveInk.Muted,
			})
		}
		if probe.DBPathSync > 0 {
			metrics = append(metrics, flacReviewMetric{
				label: locales.UpgradeFLACMetricSync(),
				value: locales.UpgradeFLACSyncCountUnit(probe.DBPathSync),
				color: uitheme.AdaptiveInk.OK,
			})
		}
	}

	renderMetric := func(m flacReviewMetric, padL, padR, grow float32) {
		ui.Column().Style(
			style.Grow(grow), style.Basis(0), style.MinWidth(0),
			style.Padding(0, padR, 0, padL), style.Gap(3),
		).Children(func() {
			ui.Text(m.label).Style(style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"))
			ui.Row().Style(style.Align(style.Baseline), style.Gap(6)).Children(func() {
				ui.Text(m.value).Style(
					uikit.MetaStyle(14.5), style.FontWeight(600),
					style.TextColor(m.color),
					style.SingleLine(true), style.NoShrink(true),
				)
				if m.extra != "" {
					ui.Text(m.extra).Style(
						uikit.MetaStyle(11.5), style.TextColor(uitheme.AdaptiveInk.Faint),
						style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1),
					)
				}
			})
		})
	}

	ui.DynamicOn(a.IsPhone, func(phone bool) {
		if phone && len(metrics) > 2 {
			// Render 2×2 grid on narrow phones instead of 4 cramped columns.
			ui.Column().Key("flac-review-metrics").Style(
				style.Width(style.Fill),
				style.BorderWidth(1, 0, 1, 0), style.BorderColor(uitheme.AdaptiveInk.Line),
			).Dividers(style.Rule{Width: 1, Color: uitheme.AdaptiveInk.Line.Alpha(0.65)}).Children(func() {
				for rowStart := 0; rowStart < len(metrics); rowStart += 2 {
					rowEnd := min(rowStart+2, len(metrics))
					ui.Row().Style(
						style.Width(style.Fill),
						style.Padding(10, 0), style.Align(style.Center),
					).Dividers(style.Rule{Width: 1, Color: uitheme.AdaptiveInk.Line.Alpha(0.65)}).Children(func() {
						for j := rowStart; j < rowEnd; j++ {
							padL, padR := float32(12), float32(12)
							if j == rowStart {
								padL = 0
							}
							if j == rowEnd-1 {
								padR = 0
							}
							renderMetric(metrics[j], padL, padR, 1)
						}
					})
				}
			})
			return
		}
		ui.Row().Key("flac-review-metrics").Style(
			style.Width(style.Fill),
			style.BorderWidth(1, 0, 1, 0), style.BorderColor(uitheme.AdaptiveInk.Line),
			style.Padding(12, 0), style.Align(style.Center),
		).Dividers(style.Rule{Width: 1, Color: uitheme.AdaptiveInk.Line.Alpha(0.65)}).Children(func() {
			for i, m := range metrics {
				padL, padR := float32(14), float32(14)
				if i == 0 {
					padL = 0
				}
				if i == len(metrics)-1 {
					padR = 0
				}
				grow := float32(1)
				if i == 0 && m.extra != "" && len(metrics) >= 3 {
					grow = 1.45
				}
				renderMetric(m, padL, padR, grow)
			}
		})
	})
}

func (a View) setupFLACReviewFindings(probe *client.UpgradeProbeSummary) {
	if probe == nil {
		return
	}
	var cats []string
	if probe.DamagedSources > 0 {
		cats = append(cats, FlacReviewTabDamaged)
	}
	if probe.ExistingFLAC > 0 {
		cats = append(cats, FlacReviewTabExisting)
	}
	if probe.DBPathSync > 0 {
		cats = append(cats, FlacReviewTabSync)
	}
	if len(cats) == 0 {
		ui.Row().Key("flac-review-clean").Style(
			style.Width(style.Fill), style.Gap(14), style.Align(style.Center), style.Padding(8, 0),
		).Children(func() {
			uikit.IconWell(34, uitheme.AdaptiveInk.OKSoft).Children(func() {
				ui.Icon(uitheme.IcCheck).Style(style.FontSize(16), style.TextColor(uitheme.AdaptiveInk.OK))
			})
			ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Text(locales.UpgradeFLACCleanTitle()).Style(style.FontSize(14), style.FontWeight(600), style.LineHeight(1.35))
				ui.Text(locales.UpgradeFLACCleanBody()).Style(style.FontSize(13), style.TextColor(uitheme.AdaptiveInk.Muted), style.LineHeight(1.5))
			})
		})
		return
	}

	active := a.SetupForm().UpgradePreviewTab
	valid := false
	for _, c := range cats {
		if c == active {
			valid = true
			break
		}
	}
	if !valid {
		active = cats[0]
	}

	tabMeta := func(cat string) (label, explain string, ic *ui.SVG, accent, soft style.Color) {
		switch cat {
		case FlacReviewTabDamaged:
			return locales.UpgradeFLACTabDamaged(probe.DamagedSources),
				locales.UpgradeFLACDamagedExplain(),
				uitheme.IcWarn, uitheme.AdaptiveInk.Warn, uitheme.AdaptiveInk.WarnSoft
		case FlacReviewTabExisting:
			return locales.UpgradeFLACTabExisting(probe.ExistingFLAC),
				locales.UpgradeFLACExistingExplain(),
				uitheme.IcDisk, uitheme.AdaptiveInk.Muted, uitheme.AdaptiveInk.Wash
		default:
			return locales.UpgradeFLACTabSync(probe.DBPathSync),
				locales.UpgradeFLACSyncExplain(),
				uitheme.IcCheck, uitheme.AdaptiveInk.OK, uitheme.AdaptiveInk.OKSoft
		}
	}

	_, activeExplain, activeIcon, activeAccent, activeSoft := tabMeta(active)

	ui.Column().Key("flac-review-findings").Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
		// Section header or hairline category tabs.
		ui.Row().Style(style.Width(style.Fill), style.Height(28), style.Align(style.Center), style.Gap(12)).Children(func() {
			if len(cats) == 1 {
				lbl, _, ic, col, _ := tabMeta(cats[0])
				ui.Row().Style(style.Align(style.Center), style.Gap(7), style.Shrink(1), style.MinWidth(0)).Children(func() {
					ui.Icon(ic).Style(style.FontSize(13.5), style.TextColor(col), style.NoShrink(true))
					ui.Text(lbl).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(uitheme.AdaptiveInk.Fg), style.SingleLine(true), style.Ellipsis("…"))
				})
			} else {
				renderTabs := func() {
					ui.Row().Style(style.Align(style.Center), style.Gap(16), style.NoShrink(true)).Children(func() {
						for _, cat := range cats {
							c := cat
							lbl, _, _, col, _ := tabMeta(c)
							isActive := c == active
							txtCol := uitheme.AdaptiveInk.Muted
							borderCol := style.Color{}
							weight := 500
							if isActive {
								txtCol = uitheme.AdaptiveInk.Fg
								if c == FlacReviewTabDamaged {
									txtCol = uitheme.AdaptiveInk.Warn
								}
								borderCol = col
								if c == FlacReviewTabExisting {
									borderCol = uitheme.AdaptiveInk.Fg
								}
								weight = 600
							}
							b := ui.ButtonBase().Key("flac-review-tab-"+c).Style(
								style.Height(28), style.Padding(0, 2), style.Align(style.Center),
								style.BorderWidth(0, 0, 2, 0), style.BorderColor(borderCol),
								style.NoShrink(true),
							).OnClick(func() {
								if a.SetupForm().UpgradePreviewTab == c {
									return
								}
								a.SetupForm().UpgradePreviewTab = c
								a.Sync()
							})
							b.Children(func() {
								ui.Text(lbl).Style(style.FontSize(12.5), style.FontWeight(weight), style.TextColor(txtCol), style.SingleLine(true))
							})
						}
					})
				}
				ui.DynamicOn(a.IsPhone, func(phone bool) {
					if phone {
						uikit.ScrollXStrip("flac-review-tabs-scroll", renderTabs).Style(style.Width(style.Fill))
						return
					}
					renderTabs()
				})
			}
		})

		// Fixed-height 1-line explanatory banner on desktop (U-02 & U-08);
		// flexible height on phone so wrapped text never clips vertically.
		uikit.InlineBanner("flac-review-explain-"+active, uikit.BannerNeutral,
			style.Background(activeSoft),
			style.Gap(8),
			style.Dynamic(func() style.Attr {
				if a.IsPhone() {
					return style.Of(style.MinHeight(34), style.Padding(8, 12))
				}
				return style.Of(style.Height(34), style.Padding(0, 12))
			}),
		).Children(func() {
			ui.Icon(activeIcon).Style(style.FontSize(13), style.TextColor(activeAccent), style.NoShrink(true))
			ui.Text(activeExplain).Style(
				style.FontSize(12), style.TextColor(activeAccent), style.LineHeight(1.4),
				style.Grow(1), style.Shrink(1), style.MinWidth(0),
			)
		})

		// Scrollable hairline file list. When multiple tabs exist, lock viewport
		// height to 180px so tab switching causes 0px vertical jitter (U-02).
		listAttrs := []style.Attr{
			style.Width(style.Fill),
			style.BorderWidth(1, 0, 0, 0), style.BorderColor(uitheme.AdaptiveInk.Line),
		}
		if len(cats) > 1 {
			listAttrs = append(listAttrs, style.Height(180))
		} else {
			listAttrs = append(listAttrs, style.MaxHeight(180))
		}

		ui.ScrollView().Key("flac-review-list-" + active).Style(listAttrs...).Children(func() {
			ui.Column().Style(style.Width(style.Fill)).Dividers(style.Rule{Width: 1, Color: uitheme.AdaptiveInk.Line.Alpha(0.55)}).Children(func() {
				switch active {
				case FlacReviewTabDamaged:
					for i, df := range probe.DamagedFiles {
						flacReviewFileRow(
							fmt.Sprintf("dmg-%d", i),
							uitheme.IcWarn, uitheme.AdaptiveInk.Warn,
							df.Path,
							formatDamagedPreviewBadge(df),
							uitheme.AdaptiveInk.Warn,
						)
					}
					if rem := probe.DamagedSources - len(probe.DamagedFiles); rem > 0 {
						flacReviewMoreRow(rem)
					}
				case FlacReviewTabExisting:
					for i, p := range probe.ExistingFLACFiles {
						flacReviewFileRow(
							fmt.Sprintf("ex-%d", i),
							uitheme.IcDisk, uitheme.AdaptiveInk.Muted,
							p,
							locales.UpgradeFLACExistingRowTag(),
							uitheme.AdaptiveInk.Muted,
						)
					}
					if rem := probe.ExistingFLAC - len(probe.ExistingFLACFiles); rem > 0 {
						flacReviewMoreRow(rem)
					}
				default:
					for i, p := range probe.DBPathSyncFiles {
						flacReviewFileRow(
							fmt.Sprintf("sync-%d", i),
							uitheme.IcCheck, uitheme.AdaptiveInk.OK,
							p,
							locales.UpgradeFLACSyncRowTag(),
							uitheme.AdaptiveInk.OK,
						)
					}
					if rem := probe.DBPathSync - len(probe.DBPathSyncFiles); rem > 0 {
						flacReviewMoreRow(rem)
					}
				}
			})
		})
	})
}

func flacReviewFileRow(key string, ic *ui.SVG, icColor style.Color, path, badge string, badgeColor style.Color) {
	ui.Row().Key(key).Style(
		style.Width(style.Fill), style.Height(36), style.Padding(0, 4),
		style.Gap(10), style.Align(style.Center),
	).Children(func() {
		ui.Icon(ic).Style(style.FontSize(12), style.TextColor(icColor), style.NoShrink(true))
		ui.Text(path).Style(
			style.Grow(1), style.Shrink(1), style.MinWidth(0),
			style.FontSize(12.5), style.TextColor(uitheme.AdaptiveInk.Fg),
			style.SingleLine(true), style.Ellipsis("…"),
		)
		ui.Text(badge).Style(
			uikit.MetaStyle(11.5), style.TextColor(badgeColor),
			style.SingleLine(true), style.NoShrink(true),
		)
	})
}

func flacReviewMoreRow(remaining int) {
	ui.Row().Key("flac-review-more").Style(
		style.Width(style.Fill), style.Height(30), style.Padding(0, 4),
		style.Align(style.Center), style.Justify(style.Center),
	).Children(func() {
		ui.Text(locales.UpgradeFLACMoreFiles(remaining)).Style(
			style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.Faint), style.SingleLine(true),
		)
	})
}

func formatDamagedPreviewBadge(df client.UpgradeProbeDamagedFile) string {
	if df.DamagedEscapeFrames > 0 {
		switch {
		case df.Concealed:
			return locales.UpgradeFLACDamagedRowConcealed(df.DamagedEscapeFrames)
		case df.Untouched:
			return locales.UpgradeFLACDamagedRowUntouched(df.DamagedEscapeFrames)
		default:
			return locales.UpgradeFLACDamagedRowPatched(df.DamagedEscapeFrames)
		}
	}
	return locales.UpgradeFLACDamagedRowPackets(max(1, df.PatchedPackets))
}

func (a View) setupFLACReviewOptionsRecap(probe *client.UpgradeProbeSummary, f *SetupForm) {
	scopeLbl := locales.UpgradeScopeDB()
	if f.UpgradeScope == client.UpgradeScopeDir {
		scopeLbl = locales.UpgradeScopeDir()
	}
	coverLbl := locales.UpgradeFLACCoverModeAllJPEG()
	switch f.upgradeCoverMode {
	case client.UpgradeCoverModeOversized:
		coverLbl = locales.UpgradeFLACCoverModeOversized()
	case client.UpgradeCoverModeNone:
		coverLbl = locales.UpgradeFLACCoverModeNone()
	}
	parts := []string{scopeLbl}
	if f.upgradeMtime {
		parts = append(parts, locales.UpgradePreserveMtimeLabel())
	}
	parts = append(parts, locales.UpgradeKeyValue(locales.UpgradeFLACCoverModeLabel(), coverLbl))
	if probe != nil && probe.OversizedCovers > 0 {
		parts = append(parts, locales.UpgradeFLACOversizedNotice(probe.OversizedCovers))
	}
	ui.Text(strings.Join(parts, " · ")).Style(
		style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.Muted),
		style.SingleLine(true), style.Ellipsis("…"),
	)
}
