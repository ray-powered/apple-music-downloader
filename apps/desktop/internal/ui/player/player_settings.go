package player

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/playerstate"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/format"
)

func (a View) PlayerSettings() {
	c := ui.Current()
	p := a.Player()
	triggerInspect := func() {
		if p.Inspect != nil {
			c.Post(func() { p.Inspect("inspect") })
		}
	}
	if ui.Untrack(a.SettingsPage().Get) == "playback" {
		triggerInspect()
	}
	ui.Watch(a.SettingsPage().Get, func(page, prev string) {
		if page == "playback" && prev != "playback" {
			triggerInspect()
		}
	})
	ui.Column().Style(s.Gap(14), a.RevealMotion()).Children(func() {
		ui.Column().Style(s.Gap(8)).Children(func() {
			uikit.SettingsHeading(locales.SettingsPlaybackStream())
			a.streamSettings()
		})
		ui.Column().Style(s.Gap(8)).Children(func() {
			uikit.SettingsHeading(locales.SettingsPlaybackOutput())
			a.playerOutputSettings()
		})
		ui.Column().Style(s.Gap(8)).Children(func() {
			uikit.SettingsHeading(locales.PlayerLyrics())
			a.playerLyricsSettings()
		})
		if p.NotchAvailable {
			ui.Column().Style(s.Gap(8)).Children(func() {
				uikit.SettingsHeading(locales.PlayerNotchTitle())
				a.playerNotchSettings()
			})
		}
		if !p.HideCache {
			a.playbackCache()
		}
	})
}

// Keep unrelated connection edits in the draft. Playback settings take
// effect immediately and are independent of the backend's download profile.
func (a View) ChangePlayback(edit func(*mode.Settings)) {
	next := a.Settings()
	edit(&next)
	previous := a.Settings().AudioPreferences
	prevLyricSize := a.Settings().LyricSize
	prevSubOffset := a.Settings().SubtitleOffsetMS
	prevNotch := [4]bool{a.Settings().NotchPlayer, a.Settings().NotchActivity, a.Settings().NotchVirtual, a.Settings().NotchGreeted}
	a.SettingsDraft().AudioPreferences = next.AudioPreferences
	a.SettingsDraft().LyricSize = next.LyricSize
	a.SettingsDraft().SubtitleOffsetMS = next.SubtitleOffsetMS
	a.SettingsDraft().NotchPlayer = next.NotchPlayer
	a.SettingsDraft().NotchActivity = next.NotchActivity
	a.SettingsDraft().NotchVirtual = next.NotchVirtual
	a.SettingsDraft().NotchGreeted = next.NotchGreeted
	a.Actions().ApplySettings(next)
	if [4]bool{next.NotchPlayer, next.NotchActivity, next.NotchVirtual, next.NotchGreeted} != prevNotch {
		a.Sync()
	}
	p := a.Player()
	if next.LyricSize != prevLyricSize && p != nil && p.LyricSizeRev != nil {
		uikit.BumpSignal(p.LyricSizeRev)
	}
	if next.SubtitleOffsetMS != prevSubOffset && p != nil && p.subtitleOffsetRev != nil {
		uikit.BumpSignal(p.subtitleOffsetRev)
	}
	if next.AudioPreferences != previous && p.Configure != nil {
		p.Configure(next.AudioPreferences)
	}
	if next.CacheMiB != previous.CacheMiB && p.Inspect != nil {
		p.Inspect("limit")
	}
}

func (a View) playbackChoice(key, title, current string, choices []uikit.SettingsChoice, edit func(*mode.Settings, string)) {
	value := ui.NewSignal(current)
	uikit.SettingsSelect("player-"+key, title, uikit.SettingsChoiceWidth, value, choices).OnChange(func() {
		a.ChangePlayback(func(next *mode.Settings) { edit(next, value.Peek()) })
	})
}

func (a View) playbackSwitch(key, title string, help func() string, initial bool, edit func(*mode.Settings, bool)) {
	a.playbackSwitchDisabled(key, title, help, initial, nil, edit)
}

func (a View) playbackSwitchDisabled(key, title string, help func() string, initial bool, disabled func() bool, edit func(*mode.Settings, bool)) {
	on := ui.NewSignal(initial)
	uikit.SettingsSwitchDynamic("player-"+key, on, title, help, disabled).OnChange(func() {
		a.ChangePlayback(func(next *mode.Settings) { edit(next, on.Peek()) })
	})
}

func (a View) streamSettings() {
	prefs := a.Settings().Stream.Normalized()
	uikit.SettingsGroup("playback-stream", func() {
		level := ui.NewSignal(prefs.Level)
		uikit.SettingsRow(locales.PlayerStreamQuality(), func() string {
			desc := "ALAC ≤ 24-bit/48 kHz"
			switch level.Get() {
			case "efficient":
				desc = "HE-AAC · 64 kbps"
			case "high":
				desc = "AAC · 256 kbps"
			case "hires":
				desc = "ALAC ≤ 24-bit/192 kHz"
			}
			help := locales.PlayerStreamHelp()
			if a.Player() != nil && a.Player().RemoteSource != nil && a.Player().RemoteSource.Get() {
				help = locales.PlayerStreamAppliesNext()
			}
			return desc + " · " + help
		}, func() {
			a.playbackChoice("quality", locales.PlayerStreamQuality(), prefs.Level, []uikit.SettingsChoice{
				{Value: "efficient", Label: locales.PlayerEfficient()}, {Value: "high", Label: locales.PlayerHigh()},
				{Value: "lossless", Label: locales.PlayerLossless()}, {Value: "hires", Label: locales.PlayerHiRes()},
			}, func(s *mode.Settings, v string) { s.Stream.Level = v; level.Set(v) })
		})
		policy := ui.NewSignal(prefs.Policy)
		uikit.SettingsRow(locales.PlayerPolicy(), func() string {
			switch policy.Get() {
			case "stable":
				return locales.PlayerStableHelp()
			case "strict":
				return locales.PlayerStrictHelp()
			default:
				return locales.PlayerQualityHelp()
			}
		}, func() {
			a.playbackChoice("policy", locales.PlayerPolicy(), prefs.Policy, []uikit.SettingsChoice{
				{Value: "", Label: locales.PlayerPreferQuality()}, {Value: "stable", Label: locales.PlayerPreferStable()}, {Value: "strict", Label: locales.PlayerStrict()},
			}, func(s *mode.Settings, v string) { s.Stream.Policy = v; policy.Set(v) })
		})
		atmos := ui.NewSignal(prefs.Atmos)
		uikit.SettingsRow("Dolby Atmos", locales.PlayerAtmosHelp, func() {
			a.playbackChoice("atmos", "Dolby Atmos", prefs.Atmos, []uikit.SettingsChoice{
				{Value: "", Label: locales.PlayerOff()}, {Value: "ec3", Label: locales.PlayerSpatialMode()}, {Value: "headphones", Label: locales.PlayerHeadphones()}, {Value: "speakers", Label: locales.PlayerSpeakers()},
			}, func(s *mode.Settings, v string) { s.Stream.Atmos = v; atmos.Set(v) })
		})
		if runtime.GOOS != "js" {
			ui.Show(func() bool { return atmos.Get() == "ec3" }, func() {
				spatialPrefs := a.Settings().Spatial.Normalized()
				uikit.SettingsRow(locales.PlayerSpatialOutput(), locales.PlayerSpatialOutputHelp, func() {
					a.playbackChoice("spatial-output", locales.PlayerSpatialOutput(), spatialPrefs.Output, []uikit.SettingsChoice{
						{Value: "binaural", Label: locales.PlayerBinaural()},
						{Value: "5.1", Label: "5.1"},
						{Value: "7.1", Label: "7.1"},
						{Value: "5.1.2", Label: "5.1.2"},
						{Value: "7.1.4", Label: "7.1.4"},
					}, func(s *mode.Settings, v string) { s.Spatial.Output = v })
				})
			})
		}
		a.playbackSwitchDisabled("history", locales.PlayerHistory(), func() string {
			if a.LocalAccountMissing() {
				return locales.SettingsRequiresLocalAccount()
			}
			return locales.PlayerHistoryHelp()
		}, a.Settings().ListeningHistory, a.LocalAccountMissing,
			func(s *mode.Settings, v bool) { s.ListeningHistory = v })
	})
}

func (a View) playerOutputSettings() {
	prefs := a.Settings().AudioPreferences.Normalized()
	uikit.SettingsGroup("playback-output", func() {
		if !a.Player().HideOutputDevice {
			a.outputDevice()
		}
		uikit.SettingsRow(locales.PlayerTransition(), locales.PlayerTransitionHelp, func() {
			options := []uikit.SettingsChoice{{Value: "0", Label: locales.PlayerGapless()}}
			for _, n := range []string{"3", "6", "9"} {
				options = append(options, uikit.SettingsChoice{Value: n, Label: locales.PlayerCrossfadeOption(n)})
			}
			a.playbackChoice("transition", locales.PlayerTransition(), strconv.Itoa(prefs.CrossfadeSeconds), options,
				func(s *mode.Settings, v string) { s.CrossfadeSeconds, _ = strconv.Atoi(v) })
		})
		a.playbackSwitch("soundcheck", locales.PlayerSoundCheck(), locales.PlayerSoundHelp, prefs.SoundCheck,
			func(s *mode.Settings, v bool) { s.SoundCheck = v })
		if runtime.GOOS == "darwin" {
			a.playbackSwitch("rate", locales.PlayerRateTitle(), locales.PlayerRateHelp, prefs.MatchRate,
				func(s *mode.Settings, v bool) { s.MatchRate = v })
		}
	})
}

func (a View) playerLyricsSettings() {
	a.EnsureSettingsSignals()
	draft := a.LyricSizeDraft()
	dirty := a.LyricSizeDirty()
	invalid := a.LyricSizeInvalid()
	uikit.SettingsGroup("playback-lyrics", func() {
		saved := func() string {
			if a.Player() != nil && a.Player().LyricSizeRev != nil {
				_ = a.Player().LyricSizeRev.Get()
			}
			_ = a.RevSettingsForm().Get()
			return mode.NormalizeLyricSize(a.Settings().LyricSize)
		}
		ui.Column().Children(func() {
			uikit.SettingsRow(locales.PlayerLyricSize(), locales.PlayerLyricSizeHelp, func() {
				a.EditableCombo(uikit.EditableComboSpec{
					Key:         "player-lyric-size",
					Title:       locales.PlayerLyricSize(),
					Placeholder: "100",
					Unit:        "%",
					Choices: []uikit.SettingsChoice{
						{Value: mode.LyricSizeSmall, Label: locales.PlayerLyricSizeSmall()},
						{Value: mode.LyricSizeStandard, Label: locales.PlayerLyricSizeStandard()},
						{Value: mode.LyricSizeLarge, Label: locales.PlayerLyricSizeLarge()},
						{Value: mode.LyricSizeExtraLarge, Label: locales.PlayerLyricSizeExtraLarge()},
					},
					Saved: saved,
					Shown: func(bool) string {
						if dirty.Get() {
							return draft.Get()
						}
						return strconv.Itoa(mode.LyricSizePercent(saved()))
					},
					IsDirty: func() (string, bool) {
						return draft.Peek(), dirty.Peek()
					},
					SetDraft: func(v string) {
						draft.Set(v)
						dirty.Set(true)
					},
					ClearDraft: func() {
						dirty.Set(false)
						draft.Set("")
						invalid.Set(false)
					},
					Parse: mode.ParseLyricSize,
					OnInvalid: func() {
						invalid.Set(true)
					},
					Apply: func(v string) {
						dirty.Set(false)
						draft.Set("")
						invalid.Set(false)
						a.ChangePlayback(func(next *mode.Settings) { next.LyricSize = mode.NormalizeLyricSize(v) })
					},
				})
			})
			ui.Show(invalid.Get, func() {
				ui.Text(locales.PlayerLyricSizeHint).Style(s.Padding(0, 0, 10, 0), s.FontSize(12), s.TextColor(uitheme.AdaptiveInk.Bad), s.LineHeight(1.45), a.RevealMotion())
			})
		})
	})
}

func (a View) playerNotchSettings() {
	notchOn := ui.NewSignal(a.Settings().NotchPlayer)
	activityOn := ui.NewSignal(a.Settings().NotchActivity)
	virtualOn := ui.NewSignal(a.Settings().NotchVirtual)
	ui.WatchFunc(func() [3]bool {
		_ = a.RevSettingsForm().Get()
		_ = a.RuntimeSettings()
		return [3]bool{a.Settings().NotchPlayer, a.Settings().NotchActivity, a.Settings().NotchVirtual}
	}, func(v, _ [3]bool) {
		a.SettingsDraft().NotchPlayer = v[0]
		a.SettingsDraft().NotchActivity = v[1]
		a.SettingsDraft().NotchVirtual = v[2]
		a.SettingsDraft().NotchGreeted = a.Settings().NotchGreeted
		notchOn.Set(v[0])
		activityOn.Set(v[1])
		virtualOn.Set(v[2])
	}, nil)
	uikit.SettingsGroup("playback-notch", func() {
		ui.Column().Children(func() {
			uikit.SettingsSwitch("player-notch", notchOn, locales.PlayerNotchShow(), locales.PlayerNotchShowHelp()).OnChange(func() {
				on := notchOn.Peek()
				a.ChangePlayback(func(next *mode.Settings) {
					next.NotchPlayer = on
					if on {
						next.NotchGreeted = true
					}
				})
			})
			a.SettingsChildren(notchOn.Get, func() {
				uikit.SettingsSwitch("player-notch-activity", activityOn, locales.PlayerNotchActivity(), locales.PlayerNotchActivityHelp()).OnChange(func() {
					on := activityOn.Peek()
					a.ChangePlayback(func(next *mode.Settings) { next.NotchActivity = on })
				})
				uikit.SettingsSwitch("player-notch-virtual", virtualOn, locales.PlayerNotchVirtual(), locales.PlayerNotchVirtualHelp()).OnChange(func() {
					on := virtualOn.Peek()
					a.ChangePlayback(func(next *mode.Settings) { next.NotchVirtual = on })
				})
			})
		})
	})
}

func (a View) outputDevice() {
	p := a.Player()
	uikit.SettingsRow(locales.PlayerOutput(), func() string {
		st := p.Status.Get()
		if st.DeviceUnavailable {
			return locales.PlayerOutputError()
		}
		if d := p.Details.Get(); d != nil && d.DeviceError {
			return locales.PlayerOutputMissing()
		}
		return signalLabel(st)
	}, func() {
		// Keep the trigger and popup mounted while the asynchronous
		// device list changes, including keyboard and VoiceOver opens.
		chosen := ui.NewSignal(a.Settings().DeviceID)
		sel := ui.SelectBase(chosen)
		ui.Watch(sel.Open, func(open, _ bool) {
			if open && p.Inspect != nil {
				p.Inspect("inspect")
			}
		})
		choices := func() []uikit.SettingsChoice {
			options := []uikit.SettingsChoice{{Value: "", Label: locales.PlayerSystemOutput()}}
			id := chosen.Get()
			found := id == ""
			if d := p.Details.Get(); d != nil {
				for _, device := range d.Devices {
					options = append(options, uikit.SettingsChoice{Value: device.ID, Label: device.Name})
					found = found || device.ID == id
				}
			}
			if !found {
				options = append(options, uikit.SettingsChoice{Value: id, Label: locales.PlayerOutputMissing()})
			}
			return options
		}
		uikit.SettingsSelectOptions("player-output", locales.PlayerOutput(), uikit.SettingsChoiceWidth, chosen, sel, choices).OnChange(func() {
			a.ChangePlayback(func(next *mode.Settings) { next.DeviceID = chosen.Peek() })
		})
	})
}

// Do not call the mixer rate the hardware rate on platforms where the
// physical clock isn't available. Never present a requested tier as measured.
func signalLabel(st listening.Status) string {
	if st.Codec == "" {
		return locales.PlayerOutputHelp()
	}
	path := st.Signal
	label := locales.PlayerOnline()
	if st.Local {
		label = locales.PlayerLocal()
	} else if path.Fallback != "" {
		label = locales.PlayerFallback()
	}
	if playerstate.IsSpatialEC3(path.Quality, st.Codec) {
		label += " · Atmos (" + spatialLayoutLabel(path.SpatialLayout) + ")"
	} else if playerstate.IsAtmos(path.Quality) {
		if playerstate.AtmosMix(path.Quality) == "headphones" {
			label += " · Atmos (" + locales.PlayerHeadphones() + ")"
		} else {
			label += " · Atmos (" + locales.PlayerSpeakers() + ")"
		}
	}
	label += " · " + strings.ToUpper(st.Codec)
	if path.BitDepth > 0 {
		label += fmt.Sprintf(" %d-bit", path.BitDepth)
	}
	rate := func(hz int) string { return " " + format.Number(float64(hz)/1000, 2) + " kHz" }
	if path.SampleRate > 0 {
		label += rate(path.SampleRate)
	}
	if path.MixerRate > 0 && path.MixerRate != path.HardwareRate {
		label += " → " + locales.PlayerOutputMix() + rate(path.MixerRate)
	}
	if path.HardwareRate > 0 {
		label += " → " + locales.PlayerOutputDevice() + rate(path.HardwareRate)
	}
	return label
}

func (a View) playbackCache() {
	p := a.Player()
	uikit.SettingsGroup("playback-cache", func() {
		uikit.SettingsRow(locales.PlayerCache(), func() string {
			d := p.Details.Get()
			switch {
			case d == nil:
				return locales.PlayerCacheHelp()
			case d.CacheError:
				return locales.PlayerCacheError()
			}
			return format.Bytes(d.CacheBytes) + " · " + locales.PlayerCacheHelp()
		}, func() {
			clearBtn := func() {
				uikit.Button(uikit.ButtonPlain, locales.ActionClear(), nil).Key("player-clear").Disabled(func() bool {
					d := p.Details.Get()
					return p.Inspecting.Get() || d == nil || d.CacheBytes == 0 && !d.CacheError
				}).OnClick(func() { p.Inspect("clear") })
			}
			limit := a.Settings().AudioPreferences.Normalized().CacheMiB
			choices := []uikit.SettingsChoice{
				{Value: "-1", Label: locales.PlayerOff()}, {Value: "512", Label: "512 MiB"}, {Value: "1024", Label: "1 GiB"}, {Value: "2048", Label: "2 GiB"}, {Value: "5120", Label: "5 GiB"}, {Value: "10240", Label: "10 GiB"},
			}
			ui.DynamicOn(a.IsPhone, func(phone bool) {
				if phone {
					ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
						clearBtn()
						value := ui.NewSignal(strconv.Itoa(limit))
						uikit.SettingsSelect("player-cache", locales.PlayerCache(), -2, value, choices).OnChange(func() {
							a.ChangePlayback(func(next *mode.Settings) { next.CacheMiB, _ = strconv.Atoi(value.Peek()) })
						})
					})
					return
				}
				clearBtn()
				a.playbackChoice("cache", locales.PlayerCache(), strconv.Itoa(limit), choices,
					func(s *mode.Settings, v string) { s.CacheMiB, _ = strconv.Atoi(v) })
			})
		})
	})
}
