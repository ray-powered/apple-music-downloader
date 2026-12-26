package ui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/themes"
)

const (
	wallpaperMaxSide   = 2560
	wallpaperMaxBytes  = themes.MaxAssetBytes
	wallpaperCacheKeep = 16
	wallpaperFullKeep  = 2
	wallpaperSmallSide = 256
)

var (
	// wallpaperCrossfade blends smoothly between consecutive Album Glass covers
	// (or custom wallpapers) in full float32.
	wallpaperCrossfade = ui.Animation{Duration: 460 * time.Millisecond, Ease: ui.EaseInOut}
	// wallpaperReveal gently fades in the first wallpaper bitmap after async decode.
	wallpaperReveal = ui.Animation{Duration: 260 * time.Millisecond, Ease: ui.EaseOut}

	// wallpaperBlur16Shader reconstructs 16-bit-per-channel (65,536-level)
	// Gaussian-blurred RGB packed across hi/lo byte textures, performs bilinear
	// filtering (in full float32 via MyGo's software/shader exact bilinear
	// expansion, which is affine-linear across hi and lo), weighted prev/curr/
	// ground blending, and dim veil blending in float32, then applies half-level
	// Interleaved Gradient Noise dithering anchored to physical pixels. This
	// avoids rounding the intermediate blur to 8 bits.
	wallpaperBlur16Shader = widgets.MustPrepareShader(`package main

var Veil vec4
var PrevWeight float
var CurrWeight float
var PrevMap vec4
var CurrMap vec4

func Fragment(dst vec4, pos vec2) vec4 {
	col := Veil.rgb * max(0.0, 1.0 - PrevWeight - CurrWeight)
	if PrevWeight > 0.0005 {
		up := pos*PrevMap.xy + PrevMap.zw
		prev := (image0Sample(up).rgb*256.0 + image1Sample(up).rgb) / 257.0
		col += prev * PrevWeight
	}
	if CurrWeight > 0.0005 {
		uc := pos*CurrMap.xy + CurrMap.zw
		curr := (image2Sample(uc).rgb*256.0 + image3Sample(uc).rgb) / 257.0
		col += curr * CurrWeight
	}
	col = mix(col, Veil.rgb, Veil.a)
	n := (fract(52.982919*fract(dot(dst.xy, vec2(0.06711056, 0.00583715)))) - 0.5) / 255.0
	return vec4(clamp(col+vec3(n), vec3(0), vec3(1)), 1)
}
`)
	wallpaperBlur16Veil       = wallpaperBlur16Shader.Uniform("Veil")
	wallpaperBlur16PrevWeight = wallpaperBlur16Shader.Uniform("PrevWeight")
	wallpaperBlur16CurrWeight = wallpaperBlur16Shader.Uniform("CurrWeight")
	wallpaperBlur16PrevMap    = wallpaperBlur16Shader.Uniform("PrevMap")
	wallpaperBlur16CurrMap    = wallpaperBlur16Shader.Uniform("CurrMap")

	// Sharp images keep their native cover fit and alpha handling. Blend
	// their dim veil in float too, before glass samples the background.
	wallpaperDim = widgets.MustCompileBackdrop(`package main

var Veil vec4

func Fragment(dst vec4, pos vec2) vec4 {
	bg := backdropAt(pos)
	if bg.a < 1 {
		return vec4(Veil.rgb * Veil.a, Veil.a)
	}
	return finishBackdrop(vec4(mix(bg.rgb, Veil.rgb, Veil.a), 1), dst.xy)
}
`)
	wallpaperDimVeil = wallpaperDim.Uniform("Veil")
)

type blur16Pair struct {
	hi  *ui.Bitmap
	lo  *ui.Bitmap
	w   int
	h   int
	q16 []uint16 // w * h * 3 packed 16-bit RGB channels for zero-FBO composite snapshots
}

type sidebarStripKey struct {
	winW  int
	winH  int
	sideW int
}

type sidebarStripStats struct {
	key    sidebarStripKey
	bright style.Color
	dark   style.Color
}

type wallpaperEntry struct {
	key                string
	bmp                *ui.Bitmap
	small              []float32 // sw * sh * 3 RGB in [0, 1]
	sw, sh             int
	avgColor           style.Color
	topAvgColor        style.Color // mean tone of the top ~19% strip behind window controls
	brightColor        style.Color // ~90th percentile bright tone (worst-case for dark theme text)
	darkColor          style.Color // ~10th percentile dark tone (worst-case for light theme text)
	sidebarBrightColor style.Color // fallback bright tone within the default left sidebar strip
	sidebarDarkColor   style.Color // fallback dark tone within the default left sidebar strip
	sidebarCache       []sidebarStripStats
	hasStats           bool
	raw                []byte // unused/nil; full-res decode re-fetches on demand instead of pinning raw bytes in RAM
	rawDigest          [sha256.Size]byte
	hasDigest          bool
	fetchURL           string
	fetchFn            func(context.Context, string) ([]byte, error)
	fullInflight       bool
	fullSubs           []func()
	fullErr            string
	fullGen            uint64
	blurred            map[int]*blur16Pair // keyed by int(math.Round(blur * 2))
	blurKeys           []int
	blurGen            uint64
	blurReady          func() // latest UI invalidation while one radius is being built
	err                string
	loaded             bool
}

// sidebarStripWorstColors computes the strictest local horizontal text-run
// window luminance (brightest and darkest ~44x16 DIP sub-row window) visible
// strictly behind the left sidebar (width sideW) for a Cover-fit viewport of
// size winW x winH using ent.small (zero FBOs, sub-60µs). Using local row
// windows instead of a whole-sidebar percentile ensures a single-row opposing
// patch (e.g. 132x34 DIP behind one nav item) is never washed out by the rest
// of the sidebar.
func sidebarStripWorstColors(small []float32, sw, sh int, winW, winH, sideW float32) (bright, dark style.Color, ok bool) {
	if len(small) < 3 || sw <= 0 || sh <= 0 || sw*sh*3 > len(small) {
		return style.Color{}, style.Color{}, false
	}
	if winW <= 0 || winH <= 0 {
		winW, winH = 1280, 800
	}
	if sideW <= 0 {
		sideW = sidebarWidth
	}
	if sideW > winW {
		sideW = winW
	}
	fsw, fsh := float32(sw), float32(sh)
	scale := max(winW/fsw, winH/fsh)
	if scale <= 0 {
		return style.Color{}, style.Color{}, false
	}
	inv := 1 / scale
	offX := (fsw*scale - winW) * 0.5 * inv
	offY := (fsh*scale - winH) * 0.5 * inv

	// Adaptive grid with <= 16 DIP vertical spacing and <= 15 DIP horizontal
	// spacing so even a 34 DIP tall single-row nav patch hits >= 2 full rows
	// across 800p, 1080p, 1440p, and 4K viewports.
	cols := max(8, min(24, int(math.Ceil(float64(sideW)/14.5))))
	rows := max(16, min(96, int(math.Ceil(float64(winH)/16.0))))
	type rgbSample struct {
		r, g, b float32
	}
	grid := make([]rgbSample, cols*rows)
	for gy := range rows {
		vy := (float32(gy) + 0.5) * winH / float32(rows)
		sy := int(math.Floor(float64(vy*inv + offY)))
		if sy < 0 {
			sy = 0
		} else if sy >= sh {
			sy = sh - 1
		}
		rowOff := sy * sw
		for gx := range cols {
			vx := (float32(gx) + 0.5) * sideW / float32(cols)
			sx := int(math.Floor(float64(vx*inv + offX)))
			if sx < 0 {
				sx = 0
			} else if sx >= sw {
				sx = sw - 1
			}
			o := (rowOff + sx) * 3
			grid[gy*cols+gx] = rgbSample{r: small[o], g: small[o+1], b: small[o+2]}
		}
	}
	// Slide a 3x1 horizontal text-run window (~44 DIP wide x <=16 DIP tall)
	// across every row behind the sidebar and take the brightest & darkest
	// windows.
	winWCols := min(3, cols)
	toColor := func(r, g, b float32) style.Color {
		clamp := func(v float32) uint8 { return uint8(math.Round(max(0, min(1, float64(v))) * 255)) }
		return style.RGB(clamp(r), clamp(g), clamp(b))
	}
	var (
		bestBright, bestDark style.Color
		maxLum               = -1.0
		minLum               = 2.0
		invWin               = 1 / float32(winWCols)
	)
	for gy := range rows {
		rowBase := gy * cols
		for gx := 0; gx <= cols-winWCols; gx++ {
			var r, g, b float32
			for dx := range winWCols {
				s := grid[rowBase+gx+dx]
				r += s.r
				g += s.g
				b += s.b
			}
			c := toColor(r*invWin, g*invWin, b*invWin)
			lum := luminance(c)
			if lum > maxLum {
				maxLum = lum
				bestBright = c
			}
			if lum < minLum {
				minLum = lum
				bestDark = c
			}
		}
	}
	if maxLum < 0 {
		return style.Color{}, style.Color{}, false
	}
	return bestBright, bestDark, true
}

func populateWallpaperStats(ent *wallpaperEntry) {
	if ent == nil || len(ent.small) < 3 {
		return
	}
	w, h := ent.sw, ent.sh
	if w <= 0 || h <= 0 || w*h*3 > len(ent.small) {
		w = len(ent.small) / 3
		h = 1
	}
	// 2D stratified grid-center sampling (up to 32x16 = 512 cells) avoids
	// periodic column aliasing that 1D fixed-step striding hits on power-of-two
	// widths while staying sub-millisecond.
	cols := min(w, 32)
	rows := min(h, 16)
	topRows := max(1, (rows+4)/5)
	type sample struct {
		lum     float64
		r, g, b float32
	}
	samples := make([]sample, 0, cols*rows)
	var sumR, sumG, sumB float64
	var topR, topG, topB float64
	var topCnt float64
	for gy := range rows {
		y := (gy*2 + 1) * h / (2 * rows)
		if y >= h {
			y = h - 1
		}
		rowOff := y * w
		for gx := range cols {
			x := (gx*2 + 1) * w / (2 * cols)
			if x >= w {
				x = w - 1
			}
			o := (rowOff + x) * 3
			r, g, b := ent.small[o], ent.small[o+1], ent.small[o+2]
			sumR += float64(r)
			sumG += float64(g)
			sumB += float64(b)
			if gy < topRows {
				topR += float64(r)
				topG += float64(g)
				topB += float64(b)
				topCnt++
			}
			c := style.RGB(uint8(r*255+0.5), uint8(g*255+0.5), uint8(b*255+0.5))
			samples = append(samples, sample{lum: luminance(c), r: r, g: g, b: b})
		}
	}
	if len(samples) == 0 {
		return
	}
	for i := 1; i < len(samples); i++ {
		cur := samples[i]
		j := i - 1
		for j >= 0 && samples[j].lum > cur.lum {
			samples[j+1] = samples[j]
			j--
		}
		samples[j+1] = cur
	}
	toColor := func(r, g, b float64) style.Color {
		clamp := func(v float64) uint8 { return uint8(math.Round(max(0, min(1, v)) * 255)) }
		return style.RGB(clamp(r), clamp(g), clamp(b))
	}
	cnt := float64(len(samples))
	ent.avgColor = toColor(sumR/cnt, sumG/cnt, sumB/cnt)
	if topCnt > 0 {
		ent.topAvgColor = toColor(topR/topCnt, topG/topCnt, topB/topCnt)
	} else {
		ent.topAvgColor = ent.avgColor
	}
	lo := samples[len(samples)/10]
	hi := samples[(len(samples)*9)/10]
	ent.darkColor = toColor(float64(lo.r), float64(lo.g), float64(lo.b))
	ent.brightColor = toColor(float64(hi.r), float64(hi.g), float64(hi.b))
	if sbBright, sbDark, ok := sidebarStripWorstColors(ent.small, w, h, 1280, 800, sidebarWidth); ok {
		ent.sidebarBrightColor = sbBright
		ent.sidebarDarkColor = sbDark
	} else {
		ent.sidebarDarkColor = ent.darkColor
		ent.sidebarBrightColor = ent.brightColor
	}
	ent.sidebarCache = nil
	ent.hasStats = true
}

// opaqueColor returns c with A=255 (unlike style.Color.Alpha(1), which scales
// existing alpha and leaves translucent colors translucent).
func opaqueColor(c style.Color) style.Color {
	c.A = 255
	return c
}

// compositeOver blends an alpha-bearing overlay color over opaque bg.
func compositeOver(bg, overlay style.Color) style.Color {
	bg = opaqueColor(bg)
	if overlay.A == 0 {
		return bg
	}
	if overlay.A == 255 {
		return overlay
	}
	return bg.Mix(opaqueColor(overlay), float32(overlay.A)/255)
}

// contrastChecksPass reports whether every (fg, overlay) pair that already
// meets minRatio on refBg also meets minRatio on candidateBg.
func contrastChecksPass(candidateBg, refBg style.Color, minRatio float64, pairs [][2]style.Color) bool {
	for _, p := range pairs {
		fg, overlay := p[0], p[1]
		if fg.A == 0 {
			continue
		}
		if Contrast(opaqueColor(fg), compositeOver(refBg, overlay)) < minRatio {
			continue
		}
		if Contrast(opaqueColor(fg), compositeOver(candidateBg, overlay)) < minRatio {
			return false
		}
	}
	return true
}

func entryWorstColor(ent *wallpaperEntry, dark bool) (style.Color, bool) {
	if ent == nil || !ent.hasStats {
		return style.Color{}, false
	}
	worst := ent.darkColor
	if dark {
		worst = ent.brightColor
	}
	if worst.A == 0 {
		worst = ent.avgColor
	}
	if worst.A == 0 {
		return style.Color{}, false
	}
	return opaqueColor(worst), true
}

func adaptiveAlbumVeilDimForColor(baseDim float32, worst style.Color, rk *Tokens) float32 {
	if rk == nil || worst.A == 0 {
		return baseDim
	}
	worst = opaqueColor(worst)
	ground := opaqueColor(rk.Ground)
	pairs := [][2]style.Color{
		{rk.Fg, {}},
		{rk.Muted, {}},
		{rk.Muted, rk.Wash},
		{rk.OK, rk.OKSoft},
		{rk.Warn, rk.WarnSoft},
		{rk.Bad, rk.BadSoft},
		{rk.Accent, rk.AccentSoft},
	}
	okAt := func(dim float32) bool {
		comp := worst.Mix(ground, dim)
		return contrastChecksPass(comp, ground, 4.5, pairs)
	}
	if okAt(baseDim) {
		return baseDim
	}
	lo, hi := baseDim, float32(0.92)
	for range 12 {
		mid := (lo + hi) / 2
		if okAt(mid) {
			hi = mid
		} else {
			lo = mid
		}
	}
	return hi
}

// adaptiveAlbumVeilDim raises the veil opacity on automatic Album Glass cover
// art when a strongly opposing cover (e.g. pitch-black cover on Light mode, or
// bright pink / pure-white cover on Dark mode) would drop primary/muted text,
// wash cards, or semantic status badges below WCAG 4.5:1.
func adaptiveAlbumVeilDim(baseDim float32, ent *wallpaperEntry, rk *Tokens) float32 {
	if rk == nil {
		return baseDim
	}
	worst, ok := entryWorstColor(ent, rk.Dark)
	if !ok {
		return baseDim
	}
	return adaptiveAlbumVeilDimForColor(baseDim, worst, rk)
}

type wallVisLayer struct {
	ent    *wallpaperEntry
	weight float32
}

type wallpaperLiveState struct {
	read func(th *themes.Theme, dark bool, rk *Tokens) (layers []wallVisLayer, dim float32)
}

func opposingFallbackTone(dark bool) style.Color {
	if dark {
		return style.RGB(210, 210, 210)
	}
	return style.RGB(45, 45, 45)
}

// adaptiveAlbumVeilDimLayers computes the adaptive veil dim across all live
// visible wallpaper layers (outgoing stack + current + Ground remainder) so
// multi-layer crossfades and fade-outs never drop protection early.
func adaptiveAlbumVeilDimLayers(baseDim float32, layers []wallVisLayer, wc *wallpaperCache, rk *Tokens) float32 {
	if rk == nil || len(layers) == 0 {
		return baseDim
	}
	var sumW float32
	for _, l := range layers {
		if l.weight > 0.0005 {
			sumW += l.weight
		}
	}
	if sumW <= 0.0005 {
		return baseDim
	}
	scale := float32(1)
	if sumW > 1 {
		scale = 1 / sumW
		sumW = 1
	}
	ground := opaqueColor(rk.Ground)
	wGround := max(float32(0), 1-sumW)
	r := float32(ground.R) * wGround
	g := float32(ground.G) * wGround
	b := float32(ground.B) * wGround
	fallback := opposingFallbackTone(rk.Dark)
	for _, l := range layers {
		w := l.weight * scale
		if w <= 0.0005 {
			continue
		}
		var stats wallpaperEntry
		if l.ent != nil {
			stats = wc.entryStats(l.ent)
		}
		c, ok := entryWorstColor(&stats, rk.Dark)
		if !ok {
			c = fallback
		}
		r += float32(c.R) * w
		g += float32(c.G) * w
		b += float32(c.B) * w
	}
	clamp := func(v float32) uint8 { return uint8(math.Round(max(0, min(255, float64(v))))) }
	blendedWorst := style.RGB(clamp(r), clamp(g), clamp(b))
	return adaptiveAlbumVeilDimForColor(baseDim, blendedWorst, rk)
}

func adaptiveSidebarGlassOpacityForColor(baseOp float32, worst style.Color, dim float32, rk *Tokens) float32 {
	if rk == nil || worst.A == 0 || baseOp >= 0.995 {
		return baseOp
	}
	under := opaqueColor(worst).Mix(opaqueColor(rk.Ground), dim)
	sbOpaque := opaqueColor(rk.SidebarBg)
	pairs := [][2]style.Color{
		{rk.Fg, {}},
		{rk.Muted, {}},
		{rk.Fg, rk.Track},
		{rk.Muted, rk.Track},
		{rk.Fg, rk.Wash},
		{rk.Muted, rk.Wash},
		{rk.Warn, rk.Wash},
		{rk.Bad, rk.Wash},
		{rk.OK, rk.OKSoft},
		{rk.Warn, rk.WarnSoft},
		{rk.Bad, rk.BadSoft},
	}
	okAt := func(op float32) bool {
		comp := under.Mix(sbOpaque, op)
		return contrastChecksPass(comp, sbOpaque, 4.5, pairs)
	}
	if okAt(baseOp) {
		return baseOp
	}
	lo, hi := baseOp, float32(0.92)
	for range 12 {
		mid := (lo + hi) / 2
		if okAt(mid) {
			hi = mid
		} else {
			lo = mid
		}
	}
	return hi
}

// adaptiveSidebarGlassOpacity preserves the airy frosted-glass sidebar fill
// whenever contrast holds (including Dark/Light Album Glass across all covers)
// and only lifts opacity under extreme opposing low-dim wallpapers or localized
// bright/dark patches behind the sidebar so navigation, selected pills,
// mini-player, and server status cards stay >= 4.5:1.
func adaptiveSidebarGlassOpacity(baseOp float32, ent *wallpaperEntry, dim float32, rk *Tokens) float32 {
	if ent == nil || !ent.hasStats || rk == nil || baseOp >= 0.995 {
		return baseOp
	}
	worst, ok := entryWorstColor(ent, rk.Dark)
	if !ok {
		return baseOp
	}
	if rk.Dark {
		if ent.sidebarBrightColor.A != 0 && luminance(opaqueColor(ent.sidebarBrightColor)) > luminance(worst) {
			worst = opaqueColor(ent.sidebarBrightColor)
		}
	} else {
		if ent.sidebarDarkColor.A != 0 && luminance(opaqueColor(ent.sidebarDarkColor)) < luminance(worst) {
			worst = opaqueColor(ent.sidebarDarkColor)
		}
	}
	return adaptiveSidebarGlassOpacityForColor(baseOp, worst, dim, rk)
}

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
			layers, dim = live.read(th, dark, &tok)
		}
	}
	if layers == nil && (c == nil || a.wallLive == nil || a.wallLive[c] == nil) {
		ent, d := a.wallpaperActiveRawEntryAndDim(th, dark, &tok)
		if ent == nil {
			return adaptiveInk.SidebarBg
		}
		layers = []wallVisLayer{{ent: ent, weight: 1}}
		dim = d
	}
	var sumW float32
	for _, l := range layers {
		if l.weight > 0.0005 {
			sumW += l.weight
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
	ground := opaqueColor(tok.Ground)
	wGround := max(float32(0), 1-sumW)
	r := float32(ground.R) * wGround
	g := float32(ground.G) * wGround
	b := float32(ground.B) * wGround
	fallback := opposingFallbackTone(dark)
	for _, l := range layers {
		w := l.weight * scale
		if w <= 0.0005 {
			continue
		}
		cWorst, ok := a.wallpapers.entrySidebarWorstColor(l.ent, dark, winW, winH, sideW)
		if !ok {
			cWorst = fallback
		}
		r += float32(cWorst.R) * w
		g += float32(cWorst.G) * w
		b += float32(cWorst.B) * w
	}
	clamp := func(v float32) uint8 { return uint8(math.Round(max(0, min(255, float64(v))))) }
	blendedWorst := style.RGB(clamp(r), clamp(g), clamp(b))
	effOp := adaptiveSidebarGlassOpacityForColor(baseOp, blendedWorst, dim, &tok)
	if effOp <= baseOp+0.005 {
		return adaptiveInk.SidebarBg
	}
	return opaqueColor(tok.SidebarBg).Alpha(effOp)
}

// isValidWallpaperURL reports whether raw is a supported wallpaper URL:
// empty (cleared), a server theme-asset path (/api/v1/themes/assets/<id>), or
// an http(s) URL with a non-empty host. Local paths, arbitrary /api/ paths,
// file://, and data: URIs are rejected with an inline error guiding the user
// to Choose image.
func isValidWallpaperURL(raw string) bool {
	u := strings.TrimSpace(raw)
	if u == "" {
		return true
	}
	if strings.ContainsAny(u, " \t\r\n") {
		return false
	}
	const assetPrefix = "/api/v1/themes/assets/"
	if strings.HasPrefix(u, assetPrefix) {
		rest := strings.TrimPrefix(u, assetPrefix)
		return themes.ValidateAssetID(rest) == nil
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}
	return strings.TrimSpace(parsed.Hostname()) != ""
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

func (wc *wallpaperCache) hasImage(ent *wallpaperEntry) bool {
	if wc == nil || ent == nil {
		return false
	}
	wc.mu.Lock()
	ok := wc.hasImageLocked(ent)
	wc.mu.Unlock()
	return ok
}

func (wc *wallpaperCache) hasSmall(ent *wallpaperEntry) bool {
	if wc == nil || ent == nil {
		return false
	}
	wc.mu.Lock()
	ok := len(ent.small) > 0 && ent.sw > 0 && ent.sh > 0
	wc.mu.Unlock()
	return ok
}

func (wc *wallpaperCache) entryFullErr(ent *wallpaperEntry) string {
	if wc == nil || ent == nil {
		return ""
	}
	wc.mu.Lock()
	errText := ent.fullErr
	wc.mu.Unlock()
	return errText
}

func (wc *wallpaperCache) entryStats(ent *wallpaperEntry) wallpaperEntry {
	if ent == nil {
		return wallpaperEntry{}
	}
	if wc != nil {
		wc.mu.Lock()
		defer wc.mu.Unlock()
	}
	return wallpaperEntry{
		avgColor:           ent.avgColor,
		topAvgColor:        ent.topAvgColor,
		brightColor:        ent.brightColor,
		darkColor:          ent.darkColor,
		sidebarBrightColor: ent.sidebarBrightColor,
		sidebarDarkColor:   ent.sidebarDarkColor,
		hasStats:           ent.hasStats,
	}
}

// entrySidebarWorstColor returns the strictest opposing color for text behind
// the sidebar across both whole-image percentiles and the exact Cover-fit
// sidebar viewport region (winW x winH, sidebar width sideW), caching up to 4
// recent viewport geometries on ent.
func (wc *wallpaperCache) entrySidebarWorstColor(ent *wallpaperEntry, dark bool, winW, winH, sideW float32) (style.Color, bool) {
	if ent == nil {
		return style.Color{}, false
	}
	if wc != nil {
		wc.mu.Lock()
		defer wc.mu.Unlock()
	}
	if !ent.hasStats {
		return style.Color{}, false
	}
	worst, ok := entryWorstColor(ent, dark)
	if !ok {
		return style.Color{}, false
	}
	var sbBright, sbDark style.Color
	var sbOK bool
	if len(ent.small) > 0 && ent.sw > 0 && ent.sh > 0 {
		key := sidebarStripKey{
			winW:  int(math.Round(float64(winW))),
			winH:  int(math.Round(float64(winH))),
			sideW: int(math.Round(float64(sideW))),
		}
		for i := range ent.sidebarCache {
			if ent.sidebarCache[i].key == key {
				sbBright = ent.sidebarCache[i].bright
				sbDark = ent.sidebarCache[i].dark
				sbOK = true
				break
			}
		}
		if !sbOK {
			sbBright, sbDark, sbOK = sidebarStripWorstColors(ent.small, ent.sw, ent.sh, winW, winH, sideW)
			if sbOK {
				if len(ent.sidebarCache) >= 4 {
					ent.sidebarCache = ent.sidebarCache[1:]
				}
				ent.sidebarCache = append(ent.sidebarCache, sidebarStripStats{
					key:    key,
					bright: sbBright,
					dark:   sbDark,
				})
			}
		}
	} else {
		sbBright, sbDark = ent.sidebarBrightColor, ent.sidebarDarkColor
		sbOK = sbBright.A != 0 || sbDark.A != 0
	}
	if sbOK {
		if dark {
			if sbBright.A != 0 && luminance(opaqueColor(sbBright)) > luminance(worst) {
				worst = opaqueColor(sbBright)
			}
		} else {
			if sbDark.A != 0 && luminance(opaqueColor(sbDark)) < luminance(worst) {
				worst = opaqueColor(sbDark)
			}
		}
	}
	return worst, true
}

func (wc *wallpaperCache) entryKey(ent *wallpaperEntry) string {
	if wc == nil || ent == nil {
		return ""
	}
	wc.mu.Lock()
	k := ent.key
	wc.mu.Unlock()
	return k
}

// wallpaperInflight tracks a single active fetch/decode attempt per cache key.
// Each attempt owns a unique monotonic request ID, a cancelable context, and
// separates current active subscribers from abandoned subscribers (after
// clearError) so revisiting a URL while a stale attempt is still in flight
// triggers a clean retry if the old attempt fails, while evicting oldest
// abandoned entries to keep inflight strictly bounded (<= wallpaperCacheKeep).
type wallpaperInflight struct {
	id            uint64
	cancel        context.CancelFunc
	abandoned     bool
	reattached    bool
	subs          []func()
	abandonedSubs []func()
	fetchFn       func(context.Context, string) ([]byte, error)
	fetchURL      string
	needFull      bool
}

// wallpaperCache asynchronously fetches, decodes, and caches custom background
// images and Album Glass cover bitmaps along with high-precision float32
// thumbnails for zero-banding 16-bit Gaussian blur rendering.
type wallpaperCache struct {
	mu            sync.Mutex
	nextReqID     uint64
	entries       map[string]*wallpaperEntry
	order         []string
	fullOrder     []string
	inflight      map[string]*wallpaperInflight
	inflightOrder []string
	lastErr       map[string]string
	errOrder      []string
	client        *http.Client
}

func newWallpaperCache() *wallpaperCache {
	return &wallpaperCache{
		entries:  map[string]*wallpaperEntry{},
		inflight: map[string]*wallpaperInflight{},
		lastErr:  map[string]string{},
		client:   &http.Client{Timeout: 20 * time.Second},
	}
}

func (wc *wallpaperCache) touchErrLocked(key string) {
	if idx := slices.Index(wc.errOrder, key); idx >= 0 {
		if idx == len(wc.errOrder)-1 {
			return
		}
		wc.errOrder = slices.Delete(wc.errOrder, idx, idx+1)
	}
	wc.errOrder = append(wc.errOrder, key)
}

func (wc *wallpaperCache) setErrLocked(key, errText string) {
	wc.touchErrLocked(key)
	wc.lastErr[key] = errText
	for len(wc.errOrder) > wallpaperCacheKeep {
		old := wc.errOrder[0]
		wc.errOrder = wc.errOrder[1:]
		delete(wc.lastErr, old)
	}
}

func (wc *wallpaperCache) deleteErrLocked(key string) {
	if _, ok := wc.lastErr[key]; !ok {
		return
	}
	delete(wc.lastErr, key)
	if idx := slices.Index(wc.errOrder, key); idx >= 0 {
		wc.errOrder = slices.Delete(wc.errOrder, idx, idx+1)
	}
}

func (wc *wallpaperCache) removeInflightLocked(key string) {
	delete(wc.inflight, key)
	if idx := slices.Index(wc.inflightOrder, key); idx >= 0 {
		wc.inflightOrder = slices.Delete(wc.inflightOrder, idx, idx+1)
	}
}

// putInflightLocked registers req for key while keeping len(wc.inflight) <=
// wallpaperCacheKeep by canceling and detaching the oldest abandoned in-flight
// requests first (falling back to oldest in-flight if all are non-abandoned).
func (wc *wallpaperCache) putInflightLocked(key string, req *wallpaperInflight) (canceled []context.CancelFunc) {
	if idx := slices.Index(wc.inflightOrder, key); idx >= 0 {
		wc.inflightOrder = slices.Delete(wc.inflightOrder, idx, idx+1)
	}
	wc.inflight[key] = req
	wc.inflightOrder = append(wc.inflightOrder, key)
	for len(wc.inflightOrder) > wallpaperCacheKeep {
		evictIdx := -1
		for i, k := range wc.inflightOrder {
			if k == key {
				continue
			}
			if r := wc.inflight[k]; r != nil && r.abandoned && !r.reattached {
				evictIdx = i
				break
			}
		}
		if evictIdx < 0 {
			for i, k := range wc.inflightOrder {
				if k != key {
					evictIdx = i
					break
				}
			}
		}
		if evictIdx < 0 {
			break
		}
		oldKey := wc.inflightOrder[evictIdx]
		wc.inflightOrder = slices.Delete(wc.inflightOrder, evictIdx, evictIdx+1)
		if oldReq := wc.inflight[oldKey]; oldReq != nil && oldReq.cancel != nil {
			canceled = append(canceled, oldReq.cancel)
		}
		delete(wc.inflight, oldKey)
	}
	return canceled
}

func (wc *wallpaperCache) clearError(key string) {
	key = strings.TrimSpace(key)
	if wc == nil || key == "" {
		return
	}
	wc.mu.Lock()
	wc.deleteErrLocked(key)
	if req := wc.inflight[key]; req != nil {
		req.abandoned = true
		req.reattached = false
		if len(req.subs) > 0 {
			req.abandonedSubs = append(req.abandonedSubs, req.subs...)
			req.subs = nil
		}
	}
	if ent := wc.entries[key]; ent != nil {
		ent.fullErr = ""
		ent.fullGen++
	}
	wc.mu.Unlock()
}

func (wc *wallpaperCache) getCached(key string) (*wallpaperEntry, string) {
	key = strings.TrimSpace(key)
	if wc == nil || key == "" {
		return nil, ""
	}
	wc.mu.Lock()
	ent := wc.entries[key]
	errText := wc.lastErr[key]
	if ent == nil && errText != "" {
		wc.touchErrLocked(key)
	}
	wc.mu.Unlock()
	if ent != nil {
		return ent, ""
	}
	return nil, errText
}

func (wc *wallpaperCache) runFetch(key string, req *wallpaperInflight, ctx context.Context, fetchURL string, fetchFn func(context.Context, string) ([]byte, error), needFull bool) {
	ent := wc.fetchWithContext(ctx, fetchURL, fetchFn, needFull)
	if ent != nil {
		ent.fetchURL = fetchURL
		ent.fetchFn = fetchFn
	}
	wc.mu.Lock()
	active := wc.inflight[key] == req
	reqCancel := req.cancel
	var (
		notify        []func()
		retryReq      *wallpaperInflight
		retryCtx      context.Context
		retryFetchURL string
		retryFetchFn  func(context.Context, string) ([]byte, error)
		retryNeedFull bool
	)
	if wc.hasImageLocked(ent) {
		if active {
			wc.deleteErrLocked(key)
			wc.putLocked(key, ent)
			wc.removeInflightLocked(key)
		}
		notify = append(notify, req.subs...)
		notify = append(notify, req.abandonedSubs...)
	} else if active && req.reattached {
		// An earlier abandoned attempt returned an error after the caller
		// revisited this key: spawn one clean fresh retry for the active
		// subscribers instead of silently dropping their callbacks or caching
		// the stale error.
		wc.nextReqID++
		retryFetchURL = req.fetchURL
		retryFetchFn = req.fetchFn
		retryNeedFull = req.needFull
		var retryCancel context.CancelFunc
		retryCtx, retryCancel = context.WithCancel(context.Background())
		retryReq = &wallpaperInflight{
			id:       wc.nextReqID,
			cancel:   retryCancel,
			subs:     req.subs,
			fetchFn:  retryFetchFn,
			fetchURL: retryFetchURL,
			needFull: retryNeedFull,
		}
		wc.inflight[key] = retryReq
		notify = append(notify, req.abandonedSubs...)
	} else {
		if active {
			wc.removeInflightLocked(key)
			if !req.abandoned {
				errText := "load failed"
				if ent != nil && ent.err != "" {
					errText = ent.err
				}
				wc.setErrLocked(key, errText)
			}
		}
		notify = append(notify, req.subs...)
		notify = append(notify, req.abandonedSubs...)
	}
	wc.mu.Unlock()
	if reqCancel != nil {
		reqCancel()
	}
	if retryReq != nil {
		go wc.runFetch(key, retryReq, retryCtx, retryFetchURL, retryFetchFn, retryNeedFull)
	}
	for _, cb := range notify {
		if cb != nil {
			cb()
		}
	}
}

func (wc *wallpaperCache) getEntry(key string, fetchFn func(context.Context, string) ([]byte, error), fetchURL string, needFull bool, onReady func()) (*wallpaperEntry, string) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, ""
	}
	if fetchURL == "" {
		fetchURL = key
	}
	wc.mu.Lock()
	if ent, ok := wc.entries[key]; ok {
		wc.touchOrderLocked(key)
		if fetchFn != nil && ent.fetchFn == nil {
			ent.fetchFn = fetchFn
		}
		if fetchURL != "" && ent.fetchURL == "" {
			ent.fetchURL = fetchURL
		}
		hasBmp := ent.bmp != nil
		if needFull && hasBmp {
			wc.touchFullLocked(key, ent)
		}
		wc.mu.Unlock()
		if needFull && !hasBmp {
			wc.ensureFull(ent, onReady)
		}
		return ent, ""
	}
	if errText := wc.lastErr[key]; errText != "" {
		wc.touchErrLocked(key)
		wc.mu.Unlock()
		return nil, errText
	}
	if req, ok := wc.inflight[key]; ok {
		if req.abandoned {
			req.reattached = true
		}
		if fetchFn != nil {
			req.fetchFn = fetchFn
		}
		if fetchURL != "" {
			req.fetchURL = fetchURL
		}
		if needFull {
			req.needFull = true
		}
		if onReady != nil {
			req.subs = append(req.subs, onReady)
		}
		wc.mu.Unlock()
		return nil, ""
	}
	wc.nextReqID++
	ctx, cancel := context.WithCancel(context.Background())
	req := &wallpaperInflight{
		id:       wc.nextReqID,
		cancel:   cancel,
		fetchFn:  fetchFn,
		fetchURL: fetchURL,
		needFull: needFull,
	}
	if onReady != nil {
		req.subs = []func(){onReady}
	}
	evictedCancels := wc.putInflightLocked(key, req)
	wc.mu.Unlock()

	for _, cfn := range evictedCancels {
		cfn()
	}
	go wc.runFetch(key, req, ctx, fetchURL, fetchFn, needFull)
	return nil, ""
}

func (wc *wallpaperCache) getEntryFromBytes(key string, raw []byte, needFull bool, onReady func()) *wallpaperEntry {
	key = strings.TrimSpace(key)
	if key == "" || len(raw) == 0 {
		return nil
	}
	wc.mu.Lock()
	if ent, ok := wc.entries[key]; ok && wc.hasImageLocked(ent) {
		wc.touchOrderLocked(key)
		hasBmp := ent.bmp != nil
		if needFull && hasBmp {
			wc.touchFullLocked(key, ent)
		}
		wc.mu.Unlock()
		if needFull && !hasBmp {
			wc.ensureFull(ent, onReady)
		}
		return ent
	}
	if req, ok := wc.inflight[key]; ok {
		if req.abandoned {
			req.reattached = true
		}
		if onReady != nil {
			req.subs = append(req.subs, onReady)
		}
		wc.mu.Unlock()
		return nil
	}
	wc.nextReqID++
	req := &wallpaperInflight{
		id:       wc.nextReqID,
		needFull: needFull,
	}
	if onReady != nil {
		req.subs = []func(){onReady}
	}
	evictedCancels := wc.putInflightLocked(key, req)
	wc.mu.Unlock()

	for _, cfn := range evictedCancels {
		cfn()
	}
	go func() {
		ent, err := decodeWallpaperEntry(raw, needFull)
		if err != nil {
			ent = &wallpaperEntry{err: err.Error(), loaded: true}
		} else if strings.HasPrefix(key, "http://") || strings.HasPrefix(key, "https://") {
			ent.fetchURL = key
		}
		wc.mu.Lock()
		active := wc.inflight[key] == req
		var notify []func()
		if active {
			wc.removeInflightLocked(key)
			if wc.hasImageLocked(ent) {
				wc.deleteErrLocked(key)
				wc.putLocked(key, ent)
			} else if !req.abandoned || req.reattached {
				errText := "decode failed"
				if ent != nil && ent.err != "" {
					errText = ent.err
				}
				wc.setErrLocked(key, errText)
			}
		}
		notify = append(notify, req.subs...)
		notify = append(notify, req.abandonedSubs...)
		wc.mu.Unlock()
		for _, cb := range notify {
			if cb != nil {
				cb()
			}
		}
	}()
	return nil
}

func (wc *wallpaperCache) hasImageLocked(ent *wallpaperEntry) bool {
	if ent == nil {
		return false
	}
	return (len(ent.small) > 0 && ent.sw > 0 && ent.sh > 0) || ent.bmp != nil
}

func (wc *wallpaperCache) ensureFull(ent *wallpaperEntry, onReady func()) {
	if ent == nil {
		return
	}
	wc.mu.Lock()
	if ent.bmp != nil {
		if ent.key != "" && wc.entries[ent.key] == ent {
			wc.touchFullLocked(ent.key, ent)
		}
		wc.mu.Unlock()
		return
	}
	gen := ent.fullGen
	// Do not auto-retry a same-generation full-load failure (e.g., 404 after
	// revWallpaper bump); explicit clearError/URL change advances ent.fullGen.
	if ent.fullErr != "" {
		wc.mu.Unlock()
		return
	}
	raw := ent.raw
	fetchURL := ent.fetchURL
	fetchFn := ent.fetchFn
	prevDigest := ent.rawDigest
	hasPrevDigest := ent.hasDigest
	canFetch := fetchFn != nil || strings.HasPrefix(fetchURL, "http://") || strings.HasPrefix(fetchURL, "https://")
	if len(raw) == 0 && !canFetch {
		wc.mu.Unlock()
		return
	}
	if ent.fullInflight {
		if onReady != nil {
			ent.fullSubs = append(ent.fullSubs, onReady)
		}
		wc.mu.Unlock()
		return
	}
	ent.fullInflight = true
	if onReady != nil {
		ent.fullSubs = []func(){onReady}
	}
	wc.mu.Unlock()

	go func() {
		var err error
		if len(raw) == 0 {
			raw, err = wc.fetchRaw(fetchURL, fetchFn)
		}
		var (
			bmp     *ui.Bitmap
			rebuilt *wallpaperEntry
			sum     [sha256.Size]byte
			changed bool
		)
		if err == nil {
			sum = sha256.Sum256(raw)
			if !hasPrevDigest || sum != prevDigest {
				changed = true
				rebuilt, err = decodeWallpaperEntry(raw, true)
				if err == nil && rebuilt != nil {
					bmp = rebuilt.bmp
				}
			} else {
				bmp, err = decodeWallpaperFull(raw)
			}
		}
		wc.mu.Lock()
		ent.fullInflight = false
		subs := ent.fullSubs
		ent.fullSubs = nil
		if err == nil && bmp != nil {
			ent.bmp = bmp
			ent.raw = nil
			ent.fullErr = ""
			ent.rawDigest = sum
			ent.hasDigest = true
			if changed && rebuilt != nil {
				ent.small = rebuilt.small
				ent.sw = rebuilt.sw
				ent.sh = rebuilt.sh
				ent.avgColor = rebuilt.avgColor
				ent.topAvgColor = rebuilt.topAvgColor
				ent.brightColor = rebuilt.brightColor
				ent.darkColor = rebuilt.darkColor
				ent.sidebarBrightColor = rebuilt.sidebarBrightColor
				ent.sidebarDarkColor = rebuilt.sidebarDarkColor
				ent.sidebarCache = nil
				ent.hasStats = rebuilt.hasStats
				ent.blurred = nil
				ent.blurKeys = nil
				ent.blurGen++
			}
			if ent.key != "" && wc.entries[ent.key] == ent {
				wc.touchFullLocked(ent.key, ent)
			}
		} else if ent.fullGen == gen {
			errText := "load failed"
			if err != nil && err.Error() != "" {
				errText = err.Error()
			}
			ent.fullErr = errText
		}
		wc.mu.Unlock()
		for _, cb := range subs {
			if cb != nil {
				cb()
			}
		}
	}()
}

func (wc *wallpaperCache) entryBitmap(ent *wallpaperEntry) *ui.Bitmap {
	if ent == nil {
		return nil
	}
	wc.mu.Lock()
	bmp := ent.bmp
	wc.mu.Unlock()
	return bmp
}

func (wc *wallpaperCache) entryImage(ent *wallpaperEntry) ui.ImageSource {
	if bmp := wc.entryBitmap(ent); bmp != nil {
		return bmp
	}
	return nil
}

func (wc *wallpaperCache) putBytes(key string, raw []byte) (*ui.Bitmap, error) {
	ent, err := decodeWallpaperEntry(raw, true)
	if err != nil {
		return nil, err
	}
	wc.mu.Lock()
	var staleCancel context.CancelFunc
	if old := wc.inflight[key]; old != nil {
		staleCancel = old.cancel
		wc.removeInflightLocked(key)
	}
	wc.deleteErrLocked(key)
	wc.putLocked(key, ent)
	wc.mu.Unlock()
	if staleCancel != nil {
		staleCancel()
	}
	return ent.bmp, nil
}

func wallpaperBlurKey(blur float32) int {
	if blur <= 0 {
		return 0
	}
	return max(1, int(blur*2+.5))
}

// presentedWallpaper is the single authoritative snapshot of what
// wallpaperLayer currently presents on screen. Scroll edge strips and sidebar
// glass read this directly instead of guessing cache keys or crossfade timers.
type presentedWallpaper struct {
	hi, lo  *ui.Bitmap
	veil    style.Color
	ground  style.Color
	isSharp bool
	settled bool
	ready   bool
}

func (a *App) setWallpaperPresented(next presentedWallpaper) {
	if a.wallpaperPresented == next {
		return
	}
	a.wallpaperPresented = next
	bumpSignal(a.sig.revWallpaperPresented)
}

func (wc *wallpaperCache) peekBlur(ent *wallpaperEntry, blur float32) *blur16Pair {
	if wc == nil || ent == nil {
		return nil
	}
	wc.mu.Lock()
	defer wc.mu.Unlock()
	if len(ent.small) == 0 || ent.sw <= 0 || ent.sh <= 0 {
		return nil
	}
	return ent.blurred[wallpaperBlurKey(blur)]
}

// Coalesce slider input: one worker per image. Its completion invalidates
// the live layer, which will request only the latest radius if it changed.
func (wc *wallpaperCache) requestBlur(ent *wallpaperEntry, blur float32, onReady func()) *blur16Pair {
	if ent == nil {
		return nil
	}
	wc.mu.Lock()
	defer wc.mu.Unlock()
	if len(ent.small) == 0 || ent.sw <= 0 || ent.sh <= 0 {
		return nil
	}
	if p := ent.blurred[wallpaperBlurKey(blur)]; p != nil {
		return p
	}
	if ent.blurReady == nil {
		go func() {
			wc.blurPair(ent, blur)
			wc.mu.Lock()
			done := ent.blurReady
			ent.blurReady = nil
			wc.mu.Unlock()
			if done != nil {
				done()
			}
		}()
	}
	ent.blurReady = onReady
	return nil
}

func (wc *wallpaperCache) blurPair(ent *wallpaperEntry, blur float32) *blur16Pair {
	if ent == nil {
		return nil
	}
	bkey := wallpaperBlurKey(blur)
	wc.mu.Lock()
	if len(ent.small) == 0 || ent.sw <= 0 || ent.sh <= 0 {
		wc.mu.Unlock()
		return nil
	}
	if p := ent.blurred[bkey]; p != nil {
		wc.mu.Unlock()
		return p
	}
	small, sw, sh, bgen := ent.small, ent.sw, ent.sh, ent.blurGen
	wc.mu.Unlock()

	pair := buildBlur16(small, sw, sh, float32(bkey)/2)

	wc.mu.Lock()
	if ent.blurGen != bgen {
		wc.mu.Unlock()
		return nil
	}
	if ent.blurred == nil {
		ent.blurred = map[int]*blur16Pair{}
	}
	if existing := ent.blurred[bkey]; existing != nil {
		wc.mu.Unlock()
		return existing
	}
	ent.blurred[bkey] = pair
	ent.blurKeys = append(ent.blurKeys, bkey)
	for len(ent.blurKeys) > 4 {
		old := ent.blurKeys[0]
		ent.blurKeys = ent.blurKeys[1:]
		delete(ent.blurred, old)
	}
	wc.mu.Unlock()
	return pair
}

func (wc *wallpaperCache) touchOrderLocked(key string) {
	if idx := slices.Index(wc.order, key); idx >= 0 {
		if idx == len(wc.order)-1 {
			return
		}
		wc.order = slices.Delete(wc.order, idx, idx+1)
	}
	wc.order = append(wc.order, key)
}

func (wc *wallpaperCache) removeFullLocked(key string) {
	if idx := slices.Index(wc.fullOrder, key); idx >= 0 {
		wc.fullOrder = slices.Delete(wc.fullOrder, idx, idx+1)
	}
}

func (wc *wallpaperCache) touchFullLocked(key string, ent *wallpaperEntry) {
	if idx := slices.Index(wc.fullOrder, key); idx >= 0 {
		if idx < len(wc.fullOrder)-1 {
			wc.fullOrder = slices.Delete(wc.fullOrder, idx, idx+1)
			wc.fullOrder = append(wc.fullOrder, key)
		}
	} else {
		wc.fullOrder = append(wc.fullOrder, key)
	}
	for len(wc.fullOrder) > wallpaperFullKeep {
		old := wc.fullOrder[0]
		wc.fullOrder = wc.fullOrder[1:]
		if oldEnt := wc.entries[old]; oldEnt != nil && oldEnt != ent {
			oldEnt.bmp = nil
		}
	}
}

func (wc *wallpaperCache) putLocked(key string, ent *wallpaperEntry) {
	ent.key = key
	wc.touchOrderLocked(key)
	wc.entries[key] = ent
	if ent.bmp != nil {
		wc.touchFullLocked(key, ent)
	} else {
		wc.removeFullLocked(key)
	}
	for len(wc.order) > wallpaperCacheKeep {
		old := wc.order[0]
		wc.order = wc.order[1:]
		delete(wc.entries, old)
		wc.removeFullLocked(old)
	}
}

func (wc *wallpaperCache) fetchRawWithContext(parent context.Context, rawURL string, fetchFn func(context.Context, string) ([]byte, error)) ([]byte, error) {
	if parent == nil {
		parent = context.Background()
	}
	if fetchFn != nil {
		ctx, cancel := context.WithTimeout(parent, 20*time.Second)
		raw, err := fetchFn(ctx, rawURL)
		cancel()
		if err != nil {
			return nil, err
		}
		if len(raw) > wallpaperMaxBytes {
			return nil, themes.ErrTooLarge
		}
		return raw, nil
	}
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := wc.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &wallpaperStatusError{status: resp.Status}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, wallpaperMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > wallpaperMaxBytes {
		return nil, themes.ErrTooLarge
	}
	return raw, nil
}

func (wc *wallpaperCache) fetchRaw(rawURL string, fetchFn func(context.Context, string) ([]byte, error)) ([]byte, error) {
	return wc.fetchRawWithContext(context.Background(), rawURL, fetchFn)
}

type wallpaperStatusError struct{ status string }

func (e *wallpaperStatusError) Error() string { return e.status }

func (wc *wallpaperCache) fetchWithContext(ctx context.Context, url string, fetchFn func(context.Context, string) ([]byte, error), needFull bool) *wallpaperEntry {
	raw, err := wc.fetchRawWithContext(ctx, url, fetchFn)
	if err != nil {
		return &wallpaperEntry{err: err.Error(), loaded: true}
	}
	ent, err := decodeWallpaperEntry(raw, needFull)
	if err != nil {
		return &wallpaperEntry{err: err.Error(), loaded: true}
	}
	return ent
}

func validateWallpaperDimensions(raw []byte) error {
	if len(raw) == 0 {
		return themes.ErrInvalid
	}
	if len(raw) > wallpaperMaxBytes {
		return themes.ErrTooLarge
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	return themes.ValidateAssetDimensions(cfg.Width, cfg.Height)
}

func decodeWallpaperEntryGo(raw []byte, needFull bool) (*wallpaperEntry, error) {
	if err := validateWallpaperDimensions(raw); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	var bmp *ui.Bitmap
	scaleSrc := img
	if needFull {
		full := img
		if w > wallpaperMaxSide || h > wallpaperMaxSide {
			nw, nh := fitInside(w, h, wallpaperMaxSide)
			dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
			draw.BiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
			full = dst
		}
		scaleSrc = full
		bmp = ui.NewBitmap(full)
	}
	sw, sh := fitInside(w, h, wallpaperSmallSide)
	smallRGBA := image.NewRGBA(image.Rect(0, 0, sw, sh))
	draw.BiLinear.Scale(smallRGBA, smallRGBA.Bounds(), scaleSrc, scaleSrc.Bounds(), draw.Src, nil)
	small := rgbaBytesToFloatRGB(smallRGBA.Pix, sw, sh)
	ent := &wallpaperEntry{
		bmp:       bmp,
		small:     small,
		sw:        sw,
		sh:        sh,
		rawDigest: sha256.Sum256(raw),
		hasDigest: true,
		loaded:    true,
	}
	populateWallpaperStats(ent)
	return ent, nil
}

func decodeWallpaperFullGo(raw []byte) (*ui.Bitmap, error) {
	if err := validateWallpaperDimensions(raw); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	full := img
	if w > wallpaperMaxSide || h > wallpaperMaxSide {
		nw, nh := fitInside(w, h, wallpaperMaxSide)
		dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
		draw.BiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
		full = dst
	}
	return ui.NewBitmap(full), nil
}

func rgbaBytesToFloatRGB(pix []byte, w, h int) []float32 {
	small := make([]float32, w*h*3)
	for i := range w * h {
		p := i * 4
		o := i * 3
		small[o] = float32(pix[p]) / 255
		small[o+1] = float32(pix[p+1]) / 255
		small[o+2] = float32(pix[p+2]) / 255
	}
	return small
}

func fitInside(w, h, maxSide int) (int, int) {
	if w <= maxSide && h <= maxSide {
		return max(1, w), max(1, h)
	}
	if w >= h {
		return maxSide, max(1, h*maxSide/w)
	}
	return max(1, w*maxSide/h), maxSide
}

// coverTexMap computes the Cover-fit affine map from rect DIP pos to texel
// coordinates for imageNSample: u = pos*xy + zw.
func coverTexMap(r ui.Rect, bmp *ui.Bitmap) [4]float32 {
	if bmp == nil || r.W <= 0 || r.H <= 0 {
		return [4]float32{1, 1, 0, 0}
	}
	sw, sh := bmp.Size()
	if sw <= 0 || sh <= 0 {
		return [4]float32{1, 1, 0, 0}
	}
	fsw, fsh := float32(sw), float32(sh)
	scale := max(r.W/fsw, r.H/fsh)
	if scale <= 0 {
		return [4]float32{1, 1, 0, 0}
	}
	inv := 1 / scale
	offX := (fsw*scale - r.W) * 0.5 * inv
	offY := (fsh*scale - r.H) * 0.5 * inv
	return [4]float32{inv, inv, offX, offY}
}

// buildBlur16 computes a true floating-point separable Gaussian blur on src
// and packs each RGB channel at 16-bit precision (65,536 levels) into hi/lo
// byte bitmaps for zero-banding reconstruction in wallpaperBlur16Shader.
func buildBlur16(src []float32, w, h int, blurDIP float32) *blur16Pair {
	quant := func(v float32) uint16 {
		if v <= 0 {
			return 0
		}
		if v >= 1 {
			return 65535
		}
		return uint16(float64(v)*65535.0 + .5)
	}
	if blurDIP <= 0.05 {
		hiImg := image.NewRGBA(image.Rect(0, 0, w, h))
		loImg := image.NewRGBA(image.Rect(0, 0, w, h))
		q16 := make([]uint16, w*h*3)
		for y := range h {
			for x := range w {
				o := (y*w + x) * 3
				rq, gq, bq := quant(src[o]), quant(src[o+1]), quant(src[o+2])
				q16[o], q16[o+1], q16[o+2] = rq, gq, bq
				i := (y*w + x) * 4
				hi, lo := hiImg.Pix[i:i+4], loImg.Pix[i:i+4]
				hi[0], hi[1], hi[2], hi[3] = uint8(rq>>8), uint8(gq>>8), uint8(bq>>8), 255
				lo[0], lo[1], lo[2], lo[3] = uint8(rq&0xff), uint8(gq&0xff), uint8(bq&0xff), 255
			}
		}
		return &blur16Pair{hi: ui.NewBitmap(hiImg), lo: ui.NewBitmap(loImg), w: w, h: h, q16: q16}
	}
	work, gw, gh := src, w, h
	// For medium/large blur radii (>= 6 DIPs), downsample 2× in float32 once so
	// Gaussian convolution stays sub-millisecond even in single-threaded WASM.
	if blurDIP >= 6 && max(gw, gh) > 128 {
		nw, nh := max(1, gw/2), max(1, gh/2)
		down := make([]float32, nw*nh*3)
		for y := range nh {
			y0 := y * 2
			y1 := min(gh-1, y0+1)
			for x := range nw {
				x0 := x * 2
				x1 := min(gw-1, x0+1)
				i00 := (y0*gw + x0) * 3
				i10 := (y0*gw + x1) * 3
				i01 := (y1*gw + x0) * 3
				i11 := (y1*gw + x1) * 3
				o := (y*nw + x) * 3
				down[o] = 0.25 * (work[i00] + work[i10] + work[i01] + work[i11])
				down[o+1] = 0.25 * (work[i00+1] + work[i10+1] + work[i01+1] + work[i11+1])
				down[o+2] = 0.25 * (work[i00+2] + work[i10+2] + work[i01+2] + work[i11+2])
			}
		}
		work, gw, gh = down, nw, nh
	}

	sigma := float64(blurDIP) * float64(max(gw, gh)) / 1280.0
	if sigma < 0.35 {
		sigma = 0.35
	}
	rad := int(math.Ceil(3.0 * sigma))
	if rad < 1 {
		rad = 1
	}
	if rad > 48 {
		rad = 48
	}
	kernel := make([]float32, 2*rad+1)
	var ksum float64
	inv2s2 := 1.0 / (2.0 * sigma * sigma)
	for i := -rad; i <= rad; i++ {
		v := math.Exp(-float64(i*i) * inv2s2)
		kernel[i+rad] = float32(v)
		ksum += v
	}
	invSum := float32(1.0 / ksum)
	for i := range kernel {
		kernel[i] *= invSum
	}

	// Horizontal separable pass (edge-clamped).
	tmp := make([]float32, gw*gh*3)
	for y := range gh {
		rowOff := y * gw * 3
		for x := range gw {
			var r, g, b float32
			for k := -rad; k <= rad; k++ {
				sx := x + k
				if sx < 0 {
					sx = 0
				} else if sx >= gw {
					sx = gw - 1
				}
				wgt := kernel[k+rad]
				o := rowOff + sx*3
				r += work[o] * wgt
				g += work[o+1] * wgt
				b += work[o+2] * wgt
			}
			o := rowOff + x*3
			tmp[o], tmp[o+1], tmp[o+2] = r, g, b
		}
	}

	// Vertical separable pass (edge-clamped) + 16-bit packing into hi/lo bitmaps.
	hiImg := image.NewRGBA(image.Rect(0, 0, gw, gh))
	loImg := image.NewRGBA(image.Rect(0, 0, gw, gh))
	q16 := make([]uint16, gw*gh*3)
	for y := range gh {
		for x := range gw {
			var r, g, b float32
			for k := -rad; k <= rad; k++ {
				sy := y + k
				if sy < 0 {
					sy = 0
				} else if sy >= gh {
					sy = gh - 1
				}
				wgt := kernel[k+rad]
				o := (sy*gw + x) * 3
				r += tmp[o] * wgt
				g += tmp[o+1] * wgt
				b += tmp[o+2] * wgt
			}
			o := (y*gw + x) * 3
			rq, gq, bq := quant(r), quant(g), quant(b)
			q16[o], q16[o+1], q16[o+2] = rq, gq, bq
			i := (y*gw + x) * 4
			hi, lo := hiImg.Pix[i:i+4], loImg.Pix[i:i+4]
			hi[0], hi[1], hi[2], hi[3] = uint8(rq>>8), uint8(gq>>8), uint8(bq>>8), 255
			lo[0], lo[1], lo[2], lo[3] = uint8(rq&0xff), uint8(gq&0xff), uint8(bq&0xff), 255
		}
	}
	return &blur16Pair{
		hi:  ui.NewBitmap(hiImg),
		lo:  ui.NewBitmap(loImg),
		w:   gw,
		h:   gh,
		q16: q16,
	}
}

// sampleBlur16Bilinear samples a 16-bit packed RGB blur pair at fractional
// texel coordinates (ux, uy) matching imageNSample's clamped bilinear filter.
func sampleBlur16Bilinear(p *blur16Pair, ux, uy float32) (r, g, b float32) {
	if p == nil || p.w <= 0 || p.h <= 0 || len(p.q16) < p.w*p.h*3 {
		return 0, 0, 0
	}
	fx := max(float32(0), min(float32(p.w-1), ux-0.5))
	fy := max(float32(0), min(float32(p.h-1), uy-0.5))
	x0 := int(math.Floor(float64(fx)))
	y0 := int(math.Floor(float64(fy)))
	x1 := min(p.w-1, x0+1)
	y1 := min(p.h-1, y0+1)
	tx := fx - float32(x0)
	ty := fy - float32(y0)
	w00 := (1 - tx) * (1 - ty)
	w10 := tx * (1 - ty)
	w01 := (1 - tx) * ty
	w11 := tx * ty
	i00 := (y0*p.w + x0) * 3
	i10 := (y0*p.w + x1) * 3
	i01 := (y1*p.w + x0) * 3
	i11 := (y1*p.w + x1) * 3
	r = float32(p.q16[i00])*w00 + float32(p.q16[i10])*w10 + float32(p.q16[i01])*w01 + float32(p.q16[i11])*w11
	g = float32(p.q16[i00+1])*w00 + float32(p.q16[i10+1])*w10 + float32(p.q16[i01+1])*w01 + float32(p.q16[i11+1])*w11
	b = float32(p.q16[i00+2])*w00 + float32(p.q16[i10+2])*w10 + float32(p.q16[i01+2])*w01 + float32(p.q16[i11+2])*w11
	return r, g, b
}

// compositeBlur16Pair blends two live 16-bit blur pairs weighted by (w1, w2)
// into a single normalized 16-bit pair so interrupting a crossfade or dual
// fade-out with a third cover preserves both outgoing layers with zero jump
// and zero additional FBOs.
func compositeBlur16Pair(p1 *blur16Pair, w1 float32, p2 *blur16Pair, w2 float32, winW, winH float32) *blur16Pair {
	if p1 == nil || w1 <= 0.0005 {
		return p2
	}
	if p2 == nil || w2 <= 0.0005 {
		return p1
	}
	sum := w1 + w2
	a, b := w1/sum, w2/sum
	clamp16 := func(v float32) uint16 {
		if v <= 0 {
			return 0
		}
		if v >= 65535 {
			return 65535
		}
		return uint16(v + 0.5)
	}
	if p1.w == p2.w && p1.h == p2.h && len(p1.q16) == len(p2.q16) && p1.w > 0 && p1.h > 0 {
		gw, gh := p1.w, p1.h
		hiImg := image.NewRGBA(image.Rect(0, 0, gw, gh))
		loImg := image.NewRGBA(image.Rect(0, 0, gw, gh))
		q16 := make([]uint16, gw*gh*3)
		for idx := range gw * gh {
			o := idx * 3
			rq := clamp16(float32(p1.q16[o])*a + float32(p2.q16[o])*b)
			gq := clamp16(float32(p1.q16[o+1])*a + float32(p2.q16[o+1])*b)
			bq := clamp16(float32(p1.q16[o+2])*a + float32(p2.q16[o+2])*b)
			q16[o], q16[o+1], q16[o+2] = rq, gq, bq
			i := idx * 4
			hi, lo := hiImg.Pix[i:i+4], loImg.Pix[i:i+4]
			hi[0], hi[1], hi[2], hi[3] = uint8(rq>>8), uint8(gq>>8), uint8(bq>>8), 255
			lo[0], lo[1], lo[2], lo[3] = uint8(rq&0xff), uint8(gq&0xff), uint8(bq&0xff), 255
		}
		return &blur16Pair{hi: ui.NewBitmap(hiImg), lo: ui.NewBitmap(loImg), w: gw, h: gh, q16: q16}
	}
	// Aspect-mismatch path: resample both pairs under the exact Cover-fit map
	// for the current viewport aspect ratio so composite geometry aligns 1:1.
	if winW <= 0 || winH <= 0 {
		winW, winH = 1280, 800
	}
	maxSide := max(128, max(max(p1.w, p1.h), max(p2.w, p2.h)))
	gw, gh := fitInside(int(math.Round(float64(winW))), int(math.Round(float64(winH))), min(maxSide, wallpaperSmallSide))
	dstRect := ui.Rect{W: float32(gw), H: float32(gh)}
	m1 := coverTexMap(dstRect, p1.hi)
	m2 := coverTexMap(dstRect, p2.hi)
	hiImg := image.NewRGBA(image.Rect(0, 0, gw, gh))
	loImg := image.NewRGBA(image.Rect(0, 0, gw, gh))
	q16 := make([]uint16, gw*gh*3)
	for y := range gh {
		py := float32(y) + 0.5
		for x := range gw {
			px := float32(x) + 0.5
			r1, g1, b1 := sampleBlur16Bilinear(p1, px*m1[0]+m1[2], py*m1[1]+m1[3])
			r2, g2, b2 := sampleBlur16Bilinear(p2, px*m2[0]+m2[2], py*m2[1]+m2[3])
			rq := clamp16(r1*a + r2*b)
			gq := clamp16(g1*a + g2*b)
			bq := clamp16(b1*a + b2*b)
			o := (y*gw + x) * 3
			q16[o], q16[o+1], q16[o+2] = rq, gq, bq
			i := (y*gw + x) * 4
			hi, lo := hiImg.Pix[i:i+4], loImg.Pix[i:i+4]
			hi[0], hi[1], hi[2], hi[3] = uint8(rq>>8), uint8(gq>>8), uint8(bq>>8), 255
			lo[0], lo[1], lo[2], lo[3] = uint8(rq&0xff), uint8(gq&0xff), uint8(bq&0xff), 255
		}
	}
	return &blur16Pair{hi: ui.NewBitmap(hiImg), lo: ui.NewBitmap(loImg), w: gw, h: gh, q16: q16}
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
	if strings.HasPrefix(raw, "/api/v1/themes/assets/") && isValidWallpaperURL(raw) {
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
				ent, _ = a.wallpapers.getCached(u)
			}
		case "album":
			u := a.currentWallpaperCoverTpl()
			k := u
			if norm, _ := artKey(u, 600); norm != "" {
				k = norm
			}
			if k != "" {
				ent, _ = a.wallpapers.getCached("album:" + k)
			}
		}
	}
	stats := a.wallpapers.entryStats(ent)
	if bg != nil && bg.Mode == "album" {
		dim = adaptiveAlbumVeilDim(dim, &stats, tok)
	}
	return ent, dim
}

// wallpaperActiveEntryAndDim returns the cached luminance statistics and
// effective veil opacity for th on dark/light.
func (a *App) wallpaperActiveEntryAndDim(th *themes.Theme, dark bool, tok *Tokens) (wallpaperEntry, float32) {
	ent, dim := a.wallpaperActiveRawEntryAndDim(th, dark, tok)
	return a.wallpapers.entryStats(ent), dim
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
	if !stats.hasStats {
		return style.Color{}, style.Color{}, false
	}
	ground := tok.Ground.Alpha(1)
	effCanvas = stats.avgColor.Mix(ground, dim)
	topTone := stats.topAvgColor
	if topTone.A == 0 {
		topTone = stats.avgColor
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
	if stats.hasStats {
		if dark {
			sample = stats.brightColor
		} else {
			sample = stats.darkColor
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

// wallpaperLayer paints the optional full-window custom wallpaper (or album
// artwork backdrop) beneath sidebar + main. Blurred wallpapers use a true
// 16-bit-per-channel float Gaussian blur + single-pass dithered shader. Sharp
// wallpapers keep full-resolution ui.Images and a separate dithered veil.
func (a *App) wallpaperLayer() {
	c := ui.Current()
	if a.wallpapers == nil {
		a.wallpapers = newWallpaperCache()
	}
	hasWallpaper := ui.NewMemo(func() bool {
		_ = a.sig.revThemes.Get()
		_ = a.sig.revThemeDraft.Get()
		return ThemeHasWallpaperFor(a.activeThemeDef(), a.isDark(c))
	})
	initHasWallpaper := ui.Untrack(hasWallpaper.Get)

	ui.Show(hasWallpaper.Get, func() {
		type wallID struct {
			mode string
			key  string
		}
		type wallTarget struct {
			mode string
			url  string
			key  string
		}
		targetMemo := ui.NewMemo(func() wallTarget {
			_ = a.sig.revThemes.Get()
			_ = a.sig.revThemeDraft.Get()
			th := a.activeThemeDef()
			dark := a.isDark(c)
			if !ThemeHasWallpaperFor(th, dark) {
				return wallTarget{}
			}
			bg := th.BackgroundFor(dark)
			mode := bg.Mode
			switch mode {
			case "image":
				u := a.wallpaperURLForSide(th, dark)
				return wallTarget{mode: mode, url: u, key: u}
			case "album":
				u := a.currentWallpaperCoverTpl()
				k := u
				if norm, _ := artKey(u, 600); norm != "" {
					k = norm
				}
				return wallTarget{mode: mode, url: u, key: k}
			default:
				return wallTarget{}
			}
		})
		blurMemo := ui.NewMemo(func() float32 {
			_ = a.sig.revThemes.Get()
			_ = a.sig.revThemeDraft.Get()
			return ThemeBackgroundBlurFor(a.activeThemeDef(), a.isDark(c))
		})
		const maxSharpOutgoing = 4
		type wallOutLayer struct {
			id          wallID
			url         string // sharp album template URL pinned by pinnedHolds when blur == 0
			img         ui.ImageSource
			ent         *wallpaperEntry
			startWeight float32
		}
		type wallOutStack struct {
			items [maxSharpOutgoing]wallOutLayer
			n     int
		}
		type wallBlend struct {
			currStart  float32
			currTarget float32
		}
		var (
			alive            = true
			heldRel          func()
			heldURL          string
			pinnedHolds      = map[string]func(){}
			heldSig          *ui.Signal[ui.ImageSource]
			currID           wallID
			currURL          string
			lastTarget       wallTarget
			clearWallpaper   func()
			fadeOutWallpaper func()
			currImgSig       *ui.Signal[ui.ImageSource]
			currEntSig       *ui.Signal[*wallpaperEntry]
			outLayersSig     *ui.Signal[wallOutStack]
			outBlurSig       *ui.Signal[*blur16Pair]
		)
		type pendingCover struct {
			id      wallID
			url     string
			img     ui.ImageSource
			ent     *wallpaperEntry
			initial bool
		}
		pending := ui.NewSignal[*pendingCover](nil)
		blurRev := ui.NewSignal(uint64(0))
		blurDone := func() {
			c.Post(func() {
				if !alive {
					return
				}
				bumpSignal(blurRev)
			})
		}
		present := func(id wallID, coverURL string, img ui.ImageSource, ent *wallpaperEntry, initial bool) {
			if !alive {
				return
			}
			// Preserve an existing WallpaperEntry / ImageSource / URL for the same
			// target so sharp heldSigRef updates never clobber decoded stats.
			if curP := pending.Peek(); curP != nil && curP.id == id {
				if ent == nil && curP.ent != nil {
					ent = curP.ent
				}
				if img == nil && curP.img != nil {
					img = curP.img
				}
				if coverURL == "" && curP.url != "" {
					coverURL = curP.url
				}
			}
			if ent == nil {
				if id == currID && currEntSig != nil && currEntSig.Peek() != nil {
					ent = currEntSig.Peek()
				} else if id.mode == "album" && id.key != "" {
					if cached, _ := a.wallpapers.getCached("album:" + id.key); cached != nil {
						ent = cached
					}
				}
			}
			pending.Set(&pendingCover{id, coverURL, img, ent, initial})
		}

		// Seed initial wallpaper state before creating signals so frame 1 paints
		// with zero flash, zero component-body signal writes, and all memos/closures
		// capture one stable set of signal pointers.
		initTarget := ui.Untrack(targetMemo.Get)
		initBlur := ui.Untrack(blurMemo.Get)
		var (
			initHeld *ui.Signal[ui.ImageSource]
			initImg  ui.ImageSource
			initEnt  *wallpaperEntry
		)
		seedInitialWallpaper := func() {
			lastTarget = initTarget
			id := wallID{mode: initTarget.mode, key: initTarget.key}
			switch initTarget.mode {
			case "image":
				if initTarget.url == "" {
					return
				}
				if !isValidWallpaperURL(initTarget.url) {
					badURL := initTarget.url
					c.Post(func() {
						if alive {
							a.setWallpaperErr(badURL, locales.SettingsThemeInvalidURL())
						}
					})
					return
				}
				var fetchFn func(context.Context, string) ([]byte, error)
				if a.Store != nil && a.Store.Client() != nil && strings.HasPrefix(initTarget.url, a.Store.Client().Base()) {
					cl := a.Store.Client()
					fetchFn = cl.FetchThemeAssetBytes
				}
				u := initTarget.url
				ent, cachedErr := a.wallpapers.getEntry(u, fetchFn, u, initBlur <= 0, func() {
					c.Post(func() {
						if !alive {
							return
						}
						cur := ui.Untrack(targetMemo.Get)
						if cur.mode == "image" && cur.url == u {
							ready, errText := a.wallpapers.getCached(u)
							if a.wallpapers.hasImage(ready) {
								if a.wallpapers.entryFullErr(ready) != "" && blurMemo.Peek() <= 0 && a.wallpapers.entryBitmap(ready) == nil {
									a.setWallpaperErr(u, locales.SettingsThemeWallpaperLoadFailed())
								} else {
									a.setWallpaperErr("", "")
								}
								bumpSignal(blurRev)
								present(wallID{mode: cur.mode, key: cur.key}, "", a.wallpapers.entryImage(ready), ready, false)
							} else if errText != "" {
								if clearWallpaper != nil {
									clearWallpaper()
								}
								a.setWallpaperErr(u, locales.SettingsThemeWallpaperLoadFailed())
							}
						}
						bumpSignal(a.sig.revWallpaper)
					})
				})
				if a.wallpapers.hasImage(ent) {
					img := a.wallpapers.entryImage(ent)
					if a.wallpapers.entryFullErr(ent) != "" && initBlur <= 0 && img == nil {
						c.Post(func() {
							if alive {
								a.setWallpaperErr(u, locales.SettingsThemeWallpaperLoadFailed())
							}
						})
					}
					if a.wallpapers.hasSmall(ent) && (initBlur > 0 || img == nil) {
						if a.wallpapers.requestBlur(ent, initBlur, blurDone) == nil {
							c.Post(func() {
								if alive {
									present(id, "", img, ent, true)
								}
							})
							return
						}
					}
					currID = id
					initImg = img
					initEnt = ent
				} else if cachedErr != "" {
					c.Post(func() {
						if alive {
							a.setWallpaperErr(u, locales.SettingsThemeWallpaperLoadFailed())
						}
					})
				}
			case "album":
				if initTarget.url == "" {
					return
				}
				cacheKey := "album:" + initTarget.key
				tpl := initTarget.url
				artCache := a.Art
				onAlbumReady := func() {
					c.Post(func() {
						if !alive {
							return
						}
						cur := ui.Untrack(targetMemo.Get)
						if cur.mode == "album" && cur.key == initTarget.key {
							ready, errText := a.wallpapers.getCached(cacheKey)
							if a.wallpapers.hasImage(ready) {
								present(wallID{mode: cur.mode, key: cur.key}, cur.url, a.wallpapers.entryImage(ready), ready, false)
								if a.wallpapers.entryStats(ready).hasStats {
									bumpSignal(a.sig.revWallpaper)
								}
							} else if errText != "" {
								hasSharp := blurMemo.Peek() <= 0 && heldSig != nil && heldSig.Peek() != nil
								if !hasSharp && fadeOutWallpaper != nil {
									hadWall := (currImgSig != nil && currImgSig.Peek() != nil) ||
										(currEntSig != nil && currEntSig.Peek() != nil) ||
										(outLayersSig != nil && outLayersSig.Peek().n > 0)
									fadeOutWallpaper()
									if hadWall {
										bumpSignal(a.sig.revWallpaper)
									}
								}
							}
						}
					})
				}
				var ent *wallpaperEntry
				decodedFromRaw := false
				if artCache != nil {
					if raw, ok := artCache.PeekBytes(tpl); ok {
						ent = a.wallpapers.getEntryFromBytes(cacheKey, raw, false, onAlbumReady)
						decodedFromRaw = true
					}
				}
				if !decodedFromRaw {
					var albumFetch func(context.Context, string) ([]byte, error)
					if artCache != nil {
						albumFetch = func(ctx context.Context, _ string) ([]byte, error) {
							return artCache.FetchBytes(ctx, tpl, 256)
						}
					}
					ent, _ = a.wallpapers.getEntry(cacheKey, albumFetch, tpl, false, onAlbumReady)
				}
				var sharp ui.ImageSource
				if initBlur <= 0 {
					sig, rel := a.holdArt(initTarget.url, 600)
					heldSig, heldRel, heldURL = sig, rel, initTarget.url
					initHeld = sig
					if sig != nil {
						sharp = sig.Peek()
					}
					if sharp == nil {
						for _, px := range []int{1200, 768, 512, 256, 128, 64} {
							if src := a.peekArt(initTarget.url, px); src != nil {
								sharp = src
								break
							}
						}
					}
				}
				if a.wallpapers.hasImage(ent) {
					if sharp == nil {
						sharp = a.wallpapers.entryImage(ent)
					}
					if a.wallpapers.hasSmall(ent) && (initBlur > 0 || sharp == nil) {
						if a.wallpapers.requestBlur(ent, initBlur, blurDone) == nil {
							c.Post(func() {
								if alive {
									present(id, initTarget.url, sharp, ent, true)
								}
							})
							return
						}
					}
					currID = id
					currURL = initTarget.url
					initImg = sharp
					initEnt = ent
				} else if sharp != nil && initBlur <= 0 {
					currID = id
					currURL = initTarget.url
					initImg = sharp
				}
			}
		}
		seedInitialWallpaper()

		initBlend := wallBlend{}
		if initImg != nil || initEnt != nil {
			initBlend = wallBlend{currStart: 1, currTarget: 1}
		}
		heldSigRef := ui.NewSignal(initHeld)
		currImgSig = ui.NewSignal(initImg)
		currEntSig = ui.NewSignal(initEnt)
		outLayersSig = ui.NewSignal(wallOutStack{})
		outBlurSig = ui.NewSignal[*blur16Pair](nil)
		var outImgSigs [maxSharpOutgoing]*ui.Signal[ui.ImageSource]
		for i := range outImgSigs {
			outImgSigs[i] = ui.NewSignal[ui.ImageSource](nil)
		}
		setOutLayers := func(layers []wallOutLayer, blurSnap *blur16Pair) {
			var st wallOutStack
			st.n = min(len(layers), maxSharpOutgoing)
			copy(st.items[:st.n], layers[:st.n])
			outLayersSig.Set(st)
			outBlurSig.Set(blurSnap)
			for i := range outImgSigs {
				var im ui.ImageSource
				if i < st.n {
					im = st.items[i].img
				}
				if outImgSigs[i].Peek() != im {
					outImgSigs[i].Set(im)
				}
			}
		}
		blendSig := ui.NewSignal(initBlend)
		fadeAnim := ui.NewAnimated(1, wallpaperCrossfade)

		outSumStart := func(st wallOutStack) float32 {
			var sum float32
			for i := range st.n {
				sum += st.items[i].startWeight
			}
			return sum
		}
		weightsAt := func(st wallOutStack, b wallBlend, t float32) (wOutTotal, wCurr float32) {
			t = max(0, min(1, t))
			wOutTotal = max(0, min(1, outSumStart(st)*(1-t)))
			wCurr = max(0, min(1, b.currStart+(b.currTarget-b.currStart)*t))
			if sum := wOutTotal + wCurr; sum > 1 {
				inv := 1 / sum
				wOutTotal *= inv
				wCurr *= inv
			}
			return wOutTotal, wCurr
		}
		liveT := func() float32 {
			t := fadeAnim.Peek()
			if !fadeAnim.Settled() {
				t = fadeAnim.Get()
			}
			return max(0, min(1, t))
		}
		liveWeights := func() (wOutTotal, wCurr float32) {
			return weightsAt(outLayersSig.Get(), blendSig.Get(), liveT())
		}
		peekWeights := func() (wOutTotal, wCurr float32) {
			return weightsAt(outLayersSig.Peek(), blendSig.Peek(), fadeAnim.Peek())
		}
		liveVisLayers := func() []wallVisLayer {
			out := outLayersSig.Get()
			ce := currEntSig.Get()
			ci := currImgSig.Get()
			b := blendSig.Get()
			t := liveT()
			wCurr := max(0, min(1, b.currStart+(b.currTarget-b.currStart)*t))
			hasCurr := (ce != nil || ci != nil) && wCurr > 0.0005
			if out.n == 0 && !hasCurr {
				return nil
			}
			vis := make([]wallVisLayer, 0, out.n+1)
			for i := range out.n {
				l := out.items[i]
				w := l.startWeight * (1 - t)
				if w > 0.0005 && (l.ent != nil || l.img != nil) {
					vis = append(vis, wallVisLayer{ent: l.ent, weight: w})
				}
			}
			if hasCurr {
				vis = append(vis, wallVisLayer{ent: ce, weight: wCurr})
			}
			return vis
		}

		// Register live reactive wallpaper state for effectiveSidebarBg so the
		// sidebar samples exact live transition layers and weights with zero
		// OwnedWrites and zero idle frame wakeups.
		liveState := &wallpaperLiveState{
			read: func(th *themes.Theme, dark bool, rk *Tokens) ([]wallVisLayer, float32) {
				vis := liveVisLayers()
				dim := ThemeBackgroundDim(th, dark)
				if bg := th.BackgroundFor(dark); bg != nil && bg.Mode == "album" {
					dim = adaptiveAlbumVeilDimLayers(dim, vis, a.wallpapers, rk)
				}
				return vis, dim
			},
		}
		if a.wallLive == nil {
			a.wallLive = map[*ui.Context]*wallpaperLiveState{}
		}
		a.wallLive[c] = liveState
		if !initHasWallpaper {
			// If wallpaper turned on after initial mount (e.g. switching from
			// Default to Album Glass mid-session), wake sidebar once so it
			// binds to liveState immediately on subsequent track transitions.
			c.Post(func() {
				if alive {
					bumpSignal(a.sig.revWallpaper)
				}
			})
		}

		veilMemo := ui.NewMemo(func() style.Color {
			_ = a.sig.revThemes.Get()
			_ = a.sig.revThemeDraft.Get()
			th := a.activeThemeDef()
			dark := a.isDark(c)
			rk := a.rawTokens(c)
			dim := ThemeBackgroundDim(th, dark)
			if bg := th.BackgroundFor(dark); bg != nil && bg.Mode == "album" {
				dim = adaptiveAlbumVeilDimLayers(dim, liveVisLayers(), a.wallpapers, rk)
			}
			return rk.Ground.Alpha(dim)
		})

		// syncSharpHolds reconciles 1:1 slot-owned artwork holds for every sharp
		// album layer currently displayed on screen (curr + active outgoing slots,
		// excluding heldURL which is already pinned by the active target hold).
		// Acquires new holds before releasing removed ones so no live bitmap ever
		// transiently drops to 0 holders, and immediately frees holds for layers
		// that are replaced, cleared, or never entered a transition.
		syncSharpHolds := func() {
			var want map[string]struct{}
			if alive && blurMemo.Peek() <= 0 {
				if currURL != "" && currImgSig.Peek() != nil && currURL != heldURL {
					if want == nil {
						want = map[string]struct{}{}
					}
					want[currURL] = struct{}{}
				}
				out := outLayersSig.Peek()
				for i := range out.n {
					if u := out.items[i].url; u != "" && out.items[i].img != nil && u != heldURL {
						if want == nil {
							want = map[string]struct{}{}
						}
						want[u] = struct{}{}
					}
				}
			}
			for u := range want {
				if _, ok := pinnedHolds[u]; !ok {
					if _, rel := a.holdArt(u, 600); rel != nil {
						pinnedHolds[u] = rel
					}
				}
			}
			for u, rel := range pinnedHolds {
				if _, ok := want[u]; !ok {
					rel()
					delete(pinnedHolds, u)
				}
			}
		}
		setTargetHold := func(newURL string) *ui.Signal[ui.ImageSource] {
			if newURL == heldURL && (newURL == "" || heldSig != nil) {
				syncSharpHolds()
				return heldSig
			}
			oldRel := heldRel
			if newURL != "" {
				sig, rel := a.holdArt(newURL, 600)
				heldSig, heldRel, heldURL = sig, rel, newURL
				heldSigRef.Set(sig)
			} else {
				heldSig, heldRel, heldURL = nil, nil, ""
				if alive && heldSigRef.Peek() != nil {
					heldSigRef.Set(nil)
				}
			}
			syncSharpHolds()
			if oldRel != nil {
				oldRel()
			}
			return heldSig
		}
		releaseAllHolds := func() {
			if heldRel != nil {
				heldRel()
				heldRel = nil
			}
			heldSig, heldURL = nil, ""
			if alive && heldSigRef.Peek() != nil {
				heldSigRef.Set(nil)
			}
			for u, rel := range pinnedHolds {
				rel()
				delete(pinnedHolds, u)
			}
		}
		ui.OnCleanup(func() {
			alive = false
			if a.wallLive != nil && a.wallLive[c] == liveState {
				delete(a.wallLive, c)
				a.wallpaperPresented = presentedWallpaper{}
				c.Post(func() { bumpSignal(a.sig.revWallpaperPresented) })
			}
			releaseAllHolds()
		})

		sameOutLayer := func(x, y wallOutLayer) bool {
			if x.id != (wallID{}) && y.id != (wallID{}) {
				return x.id == y.id
			}
			if x.ent != nil && y.ent != nil {
				return x.ent == y.ent
			}
			return x.img != nil && x.img == y.img
		}

		// buildOutBlur composites 2+ distinct outgoing layers directly from their
		// lossless cached blur16Pairs (zero cumulative rounding drift, zero FBOs).
		buildOutBlur := func(layers []wallOutLayer) *blur16Pair {
			if len(layers) <= 1 {
				return nil
			}
			blur := blurMemo.Peek()
			sz := ui.Untrack(func() ui.Size { return c.Size().Get() })
			var acc *blur16Pair
			var accW float32
			for _, l := range layers {
				if l.ent == nil || !a.wallpapers.hasSmall(l.ent) || l.startWeight <= 0.0005 {
					continue
				}
				p := a.wallpapers.blurPair(l.ent, blur)
				if p == nil {
					continue
				}
				if acc == nil {
					acc, accW = p, l.startWeight
				} else {
					acc = compositeBlur16Pair(acc, accW, p, l.startWeight, sz.Width, sz.Height)
					accW += l.startWeight
				}
			}
			return acc
		}

		// trimOutgoing caps the outgoing slice to maxSharpOutgoing AFTER any
		// re-entering target layer has already been extracted into currStart,
		// redistributing dropped weight across remaining outgoing slots.
		trimOutgoing := func(nextOut []wallOutLayer) []wallOutLayer {
			for len(nextOut) > maxSharpOutgoing {
				minIdx := 0
				for i := 1; i < len(nextOut); i++ {
					if nextOut[i].startWeight < nextOut[minIdx].startWeight {
						minIdx = i
					}
				}
				dropped := nextOut[minIdx].startWeight
				nextOut = slices.Delete(nextOut, minIdx, minIdx+1)
				var rem float32
				for _, l := range nextOut {
					rem += l.startWeight
				}
				if rem > 0.0005 {
					scale := (rem + dropped) / rem
					for i := range nextOut {
						nextOut[i].startWeight *= scale
					}
				}
			}
			return nextOut
		}

		// snapshotLiveToOutgoing freezes every currently visible layer (previous
		// outgoing stack plus active curr) at its exact live weight and merges
		// duplicate sources without prematurely trimming slots.
		snapshotLiveToOutgoing := func() []wallOutLayer {
			tNow := max(0, min(1, fadeAnim.Peek()))
			curOut := outLayersSig.Peek()
			b := blendSig.Peek()
			curImg, curEnt := currImgSig.Peek(), currEntSig.Peek()

			var nextOut []wallOutLayer
			appendMerged := func(cand wallOutLayer) {
				if cand.startWeight <= 0.0005 || (cand.img == nil && cand.ent == nil) {
					return
				}
				for i := range nextOut {
					if sameOutLayer(nextOut[i], cand) {
						nextOut[i].startWeight += cand.startWeight
						if cand.img != nil {
							nextOut[i].img = cand.img
						}
						if cand.ent != nil {
							nextOut[i].ent = cand.ent
						}
						if cand.url != "" {
							nextOut[i].url = cand.url
						}
						return
					}
				}
				nextOut = append(nextOut, cand)
			}

			for i := range curOut.n {
				l := curOut.items[i]
				l.startWeight *= 1 - tNow
				appendMerged(l)
			}
			wCurr := max(0, min(1, b.currStart+(b.currTarget-b.currStart)*tNow))
			appendMerged(wallOutLayer{
				id:          currID,
				url:         currURL,
				img:         curImg,
				ent:         curEnt,
				startWeight: wCurr,
			})

			// Keep total outgoing weight <= 1.
			var total float32
			for _, l := range nextOut {
				total += l.startWeight
			}
			if total > 1 {
				inv := 1 / total
				for i := range nextOut {
					nextOut[i].startWeight *= inv
				}
			}
			return nextOut
		}

		showReady := func(id wallID, coverURL string, img ui.ImageSource, ent *wallpaperEntry, initial bool) {
			if img == nil && ent != nil {
				img = a.wallpapers.entryImage(ent)
			}
			if img == nil && ent == nil {
				return
			}
			if id == currID && blendSig.Peek().currTarget > 0.5 {
				if coverURL != "" {
					currURL = coverURL
				}
				if img != nil && currImgSig.Peek() != img {
					currImgSig.Set(img)
				}
				if ent != nil && currEntSig.Peek() != ent {
					currEntSig.Set(ent)
				}
				syncSharpHolds()
				return
			}
			instant := !a.PageMotion || ui.Untrack(func() bool { return c.Preferences().ReduceMotion })
			if initial || instant {
				currID, currURL = id, coverURL
				currImgSig.Set(img)
				currEntSig.Set(ent)
				setOutLayers(nil, nil)
				blendSig.Set(wallBlend{currStart: 1, currTarget: 1})
				fadeAnim.Jump(1)
				syncSharpHolds()
				return
			}
			nextOut := snapshotLiveToOutgoing()

			// Clean reveal from solid Ground when nothing is visible.
			if len(nextOut) == 0 {
				currID, currURL = id, coverURL
				currImgSig.Set(img)
				currEntSig.Set(ent)
				setOutLayers(nil, nil)
				blendSig.Set(wallBlend{currStart: 0, currTarget: 1})
				fadeAnim.Jump(0)
				fadeAnim.Animate(1, a.tune.slowed(wallpaperReveal))
				syncSharpHolds()
				return
			}

			// Extract any existing outgoing layer matching id directly into
			// currStart BEFORE trimming to maxSharpOutgoing so re-entering a
			// still-visible cover after a 5-cover chain never drops it.
			var currStart float32
			incoming := wallOutLayer{id: id, url: coverURL, img: img, ent: ent}
			for i := range nextOut {
				if sameOutLayer(nextOut[i], incoming) {
					currStart += nextOut[i].startWeight
					nextOut = slices.Delete(nextOut, i, i+1)
					break
				}
			}
			nextOut = trimOutgoing(nextOut)

			currID, currURL = id, coverURL
			currImgSig.Set(img)
			currEntSig.Set(ent)
			setOutLayers(nextOut, buildOutBlur(nextOut))
			blendSig.Set(wallBlend{currStart: currStart, currTarget: 1})
			fadeAnim.Jump(0)
			fadeAnim.Animate(1, a.tune.slowed(wallpaperCrossfade))
			syncSharpHolds()
		}

		type readyKey struct {
			req    *pendingCover
			target wallTarget
			blur   float32
			rev    uint64
		}
		ui.Watch(func() readyKey {
			req := pending.Get()
			if req == nil {
				return readyKey{}
			}
			return readyKey{
				req:    req,
				target: targetMemo.Get(),
				blur:   blurMemo.Get(),
				rev:    blurRev.Get(),
			}
		}, func(next, _ readyKey) {
			req := next.req
			if req == nil || req.id.mode != next.target.mode || req.id.key != next.target.key {
				return
			}
			if a.wallpapers.hasSmall(req.ent) && (next.blur > 0 || req.img == nil) {
				if a.wallpapers.requestBlur(req.ent, next.blur, blurDone) == nil {
					return
				}
			}
			pending.Set(nil)
			showReady(req.id, req.url, req.img, req.ent, req.initial)
		})

		ui.Watch(fadeAnim.Settled, func(settled, _ bool) {
			if !settled || fadeAnim.Peek() < 0.999 {
				return
			}
			if outLayersSig.Peek().n > 0 || outBlurSig.Peek() != nil {
				setOutLayers(nil, nil)
			}
			b := blendSig.Peek()
			if b.currTarget <= 0.001 {
				currID, currURL = wallID{}, ""
				if currImgSig.Peek() != nil {
					currImgSig.Set(nil)
				}
				if currEntSig.Peek() != nil {
					currEntSig.Set(nil)
				}
				blendSig.Set(wallBlend{})
				setTargetHold("")
			} else {
				if b.currStart != 1 || b.currTarget != 1 {
					blendSig.Set(wallBlend{currStart: 1, currTarget: 1})
				}
				syncSharpHolds()
			}
		})

		clearWallpaper = func() {
			pending.Set(nil)
			currID, currURL = wallID{}, ""
			currImgSig.Set(nil)
			currEntSig.Set(nil)
			setOutLayers(nil, nil)
			blendSig.Set(wallBlend{})
			fadeAnim.Jump(1)
			syncSharpHolds()
		}

		fadeOutWallpaper = func() {
			pending.Set(nil)
			nextOut := trimOutgoing(snapshotLiveToOutgoing())
			if len(nextOut) == 0 {
				setTargetHold("")
				clearWallpaper()
				return
			}
			instant := !a.PageMotion || ui.Untrack(func() bool { return c.Preferences().ReduceMotion })
			if instant {
				setTargetHold("")
				clearWallpaper()
				return
			}
			currID, currURL = wallID{}, ""
			currImgSig.Set(nil)
			currEntSig.Set(nil)
			setOutLayers(nextOut, buildOutBlur(nextOut))
			blendSig.Set(wallBlend{currStart: 0, currTarget: 0})
			fadeAnim.Jump(0)
			fadeAnim.Animate(1, a.tune.slowed(wallpaperCrossfade))
			setTargetHold("")
		}

		syncTarget := func(t wallTarget, force, initial bool) {
			needSharp := blurMemo.Peek() <= 0
			if !force && t == lastTarget {
				return
			}
			prevTarget := lastTarget
			lastTarget = t
			if prevTarget.mode != t.mode || prevTarget.key != t.key || prevTarget.url != t.url {
				switch prevTarget.mode {
				case "image":
					if prevTarget.url != "" {
						a.wallpapers.clearError(prevTarget.url)
					}
				case "album":
					if prevTarget.key != "" {
						a.wallpapers.clearError("album:" + prevTarget.key)
					}
				}
				switch t.mode {
				case "image":
					if t.url != "" {
						a.wallpapers.clearError(t.url)
					}
				case "album":
					if t.key != "" {
						a.wallpapers.clearError("album:" + t.key)
					}
				}
			}
			id := wallID{mode: t.mode, key: t.key}
			switch t.mode {
			case "image":
				setTargetHold("")
				if t.url == "" {
					clearWallpaper()
					a.setWallpaperErr("", "")
					return
				}
				if !isValidWallpaperURL(t.url) {
					clearWallpaper()
					a.setWallpaperErr(t.url, locales.SettingsThemeInvalidURL())
					return
				}
				var fetchFn func(context.Context, string) ([]byte, error)
				if a.Store != nil && a.Store.Client() != nil && strings.HasPrefix(t.url, a.Store.Client().Base()) {
					cl := a.Store.Client()
					fetchFn = cl.FetchThemeAssetBytes
				}
				u := t.url
				needFull := blurMemo.Peek() <= 0
				ent, cachedErr := a.wallpapers.getEntry(u, fetchFn, u, needFull, func() {
					c.Post(func() {
						if !alive {
							return
						}
						cur := ui.Untrack(targetMemo.Get)
						if cur.mode == "image" && cur.url == u {
							ready, errText := a.wallpapers.getCached(u)
							if a.wallpapers.hasImage(ready) {
								if a.wallpapers.entryFullErr(ready) != "" && blurMemo.Peek() <= 0 && a.wallpapers.entryBitmap(ready) == nil {
									a.setWallpaperErr(u, locales.SettingsThemeWallpaperLoadFailed())
								} else {
									a.setWallpaperErr("", "")
								}
								bumpSignal(blurRev)
								present(wallID{mode: cur.mode, key: cur.key}, "", a.wallpapers.entryImage(ready), ready, false)
							} else if errText != "" {
								clearWallpaper()
								a.setWallpaperErr(u, locales.SettingsThemeWallpaperLoadFailed())
							}
						}
						bumpSignal(a.sig.revWallpaper)
					})
				})
				if a.wallpapers.hasImage(ent) {
					if a.wallpapers.entryFullErr(ent) != "" && needFull && a.wallpapers.entryBitmap(ent) == nil {
						a.setWallpaperErr(u, locales.SettingsThemeWallpaperLoadFailed())
					} else {
						a.setWallpaperErr("", "")
					}
					present(id, "", a.wallpapers.entryImage(ent), ent, initial)
				} else if cachedErr != "" {
					clearWallpaper()
					a.setWallpaperErr(u, locales.SettingsThemeWallpaperLoadFailed())
				}
			case "album":
				if t.url == "" {
					hadWallpaper := currImgSig.Peek() != nil || currEntSig.Peek() != nil || outLayersSig.Peek().n > 0
					fadeOutWallpaper()
					if hadWallpaper {
						bumpSignal(a.sig.revWallpaper)
					}
					return
				}
				// Populate the high-precision float thumbnail cache for zero-banding
				// 16-bit Gaussian blur rendering. Prefer already-fetched cover bytes
				// in a.Art's RAM cache so opening an album from Search/Queue/Library
				// starts crossfading immediately without a redundant HTTP fetch.
				cacheKey := "album:" + t.key
				tpl := t.url
				artCache := a.Art
				onAlbumReady := func() {
					c.Post(func() {
						if !alive {
							return
						}
						cur := ui.Untrack(targetMemo.Get)
						if cur.mode == "album" && cur.key == t.key {
							ready, errText := a.wallpapers.getCached(cacheKey)
							if a.wallpapers.hasImage(ready) {
								present(wallID{mode: cur.mode, key: cur.key}, cur.url, a.wallpapers.entryImage(ready), ready, false)
								if a.wallpapers.entryStats(ready).hasStats {
									bumpSignal(a.sig.revWallpaper)
								}
							} else if errText != "" {
								hasSharp := blurMemo.Peek() <= 0 && heldSig != nil && heldSig.Peek() != nil
								if !hasSharp {
									hadWall := currImgSig.Peek() != nil || currEntSig.Peek() != nil || outLayersSig.Peek().n > 0
									fadeOutWallpaper()
									if hadWall {
										bumpSignal(a.sig.revWallpaper)
									}
								}
							}
						}
					})
				}
				var (
					ent       *wallpaperEntry
					cachedErr string
				)
				decodedFromRaw := false
				if artCache != nil {
					if raw, ok := artCache.PeekBytes(tpl); ok {
						ent = a.wallpapers.getEntryFromBytes(cacheKey, raw, false, onAlbumReady)
						decodedFromRaw = true
					}
				}
				if !decodedFromRaw {
					var albumFetch func(context.Context, string) ([]byte, error)
					if artCache != nil {
						albumFetch = func(ctx context.Context, _ string) ([]byte, error) {
							return artCache.FetchBytes(ctx, tpl, 256)
						}
					}
					ent, cachedErr = a.wallpapers.getEntry(cacheKey, albumFetch, tpl, false, onAlbumReady)
				}
				// Only hold the 600px sharp bitmap when blur == 0; blurred Album Glass
				// renders directly from the 16-bit float thumbnail without needing 600px.
				var sharp ui.ImageSource
				if needSharp {
					sig := setTargetHold(t.url)
					if sig != nil {
						sharp = sig.Peek()
					}
					if sharp == nil {
						for _, px := range []int{1200, 768, 512, 256, 128, 64} {
							if src := a.peekArt(t.url, px); src != nil {
								sharp = src
								break
							}
						}
					}
				} else {
					setTargetHold("")
				}
				if a.wallpapers.hasImage(ent) {
					if sharp == nil {
						sharp = a.wallpapers.entryImage(ent)
					}
					present(id, t.url, sharp, ent, initial)
				} else if sharp != nil && needSharp {
					present(id, t.url, sharp, nil, initial)
				} else if cachedErr != "" {
					hadWall := currImgSig.Peek() != nil || currEntSig.Peek() != nil || outLayersSig.Peek().n > 0
					fadeOutWallpaper()
					if hadWall {
						bumpSignal(a.sig.revWallpaper)
					}
				}
			default:
				setTargetHold("")
				clearWallpaper()
			}
		}

		ui.Watch(func() struct {
			t   wallTarget
			rev uint64
		} {
			return struct {
				t   wallTarget
				rev uint64
			}{t: targetMemo.Get(), rev: a.sig.revWallpaper.Get()}
		}, func(next, prev struct {
			t   wallTarget
			rev uint64
		}) {
			syncTarget(next.t, next.rev != prev.rev && next.t.mode == "image", false)
		})

		ui.Watch(func() ui.ImageSource {
			hs := heldSigRef.Get()
			if hs == nil {
				return nil
			}
			return hs.Get()
		}, func(src, _ ui.ImageSource) {
			if src != nil && lastTarget.mode == "album" && lastTarget.url != "" && lastTarget.key != "" {
				wk := wallID{mode: lastTarget.mode, key: lastTarget.key}
				var ent *wallpaperEntry
				if wk == currID {
					ent = currEntSig.Peek()
				} else {
					if curP := pending.Peek(); curP != nil && curP.id == wk {
						ent = curP.ent
					}
					if ent == nil && wk.key != "" {
						ent, _ = a.wallpapers.getCached("album:" + wk.key)
					}
				}
				if wk == currID || blurMemo.Peek() <= 0 {
					present(wk, lastTarget.url, src, ent, false)
				}
			}
		})

		// When the user lowers blur to 0 on a lazily decoded image wallpaper,
		// decode its full-res bitmap off-main-thread without flashing blank.
		type fullReq struct {
			zeroBlur bool
			ent      *wallpaperEntry
		}
		ui.Watch(func() fullReq {
			return fullReq{zeroBlur: blurMemo.Get() <= 0, ent: currEntSig.Get()}
		}, func(next, _ fullReq) {
			if !next.zeroBlur {
				setTargetHold("")
				if cur := ui.Untrack(targetMemo.Get); cur.mode == "image" && cur.url == a.wallpaperErrURL && next.ent != nil && a.wallpapers.entryKey(next.ent) == cur.key && a.wallpapers.hasSmall(next.ent) && a.wallpapers.entryFullErr(next.ent) != "" {
					a.setWallpaperErr("", "")
				}
				return
			}
			if lastTarget.mode == "album" && heldSig == nil && lastTarget.url != "" {
				syncTarget(lastTarget, true, false)
				return
			}
			if next.ent == nil || currImgSig.Peek() != nil {
				return
			}
			if bmp := a.wallpapers.entryBitmap(next.ent); bmp != nil {
				currImgSig.Set(bmp)
				return
			}
			ent := next.ent
			if a.wallpapers.entryFullErr(ent) != "" {
				if cur := ui.Untrack(targetMemo.Get); cur.mode == "image" {
					a.setWallpaperErr(cur.url, locales.SettingsThemeWallpaperLoadFailed())
				}
				return
			}
			a.wallpapers.ensureFull(ent, func() {
				c.Post(func() {
					if !alive || currEntSig.Peek() != ent {
						return
					}
					if bmp := a.wallpapers.entryBitmap(ent); bmp != nil {
						a.setWallpaperErr("", "")
						currImgSig.Set(bmp)
						bumpSignal(blurRev)
					} else if a.wallpapers.entryFullErr(ent) != "" && blurMemo.Peek() <= 0 {
						if cur := ui.Untrack(targetMemo.Get); cur.mode == "image" {
							a.setWallpaperErr(cur.url, locales.SettingsThemeWallpaperLoadFailed())
						}
					}
				})
			})
		})

		useBlur16 := ui.NewMemo(func() bool {
			ent := currEntSig.Get()
			if a.wallpapers.hasSmall(ent) {
				// Stay on the 16-bit shader while blur > 0, or while full-res bmp
				// finishes lazy decoding after dragging blur down to 0.
				return blurMemo.Get() > 0 || currImgSig.Get() == nil
			}
			// Keep fading out on the 16-bit shader when clearing back to Ground.
			if out := outLayersSig.Get(); out.n > 0 {
				if outBlurSig.Get() != nil {
					return blurMemo.Get() > 0 || outImgSigs[0].Get() == nil
				}
				if a.wallpapers.hasSmall(out.items[0].ent) {
					return blurMemo.Get() > 0 || outImgSigs[0].Get() == nil
				}
			}
			return false
		})
		fadeSettled := ui.NewMemo(func() bool {
			return fadeAnim.Settled() && fadeAnim.Peek() >= 0.999 && outLayersSig.Get().n == 0
		})
		// Publish the authoritative currently-presented wallpaper state so
		// scroll edge strips and sidebar glass stay locked to the exact live
		// image, blur pair, and crossfade settlement without guessing cache
		// keys or racing with background ensureFull/blur workers.
		// Use ui.Watch so writing revWallpaperPresented stays outside MyGo's
		// owned-write scope.
		ui.Watch(func() presentedWallpaper {
			_ = blurRev.Get()
			blur16 := useBlur16.Get()
			settled := fadeSettled.Get()
			veil := veilMemo.Get()
			rk := a.rawTokens(c)
			ground := rk.Ground
			switch {
			case !settled:
				return presentedWallpaper{veil: veil, ground: ground, settled: false, ready: false}
			case blur16:
				ent := currEntSig.Get()
				if pair := a.wallpapers.peekBlur(ent, blurMemo.Get()); pair != nil && pair.hi != nil && pair.lo != nil {
					return presentedWallpaper{
						hi: pair.hi, lo: pair.lo, veil: veil, ground: ground,
						isSharp: false, settled: true, ready: true,
					}
				}
				return presentedWallpaper{veil: veil, ground: ground, settled: false, ready: false}
			default:
				if bmp, ok := currImgSig.Get().(*ui.Bitmap); ok && bmp != nil {
					return presentedWallpaper{
						hi: bmp, veil: veil, ground: ground,
						isSharp: true, settled: true, ready: true,
					}
				}
				return presentedWallpaper{veil: veil, ground: ground, settled: true, ready: false}
			}
		}, func(next, _ presentedWallpaper) {
			a.setWallpaperPresented(next)
		})

		sharpOutOpacity := func(slot int) float32 {
			out := outLayersSig.Get()
			if slot >= out.n || out.items[slot].img == nil {
				return 0
			}
			t := liveT()
			b := blendSig.Get()
			wCurr := max(0, min(1, b.currStart+(b.currTarget-b.currStart)*t))
			if currImgSig.Get() == nil {
				wCurr = 0
			}
			// Exact telescoping Porter-Duff Source-Over opacity:
			// alpha_i = w_i / (1 - sum_{j > i} w_j - wCurr)
			above := wCurr
			for j := slot + 1; j < out.n; j++ {
				if out.items[j].img != nil {
					above += out.items[j].startWeight * (1 - t)
				}
			}
			wi := out.items[slot].startWeight * (1 - t)
			if wi <= 0.0005 {
				return 0
			}
			rem := 1 - above
			if rem <= 0.0005 {
				return 0
			}
			return min(float32(1), wi/rem)
		}

		ui.Box().Key("wallpaper-layer").Style(
			style.Position(style.Absolute),
			style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
			style.Overflow(style.Clip),
			style.Background(adaptiveInk.Ground),
		).PassThrough(true).Children(func() {
			// Sharp (blur == 0) path or transient fallback while float thumbnail decodes.
			ui.Show(func() bool { return !useBlur16.Get() }, func() {
				outKeys := [maxSharpOutgoing]string{"wallpaper-prev", "wallpaper-prev-1", "wallpaper-prev-2", "wallpaper-prev-3"}
				ui.Image(outImgSigs[0]).Fit(ui.Cover).Key(outKeys[0]).Style(
					style.Position(style.Absolute),
					style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
					style.Opacity(func() float32 { return sharpOutOpacity(0) }),
				)
				for idx := 1; idx < maxSharpOutgoing; idx++ {
					slot := idx
					ui.Show(func() bool { return outImgSigs[slot].Get() != nil }, func() {
						ui.Image(outImgSigs[slot]).Fit(ui.Cover).Key(outKeys[slot]).Style(
							style.Position(style.Absolute),
							style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
							style.Opacity(func() float32 { return sharpOutOpacity(slot) }),
						)
					})
				}
				ui.Image(currImgSig).Fit(ui.Cover).Key("wallpaper-curr").Style(
					style.Position(style.Absolute),
					style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
					style.Opacity(func() float32 {
						if currImgSig.Get() == nil {
							return 0
						}
						_, wCurr := liveWeights()
						return wCurr
					}),
				)
				veil := ui.Box().Key("wallpaper-veil-flat").Style(
					style.Position(style.Absolute),
					style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
				)
				values := wallpaperDim.NewValues()
				ui.Effect(func() {
					tint := veilMemo.Get()
					if tint.A == 0 || (currImgSig.Get() == nil && outLayersSig.Get().n == 0) {
						veil.Draw(nil)
						return
					}
					if c.PreparingGPU() {
						veil.Draw(func(p *ui.Painter, r ui.Rect) { p.Fill(r, tint, 0) })
						veil.Repaint()
						return
					}
					values.Color(wallpaperDimVeil, tint)
					veil.Draw(func(p *ui.Painter, r ui.Rect) {
						wallpaperDim.Draw(p, r, shader.Options{Values: values})
					})
					veil.Repaint()
				})
			}, func() {
				// True 16-bit blurred wallpaper + float32 weighted blend + veil + IGN
				// dither. Draw directly to the main pass while fading so every fade
				// step stays float32-dithered without reallocating a cache FBO per frame;
				// switch to a cached static layer once settled so steady frames pay zero
				// shader cost.
				blurSettled := ui.NewMemo(func() bool {
					b := blendSig.Get()
					return fadeSettled.Get() && b.currTarget > 0.5 && currEntSig.Get() != nil
				})
				drawBlur16 := func(p *ui.Painter, r ui.Rect, values *shader.Values, currPair, prevPair *blur16Pair, veil style.Color, wPrev, wCurr float32) {
					if prevPair == nil {
						wPrev = 0
					}
					if currPair == nil {
						wCurr = 0
					}
					if wPrev <= 0.0005 && wCurr <= 0.0005 {
						return
					}
					ref := currPair
					if ref == nil {
						ref = prevPair
					}
					imgs := [4]*ui.Bitmap{ref.hi, ref.lo, ref.hi, ref.lo}
					currMap := coverTexMap(r, ref.hi)
					prevMap := currMap
					if prevPair != nil {
						imgs[0], imgs[1] = prevPair.hi, prevPair.lo
						prevMap = coverTexMap(r, prevPair.hi)
					}
					if currPair != nil {
						imgs[2], imgs[3] = currPair.hi, currPair.lo
						currMap = coverTexMap(r, currPair.hi)
					}
					values.Color(wallpaperBlur16Veil, veil).
						Float(wallpaperBlur16PrevWeight, wPrev).
						Float(wallpaperBlur16CurrWeight, wCurr).
						Vec4(wallpaperBlur16PrevMap, prevMap[0], prevMap[1], prevMap[2], prevMap[3]).
						Vec4(wallpaperBlur16CurrMap, currMap[0], currMap[1], currMap[2], currMap[3])
					wallpaperBlur16Shader.Draw(p, r, shader.Options{Values: values, Images: imgs})
				}
				ui.Show(blurSettled.Get, func() {
					canvas := ui.Box().Key("wallpaper-blur16").Style(
						style.Position(style.Absolute),
						style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
					).Cache()
					values := wallpaperBlur16Shader.NewValues()
					var pair *blur16Pair
					var veil style.Color
					ui.Effect(func() {
						_ = blurRev.Get()
						ent := currEntSig.Get()
						next := a.wallpapers.requestBlur(ent, blurMemo.Get(), blurDone)
						if next == nil && ent != nil {
							return
						}
						tint := veilMemo.Get()
						if next != pair || tint != veil {
							pair, veil = next, tint
							canvas.Cache()
							canvas.Repaint()
						}
					})
					canvas.Draw(func(p *ui.Painter, r ui.Rect) {
						drawBlur16(p, r, values, pair, nil, veil, 0, 1)
					})
				}, func() {
					canvas := ui.Box().Key("wallpaper-blur16-fade").Style(
						style.Position(style.Absolute),
						style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
					)
					values := wallpaperBlur16Shader.NewValues()
					var currPair, prevPair *blur16Pair
					var veil style.Color
					ui.Effect(func() {
						_ = blurRev.Get()
						blur := blurMemo.Get()
						ce := currEntSig.Get()
						if next := a.wallpapers.requestBlur(ce, blur, blurDone); next != nil || ce == nil {
							currPair = next
						}
						out := outLayersSig.Get()
						if snap := outBlurSig.Get(); snap != nil {
							prevPair = snap
						} else if out.n > 0 && out.items[0].ent != nil {
							if nextPrev := a.wallpapers.requestBlur(out.items[0].ent, blur, blurDone); nextPrev != nil {
								prevPair = nextPrev
							}
						} else {
							prevPair = nil
						}
						veil = veilMemo.Get()
						_ = blendSig.Get()
						_ = fadeAnim.Get()
						canvas.Repaint()
					})
					canvas.Draw(func(p *ui.Painter, r ui.Rect) {
						wPrev, wCurr := peekWeights()
						drawBlur16(p, r, values, currPair, prevPair, veil, wPrev, wCurr)
					})
				})
			})
		})
	})
}
