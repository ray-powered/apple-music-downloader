package setupupgrade

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

// UpgradeProgressSlot mirrors updateSlot's exact sidebar visual language:
// borderless AccentSoft card + 30x30 rounded Accent icon tile, shown while a
// background migration runs (or in interactive WASM / -demo sessions).
func (a View) UpgradeProgressSlot() {
	ui.Show(func() bool {
		_ = a.RevServer().Get()
		return a.Store().Upgrades.HasActive() || (a.Demo() && a.DemoScenario() != nil)
	}, func() {
		ui.Box().Key("upgrade-slot-wrap").Style(
			style.Dynamic(func() style.Attr {
				if a.SidebarCompact() {
					return style.Padding(0, 0, 6, 0)
				}
				return style.Padding(0, 0, 8, 0)
			}),
			a.RevealMotion(),
		).Children(func() {
			btn := ui.ButtonBase().Key("sidebar-upgrade-slot").Label(locales.SettingsMaintenanceTitle()).Style(
				style.Width(style.Fill), a.SidebarCardPadding(), style.Gap(10),
				style.Radius(uitheme.RadiusControl), style.Align(style.Center), style.Justify(style.Start),
				style.Cursor(style.CursorPointer),
			)
			uikit.PaintSideFill(btn, uitheme.AdaptiveInk.AccentSoft, uitheme.AdaptiveInk.Track)
			a.BindReturnFocus("sidebar-upgrade-slot", btn)
			btn.OnClick(func() {
				a.RememberSetupReturn("sidebar-upgrade-slot", btn.FocusVisible())
				if t := a.sidebarUpgradeTool(); t != nil {
					a.OpenUpgradeToolGuide(t.ID, false)
					return
				}
				a.OpenUpgradeGuide(false)
			})
			btn.Children(func() {
				ui.Box().Style(
					style.Width(30), style.Height(30), style.Radius(uitheme.RadiusInner), style.NoShrink(true),
					style.Background(uitheme.AdaptiveInk.Accent), style.Align(style.Center), style.Justify(style.Center),
				).Children(func() {
					ui.Icon(uitheme.IcBolt).Style(style.FontSize(14), style.TextColor(uitheme.AdaptiveInk.AccentInk))
				})
				ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Text(func() string {
						_ = a.RevServer().Get()
						if t := a.sidebarUpgradeTool(); t != nil {
							if t.ID == client.UpgradeToolALACToFLAC {
								return locales.UpgradeStageALACToFLACLabel()
							}
							if t.ID == client.UpgradeToolALACRepair {
								return locales.SettingsALACRepairTitle()
							}
						}
						return locales.SettingsMaintenanceTitle()
					}).Style(style.FontSize(12.5), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
					ui.Text(func() string {
						_ = a.RevServer().Get()
						if t := a.sidebarUpgradeTool(); t != nil {
							if t.State == client.UpgradeStateRunning && t.Progress != nil && t.Progress.Total > 0 {
								return locales.SettingsMaintenanceRunning(t.Progress.Processed, t.Progress.Total)
							}
							if t.State == client.UpgradeStateScanning {
								return locales.UpgradeScanningStat()
							}
							if t.Probe != nil && t.Probe.Actionable > 0 {
								return locales.SettingsMaintenancePending(t.Probe.Actionable)
							}
						}
						return locales.SettingsMaintenanceAction()
					}).Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"))
				})
			})
		})
	})
}

func (a View) sidebarUpgradeTool() *client.UpgradeTool {
	for i := range a.Store().Upgrades.Tools {
		t := &a.Store().Upgrades.Tools[i]
		if t.State == client.UpgradeStateRunning || t.State == client.UpgradeStateScanning {
			return t
		}
	}
	return a.primaryUpgradeTool()
}
