package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

func focusedAccess(tt *ui.Tester) (ui.AccessInfo, bool) {
	for _, n := range tt.AccessAll() {
		if n.Focused {
			return n, true
		}
	}
	return ui.AccessInfo{}, false
}

// TestA11ySearchGridRovingTabindexAndColumnAnchor verifies w04-01:
// real card focus (no 0x0 grid-focus proxy), single-stop roving tabindex,
// screen-reader announcements, and cross-section horizontal column memory.
func TestA11ySearchGridRovingTabindexAndColumnAnchor(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt := gridSearchApp(5, 6, 5, 5)
	defer tt.Close()

	// Ensure no 0x0 focused proxy node exists after entering results.
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	cur, ok := focusedAccess(tt)
	if !ok {
		t.Fatal("Down from search field left no focused node")
	}
	if cur.Name != "Album 0" || cur.Bounds.W <= 0 || cur.Bounds.H <= 0 {
		t.Fatalf("Down did not place real focus on Album 0 card: got %+v", cur)
	}
	if ann := tt.Announcements(); len(ann) == 0 || !strings.Contains(ann[len(ann)-1], "Album 0") {
		t.Fatalf("expected screen-reader announcement for Album 0, got %v", ann)
	}

	// Move right to Album 1 (col 1 of 5), then down across 3-col Songs into
	// 5-col Playlists and back up to Albums: col 1 must be preserved instead
	// of degrading to col 0.
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if cur, _ = focusedAccess(tt); cur.Name != "Album 1" {
		t.Fatalf("Right focused %q, want Album 1", cur.Name)
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.searchSel != "song:Song-0" {
		t.Fatalf("Down from Album 1 into 3-col songs selected %q, want song:Song-0", a.searchSel)
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.searchSel != "song:Song-3" {
		t.Fatalf("Down to song row 1 selected %q, want song:Song-3", a.searchSel)
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if cur, _ = focusedAccess(tt); a.searchSel != "playlist:Playlist-1" || cur.Name != "Playlist 1" {
		t.Fatalf("Down into 5-col playlists landed on sel=%q focused=%q, want playlist:Playlist-1 / Playlist 1", a.searchSel, cur.Name)
	}
	for range 3 {
		tt.Key(0, ui.KeyUp)
		tt.Frame()
	}
	if cur, _ = focusedAccess(tt); a.searchSel != "album:Album-1" || cur.Name != "Album 1" {
		t.Fatalf("Up back to 5-col albums drifted to sel=%q focused=%q, want album:Album-1 / Album 1", a.searchSel, cur.Name)
	}

	// Roving tabindex: one Tab from Album 1 must leave the Albums cards
	// directly (never stepping onto Album 2 or any card's download control).
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	afterTab, ok := focusedAccess(tt)
	if !ok {
		t.Fatal("Tab from Album 1 left window unfocused")
	}
	if afterTab.Name == "Album 2" || strings.Contains(afterTab.Name, "Download Album") {
		t.Fatalf("Tab stepped into sibling card or card action instead of exiting grid: %+v", afterTab)
	}
	assertZeroDiagnostics(t, tt, "w04-01-search-grid")
}

// TestA11yDetailOrderFocusAndMiniPlayerStopHandoff verifies w04-02:
// Album/Queue detail accessibility order is TitleBar -> Hero -> Track List,
// push/Back manages focus without dropping to 0, and player-stop hands focus
// to an adjacent sidebar control before unmounting player-mini.
func TestA11yDetailOrderFocusAndMiniPlayerStopHandoff(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	for _, motion := range []bool{false, true} {
		t.Run(fmt.Sprintf("motion=%t", motion), func(t *testing.T) {
			a, run := demoApp(t)
			a.PageMotion = motion
			p := NewPlayback()
			p.Available.Set(true)
			p.Send = func(action string, _ float64) {
				if action == "stop" {
					p.Clear()
				}
			}
			a.Player = p
			tt := ui.NewTester(a.View, 1280, 800)
			defer tt.Close()
			tt.SetReduceMotion(true)
			run(func() bool { return a.Store.Loaded })
			a.Go(ScreenQueue)
			settleTester(tt)

			// Open Queue detail and assert TitleBar -> Hero -> Track List order.
			j := a.Store.Now()
			if j == nil {
				t.Fatal("demoApp missing running job")
			}
			a.Store.WantTracks(j)
			run(func() bool { return len(j.Items) > 0 })
			a.OpenJob(j.ID)
			settleTester(tt)

			all := tt.AccessAll()
			backIdx, heroIdx, listIdx := -1, -1, -1
			for i, n := range all {
				if n.Role == ui.RoleButton && n.Name == locales.NavQueue() && backIdx < 0 {
					backIdx = i
				}
				if n.Name == locales.AlbumArtworkLabel() && heroIdx < 0 {
					heroIdx = i
				}
				if n.Role == ui.RoleList && listIdx < 0 {
					listIdx = i
				}
			}
			if backIdx < 0 || heroIdx < 0 || listIdx < 0 {
				t.Fatalf("detail landmarks missing: back=%d hero=%d list=%d", backIdx, heroIdx, listIdx)
			}
			if !(backIdx < heroIdx && heroIdx < listIdx) {
				t.Fatalf("detail accessibility order inverted: back=%d hero=%d list=%d (want back < hero < list)", backIdx, heroIdx, listIdx)
			}

			// Initial focus landed inside detail page (on Back button).
			focused, ok := focusedAccess(tt)
			if !ok || focused.Name != locales.NavQueue() {
				t.Fatalf("push(ScreenAlbum) focus = (%v, %+v), want Back button %q", ok, focused, locales.NavQueue())
			}

			// Escape returns to Queue and restores real focus (never unfocused).
			tt.Key(0, ui.KeyEscape)
			settleTester(tt)
			if a.Screen != ScreenQueue {
				t.Fatalf("Escape did not leave detail screen: %v", a.Screen)
			}
			if _, ok := focusedAccess(tt); !ok {
				t.Fatal("Back() from Queue detail left window with zero focus")
			}

			// Start mini-player, focus player-stop, activate via Enter ->
			// player-mini unmounts and focus hands off to adjacent sidebar control.
			tracks := []listening.Track{{ID: "t-1", Title: "Song One", Artist: "Artist", Duration: 180 * time.Second}}
			p.Begin(tracks, listening.Start{Index: 0, Volume: 0.8})
			p.SetState(listening.Status{ID: "t-1", Index: 0, Playing: true, Volume: 0.8, Duration: 180 * time.Second})
			settleTester(tt)

			stopInfo, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerStop())
			if !ok {
				t.Fatal("mini-player stop button missing")
			}
			if err := tt.Focus(stopInfo.Name); err != nil {
				t.Fatalf("focus stop button: %v", err)
			}
			tt.Frame()
			tt.Key(0, ui.KeyEnter)
			settleTester(tt)

			if _, stillThere := tt.AccessByRole(ui.RoleButton, locales.PlayerStop()); stillThere {
				t.Fatal("mini-player stop button still mounted after stop")
			}
			afterStop, ok := focusedAccess(tt)
			if !ok {
				t.Fatal("stopping mini-player left window with zero focus")
			}
			if afterStop.Name != locales.SidebarConnectionSettings() && afterStop.Name != locales.NavQueue() && afterStop.Name != locales.NavHome() {
				t.Fatalf("stop focus handoff landed on unexpected node: %+v", afterStop)
			}
		})
	}
}

// TestA11ySettingsNavFocusGroupAndSectionTransfer verifies w04-03:
// settings-nav supports FocusGroup(Vertical) single-Tab entry/exit and keyboard
// activation transfers focus to the destination section heading so the next Tab
// enters that section instead of snapping back to the top.
func TestA11ySettingsNavFocusGroupAndSectionTransfer(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a, tt, _, _ := editSettingsApp(t, "")
	defer tt.Close()

	// Ensure settings-nav ScrollView keeps RoleScroll and inner nav has RoleNavigation.
	if _, ok := tt.AccessByRole(ui.RoleNavigation, locales.NavSettings()); !ok {
		t.Fatal("settings-nav missing RoleNavigation landmark")
	}

	// Focus the first nav item and step down via vertical arrow keys to Quality.
	if err := tt.Focus(locales.SettingsNavStatus()); err != nil {
		t.Fatalf("focus Status nav item: %v", err)
	}
	tt.Frame()

	// Arrow Down inside FocusGroup(Vertical) moves within nav items.
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	afterDown, ok := focusedAccess(tt)
	if !ok || afterDown.Name == locales.SettingsNavStatus() {
		t.Fatalf("Down in settings-nav did not advance focus: %+v", afterDown)
	}

	// Step Down until we reach Appearance, then press Enter to activate.
	found := false
	for range 20 {
		cur, ok := focusedAccess(tt)
		if ok && cur.Name == locales.SettingsNavAppearance() {
			found = true
			break
		}
		tt.Key(0, ui.KeyDown)
		tt.Frame()
	}
	if !found {
		t.Fatalf("Down arrow navigation never reached %q in settings-nav", locales.SettingsNavAppearance())
	}

	tt.Key(0, ui.KeyEnter)
	settleTester(tt)
	heading, ok := focusedAccess(tt)
	if !ok || heading.Role != ui.RoleHeading || heading.Name != locales.SettingsNavAppearance() {
		t.Fatalf("Enter on Appearance nav focused (%v, %+v), want Appearance heading", ok, heading)
	}

	// Next Tab must move into Appearance controls, not jump back to scrollY=0.
	scrollBeforeTab := a.scrollState("settings").Y()
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	afterTab, ok := focusedAccess(tt)
	if !ok {
		t.Fatal("Tab from Appearance heading lost focus")
	}
	if afterTab.Name == locales.SettingsNavStatus() || afterTab.Name == locales.AccountAdd() {
		t.Fatalf("Tab from Appearance heading snapped back to top: %+v", afterTab)
	}
	if scrollBeforeTab > 200 && a.scrollState("settings").Y() < 100 {
		t.Fatalf("Tab from Appearance heading snapped viewport back to top: %.1f -> %.1f", scrollBeforeTab, a.scrollState("settings").Y())
	}
	assertZeroDiagnostics(t, tt, "w04-03-settings-nav")
}

// TestA11ySelectTriggersExposeValueAndHasPopup verifies w04-04:
// every SelectBase/SelectBaseOpen RolePopUpButton exposes PopupListBox and live
// current Value across Settings, Home Region, and Rule editor dropdowns.
func TestA11ySelectTriggersExposeValueAndHasPopup(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// 1. Settings dropdowns (using full demo config): every popUpButton has
	// PopupListBox + non-empty Value.
	a, run := demoApp(t)
	a.GoSettings("quality")
	tt := stillTester(a.View, 1280, 1400)
	defer tt.Close()
	run(func() bool { return a.Store.Config.Values != nil && !a.Store.Server.Read.IsZero() })
	settleTester(tt)
	popups := 0
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RolePopUpButton {
			popups++
			if n.HasPopup != ui.PopupListBox {
				t.Errorf("Settings popUpButton %q has HasPopup=%v, want PopupListBox", n.Name, n.HasPopup)
			}
			if strings.TrimSpace(n.Value) == "" {
				t.Errorf("Settings popUpButton %q has empty Value", n.Name)
			}
		}
	}
	if popups < 10 {
		t.Fatalf("expected >= 10 RolePopUpButton controls in Settings, found %d", popups)
	}

	// 2. Home 3-region selector exposes PopupListBox + selected region label.
	_, rtt := searchWithRegions("dark", 1280, 800, "us", "jp", "gb")
	defer rtt.Close()
	reg, ok := rtt.AccessByRole(ui.RolePopUpButton, locales.HomeRegionLabel())
	if !ok {
		t.Fatal("home region popUpButton missing")
	}
	if reg.HasPopup != ui.PopupListBox || strings.TrimSpace(reg.Value) == "" {
		t.Fatalf("home region popUpButton incomplete: HasPopup=%v Value=%q", reg.HasPopup, reg.Value)
	}

	// 3. Rule editor dropdowns expose PopupListBox + live Value.
	ra, rtt2, _ := rulesApp(t)
	defer rtt2.Close()
	ra.OpenRuleSheet("")
	settleTester(rtt2)
	if err := rtt2.Click(locales.RuleCustom()); err != nil {
		t.Fatalf("click Custom rule: %v", err)
	}
	settleTester(rtt2)
	if err := rtt2.Click(locales.RuleAddCondition()); err != nil {
		t.Fatalf("click Add condition: %v", err)
	}
	settleTester(rtt2)
	rulePopups := 0
	for _, n := range rtt2.AccessAll() {
		if n.Role == ui.RolePopUpButton {
			rulePopups++
			if n.HasPopup != ui.PopupListBox || strings.TrimSpace(n.Value) == "" {
				t.Errorf("rule editor popUpButton %q incomplete: HasPopup=%v Value=%q", n.Name, n.HasPopup, n.Value)
			}
		}
	}
	if rulePopups == 0 {
		t.Fatal("expected rule editor popUpButton controls")
	}
}

// TestA11yMiniPlayerPopoverSemanticsAndFocus verifies w04-05:
// player-speaker and player-queue bind Expanded and HasPopup, keyboard opening
// moves focus into the popover, Tab traverses inside the popover instead of
// bypassing it, and Escape closes while restoring focus to the exact trigger.
func TestA11yMiniPlayerPopoverSemanticsAndFocus(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, run := demoApp(t)
	p := NewPlayback()
	p.Available.Set(true)
	p.Send = func(action string, value float64) {
		st := p.State.Peek()
		if action == "volume" {
			st.Volume = value
			p.SetState(st)
		}
	}
	a.Player = p
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.SetReduceMotion(true)
	run(func() bool { return a.Store.Loaded })

	tracks := []listening.Track{
		{ID: "q-1", Title: "Queue Track One", Artist: "Artist A", Duration: 180 * time.Second},
		{ID: "q-2", Title: "Queue Track Two", Artist: "Artist B", Duration: 200 * time.Second},
	}
	p.Begin(tracks, listening.Start{Index: 0, Volume: 0.7})
	p.SetState(listening.Status{ID: "q-1", Index: 0, Playing: true, Volume: 0.7, Duration: 180 * time.Second})
	settleTester(tt)

	spk, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerVolume())
	if !ok || spk.HasPopup != ui.PopupDialog || spk.Expanded {
		t.Fatalf("player-speaker closed state = (%v, HasPopup=%v, Expanded=%v)", ok, spk.HasPopup, spk.Expanded)
	}
	qBtn, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerQueue())
	if !ok || qBtn.HasPopup != ui.PopupDialog || qBtn.Expanded {
		t.Fatalf("player-queue closed state = (%v, HasPopup=%v, Expanded=%v)", ok, qBtn.HasPopup, qBtn.Expanded)
	}

	// Keyboard open Volume popover -> focus lands inside on Mute, Tab enters
	// volume slider (not player-previous), Escape restores focus to player-speaker.
	if err := tt.Focus(locales.PlayerVolume()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	settleTester(tt)

	spk, _ = tt.AccessByRole(ui.RoleButton, locales.PlayerVolume())
	if !spk.Expanded {
		t.Fatal("player-speaker did not report Expanded=true while volume popover open")
	}
	inPop, ok := focusedAccess(tt)
	if !ok || inPop.Name != locales.PlayerMute() {
		t.Fatalf("opening volume popover focused (%v, %+v), want %q", ok, inPop, locales.PlayerMute())
	}
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	slider, ok := focusedAccess(tt)
	if !ok || slider.Role != ui.RoleSlider {
		t.Fatalf("Tab inside volume popover bypassed slider: (%v, %+v)", ok, slider)
	}
	tt.Key(0, ui.KeyEscape)
	settleTester(tt)
	spk, _ = tt.AccessByRole(ui.RoleButton, locales.PlayerVolume())
	if spk.Expanded || !spk.Focused {
		t.Fatalf("Escape from volume popover: Expanded=%v Focused=%v, want false / true", spk.Expanded, spk.Focused)
	}

	// Keyboard open Queue popover -> focus lands on active queue item, Escape
	// closes and restores focus precisely to player-queue.
	if err := tt.Focus(locales.PlayerQueue()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	settleTester(tt)

	qBtn, _ = tt.AccessByRole(ui.RoleButton, locales.PlayerQueue())
	if !qBtn.Expanded {
		t.Fatal("player-queue did not report Expanded=true while queue popover open")
	}
	qItem, ok := focusedAccess(tt)
	if !ok || qItem.Name != "Queue Track One" {
		t.Fatalf("opening queue popover focused (%v, %+v), want Queue Track One", ok, qItem)
	}
	tt.Key(0, ui.KeyEscape)
	settleTester(tt)
	qBtn, _ = tt.AccessByRole(ui.RoleButton, locales.PlayerQueue())
	if qBtn.Expanded || !qBtn.Focused {
		t.Fatalf("Escape from queue popover: Expanded=%v Focused=%v, want false / true", qBtn.Expanded, qBtn.Focused)
	}
}

// TestA11yAlbumTracksAndQueueArrowNavSpaceGuard verifies w04-07:
// Album track list and playback queue support Up/Down row roving, Enter starts
// playback of the focused track, and Space while idle never page-scrolls the
// focused track row offscreen.
func TestA11yAlbumTracksAndQueueArrowNavSpaceGuard(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, albums := searchApp(t)
	p := NewPlayback()
	p.Available.Set(true)
	var playedID string
	p.Play = func(tracks []listening.Track, start listening.Start) {
		playedID = tracks[start.Index].ID
		p.Begin(tracks, start)
		p.SetState(listening.Status{ID: playedID, Index: start.Index, Playing: true, Volume: 0.8, Duration: tracks[start.Index].Duration})
	}
	p.Send = func(action string, value float64) {
		if action == "playAt" {
			idx := int(value)
			if q := p.Order.Peek(); idx >= 0 && idx < len(q) {
				playedID = q[idx].ID
				p.ApplyStatus(listening.Status{ID: playedID, Index: idx, Playing: true, Volume: 0.8, Duration: q[idx].Duration})
			}
		}
	}
	a.Player = p

	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.SetReduceMotion(true)
	tt.Frame()

	tracks := make([]client.AlbumTrack, 18)
	for i := range tracks {
		tracks[i] = client.AlbumTrack{
			ID:          fmt.Sprintf("%d", 1001+i),
			TrackNumber: i + 1,
			DiscNumber:  1,
			Name:        fmt.Sprintf("Track %02d", i+1),
			DurationMS:  180_000,
		}
	}
	a.OpenAlbum(albums[0])
	page := &a.Store.Search.Album
	page.Status = store.SearchReady
	page.Album = client.Album{ID: albums[0].ID, Title: albums[0].Name, TrackCount: len(tracks), DiscCount: 1, Tracks: tracks}
	a.Sync()
	settleTester(tt)

	// Focus the first RoleListItem in albumTracks (via its Track 01 text node).
	if err := tt.Focus("Track 01"); err != nil {
		t.Fatalf("focus Track 01 listItem: %v", err)
	}
	tt.Frame()
	if cur, ok := focusedAccess(tt); !ok || cur.Role != ui.RoleListItem || !strings.Contains(cur.Name, "Track 01") {
		t.Fatalf("initial track focus landed on (%v, %+v), want Track 01 listItem", ok, cur)
	}

	// Down arrow moves real focus from Track 01 to Track 02.
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	cur, ok := focusedAccess(tt)
	if !ok || cur.Role != ui.RoleListItem || !strings.Contains(cur.Name, "Track 02") {
		t.Fatalf("Down from Track 01 focused (%v, %+v), want Track 02 listItem", ok, cur)
	}

	// Space while playback is stopped must NOT page-scroll Track 02 offscreen.
	yBeforeSpace := a.scrollState("album").Y()
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	yAfterSpace := a.scrollState("album").Y()
	if yAfterSpace != yBeforeSpace {
		t.Fatalf("Space while stopped scrolled track list from %.1f to %.1f", yBeforeSpace, yAfterSpace)
	}
	if afterSpace, ok := focusedAccess(tt); !ok || afterSpace.Offscreen || !strings.Contains(afterSpace.Name, "Track 02") {
		t.Fatalf("Space displaced focused Track 02: (%v, %+v)", ok, afterSpace)
	}

	// Enter starts playback on Track 02.
	tt.Key(0, ui.KeyEnter)
	settleTester(tt)
	if playedID != "1002" {
		t.Fatalf("Enter on Track 02 played %q, want 1002", playedID)
	}

	// Mini-player queue popover also supports Up/Down/Enter row roving.
	if err := tt.Focus(locales.PlayerQueue()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	settleTester(tt)
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	qFocused, ok := focusedAccess(tt)
	if !ok || qFocused.Name != "Track 03" {
		t.Fatalf("Down in mini-queue focused (%v, %+v), want Track 03", ok, qFocused)
	}
	tt.Key(0, ui.KeyEnter)
	settleTester(tt)
	if playedID != "1003" {
		t.Fatalf("Enter on queue row Track 03 played %q, want 1003", playedID)
	}
}

// TestA11yDialogsSemanticsFocusRestoreAndSetupDialog verifies w04-08:
// rule-sheet & hook-sheet have accessible labels, preset->edit auto-focuses
// first form input, delete confirm uses RoleAlertDialog + DescribedBy and
// restores focus after row removal, and ScreenSetup opened from Settings has
// RoleDialog + open focus + Escape return focus to Setup checks.
func TestA11yDialogsSemanticsFocusRestoreAndSetupDialog(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// 1. Rule sheet label + preset -> edit auto-focus + AlertDialog delete & fallback focus.
	ra, rtt, runRules := rulesApp(t)
	defer rtt.Close()

	ra.OpenRuleSheet("")
	settleTester(rtt)
	if dlg, ok := rtt.AccessByRole(ui.RoleDialog, locales.RuleAddRule()); !ok || dlg.Name == "" {
		t.Fatalf("rule-sheet missing labeled RoleDialog: ok=%v dlg=%+v", ok, dlg)
	}
	if err := rtt.Click(locales.RuleCustom()); err != nil {
		t.Fatalf("click Custom rule: %v", err)
	}
	settleTester(rtt)
	focused, ok := focusedAccess(rtt)
	if !ok || focused.Role != ui.RoleTextField || focused.Name != locales.RuleName() {
		t.Fatalf("switching rule-sheet preset -> edit focused (%v, %+v), want %q text field", ok, focused, locales.RuleName())
	}
	rtt.Key(0, ui.KeyEscape)
	settleTester(rtt)

	// Add two rules so deleting the first restores focus to the remaining row
	// and deleting the last restores focus to "Add rule".
	for _, preset := range []struct {
		label, id string
	}{
		{"Remove - Single / - EP from albums", "strip-album-suffix"},
		{"Keep only the year in DATE", "format-date-tag"},
	} {
		clickRule(t, rtt, locales.RuleAddRule(), preset.label)
		if err := rtt.Click(locales.ActionAdd()); err != nil {
			t.Fatalf("click Add for %s: %v", preset.id, err)
		}
		runRules(func() bool { _, ok := ruleByIDInStore(ra, preset.id); return ok })
		settleTester(rtt)
	}
	if len(ra.Store.Server.Rules.Rules) < 2 {
		t.Fatalf("expected 2 saved rules, got %d", len(ra.Store.Server.Rules.Rules))
	}
	firstRule := ra.Store.Server.Rules.Rules[0]
	secondRule := ra.Store.Server.Rules.Rules[1]
	if err := rtt.Click(locales.AccountMoreActionsFor(firstRule.Name)); err != nil {
		t.Fatalf("click rule more button: %v", err)
	}
	settleTester(rtt)
	if err := rtt.Click(locales.HookDeleteEllipsis()); err != nil {
		t.Fatalf("click rule Delete menu item: %v", err)
	}
	settleTester(rtt)
	alert, ok := rtt.AccessByRole(ui.RoleAlertDialog, locales.RuleDeleteTitle(firstRule.Name))
	if !ok {
		t.Fatalf("rule delete confirm missing RoleAlertDialog with title %q", locales.RuleDeleteTitle(firstRule.Name))
	}
	if len(alert.DescribedBy) == 0 {
		t.Fatalf("rule delete AlertDialog missing DescribedBy: %+v", alert)
	}
	if err := rtt.Click(locales.ActionDelete()); err != nil {
		t.Fatalf("click Delete confirm: %v", err)
	}
	runRules(func() bool {
		rtt.Frame()
		_, exists := ra.ruleByID(firstRule.ID)
		return !exists
	})
	settleTester(rtt)
	if afterDel, ok := focusedAccess(rtt); !ok || afterDel.Name != locales.AccountMoreActionsFor(secondRule.Name) {
		t.Fatalf("deleting first rule focused (%v, %+v), want remaining rule %q", ok, afterDel, locales.AccountMoreActionsFor(secondRule.Name))
	}
	// Now delete the last remaining rule -> fallback focus lands on "Add rule".
	if err := rtt.Click(locales.AccountMoreActionsFor(secondRule.Name)); err != nil {
		t.Fatalf("click second rule more button: %v", err)
	}
	settleTester(rtt)
	if err := rtt.Click(locales.HookDeleteEllipsis()); err != nil {
		t.Fatalf("click second rule Delete menu item: %v", err)
	}
	settleTester(rtt)
	if err := rtt.Click(locales.ActionDelete()); err != nil {
		t.Fatalf("click second Delete confirm: %v", err)
	}
	runRules(func() bool {
		rtt.Frame()
		_, exists := ra.ruleByID(secondRule.ID)
		return !exists
	})
	settleTester(rtt)
	if afterLast, ok := focusedAccess(rtt); !ok || afterLast.Name != locales.RuleAddRule() {
		t.Fatalf("deleting last rule focused (%v, %+v), want fallback %q", ok, afterLast, locales.RuleAddRule())
	}

	// 2. Hook sheet accessible label.
	_, htt, _ := hooksApp(t)
	defer htt.Close()
	if err := htt.Click(locales.HookAddHook()); err != nil {
		t.Fatal(err)
	}
	settleTester(htt)
	if dlg, ok := htt.AccessByRole(ui.RoleDialog, locales.HookAddHook()); !ok || dlg.Name == "" {
		t.Fatalf("hook-sheet missing labeled RoleDialog: ok=%v dlg=%+v", ok, dlg)
	}

	// 3. Setup checks opened from Settings -> RoleDialog + initial focus + Escape restore.
	sa, stt, _, _ := editSettingsApp(t, "connection")
	defer stt.Close()
	if err := stt.Focus(locales.SettingsSetupChecks()); err != nil {
		t.Fatalf("focus Setup checks: %v", err)
	}
	stt.Frame()
	stt.Key(0, ui.KeyEnter)
	settleTester(stt)

	if sa.Screen != ScreenSetup {
		t.Fatalf("Enter on Setup checks did not open ScreenSetup: %v", sa.Screen)
	}
	if dlg, ok := stt.AccessByRole(ui.RoleDialog, locales.SettingsSetupChecks()); !ok || dlg.Name == "" {
		t.Fatalf("ScreenSetup opened from Settings missing RoleDialog: ok=%v dlg=%+v", ok, dlg)
	}
	if _, ok := focusedAccess(stt); !ok {
		t.Fatal("opening ScreenSetup from Settings left window unfocused")
	}
	stt.Key(0, ui.KeyEscape)
	settleTester(stt)
	if sa.Screen != ScreenSettings {
		t.Fatalf("Escape did not close ScreenSetup back to Settings: %v", sa.Screen)
	}
	restored, ok := focusedAccess(stt)
	if !ok || restored.Name != locales.SettingsSetupChecks() {
		t.Fatalf("closing ScreenSetup focused (%v, %+v), want %q", ok, restored, locales.SettingsSetupChecks())
	}
}

// TestA11yInputExplicitLabelsAndHookChoiceChips verifies w04-09:
// hook-name, ntfy fields, and setup-server use explicit accessible labels
// rather than empty or example placeholders, and all 14 hook choiceChips expose
// RoleToggleButton + live Checked state.
func TestA11yInputExplicitLabelsAndHookChoiceChips(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	_, htt, _ := hooksApp(t)
	defer htt.Close()
	for _, step := range []string{locales.HookAddHook(), "ntfy"} {
		if err := htt.Click(step); err != nil {
			t.Fatalf("click %q: %v", step, err)
		}
	}
	settleTester(htt)

	// Hook name and ntfy fields must expose semantic labels, never "" or example URLs.
	for _, want := range []string{locales.HookName(), "Server", "Topic"} {
		if _, ok := htt.AccessByRole(ui.RoleTextField, want); !ok {
			t.Errorf("hook-sheet missing explicitly labeled text field %q", want)
		}
	}
	for _, n := range htt.AccessAll() {
		if n.Role != ui.RoleTextField {
			continue
		}
		if strings.TrimSpace(n.Name) == "" {
			t.Errorf("found unlabeled RoleTextField in hook-sheet: %+v", n)
		}
		if n.Name == "https://ntfy.sh" || n.Name == "amdl-downloads" || strings.HasPrefix(n.Name, "tk_") {
			t.Errorf("placeholder value masquerading as text field label: %q", n.Name)
		}
	}

	// All 14 multi-select choiceChips expose RoleToggleButton and toggle Checked.
	toggles := 0
	var firstToggle ui.AccessInfo
	for _, n := range htt.AccessAll() {
		if n.Role == ui.RoleToggleButton {
			toggles++
			if firstToggle.Name == "" {
				firstToggle = n
			}
		}
	}
	if toggles < 14 {
		t.Fatalf("expected >= 14 RoleToggleButton choiceChips in hook-sheet, found %d", toggles)
	}
	beforeChecked := firstToggle.Checked
	htt.ClickAt(firstToggle.Bounds.Center())
	htt.Frame()
	afterToggle, ok := htt.AccessByRole(ui.RoleToggleButton, firstToggle.Name)
	if !ok || afterToggle.Checked == beforeChecked {
		t.Fatalf("choiceChip %q Checked did not toggle: before=%v after=%v (ok=%v)", firstToggle.Name, beforeChecked, afterToggle.Checked, ok)
	}

	// Remote setup server address input exposes SettingsServerAddress(), not example IP.
	_, _, stt, _, _ := setupApp(t, mode.Settings{}, mode.Remote)
	defer stt.Close()
	if _, ok := stt.AccessByRole(ui.RoleTextField, locales.SettingsServerAddress()); !ok {
		t.Fatalf("setup-server missing explicit label %q", locales.SettingsServerAddress())
	}
	if bad, ok := stt.AccessByRole(ui.RoleTextField, "http://192.168.3.5:18570"); ok {
		t.Fatalf("setup-server still uses example IP as label: %+v", bad)
	}
}

// TestA11ySettingsPopupCloseNoStaleInputScrollJump verifies w13-03:
// submitting a Settings text input blurs it, and even when an unsubmitted top
// input stays focused while the user scrolls 1500px down to a deep dropdown,
// opening and closing that dropdown keeps focus on the trigger and never jumps
// the Settings viewport back up to the offscreen input.
func TestA11ySettingsPopupCloseNoStaleInputScrollJump(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, tt, _, _ := editSettingsApp(t, "jobs")
	defer tt.Close()

	// 1. Submitting a valid numeric field blurs it cleanly.
	typeField(t, tt, locales.FieldMaxJobsLabel(), "4")
	tt.Key(0, ui.KeyEnter)
	settleTester(tt)
	if cur, ok := focusedAccess(tt); ok && cur.Role == ui.RoleTextField && cur.Name == locales.FieldMaxJobsLabel() {
		t.Fatalf("valid OnSubmit left Settings text field focused: %+v", cur)
	}

	// 2. Focus a top input WITHOUT pressing Enter, scroll deep (~1500px+) to a
	// bottom section dropdown (Logs -> log level), open & select an option, and
	// confirm the viewport does NOT jump back up to the offscreen input.
	topInput, ok := tt.AccessByRole(ui.RoleTextField, locales.FieldMaxJobsLabel())
	if !ok {
		t.Fatal("max jobs text field missing")
	}
	tt.ClickAt(topInput.Bounds.Center())
	tt.Frame()
	if cur, ok := focusedAccess(tt); !ok || cur.Name != locales.FieldMaxJobsLabel() {
		t.Fatalf("expected top input focused before deep scroll, got (%v, %+v)", ok, cur)
	}

	st := a.scrollState("settings")
	a.showSection("logs")
	settleTester(tt)
	// Ensure we are scrolled far below the top Jobs input (scroll manually to maxY if needed).
	if st.Y() < 1000 && st.MaxY() > 1200 {
		st.ScrollTo(0, st.MaxY())
		settleTester(tt)
	}
	deepY := st.Y()
	if deepY < 1000 {
		t.Fatalf("expected Settings scrolled >= 1000 DIPs below top input, got %.1f (maxY=%.1f)", deepY, st.MaxY())
	}

	// Find a visible RolePopUpButton in the deep viewport (e.g. logging level).
	var deepPopup ui.AccessInfo
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RolePopUpButton && !n.Offscreen && n.Bounds.H > 0 {
			deepPopup = n
			break
		}
	}
	if deepPopup.Name == "" {
		t.Fatal("no visible RolePopUpButton found in deep Settings section")
	}

	// Open the deep dropdown via pointer press and dismiss/select with Escape/Enter.
	tt.ClickAt(deepPopup.Bounds.Center())
	settleTester(tt)
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	settleTester(tt)

	afterY := st.Y()
	if deepY-afterY > 120 {
		t.Fatalf("closing deep Settings dropdown jumped viewport up: %.1f -> %.1f", deepY, afterY)
	}
	if cur, ok := focusedAccess(tt); ok && cur.Role == ui.RoleTextField && cur.Name == locales.FieldMaxJobsLabel() {
		t.Fatalf("closing deep Settings dropdown restored focus to 1500px offscreen input: %+v", cur)
	}
	assertZeroDiagnostics(t, tt, "w13-03-settings-popup-scroll")
}

// TestA11ySelectCloseDoesNotStealTabOrSameFrameClick verifies R1 Real Bug 1:
// Tabbing out of an open Select/editableCombo (e.g. Catalog language) advances
// cleanly to the next control, and Escape followed immediately by a same-frame
// click onto a text field (e.g. Catalog proxy) keeps focus on that text field
// instead of yanking it back to the dropdown trigger.
func TestA11ySelectCloseDoesNotStealTabOrSameFrameClick(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// 1. Open Catalog language presets -> Tab must advance cleanly (never yank
	// back onto Catalog language).
	a, tt, _, _ := editSettingsApp(t, "account")
	defer tt.Close()

	langBtn, ok := tt.AccessByRole(ui.RolePopUpButton, locales.FieldCatalogLangLabel())
	if !ok {
		t.Fatalf("missing %q popUpButton", locales.FieldCatalogLangLabel())
	}
	tt.ClickAt(langBtn.Bounds.Center())
	settleTester(tt)
	if btn, _ := tt.AccessByRole(ui.RolePopUpButton, locales.FieldCatalogLangLabel()); !btn.Expanded {
		t.Fatalf("%q popup did not open on click", locales.FieldCatalogLangLabel())
	}
	tt.Key(0, ui.KeyTab)
	settleTester(tt)
	if btn, _ := tt.AccessByRole(ui.RolePopUpButton, locales.FieldCatalogLangLabel()); btn.Expanded {
		t.Fatalf("%q popup stayed open after Tab", locales.FieldCatalogLangLabel())
	}
	afterTab, ok := focusedAccess(tt)
	if !ok {
		t.Fatal("Tab out of Catalog language popup left window unfocused")
	}
	if afterTab.Name == locales.FieldCatalogLangLabel() {
		t.Fatalf("Tab out of Catalog language popup was stolen back onto trigger: %+v", afterTab)
	}

	// Also verify when opened from the combobox text input via Down -> Tab -> Tab
	// advances onto the following control (e.g. wrapper switch/URL), never stolen back.
	langCombo, ok := tt.AccessByRole(ui.RoleComboBox, locales.FieldCatalogLangLabel())
	if !ok {
		t.Fatalf("missing %q combobox", locales.FieldCatalogLangLabel())
	}
	tt.ClickAt(langCombo.Bounds.Center())
	tt.Key(0, ui.KeyDown)
	settleTester(tt)
	tt.Key(0, ui.KeyTab)
	tt.Key(0, ui.KeyTab)
	settleTester(tt)
	afterComboTab, ok := focusedAccess(tt)
	if !ok || afterComboTab.Name == locales.FieldCatalogLangLabel() {
		t.Fatalf("Tab out of combobox-opened Catalog language was stolen back: (%v, %+v)", ok, afterComboTab)
	}

	// 2. Open Catalog language -> Escape + same-frame click onto a visible text
	// field (wrapper URL or Catalog proxy): focus must stay on the clicked field.
	tt.ClickAt(langBtn.Bounds.Center())
	settleTester(tt)
	addrField, ok := tt.AccessByRole(ui.RoleTextField, locales.FieldWrapperAddressLabel())
	if !ok || addrField.Offscreen {
		t.Fatalf("missing visible %q text field", locales.FieldWrapperAddressLabel())
	}
	tt.Key(0, ui.KeyEscape)
	tt.ClickAt(addrField.Bounds.Center())
	settleTester(tt)
	cur, ok := focusedAccess(tt)
	if !ok || cur.Role != ui.RoleTextField || cur.Name != locales.FieldWrapperAddressLabel() {
		t.Fatalf("Escape + same-frame click on %q was stolen to (%v, %+v)", locales.FieldWrapperAddressLabel(), ok, cur)
	}

	// 3. Same check with a plain non-custom SelectBase in Network section
	// (open dropdown -> Escape + same-frame click onto Catalog proxy).
	a.showSection("network")
	settleTester(tt)
	proxyField, ok := tt.AccessByRole(ui.RoleTextField, locales.FieldCatalogProxyLabel())
	if !ok || proxyField.Offscreen {
		t.Fatalf("missing visible %q text field", locales.FieldCatalogProxyLabel())
	}
	// Open any visible popUpButton while Catalog proxy is visible, Escape + click Catalog proxy.
	var visiblePopup ui.AccessInfo
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RolePopUpButton && !n.Offscreen && n.Bounds.H > 0 {
			visiblePopup = n
			break
		}
	}
	if visiblePopup.Name != "" {
		tt.ClickAt(visiblePopup.Bounds.Center())
		settleTester(tt)
		tt.Key(0, ui.KeyEscape)
		tt.ClickAt(proxyField.Bounds.Center())
		settleTester(tt)
		if cur, ok := focusedAccess(tt); !ok || cur.Role != ui.RoleTextField || cur.Name != locales.FieldCatalogProxyLabel() {
			t.Fatalf("Escape + same-frame click on %q was stolen to (%v, %+v)", locales.FieldCatalogProxyLabel(), ok, cur)
		}
	}
	assertZeroDiagnostics(t, tt, "r1-bug1-select-close")
}

// TestA11yDeferredListRowFocusDoesNotOverrideSameFrameClick verifies R1 Real Bug 2:
// Pressing End on track 1 of a 140-track virtualized album and clicking "Play all"
// in the same frame starts playback without the next frame's deferred list-row
// callback stealing focus onto Track 140.
func TestA11yDeferredListRowFocusDoesNotOverrideSameFrameClick(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, albums := searchApp(t)
	p := NewPlayback()
	p.Available.Set(true)
	playCount := 0
	p.Play = func(tracks []listening.Track, start listening.Start) {
		playCount++
		p.Begin(tracks, start)
		p.SetState(listening.Status{ID: tracks[start.Index].ID, Index: start.Index, Playing: true, Volume: 0.8, Duration: tracks[start.Index].Duration})
	}
	a.Player = p

	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.SetReduceMotion(true)
	tt.Frame()

	tracks := make([]client.AlbumTrack, 140)
	for i := range tracks {
		tracks[i] = client.AlbumTrack{
			ID:          fmt.Sprintf("%d", 2001+i),
			TrackNumber: i + 1,
			DiscNumber:  1,
			Name:        fmt.Sprintf("Long Track %03d", i+1),
			DurationMS:  180_000,
		}
	}
	a.OpenAlbum(albums[0])
	page := &a.Store.Search.Album
	page.Status = store.SearchReady
	page.Album = client.Album{ID: albums[0].ID, Title: albums[0].Name, TrackCount: len(tracks), DiscCount: 1, Tracks: tracks}
	a.Sync()
	settleTester(tt)

	if err := tt.Focus("Long Track 001"); err != nil {
		t.Fatalf("focus Long Track 001: %v", err)
	}
	tt.Frame()

	playAll, ok := tt.AccessByRole(ui.RoleButton, locales.PlayerPlayAll())
	if !ok || playAll.Offscreen {
		t.Fatalf("missing %q button", locales.PlayerPlayAll())
	}

	// Press End (schedules virtualized Track 140 mount + deferred focus) and
	// immediately click Play all without letting Track 140 steal focus on the
	// following frame.
	tt.Key(0, ui.KeyEnd)
	tt.ClickAt(playAll.Bounds.Center())
	settleTester(tt)

	if playCount != 1 {
		t.Fatalf("clicking Play all started playback %d times, want 1", playCount)
	}
	if cur, ok := focusedAccess(tt); ok && strings.Contains(cur.Name, "Long Track 140") {
		t.Fatalf("deferred Track 140 focus overwrote user Play all click: %+v", cur)
	}
	assertZeroDiagnostics(t, tt, "r1-bug2-deferred-list-focus")
}

// TestA11ySpaceRepeatDoesNotOscillatePlayback verifies R1 Real Bug 3:
// Holding Space (1 initial press + 5 auto-repeat KeyEvents) on a focused album
// track row or mini-queue row toggles playback at most once and never scrolls.
func TestA11ySpaceRepeatDoesNotOscillatePlayback(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, albums := searchApp(t)
	p := NewPlayback()
	p.Available.Set(true)
	var cmds []string
	p.Play = func(tracks []listening.Track, start listening.Start) {
		p.Begin(tracks, start)
		p.SetState(listening.Status{ID: tracks[start.Index].ID, Index: start.Index, Playing: true, Volume: 0.8, Duration: tracks[start.Index].Duration})
	}
	p.Send = func(action string, _ float64) {
		cmds = append(cmds, action)
		st := p.State.Peek()
		switch action {
		case "pause":
			st.Playing = false
			p.ApplyStatus(st)
		case "resume":
			st.Playing = true
			p.ApplyStatus(st)
		}
	}
	a.Player = p

	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.SetReduceMotion(true)
	tt.Frame()

	tracks := make([]client.AlbumTrack, 20)
	for i := range tracks {
		tracks[i] = client.AlbumTrack{
			ID:          fmt.Sprintf("%d", 3001+i),
			TrackNumber: i + 1,
			DiscNumber:  1,
			Name:        fmt.Sprintf("Repeat Track %02d", i+1),
			DurationMS:  180_000,
		}
	}
	a.OpenAlbum(albums[0])
	page := &a.Store.Search.Album
	page.Status = store.SearchReady
	page.Album = client.Album{ID: albums[0].ID, Title: albums[0].Name, TrackCount: len(tracks), DiscCount: 1, Tracks: tracks}
	a.Sync()
	settleTester(tt)

	// Start playback so Space toggles pause/resume.
	a.playAlbum(0)
	settleTester(tt)

	// 1. Hold Space on focused album track RoleListItem (1 press + 5 repeats).
	if err := tt.Focus("Repeat Track 02"); err != nil {
		t.Fatalf("focus Repeat Track 02: %v", err)
	}
	tt.Frame()
	if cur, ok := focusedAccess(tt); !ok || cur.Role != ui.RoleListItem || !strings.Contains(cur.Name, "Repeat Track 02") {
		t.Fatalf("expected Repeat Track 02 listItem focused, got (%v, %+v)", ok, cur)
	}
	cmds = nil
	yBefore := a.scrollState("album").Y()
	tt.KeyPress(0, ui.KeySpace)
	for range 5 {
		tt.KeyRepeat(0, ui.KeySpace)
	}
	tt.KeyRelease(0, ui.KeySpace)
	if len(cmds) != 1 || cmds[0] != "pause" {
		t.Fatalf("album track held Space sent %v, want single [pause]", cmds)
	}
	if yAfter := a.scrollState("album").Y(); yAfter != yBefore {
		t.Fatalf("album track held Space scrolled viewport %.1f -> %.1f", yBefore, yAfter)
	}

	// 2. Hold Space on focused mini-player sidebar control (OnKey repeat filter).
	if err := tt.Focus("Repeat Track 01"); err != nil {
		t.Fatalf("focus mini-player Repeat Track 01: %v", err)
	}
	tt.Frame()
	cmds = nil
	tt.KeyPress(0, ui.KeySpace)
	for range 5 {
		tt.KeyRepeat(0, ui.KeySpace)
	}
	tt.KeyRelease(0, ui.KeySpace)
	if len(cmds) != 1 || cmds[0] != "resume" {
		t.Fatalf("mini-player held Space sent %v, want single [resume]", cmds)
	}

	// 3. Hold Space on focused mini-queue row (1 press + 5 repeats).
	if err := tt.Focus(locales.PlayerQueue()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	settleTester(tt)
	cmds = nil
	tt.KeyPress(0, ui.KeySpace)
	for range 5 {
		tt.KeyRepeat(0, ui.KeySpace)
	}
	tt.KeyRelease(0, ui.KeySpace)
	if len(cmds) != 1 || cmds[0] != "pause" {
		t.Fatalf("mini-queue held Space sent %v, want single [pause]", cmds)
	}
	assertZeroDiagnostics(t, tt, "r1-bug3-space-repeat")
}

// TestA11yMiniPlayerPopoversTrapTabAndMatchDialogRole verifies R1 Real Bugs 4 & 5:
// Both volume and mini-queue popovers trap Tab/Shift+Tab cyclically inside the
// popover (never leaking to background controls), preserve Escape dismissal +
// trigger focus restoration, and expose consistent PopupDialog <-> RoleDialog
// accessibility semantics on both triggers and mounted popover panels.
func TestA11yMiniPlayerPopoversTrapTabAndMatchDialogRole(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, run := demoApp(t)
	p := NewPlayback()
	p.Available.Set(true)
	p.Send = func(action string, value float64) {
		st := p.State.Peek()
		if action == "volume" {
			st.Volume = value
			p.SetState(st)
		}
	}
	a.Player = p
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.SetReduceMotion(true)
	run(func() bool { return a.Store.Loaded })
	a.Go(ScreenQueue)
	settleTester(tt)

	tracks := []listening.Track{
		{ID: "trap-1", Title: "Trap Song One", Artist: "Artist A", Duration: 180 * time.Second},
		{ID: "trap-2", Title: "Trap Song Two", Artist: "Artist B", Duration: 200 * time.Second},
	}
	p.Begin(tracks, listening.Start{Index: 0, Volume: 0.7})
	p.SetState(listening.Status{ID: "trap-1", Index: 0, Playing: true, Volume: 0.7, Duration: 180 * time.Second})
	settleTester(tt)

	// 1. Volume popover: PopupDialog <-> RoleDialog + cyclic Tab / Shift+Tab.
	if err := tt.Focus(locales.PlayerVolume()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	settleTester(tt)

	spk, _ := tt.AccessByRole(ui.RoleButton, locales.PlayerVolume())
	if spk.HasPopup != ui.PopupDialog || !spk.Expanded {
		t.Fatalf("volume trigger = HasPopup:%v Expanded:%v, want PopupDialog / true", spk.HasPopup, spk.Expanded)
	}
	if dlg, ok := tt.AccessByRole(ui.RoleDialog, locales.PlayerVolume()); !ok || dlg.Offscreen {
		t.Fatalf("volume popover missing matching RoleDialog %q: ok=%v dlg=%+v", locales.PlayerVolume(), ok, dlg)
	}
	// Mute -> Tab -> Slider -> Tab -> wraps back to Mute (popover stays open).
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if cur, ok := focusedAccess(tt); !ok || cur.Role != ui.RoleSlider {
		t.Fatalf("first Tab in volume popover focused (%v, %+v), want slider", ok, cur)
	}
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if cur, ok := focusedAccess(tt); !ok || cur.Name != locales.PlayerMute() {
		t.Fatalf("second Tab in volume popover escaped instead of wrapping to Mute: (%v, %+v)", ok, cur)
	}
	if spk, _ = tt.AccessByRole(ui.RoleButton, locales.PlayerVolume()); !spk.Expanded {
		t.Fatal("volume popover closed unexpectedly on cyclic Tab")
	}
	// Shift+Tab from Mute wraps back to Slider.
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	if cur, ok := focusedAccess(tt); !ok || cur.Role != ui.RoleSlider {
		t.Fatalf("Shift+Tab from Mute escaped instead of wrapping to Slider: (%v, %+v)", ok, cur)
	}
	tt.Key(0, ui.KeyEscape)
	settleTester(tt)
	if spk, _ = tt.AccessByRole(ui.RoleButton, locales.PlayerVolume()); spk.Expanded || !spk.Focused {
		t.Fatalf("Escape from volume popover: Expanded=%v Focused=%v, want false / true", spk.Expanded, spk.Focused)
	}

	// 2. 2-track mini-queue popover: PopupDialog <-> RoleDialog + cyclic Tab / Shift+Tab.
	if err := tt.Focus(locales.PlayerQueue()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	settleTester(tt)

	qBtn, _ := tt.AccessByRole(ui.RoleButton, locales.PlayerQueue())
	if qBtn.HasPopup != ui.PopupDialog || !qBtn.Expanded {
		t.Fatalf("queue trigger = HasPopup:%v Expanded:%v, want PopupDialog / true", qBtn.HasPopup, qBtn.Expanded)
	}
	if dlg, ok := tt.AccessByRole(ui.RoleDialog, locales.PlayerQueue()); !ok || dlg.Offscreen {
		t.Fatalf("queue popover missing matching RoleDialog %q: ok=%v dlg=%+v", locales.PlayerQueue(), ok, dlg)
	}
	// Track 1 -> Tab -> Track 2 -> Tab -> wraps back to Track 1 (never escapes).
	if cur, ok := focusedAccess(tt); !ok || cur.Name != "Trap Song One" {
		t.Fatalf("mini-queue initial focus = (%v, %+v), want Trap Song One", ok, cur)
	}
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if cur, ok := focusedAccess(tt); !ok || cur.Name != "Trap Song Two" {
		t.Fatalf("first Tab in mini-queue focused (%v, %+v), want Trap Song Two", ok, cur)
	}
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if cur, ok := focusedAccess(tt); !ok || cur.Name != "Trap Song One" {
		t.Fatalf("second Tab from last mini-queue track escaped instead of wrapping: (%v, %+v)", ok, cur)
	}
	if qBtn, _ = tt.AccessByRole(ui.RoleButton, locales.PlayerQueue()); !qBtn.Expanded {
		t.Fatal("mini-queue popover closed unexpectedly on cyclic Tab")
	}
	// Shift+Tab from Track 1 wraps back to Track 2.
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	if cur, ok := focusedAccess(tt); !ok || cur.Name != "Trap Song Two" {
		t.Fatalf("Shift+Tab from first mini-queue track escaped instead of wrapping: (%v, %+v)", ok, cur)
	}
	tt.Key(0, ui.KeyEscape)
	settleTester(tt)
	if qBtn, _ = tt.AccessByRole(ui.RoleButton, locales.PlayerQueue()); qBtn.Expanded || !qBtn.Focused {
		t.Fatalf("Escape from mini-queue popover: Expanded=%v Focused=%v, want false / true", qBtn.Expanded, qBtn.Focused)
	}

	// Re-open mini-queue and verify clicking outside dismisses it cleanly.
	tt.Key(0, ui.KeyEnter)
	settleTester(tt)
	if qBtn, _ = tt.AccessByRole(ui.RoleButton, locales.PlayerQueue()); !qBtn.Expanded {
		t.Fatal("mini-queue did not reopen on Enter")
	}
	tt.ClickAt(ui.Point{X: 900, Y: 400})
	settleTester(tt)
	if qBtn, _ = tt.AccessByRole(ui.RoleButton, locales.PlayerQueue()); qBtn.Expanded || !qBtn.Focused {
		t.Fatalf("clicking empty canvas outside mini-queue: Expanded=%v Focused=%v, want false / true", qBtn.Expanded, qBtn.Focused)
	}
	assertZeroDiagnostics(t, tt, "r1-bugs4-5-mini-popovers")
}

// TestA11yStaleTabDoesNotReFocusOffscreenInputOnEsc verifies R2 Bug 1:
// Tab/Shift+Tab prior to opening a dropdown must not be misclassified as a
// Tab-dismissal of that dropdown; programmatically opening a deep dropdown
// (e.g. Language) after scrolling past an earlier focused text field (Active
// jobs) and pressing Escape must return focus to the trigger so subsequent
// typing never mutates the offscreen text field.
func TestA11yStaleTabDoesNotReFocusOffscreenInputOnEsc(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	// 1. Exact reproduction of programmatic SelectBaseOpen after stale Tab/Shift+Tab.
	a, _ := newTestApp(remoteSettings())
	a.Store.Config.Values = map[string]any{
		"download": map[string]any{"max_running_jobs": float64(3)},
	}
	jobsSig := ui.NewSignal("3")
	langSig := ui.NewSignal("en")
	langOpen := ui.NewSignal(false)
	st := ui.NewScrollState()
	view := func() {
		a.ensureSignals()
		c := ui.Current()
		uikit.BindWindowApp(c, a)
		root := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill))
		a.rootEl = root
		root.ObserveInput(a.observeUserInput)
		root.Children(func() {
			ui.ScrollView().TrackScroll(st).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(12), style.Padding(20)).Children(func() {
					_, _ = uikit.FieldBoxLabeled("active-jobs", locales.FieldMaxJobsLabel(), jobsSig, "3", false)
					ui.ButtonBase().Label("Next focus stop").Style(style.Height(32)).Children(func() {
						ui.Text("Next focus stop")
					})
					ui.Box().Style(style.Height(1750))
					sel := ui.SelectBaseOpen(langSig, langOpen)
					uikit.SettingsSelectOptions("app-language", locales.SettingsLanguageLabel(), settingsChoiceWidth, langSig, sel, func() []settingsChoice {
						return []settingsChoice{
							{Value: "en", Label: "English"},
							{Value: "ja", Label: "日本語"},
						}
					})
				})
			})
		})
	}
	tt := stillTester(view, 1280, 800)
	defer tt.Close()
	settleTester(tt)

	// Focus Active jobs -> Tab -> Shift+Tab (leaves stale KeyTab in lastInputKey).
	jobsIn, ok := tt.AccessByRole(ui.RoleTextField, locales.FieldMaxJobsLabel())
	if !ok {
		t.Fatal("missing Active jobs text field")
	}
	tt.ClickAt(jobsIn.Bounds.Center())
	tt.Key(0, ui.KeyTab)
	tt.Key(ui.Shift, ui.KeyTab)
	settleTester(tt)
	if cur, ok := focusedAccess(tt); !ok || cur.Name != locales.FieldMaxJobsLabel() {
		t.Fatalf("expected Active jobs focused after Tab+Shift+Tab, got (%v, %+v)", ok, cur)
	}

	// Scroll to bottom so Active jobs is ~1700px offscreen, programmatically open Language, then press Esc.
	st.ScrollTo(0, st.MaxY())
	settleTester(tt)
	langOpen.Set(true)
	settleTester(tt)
	if btn, _ := tt.AccessByRole(ui.RolePopUpButton, locales.SettingsLanguageLabel()); !btn.Expanded {
		t.Fatal("programmatic open did not expand Language dropdown")
	}
	tt.Key(0, ui.KeyEscape)
	settleTester(tt)

	// Typing "5" must NOT modify Active jobs, and focus must rest on Language trigger.
	tt.Type("5")
	settleTester(tt)
	if jobsSig.Peek() != "3" {
		t.Fatalf("offscreen Active jobs mutated to %q after Esc from Language", jobsSig.Peek())
	}
	if cur, ok := focusedAccess(tt); !ok || cur.Role != ui.RolePopUpButton || cur.Name != locales.SettingsLanguageLabel() {
		t.Fatalf("focus after Esc from programmatic Language = (%v, %+v), want Language popUpButton", ok, cur)
	}

	// 2. Also verify on the full Settings screen (Active jobs -> Tab -> Shift+Tab -> scroll -> Language -> Esc -> Type("5")).
	sa, stt, _, _ := editSettingsApp(t, "jobs")
	defer stt.Close()
	topJobs, ok := stt.AccessByRole(ui.RoleTextField, locales.FieldMaxJobsLabel())
	if !ok {
		t.Fatal("Settings missing Active jobs text field")
	}
	stt.ClickAt(topJobs.Bounds.Center())
	stt.Key(0, ui.KeyTab)
	stt.Key(ui.Shift, ui.KeyTab)
	settleTester(stt)
	sa.showSection("appearance")
	settleTester(stt)
	langBtn, ok := stt.AccessByRole(ui.RolePopUpButton, locales.SettingsLanguageLabel())
	if !ok || langBtn.Offscreen {
		t.Fatal("Settings missing visible Language popUpButton")
	}
	stt.ClickAt(langBtn.Bounds.Center())
	settleTester(stt)
	stt.Key(0, ui.KeyEscape)
	settleTester(stt)
	stt.Type("5")
	settleTester(stt)
	if got := uikit.ValueText(sa.Store.Config.Value("download.max_running_jobs")); got != "3" || sa.set.Edit.Text["download.max_running_jobs"] != "" {
		t.Fatalf("Settings Active jobs mutated after Language Esc: saved=%q draft=%q", got, sa.set.Edit.Text["download.max_running_jobs"])
	}
	if cur, ok := focusedAccess(stt); !ok || cur.Role != ui.RolePopUpButton || cur.Name != locales.SettingsLanguageLabel() {
		t.Fatalf("Settings focus after Language Esc = (%v, %+v), want Language popUpButton", ok, cur)
	}
	assertZeroDiagnostics(t, stt, "r2-bug1-stale-tab-esc")
}

// TestA11yMiniPlayerSameFrameEnterTabKeepsFocusInPopover verifies R2 Bug 2:
// Dispatching Enter and Tab back-to-back on player-speaker or player-queue
// keeps the popover open and keeps focus strictly inside the popover rather
// than escaping to Previous track or Downloading now.
func TestA11yMiniPlayerSameFrameEnterTabKeepsFocusInPopover(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, run := demoApp(t)
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.SetReduceMotion(true)
	run(func() bool { return a.Store.Loaded })
	a.Go(ScreenQueue)
	settleTester(tt)

	tracks := []listening.Track{
		{ID: "sf-1", Title: "SameFrame One", Artist: "Artist A", Duration: 180 * time.Second},
		{ID: "sf-2", Title: "SameFrame Two", Artist: "Artist B", Duration: 200 * time.Second},
	}
	p.Begin(tracks, listening.Start{Index: 0, Volume: 0.7})
	p.SetState(listening.Status{ID: "sf-1", Index: 0, Playing: true, Volume: 0.7, Duration: 180 * time.Second})
	settleTester(tt)

	// 1. Volume trigger: Enter + immediate Tab (without intermediate settle).
	if err := tt.Focus(locales.PlayerVolume()); err != nil {
		t.Fatal(err)
	}
	tt.KeyPress(0, ui.KeyEnter)
	tt.KeyPress(0, ui.KeyTab)
	tt.KeyRelease(0, ui.KeyEnter)
	tt.KeyRelease(0, ui.KeyTab)
	settleTester(tt)

	spk, _ := tt.AccessByRole(ui.RoleButton, locales.PlayerVolume())
	if !spk.Expanded {
		t.Fatal("volume popover closed after Enter+Tab")
	}
	cur, ok := focusedAccess(tt)
	if !ok || (cur.Name != locales.PlayerMute() && cur.Role != ui.RoleSlider) {
		t.Fatalf("Enter+Tab on volume trigger escaped popover to (%v, %+v)", ok, cur)
	}
	tt.Key(0, ui.KeyEscape)
	settleTester(tt)

	// 2. Mini-queue trigger: Enter + immediate Tab (without intermediate settle).
	if err := tt.Focus(locales.PlayerQueue()); err != nil {
		t.Fatal(err)
	}
	tt.KeyPress(0, ui.KeyEnter)
	tt.KeyPress(0, ui.KeyTab)
	tt.KeyRelease(0, ui.KeyEnter)
	tt.KeyRelease(0, ui.KeyTab)
	settleTester(tt)

	qBtn, _ := tt.AccessByRole(ui.RoleButton, locales.PlayerQueue())
	if !qBtn.Expanded {
		t.Fatal("mini-queue popover closed after Enter+Tab")
	}
	cur, ok = focusedAccess(tt)
	if !ok || (cur.Name != "SameFrame One" && cur.Name != "SameFrame Two") {
		t.Fatalf("Enter+Tab on queue trigger escaped popover to (%v, %+v)", ok, cur)
	}
	assertZeroDiagnostics(t, tt, "r2-bug2-enter-tab")
}

// TestA11yMiniPlayerOutsideClickRestoresTriggerFocus verifies R2 Bug 3:
// Dismissing a keyboard-opened volume or queue popover by clicking empty
// canvas restores focus to the originating trigger, whereas clicking a real
// focusable button outside leaves focus on that clicked button.
func TestA11yMiniPlayerOutsideClickRestoresTriggerFocus(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, run := demoApp(t)
	p := NewPlayback()
	p.Available.Set(true)
	a.Player = p
	tt := ui.NewTester(a.View, 1280, 800)
	defer tt.Close()
	tt.SetReduceMotion(true)
	run(func() bool { return a.Store.Loaded })
	a.Go(ScreenQueue)
	settleTester(tt)

	tracks := []listening.Track{
		{ID: "oc-1", Title: "Canvas Song One", Artist: "Artist A", Duration: 180 * time.Second},
		{ID: "oc-2", Title: "Canvas Song Two", Artist: "Artist B", Duration: 200 * time.Second},
	}
	p.Begin(tracks, listening.Start{Index: 0, Volume: 0.7})
	p.SetState(listening.Status{ID: "oc-1", Index: 0, Playing: true, Volume: 0.7, Duration: 180 * time.Second})
	settleTester(tt)

	// 1. Keyboard open Volume -> click empty canvas (900, 400) -> focus returns to player-speaker.
	if err := tt.Focus(locales.PlayerVolume()); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	settleTester(tt)
	tt.ClickAt(ui.Point{X: 900, Y: 400})
	settleTester(tt)
	if spk, _ := tt.AccessByRole(ui.RoleButton, locales.PlayerVolume()); spk.Expanded || !spk.Focused {
		t.Fatalf("volume outside blank click: Expanded=%v Focused=%v, want false / true", spk.Expanded, spk.Focused)
	}

	// 2. Keyboard open Queue -> click empty canvas (900, 400) -> focus returns to player-queue.
	if err := tt.Focus(locales.PlayerQueue()); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	settleTester(tt)
	tt.ClickAt(ui.Point{X: 900, Y: 400})
	settleTester(tt)
	if qBtn, _ := tt.AccessByRole(ui.RoleButton, locales.PlayerQueue()); qBtn.Expanded || !qBtn.Focused {
		t.Fatalf("queue outside blank click: Expanded=%v Focused=%v, want false / true", qBtn.Expanded, qBtn.Focused)
	}

	// 3. Keyboard open Queue -> click real outside sidebar button (Library) -> focus stays on Library (no steal).
	tt.Key(0, ui.KeyEnter)
	settleTester(tt)
	libBtn, ok := tt.AccessByRole(ui.RoleButton, locales.NavLibrary())
	if !ok {
		t.Fatalf("missing %q nav button", locales.NavLibrary())
	}
	tt.ClickAt(libBtn.Bounds.Center())
	settleTester(tt)
	if qBtn, _ := tt.AccessByRole(ui.RoleButton, locales.PlayerQueue()); qBtn.Expanded {
		t.Fatal("mini-queue stayed open after clicking external Library nav button")
	}
	if cur, ok := focusedAccess(tt); !ok || cur.Name != locales.NavLibrary() {
		t.Fatalf("clicking external Library button lost/stole focus: (%v, %+v)", ok, cur)
	}
	assertZeroDiagnostics(t, tt, "r2-bug3-outside-click")
}

// TestA11yProgrammaticSelectEscSameFrameTypingDoesNotEditOffscreenInput verifies
// R3 Bug 1: when an offscreen input (Active jobs) holds focus and a deep
// dropdown (Language) is opened programmatically, Escape must synchronously
// restore focus to the Language trigger inside popLayer—never momentarily back
// to Active jobs—so immediate same-frame Key5 + TextInput("5") cannot edit the
// offscreen Active jobs field.
func TestA11yProgrammaticSelectEscSameFrameTypingDoesNotEditOffscreenInput(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	jobsSig := ui.NewSignal("3")
	langSig := ui.NewSignal("en")
	langOpen := ui.NewSignal(false)
	st := ui.NewScrollState()

	var jobsInput *ui.TextInputElement
	var langTrigger ui.Element
	syncSawJobsFocused := false
	syncSawTriggerFocused := false

	view := func() {
		a.ensureSignals()
		c := ui.Current()
		uikit.BindWindowApp(c, a)
		root := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill))
		a.rootEl = root
		root.ObserveInput(a.observeUserInput)
		root.Children(func() {
			ui.ScrollView().TrackScroll(st).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(12), style.Padding(20)).Children(func() {
					_, jobsInput = uikit.FieldBoxLabeled("active-jobs", locales.FieldMaxJobsLabel(), jobsSig, "3", false)
					ui.ButtonBase().Label("Next focus stop").Style(style.Height(32)).Children(func() {
						ui.Text("Next focus stop")
					})
					ui.Box().Style(style.Height(1750))
					sel := ui.SelectBaseOpen(langSig, langOpen)
					langTrigger = uikit.SettingsSelectOptions("app-language", locales.SettingsLanguageLabel(), settingsChoiceWidth, langSig, sel, func() []settingsChoice {
						return []settingsChoice{
							{Value: "en", Label: "English"},
							{Value: "ja", Label: "日本語"},
						}
					})
					// Runs synchronously immediately after SelectBase's popLayer
					// on close—before c.Post / next frame—proving no same-frame
					// focus leak back onto the offscreen Active jobs input.
					ui.Watch(langOpen.Get, func(open, prev bool) {
						if prev && !open {
							if jobsInput != nil && jobsInput.Focused() {
								syncSawJobsFocused = true
							}
							if langTrigger.Valid() && langTrigger.Focused() {
								syncSawTriggerFocused = true
							}
						}
					})
				})
			})
		})
	}
	tt := stillTester(view, 1280, 800)
	defer tt.Close()
	settleTester(tt)

	// Focus Active jobs, scroll to bottom, programmatically open Language.
	jobsIn, ok := tt.AccessByRole(ui.RoleTextField, locales.FieldMaxJobsLabel())
	if !ok {
		t.Fatal("missing Active jobs text field")
	}
	tt.ClickAt(jobsIn.Bounds.Center())
	settleTester(tt)
	st.ScrollTo(0, st.MaxY())
	settleTester(tt)
	langOpen.Set(true)
	tt.Frame()
	if btn, _ := tt.AccessByRole(ui.RolePopUpButton, locales.SettingsLanguageLabel()); !btn.Expanded {
		t.Fatal("Language dropdown did not open programmatically")
	}

	// Dispatch Escape + Key5 + TextInput("5") back-to-back without settling.
	tt.KeyPress(0, ui.KeyEscape)
	tt.KeyPress(0, ui.Key5)
	tt.Type("5")
	tt.KeyRelease(0, ui.Key5)
	tt.KeyRelease(0, ui.KeyEscape)
	settleTester(tt)

	if syncSawJobsFocused || !syncSawTriggerFocused {
		t.Fatalf("synchronous post-popLayer focus wrong: jobsFocused=%v triggerFocused=%v (want false / true)", syncSawJobsFocused, syncSawTriggerFocused)
	}
	if jobsSig.Peek() != "3" {
		t.Fatalf("same-frame Esc+Key5+Type mutated offscreen Active jobs to %q, want \"3\"", jobsSig.Peek())
	}
	if cur, ok := focusedAccess(tt); !ok || cur.Role != ui.RolePopUpButton || cur.Name != locales.SettingsLanguageLabel() {
		t.Fatalf("focus after Esc+Key5+Type = (%v, %+v), want Language popUpButton", ok, cur)
	}
	assertZeroDiagnostics(t, tt, "r3-bug1-prog-select-esc-type")
}

// TestA11yProgrammaticSelectTabAdvancesFromTriggerWithoutScrollJump verifies
// R3 Bug 2: after focusing an offscreen top input (Active jobs), scrolling to
// the bottom, and programmatically opening Language, pressing Tab or Shift+Tab
// must advance from the Language trigger to its immediate neighbors without
// jumping the viewport back up to Active jobs.
func TestA11yProgrammaticSelectTabAdvancesFromTriggerWithoutScrollJump(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	a, _ := newTestApp(remoteSettings())
	jobsSig := ui.NewSignal("3")
	langSig := ui.NewSignal("en")
	langOpen := ui.NewSignal(false)
	st := ui.NewScrollState()

	view := func() {
		a.ensureSignals()
		c := ui.Current()
		uikit.BindWindowApp(c, a)
		root := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill))
		a.rootEl = root
		root.ObserveInput(a.observeUserInput)
		root.Children(func() {
			ui.ScrollView().TrackScroll(st).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(12), style.Padding(20)).Children(func() {
					_, _ = uikit.FieldBoxLabeled("active-jobs", locales.FieldMaxJobsLabel(), jobsSig, "3", false)
					ui.ButtonBase().Label("Next focus stop").Style(style.Height(32)).Children(func() {
						ui.Text("Next focus stop")
					})
					ui.Box().Style(style.Height(1750))
					ui.ButtonBase().Label("Before language").Style(style.Height(32)).Children(func() {
						ui.Text("Before language")
					})
					sel := ui.SelectBaseOpen(langSig, langOpen)
					uikit.SettingsSelectOptions("app-language", locales.SettingsLanguageLabel(), settingsChoiceWidth, langSig, sel, func() []settingsChoice {
						return []settingsChoice{
							{Value: "en", Label: "English"},
							{Value: "ja", Label: "日本語"},
						}
					})
					ui.ButtonBase().Label("After language").Style(style.Height(32)).Children(func() {
						ui.Text("After language")
					})
				})
			})
		})
	}
	tt := stillTester(view, 1280, 800)
	defer tt.Close()
	settleTester(tt)

	openFromOffscreenJobs := func() float32 {
		t.Helper()
		st.ScrollTo(0, 0)
		settleTester(tt)
		jobsIn, ok := tt.AccessByRole(ui.RoleTextField, locales.FieldMaxJobsLabel())
		if !ok {
			t.Fatal("missing Active jobs text field")
		}
		tt.ClickAt(jobsIn.Bounds.Center())
		settleTester(tt)
		st.ScrollTo(0, st.MaxY())
		settleTester(tt)
		deepY := st.Y()
		if deepY < 1000 {
			t.Fatalf("expected scroll >= 1000 DIPs, got %.1f", deepY)
		}
		langOpen.Set(true)
		tt.Frame()
		if btn, _ := tt.AccessByRole(ui.RolePopUpButton, locales.SettingsLanguageLabel()); !btn.Expanded {
			t.Fatal("Language dropdown did not open programmatically")
		}
		return deepY
	}

	// 1. Real Tab advances to "After language" with zero jump back to Active jobs.
	deepY := openFromOffscreenJobs()
	tt.Key(0, ui.KeyTab)
	settleTester(tt)
	if cur, ok := focusedAccess(tt); !ok || cur.Name != "After language" {
		t.Fatalf("Tab from programmatically opened Language focused (%v, %+v), want \"After language\"", ok, cur)
	}
	if afterY := st.Y(); deepY-afterY > 120 {
		t.Fatalf("Tab from programmatically opened Language jumped viewport %.1f -> %.1f", deepY, afterY)
	}

	// 2. Real Shift+Tab moves to "Before language" with zero jump back to Active jobs.
	deepY = openFromOffscreenJobs()
	tt.Key(ui.Shift, ui.KeyTab)
	settleTester(tt)
	if cur, ok := focusedAccess(tt); !ok || cur.Name != "Before language" {
		t.Fatalf("Shift+Tab from programmatically opened Language focused (%v, %+v), want \"Before language\"", ok, cur)
	}
	if afterY := st.Y(); deepY-afterY > 120 {
		t.Fatalf("Shift+Tab from programmatically opened Language jumped viewport %.1f -> %.1f", deepY, afterY)
	}
	assertZeroDiagnostics(t, tt, "r3-bug2-prog-select-tab")
}
