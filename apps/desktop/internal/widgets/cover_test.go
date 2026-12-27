package widgets

import (
	"amdl/apps/desktop/internal/testkit"
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// redVideo is a video of one red frame, again and again.
type redVideo struct{}

func (redVideo) Next() (ui.VideoFrame, error) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for i := range 4 {
		img.Set(i%2, i/2, color.RGBA{255, 0, 0, 255})
	}
	return ui.VideoFrame{Image: img}, nil
}

func (redVideo) Rewind() error { return nil }

func TestMotionCoverResumesWithSamePlayer(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, kind := range []string{"static", "reactive"} {
		t.Run(kind, func(t *testing.T) {
			p, err := ui.NewVideoPlayer(redVideo{})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			cv := Cover{Size: 40, Placeholder: style.Hex("#0000ff"), Video: p}
			tt := ui.NewTester(func() {
				if kind == "static" {
					cv.Show()
				} else {
					ShowCover(func() Cover { return cv })
				}
			}, 40, 40)
			defer tt.Close()
			red := func() uint8 {
				tt.Advance(time.Second)
				return testkit.RenderImage(t, tt).RGBAAt(20, 20).R
			}
			if r := red(); r < 250 {
				t.Fatalf("initial video red = %d", r)
			}
			p.Pause()
			if r := red(); r > 5 {
				t.Fatalf("paused poster red = %d", r)
			}
			p.Play()
			if r := red(); r < 250 {
				t.Fatalf("resumed video red = %d", r)
			}
		})
	}
}

// A motion cover that goes, as the pointer leaves a recent cover, fades
// out over its still as it fades in, rather than leaving at once.
func TestTheMotionCoverFadesOut(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	p, err := ui.NewVideoPlayer(redVideo{})
	if err != nil {
		t.Fatal(err)
	}
	video := ui.NewSignal(p)
	tt := ui.NewTester(func() {
		ShowCover(func() Cover {
			return Cover{Placeholder: style.Hex("#0000ff"), Size: 40, Video: video.Get()}
		})
	}, 40, 40)
	redness := func() uint8 { img := testkit.RenderImage(t, tt); return img.Pix[img.PixOffset(20, 20)] }
	tt.Advance(time.Second)
	if r := redness(); r < 250 {
		t.Fatalf("the playing cover shows red %d, not its video", r)
	}
	video.Set(nil)
	tt.Frame()
	if r := redness(); r < 200 {
		t.Errorf("the frame the video went in, the cover shows red %d: it left at once", r)
	}
	tt.Advance(time.Second)
	if r := redness(); r > 5 {
		t.Errorf("a second after the video went, the cover still shows red %d", r)
	}
}

// halves is a still, black on its left half and white on its right.
func halves() ui.ImageSource {
	img := image.NewRGBA(image.Rect(0, 0, 200, 200))
	for y := range 200 {
		for x := range 200 {
			v := uint8(0)
			if x >= 100 {
				v = 255
			}
			img.Set(x, y, color.RGBA{v, v, v, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	src, err := ui.DecodeImage(buf.Bytes())
	if err != nil {
		panic(err)
	}
	return src
}

// The motion cover fades in cleanly over the static still: mid-fade the still
// underneath remains sharp (no blur or scale), its edges stay covered, and the
// transition completes over coverSwap.
func TestTheMotionCoverFadesInCleanlyOverTheStill(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	p, err := ui.NewVideoPlayer(redVideo{})
	if err != nil {
		t.Fatal(err)
	}
	video := ui.NewSignal[*ui.VideoPlayer](nil)
	still := halves()
	tt := ui.NewTester(func() {
		ShowCover(func() Cover {
			return Cover{Image: still, Placeholder: style.Hex("#0000ff"), Size: 200, Color: 1, Video: video.Get()}
		})
	}, 200, 200)
	tt.Advance(time.Second)
	px := func(x, y int) color.RGBA {
		img := testkit.RenderImage(t, tt)
		s := img.Bounds().Dx() / 200
		return img.RGBAAt(x*s, y*s)
	}
	sharp := int(px(100, 100).G) - int(px(99, 100).G)
	video.Set(p)
	tt.Frame()
	tt.Advance(coverSwap / 2)
	// Over the white half, the red video leaves green as the still shows.
	left := int(px(150, 100).G)
	if left < 40 || left > 215 {
		t.Fatalf("mid-fade the still shows green %d of 255 through the video: not half way", left)
	}
	if soft, sharpNow := int(px(100, 100).G)-int(px(99, 100).G), sharp*left/255; soft < sharpNow*95/100 {
		t.Errorf("mid-fade the still's edge steps by %d from one DIP to the next, softer than unblurred (%d): it should not blur or scale", soft, sharpNow)
	}
	for _, at := range [][2]int{{1, 1}, {198, 1}, {1, 198}, {198, 198}, {100, 1}} {
		if b := px(at[0], at[1]).B; b > 40 && px(at[0], at[1]).R < 200 {
			t.Errorf("mid-fade the cover's edge at %v shows the placeholder's blue %d", at, b)
		}
	}
	tt.Advance(coverSwap/2 + 50*time.Millisecond)
	if g := px(150, 100).G; g > 5 {
		t.Errorf("after coverSwap, the still still shows green %d through the video", g)
	}
}

// failingRedVideo delivers one red frame and then reports a decode error.
type failingRedVideo struct{ n int }

func (f *failingRedVideo) Next() (ui.VideoFrame, error) {
	if f.n > 0 {
		return ui.VideoFrame{}, errors.New("decode failed")
	}
	f.n++
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for i := range 4 {
		img.Set(i%2, i/2, color.RGBA{255, 0, 0, 255})
	}
	return ui.VideoFrame{Image: img, Duration: time.Millisecond}, nil
}

func (f *failingRedVideo) Rewind() error { return nil }

// When a video player hits an asynchronous decode error, Cover fades back to
// its still placeholder rather than freezing on a broken player.
func TestCoverFadesBackToStillOnVideoError(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	synctest.Test(t, testCoverFadesBackToStillOnVideoError)
}

func testCoverFadesBackToStillOnVideoError(t *testing.T) {
	p, err := ui.NewVideoPlayer(&failingRedVideo{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	tt := ui.NewTester(func() {
		Cover{Placeholder: style.Hex("#0000ff"), Size: 40, Video: p}.Show()
	}, 40, 40)
	redness := func() uint8 { img := testkit.RenderImage(t, tt); return img.Pix[img.PixOffset(20, 20)] }
	// Let the decoder enqueue the failure before the next frame consumes it.
	synctest.Wait()
	tt.Advance(5 * time.Millisecond)
	synctest.Wait()
	if p.Err() == nil {
		t.Fatal("video player never reported its decode error")
	}
	tt.Advance(time.Second)
	if r := redness(); r > 5 {
		t.Errorf("after video error, cover still shows red %d instead of falling back to still", r)
	}
}

// ShowCover's Place callback must allow negative X and Y offsets so flying
// covers can pull up and left from their resting layout slot.
func TestShowCoverPlaceAllowsNegativeOffsets(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	dx := ui.NewSignal[float32](-32)
	dy := ui.NewSignal[float32](-78)
	tt := ui.NewTester(func() {
		ui.Box().Style(style.Width(240), style.Height(240), style.Background(style.RGB(255, 255, 255))).Children(func() {
			ui.Box().Style(style.Position(style.Absolute), style.Left(60), style.Top(100)).Children(func() {
				ShowCover(func() Cover {
					return Cover{
						Placeholder: style.RGB(220, 40, 40),
						Size:        100,
						Color:       1,
						Place: func(ui.Element) Placement {
							return Placement{X: dx.Get(), Y: dy.Get(), Scale: 0.7, Radius: 8}
						},
					}
				})
			})
		})
	}, 240, 240)
	tt.SetScale(1)
	tt.Frame()

	img := testkit.RenderImage(t, tt)
	// Placed at (60-32, 100-78) = (28, 22), size 70x70 -> inside (40, 35) must be red.
	if c := img.RGBAAt(40, 35); c.R < 180 || c.G > 80 {
		t.Fatalf("expected red cover at negative-offset target (40,35), got %v", c)
	}
	// Slot's unplaced lower-right corner (145, 185) must stay white background.
	if c := img.RGBAAt(145, 185); c.R < 230 || c.G < 230 || c.B < 230 {
		t.Fatalf("expected white background at unplaced slot corner (145,185), got %v", c)
	}
}

func solidBitmap(c color.RGBA) ui.ImageSource {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			img.Set(x, y, c)
		}
	}
	return ui.NewBitmap(img)
}

// TestShowCoverPresignedRotationAvoidsHoldChurn verifies that rotating a
// presigned URL signature whose ArtKey stays identical does not release or
// re-acquire the HoldArt registration.
func TestShowCoverPresignedRotationAvoidsHoldChurn(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	urlSig := ui.NewSignal("https://cdn.test/pl/image?X-Amz-Signature=aaaa")
	artSig := ui.NewSignal[ui.ImageSource](solidBitmap(color.RGBA{220, 20, 20, 255}))
	holdCalls, releaseCalls := 0, 0
	tt := ui.NewTester(func() {
		ShowCover(func() Cover {
			return Cover{
				ArtTemplate: urlSig.Get(),
				ArtPx:       128,
				HoldArt: func(string, int) (*ui.Signal[ui.ImageSource], func()) {
					holdCalls++
					return artSig, func() { releaseCalls++ }
				},
				ArtKey: func(tpl string, px int) (string, int) {
					return "https://cdn.test/pl/image", 0
				},
				Placeholder: style.RGB(0, 0, 255),
				Size:        40,
				Color:       1,
			}
		})
	}, 40, 40)
	tt.SetScale(1)
	tt.Frame()
	if holdCalls != 1 || releaseCalls != 0 {
		t.Fatalf("initial mount: holdCalls=%d releaseCalls=%d, want 1, 0", holdCalls, releaseCalls)
	}

	urlSig.Set("https://cdn.test/pl/image?X-Amz-Signature=bbbb")
	tt.Frame()
	if holdCalls != 1 || releaseCalls != 0 {
		t.Fatalf("after presigned rotation: holdCalls=%d releaseCalls=%d, want 1, 0", holdCalls, releaseCalls)
	}

	tt.Close()
	if releaseCalls != 1 {
		t.Fatalf("after unmount: releaseCalls=%d, want 1", releaseCalls)
	}
}

// TestShowCoverPresignedRotationCallsUpdateArtSourceWithoutHoldChurn verifies
// that rotating a presigned URL notifies UpdateArtSource with the fresh URL
// without releasing or re-acquiring the active HoldArt registration.
func TestShowCoverPresignedRotationCallsUpdateArtSourceWithoutHoldChurn(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	urlSig := ui.NewSignal("https://cdn.test/pl/image?X-Amz-Signature=expired")
	artSig := ui.NewSignal[ui.ImageSource](nil)
	holdCalls, releaseCalls := 0, 0
	var updated []string
	tt := ui.NewTester(func() {
		ShowCover(func() Cover {
			return Cover{
				ArtTemplate: urlSig.Get(),
				ArtPx:       256,
				HoldArt: func(string, int) (*ui.Signal[ui.ImageSource], func()) {
					holdCalls++
					return artSig, func() { releaseCalls++ }
				},
				ArtKey: func(string, int) (string, int) {
					return "https://cdn.test/pl/image", 256
				},
				UpdateArtSource: func(tpl string, _ int) {
					updated = append(updated, tpl)
				},
				Placeholder: style.RGB(0, 0, 255),
				Size:        40,
				Color:       1,
			}
		})
	}, 40, 40)
	tt.SetScale(1)
	tt.Frame()
	if holdCalls != 1 || releaseCalls != 0 || len(updated) != 0 {
		t.Fatalf("initial mount: hold=%d rel=%d updated=%v", holdCalls, releaseCalls, updated)
	}

	fresh := "https://cdn.test/pl/image?X-Amz-Signature=fresh"
	urlSig.Set(fresh)
	tt.Frame()
	if holdCalls != 1 || releaseCalls != 0 {
		t.Fatalf("after rotation: hold=%d rel=%d, want 1, 0", holdCalls, releaseCalls)
	}
	if len(updated) != 1 || updated[0] != fresh {
		t.Fatalf("UpdateArtSource calls = %v, want [%q]", updated, fresh)
	}
	tt.Close()
}

// TestShowCoverSameEntityURLChangeKeepsOldImageUntilNewDecodes verifies that
// when the same EntityKey switches to a brand-new artwork URL (e.g. edited
// playlist cover or refreshed artwork path), the previous image stays visible
// with zero blank gap until the new image finishes decoding, while switching to
// a different EntityKey never leaks the old entity's cover.
func TestShowCoverSameEntityURLChangeKeepsOldImageUntilNewDecodes(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	type state struct {
		entity string
		url    string
	}
	cur := ui.NewSignal(state{entity: "playlists:p.1", url: "https://cdn.test/cover-old"})
	sigs := map[string]*ui.Signal[ui.ImageSource]{
		"https://cdn.test/cover-old":   ui.NewSignal[ui.ImageSource](solidBitmap(color.RGBA{220, 30, 30, 255})),
		"https://cdn.test/cover-new":   ui.NewSignal[ui.ImageSource](nil),
		"https://cdn.test/cover-other": ui.NewSignal[ui.ImageSource](nil),
	}
	tt := ui.NewTester(func() {
		ShowCover(func() Cover {
			st := cur.Get()
			return Cover{
				ArtTemplate: st.url,
				ArtPx:       256,
				EntityKey:   st.entity,
				HoldArt: func(tpl string, _ int) (*ui.Signal[ui.ImageSource], func()) {
					return sigs[tpl], func() {}
				},
				ArtKey: func(tpl string, px int) (string, int) {
					return tpl, px
				},
				Placeholder: style.RGB(20, 40, 220),
				Size:        40,
				Color:       1,
			}
		})
	}, 40, 40)
	defer tt.Close()
	tt.SetScale(1)
	tt.Frame()

	// Initial red cover shows immediately.
	if c := testkit.RenderImage(t, tt).RGBAAt(20, 20); c.R < 180 || c.B > 80 {
		t.Fatalf("initial pixel = %v, want red", c)
	}

	// Same playlist gets a brand-new artwork URL whose decode is still pending:
	// must keep showing old red cover, never flashing the blue placeholder.
	cur.Set(state{entity: "playlists:p.1", url: "https://cdn.test/cover-new"})
	tt.Frame()
	if c := testkit.RenderImage(t, tt).RGBAAt(20, 20); c.R < 180 || c.B > 80 {
		t.Fatalf("during same-entity cover replacement pixel = %v, flashed placeholder instead of holding old cover", c)
	}

	// Once the new cover finishes decoding, it replaces the old cover cleanly.
	sigs["https://cdn.test/cover-new"].Set(solidBitmap(color.RGBA{30, 210, 40, 255}))
	tt.Frame()
	if c := testkit.RenderImage(t, tt).RGBAAt(20, 20); c.G < 180 || c.R > 80 {
		t.Fatalf("after replacement decoded pixel = %v, want green", c)
	}

	// Switching to a different entity must NOT inherit the previous entity's cover.
	cur.Set(state{entity: "playlists:p.2", url: "https://cdn.test/cover-other"})
	tt.Frame()
	if c := testkit.RenderImage(t, tt).RGBAAt(20, 20); c.B < 180 || c.G > 80 {
		t.Fatalf("different entity inherited previous entity cover: pixel = %v, want blue placeholder", c)
	}
}

// TestShowCoverCrossBucketResizeAvoidsPlaceholderFlash verifies that resizing a
// cover across artwork pixel buckets keeps the previously decoded bucket visible
// until the larger bucket finishes decoding (zero placeholder flash).
func TestShowCoverCrossBucketResizeAvoidsPlaceholderFlash(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	pxSig := ui.NewSignal(100)
	sig128 := ui.NewSignal[ui.ImageSource](solidBitmap(color.RGBA{220, 30, 30, 255}))
	sig512 := ui.NewSignal[ui.ImageSource](nil)
	released := map[int]int{}

	tt := ui.NewTester(func() {
		ShowCover(func() Cover {
			px := pxSig.Get()
			return Cover{
				ArtTemplate: "https://cdn.test/alb/{w}x{h}bb.jpg",
				ArtPx:       px,
				HoldArt: func(_ string, p int) (*ui.Signal[ui.ImageSource], func()) {
					if p <= 128 {
						return sig128, func() { released[128]++ }
					}
					return sig512, func() { released[512]++ }
				},
				ArtKey: func(tpl string, p int) (string, int) {
					if p <= 128 {
						return tpl, 128
					}
					return tpl, 512
				},
				Placeholder: style.RGB(20, 40, 220),
				Size:        40,
				Color:       1,
			}
		})
	}, 40, 40)
	tt.SetScale(1)
	tt.Frame()

	// Initial 128px red image shows.
	if c := testkit.RenderImage(t, tt).RGBAAt(20, 20); c.R < 180 || c.B > 80 {
		t.Fatalf("initial 128px pixel = %v, want red", c)
	}

	// Cross-bucket resize to 512px while sig512 is still nil: must keep red,
	// never flashing the blue placeholder.
	pxSig.Set(400)
	tt.Frame()
	if c := testkit.RenderImage(t, tt).RGBAAt(20, 20); c.R < 180 || c.B > 80 {
		t.Fatalf("during 512px load pixel = %v, flashed placeholder instead of retaining 128px image", c)
	}
	if released[128] != 1 {
		t.Errorf("expected 128px hold to be released once after 512px acquired, got %d", released[128])
	}

	// Once 512px resolves with green, cover updates to green.
	sig512.Set(solidBitmap(color.RGBA{30, 210, 40, 255}))
	tt.Frame()
	if c := testkit.RenderImage(t, tt).RGBAAt(20, 20); c.G < 180 || c.R > 80 {
		t.Fatalf("after 512px resolve pixel = %v, want green", c)
	}

	tt.Close()
	if released[512] != 1 {
		t.Errorf("expected 512px hold to be released on unmount, got %d", released[512])
	}
}

// A recycled library cover keeps its last picture across a display change,
// but never across an item change, even if the old decode lands late.
func TestShowArtworkFollowsTheItemAndResolution(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	type request struct {
		url string
		px  int
	}
	first, larger, other := request{"one", 128}, request{"one", 384}, request{"two", 384}
	current := ui.NewSignal(first)
	pictures := map[request]*ui.Signal[ui.ImageSource]{
		first:  ui.NewSignal[ui.ImageSource](solidBitmap(color.RGBA{255, 0, 0, 255})),
		larger: ui.NewSignal[ui.ImageSource](nil),
		other:  ui.NewSignal[ui.ImageSource](nil),
	}
	held := map[request]int{}
	tt := ui.NewTester(func() {
		Cover{
			Size: 40, Color: 1, Placeholder: style.RGB(0, 0, 255),
			HoldArt: func(url string, px int) (*ui.Signal[ui.ImageSource], func()) {
				key := request{url, px}
				held[key]++
				return pictures[key], func() { held[key]-- }
			},
		}.ShowArtwork(func() (string, int) {
			r := current.Get()
			return r.url, r.px
		})
	}, 40, 40)
	tt.SetScale(1)
	pixel := func() color.RGBA {
		tt.Frame()
		return testkit.RenderImage(t, tt).RGBAAt(20, 20)
	}
	if c := pixel(); c.R < 240 {
		t.Errorf("cached image flashed on mount: %v", c)
	}
	current.Set(larger)
	if c := pixel(); c.R < 240 || held[first] != 0 || held[larger] != 1 {
		t.Errorf("higher resolution pending: %v, holds %v", c, held)
	}
	current.Set(other)
	if c := pixel(); c.B < 240 || held[larger] != 0 || held[other] != 1 {
		t.Errorf("new item inherited the previous image: %v, holds %v", c, held)
	}
	pictures[larger].Set(solidBitmap(color.RGBA{255, 0, 0, 255}))
	tt.Advance(coverReveal)
	if c := pixel(); c.B < 240 {
		t.Errorf("late decode replaced the new item: %v", c)
	}
	pictures[other].Set(solidBitmap(color.RGBA{0, 255, 0, 255}))
	tt.Frame()
	tt.Advance(coverReveal / 3)
	if c := testkit.RenderImage(t, tt).RGBAAt(20, 20); c.G < 30 || c.B < 30 {
		t.Errorf("new image did not fade in over the placeholder: %v", c)
	}
	tt.Advance(coverReveal)
	if c := pixel(); c.G < 240 {
		t.Errorf("new image did not settle: %v", c)
	}
	tt.Close()
	if held[other] != 0 {
		t.Errorf("unmounted cover still held: %v", held)
	}
}

// TestCoverRevealsSmoothlyFromPlaceholderColor verifies that asynchronously
// decoded artwork fades in smoothly over its palette Placeholder color instead
// of popping in on 1 frame, while covers already cached at mount render at
// full opacity immediately.
func TestCoverRevealsSmoothlyFromPlaceholderColor(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	artSig := ui.NewSignal[ui.ImageSource](nil)
	tt := ui.NewTester(func() {
		ShowCover(func() Cover {
			return Cover{
				ArtTemplate: "https://cdn.test/uncached/{w}x{h}bb.jpg",
				ArtPx:       128,
				HoldArt:     func(string, int) (*ui.Signal[ui.ImageSource], func()) { return artSig, nil },
				Placeholder: style.RGB(0, 0, 255),
				Size:        40,
				Color:       1,
			}
		})
	}, 40, 40)
	tt.SetScale(1)
	tt.Frame()

	// Before artwork arrives, placeholder blue fills the cover.
	if c := testkit.RenderImage(t, tt).RGBAAt(20, 20); c.B < 220 || c.R > 20 {
		t.Fatalf("before decode pixel = %v, want placeholder blue", c)
	}

	// Artwork arrives asynchronously: early frame must blend between blue and red
	// rather than snapping to 100% red on frame 1.
	artSig.Set(solidBitmap(color.RGBA{255, 0, 0, 255}))
	tt.Frame()
	if c := testkit.RenderImage(t, tt).RGBAAt(20, 20); c.R > 180 {
		t.Fatalf("first frame after decode pixel = %v, popped to red instead of fading in over coverReveal", c)
	}

	// Mid-reveal blends visibly between placeholder blue and red artwork.
	tt.Advance(coverReveal / 3)
	if c := testkit.RenderImage(t, tt).RGBAAt(20, 20); c.R < 30 || c.B < 30 {
		t.Fatalf("mid-reveal pixel = %v, expected smooth blend between blue placeholder and red artwork", c)
	}

	// After coverReveal settles, artwork shows at full opacity.
	tt.Advance(coverReveal + 40*time.Millisecond)
	if c := testkit.RenderImage(t, tt).RGBAAt(20, 20); c.R < 240 || c.B > 15 {
		t.Fatalf("settled pixel = %v, want full red artwork", c)
	}
	tt.Close()

	// A cover whose artwork is already cached on mount must show immediately
	// with zero fade-in delay.
	cachedSig := ui.NewSignal[ui.ImageSource](solidBitmap(color.RGBA{255, 0, 0, 255}))
	ttCached := ui.NewTester(func() {
		ShowCover(func() Cover {
			return Cover{
				ArtTemplate: "https://cdn.test/cached/{w}x{h}bb.jpg",
				ArtPx:       128,
				HoldArt:     func(string, int) (*ui.Signal[ui.ImageSource], func()) { return cachedSig, nil },
				Placeholder: style.RGB(0, 0, 255),
				Size:        40,
				Color:       1,
			}
		})
	}, 40, 40)
	ttCached.SetScale(1)
	ttCached.Frame()
	if c := testkit.RenderImage(t, ttCached).RGBAAt(20, 20); c.R < 240 || c.B > 15 {
		t.Fatalf("cached-at-mount pixel = %v, want immediate full red without fade-in flash", c)
	}
	ttCached.Close()

	// Dynamically mounting ShowCover after initial frame with already-cached
	// artwork (e.g. hero -> latestHero, recentWall, or completed row mount)
	// must also render at full opacity on its very first painted frame without
	// flashing the placeholder color.
	show := ui.NewSignal(false)
	ttDyn := ui.NewTester(func() {
		ui.Show(show.Get, func() {
			ShowCover(func() Cover {
				return Cover{
					ArtTemplate: "https://cdn.test/cached-dyn/{w}x{h}bb.jpg",
					ArtPx:       128,
					HoldArt:     func(string, int) (*ui.Signal[ui.ImageSource], func()) { return cachedSig, nil },
					Placeholder: style.RGB(0, 0, 255),
					Size:        40,
					Color:       1,
				}
			})
		})
	}, 40, 40)
	ttDyn.SetScale(1)
	ttDyn.Frame()
	ttDyn.Advance(16 * time.Millisecond)
	show.Set(true)
	ttDyn.Frame()
	if c := testkit.RenderImage(t, ttDyn).RGBAAt(20, 20); c.R < 240 || c.B > 15 {
		t.Fatalf("dynamically mounted cached ShowCover frame-0 pixel = %v, want full red (placeholder flash regression)", c)
	}
	ttDyn.Close()
}

// TestShowCoverVideoFadeOutCrossfadesToStill verifies that VideoFadeOut smoothly
// attenuates the playing video layer toward the sharp static still underneath
// without stopping the underlying VideoPlayer, and restores it cleanly when
// VideoFadeOut returns to 0.
func TestShowCoverVideoFadeOutCrossfadesToStill(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	p, err := ui.NewVideoPlayer(redVideo{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	blueImg := image.NewRGBA(image.Rect(0, 0, 40, 40))
	for y := range 40 {
		for x := range 40 {
			blueImg.SetRGBA(x, y, color.RGBA{0, 0, 255, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, blueImg); err != nil {
		t.Fatal(err)
	}
	still, err := ui.DecodeImage(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}

	fade := ui.NewSignal[float32](0)
	tt := ui.NewTester(func() {
		ShowCover(func() Cover {
			return Cover{
				Image:        still,
				Placeholder:  style.Hex("#00ff00"),
				Size:         40,
				Color:        1,
				Video:        p,
				VideoFadeOut: fade.Get(),
			}
		})
	}, 40, 40)
	defer tt.Close()
	tt.SetScale(1)
	tt.Advance(time.Second)

	if c := testkit.RenderImage(t, tt).RGBAAt(20, 20); c.R < 245 || c.B > 10 {
		t.Fatalf("fade=0 pixel = %v, want full red video", c)
	}
	fade.Set(0.5)
	tt.Frame()
	if c := testkit.RenderImage(t, tt).RGBAAt(20, 20); c.R < 90 || c.R > 165 || c.B < 90 || c.B > 165 {
		t.Fatalf("fade=0.5 pixel = %v, want blended red/blue", c)
	}
	fade.Set(1)
	tt.Frame()
	if c := testkit.RenderImage(t, tt).RGBAAt(20, 20); c.R > 10 || c.B < 245 {
		t.Fatalf("fade=1 pixel = %v, want full blue still", c)
	}
	if !p.Playing() {
		t.Fatalf("video player stopped while faded out; expected playback to continue for mid-flight reversal")
	}
	fade.Set(0)
	tt.Frame()
	if c := testkit.RenderImage(t, tt).RGBAAt(20, 20); c.R < 245 || c.B > 10 {
		t.Fatalf("fade restored to 0 pixel = %v, want full red video again", c)
	}
}

// A fractional size change near the end of a flight must still resample
// the artwork. Snapping layout edges instead leaves several identical
// frames followed by a full-pixel jump across the entire image.
func TestPlacedCoverKeepsMovingWithinOnePixel(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	bitmap := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for y := range 128 {
		for x := range 128 {
			if x%4 < 2 {
				bitmap.SetRGBA(x, y, color.RGBA{R: 255, A: 255})
			} else {
				bitmap.SetRGBA(x, y, color.RGBA{B: 255, A: 255})
			}
		}
	}
	art := ui.NewSignal[ui.ImageSource](ui.NewBitmap(bitmap))
	scale := ui.NewSignal[float32](1)
	tt := ui.NewTester(func() {
		ShowCover(func() Cover {
			return Cover{Size: 64, Color: 1, ArtTemplate: "test", ArtPx: 128,
				HoldArt: func(string, int) (*ui.Signal[ui.ImageSource], func()) { return art, func() {} },
				Place:   func(ui.Element) Placement { return Placement{Scale: scale.Get(), Radius: 8} },
			}
		})
	}, 96, 96)
	tt.SetScale(2)
	sample := func(w float32) uint32 {
		scale.Set(w / 128)
		tt.Frame()
		img := testkit.RenderImage(t, tt)
		var sum uint32
		for x := 65; x < 115; x += 4 {
			sum += uint32(img.RGBAAt(x, 64).B)
		}
		return sum
	}
	// The mini player returns a zero Placement until its new slot has
	// bounds. A default transform there would reveal a full-size duplicate.
	sample(0)
	if p := testkit.RenderImage(t, tt).RGBAAt(65, 64); p.R > 180 && p.G < 40 {
		t.Errorf("zero placement shows a full-size cover: %v", p)
	}
	a, b, c := sample(127.58), sample(127.79), sample(128)
	if !(a > b && b > c) {
		t.Fatalf("texture stopped before reaching its slot: blue next to each red stripe = %d, %d, %d", a, b, c)
	}
}
