package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	playerui "amdl/apps/desktop/internal/ui/player"
)

func TestPlayerBackdropFollowsPlayback(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	if got := playerui.PlayerBackdropFPS(true); got != 30 {
		t.Fatalf("playerBackdropFPS(gpu) = %v, want 30", got)
	}
	if got := playerui.PlayerBackdropFPS(false); got <= 0 || got > 30 {
		t.Fatalf("playerBackdropFPS(cpu) = %v, want capped in (0, 30]", got)
	}

	a, _ := newTestApp(remoteSettings())
	p := NewPlayback()
	a.Player = p
	p.PlayingSignal.Set(true)
	tt := ui.NewTester(func() {
		a.playerBackdrop(ui.Box(), ui.NewAnimated(1, ui.Animation{}), func() float32 { return 1 }, func() float32 { return 1 }, func() ui.Rect { return ui.Rect{X: 20, Y: 10, W: 80, H: 80} })
	}, 280, 160)
	defer tt.Close()

	// Software renderer in Tester must pace via AnimationFrameRate (timer),
	// never uncapped display-rate AnimationFrame().
	check := func(moving bool) {
		t.Helper()
		tt.Frame()
		if !moving {
			// Drain any one-shot pacing timer already queued from an earlier moving frame.
			tt.Advance(100 * time.Millisecond)
			tt.Frame()
			if tt.FrameRequested() {
				t.Errorf("paused backdrop requested immediate frame")
			}
			if d, ok := tt.NextTimer(); ok {
				t.Errorf("paused backdrop kept pacing timer (%v)", d)
			}
			before := tt.Stats().Painted
			tt.Advance(200 * time.Millisecond)
			if tt.Stats().Painted != before {
				t.Errorf("paused backdrop repainted %d times", tt.Stats().Painted-before)
			}
			return
		}
		if tt.FrameRequested() {
			t.Errorf("CPU backdrop must use paced AnimationFrameRate, not uncapped AnimationFrame")
		}
		d, ok := tt.NextTimer()
		if !ok {
			t.Errorf("moving CPU backdrop did not schedule pacing timer")
			return
		}
		before := tt.Stats().Painted
		tt.Advance(d + time.Millisecond)
		if tt.Stats().Painted <= before {
			t.Errorf("moving backdrop did not paint after pacing interval %v", d)
		}
	}

	check(true)
	beforeFrames := tt.Stats().Frames
	tt.Advance(time.Second)
	if frames := tt.Stats().Frames - beforeFrames; frames < 16 || frames > 26 {
		t.Errorf("CPU fallback backdrop drew %d frames in 1s, want 16..26 (20 fps)", frames)
	}
	p.PlayingSignal.Set(false)
	check(false)
	p.PlayingSignal.Set(true)
	check(true)
	tt.SetWindowHidden(true)
	check(false)
	tt.SetWindowHidden(false)
	check(true)
	tt.SetReduceMotion(true)
	check(false)
}
