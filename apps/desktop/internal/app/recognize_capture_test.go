package app

import (
	"context"
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/mode"
	appui "amdl/apps/desktop/internal/ui"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

func TestRecognizeQuitReleasesCapture(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	s := mode.DefaultSettings()
	s.Mode = mode.Remote
	a := newInitialScreenTestApp(t, s, "2.5.0")
	a.view.Art = artwork.New(func(fn func()) { fn() })
	a.view.Screen, a.view.Theme, a.store.Conn.Phase = appui.ScreenRecognize, "dark", client.Live
	closes := 0
	a.view.StartAudioCapture = func(_ appui.AudioCaptureSource, _ func([]int16, float32), _ func(string)) (func(), error) {
		return func() { closes++ }, nil
	}
	tt := ui.NewTesterWith(a.view.View, 1280, 800, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click(locales.RecognizeListen()); err != nil {
		t.Fatal(err)
	}
	if !a.store.Recognize.Listening {
		t.Fatal("expected active capture")
	}
	a.quit()
	a.quit()
	if closes != 1 || a.store.Recognize.Listening {
		t.Fatalf("quit: closes=%d, listening=%t", closes, a.store.Recognize.Listening)
	}
}

func TestDecodeRecognizeClipCancellation(t *testing.T) {
	t.Parallel()
	for _, step := range []string{"before", "during", "queued", "error", "success"} {
		t.Run(step, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if step == "before" {
				cancel()
			}
			var decoded, delivered bool
			var pending func()
			decodeRecognizeClip(ctx, func(worker context.Context) ([]int16, error) {
				decoded = true
				if worker != ctx {
					t.Fatal("decoder lost the request context")
				}
				if step == "during" {
					cancel()
				}
				if step == "error" {
					return nil, errors.New("unreadable")
				}
				return make([]int16, 32), nil
			}, func(fn func()) { pending = fn }, func(pcm []int16, msg string) {
				delivered = true
				if step == "error" {
					if msg != "unreadable" || pcm != nil {
						t.Errorf("decode error %q, samples %d", msg, len(pcm))
					}
				} else if msg != "" || len(pcm) != 32 {
					t.Errorf("result %q, samples %d", msg, len(pcm))
				}
			})
			if step == "queued" {
				cancel()
			}
			if pending != nil {
				pending()
			}
			if decoded != (step != "before") || (pending != nil) != (step != "before" && step != "during") || delivered != (step == "success" || step == "error") {
				t.Fatalf("decoded=%t queued=%t delivered=%t", decoded, pending != nil, delivered)
			}
		})
	}
}
