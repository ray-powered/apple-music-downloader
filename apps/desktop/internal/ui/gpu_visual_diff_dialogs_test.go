//go:build !js

package ui

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

func init() {
	gpuDiffRegisterExtraSuite(runGPUDiffDialogsSuites)
}

func gpuDiffDialogHasVisible(tt *ui.Tester) bool {
	if dlg, ok := tt.AccessByRole(ui.RoleDialog, ""); ok && !dlg.Offscreen && dlg.Bounds.W > 0 && dlg.Bounds.H > 0 {
		return true
	}
	if dlg, ok := tt.AccessByRole(ui.RoleAlertDialog, ""); ok && !dlg.Offscreen && dlg.Bounds.W > 0 && dlg.Bounds.H > 0 {
		return true
	}
	return false
}

func gpuDiffDialogClick(t *testing.T, tt *ui.Tester, role ui.AccessRole, name, ctx string) {
	t.Helper()
	info, ok := tt.AccessByRole(role, name)
	if !ok || info.Offscreen || info.Disabled || info.Bounds.W <= 0 || info.Bounds.H <= 0 {
		t.Fatalf("%s (%s): missing enabled %s %q", ctx, gpuDiffLocale(), gpuDiffRoleName(role), name)
	}
	tt.ClickAt(info.Bounds.Center())
}

func gpuDiffDialogAssertOpen(t *testing.T, tt *ui.Tester, ctx string, texts, enabledBtns, presentBtns []string) {
	t.Helper()
	if !gpuDiffDialogHasVisible(tt) {
		t.Fatalf("%s (%s): missing visible dialog node", ctx, gpuDiffLocale())
	}
	for _, want := range texts {
		if !tt.HasText(want) {
			t.Fatalf("%s (%s): missing localized text %q", ctx, gpuDiffLocale(), want)
		}
	}
	for _, lbl := range enabledBtns {
		if btn, ok := tt.AccessByRole(ui.RoleButton, lbl); !ok || btn.Offscreen || btn.Disabled || btn.Bounds.W <= 0 || btn.Bounds.H <= 0 {
			t.Fatalf("%s (%s): missing enabled button %q", ctx, gpuDiffLocale(), lbl)
		}
	}
	for _, lbl := range presentBtns {
		if btn, ok := tt.AccessByRole(ui.RoleButton, lbl); !ok || btn.Offscreen || btn.Bounds.W <= 0 || btn.Bounds.H <= 0 {
			t.Fatalf("%s (%s): missing button %q", ctx, gpuDiffLocale(), lbl)
		}
	}
}

func gpuDiffDialogAssertEscClosed(t *testing.T, tt *ui.Tester, ctx string, stillOpen func() bool) {
	t.Helper()
	tt.Key(0, ui.KeyEscape)
	gpuDiffSettle(tt, 4)
	if stillOpen() || gpuDiffDialogHasVisible(tt) {
		t.Fatalf("%s (%s): dialog stayed open after Escape", ctx, gpuDiffLocale())
	}
}

// runGPUDiffDialogsSuites covers the remaining standalone desktop modals and
// onboarding welcome screens not covered by gpu_visual_diff_test.go or
// gpu_visual_diff_suites_test.go, verified semantically across all 4 locales.
func runGPUDiffDialogsSuites(sess *gpuDiffSession, theme string) {
	t := sess.t
	scale := sess.scale

	// 1. Library Bulk Download preview & confirmation modal (library_download.go)
	if sess.wantSuite("desktop", []string{"library", "modals", "actions"}, "library-bulk-download-modal-1280") {
		syncedAt := gpuDiffFixedNow
		albums := []domain.AppleLibraryItem{
			{ID: "l.1", CatalogID: "1001", URL: "https://music.apple.com/jp/album/a/1001", Name: "Specter", ArtistName: "Hoshimachi Suisei"},
			{ID: "l.2", CatalogID: "1002", URL: "https://music.apple.com/jp/album/b/1002", Name: "Meisekiha", ArtistName: "MyGO!!!!!"},
		}
		a, run := gpuDiffDemoOver(t, map[string]http.HandlerFunc{
			"GET /api/v1/apple-library/status": func(w http.ResponseWriter, _ *http.Request) {
				testkit.Reply(w, http.StatusOK, client.AppleLibraryStatus{Accounts: []client.AppleLibraryAccountStatus{{
					AccountID: "a1", Region: "jp", Default: true, Enabled: true, Available: true, State: "idle",
					Counts: map[string]int{"albums": 20},
				}}})
			},
			"GET /api/v1/apple-library/albums": func(w http.ResponseWriter, _ *http.Request) {
				testkit.Reply(w, http.StatusOK, client.AppleLibraryPage{Kind: "albums", Items: albums, Total: len(albums), SyncedAt: &syncedAt})
			},
			"POST /api/v1/apple-library/download": func(w http.ResponseWriter, r *http.Request) {
				var req client.AppleLibraryDownloadRequest
				_ = json.NewDecoder(r.Body).Decode(&req)
				testkit.Reply(w, http.StatusOK, client.AppleLibraryDownloadResponse{
					Kind: req.Kind, Account: req.Account, Q: req.Q, Preview: req.Preview,
					Total: 20, Eligible: 5, SkippedDownloaded: 12, SkippedActive: 2, SkippedUnavailable: 1,
				})
			},
		})
		a.Theme = theme
		art, _ := gpuDiffAttachDeterministicArt(a)
		run(func() bool { return a.Store.Loaded })
		a.Go(ScreenLibrary)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		run(func() bool {
			tt.Frame()
			return a.Store.Library.AppleStatus == store.SearchReady && len(a.Store.Library.Apple.Items) == 2
		})
		gpuDiffSettleWithArt(art, tt, 5)
		const id = "library-bulk-download-modal-1280"
		gpuDiffDialogClick(t, tt, ui.RoleButton, locales.LibraryDownloadAllAlbums(), id)
		run(func() bool {
			tt.Frame()
			return a.Store.Library.Bulk.Open && !a.Store.Library.Bulk.Loading && a.Store.Library.Bulk.Preview != nil
		})
		gpuDiffSettle(tt, 4)
		gpuDiffDialogAssertOpen(t, tt, id,
			[]string{
				locales.LibraryBulkTitleAlbums(), locales.LibraryBulkQueueLabel(),
				locales.LibraryBulkLabelDownloaded(), locales.LibraryBulkLabelActive(),
				locales.LibraryBulkLabelUnavailable(), locales.LibraryBulkAlbumsNote(),
			},
			[]string{locales.ActionCancel(), locales.LibraryBulkConfirm()}, nil,
		)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: id, Group: "desktop", Kind: "action", Tags: []string{"library", "modals", "actions"},
			Description: "Desktop 1280x800 Apple Library bulk download preview confirmation modal",
			Width:       1280, Height: 800, Theme: theme,
		})
		gpuDiffDialogAssertEscClosed(t, tt, id, func() bool { return a.Store.Library.Bulk.Open })
		tt.Close()
	}

	// 2. Artist Download All confirmation modal (home_search.go)
	if sess.wantSuite("desktop", []string{"artist", "modals", "actions"}, "artist-confirm-modal-1280") {
		artist := client.SearchHit{Type: "artist", ID: "9", Name: "Ado", URL: "https://music.apple.com/jp/artist/ado/9"}
		a, run := gpuDiffDemoOver(t, map[string]http.HandlerFunc{
			"GET /api/v1/artists/9/albums": func(w http.ResponseWriter, r *http.Request) {
				inc := r.URL.Query().Get("include")
				if inc == "" {
					inc = domain.ArtistIncludeAll
				}
				testkit.Reply(w, http.StatusOK, client.ArtistAlbums{
					Storefront: "jp", Artist: artist, Include: inc, PrimaryTotal: 73,
					Sections: []client.ArtistSection{
						{ID: domain.ArtistIncludeAlbums, Label: "Albums", Count: 6},
						{ID: domain.ArtistIncludeSingles, Label: "Singles & EPs", Count: 60},
						{ID: domain.ArtistIncludeAppearsOn, Label: "Appears On", Count: 14},
					},
					Albums: client.HitGroup{Items: []client.SearchHit{
						{Type: "album", ID: "90", Name: "Zanmu", ArtistName: artist.Name, ReleaseKind: "album"},
					}},
				})
			},
		})
		a.Theme = theme
		art, _ := gpuDiffAttachDeterministicArt(a)
		run(func() bool { return a.Store.Loaded })
		a.Store.OpenArtistHit(artist)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		run(func() bool { return a.Store.Search.Artist.Status == store.SearchReady })
		gpuDiffSettleWithArt(art, tt, 5)
		const id = "artist-confirm-modal-1280"
		gpuDiffDialogClick(t, tt, ui.RoleButton, locales.ArtistDownloadAll(), id)
		gpuDiffSettle(tt, 4)
		if !a.artistConfirmOpen || !a.sig.artistConfirmOpen.Peek() {
			t.Fatalf("%s (%s): artist confirm dialog did not open", id, gpuDiffLocale())
		}
		gpuDiffDialogAssertOpen(t, tt, id,
			[]string{locales.ArtistConfirmAllBodyExcluding()},
			[]string{locales.ActionCancel(), locales.ArtistDownloadAll()}, nil,
		)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: id, Group: "desktop", Kind: "action", Tags: []string{"artist", "modals", "actions"},
			Description: "Desktop 1280x800 Artist Download All confirmation modal",
			Width:       1280, Height: 800, Theme: theme,
		})
		gpuDiffDialogAssertEscClosed(t, tt, id, func() bool { return a.artistConfirmOpen || a.sig.artistConfirmOpen.Peek() })
		tt.Close()
	}

	// 3. Queue Delete finished station run confirmation modal (queue.go)
	if sess.wantSuite("desktop", []string{"queue", "modals", "actions"}, "queue-delete-modal-1280") {
		a, _ := newTestApp(remoteSettings())
		a.Theme, a.Screen = theme, ScreenQueue
		a.Store.Conn.Phase, a.Store.Server.Read = client.Live, gpuDiffFixedNow
		fin := gpuDiffFixedNow.Add(-15 * time.Minute)
		a.Store.ApplySnapshot(client.DownloadList{
			StatusCounts: domain.JobStatusCounts{Completed: 1, Total: 1},
			Downloads: []domain.Job{{
				ID: "j-station", Type: "station", Status: domain.JobCompleted,
				Title: "Chill Radio", ArtistName: "Apple Music", Storefront: "us",
				TotalItems: 8, CompletedItems: 8,
				CreatedAt: fin.Add(-5 * time.Minute), UpdatedAt: fin, FinishedAt: &fin,
			}},
		})
		a.Store.SeedQueue(nil)
		a.Sync()
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 5)
		const id = "queue-delete-modal-1280"
		gpuDiffDialogClick(t, tt, ui.RoleMenuButton, locales.ActionMoreActions(), id)
		gpuDiffSettle(tt, 3)
		gpuDiffDialogClick(t, tt, ui.RoleMenuItem, locales.ActionDelete()+"…", id)
		gpuDiffSettle(tt, 4)
		if !a.deleteOpen || a.deleting == nil || !a.sig.deleteOpen.Peek() {
			t.Fatalf("%s (%s): queue delete dialog did not open", id, gpuDiffLocale())
		}
		gpuDiffDialogAssertOpen(t, tt, id,
			[]string{locales.QueueDeleteTitle("Chill Radio"), locales.QueueDeleteBody()},
			[]string{locales.ActionCancel(), locales.ActionDelete()}, nil,
		)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: id, Group: "desktop", Kind: "action", Tags: []string{"queue", "modals", "actions"},
			Description: "Desktop 1280x800 Queue Delete finished station run confirmation modal",
			Width:       1280, Height: 800, Theme: theme,
		})
		gpuDiffDialogAssertEscClosed(t, tt, id, func() bool { return a.deleteOpen || a.sig.deleteOpen.Peek() })
		tt.Close()
	}

	// 4. Queue Remove Record from AMDL confirmation modal (queue_records.go)
	if sess.wantSuite("desktop", []string{"queue", "modals", "actions"}, "queue-remove-record-modal-1280") {
		a, _ := newTestApp(remoteSettings())
		a.Theme, a.Screen = theme, ScreenQueue
		a.Store.Conn.Phase, a.Store.Server.Read = client.Live, gpuDiffFixedNow
		a.Store.ApplySnapshot(client.DownloadList{})
		a.Store.SeedQueue(queueRecords(gpuDiffFixedNow))
		a.Sync()
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 5)
		const id = "queue-remove-record-modal-1280"
		gpuDiffDialogClick(t, tt, ui.RoleMenuButton, locales.ActionMoreActions(), id)
		gpuDiffSettle(tt, 3)
		gpuDiffDialogClick(t, tt, ui.RoleMenuItem, locales.RecordMenuRemoveFromAMDL(), id)
		gpuDiffSettle(tt, 4)
		if !a.removeOpen || a.removing == nil || !a.sig.removeOpen.Peek() {
			t.Fatalf("%s (%s): queue remove record dialog did not open", id, gpuDiffLocale())
		}
		gpuDiffDialogAssertOpen(t, tt, id,
			[]string{locales.RecordRemoveTitle("Orchard Lights"), locales.RecordRemoveBody()},
			[]string{locales.ActionCancel(), locales.ActionRemove()}, nil,
		)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: id, Group: "desktop", Kind: "action", Tags: []string{"queue", "modals", "actions"},
			Description: "Desktop 1280x800 Queue Remove record from AMDL confirmation modal",
			Width:       1280, Height: 800, Theme: theme,
		})
		gpuDiffDialogAssertEscClosed(t, tt, id, func() bool { return a.removeOpen || a.sig.removeOpen.Peek() })
		tt.Close()
	}

	// 5. Settings high-impact folder change confirmation modal (fieldview.go)
	if sess.wantSuite("desktop", []string{"settings", "files", "modals", "actions"}, "settings-confirm-modal-1280") {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Store.Conn.Phase, a.Store.Server.Read = client.Live, gpuDiffFixedNow
		a.Store.Config.Values = map[string]any{"download": map[string]any{
			"downloads_dir": "/music", "temp_dir": "/scratch",
			"library_path_format":  "library/{AlbumName}/{SongNumber}",
			"playlist_path_format": "playlists/{PlaylistName}", "station_path_format": "stations/{StationName}",
		}}
		a.GoSettings("files")
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 5)
		const id = "settings-confirm-modal-1280"
		gpuDiffDialogClick(t, tt, ui.RoleTextField, locales.FieldDownloadsDirLabel(), id)
		tt.Type("/new")
		tt.Key(0, ui.KeyEnter)
		gpuDiffSettle(tt, 4)
		if a.set.Edit.Confirm == nil || !a.set.Edit.Confirm.Open || !strings.Contains(a.set.Edit.Confirm.Detail, "/new") {
			t.Fatalf("%s (%s): settings confirm dialog did not open (confirm=%+v)", id, gpuDiffLocale(), a.set.Edit.Confirm)
		}
		gpuDiffDialogAssertOpen(t, tt, id,
			[]string{locales.FieldConfirmFolderTitle(), locales.FieldConfirmFolderBody(), a.set.Edit.Confirm.Detail},
			[]string{locales.ActionCancel(), locales.FieldConfirmFolderVerb()}, nil,
		)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: id, Group: "desktop", Kind: "action", Tags: []string{"settings", "files", "modals", "actions"},
			Description: "Desktop 1280x800 Settings Downloads folder change confirmation modal",
			Width:       1280, Height: 800, Theme: theme,
		})
		gpuDiffDialogAssertEscClosed(t, tt, id, func() bool { return a.set.Edit.Confirm != nil && a.set.Edit.Confirm.Open })
		tt.Close()
	}

	// 6. Settings Account Log Out modal for unlisted signed-in wrapper (settings_account.go)
	if sess.wantSuite("desktop", []string{"settings", "account", "modals", "actions"}, "settings-logout-modal-1280") {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Store.Conn.Phase, a.Store.Server.Read = client.Live, gpuDiffFixedNow
		a.Store.Server.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: true, LoginSupported: true, Regions: []string{"jp"}}
		a.GoSettings("account")
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 5)
		const id = "settings-logout-modal-1280"
		gpuDiffDialogClick(t, tt, ui.RoleButton, locales.ActionLogOutEllipsis(), id)
		gpuDiffSettle(tt, 4)
		if !a.set.Login.LogoutOpen || !a.set.Login.LogoutOpenSig.Peek() {
			t.Fatalf("%s (%s): settings logout dialog did not open", id, gpuDiffLocale())
		}
		if fld, ok := tt.AccessByRole(ui.RoleTextField, locales.AccountAppleID()); !ok || fld.Offscreen || fld.Bounds.W <= 0 {
			t.Fatalf("%s (%s): logout dialog missing %q textfield", id, gpuDiffLocale(), locales.AccountAppleID())
		}
		gpuDiffDialogAssertOpen(t, tt, id,
			[]string{locales.AccountLogOutTitle(), locales.AccountLogOutBody()},
			[]string{locales.ActionCancel()}, []string{locales.ActionLogOut()},
		)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: id, Group: "desktop", Kind: "action", Tags: []string{"settings", "account", "modals", "actions"},
			Description: "Desktop 1280x800 Settings Account log out confirmation modal",
			Width:       1280, Height: 800, Theme: theme,
		})
		gpuDiffDialogAssertEscClosed(t, tt, id, func() bool { return a.set.Login.LogoutOpen || a.set.Login.LogoutOpenSig.Peek() })
		tt.Close()
	}

	// 7. Settings Account Manage Device Slots modal (settings_account.go)
	if sess.wantSuite("desktop", []string{"settings", "account", "modals", "actions"}, "settings-device-slots-modal-1280") {
		accts := threeAccounts()[:2]
		accts[0].DeviceLimitReached = true
		a, run := gpuDiffDemoOver(t, map[string]http.HandlerFunc{
			"GET /api/v1/wrapper/status": func(w http.ResponseWriter, _ *http.Request) {
				testkit.Reply(w, http.StatusOK, client.WrapperStatus{Ready: true, LoggedIn: true, LoginSupported: true, Regions: []string{"us", "jp"}})
			},
			"GET /api/v1/accounts": func(w http.ResponseWriter, _ *http.Request) {
				testkit.Reply(w, http.StatusOK, client.AccountList{Accounts: accts})
			},
			"GET /api/v1/accounts/a1/devices": func(w http.ResponseWriter, _ *http.Request) {
				testkit.Reply(w, http.StatusOK, client.DeviceSlotList{
					Endpoint: "mzfinance", Total: 10, Limit: 10, RemovableCount: 2, LockedCount: 1, AtLimit: true,
					Slots: []client.DeviceSlot{
						{GUID: "g-mac", DeviceName: "MacBook Pro", ProductName: "Mac15,6", RegisterDate: "2025-03-14", IsCurrentDevice: true, Removable: true},
						{GUID: "g-iphone", DeviceName: "iPhone 16 Pro", ProductName: "iPhone17,1", RegisterDate: "2025-11-02", Removable: true},
						{GUID: "g-atv", DeviceName: "Living Room Apple TV", ProductName: "AppleTV14,1", RegisterDate: "2026-10-18", Removable: false, DaysRemaining: "62"},
					},
				})
			},
		})
		a.Theme = theme
		run(func() bool { return a.Store.Loaded })
		a.GoSettings("account")
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		run(func() bool {
			tt.Frame()
			return len(a.Store.Server.Accounts) == 2 && a.Store.Server.Wrapper != nil
		})
		gpuDiffSettle(tt, 5)
		const id = "settings-device-slots-modal-1280"
		acctLbl := accountLabel(a.Store.Server.Accounts[0])
		gpuDiffDialogClick(t, tt, ui.RoleButton, locales.AccountManageDevicesFor(acctLbl), id)
		run(func() bool {
			tt.Frame()
			return a.Store.DeviceSlots.Open && !a.Store.DeviceSlots.Loading && a.Store.DeviceSlots.List != nil
		})
		gpuDiffSettle(tt, 4)
		gpuDiffDialogAssertOpen(t, tt, id,
			[]string{
				locales.AccountDevicesTitle(acctLbl), locales.AccountDevicesSummary(10, 10),
				"MacBook Pro", "iPhone 16 Pro", "Living Room Apple TV",
				locales.AccountDeviceCurrent(), locales.AccountDeviceLocked("62"),
			},
			[]string{locales.ActionRefresh(), locales.ActionClose(), locales.AccountDeviceUnbind()}, nil,
		)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: id, Group: "desktop", Kind: "action", Tags: []string{"settings", "account", "modals", "actions"},
			Description: "Desktop 1280x800 Settings Account Manage Device Slots modal (10/10 at limit)",
			Width:       1280, Height: 800, Theme: theme,
		})
		gpuDiffDialogAssertEscClosed(t, tt, id, func() bool { return a.Store.DeviceSlots.Open })
		tt.Close()
	}

	// 8. Remote Wrapper Connect deep-link confirmation modal (wrapper_connect_dialog.go)
	if sess.wantSuite("desktop", []string{"settings", "modals", "actions"}, "wrapper-connect-modal-1280") {
		a, run := gpuDiffDemoOver(t, map[string]http.HandlerFunc{
			"GET /api/v1/wrapper/status": func(w http.ResponseWriter, _ *http.Request) {
				testkit.Reply(w, http.StatusOK, client.WrapperStatus{
					Ready: true, LoggedIn: true, LoginSupported: true, Regions: []string{"jp"},
					Remote: &client.RemoteWrapperStatus{
						Configured: true, Active: true, Ready: true,
						Address: "https://old-wrapper.example.com", Regions: []string{"jp"},
					},
				})
			},
		})
		a.Theme = theme
		run(func() bool { return a.Store.Loaded })
		a.GoSettings("account")
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		run(func() bool {
			tt.Frame()
			return a.Store.Server.Wrapper != nil && a.Store.Server.Wrapper.Remote != nil
		})
		a.OpenWrapperConnect(WrapperConnectRequest{
			Server: "https://wrapper.example.com", Host: "wrapper.example.com",
			Name: "Studio Wrapper", Ticket: "ctk_preview",
		})
		gpuDiffSettle(tt, 4)
		const id = "wrapper-connect-modal-1280"
		if a.wrapperConnect == nil || !a.wrapperConnect.Open || !a.sig.wrapperConnectOpen.Peek() {
			t.Fatalf("%s (%s): wrapper connect modal did not open", id, gpuDiffLocale())
		}
		gpuDiffDialogAssertOpen(t, tt, id,
			[]string{
				locales.WrapperConnectTitle(), locales.WrapperConnectBody(),
				"wrapper.example.com", locales.WrapperConnectReplaceWarning("old-wrapper.example.com"),
			},
			[]string{locales.ActionCancel(), locales.WrapperConnectAction()}, nil,
		)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: id, Group: "desktop", Kind: "action", Tags: []string{"settings", "modals", "actions"},
			Description: "Desktop 1280x800 Remote Wrapper Connect confirmation modal with replace warning",
			Width:       1280, Height: 800, Theme: theme,
		})
		gpuDiffDialogAssertEscClosed(t, tt, id, func() bool {
			return a.sig.wrapperConnectOpen.Peek() || (a.wrapperConnect != nil && a.wrapperConnect.Open)
		})
		tt.Close()
	}

	// 9. Post-update Release Welcome multi-step flow (setup_upgrade.go)
	if sess.wantSuite("desktop", []string{"setup", "upgrade", "modals", "actions"}, "upgrade-release-welcome-1280", "upgrade-release-alac-1280", "upgrade-release-changes-1280") {
		s := mode.DefaultSettings()
		s.Mode, s.LastSeenVersion = mode.Standalone, "2.7"
		a, _ := newTestApp(s)
		a.Theme, a.AppVersion = theme, "v2.8.0"
		a.Store.Conn.Phase, a.Store.Server.Read = client.Live, gpuDiffFixedNow
		a.OpenReleaseWelcome(false, true)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 5)
		assertWelcome := func(id string, stage upgradePipelineStage, texts, btns []string) {
			if a.Screen != ScreenSetup || a.currentUpgradeStage() != stage {
				t.Fatalf("%s (%s): screen=%v stage=%q, want ScreenSetup/%q", id, gpuDiffLocale(), a.Screen, a.currentUpgradeStage(), stage)
			}
			if nav, ok := tt.AccessByRole(ui.RoleButton, locales.NavHome()); ok && !nav.Offscreen && nav.Bounds.W > 0 {
				t.Fatalf("%s (%s): unexpectedly shows Home nav", id, gpuDiffLocale())
			}
			for _, want := range texts {
				if !tt.HasText(want) {
					t.Fatalf("%s (%s): missing text %q", id, gpuDiffLocale(), want)
				}
			}
			for _, lbl := range btns {
				if btn, ok := tt.AccessByRole(ui.RoleButton, lbl); !ok || btn.Offscreen || btn.Disabled || btn.Bounds.W <= 0 {
					t.Fatalf("%s (%s): missing enabled button %q", id, gpuDiffLocale(), lbl)
				}
			}
		}
		const id1, idMid, id2 = "upgrade-release-welcome-1280", "upgrade-release-alac-1280", "upgrade-release-changes-1280"
		assertWelcome(id1, upgradeStageWelcome, []string{a.currentUpgradeTitle()}, []string{locales.UpgradeStepNext()})
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: id1, Group: "desktop", Kind: "screen", Tags: []string{"setup", "upgrade", "modals"},
			Description: "Desktop 1280x800 Release Welcome step 1 (What's New highlights)",
			Width:       1280, Height: 800, Theme: theme,
		})
		gpuDiffDialogClick(t, tt, ui.RoleButton, locales.UpgradeStepNext(), id1)
		gpuDiffSettle(tt, 5)
		if a.currentUpgradeStage() != upgradeStageChanges {
			assertWelcome(idMid, a.currentUpgradeStage(), nil, []string{locales.UpgradeStepPrev(), locales.UpgradeStepNext()})
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: idMid, Group: "desktop", Kind: "action", Tags: []string{"setup", "upgrade", "actions"},
				Description: "Desktop 1280x800 Release Welcome step 2 (Remote ALAC repair principles & limitations)",
				Width:       1280, Height: 800, Theme: theme,
			})
			gpuDiffDialogClick(t, tt, ui.RoleButton, locales.UpgradeStepNext(), idMid)
			gpuDiffSettle(tt, 5)
		}
		assertWelcome(id2, upgradeStageChanges,
			[]string{locales.UpgradeWelcomeChangesTitle(), locales.UpgradeWelcomeDBTitle()},
			[]string{locales.UpgradeStepPrev(), locales.UpgradeEnterAMDLAction()},
		)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: id2, Group: "desktop", Kind: "action", Tags: []string{"setup", "upgrade", "actions"},
			Description: "Desktop 1280x800 Release Welcome final step (Quick setup & upgrade notes)",
			Width:       1280, Height: 800, Theme: theme,
		})
		tt.Close()
	}

	// 10. WASM Console one-time welcome screen (setup_upgrade.go)
	if sess.wantSuite("desktop", []string{"setup", "upgrade", "modals"}, "upgrade-wasm-welcome-1280") {
		a, _ := newTestApp(remoteSettings())
		a.Theme, a.AppVersion, a.BrowserConsole = theme, "v2.7.0", true
		a.SwitchToClassicConsole = func() {}
		a.MarkWASMWelcomeSeen = func(string) {}
		a.Store.Conn.Phase, a.Store.Server.Read = client.Live, gpuDiffFixedNow
		a.OpenWASMConsoleWelcome(true)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 5)
		const id = "upgrade-wasm-welcome-1280"
		if a.Screen != ScreenSetup || a.currentUpgradeStage() != upgradeStageWASMWelcome {
			t.Fatalf("%s (%s): screen=%v stage=%q", id, gpuDiffLocale(), a.Screen, a.currentUpgradeStage())
		}
		if nav, ok := tt.AccessByRole(ui.RoleButton, locales.NavHome()); ok && !nav.Offscreen && nav.Bounds.W > 0 {
			t.Fatalf("%s (%s): unexpectedly shows Home nav", id, gpuDiffLocale())
		}
		for _, want := range []string{locales.WasmWelcomeEyebrow(), locales.WasmWelcomeTitle(), locales.WasmWelcomeFactMotionTitle()} {
			if !tt.HasText(want) {
				t.Fatalf("%s (%s): missing text %q", id, gpuDiffLocale(), want)
			}
		}
		for _, lbl := range []string{locales.ActionSwitchClassicConsole(), locales.UpgradeEnterAMDLAction()} {
			if btn, ok := tt.AccessByRole(ui.RoleButton, lbl); !ok || btn.Offscreen || btn.Disabled || btn.Bounds.W <= 0 {
				t.Fatalf("%s (%s): missing enabled button %q", id, gpuDiffLocale(), lbl)
			}
		}
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: id, Group: "desktop", Kind: "screen", Tags: []string{"setup", "upgrade", "modals"},
			Description: "Desktop 1280x800 WebAssembly Console welcome screen",
			Width:       1280, Height: 800, Theme: theme,
		})
		tt.Close()
	}
}

// TestGPUVisualDiffDialogsHeadless exercises runGPUDiffDialogsSuites across all
// 4 locales in headless listing mode (no GPU), checking arrival, Escape
// dismissal, 4-locale ID parity, and single-scene filter selectability.
func TestGPUVisualDiffDialogsHeadless(t *testing.T) {
	ui.TakeTurn(t)
	wantIDs := []string{
		"library-bulk-download-modal-1280",
		"artist-confirm-modal-1280",
		"queue-delete-modal-1280",
		"queue-remove-record-modal-1280",
		"settings-confirm-modal-1280",
		"settings-logout-modal-1280",
		"settings-device-slots-modal-1280",
		"wrapper-connect-modal-1280",
		"upgrade-release-welcome-1280",
		"upgrade-release-alac-1280",
		"upgrade-release-changes-1280",
		"upgrade-wasm-welcome-1280",
	}
	for _, lang := range locales.Supported {
		t.Run(lang, func(t *testing.T) {
			t.Setenv(gpuDiffLocaleEnv, lang)
			setTestLocale(t, lang)
			sess := &gpuDiffSession{t: t, scale: 1, listing: true, seenIDs: map[string]bool{}}
			runGPUDiffDialogsSuites(sess, "dark")
			got := make([]string, 0, len(sess.records))
			for _, rec := range sess.records {
				got = append(got, rec.ID)
			}
			if !slices.Equal(got, wantIDs) {
				t.Fatalf("locale %s: captured IDs = %v, want %v", lang, got, wantIDs)
			}
		})
	}
	t.Run("single-scene-filter", func(t *testing.T) {
		t.Setenv(gpuDiffLocaleEnv, "en")
		setTestLocale(t, "en")
		for _, id := range wantIDs {
			filter := parseGPUDiffSceneFilter(id)
			sess := &gpuDiffSession{t: t, scale: 1, listing: true, filter: filter, seenIDs: map[string]bool{}}
			runGPUDiffDialogsSuites(sess, "dark")
			if len(sess.records) != 1 || sess.records[0].ID != id {
				t.Fatalf("filter %q returned %d records, want single %q", id, len(sess.records), id)
			}
			if missing := unmatchedGPUDiffFilters(filter, sess.records); len(missing) != 0 {
				t.Fatalf("filter %q had unmatched selectors: %v", id, missing)
			}
		}
	})
}
