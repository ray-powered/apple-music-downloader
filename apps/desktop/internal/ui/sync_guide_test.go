package ui

import (
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

type fakeSyncGuideBackend struct {
	mu           sync.Mutex
	masterOn     bool
	accounts     []client.Account
	anchorSizes  map[string]int
	requestOrder []string
	onReset      func(http.ResponseWriter, *http.Request) bool
}

func (f *fakeSyncGuideBackend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost && r.URL.Path == "/api/v1/library-sync/reset" && f.onReset != nil {
		if f.onReset(w, r) {
			return
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/config":
		testkit.Reply(w, http.StatusOK, map[string]any{
			"config":    map[string]any{"library_sync": map[string]any{"enabled": f.masterOn, "interval_minutes": 15}},
			"persisted": true,
		})
	case r.Method == http.MethodPut && r.URL.Path == "/api/v1/config":
		f.requestOrder = append(f.requestOrder, "PUT /api/v1/config")
		var body map[string]map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if ls, ok := body["library_sync"]; ok {
			if v, ok := ls["enabled"].(bool); ok {
				f.masterOn = v
			}
		}
		testkit.Reply(w, http.StatusOK, map[string]any{
			"config":    map[string]any{"library_sync": map[string]any{"enabled": f.masterOn, "interval_minutes": 15}},
			"persisted": true,
		})
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/accounts":
		testkit.Reply(w, http.StatusOK, client.AccountList{Accounts: append([]client.Account(nil), f.accounts...)})
	case r.Method == http.MethodPatch && len(r.URL.Path) > len("/api/v1/accounts/"):
		id := r.URL.Path[len("/api/v1/accounts/"):]
		f.requestOrder = append(f.requestOrder, "PATCH /api/v1/accounts/"+id)
		var patch map[string]any
		_ = json.NewDecoder(r.Body).Decode(&patch)
		for i := range f.accounts {
			if f.accounts[i].ID == id {
				if v, ok := patch["library_sync"].(bool); ok {
					f.accounts[i].LibrarySync = v
				}
				testkit.Reply(w, http.StatusOK, f.accounts[i])
				return
			}
		}
		http.NotFound(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library-sync":
		accts := make([]client.LibrarySyncAccount, len(f.accounts))
		for i, a := range f.accounts {
			accts[i] = client.LibrarySyncAccount{
				AccountID: a.ID, Name: a.Name, Region: a.Region,
				Enabled: a.LibrarySync, AnchorSize: f.anchorSizes[a.ID],
			}
		}
		testkit.Reply(w, http.StatusOK, client.LibrarySync{Enabled: f.masterOn, IntervalMinutes: 15, Accounts: accts})
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/library-sync/reset":
		var body struct {
			Account string `json:"account"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.requestOrder = append(f.requestOrder, "POST /api/v1/library-sync/reset:"+body.Account)
		f.anchorSizes[body.Account] = 0
		testkit.Reply(w, http.StatusOK, map[string]any{"account": body.Account, "cleared": 50})
	default:
		testkit.Reply(w, http.StatusOK, map[string]any{})
	}
}

func (f *fakeSyncGuideBackend) isMasterOn() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.masterOn
}

func (f *fakeSyncGuideBackend) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requestOrder...)
}

func newSyncGuideApp(t *testing.T, fake *fakeSyncGuideBackend, section string) (*App, *ui.Tester, func(func() bool)) {
	t.Helper()
	a, run := threadApp(t, remoteSettings(), testkit.Serve(t, fake), nil)
	a.GoSettings(section)
	sv := &a.Store.Server
	sv.Read = time.Now()
	sv.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: true, LoginSupported: true}
	sv.Accounts = append([]client.Account(nil), fake.accounts...)
	syncAccts := make([]client.LibrarySyncAccount, len(fake.accounts))
	for i, acc := range fake.accounts {
		syncAccts[i] = client.LibrarySyncAccount{
			AccountID: acc.ID, Name: acc.Name, Region: acc.Region,
			Enabled: acc.LibrarySync, AnchorSize: fake.anchorSizes[acc.ID],
		}
	}
	sv.Sync = &client.LibrarySync{Enabled: fake.masterOn, IntervalMinutes: 15, Accounts: syncAccts}
	a.Store.Config.Values = map[string]any{"library_sync": map[string]any{"enabled": fake.masterOn, "interval_minutes": 15}}
	tt := stillTester(a.View, 1280, 800)
	tt.Frame()
	return a, tt, run
}

// Turning on "Auto-download new albums" for the first time opens the onboarding sheet,
// cancels cleanly without mutating backend state, and on confirm enables both
// the selected default account and the master switch.
func TestSyncGuideFromMasterFirstTimeAndCancel(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	fake := &fakeSyncGuideBackend{
		masterOn: false,
		accounts: []client.Account{
			{ID: "a1", Name: "cn@icloud.com", Region: "cn", Position: 0, Default: true, Enabled: true, LibrarySync: false, AppleLibrary: true, State: client.AccountActive},
		},
		anchorSizes: map[string]int{},
	}
	a, tt, run := newSyncGuideApp(t, fake, "library_sync")

	if err := tt.Click("Auto-download new albums"); err != nil {
		t.Fatalf("click master switch: %v in %q", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("Enable automatic downloads") || !tt.HasText("ACCOUNTS TO WATCH") {
		t.Fatalf("expected onboarding dialog, got %q", tt.Texts())
	}
	if tt.HasText("SYNC STARTING POINT") {
		t.Fatalf("fresh account unexpectedly showed stale checkpoint warning: %q", tt.Texts())
	}
	// Cancel leaves everything untouched.
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("Enable automatic downloads") || len(fake.requests()) != 0 {
		t.Fatalf("cancel left dialog open or sent requests: %v", fake.requests())
	}

	// Open again and confirm -> enables account a1 and master switch.
	if err := tt.Click("Auto-download new albums"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Enable auto-download"); err != nil {
		t.Fatalf("click Enable auto-download: %v in %q", err, tt.Texts())
	}
	run(func() bool {
		tt.Frame()
		enabled, _ := a.Store.Config.Value("library_sync.enabled").(bool)
		return enabled && fake.isMasterOn() && !a.Store.Config.Saving["library_sync.enabled"] && a.Store.Server.Accounts[0].LibrarySync && !a.Store.AccountChanging()
	})
	tt.Frame()
	reqs := fake.requests()
	if len(reqs) != 2 || reqs[0] != "PATCH /api/v1/accounts/a1" || reqs[1] != "PUT /api/v1/config" {
		t.Fatalf("unexpected request order: %v", reqs)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("Untracked diagnostics: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("OwnedWrites diagnostics: %v", w)
	}
	if st := tt.StaticEffects(); len(st) > 0 {
		t.Errorf("StaticEffects diagnostics: %v", st)
	}
}

// Re-enabling an account with a persisted anchor surfaces the stale-checkpoint
// warning defaulting to "Start fresh from now" and resets the anchor before
// enabling sync.
func TestSyncGuideStaleAnchorDefaultsToStartFreshAndResetsFirst(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	fake := &fakeSyncGuideBackend{
		masterOn: false,
		accounts: []client.Account{
			{ID: "a1", Name: "cn@icloud.com", Region: "cn", Position: 0, Default: true, Enabled: true, LibrarySync: true, AppleLibrary: true, State: client.AccountActive},
		},
		anchorSizes: map[string]int{"a1": 50},
	}
	a, tt, run := newSyncGuideApp(t, fake, "library_sync")

	if err := tt.Click("Auto-download new albums"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Resume automatic downloads") || !tt.HasText("SYNC STARTING POINT") || !tt.HasText("Start fresh from now") {
		t.Fatalf("expected stale-anchor resume dialog, got %q", tt.Texts())
	}
	if err := tt.Click("Enable auto-download"); err != nil {
		t.Fatal(err)
	}
	run(func() bool {
		tt.Frame()
		enabled, _ := a.Store.Config.Value("library_sync.enabled").(bool)
		return enabled && fake.isMasterOn() && !a.Store.Config.Saving["library_sync.enabled"] && !a.Store.AccountChanging()
	})
	reqs := fake.requests()
	if len(reqs) != 2 || reqs[0] != "POST /api/v1/library-sync/reset:a1" || reqs[1] != "PUT /api/v1/config" {
		t.Fatalf("expected reset before enabling master, got %v", reqs)
	}
}

// Enabling an account's Library sync row while the master switch is off opens
// the guide with master-switch coordination checked by default, and turning it
// off bypasses the guide completely.
func TestSyncGuideFromAccountCoordinatesMasterSwitch(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	fake := &fakeSyncGuideBackend{
		masterOn: false,
		accounts: []client.Account{
			{ID: "a1", Name: "cn@icloud.com", Region: "cn", Position: 0, Default: true, Enabled: true, LibrarySync: false, AppleLibrary: true, State: client.AccountActive},
		},
		anchorSizes: map[string]int{},
	}
	a, tt, run := newSyncGuideApp(t, fake, "account")

	if err := tt.Click("Auto-download for cn@icloud.com · China"); err != nil {
		t.Fatalf("click account sync switch: %v in %q", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("Enable automatic downloads") || !tt.HasText("Also enable automatic downloads globally") {
		t.Fatalf("expected account guide with master switch option, got %q", tt.Texts())
	}
	if err := tt.Click("Enable auto-download"); err != nil {
		t.Fatal(err)
	}
	run(func() bool {
		tt.Frame()
		enabled, _ := a.Store.Config.Value("library_sync.enabled").(bool)
		return enabled && fake.isMasterOn() && !a.Store.Config.Saving["library_sync.enabled"] && a.Store.Server.Accounts[0].LibrarySync && !a.Store.AccountChanging()
	})
	tt.Frame()

	// Turning it back OFF must apply immediately without reopening the dialog.
	if err := tt.Click("Auto-download for cn@icloud.com · China"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("Enable automatic downloads") || tt.HasText("Resume automatic downloads") {
		t.Fatalf("disabling Library sync unexpectedly opened guide: %q", tt.Texts())
	}
	run(func() bool { return !a.Store.AccountChanging() && !a.Store.Server.Accounts[0].LibrarySync })
}

// Choosing "Continue from last checkpoint" skips resetting the anchor, and
// unchecking the only stale account dynamically hides the stale-checkpoint
// warning and switches back to the first-time title.
func TestSyncGuideContinueCheckpointAndDynamicStaleToggle(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	fake := &fakeSyncGuideBackend{
		masterOn: false,
		accounts: []client.Account{
			{ID: "a1", Name: "cn@icloud.com", Region: "cn", Position: 0, Default: true, Enabled: true, LibrarySync: true, AppleLibrary: true, State: client.AccountActive},
			{ID: "a2", Name: "us@icloud.com", Region: "us", Position: 1, Default: false, Enabled: true, LibrarySync: false, AppleLibrary: true, State: client.AccountActive},
		},
		anchorSizes: map[string]int{"a1": 50},
	}
	a, tt, run := newSyncGuideApp(t, fake, "library_sync")

	if err := tt.Click("Auto-download new albums"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Resume automatic downloads") || !tt.HasText("SYNC STARTING POINT") {
		t.Fatalf("expected stale warning for a1, got %q", tt.Texts())
	}

	// Uncheck a1 (stale) and check a2 (fresh): stale warning hides dynamically.
	if err := tt.Click("cn@icloud.com · China"); err != nil {
		t.Fatalf("uncheck a1: %v", err)
	}
	tt.Frame()
	if tt.HasText("SYNC STARTING POINT") || !tt.HasText("Enable automatic downloads") {
		t.Fatalf("expected stale warning to hide once a1 is unchecked, got %q", tt.Texts())
	}

	// Check a1 back on, then choose "Continue from last checkpoint" and confirm.
	if err := tt.Click("cn@icloud.com · China"); err != nil {
		t.Fatalf("recheck a1: %v", err)
	}
	tt.Frame()
	if !tt.HasText("SYNC STARTING POINT") {
		t.Fatalf("expected stale warning back after rechecking a1, got %q", tt.Texts())
	}
	if err := tt.Click("Continue from last checkpoint"); err != nil {
		t.Fatalf("select continue mode: %v in %q", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("Enable auto-download"); err != nil {
		t.Fatal(err)
	}
	run(func() bool {
		tt.Frame()
		enabled, _ := a.Store.Config.Value("library_sync.enabled").(bool)
		return enabled && fake.isMasterOn() && !a.Store.Config.Saving["library_sync.enabled"] && !a.Store.AccountChanging()
	})
	reqs := fake.requests()
	if len(reqs) != 1 || reqs[0] != "PUT /api/v1/config" {
		t.Fatalf("expected no reset when continuing from last checkpoint, got %v", reqs)
	}
}

// When enabling a fresh account B from the Accounts page while the master
// switch is off and another active account A already has LibrarySync enabled
// with a stale checkpoint, enabling the master switch must warn about A and
// reset A's stale checkpoint first; unchecking the master switch option hides
// the warning dynamically.
func TestSyncGuideFromAccountIncludesOtherEnabledStaleAccountsWhenEnablingMaster(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	fake := &fakeSyncGuideBackend{
		masterOn: false,
		accounts: []client.Account{
			{ID: "a1", Name: "cn@icloud.com", Region: "cn", Position: 0, Default: true, Enabled: true, LibrarySync: true, AppleLibrary: true, State: client.AccountActive},
			{ID: "a2", Name: "us@icloud.com", Region: "us", Position: 1, Default: false, Enabled: true, LibrarySync: false, AppleLibrary: true, State: client.AccountActive},
		},
		anchorSizes: map[string]int{"a1": 50},
	}
	a, tt, run := newSyncGuideApp(t, fake, "account")

	if err := tt.Click("Auto-download for us@icloud.com · United States"); err != nil {
		t.Fatalf("click fresh account b2 sync switch: %v in %q", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("Resume automatic downloads") || !tt.HasText("SYNC STARTING POINT") {
		t.Fatalf("expected stale warning because enabling master resumes a1, got %q", tt.Texts())
	}

	// Unchecking master-switch coordination means a1 stays paused, so the
	// stale-checkpoint warning disappears dynamically.
	if err := tt.Click("Also enable automatic downloads globally"); err != nil {
		t.Fatalf("toggle master coordination off: %v in %q", err, tt.Texts())
	}
	tt.Frame()
	if tt.HasText("SYNC STARTING POINT") || !tt.HasText("Enable automatic downloads") {
		t.Fatalf("expected stale warning to hide when master stays off, got %q", tt.Texts())
	}

	// Re-checking master coordination restores the warning and resets a1 before
	// enabling a2 and the master switch.
	if err := tt.Click("Also enable automatic downloads globally"); err != nil {
		t.Fatalf("toggle master coordination back on: %v", err)
	}
	tt.Frame()
	if !tt.HasText("SYNC STARTING POINT") {
		t.Fatalf("expected stale warning back after re-enabling master option, got %q", tt.Texts())
	}
	if err := tt.Click("Enable auto-download"); err != nil {
		t.Fatal(err)
	}
	run(func() bool {
		tt.Frame()
		enabled, _ := a.Store.Config.Value("library_sync.enabled").(bool)
		return enabled && fake.isMasterOn() && !a.Store.Config.Saving["library_sync.enabled"] && a.Store.Server.Accounts[1].LibrarySync && !a.Store.AccountChanging()
	})
	reqs := fake.requests()
	want := []string{
		"POST /api/v1/library-sync/reset:a1",
		"PATCH /api/v1/accounts/a2",
		"PUT /api/v1/config",
	}
	if len(reqs) != len(want) || reqs[0] != want[0] || reqs[1] != want[1] || reqs[2] != want[2] {
		t.Fatalf("request order = %v, want %v", reqs, want)
	}
}

func TestSyncGuideSkipsUnusableAccountsAndKeepsHonestToast(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("skips unusable accounts and guards double apply", func(t *testing.T) {
		fake := &fakeSyncGuideBackend{
			accounts: []client.Account{
				{ID: "a_locked", Name: "locked@icloud.com", Region: "us", Position: 0, Default: true, Enabled: true, Locked: true, State: client.AccountActive},
				{ID: "a_login", Name: "expired@icloud.com", Region: "gb", Position: 1, Enabled: true, NeedsLogin: true, State: client.AccountActive},
				{ID: "a_limit", Name: "limit@icloud.com", Region: "cn", Position: 2, Enabled: true, DeviceLimitReached: true, State: client.AccountActive},
				{ID: "a_ok", Name: "ok@icloud.com", Region: "jp", Position: 3, Enabled: true, State: client.AccountActive},
			},
			anchorSizes: map[string]int{},
		}
		a, tt, run := newSyncGuideApp(t, fake, "library_sync")
		defer tt.Close()
		if err := tt.Click(locales.FieldLibrarySyncEnabledLabel()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		for _, skip := range fake.accounts[:3] {
			if _, listed := tt.AccessByRole(ui.RoleSwitch, accountLabel(skip)); listed {
				t.Fatalf("sync guide listed unusable account %q", accountLabel(skip))
			}
		}
		g := a.set.SyncGuide
		if g == nil || !g.Selected["a_ok"] || len(g.Selected) != 1 {
			t.Fatalf("selected = %+v, want only a_ok", g)
		}
		a.applySyncGuide(g)
		a.applySyncGuide(g) // double-click before unmount must be a no-op
		run(func() bool {
			tt.Frame()
			enabled, _ := a.Store.Config.Value("library_sync.enabled").(bool)
			return enabled && fake.isMasterOn() && !a.Store.Config.Saving["library_sync.enabled"] && !a.Store.AccountChanging()
		})
		if reqs := fake.requests(); len(reqs) != 2 || reqs[0] != "PATCH /api/v1/accounts/a_ok" || reqs[1] != "PUT /api/v1/config" {
			t.Fatalf("requests = %v, want [PATCH a_ok, PUT config]", reqs)
		}
	})

	t.Run("account-only confirm reports honest toast when master stays off", func(t *testing.T) {
		fake := &fakeSyncGuideBackend{
			accounts:    []client.Account{{ID: "a1", Name: "cn@icloud.com", Region: "cn", Default: true, Enabled: true, State: client.AccountActive}},
			anchorSizes: map[string]int{},
		}
		a, tt, run := newSyncGuideApp(t, fake, "account")
		defer tt.Close()
		for _, lbl := range []string{locales.AccountLibrarySyncFor(accountLabel(fake.accounts[0])), locales.SyncGuideAlsoEnableMaster(), locales.SyncGuideConfirm()} {
			if err := tt.Click(lbl); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		run(func() bool { tt.Frame(); return !a.Store.AccountChanging() && a.Store.Server.Accounts[0].LibrarySync })
		if fake.isMasterOn() || a.Store.Notice.Text != locales.SyncGuideAlsoEnableMasterHelp() {
			t.Fatalf("masterOn=%v notice=%+v", fake.isMasterOn(), a.Store.Notice)
		}
	})
}

func TestSyncGuideGuardUnloadedInFlightAndLiveAccounts(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	var resetCalls atomic.Int32
	resetHit, resetGate := make(chan struct{}, 4), make(chan struct{})
	var relReset sync.Once

	fake := &fakeSyncGuideBackend{
		accounts: []client.Account{
			{ID: "a1", Name: "cn@icloud.com", Region: "cn", Default: true, Enabled: true, LibrarySync: true, AppleLibrary: true, State: client.AccountActive},
			{ID: "a2", Name: "us@icloud.com", Region: "us", Position: 1, Enabled: true, AppleLibrary: true, State: client.AccountActive},
		},
		anchorSizes: map[string]int{"a1": 50},
		onReset: func(w http.ResponseWriter, r *http.Request) bool {
			n := resetCalls.Add(1)
			resetHit <- struct{}{}
			if n == 1 {
				select {
				case <-resetGate:
				case <-r.Context().Done():
					return true
				}
				testkit.Fail(w, http.StatusInternalServerError, "internal_error", "reset failed")
				return true
			}
			return false
		},
	}
	a, tt, run := newSyncGuideApp(t, fake, "library_sync")
	t.Cleanup(func() { relReset.Do(func() { close(resetGate) }) })

	// 1. Unloaded (Accounts=nil, Wrapper=nil) disables master switch and blocks guide.
	a.Store.Server.Accounts, a.Store.Server.Wrapper = nil, nil
	a.Sync()
	tt.Frame()
	if info, ok := tt.AccessByRole(ui.RoleSwitch, "Auto-download new albums"); !ok || !info.Disabled {
		t.Fatalf("unloaded master switch = %+v (ok=%v), want Disabled=true", info, ok)
	}
	a.openSyncGuide(syncGuideFromMaster, "")
	if a.set.SyncGuideOpen.Peek() {
		t.Fatal("openSyncGuide opened while unloaded")
	}

	// 2. Live SSE refresh: disabling a1 removes it & disables Confirm; disabling a2 auto-closes.
	a.Store.Server.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: true, LoginSupported: true}
	a.Store.Server.Accounts = append([]client.Account(nil), fake.accounts...)
	a.flushStoreDelta(store.DirtyDelta{Domains: store.DirtyServer})
	tt.Frame()
	if err := tt.Click("Auto-download new albums"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	a.Store.Server.Accounts[0].Enabled = false
	a.flushStoreDelta(store.DirtyDelta{Domains: store.DirtyServer})
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleSwitch, "cn@icloud.com · China"); ok {
		t.Fatal("disabled a1 stayed in syncGuide")
	}
	if info, ok := tt.AccessByRole(ui.RoleButton, "Enable auto-download"); !ok || !info.Disabled {
		t.Fatalf("confirm with no selected active account = %+v, want Disabled=true", info)
	}
	a.Store.Server.Accounts[1].Enabled = false
	a.flushStoreDelta(store.DirtyDelta{Domains: store.DirtyServer})
	tt.Frame()
	if a.set.SyncGuideOpen.Peek() || a.set.SyncGuide != nil {
		t.Fatal("syncGuide stayed open after last active account disabled")
	}

	// 3. In-flight reset disables master switch preventing duplicate confirm, then recovers on error.
	a.Store.Server.Accounts[0].Enabled = true
	a.flushStoreDelta(store.DirtyDelta{Domains: store.DirtyServer})
	tt.Frame()
	if err := tt.Click("Auto-download new albums"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Enable auto-download"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	testkit.Await(t, resetHit)
	if info, ok := tt.AccessByRole(ui.RoleSwitch, "Auto-download new albums"); !ok || !info.Disabled {
		t.Fatalf("master switch during in-flight reset = %+v, want Disabled=true", info)
	}
	_ = tt.Click("Auto-download new albums")
	tt.Frame()
	if a.set.SyncGuideOpen.Peek() || resetCalls.Load() != 1 {
		t.Fatalf("reopened or duplicated while in flight: open=%v calls=%d", a.set.SyncGuideOpen.Peek(), resetCalls.Load())
	}
	relReset.Do(func() { close(resetGate) })
	run(func() bool { tt.Frame(); return !a.Store.AccountChanging() && a.Store.Notice.Error })
	tt.Frame()
	if err := tt.Click("Auto-download new albums"); err != nil {
		t.Fatalf("retry open after error: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Enable auto-download"); err != nil {
		t.Fatal(err)
	}
	run(func() bool {
		tt.Frame()
		on, _ := a.Store.Config.Value("library_sync.enabled").(bool)
		return on && fake.isMasterOn() && !a.Store.AccountChanging()
	})
	if resetCalls.Load() != 2 {
		t.Fatalf("resetCalls after retry = %d, want 2", resetCalls.Load())
	}
}

func TestSettingsScopedDialogsDismissOnLeave(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Store.Conn.Phase = client.Live
	a.Store.Server.Read = time.Now()
	a.Store.Server.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: true, LoginSupported: true}
	a.Store.Server.Accounts = []client.Account{{
		ID: "a1", Name: "cn@icloud.com", Region: "cn", Default: true, Enabled: true, State: client.AccountActive,
	}}
	a.Store.Config.Values = map[string]any{
		"library_sync": map[string]any{"enabled": false, "interval_minutes": 15},
		"download":     map[string]any{"downloads_dir": "/music"},
	}
	a.Store.ApplySnapshot(client.DownloadList{Downloads: []domain.Job{{ID: "j1", Type: "album", Status: domain.JobCompleted, Title: "Album"}}})
	a.GoSettings("library_sync")
	tt := stillTester(a.View, 1280, 800)
	tt.Frame()

	for _, tc := range []struct {
		name  string
		open  func()
		leave func()
		check func() bool
	}{
		{
			name:  "syncGuide",
			open:  func() { _ = tt.Click("Auto-download new albums") },
			leave: func() { a.Go(ScreenHome) },
			check: func() bool { return a.set.SyncGuideOpen.Peek() || a.set.SyncGuide != nil },
		},
		{
			name: "confirmDialog",
			open: func() {
				a.GoSettings("files")
				a.set.edit.init()
				a.set.edit.text["download.downloads_dir"] = "/music-draft"
				a.Sync()
				tt.Frame()
				_ = tt.Click(locales.ActionApplyEllipsis())
			},
			leave: func() { a.Go(ScreenHome) },
			check: func() bool { return a.set.edit.confirm != nil || a.set.edit.confirmSig.Peek() },
		},
		{
			name: "deviceSlots_and_resize_and_back",
			open: func() {
				a.Store.Server.Accounts[0].DeviceLimitReached = true
				a.flushStoreDelta(store.DirtyDelta{Domains: store.DirtyServer})
				a.GoSettings("account")
				tt.Frame()
				_ = tt.Click("Manage devices for cn@icloud.com · China")
				tt.Frame()
				// Desktop<->phone resize while on Account keeps dialog open.
				tt.Resize(390, 844)
				tt.Frame()
				if !a.Store.DeviceSlots.Open {
					t.Fatal("resize dismissed deviceSlotsDialog")
				}
				tt.Resize(1280, 800)
				tt.Frame()
			},
			leave: func() { a.OpenJob("j1") },
			check: func() bool { return a.Store.DeviceSlots.Open },
		},
		{
			name: "logoutDialog_phone_section_switch",
			open: func() {
				a.Store.Server.Accounts = nil
				a.GoSettings("account")
				tt.Resize(390, 844)
				tt.Frame()
				_ = tt.Click(locales.ActionLogOutEllipsis())
			},
			leave: func() { a.setMobileSettingsSection("general") },
			check: func() bool { return a.set.login.LogoutOpen || a.set.login.LogoutOpenSig.Peek() },
		},
	} {
		tc.open()
		tt.Frame()
		if !tc.check() {
			t.Fatalf("%s: dialog did not open", tc.name)
		}
		tc.leave()
		tt.Frame()
		if tc.check() {
			t.Fatalf("%s: dialog stayed open after leave", tc.name)
		}
		if tc.name == "deviceSlots_and_resize_and_back" {
			a.Back()
			tt.Frame()
			if a.Screen != ScreenSettings || tc.check() {
				t.Fatalf("Back() state: screen=%v open=%v", a.Screen, tc.check())
			}
			a.OpenJob("j1")
			tt.Frame()
			a.openAccountDevicesForJob(&store.Job{Job: domain.Job{ID: "j1", Storefront: "cn"}}, "cn@icloud.com")
			tt.Frame()
			if a.Screen != ScreenSettings || !a.Store.DeviceSlots.Open {
				t.Fatalf("openAccountDevicesForJob broken: screen=%v open=%v", a.Screen, a.Store.DeviceSlots.Open)
			}
			a.Store.CloseDeviceSlots()
			a.Sync()
		}
		if tc.name == "confirmDialog" && a.set.edit.text["download.downloads_dir"] != "/music-draft" {
			t.Fatalf("unsaved draft lost: %q", a.set.edit.text["download.downloads_dir"])
		}
		if tc.name == "logoutDialog_phone_section_switch" {
			tt.Resize(1280, 800)
		} else {
			a.GoSettings("library_sync")
		}
		tt.Frame()
		if tc.check() {
			t.Fatalf("%s: dialog resurrected on return", tc.name)
		}
	}
}
