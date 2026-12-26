package ui

import (
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/textmorph"
	"amdl/internal/client"
	"amdl/internal/domain"
)

func seedCosmicPrincessJob(a *App) string {
	now := time.Now()
	started := now.Add(-11 * time.Second)
	const jobID = "j-kaguya"
	items := make([]domain.JobItem, 10)
	for i := range items {
		items[i] = domain.JobItem{
			ID: "it-" + string(rune('a'+i)), JobID: jobID, Index: i + 1,
			Title: "Track", AdamID: "t-" + string(rune('a'+i)),
			Status: domain.ItemCompleted, DurationMS: 220_000,
			Codec: "alac", BitDepth: 24, SampleRate: 48000, FileSize: 58_350_000,
		}
	}
	job := domain.Job{
		ID: jobID, Type: "album", Status: domain.JobCompleted,
		Input:        "https://music.apple.com/cn/album/cosmic-princess-kaguya/1800000001",
		ResourceKind: domain.ResourceAlbum, ResourceID: "1800000001",
		Title: "Cosmic Princess Kaguya!", ArtistName: "Cosmic Princess Kaguya!",
		Storefront: "cn", TotalItems: 10, CompletedItems: 10,
		StartedAt: &started, FinishedAt: &now,
	}
	a.Store.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Completed: 1, Total: 1},
		Downloads:    []domain.Job{job},
	})
	a.Store.Job(jobID).Items = items
	return jobID
}

func TestSingleLineTitleHandoffKeepsAdvance(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.PageMotion = true
	a.Screen = ScreenQueue
	id := seedCosmicPrincessJob(a)
	const title = "Still Still Stellar"
	a.Store.Job(id).Title = title
	a.Sync()
	tt := ui.NewTester(a.View, 1280, 800)
	tt.SetScale(2)
	tt.Frame()
	a.openingFrom(heroFrom(a.Store.Job(id)))
	a.OpenJob(id)
	a.Store.Search.Album.Status = store.SearchReady
	a.Store.Search.Album.Album = client.Album{ID: "1800000001", Title: title, ArtistName: a.Store.Job(id).By(), Storefront: "cn"}
	a.Sync()
	for _, opening := range []bool{true, false} {
		if !opening {
			a.Back()
		}
		tt.Frame()
		checked := false
		for range 60 {
			tt.Frame()
			f := &a.fly
			if !f.moving {
				break
			}
			k := f.travel()
			if k < 0.2 || k > 0.8 || f.paired[partTitle] != morphs {
				continue
			}
			if k != 0.5 && f.own[partTitle] != (k > 0.5) {
				t.Fatalf("wrong native title layer at t=%.3f (opening=%v)", k, opening)
			}
			src, dst := f.src[partTitle], f.texts[partTitle]
			c := a.uiCtx()
			advance := func(size float32) float32 {
				return c.ShapeText(title, displayStyleFor(title, size), 0).Width
			}
			w0, w1 := advance(src.Size), advance(dst.Size)
			for _, useDst := range []bool{false, true} {
				pose := morphTextPose(c, src, dst, k, useDst)
				w := w0
				if useDst {
					w = w1
				}
				if pose.Scale != 0 {
					w *= pose.Scale
				}
				if pose.ScaleX != 0 {
					w *= pose.ScaleX
				}
				if delta := w - textmorph.Lerp(w0, w1, k); math.Abs(float64(delta)) > 0.01 {
					t.Fatalf("title advance drifted %.2f DIP at t=%.3f (dst=%v)", delta, k, useDst)
				}
			}
			checked = true
		}
		if !checked {
			t.Fatalf("missing title handoff (opening=%v)", opening)
		}
	}
}

func runWordMorphTitleZeroPopCheck(t *testing.T, locale string) {
	t.Helper()

	a, _ := newTestApp(remoteSettings())
	a.Theme = "dark"
	a.PageMotion = true
	a.FlatBackdrop = true
	a.Screen = ScreenQueue
	jobID := seedCosmicPrincessJob(a)
	a.Sync()

	const scale = 2
	// Derive window width from the active platform font's 42pt title width so
	// the queue hero column (~winW - 700) always wraps "Cosmic Princess Kaguya!"
	// onto 2 lines while the wider detail page hero (~winW - 564) keeps it on
	// 1 line at 36pt across Linux (DejaVu/Adwaita), macOS (SF Pro), and Windows.
	const title = "Cosmic Princess Kaguya!"
	var w42 float32
	measure := stillTester(func() {
		w42 = textmorph.TitleWidth(title, heroTitle)
	}, 600, 100)
	measure.Frame()
	measure.Close()
	winW := max(float32(900), float32(math.Round(float64(w42)*0.80+700)))

	tt := ui.NewTester(a.View, winW, 800)
	defer tt.Close()
	tt.SetScale(scale)
	tt.SetDark(true)
	if locale != "" {
		defer tt.SetLocale("") // The catalog override outlives the tester.
		tt.SetLocale(locale)
	}
	for range 6 {
		tt.Advance(20 * time.Millisecond)
	}

	var heroTitleBox ui.Rect
	foundWrapped := false
	for _, txt := range tt.Texts() {
		if strings.HasPrefix(txt, "Cosmic") && strings.Contains(txt, "\n") {
			if r, ok := tt.Find(txt); ok {
				heroTitleBox = r
				foundWrapped = true
				break
			}
		}
	}
	if !foundWrapped {
		t.Fatalf("expected 2-line queue hero title at winW=%.0f (w42=%.1f), texts=%q", winW, w42, tt.Texts())
	}

	pxBox := func(r ui.Rect) (x0, x1, y0, y1 int) {
		return int(math.Floor(float64(r.X)*scale)) - 2,
			int(math.Ceil(float64(r.X+r.W)*scale)) + 2,
			int(math.Floor(float64(r.Y)*scale)) - 2,
			int(math.Ceil(float64(r.Y+r.H)*scale)) + 2
	}

	// 1. Open Detail from Queue Hero: frame-0 at travel==0 must match the
	// settled Queue Hero title with zero launch pop.
	settledBeforeOpen := captureFrameForPixelCheck(t, tt)
	hx0, hx1, hy0, hy1 := pxBox(heroTitleBox)
	a.openingFrom(heroFrom(a.Store.Job(jobID)))
	a.OpenJob(jobID)
	a.Store.Search.Album.Status = store.SearchReady
	a.Store.Search.Album.Album = client.Album{
		ID: "1800000001", Title: "Cosmic Princess Kaguya!", ArtistName: "Cosmic Princess Kaguya!",
		Storefront: "cn", TrackCount: 10, DiscCount: 1,
	}
	a.Sync()
	tt.Frame()
	if !a.fly.moving || a.fly.travel() > 0 {
		t.Fatalf("missed opening frame: moving=%v travel=%g", a.fly.moving, a.fly.travel())
	}
	t.Run("launch-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		openStartImg := testImage(t, tt)
		if mad, maxD := regionMAD(t, settledBeforeOpen, openStartImg, hx0, hx1, hy0, hy1); mad > 0.5 || maxD > 12 {
			t.Errorf("Open frame-0 title popped immediately on Open click: MAD=%.3f max=%d", mad, maxD)
		}
	})

	sawWordsOpen := false
	sawOwnOpen := false
	var openTailFrames []*image.RGBA
	var dstTitleBox, dstTagBox ui.Rect
	for range 80 {
		tt.Advance(16 * time.Millisecond)
		if a.fly.moving {
			if a.fly.words[partTitle] != nil {
				sawWordsOpen = true
			}
			if a.fly.own[partTitle] {
				sawOwnOpen = true
			}
			if a.fly.travel() >= 1 && a.fly.texts[partTitle].Box.W > 0 {
				openTailFrames = append(openTailFrames, captureFrameForPixelCheck(t, tt))
				dstTitleBox = a.fly.texts[partTitle].Box
				dstTagBox = a.fly.tag.box
				if a.fly.paired[partTag] != morphs || a.fly.tag.text != "ALAC 24-bit · 48 kHz" {
					t.Fatalf("missing detail quality handoff, pair=%v tag=%q", a.fly.paired[partTag], a.fly.tag.text)
				}
			}
		} else if a.fly.q == 1 {
			break
		}
	}
	if a.fly.moving || a.fly.q != 1 {
		t.Fatalf("open did not settle: moving=%v q=%.3f", a.fly.moving, a.fly.q)
	}
	if !sawWordsOpen {
		t.Fatal("expected wordMorph to activate for 2-line hero -> 1-line detail title")
	}
	if !sawOwnOpen {
		t.Errorf("expected wordMorph title to hand off to native destination-size chunks mid-flight during Open")
	}
	if len(openTailFrames) == 0 {
		t.Fatal("expected at least one tail frame at travel==1 before Open settled")
	}
	if dstTagBox.W <= 0 || dstTagBox.H <= 0 {
		t.Fatalf("no detail quality tag bounds: %v", dstTagBox)
	}
	settledOpen := captureFrameForPixelCheck(t, tt)

	// Every frame once travel()==1 must remain pixel-stable (no rasterScale
	// bucket/settle shake) and match the settled native Detail Page title.
	tx0, tx1, ty0, ty1 := pxBox(dstTitleBox)
	t.Run("open-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		for i := 1; i < len(openTailFrames); i++ {
			mad, maxD := regionMAD(t, openTailFrames[i-1], openTailFrames[i], tx0, tx1, ty0, ty1)
			if mad > 0.5 || maxD > 12 {
				t.Errorf("Open tail frame %d->%d title jittered while stationary at travel==1: MAD=%.3f max=%d", i-1, i, mad, maxD)
			}
		}
		lastOpenMoving := openTailFrames[len(openTailFrames)-1]
		if mad, maxD := regionMAD(t, lastOpenMoving, settledOpen, tx0, tx1, ty0, ty1); mad > 0.5 || maxD > 12 {
			t.Errorf("Open settle title popped on unmount: MAD=%.3f max=%d", mad, maxD)
		}

		gx0, gx1, gy0, gy1 := pxBox(dstTagBox)
		if mad, maxD := regionMAD(t, lastOpenMoving, settledOpen, gx0, gx1, gy0, gy1); mad > 1.0 || maxD > 18 {
			t.Errorf("Open settle quality tag popped on unmount: MAD=%.3f max=%d", mad, maxD)
		}
	})

	// 2. Close Back to Queue Hero: first moving frame (at travel==1) must match
	// settled Detail Page with zero click-frame pop.
	a.Back()
	a.Sync()
	tt.Frame()
	if !a.fly.moving || a.fly.travel() < 1 {
		t.Fatalf("missed return frame: moving=%v travel=%g", a.fly.moving, a.fly.travel())
	}
	t.Run("return-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		closeStartImg := testImage(t, tt)
		if mad, maxD := regionMAD(t, settledOpen, closeStartImg, tx0, tx1, ty0, ty1); mad > 0.5 || maxD > 12 {
			t.Errorf("Close frame-0 title popped immediately on Back click: MAD=%.3f max=%d", mad, maxD)
		}
	})

	sawSrcClose := false
	var closeTailFrames []*image.RGBA
	var srcTagBox ui.Rect
	for range 80 {
		tt.Advance(16 * time.Millisecond)
		if a.fly.moving {
			if a.fly.words[partTitle] != nil && !a.fly.own[partTitle] {
				sawSrcClose = true
			}
			if a.fly.travel() <= 0 && a.fly.q < 0.20 {
				closeTailFrames = append(closeTailFrames, captureFrameForPixelCheck(t, tt))
				srcTagBox = a.fly.src[partTag].Box
				if a.fly.paired[partTag] != morphs || a.fly.src[partTag].Text != "ALAC 24/48" {
					t.Fatalf("missing queue quality handoff, pair=%v tag=%q", a.fly.paired[partTag], a.fly.src[partTag].Text)
				}
			}
		} else if a.fly.q == 0 {
			break
		}
	}
	if a.fly.moving || a.fly.q != 0 {
		t.Fatalf("close did not settle: moving=%v q=%.3f", a.fly.moving, a.fly.q)
	}
	if !sawSrcClose || len(closeTailFrames) == 0 {
		t.Fatalf("expected wordMorph title to hand back to source-size chunks before Close settled (src=%v tail=%d)", sawSrcClose, len(closeTailFrames))
	}
	if srcTagBox.W <= 0 || srcTagBox.H <= 0 {
		t.Fatalf("no queue quality tag bounds: %v", srcTagBox)
	}
	t.Run("close-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		for i := 1; i < len(closeTailFrames); i++ {
			mad, maxD := regionMAD(t, closeTailFrames[i-1], closeTailFrames[i], hx0, hx1, hy0, hy1)
			if mad > 0.5 || maxD > 12 {
				t.Errorf("Close tail frame %d->%d title jittered while stationary at travel==0: MAD=%.3f max=%d", i-1, i, mad, maxD)
			}
		}
		settledClose := testImage(t, tt)
		lastCloseMoving := closeTailFrames[len(closeTailFrames)-1]
		if mad, maxD := regionMAD(t, lastCloseMoving, settledClose, hx0, hx1, hy0, hy1); mad > 0.5 || maxD > 12 {
			t.Errorf("Close settle title popped on unmount: MAD=%.3f max=%d", mad, maxD)
		}

		gx0, gx1, gy0, gy1 := pxBox(srcTagBox)
		if mad, maxD := regionMAD(t, lastCloseMoving, settledClose, gx0, gx1, gy0, gy1); mad > 1.0 || maxD > 18 {
			t.Errorf("Close settle quality tag popped on unmount: MAD=%.3f max=%d", mad, maxD)
		}
	})
}

// TestWordMorphTitleZeroPopOnOpenAndClose verifies that a title reflowing
// between 2 lines on the queue hero and 1 line on the detail page hands off
// cleanly mid-flight between native source-size and destination-size chunks so
// neither Open settlement, Close frame 0, nor Close settlement jitters or pops.
func TestWordMorphTitleZeroPopOnOpenAndClose(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	runWordMorphTitleZeroPopCheck(t, "")
}

// TestWordMorphTitleAndQualityTagZeroPopCJK reproduces the zh-Hans Retina
// macOS report ("Cosmic Princess Kaguya!" + "ALAC 24/48" <-> "ALAC 24-bit · 48 kHz").
func TestWordMorphTitleAndQualityTagZeroPopCJK(t *testing.T) {
	setTestLocale(t, "zh-Hans")
	ui.TakeTurn(t)
	runWordMorphTitleZeroPopCheck(t, "zh-Hans")
}
