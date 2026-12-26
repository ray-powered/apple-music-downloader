package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/textmorph"
)

// registerSource records a mounted source element on a.fly.sources so
// stepFlight evaluates its bounds each frame, attaches its reactive
// visibility binding, and removes it when its component unmounts.
func (a *App) registerSource(reg *flightSourceReg) bool {
	a.ensureSignals()
	f := &a.fly
	reg.screen, reg.hasScreen = f.mountScreen, f.hasMountScreen
	f.sources = append(f.sources, reg)
	ui.OnCleanup(func() {
		for i, x := range f.sources {
			if x == reg {
				f.sources = append(f.sources[:i], f.sources[i+1:]...)
				break
			}
		}
	})
	if reg.part == partArtist && reg.el.Valid() {
		reg.trunc = reg.el.Truncated()
	}
	if reg.hide {
		reg.el.Style(s.Invisible(func() bool {
			_ = a.sig.fly.Get()
			return reg.hidden
		}))
	}
	return a.evalSourceReg(reg)
}

// evalSourceReg updates f.src[reg.part] if reg is the best mounted source for
// the active flight.
func (a *App) evalSourceReg(reg *flightSourceReg) bool {
	f := &a.fly
	if !f.onScreenLayer(reg.hasScreen, reg.screen, a.activeUnderScreen()) {
		return false
	}
	if !reg.el.Valid() || reg.from == "" || reg.from != f.from {
		return false
	}
	if reg.part == partCover && !f.moving && f.q == 0 && f.pick.W <= 0 && a.Screen == ScreenAlbum {
		// The frame of the click: the tile clicked names the page as it
		// builds, and its cover is the first of that name built after.
		f.pick = reg.el.Bounds()
	}
	if !f.moving || f.still {
		return false
	}
	box := reg.el.Bounds()
	if box.W <= 0 || box.H <= 0 {
		return false
	}
	if cur := f.src[reg.part]; cur.Ok && !f.sourceNearer(reg.part, box, cur.Box) {
		return false
	}
	text := reg.text
	if reg.textFn != nil {
		text = ui.Untrack(reg.textFn)
	}
	color := reg.color
	if reg.colorFn != nil {
		color = ui.Untrack(reg.colorFn)
	}
	hi := reg.hi
	if reg.hiFn != nil {
		hi = ui.Untrack(reg.hiFn)
	}
	tone := reg.tone
	if reg.toneFn != nil {
		tone = ui.Untrack(reg.toneFn)
	}
	dim := reg.dim
	if reg.dimFn != nil {
		dim = ui.Untrack(reg.dimFn)
	}
	shadow := reg.shadow
	if reg.shadowFn != nil {
		shadow = ui.Untrack(reg.shadowFn)
	}
	hasVideo := false
	if reg.hasVideoFn != nil {
		hasVideo = ui.Untrack(reg.hasVideoFn)
	}
	size := reg.size
	ink := float32(0)
	if reg.hasSpan && box.W > 0 {
		sp := reg.span
		if reg.spanFn != nil {
			sp = ui.Untrack(reg.spanFn)
			text = sp.Text
			size = textmorph.SpanSize(sp)
		}
		ink = ui.ShapeRichText([]ui.Span{sp}, s.Attr{}, box.W).Width
	}
	var truncated, truncKnown bool
	if reg.trunc != nil {
		truncated = reg.trunc.Peek()
		truncKnown = true
	}
	f.src[reg.part] = flightSrc{
		Box:        box,
		Text:       text,
		Size:       size,
		MaxLines:   reg.maxLines,
		Color:      color,
		Ink:        ink,
		Build:      reg.build,
		Hi:         hi,
		Ok:         true,
		Truncated:  truncated,
		TruncKnown: truncKnown,
		Tone:       tone,
		Dim:        dim,
		Shadow:     shadow,
		Border:     reg.border,
		HasVideo:   hasVideo,
	}
	return true
}

// sourceNearer reports whether box, an element going by the name the page
// flies from, is a better source for part than cur, one before it: nearer
// where the source was in the frame before, or, in a flight's first frame
// or one after a screen built anew, whose elements had no place yet, nearer
// the cover clicked (pick); with neither, shown where cur is not, as a tile
// on the screen is against one of the same album scrolled out of it.
func (f *flight) sourceNearer(part flightPart, box, cur ui.Rect) bool {
	was := f.srcWas[part].Box
	if !f.srcWas[part].Ok || was.W <= 0 {
		was = ui.Rect{}
		if part == partCover {
			was = f.pick
		}
	}
	if was.W > 0 {
		return centerDist(box, was) < centerDist(cur, was)
	}
	return f.onScreen(box) && !f.onScreen(cur)
}

// onScreen reports whether some of box shows: in the main column, and not
// cut off whole by the list that holds it (flightClip).
func (f *flight) onScreen(box ui.Rect) bool {
	m := f.main
	if box.X+box.W <= m.X || box.X >= m.X+m.W || box.Y+box.H <= m.Y || box.Y >= m.Y+m.H {
		return false
	}
	top, bottom := f.flightClip(box)
	return top+bottom < box.H
}

func centerDist(a, b ui.Rect) float32 {
	dx, dy := a.X+a.W/2-(b.X+b.W/2), a.Y+a.H/2-(b.Y+b.H/2)
	return dx*dx + dy*dy
}

// fliesFrom reports whether the album page is flying from or back to the
// element from in this frame, whose parts then mark themselves.
func (a *App) fliesFrom(from string) bool {
	f := &a.fly
	return f.moving && !f.still && from != "" && from == f.from
}

// flySourceBadge marks el, a badge on the cover of the element from, as
// part, which build builds again: a copy of it rides the flying cover's
// corner, fading out as the cover leaves and in as it lands, while el
// hides (flightCopies). Only a badge on the cover the page flies from is
// one (flySource): another element of the same name keeps its own.
func (a *App) flySourceBadge(el ui.Element, from string, part flightPart, build func() ui.Element) {
	a.ensureSignals()
	f := &a.fly
	reg := &flightBadgeReg{el: el, screen: f.mountScreen, hasScreen: f.hasMountScreen, from: from, part: part, build: build}
	f.badges = append(f.badges, reg)
	ui.OnCleanup(func() {
		for i, x := range f.badges {
			if x == reg {
				f.badges = append(f.badges[:i], f.badges[i+1:]...)
				break
			}
		}
	})
	el.Style(s.Invisible(func() bool {
		_ = a.sig.fly.Get()
		return reg.hidden
	}))
	a.evalBadgeReg(reg)
}

func (a *App) evalBadgeReg(reg *flightBadgeReg) {
	if !a.fly.onScreenLayer(reg.hasScreen, reg.screen, a.activeUnderScreen()) {
		return
	}
	if !a.fliesFrom(reg.from) || !reg.el.Valid() {
		return
	}
	f := &a.fly
	cover := f.src[partCover]
	if !cover.Ok {
		cover = f.srcWas[partCover]
	}
	b := reg.el.Bounds()
	if b.W <= 0 || b.H <= 0 {
		return
	}
	if cx, cy := b.X+b.W/2, b.Y+b.H/2; cover.Ok && (cx < cover.Box.X || cx > cover.Box.X+cover.Box.W || cy < cover.Box.Y || cy > cover.Box.Y+cover.Box.H) {
		return
	}
	f.src[reg.part] = flightSrc{Box: b, Build: reg.build, Ok: true}
}

// flySourceCover marks el, the cover of the element from with corners of
// radius, as flySource does, with its tone, dim, hero shadow and optional
// light-mode hairline border (widgets.Cover's Color, Dim, Shadow and Border):
// the page's cover leaves and lands with them (flyCover), not with its own.
func (a *App) flySourceCover(el ui.Element, from string, radius, tone, dim, shadow float32, border s.Color) {
	a.registerSource(&flightSourceReg{
		el:     el,
		from:   from,
		part:   partCover,
		size:   radius,
		hide:   true,
		tone:   tone,
		dim:    dim,
		shadow: shadow,
		border: border,
	})
}

// lightCoverBorder returns the subtle 1 DIP hairline outline for covers on
// light surfaces, resolving to transparent in dark mode at paint time.
func lightCoverBorder() s.Color {
	return adaptiveInk.CoverBorder
}

// flySourceCoverFn is flySourceCover whose tone, dim, shadow and motion-video
// state are read live on each flight frame (for heroes, retained rows and
// lifted wall covers).
func (a *App) flySourceCoverFn(el ui.Element, from string, radius float32, toneFn, dimFn, shadowFn func() float32, hasVideoFn func() bool) {
	a.registerSource(&flightSourceReg{
		el:         el,
		from:       from,
		part:       partCover,
		size:       radius,
		hide:       true,
		tone:       1,
		toneFn:     toneFn,
		dimFn:      dimFn,
		shadowFn:   shadowFn,
		hasVideoFn: hasVideoFn,
	})
}

// flySourceLabelFn is flySourceLabel whose text and color are read live on each
// flight frame.
func (a *App) flySourceLabelFn(el ui.Element, from string, part flightPart, textFn func() string, colorFn func() s.Color) {
	a.registerSource(&flightSourceReg{
		el:      el,
		from:    from,
		part:    part,
		textFn:  textFn,
		colorFn: colorFn,
		hide:    true,
		tone:    1,
	})
}

// flySourceTextFn is flySourceText whose span and color are read live on each
// flight frame.
func (a *App) flySourceTextFn(build func() ui.Element, spanFn func() ui.Span, from string, part flightPart, colorFn func() s.Color, maxLines int) ui.Element {
	el := build()
	a.registerSource(&flightSourceReg{
		el:       el,
		from:     from,
		part:     part,
		spanFn:   spanFn,
		maxLines: maxLines,
		colorFn:  colorFn,
		build:    build,
		hasSpan:  true,
		hide:     true,
		tone:     1,
	})
	return el
}

// flySourceTagFn is flySourceTag whose text, hi flag, and color are read live on
// each flight frame.
func (a *App) flySourceTagFn(el ui.Element, from string, textFn func() string, hiFn func() bool, fgFn func() s.Color) {
	a.registerSource(&flightSourceReg{
		el:      el,
		from:    from,
		part:    partTag,
		textFn:  textFn,
		hiFn:    hiFn,
		colorFn: fgFn,
		hide:    true,
		tone:    1,
	})
}

// flySourcePillFn registers a shared trailing status pill (partALAC or
// partFallback) on the queue hero so it can glide smoothly to its counterpart
// on the album page.
func (a *App) flySourcePillFn(el ui.Element, from string, part flightPart, textFn func() string, warnFn func() bool, fgFn func() s.Color) {
	a.registerSource(&flightSourceReg{
		el:      el,
		from:    from,
		part:    part,
		textFn:  textFn,
		hiFn:    warnFn,
		colorFn: fgFn,
		hide:    true,
		tone:    1,
	})
}

// flySourceCoverShown is flySourceCover for a cover that stays in view
// beside the page, the sidebar card's: the page's cover leaves it and lands
// on it, and it shows all the while.
func (a *App) flySourceCoverShown(el ui.Element, from string, radius float32) {
	a.registerSource(&flightSourceReg{
		el:   el,
		from: from,
		part: partCover,
		size: radius,
		hide: false,
		tone: 1,
	})
}

// flySourceCard marks el, a whole card of the element from with corners of
// radius, as what the page grows out of (flight.card), when it opens from
// from.
func (a *App) flySourceCard(el ui.Element, from string, radius float32) {
	f := &a.fly
	reg := &flightCardReg{el: el, screen: f.mountScreen, hasScreen: f.hasMountScreen, from: from, radius: radius}
	f.cards = append(f.cards, reg)
	ui.OnCleanup(func() {
		for i, x := range f.cards {
			if x == reg {
				f.cards = append(f.cards[:i], f.cards[i+1:]...)
				break
			}
		}
	})
	if f.onScreenLayer(reg.hasScreen, reg.screen, a.activeUnderScreen()) && f.moving && !f.still && from != "" && from == f.from && el.Valid() {
		if box := el.Bounds(); box.W > 0 && box.H > 0 {
			f.card = flightSrc{Box: box, Size: radius, Ok: true}
		}
	}
}
