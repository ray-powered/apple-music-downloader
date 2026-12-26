package ui

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/updater"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

func mustFindY(t *testing.T, tt *ui.Tester, text string) float32 {
	t.Helper()
	r, ok := tt.Find(text)
	if !ok {
		t.Fatalf("missing %q in %q", text, tt.Texts())
	}
	return r.Y
}

// assertSmoothGlideFn steps through a reveal/collapse transition frame by frame
// (16ms per Frame) and verifies that measure() glides monotonically between
// startV and endV rather than snapping to endV on the first frame.
func assertSmoothGlideFn(t *testing.T, tt *ui.Tester, measure func() float32, startV, endV float32, label string) {
	t.Helper()
	delta := endV - startV
	if abs32(delta) < 10 {
		t.Fatalf("%s: expected noticeable shift (>=10px), got %.1f -> %.1f", label, startV, endV)
	}

	var ys []float32
	var midCount int
	for range 20 {
		tt.Frame()
		y := measure()
		ys = append(ys, y)
		lo, hi := min(startV, endV), max(startV, endV)
		if y > lo+1 && y < hi-1 {
			midCount++
		}
	}
	if midCount < 5 {
		t.Fatalf("%s: snapped instead of gliding smoothly (start=%.1f end=%.1f samples=%v)", label, startV, endV, ys)
	}
	for i := 1; i < len(ys); i++ {
		if delta > 0 && ys[i] < ys[i-1]-0.5 {
			t.Errorf("%s: moved backward during expand: %v", label, ys)
			break
		}
		if delta < 0 && ys[i] > ys[i-1]+0.5 {
			t.Errorf("%s: moved backward during collapse: %v", label, ys)
			break
		}
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if got := measure(); abs32(got-endV) > 0.75 {
		t.Fatalf("%s: settled at %.2f, want %.2f", label, got, endV)
	}
}

func assertSmoothGlide(t *testing.T, tt *ui.Tester, targetText string, startY, endY float32, label string) {
	t.Helper()
	assertSmoothGlideFn(t, tt, func() float32 { return mustFindY(t, tt, targetText) }, startY, endY, label)
}

func TestLibrarySyncBannerCollapsesSmoothly(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.PageMotion = true
	now := time.Now()
	s := a.Store
	s.Loaded = true
	s.Conn.Phase = client.Live
	s.Server.Accounts = []client.Account{{ID: "cn", Name: "cn@example.com", Region: "cn", Default: true, Enabled: true, State: client.AccountActive, AppleLibrary: true}}
	s.Library.AppleKind = "albums"
	s.Library.AppleAccount = "cn"
	s.Library.AppleStatus = store.SearchReady
	s.Library.Apple = client.AppleLibraryPage{
		Kind:  "albums",
		Total: 1,
		Items: []domain.AppleLibraryItem{{
			Kind: "albums", ID: "l.1", CatalogID: "1",
			URL: "https://music.apple.com/cn/album/x/1", Name: "Smooth Album", ArtistName: "Artist",
		}},
	}
	s.Library.AppleSync = &client.AppleLibraryStatus{
		Accounts: []client.AppleLibraryAccountStatus{{
			AccountID: "cn", Name: "cn@example.com", Region: "cn",
			Default: true, Enabled: true, Available: true, State: "idle",
			LastSync: &client.AppleLibraryRun{ID: "r0", FinishedAt: &now, OK: true},
		}},
	}

	a.Go(ScreenLibrary)
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Frame()

	restY := mustFindY(t, tt, "Smooth Album")

	// Start syncing: banner should expand smoothly and push the album grid down.
	s.Library.AppleSync.Accounts[0].State = "running"
	s.Library.AppleSync.Accounts[0].Current = &client.AppleLibraryProgress{
		ID: "r1", Mode: "full", Phase: "lists", Kind: "albums",
		ItemsRead: map[string]int{"albums": 10}, Totals: map[string]int{"albums": 20},
	}
	a.Sync()
	tt.Frame()

	// Sample halfway during expand before advancing to full rest.
	tt.Advance(48 * time.Millisecond)
	midInY := mustFindY(t, tt, "Smooth Album")
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	expandedY := mustFindY(t, tt, "Smooth Album")
	if expandedY <= restY+20 {
		t.Fatalf("sync banner did not shift album grid down: restY=%.1f expandedY=%.1f", restY, expandedY)
	}
	if midInY <= restY+1 || midInY >= expandedY-1 {
		t.Fatalf("sync banner expand snapped instead of gliding: rest=%.1f mid=%.1f expanded=%.1f", restY, midInY, expandedY)
	}

	// Finish syncing: banner should collapse smoothly, remain visibly painted
	// while collapsing (not blanked out), glide the album grid back up to restY,
	// and finish cleanly at restY.
	done := now.Add(2 * time.Second)
	s.Library.AppleSync.Accounts[0].State = "idle"
	s.Library.AppleSync.Accounts[0].Current = nil
	s.Library.AppleSync.Accounts[0].LastSync = &client.AppleLibraryRun{ID: "r1", FinishedAt: &done, OK: true}
	a.Sync()
	tt.Frame()

	assertSmoothGlide(t, tt, "Smooth Album", expandedY, restY, "library sync banner collapse")

	if tt.HasText("Syncing library") {
		t.Fatalf("sync banner lingered after collapse finished: %q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("Untracked diagnostics: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("OwnedWrites diagnostics: %v", w)
	}
	if st := tt.StaticEffects(); len(st) > 0 {
		t.Errorf("StaticEffects diagnostics: %v", st)
	}
}

func TestOfflineBannerCollapsesSmoothly(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.PageMotion = true
	s := a.Store
	s.Loaded = true
	s.Conn.Phase = client.Live
	s.Server.Accounts = []client.Account{{ID: "cn", Region: "cn", Default: true, Enabled: true, State: client.AccountActive, AppleLibrary: true}}
	s.Library.AppleKind = "albums"
	s.Library.AppleAccount = "cn"
	s.Library.AppleStatus = store.SearchReady
	s.Library.Apple = client.AppleLibraryPage{
		Kind:  "albums",
		Total: 1,
		Items: []domain.AppleLibraryItem{{Kind: "albums", ID: "l.1", CatalogID: "1", Name: "Offline Test Album"}},
	}

	a.Go(ScreenLibrary)
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Frame()
	restY := mustFindY(t, tt, "Offline Test Album")

	// Go offline -> banner expands smoothly.
	s.Conn.Phase = client.Offline
	a.Sync()
	tt.Frame()
	tt.Advance(48 * time.Millisecond)
	midInY := mustFindY(t, tt, "Offline Test Album")
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	offlineY := mustFindY(t, tt, "Offline Test Album")
	if offlineY <= restY+40 {
		t.Fatalf("offline banner did not shift content: rest=%.1f offline=%.1f", restY, offlineY)
	}
	if midInY <= restY+1 || midInY >= offlineY-1 {
		t.Fatalf("offline banner expand snapped: rest=%.1f mid=%.1f offline=%.1f", restY, midInY, offlineY)
	}

	// Reconnect -> banner collapses smoothly back to restY.
	s.Conn.Phase = client.Live
	a.Sync()
	tt.Frame()
	assertSmoothGlide(t, tt, "Offline Test Album", offlineY, restY, "offline banner collapse")
	if tt.HasText("Can’t reach server") {
		t.Fatalf("offline banner lingered after reconnect: %q", tt.Texts())
	}
}

func TestUpdatesProgressAndSkippedBannerCollapseSmoothly(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.PageMotion = true
	u := updater.New(func(fn func()) { fn(); a.Sync() }, updater.Deps{
		Enabled:        func() bool { return true },
		CurrentVersion: func() string { return "2.1.2" },
	})
	t.Cleanup(u.Close)
	u.State = updater.PhaseAvailable
	u.CanInstall = true
	u.Available = &updater.Release{Version: "2.2.0"}
	a.Updater = u
	a.GoSettings("updates")

	tt := ui.NewTester(a.View, 1280, 900)
	for range 4 {
		tt.Frame()
	}

	// Measure relative distance from the card header to the first toggle below it
	// so Settings' section-pinning scroll adjustment does not mask card expansion.
	gapBelowCard := func() float32 {
		return mustFindY(t, tt, "Check for updates automatically") - mustFindY(t, tt, "AMDL v2.1.2")
	}
	restGap := gapBelowCard()

	// 1. Download progress strip expands inside update card and collapses smoothly on completion.
	u.State = updater.PhaseDownloading
	u.Downloaded, u.Total = 2<<20, 4<<20
	a.Sync()
	tt.Frame()
	tt.Advance(64 * time.Millisecond)
	midInGap := gapBelowCard()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	dlGap := gapBelowCard()
	if dlGap <= restGap+10 {
		t.Fatalf("update progress strip did not expand card: rest=%.1f dl=%.1f", restGap, dlGap)
	}
	if midInGap <= restGap+1 || midInGap >= dlGap-1 {
		t.Fatalf("update progress strip expand snapped: rest=%.1f mid=%.1f dl=%.1f", restGap, midInGap, dlGap)
	}

	u.State = updater.PhaseReadyToRestart
	u.Installed = "2.2.0"
	a.Sync()
	tt.Frame()
	assertSmoothGlideFn(t, tt, gapBelowCard, dlGap, restGap, "update progress collapse")

	// 2. Skipped version banner expands and collapses smoothly when toggled.
	a.Settings.SkippedVersion = "2.2.0"
	a.Sync()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	skippedGap := gapBelowCard()
	if skippedGap <= restGap+20 {
		t.Fatalf("skipped banner did not shift toggles down: rest=%.1f skipped=%.1f", restGap, skippedGap)
	}

	a.Settings.SkippedVersion = ""
	a.Sync()
	tt.Frame()
	assertSmoothGlideFn(t, tt, gapBelowCard, skippedGap, restGap, "skipped version banner collapse")
}

func TestSidebarUpdateSlotCollapsesSmoothly(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.PageMotion = true
	a.Store.Loaded = true
	a.Store.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Running: 1, Total: 1},
		Downloads: []domain.Job{{
			ID: "j-1", Type: "album", Status: domain.JobRunning, Title: "Now Playing Job", TotalItems: 10,
		}},
	})
	u := updater.New(func(fn func()) { fn(); a.Sync() }, updater.Deps{
		Enabled:        func() bool { return true },
		CurrentVersion: func() string { return "2.1.2" },
	})
	t.Cleanup(u.Close)
	a.Updater = u
	a.Go(ScreenHome)

	tt := ui.NewTester(a.View, 1280, 800)
	for range 20 {
		tt.Advance(20 * time.Millisecond)
	}
	tt.Frame()

	restNowY := mustFindY(t, tt, "Now Playing Job")

	// Update prompt appears beneath nowSlot -> nowSlot glides upward smoothly.
	u.State = updater.PhaseAvailable
	u.Available = &updater.Release{Version: "2.2.0"}
	a.Sync()
	tt.Frame()
	tt.Advance(48 * time.Millisecond)
	midUpY := mustFindY(t, tt, "Now Playing Job")
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	liftedNowY := mustFindY(t, tt, "Now Playing Job")
	if liftedNowY >= restNowY-20 {
		t.Fatalf("sidebar update slot did not lift nowSlot: rest=%.1f lifted=%.1f", restNowY, liftedNowY)
	}
	if midUpY >= restNowY-1 || midUpY <= liftedNowY+1 {
		t.Fatalf("sidebar update slot expand snapped: rest=%.1f mid=%.1f lifted=%.1f", restNowY, midUpY, liftedNowY)
	}

	// Update prompt clears -> nowSlot glides back down smoothly.
	u.State = updater.PhaseUpToDate
	u.Available = nil
	a.Sync()
	tt.Frame()
	assertSmoothGlide(t, tt, "Now Playing Job", liftedNowY, restNowY, "sidebar update slot collapse")
}

func TestSyncGuideStaleCardCollapsesSmoothly(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.PageMotion = true
	s := a.Store
	s.Loaded = true
	s.Config.Values = map[string]any{"library_sync.enabled": false}
	s.Server.Accounts = []client.Account{
		{ID: "cn", Name: "cn@example.com", Region: "cn", Default: true, Enabled: true, State: client.AccountActive},
		{ID: "jp", Name: "jp@example.com", Region: "jp", Enabled: true, State: client.AccountActive},
	}
	s.Server.Sync = &client.LibrarySync{
		Accounts: []client.LibrarySyncAccount{
			{AccountID: "cn", Name: "cn@example.com", Region: "cn", AnchorSize: 0},
			{AccountID: "jp", Name: "jp@example.com", Region: "jp", AnchorSize: 12},
		},
	}
	a.GoSettings("library_sync")

	tt := ui.NewTester(a.View, 1280, 900)
	tt.Frame()

	// Open guide from master switch: only "cn" (no anchor) is selected initially.
	a.openSyncGuide(syncGuideFromMaster, "")
	tt.Frame()
	restBtnY := mustFindY(t, tt, "Enable auto-download")

	// Toggle "jp" (which has a stale anchor): warning card expands smoothly.
	if err := tt.Click("jp@example.com · Japan"); err != nil {
		t.Fatalf("click Japan toggle: %v in %q", err, tt.Texts())
	}
	tt.Frame()
	tt.Advance(48 * time.Millisecond)
	midInY := mustFindY(t, tt, "Enable auto-download")
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	expandedBtnY := mustFindY(t, tt, "Enable auto-download")
	if expandedBtnY <= restBtnY+30 {
		t.Fatalf("stale checkpoint card did not shift dialog footer: rest=%.1f expanded=%.1f", restBtnY, expandedBtnY)
	}
	if midInY <= restBtnY+1 || midInY >= expandedBtnY-1 {
		t.Fatalf("stale checkpoint card expand snapped: rest=%.1f mid=%.1f expanded=%.1f", restBtnY, midInY, expandedBtnY)
	}

	// Toggle "jp" back off: warning card collapses smoothly.
	if err := tt.Click("jp@example.com · Japan"); err != nil {
		t.Fatalf("unclick Japan toggle: %v in %q", err, tt.Texts())
	}
	assertSmoothGlide(t, tt, "Enable auto-download", expandedBtnY, restBtnY, "sync guide stale card collapse")
}

func TestRevealMotionRespectsReduceMotion(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.PageMotion = true
	now := time.Now()
	s := a.Store
	s.Loaded = true
	s.Conn.Phase = client.Live
	s.Server.Accounts = []client.Account{{ID: "cn", Region: "cn", Default: true, Enabled: true, State: client.AccountActive, AppleLibrary: true}}
	s.Library.AppleKind = "albums"
	s.Library.AppleAccount = "cn"
	s.Library.AppleStatus = store.SearchReady
	s.Library.Apple = client.AppleLibraryPage{
		Kind:  "albums",
		Total: 1,
		Items: []domain.AppleLibraryItem{{Kind: "albums", ID: "l.1", CatalogID: "1", Name: "Instant Album"}},
	}
	s.Library.AppleSync = &client.AppleLibraryStatus{
		Accounts: []client.AppleLibraryAccountStatus{{
			AccountID: "cn", Region: "cn", Default: true, Enabled: true, Available: true, State: "running",
			Current: &client.AppleLibraryProgress{ID: "r1", Mode: "full", Phase: "lists"},
		}},
	}

	a.Go(ScreenLibrary)
	tt := stillTester(a.View, 1280, 800)
	tt.Frame()
	if !tt.HasText("Syncing library") {
		t.Fatalf("expected sync banner under ReduceMotion: %q", tt.Texts())
	}

	// Clearing sync under ReduceMotion must unmount immediately with no exit ghost.
	s.Library.AppleSync.Accounts[0].State = "idle"
	s.Library.AppleSync.Accounts[0].Current = nil
	s.Library.AppleSync.Accounts[0].LastSync = &client.AppleLibraryRun{ID: "r1", FinishedAt: &now, OK: true}
	a.Sync()
	tt.Frame()
	if tt.HasText("Syncing library") {
		t.Fatalf("ReduceMotion left an exiting sync banner ghost: %q", tt.Texts())
	}
}

func TestDrawerRevealEndpointsInterruptsAndReduceMotion(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	for _, tc := range []struct {
		name                string
		setup               func(t *testing.T) (*ui.Tester, func() float32, func(bool), bool)
		minShift, maxF1Step float32
	}{
		{
			name: "cdn_optimizer_gap_and_interrupts", minShift: 30,
			setup: func(t *testing.T) (*ui.Tester, func() float32, func(bool), bool) {
				a, _ := newTestApp(remoteSettings())
				a.PageMotion, a.FlatBackdrop = true, true
				a.Store.Conn.Phase, a.Store.Server.Read = client.Live, time.Now()
				a.Store.Config.Values = map[string]any{"download": map[string]any{"media_cdn_auto": false, "media_cdn_ip": ""}}
				a.GoSettings("network")
				tt := ui.NewTester(a.View, 1280, 1200)
				t.Cleanup(tt.Close)
				for range 4 {
					tt.Frame()
				}
				return tt, func() float32 { return mustFindY(t, tt, locales.FieldCatalogProxyLabel()) }, func(open bool) {
					a.set.CdnOptOpen = open
					a.Sync()
				}, false
			},
		},
		{
			name: "accounts_phone_390_no_fallback_jump", minShift: 120, maxF1Step: 15,
			setup: func(t *testing.T) (*ui.Tester, func() float32, func(bool), bool) {
				a, tt := accountsSettings(threeAccounts()[:1])
				t.Cleanup(tt.Close)
				a.PageMotion, a.FlatBackdrop = true, true
				a.Store.Conn.Phase, a.Store.Config.Values = client.Live, map[string]any{}
				a.setMobileSettingsSection("account")
				a.Sync()
				tt.Resize(390, 900)
				for range 3 {
					tt.Frame()
				}
				return tt, func() float32 { return mustFindY(t, tt, "Catalog preferences") }, func(open bool) {
					lbl := locales.AccountCancelSignIn()
					if open {
						lbl = locales.AccountAdd()
					}
					if err := tt.Click(lbl); err != nil {
						t.Fatalf("click %q: %v", lbl, err)
					}
				}, true
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt, siblingY, setOpen, clickAdvances := tc.setup(t)
			trigger := func(open bool) {
				setOpen(open)
				if !clickAdvances {
					tt.Frame()
				}
			}
			baseY := siblingY()

			// Open: Frame 0 stays at baseY (no gap/fallback snap), glides monotonically.
			trigger(true)
			f0Y := siblingY()
			if jump := f0Y - baseY; jump > 1.0 {
				t.Fatalf("open Frame 0 jumped +%.2f DIP (%.2f -> %.2f)", jump, baseY, f0Y)
			}
			tt.Frame()
			f1Y := siblingY()
			if tc.maxF1Step > 0 && f1Y-f0Y > tc.maxF1Step {
				t.Fatalf("open Frame 1 jumped +%.2f DIP (%.2f -> %.2f)", f1Y-f0Y, f0Y, f1Y)
			}
			prevY, mid := f1Y, 0
			for range 24 {
				tt.Frame()
				curY := siblingY()
				if curY < prevY-0.5 {
					t.Fatalf("open moved backward %.2f -> %.2f", prevY, curY)
				}
				if curY > baseY+1 && curY != prevY {
					mid++
				}
				prevY = curY
			}
			if openY := siblingY(); openY-baseY < tc.minShift || mid < 3 {
				t.Fatalf("open did not glide: base=%.2f open=%.2f mid=%d", baseY, openY, mid)
			}

			// Close: glides back to baseY with zero late unmount snap.
			trigger(false)
			prevY = siblingY()
			var prevDrop float32
			decel := false
			for f := 1; f <= 24; f++ {
				tt.Frame()
				curY := siblingY()
				if curY > prevY+0.5 {
					t.Fatalf("close moved backward at f=%d: %.2f -> %.2f", f, prevY, curY)
				}
				drop := prevY - curY
				if decel && drop > prevDrop+4.0 {
					t.Fatalf("close snapped %.2f DIP on tail f=%d after %.2f DIP", drop, f, prevDrop)
				}
				if prevDrop > 0 && drop < prevDrop-0.5 {
					decel = true
				}
				prevDrop, prevY = drop, curY
			}
			if abs32(prevY-baseY) > 0.5 {
				t.Fatalf("close settled at %.2f, want %.2f", prevY, baseY)
			}

			// Mid-close reopen + ReduceMotion toggle mid-close leaves no stale ghost.
			trigger(true)
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			trigger(false)
			tt.Frame()
			tt.Frame()
			midY := siblingY()
			trigger(true)
			if revY := siblingY(); abs32(revY-midY) > 35 {
				t.Fatalf("mid-close reopen snapped %.2f -> %.2f", midY, revY)
			}
			tt.Advance(400 * time.Millisecond)
			tt.Frame()

			trigger(false)
			tt.Frame()
			tt.SetReduceMotion(true)
			tt.Frame()
			if got := siblingY(); abs32(got-baseY) > 0.5 {
				t.Fatalf("ReduceMotion mid-close did not snap: got %.2f want %.2f", got, baseY)
			}
			tt.SetReduceMotion(false)
			tt.Frame()
			if got := siblingY(); abs32(got-baseY) > 0.5 {
				t.Fatalf("re-enabling motion resurrected closed drawer ghost: got %.2f want %.2f", got, baseY)
			}
			assertZeroDiagnostics(t, tt, tc.name)
		})
	}

	// Desktop 1280px (2x HiDPI): bounded accounts curve settles with zero tail pause + jump.
	t.Run("accounts_desktop_2x_no_tail_pause", func(t *testing.T) {
		a, tt := accountsSettings(threeAccounts()[:1])
		defer tt.Close()
		a.PageMotion, a.FlatBackdrop = true, true
		a.Store.Conn.Phase, a.Store.Config.Values = client.Live, map[string]any{}
		a.Sync()
		tt.SetScale(2)
		tt.Resize(1280, 900)
		tt.Frame()
		baseY := mustFindY(t, tt, "Catalog preferences")
		if err := tt.Click(locales.AccountAdd()); err != nil {
			t.Fatal(err)
		}
		prevY, started, paused := mustFindY(t, tt, "Catalog preferences"), false, false
		for f := 1; f <= 25; f++ {
			tt.Frame()
			curY := mustFindY(t, tt, "Catalog preferences")
			if curY-prevY > 0.25 {
				if paused {
					t.Fatalf("desktop Accounts drawer jumped after pause at f=%d: %.2f -> %.2f", f, prevY, curY)
				}
				started, prevY = true, curY
			} else if started {
				paused = true
			}
		}
		if !started || prevY-baseY < 45 {
			t.Fatalf("desktop Accounts drawer did not expand: base=%.2f end=%.2f", baseY, prevY)
		}
		assertZeroDiagnostics(t, tt, "accounts-desktop-2x")
	})
}

func TestHomeLiftGlideMidFlightResizeAndInterrupts(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.PageMotion, a.FlatBackdrop, a.Screen = true, true, ScreenHome
	a.Store.Loaded, a.Store.Conn.Phase = true, client.Live
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()

	fieldY := func() float32 { return mustFindY(t, tt, locales.HomePlaceholder()) }
	center800 := fieldY()
	tt.Resize(1280, 804)
	tt.Frame()
	center804 := fieldY()
	if math.Abs(float64((center804-center800)-1.68)) > 0.5 {
		t.Fatalf("at-rest +4 DIP resize shifted %.2f, want ~1.68", center804-center800)
	}
	tt.Resize(1280, 800)
	tt.Frame()

	a.Store.SetOmniText("yoasobi")
	a.SyncStore()
	tt.Advance(350 * time.Millisecond)
	tt.Frame()
	dockedY := fieldY()

	a.Store.SetOmniText("")
	a.SyncStore()
	tt.Frame()
	tt.Frame()
	beforeMid := fieldY()
	tt.Frame()
	midY := fieldY()
	priorStep := midY - beforeMid
	tt.Resize(1280, 804)
	if step := fieldY() - midY; step < -0.5 || step > priorStep+4 {
		t.Fatalf("+4 DIP resize mid-undock snapped %+.2f DIP (priorStep=%.2f)", step, priorStep)
	}
	tt.Advance(350 * time.Millisecond)
	tt.Frame()
	if got := fieldY(); math.Abs(float64(got-center804)) > 0.75 {
		t.Fatalf("undock settled at %.2f, want %.2f", got, center804)
	}

	// Mid-undock dock reversal + ReduceMotion frame-0 snap.
	a.Store.SetOmniText("mygo")
	a.SyncStore()
	tt.Advance(350 * time.Millisecond)
	tt.Frame()
	a.Store.SetOmniText("")
	a.SyncStore()
	for range 3 {
		tt.Frame()
	}
	revStart := fieldY()
	a.Store.SetOmniText("mygo")
	a.SyncStore()
	tt.Frame()
	if revNext := fieldY(); revNext <= dockedY+10 || revNext > revStart+1 {
		t.Fatalf("mid-undock reversal snapped: %.2f -> %.2f (docked=%.2f)", revStart, revNext, dockedY)
	}
	tt.SetReduceMotion(true)
	a.Store.SetOmniText("")
	a.SyncStore()
	tt.Frame()
	if got := fieldY(); math.Abs(float64(got-center804)) > 0.75 {
		t.Fatalf("ReduceMotion undock did not snap: %.2f vs %.2f", got, center804)
	}
	assertZeroDiagnostics(t, tt, "home-lift-motion")
}
