package ui

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/playerstate"
	"amdl/apps/desktop/locales"
)

func TestPlaybackQueueKeepsCurrentNumberWhenToggling(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	p := NewPlayback()
	a := &App{Player: p}
	p.Begin([]listening.Track{{ID: "11", Title: "First"}, {ID: "22", Title: "Second"}}, listening.Start{})
	var sent string
	p.Send = func(cmd string, _ float64) { sent = cmd }
	tt := stillTester(a.playerQueue, 480, 360)
	defer tt.Close()
	tt.Frame()
	number, ok := tt.Find("2")
	if !ok {
		t.Fatal("missing second row number")
	}
	tt.MoveTo(number.Center())
	for _, cmd := range []string{"pause", "resume"} {
		p.Update(listening.Status{ID: "22", Index: 1, Playing: cmd == "pause"})
		tt.Frame()
		if got, ok := tt.Find("2"); !ok || got != number {
			t.Fatalf("before %s: row number moved or disappeared: %v, want %v", cmd, got, number)
		}
		tt.ClickAt(number.Center())
		if sent != cmd {
			t.Fatalf("click on current number sent %q, want %q", sent, cmd)
		}
	}
}

func TestPlaybackRestoreDormantUIAndPane(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p
	tracks := []listening.Track{
		{ID: "11", Title: "Alpha", Artist: "Singer", Duration: 3 * time.Minute},
		{ID: "22", Title: "Beta", Artist: "Singer", Duration: 4 * time.Minute},
		{ID: "33", Title: "Gamma", Artist: "Singer", Duration: 5 * time.Minute},
	}
	snap := listening.BuildSnapshot(tracks, []int{2, 0, 1}, 1, listening.Status{
		ID: "11", Index: 1, Position: 75 * time.Second, Duration: 3 * time.Minute,
		Volume: 0.4, Shuffle: true, Repeat: 2,
	}, 0.8, "queue")
	snap.PreferredStream = playerstate.StreamSwitch{Slot: playerstate.SlotAtmosEC3}
	if !p.Restore(snap) {
		t.Fatal("Restore returned false for valid queue")
	}
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()
	if _, ok := tt.Find(locales.PlayerPlay()); !ok {
		t.Fatal("restored dormant player missing Play button")
	}
	if _, ok := tt.Find("Alpha"); !ok {
		t.Fatal("restored dormant player missing track title")
	}
	if p.Pane.Peek() != queuePane || p.PreMuteVolume != 0.8 {
		t.Fatalf("pane=%v beforeMute=%v, want queuePane / 0.8", p.Pane.Peek(), p.PreMuteVolume)
	}
	p.Lines.Set([]listening.Line{{Text: "Keep me"}})
	q, start, ok := p.DormantStart(1, 75*time.Second)
	if !ok || start.Index != 0 || !slices.Equal(start.Order, []int{2, 0, 1}) ||
		start.Position != 75*time.Second || start.PreferredStream.Slot != playerstate.SlotAtmosEC3 {
		t.Fatalf("DormantStart = ok:%v start:%+v", ok, start)
	}
	p.Begin(q, start)
	if st := p.State.Peek(); !st.Loading || st.Position != 75*time.Second || st.Duration != 3*time.Minute || st.Index != 1 {
		t.Fatalf("Begin from restored start = %+v", st)
	}
	if lines := p.Lines.Peek(); len(lines) != 1 || lines[0].Text != "Keep me" {
		t.Fatalf("Begin cleared already-loaded dormant lyrics for the same track: %+v", lines)
	}
}
