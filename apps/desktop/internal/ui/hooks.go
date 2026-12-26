package ui

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/hooks"
)

type hookEventOption struct {
	id    string
	label func() string
}

// hookEvents, hookSystemEvents and hookTypes are the events and job types a
// hook runs on, in the order the editor offers them.
var (
	hookEvents = []hookEventOption{
		{"job_finished", locales.HookEventFinished}, {"job_failed", locales.HookEventFailed}, {"job_cancelled", locales.HookEventCancelled}, {"job_queued", locales.HookEventQueued},
	}
	hookSystemEvents = []hookEventOption{
		{"account_auth_failed", locales.HookEventAccountAuth}, {"library_sync_failed", locales.HookEventLibrarySync}, {"disk_check_issues", locales.HookEventDiskCheck},
	}
	allHookEvents = append(slices.Clone(hookEvents), hookSystemEvents...)
	hookTypes     = []struct {
		id    string
		label func() string
	}{
		{"song", locales.HookTypeSongs}, {"album", locales.HookTypeAlbums}, {"playlist", locales.HookTypePlaylists}, {"artist", locales.HookTypeArtists}, {"station", locales.HookTypeStations}, {"music-video", locales.FieldGroupMusicVideos},
	}
)

// hookTestShown is how long a row says how its test went.
const hookTestShown = 10 * time.Second

// hookSheet is the sheet that adds a webhook, or edits one.
type hookSheet struct {
	command hooks.Entry
	open    bool
	// editing is the hook edited, "" when adding; kind is the service it
	// looks made for.
	editing, kind string
	// preset is the service whose fields show, "" for the list of them;
	// replace, when editing, points the hook at a service anew.
	preset           string
	replace          bool
	focusFirst       bool
	name             string
	fields           map[string]*string
	choice           map[string]*int
	events           map[string]bool
	unknownEvents    []string
	types            map[string]bool
	skipEmpty        bool
	debounce         string
	savedDebounce    string
	busy             bool
	saveSeq          uint64
	saveConnGen      uint64
	since            time.Time
	err              string
	baseSnap         string
	baseRev          string
	seenRemoteSnap   string
	conflictKind     string // "", "changed", or "deleted"
	conflictAck      bool
	conflictLocked   bool
	conflictHooksPtr *client.Hooks
	recreating       bool
	reloadGen        uint64

	nameSig      *ui.Signal[string]
	skipEmptySig *ui.Signal[bool]
	debounceSig  *ui.Signal[string]
	fieldSigs    map[string]*ui.Signal[string]
	secretShown  map[string]*ui.Signal[bool]
	choiceSigs   map[string]*ui.Signal[int]
}

func (d *hookSheet) ensureSignals() {
	if d.nameSig == nil {
		d.nameSig = ui.NewSignal(d.name)
	}
	if d.skipEmptySig == nil {
		d.skipEmptySig = ui.NewSignal(d.skipEmpty)
	}
	if d.debounceSig == nil {
		d.debounceSig = ui.NewSignal(d.debounce)
	}
	if d.fieldSigs == nil {
		d.fieldSigs = map[string]*ui.Signal[string]{}
	}
	if d.secretShown == nil {
		d.secretShown = map[string]*ui.Signal[bool]{}
	}
	if d.choiceSigs == nil {
		d.choiceSigs = map[string]*ui.Signal[int]{}
	}
	for k, p := range d.fields {
		if d.fieldSigs[k] == nil {
			v := ""
			if p != nil {
				v = *p
			}
			d.fieldSigs[k] = ui.NewSignal(v)
		}
		if d.secretShown[k] == nil {
			d.secretShown[k] = ui.NewSignal(false)
		}
	}
	for k, p := range d.choice {
		if d.choiceSigs[k] == nil {
			v := 0
			if p != nil {
				v = *p
			}
			d.choiceSigs[k] = ui.NewSignal(v)
		}
	}
}

// hookLook is the icon and tile color of a hook: what kind of service it
// calls, or a command.
func hookLook(kind string, command bool) (*ui.SVG, style.Color) {
	switch {
	case command:
		return icTerminal, adaptiveInk.TileSettings
	case kind == "notify":
		return icBell, adaptiveInk.TileDisk
	case kind == "library":
		return icSync, adaptiveInk.TileSystem
	}
	return icLink, adaptiveInk.TileQueue
}

// hookList is the Hooks section: the master switch, then each hook of
// hooks.yaml. A webhook is switched, tested, edited and deleted here; a
// command is editable only in a native, owned backend.
func (a *App) hookList() {
	ui.Show(func() bool {
		_ = a.sig.revHooks.Get()
		_ = a.sig.revServer.Get()
		return a.Store.Server.Hooks == nil && a.Store.Server.HooksErr != ""
	}, func() {
		uikit.SettingsNoticeRow("hook-load-err", func() {
			reason := func() string {
				_ = a.sig.revHooks.Get()
				_ = a.sig.revServer.Get()
				return a.Store.Server.HooksErr
			}
			ui.Text(reason).Tooltip(reason).Style(
				style.FontSize(12.5), style.TextColor(adaptiveInk.Bad),
				style.Grow(1), style.Shrink(1), style.MinWidth(0),
				style.SingleLine(true), style.Ellipsis("…"),
			)
			button(buttonPlain, locales.ActionRetry(), icSync).OnClick(func() {
				a.Store.RefreshHooks()
				a.Sync()
			})
		}, a.revealMotion())
	})
	ui.Show(func() bool {
		_ = a.sig.revHooks.Get()
		_ = a.sig.revServer.Get()
		return a.Store.Server.Hooks != nil
	}, func() {
		initOn := false
		if h := a.Store.Server.Hooks; h != nil {
			initOn = h.Enabled
		}
		onSig := ui.NewSignal(initOn)
		ui.Watch(func() bool {
			_ = a.sig.revHooks.Get()
			_ = a.sig.revServer.Get()
			if h := a.Store.Server.Hooks; h != nil {
				return h.Enabled
			}
			return false
		}, func(v, _ bool) {
			onSig.Set(v)
		})
		// The master switch is the card's first row, as a section's own switch
		// is among its fields (fieldRow).
		uikit.SettingsGroup("hook-list", func() {
			// Built from the right, so the switch, not its title, is what
			// "Run hooks" names first.
			ui.Row().Key("hooks-on-row").Style(style.Reverse(true), style.Gap(12), style.Padding(12, 0, 12, 0), style.MinHeight(54), style.Align(style.Center)).Children(func() {
				togBtn := uikit.Toggle("hooks-on", onSig, locales.HookRunHooks())
				a.hookToggleBtn = togBtn
				ui.OnCleanup(func() {
					if a.hookToggleBtn == togBtn {
						a.hookToggleBtn = ui.Element{}
					}
				})
				togBtn.OnChange(func() {
					a.Store.SetHooksEnabled(onSig.Peek())
					a.Sync()
				})
				ui.Show(func() bool {
					_ = a.sig.revHooks.Get()
					_ = a.sig.revServer.Get()
					h := a.Store.Server.Hooks
					return h != nil && len(h.Entries) > 0 && (len(a.Store.Server.HookPresets) > 0 || a.localCommands() != nil)
				}, func() {
					addBtn := button(buttonPlain, locales.HookAddHook(), icPlus)
					a.hookAddBtn = addBtn
					ui.OnCleanup(func() {
						if a.hookAddBtn == addBtn {
							a.hookAddBtn = ui.Element{}
						}
					})
					addBtn.OnClick(func() {
						a.openHookSheet(nil, "")
					})
				})
				ui.Text(locales.HookRunHooks()).Style(style.FontSize(13), style.FontWeight(600), style.Grow(1))
			})
			ui.Show(func() bool {
				_ = a.sig.revHooks.Get()
				_ = a.sig.revServer.Get()
				h := a.Store.Server.Hooks
				return h == nil || len(h.Entries) == 0
			}, func() {
				ui.Show(func() bool {
					_ = a.sig.revHooks.Get()
					_ = a.sig.revServer.Get()
					return (len(a.Store.Server.HookPresets) > 0 || a.localCommands() != nil)
				}, func() {
					ui.Column().Key("presets").Style(style.Padding(14, 0, 14, 0)).Children(func() {
						a.presetGrid(true, func(id string) { a.openHookSheet(nil, id) })
					})
				})
			}, func() {
				// Keep the master-disabled warning retained and toggle via Hidden
				// bound to onSig (already synced with Hooks.Enabled) so flipping
				// Run hooks causes zero element rebuilds and zero extra revServer bindings.
				uikit.InlineBanner("hooks-master-disabled", bannerWarn, style.Gap(10), style.Align(style.Center), style.Margin(0, 0, 8, 0)).
					Hidden(onSig.Get).IgnoreInput(onSig.Get).AccessHidden(onSig.Get).Children(func() {
					ui.Icon(icWarn).Style(style.FontSize(14), style.TextColor(adaptiveInk.Warn), style.NoShrink(true))
					ui.Text(locales.HookMasterDisabledNotice()).TooltipTruncated().Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Fg), style.Grow(1), style.Shrink(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
					button(buttonPlain, locales.ActionEnableNow(), nil).Key("hooks-enable-now").Style(style.NoShrink(true)).OnClick(func() {
						a.Store.SetHooksEnabled(true)
						a.Sync()
					})
				})
				// Reconcile flat hook snapshots into a bounded ui.Store so
				// toggling one hook wakes only that row's Select bindings and
				// animates its switch smoothly instead of remounting rows.
				ui.ForStore(a.hooksListStore(), func(h hookSnap) string {
					return h.Key
				}, func(item *ui.Store[hookSnap]) {
					a.hookRow(item)
				})
			})
		})
	})
}

func (a *App) hookRow(item *ui.Store[hookSnap]) {
	initE := item.Peek()
	entryName := initE.Name
	command := initE.Type != "webhook"
	activeMemo := item.Select(func(h *hookSnap) bool {
		return h.Enabled && h.HooksEnabled
	})
	type hookSubKey struct {
		sub string
		col style.Color
		tip string
	}
	subSnapMemo := item.Select(func(h *hookSnap) hookSnap { return *h })
	type hookChipsKey struct {
		events string
		types  string
		runs   string
	}
	chipsMemo := item.Select(func(h *hookSnap) hookChipsKey {
		var events []string
		for idx, ev := range allHookEvents {
			if h.EventsMask&(1<<idx) != 0 {
				events = append(events, ev.label())
			}
		}
		var types []string
		allTypes := uint8((1 << len(hookTypes)) - 1)
		if h.JobTypesMask != 0 && h.JobTypesMask != allTypes {
			for idx, tp := range hookTypes {
				if h.JobTypesMask&(1<<idx) != 0 {
					types = append(types, tp.label())
				}
			}
		}
		runs := ""
		if h.StatsOK+h.StatsFail > 0 {
			runs = fmt.Sprintf("%d ✓ · %d ✕", h.StatsOK, h.StatsFail)
		}
		return hookChipsKey{
			events: strings.Join(events, " · "),
			types:  strings.Join(types, ", "),
			runs:   runs,
		}
	})
	renderIcon := func() {
		presetKind := "custom"
		if initE.PresetFound {
			presetKind = initE.PresetKind
		}
		ic, tile := hookLook(presetKind, command)
		ui.Box().Style(style.Width(30), style.Height(30), style.NoShrink(true), style.Radius(radiusInner), style.Background(tile.Alpha(0.16)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Icon(ic).Style(style.FontSize(15), style.TextColor(tile))
		})
	}
	renderTitle := func() {
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Text(entryName).Style(
				style.FontSize(13), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"),
				style.TextColor(func() style.Color {
					if !activeMemo.Get() {
						return adaptiveInk.Faint
					}
					return adaptiveInk.Fg
				}),
			)
			ui.DynamicOn(func() hookSubKey {
				h := subSnapMemo.Get()
				sub, col, tip := a.hookSubtitleSnap(h, h.Type != "webhook")
				return hookSubKey{sub: sub, col: col, tip: tip}
			}, func(sk hookSubKey) {
				t := uikit.MetaText(sk.sub, 11).Style(style.TextColor(sk.col), style.SingleLine(true), style.Ellipsis("…"))
				if sk.tip != "" {
					t.Tooltip(sk.tip)
				}
			})
		})
	}
	renderControls := func() {
		if !command {
			a.hookRowControls(entryName, item, false)
			return
		}
		ui.DynamicOn(func() bool {
			_ = a.sig.revConn.Get()
			_ = a.sig.revServer.Get()
			return initE.Type == "exec" && a.localCommands() != nil
		}, func(editable bool) {
			if !editable {
				ui.Row().Style(style.Gap(5), style.Align(style.Center)).Label(locales.HookEditedInYAML()).Children(func() {
					ui.Icon(icLock).Style(style.FontSize(12), style.TextColor(adaptiveInk.Faint))
					uikit.Mono("hooks.yaml", 11).Style(style.TextColor(adaptiveInk.Faint))
				})
				return
			}
			a.hookRowControls(entryName, item, true)
		})
	}
	ui.DynamicOn(a.isPhone, func(phone bool) {
		if phone {
			ui.Column().Key("hook-"+entryName).Style(style.Width(style.Fill), style.Padding(12, 0), style.Gap(8)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
					renderIcon()
					renderTitle()
				})
				ui.DynamicOn(chipsMemo.Get, func(ck hookChipsKey) {
					ui.Row().Style(style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
						uikit.Chip(ck.events, style.Color{}).Style(style.Shrink(1), style.MinWidth(0))
						if ck.types != "" {
							uikit.Chip(ck.types, style.Color{}).Style(style.Shrink(1), style.MinWidth(0))
						}
						if ck.runs != "" {
							uikit.Mono(ck.runs, 11).Style(style.TextColor(adaptiveInk.Muted), style.SingleLine(true))
						}
					})
				})
				ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center), style.Justify(style.End)).Children(renderControls)
			})
			return
		}
		ui.Row().Key("hook-"+entryName).Style(style.Height(58), style.Gap(12), style.Align(style.Center)).Children(func() {
			renderIcon()
			renderTitle()
			ui.DynamicOn(chipsMemo.Get, func(ck hookChipsKey) {
				ui.Row().Style(style.Gap(6), style.Shrink(4), style.MinWidth(0)).Children(func() {
					// One chip for the events, so a narrow row cuts one label.
					uikit.Chip(ck.events, style.Color{}).Style(style.Shrink(1), style.MinWidth(0))
					if ck.types != "" {
						uikit.Chip(ck.types, style.Color{}).Style(style.Shrink(1), style.MinWidth(0))
					}
				})
				if ck.runs != "" {
					uikit.Mono(ck.runs, 11.5).Style(style.TextColor(adaptiveInk.Muted), style.SingleLine(true))
				}
			})
			// One width for either kind of row, so the chips end in a line.
			ui.Row().Style(style.Width(hookControls), style.Gap(10), style.Align(style.Center), style.Justify(style.End)).Children(renderControls)
		})
	})
}

// hookControls is the width of a row's controls: a webhook's Test, switch
// and menu.
const hookControls = 150

func (a *App) hookRowControls(name string, item *ui.Store[hookSnap], command bool) {
	if !command {
		button(buttonGhost, locales.ActionTest(), nil).Label(locales.HookTestLabel(name)).OnClick(func() {
			a.Store.TestHook(name)
			a.Sync()
		})
	}
	enabledMemo := item.Select(func(h *hookSnap) bool { return h.Enabled })
	onSig := ui.NewSignal(item.Peek().Enabled)
	ui.Watch(enabledMemo.Get, func(v, _ bool) {
		onSig.Set(v)
	})
	uikit.Toggle("on-"+name, onSig, locales.HookToggleOn(name)).OnChange(func() {
		if command {
			a.toggleCommand(name, onSig.Peek())
			return
		}
		a.Store.SwitchHook(name, onSig.Peek())
		a.Sync()
	})
	moreBtn := uikit.MoreIconButton("more-"+name, func(m *ui.Menu) {
		m.Item(locales.HookEditEllipsis()).OnClick(func() {
			entry := a.hookEntry(name)
			a.openHookSheet(&entry, "")
		})
		m.Separator()
		m.Item(locales.HookDeleteEllipsis()).OnClick(func() {
			neighbors := a.adjacentHookNames(name)
			a.openConfirm(&pendingChange{open: true, danger: true, verb: locales.ActionDelete(),
				title: locales.HookDeleteTitle(name),
				body:  locales.HookDeleteBody(),
				apply: func() {
					if command {
						if act := a.localCommands(); act != nil {
							act.EditLocalExecHook(name, nil, a.commandChanged)
						}
						return
					}
					a.Store.DeleteHook(name)
				},
				afterConfirm: func(keyed bool) {
					a.pendingHookDeleteName = name
					a.pendingHookFocus = neighbors
					a.pendingHookFocusKeyed = keyed
					if _, exists := a.hookEntryByName(name); !exists {
						a.restoreHookDeleteFocus()
					}
				},
			})
		})
	}).Label(locales.AccountMoreActionsFor(name))
	if a.hookMoreBtns == nil {
		a.hookMoreBtns = map[string]ui.Element{}
	}
	a.hookMoreBtns[name] = moreBtn
	ui.OnCleanup(func() {
		if cur, ok := a.hookMoreBtns[name]; ok && cur == moreBtn {
			delete(a.hookMoreBtns, name)
		}
		if a.pendingHookDeleteName == name {
			if c := a.uiCtx(); c != nil {
				c.Post(a.restoreHookDeleteFocus)
			} else {
				a.restoreHookDeleteFocus()
			}
		}
	})
}

func (a *App) adjacentHookNames(name string) []string {
	h := a.Store.Server.Hooks
	if h == nil {
		return nil
	}
	idx := slices.IndexFunc(h.Entries, func(e client.HookEntry) bool { return e.Name == name })
	if idx < 0 {
		return nil
	}
	var out []string
	if idx+1 < len(h.Entries) {
		out = append(out, h.Entries[idx+1].Name)
	}
	if idx-1 >= 0 {
		out = append(out, h.Entries[idx-1].Name)
	}
	return out
}

func (a *App) restoreHookDeleteFocus() {
	if a.pendingHookDeleteName == "" {
		return
	}
	targets := a.pendingHookFocus
	keyed := a.pendingHookFocusKeyed
	a.pendingHookDeleteName = ""
	a.pendingHookFocus = nil
	a.pendingHookFocusKeyed = false
	opts := ui.FocusOptions{PreventScroll: true, FocusVisible: keyed, NoRing: !keyed}
	for _, n := range targets {
		if el, ok := a.hookMoreBtns[n]; ok && el.Valid() {
			el.Focus(opts)
			return
		}
	}
	if a.hookAddBtn.Valid() {
		a.hookAddBtn.Focus(opts)
		return
	}
	if a.hookToggleBtn.Valid() {
		a.hookToggleBtn.Focus(opts)
	}
}

// hookSubtitleSnap is the line under a hook's name: how its last test went for
// a while after it, else what it calls.
func (a *App) hookSubtitleSnap(h hookSnap, command bool) (string, style.Color, string) {
	c := a.uiCtx()
	if h.TestHas {
		at := time.Unix(0, h.TestAtNano)
		switch {
		case h.TestRunning && a.waited(true, at):
			return locales.HookSendingTest(), adaptiveInk.Muted, ""
		case !h.TestRunning && c.Now().Sub(at) < hookTestShown:
			_ = waitedTick.Get()
			cancel := c.After(hookTestShown-c.Now().Sub(at), func() {
				waitedTick.Set(waitedTick.Peek() + 1)
			})
			ui.OnCleanup(cancel)
			if h.TestSucceeded {
				return locales.HookTestSent(), adaptiveInk.OK, ""
			}
			msg := locales.HookTestFailed(localizeHookTestError(h.TestErr))
			return msg, adaptiveInk.Bad, msg
		}
	}
	if command {
		return locales.HookCommand(), adaptiveInk.Muted, ""
	}
	host := strings.TrimPrefix(strings.TrimPrefix(h.Origin, "https://"), "http://")
	pKind, pName := "custom", locales.HookCustom()
	if h.PresetFound {
		pKind, pName = h.PresetKind, hookPresetName(client.HookPreset{ID: h.Preset, Name: h.PresetName, Kind: h.PresetKind})
	}
	if strings.EqualFold(h.Name, pName) || pKind == "custom" {
		return host, adaptiveInk.Muted, ""
	}
	return pName + " · " + host, adaptiveInk.Muted, ""
}

// findPreset is the backend's preset with id.
func (a *App) findPreset(id string) (client.HookPreset, bool) {
	if id == execPresetID && a.localCommands() != nil {
		return commandPreset(), true
	}
	ps := a.Store.Server.HookPresets
	if i := slices.IndexFunc(ps, func(p client.HookPreset) bool { return p.ID == id }); i >= 0 {
		return ps[i], true
	}
	return client.HookPreset{}, false
}

// hookPreset is the preset a webhook was built from, or Custom for one
// written by hand.
func (a *App) hookPreset(id string) client.HookPreset {
	if p, ok := a.findPreset(id); ok {
		return p
	}
	return client.HookPreset{ID: "custom", Name: locales.HookCustom(), Kind: "custom"}
}

// presetGrid is the services a new hook can call, by kind.
func (a *App) presetGrid(adding bool, pick func(id string)) {
	ui.DynamicOn(func() string {
		_ = a.sig.revConn.Get()
		_ = a.sig.revHooks.Get()
		_ = a.sig.revServer.Get()
		var sb strings.Builder
		if adding && a.localCommands() != nil {
			sb.WriteString("local-exec;")
		}
		for _, p := range a.Store.Server.HookPresets {
			sb.WriteString(p.ID)
			sb.WriteByte(':')
			sb.WriteString(p.Kind)
			sb.WriteByte(':')
			sb.WriteString(p.Name)
			sb.WriteByte(';')
		}
		return sb.String()
	}, func(_ string) {
		presets := a.presetsForGrid(adding)
		groups := []struct {
			label string
			kind  string
		}{{locales.HookGroupNotify(), "notify"}, {locales.HookGroupRefresh(), "library"}, {locales.HookGroupOther(), "custom"}}
		ui.Column().Style(style.Gap(14)).Children(func() {
			for _, g := range groups {
				ui.Column().Style(style.Gap(8)).Children(func() {
					uikit.Label(g.label)
					// Up to three a row, one width; 1 takes the full row and 2 or 4
					// split into two columns so a group does not leave a lone
					// trailing button (e.g. 2+2 instead of 3+1).
					cols := presetGridCols(countPresets(presets, g.kind))
					ui.Box().Style(style.Columns(func() style.TrackList {
						if a.isPhone() || a.settingsWidth() < 500 {
							return style.Repeat(1, style.Fr(1))
						}
						return style.Repeat(cols, style.Fr(1))
					}), style.Gap(8)).Children(func() {
						for _, p := range presets {
							if p.Kind != g.kind {
								continue
							}
							ic, tile := hookLook(p.Kind, p.ID == execPresetID)
							id := p.ID
							name := hookPresetName(p)
							b := ui.ButtonBase().Key("preset-"+p.ID).Label(name).Style(
								style.Height(36), style.Padding(0, 12, 0, 12), style.Gap(8),
								style.Radius(radiusControl), style.Align(style.Center),
								style.Background(adaptiveInk.Raise2), style.BorderWidth(1), style.BorderColor(adaptiveInk.Line2),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(adaptiveInk.Track)),
							)
							b.OnClick(func() {
								pick(id)
							})
							b.Children(func() {
								ui.Icon(ic).Style(style.FontSize(14), style.TextColor(tile))
								ui.Text(name).Style(style.FontSize(13), style.FontWeight(600), style.SingleLine(true))
							})
						}
					})
				})
			}
		})
	})
}

// countPresets is how many of presets are of kind.
func countPresets(presets []client.HookPreset, kind string) int {
	n := 0
	for _, p := range presets {
		if p.Kind == kind {
			n++
		}
	}
	return n
}

// presetGridCols picks a balanced column count (up to 3) for a preset group:
// 1 spans the full row, 2 or 4 use two columns (avoiding a 3+1 orphan row),
// and all other counts use three columns.
func presetGridCols(n int) int {
	switch {
	case n <= 1:
		return 1
	case n == 2 || n == 4:
		return 2
	default:
		return 3
	}
}

// OpenHookSheet opens the add-hook sheet for preset ("" opens the preset picker).
// Used by headless screenshot automation.
func (a *App) OpenHookSheet(preset string) {
	a.openHookSheet(nil, preset)
}

// CloseHookSheet dismisses the hook sheet if open.
func (a *App) CloseHookSheet() {
	if a.hookAsk != nil {
		a.hookAsk.open = false
		a.hookAsk = nil
	}
	a.sig.hookOpen.Set(false)
	a.Sync()
}

// openHookSheet opens the sheet editing e, or adding a hook of preset
// ("" to pick one) when e is nil.
func (a *App) openHookSheet(e *client.HookEntry, preset string) {
	d := &hookSheet{
		open:       true,
		fields:     map[string]*string{},
		choice:     map[string]*int{},
		events:     map[string]bool{},
		types:      map[string]bool{},
		fieldSigs:  map[string]*ui.Signal[string]{},
		choiceSigs: map[string]*ui.Signal[int]{},
	}
	if e != nil {
		d.editing, d.kind = e.Name, e.Preset
		if e.Type == "exec" && !a.loadCommand(d, e.Name) {
			return
		}
		if e.Type != "exec" {
			d.baseSnap = hookEntrySnapshot(*e)
			d.baseRev = e.Revision
		}
		d.loadEntry(*e)
	} else if preset != "" {
		a.choosePreset(d, preset)
	}
	d.ensureSignals()
	a.hookAsk = d
	a.Sync()
}

func (d *hookSheet) loadEntry(e client.HookEntry) {
	d.kind = e.Preset
	d.skipEmpty = e.SkipEmpty
	if e.DebounceSeconds > 0 {
		d.debounce = strconv.Itoa(e.DebounceSeconds)
	} else {
		d.debounce = ""
	}
	d.events = map[string]bool{}
	d.unknownEvents = nil
	for _, ev := range e.Events {
		if slices.ContainsFunc(allHookEvents, func(o hookEventOption) bool { return o.id == ev }) {
			d.events[ev] = true
		} else {
			d.unknownEvents = append(d.unknownEvents, ev)
		}
	}
	d.types = map[string]bool{}
	for _, t := range e.JobTypes {
		d.types[t] = true
	}
	if d.skipEmptySig != nil {
		d.skipEmptySig.Set(d.skipEmpty)
	}
	if d.debounceSig != nil {
		d.debounceSig.Set(d.debounce)
	}
}

func hookEntrySnapshot(e client.HookEntry) string {
	cp := e
	cp.Events = slices.Clone(e.Events)
	slices.Sort(cp.Events)
	cp.JobTypes = slices.Clone(e.JobTypes)
	slices.Sort(cp.JobTypes)
	cp.HeaderNames = slices.Clone(e.HeaderNames)
	slices.Sort(cp.HeaderNames)
	raw, err := json.Marshal(cp)
	if err != nil {
		return fmt.Sprintf("%+v", cp)
	}
	return string(raw)
}

func (a *App) hookEntryByName(name string) (client.HookEntry, bool) {
	if a.Store == nil || a.Store.Server.Hooks == nil {
		return client.HookEntry{}, false
	}
	for _, e := range a.Store.Server.Hooks.Entries {
		if e.Name == name {
			return e, true
		}
	}
	return client.HookEntry{}, false
}

func (a *App) syncHookConflict(d *hookSheet) bool {
	if d == nil || d.editing == "" || d.preset == execPresetID || d.busy || d.baseSnap == "" || a.Store == nil || a.Store.Server.Hooks == nil {
		return false
	}
	if d.conflictLocked {
		if a.Store.Server.Hooks == d.conflictHooksPtr {
			return false
		}
		d.conflictLocked = false
		d.conflictHooksPtr = nil
	}
	prevKind, prevSeen, prevAck := d.conflictKind, d.seenRemoteSnap, d.conflictAck
	cur, ok := a.hookEntryByName(d.editing)
	if !ok {
		d.conflictKind = "deleted"
		if prevKind != "deleted" {
			d.conflictAck = false
		}
		d.seenRemoteSnap = ""
	} else if curSnap := hookEntrySnapshot(cur); curSnap != d.baseSnap {
		d.conflictKind = "changed"
		if curSnap != d.seenRemoteSnap {
			d.seenRemoteSnap = curSnap
			d.conflictAck = false
		}
	} else {
		d.conflictKind = ""
		d.seenRemoteSnap = ""
		d.conflictAck = false
	}
	return d.conflictKind != prevKind || d.seenRemoteSnap != prevSeen || d.conflictAck != prevAck
}

// choosePreset shows preset's fields in d; a new hook takes its name and
// events.
func (a *App) choosePreset(d *hookSheet, id string) {
	p, _ := a.findPreset(id)
	d.preset, d.focusFirst, d.err = id, true, ""
	d.fields, d.choice = map[string]*string{}, map[string]*int{}
	d.fieldSigs, d.secretShown, d.choiceSigs = map[string]*ui.Signal[string]{}, map[string]*ui.Signal[bool]{}, map[string]*ui.Signal[int]{}
	for _, f := range p.Fields {
		d.fields[f.Key] = new(string)
		d.fieldSigs[f.Key] = ui.NewSignal("")
		d.secretShown[f.Key] = ui.NewSignal(false)
		i := max(0, slices.Index(f.Choices, f.Default))
		d.choice[f.Key] = &i
		d.choiceSigs[f.Key] = ui.NewSignal(i)
	}
	if d.editing != "" || d.recreating {
		if p.Kind != "library" {
			d.debounce = ""
			if d.debounceSig != nil {
				d.debounceSig.Set("")
			}
		} else if d.debounce == "" {
			if d.savedDebounce != "" {
				d.debounce = d.savedDebounce
			} else if p.DebounceSeconds > 0 {
				d.debounce = strconv.Itoa(p.DebounceSeconds)
			}
			if d.debounceSig != nil {
				d.debounceSig.Set(d.debounce)
			}
		}
		a.Sync()
		return
	}
	d.name = a.freeHookName(id)
	if d.nameSig != nil {
		d.nameSig.Set(d.name)
	} else {
		d.nameSig = ui.NewSignal(d.name)
	}
	d.skipEmpty = p.SkipEmpty
	if d.skipEmptySig != nil {
		d.skipEmptySig.Set(d.skipEmpty)
	} else {
		d.skipEmptySig = ui.NewSignal(d.skipEmpty)
	}
	if p.DebounceSeconds > 0 {
		d.debounce = strconv.Itoa(p.DebounceSeconds)
	} else {
		d.debounce = ""
	}
	if d.debounceSig != nil {
		d.debounceSig.Set(d.debounce)
	} else {
		d.debounceSig = ui.NewSignal(d.debounce)
	}
	d.events = map[string]bool{}
	for _, ev := range p.Events {
		d.events[ev] = true
	}
	a.Sync()
}

// freeHookName is base, or base-2, base-3… when a hook has it.
func (a *App) freeHookName(base string) string {
	taken := func(n string) bool {
		h := a.Store.Server.Hooks
		return h != nil && slices.ContainsFunc(h.Entries, func(e client.HookEntry) bool { return e.Name == n })
	}
	name := base
	for i := 2; taken(name); i++ {
		name = fmt.Sprintf("%s-%d", base, i)
	}
	return name
}

type hookBodyKey struct {
	picking   bool
	editing   string
	preset    string
	replace   bool
	reloadGen uint64
}

// hookDialog is the sheet, while one is open.
func (a *App) hookDialog() {
	a.ensureSignals()
	ui.Watch(a.sig.hookOpen.Get, func(open, prev bool) {
		if prev && !open && a.hookAsk != nil {
			a.syncSheetConnGen()
			if a.hookAsk.busy {
				a.sig.hookOpen.Set(true)
				return
			}
			a.hookAsk.open = false
		}
	})
	a.dialogBase(a.sig.hookOpen, func(back, panel ui.Element) {
		c := ui.Current()
		d := a.hookAsk
		if d == nil {
			return
		}
		ui.OnCleanup(func() {
			c.Post(func() {
				if a.hookAsk == d && !d.open {
					a.hookAsk = nil
				}
			})
		})
		d.ensureSignals()
		sheetTitle := func() string {
			_ = a.sig.revHooks.Get()
			_ = a.sig.revHookForm.Get()
			return a.hookSheetTitle(d)
		}
		panel.Key("hook-sheet").Label(sheetTitle).Style(
			style.Dynamic(func() style.Attr {
				if a.isPhone() {
					return style.Of(style.Width(style.Fill), style.Padding(16), style.Gap(14))
				}
				return style.Of(style.Width(480), style.Padding(padCard+4), style.Gap(18))
			}),
		)
		isPicking := func() bool {
			_ = a.sig.revHooks.Get()
			_ = a.sig.revHookForm.Get()
			return d.preset == "" && (d.editing == "" || d.replace)
		}
		slowFn := func() bool {
			_ = a.sig.revHookForm.Get()
			return a.waited(d.busy, d.since)
		}
		ui.Row().Style(style.Height(28), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Show(func() bool {
				picking := isPicking()
				return d.preset != "" && (d.editing == "" || d.replace) || picking && d.replace
			}, func() {
				b := ui.ButtonBase().Key("hook-back").Label(locales.ActionBack()).Disabled(slowFn).Style(
					style.Width(28), style.Height(28), style.Radius(radiusControl),
					style.Align(style.Center), style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(adaptiveInk.Track)),
					style.Disabled(style.Opacity(0.45)),
				)
				b.OnClick(func() {
					if d.busy {
						return
					}
					if d.preset == "" && (d.editing == "" || d.replace) {
						d.replace = false
						d.debounce = d.savedDebounce
						if d.debounceSig != nil {
							d.debounceSig.Set(d.debounce)
						}
					}
					d.preset, d.err = "", ""
					a.Sync()
				})
				b.Children(func() {
					ui.Icon(icBack).Style(style.FontSize(14), style.TextColor(adaptiveInk.Muted))
				})
			})
			ui.Text(sheetTitle).Style(style.FontSize(15), style.FontWeight(650), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1))
		})
		ui.Watch(func() uint64 {
			return a.sig.revHooks.Get()
		}, func(_, _ uint64) {
			if a.syncHookConflict(d) {
				a.Sync()
			}
		})
		ui.Show(func() bool {
			_ = a.sig.revHooks.Get()
			_ = a.sig.revHookForm.Get()
			return !isPicking() && d.editing != "" && d.preset != execPresetID && d.conflictKind != ""
		}, func() {
			ui.DynamicOn(func() string {
				_ = a.sig.revHooks.Get()
				_ = a.sig.revHookForm.Get()
				return d.conflictKind
			}, func(kind string) {
				if kind == "" {
					return
				}
				msg := locales.EditorConflictChanged()
				if kind == "deleted" {
					msg = locales.EditorConflictDeleted()
				}
				uikit.InlineBannerColumn("hook-conflict-banner", bannerWarn, style.Gap(8)).Children(func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Icon(icWarn).Style(style.FontSize(14), style.TextColor(adaptiveInk.Warn), style.NoShrink(true))
						ui.Text(msg).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Fg), style.Grow(1), style.Shrink(1), style.MinWidth(0))
					})
					ui.Row().Style(style.Gap(8), style.Justify(style.End), style.Align(style.Center)).Children(func() {
						if kind == "changed" {
							button(buttonPlain, locales.ActionReload(), nil).Key("hook-conflict-reload").Disabled(slowFn).OnClick(func() {
								applyReload := func(cur client.HookEntry) {
									d.baseSnap = hookEntrySnapshot(cur)
									d.baseRev = cur.Revision
									d.seenRemoteSnap = ""
									d.conflictKind = ""
									d.conflictAck = false
									d.conflictLocked = false
									d.conflictHooksPtr = nil
									d.replace = false
									d.recreating = false
									d.reloadGen++
									d.err = ""
									d.kind = cur.Preset
									d.preset = cur.Preset
									if d.preset == "" {
										d.preset = "custom"
									}
									d.fields, d.choice = map[string]*string{}, map[string]*int{}
									d.fieldSigs, d.secretShown, d.choiceSigs = map[string]*ui.Signal[string]{}, map[string]*ui.Signal[bool]{}, map[string]*ui.Signal[int]{}
									d.loadEntry(cur)
									d.ensureSignals()
									a.Sync()
								}
								if d.conflictLocked {
									if a.Store == nil || a.Store.Client() == nil {
										d.err = locales.StoreNotConnected()
										a.Sync()
										return
									}
									now := time.Now()
									if c := a.uiCtx(); c != nil {
										now = c.Now()
									}
									d.saveSeq++
									seq := d.saveSeq
									connGen := a.Store.ConnGen()
									d.saveConnGen = connGen
									d.busy, d.since, d.err = true, now, ""
									a.Sync()
									a.Store.FetchHooksNow(func(_ *client.Hooks, fetchErr string) {
										if a.hookAsk != d || d.saveSeq != seq || a.Store == nil || a.Store.ConnGen() != connGen {
											return
										}
										d.busy = false
										d.saveConnGen = 0
										if fetchErr != "" {
											d.err = fetchErr
											a.Sync()
											return
										}
										if cur, ok := a.hookEntryByName(d.editing); ok {
											applyReload(cur)
											return
										}
										d.conflictKind = "deleted"
										d.conflictAck = false
										d.conflictLocked = false
										d.conflictHooksPtr = nil
										d.seenRemoteSnap = ""
										d.err = locales.EditorConflictDeleted()
										a.Sync()
									})
									return
								}
								if cur, ok := a.hookEntryByName(d.editing); ok {
									applyReload(cur)
								}
							})
							button(buttonPlain, locales.ActionOverwrite(), nil).Key("hook-conflict-overwrite").Disabled(slowFn).OnClick(func() {
								d.conflictAck = true
								a.saveHook(d)
							})
						} else {
							button(buttonPlain, locales.ActionRecreate(), nil).Key("hook-conflict-recreate").Disabled(slowFn).OnClick(func() {
								a.recreateDeletedHook(d)
							})
						}
					})
				})
			})
		})
		sheetScrollSt := ui.NewScrollState()
		sheetScroll := dialogScroll("hook-sheet-scroll", style.Shrink(1), style.MinHeight(0)).TrackScroll(sheetScrollSt)
		a.bindScrollbar(sheetScroll)
		a.watchScroll("hook-sheet-scroll", sheetScrollSt)
		a.fadeEdges(sheetScroll, sheetScrollSt)
		sheetScroll.Children(func() {
			ui.DynamicOn(func() hookBodyKey {
				picking := isPicking()
				return hookBodyKey{picking: picking, editing: d.editing, preset: d.preset, replace: d.replace, reloadGen: d.reloadGen}
			}, func(bk hookBodyKey) {
				if bk.picking {
					a.presetGrid(d.editing == "", func(id string) { a.choosePreset(d, id) })
				} else {
					a.hookForm(d)
				}
			})
		})
		ui.Row().Style(style.Gap(8), style.Wrap(true), style.Align(style.Center), style.NoShrink(true), style.Padding(2, 0, 0, 0)).Children(func() {
			// The reason a save failed sits beside the buttons, so it
			// grows nothing.
			ui.Text(func() string {
				_ = a.sig.revHookForm.Get()
				return d.err
			}).Tooltip(func() string {
				_ = a.sig.revHookForm.Get()
				return d.err
			}).Style(style.FontSize(12), style.TextColor(adaptiveInk.Bad), style.MaxLines(2), style.Ellipsis("…"), style.Grow(1), style.Shrink(1), style.MinWidth(0))
			button(buttonPlain, locales.ActionCancel(), nil).Disabled(slowFn).OnClick(func() {
				if d.busy {
					return
				}
				d.open = false
				a.hookAsk = nil
				a.sig.hookOpen.Set(false)
				a.Sync()
			})
			ui.Show(func() bool { return !isPicking() }, func() {
				type saveState struct {
					slow, offline, blockedConflict bool
					conflict                       string
				}
				ui.DynamicOn(func() saveState {
					_ = a.sig.revHooks.Get()
					_ = a.sig.revHookForm.Get()
					_ = a.sig.revConn.Get()
					offline := d.preset != execPresetID && (a.Store == nil || a.Store.Client() == nil)
					blockedConflict := d.editing != "" && d.preset != execPresetID && d.conflictKind != "" && !d.conflictAck
					return saveState{slow: a.waited(d.busy, d.since), offline: offline, blockedConflict: blockedConflict, conflict: d.conflictKind}
				}, func(state saveState) {
					idle := uikit.Pick(d.editing == "", locales.ActionAdd(), locales.ActionSave())
					if state.conflict == "deleted" {
						idle = locales.ActionRecreate()
					}
					adding := uikit.Pick(d.editing == "", locales.LibraryAddingEllipsis(), locales.FieldSaving())
					verb := idle
					if state.slow {
						verb = adding
					}
					uikit.ButtonRooms(buttonPrimary, verb, nil, state.slow || state.offline || state.blockedConflict, idle, adding).OnClick(func() {
						a.saveHook(d)
					})
				})
			})
		})
	})
}

func (a *App) hookSheetTitle(d *hookSheet) string {
	if d.editing != "" {
		return d.editing
	}
	if p, ok := a.findPreset(d.preset); ok {
		return hookPresetName(p)
	}
	return locales.HookAddHook()
}

func hookPresetName(p client.HookPreset) string {
	switch p.ID {
	case "custom":
		return locales.HookCustom()
	case execPresetID:
		return locales.HookCommand()
	}
	if p.Name != "" {
		return p.Name
	}
	return locales.HookCustom()
}

func hookFieldLabel(presetID string, f client.HookField) string {
	if presetID == execPresetID {
		return f.Label
	}
	switch f.Key {
	case "server":
		return locales.HookFieldServer()
	case "topic":
		return locales.HookFieldTopic()
	case "token":
		switch presetID {
		case "telegram":
			return locales.HookFieldBotToken()
		case "gotify":
			return locales.HookFieldAppToken()
		case "plex":
			return locales.HookFieldPlexToken()
		default:
			return locales.HookFieldAccessToken()
		}
	case "key":
		if presetID == "bark" {
			return locales.HookFieldDeviceKey()
		}
		return locales.HookFieldAPIKey()
	case "chat":
		return locales.HookFieldChatID()
	case "url":
		if presetID == "custom" {
			return locales.HookFieldAddress()
		}
		return locales.HookFieldWebhookURL()
	case "section":
		return locales.HookFieldSectionID()
	case "username":
		return locales.HookFieldAdminUsername()
	case "password":
		return locales.HookFieldPassword()
	case "method":
		return locales.HookFieldMethod()
	case "header":
		return locales.HookFieldHeader()
	case "secret":
		return locales.HookFieldSigningSecret()
	case "body":
		return locales.HookFieldBody()
	}
	return f.Label
}

func hookFieldPlaceholder(presetID string, f client.HookField) string {
	if presetID != execPresetID {
		switch {
		case presetID == "plex" && f.Key == "section":
			return locales.HookPlaceholderAllLibraries()
		case presetID == "custom" && f.Key == "secret":
			return locales.HookPlaceholderSigningSecret()
		case presetID == "custom" && f.Key == "body":
			return locales.HookPlaceholderBody()
		}
	}
	if f.Placeholder != "" {
		return f.Placeholder
	}
	return f.Default
}

func localizeHookError(p client.HookPreset, reason string) string {
	msg := strings.TrimSpace(reason)
	if msg == "" {
		return ""
	}
	for _, f := range p.Fields {
		lbl := hookFieldLabel(p.ID, f)
		if msg == f.Label+" is needed" {
			return locales.HookErrFieldNeeded(lbl)
		}
		if prefix := f.Label + " is one of "; strings.HasPrefix(msg, prefix) {
			return locales.HookErrFieldOneOf(lbl, strings.TrimPrefix(msg, prefix))
		}
		if msg == f.Label+" cannot hold {{ or }}" {
			return locales.HookErrFieldNoTemplate(lbl)
		}
	}
	switch msg {
	case "Bot token is the one BotFather gave, as 123456:ABC…":
		return locales.HookErrTelegramToken()
	case "Library section ID must be digits only":
		return locales.HookErrPlexSectionDigits()
	case "API key is the one Jellyfin's dashboard shows, letters and digits":
		return locales.HookErrJellyfinKey()
	case "Header is Name: value":
		return locales.HookErrHeaderFormat()
	case "Signing secret cannot be used with GET requests":
		return locales.HookErrSecretWithGET()
	}
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "must use http or https") || strings.Contains(lower, "url must include a host") || strings.Contains(lower, "invalid webhook url") || strings.Contains(lower, "invalid url") {
		return locales.HookErrInvalidURL()
	}
	return reason
}

func localizeHookTestError(reason string) string {
	msg := strings.TrimSpace(reason)
	if rest, ok := strings.CutPrefix(msg, "unexpected status "); ok && rest != "" {
		return locales.HookTestUnexpectedStatus(rest)
	}
	return reason
}

// hookForm is the sheet's fields: the name of a new hook, the service's
// values, when the hook runs and for which downloads.
func (a *App) hookForm(d *hookSheet) {
	d.ensureSignals()
	clearErr := func() {
		if d.err != "" {
			d.err = ""
		}
	}
	formLabel := func(s string) {
		ui.Text(s).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(adaptiveInk.Muted))
	}
	ui.Column().Style(style.Gap(14)).Children(func() {
		focusedFirst := false
		maybeAutoFocus := func(el ui.Element) {
			if d.focusFirst && !focusedFirst {
				d.focusFirst = false
				focusedFirst = true
				el.AutoFocus(ui.FocusOptions{PreventScroll: true})
			}
		}
		if d.editing == "" || d.preset == execPresetID {
			ui.Column().Style(style.Gap(6)).Children(func() {
				formLabel(locales.HookName())
				in := uikit.FieldLabeled("hook-name", locales.HookName(), d.nameSig, "", true)
				maybeAutoFocus(in.Element)
				in.OnChange(func() {
					d.name = d.nameSig.Peek()
					clearErr()
					a.Sync()
				})
			})
		}
		if d.editing != "" && !d.replace && d.preset != execPresetID {
			p := a.hookPreset(d.kind)
			e := a.hookEntry(d.editing)
			uikit.InsetRow("", style.Padding(8, 8, 8, 12), style.Background(adaptiveInk.Raise2), style.BorderWidth(1), style.BorderColor(adaptiveInk.Line)).Children(func() {
				ic, tile := hookLook(p.Kind, false)
				ui.Icon(ic).Style(style.FontSize(14), style.TextColor(tile))
				uikit.MetaText(hookPresetName(p)+" · "+strings.TrimPrefix(strings.TrimPrefix(e.Origin, "https://"), "http://"), 12).Style(style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.Shrink(1), style.MinWidth(0))
				button(buttonGhost, locales.ActionReplaceEllipsis(), nil).Disabled(func() bool {
					_ = a.sig.revHookForm.Get()
					return a.waited(d.busy, d.since)
				}).OnClick(func() {
					if d.busy {
						return
					}
					d.savedDebounce = d.debounce
					d.replace, d.preset = true, ""
					clearErr()
					a.Sync()
				})
			})
		} else if p, ok := a.findPreset(d.preset); ok {
			for _, pf := range p.Fields {
				f := pf
				fieldLabel := hookFieldLabel(p.ID, f)
				ui.Column().Style(style.Gap(6)).Children(func() {
					formLabel(fieldLabel)
					key := "hook-" + p.ID + "-" + f.Key
					placeholder := hookFieldPlaceholder(p.ID, f)
					switch {
					case len(f.Choices) > 0:
						chSig := d.choiceSigs[f.Key]
						ui.Row().Children(func() {
							track := uikit.SettingsSegments(key, chSig, f.Choices)
							track.OnChange(func() {
								*d.choice[f.Key] = chSig.Peek()
								clearErr()
								a.Sync()
							})
						})
					case f.Multiline:
						fSig := d.fieldSigs[f.Key]
						box := uikit.EditorBox("", style.Height(92))
						var in *ui.TextAreaElement
						box.Children(func() {
							in = ui.TextAreaBase(fSig).Placeholder(placeholder).OnChange(func() {
								*d.fields[f.Key] = fSig.Peek()
								clearErr()
								a.Sync()
							})
							in.Key(key).Label(fieldLabel).FocusRing(false).Style(style.Grow(1), style.Font(MonoFont), style.FontSize(12), uikit.StTextCursor)
						})
						uikit.BindInputFocusFrame(box, in.Element, radiusControl, editorFrameHitSlop, in.Focused)
					default:
						fSig := d.fieldSigs[f.Key]
						var in *ui.TextInputElement
						if f.Secret {
							_, in = uikit.FieldBoxSecretLabeled(key, fieldLabel, fSig, d.secretShown[f.Key], placeholder, true)
						} else {
							in = uikit.FieldLabeled(key, fieldLabel, fSig, placeholder, true)
						}
						maybeAutoFocus(in.Element)
						in.OnChange(func() {
							*d.fields[f.Key] = fSig.Peek()
							clearErr()
							a.Sync()
						})
					}
				})
			}
		}
		ui.Column().Style(style.Gap(8)).Children(func() {
			formLabel(locales.HookRunsWhen())
			ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(func() {
				for _, evItem := range hookEvents {
					ev := evItem
					choiceChip("ev-"+ev.id, ev.label(), func() bool {
						_ = a.sig.revHookForm.Get()
						return d.events[ev.id]
					}, func() {
						on := !d.events[ev.id]
						// A queued download cannot combine with terminal download
						// events; system events remain independent.
						if on && ev.id == "job_queued" {
							for _, je := range hookEvents {
								if je.id != "job_queued" {
									delete(d.events, je.id)
								}
							}
						} else if on && d.events["job_queued"] {
							delete(d.events, "job_queued")
						}
						if on {
							d.events[ev.id] = true
						} else {
							delete(d.events, ev.id)
						}
						clearErr()
						a.Sync()
					})
				}
			})
			ui.Text(locales.HookQueuedExclusiveHint()).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Faint), style.SingleLine(true), style.Ellipsis("…"))
		})
		ui.Column().Style(style.Gap(8)).Children(func() {
			formLabel(locales.HookSystemAlerts())
			ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(func() {
				for _, evItem := range hookSystemEvents {
					ev := evItem
					choiceChip("ev-"+ev.id, ev.label(), func() bool {
						_ = a.sig.revHookForm.Get()
						return d.events[ev.id]
					}, func() {
						if d.events[ev.id] {
							delete(d.events, ev.id)
						} else {
							d.events[ev.id] = true
						}
						clearErr()
						a.Sync()
					})
				}
			})
		})
		ui.Column().Style(style.Gap(8)).Children(func() {
			formLabel(locales.HookFor())
			ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(func() {
				choiceChip("type-all", locales.HookAll(), func() bool {
					_ = a.sig.revHookForm.Get()
					return len(d.types) == 0
				}, func() {
					d.types = map[string]bool{}
					clearErr()
					a.Sync()
				})
				for _, tItem := range hookTypes {
					t := tItem
					choiceChip("type-"+t.id, t.label(), func() bool {
						_ = a.sig.revHookForm.Get()
						return d.types[t.id]
					}, func() {
						if d.types[t.id] {
							delete(d.types, t.id)
						} else {
							d.types[t.id] = true
						}
						if len(d.types) == len(hookTypes) {
							d.types = map[string]bool{}
						}
						clearErr()
						a.Sync()
					})
				}
			})
		})
		ui.Row().Key("hook-skip-empty-row").Style(style.Reverse(true), style.Gap(12), style.Align(style.Center)).Children(func() {
			uikit.Toggle("hook-skip-empty", d.skipEmptySig, locales.HookSkipEmpty()).OnChange(func() {
				d.skipEmpty = d.skipEmptySig.Peek()
				clearErr()
				a.Sync()
			})
			ui.Text(locales.HookSkipEmpty()).Style(style.FontSize(13), style.FontWeight(500), style.Grow(1))
		})
		if a.hookSheetIsLibrary(d) {
			ui.Column().Style(style.Gap(6)).Children(func() {
				formLabel(locales.HookDebounceSeconds())
				in := uikit.FieldLabeled("hook-debounce", locales.HookDebounceSeconds(), d.debounceSig, locales.HookDebouncePlaceholder(), true)
				maybeAutoFocus(in.Element)
				in.OnChange(func() {
					d.debounce = d.debounceSig.Peek()
					clearErr()
					a.Sync()
				})
			})
		}
	})
}

func (a *App) hookSheetIsLibrary(d *hookSheet) bool {
	id := d.preset
	if id == "" && d.editing != "" && !d.replace {
		id = d.kind
	}
	p, ok := a.findPreset(id)
	return ok && p.Kind == "library"
}

func (a *App) hookEntry(name string) client.HookEntry {
	if h := a.Store.Server.Hooks; h != nil {
		if i := slices.IndexFunc(h.Entries, func(e client.HookEntry) bool { return e.Name == name }); i >= 0 {
			return h.Entries[i]
		}
	}
	return client.HookEntry{Name: name}
}

// choiceChip is one choice of several that can be on together.
func choiceChip(key, text string, on func() bool, onClick func()) {
	b := ui.ButtonBase().Key(key).Role(ui.RoleToggleButton).Label(text).Checked(on).Style(
		style.Height(28), style.Padding(0, 12, 0, 12), style.Radius(radiusFull),
		style.Align(style.Center), style.Cursor(style.CursorPointer),
		style.BorderWidth(1),
		style.Dynamic(func() style.Attr {
			if on() {
				// The border stays, in the fill's color: a chip's box is the same
				// chosen or not, so the chips beside it do not move.
				return style.Of(style.Background(adaptiveInk.Pill), style.BorderColor(adaptiveInk.Pill))
			}
			return style.Of(style.Background(adaptiveInk.Raise2), style.BorderColor(adaptiveInk.Line2), style.Hover(style.Background(adaptiveInk.Track)))
		}),
	)
	b.OnClick(onClick)
	b.Children(func() {
		// The bold label keeps the chip's width either way.
		ui.Box().Children(func() {
			ui.Text(text).Style(style.FontSize(12.5), style.FontWeight(600), style.SingleLine(true), style.Invisible(true))
			ui.Text(text).Style(
				style.FontSize(12.5),
				style.FontWeight(func() style.Weight {
					if on() {
						return 600
					}
					return 500
				}),
				style.TextColor(func() style.Color {
					if on() {
						return adaptiveInk.PillInk
					}
					return adaptiveInk.Fg
				}),
				style.SingleLine(true), style.TextAlign(style.Center),
				style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0),
			)
		})
	})
}

// recreateDeletedHook transitions an edit sheet whose target webhook was
// deleted externally into a fresh creation flow that preserves the user's
// chosen name, events, filters, and service preset while requiring the
// non-readable service target/credentials to be entered anew.
func (a *App) recreateDeletedHook(d *hookSheet) {
	if d == nil || d.busy {
		return
	}
	prevName := d.editing
	prevPreset := d.kind
	if prevPreset == "" {
		prevPreset = d.preset
	}
	d.editing = ""
	d.replace = false
	d.recreating = true
	d.conflictKind = ""
	d.conflictAck = false
	d.conflictLocked = false
	d.conflictHooksPtr = nil
	d.baseSnap = ""
	d.baseRev = ""
	d.seenRemoteSnap = ""
	d.err = ""
	d.name = prevName
	if d.nameSig != nil {
		d.nameSig.Set(prevName)
	} else {
		d.nameSig = ui.NewSignal(prevName)
	}
	d.fields, d.choice = map[string]*string{}, map[string]*int{}
	d.fieldSigs, d.secretShown, d.choiceSigs = map[string]*ui.Signal[string]{}, map[string]*ui.Signal[bool]{}, map[string]*ui.Signal[int]{}
	if p, ok := a.findPreset(prevPreset); ok {
		d.preset = p.ID
		for _, f := range p.Fields {
			d.fields[f.Key] = new(string)
			d.fieldSigs[f.Key] = ui.NewSignal("")
			d.secretShown[f.Key] = ui.NewSignal(false)
			i := max(0, slices.Index(f.Choices, f.Default))
			d.choice[f.Key] = &i
			d.choiceSigs[f.Key] = ui.NewSignal(i)
		}
	} else {
		d.preset = ""
	}
	a.Sync()
}

// saveHook sends the sheet: events and job types, and the service's
// request when the hook is new or pointed anew.
func (a *App) saveHook(d *hookSheet) {
	if d.busy {
		return
	}
	if d.editing != "" && d.preset != execPresetID {
		a.syncHookConflict(d)
		if d.conflictKind != "" && !d.conflictAck {
			if d.conflictKind == "deleted" {
				d.err = locales.EditorConflictDeleted()
			} else {
				d.err = locales.EditorConflictChanged()
			}
			a.Sync()
			return
		}
	}
	name := d.editing
	if name == "" || d.preset == execPresetID {
		if d.nameSig != nil {
			d.name = d.nameSig.Peek()
		}
		name = strings.TrimSpace(d.name)
		switch {
		case name == "":
			d.err = locales.HookErrNameNeeded()
			a.Sync()
			return
		case name != d.editing && a.freeHookName(name) != name:
			d.err = locales.HookErrDuplicateName(name)
			a.Sync()
			return
		}
	}
	var w client.HookWrite
	for _, ev := range allHookEvents {
		if d.events[ev.id] {
			w.Events = append(w.Events, ev.id)
		}
	}
	w.Events = append(w.Events, d.unknownEvents...)
	if len(w.Events) == 0 {
		d.err = locales.HookErrPickEvent()
		a.Sync()
		return
	}
	types := []string{}
	for _, t := range hookTypes {
		if d.types[t.id] {
			types = append(types, t.id)
		}
	}
	w.JobTypes = &types
	skipEmpty := d.skipEmpty
	w.SkipEmpty = &skipEmpty
	if d.preset == execPresetID {
		a.saveCommand(d, name, w)
		return
	}
	if a.hookSheetIsLibrary(d) {
		rawDeb := d.debounce
		if d.debounceSig != nil {
			rawDeb = d.debounceSig.Peek()
		}
		rawDeb = strings.TrimSpace(rawDeb)
		sec := 0
		if rawDeb != "" {
			parsed, err := strconv.Atoi(rawDeb)
			if err != nil || parsed < 0 || parsed > 120 {
				d.err = locales.HookErrDebounceRange()
				a.Sync()
				return
			}
			sec = parsed
		}
		w.DebounceSeconds = &sec
	}
	if d.editing == "" || d.replace {
		p, ok := a.findPreset(d.preset)
		if !ok {
			d.err = locales.HookErrPickService()
			a.Sync()
			return
		}
		// The backend builds the request from the values and says what is
		// missing.
		w.Preset, w.Values = p.ID, map[string]string{}
		for _, f := range p.Fields {
			if sig := d.fieldSigs[f.Key]; sig != nil {
				*d.fields[f.Key] = sig.Peek()
			}
			w.Values[f.Key] = *d.fields[f.Key]
			if len(f.Choices) > 0 {
				if sig := d.choiceSigs[f.Key]; sig != nil {
					*d.choice[f.Key] = sig.Peek()
				}
				w.Values[f.Key] = f.Choices[*d.choice[f.Key]]
			}
		}
	}
	if a.Store == nil || a.Store.Client() == nil {
		d.err = locales.StoreNotConnected()
		a.Sync()
		return
	}
	now := time.Now()
	if c := a.uiCtx(); c != nil {
		now = c.Now()
	}
	sheet := d
	d.saveSeq++
	seq := d.saveSeq
	connGen := a.Store.ConnGen()
	d.saveConnGen = connGen
	d.busy, d.since, d.err = true, now, ""
	a.Sync()

	enterCreateCollision := func(existing client.HookEntry) {
		sheet.saveConnGen = 0
		sheet.editing = existing.Name
		sheet.kind = existing.Preset
		sheet.baseSnap = "__created_collision__"
		sheet.baseRev = ""
		sheet.seenRemoteSnap = hookEntrySnapshot(existing)
		sheet.conflictKind = "changed"
		sheet.conflictAck = false
		sheet.conflictLocked = false
		sheet.conflictHooksPtr = nil
		sheet.replace = true
		sheet.recreating = false
		sheet.err = locales.EditorConflictChanged()
		a.Sync()
	}

	lockAuthoritativeConflict := func(kind, errMsg string) {
		sheet.saveConnGen = 0
		sheet.conflictKind = kind
		sheet.conflictAck = false
		sheet.conflictLocked = true
		sheet.conflictHooksPtr = a.Store.Server.Hooks
		sheet.err = errMsg
		a.Sync()
	}

	opts := client.PutHookOptions{}
	if !sheet.conflictAck {
		if sheet.editing == "" {
			opts.CreateOnly = true
		} else if sheet.baseRev != "" {
			opts.IfMatch = sheet.baseRev
		}
	}
	commitPut := func() {
		a.Store.PutHookWithOptions(name, w, opts, func(reason string, conflictKind string) {
			if a.hookAsk != sheet || sheet.saveSeq != seq || a.Store == nil || a.Store.ConnGen() != connGen {
				return
			}
			if reason == store.ErrSaveSuperseded {
				sheet.busy = false
				sheet.saveConnGen = 0
				a.Sync()
				return
			}
			if conflictKind != "" {
				// Atomic server-side If-None-Match: * or If-Match caught a
				// concurrent create/edit/delete between pre-save GET and PUT.
				// Refresh the authoritative hooks list and enter conflict mode
				// while preserving the user's draft inputs. If the follow-up
				// GET fails (e.g. transient 503), lock the authoritative PUT
				// conflict kind instead of letting stale cached state clear or
				// misclassify the conflict banner.
				a.Store.FetchHooksNow(func(_ *client.Hooks, fetchErr string) {
					if a.hookAsk != sheet || sheet.saveSeq != seq || a.Store == nil || a.Store.ConnGen() != connGen {
						return
					}
					sheet.busy = false
					if fetchErr != "" {
						switch conflictKind {
						case "deleted":
							sheet.seenRemoteSnap = ""
							lockAuthoritativeConflict("deleted", locales.EditorConflictDeleted())
						case "exists":
							sheet.editing = name
							sheet.baseSnap = "__created_collision__"
							sheet.baseRev = ""
							sheet.seenRemoteSnap = ""
							sheet.replace = true
							sheet.recreating = false
							lockAuthoritativeConflict("changed", locales.EditorConflictChanged())
						default: // "conflict"
							lockAuthoritativeConflict("changed", locales.EditorConflictChanged())
						}
						return
					}
					switch conflictKind {
					case "exists":
						if existing, exists := a.hookEntryByName(name); exists {
							enterCreateCollision(existing)
							return
						}
						sheet.editing = name
						sheet.baseSnap = "__created_collision__"
						sheet.baseRev = ""
						sheet.seenRemoteSnap = ""
						sheet.replace = true
						sheet.recreating = false
						lockAuthoritativeConflict("changed", locales.EditorConflictChanged())
						return
					case "deleted":
						sheet.conflictLocked = false
						a.syncHookConflict(sheet)
						if sheet.conflictKind == "deleted" {
							sheet.saveConnGen = 0
							sheet.err = locales.EditorConflictDeleted()
							a.Sync()
							return
						}
						sheet.seenRemoteSnap = ""
						lockAuthoritativeConflict("deleted", locales.EditorConflictDeleted())
						return
					default: // "conflict"
						if sheet.editing != "" {
							sheet.conflictLocked = false
							a.syncHookConflict(sheet)
							if sheet.conflictKind != "" {
								sheet.saveConnGen = 0
								if sheet.conflictKind == "deleted" {
									sheet.err = locales.EditorConflictDeleted()
								} else {
									sheet.err = locales.EditorConflictChanged()
								}
								a.Sync()
								return
							}
							if existing, exists := a.hookEntryByName(sheet.editing); exists {
								sheet.seenRemoteSnap = hookEntrySnapshot(existing)
							}
							lockAuthoritativeConflict("changed", locales.EditorConflictChanged())
							return
						}
					}
					sheet.saveConnGen = 0
					sheet.err = reason
					a.Sync()
				})
				return
			}
			sheet.busy = false
			sheet.saveConnGen = 0
			sheet.conflictLocked = false
			sheet.conflictHooksPtr = nil
			if reason != "" {
				preset, _ := a.findPreset(sheet.preset)
				sheet.err = localizeHookError(preset, reason)
				a.Sync()
				return
			}
			sheet.open = false
			a.Sync()
		})
	}

	// Pre-save authoritative check for every webhook save (edit, create, and
	// recreate) so delayed or blocked SSE events cannot let stale editors
	// silently overwrite an externally modified/recreated webhook or resurrect
	// a deleted one.
	a.Store.FetchHooksNow(func(_ *client.Hooks, fetchErr string) {
		if a.hookAsk != sheet || sheet.saveSeq != seq || a.Store == nil || a.Store.ConnGen() != connGen {
			return
		}
		if fetchErr != "" {
			sheet.busy = false
			sheet.saveConnGen = 0
			sheet.err = fetchErr
			a.Sync()
			return
		}
		sheet.busy = false
		if sheet.editing != "" && sheet.baseSnap != "" {
			sheet.conflictLocked = false
			a.syncHookConflict(sheet)
			if sheet.conflictKind != "" && !sheet.conflictAck {
				sheet.saveConnGen = 0
				if sheet.conflictKind == "deleted" {
					sheet.err = locales.EditorConflictDeleted()
				} else {
					sheet.err = locales.EditorConflictChanged()
				}
				a.Sync()
				return
			}
		} else if existing, exists := a.hookEntryByName(name); exists {
			// Another client created or recreated a webhook with the same name
			// before SSE arrived; surface a conflict instead of silently
			// overwriting its target and credentials via PUT upsert.
			enterCreateCollision(existing)
			return
		}
		sheet.busy = true
		commitPut()
	})
}
