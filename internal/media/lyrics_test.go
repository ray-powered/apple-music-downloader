package media

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"amdl/internal/applemusic"
	"amdl/internal/config"
	"amdl/internal/domain"
	"amdl/internal/wrapper"
	amlyrics "github.com/SyngUp/amcore-hiro-go/lyrics"
)

// TTML-to-LRC conversion and sidecar filtering are tested in amcore-go/lyrics.
// This test covers amdl-owned fetchLyricsDocument fallback (syllable=true 404 ->
// syllable=false) and non-retryable lyricsNotFoundError handling.
func TestFetchLyricsAsksForPlainTextOnceAfterAWordTimedMiss(t *testing.T) {
	t.Parallel()
	notFound := &wrapper.ReplyError{Code: http.StatusNotFound, Body: "lyrics not found"}
	cases := []struct {
		name  string
		plain string
		want  domain.LyricsStatus
	}{
		{name: "plain text", plain: "first line\nsecond line", want: domain.LyricsFetched},
		{name: "no lyrics", want: domain.LyricsFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var syllables []bool
				cfg := realEnrichAACLCConfig(t)
				cfg.Download.MaxAttempts = 3
				cfg.Download.EmbedCover = false
				downloader := newTestDownloader(&Downloader{
					cfg:     cfg,
					catalog: fakeDownloaderCatalog{song: applemusic.Song{ID: "song-1", Name: "One", HasLyrics: true}},
					wrapper: fakeDownloaderWrapper{lyricsFor: func(opts wrapper.LyricsRequestOptions) (string, error) {
						syllables = append(syllables, opts.Syllable)
						if opts.Syllable || tc.plain == "" {
							return "", notFound
						}
						return tc.plain, nil
					}},
				})
				reporter := &recordingReporter{}
				item := domain.JobItem{ID: "item-1", JobID: "job-1", AdamID: "song-1"}
				if err := downloader.processTrackWithRealEnrich(context.Background(), domain.Job{ID: "job-1"}, item, applemusic.Song{ID: "song-1"}, "cn", applemusic.TypeAlbum, "Album", "album-1", 1, reporter); err != nil {
					t.Fatalf("processTrackWithRealEnrich = %v, want track to complete", err)
				}
				if want := []bool{true, false}; !slices.Equal(syllables, want) {
					t.Fatalf("requests by syllable = %v, want %v", syllables, want)
				}
				last := reporter.items[len(reporter.items)-1]
				if last.Status != domain.ItemCompleted || last.LyricsStatus != tc.want {
					t.Fatalf("status=%s lyrics_status=%q, want completed / %q", last.Status, last.LyricsStatus, tc.want)
				}
			})
		})
	}
}

// Compare the routed outputs with amcore's renderer, leaving the details of
// timestamp formatting and TTML parsing to its own tests.
const splitLyricsDoc = `<tt xmlns:itunes="http://music.apple.com/lyric-ttml-internal" itunes:timing="Word">
<head><metadata><iTunesMetadata>
<translations><translation><text for="L1">Rain</text></translation></translations>
<transliterations><transliteration><text for="L1">ame</text></transliteration></transliterations>
</iTunesMetadata></metadata></head>
<body><div><p begin="1" end="2" itunes:key="L1"><span begin="1" end="2">雨</span></p></div></body></tt>`

func TestLyricsFileOverrides(t *testing.T) {
	t.Parallel()
	tag := amlyrics.LRCOptions{Translation: true}
	for _, tc := range []struct {
		name, timing, extras string
		fileOnly             bool
		want                 amlyrics.LRCOptions
	}{
		{"legacy defaults", "", "", false, tag},
		{"timing only", "word", "", false, amlyrics.LRCOptions{WordTiming: true, Translation: true}},
		{"omit extras", "", "none", false, amlyrics.LRCOptions{}},
		{"replace extras", "", "pronunciation", false, amlyrics.LRCOptions{Pronunciation: true}},
		{"both overrides", "word", "both", false, amlyrics.LRCOptions{WordTiming: true, Translation: true, Pronunciation: true}},
		{"file alone", "word", "pronunciation", true, amlyrics.LRCOptions{WordTiming: true, Pronunciation: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Default()
			cfg.Download.EmbedLyrics = !tc.fileOnly
			cfg.Download.LyricsFiles = []string{"lrc", "ttml"}
			cfg.Download.LyricsExtras = []string{"translation"}
			cfg.Download.LyricsFileTiming = tc.timing
			cfg.Download.LyricsFileExtras = tc.extras
			calls := 0
			d := newTestDownloader(&Downloader{cfg: cfg, wrapper: fakeDownloaderWrapper{lyricsFor: func(wrapper.LyricsRequestOptions) (string, error) {
				calls++
				return splitLyricsDoc, nil
			}}})
			res := fetchLyricsAsync(t.Context(), realMedia{d: d}, cfg, applemusic.Song{ID: "1", HasLyrics: true}, 1)
			if calls != 1 || res.status != domain.LyricsFetched {
				t.Fatalf("fetches=%d status=%v err=%v", calls, res.status, res.err)
			}
			wantFile, err := amlyrics.ToLRC(splitLyricsDoc, tc.want)
			if err != nil {
				t.Fatal(err)
			}
			wantTag, err := amlyrics.ToLRC(splitLyricsDoc, tag)
			if err != nil {
				t.Fatal(err)
			}
			if tc.fileOnly {
				wantTag = ""
			}
			if res.lyrics.embedded != wantTag || res.lyrics.sidecar("lrc") != wantFile || res.lyrics.sidecar("ttml") != splitLyricsDoc {
				t.Fatalf("tag=%q file=%q, want %q and %q with original TTML", res.lyrics.embedded, res.lyrics.lrc, wantTag, wantFile)
			}
		})
	}
}

type lyricsRefreshMedia struct {
	realMedia
	rewritten string
}

func (m *lyricsRefreshMedia) rewriteLyrics(_ context.Context, _ string, text string) (bool, error) {
	m.rewritten = text
	return true, nil
}

func TestRefreshLyricsSeparatesTagAndFile(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Download.LyricsFiles = []string{"lrc"}
	cfg.Download.LyricsTiming = "word"
	cfg.Download.LyricsFileTiming = "line"
	cfg.Download.LyricsFileExtras = "translation"
	d := newTestDownloader(&Downloader{cfg: cfg, wrapper: fakeDownloaderWrapper{lyrics: splitLyricsDoc}})
	m := &lyricsRefreshMedia{realMedia: realMedia{d: d}}
	r := trackRun{d: d, media: m, reporter: &recordingReporter{}, song: applemusic.Song{ID: "1", HasLyrics: true}}
	if err := r.fetchLyrics(t.Context()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "song.m4a")
	if err := r.writeLyrics(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile(lyricsSidecarPath(path, "lrc"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.rewritten, "<") || strings.Contains(m.rewritten, "Rain") || strings.Contains(string(file), "<") || !strings.Contains(string(file), "Rain") {
		t.Fatalf("refresh wrote tag=%q and file=%q, want word timing only in tag and translation only in file", m.rewritten, file)
	}
}
