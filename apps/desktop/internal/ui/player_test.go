//go:build !js

package ui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/playerstate"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/updater"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

func TestPlaybackFollowsBackendAvailability(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, albums := searchApp(t)
	p := NewPlayback()
	a.Player = p
	var queue []listening.Track
	p.Play = func(tracks []listening.Track, start listening.Start) {
		queue = tracks
		p.Begin(tracks, start)
	}
	var command listening.Command
	p.Send = func(action string, value float64) {
		command = listening.Command{Action: action, Value: value}
	}
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()
	a.OpenAlbum(albums[0])
	page := &a.Store.Search.Album
	page.Status = store.SearchReady
	page.Album = client.Album{ID: albums[0].ID, Title: albums[0].Name, TrackCount: 3, DiscCount: 1, Tracks: []client.AlbumTrack{
		{ID: "101", TrackNumber: 1, DiscNumber: 1, Name: "First track"},
		{ID: "i.library", TrackNumber: 2, DiscNumber: 1, Name: "Not in the catalog"},
		{ID: "102", TrackNumber: 3, DiscNumber: 1, Name: "Second track"},
	}}
	a.Sync()
	for range 45 {
		tt.Frame()
	}
	r, ok := tt.Find("First track")
	if !ok {
		t.Fatalf("missing album: %v", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	for _, available := range []bool{false, true, false, true} {
		p.Available.Set(available)
		tt.Frame()
		for _, label := range []string{locales.PlayerPlay(), locales.PlayerPlayAll()} {
			if _, ok := tt.Find(label); ok != available {
				t.Fatalf("%q visible=%v with backend available=%v", label, ok, available)
			}
		}
		if after, ok := tt.Find("First track"); !ok || after != r {
			t.Fatalf("adding the control shifted the title: %v -> %v", r, after)
		}
	}
	if err := tt.Click(locales.PlayerPlay()); err != nil {
		t.Fatal(err)
	}
	if len(queue) != 2 || queue[0].ID != "101" || queue[1].ID != "102" {
		t.Fatalf("album queue: %v", queue)
	}
	p.Update(listening.Status{ID: "101", Playing: true, Duration: 100 * time.Second})
	tt.Frame()
	if err := tt.Click(locales.PlayerPause()); err != nil || command.Action != "pause" {
		t.Fatalf("pause: %v, %v", command, err)
	}
	seek, ok := tt.Find(locales.PlayerSeek())
	if !ok {
		t.Fatal("missing timeline")
	}
	tt.ClickAt(ui.Point{X: seek.X + seek.W/2, Y: seek.Y + seek.H/2})
	if command.Action != "seek" || command.Value < 49 || command.Value > 51 {
		t.Fatalf("seek halfway: %v", command)
	}
	if err := tt.Click(locales.PlayerQueue()); err != nil || p.expanded.Peek() {
		t.Fatalf("open queue: %v", err)
	}
	tt.Frame()
	if r, ok := tt.Find("Second track"); !ok || r.X >= sidebarWidth || r.Y >= seek.Y {
		t.Fatalf("queue did not open above the mini player: %v", r)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if r, ok := tt.Find("Second track"); !ok || r.X < sidebarWidth || p.expanded.Peek() || a.Screen != ScreenAlbum {
		t.Fatal("Escape should dismiss the queue, not leave the album")
	}
	p.Clear()
	tt.Frame()
	if _, ok := tt.Find(locales.PlayerSeek()); ok {
		t.Fatal("timeline survived stop")
	}
	a.playAlbum(2)
	if len(queue) != 2 || p.Current().ID != "102" || p.State.Peek().Index != 1 {
		t.Fatalf("starting after an unavailable track lost the beginning: %v, %+v", queue, p.State.Peek())
	}
}

func TestMiniPlayerQueuePopover(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	p := NewPlayback()
	a.Player = p
	q := make([]listening.Track, 40)
	for i := range q {
		q[i] = listening.Track{ID: "11", Title: fmt.Sprintf("Occurrence %d", i+1)}
	}
	p.Begin(q, listening.Start{Index: 37})
	p.Update(listening.Status{ID: "11", Index: 37, Playing: true, Volume: .6})
	var sent listening.Command
	p.Send = func(cmd string, value float64) { sent = listening.Command{Action: cmd, Value: value} }
	tt := stillTester(a.View, 1280, 560)
	defer tt.Close()
	tt.Frame()
	find := func(label string) ui.Rect {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing %q", label)
		}
		return r
	}
	queue, speaker, seek := find(locales.PlayerQueue()), find(locales.PlayerVolume()), find(locales.PlayerSeek())
	click := func(r ui.Rect) {
		tt.ClickAt(r.Center())
		tt.Frame()
		tt.Frame()
	}
	click(queue)
	next := find(q[38].Title)
	if p.expanded.Peek() || p.pane.Peek() != lyricsPane || next.X+next.W > sidebarWidth || next.Y >= seek.Y || find(locales.PlayerSeek()) != seek {
		t.Fatalf("queue jumped out of the sidebar or moved its anchor: %v, %v", next, queue)
	}
	// At the end of the queue only the top edge has more tracks beyond it.
	first, last := find("36"), find("40")
	topRow, botRow := find(q[35].Title), find(q[39].Title)
	panel := image.Rect(0, 0, sidebarWidth, 560)
	plain := captureForPixelCheck(t, tt, panel)
	a.EdgeFades = true
	a.Sync()
	tt.Frame()
	faded := captureForPixelCheck(t, tt, panel)
	current := find(q[37].Title)
	tt.MoveTo(next.Center())
	tt.Advance(time.Second)
	hover := captureForPixelCheck(t, tt, panel)
	click(next)
	if sent.Action != "playAt" || sent.Value != 38 {
		t.Fatalf("jump to repeated song: %v", sent)
	}
	p.Update(listening.Status{ID: "11", Index: 38, Playing: true, Volume: .6})
	tt.Frame()
	changed := captureForPixelCheck(t, tt, panel)
	number := find("39")
	t.Run("pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		// Measure foreground luminance contrast attenuation rather than raw RGB
		// whole-box MAD so thinner CoreText/DirectWrite glyphs at 1x scale don't
		// dilute the signal and Windows ClearType-vs-grayscale compositing on the
		// offscreen EdgeFades layer doesn't cause false RGB diffs on the unfaded edge.
		clearX := int(next.X) - 3
		cardBG := plain.RGBAAt(clearX, int(next.Center().Y))
		luma := func(c color.RGBA) float64 {
			return 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
		}
		bgLuma := luma(cardBG)
		edgeAttenuation := func(r ui.Rect) (fgPx int, atten float64) {
			b := plain.Bounds().Intersect(faded.Bounds())
			x0, y0 := max(int(math.Floor(float64(r.X))), b.Min.X), max(int(math.Floor(float64(r.Y))), b.Min.Y)
			x1, y1 := min(int(math.Ceil(float64(r.X+r.W))), b.Max.X), min(int(math.Ceil(float64(r.Y+r.H))), b.Max.Y)
			var plainInk, fadedInk float64
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					p0, p1 := plain.RGBAAt(x, y), faded.RGBAAt(x, y)
					c0 := math.Abs(luma(p0) - bgLuma)
					if c0 >= 6 {
						fgPx++
						plainInk += c0
						fadedInk += math.Abs(luma(p1) - bgLuma)
					}
				}
			}
			if plainInk <= 0 {
				return fgPx, 0
			}
			return fgPx, (plainInk - fadedInk) / plainInk
		}
		topRowPx, topRowAtten := edgeAttenuation(topRow)
		botRowPx, botRowAtten := edgeAttenuation(botRow)
		topNumPx, topNumAtten := edgeAttenuation(first)
		botNumPx, botNumAtten := edgeAttenuation(last)
		if topRowPx == 0 || botRowPx == 0 || topNumPx == 0 || botNumPx == 0 {
			t.Fatalf("missing rendered ink in edge rows: topRow=%d botRow=%d topNum=%d botNum=%d", topRowPx, botRowPx, topNumPx, botNumPx)
		}
		// Top edge (more tracks above) must visibly attenuate; bottom edge (at end
		// of list) must stay essentially unchanged across ClearType/grayscale layers.
		if topRowAtten < 0.20 || topNumAtten < 0.15 || math.Abs(botRowAtten) > 0.08 || math.Abs(botNumAtten) > 0.08 {
			t.Errorf("queue should fade only the edge with more tracks: topRow=%.2f topNum=%.2f botRow=%.2f botNum=%.2f",
				topRowAtten, topNumAtten, botRowAtten, botNumAtten)
		}
		// The left inset is clear of the row and of the player's seek rail.
		x := clearX
		if bg, card := faded.At(x, int(next.Center().Y)), faded.At(x, int(seek.Center().Y)); bg != card {
			t.Errorf("mini queue and player surfaces differ: %v vs %v", bg, card)
		}
		if regionDiffPixels(t, faded, hover, next) != 0 || regionDiffPixels(t, faded, hover, current) != 0 {
			t.Error("hovering a queue row changed its ink or covered the current song")
		}
		if regionDiffPixels(t, hover, changed, number) == 0 {
			t.Error("the new current song number did not change color")
		}
		x, y := int(next.X)+3, int(next.Center().Y)
		if hover.At(x, y) != changed.At(x, y) {
			t.Error("the current song gained a separate background")
		}
	})
	click(number)
	if sent.Action != "pause" {
		t.Fatalf("current row: %v", sent)
	}
	click(speaker)
	find(locales.PlayerMute())
	if _, ok := tt.Find("39"); ok {
		t.Fatal("volume and queue both open")
	}
	click(queue)
	find("39")
	if _, ok := tt.Find(locales.PlayerMute()); ok {
		t.Fatal("volume survived switching back to the queue")
	}
	click(queue)
	if _, ok := tt.Find("39"); ok {
		t.Fatal("second click did not close the queue")
	}
	click(queue)
	tt.Scroll(next.Center(), 0, -2000)
	tt.Advance(time.Second)
	find(q[0].Title)
	tt.ClickAt(ui.Point{X: 600, Y: 300})
	tt.Frame()
	if _, ok := tt.Find(q[0].Title); ok {
		t.Fatal("outside click did not dismiss the queue")
	}
}

// Starting a song from the last visible row used to push that very row out
// of the viewport. The connection and any active download must stay put too.
func TestPlaybackPreservesBrowserGeometry(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenQueue
	a.Store.Server.Accounts = []client.Account{{Enabled: true, AppleLibrary: true}}
	a.Store.Upgrades.Tools = []client.UpgradeTool{{State: client.UpgradeStateRunning}}
	a.Updater = &updater.Updater{State: updater.PhaseReadyToRestart, Installed: "2.5.4"}
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	a.Store.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Running: 1, Total: 1},
		Downloads:    []domain.Job{{ID: "j", Title: "Still downloading", Type: "album", Status: domain.JobRunning, TotalItems: 2}},
	})
	tt := stillTester(a.View, 1280, 560)
	defer tt.Close()
	tt.Frame()
	tt.Advance(sidebarSlide)
	find := func(label string) ui.Rect {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing %q", label)
		}
		return r
	}
	bounds := a.sig.mainSize.Peek()
	server, job := find(locales.SidebarConnectionSettings()), find(locales.SidebarDownloadingNow())
	p.Begin([]listening.Track{{ID: "101", Title: "Track"}}, listening.Start{})
	tt.Frame()
	dock, settings := find(locales.PlayerNow()), find(locales.NavSettings())
	if dock.X+dock.W > sidebarWidth || dock.Y+dock.H > job.Y || dock.Y < settings.Y+settings.H {
		t.Errorf("mini player outside the free space in the sidebar: %v, download %v", dock, job)
	}
	for _, st := range []listening.Status{
		{ID: "101", Playing: true, Duration: time.Minute}, {ID: "101", Failure: "account"}, {ID: "101", Duration: time.Minute},
	} {
		p.Update(st)
		tt.Frame()
		if got := a.sig.mainSize.Peek(); got != bounds || server != find(locales.SidebarConnectionSettings()) || job != find(locales.SidebarDownloadingNow()) || dock != find(locales.PlayerNow()) {
			t.Fatalf("playback moved browser or sidebar: %v -> %v, connection %v -> %v", bounds, got, server, find(locales.SidebarConnectionSettings()))
		}
	}
	tt.Resize(820, 560)
	tt.Frame()
	tt.Advance(sidebarSlide)
	if a.SidebarShown() || a.sig.mainSize.Peek().Height != 560 {
		t.Errorf("narrow window lost content: %v", a.sig.mainSize.Peek())
	}
	var action string
	p.Send = func(cmd string, _ float64) { action = cmd }
	if err := tt.Click(locales.PlayerPlay()); err != nil || action != "resume" {
		t.Fatalf("no control with sidebar hidden: %v, %s", err, action)
	}
	if err := tt.Click(locales.PlayerNow()); err != nil || !p.expanded.Peek() {
		t.Fatalf("cannot expand with sidebar hidden: %v", err)
	}
	tt.Key(0, ui.KeyEscape)
	p.Clear()
	tt.Frame()
	if _, ok := tt.Find(locales.PlayerNow()); ok {
		t.Fatal("mini player survived stop")
	}
}

func TestPlaybackStopFadesInPlaceAboveConnection(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen, a.PageMotion = ScreenHome, true
	p := NewPlayback()
	a.Player = p
	p.Begin([]listening.Track{{ID: "101", Title: "Song", Artist: "Artist"}}, listening.Start{})
	p.Update(listening.Status{ID: "101", Playing: true, Duration: time.Minute})
	tt := ui.NewTester(a.View, 1120, 720)
	defer tt.Close()
	tt.SetScale(1)
	tt.Advance(time.Second)
	player, ok := tt.Find(locales.PlayerNow())
	if !ok {
		t.Fatal("missing mini player")
	}
	server, ok := tt.Find(locales.SidebarConnectionSettings())
	if !ok {
		t.Fatal("missing connection card")
	}
	// Exiting elements leave hit testing before they stop painting.
	before := testImage(t, tt)
	p.Clear()
	tt.Advance(revealOutDuration / 4)
	during := testImage(t, tt)
	tt.Advance(revealOutDuration)
	after := testImage(t, tt)
	if n := regionDiffPixels(t, before, during, server); n != 0 {
		t.Errorf("player exit changed %d pixels on the connection card", n)
	}
	if regionDiffPixels(t, before, during, player) == 0 || regionDiffPixels(t, during, after, player) == 0 {
		t.Error("expected a partial fade at the original player position")
	}
}

func TestPlaybackHoverKeepsControlsNamedWithoutTooltips(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Begin([]listening.Track{{ID: "101", Title: "Song", Artist: "Artist"}}, listening.Start{})
	p.Update(listening.Status{ID: "101", Duration: time.Minute, Volume: .4})
	tt := stillTester(a.View, 1120, 720)
	defer tt.Close()
	tt.Frame()
	hover := func(names ...string) {
		t.Helper()
		for _, name := range names {
			if err := tt.Hover(name); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			if _, ok := tt.AccessByRole(ui.RoleTooltip, ""); ok {
				t.Errorf("tooltip covers the player over %q", name)
			}
		}
	}
	hover(locales.PlayerPlay(), locales.PlayerSeek(), locales.PlayerNow(), locales.PlayerVolume())
	if n, ok := tt.AccessNamed(locales.PlayerNow()); !ok || n.Description == "" {
		t.Fatal("the screen reader lost the current track")
	}
	if err := tt.Click(locales.PlayerNow()); err != nil {
		t.Fatal(err)
	}
	hover(locales.PlayerNext(), locales.PlayerShuffle(), locales.PlayerLyrics(), locales.PlayerCollapse(), locales.PlayerVolume(), "Song", "Artist")
}

func TestNowPlayingEdgesFollowPointerActivity(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Begin([]listening.Track{{ID: "101", Title: "Song"}}, listening.Start{})
	p.Update(listening.Status{ID: "101", Duration: time.Minute, Volume: .4})
	var sent string
	p.Send = func(cmd string, _ float64) { sent = cmd }
	tt := stillTester(a.View, 1120, 720)
	defer tt.Close()
	tt.Frame()
	if err := tt.Click(locales.PlayerNow()); err != nil {
		t.Fatal(err)
	}
	find := func(name string) ui.Rect {
		t.Helper()
		r, ok := tt.Find(name)
		if !ok {
			t.Fatalf("missing %q", name)
		}
		return r
	}
	center, volume := find(locales.PlayerPlay()), find(locales.PlayerVolume())
	tab := find(locales.PlayerQueue()).Center()
	checkTab := func(visible bool, want playerPane) {
		t.Helper()
		// Click checks hit testing before sending pointer events.
		if err := tt.Click(locales.PlayerQueue()); (err == nil) != visible {
			t.Fatalf("expected queue hit testing to be %v, click returned %v", visible, err)
		}
		if got := p.pane.Peek(); got != want {
			t.Fatalf("press at the queue button selected pane %d, want %d", got, want)
		}
	}
	tt.MoveTo(tab)
	tt.Advance(2 * time.Second)
	tt.MoveTo(ui.Point{X: tab.X + 1, Y: tab.Y})
	tt.Advance(2 * time.Second)
	checkTab(true, queuePane)
	tt.Advance(4 * time.Second)
	checkTab(false, queuePane)
	tt.HoldModifiers(ui.Shift)
	checkTab(false, queuePane)
	tt.HoldModifiers(0)
	if find(locales.PlayerPlay()) != center {
		t.Fatal("hiding edge controls moved the main transport")
	}
	tt.MoveTo(ui.Point{X: tab.X - 1, Y: tab.Y})
	checkTab(true, closedPane)
	tt.SetWindowActive(false)
	checkTab(false, closedPane)
	tt.SetWindowActive(true)
	tt.MoveTo(ui.Point{X: -20, Y: -20})
	checkTab(false, closedPane)
	tt.MoveTo(volume.Center())
	tt.PressButton(volume.Center(), 0, 1)
	tt.Advance(4 * time.Second)
	sent = ""
	tt.MoveTo(ui.Point{X: volume.X + 8, Y: volume.Center().Y})
	tt.ReleaseButton(volume.Center(), 0)
	if sent != "volume" {
		t.Fatal("idle timeout interrupted a volume drag")
	}
	tt.Advance(4 * time.Second)
	if err := tt.Focus(locales.PlayerQueue()); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	if p.pane.Peek() != queuePane {
		t.Fatal("keyboard cannot restore the queue")
	}
	tt.Key(0, ui.KeyEscape)
	if p.expanded.Peek() {
		t.Fatal("Escape no longer collapses the player")
	}
}

func TestNowPlayingBlocksInputToTheCoveredWindow(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenHome
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Begin([]listening.Track{{ID: "101", Title: "Track"}}, listening.Start{})
	p.Update(listening.Status{ID: "101", Playing: true, Duration: time.Minute})
	var sends []string
	p.Send = func(cmd string, _ float64) { sends = append(sends, cmd) }
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()
	settings, ok := tt.Find(locales.NavSettings())
	if !ok {
		t.Fatal("no sidebar")
	}
	if err := tt.Click(locales.PlayerNow()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.ClickAt(ui.Point{X: settings.X + 6, Y: settings.Y + settings.H/2})
	if a.Screen != ScreenHome {
		t.Error("pointer hit Settings through Now Playing")
	}
	for _, n := range tt.AccessAll() {
		if n.Name == locales.NavSettings() {
			t.Error("covered navigation still exposed to assistive technology")
		}
	}
	tt.Key(0, ui.KeySpace)
	if len(sends) != 1 || sends[0] != "pause" || !p.expanded.Peek() {
		t.Fatalf("Space while expanded: %v", sends)
	}
	tt.Key(0, ui.KeyEscape)
	if p.expanded.Peek() || a.Screen != ScreenHome {
		t.Fatal("Escape did not return to the original view")
	}
	a.FocusField()
	tt.Frame()
	tt.Key(0, ui.KeySpace)
	if len(sends) != 1 || !tt.Focused(fieldLabel) {
		t.Fatalf("player stole typing from the search field: %v", sends)
	}
}

func TestNowPlayingTopBarDragsWindow(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenHome
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Begin([]listening.Track{{ID: "101", Title: "Track"}}, listening.Start{})
	p.Update(listening.Status{ID: "101", Playing: true, Duration: time.Minute, Volume: .4})
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78})
	tt.Frame()
	if err := tt.Click(locales.PlayerNow()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	topMid := ui.Point{X: 560, Y: 26}
	tt.MoveTo(topMid)
	tt.Frame()

	for _, tc := range []struct {
		name string
		pane playerPane
	}{
		{"cover", closedPane},
		{"lyrics", lyricsPane},
		{"queue", queuePane},
	} {
		p.pane.Set(tc.pane)
		tt.Frame()
		if !tt.DragRegionAt(topMid) {
			t.Fatalf("%s view: top bar at %v is not a window drag region", tc.name, topMid)
		}
		if tt.DragRegionAt(ui.Point{X: 560, Y: 200}) {
			t.Fatalf("%s view: body below top bar unexpectedly drags the window", tc.name)
		}
		collapse, ok := tt.Find(locales.PlayerCollapse())
		if !ok {
			t.Fatalf("%s view: missing collapse button", tc.name)
		}
		if tt.DragRegionAt(collapse.Center()) {
			t.Fatalf("%s view: visible collapse button became a drag region", tc.name)
		}
		vol, ok := tt.Find(locales.PlayerVolume())
		if !ok {
			t.Fatalf("%s view: missing volume control", tc.name)
		}
		if tt.DragRegionAt(vol.Center()) {
			t.Fatalf("%s view: visible volume control became a drag region", tc.name)
		}
	}

	dragsBefore := tt.WindowDrags()
	tt.PressButton(topMid, 0, 1)
	tt.ReleaseButton(topMid, 0)
	if tt.WindowDrags() != dragsBefore+1 {
		t.Fatalf("WindowDrags = %d, want %d after pressing empty top bar", tt.WindowDrags(), dragsBefore+1)
	}

	// Staying idle fades the edge controls out while keeping the top strip draggable.
	tt.Advance(4 * time.Second)
	if !tt.DragRegionAt(topMid) {
		t.Fatal("top bar lost window drag region after edge controls faded out")
	}
}

func TestPauseDuringPlaybackStartup(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	p := NewPlayback()
	var sends []string
	p.Send = func(cmd string, _ float64) { sends = append(sends, cmd) }
	p.Begin([]listening.Track{{ID: "101"}, {ID: "102"}}, listening.Start{})
	p.toggle()
	// Multiple decoder ticks arrive before the paused song is ready.
	for range 2 {
		p.Update(listening.Status{ID: "101", Loading: true})
	}
	if sends[0] != "pause" || p.playing.Peek() {
		t.Fatalf("startup pause was lost: %v", sends)
	}
	p.toggle()
	p.Update(listening.Status{ID: "101", Loading: true})
	if sends[1] != "resume" || !p.playing.Peek() {
		t.Fatalf("could not resume during startup: %v", sends)
	}
	p.toggle()
	p.Update(listening.Status{ID: "102", Index: 1, Loading: true})
	p.toggle()
	if sends[3] != "pause" {
		t.Fatalf("old pause followed a new selection: %v", sends)
	}
}

func TestPlaybackSearchCoverPreservesSongDetails(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Art = nil
	p := NewPlayback()
	a.Player = p
	h := client.SearchHit{Type: "song", ID: "101", Name: "An unusually long song name", ArtistName: "Artist", ArtistID: "223", AlbumName: "Album",
		AlbumID: "337", URL: "https://music.apple.com/jp/song/title/101", ArtworkURL: "song-art"}
	a.Store.SetOmniText("song")
	a.Store.WantSearch("song")
	a.Store.Search.Result = &client.SearchResult{Songs: &client.HitGroup{Items: []client.SearchHit{h}}}
	a.Store.Search.Status = store.SearchReady
	p.Play = p.Begin
	p.Begin([]listening.Track{{ID: "99", Cover: "old"}}, listening.Start{})
	p.Update(listening.Status{ID: "99", Playing: true, Position: time.Minute})
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()
	open := a.tileActionLabel(tileLabelOpen, h.Name)
	before, ok := tt.Find(open)
	if !ok {
		t.Fatalf("no song result: %v", tt.Texts())
	}
	p.Available.Set(true)
	tt.Frame()
	if after, ok := tt.Find(open); !ok || before != after {
		t.Errorf("adding playback displaced search details: %v -> %v", before, after)
	}
	cover := ui.Point{X: before.X + before.H/2, Y: before.Y + before.H/2}
	tt.MoveTo(cover)
	if btn, ok := tt.Find(locales.PlayerPlay()); !ok || btn.Center() != cover || btn.W != before.H || btn.H != before.H {
		t.Errorf("cover and hover target are misaligned: %v, %v", before, btn)
	}
	tt.ClickAt(cover)
	started := p.Current()
	if st := p.State.Peek(); !st.Loading || st.Position != 0 || started.Cover != h.ArtworkURL {
		t.Fatalf("search click retained the previous track: %+v, %+v", started, st)
	}
	if started.ID != h.ID || started.ArtistID != h.ArtistID || started.AlbumID != h.AlbumID || started.Storefront != "jp" {
		t.Fatalf("search lost the song’s catalog relationships: %+v", started)
	}
}

func TestPlaybackDetailActionsSelectBeforeDecoder(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"album", "playlist", "job"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			ui.TakeTurn(t)
			a, hits := searchApp(t)
			a.Art = nil
			p := NewPlayback()
			p.Available.Set(true)
			p.Play = p.Begin
			a.Player = p
			if kind == "job" {
				j := detailFixture(time.Now())
				j.Items[0].AdamID, j.Items[0].ArtworkURL = "101", "first"
				j.Items[1].AdamID, j.Items[1].ArtworkURL = "102", "second"
				openFixture(a, j)
			} else {
				h := hits[0]
				h.Type = kind
				a.OpenAlbum(h)
				page := &a.Store.Search.Album
				page.Status = store.SearchReady
				page.Album = client.Album{ID: page.ID, Title: h.Name, TrackCount: 2, DiscCount: 1, Tracks: []client.AlbumTrack{
					{ID: "101", DiscNumber: 1, TrackNumber: 1, Name: "One", ArtworkURL: "first"},
					{ID: "102", DiscNumber: 1, TrackNumber: 2, Name: "Two", ArtworkURL: "second"},
				}}
				a.Sync()
			}
			p.Begin([]listening.Track{{ID: "99", Cover: "old"}}, listening.Start{})
			p.Update(listening.Status{ID: "99", Playing: true, Position: time.Minute})
			tt := stillTester(a.View, 1280, 800)
			defer tt.Close()
			tt.Advance(time.Second)
			check := func(id, art string) {
				t.Helper()
				if st := p.State.Peek(); !st.Loading || st.Position != 0 || p.Current().ID != id || p.Current().Cover != art {
					t.Fatalf("wanted %s immediately, got %+v, %+v", id, p.Current(), st)
				}
			}
			if err := tt.Click(locales.PlayerPlayAll()); err != nil {
				t.Fatal(err)
			}
			check("101", "first")
			p.Update(listening.Status{ID: "101", Playing: true, Position: time.Minute})
			tt.Frame()
			number, ok := tt.Find("2")
			if !ok {
				t.Fatal("missing track number")
			}
			tt.MoveTo(number.Center())
			tt.ClickAt(number.Center())
			check("102", "second")
		})
	}
}

func TestPlaybackSearchGlyphFollowsSleeveWithoutDimmingArtwork(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen, a.PageMotion, a.Theme = ScreenHome, true, "dark"
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p
	h := client.SearchHit{Type: "song", ID: "101", Name: "First", ArtworkBgColor: "d98f24"}
	tt := ui.NewTester(func() {
		a.ensureSignals()
		c := ui.Current()
		a.syncTheme(c)
		ui.OnCleanup(func() { a.forgetTheme(c) })
		a.songCard(h, func() client.SearchHit { return h }, h.ID, func() float32 { return 320 }, false, false)
	}, 340, 100)
	defer tt.Close()
	tt.SetScale(1)
	tt.SetDark(true)
	tt.MoveTo(ui.Point{X: 330, Y: 90})
	tt.Advance(time.Second)
	target, ok := tt.Find(locales.PlayerPlay())
	if !ok {
		t.Fatal("missing play target")
	}
	tt.MoveTo(ui.Point{X: 120, Y: target.Center().Y})
	tt.Advance(time.Second)
	if moved, ok := tt.Find(locales.PlayerPlay()); !ok || moved != target {
		t.Fatalf("play target moved with the sleeve: %v -> %v", target, moved)
	}
	withPlayer := cloneRGBA(testImage(t, tt))
	p.Available.Set(false)
	tt.Advance(time.Second)
	// Only a small patch around the glyph should change, left of the
	// stationary target's center as the sleeve slides away from the disc.
	without := testImage(t, tt)
	var changed image.Rectangle
	for y := int(target.Y); y < int(target.Y+target.H); y++ {
		for x := int(target.X); x < int(target.X+target.W); x++ {
			if withPlayer.RGBAAt(x, y) != without.RGBAAt(x, y) {
				changed = changed.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	if changed.Empty() || max(changed.Dx(), changed.Dy()) > int(target.W*2/3) || changed.Min.X+changed.Max.X >= int(2*target.Center().X) {
		t.Fatalf("expected only the shifted glyph and its shadow, got %v in %v", changed, target)
	}
}

func TestPlaybackDragSeeksOnceAndOnlyWithinTheSameSelection(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	p := NewPlayback()
	a.Player = p
	p.Begin([]listening.Track{{ID: "101"}, {ID: "102"}}, listening.Start{})
	st := listening.Status{ID: "101", Playing: true, Duration: 100 * time.Second}
	var hints []time.Duration
	st.SeekTarget = &playerstate.SeekTarget{Token: 1, Prepare: func(pos time.Duration) {
		hints = append(hints, pos)
	}}
	p.Update(st)
	var seeks []float64
	p.Send = func(cmd string, v float64) {
		if cmd == "seek" {
			seeks = append(seeks, v)
		}
	}
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()
	r, ok := tt.Find(locales.PlayerSeek())
	if !ok {
		t.Fatal("missing seek slider")
	}
	drag := func() {
		tt.PressButton(ui.Point{X: r.X + 10, Y: r.Center().Y}, 0, 1)
		tt.MoveTo(r.Center())
		st.Position += time.Second
		p.Update(st)
		tt.Frame()
	}
	drag()
	if len(seeks) != 0 || len(hints) < 2 || hints[0] < 0 || hints[0] >= 10*time.Second {
		t.Fatalf("drag should only prepare the pointer positions: hints=%v seeks=%v", hints, seeks)
	}
	prepared := hints[len(hints)-1]
	tt.ReleaseButton(r.Center(), 0)
	if len(seeks) != 1 || seeks[0] < 49 || seeks[0] > 51 || prepared != time.Duration(seeks[0]*float64(time.Second)) || hints[len(hints)-1] != prepared {
		t.Fatalf("release must leave the prepared target for Seek: hints=%v seeks=%v", hints, seeks)
	}

	drag()
	tt.CancelPress()
	if len(seeks) != 1 || hints[len(hints)-1] >= 0 {
		t.Fatalf("canceled drag: hints=%v seeks=%v", hints, seeks)
	}

	drag()
	// The same song can restart at the same index before the pointer lifts.
	st.SeekTarget = &playerstate.SeekTarget{Token: 2, Prepare: func(time.Duration) {
		t.Error("an earlier drag reached the new activation")
	}}
	p.Update(st)
	tt.Frame()
	tt.MoveTo(ui.Point{X: r.X + 20, Y: r.Center().Y})
	tt.ReleaseButton(r.Center(), 0)
	if len(seeks) != 1 || hints[len(hints)-1] >= 0 {
		t.Fatalf("superseded drag: hints=%v seeks=%v", hints, seeks)
	}
	st.SeekTarget = nil
	p.Update(st)
	drag()
	p.Update(listening.Status{ID: "102", Index: 1, Loading: true})
	tt.Frame()
	tt.ReleaseButton(r.Center(), 0)
	p.Update(listening.Status{ID: "102", Index: 1, Playing: true, Duration: time.Minute})
	tt.Frame()
	if len(seeks) != 1 {
		t.Fatalf("drag leaked into the following song: %v", seeks)
	}
	tt.ClickAt(r.Center())
	if len(seeks) != 2 || seeks[1] < 29 || seeks[1] > 31 {
		t.Fatalf("slider stayed captured after track change: %v", seeks)
	}
}

func TestNextAtQueueEndKeepsBothArrows(t *testing.T) {
	t.Parallel()
	for _, large := range []bool{false, true} {
		t.Run(fmt.Sprintf("large=%t", large), func(t *testing.T) {
			t.Parallel()
			checkNextAtQueueEnd(t, large)
		})
	}
}

func checkNextAtQueueEnd(t *testing.T, large bool) {
	ui.TakeTurn(t)
	p := NewPlayback()
	p.Begin([]listening.Track{{ID: "1"}}, listening.Start{})
	p.Send = func(cmd string, _ float64) { t.Errorf("disabled Next sent %q", cmd) }
	tt := stillTester(func() {
		applyTheme(&DarkTokens)
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(0, 0, 0))).Children(func() {
			p.transport(large, 0)
		})
	}, 400, 80)
	defer tt.Close()
	tt.SetScale(2)
	tt.Frame()
	next, ok := tt.Find(locales.PlayerNext())
	if !ok {
		t.Fatal("missing Next at the end of the queue")
	}
	if btn, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerNext()); !ok || !btn.Disabled {
		t.Fatalf("Next should start disabled at end of queue: %+v", btn)
	}
	dim := captureFrameForPixelCheck(t, tt)
	tt.ClickAt(next.Center())
	p.Update(listening.Status{ID: "1", Repeat: 2})
	tt.Advance(time.Second)
	if got, ok := tt.Find(locales.PlayerNext()); !ok || got != next {
		t.Fatalf("Next moved after enabling repeat: %v -> %v", next, got)
	}
	if btn, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerNext()); !ok || btn.Disabled {
		t.Fatalf("Next should be enabled for repeat: %+v", btn)
	}
	t.Run("arrows-pixels", func(t *testing.T) {
		lit := testImage(t, tt)
		// The two triangles must dim as one shape, including where their tips meet.
		r := image.Rect(int(2*next.X), int(2*next.Y), int(2*(next.X+next.W)), int(2*(next.Y+next.H)))
		interior := int(dim.RGBAAt(r.Min.X+r.Dx()/4, r.Min.Y+r.Dy()/2).R)
		for _, left := range []int{r.Min.X, r.Min.X + r.Dx()/2} {
			var on, off int
			for y := r.Min.Y; y < r.Max.Y; y++ {
				for x := left; x < left+r.Dx()/2; x++ {
					l, d := lit.RGBAAt(x, y).R, dim.RGBAAt(x, y).R
					if int(d) > interior+2 {
						t.Fatalf("Next has a bright seam at (%d,%d): %d vs interior %d", x, y, d, interior)
					}
					if l == 0 && d > 5 || l > 200 && d == 0 {
						t.Fatalf("Next changed shape at (%d,%d): enabled=%d disabled=%d", x, y, l, d)
					}
					on += int(l)
					off += int(d)
				}
			}
			if on == 0 || off*4 < on || off*2 > on {
				t.Fatalf("Next arrow at x=%d missing or incorrectly dimmed: enabled=%d disabled=%d", left, on, off)
			}
		}
	})
}

func TestTransportAnimatesGlyphsInsideFixedTargets(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	p := NewPlayback()
	p.Begin([]listening.Track{{ID: "1"}, {ID: "2"}}, listening.Start{})
	var commands []string
	p.Send = func(cmd string, _ float64) { commands = append(commands, cmd) }
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#242424"))).Children(func() {
			p.transport(true, 0)
		})
	}, 400, 80)
	defer tt.Close()
	tt.SetScale(1)
	tt.Frame()
	find := func(label string) ui.Rect {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok || r.W <= 0 || r.H <= 0 {
			t.Fatalf("missing %q", label)
		}
		return r
	}
	next, toggle := find(locales.PlayerNext()), find(locales.PlayerPause())
	rest := captureFrameForPixelCheck(t, tt)
	tt.MoveTo(next.Center())
	tt.Advance(200 * time.Millisecond)
	hover := captureFrameForPixelCheck(t, tt)
	if find(locales.PlayerNext()) != next {
		t.Error("hover moved the Next target")
	}
	tt.ClickAt(next.Center())
	tt.Advance(70 * time.Millisecond)
	skipping := captureFrameForPixelCheck(t, tt)
	if find(locales.PlayerNext()) != next {
		t.Error("Next moved during the skip")
	}
	tt.ClickAt(next.Center())
	tt.Advance(400 * time.Millisecond)
	skipped := captureFrameForPixelCheck(t, tt)
	tt.MoveTo(toggle.Center())
	tt.Advance(200 * time.Millisecond)
	hoverPause := captureFrameForPixelCheck(t, tt)
	tt.ClickAt(toggle.Center())
	tt.Advance(55 * time.Millisecond)
	middle := captureFrameForPixelCheck(t, tt)
	if find(locales.PlayerPlay()) != toggle {
		t.Error("pause changed the hit target")
	}
	tt.Advance(400 * time.Millisecond)
	paused := captureFrameForPixelCheck(t, tt)
	tt.ClickAt(toggle.Center())
	tt.Advance(400 * time.Millisecond)
	resumed := captureFrameForPixelCheck(t, tt)
	tt.MoveTo(ui.Point{X: 1, Y: 79})
	tt.Advance(200 * time.Millisecond)
	if !slices.Equal(commands, []string{"next", "next", "pause", "resume"}) || find(locales.PlayerPause()) != toggle {
		t.Errorf("transport did not return to its playing state: %v", commands)
	}
	t.Run("transport-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		top := ui.Rect{X: next.X, Y: next.Y, W: next.W, H: 6}
		if regionDiffPixels(t, rest, hover, next) == 0 || regionDiffPixels(t, rest, hover, top) != 0 {
			t.Error("hover should enlarge the glyph without painting a backdrop")
		}
		if regionDiffPixels(t, hover, skipping, next) == 0 {
			t.Error("Next should animate inside its original target")
		}
		if regionDiffPixels(t, hover, skipped, next) != 0 {
			t.Error("repeated skips did not restore both arrows")
		}
		if regionDiffPixels(t, rest, hoverPause, toggle) == 0 || regionDiffPixels(t, rest, hoverPause, next) != 0 {
			t.Error("hover did not follow the pointer from Next to Pause")
		}
		if regionDiffPixels(t, middle, hoverPause, toggle) == 0 || regionDiffPixels(t, middle, paused, toggle) == 0 {
			t.Error("pause jumped between static icons")
		}
		if regionDiffPixels(t, hoverPause, resumed, toggle) != 0 || regionDiffPixels(t, rest, testImage(t, tt), toggle) != 0 {
			t.Error("resume did not restore the hovered and resting pause glyphs")
		}
	})

	shuffle, repeat := find(locales.PlayerShuffle()), find(locales.PlayerRepeat())
	var modes []listening.Command
	p.Send = func(cmd string, value float64) {
		modes = append(modes, listening.Command{Action: cmd, Value: value})
		st := p.State.Peek()
		switch cmd {
		case "shuffle":
			st.Shuffle = value != 0
		case "repeat":
			st.Repeat = int(value)
		default:
			t.Fatal(cmd)
		}
		p.Update(st)
	}
	check := func(r ui.Rect, label string) {
		t.Helper()
		tt.MoveTo(r.Center())
		tt.Advance(250 * time.Millisecond)
		before := captureFrameForPixelCheck(t, tt)
		tt.ClickAt(r.Center())
		tt.Advance(100 * time.Millisecond)
		mid := captureFrameForPixelCheck(t, tt)
		tt.Advance(300 * time.Millisecond)
		if find(label) != r {
			t.Errorf("%s moved its hit target", label)
		}
		t.Run("mode-pixels", func(t *testing.T) {
			skipHeadlessPixelProbe(t)
			if regionDiffPixels(t, before, mid, r) == 0 || regionDiffPixels(t, mid, testImage(t, tt), r) == 0 {
				t.Errorf("%s didn't animate inside its original target", label)
			}
		})
	}
	check(shuffle, locales.PlayerShuffle())
	check(repeat, locales.PlayerRepeat())
	check(repeat, locales.PlayerRepeatOne())
	check(repeat, locales.PlayerRepeat())
	want := []listening.Command{
		{Action: "shuffle", Value: 1},
		{Action: "repeat", Value: 2},
		{Action: "repeat", Value: 1},
		{Action: "repeat", Value: 0},
	}
	if !slices.Equal(modes, want) {
		t.Fatalf("mode commands = %+v, want %+v", modes, want)
	}
}

func TestMiniPlayerHoverOnlyMovesGlyphs(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	p := NewPlayback()
	a.Player = p
	p.Begin([]listening.Track{{ID: "1", Title: "Song"}}, listening.Start{Volume: .6})
	tt := ui.NewTester(a.View, 1120, 720)
	defer tt.Close()
	tt.SetScale(1)
	tt.Advance(time.Second)
	for _, name := range []string{locales.PlayerStop(), locales.PlayerVolume(), locales.PlayerQueue()} {
		// Hover the title first so the close icon is already visible.
		if err := tt.Hover(locales.PlayerNow()); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
		r, ok := tt.Find(name)
		if !ok {
			t.Fatal(name)
		}
		if name == locales.PlayerStop() {
			title, titleOK := tt.Find("Song")
			queue, queueOK := tt.Find(locales.PlayerQueue())
			if !titleOK || !queueOK || r.Center().Y != title.Center().Y || r.Center().X != queue.Center().X {
				t.Errorf("close target %v should center on title %v and queue %v", r, title, queue)
			}
		}
		before := testImage(t, tt)
		tt.MoveTo(r.Center())
		tt.Advance(45 * time.Millisecond)
		mid := testImage(t, tt)
		edge := ui.Rect{X: r.X + 6, Y: r.Y + 2, W: r.W - 12, H: 1}
		if regionDiffPixels(t, before, mid, r) == 0 || regionDiffPixels(t, before, mid, edge) != 0 {
			t.Errorf("%s hover should animate the glyph without a backdrop", name)
		}
	}
}

func TestPlaybackControlsStayPutAndSpaceDoesNotRepeatSkip(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.PageMotion = true
	p := NewPlayback()
	a.Player = p
	var sends []string
	p.Send = func(cmd string, _ float64) { sends = append(sends, cmd) }
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()
	tt.Advance(sidebarSlide)
	p.Begin([]listening.Track{
		{ID: "101", Title: "Interlude", Artist: "Artist"},
		{ID: "102", Title: "セブンティーン", Artist: "歌手"}, {ID: "103"},
	}, listening.Start{})
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	during, ok := tt.Find(locales.PlayerNext())
	if !ok {
		t.Fatal("no Next during startup")
	}
	tt.Advance(revealInDuration)
	if settled, _ := tt.Find(locales.PlayerNext()); settled != during {
		t.Errorf("button moved under pointer: %v -> %v", during, settled)
	}
	for _, width := range []float32{1280, 820} {
		tt.Resize(width, 560)
		tt.Frame()
		tt.Advance(sidebarSlide + revealInDuration)
		sends = nil
		p.Update(listening.Status{ID: "101", Playing: true})
		tt.Frame()
		identity, _ := tt.Find(locales.PlayerNow())
		if err := tt.Click(locales.PlayerNext()); err != nil {
			t.Fatal(err)
		}
		p.Update(listening.Status{ID: "102", Index: 1, Playing: true})
		tt.Frame()
		if got, _ := tt.Find(locales.PlayerNow()); got != identity {
			t.Errorf("different scripts shifted the mini player: %v -> %v", identity, got)
		}
		tt.Key(0, ui.KeySpace)
		if len(sends) != 2 || sends[0] != "next" || sends[1] != "pause" {
			t.Errorf("at %v DIP, Space repeated the focused button: %v", width, sends)
		}
	}
	if err := tt.Click(locales.PlayerNow()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	before, ok := tt.Find(locales.PlayerSeek())
	if !ok {
		t.Fatal("no timeline")
	}
	p.Update(listening.Status{ID: "101", Playing: true})
	tt.Frame()
	if after, _ := tt.Find(locales.PlayerSeek()); before != after {
		t.Errorf("different scripts shifted the timeline: %v -> %v", before, after)
	}
	tt.Resize(1920, 900)
	tt.Advance(sidebarSlide)
	volume, _ := tt.Find(locales.PlayerVolume())
	assertWithinWindow(t, volume, "volume in a wide window", 1920, 900)
}

func TestPlaybackTransportSelectsBeforeTickAndResumesInPlace(t *testing.T) {
	t.Parallel()
	for _, layout := range []string{"sidebar", "title", "expanded"} {
		t.Run(layout, func(t *testing.T) {
			t.Parallel()
			ui.TakeTurn(t)
			a, _ := newTestApp(remoteSettings())
			a.Settings.HideSidebar = layout == "title"
			a.Art = nil
			p := NewPlayback()
			a.Player = p
			p.Begin([]listening.Track{{ID: "1", Cover: "first"}, {ID: "2", Cover: "second"}}, listening.Start{})
			p.expanded.Set(layout == "expanded")
			var sent string
			p.Send = func(action string, value float64) {
				sent = action
				if action == "next" || action == "previous" {
					p.PreviewSelection(listening.Command{Action: action, Value: value, SelectionID: p.State.Peek().SelectionID + 1})
				}
			}
			tt := stillTester(a.View, 1280, 800)
			defer tt.Close()
			tt.Advance(time.Second)
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			click(locales.PlayerNext())
			if p.Current().Cover != "second" || !p.State.Peek().Loading {
				t.Fatal("next waited for a tick")
			}
			click(locales.PlayerPrevious())
			if p.Current().Cover != "first" || !p.State.Peek().Loading {
				t.Fatal("previous waited for a tick")
			}
			p.Update(listening.Status{ID: "1", SelectionID: p.State.Peek().SelectionID, Position: time.Minute})
			tt.Frame()
			click(locales.PlayerPlay())
			if sent != "resume" || p.State.Peek().Position != time.Minute {
				t.Fatal("play restarted a paused song")
			}
			sent = ""
			tt.Key(0, ui.KeySpace)
			if sent != "resume" || p.State.Peek().Position != time.Minute {
				t.Fatal("space did not resume in place")
			}
		})
	}
}

func TestNowPlayingQueuePositionAndEmptyLyrics(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenHome
	p := NewPlayback()
	a.Player = p
	q := make([]listening.Track, 40)
	for i := range q {
		q[i] = listening.Track{ID: "101", Title: "Repeated song", Album: "Album"}
	}
	q[38].ID, q[38].Title = "102", "Instrumental"
	q[39].Title = "Last occurrence"
	p.Begin(q, listening.Start{Index: 38})
	p.Update(listening.Status{ID: "102", Index: 38, Playing: true})
	p.Lines.Set([]listening.Line{})
	var command listening.Command
	p.Send = func(cmd string, value float64) { command = listening.Command{Action: cmd, Value: value} }
	tt := stillTester(a.View, 820, 560)
	defer tt.Close()
	tt.Frame()
	if err := tt.Click(locales.PlayerNow()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if msg, ok := tt.Find(locales.PlayerNoLyrics()); !ok || msg.Center().Y < 560*.4 || msg.Center().Y > 560*.65 {
		t.Errorf("missing or misplaced empty state: %v", msg)
	}
	if err := tt.Click(locales.PlayerQueue()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if err := tt.Click(q[39].Title); err != nil {
		t.Fatal(err)
	}
	if command.Action != "playAt" || command.Value != 39 {
		t.Errorf("opening a long queue did not reveal the selected occurrence and its neighbor: %v", command)
	}
}

func TestPlaybackVolumeDragAppliesBeforeRelease(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	p := NewPlayback()
	p.Begin([]listening.Track{{ID: "101"}}, listening.Start{Volume: .9})
	var sent []float64
	p.Send = func(action string, v float64) {
		if action == "volume" {
			sent = append(sent, v)
		}
	}
	tt := stillTester(func() { ui.Row().Style().Children(func() { p.playerSlider(volumeSlider) }) }, 360, 80)
	defer tt.Close()
	tt.Frame()
	r, ok := tt.Find(locales.PlayerVolume())
	if !ok {
		t.Fatal("no volume slider")
	}
	tt.PressButton(ui.Point{X: r.X + 12, Y: r.Center().Y}, 0, 1)
	tt.Frame()
	tt.MoveTo(r.Center())
	tt.Frame()
	if len(sent) < 2 || sent[0] > .1 || sent[len(sent)-1] < .49 || sent[len(sent)-1] > .51 {
		t.Fatalf("volume during drag: %v", sent)
	}
	p.Update(listening.Status{ID: "101", Playing: true, Volume: .12})
	tt.Frame()
	n := len(sent)
	tt.ReleaseButton(r.Center(), 0)
	if len(sent) != n {
		t.Fatalf("stale volume or extra commit after release: %v", sent)
	}
	tt.Key(0, ui.KeyRight)
	if len(sent) != n+1 || sent[n] < .5 {
		t.Errorf("volume lost keyboard control: %v", sent)
	}
}

func TestPlaybackPlayAllUsesVisibleTrackOrder(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, hits := searchApp(t)
	p := NewPlayback()
	a.Player = p
	var got []listening.Track
	var selected listening.Start
	p.Play = func(q []listening.Track, s listening.Start) { got, selected = q, s }
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()
	a.OpenAlbum(hits[0])
	page := &a.Store.Search.Album
	page.Status = store.SearchReady
	page.Album = client.Album{ID: page.ID, Title: hits[0].Name, TrackCount: 4, DiscCount: 2, Tracks: []client.AlbumTrack{
		{ID: "i.local", DiscNumber: 1, TrackNumber: 1, Name: "Not in catalog"},
		{ID: "201", DiscNumber: 1, TrackNumber: 2, Name: "First"},
		{ID: "202", DiscNumber: 2, TrackNumber: 1, Name: "Second"},
		{ID: "201", DiscNumber: 2, TrackNumber: 2, Name: "Reprise"},
	}}
	a.Sync()
	tt.Frame()
	if _, ok := tt.Find(locales.PlayerPlayAll()); ok {
		t.Fatal("playback action available before backend connection")
	}
	p.Available.Set(true)
	p.State.Set(listening.Status{Shuffle: true, Repeat: 1})
	tt.Frame()
	if err := tt.Click(locales.PlayerPlayAll()); err != nil {
		t.Fatal(err)
	}
	if selected.Index != 0 || selected.Shuffle || selected.Repeat != 0 {
		t.Fatalf("Play All kept shuffle or repeat one: %+v", selected)
	}
	if len(got) != 3 || got[0].ID != "201" || got[1].ID != "202" || got[2].Title != "Reprise" {
		t.Fatalf("queue: %v", got)
	}
	a.playAlbum(2)
	if selected.Index != 1 || !selected.Shuffle || selected.Repeat != 1 {
		t.Fatalf("row selection lost listening modes: %+v", selected)
	}
	p.State.Set(listening.Status{Repeat: 2})
	if err := tt.Click(locales.PlayerPlayAll()); err != nil || selected.Repeat != 2 || selected.Index != 0 {
		t.Fatalf("Play All dropped repeat all: %+v (%v)", selected, err)
	}
	// Two entries share song 201. The second opens its own position,
	// even if the first is already playing.
	p.Begin(got, selected)
	p.Update(listening.Status{ID: "201", Playing: true})
	p.Send = func(command string, _ float64) { t.Fatalf("clicked another occurrence, got %s", command) }
	tt.Frame()
	row, ok := tt.Find("Reprise")
	if !ok {
		t.Fatal("missing reprise")
	}
	at := ui.Point{X: row.X - trackLead + trackPadX + trackNumber/2, Y: row.Y + trackNamesHeight/2}
	tt.MoveTo(at)
	tt.ClickAt(at)
	if selected.Index != 2 {
		t.Fatalf("opened the wrong occurrence: %d", selected.Index)
	}
	page.Album.Tracks = page.Album.Tracks[:1]
	a.Sync()
	tt.Frame()
	if _, ok := tt.Find(locales.PlayerPlayAll()); ok {
		t.Fatal("all unavailable tracks should hide the action")
	}
}

func TestPlaybackPlaylistChangesArtworkWithTheSong(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := searchApp(t)
	p := NewPlayback()
	a.Player = p
	p.Play = p.Begin
	page := &a.Store.Search.Album
	page.Hit = client.SearchHit{Type: "playlist", Name: "Essentials", ArtistName: "Curator", ArtworkURL: "playlist", ArtworkBgColor: "101010"}
	page.Album = client.Album{Title: page.Hit.Name, Tracks: []client.AlbumTrack{
		{ID: "201", Name: "One", AlbumName: "Record", URL: "https://music.apple.com/tw/album/record/207?i=201", ArtworkURL: "album", ArtworkBgColor: "112233"},
		{ID: "202", Name: "Two", URL: "https://music.apple.com/tw/album/record/207?i=201", ArtworkURL: "single"},
		{ID: "203", Name: "Three"},
	}}
	a.playAlbum(0)
	if song := p.Current(); song.Album != "Record" || song.AlbumID != "207" || song.Storefront != "tw" || song.Cover != "album" || song.Background != "112233" {
		t.Fatalf("playing the collection instead of the first track: %+v", song)
	}
	p.Update(listening.Status{ID: "202", Index: 1, Playing: true})
	if song := p.Current(); song.Cover != "single" || song.AlbumID != "" || song.Background != "" || song.Album != "" || song.Artist != "" {
		t.Fatalf("carried the wrong artist, collection or palette: %+v", song)
	}
	p.Update(listening.Status{ID: "203", Index: 2, Playing: true})
	if song := p.Current(); song.Cover != "playlist" || song.Background != "101010" {
		t.Fatalf("missing fallback artwork: %+v", song)
	}
}

// The first layout of the expanded cover has no destination bounds yet.
// It used to flash at full size for a frame and then fly up from the mini.
func TestPlaybackCoverLeavesMiniWithoutFlashingAtDestination(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen, a.PageMotion = ScreenHome, true
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Begin([]listening.Track{{ID: "1", Title: "Track"}}, listening.Start{})
	p.Update(listening.Status{ID: "1", Duration: time.Minute})
	tt := ui.NewTester(a.View, 1120, 720)
	defer tt.Close()
	tt.Advance(time.Second)
	area := image.Rect(164, 180, 344, 340)
	before := captureForPixelCheck(t, tt, area)
	if err := tt.Click(locales.PlayerNow()); err != nil {
		t.Fatal(err)
	}
	start := captureForPixelCheck(t, tt, area)
	if !p.expanded.Peek() {
		t.Fatal("missing presentation")
	}
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click(locales.PlayerCollapse()); err != nil {
		t.Fatal(err)
	}
	if p.expanded.Peek() || !p.present.Peek() {
		t.Fatal("dialog left before the return trip")
	}
	tt.Advance(time.Second)
	if p.present.Peek() {
		t.Fatal("mini player never returned")
	}
	t.Run("cover-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		for y := area.Min.Y; y < area.Max.Y; y += 10 {
			for x := area.Min.X; x < area.Max.X; x += 10 {
				// The first frame can already have a few levels of ambient
				// light. A full-size placeholder raises blue by over 20.
				if int(start.RGBAAt(x, y).B)-int(before.RGBAAt(x, y).B) > 8 {
					t.Fatalf("the cover reached the top on the click frame at %d,%d", x, y)
				}
			}
		}
	})
}

func TestPlaybackPaneFadesWithTheReturningCover(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	capture := func(pane playerPane) (*image.RGBA, *image.RGBA) {
		a, _ := newTestApp(remoteSettings())
		a.Screen, a.PageMotion = ScreenHome, true
		p := NewPlayback()
		a.Player = p
		p.Available.Set(true)
		p.Begin([]listening.Track{{ID: "1", Title: "Song"}}, listening.Start{})
		p.Update(listening.Status{ID: "1", Duration: time.Minute})
		p.Lines.Set([]listening.Line{{Text: "Opening verse"}, {Text: "Next verse", At: 3 * time.Second}})
		p.pane.Set(pane)
		tt := ui.NewTester(a.View, 1120, 720)
		defer tt.Close()
		tt.SetScale(1)
		tt.Advance(time.Second)
		if err := tt.Click(locales.PlayerNow()); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
		open := testImage(t, tt)
		p.expanded.Set(false)
		tt.Advance(160 * time.Millisecond)
		return open, testImage(t, tt)
	}
	words, leavingWords := capture(lyricsPane)
	queue, leavingQueue := capture(queuePane)
	// The two panes differ while open. Once the cover has returned
	// halfway to the sidebar the underlying page must be equally clear.
	middle := ui.Rect{X: 600, Y: 280, W: 460, H: 160}
	if regionDiffPixels(t, words, queue, middle) == 0 || regionDiffPixels(t, leavingWords, leavingQueue, middle) != 0 {
		t.Fatal("lyrics and queue should both have faded out by mid-collapse")
	}
}

func TestPlaybackPaneToggleCentersCoverAndTransport(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen, a.PageMotion = ScreenHome, true
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Begin([]listening.Track{{ID: "1", Title: "Song"}, {ID: "2", Title: "Next song"}}, listening.Start{})
	p.Update(listening.Status{ID: "1", Playing: true, Duration: time.Minute})
	p.Lines.Set([]listening.Line{})
	p.Send = func(action string, _ float64) { t.Fatalf("unexpected transport command %q", action) }
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Advance(time.Second)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	find := func(label string) ui.Rect {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing %s", label)
		}
		return r
	}
	checkEdges := func() {
		t.Helper()
		cover, seek := find(locales.AlbumArtworkLabel()), find(locales.PlayerSeek())
		shuffle, repeat := find(locales.PlayerShuffle()), find(locales.PlayerRepeat())
		if seek.X != cover.X || seek.W != cover.W || shuffle.X != cover.X || abs32((repeat.X+repeat.W)-(cover.X+cover.W)) > .01 {
			t.Errorf("deck edges differ: cover %v, seek %v, shuffle %v, repeat %v", cover, seek, shuffle, repeat)
		}
	}
	checkCenter := func(w float32) {
		t.Helper()
		tt.Advance(time.Second)
		checkEdges()
		for _, name := range []string{locales.AlbumArtworkLabel(), locales.PlayerPause(), locales.PlayerSeek()} {
			if x := find(name).Center().X; x < w/2-.51 || x > w/2+.51 {
				t.Fatalf("%s at %.1f instead of %.1f", name, x, w/2)
			}
		}
		for _, name := range []string{locales.PlayerNoLyrics(), "Next song"} {
			if _, ok := tt.Find(name); ok {
				t.Fatalf("hidden panel kept %s mounted", name)
			}
		}
	}
	click(locales.PlayerNow())
	tt.Advance(time.Second)
	checkEdges()
	left := find(locales.AlbumArtworkLabel())
	click(locales.PlayerLyrics())
	tt.Advance(120 * time.Millisecond)
	if x := find(locales.AlbumArtworkLabel()).Center().X; x <= left.Center().X || x >= 640 {
		t.Errorf("no intermediate cover position, x=%v", x)
	}
	checkCenter(1280)
	click(locales.PlayerQueue())
	tt.Advance(time.Second)
	find("Next song")
	if now := find(locales.AlbumArtworkLabel()); now != left {
		t.Errorf("queue changed cover layout: %v -> %v", left, now)
	}
	click(locales.PlayerQueue())
	checkCenter(1280)
	tt.Resize(820, 560)
	checkCenter(820)
	tt.Resize(1040, 690)
	checkCenter(1040)
	if err := tt.Hover(locales.PlayerCollapse()); err != nil {
		t.Fatal(err)
	}
	click(locales.PlayerCollapse())
	tt.Advance(time.Second)
	click(locales.PlayerNow())
	checkCenter(1040)
	click(locales.PlayerLyrics())
	tt.Advance(time.Second)
	find(locales.PlayerNoLyrics())
}

func TestPlaybackPanelCapsuleSharesButtonCenters(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	var group, first, last ui.Element
	tt := ui.NewTester(func() {
		ui.Row().Children(func() {
			group = glassRow()
			group.Children(func() {
				first = deckTool("lyrics", locales.PlayerLyrics(), icWords, func() bool { return true }, func() {})
				last = deckTool("queue", locales.PlayerQueue(), icQueue, func() bool { return false }, func() {})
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

// Occluding the browser must stop its paint work without discarding the
// mini player's layout, including when the overlay is torn down mid-flight.
func TestPlaybackSkipsCoveredPageAndRestoresOnStop(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen, a.PageMotion = ScreenHome, true
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Begin([]listening.Track{{ID: "1", Title: "First"}}, listening.Start{})
	p.Update(listening.Status{ID: "1", Duration: time.Minute})
	var page ui.Element
	painted := 0
	tt := ui.NewTester(func() {
		a.ensureSignals()
		a.attachCtx(ui.Current())
		page = ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill))
		page.Draw(func(*ui.Painter, ui.Rect) { painted++ })
		page.Children(func() { p.origin = ui.Box().Style(s.Width(38), s.Height(38)) })
		a.playerOverlay(page)
	}, 960, 700)
	defer tt.Close()
	check := func(visible bool) {
		t.Helper()
		painted = 0
		page.Repaint()
		tt.Frame()
		if (painted > 0) != visible || p.origin.LayoutBounds().W != 38 {
			t.Fatalf("page visible=%t, paint count %d, origin %v", visible, painted, p.origin.LayoutBounds())
		}
	}
	tt.Frame()
	check(true)
	p.expanded.Set(true)
	// The backdrop covers the page before the controls finish moving.
	tt.Advance(215 * time.Millisecond)
	check(false)
	tt.Advance(time.Second)
	check(false)
	p.expanded.Set(false)
	// The first part of the return still covers the entire page.
	tt.Advance(20 * time.Millisecond)
	check(false)
	tt.Advance(180 * time.Millisecond)
	check(true)
	p.expanded.Set(true)
	tt.Advance(time.Second)
	check(false)
	p.Clear()
	tt.Advance(time.Second)
	check(true)
}

func TestPlaybackRevealFollowsLiveMotionPreference(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a := &App{PageMotion: true}
	mounted, open := ui.NewSignal(false), ui.NewSignal(false)
	var split func() float32
	tt := ui.NewTester(func() {
		ui.Show(mounted.Get, func() {
			split = a.deckReveal(open.Get, 400*time.Millisecond, ui.EaseInOut)
			ui.Box().Style(s.Opacity(split))
		})
	}, 320, 240)
	defer tt.Close()
	tt.Frame()
	tt.SetReduceMotion(true)
	mounted.Set(true)
	tt.Frame()
	open.Set(true)
	tt.Frame()
	if split() != 1 {
		t.Fatal("reduced motion did not open immediately")
	}
	tt.SetReduceMotion(false)
	tt.Frame()
	open.Set(false)
	tt.Advance(100 * time.Millisecond)
	if v := split(); v <= 0 || v >= 1 {
		t.Fatalf("panel ignored the live motion preference: %v", v)
	}
}

func TestPlaybackSelectedToolRetainsContrastUnderPointer(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	selected := ui.NewSignal(false)
	var b ui.Element
	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#33264c"))).Children(func() {
			b = deckTool("lyrics", locales.PlayerLyrics(), icWords, selected.Get, func() { selected.Set(true) })
		})
	}, 120, 60)
	defer tt.Close()
	tt.Frame()
	pt := b.Bounds().Center()
	tt.MoveTo(pt)
	if err := tt.Click(locales.PlayerLyrics()); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	if px := testImage(t, tt).RGBAAt(int(pt.X)-12, int(pt.Y)); px.R < 200 || px.G < 200 || px.B < 200 {
		t.Fatalf("selected button lost its light background under the dark icon: %v", px)
	}
}

func TestTitleBarPlayerStaysCenteredAcrossAlbumTransitions(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(mode.Settings{Mode: mode.Standalone})
	a.PageMotion = true
	a.Settings.HideSidebar = true
	a.Screen = ScreenQueue
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	var action string
	p.Send = func(cmd string, _ float64) { action = cmd }

	now := time.Now()
	revealDir := t.TempDir()
	trackPath := revealDir + "/01.m4a"
	if err := os.WriteFile(trackPath, []byte("m4a"), 0o644); err != nil {
		t.Fatal(err)
	}
	job1 := domain.Job{
		ID: "job-1", Type: "album", Status: domain.JobCompleted,
		Title: "First Album", ArtistName: "Hoshimachi Suisei", Storefront: "jp",
		ResourceKind: domain.ResourceAlbum, ResourceID: "1858184006",
		Input:      "https://music.apple.com/jp/album/1858184006",
		TotalItems: 1, CompletedItems: 1,
		CreatedAt: now.Add(-2 * time.Minute), FinishedAt: &now,
	}
	job2 := domain.Job{
		ID: "job-2", Type: "album", Status: domain.JobCompleted,
		Title: "Second Album", ArtistName: "Hoshimachi Suisei", Storefront: "jp",
		ResourceKind: domain.ResourceAlbum, ResourceID: "1857845141",
		Input:      "https://music.apple.com/jp/album/1857845141",
		TotalItems: 1, CompletedItems: 1,
		CreatedAt: now.Add(-10 * time.Minute), FinishedAt: &now,
	}
	a.Store.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Completed: 2, Total: 2},
		Downloads:    []domain.Job{job1, job2},
	})
	a.Store.Job("job-1").Items = []domain.JobItem{
		{ID: "i1", JobID: "job-1", Index: 1, Title: "Track One", AdamID: "1001", Status: domain.ItemCompleted, DurationMS: 200000, OutputPath: trackPath},
	}
	a.Store.Job("job-2").Items = []domain.JobItem{
		{ID: "i2", JobID: "job-2", Index: 1, Title: "Track Two", AdamID: "1002", Status: domain.ItemCompleted, DurationMS: 200000, OutputPath: trackPath},
	}
	p.Begin([]listening.Track{{ID: "1001", Title: "Datte Boku wa", Artist: "Hoshimachi Suisei"}}, listening.Start{})
	p.Update(listening.Status{ID: "1001", Playing: true, Duration: 3 * time.Minute})

	tt := ui.NewTester(a.View, 1392, 912)
	defer tt.Close()
	bar := ui.TitleBar{Height: 52, Left: 78}
	tt.SetTitleBar(bar)
	tt.Advance(400 * time.Millisecond)

	baseRect, ok := tt.Find(locales.PlayerNow())
	if !ok {
		t.Fatal("missing title-bar mini player on queue")
	}
	// Empty regions beside the mini player must keep window-drag hit testing.
	if !tt.DragRegionAt(ui.Point{X: 300, Y: 26}) || !tt.DragRegionAt(ui.Point{X: 1050, Y: 26}) {
		t.Fatal("title bar lost DragWindow outside player-title")
	}
	if err := tt.Click(locales.PlayerPause()); err != nil || action != "pause" {
		t.Fatalf("player transport click failed: err=%v action=%q", err, action)
	}

	// 1. Direct flight (Queue hero -> Album -> Back): 0px shift on every frame.
	if err := tt.Click(locales.LinkOpen("First Album")); err != nil {
		t.Fatalf("open hero album: %v", err)
	}
	a.Store.Search.Album.ID = "1858184006"
	a.Store.Search.Album.Status = store.SearchReady
	a.Store.Search.Album.Hit = client.SearchHit{Type: "album", ID: "1858184006", Name: "First Album", ArtistName: "Hoshimachi Suisei", URL: job1.Input}
	a.Store.Search.Album.Album = client.Album{
		ID: "1858184006", Title: "First Album", ArtistName: "Hoshimachi Suisei", URL: job1.Input, Storefront: "jp", TrackCount: 1,
		Tracks: []client.AlbumTrack{{ID: "1001", TrackNumber: 1, Name: "Track One", DurationMS: 200000}},
	}
	a.Sync()
	for step := range 36 {
		tt.Advance(16 * time.Millisecond)
		got, ok := tt.Find(locales.PlayerNow())
		if !ok || got != baseRect {
			t.Fatalf("direct open step %d shifted title player: got=%v ok=%v, want=%v", step, got, ok, baseRect)
		}
	}
	if err := tt.Click(locales.NavQueue()); err != nil {
		t.Fatalf("click back from hero album: %v", err)
	}
	for step := range 36 {
		tt.Advance(16 * time.Millisecond)
		got, ok := tt.Find(locales.PlayerNow())
		if !ok || got != baseRect {
			t.Fatalf("direct close step %d shifted title player: got=%v ok=%v, want=%v", step, got, ok, baseRect)
		}
	}

	// 2. growSurface flight (Queue 2nd row -> Album -> Back): stays mounted and pinned at 0px shift.
	row2, ok := tt.Find("Second Album")
	if !ok {
		t.Fatal("missing second album row in queue")
	}
	tt.ClickAt(row2.Center())
	if a.Screen != ScreenAlbum || a.Store.DetailID != job2.ID {
		t.Fatalf("second album did not open: screen=%v job=%q", a.Screen, a.Store.DetailID)
	}
	for step := range 36 {
		tt.Advance(16 * time.Millisecond)
		got, ok := tt.Find(locales.PlayerNow())
		if !ok || got != baseRect {
			t.Fatalf("growSurface open step %d shifted title player: got=%v ok=%v, want=%v", step, got, ok, baseRect)
		}
	}
	if err := tt.Click(locales.NavQueue()); err != nil {
		t.Fatalf("click back from growSurface album: %v", err)
	}
	for step := range 36 {
		tt.Advance(16 * time.Millisecond)
		got, ok := tt.Find(locales.PlayerNow())
		if !ok || got != baseRect {
			t.Fatalf("growSurface close step %d shifted title player: got=%v ok=%v, want=%v", step, got, ok, baseRect)
		}
	}

	// 3. Narrow minimum window (820x560): yields cleanly without overlapping Back or actions, then recenters on Back.
	tt.Resize(820, 560)
	tt.Frame()
	narrowQueueRect, ok := tt.Find(locales.PlayerNow())
	if !ok {
		t.Fatal("missing title player at 820")
	}
	if err := tt.Click(locales.LinkOpen("First Album")); err != nil {
		t.Fatalf("open hero album at 820: %v", err)
	}
	tt.Advance(600 * time.Millisecond)
	backRect, ok := tt.Find(locales.NavQueue())
	if !ok {
		t.Fatal("missing Back at 820")
	}
	copyRect, ok := tt.Find(locales.ActionCopyLink())
	if !ok {
		t.Fatal("missing Copy Link action at 820")
	}
	narrowAlbumRect, ok := tt.Find(locales.PlayerNow())
	if !ok {
		t.Fatal("missing title player on album at 820")
	}
	nextRect, ok := tt.Find(locales.PlayerNext())
	if !ok {
		t.Fatal("missing player transport on album at 820")
	}
	if narrowAlbumRect.X < backRect.X+backRect.W {
		t.Fatalf("820 title player (%v) overlapped Back (%v)", narrowAlbumRect, backRect)
	}
	if nextRect.X+nextRect.W > copyRect.X {
		t.Fatalf("820 title player transport (%v) overlapped actions (%v)", nextRect, copyRect)
	}
	if err := tt.Click(locales.NavQueue()); err != nil {
		t.Fatalf("back at 820: %v", err)
	}
	tt.Advance(600 * time.Millisecond)
	if afterBack, ok := tt.Find(locales.PlayerNow()); !ok || afterBack != narrowQueueRect {
		t.Fatalf("820 title player failed to recenter after Back: got=%v ok=%v, want=%v", afterBack, ok, narrowQueueRect)
	}
}

func TestTitleBarSidebarToggleKeepsBackClearAndPlayerLevel(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.PageMotion = true
	a.Settings.HideSidebar = true
	a.Screen = ScreenAlbum
	a.trail = []Screen{ScreenHome}
	a.Store.Search.Artist.ID = "art-suisei"
	a.Store.Search.Artist.Status = store.SearchReady
	a.Store.Search.Artist.Artist.ID = "art-suisei"
	a.Store.Search.Artist.Artist.Name = "Hoshimachi Suisei"
	a.Store.Search.Album.ID = "1857845141"
	a.Store.Search.Album.Status = store.SearchReady
	a.Store.Search.Album.Hit = client.SearchHit{Type: "album", ID: "1857845141", Name: "Suisei", ArtistName: "Hoshimachi Suisei", URL: "https://music.apple.com/jp/album/1857845141"}
	a.Store.Search.Album.Album = client.Album{
		ID: "1857845141", Title: "Suisei", ArtistName: "Hoshimachi Suisei", Storefront: "jp", TrackCount: 1,
		Tracks: []client.AlbumTrack{{ID: "1857845142", TrackNumber: 1, Name: "Suisei", DurationMS: 225000}},
	}
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Begin([]listening.Track{{ID: "t1", Title: "Chatter Chatter", Artist: "Houshou Marine & Hoshimachi Suisei"}}, listening.Start{})
	p.Update(listening.Status{ID: "t1", Playing: true, Duration: 3 * time.Minute})

	tt := ui.NewTester(a.View, 1392, 912)
	defer tt.Close()
	bar := ui.TitleBar{Height: 52, Left: 78}
	tt.SetTitleBar(bar)
	tt.Advance(400 * time.Millisecond)

	// The album artist repeats the Back label in the body of the page.
	back := func() ui.Rect {
		t.Helper()
		b, ok := tt.AccessByRole(ui.RoleButton, "Hoshimachi Suisei")
		if !ok || b.Offscreen || b.Bounds.W <= 0 || b.Bounds.H <= 0 || b.Bounds.Y < 0 || b.Bounds.Y+b.Bounds.H > bar.Height {
			t.Fatalf("missing title-bar Back button: %v", b.Bounds)
		}
		return b.Bounds
	}
	closedBack := back()
	closedPlayer, ok := tt.Find(locales.PlayerNow())
	if !ok {
		t.Fatal("missing title player")
	}
	minClearX := toggleRight(bar) + 10
	if closedBack.X < minClearX-0.5 {
		t.Fatalf("closed Back button too close to sidebar toggle: X=%.1f < %.1f", closedBack.X, minClearX)
	}
	strip := image.Rectangle{
		Min: image.Pt(int(closedPlayer.X), int(closedPlayer.Y+closedPlayer.H+2)),
		Max: image.Pt(int(closedPlayer.X+closedPlayer.W), int(bar.Height)),
	}
	if strip.Empty() {
		t.Fatalf("no strip below title player: %v", closedPlayer)
	}
	baseImg := captureForPixelCheck(t, tt, strip)
	var opening [20]*image.RGBA

	// Open sidebar: Back must never jump left onto the sidebar toggle, must move
	// monotonically right, and exiting player-title must never drop below its Y band.
	if err := tt.Click(locales.SidebarShow()); err != nil {
		t.Fatalf("open sidebar: %v", err)
	}
	prevX := closedBack.X
	for step := range opening {
		tt.Advance(16 * time.Millisecond)
		b := back()
		if b.X < minClearX-0.5 {
			t.Fatalf("open step %d: Back collided with sidebar toggle: X=%.1f < %.1f", step, b.X, minClearX)
		}
		if b.X < prevX-0.5 {
			t.Fatalf("open step %d: Back jumped left from %.1f to %.1f", step, prevX, b.X)
		}
		prevX = b.X
		opening[step] = captureForPixelCheck(t, tt, strip)
	}
	if prevX < sidebarWidth {
		t.Fatalf("opened Back did not clear open sidebar: X=%.1f < %.1f", prevX, float32(sidebarWidth))
	}
	// The old 19 DIP drop painted the exiting title player into this strip.
	t.Run("title-player-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		for step, curImg := range opening {
			for y := strip.Min.Y; y < strip.Max.Y; y++ {
				for x := strip.Min.X; x < strip.Max.X; x += 4 {
					c0, c1 := baseImg.RGBAAt(x, y), curImg.RGBAAt(x, y)
					if absInt(int(c0.R)-int(c1.R)) > 16 || absInt(int(c0.G)-int(c1.G)) > 16 || absInt(int(c0.B)-int(c1.B)) > 16 {
						t.Fatalf("open step %d: exiting title player dropped into (%d,%d): %v -> %v", step, x, y, c0, c1)
					}
				}
			}
		}
	})
	// Close sidebar: Back must move monotonically left (no initial jump right) and title player must enter at settled coords.
	if err := tt.Click(locales.SidebarHide()); err != nil {
		t.Fatalf("close sidebar: %v", err)
	}
	for step := range 20 {
		tt.Advance(16 * time.Millisecond)
		b := back()
		if b.X > prevX+0.5 {
			t.Fatalf("close step %d: Back jumped right from %.1f to %.1f", step, prevX, b.X)
		}
		if b.X < minClearX-0.5 {
			t.Fatalf("close step %d: Back crossed into sidebar toggle: X=%.1f < %.1f", step, b.X, minClearX)
		}
		prevX = b.X
		if pr, ok := tt.Find(locales.PlayerNow()); ok && pr.Y < 52 && pr != closedPlayer {
			t.Fatalf("close step %d: title player entered off-target: got=%v, want=%v", step, pr, closedPlayer)
		}
	}
	if abs32(prevX-closedBack.X) > .5 {
		t.Fatalf("Back did not return to its original position: %.1f -> %.1f", closedBack.X, prevX)
	}
	if got, ok := tt.Find(locales.PlayerNow()); !ok || got != closedPlayer {
		t.Fatalf("settled title player after sidebar close = %v (ok=%v), want %v", got, ok, closedPlayer)
	}
}

func TestPlaybackQueueOriginsMatchRingo(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := searchApp(t)
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p
	var gotQ []listening.Track
	var gotStart listening.Start
	p.Play = func(q []listening.Track, s listening.Start) {
		gotQ, gotStart = q, s
		p.Begin(q, s)
	}

	// 1. Catalog album page.
	page := &a.Store.Search.Album
	page.ID = "1858184006"
	page.Hit = client.SearchHit{Type: "album", ID: "1858184006", Name: "Moonshot"}
	page.From = store.PageSource{}
	page.Album = client.Album{ID: "1858184006", Title: "Moonshot", Tracks: []client.AlbumTrack{
		{ID: "1858184301", Name: "Track 1"},
		{ID: "1858184309", Name: "Track 2"},
	}}
	a.playAlbum(1)
	wantAlbum := listening.Origin{Kind: listening.OriginAlbum, ID: "1858184006"}
	if gotStart.Origin != wantAlbum || len(gotQ) != 2 || gotQ[0].Origin != wantAlbum || gotQ[1].Origin != wantAlbum {
		t.Fatalf("catalog album origin = start:%+v q:%+v, want %+v", gotStart.Origin, gotQ, wantAlbum)
	}

	// Retry after an account failure keeps the container origin.
	p.Update(listening.Status{ID: "1858184309", Index: 1, Failure: "account"})
	gotStart = listening.Start{}
	p.Resume()
	if gotStart.Origin != wantAlbum || gotStart.Index != 1 {
		t.Fatalf("retry lost origin: %+v", gotStart)
	}

	// 2. Catalog playlist page.
	page.ID = "pl.123"
	page.Hit = client.SearchHit{Type: "playlist", ID: "pl.123", Name: "Essentials"}
	page.From = store.PageSource{}
	page.Album = client.Album{ID: "pl.123", Title: "Essentials", Tracks: []client.AlbumTrack{{ID: "201", Name: "One"}}}
	a.playAlbum(0)
	wantCatPL := listening.Origin{Kind: listening.OriginPlaylist, ID: "pl.123"}
	if gotStart.Origin != wantCatPL {
		t.Fatalf("catalog playlist origin = %+v, want %+v", gotStart.Origin, wantCatPL)
	}

	// 3. Apple library playlist paired with a catalog playlist and version hash.
	page.ID = "pl.123"
	page.Hit = client.SearchHit{Type: "playlist", ID: "pl.123", Name: "Subscribed"}
	page.From = store.PageSource{Playlist: "p.lib1", Version: "vh1"}
	page.Album = client.Album{ID: "pl.123", Title: "Subscribed", Tracks: []client.AlbumTrack{{ID: "201", Name: "One"}}}
	a.playAlbum(0)
	wantPairedPL := listening.Origin{Kind: listening.OriginPlaylist, ID: "p.lib1", CatalogID: "pl.123", Version: "vh1"}
	if gotStart.Origin != wantPairedPL {
		t.Fatalf("paired library playlist origin = %+v, want %+v", gotStart.Origin, wantPairedPL)
	}

	// 4. Library-only playlist (page.ID == page.From.Playlist).
	page.ID = "p.own1"
	page.Hit = client.SearchHit{Type: "playlist", ID: "p.own1", Name: "My Mix"}
	page.From = store.PageSource{Playlist: "p.own1"}
	page.Album = client.Album{ID: "p.own1", Title: "My Mix", Tracks: []client.AlbumTrack{{ID: "201", Name: "One"}}}
	a.playAlbum(0)
	wantOwnPL := listening.Origin{Kind: listening.OriginPlaylist, ID: "p.own1"}
	if gotStart.Origin != wantOwnPL {
		t.Fatalf("library-only playlist origin = %+v, want %+v", gotStart.Origin, wantOwnPL)
	}

	// 5. Job detail origins: album, playlist, station, and single-song.
	for _, tc := range []struct {
		name string
		job  store.Job
		want listening.Origin
	}{
		{
			name: "album job",
			job:  store.Job{Job: domain.Job{ID: "j-alb", Type: "album", ResourceKind: domain.ResourceAlbum, ResourceID: "1858184006"}},
			want: listening.Origin{Kind: listening.OriginAlbum, ID: "1858184006"},
		},
		{
			name: "playlist job",
			job:  store.Job{Job: domain.Job{ID: "j-pl", Type: "playlist", ResourceKind: domain.ResourcePlaylist, ResourceID: "pl.999"}},
			want: listening.Origin{Kind: listening.OriginPlaylist, ID: "pl.999"},
		},
		{
			name: "station job",
			job:  store.Job{Job: domain.Job{ID: "j-st", Type: "station", Input: "https://music.apple.com/us/station/chill/ra.985484166"}},
			want: listening.Origin{Kind: listening.OriginStation, ID: "ra.985484166"},
		},
		{
			name: "single song job",
			job:  store.Job{Job: domain.Job{ID: "j-song", Type: "song", ResourceKind: domain.ResourceAlbum, ResourceID: "1858184006"}},
			want: listening.Origin{},
		},
	} {
		if got := jobOrigin(&tc.job); got != tc.want {
			t.Errorf("%s: jobOrigin = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestTrackPlayButtonCenteredWithoutBox(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, albums := searchApp(t)
	a.Theme = "dark"
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p
	playedIdx := -1
	p.Play = func(_ []listening.Track, start listening.Start) {
		playedIdx = start.Index
	}
	tracks := make([]client.AlbumTrack, 12)
	for i := range tracks {
		tracks[i] = client.AlbumTrack{
			ID:          fmt.Sprint(1000 + i),
			DiscNumber:  1,
			TrackNumber: i + 1,
			Name:        fmt.Sprintf("Track %d", i+1),
			DurationMS:  200_000,
		}
	}
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()
	a.OpenAlbum(albums[0])
	page := &a.Store.Search.Album
	page.Status = store.SearchReady
	page.Album = client.Album{ID: albums[0].ID, Title: albums[0].Name, TrackCount: len(tracks), DiscCount: 1, Tracks: tracks}
	a.Sync()
	for range 45 {
		tt.Frame()
	}
	// Scroll until track 11 is visible so both single- and double-digit numbers are on screen.
	r1, ok := tt.Find("Track 1")
	if !ok {
		t.Fatalf("missing Track 1: %v", tt.Texts())
	}
	for range 20 {
		tt.Scroll(ui.Point{X: r1.X + 80, Y: r1.Y + 40}, 0, 48)
		tt.Frame()
		if r11, ok := tt.Find("Track 11"); ok && r11.Y < 720 {
			break
		}
	}
	n9, ok9 := tt.Find("9")
	n10, ok10 := tt.Find("10")
	n11, ok11 := tt.Find("11")
	if !ok9 || !ok10 || !ok11 {
		t.Fatalf("missing track numbers 9..11: ok=%v,%v,%v", ok9, ok10, ok11)
	}
	// Each track has a Play button. Measure the one over track 10.
	target := n10.Center()
	tt.MoveTo(target)
	tt.Frame()
	var playBtn ui.Rect
	for _, node := range tt.AccessAll() {
		if node.Role == ui.RoleButton && node.Name == locales.PlayerPlay() && !node.Offscreen && node.Bounds.Contains(target) {
			playBtn = node.Bounds
			break
		}
	}
	if playBtn.W <= 0 || playBtn.H <= 0 {
		t.Fatalf("missing play button at track 10: %v", target)
	}
	btnCenterX := float64(playBtn.X + playBtn.W/2)
	for _, tc := range []struct {
		label string
		rect  ui.Rect
	}{{"9", n9}, {"10", n10}, {"11", n11}} {
		numCenterX := float64(tc.rect.X + tc.rect.W/2)
		if math.Abs(btnCenterX-numCenterX) > 0.5 {
			t.Fatalf("play button center X (%.2f) misaligned with track %s column center X (%.2f)", btnCenterX, tc.label, numCenterX)
		}
	}
	t.Run("hover-pixels", func(t *testing.T) {
		img := testImage(t, tt)
		// Sample a corner pixel inside the 28x28 play hit box (far from the centered 14px icon)
		// and compare it with the row hover background in the gap right before the title.
		cornerX := int(math.Round(float64(playBtn.X + 2)))
		cornerY := int(math.Round(float64(playBtn.Y + 2)))
		gapX := int(math.Round(float64(n10.X + n10.W + 6)))
		gapY := int(math.Round(float64(target.Y)))
		cCorner := img.RGBAAt(cornerX, cornerY)
		cGap := img.RGBAAt(gapX, gapY)
		if cCorner != cGap {
			t.Fatalf("play button corner (%d,%d)=%v differs from row hover bg (%d,%d)=%v; unexpected box background",
				cornerX, cornerY, cCorner, gapX, gapY, cGap)
		}
	})
	if playedIdx != -1 {
		t.Fatal("hover started playback before the click")
	}
	// Clicking the transparent hit area still plays track 10 (index 9).
	tt.ClickAt(target)
	if playedIdx != 9 {
		t.Fatalf("clicked track 10 play button -> played index %d, want 9", playedIdx)
	}
}

func TestRightsRestrictedTracksDisablePlaybackAndSkipQueue(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Settings.HideSidebar = true
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p
	var played []listening.Track
	var playedStart listening.Start
	playCalls := 0
	p.Play = func(q []listening.Track, start listening.Start) {
		playCalls++
		played = q
		playedStart = start
	}

	now := time.Now()
	j := &store.Job{
		Job: domain.Job{
			ID: "job-rights-play", Type: "album", Status: domain.JobCompleted,
			Input: "https://music.apple.com/jp/album/1802004324", Storefront: "jp",
			ResourceKind: domain.ResourceAlbum, ResourceID: "1802004324",
			Title: "Heaven's Feel Concert", ArtistName: "Yuki Kajiura",
			TotalItems: 3, CompletedItems: 2, SkippedItems: 1,
			StartedAt: &now, FinishedAt: &now,
		},
		Items: []domain.JobItem{
			{ID: "i1", Index: 1, AdamID: "1802004325", Title: "overture", Status: domain.ItemCompleted, DurationMS: 185000, Codec: "alac"},
			{ID: "i2", Index: 2, AdamID: "1802004514", Title: "I beg you[Live]", Artist: "Aimer", Status: domain.ItemUnavailable, StatusMessage: domain.RightsUnavailableMessage},
			{ID: "i3", Index: 3, AdamID: "1802004515", Title: "in early spring", Status: domain.ItemCompleted, DurationMS: 127000, Codec: "alac"},
		},
	}
	openFixture(a, j)

	// 1. Job-only detail view: jobQueue skips the rights-restricted track and playJob on it is a no-op.
	jq, start := a.jobQueue("i2")
	if start != -1 || len(jq) != 2 || jq[0].ID != "1802004325" || jq[1].ID != "1802004515" {
		t.Fatalf("jobQueue(restricted) = (len=%d, start=%d), want 2 playable tracks and start=-1", len(jq), start)
	}
	a.playJob("i2")
	if playCalls != 0 {
		t.Fatalf("playJob(restricted) triggered Play %d times, want 0", playCalls)
	}
	tt := stillTester(detailView(a), 1280, 800)
	// Clicking track 2's number area must not trigger playback because no play button is mounted.
	n2, ok := tt.Find("2")
	if !ok {
		t.Fatalf("missing track number 2 in detail view: %q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: n2.X + n2.W/2, Y: n2.Y + n2.H/2})
	tt.Frame()
	tt.ClickAt(ui.Point{X: n2.X + n2.W/2, Y: n2.Y + n2.H/2})
	if playCalls != 0 {
		t.Fatalf("clicking restricted track row in detail view triggered Play %d times, want 0", playCalls)
	}

	// 2. Loaded album view: albumQueue skips the rights-restricted track and playAlbum on it is a no-op.
	page := &a.Store.Search.Album
	page.Status = store.SearchReady
	page.Album = client.Album{
		ID: "1802004324", Title: "Heaven's Feel Concert", ArtistName: "Yuki Kajiura",
		Storefront: "jp", TrackCount: 3, DiscCount: 1,
		Tracks: []client.AlbumTrack{
			{ID: "1802004325", DiscNumber: 1, TrackNumber: 1, Name: "overture", DurationMS: 185000, State: domain.AudioDone},
			{ID: "1802004514", DiscNumber: 1, TrackNumber: 2, Name: "I beg you[Live]", ArtistName: "Aimer", DurationMS: 0, State: domain.AudioUnavailable},
			{ID: "1802004515", DiscNumber: 1, TrackNumber: 3, Name: "in early spring", DurationMS: 127000, State: domain.AudioDone},
		},
	}
	a.Sync()
	tt.Frame()
	aq, astart := a.albumQueue(1)
	if astart != -1 || len(aq) != 2 || aq[0].ID != "1802004325" || aq[1].ID != "1802004515" {
		t.Fatalf("albumQueue(restricted) = (len=%d, start=%d), want 2 playable tracks and start=-1", len(aq), astart)
	}
	a.playAlbum(1)
	if playCalls != 0 {
		t.Fatalf("playAlbum(restricted) triggered Play %d times, want 0", playCalls)
	}
	// Playing track 3 starts at index 1 in the 2-track filtered queue.
	a.playAlbum(2)
	if playCalls != 1 || playedStart.Index != 1 || len(played) != 2 || played[1].ID != "1802004515" {
		t.Fatalf("playAlbum(2) -> calls=%d start=%d len=%d, want calls=1 start=1 len=2", playCalls, playedStart.Index, len(played))
	}
	// When all tracks on an album are rights-restricted, firstPlayable reports none so Play All hides.
	page.Album.Tracks = []client.AlbumTrack{
		{ID: "1802004514", DiscNumber: 1, TrackNumber: 1, Name: "I beg you[Live]", ArtistName: "Aimer", DurationMS: 0, State: domain.AudioUnavailable},
	}
	if idx, item := a.firstPlayable(); idx != -1 || item != "" {
		t.Fatalf("firstPlayable on all-restricted album = (%d, %q), want (-1, \"\")", idx, item)
	}
}

func TestLibraryAlbumAndPlaylistPlaybackCarryAccountAndStorefront(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := searchApp(t)
	a.Store.Server.Accounts = []client.Account{
		{ID: "cn-default", Region: "cn", Default: true, Enabled: true},
		{ID: "jp-library", Region: "jp", Enabled: true},
	}
	a.Store.Library.AppleAccount = "jp-library"
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p
	var gotQ []listening.Track
	var gotStart listening.Start
	calls := 0
	p.Play = func(q []listening.Track, s listening.Start) {
		calls++
		gotQ, gotStart = q, s
		p.Begin(q, s)
	}

	checkPlay := func(n int, origin listening.Origin, track string) {
		t.Helper()
		if calls != n || gotStart.Account != "jp-library" || gotStart.Storefront != "jp" || gotStart.Origin != origin {
			t.Fatalf("Play #%d for %+v: %d calls, start=%+v", n, origin, calls, gotStart)
		}
		if len(gotQ) != 1 || gotQ[0].ID != track || gotQ[0].Account != "jp-library" || gotQ[0].Storefront != "jp" || gotQ[0].Origin != origin {
			t.Fatalf("Play #%d: want track %s from %+v, got %+v", n, track, origin, gotQ)
		}
	}
	// Opening an album from the JP library carries both Account and Storefront into Play.
	a.openAppleAlbum(domain.AppleLibraryItem{
		ID: "l.jp1", CatalogID: "1802004324", Name: "JP Only Album",
		URL: "https://music.apple.com/jp/album/jp-only/1802004324",
	})
	page := &a.Store.Search.Album
	page.Status = store.SearchReady
	page.Album = client.Album{
		ID: "1802004324", Title: "JP Only Album", Storefront: "jp",
		Tracks: []client.AlbumTrack{{ID: "1802004325", Name: "JP Track", URL: "https://music.apple.com/jp/song/1802004325"}},
	}
	a.playAlbum(0)
	checkPlay(1, listening.Origin{Kind: listening.OriginAlbum, ID: "1802004324"}, "1802004325")

	// Opening a URL-less library playlist from the JP library still resolves storefront to jp.
	a.openApplePlaylist(domain.AppleLibraryItem{ID: "p.fav", Name: "Favourite Songs"})
	page.Status = store.SearchReady
	page.Album = client.Album{
		ID: "p.fav", Title: "Favourite Songs",
		Tracks: []client.AlbumTrack{{ID: "1802004326", Name: "JP Favourite"}},
	}
	a.playAlbum(0)
	checkPlay(2, listening.Origin{Kind: listening.OriginPlaylist, ID: "p.fav"}, "1802004326")
}

func TestPlayerSlowConnectionNoticeAndGeometryStability(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(mode.DefaultSettings())
	a.PageMotion = true
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()

	track := listening.Track{ID: "6817668876", Title: "Sakihokore", Artist: "YOASOBI", Album: "Sakihokore - Single", Duration: 247 * time.Second}
	p.Begin([]listening.Track{track}, listening.Start{Volume: 0.65})
	tt.Frame()

	// Normal startup below threshold must not show the slow notice.
	tt.Advance(2 * time.Second)
	tt.Frame()
	if tt.HasText(locales.PlayerSlowConnection()) {
		t.Fatal("slow notice appeared prematurely during normal startup")
	}

	// Capture mini-player geometry before slow notice appears.
	miniTitleBefore, ok := tt.Find(track.Title)
	if !ok {
		t.Fatalf("missing mini title: %v", tt.Texts())
	}

	// Staying in initial loading past slowOpenDelay triggers mini-player notice with 0px shift.
	tt.Advance(2500 * time.Millisecond)
	tt.Frame()
	if !tt.HasText(locales.PlayerSlowConnection()) {
		t.Fatalf("expected mini slow-connection notice after %v, texts=%v", slowOpenDelay, tt.Texts())
	}
	miniTitleAfter, _ := tt.Find(track.Title)
	if miniTitleBefore != miniTitleAfter {
		t.Fatalf("mini title shifted on slow notice: before=%+v after=%+v", miniTitleBefore, miniTitleAfter)
	}

	// Entering active playback clears the notice immediately.
	playing := listening.Status{
		ID: track.ID, Index: 0, Playing: true, Loading: false, Local: false,
		Codec: "alac", Position: 5 * time.Second, Duration: track.Duration, Volume: 0.65,
		Signal: playerstate.Signal{Quality: "hires", BitDepth: 24, SampleRate: 96000},
	}
	p.Update(playing)
	tt.Frame()
	if tt.HasText(locales.PlayerSlowConnection()) {
		t.Fatal("slow notice did not clear when playback resumed")
	}

	// Expand Now Playing deck and record geometry before mid-playback rebuffer.
	p.expanded.Set(true)
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	baseU, baseW, baseSt, baseSW := len(tt.Untracked()), len(tt.OwnedWrites()), len(tt.StaticEffects()), len(tt.StoreWrites())
	assertNoNewDiag := func(stage string) {
		t.Helper()
		if u := tt.Untracked(); len(u) > baseU {
			t.Errorf("[%s] new Untracked diagnostics: %v", stage, u[baseU:])
		}
		if w := tt.OwnedWrites(); len(w) > baseW {
			t.Errorf("[%s] new OwnedWrites diagnostics: %v", stage, w[baseW:])
		}
		if st := tt.StaticEffects(); len(st) > baseSt {
			t.Errorf("[%s] new StaticEffects diagnostics: %v", stage, st[baseSt:])
		}
		if sw := tt.StoreWrites(); len(sw) > baseSW {
			t.Errorf("[%s] new StoreWrites diagnostics: %v", stage, sw[baseSW:])
		}
	}
	deckTitleBefore, ok := tt.Find(track.Title)
	if !ok {
		t.Fatalf("missing deck title: %v", tt.Texts())
	}
	badgeBefore, ok := tt.Find("ALAC 24-bit · 96 kHz")
	if !ok {
		t.Fatalf("missing quality badge before rebuffer: %v", tt.Texts())
	}

	// Mid-playback starvation triggers at slowRebufferDelay (2.5s) and keeps
	// cover/title/quality badge geometry strictly locked (0px shift).
	starved := playing
	starved.Loading = true
	p.Update(starved)
	tt.Advance(1500 * time.Millisecond)
	tt.Frame()
	if tt.HasText(locales.PlayerSlowBuffering()) {
		t.Fatal("rebuffer notice appeared before slowRebufferDelay")
	}
	tt.Advance(1500 * time.Millisecond)
	tt.Frame()
	if !tt.HasText(locales.PlayerSlowBuffering()) {
		t.Fatalf("expected expanded deck slow notice after %v, texts=%v", slowRebufferDelay, tt.Texts())
	}
	// Let reveal transition settle and verify zero geometry shift.
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	deckTitleAfter, _ := tt.Find(track.Title)
	badgeAfter, ok := tt.Find("ALAC 24-bit · 96 kHz")
	if !ok {
		t.Fatal("quality badge disappeared during slow-connection notice")
	}
	if deckTitleBefore != deckTitleAfter {
		t.Fatalf("deck title shifted during slow notice: before=%+v after=%+v", deckTitleBefore, deckTitleAfter)
	}
	if badgeBefore != badgeAfter {
		t.Fatalf("quality badge shifted during slow notice: before=%+v after=%+v", badgeBefore, badgeAfter)
	}

	// Local playback must never show slow-connection notices.
	localLoading := starved
	localLoading.Local = true
	p.Update(localLoading)
	tt.Advance(5 * time.Second)
	tt.Frame()
	if tt.HasText(locales.PlayerSlowBuffering()) || tt.HasText(locales.PlayerSlowConnection()) {
		t.Fatal("local track must not trigger slow-connection notice")
	}

	// Failure must take precedence over slow-connection notice.
	p.Update(starved)
	tt.Advance(3 * time.Second)
	tt.Frame()
	failed := starved
	failed.Failure = "network"
	failed.Loading = false
	p.Update(failed)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if tt.HasText(locales.PlayerSlowBuffering()) {
		t.Fatal("slow notice lingered after playback failed")
	}
	assertNoNewDiag("slow-connection-lifecycle")
}

func TestCapsuleSliderShaderGeometryAndSmoothHoverGrowth(t *testing.T) {
	t.Parallel()
	skipHeadlessPixelProbe(t)
	ui.TakeTurn(t)

	render := func(useShader bool, h, frac float32) *image.RGBA {
		var vals *shader.Values
		tt := ui.NewTester(func() {
			ui.Box().Style(s.Width(200), s.Height(24)).Draw(func(p *ui.Painter, r ui.Rect) {
				p.Fill(r, s.Hex("#000000"), 0)
				box := ui.Rect{X: 10, Y: 0, W: 180, H: 24}
				unfilled := s.RGBA(255, 255, 255, 0.25)
				filled := s.RGBA(255, 255, 255, 0.90)
				if useShader {
					paintCapsuleSliderShader(p, &vals, box, h, frac, unfilled, filled)
				} else {
					paintCapsuleSlider(p, &vals, box, h, frac, unfilled, filled)
				}
			})
		}, 200, 24)
		defer tt.Close()
		tt.SetScale(1)
		tt.Frame()
		return testImage(t, tt)
	}

	for _, tc := range []struct {
		name      string
		useShader bool
	}{
		{"gpu-shader", true},
		{"cpu-fallback", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// 1. At 50% (cut at x = 10 + 90 = 100), left half is brightly filled, right half
			// is translucent unfilled track, and outside the capsule is pure black.
			img50 := render(tc.useShader, 6, 0.5)
			left := img50.RGBAAt(50, 12).R
			right := img50.RGBAAt(150, 12).R
			outside := img50.RGBAAt(50, 2).R
			if left < 220 {
				t.Fatalf("filled left half luma = %d, want >= 220", left)
			}
			if right < 50 || right > 80 {
				t.Fatalf("unfilled right half luma = %d, want ~64", right)
			}
			if outside != 0 {
				t.Fatalf("outside capsule luma = %d, want 0", outside)
			}

			// 2. At 0%, zero filled pixels appear; at 100%, both ends are filled cleanly.
			img0 := render(tc.useShader, 6, 0)
			if got := img0.RGBAAt(13, 12).R; got > 80 {
				t.Fatalf("0%% slider left cap luma = %d, want unfilled ~64", got)
			}
			img100 := render(tc.useShader, 6, 1)
			if got := img100.RGBAAt(186, 12).R; got < 220 {
				t.Fatalf("100%% slider right cap luma = %d, want filled >= 220", got)
			}

			// 3. Fractional hover height growth (4.0 -> 4.5 -> 5.0 -> 6.0) increases
			// vertical edge coverage smoothly without snapping.
			var prev uint8
			for _, h := range []float32{4.0, 4.5, 5.0, 6.0} {
				img := render(tc.useShader, h, 1)
				edge := img.RGBAAt(100, 9).R // y=9.5 is 2.5 DIP above center y=12.0
				if h > 4.0 && edge <= prev {
					t.Fatalf("hover growth height %.1f did not increase edge coverage: %d <= %d", h, edge, prev)
				}
				prev = edge
			}
			if prev < 180 {
				t.Fatalf("at h=6.0 expected strong coverage at y=9.5, got %d", prev)
			}
		})
	}
}

func TestPlayAllPresentWhileAlbumLoadingKeepsActionButtonsAnchored(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, hits := searchApp(t)
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p

	// Open an undownloaded album into SearchLoading (tracks not yet returned, as when clicking from Library).
	a.OpenAlbum(hits[1])
	page := &a.Store.Search.Album
	page.Status = store.SearchLoading
	page.Album = client.Album{}
	a.Sync()

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()

	playLoading, ok := tt.Find(locales.PlayerPlayAll())
	if !ok {
		t.Fatal("Play all should already be mounted while album tracks are loading")
	}
	linkLoading, ok := tt.Find(locales.ActionCopyLink())
	if !ok {
		t.Fatal("Copy link button missing while loading")
	}
	dlLoading, ok := tt.Find(locales.TileDownloadItem(hits[1].Name))
	if !ok {
		t.Fatal("Download button missing while loading")
	}

	// Now tracks finish loading: buttons must stay pixel-locked with 0 horizontal shift.
	page.Status = store.SearchReady
	page.Album = client.Album{
		ID:         page.ID,
		Title:      hits[1].Name,
		TrackCount: 2,
		Tracks: []client.AlbumTrack{
			{ID: "201", DiscNumber: 1, TrackNumber: 1, Name: "First"},
			{ID: "202", DiscNumber: 1, TrackNumber: 2, Name: "Second"},
		},
	}
	a.Sync()
	tt.Frame()

	playReady, ok := tt.Find(locales.PlayerPlayAll())
	if !ok {
		t.Fatal("Play all missing after album loaded")
	}
	linkReady, ok := tt.Find(locales.ActionCopyLink())
	if !ok {
		t.Fatal("Copy link missing after album loaded")
	}
	dlReady, ok := tt.Find(locales.TileDownloadItem(hits[1].Name))
	if !ok {
		t.Fatal("Download missing after album loaded")
	}
	if math.Abs(float64(linkLoading.X-linkReady.X)) > 0.5 ||
		math.Abs(float64(playLoading.X-playReady.X)) > 0.5 ||
		math.Abs(float64(dlLoading.X-dlReady.X)) > 0.5 {
		t.Fatalf("action buttons shifted when album finished loading: link %.1f->%.1f, play %.1f->%.1f, download %.1f->%.1f",
			linkLoading.X, linkReady.X, playLoading.X, playReady.X, dlLoading.X, dlReady.X)
	}
}
