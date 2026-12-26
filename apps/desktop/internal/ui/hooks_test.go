package ui

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

// hooksApp is Settings at Hooks over the demo backend, which starts with a
// command hook and a Jellyfin webhook.
func hooksApp(t *testing.T) (*App, *ui.Tester, func(until func() bool)) {
	t.Helper()
	a, run := demoApp(t)
	a.GoSettings("hooks")
	tt := stillTester(a.View, 1280, 900)
	run(func() bool { return a.Store.Server.Hooks != nil && a.Store.Server.HookPresets != nil })
	// The pin brings Hooks to the top over a few frames.
	for range 4 {
		tt.Frame()
	}
	return a, tt, run
}

func hookNamed(a *App, name string) (client.HookEntry, bool) {
	h := a.Store.Server.Hooks
	if h == nil {
		return client.HookEntry{}, false
	}
	i := slices.IndexFunc(h.Entries, func(e client.HookEntry) bool { return e.Name == name })
	if i < 0 {
		return client.HookEntry{}, false
	}
	return h.Entries[i], true
}

func TestACommandHookIsOnlyShown(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt, _ := hooksApp(t)
	if !tt.HasText("tag-and-move") {
		t.Fatalf("no command hook in %q", tt.Texts())
	}
	if _, ok := tt.Find("Edited in hooks.yaml"); !ok {
		t.Errorf("the command hook does not say where it is edited")
	}
	for _, control := range []string{"More actions for tag-and-move", "Send a test of tag-and-move", "tag-and-move on"} {
		if _, ok := tt.Find(control); ok {
			t.Errorf("the command hook has %q", control)
		}
	}
	if _, ok := tt.Find("More actions for jellyfin"); !ok {
		t.Errorf("the webhook has no menu")
	}
}

func TestAPresetAddsAWebhook(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, run := hooksApp(t)
	for _, step := range []string{"Add hook", "ntfy"} {
		if err := tt.Click(step); err != nil {
			t.Fatalf("%s: %v in %q", step, err, tt.Texts())
		}
	}
	// A required field left empty is the backend's to say, beside the
	// buttons.
	if err := tt.Click("Add"); err != nil {
		t.Fatal(err)
	}
	run(func() bool { return a.HookAsk.Err != "" })
	tt.Frame()
	if !tt.HasText("Topic is needed") {
		t.Fatalf("an empty topic was sent: %q", tt.Texts())
	}
	topicField, ok := tt.AccessByRole(ui.RoleTextField, "Topic")
	if !ok {
		t.Fatalf("missing Topic text input in %q", tt.Texts())
	}
	tt.ClickAt(topicField.Bounds.Center())
	tt.Type("my-amdl")
	if err := tt.Click("Add"); err != nil {
		t.Fatal(err)
	}
	run(func() bool { _, ok := hookNamed(a, "ntfy"); return ok })
	tt.Frame()
	e, _ := hookNamed(a, "ntfy")
	if e.Origin != "https://ntfy.sh" || e.Preset != "ntfy" || !slices.Equal(e.Events, []string{"job_finished", "job_failed"}) || a.HookAsk != nil {
		t.Errorf("added %+v, sheet %v", e, a.HookAsk)
	}
	if !tt.HasText("ntfy.sh") {
		t.Errorf("the new hook's row does not show its host: %q", tt.Texts())
	}
}

func TestEditingAHookSendsOnlyWhatChanged(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, run := hooksApp(t)
	want, ok := hookNamed(a, "jellyfin")
	if !ok || !slices.Equal(want.Events, []string{"job_finished"}) || !slices.Equal(want.JobTypes, []string{"album"}) {
		t.Fatalf("unexpected hook before editing: %+v", want)
	}
	want.Events = []string{"job_finished", "job_failed"}
	want.JobTypes = slices.Clone(want.JobTypes)
	want.HeaderNames = slices.Clone(want.HeaderNames)
	for _, step := range []string{"More actions for jellyfin", "Edit…", "Failed"} {
		if err := tt.Click(step); err != nil {
			t.Fatalf("%s: %v in %q", step, err, tt.Texts())
		}
	}
	noFlash(t, tt, "Save", func() { run(func() bool { return !a.HookAsk.Open }) })
	got, ok := hookNamed(a, "jellyfin")
	if !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("edited jellyfin hook = %+v, want %+v", got, want)
	}
}

func TestHooksSwitchAndDeleteReachTheBackend(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, run := hooksApp(t)
	before := a.Store.Server.Hooks
	if err := tt.Click("Run hooks"); err != nil {
		t.Fatal(err)
	}
	if a.Store.Server.Hooks.Enabled {
		t.Errorf("the switch did not turn off at once")
	}
	// Wait for the async PUT /api/v1/hooks to commit before deleting so the
	// two independent requests cannot complete out of order on the backend.
	run(func() bool { return a.Store.Server.Hooks != before })
	for _, step := range []string{"More actions for jellyfin", "Delete…", "Delete"} {
		if err := tt.Click(step); err != nil {
			t.Fatalf("%s: %v in %q", step, err, tt.Texts())
		}
	}
	run(func() bool { _, ok := hookNamed(a, "jellyfin"); return !ok })
	h, err := a.Store.Client().Hooks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if h.Enabled || len(h.Entries) != 1 || h.Entries[0].Name != "tag-and-move" {
		t.Errorf("the backend has %+v", h)
	}
}

func TestHookFieldFocusRingSurvivesScrollClip(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt, _ := hooksApp(t)
	defer tt.Close()
	for _, label := range []string{"Add hook", "ntfy"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	topicField, ok := tt.AccessByRole(ui.RoleTextField, "Topic")
	if !ok {
		t.Fatal("hook topic missing")
	}
	r := topicField.Bounds
	// TextInputBase spans the full padded interior of fieldBox (1 DIP inside its border).
	left, right := int(r.X)-1, int(r.X+r.W)+1
	if left != 400+padCard+5 || right != 880-padCard-5 {
		t.Errorf("topic shifted in 480 DIP sheet: %v", r)
	}
	tt.ClickAt(r.Center())
	tt.Frame()
	for _, x := range []int{left - 2, right + 1} {
		px := testPixel(t, tt, x, int(r.Center().Y))
		if int(px.B)-int(px.R) < 40 {
			t.Errorf("no blue focus ring at x=%d outside %v: %v", x, r, px)
		}
	}
}

func TestHooksLoadErrorShowsNoticeAndRetries(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	const reason = `Get "https://music.example.com/services/apple-music-downloader/remote/api/v1/hooks": tls: failed to verify certificate: x509: certificate signed by unknown authority`
	var (
		mu      sync.Mutex
		failing = true
	)
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/hooks": func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			fail := failing
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if fail {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]any{"code": "internal_error", "message": reason},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(client.Hooks{
				Enabled: true,
				Entries: []client.HookEntry{
					{Name: "jellyfin", Type: "webhook", Enabled: true, Preset: "jellyfin", Origin: "http://jellyfin.local", Events: []string{"job_finished"}},
				},
			})
		},
	})
	a.GoSettings("hooks")
	tt := stillTester(a.View, 1280, 900)
	defer tt.Close()

	run(func() bool { return !a.Store.Server.Read.IsZero() && a.Store.Server.HooksErr != "" })
	for range 4 {
		tt.Frame()
	}

	if _, ok := tt.Find(locales.ActionRetry()); !ok {
		t.Fatalf("missing Retry button on hook-load-err notice in %q", tt.Texts())
	}

	long, ok := tt.Find(reason)
	if !ok {
		t.Fatal("missing hook load error")
	}
	if err := tt.Hover(reason); err != nil {
		t.Fatal(err)
	}
	tt.Advance(700 * time.Millisecond)
	if tip, ok := tt.AccessByRole(ui.RoleTooltip, ""); !ok || tip.Name != reason {
		t.Error("hover did not reveal the full load error")
	}
	tt.MoveTo(ui.Point{X: 10, Y: 400})
	tt.Advance(300 * time.Millisecond)
	a.Store.Server.HooksErr = "Timeout"
	a.Sync()
	tt.Frame()
	short, ok := tt.Find("Timeout")
	if !ok || long.H != short.H {
		t.Errorf("load error should stay on one line: long=%v short=%v", long, short)
	}

	// Recover backend and click Retry to load hooks and clear the notice.
	mu.Lock()
	failing = false
	mu.Unlock()
	if err := tt.Click(locales.ActionRetry()); err != nil {
		t.Fatalf("click Retry: %v", err)
	}
	tt.Frame()
	run(func() bool { return a.Store.Server.Hooks != nil && a.Store.Server.HooksErr == "" })
	for range 4 {
		tt.Frame()
	}
	if tt.HasText("Timeout") {
		t.Fatalf("hook-load-err notice remained visible after recovery: %q", tt.Texts())
	}
	if !tt.HasText("jellyfin") {
		t.Fatalf("expected recovered hook row jellyfin in %q", tt.Texts())
	}
}

func TestHookErrorTooltipsOnRowAndSheetFooter(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, _ := hooksApp(t)
	defer tt.Close()

	// 1. Webhook test failure subtitle attaches a tooltip with the full error message.
	const longTestErr = "POST http://jellyfin.local:8096/Library/Refresh failed with HTTP 502 Bad Gateway: upstream proxy connection reset by peer"
	if a.Store.HookTests == nil {
		a.Store.HookTests = map[string]store.HookTest{}
	}
	a.Store.HookTests["jellyfin"] = store.HookTest{
		HookTest: client.HookTest{Succeeded: false, Error: longTestErr},
		At:       a.uiCtx().Now(),
	}
	a.Sync()
	tt.Frame()

	wantRowErr := locales.HookTestFailed(longTestErr)
	if err := tt.Hover(wantRowErr); err != nil {
		t.Fatalf("hover webhook test error subtitle: %v in %q", err, tt.Texts())
	}
	tt.Advance(700 * time.Millisecond)
	tip, ok := tt.AccessByRole(ui.RoleTooltip, "")
	if !ok || tip.Name != wantRowErr {
		t.Fatalf("webhook row test error tooltip = (%v, %q), want %q", ok, tip.Name, wantRowErr)
	}

	// 2. Hook Sheet footer save error attaches a tooltip with the full d.err text.
	const longSaveErr = "webhook validation failed: endpoint URL contains an invalid host and missing required authorization token header"
	a.OpenHookSheet("ntfy")
	a.HookAsk.Err = longSaveErr
	a.Sync()
	tt.Frame()

	if err := tt.Hover(longSaveErr); err != nil {
		t.Fatalf("hover hook sheet footer error: %v in %q", err, tt.Texts())
	}
	tt.Advance(700 * time.Millisecond)
	tip, ok = tt.AccessByRole(ui.RoleTooltip, "")
	if !ok || tip.Name != longSaveErr {
		t.Fatalf("hook sheet footer error tooltip = (%v, %q), want %q", ok, tip.Name, longSaveErr)
	}
}

func TestHookSheetOfflineSaveDisconnectAndStaleReply(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("offline_forbids_save_preserves_draft_and_allows_exit", func(t *testing.T) {
		a, tt, _ := hooksApp(t)
		defer tt.Close()

		j, ok := hookNamed(a, "jellyfin")
		if !ok {
			t.Fatal("missing jellyfin hook")
		}
		a.openHookSheet(&j, "")
		a.HookAsk.Debounce = "15"
		a.HookAsk.DebounceSig.Set("15")
		a.Sync()
		tt.Frame()

		// Disconnect before saving: button must reject offline submit and never trap busy.
		a.Store.Connect(nil)
		a.SyncStore()
		a.Sync()
		tt.Frame()

		// Direct saveHook call must also refuse offline without entering busy.
		a.saveHook(a.HookAsk)
		tt.Frame()
		if a.HookAsk == nil || a.HookAsk.Busy {
			t.Fatalf("offline saveHook entered busy state: %+v", a.HookAsk)
		}
		if a.HookAsk.Err != locales.StoreNotConnected() {
			t.Fatalf("offline saveHook err = %q, want %q", a.HookAsk.Err, locales.StoreNotConnected())
		}
		if a.HookAsk.Debounce != "15" {
			t.Fatalf("offline saveHook dropped draft debounce = %q, want 15", a.HookAsk.Debounce)
		}
		// User must still be able to dismiss with Escape.
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if a.sig.hookOpen.Peek() {
			t.Fatal("hook sheet remained open on Escape after offline save attempt")
		}
	})

	t.Run("in_flight_dedup_disconnect_release_and_stale_reply_isolation", func(t *testing.T) {
		var putCalls atomic.Int32
		putStarted := make(chan struct{}, 4)
		releasePut := make(chan struct{})
		var releaseOnce sync.Once
		t.Cleanup(func() { releaseOnce.Do(func() { close(releasePut) }) })

		a, run := demoOver(t, map[string]http.HandlerFunc{
			"PUT /api/v1/hooks/{name}": func(w http.ResponseWriter, r *http.Request) {
				putCalls.Add(1)
				select {
				case putStarted <- struct{}{}:
				default:
				}
				select {
				case <-releasePut:
				case <-r.Context().Done():
					return
				}
				testkit.Reply(w, http.StatusOK, client.HookEntry{Name: "jellyfin", Type: "webhook", Enabled: true})
			},
		})
		a.GoSettings("hooks")
		tt := stillTester(a.View, 1280, 900)
		defer tt.Close()
		run(func() bool { return a.Store.Server.Hooks != nil && a.Store.Server.HookPresets != nil })
		for range 4 {
			tt.Frame()
		}

		j, ok := hookNamed(a, "jellyfin")
		if !ok {
			t.Fatal("missing jellyfin hook")
		}
		a.openHookSheet(&j, "")
		a.HookAsk.Debounce = "22"
		a.HookAsk.DebounceSig.Set("22")
		a.Sync()
		tt.Frame()

		// Rapid duplicate clicks/calls must deduplicate to a single PUT.
		prevHooks := a.Store.Server.Hooks
		if err := tt.Click(locales.ActionSave()); err != nil {
			t.Fatalf("click Save: %v", err)
		}
		a.saveHook(a.HookAsk)
		run(func() bool { return a.Store.Server.Hooks != prevHooks })
		testkit.Await(t, putStarted)
		tt.Frame()
		if got := putCalls.Load(); got != 1 {
			t.Fatalf("duplicate save triggered %d PUTs, want 1", got)
		}

		// Mid-flight disconnect must release busy, keep draft, and allow dismissal.
		a.Store.Connect(nil)
		a.SyncStore()
		tt.Frame()
		if a.HookAsk == nil || a.HookAsk.Busy {
			t.Fatalf("disconnect did not release busy hook sheet: %+v", a.HookAsk)
		}
		if a.HookAsk.Err != locales.StoreNotConnected() {
			t.Fatalf("disconnect err = %q, want %q", a.HookAsk.Err, locales.StoreNotConnected())
		}
		if a.HookAsk.Debounce != "22" {
			t.Fatalf("disconnect lost draft debounce = %q, want 22", a.HookAsk.Debounce)
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if a.sig.hookOpen.Peek() {
			t.Fatal("hook sheet stayed trapped after disconnect + Escape")
		}

		// Opening a new sheet after reconnect must never be affected by the old request completing.
		_, freshClient := testkit.Demo(t, time.Now)
		a.Store.Connect(freshClient)
		a.SyncStore()
		a.OpenHookSheet("ntfy")
		newSheet := a.HookAsk
		newSheet.Name = "fresh-hook"
		newSheet.NameSig.Set("fresh-hook")
		a.Sync()
		tt.Frame()

		releaseOnce.Do(func() { close(releasePut) })
		tt.Frame()
		if a.HookAsk != newSheet || !a.sig.hookOpen.Peek() || newSheet.Name != "fresh-hook" || newSheet.Err != "" {
			t.Fatalf("stale reply mutated new hook sheet: open=%v sheet=%+v", a.sig.hookOpen.Peek(), newSheet)
		}
	})
}
