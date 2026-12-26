package ui

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

func (a *App) controlOff(f *configField) func() bool {
	return func() bool {
		_ = a.sig.revConfig.Get()
		if f.section == "music_video" {
			_ = a.sig.revDRM.Get()
		}
		if f.key == "wrapper.max_requests_per_second" {
			_ = a.sig.revServer.Get()
		}
		return a.fieldOff(f) || a.Store.Config.LockedBy(f.key) != ""
	}
}

func (a *App) groupHeading(title string, fields []*configField) {
	c := ui.Current()
	ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
		uikit.SettingsHeading(title).Style(style.Grow(1))
		ui.Show(func() bool {
			_ = a.sig.revConfig.Get()
			for _, field := range fields {
				if elapsed, saving := a.Store.Config.SavingFor(field.key, c.Now()); saving && a.waited(true, c.Now().Add(-elapsed)) {
					return true
				}
			}
			return false
		}, func() {
			ui.Text(locales.FieldSaving()).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Faint), style.NoShrink(true))
		})
	})
}

// The first dependent field determines visibility for the whole branch.
// Keep its controls mounted while any applicable output remains selected.
func (a *App) dependentFields(group string, fields []*configField, firstChild string) {
	split := slices.IndexFunc(fields, func(f *configField) bool { return f.key == firstChild })
	uikit.SettingsGroupCard("fields-" + group).Children(func() {
		uikit.SettingsRows(func() {
			for _, f := range fields[:split] {
				a.fieldRow(f)
			}
		})
		a.settingsChildren(func() bool { return !a.fieldOff(fields[split]) }, func() {
			for _, f := range fields[split:] {
				a.childFieldRow(f)
			}
		})
	})
}

func fieldsByKey(fields []*configField) map[string]*configField {
	byKey := make(map[string]*configField, len(fields))
	for _, f := range fields {
		byKey[f.key] = f
	}
	return byKey
}

func (a *App) lyricsSettings(fields []*configField) {
	byKey := fieldsByKey(fields)
	files := byKey["download.lyrics_files"]
	timing := byKey["download.lyrics_file_timing"]
	a.groupHeading(fieldGroupLabel("Lyrics"), []*configField{files})
	uikit.SettingsGroupCard("fields-Lyrics").Children(func() {
		uikit.SettingsRows(func() {
			a.fieldRow(byKey["download.lyrics_timing"])
			a.fieldRow(byKey["download.lyrics_extras"])
			a.fieldRow(byKey["download.embed_lyrics"])
			// Show LRC last so its overrides follow it without changing the saved format order.
			uikit.SettingsRowInline(locales.FieldLyricsTTML(), nil, func() { a.lyricsSwitch(files, "ttml", locales.FieldLyricsTTML()) })
			uikit.SettingsRowInline(locales.FieldLyricsLRC(), nil, func() { a.lyricsSwitch(files, "lrc", locales.FieldLyricsLRC()) })
		})
		a.settingsChildren(func() bool { return !a.fieldOff(timing) }, func() {
			a.childFieldRow(timing)
			a.childFieldRow(byKey["download.lyrics_file_extras"])
		})
	})
	a.groupFieldStatus([]*configField{files})
}

// Surface a shared file lock or save failure once, even when it affects both switches.
func (a *App) groupFieldStatus(fields []*configField) {
	for _, f := range fields {
		ui.DynamicOn(func() string {
			_ = a.sig.revConfig.Get()
			return a.Store.Config.LockedBy(f.key)
		}, func(src string) {
			if src != "" {
				ui.Row().Style(style.Gap(8), style.Align(style.Center), a.revealMotion()).Children(func() {
					ui.Text(f.Label()).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Muted))
					lockChip(src)
				})
			}
		})
		errMsg := func() string {
			_ = a.sig.revConfig.Get()
			_ = a.sig.revSettingsForm.Get()
			if msg := a.set.edit.errs[f.key]; msg != "" {
				return msg
			}
			return a.Store.Config.Failed[f.key]
		}
		ui.Show(func() bool { return errMsg() != "" }, func() {
			ui.Text(func() string { return f.Label() + " · " + errMsg() }).Style(style.FontSize(12), style.TextColor(adaptiveInk.Bad), a.revealMotion())
		})
	}
}

func (a *App) codecSettings(fields []*configField) {
	order, fallback := fields[0], fields[1]
	ui.Column().Style(style.Padding(12, 0), style.Gap(10)).Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(order.Label()).Style(style.FontSize(13), style.FontWeight(600), style.Grow(1))
			ui.Text(func() string {
				if a.configVal(fallback.key) == false {
					return locales.FieldFirstOnly()
				}
				return locales.FieldFallback()
			}).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted))
			a.fieldControl(fallback, a.controlOff(fallback))
		})
		a.orderField(order, a.controlOff(order))
		a.groupFieldStatus(fields)
	})
}

func (a *App) alacRemoteRepairEnabled() bool {
	on, _ := a.configVal("download.alac_repair_remote_enabled").(bool)
	return on
}

// alacRemoteRepairActive reports whether remote v2 exact ALAC repair is both
// opted in (under CheckIntegrity) and configured with a non-empty endpoint URL.
func (a *App) alacRemoteRepairActive() bool {
	checkOn, _ := a.configVal("download.check_integrity").(bool)
	if !checkOn || !a.alacRemoteRepairEnabled() {
		return false
	}
	return strings.TrimSpace(uikit.ValueText(a.configVal("download.alac_repair_remote_url"))) != ""
}

// integritySettings renders Plan A for the Integrity card:
//   - Top switch: download.check_integrity
//   - 1st-level branch (when check_integrity is on):
//   - ALAC frame repair mode dropdown (none / end_only / conceal / remote)
//   - 2nd-level branch (only when remote is selected):
//   - Repair service URL (with inline Test button)
//   - Access token (with reveal eye)
//   - Local fallback when unrepairable (end_only / conceal / none)
//   - Write AlacBroken tag switch
func (a *App) integritySettings(fields []*configField) {
	byKey := fieldsByKey(fields)
	checkField := byKey["download.check_integrity"]
	escapeField := byKey["download.alac_escape_repair"]
	urlField := byKey["download.alac_repair_remote_url"]
	tokField := byKey["download.alac_repair_remote_token"]
	markField := byKey["download.alac_repair_remote_mark"]
	brokenField := byKey[disabledTagsConfigKey]

	uikit.SettingsGroupCard("fields-Integrity").Children(func() {
		uikit.SettingsRows(func() {
			if checkField != nil {
				a.fieldRow(checkField)
			}
		})
		a.settingsChildren(func() bool {
			_ = a.sig.revConfig.Get()
			on, _ := a.configVal("download.check_integrity").(bool)
			return on
		}, func() {
			if escapeField != nil {
				a.alacRepairModeRow(escapeField)
				a.settingsChildren(func() bool {
					_ = a.sig.revConfig.Get()
					return a.alacRemoteRepairEnabled()
				}, func() {
					if urlField != nil {
						a.childFieldRow(urlField)
					}
					if tokField != nil {
						a.childFieldRow(tokField)
					}
					a.alacFallbackRow(escapeField)
					if markField != nil {
						a.childFieldRow(markField)
					}
				})
			}
			if brokenField != nil {
				a.childFieldRow(brokenField)
			}
		})
	})

	// Calm prompt banner below Integrity card once remote repair is active.
	a.alacRepairPromptBanner()
}

func (a *App) alacRepairModeRow(escapeField *configField) {
	choices := []settingsChoice{
		{Value: "none", Label: locales.FieldOptALACEscapeNone()},
		{Value: "end_only", Label: locales.FieldOptALACEscapeEndOnly()},
		{Value: "conceal", Label: locales.FieldOptALACEscapeConceal()},
		{Value: "remote", Label: locales.FieldOptALACEscapeRemote()},
	}
	width := float32(settingsChoiceWidth)
	for _, ch := range choices {
		labelW := ui.ShapeText(ch.Label, style.FontSize(12.5), 0).Width
		width = max(width, float32(math.Ceil(float64(labelW)))+2*fieldPadX+8+12+2)
	}
	computeCur := func() string {
		_ = a.sig.revConfig.Get()
		if a.alacRemoteRepairEnabled() {
			return "remote"
		}
		v := uikit.ValueText(a.configVal(escapeField.key))
		if v == "" {
			return "end_only"
		}
		return v
	}
	helpFn := func() string {
		switch computeCur() {
		case "remote":
			return locales.FieldALACEscapeRepairHelpRemote()
		case "end_only":
			return locales.FieldALACEscapeRepairHelpEndOnly()
		case "conceal":
			return locales.FieldALACEscapeRepairHelpConceal()
		default:
			return locales.FieldALACEscapeRepairHelpNone()
		}
	}
	curSig := ui.NewSignal(ui.Untrack(computeCur))
	ui.Watch(computeCur, func(v, _ string) { curSig.Set(v) })

	off := func() bool {
		_ = a.sig.revConfig.Get()
		if a.fieldOff(escapeField) {
			return true
		}
		return a.Store.Config.LockedBy("download.alac_repair_remote_enabled") != "" &&
			a.Store.Config.LockedBy(escapeField.key) != ""
	}

	ui.Row().Key("row-alac-repair-mode").Style(
		style.Padding(8, 0), style.MinHeight(settingsRowHeight), style.Gap(12), style.Align(style.Center),
	).Children(func() {
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2), uikit.SettingsLabelOpacity(off)).Children(func() {
			ui.Text(escapeField.Label()).Style(uikit.ChildLabel())
			uikit.SettingsHelp(helpFn)
		})
		trigger := uikit.SettingsSelect("alac-repair-mode", escapeField.Label(), width, curSig, choices).Disabled(off)
		trigger.OnChange(func() {
			chosen := curSig.Peek()
			if chosen == "remote" {
				a.Store.SetConfig("download.alac_repair_remote_enabled", true)
			} else {
				a.Store.SetConfig("download.alac_repair_remote_enabled", false)
				a.Store.SetConfig(escapeField.key, chosen)
			}
			a.Sync()
		})
	})
}

func (a *App) alacFallbackRow(escapeField *configField) {
	choices := []settingsChoice{
		{Value: "end_only", Label: locales.FieldOptALACEscapeEndOnly()},
		{Value: "conceal", Label: locales.FieldOptALACEscapeConceal()},
		{Value: "none", Label: locales.FieldOptALACEscapeNone()},
	}
	width := float32(settingsChoiceWidth)
	for _, ch := range choices {
		labelW := ui.ShapeText(ch.Label, style.FontSize(12.5), 0).Width
		width = max(width, float32(math.Ceil(float64(labelW)))+2*fieldPadX+8+12+2)
	}
	computeCur := func() string {
		_ = a.sig.revConfig.Get()
		v := uikit.ValueText(a.configVal(escapeField.key))
		if v == "" {
			return "end_only"
		}
		return v
	}
	curSig := ui.NewSignal(ui.Untrack(computeCur))
	ui.Watch(computeCur, func(v, _ string) { curSig.Set(v) })
	off := a.controlOff(escapeField)

	ui.Row().Key("row-alac-repair-fallback").Style(
		style.Padding(8, 0), style.MinHeight(settingsRowHeight), style.Gap(12), style.Align(style.Center),
	).Children(func() {
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2), uikit.SettingsLabelOpacity(off)).Children(func() {
			ui.Text(locales.FieldALACRepairFallbackLabel()).Style(uikit.ChildLabel())
			uikit.SettingsHelp(locales.FieldALACRepairFallbackHelp)
		})
		trigger := uikit.SettingsSelect("alac-repair-fallback", locales.FieldALACRepairFallbackLabel(), width, curSig, choices).Disabled(off)
		trigger.OnChange(func() {
			a.Store.SetConfig(escapeField.key, curSig.Peek())
			a.Sync()
		})
	})
}

func (a *App) alacRepairPromptBanner() {
	ui.Show(func() bool {
		_ = a.sig.revConfig.Get()
		_ = a.sig.revServer.Get()
		_ = a.sig.revSettingsForm.Get()
		if !a.alacRemoteRepairActive() {
			return false
		}
		if t := a.upgradeTool(client.UpgradeToolALACRepair); t != nil && (t.State == client.UpgradeStateRunning || t.State == client.UpgradeStateScanning) {
			return true
		}
		return !a.set.alacRepairPromptDismissed
	}, func() {
		uikit.InlineBanner("alac-repair-prompt", bannerAccent,
			style.Padding(7, 10, 7, 11),
			a.settingsReveal(),
		).Children(func() {
			ui.Icon(icShield).Style(style.FontSize(13.5), style.TextColor(adaptiveInk.Accent), style.NoShrink(true))
			ui.Text(func() string {
				_ = a.sig.revServer.Get()
				if t := a.upgradeTool(client.UpgradeToolALACRepair); t != nil {
					if t.State == client.UpgradeStateRunning || t.State == client.UpgradeStateScanning {
						return locales.SettingsALACRepairRunning()
					}
					if t.Probe != nil && t.Probe.Actionable > 0 {
						return locales.SettingsALACRepairFound(strconv.Itoa(t.Probe.Actionable))
					}
				}
				return locales.SettingsALACRepairPrompt()
			}).Style(
				style.Grow(1), style.Shrink(1), style.MinWidth(0),
				style.FontSize(12), style.TextColor(adaptiveInk.Fg), style.LineHeight(1.45),
			)
			ui.DynamicOn(func() bool {
				_ = a.sig.revServer.Get()
				t := a.upgradeTool(client.UpgradeToolALACRepair)
				return t != nil && (t.State == client.UpgradeStateRunning || t.State == client.UpgradeStateScanning)
			}, func(active bool) {
				openLbl := locales.FieldFLACMigrateOpenGuide()
				progLbl := locales.SettingsMigrationsViewProgress()
				lbl := openLbl
				if active {
					lbl = progLbl
				}
				uikit.ButtonRooms(buttonPlain, lbl, nil, false, openLbl, progLbl).Key("open-alac-repair-guide").Style(
					style.Height(28), style.Padding(0, 10), style.NoShrink(true),
				).OnClick(func() {
					a.OpenUpgradeToolGuide(client.UpgradeToolALACRepair, false)
				})
				if !active {
					ui.ButtonBase().Key("dismiss-alac-repair-prompt").Label(locales.ActionClose()).Style(
						style.Width(26), style.Height(26), style.Radius(radiusInner),
						style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
						style.Cursor(style.CursorPointer), style.Hover(style.Background(adaptiveInk.Wash)),
					).OnClick(func() {
						a.set.alacRepairPromptDismissed = true
						a.Sync()
					}).Children(func() {
						ui.Icon(icCross).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted))
					})
				}
			})
		})
	})
}
