package cdnopt

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/textmorph"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/config"
)

const MediaCDNConfigKey = "download.media_cdn_ip"
const MediaCDNAutoKey = "download.media_cdn_auto"

func (a View) MediaCDNAutoStatus() string {
	_ = a.RevConfig().Get()
	status := a.Store().Config.MediaCDNStatus
	if status.State == "" {
		return locales.StatusNone()
	}
	route := status.EffectiveValue
	if route == "" {
		route = locales.CdnOptPresetDNSTitle()
	}
	switch status.State {
	case "ready":
		return locales.CdnAutoReady(route)
	case "testing":
		return locales.CdnAutoTesting(route)
	case "pending":
		return locales.CdnAutoPending(route)
	case "standby":
		return locales.CdnAutoStandby()
	case "simulated":
		return locales.CdnAutoSimulated()
	case "offline":
		return locales.CdnAutoOffline()
	default:
		return locales.CdnAutoUnavailable(route)
	}
}

var cdnBarSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 380 * time.Millisecond}}

func (a View) CurrentMediaCDNValue() string {
	if draft, edited := a.Drafts()[MediaCDNConfigKey]; edited {
		return strings.TrimSpace(draft)
	}
	return strings.TrimSpace(uikit.ValueText(a.ConfigVal(MediaCDNConfigKey)))
}

func (a View) ApplyMediaCDNValue(val string) {
	before := a.CurrentMediaCDNValue()
	s := a.Store()
	gen := s.ConnGen()
	s.CheckMediaCDNOptimize(func() {
		if a.OnSettingsScreen() && a.CDNState().CdnOptOpen && a.Store() == s && s.ConnGen() == gen &&
			s.Config.LockedBy(MediaCDNConfigKey) == "" && before == a.CurrentMediaCDNValue() {
			a.saveMediaCDNValue(val)
		}
	})
}

func (a View) saveMediaCDNValue(val string) {
	delete(a.Drafts(), MediaCDNConfigKey)
	delete(a.Errors(), MediaCDNConfigKey)
	a.Store().Config.ForgetRefusal(MediaCDNConfigKey)
	a.Store().Config.ClearProbe(MediaCDNConfigKey)
	a.Store().SetConfig(MediaCDNConfigKey, val)
	a.Sync()
}

func parseMediaCDNIPList(raw string) []string {
	addrs, err := config.ParseMediaCDNIPs(strings.TrimSpace(raw))
	if err != nil || len(addrs) == 0 {
		return nil
	}
	out := make([]string, len(addrs))
	for i, addr := range addrs {
		out[i] = addr.String()
	}
	return out
}

func toggleMediaCDNIP(currentRaw, ip string) string {
	ips := parseMediaCDNIPList(currentRaw)
	if idx := slices.Index(ips, ip); idx >= 0 {
		ips = slices.Delete(ips, idx, idx+1)
		return strings.Join(ips, ", ")
	}
	if len(ips) >= config.MaxMediaCDNIPs {
		return strings.Join(ips, ", ")
	}
	ips = append(ips, ip)
	return strings.Join(ips, ", ")
}

func mediaCDNValuesEqual(aVal, bVal string) bool {
	if strings.TrimSpace(aVal) == "" || strings.TrimSpace(bVal) == "" {
		return strings.TrimSpace(aVal) == strings.TrimSpace(bVal)
	}
	al := parseMediaCDNIPList(aVal)
	bl := parseMediaCDNIPList(bVal)
	if len(al) == 0 || len(al) != len(bl) {
		return false
	}
	ac := slices.Clone(al)
	bc := slices.Clone(bl)
	slices.Sort(ac)
	slices.Sort(bc)
	return slices.Equal(ac, bc)
}

func mediaCDNProviderLabel(n client.MediaCDNNodeResult) string {
	var base string
	switch n.Provider {
	case "apple":
		base = locales.CdnOptClassApple()
	case "isp_cache":
		base = locales.CdnOptClassISPCache()
	case "akamai":
		base = locales.CdnOptClassAkamai()
	case "alibaba":
		base = locales.CdnOptClassAlibaba()
	case "kingsoft":
		base = locales.CdnOptClassKingsoft()
	default:
		if n.Class == "domestic_cdn" {
			base = locales.CdnOptClassDomestic()
		} else {
			base = locales.CdnOptClassGlobal()
		}
	}
	var parts []string
	parts = append(parts, base)
	if n.PoP != "" && !strings.HasSuffix(n.PoP, "-3p-pfe") {
		parts = append(parts, n.PoP)
	} else if n.Region != "" && n.Region != "local" {
		parts = append(parts, n.Region)
	}
	return strings.Join(parts, " · ")
}

func mediaCDNPresetTitle(id string) string {
	switch id {
	case "dns":
		return locales.CdnOptPresetDNSTitle()
	case "current":
		return locales.CdnOptPresetCurrentTitle()
	case "single":
		return locales.CdnOptPresetSingleTitle()
	case "subnet":
		return locales.CdnOptPresetSubnetTitle()
	case "latency":
		return locales.CdnOptPresetLatencyTitle()
	case "fast":
		return locales.CdnOptPresetFastTitle()
	case "stable":
		return locales.CdnOptPresetStableTitle()
	default:
		return locales.CdnOptPresetBalancedTitle()
	}
}

func mediaCDNTrials(samples []float64, timeouts []bool) string {
	values := make([]string, len(samples))
	for i, v := range samples {
		values[i] = "—"
		if v > 0 {
			values[i] = fmt.Sprintf("%.1f", v)
		}
		if i < len(timeouts) && timeouts[i] {
			values[i] += "*"
		}
	}
	return strings.Join(values, " / ")
}

func mediaCDNTrialSummary(p client.MediaCDNPreset) {
	ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
		label := locales.CdnOptRounds()
		timeout := slices.Contains(p.Timeouts, true)
		if timeout {
			label = locales.CdnOptTimeoutMark()
		}
		text := ui.Text(label).Style(style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true))
		if timeout {
			text.Tooltip(locales.CdnOptTimeoutDetail())
		}
		uikit.Mono(mediaCDNTrials(p.Samples, p.Timeouts), 11.5).Style(style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true))
	})
}

func mediaCDNProgressRatio(snap client.MediaCDNOptimizeSnapshot) float32 {
	fraction := min(1, float32(snap.Done)/float32(max(1, snap.Total)))
	switch snap.Phase {
	case "probing":
		return 0.10 + 0.15*fraction
	case "benchmarking":
		return 0.25 + 0.30*fraction
	case "benchmarking_cold":
		return 0.55 + 0.15*fraction
	case "comparing_pools":
		return 0.70 + 0.17*fraction
	case "validating":
		return 0.87 + 0.12*fraction
	case "done":
		return 1
	default:
		return 0.10
	}
}

func mediaCDNSpeedInk(speed float64) style.Color {
	switch {
	case speed >= 15:
		return uitheme.AdaptiveInk.OK
	case speed >= 9:
		return uitheme.AdaptiveInk.Fg
	default:
		return uitheme.AdaptiveInk.Warn
	}
}

func mediaCDNColdInk(speed float64) style.Color {
	switch {
	case speed >= 10:
		return uitheme.AdaptiveInk.OK
	case speed >= 6:
		return uitheme.AdaptiveInk.Fg
	default:
		return uitheme.AdaptiveInk.Warn
	}
}

func mediaCDNProbeTooltip(hotTrack, coldTrack string, validation []string) string {
	var parts []string
	if hotTrack != "" {
		parts = append(parts, locales.CdnOptMetricHot()+": "+hotTrack)
	}
	if coldTrack != "" {
		parts = append(parts, locales.CdnOptMetricCold()+": "+coldTrack)
	}
	if len(validation) > 0 {
		parts = append(parts, locales.CdnOptParallel()+" · "+strings.Join(validation, " / "))
	}
	return strings.Join(parts, "  ·  ")
}

// Check the backend only while the drawer is visible. The Store owns the
// faster in-progress poll. Limit automatic retries so a flapping network
// cannot turn an open drawer into a continuous bandwidth test.
func (a View) watchMediaCDNResults(open, off func() bool) {
	c := ui.Current()
	hidden := c.WindowHidden()
	var cancel func()
	var suspended bool
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(func() {
		stop()
		a.Store().DismissMediaCDNCheck()
	})
	ui.Effect(func() {
		_ = a.RevConfig().Get()
		m := &a.Store().Config.MediaCDNOptimize
		if !open() || hidden.Get() || off() {
			stop()
			suspended = open()
			a.Store().DismissMediaCDNCheck()
			return
		}
		resumed := suspended
		suspended = false
		switch {
		case m.Snapshot.State == "checking" && !m.Loading:
			a.Store().OpenMediaCDNOptimize(a.CurrentMediaCDNValue())
		case resumed && (m.Snapshot.State == "completed" || m.Offline()):
			a.Store().CheckMediaCDNOptimize(nil)
		case m.Snapshot.State == "completed" || m.Offline():
			if cancel == nil {
				every := 15 * time.Second
				if m.Offline() {
					every = 3 * time.Second
				}
				cancel = c.After(every, func() {
					cancel = nil
					a.Store().CheckMediaCDNOptimize(nil)
				})
			}
		case m.Snapshot.State == "stale" && m.Snapshot.Note == "network_changed" && !a.CDNState().CdnOptRetried:
			stop()
			cancel = c.After(500*time.Millisecond, func() {
				cancel = nil
				a.CDNState().CdnOptRetried = true
				a.CDNState().CdnOptAlternativesOpen = false
				a.Store().StartMediaCDNOptimize(a.CurrentMediaCDNValue())
				a.Sync()
			})
		default:
			stop()
		}
	})
}

// MediaCDNOptimizerDrawer renders the flush in-place edge discovery, live
// hot+cold benchmark, horizontal recommended pool cards, and collapsible
// measured-edge table directly beneath the download.media_cdn_ip field.
//
// Height changes (open/close, live node arrival, running->completed transition,
// and node-table disclosure) follow a bounded revealEase curve aligned to
// physical pixels so sibling rows below land directly in lockstep without an
// exponential spring tail stall, and the progress bar glides via an independent
// velocity-preserving spring rather than tearing down on every poll snapshot.
func (a View) MediaCDNOptimizerDrawer(off func() bool) {
	c := ui.Current()
	motionOn := func() bool {
		return a.PageMotion() && !c.Preferences().ReduceMotion
	}
	isOpen := func() bool {
		_ = a.RevSettingsForm().Get()
		return a.CDNState().CdnOptOpen
	}
	isRunning := func() bool {
		_ = a.RevConfig().Get()
		return a.Store().Config.MediaCDNOptimize.Running()
	}

	a.watchMediaCDNResults(isOpen, off)

	barProg := ui.NewAnimated(0, cdnBarSpring)
	var wasRunning bool
	var lastBarTarget float32 = -1

	ui.Effect(func() {
		_ = a.RevConfig().Get()
		_ = a.RevTune().Get()
		running := a.Store().Config.MediaCDNOptimize.Running()
		snap := a.Store().Config.MediaCDNOptimize.Snapshot
		if running {
			target := mediaCDNProgressRatio(snap)
			if !wasRunning {
				// Fresh run starts cleanly from near-zero without sweeping backward.
				barProg.Jump(0.04)
				lastBarTarget = 0.04
			}
			if target != lastBarTarget {
				lastBarTarget = target
				if motionOn() {
					barProg.Animate(target, a.Slowed(cdnBarSpring))
				} else {
					barProg.Jump(target)
				}
			}
		} else if wasRunning {
			// Finish smoothly toward 100% as the bar exits.
			if motionOn() {
				barProg.Animate(1, a.Slowed(cdnBarSpring))
			} else {
				barProg.Jump(1)
			}
			lastBarTarget = 1
		}
		wasRunning = running
	})

	// Own the 10px top separation inside the clipped drawer (10 + 4 = 14) so
	// mounting/unmounting under the Gap(0) fieldRow never snaps the sibling below.
	a.RevealDrawer("media-cdn-optimizer", isOpen, uikit.DrawerHeightAnim, uikit.DrawerFadeAnim, style.Of(style.Padding(14, 0, 2, 0), style.Gap(12)), func(openProg func() float32) {
		// Top hairline fades in sync with openProg so nothing lingers on close.
		ui.Box().Style(
			style.Height(1),
			style.Background(uitheme.AdaptiveInk.Line),
			ui.LiveOpacity(func() float32 {
				return textmorph.Smoothstep(0.10, 0.55, openProg())
			}),
		)

		ui.Column().Style(
			style.Width(style.Fill),
			style.Gap(12),
			ui.LiveOpacity(func() float32 {
				return textmorph.Smoothstep(0.12, 0.78, openProg())
			}),
		).Children(func() {
			// Tier 1: Status & actions toolbar (reactive text, zero full-subtree rebuild).
			a.mediaCDNOptimizerHeader(off)

			// Continuously mounted progress bar while running: fill glides via barProg.
			ui.Show(isRunning, func() {
				ui.Box().Key("cdn-opt-progress").Style(
					style.Width(style.Fill),
					style.Height(3),
					style.Radius(uitheme.RadiusFull),
					style.Background(uitheme.AdaptiveInk.Track),
					style.Overflow(style.Clip),
					a.RevealMotion(),
				).Children(func() {
					ui.Box().Style(
						style.Width(func() style.Length {
							p := max(float32(0), min(float32(1), barProg.Get()))
							return style.Percent(p * 100)
						}),
						style.Height(3),
						style.Radius(uitheme.RadiusFull),
						style.Background(uitheme.AdaptiveInk.Accent),
					)
				})
			})

			// Tier 2: Horizontal recommended pool cards.
			a.MediaCDNOptimizerPresets(off, false)

			// Tier 3: Collapsible measured edges table.
			a.MediaCDNOptimizerNodes(off)
		})
	})
}

func (a View) mediaCDNOptimizerHeader(off func() bool) {
	statusText := func() string {
		_ = a.RevConfig().Get()
		m := &a.Store().Config.MediaCDNOptimize
		snap := m.Snapshot
		errMsg := m.Err
		if errMsg == "" {
			errMsg = snap.Error
		}
		switch {
		case m.Running():
			switch snap.Phase {
			case "probing":
				return locales.CdnOptPhaseProbing()
			case "benchmarking":
				if snap.CurrentIP != "" {
					return locales.CdnOptPhaseBenchmarking(snap.CurrentIP)
				}
				return locales.CdnOptPhaseProbing()
			case "comparing_pools":
				return locales.CdnOptPhasePools()
			case "validating":
				return locales.CdnOptPhaseValidating()
			case "benchmarking_cold":
				if snap.CurrentIP != "" {
					return locales.CdnOptPhaseBenchmarkingCold(snap.CurrentIP)
				}
				return locales.CdnOptPhaseProbing()
			default:
				if a.CDNState().CdnOptRetried {
					return locales.CdnOptRestarting()
				}
				return locales.CdnOptPhaseDiscovering()
			}
		case snap.State == "checking":
			return locales.CdnOptChecking()
		case errMsg != "":
			return errMsg
		case snap.State == "cancelled":
			return locales.CdnOptCancelled()
		case m.Offline():
			return locales.CdnOptOffline()
		case snap.State == "stale":
			if snap.Note == "dns_changed" {
				return locales.CdnOptDNSChanged()
			}
			if snap.Note == "expired" {
				return locales.CdnOptExpired()
			}
			if !a.CDNState().CdnOptRetried {
				return locales.CdnOptRestarting()
			}
			return locales.CdnOptChanged()
		case snap.State == "completed":
			switch snap.Validation {
			case "passed":
				return locales.CdnOptValidated()
			case "rejected":
				return locales.CdnOptRejected()
			case "unavailable":
				return locales.CdnOptUnavailable()
			}
			if snap.Note == "inconclusive" {
				return locales.CdnOptInconclusive()
			}
			if snap.Note == "keep" {
				return locales.CdnOptKeep()
			}
			if snap.ThroughputTested {
				return locales.CdnOptSummary(snap.Benchmarked, snap.Discovered)
			}
			return locales.CdnOptSummaryRTTOnly(snap.Benchmarked)
		default:
			return locales.CdnOptPhaseDiscovering()
		}
	}

	type headerKey struct {
		running   bool
		completed bool
		hasErr    bool
		done      int
		total     int
		hasVal    bool
		isOff     bool
		tip       string
	}
	ui.Row().Style(style.MinHeight(28), style.Gap(10), style.Align(style.Center), style.AlignContent(style.Center), style.Wrap(true)).Children(func() {
		ui.DynamicOn(func() headerKey {
			_ = a.RevConfig().Get()
			_ = a.RevSettingsForm().Get()
			m := &a.Store().Config.MediaCDNOptimize
			snap := m.Snapshot
			return headerKey{
				running:   m.Running(),
				completed: snap.State == "completed",
				hasErr:    m.Err != "" || snap.Error != "",
				done:      snap.Done,
				total:     snap.Total,
				hasVal:    snap.State != "stale" && !m.Loading && a.CurrentMediaCDNValue() != "" && !slices.ContainsFunc(snap.Presets, func(p client.MediaCDNPreset) bool { return p.ID == "dns" }),
				isOff:     off(),
				tip:       mediaCDNProbeTooltip(snap.HotTrack, snap.ColdTrack, snap.ValidationTracks),
			}
		}, func(hk headerKey) {
			col := uitheme.AdaptiveInk.Muted
			wt := 500
			if !hk.running && hk.hasErr {
				col = uitheme.AdaptiveInk.Bad
			} else if !hk.running && hk.completed {
				col = uitheme.AdaptiveInk.Fg
				wt = 600
			}
			el := ui.Text(statusText).Style(
				style.FontSize(12.5),
				style.FontWeight(wt),
				style.TextColor(col),
				style.SingleLine(true),
				style.Ellipsis("…"),
				style.Grow(1),
				style.MinWidth(0),
			)
			if hk.tip != "" {
				el.Tooltip(hk.tip)
			}
			if hk.running {
				if hk.total > 0 {
					uikit.Mono(fmt.Sprintf("%d / %d", hk.done, hk.total), 11.5).Style(style.TextColor(uitheme.AdaptiveInk.Faint), style.NoShrink(true))
				}
			} else {
				if hk.hasVal && !hk.isOff {
					uikit.Button(uikit.ButtonGhost, locales.CdnOptUseSystemDNS(), nil).Style(style.Height(28)).OnClick(func() {
						a.saveMediaCDNValue("")
					})
				}
				uikit.ButtonOff(uikit.ButtonPlain, locales.CdnOptRetest(), nil, hk.isOff).Style(style.Height(28)).OnClick(func() {
					a.CDNState().CdnOptAlternativesOpen = false
					a.CDNState().CdnOptRetried = false
					a.Store().StartMediaCDNOptimize(a.CurrentMediaCDNValue())
					a.Sync()
				})
			}
		})
	})
}

func (a View) mediaCDNApplyButton(preset client.MediaCDNPreset, applied, isOff bool) {
	btnKind := uikit.ButtonPlain
	if preset.Recommended && !applied {
		btnKind = uikit.ButtonPrimary
	}
	verb := locales.CdnOptApply()
	if applied {
		verb = locales.CdnOptApplied()
	}
	uikit.ButtonRooms(btnKind, verb, nil, isOff || applied, locales.CdnOptApply(), locales.CdnOptApplied()).Style(style.Height(26)).OnClick(func() {
		if !applied && !isOff {
			a.ApplyMediaCDNValue(preset.Value)
		}
	})
}

func (a View) MediaCDNOptimizerPresets(off func() bool, alternatives bool) {
	presets := func() []client.MediaCDNPreset {
		snap := &a.Store().Config.MediaCDNOptimize.Snapshot
		if alternatives {
			return snap.Alternatives
		}
		return snap.Presets
	}
	showPresets := func() bool {
		_ = a.RevConfig().Get()
		_ = a.RevSettingsForm().Get()
		return !a.Store().Config.MediaCDNOptimize.Running() && len(presets()) > 0 && (!alternatives || a.CDNState().CdnOptAlternativesOpen)
	}
	ui.Show(showPresets, func() {
		type presetsKey struct {
			phone  bool
			sig    string
			curVal string
			isOff  bool
		}
		ui.Column().Style(style.Width(style.Fill), a.FadePresence()).Children(func() {
			ui.DynamicOn(func() presetsKey {
				_ = a.RevConfig().Get()
				_ = a.RevSettingsForm().Get()
				ps := presets()
				var b strings.Builder
				for _, p := range ps {
					fmt.Fprintf(&b, "%s=%s/%g/%v/%v/%v/%t;", p.ID, p.Value, p.PoolMBps, p.Samples, p.Timeouts, p.ValidationMBps, p.Recommended)
				}
				return presetsKey{
					phone:  alternatives && a.IsPhone(),
					sig:    b.String(),
					curVal: a.CurrentMediaCDNValue(),
					isOff:  off(),
				}
			}, func(pk presetsKey) {
				ps := presets()
				if len(ps) == 0 {
					return
				}
				if alternatives {
					for _, p := range ps {
						if pk.phone {
							ui.Column().Key(p.ID).Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(6), style.Radius(uitheme.RadiusControl), style.Background(uitheme.AdaptiveInk.Raise2), style.BorderWidth(1), style.BorderColor(uitheme.AdaptiveInk.Line)).Children(func() {
								ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
									ui.Text(mediaCDNPresetTitle(p.ID)).Style(style.Grow(1), style.MinWidth(0), style.FontSize(12.5), style.FontWeight(600), style.TextColor(uitheme.AdaptiveInk.Fg), style.SingleLine(true), style.Ellipsis("…"))
									uikit.Mono(fmt.Sprintf("%.1f MiB/s", p.PoolMBps), 12).Style(style.FontWeight(600), style.TextColor(mediaCDNSpeedInk(p.PoolMBps)), style.SingleLine(true), style.NoShrink(true))
									a.mediaCDNApplyButton(p, mediaCDNValuesEqual(pk.curVal, p.Value), pk.isOff)
								})
								ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
									uikit.Mono(p.Value, 11).Style(style.Grow(1), style.MinWidth(0), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…")).Tooltip(p.Value)
									mediaCDNTrialSummary(p)
								})
							})
							continue
						}
						ui.Row().Key(p.ID).Style(style.Height(36), style.Align(style.Center), style.Gap(12)).Children(func() {
							ui.Text(mediaCDNPresetTitle(p.ID)).Style(style.Width(96), style.FontSize(12), style.FontWeight(600), style.TextColor(uitheme.AdaptiveInk.Fg), style.SingleLine(true))
							uikit.Mono(p.Value, 11).Style(style.Grow(1), style.MinWidth(0), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…")).Tooltip(p.Value)
							mediaCDNTrialSummary(p)
							uikit.Mono(fmt.Sprintf("%.1f MiB/s", p.PoolMBps), 12).Style(style.Width(92), style.FontWeight(600), style.TextColor(mediaCDNSpeedInk(p.PoolMBps)), style.SingleLine(true))
							a.mediaCDNApplyButton(p, mediaCDNValuesEqual(pk.curVal, p.Value), pk.isOff)
						})
					}
					return
				}
				ui.Box().Style(
					style.Dynamic(func() style.Attr {
						w := a.SettingsWidth()
						cols := 3
						if a.IsPhone() || w < 520 {
							cols = 1
						} else if w < 700 {
							cols = 2
						}
						return style.Columns(style.Repeat(min(cols, len(ps)), style.Fr(1)))
					}),
					style.Gap(10),
				).Children(func() {
					for _, p := range ps {
						preset := p
						title := mediaCDNPresetTitle(preset.ID)
						applied := mediaCDNValuesEqual(pk.curVal, preset.Value)
						route := preset.Value
						if preset.ID == "dns" {
							route = locales.CdnOptPresetDNSDesc()
						}
						cardBg := uitheme.AdaptiveInk.Raise2
						cardBorder := uitheme.AdaptiveInk.Line
						if applied {
							cardBg = uitheme.AdaptiveInk.Accent.Alpha(0.08)
							cardBorder = uitheme.AdaptiveInk.Accent.Alpha(0.45)
						}
						ui.Column().Key(preset.ID).Style(
							style.Padding(12, 14),
							style.Gap(8),
							style.Radius(uitheme.RadiusControl),
							style.Background(cardBg),
							style.BorderWidth(1),
							style.BorderColor(cardBorder),
							style.MinWidth(0),
						).Children(func() {
							ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
								ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
									ui.Text(title).Style(style.FontSize(13), style.FontWeight(650), style.TextColor(uitheme.AdaptiveInk.Fg), style.SingleLine(true), style.Ellipsis("…"))
									if preset.Recommended {
										ui.Text(locales.CdnOptRecommendedTag()).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(uitheme.AdaptiveInk.Accent), style.NoShrink(true))
									}
								})
								a.mediaCDNApplyButton(preset, applied, pk.isOff)
							})

							if len(preset.Samples) > 0 {
								rate, label := "—", locales.CdnOptFewSamples()
								if preset.PoolMBps > 0 {
									rate, label = fmt.Sprintf("%.1f", preset.PoolMBps), locales.CdnOptMedian()
								}
								ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
									uikit.Mono(rate, 16).Style(style.FontWeight(650), style.TextColor(mediaCDNSpeedInk(preset.PoolMBps)))
									uikit.Mono("MiB/s", 11).Style(style.TextColor(uitheme.AdaptiveInk.Muted))
									ui.Box().Style(style.Grow(1))
									ui.Text(label).Style(style.FontSize(11), style.TextColor(uitheme.AdaptiveInk.Faint))
								})
								mediaCDNTrialSummary(preset)
								if len(a.Store().Config.MediaCDNOptimize.Snapshot.ValidationTracks) > 0 {
									rates := "—"
									if len(preset.ValidationMBps) > 0 {
										rates = mediaCDNTrials(preset.ValidationMBps, nil)
									}
									ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
										ui.Text(locales.CdnOptParallel()).Style(style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true))
										uikit.Mono(rates, 11.5).Style(style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true))
									})
								}
							} else if preset.BestMS > 0 {
								uikit.Mono(strconv.FormatInt(preset.BestMS, 10)+" ms", 15).Style(style.TextColor(uitheme.AdaptiveInk.Fg))
								ui.Text(locales.CdnOptPresetLatencyDesc()).Style(style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true))
							}
							ui.Box().Style(style.Height(1), style.Background(uitheme.AdaptiveInk.Line))
							uikit.Mono(route, 11).Style(style.TextColor(uitheme.AdaptiveInk.Faint), style.SingleLine(true), style.Ellipsis("…")).Tooltip(route)
						})
					}
				})
			})
		})
	})
}

func mediaCDNToggle(key, title string, open bool, onClick func()) {
	ui.ButtonBase().Key(key).Label(title).Style(
		style.Height(26), style.Gap(6), style.Align(style.Center), style.Cursor(style.CursorPointer),
	).OnClick(onClick).Children(func() {
		ui.Icon(uikit.Pick(open, uitheme.IcChevronUp, uitheme.IcChevron)).Style(style.FontSize(13), style.TextColor(uitheme.AdaptiveInk.Muted), style.NoShrink(true))
		ui.Text(title).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(uitheme.AdaptiveInk.Muted), style.NoShrink(true))
	})
}

func (a View) MediaCDNOptimizerNodes(off func() bool) {
	hasNodes := func() bool {
		_ = a.RevConfig().Get()
		return len(a.Store().Config.MediaCDNOptimize.Snapshot.Nodes) > 0
	}
	showToggle := func() bool {
		_ = a.RevConfig().Get()
		m := &a.Store().Config.MediaCDNOptimize
		return !m.Running() && len(m.Snapshot.Nodes) > 0
	}
	showTable := func() bool {
		_ = a.RevConfig().Get()
		_ = a.RevSettingsForm().Get()
		m := &a.Store().Config.MediaCDNOptimize
		if len(m.Snapshot.Nodes) == 0 {
			return false
		}
		return m.Running() || a.CDNState().CdnOptNodesOpen
	}

	ui.Show(hasNodes, func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			ui.Show(showToggle, func() {
				type toggleKey struct {
					count, otherCount int
					open, otherOpen   bool
				}
				ui.DynamicOn(func() toggleKey {
					_ = a.RevConfig().Get()
					_ = a.RevSettingsForm().Get()
					snap := &a.Store().Config.MediaCDNOptimize.Snapshot
					return toggleKey{count: len(snap.Nodes), otherCount: len(snap.Alternatives), open: a.CDNState().CdnOptNodesOpen, otherOpen: a.CDNState().CdnOptAlternativesOpen}
				}, func(tk toggleKey) {
					ui.Row().Style(style.MinHeight(26), style.Align(style.Center), style.AlignContent(style.Center), style.Gap(18), style.Wrap(true)).Children(func() {
						if tk.otherCount > 0 {
							mediaCDNToggle("cdn-alternatives-toggle", locales.CdnOptAlternativesToggle(tk.otherCount), tk.otherOpen, func() {
								a.CDNState().CdnOptAlternativesOpen = !a.CDNState().CdnOptAlternativesOpen
								a.CDNState().CdnOptNodesOpen = false
								a.Sync()
							})
						}
						mediaCDNToggle("cdn-nodes-toggle", locales.CdnOptNodesToggle(tk.count), tk.open, func() {
							a.CDNState().CdnOptNodesOpen = !a.CDNState().CdnOptNodesOpen
							a.CDNState().CdnOptAlternativesOpen = false
							a.Sync()
						})
						if tk.open {
							ui.Box().Style(style.Grow(1))
							ui.Text(locales.CdnOptNodesHint()).Style(style.FontSize(11), style.TextColor(uitheme.AdaptiveInk.Faint), style.SingleLine(true))
						}
					})
				})
			})
			a.MediaCDNOptimizerPresets(off, true)
			ui.Show(showTable, func() {
				type nodesKey struct {
					phone    bool
					count    int
					done     int
					showCold bool
					curVal   string
					isOff    bool
				}
				ui.Column().Style(style.Width(style.Fill), a.FadePresence()).Children(func() {
					ui.DynamicOn(func() nodesKey {
						_ = a.RevConfig().Get()
						_ = a.RevSettingsForm().Get()
						snap := a.Store().Config.MediaCDNOptimize.Snapshot
						done := snap.Done
						if snap.Phase == "comparing_pools" || snap.Phase == "validating" {
							done = 0 // The per-edge measurements no longer change.
						}
						return nodesKey{
							phone:    a.IsPhone(),
							count:    len(snap.Nodes),
							done:     done,
							showCold: snap.ColdTested || snap.ColdTrack != "" || snap.Phase == "benchmarking_cold",
							curVal:   a.CurrentMediaCDNValue(),
							isOff:    off() || snap.State != "completed",
						}
					}, func(nk nodesKey) {
						nodes := a.Store().Config.MediaCDNOptimize.Snapshot.Nodes
						if len(nodes) == 0 {
							return
						}
						activeIPs := parseMediaCDNIPList(nk.curVal)
						maxSpeed := 0.0
						for _, n := range nodes {
							if n.SpeedMBps > maxSpeed {
								maxSpeed = n.SpeedMBps
							}
						}

						ui.Column().Style(
							style.Padding(4),
							style.Gap(2),
							style.Radius(uitheme.RadiusControl),
							style.Background(uitheme.AdaptiveInk.Fg.Alpha(0.035)),
							style.BorderWidth(1),
							style.BorderColor(uitheme.AdaptiveInk.Line),
						).Children(func() {
							if nk.phone {
								for _, node := range nodes {
									n := node
									selected := slices.Contains(activeIPs, n.IP)
									row := ui.ButtonBase().Key(n.IP).Label(n.IP).Disabled(nk.isOff).Style(
										style.Width(style.Fill),
										style.Padding(9, 10),
										style.Gap(6),
										style.Direction(style.Vertical),
										style.Align(style.Stretch),
										style.Radius(uitheme.RadiusInner),
										uikit.StPointerCursor,
										style.Hover(style.Background(uitheme.AdaptiveInk.Track)),
									)
									if selected {
										row.Style(style.Background(uitheme.AdaptiveInk.AccentSoft))
									}
									row.OnClick(func() {
										if !nk.isOff {
											a.ApplyMediaCDNValue(toggleMediaCDNIP(a.CurrentMediaCDNValue(), n.IP))
										}
									})
									row.Children(func() {
										ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
											ui.Box().Style(style.Width(12), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
												if selected {
													ui.Icon(uitheme.IcCheck).Style(style.FontSize(11), style.TextColor(uitheme.AdaptiveInk.Accent))
												} else {
													ui.Box().Style(style.Width(6), style.Height(6), style.Radius(uitheme.RadiusFull), style.Background(uitheme.AdaptiveInk.Line2))
												}
											})
											uikit.Mono(n.IP, 11.5).Style(style.TextColor(uitheme.AdaptiveInk.Fg), style.NoShrink(true))
											ui.Text(mediaCDNProviderLabel(n)).Style(
												style.FontSize(11), style.TextColor(uitheme.AdaptiveInk.Muted),
												style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0),
											)
											uikit.Mono(strconv.FormatInt(n.LatencyMS, 10)+" ms", 11.5).Style(style.TextColor(uitheme.AdaptiveInk.Muted), style.NoShrink(true))
										})
										ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
											if n.HotCache != "" {
												cColor := uitheme.AdaptiveInk.Faint
												if n.HotCache == "miss" {
													cColor = uitheme.AdaptiveInk.Warn
												}
												uikit.Mono(strings.ToUpper(n.HotCache), 9.5).Style(style.FontWeight(600), style.TextColor(cColor), style.NoShrink(true))
											}
											if n.SpeedMBps > 0 {
												uikit.Mono(fmt.Sprintf("%.1f MiB/s", n.SpeedMBps), 11.5).Style(
													style.FontWeight(600), style.TextColor(mediaCDNSpeedInk(n.SpeedMBps)), style.NoShrink(true),
												)
											} else {
												uikit.Mono("—", 11.5).Style(style.TextColor(uitheme.AdaptiveInk.Faint), style.NoShrink(true))
											}
											if nk.showCold && n.ColdCache == "miss" && n.ColdMBps > 0 {
												uikit.Mono(fmt.Sprintf("%.1f", n.ColdMBps), 11).Style(
													style.TextColor(mediaCDNColdInk(n.ColdMBps)), style.NoShrink(true),
												)
											}
											if n.SpeedMBps > 0 {
												spColor := mediaCDNSpeedInk(n.SpeedMBps)
												fillPct := float32(0)
												if maxSpeed > 0 {
													fillPct = max(8, min(100, float32(n.SpeedMBps/maxSpeed)*100))
												}
												ui.Box().Style(style.Grow(1), style.MinWidth(24), style.Height(4), style.Radius(uitheme.RadiusFull), style.Background(uitheme.AdaptiveInk.Track)).Children(func() {
													ui.Box().Style(style.Width(style.Percent(fillPct)), style.Height(4), style.Radius(uitheme.RadiusFull), style.Background(spColor))
												})
											} else {
												ui.Spacer()
											}
											verb := locales.CdnOptApply()
											col := uitheme.AdaptiveInk.Muted
											if selected {
												verb = locales.CdnOptApplied()
												col = uitheme.AdaptiveInk.Accent
											}
											ui.Text(verb).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(col), style.NoShrink(true))
										})
									})
								}
								return
							}
							ui.Row().Style(style.Height(22), style.Padding(0, 6), style.Gap(10), style.Align(style.Center)).Children(func() {
								ui.Box().Style(style.Width(14), style.NoShrink(true))
								ui.Text(locales.CdnOptColIP()).Style(style.Width(122), style.FontSize(10.5), style.FontWeight(600), style.TextColor(uitheme.AdaptiveInk.Faint), style.NoShrink(true))
								ui.Text(locales.CdnOptColRoute()).Style(style.Grow(1), style.MinWidth(0), style.FontSize(10.5), style.FontWeight(600), style.TextColor(uitheme.AdaptiveInk.Faint))
								ui.Text(locales.CdnOptColRTT()).Style(style.Width(48), style.TextAlign(style.End), style.FontSize(10.5), style.FontWeight(600), style.TextColor(uitheme.AdaptiveInk.Faint), style.NoShrink(true))
								ui.Text(locales.CdnOptColHot()).Style(style.Width(116), style.TextAlign(style.End), style.FontSize(10.5), style.FontWeight(600), style.TextColor(uitheme.AdaptiveInk.Faint), style.NoShrink(true))
								if nk.showCold {
									ui.Text(locales.CdnOptColCold()).Style(style.Width(80), style.TextAlign(style.End), style.FontSize(10.5), style.FontWeight(600), style.TextColor(uitheme.AdaptiveInk.Faint), style.NoShrink(true))
								}
								ui.Box().Style(style.Width(48), style.NoShrink(true))
							})
							ui.Box().Style(style.Height(1), style.Background(uitheme.AdaptiveInk.Line), style.Margin(0, 4, 2, 4))

							for _, node := range nodes {
								n := node
								selected := slices.Contains(activeIPs, n.IP)
								row := ui.ButtonBase().Key(n.IP).Label(n.IP).Disabled(nk.isOff).Style(
									style.Width(style.Fill),
									style.Height(28),
									style.Padding(0, 6),
									style.Gap(10),
									style.Radius(uitheme.RadiusInner),
									style.Align(style.Center),
									uikit.StPointerCursor,
									style.Hover(style.Background(uitheme.AdaptiveInk.Track)),
								)
								if selected {
									row.Style(style.Background(uitheme.AdaptiveInk.AccentSoft))
								}
								row.OnClick(func() {
									if !nk.isOff {
										a.ApplyMediaCDNValue(toggleMediaCDNIP(a.CurrentMediaCDNValue(), n.IP))
									}
								})
								row.Children(func() {
									ui.Box().Style(style.Width(14), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
										if selected {
											ui.Icon(uitheme.IcCheck).Style(style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.Accent))
										}
									})
									uikit.Mono(n.IP, 11.5).Style(style.Width(122), style.TextColor(uitheme.AdaptiveInk.Fg), style.NoShrink(true))
									ui.Text(mediaCDNProviderLabel(n)).Style(
										style.FontSize(11.5),
										style.TextColor(uitheme.AdaptiveInk.Muted),
										style.SingleLine(true),
										style.Ellipsis("…"),
										style.Grow(1),
										style.MinWidth(0),
									)
									uikit.Mono(strconv.FormatInt(n.LatencyMS, 10)+" ms", 11.5).Style(
										style.Width(48),
										style.TextAlign(style.End),
										style.TextColor(uitheme.AdaptiveInk.Muted),
										style.NoShrink(true),
									)
									ui.Row().Style(style.Width(116), style.Gap(5), style.Justify(style.End), style.Align(style.Center), style.NoShrink(true)).Children(func() {
										if n.HotCache != "" {
											cColor := uitheme.AdaptiveInk.Faint
											if n.HotCache == "miss" {
												cColor = uitheme.AdaptiveInk.Warn
											}
											uikit.Mono(strings.ToUpper(n.HotCache), 9.5).Style(style.FontWeight(600), style.TextColor(cColor), style.NoShrink(true))
										}
										if n.SpeedMBps > 0 {
											uikit.Mono(fmt.Sprintf("%.1f MiB/s", n.SpeedMBps), 11.5).Style(
												style.FontWeight(600),
												style.TextColor(mediaCDNSpeedInk(n.SpeedMBps)),
												style.NoShrink(true),
											)
										} else {
											uikit.Mono("—", 11.5).Style(style.TextColor(uitheme.AdaptiveInk.Faint), style.NoShrink(true))
										}
									})
									if nk.showCold {
										if n.ColdCache == "miss" && n.ColdMBps > 0 {
											uikit.Mono(fmt.Sprintf("%.1f MiB/s", n.ColdMBps), 11.5).Style(
												style.Width(80),
												style.TextAlign(style.End),
												style.FontWeight(600),
												style.TextColor(mediaCDNColdInk(n.ColdMBps)),
												style.NoShrink(true),
											)
										} else {
											label := "—"
											if n.ColdCache == "hit" {
												label = "HIT"
											}
											uikit.Mono(label, 11.5).Style(
												style.Width(80),
												style.TextAlign(style.End),
												style.TextColor(uitheme.AdaptiveInk.Faint),
												style.NoShrink(true),
											)
										}
									}
									if n.SpeedMBps > 0 {
										spColor := mediaCDNSpeedInk(n.SpeedMBps)
										fillPct := float32(0)
										if maxSpeed > 0 {
											fillPct = max(8, min(100, float32(n.SpeedMBps/maxSpeed)*100))
										}
										ui.Box().Style(style.Width(48), style.Height(4), style.Radius(uitheme.RadiusFull), style.Background(uitheme.AdaptiveInk.Track), style.NoShrink(true)).Children(func() {
											ui.Box().Style(style.Width(style.Percent(fillPct)), style.Height(4), style.Radius(uitheme.RadiusFull), style.Background(spColor))
										})
									} else {
										ui.Box().Style(style.Width(48), style.NoShrink(true))
									}
								})
							}
						})
					})
				})
			})
		})
	})
}
