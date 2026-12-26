package ui

import (
	"bytes"
	"image/color"
	"io"
	"net/http"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/store"
	wallpaperui "amdl/apps/desktop/internal/ui/wallpaper"
	"amdl/internal/client"
	"amdl/internal/domain"
	"amdl/internal/themes"
)

func TestAlbumGlassPlaybackPriorityAndClearFadeOut(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	redPNG := encodeSolidPNG(t, color.RGBA{R: 235, G: 45, B: 45, A: 255})
	bluePNG := encodeSolidPNG(t, color.RGBA{R: 35, G: 95, B: 240, A: 255})
	greenPNG := encodeSolidPNG(t, color.RGBA{R: 35, G: 215, B: 95, A: 255})

	const (
		redURL   = "https://example.test/cover-red/{w}x{h}bb.png"
		blueURL  = "https://example.test/cover-blue/{w}x{h}bb.png"
		greenURL = "https://example.test/cover-green/{w}x{h}bb.png"
	)

	newFixture := func(t *testing.T, withJob bool) (*App, *Playback, *ui.Tester, func()) {
		t.Helper()
		a, _ := newTestApp(remoteSettings())
		a.Theme = "dark"
		a.PageMotion = true
		a.FlatBackdrop = true
		a.EdgeFades = false
		a.Store.SetActiveTheme(themes.Selection{ThemeID: "album-glass"})
		a.Store.Library.AppleSync = &client.AppleLibraryStatus{
			Accounts: []client.AppleLibraryAccountStatus{{AccountID: "jp", Region: "jp", Default: true, Enabled: true, Available: true, State: "ready"}},
		}
		if withJob {
			a.Store.Jobs = []*store.Job{{
				Job: domain.Job{
					ID:         "job-red",
					Status:     domain.JobCompleted,
					ArtworkURL: redURL,
				},
			}}
		}
		artPosted := make(chan func(), 64)
		a.Art = artwork.NewWith(func(fn func()) {
			artPosted <- fn
		}, roundTripFunc(func(req *http.Request) (*http.Response, error) {
			body := redPNG
			switch {
			case bytes.Contains([]byte(req.URL.Path), []byte("cover-blue")):
				body = bluePNG
			case bytes.Contains([]byte(req.URL.Path), []byte("cover-green")):
				body = greenPNG
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"image/png"}},
				Body:       io.NopCloser(bytes.NewReader(body)),
			}, nil
		}))
		a.wallpapers = wallpaperui.NewCache()
		for _, pair := range []struct {
			u string
			b []byte
		}{
			{redURL, redPNG},
			{blueURL, bluePNG},
			{greenURL, greenPNG},
		} {
			if _, err := a.wallpapers.PutBytes("album:"+pair.u, pair.b); err != nil {
				t.Fatal(err)
			}
		}
		p := NewPlayback()
		p.Available.Set(true)
		a.Player = p
		a.SyncStore()

		tt := ui.NewTester(a.View, 640, 400)
		t.Cleanup(tt.Close)
		tt.SetScale(1)
		tt.SetDark(true)
		tt.Frame()

		settle := func() {
			for range 8 {
				for {
					select {
					case fn := <-artPosted:
						fn()
					default:
						goto drained
					}
				}
			drained:
				tt.Advance(100 * time.Millisecond)
			}
		}
		return a, p, tt, settle
	}

	tracks := []listening.Track{
		{ID: "t-blue", Title: "Blue Track", Artist: "Artist", Album: "Blue", Cover: blueURL, Duration: 180 * time.Second},
		{ID: "t-green", Title: "Green Track", Artist: "Artist", Album: "Green", Cover: greenURL, Duration: 200 * time.Second},
	}

	t.Run("playback_priority_across_tabs_and_track_switch", func(t *testing.T) {
		a, p, tt, settle := newFixture(t, true)

		// Without active playback, idle screens fall back to job cover,
		// while ScreenAlbum uses the currently opened album cover.
		if got := ui.Untrack(a.currentWallpaperCoverTpl); got != redURL {
			t.Fatalf("idle fallback cover = %q, want %q", got, redURL)
		}
		a.OpenAlbum(client.SearchHit{ID: "alb-blue", Type: "album", Name: "Blue Album", ArtworkURL: blueURL})
		tt.Frame()
		if got := ui.Untrack(a.currentWallpaperCoverTpl); got != blueURL {
			t.Fatalf("idle ScreenAlbum cover = %q, want %q", got, blueURL)
		}
		a.Back()
		tt.Frame()

		// Start playback of Blue track -> locked across every tab (including paused).
		p.Begin(tracks, listening.Start{Index: 0})
		p.Update(listening.Status{ID: "t-blue", Index: 0, Playing: true, Duration: 180 * time.Second})
		settle()

		for _, sc := range []Screen{ScreenHome, ScreenQueue, ScreenLibrary, ScreenRecognize, ScreenSettings} {
			a.Go(sc)
			tt.Frame()
			if got := ui.Untrack(a.currentWallpaperCoverTpl); got != blueURL {
				t.Fatalf("screen %v with active playback returned cover %q, want %q", sc, got, blueURL)
			}
		}
		// Pause playback: still anchored to the paused track cover.
		p.Update(listening.Status{ID: "t-blue", Index: 0, Playing: false, Duration: 180 * time.Second})
		a.Go(ScreenQueue)
		tt.Frame()
		if got := ui.Untrack(a.currentWallpaperCoverTpl); got != blueURL {
			t.Fatalf("paused playback cover = %q, want %q", got, blueURL)
		}
		bluePx := testPixel(t, tt, 620, 380)
		if int(bluePx.B)-int(bluePx.R) < 12 || int(bluePx.B)-int(bluePx.G) < 8 {
			t.Fatalf("expected blue-tinted Album Glass canvas while blue track active, got %v", bluePx)
		}

		// Switching tracks updates Album Glass cover live to Green.
		p.Update(listening.Status{ID: "t-green", Index: 1, Playing: true, Duration: 200 * time.Second})
		settle()
		if got := ui.Untrack(a.currentWallpaperCoverTpl); got != greenURL {
			t.Fatalf("after track change cover = %q, want %q", got, greenURL)
		}
		greenPx := testPixel(t, tt, 620, 380)
		if int(greenPx.G)-int(greenPx.R) < 12 || int(greenPx.G)-int(greenPx.B) < 8 {
			t.Fatalf("expected green-tinted Album Glass canvas after track switch, got %v", greenPx)
		}

		// Stopping playback falls back cleanly to the idle job cover.
		p.Clear()
		settle()
		if got := ui.Untrack(a.currentWallpaperCoverTpl); got != redURL {
			t.Fatalf("after stopping playback with red job, cover = %q, want %q", got, redURL)
		}
		if w := tt.OwnedWrites(); len(w) > 0 {
			t.Fatalf("playback priority transitions triggered OwnedWrites: %v", w)
		}
	})

	t.Run("stop_and_leave_album_fade_to_ground_without_owned_writes", func(t *testing.T) {
		a, p, tt, settle := newFixture(t, false)
		agDarkGround := CompileTokens(BuiltinThemeByID("album-glass"), true, s.Color{}).Ground

		// Play Green track on an otherwise empty store.
		p.Begin(tracks, listening.Start{Index: 1})
		p.Update(listening.Status{ID: "t-green", Index: 1, Playing: true, Duration: 200 * time.Second})
		settle()
		greenPx := testPixel(t, tt, 620, 380)
		if int(greenPx.G)-int(greenPx.R) < 12 {
			t.Fatalf("expected green Album Glass canvas before stop, got %v", greenPx)
		}

		// Stop playback with no fallback jobs: old cover MUST clear and fade
		// smoothly back to solid Ground (never stay stuck on green cover).
		p.Clear()
		tt.Frame()
		if got := ui.Untrack(a.currentWallpaperCoverTpl); got != "" {
			t.Fatalf("after stopping playback with empty store, cover = %q, want empty", got)
		}
		tt.Advance(140 * time.Millisecond)
		midPx := testPixel(t, tt, 620, 380)
		settle()
		groundPx := testPixel(t, tt, 620, 380)
		if absInt(int(groundPx.R)-int(agDarkGround.R)) > 3 ||
			absInt(int(groundPx.G)-int(agDarkGround.G)) > 3 ||
			absInt(int(groundPx.B)-int(agDarkGround.B)) > 3 {
			t.Fatalf("after stopping playback with empty store, canvas stuck on old cover: got %v want Ground %v", groundPx, agDarkGround)
		}
		if int(midPx.G) <= int(groundPx.G)+2 {
			t.Fatalf("expected smooth fade-out from green to Ground (mid=%v settled=%v)", midPx, groundPx)
		}

		// Visiting an album while idle then leaving with empty store also clears
		// back to Ground instead of locking onto the visited album.
		a.OpenAlbum(client.SearchHit{ID: "alb-blue-2", Type: "album", Name: "Blue Album", ArtworkURL: blueURL})
		settle()
		albPx := testPixel(t, tt, 620, 380)
		if int(albPx.B)-int(albPx.R) < 12 {
			t.Fatalf("expected blue cover while viewing album, got %v", albPx)
		}
		a.Back()
		settle()
		afterLeavePx := testPixel(t, tt, 620, 380)
		if absInt(int(afterLeavePx.R)-int(agDarkGround.R)) > 3 ||
			absInt(int(afterLeavePx.G)-int(agDarkGround.G)) > 3 ||
			absInt(int(afterLeavePx.B)-int(agDarkGround.B)) > 3 {
			t.Fatalf("leaving album with empty store stayed stuck on album cover: got %v want Ground %v", afterLeavePx, agDarkGround)
		}

		// Toggle blur=0 -> blur=26 -> non-wallpaper theme -> album-glass and
		// verify zero OwnedWrites / Untracked / StaticEffects diagnostics.
		customSharp := BuiltinThemeByID("album-glass").Clone()
		customSharp.ID = "album-glass-sharp-check"
		customSharp.Background.Blur = ptrFloat32(0)
		a.Store.SaveCustomTheme(customSharp, true, nil)
		p.Begin(tracks, listening.Start{Index: 0})
		p.Update(listening.Status{ID: "t-blue", Index: 0, Playing: true, Duration: 180 * time.Second})
		a.SyncStore()
		settle()
		p.Clear()
		settle()
		a.Store.SetActiveTheme(themes.Selection{ThemeID: "default"})
		a.SyncStore()
		tt.Frame()
		a.Store.SetActiveTheme(themes.Selection{ThemeID: "album-glass"})
		a.SyncStore()
		tt.Frame()

		if w := tt.OwnedWrites(); len(w) > 0 {
			t.Fatalf("Album Glass lifecycle triggered OwnedWrites: %v", w)
		}
		if u := tt.Untracked(); len(u) > 0 {
			t.Fatalf("Album Glass lifecycle triggered Untracked reads: %v", u)
		}
		if st := tt.StaticEffects(); len(st) > 0 {
			t.Fatalf("Album Glass lifecycle triggered StaticEffects: %v", st)
		}
	})
}

func TestAlbumGlassLightFrostedSidebarAndDarkBrightCoverProtection(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	ag := BuiltinThemeByID("album-glass")

	// 1. Light & Dark Album Glass sidebar opacity is an airy frosted glass
	//    (well below the old 0.78 / 0.88 opaque slab) while preserving contrast.
	for _, tc := range []struct {
		name         string
		dark         bool
		minOp, maxOp float32
		worstCover   s.Color
		coverLabel   string
	}{
		{"dark-pink-the-book", true, 0.28, 0.44, s.RGB(243, 142, 176), "bright pink"},
		{"dark-pure-white", true, 0.28, 0.44, s.RGB(255, 255, 255), "pure white"},
		{"dark-deep-navy", true, 0.28, 0.44, s.RGB(22, 28, 48), "deep navy"},
		{"light-pitch-black", false, 0.34, 0.50, s.RGB(4, 4, 6), "pitch black"},
		{"light-vivid-pink", false, 0.34, 0.50, s.RGB(232, 93, 138), "vivid pink"},
	} {
		tok := CompileTokens(ag, tc.dark, s.Color{})
		baseOp := float32(tok.SidebarBg.A) / 255
		if baseOp < tc.minOp || baseOp > tc.maxOp {
			t.Fatalf("%s: base SidebarBg opacity = %.3f, want airy frosted range [%.2f, %.2f]", tc.name, baseOp, tc.minOp, tc.maxOp)
		}
		ent := &wallpaperEntry{
			HasStats:    true,
			AvgColor:    tc.worstCover,
			TopAvgColor: tc.worstCover,
			BrightColor: tc.worstCover,
			DarkColor:   tc.worstCover,
		}
		baseDim := ThemeBackgroundDim(ag, tc.dark)
		effDim := wallpaperui.AdaptiveAlbumVeilDim(baseDim, ent, &tok)
		ground := wallpaperui.OpaqueColor(tok.Ground)
		canvas := tc.worstCover.Mix(ground, effDim)

		// Verify canvas primary/muted text, wash cards, and status badges meet >= 4.5:1.
		canvasPairs := []struct {
			label   string
			fg      s.Color
			overlay s.Color
		}{
			{"Fg", tok.Fg, s.Color{}},
			{"Muted", tok.Muted, s.Color{}},
			{"Muted@Wash", tok.Muted, tok.Wash},
			{"OK@OKSoft", tok.OK, tok.OKSoft},
			{"Warn@WarnSoft", tok.Warn, tok.WarnSoft},
			{"Bad@BadSoft", tok.Bad, tok.BadSoft},
			{"Accent@AccentSoft", tok.Accent, tok.AccentSoft},
		}
		for _, cp := range canvasPairs {
			if Contrast(wallpaperui.OpaqueColor(cp.fg), wallpaperui.CompositeOver(ground, cp.overlay)) < 4.5 {
				continue
			}
			if ratio := Contrast(wallpaperui.OpaqueColor(cp.fg), wallpaperui.CompositeOver(canvas, cp.overlay)); ratio < 4.5 {
				t.Errorf("%s (%s): canvas %s contrast = %.2f < 4.5 (effDim=%.3f, canvas=%v)", tc.name, tc.coverLabel, cp.label, ratio, effDim, canvas)
			}
		}

		// Verify main sidebar keeps airy frosted opacity and passes >= 4.5:1 for
		// nav text, selected pill (Track), mini-player / server card (Wash), and status pills.
		sbOp := wallpaperui.AdaptiveSidebarGlassOpacity(baseOp, ent, effDim, &tok)
		if sbOp > baseOp+0.02 {
			t.Errorf("%s: Album Glass sidebar unexpectedly thickened from %.3f to %.3f", tc.name, baseOp, sbOp)
		}
		sbOpaque := wallpaperui.OpaqueColor(tok.SidebarBg)
		sbComp := canvas.Mix(sbOpaque, sbOp)
		for _, sp := range []struct {
			label   string
			fg      s.Color
			overlay s.Color
		}{
			{"Fg", tok.Fg, s.Color{}},
			{"Muted", tok.Muted, s.Color{}},
			{"Fg@Track", tok.Fg, tok.Track},
			{"Muted@Track", tok.Muted, tok.Track},
			{"Muted@Wash", tok.Muted, tok.Wash},
			{"Warn@Wash", tok.Warn, tok.Wash},
			{"Bad@Wash", tok.Bad, tok.Wash},
		} {
			if Contrast(wallpaperui.OpaqueColor(sp.fg), wallpaperui.CompositeOver(sbOpaque, sp.overlay)) < 4.5 {
				continue
			}
			if ratio := Contrast(wallpaperui.OpaqueColor(sp.fg), wallpaperui.CompositeOver(sbComp, sp.overlay)); ratio < 4.5 {
				t.Errorf("%s (%s): sidebar %s contrast = %.2f < 4.5 (sbOp=%.3f, sbComp=%v)", tc.name, tc.coverLabel, sp.label, ratio, sbOp, sbComp)
			}
		}
	}

	// 2. Extreme pure-white 15%-dim custom wallpaper in Dark mode (Plan A):
	//    sidebar lifts frosted opacity just enough to keep sidebar Fg/Muted/status >= 4.5:1.
	a, _ := newTestApp(remoteSettings())
	a.Theme = "dark"
	a.FlatBackdrop = true
	a.EdgeFades = false
	a.wallpapers = wallpaperui.NewCache()
	whitePNG := encodeSolidPNG(t, color.RGBA{255, 255, 255, 255})
	const whiteURL = "https://example.invalid/extreme-white-sidebar.png"
	if _, err := a.wallpapers.PutBytes(whiteURL, whitePNG); err != nil {
		t.Fatal(err)
	}
	blur0 := float32(0)
	dim15 := float32(0.15)
	card78 := float32(0.78)
	th := BuiltinThemeByID("default").Clone()
	th.ID = "extreme-white-sidebar-test"
	th.DarkBackground = &themes.Background{
		Mode: "image", ImageURL: whiteURL, Blur: &blur0, Dim: &dim15, CardOpacity: &card78,
	}
	a.Store.SaveCustomTheme(th, true, nil)
	a.SyncStore()

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.SetScale(1)
	tt.SetDark(true)
	tt.Frame()
	tt.Advance(60 * time.Millisecond)

	tok := CompileTokens(&th, true, s.Color{})
	effSB := a.effectiveSidebarBg(a.uiCtx(), &th, true)
	if float32(effSB.A)/255 <= float32(tok.SidebarBg.A)/255+0.15 {
		t.Fatalf("expected sidebar frosted opacity to lift on pure-white 15%%-dim dark wallpaper: base=%d eff=%d", tok.SidebarBg.A, effSB.A)
	}
	// Sample rendered sidebar background vs bare white main canvas (open top-right margin).
	sbPx := testPixel(t, tt, 120, 320)
	mainPx := testPixel(t, tt, 1200, 90)
	if mainPx.R < 180 {
		t.Fatalf("expected bright white main canvas at probe, got %v", mainPx)
	}
	sbColor := s.RGB(sbPx.R, sbPx.G, sbPx.B)
	if ratio := Contrast(tok.Fg, sbColor); ratio < 4.5 {
		t.Fatalf("sidebar Fg contrast over extreme pure-white 15%%-dim wallpaper = %.2f < 4.5 (px=%v)", ratio, sbPx)
	}
	if ratio := Contrast(tok.Muted, sbColor); ratio < 4.5 {
		t.Fatalf("sidebar Muted contrast over extreme pure-white 15%%-dim wallpaper = %.2f < 4.5 (px=%v)", ratio, sbPx)
	}
}
