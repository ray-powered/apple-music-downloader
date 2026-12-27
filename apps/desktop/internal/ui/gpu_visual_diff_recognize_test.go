//go:build !js

package ui

import (
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

func init() {
	gpuDiffRegisterExtraSuite(runGPUDiffRecognizeSuites)
}

// Cancelling the native dialog never calls done. Keep the probe independent
// of the file payload so it can also run against the previous desktop host.
func gpuDiffCancelPicker[T any](pick *func(T)) {
	*pick = func(T) {}
}

func gpuDiffNewRecognizeApp(theme string, matched bool) (*App, *gpuDiffArtTracker) {
	a, _ := newTestApp(remoteSettings())
	a.Theme = theme
	a.PageMotion = false
	art, coverURL := gpuDiffAttachDeterministicArt(a)
	a.Store.Conn.Phase = client.Live
	a.Store.Server.Read = gpuDiffFixedNow
	a.Store.SetClock(func() time.Time { return gpuDiffFixedNow })
	gpuDiffCancelPicker(&a.PickRecognizeFile)
	a.CanCaptureSystemAudio = func() bool { return true }
	a.StartAudioCapture = func(AudioCaptureSource, func([]int16, float32), func(string)) (func(), error) {
		return func() {}, nil
	}
	if !matched {
		return a, art
	}
	res := client.RecognizeResult{
		Matched:    true,
		Storefront: "jp",
		Match: client.RecognizeMatch{
			Matched: true, ShazamKey: "660972515", Title: "Idol", Artist: "YOASOBI",
			Album: "THE BOOK 3", CoverURL: coverURL, AppleMusicID: "1707581765", OffsetSec: 61.9,
		},
		Song: &client.SearchHit{
			ID: "1707581765", Type: "song", Name: "Idol", ArtistName: "YOASOBI",
			AlbumName: "THE BOOK 3", AlbumID: "1707581658", ArtworkURL: coverURL,
			DurationMS: 213000, AudioTraits: []string{"lossless", "hi-res-lossless"},
		},
		Editions: []client.SearchHit{
			{ID: "ed-1", Type: "song", Name: "Idol", ArtistName: "YOASOBI", AlbumName: "THE BOOK 3", AlbumID: "1707581658", ArtworkURL: coverURL, ReleaseDate: "2023-10-04", DurationMS: 213000, AudioTraits: []string{"lossless"}},
			{ID: "ed-2", Type: "song", Name: "Idol", ArtistName: "YOASOBI", AlbumName: "First Edition", AlbumID: "1707581659", ArtworkURL: coverURL, ReleaseDate: "2023-04-12", DurationMS: 213000, AudioTraits: []string{"lossless", "hi-res-lossless"}},
			{ID: "ed-3", Type: "song", Name: "Idol", ArtistName: "YOASOBI", AlbumName: "Deluxe Edition", AlbumID: "1707581660", ArtworkURL: coverURL, ReleaseDate: "2023-06-21", DurationMS: 213000},
			{ID: "ed-4", Type: "song", Name: "Idol", ArtistName: "YOASOBI", AlbumName: "Fourth Edition", AlbumID: "1707581661", ArtworkURL: coverURL, ReleaseDate: "2023-09-01", DurationMS: 213000},
		},
	}
	a.Store.Recognize.ListenSource = "mic"
	a.Store.Recognize.Result = &res
	a.Store.Recognize.History = []store.RecognizeHistoryEntry{{
		Source: "mic", At: gpuDiffFixedNow, Result: res,
	}}
	return a, art
}

func runGPUDiffRecognizeSuites(sess *gpuDiffSession, theme string) {
	scenes := []struct {
		id, group, desc string
		tags            []string
		w, h            float32
		matched         bool
	}{
		{"recognize-idle-1280", "desktop", "Desktop 1280x800 Recognize capture screen", []string{"core", "recognize"}, 1280, 800, false},
		{"recognize-result-1280", "desktop", "Desktop 1280x800 Recognize matched result and editions", []string{"core", "recognize"}, 1280, 800, true},
		{"mobile-recognize-idle-390", "mobile", "Mobile 390x844 Recognize capture screen", []string{"mobile", "recognize"}, 390, 844, false},
		{"mobile-recognize-result-390", "mobile", "Mobile 390x844 Recognize matched result and editions", []string{"mobile", "recognize"}, 390, 844, true},
	}

	for _, sc := range scenes {
		if !sess.wantSuite(sc.group, sc.tags, sc.id) {
			continue
		}
		a, art := gpuDiffNewRecognizeApp(theme, sc.matched)
		a.Go(ScreenRecognize)
		tt := ui.NewTester(a.View, sc.w, sc.h)
		gpuDiffConfigureTester(tt, theme, sess.scale, true)
		gpuDiffSettleWithArt(art, tt, 6)
		if a.Screen != ScreenRecognize {
			sess.t.Fatalf("%s: screen = %v, want ScreenRecognize", sc.id, a.Screen)
		}
		if sc.group == "desktop" && !sc.matched {
			seq := a.Store.RecognizeSeq()
			if err := tt.Click(locales.RecognizePickFile()); err != nil {
				sess.t.Fatal(err)
			}
			tt.MoveTo(ui.Point{X: 10, Y: 10})
			gpuDiffSettleWithArt(art, tt, 6)
			if r := a.Store.Recognize; a.Store.RecognizeSeq() == seq || r.Busy || r.Err != "" {
				sess.t.Fatalf("%s: cancelled picker did not return to idle", sc.id)
			}
		}
		var keyTexts []string
		if sc.matched {
			keyTexts = []string{"Idol", locales.ActionDownload(), locales.RecognizeOpenAlbum(), locales.RecognizeOtherEditions()}
			if !tt.HasText("Idol") || !tt.HasText(locales.RecognizeOpenAlbum()) {
				sess.t.Fatalf("%s: Recognize result not rendered; texts=%v", sc.id, tt.Texts())
			}
		} else {
			keyTexts = []string{locales.RecognizeEmptyTitle(), locales.RecognizeListen(), locales.RecognizeSourceMic()}
			if _, ok := tt.AccessByRole(ui.RoleButton, locales.RecognizeListen()); !ok || !tt.HasText(locales.RecognizeEmptyTitle()) {
				sess.t.Fatalf("%s: Recognize idle view not rendered; texts=%v", sc.id, tt.Texts())
			}
		}
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: sc.id, Group: sc.group, Kind: "screen", Tags: sc.tags,
			Description: sc.desc, Width: sc.w, Height: sc.h, Theme: theme, KeyTexts: keyTexts,
		})
		tt.Close()
	}
}
