package uikit

import (
	"runtime"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A segmented switch changes what a screen shows in one shared way across
// Desktop:
//   - Capsule stage switches (Home search subtabs & storefront regions,
//     Library kind & account tabs, Queue subtab <-> subtab switches) share
//     the blur-out / crisp-fade-in stage transition (bindSwitchStage +
//     stageSwitchMotion): the departing view fades out with progressive blur
//     (140 ms) and shifts -dir*14 DIPs while the incoming view waits 55 ms
//     and enters crisp (no blur) from +dir*14 DIPs over 180 ms so crisp
//     outgoing and incoming layers never overlap.
//   - Overview/All <-> single-group switches (Search Overview <-> group tabs,
//     Queue All <-> filter tabs) keep scoped shared-element glide
//     (searchSwitchOut, searchSwitchIn, switchGlide) following the same rule.
//   - Lightweight single-layer switches (Artist shelves) use switchSlide
//     (140 ms directional micro-slide).
//   - hero.go shares switchOut/switchIn for resting metadata swaps.
const (
	SwitchSlideDuration      = 140 * time.Millisecond
	SwitchSlideCaptureWindow = 340 * time.Millisecond
	StageSwitchCaptureWindow = 360 * time.Millisecond
	SwitchSlideOffset        = float32(14)
	switchSlideMinAlpha      = float32(0.30)
)

// SearchSwitchBlur is disabled on js/wasm where dynamic per-frame blur radii
// trigger WebGL2 offscreen FBO reallocations and synchronous GPU stalls.
var SearchSwitchBlur = func() float32 {
	if runtime.GOOS == "js" {
		return 0
	}
	return 6
}()

var (
	SwitchOut       = ui.Animation{Duration: 90 * time.Millisecond, Ease: ui.EaseOut}
	SwitchIn        = ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut, Delay: 55 * time.Millisecond}
	SearchSwitchOut = ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut}
	SearchSwitchIn  = ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut, Delay: 55 * time.Millisecond}
	searchSlideIn   = ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut, Delay: 55 * time.Millisecond}
	SwitchGlide     = ui.Animation{Spring: ui.SpringOptions{Duration: 300 * time.Millisecond, Bounce: 0.05}}

	// SearchExitBlur is the dissolved state for departing layers, headings,
	// and cards (fade out + progressive blur). Entering layers stay crisp
	// (Opacity(0) only, no blur) and start after a 55 ms delay once the
	// exiting layer is already blurred out.
	SearchExitBlur = style.Of(style.Opacity(0), style.Blur(SearchSwitchBlur))

	StageSwitchExitTransition = ui.Transition{
		Animation:    SearchSwitchOut,
		Opacity:      true,
		Pose:         true,
		ExitDuration: SearchSwitchOut.Duration,
		ExitEase:     SearchSwitchOut.Ease,
		ExitDelay:    -1,
	}
	StageSwitchEnterTransition = ui.Transition{
		Animation:    searchSlideIn,
		Opacity:      true,
		Pose:         true,
		ExitDuration: SearchSwitchOut.Duration,
		ExitEase:     SearchSwitchOut.Ease,
		ExitDelay:    -1,
	}

	// Non-self-blurring stage variants (for unbounded scrollable stages such
	// as Home search where inner viewport-bounded blocks blur via
	// stageBlurOutMotion to stay well under MyGo's 8192 px maxEffectLayer).
	StageExitOnlyAttr = style.Of(
		style.Exit(style.Opacity(0)),
		ui.Animate(&StageSwitchExitTransition),
	)
	StageEnterFadeAttr = style.Of(
		style.Enter(style.Opacity(0)),
		style.Exit(style.Opacity(0)),
		ui.Animate(&StageSwitchEnterTransition),
	)
	StageEnterLeftAttr = style.Of(
		style.Enter(style.Of(style.Opacity(0), style.X(-SwitchSlideOffset))),
		style.Exit(style.Opacity(0)),
		ui.Animate(&StageSwitchEnterTransition),
	)
	StageEnterRightAttr = style.Of(
		style.Enter(style.Of(style.Opacity(0), style.X(SwitchSlideOffset))),
		style.Exit(style.Opacity(0)),
		ui.Animate(&StageSwitchEnterTransition),
	)

	// Self-blurring stage variants (for viewport-bounded stages such as
	// Library's apple-stage whose child fills the viewport as one GPU layer).
	StageBlurExitOnlyAttr = style.Of(
		style.Exit(SearchExitBlur),
		ui.Animate(&StageSwitchExitTransition),
	)
	StageBlurEnterFadeAttr = style.Of(
		style.Enter(style.Opacity(0)),
		style.Exit(SearchExitBlur),
		ui.Animate(&StageSwitchEnterTransition),
	)
	StageBlurEnterLeftAttr = style.Of(
		style.Enter(style.Of(style.Opacity(0), style.X(-SwitchSlideOffset))),
		style.Exit(SearchExitBlur),
		ui.Animate(&StageSwitchEnterTransition),
	)
	StageBlurEnterRightAttr = style.Of(
		style.Enter(style.Of(style.Opacity(0), style.X(SwitchSlideOffset))),
		style.Exit(SearchExitBlur),
		ui.Animate(&StageSwitchEnterTransition),
	)

	// HitBlurOutAttr blurs a viewport-bounded block (well under
	// maxEffectLayer) as its parent unbounded stage slides and fades out.
	HitBlurOutTransition = ui.Transition{
		Animation: SearchSwitchOut,
		Opacity:   true,
	}
	HitBlurOutAttr = style.Of(
		style.Blur(SearchSwitchBlur),
		ui.Animate(&HitBlurOutTransition),
	)
)

type StageEnterMode int

const (
	StageEnterNone StageEnterMode = iota
	StageEnterFade
	StageEnterRight
	StageEnterLeft
)

func StageEnterForDir(dir int, fadeWhenZero bool) StageEnterMode {
	switch {
	case dir > 0:
		return StageEnterRight
	case dir < 0:
		return StageEnterLeft
	case fadeWhenZero:
		return StageEnterFade
	default:
		return StageEnterNone
	}
}

// SwitchSlide tracks an active single-layer directional micro-slide on a
// segmented switch's incoming view.
type SwitchSlide struct {
	at   time.Time
	dur  time.Duration
	dir  int // +1 entering from right (moved right), -1 entering from left
	Ctx  *ui.Context
	rev  *ui.Signal[uint64]
	loop *ui.FrameLoop
}

func (s *SwitchSlide) duration() time.Duration {
	if s.dur > 0 {
		return s.dur
	}
	return SwitchSlideDuration
}

// SwitchDir returns +1 when moving to a higher segment index, -1 for a lower
// index, and 0 when unchanged.
func SwitchDir(prev, next int) int {
	switch {
	case next > prev:
		return 1
	case next < prev:
		return -1
	default:
		return 0
	}
}

func (s *SwitchSlide) ensureSignal() {
	if s.rev == nil {
		s.rev = ui.NewSignal(uint64(0))
	}
}

// Bind attaches a single retained FrameLoop to the mounted view's owner so
// start() can be invoked safely from async Watch/Sync callbacks without
// calling ui.Current() or leaking frame loops across tab switches.
func (s *SwitchSlide) Bind(c *ui.Context) {
	s.ensureSignal()
	s.Ctx = c
	loop := ui.OnFrame(func(f ui.Frame) bool {
		if s.at.IsZero() || s.dir == 0 {
			return false
		}
		since := f.Now.Sub(s.at)
		s.rev.Set(s.rev.Peek() + 1)
		if since < 0 || since >= s.duration() {
			s.at = time.Time{}
			s.dir = 0
			return false
		}
		return true
	})
	if s.at.IsZero() || s.dir == 0 {
		loop.Stop()
	}
	prev := s.loop
	s.loop = loop
	ui.OnCleanup(func() {
		loop.Stop()
		if s.loop == loop {
			s.loop = prev
		}
		if s.Ctx == c {
			s.Ctx = nil
		}
	})
}

func (s *SwitchSlide) Start(pageMotion bool, dir int, dur time.Duration) {
	s.ensureSignal()
	c := s.Ctx
	if !pageMotion || c == nil || c.Preferences().ReduceMotion || dir == 0 {
		s.Reset()
		return
	}
	if dur <= 0 {
		dur = SwitchSlideDuration
	}
	s.at = c.Now()
	s.dur = dur
	s.dir = dir
	s.rev.Set(s.rev.Peek() + 1)
	if s.loop != nil {
		s.loop.Start()
	}
}

func (s *SwitchSlide) Reset() {
	s.at = time.Time{}
	s.dir = 0
	if s.loop != nil {
		s.loop.Stop()
	}
	if s.rev != nil {
		s.rev.Set(s.rev.Peek() + 1)
	}
}

// Eval reports whether the directional micro-slide is still active, returning
// the incoming container's opacity and horizontal translation in DIPs.
func (s *SwitchSlide) Eval(pageMotion bool) (active bool, alpha, offsetX float32) {
	s.ensureSignal()
	_ = s.rev.Get()
	if !pageMotion || s.at.IsZero() || s.dir == 0 {
		return false, 1, 0
	}
	c := s.Ctx
	if c == nil {
		c = ui.Current()
	}
	if c == nil || c.Preferences().ReduceMotion {
		return false, 1, 0
	}
	since := c.Now().Sub(s.at)
	dur := s.duration()
	if since < 0 || since >= dur {
		return false, 1, 0
	}
	p := float32(since) / float32(dur)
	inv := 1 - p
	e := 1 - inv*inv*inv*inv // ease-out quart
	alpha = switchSlideMinAlpha + (1-switchSlideMinAlpha)*e
	offsetX = float32(s.dir) * SwitchSlideOffset * (1 - e)
	return true, alpha, offsetX
}
