package server

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"amdl/internal/config"
)

// setListen points server.listen in the config at path to addr.
func setListen(t *testing.T, path, addr string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := strings.Replace(string(raw), `listen: "127.0.0.1:0"`, `listen: "`+addr+`"`, 1)
	if out == string(raw) {
		t.Fatalf("no server.listen to replace in %s", path)
	}
	if err := os.WriteFile(path, []byte(out), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Keep the port reserved between runs. Shutdown must unblock Accept, but
// only the test closes the socket, after the final server has stopped.
type restartListener struct{ *net.TCPListener }

func (l restartListener) Close() error { return l.SetDeadline(time.Now()) }

// POST /system/restart stops Run with ErrRestart; running it again, as amdl
// serve does, applies a restart key saved before, on the same address, and
// repeated restarts leave no goroutines behind.
func TestRestartAppliesSavedRestartKeys(t *testing.T) {
	opts := newRunEnv(t, "")
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	opts.Listener = restartListener{ln}
	addr := ln.Addr().String()
	setListen(t, opts.ConfigPath, addr)
	base := "http://" + addr
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 10 * time.Second}

	run := func() <-chan error {
		t.Helper()
		if err := ln.SetDeadline(time.Time{}); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		ctx := t.Context()
		go func() {
			defer close(done)
			done <- Run(ctx, opts)
		}()
		t.Cleanup(func() {
			// A failed assertion cancels t.Context before temp files go away.
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Error("Run did not stop during cleanup")
			}
		})
		// The socket is already listening, so the probe can connect before
		// Serve starts accepting requests.
		resp, err := client.Get(base + "/api/v1/health")
		if err != nil {
			select {
			case runErr := <-done:
				t.Fatalf("Run exited during startup: %v", runErr)
			default:
				t.Fatal(err)
			}
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /health = %s", resp.Status)
		}
		return done
	}
	restart := func(done <-chan error) {
		t.Helper()
		resp, err := client.Post(base+"/api/v1/system/restart", "application/json", nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("POST /system/restart = %d", resp.StatusCode)
		}
		select {
		case err := <-done:
			if !errors.Is(err, ErrRestart) {
				t.Fatalf("Run() = %v, want ErrRestart", err)
			}
		case <-time.After(60 * time.Second):
			t.Fatal("Run did not return after the restart request")
		}
	}
	bufferSize := func() int {
		t.Helper()
		resp, err := client.Get(base + "/api/v1/system")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /system = %s", resp.Status)
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read GET /system: %v", err)
		}
		var s struct {
			Startup struct {
				Listen        string `json:"listen"`
				LogBufferSize int    `json:"log_buffer_size"`
			} `json:"startup"`
			PendingRestart []string `json:"pending_restart"`
		}
		if err := json.Unmarshal(body, &s); err != nil {
			if syntax, ok := errors.AsType[*json.SyntaxError](err); ok {
				t.Fatalf("GET /system (%s) at byte %d of %d: %v", resp.Header.Get("Content-Type"), syntax.Offset, len(body), err)
			}
			t.Fatalf("decode GET /system: %v", err)
		}
		if s.Startup.Listen != addr {
			t.Fatalf("configured listen address = %q, want %q", s.Startup.Listen, addr)
		}
		return s.Startup.LogBufferSize
	}

	done := run()
	before := runtime.NumGoroutine()
	req, err := http.NewRequest(http.MethodPut, base+"/api/v1/config", strings.NewReader(`{"logging":{"buffer_size":321}}`))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || bufferSize() != config.Default().Logging.BufferSize {
		t.Fatalf("PUT = %d; the running buffer size must wait for the restart", resp.StatusCode)
	}
	restart(done)
	done = run()
	if got := bufferSize(); got != 321 {
		t.Fatalf("log_buffer_size after the restart = %d, want 321", got)
	}
	for range 2 {
		restart(done)
		done = run()
	}
	deadline := time.Now().Add(10 * time.Second)
	for runtime.NumGoroutine() > before+5 && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before+5 {
		t.Fatalf("goroutines grew from %d to %d over three restarts", before, after)
	}
	// End the last run through the same path.
	restart(done)
}
