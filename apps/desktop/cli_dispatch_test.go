//go:build !js

package main

import (
	"debug/buildinfo"
	"encoding/json"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
)

func TestDetectCLIInvocation(t *testing.T) {
	t.Parallel()

	envNone := func(string) string { return "" }
	envCLI := func(k string) string {
		if k == envCLIMode {
			return "1"
		}
		return ""
	}

	tests := []struct {
		name     string
		goos     string
		args     []string
		getenv   func(string) string
		wantOK   bool
		wantArgs []string
	}{
		{
			name:   "macOS bundle AMDL stays GUI",
			goos:   "darwin",
			args:   []string{"/Applications/AMDL.app/Contents/MacOS/AMDL"},
			getenv: envNone,
			wantOK: false,
		},
		{
			name:   "desktop flags stay GUI",
			goos:   "linux",
			args:   []string{"amdl-desktop", "-headless", "-shots", "/tmp/out"},
			getenv: envNone,
			wantOK: false,
		},
		{
			name:   "windows AMDL.exe without env stays GUI",
			goos:   "windows",
			args:   []string{`C:\Users\me\AppData\Local\Programs\AMDL Desktop\AMDL.exe`},
			getenv: envNone,
			wantOK: false,
		},
		{
			name:   "windows lowercase amdl.exe without env stays GUI",
			goos:   "windows",
			args:   []string{"amdl.exe"},
			getenv: envNone,
			wantOK: false,
		},
		{
			name:     "unix amdl symlink",
			goos:     "darwin",
			args:     []string{"/usr/local/bin/amdl", "version", "--fields", "client"},
			getenv:   envNone,
			wantOK:   true,
			wantArgs: []string{"version", "--fields", "client"},
		},
		{
			name:     "bare unix amdl argv0",
			goos:     "linux",
			args:     []string{"amdl"},
			getenv:   envNone,
			wantOK:   true,
			wantArgs: []string{},
		},
		{
			name:     "env AMDL_CLI=1 from windows stub",
			goos:     "windows",
			args:     []string{`C:\Users\me\AppData\Local\Programs\AMDL Desktop\AMDL.exe`, "search", "utada"},
			getenv:   envCLI,
			wantOK:   true,
			wantArgs: []string{"search", "utada"},
		},
		{
			name:     "env AMDL_CLI=1 strips redundant --cli",
			goos:     "darwin",
			args:     []string{"AMDL", "--cli", "version"},
			getenv:   envCLI,
			wantOK:   true,
			wantArgs: []string{"version"},
		},
		{
			name:     "explicit --cli flag on macOS bundle",
			goos:     "darwin",
			args:     []string{"/Applications/AMDL.app/Contents/MacOS/AMDL", "--cli", "mcp"},
			getenv:   envNone,
			wantOK:   true,
			wantArgs: []string{"mcp"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotArgs, gotOK := detectCLIInvocation(tc.goos, tc.args, tc.getenv)
			if gotOK != tc.wantOK {
				t.Fatalf("detectCLIInvocation(%s, %v) ok=%v, want %v", tc.goos, tc.args, gotOK, tc.wantOK)
			}
			if gotOK && !reflect.DeepEqual(gotArgs, tc.wantArgs) {
				t.Fatalf("detectCLIInvocation(%s, %v) args=%v, want %v", tc.goos, tc.args, gotArgs, tc.wantArgs)
			}
		})
	}
}

func TestResolveCLIExecutable(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	realBin := filepath.Join(tmp, "amdl-desktop")
	if err := os.WriteFile(realBin, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	linkBin := filepath.Join(tmp, "amdl")
	if runtime.GOOS != "windows" {
		if err := os.Symlink(realBin, linkBin); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("prefers AMDL_CLI_EXE from stub", func(t *testing.T) {
		t.Parallel()
		stub := filepath.Join(tmp, "bin", "amdl.exe")
		exe, prefix := resolveCLIExecutable("windows", "AMDL.exe", stub, func() (string, error) { return realBin, nil })
		if exe != stub || len(prefix) != 0 {
			t.Fatalf("got (%q, %v), want (%q, nil)", exe, prefix, stub)
		}
	})

	if runtime.GOOS != "windows" {
		t.Run("preserves amdl symlink path", func(t *testing.T) {
			t.Parallel()
			exe, prefix := resolveCLIExecutable("darwin", linkBin, "", func() (string, error) { return realBin, nil })
			if exe != linkBin || len(prefix) != 0 {
				t.Fatalf("got (%q, %v), want (%q, nil)", exe, prefix, linkBin)
			}
		})
	}

	t.Run("adds --cli prefix when invoked directly as desktop binary", func(t *testing.T) {
		t.Parallel()
		exe, prefix := resolveCLIExecutable("darwin", realBin, "", func() (string, error) { return realBin, nil })
		if exe != realBin || !reflect.DeepEqual(prefix, []string{cliModeFlag}) {
			t.Fatalf("got (%q, %v), want (%q, [%q])", exe, prefix, realBin, cliModeFlag)
		}
	})
}

// desktopSubprocessBuildArgs mirrors the parent `go test` build settings
// (-race, -trimpath, -cover/-covermode/-coverpkg) so building the desktop
// binary reuses the parent test's GOCACHE instead of cold-compiling MyGo and
// the full UI tree under `make cover` or `make test`, while preserving the
// parent test's instrumented package scope.
//
// Go's debug.ReadBuildInfo omits -coverpkg and `go build -cover` otherwise
// defaults to the entire module even when `go test -cover` only instrumented
// this package. Callers running cross-package coverage (such as `make cover`)
// pass canonical patterns via AMDL_TEST_COVERPKG (e.g. `amdl/...`); otherwise
// default to `.` (`amdl/apps/desktop`) to match `go test -cover ./apps/desktop`.
func desktopSubprocessBuildArgs() (args []string, coverEnabled bool) {
	args = []string{"build"}
	if desktopTestRaceEnabled {
		args = append(args, "-race")
	}
	var trimpath bool
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "-trimpath" && s.Value == "true" {
				trimpath = true
			}
		}
	}
	if trimpath {
		args = append(args, "-trimpath")
	}
	if mode := testing.CoverMode(); mode != "" {
		coverEnabled = true
		coverpkg := strings.TrimSpace(os.Getenv("AMDL_TEST_COVERPKG"))
		if coverpkg == "" {
			coverpkg = "."
		}
		args = append(args, "-cover", "-covermode="+mode, "-coverpkg="+coverpkg)
	}
	return args, coverEnabled
}

func resolveSubprocessCoverDir(t *testing.T, tmpDir string) string {
	t.Helper()
	// Prefer -test.gocoverdir over inherited GOCOVERDIR: Go 1.27 sets a temporary
	// GOCOVERDIR on the test process even when `make cover` passes -test.gocoverdir
	// for final aggregation, so inheriting GOCOVERDIR would drop subprocess counters.
	if f := flag.Lookup("test.gocoverdir"); f != nil {
		if dir := strings.TrimSpace(f.Value.String()); dir != "" {
			return dir
		}
	}
	if dir := strings.TrimSpace(os.Getenv("GOCOVERDIR")); dir != "" {
		return dir
	}
	dir := filepath.Join(tmpDir, "gocover")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func withEnvOverride(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			continue
		}
		out = append(out, entry)
	}
	return append(out, prefix+value)
}

func TestDesktopBinaryMultiCallCLI(t *testing.T) {
	if testing.Short() {
		t.Skip("skips compiling full desktop binary under -short")
	}
	t.Parallel()

	tmp := t.TempDir()
	bin := filepath.Join(tmp, "amdl-desktop")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	// Instrument the CLI subprocess too and reuse the parent test's build cache.
	args, coverEnabled := desktopSubprocessBuildArgs()
	build := exec.Command("go", append(args, "-o", bin, ".")...)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build desktop failed: %v\n%s", err, out)
	}
	if desktopTestRaceEnabled || coverEnabled {
		info, err := buildinfo.ReadFile(bin)
		if err != nil {
			t.Fatal(err)
		}
		if desktopTestRaceEnabled && !slices.Contains(info.Settings, debug.BuildSetting{Key: "-race", Value: "true"}) {
			t.Fatal("desktop CLI subprocess was built without race instrumentation")
		}
		if coverEnabled && !slices.Contains(info.Settings, debug.BuildSetting{Key: "-cover", Value: "true"}) {
			t.Fatal("desktop CLI subprocess was built without coverage instrumentation")
		}
	}

	subEnv := withEnvOverride(os.Environ(), "AMDL_URL", "http://127.0.0.1:1")
	if coverEnabled {
		subEnv = withEnvOverride(subEnv, "GOCOVERDIR", resolveSubprocessCoverDir(t, tmp))
	}

	// 1. Explicit --cli mode returns JSON version without touching GUI.
	cmd := exec.Command(bin, "--cli", "version", "--fields", "client")
	cmd.Env = subEnv
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("desktop --cli version failed: %v\n%s", err, out)
	}
	var payload map[string]any
	if err := json.Unmarshal(out, &payload); err != nil {
		t.Fatalf("expected JSON from desktop --cli version, got %q: %v", out, err)
	}
	if _, ok := payload["client"]; !ok {
		t.Fatalf("missing client field in version output: %s", out)
	}

	// 2. Direct --cli setup includes --cli in MCP args so callers never launch GUI.
	setupCmd := exec.Command(bin, "--cli", "cli", "setup")
	setupCmd.Env = subEnv
	setupOut, err := setupCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("desktop --cli cli setup failed: %v\n%s", err, setupOut)
	}
	var setupPayload struct {
		MCPJSON struct {
			Servers struct {
				AMDL struct {
					Command string   `json:"command"`
					Args    []string `json:"args"`
				} `json:"amdl"`
			} `json:"mcpServers"`
		} `json:"mcp_json"`
	}
	if err := json.Unmarshal(setupOut, &setupPayload); err != nil {
		t.Fatalf("unmarshal cli setup: %v\n%s", err, setupOut)
	}
	if len(setupPayload.MCPJSON.Servers.AMDL.Args) < 2 || setupPayload.MCPJSON.Servers.AMDL.Args[0] != "--cli" || setupPayload.MCPJSON.Servers.AMDL.Args[1] != "mcp" {
		t.Fatalf("expected [--cli mcp] in direct --cli setup, got %v", setupPayload.MCPJSON.Servers.AMDL.Args)
	}

	// 3. Symlink named "amdl" dispatches into CLI and records the symlink path.
	if runtime.GOOS != "windows" {
		link := filepath.Join(tmp, "amdl")
		if err := os.Symlink(bin, link); err != nil {
			t.Fatal(err)
		}
		linkCmd := exec.Command(link, "cli", "setup")
		linkCmd.Env = subEnv
		linkOut, err := linkCmd.CombinedOutput()
		if err != nil {
			t.Fatalf("symlink amdl cli setup failed: %v\n%s", err, linkOut)
		}
		var linkPayload struct {
			MCPJSON struct {
				Servers struct {
					AMDL struct {
						Command string   `json:"command"`
						Args    []string `json:"args"`
					} `json:"amdl"`
				} `json:"mcpServers"`
			} `json:"mcp_json"`
		}
		if err := json.Unmarshal(linkOut, &linkPayload); err != nil {
			t.Fatalf("unmarshal symlink cli setup: %v\n%s", err, linkOut)
		}
		if linkPayload.MCPJSON.Servers.AMDL.Command != link {
			t.Fatalf("symlink command=%q, want %q", linkPayload.MCPJSON.Servers.AMDL.Command, link)
		}
		if len(linkPayload.MCPJSON.Servers.AMDL.Args) == 0 || linkPayload.MCPJSON.Servers.AMDL.Args[0] != "mcp" {
			t.Fatalf("symlink args=%v, want [mcp ...]", linkPayload.MCPJSON.Servers.AMDL.Args)
		}
	}
}
