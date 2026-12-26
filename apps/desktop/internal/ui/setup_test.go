package ui

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/setup"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

func setupApp(t *testing.T, s mode.Settings, show mode.Kind, opts ...func(*setup.Deps)) (*App, *fakeActions, *ui.Tester, *[][]string, func()) {
	t.Helper()
	var queue []func()
	post := func(fn func()) { queue = append(queue, fn) }
	drain := func() {
		for len(queue) > 0 {
			fn := queue[0]
			queue = queue[1:]
			fn()
		}
	}
	a, act := newTestApp(s)
	a.Setup, _ = fakeSetup(post, opts...)
	a.OpenSetup(show)
	tt := stillTester(a.View, 1280, 800)
	return a, act, tt, nil, drain
}

func TestNativeStandaloneSetupShowsAccountAndFolderOnly(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, act, tt, _, _ := setupApp(t, mode.DefaultSettings(), mode.Standalone)
	if tt.HasText("Another machine") || tt.HasText("QEMU") || tt.HasText("Wrapper") {
		t.Fatalf("obsolete wrapper controls still shown: %q", tt.Texts())
	}
	if err := tt.Click("Start"); err != nil {
		t.Fatalf("Start click: %v", err)
	}
	if act.applied == nil || act.applied.Mode != mode.Standalone {
		t.Fatalf("applied = %+v, want standalone", act.applied)
	}
	a.Settings.Mode = mode.Standalone
	a.Store.Server.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: true, LoginSupported: true, Regions: []string{"us"}}
	a.Store.Server.Accounts = []client.Account{{ID: "a1", Name: "me@icloud.com", Region: "us", Enabled: true, State: client.AccountActive}}
	a.Sync()
	tt.Frame()
	if !tt.HasText("Open AMDL") || !tt.HasText("me@icloud.com") {
		t.Fatalf("signed-in standalone setup missing Open AMDL or account: %q", tt.Texts())
	}
	if !tt.HasText("Connect to remote AMDL server") {
		t.Fatalf("standalone setup missing subtle remote link: %q", tt.Texts())
	}
}

func TestOpenSetupEmptyDefaultsToLocalWithRemoteFootnote(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, _, tt, _, _ := setupApp(t, mode.DefaultSettings(), "")
	if a.su.Mode != mode.Standalone {
		t.Fatalf("default setup mode = %q, want standalone", a.su.Mode)
	}
	if err := tt.Click("Connect to remote AMDL server"); err != nil {
		t.Fatalf("click remote footnote: %v", err)
	}
	if a.su.Mode != mode.Remote {
		t.Fatalf("after clicking remote footnote mode = %q, want remote", a.su.Mode)
	}
}

func TestSetupRemoteWrapperCardToggle(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	s := mode.DefaultSettings()
	s.Mode = mode.Standalone
	a, _, tt, _, _ := setupApp(t, s, mode.Standalone)
	a.Store.Server.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: false, LoginSupported: true}
	a.Sync()
	tt.Frame()
	if !tt.HasText("Add remote decryption backend") {
		t.Fatalf("credentials card missing remote wrapper toggle: %q", tt.Texts())
	}
	if err := tt.Click("Add remote decryption backend"); err != nil {
		t.Fatalf("click remote wrapper toggle: %v", err)
	}
	tt.Frame()
	if !a.su.RemoteWrapperMode || !tt.HasText("Connect Remote Decryption Backend") || !tt.HasText("Sign in with Apple ID instead") {
		t.Fatalf("remote wrapper card not shown: mode=%v texts=%q", a.su.RemoteWrapperMode, tt.Texts())
	}
	if err := tt.Click("Sign in with Apple ID instead"); err != nil {
		t.Fatalf("click back to Apple ID: %v", err)
	}
	tt.Frame()
	if a.su.RemoteWrapperMode {
		t.Fatalf("expected remoteWrapperMode=false after back click")
	}
}

func TestFirstLaunchSetupShowsSignInImmediatelyWhileStarting(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, act := newTestApp(mode.DefaultSettings())
	a.OpenSetup("")
	a.Settings.Mode = mode.Standalone
	act.starting = true
	tt := stillTester(a.View, 1280, 800)

	if !a.su.First {
		t.Fatalf("expected first=true on initial empty mode")
	}
	if tt.HasText("Start") {
		t.Fatalf("first launch should not show Start button: %q", tt.Texts())
	}
	if !tt.HasText("Apple ID") || !tt.HasText("Password") || !tt.HasText("Log in") {
		t.Fatalf("first launch missing direct sign-in inputs while starting: %q", tt.Texts())
	}

	// Startup failure still surfaces immediately with Restart.
	act.starting = false
	act.startErr = "port locked"
	a.Sync()
	tt.Frame()
	if !tt.HasText("port locked") || !tt.HasText("Restart") {
		t.Fatalf("start error not shown: %q", tt.Texts())
	}

	// Existing signed-in local backend flips cleanly to Ready.
	act.startErr = ""
	a.Store.Server.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: true, LoginSupported: true, Regions: []string{"us"}}
	a.Store.Server.Accounts = []client.Account{{ID: "a1", Name: "me@icloud.com", Region: "us", Enabled: true, State: client.AccountActive}}
	a.Sync()
	tt.Frame()
	if !tt.HasText("Open AMDL") || !tt.HasText("me@icloud.com") {
		t.Fatalf("expected signed-in ready state, got: %q", tt.Texts())
	}
}

func TestSetupLocalPollsImmediatelyOnClientConnect(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/wrapper/status":
			_, _ = w.Write([]byte(`{"ready":true,"logged_in":false,"regions":[],"login_supported":true}`))
		case "/api/v1/accounts":
			_, _ = w.Write([]byte(`{"accounts":[]}`))
		case "/api/v1/health":
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/api/v1/system":
			_, _ = w.Write([]byte(`{"version":"2.3.0","jobs":{}}`))
		case "/api/v1/downloads/events":
			w.Header().Set("Content-Type", "text/event-stream")
			<-r.Context().Done()
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	th := testkit.NewThread(t)
	post := th.Post
	s := mode.DefaultSettings()
	s.Mode = mode.Standalone
	act := &fakeActions{}
	su, _ := fakeSetup(post)
	a := &App{Store: store.New(post, nil), Art: artwork.New(post), Settings: s, Act: act, Theme: "dark", Setup: su, FlatBackdrop: true}
	defer a.Store.Close()
	a.OpenSetup(mode.Standalone)
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()

	// Render once while Store.Client() is nil (embedded backend still starting).
	if a.Store.Server.Wrapper != nil {
		t.Fatalf("expected nil Wrapper before connect")
	}

	cl, err := client.New(srv.URL)
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}
	// Keep the virtual clock before the first periodic poll. A slow
	// HTTP response must not be confused with a delayed request.
	connected := a.uiCtx().Now()
	a.Store.Connect(cl)
	a.Sync()
	tt.Frame()
	th.Until(func() bool { return a.Store.Server.Wrapper != nil && a.Store.Server.Wrapper.Ready })
	if elapsed := a.uiCtx().Now().Sub(connected); elapsed >= serverEvery {
		t.Fatalf("setup waited until the periodic poll: %s", elapsed)
	}
	a.Sync()
	tt.Frame()
	if !tt.HasText("Apple ID") || !tt.HasText("Password") {
		t.Fatalf("sign-in form did not appear immediately after ready: %q", tt.Texts())
	}
}

func TestSetupSignInFooterSingleRowAndHeightSpring(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	s := mode.DefaultSettings()
	a, _ := newTestApp(s)
	a.OpenSetup("")
	a.Settings.Mode = mode.Standalone
	a.Store.Server.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: false, LoginSupported: true}

	tt := ui.NewTester(a.View, 820, 620)
	defer tt.Close()
	const step = time.Second / 60
	for range 4 {
		tt.Advance(step)
		tt.Frame()
	}

	footerY := func(middle string) float32 {
		t.Helper()
		first, ok := tt.Find("Finish later")
		if !ok || first.H <= 0 {
			t.Fatal("missing Finish later in footer")
		}
		y := first.Center().Y
		for _, label := range []string{middle, "Connect to remote AMDL server"} {
			r, ok := tt.Find(label)
			if !ok || r.H <= 0 || abs32(r.Center().Y-y) > 1 {
				t.Fatalf("footer link %q at %v, want same row as %v", label, r, first)
			}
		}
		return y
	}
	footerY("Add remote decryption backend")

	// Switch to Remote Decryption Backend: Back link moves into the same footer row.
	if err := tt.Click("Add remote decryption backend"); err != nil {
		t.Fatalf("click remote wrapper link: %v", err)
	}
	for range 24 {
		tt.Advance(step)
		tt.Frame()
	}
	const back = "Sign in with Apple ID instead"
	footerY(back)

	// Successful probe shows latency inside the Test button without expanding an error row.
	a.su.RwAddr = "https://wrapper.example.com"
	a.su.RwAddrSig.Set("https://wrapper.example.com")
	a.Store.Config.Probes = map[string]store.NetworkProbe{
		setupRemoteWrapperProbeKey: {
			Value:     "https://wrapper.example.com",
			Done:      true,
			Succeeded: true,
			LatencyMS: 38,
			Detail:    "us, jp",
		},
	}
	a.Sync()
	tt.Frame()
	if !tt.HasText("38 ms") {
		t.Fatalf("probe latency not rendered inside Test button: %q", tt.Texts())
	}
	for range 24 {
		tt.Advance(step)
		tt.Frame()
	}

	before := footerY(back)
	// Failed probe tints Test button red and expands the error line below Connect via spring.
	a.Store.Config.Probes[setupRemoteWrapperProbeKey] = store.NetworkProbe{
		Value:     "https://wrapper.example.com",
		Done:      true,
		Succeeded: false,
		Err:       "dial tcp: connection refused",
	}
	a.Sync()
	tt.Frame()
	if !tt.HasText("Failed") || !tt.HasText("dial tcp: connection refused") {
		t.Fatalf("probe failure not rendered on button and bottom slot: %q", tt.Texts())
	}
	tt.Frame()
	tt.Frame()
	mid := footerY(back)
	for range 24 {
		tt.Advance(step)
		tt.Frame()
	}

	if end := footerY(back); mid <= before || mid >= end {
		t.Fatalf("footer did not animate down for the error: %.2f -> %.2f -> %.2f", before, mid, end)
	}

	// Returning via footer link restores Apple ID sign-in cleanly.
	if err := tt.Click("Sign in with Apple ID instead"); err != nil {
		t.Fatalf("click back to Apple ID in footer: %v", err)
	}
	for range 24 {
		tt.Advance(step)
		tt.Frame()
	}
	if a.su.RemoteWrapperMode || !tt.HasText("Add remote decryption backend") {
		t.Fatalf("expected return to Apple ID sign-in, mode=%v texts=%q", a.su.RemoteWrapperMode, tt.Texts())
	}
}

func TestSetupUpgradeScreenClearTransitionsToPrefilledSignIn(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	s := mode.DefaultSettings()
	s.Mode = mode.Standalone
	a, act := newTestApp(s)
	legacy := &mode.LegacyWrapper{
		WrapperAddress:  "http://127.0.0.1:10020",
		HasWrapperToken: true,
		HasWrapperDir:   true,
		Accounts: []mode.LegacyAccount{
			{ID: "legacy-1", Name: "me@icloud.com", Region: "cn"},
			{ID: "legacy-2", Name: "us@icloud.com", Region: "us"},
		},
		PrefillEmail: "me@icloud.com",
	}

	var finishClear func(string)
	act.clearLegacyFn = func(done func(string)) {
		finishClear = done
	}

	a.OpenUpgrade(legacy)
	tt := stillTester(a.View, 1280, 800)

	// Step 1: architecture overview + what stays intact.
	for _, want := range []string{
		"Welcome to the new AMDL",
		"Music, history & settings stay intact",
		"Continue",
		"Keep current config",
	} {
		if !tt.HasText(want) {
			t.Fatalf("upgrade step 1 missing %q in %q", want, tt.Texts())
		}
	}
	if err := tt.Click("Continue"); err != nil {
		t.Fatalf("click Continue: %v", err)
	}
	tt.Frame()

	// Step 2: detected legacy items + confirm cleanup.
	for _, want := range []string{
		"Confirm legacy items to clear",
		"http://127.0.0.1:10020",
		"me@icloud.com and 1 more",
		"Back",
		"Clear legacy config and continue",
		"Keep current config",
	} {
		if !tt.HasText(want) {
			t.Fatalf("upgrade step 2 missing %q in %q", want, tt.Texts())
		}
	}

	// Clicking clear transitions to busy state; error keeps the screen open.
	if err := tt.Click("Clear legacy config and continue"); err != nil {
		t.Fatalf("click clear: %v", err)
	}
	tt.Frame()
	if act.legacyClearCalls != 1 || !tt.HasText("Clearing…") {
		t.Fatalf("expected busy clearing state, calls=%d texts=%q", act.legacyClearCalls, tt.Texts())
	}
	finishClear("permission denied")
	tt.Frame()
	if !tt.HasText("permission denied") || a.su.Upgrade == nil {
		t.Fatalf("expected inline error on failed clear: upgrade=%v texts=%q", a.su.Upgrade, tt.Texts())
	}

	// Retrying succeeds and glides directly into Apple ID sign-in with email prefilled.
	if err := tt.Click("Clear legacy config and continue"); err != nil {
		t.Fatalf("retry click clear: %v", err)
	}
	tt.Frame()
	act.starting = true
	finishClear("")
	tt.Frame()
	if a.su.Upgrade != nil || a.Screen != ScreenSetup {
		t.Fatalf("expected native sign-in on setup screen, upgrade=%v screen=%v", a.su.Upgrade, a.Screen)
	}
	if a.su.Login.User != "me@icloud.com" || a.su.Login.UserSig.Peek() != "me@icloud.com" {
		t.Fatalf("expected prefilled email me@icloud.com, got user=%q sig=%q", a.su.Login.User, a.su.Login.UserSig.Peek())
	}
	if !tt.HasText("Sign in to Apple Music") || !tt.HasText("Log in") {
		t.Fatalf("sign-in card missing after upgrade clear: %q", tt.Texts())
	}
}

func TestSetupUpgradeScreenKeepConfigSkipsToHome(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	s := mode.DefaultSettings()
	s.Mode = mode.Standalone
	a, act := newTestApp(s)
	a.OpenUpgrade(&mode.LegacyWrapper{
		WrapperAddress: "http://127.0.0.1:10020",
	})
	tt := stillTester(a.View, 1280, 800)

	if err := tt.Click("Keep current config"); err != nil {
		t.Fatalf("click keep: %v", err)
	}
	tt.Frame()
	if act.legacySkipCalls != 1 || a.su.Upgrade != nil || a.Screen != ScreenHome {
		t.Fatalf("keep did not dismiss to home: skips=%d upgrade=%v screen=%v", act.legacySkipCalls, a.su.Upgrade, a.Screen)
	}
}

func TestConnectionSettingsSyncAfterSetupAndCancel(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, act := newTestApp(mode.Settings{Mode: mode.Standalone})
	a.Act = applyingActions{fakeActions: act, app: a}
	a.Setup = setup.New(func(fn func()) { fn() }, setup.Deps{})
	a.GoSettings("connection")
	tt := stillTester(a.View, 1280, 800)
	defer tt.Close()
	tt.Frame()

	applyRemote := func(addr string) {
		t.Helper()
		a.su.ServerAddr = addr
		a.su.ServerAddrSig.Set(addr)
		a.Setup.Server = setup.Server{
			Address: addr, State: setup.Ready,
			Reach: setup.Line{State: setup.Ready, Text: "OK"}, Account: setup.Line{State: setup.Ready, Text: "OK"},
		}
		a.SyncSetup()
		tt.Frame()
		if err := tt.Click(locales.SetupUseThisServer()); err != nil {
			t.Fatal(err)
		}
		a.GoSettings("connection")
		tt.Frame()
	}
	assertConn := func(step, wantURL string, wantApplyDis bool) ui.Point {
		t.Helper()
		in, _ := tt.AccessByRole(ui.RoleTextField, locales.SettingsServerAddress())
		apply, _ := tt.AccessByRole(ui.RoleButton, locales.ActionApply())
		if in.Value != wantURL || apply.Disabled != wantApplyDis {
			t.Fatalf("%s: input=%q applyDisabled=%v, want %q %v", step, in.Value, apply.Disabled, wantURL, wantApplyDis)
		}
		return in.Bounds.Center()
	}

	// 1. Standalone -> Remote via Setup absorbs URL and disables Apply.
	if err := tt.Click(locales.SettingsModeRemote()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	applyRemote("https://srv1.example.com")
	assertConn("standalone->remote", "https://srv1.example.com", true)

	// 2. Remote(srv1) -> Setup checks -> Remote(srv2) replaces URL and clears stale checks.
	a.set.checks = []mode.Check{{OK: true, Text: "old"}}
	a.set.testing, a.set.tested = true, "https://srv1.example.com"
	if err := tt.Click(locales.SettingsSetupChecks()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	applyRemote("https://srv2.example.com")
	inCenter := assertConn("remote switch", "https://srv2.example.com", true)
	if len(a.set.checks) != 0 || a.set.testing {
		t.Fatalf("stale test kept after switch: checks=%v testing=%v", a.set.checks, a.set.testing)
	}

	// 3. Editing URL invalidates in-flight test, and Escape from Setup preserves unsaved draft.
	a.set.testing, a.set.tested = true, "https://srv2.example.com"
	tt.ClickAt(inCenter)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("https://draft.example.com")
	tt.Frame()
	if a.set.testing || a.set.tested != "" {
		t.Fatalf("edit kept in-flight test: testing=%v tested=%q", a.set.testing, a.set.tested)
	}
	if err := tt.Click(locales.SidebarThisComputer()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	assertConn("escape preserves draft", "https://draft.example.com", false)

	// 4. Genuine switch to Standalone and back to srv2 drops the abandoned draft.
	if err := tt.Click(locales.SidebarThisComputer()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(locales.ActionStart()); err != nil {
		t.Fatal(err)
	}
	a.OpenSetup(mode.Remote)
	tt.Frame()
	applyRemote("https://srv2.example.com")
	assertConn("abandoned draft dropped", "https://srv2.example.com", true)
}
