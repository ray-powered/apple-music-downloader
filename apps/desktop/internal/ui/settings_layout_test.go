package ui

import (
	"image"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/locales"
	"amdl/internal/themes"
)

// A theme with artwork behind the settings made the border-only rows in
// General and Playback hard to read. Compare the actual interior of those
// rows with the download surface, and use the accessible switch bounds so
// the check includes the hit targets, not just the position of the text.
func TestSettingsRowSurfacesAndSwitchAlignment(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Player = NewPlayback()
	a.Store.Server.Read = time.Now()
	a.Store.Config.Values = map[string]any{"download": map[string]any{"overwrite_existing": true}}
	a.GoSettings("files")
	tt := stillTester(a.View, 1280, 940)
	defer tt.Close()
	tt.SetScale(1)
	for _, theme := range []string{"dark", "light"} {
		a.Theme = theme
		var right float32
		for _, row := range []struct{ section, label string }{
			{"files", locales.FieldOverwriteLabel()},
			{"appearance", locales.SettingsNotifyTitle()},
			{"playback", locales.PlayerSoundCheck()},
			{"updates", locales.UpdatesAutoCheckTitle()},
			{"lyrics_artwork", locales.FieldEmbedLyricsLabel()},
		} {
			a.GoSettings(row.section)
			for range 4 {
				tt.Frame()
			}
			if a.uiCtx().Theme().Dark != (theme == "dark") {
				t.Fatalf("theme %s was not applied to %s", theme, row.section)
			}
			sw, ok := tt.AccessByRole(ui.RoleSwitch, row.label)
			if !ok || sw.Offscreen || sw.Bounds.W <= 0 || sw.Bounds.H <= 0 {
				t.Fatalf("%s switch unavailable in %s", row.label, row.section)
			}
			if right == 0 {
				right = sw.Bounds.X + sw.Bounds.W
			}
			if x := sw.Bounds.X + sw.Bounds.W; x != right {
				t.Errorf("%s %s switch ends at %.1f, download switch ends at %.1f", theme, row.section, x, right)
			}
			t.Run("pixels/"+theme+"/"+row.section, func(t *testing.T) {
				skipHeadlessPixelProbe(t)
				want := DarkTokens.Raise
				if theme == "light" {
					want = LightTokens.Raise
				}
				got := colorAt(testImage(t, tt), int(right)+6, int(sw.Bounds.Center().Y))
				if colorDist(got, want) > 3 {
					t.Errorf("%s %s switch sits on %v, want group surface %v", theme, row.section, got, want)
				}
			})
		}
	}
}

func TestSettingsNavigationRevealsCurrentSection(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Store.Server.Read = time.Now()
	a.Store.Config.Values = map[string]any{}
	a.GoSettings("about")
	tt := stillTester(a.View, 820, 560)
	defer tt.Close()
	for _, page := range []struct{ id, name string }{
		{"about", locales.SettingsNavAbout()},
		{"account", locales.SettingsNavAccount()},
	} {
		a.GoSettings(page.id)
		for range 5 {
			tt.Frame()
		}
		item, ok := tt.AccessByRole(ui.RoleButton, page.name)
		if !ok || item.Offscreen || item.Bounds.H == 0 {
			t.Errorf("opening %q left its navigation button out of view: %+v", page.id, item.Bounds)
		}
	}
}

// Display names are editable. Keyboard selection of the second matching
// name must not silently assign the first theme to both appearances.
func TestSettingsThemePairingUsesThemeID(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	first, second := BuiltinThemeByID("default"), BuiltinThemeByID("album-glass")
	first.ID, second.ID = "first", "second"
	first.Name, second.Name = "Personal", "Personal"
	a.Store.Themes.Custom = []themes.Theme{*first, *second}
	a.Store.Themes.Active.LightThemeID = first.ID
	a.ensureSignals()
	tt := stillTester(a.themePairingRow, 860, 520)
	defer tt.Close()
	for range 4 {
		tt.Frame()
	}
	if err := tt.Click(locales.SettingsThemePairingDark()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := a.Store.Themes.Active; got.LightThemeID != first.ID || got.DarkThemeID != second.ID {
		t.Fatalf("paired same-named themes: light=%q dark=%q", got.LightThemeID, got.DarkThemeID)
	}
}

func TestSettingsNavigationTracksAvailableSections(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.GoSettings("connection")
	tt := stillTester(a.View, 1280, 940)
	defer tt.Close()
	check := func(available bool) {
		t.Helper()
		a.Sync()
		for range 4 {
			tt.Frame()
		}
		_, nav := tt.AccessByRole(ui.RoleButton, locales.FieldGroupNetwork())
		if nav != available || a.set.SecEls["network"].Valid() != available {
			t.Errorf("available=%v: network link=%v, section=%v", available, nav, a.set.SecEls["network"].Valid())
		}
		if _, ok := tt.AccessByRole(ui.RoleButton, locales.SettingsNavAppearance()); !ok {
			t.Error("local preferences disappeared with server controls")
		}
	}
	check(false)
	a.Store.Server.Read = time.Now()
	a.Store.Config.Values = map[string]any{}
	check(true)
	if err := tt.Click(locales.FieldGroupNetwork()); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		tt.Frame()
	}
	if sw, ok := tt.AccessByRole(ui.RoleSwitch, locales.FieldMediaCDNAutoLabel()); !ok || sw.Offscreen {
		t.Fatal("network navigation did not reach the CDN switch")
	}
}

// Switching the theme editor to the OS accent must only touch the active
// palette and must return to a concrete color when switched off again.
func TestSettingsThemeEditorSystemAccent(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Theme = "dark"
	a.GoSettings("appearance")
	tt := stillTester(a.View, 1280, 960)
	defer tt.Close()
	for range 5 {
		tt.Frame()
	}
	if err := tt.Click(locales.SettingsThemeCustomize()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	ed := a.themeEd
	if ed == nil || !ed.Open {
		t.Fatal("Customize did not open the editor")
	}
	label := locales.SettingsThemeFollowOSAccent()
	other := ed.Draft.Light.Accent
	for range 2 {
		sw, ok := tt.AccessByRole(ui.RoleSwitch, label)
		if !ok || sw.Offscreen {
			t.Fatalf("system accent switch missing or offscreen: %+v", sw.Bounds)
		}
		wantSystem := ed.ActiveColors().Accent != "system"
		tt.ClickAt(sw.Bounds.Center())
		tt.Frame()
		got := ed.ActiveColors().Accent
		if (got == "system") != wantSystem || got == "" || ed.Draft.Light.Accent != other {
			t.Fatalf("switch to system=%v changed the wrong palette: got %q, other %q", wantSystem, got, ed.Draft.Light.Accent)
		}
	}
}

// Long trips through Settings used to stop on the penultimate pixel, then
// move one more pixel after the text had appeared stationary for several frames.
func TestSettingsNavigationSettlesWithoutAPixelJump(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Store.Server.Read = time.Now()
	a.Store.Config.Values = map[string]any{}
	a.PageMotion = true
	a.GoSettings("quality")
	tt := ui.NewTester(a.View, 1280, 900)
	defer tt.Close()
	for _, scale := range []float32{1, 2} {
		tt.SetScale(scale)
		a.GoSettings("quality")
		tt.Advance(time.Second)
		st := a.scrollState("settings")
		pixel := func() int { return int(st.Y()*scale + .5) }
		start := pixel()
		if err := tt.Click(locales.SettingsNavAppearance()); err != nil {
			t.Fatal(err)
		}
		last, quiet := start, 0
		for frame := range 90 {
			tt.Frame()
			y := pixel()
			if y == last {
				quiet++
				continue
			}
			if y < last || last > start && quiet > 1 {
				t.Fatalf("%gx: frame %d moved from %d to %d after %d still frames", scale, frame, last, y, quiet)
			}
			last, quiet = y, 0
		}
		if last <= start || quiet < 5 || a.set.Page != "appearance" {
			t.Errorf("%gx: navigation did not settle at General (start=%d last=%d quiet=%d)", scale, start, last, quiet)
		}
	}
}

func TestSettingsThemeSelectorSettlesWithTheForm(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, act := newTestApp(remoteSettings())
	a.Act = applyingActions{fakeActions: act, app: a}
	a.PageMotion = true
	a.GoSettings("appearance")
	tt := ui.NewTester(a.View, 1280, 900)
	defer tt.Close()
	tt.SetScale(1)
	tt.Advance(time.Second)
	choice, ok := tt.Find(locales.SettingsThemeDark())
	if !ok {
		t.Fatal("dark appearance option missing")
	}
	if a.Settings.Theme != "system" {
		t.Fatalf("starting theme = %q, want system", a.Settings.Theme)
	}
	tt.ClickAt(choice.Center())
	// After the form closes, its selection pill must not creep a last
	// pixel at a time. Include the rounded ends outside the text bounds.
	tt.Advance(280 * time.Millisecond)
	if a.Settings.Theme != "dark" {
		t.Fatalf("selected theme = %q, want dark", a.Settings.Theme)
	}
	strip := ui.Rect{X: choice.X - 16, Y: choice.Y - 8, W: choice.W + 32, H: choice.H + 16}
	t.Run("settled-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		settled := cloneRGBAForTest(testImage(t, tt))
		tt.Advance(500 * time.Millisecond)
		if diff := regionDiffPixels(t, settled, testImage(t, tt), strip); diff > 0 {
			t.Errorf("%d pixels on the selected segment moved after the form had settled", diff)
		}
	})
}

// Both ways of opening the editor should offer cancellation in place.
// Choosing New twice used to silently overwrite the first draft.
func TestSettingsThemeEditorCanBeCancelledInPlace(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.GoSettings("appearance")
	tt := stillTester(a.View, 1280, 960)
	defer tt.Close()
	tt.Frame()
	for _, title := range []string{locales.SettingsThemeNew(), locales.SettingsThemeCustomize()} {
		btn, ok := tt.AccessByRole(ui.RoleButton, title)
		if !ok || btn.Offscreen {
			t.Fatalf("missing theme action %q", title)
		}
		tt.ClickAt(btn.Bounds.Center())
		tt.Frame()
		if a.themeEd == nil || !a.themeEd.Open {
			t.Fatalf("%q did not open the editor", title)
		}
		cancel, ok := tt.AccessByRole(ui.RoleButton, locales.ActionCancel())
		if !ok || cancel.Bounds != btn.Bounds {
			t.Fatalf("cancel must stay in place of %q: %v -> %v", title, btn.Bounds, cancel.Bounds)
		}
		tt.ClickAt(btn.Bounds.Center())
		tt.Frame()
		if a.themeEd.Open {
			t.Fatalf("%q did not cancel in place", title)
		}
	}
}

// Both system theme selectors stay under their parent at every width.
func TestSettingsThemePairingReflowsOnResize(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Theme = "system"
	a.GoSettings("appearance")
	tt := stillTester(a.View, 1280, 1100)
	defer tt.Close()
	for _, width := range []float32{860, 1280} {
		tt.Resize(width, 1100)
		tt.Frame()
		heading, ok := tt.Find(locales.SettingsThemeLabel())
		left, found := tt.AccessByRole(ui.RolePopUpButton, locales.SettingsThemePairingLight())
		right, seen := tt.AccessByRole(ui.RolePopUpButton, locales.SettingsThemePairingDark())
		light, dark := left.Bounds, right.Bounds
		if !ok || !found || !seen {
			t.Fatalf("missing pairing controls at %.0f: %v %v %v", width, heading, light, dark)
		}
		if light.Y < heading.Y+heading.H || dark.Y < light.Y+light.H || dark.X != light.X || dark.X+dark.W > width {
			t.Errorf("pairing layout at %.0f: title=%v light=%v dark=%v", width, heading, light, dark)
		}
	}
}

// Reconnecting inserts the remote groups above General. Keep its highlight
// visible when the index grows, but don't fight a manual scroll afterwards.
func TestSettingsNavigationOnReconnect(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.GoSettings("appearance")
	tt := stillTester(a.View, 820, 560)
	defer tt.Close()
	check := func() {
		t.Helper()
		for range 5 {
			tt.Frame()
		}
		item, ok := tt.AccessByRole(ui.RoleButton, locales.SettingsNavAppearance())
		if !ok || item.Offscreen || item.Bounds.H == 0 || a.set.Page != "appearance" {
			t.Errorf("lost General in the index: page %q, bounds %v", a.set.Page, item.Bounds)
		}
	}
	check()
	a.Store.Server.Read = time.Now()
	a.Store.Config.Values = map[string]any{}
	a.Sync()
	check()
	tt.Resize(820, 480)
	check()
	nav := a.scrolls["settings-nav"]
	nav.ScrollTo(0, 0)
	for range 5 {
		tt.Frame()
	}
	if nav.Y() != 0 {
		t.Errorf("manual navigation scroll returned to %.1f", nav.Y())
	}
}

// The note and the migration prompt expand together. A fractional last
// layout step used to move the verification card again after a still frame.
func TestSettingsFLACNotesSettleWithVerification(t *testing.T) {
	// The CJK font metrics put the final line on a pixel boundary.
	// SetLocale controls the process-wide locale used by the catalogs.
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Store.Server.Read = time.Now()
	download := map[string]any{"quality_priority": []any{"alac"}, "lossless_format": "alac", "check_integrity": true}
	a.Store.Config.Values = map[string]any{"download": download}
	a.PageMotion = true
	a.GoSettings("quality")
	tt := ui.NewTester(a.View, 1280, 1200)
	defer tt.Close()
	tt.SetScale(1)
	tt.SetLocale("zh-Hans")
	defer tt.SetLocale("")
	tt.Advance(time.Second)
	heading, ok := tt.Find(locales.FieldGroupIntegrity())
	if !ok || heading.Y <= 0 || heading.Y+230 > 1200 {
		t.Fatalf("verification card not visible: %v", heading)
	}
	area := ui.Rect{X: heading.X, Y: heading.Y + 90, W: heading.W, H: 130}
	download["lossless_format"] = "flac"
	a.set.FlacMigratePrompt = true
	a.Sync()
	last := cloneRGBAForTest(testImage(t, tt))
	moving, settled := false, false
	for frame := range 20 {
		tt.Advance(time.Second/60 - 16*time.Millisecond)
		cur := testImage(t, tt)
		if regionDiffPixels(t, last, cur, area) == 0 {
			settled = moving
		} else {
			if settled {
				t.Fatalf("verification card moved again at frame %d", frame)
			}
			moving = true
		}
		copy(last.Pix, cur.Pix)
	}
	if !settled {
		t.Fatal("verification card did not move and settle")
	}
}

// MyGo excludes partially collapsed children from the parent's dividers.
// The rule above an unfolding row should fade with the controls instead
// of appearing at full opacity only when the row has stopped moving.
func TestSettingsDependentDividerFadesWithRows(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Store.Server.Read = time.Now()
	download := map[string]any{"embed_cover": false}
	a.Store.Config.Values = map[string]any{"download": download}
	a.PageMotion = true
	a.GoSettings("lyrics_artwork")
	tt := ui.NewTester(a.View, 1280, 960)
	defer tt.Close()
	tt.SetScale(1)
	tt.Advance(time.Second)
	sw, ok := tt.AccessByRole(ui.RoleSwitch, locales.FieldEmbedCoverLabel())
	if !ok || sw.Offscreen {
		t.Fatal("embed switch not visible")
	}
	y := sw.Bounds.Center().Y
	strip := ui.Rect{X: sw.Bounds.X - 100, Y: y + settingsRowHeight/2 - 1, W: 64, H: 3}
	closed := cloneRGBAForTest(testImage(t, tt))
	download["embed_cover"] = true
	a.Sync()
	tt.Frame()
	tt.Advance(revealInDuration / 2)
	mid := cloneRGBAForTest(testImage(t, tt))
	tt.Advance(revealInDuration)
	open := cloneRGBAForTest(testImage(t, tt))
	if regionDiffPixels(t, closed, open, strip) == 0 {
		t.Fatal("no divider above expanded settings")
	}
	if regionDiffPixels(t, mid, open, strip) == 0 || regionDiffPixels(t, mid, closed, strip) == 0 {
		t.Fatal("divider did not fade in with the controls")
	}
	download["embed_cover"] = false
	a.Sync()
	tt.Frame()
	tt.Advance(revealOutDuration / 3)
	if cur := testImage(t, tt); regionDiffPixels(t, cur, closed, strip) == 0 || regionDiffPixels(t, cur, open, strip) == 0 {
		t.Fatal("divider did not fade out with the controls")
	}
}

func TestSettingsIndependentFieldsStackAtAllWidths(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Store.Server.Read = time.Now()
	a.Store.Config.Values = map[string]any{"download": map[string]any{"quality_priority": []any{"alac"}}}
	a.GoSettings("quality")
	tt := stillTester(a.View, 1280, 1360)
	defer tt.Close()
	for _, width := range []float32{1280, 860} {
		tt.Resize(width, 1360)
		for _, g := range []struct {
			section string
			role    ui.AccessRole
			labels  []string
		}{
			{"quality", ui.RolePopUpButton, []string{locales.FieldALACRateLabel(), locales.FieldALACDepthLabel(), locales.FieldLosslessFormatLabel()}},
			{"jobs", ui.RoleTextField, []string{locales.FieldMaxJobsLabel(), locales.FieldMaxParallelDownloadsLabel(), locales.FieldMaxParallelRequestsLabel()}},
			{"library_sync", ui.RoleTextField, []string{locales.FieldAppleSyncIntervalLabel(), locales.FieldAppleFullSyncLabel()}},
		} {
			a.GoSettings(g.section)
			for range 4 {
				tt.Frame()
			}
			var prev ui.Rect
			for i, name := range g.labels {
				n, ok := tt.AccessByRole(g.role, name)
				if !ok || n.Offscreen {
					t.Fatalf("%s unavailable at %.0f", name, width)
				}
				if i > 0 && (n.Bounds.Y < prev.Y+prev.H || n.Bounds.X != prev.X) {
					t.Errorf("%s at %.0f: expected aligned, separate rows, got %v and %v", name, width, prev, n.Bounds)
				}
				prev = n.Bounds
			}
		}
	}
}

func TestSettingsDependentFieldsPreserveValues(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Store.Server.Read = time.Now()
	download := map[string]any{"check_integrity": true, "alac_escape_repair": "end_only", "disabled_tags": []any{alacBrokenTagName}}
	syncSettings := map[string]any{"enabled": true, "interval_minutes": 45}
	a.Store.Config.Values = map[string]any{"download": download, "library_sync": syncSettings}
	a.GoSettings("quality")
	tt := stillTester(a.View, 1280, 1400)
	defer tt.Close()
	for _, on := range []bool{true, false, true} {
		download["check_integrity"] = on
		syncSettings["enabled"] = on
		a.Sync()
		for range 4 {
			tt.Frame()
		}
		marker, hasMarker := tt.AccessByRole(ui.RoleSwitch, locales.FieldALACBrokenLabel())
		_, hasRepair := tt.AccessByRole(ui.RolePopUpButton, locales.FieldALACEscapeRepairLabel())
		interval, hasInterval := tt.AccessByRole(ui.RoleTextField, locales.FieldLibrarySyncIntervalLabel())
		_, hasRefresh := tt.AccessByRole(ui.RoleTextField, locales.FieldAppleSyncIntervalLabel())
		if hasMarker != on || hasRepair != on || hasInterval != on || !hasRefresh || marker.Checked {
			t.Errorf("enabled=%t: marker=%t repair=%t interval=%t independent update=%t checked=%t", on, hasMarker, hasRepair, hasInterval, hasRefresh, marker.Checked)
		}
		if on && !hasTextSequence(tt, locales.FieldALACEscapeRepairLabel(), locales.FieldOptALACEscapeEndOnly()) {
			t.Error("repair option did not show the saved end-only mode")
		}
		if on && interval.Value != "45" {
			t.Errorf("sync interval = %q, want 45", interval.Value)
		}
	}
}

func TestSettingsWallpaperInputKeepsItsBoundsAndDraft(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.GoSettings("appearance")
	tt := stillTester(a.View, 1280, 1540)
	defer tt.Close()
	tt.Frame()
	if err := tt.Click(locales.SettingsThemeCustomize()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	ed := a.themeEd
	changeMode := func(title string) {
		t.Helper()
		r, ok := tt.Find(title)
		if !ok || r.Y < 0 {
			t.Fatalf("missing background option %s", title)
		}
		tt.ClickAt(r.Center())
		tt.Frame()
	}
	changeMode(locales.SettingsThemeBgImage())
	input := func() ui.Rect {
		t.Helper()
		n, ok := tt.AccessByRole(ui.RoleTextField, locales.SettingsThemeImageURLPlaceholder())
		if !ok || n.Offscreen {
			t.Fatal("missing background URL field")
		}
		return n.Bounds
	}
	for _, width := range []float32{1280, 860} {
		tt.Resize(width, 1640)
		tt.Frame()
		before := input()
		tt.ClickAt(before.Center())
		tt.Type("art")
		tt.Frame()
		if after := input(); before != after {
			t.Errorf("typing changed the image input at %.0f: %v -> %v", width, before, after)
		}
		changeMode(locales.SettingsThemeBgAlbum())
		if tt.HasText(locales.SettingsThemeImageSource()) || !tt.HasText(locales.SettingsThemeBlur()) {
			t.Fatal("album mode should only retain the wallpaper controls")
		}
		changeMode(locales.SettingsThemeBgNone())
		if tt.HasText(locales.SettingsThemeBlur()) {
			t.Fatal("no wallpaper should hide the sliders")
		}
		changeMode(locales.SettingsThemeBgImage())
		if input() != before || ed.BgURLSig.Peek() != "art" {
			t.Error("switching background mode changed the image source or geometry")
		}
		if err := tt.Click(locales.SettingsThemeClearImage()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
}

func TestSettingsUpdatesAtScrollEnd(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, act := newTestApp(remoteSettings())
	a.Store.Server.Read = time.Now()
	a.Settings.AutoCheckUpdates = true
	a.PageMotion = true
	a.GoSettings("updates")
	tt := ui.NewTester(a.View, 1280, 1020)
	defer tt.Close()
	tt.SetScale(1)
	tt.Advance(time.Second)
	toggle := func() {
		t.Helper()
		if err := tt.Click(locales.UpdatesAutoCheckTitle()); err != nil {
			t.Fatal(err)
		}
		if act.applied == nil || act.applied.AutoCheckUpdates == a.Settings.AutoCheckUpdates {
			t.Fatal("automatic update check did not toggle")
		}
		a.Settings = *act.applied
		a.Sync()
		tt.Frame()
	}
	// Closing at the scroll limit moves the switch down. The row below
	// it should remain on exactly the same pixels.
	label, ok := tt.Find(locales.UpdatesPrereleasesTitle())
	if !ok || label.Y > 1020 || label.Y < 0 {
		t.Fatalf("prereleases not in view: %v", label)
	}
	region := image.Rect(int(label.X)-2, int(label.Y)-2, int(label.X+label.W)+2, int(label.Y+label.H)+2)
	before := captureForPixelCheck(t, tt, region)
	toggle()
	var closing [19]*image.RGBA
	for i := range closing {
		tt.Advance(time.Second / 60)
		if got, ok := tt.Find(locales.UpdatesPrereleasesTitle()); !ok || got != label {
			t.Fatalf("closing frame %d: prerelease label moved from %v to %v", i, label, got)
		}
		closing[i] = captureForPixelCheck(t, tt, region)
	}
	t.Run("closing-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		for i, img := range closing {
			if n := regionDiffPixels(t, before, img, label); n != 0 {
				t.Fatalf("closing frame %d: prerelease label changed by %d pixels", i, n)
			}
		}
	})
	// Reopening should push that row down without pulling it back up.
	toggle()
	last := label.Y
	for i := range 19 {
		tt.Advance(time.Second / 60)
		next, found := tt.Find(locales.UpdatesPrereleasesTitle())
		if !found || next.Y < last {
			t.Fatalf("reopening frame %d: prerelease label reversed from %v to %v", i, last, next.Y)
		}
		last = next.Y
	}
	if last == label.Y {
		t.Fatal("download option did not expand below the switch")
	}
}

// Opening the status board should not build every editor below the fold.
// A click in the index before the editors have been laid out must still
// glide to the selection, and going back must not tear down any editors.
func TestSettingsBuildsBelowTheFoldAcrossFrames(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Store.Server.Read = time.Now()
	a.Store.Config.Values = map[string]any{}
	a.PageMotion = true
	a.GoSettings("")
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	f := &a.set
	if !f.SecEls[""].Valid() || f.SecEls["about"].Valid() {
		t.Fatalf("first frame has %d sections, want the status board without the last section", len(f.SecEls))
	}
	first := f.SecEls[""]
	if err := tt.Click(locales.SettingsNavAppearance()); err != nil {
		t.Fatal(err)
	}
	st := a.scrollState("settings")
	var last float32
	for frame := range 55 {
		tt.Frame()
		if frame == 2 && (st.Y() == 0 || f.SecEls["about"].Valid()) {
			t.Fatalf("early click waited for all the editors: y %g, %d sections", st.Y(), len(f.SecEls))
		}
		if st.Y() < last-.5 {
			t.Fatalf("reversed from %g to %g while adding sections", last, st.Y())
		}
		last = st.Y()
	}
	want := min(f.Tops["appearance"], st.MaxY())
	if f.Page != "appearance" || want <= 0 || math.Abs(float64(st.Y()-want)) > .5 || !f.SecEls["about"].Valid() {
		t.Fatalf("early navigation: page %q, y %g, want %g, sections %d", f.Page, st.Y(), want, len(f.SecEls))
	}
	appearance := f.SecEls["appearance"]
	a.GoSettings("")
	tt.Advance(time.Second)
	if st.Y() != 0 || f.SecEls[""] != first || f.SecEls["appearance"] != appearance {
		t.Errorf("returning to Status changed the mounted editors or retained offset %g", st.Y())
	}
}

// A real wheel event stops MyGo's scroll animation. Newly measured
// sections must not grab the pane back from the user.
func TestSettingsWheelTakesOverEarlyNavigation(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Store.Server.Read = time.Now()
	a.Store.Config.Values = map[string]any{}
	a.PageMotion = true
	a.GoSettings("")
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	if err := tt.Click(locales.SettingsNavAppearance()); err != nil {
		t.Fatal(err)
	}
	st := a.scrollState("settings")
	for range 4 {
		tt.Frame()
	}
	if !st.Scrolling() || st.Y() <= 0 {
		t.Fatal("click never started a glide")
	}
	before := st.Y()
	tt.Wheel(ui.Point{X: 950, Y: 405}, 0, -48, true, 0)
	tt.Frame()
	after := st.Y()
	tt.Advance(time.Second)
	if st.Y() != after || st.Scrolling() || after >= before {
		t.Errorf("wheel failed to take over: %g -> %g -> %g", before, after, st.Y())
	}
}

// A taller screen used to schedule the whole form on the first frame,
// even though Status and the first few settings filled the pane. Compare
// the visible first layout with the one after all editors are ready.
func TestSettingsInitialViewportAtLargeSizes(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, h := range []int{900, 1080, 1440, 2160, 3000, 3600} {
		a, _ := newTestApp(remoteSettings())
		a.Store.Server.Read = time.Now()
		a.PageMotion, a.BrowserConsole = true, true
		a.GoSettings("")
		// Short loading and error rows can fit many more sections.
		switch h {
		case 3000:
			a.Store.Config.Values = nil
		case 3600:
			a.Store.Config.Values = nil
			a.Store.Config.Err = "unavailable"
		default:
			a.Store.Config.Values = map[string]any{}
		}
		tt := ui.NewTester(a.View, 2560, float32(h))
		initial := map[string]ui.Rect{}
		for k, el := range a.set.SecEls {
			initial[k] = el.LayoutBounds()
		}
		if w := tt.OwnedWrites(); len(w) > 0 {
			t.Errorf("height %d ownership: %v", h, w)
		}
		if _, ok := initial["hooks"]; ok && h <= 2160 {
			t.Errorf("height %d built the end of the form before first paint", h)
		}
		tt.Advance(time.Second)
		if _, ok := a.set.SecEls["hooks"]; !ok {
			t.Errorf("height %d never finished mounting the form", h)
		}
		for k, el := range a.set.SecEls {
			b := el.LayoutBounds()
			if b.Y >= float32(h) {
				continue
			}
			got, ok := initial[k]
			if !ok || got.Y != b.Y || min(got.Y+got.H, float32(h)) != min(b.Y+b.H, float32(h)) {
				t.Errorf("height %d, in view %q: initial %+v, settled %+v", h, k, got, b)
			}
		}
		tt.Close()
	}
}

// Depending on the width, the status cards occupy three, four or five
// rows. Seeing the next heading at the fold does not require the inputs
// below it, even if they would fit without the window's title bar.
func TestSettingsFirstFrameStopsAtHeading(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, size := range [][2]float32{{1100, 916}, {1280, 800}, {1500, 658}} {
		a, _ := newTestApp(remoteSettings())
		a.Store.Server.Read = time.Now()
		a.Store.Config.Values = map[string]any{}
		a.PageMotion, a.BrowserConsole = true, true
		a.GoSettings("")
		tt := ui.NewTester(a.View, size[0], size[1])
		heading := a.set.SecEls["account"].LayoutBounds()
		if heading.Y+settingsHeadingHeight+settingsBodyGap >= size[1] && a.set.SecEls["library_sync"].Valid() {
			t.Errorf("at %v the account body below the viewport was built with its heading %v", size, heading)
		}
		tt.Close()
	}
}
