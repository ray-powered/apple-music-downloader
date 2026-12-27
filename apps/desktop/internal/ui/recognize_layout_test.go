//go:build !js

package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

func TestRecognizeControlStaysAnchored(t *testing.T) {
	// setTestLocale changes the process-wide MYGO_LOCALE.
	ui.TakeTurn(t)
	for _, loc := range []string{"en", "ja", "zh-Hans", "zh-Hant"} {
		t.Run(loc, func(t *testing.T) {
			setTestLocale(t, loc)
			a, _ := newTestApp(remoteSettings())
			a.Screen = ScreenRecognize
			a.Store.Conn.Phase = client.Live
			a.PickRecognizeFile = func(RecognizeFileReady) {}
			a.CanCaptureSystemAudio = func() bool { return true }
			a.StartAudioCapture = func(_ AudioCaptureSource, _ func([]int16, float32), _ func(string)) (func(), error) {
				return func() {}, nil
			}
			tt := stillTester(a.View, 1280, 800)
			defer tt.Close()
			defer tt.SetLocale("")
			defer a.stopMicRecognition()
			tt.SetLocale(loc)
			tt.SetScale(2)
			bounds := func(name string) ui.Rect {
				t.Helper()
				// Compare resting bounds on both sides of the hover transition.
				tt.MoveTo(ui.Point{X: 10, Y: 10})
				for range 3 {
					tt.Frame()
				}
				r, ok := tt.Find(name)
				if !ok || r.W <= 0 || r.H <= 0 {
					t.Fatalf("%q missing at %s: %v", name, loc, tt.Texts())
				}
				return r
			}
			tt.Frame()
			idle := bounds(locales.RecognizeListen())
			if idle.W != idle.H || idle.W < 120 {
				t.Fatalf("capture target is not a large circle: %v", idle)
			}
			if err := tt.Click(a.systemAudioLabel()); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if err := tt.Click(locales.RecognizeListen()); err != nil {
				t.Fatal(err)
			}
			if a.Store.Recognize.ListenSource != "system" {
				t.Fatalf("wrong capture source %q", a.Store.Recognize.ListenSource)
			}
			for _, level := range []float32{0, .82} {
				a.Store.UpdateRecognizeListen(a.micSeq, 4*time.Second, level, level > 0)
				a.SyncStore()
				if got := bounds(locales.RecognizeStop()); got != idle {
					t.Fatalf("target moved at level %.2f: %v -> %v", level, idle, got)
				}
			}
			if err := tt.Click(locales.RecognizeStop()); err != nil {
				t.Fatal(err)
			}
			if got := bounds(locales.RecognizeListen()); got != idle {
				t.Fatalf("target moved after stop: %v -> %v", idle, got)
			}
			for _, msg := range []string{locales.RecognizeInvalidFile(), locales.RecognizeFileTooLarge(512)} {
				a.beginRecognizeFileRead()(RecognizeFile{}, msg)
				if r := bounds(msg); r.H > 20 {
					t.Errorf("%s file error wraps: %v", loc, r)
				}
				if got := bounds(locales.RecognizeListen()); got != idle {
					t.Errorf("target moved on file error: %v -> %v", idle, got)
				}
			}
			assertNoHorizontalOverflowAccess(t, tt, loc, 1280)
			tt.Resize(390, 844)
			bounds(locales.RecognizeListen())
			assertNoHorizontalOverflowAccess(t, tt, loc, 390)
			assertNoTesterDiagnostics(t, tt)
		})
	}
}

func TestRecognizeEditionsAndRecentMatches(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Screen = ScreenRecognize
	a.Store.Conn.Phase = client.Live
	r := &a.Store.Recognize
	r.Result = &client.RecognizeResult{Matched: true, Song: &client.SearchHit{Name: "Song", ArtistName: "Artist", AlbumID: "1", AlbumName: "Record"}, Editions: []client.SearchHit{
		{AlbumName: "One"}, {AlbumName: "Two"}, {AlbumName: "Three"}, {AlbumName: "Fourth release"},
	}}
	r.History = []store.RecognizeHistoryEntry{{Source: "mic", Result: client.RecognizeResult{
		Matched: true, Match: client.RecognizeMatch{Matched: true, Title: "Previous song", Artist: "Previous artist"},
	}}}
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%v: %v", err, tt.Texts())
		}
		for range 4 {
			tt.Frame()
		}
	}
	for range 4 {
		tt.Frame()
	}
	if tt.HasText("Fourth release") {
		t.Fatal("extra editions visible before expansion")
	}
	click(locales.RecognizeShowMoreEditions("1"))
	if !tt.HasText("Fourth release") {
		t.Fatal("missing expanded edition")
	}
	click(locales.RecognizeShowLessEditions())
	if tt.HasText("Fourth release") {
		t.Fatal("extra editions remain after collapse")
	}
	click(locales.RecognizeHistory())
	click("Previous song")
	if r.Result == nil || r.Result.Match.Title != "Previous song" || !tt.HasText(locales.RecognizeSearchCatalog()) {
		t.Fatalf("history did not restore an unmapped match: %v", tt.Texts())
	}
	click(locales.RecognizeHistory())
	click(locales.RecognizeClearHistory())
	if len(r.History) != 0 || r.Result == nil || r.Result.Match.Title != "Previous song" {
		t.Fatalf("clearing history changed the active result: %+v", r)
	}
	assertNoTesterDiagnostics(t, tt)
}

func TestRecognizeFirstFrameMatchesSettledLayout(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	cases := []struct {
		name         string
		w, h         float32
		titleBarH    float32
		coldStart    bool
		wantDiameter float32
	}{
		{name: "desktop", w: 1280, h: 800, wantDiameter: 176},
		{name: "desktop_tall_titlebar", w: 1280, h: 800, titleBarH: 60, wantDiameter: 176},
		{name: "desktop_cold_start", w: 1280, h: 800, coldStart: true, wantDiameter: 176},
		{name: "short_desktop", w: 1280, h: 480, wantDiameter: 136},
		{name: "phone", w: 390, h: 844, wantDiameter: 136},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newTestApp(remoteSettings())
			a.PageMotion = true
			if tc.coldStart {
				a.Screen = ScreenRecognize
			} else {
				a.Screen = ScreenQueue
			}
			a.Store.Conn.Phase = client.Live
			a.PickRecognizeFile = func(RecognizeFileReady) {}
			a.CanCaptureSystemAudio = func() bool { return true }
			a.StartAudioCapture = func(_ AudioCaptureSource, _ func([]int16, float32), _ func(string)) (func(), error) {
				return func() {}, nil
			}
			tt := ui.NewTester(a.View, tc.w, tc.h)
			defer tt.Close()
			tt.SetScale(2)
			if tc.titleBarH > 0 {
				tt.SetTitleBar(ui.TitleBar{Height: tc.titleBarH, Left: 78})
			}
			if !tc.coldStart {
				for range 3 {
					tt.Advance(16 * time.Millisecond)
				}
				a.Go(ScreenRecognize)
			}
			tt.Frame()
			read := func(label string) ui.Rect {
				t.Helper()
				r, ok := tt.Find(label)
				if !ok || r.W <= 0 || r.H <= 0 {
					t.Fatalf("%q missing: %v", label, tt.Texts())
				}
				return r
			}
			f1Med := read(locales.RecognizeListen())
			f1Title := read(locales.RecognizeEmptyTitle())
			f1Mic := read(locales.RecognizeSourceMic())
			if f1Med.W != tc.wantDiameter || f1Med.H != tc.wantDiameter {
				t.Fatalf("frame 1 medallion size = %.1fx%.1f, want %.1fx%.1f", f1Med.W, f1Med.H, tc.wantDiameter, tc.wantDiameter)
			}

			for step := 2; step <= 4; step++ {
				tt.Advance(16 * time.Millisecond)
				if got := read(locales.RecognizeListen()); got != f1Med {
					t.Fatalf("frame %d medallion jumped: frame 1 %v -> frame %d %v", step, f1Med, step, got)
				}
				if got := read(locales.RecognizeEmptyTitle()); got != f1Title {
					t.Fatalf("frame %d title jumped: frame 1 %v -> frame %d %v", step, f1Title, step, got)
				}
				if got := read(locales.RecognizeSourceMic()); got != f1Mic {
					t.Fatalf("frame %d source control jumped: frame 1 %v -> frame %d %v", step, f1Mic, step, got)
				}
			}
			assertNoTesterDiagnostics(t, tt)
		})
	}
}
