package settings

import (
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/setupupgrade"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/updater"
	"amdl/apps/desktop/locales"
	"amdl/internal/buildinfo"
	"amdl/internal/format"
)

// updatesSettings is Settings → Updates: the app's version, manual check and
// install controls, and the user's automatic update preferences.
func (a View) updatesSettings() {
	c := ui.Current()
	type updateCardKey struct {
		hasUpdater  bool
		version     string
		state       updater.Phase
		slow        bool
		justNow     bool
		checkedAt   int64
		availVer    string
		hasInstall  bool
		canInstall  bool
		canCheck    bool
		demo        bool
		isDev       bool
		skipped     bool
		level       updater.ReleaseLevel
		manualOnly  bool
		autoBlocked bool
		installed   string
		errMsg      string
	}
	uikit.SettingsCard().Key("update-row").Style(style.Padding(0), style.Gap(0)).Children(func() {
		ui.DynamicOn(func() updateCardKey {
			_ = a.RevUpdater().Get()
			_ = a.RuntimeSettings()
			cur := a.Updater()
			version := buildinfo.Get().Version
			if cur != nil && cur.Current != "" {
				version = cur.Current
			}
			if cur == nil {
				return updateCardKey{version: version}
			}
			uk := updateCardKey{
				hasUpdater: true,
				version:    version,
				state:      cur.State,
				canInstall: cur.CanInstall,
				canCheck:   cur.CanCheck(),
				demo:       cur.Demo,
				isDev:      cur.IsDev(),
				installed:  cur.Installed,
				errMsg:     cur.Err,
			}
			if cur.Available != nil {
				uk.availVer = cur.Available.Version
				uk.hasInstall = cur.Available.Install != nil
				uk.level = cur.Available.EffectiveLevel()
				uk.manualOnly = cur.Available.RequiresManualInstall()
				uk.autoBlocked = cur.AutoInstallBlocked || (a.Settings().AutoDownloadUpdates && cur.CanInstall && uk.manualOnly)
			}
			if uk.availVer != "" {
				uk.skipped = strings.TrimPrefix(strings.TrimSpace(a.Settings().SkippedVersion), "v") == uk.availVer
			}
			if cur.State == updater.PhaseChecking {
				uk.slow = a.Waited(true, cur.CheckedSince)
			}
			if cur.State == updater.PhaseUpToDate && !cur.CheckedAt.IsZero() {
				uk.checkedAt = cur.CheckedAt.Unix()
				uk.justNow = c.Now().Sub(cur.CheckedAt) < time.Minute
			}
			return uk
		}, func(_ updateCardKey) {
			a.updateStatusCard(a.Updater())
		})
		ui.Show(func() bool {
			_ = a.RevUpdater().Get()
			return a.Updater() != nil && a.Updater().State == updater.PhaseDownloading
		}, func() {
			lastProgress := ui.Untrack(func() float64 {
				cur := a.Updater()
				if cur != nil && cur.Total > 0 {
					return min(max(float64(cur.Downloaded)/float64(cur.Total), 0), 1)
				}
				return -1
			})
			ui.Column().Key("update-progress").Style(
				style.Dynamic(func() style.Attr {
					if uikit.SettingsRowStacked() {
						return style.Padding(0, 16, 16, 16)
					}
					return style.Padding(0, 16, 16, 48)
				}),
				style.Gap(10),
				a.RevealMotion(),
			).Children(func() {
				ui.ProgressBar(func() float64 {
					_ = a.RevUpdater().Get()
					cur := a.Updater()
					if cur == nil {
						return lastProgress
					}
					if cur.State == updater.PhaseDownloading {
						if cur.Total > 0 {
							lastProgress = min(max(float64(cur.Downloaded)/float64(cur.Total), 0), 1)
						} else {
							lastProgress = -1
						}
						return lastProgress
					}
					if cur.State == updater.PhaseReadyToRestart && lastProgress >= 0 {
						lastProgress = 1
					}
					return lastProgress
				}).Style(style.Height(6))
			})
		})
	})

	skippedVer := func() string {
		_ = a.RuntimeSettings()
		return strings.TrimPrefix(strings.TrimSpace(a.Settings().SkippedVersion), "v")
	}
	ui.Show(func() bool { return skippedVer() != "" }, func() {
		lastSkipped := ui.Untrack(skippedVer)
		uikit.SettingsNoticeRow("update-skipped", func() {
			ui.Text(func() string {
				if v := skippedVer(); v != "" {
					lastSkipped = v
				}
				return locales.UpdatesSkippedMsg(lastSkipped)
			}).Style(style.FontSize(12.5), style.TextColor(uitheme.AdaptiveInk.Muted), style.Grow(1), style.Shrink(1))
			uikit.Button(uikit.ButtonGhost, locales.ActionClear(), nil).OnClick(func() {
				next := a.Settings()
				next.SkippedVersion = ""
				a.Form().Draft.SkippedVersion = ""
				a.Actions().ApplySettings(next)
				a.Sync()
			})
		}, a.RevealMotion())
	})

	uikit.SettingsGroup("update-preferences", a.updatePreferences)
}

func (a View) updatePreferences() {
	u := a.Updater()
	autoCheckSig := ui.NewSignal(a.Settings().AutoCheckUpdates)
	ui.Watch(func() bool {
		_ = a.RuntimeSettings()
		return a.Settings().AutoCheckUpdates
	}, func(v, _ bool) {
		autoCheckSig.Set(v)
	})
	ui.Column().Children(func() {
		uikit.SettingsSwitch("auto-check-updates", autoCheckSig,
			locales.UpdatesAutoCheckTitle(),
			locales.UpdatesAutoCheckHelp()).OnChange(func() {
			on := autoCheckSig.Peek()
			// When Updates cannot reach the top, keep the switch under the
			// pointer as the list grows instead of chasing the new end.
			if f := a.Form(); on && f.PinSet && f.Pin == "updates" {
				f.pinOff = f.laidY - f.Tops[f.Pin]
			}
			next := a.Settings()
			next.AutoCheckUpdates = on
			a.Form().Draft.AutoCheckUpdates = on
			a.Actions().ApplySettings(next)
			a.Sync()
		})

		autoDownloadSig := ui.NewSignal(a.Settings().AutoDownloadUpdates)
		ui.Watch(func() bool {
			_ = a.RuntimeSettings()
			return a.Settings().AutoDownloadUpdates
		}, func(v, _ bool) {
			autoDownloadSig.Set(v)
		})
		downloadOff := func() bool {
			_ = a.RuntimeSettings()
			_ = a.RevUpdater().Get()
			return !a.Settings().AutoCheckUpdates || (u != nil && !u.CanInstall)
		}
		downloadHelp := locales.UpdatesAutoDownloadHelp()
		if u != nil && !u.CanInstall && !u.Demo {
			downloadHelp = locales.UpdatesAutoDownloadUnavailableHelp()
		}
		// At the end of the scroll view the row and scroll offset change
		// together. Snap the single help row and its divider to pixels so
		// the prerelease label below it stays on its original baseline.
		c := ui.Current()
		const height = uikit.SettingsHelpHeight + 1
		tr := uikit.InlineTransition(func(t float32) float32 {
			return uikit.SnapAnimatedHeight(c, height*uikit.SettingsRevealTransition.Animation.Ease(t), 0) / height
		})
		uikit.SettingsChildRows(autoCheckSig.Get, a.PresenceMotion(uikit.RevealPhases, &tr), func() {
			uikit.SettingsSwitchDisabled("auto-download-updates", autoDownloadSig,
				locales.UpdatesAutoDownloadTitle(), downloadHelp, downloadOff).OnChange(func() {
				on := autoDownloadSig.Peek()
				next := a.Settings()
				next.AutoDownloadUpdates = on
				a.Form().Draft.AutoDownloadUpdates = on
				a.Actions().ApplySettings(next)
				a.Sync()
			})
		})
	})
	preSig := ui.NewSignal(a.Settings().IncludePrereleases)
	ui.Watch(func() bool {
		_ = a.RuntimeSettings()
		return a.Settings().IncludePrereleases
	}, func(v, _ bool) {
		preSig.Set(v)
	})
	uikit.SettingsSwitch("include-prereleases", preSig,
		locales.UpdatesPrereleasesTitle(),
		locales.UpdatesPrereleasesHelp()).OnChange(func() {
		on := preSig.Peek()
		next := a.Settings()
		next.IncludePrereleases = on
		a.Form().Draft.IncludePrereleases = on
		a.Actions().ApplySettings(next)
		a.Sync()
	})
}

func (a View) updateStatusCard(u *updater.Updater) {
	c := ui.Current()
	version := buildinfo.Get().Version
	if u != nil && u.Current != "" {
		version = u.Current
	}
	title := "AMDL " + updater.DisplayVersion(version)

	if u == nil {
		updateRow(updateGlyphIdle, title, locales.UpdatesReady(), func() {
			uikit.Button(uikit.ButtonPlain, locales.ActionReleases(), nil).OnClick(func() {
				a.Actions().OpenURL(updater.ReleaseURL(updater.DefaultRepo, ""))
			})
		})
		return
	}

	switch u.State {
	case updater.PhaseChecking:
		slow := a.Waited(true, u.CheckedSince)
		status := locales.UpdatesChecking()
		label := locales.UpdatesCheckingShort()
		glyph := updateGlyphSpin
		if !slow {
			status = locales.UpdatesReady()
			label = locales.UpdatesCheckNow()
			glyph = updateGlyphIdle
		}
		updateRow(glyph, title, status, func() {
			uikit.ButtonRooms(uikit.ButtonPlain, label, nil, true, locales.UpdatesCheckNow(), locales.UpdatesCheckingShort())
		})

	case updater.PhaseUpToDate:
		status := locales.UpdatesUpToDate()
		if !u.CheckedAt.IsZero() {
			if c.Now().Sub(u.CheckedAt) < time.Minute {
				status = locales.UpdatesUpToDateJustNow()
			} else {
				status = locales.UpdatesUpToDateAt(format.Clock(u.CheckedAt))
			}
		}
		updateRow(updateGlyphOK, title, status, func() {
			uikit.ButtonRooms(uikit.ButtonPlain, locales.UpdatesCheckNow(), nil, false, locales.UpdatesCheckNow(), locales.UpdatesCheckingShort()).OnClick(func() {
				u.CheckNow()
				a.Sync()
			})
		})

	case updater.PhaseAvailable:
		rel := u.Available
		ver := ""
		level := updater.LevelStandard
		manualOnly := false
		if rel != nil {
			ver = rel.Version
			level = rel.EffectiveLevel()
			manualOnly = rel.RequiresManualInstall()
		}
		skipped := ver != "" && strings.TrimPrefix(strings.TrimSpace(a.Settings().SkippedVersion), "v") == ver
		autoBlocked := u.AutoInstallBlocked || (a.Settings().AutoDownloadUpdates && u.CanInstall && manualOnly)
		var status string
		switch {
		case skipped && !u.CanInstall:
			status = locales.UpdatesAvailableSkippedManual(ver)
		case skipped:
			status = locales.UpdatesAvailableSkipped(ver)
		case level == updater.LevelBreaking && autoBlocked:
			status = locales.UpdatesAvailableBreakingAutoPaused(ver)
		case level == updater.LevelBreaking:
			status = locales.UpdatesAvailableBreaking(ver)
		case !u.CanInstall:
			status = locales.UpdatesAvailableManual(ver)
		case level == updater.LevelImportant:
			status = locales.UpdatesAvailableImportant(ver)
		default:
			status = locales.UpdatesAvailable(ver)
		}
		glyph := updateGlyphNew
		var badge func()
		switch level {
		case updater.LevelBreaking:
			glyph = updateGlyphWarn
			badge = func() { setupupgrade.ReleaseLevelPill(updater.LevelBreaking).Style(style.NoShrink(true)) }
		case updater.LevelImportant:
			badge = func() { setupupgrade.ReleaseLevelPill(updater.LevelImportant).Style(style.NoShrink(true)) }
		}
		updateRowBadge(glyph, title, badge, status, func() {
			if u.CanInstall && rel != nil && rel.Install != nil {
				if manualOnly {
					btn := uikit.Button(uikit.ButtonPrimary, locales.UpdatesReviewAndInstall(), uitheme.IcWarn)
					if level == updater.LevelBreaking {
						btn.Style(style.Background(uitheme.AdaptiveInk.Bad))
					}
					btn.OnClick(a.OpenUpdateNotes)
				} else {
					uikit.Button(uikit.ButtonPrimary, locales.UpdatesInstall(), nil).OnClick(func() {
						u.Install()
						a.Sync()
					})
					uikit.Button(uikit.ButtonPlain, locales.ActionReleaseNotes(), nil).OnClick(a.OpenUpdateNotes)
				}
			} else {
				uikit.Button(uikit.ButtonPrimary, locales.ActionReleaseNotes(), nil).OnClick(a.OpenUpdateNotes)
			}
			if ver != "" && !skipped {
				uikit.Button(uikit.ButtonGhost, locales.ActionSkip(), nil).OnClick(func() {
					next := a.Settings()
					next.SkippedVersion = ver
					a.Form().Draft.SkippedVersion = ver
					a.Actions().ApplySettings(next)
					a.Sync()
				})
			}
		})

	case updater.PhaseDownloading:
		ver := ""
		if u.Available != nil {
			ver = u.Available.Version
		}
		updateRowFn(updateGlyphSpin, title, func() string {
			_ = a.RevUpdater().Get()
			if u.Total > 0 {
				return locales.UpdatesDownloadingProgress(ver, format.Bytes(u.Downloaded), format.Bytes(u.Total))
			}
			return locales.UpdatesDownloading(ver)
		}, func() {
			uikit.Button(uikit.ButtonGhost, locales.ActionCancel(), nil).OnClick(func() {
				u.Cancel()
				a.Sync()
			})
		})

	case updater.PhaseReadyToRestart:
		status := locales.UpdatesInstalledRestart(u.Installed)
		updateRow(updateGlyphOK, title, status, func() {
			uikit.Button(uikit.ButtonPrimary, locales.UpdatesRestartNow(), nil).OnClick(func() {
				u.Restart()
				a.Sync()
			})
			if u.Available != nil {
				uikit.Button(uikit.ButtonPlain, locales.ActionReleaseNotes(), nil).OnClick(a.OpenUpdateNotes)
			}
		})

	case updater.PhaseFailed:
		status := u.Err
		if status == "" {
			status = locales.UpdatesCheckFailed()
		}
		updateRow(updateGlyphBad, title, status, func() {
			switch {
			case u.Available != nil && u.CanInstall && u.Available.Install != nil:
				uikit.Button(uikit.ButtonPlain, locales.ActionTryAgain(), nil).OnClick(func() {
					u.Install()
					a.Sync()
				})
			case u.CanCheck():
				uikit.Button(uikit.ButtonPlain, locales.ActionTryAgain(), nil).OnClick(func() {
					u.CheckNow()
					a.Sync()
				})
			}
			uikit.Button(uikit.ButtonGhost, locales.ActionReleases(), nil).OnClick(func() {
				a.Actions().OpenURL(u.ReleaseURL())
			})
		})

	default: // PhaseIdle
		var status string
		switch {
		case u.Demo:
			status = locales.UpdatesDemoUnavailable()
		case u.IsDev():
			status = locales.UpdatesDevUnavailable()
		case !u.CanInstall:
			status = locales.UpdatesReadOnlyFolder()
		default:
			status = locales.UpdatesReady()
		}
		updateRow(updateGlyphIdle, title, status, func() {
			if u.CanCheck() {
				uikit.ButtonRooms(uikit.ButtonPlain, locales.UpdatesCheckNow(), nil, false, locales.UpdatesCheckNow(), locales.UpdatesCheckingShort()).OnClick(func() {
					u.CheckNow()
					a.Sync()
				})
			} else {
				uikit.Button(uikit.ButtonPlain, locales.ActionReleases(), nil).OnClick(func() {
					a.Actions().OpenURL(u.ReleaseURL())
				})
			}
		})
	}
}

type updateGlyphKind int

const (
	updateGlyphIdle updateGlyphKind = iota
	updateGlyphSpin
	updateGlyphOK
	updateGlyphNew
	updateGlyphWarn
	updateGlyphBad
)

func updateRow(kind updateGlyphKind, title, status string, action func()) {
	updateRowBadge(kind, title, nil, status, action)
}

func updateRowBadge(kind updateGlyphKind, title string, badge func(), status string, action func()) {
	var statusFn func() string
	if status != "" {
		statusFn = func() string { return status }
	}
	updateRowFnBadge(kind, title, badge, statusFn, action)
}

func updateRowFn(kind updateGlyphKind, title string, statusFn func() string, action func()) {
	updateRowFnBadge(kind, title, nil, statusFn, action)
}

func updateRowFnBadge(kind updateGlyphKind, title string, badge func(), statusFn func() string, action func()) {
	renderGlyph := func() {
		box := ui.Box().Style(style.Width(20), style.Height(20), style.Radius(uitheme.RadiusFull), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true))
		switch kind {
		case updateGlyphOK:
			box.Style(style.Background(uitheme.AdaptiveInk.OK)).Children(func() {
				ui.Icon(uitheme.IcCheck).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Raise))
			})
		case updateGlyphNew:
			box.Style(style.Background(uitheme.AdaptiveInk.Accent)).Children(func() {
				ui.Icon(uitheme.IcDown).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.AccentInk))
			})
		case updateGlyphWarn:
			box.Style(style.Background(uitheme.AdaptiveInk.Bad)).Children(func() {
				ui.Icon(uitheme.IcWarn).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Raise))
			})
		case updateGlyphBad:
			box.Style(style.Background(uitheme.AdaptiveInk.Bad)).Children(func() {
				ui.Icon(uitheme.IcCross).Style(style.FontSize(11), style.TextColor(uitheme.AdaptiveInk.Raise))
			})
		case updateGlyphSpin:
			box.Children(func() {
				ui.Spinner().Style(style.FontSize(18), style.TextColor(uitheme.AdaptiveInk.Accent))
			})
		default:
			box.Style(style.BorderWidth(2), style.BorderColor(uitheme.AdaptiveInk.Line2))
		}
	}
	renderText := func(stacked bool) {
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			if badge != nil {
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ui.Text(title).Style(style.FontSize(13.5), style.FontWeight(600), style.SingleLine(!stacked))
					badge()
				})
			} else {
				ui.Text(title).Style(style.FontSize(13.5), style.FontWeight(600), style.SingleLine(!stacked))
			}
			if statusFn != nil {
				attrs := []style.Attr{style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Faint), style.LineHeight(1.4)}
				if kind != updateGlyphBad {
					if stacked {
						attrs = append(attrs, style.SingleLine(false))
					} else {
						attrs = append(attrs, uikit.SettingsHelpTextStyle())
					}
				}
				ui.Text(statusFn).TooltipTruncated().Style(attrs...)
			}
		})
	}
	ui.DynamicOn(uikit.SettingsRowStacked, func(stacked bool) {
		if stacked {
			ui.Column().Style(style.Width(style.Fill), style.Padding(12, 16), style.Gap(10)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center)).Children(func() {
					renderGlyph()
					renderText(true)
				})
				if action != nil {
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center), style.Justify(style.End)).Children(action)
				}
			})
			return
		}
		ui.Row().Style(style.Padding(12, 16), style.Gap(12), style.Align(style.Center)).Children(func() {
			renderGlyph()
			renderText(false)
			if action != nil {
				action()
			}
		})
	})
}
