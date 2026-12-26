package uikit

import (
	"math"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// In-flow banners, progress strips, and inline notices expand and collapse
// smoothly along their parent's main axis via MyGo's native Collapse track so
// sibling content beneath glides into place instead of snapping.
const (
	RevealInDuration  = 240 * time.Millisecond
	RevealOutDuration = 220 * time.Millisecond
)

var (
	// Standard ease (0.25, 0.1, 0.25, 1) avoids the aggressive first-frame jump of
	// steep ease-out curves while settling softly without overshoot.
	RevealEase = ui.CubicBezier(0.25, 0.1, 0.25, 1)
	revealGone = style.Of(style.Opacity(0), style.Collapse(true))

	RevealPhases     = style.Of(style.Enter(revealGone), style.Exit(revealGone))
	RevealTransition = InlineTransition(RevealEase)
	// Several dependent controls can open together. Keep enough velocity at
	// the end for the rows below to settle without a pause on the last pixel.
	SettingsRevealEase       = ui.CubicBezier(0.25, 0.1, 0.55, 0.92)
	SettingsRevealTransition = InlineTransition(SettingsRevealEase)
	DrawerHeightAnim         = ui.Animation{Duration: RevealOutDuration, Ease: RevealEase}
	DrawerFadeAnim           = ui.Animation{Duration: RevealOutDuration, Ease: RevealEase}

	FadeEnter = style.Enter(style.Opacity(0))
	FadeExit  = style.Exit(style.Opacity(0))
	FadeBoth  = style.Of(FadeEnter, FadeExit)

	PlayerTitleTransition = ui.Transition{
		Animation:    ui.Animation{Duration: 180 * time.Millisecond, Ease: RevealEase},
		Opacity:      true,
		ExitDuration: 120 * time.Millisecond,
		ExitEase:     ui.EaseOut,
	}
)

func InlineTransition(ease ui.Easing) ui.Transition {
	return ui.Transition{
		Animation:    ui.Animation{Duration: RevealInDuration, Ease: ease},
		Opacity:      true,
		ExitDuration: RevealOutDuration,
		ExitEase:     ease,
	}
}

// SnapAnimatedOffset aligns a signed translation offset to whole physical
// pixels so gliding sibling rows advance in pixel lockstep without sub-pixel
// shimmer or tail-pause 1px snaps.
func SnapAnimatedOffset(c *ui.Context, current float32) float32 {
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
