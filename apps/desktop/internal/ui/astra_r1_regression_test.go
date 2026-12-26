package ui

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	wallpaperui "amdl/apps/desktop/internal/ui/wallpaper"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
	"amdl/internal/themes"
)

// TestAstraB1SideSwitchUploadAndURLErrorIsolation reproduces Astra B1:
//  1. Light has an independent image URL; Dark starts an async PNG upload, then
//     switches to Light before upload returns -> Light's URL must stay intact
//     and Dark's late callback must NOT write AssetID into Light.
//  2. Dark enters an invalid URL error -> switching to Light clears bgURLErr.
func TestAstraB1SideSwitchUploadAndURLErrorIsolation(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	uploadStarted := make(chan struct{}, 1)
	releaseUpload := make(chan struct{})
	const uploadedAssetID = "0123456789abcdef0123456789abcdef.png"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/themes" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(themes.Snapshot{Active: themes.Selection{ThemeID: "default"}})
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/themes/assets" {
			select {
			case uploadStarted <- struct{}{}:
			default:
			}
			<-releaseUpload
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(themes.AssetMeta{
				AssetID:     uploadedAssetID,
				URL:         themes.AssetURL(uploadedAssetID),
				ContentType: "image/png",
				Width:       64,
				Height:      64,
				Bytes:       64,
			})
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	cl, err := client.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	a, th := threadAppOn(t, remoteSettings(), cl, nil)
	a.Theme = "dark"
	a.GoSettings("appearance")

	base := BuiltinThemeByID("default").Clone()
	base.DarkBackground = &themes.Background{Mode: "image"}
	base.LightBackground = &themes.Background{Mode: "image", ImageURL: "https://example.invalid/light-only.png"}

	pngBytes := encodeSolidPNG(t, color.RGBA{10, 200, 30, 255})
	a.PickImageFile = func(done func(name, contentType string, data []byte, errMsg string)) {
		done("dark.png", "image/png", pngBytes, "")
	}

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.SetDark(true)
	a.openThemeEditor(&base, false, a.uiCtx())
	tt.Frame()

	// Trigger upload on Dark side, wait until HTTP request is in flight.
	if err := tt.Click(locales.SettingsThemeChooseImage()); err != nil {
		t.Fatalf("click choose image: %v", err)
	}
	tt.Frame()
	select {
	case <-uploadStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for theme asset upload request")
	}

	clickStudioSide := func(label, wantSide string) {
		t.Helper()
		var best ui.Point
		var bestY float32
		found := false
		for _, n := range tt.AccessAll() {
			if n.Name == label && n.Bounds.W > 0 && n.Bounds.H > 0 && (!found || n.Bounds.Y > bestY) {
				bestY = n.Bounds.Y
				best = n.Bounds.Center()
				found = true
			}
		}
		if !found {
			t.Fatalf("Theme Studio side segment %q not found", label)
		}
		tt.ClickAt(best)
		tt.Frame()
		if got := a.ensureThemeEditor().PreviewSide; got != wantSide {
			t.Fatalf("clicking Theme Studio %q did not switch previewSide: got %q, want %q", label, got, wantSide)
		}
	}

	// Switch to Light side BEFORE upload completes.
	clickStudioSide(locales.SettingsThemeEditLight(), "light")

	// Complete the stale Dark upload and pump UI frames.
	close(releaseUpload)
	th.Until(func() bool { return !a.Store.Themes.Uploading })
	th.Drain()
	tt.Frame()

	ed := a.ensureThemeEditor()
	lightBG := ed.Draft.BackgroundFor(false)
	if lightBG == nil || lightBG.ImageURL != "https://example.invalid/light-only.png" {
		t.Fatalf("Light ImageURL was clobbered by stale Dark upload: %+v", lightBG)
	}
	if lightBG.AssetID != "" {
		t.Fatalf("Light AssetID polluted by stale Dark upload: %q", lightBG.AssetID)
	}

	// Verify invalid URL error on Dark does not bleed onto Light when switching sides.
	clickStudioSide(locales.SettingsThemeEditDark(), "dark")
	urlField, ok := tt.AccessByRole(ui.RoleTextField, locales.SettingsThemeImageURLPlaceholder())
	if !ok {
		t.Fatal("URL input not found on Dark side")
	}
	tt.ClickAt(urlField.Bounds.Center())
	tt.Type("ftp://invalid.example/bad.png")
	tt.Frame()
	if ed.BgURLErr == "" {
		t.Fatal("expected bgURLErr on Dark side for ftp:// URL")
	}
	clickStudioSide(locales.SettingsThemeEditLight(), "light")
	if ed.BgURLErr != "" {
		t.Fatalf("Dark invalid URL error leaked onto Light side: %q", ed.BgURLErr)
	}
	if tt.HasText(locales.SettingsThemeInvalidURL()) {
		t.Fatal("Light side displayed Dark side's invalid URL error text")
	}
}

// TestAstraB2FirstWallpaperEditPreservesOtherSideAndPreset reproduces Astra B2:
//  1. Default theme: enabling Album wallpaper on Dark must NOT enable it on Light.
//  2. Partial preset (Background + LightBackground, DarkBackground == nil, like
//     legacy Album Glass): editing Blur on Dark must preserve Mode="album" and
//     CardOpacity=0.74 without clobbering either side.
func TestAstraB2FirstWallpaperEditPreservesOtherSideAndPreset(t *testing.T) {
	t.Parallel()

	// Case 1: Default theme, enable Album on Dark -> Light stays "none".
	a, _ := newTestApp(remoteSettings())
	ed := a.ensureThemeEditor()
	ed.Draft = BuiltinThemeByID("default").Clone()
	ed.PreviewSide = "dark"

	bgDark := ed.EnsureBackground()
	bgDark.Mode = "album"
	if got := ed.Draft.BackgroundFor(true); got == nil || got.Mode != "album" {
		t.Fatalf("Dark mode = %+v, want album", got)
	}
	if got := ed.Draft.BackgroundFor(false); got == nil || got.Mode != "none" {
		t.Fatalf("Light side contaminated by Dark edit: %+v, want mode=none", got)
	}

	// Case 2: Album Glass with legacy partial shape (Background + LightBackground,
	// DarkBackground == nil): editing only Blur on Dark keeps Mode=album & CardOpacity=0.74.
	ed2 := &themeEditorState{}
	ag := BuiltinThemeByID("album-glass").Clone()
	ag.DarkBackground = nil // force legacy partial-side shape from Astra B2
	ed2.Draft = ag
	ed2.PreviewSide = "dark"

	darkBG := ed2.EnsureBackground()
	darkBG.Blur = ptrFloat32(18)

	if darkBG.Mode != "album" {
		t.Fatalf("Dark Mode lost after editing Blur: got %q, want %q", darkBG.Mode, "album")
	}
	if darkBG.CardOpacity == nil || *darkBG.CardOpacity != 0.74 {
		t.Fatalf("Dark CardOpacity lost after editing Blur: got %v, want 0.74", darkBG.CardOpacity)
	}
	lightBG := ed2.Draft.BackgroundFor(false)
	if lightBG == nil || lightBG.Mode != "album" || lightBG.Blur == nil || *lightBG.Blur != 26 || lightBG.Dim == nil || *lightBG.Dim != 0.80 || lightBG.CardOpacity == nil || *lightBG.CardOpacity != 0.84 {
		t.Fatalf("Light Album Glass mutated by Dark Blur edit: %+v", lightBG)
	}
}

// TestAstraR1ShortInvalidRemoteAssetIDNoPanicAndSanitized reproduces Astra R1:
// Remote GET /api/v1/themes returning light_background.asset_id="abc" must be
// scrubbed via themes.ValidateAssetID on client load, and even direct in-memory
// short asset IDs must never panic when rendering the Theme Studio.
func TestAstraR1ShortInvalidRemoteAssetIDNoPanicAndSanitized(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	badTheme := BuiltinThemeByID("default").Clone()
	badTheme.ID = "bad-remote-asset"
	badTheme.Name = "Bad Remote"
	badTheme.LightBackground = &themes.Background{Mode: "image", AssetID: "abc"}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/themes" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(themes.Snapshot{
				Active: themes.Selection{ThemeID: badTheme.ID},
				Themes: []themes.Theme{badTheme},
			})
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	cl, err := client.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	a, th := threadAppOn(t, remoteSettings(), cl, nil)
	a.Store.LoadThemes()
	th.Until(func() bool { return a.Store.Themes.Loaded })
	th.Drain()

	loaded := a.Store.Themes.CustomTheme(badTheme.ID)
	if loaded == nil {
		t.Fatal("expected remote theme loaded into Store")
	}
	if loaded.LightBackground != nil && loaded.LightBackground.AssetID != "" {
		t.Fatalf("invalid short asset_id %q was not scrubbed on LoadThemes", loaded.LightBackground.AssetID)
	}

	// Defense in depth: even if an unvalidated short asset_id="abc" enters draft directly,
	// rendering Theme Studio on Light side must not panic with slice bounds [:12].
	uiApp, _ := newTestApp(remoteSettings())
	uiApp.Theme = "light"
	uiApp.GoSettings("appearance")
	tt := stillTester(uiApp.View, 1280, 1400)
	t.Cleanup(tt.Close)
	tt.SetDark(false)
	tt.Frame()
	uiApp.openThemeEditor(&badTheme, false, uiApp.uiCtx())
	tt.Frame()
	if !tt.HasText("abc") {
		t.Fatalf("expected short asset_id rendered safely without panic, texts=%v", tt.Texts())
	}
}

// TestAstraR2SideAwareWallpaperCardsAndRendering reproduces Astra R2:
// Dark CardOpacity=1.0 + Light CardOpacity=0.60 -> wallpaperCards() must return
// true on Light and false on Dark; Dark-only wallpaper must return hasWallpaper=false
// on Light.
func TestAstraR2SideAwareWallpaperCardsAndRendering(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.Theme = "system"
	th := BuiltinThemeByID("album-glass").Clone()
	th.ID = "split-opacity-test"
	th.DarkBackground = &themes.Background{Mode: "album", CardOpacity: ptrFloat32(1.0)}
	th.LightBackground = &themes.Background{Mode: "album", CardOpacity: ptrFloat32(0.60)}
	a.Store.SaveCustomTheme(th, true, nil)
	a.SyncStore()

	var gotCards, gotHasWall bool
	tt := ui.NewTester(func() {
		a.ensureSignals()
		c := ui.Current()
		ui.Effect(func() {
			gotCards = a.wallpaperCards()
			gotHasWall = a.hasWallpaper(c)
		})
	}, 640, 480)
	t.Cleanup(tt.Close)

	tt.SetDark(true)
	tt.Frame()
	if !gotHasWall || gotCards {
		t.Fatalf("Dark side (CardOpacity=1.0): hasWall=%v wallpaperCards=%v, want true/false", gotHasWall, gotCards)
	}

	tt.SetDark(false)
	tt.Frame()
	if !gotHasWall || !gotCards {
		t.Fatalf("Light side (CardOpacity=0.60): hasWall=%v wallpaperCards=%v, want true/true", gotHasWall, gotCards)
	}

	// Now disable Light wallpaper while keeping Dark wallpaper active.
	th.LightBackground = &themes.Background{Mode: "none"}
	a.Store.SaveCustomTheme(th, true, nil)
	a.SyncStore()
	tt.Frame()
	if gotHasWall || gotCards {
		t.Fatalf("Light side (Mode=none, Dark=album): hasWall=%v wallpaperCards=%v, want false/false", gotHasWall, gotCards)
	}
	tt.SetDark(true)
	tt.Frame()
	if !gotHasWall {
		t.Fatal("Dark side (Mode=album) should still report hasWallpaper=true")
	}
}

// TestAstraR3Wallpaper2DStratifiedLuminanceNoColumnAliasing reproduces Astra R3:
// 256x256 image with left 144 cols pure black and right 112 cols pure white
// (43.75% bright) must NOT alias onto columns 0 & 128 and falsely report 16:1.
func TestAstraR3Wallpaper2DStratifiedLuminanceNoColumnAliasing(t *testing.T) {
	t.Parallel()

	im := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for y := range 256 {
		for x := range 256 {
			if x < 144 {
				im.SetRGBA(x, y, color.RGBA{0, 0, 0, 255})
			} else {
				im.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}

	a, _ := newTestApp(remoteSettings())
	a.wallpapers = wallpaperui.NewCache()
	const wallURL = "https://example.invalid/split-256.png"
	if _, err := a.wallpapers.PutBytes(wallURL, buf.Bytes()); err != nil {
		t.Fatal(err)
	}
	a.wallpapers.Mu.Lock()
	ent := a.wallpapers.Entries[wallURL]
	hasStats := ent != nil && ent.HasStats
	bright := style.Color{}
	if ent != nil {
		bright = ent.BrightColor
	}
	a.wallpapers.Mu.Unlock()
	if !hasStats {
		t.Fatal("expected wallpaper stats populated")
	}
	if bright.R < 240 || bright.G < 240 || bright.B < 240 {
		t.Fatalf("2D sampling missed 43.75%% white region: brightColor=%v", bright)
	}

	dim15 := float32(0.15)
	cardOp := float32(0.78)
	th := BuiltinThemeByID("default").Clone()
	th.DarkBackground = &themes.Background{Mode: "image", ImageURL: wallURL, Dim: &dim15, CardOpacity: &cardOp}
	ratio := a.wallpaperCanvasContrast(&th, true, style.Color{})
	if ratio >= 2.0 {
		t.Fatalf("dark contrast over 43.75%% white split wallpaper at 15%% dim = %.2f:1, want < 2.0:1", ratio)
	}
}

// TestAstraR4AsyncAlbumGlassCoverRefreshesContrastReadout reproduces Astra R4:
// When Album Glass opens before cover bytes decode, once the delayed cover
// response arrives and finishes decoding, onAlbumReady must bump revWallpaper
// so Theme Studio's contrast readout updates live without user interaction.
func TestAstraR4AsyncAlbumGlassCoverRefreshesContrastReadout(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var once sync.Once
	coverRequested := make(chan struct{})
	releaseCover := make(chan struct{})
	blackPNG := encodeSolidPNG(t, color.RGBA{0, 0, 0, 255})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(coverRequested) })
		<-releaseCover
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(blackPNG)
	}))
	t.Cleanup(srv.Close)

	a, th := threadAppOn(t, remoteSettings(), nil, srv.Client().Transport)
	a.Theme = "dark"
	a.Store.SetActiveTheme(themes.Selection{ThemeID: "album-glass"})
	// Seed a job with our delayed cover URL template so currentWallpaperCoverTpl picks it up on Settings.
	a.Store.Jobs = []*store.Job{{
		Job: domain.Job{
			ID:         "job-r4-album-glass",
			Status:     domain.JobCompleted,
			ArtworkURL: srv.URL + "/cover-{w}x{h}.png",
		},
	}}
	a.GoSettings("appearance")
	a.SyncStore()

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.SetDark(true)

	ag := BuiltinThemeByID("album-glass").Clone()
	ag.BackgroundFor(true).Dim = ptrFloat32(0.15)
	a.openThemeEditor(&ag, false, a.uiCtx())
	tt.Frame()

	// Wait for the delayed album cover fetch to begin.
	select {
	case <-coverRequested:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for delayed Album Glass cover request")
	}

	// Before cover decodes, conservative fallback models bright cover -> low contrast (< 4.5).
	preRev := a.sig.revWallpaper.Peek()
	preRatio := a.wallpaperCanvasContrast(&a.themeEd.Draft, true, style.Color{})
	if preRatio >= 4.5 {
		t.Fatalf("expected conservative pre-decode contrast < 4.5, got %.2f", preRatio)
	}

	// Release pure-black cover -> onAlbumReady must bump revWallpaper and refresh contrast readout.
	close(releaseCover)
	deadline := time.Now().Add(4 * time.Second)
	refreshed := false
	for time.Now().Before(deadline) {
		th.Drain()
		tt.Advance(25 * time.Millisecond)
		if a.sig.revWallpaper.Peek() > preRev {
			if postRatio := a.wallpaperCanvasContrast(&a.themeEd.Draft, true, style.Color{}); postRatio >= 10.0 {
				joined := strings.Join(tt.Texts(), "\n")
				if strings.Contains(joined, "16.") || strings.Contains(joined, "15.") || strings.Contains(joined, "17.") {
					refreshed = true
					break
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !refreshed {
		t.Fatalf("Theme Studio contrast readout did not refresh after async Album Glass cover decode (rev %d->%d, texts=%v)", preRev, a.sig.revWallpaper.Peek(), tt.Texts())
	}
}

// TestAstraR5LocaleSwitchPermanentlyClearsStaticToastNoResurrection reproduces Astra R5:
// Static pre-formatted toast created in zh-Hans must NOT resurrect when switching
// zh-Hans -> ja -> zh-Hans within the 4s TTL, while Format-backed toasts continue
// re-translating live across all switches.
func TestAstraR5LocaleSwitchPermanentlyClearsStaticToastNoResurrection(t *testing.T) {
	// Serial: SetLocale overrides process-wide catalog state.

	a, _ := newTestApp(remoteSettings())
	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	t.Cleanup(func() { tt.SetLocale("") })

	tt.SetLocale("zh-Hans")
	a.Store.ShowNotice("仅中文旧提示", false)
	a.SyncStore()
	tt.Frame()
	if !tt.HasText("仅中文旧提示") {
		t.Fatal("static zh-Hans toast did not render initially")
	}

	// Switch zh-Hans -> ja -> zh-Hans within 4s TTL: static toast must stay gone.
	tt.SetLocale("ja")
	tt.Frame()
	if tt.HasText("仅中文旧提示") {
		t.Fatal("static zh-Hans toast lingered in ja")
	}
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if tt.HasText("仅中文旧提示") {
		t.Fatal("static zh-Hans toast resurrected after zh-Hans -> ja -> zh-Hans within 4s")
	}

	// Format-backed toast must survive locale roundtrip and translate live.
	a.Store.Notice = store.Notice{
		Text:   locales.StoreSyncingLibrary(),
		Format: locales.StoreSyncingLibrary,
		Locale: "zh-Hans",
		Kind:   store.NoticePending,
		At:     time.Now(),
	}
	bumpSignal(a.sig.revNotice)
	tt.Frame()
	if !tt.HasText(locales.StoreSyncingLibrary()) {
		t.Fatalf("Format-backed toast missing in zh-Hans: want %q", locales.StoreSyncingLibrary())
	}
	tt.SetLocale("ja")
	tt.Frame()
	if !tt.HasText(locales.StoreSyncingLibrary()) {
		t.Fatalf("Format-backed toast failed to translate live to ja: want %q, got %v", locales.StoreSyncingLibrary(), tt.Texts())
	}
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !tt.HasText(locales.StoreSyncingLibrary()) {
		t.Fatalf("Format-backed toast failed to translate live back to zh-Hans: want %q", locales.StoreSyncingLibrary())
	}
}

// TestWallpaperAdaptiveBareInkAndBorderlessTopFeather verifies Plan A:
//  1. Non-wallpaper themes render bare typography with zero top-edge feather.
//  2. Extreme pure-white 15%-dim dark wallpaper flips bare Settings typography
//     to crisp dark charcoal (>= 4.5:1) with ZERO isolated heading pills, ZERO
//     Settings sub-nav background slab (eliminating the 52px top bar seam), and
//     a borderless full-main-width top-edge linear feather protecting top-right
//     window controls.
//  3. Legible wallpapers such as Light Album Glass over a dark cover neither
//     invert bare ink nor paint any top-edge feather.
func TestWallpaperAdaptiveBareInkAndBorderlessTopFeather(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	whitePNG := encodeSolidPNG(t, color.RGBA{255, 255, 255, 255})
	blackPNG := encodeSolidPNG(t, color.RGBA{10, 10, 14, 255})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		if strings.Contains(r.URL.Path, "black") {
			_, _ = w.Write(blackPNG)
			return
		}
		_, _ = w.Write(whitePNG)
	}))
	t.Cleanup(srv.Close)

	a, _ := newTestApp(remoteSettings())
	a.Theme = "dark"
	a.FlatBackdrop = true
	a.EdgeFades = false
	a.GoSettings("appearance")

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.SetScale(1)
	tt.SetDark(true)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Right: 112, ControlsRight: 10, Bottom: 52})
	tt.Frame()

	// 1. Default non-wallpaper theme: heading and top-right window-controls slot
	// sit directly on Ground with zero pill box or top feather.
	hNode, ok := tt.AccessByRole(ui.RoleHeading, locales.SettingsNavAppearance())
	if !ok {
		t.Fatalf("heading %q not found on default theme", locales.SettingsNavAppearance())
	}
	defaultBg := testPixel(t, tt, int(hNode.Bounds.X+hNode.Bounds.W+4), int(hNode.Bounds.Y+hNode.Bounds.H/2))
	canvasBg := testPixel(t, tt, int(hNode.Bounds.X+hNode.Bounds.W+80), int(hNode.Bounds.Y+hNode.Bounds.H/2))
	if defaultBg != canvasBg {
		t.Fatalf("non-wallpaper theme painted unexpected box behind section heading: near=%v canvas=%v", defaultBg, canvasBg)
	}
	defaultWinCtrlPx := testPixel(t, tt, 1280-56, 26)
	if defaultWinCtrlPx != canvasBg {
		t.Fatalf("non-wallpaper theme painted unexpected scrim behind window controls: ctrl=%v canvas=%v", defaultWinCtrlPx, canvasBg)
	}

	// 2. Extreme pure-white wallpaper at 15% dim on Dark mode:
	// bare ink flips to high-contrast charcoal, zero pills/slabs, borderless top feather.
	blur0 := float32(0)
	dim15 := float32(0.15)
	card78 := float32(0.78)
	th := BuiltinThemeByID("default").Clone()
	th.ID = "extreme-white-plan-a-test"
	th.DarkBackground = &themes.Background{
		Mode: "image", ImageURL: srv.URL + "/white.png",
		Blur: &blur0, Dim: &dim15, CardOpacity: &card78,
	}
	a.Store.SaveCustomTheme(th, true, nil)
	a.SyncStore()

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		tt.Advance(40 * time.Millisecond)
		if testPixel(t, tt, 620, 90).R > 180 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	tt.Advance(120 * time.Millisecond)

	bp := a.wallpaperBackdropPalette(a.uiCtx())
	if !bp.Inverted {
		t.Fatalf("expected bare typography palette to invert on pure-white 15%%-dim dark wallpaper")
	}
	effCanvas, _, okEff := a.wallpaperEffectiveCanvasColor(&th, true, style.Color{})
	if !okEff {
		t.Fatal("expected decoded wallpaper effective canvas color")
	}
	if ratio := Contrast(bp.Fg, effCanvas); ratio < 4.5 {
		t.Fatalf("inverted bare heading ink contrast = %.2f < 4.5 (fg=%v canvas=%v)", ratio, bp.Fg, effCanvas)
	}

	hNodeWall, ok := tt.AccessByRole(ui.RoleHeading, locales.SettingsNavAppearance())
	if !ok {
		t.Fatalf("heading %q not found on wallpaper theme", locales.SettingsNavAppearance())
	}
	// No isolated heading pill: pixel immediately next to heading matches bare wallpaper.
	nearHeadPx := testPixel(t, tt, int(hNodeWall.Bounds.X+hNodeWall.Bounds.W+6), int(hNodeWall.Bounds.Y+hNodeWall.Bounds.H/2))
	wallPx := testPixel(t, tt, int(hNodeWall.Bounds.X+hNodeWall.Bounds.W+80), int(hNodeWall.Bounds.Y+hNodeWall.Bounds.H/2))
	if wallPx.R < 180 {
		t.Fatalf("white wallpaper did not render brightly at canvas probe: wallPx=%v", wallPx)
	}
	if absInt(int(nearHeadPx.R)-int(wallPx.R)) > 12 {
		t.Fatalf("unexpected pill/box painted behind bare section heading: near=%v wall=%v", nearHeadPx, wallPx)
	}

	// No Settings sub-navigation background slab (no 52px top seam): empty area
	// inside settings sub-nav matches bare wallpaper brightness.
	subNavPx := testPixel(t, tt, int(sidebarWidth+settingsNavWidth-14), 76)
	if absInt(int(subNavPx.R)-int(wallPx.R)) > 16 {
		t.Fatalf("settings sub-navigation still paints an opaque slab instead of bare canvas: subNav=%v wall=%v", subNavPx, wallPx)
	}

	// Borderless top-edge linear feather spans uniformly across the main pane
	// (same darkness at center x=620 and top-right controls x=1224, no pill cutoff)
	// and lifts white window-control contrast >= 4.5:1 while fading completely by y=76.
	topRightPx := testPixel(t, tt, 1280-56, 26)
	topMidPx := testPixel(t, tt, 620, 26)
	if absInt(int(topRightPx.R)-int(topMidPx.R)) > 8 {
		t.Fatalf("top-edge feather is not borderless full-width (pill cutoff detected): right=%v mid=%v", topRightPx, topMidPx)
	}
	ctrlRatio := Contrast(style.Hex("#eef0f7"), style.RGB(topRightPx.R, topRightPx.G, topRightPx.B))
	if ctrlRatio < 4.5 {
		t.Fatalf("top-edge feather contrast behind white window controls = %.2f < 4.5 (px=%v)", ctrlRatio, topRightPx)
	}
	belowFeatherPx := testPixel(t, tt, 1280-56, 76)
	if absInt(int(belowFeatherPx.R)-int(wallPx.R)) > 8 {
		t.Fatalf("top-edge feather did not fade cleanly to 0 below title bar: below=%v wall=%v", belowFeatherPx, wallPx)
	}

	// 3. Light Album Glass over a dark cover: adaptive veil keeps canvas bright
	// so bare dark text stays native (no inversion) and top-edge feather is OFF.
	a.Theme = "light"
	a.Store.SetActiveTheme(themes.Selection{ThemeID: "album-glass"})
	a.Store.Jobs = []*store.Job{{
		Job: domain.Job{ID: "job-dark-killa", Status: domain.JobCompleted, ArtworkURL: srv.URL + "/black-{w}x{h}.png"},
	}}
	a.SyncStore()
	tt.SetDark(false)
	for range 20 {
		tt.Advance(30 * time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}
	if bpLight := a.wallpaperBackdropPalette(a.uiCtx()); bpLight.Inverted {
		t.Fatalf("Light Album Glass unexpectedly triggered bare-ink inversion: %+v", bpLight)
	}
	if spLight := a.wallpaperTopEdgeFeatherSpec(a.uiCtx()); spLight.active {
		t.Fatalf("Light Album Glass unexpectedly painted top-edge feather: %+v", spLight)
	}
}

// TestJapaneseLibraryMV1280NoTruncation reproduces blind-review #2 (07):
// At 1280x800 in Japanese with 3 accounts (JP/CN/US) on the Music Videos tab,
// neither the count label ("1件のミュージックビデオ") nor the filter placeholder
// ("MVを絞り込む") may truncate with an ellipsis, and the storefront switcher
// must stay completely inside 1280 DIP.
func TestJapaneseLibraryMV1280NoTruncation(t *testing.T) {
	// Serial: SetLocale overrides process-wide catalog state.

	a, _ := newTestApp(remoteSettings())
	a.Store.Library.AppleSync = &client.AppleLibraryStatus{
		Accounts: []client.AppleLibraryAccountStatus{
			{AccountID: "jp", Name: "JP", Region: "jp", Default: true, Enabled: true, Available: true, State: "ready"},
			{AccountID: "cn", Name: "CN", Region: "cn", Enabled: true, Available: true, State: "ready"},
			{AccountID: "us", Name: "US", Region: "us", Enabled: true, Available: true, State: "ready"},
		},
	}
	a.Store.Library.AppleAccount = "jp"
	a.Store.Library.AppleKind = "music-videos"
	a.Store.Library.AppleStatus = store.SearchReady
	a.Store.Library.Apple = client.AppleLibraryPage{
		Total: 1,
		Items: []domain.AppleLibraryItem{{ID: "mv-1", Name: "アドレナ", ArtistName: "YOASOBI"}},
	}
	a.Go(ScreenLibrary)
	a.SyncStore()

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	t.Cleanup(func() { tt.SetLocale("") })
	tt.SetLocale("ja")
	tt.Frame()
	tt.Frame()

	wantCount := appleKindCount("music-videos", 1)
	countRect, ok := tt.Find(wantCount)
	if !ok {
		t.Fatalf("Japanese MV count %q not found on 1280x800: texts=%v", wantCount, tt.Texts())
	}
	countNeeded := a.uiCtx().ShapeText(wantCount, style.Of(style.FontSize(11.5), style.SingleLine(true)), 0).Width
	if countRect.W+0.5 < countNeeded {
		t.Fatalf("Japanese MV count %q truncated: boxW=%.1f < needed=%.1f", wantCount, countRect.W, countNeeded)
	}

	wantPH := locales.LibraryFilterMusicVideos()
	if strings.Contains(wantPH, "…") || strings.Contains(wantPH, "...") {
		t.Fatalf("Japanese MV filter placeholder %q should be concise without ellipsis", wantPH)
	}
	filterNode, ok := tt.AccessByRole(ui.RoleTextField, wantPH)
	if !ok {
		t.Fatalf("Japanese MV filter input %q not found", wantPH)
	}
	phNeeded := a.uiCtx().ShapeText(wantPH, style.Of(style.FontSize(12.5), style.SingleLine(true)), 0).Width
	// TextInput has 16px horizontal padding (6 left + 10 right).
	if filterNode.Bounds.W < phNeeded+16 {
		t.Fatalf("Japanese MV filter input too narrow for placeholder %q: inputW=%.1f < needed=%.1f", wantPH, filterNode.Bounds.W, phNeeded+16)
	}

	usPill, ok := tt.Find("アメリカ合衆国")
	if !ok {
		t.Fatalf("Japanese US storefront pill not found on 1280x800: texts=%v", tt.Texts())
	}
	if usPill.X+usPill.W > 1280.5 {
		t.Fatalf("storefront pill overflowed 1280px viewport: %v", usPill)
	}
}

// TestAstraR2Bug1DarkUploadHTTP500DoesNotLeakToLightViaGlobalErr reproduces
// Astra R2 Bug 1: a delayed Dark upload returning HTTP 500 after switching to
// Light must NOT leak into Light via global Store.Themes.Err or ed.statusMsg.
func TestAstraR2Bug1DarkUploadHTTP500DoesNotLeakToLightViaGlobalErr(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	uploadStarted := make(chan struct{}, 1)
	releaseUpload := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/themes" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(themes.Snapshot{Active: themes.Selection{ThemeID: "default"}})
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/themes/assets" {
			select {
			case uploadStarted <- struct{}{}:
			default:
			}
			<-releaseUpload
			http.Error(w, "dark-upload-failed", http.StatusInternalServerError)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	cl, err := client.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	a, th := threadAppOn(t, remoteSettings(), cl, nil)
	a.Theme = "dark"
	a.GoSettings("appearance")

	base := BuiltinThemeByID("default").Clone()
	base.DarkBackground = &themes.Background{Mode: "image"}
	base.LightBackground = &themes.Background{Mode: "image", ImageURL: "https://example.invalid/light.png"}

	pngBytes := encodeSolidPNG(t, color.RGBA{20, 40, 220, 255})
	a.PickImageFile = func(done func(name, contentType string, data []byte, errMsg string)) {
		done("dark-fail.png", "image/png", pngBytes, "")
	}

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.SetDark(true)
	a.openThemeEditor(&base, false, a.uiCtx())
	tt.Frame()

	if err := tt.Click(locales.SettingsThemeChooseImage()); err != nil {
		t.Fatalf("click choose image: %v", err)
	}
	tt.Frame()
	select {
	case <-uploadStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for theme upload request")
	}

	// Switch to Light side BEFORE the HTTP 500 arrives.
	var lightPt ui.Point
	var bestY float32
	found := false
	for _, n := range tt.AccessAll() {
		if n.Name == locales.SettingsThemeEditLight() && n.Bounds.W > 0 && n.Bounds.H > 0 && (!found || n.Bounds.Y > bestY) {
			bestY = n.Bounds.Y
			lightPt = n.Bounds.Center()
			found = true
		}
	}
	if !found {
		t.Fatal("Theme Studio Light side switch not found")
	}
	tt.ClickAt(lightPt)
	tt.Frame()

	// Release HTTP 500 and drain store callback.
	close(releaseUpload)
	th.Until(func() bool { return !a.Store.Themes.Uploading })
	th.Drain()
	tt.Frame()

	ed := a.ensureThemeEditor()
	if a.Store.Themes.Err != "" {
		t.Fatalf("stale Dark upload HTTP 500 polluted global Store.Themes.Err: %q", a.Store.Themes.Err)
	}
	if ed.StatusMsg != "" {
		t.Fatalf("stale Dark upload HTTP 500 leaked into Light ed.statusMsg: %q", ed.StatusMsg)
	}
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "dark-upload-failed") {
		t.Fatalf("Light side rendered stale Dark upload error text: %v", tt.Texts())
	}
}

// TestAstraR2Bug2WallpaperModeRoundtripSyncsInvalidURLAndError reproduces
// Astra R2 Bug 2: entering an invalid ftp:// URL in Image mode and switching
// Image -> Album -> Image must never leave the invalid URL stranded in the
// input without an error, while valid saved URLs survive the roundtrip intact.
func TestAstraR2Bug2WallpaperModeRoundtripSyncsInvalidURLAndError(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.Theme = "dark"
	a.GoSettings("appearance")

	base := BuiltinThemeByID("default").Clone()
	base.DarkBackground = &themes.Background{Mode: "image"}

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.SetDark(true)
	a.openThemeEditor(&base, false, a.uiCtx())
	tt.Frame()

	// 1. Type invalid URL -> error appears, draft ImageURL stays empty.
	urlField, ok := tt.AccessByRole(ui.RoleTextField, locales.SettingsThemeImageURLPlaceholder())
	if !ok {
		t.Fatal("URL input not found in Image mode")
	}
	tt.ClickAt(urlField.Bounds.Center())
	tt.Type("ftp://invalid.example/bad.png")
	tt.Frame()
	ed := a.ensureThemeEditor()
	if ed.BgURLErr == "" {
		t.Fatal("expected inline validation error for ftp:// URL")
	}
	if got := ed.Draft.BackgroundFor(true).ImageURL; got != "" {
		t.Fatalf("invalid URL unexpectedly saved to draft: %q", got)
	}

	// 2. Roundtrip Image -> Album -> Image: invalid input remains editable in
	// bgURLSig AND restores bgURLErr inline (never silently losing validation),
	// and Save refuses to silently drop the invalid input.
	if err := tt.Click(locales.SettingsThemeBgAlbum()); err != nil {
		t.Fatalf("switch to Album mode: %v", err)
	}
	tt.Frame()
	if err := tt.Click(locales.SettingsThemeBgImage()); err != nil {
		t.Fatalf("switch back to Image mode: %v", err)
	}
	tt.Frame()

	if got := ed.BgURLSig.Peek(); got != "ftp://invalid.example/bad.png" {
		t.Fatalf("typed invalid URL unexpectedly vanished across Image -> Album -> Image: got %q", got)
	}
	if ed.BgURLErr == "" || !tt.HasText(locales.SettingsThemeInvalidURL()) {
		t.Fatalf("Image -> Album -> Image lost inline validation error for invalid ftp:// URL: bgURLErr=%q", ed.BgURLErr)
	}
	a.saveThemeEditorDraft()
	tt.Frame()
	if !ed.Open {
		t.Fatal("saveThemeEditorDraft silently closed and dropped invalid ftp:// URL instead of blocking")
	}

	// 3. Clearing and entering a valid URL must survive Image -> Album -> Image intact.
	if err := tt.Click(locales.SettingsThemeClearImage()); err != nil {
		t.Fatalf("clear invalid URL: %v", err)
	}
	tt.Frame()
	if ed.BgURLErr != "" || ed.BgURLSig.Peek() != "" {
		t.Fatalf("clear did not reset URL/error: url=%q err=%q", ed.BgURLSig.Peek(), ed.BgURLErr)
	}
	urlField2, ok := tt.AccessByRole(ui.RoleTextField, locales.SettingsThemeImageURLPlaceholder())
	if !ok {
		t.Fatal("URL input not found after clearing")
	}
	tt.ClickAt(urlField2.Bounds.Center())
	tt.Type("https://example.invalid/valid.png")
	tt.Frame()
	if ed.BgURLErr != "" {
		t.Fatalf("unexpected error for valid https:// URL: %q", ed.BgURLErr)
	}
	if err := tt.Click(locales.SettingsThemeBgAlbum()); err != nil {
		t.Fatalf("switch to Album mode (valid URL): %v", err)
	}
	tt.Frame()
	if err := tt.Click(locales.SettingsThemeBgImage()); err != nil {
		t.Fatalf("switch back to Image mode (valid URL): %v", err)
	}
	tt.Frame()
	if got := ed.BgURLSig.Peek(); got != "https://example.invalid/valid.png" {
		t.Fatalf("valid URL lost across Image -> Album -> Image: got %q", got)
	}
	if got := ed.Draft.BackgroundFor(true).ImageURL; got != "https://example.invalid/valid.png" {
		t.Fatalf("valid draft URL lost across Image -> Album -> Image: got %q", got)
	}
	if ed.BgURLErr != "" {
		t.Fatalf("unexpected error after valid Image -> Album -> Image: %q", ed.BgURLErr)
	}
}
