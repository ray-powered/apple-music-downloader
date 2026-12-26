package ui

import (
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/internal/client"
	"amdl/internal/domain"
)

func TestSetupContainmentBlocksGlobalShortcutsAndSidebar(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	s := mode.DefaultSettings()
	a, act, tt, _, _ := setupApp(t, s, mode.Standalone)
	defer tt.Close()
	a.Store.Server.Accounts = []client.Account{{
		ID:      "acc-1",
		Name:    "user@icloud.com",
		Region:  "us",
		Enabled: true,
		State:   client.AccountActive,
	}}
	a.Sync()
	tt.Frame()

	if !a.SetupBlocksNavigation() {
		t.Fatalf("expected SetupBlocksNavigation=true during first-run setup")
	}

	keys := []struct {
		name string
		mods ui.Modifiers
		key  ui.Key
	}{
		{"Cmd+L", ui.Cmd, ui.KeyL},
		{"Cmd+1", ui.Cmd, ui.Key1},
		{"Cmd+2", ui.Cmd, ui.Key2},
		{"Cmd+3", ui.Cmd, ui.Key3},
		{"Cmd+,", ui.Cmd, ui.KeyComma},
		{"SidebarToggle", sidebarMods, ui.KeyS},
	}
	for _, tc := range keys {
		tt.Key(tc.mods, tc.key)
		tt.Frame()
		if a.Screen != ScreenSetup {
			t.Fatalf("%s left ScreenSetup: got %v", tc.name, a.Screen)
		}
		if a.Settings.HideSidebar {
			t.Fatalf("%s mutated HideSidebar during ScreenSetup", tc.name)
		}
		if act.applied != nil {
			t.Fatalf("%s called ApplySettings during ScreenSetup: %+v", tc.name, act.applied)
		}
	}

	// Re-opened setup (configured, !first) also ignores global shortcuts and
	// sidebarToggleAction (both desktop and tablet drawer) while keeping Escape.
	reopenSettings := remoteSettings()
	a2, act2 := newTestApp(reopenSettings)
	a2.Screen = ScreenSettings
	a2.OpenSetup(mode.Remote)
	tt2 := stillTester(a2.View, 900, 800) // tablet width
	defer tt2.Close()

	if a2.SetupBlocksNavigation() {
		t.Fatalf("expected unlocked re-opened setup not to block external navigation")
	}
	for _, tc := range keys {
		tt2.Key(tc.mods, tc.key)
		tt2.Frame()
		if a2.Screen != ScreenSetup {
			t.Fatalf("re-opened setup: %s left ScreenSetup: got %v", tc.name, a2.Screen)
		}
	}
	a2.sidebarToggleAction()
	if a2.sig.drawerOpen.Peek() {
		t.Fatalf("sidebarToggleAction opened tablet drawer while ScreenSetup was active")
	}
	a2.ToggleSidebar()
	if a2.Settings.HideSidebar || act2.applied != nil {
		t.Fatalf("ToggleSidebar mutated HideSidebar while ScreenSetup was active")
	}

	// Escape still closes re-opened setup cleanly to a.su.back.
	tt2.Key(0, ui.KeyEscape)
	tt2.Frame()
	if a2.Screen != ScreenSettings {
		t.Fatalf("Escape on re-opened setup: got %v, want ScreenSettings", a2.Screen)
	}

	// Once out of ScreenSetup, global shortcuts work normally again.
	tt2.Key(ui.Cmd, ui.Key2)
	tt2.Frame()
	if a2.Screen != ScreenQueue {
		t.Fatalf("Cmd+2 after leaving setup: got %v, want ScreenQueue", a2.Screen)
	}
}

func TestSetupContainmentBlocksRoutingDuringFirstRunAndLockedUpgrade(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	assertBlocked := func(t *testing.T, label string, a *App, act *fakeActions) {
		t.Helper()
		if !a.SetupBlocksNavigation() {
			t.Fatalf("%s: expected SetupBlocksNavigation=true", label)
		}
		a.Go(ScreenHome)
		a.Go(ScreenQueue)
		a.goScreen(ScreenLibrary, false)
		a.FocusField()
		a.GoSettings("updates")
		a.push(ScreenAlbum)
		a.OpenJob("job-1")
		a.ToggleSidebar()
		a.sidebarToggleAction()

		if a.Screen != ScreenSetup {
			t.Fatalf("%s: routing call escaped ScreenSetup to %v", label, a.Screen)
		}
		if a.Settings.HideSidebar || act.applied != nil {
			t.Fatalf("%s: sidebar toggle mutated settings during containment", label)
		}
		if a.set.PinSet {
			t.Fatalf("%s: blocked GoSettings mutated pinned settings section", label)
		}
		if a.Store.DetailID != "" {
			t.Fatalf("%s: blocked OpenJob opened detail %q", label, a.Store.DetailID)
		}
	}

	t.Run("first-run empty mode", func(t *testing.T) {
		a, act := newTestApp(mode.DefaultSettings())
		a.Store.ApplySnapshot(client.DownloadList{
			Downloads: []domain.Job{{ID: "job-1", Type: "album", Status: domain.JobCompleted, Title: "Album"}},
		})
		a.OpenSetup(mode.Standalone)
		assertBlocked(t, "first-run empty mode", a, act)
	})

	t.Run("OpenFirstSetup with Standalone mode already set", func(t *testing.T) {
		s := mode.DefaultSettings()
		s.Mode = mode.Standalone
		a, act := newTestApp(s)
		a.OpenFirstSetup()
		assertBlocked(t, "OpenFirstSetup", a, act)
	})

	t.Run("locked upgrade wizard running", func(t *testing.T) {
		a, act := newTestApp(remoteSettings())
		a.Store.Upgrades.Loaded = true
		a.Store.Upgrades.Tools = []client.UpgradeTool{{
			ID:    client.UpgradeToolFaststartM4A,
			State: client.UpgradeStateRunning,
		}}
		a.OpenUpgradeToolGuide(client.UpgradeToolFaststartM4A, false)
		assertBlocked(t, "locked running upgrade", a, act)
	})

	t.Run("upgrade wizard done is unlocked", func(t *testing.T) {
		a, _ := newTestApp(remoteSettings())
		a.Store.Upgrades.Loaded = true
		a.Store.Upgrades.Tools = []client.UpgradeTool{{
			ID:    client.UpgradeToolALACToFLAC,
			State: client.UpgradeStateDone,
		}}
		a.OpenUpgradeToolGuide(client.UpgradeToolALACToFLAC, false)
		if a.SetupBlocksNavigation() {
			t.Fatal("completed upgrade wizard (done) must not trap navigation")
		}
	})

	t.Run("locked legacy upgrade busy", func(t *testing.T) {
		a, act := newTestApp(remoteSettings())
		a.OpenUpgradePipeline(&mode.LegacyWrapper{HasWrapperDir: true}, false, false)
		a.su.UpgradeBusy = true
		assertBlocked(t, "locked legacy busy", a, act)
	})
}

func TestSetupAuthorizedExitsRunHooksAndLeaveSetup(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("finishFirstSetup runs MarkBrowserSetupDone and navigates to Home", func(t *testing.T) {
		a, _ := newTestApp(mode.DefaultSettings())
		marked := false
		a.MarkBrowserSetupDone = func() { marked = true }
		a.OpenFirstSetup()

		a.finishFirstSetup()
		if !marked {
			t.Fatalf("expected MarkBrowserSetupDone to run on finishFirstSetup")
		}
		if a.Screen != ScreenHome {
			t.Fatalf("expected ScreenHome after finishFirstSetup, got %v", a.Screen)
		}
		if a.SetupBlocksNavigation() {
			t.Fatalf("expected SetupBlocksNavigation=false after leaving setup")
		}
	})

	t.Run("closeSetup returns to su.back", func(t *testing.T) {
		a, _ := newTestApp(remoteSettings())
		a.Screen = ScreenQueue
		a.OpenSetup(mode.Remote)

		a.closeSetup()
		if a.Screen != ScreenQueue {
			t.Fatalf("expected ScreenQueue after closeSetup, got %v", a.Screen)
		}
	})

	t.Run("leaveUpgradeGuide clears pipeline and exits first-run welcome", func(t *testing.T) {
		a, _ := newTestApp(remoteSettings())
		a.OpenReleaseWelcome(false, true)
		if !a.SetupBlocksNavigation() {
			t.Fatalf("expected first-run release welcome to block external navigation")
		}

		a.leaveUpgradeGuide()
		if a.Screen != ScreenHome {
			t.Fatalf("expected ScreenHome after leaveUpgradeGuide, got %v", a.Screen)
		}
		if a.upgradePipelineActive() {
			t.Fatalf("expected upgrade pipeline to be cleared after leaveUpgradeGuide")
		}
	})

	t.Run("finishWelcomeToSettings opens requested settings section from first-run welcome", func(t *testing.T) {
		a, _ := newTestApp(remoteSettings())
		a.OpenReleaseWelcome(false, true)

		a.finishWelcomeToSettings("music_video")
		if a.Screen != ScreenSettings {
			t.Fatalf("expected ScreenSettings after finishWelcomeToSettings, got %v", a.Screen)
		}
		if a.set.Pin != "music_video" {
			t.Fatalf("expected pinned section music_video, got %q", a.set.Pin)
		}
	})

	t.Run("Escape blocked on locked upgrade wizard even when first is false", func(t *testing.T) {
		a, _ := newTestApp(remoteSettings())
		a.Store.Upgrades.Loaded = true
		a.Store.Upgrades.Tools = []client.UpgradeTool{{
			ID:    client.UpgradeToolFaststartM4A,
			State: client.UpgradeStateRunning,
		}}
		a.Screen = ScreenSettings
		a.OpenUpgradeToolGuide(client.UpgradeToolFaststartM4A, false)
		tt := stillTester(a.View, 1280, 800)
		defer tt.Close()

		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if a.Screen != ScreenSetup {
			t.Fatalf("Escape left locked upgrade wizard: got %v", a.Screen)
		}
	})

	t.Run("WatchChrome notifies when setup containment changes", func(t *testing.T) {
		a, _ := newTestApp(remoteSettings())
		a.Store.Upgrades.Loaded = true
		a.Store.Upgrades.Tools = []client.UpgradeTool{{
			ID:    client.UpgradeToolFaststartM4A,
			State: client.UpgradeStateIdle,
		}}
		a.OpenUpgradeToolGuide(client.UpgradeToolFaststartM4A, false)

		calls := 0
		tt := stillTester(func() {
			a.View()
			a.WatchChrome(func() { calls++ })
		}, 1280, 800)
		defer tt.Close()

		before := calls
		a.Store.Upgrades.Tools[0].State = client.UpgradeStateRunning
		a.flushStoreDelta(store.DirtyDelta{Domains: store.DirtyServer})
		tt.Frame()
		if calls <= before {
			t.Fatalf("expected WatchChrome to fire when upgrade wizard became locked (calls=%d, before=%d)", calls, before)
		}
	})
}

func TestSetupContainmentIgnoresLinkDragsAndDrops(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	const (
		singleLink = "https://music.apple.com/us/album/salt-static/920004"
		secondLink = "https://music.apple.com/us/album/tidal-rooms/920002"
	)

	var (
		lookupCalls atomic.Int32
		submitCalls atomic.Int32
		searchCalls atomic.Int32
	)
	lookupStarted := make(chan struct{}, 1)
	lookupRelease := make(chan struct{})
	var gateLookup atomic.Bool

	a, run := demoOver(t, map[string]http.HandlerFunc{
		"POST /api/v1/lookup": func(w http.ResponseWriter, r *http.Request) {
			lookupCalls.Add(1)
			if gateLookup.Load() {
				select {
				case lookupStarted <- struct{}{}:
				default:
				}
				select {
				case <-lookupRelease:
				case <-r.Context().Done():
					return
				}
			}
			testkit.Reply(w, http.StatusOK, client.Lookup{
				Type:  "album",
				ID:    "920004",
				Title: "Salt Static",
			})
		},
		"POST /api/v1/downloads": func(w http.ResponseWriter, _ *http.Request) {
			submitCalls.Add(1)
			testkit.Reply(w, http.StatusAccepted, domain.BatchSubmitResponse{
				Accepted: 1,
				Results:  []domain.SubmitResult{{URL: singleLink, Status: domain.SubmitAccepted, Job: &domain.Job{ID: "job-drop"}}},
			})
		},
		"GET /api/v1/search": func(w http.ResponseWriter, r *http.Request) {
			searchCalls.Add(1)
			testkit.Reply(w, http.StatusOK, client.SearchResult{Term: r.URL.Query().Get("term"), Storefront: "us"})
		},
	})
	run(func() bool { return a.Store.Loaded })

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()

	singleData := transfer.TextData(singleLink)
	isrcData := transfer.TextData("  isrc:us-um7-17-03861 ")
	multiData := transfer.TextData(singleLink + "\n" + secondLink)
	center := ui.Point{X: 640, Y: 400}

	assertIgnored := func(t *testing.T, label string) {
		t.Helper()
		tt.Frame()
		if a.Screen != ScreenSetup {
			t.Fatalf("%s: expected ScreenSetup before drop, got %v", label, a.Screen)
		}

		for _, tc := range []struct {
			name string
			data transfer.Data
		}{
			{"single link", singleData},
			{"standalone ISRC", isrcData},
			{"multi-link", multiData},
		} {
			if took := tt.DragData(center, tc.data, transfer.Copy); took {
				t.Fatalf("%s (%s): DragData accepted link over ScreenSetup", label, tc.name)
			}
			tt.Frame()
			if a.linkOver || a.sig.linkOver.Peek() {
				t.Fatalf("%s (%s): DragData set linkOver during ScreenSetup", label, tc.name)
			}
			tt.DragDataOut()

			if op := tt.DropData(center, tc.data, transfer.Copy); op != transfer.None {
				t.Fatalf("%s (%s): DropData returned %v during ScreenSetup, want None", label, tc.name, op)
			}
			a.dropLinks(time.Now(), tc.data)
			tt.Frame()

			if a.Screen != ScreenSetup {
				t.Fatalf("%s (%s): drop escaped ScreenSetup to %v", label, tc.name, a.Screen)
			}
			if a.dropping != "" {
				t.Fatalf("%s (%s): drop started lookup %q during ScreenSetup", label, tc.name, a.dropping)
			}
			if a.asking != nil {
				t.Fatalf("%s (%s): drop opened download confirmation during ScreenSetup", label, tc.name)
			}
			if a.Store.Omni.Text != "" || len(a.Store.Omni.Links) != 0 || a.Store.Omni.Query() != "" {
				t.Fatalf("%s (%s): drop mutated Omni during ScreenSetup (text=%q links=%d query=%q)",
					label, tc.name, a.Store.Omni.Text, len(a.Store.Omni.Links), a.Store.Omni.Query())
			}
		}

		if lookupCalls.Load() != 0 || submitCalls.Load() != 0 || searchCalls.Load() != 0 {
			t.Fatalf("%s: drop triggered backend calls during ScreenSetup (lookup=%d submit=%d search=%d)",
				label, lookupCalls.Load(), submitCalls.Load(), searchCalls.Load())
		}
	}

	// 1. First-run setup blocks link drags/drops.
	a.OpenFirstSetup()
	assertIgnored(t, "first-run setup")

	// 2. Locked upgrade guide blocks link drags/drops.
	a.Store.Upgrades.Loaded = true
	a.Store.Upgrades.Tools = []client.UpgradeTool{{
		ID:    client.UpgradeToolFaststartM4A,
		State: client.UpgradeStateRunning,
	}}
	a.OpenUpgradeToolGuide(client.UpgradeToolFaststartM4A, false)
	assertIgnored(t, "locked upgrade guide")

	// 3. Unlocked re-opened setup also suppresses link drags/drops (no dropZone UI).
	a.Store.Upgrades.Tools[0].State = client.UpgradeStateIdle
	a.OpenSetup(mode.Remote)
	assertIgnored(t, "re-opened setup")

	// 4. Leaving setup restores window link drags/drops cleanly.
	a.closeSetup()
	tt.Frame()
	if a.Screen == ScreenSetup {
		t.Fatalf("expected closeSetup to leave ScreenSetup")
	}
	if took := tt.DragData(center, singleData, transfer.Copy); !took || !a.linkOver {
		t.Fatalf("after leaving setup: expected DragData to accept link (took=%v linkOver=%v)", took, a.linkOver)
	}
	tt.DragDataOut()
	if op := tt.DropData(center, multiData, transfer.Copy); op == transfer.None {
		t.Fatalf("after leaving setup: expected DropData to accept multi-link drop")
	}
	if a.Screen != ScreenHome || len(a.Store.Omni.Links) != 2 {
		t.Fatalf("after leaving setup: got screen=%v links=%d, want ScreenHome with 2 links", a.Screen, len(a.Store.Omni.Links))
	}

	// 5. An in-flight single-link lookup that finishes after entering ScreenSetup
	// clears dropping without triggering openOrDownload or submitting a download.
	a.Store.SetOmniText("")
	submitCalls.Store(0)
	gateLookup.Store(true)
	a.dropLinks(time.Now(), singleData)
	select {
	case <-lookupStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for in-flight LookupOne request")
	}
	a.OpenFirstSetup()
	tt.Frame()
	close(lookupRelease)
	run(func() bool { return a.dropping == "" })
	tt.Frame()
	if a.Screen != ScreenSetup {
		t.Fatalf("in-flight lookup escaped ScreenSetup to %v", a.Screen)
	}
	if a.asking != nil || submitCalls.Load() != 0 {
		t.Fatalf("in-flight lookup triggered openOrDownload during ScreenSetup (asking=%v submit=%d)", a.asking, submitCalls.Load())
	}
}
