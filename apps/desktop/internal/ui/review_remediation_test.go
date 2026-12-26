package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	wallpaperui "amdl/apps/desktop/internal/ui/wallpaper"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/db"
	"amdl/internal/db/dbtest"
	"amdl/internal/domain"
	"amdl/internal/hooks"
	"amdl/internal/outputrule"
	"amdl/internal/themes"
)

func TestNewWebhookDoesNotAutoEnableDisabledMasterSwitch(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var masterPutCount atomic.Int32
	var hookPutCount atomic.Int32
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/hooks": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, client.Hooks{
				Enabled: false,
				Entries: []client.HookEntry{
					{Name: "existing-1", Type: "webhook", Preset: "ntfy", Enabled: true, Events: []string{"job_finished"}},
					{Name: "existing-2", Type: "exec", Enabled: true, Events: []string{"job_finished"}},
				},
			})
		},
		"PUT /api/v1/hooks": func(w http.ResponseWriter, r *http.Request) {
			masterPutCount.Add(1)
			testkit.Reply(w, http.StatusOK, client.Hooks{Enabled: true})
		},
		"PUT /api/v1/hooks/{name}": func(w http.ResponseWriter, r *http.Request) {
			hookPutCount.Add(1)
			testkit.Reply(w, http.StatusOK, client.HookEntry{
				Name: r.PathValue("name"), Type: "webhook", Preset: "ntfy", Enabled: true, Events: []string{"job_finished"},
			})
		},
	})
	run(func() bool { return a.Store.Loaded })
	a.Store.Server.HookPresets = []client.HookPreset{{
		ID: "ntfy", Name: "ntfy", Kind: "notify", Events: []string{"job_finished"},
		Fields: []client.HookField{{Key: "url", Label: "URL"}},
	}}
	a.Store.Server.Hooks = &client.Hooks{
		Enabled: false,
		Entries: []client.HookEntry{
			{Name: "existing-1", Type: "webhook", Preset: "ntfy", Enabled: true, Events: []string{"job_finished"}},
			{Name: "existing-2", Type: "exec", Enabled: true, Events: []string{"job_finished"}},
		},
	}

	tt := stillTester(a.View, 1280, 840)
	defer tt.Close()
	tt.Frame()

	a.openHookSheet(nil, "ntfy")
	tt.Frame()
	a.hookAsk.fieldSigs["url"].Set("https://ntfy.sh/test-topic")
	a.saveHook(a.hookAsk)
	run(func() bool { return hookPutCount.Load() == 1 && (a.hookAsk == nil || !a.hookAsk.open) })
	tt.Frame()

	if masterPutCount.Load() != 0 {
		t.Fatalf("creating new webhook unexpectedly flipped master hooks switch (%d PUT /api/v1/hooks calls)", masterPutCount.Load())
	}
	if a.Store.Server.Hooks.Enabled {
		t.Fatalf("master hooks switch became enabled after creating new webhook")
	}
}

func TestRuleAndHookPreSaveFetchBlocksStaleOverwriteAndResurrectionWithoutSSE(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var (
		ruleGetMode atomic.Int32 // 0=initial, 1=modified externally, 2=deleted externally, 3=fetch error
		rulePuts    atomic.Int32
		hookGetMode atomic.Int32 // 0=initial, 1=modified externally, 2=deleted externally, 3=fetch error
		hookPuts    atomic.Int32
	)
	origRule := client.Rule{
		ID: "r1", Name: "Initial Rule", Enabled: true, Match: "all",
		Actions: []outputrule.Action{{Processor: outputrule.ProcessorJoin, Params: map[string]string{"separator": ", ", "apply_to": "both"}}},
	}
	modRule := origRule.Clone()
	modRule.Name = "CLI Modified Rule"

	origHook := client.HookEntry{Name: "h1", Type: "webhook", Preset: "ntfy", Enabled: true, Events: []string{"job_finished"}}
	modHook := origHook
	modHook.Events = []string{"job_finished", "job_failed"}

	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/rules": func(w http.ResponseWriter, r *http.Request) {
			switch ruleGetMode.Load() {
			case 1:
				testkit.Reply(w, http.StatusOK, client.Rules{Rules: []client.Rule{modRule}})
			case 2:
				testkit.Reply(w, http.StatusOK, client.Rules{Rules: nil})
			case 3:
				testkit.Reply(w, http.StatusServiceUnavailable, map[string]any{"error": map[string]string{"code": "unavailable", "message": "backend down"}})
			default:
				testkit.Reply(w, http.StatusOK, client.Rules{Rules: []client.Rule{origRule}})
			}
		},
		"PUT /api/v1/rules/{id}": func(w http.ResponseWriter, r *http.Request) {
			rulePuts.Add(1)
			testkit.Reply(w, http.StatusOK, origRule)
		},
		"GET /api/v1/hooks": func(w http.ResponseWriter, r *http.Request) {
			switch hookGetMode.Load() {
			case 1:
				testkit.Reply(w, http.StatusOK, client.Hooks{Enabled: true, Entries: []client.HookEntry{modHook}})
			case 2:
				testkit.Reply(w, http.StatusOK, client.Hooks{Enabled: true, Entries: nil})
			case 3:
				testkit.Reply(w, http.StatusServiceUnavailable, map[string]any{"error": map[string]string{"code": "unavailable", "message": "backend down"}})
			default:
				testkit.Reply(w, http.StatusOK, client.Hooks{Enabled: true, Entries: []client.HookEntry{origHook}})
			}
		},
		"PUT /api/v1/hooks/{name}": func(w http.ResponseWriter, r *http.Request) {
			hookPuts.Add(1)
			testkit.Reply(w, http.StatusOK, origHook)
		},
	})
	run(func() bool { return a.Store.Loaded })
	a.Store.Server.Rules = &client.Rules{Rules: []client.Rule{origRule}}
	a.Store.Server.Hooks = &client.Hooks{Enabled: true, Entries: []client.HookEntry{origHook}}
	a.Store.Server.HookPresets = []client.HookPreset{{ID: "ntfy", Name: "ntfy", Kind: "notify"}}

	tt := stillTester(a.View, 1280, 840)
	defer tt.Close()
	tt.Frame()

	// 1. Rule edited externally without SSE: pre-save fetch must block PUT and enter conflict.
	a.openRuleSheet(&origRule, "")
	tt.Frame()
	ruleGetMode.Store(1)
	a.saveRule(a.ruleAsk)
	run(func() bool { return !a.ruleAsk.busy })
	if rulePuts.Load() != 0 || a.ruleAsk.conflictKind != "changed" {
		t.Fatalf("rule pre-save conflict check failed: puts=%d conflict=%q err=%q", rulePuts.Load(), a.ruleAsk.conflictKind, a.ruleAsk.err)
	}

	// 2. Rule deleted externally without SSE: pre-save fetch must block resurrection.
	a.ruleAsk = nil
	a.Store.Server.Rules = &client.Rules{Rules: []client.Rule{origRule}}
	a.openRuleSheet(&origRule, "")
	tt.Frame()
	ruleGetMode.Store(2)
	a.saveRule(a.ruleAsk)
	run(func() bool { return !a.ruleAsk.busy })
	if rulePuts.Load() != 0 || a.ruleAsk.conflictKind != "deleted" {
		t.Fatalf("rule pre-save delete check failed: puts=%d conflict=%q", rulePuts.Load(), a.ruleAsk.conflictKind)
	}

	// 3. Rule pre-save fetch error must abort write and surface error.
	a.ruleAsk = nil
	a.Store.Server.Rules = &client.Rules{Rules: []client.Rule{origRule}}
	a.openRuleSheet(&origRule, "")
	tt.Frame()
	ruleGetMode.Store(3)
	a.saveRule(a.ruleAsk)
	run(func() bool { return !a.ruleAsk.busy })
	if rulePuts.Load() != 0 || a.ruleAsk.err == "" {
		t.Fatalf("rule pre-save fetch error must abort write: puts=%d err=%q", rulePuts.Load(), a.ruleAsk.err)
	}

	// 4. Hook edited externally without SSE: pre-save fetch must block PUT and enter conflict.
	a.openHookSheet(&origHook, "")
	tt.Frame()
	hookGetMode.Store(1)
	a.saveHook(a.hookAsk)
	run(func() bool { return !a.hookAsk.busy })
	if hookPuts.Load() != 0 || a.hookAsk.conflictKind != "changed" {
		t.Fatalf("hook pre-save conflict check failed: puts=%d conflict=%q err=%q", hookPuts.Load(), a.hookAsk.conflictKind, a.hookAsk.err)
	}

	// 5. Hook deleted externally without SSE: pre-save fetch must block PUT and mark deleted.
	a.hookAsk = nil
	a.Store.Server.Hooks = &client.Hooks{Enabled: true, Entries: []client.HookEntry{origHook}}
	a.openHookSheet(&origHook, "")
	tt.Frame()
	hookGetMode.Store(2)
	a.saveHook(a.hookAsk)
	run(func() bool { return !a.hookAsk.busy })
	if hookPuts.Load() != 0 || a.hookAsk.conflictKind != "deleted" {
		t.Fatalf("hook pre-save delete check failed: puts=%d conflict=%q", hookPuts.Load(), a.hookAsk.conflictKind)
	}
}

func TestDeletedHookRecreateEntersServiceConfigKeepingEvents(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var puts atomic.Int32
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"PUT /api/v1/hooks/{name}": func(w http.ResponseWriter, r *http.Request) {
			puts.Add(1)
			testkit.Reply(w, http.StatusBadRequest, map[string]any{"error": map[string]string{"code": "invalid", "message": "url required"}})
		},
	})
	run(func() bool { return a.Store.Loaded })
	a.Store.Server.HookPresets = []client.HookPreset{{
		ID: "ntfy", Name: "ntfy", Kind: "notify",
		Fields: []client.HookField{{Key: "url", Label: "Topic URL"}},
	}}
	orig := client.HookEntry{
		Name: "alerts", Type: "webhook", Preset: "ntfy", Enabled: true,
		Events: []string{"job_finished", "job_failed"}, JobTypes: []string{"album"},
	}
	a.Store.Server.Hooks = &client.Hooks{Enabled: true, Entries: []client.HookEntry{orig}}

	tt := stillTester(a.View, 1280, 840)
	defer tt.Close()
	tt.Frame()

	a.openHookSheet(&orig, "")
	tt.Frame()
	a.Store.Server.Hooks = &client.Hooks{Enabled: true}
	bumpSignal(a.sig.revHooks)
	a.Sync()
	tt.Frame()
	if a.hookAsk.conflictKind != "deleted" {
		t.Fatalf("expected deleted conflict, got %q", a.hookAsk.conflictKind)
	}

	if err := tt.Click(locales.ActionRecreate()); err != nil {
		t.Fatalf("click Recreate: %v", err)
	}
	tt.Frame()

	if puts.Load() != 0 {
		t.Fatalf("Recreate sent premature PUT without service credentials (%d puts)", puts.Load())
	}
	d := a.hookAsk
	if d == nil || d.editing != "" || d.preset != "ntfy" || d.name != "alerts" {
		t.Fatalf("Recreate did not enter fresh service config for alerts/ntfy: %+v", d)
	}
	if !d.events["job_finished"] || !d.events["job_failed"] || !d.types["album"] {
		t.Fatalf("Recreate dropped events/types: events=%v types=%v", d.events, d.types)
	}
	if _, ok := d.fieldSigs["url"]; !ok {
		t.Fatalf("Recreate did not initialize service fields for entering URL/credentials")
	}
}

func TestWallpaperCacheMultiSubscriberAndRetryAfterFailure(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	img.Set(0, 0, color.RGBA{R: 120, G: 180, B: 240, A: 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	goodPNG := buf.Bytes()

	var attempt atomic.Int32
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempt.Add(1)
		if n == 1 {
			started <- struct{}{}
			<-release
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(goodPNG)
	}))
	defer srv.Close()

	wc := wallpaperui.NewCache()
	url := srv.URL + "/bg.png"
	sub1 := make(chan struct{}, 1)
	sub2 := make(chan struct{}, 1)

	wc.GetEntry(url, nil, url, true, func() { sub1 <- struct{}{} })
	<-started
	// Second mount subscribes while first fetch is still in flight.
	wc.GetEntry(url, nil, url, true, func() { sub2 <- struct{}{} })
	close(release)

	for i, ch := range []chan struct{}{sub1, sub2} {
		select {
		case <-ch:
		case <-time.After(3 * time.Second):
			t.Fatalf("subscriber %d never notified for in-flight wallpaper fetch", i+1)
		}
	}
	if ent, errText := wc.GetCached(url); ent != nil || errText == "" {
		t.Fatalf("expected failed fetch error recorded without caching entry: ent=%v err=%q", ent, errText)
	}

	// Clearing error (user re-entering/retrying URL) must retry and succeed!
	wc.ClearError(url)
	sub3 := make(chan struct{}, 1)
	wc.GetEntry(url, nil, url, true, func() { sub3 <- struct{}{} })
	select {
	case <-sub3:
	case <-time.After(3 * time.Second):
		t.Fatal("retry fetch never completed")
	}
	if ent, errText := wc.GetCached(url); !wc.HasImage(ent) || errText != "" {
		t.Fatalf("expected retry to decode wallpaper cleanly: hasImage=%v err=%q", wc.HasImage(ent), errText)
	}
}

func TestWallpaperPathValidationAndUploadGenRaceGuard(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// Strictly allow /api/v1/themes/assets/<64-hex>.(png|jpg|webp), reject nested paths, non-asset IDs, arbitrary /api/, and traversal.
	validAsset := "/api/v1/themes/assets/" + strings.Repeat("a", 64) + ".png"
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{validAsset, true},
		{"/api/v1/themes/assets/dir/file.png", false},
		{"/api/v1/themes/assets/abc123.png", false},
		{"/api/v1/system", false},
		{"/api/v1/themes/assets/", false},
		{"/api/v1/themes/assets/../secret", false},
		{"/api/v1/themes/assets/a?x=1", false},
	} {
		if got := wallpaperui.IsValidWallpaperURL(tc.raw); got != tc.want {
			t.Fatalf("isValidWallpaperURL(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}

	var releasePick func(name, ct string, data []byte, err string)
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"POST /api/v1/themes/assets": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, themes.AssetMeta{AssetID: "asset-late"})
		},
	})
	run(func() bool { return a.Store.Loaded })
	a.PickImageFile = func(done func(name, contentType string, data []byte, err string)) {
		releasePick = done
	}

	// Relative /api/v1/themes/assets/<valid-id> resolves against client base URL.
	resolved := a.wallpaperURLFor(&themes.Theme{
		Background: &themes.Background{Mode: "image", ImageURL: validAsset},
	})
	if !strings.HasPrefix(resolved, "http://") || !strings.HasSuffix(resolved, validAsset) {
		t.Fatalf("wallpaperURLFor did not resolve theme asset path against client base: %q", resolved)
	}

	ed := a.ensureThemeEditor()
	ed.open = true
	ed.bgModeSig.Set(1)
	ed.bgURLErr = locales.SettingsThemeInvalidURL()
	tt := stillTester(a.View, 1280, 920)
	defer tt.Close()
	a.GoSettings("appearance")
	tt.Frame()

	// Start upload, then switch URL before picker callback arrives -> late upload must be ignored.
	a.chooseAndUploadWallpaper(a.uiCtx())
	if releasePick == nil {
		t.Fatal("PickImageFile not invoked")
	}
	ed.bgURLSig.Set("https://example.com/manual.png")
	ed.uploadGen++ // simulated source change / urlIn.OnChange
	ed.ensureBackground().ImageURL = "https://example.com/manual.png"
	releasePick("late.png", "image/png", []byte{1, 2, 3}, "")
	tt.Frame()
	if ed.draft.Background.ImageURL != "https://example.com/manual.png" || ed.draft.Background.AssetID != "" {
		t.Fatalf("late upload overwrote newer manual URL: %+v", ed.draft.Background)
	}
}

func TestLocalizeRuleErrorWithRealOutputruleCheckTextAndCJKColumns(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// 1. Real outputrule.CheckText Go unmarshal type errors must never leak Go types.
	for _, raw := range []string{
		`{"version":"bad","name":"x","actions":[{"processor":"trim"}]}`,
		`{"version":1,"name":"x","conditions":"not-an-array","actions":[{"processor":"trim"}]}`,
		`{"version":1,"name":"x","actions":[{"processor":123}]}`,
	} {
		_, err := outputrule.CheckText(raw)
		if err == nil {
			t.Fatalf("expected error from outputrule.CheckText(%s)", raw)
		}
		msg, _ := localizeRuleError(err, raw)
		lower := strings.ToLower(msg)
		for _, leaked := range []string{"cannot unmarshal", "into go", "outputrule.", "struct field"} {
			if strings.Contains(lower, leaked) {
				t.Fatalf("localizeRuleError leaked %q in %q (raw err=%v)", leaked, msg, err)
			}
		}
		if !strings.Contains(msg, locales.RuleErrInvalidFieldType()) {
			t.Fatalf("localizeRuleError(%s) = %q, want %q", raw, msg, locales.RuleErrInvalidFieldType())
		}
	}

	// 2. Chinese JSON syntax error must compute 1-based column by Unicode rune, not UTF-8 bytes.
	cjkBad := "{\"name\":\"中文名称\", bad}"
	_, err := outputrule.CheckText(cjkBad)
	if err == nil {
		t.Fatal("expected syntax error on CJK JSON")
	}
	msg, _ := localizeRuleError(err, cjkBad)
	// Characters before 'b': { " n a m e " : " 中 文 名 称 " , space -> 16 runes -> col 17 (bytes would be 25!).
	want := locales.RuleErrSyntaxAt("1", "17")
	if msg != want {
		t.Fatalf("CJK JSON syntax location = %q, want rune-based %q (raw err=%v)", msg, want, err)
	}
}

func TestConnectionApplyBlocksInFlightAndRevertedFailedURLAllowsSignedOutAMDL(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	prefs := mode.DefaultSettings()
	prefs.Mode = mode.Remote
	prefs.RemoteURL = "http://127.0.0.1:18570"
	a, act := newTestApp(prefs)
	var applied []mode.Settings
	var finishTest func([]mode.Check)
	a.Act = customConnActions{
		fakeActions: act,
		onApply:     func(s mode.Settings) { applied = append(applied, s) },
		onTest:      func(_ string, done func([]mode.Check)) { finishTest = done },
	}
	a.Store.Conn.Phase = client.Live
	a.Store.Server.Read = time.Now()
	a.Store.Server.Health = &client.Health{Status: "ok"}

	tt := stillTester(a.View, 1280, 900)
	defer tt.Close()
	a.GoSettings("connection")
	tt.Frame()

	// 1. Start testing a new URL: while in flight, Apply must be disabled and blocked.
	a.set.remoteURLSig.Set("http://bad-host:9999/")
	a.set.draft.RemoteURL = "http://bad-host:9999/"
	a.runTest("http://bad-host:9999/", time.Now())
	tt.Frame()
	if btn, ok := tt.AccessByRole(ui.RoleButton, locales.ActionApply()); !ok || !btn.Disabled {
		t.Fatalf("Apply must be disabled while connection test is in flight: ok=%v btn=%+v", ok, btn)
	}

	// 2. Test fails as non-AMDL: Apply stays disabled even after editing away and reverting with different trailing slash/case.
	finishTest([]mode.Check{{OK: false, Text: locales.ConnNotAMDLServer()}})
	tt.Frame()
	a.set.remoteURLSig.Set("http://other:1234")
	a.set.draft.RemoteURL = "http://other:1234"
	a.Sync()
	tt.Frame()
	a.set.remoteURLSig.Set("http://BAD-HOST:9999")
	a.set.draft.RemoteURL = "http://BAD-HOST:9999"
	a.Sync()
	tt.Frame()
	if btn, ok := tt.AccessByRole(ui.RoleButton, locales.ActionApply()); !ok || !btn.Disabled {
		t.Fatalf("Apply must stay disabled when reverting to previously failed URL: ok=%v btn=%+v", ok, btn)
	}
	if len(applied) != 0 {
		t.Fatalf("unexpected ApplySettings calls: %+v", applied)
	}

	// 3. Valid AMDL server that is simply signed out (Advisory: true) MUST allow Apply!
	a.set.remoteURLSig.Set("http://valid-amdl:18570")
	a.set.draft.RemoteURL = "http://valid-amdl:18570"
	a.runTest("http://valid-amdl:18570", time.Now())
	finishTest([]mode.Check{
		{OK: true, Text: locales.ConnReachedServer()},
		{OK: true, Text: locales.ConnIsAMDLServer()},
		{OK: false, Advisory: true, Text: locales.ConnNoAccountWrapper()},
	})
	tt.Frame()
	btn, ok := tt.AccessByRole(ui.RoleButton, locales.ActionApply())
	if !ok || btn.Disabled {
		t.Fatalf("Apply must remain enabled for verified AMDL server that is only signed out: ok=%v btn=%+v", ok, btn)
	}
	tt.ClickAt(btn.Bounds.Center())
	tt.Frame()
	if len(applied) != 1 || applied[0].RemoteURL != "http://valid-amdl:18570" {
		t.Fatalf("Apply did not persist verified signed-out AMDL server: %+v", applied)
	}
}

type customConnActions struct {
	*fakeActions
	onApply func(mode.Settings)
	onTest  func(string, func([]mode.Check))
}

func (c customConnActions) ApplySettings(s mode.Settings) {
	if c.onApply != nil {
		c.onApply(s)
	}
}

func (c customConnActions) TestServer(addr string, done func([]mode.Check)) {
	if c.onTest != nil {
		c.onTest(addr, done)
	}
}

func TestSignedOutSearchAndSubmitShowSignInCTAUsingErrKindAccount(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// 1. Search 503 engine-not-ready must map to SearchSignInRequired + Log in button -> account settings.
	if got := searchFailureTitle(store.ErrKindAccount); got != locales.SearchSignInRequired() {
		t.Fatalf("searchFailureTitle(ErrKindAccount) = %q, want %q", got, locales.SearchSignInRequired())
	}

	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/search": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusServiceUnavailable, map[string]any{
				"error": map[string]string{"code": "unavailable", "message": "the Apple Music engine is not ready"},
			})
		},
		"POST /api/v1/downloads": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusServiceUnavailable, map[string]any{
				"error": map[string]string{"code": "unavailable", "message": "the Apple Music engine is not ready"},
			})
		},
	})
	run(func() bool { return a.Store.Loaded })
	a.Screen = ScreenHome
	tt := stillTester(a.View, 1280, 840)
	defer tt.Close()

	a.Store.SetOmniText("yorushika")
	run(func() bool { return a.Store.Search.Status == store.SearchFailed })
	a.Sync()
	tt.Frame()
	if !tt.HasText(locales.SearchSignInRequired()) {
		t.Fatalf("signed-out search missing SearchSignInRequired title; texts=%v", tt.Texts())
	}
	if tt.HasText(locales.SearchAppleNoAnswer()) {
		t.Fatalf("signed-out search still misattributed to Apple Music; texts=%v", tt.Texts())
	}
	if err := tt.Click(locales.ActionLogIn()); err != nil {
		t.Fatalf("signed-out search missing Log in button: %v (texts=%v)", err, tt.Texts())
	}
	run(func() bool { return a.Screen == ScreenSettings })
	tt.Frame()
	if a.Screen != ScreenSettings || a.set.page != "account" {
		t.Fatalf("Log in CTA routed to screen=%v page=%q, want Settings/account", a.Screen, a.set.page)
	}

	// 2. Submit failure with engine-not-ready sets structured ErrKindAccount on Notice and renders toast Log in CTA.
	a.Go(ScreenHome)
	a.Store.SubmitHit(client.SearchHit{Type: "song", ID: "s1", Name: "Song", URL: "https://music.apple.com/jp/song/s/1"}, nil)
	run(func() bool { return a.Store.Notice.ErrKind == store.ErrKindAccount })
	a.Sync()
	tt.Frame()
	if err := tt.Click(locales.ActionLogIn()); err != nil {
		t.Fatalf("signed-out submit toast missing Log in CTA: %v (texts=%v)", err, tt.Texts())
	}
	run(func() bool { return a.Screen == ScreenSettings })
	tt.Frame()
	if a.Screen != ScreenSettings || a.set.page != "account" {
		t.Fatalf("toast Log in CTA routed to screen=%v page=%q, want Settings/account", a.Screen, a.set.page)
	}
}

func TestAppleLibraryUnpaginatedPartialAlbumHitMarkConservativeThenUpgrades(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(mode.DefaultSettings())
	it := domain.AppleLibraryItem{
		Kind: "albums", ID: "l.1", CatalogID: "alb-999",
		URL: "https://music.apple.com/jp/album/x/alb-999", Name: "Library Subset",
		TrackCount: 1, // User only added 1 track of a 20-track album to Apple Library.
		Resource: &domain.ResourceMark{
			Kind: domain.ResourceAlbum, ID: "alb-999",
			State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1, WantedAll: false,
		},
	}
	h, ok := a.appleHit("albums", it)
	if !ok {
		t.Fatal("appleHit returned false")
	}
	if mark, _ := a.Store.HitMark(h); mark != store.MarkPartial {
		t.Fatalf("unpaginated Apple Library 1-track partial album mark = %v, want MarkPartial", mark)
	}
	// Once authoritative ReleaseTrackCount=1 arrives for a real single, it upgrades cleanly to MarkDone.
	a.Store.ApplyMessage(domain.DownloadFeedMessage{
		Type: "resource_updated", ResourceKind: domain.ResourceAlbum, ResourceID: "alb-999",
		Resource: client.AlbumRecord{
			ID: "alb-999", Name: "Library Subset", WantedAll: false, ReleaseTrackCount: 1,
			Rollup: domain.Rollup{State: domain.RecordComplete, TracksDone: 1, TracksWanted: 1},
		},
	})
	h2, _ := a.appleHit("albums", it)
	if mark, _ := a.Store.HitMark(h2); mark != store.MarkDone {
		t.Fatalf("1-track single after authoritative ReleaseTrackCount=1 = %v, want MarkDone", mark)
	}
}

// Keep unused context import guard clean if fetch stubs expand later.
var _ context.Context

func TestDeletedHookRecreatePreSaveDetectsExternalSameNameCollision(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var puts atomic.Int32
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/hooks": func(w http.ResponseWriter, r *http.Request) {
			// Another client recreated "alerts" on the server before SSE arrived.
			testkit.Reply(w, http.StatusOK, client.Hooks{
				Enabled: true,
				Entries: []client.HookEntry{{
					Name: "alerts", Type: "webhook", Preset: "ntfy", Enabled: true, Events: []string{"job_finished"},
				}},
			})
		},
		"PUT /api/v1/hooks/{name}": func(w http.ResponseWriter, r *http.Request) {
			puts.Add(1)
			testkit.Reply(w, http.StatusOK, client.HookEntry{Name: r.PathValue("name"), Type: "webhook", Enabled: true})
		},
	})
	run(func() bool { return a.Store.Loaded })
	a.Store.Server.HookPresets = []client.HookPreset{{
		ID: "ntfy", Name: "ntfy", Kind: "notify",
		Fields: []client.HookField{{Key: "url", Label: "Topic URL"}},
	}}
	orig := client.HookEntry{
		Name: "alerts", Type: "webhook", Preset: "ntfy", Enabled: true,
		Events: []string{"job_finished", "job_failed"}, JobTypes: []string{"album"},
	}
	a.Store.Server.Hooks = &client.Hooks{Enabled: true, Entries: []client.HookEntry{orig}}

	tt := stillTester(a.View, 1280, 840)
	defer tt.Close()
	tt.Frame()

	a.openHookSheet(&orig, "")
	tt.Frame()
	a.Store.Server.Hooks = &client.Hooks{Enabled: true}
	bumpSignal(a.sig.revHooks)
	a.Sync()
	tt.Frame()

	if err := tt.Click(locales.ActionRecreate()); err != nil {
		t.Fatalf("click Recreate: %v", err)
	}
	tt.Frame()

	d := a.hookAsk
	d.fieldSigs["url"].Set("https://example.org/new-target")
	a.saveHook(d)
	run(func() bool { return !d.busy })
	tt.Frame()

	if puts.Load() != 0 {
		t.Fatalf("Recreate sent %d PUT(s) despite same-name webhook already recreated externally", puts.Load())
	}
	if d.conflictKind != "changed" || d.editing != "alerts" {
		t.Fatalf("expected conflict banner for external same-name collision: conflict=%q editing=%q err=%q", d.conflictKind, d.editing, d.err)
	}
}

func TestDeletedCustomHookRecreateChoosingPresetPreservesNameEventsAndSkipEmpty(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(mode.DefaultSettings())
	a.Store.Server.HookPresets = []client.HookPreset{{
		ID: "ntfy", Name: "ntfy", Kind: "notify",
		Events: []string{"job_finished"},
		Fields: []client.HookField{{Key: "url", Label: "Topic URL"}},
	}}
	a.Store.Server.Hooks = &client.Hooks{Enabled: true}

	a.openHookSheet(&client.HookEntry{
		Name: "alerts", Type: "webhook", Events: []string{"job_failed"}, JobTypes: []string{"album"}, SkipEmpty: true,
	}, "")
	d := a.hookAsk
	a.recreateDeletedHook(d)
	a.choosePreset(d, "ntfy")

	if d.name != "alerts" || !d.events["job_failed"] || d.events["job_finished"] || !d.skipEmpty || !d.types["album"] {
		t.Fatalf("choosePreset during Recreate clobbered settings: name=%q events=%v skipEmpty=%v types=%v", d.name, d.events, d.skipEmpty, d.types)
	}
	if _, ok := d.fieldSigs["url"]; !ok {
		t.Fatal("choosePreset during Recreate did not initialize service fields")
	}
}

func TestWallpaperCacheAbandonedInFlightFailureDoesNotBlockRetry(t *testing.T) {
	t.Parallel()
	wc := wallpaperui.NewCache()
	done := make(chan struct{})
	release := make(chan struct{})
	key := "https://example.org/image.png"

	wc.GetEntry(key, func(context.Context, string) ([]byte, error) {
		<-release
		return nil, context.DeadlineExceeded
	}, key, false, func() { close(done) })

	// User switches away while request is in flight -> clearError bumps errGen.
	wc.ClearError(key)
	close(release)
	<-done

	// Returning to the URL must not see a stale cached failure and must retry.
	retried := make(chan struct{})
	_, msg := wc.GetEntry(key, func(context.Context, string) ([]byte, error) {
		close(retried)
		return nil, nil
	}, key, false, nil)
	if msg != "" {
		t.Fatalf("returning to abandoned failed URL was blocked without retry: %q", msg)
	}
	select {
	case <-retried:
	case <-time.After(3 * time.Second):
		t.Fatal("retry fetch was not started after abandoned failure")
	}
}

func TestThemeEditorCloseAndReopenClearsStaleInvalidURLError(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	prefs := mode.DefaultSettings()
	prefs.Mode = mode.Standalone
	a, _ := newTestApp(prefs)
	a.Screen = ScreenSettings
	a.Store.Conn.Phase = client.Live
	a.Store.Server.Read = time.Now()
	a.Store.Server.Health = &client.Health{Status: "ok"}
	tt := stillTester(a.View, 1280, 1050)
	defer tt.Close()
	a.GoSettings("appearance")
	tt.Frame()

	th := BuiltinThemeByID("default").Clone()
	th.Background = &themes.Background{Mode: "image"}
	a.openThemeEditor(&th, true, a.uiCtx())
	a.Sync()
	tt.Frame()

	if err := tt.Click(locales.SettingsThemeImageURLPlaceholder()); err != nil {
		t.Fatalf("click URL field: %v", err)
	}
	tt.Type("invalid")
	tt.Frame()
	if !tt.HasText(locales.SettingsThemeInvalidURL()) {
		t.Fatalf("expected invalid URL error; texts=%v", tt.Texts())
	}

	a.closeThemeEditor()
	a.Sync()
	tt.Frame()

	th2 := BuiltinThemeByID("default").Clone()
	th2.Background = &themes.Background{Mode: "image", ImageURL: "http://127.0.0.1:1/valid.png"}
	a.openThemeEditor(&th2, true, a.uiCtx())
	a.Sync()
	tt.Frame()
	if tt.HasText(locales.SettingsThemeInvalidURL()) {
		t.Fatalf("stale invalid URL error leaked into newly opened theme editor: bgURLErr=%q url=%q", a.themeEd.bgURLErr, a.themeEd.bgURLSig.Peek())
	}
}

func TestConnectionInFlightEquivalentTrailingSlashKeepsTestAndBlocksApply(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	prefs := mode.DefaultSettings()
	prefs.Mode = mode.Remote
	prefs.RemoteURL = "http://127.0.0.1:18570"
	a, act := newTestApp(prefs)
	var applied []mode.Settings
	var finishTest func([]mode.Check)
	a.Act = customConnActions{
		fakeActions: act,
		onApply:     func(s mode.Settings) { applied = append(applied, s) },
		onTest:      func(_ string, done func([]mode.Check)) { finishTest = done },
	}
	a.Store.Conn.Phase = client.Live
	a.Store.Server.Read = time.Now()
	a.Store.Server.Health = &client.Health{Status: "ok"}

	tt := stillTester(a.View, 1280, 900)
	defer tt.Close()
	a.GoSettings("connection")
	tt.Frame()

	a.set.remoteURLSig.Set("http://bad-host:9999")
	a.set.draft.RemoteURL = "http://bad-host:9999"
	a.runTest("http://bad-host:9999", time.Now())
	tt.Frame()

	// Append equivalent trailing slash while test is in flight.
	field, found := tt.AccessByRole(ui.RoleTextField, locales.SettingsServerAddress())
	if !found {
		t.Fatal("missing server address input")
	}
	tt.ClickAt(field.Bounds.Center())
	tt.Key(0, ui.KeyEnd)
	tt.Type("/")
	tt.Frame()

	// Must remain testing (Apply still disabled).
	if !a.set.testing {
		t.Fatal("appending equivalent trailing slash cancelled in-flight connection test")
	}
	if btn, ok := tt.AccessByRole(ui.RoleButton, locales.ActionApply()); !ok || !btn.Disabled {
		t.Fatalf("Apply enabled mid-test after trailing slash: ok=%v btn=%+v", ok, btn)
	}

	// Failure arrives: Apply must remain disabled and blocked.
	finishTest([]mode.Check{{OK: false, Text: locales.ConnNotAMDLServer()}})
	tt.Frame()
	if btn, ok := tt.AccessByRole(ui.RoleButton, locales.ActionApply()); !ok || !btn.Disabled {
		t.Fatalf("Apply enabled after failed test with trailing slash: ok=%v btn=%+v", ok, btn)
	}
	if len(applied) != 0 {
		t.Fatalf("unexpected ApplySettings calls: %+v", applied)
	}
}

func TestHookCreateTOCTOU409EntersConflictBannerAndExplicitOverwriteSucceeds(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var (
		getCalls       atomic.Int32
		putCalls       atomic.Int32
		seenIfNone     atomic.Int32
		seenOverwrite  atomic.Int32
		createdByOther atomic.Bool
	)
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/hooks": func(w http.ResponseWriter, r *http.Request) {
			getCalls.Add(1)
			if createdByOther.Load() {
				testkit.Reply(w, http.StatusOK, client.Hooks{
					Enabled: true,
					Entries: []client.HookEntry{{
						Name: "alerts", Type: "webhook", Preset: "ntfy", Enabled: true,
						Origin: "https://b.example", Events: []string{"job_finished"},
					}},
				})
				return
			}
			testkit.Reply(w, http.StatusOK, client.Hooks{Enabled: true})
		},
		"PUT /api/v1/hooks/{name}": func(w http.ResponseWriter, r *http.Request) {
			putCalls.Add(1)
			if r.Header.Get("If-None-Match") == "*" {
				seenIfNone.Add(1)
				// Simulate Client B winning the race between A's pre-save GET and PUT.
				createdByOther.Store(true)
				testkit.Reply(w, http.StatusConflict, map[string]any{
					"error": map[string]string{"code": "hook_exists", "message": "alerts already exists"},
				})
				return
			}
			seenOverwrite.Add(1)
			testkit.Reply(w, http.StatusOK, client.HookEntry{
				Name: r.PathValue("name"), Type: "webhook", Preset: "ntfy", Enabled: true,
				Origin: "https://a.example", Events: []string{"job_finished"},
			})
		},
	})
	run(func() bool { return a.Store.Loaded })
	a.Store.Server.HookPresets = []client.HookPreset{{
		ID: "ntfy", Name: "ntfy", Kind: "notify", Events: []string{"job_finished"},
		Fields: []client.HookField{{Key: "url", Label: "Topic URL"}},
	}}
	a.Store.Server.Hooks = &client.Hooks{Enabled: true}

	tt := stillTester(a.View, 1280, 840)
	defer tt.Close()
	tt.Frame()

	a.openHookSheet(nil, "ntfy")
	tt.Frame()
	a.hookAsk.name = "alerts"
	a.hookAsk.nameSig.Set("alerts")
	a.hookAsk.fieldSigs["url"].Set("https://a.example/topic")
	a.saveHook(a.hookAsk)
	run(func() bool { return !a.hookAsk.busy })
	tt.Frame()

	if seenIfNone.Load() != 1 {
		t.Fatalf("create PUT did not send If-None-Match: * (seen=%d)", seenIfNone.Load())
	}
	if a.hookAsk == nil || !a.hookAsk.open || a.hookAsk.conflictKind != "changed" || a.hookAsk.editing != "alerts" {
		t.Fatalf("409 hook_exists did not enter conflict banner: %+v", a.hookAsk)
	}
	if !tt.HasText(locales.ActionOverwrite()) || !tt.HasText(locales.ActionReload()) {
		t.Fatalf("conflict banner missing Overwrite/Reload actions; texts=%v", tt.Texts())
	}

	// Explicit Overwrite sends PUT without If-None-Match: * and closes cleanly.
	if err := tt.Click(locales.ActionOverwrite()); err != nil {
		t.Fatalf("click Overwrite: %v", err)
	}
	run(func() bool { return seenOverwrite.Load() == 1 && !a.hookAsk.open })
	if putCalls.Load() != 2 || seenIfNone.Load() != 1 || seenOverwrite.Load() != 1 {
		t.Fatalf("unexpected PUT sequence: total=%d ifNone=%d overwrite=%d", putCalls.Load(), seenIfNone.Load(), seenOverwrite.Load())
	}
}

func TestHookConflictDetectsHasSecretAndAllHookEntryFields(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	orig := client.HookEntry{
		Name: "alerts", Type: "webhook", Preset: "ntfy", Enabled: true,
		Origin: "https://ntfy.sh", Method: "POST", Events: []string{"job_finished"},
		HasSecret: false, TimeoutSeconds: 30, MaxAttempts: 1, HeaderNames: []string{"X-Title"},
	}
	withSecret := orig
	withSecret.HasSecret = true

	if hookEntrySnapshot(orig) == hookEntrySnapshot(withSecret) {
		t.Fatal("hookEntrySnapshot failed to distinguish HasSecret change")
	}
	withHeader := orig
	withHeader.HeaderNames = []string{"Authorization", "X-Title"}
	if hookEntrySnapshot(orig) == hookEntrySnapshot(withHeader) {
		t.Fatal("hookEntrySnapshot failed to distinguish HeaderNames change")
	}
	withTimeout := orig
	withTimeout.TimeoutSeconds = 60
	if hookEntrySnapshot(orig) == hookEntrySnapshot(withTimeout) {
		t.Fatal("hookEntrySnapshot failed to distinguish TimeoutSeconds change")
	}

	var puts atomic.Int32
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/hooks": func(w http.ResponseWriter, r *http.Request) {
			testkit.Reply(w, http.StatusOK, client.Hooks{Enabled: true, Entries: []client.HookEntry{withSecret}})
		},
		"PUT /api/v1/hooks/{name}": func(w http.ResponseWriter, r *http.Request) {
			puts.Add(1)
			testkit.Reply(w, http.StatusOK, orig)
		},
	})
	run(func() bool { return a.Store.Loaded })
	a.Store.Server.HookPresets = []client.HookPreset{{
		ID: "ntfy", Name: "ntfy", Kind: "notify", Events: []string{"job_finished"},
		Fields: []client.HookField{{Key: "url", Label: "Topic URL"}},
	}}
	a.Store.Server.Hooks = &client.Hooks{Enabled: true, Entries: []client.HookEntry{orig}}

	tt := stillTester(a.View, 1280, 840)
	defer tt.Close()
	tt.Frame()

	// Client A opens existing ntfy and enters Replace while Client B adds a signing secret.
	a.openHookSheet(&orig, "")
	a.hookAsk.replace = true
	a.choosePreset(a.hookAsk, "ntfy")
	a.hookAsk.fieldSigs["url"].Set("https://ntfy.sh/new")
	tt.Frame()

	a.saveHook(a.hookAsk)
	run(func() bool { return !a.hookAsk.busy })
	if puts.Load() != 0 || a.hookAsk.conflictKind != "changed" {
		t.Fatalf("saving Replace after external HasSecret change was not blocked: puts=%d conflict=%q", puts.Load(), a.hookAsk.conflictKind)
	}
}

func TestHookConflictReloadResetsServicePresetAndLibraryDebounce(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(mode.DefaultSettings())
	a.Store.Conn.Phase = client.Live
	a.Store.Server.Read = time.Now()
	a.Store.Server.Health = &client.Health{Status: "ok"}
	a.Store.Server.HookPresets = []client.HookPreset{
		{ID: "ntfy", Name: "ntfy", Kind: "notify", Events: []string{"job_finished"}, Fields: []client.HookField{{Key: "url", Label: "URL"}}},
		{ID: "plex", Name: "Plex", Kind: "library", Events: []string{"job_finished"}, DebounceSeconds: 15, Fields: []client.HookField{{Key: "url", Label: "Server"}}},
	}
	origNtfy := client.HookEntry{
		Name: "alerts", Type: "webhook", Preset: "ntfy", Enabled: true,
		Origin: "https://ntfy.sh", Events: []string{"job_finished"},
	}
	remotePlex := client.HookEntry{
		Name: "alerts", Type: "webhook", Preset: "plex", Enabled: true,
		Origin: "http://plex.local:32400", Events: []string{"job_finished"}, DebounceSeconds: 15,
	}
	remoteCustom := client.HookEntry{
		Name: "alerts", Type: "webhook", Preset: "", Enabled: true,
		Origin: "https://custom.example", Events: []string{"job_failed"},
	}
	a.Store.Server.Hooks = &client.Hooks{Enabled: true, Entries: []client.HookEntry{origNtfy}}

	tt := stillTester(a.View, 1280, 900)
	defer tt.Close()
	tt.Frame()

	// 1. ntfy Recreate -> external client creates Plex with same name -> click Reload.
	a.openHookSheet(&origNtfy, "")
	a.recreateDeletedHook(a.hookAsk)
	d := a.hookAsk
	d.editing = "alerts"
	d.kind = remotePlex.Preset
	d.baseSnap = "__created_collision__"
	d.seenRemoteSnap = hookEntrySnapshot(remotePlex)
	d.conflictKind = "changed"
	d.replace = true
	a.Store.Server.Hooks = &client.Hooks{Enabled: true, Entries: []client.HookEntry{remotePlex}}
	bumpSignal(a.sig.revHooks)
	a.Sync()
	tt.Frame()

	if err := tt.Click(locales.ActionReload()); err != nil {
		t.Fatalf("click Reload (ntfy->plex): %v", err)
	}
	tt.Frame()
	if d.preset != "plex" || d.kind != "plex" || d.replace || !a.hookSheetIsLibrary(d) || d.debounce != "15" {
		t.Fatalf("Reload ntfy->plex failed: preset=%q kind=%q replace=%v isLib=%v debounce=%q", d.preset, d.kind, d.replace, a.hookSheetIsLibrary(d), d.debounce)
	}
	if !tt.HasText(locales.HookDebounceSeconds()) {
		t.Fatalf("Reload ntfy->plex did not show Plex debounce control; texts=%v", tt.Texts())
	}

	// 2. plex -> ntfy Reload hides library debounce and resets preset/kind.
	a.Store.Server.Hooks = &client.Hooks{Enabled: true, Entries: []client.HookEntry{origNtfy}}
	bumpSignal(a.sig.revHooks)
	a.Sync()
	tt.Frame()
	if err := tt.Click(locales.ActionReload()); err != nil {
		t.Fatalf("click Reload (plex->ntfy): %v", err)
	}
	tt.Frame()
	if d.preset != "ntfy" || d.kind != "ntfy" || a.hookSheetIsLibrary(d) || tt.HasText(locales.HookDebounceSeconds()) {
		t.Fatalf("Reload plex->ntfy failed: preset=%q kind=%q isLib=%v", d.preset, d.kind, a.hookSheetIsLibrary(d))
	}

	// 3. ntfy -> custom (empty Preset) Reload sets preset="custom" and kind="".
	a.Store.Server.Hooks = &client.Hooks{Enabled: true, Entries: []client.HookEntry{remoteCustom}}
	bumpSignal(a.sig.revHooks)
	a.Sync()
	tt.Frame()
	if err := tt.Click(locales.ActionReload()); err != nil {
		t.Fatalf("click Reload (ntfy->custom): %v", err)
	}
	tt.Frame()
	if d.preset != "custom" || d.kind != "" || a.hookSheetIsLibrary(d) {
		t.Fatalf("Reload ntfy->custom failed: preset=%q kind=%q isLib=%v", d.preset, d.kind, a.hookSheetIsLibrary(d))
	}
}

func TestConnectionEditAwayAndBackKeepsInFlightTestAndBlocksApply(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	prefs := mode.DefaultSettings()
	prefs.Mode = mode.Remote
	prefs.RemoteURL = "http://127.0.0.1:18570"
	a, act := newTestApp(prefs)
	var applied []mode.Settings
	var finishTest func([]mode.Check)
	a.Act = customConnActions{
		fakeActions: act,
		onApply:     func(s mode.Settings) { applied = append(applied, s) },
		onTest:      func(_ string, done func([]mode.Check)) { finishTest = done },
	}
	a.Store.Conn.Phase = client.Live
	a.Store.Server.Read = time.Now()
	a.Store.Server.Health = &client.Health{Status: "ok"}

	tt := stillTester(a.View, 1280, 900)
	defer tt.Close()
	a.GoSettings("connection")
	tt.Frame()

	a.set.remoteURLSig.Set("http://bad-host:9999")
	a.set.draft.RemoteURL = "http://bad-host:9999"
	a.runTest("http://bad-host:9999", time.Now())
	tt.Frame()

	// Edit to another URL ("1" appended) and backspace back while test is still in flight.
	field, found := tt.AccessByRole(ui.RoleTextField, locales.SettingsServerAddress())
	if !found {
		t.Fatal("missing server address input")
	}
	tt.ClickAt(field.Bounds.Center())
	tt.Key(0, ui.KeyEnd)
	tt.Type("1")
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()

	if btn, ok := tt.AccessByRole(ui.RoleButton, locales.ActionApply()); !ok || !btn.Disabled {
		t.Fatalf("Apply must stay disabled after editing away and back during in-flight test: ok=%v btn=%+v", ok, btn)
	}
	if len(applied) != 0 {
		t.Fatalf("ApplySettings unexpectedly fired while test was in flight: %+v", applied)
	}

	// In-flight test finishes with failure -> Apply stays disabled permanently for this URL.
	finishTest([]mode.Check{{OK: false, Text: locales.ConnNotAMDLServer()}})
	tt.Frame()
	if btn, ok := tt.AccessByRole(ui.RoleButton, locales.ActionApply()); !ok || !btn.Disabled {
		t.Fatalf("Apply enabled after late failure of original in-flight test: ok=%v btn=%+v", ok, btn)
	}
}

func TestHookReplaceTOCTOU409IfMatchPreservesRemoteSecretAndEntersConflict(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	const (
		revInitial    = "rev-initial-no-secret"
		revWithSecret = "rev-b-with-secret"
	)
	var (
		secretAdded   atomic.Bool
		seenIfMatch   atomic.Value
		putCalls      atomic.Int32
		storedSecret  atomic.Value
		preSaveGetHit atomic.Int32
	)
	storedSecret.Store("")

	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/hooks": func(w http.ResponseWriter, r *http.Request) {
			hasSecret := secretAdded.Load()
			rev := revInitial
			if hasSecret {
				rev = revWithSecret
			}
			// On Client A's pre-save GET, return the initial (no-secret) revision
			// and immediately simulate Client B adding a signing secret before A's PUT lands.
			if preSaveGetHit.Add(1) == 1 {
				secretAdded.Store(true)
				storedSecret.Store("b-signing-key")
			}
			testkit.Reply(w, http.StatusOK, client.Hooks{
				Enabled: true,
				Entries: []client.HookEntry{{
					Name: "alerts", Type: "webhook", Preset: "ntfy", Enabled: true,
					Origin: "https://ntfy.example", Events: []string{"job_finished"},
					HasSecret: hasSecret, Revision: rev,
				}},
			})
		},
		"PUT /api/v1/hooks/{name}": func(w http.ResponseWriter, r *http.Request) {
			putCalls.Add(1)
			ifMatch := strings.Trim(strings.TrimSpace(r.Header.Get("If-Match")), `"`)
			if ifMatch != "" {
				seenIfMatch.Store(ifMatch)
				if secretAdded.Load() && ifMatch != revWithSecret {
					testkit.Reply(w, http.StatusConflict, map[string]any{
						"error": map[string]string{"code": "hook_conflict", "message": "alerts was changed"},
					})
					return
				}
			}
			storedSecret.Store("")
			testkit.Reply(w, http.StatusOK, client.HookEntry{
				Name: r.PathValue("name"), Type: "webhook", Preset: "ntfy", Enabled: true,
				Origin: "https://ntfy.example", Events: []string{"job_finished"},
				Revision: "rev-after-overwrite",
			})
		},
	})
	run(func() bool { return a.Store.Loaded })
	a.Store.Server.HookPresets = []client.HookPreset{{
		ID: "ntfy", Name: "ntfy", Kind: "notify", Events: []string{"job_finished"},
		Fields: []client.HookField{{Key: "url", Label: "Topic URL"}},
	}}
	orig := client.HookEntry{
		Name: "alerts", Type: "webhook", Preset: "ntfy", Enabled: true,
		Origin: "https://ntfy.example", Events: []string{"job_finished"},
		HasSecret: false, Revision: revInitial,
	}
	a.Store.Server.Hooks = &client.Hooks{Enabled: true, Entries: []client.HookEntry{orig}}

	tt := stillTester(a.View, 1280, 840)
	defer tt.Close()
	tt.Frame()

	// Client A opens existing ntfy, clicks Replace, enters new topic URL, and saves.
	a.openHookSheet(&orig, "")
	a.hookAsk.replace = true
	a.choosePreset(a.hookAsk, "ntfy")
	a.hookAsk.fieldSigs["url"].Set("https://ntfy.example/a-replace")
	tt.Frame()

	a.saveHook(a.hookAsk)
	run(func() bool { return !a.hookAsk.busy })
	tt.Frame()

	if got, _ := seenIfMatch.Load().(string); got != revInitial {
		t.Fatalf("Replace PUT If-Match = %q, want %q", got, revInitial)
	}
	if putCalls.Load() != 1 {
		t.Fatalf("putCalls = %d, want 1", putCalls.Load())
	}
	if a.hookAsk == nil || !a.hookAsk.open || a.hookAsk.conflictKind != "changed" {
		t.Fatalf("409 hook_conflict did not enter conflict banner: %+v", a.hookAsk)
	}
	if got, _ := storedSecret.Load().(string); got != "b-signing-key" {
		t.Fatalf("Client B signing secret was cleared: got %q", got)
	}
	if a.hookAsk.fieldSigs["url"].Peek() != "https://ntfy.example/a-replace" {
		t.Fatalf("Client A draft URL was lost on conflict: %q", a.hookAsk.fieldSigs["url"].Peek())
	}
	if !tt.HasText(locales.ActionReload()) || !tt.HasText(locales.ActionOverwrite()) {
		t.Fatalf("conflict banner missing Reload/Overwrite buttons; texts=%v", tt.Texts())
	}
}

func TestHookConflictConsecutiveSamePresetReloadUpdatesRenderedOrigin(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(mode.DefaultSettings())
	a.Store.Conn.Phase = client.Live
	a.Store.Server.Read = time.Now()
	a.Store.Server.Health = &client.Health{Status: "ok"}
	a.Store.Server.HookPresets = []client.HookPreset{
		{ID: "ntfy", Name: "ntfy", Kind: "notify", Events: []string{"job_finished"}, Fields: []client.HookField{{Key: "url", Label: "URL"}}},
		{ID: "plex", Name: "Plex", Kind: "library", Events: []string{"job_finished"}, DebounceSeconds: 15, Fields: []client.HookField{{Key: "url", Label: "Server"}}},
	}
	origNtfy := client.HookEntry{
		Name: "alerts", Type: "webhook", Preset: "ntfy", Enabled: true,
		Origin: "https://ntfy.sh", Events: []string{"job_finished"}, Revision: "rev-1",
	}
	plexV1 := client.HookEntry{
		Name: "alerts", Type: "webhook", Preset: "plex", Enabled: true,
		Origin: "http://plex.local:32400", Events: []string{"job_finished"}, DebounceSeconds: 15, Revision: "rev-2",
	}
	plexV2 := client.HookEntry{
		Name: "alerts", Type: "webhook", Preset: "plex", Enabled: true,
		Origin: "http://new-server.local:32400", Events: []string{"job_finished"}, DebounceSeconds: 15, Revision: "rev-3",
	}
	a.Store.Server.Hooks = &client.Hooks{Enabled: true, Entries: []client.HookEntry{origNtfy}}

	tt := stillTester(a.View, 1280, 900)
	defer tt.Close()
	tt.Frame()

	// Open ntfy, then external change switches it to Plex (plex.local:32400).
	a.openHookSheet(&origNtfy, "")
	tt.Frame()
	a.Store.Server.Hooks = &client.Hooks{Enabled: true, Entries: []client.HookEntry{plexV1}}
	bumpSignal(a.sig.revHooks)
	a.Sync()
	tt.Frame()

	if err := tt.Click(locales.ActionReload()); err != nil {
		t.Fatalf("first Reload (ntfy->plex v1): %v", err)
	}
	tt.Frame()
	if !tt.HasText("Plex · plex.local:32400") {
		t.Fatalf("first Reload did not render plex.local:32400; texts=%v", tt.Texts())
	}
	if a.hookAsk.baseRev != "rev-2" {
		t.Fatalf("first Reload baseRev = %q, want rev-2", a.hookAsk.baseRev)
	}

	// Second external change keeps Preset="plex" and updates Origin to new-server.local:32400.
	a.Store.Server.Hooks = &client.Hooks{Enabled: true, Entries: []client.HookEntry{plexV2}}
	bumpSignal(a.sig.revHooks)
	a.Sync()
	tt.Frame()
	if a.hookAsk.conflictKind != "changed" {
		t.Fatalf("second same-preset external change did not surface conflict: %+v", a.hookAsk)
	}

	if err := tt.Click(locales.ActionReload()); err != nil {
		t.Fatalf("second Reload (plex v1->plex v2): %v", err)
	}
	tt.Frame()
	if !tt.HasText("Plex · new-server.local:32400") {
		t.Fatalf("second same-preset Reload did not rebuild hookForm with new-server.local:32400; texts=%v", tt.Texts())
	}
	if tt.HasText("Plex · plex.local:32400") {
		t.Fatalf("second same-preset Reload left stale plex.local:32400 rendered; texts=%v", tt.Texts())
	}
	if a.hookAsk.baseRev != "rev-3" {
		t.Fatalf("second Reload baseRev = %q, want rev-3", a.hookAsk.baseRev)
	}
}

type uiTestSQLiteHooksStore struct{ s *db.Store }

func (a uiTestSQLiteHooksStore) LoadHooksState(ctx context.Context) (bool, bool, []hooks.StoredWebhook, error) {
	enabled, set, rows, err := a.s.LoadHooksState(ctx)
	if err != nil {
		return false, false, nil, err
	}
	out := make([]hooks.StoredWebhook, len(rows))
	for i, r := range rows {
		out[i] = hooks.StoredWebhook{Name: r.Name, Position: r.Position, EntryJSON: r.EntryJSON}
	}
	return enabled, set, out, nil
}
func (a uiTestSQLiteHooksStore) SetHooksEnabled(ctx context.Context, enabled bool) error {
	return a.s.SetHooksEnabled(ctx, enabled)
}
func (a uiTestSQLiteHooksStore) UpsertWebhookHook(ctx context.Context, name string, entryJSON []byte) error {
	return a.s.UpsertWebhookHook(ctx, name, entryJSON)
}
func (a uiTestSQLiteHooksStore) DeleteWebhookHook(ctx context.Context, name string) (bool, error) {
	return a.s.DeleteWebhookHook(ctx, name)
}

func TestHookConflict409And404WithFollowUpGET503LocksExactConflictBanner(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	newSQLiteEditor := func(t *testing.T) (*db.Store, *hooks.Editor, *hooks.Dispatcher) {
		t.Helper()
		dbStore := dbtest.Open(t)
		cfg, _ := hooks.MergeConfig(true, nil, nil)
		disp := hooks.NewDispatcher(cfg, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
		ed := hooks.NewEditor(uiTestSQLiteHooksStore{s: dbStore}, nil, disp)
		return dbStore, ed, disp
	}

	makeHandlers := func(ed *hooks.Editor, disp *hooks.Dispatcher, failGet503 *atomic.Bool, onPreSaveGet func()) map[string]http.HandlerFunc {
		var getCalls atomic.Int32
		return map[string]http.HandlerFunc{
			"GET /api/v1/hooks": func(w http.ResponseWriter, r *http.Request) {
				if failGet503.Load() {
					testkit.Reply(w, http.StatusServiceUnavailable, map[string]any{
						"error": map[string]string{"code": "service_unavailable", "message": "backend temporarily unavailable"},
					})
					return
				}
				listing := disp.List()
				if getCalls.Add(1) == 1 && onPreSaveGet != nil {
					onPreSaveGet()
				}
				testkit.Reply(w, http.StatusOK, listing)
			},
			"PUT /api/v1/hooks/{name}": func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Preset string            `json:"preset"`
					Values map[string]string `json:"values"`
					Events []string          `json:"events"`
				}
				_ = json.NewDecoder(r.Body).Decode(&req)
				patch := hooks.WebhookPatch{
					CreateOnly: strings.TrimSpace(r.Header.Get("If-None-Match")) == "*",
				}
				if raw := strings.TrimSpace(r.Header.Get("If-Match")); raw != "" && raw != "*" {
					raw = strings.TrimPrefix(strings.TrimPrefix(raw, "W/"), "w/")
					patch.ExpectedRevision = strings.Trim(raw, `"`)
				}
				if len(req.Events) > 0 {
					ev := req.Events
					patch.Events = &ev
				}
				if req.Preset != "" {
					p := req.Preset
					patch.Preset = &p
					u := req.Values["url"]
					patch.URL = &u
				}
				name := strings.TrimPrefix(r.URL.Path, "/api/v1/hooks/")
				entry, err := ed.PutWebhook(name, patch)
				switch {
				case err == nil:
					testkit.Reply(w, http.StatusOK, entry)
				case errors.Is(err, hooks.ErrAlreadyExists):
					testkit.Reply(w, http.StatusConflict, map[string]any{
						"error": map[string]string{"code": "hook_exists", "message": "already exists"},
					})
				case errors.Is(err, hooks.ErrConflict):
					testkit.Reply(w, http.StatusConflict, map[string]any{
						"error": map[string]string{"code": "hook_conflict", "message": "modified externally"},
					})
				case errors.Is(err, hooks.ErrNotFound):
					testkit.Reply(w, http.StatusNotFound, map[string]any{
						"error": map[string]string{"code": "hook_not_found", "message": "not found"},
					})
				default:
					testkit.Reply(w, http.StatusUnprocessableEntity, map[string]any{
						"error": map[string]string{"code": "invalid_hook", "message": err.Error()},
					})
				}
			},
		}
	}

	toClientEntry := func(e hooks.ListedEntry) client.HookEntry {
		raw, _ := json.Marshal(e)
		var out client.HookEntry
		_ = json.Unmarshal(raw, &out)
		return out
	}

	t.Run("409_hook_conflict_then_503_locks_changed_banner_and_reload_recovers", func(t *testing.T) {
		dbStore, ed, disp := newSQLiteEditor(t)
		ev := []string{"job_finished"}
		u0 := "https://ntfy.example/initial"
		p0 := "ntfy"
		created, err := ed.PutWebhook("alerts", hooks.WebhookPatch{CreateOnly: true, Preset: &p0, URL: &u0, Events: &ev})
		if err != nil {
			t.Fatal(err)
		}

		var failGet503 atomic.Bool
		a, run := demoOver(t, makeHandlers(ed, disp, &failGet503, func() {
			// Between pre-save GET and PUT, Client B adds a signing secret in SQLite
			// and subsequent GET /api/v1/hooks returns 503.
			sec := "b-signing-key"
			if _, err := ed.PutWebhook("alerts", hooks.WebhookPatch{Secret: &sec}); err != nil {
				t.Errorf("Client B secret update: %v", err)
			}
			failGet503.Store(true)
		}))
		run(func() bool { return a.Store.Loaded })
		a.Store.Server.HookPresets = []client.HookPreset{{
			ID: "ntfy", Name: "ntfy", Kind: "notify", Events: []string{"job_finished"},
			Fields: []client.HookField{{Key: "url", Label: "Topic URL"}},
		}}
		orig := toClientEntry(created)
		a.Store.Server.Hooks = &client.Hooks{Enabled: true, Entries: []client.HookEntry{orig}}

		tt := stillTester(a.View, 1280, 840)
		defer tt.Close()
		tt.Frame()

		a.openHookSheet(&orig, "")
		a.hookAsk.replace = true
		a.choosePreset(a.hookAsk, "ntfy")
		a.hookAsk.fieldSigs["url"].Set("https://ntfy.example/a-replace")
		tt.Frame()

		a.saveHook(a.hookAsk)
		run(func() bool { return !a.hookAsk.busy })
		tt.Frame()
		// Extra Sync/Frame must NOT wipe the locked conflict banner with stale cache!
		a.Sync()
		tt.Frame()

		if a.hookAsk == nil || !a.hookAsk.open || a.hookAsk.conflictKind != "changed" || !a.hookAsk.conflictLocked {
			t.Fatalf("409+503 did not lock changed conflict banner: %+v", a.hookAsk)
		}
		if !tt.HasText(locales.ActionReload()) || !tt.HasText(locales.ActionOverwrite()) {
			t.Fatalf("409+503 missing Reload/Overwrite actions; texts=%v", tt.Texts())
		}
		// Verify SQLite still holds Client B's secret intact.
		_, _, rows, err := dbStore.LoadHooksState(context.Background())
		if err != nil || len(rows) != 1 || !strings.Contains(string(rows[0].EntryJSON), "b-signing-key") {
			t.Fatalf("Client B secret lost in SQLite: %+v (err=%v)", rows, err)
		}

		// Once backend GET recovers, clicking Reload fetches fresh SQLite entry and updates baseRev.
		failGet503.Store(false)
		if err := tt.Click(locales.ActionReload()); err != nil {
			t.Fatalf("click Reload after 503 recovery: %v", err)
		}
		run(func() bool { return !a.hookAsk.busy && a.hookAsk.conflictKind == "" })
		tt.Frame()
		if a.hookAsk.conflictLocked || a.hookAsk.baseRev == created.Revision || a.hookAsk.baseRev == "" {
			t.Fatalf("Reload after 503 recovery did not refresh revision: locked=%v baseRev=%q old=%q", a.hookAsk.conflictLocked, a.hookAsk.baseRev, created.Revision)
		}
	})

	t.Run("404_hook_not_found_then_503_locks_deleted_banner", func(t *testing.T) {
		dbStore, ed, disp := newSQLiteEditor(t)
		ev := []string{"job_finished"}
		u0 := "https://ntfy.example/initial"
		p0 := "ntfy"
		created, err := ed.PutWebhook("alerts", hooks.WebhookPatch{CreateOnly: true, Preset: &p0, URL: &u0, Events: &ev})
		if err != nil {
			t.Fatal(err)
		}

		var failGet503 atomic.Bool
		a, run := demoOver(t, makeHandlers(ed, disp, &failGet503, func() {
			// Between pre-save GET and PUT, Client B deletes "alerts" from SQLite
			// and subsequent GET /api/v1/hooks returns 503.
			if err := ed.Delete("alerts"); err != nil {
				t.Errorf("Client B delete: %v", err)
			}
			failGet503.Store(true)
		}))
		run(func() bool { return a.Store.Loaded })
		a.Store.Server.HookPresets = []client.HookPreset{{
			ID: "ntfy", Name: "ntfy", Kind: "notify", Events: []string{"job_finished"},
			Fields: []client.HookField{{Key: "url", Label: "Topic URL"}},
		}}
		orig := toClientEntry(created)
		a.Store.Server.Hooks = &client.Hooks{Enabled: true, Entries: []client.HookEntry{orig}}

		tt := stillTester(a.View, 1280, 840)
		defer tt.Close()
		tt.Frame()

		a.openHookSheet(&orig, "")
		a.hookAsk.events["job_failed"] = true
		tt.Frame()

		a.saveHook(a.hookAsk)
		run(func() bool { return !a.hookAsk.busy })
		tt.Frame()
		a.Sync()
		tt.Frame()

		if a.hookAsk == nil || !a.hookAsk.open || a.hookAsk.conflictKind != "deleted" || !a.hookAsk.conflictLocked {
			t.Fatalf("404+503 did not lock deleted conflict banner (must not clear or misreport as changed): %+v", a.hookAsk)
		}
		if !tt.HasText(locales.ActionRecreate()) || !tt.HasText(locales.EditorConflictDeleted()) {
			t.Fatalf("404+503 missing deleted conflict copy / Recreate button; texts=%v", tt.Texts())
		}
		if tt.HasText(locales.ActionOverwrite()) {
			t.Fatalf("404+503 unexpectedly rendered Overwrite instead of Recreate; texts=%v", tt.Texts())
		}
		_, _, rows, err := dbStore.LoadHooksState(context.Background())
		if err != nil || len(rows) != 0 {
			t.Fatalf("deleted hook was resurrected in SQLite: %+v (err=%v)", rows, err)
		}
	})

	t.Run("409_hook_exists_then_503_locks_create_collision_banner", func(t *testing.T) {
		dbStore, ed, disp := newSQLiteEditor(t)
		var failGet503 atomic.Bool
		a, run := demoOver(t, makeHandlers(ed, disp, &failGet503, func() {
			ev := []string{"job_finished"}
			uB := "https://ntfy.example/client-b"
			p0 := "ntfy"
			if _, err := ed.PutWebhook("alerts", hooks.WebhookPatch{CreateOnly: true, Preset: &p0, URL: &uB, Events: &ev}); err != nil {
				t.Errorf("Client B create: %v", err)
			}
			failGet503.Store(true)
		}))
		run(func() bool { return a.Store.Loaded })
		a.Store.Server.HookPresets = []client.HookPreset{{
			ID: "ntfy", Name: "ntfy", Kind: "notify", Events: []string{"job_finished"},
			Fields: []client.HookField{{Key: "url", Label: "Topic URL"}},
		}}
		a.Store.Server.Hooks = &client.Hooks{Enabled: true}

		tt := stillTester(a.View, 1280, 840)
		defer tt.Close()
		tt.Frame()

		a.openHookSheet(nil, "ntfy")
		a.hookAsk.name = "alerts"
		a.hookAsk.nameSig.Set("alerts")
		a.hookAsk.fieldSigs["url"].Set("https://ntfy.example/client-a")
		tt.Frame()

		a.saveHook(a.hookAsk)
		run(func() bool { return !a.hookAsk.busy })
		tt.Frame()
		a.Sync()
		tt.Frame()

		if a.hookAsk == nil || !a.hookAsk.open || a.hookAsk.editing != "alerts" || a.hookAsk.conflictKind != "changed" || !a.hookAsk.conflictLocked {
			t.Fatalf("409 hook_exists + 503 did not lock conflict banner: %+v", a.hookAsk)
		}
		if !tt.HasText(locales.ActionReload()) || !tt.HasText(locales.ActionOverwrite()) {
			t.Fatalf("409 hook_exists + 503 missing Reload/Overwrite buttons; texts=%v", tt.Texts())
		}
		_, _, rows, err := dbStore.LoadHooksState(context.Background())
		if err != nil || len(rows) != 1 || !strings.Contains(string(rows[0].EntryJSON), "client-b") {
			t.Fatalf("Client B row overwritten in SQLite: %+v (err=%v)", rows, err)
		}
	})
}

// cursorResetApp creates a real streaming httptest.Server-backed desktop App
// whose FollowFeed starts at cursor 10 and triggers a real CursorReset to
// cursor 1 as soon as triggerReset is closed.
func cursorResetApp(t *testing.T, triggerReset <-chan struct{}, extra map[string]http.HandlerFunc) (*App, func(func() bool)) {
	t.Helper()
	var dlCount, sseCount atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/downloads", func(w http.ResponseWriter, r *http.Request) {
		if dlCount.Add(1) == 1 {
			testkit.Reply(w, http.StatusOK, client.DownloadList{EventCursor: 10})
			return
		}
		testkit.Reply(w, http.StatusOK, client.DownloadList{EventCursor: 1})
	})
	mux.HandleFunc("GET /api/v1/downloads/events", func(w http.ResponseWriter, r *http.Request) {
		switch sseCount.Add(1) {
		case 1:
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			select {
			case <-triggerReset:
			case <-r.Context().Done():
			}
		case 2:
			testkit.Reply(w, http.StatusGone, map[string]any{
				"error": map[string]string{"code": "cursor_expired", "message": "cursor expired"},
			})
		default:
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			<-r.Context().Done()
		}
	})
	mux.HandleFunc("GET /api/v1/library/pending", func(w http.ResponseWriter, r *http.Request) {
		testkit.Reply(w, http.StatusOK, map[string]any{"items": []any{}})
	})
	mux.HandleFunc("GET /api/v1/library/summary", func(w http.ResponseWriter, r *http.Request) {
		testkit.Reply(w, http.StatusOK, client.LibrarySummary{})
	})
	mux.HandleFunc("GET /api/v1/library/albums", func(w http.ResponseWriter, r *http.Request) {
		testkit.Reply(w, http.StatusOK, client.AlbumRecords{})
	})
	mux.HandleFunc("GET /api/v1/library/playlists", func(w http.ResponseWriter, r *http.Request) {
		testkit.Reply(w, http.StatusOK, client.PlaylistRecords{})
	})
	mux.HandleFunc("GET /api/v1/library/music-videos", func(w http.ResponseWriter, r *http.Request) {
		testkit.Reply(w, http.StatusOK, client.MusicVideoRecords{})
	})
	mux.HandleFunc("GET /api/v1/themes", func(w http.ResponseWriter, r *http.Request) {
		testkit.Reply(w, http.StatusOK, map[string]any{"themes": []any{}})
	})
	mux.HandleFunc("GET /api/v1/apple-library/status", func(w http.ResponseWriter, r *http.Request) {
		testkit.Reply(w, http.StatusOK, client.AppleLibraryStatus{})
	})
	mux.HandleFunc("GET /api/v1/apple-library/{kind}", func(w http.ResponseWriter, r *http.Request) {
		testkit.Reply(w, http.StatusOK, client.AppleLibraryPage{})
	})
	for pattern, h := range extra {
		mux.HandleFunc(pattern, h)
	}
	return threadApp(t, remoteSettings(), testkit.Serve(t, mux), nil)
}

func TestCursorResetDuringStaleSearchClearsOldResultAndBlocksEnterOpen(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	triggerReset := make(chan struct{})
	newSearchEntered := make(chan struct{}, 1)
	releaseNewSearch := make(chan struct{})
	var closeReset, closeNew sync.Once
	t.Cleanup(func() {
		closeReset.Do(func() { close(triggerReset) })
		closeNew.Do(func() { close(releaseNewSearch) })
	})

	a, run := cursorResetApp(t, triggerReset, map[string]http.HandlerFunc{
		"GET /api/v1/search": func(w http.ResponseWriter, r *http.Request) {
			term := r.URL.Query().Get("term")
			if term == "new" {
				select {
				case newSearchEntered <- struct{}{}:
				default:
				}
				select {
				case <-releaseNewSearch:
				case <-r.Context().Done():
					return
				}
			}
			testkit.Reply(w, http.StatusOK, client.SearchResult{
				Term: term,
				Albums: &client.HitGroup{Items: []client.SearchHit{{
					Type: "album", ID: "123", Name: "Old Album 123", ArtistName: "Old Artist",
				}}},
			})
		},
	})
	run(func() bool { return a.Store.Loaded && a.Store.Conn.Phase == client.Live })
	oldEpoch := a.Store.DBEpoch()

	tt := stillTester(a.View, 1280, 900)
	defer tt.Close()
	tt.Frame()

	// 1. Search "old" and confirm results load.
	a.Store.SearchNow("old")
	run(func() bool { return a.Store.Search.Status == store.SearchReady && a.Store.Search.Result != nil })
	a.Sync()
	tt.Frame()

	// 2. Start searching "new" -> Status=SearchLoading, Stale=true, Result still holds "old".
	a.Store.SearchNow("new")
	testkit.Await(t, newSearchEntered)
	a.Sync()
	tt.Frame()

	// 3. Real FollowFeed CursorReset interrupts the in-flight "new" search.
	closeReset.Do(func() { close(triggerReset) })
	run(func() bool { return a.Store.DBEpoch() > oldEpoch })
	closeNew.Do(func() { close(releaseNewSearch) })
	a.Sync()
	tt.Frame()

	if a.Store.Search.Result != nil || a.Store.Search.Status != store.SearchIdle || a.Store.Search.Term != "" {
		t.Fatalf("CursorReset left stale old search Result: status=%v term=%q res=%+v",
			a.Store.Search.Status, a.Store.Search.Term, a.Store.Search.Result)
	}

	// 4. Pressing Enter repeatedly must NOT open old album "123"!
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.Screen != ScreenHome || a.Store.Search.Album.ID == "123" {
		t.Fatalf("Enter after interrupted search opened stale old album: screen=%v albumID=%q",
			a.Screen, a.Store.Search.Album.ID)
	}
}

func TestCursorResetDuringFirstArtistLoadShowsErrorAndRetryNotEmptyState(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	triggerReset := make(chan struct{})
	firstEntered := make(chan struct{}, 1)
	releaseFirst := make(chan struct{})
	var closeReset, closeFirst sync.Once
	var artistCalls atomic.Int32
	t.Cleanup(func() {
		closeReset.Do(func() { close(triggerReset) })
		closeFirst.Do(func() { close(releaseFirst) })
	})

	a, run := cursorResetApp(t, triggerReset, map[string]http.HandlerFunc{
		"GET /api/v1/artists/art-first/albums": func(w http.ResponseWriter, r *http.Request) {
			if artistCalls.Add(1) == 1 {
				select {
				case firstEntered <- struct{}{}:
				default:
				}
				select {
				case <-releaseFirst:
				case <-r.Context().Done():
					return
				}
			}
			testkit.Reply(w, http.StatusOK, client.ArtistAlbums{
				Artist:  client.SearchHit{Type: "artist", ID: "art-first", Name: "First Artist"},
				Include: domain.ArtistIncludeAll,
				Albums:  client.HitGroup{Items: []client.SearchHit{{Type: "album", ID: "alb-ok", Name: "Recovered Release"}}},
			})
		},
	})
	run(func() bool { return a.Store.Loaded && a.Store.Conn.Phase == client.Live })
	oldEpoch := a.Store.DBEpoch()

	tt := stillTester(a.View, 1280, 900)
	defer tt.Close()
	tt.Frame()

	// Start first-ever artist load (LoadedInclude == "", Status == SearchLoading).
	a.Store.OpenArtistHit(client.SearchHit{Type: "artist", ID: "art-first", Name: "First Artist"})
	testkit.Await(t, firstEntered)
	a.Sync()
	tt.Frame()

	// Real FollowFeed CursorReset interrupts first artist load.
	closeReset.Do(func() { close(triggerReset) })
	run(func() bool { return a.Store.DBEpoch() > oldEpoch })
	closeFirst.Do(func() { close(releaseFirst) })
	a.Sync()
	tt.Frame()

	ar := &a.Store.Search.Artist
	if ar.Status != store.SearchFailed || ar.Err == "" || ar.Include != domain.ArtistIncludeAll {
		t.Fatalf("first artist load after CursorReset = (status=%v err=%q include=%q), want (SearchFailed, non-empty, all)",
			ar.Status, ar.Err, ar.Include)
	}
	if !tt.HasText(locales.ActionTryAgain()) {
		t.Fatalf("interrupted artist load missing Try again button; texts=%v", tt.Texts())
	}
	if tt.HasText(locales.ArtistNoReleasesIn(locales.ArtistShelfAll())) {
		t.Fatalf("interrupted artist load falsely rendered empty shelf copy; texts=%v", tt.Texts())
	}

	// Clicking Try again reloads artist releases cleanly.
	if err := tt.Click(locales.ActionTryAgain()); err != nil {
		t.Fatalf("click Try again on artist error: %v", err)
	}
	run(func() bool {
		return a.Store.Search.Artist.Status == store.SearchReady && len(a.Store.Search.Artist.Albums.Items) == 1
	})
	a.Sync()
	tt.Frame()
	if !tt.HasText("Recovered Release") || artistCalls.Load() < 2 {
		t.Fatalf("artist Retry did not load releases: calls=%d texts=%v", artistCalls.Load(), tt.Texts())
	}
}

func TestCursorResetBulkDownloadPreventsDuplicateSubmitAndShowsRetryOnPreview(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("submit_in_flight_across_CursorReset_blocks_second_concurrent_POST", func(t *testing.T) {
		triggerReset := make(chan struct{})
		submitEntered := make(chan struct{}, 1)
		releaseSubmit := make(chan struct{})
		var closeReset, closeSubmit sync.Once
		var submitPosts atomic.Int32
		t.Cleanup(func() {
			closeReset.Do(func() { close(triggerReset) })
			closeSubmit.Do(func() { close(releaseSubmit) })
		})

		a, run := cursorResetApp(t, triggerReset, map[string]http.HandlerFunc{
			"POST /api/v1/apple-library/download": func(w http.ResponseWriter, r *http.Request) {
				var req client.AppleLibraryDownloadRequest
				_ = json.NewDecoder(r.Body).Decode(&req)
				if req.Preview {
					testkit.Reply(w, http.StatusOK, client.AppleLibraryDownloadResponse{
						Kind: req.Kind, Preview: true, Total: 3, Eligible: 3,
					})
					return
				}
				submitPosts.Add(1)
				select {
				case submitEntered <- struct{}{}:
				default:
				}
				<-releaseSubmit
				testkit.Reply(w, http.StatusAccepted, client.AppleLibraryDownloadResponse{
					Kind: req.Kind, Queued: 3,
				})
			},
		})
		run(func() bool { return a.Store.Loaded && a.Store.Conn.Phase == client.Live })
		oldEpoch := a.Store.DBEpoch()

		// Complete preview, then start ConfirmAppleBulkDownload (blocked in POST).
		a.Store.PreviewAppleBulkDownload("albums", "acct-1", "")
		run(func() bool { return a.Store.Library.Bulk.Preview != nil && !a.Store.Library.Bulk.Loading })
		a.Store.ConfirmAppleBulkDownload()
		testkit.Await(t, submitEntered)

		// Real FollowFeed CursorReset occurs mid-submit!
		closeReset.Do(func() { close(triggerReset) })
		run(func() bool { return a.Store.DBEpoch() > oldEpoch })

		// SubmitInFlight MUST stay true, blocking any second concurrent POST!
		if !a.Store.Library.Bulk.SubmitInFlight() {
			t.Fatal("CursorReset cleared Bulk.inFlight while POST was still in flight")
		}
		a.Store.ConfirmAppleBulkDownload()
		a.Store.PreviewAppleBulkDownload("albums", "acct-1", "")
		if submitPosts.Load() != 1 {
			t.Fatalf("duplicate bulk POST fired during in-flight submit across CursorReset: count=%d", submitPosts.Load())
		}

		// Release first POST -> cleanly clears inFlight/Submitting/Open without crashing or sticking.
		closeSubmit.Do(func() { close(releaseSubmit) })
		run(func() bool { return !a.Store.Library.Bulk.SubmitInFlight() && !a.Store.Library.Bulk.Open })
		if submitPosts.Load() != 1 {
			t.Fatalf("unexpected total submitPosts = %d, want 1", submitPosts.Load())
		}
	})

	t.Run("preview_in_flight_across_CursorReset_shows_error_and_Retry_button", func(t *testing.T) {
		triggerReset := make(chan struct{})
		previewEntered := make(chan struct{}, 1)
		releasePreview := make(chan struct{})
		var closeReset, closePreview sync.Once
		var previewCalls atomic.Int32
		t.Cleanup(func() {
			closeReset.Do(func() { close(triggerReset) })
			closePreview.Do(func() { close(releasePreview) })
		})

		a, run := cursorResetApp(t, triggerReset, map[string]http.HandlerFunc{
			"POST /api/v1/apple-library/download": func(w http.ResponseWriter, r *http.Request) {
				var req client.AppleLibraryDownloadRequest
				_ = json.NewDecoder(r.Body).Decode(&req)
				if previewCalls.Add(1) == 1 {
					select {
					case previewEntered <- struct{}{}:
					default:
					}
					select {
					case <-releasePreview:
					case <-r.Context().Done():
						return
					}
				}
				testkit.Reply(w, http.StatusOK, client.AppleLibraryDownloadResponse{
					Kind: req.Kind, Preview: true, Total: 3, Eligible: 3,
				})
			},
		})
		run(func() bool { return a.Store.Loaded && a.Store.Conn.Phase == client.Live })
		oldEpoch := a.Store.DBEpoch()

		tt := stillTester(a.View, 1280, 900)
		defer tt.Close()
		a.Go(ScreenLibrary)
		tt.Frame()

		// Start bulk preview (blocked in Loading=true).
		a.Store.PreviewAppleBulkDownload("albums", "acct-1", "")
		testkit.Await(t, previewEntered)
		a.Sync()
		tt.Frame()

		// Real FollowFeed CursorReset interrupts bulk preview.
		closeReset.Do(func() { close(triggerReset) })
		run(func() bool { return a.Store.DBEpoch() > oldEpoch })
		closePreview.Do(func() { close(releasePreview) })
		a.Sync()
		tt.Frame()

		b := &a.Store.Library.Bulk
		if !b.Open || b.Loading || b.Preview != nil || b.Err == "" {
			t.Fatalf("bulk preview after CursorReset stuck blank: %+v", *b)
		}
		if !tt.HasText(locales.ActionRetry()) {
			t.Fatalf("bulk preview dialog missing Retry button after CursorReset; texts=%v", tt.Texts())
		}

		// Clicking Retry loads a fresh preview cleanly.
		if err := tt.Click(locales.ActionRetry()); err != nil {
			t.Fatalf("click Retry on bulk preview: %v", err)
		}
		run(func() bool { return a.Store.Library.Bulk.Preview != nil && !a.Store.Library.Bulk.Loading })
		a.Sync()
		tt.Frame()
		if a.Store.Library.Bulk.Preview.Eligible != 3 || previewCalls.Load() < 2 {
			t.Fatalf("bulk preview Retry failed: preview=%+v calls=%d", a.Store.Library.Bulk.Preview, previewCalls.Load())
		}
	})

	t.Run("old_albums_submit_across_CursorReset_does_not_close_newly_opened_songs_preview", func(t *testing.T) {
		triggerReset := make(chan struct{})
		submitEntered := make(chan struct{}, 1)
		releaseSubmit := make(chan struct{})
		var closeReset, closeSubmit sync.Once
		t.Cleanup(func() {
			closeReset.Do(func() { close(triggerReset) })
			closeSubmit.Do(func() { close(releaseSubmit) })
		})

		a, run := cursorResetApp(t, triggerReset, map[string]http.HandlerFunc{
			"POST /api/v1/apple-library/download": func(w http.ResponseWriter, r *http.Request) {
				var req client.AppleLibraryDownloadRequest
				_ = json.NewDecoder(r.Body).Decode(&req)
				if req.Preview {
					eligible := 3
					if req.Kind == "songs" {
						eligible = 7
					}
					testkit.Reply(w, http.StatusOK, client.AppleLibraryDownloadResponse{
						Kind: req.Kind, Preview: true, Total: eligible, Eligible: eligible,
					})
					return
				}
				select {
				case submitEntered <- struct{}{}:
				default:
				}
				<-releaseSubmit
				testkit.Reply(w, http.StatusAccepted, client.AppleLibraryDownloadResponse{
					Kind: req.Kind, Queued: 3,
				})
			},
		})
		run(func() bool { return a.Store.Loaded && a.Store.Conn.Phase == client.Live })
		oldEpoch := a.Store.DBEpoch()

		// 1. Start albums bulk submit (blocked in POST).
		a.Store.PreviewAppleBulkDownload("albums", "acct-1", "")
		run(func() bool { return a.Store.Library.Bulk.Preview != nil && !a.Store.Library.Bulk.Loading })
		a.Store.ConfirmAppleBulkDownload()
		testkit.Await(t, submitEntered)

		// 2. CursorReset fires while albums POST is still in flight.
		closeReset.Do(func() { close(triggerReset) })
		run(func() bool { return a.Store.DBEpoch() > oldEpoch })

		// 3. User dismisses the old dialog and opens a brand-new songs preview on the new DB.
		a.Store.CloseAppleBulkDownload()
		a.Store.PreviewAppleBulkDownload("songs", "acct-1", "")
		run(func() bool {
			return a.Store.Library.Bulk.Open && a.Store.Library.Bulk.Kind == "songs" &&
				a.Store.Library.Bulk.Preview != nil && !a.Store.Library.Bulk.Loading
		})

		// 4. Old albums POST finally completes: must clear SubmitInFlight ONLY, NEVER close the new songs preview!
		closeSubmit.Do(func() { close(releaseSubmit) })
		run(func() bool { return !a.Store.Library.Bulk.SubmitInFlight() })

		b := &a.Store.Library.Bulk
		if !b.Open || b.Kind != "songs" || b.Preview == nil || b.Preview.Eligible != 7 {
			t.Fatalf("old albums POST across CursorReset clobbered newly opened songs preview: %+v", *b)
		}
	})

	t.Run("reopened_songs_preview_before_CursorReset_shows_error_and_Retry_while_old_submit_inFlight", func(t *testing.T) {
		triggerReset := make(chan struct{})
		submitEntered := make(chan struct{}, 1)
		releaseSubmit := make(chan struct{})
		var previewCalls atomic.Int32
		var closeReset, closeSubmit sync.Once
		t.Cleanup(func() {
			closeReset.Do(func() { close(triggerReset) })
			closeSubmit.Do(func() { close(releaseSubmit) })
		})

		a, run := cursorResetApp(t, triggerReset, map[string]http.HandlerFunc{
			"POST /api/v1/apple-library/download": func(w http.ResponseWriter, r *http.Request) {
				var req client.AppleLibraryDownloadRequest
				_ = json.NewDecoder(r.Body).Decode(&req)
				if req.Preview {
					previewCalls.Add(1)
					eligible := 3
					if req.Kind == "songs" {
						eligible = 7
					}
					testkit.Reply(w, http.StatusOK, client.AppleLibraryDownloadResponse{
						Kind: req.Kind, Preview: true, Total: eligible, Eligible: eligible,
					})
					return
				}
				select {
				case submitEntered <- struct{}{}:
				default:
				}
				<-releaseSubmit
				testkit.Reply(w, http.StatusAccepted, client.AppleLibraryDownloadResponse{
					Kind: req.Kind, Queued: 3,
				})
			},
		})
		run(func() bool { return a.Store.Loaded && a.Store.Conn.Phase == client.Live })
		oldEpoch := a.Store.DBEpoch()

		tt := stillTester(a.View, 1280, 900)
		defer tt.Close()
		a.Go(ScreenLibrary)
		tt.Frame()

		// 1. Start albums bulk submit (blocked in POST; inFlight=true).
		a.Store.PreviewAppleBulkDownload("albums", "acct-1", "")
		run(func() bool { return a.Store.Library.Bulk.Preview != nil && !a.Store.Library.Bulk.Loading })
		a.Store.ConfirmAppleBulkDownload()
		testkit.Await(t, submitEntered)

		// 2. User leaves and opens a songs preview BEFORE CursorReset (Open=true, Submitting=false, Preview!=nil, inFlight=true).
		a.Store.CloseAppleBulkDownload()
		a.Store.PreviewAppleBulkDownload("songs", "acct-1", "")
		run(func() bool {
			return a.Store.Library.Bulk.Open && a.Store.Library.Bulk.Kind == "songs" &&
				a.Store.Library.Bulk.Preview != nil && !a.Store.Library.Bulk.Loading
		})
		a.Sync()
		tt.Frame()

		// 3. Real FollowFeed CursorReset fires while both old albums POST is inFlight and songs preview is open.
		closeReset.Do(func() { close(triggerReset) })
		run(func() bool { return a.Store.DBEpoch() > oldEpoch })
		a.Sync()
		tt.Frame()

		b := &a.Store.Library.Bulk
		if !b.Open || b.Loading || b.Submitting || b.Preview != nil || b.Err == "" || !b.SubmitInFlight() {
			t.Fatalf("songs preview after CursorReset with background inFlight left blank/invalid state: %+v (inFlight=%v)", *b, b.SubmitInFlight())
		}
		if !tt.HasText(locales.ActionRetry()) {
			t.Fatalf("songs preview missing Retry button after CursorReset; texts=%v", tt.Texts())
		}

		// 4. Release old albums POST: must clear inFlight ONLY, preserving Open=true, Preview=nil, Err!="", and Retry button.
		closeSubmit.Do(func() { close(releaseSubmit) })
		run(func() bool { return !a.Store.Library.Bulk.SubmitInFlight() })
		a.Sync()
		tt.Frame()

		if !b.Open || b.Preview != nil || b.Err == "" || b.SubmitInFlight() {
			t.Fatalf("old albums POST corrupted reopened songs preview error state: %+v (inFlight=%v)", *b, b.SubmitInFlight())
		}
		if !tt.HasText(locales.ActionRetry()) {
			t.Fatalf("Retry button disappeared after old albums POST finished; texts=%v", tt.Texts())
		}

		// 5. Clicking Retry loads fresh songs preview cleanly against the new DB.
		beforeCalls := previewCalls.Load()
		if err := tt.Click(locales.ActionRetry()); err != nil {
			t.Fatalf("click Retry on reopened songs preview: %v", err)
		}
		run(func() bool { return a.Store.Library.Bulk.Preview != nil && !a.Store.Library.Bulk.Loading })
		if a.Store.Library.Bulk.Preview.Eligible != 7 || previewCalls.Load() <= beforeCalls {
			t.Fatalf("Retry did not reload songs preview: preview=%+v calls=%d (before=%d)", a.Store.Library.Bulk.Preview, previewCalls.Load(), beforeCalls)
		}
	})
}
