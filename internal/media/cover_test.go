package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"amdl/internal/applemusic"
	"amdl/internal/config"
	"amdl/internal/db"
	"amdl/internal/domain"
	"amdl/internal/jobs"
	"amdl/internal/limits"
	"amdl/internal/wrapper"
)

func TestTrackCoverURLs(t *testing.T) {
	t.Parallel()
	const songArt, albumArt = "https://example.test/song.jpg", "https://example.test/album.jpg"
	tests := []struct {
		name     string
		song     applemusic.Song
		typ      applemusic.URLType
		wantURLs []string
	}{
		{"playlist prefers the song, then the album", applemusic.Song{ArtworkURL: songArt, AlbumArtworkURL: albumArt}, applemusic.TypePlaylist, []string{songArt, albumArt}},
		{"playlist dedupes the same art", applemusic.Song{ArtworkURL: songArt, AlbumArtworkURL: songArt}, applemusic.TypePlaylist, []string{songArt}},
		{"album uses the song only", applemusic.Song{ArtworkURL: songArt, AlbumArtworkURL: albumArt}, applemusic.TypeAlbum, []string{songArt}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := trackCoverURLs(tt.song, tt.typ); !slices.Equal(got, tt.wantURLs) {
				t.Fatalf("trackCoverURLs() = %#v, want %#v", got, tt.wantURLs)
			}
		})
	}
}

// coverCatalog answers FetchCover with fetch and records each request.
func coverCatalog(fetch func(ctx context.Context, url, format, size string) ([]byte, error)) (fakeDownloaderCatalog, *callLog) {
	calls := &callLog{}
	return fakeDownloaderCatalog{cover: fetch, calls: calls}, calls
}

func TestCoverCacheCoalescesConcurrentFetches(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		catalog, calls := coverCatalog(func(ctx context.Context, _, _, _ string) ([]byte, error) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
				return []byte("cover"), nil
			}
		})
		cache := newCoverCache(catalog)
		type result struct {
			data []byte
			err  error
		}
		results := make(chan result, 2)
		for range 2 {
			go func() {
				data, err := cache.fetch(t.Context(), []string{"album-art"}, "jpg", "5000x5000")
				results <- result{data: data, err: err}
			}()
		}
		synctest.Wait() // both callers are in, one request is out
		if got := calls.count("cover album-art jpg 5000x5000"); got != 1 {
			t.Errorf("cover requests in flight = %d, want 1 shared", got)
		}
		close(release)
		for range 2 {
			if r := <-results; r.err != nil || !bytes.Equal(r.data, []byte("cover")) {
				t.Fatalf("fetch result = %q, %v", r.data, r.err)
			}
		}
		if got := calls.count("cover album-art jpg 5000x5000"); got != 1 {
			t.Fatalf("cover requests = %d, want 1", got)
		}
	})
}

func TestCoverCacheSharesWaiterCancellationSafely(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		upstreamCanceled := make(chan struct{}, 1)
		catalog, calls := coverCatalog(func(ctx context.Context, _, _, _ string) ([]byte, error) {
			select {
			case <-ctx.Done():
				upstreamCanceled <- struct{}{}
				return nil, ctx.Err()
			case <-release:
				return []byte("shared-art"), nil
			}
		})
		cache := newCoverCache(catalog)

		ctx1, cancel1 := context.WithCancel(t.Context())
		ctx2, cancel2 := context.WithCancel(t.Context())
		defer cancel2()

		err1 := make(chan error, 1)
		type res struct {
			data []byte
			err  error
		}
		res2 := make(chan res, 1)
		go func() {
			_, err := cache.fetch(ctx1, []string{"art-shared"}, "jpg", "5000x5000")
			err1 <- err
		}()
		go func() {
			data, err := cache.fetch(ctx2, []string{"art-shared"}, "jpg", "5000x5000")
			res2 <- res{data: data, err: err}
		}()
		synctest.Wait()

		// Cancelling the first waiter must not cancel the shared fetch while
		// another waiter still needs it.
		cancel1()
		if err := <-err1; !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled waiter err = %v, want context.Canceled", err)
		}
		synctest.Wait()
		select {
		case <-upstreamCanceled:
			t.Fatal("upstream fetch was canceled while a second waiter was still waiting")
		default:
		}

		close(release)
		r2 := <-res2
		if r2.err != nil || !bytes.Equal(r2.data, []byte("shared-art")) {
			t.Fatalf("surviving waiter = %q, %v; want shared-art", r2.data, r2.err)
		}
		if got := calls.count("cover art-shared jpg 5000x5000"); got != 1 {
			t.Fatalf("cover requests = %d, want 1", got)
		}
	})

	synctest.Test(t, func(t *testing.T) {
		upstreamCanceled := make(chan struct{}, 1)
		catalog, _ := coverCatalog(func(ctx context.Context, _, _, _ string) ([]byte, error) {
			<-ctx.Done()
			upstreamCanceled <- struct{}{}
			return nil, ctx.Err()
		})
		cache := newCoverCache(catalog)

		ctx1, cancel1 := context.WithCancel(t.Context())
		ctx2, cancel2 := context.WithCancel(t.Context())
		done := make(chan error, 2)
		for _, ctx := range []context.Context{ctx1, ctx2} {
			go func() {
				_, err := cache.fetch(ctx, []string{"art-abort"}, "jpg", "5000x5000")
				done <- err
			}()
		}
		synctest.Wait()
		cancel1()
		cancel2()
		for range 2 {
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatalf("waiter err = %v, want context.Canceled", err)
			}
		}
		<-upstreamCanceled
	})
}

func TestCoverCacheSharesFallbackCandidate(t *testing.T) {
	t.Parallel()
	catalog, calls := coverCatalog(func(_ context.Context, url, _, _ string) ([]byte, error) {
		if url == "track-art" {
			return nil, errors.New("track cover unavailable")
		}
		return []byte("album-cover"), nil
	})
	cache := newCoverCache(catalog)
	data, err := cache.fetch(t.Context(), []string{"track-art", "album-art"}, "jpg", "3000x3000")
	if err != nil || !bytes.Equal(data, []byte("album-cover")) {
		t.Fatalf("fallback fetch = %q, %v", data, err)
	}
	data, err = cache.fetch(t.Context(), []string{"album-art"}, "jpg", "3000x3000")
	if err != nil || !bytes.Equal(data, []byte("album-cover")) {
		t.Fatalf("cached album fetch = %q, %v", data, err)
	}
	if got := calls.list(); !slices.Equal(got, []string{"cover track-art jpg 3000x3000", "cover album-art jpg 3000x3000"}) {
		t.Fatalf("cover requests = %v, want one per candidate", got)
	}
}

func TestCoverCacheSeparatesFormatAndSize(t *testing.T) {
	t.Parallel()
	catalog, calls := coverCatalog(func(_ context.Context, _, format, size string) ([]byte, error) {
		return []byte(format + ":" + size), nil
	})
	cache := newCoverCache(catalog)
	requests := [][2]string{{"jpg", "5000x5000"}, {"png", "5000x5000"}, {"jpg", "3000x3000"}}
	for range 2 {
		for _, r := range requests {
			if _, err := cache.fetch(t.Context(), []string{"album-art"}, r[0], r[1]); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, r := range requests {
		if got := calls.count("cover album-art " + r[0] + " " + r[1]); got != 1 {
			t.Fatalf("requests for %v = %d, want 1", r, got)
		}
	}
}

func TestCoverCacheDoesNotRetainFailures(t *testing.T) {
	t.Parallel()
	var attempts int
	catalog, calls := coverCatalog(func(context.Context, string, string, string) ([]byte, error) {
		attempts++
		if attempts == 1 {
			return nil, errors.New("temporary failure")
		}
		return []byte("recovered"), nil
	})
	cache := newCoverCache(catalog)
	if _, err := cache.fetch(t.Context(), []string{"album-art"}, "jpg", "5000x5000"); err == nil {
		t.Fatal("first fetch succeeded, want temporary failure")
	}
	data, err := cache.fetch(t.Context(), []string{"album-art"}, "jpg", "5000x5000")
	if err != nil || !bytes.Equal(data, []byte("recovered")) {
		t.Fatalf("retry fetch = %q, %v", data, err)
	}
	if got := calls.count("cover album-art jpg 5000x5000"); got != 2 {
		t.Fatalf("cover requests = %d, want 2", got)
	}
}

func TestCoverCacheEvictsLeastRecentlyUsedBytes(t *testing.T) {
	t.Parallel()
	catalog, calls := coverCatalog(func(_ context.Context, url, _, _ string) ([]byte, error) {
		return []byte(url), nil
	})
	cache := newCoverCacheWithLimit(catalog, int64(len("art1")))
	for _, url := range []string{"art1", "art2", "art1"} {
		if _, err := cache.fetch(t.Context(), []string{url}, "jpg", "5000x5000"); err != nil {
			t.Fatal(err)
		}
	}
	if got := calls.count("cover art1 jpg 5000x5000"); got != 2 {
		t.Fatalf("art1 requests = %d, want 2 after eviction", got)
	}
	if got := calls.count("cover art2 jpg 5000x5000"); got != 1 {
		t.Fatalf("art2 requests = %d, want 1", got)
	}
}

func TestStandaloneAndEmbeddedCoversShareJobCache(t *testing.T) {
	t.Parallel()
	catalog, calls := coverCatalog(func(context.Context, string, string, string) ([]byte, error) {
		return []byte("shared-cover"), nil
	})
	cfg := config.Default()
	downloader := newTestDownloader(&Downloader{cfg: cfg, catalog: catalog, covers: newCoverCache(catalog)})
	path := filepath.Join(t.TempDir(), "album", "cover.jpg")
	if err := downloader.ensureStandaloneCover(t.Context(), path, func(context.Context) (string, error) {
		return "album-art", nil
	}, false); err != nil {
		t.Fatal(err)
	}
	if written, err := os.ReadFile(path); err != nil || !bytes.Equal(written, []byte("shared-cover")) {
		t.Fatalf("standalone cover = %q, %v", written, err)
	}
	embedded, err := downloader.fetchCover(t.Context(), []string{"album-art"}, cfg.Download.CoverFormat, cfg.Download.CoverSize)
	if err != nil || !bytes.Equal(embedded, []byte("shared-cover")) {
		t.Fatalf("embedded cover = %q, %v", embedded, err)
	}
	if got := len(calls.with("cover ")); got != 1 {
		t.Fatalf("cover requests = %d, want 1 shared request", got)
	}
}

func TestStandaloneCoverFailureIsHandledOncePerJob(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Download.MaxAttempts = 1
	downloader := newTestDownloader(&Downloader{cfg: cfg, standaloneCoverState: newStandaloneCoverState()})
	path := filepath.Join(t.TempDir(), "artist", "artist.jpg")
	wantErr := errors.New("artist not found")
	var calls int
	resolve := func(context.Context) (string, error) {
		calls++
		return "", wantErr
	}

	if err := downloader.ensureStandaloneCover(t.Context(), path, resolve, false); !errors.Is(err, wantErr) {
		t.Fatalf("first ensure error=%v, want %v", err, wantErr)
	}
	if err := downloader.ensureStandaloneCover(t.Context(), path, resolve, false); err != nil {
		t.Fatalf("second ensure error=%v, want suppressed duplicate", err)
	}
	if calls != 1 {
		t.Fatalf("resolver calls=%d, want 1", calls)
	}
}

func TestStandaloneCoversForDifferentPathsProceedConcurrently(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		catalog, calls := coverCatalog(func(ctx context.Context, url, _, _ string) ([]byte, error) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
				return []byte(url), nil
			}
		})
		cfg := config.Default()
		cfg.Download.MaxAttempts = 1
		downloader := newTestDownloader(&Downloader{cfg: cfg, catalog: catalog, standaloneCoverState: newStandaloneCoverState()})
		dir := t.TempDir()
		paths := map[string]string{
			"art-a": filepath.Join(dir, "album-a", "cover.jpg"),
			"art-b": filepath.Join(dir, "album-b", "cover.jpg"),
		}
		errs := make(chan error, len(paths))
		for url, path := range paths {
			go func() {
				errs <- downloader.ensureStandaloneCover(t.Context(), path, func(context.Context) (string, error) {
					return url, nil
				}, false)
			}()
		}
		synctest.Wait()
		if got := len(calls.with("cover ")); got != len(paths) {
			t.Errorf("cover fetches in flight = %d, want %d: covers for different paths were serialized", got, len(paths))
		}
		close(release)
		for range paths {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
		for url, path := range paths {
			if data, err := os.ReadFile(path); err != nil || string(data) != url {
				t.Fatalf("cover %q = %q, %v", path, data, err)
			}
		}
	})
}

// Standalone covers land where a library album or playlist keeps them, named
// by the configured format: cover.<ext> in the album (or playlist) folder,
// artist.<ext> in the album artist's folder. Only library adds write the
// album and artist covers; a file already there is kept unless the covers
// are reset.
func TestStandaloneCoverPlacement(t *testing.T) {
	t.Parallel()
	album := applemusic.Collection{ID: "100", Name: "Album", Artist: "Artist"}
	song := applemusic.Song{
		ID: "1001", Name: "Song", AlbumID: "100", AlbumName: "Album", AlbumArtist: "Artist", AlbumArtistID: "art-1",
		ArtworkURL: "song-art", AlbumArtworkURL: "album-art", AlbumArtistArtworkURL: "artist-art",
	}
	noArtistArt := song
	noArtistArt.AlbumArtistArtworkURL = ""
	tests := []struct {
		name     string
		format   string
		song     applemusic.Song
		typ      applemusic.URLType
		existing map[string]string
		replace  bool
		// playlist, when set, saves that playlist folder's cover instead.
		playlist string
		want     map[string]string
	}{
		{name: "album add", format: "jpg", song: song, typ: applemusic.TypeAlbum, want: map[string]string{
			"library/Artist/Album/cover.jpg": "album-art jpg", "library/Artist/artist.jpg": "artist-art jpg",
		}},
		{name: "png format", format: "png", song: song, typ: applemusic.TypeSong, want: map[string]string{
			"library/Artist/Album/cover.png": "album-art png", "library/Artist/artist.png": "artist-art png",
		}},
		{name: "artist art read from the catalog", format: "jpg", song: noArtistArt, typ: applemusic.TypeArtist, want: map[string]string{
			"library/Artist/Album/cover.jpg": "album-art jpg", "library/Artist/artist.jpg": "catalog-artist-art jpg",
		}},
		{name: "playlist track writes no album covers", format: "jpg", song: song, typ: applemusic.TypePlaylist, want: map[string]string{}},
		{name: "station track writes no album covers", format: "jpg", song: song, typ: applemusic.TypeStation, want: map[string]string{}},
		{name: "existing cover kept", format: "jpg", song: song, typ: applemusic.TypeAlbum,
			existing: map[string]string{"library/Artist/Album/cover.jpg": "mine"},
			want:     map[string]string{"library/Artist/Album/cover.jpg": "mine", "library/Artist/artist.jpg": "artist-art jpg"}},
		{name: "playlist cover", format: "jpg", playlist: "playlists/Mix", want: map[string]string{
			"playlists/Mix/cover.jpg": "playlist-art jpg",
		}},
		{name: "jpg-100 saves as .jpg", format: config.CoverFormatJPG100, playlist: "playlists/Mix", want: map[string]string{
			"playlists/Mix/cover.jpg": "playlist-art jpg-100",
		}},
		{name: "playlist cover reset replaces", format: "png", playlist: "playlists/Mix", replace: true,
			existing: map[string]string{"playlists/Mix/cover.png": "old"},
			want:     map[string]string{"playlists/Mix/cover.png": "playlist-art png"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.Default()
			cfg.Download.DownloadsDir = t.TempDir()
			cfg.Download.CoverFormat = tt.format
			cfg.Download.MaxAttempts = 1
			for rel, body := range tt.existing {
				writeTestFile(t, filepath.Join(cfg.Download.DownloadsDir, rel), body)
			}
			catalog := fakeDownloaderCatalog{
				artist: applemusic.Artist{ID: "art-1", ArtworkURL: "catalog-artist-art"},
				cover: func(_ context.Context, url, format, _ string) ([]byte, error) {
					return []byte(url + " " + format), nil
				},
			}
			d := newTestDownloader(&Downloader{cfg: cfg, catalog: catalog})
			var err error
			if tt.playlist != "" {
				err = d.savePlaylistCover(t.Context(), "playlist-art", filepath.Join(cfg.Download.DownloadsDir, tt.playlist), tt.replace)
			} else {
				albumDir, artistDir := libraryCoverDirs(cfg, album)
				err = d.saveStandaloneCovers(t.Context(), tt.song, tt.typ, "cn", albumDir, artistDir)
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := treeContents(t, cfg.Download.DownloadsDir); !maps.Equal(got, tt.want) {
				t.Fatalf("files = %v, want %v", got, tt.want)
			}
		})
	}
}

type fakeArtistNotFoundErr string

func (e fakeArtistNotFoundErr) Error() string      { return string(e) }
func (e fakeArtistNotFoundErr) NotFound() bool     { return true }
func (e fakeArtistNotFoundErr) NonRetryable() bool { return true }

// Regression test: compilation/synthetic album artists such as Apple's Various
// Artists (ID 80204262) have no catalog artist page (HTTP 404). saveArtistCover
// must treat 404 as "no artist photo available" instead of emitting a spurious
// cover-unavailable warning, must not steal a track artist's photo for the
// album artist folder, and must still report genuine non-404 errors as
// artist_cover failures.
func TestSaveArtistCoverCatalogNotFoundAndTrackArtistIsolation(t *testing.T) {
	t.Parallel()
	album := applemusic.Collection{ID: "1576634760", Name: "Soundtrack", Artist: "Various Artists"}
	song := applemusic.Song{
		ID:               "1576635258",
		Name:             "Track 1",
		AlbumID:          album.ID,
		AlbumName:        album.Name,
		AlbumArtist:      album.Artist,
		AlbumArtistID:    "80204262",
		ArtistID:         "1577495902",
		ArtistName:       "Track Artist",
		ArtworkURL:       "album-art",
		AlbumArtworkURL:  "album-art",
		ArtistArtworkURL: "track-artist-art",
	}

	t.Run("404 artist lookup succeeds silently without stealing track artist photo", func(t *testing.T) {
		t.Parallel()
		cfg := config.Default()
		cfg.Download.DownloadsDir = t.TempDir()
		cfg.Download.CoverFormat = "jpg"
		cfg.Download.MaxAttempts = 1
		calls := &callLog{}
		d := newTestDownloader(&Downloader{
			cfg: cfg,
			catalog: fakeDownloaderCatalog{
				artistErr: fakeArtistNotFoundErr("Apple Music has no artist 80204262 in storefront cn (404)"),
				cover: func(_ context.Context, url, format, _ string) ([]byte, error) {
					return []byte(url + " " + format), nil
				},
				calls: calls,
			},
		})
		albumDir, artistDir := libraryCoverDirs(cfg, album)
		if err := d.saveStandaloneCovers(t.Context(), song, applemusic.TypeAlbum, "cn", albumDir, artistDir); err != nil {
			t.Fatalf("saveStandaloneCovers() error = %v, want nil on 404 artist", err)
		}
		want := map[string]string{
			"library/Various Artists/Soundtrack/cover.jpg": "album-art jpg",
		}
		if got := treeContents(t, cfg.Download.DownloadsDir); !maps.Equal(got, want) {
			t.Fatalf("files = %v, want %v", got, want)
		}
		if !slices.Contains(calls.list(), "artist info cn/80204262") {
			t.Fatalf("expected catalog.Artist lookup for album artist 80204262, calls = %v", calls.list())
		}
	})

	t.Run("empty AlbumArtistID compilation does not steal track artist photo or lookup", func(t *testing.T) {
		t.Parallel()
		jpSong := song
		jpSong.AlbumArtistID = ""
		cfg := config.Default()
		cfg.Download.DownloadsDir = t.TempDir()
		cfg.Download.CoverFormat = "jpg"
		cfg.Download.MaxAttempts = 1
		calls := &callLog{}
		d := newTestDownloader(&Downloader{
			cfg: cfg,
			catalog: fakeDownloaderCatalog{
				artist: applemusic.Artist{ID: "1577495902", ArtworkURL: "track-artist-catalog-art"},
				cover: func(_ context.Context, url, format, _ string) ([]byte, error) {
					return []byte(url + " " + format), nil
				},
				calls: calls,
			},
		})
		albumDir, artistDir := libraryCoverDirs(cfg, album)
		if err := d.saveStandaloneCovers(t.Context(), jpSong, applemusic.TypeAlbum, "jp", albumDir, artistDir); err != nil {
			t.Fatalf("saveStandaloneCovers() error = %v, want nil", err)
		}
		want := map[string]string{
			"library/Various Artists/Soundtrack/cover.jpg": "album-art jpg",
		}
		if got := treeContents(t, cfg.Download.DownloadsDir); !maps.Equal(got, want) {
			t.Fatalf("files = %v, want %v", got, want)
		}
		for _, call := range calls.list() {
			if strings.HasPrefix(call, "artist info ") {
				t.Fatalf("unexpected catalog.Artist lookup for empty AlbumArtistID compilation: %v", calls.list())
			}
		}
	})

	t.Run("non-404 artist lookup still reports artist_cover phase error", func(t *testing.T) {
		t.Parallel()
		cfg := config.Default()
		cfg.Download.DownloadsDir = t.TempDir()
		cfg.Download.CoverFormat = "jpg"
		cfg.Download.MaxAttempts = 1
		d := newTestDownloader(&Downloader{
			cfg: cfg,
			catalog: fakeDownloaderCatalog{
				artistErr: errors.New("Apple Music request failed: 500 Internal Server Error"),
				cover: func(_ context.Context, url, format, _ string) ([]byte, error) {
					return []byte(url + " " + format), nil
				},
			},
		})
		albumDir, artistDir := libraryCoverDirs(cfg, album)
		err := d.saveStandaloneCovers(t.Context(), song, applemusic.TypeAlbum, "cn", albumDir, artistDir)
		if err == nil {
			t.Fatal("saveStandaloneCovers() error = nil, want 500 error")
		}
		if phase := standaloneCoverErrorPhase(err); phase != "artist_cover" {
			t.Fatalf("standaloneCoverErrorPhase(%v) = %q, want %q", err, phase, "artist_cover")
		}
	})
}

// writeTestFile writes body at path, creating its folders.
func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// treeContents maps each regular file under root, by its slash-separated
// path relative to root, to its contents.
func treeContents(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

type coverRecordReporter struct {
	jobs.RecordReporter
	cover  domain.CoverState
	artist domain.CoverState
}

func (r *coverRecordReporter) SetCoverStates(_ context.Context, _ domain.ResourceKind, _ string, cover, artist domain.CoverState) error {
	r.cover, r.artist = cover, artist
	return nil
}

func TestPlaylistCoverFolderEnrichesAlbumArtistsWhenTemplateUsesThem(t *testing.T) {
	t.Parallel()
	first := applemusic.Song{
		ID:         "s1",
		Name:       "How Deep Is Your Love",
		ArtistName: "Calvin Harris & Disciples",
		Artists:    []string{"Calvin Harris", "Disciples"},
	}
	resolved := resolvedCollection{
		ID:         "pl.1",
		Name:       "Mix",
		ArtworkURL: "playlist-art",
		Tracks:     []applemusic.Song{first},
	}
	parsed := applemusic.ParsedURL{Type: applemusic.TypePlaylist, Storefront: "us", ID: "pl.1"}
	job := domain.Job{ID: "job-1", ResourceKind: domain.ResourcePlaylist, ResourceID: "pl.1"}

	t.Run("PrimaryAlbumArtist folder enriches first track", func(t *testing.T) {
		calls := &callLog{}
		catalog := fakeDownloaderCatalog{
			calls: calls,
			songs: map[string]applemusic.Song{
				"s1": {ID: "s1", Name: "How Deep Is Your Love", AlbumID: "alb-1", ArtistName: "Calvin Harris & Disciples", Artists: []string{"Calvin Harris", "Disciples"}},
			},
			albums: map[string]applemusic.Collection{
				"alb-1": {
					ID:      "alb-1",
					Name:    "How Deep Is Your Love",
					Artist:  "Calvin Harris & Disciples",
					Artists: []string{"Calvin Harris", "Disciples"},
					Tracks:  []applemusic.Song{{ID: "s1", TrackNumber: 1, DiscNumber: 1}},
				},
			},
			cover: func(_ context.Context, url, format, _ string) ([]byte, error) {
				return []byte(url + " " + format), nil
			},
		}
		cfg := config.Default()
		cfg.Download.DownloadsDir = t.TempDir()
		cfg.Download.PlaylistPathFormat = "playlists/{PlaylistName}/{PrimaryAlbumArtist}/{SongNumber:02d}. {SongName}"
		d := newTestDownloader(&Downloader{cfg: cfg, catalog: catalog})
		rec := &coverRecordReporter{}
		if err := d.saveRecordCovers(t.Context(), job, parsed, resolved, rec, &recordingReporter{}, false); err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"playlists/Mix/Calvin Harris/cover.jpg": "playlist-art jpg"}
		if got := treeContents(t, cfg.Download.DownloadsDir); !maps.Equal(got, want) {
			t.Fatalf("files = %v, want %v", got, want)
		}
		if rec.cover != domain.CoverDone {
			t.Fatalf("cover state = %q, want done", rec.cover)
		}
	})

	t.Run("default template skips metadata enrichment", func(t *testing.T) {
		calls := &callLog{}
		catalog := fakeDownloaderCatalog{
			calls: calls,
			cover: func(_ context.Context, url, format, _ string) ([]byte, error) {
				return []byte(url + " " + format), nil
			},
		}
		cfg := config.Default()
		cfg.Download.DownloadsDir = t.TempDir()
		d := newTestDownloader(&Downloader{cfg: cfg, catalog: catalog})
		rec := &coverRecordReporter{}
		if err := d.saveRecordCovers(t.Context(), job, parsed, resolved, rec, &recordingReporter{}, false); err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"playlists/Mix/cover.jpg": "playlist-art jpg"}
		if got := treeContents(t, cfg.Download.DownloadsDir); !maps.Equal(got, want) {
			t.Fatalf("files = %v, want %v", got, want)
		}
		songs, albums := idCounts(calls)
		if len(songs) != 0 || len(albums) != 0 {
			t.Fatalf("unexpected catalog lookups for default template: songs=%v albums=%v", songs, albums)
		}
	})
}

// Regression test: when all audio tracks finish while saveArtistCover is still
// blocked on a slow CDN edge, processRecordRun detaches the remaining cover
// write to d.background after the short grace window instead of holding the
// job open at 100%, and Downloader.Wait drains it cleanly once it unblocks.
func TestRecordRunDetachesSlowArtistCoverAfterGraceWindow(t *testing.T) {
	t.Parallel()
	synctest.Test(t, testRecordRunDetachesSlowArtistCover)
}

func testRecordRunDetachesSlowArtistCover(t *testing.T) {
	artistStarted := make(chan struct{})
	releaseArtist := make(chan struct{})
	catalog := fakeDownloaderCatalog{
		albums: map[string]applemusic.Collection{
			"alb-1": {
				ID: "alb-1", Name: "After Hours", Artist: "The Weeknd", ArtistID: "art-1",
				ArtworkURL: "https://art.test/album/{w}x{h}bb.jpg",
				Tracks: []applemusic.Song{{
					ID: "song-1", Name: "Alone Again", ArtistName: "The Weeknd",
					AlbumID: "alb-1", AlbumName: "After Hours", AlbumArtist: "The Weeknd",
					AlbumArtistID: "art-1", TrackNumber: 1, DiscNumber: 1,
					ArtworkURL:            "https://art.test/album/{w}x{h}bb.jpg",
					AlbumArtistArtworkURL: "https://art.test/artist/{w}x{h}bb.jpg",
				}},
			},
		},
		cover: func(ctx context.Context, url, _, _ string) ([]byte, error) {
			if url == "https://art.test/artist/{w}x{h}bb.jpg" {
				select {
				case <-artistStarted:
				default:
					close(artistStarted)
				}
				select {
				case <-releaseArtist:
					return []byte("artist-bytes"), nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return []byte("album-bytes"), nil
		},
	}

	cfg := config.Default()
	cfg.Download.DownloadsDir = t.TempDir()
	cfg.Download.TempDir = t.TempDir()
	cfg.Download.SaveAlbumCover = true
	cfg.Download.SaveArtistCover = true

	d := newTestDownloader(&Downloader{
		cfg:                  cfg,
		catalog:              catalog,
		wrapper:              &fakeDownloaderWrapper{status: wrapper.Status{Ready: true, LoggedIn: true, Regions: []string{"jp"}}},
		background:           &sync.WaitGroup{},
		standaloneCoverGrace: 30 * time.Millisecond,
	})
	d.standaloneCoverState = newStandaloneCoverState()

	// Pre-create the track on disk so the slot adopts it immediately via
	// earlySkipPath while real coverArt runs saveAlbumCover + saveArtistCover.
	existingTrack := filepath.Join(cfg.Download.DownloadsDir, "existing.m4a")
	if err := os.WriteFile(existingTrack, []byte("existing"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec := &detachTestRecordReporter{
		recordingReporter: recordingReporter{},
		job: domain.Job{
			ID: "job-detach", ResourceKind: domain.ResourceAlbum, ResourceID: "alb-1",
			Input: "https://music.apple.com/jp/album/alb-1", Storefront: "jp",
		},
		items: []domain.JobItem{{ID: "item-1", JobID: "job-detach", AdamID: "song-1", Index: 1, Title: "Alone Again"}},
		plan: jobs.Plan{
			Scope: jobs.ScopeAudio,
			Slots: []jobs.PlannedSlot{{
				ItemID: "item-1", Position: 1, FixedPath: existingTrack,
				FileKey: domain.FileKey{SongID: "song-1", Slot: domain.SlotMain},
			}},
		},
	}

	start := time.Now()
	if err := d.processRecordRun(t.Context(), rec.job, rec); err != nil {
		t.Fatalf("processRecordRun() error = %v", err)
	}
	if elapsed := time.Since(start); elapsed != d.standaloneCoverGrace {
		t.Fatalf("audio returned after %v, want grace window %v", elapsed, d.standaloneCoverGrace)
	}
	// processRecordRun returned while releaseArtist is still open, proving slow
	// saveArtistCover was detached instead of blocking job completion.
	<-artistStarted
	close(releaseArtist)
	waitCtx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := d.Wait(waitCtx); err != nil {
		t.Fatalf("Downloader.Wait() error = %v", err)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.artist != domain.CoverDone {
		t.Fatalf("detached artist cover state = %q, want done", rec.artist)
	}
}

type detachTestRecordReporter struct {
	recordingReporter
	mu     sync.Mutex
	job    domain.Job
	items  []domain.JobItem
	plan   jobs.Plan
	cover  domain.CoverState
	artist domain.CoverState
}

func (r *detachTestRecordReporter) ListItems(context.Context, string) ([]domain.JobItem, error) {
	return append([]domain.JobItem(nil), r.items...), nil
}
func (r *detachTestRecordReporter) RecordPin(context.Context, domain.ResourceKind, string) (string, error) {
	return "jp", nil
}
func (r *detachTestRecordReporter) SetRecordPin(context.Context, domain.ResourceKind, string, string) error {
	return nil
}
func (r *detachTestRecordReporter) SetCatalogState(context.Context, domain.ResourceKind, string, domain.CatalogState) error {
	return nil
}
func (r *detachTestRecordReporter) ApplyAlbumRead(context.Context, db.AlbumRead) error { return nil }
func (r *detachTestRecordReporter) ApplyPlaylistRead(context.Context, db.PlaylistRead) error {
	return nil
}
func (r *detachTestRecordReporter) ApplyMusicVideoRead(context.Context, db.MusicVideoRead) error {
	return nil
}
func (r *detachTestRecordReporter) PlanRun(context.Context, domain.Job) (jobs.Plan, error) {
	return r.plan, nil
}
func (r *detachTestRecordReporter) ClaimSlot(context.Context, string, domain.FileKey, string) error {
	return nil
}
func (r *detachTestRecordReporter) SlotDone(context.Context, string, domain.FileKey, db.FileOutcome) error {
	return nil
}
func (r *detachTestRecordReporter) SlotFailed(context.Context, string, domain.FileKey, error) (domain.AudioState, error) {
	return domain.AudioFailed, nil
}
func (r *detachTestRecordReporter) SlotUnavailable(context.Context, string, domain.FileKey) error {
	return nil
}
func (r *detachTestRecordReporter) SlotLyrics(context.Context, string, domain.FileKey, domain.LyricsStatus) error {
	return nil
}
func (r *detachTestRecordReporter) SetRecordMotionArtwork(context.Context, string, domain.MotionArtwork) error {
	return nil
}
func (r *detachTestRecordReporter) SetCoverStates(_ context.Context, _ domain.ResourceKind, _ string, cover, artist domain.CoverState) error {
	r.mu.Lock()
	r.cover, r.artist = cover, artist
	r.mu.Unlock()
	return nil
}

// Regression test: when awaitEnrich blocks waiting for a slow cover fetch,
// trackRun publishes a WaitNotice on item_progress and clears it once cover
// enrichment finishes.
func TestAwaitEnrichPublishesWaitNoticeAndClearsOnFinish(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	catalog, _ := coverCatalog(func(ctx context.Context, _, _, _ string) ([]byte, error) {
		select {
		case <-release:
			return []byte("cover-ok"), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	cfg := config.Default()
	cfg.Download.EmbedCover = true
	d := newTestDownloader(&Downloader{
		cfg:       cfg,
		catalog:   catalog,
		slowStage: slowStageThresholds{Enrich: 20 * time.Millisecond},
	})
	rep := &recordingReporter{}
	song := applemusic.Song{ID: "s1", Name: "Alone Again", ArtworkURL: "https://art.test/slow/{w}x{h}bb.jpg"}
	item := domain.JobItem{ID: "it1", JobID: "j1", AdamID: "s1", Status: domain.ItemSaving}
	run := d.newTrackRun(domain.Job{ID: "j1"}, item, song, trackTarget{storefront: "jp", collectionType: applemusic.TypeAlbum}, newTrackMetadataResolver(d, "jp"), rep)
	run.song = song

	ctx := withWaitNoticeSink(t.Context(), func(n *domain.WaitNotice) {
		run.setWaitNotice(t.Context(), n)
	})
	run.startEnrich(ctx)

	done := make(chan error, 1)
	go func() {
		_, _, err := run.awaitEnrich(ctx)
		done <- err
	}()

	deadline := time.Now().Add(2 * time.Second)
	seenCoverWait := false
	for time.Now().Before(deadline) {
		rep.mu.Lock()
		for _, it := range rep.items {
			if it.WaitNotice != nil && it.WaitNotice.Code == domain.WaitCoverWait {
				seenCoverWait = true
			}
		}
		rep.mu.Unlock()
		if seenCoverWait {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !seenCoverWait {
		close(release)
		t.Fatal("expected WaitNotice{Code: cover_wait} to be published while awaiting slow cover")
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("awaitEnrich() error = %v", err)
	}
	if run.item.WaitNotice != nil {
		t.Fatalf("WaitNotice remained set after awaitEnrich completed: %+v", run.item.WaitNotice)
	}
}

// Regression test: an audio run must NOT fail when a slow standalone cover hits
// its post-detach background timeout; instead, the timeout starts only after
// detachment, audio completes cleanly, and detached cover states are still
// persisted (album done, artist failed).
func TestProcessRecordRunCoverBackgroundTimeoutDoesNotFailAudioRun(t *testing.T) {
	t.Parallel()
	// Keep the real album write. Slow filesystem calls must not consume the
	// short test clock budget intended for the blocked artist request.
	synctest.Test(t, testRecordRunCoverBackgroundTimeout)
}

func testRecordRunCoverBackgroundTimeout(t *testing.T) {
	catalog := fakeDownloaderCatalog{
		albums: map[string]applemusic.Collection{
			"alb-long": {
				ID:         "alb-long",
				Name:       "Long Album",
				Artist:     "Artist",
				ArtistID:   "art-long",
				ArtworkURL: "https://art.test/album/{w}x{h}bb.jpg",
				Tracks: []applemusic.Song{{
					ID:               "song-1",
					Name:             "Track One",
					ArtistName:       "Artist",
					AlbumName:        "Long Album",
					AlbumArtist:      "Artist",
					AlbumArtistID:    "art-long",
					AlbumID:          "alb-long",
					DiscNumber:       1,
					TrackNumber:      1,
					AlbumArtworkURL:  "https://art.test/album/{w}x{h}bb.jpg",
					DurationInMillis: 1000,
				}},
			},
		},
		artist: applemusic.Artist{
			ID:         "art-long",
			Name:       "Artist",
			ArtworkURL: "https://art.test/artist-stuck/{w}x{h}bb.jpg",
		},
		cover: func(ctx context.Context, url, _, _ string) ([]byte, error) {
			if strings.Contains(url, "artist-stuck") {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return []byte("album-bytes"), nil
		},
	}

	cfg := config.Default()
	cfg.Download.DownloadsDir = t.TempDir()
	cfg.Download.TempDir = t.TempDir()
	cfg.Download.SaveAlbumCover = true
	cfg.Download.SaveArtistCover = true

	d := newTestDownloader(&Downloader{
		cfg:                       cfg,
		catalog:                   catalog,
		wrapper:                   &fakeDownloaderWrapper{status: wrapper.Status{Ready: true, LoggedIn: true, Regions: []string{"jp"}}},
		background:                &sync.WaitGroup{},
		standaloneCoverGrace:      15 * time.Millisecond,
		standaloneCoverBackground: 25 * time.Millisecond,
	})
	d.standaloneCoverState = newStandaloneCoverState()

	existingTrack := filepath.Join(cfg.Download.DownloadsDir, "existing.m4a")
	if err := os.WriteFile(existingTrack, []byte("existing"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec := &detachTestRecordReporter{
		recordingReporter: recordingReporter{},
		job: domain.Job{
			ID: "job-long", ResourceKind: domain.ResourceAlbum, ResourceID: "alb-long",
			Input: "https://music.apple.com/jp/album/alb-long", Storefront: "jp",
		},
		items: []domain.JobItem{{ID: "item-1", JobID: "job-long", AdamID: "song-1", Index: 1, Title: "Track One"}},
		plan: jobs.Plan{
			Scope: jobs.ScopeAudio,
			Slots: []jobs.PlannedSlot{{
				ItemID: "item-1", Position: 1, FixedPath: existingTrack,
				FileKey: domain.FileKey{SongID: "song-1", Slot: domain.SlotMain},
			}},
		},
	}

	if err := d.processRecordRun(t.Context(), rec.job, rec); err != nil {
		t.Fatalf("processRecordRun() failed on detached cover timeout: %v", err)
	}
	detached := time.Now()
	waitCtx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := d.Wait(waitCtx); err != nil {
		t.Fatalf("Downloader.Wait() error = %v", err)
	}
	if elapsed := time.Since(detached); elapsed != d.standaloneCoverBackground {
		t.Fatalf("covers drained %v after audio returned, want background timeout %v", elapsed, d.standaloneCoverBackground)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.cover != domain.CoverDone || rec.artist != domain.CoverFailed {
		t.Fatalf("cover states = (cover:%q, artist:%q), want (done, failed)", rec.cover, rec.artist)
	}
}

// Regression test: resolveMetadata's slow-stage watchdog must not race with
// retry state updates, progressGate flushes, or item metadata writes under -race.
func TestResolveMetadataWaitTimerRaceFreeUnderRetries(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	catalog := fakeDownloaderCatalog{
		song: applemusic.Song{ID: "s-race", Name: "Resolved", ArtistName: "Artist", AlbumName: "Album", DurationInMillis: 120000},
		songHook: func(ctx context.Context, _ string) error {
			n := calls.Add(1)
			select {
			case <-time.After(15 * time.Millisecond):
			case <-ctx.Done():
				return ctx.Err()
			}
			if n == 1 {
				return errors.New("transient catalog blip")
			}
			return nil
		},
	}
	cfg := config.Default()
	cfg.Download.MaxAttempts = 2
	d := newTestDownloader(&Downloader{
		cfg:       cfg,
		catalog:   catalog,
		slowStage: slowStageThresholds{Resolve: 5 * time.Millisecond},
	})
	rep := &recordingReporter{}
	song := applemusic.Song{ID: "s-race", Name: "Initial"}
	item := domain.JobItem{ID: "it-race", JobID: "j-race", AdamID: "s-race", Status: domain.ItemResolving}
	run := d.newTrackRun(domain.Job{ID: "j-race"}, item, song, trackTarget{storefront: "jp", collectionType: applemusic.TypeAlbum}, newTrackMetadataResolver(d, "jp"), rep)

	ctx := withWaitNoticeSink(t.Context(), func(n *domain.WaitNotice) {
		run.setWaitNotice(t.Context(), n)
	})
	if err := run.resolveMetadata(ctx); err != nil {
		t.Fatalf("resolveMetadata() error = %v", err)
	}
	if run.item.WaitNotice != nil {
		t.Fatalf("WaitNotice remained set after resolveMetadata: %+v", run.item.WaitNotice)
	}
	if run.item.Title != "Resolved" {
		t.Fatalf("item.Title = %q, want Resolved", run.item.Title)
	}
}

// Regression test: for playlist/station tracks with multiple candidate artwork
// URLs, coverCache shares one fetch budget across candidates and preserves a
// non-retryable ErrCoverTimeout even if a later candidate returns 404.
func TestCoverCacheMultiURLRespectsSingleBudgetAndPreservesNonRetryableTimeout(t *testing.T) {
	t.Parallel()
	var url1Calls, url2Calls atomic.Int32
	fetcher := fakeDownloaderCatalog{
		cover: func(_ context.Context, url, _, size string) ([]byte, error) {
			if strings.Contains(url, "song-timeout") {
				url1Calls.Add(1)
				return nil, applemusic.WrapCoverTimeout(size, errors.New("edge stalled"))
			}
			url2Calls.Add(1)
			return nil, errors.New("cover request failed: 404 Not Found")
		},
	}
	cfg := config.Default()
	cfg.Download.EmbedCover = true
	cfg.Download.MaxAttempts = 3
	d := newTestDownloader(&Downloader{
		cfg:     cfg,
		catalog: fetcher,
		covers:  &coverCache{fetcher: fetcher, budget: 80 * time.Millisecond, results: make(map[coverCacheKey]*coverCacheResult), maxBytes: defaultCoverCacheBytes},
	})
	song := applemusic.Song{
		ID:              "s-pl",
		ArtworkURL:      "https://art.test/song-timeout/{w}x{h}bb.jpg",
		AlbumArtworkURL: "https://art.test/album-404/{w}x{h}bb.jpg",
	}
	res := fetchCoverAsync(t.Context(), d.backend(), cfg, song, applemusic.TypePlaylist, cfg.Download.MaxAttempts, nil)
	if !errors.Is(res.err, applemusic.ErrCoverTimeout) {
		t.Fatalf("fetchCoverAsync err = %v, want ErrCoverTimeout", res.err)
	}
	if res.attempts != 1 {
		t.Fatalf("fetchCoverAsync attempts = %d, want 1 (non-retryable timeout must not be masked by later 404)", res.attempts)
	}
	if url1Calls.Load() != 1 || url2Calls.Load() != 1 {
		t.Fatalf("calls = (url1:%d, url2:%d), want (1, 1)", url1Calls.Load(), url2Calls.Load())
	}
}

func TestPrefetchEmbeddedCoversAndPeekOrWaitSize(t *testing.T) {
	t.Parallel()

	t.Run("album warms cache once even with save_album_cover off", func(t *testing.T) {
		t.Parallel()
		coverBytes := bytes.Repeat([]byte{0xab}, 4096)
		catalog, calls := coverCatalog(func(_ context.Context, _, _, _ string) ([]byte, error) {
			return coverBytes, nil
		})
		cfg := config.Default()
		cfg.Download.EmbedCover = true
		cfg.Download.SaveAlbumCover = false
		d := newTestDownloader(&Downloader{cfg: cfg, catalog: catalog, covers: newCoverCache(catalog)})

		resolved := resolvedCollection{
			ArtworkURL: "https://art.test/album.jpg",
			Tracks: []applemusic.Song{
				{ID: "1", ArtworkURL: "https://art.test/album.jpg"},
				{ID: "2", ArtworkURL: "https://art.test/album.jpg"},
			},
		}
		stop := d.prefetchEmbeddedCovers(t.Context(), applemusic.TypeAlbum, resolved)
		defer stop()

		got := d.covers.peekOrWaitSize(t.Context(), []string{"https://art.test/album.jpg"}, cfg.Download.CoverFormat, cfg.Download.CoverSize, time.Second)
		if got != len(coverBytes) {
			t.Fatalf("peekOrWaitSize = %d, want %d", got, len(coverBytes))
		}
		if n := calls.count("cover https://art.test/album.jpg " + cfg.Download.CoverFormat + " " + cfg.Download.CoverSize); n != 1 {
			t.Fatalf("album cover fetch count = %d, want 1", n)
		}
	})

	t.Run("playlist caps distinct prefetched covers to maxJobCoverPrefetch", func(t *testing.T) {
		t.Parallel()
		var fetched atomic.Int32
		catalog, _ := coverCatalog(func(_ context.Context, _, _, _ string) ([]byte, error) {
			fetched.Add(1)
			return []byte("art"), nil
		})
		cfg := config.Default()
		cfg.Download.EmbedCover = true
		d := newTestDownloader(&Downloader{cfg: cfg, catalog: catalog, covers: newCoverCache(catalog)})

		tracks := make([]applemusic.Song, 8)
		for i := range tracks {
			tracks[i] = applemusic.Song{ID: string(rune('a' + i)), ArtworkURL: "https://art.test/t" + string(rune('0'+i)) + ".jpg"}
		}
		stop := d.prefetchEmbeddedCovers(t.Context(), applemusic.TypePlaylist, resolvedCollection{Tracks: tracks})
		// Wait briefly for the capped fetches to finish before stop cancels.
		for i := 0; i < maxJobCoverPrefetch; i++ {
			_ = d.covers.peekOrWaitSize(t.Context(), []string{tracks[i].ArtworkURL}, cfg.Download.CoverFormat, cfg.Download.CoverSize, time.Second)
		}
		stop()
		if got := fetched.Load(); got != maxJobCoverPrefetch {
			t.Fatalf("playlist prefetched covers = %d, want %d", got, maxJobCoverPrefetch)
		}
	})

	t.Run("peekOrWaitSize timeout never cancels in-flight fetch", func(t *testing.T) {
		t.Parallel()
		release := make(chan struct{})
		started := make(chan struct{})
		catalog, _ := coverCatalog(func(ctx context.Context, _, _, _ string) ([]byte, error) {
			close(started)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
				return []byte("slow-cover"), nil
			}
		})
		cache := newCoverCache(catalog)
		done := make(chan error, 1)
		go func() {
			_, err := cache.fetch(t.Context(), []string{"https://art.test/slow.jpg"}, "jpg", "600x600")
			done <- err
		}()
		<-started

		if got := cache.peekOrWaitSize(t.Context(), []string{"https://art.test/slow.jpg"}, "jpg", "600x600", 15*time.Millisecond); got != 0 {
			t.Fatalf("peekOrWaitSize during stall = %d, want 0", got)
		}
		close(release)
		if err := <-done; err != nil {
			t.Fatalf("background cover fetch was disrupted by peek timeout: %v", err)
		}
		if got := cache.peekOrWaitSize(t.Context(), []string{"https://art.test/slow.jpg"}, "jpg", "600x600", 0); got != len("slow-cover") {
			t.Fatalf("peekOrWaitSize after completion = %d, want %d", got, len("slow-cover"))
		}
	})

	t.Run("planned subset prefetches only due tracks instead of completed prefix", func(t *testing.T) {
		t.Parallel()
		catalog, calls := coverCatalog(func(_ context.Context, url, _, _ string) ([]byte, error) {
			return []byte("art:" + url), nil
		})
		cfg := config.Default()
		cfg.Download.EmbedCover = true
		d := newTestDownloader(&Downloader{cfg: cfg, catalog: catalog, covers: newCoverCache(catalog)})

		// Simulate a playlist retry where only track #20 is due.
		dueTracks := []applemusic.Song{
			{ID: "20", ArtworkURL: "https://art.test/track20.jpg"},
		}
		stop := d.prefetchEmbeddedCoversForTracks(t.Context(), applemusic.TypePlaylist, dueTracks, "")
		got := d.covers.peekOrWaitSize(t.Context(), []string{"https://art.test/track20.jpg"}, cfg.Download.CoverFormat, cfg.Download.CoverSize, time.Second)
		stop()
		if got != len("art:https://art.test/track20.jpg") {
			t.Fatalf("peekOrWaitSize(track20) = %d, want %d", got, len("art:https://art.test/track20.jpg"))
		}
		if gotCalls := len(calls.with("cover ")); gotCalls != 1 {
			t.Fatalf("cover fetches = %d, want 1 (only due track #20)", gotCalls)
		}
	})

	t.Run("prefetch respects coverCache budget and falls back to album artwork", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			var primaryCalls atomic.Int32
			catalog, _ := coverCatalog(func(ctx context.Context, url, _, _ string) ([]byte, error) {
				if url == "https://art.test/hung-song.jpg" {
					if primaryCalls.Add(1) == 1 {
						<-ctx.Done()
						return nil, ctx.Err()
					}
					return []byte("retry-ok"), nil
				}
				return []byte("fallback-album-art"), nil
			})
			cfg := config.Default()
			cfg.Download.EmbedCover = true
			cache := newCoverCache(catalog)
			cache.budget = 60 * time.Millisecond
			d := newTestDownloader(&Downloader{cfg: cfg, catalog: catalog, covers: cache})

			tracks := []applemusic.Song{{
				ID:              "1",
				ArtworkURL:      "https://art.test/hung-song.jpg",
				AlbumArtworkURL: "https://art.test/fast-album.jpg",
			}}
			stop := d.prefetchEmbeddedCoversForTracks(t.Context(), applemusic.TypePlaylist, tracks, "")
			defer stop()
			synctest.Wait()
			if primaryCalls.Load() != 1 {
				t.Fatal("primary prefetch did not start")
			}
			fallback := []string{tracks[0].AlbumArtworkURL}
			cachedSize := func() int {
				return cache.peekOrWaitSize(t.Context(), fallback, cfg.Download.CoverFormat, cfg.Download.CoverSize, 0)
			}
			time.Sleep(cache.budget - time.Nanosecond)
			synctest.Wait()
			if got := cachedSize(); got != 0 {
				t.Fatalf("fallback fetched while primary still had budget: %d bytes", got)
			}
			time.Sleep(time.Nanosecond)
			synctest.Wait()
			if gotFallback := cachedSize(); gotFallback != len("fallback-album-art") {
				t.Fatalf("fallback album cover not warmed after primary budget expiry: got %d", gotFallback)
			}
			// Primary retry must not coalesce onto the stale timed-out pending.
			data, err := d.fetchCover(t.Context(), []string{"https://art.test/hung-song.jpg"}, cfg.Download.CoverFormat, cfg.Download.CoverSize)
			if err != nil || !bytes.Equal(data, []byte("retry-ok")) {
				t.Fatalf("retry fetchCover = (%q, %v), want (retry-ok, nil)", data, err)
			}
			if got := primaryCalls.Load(); got != 2 {
				t.Fatalf("primaryCalls = %d, want 2", got)
			}
		})
	})

	t.Run("stop detaches canceled pending so subsequent live fetchCover is never poisoned", func(t *testing.T) {
		t.Parallel()
		var calls atomic.Int32
		started := make(chan struct{})
		releaseCancel := make(chan struct{})
		catalog, _ := coverCatalog(func(ctx context.Context, _, _, _ string) ([]byte, error) {
			if calls.Add(1) == 1 {
				close(started)
				<-ctx.Done()
				<-releaseCancel
				return nil, ctx.Err()
			}
			return []byte("live-ok"), nil
		})
		cfg := config.Default()
		cfg.Download.EmbedCover = true
		d := newTestDownloader(&Downloader{cfg: cfg, catalog: catalog, covers: newCoverCache(catalog)})

		stop := d.prefetchEmbeddedCoversForTracks(t.Context(), applemusic.TypeAlbum, []applemusic.Song{
			{ID: "1", ArtworkURL: "https://art.test/poison.jpg"},
		}, "")
		<-started
		stop()

		resCh := make(chan error, 1)
		go func() {
			data, err := d.fetchCover(t.Context(), []string{"https://art.test/poison.jpg"}, cfg.Download.CoverFormat, cfg.Download.CoverSize)
			if err == nil && !bytes.Equal(data, []byte("live-ok")) {
				err = errors.New("unexpected cover bytes")
			}
			resCh <- err
		}()
		select {
		case err := <-resCh:
			close(releaseCancel)
			if err != nil {
				t.Fatalf("live fetchCover after stop() was poisoned: %v (calls=%d)", err, calls.Load())
			}
		case <-time.After(2 * time.Second):
			close(releaseCancel)
			t.Fatal("live fetchCover after stop() blocked on canceled pending")
		}
		if got := calls.Load(); got != 2 {
			t.Fatalf("calls = %d, want 2", got)
		}
	})
}

func TestSeparateEmbeddedAndStandaloneCoverRenditions(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var requests []string
	smallEmbedBytes := bytes.Repeat([]byte("e"), 512)
	largeStandaloneBytes := bytes.Repeat([]byte("s"), 4096)
	catalog, _ := coverCatalog(func(_ context.Context, _, format, size string) ([]byte, error) {
		mu.Lock()
		requests = append(requests, format+":"+size)
		mu.Unlock()
		if format == "jpg" && size == "1400x1400" {
			return smallEmbedBytes, nil
		}
		if format == "png" && size == "5000x5000" {
			return largeStandaloneBytes, nil
		}
		return nil, errors.New("unexpected rendition " + format + " " + size)
	})

	cfg := config.Default()
	cfg.Download.CoverSize = "5000x5000"
	cfg.Download.CoverFormat = "png"
	cfg.Download.EmbedCover = true
	cfg.Download.EmbedCoverSize = "1400x1400"
	cfg.Download.EmbedCoverFormat = "jpg"
	cfg.Download.SaveAlbumCover = true

	// Tight cache cap (2 KiB): holds the 512 B embedded cover, while the 4 KiB
	// standalone PNG would evict it if stored in coverCache.
	cache := newCoverCacheWithLimit(catalog, 2048)
	d := newTestDownloader(&Downloader{cfg: cfg, catalog: catalog, covers: cache})

	song := applemusic.Song{
		ID:              "1",
		ArtworkURL:      "https://art.test/album.jpg",
		AlbumArtworkURL: "https://art.test/album.jpg",
	}

	stop := d.prefetchEmbeddedCoversForTracks(t.Context(), applemusic.TypeAlbum, []applemusic.Song{song}, "")
	defer stop()

	if got := cache.peekOrWaitSize(t.Context(), []string{song.ArtworkURL}, "jpg", "1400x1400", time.Second); got != len(smallEmbedBytes) {
		t.Fatalf("prefetched embedded cover size = %d, want %d", got, len(smallEmbedBytes))
	}

	albumDir := t.TempDir()
	if err := d.saveAlbumCover(t.Context(), song, albumDir, false); err != nil {
		t.Fatalf("saveAlbumCover: %v", err)
	}
	saved, err := os.ReadFile(filepath.Join(albumDir, "cover.png"))
	if err != nil {
		t.Fatalf("read saved standalone cover.png: %v", err)
	}
	if !bytes.Equal(saved, largeStandaloneBytes) {
		t.Fatalf("saved cover.png bytes len = %d, want %d", len(saved), len(largeStandaloneBytes))
	}

	// Track embedded cover fetch must hit the cached 1400x1400 JPEG without a
	// second upstream request even after the 4 KiB standalone PNG was saved.
	res := fetchCoverAsync(t.Context(), d.backend(), cfg, song, applemusic.TypeAlbum, 1, nil)
	if res.err != nil {
		t.Fatalf("fetchCoverAsync: %v", res.err)
	}
	if !bytes.Equal(res.data, smallEmbedBytes) {
		t.Fatalf("embedded cover bytes len = %d, want %d", len(res.data), len(smallEmbedBytes))
	}

	mu.Lock()
	defer mu.Unlock()
	embedCount, standaloneCount := 0, 0
	for _, r := range requests {
		switch r {
		case "jpg:1400x1400":
			embedCount++
		case "png:5000x5000":
			standaloneCount++
		}
	}
	if embedCount != 1 || standaloneCount != 1 {
		t.Fatalf("upstream cover requests = %v, want 1 embedded (jpg:1400x1400) and 1 standalone (png:5000x5000)", requests)
	}

	// Concurrent uncached standalone fetches to distinct directories still coalesce
	// in flight into a single upstream request without polluting the LRU.
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	var inflightCalls atomic.Int32
	dedupCatalog, _ := coverCatalog(func(ctx context.Context, _, _, _ string) ([]byte, error) {
		if inflightCalls.Add(1) == 1 {
			started <- struct{}{}
		}
		select {
		case <-release:
			return largeStandaloneBytes, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	dedupCache := newCoverCacheWithLimit(dedupCatalog, 2048)
	d2 := newTestDownloader(&Downloader{cfg: cfg, catalog: dedupCatalog, covers: dedupCache})
	dirA, dirB := t.TempDir(), t.TempDir()
	errCh := make(chan error, 2)
	go func() { errCh <- d2.saveAlbumCover(t.Context(), song, dirA, false) }()
	<-started
	go func() { errCh <- d2.saveAlbumCover(t.Context(), song, dirB, false) }()
	waitKey := coverCacheKey{url: song.ArtworkURL, format: "png", size: "5000x5000"}
	deadline := time.Now().Add(2 * time.Second)
	for {
		dedupCache.mu.Lock()
		pending := dedupCache.results[waitKey]
		waiters := 0
		if pending != nil {
			waiters = pending.waiters
		}
		dedupCache.mu.Unlock()
		if waiters >= 2 {
			break
		}
		if time.Now().After(deadline) {
			close(release)
			t.Fatalf("timed out waiting for second saveAlbumCover to coalesce (waiters=%d)", waiters)
		}
		time.Sleep(1 * time.Millisecond)
	}
	close(release)
	for range 2 {
		if err := <-errCh; err != nil {
			t.Fatalf("concurrent saveAlbumCover: %v", err)
		}
	}
	if got := inflightCalls.Load(); got != 1 {
		t.Fatalf("concurrent uncached standalone calls = %d, want 1", got)
	}
	dedupCache.mu.Lock()
	remaining := len(dedupCache.results)
	dedupCache.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("uncached standalone entry left %d entries in coverCache, want 0", remaining)
	}
}

func TestStandaloneArtistAndPlaylistCoversSkipLRUWithoutEvictingAlbumCover(t *testing.T) {
	t.Parallel()
	albumBytes := bytes.Repeat([]byte("A"), 1200)
	artistBytes := bytes.Repeat([]byte("R"), 1500)
	playlistBytes := bytes.Repeat([]byte("P"), 1500)

	var albumFetches, artistFetches, playlistFetches atomic.Int32
	catalog, _ := coverCatalog(func(_ context.Context, url, _, _ string) ([]byte, error) {
		switch url {
		case "https://art.test/album.png":
			albumFetches.Add(1)
			return albumBytes, nil
		case "https://art.test/artist.png":
			artistFetches.Add(1)
			return artistBytes, nil
		case "https://art.test/playlist.png":
			playlistFetches.Add(1)
			return playlistBytes, nil
		default:
			return nil, errors.New("unexpected url " + url)
		}
	})

	cfg := config.Default()
	cfg.Download.CoverFormat = "png"
	cfg.Download.CoverSize = "5000x5000"
	cfg.Download.EmbedCover = true
	// Leave EmbedCoverFormat/Size empty so standalone and embedded specs match.
	cfg.Download.SaveAlbumCover = true
	cfg.Download.SaveArtistCover = true
	cfg.Download.SavePlaylistCover = true

	// Tight 2 KiB cap: fits the 1200 B album cover, while caching either 1500 B
	// artist or playlist cover would evict it.
	cache := newCoverCacheWithLimit(catalog, 2048)
	d := newTestDownloader(&Downloader{cfg: cfg, catalog: catalog, covers: cache})

	song := applemusic.Song{
		ID:                    "1",
		ArtworkURL:            "https://art.test/album.png",
		AlbumArtworkURL:       "https://art.test/album.png",
		AlbumArtistID:         "artist-1",
		AlbumArtistArtworkURL: "https://art.test/artist.png",
	}

	if _, err := d.fetchCover(t.Context(), []string{song.ArtworkURL}, "png", "5000x5000"); err != nil {
		t.Fatalf("warm album cover: %v", err)
	}
	if err := d.saveArtistCover(t.Context(), song, "cn", t.TempDir(), false); err != nil {
		t.Fatalf("saveArtistCover: %v", err)
	}
	if err := d.savePlaylistCover(t.Context(), "https://art.test/playlist.png", t.TempDir(), false); err != nil {
		t.Fatalf("savePlaylistCover: %v", err)
	}

	// Album cover must still be cached (no second upstream fetch).
	got, err := d.fetchCover(t.Context(), []string{song.ArtworkURL}, "png", "5000x5000")
	if err != nil || !bytes.Equal(got, albumBytes) {
		t.Fatalf("subsequent album fetch = (%d bytes, %v)", len(got), err)
	}
	if albumFetches.Load() != 1 || artistFetches.Load() != 1 || playlistFetches.Load() != 1 {
		t.Fatalf("fetches album=%d artist=%d playlist=%d, want 1 each", albumFetches.Load(), artistFetches.Load(), playlistFetches.Load())
	}
}

func TestCoverCacheOversizedSingleImagePreservesExistingLRUAndCompactsCapacity(t *testing.T) {
	t.Parallel()
	// Return a slice with large excess backing capacity (simulating bytes.Buffer growth).
	smallBacking := make([]byte, 512, 4096)
	for i := range smallBacking {
		smallBacking[i] = 'S'
	}
	oversized := bytes.Repeat([]byte("O"), 3000)

	var smallCalls, bigCalls atomic.Int32
	catalog, _ := coverCatalog(func(_ context.Context, url, _, _ string) ([]byte, error) {
		if url == "https://art.test/small.png" {
			smallCalls.Add(1)
			return smallBacking, nil
		}
		bigCalls.Add(1)
		return oversized, nil
	})

	cache := newCoverCacheWithLimit(catalog, 2048)
	gotSmall, err := cache.fetch(t.Context(), []string{"https://art.test/small.png"}, "png", "5000x5000")
	if err != nil || !bytes.Equal(gotSmall, smallBacking) {
		t.Fatalf("small fetch = (%d bytes, %v)", len(gotSmall), err)
	}
	if cap(gotSmall) != len(gotSmall) {
		t.Fatalf("cached slice cap = %d, want compacted cap == len (%d)", cap(gotSmall), len(gotSmall))
	}

	// Oversized image (> 2048 B maxBytes) must return normally without evicting small.png.
	gotBig, err := cache.fetch(t.Context(), []string{"https://art.test/big.png"}, "png", "5000x5000")
	if err != nil || !bytes.Equal(gotBig, oversized) {
		t.Fatalf("oversized fetch = (%d bytes, %v)", len(gotBig), err)
	}

	// small.png must still be served from LRU.
	gotSmallAgain, err := cache.fetch(t.Context(), []string{"https://art.test/small.png"}, "png", "5000x5000")
	if err != nil || !bytes.Equal(gotSmallAgain, smallBacking) {
		t.Fatalf("second small fetch = (%d bytes, %v)", len(gotSmallAgain), err)
	}
	if smallCalls.Load() != 1 {
		t.Fatalf("small.png fetched %d times, want 1 (oversized cover must not flush LRU)", smallCalls.Load())
	}
	if bigCalls.Load() != 1 {
		t.Fatalf("big.png fetched %d times, want 1", bigCalls.Load())
	}
}

func TestCoverCachePrefetchEarlyCancelDoesNotStrandJoinedWaiter(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	catalog, _ := coverCatalog(func(ctx context.Context, _, _, _ string) ([]byte, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return []byte("prefetched-cover"), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})

	cfg := config.Default()
	cfg.Download.EmbedCover = true
	cfg.Download.CoverFormat = "png"
	cfg.Download.CoverSize = "5000x5000"
	cache := newCoverCacheWithLimit(catalog, 64<<10)
	d := newTestDownloader(&Downloader{cfg: cfg, catalog: catalog, covers: cache})

	song := applemusic.Song{ID: "1", ArtworkURL: "https://art.test/early-cancel.png"}
	prefetchCtx, cancelPrefetch := context.WithCancel(t.Context())
	stop := d.prefetchEmbeddedCoversForTracks(prefetchCtx, applemusic.TypeAlbum, []applemusic.Song{song}, "")

	// Track joins the registered pending cover, then prefetch cancels immediately.
	trackDone := make(chan []byte, 1)
	trackErr := make(chan error, 1)
	go func() {
		data, err := d.fetchCover(t.Context(), []string{song.ArtworkURL}, "png", "5000x5000")
		trackDone <- data
		trackErr <- err
	}()

	key := coverCacheKey{url: song.ArtworkURL, format: "png", size: "5000x5000"}
	deadline := time.Now().Add(2 * time.Second)
	for {
		cache.mu.Lock()
		p := cache.results[key]
		w := 0
		if p != nil {
			w = p.waiters
		}
		cache.mu.Unlock()
		if w >= 2 {
			break
		}
		if time.Now().After(deadline) {
			close(release)
			t.Fatalf("timed out waiting for track to join pending prefetch (waiters=%d)", w)
		}
		time.Sleep(time.Millisecond)
	}

	cancelPrefetch()
	stop()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("runFetch never started for registered prefetch entry")
	}
	close(release)

	select {
	case err := <-trackErr:
		if err != nil {
			t.Fatalf("joined track fetchCover error = %v", err)
		}
		data := <-trackDone
		if string(data) != "prefetched-cover" {
			t.Fatalf("joined track cover = %q, want prefetched-cover", data)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("joined track hung after prefetch cancelled early")
	}
}

func TestOneOffLibraryJobDetachesSlowStandaloneCover(t *testing.T) {
	t.Parallel()
	coverStarted := make(chan struct{})
	releaseCover := make(chan struct{})
	song := applemusic.Song{
		ID: "song-1", Name: "Alone Again", ArtistName: "The Weeknd",
		AlbumID: "alb-1", AlbumName: "After Hours", AlbumArtist: "The Weeknd",
		AlbumArtistID: "art-1", TrackNumber: 1, DiscNumber: 1,
		ArtworkURL:            "https://art.test/album/{w}x{h}bb.jpg",
		AlbumArtworkURL:       "https://art.test/album/{w}x{h}bb.jpg",
		AlbumArtistArtworkURL: "https://art.test/artist/{w}x{h}bb.jpg",
	}
	catalog := fakeDownloaderCatalog{
		albums: map[string]applemusic.Collection{
			"alb-1": {
				ID: "alb-1", Name: "After Hours", Artist: "The Weeknd", ArtistID: "art-1",
				ArtworkURL: "https://art.test/album/{w}x{h}bb.jpg",
				Tracks:     []applemusic.Song{song},
			},
		},
		cover: func(ctx context.Context, url, _, _ string) ([]byte, error) {
			if url == "https://art.test/artist/{w}x{h}bb.jpg" {
				select {
				case <-coverStarted:
				default:
					close(coverStarted)
				}
				select {
				case <-releaseCover:
					return []byte("artist-bytes"), nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return []byte("album-bytes"), nil
		},
	}

	cfg := config.Default()
	cfg.Download.DownloadsDir = t.TempDir()
	cfg.Download.TempDir = t.TempDir()
	cfg.Download.SaveAlbumCover = true
	cfg.Download.SaveArtistCover = true
	cfg.Download.EmbedCover = false
	cfg.Catalog.MotionArtworkEnabled = false

	d := newTestDownloader(&Downloader{
		cfg:                  cfg,
		catalog:              catalog,
		wrapper:              &fakeDownloaderWrapper{status: wrapper.Status{Ready: true, LoggedIn: true, Regions: []string{"jp"}}},
		background:           &sync.WaitGroup{},
		standaloneCoverGrace: 30 * time.Millisecond,
	})
	d.standaloneCoverState = newStandaloneCoverState()

	// Pre-create the track file at its placement path so early skip adopts it
	// immediately and any delay can only come from standalone covers.
	resolved := albumCollection(catalog.albums["alb-1"])
	targets := d.trackTargets(applemusic.ParsedURL{Type: applemusic.TypeAlbum, Storefront: "jp", ID: "alb-1"}, resolved)
	outPath, ok := targets[0].earlySkipPath(cfg, song)
	if !ok {
		t.Fatal("expected earlySkipPath for library album track")
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outPath, []byte("existing-audio"), 0o644); err != nil {
		t.Fatal(err)
	}

	job := domain.Job{
		ID:           "job-oneoff-cover",
		Input:        "https://music.apple.com/jp/album/alb-1",
		CanonicalKey: "album:jp:alb-1",
		Storefront:   "jp",
	}
	start := time.Now()
	if err := d.processJob(t.Context(), job, &recordingReporter{}); err != nil {
		t.Fatalf("processJob() error = %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("one-off library processJob() blocked for %v on slow standalone cover", elapsed)
	}
	<-coverStarted
	close(releaseCover)

	waitCtx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := d.Wait(waitCtx); err != nil {
		t.Fatalf("Downloader.Wait() error = %v", err)
	}
	_, artistDir := targets[0].coverDirs(cfg, song)
	if data, err := os.ReadFile(filepath.Join(artistDir, "artist.jpg")); err != nil || string(data) != "artist-bytes" {
		t.Fatalf("detached artist.jpg = (%q, %v), want (artist-bytes, nil)", string(data), err)
	}
}

type coverWaitTestMedia struct {
	simulatedMedia
	fetchCover func(ctx context.Context, urls []string, format, size string) ([]byte, error)
}

func (m coverWaitTestMedia) coverArt(ctx context.Context, urls []string, format, size string) ([]byte, error) {
	return m.fetchCover(ctx, urls, format, size)
}

func (m coverWaitTestMedia) fetch(_ context.Context, req fetchRequest, _ transferProgress) (encryptedMedia, error) {
	return encryptedMedia{codec: req.codec, size: req.estimatedBytes}, nil
}

func (m coverWaitTestMedia) decrypt(_ context.Context, _ decryptRequest, hooks decryptHooks) error {
	if hooks.ready != nil {
		hooks.ready()
	}
	if hooks.afterInput != nil {
		hooks.afterInput()
	}
	return nil
}

func (coverWaitTestMedia) verify(context.Context, stagedFile) error { return nil }
func (coverWaitTestMedia) tag(context.Context, stagedFile, applemusic.Song, string, []byte) error {
	return nil
}

// End-to-end regression test: six tracks from Album A parked in awaitEnrich
// waiting on a slow embedded cover must not trip diskPressure or stall an
// unrelated Album B download sharing the same Downloader pools.
func TestTrackCoverWaitDoesNotStallOtherAlbumDownloads(t *testing.T) {
	t.Parallel()
	const slowCoverURL = "https://art.test/slow-album/{w}x{h}bb.jpg"
	const fastCoverURL = "https://art.test/fast-album/{w}x{h}bb.jpg"

	releaseSlow := make(chan struct{})
	cfg := simulateConfig(t)
	cfg.Download.MaxParallelDownloads = 4
	cfg.Download.EmbedCover = true
	cfg.Download.EmbedLyrics = false
	cfg.Download.SaveAlbumCover = false
	cfg.Download.SaveArtistCover = false
	cfg.Download.MaxAttempts = 1
	cfg.Download.QualityPriority = []string{"aac"}

	catalog, _ := coverCatalog(func(ctx context.Context, url, _, _ string) ([]byte, error) {
		if url == slowCoverURL {
			select {
			case <-releaseSlow:
				return []byte("slow-cover"), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return []byte("fast-cover"), nil
	})
	d := newTestDownloader(&Downloader{
		cfg:           cfg,
		catalog:       catalog,
		downloadLimit: limits.NewSemaphore(4),
		inFlightLimit: limits.NewSemaphore(6),
		slowStage:     slowStageThresholds{Enrich: 10 * time.Millisecond},
	})
	d.disk = newDiskPressure(d.downloadLimit, d.inFlightLimit)

	makeRun := func(jobID, songID, coverURL string, idx int) (*trackRun, *recordingReporter) {
		song := applemusic.Song{
			ID: songID, Name: "Track " + songID, ArtistName: "Artist",
			AlbumID: jobID, AlbumName: "Album " + jobID, AlbumArtist: "Artist",
			TrackNumber: idx, DiscNumber: 1, DurationInMillis: 180000,
			ArtworkURL: coverURL, ExtendedAssetURLsResolved: true,
		}
		rep := &recordingReporter{}
		run := d.newTrackRun(
			domain.Job{ID: jobID, Storefront: "us"},
			domain.JobItem{ID: "item-" + songID, JobID: jobID, AdamID: songID, Index: idx},
			song,
			trackTarget{
				storefront: "us", collectionType: applemusic.TypeAlbum,
				collectionName: song.AlbumName, collectionID: jobID, collectionIndex: idx,
				fixedPath: filepath.Join(cfg.Download.DownloadsDir, songID+".m4a"),
			},
			newTrackMetadataResolver(d, "us"),
			rep,
		)
		run.standaloneCoversHandled = true
		run.media = coverWaitTestMedia{
			simulatedMedia: simulatedMedia{cfg: cfg, outputs: d.simulatedOutputs},
			fetchCover:     d.fetchCover,
		}
		return run, rep
	}

	const slowTracks = 6
	slowReps := make([]*recordingReporter, slowTracks)
	var slowWG sync.WaitGroup
	for i := range slowTracks {
		run, rep := makeRun("job-slow", fmt.Sprintf("slow-%d", i+1), slowCoverURL, i+1)
		slowReps[i] = rep
		slowWG.Add(1)
		go func() {
			defer slowWG.Done()
			if err := run.run(t.Context()); err != nil {
				t.Errorf("slow track %s failed: %v", run.item.AdamID, err)
			}
		}()
	}

	// Wait until all 6 Album A tracks are parked in awaitEnrich (WaitCoverWait).
	deadline := time.Now().Add(5 * time.Second)
	for {
		waiting := 0
		for _, rep := range slowReps {
			rep.mu.Lock()
			for _, it := range rep.items {
				if it.WaitNotice != nil && it.WaitNotice.Code == domain.WaitCoverWait {
					waiting++
					break
				}
			}
			rep.mu.Unlock()
		}
		if waiting == slowTracks {
			break
		}
		if time.Now().After(deadline) {
			close(releaseSlow)
			slowWG.Wait()
			t.Fatalf("only %d/%d tracks reached WaitCoverWait", waiting, slowTracks)
		}
		time.Sleep(10 * time.Millisecond)
	}

	if snap := d.PressureSnapshot().Disk; snap.Pressured || snap.Downloads != 4 || snap.Post != 0 {
		close(releaseSlow)
		slowWG.Wait()
		t.Fatalf("cover-waiting tracks tripped diskPressure: %+v", snap)
	}

	// While all 6 Album A tracks remain blocked on their slow cover, Album B
	// must download and finish immediately without stalling.
	fastRun, _ := makeRun("job-fast", "fast-1", fastCoverURL, 1)
	fastCtx, cancelFast := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancelFast()
	if err := fastRun.run(fastCtx); err != nil {
		close(releaseSlow)
		slowWG.Wait()
		t.Fatalf("unrelated Album B track stalled while Album A waited on cover: %v", err)
	}
	if fastRun.item.Status != domain.ItemCompleted {
		close(releaseSlow)
		slowWG.Wait()
		t.Fatalf("Album B status = %q, want completed", fastRun.item.Status)
	}

	close(releaseSlow)
	slowWG.Wait()
	if snap := d.PressureSnapshot().Disk; snap.Post != 0 || d.downloadLimit.Load() != 0 || d.inFlightLimit.Load() != 0 {
		t.Fatalf("leaked permits after drain: disk=%+v dl=%d flight=%d", snap, d.downloadLimit.Load(), d.inFlightLimit.Load())
	}
}
