package ui

import (
	"testing"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Regression test for tiles scrolled more than halfway past a scroll viewport's
// top or bottom edge: flightClip and growBox must clip to the scroll viewport
// rather than returning (0, 0) and letting the flying cover pop over the
// search bar on open/close, while covers outside the viewport (like the queue
// hero above a list) remain unclipped.
func TestFlightClipClipsTilesScrolledPastHalfway(t *testing.T) {
	t.Parallel()

	view := ui.Rect{X: 220, Y: 140, W: 1060, H: 660}
	main := ui.Rect{X: 220, Y: 0, W: 1060, H: 800}

	f := &flight{
		grow:   true,
		moving: true,
		main:   main,
		views:  []ui.Rect{view},
	}

	// Cover scrolled ~65% above the scroll viewport top (center Y=110 < view.Y=140).
	topClipped := ui.Rect{X: 260, Y: 20, W: 180, H: 180}
	top, bottom := f.flightClip(topClipped)
	if top != 120 || bottom != 0 {
		t.Fatalf("top-clipped >50%%: flightClip = (%.1f, %.1f), want (120, 0)", top, bottom)
	}
	if !f.onScreen(topClipped) {
		t.Fatalf("top-clipped >50%% should still be onScreen")
	}

	// At q=0 growBox must start at view.Y (below the search bar), not at Y=20.
	f.q = 0
	f.src[partCover] = flightSrc{Ok: true, Box: topClipped, Size: 12}
	r, _ := f.growBox(main)
	if r.Y != view.Y || r.H != 60 {
		t.Fatalf("growBox at q=0 for top-clipped cover = (Y=%.1f, H=%.1f), want (Y=%.1f, H=60)", r.Y, r.H, view.Y)
	}

	// Also verify pick seeding (before src[partCover] is populated) respects flightClip.
	fPick := &flight{
		grow:   true,
		moving: true,
		main:   main,
		views:  []ui.Rect{view},
		pick:   topClipped,
	}
	rPick, _ := fPick.growBox(main)
	if rPick.Y != view.Y || rPick.H != 60 {
		t.Fatalf("growBox pick seed = (Y=%.1f, H=%.1f), want (Y=%.1f, H=60)", rPick.Y, rPick.H, view.Y)
	}

	// Cover scrolled >50% below the scroll viewport bottom (center Y=820 > view.Y+view.H=800).
	botClipped := ui.Rect{X: 260, Y: 730, W: 180, H: 180}
	top, bottom = f.flightClip(botClipped)
	if top != 0 || bottom != 110 {
		t.Fatalf("bottom-clipped >50%%: flightClip = (%.1f, %.1f), want (0, 110)", top, bottom)
	}

	// Queue hero completely above the scroll viewport must stay unclipped.
	aboveView := ui.Rect{X: 260, Y: 20, W: 120, H: 100}
	top, bottom = f.flightClip(aboveView)
	if top != 0 || bottom != 0 {
		t.Fatalf("non-intersecting cover above viewport: flightClip = (%.1f, %.1f), want (0, 0)", top, bottom)
	}
}

// Regression test for markLook.copy() when a completed album tile's badge
// fades out during cover flight: when doneCheck completely covers the circle
// (check >= 0.999), the underlying download arrow must not be mounted so it
// cannot bleed through the fading green check.
func TestMarkLookCopyDoneCheckSkipsUnderlyingGlyph(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	render := func(m markLook) []byte {
		tt := ui.NewTester(func() {
			ui.Box().Style(mygostyle.Width(64), mygostyle.Height(64), mygostyle.Background(mygostyle.RGB(0, 0, 0))).Children(func() {
				m.copy()
			})
		}, 64, 64)
		tt.SetScale(1)
		tt.Frame()
		return append([]byte(nil), testImage(t, tt).Pix...)
	}

	green := mygostyle.RGB(48, 209, 88)
	withUnderlying := render(markLook{
		glass: true,
		ic:    icDown,
		fg:    mygostyle.RGB(255, 255, 255),
		op:    0.5,
		check: 1,
		ok:    green,
	})
	pureCheck := render(markLook{
		op:    0.5,
		check: 1,
		ok:    green,
	})
	// At half opacity on black the green disk and the white check must
	// both leave ink. Two empty copies would also compare equal.
	var disk, check int
	for i := 0; i < len(pureCheck); i += 4 {
		r, g, b := int(pureCheck[i]), int(pureCheck[i+1]), int(pureCheck[i+2])
		if g-r > 30 && g-b > 20 {
			disk++
		}
		if min(r, g, b) > 90 {
			check++
		}
	}
	if disk == 0 || check == 0 {
		t.Fatalf("missing completed badge: green disk pixels=%d, white check pixels=%d", disk, check)
	}
	for i := range withUnderlying {
		if withUnderlying[i] != pureCheck[i] {
			t.Fatalf("done-check badge at 50%% opacity differed from pure check at byte %d (%d vs %d): underlying glyph/glass bled through",
				i, withUnderlying[i], pureCheck[i])
		}
	}
}

// At 60Hz the spring's last live progress sample can be .9991. For a
// partially scrolled tile at 2x the remaining distance still rounds to a
// pixel on the frame that removes the moving surface.
func TestClippedCoverSettlesBeforeHandoff(t *testing.T) {
	t.Parallel()
	f := flight{grow: true, moving: true, views: []ui.Rect{{X: 232, Y: 427, W: 1048, H: 373}}}
	src := flightSrc{Ok: true, Box: ui.Rect{X: 260, Y: 409, W: 44, H: 44}, Size: 4}
	dst := ui.Rect{X: 264, Y: 78, W: 248, H: 248}
	var last float32
	for n := range 1001 {
		f.q = .97 + .03*float32(n)/1000
		p := f.growCover(src, dst, 16)
		if p.Scale < last || p.Scale > 1 || p.Y < 0 {
			t.Fatalf("reversal at %.6f: %+v", f.q, p)
		}
		last = p.Scale
	}
	f.q = .9991017
	p := f.growCover(src, dst, 16)
	if p.Y*2 > .1 || (1-p.Scale)*dst.H*2 > .1 || 16-p.Radius > .01 {
		t.Fatalf("cover still moving at the handoff: %+v", p)
	}
}

// A clip even a fraction of a DIP inside the top edge still cuts off the
// entire outer shadow. Removing it on the resting frame flashes a band.
func TestCoverClipReleasesShadowWhileMoving(t *testing.T) {
	t.Parallel()
	f := flight{views: []ui.Rect{{X: 0, Y: 100, W: 900, H: 600}}}
	for _, y := range []float32{75, 680} {
		src := ui.Rect{X: 80, Y: y, W: 50, H: 50}
		if f.clipCover(src, 0, .2) == nil {
			t.Fatal("partially visible tile must start clipped")
		}
		if f.clipCover(src, .99, .992) != nil {
			t.Fatal("shadow still clipped within the last percent of travel")
		}
	}
}

// Rows can paint behind the toolbar glass. A departing cover is drawn above
// the toolbar, so its first frame must still clip to the visible list.
func TestLibraryFlightClipsAtToolbar(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, _ := bulkApp(t, 80, 1280)
	first := a.appleFrom("albums", a.Store.Library.Apple.Items[0])
	for _, src := range a.fly.sources {
		if src.part != partCover || src.from != first {
			continue
		}
		tt.Scroll(ui.Point{X: 700, Y: 450}, 0, tileGap+30)
		a.fly.snapshotViews(ScreenLibrary)
		if top, _ := a.fly.flightClip(src.el.Bounds()); abs32(top-30) > 0.5 {
			t.Fatalf("first cover should start its flight with 30 DIP behind the toolbar, got %g", top)
		}
		return
	}
	t.Fatal("missing first library cover")
}

func TestQueueFlightClipsAtToolbar(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, _, _ := queueMotionFixture(t)
	area := a.qf.listArea.Bounds()
	for _, src := range a.fly.sources {
		if src.part != partCover || !src.el.Valid() {
			continue
		}
		r := src.el.Bounds()
		if r.Y < area.Y || r.Y-area.Y+12 > a.qf.listScroll.MaxY() {
			continue
		}
		a.qf.listScroll.ScrollTo(0, r.Y-area.Y+12)
		tt.Frame()
		a.fly.snapshotViews(ScreenQueue)
		if top, _ := a.fly.flightClip(src.el.Bounds()); abs32(top-12) > 0.5 {
			t.Fatalf("queue cover should start its flight with 12 DIP behind the toolbar, got %g", top)
		}
		return
	}
	t.Fatal("missing scrollable queue cover")
}
