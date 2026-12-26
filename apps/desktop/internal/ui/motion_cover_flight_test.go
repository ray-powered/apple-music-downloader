package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/motion"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/textmorph"
	"amdl/internal/client"
	"amdl/internal/domain"
)

type solidVideo struct {
	c color.RGBA
}

func (v solidVideo) Next() (ui.VideoFrame, error) {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			img.SetRGBA(x, y, v.c)
		}
	}
	return ui.VideoFrame{Image: img, Duration: 16 * time.Millisecond}, nil
}

func (solidVideo) Rewind() error { return nil }

func encodeSolidPNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

// Browser playback uses the in-memory cache and has no filesystem.
func motionCoverTestDir(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "js" {
		return ""
	}
	return t.TempDir()
}

func setupMotionAlbumSearchApp(t *testing.T) (*App, *ui.Tester, client.SearchHit, ui.Rect, *ui.VideoPlayer) {
	t.Helper()

	stillBlue := color.RGBA{R: 24, G: 96, B: 232, A: 255}
	videoRed := color.RGBA{R: 236, G: 44, B: 32, A: 255}
	stillPNG := encodeSolidPNG(t, stillBlue)

	a, _ := newTestApp(remoteSettings())
	a.Theme = "dark"
	a.PageMotion = true
	a.FlatBackdrop = true

	artPost := make(chan func(), 32)
	a.Art = artwork.NewWith(func(fn func()) {
		artPost <- fn
	}, staticArtRT{data: stillPNG})
	a.Motion = motion.New(func(fn func()) {
		fn()
	}, motionCoverTestDir(t), nil)
	t.Cleanup(func() { a.Motion.Close() })

	const artURL = "https://art.test/motion-collapse/{w}x{h}bb.png"
	const motionURL = "https://mvod.test/motion-collapse/master.m3u8"

	alb := client.SearchHit{
		Type: "album", ID: "alb-motion-1", Name: "月に向かって撃て", ArtistName: "Hoshimachi Suisei",
		URL:            "https://music.apple.com/jp/album/tsuki/alb-motion-1",
		ArtworkURL:     artURL,
		ArtworkBgColor: "102030",
	}
	a.Screen = ScreenHome
	a.Store.SetOmniText("suisei")
	a.Store.WantSearch("suisei")
	a.Store.Search.Status = store.SearchReady
	a.Store.Search.Result = &client.SearchResult{
		Albums: &client.HitGroup{Items: []client.SearchHit{alb}},
	}
	a.Sync()

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.SetScale(1)
	tt.SetDark(true)
	tt.Frame()

	player, err := ui.NewVideoPlayer(solidVideo{c: videoRed})
	if err != nil {
		t.Fatalf("new video player: %v", err)
	}
	t.Cleanup(func() { player.Close() })

	waitSearchCover(t, a, tt, alb, artPost)
	a.Motion.Seed(motionURL, 2*pageCover, player)
	a.Sync()
	for range 8 {
		tt.Advance(25 * time.Millisecond)
	}

	from := "hit:" + a.hitKey(alb)
	var srcRect ui.Rect
	for _, reg := range a.fly.sources {
		if reg.part == partCover && reg.from == from && reg.el.Valid() {
			srcRect = reg.el.Bounds()
			break
		}
	}
	if srcRect.W <= 0 || srcRect.H <= 0 {
		t.Fatalf("source search card rect invalid: %+v", srcRect)
	}

	return a, tt, alb, srcRect, player
}

func openMotionAlbumAndSettle(t *testing.T, a *App, tt *ui.Tester, alb client.SearchHit) {
	t.Helper()
	const motionURL = "https://mvod.test/motion-collapse/master.m3u8"
	a.openingFrom("hit:" + a.hitKey(alb))
	a.OpenAlbum(alb)
	a.Store.Search.Album.Status = store.SearchReady
	a.Store.Search.Album.Album = client.Album{
		ID:               alb.ID,
		Title:            alb.Name,
		ArtistName:       alb.ArtistName,
		ArtworkURL:       alb.ArtworkURL,
		ArtworkBgColor:   alb.ArtworkBgColor,
		MotionArtworkURL: motionURL,
	}
	a.Sync()
	for range 40 {
		tt.Advance(25 * time.Millisecond)
		if !a.fly.moving {
			break
		}
	}
	if a.fly.moving || a.Screen != ScreenAlbum {
		t.Fatalf("album open did not settle: screen=%v moving=%v q=%.3f", a.Screen, a.fly.moving, a.fly.q)
	}
	// Let coverSwap complete so the motion video is at full opacity.
	tt.Advance(600 * time.Millisecond)
}

func sampleFlyingCoverCenter(tb testing.TB, a *App, tt *ui.Tester, fallback ui.Rect) color.RGBA {
	tb.Helper()
	center := flyingCoverCenter(a, fallback)
	return testImage(tb, tt).RGBAAt(center.X, center.Y)
}

func flyingCoverCenter(a *App, fallback ui.Rect) image.Point {
	var r ui.Rect
	if a.fly.moving && a.fly.src[partCover].Ok && a.fly.cover.W > 0 {
		t := textmorph.Unit(a.fly.lead())
		src := a.fly.src[partCover].Box
		dst := a.fly.cover
		r = ui.Rect{
			X: textmorph.Lerp(src.X, dst.X, t),
			Y: textmorph.Lerp(src.Y, dst.Y, t),
			W: textmorph.Lerp(src.W, dst.W, t),
			H: textmorph.Lerp(src.H, dst.H, t),
		}
	} else {
		r = fallback
	}
	cx := int(math.Round(float64(r.X + r.W/2)))
	cy := int(math.Round(float64(r.Y + r.H/2)))
	return image.Pt(cx, cy)
}

// TestMotionCoverCrossfadesToStaticCardOnCollapseAndReopen verifies that a
// playing motion cover smoothly crossfades back to its static still before
// landing on a static search card (zero landing hard cut), and symmetrically
// crossfades back in when reopened from that static card while cached.
func TestMotionCoverCrossfadesToStaticCardOnCollapseAndReopen(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, tt, alb, srcRect, _ := setupMotionAlbumSearchApp(t)
	openMotionAlbumAndSettle(t, a, tt, alb)

	dstRect := a.fly.coverEl.Bounds()
	if dstRect.W <= 0 {
		t.Fatalf("album cover bounds invalid: %+v", dstRect)
	}
	before := testImage(t, tt).RGBAAt(int(dstRect.X+dstRect.W/2), int(dstRect.Y+dstRect.H/2))
	if before.R < 200 || before.B > 60 {
		t.Fatalf("settled album cover pixel = %v, want full red motion video", before)
	}

	// Trigger collapse back to search results.
	a.Back()
	a.Sync()

	sawBlended := false
	var lastMovingPx color.RGBA
	hasLastMoving := false
	for range 60 {
		tt.Advance(16 * time.Millisecond)
		if !a.fly.moving {
			break
		}
		px := sampleFlyingCoverCenter(t, a, tt, srcRect)
		if px.R > 60 && px.R < 190 && px.B > 60 && px.B < 190 {
			sawBlended = true
		}
		lastMovingPx = px
		hasLastMoving = true
	}
	if a.fly.moving {
		t.Fatalf("collapse flight did not settle: q=%.3f", a.fly.q)
	}
	if !sawBlended {
		t.Fatalf("collapse flight never showed an intermediate video-to-still crossfade frame")
	}
	if !hasLastMoving {
		t.Fatalf("collapse flight recorded no moving frames")
	}
	landedPx := testImage(t, tt).RGBAAt(int(srcRect.X+srcRect.W/2), int(srcRect.Y+srcRect.H/2))
	if landedPx.B < 200 || landedPx.R > 50 {
		t.Fatalf("landed static card pixel = %v, want blue still", landedPx)
	}
	diffR := math.Abs(float64(int(lastMovingPx.R) - int(landedPx.R)))
	diffG := math.Abs(float64(int(lastMovingPx.G) - int(landedPx.G)))
	diffB := math.Abs(float64(int(lastMovingPx.B) - int(landedPx.B)))
	if diffR > 15 || diffG > 15 || diffB > 15 {
		t.Fatalf("hard cut at landing handoff: lastMoving=%v landed=%v (delta R=%.0f G=%.0f B=%.0f)", lastMovingPx, landedPx, diffR, diffG, diffB)
	}

	// Reopen the same album while the motion player is still cached and ready:
	// the takeoff frame must start on the static still and smoothly crossfade
	// into the motion video rather than popping immediately on frame 0.
	a.openingFrom("hit:" + a.hitKey(alb))
	a.OpenAlbum(alb)
	a.Store.Search.Album.Status = store.SearchReady
	a.Store.Search.Album.Album = client.Album{
		ID:               alb.ID,
		Title:            alb.Name,
		ArtistName:       alb.ArtistName,
		ArtworkURL:       alb.ArtworkURL,
		ArtworkBgColor:   alb.ArtworkBgColor,
		MotionArtworkURL: "https://mvod.test/motion-collapse/master.m3u8",
	}
	a.Sync()

	checkedTakeoff := false
	sawOpenBlend := false
	for range 60 {
		tt.Advance(16 * time.Millisecond)
		if !a.fly.moving {
			break
		}
		if !a.fly.ready {
			continue
		}
		px := sampleFlyingCoverCenter(t, a, tt, srcRect)
		if !checkedTakeoff && a.fly.q < 0.08 {
			checkedTakeoff = true
			if px.R > 60 || px.B < 180 {
				t.Fatalf("reopen takeoff frame (q=%.3f) pixel = %v, want blue still without hard cut to video", a.fly.q, px)
			}
		}
		if px.R > 60 && px.R < 190 && px.B > 60 && px.B < 190 {
			sawOpenBlend = true
		}
	}
	if !sawOpenBlend {
		t.Fatalf("cached reopen flight never showed an intermediate still-to-video crossfade frame")
	}
	finalPx := testImage(t, tt).RGBAAt(int(dstRect.X+dstRect.W/2), int(dstRect.Y+dstRect.H/2))
	if finalPx.R < 200 || finalPx.B > 60 {
		t.Fatalf("reopened album cover pixel = %v, want full red motion video", finalPx)
	}
}

// TestMotionCoverMidFlightReopenContinuesSmoothly verifies that reversing a
// collapse mid-flight via reopen() keeps the motion cover opacity continuous
// without any abrupt jump and settles back to full video.
func TestMotionCoverMidFlightReopenContinuesSmoothly(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, tt, alb, srcRect, _ := setupMotionAlbumSearchApp(t)
	openMotionAlbumAndSettle(t, a, tt, alb)
	dstRect := a.fly.coverEl.Bounds()

	a.Back()
	a.Sync()

	var preReverseFade float32
	for range 30 {
		tt.Advance(16 * time.Millisecond)
		if a.fly.moving && a.fly.q > 0.25 && a.fly.q < 0.70 {
			_, _, _, _, preReverseFade, _ = a.flyCover()
			break
		}
	}
	if preReverseFade <= 0.1 || preReverseFade >= 0.9 {
		t.Fatalf("expected mid-collapse fade in (0.1, 0.9), got %.3f (q=%.3f)", preReverseFade, a.fly.q)
	}
	sample := func() *image.RGBA {
		center := flyingCoverCenter(a, srcRect)
		return captureForPixelCheck(t, tt, image.Rectangle{Min: center, Max: center.Add(image.Pt(1, 1))})
	}
	before := sample()

	a.reopen()
	a.Sync()
	tt.Advance(16 * time.Millisecond)
	_, _, _, _, postReverseFade, _ := a.flyCover()
	after := sample()
	if !a.fly.moving || a.fly.out || a.Screen != ScreenAlbum {
		t.Fatalf("reopen did not reverse the active flight: moving=%v out=%v screen=%v", a.fly.moving, a.fly.out, a.Screen)
	}
	if math.Abs(float64(postReverseFade-preReverseFade)) > 0.25 {
		t.Fatalf("mid-flight reopen jumped videoFade from %.3f to %.3f", preReverseFade, postReverseFade)
	}

	for range 40 {
		tt.Advance(25 * time.Millisecond)
		if !a.fly.moving {
			break
		}
	}
	if a.fly.moving || a.fly.q != 1 || a.Screen != ScreenAlbum || a.Store.Search.Album.ID != alb.ID {
		t.Fatalf("mid-flight reopen did not settle on album: screen=%v moving=%v q=%.3f", a.Screen, a.fly.moving, a.fly.q)
	}
	tt.Advance(600 * time.Millisecond)
	t.Run("cover-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		prePx := before.RGBAAt(before.Rect.Min.X, before.Rect.Min.Y)
		postPx := after.RGBAAt(after.Rect.Min.X, after.Rect.Min.Y)
		if math.Abs(float64(int(postPx.R)-int(prePx.R))) > 65 {
			t.Fatalf("mid-flight reopen jumped cover pixel from %v to %v", prePx, postPx)
		}
		finalPx := testPixel(t, tt, int(dstRect.X+dstRect.W/2), int(dstRect.Y+dstRect.H/2))
		if finalPx.R < 200 || finalPx.B > 60 {
			t.Fatalf("settled reopened album pixel = %v, want full red motion video", finalPx)
		}
	})
}

// TestMotionCoverQueueHeroFlightMatchesSourceVideoState verifies that flying
// back to a non-compact queue hero (which plays the same motion cover) keeps
// VideoFadeOut at 0 throughout the flight, whereas flying back to a compact
// queue hero (which renders a static cover) crossfades smoothly to the still.
func TestMotionCoverQueueHeroFlightMatchesSourceVideoState(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	for _, tc := range []struct {
		name         string
		width        float32
		wantFadePeak bool
	}{
		{name: "wide-hero-keeps-video", width: 1280, wantFadePeak: false},
		{name: "compact-hero-crossfades", width: 720, wantFadePeak: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stillBlue := color.RGBA{R: 24, G: 96, B: 232, A: 255}
			videoRed := color.RGBA{R: 236, G: 44, B: 32, A: 255}
			stillPNG := encodeSolidPNG(t, stillBlue)

			const artURL = "https://art.test/hero-motion/{w}x{h}bb.png"
			const motionURL = "https://mvod.test/hero-motion/master.m3u8"

			j := domain.Job{
				ID:               "job-motion-hero",
				Title:            "月に向かって撃て",
				ArtistName:       "Hoshimachi Suisei",
				Storefront:       "jp",
				Type:             "album",
				Status:           domain.JobCompleted,
				TotalItems:       3,
				CompletedItems:   3,
				ArtworkURL:       artURL,
				ArtworkBgColor:   "102030",
				MotionArtworkURL: motionURL,
			}

			a, _ := newTestApp(remoteSettings())
			a.Theme = "dark"
			a.PageMotion = true
			a.FlatBackdrop = true
			a.Screen = ScreenQueue

			artPost := make(chan func(), 32)
			a.Art = artwork.NewWith(func(fn func()) {
				artPost <- fn
			}, staticArtRT{data: stillPNG})
			a.Motion = motion.New(func(fn func()) {
				fn()
			}, motionCoverTestDir(t), nil)
			defer a.Motion.Close()

			tt := ui.NewTester(a.View, tc.width, 800)
			defer tt.Close()
			tt.SetScale(1)
			tt.SetDark(true)

			player, err := ui.NewVideoPlayer(solidVideo{c: videoRed})
			if err != nil {
				t.Fatalf("new video player: %v", err)
			}
			defer player.Close()
			a.Motion.Seed(motionURL, 2*pageCover, player)
			a.Store.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{j}})
			a.Sync()
			tt.Frame()

			deadline := time.After(2 * time.Second)
			size := heroCover
			if a.heroCompact() {
				size = heroCoverCompact
			}
			for a.Art.Peek(artURL, 2*size) == nil {
				select {
				case fn := <-artPost:
					fn()
					a.Sync()
					tt.Frame()
				case <-deadline:
					t.Fatal("timed out waiting for hero artwork decode")
				}
			}
			tt.Advance(600 * time.Millisecond)

			a.openingFrom(heroFrom(a.Store.Job(j.ID)))
			a.OpenJob(j.ID)
			a.Sync()
			for range 40 {
				tt.Advance(25 * time.Millisecond)
				if !a.fly.moving {
					break
				}
			}
			if a.fly.moving || a.Screen != ScreenAlbum {
				t.Fatalf("hero open did not settle: screen=%v moving=%v", a.Screen, a.fly.moving)
			}
			tt.Advance(600 * time.Millisecond)

			a.Back()
			a.Sync()

			var maxFade float32
			samples := 0
			for range 60 {
				tt.Advance(16 * time.Millisecond)
				if !a.fly.moving {
					break
				}
				samples++
				_, _, _, _, vf, _ := a.flyCover()
				if vf > maxFade {
					maxFade = vf
				}
			}
			if samples < 2 || a.fly.moving || a.Screen != ScreenQueue {
				t.Fatalf("hero collapse sampled %d frames, ended on screen %v at q=%.3f", samples, a.Screen, a.fly.q)
			}
			if tc.wantFadePeak && maxFade < 0.9 {
				t.Fatalf("compact hero collapse max videoFade = %.3f, want >= 0.9", maxFade)
			}
			if !tc.wantFadePeak && maxFade > 0.001 {
				t.Fatalf("wide hero collapse faded motion cover (max videoFade = %.3f), want 0", maxFade)
			}
		})
	}
}
