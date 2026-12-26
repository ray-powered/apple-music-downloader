package ui

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

// The choices go out as the job's overrides, or as the codec order of a
// reset where the sheet downloads again; which choices a hit offers is
// format.QualityChoices.
func TestTheDownloadChoicesBecomeTheJobsOverrides(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	d := downloadAsk{codecs: []string{"alac", "ec3"}, priority: []string{"alac", "ec3", "aac"}, codec: 1}
	o := d.overrides()
	if o == nil || !slices.Equal(*o.QualityPriority, []string{"ec3", "alac", "aac"}) {
		t.Errorf("Dolby chosen: %+v", o)
	}
	if d.replaces() {
		t.Error("a hit with nothing downloaded downloads again")
	}
	if o := (&downloadAsk{}).overrides(); o != nil {
		t.Errorf("nothing to ask: %+v", o)
	}
	for _, c := range []struct {
		again store.MarkState
		all   int
		want  bool
	}{{store.MarkDone, 0, true}, {store.MarkPartial, 0, false}, {store.MarkPartial, 1, true}, {store.MarkNone, 1, false}} {
		if got := (&downloadAsk{again: c.again, all: c.all}).replaces(); got != c.want {
			t.Errorf("again %v, all %d: replaces %v, want %v", c.again, c.all, got, c.want)
		}
	}
}

func TestSearchShowsOneGroupUnderTabsAndReadsItsNextPages(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoApp(t)
	a.Screen = ScreenHome
	tt := stillTester(a.View, 1280, 800)
	a.Store.SetOmniText("a")
	tt.Frame()
	run(func() bool { return demoSearchReady(a) })
	tt.Frame()
	songs := len(a.Store.Search.Result.Songs.Items)
	if songs != store.SearchFirst || !tt.HasText("Playlists") {
		t.Fatalf("first page: %d songs, texts %q", songs, tt.Texts())
	}
	if err := tt.Click("See all songs"); err != nil {
		t.Fatal(err)
	}
	if a.Store.Search.Focus != "songs" {
		t.Fatalf("focus %q after See all songs", a.Store.Search.Focus)
	}
	// The short page asks for the next one at once.
	run(func() bool {
		tt.Frame()
		return len(a.Store.Search.Result.Songs.Items) > songs
	})
	for _, g := range store.SearchGroups {
		if _, ok := tt.Find(groupTitle(g)); !ok {
			t.Errorf("no %s tab in %q", groupTitle(g), tt.Texts())
		}
	}
	if hits := a.Store.Search.ShownHits(); len(hits) == 0 || hits[0].Type != "song" {
		t.Errorf("the keys walk %d hits, the first a %s", len(hits), hits[0].Type)
	}
	if err := tt.Click("Playlists"); err != nil {
		t.Fatal(err)
	}
	if a.Store.Search.Focus != "playlists" || tt.HasText("Show more") {
		t.Errorf("after the Playlists tab: focus %q, texts %q", a.Store.Search.Focus, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	if a.Store.Search.Focus != "" {
		t.Errorf("Escape left the focus on %q", a.Store.Search.Focus)
	}
}

func TestASongInLosslessAndDolbyAsksWhichBeforeItDownloads(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoApp(t)
	a.Screen = ScreenHome
	tt := stillTester(a.View, 1280, 800)
	// Its album's record downloaded two tracks and has no run.
	a.Store.SetOmniText("evening rounds")
	tt.Frame()
	run(func() bool { return a.Store.Search.Status == store.SearchReady && a.Store.Config.Values != nil })
	tt.Frame()
	jobs := len(a.Store.Jobs)
	if err := tt.Click("Download Evening Rounds"); err != nil {
		t.Fatalf("%v in %q", err, tt.Texts())
	}
	for _, want := range []string{"Download “Evening Rounds”", "Lossless", "Dolby Atmos"} {
		if !tt.HasText(want) {
			t.Errorf("no %q in the sheet: %q", want, tt.Texts())
		}
	}
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "In your library") {
		t.Errorf("a song not downloaded asks about the library: %q", tt.Texts())
	}
	if len(a.Store.Search.Starting) != 0 {
		t.Fatal("the download started before the sheet's answer")
	}
	if err := tt.Click("Download"); err != nil {
		t.Fatal(err)
	}
	run(func() bool { return len(a.Store.Jobs) > jobs })
	tt.Frame()
	if tt.HasText("Dolby Atmos") {
		t.Errorf("the sheet stayed: %q", tt.Texts())
	}
}

func TestCompletedJobDownloadAgainOpensSheetAndResetsOnFirstClick(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var (
		mu          sync.Mutex
		submitCalls int
		resumes     []string
		resets      []struct {
			path string
			req  client.RecordReset
		}
	)
	c := testkit.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/downloads":
			var req domain.DownloadRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			submitCalls++
			mu.Unlock()
			if len(req.URLs) == 1 && (strings.Contains(req.URLs[0], "?i=song-42") || strings.Contains(req.URLs[0], "?i=song-wait")) {
				jobID := "j-song"
				if strings.Contains(req.URLs[0], "?i=song-wait") {
					jobID = "j-song-wait"
				}
				w.WriteHeader(http.StatusAccepted)
				_ = json.NewEncoder(w).Encode(domain.BatchSubmitResponse{
					Accepted: 1,
					Results: []domain.SubmitResult{{
						URL:      req.URLs[0],
						Status:   domain.SubmitAccepted,
						Resource: &domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "alb-9"},
						Job: &domain.Job{
							ID: jobID, Type: "song", Status: domain.JobCompleted,
							ResourceKind: domain.ResourceAlbum, ResourceID: "alb-9",
						},
					}},
				})
				return
			}
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(domain.BatchSubmitResponse{
				Accepted: 1,
				Results: []domain.SubmitResult{{
					Status:   domain.SubmitAlreadyDownloaded,
					Resource: &domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "alb-1"},
				}},
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/resume"):
			mu.Lock()
			resumes = append(resumes, r.URL.Path)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(domain.ResourceMark{
				Kind: domain.ResourceAlbum, ID: "alb-paused",
				State: domain.RecordPartial, TracksDone: 1, TracksWanted: 5, WantedAll: true, Paused: false,
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/reset"):
			var body client.RecordReset
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			resets = append(resets, struct {
				path string
				req  client.RecordReset
			}{path: r.URL.Path, req: body})
			resetIdx := len(resets)
			mu.Unlock()
			if len(body.Songs) > 0 && body.Songs[0] == "song-wait" {
				_ = json.NewEncoder(w).Encode(map[string]any{"job": nil})
				return
			}
			jobID := "j-reset"
			resID := "alb-1"
			if len(body.Songs) > 0 {
				jobID = "j-song-reset"
				resID = "alb-9"
			} else if resetIdx > 1 {
				jobID = "j-reset-2"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"job": domain.Job{
					ID: jobID, Type: "album", Status: domain.JobQueued,
					ResourceKind: domain.ResourceAlbum, ResourceID: resID,
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	a, run := threadApp(t, remoteSettings(), c, nil)
	s := a.Store

	// 1. Completed job opened via OpenJob with no cached RecordMark or Queue entry.
	doneJob := domain.Job{
		ID: "j-done", Type: "album", Status: domain.JobCompleted,
		Input:        "https://music.apple.com/us/album/moonshot/alb-1",
		ResourceKind: domain.ResourceAlbum, ResourceID: "alb-1",
		Title: "Moonshot", ArtistName: "Suisei", TotalItems: 5, CompletedItems: 5,
	}
	doneJob2 := domain.Job{
		ID: "j-done-2", Type: "album", Status: domain.JobCompleted,
		Input:        "https://music.apple.com/us/album/comet/alb-2",
		ResourceKind: domain.ResourceAlbum, ResourceID: "alb-2",
		Title: "Comet", ArtistName: "Suisei", TotalItems: 4, CompletedItems: 4,
	}
	s.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{doneJob, doneJob2}})
	s.Config.Values = map[string]any{"download": map[string]any{"quality_priority": []any{"alac", "ec3"}}}
	a.OpenJob(doneJob.ID)
	s.Search.Album.Status = store.SearchReady
	s.Search.Album.Album = client.Album{
		ID: "alb-1", Title: "Moonshot", ArtistName: "Suisei",
		AudioTraits: []string{"lossless", "atmos"},
	}
	a.Sync()

	tt := stillTester(a.View, 1280, 800)
	if err := tt.Click("Download Moonshot again"); err != nil {
		t.Fatalf("click Download again: %v in %q", err, tt.Texts())
	}
	if a.asking == nil || !a.asking.open || a.asking.again != store.MarkDone {
		t.Fatalf("first click did not open MarkDone sheet: %+v", a.asking)
	}
	if !slices.Equal(a.asking.codecs, []string{"alac", "ec3"}) {
		t.Errorf("sheet codecs = %v, want [alac ec3] from SearchReady album traits", a.asking.codecs)
	}

	// Confirming the sheet calls Reset, never SubmitHit.
	a.start(a.asking)
	a.asking = nil
	a.Sync()
	run(func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(resets) == 1
	})
	mu.Lock()
	gotSubmit := submitCalls
	gotReset := resets[0]
	mu.Unlock()
	if gotSubmit != 0 {
		t.Fatalf("SubmitHit was called %d times, want 0", gotSubmit)
	}
	if gotReset.path != "/api/v1/library/albums/alb-1/reset" || len(gotReset.req.Songs) != 0 {
		t.Fatalf("unexpected reset call: %+v", gotReset)
	}

	// 2. OpenAlbum with Resource == nil binding a completed job still opens the redownload sheet.
	a.OpenAlbum(client.SearchHit{
		Type: "album", ID: "alb-2", Name: "Comet",
		URL: "https://music.apple.com/us/album/comet/alb-2",
	})
	s.Search.Album.Status = store.SearchReady
	s.Search.Album.Album = client.Album{ID: "alb-2", Title: "Comet", ArtistName: "Suisei"}
	a.Sync()
	tt.Frame()
	if err := tt.Click("Download Comet again"); err != nil {
		t.Fatalf("OpenAlbum bound completed job click Download again: %v in %q", err, tt.Texts())
	}
	if a.asking == nil || !a.asking.open || a.asking.again != store.MarkDone {
		t.Fatalf("OpenAlbum bound completed job did not open MarkDone sheet: %+v", a.asking)
	}
	a.asking = nil

	// 3. Redownloading a song whose Hit.Resource is nil (after its submitted job completed)
	// resolves the song's album record via HitRef and calls Reset instead of SubmitHit.
	song := client.SearchHit{
		Type: "song", ID: "song-42", Name: "Moonshot",
		URL: "https://music.apple.com/us/album/moonshot/alb-9?i=song-42",
	}
	s.SubmitHit(song, nil)
	run(func() bool {
		mark, _ := s.HitMark(song)
		return mark == store.MarkDone
	})
	a.download(song)
	if a.asking == nil || !a.asking.open || a.asking.again != store.MarkDone {
		t.Fatalf("song redownload did not open MarkDone sheet: %+v", a.asking)
	}
	a.start(a.asking)
	a.asking = nil
	run(func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(resets) == 2
	})
	mu.Lock()
	gotSubmit = submitCalls
	songReset := resets[1]
	mu.Unlock()
	if gotSubmit != 1 {
		t.Fatalf("song redownload fell back to SubmitHit (submitCalls=%d, want 1)", gotSubmit)
	}
	if songReset.path != "/api/v1/library/albums/alb-9/reset" || !slices.Equal(songReset.req.Songs, []string{"song-42"}) {
		t.Fatalf("unexpected song reset call: %+v", songReset)
	}
	// After Reset queues the new song job, HitMark must point to the active reset
	// job rather than staying stuck on the earlier completed run in Search.sent.
	run(func() bool {
		mark, jobID := s.HitMark(song)
		return mark == store.MarkActive && jobID == "j-song-reset"
	})

	// 4. When Reset succeeds with job == nil (queue full / waiting), the stale
	// completed song job is cleared from Search.sent so refreshed states apply.
	waitSong := client.SearchHit{
		Type: "song", ID: "song-wait", Name: "Waiting Song",
		URL: "https://music.apple.com/us/album/moonshot/alb-9?i=song-wait",
	}
	s.SubmitHit(waitSong, nil)
	run(func() bool {
		mark, _ := s.HitMark(waitSong)
		return mark == store.MarkDone
	})
	a.download(waitSong)
	if a.asking == nil || !a.asking.open || a.asking.again != store.MarkDone {
		t.Fatalf("waitSong redownload did not open MarkDone sheet: %+v", a.asking)
	}
	a.start(a.asking)
	a.asking = nil
	run(func() bool {
		mark, _ := s.HitMark(waitSong)
		return mark == store.MarkNone
	})

	// 5. A completed job page for a paused album resumes the record rather than
	// bypassing Resume and sending an audio reset that leaves the album stalled.
	pausedJob := domain.Job{
		ID: "j-paused-done", Type: "album", Status: domain.JobCompleted,
		Input:        "https://music.apple.com/us/album/paused/alb-paused",
		ResourceKind: domain.ResourceAlbum, ResourceID: "alb-paused",
		Title: "Paused Album", ArtistName: "Suisei", TotalItems: 1, CompletedItems: 1,
	}
	s.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{pausedJob}})
	s.SeedQueue([]store.Record{{
		Ref:       domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "alb-paused"},
		Rollup:    domain.Rollup{State: domain.RecordPartial, TracksDone: 1, TracksWanted: 5},
		WantedAll: true,
		Paused:    true,
	}})
	a.OpenJob(pausedJob.ID)
	s.Search.Album.Status = store.SearchReady
	s.Search.Album.Album = client.Album{ID: "alb-paused", Title: "Paused Album", ArtistName: "Suisei"}
	a.Sync()
	tt.Frame()
	if err := tt.Click("Download Paused Album again"); err != nil {
		t.Fatalf("click Download again on paused album: %v in %q", err, tt.Texts())
	}
	if a.asking != nil {
		t.Fatalf("paused album opened reset sheet %+v instead of resuming", a.asking)
	}
	run(func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(resumes) == 1
	})
	mu.Lock()
	gotResume := resumes[0]
	gotResetCount := len(resets)
	mu.Unlock()
	if gotResume != "/api/v1/library/albums/alb-paused/resume" {
		t.Fatalf("unexpected resume path %q", gotResume)
	}
	if gotResetCount != 3 {
		t.Fatalf("paused album unexpectedly triggered reset (resets=%d, want 3)", gotResetCount)
	}
}

func TestQueueRedownloadOverwriteModalShowsFilesAndCodecsAndGuardsCancel(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var (
		mu     sync.Mutex
		resets int
	)
	c := testkit.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/albums/alb-ov":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"pinned_storefront": "jp",
				"tracks": []map[string]any{
					{
						"song_id": "s1",
						"files": []map[string]any{{
							"slot":        "main",
							"audio_state": domain.AudioDone,
							"path":        "/music/Band/Moonlight/01 Opening.m4a",
							"codec":       "alac",
							"bit_depth":   24,
							"sample_rate": 96000,
						}},
					},
					{
						"song_id": "s2",
						"files": []map[string]any{{
							"slot":        "main",
							"audio_state": domain.AudioDone,
							"path":        "/music/Band/Moonlight/02 Encore.m4a",
							"codec":       "alac",
							"bit_depth":   24,
							"sample_rate": 96000,
						}},
					},
					{
						"song_id": "s3",
						"files": []map[string]any{{
							"slot":        "main",
							"audio_state": domain.AudioDone,
							"path":        "/music/Band/Moonlight/03 Finale.m4a",
							"codec":       "alac",
							"bit_depth":   24,
							"sample_rate": 96000,
						}},
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/library/albums/alb-ov/reset":
			mu.Lock()
			resets++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"job": domain.Job{
					ID: "j-ov-reset", Type: "album", Status: domain.JobQueued,
					ResourceKind: domain.ResourceAlbum, ResourceID: "alb-ov",
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	a, run := threadApp(t, remoteSettings(), c, nil)
	s := a.Store
	a.Screen = ScreenQueue
	a.Settings.HideSidebar = true
	s.Config.Values = map[string]any{
		"download": map[string]any{
			"quality_priority": []any{"aac", "alac"},
		},
	}
	s.ApplySnapshot(client.DownloadList{})
	s.SeedQueue([]store.Record{{
		Ref:        domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "alb-ov"},
		Name:       "Moonlight",
		By:         "Band",
		Storefront: "jp",
		ResolvedAt: true,
		Rollup:     domain.Rollup{State: domain.RecordComplete, TracksDone: 3, TracksWanted: 3},
	}})
	s.Conn.Phase = client.Live
	s.Loaded = true
	a.Sync()

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()

	// Triggering "Download again" from the Queue row menu must open the confirmation
	// modal instead of firing Reset immediately.
	openRowMenuItem(t, tt, "Moonlight", "Download again")
	run(func() bool {
		return a.asking != nil && a.asking.overwriteSig != nil && a.asking.overwriteSig.Peek().Loaded
	})
	tt.Frame()

	mu.Lock()
	beforeConfirm := resets
	mu.Unlock()
	if beforeConfirm != 0 {
		t.Fatalf("Reset fired %d times before user confirmed overwrite modal", beforeConfirm)
	}
	for _, want := range []string{
		"Will overwrite 3 existing local files.",
		"01 Opening.m4a",
		"02 Encore.m4a",
		"+1 more",
		"ALAC 24/96",
		"→",
		"AAC 256",
	} {
		if !tt.HasText(want) {
			t.Fatalf("overwrite modal missing %q in %q", want, tt.Texts())
		}
	}

	// Clicking Cancel closes the modal with zero writes/resets.
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	tt.Frame()
	if a.asking != nil {
		t.Fatalf("Cancel left download confirmation modal open")
	}
	mu.Lock()
	afterCancel := resets
	mu.Unlock()
	if afterCancel != 0 {
		t.Fatalf("Cancel triggered %d resets, want 0", afterCancel)
	}

	// Re-open and confirm -> triggers exactly 1 Reset.
	openRowMenuItem(t, tt, "Moonlight", "Download again")
	run(func() bool {
		return a.asking != nil && a.asking.overwriteSig != nil && a.asking.overwriteSig.Peek().Loaded
	})
	tt.Frame()
	if err := tt.Click("Download again"); err != nil {
		t.Fatalf("click Download again confirm: %v", err)
	}
	run(func() bool {
		mu.Lock()
		defer mu.Unlock()
		return resets == 1
	})
}

func TestRedownloadOverwriteGuardsUnloadedErrorLiveSSEAndPartialJobCache(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var (
		mu          sync.Mutex
		resets      int
		albB2Calls  int
		albB2Mode   string // "block-err", "one", "block-three", "three"
		albB2Gate   chan struct{}
		albB2InHit  chan struct{}
		albB23Calls int
	)
	albB2Mode = "block-err"
	albB2Gate = make(chan struct{})
	albB2InHit = make(chan struct{}, 4)

	c := testkit.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/albums/alb-b2":
			mu.Lock()
			albB2Calls++
			mode := albB2Mode
			gate := albB2Gate
			mu.Unlock()
			select {
			case albB2InHit <- struct{}{}:
			default:
			}
			if mode == "block-err" || mode == "block-three" {
				select {
				case <-gate:
				case <-r.Context().Done():
					return
				}
			}
			if mode == "block-err" {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "boom"})
				return
			}
			tracks := []map[string]any{{
				"song_id": "s1",
				"files": []map[string]any{{
					"slot": "main", "audio_state": domain.AudioDone,
					"path": "/music/Band/Live/01 First.m4a", "codec": "alac", "bit_depth": 24, "sample_rate": 96000,
				}},
			}}
			if mode == "block-three" || mode == "three" {
				tracks = append(tracks,
					map[string]any{
						"song_id": "s2",
						"files": []map[string]any{{
							"slot": "main", "audio_state": domain.AudioDone,
							"path": "/music/Band/Live/02 Second.m4a", "codec": "alac", "bit_depth": 24, "sample_rate": 96000,
						}},
					},
					map[string]any{
						"song_id": "s3",
						"files": []map[string]any{{
							"slot": "main", "audio_state": domain.AudioDone,
							"path": "/music/Band/Live/03 Third.m4a", "codec": "alac", "bit_depth": 24, "sample_rate": 96000,
						}},
					},
				)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"pinned_storefront": "jp", "tracks": tracks})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/albums/alb-b2-3":
			mu.Lock()
			albB23Calls++
			mu.Unlock()
			// 3-track album whose main slots are pinned to ["aac"] despite global ["alac", "aac"].
			_ = json.NewEncoder(w).Encode(map[string]any{
				"pinned_storefront": "jp",
				"tracks": []map[string]any{
					{"song_id": "t1", "files": []map[string]any{{"slot": "main", "audio_state": domain.AudioDone, "quality_priority": []string{"aac"}, "path": "/music/Band/Three/01 One.m4a", "codec": "aac", "bitrate": 256}}},
					{"song_id": "t2", "files": []map[string]any{{"slot": "main", "audio_state": domain.AudioDone, "quality_priority": []string{"aac"}, "path": "/music/Band/Three/02 Two.m4a", "codec": "aac", "bitrate": 256}}},
					{"song_id": "t3", "files": []map[string]any{{"slot": "main", "audio_state": domain.AudioDone, "quality_priority": []string{"aac"}, "path": "/music/Band/Three/03 Three.m4a", "codec": "aac", "bitrate": 256}}},
				},
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/reset"):
			mu.Lock()
			resets++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"job": domain.Job{ID: "j-reset", Type: "album", Status: domain.JobQueued, ResourceKind: domain.ResourceAlbum, ResourceID: "alb-b2"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	a, run := threadApp(t, remoteSettings(), c, nil)
	s := a.Store
	a.Screen = ScreenQueue
	a.Settings.HideSidebar = true
	s.Config.Values = map[string]any{"download": map[string]any{"quality_priority": []any{"alac", "aac"}}}
	s.ApplySnapshot(client.DownloadList{})
	s.SeedQueue([]store.Record{
		{
			Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "alb-b2"}, Name: "Live Album", By: "Band",
			ResolvedAt: true, Rollup: domain.Rollup{State: domain.RecordComplete, TracksDone: 1, TracksWanted: 3},
		},
		{
			Ref: domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "alb-b2-3"}, Name: "Three Track Album", By: "Band",
			ResolvedAt: true, Rollup: domain.Rollup{State: domain.RecordComplete, TracksDone: 3, TracksWanted: 3},
		},
	})
	s.Conn.Phase = client.Live
	s.Loaded = true
	a.Sync()

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()

	// (a) Blocking GET: Confirm must be disabled and clicking it sends 0 Reset requests.
	openRowMenuItem(t, tt, "Live Album", "Download again")
	<-albB2InHit
	tt.Frame()
	if !tt.HasText("Checking existing files…") {
		t.Fatalf("[B2a] missing loading state while GET blocked: %q", tt.Texts())
	}
	_ = tt.Click("Download again")
	tt.Frame()
	mu.Lock()
	if resets != 0 {
		mu.Unlock()
		t.Fatalf("[B2a] Reset fired while overwrite GET was still blocked")
	}
	mu.Unlock()

	// Release GET with 500 error: Confirm stays disabled, Retry button appears.
	close(albB2Gate)
	run(func() bool {
		return a.asking != nil && a.asking.overwriteSig != nil && a.asking.overwriteSig.Peek().Err != ""
	})
	tt.Frame()
	if !tt.HasText(locales.DownloadSheetCheckFailed()) || !tt.HasText(locales.ActionRetry()) {
		t.Fatalf("[B2a] error state missing retry UI: %q", tt.Texts())
	}
	_ = tt.Click("Download again")
	tt.Frame()
	mu.Lock()
	if resets != 0 {
		mu.Unlock()
		t.Fatalf("[B2a] Reset fired while overwrite GET was in error state")
	}
	albB2Mode = "one"
	mu.Unlock()

	// Clicking Retry loads 1 file and unlocks Confirm.
	if err := tt.Click("Retry"); err != nil {
		t.Fatalf("[B2a] click Retry: %v", err)
	}
	run(func() bool {
		return a.asking != nil && a.asking.overwriteSig != nil && a.asking.overwriteSig.Peek().Loaded
	})
	tt.Frame()
	if !tt.HasText("Will overwrite 1 existing local file.") || !tt.HasText("01 First.m4a") {
		t.Fatalf("[B2a] Retry did not populate 1-file summary: %q", tt.Texts())
	}

	// (b) Live SSE update while modal is open (1 -> 3 completed tracks):
	// modal must immediately lock Confirm, re-fetch authoritative files, and update to 3 files.
	mu.Lock()
	albB2Mode = "block-three"
	albB2Gate = make(chan struct{})
	gate2 := albB2Gate
	mu.Unlock()
	s.ApplyMessage(domain.DownloadFeedMessage{
		Type:         "resource_updated",
		ResourceKind: domain.ResourceAlbum,
		ResourceID:   "alb-b2",
		Resource: client.AlbumRecord{
			Album: domain.Album{
				ID: "alb-b2", Name: "Live Album", ArtistName: "Band",
				Rollup: domain.Rollup{State: domain.RecordComplete, TracksDone: 3, TracksWanted: 3},
			},
		},
	})
	a.Sync()
	tt.Frame()
	<-albB2InHit
	tt.Frame()
	if a.asking.overwriteSig.Peek().Loaded {
		t.Fatalf("[B2b] Confirm stayed Loaded=true while SSE re-fetch was in flight")
	}
	_ = tt.Click("Download again")
	tt.Frame()
	mu.Lock()
	if resets != 0 {
		mu.Unlock()
		t.Fatalf("[B2b] Reset fired with stale 1-file summary during SSE re-fetch")
	}
	mu.Unlock()

	close(gate2)
	run(func() bool {
		ov := a.asking.overwriteSig.Peek()
		return ov.Loaded && ov.Files == 3
	})
	tt.Frame()
	if !tt.HasText("Will overwrite 3 existing local files.") || !tt.HasText("02 Second.m4a") {
		t.Fatalf("[B2b] modal did not refresh to 3 files after SSE: %q", tt.Texts())
	}
	if err := tt.Click("Download again"); err != nil {
		t.Fatalf("[B2b] confirm refreshed modal: %v", err)
	}
	run(func() bool {
		mu.Lock()
		defer mu.Unlock()
		return resets == 1
	})

	// (c) 3-track completed album whose cached LastRun is only a 1-track retry job:
	// LocalOverwrite must NOT return Loaded=true with Files=1; opening the modal
	// must fetch authoritative GET showing all 3 files AND pinned AAC->AAC ([R1]).
	s.ApplySnapshot(client.DownloadList{
		Downloads: []domain.Job{{
			ID: "retry-one-track", Type: "album", Status: domain.JobCompleted,
			ResourceKind: domain.ResourceAlbum, ResourceID: "alb-b2-3",
			Title: "Three Track Album", ArtistName: "Band", TotalItems: 1, CompletedItems: 1,
		}},
	})
	s.Job("retry-one-track").Items = []domain.JobItem{{
		ID: "i1", JobID: "retry-one-track", AdamID: "t1", Status: domain.ItemCompleted,
		OutputPath: "/music/Band/Three/01 One.m4a", Codec: "aac", Bitrate: 256,
	}}
	if local := s.LocalOverwrite(domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "alb-b2-3"}, ""); local.Loaded {
		t.Fatalf("[B2c] LocalOverwrite trusted 1-track retry job as Loaded=true: %+v", local)
	}
	a.Sync()
	tt.Frame()
	openRowMenuItem(t, tt, "Three Track Album", "Download again")
	run(func() bool {
		return a.asking != nil && a.asking.overwriteSig != nil && a.asking.overwriteSig.Peek().Loaded
	})
	tt.Frame()
	mu.Lock()
	gotB23 := albB23Calls
	mu.Unlock()
	if gotB23 == 0 {
		t.Fatalf("[B2c] modal skipped authoritative GET for 3-track album with 1-track retry cache")
	}
	for _, want := range []string{"Will overwrite 3 existing local files.", "01 One.m4a", "02 Two.m4a", "+1 more", "AAC 256"} {
		if !tt.HasText(want) {
			t.Fatalf("[B2c/R1] missing %q in %q", want, tt.Texts())
		}
	}
	if tt.HasText("ALAC") {
		t.Fatalf("[R1] pinned [aac] record falsely predicted ALAC under global [alac, aac]: %q", tt.Texts())
	}
}

func TestRedownloadOverwriteR2ConflictAndUncachedActivitySSE(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	now := time.Date(2026, 12, 26, 18, 0, 0, 0, time.UTC)

	var (
		mu            sync.Mutex
		resets        int
		uncachedGets  int
		uncachedTwo   bool
		uncachedGate  chan struct{}
		uncachedInHit = make(chan struct{}, 4)
	)

	c := testkit.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/albums/alb-conflict":
			// [B1-derived]: main=ALAC + secondary=EC3.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"pinned_storefront": "jp",
				"tracks": []map[string]any{{
					"song_id": "s1",
					"files": []map[string]any{
						{"slot": "main", "audio_state": domain.AudioDone, "path": "/music/Band/Dual/01-alac.m4a", "codec": "alac", "bit_depth": 24, "sample_rate": 96000},
						{"slot": "ec3", "audio_state": domain.AudioDone, "path": "/music/Band/Dual/01-atmos.m4a", "codec": "ec3"},
					},
				}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/albums/alb-aac-classic":
			// [R1]: main=ALAC + secondary=aac under global=[aac-classic, alac, aac], codec_alternative=false.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"pinned_storefront": "jp",
				"tracks": []map[string]any{{
					"song_id": "s1",
					"files": []map[string]any{
						{"slot": "main", "audio_state": domain.AudioDone, "path": "/music/Band/Classic/01-alac.m4a", "codec": "alac", "bit_depth": 24, "sample_rate": 96000},
						{"slot": "aac", "audio_state": domain.AudioDone, "path": "/music/Band/Classic/01-aac.m4a", "codec": "aac", "bitrate": 256},
					},
				}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/albums/alb-uncached":
			mu.Lock()
			uncachedGets++
			two := uncachedTwo
			gate := uncachedGate
			mu.Unlock()
			select {
			case uncachedInHit <- struct{}{}:
			default:
			}
			if gate != nil {
				select {
				case <-gate:
				case <-r.Context().Done():
					return
				}
			}
			files := []map[string]any{
				{"slot": "main", "audio_state": domain.AudioDone, "path": "/music/Band/Uncached/01-alac.m4a", "codec": "alac", "bit_depth": 24, "sample_rate": 96000},
			}
			if two {
				files = append(files, map[string]any{
					"slot": "aac", "audio_state": domain.AudioDone, "path": "/music/Band/Uncached/01-aac.m4a", "codec": "aac", "bitrate": 256,
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"pinned_storefront": "jp",
				"tracks":            []map[string]any{{"song_id": "s1", "files": files}},
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/reset"):
			mu.Lock()
			resets++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"job": domain.Job{ID: "j-reset", Type: "album", Status: domain.JobQueued, ResourceKind: domain.ResourceAlbum, ResourceID: "alb-uncached"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	a, run := threadApp(t, remoteSettings(), c, nil)
	s := a.Store
	a.Screen = ScreenQueue
	a.Settings.HideSidebar = true
	s.Conn.Phase = client.Live
	s.Loaded = true
	s.ApplySnapshot(client.DownloadList{})

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()

	// 1. [B1-derived]: main=ALAC + secondary=EC3, default quality choice is Dolby Atmos ([ec3, alac, aac]).
	// Modal must warn quality_present conflict, disable Confirm, and fire 0 Reset until user switches to Lossless.
	s.Config.Values = map[string]any{
		"download": map[string]any{
			"quality_priority":  []any{"ec3", "alac", "aac"},
			"codec_alternative": true,
		},
	}
	a.downloadAgain(client.SearchHit{
		Type: "album", ID: "alb-conflict", Name: "Conflict Album",
		URL:         "https://music.apple.com/jp/album/conflict/alb-conflict",
		AudioTraits: []string{"lossless", "atmos"},
	})
	run(func() bool {
		return a.asking != nil && a.asking.overwriteSig != nil && a.asking.overwriteSig.Peek().Loaded
	})
	tt.Frame()

	wantConflictText := locales.DownloadSheetQualityConflict(locales.QualityDolbyAtmos())
	if !tt.HasText(wantConflictText) {
		t.Fatalf("[B1-derived] missing conflict warning %q in %q", wantConflictText, tt.Texts())
	}
	_ = tt.Click(locales.ActionDownloadAgain())
	tt.Frame()
	mu.Lock()
	if resets != 0 {
		mu.Unlock()
		t.Fatalf("[B1-derived] Reset fired despite ErrQualityPresent conflict")
	}
	mu.Unlock()

	// Switching quality segment to Lossless clears conflict and previews 1 main file.
	if err := tt.Click(locales.QualityLossless()); err != nil {
		t.Fatalf("[B1-derived] click Lossless segment: %v in %q", err, tt.Texts())
	}
	tt.Frame()
	if tt.HasText(wantConflictText) || !tt.HasText("Will overwrite 1 existing local file.") {
		t.Fatalf("[B1-derived] switching to Lossless did not clear conflict: %q", tt.Texts())
	}
	if err := tt.Click(locales.ActionCancel()); err != nil {
		t.Fatalf("cancel conflict modal: %v", err)
	}
	tt.Frame()

	// 2. [R1]: main=ALAC + secondary=aac under global=[aac-classic, alac, aac], codec_alternative=false.
	// Must show 2 files and target AAC Classic (NOT ALAC).
	s.Config.Values = map[string]any{
		"download": map[string]any{
			"quality_priority":  []any{"aac-classic", "alac", "aac"},
			"codec_alternative": false,
		},
	}
	a.downloadAgain(client.SearchHit{
		Type: "album", ID: "alb-aac-classic", Name: "Classic Album",
		URL: "https://music.apple.com/jp/album/classic/alb-aac-classic",
	})
	run(func() bool {
		return a.asking != nil && a.asking.overwriteSig != nil && a.asking.overwriteSig.Peek().Loaded
	})
	tt.Frame()
	if !tt.HasText("Will overwrite 2 existing local files.") || !tt.HasText(locales.QualityAACClassic()+" · AAC 256") {
		t.Fatalf("[R1] expected 2 files + AAC Classic · AAC 256 target in %q", tt.Texts())
	}
	if err := tt.Click(locales.ActionCancel()); err != nil {
		t.Fatalf("cancel classic modal: %v", err)
	}
	tt.Frame()

	// 3. [B2]: Record is NOT cached in Queue; SSE resource_updated arrives with
	// IDENTICAL TracksDone=1 and ONLY a newer ActivityAt (secondary slot added).
	// Modal must immediately lock Confirm, trigger GET #2, block Reset while in
	// flight, and update to 2 files once GET #2 completes.
	uncachedRef := domain.ResourceRef{Kind: domain.ResourceAlbum, ID: "alb-uncached"}
	if s.Queue.Find(uncachedRef) != nil {
		t.Fatalf("precondition: alb-uncached must not be cached in Queue")
	}
	s.Config.Values = map[string]any{
		"download": map[string]any{
			"quality_priority":  []any{"alac", "aac"},
			"codec_alternative": true,
		},
	}
	// Seed initial mark (TracksDone=1, TracksWanted=1) WITHOUT putting it into s.Queue.
	s.ApplyMessage(domain.DownloadFeedMessage{
		Type:         "resource_updated",
		ResourceKind: domain.ResourceAlbum,
		ResourceID:   "alb-uncached",
		Resource: client.AlbumRecord{
			Album: domain.Album{
				ID: "alb-uncached", Name: "Uncached Album", ArtistName: "Band",
				Rollup: domain.Rollup{State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1},
			},
			ActivityAt: now,
		},
	})
	a.SyncStore()
	if s.Queue.Find(uncachedRef) != nil {
		t.Fatalf("precondition: Queue must still not cache alb-uncached")
	}

	a.downloadAgain(client.SearchHit{
		Type: "album", ID: "alb-uncached", Name: "Uncached Album",
		URL: "https://music.apple.com/jp/album/uncached/alb-uncached",
	})
	<-uncachedInHit
	run(func() bool {
		return a.asking != nil && a.asking.overwriteSig != nil && a.asking.overwriteSig.Peek().Loaded
	})
	tt.Frame()
	if !tt.HasText("Will overwrite 1 existing local file.") {
		t.Fatalf("[B2] initial GET did not show 1 file: %q", tt.Texts())
	}

	// Prepare blocked GET #2 returning 2 files (secondary aac slot added), then push
	// resource_updated with identical TracksDone=1 and newer ActivityAt.
	gate2 := make(chan struct{})
	mu.Lock()
	uncachedTwo = true
	uncachedGate = gate2
	mu.Unlock()
	s.ApplyMessage(domain.DownloadFeedMessage{
		Type:         "resource_updated",
		ResourceKind: domain.ResourceAlbum,
		ResourceID:   "alb-uncached",
		Resource: client.AlbumRecord{
			Album: domain.Album{
				ID: "alb-uncached", Name: "Uncached Album", ArtistName: "Band",
				Rollup: domain.Rollup{State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1},
			},
			ActivityAt: now.Add(30 * time.Second),
		},
	})
	a.SyncStore()
	tt.Frame()

	// GET #2 must fire immediately and lock Confirm while in flight.
	<-uncachedInHit
	tt.Frame()
	if a.asking.overwriteSig.Peek().Loaded {
		t.Fatalf("[B2] modal stayed Loaded=true after ActivityAt-only SSE on uncached record")
	}
	_ = tt.Click(locales.ActionDownloadAgain())
	tt.Frame()
	mu.Lock()
	gotGets := uncachedGets
	gotResets := resets
	mu.Unlock()
	if gotGets < 2 {
		t.Fatalf("[B2] expected GET #2 after uncached SSE update, got %d", gotGets)
	}
	if gotResets != 0 {
		t.Fatalf("[B2] Reset fired (%d) while GET #2 was still in flight", gotResets)
	}

	// Release GET #2 -> modal updates to 2 files and unlocks Confirm.
	close(gate2)
	run(func() bool {
		ov := a.asking.overwriteSig.Peek()
		return ov.Loaded && ov.Files == 2
	})
	tt.Frame()
	if !tt.HasText("Will overwrite 2 existing local files.") || !tt.HasText("01-aac.m4a") {
		t.Fatalf("[B2] modal did not update to 2 files after GET #2: %q", tt.Texts())
	}
	if err := tt.Click(locales.ActionDownloadAgain()); err != nil {
		t.Fatalf("[B2] confirm refreshed 2-file modal: %v", err)
	}
	run(func() bool {
		mu.Lock()
		defer mu.Unlock()
		return resets == 1
	})
}

func TestRedownloadOverwriteSlotConflictBlocksConfirmUntilResolved(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var (
		mu     sync.Mutex
		resets int
	)
	c := testkit.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/albums/alb-slot-conflict":
			// Single track: main=ALAC + secondary=AAC.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"pinned_storefront": "jp",
				"tracks": []map[string]any{{
					"song_id": "s1",
					"files": []map[string]any{
						{"slot": "main", "audio_state": domain.AudioDone, "path": "/music/Band/SC/01-alac.m4a", "codec": "alac", "bit_depth": 24, "sample_rate": 96000},
						{"slot": "aac", "audio_state": domain.AudioDone, "path": "/music/Band/SC/01-aac.m4a", "codec": "aac", "bitrate": 256},
					},
				}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/albums/alb-slot-partial":
			// Multi-track: track 1 has main=ALAC + secondary=AAC (conflicts), track 2 has main=ALAC only (downloadable).
			_ = json.NewEncoder(w).Encode(map[string]any{
				"pinned_storefront": "jp",
				"tracks": []map[string]any{
					{
						"song_id": "s1",
						"files": []map[string]any{
							{"slot": "main", "audio_state": domain.AudioDone, "path": "/music/Band/Part/01-alac.m4a", "codec": "alac"},
							{"slot": "aac", "audio_state": domain.AudioDone, "path": "/music/Band/Part/01-aac.m4a", "codec": "aac", "bitrate": 256},
						},
					},
					{
						"song_id": "s2",
						"files": []map[string]any{
							{"slot": "main", "audio_state": domain.AudioDone, "path": "/music/Band/Part/02-alac.m4a", "codec": "alac"},
						},
					},
				},
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/reset"):
			mu.Lock()
			resets++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"job": domain.Job{ID: "j-sc-reset", Type: "album", Status: domain.JobQueued, ResourceKind: domain.ResourceAlbum, ResourceID: "alb-slot-conflict"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	a, run := threadApp(t, remoteSettings(), c, nil)
	s := a.Store
	a.Screen = ScreenQueue
	a.Settings.HideSidebar = true
	s.Conn.Phase = client.Live
	s.Loaded = true
	s.ApplySnapshot(client.DownloadList{})

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()

	// 1. All-main SlotConflict: main=ALAC + secondary=AAC, global=[aac, alac], codec_alternative=false.
	// Modal must show conflict notice, omit misleading target codec arrow, disable Confirm, and fire 0 POST /reset.
	s.Config.Values = map[string]any{
		"download": map[string]any{
			"quality_priority":  []any{"aac", "alac"},
			"codec_alternative": false,
		},
	}
	hit := client.SearchHit{
		Type: "album", ID: "alb-slot-conflict", Name: "Slot Conflict Album",
		URL: "https://music.apple.com/jp/album/sc/alb-slot-conflict",
	}
	a.downloadAgain(hit)
	run(func() bool {
		return a.asking != nil && a.asking.overwriteSig != nil && a.asking.overwriteSig.Peek().Loaded
	})
	tt.Frame()

	wantConflict := locales.DownloadSheetQualityConflict("AAC 256")
	if !tt.HasText(wantConflict) {
		t.Fatalf("[R3] missing SlotConflict warning %q in %q", wantConflict, tt.Texts())
	}
	if tt.HasText("→") {
		t.Fatalf("[R3] SlotConflict modal leaked misleading target codec arrow: %q", tt.Texts())
	}
	_ = tt.Click(locales.ActionDownloadAgain())
	tt.Frame()
	mu.Lock()
	if resets != 0 {
		mu.Unlock()
		t.Fatalf("[R3] POST /reset fired despite blocking SlotConflict")
	}
	mu.Unlock()
	if err := tt.Click(locales.ActionCancel()); err != nil {
		t.Fatalf("cancel SlotConflict modal: %v", err)
	}
	tt.Frame()

	// 2. Enabling codec_alternative=true resolves SlotConflict (main falls through to ALAC) -> Confirm works!
	s.Config.Values = map[string]any{
		"download": map[string]any{
			"quality_priority":  []any{"aac", "alac"},
			"codec_alternative": true,
		},
	}
	a.downloadAgain(hit)
	run(func() bool {
		return a.asking != nil && a.asking.overwriteSig != nil && a.asking.overwriteSig.Peek().Loaded
	})
	tt.Frame()
	if tt.HasText(wantConflict) || !tt.HasText("Will overwrite 2 existing local files.") || !tt.HasText("→") {
		t.Fatalf("[R3] enabling codec_alternative=true did not clear SlotConflict: %q", tt.Texts())
	}
	if err := tt.Click(locales.ActionDownloadAgain()); err != nil {
		t.Fatalf("[R3] confirm after codec_alternative=true: %v", err)
	}
	run(func() bool {
		mu.Lock()
		defer mu.Unlock()
		return resets == 1
	})

	// 3. Switching priority to non-conflicting [alac, aac] with codec_alternative=false also unlocks Confirm!
	s.Config.Values = map[string]any{
		"download": map[string]any{
			"quality_priority":  []any{"alac", "aac"},
			"codec_alternative": false,
		},
	}
	a.downloadAgain(hit)
	run(func() bool {
		return a.asking != nil && a.asking.overwriteSig != nil && a.asking.overwriteSig.Peek().Loaded
	})
	tt.Frame()
	if tt.HasText(wantConflict) || !tt.HasText("Will overwrite 2 existing local files.") {
		t.Fatalf("[R3] non-conflicting [alac, aac] still blocked: %q", tt.Texts())
	}
	if err := tt.Click(locales.ActionDownloadAgain()); err != nil {
		t.Fatalf("[R3] confirm with non-conflicting [alac, aac]: %v", err)
	}
	run(func() bool {
		mu.Lock()
		defer mu.Unlock()
		return resets == 2
	})

	// 4. Multi-track album where track 1 hits implicit codec conflict (track 2 clean):
	// whole-album reset would abort atomically in db.ResetFiles with ErrQualityPresent,
	// so modal must block Confirm (0 POST /reset); single-track redownload of track 2
	// skips untouched track 1 and allows Confirm.
	s.Config.Values = map[string]any{
		"download": map[string]any{
			"quality_priority":  []any{"aac", "alac"},
			"codec_alternative": false,
		},
	}
	a.downloadAgain(client.SearchHit{
		Type: "album", ID: "alb-slot-partial", Name: "Partial Conflict Album",
		URL: "https://music.apple.com/jp/album/part/alb-slot-partial",
	})
	run(func() bool {
		return a.asking != nil && a.asking.overwriteSig != nil && a.asking.overwriteSig.Peek().Loaded
	})
	tt.Frame()
	if !tt.HasText(wantConflict) || tt.HasText("→") {
		t.Fatalf("[R3] multi-track implicit conflict must show atomic conflict warning without target arrow: %q", tt.Texts())
	}
	_ = tt.Click(locales.ActionDownloadAgain())
	tt.Frame()
	mu.Lock()
	if resets != 2 {
		mu.Unlock()
		t.Fatalf("[R3] whole-album implicit conflict fired POST /reset (resets=%d, want 2)", resets)
	}
	mu.Unlock()
	if err := tt.Click(locales.ActionCancel()); err != nil {
		t.Fatalf("cancel multi-track conflict modal: %v", err)
	}
	tt.Frame()

	// Single-track redownload targeting clean track s2 succeeds.
	a.downloadAgain(client.SearchHit{
		Type: "song", ID: "s2", Name: "Track 2",
		URL:      "https://music.apple.com/jp/album/part/alb-slot-partial?i=s2",
		Resource: &domain.ResourceMark{Kind: domain.ResourceAlbum, ID: "alb-slot-partial", State: domain.RecordComplete, TracksDone: 2, TracksWanted: 2, WantedAll: true},
	})
	run(func() bool {
		return a.asking != nil && a.asking.overwriteSig != nil && a.asking.overwriteSig.Peek().Loaded
	})
	tt.Frame()
	if tt.HasText(wantConflict) || !tt.HasText("Will overwrite 1 existing local file.") {
		t.Fatalf("[R3] single-track clean s2 preview = %q", tt.Texts())
	}
	if err := tt.Click(locales.ActionDownloadAgain()); err != nil {
		t.Fatalf("[R3] single-track clean s2 confirm: %v", err)
	}
	run(func() bool {
		mu.Lock()
		defer mu.Unlock()
		return resets == 3
	})
}

func TestOverwriteCheckFollowsContentHeight(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// Use the non-animated layout as the target. The trajectory should not
	// depend on the easing curve, on a particular frame or on a guessed height.
	measure := func(motion bool) []float32 {
		a, _ := newTestApp(remoteSettings())
		a.PageMotion = motion
		info := ui.NewSignalFunc(store.OverwriteInfo{}, store.OverwriteInfoEqual)
		a.asking = &downloadAsk{open: true, hit: client.SearchHit{Type: "album", ID: "1", Name: "Album"},
			again: store.MarkDone, overwriteSig: info}
		a.Sync()
		tt := ui.NewTester(a.View, 1280, 800)
		defer tt.Close()
		tt.SetScale(2)
		sample := func() float32 {
			t.Helper()
			tt.Frame()
			cancel, ok := tt.Find(locales.ActionCancel())
			confirm, found := tt.Find(locales.ActionDownloadAgain())
			if !ok || !found || cancel.Y != confirm.Y {
				t.Fatalf("misaligned actions: %+v, %+v", cancel, confirm)
			}
			return cancel.Y
		}
		tt.Advance(time.Second)
		ys := []float32{sample()}
		for _, state := range []store.OverwriteInfo{
			{Loaded: true, Files: 9, Samples: []string{"01.m4a", "02.m4a"}, Codecs: []string{"alac"}},
			{}, {Err: "offline"}, {}, {Loaded: true, Files: 1, Samples: []string{"01.m4a"}, Codecs: []string{"alac"}},
		} {
			info.Set(state)
			// Observe a full second per change, including the settled tail.
			for elapsed := time.Duration(0); elapsed < time.Second; elapsed += 16 * time.Millisecond {
				ys = append(ys, sample())
			}
		}
		return ys
	}
	want, got := measure(false), measure(true)
	if got[0] != want[0] || want[1] <= want[0] {
		t.Fatalf("loading must start compact: got %v, natural %v, expanded %v", got[0], want[0], want[1])
	}
	var travel float32
	for i := 1; i < len(got); i++ {
		if want[i] != want[i-1] {
			if abs32(got[i-1]-want[i-1]) > 0.01 {
				t.Fatalf("did not settle before next change: got %v, want %v", got[i-1], want[i-1])
			}
			travel = abs32(want[i] - want[i-1])
		}
		// Bound every step, including the first. A tiny following step must
		// never excuse a jump that covered most of the distance at once.
		if abs32(got[i]-got[i-1]) > travel/3+0.25 ||
			got[i] < min(got[i-1], want[i])-0.01 || got[i] > max(got[i-1], want[i])+0.01 {
			t.Fatalf("abrupt or reversed step %v -> %v toward %v", got[i-1], got[i], want[i])
		}
	}
	if abs32(got[len(got)-1]-want[len(want)-1]) > 0.01 {
		t.Fatal("sheet never settled at the measured height")
	}
}
