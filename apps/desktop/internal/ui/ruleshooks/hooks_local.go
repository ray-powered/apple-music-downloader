package ruleshooks

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/hooks"
)

// Only native App implements this extension of Actions. Commands never
// travel through client.HookWrite or a web-exposed action.
type LocalExecActions interface {
	CanEditLocalExecHooks() bool
	LocalExecHook(string) (hooks.Entry, error)
	EditLocalExecHook(string, *hooks.Entry, func(error))
}

func (a View) LocalCommands() LocalExecActions {
	if a.Settings().Mode == mode.Standalone {
		if act, ok := a.Actions().(LocalExecActions); ok && act.CanEditLocalExecHooks() {
			return act
		}
	}
	return nil
}

const execPresetID = "exec"

func commandPreset() client.HookPreset {
	return client.HookPreset{ID: execPresetID, Name: locales.HookCommand(), Kind: "custom", Events: []string{"job_finished"}, Fields: []client.HookField{
		{Key: "command", Label: locales.HookCommand(), Multiline: true},
		{Key: "workdir", Label: locales.HookWorkdir(), Optional: true},
		{Key: "timeout", Label: locales.HookTimeout(), Placeholder: "30"},
		{Key: "protocol", Label: locales.HookProtocol(), Choices: []string{locales.HookIgnore(), "JSONL v1"}},
	}}
}

func (a View) commandChanged(err error) {
	if err != nil {
		a.Store().LookupError(err)
	}
	a.Store().RefreshHooks()
	a.Sync()
}

func (a View) ToggleCommand(name string, on bool) {
	act := a.LocalCommands()
	if act == nil {
		return
	}
	e, err := act.LocalExecHook(name)
	if err != nil {
		a.commandChanged(err)
		return
	}
	e.Enabled = &on
	act.EditLocalExecHook(name, &e, a.commandChanged)
}

func (a View) loadCommand(d *HookSheet, name string) bool {
	act := a.LocalCommands()
	if act == nil {
		return false
	}
	e, err := act.LocalExecHook(name)
	if err != nil {
		a.commandChanged(err)
		return false
	}
	a.ChoosePreset(d, execPresetID)
	d.command = e
	d.Name = name
	d.FieldSigs["command"].Set(e.Command)
	d.FieldSigs["workdir"].Set(e.Workdir)
	if e.TimeoutSeconds > 0 {
		d.FieldSigs["timeout"].Set(strconv.Itoa(e.TimeoutSeconds))
	}
	if e.Protocol == hooks.ProtocolJSONL {
		d.ChoiceSigs["protocol"].Set(1)
	}
	return true
}

func (a View) saveCommand(d *HookSheet, name string, w client.HookWrite) {
	act := a.LocalCommands()
	if act == nil {
		d.Err = locales.HookEditedInYAML()
		a.Sync()
		return
	}
	e := d.command
	e.Type, e.Name = "exec", name
	e.Events, e.JobTypes, e.SkipEmpty = w.Events, *w.JobTypes, *w.SkipEmpty
	e.Command = d.FieldSigs["command"].Peek()
	e.Workdir = d.FieldSigs["workdir"].Peek()
	if strings.TrimSpace(e.Command) == "" {
		d.Err = locales.HookCommandNeeded()
		a.Sync()
		return
	}
	e.TimeoutSeconds = 0
	if v := strings.TrimSpace(d.FieldSigs["timeout"].Peek()); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 3600 {
			d.Err = locales.HookTimeoutError()
			a.Sync()
			return
		}
		e.TimeoutSeconds = n
	}
	e.Protocol = uikit.Pick(d.ChoiceSigs["protocol"].Peek() == 1, hooks.ProtocolJSONL, "")
	now := time.Now()
	if c := a.UiCtx(); c != nil {
		now = c.Now()
	}
	sheet := d
	d.SaveSeq++
	seq := d.SaveSeq
	d.SaveConnGen = 0
	d.Busy, d.Since, d.Err = true, now, ""
	a.Sync()
	act.EditLocalExecHook(d.Editing, &e, func(err error) {
		if a.Editors().HookAsk != sheet || sheet.SaveSeq != seq {
			return
		}
		sheet.Busy = false
		if err != nil {
			sheet.Err = err.Error()
		} else {
			sheet.Open = false
			a.Store().RefreshHooks()
		}
		a.Sync()
	})
}

func (a View) presetsForGrid(adding bool) []client.HookPreset {
	ps := a.Store().Server.HookPresets
	if adding && a.LocalCommands() != nil {
		return append(slices.Clone(ps), commandPreset())
	}
	return ps
}
