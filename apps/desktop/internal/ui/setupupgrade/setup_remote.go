package setupupgrade

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/setup"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
)

// setupRemote is a remote amdl's checklist. It only reports: what the
// server lacks is fixed on the server. A test that answers quickly changes
// nothing until its answer lands; a slow one dims the last results, which
// stay, and the Server row says it is testing.
func (a View) setupRemote() {
	c := ui.Current()
	f := a.SetupForm()
	s := a.Setup()
	if s == nil {
		return
	}
	f.EnsureSignals()

	runTest := func() {
		addr := f.ServerAddrSig.Peek()
		f.ServerAddr = addr
		testing := s.Testing != "" && s.Testing == addr
		if testing || addr == "" {
			return
		}
		f.serverFrom = c.Now()
		s.TestServer(addr)
		a.Sync()
	}

	uikit.Card().Style(
		style.Padding(0), style.Gap(0), style.Radius(uitheme.RadiusTile),
		style.BorderWidth(1), style.BorderColor(uitheme.AdaptiveInk.Line),
	).Children(func() {
		a.setupAnimatedHeight("setup-remote-clip", func() {
			ui.Column().Style(style.Width(style.Fill)).Dividers(style.Rule{Width: 1, Color: uitheme.AdaptiveInk.Line}).Children(func() {
				renderServerInput := func(stacked bool) {
					in := uikit.FieldLabeled("setup-server", locales.SettingsServerAddress(), f.ServerAddrSig, "https://amdl.example.com", true)
					in.OnChange(func() {
						f.ServerAddr = f.ServerAddrSig.Peek()
						a.Sync()
					}).OnSubmit(runTest)
					if stacked {
						in.Style(style.Height(36), style.Width(style.Fill))
					} else {
						in.Style(style.Height(36))
					}
					btn := uikit.Button(uikit.ButtonPlain, locales.ActionTestConnection(), nil).Style(style.Height(36)).Disabled(func() bool {
						_ = a.RevSetup().Get()
						addr := f.ServerAddrSig.Get()
						testing := s.Testing != "" && s.Testing == addr
						return a.Waited(testing, f.serverFrom) || addr == ""
					}).OnClick(runTest)
					if stacked {
						btn.Style(style.Width(style.Fill))
					}
				}
				ui.DynamicOn(a.IsPhone, func(phone bool) {
					if phone {
						ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(8)).Children(func() {
							renderServerInput(true)
						})
						return
					}
					ui.Row().Style(style.Padding(14, 16), style.Gap(8), style.Align(style.Center)).Children(func() {
						renderServerInput(false)
					})
				})
				type remoteBodyKey struct {
					tested     bool
					slow       bool
					state      setup.State
					reachLocal bool
					reach      setup.Line
					account    setup.Line
					folder     setup.Line
				}
				ui.DynamicOn(func() remoteBodyKey {
					_ = a.RevSetup().Get()
					sv := s.Server
					tested := sv.Address != "" && sv.Address == f.ServerAddr
					testing := s.Testing != "" && s.Testing == f.ServerAddr
					slow := a.Waited(testing, f.serverFrom)
					if !tested {
						return remoteBodyKey{slow: slow}
					}
					return remoteBodyKey{
						tested:     true,
						slow:       slow,
						state:      sv.State,
						reachLocal: sv.ReachLocal,
						reach:      sv.Reach,
						account:    sv.Account,
						folder:     sv.Folder,
					}
				}, func(rk remoteBodyKey) {
					switch {
					case rk.tested:
						attrs := []style.Attr{}
						if rk.slow {
							attrs = append(attrs, style.Opacity(0.5))
						}
						list := ui.Column().Dividers(style.Rule{Width: 1, Color: uitheme.AdaptiveInk.Line})
						if len(attrs) > 0 {
							list.Style(attrs...)
						}
						list.Children(func() {
							if rk.slow {
								setupRow("server", setup.Working, locales.SetupServer(), locales.SetupTesting(), false, nil, nil)
							} else {
								remoteRow("server", locales.SetupServer(), rk.reach, !rk.reachLocal)
							}
							if rk.state != setup.Ready {
								return
							}
							remoteRow("account", locales.AccountAppleID(), rk.account, true)
							remoteRow("folder", locales.SetupFolder(), rk.folder, true)
						})
					case rk.slow:
						setupRow("server", setup.Working, locales.SetupServer(), locales.SetupTesting(), false, nil, nil)
					}
				})
			})
		})
	})

	type remoteFootKey struct {
		tested bool
		same   bool
		usable bool
		ready  int
		total  int
	}
	ui.DynamicOn(func() remoteFootKey {
		_ = a.RevSetup().Get()
		sv := s.Server
		tested := sv.Address != "" && sv.Address == f.ServerAddr
		if !tested {
			return remoteFootKey{}
		}
		testing := s.Testing != "" && s.Testing == f.ServerAddr
		slow := a.Waited(testing, f.serverFrom)
		ready, total := 0, 0
		for _, l := range []setup.Line{sv.Reach, sv.Account} {
			total++
			if l.State == setup.Ready {
				ready++
			}
		}
		return remoteFootKey{
			tested: true,
			same:   a.Settings().Mode == mode.Remote && a.Settings().RemoteURL == f.ServerAddr,
			usable: sv.Reach.State == setup.Ready && !slow,
			ready:  ready,
			total:  total,
		}
	}, func(fk remoteFootKey) {
		if !fk.tested {
			return
		}
		if fk.same {
			uikit.Button(uikit.ButtonPrimary, locales.ActionDone(), nil).Style(style.Width(style.Fill), style.Height(42), style.Radius(uitheme.RadiusMenu)).OnClick(func() {
				a.CloseSetup()
			})
			return
		}
		// Only show the primary commit CTA once the remote server passed reachability;
		// mounting a full-width disabled button on failure causes a 124px vertical jump.
		if !fk.usable {
			return
		}
		uikit.Button(uikit.ButtonPrimary, locales.SetupUseThisServer(), nil).Style(style.Width(style.Fill), style.Height(42), style.Radius(uitheme.RadiusMenu)).OnClick(func() {
			next := a.Settings()
			next.Mode, next.RemoteURL = mode.Remote, f.ServerAddr
			a.Actions().ApplySettings(next)
			a.SyncConnectionSettings(next)
			a.LeaveSetup(uikit.ScreenHome)
		})
	})
}

// remoteRow is one finding about the server; a required one that is not met
// is marked as the server's to fix.
func remoteRow(key, title string, l setup.Line, required bool) {
	st := l.State
	if !required && st == setup.Missing {
		// An optional part reads as absent, not as a fault.
		st = setup.Unchecked
	}
	var action func()
	if required && st != setup.Ready && st != setup.Unchecked {
		action = func() { uikit.Pill(uikit.PillWarn, nil, locales.SetupOnTheServer()) }
	}
	setupRow(key, st, title, l.Text, false, action, nil)
}
