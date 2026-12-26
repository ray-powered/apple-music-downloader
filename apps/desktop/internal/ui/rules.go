package ui

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/outputrule"
)

// ruleSnap is the comparable snapshot of one rule row reconciled into rulesStore.
type ruleSnap struct {
	ID      string
	Name    string
	Enabled bool
	Kind    string
	Summary string
	Index   int
	Total   int
}

func (a *App) snapshotRules() []ruleSnap {
	rs := a.Store.Server.Rules
	if rs == nil || len(rs.Rules) == 0 {
		return nil
	}
	total := len(rs.Rules)
	out := make([]ruleSnap, total)
	for i, r := range rs.Rules {
		kind := "cleanup"
		if len(r.Actions) > 0 {
			if r.Actions[0].IsTag() {
				kind = string(outputrule.KindTags)
			}
		}
		r.Name = ruleDisplayName(r.Name)
		out[i] = ruleSnap{
			ID:      r.ID,
			Name:    r.Name,
			Enabled: r.Enabled,
			Kind:    kind,
			Summary: ruleSummaryLine(r),
			Index:   i,
			Total:   total,
		}
	}
	return out
}

type ruleMapEntry struct {
	From string
	To   string
}

type ruleActionState struct {
	joinExpanded bool
	entries      []ruleMapEntry
}

// ruleSheet holds the state of the modal sheet that adds or edits a rule.
type ruleSheet struct {
	open           bool
	editing        string
	copyEnabled    *bool
	picking        bool
	focusFirst     bool
	name           string
	nameSig        *ui.Signal[string]
	match          string
	conditions     []outputrule.Condition
	condListText   []string
	condListDirty  []bool
	actions        []outputrule.Action
	actionMeta     []ruleActionState
	tests          []outputrule.TestCase
	samples        []client.RuleSample
	sampleIdx      int
	seed           string
	jsonMode       bool
	text           *ui.Signal[string]
	allRules       bool
	sourceName     string
	notice         string
	layout         int
	busy           bool
	saveSeq        uint64
	saveConnGen    uint64
	since          time.Time
	err            string
	baseJSON       string
	seenRemoteJSON string
	conflictKind   string // "", "changed", or "deleted"
	conflictAck    bool
	reloadGen      uint64
	lastFieldErrs  map[string]string
}

func hydrateMapEntries(raw map[string]string) []ruleMapEntry {
	if len(raw) == 0 {
		return []ruleMapEntry{{}}
	}
	keys := slices.Sorted(maps.Keys(raw))
	out := make([]ruleMapEntry, 0, len(keys))
	for _, k := range keys {
		out = append(out, ruleMapEntry{From: k, To: raw[k]})
	}
	return out
}

func serializeMapEntries(rows []ruleMapEntry) map[string]string {
	out := make(map[string]string, len(rows))
	for _, row := range rows {
		if row.From == "" && row.To == "" {
			continue
		}
		out[row.From] = row.To
	}
	return out
}

func (d *ruleSheet) ensureState() {
	if len(d.condListText) != len(d.conditions) {
		next := make([]string, len(d.conditions))
		for i, c := range d.conditions {
			if i < len(d.condListText) && d.condListText[i] != "" {
				next[i] = d.condListText[i]
			} else if isListConditionOp(c.Op) {
				next[i] = formatConditionValues(c.Values)
			}
		}
		d.condListText = next
	}
	if len(d.condListDirty) != len(d.conditions) {
		next := make([]bool, len(d.conditions))
		copy(next, d.condListDirty)
		d.condListDirty = next
	}
	if len(d.actionMeta) != len(d.actions) {
		next := make([]ruleActionState, len(d.actions))
		for i, act := range d.actions {
			if i < len(d.actionMeta) {
				next[i] = d.actionMeta[i]
			}
			if act.Processor == outputrule.ProcessorJoin && (act.Params["max_items"] != "" || act.Params["overflow"] != "") {
				next[i].joinExpanded = true
			}
			if p, ok := outputrule.Find(act.Processor); ok && p.HasEntries && len(next[i].entries) == 0 {
				next[i].entries = hydrateMapEntries(act.Entries)
			}
		}
		d.actionMeta = next
	}
}

func (d *ruleSheet) joinLimitExpanded(index int) bool {
	if index < 0 || index >= len(d.actions) {
		return false
	}
	act := d.actions[index]
	if act.Params["max_items"] != "" || act.Params["overflow"] != "" {
		return true
	}
	return index < len(d.actionMeta) && d.actionMeta[index].joinExpanded
}

func ruleLook(kind string) (*ui.SVG, style.Color) {
	if kind == "tags" {
		return icNote, adaptiveInk.TileSystem
	}
	return icSliders, adaptiveInk.TileDisk
}

func ruleProcessorLabel(id, fallback string) string {
	switch id {
	case outputrule.ProcessorTextReplace:
		return locales.RuleProcTextReplace()
	case outputrule.ProcessorSet:
		return locales.RuleProcSet()
	case outputrule.ProcessorJoin:
		return locales.RuleProcJoin()
	case outputrule.ProcessorExtract:
		return locales.RuleProcExtract()
	case outputrule.ProcessorMap:
		return locales.RuleProcMap()
	case outputrule.ProcessorNormalize:
		return locales.RuleProcNormalize()
	case outputrule.ProcessorRemoveTag:
		return locales.RuleProcRemoveTag()
	default:
		if fallback != "" {
			return fallback
		}
		return id
	}
}

func ruleFieldLabel(key, fallback string) string {
	switch key {
	case "separator":
		return locales.RuleFieldSeparator()
	case "targets":
		return locales.RuleLists()
	case "source":
		return locales.RuleList()
	case "from":
		return locales.RuleFieldFrom()
	case "output":
		return locales.RuleFieldOutput()
	case "max_items":
		return locales.RuleFieldMaxItems()
	case "overflow":
		return locales.RuleFieldOverflow()
	case "case_sensitive":
		return locales.RuleFieldCaseSensitive()
	case "entries":
		return locales.RuleFieldEntries()
	case "ops":
		return locales.RuleFieldOps()
	case "template":
		return locales.RuleFieldTemplate()
	case "apply_to":
		return locales.RuleFieldApplyTo()
	case "field":
		return locales.RuleFieldTargetField()
	case "match_mode":
		return locales.RuleFieldMatchMode()
	case "pattern":
		return locales.RuleFieldPattern()
	case "replacement":
		return locales.RuleFieldReplacement()
	case "on_empty":
		return locales.RuleOnEmpty()
	case "tag_key":
		return locales.RuleFieldTagKey()
	case "value":
		return locales.RuleFieldValue()
	case "mode":
		return locales.RuleFieldWriteMode()
	default:
		if fallback != "" {
			return fallback
		}
		return key
	}
}

func ruleChoiceLabel(fieldKey, val string) string {
	switch fieldKey {
	case "targets", "source":
		return ruleConditionLabel(val)
	case "on_empty":
		if val == "original" {
			return locales.RuleUseOriginal()
		}
		return locales.RuleSkip()
	case "apply_to":
		switch val {
		case outputrule.ApplyBoth:
			return locales.RuleScopeBoth()
		case outputrule.ApplyTags:
			return locales.RuleScopeTags()
		case outputrule.ApplyPaths:
			return locales.RuleScopePaths()
		}
	case "match_mode":
		switch val {
		case "suffix":
			return locales.RuleModeSuffix()
		case "prefix":
			return locales.RuleModePrefix()
		case "literal":
			return locales.RuleModeLiteral()
		case "regex":
			return locales.RuleModeRegex()
		}
	case "mode":
		switch val {
		case "set":
			return locales.RuleWriteSet()
		case "append":
			return locales.RuleWriteAppend()
		case "if_empty":
			return locales.RuleOverwriteEmpty()
		}
	case "ops":
		switch val {
		case "nfc":
			return locales.RuleNormNFC()
		case "width":
			return locales.RuleNormWidth()
		case "space":
			return locales.RuleNormSpace()
		}
	case "case_sensitive":
		switch val {
		case "true", "yes":
			return locales.RuleChoiceYes()
		case "false", "no":
			return locales.RuleChoiceNo()
		}
	case "field":
		switch val {
		case outputrule.FieldTag:
			return locales.RuleNamedTag()
		case "source":
			return locales.RuleInPlace()
		}
		return ruleConditionLabel(val)
	}
	return val
}

func ruleSummaryLine(r client.Rule) string {
	if len(r.Actions) == 0 {
		return ""
	}
	if len(r.Actions) > 1 || len(r.Conditions) > 0 {
		parts := []string{}
		if len(r.Conditions) > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", locales.RuleConditions(), len(r.Conditions)))
		}
		parts = append(parts, fmt.Sprintf("%s %d", locales.RuleActions(), len(r.Actions)))
		for _, act := range r.Actions {
			detail := ruleProcessorLabel(act.Processor, act.Processor)
			if act.IsTag() {
				detail = act.Params["tag_key"]
			}
			if !slices.Contains(parts, detail) {
				parts = append(parts, detail)
			}
		}
		return strings.Join(parts, " · ")
	}
	action := r.Actions[0]
	proc := ruleProcessorLabel(action.Processor, action.Processor)
	join := func(detail string) string {
		if strings.EqualFold(strings.TrimSpace(r.Name), proc) {
			return detail
		}
		return proc + " · " + detail
	}
	params := action.Params
	field, scope := ruleChoiceLabel("field", params["field"]), ruleChoiceLabel("apply_to", params["apply_to"])
	if action.IsTag() {
		field = params["tag_key"]
		scope = ""
	}
	describe := func(detail string) string {
		if scope != "" {
			detail += " · " + scope
		}
		return join(detail)
	}
	switch action.Processor {
	case outputrule.ProcessorJoin:
		targets := strings.Split(params["targets"], ",")
		if action.IsTag() {
			targets = []string{params["source"]}
		}
		for i, target := range targets {
			targets[i] = ruleConditionLabel(target)
		}
		detail := strings.Join(targets, ", ")
		if action.IsTag() {
			detail += " → " + field
		}
		sep := fmt.Sprintf("%q · %s", params["separator"], detail)
		if maxItems := params["max_items"]; maxItems != "" {
			sep += " · " + locales.RuleSummaryMaxItems(maxItems)
		}
		return describe(sep)
	case outputrule.ProcessorSet:
		return describe(field + " ← " + params["template"])
	case outputrule.ProcessorRemoveTag:
		return join(field)
	case outputrule.ProcessorTextReplace:
		return describe(fmt.Sprintf("%s %q", field, params["pattern"]))
	case outputrule.ProcessorExtract:
		from := params["from"]
		if from == "" {
			from = "source"
		}
		return describe(fmt.Sprintf("%s → %s", from, field))
	case outputrule.ProcessorMap:
		return describe(fmt.Sprintf("%s · %s", field, locales.RuleSummaryEntries(len(action.Entries))))
	case outputrule.ProcessorNormalize:
		var ops []string
		for _, part := range strings.Split(params["ops"], ",") {
			if tok := strings.TrimSpace(part); tok != "" {
				ops = append(ops, ruleChoiceLabel("ops", tok))
			}
		}
		if len(ops) > 0 {
			return describe(field + " · " + strings.Join(ops, ", "))
		}
		return describe(field)
	}
	return proc
}

func (a *App) ruleCatalogList() []client.RuleProcessor {
	if len(a.Store.Server.RuleCatalog) > 0 {
		return a.Store.Server.RuleCatalog
	}
	// Fallback to embedded catalog metadata before the first server fetch settles.
	out := make([]client.RuleProcessor, len(outputrule.All))
	for i, p := range outputrule.All {
		fields := make([]client.RuleField, len(p.Fields))
		for j, f := range p.Fields {
			fields[j] = client.RuleField{
				Key: f.Key, Label: f.Label, Type: string(f.Type),
				Placeholder: f.Placeholder, Default: f.Default,
				Optional: f.Optional, Choices: f.Choices, ShowWhen: f.ShowWhen,
			}
		}
		out[i] = client.RuleProcessor{
			ID: p.ID, Name: p.Name, Description: p.Description,
			Kind: string(p.Kind), Stage: string(p.Stage), HasEntries: p.HasEntries, Fields: fields,
		}
	}
	return out
}

func (a *App) findRuleProcessor(id string) (client.RuleProcessor, bool) {
	ps := a.ruleCatalogList()
	if i := slices.IndexFunc(ps, func(p client.RuleProcessor) bool { return p.ID == id }); i >= 0 {
		return ps[i], true
	}
	return client.RuleProcessor{}, false
}

func (a *App) ruleByID(id string) (client.Rule, bool) {
	if rs := a.Store.Server.Rules; rs != nil {
		if i := slices.IndexFunc(rs.Rules, func(r client.Rule) bool { return r.ID == id }); i >= 0 {
			return rs.Rules[i], true
		}
	}
	return client.Rule{}, false
}

func ruleAffectsAlbumFolder(r client.Rule) bool {
	return r.Enabled && slices.ContainsFunc(r.Actions, outputrule.Action.AffectsAlbumFolder)
}

// rulesList renders Settings -> Processing rules: no redundant master switch
// (empty list means off), a single entry point for creating rules, ordered rule
// cards with per-rule switches, up/down ordering, collision note, and inline
// retry when GET /api/v1/rules fails.
func (a *App) rulesList() {
	ui.Show(func() bool {
		_ = a.sig.revRules.Get()
		_ = a.sig.revServer.Get()
		return a.Store.Server.Rules == nil && a.Store.Server.RulesErr != ""
	}, func() {
		uikit.SettingsNoticeRow("rule-load-err", func() {
			ui.Text(func() string {
				_ = a.sig.revRules.Get()
				_ = a.sig.revServer.Get()
				return a.Store.Server.RulesErr
			}).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Bad), style.Grow(1), style.Shrink(1), style.MinWidth(0))
			button(buttonPlain, locales.ActionRetry(), icSync).OnClick(func() {
				a.Store.RefreshRules()
			})
		}, a.revealMotion())
	})
	ui.Show(func() bool {
		_ = a.sig.revRules.Get()
		_ = a.sig.revServer.Get()
		return a.Store.Server.Rules != nil
	}, func() {
		ui.Column().Key("rule-section").Style(style.Gap(10)).Children(func() {

			uikit.SettingsGroup("rule-list", func() {
				renderRuleActions := func() {
					ui.Show(func() bool {
						_ = a.sig.revRules.Get()
						_ = a.sig.revServer.Get()
						rs := a.Store.Server.Rules
						return rs != nil && len(rs.Rules) > 0
					}, func() {
						button(buttonPlain, locales.RuleExportAll(), icDown).Key("rule-export-all").OnClick(func() {
							rs := a.Store.Server.Rules
							if rs == nil || len(rs.Rules) == 0 {
								return
							}
							a.Act.ExportRuleJSON("amdl-rules-bundle.json", outputrule.ExportBundle(rs.Rules).JSON(), func(saved bool, err error) {
								if saved || err != nil {
									a.ruleFeedback(nil, locales.RuleExported(), err)
								}
							})
						})
					})
					addBtn := button(buttonPlain, locales.RuleAddRule(), icPlus)
					a.ruleAddBtn = addBtn
					ui.OnCleanup(func() {
						if a.ruleAddBtn == addBtn {
							a.ruleAddBtn = ui.Element{}
						}
					})
					addBtn.OnClick(func() { a.OpenRuleSheet("") })
				}
				ui.DynamicOn(uikit.SettingsRowStacked, func(stacked bool) {
					if stacked {
						ui.Column().Key("rule-head-row").Style(style.Width(style.Fill), style.Padding(10, 0), style.Gap(10)).Children(func() {
							ui.Text(locales.RuleSectionIntro()).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.4), style.Width(style.Fill))
							ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center), style.Justify(style.End)).Children(renderRuleActions)
						})
						return
					}
					ui.Row().Key("rule-head-row").Style(style.Gap(12), style.Padding(10, 0), style.MinHeight(46), style.Align(style.Center), style.AlignContent(style.Center), style.Wrap(true)).Children(func() {
						ui.Text(locales.RuleSectionIntro()).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted), style.Grow(1), style.MinWidth(0), style.Shrink(1))
						renderRuleActions()
					})
				})
				ui.ForStore(a.rulesListStore(), func(r ruleSnap) string {
					return r.ID
				}, func(item *ui.Store[ruleSnap]) {
					a.ruleRow(item)
				})
			})
			ui.Show(func() bool {
				_ = a.sig.revRules.Get()
				_ = a.sig.revServer.Get()
				rs := a.Store.Server.Rules
				if rs == nil {
					return false
				}
				return slices.ContainsFunc(rs.Rules, ruleAffectsAlbumFolder)
			}, func() {
				ui.Row().Key("rule-collision-hint").Style(style.Gap(6), style.Dynamic(func() style.Attr {
					if uikit.SettingsHelpWraps() {
						return style.Align(style.Start)
					}
					return style.Align(style.Center)
				}), a.revealMotion()).Children(func() {
					ui.Icon(icInfo).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted), style.NoShrink(true), style.Dynamic(func() style.Attr {
						if uikit.SettingsHelpWraps() {
							return style.Margin(2, 0, 0, 0)
						}
						return style.Of()
					}))
					ui.Text(locales.RuleCollisionNote()).TooltipTruncated().Style(
						style.FontSize(12), style.TextColor(adaptiveInk.Muted),
						style.Grow(1), style.Shrink(1), style.MinWidth(0), uikit.SettingsHelpTextStyle(),
					)
				})
			})
		})
	})
}

func (a *App) ruleRow(item *ui.Store[ruleSnap]) {
	initR := item.Peek()
	ruleID := initR.ID
	activeMemo := item.Select(func(r *ruleSnap) bool { return r.Enabled })
	nameMemo := item.Select(func(r *ruleSnap) string { return r.Name })
	subMemo := item.Select(func(r *ruleSnap) string { return r.Summary })
	posMemo := item.Select(func(r *ruleSnap) [2]int { return [2]int{r.Index, r.Total} })

	renderIcon := func() {
		kind := item.Select(func(r *ruleSnap) string { return r.Kind })
		ui.DynamicOn(kind.Get, func(k string) {
			ic, tile := ruleLook(k)
			ui.Box().Style(style.Width(30), style.Height(30), style.NoShrink(true), style.Radius(radiusInner), style.Background(tile.Alpha(0.16)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Icon(ic).Style(style.FontSize(15), style.TextColor(tile))
			})
		})
	}
	renderTitle := func() {
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Text(nameMemo.Get).Style(
				style.FontSize(13), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"),
				style.TextColor(func() style.Color {
					if !activeMemo.Get() {
						return adaptiveInk.Faint
					}
					return adaptiveInk.Fg
				}),
			)
			ui.DynamicOn(subMemo.Get, func(sub string) {
				uikit.MetaText(sub, 11).Style(style.TextColor(adaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"))
			})
		})
	}
	renderControls := func() {
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			type moveKey struct {
				idx, total int
				name       string
			}
			ui.DynamicOn(func() moveKey {
				pos := posMemo.Get()
				return moveKey{idx: pos[0], total: pos[1], name: nameMemo.Get()}
			}, func(mk moveKey) {
				if mk.total <= 1 {
					return
				}
				moveSize := func() float32 { return uikit.Pick[float32](a.isTouch(), 32, 26) }
				moveBtn := func(key, aria string, glyph *ui.SVG, disabled bool, delta int) {
					b := ui.ButtonBase().Key(key).Label(aria).Disabled(disabled).Style(
						style.Width(moveSize), style.Height(moveSize), style.Radius(radiusControl),
						style.Align(style.Center), style.Justify(style.Center),
						style.Cursor(uikit.Pick(disabled, style.CursorDefault, style.CursorPointer)),
						style.Opacity(uikit.Pick[float32](disabled, 0.3, 1)),
						style.Hover(style.Background(adaptiveInk.Track)),
					)
					b.OnClick(func() {
						if !disabled {
							a.moveRule(ruleID, delta)
						}
					})
					b.Children(func() {
						ui.Icon(glyph).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted))
					})
				}
				moveBtn("up-"+ruleID, locales.RuleMoveUp(mk.name), icChevronUp, mk.idx <= 0, -1)
				moveBtn("down-"+ruleID, locales.RuleMoveDown(mk.name), icChevron, mk.idx >= mk.total-1, 1)
			})
			onSig := ui.NewSignal(initR.Enabled)
			ui.Watch(activeMemo.Get, func(v, _ bool) { onSig.Set(v) })
			ui.DynamicOn(nameMemo.Get, func(curName string) {
				uikit.Toggle("rule-on-"+ruleID, onSig, locales.RuleToggleOn(curName)).OnChange(func() {
					a.Store.SwitchRule(ruleID, item.Peek().Name, onSig.Peek())
					a.Sync()
				})
				moreBtn := uikit.MoreIconButton("rule-more-"+ruleID, func(m *ui.Menu) {
					m.Item(locales.HookEditEllipsis()).OnClick(func() {
						a.EditRule(ruleID)
					})
					a.ruleShareMenu(m, ruleID)
					m.Separator()
					m.Item(locales.HookDeleteEllipsis()).OnClick(func() {
						titleName := item.Peek().Name
						neighbors := a.adjacentRuleIDs(ruleID)
						a.openConfirm(&pendingChange{
							open:   true,
							danger: true,
							verb:   locales.ActionDelete(),
							title:  locales.RuleDeleteTitle(titleName),
							body:   locales.RuleDeleteBody(),
							apply:  func() { a.Store.DeleteRule(ruleID, titleName) },
							afterConfirm: func(keyed bool) {
								a.pendingRuleDeleteID = ruleID
								a.pendingRuleFocus = neighbors
								a.pendingRuleFocusKeyed = keyed
								if _, exists := a.ruleByID(ruleID); !exists {
									a.restoreRuleDeleteFocus()
								}
							},
						})
					})
				}).Label(locales.AccountMoreActionsFor(curName))
				if a.ruleMoreBtns == nil {
					a.ruleMoreBtns = map[string]ui.Element{}
				}
				a.ruleMoreBtns[ruleID] = moreBtn
				ui.OnCleanup(func() {
					if cur, ok := a.ruleMoreBtns[ruleID]; ok && cur == moreBtn {
						delete(a.ruleMoreBtns, ruleID)
					}
					if a.pendingRuleDeleteID == ruleID {
						if c := a.uiCtx(); c != nil {
							c.Post(a.restoreRuleDeleteFocus)
						} else {
							a.restoreRuleDeleteFocus()
						}
					}
				})
			})
		})
	}
	ui.DynamicOn(uikit.SettingsRowStacked, func(stacked bool) {
		if stacked {
			ui.Column().Key("rule-"+ruleID).Style(style.Width(style.Fill), style.Padding(12, 0), style.Gap(8)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
					renderIcon()
					renderTitle()
				})
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.End)).Children(renderControls)
			})
			return
		}
		ui.Row().Key("rule-"+ruleID).Style(style.Height(58), style.Gap(12), style.Align(style.Center)).Children(func() {
			renderIcon()
			renderTitle()
			renderControls()
		})
	})
}

func (a *App) moveRule(id string, delta int) {
	rs := a.Store.Server.Rules
	if rs == nil || len(rs.Rules) < 2 {
		return
	}
	idx := slices.IndexFunc(rs.Rules, func(r client.Rule) bool { return r.ID == id })
	next := idx + delta
	if idx < 0 || next < 0 || next >= len(rs.Rules) {
		return
	}
	ids := make([]string, len(rs.Rules))
	for i, r := range rs.Rules {
		ids[i] = r.ID
	}
	ids[idx], ids[next] = ids[next], ids[idx]
	a.Store.ReorderRules(ids)
	a.Sync()
}

// Documents are cloned before being opened as editable drafts.
var rulePresets = sync.OnceValue(outputrule.Presets)

func (a *App) adjacentRuleIDs(id string) []string {
	rs := a.Store.Server.Rules
	if rs == nil {
		return nil
	}
	idx := slices.IndexFunc(rs.Rules, func(r client.Rule) bool { return r.ID == id })
	if idx < 0 {
		return nil
	}
	var out []string
	if idx+1 < len(rs.Rules) {
		out = append(out, rs.Rules[idx+1].ID)
	}
	if idx-1 >= 0 {
		out = append(out, rs.Rules[idx-1].ID)
	}
	return out
}

func (a *App) restoreRuleDeleteFocus() {
	if a.pendingRuleDeleteID == "" {
		return
	}
	targets := a.pendingRuleFocus
	keyed := a.pendingRuleFocusKeyed
	a.pendingRuleDeleteID = ""
	a.pendingRuleFocus = nil
	a.pendingRuleFocusKeyed = false
	opts := ui.FocusOptions{PreventScroll: true, FocusVisible: keyed, NoRing: !keyed}
	for _, id := range targets {
		if el, ok := a.ruleMoreBtns[id]; ok && el.Valid() {
			el.Focus(opts)
			return
		}
	}
	if a.ruleAddBtn.Valid() {
		a.ruleAddBtn.Focus(opts)
	}
}

func (a *App) rulePresetGrid(d *ruleSheet, pickFn func(id string)) {
	ui.Column().Style(style.Gap(14)).Children(func() {
		ui.Row().Style(style.Align(style.Center), style.Gap(10), style.Wrap(true)).Children(func() {
			customBtn := button(buttonPlain, locales.RuleCustom(), icPlus).Key("rule-custom").OnClick(func() { pickFn(customRuleChoice) })
			if d != nil && d.focusFirst {
				d.focusFirst = false
				customBtn.AutoFocus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
			}
			button(buttonPlain, locales.RuleImport(), nil).Key("rule-import").OnClick(func() { pickFn(importRuleChoice) })
			ui.Box().Style(style.Grow(1))
			a.rulePromptButton()
		})
		uikit.Label(locales.RulePresets())
		ui.Box().Style(style.Columns(func() style.TrackList {
			if a.isPhone() {
				return style.Repeat(1, style.Fr(1))
			}
			return style.Repeat(2, style.Fr(1))
		}), style.Gap(8)).Children(func() {
			for _, p := range rulePresets() {
				title := rulePresetLabel(p)
				ic, tile := ruleLook(string(outputrule.KindCleanup))
				if len(p.Document.Actions) > 0 && p.Document.Actions[0].IsTag() {
					ic, tile = ruleLook(string(outputrule.KindTags))
				}
				b := ui.ButtonBase().Key("rule-preset-"+p.ID).Label(title).Style(
					style.Height(40), style.Padding(0, 12), style.Gap(8), style.Radius(radiusControl), style.Align(style.Center),
					style.Background(adaptiveInk.Raise2), style.BorderWidth(1), style.BorderColor(adaptiveInk.Line2), style.Cursor(style.CursorPointer), style.Hover(style.Background(adaptiveInk.Track)))
				b.OnClick(func() { pickFn(p.ID) })
				b.Children(func() {
					ui.Icon(ic).Style(style.FontSize(14), style.TextColor(tile))
					ui.Text(title).Style(style.FontSize(13), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
				})
			}
		})
	})
}

func rulePresetLabel(p outputrule.Preset) string {
	switch p.ID {
	case "strip_album_suffix":
		return locales.RulePresetStripAlbumSuffix()
	case "artist_separator":
		return locales.FieldArtistSepLabel()
	case "format_date_tag":
		return locales.RulePresetYearOnly()
	case "hide_featured_artist":
		return locales.RulePresetHideFeatured()
	}
	return p.Document.Name
}

func ruleDisplayName(name string) string {
	for _, p := range rulePresets() {
		if name == p.Document.Name {
			return rulePresetLabel(p)
		}
	}
	// Keep the localized names of existing rules when the picker changes.
	switch name {
	case "Strip album suffix":
		return locales.RuleProcStripAlbumSuffix()
	case "Format date tag":
		return locales.RuleProcFormatDateTag()
	case "Tag damaged ALAC":
		return locales.RuleProcTagOnALACDamage()
	case "Preserve album name":
		return locales.RulePreserveAlbum()
	case "Album with year":
		return locales.RuleAlbumYear()
	}
	return name
}

// OpenRuleSheet shows the preset picker, a preset or a blank editor.
func (a *App) OpenRuleSheet(id string) { a.openRuleSheet(nil, id) }

// EditRule opens a saved rule, retaining all actions and conditions.
func (a *App) EditRule(id string) {
	if r, ok := a.ruleByID(id); ok {
		a.openRuleSheet(&r, "")
	}
}

// CloseRuleSheet discards the current draft.
func (a *App) CloseRuleSheet() {
	a.syncSheetConnGen()
	if d := a.ruleAsk; d != nil && !d.busy {
		d.open = false
		a.ruleAsk = nil
		a.sig.ruleOpen.Set(false)
		a.Sync()
	}
}

const (
	customRuleChoice = "_custom"
	importRuleChoice = "_import"
)

func (a *App) openRuleSheet(existing *client.Rule, id string) {
	d := &ruleSheet{open: true, picking: true, match: "all", sampleIdx: -1, nameSig: ui.NewSignal(""), text: ui.NewSignal("")}
	if existing != nil {
		d.seed = "rule"
		d.editing = existing.ID
		if existing.ID != "" {
			d.baseJSON = existing.Document().JSON()
		}
		d.load(existing.Clone())
		if existing.ID == "" {
			d.copyEnabled = new(existing.Enabled)
		}
		if id == importRuleChoice {
			d.jsonMode = true
			d.text.Set(existing.Document().JSON())
		}
	} else if id != "" {
		d.start(id)
	}
	a.ruleAsk = d
	sampleConnGen := a.Store.ConnGen()
	a.Store.RuleSamples(func(samples []client.RuleSample, reason string) {
		if a.ruleAsk != d || !d.open || a.Store == nil || a.Store.ConnGen() != sampleConnGen || reason != "" || len(samples) == 0 {
			return
		}
		d.samples = samples
		a.Sync()
	})
	a.Sync()
}

func (d *ruleSheet) load(r outputrule.Rule) {
	d.picking = false
	d.sourceName = r.Name
	d.name = ruleDisplayName(r.Name)
	d.nameSig.Set(d.name)
	d.match = r.Match
	if d.match == "" {
		d.match = "all"
	}
	d.conditions = r.Conditions
	d.condListText = make([]string, len(r.Conditions))
	d.condListDirty = make([]bool, len(r.Conditions))
	for i, c := range r.Conditions {
		if isListConditionOp(c.Op) {
			d.condListText[i] = formatConditionValues(c.Values)
		}
	}
	d.actions = r.Actions
	d.actionMeta = make([]ruleActionState, len(r.Actions))
	for i, act := range r.Actions {
		if act.Processor == outputrule.ProcessorJoin && (act.Params["max_items"] != "" || act.Params["overflow"] != "") {
			d.actionMeta[i].joinExpanded = true
		}
		if p, ok := outputrule.Find(act.Processor); ok && p.HasEntries {
			d.actionMeta[i].entries = hydrateMapEntries(act.Entries)
		}
	}
	d.tests = r.Tests
}

// Keep both destinations' edits in the form. Only visible parameters belong
// in the document passed to the preview, JSON editor and save path.
func fillRuleDefaults(p client.RuleProcessor, params map[string]string) {
	for _, f := range p.Fields {
		if _, ok := params[f.Key]; !ok {
			params[f.Key] = f.Default
		}
	}
}

func (d *ruleSheet) start(id string) {
	d.seed, d.err, d.notice = id, "", ""
	d.copyEnabled = nil
	d.jsonMode = id == importRuleChoice
	d.allRules = false
	d.text.Set("")
	switch id {
	case customRuleChoice, importRuleChoice:
		d.load(outputrule.Rule{Name: locales.RuleCustom()})
		d.seed = "rule"
	default:
		for _, p := range rulePresets() {
			if p.ID == id {
				d.load(p.Document.Rule("", true))
				break
			}
		}
	}
}

func (a *App) rebuildRule(d *ruleSheet) {
	d.layout++
	a.ruleFormChanged(d)
}

// Editing localized default names should not rewrite their shared spelling.
func (d *ruleSheet) draft() outputrule.Rule {
	d.ensureState()
	name := d.name
	if name == ruleDisplayName(d.sourceName) {
		name = d.sourceName
	}
	conditions := slices.Clone(d.conditions)
	for i := range conditions {
		c := &conditions[i]
		switch {
		case isNoValueConditionOp(c.Op):
			c.Value = ""
			c.Values = nil
		case isListConditionOp(c.Op):
			c.Value = ""
			if d.condListDirty[i] {
				c.Values = parseConditionValues(d.condListText[i])
			} else {
				c.Values = slices.Clone(c.Values)
			}
		default:
			if outputrule.ConditionFieldTypes[c.Field] == "bool" && c.Op == "eq" {
				c.Value = "true"
			}
			c.Values = nil
		}
	}
	actions := slices.Clone(d.actions)
	for i, act := range actions {
		p, _ := outputrule.Find(act.Processor)
		actions[i].Params = maps.Clone(act.Params)
		for _, f := range p.Fields {
			if !f.ShowWhen.Visible(act.Params) {
				delete(actions[i].Params, f.Key)
			}
		}
		if act.Processor == outputrule.ProcessorJoin {
			if actions[i].Params["max_items"] == "" {
				delete(actions[i].Params, "max_items")
			}
			if actions[i].Params["overflow"] == "" {
				delete(actions[i].Params, "overflow")
			}
		}
		if p.HasEntries {
			actions[i].Entries = serializeMapEntries(d.actionMeta[i].entries)
		} else {
			actions[i].Entries = nil
		}
	}
	return outputrule.Rule{ID: d.editing, Name: name, Enabled: true, Match: d.match, Conditions: conditions, Actions: actions, Tests: d.tests}
}

func (a *App) freeRuleID(seed string) string {
	base := strings.ReplaceAll(seed, "_", "-")
	if base == "" {
		base = "rule"
	}
	taken := func(id string) bool {
		if outputrule.ValidateID(id) != nil {
			return true
		}
		rs := a.Store.Server.Rules
		return rs != nil && slices.ContainsFunc(rs.Rules, func(r client.Rule) bool { return r.ID == id })
	}
	id := base
	for i := 2; taken(id); i++ {
		id = fmt.Sprintf("%s-%d", base, i)
	}
	return id
}

func (a *App) ruleDialog() {
	a.ensureSignals()
	ui.Watch(a.sig.ruleOpen.Get, func(open, prev bool) {
		if prev && !open && a.ruleAsk != nil {
			a.syncSheetConnGen()
			if a.ruleAsk.busy {
				a.sig.ruleOpen.Set(true)
				return
			}
			a.ruleAsk.open = false
		}
	})
	a.dialogBase(a.sig.ruleOpen, func(back, panel ui.Element) {
		c := ui.Current()
		d := a.ruleAsk
		if d == nil {
			return
		}
		ui.OnCleanup(func() {
			c.Post(func() {
				if a.ruleAsk == d && !d.open {
					a.ruleAsk = nil
				}
			})
		})

		wide := func() bool {
			_ = a.sig.revRuleForm.Get()
			return !d.picking && c.Size().Get().Width >= 1110
		}
		sheetTitle := func() string {
			_ = a.sig.revRuleForm.Get()
			if d.editing != "" {
				return locales.RuleEditing()
			}
			if !d.picking && d.jsonMode {
				return locales.RuleImport()
			}
			return locales.RuleAddRule()
		}
		panel.Key("rule-sheet").Label(sheetTitle).Style(
			style.Dynamic(func() style.Attr {
				if a.isPhone() {
					return style.Of(
						style.Width(style.Fill),
						style.MaxWidth(style.Percent(100)),
						style.MaxHeight(style.Percent(92)),
						style.Padding(16),
						style.Gap(12),
					)
				}
				return style.Of(
					style.Width(style.Px(uikit.Pick[float32](wide(), 1060, 700))),
					style.MaxWidth(style.Percent(96)),
					style.MaxHeight(style.Percent(90)),
					style.Padding(padCard+4),
					style.Gap(16),
				)
			}),
		)
		isPicking := func() bool {
			_ = a.sig.revRules.Get()
			_ = a.sig.revRuleForm.Get()
			return d.picking
		}
		slowFn := func() bool {
			_ = a.sig.revRuleForm.Get()
			return a.waited(d.busy, d.since)
		}
		ui.Column().Style(style.NoShrink(true), style.Gap(8)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Dynamic(func() style.Attr {
				if a.isDesktop() {
					return style.Height(28)
				}
				return style.MinHeight(28)
			})).Children(func() {
				ui.Show(func() bool {
					return !isPicking() && d.editing == ""
				}, func() {
					b := ui.ButtonBase().Key("rule-back").Label(locales.ActionBack()).Disabled(slowFn).Style(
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
						d.picking, d.focusFirst, d.err, d.notice = true, true, "", ""
						a.Sync()
					})
					b.Children(func() {
						ui.Icon(icBack).Style(style.FontSize(14), style.TextColor(adaptiveInk.Muted))
					})
				})
				ui.Text(sheetTitle).Style(style.FontSize(15), style.FontWeight(650), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.Grow(1), style.MinWidth(0))
				ui.Show(func() bool { return !isPicking() && !a.isPhone() }, func() { a.ruleModeButtons(d) })
			})
			ui.Show(func() bool { return !isPicking() && a.isPhone() }, func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
					a.ruleModeButtons(d)
				})
			})
		})

		validation := ui.NewMemo(func() *ruleValidation {
			_ = a.sig.revRuleForm.Get()
			return d.validate()
		})
		// Watch SSE rule updates while editing an existing rule so concurrent
		// CLI edits or deletions surface a conflict banner instead of silently
		// overwriting or resurrecting the rule on Save.
		ui.Watch(func() uint64 {
			return a.sig.revRules.Get()
		}, func(_, _ uint64) {
			if a.syncRuleConflict(d) {
				a.Sync()
			}
		})
		ui.Show(func() bool {
			_ = a.sig.revRules.Get()
			_ = a.sig.revRuleForm.Get()
			return !isPicking() && d.editing != "" && d.conflictKind != ""
		}, func() {
			ui.DynamicOn(func() string {
				_ = a.sig.revRules.Get()
				_ = a.sig.revRuleForm.Get()
				return d.conflictKind
			}, func(kind string) {
				if kind == "" {
					return
				}
				msg := locales.EditorConflictChanged()
				if kind == "deleted" {
					msg = locales.EditorConflictDeleted()
				}
				uikit.InlineBannerColumn("rule-conflict-banner", bannerWarn, style.Gap(8)).Children(func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Icon(icWarn).Style(style.FontSize(14), style.TextColor(adaptiveInk.Warn), style.NoShrink(true))
						ui.Text(msg).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Fg), style.Grow(1), style.Shrink(1), style.MinWidth(0))
					})
					ui.Row().Style(style.Gap(8), style.Justify(style.End), style.Align(style.Center)).Children(func() {
						if kind == "changed" {
							button(buttonPlain, locales.ActionReload(), nil).Key("rule-conflict-reload").Disabled(slowFn).OnClick(func() {
								if cur, ok := a.ruleByID(d.editing); ok {
									d.baseJSON = cur.Document().JSON()
									d.seenRemoteJSON = ""
									d.conflictKind = ""
									d.conflictAck = false
									d.reloadGen++
									d.err = ""
									d.load(cur.Clone())
									if d.jsonMode {
										d.text.Set(d.baseJSON)
									}
									a.rebuildRule(d)
								}
							})
							button(buttonPlain, locales.ActionOverwrite(), nil).Key("rule-conflict-overwrite").Disabled(slowFn).OnClick(func() {
								d.conflictAck = true
								a.saveRule(d)
							})
						} else {
							button(buttonPlain, locales.ActionRecreate(), nil).Key("rule-conflict-recreate").Disabled(slowFn).OnClick(func() {
								d.conflictAck = true
								a.saveRule(d)
							})
						}
					})
				})
			})
		})
		ui.DynamicOn(isPicking, func(picking bool) {
			if picking {
				dialogScroll("rule-picker-scroll", style.Shrink(1), style.MinHeight(0)).Children(func() {
					a.rulePresetGrid(d, func(id string) { d.start(id); d.focusFirst = true; a.rebuildRule(d) })
				})
				return
			}
			ui.DynamicOn(wide, func(split bool) {
				type ruleBodyKey struct {
					raw bool
					gen uint64
				}
				render := func() {
					ui.DynamicOn(func() ruleBodyKey {
						_ = a.sig.revRuleForm.Get()
						return ruleBodyKey{raw: d.jsonMode, gen: d.reloadGen}
					}, func(bk ruleBodyKey) {
						if bk.raw {
							a.ruleJSONEditor(d)
							return
						}
						dialogScroll("rule-sheet-scroll", style.Shrink(1), style.MinHeight(0), style.MinWidth(0), style.Grow(1)).Children(func() {
							ui.Column().Style(style.Padding(3, 4, 3, 3)).Children(func() { a.ruleForm(d) })
						})
					})
					a.ruleLivePreview(d, split, validation.Get)
				}
				if split {
					ui.Row().Style(style.Align(style.Stretch), style.Gap(20), style.Height(542), style.MinHeight(0), style.Shrink(1)).Children(render)
				} else {
					ui.Column().Style(style.Gap(16), style.MinHeight(0), style.Shrink(1), style.Dynamic(func() style.Attr {
						if a.isPhone() {
							return style.Of(style.Grow(1))
						}
						return style.Of(style.Height(542))
					})).Children(render)
				}
			})
		})

		ui.Row().Style(style.NoShrink(true), style.Gap(8), style.Wrap(true), style.Align(style.Center), style.BorderColor(adaptiveInk.Line), style.Dynamic(func() style.Attr {
			if a.isPhone() {
				return style.Of(style.BorderWidth(1, 0, 0, 0), style.Padding(10, 0, 0, 0))
			}
			return style.Padding(2, 0, 0, 0)
		})).Children(func() {
			ui.Show(func() bool { return !isPicking() }, func() {
				ui.DynamicOn(func() bool {
					v := validation.Get()
					return v.empty || v.summary.invalid
				}, func(disabled bool) {
					uikit.ButtonOff(buttonPlain, locales.RuleCopyJSON(), nil, disabled).OnClick(func() {
						if check, err := d.check(); err == nil {
							if check.Kind == "bundle" && check.Bundle != nil {
								a.copyRuleText(check.Bundle.JSON())
							} else if check.Document != nil {
								a.copyRuleText(check.Document.JSON())
							}
						}
					})
				})
			})
			ui.Text(func() string {
				_ = a.sig.revRuleForm.Get()
				if d.err != "" {
					return d.err
				}
				return d.notice
			}).Tooltip(func() string { _ = a.sig.revRuleForm.Get(); return d.err }).Style(style.FontSize(12), style.TextColor(func() style.Color {
				_ = a.sig.revRuleForm.Get()
				return uikit.Pick(d.err != "", adaptiveInk.Bad, adaptiveInk.Muted)
			}), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.Shrink(1), style.MinWidth(0))
			button(buttonPlain, locales.ActionCancel(), nil).Disabled(slowFn).OnClick(a.CloseRuleSheet)
			ui.Show(func() bool { return !isPicking() }, func() {
				type saveState struct {
					slow, disabled bool
					conflict       string
				}
				ui.DynamicOn(func() saveState {
					_ = a.sig.revRules.Get()
					_ = a.sig.revRuleForm.Get()
					_ = a.sig.revConn.Get()
					v := validation.Get()
					offline := a.Store == nil || a.Store.Client() == nil
					blockedConflict := d.editing != "" && d.conflictKind != "" && !d.conflictAck
					return saveState{
						slow:     a.waited(d.busy, d.since),
						disabled: d.busy || v.empty || v.summary.failed || offline || blockedConflict,
						conflict: d.conflictKind,
					}
				}, func(state saveState) {
					slow := state.slow
					idle := uikit.Pick(d.editing == "", locales.ActionAdd(), locales.ActionSave())
					if state.conflict == "deleted" {
						idle = locales.ActionRecreate()
					}
					saving := uikit.Pick(d.editing == "", locales.LibraryAddingEllipsis(), locales.FieldSaving())
					verb := uikit.Pick(slow, saving, idle)
					uikit.ButtonRooms(buttonPrimary, verb, nil, state.disabled, idle, saving).OnClick(func() {
						a.saveRule(d)
					})
				})
			})
		})
	})
}

func (a *App) ruleLivePreview(d *ruleSheet, split bool, validate func() *ruleValidation) {
	type row struct{ key, before, after string }
	type testRow struct {
		name   string
		passed bool
	}
	type bundleRuleRow struct {
		name   string
		status string
		failed bool
		hasAll bool
		tests  []testRow
	}
	type preview struct {
		bundle       bool
		bundleRules  []bundleRuleRow
		tests        []testRow
		summary      ruleCheckSummary
		match        string
		unmatched    bool
		rows         []row
		customSample bool
	}
	result := ui.NewMemoFunc(func() preview {
		_ = a.sig.revRules.Get()
		_ = a.sig.revRuleForm.Get()
		v := validate()
		out := preview{summary: v.summary}
		if v.empty || v.summary.invalid {
			return out
		}
		check := v.result
		for _, tc := range check.Results {
			out.tests = append(out.tests, testRow{name: tc.Name, passed: tc.Passed})
		}
		if check.Kind == "bundle" {
			out.bundle = true
			for i, rr := range check.Rules {
				name := strings.TrimSpace(rr.Document.Name)
				if name == "" {
					name = locales.RuleBundleItemFallback(i + 1)
				}
				passed := 0
				tests := make([]testRow, 0, len(rr.Results))
				for _, tc := range rr.Results {
					if tc.Passed {
						passed++
					}
					tests = append(tests, testRow{name: tc.Name, passed: tc.Passed})
				}
				status := locales.RuleBundleItemValid()
				failed := false
				hasAll := false
				if len(tests) > 0 {
					status = fmt.Sprintf("%d/%d", passed, len(tests))
					failed = passed < len(tests)
					hasAll = !failed
				}
				out.bundleRules = append(out.bundleRules, bundleRuleRow{
					name: name, status: status, failed: failed, hasAll: hasAll, tests: tests,
				})
			}
			return out
		}
		if check.Document == nil {
			return out
		}
		var base []outputrule.Rule
		if a.Store.Server.Rules != nil {
			base = a.Store.Server.Rules.Rules
		}
		draft := check.Document.Rule(d.editing, true)
		in := outputrule.PreviewInput{
			DraftRule: &draft, Isolated: !d.allRules, LibraryPathFormat: uikit.ValueText(a.configVal("download.library_path_format")),
			DisabledTags: strs(a.configVal("download.disabled_tags")),
		}
		if d.sampleIdx >= 0 && d.sampleIdx < len(d.samples) {
			in.Sample = d.samples[d.sampleIdx].Sample
			in.ExactSample = true
			out.customSample = true
		}
		res, err := outputrule.Preview(base, in)
		if err != nil {
			out.summary = summarizeRuleCheck(check, err)
			return out
		}
		if len(draft.Conditions) > 0 && res.Matched != nil {
			out.match = uikit.Pick(*res.Matched, locales.RuleMatched(), locales.RuleUnmatched())
			out.unmatched = !*res.Matched
		}
		if res.BeforeAlbumFolder != res.AfterAlbumFolder {
			out.rows = append(out.rows, row{locales.RulePreviewFolder(), res.BeforeAlbumFolder, res.AfterAlbumFolder})
		}
		if res.BeforeTrackFile != res.AfterTrackFile {
			out.rows = append(out.rows, row{locales.RulePreviewFile(), res.BeforeTrackFile, res.AfterTrackFile})
		}
		if res.CollisionFolder != "" {
			out.rows = append(out.rows, row{locales.RulePreviewCollision(), "", res.CollisionFolder})
		}
		for _, k := range res.ChangedTags {
			out.rows = append(out.rows, row{k, res.BeforeTags[k], res.AfterTags[k]})
		}
		return out
	}, func(a, b preview) bool {
		if a.bundle != b.bundle || a.customSample != b.customSample || a.summary != b.summary || a.match != b.match || a.unmatched != b.unmatched || !slices.Equal(a.rows, b.rows) || !slices.Equal(a.tests, b.tests) {
			return false
		}
		if len(a.bundleRules) != len(b.bundleRules) {
			return false
		}
		for i := range a.bundleRules {
			if a.bundleRules[i].name != b.bundleRules[i].name || a.bundleRules[i].status != b.bundleRules[i].status || a.bundleRules[i].failed != b.bundleRules[i].failed || a.bundleRules[i].hasAll != b.bundleRules[i].hasAll || !slices.Equal(a.bundleRules[i].tests, b.bundleRules[i].tests) {
				return false
			}
		}
		return true
	})
	renderSamplePicker := func() {
		type sampleKey struct {
			count  int
			bundle bool
		}
		ui.DynamicOn(func() sampleKey {
			_ = a.sig.revRuleForm.Get()
			return sampleKey{count: len(d.samples), bundle: validate().result.Kind == "bundle"}
		}, func(sk sampleKey) {
			if sk.bundle || sk.count == 0 {
				return
			}
			options := make([]string, 0, sk.count+1)
			options = append(options, "")
			for i := range sk.count {
				options = append(options, strconv.Itoa(i))
			}
			cur := ""
			if d.sampleIdx >= 0 && d.sampleIdx < sk.count {
				cur = strconv.Itoa(d.sampleIdx)
			}
			ruleSelect("rule-preview-sample", locales.RulePreviewSample(), cur, options, func(v string) string {
				if v == "" {
					return locales.RuleSampleDefault()
				}
				if idx, err := strconv.Atoi(v); err == nil && idx >= 0 && idx < len(d.samples) {
					return d.samples[idx].Label
				}
				return locales.RuleSampleDefault()
			}, func(v string) {
				if v == "" {
					d.sampleIdx = -1
				} else if idx, err := strconv.Atoi(v); err == nil && idx >= 0 && idx < len(d.samples) {
					d.sampleIdx = idx
				}
				a.Sync()
			}).Style(style.Width(style.Fill), style.NoShrink(true))
		})
	}
	pane := ui.Column().Style(style.NoShrink(true), style.BorderColor(adaptiveInk.Line), style.Gap(10))
	if split {
		pane.Style(style.Padding(6, 0, 0, 18), style.BorderWidth(0, 0, 0, 1), style.Width(388))
	} else {
		pane.Style(style.Padding(10, 0, 0, 0), style.BorderWidth(1, 0, 0, 0), style.Dynamic(func() style.Attr {
			return style.Height(uikit.Pick[float32](a.isDesktop(), 138, 156))
		}))
	}
	pane.Children(func() {
		ui.Row().Style(style.Gap(12), style.MinHeight(28), style.Align(style.Center)).Children(func() {
			uikit.Label(locales.RulePreviewHeading())
			ui.Box().Style(style.Grow(1))
			ui.Show(func() bool { return validate().result.Kind != "bundle" }, func() {
				scope := ui.NewSignal(uikit.Pick(d.allRules, 1, 0))
				toggle := uikit.SettingsSegments("rule-preview-scope", scope, []string{locales.RuleCurrent(), locales.RuleCombined()})
				toggle.OnChange(func() { d.allRules = scope.Peek() == 1; a.Sync() })
			})
		})
		if split {
			renderSamplePicker()
		}
		dialogScroll("rule-preview-scroll", style.MinHeight(0), style.Shrink(1), style.Grow(1)).Children(func() {
			ui.Column().Style(style.Gap(13)).Children(func() {
				if !split {
					renderSamplePicker()
				}
				ui.Dynamic(func() {
					s := result.Get()
					ui.Row().Style(style.Height(28), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Text(s.summary.status).Tooltip(s.summary.status).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(uikit.Pick(s.summary.failed, adaptiveInk.Bad, adaptiveInk.Fg)), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.Grow(1))
						if s.summary.detail != "" {
							button(buttonPlain, uikit.Pick(s.summary.invalid, locales.RuleCopyError(), locales.RuleCopyDiff()), nil).OnClick(func() {
								source := d.draft().Document().JSON()
								if d.jsonMode {
									source = d.text.Peek()
								}
								a.copyRuleText(outputrule.FormatFixPrompt(locales.Current(), source, s.summary.detail))
							})
						} else if s.match != "" {
							uikit.MetaText(s.match, 12)
						}
					})
					if s.bundle {
						if s.summary.detail != "" {
							ui.Text(s.summary.detail).Tooltip(s.summary.detail).Style(style.FontSize(12), style.Font(MonoFont), style.TextColor(adaptiveInk.Bad))
						}
						ui.Column().Style(style.Gap(10)).Children(func() {
							for _, br := range s.bundleRules {
								ui.Column().Style(style.Gap(4)).Children(func() {
									ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
										ui.Text(br.name).Tooltip(br.name).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(adaptiveInk.Fg), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.Shrink(1))
										statusColor := adaptiveInk.Muted
										if br.failed {
											statusColor = adaptiveInk.Bad
										} else if br.hasAll {
											statusColor = adaptiveInk.OK
										}
										ui.Text(br.status).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(statusColor), style.SingleLine(true), style.NoShrink(true))
									})
									if len(br.tests) > 0 {
										ui.Column().Style(style.Gap(4), style.Padding(0, 0, 0, 10)).Children(func() {
											for _, tc := range br.tests {
												ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
													ui.Icon(uikit.Pick(tc.passed, icCheck, icWarn)).Style(style.NoShrink(true), style.FontSize(13), style.TextColor(uikit.Pick(tc.passed, adaptiveInk.OK, adaptiveInk.Bad)))
													ui.Text(tc.name).Tooltip(tc.name).Style(style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.FontSize(12), style.TextColor(adaptiveInk.Fg))
												})
											}
										})
									}
								})
							}
						})
						if len(s.tests) > 0 {
							ui.Column().Style(style.Gap(5)).Children(func() {
								ui.Text(locales.RuleBundleChainTests()).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(adaptiveInk.Muted), style.SingleLine(true))
								for _, tc := range s.tests {
									ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
										ui.Icon(uikit.Pick(tc.passed, icCheck, icWarn)).Style(style.NoShrink(true), style.FontSize(13), style.TextColor(uikit.Pick(tc.passed, adaptiveInk.OK, adaptiveInk.Bad)))
										ui.Text(tc.name).Tooltip(tc.name).Style(style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.FontSize(12), style.TextColor(adaptiveInk.Fg))
									})
								}
							})
						}
						return
					}
					if len(s.tests) > 0 {
						ui.Column().Style(style.Gap(5)).Children(func() {
							for _, tc := range s.tests {
								ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
									ui.Icon(uikit.Pick(tc.passed, icCheck, icWarn)).Style(style.NoShrink(true), style.FontSize(13), style.TextColor(uikit.Pick(tc.passed, adaptiveInk.OK, adaptiveInk.Bad)))
									ui.Text(tc.name).Tooltip(tc.name).Style(style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.FontSize(12), style.TextColor(adaptiveInk.Fg))
								})
							}
						})
					}
					if s.summary.detail != "" {
						ui.Text(s.summary.detail).Tooltip(s.summary.detail).Style(style.FontSize(12), style.Font(MonoFont), style.TextColor(adaptiveInk.Bad))
					}
					if s.summary.invalid || validate().empty {
						return
					}
					if len(s.rows) == 0 {
						if !s.unmatched {
							uikit.MetaText(uikit.Pick(s.customSample, locales.RulePreviewNoChangeTrack(), locales.RulePreviewNoChange()), 12)
						}
						return
					}
					for _, r := range s.rows {
						ui.Column().Style(style.Gap(3)).Children(func() {
							ui.Text(r.key).Tooltip(r.key).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(adaptiveInk.Fg), style.SingleLine(true), style.Ellipsis("…"))
							if r.before != "" {
								uikit.Mono(r.before, 11.5).Tooltip(r.before).Style(style.TextColor(adaptiveInk.Muted), style.SingleLine(false), style.MaxLines(3), style.Ellipsis("…"))
							}
							after := r.after
							if after == "" {
								after = "—"
							}
							uikit.Mono(after, 12).Tooltip(after).Style(style.TextColor(adaptiveInk.Fg), style.SingleLine(false), style.MaxLines(3), style.Ellipsis("…"))
						})
					}
				})
			})
		})
	})
}

func (a *App) syncRuleConflict(d *ruleSheet) bool {
	if d == nil || d.editing == "" || d.busy || d.baseJSON == "" || a.Store == nil || a.Store.Server.Rules == nil {
		return false
	}
	prevKind, prevSeen, prevAck := d.conflictKind, d.seenRemoteJSON, d.conflictAck
	cur, ok := a.ruleByID(d.editing)
	if !ok {
		d.conflictKind = "deleted"
		if prevKind != "deleted" {
			d.conflictAck = false
		}
		d.seenRemoteJSON = ""
	} else if curJSON := cur.Document().JSON(); curJSON != d.baseJSON {
		d.conflictKind = "changed"
		if curJSON != d.seenRemoteJSON {
			d.seenRemoteJSON = curJSON
			d.conflictAck = false
		}
	} else {
		d.conflictKind = ""
		d.seenRemoteJSON = ""
		d.conflictAck = false
	}
	return d.conflictKind != prevKind || d.seenRemoteJSON != prevSeen || d.conflictAck != prevAck
}

func (a *App) saveRule(d *ruleSheet) {
	if d.busy {
		return
	}
	if d.editing != "" {
		a.syncRuleConflict(d)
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
	check, err := d.check()
	if err != nil {
		rawJSON := ""
		if d.jsonMode {
			rawJSON = d.text.Peek()
		}
		d.err, d.lastFieldErrs = localizeRuleError(err, rawJSON)
		a.Sync()
		return
	}
	if check.Kind == "bundle" {
		if d.editing != "" {
			d.err = locales.RuleBundleEditBlocked()
			a.Sync()
			return
		}
		if check.ErrorText() != "" {
			d.err = locales.RuleTestsFailed()
			a.Sync()
			return
		}
		if a.Store == nil || a.Store.Client() == nil {
			d.err = locales.StoreNotConnected()
			a.Sync()
			return
		}
		sheet := d
		d.saveSeq++
		seq := d.saveSeq
		connGen := a.Store.ConnGen()
		d.saveConnGen = connGen
		d.busy, d.since, d.err = true, time.Now(), ""
		a.Sync()
		a.Store.ImportRules(d.text.Peek(), func(added []client.Rule, reason string) {
			if a.ruleAsk != sheet || sheet.saveSeq != seq || a.Store == nil || a.Store.ConnGen() != connGen {
				return
			}
			sheet.busy = false
			sheet.saveConnGen = 0
			if reason == store.ErrSaveSuperseded {
				a.Sync()
				return
			}
			if reason != "" {
				sheet.err = reason
				a.Sync()
				return
			}
			sheet.open = false
			a.ruleAsk = nil
			a.sig.ruleOpen.Set(false)
			a.Store.RuleNotice(locales.RuleImportedCount(len(added)), false)
			a.Sync()
		})
		return
	}
	if len(check.Results) > 0 && !check.Verified {
		d.err = locales.RuleTestsFailed()
		a.Sync()
		return
	}
	if a.Store == nil || a.Store.Client() == nil {
		d.err = locales.StoreNotConnected()
		a.Sync()
		return
	}
	id := d.editing
	if id == "" {
		id = a.freeRuleID(d.seed)
	}
	text := check.Document.JSON()
	w := client.RuleWrite{Document: &text, CreateOnly: d.editing == "", Enabled: d.copyEnabled}
	sheet := d
	d.saveSeq++
	seq := d.saveSeq
	connGen := a.Store.ConnGen()
	d.saveConnGen = connGen
	d.busy, d.since, d.err = true, time.Now(), ""
	a.Sync()

	commitPut := func() {
		a.Store.PutRule(id, w, func(reason string) {
			if a.ruleAsk != sheet || sheet.saveSeq != seq || a.Store == nil || a.Store.ConnGen() != connGen {
				return
			}
			sheet.busy = false
			sheet.saveConnGen = 0
			if reason == store.ErrSaveSuperseded {
				a.Sync()
				return
			}
			if reason != "" {
				sheet.err = reason
				a.Sync()
				return
			}
			sheet.open = false
			a.ruleAsk = nil
			a.sig.ruleOpen.Set(false)
			a.Sync()
		})
	}

	// Pre-save authoritative check when editing an existing rule so delayed or
	// blocked SSE events cannot let stale editors silently overwrite or
	// resurrect a rule modified/deleted externally.
	if sheet.editing != "" && sheet.baseJSON != "" {
		a.Store.FetchRulesNow(func(_ *client.Rules, fetchErr string) {
			if a.ruleAsk != sheet || sheet.saveSeq != seq || a.Store == nil || a.Store.ConnGen() != connGen {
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
			a.syncRuleConflict(sheet)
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
			sheet.busy = true
			commitPut()
		})
		return
	}
	commitPut()
}

func multiChoiceHas(raw, token string) bool {
	for _, part := range strings.Split(raw, ",") {
		if strings.TrimSpace(part) == token {
			return true
		}
	}
	return false
}

func multiChoiceToggle(raw string, order []string, token string) string {
	have := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		if v := strings.TrimSpace(part); v != "" {
			have[v] = true
		}
	}
	if have[token] {
		delete(have, token)
	} else {
		have[token] = true
	}
	var out []string
	for _, c := range order {
		if have[c] {
			out = append(out, c)
		}
	}
	return strings.Join(out, ",")
}
