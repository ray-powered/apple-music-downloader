package repocheck

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

type desktopUIGoFile struct {
	rel  string // slash-separated path relative to apps/desktop/internal/ui
	path string // filesystem path to parse
}

// walkDesktopUIGoFiles recursively collects non-test Go source files under
// apps/desktop/internal/ui (including extracted subpackages), skipping non-Go
// asset and fixture directories (fonts/, testdata/).
func walkDesktopUIGoFiles(t *testing.T, uiDir string) []desktopUIGoFile {
	t.Helper()
	var files []desktopUIGoFile
	err := filepath.WalkDir(uiDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != uiDir {
				switch d.Name() {
				case "fonts", "testdata":
					return fs.SkipDir
				}
			}
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(uiDir, path)
		if err != nil {
			return err
		}
		files = append(files, desktopUIGoFile{
			rel:  filepath.ToSlash(rel),
			path: path,
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", uiDir, err)
	}
	return files
}

func matchesOnlyFile(only map[string]bool, rel string) bool {
	if len(only) == 0 {
		return true
	}
	return only[rel] || only[filepath.Base(rel)]
}

func TestWalkDesktopUIGoFilesRecursesAndSkipsAssets(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, rel := range []string{
		"model.go",
		"model_test.go",
		"spatial/canvas.go",
		"spatial/canvas_test.go",
		"fonts/ignored.go",
		"testdata/fixture.go",
	} {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("package x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := walkDesktopUIGoFiles(t, root)
	var rels []string
	for _, f := range got {
		rels = append(rels, f.rel)
	}
	want := []string{"model.go", "spatial/canvas.go"}
	if strings.Join(rels, ",") != strings.Join(want, ",") {
		t.Fatalf("walkDesktopUIGoFiles = %v, want %v", rels, want)
	}
}

// Structural AST gate for apps/desktop transition coverage: ensures every
// navigation flight source prefix used in apps/desktop/internal/ui is listed
// in transitionGateCoveredPrefixes of transition_gate_test.go.

var flightPrefixPattern = regexp.MustCompile(`^[a-z]+:$`)

// TestDesktopOpeningFromSourcesCoveredByTransitionGate scans every non-test
// file in apps/desktop/internal/ui for flight source prefixes ("hero:",
// "hit:", "lib:", "now:", "row:", "song:", "wall:", etc.) used with
// openingFrom/flySource/from constructors and ensures every prefix is listed
// in transitionGateCoveredPrefixes of transition_gate_test.go.
func TestDesktopOpeningFromSourcesCoveredByTransitionGate(t *testing.T) {
	t.Parallel()
	uiDir := filepath.Join("..", "..", "apps", "desktop", "internal", "ui")
	files := walkDesktopUIGoFiles(t, uiDir)

	found := map[string]string{}
	fset := token.NewFileSet()
	for _, file := range files {
		name := file.rel
		path := file.path
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			var callee string
			switch fn := call.Fun.(type) {
			case *ast.SelectorExpr:
				callee = fn.Sel.Name
			case *ast.Ident:
				callee = fn.Name
			}
			switch callee {
			case "openingFrom", "flySource", "flySourceCover", "flySourceCoverShown", "flySourceCard", "flySourceText", "flySourceBadge":
				for _, arg := range call.Args {
					collectFlightPrefixes(arg, name, found)
				}
			}
			return true
		})
		// Also inspect dedicated *From helper functions (heroFrom, appleFrom, hitFrom, recordFrom).
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil || !strings.HasSuffix(fd.Name.Name, "From") || fd.Name.Name == "growsFrom" || fd.Name.Name == "partsFrom" || fd.Name.Name == "openingFrom" {
				continue
			}
			collectFlightPrefixes(fd.Body, name, found)
		}
	}
	if len(found) == 0 {
		t.Fatal("found no flight source prefixes in apps/desktop/internal/ui; AST scan is broken")
	}

	gatePath := filepath.Join(uiDir, "transition_gate_test.go")
	gateFile, err := parser.ParseFile(fset, gatePath, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", gatePath, err)
	}
	covered := map[string]bool{}
	ast.Inspect(gateFile, func(n ast.Node) bool {
		vs, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		for i, id := range vs.Names {
			if id.Name != "transitionGateCoveredPrefixes" || i >= len(vs.Values) {
				continue
			}
			cl, ok := vs.Values[i].(*ast.CompositeLit)
			if !ok {
				continue
			}
			for _, elt := range cl.Elts {
				if lit, ok := elt.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if v, err := strconv.Unquote(lit.Value); err == nil {
						covered[v] = true
					}
				}
			}
		}
		return true
	})
	if len(covered) == 0 {
		t.Fatalf("transitionGateCoveredPrefixes missing or empty in %s", gatePath)
	}

	var prefixes []string
	for p := range found {
		prefixes = append(prefixes, p)
	}
	sort.Strings(prefixes)
	for _, p := range prefixes {
		if !covered[p] {
			t.Errorf("flight source prefix %q (in apps/desktop/internal/ui/%s) is not covered by transitionGateCoveredPrefixes in transition_gate_test.go", p, found[p])
		}
	}
}

func collectFlightPrefixes(node ast.Node, file string, out map[string]string) {
	ast.Inspect(node, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		v, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		if flightPrefixPattern.MatchString(v) {
			if _, exists := out[v]; !exists {
				out[v] = file
			}
		}
		return true
	})
}

// TestDesktopDialogsAndBlurBandingGate is a lightweight zero-render CI gate
// preventing recurring 8-bit banding regressions in desktop UI:
//  1. Opening modal dialogs directly via ui.Dialog / ui.DialogBase / ui.DialogFor
//     / ui.Sheet instead of App.dialogBase (which attaches float wallpaperGlass
//     compositing and a float32 dithered panel shadow).
//  2. Calling BackdropBlur in desktop UI code (runs on an 8-bit intermediate FBO
//     and collapses slow dark wallpaper gradients into visible Mach bands).
//  3. Using large-blur native style.BoxShadow (Blur >= 36 DIP) or non-zero
//     widgets.Cover.Shadow in desktop UI (undithered 8-bit hardware alpha
//     blending produces concentric Mach rings over dark smooth backdrops; use
//     widgets.BackdropShadow or widgets.ShowSoftShadow instead).
func TestDesktopDialogsAndBlurBandingGate(t *testing.T) {
	t.Parallel()
	uiDir := filepath.Join("..", "..", "apps", "desktop", "internal", "ui")
	files := walkDesktopUIGoFiles(t, uiDir)

	fset := token.NewFileSet()
	for _, file := range files {
		name := file.rel
		path := file.path
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.CallExpr:
				sel, ok := node.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pos := fset.Position(node.Pos())
				if sel.Sel.Name == "BackdropBlur" {
					t.Errorf("%s:%d calls BackdropBlur (8-bit FBO causes wallpaper Mach banding; use wallpaperBlur16Shader or wallpaperGlass)", name, pos.Line)
				}
				if name != "scroll.go" {
					if id, ok := sel.X.(*ast.Ident); ok && id.Name == "ui" {
						switch sel.Sel.Name {
						case "Dialog", "DialogBase", "DialogFor", "Sheet":
							t.Errorf("%s:%d calls ui.%s directly; use a.dialogBase so modal scrims and panels composite in float over wallpaper themes", name, pos.Line, sel.Sel.Name)
						}
					}
					if sel.Sel.Name == "dialogBase" && len(node.Args) >= 2 {
						if fnLit, ok := node.Args[1].(*ast.FuncLit); ok && fnLit.Type.Params != nil && len(fnLit.Type.Params.List) >= 1 {
							var panelName string
							var params []string
							for _, field := range fnLit.Type.Params.List {
								for _, pname := range field.Names {
									params = append(params, pname.Name)
								}
							}
							if len(params) >= 2 && params[1] != "_" {
								panelName = params[1]
							}
							if panelName != "" {
								ast.Inspect(fnLit.Body, func(inner ast.Node) bool {
									call, ok := inner.(*ast.CallExpr)
									if !ok {
										return true
									}
									csel, ok := call.Fun.(*ast.SelectorExpr)
									if !ok {
										return true
									}
									cpos := fset.Position(call.Pos())
									if csel.Sel.Name == "glassSurface" && len(call.Args) == 1 {
										if argID, ok := call.Args[0].(*ast.Ident); ok && argID.Name == panelName {
											t.Errorf("%s:%d attaches a.glassSurface(%s) inside a.dialogBase; modal panels use opaque adaptiveInk.Dialog from dialogBase", name, cpos.Line, panelName)
										}
									}
									if csel.Sel.Name == "Style" && isChainOnIdent(csel.X, panelName) {
										for _, arg := range call.Args {
											ast.Inspect(arg, func(sub ast.Node) bool {
												bgCall, ok := sub.(*ast.CallExpr)
												if !ok {
													return true
												}
												bgSel, ok := bgCall.Fun.(*ast.SelectorExpr)
												if !ok || bgSel.Sel.Name != "Background" || len(bgCall.Args) != 1 {
													return true
												}
												if tokSel, ok := bgCall.Args[0].(*ast.SelectorExpr); ok {
													if tokX, ok := tokSel.X.(*ast.Ident); ok && tokX.Name == "adaptiveInk" && (tokSel.Sel.Name == "Raise" || tokSel.Sel.Name == "Raise2") {
														t.Errorf("%s:%d overrides modal panel background with translucent adaptiveInk.%s; inherit dialogBase's opaque adaptiveInk.Dialog", name, fset.Position(bgCall.Pos()).Line, tokSel.Sel.Name)
													}
												}
												return true
											})
										}
									}
									return true
								})
							}
						}
					}
				}
			case *ast.CompositeLit:
				sel, ok := node.Type.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pos := fset.Position(node.Pos())
				switch sel.Sel.Name {
				case "BoxShadow":
					var inset bool
					var blurExpr ast.Expr
					for _, elt := range node.Elts {
						kv, ok := elt.(*ast.KeyValueExpr)
						if !ok {
							continue
						}
						key, ok := kv.Key.(*ast.Ident)
						if !ok {
							continue
						}
						switch key.Name {
						case "Inset":
							if id, ok := kv.Value.(*ast.Ident); ok && id.Name == "true" {
								inset = true
							}
						case "Blur":
							blurExpr = kv.Value
						}
					}
					if !inset && blurExpr != nil {
						if blur, ok := numericLiteral(blurExpr); ok && blur >= 36 {
							t.Errorf("%s:%d uses large native BoxShadow (Blur=%.0f >= 36 DIP) which causes 8-bit staircase banding on dark smooth surfaces; use widgets.BackdropShadow or widgets.ShowSoftShadow", name, pos.Line, blur)
						}
					}
				case "Cover":
					for _, elt := range node.Elts {
						kv, ok := elt.(*ast.KeyValueExpr)
						if !ok {
							continue
						}
						key, ok := kv.Key.(*ast.Ident)
						if !ok || key.Name != "Shadow" {
							continue
						}
						if val, ok := numericLiteral(kv.Value); !ok || val != 0 {
							t.Errorf("%s:%d sets non-zero widgets.Cover.Shadow (uses undithered 8-bit BoxShadow); route Hero cover shadows through widgets.Backdrop.Shadow", name, pos.Line)
						}
					}
				}
			}
			return true
		})
	}
}

func isChainOnIdent(expr ast.Expr, name string) bool {
	for expr != nil {
		switch e := expr.(type) {
		case *ast.Ident:
			return e.Name == name
		case *ast.CallExpr:
			sel, ok := e.Fun.(*ast.SelectorExpr)
			if !ok {
				return false
			}
			expr = sel.X
		default:
			return false
		}
	}
	return false
}

func numericLiteral(expr ast.Expr) (float64, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || (lit.Kind != token.INT && lit.Kind != token.FLOAT) {
		return 0, false
	}
	v, err := strconv.ParseFloat(lit.Value, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func repocheckOnlyFiles() map[string]bool {
	raw := strings.TrimSpace(os.Getenv("AMDL_REPOCHECK_ONLY_FILES"))
	if raw == "" {
		return nil
	}
	out := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		if f := strings.TrimSpace(part); f != "" {
			out[f] = true
		}
	}
	return out
}

// desktopPrimitiveFiles lists the canonical UI primitive definition files
// allowed to assemble base card/banner/well/input surfaces from raw ui.Row /
// ui.Column / ui.Box elements.
var desktopPrimitiveFiles = map[string]bool{
	"uikit/primitives.go": true,
	"uikit/parts.go":      true,
	"uikit/styles.go":     true,
	"theme/theme.go":      true,
	"uikit/controls.go":   true,
	"states.go":           true,
	"scroll.go":           true,
}

// bareSurfaceRatchet caps remaining bespoke raw styled containers (ui.Row /
// ui.Column / ui.Box with Background + Radius + Padding) outside primitive
// files. Ratchet-only: new violations fail CI and lowering a file's count
// requires tightening its entry here.
var bareSurfaceRatchet = map[string]int{
	"album.go":                    1, // reactive track-row warning highlight
	"cdnopt/cdn_optimizer.go":     3, // CDN preset cards & node table (deferred while #630 parity PR edits this file)
	"detail.go":                   1, // reactive job-row warning highlight
	"flight_tune.go":              2, // dev-only -tune motion debugger HUD
	"home.go":                     1, // animated hero search/drop input shell
	"home_links.go":               1, // link tile card matching stSongCardBase
	"layout_mode.go":              1, // mobile floating Liquid Glass bottom pill dock
	"orderlist/orderlist.go":      2, // sortable dual-order list drop wells
	"panel.go":                    1, // macOS menu-bar tray popover frame
	"player/player_quality.go":    2, // cinema Liquid Glass codec popover cards
	"player/player_video_deck.go": 1, // cinema caption subtitle plate
	"queueorder.go":               1, // sortable queue drag well
	"root.go":                     1, // floating bottom pill toast
	"settings_theme.go":           1, // miniature wireframe theme card illustration
}

// magicRadiusRatchet caps remaining numeric Radius(n >= 4) literals outside
// theme.go / primitives.go / settings_controls.go. Ratchet-only: any new magic
// radius fails CI and must use theme.go tokens or primitives.go helpers.
var magicRadiusRatchet = map[string]int{
	"flight_tune.go":                 2, // dev-only -tune motion debugger HUD
	"home_tiles.go":                  1, // mini badge inside artwork tile
	"player/player_chrome.go":        4, // cinema Liquid Glass popover frame/rows
	"player/player_lyric_options.go": 1, // cinema lyric popover row
	"player/player_notch.go":         2, // macOS notch Dynamic Island cover/well
	"player/player_queue.go":         1, // cinema queue active row
	"player/player_spatial.go":       7, // Spatial 3D Liquid Glass popover/controls
	"player/player_video_deck.go":    9, // cinema floating video deck & PiP buttons
	"settings_theme.go":              1, // miniature wireframe theme preview card
}

// TestDesktopUIPrimitiveSurfaceGate enforces reusing canonical surface
// primitives (apps/desktop/internal/ui/primitives.go, settings_controls.go,
// parts.go) instead of hand-rolling raw ui.Row / ui.Column / ui.Box cards,
// notices, banners, wells, or editor boxes with Background + Radius + Padding.
func TestDesktopUIPrimitiveSurfaceGate(t *testing.T) {
	t.Parallel()
	only := repocheckOnlyFiles()
	uiDir := filepath.Join("..", "..", "apps", "desktop", "internal", "ui")
	files := walkDesktopUIGoFiles(t, uiDir)

	fset := token.NewFileSet()
	counts := map[string]int{}
	linesByFile := map[string][]int{}

	for _, file := range files {
		name := file.rel
		if desktopPrimitiveFiles[name] {
			continue
		}
		if !matchesOnlyFile(only, name) {
			continue
		}
		path := file.path
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		hits := findBareStyledContainers(fset, f)
		if len(hits) > 0 {
			counts[name] = len(hits)
			linesByFile[name] = hits
		}
	}

	for name, actual := range counts {
		allowed := bareSurfaceRatchet[name]
		if actual > allowed {
			t.Errorf(
				"%s has %d hand-rolled styled container(s) (lines %v, ratchet max %d): "+
					"do not style raw ui.Row/Column/Box with Background+Radius+Padding; "+
					"reuse canonical primitives in apps/desktop/internal/ui/primitives.go "+
					"(settingsNoticeCard, settingsNoticeRow, inlineBanner, inlineBannerColumn, insetRow, insetWell, editorBox, inputRowBox), "+
					"settings_controls.go (settingsCard, settingsGroupCard), or parts.go (card, pill, button)",
				name, actual, linesByFile[name], allowed,
			)
		}
	}

	if len(only) == 0 {
		for name, allowed := range bareSurfaceRatchet {
			actual := counts[name]
			if actual < allowed {
				t.Errorf(
					"bareSurfaceRatchet[%q] = %d, but only %d site(s) remain — tighten the ratchet in tools/repocheck/desktop_test.go",
					name, allowed, actual,
				)
			}
		}
	}
}

// TestDesktopUIRadiusTokenGate forbids introducing hardcoded numeric corner
// radii (>= 4 DIP) in desktop business UI views; use theme.go radius tokens
// (radiusCard, radiusTile, radiusMenu, radiusControl, radiusInner, radiusCover,
// radiusFull) or primitives.go helpers (iconWell, inlineBanner, settingsNoticeCard).
func TestDesktopUIRadiusTokenGate(t *testing.T) {
	t.Parallel()
	only := repocheckOnlyFiles()
	uiDir := filepath.Join("..", "..", "apps", "desktop", "internal", "ui")
	files := walkDesktopUIGoFiles(t, uiDir)

	skip := map[string]bool{
		"theme/theme.go":      true,
		"uikit/primitives.go": true,
		"uikit/controls.go":   true,
	}

	fset := token.NewFileSet()
	counts := map[string]int{}
	hitsByFile := map[string][]string{}

	for _, file := range files {
		name := file.rel
		if skip[name] {
			continue
		}
		if !matchesOnlyFile(only, name) {
			continue
		}
		path := file.path
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Radius" {
				return true
			}
			for _, arg := range call.Args {
				if v, ok := numericLiteral(arg); ok && v >= 4 {
					line := fset.Position(call.Pos()).Line
					counts[name]++
					hitsByFile[name] = append(hitsByFile[name], strconv.Itoa(line)+":"+strconv.FormatFloat(v, 'f', -1, 64))
					break
				}
			}
			return true
		})
	}

	for name, actual := range counts {
		allowed := magicRadiusRatchet[name]
		if actual > allowed {
			t.Errorf(
				"%s has %d hardcoded numeric Radius(>=4) literal(s) (%v, ratchet max %d): "+
					"use theme.go radius tokens (radiusCard/radiusTile/radiusMenu/radiusControl/radiusInner/radiusCover/radiusFull) "+
					"or primitives.go helpers (iconWell, inlineBanner, settingsNoticeCard)",
				name, actual, hitsByFile[name], allowed,
			)
		}
	}

	if len(only) == 0 {
		for name, allowed := range magicRadiusRatchet {
			actual := counts[name]
			if actual < allowed {
				t.Errorf(
					"magicRadiusRatchet[%q] = %d, but only %d site(s) remain — tighten the ratchet in tools/repocheck/desktop_test.go",
					name, allowed, actual,
				)
			}
		}
	}
}

type styleSurfaceFlags struct {
	hasBg      bool
	hasRadius  bool
	hasPadding bool
	line       int
}

func (f styleSurfaceFlags) isBareSurface() bool {
	return f.hasBg && f.hasRadius && f.hasPadding
}

func inspectStyleArgs(args []ast.Expr, flags *styleSurfaceFlags) {
	for _, arg := range args {
		ast.Inspect(arg, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch sel.Sel.Name {
			case "Background":
				flags.hasBg = true
			case "Radius":
				flags.hasRadius = true
			case "Padding", "PaddingLeft", "PaddingRight", "PaddingTop", "PaddingBottom", "PaddingStart", "PaddingEnd":
				flags.hasPadding = true
			}
			return true
		})
	}
}

func rootRawContainerLine(fset *token.FileSet, expr ast.Expr) (int, bool) {
	cur := expr
	for {
		call, ok := cur.(*ast.CallExpr)
		if !ok {
			return 0, false
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return 0, false
		}
		if id, ok := sel.X.(*ast.Ident); ok && id.Name == "ui" {
			switch sel.Sel.Name {
			case "Row", "Column", "Box":
				return fset.Position(call.Pos()).Line, true
			}
			return 0, false
		}
		cur = sel.X
	}
}

func findBareStyledContainers(fset *token.FileSet, f *ast.File) []int {
	var hits []int
	seenLines := map[int]bool{}

	record := func(line int) {
		if line > 0 && !seenLines[line] {
			seenLines[line] = true
			hits = append(hits, line)
		}
	}

	// Track local variables initialized from raw ui.Row()/Column()/Box()
	// chains per function so multi-statement `box := ui.Row(); box.Style(...)`
	// cannot bypass the gate.
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		varFlags := map[string]*styleSurfaceFlags{}

		ast.Inspect(fd.Body, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.AssignStmt:
				if len(node.Lhs) == 1 && len(node.Rhs) == 1 {
					if id, ok := node.Lhs[0].(*ast.Ident); ok && id.Name != "_" {
						if line, ok := rootRawContainerLine(fset, node.Rhs[0]); ok {
							fl := &styleSurfaceFlags{line: line}
							collectChainStyleFlags(node.Rhs[0], fl)
							varFlags[id.Name] = fl
						}
					}
				}
			case *ast.CallExpr:
				sel, ok := node.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Style" {
					return true
				}
				if line, ok := rootRawContainerLine(fset, sel.X); ok {
					fl := styleSurfaceFlags{line: line}
					collectChainStyleFlags(node, &fl)
					if fl.isBareSurface() {
						record(line)
					}
					return true
				}
				if id := rootIdent(sel.X); id != "" {
					if fl, ok := varFlags[id]; ok {
						inspectStyleArgs(node.Args, fl)
					}
				}
			}
			return true
		})

		for _, fl := range varFlags {
			if fl.isBareSurface() {
				record(fl.line)
			}
		}
	}

	sort.Ints(hits)
	return hits
}

func collectChainStyleFlags(expr ast.Expr, flags *styleSurfaceFlags) {
	cur := expr
	for {
		call, ok := cur.(*ast.CallExpr)
		if !ok {
			return
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return
		}
		if sel.Sel.Name == "Style" {
			inspectStyleArgs(call.Args, flags)
		}
		cur = sel.X
	}
}

func rootIdent(expr ast.Expr) string {
	cur := expr
	for {
		switch node := cur.(type) {
		case *ast.Ident:
			return node.Name
		case *ast.CallExpr:
			if sel, ok := node.Fun.(*ast.SelectorExpr); ok {
				cur = sel.X
				continue
			}
			return ""
		default:
			return ""
		}
	}
}

func TestDesktopUIPrimitiveSurfaceGateDetector(t *testing.T) {
	t.Parallel()
	const sample = `package ui

func bad() {
	ui.Row().Key("mv-local-account-notice").Style(
		s.Width(s.Fill), s.Radius(radiusControl), s.Background(adaptiveInk.Wash),
		s.Padding(8, 10, 8, 12),
	)
	box := ui.Column().Key("split-card")
	box.Style(style.Radius(radiusTile), style.Background(adaptiveInk.Raise))
	box.Style(style.Padding(12))
}

func good() {
	settingsNoticeRow("ok-notice", func() {})
	inlineBanner("ok-banner", bannerWarn, style.Padding(7, 10))
	ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(adaptiveInk.OK))
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "sample.go", sample, 0)
	if err != nil {
		t.Fatalf("parse sample: %v", err)
	}
	hits := findBareStyledContainers(fset, f)
	if len(hits) != 2 || hits[0] != 4 || hits[1] != 8 {
		t.Fatalf("findBareStyledContainers = %v, want [4 8]", hits)
	}
}

type wrappedRowFlags struct {
	hasWrapTrue     bool
	hasCrossHeight  bool
	hasAlignCenter  bool
	hasAlignContent bool
	line            int
}

func (f wrappedRowFlags) isUnbalancedWrappedRow() bool {
	return f.hasWrapTrue && f.hasCrossHeight && f.hasAlignCenter && !f.hasAlignContent
}

func inspectWrappedRowStyleArgs(args []ast.Expr, flags *wrappedRowFlags) {
	for _, arg := range args {
		ast.Inspect(arg, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch sel.Sel.Name {
			case "Wrap":
				if len(call.Args) == 1 {
					if id, ok := call.Args[0].(*ast.Ident); ok && id.Name == "true" {
						flags.hasWrapTrue = true
					}
				}
			case "Height", "MinHeight":
				flags.hasCrossHeight = true
			case "Align":
				for _, a := range call.Args {
					if s, ok := a.(*ast.SelectorExpr); ok && s.Sel.Name == "Center" {
						flags.hasAlignCenter = true
					}
				}
			case "AlignContent":
				flags.hasAlignContent = true
			}
			return true
		})
	}
}

func rootRawRowLine(fset *token.FileSet, expr ast.Expr) (int, bool) {
	cur := expr
	for {
		call, ok := cur.(*ast.CallExpr)
		if !ok {
			return 0, false
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return 0, false
		}
		if id, ok := sel.X.(*ast.Ident); ok && id.Name == "ui" {
			if sel.Sel.Name == "Row" {
				return fset.Position(call.Pos()).Line, true
			}
			return 0, false
		}
		cur = sel.X
	}
}

func collectChainWrappedRowFlags(expr ast.Expr, flags *wrappedRowFlags) {
	cur := expr
	for {
		call, ok := cur.(*ast.CallExpr)
		if !ok {
			return
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return
		}
		if sel.Sel.Name == "Style" {
			inspectWrappedRowStyleArgs(call.Args, flags)
		}
		cur = sel.X
	}
}

func findUnbalancedWrappedRows(fset *token.FileSet, f *ast.File) []int {
	var hits []int
	seenLines := map[int]bool{}
	record := func(line int) {
		if line > 0 && !seenLines[line] {
			seenLines[line] = true
			hits = append(hits, line)
		}
	}

	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		varFlags := map[string]*wrappedRowFlags{}

		ast.Inspect(fd.Body, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.AssignStmt:
				if len(node.Lhs) == 1 && len(node.Rhs) == 1 {
					if id, ok := node.Lhs[0].(*ast.Ident); ok && id.Name != "_" {
						if line, ok := rootRawRowLine(fset, node.Rhs[0]); ok {
							fl := &wrappedRowFlags{line: line}
							collectChainWrappedRowFlags(node.Rhs[0], fl)
							varFlags[id.Name] = fl
						}
					}
				}
			case *ast.CallExpr:
				sel, ok := node.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Style" {
					return true
				}
				if line, ok := rootRawRowLine(fset, sel.X); ok {
					fl := wrappedRowFlags{line: line}
					collectChainWrappedRowFlags(node, &fl)
					if fl.isUnbalancedWrappedRow() {
						record(line)
					}
					return true
				}
				if id := rootIdent(sel.X); id != "" {
					if fl, ok := varFlags[id]; ok {
						inspectWrappedRowStyleArgs(node.Args, fl)
					}
				}
			}
			return true
		})

		for _, fl := range varFlags {
			if fl.isUnbalancedWrappedRow() {
				record(fl.line)
			}
		}
	}

	sort.Ints(hits)
	return hits
}

// TestDesktopWrappedRowAlignContentGate prevents a recurring MyGo flex layout
// bug where a ui.Row with MinHeight/Height + Align(Center) + Wrap(true) omits
// AlignContent(...): in MyGo's multi-line flex path, an unset AlignContent
// pins the single line to the top edge instead of vertically centering it.
func TestDesktopWrappedRowAlignContentGate(t *testing.T) {
	t.Parallel()
	only := repocheckOnlyFiles()
	uiDir := filepath.Join("..", "..", "apps", "desktop", "internal", "ui")
	files := walkDesktopUIGoFiles(t, uiDir)

	fset := token.NewFileSet()
	for _, file := range files {
		name := file.rel
		if !matchesOnlyFile(only, name) {
			continue
		}
		path := file.path
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		hits := findUnbalancedWrappedRows(fset, f)
		for _, line := range hits {
			t.Errorf(
				"%s:%d: ui.Row combines Height/MinHeight + Align(Center) + Wrap(true) without AlignContent(...); "+
					"MyGo pins wrapped lines to the top edge unless style.AlignContent(style.Center) is set (or Wrap(true) is removed)",
				name, line,
			)
		}
	}
}

func TestDesktopWrappedRowAlignContentGateDetector(t *testing.T) {
	t.Parallel()
	const sample = `package ui

func bad() {
	ui.Row().Style(style.MinHeight(48), style.Align(style.Center), style.Wrap(true))
	row := ui.Row().Style(style.Align(style.Center))
	row.Style(style.Dynamic(func() style.Attr {
		return style.Of(style.MinHeight(40), style.Wrap(true))
	}))
}

func good() {
	ui.Row().Style(style.MinHeight(48), style.Align(style.Center), style.AlignContent(style.Center), style.Wrap(true))
	ui.Row().Style(style.MinHeight(48), style.Align(style.Center))
	ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true))
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "sample.go", sample, 0)
	if err != nil {
		t.Fatalf("parse sample: %v", err)
	}
	hits := findUnbalancedWrappedRows(fset, f)
	if len(hits) != 2 || hits[0] != 4 || hits[1] != 5 {
		t.Fatalf("findUnbalancedWrappedRows = %v, want [4 5]", hits)
	}
}

// bareScrollViewRatchet caps legitimate full-bleed, custom-padded, or
// focus-fill-only raw ui.ScrollView() call sites outside scroll.go. Any new
// scrollable form/dialog/popover container must use dialogScroll (which adds
// 3 DIP negative margin + padding bleed so outward focus rings are never
// clipped) or scrollArea/scrollPane.
var bareScrollViewRatchet = map[string]int{
	"page.go":                              1, // album-mobile full-bleed phone scroll
	"player/player_lyrics.go":              1, // fractional-scroll edge-faded lyrics viewport
	"player/player_spatial.go":             1, // cinema floating head-model list (focus uses background fill, no outward ring)
	"player/player_video_deck.go":          1, // cinema floating stream list (focus uses background fill, no outward ring)
	"settings.go":                          1, // settings-nav sidebar with explicit inner Padding(4, 10, 12, 10)
	"setupupgrade/setup.go":                1, // setup-scroll full-bleed page scroll with outer padding
	"setupupgrade/setup_upgrade_review.go": 1, // read-only hairline-divided file list (no focusable controls)
	"setupupgrade/update_notes_dialog.go":  1, // read-only release notes body with inner Padding(14, padX, 18, padX)
	"video_detail.go":                      1, // video-detail-scroll full-bleed page scroll
}

func findBareScrollViews(fset *token.FileSet, f *ast.File) []int {
	var hits []int
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "ScrollView" {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok && id.Name == "ui" {
			hits = append(hits, fset.Position(call.Pos()).Line)
		}
		return true
	})
	sort.Ints(hits)
	return hits
}

// TestDesktopScrollViewPrimitiveGate prevents recurring clipped focus-ring
// regressions caused by calling bare ui.ScrollView() inside dialogs, sheets,
// or form popovers without outward clip bleed.
func TestDesktopScrollViewPrimitiveGate(t *testing.T) {
	t.Parallel()
	only := repocheckOnlyFiles()
	uiDir := filepath.Join("..", "..", "apps", "desktop", "internal", "ui")
	files := walkDesktopUIGoFiles(t, uiDir)

	fset := token.NewFileSet()
	counts := map[string]int{}
	linesByFile := map[string][]int{}

	for _, file := range files {
		name := file.rel
		if name == "scroll.go" || name == "uikit/scroll.go" {
			continue
		}
		if !matchesOnlyFile(only, name) {
			continue
		}
		path := file.path
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		if hits := findBareScrollViews(fset, f); len(hits) > 0 {
			counts[name] = len(hits)
			linesByFile[name] = hits
		}
	}

	for name, actual := range counts {
		allowed := bareScrollViewRatchet[name]
		if actual > allowed {
			t.Errorf(
				"%s has %d bare ui.ScrollView() call(s) (lines %v, ratchet max %d): "+
					"bare ui.ScrollView() clips 3 DIP outward focus rings on edge controls; "+
					"use dialogScroll(key, ...) in scroll.go for dialog/form/popover scroll areas, "+
					"or scrollArea/scrollPane for full pages (only full-bleed/read-only exceptions belong in bareScrollViewRatchet)",
				name, actual, linesByFile[name], allowed,
			)
		}
	}

	if len(only) == 0 {
		for name, allowed := range bareScrollViewRatchet {
			actual := counts[name]
			if actual < allowed {
				t.Errorf(
					"bareScrollViewRatchet[%q] = %d, but only %d site(s) remain — tighten the ratchet in tools/repocheck/desktop_test.go",
					name, allowed, actual,
				)
			}
		}
	}
}

func TestDesktopScrollViewPrimitiveGateDetector(t *testing.T) {
	t.Parallel()
	const sample = `package ui

func bad() {
	ui.ScrollView().Key("cloud-body").Style(style.Width(style.Fill))
	sc := ui.ScrollView().Style(style.MaxHeight(300))
	_ = sc
}

func good() {
	dialogScroll("cloud-body", style.Width(style.Fill))
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "sample.go", sample, 0)
	if err != nil {
		t.Fatalf("parse sample: %v", err)
	}
	hits := findBareScrollViews(fset, f)
	if len(hits) != 2 || hits[0] != 4 || hits[1] != 5 {
		t.Fatalf("findBareScrollViews = %v, want [4 5]", hits)
	}
}

// transitionRemountRatchet caps the few legitimate outer ui.DynamicOn calls
// that wrap an inner ui.DynamicOn/ui.Show owning a transition (e.g. a suffix
// fade scoped strictly to one base stat key, or a dialog session pointer).
// Wrapping a transition-bearing subtree inside a boolean/mode ui.DynamicOn
// (such as PR #499's toggleMemo wrapping renderVal's restFadeTransition) tears
// down and remounts the inner subtree whenever the outer key flips, silently
// dropping enter/exit fades and desynchronizing sibling animations.
var transitionRemountRatchet = map[string]int{
	"page.go":                    1, // pageBand: valKeyMemo -> suffixMemo statSuffixTransition (scoped to one base value)
	"settings_mv.go":             1, // drmKeyPoolGroup: empty vs populated DRM.Err revealMotion
	"setupupgrade/sync_guide.go": 1, // syncGuideDialog: dialog instance pointer -> hasStaleAnchor revealMotion
}

var desktopTransitionHelpers = map[string]bool{
	"restFadeTransition":   true,
	"statSuffixTransition": true,
	"revealMotion":         true,
	"settingsReveal":       true,
	"fadePresence":         true,
	"fadeMotion":           true,
	"playerTitleFade":      true,
	"barMotion":            true,
	"qualityTag":           true,
}

// A feature invokes the same transitions through exported Host methods.
func desktopTransitionHelper(name string) bool {
	for helper := range desktopTransitionHelpers {
		if strings.EqualFold(name, helper) {
			return true
		}
	}
	return false
}

func isDesktopTransitionCall(call *ast.CallExpr) bool {
	switch fn := call.Fun.(type) {
	case *ast.SelectorExpr:
		if fn.Sel.Name == "Animate" {
			if id, ok := fn.X.(*ast.Ident); ok && id.Name == "ui" {
				if len(call.Args) == 1 {
					if argID, ok := call.Args[0].(*ast.Ident); ok && argID.Name == "nil" {
						return false
					}
				}
				return true
			}
			return false
		}
		return desktopTransitionHelper(fn.Sel.Name)
	case *ast.Ident:
		return desktopTransitionHelper(fn.Name)
	}
	return false
}

func isUIDynamicCall(call *ast.CallExpr) (string, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	if id, ok := sel.X.(*ast.Ident); ok && id.Name == "ui" && (sel.Sel.Name == "DynamicOn" || sel.Sel.Name == "Show") {
		return sel.Sel.Name, true
	}
	return "", false
}

func findTransitionRemounts(fset *token.FileSet, f *ast.File) []int {
	var hits []int
	seenLines := map[int]bool{}

	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}

		// Collect local closure variables (e.g. renderVal := func(...) { ... })
		// so outer ui.DynamicOn wrappers cannot evade detection by factoring
		// the inner transitioned ui.DynamicOn/ui.Show into a local helper.
		closures := map[string]*ast.FuncLit{}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			as, ok := n.(*ast.AssignStmt)
			if !ok {
				return true
			}
			for i, lhs := range as.Lhs {
				if i >= len(as.Rhs) {
					continue
				}
				id, ok1 := lhs.(*ast.Ident)
				fl, ok2 := as.Rhs[i].(*ast.FuncLit)
				if ok1 && ok2 {
					closures[id.Name] = fl
				}
			}
			return true
		})

		var subtreeHasTransition func(node ast.Node, seen map[string]bool) bool
		subtreeHasTransition = func(node ast.Node, seen map[string]bool) bool {
			found := false
			ast.Inspect(node, func(n ast.Node) bool {
				if found {
					return false
				}
				switch v := n.(type) {
				case *ast.CallExpr:
					if isDesktopTransitionCall(v) {
						found = true
						return false
					}
				case *ast.Ident:
					if fl, exists := closures[v.Name]; exists && !seen[v.Name] {
						seen[v.Name] = true
						if subtreeHasTransition(fl.Body, seen) {
							found = true
							return false
						}
					}
				}
				return true
			})
			return found
		}

		var bodyHasNestedTransitionedDynamic func(node ast.Node, seen map[string]bool) bool
		bodyHasNestedTransitionedDynamic = func(node ast.Node, seen map[string]bool) bool {
			found := false
			ast.Inspect(node, func(n ast.Node) bool {
				if found {
					return false
				}
				switch v := n.(type) {
				case *ast.CallExpr:
					if _, ok := isUIDynamicCall(v); ok && len(v.Args) >= 2 {
						for _, arg := range v.Args[1:] {
							if subtreeHasTransition(arg, map[string]bool{}) {
								found = true
								return false
							}
						}
					}
				case *ast.Ident:
					if fl, exists := closures[v.Name]; exists && !seen[v.Name] {
						seen[v.Name] = true
						if bodyHasNestedTransitionedDynamic(fl.Body, seen) {
							found = true
							return false
						}
					}
				}
				return true
			})
			return found
		}

		ast.Inspect(fd.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			kind, ok := isUIDynamicCall(call)
			if !ok || kind != "DynamicOn" || len(call.Args) < 2 {
				return true
			}
			for _, arg := range call.Args[1:] {
				if bodyHasNestedTransitionedDynamic(arg, map[string]bool{}) {
					line := fset.Position(call.Pos()).Line
					if !seenLines[line] {
						seenLines[line] = true
						hits = append(hits, line)
					}
					break
				}
			}
			return true
		})
	}

	sort.Ints(hits)
	return hits
}

// TestDesktopTransitionRemountGuard prevents recurring animation desync and
// dropped-fade regressions caused by wrapping a transitioned ui.DynamicOn or
// ui.Show subtree inside an outer ui.DynamicOn whose key flips independently
// (e.g. PR #499 wrapping pageBand's restFadeTransition slot inside toggleMemo).
func TestDesktopTransitionRemountGuard(t *testing.T) {
	t.Parallel()
	only := repocheckOnlyFiles()
	uiDir := filepath.Join("..", "..", "apps", "desktop", "internal", "ui")
	files := walkDesktopUIGoFiles(t, uiDir)

	fset := token.NewFileSet()
	counts := map[string]int{}
	linesByFile := map[string][]int{}

	for _, file := range files {
		name := file.rel
		if !matchesOnlyFile(only, name) {
			continue
		}
		path := file.path
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		if hits := findTransitionRemounts(fset, f); len(hits) > 0 {
			counts[name] = len(hits)
			linesByFile[name] = hits
		}
	}

	for name, actual := range counts {
		allowed := transitionRemountRatchet[name]
		if actual > allowed {
			t.Errorf(
				"%s has %d outer ui.DynamicOn call(s) wrapping transitioned ui.DynamicOn/ui.Show subtrees (lines %v, ratchet max %d): "+
					"flipping the outer key tears down and remounts inner transitions, causing instant snaps and sibling desync; "+
					"keep the transitioned value container stably mounted and mount optional interactive chrome as a sibling overlay or reactive style/handler",
				name, actual, linesByFile[name], allowed,
			)
		}
	}

	if len(only) == 0 {
		for name, allowed := range transitionRemountRatchet {
			actual := counts[name]
			if actual < allowed {
				t.Errorf(
					"transitionRemountRatchet[%q] = %d, but only %d site(s) remain — tighten the ratchet in tools/repocheck/desktop_test.go",
					name, allowed, actual,
				)
			}
		}
	}
}

func TestDesktopTransitionRemountGuardDetector(t *testing.T) {
	t.Parallel()
	const sample = `package ui

func badClosureRemount(a *App) {
	renderVal := func() {
		ui.DynamicOn(valKey, func(k string) {
			row := ui.Row().Key(k)
			a.restFadeTransition(row)
		})
	}
	ui.DynamicOn(toggle, func(on bool) {
		if !on {
			renderVal()
			return
		}
		ui.ButtonBase().Children(renderVal)
	})
}

func badDirectClosureArg(a *App) {
	renderVal := func(bool) {
		ui.DynamicOn(valKey, func(k string) {
			row := ui.Row().Key(k)
			a.restFadeTransition(row)
		})
	}
	ui.DynamicOn(toggle, renderVal)
}

func badChildrenClosureRef(a *App) {
	renderVal := func() {
		ui.DynamicOn(valKey, func(k string) {
			row := ui.Row().Key(k)
			a.restFadeTransition(row)
		})
	}
	ui.DynamicOn(toggle, func(bool) {
		ui.ButtonBase().Children(renderVal)
	})
}

func badShowFirstBranch(a *App) {
	ui.DynamicOn(saving, func(bool) {
		ui.Show(hasErr, func() {
			ui.Text("err").Style(a.revealMotion())
		}, func() {
			ui.Text("ok")
		})
	})
}

func goodStableSiblingOverlay(a *App) {
	ui.Box().Children(func() {
		ui.DynamicOn(valKey, func(k string) {
			row := ui.Row().Key(k)
			a.restFadeTransition(row)
		})
		ui.Show(toggle, func() {
			ui.ButtonBase().Key("overlay")
		})
	})
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "sample.go", sample, 0)
	if err != nil {
		t.Fatalf("parse sample: %v", err)
	}
	hits := findTransitionRemounts(fset, f)
	want := []int{10, 26, 36, 42}
	if len(hits) != len(want) {
		t.Fatalf("findTransitionRemounts = %v, want %v", hits, want)
	}
	for i := range want {
		if hits[i] != want[i] {
			t.Fatalf("findTransitionRemounts = %v, want %v", hits, want)
		}
	}
}
