//go:build !js

package ui

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SyngUp/amcore-hiro-go/subtitles"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
	"amdl/internal/playerrpc"
)

type wideVideoFrame struct{ image.Image }

func (v wideVideoFrame) Next() (ui.VideoFrame, error) {
	return ui.VideoFrame{Image: v.Image, Duration: time.Minute}, nil
}
func (wideVideoFrame) Rewind() error { return nil }

func TestFloatingVideoCloseKeepsContrastUnderPointer(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	p := NewPlayback()
	white := image.NewGray(image.Rect(0, 0, 48, 20))
	draw.Draw(white, white.Bounds(), image.White, image.Point{}, draw.Src)
	vp, err := ui.NewVideoPlayer(wideVideoFrame{white})
	if err != nil {
		t.Fatal(err)
	}
	defer vp.Close()
	p.Video.Set(vp)
	closed := 0
	p.ToggleVideoWindow = func() { closed++ }
	tt := ui.NewTester(p.FloatingVideo, 420, 175)
	defer tt.Close()
	tt.Frame()
	tt.MoveTo(ui.Point{X: 175, Y: 70})
	tt.Advance(time.Second)
	box := videoBounds(t, tt, locales.ActionClose())
	tt.MoveTo(box.Center())
	tt.Advance(time.Second)
	t.Run("close-pixels", func(t *testing.T) {
		img := testImage(t, tt)
		bright, dark := 0, 0
		for x := int(box.X); x < int(box.X+box.W); x++ {
			for y := int(box.Y); y < int(box.Y+box.H); y++ {
				if img.RGBAAt(x, y).R > 170 {
					bright++
				}
				if img.RGBAAt(x, y).R < 100 {
					dark++
				}
			}
		}
		if bright < 8 || dark < 250 {
			t.Fatalf("close lost contrast over bright video on hover: %d bright, %d dark", bright, dark)
		}
	})
	tt.ClickAt(box.Center())
	if closed != 1 {
		t.Fatalf("hovered close fired %d times, want 1", closed)
	}
}

func TestVideoReturnsToWideMiniPlayer(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := searchApp(t)
	a.PageMotion = true
	p := NewPlayback()
	a.Player = p
	frame := image.NewRGBA(image.Rect(0, 0, 48, 20))
	draw.Draw(frame, frame.Bounds(), image.NewUniform(color.RGBA{0, 255, 0, 255}), image.Point{}, draw.Src)
	vp, err := ui.NewVideoPlayer(wideVideoFrame{frame})
	if err != nil {
		t.Fatal(err)
	}
	defer vp.Close()
	p.Begin([]listening.Track{{ID: "42", IsVideo: true, Title: "Wide MV"}}, listening.Start{})
	p.Video.Set(vp)
	p.Update(listening.Status{ID: "42"})
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	advance := func(n int) {
		for range n {
			tt.Frame()
		}
	}
	advance(32)
	mini := videoBounds(t, tt, locales.PlayerNow())
	if mini.W <= 0 || mini.H <= 0 {
		t.Fatalf("empty mini video target: %+v", mini)
	}
	t.Run("mini-pixels", func(t *testing.T) {
		if testPixel(t, tt, int(mini.Center().X), int(mini.Center().Y)).G < 200 {
			t.Error("mini player did not paint the green video")
		}
	})
	p.VideoFloating.Set(true)
	advance(2)
	t.Run("floating-mini-pixels", func(t *testing.T) {
		if testPixel(t, tt, int(mini.Center().X), int(mini.Center().Y)).G > 40 {
			t.Error("sidebar still paints floating video")
		}
	})
	p.VideoFloating.Set(false)
	advance(2)
	if math.Abs(float64(mini.H-mini.W*20/48)) > 1 {
		t.Errorf("48:20 mini video padded to %+v", mini)
	}
	if err := tt.Click(locales.PlayerNow()); err != nil {
		t.Fatal(err)
	}
	advance(32)
	if !p.Expanded.Peek() || !p.Present.Peek() {
		t.Fatal("cinema did not open")
	}
	t.Run("cinema-pixels", func(t *testing.T) {
		if testPixel(t, tt, 640, 400).G < 200 {
			t.Error("cinema did not paint the green video")
		}
	})
	p.VideoFloating.Set(true)
	advance(2)
	t.Run("floating-cinema-pixels", func(t *testing.T) {
		if testPixel(t, tt, 640, 400).G > 40 {
			t.Error("cinema still paints floating video")
		}
	})
	p.VideoFloating.Set(false)
	advance(2)
	if err := tt.Click(locales.PlayerCollapse()); err != nil {
		t.Fatal(err)
	}
	advance(8)
	if p.Expanded.Peek() || !p.Present.Peek() {
		t.Fatal("cinema did not begin the return flight")
	}
	t.Run("return-pixels", func(t *testing.T) {
		img := testImage(t, tt)
		var left, right int
		for x := range img.Bounds().Dx() {
			for y := range img.Bounds().Dy() {
				r, g, b, _ := img.At(x, y).RGBA()
				if g > 60000 && r < 5000 && b < 5000 {
					if right == 0 {
						left = x
					}
					right = x + 1
					break
				}
			}
		}
		if right-left <= int(mini.W) || right-left >= 1279 {
			t.Fatalf("video should be in flight to the mini player, horizontal span %d..%d", left, right)
		}
	})
	advance(24)
	if got := videoBounds(t, tt, locales.PlayerNow()); got != mini || p.Present.Peek() {
		t.Fatalf("mini player did not reclaim the video: %+v -> %+v", mini, got)
	}
}

func TestMusicVideoPlaybackWithoutAudioAddonAndCinemaStage(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, albums := searchApp(t)
	// Installed=false verifies MVs play via MyGo ui/video without the audio add-on.
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p

	var played []listening.Track
	p.Play = func(tracks []listening.Track, start listening.Start) {
		played = tracks
		p.Begin(tracks, start)
		p.VideoQuality.Set("local")
		p.VideoQualities.Set([]string{"local"})
	}
	p.LoadVideoChoices = func() { p.VideoQualities.Set([]string{"local", "1080p", "720p"}) }
	var switchedQuality string
	p.SwitchVideoQuality = func(q string) {
		switchedQuality = q
		p.VideoQuality.Set(q)
	}
	var creditsCalls atomic.Int32
	p.SongCredits = func(_ context.Context, tr listening.Track) listening.Track {
		creditsCalls.Add(1)
		return tr
	}
	var fsToggled int
	p.ToggleFullscreen = func() {
		fsToggled++
		p.Fullscreen.Set(!p.Fullscreen.Peek())
	}
	p.Send = func(string, float64) {}

	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()

	a.OpenAlbum(albums[0])
	page := &a.Store.Search.Album
	page.Status = store.SearchReady
	page.Album = client.Album{
		ID: albums[0].ID, Title: albums[0].Name, TrackCount: 2, DiscCount: 1,
		Tracks: []client.AlbumTrack{
			{ID: "101", TrackNumber: 1, DiscNumber: 1, Name: "Audio Song", DurationMS: 180000},
			{ID: "1800447875", TrackNumber: 2, DiscNumber: 1, Name: "Shukufuku MV", Kind: "music-video", DurationMS: 198464},
		},
	}
	a.Sync()
	for range 30 {
		tt.Frame()
	}

	// Trigger MV playback through albumQueue -> expands to cinema video stage.
	a.playAlbum(1)
	for range 25 {
		tt.Frame()
		tt.Advance(20 * time.Millisecond)
	}

	if len(played) != 2 || !played[1].IsVideo || played[1].ID != "1800447875" {
		t.Fatalf("played queue = %+v, want MV track at index 1", played)
	}
	if !p.Expanded.Peek() {
		t.Fatalf("expected MV playback to expand to video stage")
	}
	if got := creditsCalls.Load(); got != 0 {
		t.Fatalf("SongCredits called %d times for music video, want 0", got)
	}
	if _, ok := tt.Find(locales.PlayerVideoQuality()); !ok {
		t.Fatalf("expected video quality selector button in cinema stage; texts=%v", tt.Texts())
	}

	// Open quality menu and select 720p.
	if err := tt.Click(locales.PlayerVideoQuality()); err != nil {
		t.Fatalf("failed to click video quality selector: %v", err)
	}
	tt.Frame()
	if err := tt.Click("720p"); err != nil {
		t.Fatalf("failed to click 720p quality option: %v; texts=%v", err, tt.Texts())
	}
	tt.Frame()
	if switchedQuality != "720p" {
		t.Fatalf("switchedQuality = %q, want 720p", switchedQuality)
	}
	if err := tt.Click(locales.PlayerVideoQuality()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(locales.PlayerLocal()); err != nil || switchedQuality != "local" {
		t.Fatalf("switch back to download: selection %q, error %v", switchedQuality, err)
	}

	// Click fullscreen button and verify state toggles.
	if err := tt.Click(locales.PlayerFullscreen()); err != nil {
		t.Fatalf("failed to click fullscreen button: %v; texts=%v", err, tt.Texts())
	}
	tt.Frame()
	if fsToggled != 1 || !p.Fullscreen.Peek() {
		t.Fatalf("fullscreen toggle = (%d, %v), want (1, true)", fsToggled, p.Fullscreen.Peek())
	}

	// Collapse to sidebar mini player and confirm title remains visible.
	p.Expanded.Set(false)
	for range 30 {
		tt.Frame()
		tt.Advance(25 * time.Millisecond)
	}
	if _, ok := tt.Find("Shukufuku MV"); !ok {
		t.Fatalf("expected collapsed sidebar mini player showing MV title")
	}
}

func TestStandaloneVideoDetailHasTopRightPlayAndRedownload(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.Settings.HideSidebar = true
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p

	var played []listening.Track
	p.Play = func(tracks []listening.Track, start listening.Start) {
		played = tracks
		p.Begin(tracks, start)
	}
	p.Send = func(string, float64) {}

	ref := domain.ResourceRef{Kind: domain.ResourceMusicVideo, ID: "1800448689"}
	openFixture(a, &store.Job{
		Job: domain.Job{
			ID: "job_mv_hero", Type: "music-video", ResourceKind: ref.Kind, ResourceID: ref.ID,
			Title: "夜に駆ける", ArtistName: "YOASOBI", Storefront: "jp",
			Input:  "https://music.apple.com/jp/music-video/1800448689",
			Status: domain.JobCompleted, TotalItems: 1,
		},
		Items: []domain.JobItem{{
			ID: "item_mv_1", AdamID: "1800448689", Kind: "music-video",
			Title: "夜に駆ける", Artist: "YOASOBI", Status: domain.ItemCompleted,
			DurationMS: 275734, Codec: "h264", OutputPath: "/videos/Yoru.m4v",
		}},
		Activity: []store.Activity{{At: time.Now(), Text: "Completed"}},
	})
	a.Store.SeedQueue([]store.Record{{
		Ref:       ref,
		VideoFile: &domain.VideoFileSpec{LastJobID: "job_mv_hero", QualityLabel: "1080p", Codec: "h264", FileSize: 194385455},
	}})

	tt := stillTester(a.View, 1048, 800)
	defer tt.Close()

	poster := videoBounds(t, tt, locales.AlbumArtworkLabel())
	playBtn := videoBounds(t, tt, locales.PlayerPlay())
	againBtn := videoBounds(t, tt, locales.AlbumDownloadAgainLabel("夜に駆ける"))
	specVal := videoBounds(t, tt, "1080p")
	copyBtn := videoBounds(t, tt, locales.ActionCopyPath())
	if _, ok := tt.Find(locales.PlayerPlayAll()); ok {
		t.Fatalf("standalone MV detail should show Play rather than Play all")
	}
	// Download Again floats in the top-right bar over the theater; Play anchors
	// right on the open spec row (P3) flush with the file-row right rail.
	if againBtn.Y >= 52 {
		t.Fatalf("expected Download Again in floating titlebar: again=%+v", againBtn)
	}
	if playBtn.Y < poster.Y+poster.H {
		t.Fatalf("expected Play below full-bleed theater on spec row: poster=%+v play=%+v", poster, playBtn)
	}
	playMidY := playBtn.Y + playBtn.H/2
	specMidY := specVal.Y + specVal.H/2
	if math.Abs(float64(playMidY-specMidY)) > 16 {
		t.Fatalf("expected Play aligned with C2 spec row: play=%+v spec=%+v", playBtn, specVal)
	}
	playRight := playBtn.X + playBtn.W
	copyRight := copyBtn.X + copyBtn.W
	if math.Abs(float64(playRight-copyRight)) > 1 {
		t.Fatalf("expected Play right edge flush with file-row action rail: playRight=%.1f copyRight=%.1f", playRight, copyRight)
	}

	// Play button keeps identical right-rail bounds across Running and Failed states (0px jitter).
	j := a.Store.Detail()
	j.Status = domain.JobRunning
	j.Items[0].Status = domain.ItemDownloading
	j.Items[0].Progress = domain.ItemProgress{Resolved: true, Download: 0.5}
	a.Sync()
	tt.Frame()
	runPlay := videoBounds(t, tt, locales.PlayerPlay())
	if math.Abs(float64(runPlay.X-playBtn.X)) > 0.5 || math.Abs(float64(runPlay.Y-playBtn.Y)) > 0.5 || math.Abs(float64(runPlay.H-playBtn.H)) > 0.5 {
		t.Fatalf("Play button shifted in Running state: done=%+v running=%+v", playBtn, runPlay)
	}
	j.Status = domain.JobFailed
	j.Items[0].Status = domain.ItemFailed
	j.Items[0].Error = "network error"
	a.Sync()
	tt.Frame()
	failPlay := videoBounds(t, tt, locales.PlayerPlay())
	if math.Abs(float64(failPlay.X-playBtn.X)) > 0.5 || math.Abs(float64(failPlay.Y-playBtn.Y)) > 0.5 || math.Abs(float64(failPlay.H-playBtn.H)) > 0.5 {
		t.Fatalf("Play button shifted in Failed state: done=%+v failed=%+v", playBtn, failPlay)
	}
	j.Status = domain.JobCompleted
	j.Items[0].Status = domain.ItemCompleted
	j.Items[0].Error = ""
	a.Sync()
	tt.Frame()

	if err := tt.Click(locales.PlayerPlay()); err != nil {
		t.Fatalf("click spec-row play button: %v", err)
	}
	tt.Frame()
	if len(played) != 1 || !played[0].IsVideo || played[0].ID != "1800448689" {
		t.Fatalf("played = %+v, want single MV 1800448689", played)
	}
	if !p.Expanded.Peek() {
		t.Fatalf("expected play button to open video cinema stage")
	}
}

func TestVideoQualityPopoverMoreSubviewAudioTracksAndEscape(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, act := newTestApp(remoteSettings())
	a.Act = applyingActions{fakeActions: act, app: a}
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p

	var switchedStream, switchedAudio string
	p.SwitchVideoQuality = func(sel string) { switchedStream = sel }
	p.SwitchVideoAudio = func(group string) { switchedAudio = group }
	p.Send = func(string, float64) {}

	track := listening.Track{ID: "1875787678", Title: "HDR MV", Artist: "Artist", Duration: 3 * time.Minute, IsVideo: true}
	p.Begin([]listening.Track{track}, listening.Start{Index: 0})
	p.Expanded.Set(true)
	p.VideoQuality.Set("1080p")
	p.VideoStreamID.Set("hls:1080-hdr-hi")
	p.VideoStreams.Set([]playerrpc.VideoStreamOption{
		{ID: "hls:1080-hdr-hi", Protocol: "hls", Quality: "1080p", Width: 1920, Height: 1080, VideoCodec: "hvc1.2.4.L120.B0", VideoRange: "PQ", Bandwidth: 12_000_000},
		{ID: "hls:1080-hdr-lo", Protocol: "hls", Quality: "1080p", Width: 1920, Height: 1080, VideoCodec: "hvc1.2.4.L120.B0", VideoRange: "PQ", Bandwidth: 7_500_000},
		{ID: "hls:1080-sdr-hi", Protocol: "hls", Quality: "1080p", Width: 1920, Height: 1080, VideoCodec: "avc1.640028", VideoRange: "SDR", Bandwidth: 9_000_000},
	})
	p.VideoAudioGroup.Set("audio-atmos")
	p.VideoAudioTracks.Set([]playerrpc.VideoAudioOption{
		{GroupID: "audio-atmos", Label: "Dolby Atmos", Spec: "768 kbps"},
		{GroupID: "audio-stereo", Label: "AAC", Spec: "256 kbps"},
	})

	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	for range 25 {
		tt.Frame()
		tt.Advance(20 * time.Millisecond)
	}

	// Open Liquid Glass quality popover.
	if err := tt.Click(locales.PlayerVideoQuality()); err != nil {
		t.Fatalf("click quality badge: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Dolby Atmos"); !ok {
		t.Fatalf("expected orthogonal HLS audio track row in outer menu; texts=%v", tt.Texts())
	}
	if err := tt.Click("AAC"); err != nil {
		t.Fatalf("click AAC audio track: %v", err)
	}
	tt.Frame()
	if switchedAudio != "audio-stereo" {
		t.Fatalf("switchedAudio = %q, want audio-stereo", switchedAudio)
	}

	// Re-open, navigate to "More" subview, and select secondary stream.
	if err := tt.Click(locales.PlayerVideoQuality()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(locales.PlayerMoreCodecs()); err != nil {
		t.Fatalf("click More subview: %v", err)
	}
	tt.Frame()
	if err := tt.Click("1920×1080 · HEVC · 7.5M"); err != nil {
		t.Fatalf("click secondary stream in More subview: %v; texts=%v", err, tt.Texts())
	}
	tt.Frame()
	if switchedStream != "hls:1080-hdr-lo" {
		t.Fatalf("switchedStream = %q, want hls:1080-hdr-lo", switchedStream)
	}

	// Escape while popover is open must close only the popover and keep player expanded.
	if err := tt.Click(locales.PlayerVideoQuality()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(locales.PlayerMoreCodecs()) {
		t.Fatal("quality menu missing before Escape")
	}
	tt.Key(0, ui.KeyEscape)
	for range 15 {
		tt.Frame()
		tt.Advance(20 * time.Millisecond)
	}
	if tt.HasText(locales.PlayerMoreCodecs()) {
		t.Fatal("quality menu remained open after Escape")
	}
	if !p.Expanded.Peek() {
		t.Fatal("Escape collapsed the video player instead of only dismissing the open quality popover")
	}
}

func TestVideoCaptionsButtonAndOverlay(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, act := newTestApp(remoteSettings())
	a.Act = applyingActions{fakeActions: act, app: a}
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p

	var selectedSub string
	p.SelectVideoSubtitle = func(id string) {
		selectedSub = id
		p.VideoSubtitleID.Set(id)
	}
	p.Send = func(string, float64) {}

	track := listening.Track{ID: "1358176127", Title: "Delicate", Artist: "Taylor Swift", Duration: 4 * time.Minute, IsVideo: true}
	p.Begin([]listening.Track{track}, listening.Start{Index: 0})
	p.Expanded.Set(true)
	st := p.State.Peek()
	st.Position = 14 * time.Second
	p.State.Set(st)

	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	for range 20 {
		tt.Frame()
		tt.Advance(20 * time.Millisecond)
	}

	// Single CC track: clicking opens the captions popover (for track + timing offset).
	p.VideoSubtitles.Set([]playerrpc.VideoSubtitleOption{
		{ID: "cc:CC1", Language: "en", Name: "English (CC)", Kind: subtitles.KindCC},
	})
	p.VideoSubtitleCues.Set([]subtitles.Cue{
		{Start: 13 * time.Second, End: 16 * time.Second, Text: "♪ THIS AIN'T FOR THE BEST ♪"},
	})
	tt.Frame()

	if err := tt.Click(locales.PlayerCaptions()); err != nil {
		t.Fatalf("click captions popover: %v", err)
	}
	tt.Frame()
	if err := tt.Click("English (CC)"); err != nil {
		t.Fatalf("click English (CC): %v; texts=%v", err, tt.Texts())
	}
	tt.Frame()
	if selectedSub != "cc:CC1" {
		t.Fatalf("selectedSub = %q, want cc:CC1", selectedSub)
	}
	if _, ok := tt.Find("♪ THIS AIN'T FOR THE BEST ♪"); !ok {
		t.Fatalf("expected active subtitle cue overlay at 14s; texts=%v", tt.Texts())
	}
	baseSub := videoBounds(t, tt, "♪ THIS AIN'T FOR THE BEST ♪")

	// Player-level subtitle timing offset: delaying by +1.5s shifts 13s..16s -> 14.5s..17.5s,
	// so at pos=14s the cue hides, and resetting brings it back immediately.
	if err := tt.Click(locales.PlayerCaptions()); err != nil {
		t.Fatalf("re-open captions popover: %v", err)
	}
	tt.Frame()
	for range 15 {
		if err := tt.Click(locales.PlayerCaptionsLater()); err != nil {
			t.Fatalf("click later: %v", err)
		}
	}
	tt.Frame()
	if a.Settings.SubtitleOffsetMS != 1500 {
		t.Fatalf("SubtitleOffsetMS = %d, want 1500", a.Settings.SubtitleOffsetMS)
	}
	if !tt.HasText("+1.5s") {
		t.Fatalf("expected +1.5s offset label; texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("♪ THIS AIN'T FOR THE BEST ♪"); ok {
		t.Fatal("subtitle cue remained visible at 14s after +1.5s delay")
	}
	if err := tt.Click(locales.PlayerCaptionsReset()); err != nil {
		t.Fatalf("click reset offset: %v", err)
	}
	tt.Frame()
	if a.Settings.SubtitleOffsetMS != 0 {
		t.Fatalf("SubtitleOffsetMS after reset = %d, want 0", a.Settings.SubtitleOffsetMS)
	}
	if _, ok := tt.Find("♪ THIS AIN'T FOR THE BEST ♪"); !ok {
		t.Fatal("subtitle cue did not reappear after resetting offset to 0")
	}
	// Dismiss captions popover before scaling check.
	if err := tt.Click(locales.PlayerCaptions()); err != nil {
		t.Fatalf("close captions popover: %v", err)
	}
	tt.Frame()

	// Subtitle overlay scales live with Settings.LyricSize (e.g. 150%).
	a.Settings.LyricSize = "150"
	p.LyricSizeRev.Set(p.LyricSizeRev.Peek() + 1)
	tt.Frame()
	largeSub := videoBounds(t, tt, "♪ THIS AIN'T FOR THE BEST ♪")
	if largeSub.H <= baseSub.H {
		t.Fatalf("expected subtitle cue height to grow at 150%% lyric size: base=%+v large=%+v", baseSub, largeSub)
	}

	// Outside cue window -> caption disappears cleanly.
	st.Position = 20 * time.Second
	p.State.Set(st)
	tt.Frame()
	if _, ok := tt.Find("♪ THIS AIN'T FOR THE BEST ♪"); ok {
		t.Fatal("subtitle cue remained visible past End timestamp")
	}

	// Multi-track: clicking opens popover and lets user choose Off or second track.
	p.VideoSubtitles.Set([]playerrpc.VideoSubtitleOption{
		{ID: "cc:CC1", Language: "en", Name: "English (CC)", Kind: subtitles.KindCC},
		{ID: "vtt:ja", Language: "ja", Name: "Japanese", Kind: subtitles.KindWebVTT},
	})
	tt.Frame()
	if err := tt.Click(locales.PlayerCaptions()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Japanese"); err != nil {
		t.Fatalf("click Japanese subtitle option: %v; texts=%v", err, tt.Texts())
	}
	tt.Frame()
	if selectedSub != "vtt:ja" {
		t.Fatalf("selectedSub = %q, want vtt:ja", selectedSub)
	}
}

func TestVideoStageCursorUsesArrowAndAutoHidesWhenIdle(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := searchApp(t)
	p := NewPlayback()
	a.Player = p
	frame := image.NewRGBA(image.Rect(0, 0, 16, 9))
	vp, err := ui.NewVideoPlayer(wideVideoFrame{frame})
	if err != nil {
		t.Fatal(err)
	}
	defer vp.Close()
	p.Begin([]listening.Track{{ID: "mv-cur", IsVideo: true, Title: "Drive", Artist: "Ed Sheeran"}}, listening.Start{})
	p.Video.Set(vp)
	p.Update(listening.Status{ID: "mv-cur", Playing: true, Loading: false, Duration: time.Minute})
	p.Expanded.Set(true)

	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()

	// Hovering over the video canvas shows the default arrow, not a pointing hand.
	tt.MoveTo(ui.Point{X: 640, Y: 400})
	tt.Frame()
	if got := tt.Cursor(); got != s.CursorDefault {
		t.Fatalf("active stage cursor = %v, want %v", got, s.CursorDefault)
	}

	// Staying idle past the 3s chrome fade hides the cursor while playing.
	tt.Advance(3500 * time.Millisecond)
	tt.Frame()
	if got := tt.Cursor(); got != s.CursorNone {
		t.Fatalf("idle playing stage cursor = %v, want %v", got, s.CursorNone)
	}

	// Moving the pointer immediately restores the default cursor.
	tt.MoveTo(ui.Point{X: 650, Y: 400})
	tt.Frame()
	if got := tt.Cursor(); got != s.CursorDefault {
		t.Fatalf("re-awakened stage cursor = %v, want %v", got, s.CursorDefault)
	}

	// Hovering a HUD button shows CursorPointer, and still hides to CursorNone once idle.
	if btnBox, ok := tt.Find(locales.PlayerQueue()); ok {
		tt.MoveTo(btnBox.Center())
		tt.Frame()
		if got := tt.Cursor(); got != s.CursorPointer {
			t.Fatalf("HUD button cursor = %v, want %v", got, s.CursorPointer)
		}
		tt.Advance(3500 * time.Millisecond)
		tt.Frame()
		if got := tt.Cursor(); got != s.CursorNone {
			t.Fatalf("idle HUD button cursor = %v, want %v", got, s.CursorNone)
		}
	}

	// Pausing keeps the chrome and cursor visible even after idling.
	p.Update(listening.Status{ID: "mv-cur", Playing: false, Loading: false, Duration: time.Minute})
	tt.MoveTo(ui.Point{X: 640, Y: 400})
	tt.Advance(3500 * time.Millisecond)
	tt.Frame()
	if got := tt.Cursor(); got != s.CursorDefault {
		t.Fatalf("idle paused stage cursor = %v, want %v", got, s.CursorDefault)
	}
}

func TestVideoTitleBarArtistLinkNavigatesToArtistWithoutStoppingPlayback(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var artistStorefront string
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/artists/1490256993/albums": func(w http.ResponseWriter, r *http.Request) {
			artistStorefront = r.URL.Query().Get("storefront")
			testkit.Reply(w, http.StatusOK, client.ArtistAlbums{
				Storefront: "jp",
				Artist:     client.SearchHit{ID: "1490256993", Name: "YOASOBI", Type: "artist"},
			})
		},
	})
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p

	var creditsCalls atomic.Int32
	p.SongCredits = func(_ context.Context, tr listening.Track) listening.Track {
		creditsCalls.Add(1)
		return tr
	}
	p.Send = func(string, float64) {}

	// Track without ArtistID renders plain text (no link).
	plain := listening.Track{ID: "1800447875", Title: "Idol", Artist: "YOASOBI", Storefront: "jp", Duration: 3 * time.Minute, IsVideo: true}
	p.Begin([]listening.Track{plain}, listening.Start{Index: 0})
	p.Update(listening.Status{ID: plain.ID, Playing: true, Position: 15 * time.Second, Duration: 3 * time.Minute})
	p.Expanded.Set(true)

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleLink, "YOASOBI"); ok {
		t.Fatal("MV without ArtistID should not render a clickable artist link")
	}

	// Track with catalog ArtistID exposes clickable RoleLink in title pill.
	linked := plain
	linked.ArtistID = "1490256993"
	p.Begin([]listening.Track{linked}, listening.Start{Index: 0})
	p.Update(listening.Status{ID: linked.ID, Playing: true, Position: 15 * time.Second, Duration: 3 * time.Minute})
	p.Expanded.Set(true)
	tt.MoveTo(ui.Point{X: 640, Y: 400}) // wake chrome
	tt.Frame()

	if _, ok := tt.AccessByRole(ui.RoleLink, "YOASOBI"); !ok {
		t.Fatalf("MV with catalog ArtistID missing clickable artist link; texts=%v", tt.Texts())
	}
	if err := tt.Click("YOASOBI"); err != nil {
		t.Fatalf("click MV artist link: %v", err)
	}
	tt.Frame()

	if p.Expanded.Peek() {
		t.Fatal("clicking MV artist link did not collapse video player")
	}
	if !p.Playing() || p.State.Peek().Position != 15*time.Second {
		t.Fatalf("clicking MV artist link interrupted playback: playing=%v pos=%v", p.Playing(), p.State.Peek().Position)
	}
	if a.Screen != ScreenHome || a.Store.Search.Artist.ID != "1490256993" {
		t.Fatalf("artist navigation target = screen:%v id:%q", a.Screen, a.Store.Search.Artist.ID)
	}
	run(func() bool { return a.Store.Search.Artist.Status == store.SearchReady })
	if artistStorefront != "jp" {
		t.Fatalf("artist request storefront = %q, want jp", artistStorefront)
	}
	if got := creditsCalls.Load(); got != 0 {
		t.Fatalf("SongCredits called %d times for MV, want 0", got)
	}
}

func TestVideoPreviewNoticeAndQualityMenuSignIn(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	p := NewPlayback()
	p.Available.Set(true)
	p.Send = func(string, float64) {}
	a.Player = p
	a.Store.Server.Read = time.Now()
	a.Store.Server.Accounts = []client.Account{}
	a.Store.Server.Wrapper = &client.WrapperStatus{
		Ready:    true,
		LoggedIn: true,
		Remote:   &client.RemoteWrapperStatus{Configured: true, Active: true, Ready: true, Regions: []string{"jp"}},
	}
	a.Sync()

	track := listening.Track{ID: "1800447875", Title: "Idol", Artist: "YOASOBI", Storefront: "jp", Duration: 30 * time.Second, IsVideo: true}
	p.Begin([]listening.Track{track}, listening.Start{Index: 0})
	p.VideoQuality.Set("preview")
	p.VideoFallbackReason.Set("account")
	p.Update(listening.Status{ID: track.ID, Playing: true, Position: 5 * time.Second, Duration: 30 * time.Second})
	p.Expanded.Set(true)

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()

	// Preview notice pill is immediately shown with account explanation and Sign in CTA.
	if _, ok := tt.Find(locales.PlayerVideoPreviewAccount()); !ok {
		t.Fatalf("missing preview account notice %q; texts=%v", locales.PlayerVideoPreviewAccount(), tt.Texts())
	}
	intro, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerVideoPreviewSignIn())
	if !ok || intro.Offscreen {
		t.Fatalf("missing preview sign-in CTA %q; texts=%v", locales.PlayerVideoPreviewSignIn(), tt.Texts())
	}

	// Opening the Preview quality badge yields the floating notice and renders
	// non-empty explanation + Sign in action inside the popover.
	if err := tt.Click(locales.PlayerVideoQuality()); err != nil {
		t.Fatalf("open preview quality menu: %v", err)
	}
	tt.Frame()
	if !tt.HasText(locales.PlayerVideoPreviewAccount()) {
		t.Fatalf("preview quality popover missing explanation %q; texts=%v", locales.PlayerVideoPreviewAccount(), tt.Texts())
	}
	menu, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerVideoPreviewSignIn())
	if !ok || menu.Offscreen || menu.Bounds == intro.Bounds {
		t.Fatalf("preview quality popover missing sign-in action; texts=%v", tt.Texts())
	}

	// Clicking Sign in inside the popover collapses the player and opens Account settings.
	tt.ClickAt(menu.Bounds.Center())
	tt.Frame()
	if p.Expanded.Peek() {
		t.Fatal("clicking Sign in did not collapse video player")
	}
	if a.Screen != ScreenSettings || a.set.page != "account" {
		t.Fatalf("navigation target = screen:%v settings:%q, want ScreenSettings/account", a.Screen, a.set.page)
	}

	// Browser MSE fallback shows browser copy without a Sign in CTA.
	p.VideoFallbackReason.Set("browser")
	p.Expanded.Set(true)
	tt.Frame()
	if _, ok := tt.Find(locales.PlayerVideoPreviewBrowser()); !ok {
		t.Fatalf("missing browser preview notice %q", locales.PlayerVideoPreviewBrowser())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerVideoPreviewSignIn()); ok {
		t.Fatal("browser preview fallback should not render Sign in CTA")
	}
}

func TestVideoStandaloneQualityButtonAndHiddenPiP(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	p := NewPlayback()
	p.Available.Set(true)
	// Browser mode leaves ToggleVideoWindow nil because PiP windowing is unsupported.
	p.ToggleVideoWindow = nil
	a.Player = p

	var switched string
	p.SwitchVideoQuality = func(sel string) { switched = sel }
	p.Send = func(string, float64) {}

	track := listening.Track{ID: "1875787678", Title: "HDR MV", Artist: "Artist", Duration: 3 * time.Minute, IsVideo: true}
	p.Begin([]listening.Track{track}, listening.Start{Index: 0})
	p.Expanded.Set(true)
	p.VideoQuality.Set("1080p")
	p.VideoStreamID.Set("hls:1080")
	p.VideoStreams.Set([]playerrpc.VideoStreamOption{
		{ID: "hls:1080", Protocol: "hls", Quality: "1080p", Width: 1920, Height: 1080, VideoCodec: "hvc1.1.6.L120.90", VideoRange: "SDR", Bandwidth: 9_000_000},
		{ID: "hls:720", Protocol: "hls", Quality: "720p", Width: 1280, Height: 720, VideoCodec: "hvc1.1.6.L120.90", VideoRange: "SDR", Bandwidth: 5_000_000},
	})

	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	for range 25 {
		tt.Frame()
		tt.Advance(20 * time.Millisecond)
	}

	if _, ok := tt.Find(locales.PlayerPiP()); ok {
		t.Fatal("expected PiP button to be hidden when ToggleVideoWindow is nil")
	}

	var qualityTriggers []ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == locales.PlayerVideoQuality() {
			qualityTriggers = append(qualityTriggers, info)
		}
	}
	if len(qualityTriggers) != 2 {
		t.Fatalf("expected 2 video quality triggers (badge + standalone tool button), got %d: %+v", len(qualityTriggers), qualityTriggers)
	}

	badge := qualityTriggers[0]
	tool := qualityTriggers[1]
	if tool.Bounds.Y < badge.Bounds.Y {
		badge, tool = tool, badge
	}
	if badge.Bounds.H < 24 || badge.Bounds.W < 48 {
		t.Fatalf("center quality badge hit area too small: %+v", badge.Bounds)
	}
	if tool.Bounds.X <= badge.Bounds.X {
		t.Fatalf("expected standalone quality button right of center badge: badge=%+v tool=%+v", badge.Bounds, tool.Bounds)
	}

	// Clicking the standalone right-zone button opens the quality popover and switches stream.
	tt.ClickAt(ui.Point{X: tool.Bounds.X + tool.Bounds.W/2, Y: tool.Bounds.Y + tool.Bounds.H/2})
	tt.Frame()
	if err := tt.Click("720p"); err != nil {
		t.Fatalf("click 720p after opening standalone quality button: %v; texts=%v", err, tt.Texts())
	}
	tt.Frame()
	if switched != "hls:720" {
		t.Fatalf("switched = %q, want hls:720", switched)
	}
}

func TestVideoDeckNarrowCompactQueueAndPopovers(t *testing.T) {
	ui.TakeTurn(t)
	a, act := newTestApp(remoteSettings())
	a.Act = applyingActions{fakeActions: act, app: a}
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p
	var cmds []string
	var switched, sub string
	var fs int
	p.Send = func(act string, _ float64) { cmds = append(cmds, act) }
	p.SwitchVideoQuality = func(s string) { switched = s }
	p.SelectVideoSubtitle = func(id string) { sub = id; p.VideoSubtitleID.Set(id) }
	p.ToggleVideoWindow = func() {}
	p.ToggleFullscreen = func() { fs++; p.Fullscreen.Set(!p.Fullscreen.Peek()) }
	streams := []playerrpc.VideoStreamOption{
		{ID: "local", Protocol: "local", Quality: "1080p", VideoCodec: "hvc1", VideoRange: "PQ", Width: 1920, Height: 1080, Bandwidth: 12_000_000},
		{ID: "hls:2160-hevc", Protocol: "hls", Quality: "2160p", VideoCodec: "hvc1", Width: 3840, Height: 2160, Bandwidth: 18_000_000},
		{ID: "hls:1080-hevc", Protocol: "hls", Quality: "1080p", VideoCodec: "hvc1", Width: 1920, Height: 1080, Bandwidth: 8_000_000},
		{ID: "hls:1080-avc", Protocol: "hls", Quality: "1080p", VideoCodec: "avc1", Width: 1920, Height: 1080, Bandwidth: 6_000_000},
	}
	p.Begin([]listening.Track{
		{ID: "mv-1", Title: "Wide Cinema Video With Long Title", Artist: "Director", IsVideo: true, Duration: 4 * time.Minute},
		{ID: "mv-2", Title: "Next Video In Queue", Artist: "Director", IsVideo: true, Duration: 3 * time.Minute},
	}, listening.Start{Volume: 0.8})
	p.Update(listening.Status{ID: "mv-1", Playing: true, Volume: 0.8, Position: 14 * time.Second, Duration: 4 * time.Minute})
	p.VideoQuality.Set("local")
	p.VideoStreamID.Set("local")
	p.VideoStreams.Set(streams)
	p.VideoSubtitles.Set([]playerrpc.VideoSubtitleOption{{ID: "en", Name: "English", Language: "en"}, {ID: "ja", Name: "Japanese", Language: "ja"}})
	p.VideoSubtitleID.Set("en")
	p.VideoSubtitleCues.Set([]subtitles.Cue{{Start: 13 * time.Second, End: 16 * time.Second, Text: "Cinema narrow subtitle"}})
	p.Expanded.Set(true)

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	req := func(role ui.AccessRole, label string, w, h float32) ui.Rect {
		t.Helper()
		info, ok := tt.AccessByRole(role, label)
		if !ok || info.Offscreen {
			t.Fatalf("%.0fx%.0f: missing %q", w, h, label)
		}
		assertWithinWindow(t, info.Bounds, label, w, h)
		return info.Bounds
	}
	overlaps := func(a, b ui.Rect) bool {
		return a.X+a.W > b.X+0.5 && b.X+b.W > a.X+0.5 && a.Y+a.H > b.Y+0.5 && b.Y+b.H > a.Y+0.5
	}
	wake := func(w, h float32) {
		tt.Resize(w, h)
		mobileSettleFrames(tt, 5)
		tt.MoveTo(ui.Point{X: w / 2, Y: h / 2})
		tt.Frame()
	}

	wake(1280, 800)
	deskMute := req(ui.RoleButton, locales.PlayerMute(), 1280, 800)
	deskFS := req(ui.RoleButton, locales.PlayerFullscreen(), 1280, 800)
	if math.Abs(float64(deskMute.Center().Y-deskFS.Center().Y)) > 4 {
		t.Fatalf("desktop controls not single-row: mute=%+v fs=%+v", deskMute, deskFS)
	}
	for _, sz := range [][2]float32{{390, 844}, {360, 800}, {320, 568}} {
		w, h := sz[0], sz[1]
		wake(w, h)
		assertNoHorizontalOverflowAccess(t, tt, fmt.Sprintf("narrow-%.0f", w), w)
		seek := req(ui.RoleSlider, locales.PlayerSeek(), w, h)
		mute := req(ui.RoleButton, locales.PlayerMute(), w, h)
		vol := req(ui.RoleSlider, locales.PlayerVolume(), w, h)
		rep := req(ui.RoleButton, locales.PlayerRepeat(), w, h)
		cc := req(ui.RoleButton, locales.PlayerCaptions(), w, h)
		fsR := req(ui.RoleButton, locales.PlayerFullscreen(), w, h)
		if vol.W < 24 || rep.Y+rep.H > mute.Y+0.5 || overlaps(mute, vol) || overlaps(vol, cc) || overlaps(cc, fsR) {
			t.Errorf("%.0f: bad compact layout vol=%+v rep=%+v mute=%+v cc=%+v fs=%+v", w, vol, rep, mute, cc, fsR)
		}
		if cue, ok := tt.Find("Cinema narrow subtitle"); !ok || cue.Y+cue.H > seek.Y+0.5 {
			t.Errorf("%.0f: subtitle missing or overlaps seek: cue=%+v seek=%+v", w, cue, seek)
		}
	}
	wake(390, 844)
	for _, lbl := range []string{locales.PlayerMute(), locales.PlayerShuffle(), locales.PlayerRepeat(), locales.PlayerFullscreen()} {
		if err := tt.Click(lbl); err != nil {
			t.Fatalf("narrow click %q: %v", lbl, err)
		}
		tt.Frame()
	}
	// The deck debounces rapid fullscreen clicks. Check both the duplicate
	// and a new user action once the transition has settled.
	if err := tt.Click(locales.PlayerExitFullscreen()); err != nil || fs != 1 || !p.Fullscreen.Peek() {
		t.Fatalf("duplicate fullscreen click: err=%v, toggles=%d, fullscreen=%v", err, fs, p.Fullscreen.Peek())
	}
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click(locales.PlayerExitFullscreen()); err != nil || p.Fullscreen.Peek() {
		t.Fatalf("exit fullscreen: err=%v, toggles=%d, fullscreen=%v", err, fs, p.Fullscreen.Peek())
	}
	tt.Frame()
	if err := tt.Click(locales.PlayerCaptions()); err != nil || tt.Click("Japanese") != nil {
		t.Fatal("narrow captions selection failed")
	}
	tt.Frame()
	if fs != 2 || !slices.Equal(cmds, []string{"volume", "shuffle", "repeat"}) || sub != "ja" {
		t.Fatalf("narrow interactions failed: fs=%d cmds=%v sub=%q", fs, cmds, sub)
	}
	if err := tt.Click(locales.PlayerQueue()); err != nil {
		t.Fatal(err)
	}
	for _, w := range []float32{390, 540} {
		wake(w, 844)
		assertNoHorizontalOverflowAccess(t, tt, fmt.Sprintf("narrow-q-%.0f", w), w)
		if info, ok := tt.AccessByRole(ui.RoleSlider, locales.PlayerSeek()); ok && !info.Offscreen {
			t.Errorf("%.0f: capsule stayed exposed behind narrow queue overlay", w)
		}
		if _, ok := tt.Find("Next Video In Queue"); !ok {
			t.Fatalf("%.0f: missing narrow queue row", w)
		}
	}
	if err := tt.Click(locales.PlayerQueue()); err != nil {
		t.Fatal(err)
	}
	mobileSettleFrames(tt, 5)
	if p.Pane.Peek() == queuePane {
		t.Fatal("top-bar queue toggle did not close narrow overlay")
	}
	p.SelectPane(queuePane)
	for _, w := range []float32{700, 1280} {
		wake(w, 800)
		qItem, _ := tt.Find("Next Video In Queue")
		if fsR := req(ui.RoleButton, locales.PlayerFullscreen(), w, 800); fsR.X+fsR.W > qItem.X-4 {
			t.Errorf("%.0f: split capsule overlaps queue drawer: fs=%+v q=%+v", w, fsR, qItem)
		}
	}
	p.TogglePane(closedPane)
	wake(1280, 800)
	if got := req(ui.RoleButton, locales.PlayerFullscreen(), 1280, 800); math.Abs(float64(got.X-deskFS.X)) > 0.5 || math.Abs(float64(got.Y-deskFS.Y)) > 0.5 {
		t.Errorf("desktop geometry drifted after resize: want %+v got %+v", deskFS, got)
	}
	for _, lang := range locales.Supported {
		t.Run(lang, func(t *testing.T) {
			setTestLocale(t, lang)
			switched = ""
			p.VideoStreams.Set(streams)
			p.VideoStreamID.Set("local")
			p.VideoQuality.Set("local")
			p.VideoFallbackReason.Set("")
			tt.SetLocale(lang)
			wake(360, 800)
			if err := tt.Click(locales.PlayerVideoQuality()); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			assertNoHorizontalOverflowAccess(t, tt, lang+"/outer", 360)
			if err := tt.Click(locales.PlayerMoreCodecs()); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			assertNoHorizontalOverflowAccess(t, tt, lang+"/more", 360)
			if err := tt.Click("4K"); err != nil || switched != "hls:2160-hevc" {
				t.Fatalf("[%s] 4K select in More failed: sw=%q err=%v", lang, switched, err)
			}
			p.VideoStreams.Set(nil)
			p.VideoStreamID.Set("")
			p.VideoQuality.Set("preview")
			p.VideoFallbackReason.Set("account")
			tt.Frame()
			assertNoHorizontalOverflowAccess(t, tt, lang+"/preview-pill", 360)
			if err := tt.Click(locales.PlayerVideoQuality()); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			assertNoHorizontalOverflowAccess(t, tt, lang+"/preview-menu", 360)
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
		})
	}
}
