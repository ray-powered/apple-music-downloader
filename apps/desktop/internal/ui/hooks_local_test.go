package ui

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
	"amdl/internal/hooks"
)

type commandActions struct {
	*fakeActions
	entry hooks.Entry
}

func (f *commandActions) CanEditLocalExecHooks() bool                    { return true }
func (f *commandActions) LocalExecHook(name string) (hooks.Entry, error) { return f.entry, nil }
func (f *commandActions) EditLocalExecHook(name string, e *hooks.Entry, done func(error)) {
	if e == nil {
		f.entry = hooks.Entry{}
	} else {
		f.entry = *e
	}
	done(nil)
}

func TestCommandSheetLocalOnly(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoApp(t)
	f := &commandActions{fakeActions: &fakeActions{}}
	a.Act = f
	a.Settings.Mode = mode.Standalone
	a.GoSettings("hooks")
	tt := stillTester(a.View, 1280, 900)
	run(func() bool { return a.Store.Server.Hooks != nil && a.Store.Server.HookPresets != nil })
	for range 4 {
		tt.Frame()
	}
	if _, ok := tt.Find("More actions for tag-and-move"); !ok {
		t.Fatalf("command row missing local edit controls in standalone mode: %q", tt.Texts())
	}
	a.OpenHookSheet("")
	tt.Frame()
	if err := tt.Click(locales.HookCommand()); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Frame()
	d := a.HookAsk
	if d.FieldSigs["command"] == nil {
		t.Fatal("command field unavailable")
	}
	d.FieldSigs["command"].Set("repair")
	d.FieldSigs["workdir"].Set("/music")
	d.FieldSigs["timeout"].Set("3601")
	d.ChoiceSigs["protocol"].Set(1)
	a.saveHook(d)
	if d.Err == "" || f.entry.Command != "" {
		t.Fatal("invalid timeout saved")
	}
	d.FieldSigs["timeout"].Set("3600")
	a.saveHook(d)
	if f.entry.Command != "repair" || f.entry.TimeoutSeconds != 3600 || f.entry.Workdir != "/music" || f.entry.Protocol != "jsonl_v1" {
		t.Fatal(f.entry, d.Err)
	}
	a.CloseHookSheet()
	tt.Frame()
	a.toggleCommand(f.entry.Name, false)
	a.openHookSheet(&client.HookEntry{Name: f.entry.Name, Type: "exec", Events: f.entry.Events}, "")
	tt.Frame()
	edit := a.HookAsk
	edit.NameSig.Set("retag")
	edit.FieldSigs["command"].Set("retag --all")
	a.saveHook(edit)
	if f.entry.Name != "retag" || f.entry.IsEnabled() || f.entry.Command != "retag --all" || f.entry.Protocol != "jsonl_v1" {
		t.Fatal(f.entry, edit.Err)
	}
	a.Settings.Mode = mode.Remote
	a.Sync()
	tt.Frame()
	if a.localCommands() != nil {
		t.Fatal("native actions remained available after switching to remote mode")
	}
	if _, ok := tt.Find(locales.HookEditedInYAML()); !ok {
		t.Fatalf("command row did not reactively fall back to read-only lock in remote mode: %q", tt.Texts())
	}
}

func TestSidebarMergesHookRuns(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, _ := hooksApp(t)
	runs := []domain.ActiveRun{{Hook: "encoder", Current: 2, Total: 7, Message: "scan"}, {Hook: "secondary-run"}}
	for _, n := range []int{0, 1, 2, 0} {
		a.Store.Server.Hooks.ActiveRuns = runs[:n]
		a.Sync()
		tt.Frame()
		text := strings.Join(tt.Texts(), " ")
		if (n > 0) != strings.Contains(text, "2/7") || strings.Contains(text, "secondary-run") || n == 2 && !strings.Contains(text, locales.HookRunCount(2)) {
			t.Fatalf("runs=%d: %s", n, text)
		}
	}
}

func TestHookFileUpdatedRefreshesOpenAlbumDamageInPlace(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var cleared atomic.Bool
	var recordCalls atomic.Int32

	const (
		albumID = "1820118990"
		songID  = "1820118993"
		jobID   = "job-alac-live"
		itemID  = "item-alac-live-1"
	)

	dmg := &domain.ALACDamage{
		PatchedPackets:      4,
		DamagedEscapeFrames: 4,
		FrameIndices:        []int{997, 1252, 1253, 1879},
		SamplesPerFrame:     4096,
	}

	writeJSON := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}

	baseItem := func(d *domain.ALACDamage) domain.JobItem {
		return domain.JobItem{
			ID:           itemID,
			JobID:        jobID,
			AdamID:       songID,
			Kind:         "song",
			Index:        1,
			Title:        "Fragile Violet",
			Artist:       "TOGENASHI TOGEARI",
			Album:        "Fragile Violet - Single",
			DurationMS:   187107,
			Status:       domain.ItemCompleted,
			Codec:        "alac",
			QualityLabel: "16-bit/44.1 kHz",
			BitDepth:     16,
			SampleRate:   44100,
			FileSize:     28770700,
			ALACDamage:   d,
		}
	}
	baseJob := domain.Job{
		ID:             jobID,
		Type:           "album",
		Storefront:     "cn",
		Title:          "Fragile Violet - Single",
		ArtistName:     "TOGENASHI TOGEARI",
		ResourceKind:   domain.ResourceAlbum,
		ResourceID:     albumID,
		Status:         domain.JobCompleted,
		TotalItems:     1,
		CompletedItems: 1,
	}

	routes := map[string]http.HandlerFunc{
		"GET /api/v1/downloads": func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, client.DownloadList{
				Downloads:   []domain.Job{baseJob},
				Total:       1,
				Limit:       50,
				EventCursor: 10,
			})
		},
		"GET /api/v1/downloads/" + jobID: func(w http.ResponseWriter, r *http.Request) {
			var d *domain.ALACDamage
			if !cleared.Load() {
				d = dmg
			}
			writeJSON(w, client.DownloadDetail{
				Job:         baseJob,
				Items:       []domain.JobItem{baseItem(d)},
				EventCursor: 10,
			})
		},
		"GET /api/v1/downloads/" + jobID + "/events": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
		},
		"GET /api/v1/albums/" + albumID: func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, client.Album{
				Storefront: "cn",
				ID:         albumID,
				Title:      "Fragile Violet - Single",
				ArtistName: "TOGENASHI TOGEARI",
				TrackCount: 1,
				Resource: &domain.ResourceMark{
					Kind:         domain.ResourceAlbum,
					ID:           albumID,
					State:        domain.RecordComplete,
					TracksDone:   1,
					TracksWanted: 1,
					WantedAll:    true,
				},
				Tracks: []client.AlbumTrack{
					{
						ID:         songID,
						Name:       "Fragile Violet",
						ArtistName: "TOGENASHI TOGEARI",
						DurationMS: 187107,
						State:      domain.AudioDone,
					},
				},
			})
		},
		"GET /api/v1/library/albums/" + albumID: func(w http.ResponseWriter, r *http.Request) {
			recordCalls.Add(1)
			var d *domain.ALACDamage
			if !cleared.Load() {
				d = dmg
			}
			writeJSON(w, map[string]any{
				"pinned_storefront": "cn",
				"tracks": []map[string]any{
					{
						"song_id": songID,
						"files": []map[string]any{
							{
								"slot":        "main",
								"audio_state": domain.AudioDone,
								"file_size":   28770700,
								"sample_rate": 44100,
								"alac_damage": d,
							},
						},
					},
				},
			})
		},
	}

	a, run := demoOver(t, routes)
	s := a.Store
	run(func() bool { return s.Loaded })

	a.OpenJob(jobID)
	tt := stillTester(a.View, 1280, 900)
	run(func() bool {
		tt.Frame()
		return s.Search.Album.Status == store.SearchReady && s.Search.Album.Run.OK
	})
	tt.Frame()

	// Before the hook runs, both the header pill and track row show ALAC damage.
	if !tt.HasText(locales.AlbumBadgeALACDamaged()) || !tt.HasText(locales.TrackStateALACDamaged()) {
		t.Fatalf("expected initial damaged badges on open album page, got: %q", tt.Texts())
	}

	// Hook clears damage on disk + DB, then streams hook_file_updated while the page stays open.
	cleared.Store(true)
	callsBefore := recordCalls.Load()
	rawClean, err := json.Marshal(baseItem(nil))
	if err != nil {
		t.Fatal(err)
	}
	s.ApplyEvent(jobID, domain.Event{
		ID:      11,
		JobID:   jobID,
		ItemID:  itemID,
		Type:    domain.EventHookFileUpdated,
		Payload: rawClean,
	})
	a.SyncStore()
	tt.Frame()

	run(func() bool {
		tt.Frame()
		return recordCalls.Load() > callsBefore && s.Search.Album.Run.OK
	})
	tt.Frame()

	if tt.HasText(locales.AlbumBadgeALACDamaged()) || tt.HasText(locales.TrackStateALACDamaged()) {
		t.Fatalf("stale ALAC damage remained on open album page after hook_file_updated: %q", tt.Texts())
	}
	if !tt.HasText(locales.TrackStateSaved()) {
		t.Fatalf("expected track row to flip to %q after repair, got: %q", locales.TrackStateSaved(), tt.Texts())
	}

	// Verify resource_updated over the overview feed also invalidates the cached PageRun
	// even when TracksDone and status are unchanged (e.g. external repair while viewing Album page).
	callsBeforeFeed := recordCalls.Load()
	s.ApplyMessage(domain.DownloadFeedMessage{
		Type:         "resource_updated",
		ResourceKind: domain.ResourceAlbum,
		ResourceID:   albumID,
		Resource: client.AlbumRecord{
			Album: domain.Album{
				ID:     albumID,
				Name:   "Fragile Violet - Single",
				Rollup: domain.Rollup{State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1},
			},
		},
	})
	a.SyncStore()
	run(func() bool {
		tt.Frame()
		return recordCalls.Load() > callsBeforeFeed && s.Search.Album.Run.OK
	})
}
