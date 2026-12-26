package ui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SyngUp/amcore-hiro-go/recognize"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	recognizeui "amdl/apps/desktop/internal/ui/recognize"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
	"amdl/internal/playerrpc"
)

func assertNoTesterDiagnostics(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("Untracked diagnostics: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("OwnedWrites diagnostics: %v", w)
	}
	if st := tt.StaticEffects(); len(st) > 0 {
		t.Errorf("StaticEffects diagnostics: %v", st)
	}
}

func testRecognizeFileDropData(t *testing.T, dir, name string) transfer.Data {
	t.Helper()
	d, err := transfer.FileData(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("transfer.FileData(%q): %v", name, err)
	}
	return d
}

func TestRecognizeScreenFlowAndMatchResult(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"POST /api/v1/recognize": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, client.RecognizeResult{
				Matched:    true,
				Storefront: "jp",
				Match: client.RecognizeMatch{
					Matched:      true,
					ShazamKey:    "660972515",
					Title:        "Idol",
					Artist:       "YOASOBI",
					Album:        "THE BOOK 3",
					ISRC:         "JPP302300157",
					AppleMusicID: "1707581765",
					OffsetSec:    61.9,
				},
				Song: &client.SearchHit{
					ID:          "1707581765",
					Type:        "song",
					Name:        "アイドル",
					ArtistName:  "YOASOBI",
					AlbumName:   "THE BOOK 3",
					AlbumID:     "1707581658",
					DurationMS:  213000,
					AudioTraits: []string{"lossless", "hi-res-lossless"},
					URL:         "https://music.apple.com/jp/album/the-book-3/1707581658?i=1707581765",
				},
			})
		},
	})
	a.PickRecognizeFile = func(done func(name string, data []byte, err string)) {
		done("clip.m4a", []byte("fake-clip-bytes"), "")
	}
	a.DecodeRecognizeAudio = func(_ context.Context, _ string, _ []byte, done func(pcm []int16, err string)) {
		pcm := make([]int16, 4*recognize.TargetSampleRate)
		for i := range pcm {
			ts := float64(i) / float64(recognize.TargetSampleRate)
			pcm[i] = int16(18000 * math.Sin(2*math.Pi*880*ts))
		}
		done(pcm, "")
	}

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	run(func() bool {
		tt.Frame()
		return a.Store.Loaded && tt.HasText(locales.NavRecognize())
	})

	if err := tt.Click(locales.NavRecognize()); err != nil {
		t.Fatalf("click sidebar Recognize: %v", err)
	}
	tt.Frame()
	if a.Screen != ScreenRecognize {
		t.Fatalf("screen = %v, want ScreenRecognize", a.Screen)
	}
	if !tt.HasText(locales.RecognizeDropTitle()) {
		t.Fatalf("expected drop title on empty Recognize screen; texts=%v", tt.Texts())
	}

	if err := tt.Click(locales.RecognizePickFile()); err != nil {
		t.Fatalf("click pick file: %v", err)
	}
	run(func() bool {
		tt.Frame()
		return a.Store.Recognize.Result != nil && tt.HasText("アイドル")
	})

	if !tt.HasText(locales.RecognizeOpenAlbum()) || !tt.HasText(locales.RecognizeHistory()) {
		t.Fatalf("expected matched actions and history; texts=%v", tt.Texts())
	}
	assertNoTesterDiagnostics(t, tt)
}

func TestRecognizeOpenAlbumCarriesMatchedStorefront(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	albumSF := make(chan string, 1)
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"POST /api/v1/recognize": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, client.RecognizeResult{
				Matched:    true,
				Storefront: "jp",
				Match: client.RecognizeMatch{
					Matched: true, Title: "Idol", Artist: "YOASOBI",
				},
				Song: &client.SearchHit{
					ID:         "1707581765",
					Type:       "song",
					Name:       "アイドル",
					ArtistName: "YOASOBI",
					AlbumName:  "THE BOOK 3",
					AlbumID:    "1707581658",
					URL:        "https://music.apple.com/jp/song/idol/1707581765",
				},
			})
		},
		"GET /api/v1/albums/1707581658": func(w http.ResponseWriter, r *http.Request) {
			select {
			case albumSF <- r.URL.Query().Get("storefront"):
			default:
			}
			testkit.Reply(w, http.StatusOK, client.Album{
				ID:         "1707581658",
				Storefront: "jp",
				Title:      "THE BOOK 3",
				ArtistName: "YOASOBI",
			})
		},
	})
	a.PickRecognizeFile = func(done func(name string, data []byte, err string)) {
		done("clip.m4a", []byte("fake-clip-bytes"), "")
	}
	a.DecodeRecognizeAudio = func(_ context.Context, _ string, _ []byte, done func(pcm []int16, err string)) {
		pcm := make([]int16, 4*recognize.TargetSampleRate)
		for i := range pcm {
			pcm[i] = int16(18000 * math.Sin(2*math.Pi*880*float64(i)/float64(recognize.TargetSampleRate)))
		}
		done(pcm, "")
	}

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	run(func() bool {
		tt.Frame()
		return a.Store.Loaded && tt.HasText(locales.NavRecognize())
	})
	if err := tt.Click(locales.NavRecognize()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(locales.RecognizePickFile()); err != nil {
		t.Fatal(err)
	}
	run(func() bool {
		tt.Frame()
		return a.Store.Recognize.Result != nil && tt.HasText(locales.RecognizeOpenAlbum())
	})
	if err := tt.Click(locales.RecognizeOpenAlbum()); err != nil {
		t.Fatalf("click OpenAlbum: %v", err)
	}
	run(func() bool {
		tt.Frame()
		return a.Screen == ScreenAlbum && a.Store.Search.Album.Storefront == "jp"
	})
	select {
	case gotSF := <-albumSF:
		if gotSF != "jp" {
			t.Fatalf("album fetch storefront = %q, want jp", gotSF)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for album fetch")
	}
	assertNoTesterDiagnostics(t, tt)
}

func TestRecognizeMicProgressiveMatchAndAutoStop(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	var probes atomic.Int32
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"POST /api/v1/recognize": func(w http.ResponseWriter, r *http.Request) {
			n := probes.Add(1)
			if n == 1 {
				testkit.Reply(w, http.StatusOK, client.RecognizeResult{Matched: false})
				return
			}
			testkit.Reply(w, http.StatusOK, client.RecognizeResult{
				Matched:    true,
				Storefront: "jp",
				Match: client.RecognizeMatch{
					Matched:      true,
					ShazamKey:    "999",
					Title:        "Gurenge",
					Artist:       "LiSA",
					ISRC:         "JPU901900905",
					AppleMusicID: "1529543135",
					OffsetSec:    48.0,
				},
				Song: &client.SearchHit{
					ID:          "1529543135",
					Type:        "song",
					Name:        "紅蓮華",
					ArtistName:  "LiSA",
					AlbumName:   "LEO-NiNE",
					AlbumID:     "1529543130",
					DurationMS:  237600,
					AudioTraits: []string{"lossless"},
				},
			})
		},
	})

	var (
		pushChunk func(pcm []int16, level float32)
		gotSource AudioCaptureSource
		stopped   atomic.Int32
	)
	a.CanCaptureSystemAudio = func() bool { return true }
	a.StartAudioCapture = func(source AudioCaptureSource, onChunk func(pcm []int16, level float32), _ func(string)) (func(), error) {
		gotSource = source
		pushChunk = onChunk
		return func() { stopped.Add(1) }, nil
	}

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	run(func() bool {
		tt.Frame()
		return a.Store.Loaded && tt.HasText(locales.NavRecognize())
	})
	if err := tt.Click(locales.NavRecognize()); err != nil {
		t.Fatalf("open Recognize: %v", err)
	}
	tt.Frame()
	// Switch to System audio source and start listening.
	if err := tt.Click(locales.RecognizeSourceSystem()); err != nil {
		t.Fatalf("select system audio source: %v", err)
	}
	tt.Frame()
	if err := tt.Click(locales.RecognizeListen()); err != nil {
		t.Fatalf("start listening: %v", err)
	}
	tt.Frame()
	if gotSource != AudioCaptureSystem {
		t.Fatalf("got source %v, want AudioCaptureSystem", gotSource)
	}
	if !a.Store.Recognize.Listening || !tt.HasText(locales.RecognizeListeningSystemTitle()) {
		t.Fatalf("expected system listening state; listening=%v texts=%v", a.Store.Recognize.Listening, tt.Texts())
	}

	tone := make([]int16, 4*recognize.TargetSampleRate)
	for i := range tone {
		ts := float64(i) / float64(recognize.TargetSampleRate)
		tone[i] = int16((0.4*math.Sin(2*math.Pi*440*ts) + 0.3*math.Sin(2*math.Pi*1200*ts)) * 20000)
	}
	pushChunk(tone, 0.72)
	run(func() bool {
		tt.Frame()
		return probes.Load() == 1 && !a.Store.Recognize.ProbeInFlight
	})
	if !a.Store.Recognize.Listening || stopped.Load() != 0 {
		t.Fatalf("capture should stay active after first miss: listening=%v stopped=%d", a.Store.Recognize.Listening, stopped.Load())
	}

	pushChunk(tone, 0.85)
	run(func() bool {
		tt.Frame()
		return a.Store.Recognize.Result != nil && a.Store.Recognize.Result.Matched && tt.HasText("紅蓮華")
	})
	if a.Store.Recognize.Listening {
		t.Fatal("listening should be false after match")
	}
	if stopped.Load() != 1 {
		t.Fatalf("expected capture stop called once on match, got %d", stopped.Load())
	}
	assertNoTesterDiagnostics(t, tt)
}

func TestRecognizeMicReleasesOnScreenLeave(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoOver(t, nil)
	var stopped atomic.Int32
	a.StartAudioCapture = func(_ AudioCaptureSource, _ func([]int16, float32), _ func(string)) (func(), error) {
		return func() { stopped.Add(1) }, nil
	}

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	run(func() bool {
		tt.Frame()
		return a.Store.Loaded && tt.HasText(locales.NavRecognize())
	})
	if err := tt.Click(locales.NavRecognize()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(locales.RecognizeListen()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.Store.Recognize.Listening {
		t.Fatal("expected listening")
	}
	if err := tt.Click(locales.NavHome()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.Store.Recognize.Listening || stopped.Load() != 1 {
		t.Fatalf("expected capture stopped on navigation away: listening=%v stopped=%d", a.Store.Recognize.Listening, stopped.Load())
	}
	assertNoTesterDiagnostics(t, tt)
}

func TestRecognizeMicPausesAndResumesPlayer(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	prefetchCh := make(chan playerrpc.ResolveRequest, 1)
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"POST /api/v1/recognize": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, client.RecognizeResult{
				Matched:    true,
				Storefront: "jp",
				Match: client.RecognizeMatch{
					Matched: true, Title: "Idol", Artist: "YOASOBI",
				},
				Song: &client.SearchHit{ID: "1707581765", Type: "song", Name: "アイドル", ArtistName: "YOASOBI"},
			})
		},
		"POST " + playerrpc.Path: func(w http.ResponseWriter, r *http.Request) {
			var call struct {
				Method string                   `json:"method"`
				Params playerrpc.ResolveRequest `json:"params"`
			}
			if err := json.NewDecoder(r.Body).Decode(&call); err == nil && call.Method == string(playerrpc.Resolve) {
				select {
				case prefetchCh <- call.Params:
				default:
				}
			}
			testkit.Reply(w, http.StatusOK, playerrpc.Reply[playerrpc.ResolveResult]{
				Method: string(playerrpc.Resolve),
				Result: playerrpc.ResolveResult{Codec: "alac"},
			})
		},
	})
	p := NewPlayback()
	p.Available.Set(true)
	var cmds []string
	p.Send = func(cmd string, _ float64) {
		cmds = append(cmds, cmd)
		switch cmd {
		case "pause":
			p.Update(listening.Status{ID: "9001", Playing: false})
		case "resume":
			p.Update(listening.Status{ID: "9001", Playing: true})
		}
	}
	a.Player = p
	p.Begin([]listening.Track{{ID: "9001", Title: "Background Track"}}, listening.Start{})
	p.Update(listening.Status{ID: "9001", Playing: true})

	var pushChunk func([]int16, float32)
	a.StartAudioCapture = func(_ AudioCaptureSource, onChunk func([]int16, float32), _ func(string)) (func(), error) {
		pushChunk = onChunk
		return func() {}, nil
	}

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	run(func() bool {
		tt.Frame()
		return a.Store.Loaded && tt.HasText(locales.NavRecognize())
	})
	if err := tt.Click(locales.NavRecognize()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(locales.RecognizeListen()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if len(cmds) != 1 || cmds[0] != "pause" || p.Playing() {
		t.Fatalf("expected player paused when mic starts: cmds=%v playing=%v", cmds, p.Playing())
	}

	tone := make([]int16, 4*recognize.TargetSampleRate)
	for i := range tone {
		tone[i] = int16(18000 * math.Sin(2*math.Pi*440*float64(i)/float64(recognize.TargetSampleRate)))
	}
	pushChunk(tone, 0.7)
	run(func() bool {
		tt.Frame()
		return a.Store.Recognize.Result != nil && a.Store.Recognize.Result.Matched
	})
	tt.Frame()

	select {
	case gotPrefetch := <-prefetchCh:
		if gotPrefetch.SongID != "1707581765" || gotPrefetch.Storefront != "jp" || !gotPrefetch.Ahead {
			t.Fatalf("unexpected playback prefetch request: %+v", gotPrefetch)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("expected background playback prefetch Resolve request after match")
	}

	if len(cmds) != 2 || cmds[1] != "resume" || !p.Playing() {
		t.Fatalf("expected player resumed after mic recognition finishes: cmds=%v playing=%v", cmds, p.Playing())
	}

	// Starting mic when player is already paused must not resume it on stop.
	p.Update(listening.Status{ID: "9001", Playing: false})
	cmds = nil
	if err := tt.Click(locales.RecognizeListenAgain()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(locales.RecognizeStop()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(cmds) != 0 {
		t.Fatalf("expected no pause/resume when player was already paused, got %v", cmds)
	}
	assertNoTesterDiagnostics(t, tt)
}

func TestRecognizeAutoPlayContinuesSyncedAfterPrefetch(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	releasePrefetch := make(chan struct{})
	prefetchStarted := make(chan playerrpc.ResolveRequest, 1)
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"POST /api/v1/recognize": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, client.RecognizeResult{
				Matched:    true,
				Storefront: "jp",
				Match: client.RecognizeMatch{
					Matched: true, Title: "Idol", Artist: "YOASOBI", OffsetSec: 61.5,
				},
				Song: &client.SearchHit{ID: "1707581765", Type: "song", Name: "アイドル", ArtistName: "YOASOBI", DurationMS: 213000},
			})
		},
		"POST " + playerrpc.Path: func(w http.ResponseWriter, r *http.Request) {
			var call struct {
				Method string                   `json:"method"`
				Params playerrpc.ResolveRequest `json:"params"`
			}
			if err := json.NewDecoder(r.Body).Decode(&call); err == nil && call.Method == string(playerrpc.Resolve) {
				select {
				case prefetchStarted <- call.Params:
				default:
				}
			}
			<-releasePrefetch
			testkit.Reply(w, http.StatusOK, playerrpc.Reply[playerrpc.ResolveResult]{
				Method: string(playerrpc.Resolve),
				Result: playerrpc.ResolveResult{Codec: "alac"},
			})
		},
	})

	p := NewPlayback()
	p.Available.Set(true)
	var cmds []string
	var startedTracks []listening.Track
	var startedStart listening.Start
	playCalled := make(chan struct{}, 1)
	p.Send = func(cmd string, _ float64) {
		cmds = append(cmds, cmd)
		switch cmd {
		case "pause":
			p.Update(listening.Status{ID: "9001", Playing: false})
		case "resume":
			p.Update(listening.Status{ID: "9001", Playing: true})
		}
	}
	p.Play = func(q []listening.Track, start listening.Start) {
		startedTracks = q
		startedStart = start
		p.Begin(q, start)
		select {
		case playCalled <- struct{}{}:
		default:
		}
	}
	a.Player = p
	p.Begin([]listening.Track{{ID: "9001", Title: "Previous"}}, listening.Start{})
	p.Update(listening.Status{ID: "9001", Playing: true})

	var pushChunk func([]int16, float32)
	a.StartAudioCapture = func(_ AudioCaptureSource, onChunk func([]int16, float32), _ func(string)) (func(), error) {
		pushChunk = onChunk
		return func() {}, nil
	}

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	run(func() bool {
		tt.Frame()
		return a.Store.Loaded && tt.HasText(locales.NavRecognize())
	})
	if err := tt.Click(locales.NavRecognize()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// Toggle "Continue playing" on directly from the Recognize screen.
	if a.Settings.RecognizeAutoPlay {
		t.Fatal("RecognizeAutoPlay must default to false")
	}
	if err := tt.Click(locales.RecognizeAutoPlay()); err != nil {
		t.Fatalf("click auto-play toggle: %v", err)
	}
	tt.Frame()
	if !a.Settings.RecognizeAutoPlay {
		t.Fatal("RecognizeAutoPlay was not enabled after clicking toggle")
	}

	if err := tt.Click(locales.RecognizeListen()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(cmds) != 1 || cmds[0] != "pause" {
		t.Fatalf("expected previous track paused, got cmds=%v", cmds)
	}

	tone := make([]int16, 4*recognize.TargetSampleRate)
	for i := range tone {
		tone[i] = int16(18000 * math.Sin(2*math.Pi*440*float64(i)/float64(recognize.TargetSampleRate)))
	}
	pushChunk(tone, 0.75)

	run(func() bool {
		tt.Frame()
		return a.Store.Recognize.Result != nil && a.Store.Recognize.Result.Matched
	})

	select {
	case req := <-prefetchStarted:
		if req.SongID != "1707581765" || !req.Ahead {
			t.Fatalf("unexpected prefetch request: %+v", req)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for playback prefetch")
	}

	// While prefetch is still in flight, neither the old track resumed nor the
	// new track started prematurely.
	tt.Frame()
	if len(cmds) != 1 {
		t.Fatalf("old track must not resume when auto-play matched, got cmds=%v", cmds)
	}
	select {
	case <-playCalled:
		t.Fatal("synced playback started before prefetch finished")
	default:
	}

	// Release prefetch: synced playback must start immediately at the live anchor.
	close(releasePrefetch)
	run(func() bool {
		tt.Frame()
		select {
		case <-playCalled:
			return true
		default:
			return len(startedTracks) > 0
		}
	})
	if len(startedTracks) != 1 || startedTracks[0].ID != "1707581765" {
		t.Fatalf("started tracks = %+v, want song 1707581765", startedTracks)
	}
	if !startedStart.SyncAnchor.IsLive() {
		t.Fatalf("expected live SyncAnchor, got %+v", startedStart.SyncAnchor)
	}
	if startedStart.SyncAnchor.Offset != 61500*time.Millisecond {
		t.Fatalf("SyncAnchor.Offset = %v, want 61.5s", startedStart.SyncAnchor.Offset)
	}
	if startedStart.Position < 65*time.Second || startedStart.Position > 70*time.Second {
		t.Fatalf("initial live Position = %v, want ~65.5s (61.5s offset + 4s window)", startedStart.Position)
	}
	assertNoTesterDiagnostics(t, tt)
}

func TestRecognizeMicImmediateFailureResumesAsyncPausedPlayerAndStopsBeforeResume(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, run := demoOver(t, nil)

	p := NewPlayback()
	p.Available.Set(true)
	var events []string
	// Real player commands are asynchronous: "pause" does not flip p.playing
	// to false before StartAudioCapture returns or rejects on the next tick.
	p.Send = func(cmd string, _ float64) {
		events = append(events, "player:"+cmd)
	}
	a.Player = p
	p.Begin([]listening.Track{{ID: "9001", Title: "VEIL"}}, listening.Start{})
	p.Update(listening.Status{ID: "9001", Playing: true})

	var triggerErr func(string)
	a.StartAudioCapture = func(_ AudioCaptureSource, _ func([]int16, float32), onError func(string)) (func(), error) {
		triggerErr = onError
		return func() { events = append(events, "capture:stop") }, nil
	}

	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	run(func() bool {
		tt.Frame()
		return a.Store.Loaded && tt.HasText(locales.NavRecognize())
	})
	if err := tt.Click(locales.NavRecognize()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(locales.RecognizeListen()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// Async error arrives before the player's paused status update lands.
	triggerErr("InvalidStateError: AudioSession category is not compatible")
	tt.Frame()

	wantErrEvents := []string{"player:pause", "capture:stop", "player:resume"}
	if strings.Join(events, ",") != strings.Join(wantErrEvents, ",") {
		t.Fatalf("events on immediate async error = %v, want %v", events, wantErrEvents)
	}

	// Manual stop must also release capture before resuming playback so browser
	// AudioSession switches back from play-and-record to playback first.
	events = nil
	p.Update(listening.Status{ID: "9001", Playing: true})
	if err := tt.Click(locales.RecognizeListen()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	p.Update(listening.Status{ID: "9001", Playing: false})
	if err := tt.Click(locales.RecognizeStop()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	wantStopEvents := []string{"player:pause", "capture:stop", "player:resume"}
	if strings.Join(events, ",") != strings.Join(wantStopEvents, ",") {
		t.Fatalf("events on manual stop = %v, want %v", events, wantStopEvents)
	}
	assertNoTesterDiagnostics(t, tt)
}

func recognizeTone(sec int) []int16 {
	pcm := make([]int16, sec*recognize.TargetSampleRate)
	for i := range pcm {
		pcm[i] = int16(18000 * math.Sin(2*math.Pi*440*float64(i)/float64(recognize.TargetSampleRate)))
	}
	return pcm
}

func clickAll(t *testing.T, tt *ui.Tester, labels ...string) {
	t.Helper()
	for _, label := range labels {
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
		tt.Frame()
	}
}

func openRecognizeScreen(t *testing.T, a *App, run func(func() bool)) *ui.Tester {
	t.Helper()
	tt := stillTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	run(func() bool { tt.Frame(); return a.Store.Loaded && tt.HasText(locales.NavRecognize()) })
	clickAll(t, tt, locales.NavRecognize())
	return tt
}

func playingRecognizePlayer(a *App, send func(cmd string)) *Playback {
	p := NewPlayback()
	p.Available.Set(true)
	p.Send = func(cmd string, _ float64) { send(cmd) }
	a.Player = p
	p.Begin([]listening.Track{{ID: "9001", Title: "BG"}}, listening.Start{})
	p.Update(listening.Status{ID: "9001", Playing: true})
	return p
}

func idolRecognizeMatch() client.RecognizeResult {
	return client.RecognizeResult{
		Matched: true, Storefront: "jp",
		Match: client.RecognizeMatch{Matched: true, ShazamKey: "idol-1", Title: "Idol", Artist: "YOASOBI", OffsetSec: 50},
		Song:  &client.SearchHit{ID: "1707581765", Type: "song", Name: "アイドル", ArtistName: "YOASOBI", AlbumName: "THE BOOK 3", AlbumID: "1707581658", DurationMS: 213000, URL: "https://music.apple.com/jp/song/1707581765"},
	}
}

func TestRecognizeLateFileCallbacksAndErrorReset(t *testing.T) {
	t.Parallel()

	t.Run("LatePickDuringListenIgnored", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		var calls, stopped atomic.Int32
		a, run := demoOver(t, map[string]http.HandlerFunc{
			"POST /api/v1/recognize": func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				testkit.Reply(w, http.StatusOK, client.RecognizeResult{Matched: true})
			},
		})
		var p *Playback
		p = playingRecognizePlayer(a, func(cmd string) { p.Update(listening.Status{ID: "9001", Playing: cmd == "resume"}) })
		var finishPick func(string, []byte, string)
		a.PickRecognizeFile = func(done func(string, []byte, string)) { finishPick = done }
		a.DecodeRecognizeAudio = func(_ context.Context, _ string, _ []byte, done func([]int16, string)) { done(recognizeTone(4), "") }
		a.StartAudioCapture = func(_ AudioCaptureSource, _ func([]int16, float32), _ func(string)) (func(), error) {
			return func() { stopped.Add(1) }, nil
		}
		defer a.stopMicRecognition()

		tt := openRecognizeScreen(t, a, run)
		clickAll(t, tt, locales.RecognizePickFile(), locales.RecognizeListen())
		finishPick("", nil, "file dialog failed")
		finishPick("late.m4a", []byte("late"), "")
		tt.Frame()
		if !a.Store.Recognize.Listening || a.Store.Recognize.Err != "" || stopped.Load() != 0 || calls.Load() != 0 {
			t.Fatalf("late pick disrupted listen: listening=%v err=%q stopped=%d calls=%d", a.Store.Recognize.Listening, a.Store.Recognize.Err, stopped.Load(), calls.Load())
		}
		clickAll(t, tt, locales.RecognizeStop())
		if stopped.Load() != 1 || !p.Playing() {
			t.Fatalf("clean stop failed: stopped=%d playing=%v", stopped.Load(), p.Playing())
		}
		assertNoTesterDiagnostics(t, tt)
	})

	t.Run("LateDropAfterLeaveAndReturnIgnored", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		var calls atomic.Int32
		a, run := demoOver(t, map[string]http.HandlerFunc{
			"POST /api/v1/recognize": func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				testkit.Reply(w, http.StatusOK, idolRecognizeMatch())
			},
		})
		var finishRead func(string, []byte, string)
		a.StartAudioCapture = func(_ AudioCaptureSource, _ func([]int16, float32), _ func(string)) (func(), error) {
			return func() {}, nil
		}
		a.ReadRecognizePath = func(_ string, done func(string, []byte, string)) { finishRead = done }
		a.DecodeRecognizeAudio = func(_ context.Context, _ string, _ []byte, done func([]int16, string)) { done(recognizeTone(4), "") }

		tt := openRecognizeScreen(t, a, run)
		dropData := testRecognizeFileDropData(t, t.TempDir(), "slow.m4a")
		if op := tt.DropData(ui.Point{X: 520, Y: 260}, dropData, transfer.Copy); op == transfer.None {
			t.Fatal("Recognize rejected file drop")
		}
		tt.Frame()
		clickAll(t, tt, locales.NavHome())
		finishRead("slow.m4a", []byte("fake"), "")
		tt.Frame()
		clickAll(t, tt, locales.NavRecognize())
		finishRead("slow.m4a", []byte("fake"), "")
		tt.Frame()
		if calls.Load() != 0 || a.Store.Recognize.Busy || a.Store.Recognize.Result != nil {
			t.Fatalf("late drop ran across leave/return: calls=%d busy=%v result=%+v", calls.Load(), a.Store.Recognize.Busy, a.Store.Recognize.Result)
		}
		assertNoTesterDiagnostics(t, tt)
	})

	t.Run("FileErrorClearsStaleNoMatchAndSyncPermissionDeniedResumes", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		a, _ := newTestApp(remoteSettings())
		a.Screen, a.Store.Conn.Phase = ScreenRecognize, client.Live
		var cmds []string
		playingRecognizePlayer(a, func(cmd string) { cmds = append(cmds, cmd) })
		a.StartAudioCapture = func(_ AudioCaptureSource, _ func([]int16, float32), _ func(string)) (func(), error) {
			return nil, errors.New("NotAllowedError: Permission denied")
		}
		a.PickRecognizeFile = func(done func(string, []byte, string)) { done("", nil, locales.RecognizeInvalidFile()) }
		a.Store.Recognize.Result = &client.RecognizeResult{Matched: false}
		tt := stillTester(a.View, 1280, 800)
		defer tt.Close()
		tt.Frame()
		clickAll(t, tt, locales.RecognizePickFile())
		if !tt.HasText(locales.RecognizeInvalidFile()) || tt.HasText(locales.RecognizeNoMatchTitle()) || a.Store.Recognize.Result != nil {
			t.Fatalf("stale NoMatch survived file error: result=%+v texts=%v", a.Store.Recognize.Result, tt.Texts())
		}
		clickAll(t, tt, locales.RecognizeListen())
		if !tt.HasText(locales.RecognizeErrPermission()) || strings.Join(cmds, ",") != "pause,resume" {
			t.Fatalf("sync permission denied failed recovery: err=%q cmds=%v", a.Store.Recognize.Err, cmds)
		}
		assertNoTesterDiagnostics(t, tt)
	})
}

func TestRecognizeHistoryAutoPlayAndAsyncRestartRaces(t *testing.T) {
	t.Parallel()

	t.Run("SelectHistoryCancelsPendingAutoPlay", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		release, started := make(chan struct{}), make(chan struct{}, 1)
		unblock := sync.OnceFunc(func() { close(release) })
		defer unblock()
		a, run := demoOver(t, map[string]http.HandlerFunc{
			"POST /api/v1/recognize": func(w http.ResponseWriter, _ *http.Request) { testkit.Reply(w, http.StatusOK, idolRecognizeMatch()) },
			"POST " + playerrpc.Path: func(w http.ResponseWriter, _ *http.Request) {
				select {
				case started <- struct{}{}:
				default:
				}
				<-release
				testkit.Reply(w, http.StatusOK, playerrpc.Reply[playerrpc.ResolveResult]{Method: string(playerrpc.Resolve), Result: playerrpc.ResolveResult{Codec: "alac"}})
			},
		})
		p := NewPlayback()
		p.Available.Set(true)
		var playMu sync.Mutex
		var played []string
		p.Play = func(q []listening.Track, s listening.Start) {
			playMu.Lock()
			for _, tr := range q {
				played = append(played, tr.ID)
			}
			playMu.Unlock()
			p.Begin(q, s)
		}
		a.Player = p
		a.Store.Recognize.History = []store.RecognizeHistoryEntry{{
			Source: "mic", Result: client.RecognizeResult{Matched: true, Match: client.RecognizeMatch{Matched: true, ShazamKey: "old", Title: "Old Unmapped", Artist: "Indie"}},
		}}
		var pushChunk func([]int16, float32)
		a.StartAudioCapture = func(_ AudioCaptureSource, onChunk func([]int16, float32), _ func(string)) (func(), error) {
			pushChunk = onChunk
			return func() {}, nil
		}

		tt := openRecognizeScreen(t, a, run)
		clickAll(t, tt, locales.RecognizeAutoPlay(), locales.RecognizeListen())
		pushChunk(recognizeTone(4), 0.75)
		run(func() bool { tt.Frame(); return a.Store.Recognize.Result != nil && a.Store.Recognize.Result.Matched })
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("playback prefetch did not start")
		}
		clickAll(t, tt, locales.RecognizeHistory(), "Old Unmapped")
		settled := false
		a.Store.PrefetchRecognizedPlaybackWith("1707581765", "jp", a.Settings.AudioPreferences.Stream, func() { settled = true })
		unblock()
		run(func() bool { tt.Frame(); return settled })
		playMu.Lock()
		defer playMu.Unlock()
		if len(played) > 0 {
			t.Fatalf("stale prefetch auto-played %v after history switch", played)
		}
		assertNoTesterDiagnostics(t, tt)
	})

	t.Run("RapidStopThenListenAsyncResume", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		a, run := demoOver(t, nil)
		var events []string
		p := playingRecognizePlayer(a, func(cmd string) { events = append(events, "player:"+cmd) })
		a.StartAudioCapture = func(_ AudioCaptureSource, _ func([]int16, float32), _ func(string)) (func(), error) {
			return func() { events = append(events, "capture:stop") }, nil
		}
		defer a.stopMicRecognition()

		tt := openRecognizeScreen(t, a, run)
		clickAll(t, tt, locales.RecognizeListen())
		p.Update(listening.Status{ID: "9001", Playing: false})
		clickAll(t, tt, locales.RecognizeStop(), locales.RecognizeListen())
		if want := "player:pause,capture:stop,player:resume,player:pause"; strings.Join(events, ",") != want {
			t.Fatalf("events=%v, want [%s]", events, want)
		}
		p.Update(listening.Status{ID: "9001", Playing: true})
		clickAll(t, tt, locales.RecognizeStop())
		if want := "player:pause,capture:stop,player:resume,player:pause,capture:stop,player:resume"; strings.Join(events, ",") != want {
			t.Fatalf("events after second stop=%v, want [%s]", events, want)
		}
		clickAll(t, tt, locales.NavHome())
		for _, pl := range []bool{false, true, false} {
			p.Update(listening.Status{ID: "9001", Playing: pl})
		}
		events = nil
		clickAll(t, tt, locales.NavRecognize(), locales.RecognizeListen(), locales.RecognizeStop())
		if strings.Join(events, ",") != "capture:stop" {
			t.Fatalf("events for manually paused track=%v, want [capture:stop]", events)
		}
		assertNoTesterDiagnostics(t, tt)
	})
}

func TestRecognizeSourceDownloadStateAndSearchFallback(t *testing.T) {
	t.Parallel()

	t.Run("SourceKeptAcrossTabsAndClampedWhenUnsupported", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		a, run := demoOver(t, map[string]http.HandlerFunc{
			"POST /api/v1/recognize": func(w http.ResponseWriter, _ *http.Request) { testkit.Reply(w, http.StatusOK, idolRecognizeMatch()) },
		})
		act, _ := a.Act.(*fakeActions)
		var sysOK atomic.Bool
		sysOK.Store(true)
		var pushChunk func([]int16, float32)
		var got []AudioCaptureSource
		a.CanCaptureSystemAudio = sysOK.Load
		a.StartAudioCapture = func(src AudioCaptureSource, onChunk func([]int16, float32), _ func(string)) (func(), error) {
			got = append(got, src)
			pushChunk = onChunk
			return func() {}, nil
		}
		defer a.stopMicRecognition()

		tt := openRecognizeScreen(t, a, run)
		clickAll(t, tt, locales.RecognizeSourceSystem(), locales.NavQueue(), locales.NavRecognize(), locales.RecognizeListen())
		pushChunk(recognizeTone(4), 0.8)
		run(func() bool { tt.Frame(); return a.Store.Recognize.Result != nil && a.Store.Recognize.Result.Matched })
		clickAll(t, tt, locales.NavQueue(), locales.NavRecognize(), locales.RecognizeListenAgain())
		a.stopMicRecognition()
		tt.Frame()
		clickAll(t, tt, locales.RecognizeSourceMic(), locales.NavQueue(), locales.NavRecognize(), locales.RecognizeListen())
		a.stopMicRecognition()
		tt.Frame()
		clickAll(t, tt, locales.RecognizeSourceSystem())
		sysOK.Store(false)
		clickAll(t, tt, locales.RecognizeListen())
		a.stopMicRecognition()
		tt.Frame()
		clickAll(t, tt, locales.NavQueue(), locales.NavRecognize())
		want := []AudioCaptureSource{AudioCaptureSystem, AudioCaptureSystem, AudioCaptureMic, AudioCaptureMic}
		if tt.HasText(locales.RecognizeSourceSystem()) || len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] || got[3] != want[3] {
			t.Fatalf("sources=%v want=%v texts=%v", got, want, tt.Texts())
		}
		if act != nil && act.applied != nil {
			t.Fatalf("source toggle unexpectedly persisted settings: %+v", act.applied)
		}
		assertNoTesterDiagnostics(t, tt)
	})

	t.Run("MatchAndEditionsReactToDownloadAndNarrowLayout", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		match := idolRecognizeMatch()
		song := *match.Song
		ed := client.SearchHit{ID: "1707589999", Type: "song", Name: "アイドル", ArtistName: "YOASOBI", AlbumName: "Idol - Single", AlbumID: "1707589990", ReleaseDate: "2023-04-12", DurationMS: 213000, URL: "https://music.apple.com/jp/song/1707589999"}
		match.Editions = []client.SearchHit{ed}
		var submits atomic.Int32
		a, run := demoOver(t, map[string]http.HandlerFunc{
			"POST /api/v1/downloads": func(w http.ResponseWriter, r *http.Request) {
				var req domain.DownloadRequest
				_ = json.NewDecoder(r.Body).Decode(&req)
				submits.Add(1)
				if len(req.URLs) > 0 && req.URLs[0] == song.URL {
					testkit.Reply(w, http.StatusAccepted, domain.BatchSubmitResponse{Accepted: 1, Results: []domain.SubmitResult{{
						URL: song.URL, Status: domain.SubmitAccepted, Job: &domain.Job{ID: "job-main", Status: domain.JobQueued, ResourceKind: domain.ResourceAlbum, ResourceID: song.AlbumID},
					}}})
					return
				}
				testkit.Reply(w, http.StatusAccepted, domain.BatchSubmitResponse{Accepted: 1, Results: []domain.SubmitResult{{
					URL: ed.URL, Status: domain.SubmitAlreadyDownloaded, Job: &domain.Job{ID: "job-ed", Status: domain.JobCompleted, ResourceKind: domain.ResourceAlbum, ResourceID: ed.AlbumID},
				}}})
			},
		})
		a.Store.Recognize.Result = &match
		tt := openRecognizeScreen(t, a, run)
		clickAll(t, tt, locales.ActionDownload())
		run(func() bool {
			tt.Frame()
			m, _ := a.Store.HitMark(song)
			return submits.Load() == 1 && m == store.MarkActive
		})
		if !tt.HasText(locales.TileInQueue()) || tt.HasText(locales.RecognizeDownloaded()) {
			t.Fatalf("active download mismatch: texts=%v", tt.Texts())
		}
		donePayload, _ := json.Marshal(domain.Job{ID: "job-main", Status: domain.JobCompleted, ResourceKind: domain.ResourceAlbum, ResourceID: song.AlbumID})
		a.Store.ApplyEvent("job-main", domain.Event{ID: 1, JobID: "job-main", Type: domain.EventJobFinished, Payload: donePayload})
		a.SyncStore()
		tt.Frame()
		if !tt.HasText(locales.RecognizeDownloaded()) || !tt.HasText(locales.ActionDownloadAgain()) {
			t.Fatalf("completed song missing Downloaded/Download again: texts=%v", tt.Texts())
		}
		clickAll(t, tt, locales.ActionDownload()+" · "+ed.AlbumName)
		run(func() bool {
			tt.Frame()
			m, _ := a.Store.HitMark(ed)
			return submits.Load() == 2 && m == store.MarkDone
		})
		if _, ok := tt.Find(a.tileActionLabel(tileLabelInLibraryAgain, ed.AlbumName)); !ok || !tt.HasText(recognizeui.RecognizeFacts("2023", a.songLength(ed.DurationMS), locales.RecognizeDownloaded())) {
			t.Fatalf("edition did not reflect MarkDone: texts=%v", tt.Texts())
		}
		tt.Resize(390, 844)
		tt.Frame()
		if r, ok := tt.Find(locales.ActionDownloadAgain()); !ok || r.X < 0 || r.X+r.W > 390 {
			t.Fatalf("narrow download action out of bounds: ok=%v rect=%v", ok, r)
		}
		assertNoTesterDiagnostics(t, tt)
	})

	t.Run("UnmappedSearchCatalogClearsSameTermArtist", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		const term = "Mystery Song Mystery Artist"
		a, run := demoOver(t, map[string]http.HandlerFunc{
			"GET /api/v1/search": func(w http.ResponseWriter, r *http.Request) {
				testkit.Reply(w, http.StatusOK, client.SearchResult{Term: r.URL.Query().Get("term"), Storefront: "us"})
			},
		})
		a.Store.SetOmniText(term)
		a.Store.WantSearch(term)
		a.Store.Search.Artist.ID = "artist-old-99"
		a.Store.Search.Artist.Artist = client.SearchHit{ID: "artist-old-99", Type: "artist", Name: "Old Artist"}
		a.Store.Recognize.Result = &client.RecognizeResult{Matched: true, Match: client.RecognizeMatch{Matched: true, ShazamKey: "u1", Title: "Mystery Song", Artist: "Mystery Artist"}}

		tt := openRecognizeScreen(t, a, run)
		clickAll(t, tt, locales.RecognizeSearchCatalog())
		if a.Screen != ScreenHome || a.Store.Search.Artist.ID != "" || a.Store.Omni.Text != term {
			t.Fatalf("Search catalog failed to clear artist: screen=%v artist=%q omni=%q", a.Screen, a.Store.Search.Artist.ID, a.Store.Omni.Text)
		}
		assertNoTesterDiagnostics(t, tt)
	})
}

func TestRecognizeInterruptedCapture(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		leave func(*App)
	}{
		{"sidebar", func(a *App) { a.Go(ScreenHome) }},
		{"push", func(a *App) { a.push(ScreenQueue) }},
		{"back", func(a *App) { a.Back() }},
		{"setup", func(a *App) { a.OpenSetup(a.Settings.Mode) }},
		{"upgrade", func(a *App) { a.OpenReleaseWelcome(false, false) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ui.TakeTurn(t)
			a, _ := newTestApp(remoteSettings())
			a.Screen, a.Store.Conn.Phase = ScreenRecognize, client.Live
			var stopped int
			var fail func(string)
			a.StartAudioCapture = func(_ AudioCaptureSource, _ func([]int16, float32), onError func(string)) (func(), error) {
				fail = onError
				return func() { stopped++ }, nil
			}
			defer a.stopMicRecognition()
			a.startLiveRecognition(AudioCaptureMic)
			if !a.Store.Recognize.Listening {
				t.Fatal("capture never started")
			}
			tc.leave(a)
			if a.Screen == ScreenRecognize {
				t.Fatal("navigation never left recognition")
			}
			fail("late capture callback")
			if stopped != 1 || a.Store.Recognize.Listening || a.Store.Recognize.Err != "" {
				t.Fatalf("stop count %d, listening %t, error %q", stopped, a.Store.Recognize.Listening, a.Store.Recognize.Err)
			}
		})
	}
}

func TestRecognizeSupersededDecodeAndCancelledPicker(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen, a.Store.Conn.Phase = ScreenRecognize, client.Live
	var finish func([]int16, string)
	a.DecodeRecognizeAudio = func(_ context.Context, _ string, _ []byte, done func([]int16, string)) { finish = done }
	a.PickRecognizeFile = func(done func(string, []byte, string)) { done("", nil, "") }
	a.submitRecognizeClip("first.wav", []byte{1})
	if !a.Store.Recognize.Busy {
		t.Fatal("not decoding")
	}
	a.triggerRecognizePick()
	finish(nil, "stale decode")
	if r := a.Store.Recognize; r.Busy || r.Stage != "" || r.Err != "" {
		t.Errorf("state after cancellation: busy=%v stage=%q err=%q", r.Busy, r.Stage, r.Err)
	}
}

func TestRecognizeRateLimitStorefrontBusyCancelAndSettingsWarm(t *testing.T) {
	t.Parallel()
	silence4 := make([]int16, 4*recognize.TargetSampleRate)

	t.Run("Bare429AndNon429RateWord", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		var step, reqs atomic.Int32
		a, run := demoOver(t, map[string]http.HandlerFunc{
			"POST /api/v1/recognize": func(w http.ResponseWriter, _ *http.Request) {
				reqs.Add(1)
				if step.Load() == 1 {
					testkit.Reply(w, http.StatusBadGateway, map[string]any{"error": map[string]any{"code": "upstream_error", "message": "sample rate error"}})
					return
				}
				w.WriteHeader(http.StatusTooManyRequests)
			},
		})
		var events []string
		p := playingRecognizePlayer(a, func(cmd string) {
			events = append(events, "player:"+cmd)
			a.Player.Update(listening.Status{ID: "9001", Playing: cmd == "resume"})
		})
		var pushChunk func([]int16, float32)
		a.StartAudioCapture = func(_ AudioCaptureSource, onChunk func([]int16, float32), _ func(string)) (func(), error) {
			pushChunk = onChunk
			return func() { events = append(events, "capture:stop") }, nil
		}
		defer a.stopMicRecognition()

		tt := openRecognizeScreen(t, a, run)
		step.Store(1)
		clickAll(t, tt, locales.RecognizeListen())
		pushChunk(silence4, 0)
		run(func() bool { tt.Frame(); return reqs.Load() == 1 && !a.Store.Recognize.ProbeInFlight })
		if !a.Store.Recognize.Listening {
			t.Fatalf("non-429 502 aborted listening: err=%q", a.Store.Recognize.Err)
		}
		step.Store(2)
		pushChunk(silence4, 0)
		run(func() bool { tt.Frame(); return !a.Store.Recognize.Listening && a.Store.Recognize.Err != "" })
		if strings.Join(events, ",") != "player:pause,capture:stop,player:resume" || a.Store.Recognize.Err != locales.RecognizeRateLimited() || !p.Playing() {
			t.Fatalf("bare 429 failed: events=%v err=%q playing=%v", events, a.Store.Recognize.Err, p.Playing())
		}
		assertNoTesterDiagnostics(t, tt)
	})

	t.Run("StorefrontFallbackOnAutoPlayAndPlay", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		prefetchSF := make(chan string, 2)
		a, run := demoOver(t, map[string]http.HandlerFunc{
			"POST /api/v1/recognize": func(w http.ResponseWriter, _ *http.Request) {
				testkit.Reply(w, http.StatusOK, client.RecognizeResult{
					Matched: true, Storefront: "jp",
					Match: client.RecognizeMatch{Matched: true, ShazamKey: "sf-1", Title: "Track", Artist: "Artist", OffsetSec: 20},
					Song:  &client.SearchHit{ID: "1707581765", Type: "song", Name: "Track", ArtistName: "Artist", DurationMS: 200000},
				})
			},
			"POST " + playerrpc.Path: func(w http.ResponseWriter, r *http.Request) {
				var call struct {
					Method string                   `json:"method"`
					Params playerrpc.ResolveRequest `json:"params"`
				}
				if json.NewDecoder(r.Body).Decode(&call) == nil && call.Method == string(playerrpc.Resolve) {
					select {
					case prefetchSF <- call.Params.Storefront:
					default:
					}
				}
				testkit.Reply(w, http.StatusOK, playerrpc.Reply[playerrpc.ResolveResult]{Method: string(playerrpc.Resolve), Result: playerrpc.ResolveResult{Codec: "alac"}})
			},
		})
		p := NewPlayback()
		p.Available.Set(true)
		var playMu sync.Mutex
		var playedSF []string
		p.Play = func(q []listening.Track, s listening.Start) {
			playMu.Lock()
			if len(q) > 0 {
				playedSF = append(playedSF, q[0].Storefront)
			}
			playMu.Unlock()
			p.Begin(q, s)
		}
		a.Player = p
		var pushChunk func([]int16, float32)
		a.StartAudioCapture = func(_ AudioCaptureSource, onChunk func([]int16, float32), _ func(string)) (func(), error) {
			pushChunk = onChunk
			return func() {}, nil
		}

		tt := openRecognizeScreen(t, a, run)
		clickAll(t, tt, locales.RecognizeAutoPlay(), locales.RecognizeListen())
		pushChunk(silence4, 0)
		run(func() bool {
			tt.Frame()
			playMu.Lock()
			defer playMu.Unlock()
			return a.Store.Recognize.Result != nil && len(playedSF) >= 1
		})
		clickAll(t, tt, locales.RecognizePlay())
		playMu.Lock()
		got := append([]string(nil), playedSF...)
		playMu.Unlock()
		var pf string
		select {
		case pf = <-prefetchSF:
		case <-time.After(2 * time.Second):
			t.Fatal("recognition did not prefetch the matched song")
		}
		if pf != "jp" || len(got) < 2 || got[0] != "jp" || got[1] != "jp" {
			t.Fatalf("storefront mismatch: prefetch=%q played=%v, want jp", pf, got)
		}
		assertNoTesterDiagnostics(t, tt)
	})

	t.Run("BusyCancelCenterDropAndColdSettingsWarm", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		var decodes, stopped atomic.Int32
		var finishDecode func([]int16, string)
		a, run := demoOver(t, map[string]http.HandlerFunc{
			"GET /api/v1/server": func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() },
			"GET /api/v1/config": func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() },
		})
		a.StartAudioCapture = func(_ AudioCaptureSource, _ func([]int16, float32), _ func(string)) (func(), error) {
			return func() { stopped.Add(1) }, nil
		}
		a.ReadRecognizePath = func(_ string, done func(string, []byte, string)) { done("clip.wav", []byte{1, 2}, "") }
		a.DecodeRecognizeAudio = func(_ context.Context, _ string, _ []byte, done func([]int16, string)) {
			decodes.Add(1)
			finishDecode = done
		}
		defer a.stopMicRecognition()

		tt := openRecognizeScreen(t, a, run)
		med, ok := tt.Find(locales.RecognizeListen())
		if !ok {
			t.Fatal("medallion not found")
		}
		center := ui.Point{X: med.X + med.W/2, Y: med.Y + med.H/2}
		dir := t.TempDir()
		d1 := testRecognizeFileDropData(t, dir, "a.wav")
		d2 := testRecognizeFileDropData(t, dir, "b.wav")
		if op := tt.DropData(center, d1, transfer.Copy); op == transfer.None {
			t.Fatal("initial center drop rejected")
		}
		tt.Frame()
		if op := tt.DropData(center, d2, transfer.Copy); op == transfer.None || decodes.Load() != 2 {
			t.Fatalf("center drop during Busy rejected: op=%v decodes=%d", op, decodes.Load())
		}
		tt.Frame()
		clickAll(t, tt, locales.RecognizeStop())
		finishDecode(nil, "stale decode")
		tt.Frame()
		if a.Store.Recognize.Busy || a.Store.Recognize.Err != "" {
			t.Fatalf("Busy cancel failed: busy=%v err=%q", a.Store.Recognize.Busy, a.Store.Recognize.Err)
		}

		// Cold Settings warm must stop live capture immediately instead of leaking for 150ms.
		a.Store.Server.Read, a.Store.Config.Values, a.Store.Config.Err = time.Time{}, nil, ""
		clickAll(t, tt, locales.RecognizeListen(), locales.NavSettings())
		if a.Store.Recognize.Listening || stopped.Load() != 1 {
			t.Fatalf("cold Settings warm left capture active: listening=%v stopped=%d", a.Store.Recognize.Listening, stopped.Load())
		}
		assertNoTesterDiagnostics(t, tt)
	})
}

func TestRecognizeUICancelDecodeAndRequests(t *testing.T) {
	probeStarted := make(chan struct{}, 1)
	probeCanceled := make(chan struct{}, 1)
	release := make(chan struct{})
	defer close(release)

	a, run := demoOver(t, map[string]http.HandlerFunc{
		"POST /api/v1/recognize": func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			select {
			case probeStarted <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
				select {
				case probeCanceled <- struct{}{}:
				default:
				}
			case <-release:
				testkit.Reply(w, http.StatusOK, client.RecognizeResult{Matched: false})
			}
		},
		"PATCH /api/v1/accounts/acct-jp": func(w http.ResponseWriter, _ *http.Request) {
			testkit.Reply(w, http.StatusOK, client.Account{
				ID: "acct-jp", Region: "jp", Default: true, Enabled: true, State: client.AccountActive,
			})
		},
	})

	var decodeCtxs []context.Context
	var stopped atomic.Int32
	var emitChunk func([]int16, float32)
	a.StartAudioCapture = func(_ AudioCaptureSource, onChunk func([]int16, float32), _ func(string)) (func(), error) {
		emitChunk = onChunk
		return func() { stopped.Add(1) }, nil
	}
	a.ReadRecognizePath = func(path string, done func(string, []byte, string)) {
		done(path, []byte{1, 2}, "")
	}
	a.DecodeRecognizeAudio = func(ctx context.Context, _ string, _ []byte, _ func([]int16, string)) {
		decodeCtxs = append(decodeCtxs, ctx)
	}
	defer a.stopMicRecognition()

	tt := openRecognizeScreen(t, a, run)
	a.Store.Server.Accounts = []client.Account{
		{ID: "acct-us", Region: "us", Default: true, Enabled: true, State: client.AccountActive, Position: 0},
		{ID: "acct-jp", Region: "jp", Default: false, Enabled: true, State: client.AccountActive, Position: 1},
	}
	a.Store.Recognize.History = []store.RecognizeHistoryEntry{{
		FileName: "saved.wav", Source: "file",
		Result: client.RecognizeResult{Matched: true, Match: client.RecognizeMatch{Matched: true, ShazamKey: "s1", Title: "Saved"}},
	}}

	med, ok := tt.Find(locales.RecognizeListen())
	if !ok {
		t.Fatal("medallion not found")
	}
	center := ui.Point{X: med.X + med.W/2, Y: med.Y + med.H/2}

	// 1. Consecutive file drop cancels the first decode's context.
	dir := t.TempDir()
	d1 := testRecognizeFileDropData(t, dir, "a.wav")
	d2 := testRecognizeFileDropData(t, dir, "b.wav")
	d3 := testRecognizeFileDropData(t, dir, "c.wav")
	if op := tt.DropData(center, d1, transfer.Copy); op == transfer.None {
		t.Fatal("first file drop rejected")
	}
	tt.Frame()
	if op := tt.DropData(center, d2, transfer.Copy); op == transfer.None {
		t.Fatal("second file drop rejected")
	}
	tt.Frame()
	if len(decodeCtxs) != 2 {
		t.Fatalf("supersede decode count=%d, want 2", len(decodeCtxs))
	}
	if decodeCtxs[0].Err() == nil || decodeCtxs[1].Err() != nil {
		t.Fatalf("supersede decode ctx mismatch: err0=%v err1=%v", decodeCtxs[0].Err(), decodeCtxs[1].Err())
	}

	// 2. Stop button cancels the second decode's context while preserving history.
	clickAll(t, tt, locales.RecognizeStop())
	if decodeCtxs[1].Err() == nil || a.Store.Recognize.Busy || len(a.Store.Recognize.History) != 1 {
		t.Fatalf("stop failed: err1=%v busy=%v hist=%d", decodeCtxs[1].Err(), a.Store.Recognize.Busy, len(a.Store.Recognize.History))
	}

	// 3. Leaving Recognize screen cancels an in-flight decode's context.
	if op := tt.DropData(center, d3, transfer.Copy); op == transfer.None {
		t.Fatal("third file drop rejected")
	}
	tt.Frame()
	if len(decodeCtxs) != 3 {
		t.Fatalf("third decode did not start cleanly: len=%d", len(decodeCtxs))
	}
	if decodeCtxs[2].Err() != nil {
		t.Fatalf("third decode context unexpectedly canceled: err2=%v", decodeCtxs[2].Err())
	}
	clickAll(t, tt, locales.NavHome())
	if decodeCtxs[2].Err() == nil || a.Store.Recognize.Busy {
		t.Fatalf("leaving screen did not cancel decode: err2=%v busy=%v", decodeCtxs[2].Err(), a.Store.Recognize.Busy)
	}

	// 4. Account switch cancels an in-flight live probe POST and releases audio capture.
	clickAll(t, tt, locales.NavRecognize(), locales.RecognizeListen())
	emitChunk(make([]int16, 4*recognize.TargetSampleRate), 0.1) // pure silence chunk
	tt.Frame()
	select {
	case <-probeStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for live probe POST")
	}
	a.Store.SetDefaultAccount("acct-jp")
	a.SyncStore()
	tt.Frame()
	select {
	case <-probeCanceled:
	case <-time.After(1 * time.Second):
		t.Fatal("account switch did not cancel in-flight live probe POST")
	}
	if a.Store.Recognize.Listening || a.Store.Recognize.ProbeInFlight || stopped.Load() != 1 {
		t.Fatalf("account switch left live capture active: listening=%v probe=%v stopped=%d", a.Store.Recognize.Listening, a.Store.Recognize.ProbeInFlight, stopped.Load())
	}
	assertNoTesterDiagnostics(t, tt)
}
