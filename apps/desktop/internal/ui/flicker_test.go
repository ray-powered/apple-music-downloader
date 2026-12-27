package ui

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

// The flicker tests. A request that answers within a frame must not show
// its waiting state, drop what the screen showed, or move anything: the
// frame the user sees between the click and the answer has to be the one
// before or the one after. noFlash asserts that for any click; a fix for a
// screen that flashes comes with a test that calls it, and a new screen with
// an async action should too.

// frameSnap is what one frame shows: its texts, the box of each, and a hash
// of its pixels, which also catches a control that greys or dims.
type frameSnap struct {
	texts  []string
	rects  map[string]ui.Rect
	pixels [sha256.Size]byte
}

// snapLayout takes tt's last frame. Rects are those of the first element
// showing each text, so two elements with one text count as one.
func snapLayout(tt *ui.Tester) frameSnap {
	s := frameSnap{texts: tt.Texts(), rects: map[string]ui.Rect{}}
	for _, x := range s.texts {
		if r, ok := tt.Find(x); ok {
			s.rects[x] = r
		}
	}
	return s
}

// differs says how two frames differ, or returns "" when they match.
func (a frameSnap) differs(b frameSnap) string {
	if d := a.layoutDiffers(b); d != "" {
		return d
	}
	if a.pixels != b.pixels {
		return "pixels (something greyed, dimmed or moved without a text change)"
	}
	return ""
}

// layoutDiffers is differs without the pixels, for frames that are apart in
// time: a spinner or a pill that fades differs in pixels with no change of
// state.
func (a frameSnap) layoutDiffers(b frameSnap) string {
	if x, y := strings.Join(a.texts, "\x00"), strings.Join(b.texts, "\x00"); x != y {
		gone, came := textDiff(a.texts, b.texts)
		return fmt.Sprintf("texts: %q gone, %q new", gone, came)
	}
	for text, r := range a.rects {
		o := b.rects[text]
		if abs32(r.X-o.X) > 0.5 || abs32(r.Y-o.Y) > 0.5 || abs32(r.W-o.W) > 0.5 || abs32(r.H-o.H) > 0.5 {
			return fmt.Sprintf("the box of %q: %v vs %v", text, r, o)
		}
	}
	return ""
}

// textDiff is the texts a has that b lacks, and the ones b has that a lacks.
func textDiff(a, b []string) (gone, came []string) {
	count := map[string]int{}
	for _, x := range a {
		count[x]++
	}
	for _, x := range b {
		count[x]--
	}
	for x, n := range count {
		for ; n > 0; n-- {
			gone = append(gone, x)
		}
		for ; n < 0; n++ {
			came = append(came, x)
		}
	}
	sort.Strings(gone)
	sort.Strings(came)
	return gone, came
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// noFlash clicks the element showing click and lets answer deliver the
// answer the click waits for, which must be an instant one: a fake that has
// it ready. It fails the test when the frame rendered by the click, which a
// real answer a few milliseconds away leaves on screen for one refresh, is
// neither the frame before the click nor the frame after the answer, in
// texts, the box of each text or pixels. The pointer rests on the element
// first, so a hover fill is in the frame before as well. It returns the three
// frames for further checks.
func noFlash(t *testing.T, tt *ui.Tester, click string, answer func()) (before, mid, after frameSnap) {
	t.Helper()
	restOn(t, tt, click)
	return noFlashOn(t, tt, "clicking “"+click+"”", func() {
		if err := tt.Click(click); err != nil {
			t.Fatal(err)
		}
	}, answer)
}

// noFlashOn is noFlash for an action other than a click, as typing, which
// act takes and what names.
func noFlashOn(t *testing.T, tt *ui.Tester, what string, act, answer func()) (before, mid, after frameSnap) {
	t.Helper()
	sample := func() frameSnap {
		s := snapLayout(tt)
		if img := captureFrameForPixelCheck(t, tt); img != nil {
			s.pixels = sha256.Sum256(img.Pix)
		}
		return s
	}
	tt.Frame()
	before = sample()
	act()
	tt.Frame()
	mid = sample()
	answer()
	tt.Frame()
	after = sample()
	if d1, d2 := mid.layoutDiffers(before), mid.layoutDiffers(after); d1 != "" && d2 != "" {
		t.Errorf("%s flashes: layout before reply differs from both initial (%s) and final (%s) frames", what, d1, d2)
	}
	t.Run("no-flash-pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		if d1, d2 := mid.differs(before), mid.differs(after); d1 != "" && d2 != "" {
			t.Errorf("%s flashes: frame before reply differs from both initial (%s) and final (%s) frames", what, d1, d2)
		}
	})
	return before, mid, after
}

// restOn rests the pointer on the element showing text and takes the frame,
// so that the frame already shows its hover.
func restOn(t testing.TB, tt *ui.Tester, text string) frameSnap {
	t.Helper()
	if r, ok := tt.Find(text); ok {
		tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	}
	tt.Frame()
	return snapLayout(tt)
}

// fakeAmdl is a backend whose every answer is ready at once.
func fakeAmdl(w http.ResponseWriter, r *http.Request) {
	reply := func(code int, v any) { testkit.Reply(w, code, v) }
	switch r.Method + " " + r.URL.Path {
	case "POST /api/v1/wrapper/login":
		reply(http.StatusUnauthorized, map[string]any{"error": map[string]string{"code": "authentication_failed", "message": "wrong"}})
	case "POST /api/v1/config/reload", "GET /api/v1/config":
		reply(http.StatusOK, map[string]any{"config": map[string]any{}, "persisted": true})
	case "GET /api/v1/downloads":
		reply(http.StatusOK, client.DownloadList{})
	case "GET /api/v1/downloads/events":
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
	case "POST /api/v1/downloads":
		reply(http.StatusAccepted, domain.BatchSubmitResponse{Accepted: 1, Results: []domain.SubmitResult{
			{Job: &domain.Job{ID: "j1", Type: "song", Status: domain.JobQueued, Title: "Elma"}}}})
	case "GET /api/v1/search":
		reply(http.StatusOK, client.SearchResult{Term: "yoru", Songs: &client.HitGroup{Items: []client.SearchHit{
			{ID: "1", Type: "song", Name: "Elma", URL: "https://music.apple.com/us/song/elma/1", ArtistName: "Yorushika"}}}})
	default:
		http.NotFound(w, r)
	}
}

// liveTester is a Tester for a, whose store takes its time from it.
func liveTester(a *App) *ui.Tester {
	var nowFn func() time.Time
	tt := ui.NewTester(func() {
		c := ui.Current()
		nowFn = c.Now
		a.View()
	}, 1280, 800)
	if nowFn != nil {
		a.Store.SetClock(nowFn)
	}
	return tt
}

// A request that is slow says so, once statusDelay has passed and not
// before; the fake backend's answers wait in the queue meanwhile.
func TestWaitingStatesShowOnlyOnceTheRequestIsSlow(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	serving := &client.WrapperStatus{Ready: true, Regions: []string{}, LoginSupported: true}
	cases := []struct {
		name, click, word string
		stage             func(t *testing.T) (*ui.Tester, func(until func() bool), func() bool)
	}{
		{"sign in", "Log in", "Logging in…", func(t *testing.T) (*ui.Tester, func(func() bool), func() bool) {
			a, run := liveApp(t, remoteSettings())
			a.GoSettings("account")
			a.Store.Server.Read, a.Store.Server.Wrapper = time.Now(), serving
			a.set.Login.User, a.set.Login.Pass = "someone@example.com", "not-a-real-password"
			return liveTester(a), run, func() bool { return !a.Store.Login.Busy }
		}},
		{"download", "Download 1 album", "Starting…", func(t *testing.T) (*ui.Tester, func(func() bool), func() bool) {
			a, run := liveApp(t, remoteSettings())
			a.Screen = ScreenHome
			a.Store.SetOmniText("https://music.apple.com/cn/album/x/1858184006")
			l := a.Store.Omni.Links[0]
			l.State, l.Lookup = store.LinkReady, client.Lookup{Type: "album", ID: "1858184006", Title: "Test Album", TrackCount: 5, Storefront: "cn"}
			return liveTester(a), run, func() bool { return !a.Store.Omni.Submitting }
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tt, run, done := tc.stage(t)
			before := restOn(t, tt, tc.click)
			if err := tt.Click(tc.click); err != nil {
				t.Fatal(err)
			}
			// Click runs one frame (+16ms) and Advance ends with one (+16ms).
			tt.Advance(statusDelay - 2*16*time.Millisecond - time.Millisecond)
			if d := snapLayout(tt).layoutDiffers(before); d != "" || tt.HasText(tc.word) {
				t.Fatalf("before statusDelay the screen changed (%s)", d)
			}
			tt.Advance(2 * time.Millisecond)
			if !tt.HasText(tc.word) {
				t.Errorf("past statusDelay no %q: %q", tc.word, tt.Texts())
			}
			run(done)
			tt.Frame()
			if tt.HasText(tc.word) {
				t.Errorf("after the answer still %q", tc.word)
			}
		})
	}
}

// A search answers in place: more words keep the results as they are
// until the answer, unless the read has been out statusDelay, when they
// dim. A first search's skeleton is TestTheFirstSearchComesInWithTheRise's.
func TestASearchWaitsInPlaceUntilItIsSlow(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	stage := func(t *testing.T, words string) (*App, *ui.Tester, func(until func() bool)) {
		a, run := liveApp(t, remoteSettings())
		a.Screen = ScreenHome
		tt := liveTester(a)
		if words != "" {
			a.Store.SetOmniText(words)
			a.Sync()
			tt.Frame()
			run(func() bool { return a.Store.Search.Status == store.SearchReady })
			// The field docks as the first key lands.
			tt.Advance(time.Second)
		}
		return a, tt, run
	}
	const next = "yoru elma"
	checkPending := func(t *testing.T, a *App) {
		t.Helper()
		q := &a.Store.Search
		if q.Term != next || q.Status != store.SearchLoading || !q.Stale {
			t.Fatalf("expected pending %q with previous results, got term=%q status=%v stale=%v", next, q.Term, q.Status, q.Stale)
		}
	}
	ready := func(t *testing.T, a *App, run func(func() bool)) {
		t.Helper()
		run(func() bool { return a.Store.Search.Status == store.SearchReady })
		if q := &a.Store.Search; q.Term != next || q.Stale || q.Sent.IsZero() {
			t.Fatalf("search did not complete %q: term=%q stale=%v sent=%v", next, q.Term, q.Stale, q.Sent)
		}
	}
	t.Run("more words", func(t *testing.T) {
		a, tt, run := stage(t, "yoru")
		noFlashOn(t, tt, "typing more words", func() {
			a.Store.SetOmniText(next)
			a.Sync()
		}, func() {
			checkPending(t, a)
			ready(t, a, run)
		})
		if !tt.HasText("Elma") {
			t.Fatal("missing result after fast search")
		}
	})
	t.Run("more words, slow", func(t *testing.T) {
		a, tt, run := stage(t, "yoru")
		a.Store.SetOmniText(next)
		a.Sync()
		tt.Frame()
		checkPending(t, a)
		mid := snapLayout(tt)
		title, ok := tt.Find("Elma")
		if !ok || title.W <= 0 || title.H <= 0 {
			t.Fatal("missing previous song title during search")
		}
		capture := func(phase string) *image.RGBA {
			t.Helper()
			if d := snapLayout(tt).layoutDiffers(mid); d != "" {
				t.Errorf("%s: results moved: %s", phase, d)
			}
			return captureFrameForPixelCheck(t, tt)
		}
		initial := captureFrameForPixelCheck(t, tt)
		run(func() bool { return !a.Store.Search.Sent.IsZero() })
		// Advance ends with another frame. Sample just before and after the delay.
		tt.Frame()
		tt.Advance(statusDelay - 2*16*time.Millisecond - time.Millisecond)
		deadline := a.Store.Search.Sent.Add(statusDelay)
		if now := a.uiCtx().Now(); !now.Before(deadline) {
			t.Fatalf("missed pre-delay frame by %v", now.Sub(deadline))
		}
		before := capture("before statusDelay")
		tt.Advance(2 * time.Millisecond)
		if now := a.uiCtx().Now(); now.Before(deadline) {
			t.Fatalf("still %v before statusDelay", deadline.Sub(now))
		}
		checkPending(t, a)
		dim := capture("past statusDelay")
		ready(t, a, run)
		tt.Frame()
		after := capture("after the answer")
		t.Run("result-pixels", func(t *testing.T) {
			skipHeadlessPixelProbe(t)
			if !bytes.Equal(before.Pix, initial.Pix) || !bytes.Equal(after.Pix, initial.Pix) {
				t.Error("results changed before statusDelay or did not recover after the answer")
			}
			// A fully hidden result also changes the frame. Its title must
			// retain some, but not all, of the original ink contrast.
			contrast := func(img *image.RGBA) int {
				lo, hi := 3*255, 0
				for y := int(title.Y); y < int(title.Y+title.H); y++ {
					for x := int(title.X); x < int(title.X+title.W); x++ {
						c := img.RGBAAt(x, y)
						v := int(c.R) + int(c.G) + int(c.B)
						lo, hi = min(lo, v), max(hi, v)
					}
				}
				return hi - lo
			}
			if full, faded := contrast(initial), contrast(dim); full == 0 || faded < full/5 || faded > 4*full/5 {
				t.Errorf("expected dimmed but visible song title: contrast %d -> %d", full, faded)
			}
		})
	})
}

// Toggling a tag checkbox or lyrics file switch must not dim sibling controls
// into a disabled state for one frame while PUT /api/v1/config is in flight.
func TestSettingsMultiControlKeysDoNotFlashWhileSaving(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("embedded tags", func(t *testing.T) {
		// The demo derives the server start time from each system read.
		// Keep its displayed minute stable across the save and refresh.
		now := time.Now()
		backend, c := testkit.Demo(t, func() time.Time { return now })
		a, until := threadApp(t, remoteSettings(), c, backend.Transport())
		// Disable async sidebar cover decoding so a background thumbnail
		// fade-in cannot race with full-frame pixel comparison during noFlash.
		a.Art = nil
		a.GoSettings("files")
		tt := stillTester(a.View, 1280, 1750)
		defer tt.Close()
		tt.Frame()
		until(func() bool {
			return a.Store.Config.Values != nil &&
				a.Store.Conn.Phase == client.Live &&
				!a.Store.Server.Read.IsZero()
		})
		for range 6 {
			tt.Frame()
		}
		const key = "download.disabled_tags"
		for _, want := range []string{"[ALBUMARTISTSORT]", "[]"} {
			noFlash(t, tt, "ALBUMARTISTSORT", func() {
				until(func() bool { return !a.Store.Config.Saving[key] })
			})
			if got := uikit.ValueText(a.Store.Config.Value(key)); got != want {
				t.Fatalf("after toggling ALBUMARTISTSORT: got %s, want %s", got, want)
			}
		}
	})

	t.Run("lyrics file switches", func(t *testing.T) {
		a, until := demoApp(t)
		a.GoSettings("lyrics_artwork")
		tt := stillTester(a.View, 1280, 1450)
		defer tt.Close()
		tt.Frame()
		until(func() bool { return a.Store.Config.Values != nil })
		for range 6 {
			tt.Frame()
		}

		lrcRect, ok := tt.Find(locales.FieldLyricsLRC())
		if !ok {
			t.Fatal("cannot find LRC file switch")
		}
		region := image.Rect(int(lrcRect.X), int(lrcRect.Y), int(lrcRect.X+lrcRect.W+1), int(lrcRect.Y+lrcRect.H+1))
		const key = "download.lyrics_files"
		for _, want := range []string{"[ttml]", "[]"} {
			tt.Frame()
			before := captureForPixelCheck(t, tt, region)
			if err := tt.Click(locales.FieldLyricsTTML()); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			mid := captureForPixelCheck(t, tt, region)
			t.Run("LRC-pixels", func(t *testing.T) {
				skipHeadlessPixelProbe(t)
				if !bytes.Equal(mid.Pix, before.Pix) {
					t.Fatalf("LRC switch dimmed/flashed while saving %s (want=%s)", key, want)
				}
			})
			until(func() bool { return !a.Store.Config.Saving[key] })
			tt.Frame()
			if got := uikit.ValueText(a.Store.Config.Value(key)); got != want {
				t.Fatalf("after toggling TTML file: got %s, want %s", got, want)
			}
		}

		// Rapidly toggling both switches sharing download.lyrics_files while the
		// first PUT is in flight must not block the second click.
		if err := tt.Click(locales.FieldLyricsTTML()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !a.Store.Config.Saving[key] {
			t.Fatal("expected first save to still be in flight")
		}
		if err := tt.Click(locales.FieldLyricsLRC()); err != nil {
			t.Fatalf("LRC switch was disabled while saving: %v", err)
		}
		tt.Frame()
		until(func() bool { return !a.Store.Config.Saving[key] })
		if got := uikit.ValueText(a.Store.Config.Value(key)); got != "[lrc ttml]" {
			t.Fatalf("after rapid TTML+LRC toggle: got %s, want [lrc ttml]", got)
		}
	})
}

// First entry into Settings must not flash a 2x4 skeleton frame before a fast
// local/Wasm backend answers: hovering a sidebar entry prefetches Settings in
// the background, hover-less entry (Cmd+, / fast click) holds the previous
// screen up to settingsWarmCap until Server/Config land, and slow backends fall
// through to a skeleton matching the responsive grid without vertical shift.
func TestFirstEntryToSettingsDoesNotFlash(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	setupHome := func(t *testing.T, w, h float32) (*App, *ui.Tester, func(func() bool)) {
		t.Helper()
		a, run := demoApp(t)
		a.Art = nil
		a.Screen = ScreenHome
		tt := stillTester(a.View, w, h)
		t.Cleanup(tt.Close)
		tt.Frame()
		run(func() bool {
			tt.Frame()
			return a.Store.Conn.Phase == client.Live &&
				a.Store.Config.Values != nil &&
				a.Store.Server.Accounts != nil
		})
		for range 4 {
			tt.Frame()
		}
		if !a.Store.Server.Read.IsZero() {
			t.Fatal("expected cold Server.Read on Home before visiting Settings")
		}
		return a, tt, run
	}

	t.Run("hoverless entry holds previous frame until answer", func(t *testing.T) {
		a, tt, run := setupHome(t, 1280, 800)
		_, _, after := noFlashOn(t, tt, "opening Settings without hover", func() {
			a.Go(ScreenSettings)
		}, func() {
			run(func() bool { return !a.Store.Server.Read.IsZero() })
		})
		if a.Screen != ScreenSettings {
			t.Fatalf("screen = %v, want ScreenSettings", a.Screen)
		}
		if !tt.HasText(locales.SettingsNavServer()) || len(after.texts) == 0 {
			t.Fatalf("Settings did not land populated: %q", tt.Texts())
		}
	})

	t.Run("hover on sidebar Settings prefetches before click", func(t *testing.T) {
		a, tt, run := setupHome(t, 1280, 800)
		restOn(t, tt, locales.NavSettings())
		run(func() bool { return !a.Store.Server.Read.IsZero() })
		tt.Frame()
		if err := tt.Click(locales.NavSettings()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.Screen != ScreenSettings || !tt.HasText(locales.SettingsNavServer()) {
			t.Fatalf("prefetched click did not show populated Settings immediately: screen=%v texts=%q", a.Screen, tt.Texts())
		}
	})

	t.Run("slow backend falls through at settingsWarmCap with isomorphic skeleton", func(t *testing.T) {
		a, tt, run := setupHome(t, 1460, 860)
		// Open Settings without draining the store queue so WatchServer stays in flight.
		a.Go(ScreenSettings)
		tt.Frame()
		if a.Screen != ScreenHome || !a.set.Warming {
			t.Fatalf("expected warm gate to hold Home before cap: screen=%v warming=%v", a.Screen, a.set.Warming)
		}
		tt.Advance(settingsWarmCap - 2*16*time.Millisecond - time.Millisecond)
		if a.Screen != ScreenHome {
			t.Fatalf("warm gate released early before settingsWarmCap: screen=%v", a.Screen)
		}
		tt.Advance(2 * time.Millisecond)
		if a.Screen != ScreenSettings || a.set.Warming {
			t.Fatalf("warm gate did not fall through after settingsWarmCap: screen=%v warming=%v", a.Screen, a.set.Warming)
		}
		// The board can have one, two, or four columns. Empty and full
		// cards must reserve the same space at every breakpoint.
		heights := func() map[int]float32 {
			out := make(map[int]float32)
			for _, width := range []int{860, 1080, 1280, 1460} {
				tt.Resize(float32(width), 860)
				tt.Frame()
				out[width] = a.set.SecEls[""].Bounds().H
			}
			return out
		}
		skeleton := heights()
		// Already-loaded accounts from root.go must render immediately even before Wrapper arrives.
		if len(a.Store.Server.Accounts) > 0 && !tt.HasText(locales.AccountLibrarySync()) {
			t.Fatalf("expected preloaded account list while server status is still loading: %q", tt.Texts())
		}

		run(func() bool { return !a.Store.Server.Read.IsZero() })
		for width, realH := range heights() {
			if skelH := skeleton[width]; realH <= 0 || realH != skelH {
				t.Errorf("status height at width %d changed from %.1f to %.1f when the backend replied", width, skelH, realH)
			}
		}
	})

	t.Run("navigating elsewhere cancels pending settings warm", func(t *testing.T) {
		a, tt, run := setupHome(t, 1280, 800)
		a.Go(ScreenSettings)
		tt.Frame()
		if !a.set.Warming {
			t.Fatal("expected warming to be active")
		}
		a.Go(ScreenQueue)
		tt.Frame()
		if a.set.Warming || a.Screen != ScreenQueue {
			t.Fatalf("expected Queue to cancel warming: warming=%v screen=%v", a.set.Warming, a.Screen)
		}
		run(func() bool { return !a.Store.Server.Read.IsZero() })
		tt.Advance(settingsWarmCap + 50*time.Millisecond)
		if a.Screen != ScreenQueue {
			t.Fatalf("cancelled Settings warm hijacked screen back to %v", a.Screen)
		}
	})
}
