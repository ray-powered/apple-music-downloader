package wallpaper

import (
	"math"

	"github.com/egoist/mygo/style"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/internal/themes"
)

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
		sideW = uitheme.SidebarWidth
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
			lum := uitheme.Luminance(c)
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

func populateWallpaperStats(ent *Entry) {
	if ent == nil || len(ent.Small) < 3 {
		return
	}
	w, h := ent.Sw, ent.Sh
	if w <= 0 || h <= 0 || w*h*3 > len(ent.Small) {
		w = len(ent.Small) / 3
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
			r, g, b := ent.Small[o], ent.Small[o+1], ent.Small[o+2]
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
			samples = append(samples, sample{lum: uitheme.Luminance(c), r: r, g: g, b: b})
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
	ent.AvgColor = toColor(sumR/cnt, sumG/cnt, sumB/cnt)
	if topCnt > 0 {
		ent.TopAvgColor = toColor(topR/topCnt, topG/topCnt, topB/topCnt)
	} else {
		ent.TopAvgColor = ent.AvgColor
	}
	lo := samples[len(samples)/10]
	hi := samples[(len(samples)*9)/10]
	ent.DarkColor = toColor(float64(lo.r), float64(lo.g), float64(lo.b))
	ent.BrightColor = toColor(float64(hi.r), float64(hi.g), float64(hi.b))
	if sbBright, sbDark, ok := sidebarStripWorstColors(ent.Small, w, h, 1280, 800, uitheme.SidebarWidth); ok {
		ent.sidebarBrightColor = sbBright
		ent.sidebarDarkColor = sbDark
	} else {
		ent.sidebarDarkColor = ent.DarkColor
		ent.sidebarBrightColor = ent.BrightColor
	}
	ent.sidebarCache = nil
	ent.HasStats = true
}

// OpaqueColor returns c with A=255 (unlike style.Color.Alpha(1), which scales
// existing alpha and leaves translucent colors translucent).
func OpaqueColor(c style.Color) style.Color {
	c.A = 255
	return c
}

// CompositeOver blends an alpha-bearing overlay color over opaque bg.
func CompositeOver(bg, overlay style.Color) style.Color {
	bg = OpaqueColor(bg)
	if overlay.A == 0 {
		return bg
	}
	if overlay.A == 255 {
		return overlay
	}
	return bg.Mix(OpaqueColor(overlay), float32(overlay.A)/255)
}

// contrastChecksPass reports whether every (fg, overlay) pair that already
// meets minRatio on refBg also meets minRatio on candidateBg.
func contrastChecksPass(candidateBg, refBg style.Color, minRatio float64, pairs [][2]style.Color) bool {
	for _, p := range pairs {
		fg, overlay := p[0], p[1]
		if fg.A == 0 {
			continue
		}
		if uitheme.Contrast(OpaqueColor(fg), CompositeOver(refBg, overlay)) < minRatio {
			continue
		}
		if uitheme.Contrast(OpaqueColor(fg), CompositeOver(candidateBg, overlay)) < minRatio {
			return false
		}
	}
	return true
}

func entryWorstColor(ent *Entry, dark bool) (style.Color, bool) {
	if ent == nil || !ent.HasStats {
		return style.Color{}, false
	}
	worst := ent.DarkColor
	if dark {
		worst = ent.BrightColor
	}
	if worst.A == 0 {
		worst = ent.AvgColor
	}
	if worst.A == 0 {
		return style.Color{}, false
	}
	return OpaqueColor(worst), true
}

func adaptiveAlbumVeilDimForColor(baseDim float32, worst style.Color, rk *uitheme.Tokens) float32 {
	if rk == nil || worst.A == 0 {
		return baseDim
	}
	worst = OpaqueColor(worst)
	ground := OpaqueColor(rk.Ground)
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

// AdaptiveAlbumVeilDim raises the veil opacity on automatic Album Glass cover
// art when a strongly opposing cover (e.g. pitch-black cover on Light mode, or
// bright pink / pure-white cover on Dark mode) would drop primary/muted text,
// wash cards, or semantic status badges below WCAG 4.5:1.
func AdaptiveAlbumVeilDim(baseDim float32, ent *Entry, rk *uitheme.Tokens) float32 {
	if rk == nil {
		return baseDim
	}
	worst, ok := entryWorstColor(ent, rk.Dark)
	if !ok {
		return baseDim
	}
	return adaptiveAlbumVeilDimForColor(baseDim, worst, rk)
}

type WallVisLayer struct {
	Ent    *Entry
	Weight float32
}

type LiveState struct {
	Read func(th *themes.Theme, dark bool, rk *uitheme.Tokens) (layers []WallVisLayer, dim float32)
}

func OpposingFallbackTone(dark bool) style.Color {
	if dark {
		return style.RGB(210, 210, 210)
	}
	return style.RGB(45, 45, 45)
}

// adaptiveAlbumVeilDimLayers computes the adaptive veil dim across all live
// visible wallpaper layers (outgoing stack + current + Ground remainder) so
// multi-layer crossfades and fade-outs never drop protection early.
func adaptiveAlbumVeilDimLayers(baseDim float32, layers []WallVisLayer, wc *Cache, rk *uitheme.Tokens) float32 {
	if rk == nil || len(layers) == 0 {
		return baseDim
	}
	var sumW float32
	for _, l := range layers {
		if l.Weight > 0.0005 {
			sumW += l.Weight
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
	ground := OpaqueColor(rk.Ground)
	wGround := max(float32(0), 1-sumW)
	r := float32(ground.R) * wGround
	g := float32(ground.G) * wGround
	b := float32(ground.B) * wGround
	fallback := OpposingFallbackTone(rk.Dark)
	for _, l := range layers {
		w := l.Weight * scale
		if w <= 0.0005 {
			continue
		}
		var stats Entry
		if l.Ent != nil {
			stats = wc.EntryStats(l.Ent)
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

func AdaptiveSidebarGlassOpacityForColor(baseOp float32, worst style.Color, dim float32, rk *uitheme.Tokens) float32 {
	if rk == nil || worst.A == 0 || baseOp >= 0.995 {
		return baseOp
	}
	under := OpaqueColor(worst).Mix(OpaqueColor(rk.Ground), dim)
	sbOpaque := OpaqueColor(rk.SidebarBg)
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

// AdaptiveSidebarGlassOpacity preserves the airy frosted-glass sidebar fill
// whenever contrast holds (including Dark/Light Album Glass across all covers)
// and only lifts opacity under extreme opposing low-dim wallpapers or localized
// bright/dark patches behind the sidebar so navigation, selected pills,
// mini-player, and server status cards stay >= 4.5:1.
func AdaptiveSidebarGlassOpacity(baseOp float32, ent *Entry, dim float32, rk *uitheme.Tokens) float32 {
	if ent == nil || !ent.HasStats || rk == nil || baseOp >= 0.995 {
		return baseOp
	}
	worst, ok := entryWorstColor(ent, rk.Dark)
	if !ok {
		return baseOp
	}
	if rk.Dark {
		if ent.sidebarBrightColor.A != 0 && uitheme.Luminance(OpaqueColor(ent.sidebarBrightColor)) > uitheme.Luminance(worst) {
			worst = OpaqueColor(ent.sidebarBrightColor)
		}
	} else {
		if ent.sidebarDarkColor.A != 0 && uitheme.Luminance(OpaqueColor(ent.sidebarDarkColor)) < uitheme.Luminance(worst) {
			worst = OpaqueColor(ent.sidebarDarkColor)
		}
	}
	return AdaptiveSidebarGlassOpacityForColor(baseOp, worst, dim, rk)
}
