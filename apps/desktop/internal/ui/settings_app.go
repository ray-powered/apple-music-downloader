package ui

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
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/updater"
	"amdl/apps/desktop/locales"
	"amdl/internal/buildinfo"
	"amdl/internal/fontpack"
)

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

func (d *BrowserDemo) title() string {
	if d != nil && d.SelfHosted {
		return locales.SidebarWebApp()
	}
	return locales.SidebarDemoMode()
}

func (a *App) demoSettings(d *BrowserDemo) {
	f := &a.set
	if f.demoVersion == nil {
		f.demoVersion = ui.NewSignal(d.Current)
		f.demoDatabase = ui.NewSignal(d.Database)
		f.demoWisp = ui.NewSignal(d.Wisp)
		f.demoSaveError = ui.NewSignal(false)
	}
	choices := make([]settingsChoice, 0, len(d.Versions))
	for _, v := range d.Versions {
		choices = append(choices, settingsChoice{v.ID, v.Label})
	}
	dbChoices := make([]settingsChoice, 0, len(d.Databases))
	for _, db := range d.Databases {
		dbChoices = append(dbChoices, settingsChoice{db.ID, db.Label})
	}
	edited := func() { f.demoSaveError.Set(false) }
	uikit.SettingsGroup("browser-demo-settings", func() {
		if d.AvailableUpdate != nil {
			ui.Show(func() bool {
				_ = a.sig.revUpdater.Get()
				upd := d.AvailableUpdate()
				return upd != nil && upd.Version != ""
			}, func() {
				ui.Column().Key("demo-update-wrap").Style(a.revealMotion()).Children(func() {
					ui.DynamicOn(func() BrowserDemoUpdate {
						_ = a.sig.revUpdater.Get()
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
							button(buttonPrimary, locales.UpdatesInstall(), nil).OnClick(func() {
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
				uikit.SettingsSelect("demo-database", locales.DemoDatabase(), 250, f.demoDatabase, dbChoices).OnChange(edited)
			})
		}
		uikit.SettingsRow(locales.DemoWisp(), nil, func() {
			ui.Row().Style(style.Dynamic(func() style.Attr {
				if a.isPhone() {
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
			ui.Row().Key("demo-save-err").Style(style.Padding(8, 0), style.Align(style.Center), a.revealMotion()).Children(func() {
				ui.Text(locales.DemoSaveError()).Style(style.FontSize(12), style.TextColor(adaptiveInk.Bad))
			})
		})
		ui.Row().Style(style.Align(style.Center), style.Gap(8), style.Dynamic(func() style.Attr {
			if a.isPhone() {
				return style.Of(style.Padding(10, 0), style.MinHeight(settingsRowHeight), style.AlignContent(style.Center), style.Wrap(true))
			}
			return style.Of(style.Height(settingsRowHeight))
		})).Children(func() {
			welcomeLabel := locales.DemoWelcome()
			clearLabel := locales.DemoClear()
			if d.SelfHosted {
				welcomeLabel = locales.WebAppLauncher()
				clearLabel = locales.WebAppClear()
			}
			button(buttonPlain, welcomeLabel, nil).OnClick(d.Welcome)
			button(buttonPlain, clearLabel, nil).OnClick(d.Clear)
			ui.Box().Style(style.Grow(1))
			button(buttonPrimary, locales.DemoApply(), nil).Disabled(func() bool {
				return f.demoVersion.Get() == d.Current && f.demoDatabase.Get() == d.Database && f.demoWisp.Get() == d.Wisp
			}).OnClick(func() {
				var ok bool
				if d.ApplyDatabase != nil {
					ok = d.ApplyDatabase(f.demoVersion.Peek(), f.demoWisp.Peek(), f.demoDatabase.Peek())
				} else if d.Apply != nil {
					ok = d.Apply(f.demoVersion.Peek(), f.demoWisp.Peek())
				}
				f.demoSaveError.Set(!ok)
			})
		})
	})
}

// syncConnectionSettings absorbs genuine live connection changes (mode switches
// or a new active RemoteURL) into the Settings draft and drops stale test state,
// while keeping unsaved RemoteURL edits across Setup cancel or unrelated updates.
func (f *settingsForm) syncConnectionSettings(live mode.Settings) {
	modeChanged := f.draft.Mode != live.Mode
	urlChanged := f.syncedRemoteURL != live.RemoteURL
	if !modeChanged && !urlChanged {
		return
	}
	f.draft.Mode = live.Mode
	f.draft.RemoteURL = live.RemoteURL
	f.syncedRemoteURL = live.RemoteURL
	if f.remoteURLSig != nil {
		f.remoteURLSig.Set(live.RemoteURL)
	}
	if modeChanged || f.tested != live.RemoteURL {
		f.checks, f.testing, f.tested = nil, false, ""
		f.testSeq++
	}
}

func (a *App) connectionSettings() {
	if a.BrowserDemo != nil {
		a.demoSettings(a.BrowserDemo)
		return
	}
	if a.BrowserConsole {
		uikit.SettingsGroup("browser-connection", func() {
			uikit.SettingsRow(locales.SettingsModeRemote(), nil, func() {
				host := hostOf(a.Settings.RemoteURL)
				uikit.MetaText(host, 12).TooltipTruncated().Style(style.TextColor(adaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
			})
			if a.SwitchToClassicConsole != nil {
				uikit.SettingsRow(locales.SettingsWebConsoleTitle(), locales.SettingsWebConsoleBetaHelp, func() {
					button(buttonPlain, locales.ActionSwitchClassicConsole(), nil).OnClick(a.SwitchToClassicConsole)
				})
			}
		})
		return
	}
	c := ui.Current()
	f := &a.set
	d := &f.draft
	f.syncConnectionSettings(a.Settings)
	f.ensureSignals()
	f.remoteURLSig = ui.NewSignal(d.RemoteURL)

	ui.WatchFunc(func() struct{} {
		_ = a.sig.revSettingsForm.Get()
		_ = a.sig.appRuntime.Get()
		return struct{}{}
	}, func(_, _ struct{}) {
		f.syncConnectionSettings(a.Settings)
		f.remoteURLSig.Set(d.RemoteURL)
	}, nil)

	modeSel := ui.NewSelector(ui.NewMemo(func() mode.Kind {
		_ = a.sig.revSettingsForm.Get()
		_ = a.sig.appRuntime.Get()
		return d.Mode
	}))

	ui.Row().Style(style.Gap(14), style.Dynamic(func() style.Attr {
		if a.isPhone() {
			return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch), style.Width(style.Fill))
		}
		return style.Of(style.Direction(style.Horizontal), style.Align(style.Stretch))
	})).Children(func() {
		modeCard := func(m mode.Kind, ic *ui.SVG, title string) {
			off := a.Demo && m == mode.Standalone
			isOn := func() bool {
				return modeSel.Is(m)
			}
			attrs := []style.Attr{
				style.Dynamic(func() style.Attr {
					if a.isPhone() {
						return style.Of(style.Width(style.Fill), style.Grow(0), style.Basis(style.Auto))
					}
					return style.Of(style.Grow(1), style.Basis(0))
				}),
				style.Padding(padCard), style.Gap(8),
				style.Radius(radiusTile), style.BorderWidth(1.5), style.Background(adaptiveInk.Raise),
				style.Direction(style.Vertical), style.Align(style.Start), style.Justify(style.Start),
				style.BorderColor(style.Transparent),
				style.When(isOn, style.BorderColor(adaptiveInk.Accent)),
			}
			if !off {
				attrs = append(attrs, style.Cursor(style.CursorPointer), style.Hover(style.Background(adaptiveInk.Raise2)))
			}
			cardEl := ui.ButtonBase().Key(string(m)).Disabled(off).Label(title).Checked(isOn).Style(attrs...)
			a.bindReturnFocus("setup-mode-"+string(m), cardEl)
			cardEl.OnClick(func() {
				if d.Mode != m {
					if m == mode.Standalone && !a.Demo && a.BrowserDemo == nil && a.localBackendState().Initialized {
						a.startLocal()
						return
					}
					a.rememberSetupReturn("setup-mode-"+string(m), cardEl.FocusVisible())
					a.OpenSetup(m)
				}
			})
			cardEl.Children(func() {
				ui.Icon(ic).Style(style.AlignSelf(style.Start), style.FontSize(22), style.TextColor(func() style.Color {
					if isOn() {
						return adaptiveInk.Accent
					}
					return adaptiveInk.Muted
				}))
				ui.Text(title).Style(style.FontSize(14), style.FontWeight(650))
				if off {
					ui.Text(locales.SetupDemoNoLocal()).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted))
				}
			})
		}
		modeCard(mode.Remote, icServer, locales.SettingsModeRemote())
		modeCard(mode.Standalone, icLaptop, locales.SidebarThisComputer())
	})

	ui.Show(func() bool {
		_ = a.sig.revSettingsForm.Get()
		_ = a.sig.appRuntime.Get()
		return d.Mode != ""
	}, func() {
		ui.Show(func() bool {
			_ = a.sig.revSettingsForm.Get()
			_ = a.sig.appRuntime.Get()
			here := d.Mode == mode.Standalone && a.Settings.Mode == mode.Standalone
			return a.Act.Shared() != "" && here
		}, func() {
			uikit.InlineBanner("", bannerAccent, style.Padding(10, 14), style.Align(style.Start), a.revealMotion()).Children(func() {
				ui.Icon(icLaptop).Style(style.AlignSelf(style.Start), style.FontSize(16), style.TextColor(adaptiveInk.Accent))
				ui.Column().Style(style.Grow(1), style.Shrink(1), style.Gap(3)).Children(func() {
					ui.Text(locales.SettingsUsingSharedTitle()).Style(style.FontSize(12.5), style.FontWeight(650))
					ui.Text(func() string {
						_ = a.sig.revSettingsForm.Get()
						_ = a.sig.appRuntime.Get()
						return locales.SettingsUsingSharedSub(a.Act.Shared())
					}).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.5))
				})
			})
		})
		ui.Show(func() bool {
			_ = a.sig.revSettingsForm.Get()
			_ = a.sig.revServer.Get()
			_ = a.sig.appRuntime.Get()
			if d.Mode != mode.Standalone || a.Settings.Mode != mode.Standalone || a.Demo || a.BrowserDemo != nil || a.BrowserConsole || a.BrowserFiles != nil {
				return false
			}
			if a.Store != nil && a.Store.Server.DownloadsStorage() != nil {
				return true
			}
			return a.localDownloadsDir() != ""
		}, func() {
			a.setupFolderCard(a.localApplied)
		})
		// A test that answers quickly shows no Testing…, no grey button and no
		// dimmed results: they would only flash.
		slowFn := func() bool {
			_ = a.sig.revSettingsForm.Get()
			_ = a.sig.appRuntime.Get()
			return a.waited(f.testing, f.testFrom)
		}

		ui.Show(func() bool {
			_ = a.sig.revSettingsForm.Get()
			_ = a.sig.appRuntime.Get()
			return d.Mode == mode.Remote
		}, func() {
			changed := func() bool {
				_ = a.sig.revSettingsForm.Get()
				_ = a.sig.appRuntime.Get()
				return mode.NormalizeServerURL(f.remoteURLSig.Get()) != mode.NormalizeServerURL(a.Settings.RemoteURL)
			}
			validAddr := func() bool {
				return mode.ValidateServerURL(f.remoteURLSig.Get())
			}
			testInFlightForAddr := func() bool {
				_ = a.sig.revSettingsForm.Get()
				norm := mode.NormalizeServerURL(f.remoteURLSig.Get())
				return (norm != "" && f.inFlight[norm] > 0) || (f.testing && f.tested == norm)
			}
			testFailedForAddr := func() bool {
				_ = a.sig.revSettingsForm.Get()
				return hasBlockingConnFailure(a.checksForServerAddr(f.remoteURLSig.Get()))
			}
			uikit.SettingsCard().Children(func() {
				ui.Column().Style(style.Gap(3)).Children(func() {
					ui.Text(locales.SettingsServerAddress()).Style(style.FontSize(13), style.FontWeight(600))
					ui.Text(locales.SettingsApplyNote()).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted))
				})
				ui.Row().Style(style.Gap(8), style.Dynamic(func() style.Attr {
					if a.isPhone() {
						return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch), style.Width(style.Fill))
					}
					return style.Of(style.Direction(style.Horizontal), style.Align(style.Center))
				})).Children(func() {
					in := uikit.FieldLabeled("addr-remote", locales.SettingsServerAddress(), f.remoteURLSig, "https://amdl.example.com", true)
					in.OnChange(func() {
						d.RemoteURL = f.remoteURLSig.Peek()
						norm := mode.NormalizeServerURL(d.RemoteURL)
						if norm != "" && f.inFlight[norm] > 0 {
							// Keep in-flight state active when editing to an
							// equivalent URL or returning to a URL whose test
							// has not yet completed.
							f.testing = true
							f.tested = norm
							f.checks = nil
							a.Sync()
							return
						}
						f.testing = false
						if norm != "" && f.testedChecks != nil {
							if cached, ok := f.testedChecks[norm]; ok {
								f.checks = cached
								f.tested = norm
							} else {
								f.checks, f.tested = nil, ""
							}
						} else {
							f.checks, f.tested = nil, ""
						}
						a.Sync()
					})
					ui.Row().Style(style.Gap(8), style.Wrap(true), style.Align(style.Center), style.Dynamic(func() style.Attr {
						if a.isPhone() {
							return style.Of(style.Justify(style.End))
						}
						return style.Of(style.NoShrink(true))
					})).Children(func() {
						ui.DynamicOn(slowFn, func(slow bool) {
							text := locales.ActionTestConnection()
							if slow {
								text = locales.ActionTesting()
							}
							uikit.ButtonRooms(buttonPlain, text, nil, false, locales.ActionTestConnection(), locales.ActionTesting()).Disabled(func() bool {
								return slowFn() || !validAddr()
							}).OnClick(func() {
								addr := f.remoteURLSig.Peek()
								if !f.testing && mode.ValidateServerURL(addr) {
									a.runTest(addr, c.Now())
								}
							})
						})
						button(buttonPrimary, locales.ActionApply(), nil).Disabled(func() bool {
							return !changed() || !validAddr() || testInFlightForAddr() || testFailedForAddr()
						}).OnClick(func() {
							addr := f.remoteURLSig.Peek()
							norm := mode.NormalizeServerURL(addr)
							if !mode.ValidateServerURL(addr) || f.inFlight[norm] > 0 || (f.testing && f.tested == norm) || hasBlockingConnFailure(a.checksForServerAddr(addr)) {
								return
							}
							d.RemoteURL = addr
							next := a.Settings
							next.RemoteURL = d.RemoteURL
							a.Act.ApplySettings(next)
							a.Sync()
						})
					})
				})
				ui.Show(func() bool {
					addr := strings.TrimSpace(f.remoteURLSig.Get())
					return addr != "" && !mode.ValidateServerURL(addr)
				}, func() {
					ui.Text(locales.ConnInvalidAddress()).Style(style.FontSize(12), style.TextColor(adaptiveInk.Bad))
				})
				ui.Show(func() bool {
					return changed() && validAddr() && testInFlightForAddr()
				}, func() {
					ui.Text(locales.ConnTestingHint()).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted))
				})
				ui.Show(func() bool {
					return changed() && validAddr() && !testInFlightForAddr() && testFailedForAddr()
				}, func() {
					ui.Text(locales.ConnApplyFailedHint()).Style(style.FontSize(12), style.TextColor(adaptiveInk.Bad))
				})
				ui.Show(func() bool {
					_ = a.sig.revSettingsForm.Get()
					_ = a.sig.appRuntime.Get()
					return len(f.checks) > 0
				}, func() {
					ui.Column().Style(a.revealMotion(), ui.LiveOpacity(func() float32 {
						if slowFn() {
							return 0.5
						}
						return 1
					})).Children(func() {
						ui.Dynamic(func() {
							_ = a.sig.revSettingsForm.Get()
							_ = a.sig.appRuntime.Get()
							if len(f.checks) > 0 {
								a.checkList(f.checks)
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

func (a *App) checksForServerAddr(raw string) []mode.Check {
	f := &a.set
	norm := mode.NormalizeServerURL(raw)
	if norm == "" {
		return nil
	}
	if f.testedChecks != nil {
		if checks, ok := f.testedChecks[norm]; ok {
			return checks
		}
	}
	if mode.NormalizeServerURL(f.tested) == norm {
		return f.checks
	}
	return nil
}

func (a *App) runTest(addr string, now time.Time) {
	f := &a.set
	norm := mode.NormalizeServerURL(addr)
	if f.inFlight == nil {
		f.inFlight = map[string]int{}
	}
	f.inFlight[norm]++
	f.testSeq++
	seq := f.testSeq
	f.testing, f.tested, f.testFrom, f.checks = true, norm, now, nil
	a.Sync()
	a.Act.TestServer(addr, func(checks []mode.Check) {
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
		curNorm := mode.NormalizeServerURL(f.remoteURLSig.Peek())
		if curNorm == norm {
			f.testing = f.inFlight[norm] > 0
			if seq >= f.testedSeq[norm] {
				f.checks, f.tested = checks, norm
			}
			a.Sync()
		} else if f.tested == norm && f.testSeq == seq {
			f.testing = false
			a.Sync()
		}
	})
}

func (a *App) checkList(checks []mode.Check) {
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
	tone := bannerOK
	if hasErr {
		tone = bannerBad
	} else if hasWarn {
		tone = bannerWarn
	}
	uikit.InlineBannerColumn("", tone, style.Padding(4, 14), style.Gap(0)).Dividers(style.Rule{Width: 1, Color: adaptiveInk.Line}).Children(func() {
		for i, ch := range checks {
			ui.Row().Key(i).Style(style.Gap(10), style.Padding(7, 0, 7, 0), style.Align(style.Center)).Children(func() {
				ic, col := icCheck, adaptiveInk.OK
				if !ch.OK {
					if ch.Advisory {
						ic, col = icWarn, adaptiveInk.Warn
					} else {
						ic, col = icCross, adaptiveInk.Bad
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
				uikit.MetaText(note, 11).Style(style.TextColor(adaptiveInk.Faint))
			})
		}
	})
}

func (a *App) appearanceSettings() {
	f := &a.set
	f.ensureSignals()
	ui.Watch(func() int {
		_ = a.sig.revSettingsForm.Get()
		_ = a.sig.appRuntime.Get()
		for i, n := range themeNames {
			if n == a.Settings.Theme {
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
					next := a.Settings
					next.Theme = themeNames[idx]
					f.draft.Theme = next.Theme
					a.Act.ApplySettings(next)
					a.Sync()
				})
			})
			a.settingsChildren(a.showThemePairing, a.themePairingRow)
		})
		a.themeSettingsBlock()
	})
	a.themeEditorSection()
	a.set.opening.afterGroup("appearance", a.appearancePreferences)
}

func (a *App) appearancePreferences() {
	uikit.SettingsGroup("preferences", func() {
		a.languageSettingRow()
		a.fontSettingRow()
		a.notifySettingRow()
		ui.Show(func() bool {
			_ = a.sig.revSettingsForm.Get()
			_ = a.sig.appRuntime.Get()
			return a.BrowserFiles == nil && a.Settings.Mode == mode.Standalone
		}, func() {
			awakeSig := ui.NewSignal(a.Settings.KeepAwake)
			ui.Watch(func() bool {
				_ = a.sig.revSettingsForm.Get()
				_ = a.sig.appRuntime.Get()
				return a.Settings.KeepAwake
			}, func(v, _ bool) {
				awakeSig.Set(v)
			})
			uikit.SettingsSwitch("awake", awakeSig, locales.SettingsKeepAwakeTitle(), locales.SettingsKeepAwakeHelp()).OnChange(func() {
				next := a.Settings
				next.KeepAwake = awakeSig.Peek()
				a.Act.ApplySettings(next)
				a.Sync()
			})
		})
		if !a.isBrowserHost() {
			a.cliSettingRow()
			a.shareExtensionSettingRow()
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

func (a *App) fontSettingRow() {
	type fontRowKey struct {
		state           fontpack.State
		format          fontpack.Format
		systemInstalled bool
		totalBytes      int64
		installedBytes  int64
		fontPref        string
	}
	readStatus := func() fontpack.Status {
		_ = a.sig.revSettingsForm.Get()
		_ = a.sig.appRuntime.Get()
		if a.Act == nil {
			return fontpack.Status{State: fontpack.StateUnavailable}
		}
		return a.Act.FontPackStatus()
	}
	readKey := func() fontRowKey {
		st := readStatus()
		return fontRowKey{
			state:           st.State,
			format:          st.Format,
			systemInstalled: st.SystemInstalled,
			totalBytes:      st.TotalBytes,
			installedBytes:  st.InstalledBytes,
			fontPref:        a.Settings.Font,
		}
	}

	ui.Show(func() bool {
		return readStatus().State != fontpack.StateUnavailable
	}, func() {
		fontSig := ui.NewSignal(0)
		ui.Watch(func() int {
			_ = a.sig.revSettingsForm.Get()
			_ = a.sig.appRuntime.Get()
			if a.Settings.Font == "plex" {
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
								next := a.Settings
								if idx == 1 {
									next.Font = "plex"
								} else {
									next.Font = ""
								}
								a.Act.ApplySettings(next)
								a.Sync()
							})
							if !k.systemInstalled {
								button(buttonPlain, locales.ActionRemove(), nil).OnClick(func() {
									if a.Act != nil {
										a.Act.UninstallFontPack()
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
							buttonPlain, btnLabel, nil, downloading,
							locales.ActionDownload(),
							locales.SettingsFontDownloading(),
							locales.ActionRetry(),
						).Disabled(downloading).OnClick(func() {
							if a.Act != nil && !downloading {
								a.Act.InstallFontPack()
							}
						})
					})
				})
			})
			ui.Show(func() bool {
				st := readStatus()
				return st.State == fontpack.StateError && st.Error != ""
			}, func() {
				ui.Row().Style(style.Padding(0, 0, 8, 0), a.revealMotion()).Children(func() {
					ui.Text(func() string {
						return readStatus().Error
					}).TooltipTruncated().Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Bad), style.LineHeight(1.4), style.SingleLine(true), style.Ellipsis("…"))
				})
			})
		})
	})
}

func (a *App) notifySettingRow() {
	f := &a.set
	if a.NotifyPermission != nil {
		readPerm := func() shell.NotifyPermission {
			_ = a.sig.revSettingsForm.Get()
			_ = a.sig.appRuntime.Get()
			return a.NotifyPermission()
		}
		initOn := a.Settings.Notify && a.NotifyPermission() == shell.NotifyPermGranted
		notifySig := ui.NewSignal(initOn)
		ui.Watch(func() bool {
			perm := readPerm()
			return a.Settings.Notify && perm == shell.NotifyPermGranted
		}, func(v, _ bool) {
			notifySig.Set(v)
		})
		disabledFn := func() bool { return !readPerm().Available() }
		helpFn := func() string { return webNotifyHelp(readPerm()) }
		uikit.SettingsSwitchDynamic("notify", notifySig, locales.SettingsNotifyTitle(), helpFn, disabledFn).OnChange(func() {
			on := notifySig.Peek()
			if !on {
				next := a.Settings
				next.Notify = false
				f.draft.Notify = false
				a.Act.ApplySettings(next)
				a.Sync()
				return
			}
			perm := a.NotifyPermission()
			if perm == shell.NotifyPermGranted {
				next := a.Settings
				next.Notify = true
				f.draft.Notify = true
				a.Act.ApplySettings(next)
				a.Sync()
				return
			}
			if perm != shell.NotifyPermPrompt || a.RequestNotifyPermission == nil {
				notifySig.Set(false)
				a.Sync()
				return
			}
			// Keep toggle off until the browser grants permission, while
			// requesting permission synchronously inside this click gesture.
			notifySig.Set(false)
			a.RequestNotifyPermission(func(res shell.NotifyPermission) {
				granted := res == shell.NotifyPermGranted
				notifySig.Set(granted)
				if granted {
					next := a.Settings
					next.Notify = true
					f.draft.Notify = true
					a.Act.ApplySettings(next)
				}
				a.Sync()
			})
		})
		return
	}
	notifySig := ui.NewSignal(a.Settings.Notify)
	ui.Watch(func() bool {
		_ = a.sig.revSettingsForm.Get()
		_ = a.sig.appRuntime.Get()
		return a.Settings.Notify
	}, func(v, _ bool) {
		notifySig.Set(v)
	})
	notifyHelp := ""
	if runtime.GOOS == "darwin" {
		notifyHelp = locales.SettingsNotifyMacHelp()
	}
	uikit.SettingsSwitch("notify", notifySig, locales.SettingsNotifyTitle(), notifyHelp).OnChange(func() {
		on := notifySig.Peek()
		next := a.Settings
		next.Notify = on
		f.draft.Notify = on
		a.Act.ApplySettings(next)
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

func (a *App) languageSettingRow() {
	choices := []settingsChoice{
		{"", locales.SettingsLanguageSystem()},
		{"en", "English"},
		{"zh-Hans", "简体中文"},
		{"zh-Hant", "繁體中文"},
		{"ja", "日本語"},
	}
	current := func() string {
		_ = a.sig.revSettingsForm.Get()
		_ = a.sig.appRuntime.Get()
		if a.Act == nil {
			return ""
		}
		tag := a.Act.ChosenLocale()
		if tag == "" || i18n.IsPseudo(tag) {
			return tag
		}
		return i18n.Match([]string{tag}, locales.Supported)
	}
	cur := ui.NewSignal(ui.Untrack(current))
	ui.Watch(current, func(v, _ string) { cur.Set(v) })
	title := locales.SettingsLanguageLabel()
	uikit.SettingsRow(title, nil, func() {
		uikit.SettingsSelect("app-language", title, settingsChoiceWidth, cur, choices).OnChange(func() {
			if a.Act != nil {
				a.Act.SetLocale(cur.Peek())
				if a.Store != nil {
					a.Store.RefreshActivityLocale()
				}
				a.Sync()
			}
		})
	})
}

func (a *App) cliSettingRow() {
	c := ui.Current()
	f := &a.set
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
		_ = a.sig.revSettingsForm.Get()
		_ = a.sig.appRuntime.Get()
		var st cliinstall.Status
		if a.Act != nil {
			st = a.Act.CLIStatus()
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
			ui.Row().Style(style.Gap(12), style.MinHeight(settingsHelpHeight), style.Dynamic(func() style.Attr {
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
					helpColor := adaptiveInk.Muted
					if warnTone {
						helpColor = adaptiveInk.Warn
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
						uikit.ButtonRooms(buttonPlain, copyLabel, nil, false, locales.SettingsCLICopyPath(), locales.ActionCopied()).OnClick(func() {
							if a.Act != nil {
								a.Act.CopyText(fmt.Sprintf(`export PATH="%s:$PATH"`, k.pathDir))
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

					btnKind := buttonPlain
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
						if a.Act == nil || f.cliBusy || k.state == cliinstall.StateUnavailable {
							return
						}
						f.cliBusy = true
						f.cliErr = ""
						if k.state == cliinstall.StateInstalled || k.state == cliinstall.StateNeedsPath || k.state == cliinstall.StateShadowed {
							f.cliBusyAction = "uninstall"
							a.Sync()
							a.Act.UninstallCLI(func(_ cliinstall.Status, errMsg string) {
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
						a.Act.InstallCLI(force, func(_ cliinstall.Status, errMsg string) {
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
			_ = a.sig.revSettingsForm.Get()
			return f.cliErr != ""
		}, func() {
			ui.Row().Style(style.Padding(0, 0, 12, 0), a.revealMotion()).Children(func() {
				ui.Text(func() string {
					_ = a.sig.revSettingsForm.Get()
					return f.cliErr
				}).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Bad), style.LineHeight(1.4), style.SingleLine(true), style.Ellipsis("…"))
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

func (a *App) shareExtensionSettingRow() {
	a.ensureSignals()
	f := &a.set
	type shareExtRowKey struct {
		state      shareext.State
		busy       bool
		busyEnable bool
		errMsg     string
	}
	readStatus := func() shareext.Status {
		_ = a.sig.revSettingsForm.Get()
		_ = a.sig.appRuntime.Get()
		if a.Act == nil {
			return shareext.Status{State: shareext.StateUnavailable}
		}
		return a.Act.ShareExtensionStatus()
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
				ui.Row().Style(style.Gap(12), style.MinHeight(settingsHelpHeight), style.Dynamic(func() style.Attr {
					if a.isPhone() {
						return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch), style.Padding(10, 0), style.Gap(8))
					}
					return style.Of(style.Direction(style.Horizontal), style.Align(style.Center))
				})).Children(func() {
					ui.Column().Style(style.MinWidth(0), style.Gap(3), style.Dynamic(func() style.Attr {
						if a.isPhone() {
							return style.Of(style.Grow(0), style.Shrink(0), style.Width(style.Fill))
						}
						return style.Of(style.Grow(1), style.Shrink(1))
					})).Children(func() {
						ui.Text(locales.SettingsShareExtTitle()).Style(style.FontSize(13), style.FontWeight(600))
						ui.Text(helpText).Tooltip(helpText).Style(
							style.FontSize(12), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.45),
							style.Dynamic(func() style.Attr {
								if a.isPhone() {
									return style.Of(style.SingleLine(false))
								}
								return style.Of(style.SingleLine(true), style.Ellipsis("…"))
							}),
						)
					})
					ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true), style.Dynamic(func() style.Attr {
						if a.isPhone() {
							return style.Of(style.Width(style.Fill))
						}
						return style.Of(style.NoShrink(true))
					})).Children(func() {
						button(buttonPlain, locales.SettingsShareExtSystemSettings(), nil).OnClick(func() {
							if a.Act != nil {
								a.Act.OpenShareExtensionSettings()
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
							buttonPlain, btnLabel, nil, k.busy,
							locales.SettingsShareExtEnable(),
							locales.SettingsShareExtEnabling(),
							locales.SettingsShareExtDisable(),
							locales.SettingsShareExtDisabling(),
						).Disabled(k.busy).OnClick(func() {
							if a.Act == nil || f.shareExtBusy {
								return
							}
							f.shareExtBusy = true
							f.shareExtBusyEnable = wantEnable
							f.shareExtErr = ""
							a.Sync()
							a.Act.SetShareExtensionEnabled(wantEnable, func(_ shareext.Status, errMsg string) {
								f.shareExtBusy = false
								f.shareExtErr = errMsg
								a.Sync()
							})
						})
					})
				})
			})
			ui.Show(func() bool {
				_ = a.sig.revSettingsForm.Get()
				return f.shareExtErr != ""
			}, func() {
				ui.Row().Style(style.Padding(0, 0, 12, 0), a.revealMotion()).Children(func() {
					ui.Text(func() string {
						_ = a.sig.revSettingsForm.Get()
						return f.shareExtErr
					}).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Bad), style.LineHeight(1.4), style.SingleLine(true), style.Ellipsis("…"))
				})
			})
		})
	})
}

// isBrowserHost reports whether the UI runs inside a browser host rather than
// as a native desktop binary.
func (a *App) isBrowserHost() bool {
	return runtime.GOOS == "js" || a.BrowserConsole || a.BrowserFiles != nil || a.BrowserDemo != nil
}

func (a *App) hasLocalDataDir() bool {
	return a.Dirs.Data != "" && !a.isBrowserHost() && !a.Demo
}

func (a *App) hasWebConsoleURL() bool {
	return a.BrowserFiles == nil && a.BrowserDemo == nil && !a.Demo
}

func (a *App) aboutSettings() {
	info := buildinfo.Get()
	ver := updater.DisplayVersion(info.Version)
	if a.Updater != nil && a.Updater.Current != "" {
		ver = a.Updater.Current
	}
	if commit := shortCommit(info.Commit); commit != "" {
		ver += " (" + commit + ")"
	}
	uikit.SettingsCard().Style(style.Gap(6)).Children(func() {
		uikit.Display("AMDL", 28)
		uikit.Mono(ver, 12).Style(style.TextColor(adaptiveInk.Muted))
		ui.Text(locales.AboutDesc()).Style(style.TextColor(adaptiveInk.Muted))
		ui.Text(locales.AboutLicenses()).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted))
		ui.Text(locales.AboutFontLicense()).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted))
		ui.Show(func() bool {
			_ = a.sig.revSettingsForm.Get()
			_ = a.sig.appRuntime.Get()
			return a.Act != nil && a.Act.FontPackStatus().State == fontpack.StateReady
		}, func() {
			ui.Text(locales.AboutPlexFontLicense()).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted))
		})
		if a.hasLocalDataDir() {
			uikit.MetaText(locales.AboutDataDir(a.Dirs.Data), 11.5).Style(style.TextColor(adaptiveInk.Muted))
		}
		if a.hasWebConsoleURL() {
			ui.Text(func() string {
				_ = a.sig.revSettingsForm.Get()
				_ = a.sig.revConn.Get()
				_ = a.sig.appRuntime.Get()
				return locales.AboutWebConsole(a.consoleURL())
			}).TooltipTruncated().Style(func() style.Attr {
				if isCJK() {
					return style.Of(style.FontSize(11.5), style.FontWeight(500), style.FontFeatures("tnum"), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.TextColor(adaptiveInk.Muted))
				}
				return style.Of(style.Font(MonoFont), style.FontSize(11.5), style.FontWeight(500), style.FontFeatures("tnum"), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.TextColor(adaptiveInk.Muted))
			}())
		}
	})
}
