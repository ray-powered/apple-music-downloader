//go:build !js

package ui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/playerstate"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
	"amdl/internal/themes"
)

func init() {
	gpuDiffRegisterExtraSuite(runGPUDiffDeepCoverageSuites)
}

// runGPUDiffDeepCoverageSuites extends the hardware-GPU visual diff matrix to
// cover every remaining major UI surface identified by Go compiler coverage:
//   - Upgrade & Migration Wizard stepped pipeline + FLAC tool guide
//   - Sync Guide modal + Local Setup screen
//   - Artist Detail page + shelf tabs + 2D keyboard navigation + storefront picker
//   - Populated Apple Library (Albums/Songs/Playlists) + filter + Bulk Download modal
//   - Catalog Album + Download Options modal + Multi-disc + Error activity log
//   - Fullscreen Player rich synced lyrics + lyric options + quality menu/editor + credits + spatial tuning popover
//   - Custom Theme Editor + Wallpaper settings + Queue Records + Queue Clear modal
//   - Tablet 768x1024 overlay drawer + Mobile 390x844 full adaptive matrix (album/settings drilldown/portrait player/safe-area+keyboard)
func runGPUDiffDeepCoverageSuites(sess *gpuDiffSession, theme string) {
	t := sess.t
	scale := sess.scale

	// A. Upgrade & Migration Wizard stepped pipeline (setup_upgrade*.go)
	if sess.wantSuite("desktop", []string{"setup", "upgrade", "modals", "actions"}, "upgrade-wizard-step1-1280", "upgrade-wizard-step2-1280", "upgrade-wizard-step3-1280", "upgrade-wizard-step4-1280", "upgrade-wizard-step5-1280") {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Store.Conn.Phase = client.Live
		a.Store.Server.Read = gpuDiffFixedNow
		a.Store.Upgrades.Loaded = true
		a.Store.Upgrades.Tools = []client.UpgradeTool{{
			ID:                 client.UpgradeToolFaststartM4A,
			MinVersion:         "2.5.0",
			State:              client.UpgradeStateIdle,
			SupportsTagPadding: true,
			Options: client.UpgradeOptions{
				Scope:           client.UpgradeScopeDB,
				PreserveModTime: client.UpgradeBoolPtr(true),
			},
			Probe: &client.UpgradeProbeSummary{
				Scanned:        1420,
				Actionable:     312,
				Compliant:      1108,
				EstimatedBytes: 184 * (1 << 30) / 10,
				Scope:          client.UpgradeScopeDB,
			},
		}}
		a.OpenUpgradePipeline(&mode.LegacyWrapper{
			WrapperAddress:  "127.0.0.1:10020",
			HasWrapperToken: true,
			HasWrapperDir:   true,
			PrefillEmail:    "listener@example.com",
		}, true, true)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 6)
		hasWizardBtn := func(label string) bool {
			btn, ok := tt.AccessByRole(ui.RoleButton, label)
			return ok && !btn.Offscreen && btn.Bounds.W > 0 && btn.Bounds.H > 0
		}
		steps := []struct {
			id, kind, desc string
			tags           []string
			stage          upgradePipelineStage
			step           int
			wantBack       bool
			wantBtn        string
			wantText       string
			advanceBtn     string
		}{
			{
				id: "upgrade-wizard-step1-1280", kind: "screen", tags: []string{"setup", "upgrade", "modals"},
				desc:  "Desktop 1280x800 Upgrade Pipeline wizard step 1",
				stage: upgradeStageLegacy, step: 0, wantBack: false,
				wantBtn: locales.UpgradeStepNext(), advanceBtn: locales.UpgradeStepNext(),
			},
			{
				id: "upgrade-wizard-step2-1280", kind: "action", tags: []string{"setup", "upgrade", "actions"},
				desc:  "Desktop 1280x800 Upgrade Pipeline wizard step 2 (legacy wrapper confirm)",
				stage: upgradeStageLegacy, step: 1, wantBack: true,
				wantBtn: locales.SetupUpgradeClearAction(), wantText: locales.SetupUpgradeStepConfirmTitle(),
				advanceBtn: locales.UpgradeStepSkipStage(),
			},
			{
				id: "upgrade-wizard-step3-1280", kind: "action", tags: []string{"setup", "upgrade", "actions"},
				desc:  "Desktop 1280x800 Upgrade Pipeline wizard step 3 (Faststart M4A overview)",
				stage: upgradeStageFaststart, step: 0, wantBack: true,
				wantBtn: locales.UpgradeStepNext(), wantText: locales.UpgradeFaststartTitle(),
				advanceBtn: locales.UpgradeStepNext(),
			},
			{
				id: "upgrade-wizard-step4-1280", kind: "action", tags: []string{"setup", "upgrade", "actions"},
				desc:  "Desktop 1280x800 Upgrade Pipeline wizard step 4 (Faststart M4A impacts)",
				stage: upgradeStageFaststart, step: 1, wantBack: true,
				wantBtn: locales.UpgradeStepNext(), wantText: locales.UpgradeStepEffectsTitle(),
				advanceBtn: locales.UpgradeStepNext(),
			},
			{
				id: "upgrade-wizard-step5-1280", kind: "action", tags: []string{"setup", "upgrade", "actions"},
				desc:  "Desktop 1280x800 Upgrade Pipeline wizard step 5 (Faststart M4A scope & start)",
				stage: upgradeStageFaststart, step: 2, wantBack: true,
				wantBtn: locales.UpgradeStartAction(312), wantText: locales.UpgradeStepConfirmTitle(),
			},
		}
		for _, st := range steps {
			if a.Screen != ScreenSetup || a.currentUpgradeStage() != st.stage || a.su.UpgradeStep != st.step {
				t.Fatalf("%s (%s): unexpected wizard state screen=%v stage=%q step=%d, want ScreenSetup/%q/%d",
					st.id, gpuDiffLocale(), a.Screen, a.currentUpgradeStage(), a.su.UpgradeStep, st.stage, st.step)
			}
			if hasWizardBtn(locales.NavHome()) {
				t.Fatalf("%s (%s): exited upgrade wizard to Home", st.id, gpuDiffLocale())
			}
			if hasWizardBtn(locales.UpgradeStepPrev()) != st.wantBack {
				t.Fatalf("%s (%s): Back button visible=%v, want %v", st.id, gpuDiffLocale(), hasWizardBtn(locales.UpgradeStepPrev()), st.wantBack)
			}
			if btn, ok := tt.AccessByRole(ui.RoleButton, st.wantBtn); !ok || btn.Offscreen || btn.Disabled || btn.Bounds.W <= 0 || btn.Bounds.H <= 0 {
				t.Fatalf("%s (%s): missing enabled localized button %q", st.id, gpuDiffLocale(), st.wantBtn)
			}
			if st.wantText != "" && !tt.HasText(st.wantText) {
				t.Fatalf("%s (%s): missing expected localized text %q", st.id, gpuDiffLocale(), st.wantText)
			}
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: st.id, Group: "desktop", Kind: st.kind, Tags: st.tags,
				Description: st.desc,
				Width:       1280, Height: 800, Theme: theme,
			})
			if st.advanceBtn != "" {
				btn, ok := tt.AccessByRole(ui.RoleButton, st.advanceBtn)
				if !ok || btn.Offscreen || btn.Disabled || btn.Bounds.W <= 0 || btn.Bounds.H <= 0 {
					t.Fatalf("%s (%s): missing localized advance button %q", st.id, gpuDiffLocale(), st.advanceBtn)
				}
				tt.ClickAt(btn.Bounds.Center())
				gpuDiffSettle(tt, 5)
			}
		}
		tt.Close()
	}

	// A2. Standalone FLAC Upgrade Tool Guide
	if sess.wantSuite("desktop", []string{"setup", "upgrade", "modals", "actions", "auto-control"}, "upgrade-flac-guide-1280") {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Store.Conn.Phase = client.Live
		a.Store.Server.Read = gpuDiffFixedNow
		a.OpenUpgradeToolGuide(client.UpgradeToolALACToFLAC, false)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 6)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "upgrade-flac-guide-1280", Group: "desktop", Kind: "screen", Tags: []string{"setup", "upgrade", "modals"},
			Description: "Desktop 1280x800 ALAC-to-FLAC upgrade tool guide",
			Width:       1280, Height: 800, Theme: theme,
		})
		gpuDiffCrawlDiscoveredControls(sess, tt, "upgrade-flac-guide-1280", "desktop", theme, 1280, 800, []string{"setup", "upgrade"}, 0, 0)
		tt.Close()
	}

	// B. Sync Guide Modal (sync_guide.go) + Local Setup (setup_local.go)
	if sess.wantSuite("desktop", []string{"settings", "modals", "sync", "actions", "auto-control"}, "sync-guide-modal-1280") {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Store.Conn.Phase = client.Live
		a.Store.Server.Read = gpuDiffFixedNow
		a.Store.Server.Accounts = []client.Account{
			{ID: "a1", Name: "jp-primary", Region: "jp", Enabled: true, AppleLibrary: true, LibrarySync: false, State: client.AccountActive},
		}
		a.GoSettings("library_sync")
		a.openSyncGuide(syncGuideFromMaster, "")
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 6)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "sync-guide-modal-1280", Group: "desktop", Kind: "action", Tags: []string{"settings", "modals", "sync"},
			Description: "Desktop 1280x800 Apple Library Sync Guide modal",
			Width:       1280, Height: 800, Theme: theme,
		})
		gpuDiffCrawlDiscoveredControls(sess, tt, "sync-guide-modal-1280", "desktop", theme, 1280, 800, []string{"settings", "modals", "sync"}, 0, 0)
		tt.Close()
	}
	if sess.wantSuite("desktop", []string{"core", "setup", "actions", "auto-control"}, "setup-standalone-1280") {
		prefs := mode.DefaultSettings()
		prefs.Mode = mode.Standalone
		a, _ := newTestApp(prefs)
		a.Theme = theme
		a.Go(ScreenSetup)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 5)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "setup-standalone-1280", Group: "desktop", Kind: "screen", Tags: []string{"core", "setup"},
			Description: "Desktop 1280x800 Standalone local Setup screen",
			Width:       1280, Height: 800, Theme: theme,
		})
		gpuDiffCrawlDiscoveredControls(sess, tt, "setup-standalone-1280", "desktop", theme, 1280, 800, []string{"core", "setup"}, 0, 0)
		tt.Close()
	}

	// C. Artist Detail Page + Shelf Tabs + 2D Keyboard Navigation (home_search.go, home_tiles.go)
	if sess.wantSuite("desktop", []string{"core", "artist", "search", "actions", "tabs"}, "artist-detail-1280", "artist-detail-keynav-1280") {
		artist := client.SearchHit{Type: "artist", ID: "9", Name: "Hoshimachi Suisei", URL: "https://music.apple.com/jp/artist/hoshimachi-suisei/9"}
		a, run := gpuDiffDemoOver(t, map[string]http.HandlerFunc{
			"GET /api/v1/artists/9/albums": func(w http.ResponseWriter, r *http.Request) {
				inc := r.URL.Query().Get("include")
				if inc == "" {
					inc = domain.ArtistIncludeAll
				}
				items := []client.SearchHit{
					{Type: "album", ID: "901", Name: "Specter", ArtistName: artist.Name, ReleaseDate: "2023-01-25", TrackCount: 11, ReleaseKind: "album"},
					{Type: "album", ID: "902", Name: "Still Still Stellar", ArtistName: artist.Name, ReleaseDate: "2021-09-29", TrackCount: 12, ReleaseKind: "album"},
					{Type: "album", ID: "903", Name: "Shinsei Mokuroku", ArtistName: artist.Name, ReleaseDate: "2025-01-22", TrackCount: 11, ReleaseKind: "album"},
					{Type: "album", ID: "904", Name: "Bibideba", ArtistName: artist.Name, ReleaseDate: "2024-03-23", TrackCount: 1, ReleaseKind: "single"},
					{Type: "album", ID: "905", Name: "Stellar Stellar", ArtistName: artist.Name, ReleaseDate: "2021-10-08", TrackCount: 1, ReleaseKind: "single"},
					{Type: "album", ID: "906", Name: "Soiree", ArtistName: artist.Name, ReleaseDate: "2023-08-25", TrackCount: 1, ReleaseKind: "single"},
				}
				testkit.Reply(w, http.StatusOK, client.ArtistAlbums{
					Storefront:   "jp",
					Artist:       artist,
					Include:      inc,
					PrimaryTotal: len(items),
					Sections: []client.ArtistSection{
						{ID: domain.ArtistIncludeAlbums, Label: "Albums", Count: 3},
						{ID: domain.ArtistIncludeSingles, Label: "Singles & EPs", Count: 3},
					},
					Albums: client.HitGroup{Items: items},
				})
			},
		})
		a.Theme = theme
		art, coverURL := gpuDiffAttachDeterministicArt(a)
		_ = coverURL
		run(func() bool { return a.Store.Loaded })
		a.Store.OpenArtistHit(artist)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		run(func() bool { return a.Store.Search.Artist.Status == store.SearchReady })
		gpuDiffSettleWithArt(art, tt, 5)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "artist-detail-1280", Group: "desktop", Kind: "screen", Tags: []string{"core", "artist", "search"},
			Description: "Desktop 1280x800 Artist detail page with discography shelves",
			Width:       1280, Height: 800, Theme: theme,
		})
		// Exercise 2D keyboard navigation across artist grid!
		tt.Key(0, ui.KeyDown)
		gpuDiffSettle(tt, 2)
		tt.Key(0, ui.KeyRight)
		gpuDiffSettle(tt, 2)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "artist-detail-keynav-1280", Group: "desktop", Kind: "action", Tags: []string{"core", "artist", "actions"},
			Description: "Desktop 1280x800 Artist detail after keyboard Down + Right selection",
			Width:       1280, Height: 800, Theme: theme,
		})
		gpuDiffCrawlTabsAndSegments(sess, tt, "artist-detail-1280", "desktop", theme, 1280, 800, []string{"core", "artist"}, art)
		tt.Close()
	}

	// D. Populated Apple Library (Albums/Songs/Playlists) + Filter + Bulk Download Modal
	if sess.wantSuite("desktop", []string{"core", "library", "actions", "tabs", "scroll", "roundtrip"}, "library-populated-1280") {
		albums := make([]domain.AppleLibraryItem, 0, 12)
		for i := 1; i <= 12; i++ {
			id := fmt.Sprintf("9100%02d", i)
			albums = append(albums, domain.AppleLibraryItem{
				ID: "l." + id, CatalogID: id, URL: "https://music.apple.com/jp/album/x/" + id,
				Name: fmt.Sprintf("Library Album %02d", i), ArtistName: "MyGO!!!!!",
			})
		}
		songs := make([]domain.AppleLibraryItem, 0, 10)
		for i := 1; i <= 10; i++ {
			id := fmt.Sprintf("9200%02d", i)
			songs = append(songs, domain.AppleLibraryItem{
				ID: "s." + id, CatalogID: id, URL: "https://music.apple.com/jp/song/x/" + id,
				Name: fmt.Sprintf("Library Track %02d", i), ArtistName: "MyGO!!!!!", AlbumName: "Meisekiha", DurationMS: 215000,
			})
		}
		playlists := []domain.AppleLibraryItem{
			{ID: "p.1", CatalogID: "pl.1", URL: "https://music.apple.com/jp/playlist/p/pl.1", Name: "Night Drive Mix", TrackCount: 24},
		}
		a, run := gpuDiffDemoOver(t, map[string]http.HandlerFunc{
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
		a.Theme = theme
		art, _ := gpuDiffAttachDeterministicArt(a)
		run(func() bool { return a.Store.Loaded })
		a.Go(ScreenLibrary)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		run(func() bool { return a.Store.Library.AppleStatus == store.SearchReady })
		gpuDiffSettleWithArt(art, tt, 5)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "library-populated-1280", Group: "desktop", Kind: "screen", Tags: []string{"core", "library"},
			Description: "Desktop 1280x800 Apple Library populated with 12 albums, 10 songs, 1 playlist",
			Width:       1280, Height: 800, Theme: theme,
		})
		// Scroll down & back to top before clicking tabs (preserves initial focus), then click Songs & Playlists tabs!
		gpuDiffCrawlScroll(sess, tt, "library-populated-1280", "library-populated-1280", "desktop", theme, 1280, 800, []string{"core", "library"}, ui.Point{X: 760, Y: 480})
		gpuDiffCrawlTabsAndSegments(sess, tt, "library-populated-1280", "desktop", theme, 1280, 800, []string{"core", "library"}, art)
		tt.Close()
	}

	// E. Catalog Album + Download Options Modal (page.go, album.go, download.go)
	if sess.wantSuite("desktop", []string{"core", "album", "modals", "actions", "hover"}, "catalog-album-1280", "catalog-album-download-modal-1280", "catalog-album-replace-1280", "album-detail-track-hover-1280", "album-detail-track-rest-1280") {
		// The running album replays its timestamped queue event separately
		// from the track listing. Capture both revisions at the same point.
		backend, c := testkit.Demo(t, func() time.Time { return gpuDiffFixedNow })
		a, run := threadApp(t, remoteSettings(), c, backend.Transport())
		a.Theme = theme
		art, _ := gpuDiffAttachDeterministicArt(a)
		run(func() bool { return a.Store.Loaded })
		a.OpenAlbum(client.SearchHit{
			Type: "album", ID: "920001", Name: "Glass Weather",
			URL: "https://music.apple.com/us/album/glass-weather/920001",
		})
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		run(func() bool {
			j := a.Store.Detail()
			return a.Store.Search.Album.Status == store.SearchReady && j != nil && len(j.Activity) > 0
		})
		gpuDiffSettleWithArt(art, tt, 5)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "catalog-album-1280", Group: "desktop", Kind: "screen", Tags: []string{"core", "album"},
			Description: "Desktop 1280x800 Catalog Album page (demo lookup with tracks)",
			Width:       1280, Height: 800, Theme: theme,
		})
		// Switch to a non-running Atmos+Lossless partial catalog album ("Late Bloom")
		// so clicking the real localized album CTA opens the Download Options sheet.
		a.OpenAlbum(client.SearchHit{
			Type: "album", ID: "920006", Name: "Late Bloom",
			URL: "https://music.apple.com/us/album/late-bloom/920006",
		})
		run(func() bool {
			return a.Store.Search.Album.ID == "920006" &&
				a.Store.Search.Album.Status == store.SearchReady &&
				a.Store.Config.Values != nil
		})
		gpuDiffSettleWithArt(art, tt, 5)
		// Saved, queued and in-progress job rows deliberately have no hover fill.
		// Use a missing catalog track and compare against that same album at rest.
		if sess.wantSuite("desktop", []string{"hover", "core", "album", "actions"}, "album-detail-track-rest-1280", "album-detail-track-hover-1280") {
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "album-detail-track-rest-1280", Group: "desktop", Kind: "screen", Tags: []string{"core", "album"},
				Width: 1280, Height: 800, Theme: theme, Description: "Catalog album with downloadable tracks before hover",
			})
			if err := tt.Hover("Fig Tree"); err != nil {
				t.Fatalf("album track hover: %v", err)
			}
			gpuDiffSettle(tt, 3)
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "album-detail-track-hover-1280", Group: "desktop", Kind: "action", Tags: []string{"core", "album", "actions", "hover"},
				Width: 1280, Height: 800, Theme: theme, Description: "Catalog album with a downloadable track hovered",
			})
			tt.MoveTo(ui.Point{X: 4, Y: 4})
			gpuDiffSettle(tt, 3)
		}
		dlBtnLabel := locales.AlbumDownloadRestLabel("Late Bloom")
		dlBtn, ok := tt.AccessByRole(ui.RoleButton, dlBtnLabel)
		if !ok || dlBtn.Offscreen || dlBtn.Disabled || dlBtn.Bounds.W <= 0 || dlBtn.Bounds.H <= 0 {
			t.Fatalf("catalog-album-download-modal-1280 (%s): missing localized %q button", gpuDiffLocale(), dlBtnLabel)
		}
		tt.ClickAt(dlBtn.Bounds.Center())
		gpuDiffSettle(tt, 4)
		if a.asking == nil || !a.asking.open || !a.sig.downloadOpen.Peek() {
			t.Fatalf("catalog-album-download-modal-1280 (%s): download options sheet did not open", gpuDiffLocale())
		}
		if dlg, ok := tt.AccessByRole(ui.RoleDialog, ""); !ok || dlg.Offscreen || dlg.Bounds.W <= 0 || dlg.Bounds.H <= 0 {
			t.Fatalf("catalog-album-download-modal-1280 (%s): missing visible dialog node", gpuDiffLocale())
		}
		for _, want := range []string{
			locales.DownloadSheetTitle("Late Bloom"),
			locales.QualityLossless(),
			locales.QualityDolbyAtmos(),
			locales.DownloadSheetMissingTracks(),
			locales.DownloadSheetAllTracks(),
		} {
			if !tt.HasText(want) {
				t.Fatalf("catalog-album-download-modal-1280 (%s): missing localized text %q", gpuDiffLocale(), want)
			}
		}
		for _, wantBtn := range []string{locales.ActionCancel(), locales.ActionDownload()} {
			if btn, ok := tt.AccessByRole(ui.RoleButton, wantBtn); !ok || btn.Offscreen || btn.Disabled || btn.Bounds.W <= 0 {
				t.Fatalf("catalog-album-download-modal-1280 (%s): missing localized modal button %q", gpuDiffLocale(), wantBtn)
			}
		}
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "catalog-album-download-modal-1280", Group: "desktop", Kind: "action", Tags: []string{"core", "album", "modals", "actions"},
			Description: "Desktop 1280x800 Album download options modal",
			Width:       1280, Height: 800, Theme: theme,
		})
		// The demo's interrupted album has two saved tracks. Only an explicit
		// switch from filling gaps to downloading all should offer replacement.
		if tt.HasText(locales.DownloadSheetOverwriteMany(2)) {
			t.Fatal("filling gaps offered to overwrite saved tracks")
		}
		if err := tt.Click(locales.DownloadSheetAllTracks()); err != nil {
			t.Fatalf("select all tracks for replacement: %v", err)
		}
		if a.asking == nil || a.asking.overwriteSig == nil {
			t.Fatal("selecting all tracks must open the replacement preview")
		}
		run(func() bool {
			ov := a.asking.overwriteSig.Peek()
			return ov.Loaded || ov.Err != ""
		})
		gpuDiffSettle(tt, 4)
		if btn, ok := tt.AccessByRole(ui.RoleButton, locales.ActionDownloadAgain()); !ok || btn.Offscreen || btn.Disabled || !tt.HasText(locales.DownloadSheetOverwriteMany(2)) {
			t.Fatalf("missing two-file replacement confirmation: %q", tt.Texts())
		}
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "catalog-album-replace-1280", Group: "desktop", Kind: "action", Tags: []string{"core", "album", "modals", "actions"},
			Description: "Album confirmation shows which saved files would be replaced",
			Width:       1280, Height: 800, Theme: theme,
		})
		tt.Key(0, ui.KeyEscape)
		gpuDiffSettle(tt, 4)
		if a.sig.downloadOpen.Peek() || a.asking != nil {
			t.Fatalf("catalog-album-download-modal-1280 (%s): download options sheet stayed open after Escape", gpuDiffLocale())
		}
		if dlg, ok := tt.AccessByRole(ui.RoleDialog, ""); ok && !dlg.Offscreen && dlg.Bounds.W > 0 {
			t.Fatalf("catalog-album-download-modal-1280 (%s): dialog node stayed visible after Escape", gpuDiffLocale())
		}
		tt.Close()
	}

	// F. Fullscreen Player Complete Ecosystem: Rich Synced Lyrics + Lyric Options + Quality Menu + Credits + Spatial Tuning
	if sess.wantSuite("desktop", []string{"player", "lyrics", "quality", "spatial", "modals", "actions", "scroll", "tabs"}, "player-lyrics-synced-1280", "player-lyrics-scrolled-1280", "player-quality-menu-1280", "player-spatial-tuning-popover-1280", "player-spatial-tuning-1280") {
		a, art, _ := gpuDiffNewPlayerApp(t, theme, false, true)
		// Populate 40 rich timed lyric lines with translations!
		lines := make([]listening.Line, 40)
		for i := range lines {
			lines[i] = listening.Line{
				Text:        fmt.Sprintf("Line %02d — Haruhikage shining across the dusk sky", i+1),
				Translation: fmt.Sprintf("第 %02d 行 — 春日影照亮黄昏天空", i+1),
				At:          time.Duration(i*5) * time.Second,
			}
		}
		a.Player.Lines.Set(lines)
		a.Player.TrackStreams = func(ctx context.Context, tr listening.Track) ([]playerstate.TrackStream, error) {
			return []playerstate.TrackStream{
				{Slot: playerstate.SlotAtmosEC3, Codec: "ec3", BitRate: 768000, SampleRate: 48000},
				{Slot: playerstate.SlotHiRes, Codec: "alac", BitDepth: 24, SampleRate: 96000},
				{Slot: playerstate.SlotLossless, Codec: "alac", BitDepth: 16, SampleRate: 44100},
				{Slot: playerstate.SlotHigh, Codec: "aac", BitRate: 256000, SampleRate: 44100},
			}, nil
		}
		a.Player.Expanded.Set(true)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettleWithArt(art, tt, 6)
		tt.MoveTo(ui.Point{X: 640, Y: 400})
		gpuDiffSettle(tt, 6)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "player-lyrics-synced-1280", Group: "desktop", Kind: "screen", Tags: []string{"player", "lyrics"},
			Description: "Desktop 1280x800 Fullscreen Player with rich synced lyrics + translations",
			Width:       1280, Height: 800, Theme: theme,
		})
		// Scroll lyrics pane + open Quality pill menu + open Lyric Options if present!
		tt.Scroll(ui.Point{X: 900, Y: 400}, 0, 260)
		gpuDiffSettle(tt, 4)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "player-lyrics-scrolled-1280", Group: "desktop", Kind: "action", Tags: []string{"player", "lyrics", "actions", "scroll"},
			Description: "Desktop 1280x800 Fullscreen Player lyrics pane scrolled",
			Width:       1280, Height: 800, Theme: theme,
		})
		// Open Quality menu via button whose name mentions Atmos / Quality / ALAC.
		for _, info := range tt.AccessAll() {
			if (info.Role == ui.RoleButton || info.Role == ui.RolePopUpButton) && !info.Offscreen && !info.Disabled {
				low := strings.ToLower(info.Name)
				if strings.Contains(low, "quality") || strings.Contains(low, "atmos") || strings.Contains(low, "dolby") {
					if strings.Contains(low, "spatial") {
						continue
					}
					tt.ClickAt(info.Bounds.Center())
					gpuDiffSettle(tt, 4)
					sess.capture(tt, gpuDiffCaptureOpts{
						ID: "player-quality-menu-1280", Group: "desktop", Kind: "action", Tags: []string{"player", "quality", "modals", "actions"},
						Description: "Desktop 1280x800 Fullscreen Player stream quality popover menu",
						Width:       1280, Height: 800, Theme: theme,
					})
					tt.Key(0, ui.KeyEscape)
					gpuDiffSettle(tt, 3)
					break
				}
			}
		}
		// Open Spatial Stage and open Spatial Tuning popover!
		if err := tt.Click(locales.PlayerSpatial()); err != nil {
			t.Fatalf("player-spatial-tuning-popover-1280 (%s): open spatial stage %q: %v", gpuDiffLocale(), locales.PlayerSpatial(), err)
		}
		gpuDiffSettle(tt, 5)
		ctrl, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerSpatialControls())
		if !ok || ctrl.Offscreen || ctrl.Disabled || ctrl.Bounds.W <= 0 || ctrl.Bounds.H <= 0 {
			t.Fatalf("player-spatial-tuning-popover-1280 (%s): missing localized %q button", gpuDiffLocale(), locales.PlayerSpatialControls())
		}
		tt.ClickAt(ctrl.Bounds.Center())
		gpuDiffSettle(tt, 4)
		if tour, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerSpatialTour()); !ok || tour.Offscreen || tour.Bounds.W <= 0 {
			t.Fatalf("player-spatial-tuning-popover-1280 (%s): tuning popover did not open (missing %q)", gpuDiffLocale(), locales.PlayerSpatialTour())
		}
		if focus, ok := tt.AccessByRole(ui.RoleSlider, locales.PlayerSpatialFocus()); !ok || focus.Offscreen || focus.Bounds.W <= 0 {
			t.Fatalf("player-spatial-tuning-popover-1280 (%s): tuning popover missing %q slider", gpuDiffLocale(), locales.PlayerSpatialFocus())
		}
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "player-spatial-tuning-popover-1280", Group: "desktop", Kind: "action", Tags: []string{"player", "spatial", "modals", "actions"},
			Description: "Desktop 1280x800 Spatial Stage tuning popover open",
			SingleLine:  []gpuDiffLine{{locales.PlayerSpatialHint(), 10.5}},
			Width:       1280, Height: 800, Theme: theme,
		})
		gpuDiffCrawlTabsAndSegments(sess, tt, "player-spatial-tuning-1280", "desktop", theme, 1280, 800, []string{"player", "spatial", "modals"}, nil)
		tt.Key(0, ui.KeyEscape)
		gpuDiffSettle(tt, 3)
		if tour, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerSpatialTour()); ok && !tour.Offscreen && tour.Bounds.W > 0 {
			t.Fatalf("player-spatial-tuning-popover-1280 (%s): tuning popover stayed open after Escape", gpuDiffLocale())
		}
		tt.Close()
	}

	// G. Custom Theme Editor (settings_theme.go) + Queue Records & Clear Modal (queue_records.go, queue_clear.go)
	if sess.wantSuite("desktop", []string{"settings", "appearance", "modals", "actions", "auto-control"}, "settings-theme-editor-1280") {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Store.Conn.Phase = client.Live
		a.Store.Server.Read = gpuDiffFixedNow
		a.GoSettings("appearance")
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 5)
		a.openThemeEditor(BuiltinThemeByID("default"), false, a.uiCtx())
		gpuDiffSettle(tt, 5)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "settings-theme-editor-1280", Group: "desktop", Kind: "action", Tags: []string{"settings", "appearance", "modals"},
			Description: "Desktop 1280x800 Settings Custom Theme Editor open",
			Width:       1280, Height: 800, Theme: theme,
		})
		gpuDiffCrawlDiscoveredControls(sess, tt, "settings-theme-editor-1280", "desktop", theme, 1280, 800, []string{"settings", "appearance"}, 0, 420)
		tt.Close()
	}
	if sess.wantSuite("desktop", []string{"settings", "appearance", "wallpaper"}, "settings-wallpaper-image-1280", "settings-wallpaper-sharp-1280") {
		im := image.NewRGBA(image.Rect(0, 0, 320, 200))
		for y := range 200 {
			for x := range 320 {
				im.SetRGBA(x, y, color.RGBA{R: byte(x), G: byte(y), B: 180, A: 255})
			}
		}
		var pngBuf bytes.Buffer
		if err := png.Encode(&pngBuf, im); err != nil {
			t.Fatal(err)
		}
		raw := pngBuf.Bytes()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(raw)
		}))
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Store.Conn.Phase = client.Live
		a.Store.Server.Read = gpuDiffFixedNow
		a.GoSettings("appearance")
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 5)
		a.openThemeEditor(BuiltinThemeByID("default"), false, a.uiCtx())
		blur := float32(12)
		wpURL := srv.URL + "/wallpaper.png"
		a.ensureThemeEditor().Draft.Background = &themes.Background{Mode: "image", ImageURL: wpURL, Blur: &blur}
		bumpSignal(a.sig.revThemeDraft)
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			tt.Advance(16 * time.Millisecond)
			if ent, _ := a.wallpapers.GetCached(wpURL); ent != nil && a.wallpapers.HasImage(ent) && a.wallpapers.BlurPair(ent, 12) != nil {
				break
			}
		}
		gpuDiffSettle(tt, 5)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "settings-wallpaper-image-1280", Group: "desktop", Kind: "screen", Tags: []string{"settings", "appearance", "wallpaper"},
			Description: "Desktop 1280x800 Settings with blurred custom image wallpaper",
			Width:       1280, Height: 800, Theme: theme,
		})
		blur = 0
		bumpSignal(a.sig.revThemeDraft)
		deadline = time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			tt.Advance(16 * time.Millisecond)
			if ent, _ := a.wallpapers.GetCached(wpURL); ent != nil {
				a.wallpapers.Mu.Lock()
				hasFull := ent.Bmp != nil
				a.wallpapers.Mu.Unlock()
				if hasFull {
					break
				}
			}
		}
		gpuDiffSettle(tt, 5)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "settings-wallpaper-sharp-1280", Group: "desktop", Kind: "screen", Tags: []string{"settings", "appearance", "wallpaper"},
			Description: "Desktop 1280x800 Settings with sharp (blur=0) custom image wallpaper via ensureFull",
			Width:       1280, Height: 800, Theme: theme,
		})
		tt.Close()
		srv.Close()
	}
	if sess.wantSuite("desktop", []string{"core", "queue", "modals", "actions"}, "queue-records-1280", "queue-clear-modal-1280") {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Screen = ScreenQueue
		a.Store.Conn.Phase = client.Live
		a.Store.Server.Read = gpuDiffFixedNow
		a.Store.ApplySnapshot(client.DownloadList{})
		a.Store.SeedQueue(queueRecords(gpuDiffFixedNow))
		a.Sync()
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 5)
		if tt.HasText(locales.SidebarConnecting()) {
			t.Fatalf("queue-records-1280 (%s): stuck on loading state (%q)", gpuDiffLocale(), locales.SidebarConnecting())
		}
		for _, want := range []string{"Orchard Lights", "夏夜信号"} {
			if !tt.HasText(want) {
				t.Fatalf("queue-records-1280 (%s): missing seeded record %q", gpuDiffLocale(), want)
			}
		}
		clearBtn, ok := tt.AccessByRole(ui.RoleMenuButton, locales.ActionClear())
		if !ok || clearBtn.Offscreen || clearBtn.Disabled || clearBtn.Bounds.W <= 0 || clearBtn.Bounds.H <= 0 {
			t.Fatalf("queue-records-1280 (%s): missing localized Clear menubutton %q", gpuDiffLocale(), locales.ActionClear())
		}
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "queue-records-1280", Group: "desktop", Kind: "screen", Tags: []string{"core", "queue"},
			Description: "Desktop 1280x800 Queue multi-region records list",
			Width:       1280, Height: 800, Theme: theme,
		})
		// Open Clear popover menu, pick localized "Clear completed (N)", assert modal arrived, capture, then cancel via Esc.
		doneCount := a.Store.QueueClearCounts().Done
		if doneCount <= 0 {
			t.Fatalf("queue-clear-modal-1280 (%s): expected positive completed count, got %d", gpuDiffLocale(), doneCount)
		}
		tt.ClickAt(clearBtn.Bounds.Center())
		gpuDiffSettle(tt, 3)
		itemLabel := locales.QueueClearCompletedItem(doneCount)
		menuItem, ok := tt.AccessByRole(ui.RoleMenuItem, itemLabel)
		if !ok || menuItem.Offscreen || menuItem.Disabled || menuItem.Bounds.W <= 0 || menuItem.Bounds.H <= 0 {
			t.Fatalf("queue-clear-modal-1280 (%s): missing localized menu item %q", gpuDiffLocale(), itemLabel)
		}
		tt.ClickAt(menuItem.Bounds.Center())
		gpuDiffSettle(tt, 4)
		if !a.clearOpen || a.clearAsk == nil || !a.sig.clearOpen.Peek() {
			t.Fatalf("queue-clear-modal-1280 (%s): queue clear confirmation dialog did not open", gpuDiffLocale())
		}
		if !gpuDiffDialogHasVisible(tt) {
			t.Fatalf("queue-clear-modal-1280 (%s): missing visible dialog node", gpuDiffLocale())
		}
		for _, want := range []string{locales.QueueClearCompletedTitle(doneCount), locales.QueueClearHistoryBody()} {
			if !tt.HasText(want) {
				t.Fatalf("queue-clear-modal-1280 (%s): missing localized text %q", gpuDiffLocale(), want)
			}
		}
		for _, wantBtn := range []string{locales.ActionCancel(), locales.QueueClearConfirmCount(doneCount)} {
			if btn, ok := tt.AccessByRole(ui.RoleButton, wantBtn); !ok || btn.Offscreen || btn.Disabled || btn.Bounds.W <= 0 {
				t.Fatalf("queue-clear-modal-1280 (%s): missing localized modal button %q", gpuDiffLocale(), wantBtn)
			}
		}
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "queue-clear-modal-1280", Group: "desktop", Kind: "action", Tags: []string{"core", "queue", "modals", "actions"},
			Description: "Desktop 1280x800 Queue Clear confirmation dialog",
			Width:       1280, Height: 800, Theme: theme,
		})
		tt.Key(0, ui.KeyEscape)
		gpuDiffSettle(tt, 4)
		if a.clearOpen || a.sig.clearOpen.Peek() {
			t.Fatalf("queue-clear-modal-1280 (%s): queue clear confirmation dialog stayed open after Escape", gpuDiffLocale())
		}
		if gpuDiffDialogHasVisible(tt) {
			t.Fatalf("queue-clear-modal-1280 (%s): dialog node stayed visible after Escape", gpuDiffLocale())
		}
		tt.Close()
	}

	// G2. Cloud Library focused modals & left-bottom sidebar activity card (cloud_library.go)
	if sess.wantSuite("desktop", []string{"library", "cloud", "modals", "actions"},
		"cloud-library-upload-1280",
		"cloud-library-transfer-catalog-1280",
		"cloud-library-transfer-mixed-1280",
		"cloud-library-sidebar-activity-1280",
		"cloud-library-uploaded-edit-1280",
	) {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Screen = ScreenLibrary
		a.Store.Conn.Phase = client.Live
		a.Store.Server.Read = gpuDiffFixedNow
		a.Store.Server.Accounts = []client.Account{
			{ID: "a-cn", Name: "listener-cn@example.com", Region: "cn", Enabled: true, AppleLibrary: true, State: client.AccountActive},
			{ID: "a-jp", Name: "listener-jp@example.com", Region: "jp", Enabled: true, AppleLibrary: true, State: client.AccountActive},
		}
		a.PickAudioFiles = func(func(AudioSelection)) {}
		a.PickAudioFolder = func(func(AudioSelection)) {}
		a.ScanAudioPaths = func([]string, func(AudioSelection)) {}
		a.PickImageFile = func(func(string, string, []byte, string)) {}
		sampleMP3 := append([]byte("ID3\x03\x00\x00\x00\x00\x00\x10TIT2\x00\x00\x00\x06\x00\x00\x03Fiend"), make([]byte, 834)...)
		copy(sampleMP3[26:], "\xff\xfb\x90\x00")
		copy(sampleMP3[26+417:], "\xff\xfb\x90\x00")

		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)

		// 1. Upload confirmation modal with duplicate collision warning + expanded metadata editor.
		a.openCloudUploadFile("Fiend.mp3", sampleMP3)
		a.Store.Cloud.CheckingDuplicate = false
		a.Store.Cloud.Check = &domain.CloudUploadCheckResponse{
			AccountID:  "a-cn",
			Total:      1,
			Duplicates: []domain.CloudUploadDuplicate{{Key: "dup", CloudID: 101, Title: "Fiend"}},
		}
		a.cloud.Upload.MetaExpanded.Set(true)
		a.SyncStore()
		a.sig.revCloud.Set(a.sig.revCloud.Peek() + 1)
		gpuDiffSettle(tt, 6)
		if !tt.HasText(locales.CloudDuplicateSingle()) || !tt.HasText(locales.CloudFieldAlbum()) {
			t.Fatal("cloud upload: duplicate notice or expanded metadata is missing")
		}
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "cloud-library-upload-1280", Group: "desktop", Kind: "action", Tags: []string{"library", "cloud", "modals", "actions"},
			Description: "Desktop 1280x800 Cloud upload confirmation with duplicate warning and expanded metadata",
			Width:       1280, Height: 800, Theme: theme, CheckTextFieldFocusRings: true,
		})

		// The dialog keeps its mounted form until it closes. A second open
		// while it is still mounted would capture the upload form again.
		closeCloud := func() {
			t.Helper()
			if err := tt.Click(locales.ActionCancel()); err != nil {
				t.Fatal(err)
			}
			gpuDiffSettle(tt, 8)
			if a.sig.cloudOpen.Peek() || a.Store.Cloud != nil {
				t.Fatalf("cloud dialog did not close (open=%t, mounted=%t)", a.sig.cloudOpen.Peek(), a.Store.Cloud != nil)
			}
		}
		closeCloud()
		// 2. Cross-region transfer modal: all catalog available (quality & local copy hidden).
		const sampleURL = "https://music.apple.com/cn/album/burning-ep/1753851097"
		a.openCloudTransfer(cloudTransferSource{
			URL: sampleURL, Title: "Burning - EP", Artist: "Hitsujibungaku",
			Storefront: "cn", SourceAccountID: "a-cn", TrackCount: 5,
		})
		if a.Store.Cloud == nil || a.Store.Cloud.AccountID != "a-jp" {
			t.Fatal("missing cloud transfer target")
		}
		a.Store.Cloud.Checking = false
		a.Store.Cloud.PreviewErr = ""
		a.Store.Cloud.PreviewURL = sampleURL
		a.Store.Cloud.Preview = &domain.CloudTransferPreview{
			AccountID: "a-jp", SourceAccountID: "a-cn", SourceStorefront: "cn", TargetStorefront: "jp",
			Title: "Burning - EP", Summary: domain.CloudTransferPreviewSummary{Total: 5, CatalogAdd: 5},
		}
		a.SyncStore()
		a.sig.revCloud.Set(a.sig.revCloud.Peek() + 1)
		gpuDiffSettle(tt, 6)
		if !tt.HasText(locales.CloudVerdictAllCatalog("5", "JP")) || tt.HasText("ALAC") {
			t.Fatalf("cloud transfer catalog did not open: %q", tt.Texts())
		}
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "cloud-library-transfer-catalog-1280", Group: "desktop", Kind: "screen", Tags: []string{"library", "cloud", "modals"},
			Description: "Desktop 1280x800 Cloud transfer modal (all catalog available, minimal)",
			Width:       1280, Height: 800, Theme: theme,
		})

		// 3. Cross-region transfer modal: mixed (3 catalog + 2 restricted) with ALAC warning.
		a.cloud.Transfer.Quality.Set(1)
		a.Store.Cloud.Preview = &domain.CloudTransferPreview{
			AccountID: "a-jp", SourceAccountID: "a-cn", SourceStorefront: "cn", TargetStorefront: "jp",
			Title: "Burning - EP", Summary: domain.CloudTransferPreviewSummary{Total: 5, CatalogAdd: 3, Upload: 2},
		}
		a.SyncStore()
		a.sig.revCloud.Set(a.sig.revCloud.Peek() + 1)
		gpuDiffSettle(tt, 6)
		if !tt.HasText(locales.CloudVerdictMixed("3", "JP", "2")) || !tt.HasText(locales.CloudAlacWarning()) {
			t.Fatalf("cloud transfer mixed did not open: %q", tt.Texts())
		}
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "cloud-library-transfer-mixed-1280", Group: "desktop", Kind: "action", Tags: []string{"library", "cloud", "modals", "actions"},
			Description: "Desktop 1280x800 Cloud transfer modal (mixed + ALAC compatibility banner)",
			Width:       1280, Height: 800, Theme: theme,
		})

		// 4. Left-bottom sidebar cloud activity card (no Queue tab).
		closeCloud()
		a.Store.CloudActivity.Active = []domain.CloudJobSummary{
			{
				ID: "cj-run", Kind: domain.CloudJobKindTransfer, AccountID: "a-jp",
				TargetStorefront: "jp", Title: "Burning - EP", Status: domain.CloudJobRunning,
				TotalItems: 5, CompletedItems: 3,
			},
		}
		a.SyncStore()
		a.sig.revCloud.Set(a.sig.revCloud.Peek() + 1)
		gpuDiffSettle(tt, 8)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "cloud-library-sidebar-activity-1280", Group: "desktop", Kind: "screen", Tags: []string{"library", "cloud"},
			Description: "Desktop 1280x800 Sidebar left-bottom active cloud transfer card",
			Width:       1280, Height: 800, Theme: theme,
		})

		// 5. Uploaded tracks full 14-field metadata editor (focus ring check).
		a.Store.CloudActivity.Active = nil
		a.openCloudTracks()
		a.Store.Cloud.LoadingTracks = false
		a.Store.Cloud.Tracks = &domain.CloudTracksResponse{
			AccountID: "a-cn",
			Tracks: []domain.CloudTrack{
				{
					CloudID: 101, Title: "Sweet Escape", Artist: "sumimi", Album: "Here, the world! - Single",
					AlbumArtist: "sumimi", Genre: "Anime", Composer: "Deguchi Ryo", Comment: "Single edit",
					Year: 2025, TrackNumber: 2, TrackCount: 2, DiscNumber: 1, DiscCount: 1,
					Compilation: false, Rating: 80, Format: "m4a", DurationMS: 220000,
				},
			},
		}
		a.SyncStore()
		a.sig.revCloud.Set(a.sig.revCloud.Peek() + 1)
		gpuDiffSettle(tt, 5)
		if btn, ok := tt.AccessByRole(ui.RoleButton, locales.CloudEdit()); ok && !btn.Offscreen {
			tt.ClickAt(btn.Bounds.Center())
			gpuDiffSettle(tt, 5)
		}
		if !tt.HasText(locales.CloudEditTitle()) || !tt.HasText(locales.CloudFieldAlbum()) {
			t.Fatal("cloud tracks: missing metadata editor")
		}
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "cloud-library-uploaded-edit-1280", Group: "desktop", Kind: "action", Tags: []string{"library", "cloud", "modals", "actions"},
			Description: "Desktop 1280x800 Cloud uploaded track full 14-field metadata editor focus check",
			Width:       1280, Height: 800, Theme: theme, CheckTextFieldFocusRings: true,
		})
		tt.Close()
	}

	// H. Tablet 768x1024 Overlay Drawer + Mobile 390x844 Full Adaptive Matrix
	if sess.wantSuite("mobile", []string{"mobile", "tablet", "player", "settings", "actions"}, "tablet-home-768", "tablet-drawer-open-768", "mobile-player-portrait-390", "mobile-player-lyrics-390", "mobile-player-queue-390", "mobile-player-spatial-390", "mobile-settings-index-390", "mobile-settings-account-390", "mobile-keyboard-inset-390") {
		a, art, _ := gpuDiffNewPlayerApp(t, theme, true, true)
		a.Screen = ScreenHome
		a.Store.Conn.Phase = client.Live
		a.Store.Server.Read = gpuDiffFixedNow
		a.Store.Server.Accounts = []client.Account{{ID: "a1", Name: "jp-primary", Region: "jp", Enabled: true, AppleLibrary: true, State: client.AccountActive}}
		tt := ui.NewTester(a.View, 768, 1024)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettleWithArt(art, tt, 5)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "tablet-home-768", Group: "mobile", Kind: "screen", Tags: []string{"mobile", "tablet"},
			Description: "Tablet 768x1024 Home with collapsed overlay sidebar",
			Width:       768, Height: 1024, Theme: theme,
		})
		if toggle, ok := tt.AccessByRole(ui.RoleButton, locales.SidebarShow()); ok && !toggle.Offscreen {
			tt.ClickAt(toggle.Bounds.Center())
			gpuDiffSettle(tt, 4)
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "tablet-drawer-open-768", Group: "mobile", Kind: "action", Tags: []string{"mobile", "tablet", "actions"},
				Description: "Tablet 768x1024 overlay sidebar drawer open",
				Width:       768, Height: 1024, Theme: theme,
			})
			// Dismiss via scrim tap.
			tt.ClickAt(ui.Point{X: 700, Y: 512})
			gpuDiffSettle(tt, 4)
		}

		// Mobile 390x844 Portrait Fullscreen Player (Now Playing | Lyrics | Queue | Spatial)
		tt.Resize(390, 844)
		a.Player.Expanded.Set(true)
		gpuDiffSettleWithArt(art, tt, 6)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "mobile-player-portrait-390", Group: "mobile", Kind: "screen", Tags: []string{"mobile", "player"},
			Description: "Mobile 390x844 Portrait Fullscreen Player (Now Playing)",
			Width:       390, Height: 844, Theme: theme,
		})
		for _, pane := range []struct{ id, lbl string }{
			{"lyrics", locales.PlayerLyrics()},
			{"queue", locales.PlayerQueue()},
			{"spatial", locales.PlayerSpatial()},
		} {
			if btn, ok := tt.AccessByRole(ui.RoleButton, pane.lbl); ok && !btn.Offscreen {
				tt.ClickAt(btn.Bounds.Center())
				gpuDiffSettle(tt, 5)
				sess.capture(tt, gpuDiffCaptureOpts{
					ID: "mobile-player-" + pane.id + "-390", Group: "mobile", Kind: "action", Tags: []string{"mobile", "player", "actions"},
					Description: fmt.Sprintf("Mobile 390x844 Portrait Player %s pane", pane.id),
					Width:       390, Height: 844, Theme: theme,
				})
			}
		}

		// Mobile Settings Level 1 -> Level 2 drill-down + Safe Area / Soft Keyboard inset!
		a.Player.Expanded.Set(false)
		a.GoSettings("status")
		gpuDiffSettle(tt, 5)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "mobile-settings-index-390", Group: "mobile", Kind: "screen", Tags: []string{"mobile", "settings"},
			Description: "Mobile 390x844 Settings Level-1 category index",
			Width:       390, Height: 844, Theme: theme,
		})
		a.GoSettings("account")
		gpuDiffSettle(tt, 5)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "mobile-settings-account-390", Group: "mobile", Kind: "action", Tags: []string{"mobile", "settings", "actions"},
			Description: "Mobile 390x844 Settings Level-2 Account detail page",
			Width:       390, Height: 844, Theme: theme,
		})
		tt.SetInsets(47, 0, 300, 0)
		gpuDiffSettle(tt, 4)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "mobile-keyboard-inset-390", Group: "mobile", Kind: "action", Tags: []string{"mobile", "settings", "actions"},
			Description: "Mobile 390x844 with notch safe-area (47) + soft keyboard inset (300)",
			Width:       390, Height: 844, Theme: theme,
		})
		tt.Close()
	}
}
