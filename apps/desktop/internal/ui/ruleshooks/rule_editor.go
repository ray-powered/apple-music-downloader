package ruleshooks

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/outputrule"
)

func RuleConditionLabel(key string) string {
	switch key {
	case "album":
		return locales.RuleAlbumTitle()
	case "title":
		return locales.RuleTrackTitle()
	case "artist":
		return locales.RuleFieldArtist()
	case "album_artist":
		return locales.RuleFieldAlbumArtist()
	case "genre":
		return locales.RuleGenre()
	case "genres":
		return locales.RuleGenres()
	case "audio_traits":
		return locales.RuleAudioTraits()
	case "release_date":
		return locales.RuleDate()
	case "release_year":
		return locales.RuleYear()
	case "album_id":
		return locales.RuleAlbumID()
	case "artist_count":
		return locales.RuleArtistCount()
	case "album_artist_count":
		return locales.RuleAlbumArtistCount()
	case "is_compilation":
		return locales.RuleCompilation()
	case "album_track_count":
		return locales.RuleAlbumTrackCount()
	case "content_rating":
		return locales.RuleContentRating()
	case "apple_digital_master":
		return "Apple Digital Master"
	case "has_lyrics":
		return locales.RuleHasLyrics()
	case "track_number":
		return locales.RuleTrackNumber()
	case "track_count":
		return locales.RuleTrackCount()
	case "disc_number":
		return locales.RuleDiscNumber()
	case "disc_count":
		return locales.RuleDiscCount()
	case "codec":
		return locales.RuleCodec()
	case "quality":
		return locales.RuleQuality()
	case "alac_status":
		return locales.RuleALACStatus()
	case "alac_broken":
		return "ALACBROKEN"
	case "bad_frames":
		return locales.RuleBadFrames()
	case "bit_depth":
		return locales.RuleBitDepth()
	case "sample_rate":
		return locales.RuleRate()
	case "label":
		return locales.RuleLabel()
	case "composer":
		return locales.RuleComposer()
	case "eq":
		return locales.RuleOpEqual()
	case "ne":
		return locales.RuleOpNotEqual()
	case "in":
		return locales.RuleOpIn()
	case "not_in":
		return locales.RuleOpNotIn()
	case "contains":
		return locales.RuleOpContains()
	case "prefix":
		return locales.RuleOpPrefix()
	case "suffix":
		return locales.RuleOpSuffix()
	case "regex":
		return locales.RuleModeRegex()
	case "empty":
		return locales.RuleOpEmpty()
	case "not_empty":
		return locales.RuleOpNotEmpty()
	case "gt":
		return locales.RuleOpGreater()
	case "ge":
		return locales.RuleOpGreaterEqual()
	case "lt":
		return locales.RuleOpLess()
	case "le":
		return locales.RuleOpLessEqual()
	}
	return strings.ToUpper(key)
}

var (
	ruleBoolOps   = []string{"not_empty", "empty", "eq"}
	ruleListOps   = []string{"in", "not_in", "not_empty", "empty"}
	ruleNumberOps = []string{"eq", "ne", "gt", "ge", "lt", "le", "in", "not_in", "empty", "not_empty"}
	ruleStringOps = []string{"eq", "ne", "contains", "prefix", "suffix", "regex", "in", "not_in", "empty", "not_empty"}
)

func ruleConditionOpsForField(field string) []string {
	switch outputrule.ConditionFieldTypes[field] {
	case "bool":
		return ruleBoolOps
	case "list":
		return ruleListOps
	case "number":
		return ruleNumberOps
	default:
		return ruleStringOps
	}
}

func isNoValueConditionOp(op string) bool {
	return op == "empty" || op == "not_empty"
}

func isListConditionOp(op string) bool {
	return op == "in" || op == "not_in"
}

func parseConditionValues(raw string) []string {
	if raw == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(raw, ";") {
		if s := strings.TrimSpace(part); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func hasLossyConditionValues(values []string) bool {
	for _, v := range values {
		if strings.Contains(v, ";") || strings.TrimSpace(v) != v {
			return true
		}
	}
	return false
}

func formatConditionValues(values []string) string {
	var out []string
	for _, v := range values {
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return strings.Join(out, "; ")
}

func syncConditionForOp(c *outputrule.Condition, listText *string, listDirty *bool, prevType, prevOp, nextType string) {
	switch {
	case isNoValueConditionOp(c.Op):
		c.Value = ""
		c.Values = nil
		*listText = ""
		*listDirty = false
	case nextType == "bool" && c.Op == "eq":
		c.Value = "true"
		c.Values = nil
		*listText = ""
		*listDirty = false
	case isListConditionOp(c.Op):
		c.Value = ""
		if !isListConditionOp(prevOp) || prevType == "bool" {
			c.Values = nil
			*listText = ""
			*listDirty = false
		}
	default:
		c.Values = nil
		*listText = ""
		*listDirty = false
		if isListConditionOp(prevOp) || prevType == "bool" {
			c.Value = ""
		}
	}
}

// Editing text and updating the preview must preserve focus, selection and
// scroll position. Rebuild the lists only on structural edits.
func (a View) ruleForm(d *RuleSheet) {
	ui.Column().Style(style.Gap(12)).Children(func() {
		ui.Row().Style(style.Gap(10), style.Dynamic(func() style.Attr {
			if a.IsPhone() {
				return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch), style.Gap(6))
			}
			return style.Of(style.Direction(style.Horizontal), style.Align(style.Center))
		})).Children(func() {
			ruleFieldTitle(locales.RuleName())
			in := uikit.FieldLabeled("rule-name", locales.RuleName(), d.NameSig, locales.RuleName(), false)
			if d.focusFirst {
				d.focusFirst = false
				in.AutoFocus(ui.FocusOptions{PreventScroll: true})
			}
			in.OnChange(func() { d.Name = d.NameSig.Peek(); a.ruleFormChanged(d) })
		})
		ui.DynamicOn(func() int { _ = a.RevRuleForm().Get(); return d.layout }, func(_ int) {
			a.ruleConditions(d)
			a.ruleActions(d)
		})
	})
}

func (a View) ruleFormChanged(d *RuleSheet) {
	d.Err, d.notice = "", ""
	a.Sync()
}

func ruleFieldTitle(text string) {
	ui.Text(text).Style(
		style.Dynamic(func() style.Attr {
			if uikit.PhoneLayout() {
				return style.Of(style.Width(style.Auto))
			}
			return style.Of(style.Width(124), style.NoShrink(true))
		}),
		style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"),
	)
}

func (a View) ruleSection(title string, build func()) {
	ui.Row().Style(
		style.Gap(8), style.Align(style.Center), style.BorderWidth(1, 0, 0, 0), style.BorderColor(uitheme.AdaptiveInk.Line), style.Padding(8, 0, 0, 0),
		style.Dynamic(func() style.Attr {
			if a.IsDesktop() {
				return style.Height(40)
			}
			return style.Of(style.MinHeight(40), style.AlignContent(style.Center), style.Wrap(true))
		}),
	).Children(func() {
		ui.Text(title).Style(style.FontSize(13), style.FontWeight(650), style.Grow(1))
		build()
	})
}

func (a View) ruleConditions(d *RuleSheet) {
	d.ensureState()
	a.ruleSection(locales.RuleConditions(), func() {
		if len(d.Conditions) == 0 {
			uikit.MetaText(locales.RuleAlways(), 12)
		}
		if len(d.Conditions) > 1 {
			match := ui.NewSignal(uikit.Pick(d.match == "any", 1, 0))
			selector, _ := uikit.Segmented("rule-match", match, []string{locales.RuleAll(), locales.RuleAny()}, nil)
			selector.OnChange(func() { d.match = uikit.Pick(match.Peek() == 1, "any", "all"); a.ruleFormChanged(d) })
		}
		uikit.Button(uikit.ButtonPlain, locales.RuleAddCondition(), uitheme.IcPlus).Key("rule-add-condition").OnClick(func() {
			d.Conditions = append(d.Conditions, outputrule.Condition{Field: "album", Op: "contains"})
			d.CondListText = append(d.CondListText, "")
			d.condListDirty = append(d.condListDirty, false)
			a.rebuildRule(d)
		})
	})
	for i := range d.Conditions {
		c := &d.Conditions[i]
		key := fmt.Sprintf("rule-condition-%d", i)
		fieldType := outputrule.ConditionFieldTypes[c.Field]
		allowedOps := ruleConditionOpsForField(c.Field)
		ops := allowedOps
		if c.Op != "" && !slices.Contains(ops, c.Op) {
			ops = append(slices.Clone(allowedOps), c.Op)
		}
		renderFieldSel := func(full bool) ui.Element {
			el := ruleSelect(key+"-field", locales.RuleFieldTargetField(), c.Field, outputrule.ConditionFields, RuleConditionLabel, func(v string) {
				prevType := outputrule.ConditionFieldTypes[c.Field]
				nextType := outputrule.ConditionFieldTypes[v]
				prevOp := c.Op
				nextAllowed := ruleConditionOpsForField(v)
				c.Field = v
				if !slices.Contains(nextAllowed, c.Op) {
					c.Op = nextAllowed[0]
				}
				syncConditionForOp(c, &d.CondListText[i], &d.condListDirty[i], prevType, prevOp, nextType)
				a.rebuildRule(d)
			})
			if full {
				el.Style(style.Width(style.Fill), style.MinWidth(0))
			} else {
				el.Style(style.Width(205), style.NoShrink(true))
			}
			return el
		}
		renderOpSel := func(full bool) ui.Element {
			el := ruleSelect(key+"-op", locales.RuleFieldMatchMode(), c.Op, ops, RuleConditionLabel, func(v string) {
				prevOp := c.Op
				c.Op = v
				syncConditionForOp(c, &d.CondListText[i], &d.condListDirty[i], fieldType, prevOp, fieldType)
				a.rebuildRule(d)
			})
			if full {
				el.Style(style.Grow(1), style.MinWidth(0))
			} else {
				el.Style(style.Width(152), style.NoShrink(true))
			}
			return el
		}
		renderVal := func() {
			switch {
			case isNoValueConditionOp(c.Op):
				ui.Box().Style(style.Grow(1))
			case fieldType == "bool" && c.Op == "eq":
				c.Value = "true"
				c.Values = nil
				val := ui.NewSignal("true")
				box, in := uikit.FieldBox(key+"-value", val, locales.RuleFieldValue(), true)
				box.Style(style.Shrink(1), style.MinWidth(0))
				in.ReadOnly(true)
				in.Style(style.TextColor(uitheme.AdaptiveInk.Muted))
			case isListConditionOp(c.Op):
				lossy := !d.condListDirty[i] && hasLossyConditionValues(c.Values)
				val := ui.NewSignal(d.CondListText[i])
				box, in := uikit.FieldBoxLabeled(key+"-value", locales.RuleFieldValue(), val, "Pop; J-Pop", true)
				errKey := fmt.Sprintf("cond:%d:value", i)
				box.Style(style.Shrink(1), style.MinWidth(0), style.When(func() bool {
					_ = a.RevRuleForm().Get()
					return d.lastFieldErrs[errKey] != ""
				}, style.BorderColor(uitheme.AdaptiveInk.Bad)))
				if lossy {
					in.ReadOnly(true)
					in.Style(style.TextColor(uitheme.AdaptiveInk.Muted))
					box.Tooltip(locales.RuleListJSONOnly())
				} else {
					in.OnChange(func() {
						raw := val.Peek()
						d.CondListText[i] = raw
						d.condListDirty[i] = true
						c.Values = parseConditionValues(raw)
						c.Value = ""
						a.ruleFormChanged(d)
					})
				}
			default:
				val := ui.NewSignal(c.Value)
				box, in := uikit.FieldBox(key+"-value", val, locales.RuleFieldValue(), true)
				errKey := fmt.Sprintf("cond:%d:value", i)
				box.Style(style.Shrink(1), style.MinWidth(0), style.When(func() bool {
					_ = a.RevRuleForm().Get()
					return d.lastFieldErrs[errKey] != ""
				}, style.BorderColor(uitheme.AdaptiveInk.Bad)))
				in.OnChange(func() {
					c.Value = val.Peek()
					c.Values = nil
					a.ruleFormChanged(d)
				})
			}
		}
		renderRemove := func() {
			ruleIcon(key+"-remove", fmt.Sprintf("%s · %s %d", locales.ActionRemove(), locales.RuleConditions(), i+1), uitheme.IcMinus, false, func() {
				d.Conditions = slices.Delete(d.Conditions, i, i+1)
				d.CondListText = slices.Delete(d.CondListText, i, i+1)
				d.condListDirty = slices.Delete(d.condListDirty, i, i+1)
				a.rebuildRule(d)
			})
		}
		ui.DynamicOn(a.IsPhone, func(phone bool) {
			if phone {
				uikit.InsetWell(key, style.Width(style.Fill), style.Padding(8), style.Gap(8), style.Background(uitheme.AdaptiveInk.Raise2), style.BorderWidth(1), style.BorderColor(uitheme.AdaptiveInk.Line)).Children(func() {
					renderFieldSel(true)
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						renderOpSel(true)
						renderRemove()
					})
					if !isNoValueConditionOp(c.Op) {
						renderVal()
					}
				})
				return
			}
			ui.Row().Key(key).Style(style.Align(style.Center), style.Gap(8)).Children(func() {
				renderFieldSel(false)
				renderOpSel(false)
				renderVal()
				renderRemove()
			})
		})
	}
}

func ruleIcon(key, title string, ic *ui.SVG, disabled bool, fn func()) {
	ui.ButtonBase().Key(key).Label(title).Tooltip(title).Disabled(disabled).Style(
		style.Dynamic(func() style.Attr {
			if uikit.PhoneLayout() {
				return style.Of(style.Width(32), style.Height(32))
			}
			return style.Of(style.Width(26), style.Height(26))
		}),
		style.Radius(uitheme.RadiusControl),
		style.Align(style.Center), style.Justify(style.Center),
		style.Cursor(uikit.Pick(disabled, style.CursorDefault, style.CursorPointer)),
		style.Opacity(uikit.Pick[float32](disabled, 0.3, 1)), style.Hover(style.Background(uitheme.AdaptiveInk.Track)),
	).OnClick(fn).Children(func() { ui.Icon(ic).Style(style.FontSize(13), style.TextColor(uitheme.AdaptiveInk.Muted)) })
}

func (a View) ruleActions(d *RuleSheet) {
	d.ensureState()
	a.ruleSection(locales.RuleActions(), func() {
		uikit.Button(uikit.ButtonPlain, locales.RuleAddAction(), uitheme.IcPlus).Key("rule-add-action").PopoverMenuButton(func(m *ui.Menu) {
			tagsOnly := slices.ContainsFunc(d.Conditions, func(c outputrule.Condition) bool { return !outputrule.IsOutputField(c.Field) })
			track := slices.ContainsFunc(d.Conditions, func(c outputrule.Condition) bool { return slices.Contains(outputrule.TrackFields, c.Field) })
			for _, p := range a.ruleCatalogList() {
				m.Item(ruleProcessorLabel(p.ID, p.Name)).OnClick(func() {
					initial := map[string]string{}
					if tagsOnly && p.Stage == string(outputrule.StageTarget) {
						initial["field"] = outputrule.FieldTag
					}
					fillRuleDefaults(p, initial)
					act := outputrule.Action{Processor: p.ID, Params: initial}
					if track && act.AffectsAlbumFolder() {
						if act.Processor == outputrule.ProcessorJoin {
							act.Params["targets"] = "artist"
						} else {
							act.Params["apply_to"] = outputrule.ApplyTags
						}
					}
					meta := ruleActionState{}
					if p.HasEntries {
						meta.Entries = []RuleMapEntry{{}}
					}
					d.Actions = append(d.Actions, act)
					d.ActionMeta = append(d.ActionMeta, meta)
					a.orderRuleActions(d)
				})
			}
		}, ui.PopoverMenuButtonOptions{Placement: ui.Placement{Align: style.End}})
	})
	for i, act := range d.Actions {
		p, _ := a.findRuleProcessor(act.Processor)
		title := ruleProcessorLabel(act.Processor, p.Name)
		key := fmt.Sprintf("rule-action-%d-%s", i, act.Processor)
		ui.Column().Key(key).Style(style.Gap(8)).Children(func() {
			ui.Row().Style(style.Gap(5), style.Height(26), style.Align(style.Center)).Children(func() {
				ui.Text(fmt.Sprintf("%d. %s", i+1, title)).Style(style.FontSize(13), style.FontWeight(600), style.Grow(1))
				if len(d.Actions) > 1 {
					move := func(delta int, ic *ui.SVG, aria string) {
						j := i + delta
						blocked := j < 0 || j >= len(d.Actions) || d.Actions[j].IsTag() != act.IsTag()
						ruleIcon(fmt.Sprintf("%s-move-%d", key, delta), aria, ic, blocked, func() {
							if !blocked {
								d.Actions[i], d.Actions[j] = d.Actions[j], d.Actions[i]
								d.ActionMeta[i], d.ActionMeta[j] = d.ActionMeta[j], d.ActionMeta[i]
								a.rebuildRule(d)
							}
						})
					}
					move(-1, uitheme.IcChevronUp, locales.RuleMoveUp(title))
					move(1, uitheme.IcChevron, locales.RuleMoveDown(title))
				}
				ruleIcon(key+"-remove", locales.ActionRemove()+" · "+title, uitheme.IcMinus, false, func() {
					d.Actions = slices.Delete(d.Actions, i, i+1)
					d.ActionMeta = slices.Delete(d.ActionMeta, i, i+1)
					a.rebuildRule(d)
				})
			})
			for _, f := range p.Fields {
				if act.Processor == outputrule.ProcessorJoin && (f.Key == "max_items" || f.Key == "overflow") {
					if !d.joinLimitExpanded(i) {
						continue
					}
				}
				build := func() { a.ruleActionField(d, i, key, p, f, act.Params) }
				if f.ShowWhen == nil {
					build()
					continue
				}
				ui.Show(func() bool {
					_ = a.RevRuleForm().Get()
					return f.ShowWhen.Visible(act.Params)
				}, build)
			}
			if p.HasEntries {
				a.ruleMapEntries(d, i, key)
			}
		})
	}
}

func (a View) ruleMapEntries(d *RuleSheet, index int, prefix string) {
	rows := d.ActionMeta[index].Entries
	if len(rows) == 0 {
		rows = []RuleMapEntry{{}}
		d.ActionMeta[index].Entries = rows
	}
	syncEntries := func() {
		d.Actions[index].Entries = serializeMapEntries(d.ActionMeta[index].Entries)
	}
	ui.Row().Key(prefix+"-entries").Style(style.Gap(10), style.Dynamic(func() style.Attr {
		if a.IsPhone() {
			return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch), style.Gap(6))
		}
		return style.Of(style.Direction(style.Horizontal), style.Align(style.Start))
	})).Children(func() {
		ui.Box().Style(style.Dynamic(func() style.Attr {
			if a.IsPhone() {
				return style.Of()
			}
			return style.Of(style.Padding(8, 0, 0, 0), style.NoShrink(true))
		})).Children(func() {
			ruleFieldTitle(ruleFieldLabel("entries", "Entries"))
		})
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(8)).Children(func() {
			for j := range rows {
				rowKey := fmt.Sprintf("%s-entry-%d", prefix, j)
				renderFrom := func() {
					fromSig := ui.NewSignal(rows[j].From)
					fromBox, fromIn := uikit.FieldBox(rowKey+"-from", fromSig, locales.RuleEntryFrom(), true)
					fromBox.Style(style.Shrink(1), style.MinWidth(0))
					fromIn.OnChange(func() {
						d.ActionMeta[index].Entries[j].From = fromSig.Peek()
						syncEntries()
						a.ruleFormChanged(d)
					})
				}
				renderTo := func() {
					toSig := ui.NewSignal(rows[j].To)
					toBox, toIn := uikit.FieldBox(rowKey+"-to", toSig, locales.RuleEntryTo(), true)
					toBox.Style(style.Shrink(1), style.MinWidth(0))
					toIn.OnChange(func() {
						d.ActionMeta[index].Entries[j].To = toSig.Peek()
						syncEntries()
						a.ruleFormChanged(d)
					})
				}
				disabled := len(rows) == 1 && rows[j].From == "" && rows[j].To == ""
				renderRemove := func() {
					ruleIcon(rowKey+"-remove", fmt.Sprintf("%s · %s %d", locales.ActionRemove(), locales.RuleFieldEntries(), j+1), uitheme.IcMinus, disabled, func() {
						if disabled {
							return
						}
						next := slices.Delete(d.ActionMeta[index].Entries, j, j+1)
						if len(next) == 0 {
							next = []RuleMapEntry{{}}
						}
						d.ActionMeta[index].Entries = next
						syncEntries()
						a.rebuildRule(d)
					})
				}
				ui.DynamicOn(a.IsPhone, func(phone bool) {
					if phone {
						uikit.InsetWell(rowKey, style.Width(style.Fill), style.Padding(8), style.Gap(6), style.Background(uitheme.AdaptiveInk.Raise2), style.BorderWidth(1), style.BorderColor(uitheme.AdaptiveInk.Line)).Children(func() {
							renderFrom()
							ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
								renderTo()
								renderRemove()
							})
						})
						return
					}
					ui.Row().Key(rowKey).Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						renderFrom()
						renderTo()
						renderRemove()
					})
				})
			}
			ui.Row().Style(style.Align(style.Center)).Children(func() {
				uikit.Button(uikit.ButtonPlain, locales.RuleAddEntry(), uitheme.IcPlus).Key(prefix + "-add-entry").OnClick(func() {
					d.ActionMeta[index].Entries = append(d.ActionMeta[index].Entries, RuleMapEntry{})
					a.rebuildRule(d)
				})
			})
		})
	})
}

// Keep relative order within each stage, including when a user switches
// between an output field and a final tag halfway through a rule.
func (a View) orderRuleActions(d *RuleSheet) {
	d.ensureState()
	type actionPair struct {
		act  outputrule.Action
		meta ruleActionState
	}
	pairs := make([]actionPair, len(d.Actions))
	for i := range d.Actions {
		pairs[i] = actionPair{act: d.Actions[i], meta: d.ActionMeta[i]}
	}
	slices.SortStableFunc(pairs, func(left, right actionPair) int {
		if left.act.IsTag() == right.act.IsTag() {
			return 0
		}
		if left.act.IsTag() {
			return 1
		}
		return -1
	})
	for i, p := range pairs {
		d.Actions[i] = p.act
		d.ActionMeta[i] = p.meta
	}
	a.rebuildRule(d)
}

func (a View) ruleActionField(d *RuleSheet, index int, prefix string, p client.RuleProcessor, f client.RuleField, params map[string]string) {
	key := prefix + "-" + f.Key
	title := ruleFieldLabel(f.Key, f.Label)
	update := func(v string) {
		wasTag := d.Actions[index].IsTag()
		params[f.Key] = v
		if f.Key == "field" {
			fillRuleDefaults(p, params)
			// Only a change of stage can move a step or change its neighbours' controls.
			if len(d.Actions) > 1 && d.Actions[index].IsTag() != wasTag {
				a.orderRuleActions(d)
				return
			}
		}
		a.ruleFormChanged(d)
	}
	row := ui.Row().Key(key+"-row").Style(style.Gap(10), style.Dynamic(func() style.Attr {
		if a.IsPhone() {
			return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch), style.Gap(6))
		}
		return style.Of(style.Direction(style.Horizontal), style.Align(style.Center))
	}))
	if f.ShowWhen != nil {
		if f.Key == "mode" || f.Key == "on_empty" {
			row.Style(a.RevealMotion())
		} else {
			row.Style(style.MinHeight(32))
			if a.PageMotion() {
				c := ui.Current()
				row.Style(style.Dynamic(func() style.Attr {
					_ = a.RevTune().Get()
					if c.Preferences().ReduceMotion {
						return style.Attr{}
					}
					return a.ScaledAttr(uikit.StageBlurEnterFadeAttr, uikit.StageSwitchEnterTransition, uikit.FadeEnter, style.Exit(uikit.SearchExitBlur))
				}))
			}
		}
	}
	row.Children(func() {
		ruleFieldTitle(title)
		switch f.Type {
		case string(outputrule.FieldMultiChoice):
			ui.Row().Style(style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
				for _, tok := range f.Choices {
					ChoiceChip(key+"-"+tok, ruleChoiceLabel(f.Key, tok), func() bool {
						_ = a.RevRuleForm().Get()
						return multiChoiceHas(params[f.Key], tok)
					}, func() { update(multiChoiceToggle(params[f.Key], f.Choices, tok)) })
				}
			})
		case string(outputrule.FieldChoice):
			name := func(v string) string { return ruleChoiceLabel(f.Key, v) }
			if len(f.Choices) <= 4 {
				idx := ui.NewSignal(max(0, slices.Index(f.Choices, params[f.Key])))
				labels := make([]string, len(f.Choices))
				for i, ch := range f.Choices {
					labels[i] = name(ch)
				}
				// Finish the selection in one pass with the destination rows.
				track, _ := uikit.SegmentedWithMotion(key, idx, labels, labels, nil, nil, ui.Animation{Duration: uikit.SwitchIn.Duration, Ease: ui.EaseOut})
				track.OnChange(func() {
					if i := idx.Peek(); i >= 0 && i < len(f.Choices) {
						update(f.Choices[i])
					}
				})
			} else {
				ruleSelect(key, title, params[f.Key], f.Choices, name, update).Style(style.Grow(1), style.MinWidth(0))
			}
		default:
			v := ui.NewSignal(params[f.Key])
			errKey := fmt.Sprintf("action:%d:%s", index, f.Key)
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true), style.Grow(1), style.MinWidth(0)).Children(func() {
				box, in := uikit.FieldBoxLabeled(key, title, v, f.Placeholder, true)
				box.Style(style.MinWidth(120), style.Shrink(1), style.When(func() bool {
					_ = a.RevRuleForm().Get()
					return d.lastFieldErrs[errKey] != ""
				}, style.BorderColor(uitheme.AdaptiveInk.Bad)))
				in.OnChange(func() { update(v.Peek()) })
				if f.Key == "template" {
					ruleVariables(key, in, d.Actions[index])
				}
				if p.ID == outputrule.ProcessorJoin && f.Key == "separator" && !d.joinLimitExpanded(index) {
					uikit.Button(uikit.ButtonPlain, locales.RuleLimitItems(), nil).Key(prefix + "-limit-items").OnClick(func() {
						d.ActionMeta[index].joinExpanded = true
						a.rebuildRule(d)
					})
				}
			})
		}
	})
}

func ruleVariables(key string, in *ui.TextInputElement, action outputrule.Action) {
	uikit.Button(uikit.ButtonPlain, locales.FieldVariables(), uitheme.IcPlus).Key(key+"-insert").PopoverMenuButton(func(m *ui.Menu) {
		add := func(menu *ui.Menu, name string) {
			token := "{" + name + "}"
			menu.Item(token).OnClick(func() {
				start, end := in.TextSelection()
				in.ReplaceText(start, end, token)
				in.Focus()
			})
		}
		var extra []string
		for _, k := range outputrule.TemplateFields {
			if action.AffectsAlbumFolder() && slices.Contains(outputrule.TrackFields, strings.TrimSuffix(k, "_raw")) {
				continue
			}
			if !outputrule.IsOutputField(k) {
				if action.IsTag() {
					extra = append(extra, k)
				}
				continue
			}
			if strings.HasSuffix(k, "_raw") {
				extra = append(extra, k)
				continue
			}
			add(m, k)
		}
		m.Submenu(locales.ActionMoreActions(), func(sub *ui.Menu) {
			for _, k := range extra {
				add(sub, k)
			}
		})
	}, ui.PopoverMenuButtonOptions{Placement: ui.Placement{Align: style.End}})
}

func ruleSelect(key, title, value string, options []string, name func(string) string, change func(string)) ui.Element {
	v := ui.NewSignal(value)
	sel := ui.SelectBase(v)
	currentLabel := func() string { return name(v.Get()) }
	trigger := sel.Trigger.Key(key).Label(title).Style(
		style.Height(32), style.Padding(0, 10, 0, 10), style.Gap(8),
		style.Radius(uitheme.RadiusControl), style.Background(uitheme.AdaptiveInk.Raise2), style.BorderWidth(1),
		style.BorderColor(func() style.Color {
			if sel.Open() {
				return uitheme.AdaptiveInk.Accent
			}
			return uitheme.AdaptiveInk.Line2
		}),
		style.Align(style.Center), style.Justify(style.SpaceBetween), style.Cursor(style.CursorPointer))
	uikit.BindSelectA11y(trigger, title, sel.Open, currentLabel)
	trigger.Children(func() {
		ui.Text(currentLabel).Style(style.FontSize(12.5), style.SingleLine(true), style.Shrink(1), style.Ellipsis("…"))
		ui.Icon(uitheme.IcChevron).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted))
	})
	sel.Popup(func(panel ui.Element) {
		panel.Style(style.MinWidth(210), style.Padding(uitheme.PadControl), style.Gap(1), uikit.PopoverPanelFrame(uitheme.RadiusMenu))
		for _, o := range options {
			uikit.StyleSelectItem(sel.Item(o), name(o), func() bool { return v.Get() == o })
		}
	})
	trigger.OnChange(func() { change(v.Peek()) })
	return trigger
}
