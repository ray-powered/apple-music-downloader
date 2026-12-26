package ui

import (
	"fmt"
	"image"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/internal/client"
)

func searchMotionFixture(t *testing.T) (*App, *ui.Tester, []client.SearchHit, []client.SearchHit) {
	t.Helper()
	a, _ := newTestApp(remoteSettings())
	a.Theme = "dark"
	a.PageMotion = true
	a.FlatBackdrop = true
	a.EdgeFades = false
	a.Screen = ScreenHome

	albums := make([]client.SearchHit, 6)
	for i := range albums {
		albums[i] = client.SearchHit{
			Type:        "album",
			ID:          fmt.Sprintf("alb-%d", i+1),
			Name:        fmt.Sprintf("Album Motion %d", i+1),
			ArtistName:  "MyGO!!!!!",
			ReleaseDate: "2024",
			URL:         fmt.Sprintf("https://music.apple.com/jp/album/a/%d", i+1),
			AudioTraits: []string{"lossless"},
			TrackCount:  3,
		}
	}
	songs := make([]client.SearchHit, 8)
	for i := range songs {
		songs[i] = client.SearchHit{
			Type:       "song",
			ID:         fmt.Sprintf("song-%d", i+1),
			Name:       fmt.Sprintf("Song Motion %d", i+1),
			ArtistName: "MyGO!!!!!",
			AlbumName:  "Album Motion 1",
			DurationMS: 210_000,
			URL:        fmt.Sprintf("https://music.apple.com/jp/song/s/%d", i+1),
		}
	}
	artists := []client.SearchHit{
		{Type: "artist", ID: "ar-1", Name: "Artist Motion 1", URL: "https://music.apple.com/jp/artist/1"},
		{Type: "artist", ID: "ar-2", Name: "Artist Motion 2", URL: "https://music.apple.com/jp/artist/2"},
		{Type: "artist", ID: "ar-3", Name: "Artist Motion 3", URL: "https://music.apple.com/jp/artist/3"},
	}

	s := a.Store
	s.SetOmniText("mygo")
	s.WantSearch("mygo")
	s.Search.Term = "mygo"
	s.Search.Status = store.SearchReady
	s.Search.Err = ""
	s.Search.Stale = false
	s.Search.Result = &client.SearchResult{
		Albums:  &client.HitGroup{Items: albums, NextOffset: 0},
		Songs:   &client.HitGroup{Items: songs, NextOffset: 0},
		Artists: &client.HitGroup{Items: artists, NextOffset: 0},
	}

	tt := ui.NewTester(a.View, 1280, 800)
	tt.SetScale(1)
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	return a, tt, albums, songs
}

// rectMeanAbsDiff returns the mean per-channel RGB difference (0..255)
// between a and b over r, clamped to both images' bounds.
func rectMeanAbsDiff(t testing.TB, a, b *image.RGBA, r ui.Rect) float64 {
	t.Helper()
	mean, _ := regionMAD(t, a, b, int(math.Floor(float64(r.X))), int(math.Ceil(float64(r.X+r.W))),
		int(math.Floor(float64(r.Y))), int(math.Ceil(float64(r.Y+r.H))))
	return mean
}

func assertTilesOneRowNoOverlap(t *testing.T, tt *ui.Tester, names []string, stage string) {
	t.Helper()
	if len(names) == 0 {
		return
	}
	var rects []ui.Rect
	for _, name := range names {
		r, ok := tt.Find(name)
		if !ok {
			t.Fatalf("%s: missing tile %q (texts=%q)", stage, name, tt.Texts())
		}
		rects = append(rects, r)
	}
	rowY := rects[0].Y
	for i := 1; i < len(rects); i++ {
		if math.Abs(float64(rects[i].Y-rowY)) > 1.5 {
			t.Fatalf("%s: tile %q wrapped onto another row (y=%.1f vs row0=%.1f)", stage, names[i], rects[i].Y, rowY)
		}
		if rects[i-1].X+rects[i-1].W > rects[i].X+1.5 {
			t.Fatalf("%s: tiles %q and %q overlap horizontally (prev right=%.1f > next left=%.1f)",
				stage, names[i-1], names[i], rects[i-1].X+rects[i-1].W, rects[i].X)
		}
	}
}

// Regression test for Overview <-> single-group vs single-group <-> single-group
// search tab transitions:
//   - Overview <-> Albums keeps identical 5-column tile width and X alignment
//     (no snug column-count jump or ScaleContent text/badge stretch), with row 1
//     gliding smoothly up/down while departing groups, headings, and extra rows
//     dissolve with fade + blur over searchSwitchOut (140 ms);
//   - Overview <-> Songs glides the shared Songs group smoothly up/down while
//     dissolving departing Albums / extra song rows over searchSwitchOut;
//   - Subtab <-> Subtab (Albums <-> Songs <-> Artists) slides and blurs the
//     departing view out (via ChildExit) while fading the incoming view in
//     crisp (no blur) after a 55 ms delay so crisp layers never overlap.
func TestSearchOverviewTabSwitchNoWrapOrOverlap(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, tt, albums, songs := searchMotionFixture(t)
	all6 := make([]string, len(albums))
	for i, h := range albums {
		all6[i] = h.Name
	}

	overviewAlbum0, ok := tt.Find(all6[0])
	if !ok {
		t.Fatalf("initial Overview missing %q", all6[0])
	}
	overviewSong0, ok := tt.Find(songs[0].Name)
	if !ok {
		t.Fatalf("initial Overview missing %q", songs[0].Name)
	}
	initialGen := a.searchSlide.gen

	initialOverviewImg := captureFrameForPixelCheck(t, tt)
	first5 := all6[:5]
	// Overview -> Albums (consistent 5-column grid: row 1 glides up at constant
	// width/X, 6th album enters on row 2 in near-extra).
	if err := tt.Click("Albums"); err != nil {
		t.Fatalf("click Albums: %v", err)
	}
	// tt.Click runs one 16.67ms frame; departing Songs must be mid-fade-out
	// (strictly between 0 and its initial full opacity), not vanished at 0 ms.
	oaFirstFrameImg := captureFrameForPixelCheck(t, tt)
	if a.searchSlide.slideDir != 0 {
		t.Fatalf("Overview -> Albums should use shared-element glide, got slide dir = %d", a.searchSlide.slideDir)
	}
	if a.searchSlide.gen != initialGen {
		t.Fatalf("Overview -> Albums remounted searchGen (%d -> %d)", initialGen, a.searchSlide.gen)
	}
	if !a.overviewGlideActive() {
		t.Fatalf("Overview -> Albums did not activate overviewGlide")
	}
	var midAlbumY float32
	for frame := range 35 {
		tt.Advance(16 * time.Millisecond)
		assertTilesOneRowNoOverlap(t, tt, first5, fmt.Sprintf("Overview->Albums frame %d", frame))
		r0, _ := tt.Find(first5[0])
		if math.Abs(float64(r0.W-overviewAlbum0.W)) > 0.5 || math.Abs(float64(r0.X-overviewAlbum0.X)) > 0.5 {
			t.Fatalf("Overview->Albums frame %d: tile 0 shifted/resized to X=%.2f W=%.2f, want X=%.2f W=%.2f",
				frame, r0.X, r0.W, overviewAlbum0.X, overviewAlbum0.W)
		}
		if frame == 1 {
			midAlbumY = r0.Y
		}
		if frame == 8 {
			if _, ok := tt.Find("See all albums"); ok {
				t.Fatalf("frame %d (Overview->Albums): Albums heading still lingering past switchOut", frame)
			}
		}
	}
	settledAlbumsImg := captureFrameForPixelCheck(t, tt)
	t.Run("overview-to-albums-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		initSongDiff := rectMeanAbsDiff(t, initialOverviewImg, settledAlbumsImg, overviewSong0)
		firstSongDiff := rectMeanAbsDiff(t, oaFirstFrameImg, settledAlbumsImg, overviewSong0)
		if firstSongDiff < 5 || firstSongDiff >= initSongDiff*0.95 {
			t.Fatalf("Overview -> Albums first frame: departing Songs diff=%.2f (init=%.2f), expected smooth switchOut fade-out", firstSongDiff, initSongDiff)
		}
	})
	settledAlbum0, _ := tt.Find(all6[0])
	if settledAlbum0.Y >= overviewAlbum0.Y-20 {
		t.Fatalf("Overview -> Albums did not move album row up: overview=%.1f settled=%.1f", overviewAlbum0.Y, settledAlbum0.Y)
	}
	if midAlbumY <= settledAlbum0.Y+5 || midAlbumY >= overviewAlbum0.Y-0.5 {
		t.Fatalf("Overview -> Albums did not glide smoothly (frame1 Y=%.1f, overview=%.1f, settled=%.1f)", midAlbumY, overviewAlbum0.Y, settledAlbum0.Y)
	}

	// Albums -> Overview (same 5-column grid; row 2 fades out over switchOut).
	album6Rect, ok := tt.Find(all6[5])
	if !ok {
		t.Fatalf("settled Albums missing 6th album %q", all6[5])
	}
	if album6Rect.Y <= settledAlbum0.Y+settledAlbum0.H {
		t.Fatalf("settled Albums 6th album %q did not wrap onto row 2 (y=%.1f vs row1 bottom=%.1f)", all6[5], album6Rect.Y, settledAlbum0.Y+settledAlbum0.H)
	}
	if math.Abs(float64(album6Rect.W-overviewAlbum0.W)) > 0.5 || math.Abs(float64(album6Rect.X-overviewAlbum0.X)) > 0.5 {
		t.Fatalf("settled Albums 6th album rect=%v, want aligned with col 0 X=%.2f W=%.2f", album6Rect, overviewAlbum0.X, overviewAlbum0.W)
	}
	if err := tt.Click("Overview"); err != nil {
		t.Fatalf("click Overview: %v", err)
	}
	aoFirstFrameImg := captureFrameForPixelCheck(t, tt)
	if a.searchSlide.slideDir != 0 {
		t.Fatalf("Albums -> Overview should use shared-element glide, got slide dir = %d", a.searchSlide.slideDir)
	}
	if a.searchSlide.gen != initialGen {
		t.Fatalf("Albums -> Overview remounted searchGen (%d -> %d)", initialGen, a.searchSlide.gen)
	}
	var backMidY float32
	for frame := range 35 {
		tt.Advance(16 * time.Millisecond)
		assertTilesOneRowNoOverlap(t, tt, first5, fmt.Sprintf("Albums->Overview frame %d", frame))
		r0, _ := tt.Find(first5[0])
		if math.Abs(float64(r0.W-overviewAlbum0.W)) > 0.5 || math.Abs(float64(r0.X-overviewAlbum0.X)) > 0.5 {
			t.Fatalf("Albums->Overview frame %d: tile 0 shifted/resized to X=%.2f W=%.2f, want X=%.2f W=%.2f",
				frame, r0.X, r0.W, overviewAlbum0.X, overviewAlbum0.W)
		}
		if frame == 1 {
			backMidY = r0.Y
		}
	}
	returnedOverviewImg := captureFrameForPixelCheck(t, tt)
	t.Run("albums-to-overview-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		initAlbum6Diff := rectMeanAbsDiff(t, settledAlbumsImg, returnedOverviewImg, album6Rect)
		firstAlbum6Diff := rectMeanAbsDiff(t, aoFirstFrameImg, returnedOverviewImg, album6Rect)
		if firstAlbum6Diff < 1.5 || firstAlbum6Diff >= initAlbum6Diff*0.95 {
			t.Fatalf("Albums -> Overview first frame: departing 6th album diff=%.2f (init=%.2f), expected smooth switchOut fade-out", firstAlbum6Diff, initAlbum6Diff)
		}
	})
	returnedAlbum0, _ := tt.Find(first5[0])
	if math.Abs(float64(returnedAlbum0.Y-overviewAlbum0.Y)) > 1.5 {
		t.Fatalf("Albums -> Overview settled Y=%.1f, want %.1f", returnedAlbum0.Y, overviewAlbum0.Y)
	}
	if backMidY >= overviewAlbum0.Y-5 || backMidY <= settledAlbum0.Y+0.5 {
		t.Fatalf("Albums -> Overview did not glide smoothly (frame1 Y=%.1f, start=%.1f, settled=%.1f)", backMidY, settledAlbum0.Y, overviewAlbum0.Y)
	}

	// Overview -> Songs (shared Songs group glides smoothly up from below Albums).
	albumLine, ok := tt.Find(a.tileLine(albums[0]))
	if !ok {
		t.Fatal("Overview missing the first album's artist line")
	}
	if err := tt.Click("Songs"); err != nil {
		t.Fatalf("click Songs: %v", err)
	}
	osFirstFrameImg := captureFrameForPixelCheck(t, tt)
	if a.searchSlide.slideDir != 0 {
		t.Fatalf("Overview -> Songs should use shared-element glide, got slide dir = %d", a.searchSlide.slideDir)
	}
	if a.searchSlide.gen != initialGen {
		t.Fatalf("Overview -> Songs remounted searchGen (%d -> %d)", initialGen, a.searchSlide.gen)
	}
	var midSongY float32
	for frame := range 35 {
		tt.Advance(16 * time.Millisecond)
		if frame == 1 {
			r, ok := tt.Find(songs[0].Name)
			if !ok {
				t.Fatalf("frame 1 (Overview->Songs): missing %q", songs[0].Name)
			}
			midSongY = r.Y
		}
	}
	settledSong0, ok := tt.Find(songs[0].Name)
	if !ok {
		t.Fatalf("settled Songs missing %q", songs[0].Name)
	}
	settledSongsImg := captureFrameForPixelCheck(t, tt)
	// The album's accessible name selects the nearly empty cover. Once
	// Songs settles, three new song rows fill that rectangle. Measure the
	// fading artist line below it, where the settled background is clear.
	t.Run("overview-to-songs-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		initAlbumDiff := rectMeanAbsDiff(t, returnedOverviewImg, settledSongsImg, albumLine)
		firstAlbumDiff := rectMeanAbsDiff(t, osFirstFrameImg, settledSongsImg, albumLine)
		if firstAlbumDiff < 5 || firstAlbumDiff >= initAlbumDiff*0.95 {
			t.Fatalf("Overview -> Songs first frame: departing Albums diff=%.2f (init=%.2f), expected smooth switchOut fade-out", firstAlbumDiff, initAlbumDiff)
		}
	})
	if settledSong0.Y >= overviewSong0.Y-100 {
		t.Fatalf("Overview -> Songs did not move Songs up: overview=%.1f settled=%.1f", overviewSong0.Y, settledSong0.Y)
	}
	if midSongY <= settledSong0.Y+20 || midSongY >= overviewSong0.Y-1 {
		t.Fatalf("Overview -> Songs did not glide smoothly (frame1 Y=%.1f, overview=%.1f, settled=%.1f)", midSongY, overviewSong0.Y, settledSong0.Y)
	}

	// Songs -> Overview: extra songs fade out over switchOut (not 0 ms pop)
	// and incoming Albums is already visibly fading in by ~80 ms.
	extraSongRect, ok := tt.Find(songs[7].Name)
	if !ok {
		t.Fatalf("settled Songs missing extra song %q", songs[7].Name)
	}
	if err := tt.Click("Overview"); err != nil {
		t.Fatalf("click Overview from Songs: %v", err)
	}
	soFirstFrameImg := captureFrameForPixelCheck(t, tt)
	var so80msImg *image.RGBA
	for frame := range 35 {
		tt.Advance(16 * time.Millisecond)
		// tt.Click (+16.7ms) + 2 Advance(16ms) calls (+65.3ms) ~= 82 ms.
		if frame == 1 {
			so80msImg = captureFrameForPixelCheck(t, tt)
		}
	}
	settledOverviewImg := captureFrameForPixelCheck(t, tt)
	t.Run("songs-to-overview-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		initExtraDiff := rectMeanAbsDiff(t, settledSongsImg, settledOverviewImg, extraSongRect)
		firstExtraDiff := rectMeanAbsDiff(t, soFirstFrameImg, settledOverviewImg, extraSongRect)
		if firstExtraDiff < 5 || firstExtraDiff >= initExtraDiff*0.95 {
			t.Fatalf("Songs -> Overview first frame: departing extra song diff=%.2f (init=%.2f), expected smooth switchOut fade-out", firstExtraDiff, initExtraDiff)
		}
		if diff := rectMeanAbsDiff(t, so80msImg, settledSongsImg, overviewAlbum0); diff < 5 {
			t.Fatalf("Songs -> Overview (~82 ms): incoming Albums region still blank (diff=%.2f)", diff)
		}
	})

	// Overview -> Songs -> Artists: subtab <-> subtab slides and dissolves
	// BOTH the departing view (via ChildExit) and the incoming view instead of
	// snapping the departing subtab away in one frame.
	if err := tt.Click("Songs"); err != nil {
		t.Fatalf("click Songs before Artists: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	songsBeforeArtistsRect, ok := tt.Find(songs[7].Name)
	if !ok {
		t.Fatalf("Songs before Artists missing %q", songs[7].Name)
	}
	songsBeforeArtistsImg := captureFrameForPixelCheck(t, tt)
	if err := tt.Click("Artists"); err != nil {
		t.Fatalf("click Artists: %v", err)
	}
	saFirstFrameImg := captureFrameForPixelCheck(t, tt)
	if a.searchSlide.slideDir != 1 {
		t.Fatalf("Songs -> Artists slide dir = %d, want +1", a.searchSlide.slideDir)
	}
	if a.overviewGlideActive() {
		t.Fatalf("Songs -> Artists left overviewGlide active")
	}
	if a.searchSlide.gen != initialGen+1 {
		t.Fatalf("Songs -> Artists searchGen = %d, want %d", a.searchSlide.gen, initialGen+1)
	}
	tt.Advance(250 * time.Millisecond)
	settledArtistsImg := captureFrameForPixelCheck(t, tt)
	t.Run("songs-to-artists-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		initSubtabDiff := rectMeanAbsDiff(t, songsBeforeArtistsImg, settledArtistsImg, songsBeforeArtistsRect)
		firstSubtabDiff := rectMeanAbsDiff(t, saFirstFrameImg, settledArtistsImg, songsBeforeArtistsRect)
		if firstSubtabDiff < 5 || firstSubtabDiff >= initSubtabDiff*0.95 {
			t.Fatalf("Songs -> Artists first frame: departing Songs diff=%.2f (init=%.2f), expected smooth directional blur+fade exit", firstSubtabDiff, initSubtabDiff)
		}
	})
	if tt.HasText(songs[0].Name) {
		t.Fatalf("Songs -> Artists: outgoing song %q still visible after settle", songs[0].Name)
	}

	// Artists -> Albums (reverse subtab <-> subtab keeps -1 directional exit/enter).
	if err := tt.Click("Albums"); err != nil {
		t.Fatalf("click Albums: %v", err)
	}
	if a.searchSlide.slideDir != -1 {
		t.Fatalf("Artists -> Albums slide dir = %d, want -1", a.searchSlide.slideDir)
	}
	if a.overviewGlideActive() {
		t.Fatalf("Artists -> Albums left overviewGlide active")
	}
	tt.Advance(250 * time.Millisecond)
	assertTilesOneRowNoOverlap(t, tt, first5, "Artists->Albums settled")
	if r6, ok := tt.Find(all6[5]); !ok || r6.Y <= settledAlbum0.Y+settledAlbum0.H || math.Abs(float64(r6.W-overviewAlbum0.W)) > 0.5 {
		t.Fatalf("Artists->Albums settled 6th album = (%v, ok=%v), want row 2 with width %.2f", r6, ok, overviewAlbum0.W)
	}

	// Let overviewGlide auto-expire after an Overview switch.
	if err := tt.Click("Overview"); err != nil {
		t.Fatalf("click Overview after Artists->Albums: %v", err)
	}
	if !a.overviewGlideActive() {
		t.Fatalf("Albums -> Overview did not activate overviewGlide")
	}
	tt.Advance(overviewGlideWindow + 50*time.Millisecond)
	if a.overviewGlideActive() {
		t.Fatalf("overviewGlide remained active after settle window")
	}
}

// Regression test: when an initial Overview fetch returns 6 albums with
// NextOffset > 0 (more pages still loading) on a 5-column grid, opening the
// Albums subtab must hold back the lone 6th album instead of rendering a
// solitary orphan card on row 2, then reveal row 2 together once the next page
// arrives (or once pagination finishes).
func TestSearchSubtabHoldsPartialTrailingRowWhileMorePagesLoad(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, tt, albums, _ := searchMotionFixture(t)
	a.Store.Search.Result.Albums.NextOffset = len(albums)
	a.Sync()
	tt.Frame()

	if err := tt.Click("Albums"); err != nil {
		t.Fatalf("click Albums: %v", err)
	}
	tt.Advance(250 * time.Millisecond)

	// 6 loaded items on a 5-column grid with NextOffset > 0: hold back item 6,
	// render skeleton placeholders in row 2 immediately, and omit "Loading more".
	if tt.HasText(albums[5].Name) {
		t.Fatalf("Albums subtab rendered orphan 6th album %q on row 2 while NextOffset > 0", albums[5].Name)
	}
	if tt.HasText("Loading more") {
		t.Fatalf("Albums subtab should render skeleton placeholders instead of 'Loading more' text")
	}
	row1, ok := tt.Find(albums[0].Name)
	if !ok {
		t.Fatalf("Albums subtab missing 1st album %q on row 1", albums[0].Name)
	}
	if !tt.HasText(albums[4].Name) {
		t.Fatalf("Albums subtab missing 5th album %q on row 1", albums[4].Name)
	}
	if got := len(a.Store.Search.ShownHits()); got != 5 {
		t.Fatalf("ShownHits() = %d while holding partial trailing row, want 5", got)
	}
	// Verify skeleton placeholders actually occupy the row-2 area below row 1
	// while NextOffset > 0, then disappear when NextOffset drops to 0.
	row2SkelRect := ui.Rect{X: row1.X, Y: row1.Y + row1.H + 56, W: row1.W, H: row1.W}
	withSkeletonImg := captureFrameForPixelCheck(t, tt)
	a.Store.Search.Result.Albums = &client.HitGroup{Items: albums[:5], NextOffset: 0}
	a.Sync()
	tt.Advance(250 * time.Millisecond)
	withoutSkeletonImg := captureFrameForPixelCheck(t, tt)
	t.Run("trailing-skeleton-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		if diff := rectMeanAbsDiff(t, withSkeletonImg, withoutSkeletonImg, row2SkelRect); diff < 1.5 {
			t.Fatalf("Albums subtab row-2 placeholder diff=%.2f (expected visible skeleton tiles while NextOffset > 0)", diff)
		}
	})
	a.Store.Search.Result.Albums = &client.HitGroup{Items: albums, NextOffset: len(albums)}
	a.Sync()
	tt.Advance(50 * time.Millisecond)

	// Next page arrives (total 10, still more pages): full 2 rows appear together.
	more := make([]client.SearchHit, 0, 10)
	more = append(more, albums...)
	for i := 7; i <= 10; i++ {
		more = append(more, client.SearchHit{
			Type: "album", ID: fmt.Sprintf("alb-%d", i),
			Name: fmt.Sprintf("Album Motion %d", i), ArtistName: "MyGO!!!!!",
			ReleaseDate: "2024", URL: fmt.Sprintf("https://music.apple.com/jp/album/a/%d", i),
		})
	}
	a.Store.Search.Result.Albums = &client.HitGroup{Items: more, NextOffset: 10}
	a.Sync()
	tt.Advance(250 * time.Millisecond)

	if !tt.HasText(albums[5].Name) || !tt.HasText("Album Motion 10") {
		t.Fatalf("Albums subtab did not reveal full row 2 once next page arrived (texts=%q)", tt.Texts())
	}
	if got := len(a.Store.Search.ShownHits()); got != 10 {
		t.Fatalf("ShownHits() = %d after 10 items loaded, want 10", got)
	}
}

// Regression test for dragging the window narrower/wider and toggling the
// sidebar on Search Overview (including cancelling an in-flight overviewGlide):
// home must read live page width synchronously without one-frame lag or
// lingering Size/Position/Exit tile transitions, keeping the overview's album
// row single-line and clear of the Songs section on every intermediate frame.
func TestSearchOverviewResizeStaysSingleRowWithoutOverlap(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, tt, albums, _ := searchMotionFixture(t)
	// Keep the sidebar open across the narrow range so content width crosses
	// 5 -> 4 -> 3 album columns and 3 -> 2 -> 1 song columns.
	a.openNarrow = true
	a.sig.sidebar.Set(true)
	a.Sync()
	tt.Frame()

	checkStep := func(label string, w float32) {
		tt.Resize(w, 800)
		tt.Advance(16 * time.Millisecond)
		if a.overviewGlideActive() {
			t.Fatalf("%s (w=%.0f): overviewGlide must be inactive during resize", label, w)
		}

		var visible []string
		for _, h := range albums {
			if _, ok := tt.Find(h.Name); ok {
				visible = append(visible, h.Name)
			}
		}
		if len(visible) < 3 {
			t.Fatalf("%s (w=%.0f): expected at least 3 album tiles, found %d", label, w, len(visible))
		}
		assertTilesOneRowNoOverlap(t, tt, visible, fmt.Sprintf("%s w=%.0f", label, w))

		// Album covers must remain cleanly above the Songs heading on every frame.
		firstTile, _ := tt.Find(visible[0])
		if songsHead, ok := tt.Find("See all songs"); ok {
			if firstTile.Y+firstTile.H > songsHead.Y+1 {
				t.Fatalf("%s (w=%.0f): album cover bottom %.1f overlapped Songs head %.1f",
					label, w, firstTile.Y+firstTile.H, songsHead.Y)
			}
		}
	}

	// Start an Overview -> Albums -> Overview glide, then resize mid-glide to
	// verify resize immediately cancels overviewGlide with zero overlap.
	if err := tt.Click("Albums"); err != nil {
		t.Fatalf("click Albums: %v", err)
	}
	tt.Advance(32 * time.Millisecond)
	if err := tt.Click("Overview"); err != nil {
		t.Fatalf("click Overview: %v", err)
	}
	tt.Advance(16 * time.Millisecond)
	if !a.overviewGlideActive() {
		t.Fatalf("expected overviewGlide active before mid-glide resize")
	}

	for w := float32(1260); w >= 860; w -= 20 {
		checkStep("narrowing", w)
	}
	for w := float32(880); w <= 1280; w += 20 {
		checkStep("widening", w)
	}

	// Toggle sidebar closed and open again, checking every animation frame.
	for _, wantOpen := range []bool{false, true} {
		before, ok := tt.Find(albums[0].Name)
		if !ok {
			t.Fatal("first album missing before sidebar toggle")
		}
		a.ToggleSidebar()
		for frame := range 16 {
			tt.Advance(16 * time.Millisecond)
			var visible []string
			for _, h := range albums {
				if _, ok := tt.Find(h.Name); ok {
					visible = append(visible, h.Name)
				}
			}
			if len(visible) < 3 {
				t.Fatalf("sidebar open=%v frame %d: expected >=3 tiles, found %d", wantOpen, frame, len(visible))
			}
			assertTilesOneRowNoOverlap(t, tt, visible, fmt.Sprintf("sidebar open=%v frame %d", wantOpen, frame))
		}
		after, ok := tt.Find(albums[0].Name)
		if !ok || a.SidebarShown() != wantOpen || (wantOpen && after.X <= before.X) || (!wantOpen && after.X >= before.X) {
			t.Fatalf("sidebar open=%v did not shift first album: %v -> %v (shown=%v)", wantOpen, before, after, a.SidebarShown())
		}
	}
}

// TestSearchCacheMissSkeletonTransition verifies that a cache-miss search
// renders inline skeletons inside the unified searchGroups stage and, when
// results arrive, dissolves skeletons smoothly (fade+blur) while fading real
// cards in crisp after the 55 ms enter delay instead of hard-swapping frames.
func TestSearchCacheMissSkeletonTransition(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.Theme = "dark"
	a.PageMotion = true
	a.FlatBackdrop = true
	a.EdgeFades = false
	a.Screen = ScreenHome

	s := a.Store
	s.SetOmniText("mygo")
	s.WantSearch("mygo")
	s.Search.Term = "mygo"
	s.Search.Status = store.SearchLoading
	s.Search.Result = nil

	tt := ui.NewTester(a.View, 1280, 800)
	tt.SetScale(1)
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	loadingImg := captureFrameForPixelCheck(t, tt)
	if tt.HasText("Album Motion 1") {
		t.Fatalf("unexpected real hit while search is still loading")
	}

	albums := make([]client.SearchHit, 5)
	for i := range albums {
		albums[i] = client.SearchHit{
			Type:        "album",
			ID:          fmt.Sprintf("alb-%d", i+1),
			Name:        fmt.Sprintf("Album Motion %d", i+1),
			ArtistName:  "MyGO!!!!!",
			ReleaseDate: "2024",
			URL:         fmt.Sprintf("https://music.apple.com/jp/album/a/%d", i+1),
		}
	}
	songs := make([]client.SearchHit, 6)
	for i := range songs {
		songs[i] = client.SearchHit{
			Type:       "song",
			ID:         fmt.Sprintf("song-%d", i+1),
			Name:       fmt.Sprintf("Song Motion %d", i+1),
			ArtistName: "MyGO!!!!!",
			AlbumName:  "Album Motion 1",
			DurationMS: 210_000,
			URL:        fmt.Sprintf("https://music.apple.com/jp/song/s/%d", i+1),
		}
	}

	s.Search.Status = store.SearchReady
	s.Search.Result = &client.SearchResult{
		Albums: &client.HitGroup{Items: albums, NextOffset: 0},
		Songs:  &client.HitGroup{Items: songs, NextOffset: 0},
	}
	a.Sync()

	// Frame 1 (16ms): real cards are still inside the 55ms enter delay while
	// departing skeletons begin fading+blurring out, so the viewport must NOT
	// have snapped straight to the final settled frame.
	tt.Frame()
	earlyImg := captureFrameForPixelCheck(t, tt)

	// Advance past 55ms enter delay + 200ms fade-in to settled state.
	for range 25 {
		tt.Frame()
	}
	settledImg := captureFrameForPixelCheck(t, tt)

	if !tt.HasText("Album Motion 1") || !tt.HasText("Song Motion 1") {
		t.Fatalf("expected loaded search results to render after transition")
	}
	gridRect := ui.Rect{X: 250, Y: 140, W: 980, H: 520}
	t.Run("skeleton-transition-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		loadingVsSettled := rectMeanAbsDiff(t, loadingImg, settledImg, gridRect)
		earlyVsSettled := rectMeanAbsDiff(t, earlyImg, settledImg, gridRect)
		if loadingVsSettled < 2 {
			t.Fatalf("expected clear visual difference between skeleton and loaded results, got %.2f", loadingVsSettled)
		}
		if earlyVsSettled < loadingVsSettled*0.5 {
			t.Fatalf("cache-miss arrival snapped too abruptly on frame 1: earlyVsSettled=%.2f vs loadingVsSettled=%.2f", earlyVsSettled, loadingVsSettled)
		}
	})
}

// TestSearchCacheMissSongsNoFirstFrameJump guards against vertical jitter of
// the lower Songs group when Albums transitions from skeletonTileCard to real
// hitTile cards on Search loaded. Because exiting head-sk takes zero layout
// space on the arrival frame while head-row enters at Opacity(0), any height
// mismatch between skeletonTileCard and hitTile shifts the still-visible
// exiting Songs skeletons downward on frame 1.
func TestSearchCacheMissSongsNoFirstFrameJump(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.Theme = "dark"
	a.PageMotion = true
	a.FlatBackdrop = true
	a.EdgeFades = false
	a.Screen = ScreenHome

	s := a.Store
	s.SetOmniText("bang")
	s.WantSearch("bang")
	s.Search.Term = "bang"
	s.Search.Status = store.SearchLoading
	s.Search.Result = nil

	tt := ui.NewTester(a.View, 1280, 800)
	tt.SetScale(1)
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	loadingImg := cloneRGBA(testImage(t, tt))

	// Measure the vertical luminance centroid of a bright region inside
	// [y0, y1) above the page background. A centroid is mathematically
	// invariant to uniform opacity scaling and symmetric Gaussian blur, so it
	// tracks the true geometric Y of exiting skeletons on frame 1 cleanly.
	regionCentroidY := func(img *image.RGBA, x0, x1, y0, y1 int) (float64, bool) {
		bg := img.RGBAAt(260, 140)
		var sumWY, sumW float64
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				c := img.RGBAAt(x, y)
				dr := int(c.R) - int(bg.R)
				dg := int(c.G) - int(bg.G)
				db := int(c.B) - int(bg.B)
				if dr < 0 {
					dr = -dr
				}
				if dg < 0 {
					dg = -dg
				}
				if db < 0 {
					db = -db
				}
				w := float64(dr + dg + db)
				if w > 6 {
					sumWY += w * float64(y)
					sumW += w
				}
			}
		}
		if sumW < 100 {
			return 0, false
		}
		return sumWY / sumW, true
	}

	// Songs heading skeleton sits in head-slot around y~521..551; songs row 1
	// skeleton card sits around y~565..629 (in the first column x=276..350).
	loadingHeadY, ok := regionCentroidY(loadingImg, 276, 340, 505, 558)
	if !ok {
		t.Fatalf("failed to locate songs heading skeleton in loading frame")
	}
	loadingSongY, ok := regionCentroidY(loadingImg, 276, 350, 555, 645)
	if !ok {
		t.Fatalf("failed to locate songs row 1 skeleton in loading frame")
	}

	albums := []client.SearchHit{
		{Type: "album", ID: "alb-1", Name: "バンドリ! カバーコレクション", ArtistName: "Poppin'Party", ReleaseDate: "2024", ContentRating: "explicit", URL: "https://music.apple.com/jp/album/a/1"},
		{Type: "album", ID: "alb-2", Name: "Album Two", ArtistName: "MyGO!!!!!", ReleaseDate: "2024", URL: "https://music.apple.com/jp/album/a/2"},
		{Type: "album", ID: "alb-3", Name: "Album No Sub", URL: "https://music.apple.com/jp/album/a/3"},
		{Type: "album", ID: "alb-4", Name: "Album Four", ArtistName: "Ave Mujica", ReleaseDate: "2025", URL: "https://music.apple.com/jp/album/a/4"},
		{Type: "album", ID: "alb-5", Name: "Album Five", ArtistName: "Roselia", ReleaseDate: "2023", URL: "https://music.apple.com/jp/album/a/5"},
	}
	songs := make([]client.SearchHit, 6)
	for i := range songs {
		songs[i] = client.SearchHit{
			Type:       "song",
			ID:         fmt.Sprintf("song-%d", i+1),
			Name:       fmt.Sprintf("Song Stable %d", i+1),
			ArtistName: "MyGO!!!!!",
			AlbumName:  "Album Two",
			DurationMS: 210_000,
			URL:        fmt.Sprintf("https://music.apple.com/jp/song/s/%d", i+1),
		}
	}

	s.Search.Status = store.SearchReady
	s.Search.Result = &client.SearchResult{
		Albums: &client.HitGroup{Items: albums, NextOffset: 0},
		Songs:  &client.HitGroup{Items: songs, NextOffset: 0},
	}
	a.Sync()

	// Frame 1 after arrival (2ms, well inside the 55ms enter delay): exiting
	// songs skeletons are still visible and must NOT shift vertically.
	tt.Advance(2 * time.Millisecond)
	tt.Frame()
	frame1Img := cloneRGBA(testImage(t, tt))
	frame1HeadY, ok := regionCentroidY(frame1Img, 276, 340, 505, 558)
	if !ok {
		t.Fatalf("failed to locate exiting songs heading skeleton on frame 1")
	}
	frame1SongY, ok := regionCentroidY(frame1Img, 276, 350, 555, 645)
	if !ok {
		t.Fatalf("failed to locate exiting songs row 1 skeleton on frame 1")
	}
	for range 25 {
		tt.Frame()
	}
	settledImg := cloneRGBA(testImage(t, tt))
	settledSongY, ok := regionCentroidY(settledImg, 276, 350, 555, 645)
	if !ok {
		t.Fatalf("failed to locate settled songs row 1 card")
	}
	t.Logf("headY: loading=%.2f frame1=%.2f (dy=%+.2f) | songY: loading=%.2f frame1=%.2f (dy=%+.2f) settled=%.2f (dy=%+.2f)",
		loadingHeadY, frame1HeadY, frame1HeadY-loadingHeadY,
		loadingSongY, frame1SongY, frame1SongY-loadingSongY,
		settledSongY, settledSongY-loadingSongY)

	if dy := math.Abs(frame1HeadY - loadingHeadY); dy > 1.0 {
		t.Fatalf("songs heading skeleton jumped vertically on arrival frame 1: loading=%.2f frame1=%.2f (dy=%.2f px)", loadingHeadY, frame1HeadY, frame1HeadY-loadingHeadY)
	}
	if dy := math.Abs(frame1SongY - loadingSongY); dy > 1.0 {
		t.Fatalf("songs card skeleton jumped vertically on arrival frame 1: loading=%.2f frame1=%.2f (dy=%.2f px)", loadingSongY, frame1SongY, frame1SongY-loadingSongY)
	}
	if !tt.HasText("Song Stable 1") {
		t.Fatalf("expected settled Song Stable 1 to render")
	}
	if dy := math.Abs(settledSongY - loadingSongY); dy > 1.5 {
		t.Fatalf("settled song card shifted vertically from loading skeleton: loading=%.2f settled=%.2f (dy=%.2f px)", loadingSongY, settledSongY, settledSongY-loadingSongY)
	}
}

// TestSearchSubtabReturnBoundedLayersAndCrossDeBlur verifies two guarantees
// on realistic multi-page search subtabs (35 albums, 48 songs):
//  1. Returning Albums -> Overview, Songs -> Overview, and switching
//     Albums -> Songs allocate at most a handful of block-level GPU effect
//     layers per frame (<= 4) instead of dozens of per-card blur targets.
//  2. During Songs -> Overview, Albums (positioned above the downward-gliding
//     Songs rows) enters through a blur-to-sharp layer. Without blur, the
//     gliding Songs heading must not paint over the fading album captions.
func TestSearchSubtabReturnBoundedLayersAndCrossDeBlur(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.Theme = "dark"
	a.PageMotion = true
	a.FlatBackdrop = true
	a.EdgeFades = false
	a.Screen = ScreenHome

	albums := make([]client.SearchHit, 35)
	for i := range albums {
		albums[i] = client.SearchHit{
			Type:        "album",
			ID:          fmt.Sprintf("alb-%d", i+1),
			Name:        fmt.Sprintf("Album Perf %d", i+1),
			ArtistName:  "MyGO!!!!!",
			ReleaseDate: "2024",
			URL:         fmt.Sprintf("https://music.apple.com/jp/album/p/%d", i+1),
		}
	}
	songs := make([]client.SearchHit, 48)
	for i := range songs {
		songs[i] = client.SearchHit{
			Type:       "song",
			ID:         fmt.Sprintf("song-%d", i+1),
			Name:       fmt.Sprintf("Song Perf %d", i+1),
			ArtistName: "MyGO!!!!!",
			AlbumName:  "Album Perf 1",
			DurationMS: 210_000,
			URL:        fmt.Sprintf("https://music.apple.com/jp/song/p/%d", i+1),
		}
	}
	artists := []client.SearchHit{
		{Type: "artist", ID: "ar-1", Name: "Artist Perf 1", URL: "https://music.apple.com/jp/artist/1"},
	}

	s := a.Store
	s.SetOmniText("mygo")
	s.WantSearch("mygo")
	s.Search.Term = "mygo"
	s.Search.Status = store.SearchReady
	s.Search.Result = &client.SearchResult{
		Albums:  &client.HitGroup{Items: albums, NextOffset: 0},
		Songs:   &client.HitGroup{Items: songs, NextOffset: 0},
		Artists: &client.HitGroup{Items: artists, NextOffset: 0},
	}

	tt := ui.NewTester(a.View, 1280, 900)
	tt.SetScale(1)
	tt.Frame()
	for range 20 {
		tt.Frame()
	}

	measureTransition := func(label string, trigger func(), maxAllowedPerFrame int, sample func(int)) (peakLayers int, lateLayers int) {
		trigger()
		for frame := range 18 {
			before := tt.Stats().Layers
			tt.Frame()
			delta := tt.Stats().Layers - before
			if sample != nil {
				sample(frame)
			}
			if delta > peakLayers {
				peakLayers = delta
			}
			// Frames 10..15 (160..240ms) are past the 140ms exit blur window;
			// native layers here come from entering blur-to-sharp groups.
			if frame >= 10 && frame <= 15 {
				lateLayers += delta
			}
		}
		if peakLayers > maxAllowedPerFrame {
			t.Fatalf("%s: peak GPU layers/frame = %d, exceeds single-block budget %d", label, peakLayers, maxAllowedPerFrame)
		}
		return peakLayers, lateLayers
	}

	// Open Albums (35 items), settle, then return Albums -> Overview.
	a.focusGroup("albums")
	for range 30 {
		tt.Frame()
	}
	albPeak, _ := measureTransition("Albums -> Overview (35 albums)", func() { a.focusGroup("") }, 4, nil)
	if albPeak == 0 {
		t.Fatalf("Albums -> Overview: expected block exit layer on near-extra, got 0 layers")
	}
	for range 25 {
		tt.Frame()
	}

	// Open Songs (48 items), settle, then return Songs -> Overview.
	var sample func(int)
	var entering []float64
	if uikit.SearchSwitchBlur == 0 {
		line, ok := tt.Find(a.tileLine(albums[0]))
		if !ok {
			t.Fatal("Overview missing the first album's artist line")
		}
		settled := testImage(t, tt)
		// The Songs heading crosses the first album's two text rows at
		// frames 8 and 9. Its ink must not interrupt their fade-in.
		sample = func(frame int) {
			if frame == 8 || frame == 9 || frame == 12 {
				entering = append(entering, rectMeanAbsDiff(t, testImage(t, tt), settled, line))
			}
		}
	}
	a.focusGroup("songs")
	for range 30 {
		tt.Frame()
	}
	songPeak, songLate := measureTransition("Songs -> Overview (48 songs)", func() { a.focusGroup("") }, 4, sample)
	if songPeak == 0 {
		t.Fatalf("Songs -> Overview: expected group layers, got 0")
	}
	if uikit.SearchSwitchBlur == 0 {
		if len(entering) != 3 || !(entering[0] > entering[1] && entering[1] > entering[2] && entering[2] > 0) {
			t.Fatalf("Songs -> Overview: expected uninterrupted album fade while the heading crosses, differences=%v layers=%d", entering, songLate)
		}
	} else if songLate == 0 {
		t.Fatalf("Songs -> Overview: expected Albums above gliding Songs to animate Blur->0 past 140ms, got 0 late layers")
	}
	for range 25 {
		tt.Frame()
	}

	// Subtab -> Subtab: Albums (35 items) -> Songs (48 items).
	a.focusGroup("albums")
	for range 30 {
		tt.Frame()
	}
	subPeak, _ := measureTransition("Albums -> Songs (35 -> 48)", func() { a.focusGroup("songs") }, 3, nil)
	if subPeak == 0 {
		t.Fatalf("Albums -> Songs: expected visible-band layer on exit, got 0")
	}
}
