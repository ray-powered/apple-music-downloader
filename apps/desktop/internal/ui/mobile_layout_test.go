//go:build !js

package ui

import (
	"fmt"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/SyngUp/amcore-hiro-go/player/spatial"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/playerstate"
	"amdl/apps/desktop/internal/setup"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

func mobileSettleFrames(tt *ui.Tester, n int) {
	for range n {
		tt.Frame()
	}
}

// mobileSettleText advances frames until want appears or maxFrames elapses.
// Lyrics shaping budgets 1.5 ms of wall time per frame, so loaded or
// coverage-instrumented runners may need extra frames to mount the list.
func mobileSettleText(tt *ui.Tester, want string, maxFrames int) bool {
	for range maxFrames {
		if tt.HasText(want) {
			return true
		}
		tt.Frame()
	}
	return tt.HasText(want)
}

func mobileTabBarTop(t *testing.T, tt *ui.Tester, winH float32) (top float32, found bool) {
	t.Helper()
	var minY float32 = math.MaxFloat32
	for _, lbl := range []string{locales.NavHome(), locales.NavQueue(), locales.NavLibrary(), locales.NavSettings()} {
		if info, ok := tt.AccessByRole(ui.RoleButton, lbl); ok && !info.Offscreen && info.Bounds.H > 0 && info.Bounds.Y > winH/2 {
			if info.Bounds.Y < minY {
				minY = info.Bounds.Y
			}
			found = true
		}
	}
	if !found {
		return 0, false
	}
	// Subtract the floating capsule's top inner padding + border (4 + 1 DIP)
	// so clearance checks verify against the outer Liquid Glass capsule border.
	return minY - 5, true
}

func mobileMiniPlayerRect(tt *ui.Tester) (ui.Rect, bool) {
	// The floating mini player holds mobile-toggle (Play or Pause) beside
	// mobile-next (PlayerNext). Anchor on PlayerNext so Play buttons on cards
	// scrolling behind the floating glass bars are never unioned into the pill.
	nextInfo, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerNext())
	if !ok || nextInfo.Offscreen || nextInfo.Bounds.W <= 0 || nextInfo.Bounds.H <= 0 {
		return ui.Rect{}, false
	}
	r := nextInfo.Bounds
	for _, lbl := range []string{locales.PlayerPause(), locales.PlayerPlay()} {
		if info, ok := tt.AccessByRole(ui.RoleButton, lbl); ok && !info.Offscreen && info.Bounds.W > 0 && info.Bounds.H > 0 {
			if math.Abs(float64(info.Bounds.Center().Y-nextInfo.Bounds.Center().Y)) > 12 {
				continue
			}
			x0 := min(r.X, info.Bounds.X)
			y0 := min(r.Y, info.Bounds.Y)
			x1 := max(r.X+r.W, info.Bounds.X+info.Bounds.W)
			y1 := max(r.Y+r.H, info.Bounds.Y+info.Bounds.H)
			r = ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
		}
	}
	// Expand vertically to cover the full mobilePlayerBarHeight pill chrome.
	extra := max(0, (mobilePlayerBarHeight-r.H)/2)
	r.Y -= extra
	r.H += 2 * extra
	return r, true
}

func assertNoHorizontalOverflowAccess(t *testing.T, tt *ui.Tester, label string, winW float32) {
	t.Helper()
	for _, info := range tt.AccessAll() {
		if info.Offscreen || info.Bounds.W <= 0 || info.Bounds.H <= 0 {
			continue
		}
		if info.Bounds.X < -1 || info.Bounds.X+info.Bounds.W > winW+1 {
			t.Errorf("[%s] %.0f DIP overflow: role=%v name=%q bounds=%+v", label, winW, info.Role, info.Name, info.Bounds)
		}
	}
}

func assertZeroUntracked(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("[%s] Untracked (%d): %v", label, len(u), u)
	}
}

func mobilePlaybackWithSpatial() (*Playback, func()) {
	p := NewPlayback()
	p.Available.Set(true)
	var (
		curMix      spatial.ObjectMix
		curTuning   = spatial.Tuning{HeightScale: 1}
		curOrient   spatial.Orientation
		curBinaural = spatial.BinauralOptions{Head: "D2", Room: spatial.RoomDry, Dynamics: true}
		headTrackOn bool
	)
	ctrl := &playerstate.SpatialControl{
		Scene: func() (spatial.SceneSnapshot, bool) {
			return sampleSpatialSnapshot(curMix, curTuning, curOrient, curBinaural), true
		},
		SetInteractive:     func(bool) {},
		SetOrientation:     func(o spatial.Orientation) error { curOrient = o; headTrackOn = false; return nil },
		HeadOrientation:    func() spatial.Orientation { return curOrient },
		SetObjectMix:       func(m spatial.ObjectMix) { curMix = m },
		ObjectMix:          func() spatial.ObjectMix { return curMix },
		SetTuning:          func(tu spatial.Tuning) error { curTuning = tu; return nil },
		Tuning:             func() spatial.Tuning { return curTuning },
		SetBinaural:        func(b spatial.BinauralOptions) error { curBinaural = b; return nil },
		Binaural:           func() spatial.BinauralOptions { return curBinaural },
		HeadTrackSupported: func() bool { return true },
		HeadTrackActive:    func() bool { return headTrackOn },
		SetHeadTracking:    func(on bool) error { headTrackOn = on; return nil },
		RecenterHead:       func() { curOrient = spatial.Orientation{} },
	}
	tracks := []listening.Track{
		{ID: "atmos-1", Title: "Orbit of Glass", Artist: "SyngUp Ensemble", Album: "Spatial Demo", Duration: 180 * time.Second},
		{ID: "atmos-2", Title: "Second Movement", Artist: "SyngUp Ensemble", Album: "Spatial Demo", Duration: 210 * time.Second},
		{ID: "atmos-3", Title: "Closing Horizon", Artist: "SyngUp Ensemble", Album: "Spatial Demo", Duration: 195 * time.Second},
	}
	p.Begin(tracks, listening.Start{Index: 0})
	p.Update(listening.Status{
		ID:       "atmos-1",
		Index:    0,
		Playing:  true,
		Codec:    "ec3",
		Position: 24 * time.Second,
		Duration: 180 * time.Second,
		Signal:   playerstate.Signal{SampleRate: 48000, Bitrate: 768000, Quality: playerstate.SlotAtmosEC3, SpatialLayout: "binaural"},
		Spatial:  ctrl,
	})
	lines := make([]listening.Line, 40)
	for i := range lines {
		lines[i] = listening.Line{
			Text: fmt.Sprintf("Lyric line %02d across the full portrait mobile stage", i+1),
			At:   time.Duration(i*4) * time.Second,
		}
	}
	p.Lines.Set(lines)
	return p, func() { p.Clear() }
}

func seedMobileDemoApp(t *testing.T) (*App, func(func() bool)) {
	t.Helper()
	artist := client.SearchHit{
		Type: "artist", ID: "9", Name: "Hoshimachi Suisei",
		URL: "https://music.apple.com/jp/artist/hoshimachi-suisei/9",
	}
	albums := make([]domain.AppleLibraryItem, 6)
	for i := range albums {
		id := fmt.Sprintf("92000%d", i)
		albums[i] = domain.AppleLibraryItem{
			ID: "l." + id, CatalogID: id,
			URL:        "https://music.apple.com/jp/album/demo/" + id,
			Name:       fmt.Sprintf("Library Album %d (Special Extended Edition)", i+1),
			ArtistName: "Hoshimachi Suisei",
			TrackCount: 10,
		}
	}
	songs := make([]domain.AppleLibraryItem, 6)
	for i := range songs {
		id := fmt.Sprintf("93000%d", i)
		songs[i] = domain.AppleLibraryItem{
			ID: "l.s." + id, CatalogID: id,
			URL:        "https://music.apple.com/jp/song/demo/" + id,
			Name:       fmt.Sprintf("Library Song %d — Midnight Echoes", i+1),
			ArtistName: "Hoshimachi Suisei",
			AlbumName:  "Still Still Stellar",
		}
	}
	playlists := make([]domain.AppleLibraryItem, 4)
	for i := range playlists {
		id := fmt.Sprintf("p.%d", i+1)
		playlists[i] = domain.AppleLibraryItem{
			ID: id, CatalogID: id,
			URL:        "https://music.apple.com/jp/playlist/demo/" + id,
			Name:       fmt.Sprintf("Mobile Listening Playlist %d", i+1),
			TrackCount: 18,
		}
	}
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/artists/9/albums": func(w http.ResponseWriter, r *http.Request) {
			inc := r.URL.Query().Get("include")
			if inc == "" {
				inc = domain.ArtistIncludeAll
			}
			testkit.Reply(w, http.StatusOK, client.ArtistAlbums{
				Storefront:   "jp",
				Artist:       artist,
				Include:      inc,
				PrimaryTotal: 14,
				Sections: []client.ArtistSection{
					{ID: domain.ArtistIncludeAlbums, Label: "Albums", Count: 4},
					{ID: domain.ArtistIncludeSingles, Label: "Singles & EPs", Count: 10},
				},
				Albums: client.HitGroup{Items: []client.SearchHit{
					{Type: "album", ID: "901", Name: "Specter", ArtistName: artist.Name, ReleaseKind: "album"},
					{Type: "album", ID: "902", Name: "Still Still Stellar", ArtistName: artist.Name, ReleaseKind: "album"},
				}},
			})
		},
		"GET /api/v1/apple-library/albums": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, client.AppleLibraryPage{Kind: "albums", Items: albums, Total: len(albums)})
		},
		"GET /api/v1/apple-library/songs": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, client.AppleLibraryPage{Kind: "songs", Items: songs, Total: len(songs)})
		},
		"GET /api/v1/apple-library/playlists": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, client.AppleLibraryPage{Kind: "playlists", Items: playlists, Total: len(playlists)})
		},
	})
	run(func() bool { return a.Store.Loaded })
	return a, run
}

// TestMobileLayoutModeAndBreakpointCrossings sweeps Phone -> Tablet -> Desktop
// and back, verifying chrome visibility, tablet overlay drawer width integrity,
// scrim/nav/resize dismissal, and zero untracked reactive reads.
func TestMobileLayoutModeAndBreakpointCrossings(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.Store.Server.Read = time.Now()
	a.Store.Server.Accounts = []client.Account{{Enabled: true, AppleLibrary: true}}
	a.Screen = ScreenHome
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Begin([]listening.Track{{ID: "t1", Title: "Track One", Artist: "Artist"}}, listening.Start{})
	p.Update(listening.Status{ID: "t1", Playing: true, Duration: 120 * time.Second})

	tt := stillTester(a.View, 360, 800)
	defer tt.Close()
	tt.SetScale(1)

	phoneSizes := [][2]float32{{360, 800}, {375, 667}, {390, 844}, {430, 932}, {639, 800}}
	tabletSizes := [][2]float32{{640, 900}, {768, 1024}, {819, 800}}
	desktopSizes := [][2]float32{{820, 560}, {1280, 800}}

	checkPhone := func(w, h float32) {
		t.Helper()
		tt.Resize(w, h)
		mobileSettleFrames(tt, 4)
		label := fmt.Sprintf("phone-%.0fx%.0f", w, h)
		if !a.isPhone() || !a.mobileTabBarShown() {
			t.Fatalf("[%s] expected phone mode with mobileTabBarShown, got mode=%v tabBar=%v", label, a.layoutMode(), a.mobileTabBarShown())
		}
		if a.sidebarDrawerOpen() || a.sidebarPushOpen() {
			t.Errorf("[%s] sidebar must not be open on phone (drawer=%v push=%v)", label, a.sidebarDrawerOpen(), a.sidebarPushOpen())
		}
		for _, navLbl := range []string{locales.NavHome(), locales.NavQueue(), locales.NavSettings()} {
			r, ok := tt.AccessByRole(ui.RoleButton, navLbl)
			if !ok || r.Offscreen {
				t.Errorf("[%s] mobile tab %q missing or offscreen", label, navLbl)
				continue
			}
			assertWithinWindow(t, r.Bounds, label+":tab:"+navLbl, w, h)
		}
		if _, ok := tt.AccessByRole(ui.RoleButton, locales.SidebarShow()); ok {
			t.Errorf("[%s] sidebar-toggle must not mount on phone", label)
		}
		if _, ok := tt.AccessByRole(ui.RoleButton, locales.SidebarHide()); ok {
			t.Errorf("[%s] sidebar-toggle/hide must not mount on phone", label)
		}
		if tt.HasText(locales.SidebarConnectionSettings()) {
			t.Errorf("[%s] desktop sidebar connection card must not mount on phone", label)
		}
		if a.titlePlayerAllowed() {
			t.Errorf("[%s] player-title must not be allowed on phone", label)
		}
		assertZeroUntracked(t, tt, label)
	}

	checkTablet := func(w, h float32) {
		t.Helper()
		tt.Resize(w, h)
		mobileSettleFrames(tt, 4)
		label := fmt.Sprintf("tablet-%.0fx%.0f", w, h)
		if !a.isTablet() || a.mobileTabBarShown() {
			t.Fatalf("[%s] expected tablet mode without mobileTabBar, got mode=%v tabBar=%v", label, a.layoutMode(), a.mobileTabBarShown())
		}
		toggle, ok := tt.AccessByRole(ui.RoleButton, locales.SidebarShow())
		if !ok || toggle.Offscreen {
			t.Fatalf("[%s] sidebar-toggle missing on tablet", label)
		}
		mainBefore := a.fly.main.W
		if math.Abs(float64(mainBefore-w)) > 1 {
			t.Errorf("[%s] expected full-width main before drawer open: got %.1f want %.1f", label, mainBefore, w)
		}
		tt.ClickAt(toggle.Bounds.Center())
		mobileSettleFrames(tt, 4)
		if !a.sidebarDrawerOpen() {
			t.Fatalf("[%s] clicking sidebar-toggle did not open sidebar-drawer", label)
		}
		if math.Abs(float64(a.fly.main.W-mainBefore)) > 0.5 {
			t.Errorf("[%s] opening tablet drawer shrank main width: %.1f -> %.1f", label, mainBefore, a.fly.main.W)
		}
		// Clicking scrim outside the 240 DIP drawer closes it.
		tt.ClickAt(ui.Point{X: w - 20, Y: h / 2})
		mobileSettleFrames(tt, 4)
		if a.sidebarDrawerOpen() {
			t.Errorf("[%s] clicking sidebar-drawer-scrim did not close drawer", label)
		}
		// Reopen drawer and close via navigation.
		tt.ClickAt(toggle.Bounds.Center())
		mobileSettleFrames(tt, 4)
		if !a.sidebarDrawerOpen() {
			t.Fatalf("[%s] could not reopen sidebar-drawer", label)
		}
		if err := tt.Click(locales.NavQueue()); err != nil {
			t.Fatalf("[%s] clicking Queue inside tablet drawer: %v", label, err)
		}
		mobileSettleFrames(tt, 4)
		if a.sidebarDrawerOpen() || a.Screen != ScreenQueue {
			t.Errorf("[%s] navigating inside drawer did not close it (drawer=%v screen=%v)", label, a.sidebarDrawerOpen(), a.Screen)
		}
		a.goScreen(ScreenHome, false)
		mobileSettleFrames(tt, 2)
		assertZeroUntracked(t, tt, label)
	}

	checkDesktop := func(w, h float32) {
		t.Helper()
		tt.Resize(w, h)
		mobileSettleFrames(tt, 4)
		label := fmt.Sprintf("desktop-%.0fx%.0f", w, h)
		if !a.isDesktop() || a.mobileTabBarShown() || a.sidebarDrawerOpen() {
			t.Fatalf("[%s] expected desktop mode without mobileTabBar or drawer (mode=%v tab=%v drawer=%v)", label, a.layoutMode(), a.mobileTabBarShown(), a.sidebarDrawerOpen())
		}
		if w >= 1280 {
			if !a.sidebarPushOpen() {
				t.Errorf("[%s] expected push sidebar open at wide desktop width", label)
			}
			if a.fly.main.W >= w-10 {
				t.Errorf("[%s] push sidebar did not take horizontal space from main (mainW=%.1f winW=%.1f)", label, a.fly.main.W, w)
			}
		}
		assertZeroUntracked(t, tt, label)
	}

	// Forward sweep: Phone -> Tablet -> Desktop.
	for _, sz := range phoneSizes {
		checkPhone(sz[0], sz[1])
	}
	for _, sz := range tabletSizes {
		checkTablet(sz[0], sz[1])
	}
	for _, sz := range desktopSizes {
		checkDesktop(sz[0], sz[1])
	}

	// Tablet drawer open while crossing to Phone and Desktop.
	tt.Resize(768, 1024)
	mobileSettleFrames(tt, 4)
	toggle, ok := tt.AccessByRole(ui.RoleButton, locales.SidebarShow())
	if !ok {
		t.Fatal("tablet sidebar-toggle missing before crossing resize")
	}
	tt.ClickAt(toggle.Bounds.Center())
	mobileSettleFrames(tt, 4)
	if !a.sidebarDrawerOpen() {
		t.Fatal("tablet drawer did not open before resize to phone")
	}
	tt.Resize(390, 844)
	mobileSettleFrames(tt, 4)
	if a.sidebarDrawerOpen() || !a.mobileTabBarShown() {
		t.Errorf("tablet->phone resize left drawer open=%v tabBar=%v", a.sidebarDrawerOpen(), a.mobileTabBarShown())
	}
	assertZeroUntracked(t, tt, "tablet-to-phone-close-drawer")

	tt.Resize(768, 1024)
	mobileSettleFrames(tt, 4)
	if !a.sidebarDrawerOpen() {
		// Reopen cleanly if resizing closed it.
		if t2, ok := tt.AccessByRole(ui.RoleButton, locales.SidebarShow()); ok {
			tt.ClickAt(t2.Bounds.Center())
			mobileSettleFrames(tt, 4)
		}
	}
	tt.Resize(1024, 800)
	mobileSettleFrames(tt, 4)
	if a.sidebarDrawerOpen() || a.mobileTabBarShown() {
		t.Errorf("tablet->desktop resize left drawer open=%v tabBar=%v", a.sidebarDrawerOpen(), a.mobileTabBarShown())
	}
	assertZeroUntracked(t, tt, "tablet-to-desktop-close-drawer")

	// Return sweep back to Phone.
	for i := len(desktopSizes) - 1; i >= 0; i-- {
		checkDesktop(desktopSizes[i][0], desktopSizes[i][1])
	}
	for i := len(tabletSizes) - 1; i >= 0; i-- {
		checkTablet(tabletSizes[i][0], tabletSizes[i][1])
	}
	for i := len(phoneSizes) - 1; i >= 0; i-- {
		checkPhone(phoneSizes[i][0], phoneSizes[i][1])
	}
}

// TestMobileZeroOverflowAcrossCoreScreens checks zero horizontal overflow and
// zero bottom chrome collision across core screens, settings sections, setup/
// upgrade wizards, and dialogs at 360x800, 390x844, and 430x932.
func TestMobileZeroOverflowAcrossCoreScreens(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	viewports := [][2]float32{{360, 800}, {390, 844}, {430, 932}}

	for _, vp := range viewports {
		winW, winH := vp[0], vp[1]
		t.Run(fmt.Sprintf("%.0fx%.0f", winW, winH), func(t *testing.T) {
			a, run := seedMobileDemoApp(t)
			p := NewPlayback()
			a.Player = p
			p.Available.Set(true)
			p.Begin([]listening.Track{{ID: "t1", Title: "Floating Track", Artist: "Artist"}}, listening.Start{})
			p.Update(listening.Status{ID: "t1", Playing: true, Duration: 180 * time.Second})

			tt := stillTester(a.View, winW, winH)
			defer tt.Close()
			tt.SetScale(1)
			mobileSettleFrames(tt, 4)

			checkChromeClearance := func(screen string) {
				t.Helper()
				assertNoHorizontalOverflowAccess(t, tt, screen, winW)
				tabTop, hasTab := mobileTabBarTop(t, tt, winH)
				if !hasTab {
					return
				}
				if mini, ok := mobileMiniPlayerRect(tt); ok {
					if mini.Y+mini.H > tabTop+0.5 {
						t.Errorf("[%s] mobile-player-bar (bottom=%.1f) overlaps mobile-tab-bar (top=%.1f)", screen, mini.Y+mini.H, tabTop)
					}
				}
			}

			// 1. Home Idle + Toast clearance.
			a.goScreen(ScreenHome, false)
			a.Store.SetOmniText("")
			a.Store.Notice = store.Notice{Text: "Copied download link to clipboard", At: a.uiCtx().Now()}
			a.Sync()
			mobileSettleFrames(tt, 4)
			checkChromeClearance("home-idle-toast")
			if toastR, ok := tt.Find("Copied download link to clipboard"); ok {
				assertWithinWindow(t, toastR, "home-toast", winW, winH)
				if mini, okM := mobileMiniPlayerRect(tt); okM && toastR.Y+toastR.H > mini.Y+1 {
					t.Errorf("[home-idle-toast] toast (bottom=%.1f) overlaps mobile-player-bar (top=%.1f)", toastR.Y+toastR.H, mini.Y)
				}
			}

			// 2. Home with Pasted Links + Link Dock.
			a.Store.Notice = store.Notice{}
			a.Store.SetOmniText("https://music.apple.com/jp/album/specter/901\nhttps://music.apple.com/jp/album/stellar/902")
			a.Sync()
			mobileSettleFrames(tt, 4)
			checkChromeClearance("home-links-dock")
			if mini, okM := mobileMiniPlayerRect(tt); okM {
				if goBtn, okG := tt.AccessByRole(ui.RoleButton, locales.ActionDownload()); okG && !goBtn.Offscreen {
					if goBtn.Bounds.Y+goBtn.Bounds.H > mini.Y+1 {
						t.Errorf("[home-links-dock] link dock button (bottom=%.1f) overlaps mobile-player-bar (top=%.1f)", goBtn.Bounds.Y+goBtn.Bounds.H, mini.Y)
					}
				}
			}

			// 3. Home Search Overview.
			a.Store.SetOmniText("suisei")
			a.Store.WantSearch("suisei")
			run(func() bool { return a.Store.Search.Status == store.SearchReady })
			mobileSettleFrames(tt, 4)
			checkChromeClearance("home-search-overview")

			// 4. Home Artist Page — Artist Name must be visible with positive width.
			artistHit := client.SearchHit{Type: "artist", ID: "9", Name: "Hoshimachi Suisei", URL: "https://music.apple.com/jp/artist/hoshimachi-suisei/9"}
			a.Store.OpenArtistHit(artistHit)
			run(func() bool { return a.Store.Search.Artist.Status == store.SearchReady })
			mobileSettleFrames(tt, 4)
			checkChromeClearance("home-artist")
			if ar, ok := tt.Find(artistHit.Name); !ok || ar.W <= 0 {
				t.Errorf("[home-artist] artist name %q missing or zero-width: ok=%v rect=%+v", artistHit.Name, ok, ar)
			} else {
				assertWithinWindow(t, ar, "home-artist-name", winW, winH)
			}

			// 5. Album/Job Detail (both Tracks and Activity tabs).
			job := domain.Job{
				ID: "j-mob-1", Type: "album", Status: domain.JobRunning,
				Title: "Long Album Title For Narrow Mobile Screens", ArtistName: "Hoshimachi Suisei",
				TotalItems: 4, CompletedItems: 2,
			}
			a.Store.ApplySnapshot(client.DownloadList{
				StatusCounts: domain.JobStatusCounts{Running: 1, Total: 1},
				Downloads:    []domain.Job{job},
			})
			held := a.Store.Job(job.ID)
			held.Items = []domain.JobItem{
				{ID: "i1", Index: 1, Title: "Track One — Opening", Status: domain.ItemCompleted, Codec: "alac", BitDepth: 24, SampleRate: 96000},
				{ID: "i2", Index: 2, Title: "Track Two — Longer Song Name Here", Status: domain.ItemDownloading, Progress: domain.ItemProgress{Download: 0.45}},
				{ID: "i3", Index: 3, Title: "Track Three", Status: domain.ItemQueued},
				{ID: "i4", Index: 4, Title: "Track Four", Status: domain.ItemQueued},
			}
			held.Activity = []store.Activity{
				{At: time.Now().Add(-2 * time.Second), Text: "Track 2 downloading segment 14 of 32 from CDN edge", Kind: store.ActivityDone},
				{At: time.Now().Add(-8 * time.Second), Text: "Track 1 saved · ALAC 24/96", Kind: store.ActivityDone},
			}
			a.OpenJob(job.ID)
			a.setAlbumMobilePane(0)
			mobileSettleFrames(tt, 4)
			checkChromeClearance("album-detail-tracks")
			a.setAlbumMobilePane(1)
			mobileSettleFrames(tt, 4)
			checkChromeClearance("album-detail-activity")

			// 6. Queue (active hero + queued/completed rows).
			a.Store.ApplySnapshot(client.DownloadList{
				StatusCounts: domain.JobStatusCounts{Running: 1, Queued: 1, Completed: 1, Total: 3},
				Downloads: []domain.Job{
					job,
					{ID: "j-mob-2", Type: "album", Status: domain.JobQueued, Title: "Queued Second Album", ArtistName: "Artist Two", TotalItems: 8},
					{ID: "j-mob-3", Type: "album", Status: domain.JobCompleted, Title: "Completed Third Album", ArtistName: "Artist Three", TotalItems: 10, CompletedItems: 10},
				},
			})
			a.goScreen(ScreenQueue, false)
			mobileSettleFrames(tt, 4)
			checkChromeClearance("queue")

			// 7. Library (Albums, Songs, Playlists).
			a.goScreen(ScreenLibrary, false)
			checkLibrary := func(kind string) {
				t.Helper()
				run(func() bool { return a.Store.Library.AppleStatus == store.SearchReady })
				mobileSettleFrames(tt, 4)
				lib := &a.Store.Library
				if lib.AppleKind != kind || len(lib.Apple.Items) == 0 || !tt.HasText(lib.Apple.Items[0].Name) {
					t.Fatalf("expected loaded %s, got %s with %d items", kind, lib.AppleKind, len(lib.Apple.Items))
				}
				checkChromeClearance("library-" + kind)
			}
			checkLibrary("albums")
			for _, tab := range []struct{ label, kind string }{{locales.SearchGroupSongs(), "songs"}, {locales.SearchGroupPlaylists(), "playlists"}} {
				if err := tt.Click(tab.label); err != nil {
					t.Fatal(err)
				}
				checkLibrary(tab.kind)
			}

			// 8. Settings Index + Details.
			a.GoSettings("")
			mobileSettleFrames(tt, 4)
			checkChromeClearance("settings-index")
			for _, sec := range []string{"account", "quality", "files", "rules", "hooks", "server", "appearance", "connection", "playback"} {
				a.GoSettings(sec)
				mobileSettleFrames(tt, 4)
				checkChromeClearance("settings-" + sec)
			}

			// 9. Dialogs (deleteDialog, downloadSheet, hookDialog, ruleDialog).
			a.goScreen(ScreenQueue, false)
			mobileSettleFrames(tt, 3)

			if dj := a.Store.Job(job.ID); dj != nil {
				a.deleting = dj
			} else if len(a.Store.Jobs) > 0 {
				a.deleting = a.Store.Jobs[0]
			}
			a.deleteOpen = true
			a.Sync()
			mobileSettleFrames(tt, 4)
			if !tt.HasText(locales.ActionDelete()) {
				t.Errorf("[dialog-delete] deleteDialog did not mount (open=%v deleting=%v)", a.sig.deleteOpen.Peek(), a.deleting != nil)
			}
			assertNoHorizontalOverflowAccess(t, tt, "dialog-delete", winW)
			a.deleteOpen = false
			a.deleting = nil
			a.Sync()
			mobileSettleFrames(tt, 2)

			ask := downloadAsk{
				hit:      client.SearchHit{Type: "album", ID: "901", Name: "Specter", AudioTraits: []string{"lossless", "atmos"}},
				priority: []string{"atmos", "alac", "aac"},
				codecs:   []string{"atmos", "alac", "aac"},
				open:     true,
			}
			a.asking = &ask
			a.Sync()
			mobileSettleFrames(tt, 4)
			if !tt.HasText(locales.DownloadSheetTitle("Specter")) {
				t.Errorf("[dialog-download-sheet] downloadSheet did not mount (open=%v)", a.sig.downloadOpen.Peek())
			}
			assertNoHorizontalOverflowAccess(t, tt, "dialog-download-sheet", winW)
			a.asking = nil
			a.Sync()
			mobileSettleFrames(tt, 2)

			a.OpenHookSheet("")
			mobileSettleFrames(tt, 4)
			if !a.sig.hookOpen.Peek() {
				t.Errorf("[dialog-hook] hookDialog did not mount")
			}
			assertNoHorizontalOverflowAccess(t, tt, "dialog-hook", winW)
			a.CloseHookSheet()
			mobileSettleFrames(tt, 2)

			a.OpenRuleSheet("")
			mobileSettleFrames(tt, 4)
			if !a.sig.ruleOpen.Peek() {
				t.Errorf("[dialog-rule] ruleDialog did not mount")
			}
			assertNoHorizontalOverflowAccess(t, tt, "dialog-rule", winW)
			a.CloseRuleSheet()
			mobileSettleFrames(tt, 2)

			// 10. Setup & Upgrade Wizard.
			a.Setup = setup.New(func(fn func()) { fn() }, setup.Deps{})
			a.OpenSetup(mode.Remote)
			mobileSettleFrames(tt, 4)
			if !tt.HasText(locales.ActionTestConnection()) {
				t.Errorf("[setup-remote] remote setup screen did not mount")
			}
			assertNoHorizontalOverflowAccess(t, tt, "setup-remote", winW)
			a.OpenUpgradeGuide(false)
			mobileSettleFrames(tt, 4)
			if a.Screen != ScreenSetup {
				t.Errorf("[setup-upgrade-wizard] upgrade wizard did not mount")
			}
			assertNoHorizontalOverflowAccess(t, tt, "setup-upgrade-wizard", winW)
		})
	}
}

// TestMobileSettingsDrillDownAndWarmup verifies Level 1 -> Level 2 -> Back
// drill-down, full-width detail rendering, and direct GoSettings routing on 390x844.
func TestMobileSettingsDrillDownAndWarmup(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.Store.Server.Read = time.Now()
	a.Store.Config.Values = map[string]any{}
	a.GoSettings("")
	tt := stillTester(a.View, 390, 844)
	defer tt.Close()
	tt.SetScale(1)
	mobileSettleFrames(tt, 4)

	if a.mobileSettingsSection() != "" {
		t.Fatalf("expected Level 1 index on entry, got section=%q", a.mobileSettingsSection())
	}
	if !tt.HasText(locales.SettingsNavAppearance()) {
		t.Fatalf("settings index missing Appearance row: %q", tt.Texts())
	}

	// Scroll index if needed so Appearance row sits inside the viewport, then tap it.
	if r, ok := tt.AccessByRole(ui.RoleButton, locales.SettingsNavAppearance()); ok && (r.Offscreen || r.Bounds.Y+r.Bounds.H > 780) {
		a.scrollState("settings-mobile-index").ScrollTo(0, max(0, r.Bounds.Y-200))
		mobileSettleFrames(tt, 4)
	} else if st := a.scrollState("settings-mobile-index"); st.MaxY() > 0 {
		st.ScrollTo(0, st.MaxY())
		mobileSettleFrames(tt, 4)
	}
	if err := tt.Click(locales.SettingsNavAppearance()); err != nil {
		t.Fatalf("tap Appearance: %v", err)
	}
	mobileSettleFrames(tt, 4)
	if a.mobileSettingsSection() != "appearance" {
		t.Fatalf("expected section=appearance, got %q", a.mobileSettingsSection())
	}
	backBtn, ok := tt.AccessByRole(ui.RoleButton, locales.NavSettings())
	if !ok || backBtn.Offscreen {
		t.Fatalf("Level 2 settings-mobile-head back button missing")
	}
	if themeOpt, ok := tt.Find(locales.SettingsThemeDark()); ok && themeOpt.W > 0 {
		assertWithinWindow(t, themeOpt, "settings-appearance-dark", 390, 844)
	}
	// Verify the main detail container spans the phone width minus gutters (> 320 DIP).
	if mainW := a.fly.main.W; mainW <= 320 {
		t.Errorf("settings detail width collapsed to %.1f DIP (want > 320)", mainW)
	}
	// Measure theme control row / heading width from visible settings controls.
	if sw, ok := tt.AccessByRole(ui.RoleSwitch, locales.SettingsNotifyTitle()); ok && !sw.Offscreen {
		// Switch sits at the trailing edge of the full-width card.
		if sw.Bounds.X+sw.Bounds.W < 340 {
			t.Errorf("settings detail card too narrow: switch right edge %.1f < 340", sw.Bounds.X+sw.Bounds.W)
		}
	}

	// Tap "< Settings" -> returns cleanly to Level 1 index.
	tt.ClickAt(backBtn.Bounds.Center())
	mobileSettleFrames(tt, 4)
	if a.mobileSettingsSection() != "" {
		t.Fatalf("back button did not return to index: section=%q", a.mobileSettingsSection())
	}
	if !tt.HasText(locales.SettingsNavAccount()) {
		t.Fatalf("index missing Account row after returning")
	}

	// Direct GoSettings("account") including while warming lands straight on Account detail.
	a.Screen = ScreenHome
	a.GoSettings("account")
	mobileSettleFrames(tt, 1)
	if a.mobileSettingsSection() != "account" {
		t.Fatalf("GoSettings(\"account\") did not select account on first frame: got %q", a.mobileSettingsSection())
	}
	mobileSettleFrames(tt, 4)
	if a.mobileSettingsSection() != "account" {
		t.Fatalf("GoSettings(\"account\") lost account section after settle: got %q", a.mobileSettingsSection())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, locales.NavSettings()); !ok {
		t.Errorf("direct GoSettings(\"account\") missing Level 2 back button")
	}
	assertZeroUntracked(t, tt, "settings-drilldown")
}

// TestMobileAlbumUnifiedScrollAndTabs verifies that phone Album/Job Detail
// keeps track rows wide (>= 330 DIP), switches Tracks/Activity panes cleanly,
// and scrolls smoothly with touch gestures.
func TestMobileAlbumUnifiedScrollAndTabs(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.Store.Server.Read = time.Now()
	job := domain.Job{
		ID: "j-scroll", Type: "album", Status: domain.JobRunning,
		Title: "Unified Scroll Album", ArtistName: "Test Artist",
		TotalItems: 24, CompletedItems: 12,
	}
	a.Store.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Running: 1, Total: 1},
		Downloads:    []domain.Job{job},
	})
	held := a.Store.Job(job.ID)
	items := make([]domain.JobItem, 24)
	for i := range items {
		st := domain.ItemQueued
		if i < 12 {
			st = domain.ItemCompleted
		}
		items[i] = domain.JobItem{
			ID: fmt.Sprintf("item-%d", i+1), Index: i + 1,
			Title:  fmt.Sprintf("Song Track %02d With Descriptive Title", i+1),
			Status: st, Codec: "alac", BitDepth: 24, SampleRate: 96000, DurationMS: 215_000,
		}
	}
	held.Items = items
	held.Activity = []store.Activity{
		{At: time.Now().Add(-1 * time.Second), Text: "Track 13 started downloading", Kind: store.ActivityDone},
		{At: time.Now().Add(-4 * time.Second), Text: "Track 12 saved · 71.4 MB", Kind: store.ActivityDone},
	}
	a.OpenJob(job.ID)
	a.setAlbumMobilePane(0)

	tt := stillTester(a.View, 390, 844)
	defer tt.Close()
	tt.SetScale(1)
	mobileSettleFrames(tt, 4)

	// Verify track row is NOT crushed by a 240 DIP desktop activity side pane:
	// the activity text must not be mounted beside Tracks, and the rendered
	// track row (title/duration/right-edge inside the full-width column) must
	// span across the phone viewport rather than ~150 DIP.
	if tt.HasText("Track 13 started downloading") {
		t.Errorf("desktop side-by-side activity pane appeared alongside Tracks on 390x844")
	}
	var rowW float32
	if t1, ok := tt.Find(items[0].Title); ok {
		rightEdge := t1.X + t1.W
		if dur, okD := tt.Find("3:35"); okD && math.Abs(float64(dur.Center().Y-t1.Center().Y)) < 24 {
			rightEdge = max(rightEdge, dur.X+dur.W)
		}
		// Include the leading track number/status column to the left of title.
		rowLeft := float32(16)
		if idxR, okI := tt.Find("1"); okI && math.Abs(float64(idxR.Center().Y-t1.Center().Y)) < 24 {
			rowLeft = min(rowLeft, idxR.X)
		}
		rowW = rightEdge - rowLeft
	}
	// At 390 DIP with 16 DIP page gutters and inner row padding, the content
	// span is ~328 DIP (far wider than a crushed desktop split column).
	if rowW < 320 {
		t.Errorf("mobile album track row span=%.1f DIP (< 320); desktop activity pane may be crushing it", rowW)
	}

	// Touch-scroll album-mobile vertically.
	st := a.scrollState("album-mobile")
	beforeY := st.Y()
	tt.FingerDown(ui.Point{X: 195, Y: 620})
	tt.FingerMove(ui.Point{X: 195, Y: 420})
	tt.FingerMove(ui.Point{X: 195, Y: 220})
	tt.FingerUp(ui.Point{X: 195, Y: 220})
	mobileSettleFrames(tt, 8)
	if st.Y() <= beforeY {
		t.Errorf("touch scroll did not advance album-mobile (before=%.1f after=%.1f maxY=%.1f)", beforeY, st.Y(), st.MaxY())
	}

	// Scroll back to top and switch [Tracks | Activity].
	st.ScrollTo(0, 0)
	mobileSettleFrames(tt, 4)
	if err := tt.Click(locales.DetailActivity()); err != nil {
		t.Fatalf("switch to Activity tab: %v", err)
	}
	mobileSettleFrames(tt, 4)
	if a.albumMobilePane() != 1 {
		t.Fatalf("expected albumMobilePane=1, got %d", a.albumMobilePane())
	}
	if !tt.HasText("Track 13 started downloading") {
		t.Errorf("Activity pane content missing: %q", tt.Texts())
	}
	if err := tt.Click(locales.AlbumTracksLabel()); err != nil {
		t.Fatalf("switch back to Tracks tab: %v", err)
	}
	mobileSettleFrames(tt, 4)
	if a.albumMobilePane() != 0 {
		t.Fatalf("expected albumMobilePane=0, got %d", a.albumMobilePane())
	}
	assertZeroUntracked(t, tt, "album-mobile-scroll-tabs")
}

// TestMobilePlayerMiniBarFullscreenAndOrigin covers mobile-player-bar stacking
// above mobile-tab-bar, single-pane portrait fullscreen Lyrics/Queue/Spatial,
// clamped tuning popover, and p.origin survival across breakpoint crossings.
func TestMobilePlayerMiniBarFullscreenAndOrigin(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.Store.Server.Read = time.Now()
	a.Store.Server.Accounts = []client.Account{{Enabled: true, AppleLibrary: true}}
	a.Screen = ScreenHome
	p, cleanup := mobilePlaybackWithSpatial()
	defer cleanup()
	a.Player = p

	tt := stillTester(a.View, 390, 844)
	defer tt.Close()
	tt.SetScale(1)
	mobileSettleFrames(tt, 5)

	tabTop, okTab := mobileTabBarTop(t, tt, 844)
	if !okTab {
		t.Fatal("mobile-tab-bar missing on 390x844")
	}
	// Verify symmetric 3-side concentric inset (left == top == bottom == 5 DIP)
	// inside the floating Liquid Glass tab capsule.
	if homeBtn, okH := tt.AccessByRole(ui.RoleButton, locales.NavHome()); okH {
		barTop := float32(844) - mobileTabBarBottom - mobileTabBarHeight
		barBottom := float32(844) - mobileTabBarBottom
		barLeft := float32(16)
		topGap := homeBtn.Bounds.Y - barTop
		bottomGap := barBottom - (homeBtn.Bounds.Y + homeBtn.Bounds.H)
		leftGap := homeBtn.Bounds.X - barLeft
		if math.Abs(float64(topGap-bottomGap)) > 0.25 || math.Abs(float64(topGap-leftGap)) > 0.25 {
			t.Errorf("mobile-tab-bar 3-side inset mismatch: left=%.2f top=%.2f bottom=%.2f (bounds=%+v)", leftGap, topGap, bottomGap, homeBtn.Bounds)
		}
	}
	mini, okMini := mobileMiniPlayerRect(tt)
	if !okMini {
		t.Fatal("mobile-player-bar missing on 390x844 with active playback")
	}
	if mini.Y+mini.H > tabTop+0.5 {
		t.Errorf("mobile-player-bar (bottom=%.1f) overlaps mobile-tab-bar (top=%.1f)", mini.Y+mini.H, tabTop)
	}
	if !p.Origin.Valid() {
		t.Fatal("p.origin invalid on 390x844 before expand")
	}

	// Tap track title in mini player to expand fullscreen portrait player.
	if err := tt.Click("Orbit of Glass"); err != nil {
		t.Fatalf("expand fullscreen player: %v", err)
	}
	mobileSettleFrames(tt, 6)
	if !p.Expanded.Peek() {
		t.Fatal("tapping mini player did not expand fullscreen player")
	}
	assertNoHorizontalOverflowAccess(t, tt, "player-portrait", 390)

	// Verify portrait dock switcher buttons keep 0px horizontal shift when
	// toggling Lyrics (which reveals lyricOptions in the balanced left slot).
	queueBefore, okQB := tt.AccessByRole(ui.RoleButton, locales.PlayerQueue())
	// Switch to Lyrics — width must be full single-pane (>= 300 DIP), not crushed to ~50 DIP.
	if err := tt.Click(locales.PlayerLyrics()); err != nil {
		t.Fatalf("switch to portrait Lyrics: %v", err)
	}
	mobileSettleFrames(tt, 6)
	if queueAfter, okQA := tt.AccessByRole(ui.RoleButton, locales.PlayerQueue()); okQB && okQA {
		if math.Abs(float64(queueAfter.Bounds.X-queueBefore.Bounds.X)) > 0.5 {
			t.Errorf("portrait dock shifted horizontally when opening Lyrics: queue X %.1f -> %.1f", queueBefore.Bounds.X, queueAfter.Bounds.X)
		}
	}
	lyricSample := "Lyric line 07 across the full portrait mobile stage"
	mobileSettleText(tt, lyricSample, 120)
	if lr, ok := tt.Find(lyricSample); !ok {
		t.Errorf("portrait Lyrics missing %q (texts=%q)", lyricSample, tt.Texts())
	} else if lr.W < 300 {
		t.Errorf("portrait Lyrics width=%.1f DIP (< 300); likely crushed into desktop split pane", lr.W)
	} else {
		assertWithinWindow(t, lr, "portrait-lyrics-line", 390, 844)
	}

	// Switch to Queue.
	if err := tt.Click(locales.PlayerQueue()); err != nil {
		t.Fatalf("switch to portrait Queue: %v", err)
	}
	mobileSettleFrames(tt, 6)
	if qr, ok := tt.Find("Second Movement"); !ok {
		t.Errorf("portrait Queue missing queued track")
	} else {
		assertWithinWindow(t, qr, "portrait-queue-track", 390, 844)
	}

	// Switch to Spatial stage and open tuning popover; confirm everything stays within [0, 390]
	// and that Spatial bottom controls sit cleanly ABOVE portraitDock with zero vertical collision.
	if err := tt.Click(locales.PlayerSpatial()); err != nil {
		t.Fatalf("switch to portrait Spatial: %v", err)
	}
	mobileSettleFrames(tt, 6)
	assertNoHorizontalOverflowAccess(t, tt, "player-spatial-mobile", 390)
	if ctrlBtn, okC := tt.AccessByRole(ui.RoleButton, locales.PlayerSpatialControls()); okC {
		if dockBtn, okD := tt.AccessByRole(ui.RoleButton, locales.PlayerLyrics()); okD {
			if ctrlBtn.Bounds.Y+ctrlBtn.Bounds.H > dockBtn.Bounds.Y+0.5 {
				t.Errorf("[player-spatial-mobile] spatial controls (bottom=%.1f) collide with portraitDock (top=%.1f)",
					ctrlBtn.Bounds.Y+ctrlBtn.Bounds.H, dockBtn.Bounds.Y)
			}
		}
	}

	if err := tt.Click(locales.PlayerSpatialControls()); err != nil {
		t.Fatalf("open spatial tuning popover: %v", err)
	}
	mobileSettleFrames(tt, 6)
	assertNoHorizontalOverflowAccess(t, tt, "player-spatial-tuning-mobile", 390)

	// Close tuning popover, collapse fullscreen player.
	tt.Key(0, ui.KeyEscape)
	mobileSettleFrames(tt, 4)
	if err := tt.Click(locales.PlayerCollapse()); err != nil {
		t.Fatalf("collapse fullscreen player: %v", err)
	}
	mobileSettleFrames(tt, 6)
	if p.Expanded.Peek() {
		t.Fatal("fullscreen player did not collapse")
	}

	// Breakpoint crossings with active player: 390 -> 768 -> 1280 -> 390.
	for _, sz := range [][2]float32{{768, 1024}, {1280, 800}, {390, 844}} {
		tt.Resize(sz[0], sz[1])
		mobileSettleFrames(tt, 5)
		if !p.Origin.Valid() {
			t.Errorf("p.origin became invalid after resize to %.0fx%.0f", sz[0], sz[1])
		}
		assertZeroUntracked(t, tt, fmt.Sprintf("player-origin-%.0fx%.0f", sz[0], sz[1]))
	}
	// Expand and collapse once more on 390 after crossing back.
	if err := tt.Click("Orbit of Glass"); err != nil {
		t.Fatalf("re-expand after breakpoint crossings: %v", err)
	}
	mobileSettleFrames(tt, 6)
	if err := tt.Click(locales.PlayerCollapse()); err != nil {
		t.Fatalf("re-collapse after breakpoint crossings: %v", err)
	}
	mobileSettleFrames(tt, 6)
	if p.Expanded.Peek() {
		t.Fatal("player failed to collapse cleanly after breakpoint crossings")
	}
	assertZeroUntracked(t, tt, "player-mobile-final")
}

// TestMobileSafeAreaAndKeyboardInsets verifies native safe-area insets,
// keyboard insets, mobile Safari webSafeArea, and zero double-counting when
// both SetInsets and SetWebSafeArea are active simultaneously.
func TestMobileSafeAreaAndKeyboardInsets(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.Store.Server.Read = time.Now()
	a.Store.Server.Accounts = []client.Account{{Enabled: true, AppleLibrary: true}}
	a.Screen = ScreenHome
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Begin([]listening.Track{{ID: "sa-1", Title: "Safe Area Track", Artist: "Artist"}}, listening.Start{})
	p.Update(listening.Status{ID: "sa-1", Playing: true, Duration: 180 * time.Second})

	tt := stillTester(a.View, 390, 844)
	defer tt.Close()
	tt.SetScale(1)

	checkBounds := func(label string, winW, winH float32) {
		t.Helper()
		tabTop, hasTab := mobileTabBarTop(t, tt, winH)
		if !hasTab {
			t.Fatalf("[%s] mobile-tab-bar missing", label)
		}
		if mini, ok := mobileMiniPlayerRect(tt); ok {
			if mini.Y+mini.H > tabTop+0.5 {
				t.Errorf("[%s] mobile-player-bar (bottom=%.1f) overlaps mobile-tab-bar (top=%.1f)", label, mini.Y+mini.H, tabTop)
			}
			assertWithinWindow(t, mini, label+":mini-player", winW, winH)
		}
		if toastR, ok := tt.Find("Safe area notice"); ok {
			assertWithinWindow(t, toastR, label+":toast", winW, winH)
			if mini, okM := mobileMiniPlayerRect(tt); okM && toastR.Y+toastR.H > mini.Y+1 {
				t.Errorf("[%s] toast (bottom=%.1f) overlaps mobile-player-bar (top=%.1f)", label, toastR.Y+toastR.H, mini.Y)
			}
		}
		assertZeroUntracked(t, tt, label)
	}

	// 1. Native notch + home indicator (47 top, 34 bottom).
	tt.SetInsets(47, 0, 34, 0)
	a.SetWebSafeArea(ui.Insets{})
	a.Store.Notice = store.Notice{Text: "Safe area notice", At: a.uiCtx().Now()}
	a.Sync()
	mobileSettleFrames(tt, 4)
	tabTopNative, _ := mobileTabBarTop(t, tt, 844)
	if tabTopNative > 844-34-mobileTabBarBottom-mobileTabBarHeight+4 {
		t.Errorf("[native-insets] mobile-tab-bar top=%.1f did not clear 34 DIP bottom inset + floating gap", tabTopNative)
	}
	checkBounds("native-insets", 390, 844)

	// 2. Both SetInsets AND SetWebSafeArea set — ZERO double counting.
	a.SetWebSafeArea(ui.Insets{Top: 47, Bottom: 34})
	mobileSettleFrames(tt, 4)
	if ua := a.unappliedSafeArea(); ua != (ui.Insets{}) {
		t.Errorf("[both-insets] expected zero unappliedSafeArea to prevent double-counting, got %+v", ua)
	}
	tabTopBoth, _ := mobileTabBarTop(t, tt, 844)
	if math.Abs(float64(tabTopBoth-tabTopNative)) > 0.5 {
		t.Errorf("[both-insets] mobile-tab-bar shifted when webSafeArea duplicated native insets: %.1f -> %.1f", tabTopNative, tabTopBoth)
	}
	checkBounds("both-insets", 390, 844)

	// 3. Mobile Safari simulation: MyGo insets are 0, webSafeArea provides 47 top + 34 bottom.
	tt.SetInsets(0, 0, 0, 0)
	a.SetWebSafeArea(ui.Insets{Top: 47, Bottom: 34})
	mobileSettleFrames(tt, 4)
	if ua := a.unappliedSafeArea(); ua.Top != 47 || ua.Bottom != 34 {
		t.Errorf("[safari-web-insets] unappliedSafeArea=%+v, want Top=47 Bottom=34", ua)
	}
	tabTopWeb, _ := mobileTabBarTop(t, tt, 844)
	if tabTopWeb > 844-34-mobileTabBarBottom-mobileTabBarHeight+4 {
		t.Errorf("[safari-web-insets] mobile-tab-bar top=%.1f did not clear web bottom inset 34 + floating gap", tabTopWeb)
	}
	checkBounds("safari-web-insets", 390, 844)

	// 4. Virtual keyboard inset (47 top, 300 bottom) — bottom tab bar and
	// floating mini player yield while the keyboard is up so form/search
	// viewports aren't crushed, while toasts still clear the 300 DIP keyboard.
	tt.SetInsets(47, 0, 300, 0)
	a.SetWebSafeArea(ui.Insets{})
	mobileSettleFrames(tt, 4)
	if !a.keyboardOpen() {
		t.Errorf("[keyboard-inset] expected keyboardOpen()=true for 300 DIP bottom inset")
	}
	if _, hasTab := mobileTabBarTop(t, tt, 844); hasTab {
		t.Errorf("[keyboard-inset] mobile-tab-bar should yield while virtual keyboard is open")
	}
	if _, hasMini := mobileMiniPlayerRect(tt); hasMini {
		t.Errorf("[keyboard-inset] mobile-player-bar should yield while virtual keyboard is open")
	}
	if toastR, ok := tt.Find("Safe area notice"); ok {
		assertWithinWindow(t, toastR, "keyboard-inset:toast", 390, 844)
		if toastR.Y+toastR.H > 844-300+1 {
			t.Errorf("[keyboard-inset] toast (bottom=%.1f) overlaps 300 DIP keyboard (top=544)", toastR.Y+toastR.H)
		}
	}
	assertZeroUntracked(t, tt, "keyboard-inset")

	// 5. Fullscreen player respects safe areas cleanly.
	tt.SetInsets(47, 0, 34, 0)
	a.SetWebSafeArea(ui.Insets{Top: 47, Bottom: 34})
	mobileSettleFrames(tt, 4)
	if err := tt.Click("Safe Area Track"); err != nil {
		t.Fatalf("expand fullscreen player under safe area: %v", err)
	}
	mobileSettleFrames(tt, 6)
	assertNoHorizontalOverflowAccess(t, tt, "fullscreen-safe-area", 390)
	if collapse, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerCollapse()); ok && !collapse.Offscreen {
		if collapse.Bounds.Y < 47-1 {
			t.Errorf("[fullscreen-safe-area] collapse button Y=%.1f overlaps top notch inset 47", collapse.Bounds.Y)
		}
	}
	assertZeroUntracked(t, tt, "fullscreen-safe-area")
}

// TestPlayerSpatialRibbonDesktopCenteredAndSliderHeight guards against two
// desktop regressions introduced during mobile narrow-screen adaptation:
//  1. Wrapping the 16-channel Dolby Atmos ribbon in scrollXStrip without a
//     full-width centered outer row snapped the ribbon to the left edge on
//     wide desktop viewports instead of keeping it horizontally centered.
//  2. Expanding fullTimeline / deckVolume slider height to 36 DIP on desktop
//     shifted fullscreen deck spacing and overflowed the 32 DIP glassRow pill.
func TestPlayerSpatialRibbonDesktopCenteredAndSliderHeight(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	prefs := mode.DefaultSettings()
	prefs.Mode = mode.Standalone
	a, act := newTestApp(prefs)
	a.Act = applyingActions{fakeActions: act, app: a}
	p, cleanup := mobilePlaybackWithSpatial()
	defer cleanup()
	a.Player = p
	p.Expanded.Set(true)

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.SetScale(1)
	tt.Advance(500 * time.Millisecond)
	tt.MoveTo(ui.Point{X: 640, Y: 400})
	tt.Advance(250 * time.Millisecond)

	// 1. Desktop fullscreen player sliders must preserve original 20 DIP height.
	if tl, ok := tt.AccessByRole(ui.RoleSlider, locales.PlayerSeek()); !ok || tl.Offscreen {
		t.Fatalf("desktop fullscreen timeline slider missing")
	} else if math.Abs(float64(tl.Bounds.H-20)) > 0.5 {
		t.Errorf("desktop fullTimeline height=%.1f DIP, want 20.0 DIP", tl.Bounds.H)
	}
	if vol, ok := tt.AccessByRole(ui.RoleSlider, locales.PlayerVolume()); !ok || vol.Offscreen {
		t.Fatalf("desktop fullscreen volume slider missing")
	} else if math.Abs(float64(vol.Bounds.H-20)) > 0.5 {
		t.Errorf("desktop deckVolume height=%.1f DIP, want 20.0 DIP", vol.Bounds.H)
	}

	// 2. Desktop Spatial Stage 16-channel ribbon must stay horizontally centered
	// across the 1280 DIP window (midpoint ~= 640 DIP).
	if err := tt.Click(locales.PlayerSpatial()); err != nil {
		t.Fatalf("open spatial stage: %v", err)
	}
	tt.Advance(450 * time.Millisecond)

	firstCh, okFirst := tt.AccessByRole(ui.RoleButton, locales.PlayerSpatialObjectLabel(1))
	muteAll, okBulk := tt.AccessByRole(ui.RoleButton, locales.PlayerSpatialMuteAll())
	if !okFirst || !okBulk || firstCh.Offscreen || muteAll.Offscreen {
		t.Fatalf("spatial channel ribbon controls missing on 1280x800 (first=%v bulk=%v)", okFirst, okBulk)
	}
	ribbonCenterX := (firstCh.Bounds.X + (muteAll.Bounds.X + muteAll.Bounds.W)) / 2
	if math.Abs(float64(ribbonCenterX-640)) > 2.0 {
		t.Errorf("desktop spatial ribbon off-center: left=%.1f right=%.1f center=%.1f (want ~640.0)",
			firstCh.Bounds.X, muteAll.Bounds.X+muteAll.Bounds.W, ribbonCenterX)
	}

	// 3. On narrow mobile (390x844), ribbon stays clamped inside viewport with
	// zero horizontal overflow.
	tt.Resize(390, 844)
	mobileSettleFrames(tt, 6)
	if !p.Expanded.Peek() {
		t.Fatal("player collapsed unexpectedly on resize to 390x844")
	}
	assertNoHorizontalOverflowAccess(t, tt, "spatial-ribbon-mobile", 390)
}

// TestMobilePlayerBarLiveProgressAndToggle verifies that mobilePlayerBar binds
// its hairline progress indicator to live p.State position ticks (including
// clamping and zero-duration / track-transition resets) and binds mobile-toggle
// to p.Playing() so loading, pausing during load, and load failures stay in
// sync with p.toggle.
func TestMobilePlayerBarLiveProgressAndToggle(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	a.Store.Server.Read = time.Now()
	a.Store.Server.Accounts = []client.Account{{Enabled: true, AppleLibrary: true}}
	a.Screen = ScreenHome

	p := NewPlayback()
	var sent []string
	p.Send = func(cmd string, _ float64) { sent = append(sent, cmd) }
	a.Player = p
	p.Available.Set(true)
	tracks := []listening.Track{
		{ID: "t1", Title: "Track One", Artist: "Artist", Duration: 180 * time.Second},
		{ID: "t2", Title: "Track Two", Artist: "Artist", Duration: 200 * time.Second},
	}
	p.Begin(tracks, listening.Start{Index: 0})

	// Start in loading state: decoder reports Playing=false while applyStatus
	// sets p.playing=true so transport controls can pause before playback starts.
	p.Update(listening.Status{
		ID:       "t1",
		Index:    0,
		Loading:  true,
		Playing:  false,
		Duration: 180 * time.Second,
	})

	tt := stillTester(a.View, 390, 844)
	defer tt.Close()
	tt.SetScale(1)
	mobileSettleFrames(tt, 4)

	mobileToggle := func() (label string, bounds ui.Rect, ok bool) {
		t.Helper()
		nextInfo, okN := tt.AccessByRole(ui.RoleButton, locales.PlayerNext())
		if !okN || nextInfo.Offscreen {
			return "", ui.Rect{}, false
		}
		for _, lbl := range []string{locales.PlayerPause(), locales.PlayerPlay()} {
			if info, okB := tt.AccessByRole(ui.RoleButton, lbl); okB && !info.Offscreen &&
				math.Abs(float64(info.Bounds.Center().Y-nextInfo.Bounds.Center().Y)) <= 12 {
				return lbl, info.Bounds, true
			}
		}
		return "", ui.Rect{}, false
	}

	progressWidths := func() (trackW, fillW float32) {
		t.Helper()
		mini, okM := mobileMiniPlayerRect(tt)
		if !okM {
			t.Fatal("mobile-player-bar missing")
		}
		var hasTrack bool
		var trackX, trackY float32
		for _, op := range tt.Scene().Ops {
			if op.Kind != 0 || op.Rect.W <= 0 || math.Abs(float64(op.Rect.H-2)) > 0.5 {
				continue
			}
			if op.Rect.Y < mini.Y+mini.H-8 || op.Rect.Y > mini.Y+mini.H+2 {
				continue
			}
			if !hasTrack {
				if op.Rect.W >= 100 {
					hasTrack = true
					trackX, trackY, trackW = op.Rect.X, op.Rect.Y, op.Rect.W
				}
				continue
			}
			if math.Abs(float64(op.Rect.X-trackX)) <= 0.5 && math.Abs(float64(op.Rect.Y-trackY)) <= 0.5 {
				fillW = op.Rect.W
			}
		}
		if !hasTrack {
			t.Fatal("mobile-player-bar hairline progress track not found in scene")
		}
		return trackW, fillW
	}

	// 1. While loading (Loading=true, Playing=false), mobile-toggle must show Pause.
	lbl, toggleBounds, ok := mobileToggle()
	if !ok {
		t.Fatal("mobile-toggle button missing while loading")
	}
	if lbl != locales.PlayerPause() {
		t.Errorf("mobile-toggle label while loading = %q, want %q", lbl, locales.PlayerPause())
	}

	// 2. Tapping mobile-toggle during loading pauses playback and switches label to Play.
	tt.ClickAt(toggleBounds.Center())
	mobileSettleFrames(tt, 2)
	if p.Playing() {
		t.Errorf("expected p.Playing()=false after tapping mobile-toggle during loading")
	}
	if len(sent) != 1 || sent[0] != "pause" {
		t.Errorf("sent commands after tapping mobile-toggle during load = %v, want [pause]", sent)
	}
	if lbl, _, ok := mobileToggle(); !ok || lbl != locales.PlayerPlay() {
		t.Errorf("mobile-toggle label after pausing during load = %q (ok=%v), want %q", lbl, ok, locales.PlayerPlay())
	}

	// 3. Starting playback and advancing Position-only ticks (suppressed on p.status,
	// emitted only on p.State) must update the hairline progress bar width.
	p.Update(listening.Status{
		ID:       "t1",
		Index:    0,
		Loading:  false,
		Playing:  true,
		Position: 0,
		Duration: 180 * time.Second,
	})
	mobileSettleFrames(tt, 2)
	trackW, fill0 := progressWidths()
	if fill0 > 0.5 {
		t.Errorf("expected 0%% progress fill at 0s, got %.2f / %.2f", fill0, trackW)
	}

	p.Update(listening.Status{
		ID:       "t1",
		Index:    0,
		Loading:  false,
		Playing:  true,
		Position: 45 * time.Second,
		Duration: 180 * time.Second,
	})
	mobileSettleFrames(tt, 2)
	_, fill25 := progressWidths()
	want25 := trackW * 0.25
	if math.Abs(float64(fill25-want25)) > 1.5 {
		t.Errorf("progress fill at 45s/180s = %.2f, want ~%.2f (25%% of %.2f)", fill25, want25, trackW)
	}

	p.Update(listening.Status{
		ID:       "t1",
		Index:    0,
		Loading:  false,
		Playing:  true,
		Position: 135 * time.Second,
		Duration: 180 * time.Second,
	})
	mobileSettleFrames(tt, 2)
	_, fill75 := progressWidths()
	want75 := trackW * 0.75
	if math.Abs(float64(fill75-want75)) > 1.5 {
		t.Errorf("progress fill at 135s/180s = %.2f, want ~%.2f (75%% of %.2f)", fill75, want75, trackW)
	}

	// 4. Clamping edge cases: Position > Duration -> 100%, Position < 0 -> 0%, Duration <= 0 -> 0%.
	p.Update(listening.Status{
		ID:       "t1",
		Index:    0,
		Playing:  true,
		Position: 240 * time.Second,
		Duration: 180 * time.Second,
	})
	mobileSettleFrames(tt, 2)
	_, fillOver := progressWidths()
	if math.Abs(float64(fillOver-trackW)) > 1.5 {
		t.Errorf("progress fill for Position > Duration = %.2f, want clamped %.2f", fillOver, trackW)
	}

	p.Update(listening.Status{
		ID:       "t1",
		Index:    0,
		Playing:  true,
		Position: -5 * time.Second,
		Duration: 180 * time.Second,
	})
	mobileSettleFrames(tt, 2)
	_, fillNeg := progressWidths()
	if fillNeg > 0.5 {
		t.Errorf("progress fill for negative Position = %.2f, want 0", fillNeg)
	}

	// Track transition with zero duration resets progress to 0% and shows Pause while loading.
	p.Update(listening.Status{
		ID:       "t2",
		Index:    1,
		Loading:  true,
		Playing:  false,
		Position: 0,
		Duration: 0,
	})
	mobileSettleFrames(tt, 2)
	_, fillZero := progressWidths()
	if fillZero > 0.5 {
		t.Errorf("progress fill during track transition = %.2f, want 0", fillZero)
	}
	if lbl, _, ok := mobileToggle(); !ok || lbl != locales.PlayerPause() {
		t.Errorf("mobile-toggle label during track transition load = %q (ok=%v), want %q", lbl, ok, locales.PlayerPause())
	}

	// 5. Track load failure returns mobile-toggle to Play.
	p.Update(listening.Status{
		ID:      "t2",
		Index:   1,
		Loading: false,
		Playing: false,
		Failure: "stream unavailable",
	})
	mobileSettleFrames(tt, 2)
	if lbl, _, ok := mobileToggle(); !ok || lbl != locales.PlayerPlay() {
		t.Errorf("mobile-toggle label after load failure = %q (ok=%v), want %q", lbl, ok, locales.PlayerPlay())
	}

	assertZeroUntracked(t, tt, "mobile-player-live-signals")
}
