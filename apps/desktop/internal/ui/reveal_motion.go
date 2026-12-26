package ui

import (
	"math"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/orderlist"
)

// In-flow banners, progress strips, and inline notices expand and collapse
// smoothly along their parent's main axis via MyGo's native Collapse track so
// sibling content beneath glides into place instead of snapping.
const (
	revealInDuration  = 240 * time.Millisecond
	revealOutDuration = 220 * time.Millisecond
)

var (
	// Standard ease (0.25, 0.1, 0.25, 1) avoids the aggressive first-frame jump of
	// steep ease-out curves while settling softly without overshoot.
	revealEase = ui.CubicBezier(0.25, 0.1, 0.25, 1)
	revealGone = style.Of(style.Opacity(0), style.Collapse(true))

	revealPhases     = style.Of(style.Enter(revealGone), style.Exit(revealGone))
	revealTransition = inlineTransition(revealEase)
	// Several dependent controls can open together. Keep enough velocity at
	// the end for the rows below to settle without a pause on the last pixel.
	settingsRevealEase       = ui.CubicBezier(0.25, 0.1, 0.55, 0.92)
	settingsRevealTransition = inlineTransition(settingsRevealEase)
	drawerHeightAnim         = ui.Animation{Duration: revealOutDuration, Ease: revealEase}
	drawerFadeAnim           = ui.Animation{Duration: revealOutDuration, Ease: revealEase}

	fadeEnter = style.Enter(style.Opacity(0))
	fadeExit  = style.Exit(style.Opacity(0))
	fadeBoth  = style.Of(fadeEnter, fadeExit)

	playerTitleTransition = ui.Transition{
		Animation:    ui.Animation{Duration: 180 * time.Millisecond, Ease: revealEase},
		Opacity:      true,
		ExitDuration: 120 * time.Millisecond,
		ExitEase:     ui.EaseOut,
	}
)

func inlineTransition(ease ui.Easing) ui.Transition {
	return ui.Transition{
		Animation:    ui.Animation{Duration: revealInDuration, Ease: ease},
		Opacity:      true,
		ExitDuration: revealOutDuration,
		ExitEase:     ease,
	}
}

func (a *App) settingsReveal() style.Attr {
	return a.presenceMotion(revealPhases, &settingsRevealTransition)
}

// revealMotion returns style attributes that smoothly expand and collapse an
// in-flow banner along its parent's main axis while fading opacity in sync so
// borders and backgrounds retire with the layout space. Under ReduceMotion or
// PageMotion=false (unit tests), changes apply immediately with zero ghosts.
func (a *App) revealMotion() style.Attr {
	return a.presenceMotion(revealPhases, &revealTransition)
}

// fadePresence returns style attributes that softly fade an auxiliary label
// or status hint in and out without shifting surrounding layout.
func (a *App) fadePresence() style.Attr {
	return a.fadeMotion(fadeBoth)
}

// playerTitleFade fades the window-level title-bar mini player cleanly in
// place as the sidebar opens or closes: exiting briskly before the sidebar
// finishes sliding in and entering smoothly once it closes.
func (a *App) playerTitleFade() style.Attr {
	return a.presenceMotion(fadeBoth, &playerTitleTransition)
}

func (a *App) fadeMotion(phases style.Attr) style.Attr {
	return a.presenceMotion(phases, &revealTransition)
}

func (a *App) presenceMotion(phases style.Attr, tr *ui.Transition) style.Attr {
	if !a.PageMotion {
		return style.Attr{}
	}
	c := ui.Current()
	base := style.Of(phases, ui.Animate(tr))
	return style.Dynamic(func() style.Attr {
		_ = a.sig.revTune.Get()
		if c.Preferences().ReduceMotion {
			return style.Attr{}
		}
		return a.scaledAttr(base, *tr, phases)
	})
}

// revealDrawer renders an in-flow clipped drawer whose height follows its
// measured natural content along a bounded curve snapped to physical pixels.
// Opening measures natural content height before expanding instead of guessing
// a fallback height; internal height changes animate smoothly; ReduceMotion
// and PageMotion=false settle immediately without leaving stale state.
func (a *App) revealDrawer(key string, isOpen func() bool, heightCfg, fadeCfg ui.Animation, innerStyle style.Attr, body func(openProg func() float32)) {
	c := ui.Current()
	motionOn := func() bool {
		return a.PageMotion && !c.Preferences().ReduceMotion
	}
	initOpen := ui.Untrack(isOpen)
	initProg := float32(0)
	if initOpen {
		initProg = 1
	}
	openProg := ui.NewAnimated(initProg, fadeCfg)
	heightAnim := ui.NewAnimated(0, heightCfg)
	startedOpen := initOpen

	type drawerWatch struct{ open, motion bool }
	last := drawerWatch{open: initOpen, motion: ui.Untrack(motionOn)}
	ui.Watch(func() drawerWatch {
		return drawerWatch{open: isOpen(), motion: motionOn()}
	}, func(next, _ drawerWatch) {
		prev := last
		last = next
		if next == prev {
			return
		}
		if !next.motion {
			startedOpen = false
			if next.open {
				openProg.Jump(1)
			} else {
				openProg.Jump(0)
				heightAnim.Jump(0)
			}
			return
		}
		if next.open == prev.open {
			return
		}
		startedOpen = false
		if next.open {
			openProg.Animate(1, a.tune.slowed(fadeCfg))
			return
		}
		openProg.Animate(0, a.tune.slowed(fadeCfg))
		heightAnim.Animate(0, a.tune.slowed(heightCfg))
	})

	closing := func() bool { return !isOpen() }
	ui.Show(func() bool {
		if !motionOn() {
			return isOpen()
		}
		return isOpen() || heightAnim.Get() > 0.001 || openProg.Get() > 0.005
	}, func() {
		var innerSize ui.Reader[ui.Size]
		clip := ui.Column().Key(key).
			Disabled(closing).
			DimDisabled(false).
			AccessHidden(closing).
			Style(
				style.Overflow(style.Clip),
				style.Width(style.Fill),
				style.Height(func() style.Length {
					open := isOpen()
					h := heightAnim.Get()
					if !motionOn() || (startedOpen && h == 0) {
						if open {
							return style.Auto
						}
						return style.Px(0)
					}
					return style.Px(orderlist.SnapAnimatedHeight(c, max(0, h), heightAnim.Target()))
				}),
			)
		clip.Children(func() {
			inner := ui.Column().Style(style.Width(style.Fill), style.NoShrink(true), innerStyle)
			innerSize = inner.Size()

			ui.Effect(func() {
				_ = a.sig.revTune.Get()
				open := isOpen()
				h := innerSize.Get().Height
				if !open || h <= 0 {
					return
				}
				if !motionOn() || (startedOpen && heightAnim.Peek() == 0) {
					startedOpen = false
					heightAnim.Jump(h)
					return
				}
				if math.Abs(float64(heightAnim.Target()-h)) > 0.5 {
					heightAnim.Animate(h, a.tune.slowed(heightCfg))
				}
			})

			inner.Children(func() {
				body(func() float32 {
					if !motionOn() {
						if isOpen() {
							return 1
						}
						return 0
					}
					return openProg.Get()
				})
			})
		})
	})
}

// snapAnimatedOffset aligns a signed translation offset to whole physical
// pixels so gliding sibling rows advance in pixel lockstep without sub-pixel
// shimmer or tail-pause 1px snaps.
func snapAnimatedOffset(c *ui.Context, current float32) float32 {
	if current == 0 {
		return 0
	}
	px := float32(1)
	if c != nil {
		if s := c.Scale().Get() * c.Zoom(); s > 0 {
			px = s
		}
	}
	return float32(math.Round(float64(current*px))) / px
}
