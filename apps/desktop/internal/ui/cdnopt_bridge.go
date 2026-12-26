package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/cdnopt"
)

const mediaCDNConfigKey = cdnopt.MediaCDNConfigKey
const mediaCDNAutoKey = cdnopt.MediaCDNAutoKey

type cdnoptHost struct{ *App }

func (h cdnoptHost) CDNState() *cdnopt.State { return &h.App.set.State }

func (h cdnoptHost) ConfigVal(key string) any { return h.App.configVal(key) }

func (h cdnoptHost) Drafts() map[string]string { return h.App.set.edit.text }

func (h cdnoptHost) Errors() map[string]string { return h.App.set.edit.errs }

func (h cdnoptHost) FadePresence() style.Attr { return h.App.fadePresence() }

func (h cdnoptHost) IsPhone() bool { return h.App.isPhone() }

func (h cdnoptHost) OnSettingsScreen() bool { return h.App.Screen == ScreenSettings }

func (h cdnoptHost) PageMotion() bool { return h.App.PageMotion }

func (h cdnoptHost) RevConfig() *ui.Signal[uint64] { return h.App.sig.revConfig }

func (h cdnoptHost) RevSettingsForm() *ui.Signal[uint64] { return h.App.sig.revSettingsForm }

func (h cdnoptHost) RevTune() *ui.Signal[uint64] { return h.App.sig.revTune }

func (h cdnoptHost) RevealDrawer(key string, isOpen func() bool, heightCfg ui.Animation, fadeCfg ui.Animation, innerStyle style.Attr, body func(openProg func() float32)) {
	h.App.revealDrawer(key, isOpen, heightCfg, fadeCfg, innerStyle, body)
}

func (h cdnoptHost) RevealMotion() style.Attr { return h.App.revealMotion() }

func (h cdnoptHost) SettingsWidth() float32 { return h.App.settingsWidth() }

func (h cdnoptHost) Slowed(a ui.Animation) ui.Animation { return h.App.tune.slowed(a) }

func (h cdnoptHost) Store() *store.Store { return h.App.Store }

func (a *App) mediaCDNAutoStatus() string {
	return cdnopt.View{Host: cdnoptHost{a}}.MediaCDNAutoStatus()
}

func (a *App) currentMediaCDNValue() string {
	return cdnopt.View{Host: cdnoptHost{a}}.CurrentMediaCDNValue()
}

func (a *App) applyMediaCDNValue(val string) {
	cdnopt.View{Host: cdnoptHost{a}}.ApplyMediaCDNValue(val)
}

func (a *App) mediaCDNOptimizerDrawer(off func() bool) {
	cdnopt.View{Host: cdnoptHost{a}}.MediaCDNOptimizerDrawer(off)
}

func (a *App) mediaCDNOptimizerPresets(off func() bool, alternatives bool) {
	cdnopt.View{Host: cdnoptHost{a}}.MediaCDNOptimizerPresets(off, alternatives)
}

func (a *App) mediaCDNOptimizerNodes(off func() bool) {
	cdnopt.View{Host: cdnoptHost{a}}.MediaCDNOptimizerNodes(off)
}
