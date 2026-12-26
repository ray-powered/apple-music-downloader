//go:build !js

package player

import (
	"fmt"
	"testing"
	"time"

	"github.com/SyngUp/amcore-hiro-go/lyrics"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
)

func TestLyricClockBetweenSamples(t *testing.T) {
	t.Parallel()
	k := lyricClock{listening.Status{Playing: true, Position: 6 * time.Second}, time.Unix(0, 0)}
	between := k.at.Add(125 * time.Millisecond)
	if got := k.position(between); got != 6125*time.Millisecond {
		t.Fatalf("between audio samples: %v", got)
	}
	if got := k.position(k.at.Add(time.Minute)); got >= 7*time.Second {
		t.Fatalf("stalled audio advanced a full second: %v", got)
	}
	k.st.Loading = true
	k.st.Position = time.Second
	if got := k.position(between); got != time.Second {
		t.Fatalf("interpolated through a seek: %v", got)
	}
	k.st.Loading, k.st.Playing = false, false
	if got := k.position(between); got != time.Second {
		t.Fatalf("advanced while paused: %v", got)
	}
}

func TestLyricSyllableSpanningWrappedRows(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	line := listening.Line{Text: "青空と青空", Sung: true, Words: []lyrics.Word{
		{Text: "青", End: time.Second},
		{Text: "空と青空", Start: time.Second, End: 3 * time.Second},
	}}
	var face LyricFace
	tt := ui.NewTester(func() { face = ShapeLyric(line, 30, 65) }, 160, 240)
	tt.Frame()
	spans := face.Spans
	if len(spans) < 3 || spans[0].Box.Y == spans[len(spans)-1].Box.Y {
		t.Fatalf("missing wrapped highlights: %+v", spans)
	}
	var end time.Duration
	for _, s := range spans {
		if s.Box.W <= 0 || s.start != end || s.end <= s.start {
			t.Fatalf("non-contiguous syllables: %+v", spans)
		}
		end = s.end
	}
	if spans[0].end != time.Second || (end-3*time.Second).Abs() > time.Microsecond {
		t.Fatalf("wrap changed the word boundaries: %+v", spans)
	}
}

// Regression test: when prepareLyricFaces hits its per-frame shaping budget on
// multiple consecutive travel updates, re-running ui.Watch must not orphan or
// stall the OnFrame pump before all lines finish shaping.
func TestPrepareLyricFacesResumesPumpAcrossProgressUpdates(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	lines := make([]listening.Line, 20)
	for i := range lines {
		lines[i] = listening.Line{Text: fmt.Sprintf("Line %d", i), At: time.Duration(i+1) * time.Second}
	}
	var travel *ui.Animated
	var ready func() bool
	var faces []LyricFace
	tt := ui.NewTester(func() {
		travel = ui.NewAnimated(0, ui.Animation{})
		faces, ready = prepareLyricFacesWithBudget(ui.Current(), lines, 24, 400, 0, travel, 0)
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill))
	}, 440, 440)
	defer tt.Close()

	for _, progress := range []float32{0, .2, .1, .35, .65, 1} {
		travel.Jump(progress)
		tt.Frame()
	}
	for range 30 {
		if ready() {
			break
		}
		tt.Frame()
	}
	shaped := 0
	for _, f := range faces {
		if f.Layout != nil {
			shaped++
		}
	}
	if !ready() || shaped != len(lines) {
		t.Fatalf("ready=%v with %d/%d lines shaped", ready(), shaped, len(lines))
	}
}
