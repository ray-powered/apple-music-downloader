package ruleshooks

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
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/hooks"
)

type hookEventOption struct {
	Id    string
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
	AllHookEvents = append(slices.Clone(hookEvents), hookSystemEvents...)
	HookTypes     = []struct {
		Id    string
		label func() string
	}{
		{"song", locales.HookTypeSongs}, {"album", locales.HookTypeAlbums}, {"playlist", locales.HookTypePlaylists}, {"artist", locales.HookTypeArtists}, {"station", locales.HookTypeStations}, {"music-video", locales.FieldGroupMusicVideos},
	}
)

// hookTestShown is how long a row says how its test went.
const hookTestShown = 10 * time.Second

// HookSheet is the sheet that adds a webhook, or edits one.
type HookSheet struct {
	command hooks.Entry
	Open    bool
	// editing is the hook edited, "" when adding; kind is the service it
	// looks made for.
	Editing, Kind string
	// preset is the service whose fields show, "" for the list of them;
	// replace, when editing, points the hook at a service anew.
	Preset           string
	Replace          bool
	focusFirst       bool
	Name             string
	fields           map[string]*string
	choice           map[string]*int
	Events           map[string]bool
	unknownEvents    []string
	Types            map[string]bool
	SkipEmpty        bool
	Debounce         string
	savedDebounce    string
	Busy             bool
	SaveSeq          uint64
	SaveConnGen      uint64
	Since            time.Time
	Err              string
	BaseSnap         string
	BaseRev          string
	SeenRemoteSnap   string
	ConflictKind     string // "", "changed", or "deleted"
	conflictAck      bool
	ConflictLocked   bool
	conflictHooksPtr *client.Hooks
	recreating       bool
	reloadGen        uint64

	NameSig      *ui.Signal[string]
	skipEmptySig *ui.Signal[bool]
	DebounceSig  *ui.Signal[string]
	FieldSigs    map[string]*ui.Signal[string]
	secretShown  map[string]*ui.Signal[bool]
	ChoiceSigs   map[string]*ui.Signal[int]
}

func (d *HookSheet) ensureSignals() {
	if d.NameSig == nil {
		d.NameSig = ui.NewSignal(d.Name)
	}
	if d.skipEmptySig == nil {
		d.skipEmptySig = ui.NewSignal(d.SkipEmpty)
	}
	if d.DebounceSig == nil {
		d.DebounceSig = ui.NewSignal(d.Debounce)
	}
	if d.FieldSigs == nil {
		d.FieldSigs = map[string]*ui.Signal[string]{}
	}
	if d.secretShown == nil {
		d.secretShown = map[string]*ui.Signal[bool]{}
	}
	if d.ChoiceSigs == nil {
		d.ChoiceSigs = map[string]*ui.Signal[int]{}
	}
	for k, p := range d.fields {
		if d.FieldSigs[k] == nil {
			v := ""
			if p != nil {
				v = *p
			}
			d.FieldSigs[k] = ui.NewSignal(v)
		}
		if d.secretShown[k] == nil {
			d.secretShown[k] = ui.NewSignal(false)
		}
	}
	for k, p := range d.choice {
		if d.ChoiceSigs[k] == nil {
			v := 0
			if p != nil {
				v = *p
			}
			d.ChoiceSigs[k] = ui.NewSignal(v)
		}
	}
}

// hookLook is the icon and tile color of a hook: what kind of service it
// calls, or a command.
func hookLook(kind string, command bool) (*ui.SVG, style.Color) {
	switch {
	case command:
		return uitheme.IcTerminal, uitheme.AdaptiveInk.TileSettings
	case kind == "notify":
		return uitheme.IcBell, uitheme.AdaptiveInk.TileDisk
	case kind == "library":
		return uitheme.IcSync, uitheme.AdaptiveInk.TileSystem
	}
	return uitheme.IcLink, uitheme.AdaptiveInk.TileQueue
}

// HookList is the Hooks section: the master switch, then each hook of
// hooks.yaml. A webhook is switched, tested, edited and deleted here; a
// command is editable only in a native, owned backend.
func (a View) HookList() {
	ui.Show(func() bool {
		_ = a.RevHooks().Get()
		_ = a.RevServer().Get()
		return a.Store().Server.Hooks == nil && a.Store().Server.HooksErr != ""
	}, func() {
		uikit.SettingsNoticeRow("hook-load-err", func() {
			reason := func() string {
				_ = a.RevHooks().Get()
				_ = a.RevServer().Get()
				return a.Store().Server.HooksErr
			}
			ui.Text(reason).Tooltip(reason).Style(
				style.FontSize(12.5), style.TextColor(uitheme.AdaptiveInk.Bad),
				style.Grow(1), style.Shrink(1), style.MinWidth(0),
				style.SingleLine(true), style.Ellipsis("…"),
			)
			uikit.Button(uikit.ButtonPlain, locales.ActionRetry(), uitheme.IcSync).OnClick(func() {
				a.Store().RefreshHooks()
				a.Sync()
			})
		}, a.RevealMotion())
	})
	ui.Show(func() bool {
		_ = a.RevHooks().Get()
		_ = a.RevServer().Get()
		return a.Store().Server.Hooks != nil
	}, func() {
		initOn := false
		if h := a.Store().Server.Hooks; h != nil {
			initOn = h.Enabled
		}
		onSig := ui.NewSignal(initOn)
		ui.Watch(func() bool {
			_ = a.RevHooks().Get()
			_ = a.RevServer().Get()
			if h := a.Store().Server.Hooks; h != nil {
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
				a.Editors().HookToggleBtn = togBtn
				ui.OnCleanup(func() {
					if a.Editors().HookToggleBtn == togBtn {
						a.Editors().HookToggleBtn = ui.Element{}
					}
				})
				togBtn.OnChange(func() {
					a.Store().SetHooksEnabled(onSig.Peek())
					a.Sync()
				})
				ui.Show(func() bool {
					_ = a.RevHooks().Get()
					_ = a.RevServer().Get()
					h := a.Store().Server.Hooks
					return h != nil && len(h.Entries) > 0 && (len(a.Store().Server.HookPresets) > 0 || a.LocalCommands() != nil)
				}, func() {
					addBtn := uikit.Button(uikit.ButtonPlain, locales.HookAddHook(), uitheme.IcPlus)
					a.Editors().HookAddBtn = addBtn
					ui.OnCleanup(func() {
						if a.Editors().HookAddBtn == addBtn {
							a.Editors().HookAddBtn = ui.Element{}
						}
					})
					addBtn.OnClick(func() {
						a.OpenHookEditor(nil, "")
					})
				})
				ui.Text(locales.HookRunHooks()).Style(style.FontSize(13), style.FontWeight(600), style.Grow(1))
			})
			ui.Show(func() bool {
				_ = a.RevHooks().Get()
				_ = a.RevServer().Get()
				h := a.Store().Server.Hooks
				return h == nil || len(h.Entries) == 0
			}, func() {
				ui.Show(func() bool {
					_ = a.RevHooks().Get()
					_ = a.RevServer().Get()
					return (len(a.Store().Server.HookPresets) > 0 || a.LocalCommands() != nil)
				}, func() {
					ui.Column().Key("presets").Style(style.Padding(14, 0, 14, 0)).Children(func() {
						a.presetGrid(true, func(id string) { a.OpenHookEditor(nil, id) })
					})
				})
			}, func() {
				// Keep the master-disabled warning retained and toggle via Hidden
				// bound to onSig (already synced with Hooks.Enabled) so flipping
				// Run hooks causes zero element rebuilds and zero extra revServer bindings.
				uikit.InlineBanner("hooks-master-disabled", uikit.BannerWarn, style.Gap(10), style.Align(style.Center), style.Margin(0, 0, 8, 0)).
					Hidden(onSig.Get).IgnoreInput(onSig.Get).AccessHidden(onSig.Get).Children(func() {
					ui.Icon(uitheme.IcWarn).Style(style.FontSize(14), style.TextColor(uitheme.AdaptiveInk.Warn), style.NoShrink(true))
					ui.Text(locales.HookMasterDisabledNotice()).TooltipTruncated().Style(style.FontSize(12.5), style.TextColor(uitheme.AdaptiveInk.Fg), style.Grow(1), style.Shrink(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
					uikit.Button(uikit.ButtonPlain, locales.ActionEnableNow(), nil).Key("hooks-enable-now").Style(style.NoShrink(true)).OnClick(func() {
						a.Store().SetHooksEnabled(true)
						a.Sync()
					})
				})
				// Reconcile flat hook snapshots into a bounded ui.Store so
				// toggling one hook wakes only that row's Select bindings and
				// animates its switch smoothly instead of remounting rows.
				ui.ForStore(a.HooksListStore(), func(h HookSnap) string {
					return h.Key
				}, func(item *ui.Store[HookSnap]) {
					a.hookRow(item)
				})
			})
		})
	})
}

func (a View) hookRow(item *ui.Store[HookSnap]) {
	initE := item.Peek()
	entryName := initE.Name
	command := initE.Type != "webhook"
	activeMemo := item.Select(func(h *HookSnap) bool {
		return h.Enabled && h.HooksEnabled
	})
	type hookSubKey struct {
		sub string
		col style.Color
		tip string
	}
	subSnapMemo := item.Select(func(h *HookSnap) HookSnap { return *h })
	type hookChipsKey struct {
		events string
		types  string
		runs   string
	}
	chipsMemo := item.Select(func(h *HookSnap) hookChipsKey {
		var events []string
		for idx, ev := range AllHookEvents {
			if h.EventsMask&(1<<idx) != 0 {
				events = append(events, ev.label())
			}
		}
		var types []string
		allTypes := uint8((1 << len(HookTypes)) - 1)
		if h.JobTypesMask != 0 && h.JobTypesMask != allTypes {
			for idx, tp := range HookTypes {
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
		ui.Box().Style(style.Width(30), style.Height(30), style.NoShrink(true), style.Radius(uitheme.RadiusInner), style.Background(tile.Alpha(0.16)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Icon(ic).Style(style.FontSize(15), style.TextColor(tile))
		})
	}
	renderTitle := func() {
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Text(entryName).Style(
				style.FontSize(13), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"),
				style.TextColor(func() style.Color {
					if !activeMemo.Get() {
						return uitheme.AdaptiveInk.Faint
					}
					return uitheme.AdaptiveInk.Fg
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
			_ = a.RevConn().Get()
			_ = a.RevServer().Get()
			return initE.Type == "exec" && a.LocalCommands() != nil
		}, func(editable bool) {
			if !editable {
				ui.Row().Style(style.Gap(5), style.Align(style.Center)).Label(locales.HookEditedInYAML()).Children(func() {
					ui.Icon(uitheme.IcLock).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Faint))
					uikit.Mono("hooks.yaml", 11).Style(style.TextColor(uitheme.AdaptiveInk.Faint))
				})
				return
			}
			a.hookRowControls(entryName, item, true)
		})
	}
	ui.DynamicOn(a.IsPhone, func(phone bool) {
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
							uikit.Mono(ck.runs, 11).Style(style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true))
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
					uikit.Mono(ck.runs, 11.5).Style(style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true))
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

func (a View) hookRowControls(name string, item *ui.Store[HookSnap], command bool) {
	if !command {
		uikit.Button(uikit.ButtonGhost, locales.ActionTest(), nil).Label(locales.HookTestLabel(name)).OnClick(func() {
			a.Store().TestHook(name)
			a.Sync()
		})
	}
	enabledMemo := item.Select(func(h *HookSnap) bool { return h.Enabled })
	onSig := ui.NewSignal(item.Peek().Enabled)
	ui.Watch(enabledMemo.Get, func(v, _ bool) {
		onSig.Set(v)
	})
	uikit.Toggle("on-"+name, onSig, locales.HookToggleOn(name)).OnChange(func() {
		if command {
			a.ToggleCommand(name, onSig.Peek())
			return
		}
		a.Store().SwitchHook(name, onSig.Peek())
		a.Sync()
	})
	moreBtn := uikit.MoreIconButton("more-"+name, func(m *ui.Menu) {
		m.Item(locales.HookEditEllipsis()).OnClick(func() {
			entry := a.hookEntry(name)
			a.OpenHookEditor(&entry, "")
		})
		m.Separator()
		m.Item(locales.HookDeleteEllipsis()).OnClick(func() {
			neighbors := a.adjacentHookNames(name)
			a.OpenConfirm(&uikit.PendingChange{Open: true, Danger: true, Verb: locales.ActionDelete(),
				Title: locales.HookDeleteTitle(name),
				Body:  locales.HookDeleteBody(),
				Apply: func() {
					if command {
						if act := a.LocalCommands(); act != nil {
							act.EditLocalExecHook(name, nil, a.commandChanged)
						}
						return
					}
					a.Store().DeleteHook(name)
				},
				AfterConfirm: func(keyed bool) {
					a.Editors().PendingHookDeleteName = name
					a.Editors().PendingHookFocus = neighbors
					a.Editors().PendingHookFocusKeyed = keyed
					if _, exists := a.HookEntryByName(name); !exists {
						a.restoreHookDeleteFocus()
					}
				},
			})
		})
	}).Label(locales.AccountMoreActionsFor(name))
	if a.Editors().HookMoreBtns == nil {
		a.Editors().HookMoreBtns = map[string]ui.Element{}
	}
	a.Editors().HookMoreBtns[name] = moreBtn
	ui.OnCleanup(func() {
		if cur, ok := a.Editors().HookMoreBtns[name]; ok && cur == moreBtn {
			delete(a.Editors().HookMoreBtns, name)
		}
		if a.Editors().PendingHookDeleteName == name {
			if c := a.UiCtx(); c != nil {
				c.Post(a.restoreHookDeleteFocus)
			} else {
				a.restoreHookDeleteFocus()
			}
		}
	})
}

func (a View) adjacentHookNames(name string) []string {
	h := a.Store().Server.Hooks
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

func (a View) restoreHookDeleteFocus() {
	if a.Editors().PendingHookDeleteName == "" {
		return
	}
	targets := a.Editors().PendingHookFocus
	keyed := a.Editors().PendingHookFocusKeyed
	a.Editors().PendingHookDeleteName = ""
	a.Editors().PendingHookFocus = nil
	a.Editors().PendingHookFocusKeyed = false
	opts := ui.FocusOptions{PreventScroll: true, FocusVisible: keyed, NoRing: !keyed}
	for _, n := range targets {
		if el, ok := a.Editors().HookMoreBtns[n]; ok && el.Valid() {
			el.Focus(opts)
			return
		}
	}
	if a.Editors().HookAddBtn.Valid() {
		a.Editors().HookAddBtn.Focus(opts)
		return
	}
	if a.Editors().HookToggleBtn.Valid() {
		a.Editors().HookToggleBtn.Focus(opts)
	}
}

// hookSubtitleSnap is the line under a hook's name: how its last test went for
// a while after it, else what it calls.
func (a View) hookSubtitleSnap(h HookSnap, command bool) (string, style.Color, string) {
	c := a.UiCtx()
	if h.TestHas {
		at := time.Unix(0, h.TestAtNano)
		switch {
		case h.TestRunning && a.Waited(true, at):
			return locales.HookSendingTest(), uitheme.AdaptiveInk.Muted, ""
		case !h.TestRunning && c.Now().Sub(at) < hookTestShown:
			_ = uikit.WaitedTick.Get()
			cancel := c.After(hookTestShown-c.Now().Sub(at), func() {
				uikit.WaitedTick.Set(uikit.WaitedTick.Peek() + 1)
			})
			ui.OnCleanup(cancel)
			if h.TestSucceeded {
				return locales.HookTestSent(), uitheme.AdaptiveInk.OK, ""
			}
			msg := locales.HookTestFailed(LocalizeHookTestError(h.TestErr))
			return msg, uitheme.AdaptiveInk.Bad, msg
		}
	}
	if command {
		return locales.HookCommand(), uitheme.AdaptiveInk.Muted, ""
	}
	host := strings.TrimPrefix(strings.TrimPrefix(h.Origin, "https://"), "http://")
	pKind, pName := "custom", locales.HookCustom()
	if h.PresetFound {
		pKind, pName = h.PresetKind, HookPresetName(client.HookPreset{ID: h.Preset, Name: h.PresetName, Kind: h.PresetKind})
	}
	if strings.EqualFold(h.Name, pName) || pKind == "custom" {
		return host, uitheme.AdaptiveInk.Muted, ""
	}
	return pName + " · " + host, uitheme.AdaptiveInk.Muted, ""
}

// FindPreset is the backend's preset with id.
func (a View) FindPreset(id string) (client.HookPreset, bool) {
	if id == execPresetID && a.LocalCommands() != nil {
		return commandPreset(), true
	}
	ps := a.Store().Server.HookPresets
	if i := slices.IndexFunc(ps, func(p client.HookPreset) bool { return p.ID == id }); i >= 0 {
		return ps[i], true
	}
	return client.HookPreset{}, false
}

// hookPreset is the preset a webhook was built from, or Custom for one
// written by hand.
func (a View) hookPreset(id string) client.HookPreset {
	if p, ok := a.FindPreset(id); ok {
		return p
	}
	return client.HookPreset{ID: "custom", Name: locales.HookCustom(), Kind: "custom"}
}

// presetGrid is the services a new hook can call, by kind.
func (a View) presetGrid(adding bool, pick func(id string)) {
	ui.DynamicOn(func() string {
		_ = a.RevConn().Get()
		_ = a.RevHooks().Get()
		_ = a.RevServer().Get()
		var sb strings.Builder
		if adding && a.LocalCommands() != nil {
			sb.WriteString("local-exec;")
		}
		for _, p := range a.Store().Server.HookPresets {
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
						if a.IsPhone() || a.SettingsWidth() < 500 {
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
							name := HookPresetName(p)
							b := ui.ButtonBase().Key("preset-"+p.ID).Label(name).Style(
								style.Height(36), style.Padding(0, 12, 0, 12), style.Gap(8),
								style.Radius(uitheme.RadiusControl), style.Align(style.Center),
								style.Background(uitheme.AdaptiveInk.Raise2), style.BorderWidth(1), style.BorderColor(uitheme.AdaptiveInk.Line2),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(uitheme.AdaptiveInk.Track)),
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
func (a View) OpenHookSheet(preset string) {
	a.OpenHookEditor(nil, preset)
}

// CloseHookSheet dismisses the hook sheet if open.
func (a View) CloseHookSheet() {
	if a.Editors().HookAsk != nil {
		a.Editors().HookAsk.Open = false
		a.Editors().HookAsk = nil
	}
	a.HookOpen().Set(false)
	a.Sync()
}

// OpenHookEditor opens the sheet editing e, or adding a hook of preset
// ("" to pick one) when e is nil.
func (a View) OpenHookEditor(e *client.HookEntry, preset string) {
	d := &HookSheet{
		Open:       true,
		fields:     map[string]*string{},
		choice:     map[string]*int{},
		Events:     map[string]bool{},
		Types:      map[string]bool{},
		FieldSigs:  map[string]*ui.Signal[string]{},
		ChoiceSigs: map[string]*ui.Signal[int]{},
	}
	if e != nil {
		d.Editing, d.Kind = e.Name, e.Preset
		if e.Type == "exec" && !a.loadCommand(d, e.Name) {
			return
		}
		if e.Type != "exec" {
			d.BaseSnap = HookEntrySnapshot(*e)
			d.BaseRev = e.Revision
		}
		d.loadEntry(*e)
	} else if preset != "" {
		a.ChoosePreset(d, preset)
	}
	d.ensureSignals()
	a.Editors().HookAsk = d
	a.Sync()
}

func (d *HookSheet) loadEntry(e client.HookEntry) {
	d.Kind = e.Preset
	d.SkipEmpty = e.SkipEmpty
	if e.DebounceSeconds > 0 {
		d.Debounce = strconv.Itoa(e.DebounceSeconds)
	} else {
		d.Debounce = ""
	}
	d.Events = map[string]bool{}
	d.unknownEvents = nil
	for _, ev := range e.Events {
		if slices.ContainsFunc(AllHookEvents, func(o hookEventOption) bool { return o.Id == ev }) {
			d.Events[ev] = true
		} else {
			d.unknownEvents = append(d.unknownEvents, ev)
		}
	}
	d.Types = map[string]bool{}
	for _, t := range e.JobTypes {
		d.Types[t] = true
	}
	if d.skipEmptySig != nil {
		d.skipEmptySig.Set(d.SkipEmpty)
	}
	if d.DebounceSig != nil {
		d.DebounceSig.Set(d.Debounce)
	}
}

func HookEntrySnapshot(e client.HookEntry) string {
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

func (a View) HookEntryByName(name string) (client.HookEntry, bool) {
	if a.Store() == nil || a.Store().Server.Hooks == nil {
		return client.HookEntry{}, false
	}
	for _, e := range a.Store().Server.Hooks.Entries {
		if e.Name == name {
			return e, true
		}
	}
	return client.HookEntry{}, false
}

func (a View) syncHookConflict(d *HookSheet) bool {
	if d == nil || d.Editing == "" || d.Preset == execPresetID || d.Busy || d.BaseSnap == "" || a.Store() == nil || a.Store().Server.Hooks == nil {
		return false
	}
	if d.ConflictLocked {
		if a.Store().Server.Hooks == d.conflictHooksPtr {
			return false
		}
		d.ConflictLocked = false
		d.conflictHooksPtr = nil
	}
	prevKind, prevSeen, prevAck := d.ConflictKind, d.SeenRemoteSnap, d.conflictAck
	cur, ok := a.HookEntryByName(d.Editing)
	if !ok {
		d.ConflictKind = "deleted"
		if prevKind != "deleted" {
			d.conflictAck = false
		}
		d.SeenRemoteSnap = ""
	} else if curSnap := HookEntrySnapshot(cur); curSnap != d.BaseSnap {
		d.ConflictKind = "changed"
		if curSnap != d.SeenRemoteSnap {
			d.SeenRemoteSnap = curSnap
			d.conflictAck = false
		}
	} else {
		d.ConflictKind = ""
		d.SeenRemoteSnap = ""
		d.conflictAck = false
	}
	return d.ConflictKind != prevKind || d.SeenRemoteSnap != prevSeen || d.conflictAck != prevAck
}

// ChoosePreset shows preset's fields in d; a new hook takes its name and
// events.
func (a View) ChoosePreset(d *HookSheet, id string) {
	p, _ := a.FindPreset(id)
	d.Preset, d.focusFirst, d.Err = id, true, ""
	d.fields, d.choice = map[string]*string{}, map[string]*int{}
	d.FieldSigs, d.secretShown, d.ChoiceSigs = map[string]*ui.Signal[string]{}, map[string]*ui.Signal[bool]{}, map[string]*ui.Signal[int]{}
	for _, f := range p.Fields {
		d.fields[f.Key] = new(string)
		d.FieldSigs[f.Key] = ui.NewSignal("")
		d.secretShown[f.Key] = ui.NewSignal(false)
		i := max(0, slices.Index(f.Choices, f.Default))
		d.choice[f.Key] = &i
		d.ChoiceSigs[f.Key] = ui.NewSignal(i)
	}
	if d.Editing != "" || d.recreating {
		if p.Kind != "library" {
			d.Debounce = ""
			if d.DebounceSig != nil {
				d.DebounceSig.Set("")
			}
		} else if d.Debounce == "" {
			if d.savedDebounce != "" {
				d.Debounce = d.savedDebounce
			} else if p.DebounceSeconds > 0 {
				d.Debounce = strconv.Itoa(p.DebounceSeconds)
			}
			if d.DebounceSig != nil {
				d.DebounceSig.Set(d.Debounce)
			}
		}
		a.Sync()
		return
	}
	d.Name = a.freeHookName(id)
	if d.NameSig != nil {
		d.NameSig.Set(d.Name)
	} else {
		d.NameSig = ui.NewSignal(d.Name)
	}
	d.SkipEmpty = p.SkipEmpty
	if d.skipEmptySig != nil {
		d.skipEmptySig.Set(d.SkipEmpty)
	} else {
		d.skipEmptySig = ui.NewSignal(d.SkipEmpty)
	}
	if p.DebounceSeconds > 0 {
		d.Debounce = strconv.Itoa(p.DebounceSeconds)
	} else {
		d.Debounce = ""
	}
	if d.DebounceSig != nil {
		d.DebounceSig.Set(d.Debounce)
	} else {
		d.DebounceSig = ui.NewSignal(d.Debounce)
	}
	d.Events = map[string]bool{}
	for _, ev := range p.Events {
		d.Events[ev] = true
	}
	a.Sync()
}

// freeHookName is base, or base-2, base-3… when a hook has it.
func (a View) freeHookName(base string) string {
	taken := func(n string) bool {
		h := a.Store().Server.Hooks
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

// HookDialog is the sheet, while one is open.
func (a View) HookDialog() {
	a.EnsureSignals()
	ui.Watch(a.HookOpen().Get, func(open, prev bool) {
		if prev && !open && a.Editors().HookAsk != nil {
			a.SyncSheetConnGen()
			if a.Editors().HookAsk.Busy {
				a.HookOpen().Set(true)
				return
			}
			a.Editors().HookAsk.Open = false
		}
	})
	a.DialogBase(a.HookOpen(), func(back, panel ui.Element) {
		c := ui.Current()
		d := a.Editors().HookAsk
		if d == nil {
			return
		}
		ui.OnCleanup(func() {
			c.Post(func() {
				if a.Editors().HookAsk == d && !d.Open {
					a.Editors().HookAsk = nil
				}
			})
		})
		d.ensureSignals()
		sheetTitle := func() string {
			_ = a.RevHooks().Get()
			_ = a.RevHookForm().Get()
			return a.hookSheetTitle(d)
		}
		panel.Key("hook-sheet").Label(sheetTitle).Style(
			style.Dynamic(func() style.Attr {
				if a.IsPhone() {
					return style.Of(style.Width(style.Fill), style.Padding(16), style.Gap(14))
				}
				return style.Of(style.Width(480), style.Padding(uitheme.PadCard+4), style.Gap(18))
			}),
		)
		isPicking := func() bool {
			_ = a.RevHooks().Get()
			_ = a.RevHookForm().Get()
			return d.Preset == "" && (d.Editing == "" || d.Replace)
		}
		slowFn := func() bool {
			_ = a.RevHookForm().Get()
			return a.Waited(d.Busy, d.Since)
		}
		ui.Row().Style(style.Height(28), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Show(func() bool {
				picking := isPicking()
				return d.Preset != "" && (d.Editing == "" || d.Replace) || picking && d.Replace
			}, func() {
				b := ui.ButtonBase().Key("hook-back").Label(locales.ActionBack()).Disabled(slowFn).Style(
					style.Width(28), style.Height(28), style.Radius(uitheme.RadiusControl),
					style.Align(style.Center), style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(uitheme.AdaptiveInk.Track)),
					style.Disabled(style.Opacity(0.45)),
				)
				b.OnClick(func() {
					if d.Busy {
						return
					}
					if d.Preset == "" && (d.Editing == "" || d.Replace) {
						d.Replace = false
						d.Debounce = d.savedDebounce
						if d.DebounceSig != nil {
							d.DebounceSig.Set(d.Debounce)
						}
					}
					d.Preset, d.Err = "", ""
					a.Sync()
				})
				b.Children(func() {
					ui.Icon(uitheme.IcBack).Style(style.FontSize(14), style.TextColor(uitheme.AdaptiveInk.Muted))
				})
			})
			ui.Text(sheetTitle).Style(style.FontSize(15), style.FontWeight(650), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1))
		})
		ui.Watch(func() uint64 {
			return a.RevHooks().Get()
		}, func(_, _ uint64) {
			if a.syncHookConflict(d) {
				a.Sync()
			}
		})
		ui.Show(func() bool {
			_ = a.RevHooks().Get()
			_ = a.RevHookForm().Get()
			return !isPicking() && d.Editing != "" && d.Preset != execPresetID && d.ConflictKind != ""
		}, func() {
			ui.DynamicOn(func() string {
				_ = a.RevHooks().Get()
				_ = a.RevHookForm().Get()
				return d.ConflictKind
			}, func(kind string) {
				if kind == "" {
					return
				}
				msg := locales.EditorConflictChanged()
				if kind == "deleted" {
					msg = locales.EditorConflictDeleted()
				}
				uikit.InlineBannerColumn("hook-conflict-banner", uikit.BannerWarn, style.Gap(8)).Children(func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Icon(uitheme.IcWarn).Style(style.FontSize(14), style.TextColor(uitheme.AdaptiveInk.Warn), style.NoShrink(true))
						ui.Text(msg).Style(style.FontSize(12.5), style.TextColor(uitheme.AdaptiveInk.Fg), style.Grow(1), style.Shrink(1), style.MinWidth(0))
					})
					ui.Row().Style(style.Gap(8), style.Justify(style.End), style.Align(style.Center)).Children(func() {
						if kind == "changed" {
							uikit.Button(uikit.ButtonPlain, locales.ActionReload(), nil).Key("hook-conflict-reload").Disabled(slowFn).OnClick(func() {
								applyReload := func(cur client.HookEntry) {
									d.BaseSnap = HookEntrySnapshot(cur)
									d.BaseRev = cur.Revision
									d.SeenRemoteSnap = ""
									d.ConflictKind = ""
									d.conflictAck = false
									d.ConflictLocked = false
									d.conflictHooksPtr = nil
									d.Replace = false
									d.recreating = false
									d.reloadGen++
									d.Err = ""
									d.Kind = cur.Preset
									d.Preset = cur.Preset
									if d.Preset == "" {
										d.Preset = "custom"
									}
									d.fields, d.choice = map[string]*string{}, map[string]*int{}
									d.FieldSigs, d.secretShown, d.ChoiceSigs = map[string]*ui.Signal[string]{}, map[string]*ui.Signal[bool]{}, map[string]*ui.Signal[int]{}
									d.loadEntry(cur)
									d.ensureSignals()
									a.Sync()
								}
								if d.ConflictLocked {
									if a.Store() == nil || a.Store().Client() == nil {
										d.Err = locales.StoreNotConnected()
										a.Sync()
										return
									}
									now := time.Now()
									if c := a.UiCtx(); c != nil {
										now = c.Now()
									}
									d.SaveSeq++
									seq := d.SaveSeq
									connGen := a.Store().ConnGen()
									d.SaveConnGen = connGen
									d.Busy, d.Since, d.Err = true, now, ""
									a.Sync()
									a.Store().FetchHooksNow(func(_ *client.Hooks, fetchErr string) {
										if a.Editors().HookAsk != d || d.SaveSeq != seq || a.Store() == nil || a.Store().ConnGen() != connGen {
											return
										}
										d.Busy = false
										d.SaveConnGen = 0
										if fetchErr != "" {
											d.Err = fetchErr
											a.Sync()
											return
										}
										if cur, ok := a.HookEntryByName(d.Editing); ok {
											applyReload(cur)
											return
										}
										d.ConflictKind = "deleted"
										d.conflictAck = false
										d.ConflictLocked = false
										d.conflictHooksPtr = nil
										d.SeenRemoteSnap = ""
										d.Err = locales.EditorConflictDeleted()
										a.Sync()
									})
									return
								}
								if cur, ok := a.HookEntryByName(d.Editing); ok {
									applyReload(cur)
								}
							})
							uikit.Button(uikit.ButtonPlain, locales.ActionOverwrite(), nil).Key("hook-conflict-overwrite").Disabled(slowFn).OnClick(func() {
								d.conflictAck = true
								a.SaveHook(d)
							})
						} else {
							uikit.Button(uikit.ButtonPlain, locales.ActionRecreate(), nil).Key("hook-conflict-recreate").Disabled(slowFn).OnClick(func() {
								a.RecreateDeletedHook(d)
							})
						}
					})
				})
			})
		})
		sheetScrollSt := ui.NewScrollState()
		sheetScroll := uikit.DialogScroll("hook-sheet-scroll", style.Shrink(1), style.MinHeight(0)).TrackScroll(sheetScrollSt)
		a.BindScrollbar(sheetScroll)
		a.WatchScroll("hook-sheet-scroll", sheetScrollSt)
		a.FadeEdges(sheetScroll, sheetScrollSt)
		sheetScroll.Children(func() {
			ui.DynamicOn(func() hookBodyKey {
				picking := isPicking()
				return hookBodyKey{picking: picking, editing: d.Editing, preset: d.Preset, replace: d.Replace, reloadGen: d.reloadGen}
			}, func(bk hookBodyKey) {
				if bk.picking {
					a.presetGrid(d.Editing == "", func(id string) { a.ChoosePreset(d, id) })
				} else {
					a.hookForm(d)
				}
			})
		})
		ui.Row().Style(style.Gap(8), style.Wrap(true), style.Align(style.Center), style.NoShrink(true), style.Padding(2, 0, 0, 0)).Children(func() {
			// The reason a save failed sits beside the buttons, so it
			// grows nothing.
			ui.Text(func() string {
				_ = a.RevHookForm().Get()
				return d.Err
			}).Tooltip(func() string {
				_ = a.RevHookForm().Get()
				return d.Err
			}).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Bad), style.MaxLines(2), style.Ellipsis("…"), style.Grow(1), style.Shrink(1), style.MinWidth(0))
			uikit.Button(uikit.ButtonPlain, locales.ActionCancel(), nil).Disabled(slowFn).OnClick(func() {
				if d.Busy {
					return
				}
				d.Open = false
				a.Editors().HookAsk = nil
				a.HookOpen().Set(false)
				a.Sync()
			})
			ui.Show(func() bool { return !isPicking() }, func() {
				type saveState struct {
					slow, offline, blockedConflict bool
					conflict                       string
				}
				ui.DynamicOn(func() saveState {
					_ = a.RevHooks().Get()
					_ = a.RevHookForm().Get()
					_ = a.RevConn().Get()
					offline := d.Preset != execPresetID && (a.Store() == nil || a.Store().Client() == nil)
					blockedConflict := d.Editing != "" && d.Preset != execPresetID && d.ConflictKind != "" && !d.conflictAck
					return saveState{slow: a.Waited(d.Busy, d.Since), offline: offline, blockedConflict: blockedConflict, conflict: d.ConflictKind}
				}, func(state saveState) {
					idle := uikit.Pick(d.Editing == "", locales.ActionAdd(), locales.ActionSave())
					if state.conflict == "deleted" {
						idle = locales.ActionRecreate()
					}
					adding := uikit.Pick(d.Editing == "", locales.LibraryAddingEllipsis(), locales.FieldSaving())
					verb := idle
					if state.slow {
						verb = adding
					}
					uikit.ButtonRooms(uikit.ButtonPrimary, verb, nil, state.slow || state.offline || state.blockedConflict, idle, adding).OnClick(func() {
						a.SaveHook(d)
					})
				})
			})
		})
	})
}

func (a View) hookSheetTitle(d *HookSheet) string {
	if d.Editing != "" {
		return d.Editing
	}
	if p, ok := a.FindPreset(d.Preset); ok {
		return HookPresetName(p)
	}
	return locales.HookAddHook()
}

func HookPresetName(p client.HookPreset) string {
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

func HookFieldLabel(presetID string, f client.HookField) string {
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

func LocalizeHookError(p client.HookPreset, reason string) string {
	msg := strings.TrimSpace(reason)
	if msg == "" {
		return ""
	}
	for _, f := range p.Fields {
		lbl := HookFieldLabel(p.ID, f)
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

func LocalizeHookTestError(reason string) string {
	msg := strings.TrimSpace(reason)
	if rest, ok := strings.CutPrefix(msg, "unexpected status "); ok && rest != "" {
		return locales.HookTestUnexpectedStatus(rest)
	}
	return reason
}

// hookForm is the sheet's fields: the name of a new hook, the service's
// values, when the hook runs and for which downloads.
func (a View) hookForm(d *HookSheet) {
	d.ensureSignals()
	clearErr := func() {
		if d.Err != "" {
			d.Err = ""
		}
	}
	formLabel := func(s string) {
		ui.Text(s).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(uitheme.AdaptiveInk.Muted))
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
		if d.Editing == "" || d.Preset == execPresetID {
			ui.Column().Style(style.Gap(6)).Children(func() {
				formLabel(locales.HookName())
				in := uikit.FieldLabeled("hook-name", locales.HookName(), d.NameSig, "", true)
				maybeAutoFocus(in.Element)
				in.OnChange(func() {
					d.Name = d.NameSig.Peek()
					clearErr()
					a.Sync()
				})
			})
		}
		if d.Editing != "" && !d.Replace && d.Preset != execPresetID {
			p := a.hookPreset(d.Kind)
			e := a.hookEntry(d.Editing)
			uikit.InsetRow("", style.Padding(8, 8, 8, 12), style.Background(uitheme.AdaptiveInk.Raise2), style.BorderWidth(1), style.BorderColor(uitheme.AdaptiveInk.Line)).Children(func() {
				ic, tile := hookLook(p.Kind, false)
				ui.Icon(ic).Style(style.FontSize(14), style.TextColor(tile))
				uikit.MetaText(HookPresetName(p)+" · "+strings.TrimPrefix(strings.TrimPrefix(e.Origin, "https://"), "http://"), 12).Style(style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.Shrink(1), style.MinWidth(0))
				uikit.Button(uikit.ButtonGhost, locales.ActionReplaceEllipsis(), nil).Disabled(func() bool {
					_ = a.RevHookForm().Get()
					return a.Waited(d.Busy, d.Since)
				}).OnClick(func() {
					if d.Busy {
						return
					}
					d.savedDebounce = d.Debounce
					d.Replace, d.Preset = true, ""
					clearErr()
					a.Sync()
				})
			})
		} else if p, ok := a.FindPreset(d.Preset); ok {
			for _, pf := range p.Fields {
				f := pf
				fieldLabel := HookFieldLabel(p.ID, f)
				ui.Column().Style(style.Gap(6)).Children(func() {
					formLabel(fieldLabel)
					key := "hook-" + p.ID + "-" + f.Key
					placeholder := hookFieldPlaceholder(p.ID, f)
					switch {
					case len(f.Choices) > 0:
						chSig := d.ChoiceSigs[f.Key]
						ui.Row().Children(func() {
							track := uikit.SettingsSegments(key, chSig, f.Choices)
							track.OnChange(func() {
								*d.choice[f.Key] = chSig.Peek()
								clearErr()
								a.Sync()
							})
						})
					case f.Multiline:
						fSig := d.FieldSigs[f.Key]
						box := uikit.EditorBox("", style.Height(92))
						var in *ui.TextAreaElement
						box.Children(func() {
							in = ui.TextAreaBase(fSig).Placeholder(placeholder).OnChange(func() {
								*d.fields[f.Key] = fSig.Peek()
								clearErr()
								a.Sync()
							})
							in.Key(key).Label(fieldLabel).FocusRing(false).Style(style.Grow(1), style.Font(uitheme.MonoFont), style.FontSize(12), uikit.StTextCursor)
						})
						uikit.BindInputFocusFrame(box, in.Element, uitheme.RadiusControl, uikit.EditorFrameHitSlop, in.Focused)
					default:
						fSig := d.FieldSigs[f.Key]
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
					ChoiceChip("ev-"+ev.Id, ev.label(), func() bool {
						_ = a.RevHookForm().Get()
						return d.Events[ev.Id]
					}, func() {
						on := !d.Events[ev.Id]
						// A queued download cannot combine with terminal download
						// events; system events remain independent.
						if on && ev.Id == "job_queued" {
							for _, je := range hookEvents {
								if je.Id != "job_queued" {
									delete(d.Events, je.Id)
								}
							}
						} else if on && d.Events["job_queued"] {
							delete(d.Events, "job_queued")
						}
						if on {
							d.Events[ev.Id] = true
						} else {
							delete(d.Events, ev.Id)
						}
						clearErr()
						a.Sync()
					})
				}
			})
			ui.Text(locales.HookQueuedExclusiveHint()).Style(style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.Faint), style.SingleLine(true), style.Ellipsis("…"))
		})
		ui.Column().Style(style.Gap(8)).Children(func() {
			formLabel(locales.HookSystemAlerts())
			ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(func() {
				for _, evItem := range hookSystemEvents {
					ev := evItem
					ChoiceChip("ev-"+ev.Id, ev.label(), func() bool {
						_ = a.RevHookForm().Get()
						return d.Events[ev.Id]
					}, func() {
						if d.Events[ev.Id] {
							delete(d.Events, ev.Id)
						} else {
							d.Events[ev.Id] = true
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
				ChoiceChip("type-all", locales.HookAll(), func() bool {
					_ = a.RevHookForm().Get()
					return len(d.Types) == 0
				}, func() {
					d.Types = map[string]bool{}
					clearErr()
					a.Sync()
				})
				for _, tItem := range HookTypes {
					t := tItem
					ChoiceChip("type-"+t.Id, t.label(), func() bool {
						_ = a.RevHookForm().Get()
						return d.Types[t.Id]
					}, func() {
						if d.Types[t.Id] {
							delete(d.Types, t.Id)
						} else {
							d.Types[t.Id] = true
						}
						if len(d.Types) == len(HookTypes) {
							d.Types = map[string]bool{}
						}
						clearErr()
						a.Sync()
					})
				}
			})
		})
		ui.Row().Key("hook-skip-empty-row").Style(style.Reverse(true), style.Gap(12), style.Align(style.Center)).Children(func() {
			uikit.Toggle("hook-skip-empty", d.skipEmptySig, locales.HookSkipEmpty()).OnChange(func() {
				d.SkipEmpty = d.skipEmptySig.Peek()
				clearErr()
				a.Sync()
			})
			ui.Text(locales.HookSkipEmpty()).Style(style.FontSize(13), style.FontWeight(500), style.Grow(1))
		})
		if a.HookSheetIsLibrary(d) {
			ui.Column().Style(style.Gap(6)).Children(func() {
				formLabel(locales.HookDebounceSeconds())
				in := uikit.FieldLabeled("hook-debounce", locales.HookDebounceSeconds(), d.DebounceSig, locales.HookDebouncePlaceholder(), true)
				maybeAutoFocus(in.Element)
				in.OnChange(func() {
					d.Debounce = d.DebounceSig.Peek()
					clearErr()
					a.Sync()
				})
			})
		}
	})
}

func (a View) HookSheetIsLibrary(d *HookSheet) bool {
	id := d.Preset
	if id == "" && d.Editing != "" && !d.Replace {
		id = d.Kind
	}
	p, ok := a.FindPreset(id)
	return ok && p.Kind == "library"
}

func (a View) hookEntry(name string) client.HookEntry {
	if h := a.Store().Server.Hooks; h != nil {
		if i := slices.IndexFunc(h.Entries, func(e client.HookEntry) bool { return e.Name == name }); i >= 0 {
			return h.Entries[i]
		}
	}
	return client.HookEntry{Name: name}
}

// ChoiceChip is one choice of several that can be on together.
func ChoiceChip(key, text string, on func() bool, onClick func()) {
	b := ui.ButtonBase().Key(key).Role(ui.RoleToggleButton).Label(text).Checked(on).Style(
		style.Height(28), style.Padding(0, 12, 0, 12), style.Radius(uitheme.RadiusFull),
		style.Align(style.Center), style.Cursor(style.CursorPointer),
		style.BorderWidth(1),
		style.Dynamic(func() style.Attr {
			if on() {
				// The border stays, in the fill's color: a chip's box is the same
				// chosen or not, so the chips beside it do not move.
				return style.Of(style.Background(uitheme.AdaptiveInk.Pill), style.BorderColor(uitheme.AdaptiveInk.Pill))
			}
			return style.Of(style.Background(uitheme.AdaptiveInk.Raise2), style.BorderColor(uitheme.AdaptiveInk.Line2), style.Hover(style.Background(uitheme.AdaptiveInk.Track)))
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
						return uitheme.AdaptiveInk.PillInk
					}
					return uitheme.AdaptiveInk.Fg
				}),
				style.SingleLine(true), style.TextAlign(style.Center),
				style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0),
			)
		})
	})
}

// RecreateDeletedHook transitions an edit sheet whose target webhook was
// deleted externally into a fresh creation flow that preserves the user's
// chosen name, events, filters, and service preset while requiring the
// non-readable service target/credentials to be entered anew.
func (a View) RecreateDeletedHook(d *HookSheet) {
	if d == nil || d.Busy {
		return
	}
	prevName := d.Editing
	prevPreset := d.Kind
	if prevPreset == "" {
		prevPreset = d.Preset
	}
	d.Editing = ""
	d.Replace = false
	d.recreating = true
	d.ConflictKind = ""
	d.conflictAck = false
	d.ConflictLocked = false
	d.conflictHooksPtr = nil
	d.BaseSnap = ""
	d.BaseRev = ""
	d.SeenRemoteSnap = ""
	d.Err = ""
	d.Name = prevName
	if d.NameSig != nil {
		d.NameSig.Set(prevName)
	} else {
		d.NameSig = ui.NewSignal(prevName)
	}
	d.fields, d.choice = map[string]*string{}, map[string]*int{}
	d.FieldSigs, d.secretShown, d.ChoiceSigs = map[string]*ui.Signal[string]{}, map[string]*ui.Signal[bool]{}, map[string]*ui.Signal[int]{}
	if p, ok := a.FindPreset(prevPreset); ok {
		d.Preset = p.ID
		for _, f := range p.Fields {
			d.fields[f.Key] = new(string)
			d.FieldSigs[f.Key] = ui.NewSignal("")
			d.secretShown[f.Key] = ui.NewSignal(false)
			i := max(0, slices.Index(f.Choices, f.Default))
			d.choice[f.Key] = &i
			d.ChoiceSigs[f.Key] = ui.NewSignal(i)
		}
	} else {
		d.Preset = ""
	}
	a.Sync()
}

// SaveHook sends the sheet: events and job types, and the service's
// request when the hook is new or pointed anew.
func (a View) SaveHook(d *HookSheet) {
	if d.Busy {
		return
	}
	if d.Editing != "" && d.Preset != execPresetID {
		a.syncHookConflict(d)
		if d.ConflictKind != "" && !d.conflictAck {
			if d.ConflictKind == "deleted" {
				d.Err = locales.EditorConflictDeleted()
			} else {
				d.Err = locales.EditorConflictChanged()
			}
			a.Sync()
			return
		}
	}
	name := d.Editing
	if name == "" || d.Preset == execPresetID {
		if d.NameSig != nil {
			d.Name = d.NameSig.Peek()
		}
		name = strings.TrimSpace(d.Name)
		switch {
		case name == "":
			d.Err = locales.HookErrNameNeeded()
			a.Sync()
			return
		case name != d.Editing && a.freeHookName(name) != name:
			d.Err = locales.HookErrDuplicateName(name)
			a.Sync()
			return
		}
	}
	var w client.HookWrite
	for _, ev := range AllHookEvents {
		if d.Events[ev.Id] {
			w.Events = append(w.Events, ev.Id)
		}
	}
	w.Events = append(w.Events, d.unknownEvents...)
	if len(w.Events) == 0 {
		d.Err = locales.HookErrPickEvent()
		a.Sync()
		return
	}
	types := []string{}
	for _, t := range HookTypes {
		if d.Types[t.Id] {
			types = append(types, t.Id)
		}
	}
	w.JobTypes = &types
	skipEmpty := d.SkipEmpty
	w.SkipEmpty = &skipEmpty
	if d.Preset == execPresetID {
		a.saveCommand(d, name, w)
		return
	}
	if a.HookSheetIsLibrary(d) {
		rawDeb := d.Debounce
		if d.DebounceSig != nil {
			rawDeb = d.DebounceSig.Peek()
		}
		rawDeb = strings.TrimSpace(rawDeb)
		sec := 0
		if rawDeb != "" {
			parsed, err := strconv.Atoi(rawDeb)
			if err != nil || parsed < 0 || parsed > 120 {
				d.Err = locales.HookErrDebounceRange()
				a.Sync()
				return
			}
			sec = parsed
		}
		w.DebounceSeconds = &sec
	}
	if d.Editing == "" || d.Replace {
		p, ok := a.FindPreset(d.Preset)
		if !ok {
			d.Err = locales.HookErrPickService()
			a.Sync()
			return
		}
		// The backend builds the request from the values and says what is
		// missing.
		w.Preset, w.Values = p.ID, map[string]string{}
		for _, f := range p.Fields {
			if sig := d.FieldSigs[f.Key]; sig != nil {
				*d.fields[f.Key] = sig.Peek()
			}
			w.Values[f.Key] = *d.fields[f.Key]
			if len(f.Choices) > 0 {
				if sig := d.ChoiceSigs[f.Key]; sig != nil {
					*d.choice[f.Key] = sig.Peek()
				}
				w.Values[f.Key] = f.Choices[*d.choice[f.Key]]
			}
		}
	}
	if a.Store() == nil || a.Store().Client() == nil {
		d.Err = locales.StoreNotConnected()
		a.Sync()
		return
	}
	now := time.Now()
	if c := a.UiCtx(); c != nil {
		now = c.Now()
	}
	sheet := d
	d.SaveSeq++
	seq := d.SaveSeq
	connGen := a.Store().ConnGen()
	d.SaveConnGen = connGen
	d.Busy, d.Since, d.Err = true, now, ""
	a.Sync()

	enterCreateCollision := func(existing client.HookEntry) {
		sheet.SaveConnGen = 0
		sheet.Editing = existing.Name
		sheet.Kind = existing.Preset
		sheet.BaseSnap = "__created_collision__"
		sheet.BaseRev = ""
		sheet.SeenRemoteSnap = HookEntrySnapshot(existing)
		sheet.ConflictKind = "changed"
		sheet.conflictAck = false
		sheet.ConflictLocked = false
		sheet.conflictHooksPtr = nil
		sheet.Replace = true
		sheet.recreating = false
		sheet.Err = locales.EditorConflictChanged()
		a.Sync()
	}

	lockAuthoritativeConflict := func(kind, errMsg string) {
		sheet.SaveConnGen = 0
		sheet.ConflictKind = kind
		sheet.conflictAck = false
		sheet.ConflictLocked = true
		sheet.conflictHooksPtr = a.Store().Server.Hooks
		sheet.Err = errMsg
		a.Sync()
	}

	opts := client.PutHookOptions{}
	if !sheet.conflictAck {
		if sheet.Editing == "" {
			opts.CreateOnly = true
		} else if sheet.BaseRev != "" {
			opts.IfMatch = sheet.BaseRev
		}
	}
	commitPut := func() {
		a.Store().PutHookWithOptions(name, w, opts, func(reason string, conflictKind string) {
			if a.Editors().HookAsk != sheet || sheet.SaveSeq != seq || a.Store() == nil || a.Store().ConnGen() != connGen {
				return
			}
			if reason == store.ErrSaveSuperseded {
				sheet.Busy = false
				sheet.SaveConnGen = 0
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
				a.Store().FetchHooksNow(func(_ *client.Hooks, fetchErr string) {
					if a.Editors().HookAsk != sheet || sheet.SaveSeq != seq || a.Store() == nil || a.Store().ConnGen() != connGen {
						return
					}
					sheet.Busy = false
					if fetchErr != "" {
						switch conflictKind {
						case "deleted":
							sheet.SeenRemoteSnap = ""
							lockAuthoritativeConflict("deleted", locales.EditorConflictDeleted())
						case "exists":
							sheet.Editing = name
							sheet.BaseSnap = "__created_collision__"
							sheet.BaseRev = ""
							sheet.SeenRemoteSnap = ""
							sheet.Replace = true
							sheet.recreating = false
							lockAuthoritativeConflict("changed", locales.EditorConflictChanged())
						default: // "conflict"
							lockAuthoritativeConflict("changed", locales.EditorConflictChanged())
						}
						return
					}
					switch conflictKind {
					case "exists":
						if existing, exists := a.HookEntryByName(name); exists {
							enterCreateCollision(existing)
							return
						}
						sheet.Editing = name
						sheet.BaseSnap = "__created_collision__"
						sheet.BaseRev = ""
						sheet.SeenRemoteSnap = ""
						sheet.Replace = true
						sheet.recreating = false
						lockAuthoritativeConflict("changed", locales.EditorConflictChanged())
						return
					case "deleted":
						sheet.ConflictLocked = false
						a.syncHookConflict(sheet)
						if sheet.ConflictKind == "deleted" {
							sheet.SaveConnGen = 0
							sheet.Err = locales.EditorConflictDeleted()
							a.Sync()
							return
						}
						sheet.SeenRemoteSnap = ""
						lockAuthoritativeConflict("deleted", locales.EditorConflictDeleted())
						return
					default: // "conflict"
						if sheet.Editing != "" {
							sheet.ConflictLocked = false
							a.syncHookConflict(sheet)
							if sheet.ConflictKind != "" {
								sheet.SaveConnGen = 0
								if sheet.ConflictKind == "deleted" {
									sheet.Err = locales.EditorConflictDeleted()
								} else {
									sheet.Err = locales.EditorConflictChanged()
								}
								a.Sync()
								return
							}
							if existing, exists := a.HookEntryByName(sheet.Editing); exists {
								sheet.SeenRemoteSnap = HookEntrySnapshot(existing)
							}
							lockAuthoritativeConflict("changed", locales.EditorConflictChanged())
							return
						}
					}
					sheet.SaveConnGen = 0
					sheet.Err = reason
					a.Sync()
				})
				return
			}
			sheet.Busy = false
			sheet.SaveConnGen = 0
			sheet.ConflictLocked = false
			sheet.conflictHooksPtr = nil
			if reason != "" {
				preset, _ := a.FindPreset(sheet.Preset)
				sheet.Err = LocalizeHookError(preset, reason)
				a.Sync()
				return
			}
			sheet.Open = false
			a.Sync()
		})
	}

	// Pre-save authoritative check for every webhook save (edit, create, and
	// recreate) so delayed or blocked SSE events cannot let stale editors
	// silently overwrite an externally modified/recreated webhook or resurrect
	// a deleted one.
	a.Store().FetchHooksNow(func(_ *client.Hooks, fetchErr string) {
		if a.Editors().HookAsk != sheet || sheet.SaveSeq != seq || a.Store() == nil || a.Store().ConnGen() != connGen {
			return
		}
		if fetchErr != "" {
			sheet.Busy = false
			sheet.SaveConnGen = 0
			sheet.Err = fetchErr
			a.Sync()
			return
		}
		sheet.Busy = false
		if sheet.Editing != "" && sheet.BaseSnap != "" {
			sheet.ConflictLocked = false
			a.syncHookConflict(sheet)
			if sheet.ConflictKind != "" && !sheet.conflictAck {
				sheet.SaveConnGen = 0
				if sheet.ConflictKind == "deleted" {
					sheet.Err = locales.EditorConflictDeleted()
				} else {
					sheet.Err = locales.EditorConflictChanged()
				}
				a.Sync()
				return
			}
		} else if existing, exists := a.HookEntryByName(name); exists {
			// Another client created or recreated a webhook with the same name
			// before SSE arrived; surface a conflict instead of silently
			// overwriting its target and credentials via PUT upsert.
			enterCreateCollision(existing)
			return
		}
		sheet.Busy = true
		commitPut()
	})
}
