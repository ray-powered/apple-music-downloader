//go:build !js

package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/SyngUp/amcore-hiro-go/player/spatial"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

// Semantic, group-aware tab & segmented control crawler (reuses shared tree/region/token helpers).

type gpuDiffTabItem struct {
	NodeID                                uint64
	Role                                  ui.AccessRole
	Name, Description, SemanticID, Suffix string
	Disabled, Active                      bool
	IndexInGroup, OccInGroup              int
}

type gpuDiffTabGroup struct {
	ContainerID                         uint64
	ContainerName, SemanticID           string
	GroupOrdinal, InitialIndex, Initial int
	Items                               []gpuDiffTabItem
}

type gpuDiffTabCrawlReport struct {
	ActivePopup bool
	Groups      []*gpuDiffTabGroup
	Captured    []string
	Restored    int
	Errors      []string
}

type gpuDiffTabGroupSpec struct {
	id    string
	exact bool
	min   int
	opts  [][2]string
}

func gpuDiffTabGroupContainer(nodes []gpuDiffLiveNode, idx int) (int, uint64, string) {
	for p, steps := nodes[idx].Parent, 0; p >= 0 && p < len(nodes) && steps <= len(nodes); p, steps = nodes[p].Parent, steps+1 {
		if nodes[p].Info.Role == ui.RoleRadioGroup || nodes[p].Info.Role == ui.RoleTabList {
			return p, nodes[p].ID, nodes[p].Info.Name
		}
	}
	if p := nodes[idx].Parent; p >= 0 && p < len(nodes) {
		return p, nodes[p].ID, nodes[p].Info.Name
	}
	return -1, 0, ""
}

func gpuDiffMatchTabLabel(got, want string) bool {
	got = gpuDiffNormalizeLabel(got)
	pre, suf, isTpl := strings.Cut(want, "\x00")
	if !isTpl {
		w := gpuDiffNormalizeLabel(want)
		return w != "" && got == w
	}
	single := func(s string) bool {
		s = strings.TrimSpace(s)
		if len(s) <= len(pre)+len(suf) || !strings.HasPrefix(s, pre) || !strings.HasSuffix(s, suf) {
			return false
		}
		mid := strings.TrimSpace(s[len(pre) : len(s)-len(suf)])
		return strings.ContainsAny(mid, "0123456789") && strings.Trim(mid, "0123456789,.+") == ""
	}
	if single(got) {
		return true
	}
	for i := range len(got) {
		if got[i] == ' ' && single(got[:i]) && single(got[i+1:]) {
			return true
		}
	}
	return false
}

func gpuDiffSemanticTabGroups() []gpuDiffTabGroupSpec {
	mk := func(id string, exact bool, min int, kv ...string) gpuDiffTabGroupSpec {
		opts := make([][2]string, 0, len(kv)/2)
		for i := 0; i+1 < len(kv); i += 2 {
			opts = append(opts, [2]string{kv[i], kv[i+1]})
		}
		if exact {
			min = len(opts)
		}
		return gpuDiffTabGroupSpec{id: id, exact: exact, min: min, opts: opts}
	}
	searchOpts, libOpts := [][2]string{{"overview", locales.SearchOverview()}}, make([][2]string, 0, len(store.AppleKinds))
	for _, g := range store.SearchGroups {
		searchOpts = append(searchOpts, [2]string{g, groupTitle(g)})
	}
	for _, k := range store.AppleKinds {
		libOpts = append(libOpts, [2]string{k, groupTitle(k)})
	}
	return []gpuDiffTabGroupSpec{
		{id: "search-group", exact: true, min: len(searchOpts), opts: searchOpts},
		mk("queue-tab", true, 0, "all", locales.QueueTabAll(), "active", locales.QueueTabActive("\x00"), "done", locales.QueueTabDone("\x00"), "failed", locales.QueueTabFailed("\x00")),
		{id: "library-kind", exact: true, min: len(libOpts), opts: libOpts},
		mk("artist-shelf", false, 2, "all", locales.ArtistSectionLabel(domain.ArtistIncludeAll, ""), "albums", locales.ArtistSectionLabel(domain.ArtistIncludeAlbums, ""), "singles-eps", locales.ArtistSectionLabel(domain.ArtistIncludeSingles, ""), "live", locales.ArtistSectionLabel(domain.ArtistIncludeLive, ""), "compilations", locales.ArtistSectionLabel(domain.ArtistIncludeCompilations, ""), "appears-on", locales.ArtistSectionLabel(domain.ArtistIncludeAppearsOn, ""), "music-videos", locales.ArtistSectionLabel(domain.ArtistIncludeMusicVideos, "")),
		mk("spatial-view", true, 0, "orbit", locales.PlayerSpatialOrbit(), "first-person", locales.PlayerSpatialFirstPerson()),
		mk("spatial-room", true, 0, "dry", locales.PlayerSpatialRoomDry(), string(spatial.RoomNear), locales.PlayerSpatialRoomNear(), string(spatial.RoomMid), locales.PlayerSpatialRoomMid(), string(spatial.RoomFar), locales.PlayerSpatialRoomFar()),
		mk("theme", true, 0, "system", locales.SettingsThemeSystem(), "light", locales.SettingsThemeLight(), "dark", locales.SettingsThemeDark()),
		mk("theme-studio-side", true, 0, "dark", locales.SettingsThemeEditDark(), "light", locales.SettingsThemeEditLight()),
		mk("ui-font", true, 0, "system", locales.SettingsFontSystem(), "plex", locales.SettingsFontPlex()),
		mk("theme-bg-mode", true, 0, "none", locales.SettingsThemeBgNone(), "image", locales.SettingsThemeBgImage(), "album", locales.SettingsThemeBgAlbum()),
		mk("theme-glow-mode", true, 0, "adaptive", locales.SettingsThemeGlowAdaptive(), "subtle", locales.SettingsThemeGlowSubtle(), "off", locales.SettingsThemeGlowOff()),
		mk("rule-mode", true, 0, "visual", locales.RuleVisual(), "json", "JSON"),
		mk("rule-preview-scope", true, 0, "current", locales.RuleCurrent(), "combined", locales.RuleCombined()),
		mk("rule-match", true, 0, "all", locales.RuleAll(), "any", locales.RuleAny()),
		mk("cloud-quality", true, 0, "aac-256", "AAC 256", "alac", "ALAC"),
		mk("cloud-local", true, 0, "temp", locales.CloudTemp(), "keep", locales.CloudKeep()),
		mk("cloud-meta-rating", true, 0, "none", "—", "1-star", "1★", "2-star", "2★", "3-star", "3★", "4-star", "4★", "5-star", "5★"),
		mk("cloud-meta-compilation", false, 2, "unset", "—", "no", locales.CloudNo(), "yes", locales.CloudYes()),
		mk("download-scope", true, 0, "missing", locales.DownloadSheetMissingTracks(), "all", locales.DownloadSheetAllTracks()),
		mk("upgrade-scope", true, 0, "db", locales.UpgradeScopeDB(), "dir", locales.UpgradeScopeDir()),
		mk("upgrade-cover-mode", true, 0, "all-jpeg", locales.UpgradeFLACCoverModeAllJPEG(), "oversized", locales.UpgradeFLACCoverModeOversized(), "none", locales.UpgradeFLACCoverModeNone()),
		mk("sync-guide-start", true, 0, "fresh", locales.SyncGuideStartFresh(), "continue", locales.SyncGuideContinueOld()),
		mk("album-mobile-pane", true, 0, "tracks", locales.AlbumTracksLabel(), "activity", locales.DetailActivity()),
		mk("update-notes-lang", false, 2, "en", notesLocaleLabel("en"), "zh-hans", notesLocaleLabel("zh-Hans"), "zh-hant", notesLocaleLabel("zh-Hant"), "ja", notesLocaleLabel("ja")),
		mk("recognize-source", false, 2, "mic", locales.RecognizeSourceMic(), "tab", locales.RecognizeSourceTab(), "system", locales.RecognizeSourceSystem()),
	}
}

func gpuDiffResolveGroupSemantics(g *gpuDiffTabGroup, specs []gpuDiffTabGroupSpec) {
	fallback := func(it gpuDiffTabItem) string {
		if s := gpuDiffNormalizeLabel(it.Name); s != "" {
			return gpuDiffStableToken(s, 28, "u")
		}
		return gpuDiffStableToken(it.Description, 28, "u")
	}
	for _, exactPass := range []bool{true, false} {
		for _, spec := range specs {
			if spec.exact != exactPass || len(g.Items) < spec.min {
				continue
			}
			res, distinct, matched := make([]string, len(g.Items)), map[string]bool{}, 0
			for i, it := range g.Items {
				for _, opt := range spec.opts {
					if gpuDiffMatchTabLabel(it.Name, opt[1]) {
						res[i], distinct[opt[0]] = opt[0], true
						matched++
						break
					}
				}
			}
			if (spec.exact && matched == len(g.Items) && len(distinct) == len(spec.opts)) || (!spec.exact && len(distinct) >= spec.min) {
				g.SemanticID = spec.id
				for i := range g.Items {
					if res[i] == "" {
						res[i] = fallback(g.Items[i])
					}
					g.Items[i].SemanticID = res[i]
				}
				return
			}
		}
	}
	if len(g.Items) >= 2 {
		codes, allReg := make([]string, len(g.Items)), true
		for i, it := range g.Items {
			if c, ok := gpuDiffRegionCodeForLabel(it.Name); ok {
				codes[i] = c
			} else {
				allReg = false
				break
			}
		}
		if allReg {
			g.SemanticID = "region"
			for i := range g.Items {
				g.Items[i].SemanticID = codes[i]
			}
			return
		}
	}
	if s := gpuDiffNormalizeLabel(g.ContainerName); s != "" {
		g.SemanticID = gpuDiffStableToken(s, 28, "u")
	}
	for i := range g.Items {
		g.Items[i].SemanticID = fallback(g.Items[i])
	}
}

func gpuDiffDiscoverTabGroups(nodes []gpuDiffLiveNode) (groups []*gpuDiffTabGroup, popupIdx int) {
	popupIdx = gpuDiffActivePopupIndex(nodes)
	type gKey struct {
		cid  uint64
		cidx int
	}
	byKey := map[gKey]*gpuDiffTabGroup{}
	for i, n := range nodes {
		if !gpuDiffIsVisibleNode(n.Info) || (n.Info.Role != ui.RoleTab && !n.Info.Segment) || (popupIdx >= 0 && !gpuDiffHasAncestor(nodes, i, popupIdx)) || (gpuDiffNormalizeLabel(n.Info.Name) == "" && gpuDiffNormalizeLabel(n.Info.Description) == "") {
			continue
		}
		cIdx, cID, cName := gpuDiffTabGroupContainer(nodes, i)
		k := gKey{cid: cID}
		if cID == 0 {
			k.cidx = cIdx
		}
		g := byKey[k]
		if g == nil {
			g = &gpuDiffTabGroup{ContainerID: cID, ContainerName: cName, InitialIndex: -1}
			byKey[k], groups = g, append(groups, g)
		}
		it := gpuDiffTabItem{NodeID: n.ID, Role: n.Info.Role, Name: n.Info.Name, Description: n.Info.Description, Disabled: n.Info.Disabled, Active: n.Info.Selected || n.Info.Checked, IndexInGroup: len(g.Items)}
		if it.Active && g.InitialIndex < 0 {
			g.InitialIndex = it.IndexInGroup
		}
		g.Items = append(g.Items, it)
	}
	specs, groupOrd, semGroups, semCounts := gpuDiffSemanticTabGroups(), map[string]int{}, map[string]int{}, map[string]int{}
	for _, g := range groups {
		g.Initial = len(g.Items)
		gpuDiffResolveGroupSemantics(g, specs)
		g.GroupOrdinal = groupOrd[g.SemanticID]
		groupOrd[g.SemanticID]++
		if g.SemanticID != "" {
			semCounts[g.SemanticID]++
		}
		occ, seen := map[string]int{}, map[string]bool{}
		for i := range g.Items {
			id := g.Items[i].SemanticID
			g.Items[i].OccInGroup = occ[id]
			occ[id]++
			if !seen[id] {
				seen[id], semGroups[id] = true, semGroups[id]+1
			}
		}
	}
	used, semSeen := map[string]int{}, map[string]int{}
	for gi, g := range groups {
		prefix := fmt.Sprintf("group-%d", gi+1)
		if g.SemanticID != "" {
			if semSeen[g.SemanticID]++; semCounts[g.SemanticID] == 1 || semSeen[g.SemanticID] == 1 {
				prefix = g.SemanticID
			} else {
				prefix = fmt.Sprintf("%s-%d", g.SemanticID, semSeen[g.SemanticID])
			}
		}
		for i := range g.Items {
			base := g.Items[i].SemanticID
			if g.Items[i].OccInGroup > 0 {
				base = fmt.Sprintf("%s-%d", base, g.Items[i].OccInGroup+1)
			}
			if semGroups[g.Items[i].SemanticID] > 1 {
				base = prefix + "-" + base
			}
			cand := base
			for n := used[cand] + 1; used[cand] > 0; n++ {
				cand = fmt.Sprintf("%s-%d", base, n)
			}
			used[cand]++
			g.Items[i].Suffix = cand
		}
	}
	return groups, popupIdx
}

func gpuDiffRelocateTabNode(nodes []gpuDiffLiveNode, g *gpuDiffTabGroup, item gpuDiffTabItem) (gpuDiffLiveNode, bool) {
	popupIdx := gpuDiffActivePopupIndex(nodes)
	findByID := func(id uint64) (gpuDiffLiveNode, bool) {
		for i := range nodes {
			if nodes[i].ID == id && (popupIdx < 0 || gpuDiffHasAncestor(nodes, i, popupIdx)) {
				return nodes[i], true
			}
		}
		return gpuDiffLiveNode{}, false
	}
	if item.NodeID != 0 {
		if n, ok := findByID(item.NodeID); ok {
			return n, true
		}
	}
	curGroups, _ := gpuDiffDiscoverTabGroups(nodes)
	var matched *gpuDiffTabGroup
	for _, cg := range curGroups {
		if g.ContainerID != 0 && cg.ContainerID == g.ContainerID {
			matched = cg
			break
		}
		if matched == nil && cg.SemanticID == g.SemanticID && cg.GroupOrdinal == g.GroupOrdinal {
			matched = cg
		}
	}
	if matched == nil {
		return gpuDiffLiveNode{}, false
	}
	for _, ci := range matched.Items {
		if ci.SemanticID == item.SemanticID && ci.OccInGroup == item.OccInGroup {
			return findByID(ci.NodeID)
		}
	}
	if len(matched.Items) == g.Initial && item.IndexInGroup >= 0 && item.IndexInGroup < len(matched.Items) && matched.Items[item.IndexInGroup].Role == item.Role {
		return findByID(matched.Items[item.IndexInGroup].NodeID)
	}
	return gpuDiffLiveNode{}, false
}

func gpuDiffCrawlTabsAndSegmentsWith(sess *gpuDiffSession, tt *ui.Tester, prefix, group, theme string, w, h float32, tags []string, art *gpuDiffArtTracker, captureFn func(*ui.Tester, gpuDiffCaptureOpts)) gpuDiffTabCrawlReport {
	if captureFn == nil && sess != nil {
		captureFn = sess.capture
	}
	activeSnap := func(nodes []gpuDiffLiveNode) map[uint64]uint64 {
		gs, _ := gpuDiffDiscoverTabGroups(nodes)
		m := make(map[uint64]uint64, len(gs))
		for _, g := range gs {
			for _, it := range g.Items {
				if g.ContainerID != 0 && it.Active {
					m[g.ContainerID] = it.NodeID
					break
				}
			}
		}
		return m
	}
	groups, initPopupIdx := gpuDiffDiscoverTabGroups(gpuDiffSnapshotAccess(tt))
	rep := gpuDiffTabCrawlReport{ActivePopup: initPopupIdx >= 0, Groups: groups}
	sceneTags := append(slices.Clone(tags), "actions", "tabs")
	for _, g := range groups {
		clickedAny := false
		for _, target := range g.Items {
			if target.Disabled || target.Active {
				continue
			}
			sceneID := fmt.Sprintf("%s-tab-%s", prefix, target.Suffix)
			if sess != nil && !sess.matches(sceneID, group, sceneTags) && (sess.themeSuffix == "" || !sess.matches(sceneID+sess.themeSuffix, group, sceneTags)) {
				continue
			}
			beforeNodes := gpuDiffSnapshotAccess(tt)
			beforePopup, beforeActive := gpuDiffActivePopupIndex(beforeNodes) >= 0, activeSnap(beforeNodes)
			cur, ok := gpuDiffRelocateTabNode(beforeNodes, g, target)
			if !ok || !gpuDiffIsVisibleNode(cur.Info) || cur.Info.Disabled {
				rep.Errors = append(rep.Errors, fmt.Sprintf("tab %q (%s) missing before click", target.Name, sceneID))
				continue
			}
			tt.ClickAt(cur.Info.Bounds.Center())
			gpuDiffSettleWithArt(art, tt, 4)
			clickedAny = true

			afterNodes := gpuDiffSnapshotAccess(tt)
			if beforePopup && gpuDiffActivePopupIndex(afterNodes) < 0 {
				rep.Errors = append(rep.Errors, fmt.Sprintf("clicking tab %q (%s) dismissed active popup", target.Name, sceneID))
				continue
			}
			afterTarget, okAfter := gpuDiffRelocateTabNode(afterNodes, g, target)
			if !okAfter || !(afterTarget.Info.Selected || afterTarget.Info.Checked) {
				rep.Errors = append(rep.Errors, fmt.Sprintf("clicking tab %q (%s) did not activate target", target.Name, sceneID))
				continue
			}
			if prev := beforeActive[g.ContainerID]; prev != 0 && prev != afterTarget.ID && slices.ContainsFunc(afterNodes, func(n gpuDiffLiveNode) bool { return n.ID == prev && (n.Info.Selected || n.Info.Checked) }) {
				rep.Errors = append(rep.Errors, fmt.Sprintf("clicking tab %q (%s) left previous option active", target.Name, sceneID))
				continue
			}
			afterActive, mutated := activeSnap(afterNodes), false
			for otherCID, bAct := range beforeActive {
				if otherCID != g.ContainerID && afterActive[otherCID] != 0 && afterActive[otherCID] != bAct {
					rep.Errors = append(rep.Errors, fmt.Sprintf("clicking tab %q (%s) mutated unrelated group %d", target.Name, sceneID, otherCID))
					mutated = true
					break
				}
			}
			if mutated {
				continue
			}
			if captureFn != nil {
				captureFn(tt, gpuDiffCaptureOpts{ID: sceneID, Group: group, Kind: "action", Tags: slices.Clone(sceneTags), Description: fmt.Sprintf("%s: auto-clicked tab/segment %s (%q)", prefix, target.Suffix, target.Name), Width: w, Height: h, Theme: theme})
			}
			rep.Captured = append(rep.Captured, sceneID)
		}
		if clickedAny && g.InitialIndex >= 0 && g.InitialIndex < len(g.Items) {
			initItem := g.Items[g.InitialIndex]
			beforeRestore := gpuDiffSnapshotAccess(tt)
			beforePopup := gpuDiffActivePopupIndex(beforeRestore) >= 0
			curInit, ok := gpuDiffRelocateTabNode(beforeRestore, g, initItem)
			if !ok || !gpuDiffIsVisibleNode(curInit.Info) || curInit.Info.Disabled {
				rep.Errors = append(rep.Errors, fmt.Sprintf("group %q initial tab %q missing on restore", g.SemanticID, initItem.Name))
				continue
			}
			tt.ClickAt(curInit.Info.Bounds.Center())
			gpuDiffSettleWithArt(art, tt, 4)
			afterRestore := gpuDiffSnapshotAccess(tt)
			if beforePopup && gpuDiffActivePopupIndex(afterRestore) < 0 {
				rep.Errors = append(rep.Errors, fmt.Sprintf("restoring group %q dismissed active popup", g.SemanticID))
				continue
			}
			if rn, ok := gpuDiffRelocateTabNode(afterRestore, g, initItem); !ok || !(rn.Info.Selected || rn.Info.Checked) {
				rep.Errors = append(rep.Errors, fmt.Sprintf("restoring group %q failed to restore %q", g.SemanticID, initItem.Name))
				continue
			}
			rep.Restored++
		}
	}
	return rep
}

// In-memory contract test: 4-locale real semantic parity, collisions, popup scoping, and failure detection.

func TestGPUDiffTabsContract(t *testing.T) {
	ui.TakeTurn(t)
	want := []string{"search-tab-albums", "search-tab-songs", "search-tab-playlists", "search-tab-artists", "search-tab-music-videos", "search-tab-us", "queue-tab-active", "queue-tab-done", "queue-tab-failed", "tuning-tab-near", "tuning-tab-mid", "tuning-tab-far"}
	for _, loc := range locales.Supported {
		t.Setenv(gpuDiffLocaleEnv, loc)
		var ids []string
		rec := func(_ *ui.Tester, o gpuDiffCaptureOpts) { ids = append(ids, o.ID) }
		a, _ := newTestApp(remoteSettings())
		a.Theme, a.Screen, a.Store.Server.Accounts = "dark", ScreenHome, regionAccounts("jp", "us")
		art, cov := gpuDiffAttachDeterministicArt(a)
		a.Store.SetOmniText("meisekiha")
		a.Store.WantSearch("meisekiha")
		a.Store.Search.Result = &client.SearchResult{Albums: &client.HitGroup{Items: []client.SearchHit{{Type: "album", ID: "a1", Name: "A", ArtworkURL: cov}}}}
		a.Store.Search.Status = store.SearchReady
		tt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(tt, "dark", 1, true)
		gpuDiffSettleWithArt(art, tt, 4)
		if rep := gpuDiffCrawlTabsAndSegmentsWith(nil, tt, "search", "desktop", "dark", 1280, 800, nil, art, rec); len(rep.Errors) > 0 || len(rep.Groups) != 2 {
			t.Fatalf("locale=%s search: groups=%d errs=%v", loc, len(rep.Groups), rep.Errors)
		}
		tt.Close()

		var qIDs [2][]string
		for idx, cnt := range []int{3, 20} {
			qa, _ := newTestApp(remoteSettings())
			qa.Theme, qa.Screen = "dark", ScreenQueue
			qArt, qCov := gpuDiffAttachDeterministicArt(qa)
			gpuDiffPopulateQueueWall(qa, qCov, cnt)
			qtt := ui.NewTester(qa.View, 1280, 800)
			gpuDiffConfigureTester(qtt, "dark", 1, true)
			gpuDiffSettleWithArt(qArt, qtt, 5)
			if rep := gpuDiffCrawlTabsAndSegmentsWith(nil, qtt, "queue", "desktop", "dark", 1280, 800, nil, qArt, func(_ *ui.Tester, o gpuDiffCaptureOpts) { qIDs[idx] = append(qIDs[idx], o.ID) }); len(rep.Errors) > 0 {
				t.Fatalf("locale=%s queue(%d) errs=%v", loc, cnt, rep.Errors)
			}
			qtt.Close()
		}
		if !slices.Equal(qIDs[0], qIDs[1]) {
			t.Fatalf("locale=%s queue count drift: %v vs %v", loc, qIDs[0], qIDs[1])
		}
		ids = append(ids, qIDs[1]...)

		pa, pArt, _ := gpuDiffNewPlayerApp(t, "dark", true, true)
		pa.Player.Expanded.Set(true)
		ptt := ui.NewTester(pa.View, 1280, 800)
		gpuDiffConfigureTester(ptt, "dark", 1, true)
		gpuDiffSettleWithArt(pArt, ptt, 5)
		ptt.MoveTo(ui.Point{X: 640, Y: 400})
		gpuDiffSettle(ptt, 4)
		if err := ptt.Click(locales.PlayerSpatial()); err != nil {
			t.Fatalf("locale=%s open spatial: %v", loc, err)
		}
		gpuDiffSettle(ptt, 5)
		if err := ptt.Click(locales.PlayerSpatialControls()); err != nil {
			t.Fatalf("locale=%s open tuning: %v", loc, err)
		}
		gpuDiffSettle(ptt, 4)
		if rep := gpuDiffCrawlTabsAndSegmentsWith(nil, ptt, "tuning", "desktop", "dark", 1280, 800, nil, nil, rec); len(rep.Errors) > 0 || !rep.ActivePopup {
			t.Fatalf("locale=%s tuning: activePopup=%v errs=%v", loc, rep.ActivePopup, rep.Errors)
		}
		ptt.Key(0, ui.KeyEscape)
		gpuDiffSettle(ptt, 4)
		if gpuDiffActivePopupIndex(gpuDiffSnapshotAccess(ptt)) >= 0 {
			t.Fatalf("locale=%s Esc did not dismiss popover", loc)
		}
		ptt.SetLocale("")
		ptt.Close()
		if !slices.Equal(ids, want) {
			t.Errorf("locale=%s tab IDs=%v want=%v", loc, ids, want)
		}
	}

	g1, g2, g3 := ui.NewSignal(0), ui.NewSignal(0), ui.NewSignal(0)
	tabBtn := func(sig *ui.Signal[int], idx int, lbl string) {
		ui.ButtonBase().Role(ui.RoleTab).Label(lbl).Selected(func() bool { return sig.Get() == idx }).Style(style.Width(90), style.Height(24)).OnClick(func() { sig.Set(idx) })
	}
	tt := stillTester(func() {
		ui.Column().Style(style.Padding(6), style.Gap(5)).Children(func() {
			ui.Row().Role(ui.RoleTabList).Label("Primary").Style(style.Gap(4)).Children(func() { tabBtn(g1, 0, "全部"); tabBtn(g1, 1, "相同"); tabBtn(g1, 2, "相同") })
			ui.Row().Role(ui.RoleTabList).Label("Secondary").Style(style.Gap(4)).Children(func() { tabBtn(g2, 0, "全部"); tabBtn(g2, 1, "相同") })
			ui.Row().Role(ui.RoleTabList).Style(style.Gap(4)).Children(func() {
				tabBtn(g3, 0, "长标签甲")
				tabBtn(g3, 1, "very-long-ascii-tab-prefix-name-alpha")
				tabBtn(g3, 2, "very-long-ascii-tab-prefix-name-beta")
			})
		})
	}, 460, 140)
	defer tt.Close()
	tt.Frame()
	rep := gpuDiffCrawlTabsAndSegmentsWith(nil, tt, "dup", "desktop", "dark", 460, 140, nil, nil, nil)
	if len(rep.Errors) > 0 || len(rep.Captured) != 5 || rep.Restored != 3 || g1.Peek() != 0 || g2.Peek() != 0 || g3.Peek() != 0 {
		t.Fatalf("dup/CJK tabs failed: cap=%v restored=%d errs=%v", rep.Captured, rep.Restored, rep.Errors)
	}
	seen := map[string]bool{}
	for _, id := range rep.Captured {
		if seen[id] || strings.Contains(id, "unnamed") {
			t.Fatalf("bad tab ID %q", id)
		}
		seen[id] = true
	}
	sess := &gpuDiffSession{t: t, themeSuffix: "-light", filter: map[string]bool{rep.Captured[0] + "-light": true}, seenIDs: map[string]bool{}}
	if fRep := gpuDiffCrawlTabsAndSegmentsWith(sess, tt, "dup", "desktop", "light", 460, 140, nil, nil, func(*ui.Tester, gpuDiffCaptureOpts) {}); len(fRep.Errors) > 0 || !slices.Equal(fRep.Captured, rep.Captured[:1]) {
		t.Fatalf("theme-suffix filter failed: cap=%v errs=%v", fRep.Captured, fRep.Errors)
	}
	occSel, noopSel, lockSel, locked := ui.NewSignal(0), ui.NewSignal(0), ui.NewSignal(0), false
	ttOcc := stillTester(func() {
		ui.Box().Style(style.Position(style.Relative), style.Width(320), style.Height(70)).Children(func() {
			ui.Row().Style(style.Padding(10)).Children(func() { ui.Segmented(occSel, "Alpha", "Beta", "Gamma") })
			ui.Box().OnClick(func() {}).Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Width(320), style.Height(70))
		})
	}, 320, 70)
	defer ttOcc.Close()
	gpuDiffSettle(ttOcc, 2)
	if oRep := gpuDiffCrawlTabsAndSegmentsWith(nil, ttOcc, "occ", "desktop", "dark", 320, 70, nil, nil, nil); len(oRep.Captured) != 0 || len(oRep.Errors) < 2 {
		t.Fatalf("occluded tab not rejected: cap=%v errs=%v", oRep.Captured, oRep.Errors)
	}
	ttFail := stillTester(func() {
		ui.Watch(noopSel.Get, func(v, _ int) {
			if v == 1 {
				noopSel.Set(0)
			}
		})
		ui.Watch(lockSel.Get, func(v, _ int) {
			if v == 1 {
				locked = true
			} else if v == 0 && locked {
				lockSel.Set(1)
			}
		})
		ui.Column().Style(style.Padding(8), style.Gap(6)).Children(func() {
			ui.Segmented(noopSel, "First", "Broken", "Working").Label("NoOp")
			ui.Segmented(lockSel, "Initial", "Target").Label("Restore")
		})
	}, 360, 110)
	defer ttFail.Close()
	gpuDiffSettle(ttFail, 2)
	if fRep := gpuDiffCrawlTabsAndSegmentsWith(nil, ttFail, "fail", "desktop", "dark", 360, 110, nil, nil, nil); len(fRep.Captured) != 2 || len(fRep.Errors) != 2 {
		t.Fatalf("expected 2 captured + 2 errors; got cap=%v errs=%v", fRep.Captured, fRep.Errors)
	}
}
