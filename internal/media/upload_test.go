package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/SyngUp/amcore-hiro-go/ampapi"
	ammp4 "github.com/SyngUp/amcore-hiro-go/mp4"

	"amdl/internal/applemusic"
	"amdl/internal/config"
	"amdl/internal/domain"
	"amdl/internal/jobs"
	"amdl/internal/usertoken"
)

type uploadFakeCatalog struct {
	fakeDownloaderCatalog
	libSongs     map[string]applemusic.Song
	libAlbums    map[string]applemusic.Collection
	libPlaylists map[string]applemusic.Collection
	assets       map[string]applemusic.UploadAssetInfo
	assetErr     map[string]error
}

func (f *uploadFakeCatalog) LibrarySongMetadata(_ context.Context, _, id string) (applemusic.Song, error) {
	if s, ok := f.libSongs[id]; ok {
		return s, nil
	}
	return applemusic.Song{}, &ampapi.RequestError{StatusCode: http.StatusNotFound, Path: "/v1/me/library/songs/" + id}
}

func (f *uploadFakeCatalog) LibraryAlbum(_ context.Context, _, id string) (applemusic.Collection, error) {
	if a, ok := f.libAlbums[id]; ok {
		return a, nil
	}
	return applemusic.Collection{}, &ampapi.RequestError{StatusCode: http.StatusNotFound, Path: "/v1/me/library/albums/" + id}
}

func (f *uploadFakeCatalog) LibraryPlaylist(_ context.Context, _, id string) (applemusic.Collection, error) {
	if p, ok := f.libPlaylists[id]; ok {
		return p, nil
	}
	return applemusic.Collection{}, &ampapi.RequestError{StatusCode: http.StatusNotFound, Path: "/v1/me/library/playlists/" + id}
}

func (f *uploadFakeCatalog) UploadAssetInfo(_ context.Context, _, id string) (applemusic.UploadAssetInfo, error) {
	if err := f.assetErr[id]; err != nil {
		return applemusic.UploadAssetInfo{}, err
	}
	if info, ok := f.assets[id]; ok {
		return info, nil
	}
	return applemusic.UploadAssetInfo{}, ampapi.PlaybackError{Endpoint: "webPlayback", FailureType: "3077", CustomerMessage: "not available"}
}

func minimalMP3Bytes() []byte {
	// Valid ID3v2 header (10 bytes) + MPEG1 Layer3 128kbps 44.1kHz frame sync.
	out := make([]byte, 0, 512)
	out = append(out, 'I', 'D', '3', 3, 0, 0, 0, 0, 0, 0)
	frame := make([]byte, 417)
	frame[0] = 0xFF
	frame[1] = 0xFB
	frame[2] = 0x90
	frame[3] = 0x00
	return append(out, frame...)
}

func minimalFLACBytes() []byte {
	// Valid fLaC magic + STREAMINFO block (16-bit, 44.1kHz, 2ch, 16000 samples).
	var buf bytes.Buffer
	buf.WriteString("fLaC")
	buf.Write([]byte{0x80, 0x00, 0x00, 0x22}) // last metadata block, STREAMINFO, len=34
	var si [34]byte
	binary.BigEndian.PutUint16(si[0:2], 4096)
	binary.BigEndian.PutUint16(si[2:4], 4096)
	// sampleRate=44100 (20 bits), channels-1=1 (3 bits), bps-1=15 (5 bits), totalSamples=16000 (36 bits)
	val := (uint64(44100) << 44) | (uint64(1) << 41) | (uint64(15) << 36) | uint64(16000)
	binary.BigEndian.PutUint64(si[10:18], val)
	buf.Write(si[:])
	return buf.Bytes()
}

func TestCancelledMP3TagReplacementPreservesSource(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "track.mp3")
	source := minimalMP3Bytes()
	if err := os.WriteFile(path, source, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := writeMP3Tags(ctx, path, applemusic.Song{Name: "Test"}, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("writeMP3Tags returned %v, want context.Canceled", err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, source) {
		t.Fatalf("source changed after cancellation (read error %v)", err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatalf("tagging left temporary files: %v, %v", files, err)
	}
}

func TestUploadedTrackDownloadFormatsAndTags(t *testing.T) {
	t.Parallel()

	alacBytes := buildMinimalSingleTrackALACMP4(4096, 16, 2, 44100, [][]byte{{0x20, 0x00, 0x00, 0x00}})
	mp3Bytes := minimalMP3Bytes()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/alac.m4a":
			w.Header().Set("Content-Type", "audio/x-m4a")
			_, _ = w.Write(alacBytes)
		case "/track.mp3":
			w.Header().Set("Content-Type", "audio/x-m4a")
			_, _ = w.Write(mp3Bytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dlDir := t.TempDir()
	tmpDir := t.TempDir()
	cfg := config.Default()
	cfg.Download.DownloadsDir = dlDir
	cfg.Download.TempDir = tmpDir
	cfg.Download.CheckIntegrity = false
	cfg.Download.EmbedCover = false
	cfg.Download.EmbedLyrics = false
	cfg.Download.SaveAlbumCover = false
	cfg.Download.SaveArtistCover = false
	cfg.Download.ReplayGain = config.ReplayGainOff

	cfgStore := config.NewStore(cfg)
	tokens := usertoken.New()
	defer tokens.Close()
	if err := tokens.LoadManual(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := tokens.SetManual(tokens.DefaultAccount(), strings.Repeat("A", 32), usertoken.ManualOverride); err != nil {
		t.Fatal(err)
	}

	cat := &uploadFakeCatalog{
		libSongs: map[string]applemusic.Song{
			"i.alac1": {ID: "i.alac1", Name: "ALAC Upload", ArtistName: "Indie", AlbumName: "Uploads", AlbumID: "l.alb1", TrackNumber: 1, DiscNumber: 1, DurationInMillis: 16000},
			"i.mp31":  {ID: "i.mp31", Name: "MP3 Upload", ArtistName: "Indie", AlbumName: "Uploads", AlbumID: "l.alb1", TrackNumber: 2, DiscNumber: 1, DurationInMillis: 16000},
		},
		libAlbums: map[string]applemusic.Collection{
			"l.alb1": {
				ID: "l.alb1", Name: "Uploads", Artist: "Indie", TrackCount: 3,
				Tracks: []applemusic.Song{
					{ID: "i.alac1", Name: "ALAC Upload", ArtistName: "Indie", AlbumName: "Uploads", AlbumID: "l.alb1", TrackNumber: 1, DiscNumber: 1, DurationInMillis: 16000, ExtendedAssetURLsResolved: true},
					{ID: "i.mp31", Name: "MP3 Upload", ArtistName: "Indie", AlbumName: "Uploads", AlbumID: "l.alb1", TrackNumber: 2, DiscNumber: 1, DurationInMillis: 16000, ExtendedAssetURLsResolved: true},
					{ID: "i.gone1", Name: "Withdrawn", ArtistName: "Indie", AlbumName: "Uploads", AlbumID: "l.alb1", TrackNumber: 3, DiscNumber: 1, DurationInMillis: 16000, ExtendedAssetURLsResolved: true},
				},
			},
		},
		assets: map[string]applemusic.UploadAssetInfo{
			"i.alac1": {URL: srv.URL + "/alac.m4a", FileExtension: "m4a", Name: "ALAC Upload", ArtistName: "Indie", AlbumName: "Uploads", AlbumArtist: "Indie", Genre: "Electronic", Year: 2026, TrackNumber: 1, TrackCount: 3, DurationMS: 16000, BitRate: 256000, SampleRate: 44100},
			"i.mp31":  {URL: srv.URL + "/track.mp3", FileExtension: "m4a", Name: "MP3 Upload", ArtistName: "Indie", AlbumName: "Uploads", AlbumArtist: "Indie", TrackNumber: 2, TrackCount: 3, DurationMS: 16000, BitRate: 320000, SampleRate: 44100},
		},
		assetErr: map[string]error{
			"i.gone1": ampapi.PlaybackError{Endpoint: "webPlayback", FailureType: "3077", CustomerMessage: "not available"},
		},
	}

	d := NewDownloaderFrom(cfgStore, tokens, cat, nil, nil)
	d.SetHTTPClient(srv.Client())

	// 1. SongAlbumID resolves i.* via LibrarySongMetadata instead of catalog.
	albumID, err := d.SongAlbumID(t.Context(), "jp", "i.alac1")
	if err != nil || albumID != "l.alb1" {
		t.Fatalf("SongAlbumID(i.alac1) = %q, %v; want l.alb1", albumID, err)
	}

	// 2. Download uploaded ALAC M4A: probes real ALAC codec and writes tags.
	album := cat.libAlbums["l.alb1"]
	placements := albumPlacements(album)
	rep := &recordingReporter{}
	job := domain.Job{ID: "job-up-1", Type: "album", Storefront: "jp"}

	alacRun := d.newTrackRun(job, domain.JobItem{ID: "it-1", AdamID: "i.alac1", Title: "ALAC Upload"}, album.Tracks[0],
		trackTarget{storefront: "jp", collectionType: applemusic.TypeAlbum, placement: &placements[0]},
		newTrackMetadataResolver(d, "jp"), rep)
	if err := alacRun.run(t.Context()); err != nil {
		t.Fatalf("alacRun: %v", err)
	}
	if alacRun.item.Status != domain.ItemCompleted || alacRun.item.Codec != "alac" || alacRun.item.BitDepth != 16 || alacRun.item.SampleRate != 44100 {
		t.Fatalf("alac item = %+v", alacRun.item)
	}
	if !strings.HasSuffix(alacRun.item.OutputPath, ".m4a") {
		t.Fatalf("alac output path = %q, want .m4a", alacRun.item.OutputPath)
	}
	f, err := os.Open(alacRun.item.OutputPath)
	if err != nil {
		t.Fatalf("open alac output: %v", err)
	}
	fi, _ := f.Stat()
	tags, err := ammp4.ReadTags(f, fi.Size())
	_ = f.Close()
	if err != nil {
		t.Fatalf("ReadTags: %v", err)
	}
	if tags.Title != "ALAC Upload" || tags.Artist != "Indie" || tags.Album != "Uploads" || tags.Genre != "Electronic" || tags.Date != "2026" {
		t.Fatalf("tags = %+v", tags)
	}

	// 3. Download uploaded MP3 (even when Apple metadata claimed m4a): probes real MP3, writes ID3v2.3 tags, and preserves MPEG frames.
	mp3Run := d.newTrackRun(job, domain.JobItem{ID: "it-2", AdamID: "i.mp31", Title: "MP3 Upload"}, album.Tracks[1],
		trackTarget{storefront: "jp", collectionType: applemusic.TypeAlbum, placement: &placements[1]},
		newTrackMetadataResolver(d, "jp"), rep)
	if err := mp3Run.run(t.Context()); err != nil {
		t.Fatalf("mp3Run: %v", err)
	}
	if mp3Run.item.Status != domain.ItemCompleted || mp3Run.item.Codec != "mp3" || !strings.HasSuffix(mp3Run.item.OutputPath, ".mp3") {
		t.Fatalf("mp3 item = %+v", mp3Run.item)
	}
	gotMP3, err := os.ReadFile(mp3Run.item.OutputPath)
	if err != nil {
		t.Fatalf("read mp3 output: %v", err)
	}
	if len(gotMP3) < 20 || string(gotMP3[:3]) != "ID3" || gotMP3[3] != 3 {
		t.Fatalf("mp3 missing ID3v2.3 header: len=%d head=%x", len(gotMP3), gotMP3[:min(10, len(gotMP3))])
	}
	tagLen := int(gotMP3[6]&0x7F)<<21 | int(gotMP3[7]&0x7F)<<14 | int(gotMP3[8]&0x7F)<<7 | int(gotMP3[9]&0x7F)
	tagSection := gotMP3[10 : 10+tagLen]
	for _, frameID := range []string{"TIT2", "TPE1", "TALB", "TRCK"} {
		if !bytes.Contains(tagSection, []byte(frameID)) {
			t.Fatalf("mp3 ID3v2.3 missing frame %s", frameID)
		}
	}
	// Audio frames after ID3v2.3 tag must match the original MPEG payload verbatim.
	if !bytes.Equal(gotMP3[10+tagLen:], mp3Bytes[10:]) {
		t.Fatalf("mp3 MPEG audio payload modified after tagging")
	}

	// 4. Withdrawn track (3077) finishes as ItemUnavailable, not ItemFailed.
	goneRun := d.newTrackRun(job, domain.JobItem{ID: "it-3", AdamID: "i.gone1", Title: "Withdrawn"}, album.Tracks[2],
		trackTarget{storefront: "jp", collectionType: applemusic.TypeAlbum, placement: &placements[2]},
		newTrackMetadataResolver(d, "jp"), rep)
	_ = goneRun.run(t.Context())
	if goneRun.item.Status != domain.ItemUnavailable {
		t.Fatalf("withdrawn status = %q, want unavailable", goneRun.item.Status)
	}

	// 5. Probe FLAC bytes detection.
	flacPath := filepath.Join(t.TempDir(), "test.bin")
	if err := os.WriteFile(flacPath, minimalFLACBytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	probed, err := probeUploadedFile(flacPath, int64(len(minimalFLACBytes())), applemusic.UploadAssetInfo{FileExtension: "m4a"}, 16000)
	if err != nil || probed.codec != "flac" || probed.sampleRate != 44100 || probed.bitDepth != 16 {
		t.Fatalf("probeUploadedFile(flac) = %+v, err=%v", probed, err)
	}

	// 6. Strict MP3 validation rejects AAC ADTS (0xFF 0xF1) and out-of-bounds ID3v2 headers.
	adtsPath := filepath.Join(t.TempDir(), "adts.bin")
	if err := os.WriteFile(adtsPath, []byte{0xFF, 0xF1, 0x50, 0x80, 0x02, 0x00, 0xFC, 0x00}, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := probeUploadedFile(adtsPath, 8, applemusic.UploadAssetInfo{}, 1000); err == nil {
		t.Fatal("probeUploadedFile accepted AAC ADTS as MP3")
	}
	badID3Path := filepath.Join(t.TempDir(), "badid3.bin")
	// Claims 16384-byte ID3v2 tag on a 20-byte file.
	badID3 := append([]byte{'I', 'D', '3', 3, 0, 0, 0, 1, 0, 0}, make([]byte, 10)...)
	if err := os.WriteFile(badID3Path, badID3, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeMP3Tags(t.Context(), badID3Path, applemusic.Song{Name: "Bad"}, nil, nil); err == nil {
		t.Fatal("writeMP3Tags accepted out-of-bounds ID3v2 header")
	}

	// 7. Extra quality slot rejects wrong codec instead of silently committing MP3 into an alac slot.
	extraRun := d.newTrackRun(job, domain.JobItem{ID: "it-4", AdamID: "i.mp31", Title: "MP3 Extra"}, album.Tracks[1],
		trackTarget{storefront: "jp", collectionType: applemusic.TypeAlbum, placement: &placements[1], extra: true},
		newTrackMetadataResolver(d, "jp"), rep)
	extraRun.slot = &jobs.PlannedSlot{Slot: "alac", SongID: "i.mp31"}
	_ = extraRun.run(t.Context())
	if extraRun.item.Status != domain.ItemUnavailable {
		t.Fatalf("extra alac slot on MP3 status = %q, want unavailable", extraRun.item.Status)
	}

	// 8. Adopted MP3 preserves mp3 codec instead of clearing codec to empty.
	adopted := readAdoptedAudioInfo(mp3Run.item.OutputPath)
	if adopted.codec != "mp3" || adopted.entry != "mp3" || adopted.sampleRate != 44100 {
		t.Fatalf("readAdoptedAudioInfo(mp3) = %+v", adopted)
	}

	// 9. Uploaded song with zero library duration still resolves webPlayback asset instead of premature unavailable.
	zeroDurSong := album.Tracks[0]
	zeroDurSong.DurationInMillis = 0
	zeroDurSong.Uploaded = true
	if isCatalogStreamingPlaceholder(zeroDurSong) {
		t.Fatal("uploaded i.* song with zero library duration must not be treated as catalog placeholder")
	}
	withdrawnSong := applemusic.Song{ID: "i.gone1", Unavailable: true, DurationInMillis: 240000}
	if !isCatalogStreamingPlaceholder(withdrawnSong) {
		t.Fatal("explicitly Unavailable song must be treated as unavailable placeholder")
	}
}

func TestLibraryPlaylistResolutionMarksWithdrawnUnavailableAndSkipsMotionCovers(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Download.MotionCoverFiles = []string{"square"}
	cfgStore := config.NewStore(cfg)
	tokens := usertoken.New()
	defer tokens.Close()
	if err := tokens.LoadManual(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := tokens.SetManual(tokens.DefaultAccount(), strings.Repeat("A", 32), usertoken.ManualOverride); err != nil {
		t.Fatal(err)
	}

	cat := &uploadFakeCatalog{
		fakeDownloaderCatalog: fakeDownloaderCatalog{calls: &callLog{}},
		libPlaylists: map[string]applemusic.Collection{
			"p.own1": {
				ID: "p.own1", Type: applemusic.TypePlaylist, Name: "1",
				ArtworkURL: "https://store-032.blobstore.apple.com/art/image?X-Amz-Signature=abc",
				Tracks: []applemusic.Song{
					{ID: "1407165116", Name: "Catalog Song", ArtistName: "Artist A", DurationInMillis: 165820},
					{ID: "i.up1", Name: "Uploaded Song", ArtistName: "Indie", Uploaded: true, DurationInMillis: 120000},
					{ID: "i.gone1", Name: "7 Years", ArtistName: "Lukas Graham", Unavailable: true, DurationInMillis: 237000},
				},
			},
		},
	}
	d := NewDownloaderFrom(cfgStore, tokens, cat, fakeDownloaderWrapper{}, nil)

	resolved, err := d.resolveCollection(t.Context(), applemusic.ParsedURL{Storefront: "cn", Type: applemusic.TypePlaylist, ID: "p.own1"}, true)
	if err != nil {
		t.Fatalf("resolveCollection(p.own1): %v", err)
	}
	if resolved.ID != "p.own1" || resolved.Name != "1" || len(resolved.Tracks) != 3 {
		t.Fatalf("resolved = %+v", resolved)
	}

	read := playlistRead(applemusic.Collection{ID: resolved.ID, Name: resolved.Name, Tracks: resolved.Tracks}, "cn")
	if len(read.Tracks) != 3 {
		t.Fatalf("playlistRead tracks = %d, want 3", len(read.Tracks))
	}
	if read.Tracks[0].Availability != domain.Available || read.Tracks[1].Availability != domain.Available || read.Tracks[2].Availability != domain.Unavailable {
		t.Fatalf("availabilities = [%q, %q, %q], want [available, available, unavailable]",
			read.Tracks[0].Availability, read.Tracks[1].Availability, read.Tracks[2].Availability)
	}

	if err := d.savePlaylistMotionCovers(t.Context(), "cn", "p.own1", t.TempDir(), false); err != nil {
		t.Fatalf("savePlaylistMotionCovers(p.own1): %v", err)
	}
	if got := cat.calls.with("playlist_motion "); len(got) != 0 {
		t.Fatalf("library playlist must not query catalog motion artwork, got calls %v", got)
	}
}

type uploadRoundTripFunc func(*http.Request) (*http.Response, error)

func (f uploadRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestUploadedTrackUnwritableTempDirReturnsNonRetryableStorageError(t *testing.T) {
	t.Parallel()

	newUploadEnv := func(t *testing.T, tempDir string, maxAttempts int, client *http.Client) (*Downloader, applemusic.Collection, *atomic.Int32) {
		t.Helper()
		var reqCount atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reqCount.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(minimalMP3Bytes())
		}))
		t.Cleanup(srv.Close)

		cfg := config.Default()
		cfg.Download.DownloadsDir = t.TempDir()
		cfg.Download.TempDir = tempDir
		cfg.Download.MaxAttempts = maxAttempts
		cfg.Download.EmbedCover = false
		cfgStore := config.NewStore(cfg)

		tokens := usertoken.New()
		t.Cleanup(tokens.Close)
		if err := tokens.LoadManual(t.TempDir()); err != nil {
			t.Fatal(err)
		}
		if _, err := tokens.SetManual(tokens.DefaultAccount(), strings.Repeat("A", 32), usertoken.ManualOverride); err != nil {
			t.Fatal(err)
		}

		album := applemusic.Collection{
			ID: "l.alb-up-err", Type: applemusic.TypeAlbum, Name: "Uploads",
			Tracks: []applemusic.Song{
				{ID: "i.up-err-1", Name: "Uploaded Track", ArtistName: "Indie", AlbumName: "Uploads", AlbumArtist: "Indie", TrackNumber: 1, TrackCount: 1, DiscNumber: 1, DiscCount: 1, DurationInMillis: 12000, Uploaded: true},
			},
		}
		cat := &uploadFakeCatalog{
			fakeDownloaderCatalog: fakeDownloaderCatalog{calls: &callLog{}},
			assets: map[string]applemusic.UploadAssetInfo{
				"i.up-err-1": {URL: srv.URL + "/track.mp3", FileExtension: "mp3", Name: "Uploaded Track", ArtistName: "Indie", AlbumName: "Uploads", AlbumArtist: "Indie", TrackNumber: 1, TrackCount: 1, DurationMS: 12000},
			},
		}
		d := NewDownloaderFrom(cfgStore, tokens, cat, nil, nil)
		if client != nil {
			d.SetHTTPClient(client)
		} else {
			d.SetHTTPClient(srv.Client())
		}
		return d, album, &reqCount
	}

	t.Run("unwritable 0555 temp_dir stops without retry and marks NonRetryable", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("POSIX 0555 permission test requires non-root unix")
		}
		roTemp := filepath.Join(t.TempDir(), "ro-temp")
		if err := os.MkdirAll(roTemp, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(roTemp, 0o755) })

		d, album, reqCount := newUploadEnv(t, roTemp, 3, nil)
		placements := albumPlacements(album)
		rep := &recordingReporter{}
		run := d.newTrackRun(
			domain.Job{ID: "job-up-ro", Type: "album", Storefront: "jp"},
			domain.JobItem{ID: "it-up-ro", AdamID: "i.up-err-1", Title: "Uploaded Track"},
			album.Tracks[0],
			trackTarget{storefront: "jp", collectionType: applemusic.TypeAlbum, placement: &placements[0]},
			newTrackMetadataResolver(d, "jp"),
			rep,
		)
		err := run.run(t.Context())
		if err == nil {
			t.Fatal("expected error when upload temp_dir is 0555")
		}
		if !isLocalStorageFatalError(err) {
			t.Fatalf("expected isLocalStorageFatalError=true, got %v", err)
		}
		if !jobs.IsNonRetryable(err) {
			t.Fatalf("expected jobs.IsNonRetryable=true for uploaded track storage error, got %T: %v", err, err)
		}
		if got := reqCount.Load(); got != 0 {
			t.Fatalf("expected 0 blobstore HTTP fetches before preflight fails, got %d", got)
		}
	})

	t.Run("regular-file blocker in temp_dir marks NonRetryable", func(t *testing.T) {
		t.Parallel()
		blocker := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		d, album, reqCount := newUploadEnv(t, filepath.Join(blocker, "nested"), 3, nil)
		placements := albumPlacements(album)
		rep := &recordingReporter{}
		run := d.newTrackRun(
			domain.Job{ID: "job-up-file", Type: "album", Storefront: "jp"},
			domain.JobItem{ID: "it-up-file", AdamID: "i.up-err-1", Title: "Uploaded Track"},
			album.Tracks[0],
			trackTarget{storefront: "jp", collectionType: applemusic.TypeAlbum, placement: &placements[0]},
			newTrackMetadataResolver(d, "jp"),
			rep,
		)
		err := run.run(t.Context())
		if err == nil {
			t.Fatal("expected error when upload temp_dir has regular-file ancestor")
		}
		if !jobs.IsNonRetryable(err) {
			t.Fatalf("expected jobs.IsNonRetryable=true, got %T: %v", err, err)
		}
		if got := reqCount.Load(); got != 0 {
			t.Fatalf("expected 0 HTTP fetches, got %d", got)
		}
	})

	t.Run("TCP EACCES during upload download remains retryable", func(t *testing.T) {
		t.Parallel()
		netErrClient := &http.Client{
			Transport: uploadRoundTripFunc(func(*http.Request) (*http.Response, error) {
				return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.EACCES}
			}),
		}
		d, album, _ := newUploadEnv(t, t.TempDir(), 1, netErrClient)
		placements := albumPlacements(album)
		rep := &recordingReporter{}
		run := d.newTrackRun(
			domain.Job{ID: "job-up-net", Type: "album", Storefront: "jp"},
			domain.JobItem{ID: "it-up-net", AdamID: "i.up-err-1", Title: "Uploaded Track"},
			album.Tracks[0],
			trackTarget{storefront: "jp", collectionType: applemusic.TypeAlbum, placement: &placements[0]},
			newTrackMetadataResolver(d, "jp"),
			rep,
		)
		err := run.run(t.Context())
		if err == nil {
			t.Fatal("expected TCP EACCES error")
		}
		if jobs.IsNonRetryable(err) {
			t.Fatalf("TCP dial EACCES must NOT be classified as NonRetryable, got %T: %v", err, err)
		}
	})
}
