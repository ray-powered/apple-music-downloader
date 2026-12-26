//go:build !js

package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SyngUp/amcore-hiro-go/player/spatial"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/playerstate"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

const (
	gpuDiffOutEnv    = "AMDL_GPU_DIFF_OUT"
	gpuDiffScenesEnv = "AMDL_GPU_DIFF_SCENES"
	gpuDiffScaleEnv  = "AMDL_GPU_DIFF_SCALE"
	gpuDiffLocaleEnv = "AMDL_GPU_DIFF_LOCALE"
	gpuDiffThemeEnv  = "AMDL_GPU_DIFF_THEME"
	gpuDiffListEnv   = "AMDL_GPU_DIFF_LIST"
)

var gpuDiffFixedNow = time.Date(2026, 11, 7, 18, 30, 0, 0, time.UTC)

var gpuDiffExtraSuites []func(sess *gpuDiffSession, theme string)

func gpuDiffRegisterExtraSuite(fn func(sess *gpuDiffSession, theme string)) {
	gpuDiffExtraSuites = append(gpuDiffExtraSuites, fn)
}

type gpuDiffRect struct {
	X float32 `json:"x"`
	Y float32 `json:"y"`
	W float32 `json:"w"`
	H float32 `json:"h"`
}

type gpuDiffAccessNode struct {
	Role        string      `json:"role"`
	Name        string      `json:"name"`
	Value       string      `json:"value,omitempty"`
	Description string      `json:"description,omitempty"`
	Bounds      gpuDiffRect `json:"bounds"`
	Checked     bool        `json:"checked,omitempty"`
	Expanded    bool        `json:"expanded,omitempty"`
	Selected    bool        `json:"selected,omitempty"`
	Disabled    bool        `json:"disabled,omitempty"`
	Focused     bool        `json:"focused,omitempty"`
	Segment     bool        `json:"segment,omitempty"`
}

type gpuDiffTextBox struct {
	Text   string      `json:"text"`
	Bounds gpuDiffRect `json:"bounds"`
}

type gpuDiffInvariantIssue struct {
	Kind    string       `json:"kind"`
	Message string       `json:"message"`
	Bounds  *gpuDiffRect `json:"bounds,omitempty"`
}

type gpuDiffSceneRecord struct {
	ID           string                  `json:"id"`
	BaseID       string                  `json:"baseId,omitempty"`
	Group        string                  `json:"group"`          // "desktop" or "mobile"
	Kind         string                  `json:"kind,omitempty"` // "screen", "settings-auto", "action", "roundtrip"
	Tags         []string                `json:"tags,omitempty"`
	Description  string                  `json:"description"`
	Width        float32                 `json:"width"`
	Height       float32                 `json:"height"`
	Scale        float32                 `json:"scale"`
	Theme        string                  `json:"theme"`
	Locale       string                  `json:"locale"`
	ParityPeer   string                  `json:"parityPeer,omitempty"`
	RenderMS     float64                 `json:"renderMs"`
	PNG          string                  `json:"png"`
	Access       []gpuDiffAccessNode     `json:"access"`
	Texts        []string                `json:"texts"`
	KeyTextBoxes []gpuDiffTextBox        `json:"keyTextBoxes,omitempty"`
	Untracked    int                     `json:"untracked"`
	Issues       []gpuDiffInvariantIssue `json:"issues,omitempty"`
}

type gpuDiffManifest struct {
	SchemaVersion int                  `json:"schemaVersion"`
	Scale         float32              `json:"scale"`
	Locale        string               `json:"locale"`
	Theme         string               `json:"theme"`
	TotalMS       float64              `json:"totalMs"`
	Scenes        []gpuDiffSceneRecord `json:"scenes"`
}

type gpuDiffLine struct {
	Text string
	Size float32
}

type gpuDiffCaptureOpts struct {
	SingleLine               []gpuDiffLine
	ID                       string
	Group                    string
	Kind                     string
	Tags                     []string
	Description              string
	Width                    float32
	Height                   float32
	Theme                    string
	ParityPeer               string
	KeyTexts                 []string
	ToastText                string
	CheckFocusedInputMargin  bool
	CheckTextFieldFocusRings bool
}

type gpuDiffSession struct {
	t                       *testing.T
	outDir                  string
	scale                   float32
	themeSuffix             string
	filter                  map[string]bool
	records                 []gpuDiffSceneRecord
	seenIDs                 map[string]bool
	listing                 bool
	localeCleanupRegistered bool
}

func gpuDiffResetLocale() {
	rst := stillTester(func() {}, 10, 10)
	rst.SetLocale("")
	rst.Close()
}

func (s *gpuDiffSession) registerLocaleCleanup() {
	if s == nil || s.t == nil || s.localeCleanupRegistered {
		return
	}
	s.localeCleanupRegistered = true
	s.t.Cleanup(gpuDiffResetLocale)
}

func gpuDiffOppositeThemeSuffix(suffix string) string {
	switch suffix {
	case "-dark":
		return "-light"
	case "-light":
		return "-dark"
	default:
		return ""
	}
}

func (s *gpuDiffSession) matches(id, group string, tags []string) bool {
	if len(s.filter) == 0 {
		return true
	}
	if s.filter[id] || s.filter[group] {
		return true
	}
	for _, tg := range tags {
		if s.filter[tg] {
			return true
		}
	}
	return false
}

// wantSuite returns true if at least one scene in the suite could match the
// active --scenes filter. This lets filtered runs (e.g. --scenes queue-wall-1280)
// skip unrelated suites completely so runtime and Go coverage match the subset.
func (s *gpuDiffSession) wantSuite(group string, tags []string, ids ...string) bool {
	s.registerLocaleCleanup()
	if len(s.filter) == 0 {
		return true
	}
	if s.filter[group] {
		return true
	}
	for _, tg := range tags {
		if s.filter[tg] {
			return true
		}
	}
	otherSuffix := gpuDiffOppositeThemeSuffix(s.themeSuffix)
	for _, id := range ids {
		if id == "" {
			continue
		}
		if s.filter[id] || (s.themeSuffix != "" && s.filter[id+s.themeSuffix]) {
			return true
		}
		prefix := id + "-"
		for f := range s.filter {
			if otherSuffix != "" && strings.HasSuffix(f, otherSuffix) {
				continue
			}
			if strings.HasPrefix(f, prefix) {
				return true
			}
		}
	}
	return false
}

func (s *gpuDiffSession) capture(tt *ui.Tester, opts gpuDiffCaptureOpts) {
	s.t.Helper()
	s.registerLocaleCleanup()
	id := opts.ID + s.themeSuffix
	peer := opts.ParityPeer
	if peer != "" {
		peer += s.themeSuffix
	}
	if !s.matches(opts.ID, opts.Group, opts.Tags) && !s.matches(id, opts.Group, opts.Tags) {
		return
	}
	if s.seenIDs[id] {
		s.t.Fatalf("duplicate GPU scene ID %q", id)
	}
	s.seenIDs[id] = true
	if s.listing {
		s.records = append(s.records, gpuDiffSceneRecord{
			ID: id, BaseID: opts.ID, Group: opts.Group, Kind: opts.Kind, Tags: opts.Tags,
			Width: opts.Width, Height: opts.Height, ParityPeer: peer, Description: opts.Description,
		})
		return
	}

	t0 := time.Now()
	img := testkit.RenderImage(s.t, tt)
	pngName := id + ".png"
	writeGPUDiffPNG(s.t, filepath.Join(s.outDir, pngName), img)

	access := collectGPUDiffAccess(tt)
	rec := gpuDiffSceneRecord{
		ID:          id,
		BaseID:      opts.ID,
		Group:       opts.Group,
		Kind:        opts.Kind,
		Tags:        opts.Tags,
		Description: opts.Description,
		Width:       opts.Width,
		Height:      opts.Height,
		Scale:       s.scale,
		Theme:       opts.Theme,
		Locale:      gpuDiffLocale(),
		ParityPeer:  peer,
		RenderMS:    float64(time.Since(t0).Microseconds()) / 1000.0,
		PNG:         pngName,
		Access:      access,
		Texts:       tt.Texts(),
		Untracked:   len(tt.Untracked()),
	}
	for _, txt := range opts.KeyTexts {
		if r, ok := tt.Find(txt); ok {
			rec.KeyTextBoxes = append(rec.KeyTextBoxes, gpuDiffTextBox{
				Text:   txt,
				Bounds: roundGPUDiffRect(r),
			})
		}
	}
	rec.Issues = evaluateGPUDiffInvariants(tt, opts, access)
	if opts.CheckFocusedInputMargin || opts.CheckTextFieldFocusRings {
		rec.Issues = append(rec.Issues, evaluateGPUDiffFocusRings(s.t, tt, opts.Width, opts.Height, s.scale, img, opts.CheckTextFieldFocusRings)...)
	}

	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		s.t.Fatalf("%s: marshal scene json: %v", id, err)
	}
	if err := os.WriteFile(filepath.Join(s.outDir, id+".json"), append(raw, '\n'), 0o644); err != nil {
		s.t.Fatalf("%s: write scene json: %v", id, err)
	}
	s.records = append(s.records, rec)
}

// TestGPUVisualDiffProbe drives a deep, auto-discovering hardware-GPU matrix:
//   - Dynamically discovers every Settings section from `settingsNav` (so new
//     sections enter GPU diff automatically with zero test edits)
//   - Automatically discovers and exercises interactive controls (tabs/segments,
//     safe buttons/switches/popovers/modals, scroll down + top-return parity,
//     slider & 3D canvas drags, hover states, keyboard Tab focus, and
//     narrow<->wide roundtrip self-parity)
//   - Deterministic artwork completion waits (no flaky frame guesses)
//
// When AMDL_GPU_DIFF_OUT is unset (and AMDL_GPU_DIFF_LIST != "1"), skips cleanly.
func TestGPUVisualDiffProbe(t *testing.T) {
	listing := strings.TrimSpace(os.Getenv(gpuDiffListEnv)) == "1"
	outDir := strings.TrimSpace(os.Getenv(gpuDiffOutEnv))
	if !listing {
		if outDir == "" {
			t.Skip("set " + gpuDiffOutEnv + " (or run `make gpu-diff`) to capture GPU visual diff snapshots")
		}
		testkit.RequireGPU(t)
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", outDir, err)
		}
	}
	ui.TakeTurn(t)

	scale := float32(1)
	if raw := strings.TrimSpace(os.Getenv(gpuDiffScaleEnv)); raw != "" {
		parsed, err := strconv.ParseFloat(raw, 32)
		if err != nil || math.IsNaN(parsed) || parsed < 0.5 || parsed > 3 {
			t.Fatalf("invalid %s=%q", gpuDiffScaleEnv, raw)
		}
		scale = float32(parsed)
	}

	filter := parseGPUDiffSceneFilter(os.Getenv(gpuDiffScenesEnv))
	themes := parseGPUDiffThemes(os.Getenv(gpuDiffThemeEnv))

	started := time.Now()
	manifest := gpuDiffManifest{
		SchemaVersion: 2,
		Scale:         scale,
		Locale:        gpuDiffLocale(),
		Theme:         strings.Join(themes, ","),
	}

	for _, th := range themes {
		suffix := ""
		if len(themes) > 1 {
			suffix = "-" + th
		}
		sess := &gpuDiffSession{
			t:           t,
			outDir:      outDir,
			scale:       scale,
			themeSuffix: suffix,
			filter:      filter,
			seenIDs:     map[string]bool{},
		}
		sess.listing = listing
		sess.run(th)
		manifest.Scenes = append(manifest.Scenes, sess.records...)
	}

	if len(manifest.Scenes) == 0 {
		t.Fatalf("no scenes matched %s=%q", gpuDiffScenesEnv, os.Getenv(gpuDiffScenesEnv))
	}

	if missing := unmatchedGPUDiffFilters(filter, manifest.Scenes); len(missing) != 0 {
		t.Fatalf("unknown %s selectors: %s", gpuDiffScenesEnv, strings.Join(missing, ", "))
	}

	if listing {
		var list []gpuDiffListEntry
		for _, r := range manifest.Scenes {
			list = append(list, gpuDiffListEntry{ID: r.ID, Group: r.Group, Kind: r.Kind, Tags: r.Tags, Width: r.Width, Height: r.Height, ParityPeer: r.ParityPeer, Description: r.Description})
		}
		raw, err := json.Marshal(list)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("GPU_DIFF_SCENES_JSON:%s\n", raw)
		return
	}
	manifest.TotalMS = float64(time.Since(started).Microseconds()) / 1000.0
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "manifest.json"), append(raw, '\n'), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
}

type gpuDiffListEntry struct {
	ID          string   `json:"id"`
	Group       string   `json:"group"`
	Kind        string   `json:"kind"`
	Tags        []string `json:"tags,omitempty"`
	Width       float32  `json:"width"`
	Height      float32  `json:"height"`
	ParityPeer  string   `json:"parityPeer,omitempty"`
	Description string   `json:"description"`
}

// A filtered comparison still needs the resting frame for every selected
// round trip. A peer can live in another suite or have been visited earlier.
// Only run the missing IDs again, scoped to the current theme.
func (sess *gpuDiffSession) run(th string) {
	sess.registerLocaleCleanup()
	for {
		runGPUDiffAllSuites(sess, th)
		for _, extra := range gpuDiffExtraSuites {
			extra(sess, th)
		}
		missing := make(map[string]bool)
		for _, rec := range sess.records {
			if peer := rec.ParityPeer; peer != "" && !sess.seenIDs[peer] {
				if sess.filter[peer] || len(sess.filter) == 0 {
					sess.t.Fatalf("scene %q requires missing parity peer %q", rec.ID, peer)
				}
				missing[peer] = true
			}
		}
		if len(missing) == 0 {
			return
		}
		sess.filter = missing
	}
}

// ---------------------------------------------------------------------------
// Auto-Action Crawler (discovers & exercises tabs, safe buttons, scroll, drag)
// ---------------------------------------------------------------------------
var gpuDiffUnsafeActionKeywords = []string{
	"delete", "remove", "clear", "reset", "quit", "exit", "sign out", "log out", "logout",
	"uninstall", "reinstall", "restart", "open in", "reveal", "copy", "export",
	"import", "download", "upgrade", "update now", "install", "check for updates",
	"retest", "benchmark", "test hook", "send a test", "sync now", "add account",
	"start over", "unbind", "discard",
}

// gpuDiffCrawlTabsAndSegments discovers every visible tab or segmented control
// on the active surface, resolves locale-independent application-semantic IDs
// per group, clicks each non-selected option by exact node identity, verifies
// activation before capturing, and restores each group's own initial selection.
func gpuDiffCrawlTabsAndSegments(sess *gpuDiffSession, tt *ui.Tester, prefix, group, theme string, w, h float32, tags []string, art *gpuDiffArtTracker) {
	rep := gpuDiffCrawlTabsAndSegmentsWith(sess, tt, prefix, group, theme, w, h, tags, art, nil)
	if sess != nil && sess.t != nil {
		for _, err := range rep.Errors {
			sess.t.Errorf("%s: %v", prefix, err)
		}
	}
}

// gpuDiffCrawlScroll exercises real mouse-wheel scrolling down and back to top
// on the primary content area, capturing the scrolled frame and checking that
// returning to the top matches restPeer via self-parity!
func gpuDiffCrawlScroll(sess *gpuDiffSession, tt *ui.Tester, prefix, restPeer, group, theme string, w, h float32, tags []string, scrollPt ui.Point) {
	// Positive dy scrolls down in MyGo; negative dy scrolls back to top.
	tt.Scroll(scrollPt, 0, 420)
	gpuDiffSettle(tt, 4)
	sess.capture(tt, gpuDiffCaptureOpts{
		ID:          prefix + "-scrolled",
		Group:       group,
		Kind:        "action",
		Tags:        append(slices.Clone(tags), "actions", "scroll"),
		Description: fmt.Sprintf("%s: scrolled down via mouse wheel", prefix),
		Width:       w,
		Height:      h,
		Theme:       theme,
	})
	tt.Scroll(scrollPt, 0, -1600)
	// Park cursor away from scrolled items and let overlay scrollbars fade cleanly.
	tt.MoveTo(ui.Point{X: 4, Y: 4})
	tt.Advance(1600 * time.Millisecond)
	gpuDiffSettle(tt, 4)
	sess.capture(tt, gpuDiffCaptureOpts{
		ID:          prefix + "-scroll-return",
		Group:       group,
		Kind:        "roundtrip",
		Tags:        append(slices.Clone(tags), "actions", "scroll", "roundtrip"),
		Description: fmt.Sprintf("%s: scrolled back to top (self-parity vs %s)", prefix, restPeer),
		Width:       w,
		Height:      h,
		Theme:       theme,
		ParityPeer:  restPeer,
	})
}

// gpuDiffCrawlDiscoveredControls discovers and exercises all safe visible
// interactive controls (switches, toggles, checkboxes, popups, comboboxes) on
// the current surface using locale-independent semantic IDs, real-hit checks,
// and either per-action isolation (when an optional fresh factory is passed)
// or verified in-place restoration. maxControls <= 0 means no artificial cap.
func gpuDiffCrawlDiscoveredControls(sess *gpuDiffSession, tt *ui.Tester, prefix, group, theme string, w, h float32, tags []string, maxControls int, minX float32, fresh ...func() *ui.Tester) {
	gpuDiffCrawlDiscoveredControlsImpl(sess, tt, prefix, group, theme, w, h, tags, maxControls, minX, fresh...)
}

// ---------------------------------------------------------------------------
// Full Exhaustive Suite Runner
// ---------------------------------------------------------------------------
func runGPUDiffAllSuites(sess *gpuDiffSession, theme string) {
	t := sess.t
	scale := sess.scale

	// 1. Home idle + sidebar hover
	if sess.wantSuite("desktop", []string{"core", "home", "actions", "hover"}, "home-idle-1280", "home-idle-hover-nav-1280") {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Screen = ScreenHome
		a.Store.Conn.Phase = client.Live
		a.Store.Server.Read = gpuDiffFixedNow
		a.Store.Server.Accounts = []client.Account{{ID: "a1", Name: "main-jp", Region: "jp", Enabled: true, AppleLibrary: true, State: client.AccountActive}}
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 4)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "home-idle-1280", Group: "desktop", Kind: "screen", Tags: []string{"core", "home"},
			Description: "Desktop 1280x800 Home idle with sidebar and search input",
			Width:       1280, Height: 800, Theme: theme,
		})
		// Hover sidebar Queue item to test real hover visual state.
		if nav, ok := tt.AccessByRole(ui.RoleButton, locales.NavQueue()); ok && !nav.Offscreen {
			tt.MoveTo(nav.Bounds.Center())
			gpuDiffSettle(tt, 2)
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "home-idle-hover-nav-1280", Group: "desktop", Kind: "action", Tags: []string{"core", "home", "actions", "hover"},
				Description: "Desktop 1280x800 Home hovering Queue nav item",
				Width:       1280, Height: 800, Theme: theme,
			})
		}
		tt.Close()
	}

	// 2. Home pasted link preview cards + dock + hover
	if sess.wantSuite("desktop", []string{"core", "home", "actions", "hover"}, "home-links-1280", "home-links-hover-1280") {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Screen = ScreenHome
		art, coverURL := gpuDiffAttachDeterministicArt(a)
		s := a.Store
		u1 := "https://music.apple.com/jp/album/meisekiha/1700000001"
		u2 := "https://music.apple.com/jp/song/haruhikage/1700000002"
		s.SetOmniText(u1 + "\n" + u2)
		s.Omni.Links[0].State = store.LinkReady
		s.Omni.Links[0].Lookup = client.Lookup{
			Type: "album", ID: "1700000001", Title: "Meisekiha", ArtistName: "MyGO!!!!!",
			ArtworkURL: coverURL, Storefront: "jp", TrackCount: 13,
		}
		s.Omni.Links[1].State = store.LinkReady
		s.Omni.Links[1].Lookup = client.Lookup{
			Type: "song", ID: "1700000002", Title: "Haruhikage", ArtistName: "MyGO!!!!!",
			ArtworkURL: coverURL, Storefront: "jp", TrackCount: 1,
			Resource: &domain.ResourceMark{Kind: domain.ResourceAlbum, ID: "9", State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1, SongState: domain.AudioDone},
		}
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettleWithArt(art, tt, 4)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "home-links-1280", Group: "desktop", Kind: "screen", Tags: []string{"core", "home"},
			Description: "Desktop 1280x800 Home pasted link preview cards + dock (layout & a11y)",
			Width:       1280, Height: 800, Theme: theme,
			KeyTexts: []string{"Meisekiha", "MyGO!!!!!", "Ready", "In your library"},
		})
		remove, ok := tt.AccessByRole(ui.RoleButton, locales.LinkRemove("Meisekiha"))
		if !ok || remove.Offscreen || remove.Disabled || remove.Bounds.W <= 0 {
			t.Fatal("home-links: missing the first link’s Remove button")
		}
		tt.MoveTo(remove.Bounds.Center())
		gpuDiffSettle(tt, 3)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "home-links-hover-1280", Group: "desktop", Kind: "action", Tags: []string{"core", "home", "actions", "hover"},
			Description: "Desktop 1280x800 Home link preview Remove button on hover",
			Width:       1280, Height: 800, Theme: theme,
		})
		tt.Close()
	}

	// 3. Search Overview + auto-click EVERY group tab + scroll
	if sess.wantSuite("desktop", []string{"core", "home", "search", "actions", "tabs", "scroll", "roundtrip"}, "home-search-1280") {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Screen = ScreenHome
		art, coverURL := gpuDiffAttachDeterministicArt(a)
		s := a.Store
		s.SetOmniText("meisekiha")
		s.WantSearch("meisekiha")
		albums := make([]client.SearchHit, 0, 8)
		for i := 1; i <= 8; i++ {
			albums = append(albums, client.SearchHit{
				Type: "album", ID: fmt.Sprintf("a%d", i),
				Name: fmt.Sprintf("Album %d", i), ArtistName: "MyGO!!!!!",
				ArtworkURL: coverURL, ReleaseDate: "2024-05-01", TrackCount: 12,
			})
		}
		songs := make([]client.SearchHit, 0, 6)
		for i := 1; i <= 6; i++ {
			songs = append(songs, client.SearchHit{
				Type: "song", ID: fmt.Sprintf("s%d", i),
				Name: fmt.Sprintf("Song %d", i), ArtistName: "MyGO!!!!!",
				AlbumName: "Meisekiha", ArtworkURL: coverURL,
			})
		}
		s.Search.Result = &client.SearchResult{
			Albums:    &client.HitGroup{Items: albums},
			Artists:   &client.HitGroup{Items: []client.SearchHit{{Type: "artist", ID: "ar1", Name: "MyGO!!!!!", ArtworkURL: coverURL}}},
			Songs:     &client.HitGroup{Items: songs},
			Playlists: &client.HitGroup{Items: []client.SearchHit{{Type: "playlist", ID: "pl1", Name: "MyGO Essentials", ArtistName: "Apple Music", ArtworkURL: coverURL}}},
		}
		s.Search.Status = store.SearchReady
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettleWithArt(art, tt, 4)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "home-search-1280", Group: "desktop", Kind: "screen", Tags: []string{"core", "home", "search"},
			Description: "Desktop 1280x800 Search Overview grid + group tabs",
			Width:       1280, Height: 800, Theme: theme,
		})
		// Scroll down & back to top first (before clicking tabs moves keyboard focus), then click every Search tab!
		gpuDiffCrawlScroll(sess, tt, "home-search-1280", "home-search-1280", "desktop", theme, 1280, 800, []string{"core", "home", "search"}, ui.Point{X: 760, Y: 420})
		gpuDiffCrawlTabsAndSegments(sess, tt, "home-search-1280", "desktop", theme, 1280, 800, []string{"core", "home", "search"}, art)
		tt.Close()
	}

	// 4. Queue active hero + 20-album cover wall + auto-click EVERY queue tab + scroll
	if sess.wantSuite("desktop", []string{"core", "queue", "actions", "tabs", "scroll", "roundtrip"}, "queue-wall-1280") {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Screen = ScreenQueue
		art, coverURL := gpuDiffAttachDeterministicArt(a)
		gpuDiffPopulateQueueWall(a, coverURL, 20)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettleWithArt(art, tt, 5)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "queue-wall-1280", Group: "desktop", Kind: "screen", Tags: []string{"core", "queue"},
			Description: "Desktop 1280x800 Queue active hero + 20 finished albums cover wall (deterministic art wait)",
			Width:       1280, Height: 800, Theme: theme,
		})
		gpuDiffCrawlScroll(sess, tt, "queue-wall-1280", "queue-wall-1280", "desktop", theme, 1280, 800, []string{"core", "queue"}, ui.Point{X: 760, Y: 520})
		gpuDiffCrawlTabsAndSegments(sess, tt, "queue-wall-1280", "desktop", theme, 1280, 800, []string{"core", "queue"}, art)
		tt.Close()
	}

	// 5. Queue cover wall during animated sidebar collapse:
	//    (a) 20 completed albums at exact frame 1 (catches pre-expanded cover shifts)
	//    (b) 1 running + 14 completed albums tracked through frame 16 (checks mid-collapse grid/vertical stability)
	if sess.wantSuite("desktop", []string{"core", "queue", "motion", "actions"}, "queue-sidebar-collapse-f1-1280") {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Screen = ScreenQueue
		art, coverURL := gpuDiffAttachDeterministicArt(a)
		gpuDiffPopulateQueueWall(a, coverURL, 20)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, false)
		gpuDiffSettleWithArt(art, tt, 5)
		if btn, ok := tt.AccessByRole(ui.RoleButton, locales.SidebarHide()); ok && !btn.Offscreen {
			// ClickAt already advances the frame of the click; capture immediately
			// while sidebar collapse animation is on frame 1 so pre-expanded covers
			// cannot hide behind a completed 200ms animation.
			tt.ClickAt(btn.Bounds.Center())
			tt.Frame()
		}
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "queue-sidebar-collapse-f1-1280", Group: "desktop", Kind: "action", Tags: []string{"core", "queue", "motion"},
			Description: "Desktop 1280x800 Queue cover wall frame 1 during animated sidebar collapse (20 albums)",
			Width:       1280, Height: 800, Theme: theme,
		})
		tt.Close()
	}
	if sess.wantSuite("desktop", []string{"core", "queue", "motion", "actions"}, "queue-sidebar-collapse-14-f16-1280") {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Screen = ScreenQueue
		art, coverURL := gpuDiffAttachDeterministicArt(a)
		gpuDiffPopulateQueueWall(a, coverURL, 14)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, false)
		gpuDiffSettleWithArt(art, tt, 5)
		if btn, ok := tt.AccessByRole(ui.RoleButton, locales.SidebarHide()); ok && !btn.Offscreen {
			tt.ClickAt(btn.Bounds.Center())
			for range 16 {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
			}
		}
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "queue-sidebar-collapse-14-f16-1280", Group: "desktop", Kind: "action", Tags: []string{"core", "queue", "motion"},
			Description: "Desktop 1280x800 Queue cover wall (1 running + 14 completed) at frame 16 of sidebar collapse (grid/vertical stability)",
			Width:       1280, Height: 800, Theme: theme,
		})
		tt.Close()
	}

	// 6. Album detail + hover track + scroll down & top-return parity
	if sess.wantSuite("desktop", []string{"core", "album", "actions", "hover", "scroll", "roundtrip"}, "album-detail-1280") {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		art, coverURL := gpuDiffAttachDeterministicArt(a)
		job := domain.Job{
			ID: "j-alb", Type: "album", Status: domain.JobRunning,
			Title: "Meisekiha", ArtistName: "MyGO!!!!!", ArtworkURL: coverURL,
			TotalItems: 12, CompletedItems: 6, CreatedAt: gpuDiffFixedNow.Add(-5 * time.Minute),
		}
		a.Store.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{job}})
		held := a.Store.Job(job.ID)
		items := make([]domain.JobItem, 0, 12)
		for i := 1; i <= 12; i++ {
			st := domain.ItemCompleted
			var prog domain.ItemProgress
			if i == 7 {
				st = domain.ItemDownloading
				prog = domain.ItemProgress{Download: 0.48}
			} else if i > 7 {
				st = domain.ItemQueued
			}
			items = append(items, domain.JobItem{
				ID: fmt.Sprintf("t%d", i), Index: i,
				Title: fmt.Sprintf("Track %02d — Haruhikage", i), Artist: "MyGO!!!!!",
				Status: st, DurationMS: 220000 + i*4000, Progress: prog,
			})
		}
		held.Items = items
		held.Activity = []store.Activity{
			{At: gpuDiffFixedNow.Add(-15 * time.Second), Text: "Track 6 saved · 48.2 MB", Kind: store.ActivityDone},
			{At: gpuDiffFixedNow.Add(-5 * time.Second), Text: "Track 7 downloading ALAC 24-bit/96kHz", Kind: store.ActivityInfo},
		}
		a.OpenJob(job.ID)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettleWithArt(art, tt, 5)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "album-detail-1280", Group: "desktop", Kind: "screen", Tags: []string{"core", "album"},
			Description: "Desktop 1280x800 Album detail with hero, 4-stat grid, 12 tracks & activity",
			Width:       1280, Height: 800, Theme: theme,
		})
		gpuDiffCrawlScroll(sess, tt, "album-detail-1280", "album-detail-1280", "desktop", theme, 1280, 800, []string{"core", "album"}, ui.Point{X: 560, Y: 560})
		tt.Close()
	}

	// 7. Library + auto-click every library tab
	if sess.wantSuite("desktop", []string{"core", "library", "actions", "tabs"}, "library-1280") {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Store.Conn.Phase = client.Live
		a.Store.Server.Read = gpuDiffFixedNow
		a.Store.Server.Accounts = []client.Account{{ID: "a1", Name: "jp-primary", Region: "jp", Enabled: true, AppleLibrary: true, State: client.AccountActive}}
		a.Go(ScreenLibrary)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 5)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "library-1280", Group: "desktop", Kind: "screen", Tags: []string{"core", "library"},
			Description: "Desktop 1280x800 Library view with synced account & filter bar",
			Width:       1280, Height: 800, Theme: theme,
		})
		gpuDiffCrawlTabsAndSegments(sess, tt, "library-1280", "desktop", theme, 1280, 800, []string{"core", "library"}, nil)
		tt.Close()
	}

	// 8. Setup welcome + auto-discovered controls
	if sess.wantSuite("desktop", []string{"core", "setup", "actions", "tabs"}, "setup-1280") {
		a, _ := newTestApp(mode.DefaultSettings())
		a.Theme = theme
		a.Go(ScreenSetup)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 5)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "setup-1280", Group: "desktop", Kind: "screen", Tags: []string{"core", "setup"},
			Description: "Desktop 1280x800 First-run Setup welcome screen",
			Width:       1280, Height: 800, Theme: theme,
		})
		gpuDiffCrawlTabsAndSegments(sess, tt, "setup-1280", "desktop", theme, 1280, 800, []string{"core", "setup"}, nil)
		tt.Close()
	}

	// 9. AUTO-DISCOVERY OF ALL SETTINGS SECTIONS (dynamically read from `settingsNav`!)
	// Any new settings section or switch/tab/picker added in future PRs enters here automatically.
	{
		for _, pg := range gpuDiffSettingsNavPages() {
			secID := gpuDiffSettingsSectionID(pg)
			id := "auto-settings-" + secID + "-1280"
			tags := []string{"settings", "settings-auto", secID}
			if !sess.wantSuite("desktop", append(slices.Clone(tags), "actions", "auto-control"), id) {
				continue
			}
			newSectionTester := newGPUDiffSettingsTesterFactory(t, gpuDiffSettingsFixtureOpts{
				Theme:        theme,
				Scale:        scale,
				Locale:       gpuDiffLocale(),
				Width:        1280,
				Height:       800,
				ReduceMotion: true,
				WithPlayer:   true,
			}, pg)

			entryTT := newSectionTester()
			var keyTexts []string
			if secID == "status" {
				keyTexts = []string{
					"jp-primary-long-account@example.com",
					"us-alt-stream-account@example.com",
					"cn-archive-lossless@example.com",
					"uk-atmos-binaural@example.com",
				}
			}
			sess.capture(entryTT, gpuDiffCaptureOpts{
				ID: id, Group: "desktop", Kind: "settings-auto", Tags: tags,
				Description: fmt.Sprintf("Desktop 1280x800 auto-discovered Settings section %q", secID),
				Width:       1280, Height: 800, Theme: theme, KeyTexts: keyTexts,
			})
			entryTT.Close()

			// Crawl ALL safe interactive switches/pickers/toggles inside each section
			// from an isolated clean Tester (unbounded, x > 420 skips sidebar & settings nav rail).
			crawlTT := newSectionTester()
			gpuDiffCrawlDiscoveredControls(sess, crawlTT, id, "desktop", theme, 1280, 800, tags, 0, 420, newSectionTester)
			crawlTT.Close()
		}
	}

	// 10. Settings Status 4-account card at 1440x900 + Migrations at 1440x900
	if sess.wantSuite("desktop", []string{"settings", "status", "migrations"}, "settings-multi-account-1440", "settings-migrations-1440") {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Store.Conn.Phase = client.Live
		a.Store.Server.Read = gpuDiffFixedNow
		a.Store.Server.Wrapper = &client.WrapperStatus{Ready: true}
		a.Store.Server.Accounts = []client.Account{
			{ID: "a1", Name: "jp-primary-long-account@example.com", Region: "jp", Enabled: true, AppleLibrary: true, State: client.AccountActive, Default: true},
			{ID: "a2", Name: "us-alt-stream-account@example.com", Region: "us", Enabled: true, AppleLibrary: false, State: client.AccountActive, Position: 1},
			{ID: "a3", Name: "cn-archive-lossless@example.com", Region: "cn", Enabled: true, AppleLibrary: true, State: client.AccountActive, Position: 2},
			{ID: "a4", Name: "uk-atmos-binaural@example.com", Region: "gb", Enabled: false, AppleLibrary: false, State: client.AccountActive, Position: 3},
		}
		a.GoSettings("status")
		tt := ui.NewTester(a.View, 1440, 900)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 6)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "settings-multi-account-1440", Group: "desktop", Kind: "screen", Tags: []string{"settings", "status"},
			Description: "Desktop 1440x900 Settings status card with 4 configured accounts",
			Width:       1440, Height: 900, Theme: theme,
		})
		a.GoSettings("migrations")
		gpuDiffSettle(tt, 5)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "settings-migrations-1440", Group: "desktop", Kind: "screen", Tags: []string{"settings", "migrations"},
			Description: "Desktop 1440x900 Settings Migrations section layout & line height",
			Width:       1440, Height: 900, Theme: theme,
		})
		tt.Close()
	}

	// 11. Settings CDN Optimizer: 1048, 1440 fresh, 1048->1440 self-parity
	if sess.wantSuite("desktop", []string{"settings", "network"}, "settings-cdn-fresh-1440") {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Store.Conn.Phase = client.Live
		a.Store.Server.Read = gpuDiffFixedNow
		gpuDiffPopulateCDNPresets(a)
		a.GoSettings("network")
		tt := ui.NewTester(a.View, 1440, 900)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 6)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "settings-cdn-fresh-1440", Group: "desktop", Kind: "screen", Tags: []string{"settings", "network"},
			Description: "Desktop 1440x900 Settings Network CDN Optimizer fresh mount (self-parity peer)",
			Width:       1440, Height: 900, Theme: theme,
		})
		tt.Close()
	}
	if sess.wantSuite("desktop", []string{"settings", "network", "roundtrip"}, "settings-cdn-1048", "settings-cdn-1048-to-1440") {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Store.Conn.Phase = client.Live
		a.Store.Server.Read = gpuDiffFixedNow
		gpuDiffPopulateCDNPresets(a)
		a.GoSettings("network")
		tt := ui.NewTester(a.View, 1048, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 6)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "settings-cdn-1048", Group: "desktop", Kind: "screen", Tags: []string{"settings", "network"},
			Description: "Desktop 1048x800 Settings Network CDN Optimizer preset grid",
			Width:       1048, Height: 800, Theme: theme,
		})
		tt.Resize(1440, 900)
		gpuDiffSettle(tt, 6)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "settings-cdn-1048-to-1440", Group: "desktop", Kind: "roundtrip", Tags: []string{"settings", "network", "roundtrip"},
			Description: "Desktop Settings CDN Optimizer mounted at 1048 then resized to 1440 (self-parity)",
			Width:       1440, Height: 900, Theme: theme, ParityPeer: "settings-cdn-fresh-1440",
		})
		tt.Close()
	}

	// 12. Settings Hooks modal + keyboard Tab focus sweep + Esc close restore
	if sess.wantSuite("desktop", []string{"settings", "modals", "actions", "roundtrip"}, "settings-hooks-rest-1280", "settings-hooks-modal-focus-1280", "settings-hooks-modal-closed-1280") {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Store.Conn.Phase = client.Live
		a.Store.Server.Read = gpuDiffFixedNow
		a.Store.Server.Hooks = &client.Hooks{
			Enabled: true,
			Entries: []client.HookEntry{{Name: "jellyfin", Type: "webhook", Enabled: true, Origin: "http://127.0.0.1:8096"}},
		}
		a.GoSettings("hooks")
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 5)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "settings-hooks-rest-1280", Group: "desktop", Kind: "screen", Tags: []string{"settings", "modals"},
			Description: "Desktop 1280x800 Settings Hooks resting state (modal-close self-parity peer)",
			Width:       1280, Height: 800, Theme: theme,
		})
		a.openHookSheet(&a.Store.Server.Hooks.Entries[0], "")
		gpuDiffSettle(tt, 5)
		for _, info := range tt.AccessAll() {
			if info.Role == ui.RoleTextField && !info.Offscreen && info.Bounds.W > 0 {
				tt.ClickAt(info.Bounds.Center())
				break
			}
		}
		tt.Key(0, ui.KeyTab)
		gpuDiffSettle(tt, 3)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "settings-hooks-modal-focus-1280", Group: "desktop", Kind: "action", Tags: []string{"settings", "modals", "actions"},
			Description: "Desktop 1280x800 Settings Hooks webhook modal with keyboard Tab focus",
			Width:       1280, Height: 800, Theme: theme, CheckFocusedInputMargin: true,
		})
		tt.Key(0, ui.KeyEscape)
		gpuDiffSettle(tt, 4)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "settings-hooks-modal-closed-1280", Group: "desktop", Kind: "roundtrip", Tags: []string{"settings", "modals", "actions", "roundtrip"},
			Description: "Desktop 1280x800 Settings Hooks after Esc closing modal (self-parity vs rest)",
			Width:       1280, Height: 800, Theme: theme, ParityPeer: "settings-hooks-rest-1280",
		})
		tt.Close()
	}

	// 13. Settings Rule sheet modal (picker + Custom rule editor at 1280 & 1048 + 1048->1280 roundtrip + Esc restore)
	{
		hasVisibleDialog := func(tt *ui.Tester) bool {
			for _, info := range tt.AccessAll() {
				if info.Role == ui.RoleDialog && !info.Offscreen && info.Bounds.W > 0 && info.Bounds.H > 0 {
					return true
				}
			}
			return false
		}
		assertRuleEditorOpen := func(a *App, tt *ui.Tester, ctx string) ui.AccessInfo {
			if a.ruleAsk == nil || !a.ruleAsk.open || a.ruleAsk.picking {
				t.Fatalf("%s (%s): custom rule editor did not open (ruleAsk=%v)", ctx, gpuDiffLocale(), a.ruleAsk != nil)
			}
			dlg, ok := tt.AccessByRole(ui.RoleDialog, "")
			if !ok || dlg.Offscreen || dlg.Bounds.W <= 0 || dlg.Bounds.H <= 0 {
				t.Fatalf("%s (%s): custom rule editor missing visible dialog", ctx, gpuDiffLocale())
			}
			if fld, ok := tt.AccessByRole(ui.RoleTextField, locales.RuleName()); !ok || fld.Offscreen || fld.Bounds.W <= 0 || fld.Bounds.H <= 0 {
				t.Fatalf("%s (%s): custom rule editor missing %q textfield", ctx, gpuDiffLocale(), locales.RuleName())
			}
			if addBtn, ok := tt.AccessByRole(ui.RoleButton, locales.RuleAddCondition()); !ok || addBtn.Offscreen || addBtn.Bounds.W <= 0 {
				t.Fatalf("%s (%s): custom rule editor missing %q button", ctx, gpuDiffLocale(), locales.RuleAddCondition())
			}
			if backBtn, ok := tt.AccessByRole(ui.RoleButton, locales.ActionBack()); !ok || backBtn.Offscreen || backBtn.Bounds.W <= 0 {
				t.Fatalf("%s (%s): custom rule editor missing %q button", ctx, gpuDiffLocale(), locales.ActionBack())
			}
			if pickerBtn, ok := tt.AccessByRole(ui.RoleButton, locales.RuleCustom()); ok && !pickerBtn.Offscreen && pickerBtn.Bounds.W > 0 {
				t.Fatalf("%s (%s): still on rule picker (%q button still visible)", ctx, gpuDiffLocale(), locales.RuleCustom())
			}
			return dlg
		}
		openCustomRuleEditor := func(a *App, tt *ui.Tester, ctx string, afterClick func()) ui.AccessInfo {
			if a.ruleAsk == nil || !a.ruleAsk.open || !a.ruleAsk.picking || !hasVisibleDialog(tt) {
				t.Fatalf("%s (%s): rule preset picker dialog did not open", ctx, gpuDiffLocale())
			}
			btn, ok := tt.AccessByRole(ui.RoleButton, locales.RuleCustom())
			if !ok || btn.Offscreen || btn.Disabled || btn.Bounds.W <= 0 || btn.Bounds.H <= 0 {
				t.Fatalf("%s (%s): rule preset picker missing localized %q button", ctx, gpuDiffLocale(), locales.RuleCustom())
			}
			tt.ClickAt(btn.Bounds.Center())
			afterClick()
			return assertRuleEditorOpen(a, tt, ctx)
		}
		if sess.wantSuite("desktop", []string{"settings", "modals", "actions", "roundtrip"}, "settings-rules-rest-1280", "settings-rule-sheet-1280", "settings-rule-editor-1280", "settings-rule-sheet-closed-1280") {
			a, _ := newTestApp(remoteSettings())
			a.Theme = theme
			a.Store.Conn.Phase = client.Live
			a.Store.Server.Read = gpuDiffFixedNow
			a.GoSettings("rules")
			tt := ui.NewTester(a.View, 1280, 800)
			gpuDiffConfigureTester(tt, theme, scale, true)
			gpuDiffSettle(tt, 5)
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "settings-rules-rest-1280", Group: "desktop", Kind: "screen", Tags: []string{"settings", "modals"},
				Description: "Desktop 1280x800 Settings Rules resting state (modal-close self-parity peer)",
				Width:       1280, Height: 800, Theme: theme,
			})
			a.OpenRuleSheet("")
			gpuDiffSettle(tt, 5)
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "settings-rule-sheet-1280", Group: "desktop", Kind: "action", Tags: []string{"settings", "modals", "actions"},
				Description: "Desktop 1280x800 Settings output rule preset picker modal",
				Width:       1280, Height: 800, Theme: theme,
			})
			openCustomRuleEditor(a, tt, "settings-rule-editor-1280", func() {
				tt.MoveTo(ui.Point{X: 4, Y: 4})
				tt.Advance(1600 * time.Millisecond)
				gpuDiffSettle(tt, 5)
			})
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "settings-rule-editor-1280", Group: "desktop", Kind: "action", Tags: []string{"settings", "modals", "actions"},
				Description: "Desktop 1280x800 Settings output rule full editor form",
				Width:       1280, Height: 800, Theme: theme, CheckTextFieldFocusRings: true,
			})
			tt.Key(0, ui.KeyEscape)
			tt.MoveTo(ui.Point{X: 4, Y: 4})
			tt.Advance(450 * time.Millisecond)
			gpuDiffSettle(tt, 4)
			if a.sig.ruleOpen.Peek() || (a.ruleAsk != nil && a.ruleAsk.open) || hasVisibleDialog(tt) {
				t.Fatalf("settings-rule-sheet-closed-1280 (%s): rule editor modal stayed open after Escape", gpuDiffLocale())
			}
			if fld, ok := tt.AccessByRole(ui.RoleTextField, locales.RuleName()); ok && !fld.Offscreen && fld.Bounds.W > 0 {
				t.Fatalf("settings-rule-sheet-closed-1280 (%s): %q textfield still visible after Escape", gpuDiffLocale(), locales.RuleName())
			}
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "settings-rule-sheet-closed-1280", Group: "desktop", Kind: "roundtrip", Tags: []string{"settings", "modals", "actions", "roundtrip"},
				Description: "Desktop 1280x800 Settings Rules after Esc closing modal (self-parity vs rest)",
				Width:       1280, Height: 800, Theme: theme, ParityPeer: "settings-rules-rest-1280",
			})
			tt.Close()
		}
		if sess.wantSuite("desktop", []string{"settings", "modals", "actions", "roundtrip"}, "settings-rule-editor-1048", "roundtrip-rule-editor-1048-to-1280") {
			a, _ := newTestApp(remoteSettings())
			a.Theme = theme
			a.Store.Conn.Phase = client.Live
			a.Store.Server.Read = gpuDiffFixedNow
			a.GoSettings("rules")
			tt := ui.NewTester(a.View, 1048, 800)
			gpuDiffConfigureTester(tt, theme, scale, true)
			gpuDiffSettle(tt, 5)
			a.OpenRuleSheet("")
			gpuDiffSettle(tt, 5)
			dlg1048 := openCustomRuleEditor(a, tt, "settings-rule-editor-1048", func() {
				gpuDiffSettle(tt, 5)
			})
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "settings-rule-editor-1048", Group: "desktop", Kind: "action", Tags: []string{"settings", "modals", "actions"},
				Description: "Desktop 1048x800 compact Settings output rule full editor form (catches preview/footer drift)",
				Width:       1048, Height: 800, Theme: theme,
			})
			tt.Resize(1280, 800)
			tt.MoveTo(ui.Point{X: 4, Y: 4})
			tt.Advance(1600 * time.Millisecond)
			gpuDiffSettle(tt, 5)
			dlg1280 := assertRuleEditorOpen(a, tt, "roundtrip-rule-editor-1048-to-1280")
			if dlg1280.Bounds.W <= dlg1048.Bounds.W {
				t.Fatalf("roundtrip-rule-editor-1048-to-1280 (%s): rule editor dialog did not widen after 1048->1280 resize (%.1f -> %.1f)", gpuDiffLocale(), dlg1048.Bounds.W, dlg1280.Bounds.W)
			}
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "roundtrip-rule-editor-1048-to-1280", Group: "desktop", Kind: "roundtrip", Tags: []string{"settings", "modals", "actions", "roundtrip"},
				Description: "Desktop Settings output rule editor mounted at 1048 then widened to 1280 (self-parity)",
				Width:       1280, Height: 800, Theme: theme, ParityPeer: "settings-rule-editor-1280",
			})
			tt.Close()
		}
	}

	// 14. Fullscreen Player: default, closed-pane, queue-pane, slider drags, mute click, 390->1280 & pane roundtrips
	if sess.wantSuite("desktop", []string{"player", "actions", "drag"}, "player-deck-1280", "player-deck-seek-drag-1280", "player-deck-volume-drag-1280", "player-deck-queue-open-1280") {
		a, art, _ := gpuDiffNewPlayerApp(t, theme, false, false)
		a.Player.expanded.Set(true)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettleWithArt(art, tt, 6)
		tt.MoveTo(ui.Point{X: 640, Y: 400})
		gpuDiffSettle(tt, 5)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "player-deck-1280", Group: "desktop", Kind: "screen", Tags: []string{"player"},
			Description: "Desktop 1280x800 Expanded Fullscreen Player (live glow, cover shadow, sliders)",
			Width:       1280, Height: 800, Theme: theme,
		})

		// Real pointer drag on Seek slider + Volume slider!
		if seek, ok := tt.AccessByRole(ui.RoleSlider, locales.PlayerSeek()); ok && !seek.Offscreen {
			from := ui.Point{X: seek.Bounds.X + seek.Bounds.W*0.25, Y: seek.Bounds.Center().Y}
			to := ui.Point{X: seek.Bounds.X + seek.Bounds.W*0.65, Y: seek.Bounds.Center().Y}
			tt.Drag(from, to)
			gpuDiffSettle(tt, 3)
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "player-deck-seek-drag-1280", Group: "desktop", Kind: "action", Tags: []string{"player", "actions", "drag"},
				Description: "Desktop 1280x800 Fullscreen Player after real pointer drag on Seek slider",
				Width:       1280, Height: 800, Theme: theme,
			})
		}
		if vol, ok := tt.AccessByRole(ui.RoleSlider, locales.PlayerVolume()); ok && !vol.Offscreen {
			from := ui.Point{X: vol.Bounds.X + vol.Bounds.W*0.7, Y: vol.Bounds.Center().Y}
			to := ui.Point{X: vol.Bounds.X + vol.Bounds.W*0.3, Y: vol.Bounds.Center().Y}
			tt.Drag(from, to)
			gpuDiffSettle(tt, 3)
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "player-deck-volume-drag-1280", Group: "desktop", Kind: "action", Tags: []string{"player", "actions", "drag"},
				Description: "Desktop 1280x800 Fullscreen Player after real pointer drag on Volume slider",
				Width:       1280, Height: 800, Theme: theme,
			})
		}

		// Click Queue pane button to open Queue, then click again to establish true closed-pane peer!
		if qBtn, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerQueue()); ok && !qBtn.Offscreen {
			tt.ClickAt(qBtn.Bounds.Center())
			gpuDiffSettle(tt, 4)
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "player-deck-queue-open-1280", Group: "desktop", Kind: "action", Tags: []string{"player", "actions"},
				Description: "Desktop 1280x800 Fullscreen Player with Queue pane open",
				Width:       1280, Height: 800, Theme: theme,
			})
			// Close Queue pane cleanly so we get the exact desktop closed-pane reference!
			if qBtn2, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerQueue()); ok && !qBtn2.Offscreen {
				tt.ClickAt(qBtn2.Bounds.Center())
				gpuDiffSettle(tt, 4)
			}
		}
		tt.Close()
	}

	// Clean fresh closed-pane desktop peer (no prior drag mutations!)
	if sess.wantSuite("desktop", []string{"player"}, "player-deck-closed-1280") {
		a, art, _ := gpuDiffNewPlayerApp(t, theme, false, false)
		a.Player.expanded.Set(true)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettleWithArt(art, tt, 6)
		tt.MoveTo(ui.Point{X: 640, Y: 400})
		gpuDiffSettle(tt, 4)
		// Toggle Lyrics off (if default-open) to get true desktop centered-cover closed-pane state.
		if lBtn, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerLyrics()); ok && !lBtn.Offscreen && lBtn.Checked {
			tt.ClickAt(lBtn.Bounds.Center())
			gpuDiffSettle(tt, 4)
		}
		// Neutralize button focus on the backdrop so closed-pane peers compare layout & pixels cleanly.
		tt.ClickAt(ui.Point{X: 16, Y: 400})
		tt.MoveTo(ui.Point{X: 640, Y: 400})
		gpuDiffSettle(tt, 4)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "player-deck-closed-1280", Group: "desktop", Kind: "screen", Tags: []string{"player"},
			Description: "Desktop 1280x800 Fullscreen Player with side pane closed (centered cover peer)",
			Width:       1280, Height: 800, Theme: theme,
		})
		tt.Close()
	}

	// 15. Fullscreen Player mounted at 390 then widened to 1280 (self-parity vs player-deck-1280)
	if sess.wantSuite("desktop", []string{"player", "roundtrip"}, "roundtrip-player-deck-1280") {
		a, art, _ := gpuDiffNewPlayerApp(t, theme, false, false)
		a.Player.expanded.Set(true)
		tt := ui.NewTester(a.View, 390, 844)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettleWithArt(art, tt, 5)
		tt.Resize(1280, 800)
		gpuDiffSettleWithArt(art, tt, 6)
		tt.MoveTo(ui.Point{X: 640, Y: 400})
		gpuDiffSettle(tt, 5)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "roundtrip-player-deck-1280", Group: "desktop", Kind: "roundtrip", Tags: []string{"player", "roundtrip"},
			Description: "Desktop 1280x800 Fullscreen Player mounted at 390x844 then widened to 1280x800 (self-parity)",
			Width:       1280, Height: 800, Theme: theme, ParityPeer: "player-deck-1280",
		})
		tt.Close()
	}

	// 16. Fullscreen Player pane state after closing queue on 390 and widening (self-parity vs player-deck-closed-1280!)
	if sess.wantSuite("desktop", []string{"player", "roundtrip"}, "roundtrip-player-panes-1280") {
		a, art, _ := gpuDiffNewPlayerApp(t, theme, false, false)
		a.Player.expanded.Set(true)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettleWithArt(art, tt, 5)
		tt.MoveTo(ui.Point{X: 640, Y: 400})
		gpuDiffSettle(tt, 4)
		if btn, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerQueue()); ok && !btn.Offscreen {
			tt.ClickAt(btn.Bounds.Center())
			gpuDiffSettle(tt, 4)
		}
		tt.Resize(390, 844)
		gpuDiffSettle(tt, 5)
		if btn, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerQueue()); ok && !btn.Offscreen {
			tt.ClickAt(btn.Bounds.Center())
			gpuDiffSettle(tt, 5)
		}
		tt.Resize(1280, 800)
		gpuDiffSettleWithArt(art, tt, 6)
		tt.ClickAt(ui.Point{X: 16, Y: 400})
		tt.MoveTo(ui.Point{X: 640, Y: 400})
		gpuDiffSettle(tt, 5)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "roundtrip-player-panes-1280", Group: "desktop", Kind: "roundtrip", Tags: []string{"player", "roundtrip"},
			Description: "Desktop 1280x800 Fullscreen Player after closing Queue on 390 and widening (self-parity vs closed-pane)",
			Width:       1280, Height: 800, Theme: theme, ParityPeer: "player-deck-closed-1280",
		})
		tt.Close()
	}

	// 17. Dolby Atmos 16-ch Spatial Stage + Toast + Orbit/FP toggle + Mute All/Restore + 3D Drag + Tuning popover
	if sess.wantSuite("desktop", []string{"player", "spatial", "actions", "tabs", "drag"}, "player-spatial-16ch-toast-1280", "player-spatial-mute-all-1280", "player-spatial-1280", "player-spatial-drag-orbit-1280") {
		a, art, _ := gpuDiffNewPlayerApp(t, theme, true, true)
		a.Player.expanded.Set(true)
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettleWithArt(art, tt, 5)
		tt.MoveTo(ui.Point{X: 640, Y: 400})
		gpuDiffSettle(tt, 4)
		if err := tt.Click(locales.PlayerSpatial()); err != nil {
			t.Fatalf("open spatial stage: %v", err)
		}
		gpuDiffSettle(tt, 5)
		a.Store.Notice = store.Notice{Text: "Spatial mix copied", At: a.uiCtx().Now()}
		a.Sync()
		gpuDiffSettle(tt, 4)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "player-spatial-16ch-toast-1280", Group: "desktop", Kind: "screen", Tags: []string{"player", "spatial"},
			Description: "Desktop 1280x800 Dolby Atmos 16-channel Spatial Stage with active Toast",
			Width:       1280, Height: 800, Theme: theme, ToastText: "Spatial mix copied",
		})
		// Clear toast and exercise real Spatial controls: Mute All, Orbit/First-Person segments, and 3D stage drag!
		a.Store.Notice = store.Notice{}
		a.Sync()
		gpuDiffSettle(tt, 2)
		if mute, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerSpatialMuteAll()); ok && !mute.Offscreen {
			tt.ClickAt(mute.Bounds.Center())
			gpuDiffSettle(tt, 3)
			sess.capture(tt, gpuDiffCaptureOpts{
				ID: "player-spatial-mute-all-1280", Group: "desktop", Kind: "action", Tags: []string{"player", "spatial", "actions"},
				Description: "Desktop 1280x800 Spatial Stage after clicking Mute all",
				Width:       1280, Height: 800, Theme: theme,
			})
			if rest, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerSpatialRestoreAll()); ok && !rest.Offscreen {
				tt.ClickAt(rest.Bounds.Center())
				gpuDiffSettle(tt, 3)
			}
		}
		gpuDiffCrawlTabsAndSegments(sess, tt, "player-spatial-1280", "desktop", theme, 1280, 800, []string{"player", "spatial"}, nil)
		// Drag 3D stage viewport to verify interactive orbit camera rotation.
		tt.Drag(ui.Point{X: 640, Y: 360}, ui.Point{X: 760, Y: 310})
		gpuDiffSettle(tt, 4)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "player-spatial-drag-orbit-1280", Group: "desktop", Kind: "action", Tags: []string{"player", "spatial", "actions", "drag"},
			Description: "Desktop 1280x800 Spatial Stage after real 3D orbit pointer drag",
			Width:       1280, Height: 800, Theme: theme,
		})
		tt.Close()
	}

	// 18. Settings Account fresh + 1280->390->1280 roundtrip self-parity
	if sess.wantSuite("desktop", []string{"settings", "account"}, "settings-account-fresh-1280") {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Store.Conn.Phase = client.Live
		a.Store.Server.Read = gpuDiffFixedNow
		a.Store.Server.Accounts = []client.Account{{ID: "a1", Name: "jp-primary", Region: "jp", Enabled: true, AppleLibrary: true, State: client.AccountActive}}
		a.GoSettings("account")
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 6)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "settings-account-fresh-1280", Group: "desktop", Kind: "screen", Tags: []string{"settings", "account"},
			Description: "Desktop 1280x800 Settings Account section fresh mount (self-parity peer)",
			Width:       1280, Height: 800, Theme: theme,
		})
		tt.Close()
	}
	if sess.wantSuite("desktop", []string{"settings", "account", "roundtrip"}, "roundtrip-settings-account-1280") {
		a, _ := newTestApp(remoteSettings())
		a.Theme = theme
		a.Store.Conn.Phase = client.Live
		a.Store.Server.Read = gpuDiffFixedNow
		a.Store.Server.Accounts = []client.Account{{ID: "a1", Name: "jp-primary", Region: "jp", Enabled: true, AppleLibrary: true, State: client.AccountActive}}
		a.GoSettings("account")
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettle(tt, 5)
		tt.Resize(390, 844)
		gpuDiffSettle(tt, 5)
		tt.Resize(1280, 800)
		gpuDiffSettle(tt, 6)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "roundtrip-settings-account-1280", Group: "desktop", Kind: "roundtrip", Tags: []string{"settings", "account", "roundtrip"},
			Description: "Desktop 1280x800 Settings Account section after 1280->390->1280 roundtrip (self-parity)",
			Width:       1280, Height: 800, Theme: theme, ParityPeer: "settings-account-fresh-1280",
		})
		tt.Close()
	}

	// 19. Mobile 390x844 shell + auto-click every bottom nav tab + mini player expand
	if sess.wantSuite("mobile", []string{"mobile", "home", "actions"}, "mobile-home-390", "mobile-nav-queue-390", "mobile-nav-library-390", "mobile-nav-settings-390") {
		a, art, _ := gpuDiffNewPlayerApp(t, theme, true, false)
		a.Screen = ScreenHome
		a.Store.Conn.Phase = client.Live
		a.Store.Server.Read = gpuDiffFixedNow
		a.Store.Server.Accounts = []client.Account{{ID: "a1", Name: "jp-primary", Region: "jp", Enabled: true, AppleLibrary: true, State: client.AccountActive}}
		tt := ui.NewTester(a.View, 390, 844)
		gpuDiffConfigureTester(tt, theme, scale, true)
		gpuDiffSettleWithArt(art, tt, 5)
		sess.capture(tt, gpuDiffCaptureOpts{
			ID: "mobile-home-390", Group: "mobile", Kind: "screen", Tags: []string{"mobile", "home"},
			Description: "Mobile 390x844 Home with floating Liquid Glass tab bar & mini player",
			Width:       390, Height: 844, Theme: theme,
		})
		for _, nav := range []struct {
			id, lbl string
		}{
			{"queue", locales.NavQueue()},
			{"library", locales.NavLibrary()},
			{"settings", locales.NavSettings()},
		} {
			if btn, ok := tt.AccessByRole(ui.RoleButton, nav.lbl); ok && !btn.Offscreen {
				tt.ClickAt(btn.Bounds.Center())
				gpuDiffSettle(tt, 4)
				sess.capture(tt, gpuDiffCaptureOpts{
					ID: "mobile-nav-" + nav.id + "-390", Group: "mobile", Kind: "action", Tags: []string{"mobile", "actions"},
					Description: fmt.Sprintf("Mobile 390x844 navigated to %s via bottom capsule", nav.id),
					Width:       390, Height: 844, Theme: theme,
				})
			}
		}
		tt.Close()
	}
}

// ---------------------------------------------------------------------------
// Deterministic Artwork Tracker, Invariants & Helpers
// ---------------------------------------------------------------------------
// gpuDiffArtTracker avoids the classic artwork.Cache race where slot-queued
// fetches or pump/sweep c.post callbacks outlive a naive counter. We count
// active HTTP response reads via a Close-guarded ReadCloser AND record the
// timestamp of every RoundTrip, body Close, and c.post enqueue/execution so
// gpuDiffSettleWithArt waits for true zero-activity quiescence.
type gpuDiffArtTracker struct {
	post           chan func()
	activeReads    atomic.Int32
	activitySeq    atomic.Int64
	lastActivityNs atomic.Int64
}

func (tr *gpuDiffArtTracker) touch() {
	tr.activitySeq.Add(1)
	tr.lastActivityNs.Store(time.Now().UnixNano())
}

type gpuDiffCountingBody struct {
	r      *bytes.Reader
	tr     *gpuDiffArtTracker
	closed atomic.Bool
}

func (b *gpuDiffCountingBody) Read(p []byte) (int, error) {
	return b.r.Read(p)
}

func (b *gpuDiffCountingBody) Close() error {
	if b.closed.CompareAndSwap(false, true) {
		b.tr.activeReads.Add(-1)
		b.tr.touch()
	}
	return nil
}

func gpuDiffAttachDeterministicArt(a *App) (*gpuDiffArtTracker, string) {
	pngBytes := gpuDiffDeterministicCoverPNG()
	tr := &gpuDiffArtTracker{post: make(chan func(), 1024)}
	a.Art = artwork.NewWith(func(fn func()) {
		tr.touch()
		tr.post <- func() {
			tr.touch()
			fn()
			tr.touch()
		}
	}, roundTripFunc(func(*http.Request) (*http.Response, error) {
		tr.activeReads.Add(1)
		tr.touch()
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"image/png"}},
			Body:       &gpuDiffCountingBody{r: bytes.NewReader(pngBytes), tr: tr},
		}, nil
	}))
	return tr, "https://example.test/gpu-diff-cover/{w}x{h}bb.png"
}

// gpuDiffSettleWithArt deterministically drains every started AND slot-queued
// cover decode in artwork.Cache until active HTTP reads reach zero, post queue
// is empty, and no artwork activity has occurred for 60ms (zero wall flakes).
func gpuDiffSettleWithArt(art *gpuDiffArtTracker, tt *ui.Tester, minFrames int) {
	if art == nil {
		gpuDiffSettle(tt, minFrames)
		return
	}
	startSeq := art.activitySeq.Load()
	for range minFrames {
		for {
			select {
			case fn := <-art.post:
				fn()
			default:
				goto stepMin
			}
		}
	stepMin:
		tt.Frame()
		tt.Advance(25 * time.Millisecond)
	}
	// Fast path: if no artwork traffic occurred during minFrames and nothing is pending, finish immediately.
	if art.activitySeq.Load() == startSeq && art.activeReads.Load() == 0 && len(art.post) == 0 {
		tt.Frame()
		return
	}

	const quietWindow = 60 * time.Millisecond
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		drained := false
		for {
			select {
			case fn := <-art.post:
				fn()
				drained = true
			default:
				goto checkIdle
			}
		}
	checkIdle:
		if drained {
			tt.Frame()
			continue
		}
		lastNs := art.lastActivityNs.Load()
		quietFor := time.Since(time.Unix(0, lastNs))
		if art.activeReads.Load() == 0 && len(art.post) == 0 && quietFor >= quietWindow {
			// Advance virtual clock enough for any cover fade-in transitions
			// (when reduceMotion=false) to settle deterministically to 100% opacity.
			for range 4 {
				tt.Advance(120 * time.Millisecond)
				tt.Frame()
			}
			// Final guard: verify those frames did not kick off any new image request.
			if art.activeReads.Load() == 0 && len(art.post) == 0 && art.lastActivityNs.Load() == lastNs {
				return
			}
			continue
		}
		select {
		case fn := <-art.post:
			fn()
			tt.Frame()
		case <-time.After(3 * time.Millisecond):
		}
	}
	tt.Frame()
}

// Validate the union across themes. A suffixed ID only needs to appear in
// its own theme, and a valid selector must not mask a typo in another.
func unmatchedGPUDiffFilters(filter map[string]bool, rows []gpuDiffSceneRecord) []string {
	var missing []string
	for key := range filter {
		if !slices.ContainsFunc(rows, func(r gpuDiffSceneRecord) bool {
			return key == r.ID || key == r.BaseID || key == r.Group || slices.Contains(r.Tags, key)
		}) {
			missing = append(missing, key)
		}
	}
	slices.Sort(missing)
	return missing
}

func parseGPUDiffSceneFilter(raw string) map[string]bool {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "all" {
		return nil
	}
	out := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "all" {
			return nil
		}
		if part != "" {
			out[part] = true
		}
	}
	return out
}

func parseGPUDiffThemes(raw string) []string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "dark":
		return []string{"dark"}
	case "light":
		return []string{"light"}
	case "both", "all":
		return []string{"dark", "light"}
	default:
		return []string{strings.TrimSpace(raw)}
	}
}

func roundGPUDiffRect(r ui.Rect) gpuDiffRect {
	round1 := func(v float32) float32 { return float32(math.Round(float64(v)*10) / 10) }
	return gpuDiffRect{
		X: round1(r.X),
		Y: round1(r.Y),
		W: round1(r.W),
		H: round1(r.H),
	}
}

func gpuDiffInteractiveRole(r ui.AccessRole) bool {
	switch r {
	case ui.RoleButton, ui.RoleToggleButton, ui.RoleMenuButton, ui.RolePopUpButton,
		ui.RoleLink, ui.RoleTextField, ui.RoleCheckBox, ui.RoleSwitch,
		ui.RoleRadio, ui.RoleSlider, ui.RoleTab, ui.RoleMenuItem, ui.RoleComboBox:
		return true
	default:
		return false
	}
}

func gpuDiffRoleName(r ui.AccessRole) string {
	switch r {
	case ui.RoleGroup:
		return "group"
	case ui.RoleButton:
		return "button"
	case ui.RoleToggleButton:
		return "togglebutton"
	case ui.RoleMenuButton:
		return "menubutton"
	case ui.RolePopUpButton:
		return "popupbutton"
	case ui.RoleLink:
		return "link"
	case ui.RoleTextField:
		return "textfield"
	case ui.RoleCheckBox:
		return "checkbox"
	case ui.RoleSwitch:
		return "switch"
	case ui.RoleRadio:
		return "radio"
	case ui.RoleSlider:
		return "slider"
	case ui.RoleTab:
		return "tab"
	case ui.RoleMenuItem:
		return "menuitem"
	case ui.RoleComboBox:
		return "combobox"
	case ui.RoleList:
		return "list"
	case ui.RoleListItem:
		return "listitem"
	case ui.RoleScroll:
		return "scroll"
	case ui.RoleImage:
		return "image"
	case ui.RoleDialog:
		return "dialog"
	case ui.RoleAlertDialog:
		return "alertdialog"
	case ui.RoleHeading:
		return "heading"
	case ui.RoleRegion:
		return "region"
	case ui.RoleProgress:
		return "progress"
	case ui.RoleText:
		return "text"
	default:
		return fmt.Sprintf("role(%d)", int(r))
	}
}

func collectGPUDiffAccess(tt *ui.Tester) []gpuDiffAccessNode {
	all := tt.AccessAll()
	nodes := make([]gpuDiffAccessNode, 0, len(all))
	for _, info := range all {
		if info.Offscreen || info.Bounds.W <= 0 || info.Bounds.H <= 0 {
			continue
		}
		nodes = append(nodes, gpuDiffAccessNode{
			Role:        gpuDiffRoleName(info.Role),
			Name:        info.Name,
			Value:       info.Value,
			Description: info.Description,
			Bounds:      roundGPUDiffRect(info.Bounds),
			Checked:     info.Checked,
			Expanded:    info.Expanded,
			Selected:    info.Selected,
			Disabled:    info.Disabled,
			Focused:     info.Focused,
			Segment:     info.Segment,
		})
	}
	return nodes
}

func evaluateGPUDiffInvariants(tt *ui.Tester, opts gpuDiffCaptureOpts, nodes []gpuDiffAccessNode) []gpuDiffInvariantIssue {
	var issues []gpuDiffInvariantIssue

	// Report diagnostics per capture. A historical base can contain them;
	// on the candidate they must fail even when pixel drift is allowed.
	for _, diag := range []struct {
		kind  string
		sites []string
	}{
		{"untracked-read", tt.Untracked()},
		{"owned-write", tt.OwnedWrites()},
		{"store-write", tt.StoreWrites()},
		{"static-effect", tt.StaticEffects()},
	} {
		if len(diag.sites) > 0 {
			issues = append(issues, gpuDiffInvariantIssue{Kind: diag.kind, Message: fmt.Sprintf("%d MyGo diagnostics, first at %s", len(diag.sites), filepath.Base(diag.sites[0]))})
		}
	}

	const eps = 1.5
	for _, n := range nodes {
		b := n.Bounds
		if b.X < -eps || b.Y < -eps || b.X+b.W > opts.Width+eps || b.Y+b.H > opts.Height+eps {
			bb := b
			issues = append(issues, gpuDiffInvariantIssue{
				Kind:    "window-overflow",
				Message: fmt.Sprintf("control %s %q extends outside %.0fx%.0f (rect=%.1f,%.1f %.1fx%.1f)", n.Role, n.Name, opts.Width, opts.Height, b.X, b.Y, b.W, b.H),
				Bounds:  &bb,
			})
		}
	}

	// Use the actual font and available bounds. Report this on the scene
	// so a broken historical baseline can still be captured for comparison.
	for _, line := range opts.SingleLine {
		r, ok := tt.Find(line.Text)
		if !ok || r.H <= 0 || r.H > line.Size*1.9 || ui.ShapeText(line.Text, style.FontSize(line.Size), 0).Width > r.W+eps {
			b := roundGPUDiffRect(r)
			issues = append(issues, gpuDiffInvariantIssue{
				Kind:    "single-line-overflow",
				Message: fmt.Sprintf("missing, wrapped or clipped %q in %.1fx%.1f", line.Text, r.W, r.H),
				Bounds:  &b,
			})
		}
	}

	if opts.ToastText != "" {
		if toastRect, ok := tt.Find(opts.ToastText); ok && toastRect.W > 0 && toastRect.H > 0 {
			expanded := ui.Rect{
				X: toastRect.X - 14,
				Y: toastRect.Y - 8,
				W: toastRect.W + 28,
				H: toastRect.H + 16,
			}
			for _, info := range tt.AccessAll() {
				if info.Offscreen || info.Bounds.W <= 0 || info.Bounds.H <= 0 {
					continue
				}
				if !gpuDiffInteractiveRole(info.Role) || info.Name == opts.ToastText {
					continue
				}
				nb := info.Bounds
				if gpuDiffRectsOverlap(expanded, nb) {
					bb := roundGPUDiffRect(nb)
					issues = append(issues, gpuDiffInvariantIssue{
						Kind:    "toast-overlap",
						Message: fmt.Sprintf("toast %q (y=%.1f..%.1f) overlaps %s %q (y=%.1f..%.1f)", opts.ToastText, expanded.Y, expanded.Y+expanded.H, gpuDiffRoleName(info.Role), info.Name, nb.Y, nb.Y+nb.H),
						Bounds:  &bb,
					})
				}
			}
		}
	}

	if opts.CheckFocusedInputMargin {
		foundFocus := false
		for _, n := range nodes {
			if n.Focused {
				foundFocus = true
				break
			}
		}
		if !foundFocus {
			issues = append(issues, gpuDiffInvariantIssue{
				Kind:    "missing-focus",
				Message: "expected a focused input control in modal scene",
			})
		}
	}

	return issues
}

type gpuDiffFocusNode struct {
	id         uint64
	idx        int
	parent     int
	role       ui.AccessRole
	name       string
	raw        ui.Rect
	shown      ui.Rect
	offscreen  bool
	disabled   bool
	focused    bool
	scrollID   uint64
	scrollRect *ui.Rect
}

type gpuDiffFocusSnapshot struct {
	focusID uint64
	nodes   []gpuDiffFocusNode
	byID    map[uint64]int
}

func collectGPUDiffFocusSnapshot(tt *ui.Tester) gpuDiffFocusSnapshot {
	nodes := gpuDiffSnapshotAccess(tt)
	n := len(nodes)
	snap := gpuDiffFocusSnapshot{
		nodes: make([]gpuDiffFocusNode, n),
		byID:  make(map[uint64]int, n),
	}
	for i, tn := range nodes {
		si := tn.Info
		if si.Focused {
			snap.focusID = tn.ID
		}
		snap.nodes[i] = gpuDiffFocusNode{
			id:        tn.ID,
			idx:       i,
			parent:    tn.Parent,
			role:      si.Role,
			name:      si.Name,
			raw:       tn.Raw,
			shown:     si.Bounds,
			offscreen: si.Offscreen,
			disabled:  si.Disabled,
			focused:   si.Focused,
		}
		snap.byID[tn.ID] = i
	}
	for i := range n {
		for p := snap.nodes[i].parent; p >= 0 && p < n; p = snap.nodes[p].parent {
			if snap.nodes[p].role == ui.RoleScroll && snap.nodes[p].shown.W > 0 && snap.nodes[p].shown.H > 0 {
				sr := snap.nodes[p].shown
				snap.nodes[i].scrollID = snap.nodes[p].id
				snap.nodes[i].scrollRect = &sr
				break
			}
		}
	}
	return snap
}

func gpuDiffFocusRingFrame(raw ui.Rect) ui.Rect {
	padY := float32(1)
	if raw.H > 0 && raw.H < 24 {
		padY = max((32-raw.H)/2, 1)
	}
	return ui.Rect{X: raw.X - 1, Y: raw.Y - padY, W: raw.W + 2, H: raw.H + 2*padY}
}

func gpuDiffExpandRect(r ui.Rect, pad float32) ui.Rect {
	return ui.Rect{X: r.X - pad, Y: r.Y - pad, W: r.W + 2*pad, H: r.H + 2*pad}
}

func gpuDiffClippedEdges(inner, outer ui.Rect, eps float32) []string {
	var edges []string
	if inner.Y < outer.Y-eps {
		edges = append(edges, "top")
	}
	if inner.Y+inner.H > outer.Y+outer.H+eps {
		edges = append(edges, "bottom")
	}
	if inner.X < outer.X-eps {
		edges = append(edges, "left")
	}
	if inner.X+inner.W > outer.X+outer.W+eps {
		edges = append(edges, "right")
	}
	return edges
}

func findGPUDiffFocusOccluder(snap gpuDiffFocusSnapshot, f gpuDiffFocusNode) (string, bool) {
	if f.offscreen || f.shown.W <= 0 || f.shown.H <= 0 {
		return "", false
	}
	for j := f.idx + 1; j < len(snap.nodes); j++ {
		o := snap.nodes[j]
		if o.offscreen || o.shown.W <= 0 || o.shown.H <= 0 {
			continue
		}
		desc := false
		for p := o.parent; p >= 0 && p < len(snap.nodes); p = snap.nodes[p].parent {
			if p == f.idx {
				desc = true
				break
			}
		}
		if desc {
			continue
		}
		ox := min(f.shown.X+f.shown.W, o.shown.X+o.shown.W) - max(f.shown.X, o.shown.X)
		oy := min(f.shown.Y+f.shown.H, o.shown.Y+o.shown.H) - max(f.shown.Y, o.shown.Y)
		if ox > 1.0 && oy > 1.0 {
			return fmt.Sprintf("%s %q", gpuDiffRoleName(o.role), o.name), true
		}
	}
	return "", false
}

func gpuDiffFocusIssue(kind, msg string, raw ui.Rect) gpuDiffInvariantIssue {
	bb := roundGPUDiffRect(raw)
	return gpuDiffInvariantIssue{Kind: kind, Message: msg, Bounds: &bb}
}

func diagnoseGPUDiffFocusField(snap gpuDiffFocusSnapshot, f gpuDiffFocusNode, winW, winH float32, phase string) ([]gpuDiffInvariantIssue, bool) {
	const eps = 0.75
	win := ui.Rect{W: winW, H: winH}
	ringBox := gpuDiffExpandRect(gpuDiffFocusRingFrame(f.raw), dialogFocusRingBleed)
	shrunk := f.offscreen || f.shown.W < f.raw.W-eps || f.shown.H < f.raw.H-eps

	// 1. Scroll-viewport clipping (distinguished from window overflow).
	if f.scrollRect != nil {
		sr := *f.scrollRect
		scrollEdges := gpuDiffClippedEdges(ringBox, sr, eps)
		if shrunk && len(scrollEdges) == 0 {
			scrollEdges = gpuDiffClippedEdges(f.raw, sr, eps)
		}
		if len(scrollEdges) > 0 || (shrunk && f.offscreen) {
			if winEdges := gpuDiffClippedEdges(ringBox, win, 1.0); len(winEdges) > 0 && len(gpuDiffClippedEdges(sr, win, 1.0)) > 0 {
				return []gpuDiffInvariantIssue{gpuDiffFocusIssue("focus-window-clipped",
					fmt.Sprintf("%s: text-field %q clipped outside window %.0fx%.0f on edge(s) %s (raw=%.1f,%.1f %.1fx%.1f)", phase, f.name, winW, winH, strings.Join(winEdges, ","), f.raw.X, f.raw.Y, f.raw.W, f.raw.H), f.raw)}, true
			}
			return []gpuDiffInvariantIssue{gpuDiffFocusIssue("focus-scroll-clipped",
				fmt.Sprintf("%s: text-field %q clipped by scroll viewport on edge(s) %s (offscreen=%t raw=%.1f,%.1f %.1fx%.1f shown=%.1f,%.1f %.1fx%.1f scroll=%.1f,%.1f %.1fx%.1f)", phase, f.name, strings.Join(scrollEdges, ","), f.offscreen, f.raw.X, f.raw.Y, f.raw.W, f.raw.H, f.shown.X, f.shown.Y, f.shown.W, f.shown.H, sr.X, sr.Y, sr.W, sr.H), f.raw)}, true
		}
	}

	// 2. Window-outside clipping (non-scrolled field or ring past window edge).
	if winEdges := gpuDiffClippedEdges(ringBox, win, 1.0); len(winEdges) > 0 {
		return []gpuDiffInvariantIssue{gpuDiffFocusIssue("focus-window-clipped",
			fmt.Sprintf("%s: text-field %q frame/focus ring outside window %.0fx%.0f on edge(s) %s (raw=%.1f,%.1f %.1fx%.1f)", phase, f.name, winW, winH, strings.Join(winEdges, ","), f.raw.X, f.raw.Y, f.raw.W, f.raw.H), f.raw)}, true
	}

	// 3. Non-scroll container clip (inside window & scroll viewport, yet shown shrunk vs raw).
	if shrunk {
		return []gpuDiffInvariantIssue{gpuDiffFocusIssue("focus-container-clipped",
			fmt.Sprintf("%s: text-field %q clipped by non-scroll container (offscreen=%t raw=%.1f,%.1f %.1fx%.1f shown=%.1f,%.1f %.1fx%.1f)", phase, f.name, f.offscreen, f.raw.X, f.raw.Y, f.raw.W, f.raw.H, f.shown.X, f.shown.Y, f.shown.W, f.shown.H), f.raw)}, true
	}

	// 4. Later-painted sibling / overlay occlusion.
	if occ, ok := findGPUDiffFocusOccluder(snap, f); ok {
		return []gpuDiffInvariantIssue{gpuDiffFocusIssue("focus-occluded",
			fmt.Sprintf("%s: text-field %q occluded by %s (raw=%.1f,%.1f %.1fx%.1f)", phase, f.name, occ, f.raw.X, f.raw.Y, f.raw.W, f.raw.H), f.raw)}, true
	}
	return nil, false
}

// evaluateGPUDiffFocusRings verifies that every enabled text field in the
// active view (including offscreen or scroll-clipped ones) reveals cleanly on
// keyboard Tab/Shift+Tab and click focus without window overflow, scroll
// viewport clipping, container clipping, occlusion, or missing GPU focus-ring
// edge pixels around its unclipped raw bounds.
func evaluateGPUDiffFocusRings(t *testing.T, tt *ui.Tester, winW, winH, scale float32, initialImg *image.RGBA, requireFields bool) []gpuDiffInvariantIssue {
	t.Helper()
	return evaluateGPUDiffFocusRingsWithRenderer(t, tt, winW, winH, scale, initialImg, requireFields, func() *image.RGBA {
		return testkit.RenderImage(t, tt)
	})
}

func evaluateGPUDiffFocusRingsWithRenderer(t *testing.T, tt *ui.Tester, winW, winH, scale float32, initialImg *image.RGBA, requireFields bool, render func() *image.RGBA) []gpuDiffInvariantIssue {
	t.Helper()
	if scale <= 0 {
		scale = 1
	}
	initialSnap := collectGPUDiffFocusSnapshot(tt)
	var targetIDs []uint64
	targetSet := make(map[uint64]bool)
	var initialFocused *gpuDiffFocusNode
	var initialPartial []uint64
	for i := range initialSnap.nodes {
		n := initialSnap.nodes[i]
		if n.focused {
			cp := n
			initialFocused = &cp
		}
		if n.role == ui.RoleTextField && !n.disabled && n.raw.W >= 24 && n.raw.H >= 8 {
			targetIDs = append(targetIDs, n.id)
			targetSet[n.id] = true
			if n.scrollRect != nil && !n.offscreen && n.shown.W >= 4 && n.shown.H >= 4 &&
				(n.shown.H < n.raw.H-0.75 || n.shown.W < n.raw.W-0.75) {
				initialPartial = append(initialPartial, n.id)
			}
		}
	}
	if len(targetIDs) == 0 {
		if requireFields {
			return []gpuDiffInvariantIssue{{
				Kind:    "missing-textfield",
				Message: "CheckTextFieldFocusRings enabled but no visible enabled textfield was found",
			}}
		}
		return nil
	}

	var issues []gpuDiffInvariantIssue
	seenIssue := make(map[string]bool)
	addIssue := func(id uint64, iss gpuDiffInvariantIssue) {
		key := fmt.Sprintf("%d:%s", id, iss.Kind)
		if seenIssue[key] {
			return
		}
		seenIssue[key] = true
		issues = append(issues, iss)
	}

	// Pick a non-destructive uniquely-named focusable control away from target
	// that will not scroll target's scroll container (preferring controls outside
	// target.scrollID, then currently unclipped controls).
	blurWithoutScrolling := func(snap gpuDiffFocusSnapshot, target gpuDiffFocusNode) bool {
		nameCounts := make(map[string]int, len(snap.nodes))
		for _, n := range snap.nodes {
			if n.name != "" {
				nameCounts[n.name]++
			}
		}
		expanded := ui.Rect{X: target.raw.X - 56, Y: target.raw.Y - 28, W: target.raw.W + 112, H: target.raw.H + 56}
		bestScore := -1
		var bestName string
		for _, n := range snap.nodes {
			if n.id == target.id || n.disabled || n.offscreen || n.name == "" || nameCounts[n.name] != 1 {
				continue
			}
			if n.role != ui.RoleButton && n.role != ui.RoleTextField && n.role != ui.RoleCheckBox && n.role != ui.RoleSwitch {
				continue
			}
			if n.shown.W <= 0 || n.shown.H <= 0 || gpuDiffRectsOverlap(expanded, n.raw) {
				continue
			}
			score := 0
			if n.scrollID != target.scrollID {
				score += 4
			} else if n.shown.W >= n.raw.W-0.5 && n.shown.H >= n.raw.H-0.5 {
				score += 2
			} else {
				continue
			}
			if n.role == ui.RoleButton {
				score++
			}
			if score > bestScore {
				bestScore = score
				bestName = n.name
			}
		}
		if bestName != "" {
			if err := tt.Focus(bestName); err == nil {
				gpuDiffSettle(tt, 2)
				return true
			}
		}
		return false
	}

	mutated := false
	checkField := func(snap gpuDiffFocusSnapshot, f gpuDiffFocusNode, phase string) {
		geomIssues, blocked := diagnoseGPUDiffFocusField(snap, f, winW, winH, phase)
		for _, iss := range geomIssues {
			addIssue(f.id, iss)
		}

		// Capture focused frame at the exact current scroll offset before blurring.
		var focusedImg *image.RGBA
		if render != nil && !f.offscreen && f.shown.W > 0 && f.shown.H > 0 {
			focusedImg = render()
		}

		blurred := false
		if focusedImg != nil || (!blocked && !f.offscreen && f.shown.W >= 4 && f.shown.H >= 4) {
			blurred = blurWithoutScrolling(snap, f)
			if blurred {
				mutated = true
			}
		}

		if focusedImg != nil {
			var unfocusedImg *image.RGBA
			if blurred {
				afterBlur := collectGPUDiffFocusSnapshot(tt)
				if idx, ok := afterBlur.byID[f.id]; ok &&
					math.Abs(float64(afterBlur.nodes[idx].raw.X-f.raw.X)) <= 0.5 &&
					math.Abs(float64(afterBlur.nodes[idx].raw.Y-f.raw.Y)) <= 0.5 {
					unfocusedImg = render()
				}
			}
			if unfocusedImg == nil && !mutated && initialImg != nil &&
				(initialFocused == nil || !gpuDiffRectsOverlap(
					ui.Rect{X: f.raw.X - 56, Y: f.raw.Y - 28, W: f.raw.W + 112, H: f.raw.H + 56},
					initialFocused.raw,
				)) {
				unfocusedImg = initialImg
			}
			if unfocusedImg == nil {
				tt.SetFocused(false)
				gpuDiffSettle(tt, 2)
				unfocusedImg = render()
				tt.SetFocused(true)
				gpuDiffSettle(tt, 2)
				mutated = true
			}
			if missing := detectClippedFocusRingEdges(unfocusedImg, focusedImg, roundGPUDiffRect(f.raw), scale); len(missing) > 0 {
				bb := roundGPUDiffRect(f.raw)
				addIssue(f.id, gpuDiffInvariantIssue{
					Kind:    "focus-ring-clipped",
					Message: fmt.Sprintf("%s: text-field %q focus ring clipped or missing on edge(s) %s (raw=%.1f,%.1f %.1fx%.1f)", phase, f.name, strings.Join(missing, ","), f.raw.X, f.raw.Y, f.raw.W, f.raw.H),
					Bounds:  &bb,
				})
			}
		}

		// Verify pointer click actually reaches this field (catches interactive
		// overlays or z-order occlusion even when KeyTab focused underneath)
		// and restores focus onto f so subsequent KeyTab continues monotonically.
		if !blocked && !f.offscreen && f.shown.W >= 4 && f.shown.H >= 4 {
			tt.ClickAt(f.shown.Center())
			gpuDiffSettle(tt, 2)
			mutated = true
			afterClick := collectGPUDiffFocusSnapshot(tt)
			if afterClick.focusID != f.id {
				bb := roundGPUDiffRect(f.raw)
				detail := "pointer click intercepted at center"
				if occ, ok := findGPUDiffFocusOccluder(afterClick, f); ok {
					detail = "pointer click intercepted by " + occ
				} else if idx, ok := afterClick.byID[afterClick.focusID]; ok && afterClick.focusID != 0 {
					o := afterClick.nodes[idx]
					detail = fmt.Sprintf("pointer click focused %s %q instead", gpuDiffRoleName(o.role), o.name)
				}
				addIssue(f.id, gpuDiffInvariantIssue{
					Kind:    "focus-occluded",
					Message: fmt.Sprintf("click: text-field %q occluded (%s; raw=%.1f,%.1f %.1fx%.1f)", f.name, detail, f.raw.X, f.raw.Y, f.raw.W, f.raw.H),
					Bounds:  &bb,
				})
			} else if idx, ok := afterClick.byID[f.id]; ok {
				for _, iss := range func() []gpuDiffInvariantIssue {
					g, _ := diagnoseGPUDiffFocusField(afterClick, afterClick.nodes[idx], winW, winH, "click")
					return g
				}() {
					addIssue(f.id, iss)
				}
			}
		}
	}

	// 1. Exercise initially partially scroll-clipped visible slivers via ClickAt
	// before keyboard Tab moves the scroll container.
	for _, id := range initialPartial {
		snap := collectGPUDiffFocusSnapshot(tt)
		idx, ok := snap.byID[id]
		if !ok {
			continue
		}
		f := snap.nodes[idx]
		if f.offscreen || f.shown.W < 4 || f.shown.H < 4 {
			continue
		}
		tt.ClickAt(f.shown.Center())
		gpuDiffSettle(tt, 2)
		mutated = true
		after := collectGPUDiffFocusSnapshot(tt)
		if after.focusID == f.id {
			if aidx, ok := after.byID[f.id]; ok {
				geom, _ := diagnoseGPUDiffFocusField(after, after.nodes[aidx], winW, winH, "click-sliver")
				for _, iss := range geom {
					addIssue(f.id, iss)
				}
			}
		}
	}

	// 2. Real keyboard Tab walk across every enabled textfield (including fields
	// that started offscreen or clipped below h<8).
	visited := make(map[uint64]bool, len(targetIDs))
	var firstScrollFieldID uint64
	if cur := collectGPUDiffFocusSnapshot(tt); targetSet[cur.focusID] {
		if idx, ok := cur.byID[cur.focusID]; ok {
			f := cur.nodes[idx]
			visited[f.id] = true
			if f.scrollRect != nil && firstScrollFieldID == 0 {
				firstScrollFieldID = f.id
			}
			checkField(cur, f, "initial")
		}
	}

	maxSteps := max(len(initialSnap.nodes)*2+16, 64)
	seenStops := make(map[uint64]int)
	for step := 0; step < maxSteps && len(visited) < len(targetIDs); step++ {
		tt.Key(0, ui.KeyTab)
		gpuDiffSettle(tt, 2)
		mutated = true
		snap := collectGPUDiffFocusSnapshot(tt)
		if snap.focusID == 0 {
			break
		}
		seenStops[snap.focusID]++
		if seenStops[snap.focusID] > 3 {
			break
		}
		if targetSet[snap.focusID] && !visited[snap.focusID] {
			if idx, ok := snap.byID[snap.focusID]; ok {
				f := snap.nodes[idx]
				visited[f.id] = true
				if f.scrollRect != nil && firstScrollFieldID == 0 {
					firstScrollFieldID = f.id
				}
				checkField(snap, f, "tab")
			}
		}
	}

	// 3. If keyboard Tab scrolled the first scroll field above the viewport,
	// verify reverse Shift+Tab brings its full outer frame and ring back cleanly.
	if firstScrollFieldID != 0 {
		snap := collectGPUDiffFocusSnapshot(tt)
		if idx, ok := snap.byID[firstScrollFieldID]; ok && snap.nodes[idx].scrollRect != nil {
			f := snap.nodes[idx]
			if f.offscreen || f.shown.H < f.raw.H-0.75 || f.raw.Y < f.scrollRect.Y {
				for range maxSteps {
					tt.Key(ui.Shift, ui.KeyTab)
					gpuDiffSettle(tt, 2)
					mutated = true
					cur := collectGPUDiffFocusSnapshot(tt)
					if cur.focusID == firstScrollFieldID {
						if cidx, ok := cur.byID[firstScrollFieldID]; ok {
							geom, _ := diagnoseGPUDiffFocusField(cur, cur.nodes[cidx], winW, winH, "shift-tab")
							for _, iss := range geom {
								addIssue(firstScrollFieldID, iss)
							}
						}
						break
					}
				}
			}
		}
	}

	// 4. Diagnose any enabled textfield never reached by KeyTab so nothing is
	// silently skipped into a false-green pass.
	if len(visited) < len(targetIDs) {
		snap := collectGPUDiffFocusSnapshot(tt)
		for _, id := range targetIDs {
			if visited[id] {
				continue
			}
			idx, ok := snap.byID[id]
			if !ok {
				continue
			}
			f := snap.nodes[idx]
			geom, _ := diagnoseGPUDiffFocusField(snap, f, winW, winH, "unreached")
			if len(geom) > 0 {
				for _, iss := range geom {
					addIssue(f.id, iss)
				}
			} else {
				bb := roundGPUDiffRect(f.raw)
				addIssue(f.id, gpuDiffInvariantIssue{
					Kind:    "focus-tab-unreachable",
					Message: fmt.Sprintf("tab: enabled text-field %q was not reached within %d Tab steps (raw=%.1f,%.1f %.1fx%.1f)", f.name, maxSteps, f.raw.X, f.raw.Y, f.raw.W, f.raw.H),
					Bounds:  &bb,
				})
			}
		}
	}

	// Restore initial focus state so downstream roundtrip/Esc parity peers stay clean.
	if mutated {
		if initialFocused != nil {
			cur := collectGPUDiffFocusSnapshot(tt)
			if cur.focusID != initialFocused.id {
				if idx, ok := cur.byID[initialFocused.id]; ok && cur.nodes[idx].role == ui.RoleTextField && !cur.nodes[idx].offscreen {
					tt.ClickAt(cur.nodes[idx].shown.Center())
				} else if initialFocused.name != "" {
					_ = tt.Focus(initialFocused.name)
				}
				gpuDiffSettle(tt, 2)
			}
		} else {
			tt.SetFocused(false)
			tt.SetFocused(true)
			gpuDiffSettle(tt, 2)
		}
	}

	return issues
}

func detectClippedFocusRingEdges(unfocused, focused *image.RGBA, b gpuDiffRect, scale float32) []string {
	if unfocused == nil || focused == nil || unfocused.Bounds() != focused.Bounds() {
		return nil
	}
	imgB := focused.Bounds()
	px := func(dip float32) int {
		return int(math.Round(float64(dip * scale)))
	}
	clampX := func(x int) int { return max(imgB.Min.X, min(imgB.Max.X-1, x)) }
	clampY := func(y int) int { return max(imgB.Min.Y, min(imgB.Max.Y-1, y)) }

	const minDelta = 18
	changedAt := func(x, y int) bool {
		if x < imgB.Min.X || x >= imgB.Max.X || y < imgB.Min.Y || y >= imgB.Max.Y {
			return false
		}
		a := unfocused.RGBAAt(x, y)
		c := focused.RGBAAt(x, y)
		dr := absInt(int(a.R) - int(c.R))
		dg := absInt(int(a.G) - int(c.G))
		db := absInt(int(a.B) - int(c.B))
		return max(dr, max(dg, db)) >= minDelta
	}

	// Sample the middle 50% of each straight edge strictly outside the inner
	// text bounds so the blinking caret cannot spoof an outer ring.
	midX0, midX1 := clampX(px(b.X+b.W*0.25)), clampX(px(b.X+b.W*0.75))
	midY0, midY1 := clampY(px(b.Y+b.H*0.25)), clampY(px(b.Y+b.H*0.75))
	if midX1 <= midX0 {
		midX0, midX1 = clampX(px(b.X)), clampX(px(b.X+b.W))
	}
	if midY1 <= midY0 {
		midY0, midY1 = clampY(px(b.Y)), clampY(px(b.Y+b.H))
	}

	const minCoverage = 0.60
	var missing []string

	// Top edge: search [1..16] DIP above text bounds.
	topHits, topTotal := 0, 0
	topY0, topY1 := px(b.Y-16), px(b.Y-1)
	for x := midX0; x <= midX1; x++ {
		topTotal++
		for y := topY1; y >= topY0; y-- {
			if changedAt(x, y) {
				topHits++
				break
			}
		}
	}
	if topTotal > 0 && float64(topHits)/float64(topTotal) < minCoverage {
		missing = append(missing, "top")
	}

	// Bottom edge: search [1..16] DIP below text bounds.
	botHits, botTotal := 0, 0
	botY0, botY1 := px(b.Y+b.H+1), px(b.Y+b.H+16)
	for x := midX0; x <= midX1; x++ {
		botTotal++
		for y := botY0; y <= botY1; y++ {
			if changedAt(x, y) {
				botHits++
				break
			}
		}
	}
	if botTotal > 0 && float64(botHits)/float64(botTotal) < minCoverage {
		missing = append(missing, "bottom")
	}

	// Left edge: search [1..22] DIP left of text bounds (covers fieldPadX=10 + border + 3 DIP ring).
	leftHits, leftTotal := 0, 0
	leftX0, leftX1 := px(b.X-22), px(b.X-1)
	for y := midY0; y <= midY1; y++ {
		leftTotal++
		for x := leftX1; x >= leftX0; x-- {
			if changedAt(x, y) {
				leftHits++
				break
			}
		}
	}
	if leftTotal > 0 && float64(leftHits)/float64(leftTotal) < minCoverage {
		missing = append(missing, "left")
	}

	// Right edge: search [1..52] DIP right of text bounds (covers fieldPadX, unit label, or eye button + ring).
	rightHits, rightTotal := 0, 0
	rightX0, rightX1 := px(b.X+b.W+1), px(b.X+b.W+52)
	for y := midY0; y <= midY1; y++ {
		rightTotal++
		for x := rightX0; x <= rightX1; x++ {
			if changedAt(x, y) {
				rightHits++
				break
			}
		}
	}
	if rightTotal > 0 && float64(rightHits)/float64(rightTotal) < minCoverage {
		missing = append(missing, "right")
	}

	return missing
}

func TestDetectClippedFocusRingEdges(t *testing.T) {
	t.Parallel()
	const w, h = 240, 120
	bg := color.RGBA{R: 240, G: 242, B: 246, A: 255}
	ring := color.RGBA{R: 60, G: 90, B: 225, A: 255}
	fillBg := func() *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				img.SetRGBA(x, y, bg)
			}
		}
		return img
	}
	drawRing := func(top, bottom, left, right bool) *image.RGBA {
		img := fillBg()
		// Simulated fieldBox around inner textfield bounds (40,40 160x20):
		// box is (30,34 180x32), ring is 2px outside at x=27..212, y=31..68.
		if top {
			for y := 31; y <= 32; y++ {
				for x := 27; x <= 212; x++ {
					img.SetRGBA(x, y, ring)
				}
			}
		}
		if bottom {
			for y := 67; y <= 68; y++ {
				for x := 27; x <= 212; x++ {
					img.SetRGBA(x, y, ring)
				}
			}
		}
		if left {
			for y := 31; y <= 68; y++ {
				for x := 27; x <= 28; x++ {
					img.SetRGBA(x, y, ring)
				}
			}
		}
		if right {
			for y := 31; y <= 68; y++ {
				for x := 211; x <= 212; x++ {
					img.SetRGBA(x, y, ring)
				}
			}
		}
		return img
	}

	unfocused := fillBg()
	bounds := gpuDiffRect{X: 40, Y: 40, W: 160, H: 20}

	if got := detectClippedFocusRingEdges(unfocused, drawRing(true, true, true, true), bounds, 1); len(got) != 0 {
		t.Fatalf("unclipped ring reported missing edges %v", got)
	}
	if got := detectClippedFocusRingEdges(unfocused, drawRing(false, true, false, true), bounds, 1); !slices.Equal(got, []string{"top", "left"}) {
		t.Fatalf("top+left clipped ring = %v, want [top left]", got)
	}
	if got := detectClippedFocusRingEdges(unfocused, drawRing(true, false, false, false), bounds, 1); !slices.Equal(got, []string{"bottom", "left", "right"}) {
		t.Fatalf("bottom+left+right clipped ring = %v, want [bottom left right]", got)
	}
}

func TestEvaluateGPUDiffFocusRingsCausesAndTabReveal(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	hasKind := func(issues []gpuDiffInvariantIssue, kind string) bool {
		for _, iss := range issues {
			if iss.Kind == kind {
				return true
			}
		}
		return false
	}

	// 1. Clean baseline scene (dialogScroll with unclipped fields + neutral button) -> 0 issues.
	t.Run("clean-pass", func(t *testing.T) {
		v1, v2 := ui.NewSignal("alpha"), ui.NewSignal("beta")
		tt := stillTester(func() {
			ui.Column().Style(style.Width(360), style.Height(220), style.Padding(16), style.Gap(10)).Children(func() {
				button(buttonPlain, "Neutral", nil).Key("rg-neutral")
				dialogScroll("rg-clean-scroll", style.Grow(1), style.MinHeight(0)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
						b1, _ := fieldBox("rg-c1", v1, "Field One", false)
						b1.Style(style.Grow(0), style.Width(style.Fill))
						b2, _ := fieldBox("rg-c2", v2, "Field Two", false)
						b2.Style(style.Grow(0), style.Width(style.Fill))
					})
				})
			})
		}, 400, 260)
		defer tt.Close()
		tt.Frame()
		if issues := evaluateGPUDiffFocusRingsWithRenderer(t, tt, 400, 260, 1, nil, true, nil); len(issues) != 0 {
			t.Fatalf("clean scene reported unexpected issues: %+v", issues)
		}
	})

	// 2. Window-outside fault -> focus-window-clipped (not scroll or occlusion).
	t.Run("window-outside", func(t *testing.T) {
		v := ui.NewSignal("overflow")
		tt := stillTester(func() {
			ui.Column().Style(style.Width(400), style.Height(200), style.Padding(16)).Children(func() {
				ui.Box().Style(style.Height(175))
				b, _ := fieldBox("rg-win", v, "OffWindow", false)
				b.Style(style.Grow(0), style.Width(style.Fill))
			})
		}, 400, 200)
		defer tt.Close()
		tt.Frame()
		issues := evaluateGPUDiffFocusRingsWithRenderer(t, tt, 400, 200, 1, nil, true, nil)
		if !hasKind(issues, "focus-window-clipped") || hasKind(issues, "focus-scroll-clipped") || hasKind(issues, "focus-occluded") {
			t.Fatalf("window-outside issues = %+v, want focus-window-clipped only", issues)
		}
	})

	// 3. Keyboard Tab scroll-viewport clip (including h<8 sliver and Offscreen bottom field)
	// using a bare inputRowBox + TextInputBase without frame reveal -> focus-scroll-clipped.
	t.Run("scroll-tab-clipped", func(t *testing.T) {
		vals := make([]*ui.Signal[string], 6)
		for i := range vals {
			vals[i] = ui.NewSignal("val")
		}
		tt := stillTester(func() {
			ui.Column().Style(style.Width(360), style.Height(150), style.Padding(12), style.Gap(6)).Children(func() {
				button(buttonPlain, "Cancel", nil).Key("rg-scroll-cancel")
				dialogScroll("rg-overflow-scroll", style.Grow(1), style.MinHeight(0)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
						for i := range vals {
							box := inputRowBox("", style.Width(style.Fill), style.Height(32), style.Padding(0, fieldPadX))
							box.Children(func() {
								in := ui.TextInputBase(vals[i]).Placeholder("Row")
								in.Key("rg-row-"+strconv.Itoa(i)).Label("Row "+strconv.Itoa(i)).FocusRing(false).Style(style.Grow(1), style.MinWidth(0), style.FontSize(13))
							})
						}
					})
				})
			})
		}, 400, 160)
		defer tt.Close()
		tt.Frame()
		snap := collectGPUDiffFocusSnapshot(tt)
		sawOffscreen := false
		for _, n := range snap.nodes {
			if n.role == ui.RoleTextField && n.offscreen {
				sawOffscreen = true
			}
		}
		if !sawOffscreen {
			t.Fatal("test setup: expected at least one initially offscreen textfield")
		}
		issues := evaluateGPUDiffFocusRingsWithRenderer(t, tt, 400, 160, 1, nil, true, nil)
		if !hasKind(issues, "focus-scroll-clipped") || hasKind(issues, "focus-window-clipped") {
			t.Fatalf("scroll-tab-clipped issues = %+v, want focus-scroll-clipped", issues)
		}
	})

	// 4. Non-scroll Overflow(Clip) ancestor clipping a field inside the window -> focus-container-clipped.
	t.Run("container-clipped", func(t *testing.T) {
		v := ui.NewSignal("clipped")
		tt := stillTester(func() {
			ui.Column().Style(style.Width(400), style.Height(200), style.Padding(16)).Children(func() {
				ui.Box().Style(style.Width(260), style.Height(10), style.Overflow(style.Clip)).Children(func() {
					b, _ := fieldBox("rg-clip", v, "Clipped", false)
					b.Style(style.Grow(0), style.Width(style.Fill))
				})
			})
		}, 400, 200)
		defer tt.Close()
		tt.Frame()
		issues := evaluateGPUDiffFocusRingsWithRenderer(t, tt, 400, 200, 1, nil, true, nil)
		if !hasKind(issues, "focus-container-clipped") {
			t.Fatalf("container-clipped issues = %+v, want focus-container-clipped", issues)
		}
	})

	// 5. Occluded fields (both labeled sibling button and anonymous clickable overlay) -> focus-occluded.
	for _, tc := range []struct {
		name      string
		anonymous bool
	}{{"occluded-labeled", false}, {"occluded-anonymous-click", true}} {
		t.Run(tc.name, func(t *testing.T) {
			v := ui.NewSignal("covered")
			tt := stillTester(func() {
				ui.Box().Style(style.Width(400), style.Height(200), style.Padding(16)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
						b, _ := fieldBox("rg-occ", v, "Covered", false)
						b.Style(style.Grow(0), style.Width(style.Fill))
					})
					if tc.anonymous {
						ui.Box().OnClick(func() {}).Style(
							style.Position(style.Absolute), style.Left(16), style.Top(16), style.Width(368), style.Height(40),
						)
					} else {
						ui.ButtonBase().Key("rg-blocker").Label("Blocker").OnClick(func() {}).Style(
							style.Position(style.Absolute), style.Left(16), style.Top(16), style.Width(368), style.Height(40),
						)
					}
				})
			}, 400, 200)
			defer tt.Close()
			tt.Frame()
			issues := evaluateGPUDiffFocusRingsWithRenderer(t, tt, 400, 200, 1, nil, true, nil)
			if !hasKind(issues, "focus-occluded") || hasKind(issues, "focus-window-clipped") || hasKind(issues, "focus-scroll-clipped") {
				t.Fatalf("%s issues = %+v, want focus-occluded only", tc.name, issues)
			}
		})
	}

	// 6. Synthetic renderer verifies pixel-ring check uses unclipped raw bounds and catches missing edge.
	t.Run("synthetic-pixel-ring", func(t *testing.T) {
		v := ui.NewSignal("ring")
		var in *ui.TextInputElement
		tt := stillTester(func() {
			ui.Column().Style(style.Width(320), style.Height(160), style.Padding(20), style.Gap(12)).Children(func() {
				button(buttonPlain, "Away", nil).Key("rg-away")
				var b ui.Element
				b, in = fieldBox("rg-px", v, "PixelField", false)
				b.Style(style.Grow(0), style.Width(240))
			})
		}, 320, 160)
		defer tt.Close()
		tt.Frame()

		synthRender := func(drawBottom bool) func() *image.RGBA {
			return func() *image.RGBA {
				img := image.NewRGBA(image.Rect(0, 0, 320, 160))
				bg := color.RGBA{R: 240, G: 242, B: 246, A: 255}
				for y := range 160 {
					for x := range 320 {
						img.SetRGBA(x, y, bg)
					}
				}
				if !in.Focused() {
					return img
				}
				ring := color.RGBA{R: 60, G: 90, B: 225, A: 255}
				snap := collectGPUDiffFocusSnapshot(tt)
				for _, n := range snap.nodes {
					if n.role == ui.RoleTextField && n.focused {
						f := gpuDiffFocusRingFrame(n.raw)
						x0, x1 := int(f.X)-2, int(f.X+f.W)+2
						y0, y1 := int(f.Y)-2, int(f.Y+f.H)+2
						for x := x0; x <= x1; x++ {
							img.SetRGBA(x, y0, ring)
							img.SetRGBA(x, y0+1, ring)
							if drawBottom {
								img.SetRGBA(x, y1, ring)
								img.SetRGBA(x, y1-1, ring)
							}
						}
						for y := y0; y <= y1; y++ {
							img.SetRGBA(x0, y, ring)
							img.SetRGBA(x0+1, y, ring)
							img.SetRGBA(x1, y, ring)
							img.SetRGBA(x1-1, y, ring)
						}
					}
				}
				return img
			}
		}

		if issues := evaluateGPUDiffFocusRingsWithRenderer(t, tt, 320, 160, 1, nil, true, synthRender(true)); len(issues) != 0 {
			t.Fatalf("full synthetic ring reported issues: %+v", issues)
		}
		if issues := evaluateGPUDiffFocusRingsWithRenderer(t, tt, 320, 160, 1, nil, true, synthRender(false)); !hasKind(issues, "focus-ring-clipped") {
			t.Fatalf("bottom-clipped synthetic ring issues = %+v, want focus-ring-clipped", issues)
		}
	})
}

func gpuDiffRectsOverlap(a, b ui.Rect) bool {
	return a.X < b.X+b.W && a.X+a.W > b.X && a.Y < b.Y+b.H && a.Y+a.H > b.Y
}

func writeGPUDiffPNG(t *testing.T, path string, img *image.RGBA) {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png %s: %v", path, err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write png %s: %v", path, err)
	}
}

func gpuDiffDeterministicCoverPNG() []byte {
	raw := image.NewRGBA(image.Rect(0, 0, 96, 96))
	for y := range 96 {
		for x := range 96 {
			r := uint8(35 + (x*165)/96)
			g := uint8(55 + (y*120)/96)
			b := uint8(195 - (x*95)/96)
			dx, dy := x-48, y-48
			if dx*dx+dy*dy < 22*22 {
				r, g, b = 235, 195, 72
			}
			raw.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, raw); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func gpuDiffLocale() string {
	if loc := strings.TrimSpace(os.Getenv(gpuDiffLocaleEnv)); loc != "" {
		return loc
	}
	return "en"
}

func gpuDiffConfigureTester(tt *ui.Tester, theme string, scale float32, reduceMotion bool) {
	tt.SetLocale(gpuDiffLocale())
	tt.SetScale(scale)
	tt.SetDark(theme != "light")
	tt.SetReduceMotion(reduceMotion)
}

func gpuDiffSettle(tt *ui.Tester, frames int) {
	for range frames {
		tt.Frame()
		tt.Advance(32 * time.Millisecond)
	}
	tt.Frame()
}

func gpuDiffSpatial16Snapshot(mix spatial.ObjectMix, tuning spatial.Tuning, orient spatial.Orientation, opts spatial.BinauralOptions) spatial.SceneSnapshot {
	snap := spatial.SceneSnapshot{
		Frame:       48000,
		SampleRate:  48000,
		Sequence:    1,
		Layout:      spatial.Binaural,
		Objects:     16,
		Beds:        10,
		Dynamic:     6,
		LFE:         3,
		LFERMS:      0.38,
		LFEPeak:     0.62,
		SpeakerRMS:  [12]float32{0.34, 0.32, 0.42, 0.38, 0.21, 0.19, 0.26, 0.24, 0.29, 0.27, 0.16, 0.15},
		Orientation: orient,
		Tuning:      tuning,
		Mix:         mix,
		Head:        opts.Head,
		Room:        opts.Room,
		Dynamics:    opts.Dynamics,
	}
	beds := []struct {
		name    string
		x, y, z float32
		lfe     bool
	}{
		{"L", -1, 1, 0, false},
		{"R", 1, 1, 0, false},
		{"C", 0, 1, 0, false},
		{"LFE", 0, 0, 0, true},
		{"Ls", -1, -0.2, 0, false},
		{"Rs", 1, -0.2, 0, false},
		{"Lrs", -0.8, -1, 0, false},
		{"Rrs", 0.8, -1, 0, false},
		{"Ltf", -0.7, 0.6, 1, false},
		{"Rtf", 0.7, 0.6, 1, false},
	}
	for i, b := range beds {
		o := spatial.SceneObject{
			Index: i, Bed: b.name, IsLFE: b.lfe, Active: true,
			X: b.x, Y: b.y, Z: b.z, Gain: 1,
			RMS: 0.26 + float32(i%4)*0.04, Peak: 0.46 + float32(i%3)*0.06,
		}
		o.Soloed = mix.Soloed(i)
		o.Muted = mix.Muted(i)
		o.Audible = mix.Audible(i)
		snap.Object[i] = o
	}
	for i := 10; i < 16; i++ {
		angle := float64(i-10) * math.Pi / 3.0
		o := spatial.SceneObject{
			Index: i, Active: true,
			X: float32(0.75 * math.Cos(angle)), Y: float32(0.75 * math.Sin(angle)), Z: 0.45 + float32((i-10)%3)*0.2,
			Gain: 1, RMS: 0.30 + float32((i-10)%3)*0.05, Peak: 0.54 + float32((i-10)%3)*0.05,
		}
		o.Soloed = mix.Soloed(i)
		o.Muted = mix.Muted(i)
		o.Audible = mix.Audible(i)
		snap.Object[i] = o
	}
	return snap
}

func gpuDiffNewPlayerApp(t *testing.T, theme string, flatBackdrop bool, withSpatial16 bool) (*App, *gpuDiffArtTracker, string) {
	t.Helper()
	prefs := mode.DefaultSettings()
	prefs.Mode = mode.Standalone
	a, act := newTestApp(prefs)
	a.Act = applyingActions{fakeActions: act, app: a}
	a.Theme = theme
	a.FlatBackdrop = flatBackdrop
	art, coverURL := gpuDiffAttachDeterministicArt(a)

	p := NewPlayback()
	p.Send = func(cmd string, val float64) {
		st := p.State.Peek()
		switch cmd {
		case "seek":
			st.Position = time.Duration(val * float64(time.Second))
			p.Update(st)
		case "volume":
			st.Volume = val
			p.Update(st)
		}
	}
	a.Player = p
	p.Available.Set(true)

	var spatialCtrl *playerstate.SpatialControl
	if withSpatial16 {
		var (
			curMix    spatial.ObjectMix
			curTuning = spatial.Tuning{HeightScale: 1}
			curOrient spatial.Orientation
			curBin    = spatial.BinauralOptions{Head: "D2", Room: spatial.RoomDry, Dynamics: true}
		)
		spatialCtrl = &playerstate.SpatialControl{
			Scene: func() (spatial.SceneSnapshot, bool) {
				return gpuDiffSpatial16Snapshot(curMix, curTuning, curOrient, curBin), true
			},
			SetInteractive:  func(bool) {},
			SetOrientation:  func(o spatial.Orientation) error { curOrient = o; return nil },
			HeadOrientation: func() spatial.Orientation { return curOrient },
			SetObjectMix:    func(m spatial.ObjectMix) { curMix = m },
			ObjectMix:       func() spatial.ObjectMix { return curMix },
			SetTuning:       func(tu spatial.Tuning) error { curTuning = tu; return nil },
			Tuning:          func() spatial.Tuning { return curTuning },
			SetBinaural:     func(b spatial.BinauralOptions) error { curBin = b; return nil },
			Binaural:        func() spatial.BinauralOptions { return curBin },
			RecenterHead:    func() { curOrient = spatial.Orientation{} },
		}
	}

	tracks := []listening.Track{
		{ID: "t1", Title: "Haruhikage", Artist: "MyGO!!!!!", Album: "Meisekiha", Cover: coverURL, Duration: 245 * time.Second},
		{ID: "t2", Title: "Mayoiuta", Artist: "MyGO!!!!!", Album: "Meisekiha", Cover: coverURL, Duration: 212 * time.Second},
		{ID: "t3", Title: "Hekitenbansou", Artist: "MyGO!!!!!", Album: "Meisekiha", Cover: coverURL, Duration: 230 * time.Second},
	}
	p.Begin(tracks, listening.Start{})
	sig := playerstate.Signal{SampleRate: 48000, Bitrate: 768000, Quality: playerstate.SlotAtmosEC3, SpatialLayout: "binaural"}
	codec := "ec3"
	if !withSpatial16 {
		sig = playerstate.Signal{SampleRate: 96000, BitDepth: 24, Quality: playerstate.SlotHiRes}
		codec = "alac"
	}
	p.Update(listening.Status{
		ID:       "t1",
		Playing:  true,
		Codec:    codec,
		Position: 62 * time.Second,
		Duration: 245 * time.Second,
		Volume:   0.72,
		Signal:   sig,
		Spatial:  spatialCtrl,
	})
	return a, art, coverURL
}

func gpuDiffPopulateCDNPresets(a *App) {
	a.ensureSignals()
	a.set.cdnOptOpen = true
	a.set.cdnOptNodesOpen = false
	a.Store.Config.Values = map[string]any{
		"download": map[string]any{
			"media_cdn_ip": "221.231.47.26, 17.253.85.137",
		},
	}
	a.Store.Config.MediaCDNOptimize.Loaded = true
	a.Store.Config.MediaCDNOptimize.Snapshot = client.MediaCDNOptimizeSnapshot{
		State:            "completed",
		Phase:            "done",
		Done:             3,
		Total:            3,
		Discovered:       28,
		Reachable:        24,
		Benchmarked:      3,
		ThroughputTested: true,
		ColdTested:       true,
		Presets: []client.MediaCDNPreset{
			{ID: "dns", Recommended: true, PoolMBps: 51.2, Samples: []float64{50.4, 51.2, 56.8}},
			{ID: "balanced", IPs: []string{"221.231.47.26", "17.253.85.137"}, Value: "221.231.47.26, 17.253.85.137", PoolMBps: 43.1, Samples: []float64{37.5, 43.3, 43.1}, PeakMBps: 56.7, ColdMBps: 22.4, BestMS: 18},
			{ID: "stable", IPs: []string{"17.253.85.137", "17.253.71.143"}, Value: "17.253.85.137, 17.253.71.143", PoolMBps: 27.4, Samples: []float64{27.4, 34.3, 24.1}, PeakMBps: 34.7, ColdMBps: 22.4, BestMS: 44},
		},
		Nodes: []client.MediaCDNNodeResult{
			{IP: "221.231.47.26", Class: "domestic_cdn", Provider: "alibaba", PoP: "cn7444", LatencyMS: 18, SpeedMBps: 56.7, HotCache: "hit", ColdMBps: 7.4, ColdCache: "hit"},
			{IP: "17.253.85.137", Class: "apple_edge", Provider: "apple", PoP: "hkhkg1", LatencyMS: 44, SpeedMBps: 34.7, HotCache: "hit", ColdMBps: 22.4, ColdCache: "miss"},
		},
	}
}

func gpuDiffPopulateQueueWall(a *App, coverURL string, completedCount int) {
	jobs := make([]domain.Job, 0, completedCount+1)
	jobs = append(jobs, domain.Job{
		ID:             "j-now",
		Type:           "album",
		Status:         domain.JobRunning,
		Title:          "Meisekiha",
		ArtistName:     "MyGO!!!!!",
		ArtworkURL:     coverURL,
		TotalItems:     13,
		CompletedItems: 6,
		CreatedAt:      gpuDiffFixedNow.Add(-2 * time.Minute),
	})
	for i := 1; i <= completedCount; i++ {
		fin := gpuDiffFixedNow.Add(-time.Duration(i) * time.Hour)
		jobs = append(jobs, domain.Job{
			ID:             fmt.Sprintf("j-done-%d", i),
			Type:           "album",
			Status:         domain.JobCompleted,
			Title:          fmt.Sprintf("Archive Album %d", i),
			ArtistName:     fmt.Sprintf("Band %d", i),
			ArtworkURL:     fmt.Sprintf("https://example.test/gpu-diff-cover-%d/{w}x{h}bb.png", i),
			TotalItems:     10,
			CompletedItems: 10,
			CreatedAt:      gpuDiffFixedNow.Add(-time.Duration(i+1) * time.Hour),
			FinishedAt:     &fin,
		})
	}
	a.Store.ApplySnapshot(client.DownloadList{
		StatusCounts: domain.JobStatusCounts{Running: 1, Completed: completedCount, Total: completedCount + 1},
		Downloads:    jobs,
	})
	a.Store.Job("j-now").Items = []domain.JobItem{
		{ID: "i1", Index: 1, Title: "Mayoiuta", Status: domain.ItemCompleted},
		{ID: "i2", Index: 2, Title: "Haruhikage", Status: domain.ItemDownloading, Progress: domain.ItemProgress{Download: 0.55}},
		{ID: "i3", Index: 3, Title: "Shiori", Status: domain.ItemQueued},
	}
	a.Sync()
}
