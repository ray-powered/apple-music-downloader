package ui

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/region"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

type wrapperImportState struct {
	busy    bool
	done    bool
	label   string
	warning string
	errText string
}

// migrationsSettings renders the dedicated Settings -> Migrations section
// hosting all backend-registered upgrade & migration tools (plus local
// Wrapper / Native Lite account import on the embedded desktop backend) as
// hairline-separated rows inside one calm card.
func (a *App) migrationsSettings() {
	ui.Effect(func() {
		_ = a.sig.revConn.Get()
		_ = a.sig.revServer.Get()
		if a.Store.Client() != nil && a.Store.Upgrades.NeedsLoad() {
			a.Store.LoadUpgrades(nil)
		}
	})

	ui.Column().Style(style.Gap(12)).Children(func() {
		ui.Text(func() string {
			_ = a.sig.revServer.Get()
			_ = a.sig.appRuntime.Get()
			if a.canManageLocalCredentials() {
				return locales.SettingsMigrationsSub()
			}
			return locales.SettingsMigrationsRemoteSub()
		}).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.45))

		uikit.SettingsGroup("settings-migrations-card", func() {
			a.migrationSettingsRow(client.UpgradeToolFaststartM4A)
			a.migrationSettingsRow(client.UpgradeToolALACToFLAC)
			ui.Show(func() bool {
				_ = a.sig.revConfig.Get()
				_ = a.sig.revServer.Get()
				if a.alacRemoteRepairActive() {
					return true
				}
				if t := a.upgradeTool(client.UpgradeToolALACRepair); t != nil {
					return t.State == client.UpgradeStateRunning || t.State == client.UpgradeStateScanning
				}
				return false
			}, func() {
				a.migrationSettingsRow(client.UpgradeToolALACRepair)
			})
			ui.Show(func() bool {
				_ = a.sig.revServer.Get()
				_ = a.sig.appRuntime.Get()
				return a.canManageLocalCredentials()
			}, func() {
				a.migrationWrapperRow()
			})
		})

		ui.DynamicOn(func() wrapperImportNotice {
			_ = a.sig.revServer.Get()
			_ = a.sig.appRuntime.Get()
			if !a.canManageLocalCredentials() {
				return wrapperImportNotice{}
			}
			st := a.set.wrapperImport
			if st.errText != "" {
				return wrapperImportNotice{text: st.errText, danger: true}
			}
			if st.warning != "" {
				return wrapperImportNotice{text: st.warning}
			}
			return wrapperImportNotice{}
		}, func(n wrapperImportNotice) {
			if n.text == "" {
				return
			}
			icColor := adaptiveInk.Warn
			if n.danger {
				icColor = adaptiveInk.Bad
			}
			ui.Row().Key("settings-migration-wrapper-notice").Style(
				style.Width(style.Fill), style.Padding(2, 4), style.Gap(8),
				style.Align(style.Center),
				a.revealMotion(),
			).Children(func() {
				ui.Icon(icWarn).Style(style.FontSize(14), style.TextColor(icColor), style.NoShrink(true))
				ui.Text(n.text).Style(
					style.FontSize(12), style.TextColor(adaptiveInk.Muted),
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

func (a *App) startWrapperDirImport() {
	if !a.canManageLocalCredentials() || a.set.wrapperImport.busy {
		return
	}
	a.set.wrapperImport.busy = true
	a.set.wrapperImport.errText = ""
	a.set.wrapperImport.warning = ""
	a.Sync()

	var handle func(res AccountImportResult)
	handle = func(res AccountImportResult) {
		a.set.wrapperImport.busy = false
		switch {
		case res.Cancelled:
			a.Sync()
			return
		case res.Err != "":
			a.set.wrapperImport.done = false
			a.set.wrapperImport.label = ""
			a.set.wrapperImport.warning = ""
			a.set.wrapperImport.errText = res.Err
			a.Sync()
		case res.Exists && res.RetryOverwrite != nil:
			retry := res.RetryOverwrite
			a.Sync()
			a.openConfirm(&pendingChange{
				open:   true,
				danger: true,
				verb:   locales.ActionOverwrite(),
				title:  locales.AccountImportOverwriteTitle(),
				body:   locales.AccountImportOverwriteBody(),
				apply: func() {
					a.set.wrapperImport.busy = true
					a.set.wrapperImport.errText = ""
					a.Sync()
					retry(handle)
				},
			})
		default:
			lbl := region.Label(res.AccountName, res.Region, res.AccountID)
			a.set.wrapperImport.done = true
			a.set.wrapperImport.label = lbl
			a.set.wrapperImport.errText = ""
			a.set.wrapperImport.warning = ""
			for _, w := range res.Warnings {
				if strings.Contains(strings.ToLower(w), "expired") {
					a.set.wrapperImport.warning = locales.MigrationWrapperExpiredHint()
					break
				}
			}
			a.Store.AccountNotice(locales.AccountImportSuccess(lbl), false)
			a.Sync()
		}
	}
	a.Act.ImportWrapperDir(handle)
}

func (a *App) migrationWrapperRow() {
	renderIcon := func() {
		ui.DynamicOn(func() string {
			_ = a.sig.revServer.Get()
			st := a.set.wrapperImport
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
				bg, fg, ic = adaptiveInk.OKSoft, adaptiveInk.OK, icCheck
			case "err":
				bg, fg, ic = adaptiveInk.BadSoft, adaptiveInk.Bad, icWarn
			case "busy":
				bg = adaptiveInk.AccentSoft
			default:
				bg, fg, ic = adaptiveInk.AccentSoft, adaptiveInk.Accent, icPerson
			}
			uikit.IconWell(36, bg).Children(func() {
				if ic == nil {
					ui.Spinner().Style(style.FontSize(16), style.TextColor(adaptiveInk.Accent))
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
				style.FontSize(12), style.TextColor(adaptiveInk.Muted), subStyle,
			)
		})
	}
	renderStat := func() {
		ui.Show(func() bool {
			_ = a.sig.revServer.Get()
			return a.set.wrapperImport.done && a.set.wrapperImport.label != ""
		}, func() {
			ui.Text(func() string {
				_ = a.sig.revServer.Get()
				return locales.MigrationWrapperImported(a.set.wrapperImport.label)
			}).Style(
				uikit.MetaStyle(12), style.FontWeight(600),
				style.SingleLine(true), style.NoShrink(true),
				style.TextColor(adaptiveInk.OK),
			)
		})
	}
	renderAction := func() {
		ui.DynamicOn(func() bool {
			_ = a.sig.revServer.Get()
			return a.set.wrapperImport.busy
		}, func(busy bool) {
			lbl, room := locales.MigrationWrapperAction(), locales.MigrationWrapperImporting()
			if busy {
				lbl, room = room, lbl
			}
			uikit.ButtonRoom(buttonPlain, lbl, room, nil, busy).Key("settings-migration-wrapper-btn").Style(style.NoShrink(true)).OnClick(func() {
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

func (a *App) migrationSettingsRow(toolID string) {
	title := locales.UpgradeFaststartTitle()
	idleIcon := icBolt
	switch toolID {
	case client.UpgradeToolALACToFLAC:
		title = locales.UpgradeFLACTitle()
		idleIcon = icNote
	case client.UpgradeToolALACRepair:
		title = locales.SettingsALACRepairTitle()
		idleIcon = icShield
	}

	renderIcon := func() {
		ui.DynamicOn(func() string {
			_ = a.sig.revServer.Get()
			if t := a.upgradeTool(toolID); t != nil {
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
				bg, fg, ic = adaptiveInk.OKSoft, adaptiveInk.OK, icCheck
			case client.UpgradeStateFailed:
				bg, fg, ic = adaptiveInk.BadSoft, adaptiveInk.Bad, icWarn
			case client.UpgradeStateScanning, client.UpgradeStateRunning:
				bg = adaptiveInk.AccentSoft
			default:
				bg, fg, ic = adaptiveInk.AccentSoft, adaptiveInk.Accent, idleIcon
			}
			uikit.IconWell(36, bg).Children(func() {
				if ic == nil {
					ui.Spinner().Style(style.FontSize(16), style.TextColor(adaptiveInk.Accent))
				} else {
					ui.Icon(ic).Style(style.FontSize(16), style.TextColor(fg))
				}
			})
		})
	}
	renderText := func(stacked bool) {
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Text(func() string {
				_ = a.sig.revServer.Get()
				if a.upgradeTool(toolID).PaddingOnly() {
					return locales.UpgradeTagTitle() + " · " + locales.UpgradeTagOptional()
				}
				return title
			}).Style(style.FontSize(13.5), style.FontWeight(600), style.SingleLine(!stacked), style.Ellipsis("…"))
			subStyle := uikit.SettingsHelpTextStyle()
			if stacked {
				subStyle = style.Of(style.SingleLine(false), style.LineHeight(1.4))
			}
			ui.Text(func() string {
				_ = a.sig.revServer.Get()
				if t := a.upgradeTool(toolID); toolID == client.UpgradeToolFaststartM4A && t != nil && t.Probe == nil && t.State == client.UpgradeStateIdle && a.supportsTagPadding() && a.alreadyOfferedFaststart() {
					return locales.UpgradeFaststartCompareNewCaption()
				}
				return a.toolSubText(toolID)
			}).TooltipTruncated().Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted), subStyle)
		})
	}
	renderStat := func() {
		ui.Show(func() bool {
			_ = a.sig.revServer.Get()
			return a.toolStatText(toolID) != ""
		}, func() {
			ui.Text(func() string {
				_ = a.sig.revServer.Get()
				return a.toolStatText(toolID)
			}).Style(
				uikit.MetaStyle(12), style.FontWeight(600),
				style.SingleLine(true), style.NoShrink(true),
				style.TextColor(func() style.Color {
					_ = a.sig.revServer.Get()
					return a.toolStatColor(toolID)
				}),
			)
		})
	}
	renderAction := func() {
		ui.DynamicOn(func() bool {
			_ = a.sig.revServer.Get()
			t := a.upgradeTool(toolID)
			return t != nil && (t.State == client.UpgradeStateRunning || t.State == client.UpgradeStateScanning)
		}, func(active bool) {
			lbl, room := locales.SettingsMigrationsOpenGuide(), locales.SettingsMigrationsViewProgress()
			if active {
				lbl, room = room, lbl
			}
			retKey := "settings-migration-" + toolID
			btn := uikit.ButtonRoom(buttonPlain, lbl, room, nil, false).Style(style.NoShrink(true))
			a.bindReturnFocus(retKey, btn)
			btn.OnClick(func() {
				a.rememberSetupReturn(retKey, btn.FocusVisible())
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
