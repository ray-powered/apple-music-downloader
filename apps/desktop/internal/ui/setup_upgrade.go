package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/shareext"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/buildinfo"
	"amdl/internal/client"
	"amdl/internal/format"
)

// upgradeDisplayVersion extracts "major.minor" (e.g. "2.5") from clean release
// or prerelease tags (v2.5.0, v2.5.0-rc.1) and returns "" for untagged dev or
// git-describe snapshots so upgrade titles never print a stale minor version.
func upgradeDisplayVersion(raw string) string {
	return mode.ReleaseMinor(raw)
}

func (a *App) currentReleaseVersion() string {
	if v := strings.TrimSpace(a.AppVersion); v != "" {
		return v
	}
	if a.Updater != nil && strings.TrimSpace(a.Updater.Current) != "" {
		return a.Updater.Current
	}
	return buildinfo.Get().Version
}

func (a *App) currentUpgradeTitle() string {
	return locales.SetupUpgradeTitle(upgradeDisplayVersion(a.currentReleaseVersion()))
}

func (a *App) supportsTagPadding() bool {
	if a.Settings.Mode != mode.Remote {
		return true
	}
	t := a.Store.Upgrades.Tool(client.UpgradeToolFaststartM4A)
	return t != nil && (t.SupportsTagPadding || t.Probe != nil && t.Probe.PaddingChecked)
}

func (a *App) alreadyOfferedFaststart() bool {
	t := a.Store.Upgrades.Tool(client.UpgradeToolFaststartM4A)
	// The 2.5 wizard did not set the dismissal when a run was sent to the
	// background. Its welcome marker is available even before the server is
	// (LastSeenVersion was introduced in 2.5, so any non-empty value means the
	// user is already on 2.5+ and should not be hijacked by the legacy wizard).
	return a.Settings.UpgradeDismissed(client.UpgradeToolFaststartM4A) ||
		a.Settings.LastSeenVersion != "" ||
		t != nil && (t.Dismissed || t.PaddingOnly() || t.LastRun != nil && t.LastRun.Migrated > 0)
}

// markReleaseWelcomeSeen persists LastSeenVersion (and clears any pending
// relaunch welcome flag) once the user completes or skips the welcome stage.
func (a *App) markReleaseWelcomeSeen() {
	if a.Demo || a.Act == nil {
		return
	}
	ver := a.currentReleaseVersion()
	next := a.Settings
	next.MarkReleaseWelcomeSeen(ver)
	if next == a.Settings {
		return
	}
	a.Settings = next
	a.Act.ApplySettings(next)
}

// markWASMWelcomeSeen records the current AMDL version in this browser's
// localStorage once the user enters AMDL from the WASM welcome screen.
func (a *App) markWASMWelcomeSeen() {
	if a.Demo || a.MarkWASMWelcomeSeen == nil {
		return
	}
	a.MarkWASMWelcomeSeen(a.currentReleaseVersion())
}

// OpenWASMConsoleWelcome opens ScreenSetup on the one-time WebAssembly
// console welcome screen for the current browser and AMDL version.
func (a *App) OpenWASMConsoleWelcome(first bool) {
	a.openUpgradeStages(nil, []upgradePipelineStage{upgradeStageWASMWelcome}, first)
}

// OpenUpgradeToolGuide opens ScreenSetup on a specific backend migration tool
// (e.g. client.UpgradeToolFaststartM4A, client.UpgradeToolALACToFLAC, or
// client.UpgradeToolALACRepair).
func (a *App) OpenUpgradeToolGuide(toolID string, first bool) {
	stage := upgradePipelineStage(toolID)
	if stage != upgradeStageFaststart && stage != upgradeStageALACToFLAC && stage != upgradeStageALACRepair {
		stage = upgradeStageFaststart
	}
	a.openUpgradeStages(nil, []upgradePipelineStage{stage}, first)
}

// OpenReleaseUpgrade opens ScreenSetup on a unified post-update pipeline in
// priority order: blocking legacy wrapper cleanup first, then recommended
// Faststart M4A migration, finishing with the concise release highlights page
// (which links to opt-in tools like ALAC-to-FLAC without auto-expanding them).
func (a *App) OpenReleaseUpgrade(includeWelcome bool, legacy *mode.LegacyWrapper, includeFaststart bool, first bool) {
	var stages []upgradePipelineStage
	if legacy != nil && legacy.HasAnything() {
		stages = append(stages, upgradeStageLegacy)
	}
	if includeFaststart && !(includeWelcome && a.alreadyOfferedFaststart()) {
		stages = append(stages, upgradeStageFaststart)
	}
	if includeWelcome {
		stages = append(stages, upgradeStageWelcome, upgradeStageALACInfo, upgradeStageChanges)
	}
	a.openUpgradeStages(legacy, stages, first)
	if includeWelcome {
		a.su.upgradeWelcomeFlow = true
		a.Sync()
	}
}

// OpenReleaseWelcome opens ScreenSetup on the post-update release pipeline,
// putting recommended Faststart migration ahead of the highlights summary.
func (a *App) OpenReleaseWelcome(includeFaststart bool, first bool) {
	a.OpenReleaseUpgrade(true, nil, includeFaststart, first)
}

// OpenUpgradePipeline opens ScreenSetup on one unified multi-version upgrade
// pipeline (for example [LegacyWrapper, FaststartM4A] when upgrading across
// v2.3 -> v2.5+). Stages advance linearly without resetting step progress.
func (a *App) OpenUpgradePipeline(legacy *mode.LegacyWrapper, includeFaststart bool, first bool) {
	a.OpenReleaseUpgrade(false, legacy, includeFaststart, first)
}

func (a *App) openUpgradeStages(legacy *mode.LegacyWrapper, stages []upgradePipelineStage, first bool) {
	if len(stages) == 0 {
		a.OpenSetup(mode.Standalone)
		return
	}
	back := a.Screen
	if back == ScreenSetup || back == ScreenAlbum {
		back = ScreenHome
	}
	scope := client.UpgradeScopeDB
	upgradeDir := ""
	preserveMtime := true
	coverMode := client.UpgradeCoverModeAllJPEG
	step := 0
	hasTools := false
	for _, st := range stages {
		if st == upgradeStageFaststart || st == upgradeStageALACToFLAC || st == upgradeStageALACRepair {
			hasTools = true
		}
	}
	if stages[0] == upgradeStageFaststart || stages[0] == upgradeStageALACToFLAC || stages[0] == upgradeStageALACRepair {
		if tool := a.Store.Upgrades.Tool(string(stages[0])); tool != nil {
			if tool.Options.Scope == client.UpgradeScopeDir {
				scope = client.UpgradeScopeDir
			}
			upgradeDir = tool.Options.Dir
			if tool.Options.PreserveModTime != nil {
				preserveMtime = *tool.Options.PreserveModTime
			}
			if tool.Options.CoverMode != "" {
				coverMode = tool.Options.CoverMode
			}
			if tool.State == client.UpgradeStateFailed || tool.State == client.UpgradeStateCancelled {
				step = stages[0].stepCount() - 1
			}
		}
	}
	modeKind := a.Settings.Mode
	if legacy != nil && legacy.HasAnything() {
		modeKind = mode.Standalone
	}
	f := &a.su
	*f = setupForm{
		first:            first,
		back:             back,
		mode:             modeKind,
		serverAddr:       a.Settings.RemoteURL,
		rwSeq:            f.rwSeq + 1,
		upgrade:          legacy,
		upgradeStages:    stages,
		upgradeStageIdx:  0,
		upgradeSession:   f.upgradeSession + 1,
		upgradeTools:     hasTools,
		upgradeStep:      step,
		upgradeScope:     scope,
		upgradeDir:       upgradeDir,
		upgradeMtime:     preserveMtime,
		upgradeCoverMode: coverMode,
	}
	if legacy != nil && legacy.HasAnything() && a.Setup != nil {
		a.Setup.ForgetServer()
	}
	f.ensureSignals()
	f.syncSignals()
	a.Store.CloseDetail()
	a.setScreen(ScreenSetup)
	a.Sync()
	if hasTools && !a.Store.Upgrades.Loaded && !a.Store.Upgrades.Loading {
		a.Store.LoadUpgrades(nil)
	}
	// If the user opened an opt-in tool (like alac-to-flac-v1 or alac-remote-repair-v1)
	// that has never been scanned yet and is idle, kick off a fast read-only scan immediately.
	if stages[0] == upgradeStageALACToFLAC || stages[0] == upgradeStageALACRepair || (stages[0] == upgradeStageFaststart && !first) {
		if tool := a.Store.Upgrades.Tool(string(stages[0])); tool != nil && tool.State == client.UpgradeStateIdle && tool.Probe == nil && !a.Store.Upgrades.HasActive() {
			a.Store.ScanUpgrade(tool.ID, a.currentUpgradeOptionsFor(tool.ID))
		}
	}
}

// OpenUpgrade opens ScreenSetup on the legacy wrapper cleanup stage.
func (a *App) OpenUpgrade(legacy *mode.LegacyWrapper) {
	a.OpenUpgradePipeline(legacy, false, true)
}

// OpenUpgradeGuide opens ScreenSetup on the Faststart migration stage.
func (a *App) OpenUpgradeGuide(first bool) {
	a.OpenUpgradePipeline(nil, true, first)
}

func isWelcomePipelineStage(stage upgradePipelineStage) bool {
	return stage == upgradeStageWelcome || stage == upgradeStageALACInfo || stage == upgradeStageChanges
}

// shortSetupViewport reports whether the window is a compact short desktop/tablet
// height (<640 DIP, e.g. 1280x560) where the upgrade wizard pins its footer and
// tightens vertical spacing.
func (a *App) shortSetupViewport() bool {
	h := a.winHeight()
	return !a.isPhone() && h > 0 && h < 640
}

// setupUpgradePipeline renders the unified multi-version upgrade pipeline:
// spacious unboxed stage content + balanced macOS footer with centered dots.
func (a *App) setupUpgradePipeline() {
	a.setupUpgradePipelineBody()
	a.setupUpgradePipelineFooter()
}

func (a *App) upgradePipelineStageKey() upgradePipelineStage {
	_ = a.sig.revSetup.Get()
	st := a.currentUpgradeStage()
	if isWelcomePipelineStage(st) {
		return upgradeStageWelcome
	}
	return st
}

func (a *App) setupUpgradePipelineBody() {
	a.su.ensureSignals()
	ui.DynamicOn(a.upgradePipelineStageKey, func(stage upgradePipelineStage) {
		switch stage {
		case upgradeStageWelcome:
			a.setupWelcomePipelineBody()
		case upgradeStageWASMWelcome:
			a.setupWASMWelcomePipelineBody()
		case upgradeStageLegacy:
			a.setupLegacyPipelineBody()
		case upgradeStageFaststart:
			a.setupToolPipelineBody(client.UpgradeToolFaststartM4A)
		case upgradeStageALACToFLAC:
			a.setupToolPipelineBody(client.UpgradeToolALACToFLAC)
		case upgradeStageALACRepair:
			a.setupToolPipelineBody(client.UpgradeToolALACRepair)
		}
	})
}

func (a *App) setupUpgradePipelineFooter() {
	a.su.ensureSignals()
	ui.DynamicOn(a.upgradePipelineStageKey, func(stage upgradePipelineStage) {
		switch stage {
		case upgradeStageWelcome:
			a.setupWelcomePipelineFooter()
		case upgradeStageWASMWelcome:
			a.setupWASMWelcomePipelineFooter()
		case upgradeStageLegacy:
			a.setupLegacyPipelineFooter()
		case upgradeStageFaststart:
			a.setupToolPipelineFooter(client.UpgradeToolFaststartM4A)
		case upgradeStageALACToFLAC:
			a.setupToolPipelineFooter(client.UpgradeToolALACToFLAC)
		case upgradeStageALACRepair:
			a.setupToolPipelineFooter(client.UpgradeToolALACRepair)
		}
	})
}

// welcomeStageBodyHeight locks the body slot height across all release
// welcome steps so the footer (divider, step dots, Back / Continue / Open AMDL)
// never shifts vertically between steps while staying scroll-free at 560px min
// window height.
const welcomeStageBodyHeight float32 = 376

func (a *App) finishWelcomeToSettings(section string) {
	a.markReleaseWelcomeSeen()
	a.su.upgrade = nil
	a.su.upgradeStages = nil
	a.su.upgradeStageIdx = 0
	a.su.upgradeWelcomeFlow = false
	a.su.upgradeTools = false
	a.su.upgradeStep = 0
	a.su.first = false
	a.goSettingsAllowed(section)
}

func (a *App) welcomeOpenQualitySettingsButton(key string) {
	button(buttonPlain, locales.UpgradeWelcomeOpenQualitySettings(), icShield).Key(key).Style(
		style.Height(26), style.Padding(0, 10), style.NoShrink(true),
	).OnClick(func() {
		a.finishWelcomeToSettings("quality")
	})
}

func (a *App) setupWelcomePipelineBody() {
	f := &a.su
	f.ensureSignals()

	readShareExt := func() shareext.Status {
		if a.Act == nil {
			return shareext.Status{State: shareext.StateUnavailable}
		}
		return a.Act.ShareExtensionStatus()
	}
	shareExtOn := ui.NewSignal(readShareExt().Enabled())
	shareExtErr := ui.NewSignal("")
	var shareExtBusy bool
	ui.WatchFunc(func() bool {
		_ = a.sig.revSettingsForm.Get()
		_ = a.sig.appRuntime.Get()
		return readShareExt().Enabled()
	}, func(on, _ bool) {
		if !shareExtBusy {
			shareExtOn.Set(on)
		}
	}, nil)

	type welcomeKey struct {
		stage    upgradePipelineStage
		idx      int
		step     int
		shareExt bool
	}
	ui.Box().Style(
		style.Width(style.Fill),
		style.Dynamic(func() style.Attr {
			if a.isPhone() || a.shortSetupViewport() {
				return style.MinHeight(0)
			}
			return style.Height(welcomeStageBodyHeight)
		}),
		style.Justify(style.Center),
	).Children(func() {
		ui.DynamicOn(func() welcomeKey {
			_ = a.sig.revSetup.Get()
			_ = a.sig.revServer.Get()
			_ = a.sig.appRuntime.Get()
			return welcomeKey{a.currentUpgradeStage(), f.upgradeStageIdx, f.upgradeStep, readShareExt().Available()}
		}, func(key welcomeKey) {
			kicker := a.upgradeStageKicker()
			if key.stage == upgradeStageWelcome {
				ui.Column().Key("welcome-highlights-stage").Style(style.Width(style.Fill), style.Gap(16)).Children(func() {
					title := a.currentUpgradeTitle()
					if key.idx > 0 {
						title = locales.UpgradeWelcomeMoreTitle(upgradeDisplayVersion(a.currentReleaseVersion()))
					}
					upgradePipelineHeader(key.idx == 0, kicker, title, "")
					upgradeAiryFactListCompact(welcomeHighlightFacts(), 14, 0)
				})
				return
			}

			if key.stage == upgradeStageALACInfo {
				ui.Column().Key("welcome-alac-info-stage").Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
					upgradePipelineHeader(false, kicker, locales.UpgradeWelcomeALACPageTitle(), "")
					upgradeWelcomeALACFlowDiagram()
					upgradeAiryFactListCompact(welcomeALACPrincipleFacts(), 10, 0)
					ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(adaptiveInk.Line))
					upgradeAiryFactListCompact(welcomeALACLimitFacts(), 10, 0)
				})
				return
			}

			ui.Column().Key("welcome-changes-stage").Style(style.Width(style.Fill), style.Gap(14)).Children(func() {
				upgradePipelineHeader(false, kicker, locales.UpgradeWelcomeChangesTitle(), "")

				// 1. Optional remote v2 lossless ALAC repair quick link
				ui.Row().Style(style.Width(style.Fill), style.Gap(16), style.Align(style.Start)).Children(func() {
					uikit.IconWell(34, adaptiveInk.AccentSoft, style.Margin(3, 0, 0, 0)).Children(func() {
						ui.Icon(icShield).Style(style.FontSize(16), style.TextColor(adaptiveInk.Accent))
					})
					ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center)).Children(func() {
							ui.Text(locales.UpgradeWelcomeALACRepairTitle()).Style(
								style.FontSize(14), style.FontWeight(600), style.TextColor(adaptiveInk.Fg),
								style.Grow(1), style.Shrink(1), style.MinWidth(0),
							)
							a.welcomeOpenQualitySettingsButton("welcome-open-quality-settings-btn")
						})
						ui.Text(locales.UpgradeWelcomeALACRepairBody()).Style(style.FontSize(13), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.55))
					})
				})

				// 2. macOS-only Share Extension quick toggle (hidden on Linux/Windows/Wasm)
				if key.shareExt {
					ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(adaptiveInk.Line))
					ui.Row().Style(style.Width(style.Fill), style.Gap(16), style.Align(style.Start)).Children(func() {
						uikit.IconWellFn(34, func() style.Color {
							if shareExtOn.Get() {
								return adaptiveInk.OKSoft
							}
							return adaptiveInk.Wash
						}, style.Margin(1, 0, 0, 0)).Children(func() {
							ui.Icon(icLink).Style(style.FontSize(16), style.TextColor(func() style.Color {
								if shareExtOn.Get() {
									return adaptiveInk.OK
								}
								return adaptiveInk.Muted
							}))
						})
						ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
							ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center)).Children(func() {
								ui.Text(locales.SettingsShareExtTitle()).Style(
									style.FontSize(14), style.FontWeight(600), style.TextColor(adaptiveInk.Fg),
									style.Grow(1), style.Shrink(1), style.MinWidth(0),
								)
								uikit.Toggle("welcome-share-extension", shareExtOn, locales.SettingsShareExtTitle()).
									Style(style.NoShrink(true)).
									OnChange(func() {
										if a.Act == nil || shareExtBusy {
											shareExtOn.Set(readShareExt().Enabled())
											return
										}
										want := shareExtOn.Peek()
										shareExtBusy = true
										shareExtErr.Set("")
										a.Act.SetShareExtensionEnabled(want, func(next shareext.Status, errMsg string) {
											shareExtBusy = false
											if errMsg != "" {
												shareExtErr.Set(errMsg)
												shareExtOn.Set(readShareExt().Enabled())
											} else {
												shareExtErr.Set("")
												shareExtOn.Set(next.Enabled())
											}
											a.Sync()
										})
									})
							})
							ui.Text(locales.UpgradeWelcomeShareExtBody()).Style(style.FontSize(13), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.55))
							ui.Show(func() bool { return shareExtErr.Get() != "" }, func() {
								ui.Row().Style(style.Padding(2, 0, 0, 0)).Children(func() {
									ui.Text(func() string { return shareExtErr.Get() }).Style(
										style.FontSize(11.5), style.TextColor(adaptiveInk.Bad), style.LineHeight(1.4),
										style.SingleLine(true), style.Ellipsis("…"),
									)
								})
							})
						})
					})
				}

				ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(adaptiveInk.Line))

				// 3. Automatic SQLite v22 upgrade & remote backend rate-limit note
				upgradeAiryFactListCompact([]upgradeAiryFact{
					{
						Icon:  icDisk,
						Title: locales.UpgradeWelcomeDBTitle(),
						Body:  locales.UpgradeWelcomeDBBody(),
						Tone:  "ok",
					},
				}, 12, 0)
			})
		})
	})

}

func (a *App) setupWelcomePipelineFooter() {
	f := &a.su
	f.ensureSignals()
	type footerKey struct {
		stage   upgradePipelineStage
		step    int
		hasMore bool
		canBack bool
	}
	ui.DynamicOn(func() footerKey {
		_ = a.sig.revSetup.Get()
		canBack := f.upgradeStep > 0 || (f.upgradeStageIdx > 0 && (f.upgradeStages[f.upgradeStageIdx-1] != upgradeStageLegacy || f.upgrade != nil))
		return footerKey{a.currentUpgradeStage(), f.upgradeStep, f.upgradeStageIdx+1 < len(f.upgradeStages), canBack}
	}, func(fk footerKey) {
		switch fk.stage {
		case upgradeStageWelcome, upgradeStageALACInfo:
			a.upgradePipelineFooter(
				fk.canBack, false, func() { a.stepUpgradePipelineBack() },
				"", false, nil,
				locales.UpgradeStepNext(), false, func() {
					a.advanceUpgradeStage()
				},
				locales.UpgradeStepNext(), locales.UpgradeEnterAMDLAction(),
			)
		default:
			a.upgradePipelineFooter(
				fk.canBack, false, func() { a.stepUpgradePipelineBack() },
				"", false, nil,
				locales.UpgradeEnterAMDLAction(), false, func() {
					a.markReleaseWelcomeSeen()
					a.advanceUpgradeStage()
				},
				locales.UpgradeStepNext(), locales.UpgradeEnterAMDLAction(),
			)
		}
	})
}

func (a *App) setupWASMWelcomePipelineBody() {
	ui.Column().Key("wasm-welcome-stage").Style(style.Width(style.Fill), style.Gap(18)).Children(func() {
		upgradePipelineHeader(true, locales.WasmWelcomeEyebrow(), locales.WasmWelcomeTitle(), "")
		upgradeAiryFactListCompact(wasmWelcomeHighlightFacts(), 16, 2)
	})
}

func (a *App) setupWASMWelcomePipelineFooter() {
	skipLabel := ""
	var onSkip func()
	if a.SwitchToClassicConsole != nil {
		skipLabel = locales.ActionSwitchClassicConsole()
		onSkip = func() {
			a.SwitchToClassicConsole()
		}
	}
	a.upgradePipelineFooter(
		false, false, nil,
		skipLabel, false, onSkip,
		locales.UpgradeEnterAMDLAction(), false, func() {
			a.markWASMWelcomeSeen()
			a.advanceUpgradeStage()
		},
		locales.UpgradeEnterAMDLAction(),
	)
}

func (a *App) setupLegacyPipelineBody() {
	f := &a.su
	legacy := f.upgrade
	if legacy == nil {
		return
	}

	type legacyBodyKey struct {
		step    int
		compact bool
	}
	ui.DynamicOn(func() legacyBodyKey {
		_ = a.sig.revSetup.Get()
		return legacyBodyKey{step: f.upgradeStep, compact: a.shortSetupViewport()}
	}, func(lk legacyBodyKey) {
		step := lk.step
		gap := float32(24)
		if lk.compact {
			gap = 14
		}
		ui.Column().Key(fmt.Sprintf("legacy-stage-%d", step)).Style(style.Width(style.Fill), style.Gap(gap)).Children(func() {
			kicker := a.upgradeStageKicker()
			if step == 0 {
				title := a.currentUpgradeTitle()
				if f.upgradeStageIdx > 0 {
					title = locales.UpgradeStageLegacyLabel()
				}
				upgradePipelineHeader(f.upgradeStageIdx == 0, kicker, title, locales.SetupUpgradeStepOverviewSub())
				upgradeAiryArchCompare()
				upgradeAiryFactList(legacyOverviewFacts())
				return
			}
			upgradePipelineHeader(false, kicker, locales.SetupUpgradeStepConfirmTitle(), locales.SetupUpgradeStepConfirmSub())
			var detected []upgradeAiryFact
			if legacy.WrapperAddress != "" {
				detected = append(detected, upgradeAiryFact{
					Icon: icServer, Title: locales.SetupUpgradeWrapperAddrTitle(),
					Body: legacy.WrapperAddress, Tone: "warn",
				})
			}
			if len(legacy.Accounts) > 0 {
				detected = append(detected, upgradeAiryFact{
					Icon: icPerson, Title: locales.SetupUpgradeAccountsTitle(),
					Body: legacyAccountsSummary(legacy.Accounts), Tone: "warn",
				})
			}
			if legacy.HasWrapperDir {
				detected = append(detected, upgradeAiryFact{
					Icon: icDisk, Title: locales.SetupUpgradeWrapperDirTitle(),
					Body: locales.SetupUpgradeWrapperDirSub(), Tone: "muted",
				})
			}
			upgradeAiryFactList(detected)
		})
	})

	ui.Show(func() bool {
		_ = a.sig.revSetup.Get()
		return f.upgradeErr != ""
	}, func() {
		ui.Text(func() string {
			_ = a.sig.revSetup.Get()
			return f.upgradeErr
		}).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Bad), style.LineHeight(1.45))
	})

}

func (a *App) setupLegacyPipelineFooter() {
	f := &a.su
	if f.upgrade == nil {
		return
	}
	type legacyNavKey struct {
		step    int
		busy    bool
		hasMore bool
	}
	ui.DynamicOn(func() legacyNavKey {
		_ = a.sig.revSetup.Get()
		return legacyNavKey{
			step:    f.upgradeStep,
			busy:    f.upgradeBusy,
			hasMore: f.upgradeStageIdx+1 < len(f.upgradeStages),
		}
	}, func(nk legacyNavKey) {
		skipLbl := locales.SetupUpgradeKeepLink()
		if nk.hasMore {
			skipLbl = locales.UpgradeStepSkipStage()
		}
		onSkip := func() {
			if f.upgradeBusy {
				return
			}
			a.Act.SkipLegacyWrapper()
			f.upgradeErr = ""
			if f.upgradeStageIdx+1 < len(f.upgradeStages) {
				a.advanceUpgradeStage()
				return
			}
			f.upgrade = nil
			f.upgradeStages = nil
			f.upgradeSession++
			a.leaveSetup(ScreenHome)
		}
		if nk.step == 0 {
			canBack := f.upgradeStageIdx > 0
			a.upgradePipelineFooter(
				canBack, nk.busy, func() { a.stepUpgradePipelineBack() },
				skipLbl, nk.busy, onSkip,
				locales.UpgradeStepNext(), false, func() {
					f.upgradeStep = 1
					a.Sync()
				},
			)
			return
		}
		label := locales.SetupUpgradeClearAction()
		if nk.busy {
			label = locales.SetupUpgradeClearing()
		}
		a.upgradePipelineFooter(
			true, nk.busy, func() {
				if f.upgradeBusy {
					return
				}
				a.stepUpgradePipelineBack()
			},
			skipLbl, nk.busy, onSkip,
			label, nk.busy, func() {
				a.triggerLegacyWrapperCleanup()
			},
		)
	})
}

func (a *App) triggerLegacyWrapperCleanup() {
	f := &a.su
	legacy := f.upgrade
	if legacy == nil || f.upgradeBusy {
		return
	}
	f.upgradeBusy = true
	f.upgradeErr = ""
	prefill := strings.TrimSpace(legacy.PrefillEmail)
	a.Sync()
	a.Act.ClearLegacyWrapper(func(errMsg string) {
		f.upgradeBusy = false
		if errMsg != "" {
			f.upgradeErr = errMsg
			a.Sync()
			return
		}
		f.upgrade = nil
		f.upgradeErr = ""
		// In a multi-stage demo pipeline, advance directly to the next stage
		// inside the same pipeline so progress never resets.
		if a.Demo && f.upgradeStageIdx+1 < len(f.upgradeStages) {
			a.advanceUpgradeStage()
			return
		}
		f.upgradeStages = nil
		f.upgradeTools = false
		f.upgradeStep = 0
		f.first = true
		f.mode = mode.Standalone
		if prefill != "" {
			f.login.user = prefill
			f.login.pass = ""
			f.login.code = ""
			f.login.syncSignals()
		}
		a.Sync()
	})
}

func (a *App) upgradeTool(id string) *client.UpgradeTool {
	if a.Store == nil {
		return nil
	}
	if id != "" {
		if t := a.Store.Upgrades.Tool(id); t != nil {
			return t
		}
	}
	if id == client.UpgradeToolFaststartM4A && len(a.Store.Upgrades.Tools) > 0 {
		return &a.Store.Upgrades.Tools[0]
	}
	return nil
}

func (a *App) primaryUpgradeTool() *client.UpgradeTool {
	return a.upgradeTool(client.UpgradeToolFaststartM4A)
}

// upgradeToolState normalizes tool state for display and CTA gating when
// loading/polling upgrades fails or completes without the requested tool.
func (a *App) upgradeToolState(toolID string) (st string, stalled bool) {
	t := a.upgradeTool(toolID)
	if a.Store != nil && !a.Store.Upgrades.Loading && !a.Store.Upgrades.Busy && a.Store.Upgrades.Err != "" &&
		(t == nil || (t.State == client.UpgradeStateScanning && !a.Store.Upgrades.Polling())) {
		return client.UpgradeStateFailed, true
	}
	if t != nil {
		return t.State, false
	}
	if a.Store != nil && a.Store.Upgrades.Loaded && !a.Store.Upgrades.Loading {
		return client.UpgradeStateIdle, false
	}
	return client.UpgradeStateScanning, false
}

type setupFootItem struct {
	key     string
	label   string
	onClick func()
}

func (a *App) dismissUpgradeClient(id string) {
	if a.Demo || id == "" {
		return
	}
	if a.Settings.UpgradeDismissed(id) {
		return
	}
	s := a.Settings
	s.DismissUpgrade(id)
	a.Settings = s
	a.Act.ApplySettings(s)
}

// LeaveUpgradeGuide clears upgrade pipeline state and exits ScreenSetup.
func (a *App) LeaveUpgradeGuide() {
	a.leaveUpgradeGuide()
}

func (a *App) leaveUpgradeGuide() {
	a.su.upgrade = nil
	a.su.upgradeErr = ""
	a.su.upgradeStages = nil
	a.su.upgradeStageIdx = 0
	a.su.upgradeSession++
	a.su.upgradeWelcomeFlow = false
	a.su.upgradeTools = false
	a.su.upgradeStep = 0
	if a.su.first || a.su.back == ScreenSetup {
		if a.Demo {
			a.leaveSetup(ScreenQueue)
		} else {
			a.leaveSetup(ScreenHome)
		}
		return
	}
	a.leaveSetup(a.su.back)
}

func (a *App) setupToolPipelineBody(toolID string) {
	f := &a.su
	f.ensureSignals()
	isFLAC := toolID == client.UpgradeToolALACToFLAC
	isALACRepair := toolID == client.UpgradeToolALACRepair

	type bodyKey struct {
		toolID       string
		step         int
		locked       bool
		phase        string // "running", "done", or "wizard"
		scanning     bool   // only affects step 0 subtitle
		paddingOnly  bool
		legacyServer bool
		compact      bool
	}
	ui.DynamicOn(func() bodyKey {
		_ = a.sig.revSetup.Get()
		_ = a.sig.revServer.Get()
		st, stalled := a.upgradeToolState(toolID)
		phase := "wizard"
		if st == client.UpgradeStateRunning {
			phase = client.UpgradeStateRunning
		} else if st == client.UpgradeStateDone {
			phase = client.UpgradeStateDone
		}
		return bodyKey{
			toolID:       toolID,
			step:         f.upgradeStep,
			locked:       a.upgradeWizardLocked(),
			phase:        phase,
			paddingOnly:  a.upgradeTool(toolID).PaddingOnly(),
			legacyServer: !isFLAC && !isALACRepair && !a.supportsTagPadding(),
			scanning:     f.upgradeStep == 0 && st == client.UpgradeStateScanning && !stalled,
			compact:      a.shortSetupViewport(),
		}
	}, func(bk bodyKey) {
		kicker := a.upgradeStageKicker()
		stepGap := float32(22)
		if bk.compact {
			stepGap = 14
		}
		if bk.phase == client.UpgradeStateRunning {
			title, sub := locales.UpgradeGuideRunningTitle(), locales.UpgradeGuideRunningSubtitle()
			if isFLAC {
				title, sub = locales.UpgradeFLACRunningTitle(), locales.UpgradeFLACRunningSubtitle()
			} else if isALACRepair {
				title, sub = locales.UpgradeALACRepairRunningTitle(), locales.UpgradeALACRepairRunningSubtitle()
			}
			ui.Column().Key(toolID+"-running").Style(style.Width(style.Fill), style.Gap(stepGap)).Children(func() {
				upgradePipelineHeader(false, kicker, title, sub)
				a.setupToolLiveProgressBlock(toolID)
			})
			return
		}
		if bk.phase == client.UpgradeStateDone {
			title, sub := locales.UpgradeGuideDoneTitle(), locales.UpgradeGuideDoneSubtitle()
			if isFLAC {
				title, sub = locales.UpgradeFLACDoneTitle(), locales.UpgradeFLACDoneSubtitle()
			} else if isALACRepair {
				title, sub = locales.UpgradeALACRepairDoneTitle(), locales.UpgradeALACRepairDoneSubtitle()
			}
			ui.Column().Key(toolID+"-done").Style(style.Width(style.Fill), style.Gap(stepGap)).Children(func() {
				upgradePipelineHeader(false, kicker, title, sub)
				a.setupToolStatusStrip(toolID)
			})
			return
		}

		switch bk.step {
		case 0:
			ui.Column().Key(toolID+"-step-0").Style(style.Width(style.Fill), style.Gap(stepGap)).Children(func() {
				title := a.currentUpgradeTitle()
				sub := locales.UpgradeGuideSubtitle()
				if bk.legacyServer {
					sub = locales.UpgradeLegacyGuideSubtitle()
				}
				if isFLAC {
					if f.upgradeStageIdx > 0 || !f.upgradeWelcomeFlow {
						title = locales.UpgradeFLACTitle()
					}
					sub = locales.UpgradeFLACSubtitle()
				} else if isALACRepair {
					title = locales.SettingsALACRepairTitle()
					sub = locales.UpgradeALACRepairSubtitle()
				}
				if bk.scanning {
					sub = locales.UpgradeGuideScanningSubtitle()
				}
				if !isFLAC && !isALACRepair && (f.upgradeStageIdx > 0 || (!f.first && !f.upgradeWelcomeFlow)) {
					title = locales.UpgradeFaststartTitle()
				}
				if bk.paddingOnly && !bk.scanning {
					kicker, title, sub = locales.UpgradeTagOptional(), locales.UpgradeTagTitle(), locales.UpgradeTagSubtitle()
				}
				upgradePipelineHeader(f.upgradeStageIdx == 0 && !bk.compact, kicker, title, sub)
				a.setupToolStatusStrip(toolID)
				if isFLAC {
					upgradeAiryCompare(alacToFLACCompareRows())
				} else if isALACRepair {
					upgradeAiryCompare(alacRepairCompareRows())
				} else {
					upgradeAiryCompare(faststartCompareRows(bk.paddingOnly, bk.legacyServer))
				}
			})
		case 1:
			ui.Column().Key(toolID+"-step-1").Style(style.Width(style.Fill), style.Gap(stepGap)).Children(func() {
				title := locales.UpgradeStepEffectsTitle()
				sub := locales.UpgradeStepEffectsSub()
				if isFLAC {
					sub = ""
				} else if isALACRepair {
					title = locales.UpgradeALACRepairEffectsTitle()
					sub = ""
				}
				upgradePipelineHeader(false, kicker, title, sub)
				if isFLAC {
					upgradeAiryFactList(alacToFLACEffectFacts())
				} else if isALACRepair {
					upgradeAiryFactList(alacRepairEffectFacts())
				} else {
					facts := faststartEffectFacts()
					if bk.paddingOnly {
						facts[1].Title, facts[1].Body = locales.UpgradeTagNewTag(), locales.UpgradeTagHashBody()
					}
					upgradeAiryFactList(facts)
				}
			})
		case 2:
			ui.Column().Key(toolID+"-step-2").Style(style.Width(style.Fill), style.Gap(stepGap)).Children(func() {
				title := locales.UpgradeStepConfirmTitle()
				sub := locales.UpgradeStepConfirmSub()
				if isFLAC {
					title = locales.UpgradeFLACOptionsTitle()
					sub = locales.UpgradeFLACOptionsSub()
				} else if isALACRepair {
					title = locales.UpgradeFLACOptionsTitle()
					sub = locales.SettingsALACRepairSub()
				}
				upgradePipelineHeader(false, kicker, title, sub)
				a.setupToolStatusStrip(toolID)
				a.setupToolOptionsPanel(toolID)
			})
		default:
			a.setupFLACReviewStep(kicker)
		}
	})

	ui.Show(func() bool {
		_ = a.sig.revServer.Get()
		t := a.upgradeTool(toolID)
		return a.Store.Upgrades.Err != "" || (t != nil && t.LastError != "")
	}, func() {
		ui.Text(func() string {
			_ = a.sig.revServer.Get()
			if a.Store.Upgrades.Err != "" {
				return a.Store.Upgrades.Err
			}
			if t := a.upgradeTool(toolID); t != nil {
				return t.LastError
			}
			return ""
		}).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Bad), style.LineHeight(1.45), a.revealMotion())
	})
}

func (a *App) setupToolPipelineFooter(toolID string) {
	f := &a.su
	f.ensureSignals()
	isFLAC := toolID == client.UpgradeToolALACToFLAC
	isALACRepair := toolID == client.UpgradeToolALACRepair

	type ctaKey struct {
		toolID       string
		step         int
		stageIdx     int
		hasMore      bool
		state        string
		loadFailed   bool
		actionable   int
		dbPathSync   int
		hasProbe     bool
		scopeMatches bool
		paddingOnly  bool
		busy         bool
		canBack      bool
	}
	ui.DynamicOn(func() ctaKey {
		_ = a.sig.revSetup.Get()
		_ = a.sig.revServer.Get()
		t := a.upgradeTool(toolID)
		st, loadFailed := a.upgradeToolState(toolID)
		act := 0
		dbSync := 0
		hasProbe := false
		scopeMatches := false
		wantScope := f.upgradeScope
		if wantScope != client.UpgradeScopeDir {
			wantScope = client.UpgradeScopeDB
		}
		if t != nil && t.Probe != nil {
			hasProbe = true
			act = t.Probe.Actionable
			dbSync = t.Probe.DBPathSync
			probeScope := t.Probe.Scope
			if probeScope == "" {
				probeScope = client.UpgradeScopeDB
			}
			scopeMatches = probeScope == wantScope
			if scopeMatches && isALACRepair && wantScope == client.UpgradeScopeDir {
				scopeMatches = strings.TrimSpace(t.Options.Dir) == strings.TrimSpace(f.upgradeDir)
			}
		}
		canBack := f.upgradeStep > 0 || (f.upgradeStageIdx > 0 && (f.upgradeStages[f.upgradeStageIdx-1] != upgradeStageLegacy || f.upgrade != nil))
		return ctaKey{
			toolID:       toolID,
			step:         f.upgradeStep,
			stageIdx:     f.upgradeStageIdx,
			hasMore:      f.upgradeStageIdx+1 < len(f.upgradeStages),
			state:        st,
			loadFailed:   loadFailed,
			actionable:   act,
			dbPathSync:   dbSync,
			hasProbe:     hasProbe,
			scopeMatches: scopeMatches,
			paddingOnly:  t.PaddingOnly(),
			busy:         a.Store.Upgrades.Busy || a.Store.Upgrades.Loading,
			canBack:      canBack,
		}
	}, func(ck ctaKey) {
		t := a.upgradeTool(toolID)
		retryLoad := func() {
			session := a.su.upgradeSession
			stageIdx := a.su.upgradeStageIdx
			connGen := a.Store.ConnGen()
			a.Store.LoadUpgrades(func() {
				if a.Screen != ScreenSetup ||
					a.su.upgradeSession != session ||
					a.su.upgradeStageIdx != stageIdx ||
					a.currentUpgradeStage() != upgradePipelineStage(toolID) ||
					a.Store == nil || a.Store.ConnGen() != connGen {
					return
				}
				if tool := a.upgradeTool(toolID); tool != nil && tool.State == client.UpgradeStateIdle && tool.Probe == nil && !a.Store.Upgrades.HasActive() {
					a.Store.ScanUpgrade(tool.ID, a.currentUpgradeOptionsFor(toolID))
				}
			})
		}
		scanOrReload := func() {
			if t != nil {
				a.Store.ScanUpgrade(t.ID, a.currentUpgradeOptionsFor(toolID))
				return
			}
			retryLoad()
		}

		closeLbl := locales.UpgradeEnterAMDLAction()
		bgCloseLbl := locales.UpgradeMoveBackgroundAction()
		if !f.first && !f.upgradeWelcomeFlow {
			closeLbl = locales.ActionDone()
			bgCloseLbl = locales.UpgradeMoveBackgroundManual()
		}

		if ck.state == client.UpgradeStateRunning {
			bgLbl := bgCloseLbl
			onBg := func() {
				if f.upgradeWelcomeFlow {
					a.markReleaseWelcomeSeen()
				}
				a.leaveUpgradeGuide()
			}
			if ck.hasMore {
				bgLbl = locales.UpgradeMoveBackgroundContinue()
				onBg = func() {
					a.advanceUpgradeStage()
				}
			}
			a.upgradePipelineFooter(
				false, false, nil,
				locales.UpgradeCancelFootnote(), false, func() {
					if t != nil {
						a.Store.CancelUpgrade(t.ID)
					}
				},
				bgLbl, false, func() {
					if !isFLAC && t != nil {
						a.dismissUpgradeClient(t.ID)
					}
					onBg()
				},
			)
			return
		}
		if ck.state == client.UpgradeStateDone {
			doneLbl := closeLbl
			if ck.hasMore {
				doneLbl = locales.UpgradeStepNext()
			}
			a.upgradePipelineFooter(
				false, false, nil,
				locales.UpgradeScanAgain(), ck.busy, func() {
					f.upgradeStep = 0
					scanOrReload()
					a.Sync()
				},
				doneLbl, false, func() {
					if t != nil {
						a.Store.DismissUpgrade(t.ID, true)
						a.dismissUpgradeClient(t.ID)
					}
					a.advanceUpgradeStage()
				},
				locales.UpgradeStepNext(), closeLbl,
			)
			return
		}

		skipLbl := locales.UpgradeStepSkipStage()
		if ck.paddingOnly {
			skipLbl = locales.UpgradeTagLater()
		}
		if ck.state == client.UpgradeStateScanning && f.first {
			skipLbl = locales.UpgradeSkipScanFootnote()
		} else if ck.actionable == 0 && ck.dbPathSync == 0 && ck.state == client.UpgradeStateIdle && ck.hasProbe {
			skipLbl = ""
		}
		onSkip := func() {
			if t != nil {
				a.Store.DismissUpgrade(t.ID, true)
				a.dismissUpgradeClient(t.ID)
			}
			a.advanceUpgradeStage()
		}

		if ck.step == 0 {
			nextLbl := locales.UpgradeStepNext()
			onNext := func() {
				f.upgradeStep = 1
				a.Sync()
			}
			// For ALAC repair, keep "Next" active on Step 0 even when the DB scope
			// currently has 0 damaged records so the user can proceed to Step 3 to
			// pick a folder to scan!
			if !isALACRepair && ck.actionable == 0 && ck.dbPathSync == 0 && ck.state == client.UpgradeStateIdle && ck.hasProbe {
				if ck.hasMore {
					onNext = func() {
						if t != nil {
							a.Store.DismissUpgrade(t.ID, true)
							a.dismissUpgradeClient(t.ID)
						}
						a.advanceUpgradeStage()
					}
				} else {
					nextLbl = closeLbl
					onNext = func() {
						if t != nil {
							a.Store.DismissUpgrade(t.ID, true)
							a.dismissUpgradeClient(t.ID)
						}
						a.advanceUpgradeStage()
					}
				}
			}
			a.upgradePipelineFooter(
				ck.canBack, false, func() { a.stepUpgradePipelineBack() },
				skipLbl, false, onSkip,
				nextLbl, false, onNext,
				locales.UpgradeStepNext(), closeLbl,
			)
			return
		}
		if ck.step == 1 {
			a.upgradePipelineFooter(
				true, false, func() { a.stepUpgradePipelineBack() },
				skipLbl, false, onSkip,
				locales.UpgradeStepNext(), false, func() {
					f.upgradeStep = 2
					a.Sync()
				},
			)
			return
		}

		// ALAC -> FLAC Step 2: Options & Scope (advances to Step 3 Review & Convert).
		if isFLAC && ck.step == 2 {
			var label string
			disabled := ck.busy
			var onClick func()
			switch {
			case ck.loadFailed:
				label = locales.ActionRetry()
				onClick = retryLoad
			case ck.state == client.UpgradeStateScanning:
				label = locales.UpgradeScanningBtn()
				disabled = true
			case !ck.hasProbe || !ck.scopeMatches:
				label = locales.UpgradeRescanAction()
				onClick = scanOrReload
			default:
				label = locales.UpgradeStepNext()
				onClick = func() {
					f.upgradeStep = 3
					f.upgradePreviewTab = ""
					a.Sync()
				}
			}
			a.upgradePipelineFooter(
				true, false, func() { a.stepUpgradePipelineBack() },
				skipLbl, false, onSkip,
				label, disabled, onClick,
				locales.UpgradeScanningBtn(), locales.UpgradeRescanAction(), locales.UpgradeStepNext(), locales.ActionRetry(),
			)
			return
		}

		// Final step: Confirm & Execute (Faststart step 2 / ALAC->FLAC step 3).
		// Never run against a probe captured for a different scope.
		var label string
		disabled := ck.busy
		var onClick func()
		switch {
		case ck.loadFailed:
			label = locales.ActionRetry()
			onClick = retryLoad
		case ck.state == client.UpgradeStateScanning:
			label = locales.UpgradeScanningBtn()
			disabled = true
		case !ck.scopeMatches && (ck.state == client.UpgradeStateIdle || ck.state == client.UpgradeStateFailed || ck.state == client.UpgradeStateCancelled):
			label = locales.UpgradeRescanAction()
			onClick = scanOrReload
		case ck.state == client.UpgradeStateFailed || ck.state == client.UpgradeStateCancelled:
			if isFLAC {
				if ck.actionable > 0 {
					label = locales.UpgradeFLACRetryAction(ck.actionable)
				} else if ck.dbPathSync > 0 {
					label = locales.UpgradeFLACSyncOnlyAction(ck.dbPathSync)
				} else {
					label = locales.UpgradeRescanAction()
				}
			} else if isALACRepair {
				if ck.actionable > 0 {
					label = locales.UpgradeALACRepairRetryAction(strconv.Itoa(ck.actionable))
				} else {
					label = locales.UpgradeRescanAction()
				}
			} else {
				label = locales.UpgradeRetryAction(ck.actionable)
			}
			onClick = func() {
				if t != nil {
					if ck.actionable == 0 && ck.dbPathSync == 0 {
						a.Store.ScanUpgrade(t.ID, a.currentUpgradeOptionsFor(toolID))
						return
					}
					a.Store.RunUpgrade(t.ID, a.currentUpgradeOptionsFor(toolID))
				}
			}
		default:
			if ck.actionable > 0 {
				if isFLAC {
					label = locales.UpgradeFLACStartAction(ck.actionable)
				} else if isALACRepair {
					label = locales.UpgradeALACRepairStartAction(strconv.Itoa(ck.actionable))
				} else {
					label = locales.UpgradeStartAction(ck.actionable)
				}
				onClick = func() {
					if t != nil {
						a.Store.RunUpgrade(t.ID, a.currentUpgradeOptionsFor(toolID))
					}
				}
			} else if isFLAC && ck.dbPathSync > 0 {
				label = locales.UpgradeFLACSyncOnlyAction(ck.dbPathSync)
				onClick = func() {
					if t != nil {
						a.Store.RunUpgrade(t.ID, a.currentUpgradeOptionsFor(toolID))
					}
				}
			} else if ck.hasProbe {
				label = locales.UpgradeEnterAMDLAction()
				if ck.hasMore {
					label = locales.UpgradeStepNext()
				}
				onClick = func() {
					if t != nil {
						a.Store.DismissUpgrade(t.ID, true)
						a.dismissUpgradeClient(t.ID)
					}
					a.advanceUpgradeStage()
				}
			} else {
				label = locales.UpgradeRescanAction()
				onClick = scanOrReload
			}
		}

		startRoom := locales.UpgradeStartAction(max(ck.actionable, 999))
		rooms := []string{locales.UpgradeScanningBtn(), locales.UpgradeRescanAction(), locales.UpgradeEnterAMDLAction(), locales.ActionRetry()}
		if isFLAC {
			startRoom = locales.UpgradeFLACStartAction(max(ck.actionable, 999))
			rooms = append(rooms, locales.UpgradeFLACSyncOnlyAction(max(ck.dbPathSync, 999)))
		} else if isALACRepair {
			startRoom = locales.UpgradeALACRepairStartAction(strconv.Itoa(max(ck.actionable, 999)))
		}
		rooms = append(rooms, startRoom)
		a.upgradePipelineFooter(
			true, false, func() { a.stepUpgradePipelineBack() },
			skipLbl, false, onSkip,
			label, disabled, onClick,
			rooms...,
		)
	})
}

func (a *App) currentUpgradeOptionsFor(toolID string) client.UpgradeOptions {
	scope := a.su.upgradeScope
	if scope != client.UpgradeScopeDir {
		scope = client.UpgradeScopeDB
	}
	opts := client.UpgradeOptions{
		Scope:           scope,
		PreserveModTime: client.UpgradeBoolPtr(a.su.upgradeMtime),
	}
	if toolID == client.UpgradeToolALACToFLAC {
		cm := a.su.upgradeCoverMode
		if cm == "" {
			cm = client.UpgradeCoverModeAllJPEG
		}
		opts.CoverMode = cm
	}
	if toolID == client.UpgradeToolALACRepair && scope == client.UpgradeScopeDir {
		opts.Dir = strings.TrimSpace(a.su.upgradeDir)
	}
	return opts
}

// setupToolStatusStrip renders a clean unboxed live status strip directly
// on the backdrop (no opaque gray box cage).
func (a *App) setupToolStatusStrip(toolID string) {
	isFLAC := toolID == client.UpgradeToolALACToFLAC
	isALACRepair := toolID == client.UpgradeToolALACRepair
	pctAnim := ui.AnimateTo(func() float32 {
		_ = a.sig.revServer.Get()
		return a.toolProgressPct(toolID)
	}, ui.Snappy)

	ui.Column().Key(toolID+"-status-strip").Style(
		style.Width(style.Fill),
		style.BorderWidth(1, 0, 1, 0), style.BorderColor(adaptiveInk.Line),
		style.Padding(12, 0), style.Gap(10),
	).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Height(30), style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.DynamicOn(func() string {
				_ = a.sig.revServer.Get()
				st, stalled := a.upgradeToolState(toolID)
				if stalled {
					return client.UpgradeStateFailed
				}
				if t := a.upgradeTool(toolID); t != nil && t.State == client.UpgradeStateIdle && t.Probe != nil && t.Probe.Actionable == 0 && t.Probe.DBPathSync == 0 {
					return client.UpgradeStateDone
				}
				return st
			}, func(st string) {
				var bg, fg style.Color
				var ic *ui.SVG
				switch st {
				case client.UpgradeStateDone:
					bg, fg, ic = adaptiveInk.OKSoft, adaptiveInk.OK, icCheck
				case client.UpgradeStateFailed:
					bg, fg, ic = adaptiveInk.BadSoft, adaptiveInk.Bad, icWarn
				case client.UpgradeStateScanning, client.UpgradeStateRunning:
					bg = adaptiveInk.AccentSoft
				default:
					if isFLAC {
						bg, fg, ic = adaptiveInk.AccentSoft, adaptiveInk.Accent, icNote
					} else if isALACRepair {
						bg, fg, ic = adaptiveInk.AccentSoft, adaptiveInk.Accent, icShield
					} else {
						bg, fg, ic = adaptiveInk.AccentSoft, adaptiveInk.Accent, icBolt
					}
				}
				uikit.IconWell(30, bg).Children(func() {
					if ic == nil {
						ui.Spinner().Style(style.FontSize(14), style.TextColor(adaptiveInk.Accent))
					} else {
						ui.Icon(ic).Style(style.FontSize(14), style.TextColor(fg))
					}
				})
			})

			ui.Text(func() string {
				_ = a.sig.revServer.Get()
				if st, _ := a.upgradeToolState(toolID); st == client.UpgradeStateScanning && a.upgradeTool(toolID) != nil {
					return locales.UpgradeScanningMeta(0, 0)
				}
				return a.toolSubText(toolID)
			}).Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.FontSize(13), style.TextColor(adaptiveInk.Fg), style.SingleLine(true), style.Ellipsis("…"))

			ui.Text(func() string {
				_ = a.sig.revServer.Get()
				return a.toolStatText(toolID)
			}).Style(
				uikit.MetaStyle(12.5), style.FontWeight(600),
				style.SingleLine(true), style.NoShrink(true),
				style.TextColor(func() style.Color {
					_ = a.sig.revServer.Get()
					return a.toolStatColor(toolID)
				}),
			)
		})

		// Fixed-height secondary slot keeps the entire status strip height
		// strictly constant (0px delta) across Scanning, Ready (with or without
		// oversized cover notice), Failed, and Done states (U-02).
		ui.Box().Style(style.Width(style.Fill), style.Height(32), style.Justify(style.Center)).Children(func() {
			ui.DynamicOn(func() string {
				_ = a.sig.revServer.Get()
				t := a.upgradeTool(toolID)
				if st, _ := a.upgradeToolState(toolID); t != nil && st == client.UpgradeStateScanning {
					return "scanning"
				}
				if isFLAC && t != nil && t.Probe != nil && t.Probe.OversizedCovers > 0 && t.State != client.UpgradeStateDone {
					return "oversized"
				}
				return "meter"
			}, func(slot string) {
				switch slot {
				case "scanning":
					ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
						ui.Box().Style(
							style.Width(style.Fill), style.Height(4), style.Radius(radiusFull),
							style.Background(adaptiveInk.Track), style.Overflow(style.Clip),
						).Children(func() {
							ui.Box().Style(
								style.Height(style.Fill), style.Radius(radiusFull),
								style.Background(adaptiveInk.Accent),
								style.Width(func() style.Length { return style.Percent(pctAnim.Get()) }),
							)
						})
						ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Gap(10)).Children(func() {
							ui.Text(func() string {
								_ = a.sig.revServer.Get()
								return a.toolProgressLeft(toolID)
							}).Style(uikit.MetaStyle(11), style.TextColor(adaptiveInk.Faint), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1))
							ui.Text(func() string {
								_ = a.sig.revServer.Get()
								return a.toolProgressRight(toolID)
							}).Style(uikit.MetaStyle(11), style.TextColor(adaptiveInk.Faint), style.SingleLine(true), style.NoShrink(true))
						})
					})
				case "oversized":
					uikit.InlineBanner("", bannerWarn,
						style.Height(32), style.Padding(0, 10), style.Gap(7),
					).Children(func() {
						ui.Icon(icWarn).Style(style.FontSize(13), style.TextColor(adaptiveInk.Warn), style.NoShrink(true))
						ui.Text(func() string {
							_ = a.sig.revServer.Get()
							if t := a.upgradeTool(toolID); t != nil && t.Probe != nil {
								return locales.UpgradeFLACOversizedNotice(t.Probe.OversizedCovers)
							}
							return ""
						}).Style(style.FontSize(12), style.TextColor(adaptiveInk.Warn), style.SingleLine(true), style.Ellipsis("…"))
					})
				default:
					ui.Box().Style(
						style.Width(style.Fill), style.Height(4), style.Radius(radiusFull),
						style.Background(adaptiveInk.Track), style.Overflow(style.Clip),
					).Children(func() {
						ui.Box().Style(
							style.Height(style.Fill), style.Radius(radiusFull),
							style.Background(func() style.Color {
								_ = a.sig.revServer.Get()
								t := a.upgradeTool(toolID)
								if t != nil && (t.State == client.UpgradeStateDone || (t.Probe != nil && t.Probe.Actionable == 0)) {
									return adaptiveInk.OK
								}
								return adaptiveInk.Accent.Alpha(0.55)
							}),
							style.Width(func() style.Length {
								_ = a.sig.revServer.Get()
								t := a.upgradeTool(toolID)
								if t == nil {
									return style.Percent(0)
								}
								if t.State == client.UpgradeStateDone {
									return style.Percent(100)
								}
								if t.Probe == nil || t.Probe.Scanned <= 0 {
									return style.Percent(0)
								}
								if t.Probe.Actionable == 0 {
									return style.Percent(100)
								}
								done := max(0, t.Probe.Scanned-t.Probe.Actionable)
								return style.Percent(float32(done) * 100 / float32(t.Probe.Scanned))
							}),
						)
					})
				}
			})
		})
	})
}

// setupToolLiveProgressBlock renders the spacious running migration meter.
func (a *App) setupToolLiveProgressBlock(toolID string) {
	pctAnim := ui.AnimateTo(func() float32 {
		_ = a.sig.revServer.Get()
		return a.toolProgressPct(toolID)
	}, ui.Snappy)

	uikit.SettingsCard().Key(toolID+"-live-progress").Style(
		style.Width(style.Fill), style.Padding(20, 22), style.Gap(14),
	).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(12)).Children(func() {
			ui.Row().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Align(style.Center), style.Gap(10)).Children(func() {
				ui.Spinner().Style(style.FontSize(15), style.TextColor(adaptiveInk.Accent))
				ui.Text(func() string {
					_ = a.sig.revServer.Get()
					return a.toolSubText(toolID)
				}).Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.FontSize(13.5), style.FontWeight(550), style.SingleLine(true), style.Ellipsis("…"))
			})
			ui.Text(func() string {
				_ = a.sig.revServer.Get()
				return a.toolStatText(toolID)
			}).Style(
				style.Font(MonoFont), style.FontSize(13), style.FontWeight(600),
				style.FontFeatures("tnum"), style.TextColor(adaptiveInk.Accent), style.NoShrink(true),
			)
		})

		ui.Box().Style(
			style.Width(style.Fill), style.Height(6), style.Radius(radiusFull),
			style.Background(adaptiveInk.Track), style.Overflow(style.Clip),
		).Children(func() {
			ui.Box().Style(
				style.Height(style.Fill), style.Radius(radiusFull),
				style.Background(adaptiveInk.Accent),
				style.Width(func() style.Length { return style.Percent(pctAnim.Get()) }),
			)
		})

		ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Gap(12)).Children(func() {
			ui.Text(func() string {
				_ = a.sig.revServer.Get()
				return a.toolProgressLeft(toolID)
			}).Style(uikit.MetaStyle(12), style.TextColor(adaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1))
			ui.Text(func() string {
				_ = a.sig.revServer.Get()
				return a.toolProgressRight(toolID)
			}).Style(uikit.MetaStyle(12), style.TextColor(adaptiveInk.Muted), style.SingleLine(true), style.NoShrink(true))
		})
	})
}

// setupToolOptionsPanel renders the spacious Step 3 configuration controls
// directly on the backdrop without an enclosing gray box.
func (a *App) setupToolOptionsPanel(toolID string) {
	f := &a.su
	isFLAC := toolID == client.UpgradeToolALACToFLAC
	isALACRepair := toolID == client.UpgradeToolALACRepair
	ui.Column().Key(toolID+"-options-panel").Style(
		style.Width(style.Fill),
		style.Padding(4, 0), style.Gap(18),
	).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(3)).Children(func() {
				ui.Text(locales.UpgradeScopeLabel()).Style(style.FontSize(13.5), style.FontWeight(600))
				ui.Text(func() string {
					if f.upgradeScopeSig.Get() == 1 {
						if isALACRepair {
							return locales.UpgradeALACRepairScopeDirDesc()
						}
						return locales.UpgradeScopeDirDesc()
					}
					if isALACRepair {
						return locales.UpgradeALACRepairScopeDBDesc()
					}
					return locales.UpgradeScopeDBDesc()
				}).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.45))
			})
			ui.DynamicOn(a.isPhone, func(phone bool) {
				renderSeg := func() {
					labels := []string{locales.UpgradeScopeDB(), locales.UpgradeScopeDir()}
					if isALACRepair {
						labels = []string{locales.SettingsALACRepairScopeDB(), locales.SettingsALACRepairScopeDir()}
					}
					uikit.Segmented("upgrade-scope-seg-"+toolID, f.upgradeScopeSig, labels, nil)
				}
				if phone {
					uikit.ScrollXStrip("upgrade-scope-scroll-"+toolID, renderSeg).Style(style.Width(style.Fill))
					return
				}
				ui.Row().Children(renderSeg)
			})
			ui.Watch(func() int {
				return f.upgradeScopeSig.Get()
			}, func(idx, prev int) {
				if idx == prev {
					return
				}
				nextScope := client.UpgradeScopeDB
				if idx == 1 {
					nextScope = client.UpgradeScopeDir
				}
				if f.upgradeScope == nextScope {
					return
				}
				f.upgradeScope = nextScope
				a.Sync()
				if t := a.upgradeTool(toolID); t != nil {
					a.Store.ScanUpgrade(t.ID, a.currentUpgradeOptionsFor(toolID))
				}
			})

			if isALACRepair {
				ui.Show(func() bool {
					return f.upgradeScopeSig.Get() == 1
				}, func() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), a.settingsReveal()).Children(func() {
						ui.TextInput(f.upgradeDirSig).Key("upgrade-alac-repair-dir").
							Placeholder(locales.SettingsALACRepairDirPlaceholder()).
							Style(
								style.Grow(1), style.Height(34), style.Padding(0, 10),
								style.Radius(radiusControl), style.Background(adaptiveInk.Track),
								style.BorderWidth(1), style.BorderColor(adaptiveInk.Line),
								style.FontSize(12.5), style.TextColor(adaptiveInk.Fg),
							).OnChange(func() {
							f.upgradeDir = f.upgradeDirSig.Peek()
							a.Sync()
						})
						ui.Show(func() bool {
							return a.sig.appRuntime.Get().Settings.Mode == mode.Standalone
						}, func() {
							button(buttonPlain, locales.ActionChooseEllipsis(), nil).Style(style.Height(34), style.NoShrink(true)).OnClick(func() {
								start := strings.TrimSpace(f.upgradeDirSig.Peek())
								if start == "" {
									start = uikit.ValueText(a.configVal("download.downloads_dir"))
								}
								a.Act.ChooseFolder(start, func(dir string) {
									if dir != "" {
										f.upgradeDir = dir
										f.upgradeDirSig.Set(dir)
										a.Sync()
										if t := a.upgradeTool(toolID); t != nil {
											a.Store.ScanUpgrade(t.ID, a.currentUpgradeOptionsFor(toolID))
										}
									}
								})
							})
						})
						button(buttonPlain, locales.SettingsALACRepairScan(), nil).Style(style.Height(34), style.NoShrink(true)).OnClick(func() {
							f.upgradeDir = f.upgradeDirSig.Peek()
							a.Sync()
							if t := a.upgradeTool(toolID); t != nil {
								a.Store.ScanUpgrade(t.ID, a.currentUpgradeOptionsFor(toolID))
							}
						})
					})
				})
			}
		})

		ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(adaptiveInk.Line))

		ui.Row().Style(style.Width(style.Fill), style.Gap(16), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Text(locales.UpgradePreserveMtimeLabel()).Style(style.FontSize(13.5), style.FontWeight(600))
				ui.Text(locales.UpgradePreserveMtimeDesc()).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.45))
			})
			uikit.Toggle("upgrade-preserve-mtime-"+toolID, f.upgradeMtimeSig, locales.UpgradePreserveMtimeLabel()).Style(style.NoShrink(true)).OnChange(func() {
				f.upgradeMtime = f.upgradeMtimeSig.Peek()
				a.Sync()
			})
		})

		if isFLAC {
			ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(adaptiveInk.Line))

			ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(3)).Children(func() {
					ui.Text(locales.UpgradeFLACCoverModeLabel()).Style(style.FontSize(13.5), style.FontWeight(600))
					ui.Text(func() string {
						switch f.upgradeCoverModeSig.Get() {
						case 1:
							return locales.UpgradeFLACCoverModeOversizedDesc()
						case 2:
							return locales.UpgradeFLACCoverModeNoneDesc()
						default:
							return locales.UpgradeFLACCoverModeAllJPEGDesc()
						}
					}).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.45))
				})
				ui.DynamicOn(a.isPhone, func(phone bool) {
					renderSeg := func() {
						uikit.Segmented("upgrade-cover-mode-seg", f.upgradeCoverModeSig, []string{
							locales.UpgradeFLACCoverModeAllJPEG(),
							locales.UpgradeFLACCoverModeOversized(),
							locales.UpgradeFLACCoverModeNone(),
						}, nil)
					}
					if phone {
						uikit.ScrollXStrip("upgrade-cover-mode-scroll", renderSeg).Style(style.Width(style.Fill))
						return
					}
					ui.Row().Children(renderSeg)
				})
				ui.Watch(func() int {
					return f.upgradeCoverModeSig.Get()
				}, func(idx, prev int) {
					if idx == prev {
						return
					}
					nextMode := coverModeFromIndex(idx)
					if f.upgradeCoverMode == nextMode {
						return
					}
					f.upgradeCoverMode = nextMode
					a.Sync()
				})
			})
		}
	})
}

func (a *App) toolStatText(toolID string) string {
	isFLAC := toolID == client.UpgradeToolALACToFLAC
	isALACRepair := toolID == client.UpgradeToolALACRepair
	st, stalled := a.upgradeToolState(toolID)
	if stalled {
		return locales.ActionTestFailed()
	}
	t := a.upgradeTool(toolID)
	if t == nil {
		if isFLAC || isALACRepair || st != client.UpgradeStateScanning {
			return ""
		}
		return locales.UpgradeScanningStat()
	}
	switch t.State {
	case client.UpgradeStateScanning:
		return locales.UpgradeScanningStat()
	case client.UpgradeStateRunning:
		if t.Progress != nil && t.Progress.Total > 0 {
			return fmt.Sprintf("%d / %d", t.Progress.Processed, t.Progress.Total)
		}
		return locales.UpgradeScanningStat()
	case client.UpgradeStateDone:
		n := 0
		synced := 0
		if t.LastRun != nil {
			n = t.LastRun.Migrated
			synced = t.LastRun.Synced
		}
		if isFLAC {
			if n > 0 && synced > 0 {
				return locales.UpgradeFLACMigratedAndSyncedStat(n, synced)
			}
			if n == 0 && synced > 0 {
				return locales.UpgradeFLACSyncedStat(synced)
			}
			return locales.UpgradeFLACMigratedStat(n)
		}
		if isALACRepair {
			return locales.UpgradeALACRepairRepairedStat(strconv.Itoa(n))
		}
		return locales.UpgradeFaststartMigratedStat(n)
	case client.UpgradeStateFailed:
		return locales.UpgradeFaststartInterruptedStat()
	default:
		if t.Probe != nil {
			totalPending := t.Probe.Actionable
			if isFLAC {
				totalPending += t.Probe.DBPathSync
			}
			if totalPending == 0 {
				if t.Probe.Scanned == 0 {
					return locales.UpgradeEmptyStat()
				}
				return locales.UpgradeFaststartAllCompliantStat()
			}
			return locales.UpgradeFaststartStat(totalPending, t.Probe.Scanned)
		}
		return ""
	}
}

func (a *App) toolStatColor(toolID string) style.Color {
	isFLAC := toolID == client.UpgradeToolALACToFLAC
	if _, stalled := a.upgradeToolState(toolID); stalled {
		return adaptiveInk.Bad
	}
	t := a.upgradeTool(toolID)
	if t == nil {
		return adaptiveInk.Faint
	}
	switch t.State {
	case client.UpgradeStateScanning:
		return adaptiveInk.Faint
	case client.UpgradeStateDone:
		return adaptiveInk.OK
	case client.UpgradeStateFailed:
		return adaptiveInk.Bad
	default:
		if t.Probe != nil && t.Probe.Actionable == 0 && (!isFLAC || t.Probe.DBPathSync == 0) {
			if t.Probe.Scanned == 0 {
				return adaptiveInk.Muted
			}
			return adaptiveInk.OK
		}
		return adaptiveInk.Accent
	}
}

func (a *App) toolSubText(toolID string) string {
	isFLAC := toolID == client.UpgradeToolALACToFLAC
	isALACRepair := toolID == client.UpgradeToolALACRepair
	st, stalled := a.upgradeToolState(toolID)
	t := a.upgradeTool(toolID)
	if stalled || (t == nil && st != client.UpgradeStateScanning) {
		if isFLAC {
			return locales.UpgradeFLACNotScannedSub()
		}
		if isALACRepair {
			return locales.UpgradeALACRepairNotScannedSub()
		}
		if !a.supportsTagPadding() {
			return locales.UpgradeLegacyFaststartSub()
		}
		return locales.UpgradeGuideSubtitle()
	}
	if t == nil {
		if isFLAC {
			return locales.UpgradeFLACNotScannedSub()
		}
		if isALACRepair {
			return locales.UpgradeALACRepairNotScannedSub()
		}
		return locales.UpgradeScanningMeta(0, 0)
	}
	switch t.State {
	case client.UpgradeStateScanning:
		if t.Progress != nil {
			return locales.UpgradeScanningMeta(t.Progress.Processed, t.Progress.Total)
		}
		return locales.UpgradeScanningMeta(0, 0)
	case client.UpgradeStateRunning:
		if t.Progress != nil && t.Progress.CurrentItem != "" {
			return t.Progress.CurrentItem
		}
		if isFLAC {
			return locales.UpgradeFLACRunningSubtitle()
		}
		if isALACRepair {
			return locales.UpgradeALACRepairRunningSubtitle()
		}
		return locales.UpgradeGuideRunningSubtitle()
	case client.UpgradeStateDone:
		if t.LastRun != nil {
			return locales.UpgradeDoneSub(t.LastRun.Skipped, t.LastRun.Failed, formatUpgradeDuration(t.LastRun.DurationMS), a.su.upgradeMtime)
		}
		if isFLAC {
			return locales.UpgradeFLACDoneSubtitle()
		}
		if isALACRepair {
			return locales.UpgradeALACRepairDoneSubtitle()
		}
		return locales.UpgradeGuideDoneSubtitle()
	default:
		if t.Probe != nil {
			if t.Probe.Actionable == 0 {
				if isFLAC {
					if t.Probe.DBPathSync > 0 {
						return locales.UpgradeFLACSyncOnlySub(t.Probe.DBPathSync)
					}
					if t.Probe.Scanned == 0 {
						return locales.UpgradeFLACEmptySub()
					}
					return locales.UpgradeFLACAllCompliantSub(t.Probe.Scanned)
				}
				if isALACRepair {
					if t.Probe.Scanned == 0 {
						return locales.UpgradeALACRepairEmptySub()
					}
					return locales.UpgradeALACRepairAllCleanSub(strconv.Itoa(t.Probe.Scanned))
				}
				if t.Probe.Scanned == 0 {
					return locales.UpgradeFaststartEmptySub()
				}
				return locales.UpgradeFaststartAllCompliantSub(t.Probe.Scanned)
			}
			if isFLAC {
				return locales.UpgradeFLACSub(formatUpgradeBytes(t.Probe.EstimatedBytes))
			}
			if isALACRepair {
				return locales.SettingsALACRepairFound(strconv.Itoa(t.Probe.Actionable))
			}
			if t.PaddingOnly() {
				return locales.UpgradeTagSub(formatUpgradeBytes(t.Probe.EstimatedBytes))
			}
			if !a.supportsTagPadding() {
				return locales.UpgradeLegacyFaststartStatusSub(formatUpgradeBytes(t.Probe.EstimatedBytes))
			}
			return locales.UpgradeFaststartSub(formatUpgradeBytes(t.Probe.EstimatedBytes))
		}
		if isFLAC {
			return locales.UpgradeFLACNotScannedSub()
		}
		if isALACRepair {
			return locales.UpgradeALACRepairNotScannedSub()
		}
		if !a.supportsTagPadding() {
			return locales.UpgradeLegacyFaststartSub()
		}
		return locales.UpgradeGuideSubtitle()
	}
}

func (a *App) toolProgressPct(toolID string) float32 {
	t := a.upgradeTool(toolID)
	if t == nil || t.Progress == nil || t.Progress.Total <= 0 {
		return 18
	}
	pct := float32(t.Progress.Processed) * 100 / float32(t.Progress.Total)
	if pct < 4 {
		return 4
	}
	if pct > 100 {
		return 100
	}
	return pct
}

func (a *App) toolProgressLeft(toolID string) string {
	t := a.upgradeTool(toolID)
	if t == nil || t.Progress == nil {
		return ""
	}
	if t.State == client.UpgradeStateScanning {
		return locales.UpgradeScanningMeta(t.Progress.Processed, t.Progress.Total)
	}
	if t.Progress.RateBytesPerSec > 0 {
		return fmt.Sprintf("%s/s", formatUpgradeBytes(t.Progress.RateBytesPerSec))
	}
	return ""
}

func (a *App) toolProgressRight(toolID string) string {
	t := a.upgradeTool(toolID)
	if t == nil || t.Progress == nil || t.Progress.Total <= 0 {
		return ""
	}
	pct := min(100, t.Progress.Processed*100/t.Progress.Total)
	return fmt.Sprintf("%d%%", pct)
}

func formatUpgradeBytes(b int64) string {
	return format.Bytes(b)
}

func formatUpgradeDuration(ms int64) string {
	if ms < 1000 {
		return fmt.Sprintf("%d ms", max(1, ms))
	}
	sec := ms / 1000
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	return fmt.Sprintf("%dm%02ds", sec/60, sec%60)
}

// demoUpgradeScenarioBar renders a single quiet popover menu trigger in the
// top-left titlebar exclusively during interactive WASM / -demo sessions,
// avoiding pill clutter while keeping every scenario one click away.
func (a *App) demoUpgradeScenarioBar() {
	scenarioLabel := func(id string) string {
		zh := locales.Current() == "zh-Hans" || locales.Current() == "zh-Hant"
		switch id {
		case "welcome":
			return uikit.Pick(zh, "2.7 升级引导（完整流程）", "2.7 Upgrade Guide (Full)")
		case "welcome-legacy":
			return uikit.Pick(zh, "2.7 完整升级（含旧版）", "2.7 Full Upgrade (from 2.3)")
		case "welcome-only":
			return uikit.Pick(zh, "2.7 新特性与快速配置", "2.7 What's New & Quick Setup")
		case "scanning":
			return uikit.Pick(zh, "Faststart · 扫描中", "Faststart · Scanning")
		case "legacy":
			return uikit.Pick(zh, "旧版 Wrapper（2.3 升级）", "Legacy Wrapper (from 2.3)")
		case "running":
			return uikit.Pick(zh, "Faststart · 迁移中", "Faststart · Migrating")
		case "done":
			return uikit.Pick(zh, "Faststart · 已完成", "Faststart · Complete")
		case "error":
			return uikit.Pick(zh, "Faststart · 空间不足", "Faststart · Disk Full")
		case "compliant":
			return uikit.Pick(zh, "Faststart · 全部合规", "Faststart · All Compliant")
		case "flac-ready":
			return uikit.Pick(zh, "FLAC 迁移 · 待转换", "FLAC Migration · Ready")
		case "flac-running":
			return uikit.Pick(zh, "FLAC 迁移 · 转换中", "FLAC Migration · Converting")
		case "flac-done":
			return uikit.Pick(zh, "FLAC 迁移 · 已完成", "FLAC Migration · Complete")
		case "home":
			return uikit.Pick(zh, "主界面", "Main App")
		default:
			return uikit.Pick(zh, "Faststart · 待迁移", "Faststart · Ready")
		}
	}

	b := ui.ButtonBase().Key("demo-scenario-menu").Style(
		uikit.StBtnGhost, style.Height(28), style.Padding(0, 10), style.Gap(5),
	).Group()
	b.PopoverMenuButton(func(m *ui.Menu) {
		zh := locales.Current() == "zh-Hans" || locales.Current() == "zh-Hant"
		scenarios := []string{"welcome", "welcome-only", "welcome-legacy", "ready", "scanning", "legacy", "running", "done", "error", "compliant", "flac-ready", "flac-running", "flac-done", "home"}
		for _, id := range scenarios {
			sc := id
			title := scenarioLabel(sc)
			if a.DemoActiveScenario == sc || (a.DemoActiveScenario == "" && sc == "ready") {
				title = "✓ " + title
			}
			m.Item(title).OnClick(func() { a.DemoScenario(sc) })
		}
		m.Separator()
		themeLabel := uikit.Pick(zh, "切换浅色主题", "Switch to Light")
		if a.Theme == "light" {
			themeLabel = uikit.Pick(zh, "切换深色主题", "Switch to Dark")
		}
		m.Item(themeLabel).OnClick(func() { a.DemoScenario("toggle-theme") })
		langLabel := "切换中文"
		if zh {
			langLabel = "Switch to English"
		}
		m.Item(langLabel).OnClick(func() { a.DemoScenario("toggle-lang") })
	})
	b.Children(func() {
		ui.Text(func() string {
			_ = a.sig.revSetup.Get()
			return "Demo · " + scenarioLabel(a.DemoActiveScenario)
		}).Style(style.FontSize(12), style.FontWeight(500), uikit.StGhostChildInk, style.SingleLine(true))
		ui.Icon(icChevron).Style(style.FontSize(11), uikit.StGhostChildInk)
	})
}

func legacyAccountsSummary(accounts []mode.LegacyAccount) string {
	var names []string
	for _, acc := range accounts {
		name := strings.TrimSpace(acc.Name)
		if name != "" && !strings.EqualFold(name, "implicit") && !strings.EqualFold(name, "default") {
			names = append(names, name)
		}
	}
	switch {
	case len(names) == 1 && len(accounts) == 1:
		return names[0]
	case len(names) > 0 && len(accounts) > 1:
		return locales.SetupUpgradeAccountsMany(names[0], len(accounts))
	default:
		return locales.SetupUpgradeAccountsCount(len(accounts))
	}
}
