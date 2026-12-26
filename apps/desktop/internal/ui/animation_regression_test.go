package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/textmorph"
	"amdl/internal/client"
	"amdl/internal/domain"
)

// findRedBoundingBox returns the bounding box of pixels with strong red chroma
// inside [x0, x1) x [y0, y1), used to measure the rendered position and size
// of a cover placeholder during flight transitions.
func findRedBoundingBox(img *image.RGBA, x0, x1, y0, y1 int) (ui.Rect, bool) {
	b := img.Bounds()
	x0 = max(x0, b.Min.X)
	x1 = min(x1, b.Max.X)
	y0 = max(y0, b.Min.Y)
	y1 = min(y1, b.Max.Y)
	minX, minY := x1, y1
	maxX, maxY := -1, -1
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			if c.R > 180 && int(c.R)-int(c.G) > 90 && int(c.R)-int(c.B) > 90 {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if maxX < minX || maxY < minY {
		return ui.Rect{}, false
	}
	return ui.Rect{
		X: float32(minX),
		Y: float32(minY),
		W: float32(maxX - minX + 1),
		H: float32(maxY - minY + 1),
	}, true
}

func redInRegion(t *testing.T, tt *ui.Tester, x0, x1, y0, y1 int) int {
	t.Helper()
	return countRedPixels(testRegion(t, tt, image.Rect(x0, y0, x1, y1)), x0, x1, y0, y1)
}

func countRedPixels(img *image.RGBA, x0, x1, y0, y1 int) int {
	b := img.Bounds()
	x0 = max(x0, b.Min.X)
	x1 = min(x1, b.Max.X)
	y0 = max(y0, b.Min.Y)
	y1 = min(y1, b.Max.Y)
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			if c.R > 180 && int(c.R)-int(c.G) > 90 && int(c.R)-int(c.B) > 90 {
				n++
			}
		}
	}
	return n
}

func countRegionDiff(aImg, bImg *image.RGBA, x0, x1, y0, y1 int) int {
	b := aImg.Bounds()
	x0 = max(x0, b.Min.X)
	x1 = min(x1, b.Max.X)
	y0 = max(y0, b.Min.Y)
	y1 = min(y1, b.Max.Y)
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if aImg.RGBAAt(x, y) != bImg.RGBAAt(x, y) {
				n++
			}
		}
	}
	return n
}

// TestAlbumGrowCoverFlightAlignsWithSourceAndDestination verifies that opening
// and closing an album from an artist page flies the cover along the exact
// lerp(src, dst, q) trajectory (including negative slot offsets) rather than
// clamping to the slot's origin and clipping against the growing card.
func TestAlbumGrowCoverFlightAlignsWithSourceAndDestination(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Theme = "light"
	a.PageMotion = true
	a.FlatBackdrop = true

	artistHit := client.SearchHit{Type: "artist", ID: "art-1", Name: "MyGO!!!!!"}
	alb1 := client.SearchHit{
		Type: "album", ID: "alb-1", Name: "致並跡", ArtistName: "MyGO!!!!!",
		URL: "https://music.apple.com/jp/album/alb-1/alb-1", ArtworkBgColor: "e03030",
	}
	alb2 := client.SearchHit{
		Type: "album", ID: "alb-2", Name: "跡暖空", ArtistName: "MyGO!!!!!",
		URL: "https://music.apple.com/jp/album/alb-2/alb-2", ArtworkBgColor: "3060d0",
	}
	a.Screen = ScreenHome
	a.Store.Search.Term = "mygo"
	a.Store.Search.Status = store.SearchReady
	a.Store.Search.Result = &client.SearchResult{
		Artists: &client.HitGroup{Items: []client.SearchHit{artistHit}},
	}
	a.openArtist(artistHit, ui.Rect{}, 0)
	a.Store.Search.Artist = store.ArtistPages{
		ID:     "art-1",
		Artist: artistHit,
		Status: store.SearchReady,
		Albums: client.HitGroup{Items: []client.SearchHit{alb1, alb2}},
	}
	a.Sync()

	tt := ui.NewTester(a.View, 1280, 800)
	tt.SetScale(1)
	tt.SetDark(false)
	for range 20 {
		tt.Advance(50 * time.Millisecond)
		if !a.artistFly.moving && a.artistFly.q == 1 {
			break
		}
	}

	var srcRect ui.Rect
	for _, reg := range a.fly.sources {
		if reg.part == partCover && reg.from == "hit:"+a.hitKey(alb1) && reg.el.Valid() {
			srcRect = reg.el.Bounds()
			break
		}
	}
	if srcRect.W <= 0 {
		t.Fatalf("could not find mounted source cover for %q", alb1.Name)
	}

	// Open the album from the artist page.
	a.openingFrom("hit:" + a.hitKey(alb1))
	a.OpenAlbum(alb1)
	a.Store.Search.Album.Status = store.SearchReady
	a.Store.Search.Album.Album = client.Album{
		ID: "alb-1", Title: "致並跡", ArtistName: "MyGO!!!!!", ArtworkBgColor: "e03030",
		Tracks: []client.AlbumTrack{{ID: "t1", TrackNumber: 1, Name: "Track 1", DurationMS: 200000}},
	}
	a.Sync()

	// Advance past initial invisible layout frames into open mid-flight.
	tt.Frame()
	tt.Frame()
	checkedOpenMid := false
	for range 8 {
		tt.Advance(16 * time.Millisecond)
		f := &a.fly
		if f.moving && f.ready && f.q >= 0.15 && f.q <= 0.65 {
			got, ok := findRedBoundingBox(testImage(t, tt), 232, 1280, 0, 800)
			if !ok {
				t.Fatalf("open mid-flight (q=%.3f): cover not visible", f.q)
			}
			wantX := textmorph.Lerp(srcRect.X, f.cover.X, f.q)
			wantY := textmorph.Lerp(srcRect.Y, f.cover.Y, f.q)
			wantW := textmorph.Lerp(srcRect.W, f.cover.W, f.q)
			if math.Abs(float64(got.X-wantX)) > 3 || math.Abs(float64(got.Y-wantY)) > 3 || math.Abs(float64(got.W-wantW)) > 3 {
				t.Fatalf("open mid-flight (q=%.3f): cover rect=%+v, want approx (X:%.1f Y:%.1f W:%.1f)", f.q, got, wantX, wantY, wantW)
			}
			checkedOpenMid = true
			break
		}
	}
	if !checkedOpenMid {
		t.Fatalf("never observed open mid-flight sample (q=%.3f moving=%v ready=%v)", a.fly.q, a.fly.moving, a.fly.ready)
	}

	// Settle at rest and confirm exact destination landing.
	for range 20 {
		tt.Advance(50 * time.Millisecond)
		if !a.fly.moving {
			break
		}
	}
	if a.fly.moving || a.fly.q != 1 {
		t.Fatalf("open flight did not settle: moving=%v q=%.3f", a.fly.moving, a.fly.q)
	}
	dstSlot := a.fly.coverEl.LayoutBounds()
	settledGot, ok := findRedBoundingBox(testImage(t, tt), 232, 1280, 0, 800)
	if !ok {
		t.Fatal("settled cover not visible")
	}
	if math.Abs(float64(settledGot.X-dstSlot.X)) > 2 || math.Abs(float64(settledGot.Y-dstSlot.Y)) > 2 || math.Abs(float64(settledGot.W-dstSlot.W)) > 2 {
		t.Fatalf("settled cover=%+v does not match destination slot=%+v", settledGot, dstSlot)
	}

	// Press Back and verify close mid-flight keeps the cover aligned to the
	// shrinking surface instead of drifting down/clipped.
	a.Back()
	checkedCloseMid := false
	for range 12 {
		tt.Advance(16 * time.Millisecond)
		f := &a.fly
		if f.moving && f.q >= 0.05 && f.q <= 0.35 {
			got, ok := findRedBoundingBox(testImage(t, tt), 232, 1280, 0, 800)
			if !ok {
				t.Fatalf("close mid-flight (q=%.3f): cover not visible", f.q)
			}
			wantX := textmorph.Lerp(srcRect.X, dstSlot.X, f.q)
			wantY := textmorph.Lerp(srcRect.Y, dstSlot.Y, f.q)
			wantW := textmorph.Lerp(srcRect.W, dstSlot.W, f.q)
			if math.Abs(float64(got.X-wantX)) > 3 || math.Abs(float64(got.Y-wantY)) > 3 || math.Abs(float64(got.W-wantW)) > 3 {
				t.Fatalf("close mid-flight (q=%.3f): cover rect=%+v, want approx (X:%.1f Y:%.1f W:%.1f)", f.q, got, wantX, wantY, wantW)
			}
			checkedCloseMid = true
			break
		}
	}
	if !checkedCloseMid {
		t.Fatalf("never observed close mid-flight sample (q=%.3f moving=%v)", a.fly.q, a.fly.moving)
	}
}

// TestSidebarNowGrowSurfaceUsesNegativeLeft verifies that growing an album
// page from the sidebar's "now" card positions the surface at a negative Left
// offset inside main (over the sidebar) rather than clamping to 0.
func TestSidebarNowGrowSurfaceUsesNegativeLeft(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Theme = "light"
	a.PageMotion = true
	a.FlatBackdrop = true
	a.Screen = ScreenHome

	j := domain.Job{
		ID: "j-now", Type: "album", Status: domain.JobRunning,
		Input:        "https://music.apple.com/jp/album/now/101",
		ResourceKind: domain.ResourceAlbum, ResourceID: "101",
		Title: "Now Album", ArtistName: "Band", Storefront: "jp",
		ArtworkBgColor: "e03030",
	}
	a.Store.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{j}})
	a.Sync()

	tt := ui.NewTester(a.View, 1280, 800)
	tt.SetScale(1)
	tt.SetDark(false)
	for range 15 {
		tt.Advance(40 * time.Millisecond)
	}

	a.openingFrom("now:" + j.ID)
	a.OpenJob(j.ID)
	a.Sync()

	tt.Frame()
	tt.Frame()
	tt.Advance(16 * time.Millisecond)
	if !a.fly.surfEl.Valid() {
		t.Fatal("expected grow surface element to be mounted")
	}
	sb := a.fly.surfEl.LayoutBounds()
	if sb.X >= a.fly.main.X {
		t.Fatalf("expected sidebar grow surface to extend left of main (X < %.1f), got surf=%+v main=%+v", a.fly.main.X, sb, a.fly.main)
	}
}

// TestArtistAvatarFlightHidesSourceTile verifies that opening and closing an
// artist view hides the underlying search-result artist avatar so no blurred
// duplicate layer remains behind the flying circular avatar.
func TestArtistAvatarFlightHidesSourceTile(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Theme = "light"
	a.PageMotion = true
	a.FlatBackdrop = true

	artistHit := client.SearchHit{
		Type: "artist", ID: "art-1", Name: "MyGO!!!!!", Genre: "Anime",
		ArtworkBgColor: "e03030",
	}
	a.Screen = ScreenHome
	a.Store.SetOmniText("mygo")
	a.Store.WantSearch("mygo")
	a.Store.Search.Focus = "artists"
	a.Store.Search.Status = store.SearchReady
	a.Store.Search.Result = &client.SearchResult{
		Artists: &client.HitGroup{Items: []client.SearchHit{artistHit}},
	}
	a.Sync()

	tt := ui.NewTester(a.View, 1280, 800)
	tt.SetScale(1)
	tt.SetDark(false)
	tt.Frame()
	tt.Frame()

	if len(a.artistFly.sources) == 0 {
		t.Fatal("expected artist search tile to register as artistFly source")
	}
	for _, reg := range a.fly.sources {
		if reg.from == a.hitFrom(artistHit) {
			t.Fatalf("artist tile %q must not register as album flySource (would overwrite artistFlySource style.Invisible)", reg.from)
		}
	}
	srcBox := a.artistFly.sources[0].el.Bounds()
	if srcBox.W <= 0 {
		t.Fatalf("invalid artist source box: %+v", srcBox)
	}

	// Open artist view with motion.
	a.openArtist(artistHit, srcBox, int(2*srcBox.W))
	a.Store.Search.Artist.Status = store.SearchReady
	a.Sync()

	// Advance into mid-flight where the results layer is still visible
	// (resultsOpacity > 0.15) while the flying avatar has shrunk and moved up
	// toward f.dst, exposing the lower part of the original source circle.
	tt.Frame()
	tt.Frame()
	checkedOpen := false
	for range 12 {
		tt.Advance(16 * time.Millisecond)
		f := &a.artistFly
		if f.active() && f.q >= 0.20 && f.resultsOpacity() > 0.15 {
			curY := textmorph.Lerp(f.src.Y, f.dst.Y, f.q)
			curH := textmorph.Lerp(f.src.H, f.dst.H, f.q)
			// Sample the bottom-center band inside the original source circle
			// below the flying avatar's bottom edge (including blur halo margin).
			sampleX0 := int(srcBox.X + srcBox.W*0.35)
			sampleX1 := int(srcBox.X + srcBox.W*0.65)
			sampleY0 := int(curY + curH + 6)
			sampleY1 := int(srcBox.Y + srcBox.H - 6)
			if sampleX1 > sampleX0+4 && sampleY1 > sampleY0+4 {
				if red := redInRegion(t, tt, sampleX0, sampleX1, sampleY0, sampleY1); red > 0 {
					t.Fatalf("artist open mid-flight (q=%.3f, resultsOp=%.2f): found %d red pixels from unhidden source avatar in [%d,%d)x[%d,%d)",
						f.q, f.resultsOpacity(), red, sampleX0, sampleX1, sampleY0, sampleY1)
				}
				checkedOpen = true
				break
			}
		}
	}
	if !checkedOpen {
		t.Fatalf("did not reach separated mid-flight sample (q=%.3f active=%v src=%+v dst=%+v)",
			a.artistFly.q, a.artistFly.active(), a.artistFly.src, a.artistFly.dst)
	}

	// Settle open, then close back to search results and confirm no ghost
	// duplicate avatar appears during reverse flight either.
	for range 20 {
		tt.Advance(50 * time.Millisecond)
		if !a.artistFly.moving {
			break
		}
	}
	a.closeArtist(false)
	tt.Frame()
	tt.Frame()
	checkedClose := false
	for range 16 {
		tt.Advance(16 * time.Millisecond)
		f := &a.artistFly
		if f.active() && f.q >= 0.20 && f.q <= 0.7 && f.resultsOpacity() > 0.15 {
			curY := textmorph.Lerp(f.src.Y, f.dst.Y, f.q)
			curH := textmorph.Lerp(f.src.H, f.dst.H, f.q)
			sampleX0 := int(srcBox.X + srcBox.W*0.35)
			sampleX1 := int(srcBox.X + srcBox.W*0.65)
			sampleY0 := int(curY + curH + 6)
			sampleY1 := int(srcBox.Y + srcBox.H - 6)
			if sampleX1 > sampleX0+4 && sampleY1 > sampleY0+4 {
				if red := redInRegion(t, tt, sampleX0, sampleX1, sampleY0, sampleY1); red > 0 {
					t.Fatalf("artist close mid-flight (q=%.3f, resultsOp=%.2f): found %d red pixels from unhidden source avatar in [%d,%d)x[%d,%d)",
						f.q, f.resultsOpacity(), red, sampleX0, sampleX1, sampleY0, sampleY1)
				}
				checkedClose = true
				break
			}
		}
	}
	if !checkedClose {
		t.Fatalf("did not reach separated close mid-flight sample (q=%.3f active=%v)", a.artistFly.q, a.artistFly.active())
	}
}

// TestDetailProgressBarsEaseSmoothlyOnDiscreteSnapshots verifies that discrete
// SSE progress jumps ease smoothly over multiple frames on both the top album
// progress bar and individual track stage bars (in both albumTracks and
// trackList modes), as well as in the tray Panel.
func TestDetailProgressBarsEaseSmoothlyOnDiscreteSnapshots(t *testing.T) {
	t.Parallel()
	for _, searchReady := range []bool{true, false} {
		name := "trackList"
		if searchReady {
			name = "albumTracks"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ui.TakeTurn(t)
			a, _ := newTestApp(remoteSettings())
			a.Theme = "light"
			a.PageMotion = true
			a.FlatBackdrop = true

			job := domain.Job{
				ID: "j-1", Type: "album", Status: domain.JobRunning,
				Input:        "https://music.apple.com/jp/album/test/100",
				ResourceKind: domain.ResourceAlbum, ResourceID: "100",
				Title: "跡暖空", ArtistName: "MyGO!!!!!", Storefront: "jp",
				TotalItems: 2, CompletedItems: 0,
			}
			items := []domain.JobItem{
				{ID: "it-1", JobID: "j-1", Index: 1, Title: "迷星叫", AdamID: "t-1", Status: domain.ItemDownloading, Progress: domain.ItemProgress{Resolved: true, Download: 0.1}, DurationMS: 200000},
				{ID: "it-2", JobID: "j-1", Index: 2, Title: "碧天伴走", AdamID: "t-2", Status: domain.ItemDownloading, Progress: domain.ItemProgress{Resolved: true, Download: 0.1}, DurationMS: 200000},
			}
			a.Store.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{job}})
			a.Store.Job("j-1").Items = items
			a.OpenJob("j-1")
			if searchReady {
				a.Store.Search.Album.Status = store.SearchReady
				a.Store.Search.Album.Album = client.Album{
					ID: "100", Title: "跡暖空", ArtistName: "MyGO!!!!!", DiscCount: 1, TrackCount: 2,
					Tracks: []client.AlbumTrack{
						{ID: "t-1", DiscNumber: 1, TrackNumber: 1, Name: "迷星叫", DurationMS: 200000},
						{ID: "t-2", DiscNumber: 1, TrackNumber: 2, Name: "碧天伴走", DurationMS: 200000},
					},
				}
			} else {
				a.Store.Search.Album.Status = store.SearchLoading
			}
			a.Sync()

			tt := ui.NewTester(a.View, 1280, 800)
			tt.SetScale(1)
			tt.SetDark(false)
			for range 20 {
				tt.Advance(50 * time.Millisecond)
			}
			img0 := cloneRGBAForTest(testImage(t, tt))

			// Apply a discrete snapshot jump: track 1 jumps 10% -> 90%, track 2 completes.
			a.Store.Job("j-1").Items = []domain.JobItem{
				{ID: "it-1", JobID: "j-1", Index: 1, Title: "迷星叫", AdamID: "t-1", Status: domain.ItemDownloading, Progress: domain.ItemProgress{Resolved: true, Download: 0.9}, DurationMS: 200000},
				{ID: "it-2", JobID: "j-1", Index: 2, Title: "碧天伴走", AdamID: "t-2", Status: domain.ItemCompleted, Progress: domain.ItemProgress{Resolved: true, Download: 1.0, Decrypt: 1.0}, DurationMS: 200000},
			}
			a.Store.Job("j-1").CompletedItems = 1
			a.Sync()

			tt.Advance(16 * time.Millisecond)
			img16 := cloneRGBAForTest(testImage(t, tt))
			tt.Advance(64 * time.Millisecond)
			img80 := cloneRGBAForTest(testImage(t, tt))
			for range 20 {
				tt.Advance(50 * time.Millisecond)
			}
			imgEnd := cloneRGBAForTest(testImage(t, tt))

			// Top album bar (hero band): must ease progressively across 16ms -> 80ms -> settled.
			albMid := countRegionDiff(img16, img80, 540, 1140, 280, 325)
			albTail := countRegionDiff(img80, imgEnd, 540, 1140, 280, 325)
			if albMid == 0 || albTail == 0 {
				t.Fatalf("top AlbumBar snapped instead of easing: 0->16=%d, 16->80=%d, 80->end=%d",
					countRegionDiff(img0, img16, 540, 1140, 280, 325), albMid, albTail)
			}

			// Track 2 stage bar (now completed, so no moving stripes confound pixels):
			// must continue easing across 16ms -> 80ms -> settled rather than snapping on frame 1.
			tr2Mid := countRegionDiff(img16, img80, 550, 900, 405, 460)
			tr2Tail := countRegionDiff(img80, imgEnd, 550, 900, 405, 460)
			if tr2Mid == 0 || tr2Tail == 0 {
				t.Fatalf("track StageBar snapped instead of easing: 0->16=%d, 16->80=%d, 80->end=%d",
					countRegionDiff(img0, img16, 550, 900, 405, 460), tr2Mid, tr2Tail)
			}
		})
	}

	t.Run("trayPanel", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		a, _ := newTestApp(remoteSettings())
		a.Theme = "light"
		a.PageMotion = true

		job := domain.Job{
			ID: "j-panel", Type: "album", Status: domain.JobRunning,
			Input:        "https://music.apple.com/jp/album/test/200",
			ResourceKind: domain.ResourceAlbum, ResourceID: "200",
			Title: "Panel Album", ArtistName: "MyGO!!!!!", Storefront: "jp",
			TotalItems: 2, CompletedItems: 0,
		}
		a.Store.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{job}})
		a.Store.Job("j-panel").Items = []domain.JobItem{
			{ID: "p-1", JobID: "j-panel", Index: 1, Status: domain.ItemDownloading, Progress: domain.ItemProgress{Resolved: true, Download: 0.1}},
			{ID: "p-2", JobID: "j-panel", Index: 2, Status: domain.ItemDownloading, Progress: domain.ItemProgress{Resolved: true, Download: 0.1}},
		}
		a.Sync()

		tt := ui.NewTester(a.Panel, PanelWidth, 420)
		tt.SetScale(1)
		tt.SetDark(false)
		for range 20 {
			tt.Advance(50 * time.Millisecond)
		}

		a.Store.Job("j-panel").Items = []domain.JobItem{
			{ID: "p-1", JobID: "j-panel", Index: 1, Status: domain.ItemCompleted, Progress: domain.ItemProgress{Resolved: true, Download: 1.0, Decrypt: 1.0}},
			{ID: "p-2", JobID: "j-panel", Index: 2, Status: domain.ItemDownloading, Progress: domain.ItemProgress{Resolved: true, Download: 0.9}},
		}
		a.Store.Job("j-panel").CompletedItems = 1
		a.Sync()

		tt.Advance(16 * time.Millisecond)
		img16 := cloneRGBAForTest(testImage(t, tt))
		tt.Advance(64 * time.Millisecond)
		img80 := cloneRGBAForTest(testImage(t, tt))
		for range 20 {
			tt.Advance(50 * time.Millisecond)
		}
		imgEnd := cloneRGBAForTest(testImage(t, tt))

		mid := countRegionDiff(img16, img80, 0, PanelWidth, 80, 220)
		tail := countRegionDiff(img80, imgEnd, 0, PanelWidth, 80, 220)
		if mid == 0 || tail == 0 {
			t.Fatalf("tray Panel AlbumBar snapped instead of easing: 16->80=%d, 80->end=%d", mid, tail)
		}
	})
}

// TestSettingsTogglesRetainAnimationOnStateChange verifies that toggling an
// account's LibrarySync switch or a webhook's Enabled switch animates the
// toggle smoothly across multiple frames instead of remounting the row and
// snapping on frame 1.
func TestSettingsTogglesRetainAnimationOnStateChange(t *testing.T) {
	t.Parallel()
	t.Run("accounts", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		a, tt := accountsSettings([]client.Account{
			{ID: "a1", Name: "a@icloud.com", Region: "us", Position: 0, Default: true, Enabled: true, LibrarySync: false, AppleLibrary: true, State: client.AccountActive},
		})
		a.Theme = "light"
		a.FlatBackdrop = true
		a.Sync()
		tt.SetScale(1)
		tt.SetDark(false)
		for range 15 {
			tt.Advance(40 * time.Millisecond)
		}
		box, ok := tt.Find("Auto-download for a@icloud.com · United States")
		if !ok {
			t.Fatalf("missing Library sync switch: %q", tt.Texts())
		}
		x0, y0 := max(0, int(box.X)-4), max(0, int(box.Y)-4)
		x1, y1 := min(1280, int(box.X+box.W)+4), min(800, int(box.Y+box.H)+4)

		a.Store.Server.Accounts[0].LibrarySync = true
		a.Sync()

		tt.Advance(16 * time.Millisecond)
		img16 := cloneRGBAForTest(testImage(t, tt))
		tt.Advance(64 * time.Millisecond)
		img80 := cloneRGBAForTest(testImage(t, tt))
		for range 15 {
			tt.Advance(40 * time.Millisecond)
		}
		imgEnd := cloneRGBAForTest(testImage(t, tt))

		mid := countRegionDiff(img16, img80, x0, x1, y0, y1)
		tail := countRegionDiff(img80, imgEnd, x0, x1, y0, y1)
		if mid == 0 || tail == 0 {
			t.Fatalf("account toggle snapped instead of animating: 16->80=%d, 80->end=%d", mid, tail)
		}
	})

	t.Run("hooks", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		a, _ := newTestApp(remoteSettings())
		a.Theme = "light"
		a.FlatBackdrop = true
		a.GoSettings("hooks")
		a.Store.Server.Read = time.Now()
		a.Store.Server.Hooks = &client.Hooks{
			Enabled: true,
			Entries: []client.HookEntry{
				{Name: "jellyfin", Type: "webhook", Preset: "jellyfin", Enabled: false, Events: []string{"job_completed"}},
			},
		}
		a.Store.Server.HookPresets = []client.HookPreset{{ID: "jellyfin", Name: "Jellyfin", Kind: "jellyfin"}}
		a.Sync()

		tt := ui.NewTester(a.View, 1280, 900)
		tt.SetScale(1)
		tt.SetDark(false)
		for range 15 {
			tt.Advance(40 * time.Millisecond)
		}
		box, ok := tt.Find("jellyfin on")
		if !ok {
			t.Fatalf("missing hook switch: %q", tt.Texts())
		}
		x0, y0 := max(0, int(box.X)-4), max(0, int(box.Y)-4)
		x1, y1 := min(1280, int(box.X+box.W)+4), min(900, int(box.Y+box.H)+4)

		a.Store.Server.Hooks.Entries[0].Enabled = true
		a.Sync()

		tt.Advance(16 * time.Millisecond)
		img16 := cloneRGBAForTest(testImage(t, tt))
		tt.Advance(64 * time.Millisecond)
		img80 := cloneRGBAForTest(testImage(t, tt))
		for range 15 {
			tt.Advance(40 * time.Millisecond)
		}
		imgEnd := cloneRGBAForTest(testImage(t, tt))

		mid := countRegionDiff(img16, img80, x0, x1, y0, y1)
		tail := countRegionDiff(img80, imgEnd, x0, x1, y0, y1)
		if mid == 0 || tail == 0 {
			t.Fatalf("hook toggle snapped instead of animating: 16->80=%d, 80->end=%d", mid, tail)
		}
	})
}

// TestAppleLibraryHoverRetainsFadeAcrossUnrelatedSync verifies that an Apple
// Library tile's hover add-button fade animation is not destroyed or reset when
// an unrelated Store revision (a.Sync / SSE tick) arrives mid-fade.
func TestAppleLibraryHoverRetainsFadeAcrossUnrelatedSync(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Theme = "light"
	a.FlatBackdrop = true
	a.Go(ScreenLibrary)
	l := &a.Store.Library
	l.AppleStatus = store.SearchReady
	l.Apple.Items = []domain.AppleLibraryItem{
		{
			ID: "l.100", CatalogID: "100",
			URL:  "https://music.apple.com/us/album/glass/100",
			Name: "Glass Weather", ArtistName: "MyGO!!!!!",
		},
	}
	a.Sync()

	tt := ui.NewTester(a.View, 1280, 800)
	tt.SetScale(1)
	tt.SetDark(false)
	for range 10 {
		tt.Advance(40 * time.Millisecond)
	}
	coverBox, ok := tt.Find("Glass Weather")
	if !ok {
		t.Fatalf("missing Apple library album tile: %q", tt.Texts())
	}
	// Hover over the tile cover box.
	tt.MoveTo(ui.Point{X: coverBox.X + coverBox.W/2, Y: coverBox.Y + coverBox.H/2})
	// Advance partway through the 120ms hover fade-in.
	tt.Advance(32 * time.Millisecond)
	btnBox, ok := tt.Find("Download Glass Weather")
	if !ok {
		t.Fatalf("expected Download button to appear during hover fade: %q", tt.Texts())
	}
	x0, y0 := max(0, int(btnBox.X)-4), max(0, int(btnBox.Y)-4)
	x1, y1 := min(1280, int(btnBox.X+btnBox.W)+4), min(800, int(btnBox.Y+btnBox.H)+4)

	// Trigger an unrelated revision bump (simulating a background SSE tick)
	// mid-fade. If appleControl were still rebuilt on every a.sig.rev tick,
	// shownOp would recreate at 1.0 (snapping immediately with 0 diff to end).
	a.Sync()
	tt.Advance(16 * time.Millisecond)
	imgMid := cloneRGBAForTest(testImage(t, tt))
	for range 10 {
		tt.Advance(30 * time.Millisecond)
	}
	imgEnd := cloneRGBAForTest(testImage(t, tt))

	tail := countRegionDiff(imgMid, imgEnd, x0, x1, y0, y1)
	if tail == 0 {
		t.Fatalf("Apple library hover button snapped on unrelated a.Sync() mid-fade (mid->end diff = 0)")
	}
}

func checkHeroWall(t *testing.T, wall []flightWall, first, second string, frame int) {
	t.Helper()
	if len(wall) != 2 {
		t.Fatalf("frame %d: got %d recent covers, want 2", frame, len(wall))
	}
	if a, b := wall[0].id, wall[1].id; !(a == first && b == second || a == second && b == first) {
		t.Fatalf("frame %d: recent covers %q and %q, want %q and %q", frame, a, b, first, second)
	}
	for _, w := range wall {
		if w.box.W <= 0 || w.box.H <= 0 {
			t.Fatalf("frame %d: recent cover %q has invalid bounds %v", frame, w.id, w.box)
		}
	}
}

// TestQueueHeroCloseFlightHasNoGhostWallAndMorphsFromFrameZero verifies that
// closing an album opened from the queue hero:
//  1. Never leaks duplicate f.wall entries or captures zero-size unlaid-out
//     recent-wall bounds (which pinned a rogue cover in the top-left corner).
//  2. Waits for the remounted queue hero's source bounds before launching the
//     close spring so title and artist morph smoothly from the very first
//     moving frame (q < 1) instead of snapping mid-flight.
func TestQueueHeroCloseFlightHasNoGhostWallAndMorphsFromFrameZero(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Theme = "light"
	a.PageMotion = true
	a.FlatBackdrop = true

	now := time.Now()
	t1, t2, t3 := now.Add(-1*time.Minute), now.Add(-2*time.Minute), now.Add(-3*time.Minute)
	hero := domain.Job{
		ID: "j-hero", Type: "album", Status: domain.JobCompleted,
		ResourceKind: domain.ResourceAlbum, ResourceID: "1001",
		Title: "致並跡", ArtistName: "MyGO!!!!!", Storefront: "cn",
		ArtworkBgColor: "30b040",
		TotalItems:     10, CompletedItems: 10, CreatedAt: t1, UpdatedAt: t1, FinishedAt: &t1,
	}
	r1 := domain.Job{
		ID: "j-r1", Type: "album", Status: domain.JobCompleted,
		ResourceKind: domain.ResourceAlbum, ResourceID: "1002",
		Title: "跡暖空", ArtistName: "MyGO!!!!!", Storefront: "cn",
		ArtworkBgColor: "e02020",
		TotalItems:     12, CompletedItems: 12, CreatedAt: t2, UpdatedAt: t2, FinishedAt: &t2,
	}
	r2 := domain.Job{
		ID: "j-r2", Type: "album", Status: domain.JobCompleted,
		ResourceKind: domain.ResourceAlbum, ResourceID: "1003",
		Title: "迷跡波", ArtistName: "MyGO!!!!!", Storefront: "cn",
		ArtworkBgColor: "e02020",
		TotalItems:     13, CompletedItems: 13, CreatedAt: t3, UpdatedAt: t3, FinishedAt: &t3,
	}
	a.Screen = ScreenQueue
	a.Store.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Completed: 3, Total: 3},
		Downloads:    []domain.Job{hero, r1, r2},
	})
	a.Sync()

	tt := ui.NewTester(a.View, 1280, 900)
	tt.SetScale(1)
	tt.SetDark(false)
	for range 12 {
		tt.Advance(40 * time.Millisecond)
	}

	// Open the album from the queue hero and settle at q == 1.
	a.openingFrom(heroFrom(a.Store.Job(hero.ID)))
	a.OpenJob(hero.ID)
	a.Sync()
	for range 40 {
		tt.Advance(25 * time.Millisecond)
		if !a.fly.moving && a.fly.q == 1 {
			break
		}
	}
	if a.Screen != ScreenAlbum || a.Store.DetailID != hero.ID || a.fly.moving || a.fly.q != 1 {
		t.Fatalf("hero did not settle on album: screen=%v job=%q q=%.3f moving=%v", a.Screen, a.Store.DetailID, a.fly.q, a.fly.moving)
	}

	// Close back to Queue and inspect every frame until landed.
	a.Back()
	a.Sync()
	tt.Frame()

	sawFirstMoving := false
	var corners []*image.RGBA
	for step := range 60 {
		tt.Advance(16 * time.Millisecond)
		if a.fly.moving {
			checkHeroWall(t, a.fly.wall, r1.ID, r2.ID, step)
		}
		if a.fly.moving && a.fly.q < 1 && !sawFirstMoving {
			sawFirstMoving = true
			if a.fly.paired[partTitle] != morphs || a.fly.paired[partArtist] != morphs {
				t.Fatalf("step %d (first close frame q=%.3f): expected title/artist to morph from frame 0, got title=%v artist=%v",
					step, a.fly.q, a.fly.paired[partTitle], a.fly.paired[partArtist])
			}
		}
		if a.fly.moving && a.fly.main.W > 0 {
			mx, my := int(a.fly.main.X), int(a.fly.main.Y)
			corners = append(corners, captureForPixelCheck(t, tt, image.Rect(mx, my, mx+45, my+45)))
		}
		if !a.fly.moving && a.fly.q == 0 {
			break
		}
	}
	if !sawFirstMoving || len(corners) == 0 {
		t.Fatal("missing moving close frame with a laid-out main panel")
	}
	if a.Screen != ScreenQueue || a.fly.moving || a.fly.q != 0 || len(a.fly.wall) != 0 {
		t.Fatalf("close did not settle on Queue: screen=%v moving=%v q=%.3f wall=%d", a.Screen, a.fly.moving, a.fly.q, len(a.fly.wall))
	}
	t.Run("corner-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		for i, img := range corners {
			r := img.Bounds()
			if red := countRedPixels(img, r.Min.X, r.Max.X, r.Min.Y, r.Max.Y); red > 0 {
				t.Fatalf("close frame %d: %d rogue red cover pixels in %v", i, red, r)
			}
		}
	})
}

// TestQueueHeroOpenFlightRecentWallHasNoOneFrameBlink verifies that opening an
// album from the queue hero populates f.wall on the exact frame f.ready flips
// true, so latest.go never hides the real recent-wall covers for a frame before
// flightCopies renders their replacement copies.
func TestQueueHeroOpenFlightRecentWallHasNoOneFrameBlink(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Theme = "light"
	a.PageMotion = true
	a.FlatBackdrop = true

	now := time.Now()
	t1, t2, t3 := now.Add(-1*time.Minute), now.Add(-2*time.Minute), now.Add(-3*time.Minute)
	hero := domain.Job{
		ID: "j-hero", Type: "album", Status: domain.JobCompleted,
		ResourceKind: domain.ResourceAlbum, ResourceID: "1001",
		Title: "致並跡", ArtistName: "MyGO!!!!!", Storefront: "cn",
		ArtworkBgColor: "30b040",
		TotalItems:     10, CompletedItems: 10, CreatedAt: t1, UpdatedAt: t1, FinishedAt: &t1,
	}
	r1 := domain.Job{
		ID: "j-r1", Type: "album", Status: domain.JobCompleted,
		ResourceKind: domain.ResourceAlbum, ResourceID: "1002",
		Title: "跡暖空", ArtistName: "MyGO!!!!!", Storefront: "cn",
		ArtworkBgColor: "e02020",
		TotalItems:     12, CompletedItems: 12, CreatedAt: t2, UpdatedAt: t2, FinishedAt: &t2,
	}
	r2 := domain.Job{
		ID: "j-r2", Type: "album", Status: domain.JobCompleted,
		ResourceKind: domain.ResourceAlbum, ResourceID: "1003",
		Title: "迷跡波", ArtistName: "MyGO!!!!!", Storefront: "cn",
		ArtworkBgColor: "e02020",
		TotalItems:     13, CompletedItems: 13, CreatedAt: t3, UpdatedAt: t3, FinishedAt: &t3,
	}
	a.Screen = ScreenQueue
	a.Store.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Completed: 3, Total: 3},
		Downloads:    []domain.Job{hero, r1, r2},
	})
	a.Sync()

	tt := ui.NewTester(a.View, 1280, 900)
	tt.SetScale(1)
	tt.SetDark(false)
	for range 12 {
		tt.Advance(40 * time.Millisecond)
	}
	if len(a.fly.wallRegs) < 2 {
		t.Fatalf("expected 2 recent wall cover registrations, got %d", len(a.fly.wallRegs))
	}
	wallBox := a.fly.wallRegs[0].el.Bounds()
	if wallBox.W <= 0 || wallBox.H <= 0 {
		t.Fatalf("invalid recent wall cover box: %+v", wallBox)
	}
	x0, y0 := int(wallBox.X+4), int(wallBox.Y+4)
	x1, y1 := int(wallBox.X+wallBox.W-4), int(wallBox.Y+wallBox.H+wallDrop)
	region := image.Rect(x0, y0, x1, y1)
	before := captureForPixelCheck(t, tt, region)

	a.openingFrom(heroFrom(a.Store.Job(hero.ID)))
	a.OpenJob(hero.ID)
	a.Sync()

	var early []*image.RGBA
	sawEarlyMotion := false
	for frame := range 8 {
		tt.Frame()
		if a.fly.ready && a.fly.moving {
			checkHeroWall(t, a.fly.wall, r1.ID, r2.ID, frame)
			if a.fly.q > 0 && a.fly.q < 0.15 {
				sawEarlyMotion = true
			}
		}
		if a.fly.q < 0.15 {
			early = append(early, captureForPixelCheck(t, tt, region))
		}
	}
	if !sawEarlyMotion || a.Screen != ScreenAlbum || a.Store.DetailID != hero.ID {
		t.Fatalf("no early flight into hero album: screen=%v job=%q q=%.3f", a.Screen, a.Store.DetailID, a.fly.q)
	}
	t.Run("recent-wall-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		if countRedPixels(before, x0, x1, y0, y1) == 0 {
			t.Fatalf("no visible red recent cover before open in %v", region)
		}
		for i, img := range early {
			if countRedPixels(img, x0, x1, y0, y1) == 0 {
				t.Fatalf("frame %d: recent cover blinked blank in %v", i, region)
			}
		}
	})
}

// TestQueueHeroCloseFlightKeepsRecentCoversVisibleWithReduceMotion verifies
// that when Reduce Motion is active (f.still == true), evaluateFlightParts
// skips flightWall copies and latestWall keeps the real recent covers visible
// during the fade-out instead of hiding them.
func TestQueueHeroCloseFlightKeepsRecentCoversVisibleWithReduceMotion(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Theme = "light"
	a.PageMotion = true
	a.FlatBackdrop = true

	now := time.Now()
	t1, t2 := now.Add(-1*time.Minute), now.Add(-2*time.Minute)
	hero := domain.Job{
		ID: "j-hero", Type: "album", Status: domain.JobCompleted,
		ResourceKind: domain.ResourceAlbum, ResourceID: "1001",
		Title: "致並跡", ArtistName: "MyGO!!!!!", Storefront: "cn",
		ArtworkBgColor: "30b040",
		TotalItems:     10, CompletedItems: 10, CreatedAt: t1, UpdatedAt: t1, FinishedAt: &t1,
	}
	r1 := domain.Job{
		ID: "j-r1", Type: "album", Status: domain.JobCompleted,
		ResourceKind: domain.ResourceAlbum, ResourceID: "1002",
		Title: "跡暖空", ArtistName: "MyGO!!!!!", Storefront: "cn",
		ArtworkBgColor: "e02020",
		TotalItems:     12, CompletedItems: 12, CreatedAt: t2, UpdatedAt: t2, FinishedAt: &t2,
	}
	a.Screen = ScreenQueue
	a.Store.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Completed: 2, Total: 2},
		Downloads:    []domain.Job{hero, r1},
	})
	a.Sync()

	tt := stillTester(a.View, 1280, 900)
	tt.SetScale(1)
	tt.SetDark(false)
	tt.Advance(200 * time.Millisecond)

	if len(a.fly.wallRegs) == 0 {
		t.Fatal("expected recent wall cover registration on queue")
	}
	wallBox := a.fly.wallRegs[0].el.Bounds()
	if wallBox.W <= 0 || wallBox.H <= 0 {
		t.Fatalf("invalid recent wall cover box: %+v", wallBox)
	}

	a.openingFrom(heroFrom(a.Store.Job(hero.ID)))
	a.OpenJob(hero.ID)
	a.Sync()
	for range 12 {
		tt.Advance(25 * time.Millisecond)
		if !a.fly.moving && a.fly.q == 1 {
			break
		}
	}

	a.Back()
	a.Sync()
	tt.Frame()

	checkedMidFade := false
	for range 20 {
		tt.Advance(16 * time.Millisecond)
		if a.fly.moving && a.fly.still && a.fly.q > 0.05 && a.fly.q < 0.35 {
			if len(a.fly.wall) != 0 {
				t.Fatalf("expected no flightWall copies under Reduce Motion, got %d", len(a.fly.wall))
			}
			x0, y0 := int(wallBox.X+4), int(wallBox.Y+4)
			x1, y1 := int(wallBox.X+wallBox.W-4), int(wallBox.Y+wallBox.H-4)
			if red := redInRegion(t, tt, x0, x1, y0, y1); red == 0 {
				t.Fatalf("recent wall cover vanished during Reduce Motion close fade (q=%.3f) in [%d,%d)x[%d,%d)",
					a.fly.q, x0, x1, y0, y1)
			}
			checkedMidFade = true
			break
		}
	}
	if !checkedMidFade {
		t.Fatalf("did not observe Reduce Motion close mid-fade (q=%.3f moving=%v still=%v)", a.fly.q, a.fly.moving, a.fly.still)
	}
}

// TestAlbumGrowBadgeGlassKeepsCoverBackdropDuringFlight reproduces the dark-gray
// flash on a search tile's Hi-Res glass badge during album grow open/close
// flights. Wrapping the flying badge in an offscreen Element.Blur layer clears
// its canvas to transparent black, starving glass.Glass{} of the cover pixels
// behind it (light-mode glass maps black to ~54% luminance, ~138/255; dark-mode
// glass maps black to ~15%, ~38/255).
func TestAlbumGrowBadgeGlassKeepsCoverBackdropDuringFlight(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		theme       string
		dark        bool
		minRestLuma int
		maxDrop     int
	}{
		{name: "light", theme: "light", dark: false, minRestLuma: 210, maxDrop: 25},
		{name: "dark", theme: "dark", dark: true, minRestLuma: 105, maxDrop: 25},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ui.TakeTurn(t)
			a, _ := newTestApp(remoteSettings())
			a.Theme = tc.theme
			a.PageMotion = true
			a.FlatBackdrop = true

			alb := client.SearchHit{
				Type: "album", ID: "alb-glass-1", Name: "迷跡波", ArtistName: "MyGO!!!!!",
				URL: "https://music.apple.com/cn/album/meisekiha/alb-glass-1",
				// Pure-white cover so glass over the cover renders bright (~255
				// in light mode, ~130 in dark mode), whereas glass rendered into
				// an isolated transparent-black Blur layer drops sharply (~138 in
				// light mode, ~38 in dark mode).
				ArtworkBgColor: "ffffff",
				AudioTraits:    []string{"hi-res-lossless"},
			}
			a.Screen = ScreenHome
			a.Store.SetOmniText("mygo")
			a.Store.WantSearch("mygo")
			a.Store.Search.Status = store.SearchReady
			a.Store.Search.Result = &client.SearchResult{
				Albums: &client.HitGroup{Items: []client.SearchHit{alb}},
			}
			a.Sync()

			tt := ui.NewTester(a.View, 1280, 800)
			tt.SetScale(1)
			tt.SetDark(tc.dark)
			tt.Advance(200 * time.Millisecond)

			from := "hit:" + a.hitKey(alb)
			var coverBox, badgeBox ui.Rect
			for _, reg := range a.fly.sources {
				if reg.part == partCover && reg.from == from && reg.el.Valid() {
					coverBox = reg.el.Bounds()
					break
				}
			}
			for _, reg := range a.fly.badges {
				if reg.part == partHint && reg.from == from && reg.el.Valid() {
					badgeBox = reg.el.Bounds()
					break
				}
			}
			if coverBox.W <= 0 || badgeBox.W <= 0 {
				t.Fatalf("missing source cover/badge bounds: cover=%+v badge=%+v", coverBox, badgeBox)
			}

			// Measure the 75th-percentile luminance inside a badge rect so text
			// glyphs do not dominate the reading of the glass pill surface itself.
			pillLumaP75 := func(img *image.RGBA, r ui.Rect) int {
				b := img.Bounds()
				x0 := max(b.Min.X, int(r.X)+2)
				x1 := min(b.Max.X, int(r.X+r.W)-2)
				y0 := max(b.Min.Y, int(r.Y)+2)
				y1 := min(b.Max.Y, int(r.Y+r.H)-2)
				var vals []int
				for y := y0; y < y1; y++ {
					for x := x0; x < x1; x++ {
						off := img.PixOffset(x, y)
						l := (2126*int(img.Pix[off]) + 7152*int(img.Pix[off+1]) + 722*int(img.Pix[off+2])) / 10000
						vals = append(vals, l)
					}
				}
				if len(vals) == 0 {
					return -1
				}
				for i := 1; i < len(vals); i++ {
					v := vals[i]
					j := i - 1
					for j >= 0 && vals[j] > v {
						vals[j+1] = vals[j]
						j--
					}
					vals[j+1] = v
				}
				return vals[(len(vals)*3)/4]
			}

			badgeRectAt := func(f *flight) ui.Rect {
				t := f.lead()
				atX := textmorph.Lerp(coverBox.X, f.cover.X, t)
				atY := textmorph.Lerp(coverBox.Y, f.cover.Y, t)
				atH := textmorph.Lerp(coverBox.H, f.cover.H, t)
				return ui.Rect{
					X: atX + badgeBox.X - coverBox.X,
					Y: atY + atH - (coverBox.Y + coverBox.H - badgeBox.Y),
					W: badgeBox.W,
					H: badgeBox.H,
				}
			}

			restLuma := pillLumaP75(testImage(t, tt), badgeBox)
			if restLuma < tc.minRestLuma {
				t.Fatalf("expected bright glass badge over white cover at rest, got p75 luma=%d (want >= %d)", restLuma, tc.minRestLuma)
			}

			// Open album from search tile and inspect every early mid-flight frame
			// while the flying quality badge is still visible (0.01 < q < 0.22).
			a.openingFrom(from)
			a.OpenAlbum(alb)
			a.Store.Search.Album.Status = store.SearchReady
			a.Store.Search.Album.Album = client.Album{
				ID: "alb-glass-1", Title: "迷跡波", ArtistName: "MyGO!!!!!", ArtworkBgColor: "ffffff",
				Tracks: []client.AlbumTrack{{ID: "t1", TrackNumber: 1, Name: "Track 1", DurationMS: 200000}},
			}
			a.Sync()

			openSamples := 0
			for range 25 {
				tt.Advance(4 * time.Millisecond)
				f := &a.fly
				if f.moving && f.ready && f.q > 0.01 && f.q < 0.22 {
					gotLuma := pillLumaP75(testImage(t, tt), badgeRectAt(f))
					if gotLuma < restLuma-tc.maxDrop {
						t.Fatalf("open mid-flight (q=%.3f): glass badge darkened to p75 luma=%d (rest=%d)",
							f.q, gotLuma, restLuma)
					}
					openSamples++
				}
			}
			if openSamples == 0 {
				t.Fatalf("never observed open mid-flight badge window (q=%.3f moving=%v ready=%v)", a.fly.q, a.fly.moving, a.fly.ready)
			}

			// Settle at destination.
			for range 25 {
				tt.Advance(40 * time.Millisecond)
				if !a.fly.moving && a.fly.q == 1 {
					break
				}
			}
			if a.fly.moving || a.fly.q != 1 {
				t.Fatalf("open flight did not settle: moving=%v q=%.3f", a.fly.moving, a.fly.q)
			}

			// Press Back and inspect every late close mid-flight frame right before
			// landing (0.005 < q < 0.22) where the badge fades back in over the
			// shrinking cover.
			a.Back()
			closeSamples := 0
			for range 90 {
				tt.Advance(8 * time.Millisecond)
				f := &a.fly
				if f.moving && f.q > 0.005 && f.q < 0.22 {
					gotLuma := pillLumaP75(testImage(t, tt), badgeRectAt(f))
					if gotLuma < restLuma-tc.maxDrop {
						t.Fatalf("close mid-flight (q=%.3f): glass badge darkened to p75 luma=%d (rest=%d)",
							f.q, gotLuma, restLuma)
					}
					closeSamples++
				}
			}
			if closeSamples == 0 {
				t.Fatalf("never observed close mid-flight badge window (q=%.3f moving=%v)", a.fly.q, a.fly.moving)
			}

			// Settle back on home and confirm rest luminance still matches.
			for range 30 {
				tt.Advance(40 * time.Millisecond)
				if !a.fly.moving {
					break
				}
			}
			landedLuma := pillLumaP75(testImage(t, tt), badgeBox)
			if landedLuma < tc.minRestLuma {
				t.Fatalf("expected bright glass badge after landing, got p75 luma=%d (want >= %d)", landedLuma, tc.minRestLuma)
			}
		})
	}
}

type staticArtRT struct{ data []byte }

func (rt staticArtRT) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"image/png"}},
		Body:       io.NopCloser(bytes.NewReader(rt.data)),
	}, nil
}

func regionMAD(t testing.TB, aImg, bImg *image.RGBA, x0, x1, y0, y1 int) (mad float64, maxDiff int) {
	t.Helper()
	b := aImg.Bounds().Intersect(bImg.Bounds())
	if x0 >= x1 || y0 >= y1 || image.Rect(x0, y0, x1, y1).Intersect(b).Empty() {
		t.Fatalf("no pixels to compare at (%d,%d)-(%d,%d) inside %v and %v", x0, y0, x1, y1, aImg.Bounds(), bImg.Bounds())
	}
	x0 = max(x0, b.Min.X)
	x1 = min(x1, b.Max.X)
	y0 = max(y0, b.Min.Y)
	y1 = min(y1, b.Max.Y)
	var sum, count int64
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			oa, ob := aImg.PixOffset(x, y), bImg.PixOffset(x, y)
			for c := range 3 {
				d := int(aImg.Pix[oa+c]) - int(bImg.Pix[ob+c])
				if d < 0 {
					d = -d
				}
				sum += int64(d)
				if d > maxDiff {
					maxDiff = d
				}
			}
			count += 3
		}
	}
	return float64(sum) / float64(count), maxDiff
}

// Wait for the mounted tile and the detail cover. Get can return a
// smaller preview while the requested bucket is still being decoded.
func waitSearchCover(t *testing.T, a *App, tt *ui.Tester, hit client.SearchHit, posts <-chan func()) {
	t.Helper()
	from := "hit:" + a.hitKey(hit)
	var tile int
	for _, reg := range a.fly.sources {
		if reg.part == partCover && reg.from == from && reg.el.Valid() {
			tile = a.tileArtPixels(a.uiCtx(), reg.el.Bounds().W)
			break
		}
	}
	if tile <= 0 {
		t.Fatalf("no mounted source cover for %q", from)
	}
	const detail = 2 * pageCover
	a.Art.Get(hit.ArtworkURL, detail)
	deadline := time.After(2 * time.Second)
	for a.Art.Peek(hit.ArtworkURL, tile) == nil || a.Art.Peek(hit.ArtworkURL, detail) == nil {
		select {
		case fn := <-posts:
			fn()
			a.Sync()
			tt.Frame()
		case <-deadline:
			t.Fatalf("timed out waiting for tile (%d) and detail (%d) covers", tile, detail)
		}
	}
}

// TestSearchCoverGrowCloseLandingHasNoBorderShrinkOrWhiteTail reproduces the
// light-mode search-tile close landing jump and stall:
//  1. Applying BorderWidth(1) to the outer cover box shrank the inner artwork
//     by 2 DIP via border-box sizing, exposing Placeholder and shrinking the
//     artwork radially on handoff.
//  2. Targeting q=0 instead of -growPast lingered in an asymptotic spring tail
//     while the blank growSurface still protruded past the cover and snapped
//     away on settlement.
func TestSearchCoverGrowCloseLandingHasNoBorderShrinkOrWhiteTail(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// Encode a solid red artwork PNG distinct from the blue Placeholder so any
	// border-box inset immediately shows up as a shrunken red rect + blue halo.
	artImg := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			artImg.SetRGBA(x, y, color.RGBA{R: 220, G: 36, B: 36, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, artImg); err != nil {
		t.Fatalf("encode test artwork: %v", err)
	}

	a, _ := newTestApp(remoteSettings())
	a.Theme = "light"
	a.PageMotion = true
	a.FlatBackdrop = true
	artPost := make(chan func(), 16)
	a.Art = artwork.NewWith(func(fn func()) {
		artPost <- fn
	}, staticArtRT{data: pngBuf.Bytes()})

	const artURL = "https://art.test/cover/{w}x{h}bb.png"
	alb := client.SearchHit{
		Type: "album", ID: "alb-land-1", Name: "迷跡波", ArtistName: "MyGO!!!!!",
		URL:            "https://music.apple.com/cn/album/meisekiha/alb-land-1",
		ArtworkURL:     artURL,
		ArtworkBgColor: "0040e0",
	}
	a.Screen = ScreenHome
	a.Store.SetOmniText("mygo")
	a.Store.WantSearch("mygo")
	a.Store.Search.Status = store.SearchReady
	a.Store.Search.Result = &client.SearchResult{
		Albums: &client.HitGroup{Items: []client.SearchHit{alb}},
	}
	a.Sync()

	tt := ui.NewTester(a.View, 1280, 800)
	tt.SetScale(1)
	tt.SetDark(false)
	// Mount the source tile before waiting for its cover.
	tt.Frame()
	waitSearchCover(t, a, tt, alb, artPost)
	a.Sync()
	for range 6 {
		tt.Advance(25 * time.Millisecond)
	}

	from := "hit:" + a.hitKey(alb)
	var srcRect ui.Rect
	for _, reg := range a.fly.sources {
		if reg.part == partCover && reg.from == from && reg.el.Valid() {
			srcRect = reg.el.Bounds()
			break
		}
	}
	if srcRect.W <= 0 {
		t.Fatalf("missing source cover for %q", from)
	}

	// Verify rest artwork fills the entire cover box (not inset by 1 DIP on
	// each side from outer border-box BorderWidth(1)).
	restImg := cloneRGBAForTest(testImage(t, tt))
	sx0, sy0 := int(srcRect.X), int(srcRect.Y)
	sx1, sy1 := int(srcRect.X+srcRect.W), int(srcRect.Y+srcRect.H)
	restRed, ok := findRedBoundingBox(restImg, sx0-4, sx1+4, sy0-4, sy1+4)
	if !ok {
		t.Fatal("rest cover artwork not visible")
	}
	if math.Abs(float64(restRed.W-srcRect.W)) > 1 {
		t.Fatalf("rest cover artwork shrank inside border-box: redW=%.1f, want %.1f (src=%+v)", restRed.W, srcRect.W, srcRect)
	}

	// Open the album and settle at q == 1.
	a.openingFrom(from)
	a.OpenAlbum(alb)
	a.Store.Search.Album.Status = store.SearchReady
	a.Store.Search.Album.Album = client.Album{
		ID: "alb-land-1", Title: "迷跡波", ArtistName: "MyGO!!!!!",
		ArtworkURL: artURL, ArtworkBgColor: "0040e0",
		Tracks: []client.AlbumTrack{{ID: "t1", TrackNumber: 1, Name: "Track 1", DurationMS: 200000}},
	}
	a.Sync()
	for range 25 {
		tt.Advance(40 * time.Millisecond)
		if !a.fly.moving && a.fly.q == 1 {
			break
		}
	}
	if a.fly.moving || a.fly.q != 1 {
		t.Fatalf("open flight did not settle: moving=%v q=%.3f", a.fly.moving, a.fly.q)
	}

	// Press Back and step at 60fps until settled, tracking tail stall frames,
	// growSurface margin tightness, and final handoff jump.
	a.Back()
	a.Sync()
	tt.Frame()

	tailFrames := 0
	var lastMovingImg *image.RGBA
	var lastMovingGrowW, lastMovingCovW float32
	for range 60 {
		tt.Advance(16 * time.Millisecond)
		f := &a.fly
		if f.moving {
			if f.q > 0 && f.q < 0.02 {
				tailFrames++
			}
			if f.q < 0.15 {
				lastMovingImg = cloneRGBAForTest(testImage(t, tt))
			}
			lastMovingGrowW = f.growRect.W
			lastMovingCovW = textmorph.Lerp(srcRect.W, f.cover.W, f.lead())
		} else if f.q == 0 {
			break
		}
	}
	if a.fly.moving || a.fly.q != 0 {
		t.Fatalf("close flight did not settle: moving=%v q=%.3f", a.fly.moving, a.fly.q)
	}
	if lastMovingImg == nil {
		t.Fatal("expected at least one late moving close frame (q < 0.15)")
	}
	if tailFrames > 2 {
		t.Fatalf("close spring stalled in asymptotic tail: %d frames with 0 < q < 0.02 (want <= 2)", tailFrames)
	}
	if margin := lastMovingGrowW - lastMovingCovW; margin > 4 {
		t.Fatalf("protruding blank growSurface on last close frame: growW=%.2f covW=%.2f (margin=%.2f > 4)",
			lastMovingGrowW, lastMovingCovW, margin)
	}

	// Verify the final flying frame hands off to the rest tile without any
	// border-box radial shrink jump on the cover artwork.
	landedImg := cloneRGBAForTest(testImage(t, tt))
	lastRed, ok := findRedBoundingBox(lastMovingImg, sx0-16, sx1+16, sy0-16, sy1+16)
	if !ok {
		t.Fatal("last moving frame cover artwork not visible")
	}
	landedRed, ok := findRedBoundingBox(landedImg, sx0-4, sx1+4, sy0-4, sy1+4)
	if !ok {
		t.Fatal("landed cover artwork not visible")
	}
	if shrink := lastRed.W - landedRed.W; shrink > 1.5 || shrink < -1 {
		t.Fatalf("cover artwork jumped radially on landing handoff: lastMovingW=%.1f -> landedW=%.1f (delta=%.1f)",
			lastRed.W, landedRed.W, shrink)
	}
}

// Keep a mounted wall cover subscribed to its artwork, without looking up
// that artwork again on every tick of another cover's flight.
func TestWallCoverIgnoresUnrelatedFlight(t *testing.T) {
	// Observe the real artwork key function. This test owns the package hook.
	ui.TakeTurn(t)
	key := artKey
	defer func() { artKey = key }()
	var seen string
	artKey = func(template string, px int) (string, int) {
		seen = template
		return key(template, px)
	}
	a, _ := newTestApp(remoteSettings())
	a.Art = nil
	a.ensureSignals()
	item := ui.NewStore(wallJobSnap{ID: "tile", ArtworkURL: "first"})
	tt := ui.NewTester(func() { a.wallCover(item, wallTile) }, 160, 100)
	defer tt.Close()
	tt.Frame()
	if seen != "first" {
		t.Fatal("missing initial artwork lookup")
	}
	seen = ""
	a.fly.moving, a.fly.from = true, "wall:another"
	bumpSignal(a.sig.fly)
	tt.Frame()
	if seen != "" {
		t.Fatal("an unrelated flight recomputed the wall artwork key")
	}
	item.Update(func(s *wallJobSnap) { s.ArtworkURL = "replacement" })
	tt.Frame()
	if seen != "replacement" {
		t.Fatal("stale artwork after an in-place queue update")
	}
}
