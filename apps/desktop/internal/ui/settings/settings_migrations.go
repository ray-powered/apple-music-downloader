package settings

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/region"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

type wrapperImportState struct {
	busy    bool
	done    bool
	label   string
	Warning string
	errText string
}

// migrationsSettings renders the dedicated Settings -> Migrations section
// hosting all backend-registered upgrade & migration tools (plus local
// Wrapper / Native Lite account import on the embedded desktop backend) as
// hairline-separated rows inside one calm card.
func (a View) migrationsSettings() {
	ui.Effect(func() {
		_ = a.RevConn().Get()
		_ = a.RevServer().Get()
		if a.Store().Client() != nil && a.Store().Upgrades.NeedsLoad() {
			a.Store().LoadUpgrades(nil)
		}
	})

	ui.Column().Style(style.Gap(12)).Children(func() {
		ui.Text(func() string {
			_ = a.RevServer().Get()
			_ = a.RuntimeSettings()
			if a.canManageLocalCredentials() {
				return locales.SettingsMigrationsSub()
			}
			return locales.SettingsMigrationsRemoteSub()
		}).Style(style.FontSize(12.5), style.TextColor(uitheme.AdaptiveInk.Muted), style.LineHeight(1.45))

		uikit.SettingsGroup("settings-migrations-card", func() {
			a.migrationSettingsRow(client.UpgradeToolFaststartM4A)
			a.migrationSettingsRow(client.UpgradeToolALACToFLAC)
			ui.Show(func() bool {
				_ = a.RevConfig().Get()
				_ = a.RevServer().Get()
				if a.AlacRemoteRepairActive() {
					return true
				}
				if t := a.UpgradeTool(client.UpgradeToolALACRepair); t != nil {
					return t.State == client.UpgradeStateRunning || t.State == client.UpgradeStateScanning
				}
				return false
			}, func() {
				a.migrationSettingsRow(client.UpgradeToolALACRepair)
			})
			ui.Show(func() bool {
				_ = a.RevServer().Get()
				_ = a.RuntimeSettings()
				return a.canManageLocalCredentials()
			}, func() {
				a.migrationWrapperRow()
			})
		})

		ui.DynamicOn(func() wrapperImportNotice {
			_ = a.RevServer().Get()
			_ = a.RuntimeSettings()
			if !a.canManageLocalCredentials() {
				return wrapperImportNotice{}
			}
			st := a.Form().WrapperImport
			if st.errText != "" {
				return wrapperImportNotice{text: st.errText, danger: true}
			}
			if st.Warning != "" {
				return wrapperImportNotice{text: st.Warning}
			}
			return wrapperImportNotice{}
		}, func(n wrapperImportNotice) {
			if n.text == "" {
				return
			}
			icColor := uitheme.AdaptiveInk.Warn
			if n.danger {
				icColor = uitheme.AdaptiveInk.Bad
			}
			ui.Row().Key("settings-migration-wrapper-notice").Style(
				style.Width(style.Fill), style.Padding(2, 4), style.Gap(8),
				style.Align(style.Center),
				a.RevealMotion(),
			).Children(func() {
				ui.Icon(uitheme.IcWarn).Style(style.FontSize(14), style.TextColor(icColor), style.NoShrink(true))
				ui.Text(n.text).Style(
					style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted),
					style.LineHeight(1.45), style.Grow(1), style.Shrink(1), style.MinWidth(0),
				)
			})
		})
	})
}

type wrapperImportNotice struct {
	text   string
	danger bool
}

func (a View) startWrapperDirImport() {
	if !a.canManageLocalCredentials() || a.Form().WrapperImport.busy {
		return
	}
	a.Form().WrapperImport.busy = true
	a.Form().WrapperImport.errText = ""
	a.Form().WrapperImport.Warning = ""
	a.Sync()

	var handle func(res AccountImportResult)
	handle = func(res AccountImportResult) {
		a.Form().WrapperImport.busy = false
		switch {
		case res.Cancelled:
			a.Sync()
			return
		case res.Err != "":
			a.Form().WrapperImport.done = false
			a.Form().WrapperImport.label = ""
			a.Form().WrapperImport.Warning = ""
			a.Form().WrapperImport.errText = res.Err
			a.Sync()
		case res.Exists && res.RetryOverwrite != nil:
			retry := res.RetryOverwrite
			a.Sync()
			a.OpenConfirm(&uikit.PendingChange{
				Open:   true,
				Danger: true,
				Verb:   locales.ActionOverwrite(),
				Title:  locales.AccountImportOverwriteTitle(),
				Body:   locales.AccountImportOverwriteBody(),
				Apply: func() {
					a.Form().WrapperImport.busy = true
					a.Form().WrapperImport.errText = ""
					a.Sync()
					retry(handle)
				},
			})
		default:
			lbl := region.Label(res.AccountName, res.Region, res.AccountID)
			a.Form().WrapperImport.done = true
			a.Form().WrapperImport.label = lbl
			a.Form().WrapperImport.errText = ""
			a.Form().WrapperImport.Warning = ""
			for _, w := range res.Warnings {
				if strings.Contains(strings.ToLower(w), "expired") {
					a.Form().WrapperImport.Warning = locales.MigrationWrapperExpiredHint()
					break
				}
			}
			a.Store().AccountNotice(locales.AccountImportSuccess(lbl), false)
			a.Sync()
		}
	}
	a.Actions().ImportWrapperDir(handle)
}

func (a View) migrationWrapperRow() {
	renderIcon := func() {
		ui.DynamicOn(func() string {
			_ = a.RevServer().Get()
			st := a.Form().WrapperImport
			switch {
			case st.busy:
				return "busy"
			case st.errText != "":
				return "err"
			case st.done:
				return "done"
			default:
				return "idle"
			}
		}, func(state string) {
			var bg, fg style.Color
			var ic *ui.SVG
			switch state {
			case "done":
				bg, fg, ic = uitheme.AdaptiveInk.OKSoft, uitheme.AdaptiveInk.OK, uitheme.IcCheck
			case "err":
				bg, fg, ic = uitheme.AdaptiveInk.BadSoft, uitheme.AdaptiveInk.Bad, uitheme.IcWarn
			case "busy":
				bg = uitheme.AdaptiveInk.AccentSoft
			default:
				bg, fg, ic = uitheme.AdaptiveInk.AccentSoft, uitheme.AdaptiveInk.Accent, uitheme.IcPerson
			}
			uikit.IconWell(36, bg).Children(func() {
				if ic == nil {
					ui.Spinner().Style(style.FontSize(16), style.TextColor(uitheme.AdaptiveInk.Accent))
				} else {
					ui.Icon(ic).Style(style.FontSize(16), style.TextColor(fg))
				}
			})
		})
	}
	renderText := func(stacked bool) {
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Text(locales.MigrationWrapperTitle()).Style(
				style.FontSize(13.5), style.FontWeight(600),
				style.SingleLine(!stacked), style.Ellipsis("…"),
			)
			subStyle := uikit.SettingsHelpTextStyle()
			if stacked {
				subStyle = style.Of(style.SingleLine(false), style.LineHeight(1.4))
			}
			ui.Text(locales.MigrationWrapperSub()).TooltipTruncated().Style(
				style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted), subStyle,
			)
		})
	}
	renderStat := func() {
		ui.Show(func() bool {
			_ = a.RevServer().Get()
			return a.Form().WrapperImport.done && a.Form().WrapperImport.label != ""
		}, func() {
			ui.Text(func() string {
				_ = a.RevServer().Get()
				return locales.MigrationWrapperImported(a.Form().WrapperImport.label)
			}).Style(
				uikit.MetaStyle(12), style.FontWeight(600),
				style.SingleLine(true), style.NoShrink(true),
				style.TextColor(uitheme.AdaptiveInk.OK),
			)
		})
	}
	renderAction := func() {
		ui.DynamicOn(func() bool {
			_ = a.RevServer().Get()
			return a.Form().WrapperImport.busy
		}, func(busy bool) {
			lbl, room := locales.MigrationWrapperAction(), locales.MigrationWrapperImporting()
			if busy {
				lbl, room = room, lbl
			}
			uikit.ButtonRoom(uikit.ButtonPlain, lbl, room, nil, busy).Key("settings-migration-wrapper-btn").Style(style.NoShrink(true)).OnClick(func() {
				a.startWrapperDirImport()
			})
		})
	}

	ui.DynamicOn(uikit.SettingsRowStacked, func(stacked bool) {
		if stacked {
			ui.Column().Key("settings-migration-wrapper-import").Style(
				style.Width(style.Fill), style.Padding(12, 0), style.Gap(10),
			).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Start)).Children(func() {
					renderIcon()
					renderText(true)
				})
				ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
					renderStat()
					ui.Spacer()
					renderAction()
				})
			})
			return
		}
		ui.Row().Key("settings-migration-wrapper-import").Style(
			style.MinHeight(60), style.Padding(10, 0), style.Gap(14), style.Align(style.Center),
		).Children(func() {
			renderIcon()
			renderText(false)
			renderStat()
			renderAction()
		})
	})
}

func (a View) migrationSettingsRow(toolID string) {
	title := locales.UpgradeFaststartTitle()
	idleIcon := uitheme.IcBolt
	switch toolID {
	case client.UpgradeToolALACToFLAC:
		title = locales.UpgradeFLACTitle()
		idleIcon = uitheme.IcNote
	case client.UpgradeToolALACRepair:
		title = locales.SettingsALACRepairTitle()
		idleIcon = uitheme.IcShield
	}

	renderIcon := func() {
		ui.DynamicOn(func() string {
			_ = a.RevServer().Get()
			if t := a.UpgradeTool(toolID); t != nil {
				if t.State == client.UpgradeStateIdle && t.Probe != nil && t.Probe.Actionable == 0 && t.Probe.Scanned > 0 {
					return client.UpgradeStateDone
				}
				return t.State
			}
			return client.UpgradeStateIdle
		}, func(st string) {
			var bg, fg style.Color
			var ic *ui.SVG
			switch st {
			case client.UpgradeStateDone:
				bg, fg, ic = uitheme.AdaptiveInk.OKSoft, uitheme.AdaptiveInk.OK, uitheme.IcCheck
			case client.UpgradeStateFailed:
				bg, fg, ic = uitheme.AdaptiveInk.BadSoft, uitheme.AdaptiveInk.Bad, uitheme.IcWarn
			case client.UpgradeStateScanning, client.UpgradeStateRunning:
				bg = uitheme.AdaptiveInk.AccentSoft
			default:
				bg, fg, ic = uitheme.AdaptiveInk.AccentSoft, uitheme.AdaptiveInk.Accent, idleIcon
			}
			uikit.IconWell(36, bg).Children(func() {
				if ic == nil {
					ui.Spinner().Style(style.FontSize(16), style.TextColor(uitheme.AdaptiveInk.Accent))
				} else {
					ui.Icon(ic).Style(style.FontSize(16), style.TextColor(fg))
				}
			})
		})
	}
	renderText := func(stacked bool) {
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Text(func() string {
				_ = a.RevServer().Get()
				if a.UpgradeTool(toolID).PaddingOnly() {
					return locales.UpgradeTagTitle() + " · " + locales.UpgradeTagOptional()
				}
				return title
			}).Style(style.FontSize(13.5), style.FontWeight(600), style.SingleLine(!stacked), style.Ellipsis("…"))
			subStyle := uikit.SettingsHelpTextStyle()
			if stacked {
				subStyle = style.Of(style.SingleLine(false), style.LineHeight(1.4))
			}
			ui.Text(func() string {
				_ = a.RevServer().Get()
				if t := a.UpgradeTool(toolID); toolID == client.UpgradeToolFaststartM4A && t != nil && t.Probe == nil && t.State == client.UpgradeStateIdle && a.SupportsTagPadding() && a.AlreadyOfferedFaststart() {
					return locales.UpgradeFaststartCompareNewCaption()
				}
				return a.ToolSubText(toolID)
			}).TooltipTruncated().Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted), subStyle)
		})
	}
	renderStat := func() {
		ui.Show(func() bool {
			_ = a.RevServer().Get()
			return a.ToolStatText(toolID) != ""
		}, func() {
			ui.Text(func() string {
				_ = a.RevServer().Get()
				return a.ToolStatText(toolID)
			}).Style(
				uikit.MetaStyle(12), style.FontWeight(600),
				style.SingleLine(true), style.NoShrink(true),
				style.TextColor(func() style.Color {
					_ = a.RevServer().Get()
					return a.ToolStatColor(toolID)
				}),
			)
		})
	}
	renderAction := func() {
		ui.DynamicOn(func() bool {
			_ = a.RevServer().Get()
			t := a.UpgradeTool(toolID)
			return t != nil && (t.State == client.UpgradeStateRunning || t.State == client.UpgradeStateScanning)
		}, func(active bool) {
			lbl, room := locales.SettingsMigrationsOpenGuide(), locales.SettingsMigrationsViewProgress()
			if active {
				lbl, room = room, lbl
			}
			retKey := "settings-migration-" + toolID
			btn := uikit.ButtonRoom(uikit.ButtonPlain, lbl, room, nil, false).Style(style.NoShrink(true))
			a.BindReturnFocus(retKey, btn)
			btn.OnClick(func() {
				a.RememberSetupReturn(retKey, btn.FocusVisible())
				a.OpenUpgradeToolGuide(toolID, false)
			})
		})
	}

	ui.DynamicOn(uikit.SettingsRowStacked, func(stacked bool) {
		if stacked {
			ui.Column().Key("settings-migration-"+toolID).Style(
				style.Width(style.Fill), style.Padding(12, 0), style.Gap(10),
			).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Start)).Children(func() {
					renderIcon()
					renderText(true)
				})
				ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
					renderStat()
					ui.Spacer()
					renderAction()
				})
			})
			return
		}
		ui.Row().Key("settings-migration-"+toolID).Style(
			style.MinHeight(60), style.Padding(10, 0), style.Gap(14), style.Align(style.Center),
		).Children(func() {
			renderIcon()
			renderText(false)
			renderStat()
			renderAction()
		})
	})
}
