//go:build !js

package ui

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

func gpuDiffSettingsNavPages() []settingsPage {
	var pages []settingsPage
	for _, grp := range settingsNav {
		pages = append(pages, grp.pages...)
	}
	return pages
}

func gpuDiffSettingsSectionID(pg settingsPage) string { return cmp.Or(pg.id, "status") }

type gpuDiffSettingsFixtureOpts struct {
	Theme, Locale string
	Scale         float32
	Width, Height float32
	ReduceMotion  bool
	WithPlayer    bool
}

type gpuDiffSettingsArrival struct {
	sectionID, locale        string
	reasons                  []string
	hasModal, headingVisible bool
	contentPane              ui.Rect
	scrollY, maxY            float32
}

func (r gpuDiffSettingsArrival) err() error {
	if len(r.reasons) == 0 {
		return nil
	}
	return fmt.Errorf("settings arrival [%s]: %s (%s) modal=%t heading=%t scroll=%.2f/%.2f",
		strings.Join(r.reasons, ","), r.sectionID, r.locale, r.hasModal, r.headingVisible, r.scrollY, r.maxY)
}

func nearFloat(a, b, tol float32) bool {
	d := float64(a) - float64(b)
	return !math.IsNaN(d) && !math.IsInf(d, 0) && math.Abs(d) <= float64(tol)
}

func rectWithin(in, out ui.Rect, tol float32) bool {
	return in.W > 0 && in.H > 0 && out.W > 0 && out.H > 0 &&
		in.X >= out.X-tol && in.X+in.W <= out.X+out.W+tol && in.Y >= out.Y-tol && in.Y+in.H <= out.Y+out.H+tol
}

// checkGPUDiffSettingsArrival verifies active layer, host capability, mount,
// nav selection, content body/alignment, heading, and scroll stop from live
// layout bounds instead of hardcoded pixel boundaries.
func checkGPUDiffSettingsArrival(a *App, tt *ui.Tester, pg settingsPage) gpuDiffSettingsArrival {
	wantLabel, st := a.settingsPageForHost(pg).label(), a.scrollState("settings")
	top, hasTop := a.set.tops[pg.id]
	el, hasEl := a.set.secEls[pg.id]
	mounted, scrollY, maxY := hasTop && hasEl && el.Valid(), st.Y(), st.MaxY()
	var navPane, contentPane ui.Rect
	var hasNav, hasContent, hasMod bool
	var navCurrent []string
	var headings []ui.Rect
	// AccessAll is pre-order DFS, so each ScrollView precedes its descendants.
	for _, n := range tt.AccessAll() {
		if n.Offscreen || n.Bounds.W <= 0 || n.Bounds.H <= 0 {
			continue
		}
		switch n.Role {
		case ui.RoleDialog, ui.RoleAlertDialog:
			hasMod = true
		case ui.RoleScroll:
			if !hasNav && n.Bounds.W <= settingsNavWidth+2 {
				navPane, hasNav = n.Bounds, true
			} else if !hasContent && n.Bounds.W > settingsNavWidth+2 && nearFloat(n.Bounds.Y, a.set.areaTop, 2) && (!hasNav || n.Bounds.X >= navPane.X+navPane.W-2) {
				contentPane, hasContent = n.Bounds, true
			}
		case ui.RoleButton:
			if hasNav && n.Current == ui.CurrentLocation && rectWithin(n.Bounds, navPane, 2) {
				navCurrent = append(navCurrent, n.Name)
			}
		case ui.RoleHeading:
			if hasContent && n.Level == 1 && n.Name == wantLabel && rectWithin(n.Bounds, contentPane, 1) {
				headings = append(headings, n.Bounds)
			}
		}
	}
	res := gpuDiffSettingsArrival{
		sectionID: gpuDiffSettingsSectionID(pg), locale: locales.Current(),
		hasModal: hasMod, headingVisible: len(headings) > 0, contentPane: contentPane, scrollY: scrollY, maxY: maxY,
	}
	var sec, lay ui.Rect
	visH, minVisH := float32(0), float32(settingsHeadingHeight-1)
	if mounted {
		sec, lay = el.Bounds(), el.LayoutBounds()
		visH = min(sec.Y+sec.H, contentPane.Y+contentPane.H) - max(sec.Y, contentPane.Y)
		if lay.H > settingsHeadingHeight+settingsBodyGap {
			minVisH = settingsHeadingHeight + settingsBodyGap + 0.01
		}
	}
	add := func(bad bool, code string) {
		if bad {
			res.reasons = append(res.reasons, code)
		}
	}
	add(a.Screen != ScreenSettings, "OTHER_SCREEN")
	add(a.Player != nil && a.Player.Expanded.Peek(), "PLAYER_OVERLAY")
	add(hasMod, "MODAL")
	add(!a.showSettingsPage(pg), "UNSUPPORTED")
	add(!mounted, "UNMOUNTED")
	add(a.set.pageSig == nil || a.set.pageSig.Peek() != pg.id, "OTHER_SELECTION")
	add(len(navCurrent) != 1 || navCurrent[0] != wantLabel, "NAV_SELECTION")
	add(!hasContent, "NO_CONTENT_PANE")
	add(!mounted || !hasContent || sec.W <= 0 || lay.W <= 0 || sec.X < contentPane.X-1 || sec.X+sec.W > contentPane.X+contentPane.W+1 || sec.Y < contentPane.Y-1 || sec.Y >= contentPane.Y+contentPane.H || visH < settingsHeadingHeight-1, "SECTION_NOT_IN_CONTENT")
	add(mounted && hasContent && visH < minVisH, "BODY_CLIPPED")
	add(mounted && hasContent && !nearFloat(lay.Y, a.set.areaTop+settingsPinRoom+(top-scrollY), 2), "SECTION_MISALIGNED")
	add(st.Scrolling() || a.set.gliding || a.set.pinPending || !mounted || !nearFloat(scrollY, min(max(top, 0), maxY), 1), "SCROLL")
	add(!res.headingVisible, "NO_VISIBLE_HEADING")
	add(res.headingVisible && mounted && !slices.ContainsFunc(headings, func(h ui.Rect) bool { return h.Y >= sec.Y-2 && h.Y+h.H <= sec.Y+sec.H+2 }), "HEADING_OUTSIDE_SECTION")
	return res
}

func openGPUDiffSettingsSection(opts gpuDiffSettingsFixtureOpts, pg settingsPage) (*App, *ui.Tester, gpuDiffSettingsArrival) {
	theme, loc := cmp.Or(opts.Theme, "dark"), cmp.Or(opts.Locale, gpuDiffLocale())
	scale, w, h := cmp.Or(opts.Scale, 1), cmp.Or(opts.Width, 1280), cmp.Or(opts.Height, 800)
	a, act := newTestApp(remoteSettings())
	a.Act, a.Theme = applyingActions{fakeActions: act, app: a}, theme
	a.Store.Conn.Phase, a.Store.Server.Read, a.Store.Server.Wrapper = client.Live, gpuDiffFixedNow, &client.WrapperStatus{Ready: true}
	a.Store.Server.Accounts = []client.Account{
		{ID: "a1", Name: "jp-primary-long-account@example.com", Region: "jp", Enabled: true, AppleLibrary: true, State: client.AccountActive, Default: true},
		{ID: "a2", Name: "us-alt-stream-account@example.com", Region: "us", Enabled: true, AppleLibrary: false, State: client.AccountActive, Position: 1},
		{ID: "a3", Name: "cn-archive-lossless@example.com", Region: "cn", Enabled: true, AppleLibrary: true, State: client.AccountActive, Position: 2},
		{ID: "a4", Name: "uk-atmos-binaural@example.com", Region: "gb", Enabled: false, AppleLibrary: false, State: client.AccountActive, Position: 3},
	}
	a.Store.Server.Hooks = &client.Hooks{Enabled: true, Entries: []client.HookEntry{{Name: "jellyfin", Type: "webhook", Enabled: true, Origin: "http://127.0.0.1:8096"}}}
	if opts.WithPlayer {
		a.Player = NewPlayback()
		a.Player.Available.Set(true)
	}
	target := gpuDiffSettingsSectionID(pg)
	a.GoSettings(target)
	tt := ui.NewTester(a.View, w, h)
	gpuDiffConfigureTester(tt, theme, scale, opts.ReduceMotion)
	if loc != gpuDiffLocale() {
		tt.SetLocale(loc)
	}
	a.GoSettings(target)
	gpuDiffSettle(tt, 6)
	return a, tt, checkGPUDiffSettingsArrival(a, tt, pg)
}

// newGPUDiffSettingsTesterFactory returns a per-section factory that builds a
// fresh, arrival-verified *ui.Tester for pg on every call.
func newGPUDiffSettingsTesterFactory(t testing.TB, opts gpuDiffSettingsFixtureOpts, pg settingsPage) func() *ui.Tester {
	return func() *ui.Tester {
		t.Helper()
		_, tt, res := openGPUDiffSettingsSection(opts, pg)
		if err := res.err(); err != nil {
			tt.Close()
			t.Fatalf("auto-settings %q (%s): %v", res.sectionID, res.locale, err)
		}
		return tt
	}
}

func withSettingsSection(opts gpuDiffSettingsFixtureOpts, pg settingsPage, fn func(*App, *ui.Tester, gpuDiffSettingsArrival)) {
	a, tt, res := openGPUDiffSettingsSection(opts, pg)
	defer func() { tt.SetLocale(""); tt.Close() }()
	fn(a, tt, res)
}

func requireReasons(t *testing.T, label string, got []string, want ...string) {
	t.Helper()
	for _, code := range want {
		if !slices.Contains(got, code) {
			t.Fatalf("%s: reasons=%v missing %q", label, got, code)
		}
	}
}

func TestGPUDiffSettingsHostCapabilityMatrix(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	pages := gpuDiffSettingsNavPages()
	if len(pages) == 0 || len(locales.Supported) != 4 {
		t.Fatalf("unexpected settingsNav=%d locales=%v", len(pages), locales.Supported)
	}
	for _, withPlayer := range []bool{true, false} {
		name, wantOK, wantUnsup := "without_player", len(locales.Supported)*(len(pages)-1), len(locales.Supported)
		if withPlayer {
			name, wantOK, wantUnsup = "with_player", len(locales.Supported)*len(pages), 0
		}
		t.Run(name, func(t *testing.T) {
			okCount, unsup := 0, 0
			for _, loc := range locales.Supported {
				for _, pg := range pages {
					withSettingsSection(gpuDiffSettingsFixtureOpts{Locale: loc, ReduceMotion: true, WithPlayer: withPlayer}, pg, func(_ *App, tt *ui.Tester, res gpuDiffSettingsArrival) {
						if !withPlayer && pg.id == "playback" {
							requireReasons(t, loc+"/playback", res.reasons, "UNSUPPORTED", "UNMOUNTED", "NAV_SELECTION", "NO_VISIBLE_HEADING")
							unsup++
							return
						}
						if err := res.err(); err != nil {
							t.Fatalf("%s/%s: %v", loc, res.sectionID, err)
						}
						hasCtrl := func(r ui.AccessRole, lbl string) bool {
							n, ok := tt.AccessByRole(r, lbl)
							return ok && !n.Offscreen && rectWithin(n.Bounds, res.contentPane, 1)
						}
						if pg.id == "playback" && (!hasCtrl(ui.RolePopUpButton, locales.PlayerStreamQuality()) || !hasCtrl(ui.RoleSwitch, locales.PlayerSoundCheck())) {
							t.Fatalf("%s/playback missing expected content controls", loc)
						}
						okCount++
					})
				}
			}
			if okCount != wantOK || unsup != wantUnsup {
				t.Fatalf("arrived=%d (want %d), unsupported=%d (want %d)", okCount, wantOK, unsup, wantUnsup)
			}
		})
	}
}

// TestGPUDiffSettingsArrivalAndIsolation covers neighbor redirects (ARRIVAL.md),
// 4-locale tail same-scroll swaps, overlays/unfinished scroll/wrong screen,
// real zh-Hans shared-instance modal bleed, and per-section factory isolation.
func TestGPUDiffSettingsArrivalAndIsolation(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	pages := gpuDiffSettingsNavPages()
	pageByID := func(id string) settingsPage {
		return pages[slices.IndexFunc(pages, func(p settingsPage) bool { return p.id == id })]
	}
	closeTT := func(tt *ui.Tester) { tt.SetLocale(""); tt.Close() }

	headingOnly, fullOK := 0, 0
	for _, loc := range locales.Supported {
		withSettingsSection(gpuDiffSettingsFixtureOpts{Locale: loc, ReduceMotion: true, WithPlayer: true}, pages[0], func(a *App, tt *ui.Tester, _ gpuDiffSettingsArrival) {
			prev := gpuDiffSettingsSectionID(pages[0])
			for i, pg := range pages {
				a.GoSettings(prev)
				prev = gpuDiffSettingsSectionID(pg)
				gpuDiffSettle(tt, 5)
				res := checkGPUDiffSettingsArrival(a, tt, pg)
				if res.headingVisible && !res.hasModal {
					headingOnly++
				}
				if err := res.err(); (i == 0) != (err == nil) {
					t.Fatalf("%s redirect i=%d (%s): err=%v", loc, i, res.sectionID, err)
				}
				if i == 0 {
					fullOK++
				}
				if pg.id == "about" && (!res.headingVisible || !nearFloat(res.scrollY, res.maxY, 1) || !slices.Contains(res.reasons, "OTHER_SELECTION") || !slices.Contains(res.reasons, "NAV_SELECTION")) {
					t.Fatalf("%s tail swap updates->about: heading=%t scroll=%.1f/%.1f reasons=%v", loc, res.headingVisible, res.scrollY, res.maxY, res.reasons)
				}
			}
		})
	}
	if headingOnly <= len(locales.Supported) || fullOK != len(locales.Supported) {
		t.Fatalf("redirect check: headingOnly=%d fullOK=%d", headingOnly, fullOK)
	}

	accountPg, libPg := pageByID("account"), pageByID("library_sync")
	zhOpts := gpuDiffSettingsFixtureOpts{Locale: "zh-Hans", ReduceMotion: true, WithPlayer: true}
	var scrollPt ui.Point
	withSettingsSection(zhOpts, accountPg, func(a *App, tt *ui.Tester, acc gpuDiffSettingsArrival) {
		if err := acc.err(); err != nil {
			t.Fatalf("account arrival: %v", err)
		}
		scrollPt = acc.contentPane.Center()
		checkBad := func(want string, mutate, revert func()) {
			mutate()
			tt.Frame()
			requireReasons(t, want, checkGPUDiffSettingsArrival(a, tt, accountPg).reasons, want)
			revert()
			gpuDiffSettle(tt, 5)
		}
		checkBad("PLAYER_OVERLAY", func() { a.Player.Expanded.Set(true) }, func() { a.Player.Expanded.Set(false) })
		checkBad("SCROLL", func() { tt.SetReduceMotion(false); a.scrollState("settings").ScrollTo(0, 0, settingsGlide) }, func() { tt.SetReduceMotion(true); a.GoSettings("account") })
		checkBad("OTHER_SCREEN", func() { a.Go(ScreenHome) }, func() { a.GoSettings("account") })
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleSwitch && !n.Offscreen && !n.Disabled && rectWithin(n.Bounds, acc.contentPane, 1) {
				tt.ClickAt(n.Bounds.Center())
				gpuDiffSettle(tt, 3)
				break
			}
		}
		requireReasons(t, "account-modal", checkGPUDiffSettingsArrival(a, tt, accountPg).reasons, "MODAL")
		a.GoSettings("library_sync")
		gpuDiffSettle(tt, 5)
		requireReasons(t, "shared-bleed", checkGPUDiffSettingsArrival(a, tt, libPg).reasons, "MODAL")
	})

	libFactory := newGPUDiffSettingsTesterFactory(t, zhOpts, libPg)
	tt1 := libFactory()
	tt1.Scroll(scrollPt, 0, 900)
	gpuDiffSettle(tt1, 3)
	closeTT(tt1)
	tt2 := libFactory()
	closeTT(tt2)
	if tt2 == tt1 {
		t.Fatal("factory reused Tester")
	}
	closeTT(newGPUDiffSettingsTesterFactory(t, gpuDiffSettingsFixtureOpts{
		Theme: "light", Locale: "ja", Width: 1440, Height: 900, ReduceMotion: true, WithPlayer: true,
	}, pageByID("playback"))())
}
