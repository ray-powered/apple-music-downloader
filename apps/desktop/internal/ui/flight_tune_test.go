package ui

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func cloneRGBA(src *image.RGBA) *image.RGBA {
	if src == nil {
		return nil
	}
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	return dst
}

func TestMotionTuneGlobalSpeedScaling(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	tune := motionTune{Slow: 0.25}
	anim := ui.Animation{
		Duration: 140 * time.Millisecond,
		Delay:    55 * time.Millisecond,
		Spring:   ui.SpringOptions{Duration: 300 * time.Millisecond, Bounce: 0.05},
	}
	got := tune.slowed(anim)
	if got.Duration != 560*time.Millisecond {
		t.Fatalf("slowed Duration = %v, want 560ms", got.Duration)
	}
	if got.Delay != 220*time.Millisecond {
		t.Fatalf("slowed Delay = %v, want 220ms", got.Delay)
	}
	if got.Spring.Duration != 1200*time.Millisecond {
		t.Fatalf("slowed Spring.Duration = %v, want 1200ms", got.Spring.Duration)
	}

	tr := ui.Transition{
		Animation:    anim,
		ExitDuration: 140 * time.Millisecond,
		ExitDelay:    -1, // negative sentinel must remain negative
	}
	gotTr := tune.slowedTransition(tr)
	if gotTr.ExitDuration != 560*time.Millisecond {
		t.Fatalf("slowed ExitDuration = %v, want 560ms", gotTr.ExitDuration)
	}
	if gotTr.ExitDelay != -1 {
		t.Fatalf("slowed ExitDelay = %v, want -1 sentinel preserved", gotTr.ExitDelay)
	}

	// Verify 0.25x scales live switchSlide duration from 140ms to 560ms.
	a, tt, _, _ := searchMotionFixture(t)
	a.tune.Slow = 0.25
	a.Sync()
	tt.Frame()

	var slide switchSlide
	slide.Ctx = a.uiCtx()
	a.startSwitchSlide(&slide, 1, "Test slide")
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if active, _, _ := slide.Eval(true); !active {
		t.Fatalf("switchSlide settled too early at 200ms under 0.25x (expected active until 560ms)")
	}
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if active, _, _ := slide.Eval(true); active {
		t.Fatalf("switchSlide still active at 600ms under 0.25x (expected settled at 560ms)")
	}
}

func TestMotionDebuggerExactBoundedCaptureAndScrub(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, tt, _, _ := searchMotionFixture(t)
	// Keep NextOffset > 0 on Albums so shimmering skeleton cards run an
	// indefinite ui.Loop while focused — the debugger must still seal at the
	// exact transition end and never stretch the timeline.
	a.Store.Search.Result.Albums.NextOffset = 20
	a.Sync()
	tt.Frame()

	// Open Ctrl+Option+M debugger: shows Speed and transport without Advanced drawer.
	a.SetTuneOpen(true)
	tt.Frame()
	if !tt.HasText("Speed") {
		t.Fatalf("motion debugger missing default Speed controls")
	}
	if tt.HasText("Advanced") || tt.HasText("Bounce") || tt.HasText("Text from") {
		t.Fatalf("legacy Advanced album-flight drawer should be removed")
	}
	overviewBefore := captureFrameForPixelCheck(t, tt)

	// Trigger Overview -> Albums and advance well past the 420ms transition
	// while skeletons shimmer continuously.
	a.focusGroup("albums")
	if !a.tune.rec.recording {
		t.Fatalf("expected motion recorder to start on Overview -> Albums")
	}
	if len(a.tune.rec.frames) != 1 || a.tune.rec.frames[0].at != 0 {
		t.Fatalf("expected frame 0 captured at 0ms before mutation, got %d frames", len(a.tune.rec.frames))
	}

	for i := 0; i < 120; i++ { // 120 * 16ms = 1920ms total wall time
		tt.Frame()
	}

	r := &a.tune.rec
	if r.recording {
		t.Fatalf("recorder failed to seal after Overview -> Albums finished")
	}
	if r.duration != 420*time.Millisecond {
		t.Fatalf("recorded duration = %v, want exact 420ms (must not stretch with skeleton pulse)", r.duration)
	}
	if len(r.frames) < 10 {
		t.Fatalf("expected >= 10 captured frames across 420ms, got %d", len(r.frames))
	}
	if last := r.frames[len(r.frames)-1].at; last != 420*time.Millisecond {
		t.Fatalf("last frame timestamp = %v, want 420ms", last)
	}
	if r.viewing {
		t.Fatalf("sealing a recording must keep the UI live until the user scrubs or plays")
	}

	// Scrub to start (0ms) -> enters frozen playback overlay showing Frame 0;
	// verify stepping, playback, and returning to Live.
	albumsSettled := captureFrameForPixelCheck(t, tt)
	row1Rect := ui.Rect{X: 260, Y: 120, W: 700, H: 210}
	t.Run("transition-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		if diff := rectMeanAbsDiff(t, overviewBefore, albumsSettled, row1Rect); diff < 3 {
			t.Fatalf("expected visible diff between Overview and settled Albums, got %.2f", diff)
		}
	})

	a.scrubMotionToFrac(0)
	tt.Frame()
	if !r.viewing || r.cursor != 0 || r.currentAt() != 0 {
		t.Fatalf("scrub(0): viewing=%v cursor=%d at=%v, want viewing=true cursor=0 at=0ms", r.viewing, r.cursor, r.currentAt())
	}
	scrub0Img := captureFrameForPixelCheck(t, tt)
	t.Run("scrub-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		if diff := rectMeanAbsDiff(t, scrub0Img, overviewBefore, row1Rect); diff > 2 {
			t.Fatalf("scrub(0) overlay should render Frame 0 (Overview), diff=%.2f", diff)
		}
	})

	a.stepMotionFrame(1)
	if r.cursor != 1 || r.currentAt() <= 0 {
		t.Fatalf("step(+1): cursor=%d at=%v, want cursor=1 at>0", r.cursor, r.currentAt())
	}
	a.stepMotionFrame(-1)
	if r.cursor != 0 {
		t.Fatalf("step(-1): cursor=%d, want 0", r.cursor)
	}

	a.toggleMotionPlay()
	if !r.playing {
		t.Fatalf("expected playing=true after toggleMotionPlay")
	}
	for i := 0; i < 40; i++ { // 40 * 16ms = 640ms > 420ms
		tt.Frame()
	}
	if r.playing {
		t.Fatalf("expected playback to stop cleanly at end of 420ms clip")
	}
	if r.cursor != len(r.frames)-1 {
		t.Fatalf("playback ended at cursor %d, want last frame %d", r.cursor, len(r.frames)-1)
	}

	// Return to Live by actually clicking the "Live" button while viewing=true:
	// proves the debugger card stays strictly ABOVE motion-playback-backdrop
	// and receives pointer events instead of being covered by the frozen frame.
	if err := tt.Click("Live"); err != nil {
		t.Fatalf("clicking Live button while viewing failed (backdrop must not cover debugger card): %v", err)
	}
	tt.Frame()
	if r.viewing {
		t.Fatalf("clicking Live button while viewing must exit viewing mode")
	}
	liveImg := captureFrameForPixelCheck(t, tt)
	t.Run("live-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		if diff := rectMeanAbsDiff(t, liveImg, albumsSettled, row1Rect); diff > 2 {
			t.Fatalf("returning to Live should restore settled Albums view, diff=%.2f", diff)
		}
	})

	// Subtab -> Subtab (Albums -> Songs) captures an exact 360ms clip.
	a.focusGroup("songs")
	for i := 0; i < 30; i++ { // 30 * 16ms = 480ms > 360ms
		tt.Frame()
	}
	if r.recording || r.duration != 360*time.Millisecond {
		t.Fatalf("Albums -> Songs clip: recording=%v duration=%v, want false & 360ms", r.recording, r.duration)
	}

	// Slow-mo (0.25x) capture records across 4x wall time (~1680ms) while
	// keeping virtual timeline aligned to 0..420ms and bounded in frame count.
	a.tune.Slow = 0.25
	a.Sync()
	tt.Frame()
	a.focusGroup("")
	for i := 0; i < 40; i++ { // 40 * 16ms = 640ms wall = 160ms virtual: must still be recording!
		tt.Frame()
	}
	if !r.recording {
		t.Fatalf("expected 0.25x slow-mo capture to still be recording at 640ms wall time (label=%q slow=%v dur=%v exp=%v frames=%d)", r.label, r.slow, r.duration, r.expectedDur, len(r.frames))
	}
	for i := 0; i < 90; i++ { // +1440ms wall -> total 2080ms wall > 1680ms
		tt.Frame()
	}
	if r.recording {
		t.Fatalf("expected 0.25x capture to seal by 2080ms wall time")
	}
	if r.duration != 420*time.Millisecond {
		t.Fatalf("0.25x virtual duration = %v, want 420ms", r.duration)
	}
	if len(r.frames) > motionRecMaxFrames+2 {
		t.Fatalf("0.25x frame count %d exceeded bounded cap %d", len(r.frames), motionRecMaxFrames+2)
	}

	// Minimizing collapses the card into a compact bottom-right pill and
	// re-expanding brings back the full controls.
	a.SetTuneMinimized(true)
	tt.Frame()
	if tt.HasText("Speed") || !tt.HasText("Motion · 0.25×") {
		t.Fatalf("minimized debugger should show compact pill 'Motion · 0.25×' without Speed row")
	}
	a.SetTuneMinimized(false)
	tt.Frame()
	if !tt.HasText("Speed") || tt.HasText("Advanced") {
		t.Fatalf("expanding minimized debugger should restore Speed controls without legacy Advanced drawer")
	}

	// Closing Ctrl+Option+M releases frames and restores clean idle state.
	a.SetTuneOpen(false)
	tt.Frame()
	if len(r.frames) != 0 || r.viewing || r.recording {
		t.Fatalf("closing debugger must clear frames and exit viewing/recording")
	}
}

// TestMotionDebuggerUsesVectorSceneSnapshotsWithoutCapturePage verifies that
// the Ctrl+Option+M recorder captures native vector scenes via
// Context.Snapshot/SnapshotNext without ever invoking Window.CapturePage
// (which previously caused stack-overflow recursion on macOS), preserves full
// 2x Retina resolution, and excludes the OverlayUnrecorded debugger card from
// captured frames.
func TestMotionDebuggerUsesVectorSceneSnapshotsWithoutCapturePage(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, tt, _, _ := searchMotionFixture(t)
	tt.SetScale(2)
	a.Sync()
	tt.Frame()

	a.SetTuneOpen(true)
	tt.Frame()

	// 1) Normal transition captures 2x Retina vector scenes and seals cleanly.
	a.focusGroup("albums")
	for i := 0; i < 40; i++ {
		tt.Frame()
	}
	r := &a.tune.rec
	if r.isRecording() {
		t.Fatalf("expected capture to seal, recording=%v finalizing=%v", r.recording, r.finalizing)
	}
	if len(r.frames) < 10 {
		t.Fatalf("expected >= 10 vector scene frames, got %d", len(r.frames))
	}
	w, h := ui.ImageSize(r.frames[0].img)
	// The fixture is 1280x800 DIP. A vector snapshot exposes its
	// device size without rasterizing the live scene.
	const wantW, wantH float32 = 1280 * 2, 800 * 2
	if w != wantW || h != wantH {
		t.Fatalf("captured vector scene size = %.0fx%.0f, want full 2x Retina %.0fx%.0f", w, h, wantW, wantH)
	}

	// 2) Dynamic finishMotionCapture() seals cleanly without CapturePage.
	a.beginMotionCapture("Album open", 600*time.Millisecond)
	tt.Frame()
	tt.Frame()
	a.finishMotionCapture()
	for i := 0; i < 4; i++ {
		tt.Frame()
	}
	if r.isRecording() {
		t.Fatalf("expected finishMotionCapture to seal cleanly, recording=%v finalizing=%v", r.recording, r.finalizing)
	}

	// 3) Starting a second capture mid-recording & scrubbing mid-recording
	// cancel stale snapshots via generation counter cleanly.
	a.beginMotionCapture("First", 500*time.Millisecond)
	tt.Frame()
	a.beginMotionCapture("Second", 500*time.Millisecond)
	tt.Frame()
	framesBeforeScrub := len(r.frames)
	a.scrubMotionToFrac(0.5)
	tt.Frame()
	if r.isRecording() || !r.viewing {
		t.Fatalf("scrub mid-recording: isRecording=%v viewing=%v, want false & true", r.isRecording(), r.viewing)
	}
	if len(r.frames) != framesBeforeScrub {
		t.Fatalf("stale SnapshotNext mutated frames after scrub: got %d, want %d", len(r.frames), framesBeforeScrub)
	}
}

// TestMotionDebuggerSnapshotPreservesEdgeFadeSearchOverview verifies that
// opening an album from Search Overview with EdgeFades enabled and scrubbing
// back to frame 0 renders the full Overview (including right-side album tiles
// and the Songs section below) without shader uniform corruption from later
// frames.
func TestMotionDebuggerSnapshotPreservesEdgeFadeSearchOverview(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, tt, albums, _ := searchMotionFixture(t)
	a.EdgeFades = true
	a.Sync()
	tt.Frame()
	tt.Frame()

	a.SetTuneOpen(true)
	tt.Frame()
	overviewBefore := captureFrameForPixelCheck(t, tt)

	// Open the first album from Search Overview so the album screen's shaders
	// (coverClip, album edgeFade) overwrite the live scene's Words buffer.
	a.openingFrom("albums:" + a.hitKey(albums[0]))
	a.OpenAlbum(albums[0])
	for i := 0; i < 45; i++ {
		tt.Frame()
	}

	r := &a.tune.rec
	if a.Screen != ScreenAlbum || len(r.frames) < 2 || r.isRecording() {
		t.Fatalf("expected finished album capture, screen=%v frames=%d recording=%v", a.Screen, len(r.frames), r.isRecording())
	}
	// Scrub back to frame 0 and compare both the right half of the album row
	// and the Songs section below against overviewBefore.
	a.scrubMotionToFrac(0)
	tt.Frame()
	if !r.viewing || r.cursor != 0 || r.currentAt() != 0 {
		t.Fatalf("scrub did not return to frame zero: viewing=%v cursor=%d time=%v", r.viewing, r.cursor, r.currentAt())
	}
	t.Run("scrub-pixels", func(t *testing.T) {
		scrub0 := testImage(t, tt)

		rightAlbums := ui.Rect{X: 700, Y: 140, W: 360, H: 220}
		if diff := rectMeanAbsDiff(t, scrub0, overviewBefore, rightAlbums); diff > 2.5 {
			t.Fatalf("scrub(0) right album tiles drifted from overviewBefore: diff=%.2f", diff)
		}
		songsArea := ui.Rect{X: 260, Y: 440, W: 600, H: 220}
		if diff := rectMeanAbsDiff(t, scrub0, overviewBefore, songsArea); diff > 2.5 {
			t.Fatalf("scrub(0) songs section drifted from overviewBefore: diff=%.2f", diff)
		}
	})
}
