//go:build !js

package ui

import (
	"context"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/motion"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

func TestPlaybackMiniUsesTilePixelsOnFirstFrame(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	th := testkit.NewThread(t)
	a.Art = artwork.NewWith(th.Post, staticArtRT{encodeSolidPNG(t, color.RGBA{R: 240, G: 20, B: 30, A: 255})})
	const cover = "https://art.test/album/{w}x{h}bb.png"
	tile, release := a.Art.Hold(cover, 400)
	defer release()
	th.Until(func() bool { return tile.Peek() != nil })
	p := NewPlayback()
	a.Player = p
	p.Begin([]listening.Track{{ID: "1"}}, listening.Start{})
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Advance(time.Second)
	p.Begin([]listening.Track{{ID: "2", Cover: cover}}, listening.Start{})
	// Don't deliver the separate mini artwork request or advance animations.
	tt.Frame()
	center := p.Origin.Bounds().Center()
	if px := testImage(t, tt).RGBAAt(int(center.X), int(center.Y)); px.R < 200 || px.B > 60 {
		t.Fatalf("first mini frame didn't reuse the tile: %v", px)
	}
}

func TestPlaybackCoverShadowFadesWithoutSteps(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen, a.NoMotion = ScreenHome, true
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Begin([]listening.Track{{ID: "101", Background: "#413b4c"}}, listening.Start{})
	p.Update(listening.Status{ID: "101", Playing: true, Duration: time.Minute})
	p.Expanded.Set(true)
	tt := ui.NewTester(a.View, 1120, 720)
	defer tt.Close()
	tt.SetScale(1)
	tt.Advance(time.Second)
	cover, ok := tt.Find(locales.AlbumArtworkLabel())
	if !ok {
		t.Fatal("missing artwork")
	}
	// Moving the cover to the center exposes the same patch of the still
	// background. Average each column so that a dithered step is fractional.
	profile := func() [][3]float64 {
		img := testImage(t, tt)
		cols := make([][3]float64, int(cover.W/4))
		y := int(cover.Center().Y)
		for i := range cols {
			x := int(cover.X) - 1 - i
			for row := y - 32; row < y+32; row++ {
				c := img.RGBAAt(x, row)
				cols[i][0] += float64(c.R) / 64
				cols[i][1] += float64(c.G) / 64
				cols[i][2] += float64(c.B) / 64
			}
		}
		return cols
	}
	shaded := profile()
	p.TogglePane(lyricsPane)
	tt.Advance(time.Second)
	bare := profile()
	for ch := range 3 {
		near := bare[0][ch] - shaded[0][ch]
		peak, prev := 0.0, near
		for i := range shaded {
			loss := bare[i][ch] - shaded[i][ch]
			peak = max(peak, math.Abs(loss-prev))
			prev = loss
		}
		if near < 4 || math.Abs(prev) > 1 || peak > .6 {
			t.Errorf("channel %d shadow darkening %.2f to %.2f, largest adjacent step %.2f", ch, near, prev, peak)
		}
	}
}

func TestPlaybackDeckShowsAlbumVideoInBothLayouts(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenHome
	a.Motion = motion.New(func(fn func()) { fn() }, t.TempDir(), nil)
	defer a.Motion.Close()
	const master = "https://mvod.test/album/master.m3u8"
	video, err := ui.NewVideoPlayer(solidVideo{c: color.RGBA{R: 238, G: 24, B: 32, A: 255}})
	if err != nil {
		t.Fatal(err)
	}
	a.Motion.Seed(master, 2*pageCover, video)
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Play = p.Begin
	page := &a.Store.Search.Album
	page.Status = store.SearchReady
	page.Hit = client.SearchHit{Type: "album", ID: "100"}
	page.Album = client.Album{MotionArtworkURL: master, Tracks: []client.AlbumTrack{{ID: "201", Name: "One"}}}
	a.playAlbum(0)
	p.Update(listening.Status{ID: "201", Playing: true, Duration: time.Minute})
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Advance(time.Second)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want bool) {
		t.Helper()
		tt.Advance(time.Second)
		bounds, ok := tt.Find(locales.AlbumArtworkLabel())
		if !ok {
			t.Fatal("missing cover")
		}
		px := sampleFlyingCoverCenter(t, a, tt, bounds)
		if red := px.R > 190 && px.G < 70 && px.B < 80; red != want {
			t.Fatalf("cover at %+v = %v, want video %t", bounds, px, want)
		}
	}
	click(locales.PlayerNow())
	check(true)
	click(locales.PlayerLyrics())
	check(true)
	tt.SetReduceMotion(true)
	check(false)
	tt.SetReduceMotion(false)
	check(true)
	// The catalog switch also controls video URLs already in the queue.
	for _, enabled := range []bool{false, true} {
		a.Store.Config.Values = map[string]any{"catalog": map[string]any{"motion_artwork_enabled": enabled}}
		a.Sync()
		check(enabled)
	}
	// A playlist's own video must not replace the next song's artwork.
	page.Hit.Type = "playlist"
	page.Album.Tracks[0].ID = "202"
	a.playAlbum(0)
	check(false)
}

func TestPlaybackMotionFollowsOnlyVisibleSong(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenHome
	a.Motion = motion.New(func(fn func()) { fn() }, t.TempDir(), nil)
	defer a.Motion.Close()
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	type request struct {
		song string
		ctx  context.Context
	}
	started := make(chan request, 5)
	p.SongMotion = func(ctx context.Context, sf, id string) string {
		started <- request{sf + "/" + id, ctx}
		<-ctx.Done()
		return ""
	}
	p.Begin([]listening.Track{{ID: "101", Storefront: "jp"}, {ID: "102", Storefront: "jp"}}, listening.Start{})
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Advance(time.Second)
	tt.SetReduceMotion(true)
	p.Expanded.Set(true)
	tt.Advance(time.Second)
	select {
	case r := <-started:
		t.Fatalf("lookup while hidden or reduced: %v", r.song)
	default:
	}
	await := func(want string) context.Context {
		t.Helper()
		select {
		case r := <-started:
			if r.song != want {
				t.Fatalf("lookup %s, want %s", r.song, want)
			}
			return r.ctx
		case <-time.After(2 * time.Second):
			t.Fatalf("no lookup for %s", want)
			return nil
		}
	}
	tt.SetReduceMotion(false)
	tt.Frame()
	first := await("jp/101")
	p.Update(listening.Status{ID: "102", Index: 1, Playing: true})
	tt.Frame()
	second := await("jp/102")
	if first.Err() == nil || second.Err() != nil {
		t.Fatal("changing songs did not replace the previous read")
	}
	p.Expanded.Set(false)
	tt.Advance(time.Second)
	if second.Err() == nil {
		t.Fatal("closed player retained a catalog request")
	}
}
