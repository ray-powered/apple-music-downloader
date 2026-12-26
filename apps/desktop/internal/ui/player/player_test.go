//go:build !js

package player

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/locales"
)

func TestPauseDuringPlaybackStartup(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	p := NewPlayback()
	var sends []string
	p.Send = func(cmd string, _ float64) { sends = append(sends, cmd) }
	p.Begin([]listening.Track{{ID: "101"}, {ID: "102"}}, listening.Start{})
	p.Toggle()
	// Multiple decoder ticks arrive before the paused song is ready.
	for range 2 {
		p.Update(listening.Status{ID: "101", Loading: true})
	}
	if sends[0] != "pause" || p.PlayingSignal.Peek() {
		t.Fatalf("startup pause was lost: %v", sends)
	}
	p.Toggle()
	p.Update(listening.Status{ID: "101", Loading: true})
	if sends[1] != "resume" || !p.PlayingSignal.Peek() {
		t.Fatalf("could not resume during startup: %v", sends)
	}
	p.Toggle()
	p.Update(listening.Status{ID: "102", Index: 1, Loading: true})
	p.Toggle()
	if sends[3] != "pause" {
		t.Fatalf("old pause followed a new selection: %v", sends)
	}
}

func TestPlaybackPanelCapsuleSharesButtonCenters(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	var group, first, last ui.Element
	tt := ui.NewTester(func() {
		ui.Row().Children(func() {
			group = GlassRow()
			group.Children(func() {
				first = DeckTool("lyrics", locales.PlayerLyrics(), IcWords, func() bool { return true }, func() {})
				last = DeckTool("queue", locales.PlayerQueue(), uitheme.IcQueue, func() bool { return false }, func() {})
			})
		})
	}, 240, 100)
	defer tt.Close()
	for _, scale := range []float32{1, 1.5, 2} {
		tt.SetScale(scale)
		tt.Frame()
		box := group.Bounds()
		for i, btn := range []ui.Element{first, last} {
			c := btn.Bounds().Center()
			want := box.X + box.H/2
			if i > 0 {
				want = box.X + box.W - box.H/2
			}
			if c.X != want || c.Y != box.Center().Y {
				t.Errorf("scale %.1f group %v button %v is not concentric", scale, box, btn.Bounds())
			}
		}
	}
}
