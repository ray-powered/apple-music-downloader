package ui

import (
	"encoding/json"
	"image"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	settingsui "amdl/apps/desktop/internal/ui/settings"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

func threeAccounts() []client.Account {
	return []client.Account{
		{ID: "a1", Name: "a@icloud.com", Region: "us", Position: 0, Default: true, Enabled: true, LibrarySync: true, AppleLibrary: true, State: client.AccountActive},
		{ID: "a2", Name: "b@icloud.com", Region: "jp", Position: 1, Enabled: true, AppleLibrary: true, State: client.AccountActive},
		{ID: "a3", Name: "", Region: "gb", Position: 2, Enabled: true, State: client.AccountMissing},
	}
}

// accountsSettings is Settings' Account section over accounts.
func accountsSettings(accounts []client.Account) (*App, *ui.Tester) {
	a, _ := newTestApp(remoteSettings())
	a.GoSettings("account")
	sv := &a.Store.Server
	sv.Read = time.Now()
	sv.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: len(accounts) > 0, LoginSupported: true, Regions: []string{"us"}}
	sv.Accounts = accounts
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Frame()
	return a, tt
}

func TestAccountRowsNameEachAccountWithItsState(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	t.Run("none", func(t *testing.T) {
		_, tt := accountsSettings([]client.Account{})
		if tt.HasText("Browse library") || !tt.HasText("Log in with the Apple ID") {
			t.Errorf("no account: the login, no list: %q", tt.Texts())
		}
	})
	t.Run("one", func(t *testing.T) {
		_, tt := accountsSettings(threeAccounts()[:1])
		for _, want := range []string{"a@icloud.com · United States", "Auto-download", "Browse library", "Add account"} {
			if !tt.HasText(want) {
				t.Errorf("no %q: %q", want, tt.Texts())
			}
		}
		if _, ok := tt.Find("Default"); ok {
			t.Errorf("one account is marked default: %q", tt.Texts())
		}
		if _, ok := tt.Find("Missing"); ok {
			t.Errorf("an active account shows as missing")
		}
	})
	t.Run("three", func(t *testing.T) {
		_, tt := accountsSettings(threeAccounts())
		for _, want := range []string{"a@icloud.com · United States", "b@icloud.com · Japan", "United Kingdom", "Default"} {
			if _, ok := tt.Find(want); !ok {
				t.Errorf("no %q: %q", want, tt.Texts())
			}
		}
		if n := strings.Count(strings.Join(tt.Texts(), "\n"), "Default"); n != 1 {
			t.Errorf("%d rows marked default", n)
		}
		missing, _ := tt.Find("Missing")
		gb, _ := tt.Find("Auto-download for United Kingdom")
		if missing.H == 0 || missing.Y > gb.Y+gb.H || missing.Y+missing.H < gb.Y {
			t.Errorf("the missing account's dot %+v is not on its row %+v", missing, gb)
		}
		if err := tt.Click("More actions for b@icloud.com · Japan"); err != nil {
			t.Fatal(err)
		}
		if !tt.HasText("Disable account") || !tt.HasText("Make default") || !tt.HasText("Remove…") {
			t.Errorf("menu %q", tt.Texts())
		}
		tt.Key(0, ui.KeyEscape)
		if err := tt.Click("More actions for a@icloud.com · United States"); err != nil {
			t.Fatal(err)
		}
		if tt.HasText("Make default") || !tt.HasText("Disable account") || !tt.HasText("Remove…") {
			t.Errorf("the default's menu %q", tt.Texts())
		}
	})
}

func TestRemovingAnAccountAsksWithItsConsequence(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt := accountsSettings(threeAccounts())
	if err := tt.Click("More actions for b@icloud.com · Japan"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Remove…"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Remove b@icloud.com · Japan?") || !tt.HasText("The account is logged out. Downloaded files stay.") {
		t.Errorf("no confirmation: %q", tt.Texts())
	}
	if a.set.Edit.Confirm == nil || !a.set.Edit.Confirm.Danger {
		t.Errorf("the removal is not a destructive confirmation: %+v", a.set.Edit.Confirm)
	}
}

func TestAddAccountOpensTheLoginAndCancelClosesIt(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt := accountsSettings(threeAccounts()[:1])
	tt.SetReduceMotion(true)
	tt.Frame()
	addRect, ok := tt.Find("Add account")
	if !ok {
		t.Fatalf("missing Add account button: %q", tt.Texts())
	}
	if err := tt.Click("Add account"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Cancel sign-in") || !tt.HasText("Log in") || tt.HasText("Add account") {
		t.Fatalf("Add account did not expand inline login with Cancel sign-in: %q", tt.Texts())
	}
	cancelRect, ok := tt.Find("Cancel sign-in")
	if !ok {
		t.Fatalf("missing Cancel sign-in button: %q", tt.Texts())
	}
	if diff := addRect.W - cancelRect.W; diff < -1 || diff > 1 {
		t.Errorf("Add account button width shifted from %.1f to %.1f when toggling to Cancel sign-in", addRect.W, cancelRect.W)
	}
	if tt.HasText("Cancel") {
		for _, txt := range tt.Texts() {
			if txt == "Cancel" {
				t.Fatalf("unexpected duplicate inline Cancel button when header says Cancel sign-in: %q", tt.Texts())
			}
		}
	}
	if err := tt.Click("Cancel sign-in"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("Cancel sign-in") || tt.HasText("Log in") || !tt.HasText("Add account") || a.set.Login.Adding {
		t.Errorf("Cancel sign-in left the login open: %q", tt.Texts())
	}
	// The limit's refusal says the backend's words inside the account card.
	a.Store.Login.Err, a.Store.Login.Code = "the wrapper holds at most 10 accounts", "account_limit_reached"
	a.Sync()
	tt.Frame()
	if !tt.HasText("the wrapper holds at most 10 accounts") {
		t.Errorf("the limit is not shown: %q", tt.Texts())
	}
}

// fakeAccounts is a backend of accounts: it records each PATCH and refuses
// the ones of refuse.
type fakeAccounts struct {
	mu      sync.Mutex
	list    []client.Account
	patches []string
	refuse  string
}

func (f *fakeAccounts) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reply := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/accounts":
		reply(http.StatusOK, client.AccountList{Accounts: f.list})
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/wrapper/status":
		reply(http.StatusOK, client.WrapperStatus{Ready: true, LoggedIn: true, LoginSupported: true, Regions: []string{"us", "jp"}})
	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/v1/accounts/"):
		id := strings.TrimPrefix(r.URL.Path, "/api/v1/accounts/")
		var p map[string]any
		_ = json.NewDecoder(r.Body).Decode(&p)
		raw, _ := json.Marshal(p)
		f.patches = append(f.patches, id+" "+string(raw))
		if f.refuse != "" && p[f.refuse] != nil {
			reply(http.StatusBadRequest, map[string]any{"error": map[string]string{"code": "invalid_request", "message": "no"}})
			return
		}
		for i := range f.list {
			if f.list[i].ID == id {
				if v, ok := p["library_sync"].(bool); ok {
					f.list[i].LibrarySync = v
				}
				if v, ok := p["apple_library"].(bool); ok {
					f.list[i].AppleLibrary = v
				}
				if v, ok := p["enabled"].(bool); ok {
					f.list[i].Enabled = v
					if len(f.list) > 1 && !f.list[0].Enabled {
						for j := 1; j < len(f.list); j++ {
							if f.list[j].Enabled && f.list[j].State == client.AccountActive {
								picked := f.list[j]
								copy(f.list[1:j+1], f.list[:j])
								f.list[0] = picked
								break
							}
						}
					}
					for j := range f.list {
						f.list[j].Position = j
						f.list[j].Default = j == 0 && f.list[j].Enabled
					}
				}
				for _, acc := range f.list {
					if acc.ID == id {
						reply(http.StatusOK, acc)
						return
					}
				}
				return
			}
		}
		reply(http.StatusNotFound, map[string]any{"error": map[string]string{"code": "account_not_found", "message": "gone"}})
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeAccounts) sent() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.patches...)
}

func TestAccountSwitchesSendTheChangeAndTakeItBackWhenRefused(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	fake := &fakeAccounts{list: threeAccounts(), refuse: "apple_library"}
	a, run := threadApp(t, remoteSettings(), testkit.Serve(t, fake), nil)
	a.GoSettings("account")
	sv := &a.Store.Server
	sv.Read = time.Now()
	sv.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: true, LoginSupported: true}
	sv.Accounts = threeAccounts()
	tt := liveTester(a)
	tt.Frame()

	if err := tt.Click("Auto-download for b@icloud.com · Japan"); err != nil {
		t.Fatal(err)
	}
	if !sv.Accounts[1].LibrarySync {
		t.Error("the switch waits for the answer to move")
	}
	run(func() bool { return len(fake.sent()) == 1 })
	if got := fake.sent()[0]; got != `a2 {"library_sync":true}` {
		t.Errorf("sent %q", got)
	}
	run(func() bool { return !a.Store.AccountChanging() })
	if !sv.Accounts[1].LibrarySync || a.Store.Notice.Error {
		t.Errorf("a taken switch: %+v, notice %+v", sv.Accounts[1], a.Store.Notice)
	}

	tt.Frame()
	if err := tt.Click("Browse library for a@icloud.com · United States"); err != nil {
		t.Fatal(err)
	}
	if sv.Accounts[0].AppleLibrary {
		t.Error("the switch waits for the answer to move")
	}
	run(func() bool { return a.Store.Notice.Error })
	if !sv.Accounts[0].AppleLibrary {
		t.Errorf("a refused switch stays off: %+v", sv.Accounts[0])
	}
	if got := fake.sent(); len(got) != 2 || got[1] != `a1 {"apple_library":false}` {
		t.Errorf("sent %q", got)
	}

	tt.Frame()
	if err := tt.Click("More actions for a@icloud.com · United States"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Disable account"); err != nil {
		t.Fatal(err)
	}
	if sv.Accounts[0].ID != "a2" || !sv.Accounts[0].Default || sv.Accounts[1].ID != "a1" || sv.Accounts[1].Enabled || sv.Accounts[1].Default {
		t.Errorf("disabling default did not promote a2 optimistically: %+v", sv.Accounts)
	}
	run(func() bool { return len(fake.sent()) == 3 })
	if got := fake.sent()[2]; got != `a1 {"enabled":false}` {
		t.Errorf("sent %q", got)
	}
	run(func() bool { return !a.Store.AccountChanging() })
	if sv.Accounts[0].ID != "a2" || sv.Accounts[1].Enabled {
		t.Errorf("disabled account reverted: %+v", sv.Accounts)
	}
	tt.Frame()
	if !tt.HasText("Disabled") {
		t.Errorf("disabled account should show Disabled chip: %q", tt.Texts())
	}
	// While disabled, sub-switches ignore clicks and stay off without sending PATCH.
	if err := tt.Click("Auto-download for a@icloud.com · United States"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(fake.sent()) != 3 {
		t.Errorf("disabled sub-switch sent PATCH: %v", fake.sent())
	}
	// Disabled accounts cannot be made default while disabled; re-enabling restores the account.
	if err := tt.Click("More actions for a@icloud.com · United States"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText("Make default") {
		t.Errorf("disabled account menu should not offer Make default: %q", tt.Texts())
	}
	if err := tt.Click("Enable account"); err != nil {
		t.Fatal(err)
	}
	run(func() bool { return len(fake.sent()) == 4 })
	if got := fake.sent()[3]; got != `a1 {"enabled":true}` {
		t.Errorf("sent %q", got)
	}
	run(func() bool { return !a.Store.AccountChanging() })
	if sv.Accounts[0].ID != "a2" || !sv.Accounts[1].Enabled {
		t.Errorf("re-enabled account did not stick behind promoted default a2: %+v", sv.Accounts)
	}
}

// appleLibraryApp is the Library's Apple tab over an Apple library status.
func appleLibraryApp(entries []client.AppleLibraryAccountStatus) (*App, *ui.Tester) {
	a, _ := newTestApp(remoteSettings())
	a.Go(ScreenLibrary)
	l := &a.Store.Library
	l.AppleSync = &client.AppleLibraryStatus{SyncIntervalMinutes: 30, FullSyncHours: 24, Accounts: entries}
	l.AppleAccount = entries[0].AccountID
	l.AppleStatus = store.SearchReady
	tt := stillTester(a.View, 1280, 800)
	return a, tt
}

func TestTheAppleLibrarySwitchesRegionsOnlyBetweenTwoOrMore(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	entries := []client.AppleLibraryAccountStatus{
		{AccountID: "a1", Name: "a@icloud.com", Region: "us", Default: true, Enabled: true, Available: true},
		{AccountID: "a2", Name: "b@icloud.com", Region: "jp", Enabled: true, Available: true},
		{AccountID: "a3", Name: "c@icloud.com", Region: "gb", Enabled: false},
	}
	a, tt := appleLibraryApp(entries)
	if !tt.HasText("United States") || !tt.HasText("Japan") || tt.HasText("United Kingdom") {
		t.Fatalf("two accounts with their copy on: %q", tt.Texts())
	}
	if err := tt.Click("Japan"); err != nil {
		t.Fatal(err)
	}
	if a.Store.Library.AppleAccount != "a2" {
		t.Errorf("chose %q", a.Store.Library.AppleAccount)
	}

	entries[1].Enabled = false
	_, tt = appleLibraryApp(entries)
	if tt.HasText("United States") || tt.HasText("Japan") {
		t.Errorf("one account with its copy on has no switch: %q", tt.Texts())
	}
}

func TestAppleAccountLabelsTellOneRegionApart(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	labels, tips := appleAccountLabels([]client.AppleLibraryAccountStatus{
		{AccountID: "a1", Name: "a@icloud.com", Region: "jp"},
		{AccountID: "a2", Name: "b@icloud.com", Region: "jp"},
		{AccountID: "a3", Name: "c@icloud.com", Region: "us"},
		{AccountID: "a4", Region: ""},
	})
	if strings.Join(labels, "|") != "a@icloud.com|b@icloud.com|United States|Account 4" || tips[2] != "c@icloud.com" {
		t.Errorf("labels %q, tips %q", labels, tips)
	}
}

func TestLibrarySyncShowsEachWatchingAccount(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	at := time.Date(2026, 11, 3, 10, 42, 0, 0, time.Local)
	l := &client.LibrarySync{Enabled: true, Accounts: []client.LibrarySyncAccount{
		{AccountID: "a1", Name: "a@icloud.com", Region: "us", Enabled: true, LastPollAt: &at, LastSubmitted: 2, AnchorSize: 40},
		{AccountID: "a2", Name: "b@icloud.com", Region: "jp", Enabled: true, LastPollAt: &at},
		{AccountID: "a3", Name: "c@icloud.com", Region: "gb"},
	}}
	if got := settingsui.SyncShown(l); len(got) != 2 {
		t.Errorf("shown %+v", got)
	}
	if got := settingsui.SyncFoot(settingsui.SyncShown(l)); !strings.HasPrefix(got, "2 accounts · last pass") || !strings.HasSuffix(got, "2 albums queued") {
		t.Errorf("foot %q", got)
	}
	l.Accounts[1].LastError = "token expired"
	if got := settingsui.SyncFoot(settingsui.SyncShown(l)); got != "b@icloud.com · Japan: token expired" {
		t.Errorf("foot %q", got)
	}
	a, _ := newTestApp(remoteSettings())
	a.GoSettings("library_sync")
	a.Store.Server.Read, a.Store.Server.Sync = time.Now(), l
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Frame()
	for _, want := range []string{"a@icloud.com · United States", "b@icloud.com · Japan", "token expired"} {
		if !tt.HasText(want) {
			t.Errorf("no %q: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("Start over a@icloud.com · United States"); err != nil {
		t.Fatal(err)
	}
	if pc := a.set.Edit.Confirm; pc == nil || !strings.Contains(pc.Body, "a@icloud.com · United States") {
		t.Errorf("start over asks %+v", pc)
	}
}

func TestAccountInlineLoginDividerFadesOutBeforeUnmount(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _ := newTestApp(remoteSettings())
	a.Theme = "light"
	a.PageMotion = true
	a.GoSettings("account")
	sv := &a.Store.Server
	sv.Read = time.Now()
	sv.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: true, LoginSupported: true}
	sv.Accounts = threeAccounts()[:2]
	a.Sync()

	tt := ui.NewTester(a.View, 1100, 820)
	defer tt.Close()
	tt.SetScale(1)
	tt.SetDark(false)
	for range 6 {
		tt.Advance(16 * time.Millisecond)
	}
	// The status board above the form repeats the account names offscreen.
	// Anchor the hairline to the two account switches and the row pitch.
	first, ok1 := tt.AccessByRole(ui.RoleSwitch, "Auto-download for a@icloud.com · United States")
	last, ok2 := tt.AccessByRole(ui.RoleSwitch, "Auto-download for b@icloud.com · Japan")
	pitch := last.Bounds.Center().Y - first.Bounds.Center().Y
	if !ok1 || !ok2 || first.Offscreen || last.Offscreen || pitch <= 0 {
		t.Fatalf("expected two visible account rows, got %v and %v", first.Bounds, last.Bounds)
	}
	x, y := int(last.Bounds.X), int(last.Bounds.Center().Y+pitch/2)
	strip := image.Rect(x-120, y-1, x, y+2)
	closed := captureForPixelCheck(t, tt, strip)
	if err := tt.Click("Add account"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !tt.HasText("Cancel sign-in") || !tt.HasExactText("Log in") {
		t.Fatalf("expected expanded login drawer: %q", tt.Texts())
	}
	opened := captureForPixelCheck(t, tt, strip)

	if err := tt.Click("Cancel sign-in"); err != nil {
		t.Fatal(err)
	}
	// Frame advances by 16ms. At 240ms the drawer is still mounted,
	// but its divider should already match the closed background.
	for range 5 {
		tt.Frame()
	}
	mid := captureForPixelCheck(t, tt, strip)
	for range 10 {
		tt.Frame()
	}
	if !tt.HasExactText("Log in") || !tt.HasText("Add account") {
		t.Fatal("expected the closing drawer to remain mounted at the late sample")
	}
	late := captureForPixelCheck(t, tt, strip)
	tt.Advance(time.Second)
	if tt.HasExactText("Log in") || !tt.HasText("Add account") {
		t.Fatal("login drawer did not unmount after cancellation")
	}
	t.Run("pixels", func(t *testing.T) {
		skipHeadlessPixelProbe(t)
		settled := testRegion(t, tt, strip)
		maxDiff := func(img *image.RGBA) int {
			_, d := regionMAD(t, img, settled, strip.Min.X, strip.Max.X, strip.Min.Y, strip.Max.Y)
			return d
		}
		openedDiff, midDiff, lateDiff := maxDiff(opened), maxDiff(mid), maxDiff(late)
		if d := maxDiff(closed); d > 2 {
			t.Fatalf("closed account card changed after cancellation: max diff %d", d)
		}
		if openedDiff <= 8 {
			t.Fatalf("no visible divider in the expanded login drawer at %v: max diff %d", strip, openedDiff)
		}
		if lateDiff > 8 {
			t.Fatalf("login divider lingered near unmount at %v: max diff %d", strip, lateDiff)
		}
		if midDiff <= lateDiff || midDiff >= openedDiff {
			t.Fatalf("expected intermediate divider opacity at %v, got diffs %d, %d, %d", strip, openedDiff, midDiff, lateDiff)
		}
	})
}

func TestAddAccountClearsPreviousLoginEmailWhileLogInAgainPrefills(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// 1. Successful login settle clears f.user, whereas a failed login keeps it
	// so the user can correct the password without retyping their Apple ID.
	var form loginForm
	form.Adding, form.User, form.Pass, form.Code, form.Sent = true, "yuriik@126.com", "secret", "123456", true
	form.Settle(store.Login{Err: "wrong password"})
	if form.User != "yuriik@126.com" || form.Pass != "" || form.Code != "" || form.Sent || !form.Adding {
		t.Fatalf("failed settle state = %+v, want user preserved and pass/code/sent cleared", form)
	}
	form.Pass, form.Sent = "secret2", true
	form.Settle(store.Login{})
	if form.User != "" || form.Pass != "" || form.Code != "" || form.Sent || form.Adding {
		t.Fatalf("successful settle state = %+v, want user/pass/code/adding all cleared", form)
	}

	// 2. Clicking "Add account" clears any residual user draft (e.g. from a
	// previous re-login attempt) so the Apple ID input starts empty.
	accts := threeAccounts()[:2]
	accts[1].NeedsLogin = true
	a, tt := accountsSettings(accts)
	tt.SetReduceMotion(true)
	a.set.Login.User = "yuriik@126.com"
	a.set.Login.SyncSignals()
	tt.Frame()

	if err := tt.Click("Add account"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.set.Login.User != "" || a.set.Login.UserSig.Peek() != "" {
		t.Fatalf("Add account kept stale user draft: user=%q sig=%q", a.set.Login.User, a.set.Login.UserSig.Peek())
	}

	// 3. Cancel sign-in, then clicking "Log in again" on an expired row must
	// still intentionally prefill that account's Apple ID.
	if err := tt.Click("Cancel sign-in"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Log in b@icloud.com · Japan again"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.set.Login.User != "b@icloud.com" || a.set.Login.UserSig.Peek() != "b@icloud.com" {
		t.Fatalf("Log in again did not prefill target Apple ID: user=%q sig=%q", a.set.Login.User, a.set.Login.UserSig.Peek())
	}
}

func TestDeviceLimitAndNeedsLoginGuideToManageDevices(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// 1. Settings → Account exposes inline Manage Devices on both DeviceLimitReached
	// and NeedsLogin accounts, plus a concise guidance hint inside the card.
	accts := threeAccounts()[:2]
	accts[0].DeviceLimitReached = true
	accts[1].NeedsLogin = true
	a, tt := accountsSettings(accts)
	a.Store.Conn.Phase = client.Live
	a.Sync()
	tt.SetReduceMotion(true)
	tt.Frame()

	if !tt.HasText("Manage Devices") || !tt.HasText("Log in again") {
		t.Fatalf("expected inline Manage Devices and Log in again buttons: %q", tt.Texts())
	}
	if !tt.HasText("10-device limit reached (3058)") {
		t.Fatalf("expected device-limit guidance hint: %q", tt.Texts())
	}
	// Sidebar reflects device limit and clicking it navigates straight to Settings → Account.
	if !tt.HasText("Device limit reached") {
		t.Fatalf("expected sidebar device-limit status: %q", tt.Texts())
	}
	a.GoSettings("status")
	tt.Frame()
	if err := tt.Click("Connection settings"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.set.Page != "account" {
		t.Fatalf("clicking sidebar connection card during device limit opened section %q, want account", a.set.Page)
	}

	// Clicking inline Manage Devices on the affected row opens DeviceSlots for that account.
	if err := tt.Click("Manage devices for a@icloud.com · United States"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.Store.DeviceSlots.Open || a.Store.DeviceSlots.AccountID != "a1" {
		t.Fatalf("DeviceSlots = %+v, want open for a1", a.Store.DeviceSlots)
	}

	// Opening devices from a failed job matches the named account and jumps to Settings → Account.
	a.Store.CloseDeviceSlots()
	a.GoSettings("status")
	failedJob := &store.Job{Job: domain.Job{
		ID: "job-failed", Storefront: "jp", Status: domain.JobFailed,
		Error: "decrypt and flatten media: session expired: account b@icloud.com: /music/fps store rejected session (status=-1004)",
	}}
	_, acctHint := store.ClassifyJobAccountIssue(failedJob)
	a.openAccountDevicesForJob(failedJob, acctHint)
	if a.set.Page != "account" || !a.Store.DeviceSlots.Open || a.Store.DeviceSlots.AccountID != "a2" {
		t.Fatalf("openAccountDevicesForJob -> section=%q slots=%+v, want account & open a2", a.set.Page, a.Store.DeviceSlots)
	}
}

func TestInactiveAndDisabledAccountsIgnoredInNavigationWarnings(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	setup := func(accts []client.Account, w, h float32) (*App, *ui.Tester) {
		a, _ := newTestApp(remoteSettings())
		a.GoSettings("status")
		sv := &a.Store.Server
		sv.Read = time.Now()
		sv.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: len(accts) > 0, LoginSupported: true, Regions: []string{"us"}}
		sv.Accounts = accts
		a.Store.Conn.Phase = client.Live
		a.Sync()
		tt := ui.NewTester(a.View, w, h)
		tt.SetReduceMotion(true)
		tt.Frame()
		return a, tt
	}

	t.Run("disabled active account does not warn or route to account", func(t *testing.T) {
		accts := []client.Account{
			{ID: "a1", Name: "a@icloud.com", Region: "us", Enabled: true, State: client.AccountActive},
			{ID: "a2", Name: "b@icloud.com", Region: "jp", Enabled: false, State: client.AccountActive, DeviceLimitReached: true, NeedsLogin: true},
		}
		a, tt := setup(accts, 1280, 800)
		if st := a.serverState(); st.Tone != toneOK {
			t.Fatalf("serverState() = %+v, want toneOK for disabled account", st)
		}
		if tt.HasText("Device limit reached") || tt.HasText("Account needs login") {
			t.Fatalf("disabled account should not render sidebar warning: %q", tt.Texts())
		}
		a.GoSettings("account")
		tt.Frame()
		if err := tt.Click("Connection settings"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.set.Page == "account" {
			t.Fatalf("clicking desktop server card with only disabled-account issue opened %q, want normal connection/status settings", a.set.Page)
		}

		// Phone utility server row should route to "connection", not "account".
		pa, ptt := setup(accts, 390, 844)
		pa.GoSettings("")
		ptt.Frame()
		if err := ptt.Click("Connection settings"); err != nil {
			t.Fatal(err)
		}
		ptt.Frame()
		if got := pa.sig.mobileSettingsSection.Peek(); got != "connection" {
			t.Fatalf("clicking mobile-util-server with only disabled-account issue opened %q, want connection", got)
		}
	})

	t.Run("non-active enabled account does not warn or route to account", func(t *testing.T) {
		accts := []client.Account{
			{ID: "a1", Name: "a@icloud.com", Region: "us", Enabled: true, State: client.AccountActive},
			{ID: "a3", Name: "c@icloud.com", Region: "gb", Enabled: true, State: client.AccountMissing, DeviceLimitReached: true, NeedsLogin: true},
		}
		a, tt := setup(accts, 1280, 800)
		if st := a.serverState(); st.Tone != toneOK {
			t.Fatalf("serverState() = %+v, want toneOK for non-active account", st)
		}
		if tt.HasText("Device limit reached") || tt.HasText("Account needs login") {
			t.Fatalf("non-active account should not render sidebar warning: %q", tt.Texts())
		}
		a.GoSettings("account")
		tt.Frame()
		if err := tt.Click("Connection settings"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.set.Page == "account" {
			t.Fatalf("clicking desktop server card with only non-active account issue opened %q, want normal connection/status settings", a.set.Page)
		}
	})

	t.Run("mixed list prefers active enabled NeedsLogin over disabled DeviceLimitReached", func(t *testing.T) {
		accts := []client.Account{
			{ID: "a1", Name: "a@icloud.com", Region: "us", Enabled: false, State: client.AccountActive, DeviceLimitReached: true},
			{ID: "a2", Name: "b@icloud.com", Region: "jp", Enabled: true, State: client.AccountActive, NeedsLogin: true},
		}
		a, tt := setup(accts, 1280, 800)
		st := a.serverState()
		if st.Tone != toneWait || st.Word != "Account needs login" {
			t.Fatalf("serverState() = %+v, want toneWait with Account needs login", st)
		}
		if tt.HasText("Device limit reached") || !tt.HasText("Account needs login") {
			t.Fatalf("expected NeedsLogin warning and no DeviceLimit warning: %q", tt.Texts())
		}
		if err := tt.Click("Connection settings"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.set.Page != "account" {
			t.Fatalf("clicking desktop server card with active NeedsLogin opened %q, want account", a.set.Page)
		}

		// Phone utility server row should route to "account".
		pa, ptt := setup(accts, 390, 844)
		pa.GoSettings("")
		ptt.Frame()
		if err := ptt.Click("Connection settings"); err != nil {
			t.Fatal(err)
		}
		ptt.Frame()
		if got := pa.sig.mobileSettingsSection.Peek(); got != "account" {
			t.Fatalf("clicking mobile-util-server with active NeedsLogin opened %q, want account", got)
		}
	})
}

func TestLibrarySyncStartOverStatusBoardAndReauthCleanup(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("start over disables for unusable accounts while keeping history", func(t *testing.T) {
		at := time.Date(2026, 11, 3, 10, 42, 0, 0, time.Local)
		a, _ := newTestApp(remoteSettings())
		a.GoSettings("library_sync")
		sv := &a.Store.Server
		sv.Read = time.Now()
		sv.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: true, LoginSupported: true, Regions: []string{"cn"}}
		sv.Accounts = []client.Account{
			{ID: "a1", Name: "cn@icloud.com", Region: "cn", Default: true, Enabled: false, LibrarySync: true, State: client.AccountActive},
		}
		sv.Sync = &client.LibrarySync{Enabled: true, IntervalMinutes: 15, Accounts: []client.LibrarySyncAccount{
			{AccountID: "a1", Name: "cn@icloud.com", Region: "cn", Enabled: false, AnchorSize: 42, LastPollAt: &at},
		}}
		a.Store.Config.Values = map[string]any{"library_sync": map[string]any{"enabled": true, "interval_minutes": 15}}
		a.Sync()

		tt := stillTester(a.View, 1280, 900)
		defer tt.Close()
		tt.Frame()
		lbl := accountLabel(sv.Accounts[0])
		btnLbl := locales.AccountStartOverFor(lbl)
		if btn, ok := tt.AccessByRole(ui.RoleButton, btnLbl); !tt.HasText(lbl) || !ok || !btn.Disabled {
			t.Fatalf("disabled sole account Start over = (%+v, ok=%v), want visible+disabled", btn, ok)
		}
		sv.Accounts[0].Enabled = true
		a.flushStoreDelta(store.DirtyDelta{Domains: store.DirtyServer})
		tt.Frame()
		if btn, ok := tt.AccessByRole(ui.RoleButton, btnLbl); !ok || btn.Disabled {
			t.Fatalf("re-enabled Start over = (%+v, ok=%v), want enabled", btn, ok)
		}
		// Multi-account: locked sibling disables only its own Start over.
		sv.Accounts = append(sv.Accounts, client.Account{ID: "a2", Name: "locked@icloud.com", Region: "jp", Position: 1, Enabled: true, Locked: true, LibrarySync: true, State: client.AccountActive})
		sv.Sync.Accounts = []client.LibrarySyncAccount{
			{AccountID: "a1", Name: "cn@icloud.com", Region: "cn", Enabled: true, AnchorSize: 42, LastPollAt: &at},
			{AccountID: "a2", Name: "locked@icloud.com", Region: "jp", Enabled: true, AnchorSize: 20, LastPollAt: &at},
		}
		a.flushStoreDelta(store.DirtyDelta{Domains: store.DirtyServer})
		tt.Frame()
		okBtn, _ := tt.AccessByRole(ui.RoleButton, btnLbl)
		lockedBtn, found := tt.AccessByRole(ui.RoleButton, locales.AccountStartOverFor(accountLabel(sv.Accounts[1])))
		if okBtn.Disabled || !found || !lockedBtn.Disabled {
			t.Fatalf("multi-account Start over: ok.Disabled=%v locked=(found=%v dis=%v)", okBtn.Disabled, found, lockedBtn.Disabled)
		}
	})

	t.Run("status board and nav reflect active account issues and dot tooltips", func(t *testing.T) {
		a, _ := newTestApp(remoteSettings())
		a.GoSettings("status")
		sv := &a.Store.Server
		sv.Read = time.Now()
		sv.Health = &client.Health{Status: "ok"}
		sv.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: true, LoginSupported: true, Regions: []string{"us", "jp"}}
		sv.Accounts = []client.Account{
			{ID: "a1", Name: "a@icloud.com", Region: "us", Default: true, Enabled: true, State: client.AccountActive},
			{ID: "a2", Name: "b@icloud.com", Region: "jp", Position: 1, Enabled: false, DeviceLimitReached: true, State: client.AccountActive},
		}
		a.Store.Conn.Phase = client.Live
		a.Sync()
		tt := stillTester(a.View, 1280, 800)
		defer tt.Close()
		tt.Frame()
		if ic, _ := a.navMark("account"); ic != nil || !tt.HasText(locales.StatusAllGood()) {
			t.Fatalf("disabled issue should stay quiet: nav=%v texts=%q", ic, tt.Texts())
		}
		// Enabling a2 surfaces warning on navMark, healthCard, and Account card dot live.
		sv.Accounts[1].Enabled = true
		a.flushStoreDelta(store.DirtyDelta{Domains: store.DirtyServer})
		tt.Frame()
		if ic, col := a.navMark("account"); ic != icWarn || col != adaptiveInk.Warn || !tt.HasText(locales.StatusNeedsLook()) {
			t.Fatalf("active DeviceLimitReached missed warning: nav=(%v,%v) texts=%q", ic, col, tt.Texts())
		}
		lbl, ok := tt.Find(accountLabel(sv.Accounts[1]))
		if !ok {
			t.Fatal("account card missing a2")
		}
		tt.MoveTo(ui.Point{X: lbl.X - 9, Y: lbl.Y + lbl.H/2})
		tt.Advance(700 * time.Millisecond)
		if tip, ok := tt.AccessByRole(ui.RoleTooltip, ""); !ok || tip.Name != locales.AccountStatusDeviceLimit() {
			t.Fatalf("account card dot tooltip = %q (ok=%v), want %q", tip.Name, ok, locales.AccountStatusDeviceLimit())
		}
	})

	t.Run("reauth, cancel sign-in, and row relogin clean staged login and device reopen", func(t *testing.T) {
		a, tt := accountsSettings([]client.Account{
			{ID: "a1", Name: "a@icloud.com", Region: "us", Default: true, Enabled: true, NeedsLogin: true, State: client.AccountActive},
		})
		defer tt.Close()
		a.Store.DeviceSlots = store.DeviceSlotsState{Open: true, AccountID: "a1", Label: "a@icloud.com · US", AppleID: "a@icloud.com", ReauthRequired: true, Err: "expired"}
		a.set.Login.EnsureSignals()
		a.set.Login.Pass, a.set.Login.Code, a.set.Login.Sent = "old-pass", "123456", true
		a.Store.Login.Err, a.Store.Login.Code = "old err", "bad"
		a.Sync()
		tt.Frame()

		if err := tt.Click(locales.AccountReauthAction()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !a.Store.DeviceSlots.ReopenAfterLogin || a.set.Login.User != "a@icloud.com" || a.set.Login.Pass != "" || a.set.Login.Code != "" || a.Store.Login.Err != "" {
			t.Fatalf("reauth kept stale state: slots=%+v form=%+v login=%+v", a.Store.DeviceSlots, a.set.Login, a.Store.Login)
		}
		if err := tt.Click(locales.AccountCancelSignIn()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.Store.DeviceSlots.ReopenAfterLogin || a.Store.DeviceSlots.AccountID != "" {
			t.Fatalf("Cancel sign-in left armed DeviceSlots: %+v", a.Store.DeviceSlots)
		}
		// Row-level Log in again also clears stale pass/code/err.
		a.set.Login.Pass, a.set.Login.Code, a.Store.Login.Err = "stale", "999999", "err"
		a.Sync()
		tt.Frame()
		if err := tt.Click(locales.AccountLogInAgainLabel("a@icloud.com · United States")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.set.Login.User != "a@icloud.com" || a.set.Login.Pass != "" || a.set.Login.Code != "" || a.Store.Login.Err != "" {
			t.Fatalf("row relogin kept stale state: form=%+v login=%+v", a.set.Login, a.Store.Login)
		}
	})
}
