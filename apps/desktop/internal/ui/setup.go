package ui

import (
	"amdl/apps/desktop/internal/mode"
)

// OpenSetup shows the setup screen for m; an empty m opens directly in local
// Standalone mode (or Remote in demo builds) so local Apple ID sign-in is the
// primary flow.
func (a *App) OpenSetup(m mode.Kind) {
	a.folderPickSeq++
	f := &a.su
	back := a.Screen
	if back == ScreenSetup || back == ScreenAlbum {
		back = ScreenSettings
	}
	if m == "" {
		if a.Demo {
			m = mode.Remote
		} else {
			m = mode.Standalone
		}
	}
	*f = setupForm{First: a.Settings.Mode == "", Back: back, Mode: m,
		ServerAddr: a.Settings.RemoteURL, RwSeq: f.RwSeq + 1, UpgradeSession: f.UpgradeSession + 1}
	if a.Setup != nil {
		a.Setup.ForgetServer()
	}
	f.EnsureSignals()
	a.setupFocusSeq = a.inputSeq
	a.Store.CloseDetail()
	a.setScreen(ScreenSetup)
	a.Sync()
}

// leaveSetup exits ScreenSetup after an authorized setup completion or
// dismissal hook has run.
func (a *App) leaveSetup(s Screen) {
	wasFirst := a.su.First
	a.su.First = false
	if !wasFirst {
		retKey := a.setupReturnKey
		retKeyed := a.setupReturnKeyed || a.setupCloseKeyed
		a.setupReturnKey = ""
		a.setupReturnKeyed = false
		a.setupCloseKeyed = false
		if retKey != "" {
			a.pendingReturnKey = retKey
			a.pendingReturnKeyed = retKeyed
			a.pendingReturnSeq = a.inputSeq
		} else if s == ScreenSettings {
			a.set.FocusSection = a.set.Page
			a.set.FocusSectionKey = retKeyed
			a.set.FocusSectionSeq = a.inputSeq
		}
	}
	a.goScreenAllowed(s, a.autoFocusHome())
}
