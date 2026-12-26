//go:build !js

package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/region"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

// Shared access-tree, region normalization, and stable-token helpers (reused by tabs).

type gpuDiffLiveNode struct {
	Index, Parent int
	ID            uint64
	Info          ui.AccessInfo
	Raw           ui.Rect
}

// The head probes are overlaid onto base, which may predate MyGo #4236.
// Both versions expose AccessAll. Only the source of node identity, parent
// and unclipped geometry differs. Never silently drop these from a comparison.
func gpuDiffSnapshotAccess(tt *ui.Tester) []gpuDiffLiveNode {
	all := tt.AccessAll()
	nodes := make([]gpuDiffLiveNode, len(all))
	if access := reflect.ValueOf(tt).MethodByName("Access"); access.IsValid() {
		legacy := access.Call(nil)[0].Elem().FieldByName("Nodes")
		if legacy.Len() != len(all) {
			panic("inconsistent MyGo access snapshots")
		}
		for i, info := range all {
			n := legacy.Index(i)
			b := n.FieldByName("Bounds")
			nodes[i] = gpuDiffLiveNode{
				Index: i, Parent: int(n.FieldByName("Parent").Int()), ID: n.FieldByName("ID").Uint(), Info: info,
				Raw: ui.Rect{X: float32(b.FieldByName("X").Float()), Y: float32(b.FieldByName("Y").Float()),
					W: float32(b.FieldByName("W").Float()), H: float32(b.FieldByName("H").Float())},
			}
		}
		return nodes
	}

	byID := make(map[uint64]int, len(all))
	for i, info := range all {
		n := reflect.ValueOf(info)
		id := n.FieldByName("ID").Uint()
		byID[id] = i
		nodes[i] = gpuDiffLiveNode{Index: i, Parent: -1, ID: id, Info: info, Raw: n.FieldByName("UnclippedBounds").Interface().(ui.Rect)}
	}
	for i := range all {
		if id := reflect.ValueOf(all[i]).FieldByName("ParentID").Uint(); id != 0 {
			parent, ok := byID[id]
			if !ok {
				panic("missing MyGo access parent")
			}
			nodes[i].Parent = parent
		}
	}
	return nodes
}

func gpuDiffIsVisibleNode(info ui.AccessInfo) bool {
	return !info.Offscreen && info.Bounds.W > 0 && info.Bounds.H > 0
}

func gpuDiffActivePopupIndex(nodes []gpuDiffLiveNode) int {
	idx := -1
	for i := range nodes {
		if nodes[i].Info.Role == ui.RolePopup && gpuDiffIsVisibleNode(nodes[i].Info) {
			idx = i
		}
	}
	return idx
}

func gpuDiffHasAncestor(nodes []gpuDiffLiveNode, idx, ancestorIdx int) bool {
	for cur, steps := idx, 0; ancestorIdx >= 0 && cur >= 0 && cur < len(nodes) && steps <= len(nodes); cur, steps = nodes[cur].Parent, steps+1 {
		if cur == ancestorIdx {
			return true
		}
	}
	return ancestorIdx < 0
}

func gpuDiffNormalizeLabel(s string) string { return strings.Join(strings.Fields(s), " ") }

var (
	gpuDiffRegionMu    sync.Mutex
	gpuDiffRegionCache = map[string]map[string]string{}
)

func gpuDiffRegionCodeForLabel(label string) (string, bool) {
	low := strings.ToLower(gpuDiffNormalizeLabel(label))
	if low == "" {
		return "", false
	}
	loc := locales.Current()
	gpuDiffRegionMu.Lock()
	byName := gpuDiffRegionCache[loc]
	if byName == nil {
		byName = map[string]string{}
		for a := byte('a'); a <= 'z'; a++ {
			for b := byte('a'); b <= 'z'; b++ {
				code := string([]byte{a, b})
				if name := strings.ToLower(gpuDiffNormalizeLabel(region.Name(code))); name != "" && name != code && byName[name] == "" {
					byName[name] = code
				}
			}
		}
		gpuDiffRegionCache[loc] = byName
	}
	gpuDiffRegionMu.Unlock()
	code, ok := byName[low]
	return code, ok
}

func gpuDiffNormalizeRegionLabel(s string) string {
	s = gpuDiffNormalizeLabel(s)
	if idx := strings.LastIndex(s, " · "); idx > 0 {
		if left, right := strings.TrimSpace(s[:idx]), strings.TrimSpace(s[idx+len(" · "):]); left != "" {
			if code, ok := gpuDiffRegionCodeForLabel(right); ok {
				return left + " · " + code
			}
		}
	}
	return s
}

func gpuDiffStableToken(raw string, maxStem int, emptyPrefix string) string {
	canonical := gpuDiffNormalizeLabel(raw)
	if canonical == "" {
		return emptyPrefix
	}
	var b strings.Builder
	prevDash, lossy := false, false
	for _, r := range strings.ToLower(canonical) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else {
			lossy = lossy || r > 0x7f
			if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	stem := strings.Trim(b.String(), "-")
	truncated := maxStem > 0 && len(stem) > maxStem
	if truncated {
		stem = strings.TrimRight(stem[:maxStem], "-")
	}
	if !lossy && !truncated && stem != "" {
		return stem
	}
	sum := sha256.Sum256([]byte(canonical))
	tag := hex.EncodeToString(sum[:4])
	if stem == "" {
		return emptyPrefix + "-" + tag
	}
	return stem + "-" + tag
}

// Product-driven control safety policy & semantic key resolution.

const (
	gpuDiffSlotSentinel      = "\x00SLOT\x00"
	gpuDiffMaxControlStemLen = 44
)

var (
	gpuDiffUnsafeOnce  sync.Once
	gpuDiffUnsafeExact = map[string]bool{}
	gpuDiffUnsafeTpls  [][2]string
	gpuDiffUnsafeVerbs []string
)

func gpuDiffInitUnsafe() {
	gpuDiffUnsafeOnce.Do(func() {
		seen := map[string]bool{}
		verbFns := []func(locales.Messages) string{
			(locales.Messages).ActionDelete, (locales.Messages).ActionRemove, (locales.Messages).ActionClear,
			(locales.Messages).AccountResetConfirmVerb, (locales.Messages).ActionLogOut, (locales.Messages).ActionRestart,
			(locales.Messages).ActionExport, (locales.Messages).ActionImportConfig, (locales.Messages).SettingsCLIUninstall,
			(locales.Messages).ActionStartOver, (locales.Messages).ActionDiscard, (locales.Messages).CdnOptTrigger,
			(locales.Messages).ActionRevealFinder, (locales.Messages).ActionShowExplorer, (locales.Messages).AccountAdd,
			(locales.Messages).UpdatesInstall, (locales.Messages).UpdatesRestartNow, (locales.Messages).UpdatesCheckNow,
			(locales.Messages).ActionCopyLink, (locales.Messages).ActionCopyPath, (locales.Messages).LibrarySyncNow,
		}
		for _, loc := range locales.Supported {
			m := locales.In(loc)
			for _, fn := range verbFns {
				if v := gpuDiffNormalizeLabel(fn(m)); v != "" {
					gpuDiffUnsafeExact[v] = true
					if loc != "en" && strings.IndexFunc(v, func(r rune) bool { return r > 0x7f }) >= 0 && !seen[v] {
						seen[v], gpuDiffUnsafeVerbs = true, append(gpuDiffUnsafeVerbs, v)
					}
				}
			}
			gpuDiffUnsafeExact[gpuDiffNormalizeLabel(m.ActionDownload())] = true
			gpuDiffUnsafeExact[gpuDiffNormalizeLabel(m.ActionDownloadAgain())] = true
			for _, fn := range []func(locales.Messages, string) string{(locales.Messages).HookTestLabel, (locales.Messages).TileDownloadItem} {
				if pre, suf, ok := strings.Cut(fn(m, gpuDiffSlotSentinel), gpuDiffSlotSentinel); ok {
					gpuDiffUnsafeTpls = append(gpuDiffUnsafeTpls, [2]string{pre, suf})
				}
			}
		}
	})
}

func gpuDiffSafeControlKey(role ui.AccessRole, norm string) (string, bool) {
	for i := range configFields {
		f := &configFields[i]
		roleOK := role == 0 || ((f.kind == fieldSwitch || f.kind == fieldALACBroken) && role == ui.RoleSwitch) || (f.kind == fieldSelect && (role == ui.RolePopUpButton || role == ui.RoleComboBox))
		if roleOK && gpuDiffNormalizeLabel(f.Label()) == norm {
			if f.kind == fieldALACBroken {
				return "download-alac-broken-tag", true
			}
			return strings.ReplaceAll(f.key, ".", "-"), true
		}
	}
	for _, c := range [][2]string{
		{"hooks-run", locales.HookRunHooks()}, {"hook-skip-empty", locales.HookSkipEmpty()},
		{"app-language", locales.SettingsLanguageLabel()}, {"settings-notify", locales.SettingsNotifyTitle()},
		{"settings-keep-awake", locales.SettingsKeepAwakeTitle()}, {"updates-auto-check", locales.UpdatesAutoCheckTitle()},
		{"updates-auto-download", locales.UpdatesAutoDownloadTitle()}, {"updates-include-prereleases", locales.UpdatesPrereleasesTitle()},
		{"theme-system-accent", locales.SettingsThemeFollowOSAccent()}, {"theme-unified-tiles", locales.SettingsThemeUnifiedTiles()},
		{"sync-guide-also-master", locales.SyncGuideAlsoEnableMaster()}, {"recognize-autoplay", locales.RecognizeAutoPlay()},
		{"lyrics-save-ttml", locales.FieldLyricsTTML()}, {"lyrics-save-lrc", locales.FieldLyricsLRC()},
		{"upgrade-preserve-mtime", locales.UpgradePreserveMtimeLabel()}, {"player-stream-quality", locales.PlayerStreamQuality()},
		{"player-policy", locales.PlayerPolicy()}, {"player-atmos", "Dolby Atmos"},
		{"player-spatial-output", locales.PlayerSpatialOutput()}, {"player-history", locales.PlayerHistory()},
		{"player-output", locales.PlayerOutput()}, {"player-transition", locales.PlayerTransition()},
		{"player-soundcheck", locales.PlayerSoundCheck()}, {"player-rate", locales.PlayerRateTitle()},
		{"player-lyric-size", locales.PlayerLyricSize()}, {"player-cache", locales.PlayerCache()},
		{"player-notch", locales.PlayerNotchShow()}, {"player-notch-activity", locales.PlayerNotchActivity()},
		{"player-notch-virtual", locales.PlayerNotchVirtual()}, {"upgrade-welcome-share-ext", locales.SettingsShareExtTitle()},
		{"theme-pair-light", locales.SettingsThemePairingLight()}, {"theme-pair-dark", locales.SettingsThemePairingDark()},
		{"demo-version", locales.DemoVersion()}, {"demo-database", locales.DemoDatabase()},
		{"player-spatial-dynamics", locales.PlayerSpatialDynamics()}, {"player-spatial-head-model", locales.PlayerSpatialHeadModel()},
	} {
		if gpuDiffNormalizeLabel(c[1]) == norm {
			return c[0], true
		}
	}
	cutSlot := func(fmtStr, sent string) (string, bool) {
		pre, suf, ok := strings.Cut(fmtStr, sent)
		if !ok || len(norm) <= len(pre)+len(suf) || !strings.HasPrefix(norm, pre) || !strings.HasSuffix(norm, suf) {
			return "", false
		}
		arg := strings.TrimSpace(norm[len(pre) : len(norm)-len(suf)])
		return arg, arg != ""
	}
	for _, tpl := range []struct {
		key, fmtStr string
		normReg     bool
	}{
		{"account-library-sync", locales.AccountLibrarySyncFor(gpuDiffSlotSentinel), true},
		{"account-apple-library", locales.AccountAppleLibraryFor(gpuDiffSlotSentinel), true},
		{"toggle-on", locales.HookToggleOn(gpuDiffSlotSentinel), false},
		{"toggle-on", locales.RuleToggleOn(gpuDiffSlotSentinel), false},
	} {
		if arg, ok := cutSlot(tpl.fmtStr, gpuDiffSlotSentinel); ok {
			if tpl.normReg {
				arg = gpuDiffNormalizeRegionLabel(arg)
			}
			return tpl.key + ":" + arg, true
		}
	}
	if mid, ok := cutSlot(gpuDiffNormalizeLabel(locales.QueueClearIncludeRunning(987654321)), "987654321"); ok {
		if _, err := strconv.Atoi(mid); err == nil {
			return "queue-clear-include-running", true
		}
	}
	return "", false
}

func gpuDiffControlSafeToClick(name string) bool {
	norm := gpuDiffNormalizeLabel(name)
	if norm == "" {
		return false
	}
	if _, ok := gpuDiffSafeControlKey(0, norm); ok {
		return true
	}
	gpuDiffInitUnsafe()
	if gpuDiffUnsafeExact[norm] || norm == gpuDiffNormalizeLabel(locales.AccountDeviceUnbind()) || norm == gpuDiffNormalizeLabel(locales.SetupUpgradeClearAction()) {
		return false
	}
	for _, tpl := range gpuDiffUnsafeTpls {
		if len(norm) > len(tpl[0])+len(tpl[1]) && strings.HasPrefix(norm, tpl[0]) && strings.HasSuffix(norm, tpl[1]) {
			return false
		}
	}
	tokenize := func(s string) []string {
		var out []string
		var cur strings.Builder
		for _, r := range strings.ToLower(s) {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || (r == '-' && cur.String() == "auto") {
				cur.WriteRune(r)
			} else if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		}
		if cur.Len() > 0 {
			out = append(out, cur.String())
		}
		return out
	}
	tokens := tokenize(norm)
	for _, list := range [][]string{gpuDiffUnsafeActionKeywords, {"log out", "check for updates", "start over", "unbind", "discard"}} {
		for _, kw := range list {
			kwToks := tokenize(kw)
			for i := 0; len(kwToks) > 0 && i <= len(tokens)-len(kwToks); i++ {
				if slices.Equal(tokens[i:i+len(kwToks)], kwToks) && !((kw == "check for updates" || kw == "check for update") && i+len(kwToks) < len(tokens) && tokens[i+len(kwToks)] == "automatically") {
					return false
				}
			}
		}
	}
	if strings.IndexFunc(norm, func(r rune) bool { return r > 0x7f }) >= 0 {
		for _, verb := range gpuDiffUnsafeVerbs {
			if strings.Contains(norm, verb) {
				return false
			}
		}
	}
	return true
}

// Access signature, settings section band, discovery, restoration, and crawler.

func gpuDiffBuildAccessSignature(tt *ui.Tester) string {
	return gpuDiffFormatAccessSignature(gpuDiffSnapshotAccess(tt), false, 0, 0, 0)
}

func gpuDiffSectionAccessSignature(tt *ui.Tester, prefix string, tags []string, minX float32) string {
	nodes := gpuDiffSnapshotAccess(tt)
	if b := gpuDiffComputeSectionBand(nodes, prefix, tags, minX); b.active && b.found {
		return gpuDiffFormatAccessSignature(nodes, true, minX, b.minY, b.maxY)
	}
	return gpuDiffFormatAccessSignature(nodes, false, 0, 0, 0)
}

func gpuDiffFormatAccessSignature(nodes []gpuDiffLiveNode, scoped bool, minX, minY, maxY float32) string {
	var b strings.Builder
	for _, n := range nodes {
		info := n.Info
		if !gpuDiffIsVisibleNode(info) {
			continue
		}
		overlay := info.Role == ui.RoleDialog || info.Role == ui.RoleAlertDialog || info.Role == ui.RoleList || info.Role == ui.RoleMenuItem || info.Role == ui.RoleMenuItemCheckBox || info.Role == ui.RoleMenuItemRadio
		if scoped && !overlay && (info.Bounds.X < minX || info.Bounds.Center().Y < minY || info.Bounds.Center().Y >= maxY) {
			continue
		}
		fmt.Fprintf(&b, "%d:%s:%s:%t:%t:%t:%t:%t\n", int(info.Role), strconv.Quote(info.Name), strconv.Quote(info.Value), info.Checked, info.Mixed, info.Expanded, info.Selected, info.Disabled)
	}
	return b.String()
}

type gpuDiffSectionBand struct {
	active, found bool
	minY, maxY    float32
}

func (b gpuDiffSectionBand) contains(info ui.AccessInfo) bool {
	return !b.active || (b.found && info.Bounds.Center().Y >= b.minY && info.Bounds.Center().Y < b.maxY)
}

func gpuDiffComputeSectionBand(nodes []gpuDiffLiveNode, prefix string, tags []string, minX float32) gpuDiffSectionBand {
	unbounded := gpuDiffSectionBand{found: true, minY: -math.MaxFloat32, maxY: math.MaxFloat32}
	if !slices.Contains(tags, "settings-auto") && !strings.HasPrefix(prefix, "auto-settings-") {
		return unbounded
	}
	targetLabel, navHeadings := "", map[string]bool{}
	for _, grp := range settingsNav {
		for _, pg := range grp.pages {
			id := pg.id
			if id == "" {
				id = "status"
			}
			lbl := gpuDiffNormalizeLabel(pg.label())
			navHeadings[lbl] = lbl != ""
			if targetLabel == "" && (strings.HasPrefix(prefix, "auto-settings-"+id+"-") || prefix == "auto-settings-"+id || slices.Contains(tags, id)) {
				targetLabel = lbl
			}
		}
	}
	var ys []float32
	minY, found := float32(0), false
	for _, n := range nodes {
		if gpuDiffIsVisibleNode(n.Info) && n.Info.Bounds.X >= minX && n.Info.Role == ui.RoleHeading && n.Info.Level == 1 && navHeadings[gpuDiffNormalizeLabel(n.Info.Name)] {
			ys = append(ys, n.Info.Bounds.Y)
			if !found && gpuDiffNormalizeLabel(n.Info.Name) == targetLabel {
				minY, found = n.Info.Bounds.Y, true
			}
		}
	}
	if targetLabel == "" || len(ys) == 0 {
		return unbounded
	}
	if !found {
		return gpuDiffSectionBand{active: true}
	}
	maxY := float32(math.MaxFloat32)
	for _, y := range ys {
		if y > minY+1 && y < maxY {
			maxY = y
		}
	}
	return gpuDiffSectionBand{active: true, found: true, minY: minY, maxY: maxY}
}

type gpuDiffControlCandidate struct {
	nodeID                        uint64
	info                          ui.AccessInfo
	normName, baseToken, actionID string
	sameKeyOccur                  int
}

type gpuDiffCrawledControl struct {
	ID, RawName                                                              string
	Role                                                                     ui.AccessRole
	HitObserved, Restored, DialogOpened, PopupOpened, Isolated, ExternalSide bool
}

func gpuDiffDiscoverControlCandidates(nodes []gpuDiffLiveNode, prefix string, tags []string, maxControls int, minX float32, seenIDs map[string]bool, themeSuffix string) []gpuDiffControlCandidate {
	band := gpuDiffComputeSectionBand(nodes, prefix, tags, minX)
	if band.active && !band.found {
		return nil
	}
	type rnKey struct {
		r ui.AccessRole
		n string
	}
	occByKey, rolesPerTok := map[rnKey]int{}, map[string]map[ui.AccessRole]bool{}
	var cands []gpuDiffControlCandidate
	for _, n := range nodes {
		info := n.Info
		okRole := info.Role == ui.RoleSwitch || info.Role == ui.RoleCheckBox || info.Role == ui.RolePopUpButton || info.Role == ui.RoleComboBox || (info.Role == ui.RoleToggleButton && !info.Segment)
		norm := gpuDiffNormalizeLabel(info.Name)
		if !gpuDiffIsVisibleNode(info) || info.Disabled || info.Bounds.X < minX || !band.contains(info) || !okRole || norm == "" {
			continue
		}
		occ := occByKey[rnKey{info.Role, norm}]
		occByKey[rnKey{info.Role, norm}] = occ + 1
		if !gpuDiffControlSafeToClick(info.Name) {
			continue
		}
		sem, ok := gpuDiffSafeControlKey(info.Role, norm)
		if !ok {
			sem = gpuDiffNormalizeRegionLabel(norm)
		}
		tok := gpuDiffStableToken(sem, gpuDiffMaxControlStemLen, "ctrl")
		if rolesPerTok[tok] == nil {
			rolesPerTok[tok] = map[ui.AccessRole]bool{}
		}
		rolesPerTok[tok][info.Role] = true
		cands = append(cands, gpuDiffControlCandidate{nodeID: n.ID, info: info, normName: norm, baseToken: tok, sameKeyOccur: occ})
		if maxControls > 0 && len(cands) >= maxControls {
			break
		}
	}
	used, tokCount := map[string]bool{}, map[string]int{}
	for i := range cands {
		tok := cands[i].baseToken
		if len(rolesPerTok[tok]) > 1 {
			tok += "-" + gpuDiffRoleName(cands[i].info.Role)
		}
		if tokCount[tok]++; tokCount[tok] > 1 {
			tok = fmt.Sprintf("%s-%d", tok, tokCount[tok])
		}
		id := fmt.Sprintf("%s-act-%s", prefix, tok)
		for s := 2; used[id] || seenIDs[id] || (themeSuffix != "" && seenIDs[id+themeSuffix]); s++ {
			id = fmt.Sprintf("%s-act-%s-%d", prefix, tok, s)
		}
		used[id], cands[i].actionID = true, id
	}
	return cands
}

func gpuDiffLocateControl(tt *ui.Tester, cand gpuDiffControlCandidate, isolated bool, prefix string, tags []string, minX float32) (ui.AccessInfo, bool) {
	nodes := gpuDiffSnapshotAccess(tt)
	band := gpuDiffComputeSectionBand(nodes, prefix, tags, minX)
	if band.active && !band.found {
		return ui.AccessInfo{}, false
	}
	var matches []ui.AccessInfo
	for _, n := range nodes {
		info := n.Info
		if !gpuDiffIsVisibleNode(info) || info.Disabled || info.Bounds.X < minX || !band.contains(info) || info.Role != cand.info.Role || gpuDiffNormalizeLabel(info.Name) != cand.normName {
			continue
		}
		if !isolated && cand.nodeID != 0 && n.ID == cand.nodeID {
			return info, true
		}
		matches = append(matches, info)
	}
	if len(matches) == 0 {
		return ui.AccessInfo{}, false
	}
	if cand.sameKeyOccur < len(matches) {
		return matches[cand.sameKeyOccur], true
	}
	best, dist2 := matches[0], func(a, b ui.Point) float32 { dx, dy := a.X-b.X, a.Y-b.Y; return dx*dx + dy*dy }
	for _, m := range matches[1:] {
		if dist2(m.Bounds.Center(), cand.info.Bounds.Center()) < dist2(best.Bounds.Center(), cand.info.Bounds.Center()) {
			best = m
		}
	}
	return best, true
}

func gpuDiffCountSurfaces(nodes []gpuDiffLiveNode) (dialogs, popups int) {
	for _, n := range nodes {
		if !gpuDiffIsVisibleNode(n.Info) {
			continue
		}
		switch n.Info.Role {
		case ui.RoleDialog, ui.RoleAlertDialog:
			dialogs++
		case ui.RoleList, ui.RoleMenuItem, ui.RoleMenuItemCheckBox, ui.RoleMenuItemRadio:
			popups++
		case ui.RolePopUpButton, ui.RoleComboBox:
			if n.Info.Expanded {
				popups++
			}
		}
	}
	return dialogs, popups
}

func gpuDiffRestoreControlSurface(tt *ui.Tester, cand gpuDiffControlCandidate, before ui.AccessInfo, beforeSig, beforeBandSig string, beforeD, beforeP int, prefix string, tags []string, minX float32) bool {
	cnt := func() (int, int) { return gpuDiffCountSurfaces(gpuDiffSnapshotAccess(tt)) }
	loc := func() (ui.AccessInfo, bool) { return gpuDiffLocateControl(tt, cand, false, prefix, tags, minX) }
	dismissDialogs := func() {
		for range 3 {
			if d, _ := cnt(); d <= beforeD {
				return
			}
			tt.Key(0, ui.KeyEscape)
			gpuDiffSettle(tt, 4)
		}
		if d, _ := cnt(); d > beforeD {
			cancels := []string{gpuDiffNormalizeLabel(locales.ActionCancel()), gpuDiffNormalizeLabel(locales.ActionClose())}
			for _, n := range gpuDiffSnapshotAccess(tt) {
				if n.Info.Role == ui.RoleButton && gpuDiffIsVisibleNode(n.Info) && !n.Info.Disabled && slices.Contains(cancels, gpuDiffNormalizeLabel(n.Info.Name)) {
					tt.ClickAt(n.Info.Bounds.Center())
					gpuDiffSettle(tt, 4)
					return
				}
			}
		}
	}
	dismissDialogs()
	role, isPopup := cand.info.Role, cand.info.Role == ui.RolePopUpButton || cand.info.Role == ui.RoleComboBox
	if _, p := cnt(); p > beforeP {
		tt.Key(0, ui.KeyEscape)
		gpuDiffSettle(tt, 3)
	} else if cur2, ok := loc(); isPopup && ok && cur2.Expanded {
		tt.Key(0, ui.KeyEscape)
		gpuDiffSettle(tt, 3)
	}
	if cur2, ok := loc(); role == ui.RoleComboBox && ok && cur2.Focused {
		if d, _ := cnt(); d == beforeD {
			tt.Key(0, ui.KeyEscape)
			gpuDiffSettle(tt, 2)
		}
	}
	if isPopup {
		if _, p := cnt(); p > beforeP {
			if cur2, ok := loc(); ok {
				tt.ClickAt(cur2.Bounds.Center())
				gpuDiffSettle(tt, 3)
			}
		}
	} else if d, _ := cnt(); d <= beforeD {
		if cur2, ok := loc(); ok && (cur2.Checked != before.Checked || cur2.Mixed != before.Mixed || gpuDiffSectionAccessSignature(tt, prefix, tags, minX) != beforeBandSig) {
			tt.ClickAt(cur2.Bounds.Center())
			gpuDiffSettle(tt, 4)
			dismissDialogs()
		}
	}
	tt.MoveTo(ui.Point{X: 4, Y: 4})
	gpuDiffSettle(tt, 3)
	if curD, curP := cnt(); curD != beforeD || curP > beforeP {
		return false
	}
	if gpuDiffBuildAccessSignature(tt) == beforeSig || gpuDiffSectionAccessSignature(tt, prefix, tags, minX) == beforeBandSig {
		return true
	}
	cur2, ok := loc()
	return role == ui.RoleCheckBox && before.Mixed && ok && !cur2.Checked
}

func gpuDiffCrawlDiscoveredControlsImpl(sess *gpuDiffSession, tt *ui.Tester, prefix, group, theme string, w, h float32, tags []string, maxControls int, minX float32, fresh ...func() *ui.Tester) {
	results := gpuDiffCrawlDiscoveredControlsWith(sess, nil, tt, prefix, group, theme, w, h, tags, maxControls, minX, fresh...)
	if sess == nil || sess.t == nil {
		return
	}
	for _, r := range results {
		if r.ExternalSide {
			sess.t.Errorf("%s: auto-control %s %q triggered unexpected external side effect", r.ID, gpuDiffRoleName(r.Role), r.RawName)
		}
		if !r.HitObserved {
			sess.t.Errorf("%s: auto-control %s %q did not change UI state after click", r.ID, gpuDiffRoleName(r.Role), r.RawName)
		}
		if !r.Isolated && !r.Restored {
			sess.t.Errorf("%s: auto-control %s %q failed to restore surface", r.ID, gpuDiffRoleName(r.Role), r.RawName)
		}
	}
}

func gpuDiffCrawlDiscoveredControlsWith(sess *gpuDiffSession, captureFn func(*ui.Tester, gpuDiffCaptureOpts), tt *ui.Tester, prefix, group, theme string, w, h float32, tags []string, maxControls int, minX float32, fresh ...func() *ui.Tester) []gpuDiffCrawledControl {
	var seen map[string]bool
	var freshFn func() *ui.Tester
	themeSuffix := ""
	if sess != nil {
		seen, themeSuffix = sess.seenIDs, sess.themeSuffix
		if captureFn == nil {
			captureFn = sess.capture
		}
	}
	for _, fn := range fresh {
		if fn != nil {
			freshFn = fn
			break
		}
	}
	actTags := append(slices.Clone(tags), "actions", "auto-control")
	var results []gpuDiffCrawledControl
	for _, cand := range gpuDiffDiscoverControlCandidates(gpuDiffSnapshotAccess(tt), prefix, tags, maxControls, minX, seen, themeSuffix) {
		if sess != nil && !sess.matches(cand.actionID, group, actTags) && !sess.matches(cand.actionID+themeSuffix, group, actTags) {
			continue
		}
		actTT, isolated := tt, false
		if freshFn != nil {
			if created := freshFn(); created != nil {
				actTT, isolated = created, true
			}
		}
		loc := func() (ui.AccessInfo, bool) {
			return gpuDiffLocateControl(actTT, cand, isolated, prefix, actTags, minX)
		}
		cur, ok := loc()
		if !ok {
			if isolated {
				actTT.Close()
			}
			continue
		}
		beforeSig, beforeBandSig := gpuDiffBuildAccessSignature(actTT), gpuDiffSectionAccessSignature(actTT, prefix, actTags, minX)
		beforeD, beforeP := gpuDiffCountSurfaces(gpuDiffSnapshotAccess(actTT))
		beforeURLs, beforeClip := len(actTT.OpenedURLs()), actTT.Clipboard()

		actTT.MoveTo(cur.Bounds.Center())
		gpuDiffSettle(actTT, 2)
		if live, ok := loc(); ok {
			cur = live
		}
		actTT.ClickAt(cur.Bounds.Center())
		gpuDiffSettle(actTT, 3)
		if cand.info.Role == ui.RoleComboBox {
			_, p := gpuDiffCountSurfaces(gpuDiffSnapshotAccess(actTT))
			if ca, found := loc(); (!found || !ca.Expanded) && p <= beforeP {
				actTT.Key(0, ui.KeyDown)
				gpuDiffSettle(actTT, 3)
			}
		}

		afterSig := gpuDiffBuildAccessSignature(actTT)
		afterD, afterP := gpuDiffCountSurfaces(gpuDiffSnapshotAccess(actTT))
		extSide := len(actTT.OpenedURLs()) != beforeURLs || actTT.Clipboard() != beforeClip
		hit := afterSig != beforeSig || afterD != beforeD || afterP != beforeP
		if !hit {
			if ca, ok := loc(); ok {
				hit = ca.Checked != cur.Checked || ca.Mixed != cur.Mixed || ca.Expanded != cur.Expanded || ca.Selected != cur.Selected || ca.Value != cur.Value
			}
		}
		out := gpuDiffCrawledControl{ID: cand.actionID, Role: cand.info.Role, RawName: cand.info.Name, HitObserved: hit, DialogOpened: afterD > beforeD, PopupOpened: afterP > beforeP, Isolated: isolated, ExternalSide: extSide}
		if hit && !extSide && captureFn != nil {
			captureFn(actTT, gpuDiffCaptureOpts{ID: cand.actionID, Group: group, Kind: "action", Tags: slices.Clone(actTags), Description: fmt.Sprintf("%s: auto-discovered %s %q clicked", prefix, gpuDiffRoleName(cand.info.Role), cand.info.Name), Width: w, Height: h, Theme: theme})
		}
		if out.PopupOpened && (cand.info.Role == ui.RolePopUpButton || cand.info.Role == ui.RoleComboBox) {
			for _, sub := range gpuDiffSnapshotAccess(actTT) {
				if gpuDiffIsVisibleNode(sub.Info) && !sub.Info.Disabled && gpuDiffControlSafeToClick(sub.Info.Name) && (sub.Info.Role == ui.RoleMenuItem || sub.Info.Role == ui.RoleMenuItemCheckBox || sub.Info.Role == ui.RoleMenuItemRadio || sub.Info.Role == ui.RoleListItem) {
					actTT.MoveTo(sub.Info.Bounds.Center())
					gpuDiffSettle(actTT, 1)
					break
				}
			}
		}
		if isolated {
			if out.DialogOpened || out.PopupOpened {
				actTT.Key(0, ui.KeyEscape)
				gpuDiffSettle(actTT, 2)
			}
			out.Restored = true
			actTT.Close()
		} else {
			out.Restored = gpuDiffRestoreControlSurface(actTT, cand, cur, beforeSig, beforeBandSig, beforeD, beforeP, prefix, actTags, minX)
		}
		results = append(results, out)
	}
	return results
}

// In-memory contract test: 4-locale safety/signature, collisions, side-effects, recovery failure & fresh isolation.

func TestGPUDiffControlsContract(t *testing.T) {
	ui.TakeTurn(t)
	sw := func(lbl string) {
		ui.SwitchBase(ui.NewSignal(false)).Label(lbl).Style(style.Width(34), style.Height(18))
	}
	exp, chk := ui.NewSignal(false), ui.NewSignal(ui.CheckMixed)
	ttSig := stillTester(func() {
		ui.Column().Style(style.Padding(6), style.Gap(4)).Children(func() {
			ui.ButtonBase().Role(ui.RolePopUpButton).Label("Picker").Expanded(exp.Get).Style(style.Width(90), style.Height(22))
			ui.CheckboxStateBase(chk).Label("All").Style(style.Width(18), style.Height(18))
		})
	}, 220, 90)
	defer func() { ttSig.SetLocale(""); ttSig.Close() }()
	for _, loc := range locales.Supported {
		ttSig.SetLocale(loc)
		for _, safe := range []string{locales.SettingsNotifyTitle(), locales.UpdatesAutoCheckTitle(), locales.UpdatesAutoDownloadTitle(), locales.HookToggleOn("download-export-reset"), locales.AccountLibrarySyncFor("jp@example.com · Japan"), locales.FieldLibrarySyncEnabledLabel(), locales.QueueClearIncludeRunning(2), strings.Replace(locales.SettingsNotifyTitle(), " ", "\n", 1)} {
			if !gpuDiffControlSafeToClick(safe) {
				t.Errorf("locale=%s safe %q rejected", loc, safe)
			}
		}
		for _, unsafe := range []string{locales.ActionDelete(), locales.ActionExport(), locales.ActionLogOut(), locales.UpdatesCheckNow(), locales.HookTestLabel("jellyfin"), locales.ActionDownload(), locales.AccountRemoveEllipsis(), locales.AccountExportCredentialsEllipsis(), locales.LibrarySyncNow(), locales.AccountDeviceUnbind()} {
			if gpuDiffControlSafeToClick(unsafe) {
				t.Errorf("locale=%s unsafe %q accepted", loc, unsafe)
			}
		}
	}
	ttSig.SetLocale("en")
	for _, s := range []string{"Preset", "Unclear layout", "Copyright notice", "Auto-download covers", "下载完成时提示"} {
		if !gpuDiffControlSafeToClick(s) {
			t.Errorf("safe %q rejected", s)
		}
	}
	for _, u := range []string{"", " \n ", "Delete\naccount", "Check for\nupdates", "删除全部缓存", "匯出設定檔", "アカウントを削除"} {
		if gpuDiffControlSafeToClick(u) {
			t.Errorf("unsafe %q accepted", u)
		}
	}
	ttSig.Frame()
	s0 := gpuDiffBuildAccessSignature(ttSig)
	exp.Set(true)
	ttSig.Frame()
	s1 := gpuDiffBuildAccessSignature(ttSig)
	chk.Set(ui.CheckOff)
	ttSig.Frame()
	if s0 == s1 || s1 == gpuDiffBuildAccessSignature(ttSig) {
		t.Fatal("signature missed Expanded/CheckMixed")
	}

	tog, dlgOpen, cOpen, cVal, cTxt := ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal("std"), ui.NewSignal("100%")
	unsafeHits, menuClicks, comboOpens := 0, 0, 0
	tt := stillTester(func() {
		ui.Column().Style(style.Padding(6), style.Gap(4)).Children(func() {
			for _, lbl := range []string{"Sync option", "Sync option", "Wrapped\npreference", "自定义开关甲", "自定义开关乙", "very-long-shared-control-prefix-for-truncation-alpha", "very-long-shared-control-prefix-for-truncation-beta"} {
				sw(lbl)
			}
			ui.ButtonBase().Role(ui.RoleToggleButton).Label("Compact").Checked(tog.Get).Style(style.Width(80), style.Height(20)).OnClick(func() { tog.Set(!tog.Peek()) })
			ui.SwitchBase(dlgOpen).Label("Guided").Style(style.Width(34), style.Height(18))
			for _, bad := range []string{locales.In("en").ActionDelete(), locales.In("zh-Hans").ActionDelete(), locales.In("zh-Hant").ActionExport(), locales.In("ja").ActionLogOut()} {
				ui.SwitchBase(ui.NewSignal(false)).Label(bad).Style(style.Width(34), style.Height(18)).OnChange(func() { unsafeHits++ })
			}
			ui.Watch(cOpen.Get, func(open, prev bool) {
				if open && !prev {
					comboOpens++
				}
			})
			ui.Row().Style(style.Gap(4)).Children(func() {
				in := ui.TextInputBase(cTxt)
				in.Label("Scale preset").Role(ui.RoleComboBox).Expanded(cOpen.Get).HasPopup(ui.PopupListBox).Style(style.Width(100), style.Height(22))
				in.OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyDown || k.Key == ui.KeyEscape {
						cOpen.Set(k.Key == ui.KeyDown)
						return true
					}
					return false
				})
				sel := ui.SelectBaseOpen(cVal, cOpen)
				sel.Trigger.Label("Scale preset").Style(style.Width(26), style.Height(22))
				sel.Popup(func(p ui.Element) {
					p.Style(style.Background(DarkTokens.Raise), style.Padding(4))
					sel.Item("std").Label("100%").Style(style.Height(20), style.Width(70)).OnClick(func() { menuClicks++ })
				})
			})
		})
		ui.Dialog(dlgOpen, func(p ui.Element) {
			p.Style(style.Width(180), style.Padding(8), style.Background(DarkTokens.Raise)).Children(func() { ui.Text("OK") })
		})
	}, 460, 420)
	defer tt.Close()
	gpuDiffSettle(tt, 3)
	beforeSig, seen := gpuDiffBuildAccessSignature(tt), map[string]bool{}
	res := gpuDiffCrawlDiscoveredControlsWith(nil, func(_ *ui.Tester, o gpuDiffCaptureOpts) {
		if seen[o.ID] || strings.Contains(o.ID, "unnamed") {
			t.Fatalf("bad ID %q", o.ID)
		}
		seen[o.ID] = true
	}, tt, "fx", "desktop", "dark", 460, 420, nil, 0, 0)
	if unsafeHits != 0 || menuClicks != 0 || comboOpens < 2 || len(res) != 11 || gpuDiffBuildAccessSignature(tt) != beforeSig || !seen["fx-act-scale-preset-combobox"] || !seen["fx-act-scale-preset-popupbutton"] {
		t.Fatalf("crawl failed: unsafe=%d menu=%d combo=%d len=%d restored=%v", unsafeHits, menuClicks, comboOpens, len(res), gpuDiffBuildAccessSignature(tt) == beforeSig)
	}

	makeEdge := func() *ui.Tester {
		oneWay, mix, rogue := ui.NewSignal(false), ui.NewSignal(ui.CheckMixed), ui.NewSignal(false)
		var self *ui.Tester
		self = stillTester(func() {
			ui.Column().Style(style.Padding(6), style.Gap(4)).Children(func() {
				ui.ButtonBase().Role(ui.RoleToggleButton).Label("One-way").Checked(oneWay.Get).Style(style.Width(80), style.Height(20)).OnClick(func() { oneWay.Set(true) })
				ui.CheckboxStateBase(mix).Label("Tri-state").Style(style.Width(18), style.Height(18))
				ui.ButtonBase().Role(ui.RoleToggleButton).Label("Dead").Checked(func() bool { return false }).Style(style.Width(80), style.Height(20))
				ui.SwitchBase(rogue).Label("Clip").Style(style.Width(34), style.Height(18)).OnChange(func() { self.SetClipboard("leaked") })
			})
		}, 260, 140)
		gpuDiffSettle(self, 2)
		return self
	}
	ttFail, ttIso := makeEdge(), makeEdge()
	defer ttFail.Close()
	defer ttIso.Close()
	if fRes := gpuDiffCrawlDiscoveredControlsWith(nil, nil, ttFail, "f", "desktop", "dark", 260, 140, nil, 0, 0); len(fRes) != 4 || fRes[0].Restored || fRes[2].HitObserved || !fRes[3].ExternalSide {
		t.Fatalf("failure detection mismatch: %+v", fRes)
	}
	isoSig := gpuDiffBuildAccessSignature(ttIso)
	sess := &gpuDiffSession{t: t, themeSuffix: "-light", filter: map[string]bool{"iso-act-one-way-light": true, "iso-act-tri-state-light": true}, seenIDs: map[string]bool{}}
	var isoIDs []string
	if isoRes := gpuDiffCrawlDiscoveredControlsWith(sess, func(_ *ui.Tester, o gpuDiffCaptureOpts) { isoIDs = append(isoIDs, o.ID) }, ttIso, "iso", "desktop", "light", 260, 140, nil, 0, 0, makeEdge); len(isoRes) != 2 || !isoRes[0].Isolated || !isoRes[1].Restored || gpuDiffBuildAccessSignature(ttIso) != isoSig || !slices.Equal(isoIDs, []string{"iso-act-one-way", "iso-act-tri-state"}) {
		t.Fatalf("fresh isolation/filter failed: res=%+v ids=%v", isoRes, isoIDs)
	}

	// Real 4-locale parent-modal preservation + region-normalized ID parity on sync-guide modal.
	for _, loc := range locales.Supported {
		t.Setenv(gpuDiffLocaleEnv, loc)
		a, _ := newTestApp(remoteSettings())
		a.Theme, a.Store.Conn.Phase, a.Store.Server.Read = "dark", client.Live, gpuDiffFixedNow
		a.Store.Server.Accounts = []client.Account{{ID: "a1", Name: "jp-primary", Region: "jp", Enabled: true, AppleLibrary: true, State: client.AccountActive}}
		a.GoSettings("library_sync")
		a.openSyncGuide(syncGuideFromMaster, "")
		mtt := ui.NewTester(a.View, 1280, 800)
		gpuDiffConfigureTester(mtt, "dark", 1, true)
		gpuDiffSettle(mtt, 6)
		mSig := gpuDiffBuildAccessSignature(mtt)
		if r := gpuDiffCrawlDiscoveredControlsWith(nil, nil, mtt, "sync-guide-modal-1280", "desktop", "dark", 1280, 800, []string{"modals"}, 0, 0); len(r) != 1 || r[0].ID != "sync-guide-modal-1280-act-jp-primary-jp-bf23b6a4" || !r[0].HitObserved || !r[0].Restored || gpuDiffBuildAccessSignature(mtt) != mSig {
			t.Errorf("locale=%s sync-guide failed: %+v", loc, r)
		}
		mtt.SetLocale("")
		mtt.Close()
	}
}

// Verifies OS/host-conditional controls (macOS Match sample rate, macOS Notch
// toggles, spatial output, theme pairing, demo pickers, spatial popover) resolve
// to identical semantic slugs across all 4 locales on every OS (including Linux,
// where darwin-only controls are not mounted by the live playback screen).
func TestGPUDiffPlatformControlSemanticSlugs(t *testing.T) {
	ui.TakeTurn(t)
	type spec struct {
		wantSlug string
		role     ui.AccessRole
		label    func() string
	}
	specs := []spec{
		{"player-rate", ui.RoleSwitch, locales.PlayerRateTitle},
		{"player-spatial-output", ui.RolePopUpButton, locales.PlayerSpatialOutput},
		{"player-notch", ui.RoleSwitch, locales.PlayerNotchShow},
		{"player-notch-activity", ui.RoleSwitch, locales.PlayerNotchActivity},
		{"player-notch-virtual", ui.RoleSwitch, locales.PlayerNotchVirtual},
		{"upgrade-welcome-share-ext", ui.RoleSwitch, locales.SettingsShareExtTitle},
		{"theme-pair-light", ui.RolePopUpButton, locales.SettingsThemePairingLight},
		{"theme-pair-dark", ui.RolePopUpButton, locales.SettingsThemePairingDark},
		{"demo-version", ui.RolePopUpButton, locales.DemoVersion},
		{"demo-database", ui.RolePopUpButton, locales.DemoDatabase},
		{"player-spatial-dynamics", ui.RoleSwitch, locales.PlayerSpatialDynamics},
		{"player-spatial-head-model", ui.RolePopUpButton, locales.PlayerSpatialHeadModel},
	}
	var canonical []string
	for _, loc := range locales.Supported {
		t.Run(loc, func(t *testing.T) {
			setTestLocale(t, loc)
			tt := stillTester(func() {
				ui.Column().Style(style.Padding(6), style.Gap(4)).Children(func() {
					for _, sp := range specs {
						lbl := sp.label()
						switch sp.role {
						case ui.RoleSwitch:
							ui.SwitchBase(ui.NewSignal(false)).Label(lbl).Style(style.Width(34), style.Height(18))
						case ui.RolePopUpButton:
							ui.ButtonBase().Role(ui.RolePopUpButton).Label(lbl).Style(style.Width(120), style.Height(22))
						}
					}
				})
			}, 320, 420)
			defer func() { tt.SetLocale(""); tt.Close() }()
			tt.SetLocale(loc)
			gpuDiffSettle(tt, 2)

			for _, sp := range specs {
				lbl := sp.label()
				norm := gpuDiffNormalizeLabel(lbl)
				if !gpuDiffControlSafeToClick(lbl) {
					t.Errorf("locale=%s control %q (%s) rejected as unsafe", loc, lbl, sp.wantSlug)
				}
				got, ok := gpuDiffSafeControlKey(sp.role, norm)
				if !ok || got != sp.wantSlug {
					t.Errorf("locale=%s gpuDiffSafeControlKey(%v, %q) = (%q, %v), want (%q, true)", loc, sp.role, norm, got, ok, sp.wantSlug)
				}
			}

			cands := gpuDiffDiscoverControlCandidates(gpuDiffSnapshotAccess(tt), "xplat", []string{"settings"}, 0, 0, nil, "")
			var gotIDs, wantIDs []string
			for _, c := range cands {
				gotIDs = append(gotIDs, c.actionID)
			}
			for _, sp := range specs {
				wantIDs = append(wantIDs, "xplat-act-"+sp.wantSlug)
			}
			if !slices.Equal(gotIDs, wantIDs) {
				t.Errorf("locale=%s discovered IDs = %v, want %v", loc, gotIDs, wantIDs)
			}
			if canonical == nil {
				canonical = gotIDs
			} else if !slices.Equal(gotIDs, canonical) {
				t.Errorf("locale=%s ID parity drift vs en: got %v, want %v", loc, gotIDs, canonical)
			}
		})
	}
}
