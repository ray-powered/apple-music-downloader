package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"amdl/apps/desktop/internal/ui/textmorph"
	"amdl/apps/desktop/internal/widgets"
)

// coverClip hides what an element draws above Top DIPs from its top, and
// below Bottom DIPs from its bottom: the page's cover, flying to or from a
// tile the screen under it clips at the top or bottom of its list, is cut
// the way that tile is (flightClip) rather than flying over the bar above
// the list and vanishing as the tile takes over.
var coverClip = widgets.MustPrepareShader(`package main

var Top float
var Bottom float

func ColorEffect(pos vec2, color vec4) vec4 {
	if pos.y < Top || pos.y > rectSize().y-Bottom {
		return vec4(0)
	}
	return color
}
`)

var (
	coverClipTop    = coverClip.Uniform("Top")
	coverClipBottom = coverClip.Uniform("Bottom")
)

// coverClipMargin is how far beyond its box the clipped cover still draws,
// room for its shadow, which the effect would else cut to the box.
const coverClipMargin = 100

// flightClip is how much of box, the match of the page's cover on the
// screen under it, that screen's scroll containers cut off at the top and
// at the bottom, in DIPs: those of the smallest container (as the frame
// before laid them out) that intersects box. Using intersection rather than
// box's center ensures tiles scrolled more than halfway past a scroll
// viewport's top or bottom edge stay clipped instead of popping unclipped
// over the bar above the list.
func (f *flight) flightClip(box ui.Rect) (top, bottom float32) {
	var view ui.Rect
	views := f.views
	if len(views) == 0 {
		views = f.viewsPrev
	}
	for _, r := range views {
		if r.W <= 0 || r.H <= 0 ||
			box.X+box.W <= r.X || box.X >= r.X+r.W ||
			box.Y+box.H <= r.Y || box.Y >= r.Y+r.H {
			continue
		}
		if view.W == 0 || r.W*r.H < view.W*view.H {
			view = r
		}
	}
	if view.W == 0 {
		return 0, 0
	}
	return max(0, view.Y-box.Y), max(0, box.Y+box.H-(view.Y+view.H))
}

// clipCover is the effect that cuts the page's cover's picture as the
// match it flies to or from is cut (flightClip), by how far it is from it:
// all of it at the match, none at its own place; nil when it cuts nothing.
func (f *flight) clipCover(src ui.Rect, t, scale float32) ui.ElementEffect {
	if scale <= 0 || t >= .98 {
		return nil
	}
	top, bottom := f.flightClip(src)
	if top == 0 && bottom == 0 {
		return nil
	}
	// The effect runs before the picture's scale. A cut at y=0 would
	// still hide the entire shadow above the artwork. Move the cut past
	// the shadow while the picture is still moving, on both journeys.
	cut := func(inset float32) float32 {
		if inset <= 0 {
			return -coverClipMargin
		}
		return textmorph.Lerp(inset*(1-t)/scale, -coverClipMargin, textmorph.Smoothstep(.6, .98, t))
	}
	top, bottom = cut(top), cut(bottom)
	v := coverClip.NewValues().Float(coverClipTop, top).Float(coverClipBottom, bottom)
	return coverClip.Effect(shader.Options{Values: v, MaxSampleOffset: ui.Point{X: coverClipMargin, Y: coverClipMargin}})
}
