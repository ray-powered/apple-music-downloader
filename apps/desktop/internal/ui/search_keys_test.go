package ui

import (
	"bytes"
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

func gridSearchApp(albums, songs, playlists, artists int) (*App, *ui.Tester) {
	a, _ := newTestApp(remoteSettings())
	s := a.Store
	s.SetOmniText("utada")
	s.WantSearch("utada")
	makeHits := func(kind, prefix string, n int) *client.HitGroup {
		if n == 0 {
			return nil
		}
		items := make([]client.SearchHit, n)
		for i := range n {
			items[i] = client.SearchHit{
				Type:       kind,
				ID:         fmt.Sprintf("%s-%d", prefix, i),
				Name:       fmt.Sprintf("%s %d", prefix, i),
				ArtistName: "Utada",
				URL:        fmt.Sprintf("https://music.apple.com/us/%s/%s-%d/%d", kind, prefix, i, i+1),
			}
		}
		return &client.HitGroup{Items: items}
	}
	s.Search.Result = &client.SearchResult{
		Albums:    makeHits("album", "Album", albums),
		Songs:     makeHits("song", "Song", songs),
		Playlists: makeHits("playlist", "Playlist", playlists),
		Artists:   makeHits("artist", "Artist", artists),
	}
	s.Search.Status = store.SearchReady
	tt := ui.NewTester(a.View, 1280, 800)
	tt.SetScale(1)
	a.FocusField()
	tt.Frame()
	return a, tt
}

// Down leaves the search field so only the chosen result shows a focus ring
// (never both the search input and the card). Moving focus away with Tab or
// Shift+Tab clears the result card's ring so at most one focus ring shows.
func TestTabLeavesOneFocusRing(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := liveApp(t, remoteSettings())
	a.Screen = ScreenHome
	tt := liveTester(a)
	tt.SetScale(1)
	tt.Frame()
	if err := tt.Click(fieldLabel); err != nil {
		t.Fatal(err)
	}
	tt.Type("yoru")
	run(func() bool { tt.Frame(); return a.Store.Search.Status == store.SearchReady })
	tt.Advance(time.Second)
	edge, ok := tt.Find("Field height")
	if !ok {
		t.Fatalf("no field: %q", tt.Texts())
	}
	// Only the bottom edge can witness the ring disappearing without
	// including the blinking caret or the newly selected card.
	fieldRect := image.Rect(int(edge.X), int(edge.Y), int(edge.X+edge.W), int(edge.Y+edge.H)+4)
	seeAllSongs, ok := tt.Find("See all songs")
	if !ok {
		t.Fatalf("no See all songs heading: %q", tt.Texts())
	}
	// Capture the result cards band strictly below the "See all songs" heading
	// so Shift+Tab onto that heading verifies the card's ring clears cleanly.
	results := image.Rect(0, int(seeAllSongs.Y+seeAllSongs.H)+6, 1280, 800)
	fieldRinged := captureForPixelCheck(t, tt, fieldRect)
	unringed := captureForPixelCheck(t, tt, results)

	enterResults := func() {
		t.Helper()
		if !tt.Focused(fieldLabel) {
			t.Fatal("expected search field focus before Down")
		}
		tt.Key(0, ui.KeyDown)
		tt.Advance(300 * time.Millisecond)
		if tt.Focused(fieldLabel) || !a.resultsGridFocused() || !a.searchKeyed || a.searchSel == "" {
			t.Fatalf("Down did not focus a result card: grid=%t keyed=%t selection=%q", a.resultsGridFocused(), a.searchKeyed, a.searchSel)
		}
	}
	enterResults()
	fieldAfterDown := captureForPixelCheck(t, tt, fieldRect)
	resultsAfterDown := captureForPixelCheck(t, tt, results)
	// With real card focus and roving tabindex, Shift+Tab leaves the grid to
	// the immediately preceding stop above the first results group.
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Advance(300 * time.Millisecond)
	if !tt.Focused("See all songs") || a.searchKeyed || a.resultsGridFocused() {
		t.Fatalf("Shift+Tab did not transfer focus from results card to See all songs: keyed=%v grid=%v sel=%q", a.searchKeyed, a.resultsGridFocused(), a.searchSel)
	}
	resultsAfterShiftTab := captureForPixelCheck(t, tt, results)

	// Return to search field, re-enter results with Down, then Tab leaves the
	// entire results grid as a single Tab stop and clears the card's ring.
	a.FocusField()
	tt.Advance(300 * time.Millisecond)
	enterResults()
	tt.Key(0, ui.KeyTab)
	tt.Advance(300 * time.Millisecond)
	if a.searchKeyed || a.resultsGridFocused() {
		t.Fatal("Tab did not leave the results grid roving tab stop")
	}
	t.Run("pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		if bytes.Equal(fieldAfterDown.Pix, fieldRinged.Pix) {
			t.Error("search field kept its focus ring after Down moved focus to results")
		}
		if bytes.Equal(resultsAfterDown.Pix, unringed.Pix) {
			t.Error("Down rings no result")
		}
		if !bytes.Equal(resultsAfterShiftTab.Pix, unringed.Pix) {
			t.Error("after Shift+Tab the chosen result keeps its ring beside Clear the field's")
		}
	})
}

func TestSearchFieldLeftRightEditText(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt := gridSearchApp(5, 6, 0, 0)
	if err := tt.Click(fieldLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// Move left once before the final 'a' in "utada", type 'x' -> "utadxa".
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	tt.Type("x")
	tt.Frame()
	if got := a.Store.Omni.Text; got != "utadxa" {
		t.Errorf("Left while field focused edited text to %q, want %q", got, "utadxa")
	}
	if a.searchSel != "" {
		t.Errorf("Left in field unexpectedly selected hit %q", a.searchSel)
	}
	// Right moves the caret back to the end without selecting a hit.
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	tt.Type("!")
	tt.Frame()
	if got := a.Store.Omni.Text; got != "utadxa!" {
		t.Errorf("Right while field focused edited text to %q, want %q", got, "utadxa!")
	}
	if a.searchSel != "" {
		t.Errorf("Right in field unexpectedly selected hit %q", a.searchSel)
	}
}

func TestSearchGridHorizontalAndVerticalNavigation(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	// At 1280x800 with sidebar open, results width is 960 DIPs:
	// 5 tile columns, 3 song columns (6 songs = 2 rows of 3 in Overview).
	a, tt := gridSearchApp(5, 6, 5, 5)
	if got := uikit.TileColumns(a.searchWidth); got != 5 {
		t.Fatalf("tileColumns(%.0f) = %d, want 5", a.searchWidth, got)
	}
	if got := songColumns(a.searchWidth); got != 3 {
		t.Fatalf("songColumns(%.0f) = %d, want 3", a.searchWidth, got)
	}

	step := func(k ui.Key, want string) {
		t.Helper()
		tt.Key(0, k)
		tt.Frame()
		if a.searchSel != want {
			t.Fatalf("after %v: searchSel = %q, want %q", k, a.searchSel, want)
		}
		if tt.Focused(fieldLabel) {
			t.Fatalf("after %v: search field unexpectedly kept focus", k)
		}
	}

	// Enter results at Album 0, move right to Album 2 (middle of 5 cols).
	step(ui.KeyDown, "album:Album-0")
	step(ui.KeyRight, "album:Album-1")
	step(ui.KeyRight, "album:Album-2")
	step(ui.KeyLeft, "album:Album-1")
	step(ui.KeyRight, "album:Album-2")

	// Vertical Down across Overview groups:
	// Album col 2/5 -> Song row 0 col 1/3 -> Song row 1 col 1/3 -> Playlist col 2/5 -> Artist col 2/5.
	step(ui.KeyDown, "song:Song-1")
	step(ui.KeyDown, "song:Song-4")
	step(ui.KeyDown, "playlist:Playlist-2")
	step(ui.KeyDown, "artist:Artist-2")
	// Clamps at bottom row.
	step(ui.KeyDown, "artist:Artist-2")

	// Vertical Up mirrors back up to Album 2.
	step(ui.KeyUp, "playlist:Playlist-2")
	step(ui.KeyUp, "song:Song-4")
	step(ui.KeyUp, "song:Song-1")
	step(ui.KeyUp, "album:Album-2")

	// Home / End jump to first and last shown hits.
	step(ui.KeyEnd, "artist:Artist-4")
	step(ui.KeyHome, "album:Album-0")
}

func TestSearchSingleGroupGridColumnsConsistentWithOverview(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	// 12 albums in Albums tab at 960 DIPs -> 5 cols (rows: 5, 5, 2).
	a, tt := gridSearchApp(12, 8, 0, 0)
	a.focusGroup("albums")
	tt.Frame()

	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.searchSel != "album:Album-0" {
		t.Fatalf("Down in Albums tab selected %q, want album:Album-0", a.searchSel)
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if a.searchSel != "album:Album-2" {
		t.Fatalf("Right x2 selected %q, want album:Album-2", a.searchSel)
	}
	// Jump down by 5 columns to Album-7, then down to clamped last row Album-11.
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.searchSel != "album:Album-7" {
		t.Fatalf("Down from col 2 row 0 selected %q, want album:Album-7", a.searchSel)
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.searchSel != "album:Album-11" {
		t.Fatalf("Down into 2-item final row selected %q, want album:Album-11", a.searchSel)
	}
	// Back up from col 1 row 2 -> col 1 row 1 (Album-6) -> col 1 row 0 (Album-1) -> Albums tab.
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if a.searchSel != "album:Album-6" {
		t.Fatalf("Up selected %q, want album:Album-6", a.searchSel)
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if a.searchSel != "album:Album-1" {
		t.Fatalf("Up selected %q, want album:Album-1", a.searchSel)
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if !tt.Focused("Albums") || a.searchSel != "" {
		t.Fatalf("Up from row 0: Albums tab focused=%v searchSel=%q", tt.Focused("Albums"), a.searchSel)
	}

	// Songs tab: 8 songs at 3 columns -> row 0 (0,1,2), row 1 (3,4,5), row 2 (6,7).
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if a.Store.Search.Focus != "songs" || !tt.Focused("Songs") {
		t.Fatalf("Right from Albums tab: focus=%q Songs focused=%v", a.Store.Search.Focus, tt.Focused("Songs"))
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.searchSel != "song:Song-0" {
		t.Fatalf("Down from Songs tab selected %q, want song:Song-0", a.searchSel)
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.searchSel != "song:Song-3" {
		t.Fatalf("Down in Songs tab selected %q, want song:Song-3", a.searchSel)
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.searchSel != "song:Song-6" {
		t.Fatalf("Down in Songs tab selected %q, want song:Song-6", a.searchSel)
	}

	// Whole group of 6 albums keeps the same 5-column layout as Overview at
	// 960 DIPs (row 0 = 5, row 1 = 1), so Album-5 sits on row 1 col 0 and Up
	// moves to Album-0 on row 0 before focusing the Albums tab.
	a2, tt2 := gridSearchApp(6, 0, 0, 0)
	a2.focusGroup("albums")
	tt2.Frame()
	tt2.Key(0, ui.KeyDown)
	tt2.Frame()
	tt2.Key(0, ui.KeyEnd)
	tt2.Frame()
	if a2.searchSel != "album:Album-5" {
		t.Fatalf("End selected %q, want album:Album-5", a2.searchSel)
	}
	tt2.Key(0, ui.KeyUp)
	tt2.Frame()
	if a2.searchSel != "album:Album-0" {
		t.Fatalf("Up from 6th tile on row 1 selected %q, want album:Album-0", a2.searchSel)
	}
	tt2.Key(0, ui.KeyUp)
	tt2.Frame()
	if !tt2.Focused("Albums") {
		t.Fatalf("Up from row 0 did not focus Albums tab (searchSel=%q)", a2.searchSel)
	}
}

func TestSearchTopTabsThreeTierFlow(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt := gridSearchApp(5, 6, 0, 3)

	// Start by clicking the search field (rt.focusVisible == false), then
	// navigate Down -> Up -> Right x4 -> Down -> Up -> Up.
	if err := tt.Click(fieldLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.searchSel != "album:Album-0" || tt.Focused(fieldLabel) {
		t.Fatalf("Down from field: sel=%q fieldFocused=%v", a.searchSel, tt.Focused(fieldLabel))
	}

	// Up from row 1 focuses the active tab (Overview) with tabsKeyed set so
	// its keyboard focus ring renders even after the earlier mouse click.
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if !tt.Focused("Overview") || !a.tabsKeyed || a.searchSel != "" {
		t.Fatalf("Up from row 1: Overview focused=%v tabsKeyed=%v sel=%q", tt.Focused("Overview"), a.tabsKeyed, a.searchSel)
	}

	// Switch tabs right to Artists: Overview -> Albums -> Songs -> Playlists -> Artists.
	for _, want := range []struct{ focus, label string }{
		{"albums", "Albums"},
		{"songs", "Songs"},
		{"playlists", "Playlists"},
		{"artists", "Artists"},
	} {
		tt.Key(0, ui.KeyRight)
		tt.Frame()
		if a.Store.Search.Focus != want.focus || !tt.Focused(want.label) {
			t.Fatalf("Right tab step: focus=%q (want %q), %q focused=%v", a.Store.Search.Focus, want.focus, want.label, tt.Focused(want.label))
		}
	}

	// Down from Artists tab lands on the first artist.
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.searchSel != "artist:Artist-0" || tt.Focused("Artists") {
		t.Fatalf("Down from Artists tab: sel=%q tabFocused=%v", a.searchSel, tt.Focused("Artists"))
	}

	// Up back to Artists tab, then Up again returns to the search field.
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if !tt.Focused("Artists") {
		t.Fatalf("Up from artist row 0 did not focus Artists tab")
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if !tt.Focused(fieldLabel) {
		t.Fatalf("Up from Artists tab did not return focus to search field")
	}

	// Empty active tab (Playlists has 0 hits): Down from field focuses the
	// active Playlists tab instead of getting stuck.
	a.focusGroup("playlists")
	a.FocusField()
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if !tt.Focused("Playlists") {
		t.Fatalf("Down from field on empty Playlists tab did not focus Playlists tab")
	}
	// Pressing Down on the empty tab keeps focus on the tab rather than
	// dropping it.
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if !tt.Focused("Playlists") {
		t.Fatalf("Down on empty Playlists tab lost focus from Playlists")
	}
}

func TestSearchArtistView2DNavAndBackButton(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt := gridSearchApp(3, 0, 0, 2)
	artistAlbums := make([]client.SearchHit, 8)
	for i := range artistAlbums {
		artistAlbums[i] = client.SearchHit{Type: "album", ID: fmt.Sprintf("aa-%d", i), Name: fmt.Sprintf("Release %d", i), ArtistName: "Utada"}
	}

	// Open Artist-1 via keyboard (Down -> End -> Enter).
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	if a.searchSel != "artist:Artist-1" {
		t.Fatalf("End selected %q, want artist:Artist-1", a.searchSel)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.Store.Search.Artist.ID != "Artist-1" || !a.artistOpenedByKeys {
		t.Fatalf("Enter on artist: ID=%q openedByKeys=%v", a.Store.Search.Artist.ID, a.artistOpenedByKeys)
	}
	a.Store.Search.Artist.Status = store.SearchReady
	a.Store.Search.Artist.Albums = client.HitGroup{Items: artistAlbums}
	tt.Frame()

	// 8 albums at 960 DIPs -> 5 cols (rows: 5, 3).
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.searchSel != "album:aa-0" {
		t.Fatalf("Down in artist view selected %q, want album:aa-0", a.searchSel)
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if a.searchSel != "album:aa-1" {
		t.Fatalf("Right in artist view selected %q, want album:aa-1", a.searchSel)
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.searchSel != "album:aa-6" {
		t.Fatalf("Down in artist view selected %q, want album:aa-6", a.searchSel)
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if a.searchSel != "album:aa-1" {
		t.Fatalf("Up in artist view selected %q, want album:aa-1", a.searchSel)
	}

	// Up from first row focuses the Back to the results button.
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if !tt.Focused("Back to the results") {
		t.Fatalf("Up from row 0 of artist albums did not focus Results button")
	}
	// Up from Results button returns to search field; Down returns to artist albums.
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if !tt.Focused(fieldLabel) {
		t.Fatalf("Up from Results button did not focus search field")
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.searchSel != "album:aa-0" {
		t.Fatalf("Down from field in artist view selected %q, want album:aa-0", a.searchSel)
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if !tt.Focused("Back to the results") {
		t.Fatalf("Up did not focus Results button")
	}
	// Enter on Results button returns to search results with keyboard focus on the artist.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.Store.Search.Artist.ID != "" || a.searchSel != "artist:Artist-1" || !a.searchKeyed {
		t.Fatalf("Enter on Results: artistID=%q sel=%q keyed=%v", a.Store.Search.Artist.ID, a.searchSel, a.searchKeyed)
	}

	// Opening an artist by mouse click and pressing Escape must not leave a
	// focus ring on the artist avatar.
	if err := tt.Click("Artist 1"); err != nil {
		t.Fatalf("click Artist 1: %v", err)
	}
	tt.Frame()
	if a.Store.Search.Artist.ID != "Artist-1" || a.artistOpenedByKeys {
		t.Fatalf("click artist: ID=%q openedByKeys=%v", a.Store.Search.Artist.ID, a.artistOpenedByKeys)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.Store.Search.Artist.ID != "" {
		t.Fatalf("Escape did not close artist view")
	}
	if a.searchKeyed {
		t.Errorf("Escape after mouse-clicked artist left searchKeyed=true (stray focus ring)")
	}
}

func TestSearchEscapeUnwindAndRegionMenuIsolation(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt := searchWithRegions("dark", 1280, 800, "us", "jp", "gb")
	// Open the 3-region select menu and press arrow keys: background search
	// grid must not steal selection or focus.
	if err := tt.Click("Region"); err != nil {
		t.Fatalf("click Region: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.searchSel != "" {
		t.Fatalf("arrow keys in Region menu leaked into searchSel=%q", a.searchSel)
	}
	// Escape closes the popup menu first without clearing the search text.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.Store.Omni.Text != "yorushika" {
		t.Fatalf("Escape on Region menu cleared search text: %q", a.Store.Omni.Text)
	}

	// Layered Escape unwind from Overview tab -> search field -> clear field.
	a.FocusField()
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if !tt.Focused("Overview") {
		t.Fatalf("expected Overview tab focused")
	}
	// Escape on Overview tab returns focus to search field without erasing query.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !tt.Focused(fieldLabel) || a.Store.Omni.Text != "yorushika" {
		t.Fatalf("Escape on Overview tab: fieldFocused=%v text=%q", tt.Focused(fieldLabel), a.Store.Omni.Text)
	}
	// Switch to Albums tab via click, press Escape -> back to Overview.
	if err := tt.Click("Albums"); err != nil {
		t.Fatalf("click Albums: %v", err)
	}
	tt.Frame()
	if a.Store.Search.Focus != "albums" {
		t.Fatalf("expected Albums tab active")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.Store.Search.Focus != "" || !tt.Focused(fieldLabel) || a.Store.Omni.Text != "yorushika" {
		t.Fatalf("Escape in Albums tab: focus=%q fieldFocused=%v text=%q", a.Store.Search.Focus, tt.Focused(fieldLabel), a.Store.Omni.Text)
	}
	// Next Escape clears the field.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.Store.Omni.Text != "" {
		t.Fatalf("final Escape left text %q", a.Store.Omni.Text)
	}

	// Clicking a tab after keyboard-focusing Overview clears tabsKeyed so no
	// stale focus ring remains after mouse interaction.
	a2, tt2 := searchWithRegions("dark", 1280, 800, "us", "jp")
	tt2.Key(0, ui.KeyDown)
	tt2.Frame()
	tt2.Key(0, ui.KeyUp)
	tt2.Frame()
	if !a2.tabsKeyed {
		t.Fatalf("expected tabsKeyed=true after Up into Overview tab")
	}
	if err := tt2.Click("Songs"); err != nil {
		t.Fatalf("click Songs: %v", err)
	}
	tt2.Frame()
	if a2.tabsKeyed {
		t.Errorf("clicking Songs tab left tabsKeyed=true")
	}

	// Two-region segmented switch: Up returns to search field, Down enters results.
	if err := tt2.Click("United States"); err != nil {
		t.Fatalf("click United States: %v", err)
	}
	tt2.Frame()
	tt2.Key(0, ui.KeyUp)
	tt2.Frame()
	if !tt2.Focused(fieldLabel) {
		t.Errorf("Up from 2-region switch did not focus search field")
	}
	if err := tt2.Click("United States"); err != nil {
		t.Fatalf("click United States: %v", err)
	}
	tt2.Frame()
	tt2.Key(0, ui.KeyDown)
	tt2.Frame()
	if a2.searchSel == "" {
		t.Errorf("Down from 2-region switch did not enter results grid")
	}
}

func TestSearchSevenCompleteAlbumsKeepConsistentColumnsAt960(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	// Verify gridCellWidth never exceeds width under MyGo's left-to-right
	// float32 wrap accumulation across widths and column counts.
	for _, gap := range []float32{tileGap, songGap} {
		for w := float32(280); w <= 1200; w += 7 {
			for cols := 1; cols <= 12; cols++ {
				cell := uikit.GridCellWidth(w, gap, cols)
				if cell <= 0 {
					continue
				}
				sum := cell
				for i := 1; i < cols; i++ {
					sum += gap
					sum += cell
				}
				if sum > w {
					t.Fatalf("gridCellWidth(%.1f, %.1f, %d) = %g -> accumulated %g > %.1f", w, gap, cols, cell, sum, w)
				}
			}
		}
	}

	assertFiveColTwoRows := func(t *testing.T, tt *ui.Tester, labels []string, wantWidth float32) {
		t.Helper()
		first, ok := tt.Find(labels[0])
		if !ok {
			t.Fatalf("missing first tile %q", labels[0])
		}
		if wantWidth > 0 && math.Abs(float64(first.W-wantWidth)) > 0.5 {
			t.Fatalf("first tile width = %.2f, want %.2f (matching Overview)", first.W, wantWidth)
		}
		for i, lbl := range labels[1:5] {
			r, ok := tt.Find(lbl)
			if !ok {
				t.Fatalf("missing row-0 tile %q", lbl)
			}
			if r.Y != first.Y {
				t.Fatalf("row-0 tile %q wrapped: y=%.2f, want %.2f", lbl, r.Y, first.Y)
			}
			if math.Abs(float64(r.W-first.W)) > 0.5 {
				t.Fatalf("row-0 tile[%d] %q width=%.2f, want %.2f", i+1, lbl, r.W, first.W)
			}
		}
		row1First, ok := tt.Find(labels[5])
		if !ok {
			t.Fatalf("missing row-1 tile %q", labels[5])
		}
		if row1First.Y <= first.Y+first.H {
			t.Fatalf("6th tile %q did not wrap to row 1: y=%.2f vs row0 bottom=%.2f", labels[5], row1First.Y, first.Y+first.H)
		}
		if math.Abs(float64(row1First.W-first.W)) > 0.5 || math.Abs(float64(row1First.X-first.X)) > 0.5 {
			t.Fatalf("6th tile %q rect=%v, want aligned with row-0 col-0 X=%.2f W=%.2f", labels[5], row1First, first.X, first.W)
		}
		row1Second, ok := tt.Find(labels[6])
		if !ok {
			t.Fatalf("missing row-1 tile %q", labels[6])
		}
		if row1Second.Y != row1First.Y {
			t.Fatalf("7th tile %q y=%.2f, want same row as 6th tile %.2f", labels[6], row1Second.Y, row1First.Y)
		}
	}

	// 1. Focused Albums group with 7 complete albums at 960 DIPs keeps the same
	// 5-column grid as Overview (5 on row 0, 2 on row 1).
	a, tt := gridSearchApp(7, 0, 0, 0)
	overviewFirst, ok := tt.Find("Album 0")
	if !ok {
		t.Fatal("Overview missing Album 0")
	}
	a.focusGroup("albums")
	tt.Frame()
	if a.searchWidth != 960 || uikit.TileColumns(a.searchWidth) != 5 {
		t.Fatalf("unexpected layout: width=%.1f cols=%d", a.searchWidth, uikit.TileColumns(a.searchWidth))
	}
	albumLabels := make([]string, 7)
	for i := range albumLabels {
		albumLabels[i] = fmt.Sprintf("Album %d", i)
	}
	assertFiveColTwoRows(t, tt, albumLabels, overviewFirst.W)

	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.searchSel != "album:Album-0" {
		t.Fatalf("Down selected %q, want album:Album-0", a.searchSel)
	}
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	if a.searchSel != "album:Album-6" {
		t.Fatalf("End selected %q, want album:Album-6", a.searchSel)
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if a.searchSel != "album:Album-1" {
		t.Fatalf("Up from 7th album (row 1 col 1) selected %q, want album:Album-1", a.searchSel)
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if !tt.Focused("Albums") {
		t.Fatalf("Up from row 0 did not focus Albums tab (sel=%q)", a.searchSel)
	}

	// 2. Artist detail view with 7 complete albums at 960 DIPs also keeps 5 columns.
	a2, tt2 := gridSearchApp(2, 0, 0, 1)
	releases := make([]client.SearchHit, 7)
	releaseLabels := make([]string, 7)
	for i := range releases {
		releaseLabels[i] = fmt.Sprintf("Release %d", i)
		releases[i] = client.SearchHit{Type: "album", ID: fmt.Sprintf("aa-%d", i), Name: releaseLabels[i], ArtistName: "Utada"}
	}
	tt2.Key(0, ui.KeyDown)
	tt2.Frame()
	tt2.Key(0, ui.KeyEnd)
	tt2.Frame()
	tt2.Key(0, ui.KeyEnter)
	tt2.Frame()
	a2.Store.Search.Artist.Status = store.SearchReady
	a2.Store.Search.Artist.Albums = client.HitGroup{Items: releases}
	a2.Sync()
	tt2.Frame()
	assertFiveColTwoRows(t, tt2, releaseLabels, overviewFirst.W)

	tt2.Key(0, ui.KeyDown)
	tt2.Frame()
	if a2.searchSel != "album:aa-0" {
		t.Fatalf("Down in 7-album artist view selected %q, want album:aa-0", a2.searchSel)
	}
	tt2.Key(0, ui.KeyEnd)
	tt2.Frame()
	if a2.searchSel != "album:aa-6" {
		t.Fatalf("End in 7-album artist view selected %q, want album:aa-6", a2.searchSel)
	}
	tt2.Key(0, ui.KeyUp)
	tt2.Frame()
	if a2.searchSel != "album:aa-1" {
		t.Fatalf("Up from 7th artist album (row 1 col 1) selected %q, want album:aa-1", a2.searchSel)
	}
	tt2.Key(0, ui.KeyUp)
	tt2.Frame()
	if !tt2.Focused("Back to the results") {
		t.Fatalf("Up from row 0 in artist view did not focus Results button (sel=%q)", a2.searchSel)
	}
}
