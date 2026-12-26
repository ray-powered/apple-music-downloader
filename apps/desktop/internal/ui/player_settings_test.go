package ui

import (
	"context"
	"fmt"
	"image"
	"math"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SyngUp/amcore-hiro-go/player/spatial"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/playerstate"
	playerui "amdl/apps/desktop/internal/ui/player"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
)

func TestPlaybackSettingsPreserveConnectionDraftAndApplyToPlayer(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	prefs := mode.DefaultSettings()
	prefs.Mode = mode.Standalone
	a, act := newTestApp(prefs)
	a.Act = applyingActions{fakeActions: act, app: a}
	a.Screen = ScreenSettings
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p
	var live playerstate.AudioPreferences
	p.Configure = func(prefs playerstate.AudioPreferences) { live = prefs }
	var requests []string
	p.Inspect = func(action string) { requests = append(requests, action) }
	tt := stillTester(a.View, 1280, 920)
	defer tt.Close()
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Advance(300 * time.Millisecond)
	}
	if len(requests) != 0 {
		t.Fatalf("queried devices before opening playback settings: %v", requests)
	}
	click(locales.PlayerTitle())
	if len(requests) != 1 || requests[0] != "inspect" {
		t.Fatalf("expected one device and cache query on opening playback settings, got %v", requests)
	}
	a.set.Draft.RemoteURL = "http://pending.invalid"
	before, ok := tt.Find(locales.PlayerTransition())
	if !ok {
		t.Fatal("playback settings did not mount")
	}
	click(locales.PlayerStreamQuality())
	click(locales.PlayerLossless())
	click(locales.PlayerPolicy())
	click(locales.PlayerStrict())
	click(locales.PlayerSoundCheck())
	if live.ListeningHistory {
		t.Fatal("changing playback settings opted into history")
	}
	click(locales.PlayerHistory())
	if !live.ListeningHistory || !a.Settings.ListeningHistory || !a.set.Draft.ListeningHistory {
		t.Fatal("history opt-in did not reach the running player and settings draft")
	}
	click(locales.PlayerHistory())
	if live.ListeningHistory || a.Settings.ListeningHistory || a.set.Draft.ListeningHistory {
		t.Fatal("history opt-out did not take effect")
	}
	// The device arrives after opening. The menu must stay open, accept
	// the new route and refrain from inspecting again on each response.
	count := len(requests)
	click(locales.PlayerOutput())
	p.Details.Set(&playerstate.Details{Devices: []playerstate.Device{{ID: "out-1", Name: "Desk"}}, CacheBytes: 3000})
	tt.Frame()
	if len(requests) != count+1 || requests[count] != "inspect" {
		t.Fatalf("opening the output picker: %v", requests)
	}
	click("Desk")
	click(locales.PlayerOutput())
	if len(requests) != count+2 {
		t.Fatalf("reopening the output picker: %v", requests)
	}
	click(locales.PlayerSystemOutput())
	click(locales.PlayerOutput())
	click("Desk")
	click(locales.PlayerCache())
	click("2 GiB")
	// Choose a lyric size preset from the combo menu, then enter a custom
	// percentage and confirm out-of-range values show a hint without saving.
	comboBtn := comboPart(t, tt, ui.RolePopUpButton, locales.PlayerLyricSize())
	tt.ClickAt(comboBtn.Bounds.Center())
	tt.Advance(200 * time.Millisecond)
	click(locales.PlayerLyricSizeLarge())
	if a.Settings.LyricSize != mode.LyricSizeLarge {
		t.Fatalf("preset lyric size not applied: %q", a.Settings.LyricSize)
	}
	comboInput := comboPart(t, tt, ui.RoleComboBox, locales.PlayerLyricSize())
	tt.ClickAt(comboInput.Bounds.Center())
	tt.Frame()
	tt.Type("30")
	tt.Key(0, ui.KeyEnter)
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText(locales.PlayerLyricSizeHint()) || a.Settings.LyricSize != mode.LyricSizeLarge {
		t.Fatalf("invalid lyric size did not show hint or overwrote value: %q", a.Settings.LyricSize)
	}
	tt.Type("108")
	tt.Key(0, ui.KeyEnter)
	tt.Advance(200 * time.Millisecond)
	if tt.HasText(locales.PlayerLyricSizeHint()) {
		t.Fatal("valid custom lyric size did not clear hint")
	}
	if live.DeviceID != "out-1" || live.Stream.Level != "lossless" || live.Stream.Policy != "strict" || live.SoundCheck || live.CacheBytes() != 2<<30 {
		t.Fatalf("changes did not reach audio: %+v", live)
	}
	if act.applied == nil || act.applied.AudioPreferences != live || a.set.Draft.AudioPreferences != live || act.applied.LyricSize != "108" || a.set.Draft.LyricSize != "108" || act.applied.RemoteURL != "" || a.set.Draft.RemoteURL != "http://pending.invalid" {
		t.Fatalf("settings and pending edits diverged: saved=%+v draft=%+v", act.applied, a.set.Draft)
	}
	if after, _ := tt.Find(locales.PlayerTransition()); before != after {
		t.Fatalf("settings shifted: %v -> %v", before, after)
	}
}

func TestPlaybackQualityFollowsDecoderWithoutShiftingTimeline(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	p := NewPlayback()
	a.Player = p
	p.Begin([]listening.Track{{ID: "1", Title: "First"}, {ID: "2", Title: "Next"}}, listening.Start{})
	p.Expanded.Set(true)
	tt := stillTester(a.View, 820, 560)
	defer tt.Close()
	tt.Advance(time.Second)
	find := func(label string) ui.Rect {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing %q", label)
		}
		return r
	}
	bar := find(locales.PlayerSeek())
	st := listening.Status{ID: "1", Local: true, Codec: "alac", Duration: 4 * time.Minute, Position: 10 * time.Second,
		Signal: playerstate.Signal{BitDepth: 24, SampleRate: 96000, MixerRate: 48000, HardwareRate: 44100}}
	p.Update(st)
	tt.Frame()
	q := find("ALAC 24-bit · 96 kHz")
	left, right := find("0:10"), find("−3:50")
	if _, ok := tt.Find(locales.PlayerLocal()); ok || q.X < left.X+left.W || q.X+q.W > right.X || math.Abs(float64(q.Center().X-bar.Center().X)) > 1 {
		t.Fatalf("quality badge not alone and centered at minimum width: %v %v %v", left, q, right)
	}
	if err := tt.Click("ALAC 24-bit · 96 kHz"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if row := find(locales.PlayerLocal()); row.Y >= q.Y || find(locales.PlayerMoreCodecs()).Y <= row.Y || find(locales.PlayerSeek()) != bar {
		t.Fatalf("downloaded stream not in the popover above the timeline: %v", row)
	}
	st.ID, st.Index, st.Local, st.Codec = "2", 1, false, "aac"
	st.Signal = playerstate.Signal{Bitrate: 256000, SampleRate: 44100, Quality: "high", Fallback: "unavailable"}
	p.Update(st)
	tt.Frame()
	q2 := find("AAC 256 kbps")
	if _, ok := tt.Find(locales.PlayerLocal()); ok || find(locales.PlayerSeek()) != bar || find("0:10").X != left.X {
		t.Fatal("an online fallback retained the download mark or moved the controls")
	}
	if _, ok := tt.Find(locales.PlayerMoreCodecs()); ok {
		t.Fatal("old popover survived a song change")
	}
	if err := tt.Click("AAC 256 kbps"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	find(locales.PlayerHigh())
	if _, ok := tt.Find(locales.PlayerLocal()); ok {
		t.Fatal("stream presented as downloaded")
	}
	tt.ClickAt(q2.Center())
	tt.Frame()
	if _, ok := tt.Find(locales.PlayerHigh()); ok {
		t.Fatal("second click left the popover open")
	}
	st.Signal.Bitrate = 0
	p.Update(st)
	tt.Frame()
	if _, ok := tt.Find("AAC 256 kbps"); ok {
		t.Fatal("unknown bitrate retained a previous value")
	}
}

func TestPlaybackQualityPickerSwitchesStreamsAndCustomizesMoreCodecs(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	synctest.Test(t, testPlaybackQualityPicker)
}

func testPlaybackQualityPicker(t *testing.T) {
	prefs := mode.DefaultSettings()
	prefs.Mode = mode.Standalone
	a, act := newTestApp(prefs)
	a.Act = applyingActions{fakeActions: act, app: a}
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.TrackStreams = func(_ context.Context, _ listening.Track) ([]playerstate.TrackStream, error) {
		return []playerstate.TrackStream{
			{Slot: playerstate.SlotLocal, LocalIndex: 0, Codec: "flac", BitDepth: 24, SampleRate: 96000, Quality: "local"},
			{Slot: playerstate.SlotHiRes, Codec: "alac", BitDepth: 24, SampleRate: 96000, Quality: "hires"},
			{Slot: playerstate.SlotLossless, Codec: "alac", BitDepth: 24, SampleRate: 48000, Quality: "lossless"},
			{Slot: playerstate.SlotAtmosEC3, Codec: "ec3", SampleRate: 48000, BitRate: 768000, Quality: "atmos-ec3"},
			{Slot: playerstate.SlotAtmosBinaural, Codec: "aac", BitRate: 256000, Quality: "atmos-binaural"},
			{Slot: playerstate.SlotHigh, Codec: "aac", BitRate: 256000, Quality: "high"},
			{Slot: playerstate.SlotEfficient, Codec: "aac", BitRate: 64000, Quality: "efficient"},
		}, nil
	}
	var switched []playerstate.StreamSwitch
	p.SwitchStream = func(sw playerstate.StreamSwitch) { switched = append(switched, sw) }
	p.Begin([]listening.Track{{ID: "1", Title: "Song"}, {ID: "2", Title: "Old Song"}}, listening.Start{})
	p.Update(listening.Status{ID: "1", Playing: true, Local: true, Codec: "flac", Position: time.Minute, Signal: playerstate.Signal{BitDepth: 24, SampleRate: 96000, Quality: "local"}})
	p.Send = func(command string, _ float64) { t.Fatalf("unexpected transport command %s", command) }
	p.Expanded.Set(true)
	tt := stillTester(a.View, 1280, 840)
	defer tt.Close()
	tt.Advance(time.Second)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	const quality = "FLAC 24-bit · 96 kHz"
	click(quality)
	// Advancing the animation clock does not schedule the stream query on Wasm.
	synctest.Wait()
	tt.Frame()
	// Default outer menu includes Local, Lossless, Atmos Spatial (EC-3), High;
	// online Hi-Res matches the downloaded 24/96 FLAC so it starts tucked in
	// "More codecs" alongside Data Saver and stereo AAC Atmos mixes.
	if _, ok := tt.Find(locales.PlayerHiRes()); ok {
		t.Fatal("downloaded-matching Hi-Res should start tucked inside More codecs")
	}
	if _, ok := tt.Find(locales.PlayerLossless()); !ok {
		t.Fatal("missing Lossless in outer menu")
	}
	if _, ok := tt.Find(locales.PlayerAtmosSpatial()); !ok {
		t.Fatal("missing Atmos Spatial in outer menu")
	}
	if _, ok := tt.Find(locales.PlayerEfficient()); ok {
		t.Fatal("Data Saver should start tucked inside More codecs")
	}
	// Clicking an available stream switches immediately and dismisses the popover.
	click(locales.PlayerAtmosSpatial())
	if len(switched) != 1 || switched[0].Slot != playerstate.SlotAtmosEC3 {
		t.Fatalf("switched = %+v, want atmos-ec3", switched)
	}
	if _, ok := tt.Find(locales.PlayerMoreCodecs()); ok {
		t.Fatal("selecting a quality should dismiss the quality popover")
	}
	// Re-open the popover; Escape dismisses only the quality popover, keeping Now Playing expanded.
	click(quality)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if _, ok := tt.Find(locales.PlayerMoreCodecs()); ok || !p.Expanded.Peek() {
		t.Fatal("escape should only dismiss quality popover")
	}
	// Open "More codecs": Hi-Res sits under "In More" on this downloaded track.
	click(quality)
	click(locales.PlayerMoreCodecs())
	head, ok := tt.Find(locales.PlayerHiddenInMore())
	if !ok {
		t.Fatal("missing In More heading")
	}
	if hiResRow, ok := tt.Find(locales.PlayerHiRes()); !ok || hiResRow.Y <= head.Y {
		t.Fatalf("Hi-Res should sit below In More heading (%v): %v", head, hiResRow)
	}
	// Promote Hi-Res for this track, then move it back without deleting it globally.
	click(locales.PlayerPinToMenu(locales.PlayerHiRes()))
	tt.Advance(400 * time.Millisecond)
	click(locales.PlayerMoreCodecs())
	if _, ok := tt.Find(locales.PlayerHiRes()); !ok {
		t.Fatal("promoted Hi-Res missing from outer menu")
	}
	click(locales.PlayerMoreCodecs())
	click(locales.PlayerMoveToMore(locales.PlayerHiRes()))
	tt.Advance(400 * time.Millisecond)
	if !slices.Contains(playerstate.NormalizeQualityMenu(a.Settings.QualityMenu), playerstate.SlotHiRes) {
		t.Fatalf("unpinning revealed downloaded slot erased global Hi-Res default: %q", a.Settings.QualityMenu)
	}
	// Promote Data Saver into the outer menu.
	click(locales.PlayerPinToMenu(locales.PlayerEfficient()))
	tt.Advance(400 * time.Millisecond)
	if got := playerstate.NormalizeQualityMenu(a.Settings.QualityMenu); !slices.Contains(got, playerstate.SlotEfficient) || !slices.Contains(got, playerstate.SlotHiRes) {
		t.Fatalf("QualityMenu did not persist Data Saver while preserving Hi-Res: %v", got)
	}
	// Return to outer menu and verify Data Saver is now shown directly.
	click(locales.PlayerMoreCodecs())
	if _, ok := tt.Find(locales.PlayerEfficient()); !ok {
		t.Fatal("promoted Data Saver missing from outer menu")
	}

	// Verify keyboard reorder (Alt+Up) persists new order while preserving
	// downloaded-hidden Hi-Res, and fallback keeps the currently playing stream
	// visible even when all pinned slots are absent (or tucked into More).
	click(locales.PlayerMoreCodecs())
	if err := tt.Focus(locales.PlayerEfficient()); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Alt, ui.KeyUp)
	tt.Frame()
	if got := playerstate.NormalizeQualityMenu(a.Settings.QualityMenu); slices.Index(got, playerstate.SlotEfficient) != slices.Index(got, playerstate.SlotHigh)-1 || !slices.Contains(got, playerstate.SlotHiRes) {
		t.Fatalf("Alt+Up did not move Data Saver before High while preserving Hi-Res: %v", got)
	}
	// Playing the online stream that matches the download keeps it visible.
	p.Update(listening.Status{ID: "1", Playing: true, Local: false, Codec: "alac", Signal: playerstate.Signal{BitDepth: 24, SampleRate: 96000, Quality: "hires"}})
	tt.Frame()
	click(locales.PlayerMoreCodecs())
	if _, ok := tt.Find(locales.PlayerHiRes()); !ok {
		t.Fatal("outer menu omitted currently playing downloaded-matching stream")
	}
	// Pin only Hi-Res + Atmos, then switch to an AAC-only track: outer menu
	// must still show the active High Quality stream as fallback.
	a.saveQualityMenu([]string{playerstate.SlotHiRes, playerstate.SlotAtmosBinaural})
	p.TrackStreams = func(_ context.Context, _ listening.Track) ([]playerstate.TrackStream, error) {
		return []playerstate.TrackStream{
			{Slot: playerstate.SlotHigh, Codec: "aac", BitRate: 256000, Quality: "high"},
			{Slot: playerstate.SlotEfficient, Codec: "aac", BitRate: 64000, Quality: "efficient"},
		}, nil
	}
	p.Update(listening.Status{ID: "2", Index: 1, Playing: true, Codec: "aac", Signal: playerstate.Signal{Bitrate: 256000, Quality: "high"}})
	tt.Frame()
	click("AAC 256 kbps")
	synctest.Wait()
	tt.Frame()
	if _, ok := tt.Find(locales.PlayerHigh()); !ok {
		t.Fatal("outer menu omitted currently playing stream when song lacks all pinned slots")
	}
}

func TestPlaybackQualityPopoverStaysAnchoredOnPress(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	p := NewPlayback()
	a.Player = p
	p.Begin([]listening.Track{{ID: "1", Title: "Song"}}, listening.Start{})
	p.Update(listening.Status{ID: "1", Playing: true, Local: true, Codec: "alac", Signal: playerstate.Signal{BitDepth: 24, SampleRate: 48000}})
	p.Expanded.Set(true)
	tt := ui.NewTester(a.View, 820, 560)
	defer tt.Close()
	tt.SetScale(2)
	tt.Advance(time.Second)
	const badge = "ALAC 24-bit · 48 kHz"
	b, ok := tt.Find(badge)
	if !ok {
		t.Fatal("missing quality badge")
	}
	if err := tt.Click(badge); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	row, ok := tt.Find(locales.PlayerLocal())
	if !ok {
		t.Fatal("missing quality popover content")
	}
	baseY := row.Y
	// Press and hold the trigger while deckTouch animates; the popover above
	// must stay at the exact same Y coordinate.
	tt.Press(b.Center(), 0)
	for range 4 {
		tt.Advance(45 * time.Millisecond)
		if got, ok := tt.Find(locales.PlayerLocal()); !ok || got.Y != baseY {
			t.Fatalf("popover shifted vertically while trigger pressed: %v -> %v", baseY, got.Y)
		}
	}
	// Releasing on the trigger toggles the popover closed.
	tt.Release(b.Center())
	tt.Advance(250 * time.Millisecond)
	if _, ok := tt.Find(locales.PlayerLocal()); ok {
		t.Fatal("popover should close after clicking trigger again")
	}
	// Reopening from closed: popover stays pinned while the badge springs back from 0.97 to 1.0.
	tt.Press(b.Center(), 0)
	tt.Advance(80 * time.Millisecond)
	tt.Release(b.Center())
	tt.Frame()
	openRow, ok := tt.Find(locales.PlayerLocal())
	if !ok {
		t.Fatal("popover did not reopen")
	}
	for range 4 {
		tt.Advance(45 * time.Millisecond)
		if got, ok := tt.Find(locales.PlayerLocal()); !ok || got.Y != openRow.Y {
			t.Fatalf("popover shifted vertically while reopening: %v -> %v", openRow.Y, got.Y)
		}
	}
}

func TestBrowserQualityMenuOnlyOffersStreams(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.BrowserConsole = true
	a.Player = NewPlayback()
	tt := stillTester(func() { a.qualityMoreEditor(func() {}) }, 360, 400)
	defer tt.Close()
	tt.Frame()
	if _, ok := tt.Find(locales.PlayerLocal()); ok {
		t.Error("downloaded files appeared in the browser codec editor")
	}
	if err := tt.Click(locales.PlayerMoveToMore(locales.PlayerHiRes())); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	saved := playerstate.NormalizeQualityMenu(a.Player.QualityMenu.Peek())
	if saved[0] != playerstate.SlotLossless || slices.Contains(saved, playerstate.SlotLocal) {
		t.Fatalf("unexpected browser pins after unpinning Hi-Res: %v", saved)
	}
	on, off := a.savedQualityMenuLists()
	on, off = a.placeQualityCodec(on, off, playerstate.SlotHiRes, qOrderRow/2)
	if on[0] != playerstate.SlotHiRes || slices.Contains(off, playerstate.SlotLocal) {
		t.Fatalf("dragging Hi-Res back left a local drop target: %v / %v", on, off)
	}
	// Older browser preferences could pin just the local slot.
	a.Player.QualityMenu.Set(playerstate.SlotLocal)
	on, off = a.savedQualityMenuLists()
	if len(on) == 0 || on[0] != playerstate.SlotHiRes || slices.Contains(off, playerstate.SlotLocal) {
		t.Fatalf("local-only preferences did not recover streaming defaults: %v / %v", on, off)
	}
}

func TestPlaybackControlsStaySteadyUntilNextQualityArrives(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	p := NewPlayback()
	a.Player = p
	q := []listening.Track{{ID: "1"}, {ID: "2"}, {ID: "3"}}
	p.Begin(q, listening.Start{})
	p.Expanded.Set(true)
	tt := stillTester(a.View, 1120, 720)
	defer tt.Close()
	tt.SetScale(1)
	signal := playerstate.Signal{BitDepth: 24, SampleRate: 48000}
	p.Update(listening.Status{ID: "1", Playing: true, Codec: "alac", Signal: signal})
	tt.Advance(time.Second)
	const quality = "ALAC 24-bit · 48 kHz"
	badge, ok := tt.Find(quality)
	pause, found := tt.Find(locales.PlayerPause())
	if !ok || !found {
		t.Fatal("missing initial playback controls")
	}
	before := captureFrameForPixelCheck(t, tt)
	for _, st := range []listening.Status{
		{ID: "2", Index: 1, Loading: true},
		{ID: "2", Index: 1, Playing: true},
		{ID: "2", Index: 1, Playing: true, Codec: "alac", Signal: signal},
		{ID: "3", Index: 2, Loading: true},
	} {
		p.Update(st)
		tt.Frame()
		if _, ok := playerui.CurrentStatusStream(p.State.Peek()); st.Codec == "" && ok {
			t.Fatal("previous stream leaked into the new song's quality menu")
		}
		if got, ok := tt.Find(quality); !ok || got != badge {
			t.Fatalf("quality badge moved or disappeared during transition to song %s", st.ID)
		}
		if got, ok := tt.Find(locales.PlayerPause()); !ok || got != pause {
			t.Fatalf("pause control moved or disappeared during transition to song %s", st.ID)
		}
		t.Run("controls-pixels", func(t *testing.T) {
			skipHeadlessPixelProbe(t)
			frame := testImage(t, tt)
			if n := regionDiffPixels(t, before, frame, pause); n != 0 {
				t.Errorf("pending playback changed %d pause button pixels", n)
			}
			if n := regionDiffPixels(t, before, frame, badge); n != 0 {
				t.Errorf("pending playback changed %d quality badge pixels", n)
			}
		})
	}
	p.Update(listening.Status{ID: "3", Index: 2, Playing: true, Codec: "aac", Signal: playerstate.Signal{Bitrate: 256000}})
	tt.Frame()
	if _, ok := tt.Find("AAC 256 kbps"); !ok {
		t.Fatal("new stream did not replace the previous quality")
	}
	p.Clear()
	p.Begin(q, listening.Start{})
	p.Expanded.Set(true)
	tt.Frame()
	if _, ok := tt.Find("AAC 256 kbps"); ok {
		t.Fatal("previous session's quality survived stop")
	}
	p.Update(listening.Status{ID: "1", Playing: true, Codec: "alac", Signal: signal})
	p.Update(listening.Status{ID: "2", Index: 1, Failure: "quality"})
	tt.Frame()
	if _, ok := tt.Find(locales.PlayerAudioQuality()); !ok {
		t.Fatal("previous quality hid the recovery menu")
	}
}

func TestNowPlayingLyricChoiceFollowsSongWithoutSeeking(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, act := newTestApp(remoteSettings())
	a.Act = applyingActions{fakeActions: act, app: a}
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Begin([]listening.Track{{ID: "1", Title: "Song"}}, listening.Start{})
	p.Update(listening.Status{ID: "1", Playing: true, Position: time.Second, Duration: time.Minute})
	p.Lines.Set([]listening.Line{{Text: "空", Pronunciation: "sora", Translation: "Sky", At: time.Second}, {Text: "星", At: 8 * time.Second}})
	p.Send = func(command string, _ float64) { t.Fatalf("changed transport: %s", command) }
	tt := stillTester(a.View, 1280, 768)
	defer tt.Close()
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	click(locales.PlayerNow())
	btn, ok := tt.Find(locales.PlayerLyricDetail())
	if !ok {
		t.Fatal("missing lyric options")
	}
	base, _ := tt.Find("空")
	for _, ch := range []settingsChoice{{Value: "pronunciation", Label: locales.PlayerPronunciation()}, {Value: "translation", Label: locales.PlayerTranslation()}, {Value: "", Label: locales.PlayerOff()}} {
		tt.MoveTo(btn.Center())
		click(locales.PlayerLyricDetail())
		tt.Advance(4 * time.Second)
		click(ch.Label)
		r, ok := tt.Find("空")
		if !ok || r.Y != base.Y || (r.H > base.H) != (ch.Value != "") || a.Settings.LyricDetail != ch.Value {
			t.Fatalf("detail=%q, settings=%q earlier=%v now=%v", ch.Value, a.Settings.LyricDetail, base, r)
		}
	}
	// A missing or identical subtitle has no visible effect. A later
	// song's available choices must refresh even with the menu open.
	tt.MoveTo(btn.Center())
	click(locales.PlayerLyricDetail())
	p.Lines.Set([]listening.Line{{Text: "空", Pronunciation: "sora", Translation: "空", At: time.Second}})
	tt.Frame()
	if tr, ok := tt.AccessNamed(locales.PlayerTranslation()); !ok || !tr.Disabled {
		t.Fatal("an unavailable translation was selectable")
	}
	click(locales.PlayerPronunciation())
	p.Lines.Set([]listening.Line{{Text: "The sky", Translation: "天空", At: time.Second}})
	tt.Frame()
	click(locales.PlayerLyricDetail())
	if pr, ok := tt.AccessNamed(locales.PlayerPronunciation()); !ok || !pr.Disabled || a.Settings.LyricDetail != "pronunciation" {
		t.Fatal("song availability should not overwrite the saved choice")
	}
	click(locales.PlayerTranslation())
	tt.MoveTo(btn.Center())
	click(locales.PlayerQueue())
	if tt.Click(locales.PlayerLyricDetail()) == nil {
		t.Fatal("lyric menu active over queue")
	}
}

func TestPlaybackQualityFadesContentWithGlass(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.PageMotion = true
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Begin([]listening.Track{{ID: "1", Title: "Song"}}, listening.Start{})
	p.Update(listening.Status{ID: "1", Codec: "alac", Local: true})
	p.Expanded.Set(true)
	tt := ui.NewTester(a.View, 820, 560)
	defer tt.Close()
	tt.Advance(time.Second)
	if err := tt.Click("ALAC"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(45 * time.Millisecond)
	r, ok := tt.Find(locales.PlayerMoreCodecs())
	if !ok {
		t.Fatal("missing quality menu action")
	}
	// Measure the dark popover card against the lighter ambient backdrop
	// outside it: opacity should rise smoothly on open and stay visible as
	// dismissal begins.
	openingFrame := captureFrameForPixelCheck(t, tt)
	tt.Advance(time.Second)
	openFrame := captureFrameForPixelCheck(t, tt)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	closingFrame := captureFrameForPixelCheck(t, tt)
	tt.Advance(time.Second)
	if tt.HasText(locales.PlayerMoreCodecs()) || !p.Expanded.Peek() {
		t.Fatal("Escape should close just the quality menu")
	}
	t.Run("fade-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		contrast := func(img *image.RGBA) int {
			inX, inY := int(r.X+12), int(r.Center().Y)
			outX := max(4, int(r.X)-28)
			in, out := img.RGBAAt(inX, inY), img.RGBAAt(outX, inY)
			return absInt(int(in.R)-int(out.R)) + absInt(int(in.G)-int(out.G)) + absInt(int(in.B)-int(out.B))
		}
		opening, before, during := contrast(openingFrame), contrast(openFrame), contrast(closingFrame)
		if opening <= 0 || opening >= before {
			t.Fatalf("popover appeared without fading: contrast %d -> %d", opening, before)
		}
		if during < before/2 {
			t.Fatalf("popover disappeared immediately on escape: contrast %d -> %d", before, during)
		}
	})
}

func TestBrowserPlaybackSettingsHideDesktopCacheAndUnsupportedOutput(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	prefs := remoteSettings()
	a, act := newTestApp(prefs)
	a.BrowserConsole = true
	a.Screen = ScreenSettings
	p := NewPlayback()
	p.HideOutputDevice = true
	p.HideCache = true
	var live playerstate.AudioPreferences
	p.Configure = func(prefs playerstate.AudioPreferences) { live = prefs }
	p.RemoteSource.Set(true)
	p.Available.Set(true)
	a.Player = p
	tt := stillTester(a.View, 1280, 920)
	defer tt.Close()
	tt.Frame()
	if err := tt.Click(locales.PlayerTitle()); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	if _, ok := tt.Find(locales.PlayerStreamQuality()); !ok {
		t.Fatal("browser playback settings missing stream quality")
	}
	if _, ok := tt.Find(locales.PlayerTransition()); !ok {
		t.Fatal("browser playback settings missing track transitions")
	}
	if _, ok := tt.Find(locales.PlayerLyricSize()); !ok {
		t.Fatal("browser playback settings missing lyric text size")
	}
	if _, ok := tt.Find(locales.PlayerOutput()); ok {
		t.Fatal("browser playback settings must hide output picker when setSinkId is unsupported")
	}
	if _, ok := tt.Find(locales.PlayerCache()); ok {
		t.Fatal("browser playback settings must hide the desktop disk cache")
	}
	if err := tt.Click(locales.PlayerHistory()); err != nil {
		t.Fatal(err)
	}
	if act.applied == nil || live.ListeningHistory == prefs.ListeningHistory || act.applied.AudioPreferences != live {
		t.Fatalf("browser history change did not reach playback and settings: live=%+v saved=%+v", live, act.applied)
	}
}

func TestFLACLosslessQualityBadge(t *testing.T) {
	t.Parallel()
	if got := playerui.QualityTitle(qualityKey{Codec: "flac", Depth: 24, Rate: 96000}, "local"); got != locales.PlayerHiRes() {
		t.Fatalf("24/96 FLAC title = %q, want %q", got, locales.PlayerHiRes())
	}
	if got := playerui.QualityTitle(qualityKey{Codec: "flac", Depth: 16, Rate: 44100}, "local"); got != locales.PlayerLossless() {
		t.Fatalf("16/44.1 FLAC title = %q, want %q", got, locales.PlayerLossless())
	}
	label, gold := uikit.QualitySpec("flac", 24, 96000, 0)
	if label != "FLAC 24-bit · 96 kHz" || !gold {
		t.Fatalf("qualitySpec(flac 24/96) = (%q, %v)", label, gold)
	}
}

func TestPlaybackQualityThreeLocalCopiesSpinnerIsolated(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	synctest.Test(t, func(t *testing.T) {
		prefs := mode.DefaultSettings()
		prefs.Mode = mode.Standalone
		a, act := newTestApp(prefs)
		a.Act = applyingActions{fakeActions: act, app: a}
		p := NewPlayback()
		p.Available.Set(true)
		a.Player = p
		copies := []playerstate.TrackStream{
			{Slot: playerstate.SlotLocal, LocalIndex: 0, Codec: "flac", BitDepth: 24, SampleRate: 96000, Quality: "local"},
			{Slot: playerstate.SlotLocal, LocalIndex: 1, Codec: "alac", BitDepth: 16, SampleRate: 44100, Quality: "local"},
			{Slot: playerstate.SlotLocal, LocalIndex: 2, Codec: "aac", BitRate: 256000, Quality: "local"},
		}
		p.TrackStreams = func(context.Context, listening.Track) ([]playerstate.TrackStream, error) { return copies, nil }
		p.SwitchStream = func(sw playerstate.StreamSwitch) { p.SwitchingStream.Set(sw) }
		p.Begin([]listening.Track{{ID: "1", Title: "Song"}}, listening.Start{})
		p.Update(listening.Status{ID: "1", Playing: true, Local: true, Codec: "flac", Signal: playerstate.Signal{LocalIndex: 0, BitDepth: 24, SampleRate: 96000, Quality: "local"}})
		p.Expanded.Set(true)

		tt := stillTester(a.View, 1280, 840)
		defer tt.Close()
		tt.Advance(time.Second)
		if err := tt.Click("FLAC 24-bit · 96 kHz"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		tt.Frame()
		row2, ok := tt.Find("AAC 256 kbps")
		if !ok {
			t.Fatalf("missing local copy #2 row; texts=%v", tt.Texts())
		}
		tt.ClickAt(row2.Center())
		tt.Frame()
		if p.SwitchingStream.Peek() != (playerstate.StreamSwitch{Slot: playerstate.SlotLocal, LocalIndex: 2}) {
			t.Fatalf("switching = %+v, want (local, 2)", p.SwitchingStream.Peek())
		}
		for i, cp := range copies {
			got := playerui.IsStreamRowSwitching(p.SwitchingStream.Peek(), cp, i == 0)
			if want := i == 2; got != want {
				t.Errorf("local copy #%d isStreamRowSwitching = %v, want %v", i, got, want)
			}
		}
		p.ClearSwitchingStream()
		tt.Frame()
		if p.SwitchingStream.Peek() != (playerstate.StreamSwitch{}) {
			t.Fatalf("ClearSwitchingStream left %+v", p.SwitchingStream.Peek())
		}
	})
}

func TestPlayerReactiveDiagnosticsAcrossLifecycle(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	synctest.Test(t, func(t *testing.T) {
		// 1. Warm mount with lyrics + async TrackStreams opened BEFORE resolve,
		// quality switch, track change, disconnect, and stereo->Atmos auto-switch.
		prefs := mode.DefaultSettings()
		prefs.Mode = mode.Standalone
		a, act := newTestApp(prefs)
		a.Act = applyingActions{fakeActions: act, app: a}
		p := NewPlayback()
		p.Available.Set(true)
		a.Player = p

		gate := make(chan struct{})
		var switched []playerstate.StreamSwitch
		p.SwitchStream = func(sw playerstate.StreamSwitch) {
			switched = append(switched, sw)
			p.SwitchingStream.Set(sw)
		}
		p.TrackStreams = func(ctx context.Context, tr listening.Track) ([]playerstate.TrackStream, error) {
			switch tr.ID {
			case "tr-1":
				select {
				case <-gate:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				return []playerstate.TrackStream{
					{Slot: playerstate.SlotLocal, LocalIndex: 0, Codec: "flac", BitDepth: 24, SampleRate: 96000, Quality: "local"},
					{Slot: playerstate.SlotLossless, Codec: "alac", BitDepth: 16, SampleRate: 44100, Quality: "lossless"},
					{Slot: playerstate.SlotAtmosEC3, Codec: "ec3", SampleRate: 48000, BitRate: 768000, Quality: "atmos-ec3"},
					{Slot: playerstate.SlotHigh, Codec: "aac", BitRate: 256000, Quality: "high"},
				}, nil
			case "tr-2":
				return []playerstate.TrackStream{
					{Slot: playerstate.SlotHigh, Codec: "aac", BitRate: 256000, Quality: "high"},
					{Slot: playerstate.SlotEfficient, Codec: "aac", BitRate: 64000, Quality: "efficient"},
				}, nil
			default:
				return nil, context.Canceled
			}
		}
		tracks := []listening.Track{
			{ID: "tr-1", Title: "Song One", Artist: "Band", Duration: 3 * time.Minute},
			{ID: "tr-2", Title: "Song Two", Artist: "Band", Duration: 3 * time.Minute, Atmos: listening.AtmosAbsent},
			{ID: "tr-3", Title: "Song Three", Artist: "Band", Duration: 3 * time.Minute},
		}
		lines := make([]listening.Line, 20)
		for i := range lines {
			lines[i] = listening.Line{Text: fmt.Sprintf("Lyric %02d", i+1), Translation: fmt.Sprintf("Trans %02d", i+1), At: time.Duration(i*5) * time.Second}
		}
		p.Begin(tracks, listening.Start{Volume: 0.7})
		p.Update(listening.Status{
			ID: "tr-1", Index: 0, Playing: true, Local: true, Codec: "flac",
			Position: 2 * time.Second, Duration: 3 * time.Minute, Volume: 0.7,
			Signal: playerstate.Signal{LocalIndex: 0, BitDepth: 24, SampleRate: 96000, Quality: "local"},
		})
		p.Lines.Set(lines)
		p.Expanded.Set(true)

		tt := stillTester(a.View, 1280, 840)
		defer tt.Close()
		for range 8 {
			tt.Frame()
		}
		if !tt.HasText("Lyric 01") {
			t.Fatal("initial lyrics missing after warm mount")
		}
		// Open quality popover while async TrackStreams is still pending, then deliver streams.
		if err := tt.Click("FLAC 24-bit · 96 kHz"); err != nil {
			t.Fatalf("open quality popover: %v", err)
		}
		tt.Frame()
		close(gate)
		synctest.Wait()
		tt.Frame()
		if _, ok := tt.Find(locales.PlayerLossless()); !ok {
			t.Fatalf("open quality popover missed async Lossless stream; texts=%v", tt.Texts())
		}
		if _, ok := tt.Find(locales.PlayerAtmosSpatial()); !ok {
			t.Fatalf("open quality popover missed async Atmos stream; texts=%v", tt.Texts())
		}
		// Switch quality from the open popover and deliver updated status.
		if err := tt.Click(locales.PlayerLossless()); err != nil {
			t.Fatalf("click Lossless: %v", err)
		}
		tt.Frame()
		if len(switched) != 1 || switched[0].Slot != playerstate.SlotLossless {
			t.Fatalf("switched = %+v, want lossless", switched)
		}
		if _, ok := tt.Find(locales.PlayerMoreCodecs()); ok {
			t.Fatal("selecting Lossless should dismiss the quality popover")
		}
		p.ClearSwitchingStream()
		p.Update(listening.Status{
			ID: "tr-1", Index: 0, Playing: true, Codec: "alac",
			Position: 6 * time.Second, Duration: 3 * time.Minute, Volume: 0.7,
			Signal: playerstate.Signal{BitDepth: 16, SampleRate: 44100, Quality: "lossless"},
		})
		tt.Frame()
		// Enter Spatial Stage on stereo track with Atmos EC-3 available -> auto-switch without OwnedWrites.
		tt.MoveTo(ui.Point{X: 640, Y: 420})
		tt.Advance(250 * time.Millisecond)
		if err := tt.Click(locales.PlayerSpatial()); err != nil {
			t.Fatalf("open spatial for auto-switch: %v", err)
		}
		tt.Frame()
		if len(switched) < 2 || switched[len(switched)-1].Slot != playerstate.SlotAtmosEC3 {
			t.Fatalf("spatial auto-switch did not fire: %+v", switched)
		}
		p.ClearSwitchingStream()
		// Track change to AtmosAbsent stereo track auto-exits spatial and refreshes streams.
		p.Update(listening.Status{
			ID: "tr-2", Index: 1, Playing: true, Codec: "aac",
			Position: time.Second, Duration: 3 * time.Minute, Volume: 0.7,
			Signal: playerstate.Signal{Bitrate: 256000, Quality: "high"},
		})
		synctest.Wait()
		tt.Frame()
		if p.Pane.Peek() == spatialPane {
			t.Fatal("AtmosAbsent track stayed on spatial pane")
		}
		if err := tt.Click("AAC 256 kbps"); err != nil {
			t.Fatalf("open track 2 quality popover: %v", err)
		}
		synctest.Wait()
		tt.Frame()
		if _, ok := tt.Find(locales.PlayerHigh()); !ok {
			t.Fatalf("track 2 quality menu missing High; texts=%v", tt.Texts())
		}
		// Disconnect (TrackStreams == nil) on track 3: no OwnedWrites or Untracked.
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		p.TrackStreams = nil
		p.Update(listening.Status{
			ID: "tr-3", Index: 2, Playing: true, Codec: "aac",
			Position: time.Second, Duration: 3 * time.Minute, Volume: 0.7,
			Signal: playerstate.Signal{Bitrate: 256000, Quality: "high"},
		})
		tt.Frame()
		if err := tt.Click("AAC 256 kbps"); err != nil {
			t.Fatalf("open disconnected quality popover: %v", err)
		}
		tt.Frame()
		assertZeroDiagnostics(t, tt, "lyrics-quality-track-disconnect")

		// 2. Warm mount directly onto Spatial Stage: preserves initial SpatialControl
		// values (Room, Dynamics, Height, Focus, Orientation, ObjectMix) with zero OwnedWrites.
		a2, act2 := newTestApp(prefs)
		a2.Act = applyingActions{fakeActions: act2, app: a2}
		p2 := NewPlayback()
		p2.Available.Set(true)
		a2.Player = p2
		initMix := spatial.ObjectMix{SoloMask: 1 << 2}
		initTuning := spatial.Tuning{HeightScale: 1.8, Focus: 0.6}
		initOrient := spatial.Orientation{Yaw: 15, Pitch: -10}
		initBin := spatial.BinauralOptions{Head: "D3", Room: spatial.RoomMid, Dynamics: false}
		ctrl := &playerstate.SpatialControl{
			Scene: func() (spatial.SceneSnapshot, bool) {
				return sampleSpatialSnapshot(initMix, initTuning, initOrient, initBin), true
			},
			SetInteractive:     func(bool) {},
			HeadOrientation:    func() spatial.Orientation { return initOrient },
			ObjectMix:          func() spatial.ObjectMix { return initMix },
			Tuning:             func() spatial.Tuning { return initTuning },
			Binaural:           func() spatial.BinauralOptions { return initBin },
			HeadTrackSupported: func() bool { return true },
			HeadTrackActive:    func() bool { return true },
		}
		p2.Begin([]listening.Track{{ID: "at-1", Title: "Atmos", Artist: "Band", Duration: 3 * time.Minute}}, listening.Start{Volume: 0.7})
		p2.Update(listening.Status{
			ID: "at-1", Playing: true, Codec: "ec3", Duration: 3 * time.Minute, Volume: 0.7,
			Signal:  playerstate.Signal{SampleRate: 48000, Bitrate: 768000, Quality: playerstate.SlotAtmosEC3, SpatialLayout: "binaural"},
			Spatial: ctrl,
		})
		p2.SelectPane(spatialPane)
		p2.Expanded.Set(true)

		tt2 := stillTester(a2.View, 1280, 840)
		defer tt2.Close()
		for range 5 {
			tt2.Frame()
		}
		if _, ok := tt2.AccessByRole(ui.RoleButton, locales.PlayerSpatialRestoreAll()); !ok {
			t.Fatal("initial spatial ObjectMix solo state lost on warm mount")
		}
		if !tt2.HasText("+15° · -10°") {
			t.Fatalf("initial spatial pose text lost on warm mount; texts=%v", tt2.Texts())
		}
		if err := tt2.Click(locales.PlayerSpatialControls()); err != nil {
			t.Fatalf("open spatial controls: %v", err)
		}
		tt2.Frame()
		if !tt2.HasText("1.8×") || !tt2.HasText("60%") {
			t.Fatalf("initial spatial tuning (1.8× / 60%%) lost on warm mount; texts=%v", tt2.Texts())
		}
		roomMid, okRoom := tt2.AccessByRole(ui.RoleRadio, locales.PlayerSpatialRoomMid())
		if !okRoom || !roomMid.Checked {
			t.Fatalf("initial spatial RoomMid selection lost: ok=%v checked=%v", okRoom, roomMid.Checked)
		}
		dynSw, okDyn := tt2.AccessByRole(ui.RoleSwitch, locales.PlayerSpatialDynamics())
		if !okDyn || dynSw.Checked {
			t.Fatalf("initial spatial Dynamics=false lost: ok=%v checked=%v", okDyn, dynSw.Checked)
		}
		assertZeroDiagnostics(t, tt2, "spatial-warm-mount")
	})
}
