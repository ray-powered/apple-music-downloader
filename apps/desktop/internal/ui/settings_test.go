package ui

import (
	"image"
	"net/http"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"gopkg.in/yaml.v3"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/shell"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/api"
	"amdl/internal/client"
)

func TestSettingsFieldsCoverRuntimeConfig(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	type schema struct {
		Properties map[string]schema `yaml:"properties"`
	}
	var doc struct {
		Components struct {
			Schemas map[string]schema `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(api.OpenAPI, &doc); err != nil {
		t.Fatal(err)
	}
	api := map[string]bool{}
	for section, body := range doc.Components.Schemas["RuntimeConfig"].Properties {
		for name := range body.Properties {
			api[section+"."+name] = true
		}
	}
	if len(api) < 30 {
		t.Fatalf("RuntimeConfig has only %d keys; the schema walk is broken", len(api))
	}
	sections := map[string]bool{}
	for _, group := range settingsNav {
		for _, p := range group.pages {
			sections[p.id] = true
		}
	}
	shown := map[string]bool{}
	for _, f := range configFields {
		if !api[f.key] {
			t.Errorf("Settings edits %s, which GET /api/v1/config does not return", f.key)
		}
		if !sections[f.section] {
			t.Errorf("%s is in section %q, which the navigation does not list", f.key, f.section)
		}
		shown[f.key] = true
	}
	// Former settings managed by processing rules keep a legacy read key.
	shown["download.artist_separator"] = true
	// Managed via the 4-option ALAC frame repair mode dropdown in integritySettings.
	shown["download.alac_repair_remote_enabled"] = true
	// Internal/developer tuning keys remain configurable in
	// config.yaml / CLI / API but are intentionally hidden from the UI.
	for _, hidden := range []string{
		"wrapper.timeout_seconds",
		"catalog.token_cache_ttl_hours",
		"download.alac_repair_remote_timeout_seconds",
		"download.flac_compression_level",
		"download.progress_event_interval_ms",
		"logging.access_log",
		"logging.console",
		"logging.buffer_size",
		"simulate.enabled",
		"simulate.min_speed_kbps",
		"simulate.max_speed_kbps",
	} {
		shown[hidden] = true
	}
	for key := range api {
		if !shown[key] {
			t.Errorf("Settings has no field for the runtime key %s", key)
		}
	}
}

// filesApp is Settings' Storage & files section over a saved configuration.
func filesApp(t *testing.T) (*App, *ui.Tester) {
	t.Helper()
	a, _ := newTestApp(remoteSettings())
	a.GoSettings("files")
	a.Store.Server.Read = time.Now()
	a.Store.Config.Values = map[string]any{"download": map[string]any{
		"downloads_dir": "/music", "temp_dir": "/scratch",
		"library_path_format": "library/{AlbumName}/{SongNumber}", "playlist_path_format": "playlists/{PlaylistName}",
		"station_path_format": "stations/{StationName}",
	}}
	tt := ui.NewTester(a.View, 1280, 1600) // tall enough to show every field
	tt.Frame()
	return a, tt
}

// clickFieldOf clicks the wide input under the field's last line of text,
// its label or its help: the input's own label repeats the field's, which
// comes first.
func clickFieldOf(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	r, ok := tt.Find(text)
	if !ok {
		t.Fatalf("no field says %q: %q", text, tt.Texts())
	}
	dy := float32(10 + 16)
	if text == "Downloads folder" || text == "Temporary folder" {
		// folderState reserves a fixed 18px line (+ 3px gap) below the title
		// before /system arrives so the layout does not jump (U-02).
		dy += 3 + 18
	}
	tt.ClickAt(ui.Point{X: r.X + 40, Y: r.Y + r.H + dy})
}

func TestFolderAndNameChangesAskFirst(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt := filesApp(t)
	clickFieldOf(t, tt, "Downloads folder")
	tt.Type("/new")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !tt.HasText("Change the downloads folder?") || !tt.HasText("/new") {
		t.Fatalf("a new downloads folder applied without asking: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if tt.HasText("Change the downloads folder?") || !tt.HasText("Apply…") {
		t.Fatalf("after Escape the draft should wait with Apply…: %q", tt.Texts())
	}
	if err := tt.Click("Apply…"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText("Change the downloads folder?") || !tt.HasText("Apply…") {
		t.Fatalf("after Cancel the draft should wait with Apply…: %q", tt.Texts())
	}
	if err := tt.Click("Revert"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText("Apply…") || a.set.edit.text["download.downloads_dir"] != "" {
		t.Errorf("Revert kept the draft: %q", tt.Texts())
	}

	// A fresh window, so the click lands where Find places the field.
	_, tt = filesApp(t)
	clickFieldOf(t, tt, "{SongNumber} is the position in the playlist.")
	tt.Type(" ({ReleaseYear})")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !tt.HasText("Change how files are named?") {
		t.Errorf("a new playlist template applied without asking: %q", tt.Texts())
	}
}

// A change the backend refused stays in its field with the reason under it,
// so the reason is about the text it shows; Revert or an edit drops both.
func TestRefusedChangeStaysInItsField(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	const key, refused, why = "download.library_path_format", "library/{AlbumName}/{TrackNumber}", "file name needs {SongNumber}"
	refuse := func(a *App, tt *ui.Tester) {
		a.Store.Config.Failed = map[string]string{key: why}
		a.Store.Config.Refused = map[string]any{key: refused}
		a.Sync()
		tt.Frame()
	}
	a, tt := filesApp(t)
	refuse(a, tt)
	if !tt.HasText(why) || !tt.HasText("Revert") {
		t.Fatalf("the refused change should show its reason and Revert: %q", tt.Texts())
	}
	if tt.HasText("Apply…") {
		t.Errorf("the refused change offers Apply…, which the backend refuses again: %q", tt.Texts())
	}
	if err := tt.Click("Revert"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := a.Store.Config.Refused[key]; ok || tt.HasText(why) || tt.HasText("Revert") {
		t.Errorf("Revert should go back to the saved value without the reason: %q", tt.Texts())
	}

	a, tt = filesApp(t)
	refuse(a, tt)
	clickFieldOf(t, tt, "{SongNumber} counts across discs; {TrackNumber} restarts at 1 per disc.")
	tt.Key(0, ui.KeyEnd)
	tt.Type("x")
	tt.Frame()
	if tt.HasText(why) || a.set.edit.text[key] != refused+"x" {
		t.Errorf("an edit should start from the refused change and drop its reason: draft %q, %q", a.set.edit.text[key], tt.Texts())
	}
}

func TestTemporaryFolderAppliesWithoutAsking(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoApp(t)
	a.GoSettings("files")
	tt := stillTester(a.View, 1280, 1600)
	defer tt.Close()
	run(func() bool { return a.Store.Config.Values != nil })
	settleTester(tt)
	const key = "download.temp_dir"
	if a.Store.Config.Value(key) == "/amdl" {
		t.Fatal("temporary folder already set to /amdl")
	}
	clickFieldOf(t, tt, "Temporary folder")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("/amdl")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if tt.HasText("Change the downloads folder?") || tt.HasText("Apply…") {
		t.Errorf("the temporary folder asked first: %q", tt.Texts())
	}
	if got := a.Store.Config.Value(key); got != "/amdl" || !a.Store.Config.Saving[key] {
		t.Fatalf("Enter did not submit temporary folder: value=%v saving=%v", got, a.Store.Config.Saving[key])
	}
	run(func() bool { return !a.Store.Config.Saving[key] })
	if got := a.Store.Config.Value(key); got != "/amdl" {
		t.Fatalf("temporary folder after save = %v, want /amdl", got)
	}
}

func TestAccountSectionOffersTheLoginOnlyWhereItWorks(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.GoSettings("account")
	sv := &a.Store.Server
	sv.Read = time.Now()
	sv.Wrapper = &client.WrapperStatus{Ready: true, Regions: []string{}, LoginSupported: true}
	tt := ui.NewTester(a.View, 1280, 800)
	if !tt.HasText("Log in with the Apple ID that has the Apple Music subscription") || !tt.HasText("Native") {
		t.Errorf("native engine with no account: %q", tt.Texts())
	}
	a.Store.Login.Err, a.Store.Login.Code = "wrong", "authentication_failed"
	a.Sync()
	tt.Frame()
	if !tt.HasText("Apple did not accept the Apple ID, the password or the code.") {
		t.Errorf("a refused login: %q", tt.Texts())
	}
}

// The storefront applies only while no account is known, so the Account
// section shows it only then: not before the accounts are read, nor once one
// is signed in.
func TestStorefrontShowsOnlyWithoutAnAccount(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.GoSettings("account")
	sv := &a.Store.Server
	sv.Read = time.Now()
	a.Store.Config.Values = map[string]any{"catalog": map[string]any{"default_storefront": "cn", "language": "en-US"}}
	tt := ui.NewTester(a.View, 1280, 800)
	if tt.HasText("Storefront") {
		t.Fatalf("before the accounts are read: %q", tt.Texts())
	}
	sv.Wrapper, sv.Accounts = &client.WrapperStatus{Ready: true, LoginSupported: true}, []client.Account{}
	a.Sync()
	tt.Frame()
	if !tt.HasText("Storefront") || !tt.HasText("Catalog language") {
		t.Fatalf("no account: %q", tt.Texts())
	}
	sv.Wrapper.LoggedIn = true
	sv.Accounts = []client.Account{{ID: "a", Name: "a@b.c", Region: "cn", Default: true, Enabled: true, State: client.AccountActive}}
	a.Sync()
	tt.Frame()
	if tt.HasText("Storefront") || !tt.HasText("Catalog language") {
		t.Fatalf("an account is signed in: %q", tt.Texts())
	}
}

func TestCatalogLanguageDefaultShowsFollowStorefront(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.GoSettings("account")
	sv := &a.Store.Server
	sv.Read = time.Now()
	sv.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: true}
	sv.Accounts = []client.Account{{ID: "a", Name: "a@b.c", Region: "cn", Default: true, Enabled: true, State: client.AccountActive}}
	a.Store.Config.Values = map[string]any{"catalog": map[string]any{"default_storefront": "cn", "language": ""}}
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()
	if got := comboPart(t, tt, ui.RoleComboBox, locales.FieldCatalogLangLabel()); got.Value != locales.FieldCatalogLangFollowStorefront() {
		t.Fatalf("empty catalog language shows %q", got.Value)
	}
	a.Store.Config.Values = map[string]any{"catalog": map[string]any{"default_storefront": "cn", "language": "ko-KR"}}
	a.Sync()
	tt.Frame()
	if got := comboPart(t, tt, ui.RoleComboBox, locales.FieldCatalogLangLabel()); got.Value != "ko-KR" {
		t.Fatalf("custom catalog.language should display the tag, got %q", got.Value)
	}
	a.Store.Config.Values = map[string]any{"catalog": map[string]any{"default_storefront": "cn", "language": ""}}
	a.Sync()
	tt.Frame()
	if got := comboPart(t, tt, ui.RoleComboBox, locales.FieldCatalogLangLabel()); got.Value != locales.FieldCatalogLangFollowStorefront() {
		t.Fatalf("cleared catalog language shows %q", got.Value)
	}
}

func TestSettingsOpenAtASectionAndScrollFreelyFromThere(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	// Nothing set up yet: Settings opens at Connection, below the
	// backend's message.
	a, _ := newTestApp(mode.Settings{})
	a.Go(ScreenSettings)
	tt := ui.NewTester(a.View, 1280, 600)
	for range 5 {
		tt.Frame()
	}
	st := a.scrolls["settings"]
	if st == nil || st.Y() == 0 || a.set.page != "connection" {
		t.Fatalf("Settings opened at %+v marking %q, want Connection at the top", st, a.set.page)
	}
	// Scrolled back up, the page stays where the user put it.
	st.ScrollTo(0, 0)
	for range 5 {
		tt.Frame()
	}
	if st.Y() != 0 || a.set.pin != "" {
		t.Errorf("the page went back to %v (pin %q) after the user scrolled", st.Y(), a.set.pin)
	}
}

// A build without a commit, as a development one, shows its version alone,
// with no dot left hanging after it.
func TestVersionLeavesOutWhatIsNotKnown(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, c := range []struct{ version, commit, want string }{
		{"dev", "", "dev"},
		{"2.0.0", "4ee45a99f1c2", "2.0.0 · 4ee45a9"},
		{"", "4ee45a99f1c2", "4ee45a9"},
	} {
		if got := versionText(c.version, c.commit); got != c.want {
			t.Errorf("version %q, commit %q: %q, want %q", c.version, c.commit, got, c.want)
		}
	}
}

// A remote backend's keys saved for a restart are offered a restart in a bar
// over the bottom of Settings, the same in every section; the backend the
// app runs restarts by itself, so it offers none.
func TestPendingRestartOffersARestart(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.GoSettings("jobs")
	a.Store.Server.Read = time.Now()
	a.Store.Config.Values = map[string]any{"download": map[string]any{"max_running_jobs": 5.0}}
	fieldY := func(tt *ui.Tester) float32 {
		tt.Frame()
		r, ok := tt.Find("Active jobs")
		if !ok {
			t.Fatalf("no Active jobs field in %q", tt.Texts())
		}
		return r.Y
	}
	before := fieldY(ui.NewTester(a.View, 1280, 1600))
	a.Store.Config.PendingRestart = []string{"download.max_running_jobs", "catalog.language"}
	tt := ui.NewTester(a.View, 1280, 1600)
	if !tt.HasText("Restart to apply Active jobs, Catalog language") {
		t.Fatalf("no restart offer: %q", tt.Texts())
	}
	// The bar floats over the sections: the fields stay where they were.
	if after := fieldY(tt); after != before {
		t.Errorf("Active jobs moved from y %v to %v when the restart bar came", before, after)
	}
	a.Store.Config.Restarting = true
	tt = ui.NewTester(a.View, 1280, 1600)
	if !tt.HasText("Restarting…") {
		t.Fatalf("a restart under way should say so: %q", tt.Texts())
	}
	a.Store.Config.Restarting = false
	a.Store.AutoRestart = true
	tt = ui.NewTester(a.View, 1280, 1600)
	if tt.HasText("Restart to apply Active jobs, Catalog language") {
		t.Fatal("the app's own backend restarts by itself; no offer")
	}
	if got := pendingLabels([]string{"catalog.language", "nope.key"}); len(got) != 2 || got[0] != "Catalog language" || got[1] != "nope.key" {
		t.Fatalf("pendingLabels = %q", got)
	}
}

func TestALACEscapeRepairHelpFollowsSelectedOption(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.GoSettings("quality")
	a.Store.Server.Read = time.Now()
	a.Store.Config.Values = map[string]any{"download": map[string]any{
		"quality_priority":   []any{"alac"},
		"check_integrity":    true,
		"alac_escape_repair": "none",
	}}
	tt := ui.NewTester(a.View, 1280, 1400)
	tt.Frame()
	if !tt.HasText("Keeps raw decrypted packets; damaged frames may click.") {
		t.Fatalf("none mode missing expected help: %q", tt.Texts())
	}
	if tt.HasText("VAR(16)/AR24") {
		t.Fatalf("none mode should not show conceal copy: %q", tt.Texts())
	}

	a.Store.Config.Values["download"].(map[string]any)["alac_escape_repair"] = "end_only"
	a.Sync()
	tt.Frame()
	if !tt.HasText("Patches missing packet terminators while keeping original samples.") {
		t.Fatalf("end_only mode missing expected help: %q", tt.Texts())
	}

	a.Store.Config.Values["download"].(map[string]any)["alac_escape_repair"] = "conceal"
	a.Sync()
	tt.Frame()
	if !tt.HasText("Smooths damaged frame tail samples to remove clicks.") {
		t.Fatalf("conceal mode missing expected help: %q", tt.Texts())
	}
}

func TestReplayGainHelpFollowsSelectedOption(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.GoSettings("quality")
	a.Store.Server.Read = time.Now()
	a.Store.Config.Values = map[string]any{"download": map[string]any{
		"quality_priority": []any{"alac"},
		"replaygain":       "off",
	}}
	tt := ui.NewTester(a.View, 1280, 1400)
	tt.Frame()
	if !tt.HasText("Stereo downloads keep container loudness without ReplayGain tags.") {
		t.Fatalf("off mode missing expected help: %q", tt.Texts())
	}

	a.Store.Config.Values["download"].(map[string]any)["replaygain"] = "track"
	a.Sync()
	tt.Frame()
	if !tt.HasText("Writes per-track gain for stereo downloads (skips Atmos).") {
		t.Fatalf("track mode missing expected help: %q", tt.Texts())
	}

	a.Store.Config.Values["download"].(map[string]any)["replaygain"] = "album"
	a.Sync()
	tt.Frame()
	if !tt.HasText("Writes album and track gain for stereo albums (skips Atmos).") {
		t.Fatalf("album mode missing expected help: %q", tt.Texts())
	}
}

func TestFolderDescriptionAppearsBetweenTitleAndInput(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt := filesApp(t)
	a.Store.Server.System = &client.SystemInfo{
		Storage: []client.Storage{
			{Name: "downloads_dir", Path: "/music", FreeBytes: 100 << 30, TotalBytes: 500 << 30, VolumeID: "mnt:1"},
			{Name: "temp_dir", Path: "/music/tmp", FreeBytes: 100 << 30, TotalBytes: 500 << 30, VolumeID: "mnt:1"},
		},
		StorageRelation: &client.StorageRelation{
			SameVolume: func(v bool) *bool { return &v }(true),
		},
	}
	a.Sync()
	tt.Frame()
	texts := tt.Texts()
	titleIdx, helpIdx, inputIdx := -1, -1, -1
	for i, txt := range texts {
		switch txt {
		case "Temporary folder":
			if titleIdx == -1 {
				titleIdx = i
			} else if inputIdx == -1 {
				inputIdx = i
			}
		case "Same volume as Downloads":
			helpIdx = i
		}
	}
	if !(titleIdx >= 0 && helpIdx > titleIdx && inputIdx > helpIdx) {
		t.Fatalf("want title (%d) < help (%d) < input (%d) in %q", titleIdx, helpIdx, inputIdx, texts)
	}
}

func TestStorageCrossVolumeAdviceAndConfirm(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	b := func(v bool) *bool { return &v }

	t.Run("same volume shows quiet badge and no advice card", func(t *testing.T) {
		a, tt := filesApp(t)
		a.Store.Server.System = &client.SystemInfo{
			Storage: []client.Storage{
				{Name: "downloads_dir", Path: "/music", FreeBytes: 500 << 30, TotalBytes: 1000 << 30, VolumeID: "mnt:1"},
				{Name: "temp_dir", Path: "/music/tmp", FreeBytes: 500 << 30, TotalBytes: 1000 << 30, VolumeID: "mnt:1"},
			},
			StorageRelation: &client.StorageRelation{
				SameVolume:     b(true),
				Recommendation: "same_volume",
			},
		}
		a.Sync()
		tt.Frame()
		if !tt.HasText("Same volume as Downloads") {
			t.Fatalf("missing same-volume badge in %q", tt.Texts())
		}
		if tt.HasText("Use same-volume folder…") || tt.HasText("Test disk speed") {
			t.Fatalf("unexpected cross-volume actions on same volume: %q", tt.Texts())
		}
	})

	t.Run("cross volume untested shows actions and opens confirmation dialog", func(t *testing.T) {
		a, tt := filesApp(t)
		a.Store.Server.System = &client.SystemInfo{
			Storage: []client.Storage{
				{Name: "downloads_dir", Path: "/mnt/d/music", FreeBytes: 500 << 30, TotalBytes: 1000 << 30, VolumeID: "mnt:2"},
				{Name: "temp_dir", Path: "/tmp/amdl", FreeBytes: 10 << 30, TotalBytes: 16 << 30, VolumeID: "mnt:1"},
			},
			StorageRelation: &client.StorageRelation{
				SameVolume:       b(false),
				SamePhysicalDisk: b(false),
				Recommendation:   "cross_volume_untested",
				SuggestedTempDir: "/mnt/d/amdl-tmp",
			},
		}
		a.Sync()
		tt.Frame()
		if !tt.HasText("Downloads and temporary folders are on different volumes") || !tt.HasText("Test disk speed") {
			t.Fatalf("missing untested cross-volume card in %q", tt.Texts())
		}
		if err := tt.Click("Use same-volume folder…"); err != nil {
			t.Fatalf("click move action: %v", err)
		}
		if !tt.HasText("Move temporary folder to Downloads volume?") || !tt.HasText("/mnt/d/amdl-tmp") {
			t.Fatalf("confirmation dialog missing target path: %q", tt.Texts())
		}
	})

	t.Run("keep fast temp shows probed metrics and hides move button", func(t *testing.T) {
		a, tt := filesApp(t)
		a.Store.Server.System = &client.SystemInfo{
			Storage: []client.Storage{
				{Name: "downloads_dir", Path: "/mnt/hdd/music", FreeBytes: 500 << 30, TotalBytes: 1000 << 30, VolumeID: "mnt:2", IsNetwork: b(false)},
				{Name: "temp_dir", Path: "/tmp/amdl", FreeBytes: 10 << 30, TotalBytes: 16 << 30, VolumeID: "mnt:1", IsNetwork: b(false)},
			},
			StorageRelation: &client.StorageRelation{
				SameVolume:       b(false),
				SamePhysicalDisk: b(false),
				Recommendation:   "keep_fast_temp",
				ProbeCached:      true,
				CachedProbe: &client.StorageProbeResult{
					Recommendation: "keep_fast_temp",
					Downloads:      client.StorageDirProbe{Path: "/mnt/hdd/music", WriteMBps: 95.5, ReadMBps: 112.0},
					Temp:           client.StorageDirProbe{Path: "/tmp/amdl", WriteMBps: 1480.0, ReadMBps: 2300.0},
				},
			},
		}
		a.Sync()
		tt.Frame()
		if !tt.HasText("Cross-volume: temporary folder is much faster") || !tt.HasText("Re-test speed") {
			t.Fatalf("missing keep_fast_temp card in %q", tt.Texts())
		}
		if tt.HasText("Use same-volume folder…") {
			t.Fatalf("keep_fast_temp should not offer move button: %q", tt.Texts())
		}
	})
}

func colorAt(img *image.RGBA, x, y int) style.Color {
	c := img.RGBAAt(x, y)
	return style.Color{R: c.R, G: c.G, B: c.B, A: c.A}
}

func maxBoxContrast(img *image.RGBA, r ui.Rect, bg style.Color) float64 {
	b := img.Bounds()
	x0 := max(b.Min.X, int(r.X)+2)
	y0 := max(b.Min.Y, int(r.Y)+2)
	x1 := min(b.Max.X, int(r.X+r.W)-2)
	y1 := min(b.Max.Y, int(r.Y+r.H)-2)
	best := 1.0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if c := Contrast(colorAt(img, x, y), bg); c > best {
				best = c
			}
		}
	}
	return best
}

func colorDist(a, b style.Color) int {
	abs := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	return abs(int(a.R)-int(b.R)) + abs(int(a.G)-int(b.G)) + abs(int(a.B)-int(b.B))
}

func TestSetFieldSelectedKeepsReadableAccentSoftLook(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, tc := range []struct {
		name  string
		theme string
		dark  bool
		k     *Tokens
	}{
		{name: "dark", theme: "dark", dark: true, k: &DarkTokens},
		{name: "light", theme: "light", dark: false, k: &LightTokens},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newTestApp(remoteSettings())
			a.Theme = tc.theme
			a.GoSettings("lyrics_artwork")
			a.Store.Server.Read = time.Now()
			a.Store.Config.Values = map[string]any{"download": map[string]any{
				"motion_cover_files": []any{"square"},
			}}
			tt := ui.NewTester(a.View, 1280, 1400)
			tt.SetScale(1)
			tt.SetDark(tc.dark)
			tt.Frame()

			if !tt.Checked("1:1 Square") || tt.Checked("3:4 Tall") {
				t.Fatalf("expected 1:1 Square checked and 3:4 Tall unchecked (1:1 Square=%v 3:4 Tall=%v)", tt.Checked("1:1 Square"), tt.Checked("3:4 Tall"))
			}
			r, ok := tt.Find("1:1 Square")
			if !ok {
				t.Fatalf("missing 1:1 Square button in %q", tt.Texts())
			}
			img := testImage(t, tt)
			// Sample inner background padding inside the button (away from the 1px border and centered label).
			bg := colorAt(img, int(r.X)+4, int(r.Y)+4)
			if colorDist(bg, tc.k.Accent) < 40 {
				t.Fatalf("%s: selected 1:1 Square button painted with solid Accent (%v), hiding Accent text", tc.name, bg)
			}
			if got := maxBoxContrast(img, r, bg); got < 2.5 {
				t.Fatalf("%s: selected 1:1 Square label unreadable against interior fill %v (max contrast %.2f)", tc.name, bg, got)
			}
		})
	}
}

func TestSelectPopupFocusedCheckedOptionKeepsReadableContrast(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, tc := range []struct {
		name  string
		theme string
		dark  bool
		k     *Tokens
	}{
		{name: "dark", theme: "dark", dark: true, k: &DarkTokens},
		{name: "light", theme: "light", dark: false, k: &LightTokens},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newTestApp(remoteSettings())
			a.Theme = tc.theme
			a.GoSettings("lyrics_artwork")
			a.Store.Server.Read = time.Now()
			a.Store.Config.Values = map[string]any{"download": map[string]any{
				"embed_lyrics":  true,
				"lyrics_files":  []any{"lrc"},
				"lyrics_timing": "line",
				"lyrics_extras": []any{"pronunciation"},
			}}
			tt := ui.NewTester(a.View, 1280, 1400)
			tt.SetScale(1)
			tt.SetDark(tc.dark)
			tt.Frame()

			if err := tt.Click("Line by line"); err != nil {
				t.Fatalf("open lyrics_timing select: %v", err)
			}
			tt.Frame()
			// Top-layer Find returns the focused+checked option in the open popup.
			r, ok := tt.Find("Line by line")
			if !ok {
				t.Fatalf("missing popup option in %q", tt.Texts())
			}
			img := testImage(t, tt)
			bg := colorAt(img, int(r.X)+3, int(r.Y)+3)
			if colorDist(bg, tc.k.Accent) > 30 {
				t.Fatalf("%s: focused+checked select option background is %v, want Accent %v (style.Checked overrode style.Focused)", tc.name, bg, tc.k.Accent)
			}
			if got := maxBoxContrast(img, r, bg); got < 3.0 {
				t.Fatalf("%s: focused+checked select option label unreadable against %v (max contrast %.2f)", tc.name, bg, got)
			}
			// Moving focus to the unchecked option keeps checked option on Raise and focused option on Accent.
			tt.Key(0, ui.KeyDown)
			tt.Frame()
			rChecked, ok := tt.Find("Line by line")
			if !ok {
				t.Fatalf("missing checked popup option after KeyDown")
			}
			rFocused, ok := tt.Find("Word by word")
			if !ok {
				t.Fatalf("missing focused popup option after KeyDown")
			}
			img = testImage(t, tt)
			if bgChecked := colorAt(img, int(rChecked.X)+3, int(rChecked.Y)+3); colorDist(bgChecked, tc.k.Raise) > 20 {
				t.Fatalf("%s: unfocused checked option background is %v, want Raise %v", tc.name, bgChecked, tc.k.Raise)
			}
			if bgFocused := colorAt(img, int(rFocused.X)+3, int(rFocused.Y)+3); colorDist(bgFocused, tc.k.Accent) > 30 {
				t.Fatalf("%s: focused unchecked option background is %v, want Accent %v", tc.name, bgFocused, tc.k.Accent)
			}
		})
	}
}

func TestAccountSettingsRemoteWrapperModes(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	wrapper := &client.WrapperStatus{
		Ready:          true,
		LoggedIn:       true,
		LoginSupported: false,
		Regions:        []string{"us", "jp", "cn"},
		Remote: &client.RemoteWrapperStatus{
			Configured:  true,
			Active:      true,
			Address:     "https://wrapper.example.com",
			Ready:       true,
			Regions:     []string{"us", "jp", "cn"},
			ClientCount: 28,
			Degraded:    5,
			CompactKey:  true,
		},
	}
	a, until := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/wrapper/status": func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, http.StatusOK, wrapper)
		},
		"GET /api/v1/accounts": func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, http.StatusOK, map[string]any{"accounts": []client.Account{}})
		},
	})
	if _, err := a.Store.Client().Call(t.Context(), http.MethodPut, "/api/v1/config", nil, map[string]any{
		"catalog": map[string]any{"default_storefront": "cn", "language": ""},
		"wrapper": map[string]any{"enabled": true, "address": "https://wrapper.example.com", "token": "tok_9xK2pL7vQ4mR8nT3"},
	}); err != nil {
		t.Fatal(err)
	}
	a.Store.WatchConfig()
	a.Store.WatchServer()
	until(func() bool {
		return a.Store.Config.Values != nil && a.Store.Server.Wrapper != nil && a.Store.Conn.Phase == client.Live
	})
	a.GoSettings("account")
	tt := ui.NewTester(a.View, 1280, 1400)
	defer tt.Close()
	tt.Frame()
	if !tt.HasText("Connected") || !tt.HasText("aes128cbc") || !tt.HasText("Clear") {
		t.Fatalf("remote wrapper status missing: %q", tt.Texts())
	}
	if tt.HasText("Log out…") || tt.HasText("Apple ID") {
		t.Fatalf("remote-only mode should not show local Apple ID login/logout: %q", tt.Texts())
	}

	// Both visibility states must keep the same input width and action column.
	test, ok := tt.AccessByRole(ui.RoleButton, locales.ActionTest())
	if !ok || test.Offscreen {
		t.Fatal("missing remote wrapper test action")
	}
	var initial ui.Rect
	for i, label := range []string{locales.ActionShow(), locales.ActionHide(), locales.ActionShow()} {
		action, found := tt.AccessByRole(ui.RoleButton, label)
		input, present := tt.AccessByRole(ui.RoleTextField, locales.FieldRemoteWrapperTokenLabel())
		if !found || !present || input.Password != (i != 1) {
			t.Fatalf("%s: action=%v input=%v masked=%v", label, found, present, input.Password)
		}
		if i == 0 {
			initial = input.Bounds
		}
		b, ref := action.Bounds, test.Bounds
		if b.X != ref.X || b.W != ref.W || b.H != ref.H || b.Y <= ref.Y || input.Bounds != initial {
			t.Fatalf("%s misaligned: test=%v action=%v input=%v (was %v)", label, ref, b, input.Bounds, initial)
		}
		if i < 2 {
			tt.ClickAt(action.Bounds.Center())
			tt.Frame()
		}
	}
	if got := uikit.ValueText(a.configVal("wrapper.token")); got != "tok_9xK2pL7vQ4mR8nT3" {
		t.Fatalf("wrapper.token value = %q, want real token", got)
	}

	// Pausing hides both inputs without losing the saved connection.
	beforeAddr, ok := tt.Find(locales.FieldWrapperAddressLabel())
	if !ok {
		t.Fatalf("wrapper address label not found")
	}
	toggleEnabled := func(want bool) {
		t.Helper()
		const key = "wrapper.enabled"
		if a.Store.Config.Value(key) != !want {
			t.Fatalf("before toggle: enabled=%v, want %v", a.Store.Config.Value(key), !want)
		}
		if err := tt.Click(locales.FieldWrapperEnabledLabel()); err != nil {
			t.Fatal(err)
		}
		if !a.Store.Config.Saving[key] {
			t.Fatal("wrapper switch did not start saving")
		}
		until(func() bool { return !a.Store.Config.Saving[key] })
		if got := a.Store.Config.Value(key); got != want || a.Store.Config.Failed[key] != "" {
			t.Fatalf("saved wrapper.enabled=%v, want %v (error %q)", got, want, a.Store.Config.Failed[key])
		}
		tt.Frame()
	}
	toggleEnabled(false)
	if !tt.HasText(locales.RemoteWrapperPaused()) || !tt.HasText(locales.RemoteWrapperPausedDetail()) {
		t.Fatalf("paused remote wrapper status missing: %q", tt.Texts())
	}
	if uikit.ValueText(a.configVal("wrapper.address")) != "https://wrapper.example.com" || uikit.ValueText(a.configVal("wrapper.token")) != "tok_9xK2pL7vQ4mR8nT3" {
		t.Fatalf("pausing must preserve address and token: addr=%q tok=%q",
			uikit.ValueText(a.configVal("wrapper.address")), uikit.ValueText(a.configVal("wrapper.token")))
	}
	if tt.HasText(locales.FieldWrapperAddressLabel()) || tt.HasText(locales.FieldRemoteWrapperTokenLabel()) || tt.HasText(locales.FieldWrapperRateLimitLabel()) {
		t.Fatal("paused connection still shows its fields")
	}
	toggleEnabled(true)
	if after, ok := tt.Find(locales.FieldWrapperAddressLabel()); !ok || after != beforeAddr {
		t.Fatalf("wrapper address not restored: %v -> %v", beforeAddr, after)
	}
	if !tt.HasText(locales.FieldWrapperRateLimitLabel()) {
		t.Fatal("connected remote wrapper missing rate limit field")
	}
	a.Store.Server.Wrapper.Remote = nil
	a.Store.Config.Values["wrapper"].(map[string]any)["enabled"] = false
	a.Sync()
	tt.Frame()
	if !tt.HasText(locales.FieldWrapperAddressLabel()) || !tt.HasText(locales.FieldRemoteWrapperTokenLabel()) {
		t.Fatal("cannot configure first remote connection")
	}
	if tt.HasText(locales.FieldWrapperRateLimitLabel()) {
		t.Fatal("unconfigured remote wrapper must hide rate limit field")
	}
	// The server can report the connection while the user is already typing
	// the token. Adding the status row must not recreate the inputs.
	a.Store.Config.Values["wrapper"].(map[string]any)["enabled"] = true
	a.Sync()
	tt.Frame()
	token, _ := tt.AccessByRole(ui.RoleTextField, locales.FieldRemoteWrapperTokenLabel())
	tt.ClickAt(token.Bounds.Center())
	tt.Type("z")
	a.Store.Server.Wrapper.Remote = &client.RemoteWrapperStatus{Configured: true}
	a.Sync()
	tt.Frame()
	if !tt.Focused(locales.FieldRemoteWrapperTokenLabel()) {
		t.Fatal("new wrapper status stole focus from token input")
	}
	if !tt.HasText(locales.FieldWrapperRateLimitLabel()) {
		t.Fatal("connected remote wrapper did not reveal rate limit field")
	}
}

func TestSettingsFLACMigrationPromptAndCoverSwitch(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, until := demoApp(t)
	a.GoSettings("quality")
	tt := stillTester(a.View, 1280, 1400)
	defer tt.Close()
	tt.Frame()
	until(func() bool {
		return a.Store.Config.Values != nil && a.Store.Upgrades.Loaded
	})
	setAndWait := func(key string, val any) {
		t.Helper()
		a.Store.SetConfig(key, val)
		until(func() bool {
			return len(a.Store.Config.Saving) == 0 && uikit.ValueText(a.Store.Config.Value(key)) == uikit.ValueText(val)
		})
	}
	setAndWait("download.lossless_format", "alac")
	setAndWait("download.cover_format", "png")
	setAndWait("download.embed_cover", true)
	if tool := a.Store.Upgrades.Tool(client.UpgradeToolALACToFLAC); tool != nil {
		tool.State = client.UpgradeStateIdle
		tool.Probe = &client.UpgradeProbeSummary{Scanned: 120, Actionable: 42, Compliant: 78}
	}
	a.Sync()
	for range 6 {
		tt.Frame()
	}

	format, ok := tt.AccessByRole(ui.RolePopUpButton, locales.FieldLosslessFormatLabel())
	if !ok || format.Offscreen || tt.HasText(locales.FieldLosslessFormatHelp()) {
		t.Fatal("ALAC should show the format selector without a conversion note")
	}
	if tt.HasText("Use JPEG") || tt.HasText("Open migration guide") {
		t.Fatalf("unexpected FLAC banners while set to ALAC: %q", tt.Texts())
	}

	// Switch ALAC -> FLAC via the lossless_format select.
	if err := tt.Click("ALAC (.m4a)"); err != nil {
		t.Fatalf("click lossless_format trigger: %v", err)
	}
	tt.Frame()
	if err := tt.Click("FLAC (.flac)"); err != nil {
		t.Fatalf("click FLAC option: %v", err)
	}
	tt.Frame()
	until(func() bool {
		return len(a.Store.Config.Saving) == 0 &&
			uikit.ValueText(a.Store.Config.Value("download.lossless_format")) == "flac"
	})
	tt.Frame()

	note, shown := tt.Find(locales.FieldLosslessFormatHelp())
	after, ok := tt.AccessByRole(ui.RolePopUpButton, locales.FieldLosslessFormatLabel())
	if !shown || !ok || after.Bounds != format.Bounds || note.Y < after.Bounds.Y+after.Bounds.H {
		t.Fatalf("FLAC note should follow the stationary selector: before=%v after=%v note=%v", format.Bounds, after.Bounds, note)
	}
	if !tt.HasText("Use JPEG") {
		t.Fatalf("expected Use JPEG quick-switch button after switching to FLAC with PNG cover: %q", tt.Texts())
	}
	if !tt.HasText("Open migration guide") || !tt.HasText("42 existing ALAC tracks can be converted to FLAC locally.") {
		t.Fatalf("expected ALAC->FLAC migration prompt after switching to FLAC: %q", tt.Texts())
	}
	// Both banners end with the same dismiss × slot so their action buttons align on the right edge.
	rJPEG, okJPEG := tt.Find("Use JPEG")
	rGuide, okGuide := tt.Find("Open migration guide")
	if !okJPEG || !okGuide {
		t.Fatalf("missing banner action buttons: jpeg=%v guide=%v", okJPEG, okGuide)
	}
	if diff := (rJPEG.X + rJPEG.W) - (rGuide.X + rGuide.W); diff < -1 || diff > 1 {
		t.Fatalf("banner action right edges misaligned: Use JPEG=%.1f Open migration guide=%.1f", rJPEG.X+rJPEG.W, rGuide.X+rGuide.W)
	}

	// Dismissing the FLAC+PNG warning hides it until a related setting changes again.
	a.set.flacPNGWarnDismissed = true
	a.Sync()
	tt.Frame()
	if tt.HasText("Use JPEG") {
		t.Fatalf("dismissed FLAC+PNG warning should stay hidden: %q", tt.Texts())
	}
	// Switching back to ALAC and to FLAC re-checks and shows the warning once more.
	if err := tt.Click("FLAC (.flac)"); err != nil {
		t.Fatalf("click FLAC trigger: %v", err)
	}
	tt.Frame()
	if err := tt.Click("ALAC (.m4a)"); err != nil {
		t.Fatalf("click ALAC option: %v", err)
	}
	tt.Frame()
	until(func() bool {
		return len(a.Store.Config.Saving) == 0 &&
			uikit.ValueText(a.Store.Config.Value("download.lossless_format")) == "alac"
	})
	tt.Frame()
	if tt.HasText(locales.FieldLosslessFormatHelp()) {
		t.Fatal("conversion note remained after returning to ALAC")
	}
	if err := tt.Click("ALAC (.m4a)"); err != nil {
		t.Fatalf("re-open ALAC trigger: %v", err)
	}
	tt.Frame()
	if err := tt.Click("FLAC (.flac)"); err != nil {
		t.Fatalf("re-select FLAC option: %v", err)
	}
	tt.Frame()
	until(func() bool {
		return len(a.Store.Config.Saving) == 0 &&
			uikit.ValueText(a.Store.Config.Value("download.lossless_format")) == "flac"
	})
	tt.Frame()
	if !tt.HasText("Use JPEG") {
		t.Fatalf("expected FLAC+PNG warning to reappear after re-switching to FLAC: %q", tt.Texts())
	}

	// One-click switch embedded cover format to jpg from the warning banner,
	// preserving standalone cover_format as png.
	if err := tt.Click("Use JPEG"); err != nil {
		t.Fatalf("click Use JPEG button: %v", err)
	}
	tt.Frame()
	until(func() bool {
		return len(a.Store.Config.Saving) == 0 &&
			uikit.ValueText(a.Store.Config.Value("download.embed_cover_format")) == "jpg"
	})
	tt.Frame()
	if got := uikit.ValueText(a.Store.Config.Value("download.embed_cover_format")); got != "jpg" {
		t.Fatalf("download.embed_cover_format = %q, want jpg", got)
	}
	if got := uikit.ValueText(a.Store.Config.Value("download.cover_format")); got != "png" {
		t.Fatalf("download.cover_format = %q, want png preserved", got)
	}
	if tt.HasText("Use JPEG") {
		t.Fatalf("FLAC+PNG warning should clear after switching embedded cover format to jpg: %q", tt.Texts())
	}
	// FLAC + jpg-100 also triggers the 16 MiB warning and clears on Use JPEG.
	setAndWait("download.embed_cover_format", "")
	setAndWait("download.cover_format", "jpg-100")
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("Use JPEG") {
		t.Fatalf("expected FLAC+jpg-100 warning to appear: %q", tt.Texts())
	}
	if err := tt.Click("Use JPEG"); err != nil {
		t.Fatalf("click Use JPEG for jpg-100: %v", err)
	}
	tt.Frame()
	until(func() bool {
		return len(a.Store.Config.Saving) == 0 &&
			uikit.ValueText(a.Store.Config.Value("download.embed_cover_format")) == "jpg"
	})
	tt.Frame()
	if got := uikit.ValueText(a.Store.Config.Value("download.cover_format")); got != "jpg-100" {
		t.Fatalf("download.cover_format = %q, want jpg-100 preserved", got)
	}
	setAndWait("download.cover_format", "png")
	if !tt.HasText("Open migration guide") {
		t.Fatalf("migration prompt should remain visible after switching cover format: %q", tt.Texts())
	}

	// Clicking Open migration guide opens the ALAC->FLAC wizard and returns to Settings on leave.
	if err := tt.Click("Open migration guide"); err != nil {
		t.Fatalf("click Open migration guide: %v", err)
	}
	tt.Frame()
	if a.Screen != ScreenSetup || a.currentUpgradeStage() != upgradeStageALACToFLAC {
		t.Fatalf("after clicking Open migration guide: screen=%v stage=%v, want ScreenSetup/%v", a.Screen, a.currentUpgradeStage(), upgradeStageALACToFLAC)
	}
	a.leaveUpgradeGuide()
	tt.Frame()
	if a.Screen != ScreenSettings {
		t.Fatalf("leaveUpgradeGuide returned to %v, want ScreenSettings", a.Screen)
	}

	// Locking embed_cover_format hides the Use JPEG button even when FLAC+PNG
	// warning is active, so the quick fix never silently changes standalone cover_format.
	setAndWait("download.embed_cover_format", "")
	setAndWait("download.cover_format", "png")
	a.Store.Config.LockedKeys = map[string]string{
		"download.embed_cover_format": "file",
	}
	a.Sync()
	tt.Frame()
	if tt.HasText("Use JPEG") {
		t.Fatalf("Use JPEG button must be hidden when download.embed_cover_format is locked")
	}

	// Zero actionable ALAC tracks suppresses the migration prompt.
	if tool := a.Store.Upgrades.Tool(client.UpgradeToolALACToFLAC); tool != nil {
		tool.Probe.Actionable = 0
	}
	a.Sync()
	tt.Frame()
	if tt.HasText("Open migration guide") {
		t.Fatalf("migration prompt should hide when Probe.Actionable == 0")
	}
}

func TestLoginErrorPartsCleansRedundantPrefixes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		code       string
		reason     string
		wantDetail string
	}{
		{
			name:       "wrapped store rejection strips boilerplate prefixes",
			code:       "authentication_failed",
			reason:     "authentication failed: amcore: authentication failed: auth: store authentication rejected: failure -5000, errorCode -22406",
			wantDetail: "auth: store authentication rejected: failure -5000, errorCode -22406",
		},
		{
			name:       "bare sentinel produces no redundant detail",
			code:       "authentication_failed",
			reason:     "authentication failed: amcore: authentication failed",
			wantDetail: "",
		},
		{
			name:       "tls or network failure preserved under authentication_failed",
			code:       "authentication_failed",
			reason:     "authentication failed: amcore: authentication failed: auth: load bag: dial tcp: no such host",
			wantDetail: "auth: load bag: dial tcp: no such host",
		},
		{
			name:       "wrapper_unavailable hides generic sentinel and keeps dial detail",
			code:       "wrapper_unavailable",
			reason:     "dial tcp 127.0.0.1:20020: connect: connection refused",
			wantDetail: "dial tcp 127.0.0.1:20020: connect: connection refused",
		},
		{
			name:       "wrapper_unavailable generic sentinel has empty detail",
			code:       "wrapper_unavailable",
			reason:     "native Apple Music engine unavailable",
			wantDetail: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			summary, detail := loginErrorParts(tc.code, tc.reason)
			if summary == "" {
				t.Fatalf("loginErrorParts(%q, %q) returned empty summary", tc.code, tc.reason)
			}
			if detail != tc.wantDetail {
				t.Errorf("loginErrorParts(%q, %q) detail = %q, want %q", tc.code, tc.reason, detail, tc.wantDetail)
			}
		})
	}
}

func TestAccountAndSetupScreensShowBackendLoginErrorDetail(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	const backendErr = "authentication failed: amcore: authentication failed: auth: load bag: dial tcp: lookup init.itunes.apple.com: no such host"
	const wantDetail = "auth: load bag: dial tcp: lookup init.itunes.apple.com: no such host"

	t.Run("settings account screen", func(t *testing.T) {
		a, _ := newTestApp(remoteSettings())
		a.GoSettings("account")
		a.Store.Server.Read = time.Now()
		a.Store.Server.Wrapper = &client.WrapperStatus{Ready: true, Regions: []string{}, LoginSupported: true}
		a.Store.Login.Code = "authentication_failed"
		a.Store.Login.Err = backendErr
		tt := ui.NewTester(a.View, 1280, 800)
		tt.Frame()
		if !tt.HasText("Apple did not accept the Apple ID, the password or the code.") {
			t.Fatalf("missing friendly summary: %q", tt.Texts())
		}
		if !tt.HasText(wantDetail) {
			t.Fatalf("missing backend diagnostic detail %q in %q", wantDetail, tt.Texts())
		}
		a.Store.Login.Err = "authentication failed"
		a.Sync()
		tt.Frame()
		if tt.HasText("authentication failed") {
			t.Fatalf("bare sentinel should not render as redundant detail: %q", tt.Texts())
		}
	})

	t.Run("setup local sign-in card", func(t *testing.T) {
		s := mode.DefaultSettings()
		s.Mode = mode.Standalone
		a, _ := newTestApp(s)
		a.Go(ScreenSetup)
		a.Store.Server.Read = time.Now()
		a.Store.Server.Wrapper = &client.WrapperStatus{Ready: true, Regions: []string{}, LoginSupported: true}
		a.Store.Login.Code = "authentication_failed"
		a.Store.Login.Err = backendErr
		tt := ui.NewTester(a.View, 1280, 800)
		tt.Frame()
		if !tt.HasText("Apple did not accept the Apple ID, the password or the code.") {
			t.Fatalf("setup missing friendly summary: %q", tt.Texts())
		}
		if !tt.HasText(wantDetail) {
			t.Fatalf("setup missing backend diagnostic detail %q in %q", wantDetail, tt.Texts())
		}
	})
}

func TestSettingsLyricsFileOverrides(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, until := demoApp(t)
	a.GoSettings("lyrics_artwork")
	tt := stillTester(a.View, 1280, 1450)
	defer tt.Close()
	tt.Frame()
	until(func() bool { return a.Store.Config.Values != nil })
	for range 6 {
		tt.Frame()
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	saved := func(key, want string) {
		t.Helper()
		until(func() bool {
			return len(a.Store.Config.Saving) == 0 && uikit.ValueText(a.Store.Config.Value("download."+key)) == want
		})
		tt.Frame()
	}
	positions := func(expanded bool) []ui.Rect {
		t.Helper()
		var boxes []ui.Rect
		for i, label := range []string{locales.FieldLyricsTimingLabel(), locales.FieldLyricsExtrasLabel(), locales.FieldEmbedLyricsLabel(), locales.FieldLyricsTTML(), locales.FieldLyricsLRC(), locales.FieldLyricsTiming(), locales.FieldLyricsExtras()} {
			role := ui.RolePopUpButton
			if i >= 2 && i <= 4 {
				role = ui.RoleSwitch
			}
			n, ok := tt.AccessByRole(role, label)
			if i >= 5 && !expanded {
				if ok {
					t.Errorf("%s still visible", label)
				}
				continue
			}
			if !ok || n.Offscreen {
				t.Fatalf("cannot find %s", label)
			}
			b := n.Bounds
			if i > 0 && (b.Y < boxes[i-1].Y+boxes[i-1].H || b.X+b.W != boxes[0].X+boxes[0].W) {
				t.Fatalf("lyrics controls out of order or misaligned at %s: %v after %v", label, b, boxes)
			}
			boxes = append(boxes, b)
		}
		return boxes
	}
	before := positions(false)
	click(locales.FieldLyricsTTML())
	saved("lyrics_files", "[ttml]")
	positions(false)
	click(locales.FieldLyricsLRC())
	saved("lyrics_files", "[lrc ttml]")
	click(locales.FieldLyricsTTML())
	saved("lyrics_files", "[lrc]")
	click(locales.FieldLyricsExtrasLabel())
	click("Both")
	saved("lyrics_extras", "[translation pronunciation]")
	click(locales.FieldLyricsTiming())
	click("Word by word")
	saved("lyrics_file_timing", "word")
	click(locales.FieldLyricsExtras())
	click("None")
	saved("lyrics_file_extras", "none")
	if a.Store.Config.Value("download.lyrics_timing") != "line" || len(uikit.Strs(a.Store.Config.Value("download.lyrics_extras"))) != 2 {
		t.Fatal("changing the file changed the defaults")
	}
	if after := positions(true); !slices.Equal(before, after[:len(before)]) {
		t.Fatalf("opening LRC moved other rows: %v -> %v", before, after)
	}
	click(locales.FieldLyricsLRC())
	saved("lyrics_files", "[]")
	positions(false)
	click(locales.FieldLyricsLRC())
	saved("lyrics_files", "[lrc]")
	if a.Store.Config.Value("download.lyrics_file_timing") != "word" {
		t.Fatal("hiding overrides lost the LRC timing")
	}
	click(locales.FieldLyricsTiming())
	click(locales.FieldOptFollowLyrics())
	saved("lyrics_file_timing", "")
	if a.Store.Config.Value("download.lyrics_file_extras") != "none" {
		t.Fatal("resetting file timing reset extra lines too")
	}
}

func TestTemplateDraftPreviewAndVariableInsertion(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt := filesApp(t)
	a.Store.Config.Values["download"].(map[string]any)["lossless_format"] = "flac"
	a.Sync()
	tt.Frame()
	clickFieldOf(t, tt, "{SongNumber} is the position in the playlist.")
	tt.Key(0, ui.KeyEnd)
	tt.Type("/{ReleaseDate:YYMMDD} 音乐 ")
	tt.Frame()
	if !tt.HasText("playlists/Summer Mix/160820 音乐.flac") {
		t.Fatalf("missing live preview for draft: %v", a.set.edit.text)
	}
	box, ok := tt.Find("Insert variable · " + locales.FieldPlaylistPathLabel())
	if !ok {
		t.Fatal("missing variable menu")
	}
	tt.ClickAt(ui.Point{X: box.X + box.W/2, Y: box.Y + box.H/2})
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click("{SongName}"); err != nil {
		t.Fatalf("%v, menu %v", err, tt.Menu())
	}
	tt.Frame()
	if !tt.HasText("playlists/Summer Mix/160820 音乐 Nikes.flac") || a.set.edit.confirm != nil {
		t.Fatalf("inserting into draft should only update preview: %v", a.set.edit.text)
	}
	if err := tt.Click("Revert"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("playlists/Summer Mix.flac") {
		t.Fatal("reverting draft did not restore preview")
	}
}

func TestTemplatePreviewTagAndCollectionIDs(t *testing.T) {
	t.Parallel()
	if got := templatePreview("download.library_path_format", "library/{AlbumArtist}/{AlbumName} {Tag}/{SongNumber:02d}. {SongName} {Tag}", "alac"); got != "library/Frank Ocean/Blonde [M] [E]/01. Nikes [M] [E].m4a" {
		t.Fatalf("library {Tag} preview = %q", got)
	}
	if got := templatePreview("download.playlist_path_format", "playlists/{PlaylistName} ({PlaylistId})/{SongNumber:02d}. {SongName}", "alac"); got != "playlists/Summer Mix (pl.u-sample)/01. Nikes.m4a" {
		t.Fatalf("playlist {PlaylistId} preview = %q", got)
	}
	if got := templatePreview("download.station_path_format", "stations/{StationName} ({StationId})/{SongNumber:02d}. {SongName}", "alac"); got != "stations/Frank Ocean Radio (ra.sample)/01. Nikes.m4a" {
		t.Fatalf("station {StationId} preview = %q", got)
	}
	if got := templatePreview("download.library_path_format", "{UrlArtistName}/{AlbumName}/{SongNumber:02d}. {SongName}", "alac"); got != "{UrlArtistName}/Blonde/01. Nikes.m4a" {
		t.Fatalf("retired {UrlArtistName} preview = %q", got)
	}
}

func TestSettingsEmbeddedTags(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, until := demoApp(t)
	a.GoSettings("files")
	tt := stillTester(a.View, 1280, 1750)
	defer tt.Close()
	tt.Frame()
	until(func() bool { return a.Store.Config.Values != nil })
	for range 6 {
		tt.Frame()
	}
	const key = "download.disabled_tags"
	if h, found := tt.AccessByRole(ui.RoleHeading, locales.FieldTagsLabel()); !found || h.Offscreen {
		t.Fatal("embedded tags need a section heading")
	}
	_, disclosure := tt.AccessByRole(ui.RoleButton, locales.FieldTagsLabel())
	_, diagnostic := tt.AccessByRole(ui.RoleButton, alacBrokenTagName)
	if disclosure || diagnostic {
		t.Fatal("the tag grid should have neither a disclosure button nor a diagnostic checkbox")
	}
	before, ok := tt.Find("TITLESORT")
	if !ok {
		t.Fatal("missing title sort control on initial render")
	}
	click := func(name string, want ...string) {
		t.Helper()
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		until(func() bool { return len(a.Store.Config.Saving) == 0 })
		tt.Frame()
		if got := uikit.Strs(a.Store.Config.Value(key)); !slices.Equal(got, want) {
			t.Fatalf("after %s: disabled %v, want %v", name, got, want)
		}
	}
	visit := func(section string) {
		t.Helper()
		a.GoSettings(section)
		for range 6 {
			tt.Frame()
		}
	}
	click("ARTISTSORT", "ARTISTSORT")
	if after, ok := tt.Find("TITLESORT"); !ok || after != before {
		t.Fatalf("checkbox moved from %v to %v", before, after)
	}
	visit("quality")
	marker := locales.FieldALACBrokenLabel()
	check, found := tt.AccessByRole(ui.RoleSwitch, locales.FieldCheckIntegrityLabel())
	sw, ok := tt.AccessByRole(ui.RoleSwitch, marker)
	if !found || !ok || sw.Offscreen || !sw.Checked || sw.Disabled || sw.Bounds.X != check.Bounds.X || sw.Bounds.Y <= check.Bounds.Y {
		t.Fatalf("missing or misaligned diagnostic switch: check=%+v marker=%+v", check, sw)
	}
	click(marker, "ARTISTSORT", alacBrokenTagName)
	visit("files")
	if !tt.HasText("28 / 29") {
		t.Fatal("diagnostic tag affected the regular tag count")
	}
	click("TITLESORT", "TITLESORT", "ARTISTSORT", alacBrokenTagName)
	click("ARTISTSORT", "TITLESORT", alacBrokenTagName)
	visit("quality")
	click(marker, "TITLESORT")
	click(locales.FieldCheckIntegrityLabel(), "TITLESORT")
	if _, ok := tt.AccessByRole(ui.RoleSwitch, marker); ok {
		t.Fatal("disabling verification left the marker accessible")
	}
	click(locales.FieldCheckIntegrityLabel(), "TITLESORT")
	if sw, ok := tt.AccessByRole(ui.RoleSwitch, marker); !ok || !sw.Checked || sw.Disabled {
		t.Fatal("re-enabling verification lost the marker preference")
	}
	visit("files")
	click("TITLESORT")
	a.Store.Config.LockedKeys = map[string]string{key: "env"}
	a.Sync()
	tt.Frame()
	if tag, ok := tt.AccessByRole(ui.RoleButton, "TITLESORT"); !ok || !tag.Disabled {
		t.Fatal("the backend lock did not disable the grid")
	}
	visit("quality")
	if sw, ok := tt.AccessByRole(ui.RoleSwitch, marker); !ok || !sw.Disabled {
		t.Fatal("the backend lock did not disable the diagnostic marker")
	}
}

func TestSettingsLogExportCopyPath(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, act := newTestApp(remoteSettings())
	a.PageMotion = true
	a.ensureSignals()

	const (
		firstPath  = "/Users/alice/Downloads/amdl-diagnostics-20261214-032640.zip"
		secondPath = "/Users/alice/Desktop/amdl-diagnostics-20261214-032800.zip"
	)
	nextPath := firstPath
	act.exportDiagFn = func(done func(string, string)) {
		done(nextPath, "")
	}

	var cardH float32
	tt := ui.NewTester(func() {
		a.attachCtx(ui.Current())
		box := ui.Column().Style(style.Width(640)).Children(func() {
			a.logExportRow()
		})
		ui.Effect(func() {
			if h := box.Size().Get().Height; h > 0 {
				cardH = h
			}
		})
	}, 720, 240)
	defer tt.Close()
	tt.Frame()

	if tt.HasText(locales.ActionCopyPath()) {
		t.Fatal("Copy path button should not appear before a diagnostic bundle is exported")
	}

	// Trigger export and let the reveal animation settle.
	if err := tt.Click(locales.ActionExportLogs()); err != nil {
		t.Fatalf("click Export: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if !tt.HasText(locales.SettingsExportLogsSaved("amdl-diagnostics-20261214-032640.zip")) {
		t.Fatalf("missing saved filename text: %q", tt.Texts())
	}
	if runtime.GOOS == "js" {
		// Web downloads have no local path, even outside BrowserConsole.
		if tt.HasText(locales.ActionCopyPath()) || tt.HasText(revealLabel()) {
			t.Fatalf("offered host file actions for a browser download: %q", tt.Texts())
		}
		return
	}
	if !tt.HasText(locales.ActionCopyPath()) {
		t.Fatalf("missing Copy path button after export: %q", tt.Texts())
	}
	revealBefore, ok := tt.Find(revealLabel())
	if !ok {
		t.Fatalf("missing reveal button after export: %q", tt.Texts())
	}
	settledH := cardH

	// Clicking Copy path puts the full path on the clipboard without moving
	// the adjacent reveal button or re-triggering the row's reveal animation.
	if err := tt.Click(locales.ActionCopyPath()); err != nil {
		t.Fatalf("click Copy path: %v", err)
	}
	tt.Frame()
	if act.copied != firstPath {
		t.Fatalf("copied = %q, want %q", act.copied, firstPath)
	}
	if !tt.HasText(locales.ActionCopied()) {
		t.Fatalf("button did not switch to Copied: %q", tt.Texts())
	}
	if revealAfter, ok := tt.Find(revealLabel()); !ok || revealAfter != revealBefore {
		t.Fatalf("reveal button shifted on copy: before=%v after=%v", revealBefore, revealAfter)
	}
	if cardH != settledH {
		t.Fatalf("log-export card height shifted on copy: before=%.1f after=%.1f", settledH, cardH)
	}

	// A second click within 1.5s extends the Copied timer instead of letting
	// the earlier timer clear feedback prematurely.
	tt.Advance(1000 * time.Millisecond)
	if !tt.HasText(locales.ActionCopied()) {
		t.Fatalf("Copied feedback cleared early at 1.0s: %q", tt.Texts())
	}
	if err := tt.Click(locales.ActionCopied()); err != nil {
		t.Fatalf("second click on Copied: %v", err)
	}
	tt.Frame()
	tt.Advance(1000 * time.Millisecond)
	if !tt.HasText(locales.ActionCopied()) {
		t.Fatalf("earlier timer cleared Copied after second click: %q", tt.Texts())
	}
	tt.Advance(600 * time.Millisecond)
	if !tt.HasText(locales.ActionCopyPath()) {
		t.Fatalf("button did not return to Copy path after timeout: %q", tt.Texts())
	}

	// Re-exporting resets active Copied state and binds Copy path + Reveal to
	// the newly exported path.
	if err := tt.Click(locales.ActionCopyPath()); err != nil {
		t.Fatalf("click Copy path before re-export: %v", err)
	}
	tt.Frame()
	if !tt.HasText(locales.ActionCopied()) {
		t.Fatalf("expected Copied state before re-export: %q", tt.Texts())
	}
	nextPath = secondPath
	if err := tt.Click(locales.ActionExportLogs()); err != nil {
		t.Fatalf("re-export click: %v", err)
	}
	tt.Frame()
	if !tt.HasText(locales.ActionCopyPath()) {
		t.Fatalf("re-export did not reset Copied state: %q", tt.Texts())
	}
	if err := tt.Click(locales.ActionCopyPath()); err != nil {
		t.Fatalf("copy second path: %v", err)
	}
	tt.Frame()
	if act.copied != secondPath {
		t.Fatalf("copied after re-export = %q, want %q", act.copied, secondPath)
	}
	if err := tt.Click(revealLabel()); err != nil {
		t.Fatalf("click reveal: %v", err)
	}
	tt.Frame()
	if act.revealed != secondPath {
		t.Fatalf("revealed = %q, want %q", act.revealed, secondPath)
	}
}

func TestLogExportBrowserConsoleHidesLocalFileActions(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, act := newTestApp(remoteSettings())
	a.BrowserConsole = true
	a.ensureSignals()

	const wantName = "amdl-diagnostics-20261217-150405.zip"
	called := 0
	act.exportDiagFn = func(done func(string, string)) {
		called++
		done(wantName, "")
	}

	tt := ui.NewTester(func() {
		a.attachCtx(ui.Current())
		ui.Column().Style(style.Width(640)).Children(func() {
			a.logExportRow()
		})
	}, 720, 240)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText(locales.SettingsExportLogsTitle()) {
		t.Fatalf("diagnostic export card hidden in BrowserConsole mode: %q", tt.Texts())
	}
	if err := tt.Click(locales.ActionExportLogs()); err != nil {
		t.Fatalf("click Export: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if called != 1 {
		t.Fatalf("ExportDiagnostics called %d times, want 1", called)
	}
	if !tt.HasText(locales.SettingsExportLogsSaved(wantName)) {
		t.Fatalf("missing saved filename text: %q", tt.Texts())
	}
	if tt.HasText(locales.ActionCopyPath()) {
		t.Fatalf("Copy path button should be hidden in BrowserConsole mode: %q", tt.Texts())
	}
	if tt.HasText(revealLabel()) {
		t.Fatalf("Reveal button should be hidden in BrowserConsole mode: %q", tt.Texts())
	}
}

func TestSettingsCoverSizePresetsAndSingleNumberCustom(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, until := demoApp(t)
	a.GoSettings("lyrics_artwork")
	tt := stillTester(a.View, 1280, 1450)
	defer tt.Close()
	tt.Frame()
	until(func() bool { return a.Store.Config.Values != nil })
	for range 6 {
		tt.Frame()
	}

	label := locales.FieldCoverSizeLabel()
	key := "download.cover_size"
	value := func() string { return uikit.ValueText(a.Store.Config.Value(key)) }
	nextRow := func() ui.Rect { return comboPart(t, tt, ui.RolePopUpButton, locales.FieldCoverFormatLabel()).Bounds }
	before := nextRow()
	edit := func() ui.AccessInfo { return comboPart(t, tt, ui.RoleComboBox, label) }
	menu := func(choice string) {
		t.Helper()
		tt.ClickAt(comboPart(t, tt, ui.RolePopUpButton, label).Bounds.Center())
		if err := tt.Click(choice); err != nil {
			t.Fatal(err)
		}
	}
	submit := func(raw, want string) {
		t.Helper()
		tt.Type(raw)
		tt.Key(0, ui.KeyEnter)
		if got := value(); got != want {
			t.Fatalf("submitting %q saved %q, want %q (editor %q)", raw, got, want, edit().Value)
		}
		until(func() bool { return len(a.Store.Config.Saving) == 0 })
		tt.Frame()
		if value() != want || nextRow() != before {
			t.Fatalf("after saving %q: value %q, next row moved from %v to %v", raw, value(), before, nextRow())
		}
	}
	if got := edit().Value; got != "5000" {
		t.Fatalf("square preset shows %q", got)
	}
	menu(locales.FieldCustom())
	if !edit().Focused || nextRow() != before {
		t.Fatalf("custom did not focus in place: %+v, next row %v -> %v", edit(), before, nextRow())
	}
	submit("2000", "2000x2000")
	if got := edit().Value; got != "2000" {
		t.Fatalf("custom square shows %q", got)
	}
	// Choosing Custom again also selects the existing number for replacement.
	menu(locales.FieldCustom())
	submit("1200x800", "1200x800")
	tt.ClickAt(edit().Bounds.Center())
	tt.Type("0")
	tt.Key(0, ui.KeyEnter)
	if a.set.edit.errs[key] == "" || value() != "1200x800" {
		t.Fatalf("invalid size: %q, errors %v", value(), a.set.edit.errs)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(350 * time.Millisecond)
	if edit().Value != "1200x800" || a.set.edit.errs[key] != "" || value() != "1200x800" {
		t.Fatalf("Escape kept invalid edit: %+v", edit())
	}
	tt.ClickAt(edit().Bounds.Center())
	submit("1400 × 1400", "1400x1400")
	// Switching to the menu while editing must not save an intermediate
	// value and race the preset write.
	tt.ClickAt(edit().Bounds.Center())
	tt.Type("1450")
	tt.ClickAt(comboPart(t, tt, ui.RolePopUpButton, label).Bounds.Center())
	if got := value(); got != "1400x1400" {
		t.Fatalf("opening presets saved the draft %q", got)
	}
	if err := tt.Click("600 px"); err != nil {
		t.Fatal(err)
	}
	if got := value(); got != "600x600" {
		t.Fatalf("preset saved %q", got)
	}
	until(func() bool { return len(a.Store.Config.Saving) == 0 })
	tt.Frame()
	if edit().Value != "600" || edit().Focused || nextRow() != before {
		t.Fatalf("preset did not return to the same row: %+v", edit())
	}
	tt.ClickAt(edit().Bounds.Center())
	tt.Type("1350")
	tt.ClickAt(ui.Point{X: before.X - 48, Y: before.Center().Y})
	if got := value(); got != "1350x1350" || nextRow() != before {
		t.Fatalf("blur left %q, next row %v", got, nextRow())
	}
	until(func() bool { return len(a.Store.Config.Saving) == 0 })
}

func comboPart(t *testing.T, tt *ui.Tester, role ui.AccessRole, label string) ui.AccessInfo {
	t.Helper()
	n, ok := tt.AccessByRole(role, label)
	if !ok || n.Offscreen {
		t.Fatalf("no visible %v control for %q", role, label)
	}
	return n
}

type applyingActions struct {
	*fakeActions
	app *App
}

func (w applyingActions) ApplySettings(s mode.Settings) {
	w.fakeActions.ApplySettings(s)
	w.app.Settings = s
}

func TestBrowserConsoleNotificationSettings(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	s := remoteSettings()
	s.Notify = false
	a, act := newTestApp(s)
	a.Act = applyingActions{fakeActions: act, app: a}
	a.BrowserConsole = true

	perm := shell.NotifyPermPrompt
	var requests int
	var pendingDone func(shell.NotifyPermission)
	a.NotifyPermission = func() shell.NotifyPermission { return perm }
	a.RequestNotifyPermission = func(done func(shell.NotifyPermission)) {
		requests++
		pendingDone = done
	}
	a.GoSettings("appearance")

	tt := stillTester(a.View, 1280, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. Prompt state: switch visible with single-line prompt help.
	if !tt.HasText(locales.SettingsNotifyTitle()) || !tt.HasText(locales.SettingsNotifyWebPromptHelp()) {
		t.Fatalf("missing browser notification setting in prompt state: %q", tt.Texts())
	}
	helpPromptRect, ok := tt.Find(locales.SettingsNotifyWebPromptHelp())
	if !ok {
		t.Fatal("notify prompt help rect not found")
	}

	// Clicking the toggle in prompt state triggers RequestNotifyPermission synchronously.
	if err := tt.Click(locales.SettingsNotifyTitle()); err != nil {
		t.Fatalf("click notify toggle: %v", err)
	}
	tt.Frame()
	if requests != 1 || pendingDone == nil {
		t.Fatalf("requests = %d, pendingDone = %v, want 1 request", requests, pendingDone != nil)
	}
	if a.Settings.Notify {
		t.Fatal("Notify enabled before browser granted permission")
	}

	// Granting permission enables Notify and updates help text with 0px vertical shift.
	perm = shell.NotifyPermGranted
	pendingDone(shell.NotifyPermGranted)
	tt.Frame()
	if !a.Settings.Notify || act.applied == nil || !act.applied.Notify {
		t.Fatalf("expected Notify=true saved after grant; settings=%v applied=%+v", a.Settings.Notify, act.applied)
	}
	helpGrantedRect, ok := tt.Find(locales.SettingsNotifyWebGrantedHelp())
	if !ok {
		t.Fatalf("expected granted help after authorization: %q", tt.Texts())
	}
	if helpGrantedRect.Y != helpPromptRect.Y || helpGrantedRect.H != helpPromptRect.H {
		t.Fatalf("geometry jitter on prompt->granted: prompt=(y=%.1f,h=%.1f) granted=(y=%.1f,h=%.1f)",
			helpPromptRect.Y, helpPromptRect.H, helpGrantedRect.Y, helpGrantedRect.H)
	}

	// Toggling off when already granted persists Notify=false without re-prompting.
	if err := tt.Click(locales.SettingsNotifyTitle()); err != nil {
		t.Fatalf("click notify toggle off: %v", err)
	}
	tt.Frame()
	if a.Settings.Notify || requests != 1 {
		t.Fatalf("toggling off failed: Notify=%v requests=%d", a.Settings.Notify, requests)
	}

	// Toggling back on when granted skips permission prompt.
	if err := tt.Click(locales.SettingsNotifyTitle()); err != nil {
		t.Fatalf("click notify toggle back on: %v", err)
	}
	tt.Frame()
	if !a.Settings.Notify || requests != 1 {
		t.Fatalf("toggling back on re-prompted or failed: Notify=%v requests=%d", a.Settings.Notify, requests)
	}

	// Denial flow from prompt keeps Notify=false without persisting an explicit opt-out.
	perm = shell.NotifyPermPrompt
	a.Settings.Notify = false
	act.applied = nil
	pendingDone = nil
	a.Sync()
	tt.Frame()
	if err := tt.Click(locales.SettingsNotifyTitle()); err != nil {
		t.Fatalf("click notify toggle for denial: %v", err)
	}
	tt.Frame()
	if requests != 2 || pendingDone == nil {
		t.Fatalf("expected second prompt request, got requests=%d", requests)
	}
	perm = shell.NotifyPermDenied
	pendingDone(shell.NotifyPermDenied)
	tt.Frame()
	if a.Settings.Notify {
		t.Fatal("Notify enabled after browser denied permission")
	}
	if act.applied != nil {
		t.Fatalf("permission denial unexpectedly called ApplySettings(%+v)", act.applied)
	}

	// Denied, insecure, and unsupported states show their specific help lines with 0px shift.
	for _, tc := range []struct {
		p    shell.NotifyPermission
		help string
	}{
		{shell.NotifyPermDenied, locales.SettingsNotifyWebDeniedHelp()},
		{shell.NotifyPermInsecure, locales.SettingsNotifyWebInsecureHelp()},
		{shell.NotifyPermUnsupported, locales.SettingsNotifyWebUnsupportedHelp()},
	} {
		perm = tc.p
		a.Sync()
		tt.Frame()
		r, ok := tt.Find(tc.help)
		if !ok {
			t.Fatalf("perm %v: expected help %q in %q", tc.p, tc.help, tt.Texts())
		}
		if r.Y != helpPromptRect.Y || r.H != helpPromptRect.H {
			t.Fatalf("perm %v geometry jitter: got (y=%.1f,h=%.1f), want (y=%.1f,h=%.1f)",
				tc.p, r.Y, r.H, helpPromptRect.Y, helpPromptRect.H)
		}
	}
}

func TestSettingsCoverRowsFollowOutputs(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, until := demoApp(t)
	a.GoSettings("lyrics_artwork")
	tt := stillTester(a.View, 1280, 1400)
	defer tt.Close()
	tt.Frame()
	until(func() bool { return a.Store.Config.Values != nil })
	settle := func() {
		t.Helper()
		for range 6 {
			tt.Frame()
		}
	}
	settle()
	control := func(role ui.AccessRole, name string) ui.Rect {
		t.Helper()
		el, ok := tt.AccessByRole(role, name)
		if !ok || el.Offscreen || el.Disabled {
			t.Fatalf("missing active %s control: %v", name, el.Bounds)
		}
		return el.Bounds
	}
	change := func(label, key, want string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		until(func() bool { return !a.Store.Config.Saving[key] && uikit.ValueText(a.Store.Config.Value(key)) == want })
		settle()
	}
	// The editor and chevron share a one-pixel border. Measure both hit
	// targets to recover the outline, which must match the format menu.
	comboBounds := func(name string) ui.Rect {
		t.Helper()
		input := control(ui.RoleComboBox, name)
		button := control(ui.RolePopUpButton, name)
		if input.Y != button.Y || input.H != button.H || input.X+input.W > button.X {
			t.Fatalf("%s: editor %v and arrow %v must be side by side", name, input, button)
		}
		return ui.Rect{X: input.X - 1, Y: input.Y - 1, W: button.X + button.W - input.X + 2, H: input.H + 2}
	}
	size := comboBounds(locales.FieldCoverSizeLabel())
	format := control(ui.RolePopUpButton, locales.FieldCoverFormatLabel())
	embed := control(ui.RoleSwitch, locales.FieldEmbedCoverLabel())
	child := comboBounds(locales.FieldEmbedCoverSizeLabel())
	if size.Y >= format.Y || format.Y >= embed.Y || embed.Y >= child.Y || size.X != format.X || size.X != child.X || size.W != format.W || size.H != format.H || child.W != size.W || child.H != size.H {
		t.Fatalf("cover fields are not a vertical list: size=%v format=%v embed=%v override=%v", size, format, embed, child)
	}
	// A menu that stops one pixel inside the control exposes a sliver
	// of the switch below it. Check both a split and an ordinary trigger.
	for _, label := range []string{locales.FieldCoverSizeLabel(), locales.FieldCoverFormatLabel()} {
		tt.ClickAt(control(ui.RolePopUpButton, label).Center())
		panel := control(ui.RoleList, "")
		if panel.X >= size.X || panel.X+panel.W <= embed.X+embed.W || panel.Y >= embed.Y || panel.Y+panel.H <= embed.Y+embed.H {
			t.Errorf("%s menu %v should overhang field %v and cover switch %v", label, panel, size, embed)
		}
		tt.Key(0, ui.KeyEscape)
	}
	last := embed
	for _, label := range []string{locales.FieldSaveAlbumCoverLabel(), locales.FieldSaveArtistCoverLabel(), locales.FieldSavePlaylistCoverLabel()} {
		sw := control(ui.RoleSwitch, label)
		if sw.X != embed.X || sw.Y <= last.Y {
			t.Fatalf("%s not in the same action column: %v after %v", label, sw, last)
		}
		last = sw
	}
	tt.ClickAt(control(ui.RolePopUpButton, locales.FieldCoverSizeLabel()).Center())
	tt.Frame()
	change(locales.FieldOptCoverSizeOriginal(), "download.cover_size", "original")
	if node, ok := tt.AccessByRole(ui.RoleComboBox, locales.FieldCoverSizeLabel()); !ok || node.Value != locales.FieldOptCoverSizeOriginal() {
		t.Fatalf("original cover_size display = %+v (ok=%v), want %q", node, ok, locales.FieldOptCoverSizeOriginal())
	}
	if err := tt.Click(locales.FieldCoverFormatLabel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	change("JPEG 100% (.jpg)", "download.cover_format", "jpg-100")
	if err := tt.Click(locales.FieldEmbedCoverFormatLabel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	change("PNG (.png)", "download.embed_cover_format", "png")
	change(locales.FieldEmbedCoverLabel(), "download.embed_cover", "false")
	for _, label := range []string{locales.FieldEmbedCoverSizeLabel(), locales.FieldEmbedCoverFormatLabel()} {
		if _, ok := tt.AccessByRole(ui.RolePopUpButton, label); ok {
			t.Errorf("%s remains accessible with embedding off", label)
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleComboBox, locales.FieldEmbedCoverSizeLabel()); ok {
		t.Error("embedded size is still editable with embedding off")
	}
	if after := control(ui.RoleSwitch, locales.FieldEmbedCoverLabel()); after != embed {
		t.Fatalf("embedding switch moved: %v -> %v", embed, after)
	}
	change(locales.FieldEmbedCoverLabel(), "download.embed_cover", "true")
	control(ui.RolePopUpButton, locales.FieldEmbedCoverFormatLabel())
	if got := uikit.ValueText(a.Store.Config.Value("download.embed_cover_format")); got != "png" {
		t.Fatalf("hiding embedding controls lost the override: %q", got)
	}
	quality := func(want bool) {
		t.Helper()
		_, visible := tt.AccessByRole(ui.RolePopUpButton, locales.FieldMotionCoverQualityLabel())
		if visible != want {
			t.Errorf("quality control should be visible=%v for %v", want, a.Store.Config.Value("download.motion_cover_files"))
		}
	}
	quality(false)
	change(locales.FieldOptMotionSquare(), "download.motion_cover_files", "[square]")
	quality(true)
	change(locales.FieldOptMotionTall(), "download.motion_cover_files", "[square tall]")
	change(locales.FieldOptMotionSquare(), "download.motion_cover_files", "[tall]")
	quality(true)
	change(locales.FieldOptMotionTall(), "download.motion_cover_files", "[]")
	quality(false)
	change(locales.FieldOptMotionTall(), "download.motion_cover_files", "[tall]")
	// catalog.motion_artwork_enabled is a server config key and belongs under
	// server Lyrics & artwork -> Motion, not client-local This app -> General.
	control(ui.RoleSwitch, locales.FieldMotionArtworkLabel())
	change(locales.FieldMotionArtworkLabel(), "catalog.motion_artwork_enabled", "false")
	if !slices.Equal(uikit.Strs(a.Store.Config.Value("download.motion_cover_files")), []string{"tall"}) {
		t.Fatal("motion artwork switch changed the saved video selection")
	}
	a.GoSettings("appearance")
	settle()
	if sw, ok := tt.AccessByRole(ui.RoleSwitch, locales.FieldMotionArtworkLabel()); ok && !sw.Offscreen {
		t.Fatal("server catalog.motion_artwork_enabled should not live in This app -> General")
	}
}

func TestSettingsEditablePresetRestoresLabelAndDraft(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Store.Config.Values = map[string]any{
		"catalog":  map[string]any{"default_storefront": "jp", "language": "ja-JP"},
		"download": map[string]any{"disc_folder_format": "CD{DiscNumber:02d}", "embed_cover": true, "embed_cover_size": ""},
	}
	for _, tc := range []struct{ section, key, raw, draft string }{
		{"account", "catalog.default_storefront", "jp", "de"},
		{"account", "catalog.language", "ja-JP", "ko-KR"},
		{"files", "download.disc_folder_format", "CD{DiscNumber:02d}", "Disc-{DiscNumber}"},
		{"lyrics_artwork", "download.embed_cover_size", "", "1250"},
	} {
		f := fieldsByKey(fieldsOf(tc.section))[tc.key]
		tt := stillTester(func() { a.fieldRow(f) }, 680, 360)
		control := func() ui.AccessInfo { return comboPart(t, tt, ui.RoleComboBox, f.Label()) }
		original := control()
		tt.ClickAt(original.Bounds.Center())
		if got := control().Value; got != tc.raw {
			t.Fatalf("%s: editing %q instead of %q", tc.key, got, tc.raw)
		}
		tt.Type(tc.draft)
		a.Sync()
		tt.Frame()
		if got := control().Value; got != tc.draft {
			t.Fatalf("%s: draft after refresh is %q", tc.key, got)
		}
		tt.Key(0, ui.KeyEscape)
		if got := control(); got.Value != original.Value || got.Bounds != original.Bounds || got.Focused {
			t.Fatalf("%s: Escape did not restore %q in place: %+v", tc.key, original.Value, got)
		}
		tt.Close()
	}
}

func TestLocalAccountGatingInRemoteOnlyMode(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p
	a.Store.Config.Values = map[string]any{
		"download": map[string]any{
			"quality_priority":       []any{"alac", "aac", "aac-classic"},
			"radio_duration_seconds": float64(30),
		},
		"library_sync":  map[string]any{"enabled": false, "interval_minutes": float64(15)},
		"apple_library": map[string]any{"sync_interval_minutes": float64(30), "full_sync_hours": float64(24)},
	}
	// Mount Settings before wrapper/account status arrives (real async startup
	// order): initial frame must not freeze gating at false once Wrapper lands.
	a.GoSettings("playback")
	tt := stillTester(a.View, 1280, 5600)
	defer tt.Close()
	tt.Frame()

	a.Store.Server.Read = time.Now()
	a.Store.Server.Accounts = []client.Account{}
	a.Store.Server.Wrapper = &client.WrapperStatus{
		Ready:    true,
		LoggedIn: true,
		Remote:   &client.RemoteWrapperStatus{Configured: true, Active: true, Ready: true, Regions: []string{"jp"}},
	}
	a.Sync()
	tt.Frame()

	byKey := map[string]*configField{}
	for i := range configFields {
		byKey[configFields[i].key] = &configFields[i]
	}
	for _, key := range []string{
		"library_sync.enabled",
		"library_sync.interval_minutes",
		"apple_library.sync_interval_minutes",
		"apple_library.full_sync_hours",
		"download.radio_duration_seconds",
	} {
		if !a.fieldOff(byKey[key]) {
			t.Fatalf("%s: expected disabled in remote-only mode", key)
		}
	}
	hist, ok := tt.AccessByRole(ui.RoleSwitch, locales.PlayerHistory())
	if !ok || !hist.Disabled {
		t.Fatalf("player history switch = %+v (ok=%v), want disabled", hist, ok)
	}
	if !tt.HasText(locales.SettingsRequiresLocalAccount()) {
		t.Fatalf("missing local-account requirement copy %q", locales.SettingsRequiresLocalAccount())
	}
	if !tt.HasText(locales.FieldLocalAccountOnly()) {
		t.Fatalf("missing AAC Classic local-account-only caption %q", locales.FieldLocalAccountOnly())
	}

	// Once a local Apple account signs in, all four surfaces unlock in place.
	a.Store.Server.Accounts = []client.Account{{ID: "jp-main", Region: "jp"}}
	a.sig.revServer.Set(a.sig.revServer.Peek() + 1)
	a.Sync()
	tt.Frame()

	if a.fieldOff(byKey["library_sync.enabled"]) || a.fieldOff(byKey["download.radio_duration_seconds"]) {
		t.Fatal("expected library_sync and radio_duration to unlock once a local account is signed in")
	}
	hist, ok = tt.AccessByRole(ui.RoleSwitch, locales.PlayerHistory())
	if !ok || hist.Disabled {
		t.Fatalf("player history switch after local login = %+v (ok=%v), want enabled", hist, ok)
	}
	if tt.HasText(locales.FieldLocalAccountOnly()) {
		t.Fatal("AAC Classic local-account-only caption remained visible after local login")
	}
}

func TestIntegrityRemoteALACRepairProgressiveRevealAndAlbumAction(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.GoSettings("quality")
	a.Store.Server.Read = time.Now()
	a.Store.Config.Values = map[string]any{
		"download": map[string]any{
			"check_integrity":            true,
			"alac_escape_repair":         "end_only",
			"alac_repair_remote_enabled": false,
			"alac_repair_remote_url":     "",
			"alac_repair_remote_token":   "",
			"alac_repair_remote_mark":    "repaired",
		},
	}
	a.sig.revConfig.Set(a.sig.revConfig.Peek() + 1)

	tt := stillTester(a.View, 1280, 1400)
	defer tt.Close()
	tt.Frame()

	// When remote repair is disabled, the nested URL / Token / Fallback / Mark rows stay hidden.
	if tt.HasText(locales.FieldALACRepairRemoteURLLabel()) {
		t.Fatalf("remote repair URL row visible while remote mode is off: %q", tt.Texts())
	}
	if tt.HasText(locales.FieldALACRepairFallbackLabel()) {
		t.Fatalf("remote repair fallback row visible while remote mode is off: %q", tt.Texts())
	}
	if tt.HasText(locales.FieldALACRepairMarkLabel()) {
		t.Fatalf("remote repair mark row visible while remote mode is off: %q", tt.Texts())
	}

	// Enabling remote repair reveals the 2nd-level nested rows in place.
	a.Store.Config.Values["download"].(map[string]any)["alac_repair_remote_enabled"] = true
	a.Store.Config.Values["download"].(map[string]any)["alac_repair_remote_url"] = "https://repair.example.com"
	a.sig.revConfig.Set(a.sig.revConfig.Peek() + 1)
	a.Sync()
	tt.Frame()

	if !tt.HasText(locales.FieldALACRepairRemoteURLLabel()) {
		t.Fatalf("remote repair URL row missing when remote mode is enabled: %q", tt.Texts())
	}
	if !tt.HasText(locales.FieldALACRepairRemoteTokenLabel()) {
		t.Fatalf("remote repair token row missing when remote mode is enabled: %q", tt.Texts())
	}
	if !tt.HasText(locales.FieldALACRepairFallbackLabel()) {
		t.Fatalf("remote repair fallback row missing when remote mode is enabled: %q", tt.Texts())
	}
	if !tt.HasText(locales.FieldALACRepairMarkLabel()) {
		t.Fatalf("remote repair mark row missing when remote mode is enabled: %q", tt.Texts())
	}
	if !a.alacRemoteRepairActive() {
		t.Fatal("expected alacRemoteRepairActive() == true when enabled + URL set")
	}

	// Turning off check_integrity disables remote repair activity.
	a.Store.Config.Values["download"].(map[string]any)["check_integrity"] = false
	a.Sync()
	if a.alacRemoteRepairActive() {
		t.Fatal("expected alacRemoteRepairActive() == false when check_integrity is off")
	}
}
