package ui

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/textmorph"
	"amdl/apps/desktop/internal/widgets"
)

// An album page opened from a cover other than the queue hero's (a search
// tile, a row, the wall, a song) grows out of that cover: it is an opaque
// surface whose rounded box goes from the cover's box to the main column's,
// with the page, title bar included, laid out at its full size from the
// box's top-left corner, so what is on the page moves with it. The screen
// under it stays whole, blurred and dimmed (motionTune), and nothing of the
// two washes out over the other. The cover flies on q like the box, so it
// stays inside it all the way; the page's light comes in from the plain
// ground; its other parts fade in late, in place on the surface
// (lateShown). Going out runs the same way back. The hero's page morphs
// into place instead (flight.go).

// growPast is how far below 0 q aims going out on a grow flight, mirroring
// flightPast so the cover crosses 0 smoothly without lingering in the spring's
// asymptotic tail.
const growPast = 0.015

// growSurfaceTighten is the q below which the growing surface's surrounding
// blank ground (whose album content has already faded out via lateShown)
// eases tightly onto the flying cover box so no white margin lingers past the
// cover and snaps away at settlement.
const growSurfaceTighten = 0.12

// growsFrom reports whether a page opened from from grows out of its cover.
func growsFrom(from string) bool { return from != "" && !strings.HasPrefix(from, "hero:") }

// growsFromPage reports whether opening an album page from from should use the
// opaque expanding card surface (growSurface). Wallpaper themes share one
// continuous full-window stage behind every screen, so opening an album from a
// row, wall, library, or search cover uses direct shared-element cover flight
// instead of spawning a temporary frosted card box that dissolves on landing.
func (a *App) growsFromPage(from string) bool {
	return !a.isPhoneNow() && growsFrom(from) && !a.hasWallpaperNow()
}

// growing reports whether the page grows in this frame.
func (f *flight) growing() bool { return f.grow && f.moving && !f.still }

// overSidebar reports whether a page flying from or back to the sidebar's card
// should draw across the sidebar edge instead of being clipped by main.
func (f *flight) overSidebar() bool {
	return f.moving && !f.still && strings.HasPrefix(f.from, "now:")
}

// lateShown is how much of the page's own parts show as it grows: none
// until q reaches the tune's Text, all of it a little after.
func (a *App) lateShown() float32 {
	from := a.tune.Text
	return textmorph.Smoothstep(from, min(1, from+0.35), a.fly.q)
}

// growBox is the surface's box in this frame, in the main column's
// coordinates, main being the main column's box in the window, and its
// corner radius: from the cover the page opened from (the last box it was
// seen at) to the whole column, on q.
func (f *flight) growBox(main ui.Rect) (ui.Rect, float32) {
	full := ui.Rect{W: main.W, H: main.H}
	if !f.growing() {
		return full, 0
	}
	if src := f.src[partCover]; src.Ok && src.Box.W > 0 {
		// The part of the cover its list shows: a tile cut by the bar over
		// its list grows from under that bar, as the cover is cut
		// (clipCover).
		top, bottom := f.flightClip(src.Box)
		b := src.Box
		b.Y, b.H = b.Y+top, max(0, b.H-top-bottom)
		f.growFrom, f.growRadius = b, src.Size
	} else if f.growFrom.W <= 0 && f.pick.W > 0 {
		// On the opening sync frame before evaluateFlightParts has populated
		// f.src[partCover], seed from the visible part of the clicked cover
		// box so the initial layout starts below any clipping scroll edge.
		top, bottom := f.flightClip(f.pick)
		b := f.pick
		b.Y, b.H = b.Y+top, max(0, b.H-top-bottom)
		f.growFrom = b
	}
	if f.card.Ok {
		f.growFrom, f.growRadius = f.card.Box, f.card.Size
	}
	from := f.growFrom
	if from.W <= 0 {
		// Nothing seen to grow from: the middle of the column.
		from = ui.Rect{X: main.X + main.W/2, Y: main.Y + main.H/2}
	}
	from.X, from.Y = from.X-main.X, from.Y-main.Y
	q := f.lead()
	surfQ := q
	if !f.card.Ok {
		surfQ = q * textmorph.Smoothstep(0, growSurfaceTighten, q)
	}
	r := ui.Rect{X: textmorph.Lerp(from.X, 0, surfQ), Y: textmorph.Lerp(from.Y, 0, surfQ), W: textmorph.Lerp(from.W, full.W, surfQ), H: textmorph.Lerp(from.H, full.H, surfQ)}
	if !f.card.Ok && surfQ < q && f.cover.W > 0 {
		// Always enclose the flying cover so tightening the surface margin
		// never clips any edge of the cover artwork.
		covX := textmorph.Lerp(from.X, f.cover.X-main.X, q)
		covY := textmorph.Lerp(from.Y, f.cover.Y-main.Y, q)
		covW := textmorph.Lerp(from.W, f.cover.W, q)
		covH := textmorph.Lerp(from.H, f.cover.H, q)
		x0 := min(r.X, covX)
		y0 := min(r.Y, covY)
		x1 := max(r.X+r.W, covX+covW)
		y1 := max(r.Y+r.H, covY+covH)
		r = ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
	}
	return r, textmorph.Lerp(f.growRadius, 0, textmorph.Unit(surfQ))
}

// growSurface builds the album page as the surface it grows on: over the
// main column, which is main in the window, its title bar and page in
// their own layer, and the page's light inside it.
func (a *App) growSurface(sideWidth func() float32, page func() float32, tc *titleClearance) {
	a.ensureSignals()
	c := ui.Current()
	f := &a.fly
	if f.growRect.W <= 0 && f.main.W > 0 {
		f.growRect, f.growRad = f.growBox(f.main)
		f.ridePrev, f.ride = f.ride, ui.Point{X: f.growRect.X, Y: f.growRect.Y}
	}

	surf := ui.Box().Key("surface").Style(
		style.Position(style.Absolute),
		style.Left(func() style.Length {
			_ = a.sig.fly.Get()
			if !f.growing() {
				return style.Offset(0)
			}
			return style.Offset(f.growRect.X)
		}),
		style.Top(func() style.Length {
			_ = a.sig.fly.Get()
			if !f.growing() {
				return style.Offset(0)
			}
			return style.Offset(f.growRect.Y)
		}),
		style.Width(func() style.Length {
			_ = a.sig.fly.Get()
			if !f.growing() {
				return style.Fill
			}
			return style.Px(f.growRect.W)
		}),
		style.Height(func() style.Length {
			_ = a.sig.fly.Get()
			if !f.growing() {
				return style.Fill
			}
			return style.Px(f.growRect.H)
		}),
		style.Overflow(style.Clip),
		style.Radius(func() float32 {
			_ = a.sig.fly.Get()
			if !f.growing() {
				return 0
			}
			return f.growRad
		}),
		style.Background(func() style.Color {
			_ = a.sig.fly.Get()
			_ = a.sig.revThemes.Get()
			_ = a.sig.revThemeDraft.Get()
			if !a.hasWallpaper(c) {
				return adaptiveInk.Ground
			}
			if !f.growing() {
				return style.Transparent
			}
			// During grow/shrink over a wallpaper, ease a light frosted card
			// backing cleanly to Transparent before q=1 so the landing frame
			// matches settled Album with zero snap.
			rk := a.rawTokens(c)
			alpha := min(float32(0.55), rk.CardOpacity*0.75) * (1 - textmorph.Smoothstep(0.50, 0.98, textmorph.Unit(f.q)))
			return rk.Ground.Alpha(alpha)
		}),
		style.Shadow(func() style.BoxShadow {
			_ = a.sig.fly.Get()
			t := textmorph.Unit(f.q)
			if lift := 4 * t * (1 - t); f.growing() && lift > 0.01 {
				return style.BoxShadow{X: 0, Y: 10 * lift, Blur: 24 * lift, Spread: 0, Color: style.RGBA(0, 0, 0, 0.18*lift)}
			}
			return style.BoxShadow{}
		}),
		style.Invisible(func() bool {
			_ = a.sig.fly.Get()
			if !f.ready {
				// Laid out, then matched with what is under it, before it shows.
				return true
			}
			if f.overSidebar() {
				// The card it grows out of stays in its place under it: the page
				// shows over it as it leaves, and is gone from over it before the
				// spring's slow last stretch, which would leave it veiled; gone,
				// it leaves the pointer to the card, whose hover would else come
				// back only after the flight.
				return textmorph.Smoothstep(0.04, 0.2, f.q) <= 0
			}
			return false
		}),
		ui.LiveOpacity(func() float32 {
			_ = a.sig.fly.Get()
			if f.lostAt > 0 {
				return textmorph.Unit(f.q / f.lostAt)
			}
			if f.ready && f.overSidebar() {
				return textmorph.Smoothstep(0.04, 0.2, f.q)
			}
			return 1
		}),
	).PassThrough(func() bool {
		// The pointer goes to the screens' guard meanwhile (screens).
		_ = a.sig.fly.Get()
		return f.moving
	})
	f.surfEl = surf
	ui.OnCleanup(func() {
		if f.surfEl == surf {
			f.surfEl = ui.Element{}
		}
	})

	surf.Children(func() {
		ui.Box().Style(
			style.Position(style.Absolute), style.Top(0), style.Left(0),
			style.Width(func() style.Length {
				_ = a.sig.fly.Get()
				ms := a.sig.mainSize.Get()
				if !f.growing() {
					return style.Fill
				}
				if ms.Width > 0 {
					return style.Px(ms.Width)
				}
				if f.main.W > 0 {
					return style.Px(f.main.W)
				}
				return style.Fill
			}),
			style.Height(func() style.Length {
				_ = a.sig.fly.Get()
				ms := a.sig.mainSize.Get()
				if !f.growing() {
					return style.Fill
				}
				if ms.Height > 0 {
					return style.Px(ms.Height)
				}
				if f.main.H > 0 {
					return style.Px(f.main.H)
				}
				return style.Fill
			}),
		).Children(func() {
			c := ui.Current()
			a.growBackdropShadow.PairFn = func(host ui.Rect) [2]widgets.BackdropShadow {
				return a.heroCoverBackdropShadows(host, true)
			}
			widgets.ShowBackdrop(func() widgets.Backdrop {
				_ = a.sig.revJobStatus.Get()
				_ = a.sig.revAlbum.Get()
				flyRev := a.sig.fly.Get()
				_ = a.sig.revThemes.Get()
				_ = a.sig.revThemeDraft.Get()
				heroRev := a.sig.revHeroShadow.Get()
				_ = a.sig.mainSize.Get()
				rk := a.rawTokens(c)
				b := paletteBackdrop(rk, a.screenPalette(ScreenAlbum), false)
				if f.growing() {
					plain := paletteBackdrop(rk, Palette{}, false)
					b.From, b.Mix = &plain, textmorph.Unit(f.q)
				}
				if a.hasHeroCoverShadow(ScreenAlbum, true) {
					b.Shadow = &a.growBackdropShadow
					b.ShadowRev = heroRev
					if f.moving {
						b.ShadowRev = heroRev*1315423911 ^ flyRev + 1
					}
					if b.ShadowRev == 0 {
						b.ShadowRev = 1
					}
				}
				b.Flat = a.FlatBackdrop
				return b
			})
			ui.Box().Key("content").Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0)).Children(func() {
				bar := c.TitleBar()
				a.titleBar(sideWidth, func() bool { return true }, tc)
				ui.Box().Style(
					style.Position(style.Absolute),
					style.Top(func() style.Length {
						if a.isStandaloneVideoScreen() {
							return style.Px(0)
						}
						return style.Px(max(52, bar.Get().Height))
					}),
					style.Left(0), style.Right(0), style.Bottom(0),
				).Children(func() {
					ui.Column().Key(screenLayer(ScreenAlbum)).Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0)).
						Children(func() { a.albumScreen(ui.Untrack(page)) })
				})
			})
		})
	})
}

// growUnder shows the content column under the growing page, el, blurred
// and dimmed as far as the page has come.
func (a *App) growUnder(el ui.Element) {
	a.ensureSignals()
	c := ui.Current()
	f := &a.fly
	el.Style(ui.LiveOpacity(func() float32 {
		_ = a.sig.fly.Get()
		_ = a.sig.revThemes.Get()
		_ = a.sig.revThemeDraft.Get()
		if !a.hasWallpaper(c) {
			return 1
		}
		if f.growing() {
			return 1 - textmorph.Smoothstep(0.08, 0.55, textmorph.Unit(f.q))
		}
		if f.grow && a.sig.screen.Get() == ScreenAlbum {
			return 0
		}
		return 1
	}))
	if runtime.GOOS != "js" {
		el.Blur(func() float64 {
			_ = a.sig.fly.Get()
			if !f.growing() {
				return 0
			}
			if t := textmorph.Unit(f.q); a.tune.Blur > 0 && t > 0 {
				return float64(a.tune.Blur * t)
			}
			return 0
		})
	}
}

// growDim dims the screen under the growing page.
func (a *App) growDim() {
	a.ensureSignals()
	c := ui.Current()
	f := &a.fly
	ui.Show(func() bool {
		_ = a.sig.fly.Get()
		_ = a.sig.revThemes.Get()
		_ = a.sig.revThemeDraft.Get()
		return f.growing() && !a.hasWallpaper(c)
	}, func() {
		ui.Box().Key("grow-dim").Style(
			style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
			style.Background(func() style.Color {
				_ = a.sig.fly.Get()
				return style.RGBA(0, 0, 0, a.tune.Dim*textmorph.Unit(f.q))
			}),
		).PassThrough(true)
	})
}

// growCover shows el, the page's cover, laid out at dst, flying from src as
// the page grows: on q from src's box to its own place on the page, which
// is where the frame before laid it out less how far the surface had
// carried it (ridePrev); this frame lays it out where the surface carries
// it now (ride). Like flyPage, it returns where the cover's picture shows,
// laid out there rather than moved and scaled: under the surface's rounded
// clip, a transformed picture would make MyGo mask that clip on the CPU in
// every frame (widgets.Cover's face).
// laidRide returns the surface offset produced by the most recent layout pass,
// matching the layout pass that produced coverEl.LayoutBounds() and overlay
// LayoutBounds() even when an unrelated reactive Sync fires between frames.
func (f *flight) laidRide() ui.Point {
	if f.surfEl.Valid() && f.main.W > 0 {
		sb := f.surfEl.LayoutBounds()
		if sb.W > 0 || sb.H > 0 {
			return ui.Point{X: sb.X - f.main.X, Y: sb.Y - f.main.Y}
		}
	}
	return f.ridePrev
}

func (f *flight) growCover(src flightSrc, dst ui.Rect, size float32) widgets.Placement {
	ridePrev := f.laidRide()
	at := ui.Rect{X: dst.X - ridePrev.X, Y: dst.Y - ridePrev.Y, W: dst.W, H: dst.H}
	f.cover = at
	t := f.lead()
	sc := textmorph.Lerp(src.Box.W, dst.W, t) / dst.W
	return widgets.Placement{
		X:      textmorph.Lerp(src.Box.X, at.X, t) - (at.X + f.ride.X),
		Y:      textmorph.Lerp(src.Box.Y, at.Y, t) - (at.Y + f.ride.Y),
		Scale:  sc,
		Radius: textmorph.Lerp(src.Size, size, t),
		Effect: f.clipCover(src.Box, t, sc),
	}
}
