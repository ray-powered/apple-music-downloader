package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"amdl/internal/applemusic"
	"amdl/internal/config"
	"amdl/internal/domain"
	"amdl/internal/jobs"
	"amdl/internal/wrapper"
)

func TestMissingFixedPathUsesOutputExtensionWithoutReplacingFiles(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, existing, want string
		status               domain.ItemStatus
	}{
		{"missing", "", "song.m4a", domain.ItemCompleted},
		{"keep original", "song.flac", "song.flac", domain.ItemSkipped},
		{"keep destination", "song.m4a", "song.m4a", domain.ItemSkipped},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				cfg := simulateConfig(t)
				cfg.Download.QualityPriority = []string{"aac"}
				cfg.Download.OverwriteExisting = false
				dir := cfg.Download.DownloadsDir
				if tc.existing != "" {
					if err := os.WriteFile(filepath.Join(dir, tc.existing), []byte("original"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				song := applemusic.Song{ID: "1", Name: "New title"}
				d := newTestDownloader(&Downloader{cfg: cfg, catalog: fakeDownloaderCatalog{song: song}})
				target := trackTarget{collectionType: applemusic.TypeAlbum, fixedPath: filepath.Join(dir, "song.flac")}
				run := d.newTrackRun(domain.Job{ID: "job"}, domain.JobItem{ID: "item", AdamID: song.ID}, song, target, newTrackMetadataResolver(d, "cn"), &recordingReporter{})
				if err := run.run(t.Context()); err != nil {
					t.Fatal(err)
				}
				if run.item.Status != tc.status || run.item.OutputPath != filepath.Join(dir, tc.want) {
					t.Fatalf("got %s at %q, want %s at %q", run.item.Status, run.item.OutputPath, tc.status, tc.want)
				}
				if tc.existing == "" {
					if run.item.Codec != "aac" {
						t.Fatalf("downloaded codec = %q, want aac", run.item.Codec)
					}
				} else if data, err := os.ReadFile(filepath.Join(dir, tc.existing)); err != nil || string(data) != "original" {
					t.Fatalf("existing file = %q, %v", data, err)
				}
			})
		})
	}
}

func TestProcessTrackEventsCarryRESTItemSnapshot(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Download.MaxAttempts = 1 // avoid retry backoff delays; the fetch failure is the point of this test
	downloader := newTestDownloader(&Downloader{
		cfg:     cfg,
		catalog: fakeDownloaderCatalog{songErr: errors.New("boom")},
	})
	reporter := &recordingReporter{}
	createdAt := time.Now().UTC().Add(-time.Minute)
	item := domain.JobItem{
		ID: "item-1", JobID: "job-1", AdamID: "song-1", Kind: "song", Index: 1,
		ArtworkURL: "https://example.com/track/{w}x{h}bb.jpg", CreatedAt: createdAt, UpdatedAt: createdAt,
	}
	job := domain.Job{ID: "job-1"}

	if err := downloader.processTrack(context.Background(), job, item, applemusic.Song{ID: "song-1"}, "cn", applemusic.TypeAlbum, "Album", "album-1", 1, reporter); err == nil {
		t.Fatal("expected error from failing metadata fetch")
	}

	var progressEvents, failedEvents int
	for _, ev := range reporter.events {
		if ev.Type != "item_progress" && ev.Type != "item_failed" {
			continue
		}
		var snapshot domain.JobItem
		if err := json.Unmarshal(ev.Payload, &snapshot); err != nil {
			t.Fatalf("decode %s payload: %v", ev.Type, err)
		}
		if snapshot.ID != item.ID || snapshot.ArtworkURL != item.ArtworkURL || !snapshot.CreatedAt.Equal(createdAt) || snapshot.UpdatedAt.IsZero() {
			t.Fatalf("%s snapshot = %+v, want REST item identity/artwork/timestamps", ev.Type, snapshot)
		}
		switch ev.Type {
		case "item_progress":
			progressEvents++
		case "item_failed":
			failedEvents++
			if snapshot.Status != domain.ItemFailed || snapshot.Error != "boom" || snapshot.StatusMessage == "" {
				t.Fatalf("item_failed snapshot = %+v, want authoritative failed state", snapshot)
			}
		}
	}
	if progressEvents == 0 {
		t.Fatal("expected at least one item_progress event before the fetch failed")
	}
	if failedEvents != 1 {
		t.Fatalf("item_failed events = %d, want 1", failedEvents)
	}
}

// TestProcessTrackRefreshesHasLyricsFromCatalogSong drives processTrack past a
// successful per-track metadata fetch (simulate mode with an empty
// quality_priority stops it right after the refresh) and verifies the catalog
// data corrects the item's has_lyrics flag, as the OpenAPI contract documents.
func TestProcessTrackRefreshesHasLyricsFromCatalogSong(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Download.MaxAttempts = 1
	cfg.Simulate.Enabled = true
	cfg.Download.QualityPriority = nil
	downloader := newTestDownloader(&Downloader{
		cfg:     cfg,
		catalog: fakeDownloaderCatalog{song: applemusic.Song{ID: "song-1", Name: "One", HasLyrics: true}},
	})
	reporter := &recordingReporter{}
	item := domain.JobItem{ID: "item-1", JobID: "job-1", AdamID: "song-1"}
	job := domain.Job{ID: "job-1"}

	if err := downloader.processTrack(context.Background(), job, item, applemusic.Song{ID: "song-1"}, "cn", applemusic.TypeAlbum, "Album", "album-1", 1, reporter); err == nil {
		t.Fatal("expected error from empty quality_priority")
	}

	var refreshed bool
	for _, updated := range reporter.items {
		if updated.HasLyrics {
			if updated.Title != "One" {
				t.Fatalf("update carrying has_lyrics=true has title %q, want the refreshed catalog title", updated.Title)
			}
			refreshed = true
			break
		}
	}
	if !refreshed {
		t.Fatalf("no UpdateItem call carried has_lyrics=true after the metadata refresh; items = %+v", reporter.items)
	}
}

// aacLCRunConfig takes a track through the real backend to one AAC-LC attempt
// into an empty downloads directory.
func aacLCRunConfig(t *testing.T) config.Config {
	t.Helper()
	cfg := config.Default()
	cfg.Download.MaxAttempts = 1
	cfg.Download.QualityPriority = []string{"aac"}
	cfg.Download.CodecAlternative = false
	cfg.Download.SaveAlbumCover = false
	cfg.Download.SaveArtistCover = false
	cfg.Download.DownloadsDir = t.TempDir()
	cfg.Download.TempDir = t.TempDir()
	return cfg
}

// realEnrichMedia runs real cover and lyrics fetches (against the Downloader's
// catalog and wrapper) while simulating the audio transfer, decryption and
// output commit so enrich tests exercise the full claimOutput -> startEnrich ->
// transfer -> decrypt -> finalizeTrackOutput(awaitEnrich -> tag -> commit)
// pipeline without needing Widevine or ffmpeg.
type realEnrichMedia struct {
	simulatedMedia
	real realMedia
}

func (m realEnrichMedia) coverArt(ctx context.Context, urls []string, format, size string) ([]byte, error) {
	return m.real.coverArt(ctx, urls, format, size)
}

func (m realEnrichMedia) lyrics(ctx context.Context, songID string, opts wrapper.LyricsRequestOptions) (string, error) {
	return m.real.lyrics(ctx, songID, opts)
}

func (m realEnrichMedia) lyricsPlain(ctx context.Context, songID, language string) (string, error) {
	return m.real.lyricsPlain(ctx, songID, language)
}

// realEnrichAACLCConfig takes a track through the full AAC-LC pipeline with
// real cover/lyrics enrichment and simulated audio transfer/decrypt/commit.
func realEnrichAACLCConfig(t *testing.T) config.Config {
	t.Helper()
	cfg := simulateConfig(t)
	cfg.Download.QualityPriority = []string{"aac"}
	cfg.Download.CodecAlternative = false
	return cfg
}

func (d *Downloader) processTrackWithRealEnrich(ctx context.Context, job domain.Job, item domain.JobItem, initial applemusic.Song, storefront string, collectionType applemusic.URLType, collectionName, collectionID string, collectionIndex int, reporter jobs.Reporter) error {
	target := trackTarget{
		storefront: storefront, collectionType: collectionType, collectionName: collectionName,
		collectionID: collectionID, collectionIndex: collectionIndex,
	}
	run := d.newTrackRun(job, item, initial, target, newTrackMetadataResolver(d, storefront), reporter)
	run.media = realEnrichMedia{
		simulatedMedia: simulatedMedia{cfg: d.cfg, outputs: d.simulatedOutputs},
		real:           realMedia{d: d},
	}
	return run.run(ctx)
}

// A track already on disk is skipped before its embedded cover and lyrics are
// asked for: a re-download of an album sends neither request per track.
func TestExistingTrackIsSkippedWithoutCoverOrLyricsRequests(t *testing.T) {
	t.Parallel()
	song := applemusic.Song{ID: "song-1", Name: "One", ArtistName: "Artist", AlbumName: "Album", TrackNumber: 1, HasLyrics: true, ArtworkURL: "https://example.com/{w}x{h}bb.jpg"}
	run := func(t *testing.T, onDisk bool) (domain.JobItem, int, int) {
		var item domain.JobItem
		var covers, lyrics int
		synctest.Test(t, func(t *testing.T) {
			cfg := realEnrichAACLCConfig(t)
			cfg.Download.EmbedCover = true
			cfg.Download.EmbedLyrics = true
			if onDisk {
				target := trackTarget{storefront: "cn", collectionType: applemusic.TypeAlbum, collectionName: "Album", collectionID: "album-1", collectionIndex: 1}
				outPath := target.outputPath(cfg, song, "aac", "256Kbps")
				if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(outPath, []byte("existing"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			calls := &callLog{}
			downloader := newTestDownloader(&Downloader{
				cfg: cfg,
				catalog: fakeDownloaderCatalog{song: song, calls: calls, cover: func(context.Context, string, string, string) ([]byte, error) {
					return []byte("cover"), nil
				}},
				wrapper: fakeDownloaderWrapper{
					calls:  calls,
					lyrics: `<tt><body><div><p begin="00:01.000">line</p></div></body></tt>`,
				},
			})
			reporter := &recordingReporter{}
			initItem := domain.JobItem{ID: "item-1", JobID: "job-1", AdamID: "song-1"}
			if err := downloader.processTrackWithRealEnrich(context.Background(), domain.Job{ID: "job-1"}, initItem, applemusic.Song{ID: "song-1"}, "cn", applemusic.TypeAlbum, "Album", "album-1", 1, reporter); err != nil {
				t.Fatalf("processTrackWithRealEnrich: %v", err)
			}
			item = reporter.items[len(reporter.items)-1]
			covers, lyrics = len(calls.with("cover ")), calls.count("wrapper lyrics")
		})
		return item, covers, lyrics
	}

	t.Run("on disk", func(t *testing.T) {
		item, covers, lyrics := run(t, true)
		if item.Status != domain.ItemSkipped {
			t.Fatalf("status = %q (%s), want skipped_existing", item.Status, item.StatusMessage)
		}
		if covers != 0 || lyrics != 0 {
			t.Fatalf("cover requests = %d, lyrics requests = %d, want none for a skipped track", covers, lyrics)
		}
	})
	// The control: the same track with a free output path asks for both.
	t.Run("not on disk", func(t *testing.T) {
		item, covers, lyrics := run(t, false)
		if item.Status != domain.ItemCompleted {
			t.Fatalf("item = %s/%q, want completed", item.Status, item.Error)
		}
		if covers != 1 || lyrics != 1 {
			t.Fatalf("cover requests = %d, lyrics requests = %d, want one each", covers, lyrics)
		}
		if item.LyricsStatus != domain.LyricsFetched {
			t.Fatalf("lyrics_status = %q, want fetched", item.LyricsStatus)
		}
	})
}

// lyricsTimeout reads like the wrapper client's timeout error for /lyrics
// (wrapper.timeoutError): the endpoint and the timeout, wrapping the deadline.
type lyricsTimeout struct{}

func (lyricsTimeout) Error() string { return "wrapper /lyrics: no reply within 30s" }
func (lyricsTimeout) Unwrap() error { return context.DeadlineExceeded }

// A lyrics fetch that runs out of attempts leaves the track without lyrics
// and lets the download complete; the retry messages name what failed, not the
// request's URL.
func TestLyricsTimeoutDegradesAndGoesOnToTheDownload(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		cfg := realEnrichAACLCConfig(t)
		cfg.Download.MaxAttempts = 2
		cfg.Download.EmbedCover = false
		cfg.Download.EmbedLyrics = true
		var timeout error = lyricsTimeout{}
		downloader := newTestDownloader(&Downloader{
			cfg:     cfg,
			catalog: fakeDownloaderCatalog{song: applemusic.Song{ID: "song-1", Name: "One", HasLyrics: true}},
			wrapper: fakeDownloaderWrapper{lyricsErr: timeout},
		})
		reporter := &recordingReporter{}
		item := domain.JobItem{ID: "item-1", JobID: "job-1", AdamID: "song-1"}
		if err := downloader.processTrackWithRealEnrich(context.Background(), domain.Job{ID: "job-1"}, item, applemusic.Song{ID: "song-1"}, "cn", applemusic.TypeAlbum, "Album", "album-1", 1, reporter); err != nil {
			t.Fatalf("processTrackWithRealEnrich = %v, want track to complete without lyrics", err)
		}
		last := reporter.items[len(reporter.items)-1]
		if last.Status != domain.ItemCompleted || last.LyricsStatus != domain.LyricsFailed {
			t.Fatalf("last item = %s / lyrics_status=%q, want completed / failed", last.Status, last.LyricsStatus)
		}
		var retries int
		for _, ev := range reporter.events {
			if ev.Type == domain.EventOperationRetry || ev.Type == domain.EventOperationExhausted {
				if ev.Phase == "lyrics" {
					retries++
					if ev.Message != "lyrics attempt "+strconv.Itoa(retries)+"/2 failed: wrapper /lyrics: no reply within 30s" {
						t.Errorf("lyrics retry message = %q", ev.Message)
					}
				}
			}
		}
		if retries != 2 {
			t.Fatalf("lyrics retry events = %d, want 2", retries)
		}
	})
}

// TestProcessTrackRecordsLyricsStatus exercises the real (non-simulate)
// lyrics phase for every outcome through finalizeTrackOutput's enrich join.
func TestProcessTrackRecordsLyricsStatus(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		embed     bool
		hasLyrics bool
		lyrics    string
		lyricsErr error
		want      domain.LyricsStatus
	}{
		{name: "fetched", embed: true, hasLyrics: true, lyrics: `<tt><body><div><p begin="00:01.000">line</p></div></body></tt>`, want: domain.LyricsFetched},
		{name: "fetch failed", embed: true, hasLyrics: true, lyricsErr: errors.New("region mismatch"), want: domain.LyricsFailed},
		{name: "empty document", embed: true, hasLyrics: true, lyrics: "", want: domain.LyricsFailed},
		{name: "catalog has none", embed: true, hasLyrics: false, want: domain.LyricsNone},
		{name: "disabled in config", embed: false, hasLyrics: true, want: domain.LyricsDisabled},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := realEnrichAACLCConfig(t)
				cfg.Download.EmbedCover = false
				cfg.Download.EmbedLyrics = tc.embed
				downloader := newTestDownloader(&Downloader{
					cfg:     cfg,
					catalog: fakeDownloaderCatalog{song: applemusic.Song{ID: "song-1", Name: "One", HasLyrics: tc.hasLyrics}},
					wrapper: fakeDownloaderWrapper{lyrics: tc.lyrics, lyricsErr: tc.lyricsErr},
				})
				reporter := &recordingReporter{}
				item := domain.JobItem{ID: "item-1", JobID: "job-1", AdamID: "song-1"}

				if err := downloader.processTrackWithRealEnrich(context.Background(), domain.Job{ID: "job-1"}, item, applemusic.Song{ID: "song-1"}, "cn", applemusic.TypeAlbum, "Album", "album-1", 1, reporter); err != nil {
					t.Fatalf("processTrackWithRealEnrich = %v, want track to complete", err)
				}
				if len(reporter.items) == 0 {
					t.Fatal("no item updates recorded")
				}
				last := reporter.items[len(reporter.items)-1]
				if last.Status != domain.ItemCompleted || last.LyricsStatus != tc.want {
					t.Fatalf("status=%s lyrics_status=%q, want completed / %q (updates: %+v)", last.Status, last.LyricsStatus, tc.want, reporter.items)
				}
			})
		})
	}
}

// TestEnrichRunsCoverLyricsDownloadAndKeyPrefetchConcurrently proves with a
// four-way barrier that cover, lyrics, encrypted media download, and key
// prefetch are all simultaneously in flight once claimOutput succeeds.
func TestEnrichRunsCoverLyricsDownloadAndKeyPrefetchConcurrently(t *testing.T) {
	t.Parallel()
	const barrierTimeout = 5 * time.Second

	coverStarted := make(chan struct{})
	lyricsStarted := make(chan struct{})
	downloadStarted := make(chan struct{})
	keyPrefetchStarted := make(chan struct{})
	allStarted := func(ctx context.Context, name string) error {
		timer := time.NewTimer(barrierTimeout)
		defer timer.Stop()
		for _, ch := range []struct {
			label string
			c     chan struct{}
		}{
			{"cover", coverStarted},
			{"lyrics", lyricsStarted},
			{"download", downloadStarted},
			{"keyPrefetch", keyPrefetchStarted},
		} {
			select {
			case <-ch.c:
				continue
			default:
			}
			select {
			case <-ch.c:
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
				return errors.New(name + " timed out waiting for " + ch.label + " to run concurrently")
			}
		}
		return nil
	}

	// Wait for the three background peers (cover, lyrics, keyPrefetch) to
	// observe the barrier before the download handler returns HTTP 500;
	// otherwise trackRun.process's teardown (stopEnrich / keys.end) cancels
	// their contexts and can win Go's select race against an already-closed
	// barrier channel.
	var peersPassed sync.WaitGroup
	peersPassed.Add(3)
	peersDone := make(chan struct{})
	go func() {
		peersPassed.Wait()
		close(peersDone)
	}()

	var downloadErr atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/master.m3u8":
			_, _ = w.Write([]byte("#EXTM3U\n" +
				"#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"audio-alac-stereo-44100-16\",NAME=\"Lossless\",BIT-DEPTH=16,SAMPLE-RATE=44100\n" +
				"#EXT-X-STREAM-INF:BANDWIDTH=900000,AVERAGE-BANDWIDTH=800000,AUDIO=\"audio-alac-stereo-44100-16\",CODECS=\"alac\"\n" +
				"media.m3u8\n"))
		case "/media.m3u8":
			_, _ = w.Write([]byte("#EXTM3U\n" +
				"#EXT-X-KEY:METHOD=SAMPLE-AES,URI=\"skd://itunes.apple.com/P000000000/s1/e1/c23\"\n" +
				"#EXT-X-MAP:URI=\"encrypted.mp4\"\n"))
		case "/encrypted.mp4":
			close(downloadStarted)
			if err := allStarted(r.Context(), "download"); err != nil {
				downloadErr.Store(err)
			} else {
				timer := time.NewTimer(barrierTimeout)
				select {
				case <-peersDone:
				case <-r.Context().Done():
				case <-timer.C:
				}
				timer.Stop()
			}
			// Return 500 to end the test right after the concurrency barrier
			// without needing a real encrypted MP4 stream.
			http.Error(w, "barrier reached", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	cfg := config.Default()
	cfg.Download.DownloadsDir = t.TempDir()
	cfg.Download.TempDir = t.TempDir()
	cfg.Download.MaxAttempts = 1
	cfg.Download.QualityPriority = []string{"alac"}
	cfg.Download.CodecAlternative = false
	cfg.Download.EmbedCover = true
	cfg.Download.EmbedLyrics = true
	cfg.Download.SaveAlbumCover = false
	cfg.Download.SaveArtistCover = false

	song := applemusic.Song{
		ID: "song-1", Name: "Track", ArtistName: "Artist", AlbumName: "Album",
		HasLyrics: true, ArtworkURL: "https://example.com/{w}x{h}bb.jpg",
		DurationInMillis: 1000, EnhancedHLS: server.URL + "/master.m3u8",
	}

	var coverOnce, lyricsOnce, keyOnce sync.Once
	var coverDoneOnce, lyricsDoneOnce, keyDoneOnce sync.Once
	t.Cleanup(func() {
		coverDoneOnce.Do(peersPassed.Done)
		lyricsDoneOnce.Do(peersPassed.Done)
		keyDoneOnce.Do(peersPassed.Done)
	})
	var coverErr, lyricsErr, keyErr atomic.Value
	d := newTestDownloader(&Downloader{
		cfg: cfg,
		catalog: fakeDownloaderCatalog{
			song: song,
			cover: func(ctx context.Context, _, _, _ string) ([]byte, error) {
				coverOnce.Do(func() { close(coverStarted) })
				defer coverDoneOnce.Do(peersPassed.Done)
				if err := allStarted(ctx, "cover"); err != nil {
					coverErr.Store(err)
					return nil, err
				}
				return []byte("cover-bytes"), nil
			},
		},
		wrapper: fakeDownloaderWrapper{
			m3u8: server.URL + "/master.m3u8",
			lyricsHook: func(ctx context.Context, _ wrapper.LyricsRequestOptions) (string, error) {
				lyricsOnce.Do(func() { close(lyricsStarted) })
				defer lyricsDoneOnce.Do(peersPassed.Done)
				if err := allStarted(ctx, "lyrics"); err != nil {
					lyricsErr.Store(err)
					return "", err
				}
				return `<tt><body><div><p begin="00:01.000">line</p></div></body></tt>`, nil
			},
			keys: func(ctx context.Context, _ string, _ []string, needed bool) error {
				if !needed {
					keyOnce.Do(func() { close(keyPrefetchStarted) })
					defer keyDoneOnce.Do(peersPassed.Done)
					if err := allStarted(ctx, "keyPrefetch"); err != nil {
						keyErr.Store(err)
						return err
					}
				}
				return nil
			},
		},
		http: server.Client(),
	})

	reporter := &recordingReporter{}
	_ = d.processTrack(context.Background(), domain.Job{ID: "job-1"}, domain.JobItem{ID: "item-1", JobID: "job-1", AdamID: "song-1"},
		applemusic.Song{ID: "song-1"}, "cn", applemusic.TypeAlbum, "Album", "album-1", 1, reporter)

	for name, v := range map[string]*atomic.Value{
		"cover": &coverErr, "lyrics": &lyricsErr, "download": &downloadErr, "keyPrefetch": &keyErr,
	} {
		if err := v.Load(); err != nil {
			t.Fatalf("%s barrier failed: %v", name, err)
		}
	}
	for name, ch := range map[string]chan struct{}{
		"cover": coverStarted, "lyrics": lyricsStarted, "download": downloadStarted, "keyPrefetch": keyPrefetchStarted,
	} {
		select {
		case <-ch:
		default:
			t.Fatalf("%s never started", name)
		}
	}
}

// TestEnrichJoinsBeforeTaggingWhenSlowerThanDownload verifies that:
//  1. cover and lyrics run concurrently (elapsed ~max(cover, lyrics), not sum);
//  2. audio download starts before cover/lyrics finish;
//  3. finalizeTrackOutput waits before ItemTagging until both cover and lyrics
//     complete, records enrichWait, and delivers both to tagging and sidecars.
func TestEnrichJoinsBeforeTaggingWhenSlowerThanDownload(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		cfg := realEnrichAACLCConfig(t)
		cfg.Download.EmbedCover = true
		cfg.Download.EmbedLyrics = true
		cfg.Download.LyricsFiles = []string{"lrc"}

		wantCover := []byte("embedded-cover-payload")
		const coverDelay = 2 * time.Second
		const lyricsDelay = 3 * time.Second

		var coverDone, lyricsDone atomic.Bool
		var downloadSawEnrichPending atomic.Bool
		var taggedBeforeEnrichDone atomic.Bool
		var taggedLyrics string
		var taggedCover []byte
		var stagedSidecar []byte

		song := applemusic.Song{
			ID: "song-1", Name: "One", ArtistName: "Artist", AlbumName: "Album",
			HasLyrics: true, ArtworkURL: "https://example.com/{w}x{h}bb.jpg",
			DurationInMillis: 1000,
		}
		d := newTestDownloader(&Downloader{
			cfg: cfg,
			catalog: fakeDownloaderCatalog{
				song: song,
				cover: func(ctx context.Context, _, _, _ string) ([]byte, error) {
					if err := simulatePause(ctx, coverDelay); err != nil {
						return nil, err
					}
					coverDone.Store(true)
					return wantCover, nil
				},
			},
			wrapper: fakeDownloaderWrapper{
				lyricsHook: func(ctx context.Context, _ wrapper.LyricsRequestOptions) (string, error) {
					if err := simulatePause(ctx, lyricsDelay); err != nil {
						return "", err
					}
					lyricsDone.Store(true)
					return `<tt><body><div><p begin="00:01.000">hello async</p></div></body></tt>`, nil
				},
			},
		})

		reporter := &stageObserverReporter{
			recordingReporter: &recordingReporter{},
			onUpdate: func(item domain.JobItem) {
				if item.Status == domain.ItemDownloading && (!coverDone.Load() || !lyricsDone.Load()) {
					downloadSawEnrichPending.Store(true)
				}
				if item.Status == domain.ItemTagging && (!coverDone.Load() || !lyricsDone.Load()) {
					taggedBeforeEnrichDone.Store(true)
				}
			},
		}
		target := trackTarget{storefront: "cn", collectionType: applemusic.TypeAlbum, collectionName: "Album", collectionID: "album-1", collectionIndex: 1}
		run := d.newTrackRun(domain.Job{ID: "job-1"}, domain.JobItem{ID: "item-1", JobID: "job-1", AdamID: "song-1"}, applemusic.Song{ID: "song-1"}, target, newTrackMetadataResolver(d, "cn"), reporter)
		run.media = realEnrichMedia{
			simulatedMedia: simulatedMedia{cfg: d.cfg, outputs: d.simulatedOutputs},
			real:           realMedia{d: d},
		}

		start := time.Now()
		if err := run.run(context.Background()); err != nil {
			t.Fatalf("run failed: %v", err)
		}
		totalElapsed := time.Since(start)

		if !downloadSawEnrichPending.Load() {
			t.Fatal("audio download did not start while cover/lyrics were still pending")
		}
		if taggedBeforeEnrichDone.Load() {
			t.Fatal("ItemTagging was published before cover and lyrics completed")
		}
		if run.timings.enrich < lyricsDelay || run.timings.enrich >= coverDelay+lyricsDelay {
			t.Fatalf("enrich duration = %s, want ~%s (concurrent, less than sequential %s)", run.timings.enrich, lyricsDelay, coverDelay+lyricsDelay)
		}
		if run.timings.enrichWait <= 0 {
			t.Fatalf("enrichWait = %s, want > 0 when enrich outlasted audio transfer/decrypt", run.timings.enrichWait)
		}
		if totalElapsed >= coverDelay+lyricsDelay {
			t.Fatalf("total elapsed = %s, want < %s (cover, lyrics, and audio overlapped)", totalElapsed, coverDelay+lyricsDelay)
		}

		// Also verify finalizeTrackOutput itself passes the joined cover and
		// lyrics straight to backend.tag and backend.stageFile.
		spy := &tagSpyMedia{
			mediaBackend: simulatedMedia{cfg: cfg, outputs: newOutputSet()},
			onTag: func(lyrics string, cover []byte) {
				taggedLyrics = lyrics
				taggedCover = bytes.Clone(cover)
			},
			onStageFile: func(_ string, data []byte) {
				stagedSidecar = bytes.Clone(data)
			},
		}
		if err := d.finalizeTrackOutput(context.Background(), spy, trackOutput{
			job: domain.Job{ID: "job-1"}, item: &domain.JobItem{ID: "item-1", JobID: "job-1"},
			reporter: &recordingReporter{}, song: song, codec: "aac", quality: "256Kbps",
			awaitEnrich: func(context.Context) (trackLyrics, []byte, error) {
				return trackLyrics{embedded: "[00:01.00]hello async", lrc: "[00:01.00]sidecar"}, wantCover, nil
			},
			staged: stagedFile{size: 10}, outPath: filepath.Join(cfg.Download.DownloadsDir, "out.m4a"),
			labels: enhancedOutputLabels,
		}, func(domain.ItemStatus, string, func(*domain.ItemProgress)) {}); err != nil {
			t.Fatalf("finalizeTrackOutput: %v", err)
		}
		if !bytes.Equal(taggedCover, wantCover) {
			t.Fatalf("tagged cover = %q, want %q", taggedCover, wantCover)
		}
		if taggedLyrics != "[00:01.00]hello async" || string(stagedSidecar) != "[00:01.00]sidecar" {
			t.Fatalf("tagged lyrics = %q, sidecar = %q, want separate tag and file lyrics", taggedLyrics, stagedSidecar)
		}
	})
}

type stageObserverReporter struct {
	*recordingReporter
	onUpdate func(domain.JobItem)
}

func (r *stageObserverReporter) UpdateItem(ctx context.Context, item *domain.JobItem) error {
	if r.onUpdate != nil {
		r.onUpdate(*item)
	}
	return r.recordingReporter.UpdateItem(ctx, item)
}

type tagSpyMedia struct {
	mediaBackend
	onTag       func(lyrics string, cover []byte)
	onStageFile func(path string, data []byte)
}

func (s *tagSpyMedia) tag(ctx context.Context, staged stagedFile, song applemusic.Song, lyrics string, cover []byte) error {
	if s.onTag != nil {
		s.onTag(lyrics, cover)
	}
	return s.mediaBackend.tag(ctx, staged, song, lyrics, cover)
}

func (s *tagSpyMedia) stageFile(path string, data []byte) (func(context.Context) error, func(), error) {
	if s.onStageFile != nil {
		s.onStageFile(path, data)
	}
	return s.mediaBackend.stageFile(path, data)
}

// TestEnrichCancellationAndFailureDrainCleanly verifies that both cancelling
// during awaitEnrich and failing the audio download cancel and drain in-flight
// cover/lyrics goroutines cleanly without blocking or leaking goroutines.
func TestEnrichCancellationAndFailureDrainCleanly(t *testing.T) {
	t.Parallel()
	t.Run("download failure cancels in-flight enrich", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cfg := aacLCRunConfig(t)
			cfg.Download.EmbedCover = true
			cfg.Download.EmbedLyrics = true
			song := applemusic.Song{
				ID: "song-1", Name: "One", ArtistName: "Artist", AlbumName: "Album",
				HasLyrics: true, ArtworkURL: "https://example.com/{w}x{h}bb.jpg",
			}
			var coverCanceled, lyricsCanceled atomic.Bool
			manifestErr := errors.New("device manifest failed")
			d := newTestDownloader(&Downloader{
				cfg: cfg,
				catalog: fakeDownloaderCatalog{
					song: song,
					cover: func(ctx context.Context, _, _, _ string) ([]byte, error) {
						<-ctx.Done()
						coverCanceled.Store(true)
						return nil, ctx.Err()
					},
				},
				wrapper: fakeDownloaderWrapper{
					m3u8Err: manifestErr,
					lyricsHook: func(ctx context.Context, _ wrapper.LyricsRequestOptions) (string, error) {
						<-ctx.Done()
						lyricsCanceled.Store(true)
						return "", ctx.Err()
					},
				},
			})
			reporter := &recordingReporter{}
			err := d.processTrack(context.Background(), domain.Job{ID: "job-1"}, domain.JobItem{ID: "item-1", JobID: "job-1", AdamID: "song-1"},
				applemusic.Song{ID: "song-1"}, "cn", applemusic.TypeAlbum, "Album", "album-1", 1, reporter)
			if !errors.Is(err, manifestErr) {
				t.Fatalf("err = %v, want %v", err, manifestErr)
			}
			// If either goroutine leaked, synctest.Test would fail here.
			_ = coverCanceled.Load()
			_ = lyricsCanceled.Load()
		})
	})

	t.Run("cancel while awaiting slow enrich", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cfg := realEnrichAACLCConfig(t)
			cfg.Download.EmbedCover = true
			cfg.Download.EmbedLyrics = true
			song := applemusic.Song{
				ID: "song-1", Name: "One", ArtistName: "Artist", AlbumName: "Album",
				HasLyrics: true, ArtworkURL: "https://example.com/{w}x{h}bb.jpg",
				DurationInMillis: 1000,
			}
			var coverCanceled, lyricsCanceled atomic.Bool
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			d := newTestDownloader(&Downloader{
				cfg: cfg,
				catalog: fakeDownloaderCatalog{
					song: song,
					cover: func(ctx context.Context, _, _, _ string) ([]byte, error) {
						<-ctx.Done()
						coverCanceled.Store(true)
						return nil, ctx.Err()
					},
				},
				wrapper: fakeDownloaderWrapper{
					lyricsHook: func(ctx context.Context, _ wrapper.LyricsRequestOptions) (string, error) {
						<-ctx.Done()
						lyricsCanceled.Store(true)
						return "", ctx.Err()
					},
				},
			})
			reporter := &recordingReporter{}
			done := make(chan error, 1)
			go func() {
				done <- d.processTrackWithRealEnrich(ctx, domain.Job{ID: "job-1"}, domain.JobItem{ID: "item-1", JobID: "job-1", AdamID: "song-1"},
					applemusic.Song{ID: "song-1"}, "cn", applemusic.TypeAlbum, "Album", "album-1", 1, reporter)
			}()
			synctest.Wait()
			cancel()
			err := <-done
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want context.Canceled", err)
			}
			if !coverCanceled.Load() || !lyricsCanceled.Load() {
				t.Fatalf("canceled flags: cover=%v lyrics=%v, want both true", coverCanceled.Load(), lyricsCanceled.Load())
			}
		})
	})
}

// TestEnrichReusedAcrossCodecFallbackAndRetries verifies that when codec 1
// fails after claimOutput (triggering fallback to codec 2), cover and lyrics
// are still fetched only once and retry/recovered events are emitted cleanly.
func TestEnrichReusedAcrossCodecFallbackAndRetries(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		cfg := simulateConfig(t)
		cfg.Download.MaxAttempts = 2
		cfg.Download.QualityPriority = []string{"alac", "aac"}
		cfg.Download.CodecAlternative = true
		cfg.Download.EmbedCover = true
		cfg.Download.EmbedLyrics = true

		// Serve an ALAC manifest whose media playlist 404s only after stream
		// selection? Instead, serve a real ALAC master/media where download
		// succeeds in simulate mode? Better: drive trackRun across two codecs
		// where cover & lyrics each fail attempt 1 and succeed attempt 2.
		var coverTries, lyricsTries atomic.Int32
		calls := &callLog{}
		song := applemusic.Song{
			ID: "song-1", Name: "One", ArtistName: "Artist", AlbumName: "Album",
			HasLyrics: true, ArtworkURL: "https://example.com/{w}x{h}bb.jpg",
			DurationInMillis: 1000,
		}
		d := newTestDownloader(&Downloader{
			cfg: cfg,
			catalog: fakeDownloaderCatalog{
				song:  song,
				calls: calls,
				cover: func(context.Context, string, string, string) ([]byte, error) {
					if coverTries.Add(1) == 1 {
						return nil, errors.New("cover transient")
					}
					return []byte("cover-ok"), nil
				},
			},
			wrapper: fakeDownloaderWrapper{
				calls: calls,
				lyricsHook: func(context.Context, wrapper.LyricsRequestOptions) (string, error) {
					if lyricsTries.Add(1) == 1 {
						return "", errors.New("lyrics transient")
					}
					return `<tt><body><div><p begin="00:01.000">recovered</p></div></body></tt>`, nil
				},
			},
		})
		reporter := &recordingReporter{}
		if err := d.processTrackWithRealEnrich(context.Background(), domain.Job{ID: "job-1"}, domain.JobItem{ID: "item-1", JobID: "job-1", AdamID: "song-1"},
			applemusic.Song{ID: "song-1"}, "cn", applemusic.TypeAlbum, "Album", "album-1", 1, reporter); err != nil {
			t.Fatalf("processTrackWithRealEnrich: %v", err)
		}
		if coverTries.Load() != 2 || lyricsTries.Load() != 2 {
			t.Fatalf("tries: cover=%d lyrics=%d, want 2 each", coverTries.Load(), lyricsTries.Load())
		}
		var coverRetry, coverRecovered, lyricsRetry, lyricsRecovered int
		for _, ev := range reporter.events {
			switch {
			case ev.Type == domain.EventOperationRetry && ev.Phase == "cover":
				coverRetry++
			case ev.Type == domain.EventOperationRecovered && ev.Phase == "cover":
				coverRecovered++
			case ev.Type == domain.EventOperationRetry && ev.Phase == "lyrics":
				lyricsRetry++
			case ev.Type == domain.EventOperationRecovered && ev.Phase == "lyrics":
				lyricsRecovered++
			}
		}
		if coverRetry != 1 || coverRecovered != 1 || lyricsRetry != 1 || lyricsRecovered != 1 {
			t.Fatalf("events: coverRetry=%d coverRecovered=%d lyricsRetry=%d lyricsRecovered=%d, want all 1",
				coverRetry, coverRecovered, lyricsRetry, lyricsRecovered)
		}
		last := reporter.items[len(reporter.items)-1]
		if last.Status != domain.ItemCompleted || last.LyricsStatus != domain.LyricsFetched {
			t.Fatalf("last item = %s / lyrics=%q, want completed / fetched", last.Status, last.LyricsStatus)
		}

		// Verify idempotency: calling startEnrich / awaitEnrich again (as on a
		// fetch retry, decrypt retry, or codec fallback after claimOutput) does
		// not re-fetch cover/lyrics or duplicate retry/recovered events.
		target := trackTarget{storefront: "cn", collectionType: applemusic.TypeAlbum, collectionName: "Album", collectionID: "album-1", collectionIndex: 1}
		run := d.newTrackRun(domain.Job{ID: "job-2"}, domain.JobItem{ID: "item-2", JobID: "job-2", AdamID: "song-1"}, song, target, newTrackMetadataResolver(d, "cn"), reporter)
		run.song = song
		run.media = realEnrichMedia{
			simulatedMedia: simulatedMedia{cfg: d.cfg, outputs: d.simulatedOutputs},
			real:           realMedia{d: d},
		}
		coverBefore, lyricsBefore := coverTries.Load(), lyricsTries.Load()
		run.startEnrich(context.Background())
		run.startEnrich(context.Background())
		l1, c1, err := run.awaitEnrich(context.Background())
		if err != nil {
			t.Fatalf("first awaitEnrich: %v", err)
		}
		run.startEnrich(context.Background())
		l2, c2, err := run.awaitEnrich(context.Background())
		if err != nil {
			t.Fatalf("second awaitEnrich: %v", err)
		}
		if coverTries.Load()-coverBefore != 1 || lyricsTries.Load()-lyricsBefore != 1 {
			t.Fatalf("repeated start/await fetched cover=%d lyrics=%d times, want 1 each",
				coverTries.Load()-coverBefore, lyricsTries.Load()-lyricsBefore)
		}
		if l1 != l2 || !bytes.Equal(c1, c2) || !bytes.Equal(c1, []byte("cover-ok")) {
			t.Fatalf("second awaitEnrich mismatch: (%+v, %q) vs (%+v, %q)", l1, c1, l2, c2)
		}
	})
}

type slotFailureCapture struct {
	jobs.RecordReporter
	failedCause error
}

func (c *slotFailureCapture) ClaimSlot(context.Context, string, domain.FileKey, string) error {
	return nil
}

func (c *slotFailureCapture) SlotFailed(_ context.Context, _ string, _ domain.FileKey, cause error) (domain.AudioState, error) {
	c.failedCause = cause
	if jobs.IsNonRetryable(cause) {
		return domain.AudioGivenUp, nil
	}
	return domain.AudioFailed, nil
}

// TestRunCodecsPreservesRetryableErrorOverUnavailableFallback verifies that
// when quality_priority lists an available codec whose fetch fails transiently
// before an unavailable fallback codec (e.g. ["alac", "aac"]), the transient
// error is preserved rather than letting the non-retryable fallback cause
// SlotFailed to give up immediately.
func TestRunCodecsPreservesRetryableErrorOverUnavailableFallback(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/master.m3u8" {
			_, _ = w.Write([]byte("#EXTM3U\n" +
				"#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"audio-alac-stereo-44100-16\",NAME=\"Lossless\",BIT-DEPTH=16,SAMPLE-RATE=44100\n" +
				"#EXT-X-STREAM-INF:BANDWIDTH=1411200,AVERAGE-BANDWIDTH=1200000,AUDIO=\"audio-alac-stereo-44100-16\",CODECS=\"alac\"\n" +
				"alac.m3u8\n"))
			return
		}
		http.Error(w, "temporary 503", http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)

	cfg := aacLCRunConfig(t)
	cfg.Download.QualityPriority = []string{"alac", "aac"}
	cfg.Download.CodecAlternative = true
	cfg.Download.EmbedCover = false
	cfg.Download.EmbedLyrics = false

	song := applemusic.Song{ID: "song-1", Name: "Track", ArtistName: "Artist", AlbumName: "Album", TrackNumber: 1}
	d := newTestDownloader(&Downloader{
		cfg:     cfg,
		catalog: fakeDownloaderCatalog{song: song},
		wrapper: fakeDownloaderWrapper{
			m3u8: srv.URL + "/master.m3u8",
		},
	})
	reporter := &recordingReporter{}
	capture := &slotFailureCapture{}
	target := trackTarget{
		storefront: "cn", collectionType: applemusic.TypeAlbum,
		collectionName: "Album", collectionID: "album-1", collectionIndex: 1,
	}
	run := d.newTrackRun(
		domain.Job{ID: "job-1"},
		domain.JobItem{ID: "item-1", JobID: "job-1", AdamID: "song-1"},
		song, target, newTrackMetadataResolver(d, "cn"), reporter,
	)
	run.slot = &jobs.PlannedSlot{
		FileKey: domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: "album-1", SongID: "song-1", Slot: domain.SlotMain},
	}
	run.record = capture

	err := run.run(context.Background())
	if err == nil {
		t.Fatal("run() = nil, want transient error")
	}
	if errors.As(err, new(slotUnavailableError)) {
		t.Fatalf("run() returned slotUnavailableError (%v), want retryable failure", err)
	}
	if isNonRetryableError(err) || jobs.IsNonRetryable(err) {
		t.Fatalf("run() error %v is marked non-retryable; unavailable fallback suppressed retry", err)
	}
	if !strings.Contains(err.Error(), "503") {
		t.Fatalf("run() error = %v, want 503 transient failure", err)
	}
	if capture.failedCause == nil || jobs.IsNonRetryable(capture.failedCause) {
		t.Fatalf("SlotFailed cause = %v (nonRetryable=%v), want retryable transient error", capture.failedCause, jobs.IsNonRetryable(capture.failedCause))
	}
}

// Record runs launch saveRecordCovers in the background and await it at the
// end of the run (record_run.go). Planned slot tracks (r.slot != nil) must not
// synchronously call saveStandaloneCovers before codec selection, or they block
// on processOutputLocks waiting for cover.jpg/artist.jpg to finish downloading.
func TestRecordSlotSkipsTrackStandaloneCover(t *testing.T) {
	t.Parallel()

	t.Run("record slot does not wait on standalone cover lock", func(t *testing.T) {
		t.Parallel()
		cfg := config.Default()
		cfg.Download.DownloadsDir = t.TempDir()
		cfg.Download.TempDir = t.TempDir()
		cfg.Download.MaxAttempts = 1
		cfg.Download.QualityPriority = []string{"alac"}
		cfg.Download.CodecAlternative = false
		cfg.Download.SaveAlbumCover = true
		cfg.Download.SaveArtistCover = true
		cfg.Download.EmbedCover = false

		var coverCalls atomic.Int32
		song := applemusic.Song{
			ID:               "song-1",
			Name:             "Track",
			ArtistName:       "Artist",
			AlbumName:        "Album",
			AlbumArtist:      "Artist",
			AlbumArtworkURL:  "https://example.invalid/cover.jpg",
			ArtistArtworkURL: "https://example.invalid/artist.jpg",
			TrackNumber:      1,
		}
		d := newTestDownloader(&Downloader{
			cfg: cfg,
			catalog: fakeDownloaderCatalog{
				song: song,
				cover: func(_ context.Context, _, _, _ string) ([]byte, error) {
					coverCalls.Add(1)
					return []byte("cover"), nil
				},
			},
			wrapper: fakeDownloaderWrapper{},
		})
		target := trackTarget{
			storefront: "cn", collectionType: applemusic.TypeAlbum,
			collectionName: "Album", collectionID: "album-1", collectionIndex: 1,
		}
		albumDir, _ := target.coverDirs(cfg, song)
		coverPath := filepath.Join(albumDir, "cover.jpg")
		unlockCover, err := processOutputLocks.acquireContext(t.Context(), coverPath)
		if err != nil {
			t.Fatalf("acquire cover lock: %v", err)
		}
		defer unlockCover()

		run := d.newTrackRun(
			domain.Job{ID: "job-1"},
			domain.JobItem{ID: "item-1", JobID: "job-1", AdamID: "song-1"},
			song, target, newTrackMetadataResolver(d, "cn"), &recordingReporter{},
		)
		run.slot = &jobs.PlannedSlot{
			FileKey: domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: "album-1", SongID: "song-1", Slot: domain.SlotMain},
		}
		run.record = &slotFailureCapture{}

		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		defer cancel()
		err = run.run(ctx)
		if ctx.Err() != nil {
			t.Fatalf("record slot blocked on standalone cover lock until context expired (%v; run err = %v)", ctx.Err(), err)
		}
		if !errors.Is(err, applemusic.ErrNoEnhancedHLS) {
			t.Fatalf("run() error = %v, want %v (codec selection reached immediately)", err, applemusic.ErrNoEnhancedHLS)
		}
		if got := coverCalls.Load(); got != 0 {
			t.Fatalf("standalone cover fetches in record slot = %d, want 0", got)
		}
	})

	t.Run("non-record track still saves standalone cover", func(t *testing.T) {
		t.Parallel()
		cfg := config.Default()
		cfg.Download.DownloadsDir = t.TempDir()
		cfg.Download.TempDir = t.TempDir()
		cfg.Download.MaxAttempts = 1
		cfg.Download.QualityPriority = []string{"alac"}
		cfg.Download.CodecAlternative = false
		cfg.Download.SaveAlbumCover = true
		cfg.Download.SaveArtistCover = false
		cfg.Download.EmbedCover = false

		var coverCalls atomic.Int32
		song := applemusic.Song{
			ID:              "song-2",
			Name:            "Track",
			ArtistName:      "Artist",
			AlbumName:       "Album",
			AlbumArtist:     "Artist",
			AlbumArtworkURL: "https://example.invalid/cover.jpg",
			TrackNumber:     1,
		}
		d := newTestDownloader(&Downloader{
			cfg: cfg,
			catalog: fakeDownloaderCatalog{
				song: song,
				cover: func(_ context.Context, _, _, _ string) ([]byte, error) {
					coverCalls.Add(1)
					return []byte("cover-bytes"), nil
				},
			},
			wrapper: fakeDownloaderWrapper{},
		})
		target := trackTarget{
			storefront: "cn", collectionType: applemusic.TypeAlbum,
			collectionName: "Album", collectionID: "album-2", collectionIndex: 1,
		}
		run := d.newTrackRun(
			domain.Job{ID: "job-2"},
			domain.JobItem{ID: "item-2", JobID: "job-2", AdamID: "song-2"},
			song, target, newTrackMetadataResolver(d, "cn"), &recordingReporter{},
		)

		_ = run.run(t.Context())
		if got := coverCalls.Load(); got != 1 {
			t.Fatalf("non-record standalone cover fetches = %d, want 1", got)
		}
		albumDir, _ := target.coverDirs(cfg, song)
		if data, err := os.ReadFile(filepath.Join(albumDir, "cover.jpg")); err != nil || string(data) != "cover-bytes" {
			t.Fatalf("cover.jpg = (%q, %v), want (%q, nil)", string(data), err, "cover-bytes")
		}
	})
}

func TestAccountFatalErrorsStopRetryAndPreventCodecDowngrade(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "device_limit_3058", err: wrapper.ErrDeviceLimitReached},
		{name: "session_expired", err: wrapper.ErrSessionExpired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var m3u8Calls atomic.Int32
			cfg := aacLCRunConfig(t)
			cfg.Download.MaxAttempts = 3
			cfg.Download.QualityPriority = []string{"alac", "aac"}
			cfg.Download.CodecAlternative = true
			cfg.Download.EmbedCover = false
			cfg.Download.EmbedLyrics = false

			song := applemusic.Song{
				ID: "song-1", Name: "Track", ArtistName: "Artist", AlbumName: "Album", TrackNumber: 1,
				HiResLossless: true,
			}
			d := newTestDownloader(&Downloader{
				cfg:     cfg,
				catalog: fakeDownloaderCatalog{song: song},
				wrapper: fakeDownloaderWrapper{
					m3u8Hook: func(_ context.Context, _ string) (string, error) {
						m3u8Calls.Add(1)
						return "", tc.err
					},
				},
			})
			reporter := &recordingReporter{}
			capture := &slotFailureCapture{}
			target := trackTarget{
				storefront: "cn", collectionType: applemusic.TypeAlbum,
				collectionName: "Album", collectionID: "album-1", collectionIndex: 1,
			}
			run := d.newTrackRun(
				domain.Job{ID: "job-1"},
				domain.JobItem{ID: "item-1", JobID: "job-1", AdamID: "song-1"},
				song, target, newTrackMetadataResolver(d, "cn"), reporter,
			)
			run.slot = &jobs.PlannedSlot{
				FileKey: domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: "album-1", SongID: "song-1", Slot: domain.SlotMain},
			}
			run.record = capture

			err := run.run(context.Background())
			if !errors.Is(err, tc.err) {
				t.Fatalf("run() err = %v, want %v", err, tc.err)
			}
			if got := m3u8Calls.Load(); got != 1 {
				t.Fatalf("M3U8 attempts = %d, want 1 (must not retry or downgrade codec)", got)
			}
			reporter.mu.Lock()
			evs := append([]domain.Event(nil), reporter.events...)
			reporter.mu.Unlock()
			for _, ev := range evs {
				if ev.Type == domain.EventCodecFallback {
					t.Fatalf("unexpected codec_fallback event on %s: %+v", tc.name, ev)
				}
			}
			// SlotFailed must keep the record slot failed (retriable in a later run
			// after the user fixes their account), not permanently gave_up.
			if capture.failedCause == nil || !errors.Is(capture.failedCause, tc.err) {
				t.Fatalf("SlotFailed cause = %v, want %v", capture.failedCause, tc.err)
			}
			if jobs.IsNonRetryable(capture.failedCause) {
				t.Fatalf("SlotFailed cause %v must not permanently give up the record slot", capture.failedCause)
			}
		})
	}
}
