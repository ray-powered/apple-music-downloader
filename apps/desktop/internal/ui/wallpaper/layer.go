package wallpaper

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/themes"
)

var (
	// wallpaperCrossfade blends smoothly between consecutive Album Glass covers
	// (or custom wallpapers) in full float32.
	wallpaperCrossfade = ui.Animation{Duration: 460 * time.Millisecond, Ease: ui.EaseInOut}
	// wallpaperReveal gently fades in the first wallpaper bitmap after async decode.
	wallpaperReveal = ui.Animation{Duration: 260 * time.Millisecond, Ease: ui.EaseOut}

	// WallpaperBlur16Shader reconstructs 16-bit-per-channel (65,536-level)
	// Gaussian-blurred RGB packed across hi/lo byte textures, performs bilinear
	// filtering (in full float32 via MyGo's software/shader exact bilinear
	// expansion, which is affine-linear across hi and lo), weighted prev/curr/
	// ground blending, and dim veil blending in float32, then applies half-level
	// Interleaved Gradient Noise dithering anchored to physical pixels. This
	// avoids rounding the intermediate blur to 8 bits.
	WallpaperBlur16Shader = widgets.MustPrepareShader(`package main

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
	WallpaperBlur16Veil       = WallpaperBlur16Shader.Uniform("Veil")
	WallpaperBlur16PrevWeight = WallpaperBlur16Shader.Uniform("PrevWeight")
	WallpaperBlur16CurrWeight = WallpaperBlur16Shader.Uniform("CurrWeight")
	WallpaperBlur16PrevMap    = WallpaperBlur16Shader.Uniform("PrevMap")
	WallpaperBlur16CurrMap    = WallpaperBlur16Shader.Uniform("CurrMap")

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

// Layer paints the optional full-window custom wallpaper (or album
// artwork backdrop) beneath sidebar + main. Blurred wallpapers use a true
// 16-bit-per-channel float Gaussian blur + single-pass dithered shader. Sharp
// wallpapers keep full-resolution ui.Images and a separate dithered veil.
func (a View) Layer() {
	c := ui.Current()
	a.WallpaperCache()
	hasWallpaper := ui.NewMemo(func() bool {
		_ = a.RevThemes().Get()
		_ = a.RevThemeDraft().Get()
		return uitheme.ThemeHasWallpaperFor(a.ActiveThemeDef(), a.IsDark(c))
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
			_ = a.RevThemes().Get()
			_ = a.RevThemeDraft().Get()
			th := a.ActiveThemeDef()
			dark := a.IsDark(c)
			if !uitheme.ThemeHasWallpaperFor(th, dark) {
				return wallTarget{}
			}
			bg := th.BackgroundFor(dark)
			mode := bg.Mode
			switch mode {
			case "image":
				u := a.WallpaperURLForSide(th, dark)
				return wallTarget{mode: mode, url: u, key: u}
			case "album":
				u := a.CurrentWallpaperCoverTpl()
				k := u
				if norm, _ := a.ArtKey(u, 600); norm != "" {
					k = norm
				}
				return wallTarget{mode: mode, url: u, key: k}
			default:
				return wallTarget{}
			}
		})
		blurMemo := ui.NewMemo(func() float32 {
			_ = a.RevThemes().Get()
			_ = a.RevThemeDraft().Get()
			return uitheme.ThemeBackgroundBlurFor(a.ActiveThemeDef(), a.IsDark(c))
		})
		const maxSharpOutgoing = 4
		type wallOutLayer struct {
			id          wallID
			url         string // sharp album template URL pinned by pinnedHolds when blur == 0
			img         ui.ImageSource
			ent         *Entry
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
			currEntSig       *ui.Signal[*Entry]
			outLayersSig     *ui.Signal[wallOutStack]
			outBlurSig       *ui.Signal[*blur16Pair]
		)
		type pendingCover struct {
			id      wallID
			url     string
			img     ui.ImageSource
			ent     *Entry
			initial bool
		}
		pending := ui.NewSignal[*pendingCover](nil)
		blurRev := ui.NewSignal(uint64(0))
		blurDone := func() {
			c.Post(func() {
				if !alive {
					return
				}
				a.BumpSignal(blurRev)
			})
		}
		present := func(id wallID, coverURL string, img ui.ImageSource, ent *Entry, initial bool) {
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
					if cached, _ := a.WallpaperCache().GetCached("album:" + id.key); cached != nil {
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
			initEnt  *Entry
		)
		seedInitialWallpaper := func() {
			lastTarget = initTarget
			id := wallID{mode: initTarget.mode, key: initTarget.key}
			switch initTarget.mode {
			case "image":
				if initTarget.url == "" {
					return
				}
				if !IsValidWallpaperURL(initTarget.url) {
					badURL := initTarget.url
					c.Post(func() {
						if alive {
							a.SetWallpaperErr(badURL, locales.SettingsThemeInvalidURL())
						}
					})
					return
				}
				var fetchFn func(context.Context, string) ([]byte, error)
				if a.Store() != nil && a.Store().Client() != nil && strings.HasPrefix(initTarget.url, a.Store().Client().Base()) {
					cl := a.Store().Client()
					fetchFn = cl.FetchThemeAssetBytes
				}
				u := initTarget.url
				ent, cachedErr := a.WallpaperCache().GetEntry(u, fetchFn, u, initBlur <= 0, func() {
					c.Post(func() {
						if !alive {
							return
						}
						cur := ui.Untrack(targetMemo.Get)
						if cur.mode == "image" && cur.url == u {
							ready, errText := a.WallpaperCache().GetCached(u)
							if a.WallpaperCache().HasImage(ready) {
								if a.WallpaperCache().EntryFullErr(ready) != "" && blurMemo.Peek() <= 0 && a.WallpaperCache().EntryBitmap(ready) == nil {
									a.SetWallpaperErr(u, locales.SettingsThemeWallpaperLoadFailed())
								} else {
									a.SetWallpaperErr("", "")
								}
								a.BumpSignal(blurRev)
								present(wallID{mode: cur.mode, key: cur.key}, "", a.WallpaperCache().entryImage(ready), ready, false)
							} else if errText != "" {
								if clearWallpaper != nil {
									clearWallpaper()
								}
								a.SetWallpaperErr(u, locales.SettingsThemeWallpaperLoadFailed())
							}
						}
						a.BumpSignal(a.RevWallpaper())
					})
				})
				if a.WallpaperCache().HasImage(ent) {
					img := a.WallpaperCache().entryImage(ent)
					if a.WallpaperCache().EntryFullErr(ent) != "" && initBlur <= 0 && img == nil {
						c.Post(func() {
							if alive {
								a.SetWallpaperErr(u, locales.SettingsThemeWallpaperLoadFailed())
							}
						})
					}
					if a.WallpaperCache().HasSmall(ent) && (initBlur > 0 || img == nil) {
						if a.WallpaperCache().requestBlur(ent, initBlur, blurDone) == nil {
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
							a.SetWallpaperErr(u, locales.SettingsThemeWallpaperLoadFailed())
						}
					})
				}
			case "album":
				if initTarget.url == "" {
					return
				}
				cacheKey := "album:" + initTarget.key
				tpl := initTarget.url
				artCache := a.Art()
				onAlbumReady := func() {
					c.Post(func() {
						if !alive {
							return
						}
						cur := ui.Untrack(targetMemo.Get)
						if cur.mode == "album" && cur.key == initTarget.key {
							ready, errText := a.WallpaperCache().GetCached(cacheKey)
							if a.WallpaperCache().HasImage(ready) {
								present(wallID{mode: cur.mode, key: cur.key}, cur.url, a.WallpaperCache().entryImage(ready), ready, false)
								if a.WallpaperCache().EntryStats(ready).HasStats {
									a.BumpSignal(a.RevWallpaper())
								}
							} else if errText != "" {
								hasSharp := blurMemo.Peek() <= 0 && heldSig != nil && heldSig.Peek() != nil
								if !hasSharp && fadeOutWallpaper != nil {
									hadWall := (currImgSig != nil && currImgSig.Peek() != nil) ||
										(currEntSig != nil && currEntSig.Peek() != nil) ||
										(outLayersSig != nil && outLayersSig.Peek().n > 0)
									fadeOutWallpaper()
									if hadWall {
										a.BumpSignal(a.RevWallpaper())
									}
								}
							}
						}
					})
				}
				var ent *Entry
				decodedFromRaw := false
				if artCache != nil {
					if raw, ok := artCache.PeekBytes(tpl); ok {
						ent = a.WallpaperCache().GetEntryFromBytes(cacheKey, raw, false, onAlbumReady)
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
					ent, _ = a.WallpaperCache().GetEntry(cacheKey, albumFetch, tpl, false, onAlbumReady)
				}
				var sharp ui.ImageSource
				if initBlur <= 0 {
					sig, rel := a.HoldArt(initTarget.url, 600)
					heldSig, heldRel, heldURL = sig, rel, initTarget.url
					initHeld = sig
					if sig != nil {
						sharp = sig.Peek()
					}
					if sharp == nil {
						for _, px := range []int{1200, 768, 512, 256, 128, 64} {
							if src := a.PeekArt(initTarget.url, px); src != nil {
								sharp = src
								break
							}
						}
					}
				}
				if a.WallpaperCache().HasImage(ent) {
					if sharp == nil {
						sharp = a.WallpaperCache().entryImage(ent)
					}
					if a.WallpaperCache().HasSmall(ent) && (initBlur > 0 || sharp == nil) {
						if a.WallpaperCache().requestBlur(ent, initBlur, blurDone) == nil {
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
		liveVisLayers := func() []WallVisLayer {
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
			vis := make([]WallVisLayer, 0, out.n+1)
			for i := range out.n {
				l := out.items[i]
				w := l.startWeight * (1 - t)
				if w > 0.0005 && (l.ent != nil || l.img != nil) {
					vis = append(vis, WallVisLayer{Ent: l.ent, Weight: w})
				}
			}
			if hasCurr {
				vis = append(vis, WallVisLayer{Ent: ce, Weight: wCurr})
			}
			return vis
		}

		// Register live reactive wallpaper state for effectiveSidebarBg so the
		// sidebar samples exact live transition layers and weights with zero
		// OwnedWrites and zero idle frame wakeups.
		liveState := &LiveState{
			Read: func(th *themes.Theme, dark bool, rk *uitheme.Tokens) ([]WallVisLayer, float32) {
				vis := liveVisLayers()
				dim := uitheme.ThemeBackgroundDim(th, dark)
				if bg := th.BackgroundFor(dark); bg != nil && bg.Mode == "album" {
					dim = adaptiveAlbumVeilDimLayers(dim, vis, a.WallpaperCache(), rk)
				}
				return vis, dim
			},
		}
		if (*a.LiveLayers()) == nil {
			(*a.LiveLayers()) = map[*ui.Context]*LiveState{}
		}
		(*a.LiveLayers())[c] = liveState
		if !initHasWallpaper {
			// If wallpaper turned on after initial mount (e.g. switching from
			// Default to Album Glass mid-session), wake sidebar once so it
			// binds to liveState immediately on subsequent track transitions.
			c.Post(func() {
				if alive {
					a.BumpSignal(a.RevWallpaper())
				}
			})
		}

		veilMemo := ui.NewMemo(func() style.Color {
			_ = a.RevThemes().Get()
			_ = a.RevThemeDraft().Get()
			th := a.ActiveThemeDef()
			dark := a.IsDark(c)
			rk := a.RawTokens(c)
			dim := uitheme.ThemeBackgroundDim(th, dark)
			if bg := th.BackgroundFor(dark); bg != nil && bg.Mode == "album" {
				dim = adaptiveAlbumVeilDimLayers(dim, liveVisLayers(), a.WallpaperCache(), rk)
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
					if _, rel := a.HoldArt(u, 600); rel != nil {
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
				sig, rel := a.HoldArt(newURL, 600)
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
			if (*a.LiveLayers()) != nil && (*a.LiveLayers())[c] == liveState {
				delete((*a.LiveLayers()), c)
				(*a.Presented()) = Presented{}
				c.Post(func() { a.BumpSignal(a.RevWallpaperPresented()) })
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
				if l.ent == nil || !a.WallpaperCache().HasSmall(l.ent) || l.startWeight <= 0.0005 {
					continue
				}
				p := a.WallpaperCache().BlurPair(l.ent, blur)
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

		showReady := func(id wallID, coverURL string, img ui.ImageSource, ent *Entry, initial bool) {
			if img == nil && ent != nil {
				img = a.WallpaperCache().entryImage(ent)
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
			instant := !a.PageMotion() || ui.Untrack(func() bool { return c.Preferences().ReduceMotion })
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
				fadeAnim.Animate(1, a.Slowed(wallpaperReveal))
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
			fadeAnim.Animate(1, a.Slowed(wallpaperCrossfade))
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
			if a.WallpaperCache().HasSmall(req.ent) && (next.blur > 0 || req.img == nil) {
				if a.WallpaperCache().requestBlur(req.ent, next.blur, blurDone) == nil {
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
			instant := !a.PageMotion() || ui.Untrack(func() bool { return c.Preferences().ReduceMotion })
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
			fadeAnim.Animate(1, a.Slowed(wallpaperCrossfade))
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
						a.WallpaperCache().ClearError(prevTarget.url)
					}
				case "album":
					if prevTarget.key != "" {
						a.WallpaperCache().ClearError("album:" + prevTarget.key)
					}
				}
				switch t.mode {
				case "image":
					if t.url != "" {
						a.WallpaperCache().ClearError(t.url)
					}
				case "album":
					if t.key != "" {
						a.WallpaperCache().ClearError("album:" + t.key)
					}
				}
			}
			id := wallID{mode: t.mode, key: t.key}
			switch t.mode {
			case "image":
				setTargetHold("")
				if t.url == "" {
					clearWallpaper()
					a.SetWallpaperErr("", "")
					return
				}
				if !IsValidWallpaperURL(t.url) {
					clearWallpaper()
					a.SetWallpaperErr(t.url, locales.SettingsThemeInvalidURL())
					return
				}
				var fetchFn func(context.Context, string) ([]byte, error)
				if a.Store() != nil && a.Store().Client() != nil && strings.HasPrefix(t.url, a.Store().Client().Base()) {
					cl := a.Store().Client()
					fetchFn = cl.FetchThemeAssetBytes
				}
				u := t.url
				needFull := blurMemo.Peek() <= 0
				ent, cachedErr := a.WallpaperCache().GetEntry(u, fetchFn, u, needFull, func() {
					c.Post(func() {
						if !alive {
							return
						}
						cur := ui.Untrack(targetMemo.Get)
						if cur.mode == "image" && cur.url == u {
							ready, errText := a.WallpaperCache().GetCached(u)
							if a.WallpaperCache().HasImage(ready) {
								if a.WallpaperCache().EntryFullErr(ready) != "" && blurMemo.Peek() <= 0 && a.WallpaperCache().EntryBitmap(ready) == nil {
									a.SetWallpaperErr(u, locales.SettingsThemeWallpaperLoadFailed())
								} else {
									a.SetWallpaperErr("", "")
								}
								a.BumpSignal(blurRev)
								present(wallID{mode: cur.mode, key: cur.key}, "", a.WallpaperCache().entryImage(ready), ready, false)
							} else if errText != "" {
								clearWallpaper()
								a.SetWallpaperErr(u, locales.SettingsThemeWallpaperLoadFailed())
							}
						}
						a.BumpSignal(a.RevWallpaper())
					})
				})
				if a.WallpaperCache().HasImage(ent) {
					if a.WallpaperCache().EntryFullErr(ent) != "" && needFull && a.WallpaperCache().EntryBitmap(ent) == nil {
						a.SetWallpaperErr(u, locales.SettingsThemeWallpaperLoadFailed())
					} else {
						a.SetWallpaperErr("", "")
					}
					present(id, "", a.WallpaperCache().entryImage(ent), ent, initial)
				} else if cachedErr != "" {
					clearWallpaper()
					a.SetWallpaperErr(u, locales.SettingsThemeWallpaperLoadFailed())
				}
			case "album":
				if t.url == "" {
					hadWallpaper := currImgSig.Peek() != nil || currEntSig.Peek() != nil || outLayersSig.Peek().n > 0
					fadeOutWallpaper()
					if hadWallpaper {
						a.BumpSignal(a.RevWallpaper())
					}
					return
				}
				// Populate the high-precision float thumbnail cache for zero-banding
				// 16-bit Gaussian blur rendering. Prefer already-fetched cover bytes
				// in a.Art's RAM cache so opening an album from Search/Queue/Library
				// starts crossfading immediately without a redundant HTTP fetch.
				cacheKey := "album:" + t.key
				tpl := t.url
				artCache := a.Art()
				onAlbumReady := func() {
					c.Post(func() {
						if !alive {
							return
						}
						cur := ui.Untrack(targetMemo.Get)
						if cur.mode == "album" && cur.key == t.key {
							ready, errText := a.WallpaperCache().GetCached(cacheKey)
							if a.WallpaperCache().HasImage(ready) {
								present(wallID{mode: cur.mode, key: cur.key}, cur.url, a.WallpaperCache().entryImage(ready), ready, false)
								if a.WallpaperCache().EntryStats(ready).HasStats {
									a.BumpSignal(a.RevWallpaper())
								}
							} else if errText != "" {
								hasSharp := blurMemo.Peek() <= 0 && heldSig != nil && heldSig.Peek() != nil
								if !hasSharp {
									hadWall := currImgSig.Peek() != nil || currEntSig.Peek() != nil || outLayersSig.Peek().n > 0
									fadeOutWallpaper()
									if hadWall {
										a.BumpSignal(a.RevWallpaper())
									}
								}
							}
						}
					})
				}
				var (
					ent       *Entry
					cachedErr string
				)
				decodedFromRaw := false
				if artCache != nil {
					if raw, ok := artCache.PeekBytes(tpl); ok {
						ent = a.WallpaperCache().GetEntryFromBytes(cacheKey, raw, false, onAlbumReady)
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
					ent, cachedErr = a.WallpaperCache().GetEntry(cacheKey, albumFetch, tpl, false, onAlbumReady)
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
							if src := a.PeekArt(t.url, px); src != nil {
								sharp = src
								break
							}
						}
					}
				} else {
					setTargetHold("")
				}
				if a.WallpaperCache().HasImage(ent) {
					if sharp == nil {
						sharp = a.WallpaperCache().entryImage(ent)
					}
					present(id, t.url, sharp, ent, initial)
				} else if sharp != nil && needSharp {
					present(id, t.url, sharp, nil, initial)
				} else if cachedErr != "" {
					hadWall := currImgSig.Peek() != nil || currEntSig.Peek() != nil || outLayersSig.Peek().n > 0
					fadeOutWallpaper()
					if hadWall {
						a.BumpSignal(a.RevWallpaper())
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
			}{t: targetMemo.Get(), rev: a.RevWallpaper().Get()}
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
				var ent *Entry
				if wk == currID {
					ent = currEntSig.Peek()
				} else {
					if curP := pending.Peek(); curP != nil && curP.id == wk {
						ent = curP.ent
					}
					if ent == nil && wk.key != "" {
						ent, _ = a.WallpaperCache().GetCached("album:" + wk.key)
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
			ent      *Entry
		}
		ui.Watch(func() fullReq {
			return fullReq{zeroBlur: blurMemo.Get() <= 0, ent: currEntSig.Get()}
		}, func(next, _ fullReq) {
			if !next.zeroBlur {
				setTargetHold("")
				if cur := ui.Untrack(targetMemo.Get); cur.mode == "image" && cur.url == a.WallpaperErrURL() && next.ent != nil && a.WallpaperCache().entryKey(next.ent) == cur.key && a.WallpaperCache().HasSmall(next.ent) && a.WallpaperCache().EntryFullErr(next.ent) != "" {
					a.SetWallpaperErr("", "")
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
			if bmp := a.WallpaperCache().EntryBitmap(next.ent); bmp != nil {
				currImgSig.Set(bmp)
				return
			}
			ent := next.ent
			if a.WallpaperCache().EntryFullErr(ent) != "" {
				if cur := ui.Untrack(targetMemo.Get); cur.mode == "image" {
					a.SetWallpaperErr(cur.url, locales.SettingsThemeWallpaperLoadFailed())
				}
				return
			}
			a.WallpaperCache().EnsureFull(ent, func() {
				c.Post(func() {
					if !alive || currEntSig.Peek() != ent {
						return
					}
					if bmp := a.WallpaperCache().EntryBitmap(ent); bmp != nil {
						a.SetWallpaperErr("", "")
						currImgSig.Set(bmp)
						a.BumpSignal(blurRev)
					} else if a.WallpaperCache().EntryFullErr(ent) != "" && blurMemo.Peek() <= 0 {
						if cur := ui.Untrack(targetMemo.Get); cur.mode == "image" {
							a.SetWallpaperErr(cur.url, locales.SettingsThemeWallpaperLoadFailed())
						}
					}
				})
			})
		})

		useBlur16 := ui.NewMemo(func() bool {
			ent := currEntSig.Get()
			if a.WallpaperCache().HasSmall(ent) {
				// Stay on the 16-bit shader while blur > 0, or while full-res bmp
				// finishes lazy decoding after dragging blur down to 0.
				return blurMemo.Get() > 0 || currImgSig.Get() == nil
			}
			// Keep fading out on the 16-bit shader when clearing back to Ground.
			if out := outLayersSig.Get(); out.n > 0 {
				if outBlurSig.Get() != nil {
					return blurMemo.Get() > 0 || outImgSigs[0].Get() == nil
				}
				if a.WallpaperCache().HasSmall(out.items[0].ent) {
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
		ui.Watch(func() Presented {
			_ = blurRev.Get()
			blur16 := useBlur16.Get()
			settled := fadeSettled.Get()
			veil := veilMemo.Get()
			rk := a.RawTokens(c)
			ground := rk.Ground
			switch {
			case !settled:
				return Presented{Veil: veil, Ground: ground, Settled: false, Ready: false}
			case blur16:
				ent := currEntSig.Get()
				if pair := a.WallpaperCache().PeekBlur(ent, blurMemo.Get()); pair != nil && pair.Hi != nil && pair.Lo != nil {
					return Presented{
						Hi: pair.Hi, Lo: pair.Lo, Veil: veil, Ground: ground,
						IsSharp: false, Settled: true, Ready: true,
					}
				}
				return Presented{Veil: veil, Ground: ground, Settled: false, Ready: false}
			default:
				if bmp, ok := currImgSig.Get().(*ui.Bitmap); ok && bmp != nil {
					return Presented{
						Hi: bmp, Veil: veil, Ground: ground,
						IsSharp: true, Settled: true, Ready: true,
					}
				}
				return Presented{Veil: veil, Ground: ground, Settled: true, Ready: false}
			}
		}, func(next, _ Presented) {
			a.SetWallpaperPresented(next)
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
			style.Background(uitheme.AdaptiveInk.Ground),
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
					imgs := [4]*ui.Bitmap{ref.Hi, ref.Lo, ref.Hi, ref.Lo}
					currMap := CoverTexMap(r, ref.Hi)
					prevMap := currMap
					if prevPair != nil {
						imgs[0], imgs[1] = prevPair.Hi, prevPair.Lo
						prevMap = CoverTexMap(r, prevPair.Hi)
					}
					if currPair != nil {
						imgs[2], imgs[3] = currPair.Hi, currPair.Lo
						currMap = CoverTexMap(r, currPair.Hi)
					}
					values.Color(WallpaperBlur16Veil, veil).
						Float(WallpaperBlur16PrevWeight, wPrev).
						Float(WallpaperBlur16CurrWeight, wCurr).
						Vec4(WallpaperBlur16PrevMap, prevMap[0], prevMap[1], prevMap[2], prevMap[3]).
						Vec4(WallpaperBlur16CurrMap, currMap[0], currMap[1], currMap[2], currMap[3])
					WallpaperBlur16Shader.Draw(p, r, shader.Options{Values: values, Images: imgs})
				}
				ui.Show(blurSettled.Get, func() {
					canvas := ui.Box().Key("wallpaper-blur16").Style(
						style.Position(style.Absolute),
						style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
					).Cache()
					values := WallpaperBlur16Shader.NewValues()
					var pair *blur16Pair
					var veil style.Color
					ui.Effect(func() {
						_ = blurRev.Get()
						ent := currEntSig.Get()
						next := a.WallpaperCache().requestBlur(ent, blurMemo.Get(), blurDone)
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
					values := WallpaperBlur16Shader.NewValues()
					var currPair, prevPair *blur16Pair
					var veil style.Color
					ui.Effect(func() {
						_ = blurRev.Get()
						blur := blurMemo.Get()
						ce := currEntSig.Get()
						if next := a.WallpaperCache().requestBlur(ce, blur, blurDone); next != nil || ce == nil {
							currPair = next
						}
						out := outLayersSig.Get()
						if snap := outBlurSig.Get(); snap != nil {
							prevPair = snap
						} else if out.n > 0 && out.items[0].ent != nil {
							if nextPrev := a.WallpaperCache().requestBlur(out.items[0].ent, blur, blurDone); nextPrev != nil {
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
