package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/region"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

func TestCommit3ShortViewportMigrationFooterPinned(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	for _, toolID := range []string{client.UpgradeToolFaststartM4A, client.UpgradeToolALACRepair} {
		a, _ := newTestApp(remoteSettings())
		a.Store.Upgrades = store.UpgradesState{
			Loaded: true,
			Tools: []client.UpgradeTool{{
				ID:    toolID,
				State: client.UpgradeStateIdle,
				Probe: &client.UpgradeProbeSummary{Scanned: 12, Actionable: 4, Scope: client.UpgradeScopeDB},
			}},
		}
		a.OpenUpgradeToolGuide(toolID, false)

		tt := ui.NewTester(a.View, 1280, 560)
		tt.Frame()
		tt.Frame()

		nextBtn, ok := tt.AccessByRole(ui.RoleButton, locales.UpgradeStepNext())
		if !ok || nextBtn.Offscreen {
			tt.Close()
			t.Fatalf("%s at 1280x560: primary footer button %q missing or offscreen: %+v", toolID, locales.UpgradeStepNext(), nextBtn)
		}
		if nextBtn.Bounds.Y+nextBtn.Bounds.H > 560.5 {
			tt.Close()
			t.Fatalf("%s at 1280x560: footer button clipped past y=560: %+v", toolID, nextBtn.Bounds)
		}
		tt.Close()
	}
}

func TestCommit3ShortViewportMiniQueueDoesNotCoverNav(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.Player = NewPlayback()
	a.Player.order.Set([]listening.Track{
		{Entry: "e1", ID: "1", Title: "Track One", Artist: "Artist"},
		{Entry: "e2", ID: "2", Title: "Track Two", Artist: "Artist"},
		{Entry: "e3", ID: "3", Title: "Track Three", Artist: "Artist"},
		{Entry: "e4", ID: "4", Title: "Track Four", Artist: "Artist"},
		{Entry: "e5", ID: "5", Title: "Track Five", Artist: "Artist"},
	})
	a.Player.Update(listening.Status{ID: "1", Playing: true, Index: 0, Duration: 180 * time.Second})
	// Add an active job card to create the triple-card short sidebar stack.
	a.Store.Jobs = []*store.Job{{Job: domain.Job{ID: "j1", Title: "Downloading Album", Status: domain.JobRunning}}}
	a.SyncStore()

	tt := ui.NewTester(a.View, 1280, 560)
	t.Cleanup(tt.Close)
	tt.Frame()

	settingsBtn, ok := tt.AccessByRole(ui.RoleButton, locales.NavSettings())
	if !ok || settingsBtn.Offscreen {
		t.Fatalf("settings nav button missing at 1280x560: %+v", settingsBtn)
	}
	if err := tt.Click(locales.PlayerQueue()); err != nil {
		t.Fatalf("click sidebar queue button: %v", err)
	}
	tt.Frame()
	tt.Frame()

	queuePanel, ok := tt.Find("Track One")
	if !ok {
		t.Fatal("mini queue popover did not render Track One")
	}
	// Popover must not overlap the Settings navigation button inside the sidebar.
	if queuePanel.X < settingsBtn.Bounds.X+settingsBtn.Bounds.W &&
		queuePanel.X+queuePanel.W > settingsBtn.Bounds.X &&
		queuePanel.Y < settingsBtn.Bounds.Y+settingsBtn.Bounds.H &&
		queuePanel.Y+queuePanel.H > settingsBtn.Bounds.Y {
		t.Fatalf("mini queue popover %v overlaps Settings nav %v at 560px height", queuePanel, settingsBtn.Bounds)
	}
}

func TestCommit3SidebarCollapseSyncPageWidthAndImmediateTitlePlayer(t *testing.T) {
	// Serial: SetLocale overrides process-wide catalog state.

	a, run := demoApp(t)
	run(func() bool { return a.Store.Loaded })
	a.PageMotion = true
	a.Player = NewPlayback()
	a.Player.order.Set([]listening.Track{{Entry: "e1", ID: "1", Title: "Now Playing", Artist: "Artist"}})
	a.Player.Update(listening.Status{ID: "1", Playing: true, Index: 0, Duration: 180 * time.Second})
	a.GoSettings("appearance")

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	startW := a.pageWidth()
	if abs32(startW-(1280-sidebarWidth)) > 1 {
		t.Fatalf("initial pageWidth = %.1f, want %.1f", startW, float32(1280-sidebarWidth))
	}

	if err := tt.Click(locales.SidebarHide()); err != nil {
		t.Fatalf("click hide sidebar: %v", err)
	}
	prevW := startW
	sawMidWidth := false
	for step := range 25 {
		tt.Advance(16 * time.Millisecond)
		pw := a.pageWidth()
		if pw < prevW-0.5 {
			t.Fatalf("step %d: pageWidth regressed from %.1f to %.1f", step, prevW, pw)
		}
		if pw > startW+10 && pw < 1280-10 {
			sawMidWidth = true
		}
		prevW = pw
		// On the very first collapse frame, the titlebar mini-player must mount
		// immediately while the sidebar starts sliding away (dyn_01).
		if step == 0 {
			foundTitlePlayer := false
			for _, n := range tt.AccessAll() {
				if n.Role == ui.RoleButton && n.Name == locales.PlayerNow() && n.Bounds.W > 0 && n.Bounds.H > 0 && n.Bounds.Y < 64 {
					foundTitlePlayer = true
					break
				}
			}
			if !foundTitlePlayer {
				t.Fatalf("step 0: titlebar mini-player did not mount immediately on sidebar collapse start")
			}
		}
	}
	if !sawMidWidth {
		t.Fatalf("expected pageWidth to animate smoothly during sidebar collapse, only saw %.1f -> %.1f", startW, prevW)
	}
	if abs32(prevW-1280) > 1 {
		t.Fatalf("settled pageWidth = %.1f, want 1280", prevW)
	}

	// Switching UI locale must clear stale pre-formatted plain toasts immediately.
	a.Store.ShowNotice("English only toast", false)
	a.SyncStore()
	tt.Frame()
	if !tt.HasText("English only toast") {
		t.Fatal("plain toast did not show")
	}
	t.Cleanup(func() { tt.SetLocale("") })
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if tt.HasText("English only toast") {
		t.Fatal("stale pre-formatted English toast lingered after switching locale to zh-Hans")
	}
}

func TestCommit3DesktopSearchCapsuleConcentricSymmetry(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.Store.SetOmniText("Yorushika")
	a.SyncStore()

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	// Find the outer search box via a.field's vertical bounds + clear button.
	clrBtn, okClr := tt.AccessByRole(ui.RoleButton, locales.HomeClearField())
	if !okClr || a.field == nil || !a.field.Valid() {
		t.Fatalf("missing search capsule elements: clear=%v field=%v", okClr, a.field != nil)
	}
	clr := clrBtn.Bounds
	wantSize := float32(fieldHeight - 2*padField - 2)
	if abs32(clr.W-wantSize) > 0.5 || abs32(clr.H-wantSize) > 0.5 {
		t.Errorf("right clear button size = %.1fx%.1f, want %.1fx%.1f", clr.W, clr.H, wantSize, wantSize)
	}
	// Verify field icon well & clear button share exact 46x46 concentric bounds
	// inside the 64px outer box (9px top/bottom/left/right inset).
	fieldR := a.field.Bounds()
	boxTop := clr.Y - (padField + 1)
	boxBot := clr.Y + clr.H + (padField + 1)
	if abs32((boxBot-boxTop)-fieldHeight) > 0.5 {
		t.Errorf("reconstructed outer height = %.1f, want %.1f (clr=%v field=%v)", boxBot-boxTop, float32(fieldHeight), clr, fieldR)
	}
	fieldCenterY := fieldR.Y + fieldR.H/2
	clrCenterY := clr.Y + clr.H/2
	if abs32(fieldCenterY-clrCenterY) > 1.5 {
		t.Errorf("text field center Y (%.1f) misaligned with concentric clear button center Y (%.1f)", fieldCenterY, clrCenterY)
	}
}

func TestCommit3DetailMetricsCJKTopAligned(t *testing.T) {
	// Serial: SetLocale overrides process-wide catalog state.

	a, _ := newTestApp(remoteSettings())
	hit := client.SearchHit{
		Type: "album", ID: "alb-cjk-1", Name: "Test Album", ArtistName: "Artist",
		URL: "https://music.apple.com/cn/album/test/alb-cjk-1", TrackCount: 12,
	}
	a.OpenAlbum(hit)
	a.Store.Search.Album.Status = store.SearchReady
	a.Store.Search.Album.Album = client.Album{
		ID: hit.ID, Title: hit.Name, ArtistName: hit.ArtistName,
		ReleaseDate: "2025-05-01", Genre: "国际流行", TrackCount: 12,
		Tracks: []client.AlbumTrack{{ID: "t1", DiscNumber: 1, TrackNumber: 1, Name: "Song", DurationMS: 210_000}},
	}
	a.SyncStore()

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	t.Cleanup(func() { tt.SetLocale("") })
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	var ys []float32
	for _, lbl := range []string{
		locales.AlbumFigureTracks(),
		locales.AlbumFigureLength(),
		locales.AlbumFigureReleased(),
		locales.AlbumFigureGenre(),
	} {
		if r, ok := tt.Find(lbl); ok {
			ys = append(ys, r.Y)
		}
	}
	if len(ys) < 3 {
		t.Fatalf("expected at least 3 album metric labels, found %d", len(ys))
	}
	for i := 1; i < len(ys); i++ {
		if abs32(ys[i]-ys[0]) > 0.5 {
			t.Errorf("album metric label %d drifted vertically: y=%.2f vs y0=%.2f", i, ys[i], ys[0])
		}
	}
}

func TestCommit3JapaneseMVFilterInputUntruncated(t *testing.T) {
	// Serial: SetLocale overrides process-wide catalog state.

	a, run := demoApp(t)
	run(func() bool { return a.Store.Loaded })
	a.Go(ScreenLibrary)
	a.Store.Library.AppleKind = "music-videos"
	a.SyncStore()

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	t.Cleanup(func() { tt.SetLocale("") })
	tt.SetLocale("ja")
	tt.Frame()
	tt.Frame()

	ph := locales.LibraryFilterMusicVideos()
	inp, ok := tt.AccessByRole(ui.RoleTextField, ph)
	if !ok {
		t.Fatalf("Japanese MV filter input %q not found", ph)
	}
	textW := ui.ShapeText(ph, style.Of(style.FontSize(12.5), style.SingleLine(true)), 0).Width
	if inp.Bounds.W < textW {
		t.Fatalf("Japanese MV filter input too narrow: input.W=%.1f < placeholder %q width=%.1f", inp.Bounds.W, ph, textW)
	}
}

func TestCommit3RestartBarDockedNoOverlapAndLocalizedSeparator(t *testing.T) {
	// Serial: SetLocale overrides process-wide catalog state.

	a, _ := newTestApp(remoteSettings())
	a.Store.Server.Read = time.Now()
	a.Store.AutoRestart = false
	a.Store.Config.PendingRestart = []string{"download.max_concurrent_jobs", "download.max_concurrent_tracks"}
	a.GoSettings("jobs")
	a.SyncStore()

	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	t.Cleanup(func() { tt.SetLocale("") })
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	restartBtn, ok := tt.AccessByRole(ui.RoleButton, locales.ActionRestart())
	if !ok {
		t.Fatal("restart button not found")
	}
	laneTop := restartBtn.Bounds.Y - 15 // button sits inside 44px bar with 8px top lane pad + 7px bar pad
	// Check localized Chinese separator "、" (not ASCII ", ").
	joined := strings.Join(tt.Texts(), "\n")
	if strings.Contains(joined, ", ") && strings.Contains(joined, "重启后端") {
		for _, txt := range tt.Texts() {
			if strings.Contains(txt, "重启后端") && strings.Contains(txt, ", ") {
				t.Errorf("Chinese restart bar still uses ASCII comma: %q", txt)
			}
		}
	}
	if !strings.Contains(joined, "、") {
		t.Errorf("Chinese restart bar missing localized separator '、'")
	}

	// Scroll viewport must end at or above the docked restart bar (strictly non-overlapping).
	var scrollY, scrollH float32
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleScroll && n.Bounds.W > 300 && n.Bounds.H > 0 {
			scrollY, scrollH = n.Bounds.Y, n.Bounds.H
			break
		}
	}
	if scrollH <= 0 {
		t.Fatal("settings content scroll pane not found")
	}
	if scrollY+scrollH > laneTop+1.5 {
		t.Fatalf("settings scroll pane (y=%.1f..%.1f) overlaps docked restart bar (laneTop=%.1f btn=%v)", scrollY, scrollY+scrollH, laneTop, restartBtn.Bounds)
	}
}

func TestCommit3PhoneLibraryRegionUnclipped(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// 390x844 phone Library keeps region pill fully inside viewport (no right clip).
	a, _ := newTestApp(remoteSettings())
	a.Store.Library.AppleSync = &client.AppleLibraryStatus{
		Accounts: []client.AppleLibraryAccountStatus{
			{AccountID: "jp", Name: "JP Account", Region: "jp", Default: true, Enabled: true, Available: true, State: "ready"},
			{AccountID: "us", Name: "US Account", Region: "us", Enabled: true, Available: true, State: "ready"},
		},
	}
	a.Store.Library.AppleStatus = store.SearchReady
	a.Go(ScreenLibrary)
	a.SyncStore()

	tt := ui.NewTester(a.View, 390, 844)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	jpPill, ok := tt.Find(region.Name("jp"))
	if !ok {
		t.Fatalf("phone 390x844: library region pill %q not rendered", region.Name("jp"))
	}
	if jpPill.X < 0 || jpPill.X+jpPill.W > 390.5 {
		t.Fatalf("phone 390x844: library region pill clipped outside [0, 390]: %v", jpPill)
	}
}
