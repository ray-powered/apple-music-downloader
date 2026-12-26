package ui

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
type localExecActions interface {
	CanEditLocalExecHooks() bool
	LocalExecHook(string) (hooks.Entry, error)
	EditLocalExecHook(string, *hooks.Entry, func(error))
}

func (a *App) localCommands() localExecActions {
	if a.Settings.Mode == mode.Standalone {
		if act, ok := a.Act.(localExecActions); ok && act.CanEditLocalExecHooks() {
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

func (a *App) commandChanged(err error) {
	if err != nil {
		a.Store.LookupError(err)
	}
	a.Store.RefreshHooks()
	a.Sync()
}

func (a *App) toggleCommand(name string, on bool) {
	act := a.localCommands()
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

func (a *App) loadCommand(d *hookSheet, name string) bool {
	act := a.localCommands()
	if act == nil {
		return false
	}
	e, err := act.LocalExecHook(name)
	if err != nil {
		a.commandChanged(err)
		return false
	}
	a.choosePreset(d, execPresetID)
	d.command = e
	d.name = name
	d.fieldSigs["command"].Set(e.Command)
	d.fieldSigs["workdir"].Set(e.Workdir)
	if e.TimeoutSeconds > 0 {
		d.fieldSigs["timeout"].Set(strconv.Itoa(e.TimeoutSeconds))
	}
	if e.Protocol == hooks.ProtocolJSONL {
		d.choiceSigs["protocol"].Set(1)
	}
	return true
}

func (a *App) saveCommand(d *hookSheet, name string, w client.HookWrite) {
	act := a.localCommands()
	if act == nil {
		d.err = locales.HookEditedInYAML()
		a.Sync()
		return
	}
	e := d.command
	e.Type, e.Name = "exec", name
	e.Events, e.JobTypes, e.SkipEmpty = w.Events, *w.JobTypes, *w.SkipEmpty
	e.Command = d.fieldSigs["command"].Peek()
	e.Workdir = d.fieldSigs["workdir"].Peek()
	if strings.TrimSpace(e.Command) == "" {
		d.err = locales.HookCommandNeeded()
		a.Sync()
		return
	}
	e.TimeoutSeconds = 0
	if v := strings.TrimSpace(d.fieldSigs["timeout"].Peek()); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 3600 {
			d.err = locales.HookTimeoutError()
			a.Sync()
			return
		}
		e.TimeoutSeconds = n
	}
	e.Protocol = uikit.Pick(d.choiceSigs["protocol"].Peek() == 1, hooks.ProtocolJSONL, "")
	now := time.Now()
	if c := a.uiCtx(); c != nil {
		now = c.Now()
	}
	sheet := d
	d.saveSeq++
	seq := d.saveSeq
	d.saveConnGen = 0
	d.busy, d.since, d.err = true, now, ""
	a.Sync()
	act.EditLocalExecHook(d.editing, &e, func(err error) {
		if a.hookAsk != sheet || sheet.saveSeq != seq {
			return
		}
		sheet.busy = false
		if err != nil {
			sheet.err = err.Error()
		} else {
			sheet.open = false
			a.Store.RefreshHooks()
		}
		a.Sync()
	})
}

func (a *App) presetsForGrid(adding bool) []client.HookPreset {
	ps := a.Store.Server.HookPresets
	if adding && a.localCommands() != nil {
		return append(slices.Clone(ps), commandPreset())
	}
	return ps
}
