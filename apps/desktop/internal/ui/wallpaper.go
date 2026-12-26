package ui

import (
	"math"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	wallpaperui "amdl/apps/desktop/internal/ui/wallpaper"
	"amdl/internal/themes"
)

// effectiveSidebarBg resolves the sidebar's frosted-glass background color over
// an active wallpaper, incorporating exact Cover-fit viewport sidebar sampling
// and every live visible transition layer so opacity never drops early when
// switching wallpapers or resizing to non-16:10 viewports.
func (a *App) effectiveSidebarBg(c *ui.Context, th *themes.Theme, dark bool) style.Color {
	_ = a.sig.revWallpaper.Get()
	if !ThemeHasWallpaperFor(th, dark) {
		return adaptiveInk.SidebarBg
	}
	var osAccent style.Color
	var winW, winH float32
	if c != nil {
		osAccent = ui.Untrack(func() style.Color { return c.Preferences().Accent })
		sz := c.Size().Get()
		winW, winH = sz.Width, sz.Height
	}
	if winW <= 0 {
		winW = a.winW
	}
	if winW <= 0 {
		winW = 1280
	}
	if winH <= 0 {
		winH = 800
	}
	sideW := float32(sidebarWidth)
	tok := CompileTokens(th, dark, osAccent)
	if tok.SidebarBg.A == 255 {
		return adaptiveInk.SidebarBg
	}
	baseOp := float32(tok.SidebarBg.A) / 255

	var (
		layers []wallVisLayer
		dim    float32
	)
	if c != nil && a.wallLive != nil {
		if live := a.wallLive[c]; live != nil {
			layers, dim = live.Read(th, dark, &tok)
		}
	}
	if layers == nil && (c == nil || a.wallLive == nil || a.wallLive[c] == nil) {
		ent, d := a.wallpaperActiveRawEntryAndDim(th, dark, &tok)
		if ent == nil {
			return adaptiveInk.SidebarBg
		}
		layers = []wallVisLayer{{Ent: ent, Weight: 1}}
		dim = d
	}
	var sumW float32
	for _, l := range layers {
		if l.Weight > 0.0005 {
			sumW += l.Weight
		}
	}
	if sumW <= 0.0005 {
		return adaptiveInk.SidebarBg
	}
	scale := float32(1)
	if sumW > 1 {
		scale = 1 / sumW
		sumW = 1
	}
	ground := wallpaperui.OpaqueColor(tok.Ground)
	wGround := max(float32(0), 1-sumW)
	r := float32(ground.R) * wGround
	g := float32(ground.G) * wGround
	b := float32(ground.B) * wGround
	fallback := wallpaperui.OpposingFallbackTone(dark)
	for _, l := range layers {
		w := l.Weight * scale
		if w <= 0.0005 {
			continue
		}
		cWorst, ok := a.wallpapers.EntrySidebarWorstColor(l.Ent, dark, winW, winH, sideW)
		if !ok {
			cWorst = fallback
		}
		r += float32(cWorst.R) * w
		g += float32(cWorst.G) * w
		b += float32(cWorst.B) * w
	}
	clamp := func(v float32) uint8 { return uint8(math.Round(max(0, min(255, float64(v))))) }
	blendedWorst := style.RGB(clamp(r), clamp(g), clamp(b))
	effOp := wallpaperui.AdaptiveSidebarGlassOpacityForColor(baseOp, blendedWorst, dim, &tok)
	if effOp <= baseOp+0.005 {
		return adaptiveInk.SidebarBg
	}
	return wallpaperui.OpaqueColor(tok.SidebarBg).Alpha(effOp)
}

func (a *App) setWallpaperErr(targetURL, msg string) {
	if a.wallpaperErrURL == targetURL && a.wallpaperErrMsg == msg {
		return
	}
	a.wallpaperErrURL = targetURL
	a.wallpaperErrMsg = msg
	bumpSignal(a.sig.revWallpaper)
}

func (a *App) wallpaperErrFor(targetURL string) string {
	_ = a.sig.revWallpaper.Get()
	u := strings.TrimSpace(targetURL)
	if u == "" || a.wallpaperErrMsg == "" {
		return ""
	}
	if a.wallpaperErrURL == u {
		return a.wallpaperErrMsg
	}
	return ""
}

func (a *App) setWallpaperPresented(next presentedWallpaper) {
	if a.wallpaperPresented == next {
		return
	}
	a.wallpaperPresented = next
	bumpSignal(a.sig.revWallpaperPresented)
}

// wallpaperURLFor resolves the image URL for th's custom image wallpaper on the
// requested appearance side.
func (a *App) wallpaperURLForSide(th *themes.Theme, dark bool) string {
	bg := th.BackgroundFor(dark)
	if bg == nil || bg.Mode != "image" {
		return ""
	}
	if id := strings.TrimSpace(bg.AssetID); id != "" {
		if a.Store != nil {
			return a.Store.ThemeAssetURL(id)
		}
		return themes.AssetURL(id)
	}
	raw := strings.TrimSpace(bg.ImageURL)
	if strings.HasPrefix(raw, "/api/v1/themes/assets/") && wallpaperui.IsValidWallpaperURL(raw) {
		if a.Store != nil && a.Store.Client() != nil {
			return strings.TrimRight(a.Store.Client().Base(), "/") + raw
		}
	}
	return raw
}

// wallpaperURLFor resolves the image URL for th's custom image wallpaper.
func (a *App) wallpaperURLFor(th *themes.Theme) string {
	return a.wallpaperURLForSide(th, true)
}

// wallpaperActiveRawEntryAndDim returns the cached wallpaperEntry pointer and
// effective veil opacity for th on dark/light.
func (a *App) wallpaperActiveRawEntryAndDim(th *themes.Theme, dark bool, tok *Tokens) (*wallpaperEntry, float32) {
	if !ThemeHasWallpaperFor(th, dark) {
		return nil, 0
	}
	bg := th.BackgroundFor(dark)
	dim := ThemeBackgroundDim(th, dark)
	var ent *wallpaperEntry
	if a.wallpapers != nil && bg != nil {
		switch bg.Mode {
		case "image":
			u := a.wallpaperURLForSide(th, dark)
			if u != "" {
				ent, _ = a.wallpapers.GetCached(u)
			}
		case "album":
			u := a.currentWallpaperCoverTpl()
			k := u
			if norm, _ := artKey(u, 600); norm != "" {
				k = norm
			}
			if k != "" {
				ent, _ = a.wallpapers.GetCached("album:" + k)
			}
		}
	}
	stats := a.wallpapers.EntryStats(ent)
	if bg != nil && bg.Mode == "album" {
		dim = wallpaperui.AdaptiveAlbumVeilDim(dim, &stats, tok)
	}
	return ent, dim
}

// wallpaperActiveEntryAndDim returns the cached luminance statistics and
// effective veil opacity for th on dark/light.
func (a *App) wallpaperActiveEntryAndDim(th *themes.Theme, dark bool, tok *Tokens) (wallpaperEntry, float32) {
	ent, dim := a.wallpaperActiveRawEntryAndDim(th, dark, tok)
	return a.wallpapers.EntryStats(ent), dim
}

// wallpaperEffectiveCanvasColor computes the live composited canvas tone
// (full-page mean and top-edge strip mean) over the decoded wallpaper + dim
// veil. Returns ok=false when no wallpaper is active or its pixels have not
// been decoded yet, so bare text never falsely flips before stats exist.
func (a *App) wallpaperEffectiveCanvasColor(th *themes.Theme, dark bool, osAccent style.Color) (effCanvas, effTopCanvas style.Color, ok bool) {
	if !ThemeHasWallpaperFor(th, dark) {
		return style.Color{}, style.Color{}, false
	}
	tok := CompileTokens(th, dark, osAccent)
	stats, dim := a.wallpaperActiveEntryAndDim(th, dark, &tok)
	if !stats.HasStats {
		return style.Color{}, style.Color{}, false
	}
	ground := tok.Ground.Alpha(1)
	effCanvas = stats.AvgColor.Mix(ground, dim)
	topTone := stats.TopAvgColor
	if topTone.A == 0 {
		topTone = stats.AvgColor
	}
	effTopCanvas = topTone.Mix(ground, dim)
	return effCanvas, effTopCanvas, true
}

// wallpaperBackdropPalette holds ink and gentle wash colors for bare typography
// sitting directly over the wallpaper canvas (Settings sub-navigation & bare
// section headings). When inverted is false, every field resolves to the
// standard theme token with zero visual difference.
type wallpaperBackdropPalette struct {
	inverted bool
	fg       style.Color
	muted    style.Color
	accent   style.Color
	line     style.Color
	activeBg style.Color
	hoverBg  style.Color
}

func defaultWallpaperBackdropPalette() wallpaperBackdropPalette {
	return wallpaperBackdropPalette{
		fg:       adaptiveInk.Fg,
		muted:    adaptiveInk.Muted,
		accent:   adaptiveInk.Accent,
		line:     adaptiveInk.Line,
		activeBg: adaptiveInk.Raise,
		hoverBg:  adaptiveInk.Track,
	}
}

func nudgeAccentForContrast(accent, target, bg style.Color, minRatio float64) style.Color {
	accent = accent.Alpha(1)
	if Contrast(accent, bg) >= minRatio {
		return accent
	}
	lo, hi := float32(0), float32(1)
	for range 12 {
		mid := (lo + hi) / 2
		if Contrast(accent.Mix(target, mid), bg) >= minRatio {
			hi = mid
		} else {
			lo = mid
		}
	}
	return accent.Mix(target, hi)
}

// wallpaperBackdropPalette reactively computes bare-text contrast colors over
// the active wallpaper canvas. It leaves solid themes and already-legible
// wallpapers (including Light Album Glass) completely untouched, flipping ink
// to high-contrast dark charcoal or soft white only when decoded wallpaper
// contrast drops below 4.5:1.
func (a *App) wallpaperBackdropPalette(c *ui.Context) wallpaperBackdropPalette {
	_ = a.sig.revThemes.Get()
	_ = a.sig.revThemeDraft.Get()
	_ = a.sig.revWallpaper.Get()
	th := a.activeThemeDef()
	dark := a.isDark(c)
	if !ThemeHasWallpaperFor(th, dark) {
		return defaultWallpaperBackdropPalette()
	}
	var osAccent style.Color
	if c != nil {
		osAccent = ui.Untrack(func() style.Color { return c.Preferences().Accent })
	}
	effCanvas, _, ok := a.wallpaperEffectiveCanvasColor(th, dark, osAccent)
	if !ok {
		return defaultWallpaperBackdropPalette()
	}
	tok := CompileTokens(th, dark, osAccent)
	baseRatio := Contrast(tok.Fg, effCanvas)
	if baseRatio >= 4.5 {
		return defaultWallpaperBackdropPalette()
	}
	darkInk := style.Hex("#161822")
	lightInk := style.Hex("#eef0f7")
	darkRatio := Contrast(darkInk, effCanvas)
	lightRatio := Contrast(lightInk, effCanvas)
	toDark := darkRatio >= lightRatio
	altRatio := lightRatio
	if toDark {
		altRatio = darkRatio
	}
	if altRatio < 4.5 || altRatio <= baseRatio {
		return defaultWallpaperBackdropPalette()
	}
	if toDark {
		return wallpaperBackdropPalette{
			inverted: true,
			fg:       darkInk,
			muted:    style.RGBA(22, 24, 34, 0.72),
			accent:   nudgeAccentForContrast(tok.Accent, darkInk, effCanvas, 4.5),
			line:     style.RGBA(22, 24, 34, 0.14),
			activeBg: style.RGBA(22, 24, 34, 0.12),
			hoverBg:  style.RGBA(22, 24, 34, 0.07),
		}
	}
	return wallpaperBackdropPalette{
		inverted: true,
		fg:       lightInk,
		muted:    style.RGBA(238, 240, 247, 0.76),
		accent:   nudgeAccentForContrast(tok.Accent, lightInk, effCanvas, 4.5),
		line:     style.RGBA(238, 240, 247, 0.16),
		activeBg: style.RGBA(238, 240, 247, 0.14),
		hoverBg:  style.RGBA(238, 240, 247, 0.08),
	}
}

type wallpaperTopFeatherSpec struct {
	active    bool
	tint      style.Color
	peakAlpha float32
}

// wallpaperTopEdgeFeatherSpec computes whether the native top-right window
// controls (—, □, ×) need a borderless top-edge linear feather gradient over
// an extreme low-contrast wallpaper. Returns active=false whenever the top
// strip already meets 4.5:1 contrast (including Light Album Glass).
func (a *App) wallpaperTopEdgeFeatherSpec(c *ui.Context) wallpaperTopFeatherSpec {
	_ = a.sig.revThemes.Get()
	_ = a.sig.revThemeDraft.Get()
	_ = a.sig.revWallpaper.Get()
	th := a.activeThemeDef()
	dark := a.isDark(c)
	if !ThemeHasWallpaperFor(th, dark) {
		return wallpaperTopFeatherSpec{}
	}
	var osAccent style.Color
	if c != nil {
		osAccent = ui.Untrack(func() style.Color { return c.Preferences().Accent })
	}
	_, effTop, ok := a.wallpaperEffectiveCanvasColor(th, dark, osAccent)
	if !ok {
		return wallpaperTopFeatherSpec{}
	}
	ctrlFg := style.Hex("#161822")
	tint := style.RGB(247, 247, 250)
	if dark {
		ctrlFg = style.Hex("#eef0f7")
		tint = style.RGB(11, 12, 18)
	}
	if Contrast(ctrlFg, effTop) >= 4.5 {
		return wallpaperTopFeatherSpec{}
	}
	// Solve the minimum opacity at the window-control centerline (~y=26 in a
	// 68 DIP feather, where the smooth S-curve holds 0.85 * peakAlpha) needed
	// to lift control contrast >= 4.6:1 while keeping the wash as subtle as
	// possible.
	lo, hi := float32(0), float32(0.80)
	for range 12 {
		mid := (lo + hi) / 2
		if Contrast(ctrlFg, effTop.Mix(tint, mid)) >= 4.6 {
			hi = mid
		} else {
			lo = mid
		}
	}
	peak := min(float32(0.68), max(float32(0.28), hi/0.85))
	return wallpaperTopFeatherSpec{
		active:    true,
		tint:      tint,
		peakAlpha: peak,
	}
}

// wallpaperCanvasContrast evaluates real worst-case WCAG contrast for th on
// dark/light taking active wallpaper luminance, veil dim, and card opacity into
// account (never ignoring extreme pure-white/pure-black wallpapers at low dim).
func (a *App) wallpaperCanvasContrast(th *themes.Theme, dark bool, osAccent style.Color) float64 {
	tok := CompileTokens(th, dark, osAccent)
	groundContrast := Contrast(tok.Fg, tok.Ground)
	if !ThemeHasWallpaperFor(th, dark) {
		return groundContrast
	}
	stats, dim := a.wallpaperActiveEntryAndDim(th, dark, &tok)
	var sample style.Color
	if stats.HasStats {
		if dark {
			sample = stats.BrightColor
		} else {
			sample = stats.DarkColor
		}
	} else {
		// Before image bytes decode (or when previewing an album-glass theme
		// without a loaded cover), conservatively model an opposing tone so
		// low-dim warnings stay honest.
		if dark {
			sample = style.RGB(210, 210, 210)
		} else {
			sample = style.RGB(45, 45, 45)
		}
	}
	effCanvas := sample.Mix(tok.Ground.Alpha(1), dim)
	canvasRatio := Contrast(tok.Fg, effCanvas)
	cardOp := ThemeBackgroundCardOpacityFor(th, dark)
	effCard := effCanvas.Mix(tok.Raise.Alpha(1), cardOp)
	cardRatio := Contrast(tok.Fg, effCard)
	return min(groundContrast, min(canvasRatio, cardRatio))
}

// currentWallpaperCoverTpl picks the best album cover template for "album" wallpaper mode.
// Active playback (playing or paused) always takes priority so switching tabs
// stays anchored to what is playing; when nothing is playing, it falls back
// cleanly to the focused screen context and then to active/recent download jobs.
func (a *App) currentWallpaperCoverTpl() string {
	if p := a.Player; p != nil && p.active() {
		if cur := p.Current(); cur.Cover != "" {
			return cur.Cover
		}
	}
	if a.Store == nil {
		return ""
	}
	switch a.sig.screen.Get() {
	case ScreenAlbum:
		_ = a.sig.revAlbum.Get()
		_ = a.sig.revJobStatus.Get()
		if a.Store.Search.Album.Album.ArtworkURL != "" {
			return a.Store.Search.Album.Album.ArtworkURL
		}
		if a.Store.Search.Album.Hit.ArtworkURL != "" {
			return a.Store.Search.Album.Hit.ArtworkURL
		}
		if j := a.Store.Detail(); j != nil && j.ArtworkURL != "" {
			return j.ArtworkURL
		}
	case ScreenRecognize:
		_ = a.sig.revRecognize.Get()
		if r := a.Store.Recognize.Result; r != nil && r.Song != nil && r.Song.ArtworkURL != "" {
			return r.Song.ArtworkURL
		}
	case ScreenHome:
		_ = a.sig.revSearch.Get()
		_ = a.sig.revArtist.Get()
		_ = a.sig.revOmni.Get()
		if a.Store.Search.Artist.ID != "" {
			if a.Store.Search.Artist.Artist.ArtworkURL != "" {
				return a.Store.Search.Artist.Artist.ArtworkURL
			}
			for _, h := range a.Store.Search.Artist.Albums.Items {
				if h.ArtworkURL != "" {
					return h.ArtworkURL
				}
			}
		}
		for _, l := range a.Store.Omni.Links {
			if l.State == store.LinkReady && l.Lookup.ArtworkURL != "" {
				return l.Lookup.ArtworkURL
			}
		}
		for _, h := range a.Store.Search.ShownHits() {
			if h.ArtworkURL != "" {
				return h.ArtworkURL
			}
		}
	}
	_ = a.sig.revJobStatus.Get()
	if j := a.heroJob(); j != nil && j.ArtworkURL != "" {
		return j.ArtworkURL
	}
	for _, j := range a.Store.Jobs {
		if j != nil && j.ArtworkURL != "" {
			return j.ArtworkURL
		}
	}
	return ""
}
