package player

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	spatialui "amdl/apps/desktop/internal/ui/spatial"
	"amdl/apps/desktop/internal/ui/textmorph"
	"amdl/apps/desktop/internal/widgets"
)

// A four-by-four reduction gives the light the colors of the actual cover,
// without reading GPU pixels back, decoding the artwork twice, or revealing
// any text on the jacket. Warp the coordinates gently as in the welcome view.
// Keep the light within a narrow range under the white transport and lyrics.
var albumLight = widgets.MustCompileBackdrop(`package main

var Time float
var Blend float
var Old vec4
var New vec4
var View vec2
var Shadow vec4 // offset center, half width, strength

// The cover's soft box shadow, integrated along both axes before rounding
// the light to the display's color levels. The opposite edge is at least
// five standard deviations away. Use MyGo's approximation of erf (A&S 7.1.27).
func coverLight(p vec2) float {
    sigma := Shadow.z * Shadow.w / 3
    d := abs(p-Shadow.xy) - vec2(Shadow.z)
    if sigma <= 0 || max(d.x,d.y) > 4*sigma {
        return 1
    }
    x := d * (0.70710678 / sigma)
    a := abs(x)
    q := 1.0 + (0.278393 + (0.230389 + 0.078108*a*a)*a)*a
    q *= q
    edge := 0.5 - 0.5*sign(x)*(1.0-1.0/(q*q))
    return 1.0 - 0.45*Shadow.w*edge.x*edge.y
}

func Fragment(dst vec4, pos vec2) vec4 {
    uv := pos / rectSize()
    t := Time * 0.21
    flow := vec2(0.19*sin(uv.y*4.1+t) + 0.11*cos(uv.x*2.1-0.57*t),
                 0.18*cos(uv.x*3.4-0.79*t) + 0.13*sin(uv.y*3.1+0.61*t))
    v := vec2(0.5) + 3.0*clamp(0.1 + uv*0.8 + flow,vec2(0.0),vec2(1.0))
    f := fract(v-0.5)
    v += f*f*(3.0-2.0*f) - f
    art := mix(image0Sample(v).rgb, image1Sample(v).rgb, Blend)
    seed := mix(Old.rgb, New.rgb, Blend)
    c := mix(seed,art,0.65)
    y := dot(c,vec3(0.26,0.61,0.13))
    // Preserve the hue of deep artwork, including the blue in dark jackets.
    c = max(vec3(0.0), c + (c - vec3(y))*0.55)
    light := 0.252 + 0.117*y + 0.048*sin(uv.y*5.2 + flow.x*3.0 + 0.7*t)
    light += 0.042*cos(uv.x*6.6 - uv.y*2.5 + 0.64*t)
    shade := c / (y + 0.064)
    rgb := mix(vec3(0.85,0.95,1.13),shade,0.75) * light
    rgb = rgb / max(1.0, dot(rgb, vec3(0.26,0.61,0.13)) / 0.41)
    // Limit saturated artwork to the display gamut before applying the shadow.
    rgb = min(rgb, vec3(1)) * coverLight(uv * View)
    return finishBackdrop(vec4(rgb, 1), dst.xy)
}
`)

type albumSample struct {
	image ui.ImageSource
	color s.Color
}

// At this point the backdrop covers the whole page with opaque pixels.
// Keep the same threshold on the return trip and during reversals.
const deckOpaqueAt = .72

const (
	playerBackdropGPUFPS float32 = 30
	playerBackdropCPUFPS float32 = 20
)

func PlayerBackdropFPS(accelerated bool) float32 {
	if accelerated {
		return playerBackdropGPUFPS
	}
	return playerBackdropCPUFPS
}

func (a View) PlayerBackdrop(layer ui.Element, travel *ui.Animated, split, coverShadow func() float32, artwork func() ui.Rect) {
	c, p := ui.Current(), a.Player()
	hidden := c.WindowHidden()
	var last time.Time
	var phase float32
	prev, cur := ui.NewCanvas(4, 4), ui.NewCanvas(4, 4)
	field := ui.NewCanvas(96, 64)
	var from, to albumSample
	blend := ui.NewAnimated(1, ui.Animation{Duration: 550 * time.Millisecond, Ease: ui.EaseInOut})
	v := albumLight.NewValues()
	oldColor, newColor := albumLight.Uniform("Old"), albumLight.Uniform("New")
	clock, mix := albumLight.Uniform("Time"), albumLight.Uniform("Blend")
	view, shadow := albumLight.Uniform("View"), albumLight.Uniform("Shadow")
	dirty, moving := true, false
	layer.PassThrough(true).Style(
		s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
		s.Opacity(func() float32 { return textmorph.Unit(travel.Get() / deckOpaqueAt) }),
	).Draw(func(paint *ui.Painter, r ui.Rect) {
		if dirty {
			dirty = false
			cur.Draw(paint, func(q *ui.Painter) {
				box := ui.Rect{W: 4, H: 4}
				q.Fill(box, to.color, 0)
				if to.image != nil {
					q.Image(to.image, box, ui.Cover)
				}
			})
		}
		gpu := paint.Accelerated()
		if moving && !paint.ReduceMotion() {
			now := paint.Now()
			if dt := now.Sub(last); dt > 0 && dt < 250*time.Millisecond {
				phase += float32(dt.Seconds())
			}
			last = now
			paint.AnimationFrameRate(PlayerBackdropFPS(gpu))
		}
		v.Color(oldColor, from.color).Color(newColor, to.color).Float(clock, phase).Float(mix, blend.Peek())
		p.Light = spatialui.PlayerLightSnap{
			Prev:     prev,
			Cur:      cur,
			OldColor: from.color,
			NewColor: to.color,
			Phase:    phase,
			Blend:    blend.Peek(),
			View:     r,
			Moving:   moving,
			Ready:    true,
		}
		// Match Cover.Shadow's vertical offset, blur (2 sigma) and opacity.
		// Fade the shadow out completely when the cover layer is hidden (e.g.
		// inside the full-stage Spatial view) so play/pause scale changes never
		// cast a moving ghost shadow behind the 3D dome.
		box := artwork()
		strength := .6 * textmorph.Unit(travel.Peek()) * textmorph.Unit(coverShadow())
		center := box.Center()
		v.Vec2(view, r.W, r.H).Vec4(shadow, center.X-r.X, center.Y-r.Y+box.W*strength/8, box.W/2, strength)
		opts := shader.Options{Values: v, Images: [4]*ui.Bitmap{prev.Bitmap(), cur.Bitmap()}}
		if gpu {
			albumLight.Draw(paint, r, opts)
			return
		}
		// Bound the CPU interpreter's work. Keep the last, subtle falloff
		// at native resolution so the scaled colors still blend smoothly.
		field.Draw(paint, func(q *ui.Painter) {
			albumLight.Draw(q, ui.Rect{W: 96, H: 64}, opts)
		})
		paint.Image(field.Bitmap(), r, ui.FillBox)
		paint.FillRadialGradient(r, ui.RadialGradient{
			Center: ui.Point{X: .36, Y: .38}, Radius: r.W * .76,
			Stops: []ui.GradientStop{{At: 0, Color: s.Hex("#f0f5ff0c")}, {At: 1, Color: s.Hex("#15162a0e")}},
		}, 0)
	})
	ui.DynamicOn(func() string { return p.Current().Cover }, func(url string) {
		// Share the mini player's existing small thumbnail.
		img, release := a.HoldArt(url, 76)
		if release != nil {
			ui.OnCleanup(release)
		}
		ui.Effect(func() {
			next := albumSample{color: s.Hex("#33405a")}
			if bg, err := s.ParseHex(p.Current().Background); err == nil && bg.A == 255 {
				next.color = bg
			}
			if img != nil {
				next.image = img.Get()
			}
			if to == next {
				return
			}
			if to.color.A > 0 && !dirty {
				from = to
				prev, cur = cur, prev
				blend.Jump(0)
				blend.Set(1)
			} else if to.color.A == 0 {
				from = next
			}
			to = next
			dirty = true
			layer.Repaint()
		})
	})
	ui.Effect(func() {
		_ = blend.Get()
		// A paused player can still move its cover or switch panes.
		_ = split()
		_ = coverShadow()
		_ = artwork()
		layer.Repaint()
	})
	ui.Effect(func() {
		// Spatial keeps the album colors behind its transparent canvas but needs no drift.
		moving = p.Playing() && !hidden.Get() && !a.NoMotion() && (p.Pane.Get() != SpatialPane || coverShadow() > 0)
		last = time.Time{}
		layer.Repaint()
	})
}
