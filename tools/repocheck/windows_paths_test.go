package repocheck

import (
	"encoding/json"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// changed-paths and the native runner share the keys of this manifest.
// Discover production boundaries independently of test names and file suffixes.
func TestWindowsTestCoverage(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	data, err := os.ReadFile(filepath.Join(root, ".github", "scripts", "windows-tests.json"))
	if err != nil {
		t.Fatal(err)
	}
	var plan map[string]json.RawMessage
	if err := json.Unmarshal(data, &plan); err != nil {
		t.Fatal(err)
	}
	win := build.Default
	win.GOOS, win.GOARCH, win.CgoEnabled = "windows", "amd64", false
	linux := win
	linux.GOOS = "linux"
	tested := make(map[string]bool)
	missing := make(map[string]string)

	// The no-overwrite installer must re-check absence before any retry.
	// Its one-shot fallback cannot use the overwrite/retry primitive.
	allowed := map[string]int{"rename.go:renameReplaceWith": 1, "flac_migrate.go:installFileNoOverwrite": 1}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".claude", "node_modules", "vendor", "testdata":
				return fs.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".go") {
			return nil
		}
		dir := filepath.Dir(path)
		rel, err := filepath.Rel(root, dir)
		if err != nil {
			return err
		}
		pkg := filepath.ToSlash(rel)
		active, err := win.MatchFile(dir, name)
		if err != nil {
			return err
		}
		if strings.HasSuffix(name, "_test.go") {
			tested[pkg] = tested[pkg] || active
			return nil
		}
		other, err := linux.MatchFile(dir, name)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		boundary, replacements := windowsOperations(f)
		// Keep architecture-specific Windows files visible even when
		// the current native runner cannot build that architecture.
		if (active && !other) || strings.Contains(name, "_windows_") || boundary {
			if _, ok := plan[pkg]; !ok {
				missing[pkg] = name
			}
		}
		if pkg == "internal/media" {
			for _, fn := range replacements {
				key := name + ":" + fn
				allowed[key]--
				if allowed[key] < 0 {
					t.Errorf("%s: raw replacement in %s bypasses cancellation, use replaceFile(ctx, ...)", pkg, key)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for key, remaining := range allowed {
		if remaining > 0 {
			t.Errorf("remove the unused raw replacement exception for internal/media/%s", key)
		}
	}
	for pkg, file := range missing {
		t.Errorf("%s/%s: add %s to .github/scripts/windows-tests.json to run native tests for shared files", pkg, file, pkg)
	}
	for pkg := range plan {
		if !tested[pkg] {
			t.Errorf("%s: no Windows test files for this windows-tests.json entry", pkg)
		}
	}
}

// Inspect function values as well as calls: os.Rename passed to another
// function can bypass cancellation just as easily as a direct call.
func windowsOperations(f *ast.File) (boundary bool, replacements []string) {
	imports := map[string]string{}
	var usesRoot bool
	var methodRenames []string
	for _, imp := range f.Imports {
		path, _ := strconv.Unquote(imp.Path.Value)
		if path == "golang.org/x/sys/windows" || strings.HasPrefix(path, "golang.org/x/sys/windows/") {
			boundary = true
		}
		switch path {
		case "os", "syscall", "golang.org/x/sys/windows", "golang.org/x/sys/unix", "amdl/internal/media":
			name := filepath.Base(path)
			if imp.Name != nil {
				name = imp.Name.Name
			}
			imports[name] = path
		}
	}
	for _, decl := range f.Decls {
		fn := "<package>"
		if d, ok := decl.(*ast.FuncDecl); ok {
			fn = d.Name.Name
			// Explicit Cancel methods and Cancel… entry points taking a
			// job ID or context. Local context.CancelFunc calls are ubiquitous.
			if fn == "Cancel" || (strings.HasPrefix(fn, "Cancel") && d.Type.Params.NumFields() > 0) {
				boundary = true
			}
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			var pkg, op string
			switch expr := n.(type) {
			case *ast.SelectorExpr:
				op = expr.Sel.Name
				if id, ok := expr.X.(*ast.Ident); ok {
					pkg = imports[id.Name]
				}
				if pkg == "" && op == "Rename" {
					methodRenames = append(methodRenames, fn)
				}
			case *ast.Ident:
				pkg, op = imports["."], expr.Name
			default:
				return true
			}
			if pkg == "" {
				return true
			}
			switch op {
			case "Root", "OpenRoot":
				if pkg == "os" {
					usesRoot = true
				}
			case "Rename", "Renameat", "Renameat2", "MoveFile", "MoveFileEx", "ReplaceFile":
				boundary = true
				replacements = append(replacements, fn)
			case "Flock", "FcntlFlock", "LockFile", "LockFileEx", "UnlockFileEx", "LockOutputPath", "EXDEV":
				boundary = true
			}
			return false
		})
	}
	// Root.Rename is a method, so its receiver is not the os import.
	// Limit this conservative match to files that use os.Root or os.OpenRoot.
	if usesRoot && len(methodRenames) > 0 {
		boundary = true
		replacements = append(replacements, methodRenames...)
	}
	return boundary, replacements
}

func TestWindowsOperationDiscovery(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		source                string
		boundary, replacement bool
	}{
		{`import files "os"; var move = files.Rename`, true, true},
		{`import fs "os"; func save(dir string) { root, _ := fs.OpenRoot(dir); _ = root.Rename("a", "b") }`, true, true},
		{`import "os"; func move(dir *os.Root) { _ = dir.Rename }`, true, true},
		{`import "os"; var move = (*os.Root).Rename`, true, true},
		{`import . "os"; func save() { _ = Rename("a", "b") }`, true, true},
		{`import sys "golang.org/x/sys/windows"; var move = sys.MoveFileEx`, true, true},
		{`import u "golang.org/x/sys/unix"; var lock = u.Flock`, true, false},
		{`import "amdl/internal/media"; var acquire = media.LockOutputPath`, true, false},
		{`import "syscall"; const cross = syscall.EXDEV`, true, false},
		{`func CancelTransfer(id string) {}`, true, false},
		{`import "context"; var release context.CancelFunc // os.Rename(a, b)`, false, false},
		{`import other "example.org/other"; var str = "os.Rename"; var label = other.Rename`, false, false},
	} {
		f, err := parser.ParseFile(token.NewFileSet(), "shared.go", "package example\n"+tc.source, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		boundary, replacements := windowsOperations(f)
		if boundary != tc.boundary || (len(replacements) > 0) != tc.replacement {
			t.Errorf("%s: got boundary=%v, replacements=%v", tc.source, boundary, replacements)
		}
	}
}
