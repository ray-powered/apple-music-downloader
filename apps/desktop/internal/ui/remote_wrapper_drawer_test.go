package ui

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/testkit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

func remoteWrapperTestApp(t *testing.T, width, height, scale float32, pageMotion, configured bool) (*App, *ui.Tester) {
	t.Helper()
	a, _ := newTestApp(remoteSettings())
	a.PageMotion, a.FlatBackdrop = pageMotion, true
	a.Store.Loaded, a.Store.Conn.Phase, a.Store.Server.Read = true, client.Live, time.Now()
	a.Store.Server.Accounts = threeAccounts()[:1]
	a.Store.Config.Values = map[string]any{
		"wrapper": map[string]any{
			"enabled":                 true,
			"address":                 "",
			"token":                   "",
			"max_requests_per_second": float64(0),
		},
	}
	remote := &client.RemoteWrapperStatus{Configured: false}
	if configured {
		a.Store.Config.Values["wrapper"].(map[string]any)["address"] = "https://relay.example.com"
		remote = &client.RemoteWrapperStatus{
			Configured: true, Active: true, Ready: true,
			Address: "https://relay.example.com", Regions: []string{"us", "jp"}, ClientCount: 2,
			Limits: &client.RemoteLimits{MaxConcurrency: 8, MaxRequestsPerSecond: 10},
		}
	}
	a.Store.Server.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: true, LoginSupported: true, Remote: remote}
	a.GoSettings("account")
	if width < 600 {
		a.setMobileSettingsSection("account")
	}
	tt := ui.NewTester(a.View, width, height)
	t.Cleanup(tt.Close)
	if scale > 1 {
		tt.SetScale(scale)
	}
	for range 4 {
		tt.Frame()
	}
	return a, tt
}

func TestRemoteWrapperDrawerRevealAndLocales(t *testing.T) {
	ui.TakeTurn(t)

	for _, tc := range []struct {
		name      string
		locale    string
		width     float32
		scale     float32
		remote    *client.RemoteWrapperStatus
		minShift  float32
		maxF1Step float32
		checkTail bool
	}{
		{
			name: "desktop_1280_2x_en", locale: "en", width: 1280, scale: 2,
			remote: &client.RemoteWrapperStatus{
				Configured: true, Active: true, Ready: true,
				Address: "https://relay.example.com", Regions: []string{"us", "jp"}, ClientCount: 2,
				Limits: &client.RemoteLimits{MaxConcurrency: 8, MaxRequestsPerSecond: 10},
			},
			minShift: 50, maxF1Step: 12, checkTail: true,
		},
		{
			name: "phone_390_en", locale: "en", width: 390, scale: 1,
			remote: &client.RemoteWrapperStatus{
				Configured: true, Active: true, Ready: false, Address: "https://relay.example.com",
				Error: "dial tcp 203.0.113.10:443: i/o timeout while negotiating TLS handshake with remote wrapper endpoint",
			},
			minShift: 100, maxF1Step: 12,
		},
		{
			name: "phone_390_zh-Hans", locale: "zh-Hans", width: 390, scale: 1,
			remote: &client.RemoteWrapperStatus{
				Configured: true, Active: true, Ready: false, Address: "https://relay.example.com",
				Error: "dial tcp 203.0.113.10:443: i/o timeout while negotiating TLS handshake with remote wrapper endpoint",
			},
			minShift: 100, maxF1Step: 12,
		},
		{
			name: "phone_390_zh-Hant", locale: "zh-Hant", width: 390, scale: 1,
			remote: &client.RemoteWrapperStatus{
				Configured: true, Active: true, Ready: false, Address: "https://relay.example.com",
				Error: "dial tcp 203.0.113.10:443: i/o timeout while negotiating TLS handshake with remote wrapper endpoint",
			},
			minShift: 100, maxF1Step: 12,
		},
		{
			name: "phone_390_ja", locale: "ja", width: 390, scale: 1,
			remote: &client.RemoteWrapperStatus{
				Configured: true, Active: true, Ready: false, Address: "https://relay.example.com",
				Error: "dial tcp 203.0.113.10:443: i/o timeout while negotiating TLS handshake with remote wrapper endpoint",
			},
			minShift: 100, maxF1Step: 12,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setTestLocale(t, tc.locale)
			a, tt := remoteWrapperTestApp(t, tc.width, 1200, tc.scale, true, false)
			addrY := func() float32 { return mustFindY(t, tt, locales.FieldWrapperAddressLabel()) }
			baseY := addrY()

			// Open: Frame 0 only adds the 1px settingsChildGuide hairline (no fallback h=68 jump).
			a.Store.Server.Wrapper.Remote = tc.remote
			a.Sync()
			tt.Frame()
			f0Y := addrY()
			if jump := f0Y - baseY; jump > 1.5 {
				t.Fatalf("open Frame 0 jumped +%.2f DIP (%.2f -> %.2f)", jump, baseY, f0Y)
			}
			tt.Frame()
			f1Y := addrY()
			if step := f1Y - f0Y; step > tc.maxF1Step {
				t.Fatalf("open Frame 1 jumped +%.2f DIP (%.2f -> %.2f)", step, f0Y, f1Y)
			}

			prevY, mid, started, paused := f1Y, 0, f1Y-f0Y > 0.25, false
			for f := 2; f <= 24; f++ {
				tt.Frame()
				curY := addrY()
				if curY < prevY-0.5 {
					t.Fatalf("open moved backward at f=%d: %.2f -> %.2f", f, prevY, curY)
				}
				if curY-prevY > 0.25 {
					if tc.checkTail && paused {
						t.Fatalf("open jumped after tail pause at f=%d: %.2f -> %.2f", f, prevY, curY)
					}
					started = true
					mid++
				} else if started {
					paused = true
				}
				prevY = curY
			}
			if openY := addrY(); openY-baseY < tc.minShift || mid < 3 {
				t.Fatalf("open did not glide: base=%.2f open=%.2f mid=%d", baseY, openY, mid)
			}

			// Close: bounded monotonic collapse back to baseY and clean unmount.
			a.Store.Server.Wrapper.Remote = &client.RemoteWrapperStatus{Configured: false}
			a.Sync()
			tt.Frame()
			prevY = addrY()
			for f := 1; f <= 20; f++ {
				tt.Frame()
				curY := addrY()
				if curY > prevY+0.5 {
					t.Fatalf("close moved backward at f=%d: %.2f -> %.2f", f, prevY, curY)
				}
				prevY = curY
			}
			if abs32(prevY-baseY) > 0.5 {
				t.Fatalf("close did not settle within 20 frames: got %.2f want %.2f", prevY, baseY)
			}
			if _, mounted := tt.Find(locales.ActionClear()); mounted {
				t.Fatalf("remote-wrapper-status stayed mounted after bounded close")
			}
			assertZeroDiagnostics(t, tt, tc.name)
		})
	}
}

func TestRemoteWrapperDrawerMotionModesAndAsyncRemeasure(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	t.Run("page_motion_false_immediate", func(t *testing.T) {
		a, tt := remoteWrapperTestApp(t, 390, 1200, 1, false, false)
		addrY := func() float32 { return mustFindY(t, tt, locales.FieldWrapperAddressLabel()) }
		baseY := addrY()

		a.Store.Server.Wrapper.Remote = &client.RemoteWrapperStatus{
			Configured: true, Active: true, Ready: true, Address: "https://relay.example.com", Regions: []string{"us"},
		}
		a.Sync()
		tt.Frame()
		f0OpenY := addrY()
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
		settledOpenY := addrY()
		if abs32(f0OpenY-settledOpenY) > 0.5 || settledOpenY-baseY < 60 {
			t.Fatalf("PageMotion=false open animated: f0=%.2f settled=%.2f base=%.2f", f0OpenY, settledOpenY, baseY)
		}

		a.Store.Server.Wrapper.Remote = &client.RemoteWrapperStatus{Configured: false}
		a.Sync()
		tt.Frame()
		if got := addrY(); abs32(got-baseY) > 0.5 {
			t.Fatalf("PageMotion=false close animated: got=%.2f want=%.2f", got, baseY)
		}
		if _, mounted := tt.Find(locales.ActionClear()); mounted {
			t.Fatalf("PageMotion=false close left drawer mounted")
		}
		assertZeroDiagnostics(t, tt, "rw-page-motion-false")
	})

	t.Run("reduce_motion_mid_close_and_rapid_interrupts", func(t *testing.T) {
		a, tt := remoteWrapperTestApp(t, 1280, 1200, 1, true, false)
		addrY := func() float32 { return mustFindY(t, tt, locales.FieldWrapperAddressLabel()) }
		baseY := addrY()
		connected := &client.RemoteWrapperStatus{
			Configured: true, Active: true, Ready: true, Address: "https://relay.example.com", Regions: []string{"us"},
		}

		// Open -> settle -> mid-close reopen keeps continuous height.
		a.Store.Server.Wrapper.Remote = connected
		a.Sync()
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
		openY := addrY()

		a.Store.Server.Wrapper.Remote = &client.RemoteWrapperStatus{Configured: false}
		a.Sync()
		tt.Frame()
		tt.Frame()
		midY := addrY()
		a.Store.Server.Wrapper.Remote = connected
		a.Sync()
		tt.Frame()
		if revY := addrY(); abs32(revY-midY) > 25 {
			t.Fatalf("mid-close reopen snapped %.2f -> %.2f", midY, revY)
		}
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
		if got := addrY(); abs32(got-openY) > 0.5 {
			t.Fatalf("reopen settled at %.2f want %.2f", got, openY)
		}

		// ReduceMotion mid-close immediately unmounts and stays gone when re-enabled.
		a.Store.Server.Wrapper.Remote = &client.RemoteWrapperStatus{Configured: false}
		a.Sync()
		tt.Frame()
		tt.Frame()
		tt.SetReduceMotion(true)
		tt.Frame()
		if got := addrY(); abs32(got-baseY) > 0.5 {
			t.Fatalf("ReduceMotion mid-close did not snap: got %.2f want %.2f", got, baseY)
		}
		tt.SetReduceMotion(false)
		tt.Frame()
		if got := addrY(); abs32(got-baseY) > 0.5 {
			t.Fatalf("re-enabling motion resurrected closed drawer: got %.2f want %.2f", got, baseY)
		}
		if _, mounted := tt.Find(locales.ActionClear()); mounted {
			t.Fatalf("closed drawer stayed mounted after ReduceMotion toggle")
		}
		assertZeroDiagnostics(t, tt, "rw-reduce-motion-interrupts")
	})

	t.Run("started_open_no_bogus_expand", func(t *testing.T) {
		a, tt := remoteWrapperTestApp(t, 1280, 1200, 1, true, true)
		_ = a
		addrY := func() float32 { return mustFindY(t, tt, locales.FieldWrapperAddressLabel()) }
		initY := addrY()
		clearBtn, okClear := tt.AccessByRole(ui.RoleButton, locales.ActionClear())
		if !okClear || clearBtn.Bounds.W < 20 || clearBtn.Bounds.H < 15 {
			t.Fatalf("started-open Clear button clipped: ok=%v bounds=%+v", okClear, clearBtn.Bounds)
		}
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
		settledY := addrY()
		if abs32(settledY-initY) > 0.5 {
			t.Fatalf("started-open drawer animated from %.2f -> %.2f instead of starting open", initY, settledY)
		}
		assertZeroDiagnostics(t, tt, "rw-started-open")
	})

	t.Run("async_remeasure_glides_not_snaps", func(t *testing.T) {
		a, tt := remoteWrapperTestApp(t, 390, 1200, 1, true, true)
		addrY := func() float32 { return mustFindY(t, tt, locales.FieldWrapperAddressLabel()) }
		y1 := addrY()
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
		if settledY1 := addrY(); abs32(settledY1-y1) > 0.5 {
			t.Fatalf("phone started-open drawer was still expanding: %.2f -> %.2f", y1, settledY1)
		}

		a.Store.Server.Wrapper.Remote = &client.RemoteWrapperStatus{
			Configured: true, Active: true, Ready: false, Address: "https://relay.example.com",
			Error: "dial tcp 203.0.113.10:443: i/o timeout while negotiating TLS handshake with remote wrapper endpoint and retrying upstream",
		}
		a.Sync()
		tt.Frame()
		f0Y := addrY()
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
		y2 := addrY()
		if y2-y1 < 10 {
			t.Fatalf("async error did not grow drawer: %.2f -> %.2f", y1, y2)
		}
		if f0Y >= y2-2 {
			t.Fatalf("async height growth snapped on Frame 0: y1=%.2f f0=%.2f y2=%.2f", y1, f0Y, y2)
		}
		assertZeroDiagnostics(t, tt, "rw-async-remeasure")
	})
}

func TestRemoteWrapperDrawerSnapshotAndControlsConsistency(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	var mu sync.Mutex
	var puts []map[string]map[string]any
	cfg := map[string]any{
		"wrapper": map[string]any{
			"enabled": true, "address": "https://server-a.example.com", "token": "tok_a", "max_requests_per_second": float64(5),
		},
	}
	curRemote := &client.RemoteWrapperStatus{
		Configured: true, Active: true, Ready: true, Address: "https://server-a.example.com",
		Limits: &client.RemoteLimits{MaxConcurrency: 8, MaxRequestsPerSecond: 10},
	}
	a, run := demoOver(t, map[string]http.HandlerFunc{
		"GET /api/v1/wrapper/status": func(w http.ResponseWriter, _ *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			rc := *curRemote
			if en, ok := cfg["wrapper"].(map[string]any)["enabled"].(bool); ok && !en {
				rc.Active = false
			}
			testkit.Reply(w, http.StatusOK, client.WrapperStatus{
				Ready: true, LoggedIn: true, LoginSupported: true, Remote: &rc,
			})
		},
		"PUT /api/v1/config": func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			var body map[string]map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			for sec, patch := range body {
				dst, _ := cfg[sec].(map[string]any)
				if dst == nil {
					dst = map[string]any{}
					cfg[sec] = dst
				}
				for k, v := range patch {
					dst[k] = v
				}
			}
			puts = append(puts, body)
			testkit.Reply(w, http.StatusOK, map[string]any{"config": cfg, "persisted": true})
		},
	})
	a.PageMotion, a.FlatBackdrop = true, true
	a.GoSettings("account")
	tt := ui.NewTester(a.View, 1280, 1200)
	defer tt.Close()
	run(func() bool { return a.Store.Config.Values != nil && !a.Store.Server.Read.IsZero() })

	a.Store.Config.Values = map[string]any{
		"wrapper": map[string]any{
			"enabled": true, "address": "https://server-a.example.com", "token": "tok_a", "max_requests_per_second": float64(5),
		},
	}
	setRemote := func(r *client.RemoteWrapperStatus) {
		mu.Lock()
		curRemote = r
		mu.Unlock()
		rc := *r
		a.Store.Server.Wrapper = &client.WrapperStatus{Ready: true, LoggedIn: true, LoginSupported: true, Remote: &rc}
		a.Sync()
	}
	setRemote(&client.RemoteWrapperStatus{
		Configured: true, Active: true, Ready: true, Address: "https://server-a.example.com",
		Limits: &client.RemoteLimits{MaxConcurrency: 8, MaxRequestsPerSecond: 10},
	})
	tt.Advance(400 * time.Millisecond)
	tt.Frame()

	putCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(puts)
	}

	// Start collapsing (server reports unconfigured). Clicking Clear or toggle mid-fade must NOT emit PUTs.
	setRemote(&client.RemoteWrapperStatus{Configured: false})
	tt.Frame()
	if sw, ok := tt.AccessByRole(ui.RoleSwitch, locales.FieldWrapperEnabledLabel()); ok {
		tt.ClickAt(sw.Bounds.Center())
		tt.Frame()
	}
	if btn, ok := tt.AccessByRole(ui.RoleButton, locales.ActionClear()); ok {
		tt.ClickAt(btn.Bounds.Center())
		tt.Frame()
	}
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if got := putCount(); got != 0 {
		t.Fatalf("clicking controls during close fade emitted %d PUT(s): %v", got, puts)
	}

	// Reconnect to Server B with unlimited RPS (0): no stale Server A text, rate limit editable.
	setRemote(&client.RemoteWrapperStatus{
		Configured: true, Active: true, Ready: true, Address: "https://server-b.example.com",
		Limits: &client.RemoteLimits{MaxConcurrency: 4, MaxRequestsPerSecond: 0},
	})
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	// The editable address can retain a draft. Check the connected server's
	// status text independently of the text input value.
	_, current := tt.AccessByRole(ui.RoleText, "https://server-b.example.com")
	_, stale := tt.AccessByRole(ui.RoleText, "https://server-a.example.com")
	if !current || stale {
		t.Fatalf("reconnected snapshot wrong: texts=%q", tt.Texts())
	}
	if in, ok := tt.AccessByRole(ui.RoleTextField, locales.FieldWrapperRateLimitLabel()); !ok || in.Disabled {
		t.Fatalf("unlimited server-b rate limit field: ok=%v disabled=%v", ok, in.Disabled)
	}

	// Pause via toggle -> collapses fields & shows Paused; resume -> restores Connected.
	sw, ok := tt.AccessByRole(ui.RoleSwitch, locales.FieldWrapperEnabledLabel())
	if !ok {
		t.Fatal("missing wrapper.enabled switch")
	}
	tt.ClickAt(sw.Bounds.Center())
	run(func() bool { tt.Frame(); return putCount() == 1 && !a.Store.Config.Saving["wrapper.enabled"] })
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if !tt.HasText(locales.RemoteWrapperPaused()) {
		t.Fatalf("expected Paused status after toggling wrapper.enabled off")
	}
	if _, fieldVis := tt.AccessByRole(ui.RoleTextField, locales.FieldWrapperAddressLabel()); fieldVis {
		t.Fatalf("wrapper.address field remained visible while paused")
	}
	assertZeroDiagnostics(t, tt, "rw-snapshot-controls")
}
