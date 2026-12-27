//go:build !js

package ui

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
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

type uiResetNopProcessor struct{}

func (uiResetNopProcessor) ValidateRequest(_ context.Context, raw string) (jobs.ValidationResult, error) {
	if strings.Contains(raw, "/album/") {
		parts := strings.Split(strings.TrimSuffix(raw, "/"), "/")
		id := parts[len(parts)-1]
		return jobs.ValidationResult{
			Type:       "album",
			Storefront: "jp",
			ID:         id,
		}, nil
	}
	return jobs.ValidationResult{}, nil
}

func (uiResetNopProcessor) ProcessJob(context.Context, domain.Job, jobs.Reporter) error {
	return nil
}

// TestPost28RedownloadPreviewAndExecutionParity compares the desktop sheet
// with the run planned through the production HTTP API and SQLite. A stale
// confirmation must bound replacements by song and slot, even at equal counts.
func TestPost28RedownloadPreviewAndExecutionParity(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	ctx := context.Background()
	now := time.Now().UTC()

	type harness struct {
		dbStore *db.Store
		config  *config.Store
		mgr     *jobs.Manager
		posts   atomic.Int32
		status  atomic.Int32
		a       *App
		run     func(func() bool)
	}

	newHarness := func(t *testing.T, cfg config.Config) *harness {
		t.Helper()
		dbStore := dbtest.Open(t)
		cfgStore := config.NewStore(cfg)
		logger := slog.New(slog.DiscardHandler)
		hub := events.NewHub()
		mgr := jobs.NewManager(dbStore, hub, uiResetNopProcessor{}, 1, logger)
		mgr.SetConfig(cfgStore.Get)
		// Record detail consults local Apple Library membership. No account
		// discovery, sync or download workers run in this test.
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
		h := &harness{dbStore: dbStore, config: cfgStore, mgr: mgr}
		rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Body != nil {
				defer r.Body.Close()
			}
			// Hold SSE until disconnect so only the HTTP reply can update
			// the preview or deliver the queued job to the desktop.
			if r.Header.Get("Accept") == "text/event-stream" {
				<-r.Context().Done()
				return nil, r.Context().Err()
			}
			if r.Method == http.MethodPost {
				h.posts.Add(1)
			}
			rec := httptest.NewRecorder()
			routes.ServeHTTP(rec, r)
			if r.Method == http.MethodPost {
				h.status.Store(int32(rec.Code))
			}
			return rec.Result(), nil
		})
		c := testkit.Client(t, "http://amdl.test", rt)
		a, run := threadApp(t, remoteSettings(), c, rt)
		a.Screen = ScreenQueue
		a.Settings.HideSidebar = true
		a.Store.WatchConfig()
		run(func() bool { return a.Store.Loaded && (a.Store.Config.Values != nil || a.Store.Config.Err != "") })
		if err := a.Store.Config.Err; err != "" {
			t.Fatal(err)
		}
		a.Store.Conn.Phase = client.Live
		h.a = a
		h.run = run
		return h
	}

	awaitPost := func(t *testing.T, h *harness, status int) {
		t.Helper()
		h.run(func() bool { return h.a.Store.Notice.Text != "" })
		if n, got := h.posts.Load(), h.status.Load(); n != 1 || int(got) != status {
			t.Errorf("got %d POSTs, HTTP %d, notice %q; want one HTTP %d", n, got, h.a.Store.Notice.Text, status)
		}
	}

	queuedPlan := func(t *testing.T, h *harness, status int) []jobs.PlannedSlot {
		t.Helper()
		awaitPost(t, h, status)
		runs, total, err := h.dbStore.ListJobs(ctx, db.JobListFilter{})
		if err != nil || total != 1 || runs[0].Status != domain.JobQueued {
			t.Fatalf("want one queued run, got %+v (%v)", runs, err)
		}
		job := h.a.Store.Job(runs[0].ID)
		if job == nil || h.a.Store.Notice.Error {
			t.Fatalf("desktop did not accept run %s: %q", runs[0].ID, h.a.Store.Notice.Text)
		}
		plan, err := h.mgr.PlanRun(ctx, job.Job)
		if err != nil {
			t.Fatalf("PlanRun: %v", err)
		}
		return plan.Slots
	}

	checkReplacements := func(t *testing.T, h *harness, want ...domain.FileKey) {
		t.Helper()
		slots := queuedPlan(t, h, http.StatusOK)
		if len(slots) != len(want) {
			t.Fatalf("planned %+v, want replacements for %+v", slots, want)
		}
		for _, key := range want {
			if !slices.ContainsFunc(slots, func(slot jobs.PlannedSlot) bool { return slot.FileKey == key && slot.Replace }) {
				t.Fatalf("planned %+v, want replacement for %+v", slots, key)
			}
		}
	}

	preview := func(t *testing.T, h *harness, tt *ui.Tester, hit client.SearchHit) {
		t.Helper()
		h.a.downloadAgain(hit)
		if h.a.asking == nil || h.a.asking.overwriteSig == nil {
			t.Fatal("redownload did not open an overwrite preview")
		}
		sig := h.a.asking.overwriteSig
		h.run(func() bool { return sig.Peek().Loaded || sig.Peek().Err != "" })
		if err := sig.Peek().Err; err != "" {
			t.Fatalf("overwrite preview: %s", err)
		}
		tt.Frame()
	}

	seedAlbum := func(t *testing.T, s *db.Store, id string, songs []string, overrides *config.DownloadOverrides) {
		t.Helper()
		if _, err := s.AddAlbum(ctx, db.AlbumAdd{
			ID: id, WantedAll: true, Source: domain.SourceManual, Overrides: overrides, Now: now,
		}); err != nil {
			t.Fatal(err)
		}
		tracks := make([]domain.Track, len(songs))
		for i, sid := range songs {
			tracks[i] = domain.Track{SongID: sid, DiscNumber: 1, TrackNumber: i + 1, SongNumber: i + 1, Name: "Track " + sid}
		}
		if err := s.ApplyAlbumRead(ctx, db.AlbumRead{
			Album:      domain.Album{ID: id, Name: "Moonlight", ArtistName: "Band", ReleaseTrackCount: len(songs)},
			Tracks:     tracks,
			Storefront: "jp",
			Now:        now,
		}); err != nil {
			t.Fatal(err)
		}
	}

	// s1 has a completed ALAC file. Each scenario sets up s2 separately.
	newPair := func(t *testing.T, id string) (*harness, domain.FileKey, domain.FileKey) {
		t.Helper()
		cfg := config.Default()
		cfg.Download.OverwriteExisting = false
		cfg.Download.QualityPriority = []string{"aac", "alac"}
		h := newHarness(t, cfg)
		seedAlbum(t, h.dbStore, id, []string{"s1", "s2"}, nil)
		k1 := domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: id, SongID: "s1", Slot: domain.SlotMain}
		k2 := domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: id, SongID: "s2", Slot: domain.SlotMain}
		if err := h.dbStore.MarkFileDone(ctx, k1, db.FileOutcome{Path: "/music/1.m4a", Codec: "alac", FileSize: 3000, Now: now}); err != nil {
			t.Fatal(err)
		}
		return h, k1, k2
	}

	failedRedownload := func(t *testing.T, h *harness, k2 domain.FileKey) {
		t.Helper()
		if err := h.dbStore.MarkFileDone(ctx, k2, db.FileOutcome{Path: "/music/2.m4a", Codec: "alac", FileSize: 3000, Now: now}); err != nil {
			t.Fatal(err)
		}
		if _, err := h.dbStore.MarkFileFailed(ctx, k2, db.FileFailure{Error: "timeout", RunID: "r0", Now: now.Add(time.Second), GiveUpAfter: 5}); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("failed_old_file_parity", func(t *testing.T) {
		h, k1, k2 := newPair(t, "alb-1")
		failedRedownload(t, h, k2)

		tt := stillTester(h.a.View, 1280, 800)
		defer tt.Close()

		hit := client.SearchHit{Type: "album", ID: "alb-1", Name: "Moonlight", URL: "https://music.apple.com/jp/album/moonlight/alb-1"}
		preview(t, h, tt, hit)
		wantTwo := locales.DownloadSheetOverwriteMany(2)
		if !tt.HasText(wantTwo) {
			t.Fatalf("Queue redownload modal must warn %q when s2 failed with old file still on disk, got %q", wantTwo, tt.Texts())
		}
		// Cancel writes 0.
		if err := tt.Click(locales.ActionCancel()); err != nil {
			t.Fatalf("cancel: %v", err)
		}
		tt.Frame()
		if n := h.posts.Load(); n != 0 {
			t.Fatalf("Cancel triggered %d POSTs, want 0", n)
		}

		// Confirm resets and plans 2 replacements matching preview.
		preview(t, h, tt, hit)
		if err := tt.Click(locales.ActionDownloadAgain()); err != nil {
			t.Fatalf("confirm redownload: %v", err)
		}
		checkReplacements(t, h, k1, k2)
	})

	t.Run("partial_missing_tracks_keeps_replace_false", func(t *testing.T) {
		h, _, k2 := newPair(t, "alb-partial-miss")
		failedRedownload(t, h, k2)

		tt := stillTester(h.a.View, 1280, 800)
		defer tt.Close()

		hit := client.SearchHit{
			Type: "album", ID: "alb-partial-miss", Name: "Moonlight",
			URL: "https://music.apple.com/jp/album/moonlight/alb-partial-miss",
			Resource: &domain.ResourceMark{
				Kind: domain.ResourceAlbum, ID: "alb-partial-miss",
				State: domain.RecordPartial, TracksDone: 1, TracksWanted: 2, WantedAll: true,
			},
		}
		h.a.download(hit)
		h.run(func() bool {
			return h.a.asking != nil && h.a.asking.open
		})
		tt.Frame()
		// Default selection on MarkPartial is "Missing tracks" (all == 0).
		if err := tt.Click(locales.ActionDownload()); err != nil {
			t.Fatalf("click Download (Missing tracks): %v", err)
		}
		slots := queuedPlan(t, h, http.StatusAccepted)
		if len(slots) != 1 || slots[0].FileKey != k2 || slots[0].Replace {
			t.Fatalf("Missing tracks planned %+v, want 1 slot s2 with Replace=false", slots)
		}
	})

	t.Run("saved_atmos_overrides_and_secondary_alac", func(t *testing.T) {
		cfg := config.Default()
		cfg.Download.OverwriteExisting = false
		cfg.Download.QualityPriority = []string{"alac", "aac"}
		cfg.Download.CodecAlternative = false
		h := newHarness(t, cfg)

		atmos := []string{"ec3", "alac"}
		seedAlbum(t, h.dbStore, "alb-atmos", []string{"s1"}, &config.DownloadOverrides{QualityPriority: &atmos})
		kMain := domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: "alb-atmos", SongID: "s1", Slot: domain.SlotMain}
		kSec := domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: "alb-atmos", SongID: "s1", Slot: "alac"}
		if err := h.dbStore.MarkFileDone(ctx, kMain, db.FileOutcome{Path: "/music/01-ec3.m4a", Codec: "ec3", FileSize: 2000, Now: now}); err != nil {
			t.Fatal(err)
		}
		if err := h.dbStore.RequestSlot(ctx, kSec, now); err != nil {
			t.Fatal(err)
		}
		if err := h.dbStore.MarkFileDone(ctx, kSec, db.FileOutcome{Path: "/music/01-alac.m4a", Codec: "alac", FileSize: 3000, Now: now}); err != nil {
			t.Fatal(err)
		}

		tt := stillTester(h.a.View, 1280, 800)
		defer tt.Close()

		hit := client.SearchHit{Type: "album", ID: "alb-atmos", Name: "Atmos Album", URL: "https://music.apple.com/jp/album/atmos/alb-atmos"}
		preview(t, h, tt, hit)
		texts := strings.Join(tt.Texts(), " | ")
		if !strings.Contains(texts, locales.QualityDolbyAtmos()) {
			t.Fatalf("saved Atmos override preview must mention %q, got %q", locales.QualityDolbyAtmos(), texts)
		}
		if strings.Contains(texts, locales.DownloadSheetQualityConflict("ALAC")) {
			t.Fatalf("saved Atmos override with secondary alac falsely triggered conflict: %q", texts)
		}
		if err := tt.Click(locales.ActionDownloadAgain()); err != nil {
			t.Fatalf("Confirm was falsely disabled under saved Atmos override: %v", err)
		}
		checkReplacements(t, h, kMain, kSec)
	})

	for _, tc := range []struct {
		name                         string
		completeSecond, missingFirst bool
	}{
		{name: "redl_one_file_unchanged"},
		{name: "redl_growth_blocks_silent_expansion", completeSecond: true},
		{name: "redl_same_count_different_song", completeSecond: true, missingFirst: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, k1, k2 := newPair(t, "alb-growth")
			// s2 failed on first download with NO completed file yet.
			if _, err := h.dbStore.MarkFileFailed(ctx, k2, db.FileFailure{Error: "network", RunID: "r0", Now: now.Add(time.Second), GiveUpAfter: 5}); err != nil {
				t.Fatal(err)
			}

			tt := stillTester(h.a.View, 1280, 800)
			defer tt.Close()

			hit := client.SearchHit{Type: "album", ID: "alb-growth", Name: "Moonlight", URL: "https://music.apple.com/jp/album/moonlight/alb-growth"}
			preview(t, h, tt, hit)
			wantOne := locales.DownloadSheetOverwriteOne()
			if !tt.HasText(wantOne) {
				t.Fatalf("growth preview want %q, got %q", wantOne, tt.Texts())
			}

			if !tc.completeSecond {
				if err := tt.Click(locales.ActionDownloadAgain()); err != nil {
					t.Fatalf("click confirm: %v", err)
				}
				slots := queuedPlan(t, h, http.StatusOK)
				if len(slots) != 2 || slots[0].FileKey != k1 || !slots[0].Replace || slots[1].FileKey != k2 || slots[1].Replace {
					t.Fatalf("planned %+v, want only s1 replaced and s2 filled", slots)
				}
				return
			}

			// Another client completes s2, optionally replacing s1 as the only
			// existing file. The desktop still holds the s1:main confirmation.
			wantFirst := domain.AudioDone
			if tc.missingFirst {
				if changed, err := h.dbStore.MarkFileMissing(ctx, k1, now.Add(2*time.Second)); err != nil || !changed {
					t.Fatalf("mark s1 missing: changed=%v, err=%v", changed, err)
				}
				wantFirst = domain.AudioMissing
			}
			if err := h.dbStore.MarkFileDone(ctx, k2, db.FileOutcome{Path: "/music/newer.m4a", Codec: "alac", FileSize: 3200, Now: now.Add(2 * time.Second)}); err != nil {
				t.Fatal(err)
			}
			files := func() []domain.File {
				t.Helper()
				rows, err := h.dbStore.ListFiles(ctx, k1.OwnerKind, k1.OwnerID)
				if err != nil {
					t.Fatal(err)
				}
				return rows
			}
			before := files()
			if len(before) != 2 || before[0].FileKey != k1 || before[0].AudioState != wantFirst ||
				before[1].FileKey != k2 || before[1].AudioState != domain.AudioDone {
				t.Fatalf("unexpected slots before stale confirmation: %+v", before)
			}

			if err := tt.Click(locales.ActionDownloadAgain()); err != nil {
				t.Fatalf("click confirm: %v", err)
			}
			awaitPost(t, h, http.StatusConflict)
			tt.Frame()
			if want := locales.DownloadOverwriteChanged(); !h.a.Store.Notice.Error || !tt.HasText(want) {
				t.Errorf("want visible overwrite rejection %q, got %q", want, tt.Texts())
			}
			if _, total, err := h.dbStore.ListJobs(ctx, db.JobListFilter{}); err != nil || total != 0 {
				t.Errorf("jobs after stale confirmation = %d (%v), want none", total, err)
			}
			if after := files(); !reflect.DeepEqual(before, after) {
				t.Errorf("stale confirmation changed slots: before %+v, after %+v", before, after)
			}
		})
	}

	t.Run("explicit_quality_survives_a_smaller_replacement_set_and_new_defaults", func(t *testing.T) {
		cfg := config.Default()
		cfg.Download.QualityPriority = []string{"alac", "ec3", "aac"}
		h := newHarness(t, cfg)
		hit := client.SearchHit{Type: "album", ID: "alb-choice", Name: "Moonlight", AudioTraits: []string{"lossless", "atmos"}}
		seedAlbum(t, h.dbStore, hit.ID, []string{"s1", "s2"}, nil)
		first := domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: hit.ID, SongID: "s1", Slot: domain.SlotMain}
		second := first
		second.SongID = "s2"
		for _, key := range []domain.FileKey{first, second} {
			if err := h.dbStore.MarkFileDone(ctx, key, db.FileOutcome{Path: "/music/" + key.SongID + ".m4a", Codec: "alac", Now: now}); err != nil {
				t.Fatal(err)
			}
		}
		tt := stillTester(h.a.View, 1280, 800)
		defer tt.Close()
		preview(t, h, tt, hit)
		if err := tt.Click(locales.QualityDolbyAtmos()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !tt.HasText(locales.DownloadSheetOverwriteMany(2)) {
			t.Fatalf("want two files in the confirmation, got %q", tt.Texts())
		}

		// The dialog still holds the original choice when another client
		// changes defaults and reports that the second file went missing.
		cfg.Download.QualityPriority = []string{"aac", "alac"}
		h.config.Set(cfg)
		if changed, err := h.dbStore.MarkFileMissing(ctx, second, now.Add(time.Second)); err != nil || !changed {
			t.Fatalf("mark s2 missing: changed=%v, err=%v", changed, err)
		}
		if err := tt.Click(locales.ActionDownloadAgain()); err != nil {
			t.Fatal(err)
		}
		slots := queuedPlan(t, h, http.StatusOK)
		if len(slots) != 2 || slots[0].FileKey != first || !slots[0].Replace || slots[1].FileKey != second || slots[1].Replace {
			t.Fatalf("planned %+v, want only s1 replaced and s2 restored", slots)
		}
		for _, slot := range slots {
			if !slices.Equal(slot.QualityPriority, []string{"ec3", "alac", "aac"}) {
				t.Fatalf("slot %s lost the selected Atmos priority: %v", slot.SongID, slot.QualityPriority)
			}
		}
	})

	t.Run("redl_growth_plain_control", func(t *testing.T) {
		h, k1, k2 := newPair(t, "alb-plain")
		if err := h.dbStore.MarkFileDone(ctx, k2, db.FileOutcome{Path: "/music/2.m4a", Codec: "alac", FileSize: 3000, Now: now}); err != nil {
			t.Fatal(err)
		}

		tt := stillTester(h.a.View, 1280, 800)
		defer tt.Close()

		hit := client.SearchHit{Type: "album", ID: "alb-plain", Name: "Moonlight", URL: "https://music.apple.com/jp/album/moonlight/alb-plain"}
		preview(t, h, tt, hit)
		if !tt.HasText(locales.DownloadSheetOverwriteMany(2)) {
			t.Fatalf("plain preview = %q, want 2 files", tt.Texts())
		}
		if err := tt.Click(locales.ActionDownloadAgain()); err != nil {
			t.Fatalf("click confirm: %v", err)
		}
		checkReplacements(t, h, k1, k2)
	})
}

func TestOverwriteVideoUsesEffectiveRecordQuality(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Download.MusicVideoQuality = "720p"
	cfg.Download.MusicVideoCodec = "h264"
	d := &downloadAsk{hit: client.SearchHit{Type: "music-video"}, mvQuality: cfg.Download.MusicVideoQuality, mvCodec: cfg.Download.MusicVideoCodec}
	for _, v := range []struct{ quality, codec string }{{"1080p", "hevc"}, {"best", ""}, {"4k", "h264"}} {
		overrides := &config.DownloadOverrides{MusicVideoQuality: &v.quality, MusicVideoCodec: &v.codec}
		run, err := overrides.ApplyValidated(cfg)
		if err != nil {
			t.Fatal(err)
		}
		label, codec := formatOverwriteTarget(d, store.OverwriteInfo{Overrides: overrides}, 0)
		want := run.Download.MusicVideoCodec
		if want == "h264" {
			want = "avc"
		}
		if !strings.Contains(label, run.Download.MusicVideoQuality) || codec != want {
			t.Errorf("override %q/%q previews as %q/%q, run uses %q/%q", v.quality, v.codec, label, codec, run.Download.MusicVideoQuality, run.Download.MusicVideoCodec)
		}
	}
}
