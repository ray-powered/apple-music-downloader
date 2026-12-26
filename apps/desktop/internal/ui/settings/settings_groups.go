package settings

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

func (a View) controlOff(f *ConfigField) func() bool {
	return func() bool {
		_ = a.RevConfig().Get()
		if f.section == "music_video" {
			_ = a.RevDRM().Get()
		}
		if f.Key == "wrapper.max_requests_per_second" {
			_ = a.RevServer().Get()
		}
		return a.FieldOff(f) || a.Store().Config.LockedBy(f.Key) != ""
	}
}

func (a View) GroupHeading(title string, fields []*ConfigField) {
	c := ui.Current()
	ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
		uikit.SettingsHeading(title).Style(style.Grow(1))
		ui.Show(func() bool {
			_ = a.RevConfig().Get()
			for _, field := range fields {
				if elapsed, saving := a.Store().Config.SavingFor(field.Key, c.Now()); saving && a.Waited(true, c.Now().Add(-elapsed)) {
					return true
				}
			}
			return false
		}, func() {
			ui.Text(locales.FieldSaving()).Style(style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.Faint), style.NoShrink(true))
		})
	})
}

// The first dependent field determines visibility for the whole branch.
// Keep its controls mounted while any applicable output remains selected.
func (a View) DependentFields(group string, fields []*ConfigField, firstChild string) {
	split := slices.IndexFunc(fields, func(f *ConfigField) bool { return f.Key == firstChild })
	uikit.SettingsGroupCard("fields-" + group).Children(func() {
		uikit.SettingsRows(func() {
			for _, f := range fields[:split] {
				a.FieldRow(f)
			}
		})
		a.SettingsChildren(func() bool { return !a.FieldOff(fields[split]) }, func() {
			for _, f := range fields[split:] {
				a.childFieldRow(f)
			}
		})
	})
}

func FieldsByKey(fields []*ConfigField) map[string]*ConfigField {
	byKey := make(map[string]*ConfigField, len(fields))
	for _, f := range fields {
		byKey[f.Key] = f
	}
	return byKey
}

func (a View) LyricsSettings(fields []*ConfigField) {
	byKey := FieldsByKey(fields)
	files := byKey["download.lyrics_files"]
	timing := byKey["download.lyrics_file_timing"]
	a.GroupHeading(FieldGroupLabel("Lyrics"), []*ConfigField{files})
	uikit.SettingsGroupCard("fields-Lyrics").Children(func() {
		uikit.SettingsRows(func() {
			a.FieldRow(byKey["download.lyrics_timing"])
			a.FieldRow(byKey["download.lyrics_extras"])
			a.FieldRow(byKey["download.embed_lyrics"])
			// Show LRC last so its overrides follow it without changing the saved format order.
			uikit.SettingsRowInline(locales.FieldLyricsTTML(), nil, func() { a.lyricsSwitch(files, "ttml", locales.FieldLyricsTTML()) })
			uikit.SettingsRowInline(locales.FieldLyricsLRC(), nil, func() { a.lyricsSwitch(files, "lrc", locales.FieldLyricsLRC()) })
		})
		a.SettingsChildren(func() bool { return !a.FieldOff(timing) }, func() {
			a.childFieldRow(timing)
			a.childFieldRow(byKey["download.lyrics_file_extras"])
		})
	})
	a.groupFieldStatus([]*ConfigField{files})
}

// Surface a shared file lock or save failure once, even when it affects both switches.
func (a View) groupFieldStatus(fields []*ConfigField) {
	for _, f := range fields {
		ui.DynamicOn(func() string {
			_ = a.RevConfig().Get()
			return a.Store().Config.LockedBy(f.Key)
		}, func(src string) {
			if src != "" {
				ui.Row().Style(style.Gap(8), style.Align(style.Center), a.RevealMotion()).Children(func() {
					ui.Text(f.Label()).Style(style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.Muted))
					lockChip(src)
				})
			}
		})
		errMsg := func() string {
			_ = a.RevConfig().Get()
			_ = a.RevSettingsForm().Get()
			if msg := a.Form().Edit.Errs[f.Key]; msg != "" {
				return msg
			}
			return a.Store().Config.Failed[f.Key]
		}
		ui.Show(func() bool { return errMsg() != "" }, func() {
			ui.Text(func() string { return f.Label() + " · " + errMsg() }).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Bad), a.RevealMotion())
		})
	}
}

func (a View) CodecSettings(fields []*ConfigField) {
	order, fallback := fields[0], fields[1]
	ui.Column().Style(style.Padding(12, 0), style.Gap(10)).Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(order.Label()).Style(style.FontSize(13), style.FontWeight(600), style.Grow(1))
			ui.Text(func() string {
				if a.ConfigVal(fallback.Key) == false {
					return locales.FieldFirstOnly()
				}
				return locales.FieldFallback()
			}).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted))
			a.fieldControl(fallback, a.controlOff(fallback))
		})
		a.orderField(order, a.controlOff(order))
		a.groupFieldStatus(fields)
	})
}

func (a View) alacRemoteRepairEnabled() bool {
	on, _ := a.ConfigVal("download.alac_repair_remote_enabled").(bool)
	return on
}

// AlacRemoteRepairActive reports whether remote v2 exact ALAC repair is both
// opted in (under CheckIntegrity) and configured with a non-empty endpoint URL.
func (a View) AlacRemoteRepairActive() bool {
	checkOn, _ := a.ConfigVal("download.check_integrity").(bool)
	if !checkOn || !a.alacRemoteRepairEnabled() {
		return false
	}
	return strings.TrimSpace(uikit.ValueText(a.ConfigVal("download.alac_repair_remote_url"))) != ""
}

// IntegritySettings renders Plan A for the Integrity card:
//   - Top switch: download.check_integrity
//   - 1st-level branch (when check_integrity is on):
//   - ALAC frame repair mode dropdown (none / end_only / conceal / remote)
//   - 2nd-level branch (only when remote is selected):
//   - Repair service URL (with inline Test button)
//   - Access token (with reveal eye)
//   - Local fallback when unrepairable (end_only / conceal / none)
//   - Write AlacBroken tag switch
func (a View) IntegritySettings(fields []*ConfigField) {
	byKey := FieldsByKey(fields)
	checkField := byKey["download.check_integrity"]
	escapeField := byKey["download.alac_escape_repair"]
	urlField := byKey["download.alac_repair_remote_url"]
	tokField := byKey["download.alac_repair_remote_token"]
	markField := byKey["download.alac_repair_remote_mark"]
	brokenField := byKey[disabledTagsConfigKey]

	uikit.SettingsGroupCard("fields-Integrity").Children(func() {
		uikit.SettingsRows(func() {
			if checkField != nil {
				a.FieldRow(checkField)
			}
		})
		a.SettingsChildren(func() bool {
			_ = a.RevConfig().Get()
			on, _ := a.ConfigVal("download.check_integrity").(bool)
			return on
		}, func() {
			if escapeField != nil {
				a.alacRepairModeRow(escapeField)
				a.SettingsChildren(func() bool {
					_ = a.RevConfig().Get()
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

func (a View) alacRepairModeRow(escapeField *ConfigField) {
	choices := []uikit.SettingsChoice{
		{Value: "none", Label: locales.FieldOptALACEscapeNone()},
		{Value: "end_only", Label: locales.FieldOptALACEscapeEndOnly()},
		{Value: "conceal", Label: locales.FieldOptALACEscapeConceal()},
		{Value: "remote", Label: locales.FieldOptALACEscapeRemote()},
	}
	width := float32(uikit.SettingsChoiceWidth)
	for _, ch := range choices {
		labelW := ui.ShapeText(ch.Label, style.FontSize(12.5), 0).Width
		width = max(width, float32(math.Ceil(float64(labelW)))+2*uikit.FieldPadX+8+12+2)
	}
	computeCur := func() string {
		_ = a.RevConfig().Get()
		if a.alacRemoteRepairEnabled() {
			return "remote"
		}
		v := uikit.ValueText(a.ConfigVal(escapeField.Key))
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
		_ = a.RevConfig().Get()
		if a.FieldOff(escapeField) {
			return true
		}
		return a.Store().Config.LockedBy("download.alac_repair_remote_enabled") != "" &&
			a.Store().Config.LockedBy(escapeField.Key) != ""
	}

	ui.Row().Key("row-alac-repair-mode").Style(
		style.Padding(8, 0), style.MinHeight(uikit.SettingsRowHeight), style.Gap(12), style.Align(style.Center),
	).Children(func() {
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2), uikit.SettingsLabelOpacity(off)).Children(func() {
			ui.Text(escapeField.Label()).Style(uikit.ChildLabel())
			uikit.SettingsHelp(helpFn)
		})
		trigger := uikit.SettingsSelect("alac-repair-mode", escapeField.Label(), width, curSig, choices).Disabled(off)
		trigger.OnChange(func() {
			chosen := curSig.Peek()
			if chosen == "remote" {
				a.Store().SetConfig("download.alac_repair_remote_enabled", true)
			} else {
				a.Store().SetConfig("download.alac_repair_remote_enabled", false)
				a.Store().SetConfig(escapeField.Key, chosen)
			}
			a.Sync()
		})
	})
}

func (a View) alacFallbackRow(escapeField *ConfigField) {
	choices := []uikit.SettingsChoice{
		{Value: "end_only", Label: locales.FieldOptALACEscapeEndOnly()},
		{Value: "conceal", Label: locales.FieldOptALACEscapeConceal()},
		{Value: "none", Label: locales.FieldOptALACEscapeNone()},
	}
	width := float32(uikit.SettingsChoiceWidth)
	for _, ch := range choices {
		labelW := ui.ShapeText(ch.Label, style.FontSize(12.5), 0).Width
		width = max(width, float32(math.Ceil(float64(labelW)))+2*uikit.FieldPadX+8+12+2)
	}
	computeCur := func() string {
		_ = a.RevConfig().Get()
		v := uikit.ValueText(a.ConfigVal(escapeField.Key))
		if v == "" {
			return "end_only"
		}
		return v
	}
	curSig := ui.NewSignal(ui.Untrack(computeCur))
	ui.Watch(computeCur, func(v, _ string) { curSig.Set(v) })
	off := a.controlOff(escapeField)

	ui.Row().Key("row-alac-repair-fallback").Style(
		style.Padding(8, 0), style.MinHeight(uikit.SettingsRowHeight), style.Gap(12), style.Align(style.Center),
	).Children(func() {
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2), uikit.SettingsLabelOpacity(off)).Children(func() {
			ui.Text(locales.FieldALACRepairFallbackLabel()).Style(uikit.ChildLabel())
			uikit.SettingsHelp(locales.FieldALACRepairFallbackHelp)
		})
		trigger := uikit.SettingsSelect("alac-repair-fallback", locales.FieldALACRepairFallbackLabel(), width, curSig, choices).Disabled(off)
		trigger.OnChange(func() {
			a.Store().SetConfig(escapeField.Key, curSig.Peek())
			a.Sync()
		})
	})
}

func (a View) alacRepairPromptBanner() {
	ui.Show(func() bool {
		_ = a.RevConfig().Get()
		_ = a.RevServer().Get()
		_ = a.RevSettingsForm().Get()
		if !a.AlacRemoteRepairActive() {
			return false
		}
		if t := a.UpgradeTool(client.UpgradeToolALACRepair); t != nil && (t.State == client.UpgradeStateRunning || t.State == client.UpgradeStateScanning) {
			return true
		}
		return !a.Form().alacRepairPromptDismissed
	}, func() {
		uikit.InlineBanner("alac-repair-prompt", uikit.BannerAccent,
			style.Padding(7, 10, 7, 11),
			a.SettingsReveal(),
		).Children(func() {
			ui.Icon(uitheme.IcShield).Style(style.FontSize(13.5), style.TextColor(uitheme.AdaptiveInk.Accent), style.NoShrink(true))
			ui.Text(func() string {
				_ = a.RevServer().Get()
				if t := a.UpgradeTool(client.UpgradeToolALACRepair); t != nil {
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
				style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Fg), style.LineHeight(1.45),
			)
			ui.DynamicOn(func() bool {
				_ = a.RevServer().Get()
				t := a.UpgradeTool(client.UpgradeToolALACRepair)
				return t != nil && (t.State == client.UpgradeStateRunning || t.State == client.UpgradeStateScanning)
			}, func(active bool) {
				openLbl := locales.FieldFLACMigrateOpenGuide()
				progLbl := locales.SettingsMigrationsViewProgress()
				lbl := openLbl
				if active {
					lbl = progLbl
				}
				uikit.ButtonRooms(uikit.ButtonPlain, lbl, nil, false, openLbl, progLbl).Key("open-alac-repair-guide").Style(
					style.Height(28), style.Padding(0, 10), style.NoShrink(true),
				).OnClick(func() {
					a.OpenUpgradeToolGuide(client.UpgradeToolALACRepair, false)
				})
				if !active {
					ui.ButtonBase().Key("dismiss-alac-repair-prompt").Label(locales.ActionClose()).Style(
						style.Width(26), style.Height(26), style.Radius(uitheme.RadiusInner),
						style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
						style.Cursor(style.CursorPointer), style.Hover(style.Background(uitheme.AdaptiveInk.Wash)),
					).OnClick(func() {
						a.Form().alacRepairPromptDismissed = true
						a.Sync()
					}).Children(func() {
						ui.Icon(uitheme.IcCross).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted))
					})
				}
			})
		})
	})
}
