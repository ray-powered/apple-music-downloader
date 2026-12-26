package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
)

func (a *App) scaledAttr(base style.Attr, tr ui.Transition, prefix ...style.Attr) style.Attr {
	if a.tune.slow() == 1 {
		return base
	}
	scaled := a.tune.slowedTransition(tr)
	attrs := make([]style.Attr, 0, len(prefix)+1)
	attrs = append(attrs, prefix...)
	attrs = append(attrs, ui.Animate(&scaled))
	return style.Of(attrs...)
}

// bindSwitchStage wires the shared directional blur-out ChildExit onto stage
// when PageMotion is enabled. Pass blurSelf=true for viewport-bounded stages
// (e.g. Library) so the exiting view blurs as one GPU layer; pass
// blurSelf=false for unbounded scrollable stages (e.g. Search) whose inner
// viewport-visible blocks blur via stageBlurOutMotion.
func (a *App) bindSwitchStage(stage ui.Element, dirFn func() int, blurSelf bool) {
	if !a.PageMotion {
		return
	}
	stage.ChildExit(style.Dynamic(func() style.Attr {
		dir := 0
		if dirFn != nil {
			dir = dirFn()
		}
		switch {
		case blurSelf && dir != 0:
			return style.Of(style.Opacity(0), style.Blur(uikit.SearchSwitchBlur), style.X(-float32(dir)*switchSlideOffset))
		case blurSelf:
			return uikit.SearchExitBlur
		case dir != 0:
			return style.Of(style.Opacity(0), style.X(-float32(dir)*switchSlideOffset))
		default:
			return style.Opacity(0)
		}
	}))
}

// stageSwitchMotion returns the reactive Enter/Exit transition attribute for a
// child mounted inside a bindSwitchStage container, respecting the motion
// debugger's global speed scaler.
func (a *App) stageSwitchMotion(enter stageEnterMode, blurSelf bool) style.Attr {
	return style.Dynamic(func() style.Attr {
		_ = a.sig.revTune.Get()
		exitAttr := style.Exit(style.Opacity(0))
		if blurSelf {
			exitAttr = style.Exit(uikit.SearchExitBlur)
		}
		switch enter {
		case stageEnterRight:
			base := uikit.StageEnterRightAttr
			if blurSelf {
				base = uikit.StageBlurEnterRightAttr
			}
			return a.scaledAttr(base, uikit.StageSwitchEnterTransition,
				style.Enter(style.Of(style.Opacity(0), style.X(switchSlideOffset))),
				exitAttr,
			)
		case stageEnterLeft:
			base := uikit.StageEnterLeftAttr
			if blurSelf {
				base = uikit.StageBlurEnterLeftAttr
			}
			return a.scaledAttr(base, uikit.StageSwitchEnterTransition,
				style.Enter(style.Of(style.Opacity(0), style.X(-switchSlideOffset))),
				exitAttr,
			)
		case stageEnterFade:
			base := uikit.StageEnterFadeAttr
			if blurSelf {
				base = uikit.StageBlurEnterFadeAttr
			}
			return a.scaledAttr(base, uikit.StageSwitchEnterTransition,
				style.Enter(style.Opacity(0)),
				exitAttr,
			)
		default:
			base := uikit.StageExitOnlyAttr
			if blurSelf {
				base = uikit.StageBlurExitOnlyAttr
			}
			return a.scaledAttr(base, uikit.StageSwitchExitTransition, exitAttr)
		}
	})
}

func (a *App) hitBlurOutStyle() style.Attr {
	return a.scaledAttr(uikit.HitBlurOutAttr, uikit.HitBlurOutTransition, style.Blur(uikit.SearchSwitchBlur))
}

func (a *App) stageBlurOutMotion(stageExiting *ui.Signal[bool]) style.Attr {
	if !a.PageMotion || stageExiting == nil || uikit.SearchSwitchBlur <= 0 {
		return style.Attr{}
	}
	return style.Dynamic(func() style.Attr {
		_ = a.sig.revTune.Get()
		if stageExiting.Get() {
			return a.hitBlurOutStyle()
		}
		return style.Attr{}
	})
}

func (a *App) startSwitchSlide(s *switchSlide, dir int, label string) {
	if a.PageMotion && dir != 0 {
		a.beginMotionCapture(label, switchSlideCaptureWindow)
	}
	s.Start(a.PageMotion, dir, a.tune.scaleDuration(switchSlideDuration))
}
