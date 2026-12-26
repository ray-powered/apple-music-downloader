package ruleshooks

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/outputrule"
)

// Check and preview operate entirely on the current draft. A malformed JSON
// edit can never fall through to the last valid visual version.
func (d *RuleSheet) Check() (outputrule.TextCheckResult, error) {
	if d.JsonMode {
		return outputrule.CheckText(d.Text.Peek())
	}
	res, err := outputrule.Check(d.Draft().Document())
	if err != nil {
		return outputrule.TextCheckResult{}, err
	}
	doc := res.Document
	return outputrule.TextCheckResult{
		Kind:     "rule",
		Document: &doc,
		Verified: res.Verified,
		Results:  res.Results,
	}, nil
}

func (a View) ruleFeedback(d *RuleSheet, message string, err error) {
	if d == nil || d != a.Editors().RuleAsk {
		if err != nil {
			message = err.Error()
		}
		a.Store().RuleNotice(message, err != nil)
	} else {
		d.Err, d.notice = "", message
		if err != nil {
			d.Err = err.Error()
		}
	}
	a.Sync()
}

func (a View) copyRuleText(s string) {
	d := a.Editors().RuleAsk
	ui.Current().WriteClipboardThen(s, func(err error) { a.ruleFeedback(d, locales.ActionCopied(), err) })
}

func (a View) rulePromptButton() {
	uikit.Button(uikit.ButtonPlain, locales.RuleAICopy(), nil).Key("rule-ai").OnClick(func() {
		a.copyRuleText(outputrule.AgentPrompt(locales.Current()))
	})
}

func (a View) ruleShareMenu(m *ui.Menu, id string) {
	r, ok := a.RuleByID(id)
	if !ok {
		return
	}
	m.Item(locales.RuleDuplicate()).OnClick(func() {
		duplicate := r.Clone()
		duplicate.ID = ""
		suffix := " · " + locales.RuleCopySuffix()
		name := []rune(ruleDisplayName(duplicate.Name))
		duplicate.Name = string(name[:min(len(name), 80-utf8.RuneCountInString(suffix))]) + suffix
		a.OpenRuleEditor(&duplicate, "")
	})
	m.Separator()
	m.Item(locales.RuleCopyJSON()).OnClick(func() { a.copyRuleText(r.Document().JSON()) })
	m.Item(locales.RuleExport()).OnClick(func() {
		a.Actions().ExportRuleJSON("amdl-"+r.ID+".json", r.Document().JSON(), func(saved bool, err error) {
			if saved || err != nil {
				a.ruleFeedback(nil, locales.RuleExported(), err)
			}
		})
	})
}

func (a View) ruleModeButtons(d *RuleSheet) {
	mode := ui.NewSignal(uikit.Pick(d.JsonMode, 1, 0))
	control, _ := uikit.Segmented("rule-mode", mode, []string{locales.RuleVisual(), "JSON"}, nil)
	control.OnChange(func() {
		if d.Busy {
			mode.Set(uikit.Pick(d.JsonMode, 1, 0))
			return
		}
		if mode.Peek() == 1 {
			if dupErr := d.duplicateMapEntryError(); dupErr != "" {
				mode.Set(0)
				d.Err = dupErr
				a.Sync()
				return
			}
			d.Text.Set(d.Draft().Document().JSON())
			d.JsonMode = true
		} else {
			raw := d.Text.Peek()
			if (raw != "" || len(d.Actions) > 0) && raw != d.Draft().Document().JSON() {
				checked, err := outputrule.CheckText(raw)
				if err != nil {
					mode.Set(1)
					d.Err = locales.RuleFixJSON()
					a.Sync()
					return
				}
				if checked.Kind == "bundle" || checked.Document == nil {
					mode.Set(1)
					d.Err = locales.RuleBundleJSONOnly()
					a.Sync()
					return
				}
				d.load(checked.Document.Rule(d.Editing, true))
			}
			d.JsonMode = false
		}
		a.rebuildRule(d)
	})
	a.rulePromptButton()
}

func (a View) ruleJSONEditor(d *RuleSheet) {
	box := uikit.EditorBox("rule-json-editor", style.Grow(1), style.Shrink(1), style.MinWidth(0), style.MinHeight(0), style.Padding(10))
	var in *ui.TextAreaElement
	box.Children(func() {
		in = ui.TextAreaBase(d.Text).Placeholder(locales.RulePasteJSON()).OnChange(func() { a.ruleFormChanged(d) })
		in.Key("rule-json-text").Label(locales.RulePasteJSON()).FocusRing(false).Style(style.Grow(1), style.Shrink(1), style.MinHeight(0), style.Font(uitheme.MonoFont), style.FontSize(12), uikit.StTextCursor)
		if d.focusFirst {
			d.focusFirst = false
			in.AutoFocus(ui.FocusOptions{PreventScroll: true})
		} else if d.Text.Peek() == "" {
			ui.Current().Post(func() {
				if d == a.Editors().RuleAsk && d.Open && d.JsonMode && d.Text.Peek() == "" {
					in.Focus()
				}
			})
		}
	})
	uikit.BindInputFocusFrame(box, in.Element, uitheme.RadiusControl, uikit.EditorFrameHitSlop, in.Focused)
}

type ruleCheckSummary struct {
	Status, Detail  string
	Failed, Invalid bool
}

var (
	reRuleDraftPrefix     = regexp.MustCompile(`^rule "[^"]*":\s*`)
	reRuleGoTypePrefix    = regexp.MustCompile(`(?i)\bGo\s+outputrule\.[A-Za-z0-9_]+:\s*`)
	reRuleJSONPtrCond     = regexp.MustCompile(`^/conditions/(\d+)/([a-z_]+):\s*(.*)$`)
	reRuleJSONPtrActParam = regexp.MustCompile(`^/actions/(\d+)/params/([a-z_]+):\s*(.*)$`)
	reRuleJSONPtrAction   = regexp.MustCompile(`^/actions/(\d+)/([a-z_]+):\s*(.*)$`)
	reRuleJSONPtrAny      = regexp.MustCompile(`^(/[A-Za-z0-9_./-]+):\s*(.*)$`)
	reRuleUnknownMember   = regexp.MustCompile(`unknown object member name "([^"]+)"`)
	reRuleAfterOffset     = regexp.MustCompile(`after offset (\d+)`)
	reRuleUnmarshalPrefix = regexp.MustCompile(`^cannot unmarshal(?:\s+JSON\s+[a-z]+)?\s+into\s+Go\b`)
	reRuleIntoGoType      = regexp.MustCompile(`cannot unmarshal(?:\s+JSON\s+[a-z]+)?\s+into\s+Go\s+[^:]+(?::\s*)?`)
)

func offsetToLineCol(src string, offset int) (line, col int) {
	if offset < 0 {
		offset = 0
	}
	if offset > len(src) {
		offset = len(src)
	}
	line, col = 1, 1
	for _, r := range src[:offset] {
		if r == '\n' {
			line++
			col = 1
		} else {
			col++
		}
	}
	return line, col
}

// LocalizeRuleError strips internal Go/draft wrappers from outputrule errors,
// computes 1-based line/column coordinates (counting Unicode runes) for JSON
// syntax offsets, translates known messages into the active locale, and maps
// JSON pointers back to visual form field keys ("cond:<idx>:<field>",
// "action:<idx>:<param>").
// When rawJSON != "" (JSON source editor), JSON pointer paths are preserved
// alongside the localized message so authors can locate the offending key.
func LocalizeRuleError(err error, rawJSON string) (string, map[string]string) {
	if err == nil {
		return "", nil
	}
	s := strings.TrimSpace(err.Error())
	s = reRuleDraftPrefix.ReplaceAllString(s, "")
	s = strings.TrimPrefix(s, "json: ")
	isGoUnmarshalType := reRuleUnmarshalPrefix.MatchString(s)
	s = reRuleIntoGoType.ReplaceAllString(s, "")
	s = reRuleGoTypePrefix.ReplaceAllString(s, "")
	s = strings.TrimSpace(s)

	fieldErrs := map[string]string{}
	body := s
	ptr := ""
	var fieldKeys []string
	if m := reRuleJSONPtrCond.FindStringSubmatch(s); len(m) == 4 {
		idx, field, rest := m[1], m[2], m[3]
		ptr = "/conditions/" + idx + "/" + field
		body = rest
		fieldKeys = append(fieldKeys, "cond:"+idx+":"+field)
		if field == "values" {
			fieldKeys = append(fieldKeys, "cond:"+idx+":value")
		}
	} else if m := reRuleJSONPtrActParam.FindStringSubmatch(s); len(m) == 4 {
		idx, param, rest := m[1], m[2], m[3]
		ptr = "/actions/" + idx + "/params/" + param
		body = rest
		fieldKeys = append(fieldKeys, "action:"+idx+":"+param)
	} else if m := reRuleJSONPtrAction.FindStringSubmatch(s); len(m) == 4 {
		idx, field, rest := m[1], m[2], m[3]
		ptr = "/actions/" + idx + "/" + field
		body = rest
		fieldKeys = append(fieldKeys, "action:"+idx+":"+field)
	} else if m := reRuleJSONPtrAny.FindStringSubmatch(s); len(m) == 3 {
		ptr = m[1]
		body = m[2]
	}

	localized := translateRuleErrorBody(body, rawJSON, isGoUnmarshalType)
	for _, k := range fieldKeys {
		fieldErrs[k] = localized
	}
	if len(fieldErrs) == 0 {
		fieldErrs = nil
	}
	if ptr != "" && rawJSON != "" {
		return ptr + ": " + localized, fieldErrs
	}
	return localized, fieldErrs
}

func translateRuleErrorBody(body, rawJSON string, isGoUnmarshalType bool) string {
	trimmed := strings.TrimSpace(body)
	lower := strings.ToLower(trimmed)
	switch {
	case strings.Contains(lower, "enter a value"):
		return locales.RuleErrEnterValue()
	case strings.Contains(lower, "unknown field or operator"):
		return locales.RuleErrUnknownFieldOrOp()
	case strings.Contains(lower, "error parsing regexp"), strings.Contains(lower, "invalid regexp"):
		return locales.RuleErrInvalidRegex()
	}
	if m := reRuleUnknownMember.FindStringSubmatch(trimmed); len(m) == 2 {
		return locales.RuleErrUnknownKey(m[1])
	}
	if strings.Contains(lower, "jsontext:") {
		if m := reRuleAfterOffset.FindStringSubmatch(trimmed); len(m) == 2 {
			if off, err := strconv.Atoi(m[1]); err == nil {
				line, col := offsetToLineCol(rawJSON, off)
				return locales.RuleErrSyntaxAt(strconv.Itoa(line), strconv.Itoa(col))
			}
		}
		return locales.RuleJSONInvalid()
	}
	if isGoUnmarshalType || strings.Contains(lower, "cannot unmarshal") || strings.Contains(lower, "into go ") || strings.Contains(trimmed, "outputrule.") || trimmed == "" {
		return locales.RuleErrInvalidFieldType()
	}
	return trimmed
}

func SummarizeRuleCheck(r outputrule.TextCheckResult, err error) ruleCheckSummary {
	sum, _ := summarizeRuleCheckWithFields(r, err, "")
	return sum
}

func summarizeRuleCheckWithFields(r outputrule.TextCheckResult, err error, rawJSON string) (ruleCheckSummary, map[string]string) {
	if err != nil {
		msg, fieldErrs := LocalizeRuleError(err, rawJSON)
		return ruleCheckSummary{Status: locales.RuleJSONInvalid(), Failed: true, Invalid: true, Detail: msg}, fieldErrs
	}
	if r.Kind == "bundle" {
		ruleCount := len(r.Rules)
		if ruleCount == 0 && r.Bundle != nil {
			ruleCount = len(r.Bundle.Rules)
		}
		total, passed := 0, 0
		for _, rr := range r.Rules {
			for _, test := range rr.Results {
				total++
				if test.Passed {
					passed++
				}
			}
		}
		for _, test := range r.Results {
			total++
			if test.Passed {
				passed++
			}
		}
		if total == 0 {
			return ruleCheckSummary{Status: locales.RuleBundleValidOnly(ruleCount)}, nil
		}
		label := uikit.Pick(r.Verified, locales.RuleTestsPassed(), locales.RuleTestsFailed())
		return ruleCheckSummary{
			Status: fmt.Sprintf("%s · %s · %d/%d", locales.RuleBundleCount(ruleCount), label, passed, total),
			Detail: strings.TrimSpace(r.ErrorText()),
			Failed: !r.Verified,
		}, nil
	}
	if len(r.Results) == 0 {
		return ruleCheckSummary{Status: locales.RuleValidOnly()}, nil
	}
	total := len(r.Results)
	passed := 0
	for _, test := range r.Results {
		if test.Passed {
			passed++
		}
	}
	label := uikit.Pick(r.Verified, locales.RuleTestsPassed(), locales.RuleTestsFailed())
	return ruleCheckSummary{Status: fmt.Sprintf("%s · %d/%d", label, passed, total), Detail: strings.TrimSpace(r.ErrorText()), Failed: !r.Verified}, nil
}

func (d *RuleSheet) duplicateMapEntryError() string {
	d.ensureState()
	for i, action := range d.Actions {
		p, _ := outputrule.Find(action.Processor)
		if !p.HasEntries {
			continue
		}
		seen := make(map[string]struct{}, len(d.ActionMeta[i].Entries))
		caseInsensitive := action.Params["case_sensitive"] == "false"
		for _, row := range d.ActionMeta[i].Entries {
			if row.From == "" {
				continue
			}
			key := row.From
			if caseInsensitive {
				key = strings.ToLower(key)
			}
			if _, dup := seen[key]; dup {
				return locales.RuleDuplicateEntry(fmt.Sprint(i+1), row.From)
			}
			seen[key] = struct{}{}
		}
	}
	return ""
}

// EditRuleJSON opens an existing rule directly in the source editor.
func (a View) EditRuleJSON(id string) {
	if r, ok := a.RuleByID(id); ok {
		a.OpenRuleEditor(&r, importRuleChoice)
	}
}

// Share the check result between the live preview and save button. Checking
// can run many test cases, so it should only happen once per form edit.
type ruleValidation struct {
	Result    outputrule.TextCheckResult
	Summary   ruleCheckSummary
	fieldErrs map[string]string
	Empty     bool
}

func (d *RuleSheet) Validate() *ruleValidation {
	if d.Picking || (!d.JsonMode && len(d.Actions) == 0) {
		d.lastFieldErrs = nil
		return &ruleValidation{Empty: true, Summary: ruleCheckSummary{Status: locales.RuleNoAction()}}
	}
	if d.JsonMode && strings.TrimSpace(d.Text.Get()) == "" {
		d.lastFieldErrs = nil
		return &ruleValidation{Empty: true, Summary: ruleCheckSummary{Status: locales.RuleLocalCheck()}}
	}
	// An incomplete form is still being filled out. Reserve the precise
	// checker diagnostics and JSON pointers for the source editor.
	if !d.JsonMode {
		d.ensureState()
		for i, action := range d.Actions {
			p, _ := outputrule.Find(action.Processor)
			for _, f := range p.Fields {
				if f.Optional || !f.ShowWhen.Visible(action.Params) {
					continue
				}
				value, ok := action.Params[f.Key]
				if !ok {
					value = f.Default
				}
				if value == "" || (f.Key == "tag_key" && strings.TrimSpace(value) == "") {
					msg := locales.RuleMissingParameter(fmt.Sprint(i+1), ruleFieldLabel(f.Key, f.Label))
					fe := map[string]string{fmt.Sprintf("action:%d:%s", i, f.Key): msg}
					d.lastFieldErrs = fe
					return &ruleValidation{Empty: true, fieldErrs: fe, Summary: ruleCheckSummary{Status: msg}}
				}
			}
			if p.HasEntries {
				nonEmpty := 0
				seen := make(map[string]struct{}, len(d.ActionMeta[i].Entries))
				caseInsensitive := action.Params["case_sensitive"] == "false"
				for _, row := range d.ActionMeta[i].Entries {
					if row.From == "" && row.To == "" {
						continue
					}
					nonEmpty++
					if row.From == "" || row.To == "" {
						d.lastFieldErrs = nil
						return &ruleValidation{Empty: true, Summary: ruleCheckSummary{Status: locales.RuleIncompleteEntry(fmt.Sprint(i + 1))}}
					}
					key := row.From
					if caseInsensitive {
						key = strings.ToLower(key)
					}
					if _, dup := seen[key]; dup {
						d.lastFieldErrs = nil
						return &ruleValidation{Empty: true, Summary: ruleCheckSummary{Status: locales.RuleDuplicateEntry(fmt.Sprint(i+1), row.From)}}
					}
					seen[key] = struct{}{}
				}
				if nonEmpty == 0 {
					d.lastFieldErrs = nil
					return &ruleValidation{Empty: true, Summary: ruleCheckSummary{Status: locales.RuleMissingEntries(fmt.Sprint(i + 1))}}
				}
			}
		}
	}
	rawJSON := ""
	if d.JsonMode {
		rawJSON = d.Text.Peek()
	}
	result, err := d.Check()
	summary, fieldErrs := summarizeRuleCheckWithFields(result, err, rawJSON)
	if err == nil && result.Kind == "bundle" && d.Editing != "" {
		summary.Failed = true
		summary.Status = locales.RuleBundleEditBlocked()
	}
	d.lastFieldErrs = fieldErrs
	return &ruleValidation{Result: result, Summary: summary, fieldErrs: fieldErrs}
}
