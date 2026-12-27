package ui

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestRenderPrimitiveAllowlist audits every high-cost rendering primitive in
// apps/desktop/internal/ui and apps/desktop/internal/widgets that can trigger
// offscreen FBOs, multi-pass blurs, backdrop captures, or CPU clip masks:
//
//   - Element.Blur / style.Blur (Gaussian blur offscreen FBO + effectState)
//   - Element.Mask (CPU raster.ClipMask on scroll containers -> 0 allowed!)
//   - Element.Material (Liquid Glass backdrop capture + 2-pass blur)
//   - Element.Effect (non-nil offscreen ColorEffect / shader layer)
//   - Element.Cache (retained offscreen bitmap FBO)
//   - fadeEdges (non-solid scroll edgeFade offscreen FBO)
//   - MustCompileBackdrop (backdrop-sampling fragment shader)
//
// Any new site must be explicitly audited for solid vs wallpaper branches and
// js/wasm degradation before updating the allowlist below. The native-only
// blur check also inspects the branch enclosing each call.
func TestRenderPrimitiveAllowlist(t *testing.T) {
	t.Parallel()

	type siteKey struct {
		file string
		kind string
	}

	// Exhaustive allowlist of audited high-cost primitive call sites.
	// Solid/wallpaper and js/wasm policies are documented per entry.
	allowed := map[siteKey]int{
		// --- Element.Mask (NEVER use on ScrollView: causes 6-23MB CPU clipTexture!) ---
		{"ui/player/player_quality.go", "Element.Mask"}: 1, // tiny gold Hi-Res/Atmos badge text leaf shimmer (single clip -> GPU linear clip, not ScrollView)

		// --- Element.Blur (only the active lyric halo also runs on JS) ---
		{"ui/artist_flight.go", "Element.Blur"}:         2, // guarded runtime.GOOS != "js"
		{"ui/flight.go", "Element.Blur"}:                2, // guarded runtime.GOOS != "js"
		{"ui/flight_grow.go", "Element.Blur"}:           1, // guarded runtime.GOOS != "js"
		{"ui/flight_parts.go", "Element.Blur"}:          4, // guarded runtime.GOOS != "js"
		{"ui/flight_text.go", "Element.Blur"}:           3, // guarded runtime.GOOS != "js"
		{"ui/hero.go", "Element.Blur"}:                  1, // guarded runtime.GOOS != "js"
		{"ui/player/player.go", "Element.Blur"}:         1, // guarded runtime.GOOS != "js" (cover play icon shadow)
		{"ui/player/player_deck.go", "Element.Blur"}:    1, // guarded runtime.GOOS != "js"
		{"ui/player/player_lyrics.go", "Element.Blur"}:  3, // native skeleton and inactive lines, active halo on both
		{"ui/player/player_motion.go", "Element.Blur"}:  2, // both guarded runtime.GOOS != "js" (pane switch, deckPartBlur)
		{"ui/player/player_spatial.go", "Element.Blur"}: 2, // both guarded runtime.GOOS != "js" (canvas, promptOverlay)
		{"ui/screens.go", "Element.Blur"}:               1, // guarded runtime.GOOS != "js" (underScreen flight blur)

		// --- style.Blur (all guarded by searchSwitchBlur==0 or runtime.GOOS != "js") ---
		{"ui/queue.go", "style.Blur"}:               2, // queue-depart ghost: Blur(0) enter + departBlur (0 on js / wallpaper)
		{"ui/switch_motion.go", "style.Blur"}:       2, // App-bound motion, skipped on js
		{"ui/uikit/switch_motion.go", "style.Blur"}: 2, // uses searchSwitchBlur (0 on js); stageBlurOutMotion short-circuits on js

		// --- Element.Material (Liquid Glass backdrop capture + blur) ---
		{"ui/scroll.go", "Material.PaintMaterial"}:          1, // one fixed-height toolbar strip on scroll, no full-list blur
		{"ui/home_links.go", "Element.Material"}:            1, // floating omnibox download dock (1 instance when links queued)
		{"ui/home_tiles.go", "Element.Material"}:            1, // corner glass markLook
		{"ui/uikit/tiles.go", "Element.Material"}:           1, // compact tile qualityHint pill
		{"ui/layout_mode.go", "Element.Material"}:           1, // floating phone Liquid Glass bottom tab capsule (LayoutPhone only, 1 compact 60 DIP bar)
		{"ui/player/player_bar.go", "Element.Material"}:     1, // floating phone Liquid Glass mini player capsule (LayoutPhone active playback only, 1 compact 56 DIP pill)
		{"ui/player/player_quality.go", "Element.Material"}: 1, // deckPopoverSurface: guarded runtime.GOOS != "js" (frosted surface on js)
		{"ui/settings/settings.go", "Element.Material"}:     1, // floating pending-restart bar (rare, 1 instance)

		// --- Element.Effect (non-nil offscreen ColorEffect / shader layer) ---
		{"ui/flight_clip.go", "Element.Effect"}:          1, // coverClip shader during active cover flight only
		{"ui/player/player_lyrics.go", "Element.Effect"}: 1, // lyrics edgeFade over animated albumLight backdrop (not solid ground)
		{"ui/scroll.go", "Element.Effect"}:               3, // glassSurface (wallpaper only), wallpaperScrimSurface (wallpaper only), scrollEffect (wallpaperGlass or non-solid edgeFade; skipped on js flights)
		{"widgets/cover.go", "Element.Effect"}:           1, // host-supplied coverClip pass-through

		// --- Element.Cache (retained GPU offscreen bitmap) ---
		{"ui/player/player_motion.go", "Element.Cache"}: 1, // queuePane ClearType consistency at rest
		{"ui/wallpaper/layer.go", "Element.Cache"}:      2, // settled blurred wallpaper only (fades draw direct float32 shader)
		{"widgets/backdrop.go", "Element.Cache"}:        2, // static opaque radial glow layer (invalidated only on palette change)

		// --- fadeEdges / scrollArea / scrollPane (non-solid scroll FBO audit) ---
		{"ui/ruleshooks_bridge.go", "fadeEdges"}:   1, // Host forwards the call below to App
		{"ui/ruleshooks/hooks.go", "fadeEdges"}:    1, // bounded hook modal sheet body (skipped on wallpaper themes; rare edit modal)
		{"ui/player_bridge.go", "fadeEdges"}:       1, // Host forwards the call below to App
		{"ui/player/player_queue.go", "fadeEdges"}: 1, // miniQueue over translucent sidebar card (tiny 180px height)
		{"ui/setupupgrade_bridge.go", "fadeEdges"}: 1, // Host forwards the call below to App
		{"ui/setupupgrade/setup.go", "fadeEdges"}:  1, // short-viewport (<640 DIP) upgrade wizard body only (skipped on wallpaper themes)
		{"ui/home.go", "scrollArea"}:               2, // home-body links/too-long (edgeFade skipped on js flights)
		{"ui/home_search.go", "scrollArea"}:        2, // home-body search & home-artist (edgeFade skipped on js flights)
		{"ui/settings_bridge.go", "scrollArea"}:    1, // Host forwards the call below to App
		{"ui/settings/settings.go", "scrollArea"}:  2, // phone Settings index & drill-down detail scroll views (LayoutPhone only; desktop keeps scrollPane)
		{"ui/settings_bridge.go", "scrollPane"}:    1, // Host forwards the call below to App
		{"ui/settings/settings.go", "scrollPane"}:  1, // settings uses solidScrollEdgeFade on solid themes, wallpaperGlass on wallpaper themes
		{"ui/recognize_bridge.go", "scrollPane"}:   1, // Host forwards the call below to App
		{"ui/recognize/screen.go", "scrollPane"}:   1, // recognize uses solidScrollEdgeFade on solid themes, wallpaperGlass on wallpaper themes

		// --- MustCompileBackdrop (backdrop-sampling fragment shaders) ---
		{"ui/player/player_backdrop.go", "MustCompileBackdrop"}: 1, // albumLight (30fps capped on GPU/Wasm, static in Spatial)
		{"ui/uikit/scroll.go", "MustCompileBackdrop"}:           2, // wallpaperGlass + 0-FBO wallpaperGlassFill (float32 dithered composite on wallpaper themes only)
		{"ui/wallpaper/layer.go", "MustCompileBackdrop"}:        1, // wallpaperDim (sharp wallpaper veil on wallpaper themes only)
		{"widgets/glow.go", "MustCompileBackdrop"}:              2, // glowOverBackdrop & feather (wallpaper ambient glow)
		{"widgets/prism_glow.go", "MustCompileBackdrop"}:        1, // setup wizard prism backdrop (one-time onboarding)
		{"widgets/shadow.go", "MustCompileBackdrop"}:            1, // softShadowBackdrop (wallpaper/radial-glow only; solid themes use 0-FBO softShadowSolid)
	}

	type sourceDir struct {
		prefix string
		path   string
	}
	dirs := []sourceDir{{"widgets", filepath.Join("..", "widgets")}}
	// Analyze each package separately. Native guard names are package-local.
	err := filepath.WalkDir(".", func(path string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !e.IsDir() {
			return nil
		}
		if e.Name() == "fonts" || e.Name() == "testdata" {
			return filepath.SkipDir
		}
		dirs = append(dirs, sourceDir{filepath.ToSlash(filepath.Join("ui", path)), path})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	found := map[siteKey]int{}
	fset := token.NewFileSet()

	for _, d := range dirs {
		// Collect simple guards across the package before inspecting call sites.
		files := map[string]*ast.File{}
		native := map[string]bool{}
		entries, err := os.ReadDir(d.path)
		if err != nil {
			t.Fatalf("read %s: %v", d.path, err)
		}
		for _, ent := range entries {
			name := ent.Name()
			if ent.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			full := filepath.Join(d.path, name)
			file, err := parser.ParseFile(fset, full, nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", full, err)
			}
			files[d.prefix+"/"+name] = file
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Recv != nil || fn.Type.Params.NumFields() != 0 || fn.Body == nil || len(fn.Body.List) != 1 {
					continue
				}
				ret, ok := fn.Body.List[0].(*ast.ReturnStmt)
				if ok && len(ret.Results) == 1 && excludesJS(ret.Results[0], true, nil) {
					native[fn.Name.Name] = true
				}
			}
		}
		for rel, file := range files {
			haloSeen := false
			ast.PreorderStack(file, nil, func(n ast.Node, stack []ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					if ident, ok := call.Fun.(*ast.Ident); ok && ident.Name == "MustCompileBackdrop" {
						found[siteKey{rel, "MustCompileBackdrop"}]++
					}
					return true
				}
				recvName := ""
				if id, ok := sel.X.(*ast.Ident); ok {
					recvName = id.Name
				}
				switch sel.Sel.Name {
				case "Blur":
					if len(call.Args) == 0 {
						return true // (*ui.Context).Blur() clears keyboard focus, not a blur layer
					}
					if recvName == "style" || recvName == "s" || recvName == "mygostyle" {
						found[siteKey{rel, "style.Blur"}]++
					} else {
						found[siteKey{rel, "Element.Blur"}]++
						if !nativeBlurBranch(stack, native) {
							if rel == "ui/player/player_lyrics.go" && !haloSeen && activeLyricHalo(stack) {
								haloSeen = true
							} else {
								t.Errorf("%s: Element.Blur has no recognized native-only guard around the call", fset.Position(call.Pos()))
							}
						}
					}
				case "Mask":
					found[siteKey{rel, "Element.Mask"}]++
				case "PaintMaterial":
					found[siteKey{rel, "Material.PaintMaterial"}]++
				case "Material":
					found[siteKey{rel, "Element.Material"}]++
				case "Cache":
					if len(call.Args) == 0 {
						found[siteKey{rel, "Element.Cache"}]++
					}
				case "Effect":
					if recvName == "ui" {
						return true // reactive ui.Effect(fn), not a render layer
					}
					// Ignore el.Effect(nil) teardown calls.
					if len(call.Args) == 1 {
						if id, ok := call.Args[0].(*ast.Ident); ok && id.Name == "nil" {
							return true
						}
					}
					// Only count Element.Effect(...) (not shader.Effect(opts) builders inside Element.Effect).
					if len(call.Args) == 1 {
						if inner, ok := call.Args[0].(*ast.CallExpr); ok {
							if isel, ok := inner.Fun.(*ast.SelectorExpr); ok && isel.Sel.Name == "Effect" {
								found[siteKey{rel, "Element.Effect"}]++
								return false // don't double-count the inner shader.Effect(...)
							}
						}
						found[siteKey{rel, "Element.Effect"}]++
					}
				case "fadeEdges", "FadeEdges":
					found[siteKey{rel, "fadeEdges"}]++
				case "scrollArea", "ScrollArea":
					found[siteKey{rel, "scrollArea"}]++
				case "scrollPane", "ScrollPane":
					if rel != "ui/scroll.go" {
						found[siteKey{rel, "scrollPane"}]++
					}
				case "MustCompileBackdrop":
					found[siteKey{rel, "MustCompileBackdrop"}]++
				}
				return true
			})
		}
	}

	var diffs []string
	seen := map[siteKey]bool{}
	for k, got := range found {
		seen[k] = true
		want := allowed[k]
		if got != want {
			diffs = append(diffs, fmt.Sprintf("  %s [%s]: found %d, allowlist %d", k.file, k.kind, got, want))
		}
	}
	for k, want := range allowed {
		if !seen[k] && want > 0 {
			diffs = append(diffs, fmt.Sprintf("  %s [%s]: found 0, allowlist %d (stale entry)", k.file, k.kind, want))
		}
	}
	if len(diffs) > 0 {
		sort.Strings(diffs)
		t.Fatalf("render primitive allowlist drift detected (audit solid/wallpaper & js/wasm impact before updating render_primitive_guard_test.go):\n%s", strings.Join(diffs, "\n"))
	}
}

// Check the branch containing the call itself. Returning zero inside the
// radius callback still installs a blur layer, even when the radius is zero.
func nativeBlurBranch(stack []ast.Node, native map[string]bool) bool {
	for i, n := range stack {
		branch, ok := n.(*ast.IfStmt)
		if !ok {
			continue
		}
		child := stack[i+1]
		if child == branch.Body && excludesJS(branch.Cond, true, native) ||
			child == branch.Else && excludesJS(branch.Cond, false, native) {
			return true
		}
	}
	return false
}

// Only accept predicates that prove this branch cannot run on JS. Unknown
// terms in a conjunction cannot undo a required native-only condition.
func excludesJS(expr ast.Expr, then bool, native map[string]bool) bool {
	switch e := ast.Unparen(expr).(type) {
	case *ast.UnaryExpr:
		return e.Op == token.NOT && excludesJS(e.X, !then, native)
	case *ast.CallExpr:
		name, ok := e.Fun.(*ast.Ident)
		return then && ok && len(e.Args) == 0 && native[name.Name]
	case *ast.BinaryExpr:
		switch e.Op {
		case token.LAND, token.LOR:
			left, right := excludesJS(e.X, then, native), excludesJS(e.Y, then, native)
			if (e.Op == token.LAND) == then {
				return left || right
			}
			return left && right
		case token.NEQ, token.EQL:
			sel, ok := e.X.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "GOOS" {
				return false
			}
			pkg, ok := sel.X.(*ast.Ident)
			lit, isLit := e.Y.(*ast.BasicLit)
			return ok && pkg.Name == "runtime" && isLit && lit.Value == `"js"` && (e.Op == token.NEQ) == then
		}
	}
	return false
}

// The active lyric's single glow layer is deliberately shared with WebGL.
func activeLyricHalo(stack []ast.Node) bool {
	for i, n := range stack {
		if fn, ok := n.(*ast.FuncDecl); ok {
			if fn.Name.Name != "show" || fn.Recv.NumFields() != 1 {
				return false
			}
			recv, ok := fn.Recv.List[0].Type.(*ast.Ident)
			if !ok || recv.Name != "LyricFace" {
				return false
			}
		}
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 2 || stack[i+1] != call.Args[1] {
			continue
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Show" {
			continue
		}
		pkg, ok := sel.X.(*ast.Ident)
		on, isIdent := call.Args[0].(*ast.Ident)
		if ok && pkg.Name == "ui" && isIdent && on.Name == "on" {
			return true
		}
	}
	return false
}
