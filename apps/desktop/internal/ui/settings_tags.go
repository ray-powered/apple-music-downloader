package ui

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/config"
)

const (
	disabledTagsConfigKey = "download.disabled_tags"
	alacBrokenTagName     = "ALACBROKEN"
)

func withDisabledTag(items []string, tag string, disabled bool) []string {
	known := config.EmbeddedTagNames()
	next := make([]string, 0, len(items)+1)
	seen := false
	for _, k := range known {
		if k == tag {
			seen = true
			if disabled {
				next = append(next, k)
			}
			continue
		}
		if slices.Contains(items, k) {
			next = append(next, k)
		}
	}
	for _, item := range items {
		if item != tag && !slices.Contains(known, item) && !slices.Contains(next, item) {
			next = append(next, item)
		}
	}
	if !seen && disabled {
		next = append(next, tag)
	}
	return next
}

func (a *App) setEmbeddedTag(tag string, enabled bool) {
	items := uikit.Strs(a.Store.Config.Value(disabledTagsConfigKey))
	a.Store.SetConfig(disabledTagsConfigKey, withDisabledTag(items, tag, !enabled))
	a.Sync()
}

func (a *App) tagSettings(f *configField) {
	off := a.controlOff(f)
	uikit.SettingsGroup("fields-"+f.group, func() {
		ui.Column().Style(style.Padding(10, 0), style.Gap(8)).Children(func() {
			ui.Row().Style(style.Gap(12), style.MinHeight(26), style.Align(style.Center)).Children(func() {
				uikit.SettingsHelp(f.helpFn).Style(style.Grow(1), style.MinWidth(0))
				ui.Show(func() bool {
					return len(uikit.Strs(a.configVal(f.key))) > 0
				}, func() {
					button(buttonGhost, locales.SettingsTagResetDefaults(), nil).Key("reset-embedded-tags").Disabled(off).Style(style.Height(26), style.NoShrink(true)).OnClick(func() {
						a.Store.SetConfig(disabledTagsConfigKey, []string{})
						a.Sync()
					})
				})
				ui.Text(func() string {
					disabled := uikit.Strs(a.configVal(f.key))
					enabled := 0
					for _, opt := range f.options {
						if !slices.Contains(disabled, uikit.ValueText(opt.value)) {
							enabled++
						}
					}
					return fmt.Sprintf("%d / %d", enabled, len(f.options))
				}).Style(uikit.MonoStyle(12), style.TextColor(adaptiveInk.Muted), style.NoShrink(true))
			})
			a.tagField(f, off)
			a.groupFieldStatus([]*configField{f})
		})
	})
}

// tagField keeps every tag in a stable cell, including when unchecked.
// The on-disk list stores exclusions so new tags are enabled by default.
func (a *App) tagField(f *configField, off func() bool) {
	ui.DynamicOn(func() int {
		width := a.settingsWidth() - 2*padCard
		return max(1, min(5, int(width/148)))
	}, func(cols int) {
		ui.Box().Style(style.Columns(style.Repeat(cols, style.Fr(1))), style.Gap(4)).Children(func() {
			for _, opt := range f.options {
				key := uikit.ValueText(opt.value)
				on := func() bool { return !slices.Contains(uikit.Strs(a.configVal(f.key)), key) }
				b := ui.ButtonBase().Key(key).Label(key).Checked(on).Disabled(off).Style(style.Height(27), style.Justify(style.Start), style.Align(style.Center), style.Gap(7), uikit.StPointerCursor)
				b.OnClick(func() {
					a.setEmbeddedTag(key, !on())
				})
				b.Children(func() {
					ui.Box().Style(style.Width(15), style.Height(15), style.Radius(radiusInner), style.BorderWidth(1), style.BorderColor(adaptiveInk.Line2),
						style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						ui.Icon(icCheck).Style(style.FontSize(12), style.TextColor(adaptiveInk.Accent), ui.LiveOpacity(func() float32 {
							if on() {
								return 1
							}
							return 0
						}))
					})
					uikit.Mono(key, 11.5)
				})
			}
		})
	})
}
