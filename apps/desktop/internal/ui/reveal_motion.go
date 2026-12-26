package ui

import (
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
)

func (a *App) settingsReveal() style.Attr {
	return a.presenceMotion(uikit.RevealPhases, &uikit.SettingsRevealTransition)
}

// revealMotion returns style attributes that smoothly expand and collapse an
// in-flow banner along its parent's main axis while fading opacity in sync so
// borders and backgrounds retire with the layout space. Under ReduceMotion or
// PageMotion=false (unit tests), changes apply immediately with zero ghosts.
func (a *App) revealMotion() style.Attr {
	return a.presenceMotion(uikit.RevealPhases, &uikit.RevealTransition)
}

// fadePresence returns style attributes that softly fade an auxiliary label
// or status hint in and out without shifting surrounding layout.
func (a *App) fadePresence() style.Attr {
	return a.fadeMotion(uikit.FadeBoth)
}

// playerTitleFade fades the window-level title-bar mini player cleanly in
// place as the sidebar opens or closes: exiting briskly before the sidebar
// finishes sliding in and entering smoothly once it closes.
func (a *App) playerTitleFade() style.Attr {
	return a.presenceMotion(uikit.FadeBoth, &uikit.PlayerTitleTransition)
}

func (a *App) fadeMotion(phases style.Attr) style.Attr {
	return a.presenceMotion(phases, &uikit.RevealTransition)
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
					return style.Px(uikit.SnapAnimatedHeight(c, max(0, h), heightAnim.Target()))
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
