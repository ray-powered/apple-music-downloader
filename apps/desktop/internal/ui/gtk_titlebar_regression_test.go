//go:build !js

package ui

import (
	"context"
	"image"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/accounts"
	"amdl/internal/api"
	"amdl/internal/applelibrary"
	"amdl/internal/client"
	"amdl/internal/config"
	"amdl/internal/db"
	"amdl/internal/db/dbtest"
	"amdl/internal/domain"
	"amdl/internal/events"
	"amdl/internal/jobs"
)

var gtkRightTitleBar = ui.TitleBar{Height: 52, Right: 112, ControlsRight: 10, Bottom: 52}

func assertClearsRightWindowButtons(t *testing.T, label string, b ui.Rect, winW float32, bar ui.TitleBar) {
	t.Helper()
	maxRight := winW - (bar.Right + uikit.CaptionGap)
	if b.X+b.W > maxRight+0.5 {
		t.Fatalf("%s overlaps right window buttons: right=%.1f > %.1f (bounds=%+v winW=%.0f bar=%+v)",
			label, b.X+b.W, maxRight, b, winW, bar)
	}
}

func TestGTKTitleBarSetupCloseAndSkipClearWindowButtons(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("remote setup close button", func(t *testing.T) {
		const winW = float32(1280)
		a, _, tt, _, _ := setupApp(t, remoteSettings(), mode.Remote)
		defer tt.Close()
		tt.SetTitleBar(gtkRightTitleBar)
		tt.Frame()

		closeNode, ok := tt.AccessByRole(ui.RoleButton, locales.ActionClose())
		if !ok || closeNode.Offscreen {
			t.Fatalf("missing setup Close button")
		}
		assertClearsRightWindowButtons(t, "setup-close", closeNode.Bounds, winW, gtkRightTitleBar)

		// Without right-side controls (macOS), Close keeps its 18 DIP trailing pad.
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78})
		tt.Frame()
		closeNode, ok = tt.AccessByRole(ui.RoleButton, locales.ActionClose())
		if !ok || closeNode.Offscreen {
			t.Fatalf("missing setup Close button on macOS titlebar")
		}
		gotRight := closeNode.Bounds.X + closeNode.Bounds.W
		if wantRight := winW - 18; gotRight < wantRight-1 || gotRight > wantRight+1 {
			t.Fatalf("macOS setup-close right=%.1f, want ~%.1f (bounds=%+v)", gotRight, wantRight, closeNode.Bounds)
		}
		_ = a
	})

	t.Run("release welcome skip button", func(t *testing.T) {
		const winW = float32(1280)
		s := mode.DefaultSettings()
		s.Mode = mode.Standalone
		a, _ := newTestApp(s)
		a.AppVersion = "v2.8.0"
		a.Store.Upgrades.Loaded = true
		a.Store.Upgrades.Tools = []client.UpgradeTool{
			{
				ID:         client.UpgradeToolFaststartM4A,
				MinVersion: "2.5.0",
				State:      client.UpgradeStateIdle,
				Options:    client.UpgradeOptions{Scope: client.UpgradeScopeDB, PreserveModTime: client.UpgradeBoolPtr(true)},
				Probe:      &client.UpgradeProbeSummary{Scanned: 1420, Actionable: 312, Compliant: 1108, Scope: client.UpgradeScopeDB},
			},
		}
		a.OpenReleaseUpgrade(true, nil, true, true)
		tt := stillTester(a.View, winW, 800)
		defer tt.Close()
		tt.SetTitleBar(gtkRightTitleBar)
		tt.Frame()

		skipNode, ok := tt.AccessByRole(ui.RoleButton, locales.UpgradeWelcomeSkip())
		if !ok || skipNode.Offscreen {
			t.Fatalf("missing release welcome Skip button: texts=%q", tt.Texts())
		}
		assertClearsRightWindowButtons(t, "skip-welcome", skipNode.Bounds, winW, gtkRightTitleBar)
	})
}

func TestGTKTitleBarNarrowDesktopWindowClearsControls(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("non-album screen starts below titlebar", func(t *testing.T) {
		a, _ := newTestApp(remoteSettings())
		a.Go(ScreenRecognize)
		tt := stillTester(a.View, 580, 700)
		defer tt.Close()
		tt.SetTitleBar(gtkRightTitleBar)
		tt.Frame()

		heading, ok := tt.Find(locales.NavRecognize())
		if !ok {
			t.Fatalf("missing Recognize heading: texts=%q", tt.Texts())
		}
		if heading.Y < gtkRightTitleBar.Height-0.5 {
			t.Fatalf("Recognize heading under GTK titlebar: Y=%.1f < %.1f (bounds=%+v)",
				heading.Y, gtkRightTitleBar.Height, heading)
		}
	})

	t.Run("album titlebar actions clear right buttons", func(t *testing.T) {
		const winW = float32(580)
		a, _ := newTestApp(remoteSettings())
		a.Screen = ScreenAlbum
		a.trail = []Screen{ScreenHome}
		a.Store.Search.Album.ID = "1857845141"
		a.Store.Search.Album.Status = store.SearchReady
		a.Store.Search.Album.Hit = client.SearchHit{Type: "album", ID: "1857845141", Name: "Suisei", ArtistName: "Hoshimachi Suisei", URL: "https://music.apple.com/jp/album/1857845141"}
		a.Store.Search.Album.Album = client.Album{
			ID: "1857845141", Title: "Suisei", ArtistName: "Hoshimachi Suisei", Storefront: "jp", TrackCount: 1,
			Tracks: []client.AlbumTrack{{ID: "1857845142", TrackNumber: 1, Name: "Suisei", DurationMS: 225000}},
		}
		tt := stillTester(a.View, winW, 700)
		defer tt.Close()
		tt.SetTitleBar(gtkRightTitleBar)
		tt.Advance(200 * time.Millisecond)

		var checked int
		for _, node := range tt.AccessAll() {
			if (node.Role != ui.RoleButton && node.Role != ui.RoleMenuButton) || node.Offscreen || node.Bounds.W <= 0 || node.Bounds.H <= 0 {
				continue
			}
			if node.Bounds.Y < gtkRightTitleBar.Height && node.Bounds.X > winW/2 {
				assertClearsRightWindowButtons(t, "album-action:"+node.Name, node.Bounds, winW, gtkRightTitleBar)
				checked++
			}
		}
		if checked == 0 {
			t.Fatalf("expected at least one right-side album titlebar action button to inspect")
		}
	})
}

func TestGTKTitleBarNarrowNowPlayingClearsControls(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	const winW = float32(640)
	a, _ := newTestApp(remoteSettings())
	p := NewPlayback()
	a.Player = p
	p.Available.Set(true)
	p.Begin([]listening.Track{{ID: "t1", Title: "Chatter Chatter", Artist: "Houshou Marine"}}, listening.Start{})
	p.Update(listening.Status{ID: "t1", Playing: true, Duration: 3 * time.Minute})
	p.Expanded.Set(true)
	p.TogglePortraitPane(queuePane)

	tt := stillTester(a.View, winW, 560)
	defer tt.Close()
	tt.SetTitleBar(gtkRightTitleBar)
	tt.Advance(400 * time.Millisecond)

	collapse, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerCollapse())
	if !ok || collapse.Offscreen {
		t.Fatalf("missing portrait collapse button in narrow Now Playing")
	}
	assertClearsRightWindowButtons(t, "portrait-collapse", collapse.Bounds, winW, gtkRightTitleBar)

	toggle, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerPause())
	if !ok || toggle.Offscreen {
		t.Fatalf("missing portrait pause button in narrow Now Playing")
	}
	assertClearsRightWindowButtons(t, "portrait-toggle", toggle.Bounds, winW, gtkRightTitleBar)
}

func TestGTKTitleBarDialogStaysBelowTitleBar(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a := settingsWindowApp()
	a.GoSettings("rules")
	a.OpenRuleSheet("")
	tt := stillTester(a.View, 390, 560)
	defer tt.Close()
	tt.SetTitleBar(gtkRightTitleBar)
	mobileSettleFrames(tt, 6)

	panel, ok := tt.AccessByRole(ui.RoleDialog, "")
	if !ok || panel.Offscreen {
		t.Fatalf("missing rule dialog panel")
	}
	if panel.Bounds.Y < gtkRightTitleBar.Height-0.5 {
		t.Fatalf("dialog panel extends under GTK titlebar: Y=%.1f < %.1f (bounds=%+v)",
			panel.Bounds.Y, gtkRightTitleBar.Height, panel.Bounds)
	}
}

func TestGTKTitleBarDownloadSheetContainmentAndBackdropDismiss(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	ctx := context.Background()
	now := time.Now().UTC()

	newPartialAlbumHarness := func(t *testing.T) (*App, *db.Store, *atomic.Int32, func(func() bool), client.SearchHit) {
		t.Helper()
		cfg := config.Default()
		cfg.Download.OverwriteExisting = false
		cfg.Download.QualityPriority = []string{"ec3", "alac", "aac"}
		dbStore := dbtest.Open(t)
		cfgStore := config.NewStore(cfg)
		logger := slog.New(slog.DiscardHandler)
		hub := events.NewHub()
		mgr := jobs.NewManager(dbStore, hub, uiResetNopProcessor{}, 1, logger)
		mgr.SetConfig(cfgStore.Get)
		wrapper := struct{ api.WrapperService }{}
		acc := accounts.New(dbStore, wrapper, nil, cfgStore.Get, logger)
		server, err := api.New(api.Deps{
			Config: cfgStore, Store: dbStore, Manager: mgr, Hub: hub, Logger: logger,
			Accounts: acc, AppleLibrary: applelibrary.NewSet(cfgStore, nil, nil, dbStore, acc, logger),
			Wrapper: wrapper, Quality: struct{ api.QualityService }{},
			LibrarySync: struct{ api.LibrarySyncService }{}, Catalog: struct{ api.CatalogService }{},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(server.EndStreams)
		routes := server.Routes()

		var posts atomic.Int32
		rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Body != nil {
				defer r.Body.Close()
			}
			if r.Header.Get("Accept") == "text/event-stream" {
				<-r.Context().Done()
				return nil, r.Context().Err()
			}
			if r.Method == http.MethodPost {
				posts.Add(1)
			}
			rec := httptest.NewRecorder()
			routes.ServeHTTP(rec, r)
			return rec.Result(), nil
		})
		c := testkit.Client(t, "http://amdl.test", rt)
		a, run := threadApp(t, remoteSettings(), c, rt)
		a.Screen = ScreenHome
		a.Settings.HideSidebar = true
		a.Store.WatchConfig()
		run(func() bool { return a.Store.Loaded && (a.Store.Config.Values != nil || a.Store.Config.Err != "") })
		if err := a.Store.Config.Err; err != "" {
			t.Fatal(err)
		}
		a.Store.Conn.Phase = client.Live

		const albID = "alb-gtk-overflow"
		if _, err := dbStore.AddAlbum(ctx, db.AlbumAdd{
			ID: albID, WantedAll: true, Source: domain.SourceManual, Now: now,
		}); err != nil {
			t.Fatal(err)
		}
		songs := []string{"s1", "s2", "s3", "s4", "s5", "s6"}
		tracks := make([]domain.Track, len(songs))
		for i, sid := range songs {
			tracks[i] = domain.Track{SongID: sid, DiscNumber: 1, TrackNumber: i + 1, SongNumber: i + 1, Name: "Track " + sid}
		}
		if err := dbStore.ApplyAlbumRead(ctx, db.AlbumRead{
			Album:      domain.Album{ID: albID, Name: "Partial Album", ArtistName: "Band", ReleaseTrackCount: len(songs)},
			Tracks:     tracks,
			Storefront: "jp",
			Now:        now,
		}); err != nil {
			t.Fatal(err)
		}
		for i := range 4 {
			key := domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: albID, SongID: songs[i], Slot: domain.SlotMain}
			if err := dbStore.MarkFileDone(ctx, key, db.FileOutcome{
				Path: "/music/" + songs[i] + ".m4a", Codec: "alac", FileSize: 3000, Now: now,
			}); err != nil {
				t.Fatal(err)
			}
		}
		hit := client.SearchHit{
			Type:        "album",
			ID:          albID,
			Name:        "Partial Album",
			ArtistName:  "Band",
			URL:         "https://music.apple.com/jp/album/partial-album/" + albID,
			AudioTraits: []string{"atmos", "lossless"},
			Resource: &domain.ResourceMark{
				Kind:         domain.ResourceAlbum,
				ID:           albID,
				State:        domain.RecordPartial,
				TracksDone:   4,
				TracksWanted: 6,
				WantedAll:    true,
			},
		}
		return a, dbStore, &posts, run, hit
	}

	assertContained := func(t *testing.T, label string, inner, outer ui.Rect) {
		t.Helper()
		if inner.X < outer.X-0.5 || inner.X+inner.W > outer.X+outer.W+0.5 ||
			inner.Y < outer.Y-0.5 || inner.Y+inner.H > outer.Y+outer.H+0.5 {
			t.Fatalf("%s escapes dialog panel: button=%+v panel=%+v", label, inner, outer)
		}
	}

	for _, vp := range []struct {
		name string
		w, h float32
		back bool
	}{
		{name: "580x510", w: 580, h: 510, back: true},
		{name: "820x460", w: 820, h: 460},
	} {
		t.Run(vp.name, func(t *testing.T) {
			a, dbStore, posts, run, hit := newPartialAlbumHarness(t)
			tt := stillTester(a.View, vp.w, vp.h)
			defer tt.Close()
			tt.SetTitleBar(gtkRightTitleBar)
			tt.Frame()

			a.download(hit)
			if a.asking == nil || a.asking.overwriteSig == nil {
				t.Fatal("expected partial album download sheet with overwriteSig")
			}
			sig := a.asking.overwriteSig
			run(func() bool { return sig.Peek().Loaded || sig.Peek().Err != "" })
			if err := sig.Peek().Err; err != "" {
				t.Fatalf("overwrite preview: %s", err)
			}
			mobileSettleFrames(tt, 6)

			if err := tt.Click(locales.DownloadSheetAllTracks()); err != nil {
				t.Fatalf("click All tracks: %v", err)
			}
			mobileSettleFrames(tt, 6)

			panel, ok := tt.AccessByRole(ui.RoleDialog, "")
			if !ok || panel.Offscreen {
				t.Fatal("missing download dialog panel")
			}
			cancelBtn, ok := tt.AccessByRole(ui.RoleButton, locales.ActionCancel())
			if !ok || cancelBtn.Offscreen {
				t.Fatal("missing Cancel button")
			}
			againBtn, ok := tt.AccessByRole(ui.RoleButton, locales.ActionDownloadAgain())
			if !ok || againBtn.Offscreen {
				t.Fatalf("missing Download again button")
			}
			assertContained(t, "Cancel", cancelBtn.Bounds, panel.Bounds)
			assertContained(t, "Download again", againBtn.Bounds, panel.Bounds)

			if vp.back {
				clickY := min(vp.h-4, panel.Bounds.Y+panel.Bounds.H+12)
				if clickY <= panel.Bounds.Y+panel.Bounds.H+1 {
					t.Fatalf("no backdrop space below panel to click: panel=%+v vpH=%.0f", panel.Bounds, vp.h)
				}
				tt.ClickAt(ui.Point{X: againBtn.Bounds.X + againBtn.Bounds.W/2, Y: clickY})
				mobileSettleFrames(tt, 4)
				if a.sig.downloadOpen.Peek() {
					t.Fatal("expected backdrop click below dialog panel to dismiss sheet")
				}
				if got := posts.Load(); got != 0 {
					t.Fatalf("backdrop click sent %d POST request(s), want 0", got)
				}
				if runs, total, err := dbStore.ListJobs(ctx, db.JobListFilter{}); err != nil || total != 0 || len(runs) != 0 {
					t.Fatalf("backdrop click queued jobs: total=%d runs=%+v err=%v", total, runs, err)
				}
			}
		})
	}
}

func TestGTKTitleBarNarrowNowPlayingArtworkHandleCentered(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	const winW = float32(640)
	cases := []struct {
		name string
		bar  ui.TitleBar
	}{
		{name: "no controls", bar: ui.TitleBar{}},
		{name: "GTK right", bar: gtkRightTitleBar},
		{name: "GTK left", bar: ui.TitleBar{Height: 52, Left: 112}},
		{name: "macOS left", bar: ui.TitleBar{Height: 52, Left: 78}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newTestApp(remoteSettings())
			a.FlatBackdrop = true
			p := NewPlayback()
			a.Player = p
			p.Available.Set(true)
			p.Begin([]listening.Track{{ID: "t1", Title: "Chatter Chatter", Artist: "Houshou Marine"}}, listening.Start{})
			p.Update(listening.Status{ID: "t1", Playing: true, Duration: 3 * time.Minute})
			p.Expanded.Set(true)

			tt := stillTester(a.View, winW, 560)
			defer tt.Close()
			tt.SetScale(1)
			tt.SetDark(true)
			tt.SetTitleBar(tc.bar)
			tt.Advance(400 * time.Millisecond)

			collapse, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerCollapse())
			if !ok || collapse.Offscreen {
				t.Fatalf("missing portrait collapse button in narrow artwork view")
			}
			if tc.bar.Left > 0 {
				minLeft := tc.bar.Left + uikit.CaptionGap
				if collapse.Bounds.X < minLeft-0.5 {
					t.Fatalf("portrait-collapse overlaps left window buttons: X=%.1f < %.1f (bounds=%+v)",
						collapse.Bounds.X, minLeft, collapse.Bounds)
				}
			}

			strip := tt.ImageRegion(image.Rect(0, 24, int(winW), 36))
			bg := strip.RGBAAt(200, 30)
			lum := func(x, y int) int {
				c := strip.RGBAAt(x, y)
				return int(c.R) + int(c.G) + int(c.B)
			}
			bgLum := lum(200, 30)
			minX, maxX := int(winW), -1
			for y := 24; y < 36; y++ {
				for x := 180; x < 460; x++ {
					if lum(x, y)-bgLum > 30 {
						if x < minX {
							minX = x
						}
						if x > maxX {
							maxX = x
						}
					}
				}
			}
			if maxX < minX {
				t.Fatalf("could not find 36x4 artwork handle pixels in top bar strip (bg=%v bgLum=%d)", bg, bgLum)
			}
			width := maxX - minX + 1
			if width < 32 || width > 40 {
				t.Fatalf("measured handle width=%d px (minX=%d maxX=%d), want ~36", width, minX, maxX)
			}
			center := float32(minX+maxX) / 2.0
			if diff := center - winW/2; diff < -1.0 || diff > 1.0 {
				t.Fatalf("artwork handle center=%.1f, want %.1f (minX=%d maxX=%d bar=%+v)",
					center, winW/2, minX, maxX, tc.bar)
			}
			if collapse.Bounds.X+collapse.Bounds.W > float32(minX)+0.5 {
				t.Fatalf("portrait-collapse overlaps handle: collapseRight=%.1f > handleMinX=%d",
					collapse.Bounds.X+collapse.Bounds.W, minX)
			}
		})
	}
}
