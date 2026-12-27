//go:build windows

package hooks

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestExecHookWindowsStdinEnvQuotesAndSecretStrip(t *testing.T) {
	t.Setenv("amdl_catalog_media_user_token", "top-secret")
	t.Setenv("HOOK_WIN_KEPT", "yes")

	dir := t.TempDir()
	// Include a space in the output path to exercise cmd.exe /s /c quote preservation.
	outPath := filepath.Join(dir, "with space", "out.txt")
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := `findstr "^" > "` + outPath + `" && echo %AMDL_JOB_ID%:%HOOK_WIN_KEPT%:%amdl_catalog_media_user_token% >> "` + outPath + `"`
	entry := Entry{Name: "win-env", Type: "exec", Events: []string{"job_finished"}, Command: cmd}
	err := (&execRunner{}).Run(context.Background(), entry, Payload{
		Event: "job_finished",
		Job:   JobPayload{ID: "job_win_1", Status: "completed"},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	text := string(raw)
	if !strings.Contains(text, `"job_win_1"`) {
		t.Errorf("stdin JSON payload missing from output: %q", text)
	}
	if !strings.Contains(text, "job_win_1:yes:") {
		t.Errorf("expected AMDL_JOB_ID and HOOK_WIN_KEPT in output: %q", text)
	}
	if strings.Contains(text, "top-secret") {
		t.Errorf("lowercase amdl_* backend secret leaked into Windows exec hook: %q", text)
	}
}

func TestExecHookWindowsStderrTailOnFailure(t *testing.T) {
	t.Parallel()
	entry := Entry{
		Name:    "win-fail",
		Type:    "exec",
		Events:  []string{"job_finished"},
		Command: "echo hook failed reason 1>&2 && exit /b 7",
	}
	err := (&execRunner{}).Run(context.Background(), entry, Payload{Event: "job_finished"})
	if err == nil {
		t.Fatal("Run() error = nil, want exit status 7")
	}
	msg := err.Error()
	if !strings.Contains(msg, "exit status 7") || !strings.Contains(msg, "hook failed reason") {
		t.Fatalf("error = %q, want exit status 7 and stderr reason", msg)
	}
}

// The real cmd.exe hook starts a long-lived grandchild in the Job Object.
// Have it report its PID over the hook pipe before cancelling the tree.
func TestExecHookWindowsTimeoutKillsProcessTree(t *testing.T) {
	t.Parallel()
	if args := flag.Args(); len(args) == 1 && args[0] == "hook-grandchild" {
		fmt.Printf("{\"type\":\"progress\",\"current\":%d}\n", os.Getpid())
		time.Sleep(time.Minute)
		return
	}

	// Reuse the test executable so readiness doesn't depend on starting
	// PowerShell or polling for a partly written PID file.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	entry := Entry{
		Name: "win-slow", Type: "exec", Events: []string{"job_finished"}, Protocol: ProtocolJSONL,
		Command: `"` + exe + `" "-test.run=^` + t.Name() + `$" -- hook-grandchild`,
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready := make(chan uint32, 1)
	runner := &execRunner{progress: func(p ActiveRun) { ready <- uint32(p.Current) }}
	done := make(chan error, 1)
	go func() {
		done <- runner.Run(ctx, entry, Payload{Event: "job_finished"})
	}()

	var pid uint32
	select {
	case pid = <-ready:
	case err := <-done:
		t.Fatalf("hook exited before reporting a grandchild PID: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for the hook grandchild to start")
	}
	// Hold the handle across cancellation. A failed lookup or a recycled
	// PID must never count as proof that this process exited.
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil {
		t.Fatalf("open grandchild %d: %v", pid, err)
	}
	defer windows.CloseHandle(h)
	if event, err := windows.WaitForSingleObject(h, 0); err != nil || event != uint32(windows.WAIT_TIMEOUT) {
		t.Fatalf("grandchild %d not running before cancellation: wait=%d err=%v", pid, event, err)
	}

	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run() returned %v after cancel, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run() did not return promptly after cancel")
	}
	if event, err := windows.WaitForSingleObject(h, 5000); err != nil || event != windows.WAIT_OBJECT_0 {
		t.Fatalf("grandchild %d did not exit after Job Object termination: wait=%d err=%v", pid, event, err)
	}
}
