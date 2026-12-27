package ui

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

func settingsWindowApp() *App {
	a, _ := newTestApp(remoteSettings())
	a.Store.Server.Read = time.Now()
	a.Store.Config.Values = map[string]any{}
	a.PageMotion = true
	return a
}

func settingsWindowTester(t *testing.T, target string, always bool) (*App, *ui.Tester) {
	t.Helper()
	a := settingsWindowApp()
	a.ScrollbarsAlways = always
	tt := ui.NewTester(a.View, 1280, 800)
	a.GoSettings(target)
	tt.Frame()
	return a, tt
}

// A deep link used to paint Status before jumping to the requested
// section on the next frame. Even a section too close to the bottom to
// align with the top needs its final position on the very first frame.
func TestSettingsDeepLinkFirstPaint(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, tc := range []struct {
		target string
		always bool
	}{
		{"account", false}, {"appearance", false}, {"updates", false}, {"updates", true},
	} {
		a, tt := settingsWindowTester(t, tc.target, tc.always)
		f := &a.set
		target := f.SecEls[tc.target]
		first := target.LayoutBounds()
		st := a.scrollState("settings")
		extent := st.MaxY()
		if !target.Valid() || first.Y < f.AreaTop || first.Y >= 800 {
			t.Errorf("%s: target not visible on entry: %v", tc.target, first)
		}
		if !tc.always && f.SecEls["lyrics_artwork"].Valid() {
			t.Errorf("%s: mounted offscreen lyric editors on entry", tc.target)
		}
		for range 24 {
			tt.Frame()
			if got := target.LayoutBounds(); math.Abs(float64(got.Y-first.Y)) > .01 || math.Abs(float64(got.H-first.H)) > .01 {
				t.Errorf("%s: target moved from %v to %v while the form opened", tc.target, first, got)
				break
			}
		}
		if !f.SecEls["lyrics_artwork"].Valid() || f.SecEls[tc.target] != target || math.Abs(float64(st.Y()-min(f.Tops[tc.target], st.MaxY()))) > .5 {
			t.Errorf("%s: incomplete form or unstable target after opening", tc.target)
		}
		if tc.always && st.MaxY() != extent {
			t.Errorf("%s: visible scroll bar changed extent from %g to %g", tc.target, extent, st.MaxY())
		}
		// An explicit link to Status overrides the remembered offset.
		a.Go(ScreenHome)
		tt.Frame()
		a.GoSettings("status")
		tt.Frame()
		if st.Y() != 0 {
			t.Errorf("Status retained Y=%g after %s", st.Y(), tc.target)
		}
		tt.Close()
	}
}

// Restoring the view partway through a section should cost only the
// visible viewport. A handful of short headings can follow Jobs.
func TestSettingsReopenAtScrollOffset(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt := settingsWindowTester(t, "", false)
	defer tt.Close()
	tt.Advance(time.Second)
	f, st := &a.set, a.scrollState("settings")
	st.ScrollTo(0, f.Tops["jobs"]+f.SecEls["jobs"].LayoutBounds().H-120)
	tt.Frame()
	tt.Advance(2 * time.Second)
	if a.sig.scrollAlpha.Peek() != 0 {
		t.Fatal("scrollbar did not settle")
	}
	visible := map[string]ui.Rect{}
	for id, el := range f.SecEls {
		b := el.LayoutBounds()
		if b.Y+b.H > f.AreaTop && b.Y < 800 {
			visible[id] = b
		}
	}
	y := st.Y()
	a.Go(ScreenHome)
	tt.Frame()
	a.Go(ScreenSettings)
	for i := range 24 {
		tt.Frame()
		if i == 0 && f.SecEls["account"].Valid() {
			t.Error("returning to Jobs built offscreen Account controls on the same frame")
		}
		if a.sig.scrollAlpha.Peek() != 0 {
			t.Fatalf("frame %d: adding offscreen sections revived the scrollbar", i)
		}
		for id, b := range visible {
			got := f.SecEls[id].LayoutBounds()
			if math.Abs(float64(b.Y-got.Y)) > .01 || math.Abs(float64(min(b.Y+b.H, 800)-min(got.Y+got.H, 800))) > .01 {
				t.Fatalf("frame %d: %s moved from %v to %v on return", i, id, b, got)
			}
		}
	}
	if math.Abs(float64(st.Y()-y)) > .01 || !f.SecEls["account"].Valid() {
		t.Errorf("incomplete restored form or lost offset: got %g, want %g", st.Y(), y)
	}
	tt.Wheel(ui.Point{X: 950, Y: 405}, 0, 48, true, 0)
	if a.sig.scrollAlpha.Peek() == 0 {
		t.Fatal("wheel did not show the scrollbar")
	}
}

// Prepending a section moves the scroll origin but must never take over
// from a touchpad, a wheel notch or a trip back up the index.
func TestSettingsDeepLinkEarlyInput(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, tc := range []struct {
		page    string
		precise bool
		dy      float32
		count   int
	}{
		{"updates", true, -48, 1}, {"account", false, -48, 1},
		{"connection", true, 48, 8}, {"appearance", false, -48, 8},
		{"quality", true, -750, 1}, {"", false, 142, 1},
	} {
		a, tt := settingsWindowTester(t, tc.page, false)
		target := a.set.SecEls[tc.page]
		before := target.LayoutBounds().Y
		last := before
		for n := range tc.count {
			tt.Wheel(ui.Point{X: 950, Y: 405}, 0, tc.dy, tc.precise, 0)
			y := target.LayoutBounds().Y
			if (tc.dy > 0 && y > last+.5) || (tc.dy < 0 && y < last-.5) {
				t.Errorf("%s reversed on wheel event %d: %g -> %g", tc.page, n, last, y)
			}
			if n == 0 && !tc.precise && math.Abs(float64(y-before)) >= math.Abs(float64(tc.dy))-.5 {
				t.Errorf("%s wheel jumped to its destination", tc.page)
			}
			last = y
		}
		if tc.page == "account" && last > a.set.AreaTop+settingsSectionGap && !a.set.SecEls[""].Valid() {
			t.Error("scroll revealed a blank board above Account")
		}
		tt.Advance(time.Second)
		got, want := before-target.LayoutBounds().Y, tc.dy*float32(tc.count)
		if math.Abs(float64(got-want)) > .5 {
			t.Errorf("%s precise=%t: wheel moved the page by %g, want %g", tc.page, tc.precise, got, want)
		}
		tt.Close()
	}
	a, tt := settingsWindowTester(t, "updates", false)
	defer tt.Close()
	target := a.set.SecEls["updates"]
	last := target.LayoutBounds().Y
	if err := tt.Click(locales.SettingsNavStatus()); err != nil {
		t.Fatal(err)
	}
	for i := range 55 {
		tt.Frame()
		next := target.LayoutBounds().Y
		if next < last-.5 {
			t.Fatalf("frame %d: reversed from %g to %g", i, last, next)
		}
		last = next
	}
	if st := a.scrollState("settings"); st.Y() != 0 || st.Scrolling() || !a.set.SecEls[""].Valid() {
		t.Errorf("Status never reached the top, Y=%g", st.Y())
	}
}

// When the last notch would have crossed the current layout, the next
// one must reverse immediately, even before the form finishes opening.
func TestSettingsEarlyWheelReversal(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt := settingsWindowTester(t, "connection", false)
	defer tt.Close()
	target := a.set.SecEls["connection"]
	before := target.LayoutBounds().Y
	start, turn := before, before
	for i := range 9 {
		dy := float32(-48)
		if i >= 5 {
			dy = 48
		}
		tt.Wheel(ui.Point{X: 950, Y: 400}, 0, dy, false, 0)
		y := target.LayoutBounds().Y
		if i >= 5 && y > before+.5 {
			t.Errorf("old momentum after reversal: %g to %g", before, y)
		}
		if i == 4 {
			turn = y
		}
		before = y
	}
	if turn <= start+.5 || before >= turn-.5 {
		t.Fatalf("wheel did not move in both directions: %g -> %g -> %g", start, turn, before)
	}
}

// The neighbouring heading can already exist even though its controls
// are still off screen. Far cards used to wait for the entire prefix.
func TestSettingsCardStartsMovingDuringOpen(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, id := range []string{"account", "server"} {
		a, tt := settingsWindowTester(t, "", false)
		st := a.scrollState("settings")
		a.showSection(id)
		for range 3 {
			tt.Frame()
		}
		if st.Y() <= 0 || !st.Scrolling() {
			t.Errorf("%s card stalled or jumped before its section was ready", id)
		}
		tt.Advance(time.Second)
		if want := min(a.set.Tops[id], st.MaxY()); math.Abs(float64(st.Y()-want)) > .5 || st.Scrolling() {
			t.Errorf("%s settled at %g, want %g", id, st.Y(), want)
		}
		tt.Close()
	}
}

// Before the selection's animated position is known, the selected
// segment and the track used to draw the same rounded background twice.
// The doubled antialiased edge disappeared one frame after mounting.
func TestSettingsAndSearchSegmentFirstPaint(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	shown := ui.NewSignal(false)
	var choices ui.Element
	tt := ui.NewTester(func() {
		a.ensureSignals()
		c := ui.Current()
		a.syncTheme(c)
		ui.OnCleanup(func() { a.forgetTheme(c) })
		ui.Show(shown.Get, func() {
			ui.Column().Children(func() {
				choices = uikit.SettingsSegments("theme", ui.NewSignal(0), []string{locales.SettingsThemeSystem(), locales.SettingsThemeLight(), locales.SettingsThemeDark()})
				a.groupPills(&a.Store.Search)
			})
		})
	}, 1280, 180)
	defer tt.Close()
	shown.Set(true)
	tt.Frame()
	first := cloneRGBAForTest(testImage(t, tt))
	tt.Frame()
	for name, track := range map[string]ui.Element{"settings": choices, "search": a.tabsTrack} {
		if !track.Valid() {
			t.Fatalf("%s track missing", name)
		}
		if n := regionDiffPixels(t, first, testImage(t, tt), track.LayoutBounds()); n != 0 {
			t.Errorf("%s first frame changed %d pixels without input", name, n)
		}
	}
}

// ScrollState publishes the final offset after presentation. The first
// frame needs the same fade over partially visible content as the second.
func TestSettingsDeepLinkFirstPaintEdges(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a := settingsWindowApp()
	a.EdgeFades = true
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	a.GoSettings("updates")
	tt.Frame()
	first := cloneRGBAForTest(testImage(t, tt))
	tt.Frame()
	col := a.set.SecEls["updates"].LayoutBounds()
	edge := ui.Rect{X: col.X, Y: a.set.AreaTop, W: col.W, H: scrollFade}
	if n := regionDiffPixels(t, first, testImage(t, tt), edge); n != 0 {
		t.Errorf("first frame changed %d pixels at the scroll edge", n)
	}
	// Two identical frames are also possible if the fade never mounted.
	a.EdgeFades = false
	a.Sync()
	tt.Frame()
	if regionDiffPixels(t, first, testImage(t, tt), edge) == 0 {
		t.Fatal("partially visible content was not faded on the first frame")
	}
}

func TestSettingsReopenAtScrollOffsetDuringGlide(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt := settingsWindowTester(t, "", false)
	defer tt.Close()
	tt.Advance(time.Second)
	if err := tt.Click(locales.SettingsNavAppearance()); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		tt.Frame()
	}
	st := a.scrollState("settings")
	if !st.Scrolling() || st.Y() <= 0 {
		t.Fatal("expected a moving view")
	}
	start := st.Y()
	var id string
	nearest := float32(-1)
	for key, top := range a.set.Tops {
		if top <= start && top > nearest {
			id, nearest = key, top
		}
	}
	before := a.set.SecEls[id].LayoutBounds()
	a.Go(ScreenHome)
	tt.Frame()
	a.Go(ScreenSettings)
	tt.Frame()
	if first := a.set.SecEls[id].LayoutBounds(); math.Abs(float64(first.Y-before.Y)) > .01 {
		t.Errorf("returned to %s at %g after leaving it at %g", id, first.Y, before.Y)
	}
	tt.Advance(time.Second)
	if math.Abs(float64(st.Y()-start)) > .5 || st.Scrolling() {
		t.Errorf("stale glide moved from %g to %g", start, st.Y())
	}
}

func TestSettingsResizeDuringOpen(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, height := range []float32{800, 2160} {
		a := settingsWindowApp()
		tt := ui.NewTester(a.View, 1280, height)
		a.GoSettings("appearance")
		tt.Frame()
		if height == 800 {
			tt.Resize(1470, 910)
		}
		target := a.set.SecEls["appearance"]
		first := target.LayoutBounds()
		if a.set.SecEls["account"].Valid() {
			t.Errorf("height %g mounted the entire form before paint", height)
		}
		tt.Advance(time.Second)
		if !a.set.SecEls["account"].Valid() || target != a.set.SecEls["appearance"] || math.Abs(float64(first.Y-target.LayoutBounds().Y)) > .01 {
			t.Errorf("height %g shifted or dropped the active section", height)
		}
		tt.Close()
	}
}

// An index click can arrive between the first and last offscreen card.
// Fill in the rest of that section before revealing it and keep the same
// controls mounted throughout.
func TestSettingsOpenPartiallyBuiltSection(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a := settingsWindowApp()
	a.BrowserConsole = true
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	a.GoSettings("")
	tt.Frame()
	for i := 0; i < 18 && !a.set.SecEls["music_video"].Valid(); i++ {
		tt.Frame()
	}
	section := a.set.SecEls["quality"]
	if !section.Valid() {
		t.Fatal("missing quality section")
	}
	first := section.LayoutBounds()
	if first.Y < 800 {
		t.Fatal("quality section unexpectedly visible")
	}
	a.showSection("quality")
	tt.Frame()
	filled := section.LayoutBounds()
	if first.H >= filled.H {
		t.Fatal("all offscreen field groups mounted together")
	}
	tt.Advance(time.Second)
	if final := section.LayoutBounds(); section != a.set.SecEls["quality"] || final.H != filled.H || final.Y < a.set.AreaTop || final.Y >= 800 {
		t.Fatalf("section moved or changed extent after reveal: %v -> %v", filled, final)
	}
}

// Status and configuration arrive independently. A sync account can make a
// section grow after the whole form has opened, above the pinned editor.
func TestSettingsPinTracksLateAccountsBeforePaint(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a := settingsWindowApp()
	a.GoSettings("files")
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()
	tt.Advance(time.Second)
	editor := a.set.SecEls["files"]
	sync := a.set.SecEls["library_sync"]
	before := editor.LayoutBounds()
	if a.set.Opening != nil || before.Y < a.set.AreaTop || before.Y >= 800 {
		t.Fatalf("editor did not settle at the top: %v", before)
	}
	accounts := &client.LibrarySync{Accounts: []client.LibrarySyncAccount{{AccountID: "first"}}}
	for _, status := range []*client.LibrarySync{accounts, nil} {
		h := sync.LayoutBounds().H
		a.Store.Server.Sync = status
		a.Sync()
		tt.Frame()
		if sync.LayoutBounds().H == h {
			t.Fatal("sync rows did not change")
		}
		if got := editor.LayoutBounds(); got != before {
			t.Fatalf("pinned editor moved for one frame: %v -> %v", before, got)
		}
	}

	// A real gesture on the very frame that updates the rows takes over.
	st := a.scrollState("settings")
	y := st.Y()
	a.Store.Server.Sync = accounts
	a.Sync()
	tt.Wheel(ui.Point{X: 850, Y: 440}, 0, 90, true, 0)
	tt.Frame()
	if st.Y() != y+90 {
		t.Fatalf("late status reclaimed the scroll: %g -> %g", y, st.Y())
	}
}

// The account heading can reach the fold while the account list still
// puts the first editor well below it. A resize must fill that space
// before the enlarged window paints, without replacing the visible list.
func TestSettingsRevealAccountEditorsAtTheirOwnPosition(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a := settingsWindowApp()
	a.BrowserConsole = true
	for _, id := range []string{"one", "two", "three", "four", "five"} {
		a.Store.Server.Accounts = append(a.Store.Server.Accounts, client.Account{ID: id, Region: "cn", Enabled: true, State: client.AccountActive})
	}
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	a.GoSettings("")
	tt.Frame()
	for i := 0; i < 8 && !a.set.SecEls["library_sync"].Valid(); i++ {
		tt.Frame()
	}
	account := a.set.SecEls["account"]
	if !account.Valid() {
		t.Fatal("account list missing")
	}
	first := account.LayoutBounds()
	if first.Y >= 800 || first.Y+first.H <= 800 {
		t.Fatalf("account list did not span the fold: %v", first)
	}
	tt.Resize(1280, 1700)
	large := account.LayoutBounds()
	if first.H >= large.H {
		t.Fatalf("expected the editors to mount as the window grew: %v -> %v", first, large)
	}
	tt.Advance(time.Second)
	if last := account.LayoutBounds(); account != a.set.SecEls["account"] || last != large {
		t.Fatalf("account section shifted after resize: %v -> %v", large, last)
	}
}

// The account heading can be in the view a frame before the form is
// tall enough to pin it. A card click must not snap to that temporary end.
func TestSettingsCardBeforeItsSectionCanReachTheTop(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a := settingsWindowApp()
	a.BrowserConsole = true
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	a.GoSettings("")
	tt.Frame()
	tt.Frame() // The press mounted the account list, not all its fields.
	st := a.scrollState("settings")
	if !a.set.SecEls["account"].Valid() || a.set.Tops["account"] <= st.MaxY() {
		t.Fatal("expected the visible account heading above an incomplete form")
	}
	a.showSection("account")
	for range 3 {
		tt.Frame()
	}
	if st.Y() <= 0 || !st.Scrolling() {
		t.Fatalf("the card stalled or jumped to a partial height: %g", st.Y())
	}
	tt.Advance(time.Second)
	if top := a.set.Tops["account"]; math.Abs(float64(st.Y()-top)) > .5 || st.Scrolling() {
		t.Errorf("account settled at %g, want %g", st.Y(), top)
	}
}

// Replacing a tall account list or a loading skeleton can shrink the
// mounted span for just one layout pass. Keep the requested section
// pinned and all its visible controls painted through that pass.
func TestSettingsPinWhenContentShrinksDuringOpen(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, id := range []string{"account", "quality", "library_sync", "migrations"} {
		a := settingsWindowApp()
		a.BrowserConsole = true
		sv := &a.Store.Server
		sv.Wrapper = &client.WrapperStatus{Ready: true}
		height := float32(800)
		if id == "account" {
			height = 740
			for _, name := range []string{"one", "two", "three", "four", "five"} {
				sv.Accounts = append(sv.Accounts, client.Account{ID: name, Region: "cn", Enabled: true, State: client.AccountActive})
			}
		} else {
			sv.Accounts = []client.Account{}
			a.Store.Config.Values = nil
		}
		tt := ui.NewTester(a.View, 1280, height)
		a.GoSettings(id)
		tt.Frame()
		tt.Frame()
		section := a.set.SecEls[id]
		before := section.LayoutBounds()
		if !section.Valid() || before.H <= 0 || math.Abs(float64(before.Y-a.set.AreaTop-settingsPinRoom)) > .5 {
			t.Fatalf("%s not pinned on entry: %v", id, before)
		}
		// Migrations itself keeps its height. A neighbouring skeleton
		// collapses in that case, changing the offset needed to stay pinned.
		heights := make(map[string]float32)
		for key, el := range a.set.SecEls {
			if el.Valid() {
				heights[key] = el.LayoutBounds().H
			}
		}
		if id == "account" {
			sv.Accounts = []client.Account{}
		} else {
			a.Store.Config.Err = "offline"
		}
		a.Sync()
		tt.Frame()
		shrank := false
		for key, h := range heights {
			if el := a.set.SecEls[key]; el.Valid() && el.LayoutBounds().H < h-.5 {
				shrank = true
				break
			}
		}
		if !shrank {
			t.Errorf("%s: no mounted section shrank", id)
		}
		if got := section.LayoutBounds(); !section.Valid() || math.Abs(float64(got.Y-before.Y)) > .5 {
			t.Errorf("%s moved from %g to %g as the form shrank", id, before.Y, got.Y)
		}
		first := captureFrameForPixelCheck(t, tt)
		tt.Advance(time.Second)
		if got := a.set.SecEls[id].LayoutBounds(); got.H <= 0 || math.Abs(float64(got.Y-before.Y)) > .5 {
			t.Errorf("%s did not stay pinned: %v -> %v", id, before, got)
		}
		t.Run(id+"-pixels", func(t *testing.T) {
			skipHeadlessPixelProbe(t)
			view := ui.Rect{X: before.X, Y: before.Y, W: before.W, H: height - before.Y}
			if n := regionDiffPixels(t, first, testImage(t, tt), view); n > 0 {
				t.Errorf("%s: %d pixels changed after the first updated frame", id, n)
			}
		})
		tt.Close()
	}
}

// A precise event can cross more unmeasured sections than will fit in
// one layout. It must arrive on that input frame, including at a real end.
func TestSettingsLargePreciseScrollFirstPaint(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, tc := range []struct {
		page string
		dy   float32
	}{
		{"updates", -1500}, {"updates", -2900}, {"", 2900}, {"", 10000},
	} {
		a, tt := settingsWindowTester(t, tc.page, false)
		target := a.set.SecEls[tc.page]
		before := target.LayoutBounds().Y
		tt.Wheel(ui.Point{X: 950, Y: 405}, 0, tc.dy, true, 0)
		now := before - target.LayoutBounds().Y
		tt.Advance(time.Second)
		last := before - target.LayoutBounds().Y
		end := a.scrollState("settings").MaxY()
		want := max(-end, min(end, tc.dy))
		if math.Abs(float64(now-want)) > .5 || math.Abs(float64(now-last)) > .5 {
			t.Errorf("%q dy=%g: moved %g on input and %g in total, want %g", tc.page, tc.dy, now, last, want)
		}
		tt.Close()
	}
}

// If a backend section was missing when Settings opened, rejoining must
// respect a newer local selection or gesture on the very first live frame.
func TestSettingsReconnectFirstPaint(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, input := range []string{"link", "scroll", "index"} {
		a := settingsWindowApp()
		a.Store.Server.Read = time.Time{}
		tt := ui.NewTester(a.View, 1280, 800)
		a.GoSettings("quality")
		tt.Advance(time.Second)
		if a.set.SecEls["quality"].Valid() {
			t.Fatal("quality must be offline at the start")
		}
		section, want := "quality", a.set.AreaTop+settingsPinRoom
		switch input {
		case "scroll":
			tt.Wheel(ui.Point{X: 950, Y: 405}, 0, 490, true, 0)
			section = "appearance"
		case "index":
			if err := tt.Click(locales.SettingsNavConnection()); err != nil {
				t.Fatal(err)
			}
			section = "connection"
		}
		if input != "link" {
			tt.Advance(time.Second)
			want = a.set.SecEls[section].LayoutBounds().Y
		}
		a.Store.Server.Read = time.Now()
		a.Sync()
		for frame := range 4 {
			tt.Frame()
			el := a.set.SecEls[section]
			if !el.Valid() || math.Abs(float64(el.LayoutBounds().Y-want)) > .5 {
				t.Errorf("%s frame %d: %s at %g, want %g", input, frame, section, el.LayoutBounds().Y, want)
			}
		}
		tt.Close()
	}
}

// An End request can already have reached the bottom of a partial
// form while the selected heading is still too low to pin.
func TestSettingsIndexAtTemporaryEnd(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a := settingsWindowApp()
	a.BrowserConsole = true
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	a.Go(ScreenSettings)
	tt.Frame()
	st := a.scrollState("settings")
	st.ScrollTo(0, 100000)
	tt.Frame()
	from, top := st.Y(), a.set.Tops["account"]
	if from != st.MaxY() || top <= from+.5 || a.set.Opening == nil {
		t.Fatalf("expected a temporary end below Account, got %g of %g (top %g)", from, st.MaxY(), top)
	}
	if err := tt.Click(locales.SettingsNavAccount()); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		tt.Frame()
	}
	if st.Y() <= from || st.Y() >= top || !st.Scrolling() {
		t.Fatalf("index stalled or jumped from %g to %g (target %g)", from, st.Y(), top)
	}
	tt.Advance(time.Second)
	if math.Abs(float64(st.Y()-top)) > .5 || st.Scrolling() {
		t.Fatalf("Account settled at %g, want %g", st.Y(), top)
	}
}

// A click can start a glide while offscreen sections are still mounting.
// The provisional range used to shorten the thumb and send it backwards.
func TestSettingsGlideThumb(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt := settingsWindowTester(t, "quality", false)
	defer tt.Close()
	for range 5 {
		tt.Frame()
	}
	if err := tt.Click(locales.SettingsNavFiles()); err != nil {
		t.Fatal(err)
	}
	for range 16 {
		tt.Frame()
		if settingsThumbVisible(t, a, tt) {
			if a.set.Opening != nil || !a.set.Gliding {
				t.Fatalf("first visible thumb: opening=%t gliding=%t", a.set.Opening != nil, a.set.Gliding)
			}
			return
		}
	}
	t.Fatal("settled scroll range never showed its moving thumb")
}

// A single input between the last mount and the next OnFrame used to
// move the content with no scrollbar feedback.
func TestSettingsGestureAfterLastMount(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt := settingsWindowTester(t, "quality", false)
	defer tt.Close()
	for range 5 {
		tt.Frame()
	}
	if err := tt.Click(locales.SettingsNavFiles()); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 16 && a.set.Opening != nil; i++ {
		tt.Frame()
	}
	if a.set.Opening != nil || !a.set.Gliding {
		t.Fatal("expected the last mount during the glide")
	}
	tt.Wheel(ui.Point{X: 950, Y: 405}, 0, 48, true, 0)
	if !settingsThumbVisible(t, a, tt) {
		t.Fatal("gesture immediately after the last mount lost its scrollbar")
	}
}

// The gutter is flat. Sample the thumb's center against its edge.
func settingsThumbVisible(t testing.TB, a *App, tt *ui.Tester) bool {
	t.Helper()
	img := testImage(t, tt)
	w := img.Bounds().Dx()
	for y := int(a.set.AreaTop) + 1; y < img.Bounds().Dy()-1; y++ {
		x, edge := img.RGBAAt(w-scrollGutter/2, y), img.RGBAAt(w-scrollGutter, y)
		if d := int(x.R) - int(edge.R); d > 12 || d < -12 {
			return true
		}
	}
	return false
}

// A Recorder can dispatch two events before the next layout. Tester.Wheel
// presents a frame after each event and would hide lost trackpad deltas.
func TestSettingsScrollBurstDuringOpen(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	const dt = time.Second / 60
	at := ui.Point{X: 950, Y: 405}
	touch := func(dy float32) ui.ScrollEvent { return ui.ScrollEvent{DY: dy, Precise: true} }
	for _, tc := range []struct {
		page        string
		first, last ui.ScrollEvent
	}{
		{"", touch(300), touch(50)}, {"", touch(50), touch(300)},
		{"", touch(300), touch(-250)}, {"", touch(300), touch(-300)},
		{"quality", touch(-300), touch(-50)}, {"quality", touch(-300), touch(350)},
		{"", touch(10000), touch(-100)}, {"updates", touch(-10000), touch(100)},
		{"", touch(300), ui.ScrollEvent{Precise: true, Phase: ui.ScrollCanceled}},
		{"quality", touch(-300), ui.ScrollEvent{DY: 350}},
		{"quality", ui.ScrollEvent{DY: -300}, touch(48)},
	} {
		a := settingsWindowApp()
		rec := ui.NewRecorder(a.View, ui.RecorderOptions{Width: 1280, Height: 800})
		rec.Frame(0, nil)
		rec.Frame(dt, func() { a.GoSettings(tc.page) })
		target := a.set.SecEls[tc.page]
		before := target.LayoutBounds().Y
		rec.AdvanceTo(2 * dt)
		rec.SendScroll(at, tc.first)
		rec.SendScroll(at, tc.last)
		rec.Frame(2*dt, nil)
		first := before - target.LayoutBounds().Y
		last := first
		for i := 3; i < 24; i++ {
			rec.Frame(time.Duration(i)*dt, nil)
			y := before - target.LayoutBounds().Y
			if tc.last.Precise && math.Abs(float64(y-first)) > .5 || !tc.last.Precise && y < last-.5 {
				t.Errorf("%q %v then %v: changed direction or resumed on frame %d (%g to %g)", tc.page, tc.first, tc.last, i, last, y)
				break
			}
			last = y
		}
		// Clamp each input against the real ends of the completed form.
		limit := a.scrollState("settings").MaxY()
		start := min(a.set.Tops[tc.page], limit)
		want := start
		if tc.first.Precise {
			want = max(0, min(want+tc.first.DY, limit))
		}
		end := max(0, min(want+tc.last.DY, limit))
		if tc.last.Precise {
			want = end
		}
		if math.Abs(float64(first-(want-start))) > .5 || math.Abs(float64(last-(end-start))) > .5 {
			t.Errorf("%q %v then %v: moved %g then %g, want %g then %g", tc.page, tc.first, tc.last, first, last, want-start, end-start)
		}
		rec.Close()
	}
}

// A thumb drag takes over before the next frame. A touchpad also
// interrupts a native wheel notch, which ScrollState.Scrolling omits.
func TestSettingsInputTakesOverDuringOpen(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	const dt = time.Second / 120
	at := ui.Point{X: 950, Y: 405}
	for _, input := range []string{"wheel", "touchpad", "reverse"} {
		a := settingsWindowApp()
		rec := ui.NewRecorder(a.View, ui.RecorderOptions{Width: 1280, Height: 800, FrameRate: 120})
		rec.Frame(0, nil)
		rec.Frame(dt, func() { a.GoSettings("") })
		target := a.set.SecEls[""]
		before := target.LayoutBounds().Y
		rec.Scroll(at, 0, 50)
		rec.Frame(2*dt, nil)
		rec.Frame(3*dt, nil)
		m := a.set.Opening
		if m == nil {
			t.Fatal("settings finished opening before the drag")
		}
		next := 4
		if input == "reverse" {
			rec.SendScroll(at, ui.ScrollEvent{DY: 48})
			rec.Frame(4*dt, nil)
			rec.Frame(5*dt, nil)
			rec.Scroll(at, 0, -10)
			next = 6
		} else {
			rec.SendScroll(at, ui.ScrollEvent{DY: m.St.MaxY(), Precise: input == "touchpad"})
			from := ui.Point{X: 1280 - scrollGutter/2, Y: 125}
			rec.Drag(from, ui.Point{X: from.X, Y: from.Y + 45})
		}
		y := before - target.LayoutBounds().Y
		if y == m.St.Y() {
			t.Fatalf("%s: input did not move the view", input)
		}
		for i := next; i < 28; i++ {
			rec.Frame(time.Duration(i)*dt, nil)
			if math.Abs(float64(m.St.Y()-y)) > .5 {
				t.Errorf("%s: on frame %d input to %g gave way to %g", input, i, y, m.St.Y())
				break
			}
		}
		rec.Close()
	}
}

func openRealSettingsNav(t *testing.T, loc string, w, h float32, withPlayer, autoCheck bool) (*App, *ui.Tester) {
	t.Helper()
	a, act := newTestApp(remoteSettings())
	a.Act = applyingActions{fakeActions: act, app: a}
	a.Store.Server.Read, a.Store.Config.Values = time.Now(), map[string]any{}
	a.Store.Server.Rules, a.Store.Server.Hooks = &client.Rules{}, &client.Hooks{Enabled: true}
	a.Settings.AutoCheckUpdates, a.PageMotion, a.Screen = autoCheck, true, ScreenHome
	if withPlayer {
		a.Player = NewPlayback()
		a.Player.Available.Set(true)
	}
	tt := ui.NewTester(a.View, w, h)
	t.Cleanup(func() { tt.SetLocale(""); tt.Close() })
	tt.SetLocale(loc)
	tt.Frame()
	if b, ok := findBtnInX(tt, locales.NavSettings(), 0, sidebarWidth+2, 1); ok {
		tt.ClickAt(b.Bounds.Center())
	}
	if tt.Advance(time.Second); a.Screen != ScreenSettings || a.set.Opening != nil {
		t.Fatalf("%s: failed to enter Settings via sidebar", loc)
	}
	return a, tt
}

func findBtnInX(tt *ui.Tester, label string, minX, maxX, minH float32) (ui.AccessInfo, bool) {
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleButton && n.Name == label && !n.Offscreen && n.Bounds.H >= minH && n.Bounds.X >= minX && n.Bounds.X+n.Bounds.W <= maxX {
			return n, true
		}
	}
	return ui.AccessInfo{}, false
}

func navRailClick(t *testing.T, tt *ui.Tester, label string, settle bool) {
	t.Helper()
	for _, dy := range []float32{0, 80, 80, -80, -80, -80, 120} {
		if dy != 0 {
			tt.Wheel(ui.Point{X: sidebarWidth + settingsNavWidth/2, Y: 400}, 0, dy, true, 0)
		}
		if b, ok := findBtnInX(tt, label, sidebarWidth-1, sidebarWidth+settingsNavWidth+2, 28); ok {
			tt.ClickAt(b.Bounds.Center())
			if settle {
				tt.Advance(time.Second)
			}
			return
		}
	}
	t.Fatalf("settings-nav %q not revealed", label)
}

func wheelSettingsEdge(a *App, tt *ui.Tester, pt ui.Point, dy float32, precise bool) map[string]bool {
	st, seen := a.scrollState("settings"), map[string]bool{a.set.Page: true}
	for i := 0; i < 160 && (dy > 0 && st.Y() < st.MaxY()-.5 || dy < 0 && st.Y() > .5); i++ {
		tt.Wheel(pt, 0, dy, precise, 0)
		if !precise {
			tt.Advance(220 * time.Millisecond)
		}
		seen[a.set.Page] = true
	}
	tt.Advance(300 * time.Millisecond)
	seen[a.set.Page] = true
	return seen
}

// Real sidebar entry, 4-locale × 18/19 left-nav traversal, smooth wheel tail
// highlight & reversal (D1/D2/D4), and multi-section same-MaxY fidelity.
func TestSettingsWheelTailAndNavTraversal(t *testing.T) {
	ui.TakeTurn(t)
	for _, loc := range locales.Supported {
		for _, withPlayer := range []bool{false, true} {
			t.Run(loc, func(t *testing.T) {
				a, tt := openRealSettingsNav(t, loc, 1280, 800, withPlayer, true)
				st, pt := a.scrollState("settings"), ui.Point{X: 860, Y: 400}
				verifyClick := func(id, lbl string) {
					navRailClick(t, tt, lbl, true)
					r := a.set.SecEls[id].Bounds()
					top, bot, body, cur := max(r.Y+settingsHeadingHeight-1, a.set.AreaTop), min(r.Y+r.H, 800), false, 0
					for _, n := range tt.AccessAll() {
						if n.Role == ui.RoleButton && n.Current == ui.CurrentLocation && !n.Offscreen && n.Bounds.X >= sidebarWidth-1 && n.Bounds.X+n.Bounds.W <= sidebarWidth+settingsNavWidth+2 {
							cur++
						}
						if n.Role != ui.RoleHeading && !n.Offscreen && n.Bounds.H > 0 && n.Bounds.X >= sidebarWidth+settingsNavWidth-1 && n.Bounds.Y >= top-1 && n.Bounds.Y+n.Bounds.H <= bot+1 {
							body = true
						}
					}
					if a.set.Page != id || math.Abs(float64(st.Y()-min(a.set.Tops[id], st.MaxY()))) > 1 || !body || cur != 1 {
						t.Errorf("player=%t %q: page=%q Y=%g/%g body=%t cur=%d", withPlayer, id, a.set.Page, st.Y(), st.MaxY(), body, cur)
					}
				}
				for _, g := range settingsNav {
					for _, p := range g.Pages {
						if a.showSettingsPage(p) {
							verifyClick(p.Id, a.settingsPageForHost(p).Label())
						}
					}
				}
				verifyClick("updates", locales.SettingsNavUpdates())
				verifyClick("about", locales.SettingsNavAbout())
				verifyClick("", locales.SettingsNavStatus())
				seen := wheelSettingsEdge(a, tt, pt, 120, !withPlayer || loc == "en" || loc == "zh-Hans")
				_, abtVis := findBtnInX(tt, locales.SettingsNavAbout(), sidebarWidth-1, sidebarWidth+settingsNavWidth+2, 28)
				if a.set.Page != "about" || !seen["updates"] || !abtVis {
					t.Errorf("player=%t wheel down: page=%q sawUpdates=%t navAboutVis=%t", withPlayer, a.set.Page, seen["updates"], abtVis)
				}
				tt.Wheel(pt, 0, -16, true, 0)
				up := a.set.Page
				tt.Wheel(pt, 0, 16, true, 0)
				if up != "updates" || a.set.Page != "about" {
					t.Errorf("player=%t -16/+16: got %q -> %q", withPlayer, up, a.set.Page)
				}
				if wheelSettingsEdge(a, tt, pt, -180, true); a.set.Page != "" {
					t.Errorf("player=%t wheel reversal ended on %q", withPlayer, a.set.Page)
				}
			})
		}
	}
	t.Run("720-and-tall-2160", func(t *testing.T) {
		a, tt := openRealSettingsNav(t, "zh-Hans", 1280, 720, true, true)
		if wheelSettingsEdge(a, tt, ui.Point{X: 960, Y: 360}, 150, true); a.set.Page != "about" {
			t.Errorf("1280x720 step=150 landed on %q, want about", a.set.Page)
		}
		ta, ttt := openRealSettingsNav(t, "en", 1280, 2160, true, true)
		tst, seen := ta.scrollState("settings"), wheelSettingsEdge(ta, ttt, ui.Point{X: 900, Y: 800}, 100, true)
		for _, p := range []struct{ id, lbl string }{
			{"appearance", locales.SettingsNavAppearance()}, {"playback", locales.PlayerTitle()},
			{"updates", locales.SettingsNavUpdates()}, {"about", locales.SettingsNavAbout()},
		} {
			if navRailClick(t, ttt, p.lbl, true); ta.set.Tops[p.id] <= tst.MaxY() || !seen[p.id] || ta.set.Page != p.id || math.Abs(float64(tst.Y()-tst.MaxY())) > 1 {
				t.Errorf("tall %q: top=%g maxY=%g seen=%t page=%q Y=%g", p.id, ta.set.Tops[p.id], tst.MaxY(), seen[p.id], ta.set.Page, tst.Y())
			}
		}
		if wheelSettingsEdge(ta, ttt, ui.Point{X: 900, Y: 800}, -150, true); ta.set.Page != "" {
			t.Errorf("tall reversal ended on %q", ta.set.Page)
		}
	})
}

// Clamped overscroll preserves tail pin across dynamic relayout (D3), active clicks
// beat stale momentum & wheel glides while manual wheel takes over, and same-Y
// switching keeps scrollbar drags intact (S1).
func TestSettingsTailPinInertiaAndOverscroll(t *testing.T) {
	ui.TakeTurn(t)
	a, tt := openRealSettingsNav(t, "zh-Hans", 1280, 800, true, false)
	st, pt := a.scrollState("settings"), ui.Point{X: 860, Y: 400}
	checkAt := func(what, page string) {
		if a.set.Page != page || math.Abs(float64(st.Y()-st.MaxY())) > 1 {
			t.Errorf("%s: page=%q Y=%g/%g", what, a.set.Page, st.Y(), st.MaxY())
		}
	}
	navRailClick(t, tt, locales.SettingsNavUpdates(), true)
	if navRailClick(t, tt, locales.SettingsNavAbout(), true); a.set.Page != "about" || a.set.PinY < 0 {
		t.Errorf("same-Y switch: page=%q pinY=%g", a.set.Page, a.set.PinY)
	}
	endY, thumb := st.MaxY(), ui.Point{X: 1280 - scrollGutter/2, Y: 775}
	tt.MoveTo(thumb)
	tt.Drag(thumb, ui.Point{X: thumb.X, Y: 520})
	if tt.Advance(300 * time.Millisecond); st.Y() >= endY-20 {
		t.Errorf("scrollbar drag snapped back: Y=%g/%g", st.Y(), endY)
	}
	navRailClick(t, tt, locales.SettingsNavAbout(), false)
	for range 3 {
		tt.Frame()
		tt.SendScroll(pt, ui.ScrollEvent{DY: -30, Precise: true, Momentum: true, Phase: ui.ScrollMoved})
	}
	tt.Advance(time.Second)
	checkAt("stale momentum vs click", "about")
	tt.Wheel(pt, 0, -120, false, 0)
	navRailClick(t, tt, locales.SettingsNavAbout(), true)
	checkAt("discrete wheel vs click", "about")
	navRailClick(t, tt, locales.SettingsNavStatus(), false)
	tt.Frame()
	tt.Wheel(pt, 0, 48, true, 0)
	if tt.Advance(time.Second); st.Y() < 100 || a.set.PinSet {
		t.Errorf("manual wheel failed to interrupt glide: Y=%g pinSet=%t", st.Y(), a.set.PinSet)
	}
	navRailClick(t, tt, locales.SettingsNavUpdates(), true)
	if tt.Wheel(pt, 0, -16, true, 0); a.set.Page != "updates" {
		t.Errorf("-16 from updates jumped to %q", a.set.Page)
	}
	navRailClick(t, tt, locales.SettingsNavAbout(), true)
	beforeMax := st.MaxY()
	tt.Wheel(pt, 0, 48, true, 0)
	tt.SendScroll(pt, ui.ScrollEvent{DY: 24, Precise: true, Momentum: true, Phase: ui.ScrollMoved})
	tt.Advance(200 * time.Millisecond)
	for _, grow := range []bool{true, false} {
		sw, ok := tt.AccessByRole(ui.RoleSwitch, locales.UpdatesAutoCheckTitle())
		if !ok || sw.Offscreen {
			t.Fatal("autocheck switch not visible")
		}
		tt.ClickAt(sw.Bounds.Center())
		tt.Advance(time.Second)
		if grow && st.MaxY() <= beforeMax+10 {
			t.Errorf("AutoCheckUpdates did not grow MaxY (%g -> %g)", beforeMax, st.MaxY())
		}
		checkAt("overscroll relayout", "about")
	}
}

// Settings-nav fades only truly overflowing edges (never short lists
// that already fit all items, and never dimming an active item revealed by
// ScrollIntoView at the top or bottom).
func TestSettingsNavEdgeFadeAndTailCue(t *testing.T) {
	ui.TakeTurn(t)
	const navPadTop, navPadBottom float32 = 4, 12
	fadeDiff := func(t *testing.T, a *App, tt *ui.Tester, r ui.Rect) int {
		t.Helper()
		a.EdgeFades = true
		a.Sync()
		tt.Advance(scrollHold + scrollFadeOut + 50*time.Millisecond)
		with := cloneRGBAForTest(testImage(t, tt))
		a.EdgeFades = false
		a.Sync()
		tt.Frame()
		diff := regionDiffPixels(t, with, testImage(t, tt), r)
		a.EdgeFades = true
		a.Sync()
		tt.Frame()
		return diff
	}
	navRect := func(t *testing.T, tt *ui.Tester) ui.Rect {
		t.Helper()
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleScroll && !n.Offscreen && n.Bounds.W <= settingsNavWidth+2 {
				return n.Bounds
			}
		}
		t.Fatal("settings-nav scroll container missing")
		return ui.Rect{}
	}
	navBands := func(t *testing.T, tt *ui.Tester) (topBand, botBand ui.Rect) {
		t.Helper()
		nb := navRect(t, tt)
		return ui.Rect{X: nb.X, Y: nb.Y, W: nb.W - scrollGutter, H: scrollFade},
			ui.Rect{X: nb.X, Y: nb.Y + nb.H - scrollFade, W: nb.W - scrollGutter, H: scrollFade}
	}
	for _, loc := range locales.Supported {
		for _, withPlayer := range []bool{false, true} {
			t.Run(loc, func(t *testing.T) {
				a, tt := openRealSettingsNav(t, loc, 1280, 800, withPlayer, true)
				navSt := a.scrollState("settings-nav")
				topBand, botBand := navBands(t, tt)
				botDiff := fadeDiff(t, a, tt, botBand)
				topDiff := fadeDiff(t, a, tt, topBand)
				_, wantBot := uikit.ScrollEdgeBands(navSt.Y(), navSt.MaxY(), navPadTop, navPadBottom, scrollFade)
				if topDiff != 0 {
					t.Errorf("player=%t 800DIP initial top band faded %d px (want 0)", withPlayer, topDiff)
				}
				if wantBot <= 0 && botDiff != 0 {
					t.Errorf("player=%t 800DIP non-overflowing list (maxY=%g) faded bottom by %d px (want 0)", withPlayer, navSt.MaxY(), botDiff)
				}
				if wantBot > 0 && botDiff == 0 {
					t.Errorf("player=%t 800DIP overflowing nav (maxY=%g) missing initial bottom fade cue", withPlayer, navSt.MaxY())
				}

				checkedShort := wantBot <= 0
				// Guarantee we exercise the overflowing path regardless of OS font metrics.
				if wantBot <= 0 {
					tt.Resize(1280, 660)
					tt.Advance(200 * time.Millisecond)
					topBand, botBand = navBands(t, tt)
					_, overflowBot := uikit.ScrollEdgeBands(navSt.Y(), navSt.MaxY(), navPadTop, navPadBottom, scrollFade)
					if overflowBot <= 0 {
						t.Fatalf("player=%t 660DIP nav did not overflow (maxY=%g)", withPlayer, navSt.MaxY())
					}
					if d := fadeDiff(t, a, tt, topBand); d != 0 {
						t.Errorf("player=%t 660DIP initial top band faded %d px (want 0)", withPlayer, d)
					}
					if d := fadeDiff(t, a, tt, botBand); d == 0 {
						t.Errorf("player=%t 660DIP overflowing nav missing initial bottom fade cue", withPlayer)
					}
				}

				// Revealing Updates or About must keep the active item clear of the bottom fade,
				// while About at the bottom restores clear bottom and shows a soft top fade.
				navRailClick(t, tt, locales.SettingsNavUpdates(), true)
				if upd, ok := findBtnInX(tt, locales.SettingsNavUpdates(), sidebarWidth-1, sidebarWidth+settingsNavWidth+2, 28); !ok {
					t.Fatalf("player=%t Updates nav not visible", withPlayer)
				} else if d := fadeDiff(t, a, tt, upd.Bounds); d != 0 {
					t.Errorf("player=%t active Updates dimmed by edge fade (%d px)", withPlayer, d)
				}
				navRailClick(t, tt, locales.SettingsNavAbout(), true)
				abt, ok := findBtnInX(tt, locales.SettingsNavAbout(), sidebarWidth-1, sidebarWidth+settingsNavWidth+2, 28)
				if !ok {
					t.Fatalf("player=%t About nav not visible", withPlayer)
				}
				if d := fadeDiff(t, a, tt, abt.Bounds); d != 0 {
					t.Errorf("player=%t active About dimmed by bottom edge fade (%d px)", withPlayer, d)
				}
				if d := fadeDiff(t, a, tt, topBand); d == 0 {
					t.Errorf("player=%t scrolled-down nav missing top edge fade", withPlayer)
				}
				navRailClick(t, tt, locales.SettingsNavStatus(), true)
				if navY := navSt.Y(); navY > .5 || fadeDiff(t, a, tt, topBand) != 0 {
					t.Errorf("player=%t returning to Status left navY=%g or top fade active", withPlayer, navY)
				}
				if loc == "zh-Hans" && withPlayer {
					a.Theme = "light"
					if d := fadeDiff(t, a, tt, botBand); d == 0 {
						t.Errorf("light theme overflowing nav missing bottom fade cue")
					}
					a.Theme = "dark"
					a.Sync()
					tt.Frame()
				}

				// Guarantee we also exercise the non-overflowing (short-list) invariant on every font.
				if !checkedShort {
					tt.Resize(1280, 1040)
					tt.Advance(200 * time.Millisecond)
					topBand, botBand = navBands(t, tt)
					if _, shortBot := uikit.ScrollEdgeBands(navSt.Y(), navSt.MaxY(), navPadTop, navPadBottom, scrollFade); shortBot > 0 {
						t.Fatalf("player=%t 1040DIP nav unexpectedly overflowed (maxY=%g)", withPlayer, navSt.MaxY())
					}
					if d := fadeDiff(t, a, tt, topBand); d != 0 {
						t.Errorf("player=%t 1040DIP short list faded top by %d px (want 0)", withPlayer, d)
					}
					if d := fadeDiff(t, a, tt, botBand); d != 0 {
						t.Errorf("player=%t 1040DIP short list faded bottom by %d px (want 0)", withPlayer, d)
					}
				}
			})
		}
	}
}

// Japanese settings-nav items truncated when navMark badges appear must
// expose their full label via TooltipTruncated on hover (and stay silent when fit),
// independent of OS font metrics (e.g. Linux Noto Sans vs macOS Hiragino Sans).
func TestSettingsNavJapaneseBadgeTooltip(t *testing.T) {
	ui.TakeTurn(t)
	hoverDeltaAt := func(tt *ui.Tester, b ui.AccessInfo, label string, away ui.Point) int {
		tt.MoveTo(away)
		tt.Advance(time.Second)
		before := strings.Count(strings.Join(tt.Texts(), "\n"), label)
		tt.MoveTo(b.Bounds.Center())
		tt.Advance(time.Second)
		after := strings.Count(strings.Join(tt.Texts(), "\n"), label)
		tt.MoveTo(away)
		tt.Advance(time.Second)
		return after - before
	}
	// 1. Real 1280x800 Japanese Settings nav: TooltipTruncated must match actual
	// font-measured truncation for every target, with and without navMark badges.
	// settingsNavItem lays out Padding(0,10) + 15px icon + 9px gap = 44px chrome,
	// plus 13px badge + 9px gap = 22px extra when a navMark badge is visible.
	const navBaseChrome, navBadgeChrome float32 = 44, 66
	a, tt := openRealSettingsNav(t, "ja", 1280, 800, true, true)
	targets := []string{locales.SettingsNavMusicVideo(), locales.SettingsNavFiles(), locales.SettingsNavLyricsArtwork()}
	shapeInCtx := func(app *App, lbl string) float32 {
		st := style.Of(style.FontSize(13), style.FontWeight(500), style.SingleLine(true))
		if ctx := app.uiCtx(); ctx != nil {
			return ctx.ShapeText(lbl, st, 0).Width
		}
		return ui.ShapeText(lbl, st, 0).Width
	}
	checkRealNav := func(phase string, badged bool) {
		chrome := navBaseChrome
		if badged {
			chrome = navBadgeChrome
		}
		for _, lbl := range targets {
			b, ok := findBtnInX(tt, lbl, sidebarWidth-1, sidebarWidth+settingsNavWidth+2, 28)
			if !ok {
				t.Fatalf("%s: ja nav %q not visible", phase, lbl)
			}
			slotW := b.Bounds.W - chrome
			nat := shapeInCtx(a, lbl)
			d := hoverDeltaAt(tt, b, lbl, ui.Point{X: 1200, Y: 400})
			switch {
			case nat > slotW+1:
				if d != 1 {
					t.Errorf("%s: truncated ja nav %q (nat=%.1f > slot=%.1f) tooltip delta=%d (want 1)", phase, lbl, nat, slotW, d)
				}
			case nat < slotW-1:
				if d != 0 {
					t.Errorf("%s: untruncated ja nav %q (nat=%.1f < slot=%.1f) tooltip delta=%d (want 0)", phase, lbl, nat, slotW, d)
				}
			}
		}
	}
	a.Store.Config.Failed = map[string]string{
		"download.music_video_quality": "invalid",
		"download.downloads_dir":       "invalid",
		"download.lyrics_timing":       "invalid",
	}
	a.Sync()
	tt.Frame()
	checkRealNav("badged", true)
	a.Store.Config.Failed = nil
	a.Sync()
	tt.Frame()
	checkRealNav("unbadged", false)

	// 2. Deterministic font-independent proof on production settingsNavItem:
	// size the rail width from the tester's own ja-locale text engine so the 22px
	// navMark badge (13px icon + 9px gap) is guaranteed to flip the exact same
	// Japanese label from fitting (nat+11) to truncated (nat-11) on every OS.
	isoApp, _ := newTestApp(remoteSettings())
	isoApp.Store.Server.Read, isoApp.Store.Config.Values = time.Now(), map[string]any{}
	isoApp.ensureSignals()
	isoApp.set.EnsureSignals()
	isoApp.set.PageSig.Set("")

	lbl := targets[1]
	rowWSig := ui.NewSignal(float32(300))
	pg := settingsPage{Id: "files", Label: func() string { return lbl }, Icon: icDisk}
	ttIso := ui.NewTester(func() {
		isoApp.attachCtx(ui.Current())
		navSt := isoApp.scrollState("settings-nav-iso")
		navExtent := ui.NewMemo(navSt.MaxY)
		pageSel := ui.NewSelector(isoApp.set.PageSig)
		idle := ui.NewMemo(func() style.Color { return adaptiveInk.Muted })
		ui.Box().Style(style.Padding(16), style.Width(420), style.Height(160)).Children(func() {
			nav := ui.Column().Style(style.Width(func() style.Length { return style.Px(rowWSig.Get()) })).Children(func() {
				isoApp.settingsNavItem(ui.Element{}, navSt, pageSel, navExtent, idle.Get, defaultWallpaperBackdropPalette, pg)
			})
			_ = nav
		})
	}, 420, 160)
	defer func() { ttIso.SetLocale(""); ttIso.Close() }()
	ttIso.SetLocale("ja")
	ttIso.Frame()
	nat := shapeInCtx(isoApp, lbl)
	// settingsNavItem uses Padding(0,10) + 15px leading icon + 9px gap = 44px;
	// adding a badge consumes 13px icon + 9px gap = 22px more (66px total).
	rowW := float32(math.Ceil(float64(nat))) + 55
	rowWSig.Set(rowW)
	ttIso.Frame()

	findIsoBtn := func() ui.AccessInfo {
		t.Helper()
		b, ok := ttIso.AccessByRole(ui.RoleButton, lbl)
		if !ok || b.Offscreen {
			t.Fatalf("isolated ja nav %q not visible", lbl)
		}
		return b
	}
	isoApp.Store.Config.Failed = map[string]string{"download.downloads_dir": "invalid"}
	isoApp.Sync()
	ttIso.Frame()
	if d := hoverDeltaAt(ttIso, findIsoBtn(), lbl, ui.Point{X: 390, Y: 140}); d != 1 {
		t.Errorf("deterministic badged settingsNavItem %q (rowW=%.0f nat=%.1f) tooltip delta=%d (want 1)", lbl, rowW, nat, d)
	}
	isoApp.Store.Config.Failed = nil
	isoApp.Sync()
	ttIso.Frame()
	if d := hoverDeltaAt(ttIso, findIsoBtn(), lbl, ui.Point{X: 390, Y: 140}); d != 0 {
		t.Errorf("deterministic unbadged settingsNavItem %q (rowW=%.0f nat=%.1f) tooltip delta=%d (want 0)", lbl, rowW, nat, d)
	}
}

// Same-Y updates <-> about switches must keep pinY valid so immediate
// layout growth, shrink, window resize, and Updates AutoCheck toggle stay anchored
// on frame 0 without jumping or breaking subsequent scrollbar drags.
func TestSettingsNavSameYPinAcrossLayoutChanges(t *testing.T) {
	ui.TakeTurn(t)
	a, tt := openRealSettingsNav(t, "zh-Hans", 1280, 800, true, false)
	st := a.scrollState("settings")
	navRailClick(t, tt, locales.SettingsNavUpdates(), true)
	navRailClick(t, tt, locales.SettingsNavAbout(), true)
	if a.set.PinY < 0 || a.set.Page != "about" {
		t.Fatalf("after updates->about: page=%q pinY=%g", a.set.Page, a.set.PinY)
	}
	about := a.set.SecEls["about"]
	before := about.LayoutBounds()
	// Immediate content growth above About without an intermediate frame must compensate pre-paint.
	a.Store.Server.Sync = &client.LibrarySync{Accounts: []client.LibrarySyncAccount{{AccountID: "a1"}, {AccountID: "a2"}}}
	a.Sync()
	tt.Frame()
	if got := about.LayoutBounds(); a.set.Page != "about" || a.set.PinY < 0 || math.Abs(float64(got.Y-before.Y)) > 1 {
		t.Errorf("frame-0 growth after same-Y switch shifted About: page=%q pinY=%g Y=%g->%g", a.set.Page, a.set.PinY, before.Y, got.Y)
	}
	a.Store.Server.Sync = nil
	a.Sync()
	tt.Frame()
	if a.set.Page != "about" || a.set.PinY < 0 || math.Abs(float64(st.Y()-st.MaxY())) > 1 {
		t.Errorf("shrink after growth lost About pin: page=%q pinY=%g Y=%g/%g", a.set.Page, a.set.PinY, st.Y(), st.MaxY())
	}
	for _, h := range []float32{960, 720, 800} {
		tt.Resize(1280, h)
		tt.Advance(200 * time.Millisecond)
		if a.set.Page != "about" || a.set.PinY < 0 || math.Abs(float64(st.Y()-st.MaxY())) > 1 {
			t.Errorf("resize height=%g lost About pin: page=%q pinY=%g Y=%g/%g", h, a.set.Page, a.set.PinY, st.Y(), st.MaxY())
		}
	}
	// Switch back about->updates at same MaxY, toggle AutoCheckUpdates ON, keep Updates pinned in place.
	navRailClick(t, tt, locales.SettingsNavUpdates(), true)
	sw, ok := tt.AccessByRole(ui.RoleSwitch, locales.UpdatesAutoCheckTitle())
	if !ok || sw.Offscreen {
		t.Fatal("autocheck switch missing")
	}
	swY := sw.Bounds.Y
	tt.ClickAt(sw.Bounds.Center())
	tt.Advance(time.Second)
	swAfter, _ := tt.AccessByRole(ui.RoleSwitch, locales.UpdatesAutoCheckTitle())
	if a.set.Page != "updates" || a.set.PinY < 0 || math.Abs(float64(swAfter.Bounds.Y-swY)) > 1 {
		t.Errorf("about->updates + toggle AutoCheck shifted switch: page=%q pinY=%g swY=%g->%g", a.set.Page, a.set.PinY, swY, swAfter.Bounds.Y)
	}
}
