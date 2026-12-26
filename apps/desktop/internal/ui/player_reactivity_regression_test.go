package ui

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/playerstate"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

func TestPlanetIdleUsesStaticShadowAndSettles(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	prefs := mode.DefaultSettings()
	prefs.Mode = mode.Standalone
	a, _ := newTestApp(prefs)
	a.Screen = ScreenSettings
	a.Store.Conn.Phase = client.Live
	a.Store.Server.Read = time.Now()
	a.Store.Server.Health = &client.Health{Status: "ok"}
	a.Store.Server.System = &client.SystemInfo{Version: "2.8.0", UptimeSeconds: 120}
	a.Store.Server.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: true}
	a.Store.Server.Accounts = []client.Account{{Name: "acc-1", Enabled: true, Default: true}}

	// Use real normal motion (ReduceMotion: false) to prove the static ambient
	// halo genuinely settles to zero per-frame redraws rather than spinning at 60fps.
	tt := ui.NewTester(a.View, 1280, 840)
	defer tt.Close()
	tt.SetPreferences(ui.Preferences{ReduceMotion: false})
	for range 8 {
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
	}
	tt.Frame()
	if !tt.HasText(locales.StatusAllGood()) {
		t.Fatalf("status card missing All good state; texts=%v", tt.Texts())
	}
	for step := range 5 {
		tt.Frame()
		if tt.FrameRequested() || tt.Animating() {
			t.Fatalf("status planet still repainting at idle step %d: FrameRequested=%v Animating=%v", step, tt.FrameRequested(), tt.Animating())
		}
		tt.Advance(100 * time.Millisecond)
	}
	assertZeroDiagnostics(t, tt, "status-planet-idle")
}

func TestReactivityFixesWallpaperSettingsSliderAndQueueGlide(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	synctest.Test(t, func(t *testing.T) {
		prefs := mode.DefaultSettings()
		prefs.Mode = mode.Standalone
		prefs.Theme = "album-glass"
		a, act := newTestApp(prefs)
		a.Act = applyingActions{fakeActions: act, app: a}
		a.PageMotion = true
		p := NewPlayback()
		p.Available.Set(true)
		var inspected []string
		p.Inspect = func(action string) { inspected = append(inspected, action) }
		a.Player = p
		a.Store.Loaded = true
		a.Store.Conn.Phase = client.Live
		a.Store.Jobs = []*store.Job{
			{Job: domain.Job{ID: "j-run", Title: "Active Album", Status: domain.JobRunning, Type: "album", ResourceID: "alb-1", TotalItems: 8, CompletedItems: 2}},
			{Job: domain.Job{ID: "j-done", Title: "Done Album", Status: domain.JobCompleted, Type: "album", ResourceID: "alb-2", TotalItems: 5, CompletedItems: 5}},
		}
		a.Store.Counts = domain.JobStatusCounts{Running: 1, Completed: 1}

		p.Begin([]listening.Track{{ID: "tr-1", Title: "Song One", Artist: "Band", Duration: 3 * time.Minute}}, listening.Start{Volume: 0.7})
		p.Update(listening.Status{ID: "tr-1", Playing: true, Position: 10 * time.Second, Duration: 3 * time.Minute, Volume: 0.7})

		tt := ui.NewTester(a.View, 1280, 840)
		defer tt.Close()
		tt.Frame()
		tt.Advance(200 * time.Millisecond)

		// Open Settings -> Playback: Inspect runs via Post without OwnedWrites.
		a.GoSettings("playback")
		tt.Frame()
		tt.Advance(200 * time.Millisecond)
		if len(inspected) == 0 || inspected[0] != "inspect" {
			t.Fatalf("expected deferred inspect on opening playback settings, got %v", inspected)
		}

		// Switch Queue tabs with PageMotion enabled to exercise stageSnapMemo/Watch glide.
		a.Go(ScreenQueue)
		tt.Frame()
		tt.Advance(150 * time.Millisecond)
		a.Tab = int(store.TabDone)
		a.Sync()
		tt.Frame()
		tt.Advance(350 * time.Millisecond)

		// Stop playback while mini player is visible so exiting miniTimeline draws safely.
		p.Clear()
		tt.Frame()
		tt.Advance(350 * time.Millisecond)

		assertZeroDiagnostics(t, tt, "wallpaper-settings-slider-queue-glide")
	})
}

func TestNowPlayingOpensAwakeAndFailedLyricsShowsClearState(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	synctest.Test(t, func(t *testing.T) {
		prefs := mode.DefaultSettings()
		prefs.Mode = mode.Standalone
		a, _ := newTestApp(prefs)
		a.PageMotion = true
		p := NewPlayback()
		p.Available.Set(true)
		a.Player = p
		p.Begin([]listening.Track{{ID: "tr-err", Title: "Locked Song", Artist: "Band", Duration: 3 * time.Minute}}, listening.Start{})
		p.Update(listening.Status{ID: "tr-err", Failure: "account"})
		p.Expanded.Set(true)

		tt := ui.NewTester(a.View, 1280, 840)
		defer tt.Close()
		tt.Advance(500 * time.Millisecond)

		// Collapse button is immediately discoverable/awake without prior pointer move.
		if _, ok := tt.Find(locales.PlayerCollapse()); !ok {
			t.Fatal("Now Playing collapse control should be awake immediately on open")
		}
		// Failed lyrics pane shows clear explanation + Sign in action rather than a blank right pane.
		if !tt.HasText(locales.PlayerAccount()) {
			t.Fatalf("failed lyrics pane missing localized account error; texts=%v", tt.Texts())
		}
		if _, ok := tt.Find(locales.PlayerVideoPreviewSignIn()); !ok {
			t.Fatalf("failed account lyrics pane missing Sign in button; texts=%v", tt.Texts())
		}
		assertZeroDiagnostics(t, tt, "now-playing-awake-failed-lyrics")
	})
}

func TestLyricOptionsDisabledChoiceClearsFakeCheckmarkPreservingPref(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	synctest.Test(t, func(t *testing.T) {
		prefs := mode.DefaultSettings()
		prefs.Mode = mode.Standalone
		prefs.LyricDetail = "pronunciation"
		a, act := newTestApp(prefs)
		a.Act = applyingActions{fakeActions: act, app: a}
		p := NewPlayback()
		p.Available.Set(true)
		a.Player = p

		p.Begin([]listening.Track{
			{ID: "jp-1", Title: "Kanji Song", Artist: "Band", Duration: 3 * time.Minute},
			{ID: "plain-2", Title: "Plain Song", Artist: "Band", Duration: 3 * time.Minute},
		}, listening.Start{})
		p.Update(listening.Status{ID: "jp-1", Index: 0, Playing: true, Duration: 3 * time.Minute})
		p.Lines.Set([]listening.Line{{Text: "桜", Pronunciation: "sakura", At: time.Second}})
		p.Expanded.Set(true)

		tt := stillTester(a.View, 1280, 840)
		defer tt.Close()
		tt.Frame()

		// Switch to a plain-lyrics song without pronunciation.
		p.Update(listening.Status{ID: "plain-2", Index: 1, Playing: true, Duration: 3 * time.Minute})
		p.Lines.Set([]listening.Line{{Text: "Plain line", At: time.Second}})
		tt.Frame()

		if err := tt.Click(locales.PlayerLyricDetail()); err != nil {
			t.Fatalf("open lyric detail menu: %v", err)
		}
		tt.Frame()
		pron, ok := tt.AccessNamed(locales.PlayerPronunciation())
		if !ok {
			t.Fatalf("missing Pronunciation option; texts=%v", tt.Texts())
		}
		if !pron.Disabled {
			t.Fatal("Pronunciation option should be disabled on plain-lyrics song")
		}
		if pron.Selected || pron.Checked {
			t.Fatalf("disabled Pronunciation option must not show checked/selected state: %+v", pron)
		}
		off, ok := tt.AccessNamed(locales.PlayerOff())
		if !ok || (!off.Selected && !off.Checked) {
			t.Fatalf("Off option should be active when Pronunciation is unavailable: ok=%v %+v", ok, off)
		}
		if a.Settings.LyricDetail != "pronunciation" {
			t.Fatalf("persisted LyricDetail preference was mutated to %q", a.Settings.LyricDetail)
		}
	})
}

func TestPlayerQualityHidesLocalWhenRemoteAndPopoversDismissCleanly(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	synctest.Test(t, func(t *testing.T) {
		prefs := mode.DefaultSettings()
		prefs.Mode = mode.Remote
		a, act := newTestApp(prefs)
		a.Act = applyingActions{fakeActions: act, app: a}
		p := NewPlayback()
		p.Available.Set(true)
		p.RemoteSource.Set(true)
		a.Player = p
		p.TrackStreams = func(context.Context, listening.Track) ([]playerstate.TrackStream, error) {
			return []playerstate.TrackStream{
				{Slot: playerstate.SlotLocal, Codec: "flac", BitDepth: 24, SampleRate: 96000, Quality: "local"},
				{Slot: playerstate.SlotLossless, Codec: "alac", BitDepth: 16, SampleRate: 44100, Quality: "lossless"},
				{Slot: playerstate.SlotHigh, Codec: "aac", BitRate: 256000, Quality: "high"},
			}, nil
		}
		p.Begin([]listening.Track{{ID: "rem-1", Title: "Remote Song", Artist: "Band", Duration: 3 * time.Minute}}, listening.Start{Volume: 0.7})
		p.Update(listening.Status{
			ID: "rem-1", Playing: true, Codec: "alac", Duration: 3 * time.Minute, Volume: 0.7,
			Signal: playerstate.Signal{BitDepth: 16, SampleRate: 44100, Quality: "lossless"},
		})
		p.Lines.Set([]listening.Line{{Text: "Line", Translation: "译文", At: time.Second}})

		tt := stillTester(a.View, 1280, 840)
		defer tt.Close()
		tt.Frame()

		// Open mini volume popover, then press mini seek bar: volume popover must dismiss.
		if err := tt.Click(locales.PlayerVolume()); err != nil {
			t.Fatalf("open mini volume popover: %v", err)
		}
		tt.Frame()
		if _, ok := tt.Find(locales.PlayerMute()); !ok {
			t.Fatal("mini volume popover did not open")
		}
		if err := tt.Click(locales.PlayerSeek()); err != nil {
			t.Fatalf("click mini seek bar: %v", err)
		}
		tt.Frame()
		if _, ok := tt.Find(locales.PlayerMute()); ok {
			t.Fatal("pressing mini seek bar must dismiss mini volume popover")
		}

		// Expand Now Playing: Local slot must be hidden when RemoteSource is true,
		// and lyric options must mutually exclude the quality popover.
		p.Expanded.Set(true)
		tt.Advance(time.Second)
		if err := tt.Click("ALAC 16-bit · 44.1 kHz"); err != nil {
			t.Fatalf("open quality popover: %v", err)
		}
		synctest.Wait()
		tt.Frame()
		if _, ok := tt.Find(locales.PlayerLocal()); ok {
			t.Fatal("SlotLocal must be hidden in remote playback quality menu")
		}
		if !p.QualityOpen.Peek() {
			t.Fatal("qualityOpen signal should be true while quality popover is open")
		}
		if err := tt.Click(locales.PlayerLyricDetail()); err != nil {
			t.Fatalf("open lyric detail while quality popover open: %v", err)
		}
		tt.Frame()
		if p.QualityOpen.Peek() {
			t.Fatal("opening lyric detail must close quality popover")
		}
	})
}

func TestVideoDeckShowsPluginDiagnosticOverlayAndMVQueueBadge(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	prefs := mode.DefaultSettings()
	prefs.Mode = mode.Standalone
	a, _ := newTestApp(prefs)
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p
	p.Begin([]listening.Track{
		{ID: "mv-1", Title: "Music Video", Artist: "Band", Duration: 4 * time.Minute, IsVideo: true},
		{ID: "tr-2", Title: "Audio Track", Artist: "Band", Duration: 3 * time.Minute},
	}, listening.Start{Volume: 0.7})
	p.VideoErrorDetail.Set(`No URI handler implemented for "http"`)
	p.Update(listening.Status{ID: "mv-1", Index: 0, Failure: "video_plugin"})
	p.Expanded.Set(true)

	tt := stillTester(a.View, 1280, 840)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText(locales.PlayerVideoPluginMissing()) {
		t.Fatalf("video deck missing plugin diagnostic heading; texts=%v", tt.Texts())
	}
	if !tt.HasText(`No URI handler implemented for "http"`) {
		t.Fatalf("video deck missing raw GStreamer detail; texts=%v", tt.Texts())
	}
	// Verify MV badge in audio player queue for video entries.
	p.Update(listening.Status{ID: "tr-2", Index: 1, Playing: true, Duration: 3 * time.Minute})
	p.SelectPane(queuePane)
	tt.Frame()
	if !tt.HasText("MV") {
		t.Fatalf("player queue missing MV badge for video entry; texts=%v", tt.Texts())
	}
}
