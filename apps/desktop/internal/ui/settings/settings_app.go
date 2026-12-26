package settings

import (
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/cliinstall"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/shareext"
	"amdl/apps/desktop/internal/shell"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/updater"
	"amdl/apps/desktop/locales"
	"amdl/internal/buildinfo"
	"amdl/internal/fontpack"
)

// The app's own settings: where downloads run, and how the app looks and
// tells. A switch applies at once; a remote server address applies with its
// button, since applying it connects again; the other mode opens the setup
// screen.

type BrowserDemoVersion struct{ ID, Label string }

type BrowserDemoUpdate struct{ ID, Version, Label string }

type BrowserDemo struct {
	SelfHosted                     bool
	HasWrapperURL                  bool
	Label, Current, Wisp, Database string
	Versions                       []BrowserDemoVersion
	Databases                      []BrowserDemoVersion
	AvailableUpdate                func() *BrowserDemoUpdate
	InstallUpdate                  func() bool
	Apply                          func(id, wisp string) bool
	ApplyDatabase                  func(id, wisp, database string) bool
	Welcome, Clear                 func()
}

func (d *BrowserDemo) Title() string {
	if d != nil && d.SelfHosted {
		return locales.SidebarWebApp()
	}
	return locales.SidebarDemoMode()
}

func (a View) demoSettings(d *BrowserDemo) {
	f := a.Form()
	if f.demoVersion == nil {
		f.demoVersion = ui.NewSignal(d.Current)
		f.DemoDatabase = ui.NewSignal(d.Database)
		f.demoWisp = ui.NewSignal(d.Wisp)
		f.demoSaveError = ui.NewSignal(false)
	}
	choices := make([]uikit.SettingsChoice, 0, len(d.Versions))
	for _, v := range d.Versions {
		choices = append(choices, uikit.SettingsChoice{Value: v.ID, Label: v.Label})
	}
	dbChoices := make([]uikit.SettingsChoice, 0, len(d.Databases))
	for _, db := range d.Databases {
		dbChoices = append(dbChoices, uikit.SettingsChoice{Value: db.ID, Label: db.Label})
	}
	edited := func() { f.demoSaveError.Set(false) }
	uikit.SettingsGroup("browser-demo-settings", func() {
		if d.AvailableUpdate != nil {
			ui.Show(func() bool {
				_ = a.RevUpdater().Get()
				upd := d.AvailableUpdate()
				return upd != nil && upd.Version != ""
			}, func() {
				ui.Column().Key("demo-update-wrap").Style(a.RevealMotion()).Children(func() {
					ui.DynamicOn(func() BrowserDemoUpdate {
						_ = a.RevUpdater().Get()
						if upd := d.AvailableUpdate(); upd != nil {
							return *upd
						}
						return BrowserDemoUpdate{}
					}, func(upd BrowserDemoUpdate) {
						if upd.Version == "" {
							return
						}
						help := upd.Label
						if help == "" {
							help = upd.Version
						}
						uikit.SettingsRow(locales.SidebarUpdateAvailable(), func() string { return help }, func() {
							uikit.Button(uikit.ButtonPrimary, locales.UpdatesInstall(), nil).OnClick(func() {
								if d.InstallUpdate != nil {
									f.demoSaveError.Set(!d.InstallUpdate())
								}
							})
						})
					})
				})
			})
		}
		uikit.SettingsRow(locales.DemoVersion(), nil, func() {
			uikit.SettingsSelect("demo-version", locales.DemoVersion(), 250, f.demoVersion, choices).OnChange(edited)
		})
		if len(dbChoices) > 0 {
			uikit.SettingsRow(locales.DemoDatabase(), nil, func() {
				uikit.SettingsSelect("demo-database", locales.DemoDatabase(), 250, f.DemoDatabase, dbChoices).OnChange(edited)
			})
		}
		uikit.SettingsRow(locales.DemoWisp(), nil, func() {
			ui.Row().Style(style.Dynamic(func() style.Attr {
				if a.IsPhone() {
					return style.Of(style.Width(style.Fill))
				}
				return style.Of(style.Width(250))
			})).Children(func() {
				placeholder := "wss://wisp.amdl.dev/wisp/"
				if d.SelfHosted {
					placeholder = "wss://example.com/wisp/"
				}
				in := uikit.FieldLabeled("demo-wisp", locales.DemoWisp(), f.demoWisp, placeholder, true)
				in.OnChange(edited)
			})
		})
		ui.Show(f.demoSaveError.Get, func() {
			ui.Row().Key("demo-save-err").Style(style.Padding(8, 0), style.Align(style.Center), a.RevealMotion()).Children(func() {
				ui.Text(locales.DemoSaveError()).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Bad))
			})
		})
		ui.Row().Style(style.Align(style.Center), style.Gap(8), style.Dynamic(func() style.Attr {
			if a.IsPhone() {
				return style.Of(style.Padding(10, 0), style.MinHeight(uikit.SettingsRowHeight), style.AlignContent(style.Center), style.Wrap(true))
			}
			return style.Of(style.Height(uikit.SettingsRowHeight))
		})).Children(func() {
			welcomeLabel := locales.DemoWelcome()
			clearLabel := locales.DemoClear()
			if d.SelfHosted {
				welcomeLabel = locales.WebAppLauncher()
				clearLabel = locales.WebAppClear()
			}
			uikit.Button(uikit.ButtonPlain, welcomeLabel, nil).OnClick(d.Welcome)
			uikit.Button(uikit.ButtonPlain, clearLabel, nil).OnClick(d.Clear)
			ui.Box().Style(style.Grow(1))
			uikit.Button(uikit.ButtonPrimary, locales.DemoApply(), nil).Disabled(func() bool {
				return f.demoVersion.Get() == d.Current && f.DemoDatabase.Get() == d.Database && f.demoWisp.Get() == d.Wisp
			}).OnClick(func() {
				var ok bool
				if d.ApplyDatabase != nil {
					ok = d.ApplyDatabase(f.demoVersion.Peek(), f.demoWisp.Peek(), f.DemoDatabase.Peek())
				} else if d.Apply != nil {
					ok = d.Apply(f.demoVersion.Peek(), f.demoWisp.Peek())
				}
				f.demoSaveError.Set(!ok)
			})
		})
	})
}

// SyncConnectionSettings absorbs genuine live connection changes (mode switches
// or a new active RemoteURL) into the Settings draft and drops stale test state,
// while keeping unsaved RemoteURL edits across Setup cancel or unrelated updates.
func (f *SettingsForm) SyncConnectionSettings(live mode.Settings) {
	modeChanged := f.Draft.Mode != live.Mode
	urlChanged := f.syncedRemoteURL != live.RemoteURL
	if !modeChanged && !urlChanged {
		return
	}
	f.Draft.Mode = live.Mode
	f.Draft.RemoteURL = live.RemoteURL
	f.syncedRemoteURL = live.RemoteURL
	if f.RemoteURLSig != nil {
		f.RemoteURLSig.Set(live.RemoteURL)
	}
	if modeChanged || f.Tested != live.RemoteURL {
		f.Checks, f.Testing, f.Tested = nil, false, ""
		f.testSeq++
	}
}

func (a View) connectionSettings() {
	if a.BrowserDemo() != nil {
		a.demoSettings(a.BrowserDemo())
		return
	}
	if a.BrowserConsole() {
		uikit.SettingsGroup("browser-connection", func() {
			uikit.SettingsRow(locales.SettingsModeRemote(), nil, func() {
				host := uikit.HostOf(a.Settings().RemoteURL)
				uikit.MetaText(host, 12).TooltipTruncated().Style(style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
			})
			if a.SwitchToClassicConsole() != nil {
				uikit.SettingsRow(locales.SettingsWebConsoleTitle(), locales.SettingsWebConsoleBetaHelp, func() {
					uikit.Button(uikit.ButtonPlain, locales.ActionSwitchClassicConsole(), nil).OnClick(a.SwitchToClassicConsole())
				})
			}
		})
		return
	}
	c := ui.Current()
	f := a.Form()
	d := &f.Draft
	f.SyncConnectionSettings(a.Settings())
	f.EnsureSignals()
	f.RemoteURLSig = ui.NewSignal(d.RemoteURL)

	ui.WatchFunc(func() struct{} {
		_ = a.RevSettingsForm().Get()
		_ = a.RuntimeSettings()
		return struct{}{}
	}, func(_, _ struct{}) {
		f.SyncConnectionSettings(a.Settings())
		f.RemoteURLSig.Set(d.RemoteURL)
	}, nil)

	modeSel := ui.NewSelector(ui.NewMemo(func() mode.Kind {
		_ = a.RevSettingsForm().Get()
		_ = a.RuntimeSettings()
		return d.Mode
	}))

	ui.Row().Style(style.Gap(14), style.Dynamic(func() style.Attr {
		if a.IsPhone() {
			return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch), style.Width(style.Fill))
		}
		return style.Of(style.Direction(style.Horizontal), style.Align(style.Stretch))
	})).Children(func() {
		modeCard := func(m mode.Kind, ic *ui.SVG, title string) {
			off := a.Demo() && m == mode.Standalone
			isOn := func() bool {
				return modeSel.Is(m)
			}
			attrs := []style.Attr{
				style.Dynamic(func() style.Attr {
					if a.IsPhone() {
						return style.Of(style.Width(style.Fill), style.Grow(0), style.Basis(style.Auto))
					}
					return style.Of(style.Grow(1), style.Basis(0))
				}),
				style.Padding(uitheme.PadCard), style.Gap(8),
				style.Radius(uitheme.RadiusTile), style.BorderWidth(1.5), style.Background(uitheme.AdaptiveInk.Raise),
				style.Direction(style.Vertical), style.Align(style.Start), style.Justify(style.Start),
				style.BorderColor(style.Transparent),
				style.When(isOn, style.BorderColor(uitheme.AdaptiveInk.Accent)),
			}
			if !off {
				attrs = append(attrs, style.Cursor(style.CursorPointer), style.Hover(style.Background(uitheme.AdaptiveInk.Raise2)))
			}
			cardEl := ui.ButtonBase().Key(string(m)).Disabled(off).Label(title).Checked(isOn).Style(attrs...)
			a.BindReturnFocus("setup-mode-"+string(m), cardEl)
			cardEl.OnClick(func() {
				if d.Mode != m {
					if m == mode.Standalone && !a.Demo() && a.BrowserDemo() == nil && a.LocalBackendState().Initialized {
						a.StartLocal()
						return
					}
					a.RememberSetupReturn("setup-mode-"+string(m), cardEl.FocusVisible())
					a.OpenSetup(m)
				}
			})
			cardEl.Children(func() {
				ui.Icon(ic).Style(style.AlignSelf(style.Start), style.FontSize(22), style.TextColor(func() style.Color {
					if isOn() {
						return uitheme.AdaptiveInk.Accent
					}
					return uitheme.AdaptiveInk.Muted
				}))
				ui.Text(title).Style(style.FontSize(14), style.FontWeight(650))
				if off {
					ui.Text(locales.SetupDemoNoLocal()).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted))
				}
			})
		}
		modeCard(mode.Remote, uitheme.IcServer, locales.SettingsModeRemote())
		modeCard(mode.Standalone, uitheme.IcLaptop, locales.SidebarThisComputer())
	})

	ui.Show(func() bool {
		_ = a.RevSettingsForm().Get()
		_ = a.RuntimeSettings()
		return d.Mode != ""
	}, func() {
		ui.Show(func() bool {
			_ = a.RevSettingsForm().Get()
			_ = a.RuntimeSettings()
			here := d.Mode == mode.Standalone && a.Settings().Mode == mode.Standalone
			return a.Actions().Shared() != "" && here
		}, func() {
			uikit.InlineBanner("", uikit.BannerAccent, style.Padding(10, 14), style.Align(style.Start), a.RevealMotion()).Children(func() {
				ui.Icon(uitheme.IcLaptop).Style(style.AlignSelf(style.Start), style.FontSize(16), style.TextColor(uitheme.AdaptiveInk.Accent))
				ui.Column().Style(style.Grow(1), style.Shrink(1), style.Gap(3)).Children(func() {
					ui.Text(locales.SettingsUsingSharedTitle()).Style(style.FontSize(12.5), style.FontWeight(650))
					ui.Text(func() string {
						_ = a.RevSettingsForm().Get()
						_ = a.RuntimeSettings()
						return locales.SettingsUsingSharedSub(a.Actions().Shared())
					}).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted), style.LineHeight(1.5))
				})
			})
		})
		ui.Show(func() bool {
			_ = a.RevSettingsForm().Get()
			_ = a.RevServer().Get()
			_ = a.RuntimeSettings()
			if d.Mode != mode.Standalone || a.Settings().Mode != mode.Standalone || a.Demo() || a.BrowserDemo() != nil || a.BrowserConsole() || a.BrowserFiles() != nil {
				return false
			}
			if a.Store() != nil && a.Store().Server.DownloadsStorage() != nil {
				return true
			}
			return a.LocalDownloadsDir() != ""
		}, func() {
			a.SetupFolderCard(a.LocalApplied)
		})
		// A test that answers quickly shows no Testing…, no grey button and no
		// dimmed results: they would only flash.
		slowFn := func() bool {
			_ = a.RevSettingsForm().Get()
			_ = a.RuntimeSettings()
			return a.Waited(f.Testing, f.testFrom)
		}

		ui.Show(func() bool {
			_ = a.RevSettingsForm().Get()
			_ = a.RuntimeSettings()
			return d.Mode == mode.Remote
		}, func() {
			changed := func() bool {
				_ = a.RevSettingsForm().Get()
				_ = a.RuntimeSettings()
				return mode.NormalizeServerURL(f.RemoteURLSig.Get()) != mode.NormalizeServerURL(a.Settings().RemoteURL)
			}
			validAddr := func() bool {
				return mode.ValidateServerURL(f.RemoteURLSig.Get())
			}
			testInFlightForAddr := func() bool {
				_ = a.RevSettingsForm().Get()
				norm := mode.NormalizeServerURL(f.RemoteURLSig.Get())
				return (norm != "" && f.inFlight[norm] > 0) || (f.Testing && f.Tested == norm)
			}
			testFailedForAddr := func() bool {
				_ = a.RevSettingsForm().Get()
				return hasBlockingConnFailure(a.checksForServerAddr(f.RemoteURLSig.Get()))
			}
			uikit.SettingsCard().Children(func() {
				ui.Column().Style(style.Gap(3)).Children(func() {
					ui.Text(locales.SettingsServerAddress()).Style(style.FontSize(13), style.FontWeight(600))
					ui.Text(locales.SettingsApplyNote()).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted))
				})
				ui.Row().Style(style.Gap(8), style.Dynamic(func() style.Attr {
					if a.IsPhone() {
						return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch), style.Width(style.Fill))
					}
					return style.Of(style.Direction(style.Horizontal), style.Align(style.Center))
				})).Children(func() {
					in := uikit.FieldLabeled("addr-remote", locales.SettingsServerAddress(), f.RemoteURLSig, "https://amdl.example.com", true)
					in.OnChange(func() {
						d.RemoteURL = f.RemoteURLSig.Peek()
						norm := mode.NormalizeServerURL(d.RemoteURL)
						if norm != "" && f.inFlight[norm] > 0 {
							// Keep in-flight state active when editing to an
							// equivalent URL or returning to a URL whose test
							// has not yet completed.
							f.Testing = true
							f.Tested = norm
							f.Checks = nil
							a.Sync()
							return
						}
						f.Testing = false
						if norm != "" && f.testedChecks != nil {
							if cached, ok := f.testedChecks[norm]; ok {
								f.Checks = cached
								f.Tested = norm
							} else {
								f.Checks, f.Tested = nil, ""
							}
						} else {
							f.Checks, f.Tested = nil, ""
						}
						a.Sync()
					})
					ui.Row().Style(style.Gap(8), style.Wrap(true), style.Align(style.Center), style.Dynamic(func() style.Attr {
						if a.IsPhone() {
							return style.Of(style.Justify(style.End))
						}
						return style.Of(style.NoShrink(true))
					})).Children(func() {
						ui.DynamicOn(slowFn, func(slow bool) {
							text := locales.ActionTestConnection()
							if slow {
								text = locales.ActionTesting()
							}
							uikit.ButtonRooms(uikit.ButtonPlain, text, nil, false, locales.ActionTestConnection(), locales.ActionTesting()).Disabled(func() bool {
								return slowFn() || !validAddr()
							}).OnClick(func() {
								addr := f.RemoteURLSig.Peek()
								if !f.Testing && mode.ValidateServerURL(addr) {
									a.RunTest(addr, c.Now())
								}
							})
						})
						uikit.Button(uikit.ButtonPrimary, locales.ActionApply(), nil).Disabled(func() bool {
							return !changed() || !validAddr() || testInFlightForAddr() || testFailedForAddr()
						}).OnClick(func() {
							addr := f.RemoteURLSig.Peek()
							norm := mode.NormalizeServerURL(addr)
							if !mode.ValidateServerURL(addr) || f.inFlight[norm] > 0 || (f.Testing && f.Tested == norm) || hasBlockingConnFailure(a.checksForServerAddr(addr)) {
								return
							}
							d.RemoteURL = addr
							next := a.Settings()
							next.RemoteURL = d.RemoteURL
							a.Actions().ApplySettings(next)
							a.Sync()
						})
					})
				})
				ui.Show(func() bool {
					addr := strings.TrimSpace(f.RemoteURLSig.Get())
					return addr != "" && !mode.ValidateServerURL(addr)
				}, func() {
					ui.Text(locales.ConnInvalidAddress()).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Bad))
				})
				ui.Show(func() bool {
					return changed() && validAddr() && testInFlightForAddr()
				}, func() {
					ui.Text(locales.ConnTestingHint()).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted))
				})
				ui.Show(func() bool {
					return changed() && validAddr() && !testInFlightForAddr() && testFailedForAddr()
				}, func() {
					ui.Text(locales.ConnApplyFailedHint()).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Bad))
				})
				ui.Show(func() bool {
					_ = a.RevSettingsForm().Get()
					_ = a.RuntimeSettings()
					return len(f.Checks) > 0
				}, func() {
					ui.Column().Style(a.RevealMotion(), ui.LiveOpacity(func() float32 {
						if slowFn() {
							return 0.5
						}
						return 1
					})).Children(func() {
						ui.Dynamic(func() {
							_ = a.RevSettingsForm().Get()
							_ = a.RuntimeSettings()
							if len(f.Checks) > 0 {
								a.checkList(f.Checks)
							}
						})
					})
				})
			})
		})

	})
}

func hasBlockingConnFailure(checks []mode.Check) bool {
	for _, ch := range checks {
		if !ch.OK && !ch.Advisory {
			return true
		}
	}
	return false
}

func (a View) checksForServerAddr(raw string) []mode.Check {
	f := a.Form()
	norm := mode.NormalizeServerURL(raw)
	if norm == "" {
		return nil
	}
	if f.testedChecks != nil {
		if checks, ok := f.testedChecks[norm]; ok {
			return checks
		}
	}
	if mode.NormalizeServerURL(f.Tested) == norm {
		return f.Checks
	}
	return nil
}

func (a View) RunTest(addr string, now time.Time) {
	f := a.Form()
	norm := mode.NormalizeServerURL(addr)
	if f.inFlight == nil {
		f.inFlight = map[string]int{}
	}
	f.inFlight[norm]++
	f.testSeq++
	seq := f.testSeq
	f.Testing, f.Tested, f.testFrom, f.Checks = true, norm, now, nil
	a.Sync()
	a.Actions().TestServer(addr, func(checks []mode.Check) {
		if f.inFlight != nil {
			if n := f.inFlight[norm] - 1; n > 0 {
				f.inFlight[norm] = n
			} else {
				delete(f.inFlight, norm)
			}
		}
		if f.testedChecks == nil {
			f.testedChecks = map[string][]mode.Check{}
		}
		if f.testedSeq == nil {
			f.testedSeq = map[string]uint64{}
		}
		if seq >= f.testedSeq[norm] {
			f.testedSeq[norm] = seq
			f.testedChecks[norm] = checks
		}
		curNorm := mode.NormalizeServerURL(f.RemoteURLSig.Peek())
		if curNorm == norm {
			f.Testing = f.inFlight[norm] > 0
			if seq >= f.testedSeq[norm] {
				f.Checks, f.Tested = checks, norm
			}
			a.Sync()
		} else if f.Tested == norm && f.testSeq == seq {
			f.Testing = false
			a.Sync()
		}
	})
}

func (a View) checkList(checks []mode.Check) {
	hasErr, hasWarn := false, false
	for _, ch := range checks {
		if !ch.OK {
			if ch.Advisory {
				hasWarn = true
			} else {
				hasErr = true
			}
		}
	}
	tone := uikit.BannerOK
	if hasErr {
		tone = uikit.BannerBad
	} else if hasWarn {
		tone = uikit.BannerWarn
	}
	uikit.InlineBannerColumn("", tone, style.Padding(4, 14), style.Gap(0)).Dividers(style.Rule{Width: 1, Color: uitheme.AdaptiveInk.Line}).Children(func() {
		for i, ch := range checks {
			ui.Row().Key(i).Style(style.Gap(10), style.Padding(7, 0, 7, 0), style.Align(style.Center)).Children(func() {
				ic, col := uitheme.IcCheck, uitheme.AdaptiveInk.OK
				if !ch.OK {
					if ch.Advisory {
						ic, col = uitheme.IcWarn, uitheme.AdaptiveInk.Warn
					} else {
						ic, col = uitheme.IcCross, uitheme.AdaptiveInk.Bad
					}
				}
				ui.Icon(ic).Style(style.FontSize(14), style.TextColor(col))
				ui.Text(ch.Text).Style(style.FontSize(12.5), style.Grow(1), style.Shrink(1))
				note := ch.Note
				if ch.Taken > 0 {
					if note != "" {
						note += " · "
					}
					note += fmt.Sprintf("%d ms", ch.Taken.Round(time.Millisecond).Milliseconds())
				}
				uikit.MetaText(note, 11).Style(style.TextColor(uitheme.AdaptiveInk.Faint))
			})
		}
	})
}

func (a View) AppearanceSettings() {
	f := a.Form()
	f.EnsureSignals()
	ui.Watch(func() int {
		_ = a.RevSettingsForm().Get()
		_ = a.RuntimeSettings()
		for i, n := range themeNames {
			if n == a.Settings().Theme {
				return i
			}
		}
		return 0
	}, func(idx, _ int) {
		f.theme = idx
		f.themeSig.Set(idx)
	})
	uikit.SettingsGroup("themes", func() {
		ui.Column().Children(func() {
			uikit.SettingsRow(locales.SettingsThemeLabel(), nil, func() {
				track := uikit.SettingsSegments("theme", f.themeSig, []string{locales.SettingsThemeSystem(), locales.SettingsThemeLight(), locales.SettingsThemeDark()})
				track.OnChange(func() {
					idx := f.themeSig.Peek()
					f.theme = idx
					next := a.Settings()
					next.Theme = themeNames[idx]
					f.Draft.Theme = next.Theme
					a.Actions().ApplySettings(next)
					a.Sync()
				})
			})
			a.SettingsChildren(a.showThemePairing, a.ThemePairingRow)
		})
		a.themeSettingsBlock()
	})
	a.themeEditorSection()
	a.Form().Opening.AfterGroup("appearance", a.AppearancePreferences)
}

func (a View) AppearancePreferences() {
	uikit.SettingsGroup("preferences", func() {
		a.languageSettingRow()
		a.FontSettingRow()
		a.notifySettingRow()
		ui.Show(func() bool {
			_ = a.RevSettingsForm().Get()
			_ = a.RuntimeSettings()
			return a.BrowserFiles() == nil && a.Settings().Mode == mode.Standalone
		}, func() {
			awakeSig := ui.NewSignal(a.Settings().KeepAwake)
			ui.Watch(func() bool {
				_ = a.RevSettingsForm().Get()
				_ = a.RuntimeSettings()
				return a.Settings().KeepAwake
			}, func(v, _ bool) {
				awakeSig.Set(v)
			})
			uikit.SettingsSwitch("awake", awakeSig, locales.SettingsKeepAwakeTitle(), locales.SettingsKeepAwakeHelp()).OnChange(func() {
				next := a.Settings()
				next.KeepAwake = awakeSig.Peek()
				a.Actions().ApplySettings(next)
				a.Sync()
			})
		})
		if !a.IsBrowserHost() {
			a.CliSettingRow()
			a.ShareExtensionSettingRow()
		}
	})
}

func formatFontMB(bytes int64) string {
	if bytes <= 0 {
		return "0 MB"
	}
	mb := float64(bytes) / (1 << 20)
	if mb >= 10 {
		return fmt.Sprintf("%.0f MB", mb)
	}
	return fmt.Sprintf("%.1f MB", mb)
}

func fontPackHelpCopy(st fontpack.Status) string {
	total := st.TotalBytes
	if total <= 0 {
		total = fontpack.TotalSize(st.Format)
	}
	switch st.State {
	case fontpack.StateDownloading:
		if total > 0 && st.DownloadedBytes > 0 && st.DownloadedBytes < total {
			return locales.SettingsFontDownloadingHelp(formatFontMB(st.DownloadedBytes), formatFontMB(total))
		}
		if total > 0 && st.DownloadedBytes >= total {
			return locales.SettingsFontLoadingHelp()
		}
		return locales.SettingsFontDownloading()
	case fontpack.StateReady:
		if st.SystemInstalled {
			return locales.SettingsFontSystemDetectedHelp()
		}
		size := st.InstalledBytes
		if size <= 0 {
			size = total
		}
		return locales.SettingsFontInstalledHelp(formatFontMB(size))
	default:
		return locales.SettingsFontDownloadHelp(formatFontMB(total))
	}
}

func (a View) FontSettingRow() {
	type fontRowKey struct {
		state           fontpack.State
		format          fontpack.Format
		systemInstalled bool
		totalBytes      int64
		installedBytes  int64
		fontPref        string
	}
	readStatus := func() fontpack.Status {
		_ = a.RevSettingsForm().Get()
		_ = a.RuntimeSettings()
		if a.Actions() == nil {
			return fontpack.Status{State: fontpack.StateUnavailable}
		}
		return a.Actions().FontPackStatus()
	}
	readKey := func() fontRowKey {
		st := readStatus()
		return fontRowKey{
			state:           st.State,
			format:          st.Format,
			systemInstalled: st.SystemInstalled,
			totalBytes:      st.TotalBytes,
			installedBytes:  st.InstalledBytes,
			fontPref:        a.Settings().Font,
		}
	}

	ui.Show(func() bool {
		return readStatus().State != fontpack.StateUnavailable
	}, func() {
		fontSig := ui.NewSignal(0)
		ui.Watch(func() int {
			_ = a.RevSettingsForm().Get()
			_ = a.RuntimeSettings()
			if a.Settings().Font == "plex" {
				return 1
			}
			return 0
		}, func(idx, _ int) {
			fontSig.Set(idx)
		})

		ui.Column().Key("ui-font-row").Children(func() {
			uikit.SettingsRow(locales.SettingsFontLabel(), func() string {
				return fontPackHelpCopy(readStatus())
			}, func() {
				ui.Row().Style(style.Gap(8), style.MinHeight(32), style.Align(style.Center), style.AlignContent(style.Center), style.Wrap(true), style.Dynamic(func() style.Attr {
					if uikit.SettingsRowStacked() {
						return style.Of(style.Width(style.Fill))
					}
					return style.Of(style.NoShrink(true))
				})).Children(func() {
					ui.DynamicOn(readKey, func(k fontRowKey) {
						if k.state == fontpack.StateReady {
							track := uikit.SettingsSegments("ui-font", fontSig, []string{locales.SettingsFontSystem(), locales.SettingsFontPlex()})
							track.OnChange(func() {
								idx := fontSig.Peek()
								next := a.Settings()
								if idx == 1 {
									next.Font = "plex"
								} else {
									next.Font = ""
								}
								a.Actions().ApplySettings(next)
								a.Sync()
							})
							if !k.systemInstalled {
								uikit.Button(uikit.ButtonPlain, locales.ActionRemove(), nil).OnClick(func() {
									if a.Actions() != nil {
										a.Actions().UninstallFontPack()
									}
								})
							}
							return
						}
						downloading := k.state == fontpack.StateDownloading
						btnLabel := locales.ActionDownload()
						switch k.state {
						case fontpack.StateDownloading:
							btnLabel = locales.SettingsFontDownloading()
						case fontpack.StateError:
							btnLabel = locales.ActionRetry()
						}
						uikit.ButtonRooms(
							uikit.ButtonPlain, btnLabel, nil, downloading,
							locales.ActionDownload(),
							locales.SettingsFontDownloading(),
							locales.ActionRetry(),
						).Disabled(downloading).OnClick(func() {
							if a.Actions() != nil && !downloading {
								a.Actions().InstallFontPack()
							}
						})
					})
				})
			})
			ui.Show(func() bool {
				st := readStatus()
				return st.State == fontpack.StateError && st.Error != ""
			}, func() {
				ui.Row().Style(style.Padding(0, 0, 8, 0), a.RevealMotion()).Children(func() {
					ui.Text(func() string {
						return readStatus().Error
					}).TooltipTruncated().Style(style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.Bad), style.LineHeight(1.4), style.SingleLine(true), style.Ellipsis("…"))
				})
			})
		})
	})
}

func (a View) notifySettingRow() {
	f := a.Form()
	if a.NotifyPermission() != nil {
		readPerm := func() shell.NotifyPermission {
			_ = a.RevSettingsForm().Get()
			_ = a.RuntimeSettings()
			return a.NotifyPermission()()
		}
		initOn := a.Settings().Notify && a.NotifyPermission()() == shell.NotifyPermGranted
		notifySig := ui.NewSignal(initOn)
		ui.Watch(func() bool {
			perm := readPerm()
			return a.Settings().Notify && perm == shell.NotifyPermGranted
		}, func(v, _ bool) {
			notifySig.Set(v)
		})
		disabledFn := func() bool { return !readPerm().Available() }
		helpFn := func() string { return webNotifyHelp(readPerm()) }
		uikit.SettingsSwitchDynamic("notify", notifySig, locales.SettingsNotifyTitle(), helpFn, disabledFn).OnChange(func() {
			on := notifySig.Peek()
			if !on {
				next := a.Settings()
				next.Notify = false
				f.Draft.Notify = false
				a.Actions().ApplySettings(next)
				a.Sync()
				return
			}
			perm := a.NotifyPermission()()
			if perm == shell.NotifyPermGranted {
				next := a.Settings()
				next.Notify = true
				f.Draft.Notify = true
				a.Actions().ApplySettings(next)
				a.Sync()
				return
			}
			if perm != shell.NotifyPermPrompt || a.RequestNotifyPermission() == nil {
				notifySig.Set(false)
				a.Sync()
				return
			}
			// Keep toggle off until the browser grants permission, while
			// requesting permission synchronously inside this click gesture.
			notifySig.Set(false)
			a.RequestNotifyPermission()(func(res shell.NotifyPermission) {
				granted := res == shell.NotifyPermGranted
				notifySig.Set(granted)
				if granted {
					next := a.Settings()
					next.Notify = true
					f.Draft.Notify = true
					a.Actions().ApplySettings(next)
				}
				a.Sync()
			})
		})
		return
	}
	notifySig := ui.NewSignal(a.Settings().Notify)
	ui.Watch(func() bool {
		_ = a.RevSettingsForm().Get()
		_ = a.RuntimeSettings()
		return a.Settings().Notify
	}, func(v, _ bool) {
		notifySig.Set(v)
	})
	notifyHelp := ""
	if runtime.GOOS == "darwin" {
		notifyHelp = locales.SettingsNotifyMacHelp()
	}
	uikit.SettingsSwitch("notify", notifySig, locales.SettingsNotifyTitle(), notifyHelp).OnChange(func() {
		on := notifySig.Peek()
		next := a.Settings()
		next.Notify = on
		f.Draft.Notify = on
		a.Actions().ApplySettings(next)
		a.Sync()
	})
}

func webNotifyHelp(perm shell.NotifyPermission) string {
	switch perm {
	case shell.NotifyPermGranted:
		return locales.SettingsNotifyWebGrantedHelp()
	case shell.NotifyPermPrompt:
		return locales.SettingsNotifyWebPromptHelp()
	case shell.NotifyPermDenied:
		return locales.SettingsNotifyWebDeniedHelp()
	case shell.NotifyPermInsecure:
		return locales.SettingsNotifyWebInsecureHelp()
	default:
		return locales.SettingsNotifyWebUnsupportedHelp()
	}
}

func (a View) languageSettingRow() {
	choices := []uikit.SettingsChoice{
		{Value: "", Label: locales.SettingsLanguageSystem()},
		{Value: "en", Label: "English"},
		{Value: "zh-Hans", Label: "简体中文"},
		{Value: "zh-Hant", Label: "繁體中文"},
		{Value: "ja", Label: "日本語"},
	}
	current := func() string {
		_ = a.RevSettingsForm().Get()
		_ = a.RuntimeSettings()
		if a.Actions() == nil {
			return ""
		}
		tag := a.Actions().ChosenLocale()
		if tag == "" || i18n.IsPseudo(tag) {
			return tag
		}
		return i18n.Match([]string{tag}, locales.Supported)
	}
	cur := ui.NewSignal(ui.Untrack(current))
	ui.Watch(current, func(v, _ string) { cur.Set(v) })
	title := locales.SettingsLanguageLabel()
	uikit.SettingsRow(title, nil, func() {
		uikit.SettingsSelect("app-language", title, uikit.SettingsChoiceWidth, cur, choices).OnChange(func() {
			if a.Actions() != nil {
				a.Actions().SetLocale(cur.Peek())
				if a.Store() != nil {
					a.Store().RefreshActivityLocale()
				}
				a.Sync()
			}
		})
	})
}

func (a View) CliSettingRow() {
	c := ui.Current()
	f := a.Form()
	type cliRowKey struct {
		state      cliinstall.State
		reason     string
		target     string
		active     string
		pathDir    string
		busy       bool
		busyAction string
		copied     bool
		errMsg     string
	}
	readKey := func() cliRowKey {
		_ = a.RevSettingsForm().Get()
		_ = a.RuntimeSettings()
		var st cliinstall.Status
		if a.Actions() != nil {
			st = a.Actions().CLIStatus()
		}
		copied := !f.cliCopiedAt.IsZero() && c.Now().Sub(f.cliCopiedAt) < 1500*time.Millisecond
		return cliRowKey{
			state:      st.State,
			reason:     st.Reason,
			target:     st.TargetPath,
			active:     st.ActivePath,
			pathDir:    st.PathDir,
			busy:       f.cliBusy,
			busyAction: f.cliBusyAction,
			copied:     copied,
			errMsg:     f.cliErr,
		}
	}

	ui.Column().Key("cli-install-row").Children(func() {
		ui.DynamicOn(readKey, func(k cliRowKey) {
			helpText, warnTone := cliStatusCopy(k.state, k.reason, k.target, k.active, k.pathDir)
			ui.Row().Style(style.Gap(12), style.MinHeight(uikit.SettingsHelpHeight), style.Dynamic(func() style.Attr {
				if uikit.SettingsRowStacked() {
					return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch), style.Padding(10, 0), style.Gap(8))
				}
				if uikit.SettingsHelpWraps() {
					return style.Of(style.Direction(style.Horizontal), style.Align(style.Center), style.Padding(8, 0))
				}
				return style.Of(style.Direction(style.Horizontal), style.Align(style.Center))
			})).Children(func() {
				ui.Column().Style(style.MinWidth(0), style.Gap(3), uikit.SettingsRowLabelColStyle()).Children(func() {
					ui.Text(locales.SettingsCLITitle()).TooltipTruncated().Style(uikit.SettingsRowTitleStyle())
					helpColor := uitheme.AdaptiveInk.Muted
					if warnTone {
						helpColor = uitheme.AdaptiveInk.Warn
					}
					ui.Text(helpText).Tooltip(helpText).Style(style.FontSize(12), style.TextColor(helpColor), uikit.SettingsHelpTextStyle())
				})
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true), style.Dynamic(func() style.Attr {
					if uikit.SettingsRowStacked() {
						return style.Of(style.Width(style.Fill))
					}
					return style.Of(style.NoShrink(true))
				})).Children(func() {
					if k.state == cliinstall.StateNeedsPath && k.pathDir != "" {
						copyLabel := locales.SettingsCLICopyPath()
						if k.copied {
							copyLabel = locales.ActionCopied()
						}
						uikit.ButtonRooms(uikit.ButtonPlain, copyLabel, nil, false, locales.SettingsCLICopyPath(), locales.ActionCopied()).OnClick(func() {
							if a.Actions() != nil {
								a.Actions().CopyText(fmt.Sprintf(`export PATH="%s:$PATH"`, k.pathDir))
							}
							now := c.Now()
							f.cliCopiedAt = now
							a.Sync()
							c.After(1500*time.Millisecond, func() {
								if f.cliCopiedAt.Equal(now) {
									f.cliCopiedAt = time.Time{}
									a.Sync()
								}
							})
						})
					}

					btnKind := uikit.ButtonPlain
					btnLabel := locales.SettingsCLIInstall()
					disabled := k.busy || k.state == cliinstall.StateUnavailable
					switch {
					case k.busy && k.busyAction == "uninstall":
						btnLabel = locales.SettingsCLIUninstalling()
					case k.busy:
						btnLabel = locales.SettingsCLIInstalling()
					case k.state == cliinstall.StateInstalled || k.state == cliinstall.StateNeedsPath || k.state == cliinstall.StateShadowed:
						btnLabel = locales.SettingsCLIUninstall()
					case k.state == cliinstall.StateConflict:
						btnLabel = locales.SettingsCLIReplace()
					}

					uikit.ButtonRooms(
						btnKind, btnLabel, nil, k.busy,
						locales.SettingsCLIInstall(),
						locales.SettingsCLIInstalling(),
						locales.SettingsCLIUninstall(),
						locales.SettingsCLIUninstalling(),
						locales.SettingsCLIReplace(),
					).Disabled(disabled).OnClick(func() {
						if a.Actions() == nil || f.cliBusy || k.state == cliinstall.StateUnavailable {
							return
						}
						f.cliBusy = true
						f.cliErr = ""
						if k.state == cliinstall.StateInstalled || k.state == cliinstall.StateNeedsPath || k.state == cliinstall.StateShadowed {
							f.cliBusyAction = "uninstall"
							a.Sync()
							a.Actions().UninstallCLI(func(_ cliinstall.Status, errMsg string) {
								f.cliBusy = false
								f.cliBusyAction = ""
								f.cliErr = errMsg
								a.Sync()
							})
							return
						}
						f.cliBusyAction = "install"
						force := k.state == cliinstall.StateConflict
						a.Sync()
						a.Actions().InstallCLI(force, func(_ cliinstall.Status, errMsg string) {
							f.cliBusy = false
							f.cliBusyAction = ""
							f.cliErr = errMsg
							a.Sync()
						})
					})
				})
			})
		})
		ui.Show(func() bool {
			_ = a.RevSettingsForm().Get()
			return f.cliErr != ""
		}, func() {
			ui.Row().Style(style.Padding(0, 0, 12, 0), a.RevealMotion()).Children(func() {
				ui.Text(func() string {
					_ = a.RevSettingsForm().Get()
					return f.cliErr
				}).Style(style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.Bad), style.LineHeight(1.4), style.SingleLine(true), style.Ellipsis("…"))
			})
		})
	})
}

func cliStatusCopy(state cliinstall.State, reason, target, active, pathDir string) (text string, warn bool) {
	switch state {
	case cliinstall.StateInstalled:
		return locales.SettingsCLIInstalled(target), false
	case cliinstall.StateNeedsPath:
		return locales.SettingsCLINeedsPath(pathDir), true
	case cliinstall.StateShadowed:
		return locales.SettingsCLIShadowed(active), true
	case cliinstall.StateConflict:
		return locales.SettingsCLIConflict(target), true
	case cliinstall.StateUnavailable:
		switch reason {
		case cliinstall.ReasonTranslocated:
			return locales.SettingsCLITranslocated(), true
		case cliinstall.ReasonMissingStub:
			return locales.SettingsCLIMissingStub(), false
		default:
			return locales.SettingsCLINotInstalled(), false
		}
	default:
		return locales.SettingsCLINotInstalled(), false
	}
}

func (a View) ShareExtensionSettingRow() {
	a.EnsureSignals()
	f := a.Form()
	type shareExtRowKey struct {
		state      shareext.State
		busy       bool
		busyEnable bool
		errMsg     string
	}
	readStatus := func() shareext.Status {
		_ = a.RevSettingsForm().Get()
		_ = a.RuntimeSettings()
		if a.Actions() == nil {
			return shareext.Status{State: shareext.StateUnavailable}
		}
		return a.Actions().ShareExtensionStatus()
	}
	readKey := func() shareExtRowKey {
		st := readStatus()
		return shareExtRowKey{
			state:      st.State,
			busy:       f.shareExtBusy,
			busyEnable: f.shareExtBusyEnable,
			errMsg:     f.shareExtErr,
		}
	}

	ui.Show(func() bool {
		return readStatus().Available()
	}, func() {
		ui.Column().Key("share-extension-row").Children(func() {
			ui.DynamicOn(readKey, func(k shareExtRowKey) {
				helpText := locales.SettingsShareExtDisabled()
				if k.state == shareext.StateEnabled {
					helpText = locales.SettingsShareExtEnabled()
				}
				ui.Row().Style(style.Gap(12), style.MinHeight(uikit.SettingsHelpHeight), style.Dynamic(func() style.Attr {
					if a.IsPhone() {
						return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch), style.Padding(10, 0), style.Gap(8))
					}
					return style.Of(style.Direction(style.Horizontal), style.Align(style.Center))
				})).Children(func() {
					ui.Column().Style(style.MinWidth(0), style.Gap(3), style.Dynamic(func() style.Attr {
						if a.IsPhone() {
							return style.Of(style.Grow(0), style.Shrink(0), style.Width(style.Fill))
						}
						return style.Of(style.Grow(1), style.Shrink(1))
					})).Children(func() {
						ui.Text(locales.SettingsShareExtTitle()).Style(style.FontSize(13), style.FontWeight(600))
						ui.Text(helpText).Tooltip(helpText).Style(
							style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted), style.LineHeight(1.45),
							style.Dynamic(func() style.Attr {
								if a.IsPhone() {
									return style.Of(style.SingleLine(false))
								}
								return style.Of(style.SingleLine(true), style.Ellipsis("…"))
							}),
						)
					})
					ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true), style.Dynamic(func() style.Attr {
						if a.IsPhone() {
							return style.Of(style.Width(style.Fill))
						}
						return style.Of(style.NoShrink(true))
					})).Children(func() {
						uikit.Button(uikit.ButtonPlain, locales.SettingsShareExtSystemSettings(), nil).OnClick(func() {
							if a.Actions() != nil {
								a.Actions().OpenShareExtensionSettings()
							}
						})
						wantEnable := k.state != shareext.StateEnabled
						btnLabel := locales.SettingsShareExtEnable()
						switch {
						case k.busy && k.busyEnable:
							btnLabel = locales.SettingsShareExtEnabling()
						case k.busy:
							btnLabel = locales.SettingsShareExtDisabling()
						case k.state == shareext.StateEnabled:
							btnLabel = locales.SettingsShareExtDisable()
						}
						uikit.ButtonRooms(
							uikit.ButtonPlain, btnLabel, nil, k.busy,
							locales.SettingsShareExtEnable(),
							locales.SettingsShareExtEnabling(),
							locales.SettingsShareExtDisable(),
							locales.SettingsShareExtDisabling(),
						).Disabled(k.busy).OnClick(func() {
							if a.Actions() == nil || f.shareExtBusy {
								return
							}
							f.shareExtBusy = true
							f.shareExtBusyEnable = wantEnable
							f.shareExtErr = ""
							a.Sync()
							a.Actions().SetShareExtensionEnabled(wantEnable, func(_ shareext.Status, errMsg string) {
								f.shareExtBusy = false
								f.shareExtErr = errMsg
								a.Sync()
							})
						})
					})
				})
			})
			ui.Show(func() bool {
				_ = a.RevSettingsForm().Get()
				return f.shareExtErr != ""
			}, func() {
				ui.Row().Style(style.Padding(0, 0, 12, 0), a.RevealMotion()).Children(func() {
					ui.Text(func() string {
						_ = a.RevSettingsForm().Get()
						return f.shareExtErr
					}).Style(style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.Bad), style.LineHeight(1.4), style.SingleLine(true), style.Ellipsis("…"))
				})
			})
		})
	})
}

// IsBrowserHost reports whether the UI runs inside a browser host rather than
// as a native desktop binary.
func (a View) IsBrowserHost() bool {
	return runtime.GOOS == "js" || a.BrowserConsole() || a.BrowserFiles() != nil || a.BrowserDemo() != nil
}

func (a View) hasLocalDataDir() bool {
	return a.Dirs().Data != "" && !a.IsBrowserHost() && !a.Demo()
}

func (a View) hasWebConsoleURL() bool {
	return a.BrowserFiles() == nil && a.BrowserDemo() == nil && !a.Demo()
}

func (a View) AboutSettings() {
	info := buildinfo.Get()
	ver := updater.DisplayVersion(info.Version)
	if a.Updater() != nil && a.Updater().Current != "" {
		ver = a.Updater().Current
	}
	if commit := uikit.ShortCommit(info.Commit); commit != "" {
		ver += " (" + commit + ")"
	}
	uikit.SettingsCard().Style(style.Gap(6)).Children(func() {
		uikit.Display("AMDL", 28)
		uikit.Mono(ver, 12).Style(style.TextColor(uitheme.AdaptiveInk.Muted))
		ui.Text(locales.AboutDesc()).Style(style.TextColor(uitheme.AdaptiveInk.Muted))
		ui.Text(locales.AboutLicenses()).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted))
		ui.Text(locales.AboutFontLicense()).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted))
		ui.Show(func() bool {
			_ = a.RevSettingsForm().Get()
			_ = a.RuntimeSettings()
			return a.Actions() != nil && a.Actions().FontPackStatus().State == fontpack.StateReady
		}, func() {
			ui.Text(locales.AboutPlexFontLicense()).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted))
		})
		if a.hasLocalDataDir() {
			uikit.MetaText(locales.AboutDataDir(a.Dirs().Data), 11.5).Style(style.TextColor(uitheme.AdaptiveInk.Muted))
		}
		if a.hasWebConsoleURL() {
			ui.Text(func() string {
				_ = a.RevSettingsForm().Get()
				_ = a.RevConn().Get()
				_ = a.RuntimeSettings()
				return locales.AboutWebConsole(a.consoleURL())
			}).TooltipTruncated().Style(func() style.Attr {
				if uitheme.IsCJK() {
					return style.Of(style.FontSize(11.5), style.FontWeight(500), style.FontFeatures("tnum"), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.TextColor(uitheme.AdaptiveInk.Muted))
				}
				return style.Of(style.Font(uitheme.MonoFont), style.FontSize(11.5), style.FontWeight(500), style.FontFeatures("tnum"), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.TextColor(uitheme.AdaptiveInk.Muted))
			}())
		}
	})
}
