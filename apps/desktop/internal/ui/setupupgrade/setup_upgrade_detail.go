package setupupgrade

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

// UpgradePipelineStage identifies one logical upgrade or migration stage in a
// unified multi-version pipeline (e.g. [LegacyWrapper, FaststartM4A] when
// upgrading across v2.3 -> v2.5+).
type UpgradePipelineStage string

const (
	UpgradeStageWelcome     UpgradePipelineStage = "release-welcome"
	UpgradeStageALACInfo    UpgradePipelineStage = "release-alac-info"
	UpgradeStageChanges     UpgradePipelineStage = "release-changes"
	UpgradeStageWASMWelcome UpgradePipelineStage = "wasm-welcome"
	UpgradeStageLegacy      UpgradePipelineStage = "legacy-wrapper"
	UpgradeStageFaststart   UpgradePipelineStage = client.UpgradeToolFaststartM4A
	UpgradeStageALACToFLAC  UpgradePipelineStage = client.UpgradeToolALACToFLAC
	upgradeStageALACRepair  UpgradePipelineStage = client.UpgradeToolALACRepair
)

func (s UpgradePipelineStage) toolID() string {
	switch s {
	case UpgradeStageFaststart, UpgradeStageALACToFLAC, upgradeStageALACRepair:
		return string(s)
	default:
		return ""
	}
}

func (s UpgradePipelineStage) stepCount() int {
	switch s {
	case UpgradeStageWelcome:
		return 1
	case UpgradeStageALACInfo:
		return 1
	case UpgradeStageChanges:
		return 1
	case UpgradeStageWASMWelcome:
		return 1
	case UpgradeStageLegacy:
		return 2
	case UpgradeStageFaststart:
		return 3
	case UpgradeStageALACToFLAC:
		return 4
	case upgradeStageALACRepair:
		return 3
	default:
		return 1
	}
}

func (s UpgradePipelineStage) label(version string) string {
	switch s {
	case UpgradeStageWelcome:
		return locales.UpgradeStageWelcomeLabel(version)
	case UpgradeStageALACInfo:
		return locales.UpgradeStageALACInfoLabel()
	case UpgradeStageChanges:
		return locales.UpgradeStageChangesLabel()
	case UpgradeStageWASMWelcome:
		return locales.WasmWelcomeEyebrow()
	case UpgradeStageLegacy:
		return locales.UpgradeStageLegacyLabel()
	case UpgradeStageFaststart:
		return locales.UpgradeStageFaststartLabel()
	case UpgradeStageALACToFLAC:
		return locales.UpgradeStageALACToFLACLabel()
	case upgradeStageALACRepair:
		return locales.SettingsALACRepairTitle()
	default:
		return string(s)
	}
}

// upgradeCompareSegment is one contiguous slice in a sleek macOS-style
// byte-stream track (such as MP4 container layout).
type upgradeCompareSegment struct {
	Label  string
	Weight float32
	Tone   string // "neutral", "accent", "ok", "muted"
}

type upgradeCompareRow struct {
	Badge    string
	Tag      string
	TagTone  string // "muted", "ok", "accent"
	Caption  string
	Segments []upgradeCompareSegment
}

var (
	icArrowHead = uitheme.Icon(`<path d="M5.5 3.5 10.5 8l-5 4.5"/>`)
)

// upgradeAiryFact is one unboxed macOS-style feature or impact row rendered
// directly on the backdrop with generous spacing.
type upgradeAiryFact struct {
	Icon   *ui.SVG
	Title  string
	Body   string
	Tone   string // "ok", "warn", "accent", "muted"
	Action func()
}

func (a View) UpgradePipelineActive() bool {
	return len(a.SetupForm().UpgradeStages) > 0 || a.SetupForm().Upgrade != nil || a.SetupForm().upgradeTools
}

func (a View) CurrentUpgradeStage() UpgradePipelineStage {
	if a.SetupForm().UpgradeStageIdx >= 0 && a.SetupForm().UpgradeStageIdx < len(a.SetupForm().UpgradeStages) {
		return a.SetupForm().UpgradeStages[a.SetupForm().UpgradeStageIdx]
	}
	if a.SetupForm().Upgrade != nil {
		return UpgradeStageLegacy
	}
	if a.SetupForm().upgradeTools {
		return UpgradeStageFaststart
	}
	return ""
}

func (a View) UpgradeWizardLocked() bool {
	switch st := a.CurrentUpgradeStage(); st {
	case UpgradeStageLegacy:
		return a.SetupForm().UpgradeBusy
	case UpgradeStageFaststart, UpgradeStageALACToFLAC, upgradeStageALACRepair:
		t := a.UpgradeTool(string(st))
		return t != nil && t.State == client.UpgradeStateRunning
	default:
		return false
	}
}

func (a View) stepUpgradePipelineBack() bool {
	f := a.SetupForm()
	if f.UpgradeStep > 0 {
		f.UpgradeStep--
		f.UpgradeErr = ""
		a.Sync()
		return true
	}
	// Allow stepping back into an earlier stage only if it has not been cleared
	// away (e.g. skipped legacy wrapper still has legacy info or demo replay).
	if f.UpgradeStageIdx > 0 {
		prev := f.UpgradeStages[f.UpgradeStageIdx-1]
		if prev == UpgradeStageLegacy && f.Upgrade == nil {
			return false
		}
		f.UpgradeStageIdx--
		f.UpgradeStep = prev.stepCount() - 1
		f.UpgradeErr = ""
		a.Sync()
		return true
	}
	return false
}

// AdvanceUpgradeStage moves to the next stage in the unified pipeline, or exits
// cleanly to AMDL when the final stage finishes or is skipped.
func (a View) AdvanceUpgradeStage() {
	f := a.SetupForm()
	f.UpgradeErr = ""
	if f.UpgradeStageIdx+1 < len(f.UpgradeStages) {
		f.UpgradeStageIdx++
		f.UpgradeStep = 0
		next := f.UpgradeStages[f.UpgradeStageIdx]
		if next == UpgradeStageFaststart || next == UpgradeStageALACToFLAC || next == upgradeStageALACRepair {
			f.upgradeTools = true
			if t := a.UpgradeTool(string(next)); t != nil {
				if t.Options.Scope == client.UpgradeScopeDir {
					f.UpgradeScope = client.UpgradeScopeDir
				}
				f.UpgradeDir = t.Options.Dir
				if t.Options.PreserveModTime != nil {
					f.upgradeMtime = *t.Options.PreserveModTime
				}
				if t.Options.CoverMode != "" {
					f.upgradeCoverMode = t.Options.CoverMode
				}
				if t.State == client.UpgradeStateFailed || t.State == client.UpgradeStateCancelled {
					f.UpgradeStep = next.stepCount() - 1
				}
			}
			f.SyncSignals()
			if !a.Store().Upgrades.Loaded && !a.Store().Upgrades.Loading {
				a.Store().LoadUpgrades(nil)
			}
			if next == UpgradeStageALACToFLAC || next == upgradeStageALACRepair {
				if t := a.Store().Upgrades.Tool(string(next)); t != nil && t.State == client.UpgradeStateIdle && t.Probe == nil && !a.Store().Upgrades.HasActive() {
					a.Store().ScanUpgrade(t.ID, a.CurrentUpgradeOptionsFor(t.ID))
				}
			}
		}
		a.Sync()
		return
	}
	if f.upgradeWelcomeFlow || isWelcomePipelineStage(a.CurrentUpgradeStage()) {
		a.MarkReleaseWelcomeSeen()
	}
	if a.CurrentUpgradeStage() == UpgradeStageWASMWelcome {
		a.markWASMWelcomeSeen()
	}
	a.ExitUpgradeGuide()
}

// upgradeStageKicker returns a quiet eyebrow string ("Stage 1 of 2 · Retire
// Legacy Wrapper") only when the pipeline spans multiple upgrade stages.
func (a View) upgradeStageKicker() string {
	stages := a.SetupForm().UpgradeStages
	if len(stages) <= 1 {
		return ""
	}
	idx := a.SetupForm().UpgradeStageIdx
	if idx < 0 || idx >= len(stages) {
		return ""
	}
	return locales.UpgradeStageEyebrow(idx+1, len(stages), stages[idx].label(upgradeDisplayVersion(a.currentReleaseVersion())))
}

// upgradePipelineHeader renders a spacious, left-aligned macOS editorial title
// block with pure open air above it (no floating checkout bar above the icon).
func upgradePipelineHeader(showIcon bool, kicker, title, subtitle string) {
	upgradePipelineHeaderWithAction(showIcon, kicker, title, subtitle, nil)
}

func upgradePipelineHeaderWithAction(showIcon bool, kicker, title, subtitle string, right func()) {
	ui.Column().Style(style.Width(style.Fill), style.Gap(9)).Children(func() {
		if showIcon {
			appBrandMark(44, 1, style.Margin(0, 0, 4, 0))
		}
		if kicker != "" {
			ui.Text(kicker).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(uitheme.AdaptiveInk.Accent))
		}
		if right != nil {
			ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Wrap(true), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
				uikit.Display(title, 25).Style(style.Grow(1), style.Shrink(1), style.MinWidth(0))
				right()
			})
		} else {
			uikit.Display(title, 25)
		}
		if subtitle != "" {
			ui.Text(subtitle).Style(style.FontSize(13.5), style.TextColor(uitheme.AdaptiveInk.Muted), style.LineHeight(1.55))
		}
	})
}

// upgradeFooterStepDots renders quiet, grouped step dots centered in the bottom
// action bar. Prior stages show subtle green dots, the active step elongates in
// Accent, and future steps stay faint. When a single-stage migration tool has
// nothing to act on or is already running/done, hide the dots so the footer
// never displays a dangling step indicator beside a single terminal button.
func (a View) upgradeFooterStepDots() {
	if a.UpgradeWizardLocked() {
		return
	}
	stages := a.SetupForm().UpgradeStages
	if len(stages) == 0 {
		return
	}
	if len(stages) == 1 {
		if toolID := stages[0].toolID(); toolID != "" {
			st, _ := a.upgradeToolState(toolID)
			if st == client.UpgradeStateRunning || st == client.UpgradeStateDone {
				return
			}
			t := a.UpgradeTool(toolID)
			if toolID != client.UpgradeToolALACRepair && a.SetupForm().UpgradeStep == 0 && st == client.UpgradeStateIdle &&
				t != nil && t.Probe != nil && t.Probe.Actionable == 0 && t.Probe.DBPathSync == 0 {
				return
			}
		}
	}
	totalSteps := 0
	for _, st := range stages {
		totalSteps += st.stepCount()
	}
	if totalSteps <= 1 {
		return
	}
	ui.Row().Style(style.Align(style.Center), style.Gap(12), style.NoShrink(true)).Children(func() {
		for si, st := range stages {
			n := st.stepCount()
			ui.Row().Style(style.Align(style.Center), style.Gap(5)).Children(func() {
				for step := range n {
					w := float32(5)
					col := uitheme.AdaptiveInk.Line2
					switch {
					case si < a.SetupForm().UpgradeStageIdx:
						col = uitheme.AdaptiveInk.OK
					case si == a.SetupForm().UpgradeStageIdx && step < a.SetupForm().UpgradeStep:
						col = uitheme.AdaptiveInk.Accent.Alpha(0.45)
					case si == a.SetupForm().UpgradeStageIdx && step == a.SetupForm().UpgradeStep:
						w = 16
						col = uitheme.AdaptiveInk.Accent
					}
					ui.Box().Style(
						style.Width(w), style.Height(5), style.Radius(uitheme.RadiusFull),
						style.Background(col),
					)
				}
			})
		}
	})
}

// upgradeAiryFactList renders unboxed macOS feature/impact rows directly on the
// open backdrop with generous breathing room (zero enclosing dark cage).
func upgradeAiryFactList(facts []upgradeAiryFact) {
	upgradeAiryFactListCompact(facts, 18, 4)
}

func upgradeAiryFactListCompact(facts []upgradeAiryFact, gap, padY float32) {
	ui.Column().Style(style.Width(style.Fill), style.Gap(gap), style.Padding(padY, 0)).Children(func() {
		for _, fact := range facts {
			bg, fg := uitheme.AdaptiveInk.Wash, uitheme.AdaptiveInk.Muted
			switch fact.Tone {
			case "ok":
				bg, fg = uitheme.AdaptiveInk.OKSoft, uitheme.AdaptiveInk.OK
			case "warn":
				bg, fg = uitheme.AdaptiveInk.WarnSoft, uitheme.AdaptiveInk.Warn
			case "accent":
				bg, fg = uitheme.AdaptiveInk.AccentSoft, uitheme.AdaptiveInk.Accent
			}
			ui.Row().Style(style.Width(style.Fill), style.Gap(16), style.Align(style.Start)).Children(func() {
				uikit.IconWell(34, bg, style.Margin(1, 0, 0, 0)).Children(func() {
					ui.Icon(fact.Icon).Style(style.FontSize(16), style.TextColor(fg))
				})
				colGap := float32(3)
				if fact.Action != nil {
					colGap = 1
				}
				ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(colGap)).Children(func() {
					if fact.Action != nil {
						ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center)).Children(func() {
							ui.Text(fact.Title).Style(style.FontSize(14), style.FontWeight(600), style.LineHeight(1.35), style.Grow(1), style.Shrink(1), style.MinWidth(0))
							fact.Action()
						})
					} else {
						ui.Text(fact.Title).Style(style.FontSize(14), style.FontWeight(600), style.LineHeight(1.35))
					}
					if fact.Body != "" {
						ui.Text(fact.Body).Style(style.FontSize(13), style.TextColor(uitheme.AdaptiveInk.Muted), style.LineHeight(1.55))
					}
				})
			})
		}
	})
}

// upgradeMiniAppMark draws a crisp 20x20 miniature of AMDL's adaptive five-mark
// app icon for inline use inside architecture flow nodes.
func upgradeMiniAppMark(muted bool) {
	op := float32(1)
	if muted {
		op = 0.55
	}
	appBrandMark(20, op)
}

// upgradeFlowConnector draws a crisp horizontal hairline connector with an
// integrated arrowhead between architecture nodes.
func upgradeFlowConnector(accent bool) {
	col := uitheme.AdaptiveInk.Line2
	h := float32(1)
	if accent {
		col = uitheme.AdaptiveInk.Accent
		h = 1.5
	}
	ui.Row().Style(style.Grow(1), style.MinWidth(14), style.Align(style.Center)).Children(func() {
		ui.Box().Style(style.Grow(1), style.Height(h), style.Background(col))
		ui.Icon(icArrowHead).Style(style.FontSize(11), style.TextColor(col), style.Margin(0, 0, 0, -5), style.NoShrink(true))
	})
}

// upgradeFlowNode draws one clean architectural pill/chip with a leading icon.
func upgradeFlowNode(iconEl func(), text string, bg, fg, border style.Color, faded bool) {
	attrs := []style.Attr{
		style.Height(34), style.Radius(uitheme.RadiusControl),
		style.Dynamic(func() style.Attr {
			if uikit.LayoutModeFor(ui.Current().Size().Get().Width) == uikit.LayoutPhone {
				return style.Of(style.Padding(0, 9), style.Gap(6))
			}
			return style.Of(style.Padding(0, 12), style.Gap(8))
		}),
		style.Align(style.Center), style.NoShrink(true),
		style.Background(bg),
	}
	if border != (style.Color{}) {
		attrs = append(attrs, style.BorderWidth(1), style.BorderColor(border))
	}
	if faded {
		attrs = append(attrs, style.Opacity(0.62))
	}
	ui.Row().Style(attrs...).Children(func() {
		if iconEl != nil {
			iconEl()
		}
		ui.Text(text).Style(style.FontSize(12.5), style.FontWeight(550), style.TextColor(fg), style.SingleLine(true))
	})
}

// upgradeAiryArchCompare renders a bespoke editorial node-and-arrow architecture
// diagram directly on the open backdrop (zero opaque gray outer box).
func upgradeAiryArchCompare() {
	ui.Column().Key("upgrade-arch-diagram").Style(
		style.Width(style.Fill),
		style.Padding(4, 0), style.Gap(16),
	).Children(func() {
		// Row 1: v2.3 & earlier (3-hop, muted/retired middle hop).
		ui.Column().Style(style.Width(style.Fill), style.Gap(9)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
				ui.Text(locales.SetupUpgradeDetailOldBadge()).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(uitheme.AdaptiveInk.Muted))
				ui.Text(locales.SetupUpgradeDetailOldTag()).Style(style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.Faint))
			})
			ui.Row().Style(
				style.Width(style.Fill), style.Align(style.Center),
				style.Dynamic(func() style.Attr {
					if uikit.LayoutModeFor(ui.Current().Size().Get().Width) == uikit.LayoutPhone {
						return style.Of(style.Wrap(true), style.GapX(4), style.GapY(8))
					}
					return style.Gap(8)
				}),
			).Children(func() {
				upgradeFlowNode(
					func() { upgradeMiniAppMark(true) },
					"AMDL",
					uitheme.AdaptiveInk.Wash, uitheme.AdaptiveInk.Muted, style.Color{}, true,
				)
				upgradeFlowConnector(false)
				upgradeFlowNode(
					func() { ui.Icon(uitheme.IcServer).Style(style.FontSize(13), style.TextColor(uitheme.AdaptiveInk.Warn)) },
					"Wrapper",
					uitheme.AdaptiveInk.WarnSoft, uitheme.AdaptiveInk.Warn, style.Color{}, true,
				)
				upgradeFlowConnector(false)
				upgradeFlowNode(
					func() { ui.Icon(uitheme.IcNote).Style(style.FontSize(13), style.TextColor(uitheme.AdaptiveInk.Muted)) },
					"Apple Music",
					uitheme.AdaptiveInk.Wash, uitheme.AdaptiveInk.Muted, style.Color{}, true,
				)
			})
		})

		// Row 2: Current AMDL (clean direct built-in path).
		ui.Column().Style(style.Width(style.Fill), style.Gap(9)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
				ui.Text(locales.SetupUpgradeDetailNewBadge()).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(uitheme.AdaptiveInk.Fg))
				ui.Text(locales.SetupUpgradeDetailNewTag()).Style(style.FontSize(11.5), style.FontWeight(550), style.TextColor(uitheme.AdaptiveInk.OK))
			})
			ui.Row().Style(
				style.Width(style.Fill), style.Align(style.Center),
				style.Dynamic(func() style.Attr {
					if uikit.LayoutModeFor(ui.Current().Size().Get().Width) == uikit.LayoutPhone {
						return style.Of(style.Wrap(true), style.GapX(6), style.GapY(8))
					}
					return style.Gap(10)
				}),
			).Children(func() {
				upgradeFlowNode(
					func() { upgradeMiniAppMark(false) },
					locales.SetupUpgradeDetailSegNative(),
					uitheme.AdaptiveInk.AccentSoft, uitheme.AdaptiveInk.Accent, style.Color{}, false,
				)
				upgradeFlowConnector(true)
				upgradeFlowNode(
					func() { ui.Icon(uitheme.IcNote).Style(style.FontSize(13), style.TextColor(uitheme.AdaptiveInk.OK)) },
					"Apple Music",
					uitheme.AdaptiveInk.OKSoft, uitheme.AdaptiveInk.OK, style.Color{}, false,
				)
			})
		})
	})
}

// upgradeAiryCompare renders a sleek macOS Storage-bar style continuous byte
// track directly on the open backdrop (zero opaque gray outer box).
func upgradeAiryCompare(rows []upgradeCompareRow) {
	ui.Column().Key("upgrade-container-diagram").Style(
		style.Width(style.Fill),
		style.Padding(4, 0), style.Gap(18),
	).Children(func() {
		for _, row := range rows {
			ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center)).Children(func() {
					ui.Text(row.Badge).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(uitheme.AdaptiveInk.Fg))
					if row.Tag != "" {
						tagCol := uitheme.AdaptiveInk.Faint
						if row.TagTone == "ok" {
							tagCol = uitheme.AdaptiveInk.OK
						} else if row.TagTone == "accent" {
							tagCol = uitheme.AdaptiveInk.Accent
						}
						ui.Text(row.Tag).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(tagCol))
					}
				})
				// Continuous single-track bar with razor-clean 1px internal dividers.
				ui.Row().Style(
					style.Width(style.Fill), style.Height(30), style.Radius(uitheme.RadiusControl),
					style.Overflow(style.Clip),
					style.Background(uitheme.AdaptiveInk.Wash),
				).Dividers(style.Rule{Width: 1, Color: uitheme.AdaptiveInk.Ground}).Children(func() {
					for _, seg := range row.Segments {
						bg := uitheme.AdaptiveInk.Wash
						fg := uitheme.AdaptiveInk.Muted
						switch seg.Tone {
						case "accent":
							bg = uitheme.AdaptiveInk.AccentSoft
							fg = uitheme.AdaptiveInk.Accent
						case "ok":
							bg = uitheme.AdaptiveInk.OKSoft
							fg = uitheme.AdaptiveInk.OK
						case "muted":
							bg = uitheme.AdaptiveInk.Wash.Alpha(0.55)
							fg = uitheme.AdaptiveInk.Faint
						}
						w := seg.Weight
						if w <= 0 {
							w = 1
						}
						ui.Box().Style(
							style.Grow(w), style.MinWidth(0), style.Height(style.Fill),
							style.Background(bg),
							style.Padding(0, 8), style.Align(style.Center), style.Justify(style.Center),
						).Children(func() {
							ui.Text(seg.Label).Style(
								style.Font(uitheme.MonoFont), style.FontSize(11), style.FontWeight(600),
								style.TextColor(fg), style.SingleLine(true), style.Ellipsis("…"),
							)
						})
					}
				})
				if row.Caption != "" {
					ui.Text(row.Caption).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted), style.LineHeight(1.45))
				}
			})
		}
	})
}

// upgradePipelineFooter renders the calm, balanced macOS Setup Assistant action
// bar: quiet Back / Skip on the left, grouped step dots in the center, and a
// composed primary CTA on the right.
func (a View) upgradePipelineFooter(
	showPrev bool, prevDisabled bool, onPrev func(),
	skipLabel string, skipDisabled bool, onSkip func(),
	primaryLabel string, primaryDisabled bool, onPrimary func(),
	primaryRooms ...string,
) {
	renderLeft := func() {
		if showPrev {
			b := uikit.Button(uikit.ButtonGhost, locales.UpgradeStepPrev(), uitheme.IcBack).Disabled(prevDisabled).Style(style.Height(36))
			if onPrev != nil {
				b.OnClick(onPrev)
			}
		}
		if skipLabel != "" {
			b := uikit.Button(uikit.ButtonGhost, skipLabel, nil).Disabled(skipDisabled).Style(style.Height(36))
			if onSkip != nil {
				b.OnClick(onSkip)
			}
		}
	}
	renderPrimary := func(padX float32) {
		if primaryLabel != "" {
			b := uikit.ButtonRooms(uikit.ButtonPrimary, primaryLabel, nil, primaryDisabled, primaryRooms...).Style(
				style.Height(38), style.Padding(0, padX), style.Radius(uitheme.RadiusControl), style.NoShrink(true),
			)
			if onPrimary != nil {
				b.OnClick(onPrimary)
			}
		}
	}

	ui.DynamicOn(a.IsPhone, func(phone bool) {
		if phone {
			ui.Column().Style(
				style.Width(style.Fill),
				style.BorderWidth(1, 0, 0, 0), style.BorderColor(uitheme.AdaptiveInk.Line),
				style.Margin(6, 0, 0, 0), style.Padding(12, 0, 0, 0),
				style.Gap(10), style.Align(style.Stretch),
			).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
					a.upgradeFooterStepDots()
				})
				ui.Row().Style(
					style.Width(style.Fill),
					style.Align(style.Center), style.Justify(style.SpaceBetween),
					style.Gap(8), style.Wrap(true),
				).Children(func() {
					ui.Row().Style(style.Align(style.Center), style.Gap(4), style.Wrap(true), style.Shrink(1), style.MinWidth(0)).Children(renderLeft)
					ui.Row().Style(style.Justify(style.End), style.Align(style.Center), style.NoShrink(true)).Children(func() {
						renderPrimary(16)
					})
				})
			})
			return
		}

		ui.Row().Style(
			style.Width(style.Fill),
			style.BorderWidth(1, 0, 0, 0), style.BorderColor(uitheme.AdaptiveInk.Line),
			style.Dynamic(func() style.Attr {
				if a.shortSetupViewport() {
					return style.Of(style.Margin(0), style.Padding(12, 0, 0, 0))
				}
				return style.Of(style.Margin(6, 0, 0, 0), style.Padding(18, 0, 0, 0))
			}),
			style.Align(style.Center), style.Gap(12),
		).Children(func() {
			ui.Row().Style(style.Grow(1), style.Basis(0), style.Justify(style.Start), style.Align(style.Center), style.Gap(6)).Children(renderLeft)

			a.upgradeFooterStepDots()

			ui.Row().Style(style.Grow(1), style.Basis(0), style.Justify(style.End), style.Align(style.Center)).Children(func() {
				renderPrimary(22)
			})
		})
	})
}

func faststartCompareRows(paddingOnly, legacyServer bool) []upgradeCompareRow {
	rows := []upgradeCompareRow{
		{
			Badge:   locales.UpgradeFaststartDetailOldBadge(),
			Tag:     locales.UpgradeFaststartOldTag(),
			TagTone: "muted",
			Caption: locales.UpgradeFaststartCompareOldCaption(),
			Segments: []upgradeCompareSegment{
				{Label: "ftyp", Weight: 0.7, Tone: "neutral"},
				{Label: locales.UpgradeFaststartDetailSegMdat(), Weight: 3.3, Tone: "muted"},
				{Label: locales.UpgradeFaststartDetailSegMoov(), Weight: 1.3, Tone: "neutral"},
			},
		},
		{
			Badge:   locales.UpgradeFaststartDetailNewBadge(),
			Tag:     locales.UpgradeFaststartNewTag(),
			TagTone: "ok",
			Caption: locales.UpgradeFaststartCompareNewCaption(),
			Segments: []upgradeCompareSegment{
				{Label: "ftyp", Weight: 0.7, Tone: "neutral"},
				{Label: locales.UpgradeTagNewMoov(), Weight: 2.05, Tone: "accent"},
				{Label: locales.UpgradeFaststartDetailSegMdat(), Weight: 2.55, Tone: "muted"},
			},
		},
	}
	if paddingOnly || legacyServer {
		oldHead := upgradeCompareRow{
			Badge: locales.UpgradeTagOldBadge(), Tag: locales.UpgradeTagOldTag(), TagTone: "muted",
			Caption: locales.UpgradeTagOldCaption(),
			Segments: []upgradeCompareSegment{
				{Label: "ftyp", Weight: 0.7, Tone: "neutral"},
				{Label: locales.UpgradeFaststartDetailSegMoov(), Weight: 1.3, Tone: "neutral"},
				{Label: "free", Weight: 0.75, Tone: "neutral"},
				{Label: locales.UpgradeFaststartDetailSegMdat(), Weight: 2.55, Tone: "muted"},
			},
		}
		if legacyServer {
			rows[1].Segments = oldHead.Segments
			rows[1].Caption = locales.UpgradeLegacyFaststartSub()
		} else {
			rows[0] = oldHead
			rows[1].Tag, rows[1].Caption = locales.UpgradeTagNewTag(), locales.UpgradeTagNewCaption()
		}
	}
	return rows
}

func FaststartEffectFacts() []upgradeAiryFact {
	return []upgradeAiryFact{
		{
			Icon:  uitheme.IcCheck,
			Title: locales.UpgradeFaststartFactLosslessTitle(),
			Body:  locales.UpgradeFaststartFactLosslessBody(),
			Tone:  "ok",
		},
		{
			Icon:  uitheme.IcWarn,
			Title: locales.UpgradeFaststartFactHashTitle(),
			Body:  locales.UpgradeFaststartFactHashBody(),
			Tone:  "warn",
		},
		{
			Icon:  uitheme.IcClock,
			Title: locales.UpgradeFaststartFactMtimeTitle(),
			Body:  locales.UpgradeFaststartFactMtimeBody(),
			Tone:  "accent",
		},
		{
			Icon:  uitheme.IcDisk,
			Title: locales.UpgradeFaststartFactSafetyTitle(),
			Body:  locales.UpgradeFaststartFactSafetyBody(),
			Tone:  "ok",
		},
	}
}

func LegacyOverviewFacts() []upgradeAiryFact {
	return []upgradeAiryFact{
		{
			Icon:  uitheme.IcCheck,
			Title: locales.SetupUpgradeFactKeepTitle(),
			Body:  locales.SetupUpgradeFactKeepBody(),
			Tone:  "ok",
		},
		{
			Icon:  uitheme.IcPerson,
			Title: locales.SetupUpgradeFactReloginTitle(),
			Body:  locales.SetupUpgradeFactReloginBody(),
			Tone:  "warn",
		},
	}
}

func alacToFLACCompareRows() []upgradeCompareRow {
	return []upgradeCompareRow{
		{
			Badge:   locales.UpgradeFLACOldBadge(),
			Tag:     locales.UpgradeFLACOldTag(),
			TagTone: "muted",
			Segments: []upgradeCompareSegment{
				{Label: "ftyp", Weight: 0.7, Tone: "neutral"},
				{Label: "moov", Weight: 1.1, Tone: "neutral"},
				{Label: "mdat (ALAC)", Weight: 3.5, Tone: "muted"},
			},
		},
		{
			Badge:   locales.UpgradeFLACNewBadge(),
			Tag:     locales.UpgradeFLACNewTag(),
			TagTone: "ok",
			Caption: locales.UpgradeFLACCompareNewCaption(),
			Segments: []upgradeCompareSegment{
				{Label: "fLaC", Weight: 0.65, Tone: "neutral"},
				{Label: "VORBIS", Weight: 0.95, Tone: "accent"},
				{Label: "PIC", Weight: 0.6, Tone: "accent"},
				{Label: "PAD", Weight: 0.6, Tone: "ok"},
				{Label: locales.UpgradeFLACDetailSegFrames(), Weight: 2.5, Tone: "muted"},
			},
		},
	}
}

func AlacToFLACEffectFacts() []upgradeAiryFact {
	return []upgradeAiryFact{
		{
			Icon:  uitheme.IcCheck,
			Title: locales.UpgradeFLACFactLosslessTitle(),
			Body:  locales.UpgradeFLACFactLosslessBody(),
			Tone:  "ok",
		},
		{
			Icon:  uitheme.IcNote,
			Title: locales.UpgradeFLACFactLossyTitle(),
			Body:  locales.UpgradeFLACFactLossyBody(),
			Tone:  "accent",
		},
		{
			Icon:  uitheme.IcWarn,
			Title: locales.UpgradeFLACFactCoverTitle(),
			Body:  locales.UpgradeFLACFactCoverBody(),
			Tone:  "warn",
		},
		{
			Icon:  uitheme.IcDisk,
			Title: locales.UpgradeFLACFactSafetyTitle(),
			Body:  locales.UpgradeFLACFactSafetyBody(),
			Tone:  "ok",
		},
	}
}

func alacRepairCompareRows() []upgradeCompareRow {
	return []upgradeCompareRow{
		{
			Badge:   locales.UpgradeALACRepairOldBadge(),
			Tag:     locales.UpgradeALACRepairOldTag(),
			TagTone: "muted",
			Segments: []upgradeCompareSegment{
				{Label: locales.UpgradeALACRepairSegBroken(), Weight: 1.4, Tone: "neutral"},
				{Label: "mdat (ALAC)", Weight: 2.7, Tone: "muted"},
				{Label: locales.UpgradeALACRepairSegTail(), Weight: 1.2, Tone: "neutral"},
			},
		},
		{
			Badge:   locales.UpgradeALACRepairNewBadge(),
			Tag:     locales.UpgradeALACRepairNewTag(),
			TagTone: "ok",
			Caption: locales.UpgradeALACRepairCompareCaption(),
			Segments: []upgradeCompareSegment{
				{Label: locales.UpgradeALACRepairSegClean(), Weight: 1.4, Tone: "ok"},
				{Label: "mdat (ALAC)", Weight: 2.7, Tone: "muted"},
				{Label: locales.UpgradeALACRepairSegVerified(), Weight: 1.2, Tone: "accent"},
			},
		},
	}
}

func AlacRepairEffectFacts() []upgradeAiryFact {
	return []upgradeAiryFact{
		{
			Icon:  uitheme.IcShield,
			Title: locales.UpgradeALACRepairFactVerifyTitle(),
			Body:  locales.UpgradeALACRepairFactVerifyBody(),
			Tone:  "ok",
		},
		{
			Icon:  uitheme.IcCheck,
			Title: locales.UpgradeALACRepairFactInPlaceTitle(),
			Body:  locales.UpgradeALACRepairFactInPlaceBody(),
			Tone:  "accent",
		},
		{
			Icon:  uitheme.IcFolder,
			Title: locales.UpgradeALACRepairFactScopeTitle(),
			Body:  locales.UpgradeALACRepairFactScopeBody(),
			Tone:  "accent",
		},
		{
			Icon:  uitheme.IcDisk,
			Title: locales.UpgradeALACRepairFactSafetyTitle(),
			Body:  locales.UpgradeALACRepairFactSafetyBody(),
			Tone:  "ok",
		},
	}
}

func WelcomeHighlightFacts() []upgradeAiryFact {
	return []upgradeAiryFact{
		{
			Icon:  uitheme.IcUpload,
			Title: locales.UpgradeWelcomeFactCloudTitle(),
			Body:  locales.UpgradeWelcomeFactCloudBody(),
			Tone:  "accent",
		},
		{
			Icon:  uitheme.IcRecognize,
			Title: locales.UpgradeWelcomeFactRecognizeTitle(),
			Body:  locales.UpgradeWelcomeFactRecognizeBody(),
			Tone:  "ok",
		},
		{
			Icon:  uitheme.IcShield,
			Title: locales.UpgradeWelcomeFactALACRepairTitle(),
			Body:  locales.UpgradeWelcomeFactALACRepairBody(),
			Tone:  "accent",
		},
		{
			Icon:  uitheme.IcLink,
			Title: locales.UpgradeWelcomeFactPersonalShareTitle(),
			Body:  locales.UpgradeWelcomeFactPersonalShareBody(),
			Tone:  "ok",
		},
	}
}

// upgradeWelcomeALACFlowDiagram renders a single-row 3-node editorial flow
// showing the v2 zero-trust challenge-response roundtrip without outer boxes.
func upgradeWelcomeALACFlowDiagram() {
	ui.Row().Key("welcome-alac-flow-diagram").Style(
		style.Width(style.Fill), style.Align(style.Center),
		style.Dynamic(func() style.Attr {
			if uikit.LayoutModeFor(ui.Current().Size().Get().Width) == uikit.LayoutPhone {
				return style.Of(style.Wrap(true), style.GapX(4), style.GapY(8))
			}
			return style.Gap(6)
		}),
	).Children(func() {
		upgradeFlowNode(
			func() { upgradeMiniAppMark(false) },
			locales.UpgradeWelcomeALACFlowSend(),
			uitheme.AdaptiveInk.AccentSoft, uitheme.AdaptiveInk.Accent, style.Color{}, false,
		)
		upgradeFlowConnector(true)
		upgradeFlowNode(
			func() { ui.Icon(uitheme.IcServer).Style(style.FontSize(13), style.TextColor(uitheme.AdaptiveInk.Fg)) },
			locales.UpgradeWelcomeALACFlowReply(),
			uitheme.AdaptiveInk.Wash, uitheme.AdaptiveInk.Fg, style.Color{}, false,
		)
		upgradeFlowConnector(true)
		upgradeFlowNode(
			func() { ui.Icon(uitheme.IcShield).Style(style.FontSize(13), style.TextColor(uitheme.AdaptiveInk.OK)) },
			locales.UpgradeWelcomeALACFlowVerify(),
			uitheme.AdaptiveInk.OKSoft, uitheme.AdaptiveInk.OK, style.Color{}, false,
		)
	})
}

func WelcomeALACPrincipleFacts() []upgradeAiryFact {
	return []upgradeAiryFact{
		{
			Icon:  uitheme.IcBolt,
			Title: locales.UpgradeWelcomeALACHowChallengeTitle(),
			Body:  locales.UpgradeWelcomeALACHowChallengeBody(),
			Tone:  "accent",
		},
		{
			Icon:  uitheme.IcShield,
			Title: locales.UpgradeWelcomeALACHowVerifyTitle(),
			Body:  locales.UpgradeWelcomeALACHowVerifyBody(),
			Tone:  "ok",
		},
	}
}

func WelcomeALACLimitFacts() []upgradeAiryFact {
	return []upgradeAiryFact{
		{
			Icon:  uitheme.IcWarn,
			Title: locales.UpgradeWelcomeALACLimitScopeTitle(),
			Body:  locales.UpgradeWelcomeALACLimitScopeBody(),
			Tone:  "warn",
		},
		{
			Icon:  uitheme.IcServer,
			Title: locales.UpgradeWelcomeALACLimitFallbackTitle(),
			Body:  locales.UpgradeWelcomeALACLimitFallbackBody(),
			Tone:  "muted",
		},
	}
}

func WasmWelcomeHighlightFacts() []upgradeAiryFact {
	return []upgradeAiryFact{
		{
			Icon:  uitheme.IcBolt,
			Title: locales.WasmWelcomeFactMotionTitle(),
			Body:  locales.WasmWelcomeFactMotionBody(),
			Tone:  "accent",
		},
		{
			Icon:  uitheme.IcLaptop,
			Title: locales.WasmWelcomeFactDesktopTitle(),
			Body:  locales.WasmWelcomeFactDesktopBody(),
			Tone:  "ok",
		},
		{
			Icon:  uitheme.IcWarn,
			Title: locales.WasmWelcomeFactSizeTitle(),
			Body:  locales.WasmWelcomeFactSizeBody(),
			Tone:  "warn",
		},
		{
			Icon:  uitheme.IcSync,
			Title: locales.WasmWelcomeFactSwitchTitle(),
			Body:  locales.WasmWelcomeFactSwitchBody(),
			Tone:  "muted",
		},
	}
}
