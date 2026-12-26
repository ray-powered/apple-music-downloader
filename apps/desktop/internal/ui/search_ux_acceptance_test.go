package ui

import (
	"math"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
)

// TestSearchUXSongCardShowsLyricSnippetWithoutHeightJitter verifies that a song
// hit carrying lyric_snippet renders the matched lyric hint visibly on its card
// without changing song card height relative to ordinary song cards.
func TestSearchUXSongCardShowsLyricSnippetWithoutHeightJitter(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/search": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"term": "Sawagashii",
				"storefront": "us",
				"songs": {
					"items": [
						{
							"id": "s1",
							"type": "song",
							"name": "Yoru ni Kakeru",
							"url": "https://music.apple.com/us/song/yoru/s1",
							"artist_name": "YOASOBI",
							"album_name": "THE BOOK",
							"duration_ms": 261013,
							"lyric_snippet": "Sawagashii hibi ni waraenai kimi ni"
						},
						{
							"id": "s2",
							"type": "song",
							"name": "Gunjo",
							"url": "https://music.apple.com/us/song/gunjo/s2",
							"artist_name": "YOASOBI",
							"album_name": "THE BOOK 2",
							"duration_ms": 248444
						}
					]
				}
			}`))
		},
	})
	a.Screen = ScreenHome
	tt := stillTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.Frame()
	run(func() bool { return a.Store.Loaded })

	a.Store.SetOmniText("Sawagashii")
	a.Sync()
	run(func() bool {
		tt.Frame()
		return a.Store.Search.Status == store.SearchReady && a.Store.Search.Result != nil
	})
	tt.Frame()

	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "Sawagashii hibi ni") {
		t.Fatalf("expected lyric snippet in rendered song card texts, got:\n%s", texts)
	}
	if !strings.Contains(texts, "THE BOOK 2") {
		t.Fatalf("expected ordinary song card metadata to remain intact, got:\n%s", texts)
	}

	r1, ok1 := tt.Find("Open Yoru ni Kakeru")
	r2, ok2 := tt.Find("Open Gunjo")
	if !ok1 || !ok2 {
		t.Fatalf("song cards not found: ok1=%v ok2=%v texts=%q", ok1, ok2, tt.Texts())
	}
	if math.Abs(float64(r1.H-r2.H)) > 1.0 {
		t.Fatalf("lyric snippet changed song card height: with=%.1f without=%.1f (must be zero jitter)", r1.H, r2.H)
	}
}

// TestSearchUXSuggestionsDropdownFlow verifies lightweight autocomplete
// suggestions: typing displays suggestions without shifting the results tabs
// down, Escape dismisses the dropdown while keeping the search text, and
// clicking a suggestion fills and searches that term immediately.
func TestSearchUXSuggestionsDropdownFlow(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var searchedIdol atomic.Int32
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/search/suggestions": func(w http.ResponseWriter, r *http.Request) {
			term := r.URL.Query().Get("term")
			if strings.HasPrefix(strings.ToLower(term), "yoas") {
				testkit.Reply(w, http.StatusOK, map[string]any{
					"term":        term,
					"storefront":  "us",
					"suggestions": []string{"yoasobi", "yoasobi idol"},
				})
				return
			}
			testkit.Reply(w, http.StatusOK, map[string]any{
				"term":        term,
				"storefront":  "us",
				"suggestions": []string{},
			})
		},
		"GET /api/v1/search": func(w http.ResponseWriter, r *http.Request) {
			term := r.URL.Query().Get("term")
			if term == "yoasobi idol" {
				searchedIdol.Add(1)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"term": "` + term + `",
				"storefront": "us",
				"songs": {
					"items": [{
						"id": "s1",
						"type": "song",
						"name": "Idol",
						"url": "https://music.apple.com/us/song/idol/s1",
						"artist_name": "YOASOBI",
						"duration_ms": 213000
					}]
				}
			}`))
		},
	})
	a.Screen = ScreenHome
	tt := stillTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.Frame()
	run(func() bool { return a.Store.Loaded })

	if err := tt.Click(fieldLabel); err != nil {
		t.Fatal(err)
	}
	tt.Type("yoas")
	run(func() bool {
		tt.Advance(50 * time.Millisecond)
		return a.Store.Search.Status == store.SearchReady && tt.HasText("yoasobi idol")
	})

	tabsWhileOpen, ok := tt.Find("Overview")
	if !ok {
		t.Fatalf("Overview tab not found while suggestions open: %q", tt.Texts())
	}

	// Escape dismisses suggestions first without clearing the field text.
	tt.Key(0, ui.KeyEscape)
	tt.Advance(250 * time.Millisecond)
	if tt.HasText("yoasobi idol") {
		t.Fatalf("Escape did not dismiss suggestions dropdown: %q", tt.Texts())
	}
	if a.Store.Omni.Text != "yoas" {
		t.Fatalf("Escape cleared field text %q instead of only dismissing suggestions", a.Store.Omni.Text)
	}

	// Floating dropdown must not have pushed the results tabs down.
	tabsAfterClose, ok := tt.Find("Overview")
	if !ok {
		t.Fatalf("Overview tab not found after dismissing suggestions")
	}
	if math.Abs(float64(tabsWhileOpen.Y-tabsAfterClose.Y)) > 1.0 {
		t.Fatalf("suggestions dropdown shifted Overview tabs vertically: openY=%.1f closedY=%.1f", tabsWhileOpen.Y, tabsAfterClose.Y)
	}

	// Re-trigger suggestions by typing one more char, then click "yoasobi idol".
	tt.Type("o")
	run(func() bool {
		tt.Advance(50 * time.Millisecond)
		return tt.HasText("yoasobi idol")
	})
	if err := tt.Click("yoasobi idol"); err != nil {
		t.Fatalf("click suggestion: %v", err)
	}
	run(func() bool {
		tt.Advance(50 * time.Millisecond)
		return a.Store.Omni.Text == "yoasobi idol" && searchedIdol.Load() > 0 && !tt.HasExactText("yoasobi")
	})
	if a.Store.Omni.Text != "yoasobi idol" {
		t.Fatalf("field text = %q, want yoasobi idol", a.Store.Omni.Text)
	}
}
