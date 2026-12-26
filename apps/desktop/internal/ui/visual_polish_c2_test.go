package ui

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/SyngUp/amcore-hiro-go/player/spatial"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/playerstate"
	"amdl/apps/desktop/internal/store"
	spatialui "amdl/apps/desktop/internal/ui/spatial"
	wallpaperui "amdl/apps/desktop/internal/ui/wallpaper"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/themes"
)

func TestCommit2LightDisabledPrimaryButtonContrast(t *testing.T) {
	t.Parallel()
	for _, th := range BuiltinThemes() {
		for _, dark := range []bool{false, true} {
			tok := CompileTokens(&th, dark, s.Color{})
			theme := themeFromTokens(&tok, 0)
			bg := theme.Resolve(adaptiveInk.PrimaryDisabledBg)
			fg := theme.Resolve(adaptiveInk.PrimaryDisabledInk)
			if ratio := Contrast(fg, bg); ratio < 4.5 {
				t.Errorf("theme %q (dark=%v): disabled primary contrast %.2f < 4.5 (fg=%v bg=%v)", th.ID, dark, ratio, fg, bg)
			}
			// Light mode disabled primary must be neutral grey, not translucent blue.
			if !dark && int(bg.B)-int(bg.R) > 35 {
				t.Errorf("theme %q light disabled primary looks blue-tinted: %v", th.ID, bg)
			}
		}
	}
}

func TestCommit2LightAlbumGlassAndWallpaperCanvasContrast(t *testing.T) {
	t.Parallel()

	// Light Album Glass over a pitch-black cover must lift its veil dim so
	// foreground text keeps >= 4.5:1 readability.
	ag := BuiltinThemeByID("album-glass")
	tokLight := CompileTokens(ag, false, s.Color{})
	blackEnt := &wallpaperEntry{
		HasStats:    true,
		AvgColor:    s.RGB(8, 8, 10),
		DarkColor:   s.RGB(4, 4, 6),
		BrightColor: s.RGB(18, 18, 22),
	}
	baseDim := ThemeBackgroundDim(ag, false)
	effDim := wallpaperui.AdaptiveAlbumVeilDim(baseDim, blackEnt, &tokLight)
	effCanvas := blackEnt.DarkColor.Mix(tokLight.Ground.Alpha(1), effDim)
	if ratio := Contrast(tokLight.Fg, effCanvas); ratio < 4.5 {
		t.Fatalf("light album-glass over dark cover contrast = %.2f < 4.5 (dim=%.2f)", ratio, effDim)
	}

	// Theme Studio contrast calculation must reflect actual wallpaper luminance
	// and veil dim rather than ignoring the wallpaper and reporting 16.4:1.
	a, _ := newTestApp(remoteSettings())
	a.wallpapers = wallpaperui.NewCache()
	whiteImg := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			whiteImg.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, whiteImg); err != nil {
		t.Fatal(err)
	}
	const wallURL = "https://example.invalid/white-wall.png"
	if _, err := a.wallpapers.PutBytes(wallURL, buf.Bytes()); err != nil {
		t.Fatal(err)
	}

	lowDim := float32(0.15)
	highDim := float32(0.85)
	cardOp := float32(0.70)
	darkTh := BuiltinThemeByID("default").Clone()
	darkTh.DarkBackground = &themes.Background{
		Mode: "image", ImageURL: wallURL, Dim: &lowDim, CardOpacity: &cardOp,
	}
	darkTh.LightBackground = &themes.Background{Mode: "none"}

	lowRatio := a.wallpaperCanvasContrast(&darkTh, true, s.Color{})
	if lowRatio >= 4.5 {
		t.Fatalf("dark theme over pure white wallpaper at 15%% dim reported %.2f:1, want honest low contrast < 4.5", lowRatio)
	}
	// Per-side independence: light side has no wallpaper so keeps high ground contrast.
	lightRatio := a.wallpaperCanvasContrast(&darkTh, false, s.Color{})
	if lightRatio < 7.0 {
		t.Fatalf("light side with Mode=none unexpectedly affected by dark wallpaper: %.2f", lightRatio)
	}

	darkTh.DarkBackground.Dim = &highDim
	highRatio := a.wallpaperCanvasContrast(&darkTh, true, s.Color{})
	if highRatio <= lowRatio+4.0 {
		t.Fatalf("increasing dim 15%%->85%% did not raise contrast: low=%.2f high=%.2f", lowRatio, highRatio)
	}
}

func TestCommit2LightBackdropAndStatusOrbs(t *testing.T) {
	t.Parallel()
	// Light-mode ambient backdrop must mix toward a luminous pastel base, never
	// dark navy #05081f.
	pal := ParsePalette("#2b1c40", "#ffffff", "#cccccc", "#aaaaaa", "#888888")
	bd := paletteBackdrop(&LightTokens, pal, false)
	if luma := srgbLuminance(bd.Deep); luma < 0.45 {
		t.Fatalf("light backdrop Deep is too dark/muddy (luma=%.3f, col=%v)", luma, bd.Deep)
	}
	blended := LightTokens.Ground.Mix(bd.Deep, bd.Strength)
	if luma := srgbLuminance(blended); luma < 0.75 {
		t.Fatalf("light backdrop blended canvas is too dark (luma=%.3f, col=%v)", luma, blended)
	}

	// Light-mode warning planet orb must stay warm amber (R > G > B), never
	// muddy navy-mixed brown.
	lightTheme := themeFromTokens(&LightTokens, 0)
	warnMid := lightTheme.Resolve(adaptiveInk.PlanetWarnMid)
	warnDeep := lightTheme.Resolve(adaptiveInk.PlanetWarnDeep)
	if !(warnMid.R > warnMid.G && warnMid.G > warnMid.B) {
		t.Fatalf("light warn orb mid stop not warm amber: %v", warnMid)
	}
	if !(warnDeep.R > warnDeep.G && warnDeep.G > warnDeep.B) {
		t.Fatalf("light warn orb deep stop not warm amber: %v", warnDeep)
	}
}

func TestCommit2DarkTooltipSurfaceAndOriginalToastBehavior(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// 11b: Dark-mode tooltip surface stays elevated charcoal (not glaring white)
	// with WCAG >= 4.5:1 ink contrast.
	darkTheme := themeFromTokens(&DarkTokens, 0)
	bg := darkTheme.Resolve(adaptiveInk.TooltipBg)
	fg := darkTheme.Resolve(adaptiveInk.TooltipFg)
	if luma := srgbLuminance(bg); luma > 0.25 {
		t.Fatalf("dark tooltip background too bright (luma=%.3f, bg=%v)", luma, bg)
	}
	if ratio := Contrast(fg, bg); ratio < 4.5 {
		t.Fatalf("dark tooltip contrast %.2f < 4.5 (fg=%v bg=%v)", ratio, fg, bg)
	}

	// 11: Toast uses original full-window centering (not shifted by sidebarWidth)
	// and original Inverse Pill surface.
	a, _ := newTestApp(remoteSettings())
	a.Theme = "dark"
	a.Store.ShowNotice("Centered toast check", false)
	a.SyncStore()

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.SetDark(true)
	tt.Frame()

	pill, ok := tt.Find("Centered toast check")
	if !ok {
		t.Fatal("toast text not rendered")
	}
	wantCenter := float32(1280) / 2
	gotCenter := pill.X + pill.W/2
	if abs32(gotCenter-wantCenter) > 24 {
		t.Fatalf("toast not centered across full window: center=%.1f want≈%.1f (pill=%v)", gotCenter, wantCenter, pill)
	}

	// Library sync notice still shows normally on ScreenLibrary (no suppression).
	a.Store.Notice = store.Notice{
		Text:   locales.StoreSyncingLibrary(),
		Format: locales.StoreSyncingLibrary,
		Kind:   store.NoticeOK,
		At:     time.Now(),
	}
	a.Store.Library.AppleSync = &client.AppleLibraryStatus{
		Accounts: []client.AppleLibraryAccountStatus{{AccountID: "jp", Default: true, State: "running", Current: &client.AppleLibraryProgress{}}},
	}
	a.Go(ScreenLibrary)
	a.SyncStore()
	tt.Frame()
	if !tt.HasText(locales.StoreSyncingLibrary()) {
		t.Fatal("library sync toast should still display on ScreenLibrary")
	}
}

func TestCommit2SpatialAndQualityPopoversCenteredOnTriggers(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.Theme = "dark"
	a.FlatBackdrop = true
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	curTuning := spatial.Tuning{HeightScale: 1}
	curBin := spatial.BinauralOptions{Head: "D2", Room: spatial.RoomDry, Dynamics: true}
	var curOrient spatial.Orientation
	var curMix spatial.ObjectMix
	p.Begin([]listening.Track{
		{ID: "t1", Title: "SKINNY", Artist: "Billie Eilish", Album: "HIT ME HARD AND SOFT", Duration: 220 * time.Second},
	}, listening.Start{})
	p.Update(listening.Status{
		ID:       "t1",
		Playing:  true,
		Codec:    "ec3",
		Position: 30 * time.Second,
		Duration: 220 * time.Second,
		Volume:   0.72,
		Signal:   playerstate.Signal{SampleRate: 48000, Bitrate: 768000, Quality: playerstate.SlotAtmosEC3, SpatialLayout: "binaural"},
		Spatial: &playerstate.SpatialControl{
			Scene: func() (spatial.SceneSnapshot, bool) {
				snap := spatial.SceneSnapshot{
					Frame:       1,
					SampleRate:  48000,
					Layout:      spatial.Binaural,
					Objects:     1,
					Dynamic:     1,
					Tuning:      curTuning,
					Orientation: curOrient,
					Mix:         curMix,
					Head:        curBin.Head,
					Room:        curBin.Room,
					Dynamics:    curBin.Dynamics,
				}
				snap.Object[0] = spatial.SceneObject{Index: 1, Active: true, RMS: 0.7, Audible: true}
				return snap, true
			},
			SetInteractive:  func(bool) {},
			SetOrientation:  func(o spatial.Orientation) error { curOrient = o; return nil },
			HeadOrientation: func() spatial.Orientation { return curOrient },
			SetObjectMix:    func(m spatial.ObjectMix) { curMix = m },
			ObjectMix:       func() spatial.ObjectMix { return curMix },
			SetTuning:       func(tu spatial.Tuning) error { curTuning = tu; return nil },
			Tuning:          func() spatial.Tuning { return curTuning },
			SetBinaural:     func(b spatial.BinauralOptions) error { curBin = b; return nil },
			Binaural:        func() spatial.BinauralOptions { return curBin },
			RecenterHead:    func() { curOrient = spatial.Orientation{} },
		},
	})
	p.TrackStreams = func(ctx context.Context, tr listening.Track) ([]playerstate.TrackStream, error) {
		return []playerstate.TrackStream{
			{Slot: playerstate.SlotAtmosEC3, Codec: "ec3", BitRate: 768000, SampleRate: 48000},
			{Slot: playerstate.SlotHiRes, Codec: "alac", BitDepth: 24, SampleRate: 96000},
			{Slot: playerstate.SlotLossless, Codec: "alac", BitDepth: 16, SampleRate: 44100},
			{Slot: playerstate.SlotHigh, Codec: "aac", BitRate: 256000, SampleRate: 44100},
		}, nil
	}
	p.expanded.Set(true)

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.SetDark(true)
	tt.Frame()
	tt.Frame()

	// 15b: Quality popover opens centered above the quality badge trigger on 1280x800.
	var qBounds ui.Rect
	foundQ := false
	for _, info := range tt.AccessAll() {
		if (info.Role == ui.RoleButton || info.Role == ui.RolePopUpButton) && !info.Offscreen && !info.Disabled && info.Bounds.W > 0 {
			low := strings.ToLower(info.Name)
			if (strings.Contains(low, "quality") || strings.Contains(low, "atmos") || strings.Contains(low, "dolby") || strings.Contains(low, "alac") || strings.Contains(low, "lossless")) && !strings.Contains(low, "spatial") {
				qBounds = info.Bounds
				foundQ = true
				break
			}
		}
	}
	if !foundQ {
		t.Fatalf("quality badge trigger not found on fullscreen player")
	}
	tt.ClickAt(qBounds.Center())
	tt.Frame()
	tt.Frame()
	qMenuOpt, ok := tt.Find(locales.QualityHiRes())
	if !ok {
		qMenuOpt, ok = tt.Find(locales.QualityLossless())
	}
	if !ok {
		t.Fatalf("quality popover menu options did not render: texts=%v", tt.Texts())
	}
	qTriggerCenter := float32(qBounds.X + qBounds.W/2)
	qPopCenter := qMenuOpt.X + qMenuOpt.W/2
	// Popover sits centered above trigger (not shifted to SideRight at x > trigger.Right).
	if qMenuOpt.X > float32(qBounds.X+qBounds.W) {
		t.Fatalf("quality popover shifted to right of trigger instead of centered above: opt=%v trigger=%v", qMenuOpt, qBounds)
	}
	if abs32(qPopCenter-qTriggerCenter) > 120 {
		t.Fatalf("quality popover not centered over trigger on 1280x800: popCenter=%.1f triggerCenter=%.1f", qPopCenter, qTriggerCenter)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 14: Spatial tuning popover opens centered above the Tuning button on 1280x800.
	if err := tt.Click(locales.PlayerSpatial()); err != nil {
		t.Fatalf("open spatial stage: %v", err)
	}
	tt.Frame()
	tt.Frame()
	tunBtn, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerSpatialControls())
	if !ok {
		t.Fatalf("spatial tuning trigger %q not found", locales.PlayerSpatialControls())
	}
	tt.ClickAt(tunBtn.Bounds.Center())
	tt.Frame()
	tt.Frame()
	tourBtn, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerSpatialTour())
	if !ok {
		t.Fatalf("spatial tuning popover did not open (missing %q)", locales.PlayerSpatialTour())
	}
	resetBtn, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerSpatialReset())
	if !ok {
		t.Fatalf("spatial tuning popover missing %q", locales.PlayerSpatialReset())
	}
	tunPopCenter := float32(tourBtn.Bounds.X+resetBtn.Bounds.X+resetBtn.Bounds.W) / 2
	tunTriggerCenter := float32(tunBtn.Bounds.X + tunBtn.Bounds.W/2)
	if abs32(tunPopCenter-tunTriggerCenter) > 24 {
		t.Fatalf("spatial tuning popover not centered over trigger on 1280x800: popCenter=%.1f triggerCenter=%.1f", tunPopCenter, tunTriggerCenter)
	}
}

func TestCommit2SpatialTagCollisionAvoidance(t *testing.T) {
	t.Parallel()
	// Simulate closely clustered objects 8 and 9 at similar screen coordinates
	// (the exact regression seen in w03-desk-player-spatial-12).
	const (
		coreR = float32(8)
		level = float32(0.7)
		tw    = float32(10)
		th    = float32(12)
	)
	orbs := []ui.Rect{
		{X: 300 - coreR, Y: 200 - coreR, W: 2 * coreR, H: 2 * coreR},
		{X: 306 - coreR, Y: 204 - coreR, W: 2 * coreR, H: 2 * coreR},
		{X: 303 - coreR, Y: 210 - coreR, W: 2 * coreR, H: 2 * coreR},
	}
	var placed []ui.Rect
	coords := [][2]float32{{300, 200}, {306, 204}, {303, 210}}
	for i, pt := range coords {
		r, ok := spatialui.PlaceSpatialTagRect(pt[0], pt[1], coreR, level, tw, th, placed, orbs)
		if !ok {
			t.Fatalf("object %d failed to find any non-overlapping tag quadrant", i)
		}
		for j, prev := range placed {
			if spatialui.RectsOverlapPad(r, prev, 2.9) {
				t.Fatalf("object %d tag %v overlaps object %d tag %v", i, r, j, prev)
			}
		}
		placed = append(placed, r)
	}
}
