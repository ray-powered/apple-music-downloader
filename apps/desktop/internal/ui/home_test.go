package ui

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/internal/client"
	"amdl/internal/domain"
)

const fieldLabel = "Paste links or search Apple Music"

func TestHomeShortcutConcentricWithField(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenHome
	tt := stillTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.SetScale(2)
	tt.Frame()

	label, ok := tt.Find(shortcutLabel)
	if !ok {
		t.Fatal("missing shortcut in empty search field")
	}
	// The two borders enclosing the label are the field and its shortcut.
	// Exclude the focus ring outside the field.
	scene := tt.Scene()
	var field, hint ui.Rect
	for _, op := range scene.Ops {
		r := op.Rect
		if op.Border[0] == 0 || !r.Contains(label.Center().X*scene.Scale, label.Center().Y*scene.Scale) {
			continue
		}
		if r.H == fieldHeight*scene.Scale {
			field = ui.Rect(r)
		} else if r.H < fieldHeight*scene.Scale {
			hint = ui.Rect(r)
			if op.Radii[1] < r.H/2 || op.Radii[2] < r.H/2 {
				t.Errorf("shortcut is not a capsule: height=%g radii=%v", r.H, op.Radii)
			}
		}
	}
	assertConcentricTrailingInset(t, "search shortcut", field, hint)
}

func TestFieldShortcutCommandHeight(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	// Use the app's face without changing font selection for other tests.
	const family = "Field Shortcut Test"
	data, err := fonts.ReadFile("fonts/JetBrainsMono-Medium.ttf")
	if err != nil {
		t.Fatal(err)
	}
	if err := ui.RegisterFont(data, family); err != nil {
		t.Fatal(err)
	}
	tt := stillTester(func() {
		fieldShortcutHint("⌘L").Style(style.Font(family))
	}, 80, 24)
	t.Cleanup(tt.Close)
	tt.SetScale(2)
	tt.Frame()
	glyphs := tt.Scene().Glyphs
	if len(glyphs) != 2 {
		t.Fatalf("got %d glyphs for ⌘L", len(glyphs))
	}
	// Rasterized glyph boxes can include a pixel of antialiasing.
	cmd, key := glyphs[0], glyphs[1]
	if abs32(cmd.Y-key.Y) > 1 || abs32((cmd.Y+cmd.H)-(key.Y+key.H)) > 1 {
		t.Errorf("vertical bounds at 2x: ⌘ %g..%g, L %g..%g", cmd.Y, cmd.Y+cmd.H, key.Y, key.Y+key.H)
	}
}

func TestFocusFieldOpensHomeFromAnotherScreen(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenQueue
	tt := ui.NewTester(a.View, 1280, 800)
	if tt.HasText(fieldLabel) {
		t.Fatal("the queue shows home's field")
	}
	tt.Key(ui.Cmd, ui.KeyL)
	tt.Frame()
	if a.Screen != ScreenHome || !tt.Focused(fieldLabel) {
		t.Errorf("after Cmd+L: screen %v, field focused %v", a.Screen, tt.Focused(fieldLabel))
	}
	tt.Key(ui.Cmd, ui.Key2)
	tt.Frame()
	if a.Screen != ScreenQueue {
		t.Errorf("Cmd+2 shows screen %v, want the queue", a.Screen)
	}
}

// A pasted link of what amdl's record already holds says so before the
// submit: a song downloaded, as an album whole, reads "In your library" and
// starts nothing, while a song not downloaded stays Ready.
func TestAPastedLinkOfADownloadedSongReadsInYourLibrary(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenHome
	s := a.Store
	held, fresh := "https://music.apple.com/cn/song/x/1", "https://music.apple.com/cn/song/y/2"
	s.SetOmniText(held + "\n" + fresh)
	rec := func(song domain.AudioState) *domain.ResourceMark {
		return &domain.ResourceMark{Kind: domain.ResourceAlbum, ID: "9", State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1, SongState: song}
	}
	for i, l := range s.Omni.Links {
		l.State = store.LinkReady
		l.Lookup = client.Lookup{Type: "song", ID: fmt.Sprint(i + 1), Title: fmt.Sprint("Song ", i+1), Storefront: "cn", TrackCount: 1}
	}
	s.Omni.Links[0].Lookup.Resource = rec(domain.AudioDone)
	s.Omni.Links[1].Lookup.Resource = rec("")
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Frame()
	if !tt.HasText("In your library") || !tt.HasText("Ready") {
		t.Errorf("want one link in your library and one ready: %q", tt.Texts())
	}
	if got := s.Startable(); len(got) != 1 || got[0].URL != fresh {
		t.Errorf("a submit would start %v, want only the song not downloaded", got)
	}
	if _, ok := tt.Find("Download 1 song"); !ok {
		t.Errorf("the dock does not offer the one song: %q", tt.Texts())
	}
}

// A group with no hits, chosen by its tab, answers inside the tab: the tabs
// and the way back stay, so the other groups are one click away.
func TestAnEmptyGroupKeepsTheTabsAndTheWayBack(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	s := a.Store
	s.SetOmniText("one last kiss")
	s.WantSearch("one last kiss")
	album := client.SearchHit{Type: "album", ID: "1", Name: "One Last Kiss", ArtistName: "Utada"}
	artist := client.SearchHit{Type: "artist", ID: "3", Name: "Utada Hikaru"}
	s.Search.Result = &client.SearchResult{
		Albums:  &client.HitGroup{Items: []client.SearchHit{album}},
		Artists: &client.HitGroup{Items: []client.SearchHit{artist}},
	}
	s.Search.Status = store.SearchReady
	tt := ui.NewTester(a.View, 1280, 800)
	a.FocusField()
	tt.Frame()
	a.focusGroup("playlists")
	tt.Frame()
	if tt.HasText("Nothing found for “one last kiss”") {
		t.Fatalf("an empty group stands for the whole search: %q", tt.Texts())
	}
	for _, want := range []string{"Albums", "Songs", "Playlists", "Artists", "No playlists for “one last kiss”"} {
		if !tt.HasText(want) {
			t.Errorf("no %q with Playlists chosen and empty: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("Artists"); err != nil {
		t.Fatalf("the Artists tab is gone: %v in %q", err, tt.Texts())
	}
	tt.Frame()
	if s.Search.Focus != "artists" || !tt.HasText("Utada Hikaru") {
		t.Errorf("Artists tab: focus %q, texts %q", s.Search.Focus, tt.Texts())
	}
	a.focusGroup("playlists")
	tt.Frame()
	if err := tt.Click("Overview"); err != nil {
		t.Fatalf("the way back is gone: %v in %q", err, tt.Texts())
	}
	tt.Frame()
	if s.Search.Focus != "" || !tt.HasText("One Last Kiss") {
		t.Errorf("Overview: focus %q, texts %q", s.Search.Focus, tt.Texts())
	}
	// Only when every group is empty does the search answer as a whole.
	s.Search.Result = &client.SearchResult{}
	a.focusGroup("playlists")
	tt.Frame()
	if !tt.HasText("Nothing found for “one last kiss”") {
		t.Errorf("no group has hits: %q", tt.Texts())
	}
}

// Switching from a lit Queue screen to an empty Home screen fades the album
// backdrop out smoothly over ui.Smooth. While that backdrop is still fading,
// Home's SoftShadow must composite over the live backdrop instead of punching
// an opaque solid-Ground white/dark halo around the search box.
func TestHomeShadowDoesNotPunchHaloOverFadingQueueBackdrop(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Theme = "light"
	a.FlatBackdrop = false
	a.PageMotion = true
	a.Screen = ScreenQueue
	a.Store.Loaded = true
	a.Store.Jobs = []*store.Job{{
		Job: domain.Job{
			ID:             "job-1",
			Type:           "album",
			Title:          "Datte Boku wa",
			ArtistName:     "Hoshimachi Suisei",
			Status:         domain.JobCompleted,
			ArtworkBgColor: "#223366",
		},
	}}
	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.SetScale(1)
	tt.Frame()

	// Switch to Home and advance briefly so Queue's radial glow is still
	// visibly easing out behind the search box.
	a.Go(ScreenHome)
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	fieldRect, ok := tt.Find(fieldLabel)
	if !ok {
		t.Fatalf("search field not found on Home: %q", tt.Texts())
	}
	img := testImage(t, tt)
	cx := int(fieldRect.X + fieldRect.W/2)
	// Sample inside the shadow halo above the search box (where boxShadow > 0.0001
	// would overwrite the fading backdrop with solid Ground #f6f7fa) vs just
	// outside the halo above it.
	insideY := int(fieldRect.Y) - 24
	outsideY := int(fieldRect.Y) - 70
	if insideY < 10 || outsideY < 10 {
		t.Fatalf("unexpected field Y=%.1f", fieldRect.Y)
	}
	meanLuma := func(y int) float64 {
		var sum float64
		for dx := -10; dx <= 10; dx++ {
			c := img.RGBAAt(cx+dx, y)
			sum += 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
		}
		return sum / 21.0
	}
	inside := meanLuma(insideY)
	outside := meanLuma(outsideY)
	// A drop shadow may gently darken the backdrop, never brighten it into a
	// pale halo above the fading album glow.
	if inside > outside+1.5 {
		t.Fatalf("white halo punched through fading backdrop: insideShadow(y=%d)=%.2f > outside(y=%d)=%.2f",
			insideY, inside, outsideY, outside)
	}
}

// Browser/WASM sessions skip automatic search-field focus when landing on or
// navigating back to Home so mobile browsers do not pop up the on-screen
// keyboard unprompted. Explicit actions (clicking the field or Cmd/Ctrl+L)
// still focus the field.
func TestBrowserSessionDoesNotAutoFocusHomeSearchField(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, tc := range []struct {
		name  string
		setup func(*App)
	}{
		{name: "browser-console", setup: func(a *App) { a.BrowserConsole = true }},
		{name: "browser-demo", setup: func(a *App) { a.BrowserDemo = &BrowserDemo{Label: "Demo"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newTestApp(remoteSettings())
			tc.setup(a)
			a.Screen = ScreenQueue
			tt := ui.NewTester(a.View, 1280, 800)
			t.Cleanup(tt.Close)
			tt.Frame()

			// Navigating to Home must not auto-focus the search field.
			a.Go(ScreenHome)
			tt.Frame()
			tt.Frame()
			if tt.Focused(fieldLabel) {
				t.Fatalf("%s: Go(ScreenHome) unexpectedly auto-focused search field", tc.name)
			}

			// Returning from Album Detail to Home via Back must not auto-focus.
			a.push(ScreenAlbum)
			tt.Frame()
			a.Back()
			tt.Frame()
			tt.Frame()
			if tt.Focused(fieldLabel) {
				t.Fatalf("%s: Back() to Home unexpectedly auto-focused search field", tc.name)
			}

			// Explicit Cmd+L shortcut still focuses the field.
			tt.Key(ui.Cmd, ui.KeyL)
			tt.Frame()
			if !tt.Focused(fieldLabel) {
				t.Fatalf("%s: Cmd+L did not focus search field", tc.name)
			}

			// Navigating back to Home via Go clears focus again; tapping the
			// search box directly focuses it.
			a.Go(ScreenQueue)
			tt.Frame()
			a.Go(ScreenHome)
			tt.Frame()
			tt.Frame()
			if tt.Focused(fieldLabel) {
				t.Fatalf("%s: returning to Home auto-focused search field", tc.name)
			}
			if err := tt.Click(fieldLabel); err != nil {
				t.Fatalf("%s: click search field: %v", tc.name, err)
			}
			tt.Frame()
			if !tt.Focused(fieldLabel) {
				t.Fatalf("%s: clicking search field did not focus it", tc.name)
			}
		})
	}
}

// Clicking the search box's clear ("×") button must empty the field and dismiss
// search results in browser/WASM sessions (where autoFocusHome is false) as
// well as on native desktop, without auto-focusing the field on browser
// sessions.
func TestClearButtonClearsSearchInBrowserSessions(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, tc := range []struct {
		name      string
		setup     func(*App)
		wantFocus bool
	}{
		{name: "desktop", setup: func(*App) {}, wantFocus: true},
		{name: "browser-console", setup: func(a *App) { a.BrowserConsole = true }, wantFocus: false},
		{name: "browser-demo", setup: func(a *App) { a.BrowserDemo = &BrowserDemo{Label: "Demo"} }, wantFocus: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newTestApp(remoteSettings())
			tc.setup(a)
			a.Screen = ScreenHome
			s := a.Store
			s.SetOmniText("mygo")
			s.WantSearch("mygo")
			s.Search.Result = &client.SearchResult{
				Albums: &client.HitGroup{Items: []client.SearchHit{{
					Type:       "album",
					ID:         "1",
					Name:       "Meisekiha",
					ArtistName: "MyGO!!!!!",
				}}},
			}
			s.Search.Status = store.SearchReady

			tt := ui.NewTester(a.View, 1280, 800)
			t.Cleanup(tt.Close)
			tt.Frame()

			if !tt.HasText("Meisekiha") {
				t.Fatalf("%s: search results did not render before clear: %q", tc.name, tt.Texts())
			}
			// Simulate the normal typing flow where the field is focused before
			// clicking the clear button.
			if err := tt.Click(fieldLabel); err != nil {
				t.Fatalf("%s: focus search field: %v", tc.name, err)
			}
			tt.Frame()
			if err := tt.Click("Clear the field"); err != nil {
				t.Fatalf("%s: click clear button: %v", tc.name, err)
			}
			tt.Frame()
			tt.Frame()

			if s.Omni.Text != "" {
				t.Fatalf("%s: Store.Omni.Text = %q, want empty", tc.name, s.Omni.Text)
			}
			if got := a.sig.fieldTxt.Peek(); got != "" {
				t.Fatalf("%s: fieldTxt signal = %q, want empty", tc.name, got)
			}
			if s.Search.Term != "" {
				t.Fatalf("%s: Store.Search.Term = %q, want empty", tc.name, s.Search.Term)
			}
			if tt.HasText("Meisekiha") {
				t.Fatalf("%s: search results remained visible after clear: %q", tc.name, tt.Texts())
			}
			if _, ok := tt.Find("Clear the field"); ok {
				t.Fatalf("%s: clear button stayed visible after clearing field", tc.name)
			}
			if got := tt.Focused(fieldLabel); got != tc.wantFocus {
				t.Fatalf("%s: field focused after clear = %v, want %v", tc.name, got, tc.wantFocus)
			}
		})
	}
}
