package repocheck

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"amdl/internal/hookpreset"
	"amdl/internal/outputrule"
)

// TestHookPresetGridBalanceAndParity keeps the backend hook-preset catalog
// (internal/hookpreset) aligned with both consuming UI surfaces (apps/desktop
// and apps/console):
//   - Both apps/desktop and apps/console use the same preset kinds and the
//     same presetGridCols(n) mapping for n = 0..12.
//   - Every non-singleton preset group in hookpreset.Presets() lays out without
//     an orphan trailing item (count%cols != 1, e.g. 2+2 instead of 3+1).
func TestHookPresetGridBalanceAndParity(t *testing.T) {
	t.Parallel()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatalf("node is needed to evaluate apps/console presetGridCols: %v", err)
	}

	// Read console's presetGridCols(0..12) and PRESET_KINDS directly via Node.
	script := `import(require("node:url").pathToFileURL(process.argv[1]).href).then(m => {
		const cols = Array.from({length: 13}, (_, i) => m.presetGridCols(i)).join(',');
		const kinds = m.PRESET_KINDS.map(k => k.id).join(',');
		console.log(cols + '\n' + kinds);
	})`
	jsPath := filepath.Join(root, "apps", "console", "static", "js", "lib", "hook-presets.js")
	out, err := exec.Command("node", "--input-type=commonjs", "-e", script, jsPath).Output()
	if err != nil {
		t.Fatalf("node hook-presets.js: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(out), "\r\n", "\n")), "\n")
	if len(lines) != 2 {
		t.Fatalf("unexpected node output: %q", string(out))
	}
	var consoleCols []int
	for _, s := range strings.Split(lines[0], ",") {
		v, err := strconv.Atoi(s)
		if err != nil {
			t.Fatalf("parse console col %q: %v", s, err)
		}
		consoleCols = append(consoleCols, v)
	}
	consoleKinds := strings.Split(lines[1], ",")

	// Evaluate desktop's presetGridCols from apps/desktop/internal/ui/ruleshooks/hooks.go
	// by checking both its exact switch cases and running the desktop unit test.
	desktopSrc, err := os.ReadFile(filepath.Join(root, "apps", "desktop", "internal", "ui", "ruleshooks", "hooks.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range consoleKinds {
		if !strings.Contains(string(desktopSrc), `"`+kind+`"`) {
			t.Errorf("apps/desktop/internal/ui/ruleshooks/hooks.go does not handle preset kind %q listed in console PRESET_KINDS", kind)
		}
	}
	// Verify desktop's presetGridCols matches console's for n = 0..12.
	desktopCols := desktopPresetGridCols(t, string(desktopSrc))
	for n := range 13 {
		if desktopCols(n) != consoleCols[n] {
			t.Errorf("presetGridCols(%d): desktop=%d console=%d; keep apps/desktop and apps/console balanced-grid rules identical", n, desktopCols(n), consoleCols[n])
		}
	}

	// Verify every live group in internal/hookpreset.All is known and balanced.
	knownKind := map[string]bool{}
	for _, k := range consoleKinds {
		knownKind[k] = true
	}
	counts := map[string]int{}
	for _, p := range hookpreset.All {
		kind := string(p.Kind)
		if !knownKind[kind] {
			t.Errorf("hookpreset %q has kind %q which is missing from console PRESET_KINDS %v", p.ID, kind, consoleKinds)
		}
		counts[kind]++
	}
	for kind, n := range counts {
		if n >= len(consoleCols) {
			t.Fatalf("preset group %q has %d items; extend parity range above %d", kind, n, len(consoleCols)-1)
		}
		cols := consoleCols[n]
		if cols < 1 || cols > 3 {
			t.Errorf("preset group %q (%d items) got cols=%d, want 1..3", kind, n, cols)
		}
		if n > 1 && n%cols == 1 {
			t.Errorf("preset group %q has %d items in %d columns, leaving a lone trailing orphan item; adjust presetGridCols in apps/desktop and apps/console", kind, n, cols)
		}
	}
}

var desktopGridColsRE = regexp.MustCompile(`(?s)func presetGridCols\(n int\) int \{.*?case n <= 1:\s*return (\d+)\s*case n == 2 \|\| n == 4:\s*return (\d+)\s*default:\s*return (\d+)\s*\}`)

func desktopPresetGridCols(t *testing.T, src string) func(int) int {
	t.Helper()
	m := desktopGridColsRE.FindStringSubmatch(src)
	if m == nil {
		t.Fatal("apps/desktop/internal/ui/ruleshooks/hooks.go: presetGridCols signature/cases changed; update TestHookPresetGridBalanceAndParity")
	}
	c1, _ := strconv.Atoi(m[1])
	c2, _ := strconv.Atoi(m[2])
	c3, _ := strconv.Atoi(m[3])
	return func(n int) int {
		switch {
		case n <= 1:
			return c1
		case n == 2 || n == 4:
			return c2
		default:
			return c3
		}
	}
}

// Presets form a single grid. Each one can use either destination of
// the same operation, so compare the actual editor round-trip and stage,
// rather than matching a list of hardcoded processor categories.
func TestOutputRuleGridBalanceAndParity(t *testing.T) {
	t.Parallel()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	script := `import(require("node:url").pathToFileURL(process.argv[1]).href).then(m => {
        const catalog = JSON.parse(process.argv[2]);
        console.log(JSON.stringify({
            cols: Array.from({length:13},(_,n)=>m.ruleGridCols(n)),
            presets: catalog.presets.map(({document})=>{
                const draft=m.visualDraft(document,catalog.processors);
                return {actions:m.visualDocument(draft).actions,tags:draft.steps.map(m.tagStep)};
            }),
        }));
    })`
	jsPath := filepath.Join(root, "apps", "console", "static", "js", "lib", "rule-presets.js")
	presets := outputrule.Presets()
	encoded, err := json.Marshal(map[string]any{"presets": presets, "processors": outputrule.All})
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("node", "--input-type=commonjs", "-e", script, jsPath, string(encoded)).CombinedOutput()
	if err != nil {
		t.Fatalf("node rule-presets.js: %v %s", err, out)
	}
	var console struct {
		Cols    []int
		Presets []struct {
			Actions []outputrule.Action
			Tags    []bool
		}
	}
	if err = json.Unmarshal(out, &console); err != nil {
		t.Fatal(err)
	}
	if len(console.Presets) != len(presets) {
		t.Fatalf("lost presets: %d / %d", len(console.Presets), len(presets))
	}
	for i, p := range presets {
		got := console.Presets[i]
		if !reflect.DeepEqual(got.Actions, p.Document.Actions) || len(got.Tags) != len(got.Actions) {
			t.Fatalf("%s changed across editors: %+v", p.ID, got)
		}
		for j, a := range got.Actions {
			if got.Tags[j] != a.IsTag() {
				t.Errorf("different execution stage for %s action %d", p.ID, j+1)
			}
		}
	}
	hooks, err := os.ReadFile(filepath.Join(root, "apps", "desktop", "internal", "ui", "ruleshooks", "hooks.go"))
	if err != nil {
		t.Fatal(err)
	}
	desktopCols := desktopPresetGridCols(t, string(hooks))
	for n, cols := range console.Cols {
		if desktopCols(n) != cols {
			t.Errorf("ruleGridCols(%d) desktop=%d console=%d", n, desktopCols(n), cols)
		}
	}
	n := len(presets)
	if n >= len(console.Cols) {
		t.Fatal("extend grid test coverage")
	}
	if cols := console.Cols[n]; cols < 1 || cols > 3 || n > 1 && n%cols == 1 {
		t.Errorf("%d presets do not fit %d columns", n, cols)
	}
}
