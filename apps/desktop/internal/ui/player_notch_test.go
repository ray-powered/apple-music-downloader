package ui

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/playerstate"
	"amdl/apps/desktop/locales"
)

func TestNotchCoverOpensPlayerWithWakeableControls(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Begin([]listening.Track{{ID: "101", Title: "Song"}}, listening.Start{})
	p.Update(listening.Status{ID: "101", Playing: true, Duration: time.Minute})
	main := stillTester(a.View, 1120, 720)
	defer main.Close()
	main.Frame()
	main.SetWindowActive(false)
	main.SetWindowHidden(true)
	n := &NotchState{Real: true, Open: true, OnOpenMain: func(expand bool) {
		if expand {
			p.Expand()
		}
	}}
	panel := stillTester(func() { a.NotchView(n) }, NotchFullW, NotchFullH)
	defer panel.Close()
	panel.SetWindowActive(false)
	panel.Frame()
	if err := panel.Click(locales.PlayerNotchOpenNowPlaying()); err != nil {
		t.Fatal(err)
	}
	main.Frame()
	main.MoveTo(ui.Point{X: 210, Y: 320})
	main.SetWindowHidden(false)
	main.Frame()
	if err := main.Click(locales.PlayerCollapse()); err == nil {
		t.Fatal("motion while hidden carried over to the restored window")
	}
	// The main window has returned from another Space. It can receive
	// mouse moves before it gains keyboard focus.
	main.MoveTo(ui.Point{X: 220, Y: 320})
	main.Frame()
	if err := main.Click(locales.PlayerQueue()); err != nil {
		t.Fatalf("pointer motion without keyboard focus did not wake the queue button: %v", err)
	}
	main.Advance(4 * time.Second)
	if err := main.Click(locales.PlayerCollapse()); err == nil {
		t.Fatal("controls stayed awake after idle")
	}
	main.MoveTo(ui.Point{X: 230, Y: 320})
	main.Frame()
	if err := main.Click(locales.PlayerCollapse()); err != nil || p.Expanded.Peek() {
		t.Fatalf("moving over the restored player did not allow collapse: %v", err)
	}
}

func TestNotchViewStatesAndAMDLControls(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	settings := mode.DefaultSettings()
	settings.NotchPlayer = true
	settings.NotchActivity = true
	a, _ := newTestApp(settings)
	p := NewPlayback()
	p.Available.Set(true)
	p.NotchAvailable = true
	var cmds []string
	p.Send = func(action string, _ float64) { cmds = append(cmds, action) }
	a.Player = p

	var openedMain, expandedMain, kept bool
	n := &NotchState{
		W0:       185,
		H0:       32,
		Real:     true,
		Open:     true,
		Activity: true,
		OnKeep:   func() { kept = true },
		OnOpenMain: func(expand bool) {
			openedMain = true
			if expand {
				expandedMain = true
			}
		},
		LevelsOverride: func() ([playerstate.SpectrumBands]float32, bool) {
			var lv [playerstate.SpectrumBands]float32
			for i := range lv {
				lv[i] = 0.45 + 0.15*float32(i%3)
			}
			return lv, true
		},
	}

	tt := stillTester(func() { a.NotchView(n) }, NotchFullW, NotchFullH)
	defer tt.Close()

	// 1. Idle state (no active track).
	tt.Frame()
	if !tt.HasText("AMDL") || !tt.HasText(locales.PlayerNotchNotPlaying()) {
		t.Fatalf("idle notch missing AMDL / Not Playing text: %q", tt.Texts())
	}
	if err := tt.Click(locales.ActionOpenAMDL()); err != nil {
		t.Fatalf("click idle Open: %v", err)
	}
	if !openedMain || expandedMain {
		t.Fatalf("idle Open callback mismatch: opened=%v expanded=%v", openedMain, expandedMain)
	}

	// 2. Expanded state with active track & AMDL controls.
	openedMain, expandedMain = false, false
	tracks := []listening.Track{
		{
			ID:         "1697254090",
			Title:      "春日影 (MyGO!!!!! ver.)",
			Artist:     "MyGO!!!!!",
			ArtistID:   "1657982497",
			Storefront: "jp",
			Duration:   255 * time.Second,
			Background: "2d4c8a",
		},
		{
			ID:       "1697254091",
			Title:    "碧天伴走",
			Artist:   "MyGO!!!!!",
			Duration: 220 * time.Second,
		},
	}
	p.Begin(tracks, listening.Start{Index: 0})
	p.Update(listening.Status{
		ID:       tracks[0].ID,
		Index:    0,
		Playing:  true,
		Position: 65 * time.Second,
		Duration: 255 * time.Second,
	})
	n.Bump()
	tt.Frame()

	for _, want := range []string{tracks[0].Title, tracks[0].Artist, "1:05", "−3:10"} {
		if !tt.HasText(want) {
			t.Fatalf("expanded notch missing %q in %q", want, tt.Texts())
		}
	}

	// Verify horizontal symmetry of AMDL controls inside the centered notch.
	toggleRect, ok := tt.Find(locales.PlayerPause())
	if !ok {
		t.Fatalf("Pause button not found in expanded notch")
	}
	centerX := float32(NotchFullW) / 2
	if dx := math.Abs(float64(toggleRect.Center().X - centerX)); dx > 1.5 {
		t.Fatalf("play/pause button center %.1f drifted from notch center %.1f (dx=%.1f)", toggleRect.Center().X, centerX, dx)
	}
	coverRect, ok := tt.Find(locales.PlayerNotchOpenNowPlaying())
	if !ok {
		t.Fatal("cover button not found")
	}
	elapsedRect, ok := tt.Find("1:05")
	if !ok {
		t.Fatal("elapsed timestamp not found")
	}
	if dx := math.Abs(float64(coverRect.X - elapsedRect.X)); dx > 1.0 {
		t.Fatalf("cover left %.1f and elapsed left %.1f are not flush (dx=%.1f)", coverRect.X, elapsedRect.X, dx)
	}

	// Exercise AMDL transport & navigation controls.
	for _, label := range []string{
		locales.PlayerShuffle(),
		locales.PlayerPrevious(),
		locales.PlayerPause(),
		locales.PlayerNext(),
		locales.PlayerRepeat(),
	} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
	}
	wantCmds := []string{"shuffle", "previous", "pause", "next", "repeat"}
	if len(cmds) != len(wantCmds) {
		t.Fatalf("transport commands = %v, want %v", cmds, wantCmds)
	}
	for i, w := range wantCmds {
		if cmds[i] != w {
			t.Fatalf("cmd[%d] = %q, want %q (all: %v)", i, cmds[i], w, cmds)
		}
	}

	// Clicking cover opens main window and expands Now Playing.
	if err := tt.Click(locales.PlayerNotchOpenNowPlaying()); err != nil {
		t.Fatalf("click cover: %v", err)
	}
	if !openedMain || !expandedMain {
		t.Fatalf("cover click did not expand Now Playing: opened=%v expanded=%v", openedMain, expandedMain)
	}

	// Clicking artist link navigates to artist and brings main window forward.
	openedMain, expandedMain = false, false
	if err := tt.Click(tracks[0].Artist); err != nil {
		t.Fatalf("click artist: %v", err)
	}
	if !openedMain || expandedMain {
		t.Fatalf("artist click mismatch: opened=%v expanded=%v", openedMain, expandedMain)
	}

	// 3. Greeting state.
	n.Open = false
	n.Hello = true
	n.Bump()
	tt.Frame()
	if !tt.HasText(locales.PlayerNotchGreetTitle()) {
		t.Fatalf("greeting missing title: %q", tt.Texts())
	}
	if err := tt.Click(locales.PlayerNotchTurnOnLabel()); err != nil {
		t.Fatalf("click Turn On: %v", err)
	}
	if !kept {
		t.Fatal("Turn On button did not fire OnKeep")
	}

	// 4. Compact activity wings state renders cleanly with zero panics.
	n.Hello = false
	n.Activity = true
	n.Bump()
	tt.Frame()
}

func TestPlaybackSettingsNotchSection(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	prefs := mode.DefaultSettings()
	prefs.Mode = mode.Standalone
	a, act := newTestApp(prefs)
	a.Act = applyingActions{fakeActions: act, app: a}
	a.Screen = ScreenSettings
	p := NewPlayback()
	p.Available.Set(true)
	p.NotchAvailable = true
	a.Player = p

	tt := stillTester(a.View, 1280, 1400)
	defer tt.Close()
	tt.Frame()
	if err := tt.Click(locales.PlayerTitle()); err != nil {
		t.Fatalf("open Playback settings section: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	// Main switch is visible; indented children stay collapsed until enabled.
	if !tt.HasText(locales.PlayerNotchTitle()) || !tt.HasText(locales.PlayerNotchShow()) {
		t.Fatalf("Notch Player settings missing when NotchAvailable=true")
	}
	if tt.HasText(locales.PlayerNotchActivity()) {
		t.Fatal("Notch sub-options should stay collapsed while NotchPlayer is off")
	}

	if err := tt.Click(locales.PlayerNotchShow()); err != nil {
		t.Fatalf("toggle Show Notch Player: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if !a.Settings.NotchPlayer || !a.set.draft.NotchPlayer {
		t.Fatalf("NotchPlayer not saved: settings=%v draft=%v", a.Settings.NotchPlayer, a.set.draft.NotchPlayer)
	}
	if !tt.HasText(locales.PlayerNotchActivity()) || !tt.HasText(locales.PlayerNotchVirtual()) {
		t.Fatal("Notch sub-options did not reveal after enabling NotchPlayer")
	}

	if err := tt.Click(locales.PlayerNotchActivity()); err != nil {
		t.Fatalf("toggle Live activity: %v", err)
	}
	if err := tt.Click(locales.PlayerNotchVirtual()); err != nil {
		t.Fatalf("toggle Keep visible without a notch: %v", err)
	}
	tt.Frame()
	if a.Settings.NotchActivity || !a.Settings.NotchVirtual {
		t.Fatalf("sub-option toggles not persisted: activity=%v virtual=%v", a.Settings.NotchActivity, a.Settings.NotchVirtual)
	}
	if !a.Settings.NotchGreeted || !a.set.draft.NotchGreeted {
		t.Fatalf("manually enabling Notch Player must mark NotchGreeted: settings=%v draft=%v", a.Settings.NotchGreeted, a.set.draft.NotchGreeted)
	}

	// Turning it off via Settings and back on externally (e.g. from greeting)
	// must keep the Settings switch, draft, and child rows synchronized.
	if err := tt.Click(locales.PlayerNotchShow()); err != nil {
		t.Fatalf("disable Show Notch Player: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if a.Settings.NotchPlayer || tt.HasText(locales.PlayerNotchActivity()) {
		t.Fatalf("disabling Notch Player did not collapse sub-options: on=%v", a.Settings.NotchPlayer)
	}

	next := a.Settings
	next.NotchPlayer = true
	a.Act.ApplySettings(next)
	a.Sync()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if !a.set.draft.NotchPlayer || !tt.HasText(locales.PlayerNotchActivity()) {
		t.Fatalf("external NotchPlayer enable did not resync Settings draft/sub-options: draft=%v", a.set.draft.NotchPlayer)
	}
}

func TestPlaybackSettingsHidesNotchWhenUnavailable(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	prefs := mode.DefaultSettings()
	prefs.Mode = mode.Standalone
	a, _ := newTestApp(prefs)
	a.Screen = ScreenSettings
	p := NewPlayback()
	p.Available.Set(true)
	p.NotchAvailable = false
	a.Player = p

	tt := stillTester(a.View, 1280, 1400)
	defer tt.Close()
	tt.Frame()
	if err := tt.Click(locales.PlayerTitle()); err != nil {
		t.Fatalf("open Playback settings section: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !tt.HasText(locales.SettingsPlaybackStream()) || !tt.HasText(locales.SettingsPlaybackOutput()) {
		t.Fatal("ordinary playback controls are missing with Notch unavailable")
	}
	if tt.HasText(locales.PlayerNotchTitle()) || tt.HasText(locales.PlayerNotchShow()) {
		t.Fatal("Notch Player settings must stay hidden when NotchAvailable=false")
	}
}

func TestNotchSpringMotionMatchesRingo(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	settings := mode.DefaultSettings()
	settings.NotchPlayer = true
	settings.NotchActivity = true
	a, _ := newTestApp(settings)
	a.PageMotion = true
	p := NewPlayback()
	p.Available.Set(true)
	p.NotchAvailable = true
	a.Player = p

	track := listening.Track{
		ID:       "1697254090",
		Title:    "春日影 (MyGO!!!!! ver.)",
		Artist:   "MyGO!!!!!",
		Duration: 255 * time.Second,
	}
	p.Begin([]listening.Track{track}, listening.Start{Index: 0})
	p.Update(listening.Status{
		ID:       track.ID,
		Index:    0,
		Playing:  true,
		Position: 65 * time.Second,
		Duration: 255 * time.Second,
	})

	n := &NotchState{W0: 185, H0: 32, Real: true, Activity: true}
	tt := ui.NewTester(func() { a.NotchView(n) }, NotchFullW, NotchFullH)
	defer tt.Close()
	tt.Frame()

	// Expand with Ringo's 520ms Bounce=0.22 spring: expanded controls glide
	// in via LivePose(Y: (1-openAnim)*-10) and overshoot past their settled Y
	// before settling, unlike a bounded CubicBezier.
	n.Open = true
	n.Bump()
	var maxY float32
	for range 60 {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		if r, ok := tt.Find(locales.PlayerPause()); ok && r.Y > maxY {
			maxY = r.Y
		}
	}
	settled, ok := tt.Find(locales.PlayerPause())
	if !ok {
		t.Fatal("Pause button not found after expand settled")
	}
	if maxY <= settled.Y+0.15 {
		t.Fatalf("expected Ringo spring bounce overshoot > settled Y %.2f, got max Y %.2f", settled.Y, maxY)
	}

	// Retract: expanded content stays visible during early/mid retract (~96ms)
	// under Ringo's spring + linear fade, instead of vanishing in the first ~60ms.
	n.Open = false
	n.Bump()
	for range 6 { // ~96ms into retract
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if !tt.HasText(track.Title) {
		t.Fatalf("expanded content unmounted too early during retract cross-fade")
	}
	for range 60 {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if tt.HasText(track.Title) {
		t.Fatalf("expanded content remained mounted after retract settled")
	}
}
