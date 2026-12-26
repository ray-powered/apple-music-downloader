package ui

import (
	"bytes"
	"context"
	"fmt"
	"image/color"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/listening"
	wallpaperui "amdl/apps/desktop/internal/ui/wallpaper"
)

// TestAstraR4_1_CanceledOrEvictedInflightDoesNotOverwriteNewCache reproduces R4-1:
// Once an earlier in-flight request for key 0 is evicted/canceled and a newer
// request populates key 0 with a blue image, unblocking the stale request so it
// returns a red image must NEVER overwrite the newer blue cache entry (tested
// for both network getEntry and getEntryFromBytes paths).
func TestAstraR4_1_CanceledOrEvictedInflightDoesNotOverwriteNewCache(t *testing.T) {
	t.Parallel()

	redPNG := encodeSolidPNG(t, color.RGBA{255, 0, 0, 255})
	bluePNG := encodeSolidPNG(t, color.RGBA{0, 0, 255, 255})

	t.Run("network_fetch", func(t *testing.T) {
		wc := wallpaperui.NewCache()
		key0 := "album:https://example.invalid/r4-1-key-0.png"
		releaseOld := make(chan struct{})
		oldStarted := make(chan struct{})
		oldDone := make(chan struct{}, 1)

		// 1. Start stale request for key 0 that ignores ctx cancel and returns red when unblocked.
		wc.GetEntry(key0, func(_ context.Context, _ string) ([]byte, error) {
			close(oldStarted)
			<-releaseOld
			return redPNG, nil
		}, key0, false, func() {
			select {
			case oldDone <- struct{}{}:
			default:
			}
		})
		<-oldStarted

		// 2. Abandon key 0 and flood 32 other blocked keys so key 0's stale request is evicted & canceled.
		wc.ClearError(key0)
		releaseFlood := make(chan struct{})
		t.Cleanup(func() { close(releaseFlood) })
		for i := 1; i <= wallpaperCacheKeep*2; i++ {
			k := fmt.Sprintf("album:https://example.invalid/r4-1-flood-%d.png", i)
			if i > 1 {
				wc.ClearError(fmt.Sprintf("album:https://example.invalid/r4-1-flood-%d.png", i-1))
			}
			wc.GetEntry(k, func(ctx context.Context, _ string) ([]byte, error) {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-releaseFlood:
					return nil, context.DeadlineExceeded
				}
			}, k, false, nil)
		}

		// 3. Re-fetch key 0 cleanly -> returns blue PNG and populates cache.
		newDone := make(chan struct{}, 1)
		wc.GetEntry(key0, func(context.Context, string) ([]byte, error) {
			return bluePNG, nil
		}, key0, false, func() {
			select {
			case newDone <- struct{}{}:
			default:
			}
		})
		select {
		case <-newDone:
		case <-time.After(3 * time.Second):
			t.Fatal("fresh blue fetch timed out")
		}
		entBlue, errText := wc.GetCached(key0)
		if entBlue == nil || errText != "" {
			t.Fatalf("expected blue entry cached, got ent=%v err=%q", entBlue, errText)
		}
		if stats := wc.EntryStats(entBlue); stats.AvgColor.B < 200 || stats.AvgColor.R > 30 {
			t.Fatalf("expected blue avgColor before stale release, got %v", stats.AvgColor)
		}

		// 4. Release stale red request -> MUST NOT overwrite cached blue entry.
		close(releaseOld)
		select {
		case <-oldDone:
		case <-time.After(3 * time.Second):
			t.Fatal("stale red request callback did not fire")
		}
		entAfter, _ := wc.GetCached(key0)
		if entAfter == nil {
			t.Fatal("blue cache entry disappeared after stale red completion")
		}
		if stats := wc.EntryStats(entAfter); stats.AvgColor.B < 200 || stats.AvgColor.R > 30 {
			t.Fatalf("stale canceled red request overwrote cached blue entry: avgColor=%v", stats.AvgColor)
		}
	})

	t.Run("from_bytes", func(t *testing.T) {
		wc := wallpaperui.NewCache()
		key0 := "album:https://example.invalid/r4-1-bytes-0.png"

		// Force a stale inflight entry for key0 that gets evicted, while a
		// racing getEntryFromBytes completes after key0 was already replaced
		// with blue via putBytes.
		releaseOld := make(chan struct{})
		oldStarted := make(chan struct{})
		oldDone := make(chan struct{}, 1)
		wc.GetEntry(key0, func(_ context.Context, _ string) ([]byte, error) {
			close(oldStarted)
			<-releaseOld
			return redPNG, nil
		}, key0, false, func() {
			select {
			case oldDone <- struct{}{}:
			default:
			}
		})
		<-oldStarted

		// Directly overwrite key0 with blue bytes (simulating putBytes / fresh decode).
		if _, err := wc.PutBytes(key0, bluePNG); err != nil {
			t.Fatal(err)
		}
		close(releaseOld)
		select {
		case <-oldDone:
		case <-time.After(3 * time.Second):
			t.Fatal("stale request did not finish")
		}
		entAfter, _ := wc.GetCached(key0)
		if entAfter == nil {
			t.Fatal("expected blue entry to stay cached")
		}
		if stats := wc.EntryStats(entAfter); stats.AvgColor.B < 200 || stats.AvgColor.R > 30 {
			t.Fatalf("stale completion overwrote putBytes blue entry: avgColor=%v", stats.AvgColor)
		}

		// Also verify an evicted getEntryFromBytes attempt cannot overwrite a newer entry.
		key1 := "album:https://example.invalid/r4-1-bytes-1.png"
		doneRed := make(chan struct{}, 1)
		wc.GetEntryFromBytes(key1, redPNG, false, func() {
			select {
			case doneRed <- struct{}{}:
			default:
			}
		})
		// Immediately replace key1 with blue before red decode finishes (or right after):
		// test deterministic eviction by checking that an already-evicted inflight req
		// cannot write back.
		wc.Mu.Lock()
		if wc.Inflight[key1] != nil {
			wc.RemoveInflightLocked(key1)
		}
		wc.Mu.Unlock()
		if _, err := wc.PutBytes(key1, bluePNG); err != nil {
			t.Fatal(err)
		}
		select {
		case <-doneRed:
		case <-time.After(3 * time.Second):
			t.Fatal("evicted getEntryFromBytes did not finish")
		}
		ent1, _ := wc.GetCached(key1)
		if ent1 == nil {
			t.Fatal("expected blue entry for key1")
		}
		if stats := wc.EntryStats(ent1); stats.AvgColor.B < 200 || stats.AvgColor.R > 30 {
			t.Fatalf("evicted getEntryFromBytes overwrote blue entry: avgColor=%v", stats.AvgColor)
		}
	})
}

// TestAstraR4_2_FiveCoverInterruptReentryZeroJump reproduces R4-2:
// Prewarming 5 distinct covers (A/C/D/E blue, B green) and stepping every 155ms
// through A -> B -> C -> D -> E -> B must extract B into currStart BEFORE
// capping the remaining outgoing stack to 4 slots so re-entering visible B
// produces <= 2 channel delta on both Blur=26 and Blur=0.
func TestAstraR4_2_FiveCoverInterruptReentryZeroJump(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	bluePNG := encodeSolidPNG(t, color.RGBA{35, 95, 240, 255})
	greenPNG := encodeSolidPNG(t, color.RGBA{35, 215, 95, 255})
	urls := [5]string{
		"https://example.test/r4-2-a-blue/{w}x{h}bb.png",
		"https://example.test/r4-2-b-green/{w}x{h}bb.png",
		"https://example.test/r4-2-c-blue/{w}x{h}bb.png",
		"https://example.test/r4-2-d-blue/{w}x{h}bb.png",
		"https://example.test/r4-2-e-blue/{w}x{h}bb.png",
	}

	for _, blur := range []float32{26, 0} {
		name := "blur26"
		if blur == 0 {
			name = "blur0"
		}
		t.Run(name, func(t *testing.T) {
			a, _ := newTestApp(remoteSettings())
			a.Theme = "dark"
			a.PageMotion = true
			a.FlatBackdrop = true
			a.EdgeFades = false

			th := BuiltinThemeByID("album-glass").Clone()
			th.ID = "r4-2-" + name
			th.Background.Blur = ptrFloat32(blur)
			a.Store.SaveCustomTheme(th, true, nil)

			artPosted := make(chan func(), 128)
			a.Art = artwork.NewWith(func(fn func()) { artPosted <- fn }, roundTripFunc(func(req *http.Request) (*http.Response, error) {
				body := bluePNG
				if bytes.Contains([]byte(req.URL.Path), []byte("r4-2-b-green")) {
					body = greenPNG
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"image/png"}},
					Body:       io.NopCloser(bytes.NewReader(body)),
				}, nil
			}))
			a.wallpapers = wallpaperui.NewCache()
			for i, u := range urls {
				raw := bluePNG
				if i == 1 {
					raw = greenPNG
				}
				if _, err := a.wallpapers.PutBytes("album:"+u, raw); err != nil {
					t.Fatal(err)
				}
				if blur > 0 {
					if ent, _ := a.wallpapers.GetCached("album:" + u); ent != nil {
						a.wallpapers.BlurPair(ent, blur)
					}
				}
			}

			p := NewPlayback()
			p.Available.Set(true)
			a.Player = p
			a.SyncStore()

			tt := ui.NewTester(a.View, 640, 400)
			t.Cleanup(tt.Close)
			tt.SetScale(1)
			tt.SetDark(true)
			tt.Frame()

			drain := func() {
				for {
					select {
					case fn := <-artPosted:
						fn()
					default:
						return
					}
				}
			}
			settle := func() {
				for range 12 {
					drain()
					tt.Advance(80 * time.Millisecond)
				}
			}
			maxDiff := func(x, y color.RGBA) int {
				return max(absInt(int(x.R)-int(y.R)), max(absInt(int(x.G)-int(y.G)), absInt(int(x.B)-int(y.B))))
			}

			tracks := make([]listening.Track, 5)
			for i, u := range urls {
				tracks[i] = listening.Track{
					ID: fmt.Sprintf("t-%d", i), Title: fmt.Sprintf("T%d", i),
					Artist: "A", Album: fmt.Sprintf("A%d", i), Cover: u, Duration: 180 * time.Second,
				}
			}
			// Prime sharp art cache once when blur == 0 so every switch starts immediately.
			if blur == 0 {
				p.Begin(tracks, listening.Start{Index: 0})
				for i := range 5 {
					p.Update(listening.Status{ID: tracks[i].ID, Index: i, Playing: true, Duration: 180 * time.Second})
					settle()
				}
			}

			// Settle on A, then step every 155ms: B -> C -> D -> E -> B.
			p.Begin(tracks, listening.Start{Index: 0})
			p.Update(listening.Status{ID: tracks[0].ID, Index: 0, Playing: true, Duration: 180 * time.Second})
			settle()

			seq := []int{1, 2, 3, 4, 1}
			for stepIdx, idx := range seq {
				before := testPixel(t, tt, 620, 380)
				p.Update(listening.Status{ID: tracks[idx].ID, Index: idx, Playing: true, Duration: 180 * time.Second})
				drain()
				tt.Frame()
				after := testPixel(t, tt, 620, 380)
				if stepIdx == len(seq)-1 {
					if d := maxDiff(before, after); d > 2 {
						t.Fatalf("re-entry E->B after 5-cover chain jumped by %d > 2: before=%v after=%v", d, before, after)
					}
					t.Logf("%s: E->B re-entry channel delta = %d (before=%v after=%v)", name, maxDiff(before, after), before, after)
				}
				t0 := a.uiCtx().Now()
				advanceToElapsed(t, tt, a.uiCtx(), t0, 155*time.Millisecond)
			}
		})
	}
}
