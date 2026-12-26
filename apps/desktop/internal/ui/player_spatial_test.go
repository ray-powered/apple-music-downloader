package ui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SyngUp/amcore-hiro-go/player/spatial"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/playerstate"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	spatialui "amdl/apps/desktop/internal/ui/spatial"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

func sampleSpatialSnapshot(mix spatial.ObjectMix, tuning spatial.Tuning, orient spatial.Orientation, opts spatial.BinauralOptions) spatial.SceneSnapshot {
	snap := spatial.SceneSnapshot{
		Frame:       48000,
		SampleRate:  48000,
		Sequence:    1,
		Layout:      spatial.Binaural,
		Objects:     8,
		Beds:        4,
		Dynamic:     4,
		LFE:         3,
		LFERMS:      0.38,
		LFEPeak:     0.62,
		SpeakerRMS:  [12]float32{0.34, 0.32, 0.42, 0.38, 0.21, 0.19, 0.26, 0.24, 0.29, 0.27, 0.16, 0.15},
		Orientation: orient,
		Tuning:      tuning,
		Mix:         mix,
		Head:        opts.Head,
		Room:        opts.Room,
		Dynamics:    opts.Dynamics,
	}
	objs := []spatial.SceneObject{
		{Index: 0, Bed: "L", Active: true, X: -1, Y: 1, Z: 0, Gain: 1, RMS: 0.28, Peak: 0.48},
		{Index: 1, Bed: "R", Active: true, X: 1, Y: 1, Z: 0, Gain: 1, RMS: 0.25, Peak: 0.44},
		{Index: 2, Bed: "C", Active: true, X: 0, Y: 1, Z: 0, Gain: 1, RMS: 0.34, Peak: 0.55},
		{Index: 3, Bed: "LFE", IsLFE: true, Active: true, Gain: 1, RMS: 0.38, Peak: 0.62},
		{Index: 4, Active: true, X: -0.75, Y: 0.4, Z: 0.65, Gain: 1, RMS: 0.42, Peak: 0.72},
		{Index: 5, Active: true, X: 0.72, Y: -0.25, Z: 0.80, Gain: 1, RMS: 0.31, Peak: 0.58},
		{Index: 6, Active: true, X: 0.15, Y: -0.85, Z: 0.35, Gain: 1, RMS: 0.22, Peak: 0.41},
		{Index: 7, Active: true, X: -0.40, Y: -0.55, Z: 0.92, Gain: 1, RMS: 0.36, Peak: 0.60},
	}
	for i, o := range objs {
		o.Soloed = mix.Soloed(i)
		o.Muted = mix.Muted(i)
		o.Audible = mix.Audible(i)
		snap.Object[i] = o
	}
	return snap
}

func TestPlayerSpatialStageInteractiveControlsAndLifecycle(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	prefs := mode.DefaultSettings()
	prefs.Mode = mode.Standalone
	a, act := newTestApp(prefs)
	a.Act = applyingActions{fakeActions: act, app: a}
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)

	var (
		interactiveCalls []bool
		curMix           spatial.ObjectMix
		curTuning        = spatial.Tuning{HeightScale: 1}
		curOrient        spatial.Orientation
		curBinaural      = spatial.BinauralOptions{Head: "D2", Room: spatial.RoomDry, Dynamics: true}
		headTrackOn      bool
		recentered       int
	)
	ctrl := &playerstate.SpatialControl{
		Scene: func() (spatial.SceneSnapshot, bool) {
			return sampleSpatialSnapshot(curMix, curTuning, curOrient, curBinaural), true
		},
		SetInteractive: func(on bool) { interactiveCalls = append(interactiveCalls, on) },
		SetOrientation: func(o spatial.Orientation) error {
			curOrient = o
			headTrackOn = false
			return nil
		},
		HeadOrientation: func() spatial.Orientation { return curOrient },
		SetObjectMix:    func(m spatial.ObjectMix) { curMix = m },
		ObjectMix:       func() spatial.ObjectMix { return curMix },
		SetTuning: func(tu spatial.Tuning) error {
			curTuning = tu
			return nil
		},
		Tuning: func() spatial.Tuning { return curTuning },
		SetBinaural: func(b spatial.BinauralOptions) error {
			curBinaural = b
			return nil
		},
		Binaural:           func() spatial.BinauralOptions { return curBinaural },
		HeadTrackSupported: func() bool { return true },
		HeadTrackActive:    func() bool { return headTrackOn },
		SetHeadTracking: func(on bool) error {
			headTrackOn = on
			return nil
		},
		RecenterHead: func() {
			recentered++
			curOrient = spatial.Orientation{}
		},
	}

	p.Begin([]listening.Track{{ID: "atmos-1", Title: "Orbit", Artist: "SyngUp"}}, listening.Start{})
	p.Update(listening.Status{
		ID:       "atmos-1",
		Playing:  true,
		Codec:    "ec3",
		Position: 2 * time.Second,
		Duration: 16 * time.Second,
		Signal:   playerstate.Signal{SampleRate: 48000, Bitrate: 768000, Quality: playerstate.SlotAtmosEC3, SpatialLayout: "binaural"},
		Spatial:  ctrl,
	})
	p.expanded.Set(true)

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Advance(500 * time.Millisecond)
	// Wake edge controls like a user moving the cursor inside Now Playing.
	tt.MoveTo(ui.Point{X: 640, Y: 400})
	tt.Advance(250 * time.Millisecond)

	// Open the interactive 3D Spatial Stage from the Now Playing deck.
	if err := tt.Click(locales.PlayerSpatial()); err != nil {
		t.Fatalf("open spatial stage: %v", err)
	}
	tt.Advance(450 * time.Millisecond)

	if len(interactiveCalls) == 0 || !interactiveCalls[len(interactiveCalls)-1] {
		t.Fatalf("expected SetInteractive(true) when entering Spatial Stage, calls=%v", interactiveCalls)
	}
	if !a.Settings.Spatial.Dynamics {
		t.Fatal("expected Dynamics enabled by default in DefaultSettings")
	}

	// A system gesture can take over a press without releasing it. Exercise
	// the same visible channel with both buttons before committing a click.
	cam := buildSpatialCamera(ui.Rect{W: 1280, H: 800}, false, 0, .52, 9.3, 1, vec3{}, curOrient)
	x, y, _, _, _ := cam.Project(vec3{-spatialMixRadius, spatialMixRadius, 0})
	point := ui.Point{X: x, Y: y}
	for _, button := range []int{0, 1} {
		tt.PressButton(point, button, 1)
		tt.CancelPress()
		if curMix.SoloMask != 0 || curMix.MuteMask != 0 {
			t.Fatalf("cancelling button %d changed channel mix to %+v", button, curMix)
		}
	}
	tt.ClickAt(point)
	if !curMix.Soloed(0) || curMix.MuteMask != 0 {
		t.Fatalf("click did not solo the visible left channel: %+v", curMix)
	}
	tt.ClickAt(point)
	if curMix.SoloMask != 0 {
		t.Fatal("click did not restore channel mix")
	}

	// Bulk toggle starts as Mute All when every object is audible, then flips to Restore All.
	if err := tt.Click(locales.PlayerSpatialMuteAll()); err != nil {
		t.Fatalf("click mute all: %v", err)
	}
	tt.Frame()
	if curMix.MuteMask != 0xff || curMix.SoloMask != 0 {
		t.Fatalf("expected Mute all to mute all 8 objects, got %+v", curMix)
	}
	if err := tt.Click(locales.PlayerSpatialRestoreAll()); err != nil {
		t.Fatalf("click restore all after mute all: %v", err)
	}
	tt.Frame()
	if curMix != (spatial.ObjectMix{}) {
		t.Fatalf("expected Restore all to clear mix, got %+v", curMix)
	}

	// Clicking a channel on the bottom ribbon toggles that object's ON/OFF mute state
	// (leaving 3D orb clicks to Solo/focus).
	if err := tt.Click(locales.PlayerSpatialObjectLabel(5)); err != nil {
		t.Fatalf("click channel 5: %v", err)
	}
	tt.Frame()
	if !curMix.Muted(4) || curMix.SoloMask != 0 {
		t.Fatalf("expected channel 5 ribbon click to mute object 4 without soloing, mix=%+v", curMix)
	}
	if err := tt.Click(locales.PlayerSpatialObjectLabel(5)); err != nil {
		t.Fatalf("click channel 5 again to unmute: %v", err)
	}
	tt.Frame()
	if curMix != (spatial.ObjectMix{}) {
		t.Fatalf("expected second ribbon click to unmute object 4, mix=%+v", curMix)
	}

	// Head Tracking stays on the top bar when supported.
	if err := tt.Click(locales.PlayerSpatialHeadTrack()); err != nil {
		t.Fatalf("click head tracking: %v", err)
	}
	tt.Frame()
	if !headTrackOn {
		t.Fatal("expected head tracking to activate")
	}

	// Open Spatial Controls Liquid Glass popover: Room, Dynamics, Focus slider, and Reset live inside.
	if err := tt.Click(locales.PlayerSpatialControls()); err != nil {
		t.Fatalf("open spatial controls popover: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if err := tt.Click(locales.PlayerSpatialRoomMid()); err != nil {
		t.Fatalf("click room mid inside popover: %v", err)
	}
	tt.Frame()
	if curBinaural.Room != spatial.RoomMid || a.Settings.Spatial.Room != "mid" {
		t.Fatalf("room hot-swap failed: engine=%q settings=%q", curBinaural.Room, a.Settings.Spatial.Room)
	}
	if err := tt.Click(locales.PlayerSpatialDynamics()); err != nil {
		t.Fatalf("toggle dynamics off inside popover: %v", err)
	}
	tt.Frame()
	if curBinaural.Dynamics || a.Settings.Spatial.Dynamics {
		t.Fatalf("dynamics hot-swap off failed: engine=%v settings=%v", curBinaural.Dynamics, a.Settings.Spatial.Dynamics)
	}
	focusLabel, ok := tt.Find(locales.PlayerSpatialFocus())
	if !ok {
		t.Fatal("missing Focus slider inside spatial controls popover")
	}
	// Click ~78% along the slider track right next to the 44px label (8px gap + ~262px track).
	tt.ClickAt(ui.Point{X: focusLabel.X + focusLabel.W + 8 + 205, Y: focusLabel.Center().Y})
	tt.Frame()
	if curTuning.Focus < 0.65 {
		t.Fatalf("expected Focus slider click to update tuning.Focus >= 0.65, got %v (rect=%+v)", curTuning.Focus, focusLabel)
	}
	if err := tt.Click(locales.PlayerSpatialReset()); err != nil {
		t.Fatalf("click reset: %v", err)
	}
	tt.Frame()
	if recentered == 0 {
		t.Fatal("expected Reset while head-tracking to call RecenterHead")
	}

	// Close popover by switching to First Person view.
	if err := tt.Click(locales.PlayerSpatialFirstPerson()); err != nil {
		t.Fatalf("click first person: %v", err)
	}
	tt.Frame()

	// Return to Lyrics pane: interactive telemetry must turn back off.
	if err := tt.Click(locales.PlayerLyrics()); err != nil {
		t.Fatalf("return to lyrics: %v", err)
	}
	tt.Advance(450 * time.Millisecond)
	if interactiveCalls[len(interactiveCalls)-1] {
		t.Fatalf("expected SetInteractive(false) after leaving Spatial Stage, calls=%v", interactiveCalls)
	}
}

func TestPlayerSpatialStageNonEC3SwitchPrompt(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	synctest.Test(t, func(t *testing.T) {
		prefs := mode.DefaultSettings()
		prefs.Mode = mode.Standalone
		a, act := newTestApp(prefs)
		a.Act = applyingActions{fakeActions: act, app: a}
		p := NewPlayback()
		a.Player = p
		p.Available.Set(true)
		p.TrackStreams = func(_ context.Context, _ listening.Track) ([]playerstate.TrackStream, error) {
			return []playerstate.TrackStream{
				{Slot: playerstate.SlotLossless, Codec: "alac", BitDepth: 24, SampleRate: 48000, Quality: "lossless"},
				{Slot: playerstate.SlotAtmosEC3, Codec: "ec3", SampleRate: 48000, BitRate: 768000, Quality: "atmos-ec3"},
			}, nil
		}
		var switched []playerstate.StreamSwitch
		p.SwitchStream = func(sw playerstate.StreamSwitch) { switched = append(switched, sw) }
		p.Begin([]listening.Track{{ID: "song-1", Title: "Song"}}, listening.Start{})
		p.Update(listening.Status{
			ID:      "song-1",
			Playing: true,
			Codec:   "alac",
			Signal:  playerstate.Signal{BitDepth: 24, SampleRate: 48000, Quality: "lossless"},
		})
		p.expanded.Set(true)
		tt := stillTester(a.View, 1280, 800)
		defer tt.Close()
		tt.Advance(400 * time.Millisecond)
		tt.MoveTo(ui.Point{X: 640, Y: 400})
		tt.Advance(250 * time.Millisecond)
		if err := tt.Click(locales.PlayerSpatial()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		tt.Advance(400 * time.Millisecond)
		// Entering Spatial Stage on a stereo track that offers an Atmos EC-3
		// rendition must automatically trigger the switch without a second click.
		if len(switched) != 1 || switched[0].Slot != playerstate.SlotAtmosEC3 {
			t.Fatalf("auto-switched = %+v, want [atmos-ec3]", switched)
		}
	})
}

func TestSpatialExplanatoryTextsSingleLineAllLocales(t *testing.T) {
	ui.TakeTurn(t)
	for _, loc := range []string{"en", "zh-Hans", "zh-Hant", "ja"} {
		t.Run(loc, func(t *testing.T) {
			setTestLocale(t, loc)
			cases := []struct {
				name string
				text func() string
				maxW float32
				size float32
			}{
				{"atmos-help", locales.PlayerAtmosHelp, 640, 12},
				{"spatial-output-help", locales.PlayerSpatialOutputHelp, 640, 12},
				{"spatial-loading", locales.PlayerSpatialLoading, 900, 14},
				{"spatial-switch-prompt", locales.PlayerSpatialSwitchPrompt, 900, 14},
				{"spatial-unavailable", locales.PlayerSpatialUnavailable, 900, 14},
				{"spatial-hint", locales.PlayerSpatialHint, 366, 10.5},
			}
			// Resolve copy while this tester owns the requested locale.
			// Building the strings before SetLocale reads the previous case.
			var c *ui.Context
			tt := stillTester(func() {
				c = ui.Current()
				ui.Column().Children(func() {
					for _, tc := range cases {
						ui.Box().Style(style.Width(tc.maxW)).Children(func() {
							ui.Text(tc.text()).Style(style.FontSize(tc.size), style.LineHeight(1.4))
						})
					}
				})
			}, 1280, 360)
			defer tt.Close()
			defer tt.SetLocale("")
			tt.SetLocale(loc)
			if got := locales.Current(); got != loc {
				t.Fatalf("active locale %q, want %q", got, loc)
			}
			for _, tc := range cases {
				want := tc.text()
				r, ok := tt.Find(want)
				natW := c.ShapeText(want, style.FontSize(tc.size), 0).Width
				if want == "" || !ok || r.W <= 0 || r.H <= 0 || r.H > tc.size*1.4*1.45 || r.W > tc.maxW+1 || natW > tc.maxW+1 {
					t.Errorf("[%s] %s: expected one visible line within %.0f (natW=%.1f), got %v for %q", loc, tc.name, tc.maxW, natW, r, want)
				}
			}
		})
	}
}

func TestSpatialPopoverHintAndLocalizedHUD(t *testing.T) {
	ui.TakeTurn(t)
	opts := spatial.BinauralOptions{Head: "D2", Room: spatial.RoomDry, Dynamics: true}
	for _, loc := range locales.Supported {
		t.Run(loc, func(t *testing.T) {
			setTestLocale(t, loc)
			prefs := mode.DefaultSettings()
			prefs.Mode = mode.Standalone
			a, act := newTestApp(prefs)
			a.Act = applyingActions{fakeActions: act, app: a}
			p := NewPlayback()
			a.Player = p
			p.Available.Set(true)
			p.Begin([]listening.Track{{ID: "atmos-1", Title: "Orbit", Artist: "SyngUp"}}, listening.Start{})
			p.Update(listening.Status{
				ID: "atmos-1", Playing: true, Codec: "ec3", Position: 2 * time.Second, Duration: 16 * time.Second,
				Signal: playerstate.Signal{SampleRate: 48000, Bitrate: 768000, Quality: playerstate.SlotAtmosEC3, SpatialLayout: "binaural"},
				Spatial: &playerstate.SpatialControl{
					Scene: func() (spatial.SceneSnapshot, bool) {
						return sampleSpatialSnapshot(spatial.ObjectMix{}, spatial.Tuning{HeightScale: 1}, spatial.Orientation{}, opts), true
					},
					Binaural: func() spatial.BinauralOptions { return opts },
				},
			})
			p.expanded.Set(true)

			tt := stillTester(a.View, 1280, 800)
			defer func() { tt.SetLocale(""); tt.Close() }()
			tt.SetLocale(loc)
			tt.Advance(500 * time.Millisecond)
			tt.MoveTo(ui.Point{X: 640, Y: 400})
			tt.Advance(250 * time.Millisecond)
			if err := tt.Click(locales.PlayerSpatial()); err != nil {
				t.Fatalf("[%s] open spatial stage: %v", loc, err)
			}
			tt.Advance(450 * time.Millisecond)

			var hud string
			for _, txt := range tt.Texts() {
				if strings.HasPrefix(txt, "Dolby Atmos · ") && strings.HasSuffix(txt, " · D2") {
					hud = txt
					break
				}
			}
			if hud == "" {
				t.Fatalf("[%s] spatial HUD status not found in %q", loc, tt.Texts())
			}
			if (loc == "en" && !strings.Contains(hud, "7 Obj")) || (loc != "en" && strings.Contains(hud, " Obj ·")) {
				t.Errorf("[%s] unexpected spatial HUD: %q", loc, hud)
			}
			hudStyle := style.Of(style.FontSize(11), style.FontWeight(550), style.FontFeatures("tnum"))
			hudNat := a.uiCtx().ShapeText(hud, hudStyle, 0).Width
			if r, ok := tt.Find(hud); !ok || hudNat > r.W+1.5 {
				t.Errorf("[%s] spatial HUD clipped: ok=%v bounds=%v nat=%.1f text=%q", loc, ok, r, hudNat, hud)
			}
			if err := tt.Click(locales.PlayerSpatialControls()); err != nil {
				t.Fatalf("[%s] open spatial controls: %v", loc, err)
			}
			tt.Advance(250 * time.Millisecond)

			// Every visible label inside the Spatial Controls popover (including
			// slider labels such as Japanese "フォーカス") must fit untruncated.
			labelStyle := style.Of(style.FontSize(12), style.FontWeight(600), style.SingleLine(true))
			checkPopLabel := func(name, text string, st style.Attr) ui.Rect {
				t.Helper()
				r, ok := tt.Find(text)
				nat := a.uiCtx().ShapeText(text, st, 0).Width
				if !ok || r.W <= 0 || r.H <= 0 || nat > r.W+0.5 {
					t.Errorf("[%s] spatial popover %s truncated/missing: ok=%v bounds=%v nat=%.1f text=%q", loc, name, ok, r, nat, text)
				}
				return r
			}
			focusR := checkPopLabel("focus", locales.PlayerSpatialFocus(), labelStyle)
			heightR := checkPopLabel("height", locales.PlayerSpatialHeight(), labelStyle)
			if abs32(focusR.X-heightR.X) > 0.5 || abs32(focusR.W-heightR.W) > 0.5 {
				t.Errorf("[%s] slider labels misaligned: focus=%v height=%v", loc, focusR, heightR)
			}
			checkPopLabel("room", locales.PlayerSpatialRoom(), labelStyle)
			checkPopLabel("dynamics", locales.PlayerSpatialDynamics(), labelStyle)
			for _, tc := range []struct {
				name, text string
			}{
				{"tour", locales.PlayerSpatialTour()},
				{"walk", locales.PlayerSpatialWalk()},
				{"reset", locales.PlayerSpatialReset()},
				{"room-dry", locales.PlayerSpatialRoomDry()},
				{"room-near", locales.PlayerSpatialRoomNear()},
				{"room-mid", locales.PlayerSpatialRoomMid()},
				{"room-far", locales.PlayerSpatialRoomFar()},
			} {
				checkPopLabel(tc.name, tc.text, deckSegLabelSty)
			}
			valStyle := style.Of(style.FontSize(11.5), style.FontFeatures("tnum"), style.SingleLine(true))
			checkPopLabel("focus-val", "0%", valStyle)
			checkPopLabel("height-val", "1.0×", valStyle)

			hint := locales.PlayerSpatialHint()
			hintNat := a.uiCtx().ShapeText(hint, style.FontSize(10.5), 0).Width
			if r, ok := tt.Find(hint); !ok || r.H > 10.5*1.35*1.45 || hintNat > r.W+1.5 {
				t.Errorf("[%s] popover hint wrapped/clipped: ok=%v bounds=%v nat=%.1f text=%q", loc, ok, r, hintNat, hint)
			}
		})
	}
}

func TestSpatialHUDMaxObjectsBinauralUntruncatedAllLocales(t *testing.T) {
	ui.TakeTurn(t)
	opts := spatial.BinauralOptions{Head: "", Room: spatial.RoomDry, Dynamics: true}
	for _, loc := range locales.Supported {
		t.Run(loc, func(t *testing.T) {
			setTestLocale(t, loc)
			prefs := mode.DefaultSettings()
			prefs.Mode = mode.Standalone
			a, act := newTestApp(prefs)
			a.Act = applyingActions{fakeActions: act, app: a}
			p := NewPlayback()
			a.Player = p
			p.Available.Set(true)
			p.Begin([]listening.Track{{ID: "atmos-max", Title: "Haruhikage", Artist: "MyGO!!!!!"}}, listening.Start{})
			p.Update(listening.Status{
				ID: "atmos-max", Playing: true, Codec: "ec3", Position: 2 * time.Second, Duration: 16 * time.Second,
				Signal: playerstate.Signal{SampleRate: 48000, Bitrate: 768000, Quality: playerstate.SlotAtmosEC3, SpatialLayout: "binaural"},
				Spatial: &playerstate.SpatialControl{
					Scene: func() (spatial.SceneSnapshot, bool) {
						snap := sampleSpatialSnapshot(spatial.ObjectMix{}, spatial.Tuning{HeightScale: 1}, spatial.Orientation{}, opts)
						snap.Objects = spatial.MaxObjects
						for i := 8; i < spatial.MaxObjects; i++ {
							snap.Object[i] = spatial.SceneObject{Index: i, Active: true, Audible: true, Gain: 1, RMS: 0.3}
						}
						return snap, true
					},
					Binaural: func() spatial.BinauralOptions { return opts },
				},
			})
			p.expanded.Set(true)

			tt := stillTester(a.View, 1280, 800)
			defer func() { tt.SetLocale(""); tt.Close() }()
			tt.SetLocale(loc)
			tt.Advance(500 * time.Millisecond)
			tt.MoveTo(ui.Point{X: 640, Y: 400})
			tt.Advance(250 * time.Millisecond)
			if err := tt.Click(locales.PlayerSpatial()); err != nil {
				t.Fatalf("[%s] open spatial stage: %v", loc, err)
			}
			tt.Advance(450 * time.Millisecond)

			want := locales.PlayerSpatialStatus(spatial.MaxObjects-1, locales.PlayerBinaural())
			hudStyle := style.Of(style.FontSize(11), style.FontWeight(550), style.FontFeatures("tnum"))
			hudNat := a.uiCtx().ShapeText(want, hudStyle, 0).Width
			if r, ok := tt.Find(want); !ok || hudNat > r.W+1.5 {
				t.Errorf("[%s] max-objects spatial HUD clipped: ok=%v bounds=%v nat=%.1f text=%q", loc, ok, r, hudNat, want)
			}
		})
	}
}

func TestSpatialCollapseKeepsMiniCoverContinuous(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// Encode a solid vivid-green cover so the sidebar mini-cover slot is
	// unambiguously distinguishable from the dark-slate placeholder background.
	coverImg := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			coverImg.SetRGBA(x, y, color.RGBA{R: 16, G: 230, B: 64, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, coverImg); err != nil {
		t.Fatal(err)
	}
	coverPNG := pngBuf.Bytes()

	prefs := mode.DefaultSettings()
	prefs.Mode = mode.Standalone
	a, _ := newTestApp(prefs)
	a.Theme = "dark"
	a.PageMotion = true
	art := testkit.NewThread(t)
	a.Art = artwork.NewWith(art.Post, roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"image/png"}},
			Body:       io.NopCloser(bytes.NewReader(coverPNG)),
		}, nil
	}))

	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	ctrl := &playerstate.SpatialControl{
		Scene: func() (spatial.SceneSnapshot, bool) {
			return sampleSpatialSnapshot(spatial.ObjectMix{}, spatial.Tuning{HeightScale: 1}, spatial.Orientation{}, spatial.BinauralOptions{Head: "D2", Dynamics: true}), true
		},
		Binaural: func() spatial.BinauralOptions { return spatial.BinauralOptions{Head: "D2", Dynamics: true} },
	}
	p.Begin([]listening.Track{{
		ID:         "atmos-collapse-1",
		Title:      "Orbit",
		Artist:     "SyngUp",
		Cover:      "https://example.test/cover/{w}x{h}.png",
		Background: "#102038",
	}}, listening.Start{})
	p.Update(listening.Status{
		ID:       "atmos-collapse-1",
		Playing:  true,
		Codec:    "ec3",
		Position: 2 * time.Second,
		Duration: 30 * time.Second,
		Signal:   playerstate.Signal{SampleRate: 48000, Bitrate: 768000, Quality: playerstate.SlotAtmosEC3, SpatialLayout: "binaural"},
		Spatial:  ctrl,
	})

	tt := ui.NewTesterWith(a.View, 1120, 720, ui.TesterOptions{Dark: true})
	defer tt.Close()
	tt.Frame()
	art.Until(func() bool { return a.Art.Peek(p.Current().Cover, 76) != nil })
	tt.Frame()
	tt.Advance(200 * time.Millisecond)

	// Record the mini-cover bounds at rest and verify green artwork is rendered.
	if !p.origin.Valid() {
		t.Fatal("missing sidebar mini-cover origin")
	}
	origin := p.origin.Bounds()
	meanGreenExcess := func(img *image.RGBA, r ui.Rect) float64 {
		var sum float64
		var n int
		x0, y0 := max(0, int(r.X)+2), max(0, int(r.Y)+2)
		x1, y1 := min(img.Bounds().Dx(), int(r.X+r.W)-2), min(img.Bounds().Dy(), int(r.Y+r.H)-2)
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				px := img.RGBAAt(x, y)
				if diff := int(px.G) - int(px.R); diff > 0 {
					sum += float64(diff)
				}
				n++
			}
		}
		if n == 0 {
			t.Fatalf("mini-cover measurement is empty at %v", r)
		}
		return sum / float64(n)
	}
	green := func() float64 {
		if img := captureFrameForPixelCheck(t, tt); img != nil {
			return meanGreenExcess(img, origin)
		}
		return 0
	}
	baseGreen := green()
	// Expand into regular Lyrics deck: deckCover owns the visual slot (p.present = true).
	if err := tt.Click(locales.PlayerNow()); err != nil {
		t.Fatalf("expand player: %v", err)
	}
	tt.Advance(550 * time.Millisecond)
	if !p.present.Peek() {
		t.Fatal("expected p.present=true while regular deck cover is visible")
	}

	// Switch to Spatial Stage: deckCover is hidden behind spatialPane, so p.present must clear.
	tt.MoveTo(ui.Point{X: 560, Y: 360})
	tt.Advance(250 * time.Millisecond)
	if err := tt.Click(locales.PlayerSpatial()); err != nil {
		t.Fatalf("enter spatial stage: %v", err)
	}
	tt.Advance(500 * time.Millisecond)
	if p.present.Peek() {
		t.Fatal("expected p.present=false once deckCover is hidden in Spatial Stage")
	}

	// Collapse directly from Spatial Stage and sample every 16ms frame.
	// Once the backdrop fades below opaque, the mini cover must fade back in
	// smoothly (multiple intermediate luminance steps) with no empty gap
	// followed by a single-frame 0 -> 100% hard pop.
	if err := tt.Click(locales.PlayerCollapse()); err != nil {
		t.Fatalf("collapse from spatial stage: %v", err)
	}
	var samples [32]float64
	for i := range samples {
		tt.Frame()
		if p.present.Peek() {
			t.Fatalf("frame %d: p.present must stay false during collapse from Spatial Stage", i)
		}
		samples[i] = green()
	}
	t.Run("collapse-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		if baseGreen < 150 {
			t.Fatalf("expected vivid green mini cover at rest, got mean G-R=%.1f in %+v", baseGreen, origin)
		}
		var prevGreen, maxJump float64
		var midSteps int
		for _, g := range samples {
			if g > baseGreen*0.10 && g < baseGreen*0.88 {
				midSteps++
			}
			if g-prevGreen > maxJump {
				maxJump = g - prevGreen
			}
			prevGreen = g
		}
		if prevGreen < baseGreen*0.92 {
			t.Fatalf("mini cover did not recover after collapse: got %.1f, want ~%.1f", prevGreen, baseGreen)
		}
		if midSteps < 3 || maxJump > baseGreen*0.55 {
			t.Fatalf("mini cover hard-popped instead of fading smoothly (midSteps=%d, maxJump=%.1f, baseGreen=%.1f)", midSteps, maxJump, baseGreen)
		}

	})

	// Re-expand directly into Spatial Stage: p.present stays false and Spatial Stage mounts cleanly.
	if err := tt.Click(locales.PlayerNow()); err != nil {
		t.Fatalf("re-expand directly into spatial stage: %v", err)
	}
	tt.Advance(550 * time.Millisecond)
	if !p.expanded.Peek() || p.pane.Peek() != spatialPane || p.present.Peek() {
		t.Fatalf("unexpected state after re-expand into spatial: expanded=%v pane=%v present=%v",
			p.expanded.Peek(), p.pane.Peek(), p.present.Peek())
	}
}

func TestPlayerSpatialButtonVisibilityTracksAtmosAvailability(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	synctest.Test(t, func(t *testing.T) {
		prefs := mode.DefaultSettings()
		prefs.Mode = mode.Standalone
		a, act := newTestApp(prefs)
		a.Act = applyingActions{fakeActions: act, app: a}
		p := NewPlayback()
		a.Player = p
		p.Available.Set(true)

		var probed []string
		gate := make(chan struct{})
		streamsByID := map[string][]playerstate.TrackStream{
			"atmos-offline": {
				{Slot: playerstate.SlotLocal, LocalIndex: 0, Codec: "alac", BitDepth: 24, SampleRate: 48000, Quality: playerstate.SlotLocal},
			},
			"unknown-local-ec3": {
				{Slot: playerstate.SlotLocal, LocalIndex: 0, Codec: "alac", BitDepth: 24, SampleRate: 48000, Quality: playerstate.SlotLocal},
				{Slot: playerstate.SlotLocal, LocalIndex: 1, Codec: "ec3", SampleRate: 48000, BitRate: 768000, Quality: playerstate.SlotLocal},
			},
			"unknown-stereo": {
				{Slot: playerstate.SlotLossless, Codec: "alac", BitDepth: 24, SampleRate: 48000, Quality: "lossless"},
			},
		}
		p.TrackStreams = func(ctx context.Context, tr listening.Track) ([]playerstate.TrackStream, error) {
			probed = append(probed, tr.ID)
			select {
			case <-gate:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return streamsByID[tr.ID], nil
		}
		var switched []playerstate.StreamSwitch
		p.SwitchStream = func(sw playerstate.StreamSwitch) { switched = append(switched, sw) }

		queue := []listening.Track{
			{ID: "stereo-known", Title: "Stereo Track", Atmos: listening.AtmosAbsent},
			{ID: "atmos-offline", Title: "Atmos Trait Offline", Atmos: listening.AtmosAvailable},
			{ID: "unknown-local-ec3", Title: "Local EC3 Track", Atmos: listening.AtmosUnknown},
			{ID: "unknown-stereo", Title: "Unknown Stereo", Atmos: listening.AtmosUnknown},
		}
		p.Begin(queue, listening.Start{Index: 0})
		p.Update(listening.Status{
			ID: "stereo-known", Index: 0, Playing: true, Codec: "alac",
			Signal: playerstate.Signal{BitDepth: 24, SampleRate: 48000, Quality: "lossless"},
		})
		p.expanded.Set(true)

		tt := stillTester(a.View, 1280, 800)
		defer tt.Close()
		tt.Advance(200 * time.Millisecond)
		tt.MoveTo(ui.Point{X: 640, Y: 400})
		tt.Advance(250 * time.Millisecond)

		// 1. Known stereo-only track: button stays hidden and skips TrackStreams probe.
		if _, ok := tt.Find(locales.PlayerSpatial()); ok {
			t.Fatal("expected Spatial button hidden for stereo-only track with AtmosAbsent")
		}
		if len(probed) != 0 {
			t.Fatalf("expected 0 TrackStreams probes for AtmosAbsent track, got %v", probed)
		}
		lyricsRect, okL := tt.Find(locales.PlayerLyrics())
		queueRect, okQ := tt.Find(locales.PlayerQueue())
		if !okL || !okQ {
			t.Fatalf("missing Lyrics/Queue buttons: okL=%v okQ=%v", okL, okQ)
		}

		// 2. Track with AtmosAvailable trait: button appears on frame 0 before probe resolves.
		p.Update(listening.Status{
			ID: "atmos-offline", Index: 1, Playing: true, Codec: "alac",
			Signal: playerstate.Signal{BitDepth: 24, SampleRate: 48000, Quality: "lossless"},
		})
		tt.Frame()
		if _, ok := tt.Find(locales.PlayerSpatial()); !ok {
			t.Fatal("expected Spatial button visible immediately on frame 0 for AtmosAvailable track")
		}
		if gotL, _ := tt.Find(locales.PlayerLyrics()); gotL != lyricsRect {
			t.Fatalf("Lyrics button shifted when Spatial button appeared: %v -> %v", lyricsRect, gotL)
		}
		if gotQ, _ := tt.Find(locales.PlayerQueue()); gotQ != queueRect {
			t.Fatalf("Queue button shifted when Spatial button appeared: %v -> %v", queueRect, gotQ)
		}

		// Once background probe confirms no EC-3 stream (e.g. offline local ALAC only),
		// the button hides cleanly while Lyrics/Queue remain anchored.
		close(gate)
		synctest.Wait()
		tt.Frame()
		if _, ok := tt.Find(locales.PlayerSpatial()); ok {
			t.Fatal("expected Spatial button hidden once stream inventory confirmed no EC-3")
		}
		if gotL, _ := tt.Find(locales.PlayerLyrics()); gotL != lyricsRect {
			t.Fatalf("Lyrics button shifted when Spatial button hid: %v -> %v", lyricsRect, gotL)
		}

		// 3. Unknown-trait track with a downloaded local EC-3 file: hidden while probing,
		// then appears once resolved and auto-switches to the local EC-3 index on entry.
		gate = make(chan struct{})
		p.Update(listening.Status{
			ID: "unknown-local-ec3", Index: 2, Playing: true, Codec: "alac", Local: true,
			Signal: playerstate.Signal{LocalIndex: 0, BitDepth: 24, SampleRate: 48000, Quality: playerstate.SlotLocal},
		})
		tt.Frame()
		if _, ok := tt.Find(locales.PlayerSpatial()); ok {
			t.Fatal("expected Spatial button hidden while probing unknown-trait track")
		}
		close(gate)
		synctest.Wait()
		tt.Frame()
		if _, ok := tt.Find(locales.PlayerSpatial()); !ok {
			t.Fatal("expected Spatial button visible after discovering local EC-3 download")
		}

		// Enter Spatial Stage from Queue pane so we can verify auto-exit restores Queue.
		if err := tt.Click(locales.PlayerQueue()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if p.pane.Peek() != queuePane {
			t.Fatalf("pane = %v, want queuePane", p.pane.Peek())
		}
		if err := tt.Click(locales.PlayerSpatial()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if len(switched) != 1 || switched[0].Slot != playerstate.SlotLocal || switched[0].LocalIndex != 1 {
			t.Fatalf("auto-switched = %+v, want local EC-3 index 1", switched)
		}

		// 4. Skipping inside Spatial Stage to an unknown-trait track must stay in
		// Spatial Stage while probing, then auto-exit back to Queue once confirmed stereo-only.
		gate = make(chan struct{})
		p.Update(listening.Status{
			ID: "unknown-stereo", Index: 3, Playing: true, Codec: "alac",
			Signal: playerstate.Signal{BitDepth: 24, SampleRate: 48000, Quality: "lossless"},
		})
		tt.Frame()
		if p.pane.Peek() != spatialPane {
			t.Fatalf("prematurely exited Spatial Stage while probing next track: pane=%v", p.pane.Peek())
		}
		if _, ok := tt.Find(locales.PlayerSpatial()); !ok {
			t.Fatal("Spatial button disappeared prematurely while probing inside Spatial Stage")
		}
		close(gate)
		synctest.Wait()
		tt.Frame()
		if p.pane.Peek() != queuePane {
			t.Fatalf("expected auto-exit back to queuePane after confirming no EC-3, got %v", p.pane.Peek())
		}
		if _, ok := tt.Find(locales.PlayerSpatial()); ok {
			t.Fatal("expected Spatial button hidden after confirming unknown-stereo has no EC-3")
		}

		// 5. Skipping inside Spatial Stage directly to an AtmosAbsent track exits immediately.
		p.Update(listening.Status{
			ID: "unknown-local-ec3", Index: 2, Playing: true, Codec: "ec3", Local: true,
			Signal: playerstate.Signal{LocalIndex: 1, SampleRate: 48000, Bitrate: 768000, Quality: playerstate.SlotLocal},
		})
		tt.Frame()
		if err := tt.Click(locales.PlayerSpatial()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if p.pane.Peek() != spatialPane {
			t.Fatalf("pane = %v, want spatialPane", p.pane.Peek())
		}
		p.Update(listening.Status{
			ID: "stereo-known", Index: 0, Playing: true, Codec: "alac",
			Signal: playerstate.Signal{BitDepth: 24, SampleRate: 48000, Quality: "lossless"},
		})
		tt.Frame()
		if p.pane.Peek() != queuePane {
			t.Fatalf("expected immediate auto-exit to queuePane for AtmosAbsent track, got %v", p.pane.Peek())
		}
	})
}

func TestPlayerSpatialButtonRevealZeroJitterAndTrackTraitsPropagation(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	prefs := mode.DefaultSettings()
	prefs.Mode = mode.Standalone
	a, act := newTestApp(prefs)
	a.Act = applyingActions{fakeActions: act, app: a}
	a.PageMotion = true
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)

	// Verify album pageQueue carries track-level AudioTraits without inheriting album-level Atmos.
	page := &store.AlbumPage{
		ID:     "alb-1",
		Status: store.SearchReady,
		Album: client.Album{
			ID:          "alb-1",
			Title:       "Mixed Album",
			AudioTraits: []string{"atmos", "lossless"},
			Tracks: []client.AlbumTrack{
				{ID: "1001", Name: "Stereo Cut", AudioTraits: []string{"lossless", "lossy-stereo"}},
				{ID: "1002", Name: "Atmos Cut", AudioTraits: []string{"atmos", "lossless", "spatial"}},
				{ID: "1003", Name: "Untagged Cut"},
			},
		},
	}
	q, start := a.pageQueue(page, 0, nil)
	if start != 0 || len(q) != 3 {
		t.Fatalf("pageQueue = len=%d start=%d", len(q), start)
	}
	if q[0].Atmos != listening.AtmosAbsent || q[1].Atmos != listening.AtmosAvailable || q[2].Atmos != listening.AtmosUnknown {
		t.Fatalf("pageQueue Atmos hints = [%v %v %v], want [Absent Available Unknown]", q[0].Atmos, q[1].Atmos, q[2].Atmos)
	}

	p.Begin(q, listening.Start{Index: 0})
	p.Update(listening.Status{
		ID: "1001", Index: 0, Playing: true, Codec: "alac",
		Signal: playerstate.Signal{BitDepth: 24, SampleRate: 48000, Quality: "lossless"},
	})
	p.expanded.Set(true)

	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.SetScale(2)
	tt.Advance(600 * time.Millisecond)
	tt.MoveTo(ui.Point{X: 640, Y: 400})
	tt.Advance(250 * time.Millisecond)

	baseL, okL := tt.Find(locales.PlayerLyrics())
	baseQ, okQ := tt.Find(locales.PlayerQueue())
	if !okL || !okQ {
		t.Fatalf("missing baseline Lyrics/Queue: okL=%v okQ=%v", okL, okQ)
	}

	// Switch to Atmos track and verify Lyrics & Queue never shift even 0.1px during the 220ms reveal.
	p.Update(listening.Status{
		ID: "1002", Index: 1, Playing: true, Codec: "alac",
		Signal: playerstate.Signal{BitDepth: 24, SampleRate: 48000, Quality: "lossless"},
	})
	for i := range 20 {
		tt.Frame()
		if rL, ok := tt.Find(locales.PlayerLyrics()); !ok || rL != baseL {
			t.Fatalf("reveal frame %d: Lyrics shifted %v -> %v", i, baseL, rL)
		}
		if rQ, ok := tt.Find(locales.PlayerQueue()); !ok || rQ != baseQ {
			t.Fatalf("reveal frame %d: Queue shifted %v -> %v", i, baseQ, rQ)
		}
	}
	if _, ok := tt.Find(locales.PlayerSpatial()); !ok {
		t.Fatal("expected Spatial button visible after reveal")
	}

	// Switch back to stereo-only track and verify Lyrics & Queue stay pixel-locked during collapse.
	p.Update(listening.Status{
		ID: "1001", Index: 0, Playing: true, Codec: "alac",
		Signal: playerstate.Signal{BitDepth: 24, SampleRate: 48000, Quality: "lossless"},
	})
	for i := range 20 {
		tt.Frame()
		if rL, ok := tt.Find(locales.PlayerLyrics()); !ok || rL != baseL {
			t.Fatalf("collapse frame %d: Lyrics shifted %v -> %v", i, baseL, rL)
		}
		if rQ, ok := tt.Find(locales.PlayerQueue()); !ok || rQ != baseQ {
			t.Fatalf("collapse frame %d: Queue shifted %v -> %v", i, baseQ, rQ)
		}
	}
	if _, ok := tt.Find(locales.PlayerSpatial()); ok {
		t.Fatal("expected Spatial button hidden after collapse")
	}
}

func TestPlayerSpatialNonEC3PromptGlassSeparationAndZeroShiftExit(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	synctest.Test(t, func(t *testing.T) {
		prefs := mode.DefaultSettings()
		prefs.Mode = mode.Standalone
		a, act := newTestApp(prefs)
		a.Act = applyingActions{fakeActions: act, app: a}
		a.PageMotion = true
		p := NewPlayback()
		a.Player = p
		p.Available.Set(true)

		gate := make(chan struct{})
		p.TrackStreams = func(ctx context.Context, _ listening.Track) ([]playerstate.TrackStream, error) {
			select {
			case <-gate:
				return []playerstate.TrackStream{
					{Slot: playerstate.SlotLossless, Codec: "alac", BitDepth: 24, SampleRate: 48000, Quality: "lossless"},
					{Slot: playerstate.SlotAtmosEC3, Codec: "ec3", SampleRate: 48000, BitRate: 768000, Quality: "atmos-ec3"},
				}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		p.Begin([]listening.Track{{
			ID:     "song-prompt-1",
			Title:  "Track",
			Artist: "Artist",
			Atmos:  listening.AtmosAvailable,
		}}, listening.Start{})
		p.Update(listening.Status{
			ID:      "song-prompt-1",
			Playing: true,
			Codec:   "alac",
			Signal:  playerstate.Signal{BitDepth: 24, SampleRate: 48000, Quality: "lossless"},
		})
		p.pane.Set(spatialPane)
		p.expanded.Set(true)

		tt := ui.NewTesterWith(a.View, 1280, 800, ui.TesterOptions{Dark: true})
		defer tt.Close()
		tt.SetScale(2)
		tt.Advance(450 * time.Millisecond)

		// 1. Loading state mounts the centered frosted glass pill (no switch card).
		pillRect, ok := tt.Find(locales.PlayerSpatialLoading())
		if !ok {
			t.Fatal("expected loading prompt text inside frosted glass pill")
		}
		if _, ok := tt.Find(locales.PlayerSpatialSwitchAction()); ok {
			t.Fatal("unexpected switch button while stream probe is still loading")
		}

		// 2. When EC-3 becomes active, the exiting pill must stay pixel-locked
		// (0px vertical jump despite the 16-channel ribbon mounting below) and
		// never morph into the manual switch card during fade-out.
		ctrl := &playerstate.SpatialControl{
			Scene: func() (spatial.SceneSnapshot, bool) {
				return sampleSpatialSnapshot(spatial.ObjectMix{}, spatial.Tuning{HeightScale: 1}, spatial.Orientation{}, spatial.BinauralOptions{Head: "D2", Dynamics: true}), true
			},
			Binaural: func() spatial.BinauralOptions { return spatial.BinauralOptions{Head: "D2", Dynamics: true} },
		}
		close(gate)
		p.Update(listening.Status{
			ID:      "song-prompt-1",
			Playing: true,
			Codec:   "ec3",
			Signal:  playerstate.Signal{SampleRate: 48000, Bitrate: 768000, Quality: playerstate.SlotAtmosEC3, SpatialLayout: "binaural"},
			Spatial: ctrl,
		})
		synctest.Wait()
		for i := range 12 {
			tt.Advance(16 * time.Millisecond)
			if _, ok := tt.Find(locales.PlayerSpatialSwitchAction()); ok {
				t.Fatalf("frame %d: manual switch button flashed during EC-3 exit fade", i)
			}
			if r, ok := tt.Find(locales.PlayerSpatialLoading()); ok && r != pillRect {
				t.Fatalf("frame %d: exiting prompt shifted %v -> %v", i, pillRect, r)
			}
		}

		// 3. After the 260ms exit finishes, the non-EC-3 prompt is completely unmounted.
		tt.Advance(250 * time.Millisecond)
		if _, ok := tt.Find(locales.PlayerSpatialLoading()); ok {
			t.Fatal("expected loading prompt unmounted after EC-3 transition settled")
		}
		if _, ok := tt.Find(locales.PlayerSpatialSwitchAction()); ok {
			t.Fatal("expected switch action absent once EC-3 is active")
		}

		// 4. Returning to a non-EC-3 stream with an Atmos rendition (and no auto-switch
		// handler) mounts the frosted glass switch card with the CTA button.
		p.Update(listening.Status{
			ID:      "song-prompt-1",
			Playing: true,
			Codec:   "alac",
			Signal:  playerstate.Signal{BitDepth: 24, SampleRate: 48000, Quality: "lossless"},
		})
		tt.Advance(350 * time.Millisecond)
		if _, ok := tt.Find(locales.PlayerSpatialSwitchPrompt()); !ok {
			t.Fatal("expected manual switch prompt text inside glass card")
		}
		if _, ok := tt.Find(locales.PlayerSpatialSwitchAction()); !ok {
			t.Fatal("expected manual switch CTA button inside glass card")
		}
	})
}

func TestSpatialChipRepaintOnHoverLeaveAndMixChange(t *testing.T) {
	t.Parallel()
	// Moving pointer from channel 2 to channel 5 must repaint both the old
	// hovered channel (to clear its highlight) and the new hovered channel.
	if !spatialChipNeedsRepaint(2, 5, 2, true, false, 0.20, 0.20) {
		t.Fatal("previous hovered chip must repaint on hover leave")
	}
	if !spatialChipNeedsRepaint(5, 5, 2, true, false, 0.20, 0.20) {
		t.Fatal("new hovered chip must repaint on hover enter")
	}
	if spatialChipNeedsRepaint(3, 5, 2, true, false, 0.20, 0.20) {
		t.Fatal("unrelated chip should not repaint on hover move without level change")
	}
	// Toggling mute/solo must repaint chips even when audio levels are unchanged
	// and even on the same frame as a hover transition.
	if !spatialChipNeedsRepaint(3, 5, 2, true, true, 0.20, 0.20) {
		t.Fatal("chip must repaint when mix state changes alongside hover change")
	}
	if !spatialChipNeedsRepaint(3, -1, -1, false, true, 0.20, 0.20) {
		t.Fatal("chip must repaint when mix state changes with steady level")
	}
	// Sub-threshold level noise with steady hover and mix should not repaint.
	if spatialChipNeedsRepaint(3, -1, -1, false, false, 0.21, 0.20) {
		t.Fatal("sub-threshold level jitter should not trigger chip repaint")
	}
	if !spatialChipNeedsRepaint(3, -1, -1, false, false, 0.23, 0.20) {
		t.Fatal("level delta >= 0.025 should repaint chip")
	}
}

func maxLumaNear(img *image.RGBA, fx, fy float32, radius int) (maxR, maxG, maxB uint8) {
	b := img.Bounds()
	cx := int(math.Round(float64(fx)))
	cy := int(math.Round(float64(fy)))
	for dy := -radius; dy <= radius; dy++ {
		for dx := -radius; dx <= radius; dx++ {
			x, y := cx+dx, cy+dy
			if x < b.Min.X || x >= b.Max.X || y < b.Min.Y || y >= b.Max.Y {
				continue
			}
			c := img.RGBAAt(x, y)
			if c.R > maxR {
				maxR = c.R
			}
			if c.G > maxG {
				maxG = c.G
			}
			if c.B > maxB {
				maxB = c.B
			}
		}
	}
	return maxR, maxG, maxB
}

func TestSpatialAnalyticDomeAndGimbalShaders(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	const w, h = 480, 320
	st := spatialui.NewSpatialStageState(nil)
	st.Focus.Set(0.70)
	st.LfeLevel = 0.65
	orient := spatial.Orientation{Yaw: 20, Pitch: 15, Roll: 10}
	listener := vec3{0, 0, 0}

	renderShader := func(camAz, camPitch, camDist float32, fpv bool, includeGimbal bool) (*image.RGBA, spatialCamera) {
		st.CamAz, st.CamPitch, st.CamDist = camAz, camPitch, camDist
		st.FirstPerson.Set(fpv)
		rect := ui.Rect{W: w, H: h}
		cam := buildSpatialCamera(rect, fpv, camAz, camPitch, camDist, st.FpvZoom, listener, orient)
		view := func() {
			ui.Box().Style(style.Width(w), style.Height(h)).Draw(func(p *ui.Painter, r ui.Rect) {
				p.Fill(r, style.Hex("#000000"), 0)
				st.PaintAcousticDomeShader(p, r, cam, listener, orient, fpv)
				if includeGimbal {
					sx, sy, depth, scale, ok := cam.Project(listener)
					if ok {
						_, _, up := spatialui.ListenerBasis(orient)
						st.PaintGimbalHalfShader(p, cam, listener, up, sx, sy, depth, scale, 0.40, true)
						st.PaintGimbalHalfShader(p, cam, listener, up, sx, sy, depth, scale, 0.40, false)
					}
				}
			})
		}
		tt := ui.NewTester(view, w, h)
		defer tt.Close()
		tt.Frame()
		return testImage(t, tt), cam
	}

	// 1. Default orbit view (camAz=0 tests dead edge-on Front-Back meridian x=0).
	img, cam := renderShader(0, 0.52, 9.3, false, true)

	// Every sample around the studio speaker floor circle must land within 1 px
	// of an illuminated ring pixel (zero polygon chord sagitta or gaps).
	for i := range 72 {
		a := float64(i)*2*math.Pi/72 + 0.017
		p := vec3{float32(math.Cos(a)) * spatialSpeakerRadius, float32(math.Sin(a)) * spatialSpeakerRadius, spatialFloorZ}
		sx, sy, _, _, ok := cam.Project(p)
		if !ok {
			continue
		}
		r, _, _ := maxLumaNear(img, sx, sy, 1)
		if r < 25 {
			t.Fatalf("floor speaker ring gap at angle %.1f° (%.1f, %.1f): maxR=%d", a*180/math.Pi, sx, sy, r)
		}
	}

	// Ear-level horizon ring must also be continuous around 360°.
	for i := range 60 {
		a := float64(i)*2*math.Pi/60 + 0.023
		p := vec3{float32(math.Cos(a)) * spatialSpeakerRadius, float32(math.Sin(a)) * spatialSpeakerRadius, 0}
		sx, sy, _, _, ok := cam.Project(p)
		if !ok {
			continue
		}
		r, _, _ := maxLumaNear(img, sx, sy, 1)
		if r < 14 {
			t.Fatalf("ear-level ring gap at angle %.1f° (%.1f, %.1f): maxR=%d", a*180/math.Pi, sx, sy, r)
		}
	}

	// Dead edge-on Front-Back meridian (x=0 at camAz=0) must remain visible at apex.
	if sx, sy, _, _, ok := cam.Project(vec3{0, 0, spatialSpeakerRadius}); ok {
		r, _, _ := maxLumaNear(img, sx, sy, 1)
		if r < 10 {
			t.Fatalf("edge-on front-back meridian missing at apex (%.1f, %.1f): maxR=%d", sx, sy, r)
		}
	}

	// Overhead ceiling ring must have both illuminated dashes and dark gaps.
	var ceilLit, ceilDark int
	for i := range 192 {
		a := float64(i) * 2 * math.Pi / 192
		p := vec3{float32(math.Cos(a)) * spatialCeilingRadius, float32(math.Sin(a)) * spatialCeilingRadius, spatialCeilingZ}
		sx, sy, _, _, ok := cam.Project(p)
		if !ok {
			continue
		}
		// Sample exact pixel center to distinguish dash vs gap.
		c := img.RGBAAt(int(math.Round(float64(sx))), int(math.Round(float64(sy))))
		if c.R >= 14 {
			ceilLit++
		} else if c.R <= 5 {
			ceilDark++
		}
	}
	if ceilLit < 20 || ceilDark < 20 {
		t.Fatalf("overhead dashed ring missing dash/gap contrast: lit=%d dark=%d", ceilLit, ceilDark)
	}

	// LFE gold floor ripple must produce warm champagne-gold pixels (R > B).
	lfeRad := float32(0.56 + st.LfeLevel*0.85)
	goldHits := 0
	for i := range 24 {
		a := float64(i) * 2 * math.Pi / 24
		p := vec3{float32(math.Cos(a)) * lfeRad, float32(math.Sin(a)) * lfeRad, spatialFloorZ + 0.01}
		sx, sy, _, _, ok := cam.Project(p)
		if !ok {
			continue
		}
		r, _, b := maxLumaNear(img, sx, sy, 1)
		if r > 40 && int(r)-int(b) >= 15 {
			goldHits++
		}
	}
	if goldHits < 20 {
		t.Fatalf("expected gold LFE ripple hits >= 20/24, got %d", goldHits)
	}

	// Listener gimbal ring (tilted 3D azimuth ring) must be continuous around 360°.
	right, fwd, _ := spatialui.ListenerBasis(orient)
	for i := range 36 {
		a := float64(i)*2*math.Pi/36 + 0.05
		p := listener.Add(right.Mul(float32(math.Cos(a)) * 0.40)).Add(fwd.Mul(float32(math.Sin(a)) * 0.40))
		sx, sy, _, _, ok := cam.Project(p)
		if !ok {
			continue
		}
		r, _, _ := maxLumaNear(img, sx, sy, 1)
		if r < 20 {
			t.Fatalf("gimbal ring gap at angle %.1f° (%.1f, %.1f): maxR=%d", a*180/math.Pi, sx, sy, r)
		}
	}

	// 2. Oblique zoomed view + camera crossing z=0 plane (ear-level edge-on).
	eyeZeroPitch := float32(math.Asin(0.36 / 6.0))
	imgEdge, camEdge := renderShader(0.55, eyeZeroPitch, 6.0, false, false)
	if sx, sy, _, _, ok := camEdge.Project(vec3{0, spatialSpeakerRadius, 0}); ok {
		r, _, _ := maxLumaNear(imgEdge, sx, sy, 1)
		if r < 14 {
			t.Fatalf("edge-on ear-level ring missing at Eye.z==0 (%.1f, %.1f): maxR=%d", sx, sy, r)
		}
	}
}

func TestSpatialInteractiveDragDoesNotDecimateRingsOrDropFocus(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	const w, h = 640, 400
	render := func(interactive bool, focus float64) *image.RGBA {
		st := spatialui.NewSpatialStageState(nil)
		st.Focus.Set(focus)
		st.LfeLevel = 0.60
		st.CamAz = 0.35
		st.CamPitch = 0.46
		st.CamDist = 7.2
		st.Yaw = 24
		st.Dragging = interactive
		st.Tour.Set(interactive)
		view := func() {
			ui.Box().Style(style.Width(w), style.Height(h)).Draw(func(p *ui.Painter, r ui.Rect) {
				p.Fill(r, style.Hex("#080c16"), 0)
				st.Paint(p, r)
			})
		}
		tt := ui.NewTester(view, w, h)
		defer tt.Close()
		tt.Frame()
		return testImage(t, tt)
	}

	idle := render(false, .75)
	if unfocused := render(false, 0); bytes.Equal(idle.Pix, unfocused.Pix) {
		t.Fatal("focus did not change the spatial stage before dragging")
	}
	active := render(true, .75)
	if !bytes.Equal(idle.Pix, active.Pix) {
		var diff int
		for i := 0; i < len(idle.Pix); i += 4 {
			if idle.Pix[i] != active.Pix[i] || idle.Pix[i+1] != active.Pix[i+1] || idle.Pix[i+2] != active.Pix[i+2] {
				diff++
			}
		}
		t.Fatalf("interactive drag/tour changed %d pixels vs idle (rings decimated or focus dropped)", diff)
	}
}

func TestSpatialInstancedSegmentsMatchGeometry(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	for _, scale := range []float32{1, 1.5} {
		t.Run(fmt.Sprintf("scale=%g", scale), func(t *testing.T) {
			st := spatialui.NewSpatialStageState(nil)
			const w, h = 160, 120
			tt := ui.NewTester(func() {
				ui.Box().Style(style.Width(w), style.Height(h)).Draw(func(p *ui.Painter, r ui.Rect) {
					p.Fill(r, style.Hex("#000000"), 0)
					// Diagonal, horizontal, and vertical wireframe segments in one batch.
					st.AppendInstancedSeg(p, 20.3, 20.7, 110.6, 85.4, 1.5, style.RGBA(240, 246, 255, 0.90))
					st.AppendInstancedSeg(p, 20.3, 95.2, 130.8, 95.2, 1.2, spatialui.SpatialGold.Alpha(0.85))
					st.AppendInstancedSeg(p, 135.5, 15.0, 135.5, 100.0, 1.0, style.RGBA(205, 218, 240, 0.70))
					st.FlushSegs(p)
				})
			}, w, h)
			defer tt.Close()
			tt.SetScale(scale)
			tt.Frame()
			img := testImage(t, tt)

			// Sample along the diagonal segment (in physical pixel coordinates).
			for i := range 10 {
				frac := float32(i) / 9.0
				x := (20.3 + (110.6-20.3)*frac) * scale
				y := (20.7 + (85.4-20.7)*frac) * scale
				r, _, _ := maxLumaNear(img, x, y, 1)
				if r < 140 {
					t.Fatalf("diagonal instanced segment gap at frac=%.2f (px %.1f,%.1f): maxR=%d", frac, x, y, r)
				}
			}
			// Sample gold horizontal segment and confirm warm gold hue (R > B).
			gx, gy := 75.0*scale, 95.2*scale
			r, _, b := maxLumaNear(img, gx, gy, 1)
			if r < 120 || int(r)-int(b) < 40 {
				t.Fatalf("gold horizontal instanced segment missing/wrong hue: R=%d B=%d", r, b)
			}
			// Sample vertical segment.
			vx, vy := 135.5*scale, 55.0*scale
			vr, _, _ := maxLumaNear(img, vx, vy, 1)
			if vr < 90 {
				t.Fatalf("vertical instanced segment missing at (%.1f,%.1f): maxR=%d", vx, vy, vr)
			}
			// Far outside all segments must remain pure black.
			if got := img.RGBAAt(int(10*scale), int(110*scale)).R; got != 0 {
				t.Fatalf("stray ink outside instanced segments: R=%d", got)
			}
		})
	}
}

func TestSpatialStageTopHaloUnclippedAndRearSpeakerDriverVisible(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// 1. High-elevation object near y = 64 DIP must NOT be razor-clipped at y = 64.
	st := spatialui.NewSpatialStageState(nil)
	st.CamDist = 7.1
	const w, h = 1280, 800
	rect := ui.Rect{W: w, H: h}
	cam := buildSpatialCamera(rect, false, st.CamAz, st.CamPitch, st.CamDist, st.FpvZoom, vec3{}, spatial.Orientation{})

	// Find a world coordinate that projects right below y = 64 DIP (e.g. y ≈ 74)
	// so its radial halo spans y = 30..118.
	targetPos := vec3{0.45 * spatialMixRadius, 0.95 * spatialMixRadius, 0.95 * spatialMixRadius}
	ox, oy, _, _, ok := cam.Project(targetPos)
	if !ok {
		t.Fatal("failed to project high-elevation object")
	}
	// Adjust Z slightly so oy sits right around y = 74 DIP (straddling the old y = 64 clip line).
	for range 20 {
		if oy >= 68 && oy <= 82 {
			break
		}
		if oy > 82 {
			targetPos.Z += 0.15
		} else {
			targetPos.Z -= 0.15
		}
		ox, oy, _, _, ok = cam.Project(targetPos)
		if !ok {
			t.Fatal("object left frustum during placement")
		}
	}

	snap := spatial.SceneSnapshot{
		Frame:      48000,
		SampleRate: 48000,
		Layout:     spatial.Binaural,
		Objects:    1,
		Dynamic:    1,
		LFE:        -1,
	}
	snap.Object[0] = spatial.SceneObject{
		Index: 0, Active: true, Audible: true,
		X: targetPos.X / spatialMixRadius, Y: targetPos.Y / spatialMixRadius, Z: targetPos.Z / spatialMixRadius,
		Gain: 1, RMS: 0.72, Peak: 0.92,
	}
	st.HasSnap = true
	st.LastSnap = snap
	st.Orbs[0] = spatialOrbAnim{Pos: targetPos, Level: 0.85, Initialized: true}

	tt := ui.NewTester(func() {
		ui.Box().Style(style.Width(w), style.Height(h)).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, style.Hex("#000000"), 0)
			st.Paint(p, r)
		})
	}, w, h)
	defer tt.Close()
	tt.Frame()
	img := testImage(t, tt)

	// Measure glow luma just above (y=60) and just below (y=66) the old y=64 clip line.
	ix := int(math.Round(float64(ox)))
	above := img.RGBAAt(ix, 60)
	below := img.RGBAAt(ix, 66)
	lumaAbove := max(above.R, max(above.G, above.B))
	lumaBelow := max(below.R, max(below.G, below.B))
	if lumaBelow < 18 {
		t.Fatalf("expected visible halo below y=64 at (%d,66) for orb at (%.1f,%.1f), got %+v", ix, ox, oy, below)
	}
	if lumaAbove < lumaBelow/2 {
		t.Fatalf("high-elevation halo clipped at y=64: above(y=60)=%+v below(y=66)=%+v (orb=%.1f,%.1f)", above, below, ox, oy)
	}

	// 2. Rear-facing transparent wireframe speakers (e.g., Lb where fwd.dot(toCam) < 0)
	// must still render their front baffle driver ring instead of hiding it.
	speakers := spatialui.SpatialSpeakersForLayout(spatial.Binaural)
	var lb spatialSpeakerSpec
	foundLb := false
	for _, sp := range speakers {
		if sp.Label == "Lb" {
			lb = sp
			foundLb = true
			break
		}
	}
	if !foundLb {
		t.Fatal("Lb speaker missing from Binaural layout")
	}
	_, fwd, _ := spatialui.SpeakerBasis(lb)
	toCam := cam.Eye.Sub(lb.Pos).Norm()
	if fwd.Dot(toCam) >= 0 {
		t.Fatalf("expected Lb to face away from default Orbit camera, dot=%.3f", fwd.Dot(toCam))
	}
	baffleCenter := lb.Pos.Add(fwd.Mul(0.16))
	wx, wy, _, wscale, wok := cam.Project(baffleCenter)
	if !wok {
		t.Fatal("failed to project Lb baffle center")
	}
	wr := spatialui.Clamp32(0.092*wscale, 3.5, 16)

	// Paint ONLY Lb on pure black and verify the driver ring border is visibly drawn at radius wr.
	ttSpk := ui.NewTester(func() {
		ui.Box().Style(style.Width(w), style.Height(h)).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, style.Hex("#000000"), 0)
			c := buildSpatialCamera(r, false, st.CamAz, st.CamPitch, st.CamDist, st.FpvZoom, vec3{}, spatial.Orientation{})
			st.PaintStudioSpeaker(p, c, lb, 0.8)
		})
	}, w, h)
	defer ttSpk.Close()
	ttSpk.Frame()
	spkImg := testImage(t, ttSpk)
	// Sample 8 points around the driver circle perimeter at distance wr from (wx, wy).
	litPts := 0
	for k := range 8 {
		ang := float64(k) * math.Pi / 4
		px := wx + float32(math.Cos(ang))*wr
		py := wy + float32(math.Sin(ang))*wr
		r, g, b := maxLumaNear(spkImg, px, py, 2)
		if max(r, max(g, b)) >= 65 {
			litPts++
		}
	}
	if litPts < 6 {
		t.Fatalf("rear-facing speaker Lb front driver aperture missing through wireframe: only %d/8 perimeter samples lit around (%.1f,%.1f) r=%.1f", litPts, wx, wy, wr)
	}
}
