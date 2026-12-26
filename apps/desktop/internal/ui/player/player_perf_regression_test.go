package player

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
)

func TestPlaybackStateDeduplicatesIdenticalStatus(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	p := NewPlayback()
	base := listening.Status{
		ID:       "101",
		Index:    0,
		Playing:  false,
		Position: 12 * time.Second,
		Duration: 3 * time.Minute,
		Volume:   0.65,
		Buffered: 0.4,
	}
	p.Begin([]listening.Track{{ID: "101", Title: "Song", Duration: 3 * time.Minute}}, listening.Start{Volume: 0.65})
	p.Update(base)

	var runs int
	tt := ui.NewTester(func() {
		ui.Effect(func() {
			_ = p.State.Get()
			runs++
		})
	}, 100, 40)
	defer tt.Close()
	tt.Frame()
	if runs != 1 {
		t.Fatalf("initial effect runs = %d, want 1", runs)
	}

	// Pushing an identical Status must not wake State.Get() subscribers.
	p.Update(base)
	tt.Frame()
	if runs != 1 {
		t.Fatalf("identical Status woke State.Get() subscriber: runs=%d, want 1", runs)
	}

	// Position change must wake State.Get().
	moved := base
	moved.Position = 13 * time.Second
	p.Update(moved)
	tt.Frame()
	if runs != 2 {
		t.Fatalf("Position change did not wake State.Get(): runs=%d, want 2", runs)
	}

	// Buffered change must wake State.Get().
	buf := moved
	buf.Buffered = 0.75
	p.Update(buf)
	tt.Frame()
	if runs != 3 {
		t.Fatalf("Buffered change did not wake State.Get(): runs=%d, want 3", runs)
	}

	// Repeating the latest Status again must remain quiet.
	p.Update(buf)
	tt.Frame()
	if runs != 3 {
		t.Fatalf("repeated latest Status woke State.Get(): runs=%d, want 3", runs)
	}
}
