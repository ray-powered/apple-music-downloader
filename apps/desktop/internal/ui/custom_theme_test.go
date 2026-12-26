package ui

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	wallpaperui "amdl/apps/desktop/internal/ui/wallpaper"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
	"amdl/internal/themes"
)

func TestCustomThemeLiveSwitchAndWallpaperRender(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, run := demoApp(t)
	run(func() bool { return a.Store.Loaded })
	a.Theme = "dark"

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	a.GoSettings("appearance")
	tt.Frame()

	sampleGround := func() color.RGBA {
		img := testImage(t, tt)
		return img.RGBAAt(1270, 20)
	}

	defPx := sampleGround()
	if defPx.R > 35 || defPx.G > 35 || defPx.B > 45 {
		t.Fatalf("default dark ground pixel = %v, want near #111219", defPx)
	}

	// Switch to OLED pure black and verify instant repaint.
	a.Store.SetActiveTheme(themes.Selection{ThemeID: "oled"})
	a.SyncStore()
	tt.Frame()
	oledPx := sampleGround()
	if oledPx.R > 3 || oledPx.G > 3 || oledPx.B > 3 {
		t.Fatalf("oled dark ground pixel = %v, want pure black", oledPx)
	}

	// Switch to Warm Vinyl (warm espresso #161311) and verify repaint.
	a.Store.SetActiveTheme(themes.Selection{ThemeID: "warm-vinyl"})
	a.SyncStore()
	tt.Frame()
	vinylPx := sampleGround()
	if int(vinylPx.R)-int(oledPx.R) <= 12 {
		t.Fatalf("warm-vinyl dark ground pixel = %v, expected warmer espresso than oled %v", vinylPx, oledPx)
	}

	// Open Theme Studio, upload a solid bright green PNG wallpaper, and verify
	// live wallpaper rendering + dimming + clean cancel revert.
	a.openThemeEditor(BuiltinThemeByID("default"), false, a.uiCtx())
	tt.Frame()

	var buf bytes.Buffer
	wallImg := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			wallImg.SetRGBA(x, y, color.RGBA{R: 20, G: 220, B: 60, A: 255})
		}
	}
	if err := png.Encode(&buf, wallImg); err != nil {
		t.Fatal(err)
	}
	uploaded := false
	var assetID string
	a.Store.UploadThemeAsset("image/png", buf.Bytes(), func(meta themes.AssetMeta, err error) {
		if err != nil {
			t.Errorf("UploadThemeAsset failed: %v", err)
		}
		assetID = meta.AssetID
		uploaded = true
	})
	run(func() bool { return uploaded })
	if assetID == "" {
		t.Fatal("UploadThemeAsset returned empty assetID")
	}

	blur := float32(0)
	dim := float32(0.20)
	ed := a.ensureThemeEditor()
	ed.draft.Background = &themes.Background{
		Mode:    "image",
		AssetID: assetID,
		Blur:    &blur,
		Dim:     &dim,
	}
	if a.wallpapers == nil {
		a.wallpapers = wallpaperui.NewCache()
	}
	if _, err := a.wallpapers.PutBytes(a.Store.ThemeAssetURL(assetID), buf.Bytes()); err != nil {
		t.Fatalf("putBytes: %v", err)
	}
	bumpSignal(a.sig.revThemeDraft)
	bumpSignal(a.sig.revWallpaper)
	tt.Advance(20 * time.Millisecond)
	tt.Frame()

	wallPx := sampleGround()
	if wallPx.G < 100 {
		t.Fatalf("wallpaper ground pixel = %v, expected green wallpaper visible through dim veil", wallPx)
	}

	// Cancelling the studio restores the saved Nord theme ground.
	a.closeThemeEditor()
	tt.Advance(20 * time.Millisecond)
	tt.Frame()
	revertedPx := sampleGround()
	if revertedPx.G > 80 {
		t.Fatalf("after cancel, ground pixel = %v, expected wallpaper removed", revertedPx)
	}
}

func TestCustomWallpaperPreservedAcrossAlbumGrowHeroFlightAndAlbumGlass(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, run := demoApp(t)
	run(func() bool { return a.Store.Loaded })
	a.Theme = "dark"
	a.PageMotion = true
	a.FlatBackdrop = false

	// Build a bright cyan-blue wallpaper so wallpaper visibility vs solid ground is unmistakable.
	var buf bytes.Buffer
	wallImg := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			wallImg.SetRGBA(x, y, color.RGBA{R: 30, G: 185, B: 255, A: 255})
		}
	}
	if err := png.Encode(&buf, wallImg); err != nil {
		t.Fatal(err)
	}
	var assetID string
	uploaded := false
	a.Store.UploadThemeAsset("image/png", buf.Bytes(), func(meta themes.AssetMeta, err error) {
		if err != nil {
			t.Errorf("UploadThemeAsset: %v", err)
		}
		assetID = meta.AssetID
		uploaded = true
	})
	run(func() bool { return uploaded })
	if assetID == "" {
		t.Fatal("UploadThemeAsset returned empty assetID")
	}
	a.wallpapers = wallpaperui.NewCache()
	if _, err := a.wallpapers.PutBytes(a.Store.ThemeAssetURL(assetID), buf.Bytes()); err != nil {
		t.Fatalf("putBytes: %v", err)
	}

	blur0 := float32(0)
	dim15 := float32(0.15)
	card65 := float32(0.65)
	custom := themes.Theme{
		Version: 1, ID: "custom-wall-test", Name: "Custom Wall Test",
		Backdrop: "adaptive", SidebarMaterial: "solid",
		Dark:  &themes.Colors{Ground: "#12101a", Surface: "#1b1826", Fg: "#f5f2fc", Muted: "#b3acc9", Accent: "#f472b6"},
		Light: &themes.Colors{Ground: "#faf7fc", Surface: "#ffffff", Fg: "#1d1626", Muted: "#675c78", Accent: "#c93068"},
		Background: &themes.Background{
			Mode: "image", AssetID: assetID, Blur: &blur0, Dim: &dim15, CardOpacity: &card65,
		},
	}
	saved := false
	a.Store.SaveCustomTheme(custom, true, func(_ themes.Theme, err error) {
		if err != nil {
			t.Errorf("SaveCustomTheme: %v", err)
		}
		saved = true
	})
	run(func() bool { return saved })

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)

	// 1. Queue with adaptive backdrop over custom wallpaper must stay clearly blue (not buried).
	a.Go(ScreenQueue)
	run(func() bool { return len(a.Store.Jobs) > 1 })
	for range 20 {
		tt.Advance(16 * time.Millisecond)
	}
	panel := image.Rect(892, 142, 908, 508)
	t.Run("queue-pixels", func(t *testing.T) {
		queueImg := testRegion(t, tt, panel)
		qTop := queueImg.RGBAAt(900, 150)
		qBot := queueImg.RGBAAt(900, 500)
		if qTop.B < 140 || qBot.B < 180 {
			t.Fatalf("Queue wallpaper buried under adaptive backdrop: top=%v bot=%v", qTop, qBot)
		}
	})

	// 2. A wallpaper keeps the same stage beneath the row and hero flights.
	hero := a.heroJob()
	if hero == nil {
		t.Fatal("expected heroJob on demo Queue")
	}
	var rowJob *store.Job
	for _, j := range a.Store.Jobs {
		if j != nil && j.ID != hero.ID {
			rowJob = j
			break
		}
	}
	if rowJob == nil {
		t.Fatal("expected a non-hero job in demo Queue")
	}
	checkLanding := func(screen Screen, job string, q float32) {
		t.Helper()
		if a.Screen != screen || a.Store.DetailID != job || a.fly.moving || a.fly.q != q {
			t.Fatalf("wanted screen=%v job=%q q=%.0f, got screen=%v job=%q q=%.3f moving=%v", screen, job, q, a.Screen, a.Store.DetailID, a.fly.q, a.fly.moving)
		}
	}
	open := func(from, job string, sample func()) {
		t.Helper()
		a.openingFrom(from)
		a.OpenJob(job)
		sawCover := false
		for range 45 {
			tt.Advance(16 * time.Millisecond)
			f := &a.fly
			if f.moving && f.ready && f.from == from && f.paired[partCover] == flies && f.q > 0 && f.q < 1 {
				sawCover = true
			}
			if sample != nil {
				sample()
			}
		}
		if !sawCover {
			t.Fatalf("did not observe cover flight from %q", from)
		}
		checkLanding(ScreenAlbum, job, 1)
	}
	back := func() {
		t.Helper()
		for range 45 {
			tt.Advance(16 * time.Millisecond)
		}
		checkLanding(ScreenQueue, "", 0)
	}
	open("row:"+rowJob.ID, rowJob.ID, nil)
	t.Run("row-pixels", func(t *testing.T) {
		img := testRegion(t, tt, panel)
		top, bot := img.RGBAAt(900, 150), img.RGBAAt(900, 500)
		if top.B < 130 || bot.B < 100 {
			t.Fatalf("album opened from row lost wallpaper: top=%v bot=%v", top, bot)
		}
	})
	a.Back()
	back()
	t.Run("row-back-pixels", func(t *testing.T) {
		if px := testPixel(t, tt, 900, 500); px.B < 180 {
			t.Fatalf("Queue after Album(row) Back lost wallpaper: %v", px)
		}
	})

	// 3. The lower panel must not flash black in flight or on the first frame of Back.
	lowerPanel := func() *image.RGBA {
		return captureForPixelCheck(t, tt, image.Rect(892, 492, 908, 508))
	}
	var frames []*image.RGBA
	open(heroFrom(hero), hero.ID, func() { frames = append(frames, lowerPanel()) })
	if len(frames) == 0 {
		t.Fatal("missing Queue hero flight samples")
	}
	a.Back()
	tt.Advance(16 * time.Millisecond)
	firstBack := lowerPanel()
	back()
	t.Run("hero-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		settled := frames[len(frames)-1].RGBAAt(900, 500)
		if settled.B < 100 {
			t.Fatalf("Album(hero) settled lower panel lost wallpaper: %v", settled)
		}
		for i, frame := range frames {
			if px := frame.RGBAAt(900, 500); int(settled.B)-int(px.B) > 15 {
				t.Fatalf("Album(hero) frame %d flashed darker (%v) than settled (%v)", i, px, settled)
			}
		}
		if px := firstBack.RGBAAt(900, 500); int(settled.B)-int(px.B) > 15 {
			t.Fatalf("Album(hero) Back frame 0 flashed darker (%v) than settled (%v)", px, settled)
		}
	})

	// 4. Album Glass ("album" mode) must reactively render cover artwork on Queue
	// once decoded asynchronously through a.Art.Hold and smoothly crossfade when
	// switching to another album cover and back to a cached one.
	encodeSolid := func(c color.RGBA) []byte {
		var b bytes.Buffer
		im := image.NewRGBA(image.Rect(0, 0, 64, 64))
		for y := range 64 {
			for x := range 64 {
				im.SetRGBA(x, y, c)
			}
		}
		if err := png.Encode(&b, im); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	redPNG := encodeSolid(color.RGBA{R: 250, G: 40, B: 30, A: 255})
	bluePNG := encodeSolid(color.RGBA{R: 30, G: 90, B: 250, A: 255})
	artPosted := make(chan func(), 32)
	a.Art = artwork.NewWith(func(fn func()) {
		artPosted <- fn
	}, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		body := redPNG
		if bytes.Contains([]byte(req.URL.Path), []byte("cover-blue")) {
			body = bluePNG
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"image/png"}},
			Body:       io.NopCloser(bytes.NewReader(body)),
		}, nil
	}))
	// Shrink the software-rasterized test surface for step 4 so full-window
	// 16-bit shader crossfade frames stay sub-second even under -race.
	tt.Resize(480, 300)
	const sampleX, sampleY = 360, 180

	waitWallKey := func(key string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			a.wallpapers.Mu.Lock()
			ent := a.wallpapers.Entries[key]
			a.wallpapers.Mu.Unlock()
			if ent != nil && ent.Loaded {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for wallpaper cache key %q", key)
	}
	drainArt := func() {
		for {
			select {
			case fn := <-artPosted:
				fn()
			default:
				return
			}
		}
	}

	hero.ArtworkURL = "https://example.test/cover-red/{w}x{h}bb.png"
	rowJob.ArtworkURL = "https://example.test/cover-blue/{w}x{h}bb.png"
	a.Store.SetActiveTheme(themes.Selection{ThemeID: "album-glass"})
	a.SyncStore()
	tt.Frame()
	waitWallKey("album:" + hero.ArtworkURL)
	drainArt()
	tt.Frame()
	// Advance across the 460ms crossfade from previous custom wallpaper to red cover.
	for range 6 {
		tt.Advance(100 * time.Millisecond)
	}
	glass := func() *image.RGBA {
		return captureForPixelCheck(t, tt, image.Rect(sampleX-8, sampleY-8, sampleX+8, sampleY+8))
	}
	red := glass()

	// Switch to rowJob (blue cover): verify smooth crossfade (intermediate blended
	// frames exist rather than hard-cutting straight to blue), then full settle.
	a.openingFrom("row:" + rowJob.ID)
	a.OpenJob(rowJob.ID)
	tt.Frame()
	waitWallKey("album:" + rowJob.ArtworkURL)
	drainArt()
	tt.Frame()
	// Sample every 32ms (~2 display frames) across the 460ms EaseInOut crossfade
	// so phase offsets from async blur completion cannot straddle the steep
	// midpoint on adjacent 80ms samples.
	var blend [18]*image.RGBA
	for i := range blend {
		tt.Advance(32 * time.Millisecond)
		blend[i] = glass()
	}
	checkLanding(ScreenAlbum, rowJob.ID, 1)
	a.Back()
	tt.Advance(16 * time.Millisecond)
	early := glass()
	for range 6 {
		tt.Advance(100 * time.Millisecond)
	}
	checkLanding(ScreenQueue, "", 0)
	t.Run("album-glass-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		redSettled := red.RGBAAt(sampleX, sampleY)
		if int(redSettled.R)-int(redSettled.B) <= 30 {
			t.Fatalf("Album Glass on Queue did not render red cover backdrop after async decode: pixel=%v", redSettled)
		}
		sawMidBlend := false
		for _, frame := range blend {
			px := frame.RGBAAt(sampleX, sampleY)
			if px.R > 35 && px.B > 35 && absInt(int(px.R)-int(px.B)) < 45 {
				sawMidBlend = true
			}
		}
		blueSettled := blend[len(blend)-1].RGBAAt(sampleX, sampleY)
		if !sawMidBlend {
			t.Fatalf("Album Glass cover switch hard-cut without intermediate crossfade frames (redSettled=%v, end=%v)", redSettled, blueSettled)
		}
		if int(blueSettled.B)-int(blueSettled.R) <= 25 {
			t.Fatalf("Album Glass did not settle on blue cover: %v", blueSettled)
		}
		backEarly := early.RGBAAt(sampleX, sampleY)
		if int(backEarly.R)-int(backEarly.B) > 20 {
			t.Fatalf("Album Glass Back snapped immediately to red on frame 1 (%v) instead of crossfading from blue (%v)", backEarly, blueSettled)
		}
		backSettled := testPixel(t, tt, sampleX, sampleY)
		if int(backSettled.R)-int(backSettled.B) <= 25 {
			t.Fatalf("Album Glass Back did not settle back to red cover: %v", backSettled)
		}
	})
}

// TestBlurredWallpaperPreservesFractionalLevels ensures our 16-bit packed float
// Gaussian blur + wallpaperBlur16Shader preserves fractional RGB steps across a
// slow dark ramp compressed by a 0.56 dim veil (the exact scenario where 8-bit
// intermediate blur passes collapse into wide concentric Mach bands).
func TestBlurredWallpaperPreservesFractionalLevels(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// Build a smooth horizontal dark ramp spanning 18 levels (30..48) across
	// 128px; after dim=0.56 over #0e1017 the entire 400px box spans only ~8
	// integer 8-bit levels.
	const gw, gh = 128, 64
	src := make([]float32, gw*gh*3)
	for y := range gh {
		for x := range gw {
			tVal := float32(x) / float32(gw-1)
			v := (30.0 + 18.0*tVal) / 255.0
			o := (y*gw + x) * 3
			src[o], src[o+1], src[o+2] = v*0.7, v*0.95, v
		}
	}
	pair := wallpaperui.BuildBlur16(src, gw, gh, 26)
	veil := s.Hex("#0e1017").Alpha(0.56)
	vals := wallpaperui.WallpaperBlur16Shader.NewValues().
		Color(wallpaperui.WallpaperBlur16Veil, veil).
		Float(wallpaperui.WallpaperBlur16PrevWeight, 0).
		Float(wallpaperui.WallpaperBlur16CurrWeight, 1)

	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(p *ui.Painter, r ui.Rect) {
			m := wallpaperui.CoverTexMap(r, pair.Hi)
			vals.Vec4(wallpaperui.WallpaperBlur16PrevMap, m[0], m[1], m[2], m[3]).
				Vec4(wallpaperui.WallpaperBlur16CurrMap, m[0], m[1], m[2], m[3])
			wallpaperui.WallpaperBlur16Shader.Draw(p, r, shader.Options{
				Values: vals,
				Images: [4]*ui.Bitmap{pair.Hi, pair.Lo, pair.Hi, pair.Lo},
			})
		})
	}, 400, 128)
	t.Cleanup(tt.Close)
	tt.SetScale(1)
	tt.Frame()
	img := testImage(t, tt)

	// Measure column means in the interior ramp (x = 90..310 where edge clamp
	// influence is negligible): fractional dithering must produce smoothly
	// advancing column means (no 40px-wide quantized integer plateaus).
	colMeanB := func(x int) float64 {
		var sum float64
		for y := 8; y < 120; y++ {
			sum += float64(img.RGBAAt(x, y).B)
		}
		return sum / 112.0
	}
	prev := colMeanB(90)
	distinctFractional := 0
	for x := 100; x <= 310; x += 10 {
		cur := colMeanB(x)
		if cur+0.08 < prev {
			t.Fatalf("column %d blue mean regressed: %.3f < prev %.3f", x, cur, prev)
		}
		frac := cur - float64(int(cur))
		if frac > 0.15 && frac < 0.85 {
			distinctFractional++
		}
		prev = cur
	}
	if distinctFractional < 8 {
		t.Fatalf("expected smoothly dithered fractional column means across slow dark ramp, got only %d/22 fractional columns", distinctFractional)
	}
}

// TestSidebarInitialMeasureSkipsBootSlide reproduces the WASM cold-load race
// where the view mounts before the browser reports its first viewport width
// (0 -> 1280): the sidebar must settle immediately at sidebarWidth on frame 1
// rather than sliding open from 0, while subsequent user toggles still animate.
func TestSidebarInitialMeasureSkipsBootSlide(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenHome
	tt := ui.NewTester(a.View, 0, 0)
	t.Cleanup(tt.Close)

	tt.Resize(1280, 800)
	tt.Frame()
	fieldCenterX := func() float32 {
		r, ok := tt.Find(shortcutLabel)
		if !ok {
			t.Fatalf("search shortcut %q not found in texts=%q", shortcutLabel, tt.Texts())
		}
		return r.X + r.W/2
	}
	// Sidebar settled at full width (232) puts main center at (232+1280)/2 = 756;
	// sliding from 0 would start near 640.
	openX := fieldCenterX()
	tt.Advance(sidebarSlide + 50*time.Millisecond)
	settledOpenX := fieldCenterX()
	if diff := settledOpenX - openX; diff > 2 || diff < -2 {
		t.Fatalf("sidebar slid from 0 on initial viewport measure: frame1 fieldX=%.1f settled fieldX=%.1f", openX, settledOpenX)
	}

	// Subsequent user toggle must still animate rather than snapping immediately.
	a.ToggleSidebar()
	tt.Advance(40 * time.Millisecond)
	midX := fieldCenterX()
	tt.Advance(sidebarSlide + 50*time.Millisecond)
	closedX := fieldCenterX()
	if !(midX < settledOpenX-5 && midX > closedX+5) {
		t.Fatalf("subsequent ToggleSidebar did not animate smoothly: open=%.1f mid=%.1f closed=%.1f", settledOpenX, midX, closedX)
	}
}

// TestWallpaperLazyFullDecodeOnZeroBlur verifies that blurred wallpapers decode
// only their compact float thumbnail initially and lazily decode the full-res
// bitmap (releasing raw bytes) when full resolution is requested.
func TestWallpaperLazyFullDecodeOnZeroBlur(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	im := image.NewRGBA(image.Rect(0, 0, 320, 200))
	for y := range 200 {
		for x := range 320 {
			im.SetRGBA(x, y, color.RGBA{R: 80, G: 140, B: 220, A: 255})
		}
	}
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()

	wc := wallpaperui.NewCache()
	readyCh := make(chan struct{}, 2)
	_, _ = wc.GetEntry("lazy-wall", func(_ context.Context, _ string) ([]byte, error) {
		return raw, nil
	}, "lazy-wall", false, func() { readyCh <- struct{}{} })
	select {
	case <-readyCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for lazy wallpaper thumbnail decode")
	}

	ent, errMsg := wc.GetEntry("lazy-wall", nil, "lazy-wall", false, nil)
	if errMsg != "" || !wc.HasImage(ent) {
		t.Fatalf("expected thumbnail-ready entry, got ent=%v err=%q", ent, errMsg)
	}
	if wc.EntryBitmap(ent) != nil {
		t.Fatal("expected bmp to stay nil until blur == 0 requests full-res decode")
	}
	if pair := wc.BlurPair(ent, 8); pair == nil || pair.Hi == nil || pair.Lo == nil {
		t.Fatal("expected blurPair to build from compact float thumbnail")
	}

	fullCh := make(chan struct{}, 1)
	wc.EnsureFull(ent, func() { fullCh <- struct{}{} })
	select {
	case <-fullCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for lazy full-res bitmap decode")
	}
	if wc.EntryBitmap(ent) == nil {
		t.Fatal("expected full-res bmp after ensureFull")
	}
	wc.Mu.Lock()
	rawCleared := len(ent.Raw) == 0
	wc.Mu.Unlock()
	if !rawCleared {
		t.Fatal("expected raw bytes to be released after full-res decode")
	}
}

// TestWallpaperSearchToAlbumLowerPanelDoesNotDropAcrossHero ensures opening an
// album from Search under a wallpaper theme settles the tracklist panel subtly
// from below (like Queue -> Task Detail) instead of sliding down across the
// hero from the search bar's top edge.
func TestWallpaperSearchToAlbumLowerPanelDoesNotDropAcrossHero(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// Unit-check edge tracking guard across solid vs wallpaper themes and Queue states.
	if (&flight{under: ScreenHome, edgeOK: true, edge: 140, from: "hit:album:1"}).tracksEdge(340, false) {
		t.Fatal("ScreenHome flight must never track flyEdge")
	}
	if (&flight{under: ScreenQueue, edgeOK: true, edge: 52, from: "row:j1"}).tracksEdge(340, false) {
		t.Fatal("hero-less Queue row flight must not pull lower panel down from top of window")
	}
	if !(&flight{under: ScreenQueue, edgeOK: true, edge: 330, from: "row:j1"}).tracksEdge(340, false) {
		t.Fatal("solid-theme Queue row flight with nearby hero seam should preserve smooth seam tracking")
	}
	if !(&flight{under: ScreenQueue, edgeOK: true, edge: 320, from: "hero:j1"}).tracksEdge(340, false) {
		t.Fatal("solid-theme Queue hero flight must preserve hero seam tracking")
	}
	if !(&flight{under: ScreenQueue, edgeOK: true, edge: 225, from: "hero:j1"}).tracksEdge(340, false) {
		t.Fatal("solid-theme single-job Queue hero flight must preserve hero seam tracking")
	}
	if (&flight{under: ScreenQueue, edgeOK: true, edge: 225, from: "hero:j1"}).tracksEdge(340, true) {
		t.Fatal("wallpaper-theme Queue hero flight must never track flyEdge")
	}
	if (&flight{under: ScreenQueue, edgeOK: true, edge: 330, from: "row:j1"}).tracksEdge(340, true) {
		t.Fatal("wallpaper-theme Queue row flight must never track flyEdge")
	}

	a, _ := newTestApp(remoteSettings())
	a.Theme = "light"
	a.PageMotion = true
	a.FlatBackdrop = true
	a.EdgeFades = false
	a.Screen = ScreenHome

	s := a.Store
	s.SetActiveTheme(themes.Selection{ThemeID: "album-glass"})
	hit := client.SearchHit{
		Type: "album", ID: "alb-search-1", Name: "Meisekiha", ArtistName: "MyGO!!!!!",
		URL: "https://music.apple.com/jp/album/m/alb-search-1", TrackCount: 2,
	}
	s.SetOmniText("mygo")
	s.WantSearch("mygo")
	s.Search.Term = "mygo"
	s.Search.Focus = "albums"
	s.Search.Status = store.SearchReady
	s.Search.Result = &client.SearchResult{Albums: &client.HitGroup{Items: []client.SearchHit{hit}}}
	a.SyncStore()

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.SetScale(1)
	tt.SetDark(false)
	tt.Frame()
	tt.Advance(250 * time.Millisecond)

	a.openingFrom("hit:" + store.HitKey(hit))
	a.OpenAlbum(hit)
	s.Search.Album.Status = store.SearchReady
	s.Search.Album.Album = client.Album{
		ID: hit.ID, Title: hit.Name, ArtistName: hit.ArtistName, DiscCount: 1, TrackCount: 2,
		Tracks: []client.AlbumTrack{
			{ID: "t1", DiscNumber: 1, TrackNumber: 1, Name: "Mayoiuta", DurationMS: 211_000},
			{ID: "t2", DiscNumber: 1, TrackNumber: 2, Name: "Hitoshizuku", DurationMS: 190_000},
		},
	}
	a.Sync()

	var minTrackY float32
	sawMoving := false
	for range 40 {
		tt.Advance(16 * time.Millisecond)
		if a.fly.moving && a.fly.ready {

			if a.fly.edgeOK {
				t.Fatalf("Search -> Album flight should not register ScreenHome flyEdge (edge=%.1f)", a.fly.edge)
			}
			if r, ok := tt.Find("Mayoiuta"); ok && (!sawMoving || r.Y < minTrackY) {
				minTrackY = r.Y
				sawMoving = true
			}
		}
	}
	if !sawMoving {
		t.Fatal("no track row sampled during Search to Album flight")
	}
	settled, ok := tt.Find("Mayoiuta")
	if !ok {
		t.Fatalf("settled track row not found in %q", tt.Texts())
	}
	if minTrackY < settled.Y-2 {
		t.Fatalf("track row dropped down from above its resting slot during Search -> Album flight: minY=%.1f settledY=%.1f", minTrackY, settled.Y)
	}
}

// TestWallpaperQueueHeroLowerPanelDoesNotDropAcrossHero ensures opening and
// closing a single-job Queue latestHero in a wallpaper theme (where Queue's
// toolbar sits ~90 DIPs higher than Album's lower panel) never pulls the
// translucent tracklist panel upward across the progress bar or lifts its
// bottom edge off the window.
func TestWallpaperQueueHeroLowerPanelDoesNotDropAcrossHero(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.Theme = "dark"
	a.PageMotion = true
	a.FlatBackdrop = true
	a.EdgeFades = false
	a.Screen = ScreenQueue

	s := a.Store
	s.SetActiveTheme(themes.Selection{ThemeID: "album-glass"})
	now := time.Now()
	j := domain.Job{
		ID: "j-single", Type: "album", ResourceKind: domain.ResourceAlbum, ResourceID: "alb-single",
		Title: "Meisekiha", ArtistName: "MyGO!!!!!", Storefront: "jp",
		Status: domain.JobCompleted, TotalItems: 1, CompletedItems: 1,
		CreatedAt: now.Add(-7 * time.Second), UpdatedAt: now, FinishedAt: &now,
	}
	s.ApplySnapshot(client.DownloadList{
		Downloads:    []domain.Job{j},
		StatusCounts: domain.JobStatusCounts{Total: 1, Completed: 1},
	})
	a.SyncStore()

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.SetScale(1)
	tt.SetDark(true)
	tt.Frame()
	tt.Advance(250 * time.Millisecond)

	a.openingFrom(heroFrom(s.Job(j.ID)))
	a.OpenJob(j.ID)
	s.Search.Album.Status = store.SearchReady
	s.Search.Album.Album = client.Album{
		ID: j.ResourceID, Title: j.Title, ArtistName: j.ArtistName, DiscCount: 1, TrackCount: 2,
		Tracks: []client.AlbumTrack{
			{ID: "t1", DiscNumber: 1, TrackNumber: 1, Name: "Mayoiuta", DurationMS: 211_000},
			{ID: "t2", DiscNumber: 1, TrackNumber: 2, Name: "Hitoshizuku", DurationMS: 190_000},
		},
	}
	a.Sync()

	var minOpenY float32
	sawOpen := false
	for range 45 {
		tt.Advance(16 * time.Millisecond)
		if a.fly.moving && a.fly.ready {

			if r, ok := tt.Find("Mayoiuta"); ok && (!sawOpen || r.Y < minOpenY) {
				minOpenY = r.Y
				sawOpen = true
			}
		}
	}
	if !sawOpen {
		t.Fatal("no track row sampled during Queue hero opening")
	}
	settled, ok := tt.Find("Mayoiuta")
	if !ok {
		t.Fatalf("settled track row not found in %q", tt.Texts())
	}
	if minOpenY < settled.Y-2 {
		t.Fatalf("Queue hero open pulled track row above its resting slot: minY=%.1f settledY=%.1f", minOpenY, settled.Y)
	}

	// Verify Back return also never pulls the tracklist upward across the hero.
	a.Back()
	a.Sync()
	var minBackY float32
	sawBack := false
	for range 45 {
		tt.Advance(16 * time.Millisecond)
		if a.fly.moving {

			if r, ok := tt.Find("Mayoiuta"); ok && (!sawBack || r.Y < minBackY) {
				minBackY = r.Y
				sawBack = true
			}
		}
	}
	if !sawBack {
		t.Fatal("no track row sampled during Queue hero return")
	}
	if minBackY < settled.Y-2 {
		t.Fatalf("Queue hero back pulled track row above its resting slot: minY=%.1f settledY=%.1f", minBackY, settled.Y)
	}
}

// TestAlbumGlassUncachedAlbumUpdatesBackdropImmediately verifies that clicking
// an album whose full detail API and 600px cover are not yet cached still
// updates the Album Glass wallpaper immediately using Hit.ArtworkURL and the
// cover bytes already cached in RAM by the Search tile (0 extra HTTP fetches).
func TestAlbumGlassUncachedAlbumUpdatesBackdropImmediately(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	encodeSolid := func(r, g, b uint8) []byte {
		im := image.NewRGBA(image.Rect(0, 0, 64, 64))
		for y := range 64 {
			for x := range 64 {
				im.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, im); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	redPNG := encodeSolid(220, 45, 45)
	bluePNG := encodeSolid(40, 100, 235)

	var blockFetches atomic.Bool
	var redundant256 atomic.Int32
	art := testkit.NewThread(t)
	a, _ := newTestApp(remoteSettings())
	a.Theme = "dark"
	a.PageMotion = true
	a.FlatBackdrop = false
	a.EdgeFades = false
	a.Screen = ScreenHome
	a.Art = artwork.NewWith(art.Post, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if blockFetches.Load() && strings.Contains(req.URL.Path, "256x256") {
			redundant256.Add(1)
		}
		body := redPNG
		if strings.Contains(req.URL.Path, "cover-blue") {
			body = bluePNG
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"image/png"}},
			Body:       io.NopCloser(bytes.NewReader(body)),
		}, nil
	}))

	hitRed := client.SearchHit{
		Type: "album", ID: "alb-red", Name: "Red Album", ArtistName: "Band",
		URL:        "https://music.apple.com/jp/album/red/alb-red",
		ArtworkURL: "https://example.test/cover-red/{w}x{h}bb.png",
	}
	hitBlue := client.SearchHit{
		Type: "album", ID: "alb-blue", Name: "Blue Album", ArtistName: "Band",
		URL:        "https://music.apple.com/jp/album/blue/alb-blue",
		ArtworkURL: "https://example.test/cover-blue/{w}x{h}bb.png",
	}

	s := a.Store
	s.SetActiveTheme(themes.Selection{ThemeID: "album-glass"})
	s.SetOmniText("band")
	s.WantSearch("band")
	s.Search.Term = "band"
	s.Search.Focus = "albums"
	s.Search.Status = store.SearchReady
	s.Search.Result = &client.SearchResult{Albums: &client.HitGroup{Items: []client.SearchHit{hitRed, hitBlue}}}
	a.SyncStore()

	// Use a 640×300 viewport (narrow tablet) so the top title bar remains
	// clear at (340, 24) for sampling the bare Album Glass backdrop while
	// keeping CPU shader rendering fast.
	tt := ui.NewTester(a.View, 640, 300)
	t.Cleanup(tt.Close)
	tt.SetScale(1)
	tt.SetDark(true)

	settleBackdrop := func() {
		for range 8 {
			art.Drain()
			tt.Advance(80 * time.Millisecond)
			if runtime.GOOS == "js" {
				// The virtual clock cannot run createImageBitmap's promise.
				// Return to the browser between steps so it can post the result.
				time.Sleep(time.Millisecond)
			}
		}
	}

	// Wait until both search tile covers are cached in artwork.Cache RAM and
	// the initial red Album Glass backdrop settles.
	tt.Frame()
	art.Until(func() bool {
		_, red := a.Art.PeekBytes(hitRed.ArtworkURL)
		_, blue := a.Art.PeekBytes(hitBlue.ArtworkURL)
		return red && blue
	})
	settleBackdrop()
	const sampleX, sampleY = 340, 24
	before := captureFrameForPixelCheck(t, tt)

	// Open the blue album while Album API is still SearchLoading (Album.ArtworkURL == "")
	// and large 600px artwork is uncached.
	blockFetches.Store(true)
	a.openingFrom("hit:" + store.HitKey(hitBlue))
	a.OpenAlbum(hitBlue)
	s.Search.Album.Status = store.SearchLoading
	s.Search.Album.Album = client.Album{}
	a.Sync()

	// Crossfade must start immediately and settle to blue while Album is STILL SearchLoading.
	settleBackdrop()
	if got := redundant256.Load(); got != 0 {
		t.Fatalf("expected 0 redundant 256px HTTP fetches when tile cover is in RAM, got %d", got)
	}
	if a.Screen != ScreenAlbum || s.Search.Album.ID != hitBlue.ID || s.Search.Album.Status != store.SearchLoading {
		t.Fatal("blue album should be open with its metadata still pending")
	}
	t.Run("backdrop-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		beforePx := before.RGBAAt(sampleX, sampleY)
		if int(beforePx.R)-int(beforePx.B) <= 20 {
			t.Fatalf("expected red Search backdrop before clicking blue album, got %v", beforePx)
		}

		afterPx := testImage(t, tt).RGBAAt(sampleX, sampleY)
		if int(afterPx.B)-int(afterPx.R) <= 20 {
			t.Fatalf("Album Glass backdrop did not update promptly from Hit.ArtworkURL while SearchLoading: before=%v after=%v", beforePx, afterPx)
		}
	})
}

// TestWallpaperSkeletonPlaceholdersStayTranslucent verifies that song skeleton
// cards and Settings loading cards use translucent foreground-alpha washes
// rather than opaque Raise slabs, preserving the underlying wallpaper hue and
// staying visually cohesive with album skeleton tiles.
func TestWallpaperSkeletonPlaceholdersStayTranslucent(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	encodeSolid := func(r, g, b uint8) []byte {
		im := image.NewRGBA(image.Rect(0, 0, 64, 64))
		for y := range 64 {
			for x := range 64 {
				im.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, im); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	redPNG := encodeSolid(230, 50, 50)
	assetID := "red-wall-skel"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(redPNG)
	}))
	defer srv.Close()

	for _, dark := range []bool{true, false} {
		name := "dark"
		if !dark {
			name = "light"
		}
		t.Run(name, func(t *testing.T) {
			a, _ := newTestApp(remoteSettings())
			if dark {
				a.Theme = "dark"
			} else {
				a.Theme = "light"
			}
			a.FlatBackdrop = true
			a.EdgeFades = false
			a.Screen = ScreenHome

			blur0 := float32(0)
			dim30 := float32(0.30)
			card85 := float32(0.85)
			th := themes.Theme{
				Version: themes.SchemaVersion, ID: "custom-red-skel-" + name, Name: "Red Wall",
				Backdrop: "off", SidebarMaterial: "solid",
				Dark:  &themes.Colors{Ground: "#0e1017", Surface: "#191c26", Fg: "#f4f6fc", Muted: "#b4bacd", Accent: "#9bb0ff"},
				Light: &themes.Colors{Ground: "#f4f6fb", Surface: "#ffffff", Fg: "#151722", Muted: "#4e5468", Accent: "#3d58e0"},
				Background: &themes.Background{
					Mode: "image", ImageURL: srv.URL + "/" + assetID + ".png",
					Blur: &blur0, Dim: &dim30, CardOpacity: &card85,
				},
			}
			s := a.Store
			s.Themes.Custom = []themes.Theme{th}
			s.SetActiveTheme(themes.Selection{ThemeID: th.ID})
			s.SetOmniText("suisei")
			s.WantSearch("suisei")
			s.Search.Term = "suisei"
			s.Search.Status = store.SearchLoading
			s.Search.Result = nil
			a.SyncStore()

			tt := ui.NewTester(a.View, 1280, 800)
			defer tt.Close()
			tt.SetScale(1)
			tt.SetDark(dark)

			// Wait for the custom red wallpaper to decode and paint.
			deadline := time.Now().Add(4 * time.Second)
			for time.Now().Before(deadline) {
				tt.Advance(40 * time.Millisecond)
				px := testPixel(t, tt, 260, 40)
				if int(px.R)-int(px.B) > 60 {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			tt.Advance(200 * time.Millisecond)
			wallPx := testPixel(t, tt, 260, 40)
			wallChroma := int(wallPx.R) - int(wallPx.B)
			if wallChroma <= 60 {
				t.Fatalf("red wallpaper failed to load: px=%v", wallPx)
			}

			// Song skeleton card background area (below album skeletons, right of
			// the 48px cover slot, in the empty right portion of the 1st song card
			// at x~540, y~600). With opaque/85% Raise, wallChroma would collapse to
			// < 20% of wallPx; with translucent Wash it stays > 75%.
			songCardPx := testPixel(t, tt, 540, 600)
			songChroma := int(songCardPx.R) - int(songCardPx.B)
			if songChroma*100 < wallChroma*70 {
				t.Fatalf("song skeleton card crushed wallpaper chroma (%s): wall=%v (R-B=%d), songCard=%v (R-B=%d)",
					name, wallPx, wallChroma, songCardPx, songChroma)
			}

			// Verify Settings section loading card also preserves wallpaper chroma.
			s.Server.Read = time.Now()
			s.Config.Values = nil
			s.Config.Err = ""
			a.GoSettings("quality")
			a.Sync()
			tt.Advance(200 * time.Millisecond)
			// Right side inside the first Settings loading card (empty padding area).
			setCardPx := testPixel(t, tt, 980, 220)
			setChroma := int(setCardPx.R) - int(setCardPx.B)
			if setChroma*100 < wallChroma*70 {
				t.Fatalf("settings loading card crushed wallpaper chroma (%s): wall=%v (R-B=%d), setCard=%v (R-B=%d)",
					name, wallPx, wallChroma, setCardPx, setChroma)
			}
		})
	}
}

// TestWallpaperLowerPanelCohesiveOpenCloseCurves verifies that in wallpaper
// mode the album lower glass panel and track rows:
//  1. Never slam in before the outgoing screen clears on open (q <= 0.225).
//  2. Begin dissolving immediately on close (not hanging at 1.0 past q=0.72)
//     and finish before the returning screen fades back in (q=0.41).
//  3. Feather the top edge of the glass softly during flight and land uniformly
//     at settlement with zero residual gradient.
func TestWallpaperLowerPanelCohesiveOpenCloseCurves(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// Open curve assertions.
	if got := (&flight{out: false, q: 0.22}).wallpaperPanelShown(); got != 0 {
		t.Fatalf("open wallpaperPanelShown(0.22) = %.3f, want 0 while outgoing screen is visible", got)
	}
	if got := (&flight{out: false, q: 0.22}).rowsShown(true); got != 0 {
		t.Fatalf("open rowsShown(0.22) = %.3f, want 0 while outgoing screen is visible", got)
	}
	if got := (&flight{out: false, q: 0.38}).wallpaperPanelShown(); got >= 0.40 {
		t.Fatalf("open wallpaperPanelShown(0.38) = %.3f, expected gradual bloom rather than early slam", got)
	}
	if got := (&flight{out: false, q: 0.95}).wallpaperPanelShown(); got != 1 {
		t.Fatalf("open wallpaperPanelShown(0.95) = %.3f, want 1 before settlement", got)
	}

	// Close curve assertions.
	if got := (&flight{out: true, q: 0.72}).wallpaperPanelShown(); got >= 0.65 {
		t.Fatalf("close wallpaperPanelShown(0.72) = %.3f, must dissolve alongside hero instead of hanging at full opacity", got)
	}
	if got := (&flight{out: true, q: 0.72}).rowsShown(true); got >= 0.45 {
		t.Fatalf("close rowsShown(0.72) = %.3f, must dissolve alongside hero", got)
	}
	if got := (&flight{out: true, q: 0.41}).wallpaperPanelShown(); got != 0 {
		t.Fatalf("close wallpaperPanelShown(0.41) = %.3f, want 0 before returning screen fades in", got)
	}
	if got := (&flight{out: true, q: 0.41}).rowsShown(true); got != 0 {
		t.Fatalf("close rowsShown(0.41) = %.3f, want 0 before returning screen fades in", got)
	}

	// End-to-end feathered-edge verification over a bright wallpaper in dark mode.
	encodeSolid := func(r, g, b uint8) []byte {
		im := image.NewRGBA(image.Rect(0, 0, 64, 64))
		for y := range 64 {
			for x := range 64 {
				im.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, im); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	brightPNG := encodeSolid(200, 210, 235)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(brightPNG)
	}))
	defer srv.Close()

	a, _ := newTestApp(remoteSettings())
	a.Theme = "dark"
	a.PageMotion = true
	a.FlatBackdrop = true
	a.EdgeFades = false
	a.Screen = ScreenHome

	blur0 := float32(0)
	dim25 := float32(0.25)
	card85 := float32(0.85)
	th := themes.Theme{
		Version: themes.SchemaVersion, ID: "custom-feather-test", Name: "Feather Test",
		Backdrop: "off", SidebarMaterial: "solid",
		Dark: &themes.Colors{Ground: "#0e1017", Surface: "#191c26", Fg: "#f4f6fc", Muted: "#b4bacd", Accent: "#9bb0ff"},
		Background: &themes.Background{
			Mode: "image", ImageURL: srv.URL + "/bright.png",
			Blur: &blur0, Dim: &dim25, CardOpacity: &card85,
		},
	}
	s := a.Store
	s.Themes.Custom = []themes.Theme{th}
	s.SetActiveTheme(themes.Selection{ThemeID: th.ID})
	hit := client.SearchHit{
		Type: "album", ID: "alb-feather-1", Name: "Feather Album", ArtistName: "Artist",
		URL: "https://music.apple.com/jp/album/f/alb-feather-1", TrackCount: 1,
	}
	s.SetOmniText("artist")
	s.WantSearch("artist")
	s.Search.Term = "artist"
	s.Search.Focus = "albums"
	s.Search.Status = store.SearchReady
	s.Search.Result = &client.SearchResult{Albums: &client.HitGroup{Items: []client.SearchHit{hit}}}
	a.SyncStore()

	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.SetScale(1)
	tt.SetDark(true)

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		tt.Advance(40 * time.Millisecond)
		if testPixel(t, tt, 260, 40).B > 120 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	tt.Advance(200 * time.Millisecond)

	a.openingFrom("hit:" + store.HitKey(hit))
	a.OpenAlbum(hit)
	s.Search.Album.Status = store.SearchReady
	s.Search.Album.Album = client.Album{
		ID: hit.ID, Title: hit.Name, ArtistName: hit.ArtistName, DiscCount: 1, TrackCount: 1,
		Tracks: []client.AlbumTrack{{ID: "t1", DiscNumber: 1, TrackNumber: 1, Name: "Track One", DurationMS: 200_000}},
	}
	a.Sync()

	// On wallpaper themes the lower panel no longer paints a dark 42%-opaque slab
	// over the track list, so both mid-open flight and settled states keep one
	// continuous, seamless wallpaper across hero and tracks with zero horizontal
	// seam at the lower panel's top edge.
	sawFlight := false
	for range 25 {
		tt.Advance(16 * time.Millisecond)
		if !a.fly.moving || !a.fly.ready {
			continue
		}
		lr, ok := tt.Find(locales.AlbumTracksLabel())
		if !ok || lr.H < 250 {
			continue
		}
		sawFlight = true
		im := testRegion(t, tt, image.Rect(1092, int(lr.Y), 1108, int(lr.Y)+228))
		topPx := im.RGBAAt(1100, int(lr.Y)+4)
		bodyPx := im.RGBAAt(1100, int(lr.Y)+220)
		diff := int(topPx.B) - int(bodyPx.B)
		if diff < 0 {
			diff = -diff
		}
		if diff > 4 {
			t.Fatalf("unexpected seam across lower panel during flight: top=%v body=%v", topPx, bodyPx)
		}
	}
	if !sawFlight {
		t.Fatalf("expected album open flight frames with lower panel present")
	}

	// Settle fully and confirm top & body pixels match uniformly (no cut line).
	for range 40 {
		tt.Advance(16 * time.Millisecond)
	}
	lr, ok := tt.Find(locales.AlbumTracksLabel())
	if !ok {
		t.Fatalf("settled lower panel not found")
	}
	settled := testRegion(t, tt, image.Rect(1092, int(lr.Y), 1108, int(lr.Y)+228))
	topSettled := settled.RGBAAt(1100, int(lr.Y)+6)
	bodySettled := settled.RGBAAt(1100, int(lr.Y)+220)
	diff := int(topSettled.B) - int(bodySettled.B)
	if diff < 0 {
		diff = -diff
	}
	if diff > 2 {
		t.Fatalf("settled lower panel should be uniform, got top=%v body=%v", topSettled, bodySettled)
	}
}

// A one-level change in the wallpaper should still be visible through
// dark glass as a fractional change in the local mean. Checking a whole
// series catches both flat bands and the jumps between them.
func TestWallpaperGlassTransmission(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Store.SetActiveTheme(themes.Selection{ThemeID: "album-glass"})
	a.SyncStore()
	k := CompileTokens(BuiltinThemeByID("album-glass"), true, s.Color{})
	theme := themeFromTokens(&k, 0)
	const step = sidebarWidth / 8
	tt := ui.NewTester(func() {
		ui.Themed(theme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			for i := range 16 {
				ui.Box().Style(s.Position(s.Absolute), s.Left(float32(i*step)), s.Top(0), s.Bottom(0),
					s.Width(step), s.Background(s.RGB(50, 52, uint8(56+i%8))))
			}
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
				a.sidebar(ui.NewSignal(true), ui.NewAnimated(sidebarWidth, ui.Smooth))
				a.flyPanel(ui.Box().Style(s.Grow(1), s.Height(s.Fill)))
			})
		})
	}, 16*step, 480)
	t.Cleanup(tt.Close)
	for _, scale := range []int{1, 2} {
		tt.SetScale(float32(scale))
		tt.Frame()
		im := testImage(t, tt)
		for region, tint := range []s.Color{k.SidebarBg, theme.Resolve(detailGround())} {
			var prev float64
			for i := range 8 {
				x := (region*8+i)*step + 8
				var sum int
				for y := 216 * scale; y < 312*scale; y++ {
					for col := x * scale; col < (x+14)*scale; col++ {
						sum += int(im.RGBAAt(col, y).B)
					}
				}
				mean := float64(sum) / float64(96*14*scale*scale)
				want := 1 - float64(tint.A)/255
				if d := mean - prev; i > 0 && (d < want-.08 || d > want+.08) {
					t.Errorf("scale %d, %s, step %d: %.3f -> %.3f, want delta %.3f", scale, []string{"sidebar", "tracks"}[region], i, prev, mean, want)
					break
				}
				prev = mean
			}
		}
	}
}

// Dimming a full-resolution (unblurred) image must not round away levels
// before the sidebar or cards even see the wallpaper.
func TestSharpWallpaperDimTransmission(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	th := BuiltinThemeByID("album-glass")
	th.ID = "sharp"
	th.Background.Mode = "image"
	th.Background.ImageURL = "https://example.invalid/wall.png"
	th.Background.Blur = ptrFloat32(0)
	a.Store.SaveCustomTheme(*th, true, nil)
	a.SyncStore()
	src := image.NewRGBA(image.Rect(0, 0, 128, 48))
	for y := range 48 {
		for x := range 128 {
			src.SetRGBA(x, y, color.RGBA{50, 52, uint8(56 + x/64), 255})
		}
	}
	a.wallpapers = wallpaperui.NewCache()
	a.wallpapers.Entries[th.Background.ImageURL] = &wallpaperEntry{Bmp: ui.NewBitmap(src), Loaded: true}
	tt := ui.NewTester(a.wallpaperLayer, 128, 48)
	t.Cleanup(tt.Close)
	tt.Frame()
	im := testImage(t, tt)
	var delta int
	for y := range 48 {
		for x := 8; x < 56; x++ {
			delta += int(im.RGBAAt(x+64, y).B) - int(im.RGBAAt(x, y).B)
		}
	}
	want := 1 - float64(ThemeBackgroundDim(th, true))
	if got := float64(delta) / (48 * 48); got < want-.04 || got > want+.04 {
		t.Fatalf("sharp wallpaper: one level became %.3f, want %.3f", got, want)
	}
}

// Lightweight CI key-path probe: a one-level wallpaper step behind a.dialogBase
// must survive both the 45% black modal scrim (even when CardOpacity == 1) and
// the translucent dialog card without 8-bit alpha-blend quantization collapse.
func TestDialogWallpaperGlassTransmission(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Store.SetActiveTheme(themes.Selection{ThemeID: "album-glass"})
	a.SyncStore()
	k := CompileTokens(BuiltinThemeByID("album-glass"), true, s.Color{})
	theme := themeFromTokens(&k, 0)
	open := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		ui.Themed(theme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0), s.Width(128), s.Background(s.RGB(50, 52, 56)))
			ui.Box().Style(s.Position(s.Absolute), s.Left(128), s.Top(0), s.Bottom(0), s.Width(128), s.Background(s.RGB(50, 52, 57)))
			a.dialogBase(open, func(_, panel ui.Element) {
				panel.Key("probe-dialog").Style(s.Width(120), s.Height(60), s.Background(adaptiveInk.Raise))
			})
		})
	}, 256, 160)
	t.Cleanup(tt.Close)

	for _, scale := range []int{1, 2} {
		tt.SetScale(float32(scale))
		tt.Frame()
		im := testImage(t, tt)
		meanB := func(x0, y0, w, h int) float64 {
			var sum int
			for y := y0 * scale; y < (y0+h)*scale; y++ {
				for x := x0 * scale; x < (x0+w)*scale; x++ {
					sum += int(im.RGBAAt(x, y).B)
				}
			}
			return float64(sum) / float64(w*h*scale*scale)
		}
		// Top scrim band (y=8..36): 45% black scrim leaves 0.55 transmission.
		scrimDelta := meanB(144, 8, 48, 28) - meanB(64, 8, 48, 28)
		if scrimDelta < 0.47 || scrimDelta > 0.63 {
			t.Errorf("scale %d dialog scrim: 1-level wallpaper step became %.3f, want ~0.550", scale, scrimDelta)
		}
		// Center translucent card over scrim: combined transmission is 0.55 * (1 - Raise.A/255).
		wantCard := 0.55 * (1 - float64(k.Raise.A)/255)
		cardDelta := meanB(136, 60, 40, 40) - meanB(80, 60, 40, 40)
		if cardDelta < wantCard-0.06 || cardDelta > wantCard+0.06 {
			t.Errorf("scale %d dialog card: 1-level wallpaper step became %.3f, want ~%.3f", scale, cardDelta, wantCard)
		}
	}
}

// Default modal panels built through a.dialogBase must block high-contrast page
// content underneath (0% bleed-through) across wallpaper/glass themes—even at
// minimum CardOpacity—while the surrounding modal scrim keeps float32 dithered
// transmission and opaque floating tokens match the theme's exact RGB tint.
func TestDialogAndPopoverOpaqueOverWallpaper(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	lowOp := float32(0.55)
	customLow := *BuiltinThemeByID("album-glass")
	bgCopy := *customLow.Background
	bgCopy.CardOpacity = &lowOp
	customLow.Background = &bgCopy

	cases := []struct {
		name string
		th   *themes.Theme
		dark bool
	}{
		{"album-glass-dark", BuiltinThemeByID("album-glass"), true},
		{"album-glass-light", BuiltinThemeByID("album-glass"), false},
		{"custom-low-card-opacity-dark", &customLow, true},
	}
	for _, tc := range cases {
		k := CompileTokens(tc.th, tc.dark, s.Color{})
		th := themeFromTokens(&k, 0)
		for _, pair := range []struct {
			label string
			solid s.Color
			base  s.Color
		}{
			{"Dialog", adaptiveInk.Dialog, adaptiveInk.Raise},
			{"Popover", adaptiveInk.Popover, adaptiveInk.Raise2},
			{"SidebarDrawer", adaptiveInk.SidebarDrawer, adaptiveInk.SidebarBg},
		} {
			got := th.Resolve(pair.solid)
			base := th.Resolve(pair.base)
			if got.A != 255 {
				t.Errorf("%s %s alpha = %d, want 255", tc.name, pair.label, got.A)
			}
			if got.R != base.R || got.G != base.G || got.B != base.B {
				t.Errorf("%s %s rgb = (%d,%d,%d), want matching tint (%d,%d,%d)", tc.name, pair.label, got.R, got.G, got.B, base.R, base.G, base.B)
			}
		}

		a, _ := newTestApp(remoteSettings())
		a.Store.SetActiveTheme(themes.Selection{ThemeID: "album-glass"})
		a.SyncStore()
		open := ui.NewSignal(true)
		tt := ui.NewTester(func() {
			ui.Themed(th).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				// High-contrast split behind the dialog simulating bright album art next to dark gaps.
				ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0), s.Width(128), s.Background(s.RGB(20, 22, 28)))
				ui.Box().Style(s.Position(s.Absolute), s.Left(128), s.Top(0), s.Bottom(0), s.Width(128), s.Background(s.RGB(240, 235, 220)))
				a.dialogBase(open, func(_, panel ui.Element) {
					panel.Key("opaque-dialog").Style(s.Width(120), s.Height(60))
				})
			})
		}, 256, 160)
		tt.SetScale(2)
		tt.Frame()
		im := testImage(t, tt)
		tt.Close()

		// Center of dialog panel spans x=68..188, y=50..110; left/right halves must match exactly (zero bleed-through).
		leftPx := im.RGBAAt(100*2, 80*2)
		rightPx := im.RGBAAt(156*2, 80*2)
		if leftPx != rightPx {
			t.Errorf("%s default dialog panel bled background content: left=%v right=%v", tc.name, leftPx, rightPx)
		}
		wantDialog := th.Resolve(adaptiveInk.Dialog)
		if leftPx.R != wantDialog.R || leftPx.G != wantDialog.G || leftPx.B != wantDialog.B {
			t.Errorf("%s default dialog panel rgb = %v, want %v", tc.name, leftPx, wantDialog)
		}
	}
}

// The scroll view first renders into a transparent layer for the edge
// fades. An ordinary 8-bit blend rounds away most of a wallpaper's dither.
// Check that a one-level change behind glass still changes the mean colour,
// without adding noise to opaque controls or to the gaps between cards.
func TestSettingsWallpaperBlend(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Store.SetActiveTheme(themes.Selection{ThemeID: "album-glass"})
	a.SyncStore()
	glass := CompileTokens(BuiltinThemeByID("album-glass"), true, s.Color{}).Raise
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#313842"))).Children(func() {
			ui.Box().Style(s.Position(s.Absolute), s.Left(64), s.Right(0), s.Top(0), s.Bottom(0), s.Background(s.Hex("#313843")))
			a.scrollArea("settings", 0, func() {
				ui.Box().Style(s.Height(12))
				ui.Box().Style(s.Height(44), s.Background(glass))
				ui.Box().Style(s.Height(12), s.Background(s.Hex("#827366")))
				ui.Box().Style(s.Height(120))
			}).Style(s.Width(s.Fill), s.Height(s.Fill))
		})
	}, 128, 112)
	t.Cleanup(tt.Close)
	for _, tc := range []struct {
		scale float32
		fades bool
	}{{1, true}, {2, true}, {2, false}} {
		scale := tc.scale
		a.EdgeFades = tc.fades
		a.Sync()
		tt.SetScale(scale)
		for range 4 {
			tt.Frame()
		}
		im := testImage(t, tt)
		k := int(scale)
		blue := func(x, y int) float64 {
			var sum int
			for row := y * k; row < (y+28)*k; row++ {
				for col := x * k; col < (x+44)*k; col++ {
					sum += int(im.RGBAAt(col, row).B)
				}
			}
			return float64(sum) / float64(28*44*k*k)
		}
		l, r := blue(10, 20), blue(74, 20)
		want := 1 - float64(glass.A)/255
		if d := r - l; d < want-.08 || d > want+.08 {
			t.Errorf("scale %v: one wallpaper level behind glass became %.3f levels (%.3f -> %.3f), want %.3f", scale, d, l, r, want)
		}
		for y, want := range map[int]color.RGBA{5: {49, 56, 66, 255}, 60: {130, 115, 102, 255}} {
			for x := 4 * k; x < 60*k; x++ {
				if got := im.RGBAAt(x, y*k); got != want {
					t.Fatalf("scale %v: %d,%d outside glass = %v, want %v", scale, x, y*k, got, want)
				}
			}
		}
	}
}

func TestThemeStudioDeleteAndDirtyDraftConfirmation(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, run := demoApp(t)
	run(func() bool { return a.Store.Loaded })
	a.Theme = "dark"

	custom := themes.Theme{
		Version: 1, ID: "midnight-studio", Name: "Midnight Studio",
		Backdrop: "adaptive", SidebarMaterial: "auto",
		Dark:  &themes.Colors{Ground: "#10131c", Surface: "#181d2b", Fg: "#f2f5ff", Muted: "#9aa5c4", Accent: "#60a5fa"},
		Light: &themes.Colors{Ground: "#f7f9fc", Surface: "#ffffff", Fg: "#151a26", Muted: "#5c667d", Accent: "#2563eb"},
	}
	saved := false
	a.Store.SaveCustomTheme(custom, true, func(_ themes.Theme, err error) {
		if err != nil {
			t.Errorf("SaveCustomTheme: %v", err)
		}
		saved = true
	})
	run(func() bool { return saved })

	a.Store.Server.Read = time.Now()
	a.GoSettings("appearance")
	tt := stillTester(a.View, 1280, 1400)
	t.Cleanup(tt.Close)
	for range 6 {
		tt.Frame()
	}

	// 1. Clean draft: clicking a preset card closes Theme Studio and switches immediately with no dialog.
	a.openThemeEditor(&custom, false, a.uiCtx())
	tt.Frame()
	if a.themeEd.isDirty() {
		t.Fatal("freshly opened theme draft should not be dirty")
	}
	if err := tt.Click("Midnight OLED"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.set.edit.confirm != nil {
		t.Fatalf("clean draft preset click opened confirm dialog: %+v", a.set.edit.confirm)
	}
	if a.themeEd.open {
		t.Fatal("clean draft preset click should close Theme Studio")
	}
	if got := a.activeThemeSelection().ThemeID; got != "oled" {
		t.Fatalf("active theme = %q, want oled", got)
	}

	// 2. Dirty draft: clicking a preset card prompts before discarding; Cancel preserves edits.
	a.openThemeEditor(&custom, false, a.uiCtx())
	tt.Frame()
	a.themeEd.draft.Name = "Midnight Edited"
	a.themeEd.draft.Dark.Accent = "#f472b6"
	bumpSignal(a.sig.revThemeDraft)
	tt.Frame()
	if !a.themeEd.isDirty() {
		t.Fatal("modified theme draft should be dirty")
	}
	if err := tt.Click("Warm Vinyl"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.set.edit.confirm == nil || !a.set.edit.confirm.Open {
		t.Fatal("dirty draft preset click should open discard confirmation dialog")
	}
	if !tt.HasText(locales.SettingsThemeDiscardTitle()) || !tt.HasText(locales.SettingsThemeDiscardBody()) {
		t.Fatal("discard confirmation title/body not visible")
	}
	if !a.themeEd.open || a.activeThemeSelection().ThemeID == "warm-vinyl" {
		t.Fatal("preset switch applied before discard confirmation")
	}

	// Cancel keeps Theme Studio open and preserves edits.
	if err := tt.Click(locales.ActionCancel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.set.edit.confirm != nil {
		t.Fatalf("confirm dialog still open after Cancel: %+v", a.set.edit.confirm)
	}
	if !a.themeEd.open || a.themeEd.draft.Name != "Midnight Edited" || a.themeEd.draft.Dark.Accent != "#f472b6" {
		t.Fatalf("Cancel did not preserve edits: open=%v name=%q accent=%q", a.themeEd.open, a.themeEd.draft.Name, a.themeEd.draft.Dark.Accent)
	}

	// Confirming Discard closes Theme Studio and switches to Warm Vinyl.
	if err := tt.Click("Warm Vinyl"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(locales.ActionDiscard()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.themeEd.open {
		t.Fatal("Theme Studio stayed open after Discard")
	}
	if got := a.activeThemeSelection().ThemeID; got != "warm-vinyl" {
		t.Fatalf("active theme after Discard = %q, want warm-vinyl", got)
	}

	// 2b. Clean vs dirty Cancel button in Theme Studio.
	a.openThemeEditor(&custom, false, a.uiCtx())
	tt.Frame()
	if err := tt.Click(locales.ActionCancel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.set.edit.confirm != nil || a.themeEd.open {
		t.Fatalf("clean Cancel should close immediately without dialog: confirm=%+v open=%v", a.set.edit.confirm, a.themeEd.open)
	}
	a.openThemeEditor(&custom, false, a.uiCtx())
	a.themeEd.draft.Name = "Unsaved Rename"
	bumpSignal(a.sig.revThemeDraft)
	tt.Frame()
	if err := tt.Click(locales.ActionCancel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.set.edit.confirm == nil || !a.set.edit.confirm.Open || !a.themeEd.open {
		t.Fatalf("dirty Cancel should open discard dialog while keeping editor open: confirm=%+v open=%v", a.set.edit.confirm, a.themeEd.open)
	}
	if err := tt.Click(locales.ActionDiscard()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.themeEd.open {
		t.Fatal("Theme Studio stayed open after confirming Discard on Cancel")
	}

	hasCustomTheme := func(id string) bool {
		for _, ct := range a.Store.Themes.Custom {
			if ct.ID == id {
				return true
			}
		}
		return false
	}

	// 3. Delete custom theme: prompts with danger dialog naming the theme; Cancel keeps editor open; Delete removes it.
	a.openThemeEditor(&custom, false, a.uiCtx())
	a.themeEd.draft.Dark.Accent = "#38bdf8"
	bumpSignal(a.sig.revThemeDraft)
	tt.Frame()

	// Click the Theme Studio footer Delete button.
	if err := tt.Click(locales.ActionDelete()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	pc := a.set.edit.confirm
	if pc == nil || !pc.Open || !pc.Danger {
		t.Fatalf("expected open danger confirm dialog for theme delete, got %+v", pc)
	}
	if pc.Title != locales.SettingsThemeDeleteTitle("Midnight Studio") {
		t.Fatalf("delete confirm title = %q, want %q", pc.Title, locales.SettingsThemeDeleteTitle("Midnight Studio"))
	}
	if !a.themeEd.open {
		t.Fatal("Theme Studio closed before confirming delete")
	}
	if !hasCustomTheme("midnight-studio") {
		t.Fatal("custom theme deleted before confirmation")
	}

	// Cancel keeps Theme Studio open and edits intact.
	if err := tt.Click(locales.ActionCancel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.themeEd.open || a.themeEd.draft.Dark.Accent != "#38bdf8" {
		t.Fatalf("Cancel on delete did not preserve editor state: open=%v accent=%q", a.themeEd.open, a.themeEd.draft.Dark.Accent)
	}

	// Confirming Delete closes Theme Studio and deletes the custom theme.
	if err := tt.Click(locales.ActionDelete()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.set.edit.confirm == nil {
		t.Fatal("expected confirm dialog to reopen on Delete")
	}
	// Click the confirmation dialog's Delete button (the dialog sits above the page).
	if err := tt.Click(locales.ActionDelete()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	run(func() bool { return !hasCustomTheme("midnight-studio") })
	if a.themeEd.open {
		t.Fatal("Theme Studio stayed open after confirming delete")
	}
}
