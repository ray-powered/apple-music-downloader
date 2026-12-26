package ui

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/config"
	"amdl/internal/drm"
)

// fieldEdit is what Settings remembers about the fields between frames.
type fieldEdit struct {
	// text is what a text field shows while it differs from the saved
	// value; focus names the fields that had the keyboard last frame.
	text  map[string]string
	focus map[string]bool
	// errs is why a value was not sent, by key.
	errs map[string]string
	// confirm is the change its dialog asks about, or nil.
	confirm    *pendingChange
	confirmSig *ui.Signal[bool]
	// Connection that owns the drafts and confirmation state.
	connGen uint64
}

// pendingChange is a change that waits for its dialog's confirmation.
type pendingChange struct {
	title, body, verb string
	// detail is the new value, shown under the body.
	detail       string
	danger       bool
	apply        func()
	afterConfirm func(keyed bool)
	// open is the dialog's: Escape and a click beside it clear it too.
	open bool
	// configKey and connGen let confirmDialog dismiss stale confirmations when
	// the target key becomes locked or the backend connection resets.
	configKey string
	connGen   uint64
}

// openConfirm opens the confirmation dialog for pc.
func (a *App) openConfirm(pc *pendingChange) {
	e := &a.set.edit
	e.init()
	if a.Store != nil {
		gen := a.Store.ConnGen()
		if e.connGen == 0 {
			e.connGen = gen
		}
		pc.connGen = gen
	}
	pc.open = true
	e.confirm = pc
	e.confirmSig.Set(true)
	a.Sync()
}

// closeConfirm dismisses any open settings confirmation dialog.
func (e *fieldEdit) closeConfirm() {
	if e.confirm != nil {
		e.confirm.open = false
		e.confirm = nil
	}
	if e.confirmSig != nil && e.confirmSig.Peek() {
		e.confirmSig.Set(false)
	}
}

// resetForConnection drops drafts, validation errors, confirmation modals, and
// pending folder picker callbacks belonging to a previous backend connection.
func (e *fieldEdit) resetForConnection() {
	e.closeConfirm()
	clear(e.text)
	clear(e.errs)
	clear(e.focus)
}

func (a *App) confirmStale(pc *pendingChange) bool {
	if pc == nil {
		return false
	}
	if a.Store != nil && pc.connGen != 0 && a.Store.ConnGen() != pc.connGen {
		return true
	}
	return pc.configKey != "" && a.Store != nil && a.Store.Config.LockedBy(pc.configKey) != ""
}

func (a *App) clearFieldDraft(key string) bool {
	e, cf := &a.set.edit, &a.Store.Config
	_, hadDraft := e.text[key]
	_, hadErr := e.errs[key]
	_, hadRefused := cf.Refused[key]
	_, hadFailed := cf.Failed[key]
	_, hadProbe := cf.Probes[key]
	delete(e.text, key)
	delete(e.errs, key)
	cf.ForgetRefusal(key)
	cf.ClearProbe(key)
	return hadDraft || hadErr || hadRefused || hadFailed || hadProbe
}

// confirmField asks before f takes value: a downloads folder or file names
// that tracks saved under the old one are not found by.
func (a *App) confirmField(f *configField, value string) {
	if a.Store.Config.LockedBy(f.key) != "" {
		return
	}
	e := &a.set.edit
	e.init()
	e.text[f.key] = value
	pc := &pendingChange{detail: value, configKey: f.key,
		title: locales.FieldConfirmNamesTitle(), verb: locales.FieldConfirmNamesVerb(),
		body: locales.FieldConfirmNamesBody()}
	if f.kind == fieldPath {
		pc.title, pc.verb = locales.FieldConfirmFolderTitle(), locales.FieldConfirmFolderVerb()
		pc.body = locales.FieldConfirmFolderBody()
	}
	pc.apply = func() {
		if a.confirmStale(pc) {
			return
		}
		delete(e.text, f.key)
		a.Store.SetConfig(f.key, value)
	}
	a.openConfirm(pc)
}

// confirmMoveTempDir asks before updating download.temp_dir to a suggested
// same-volume folder.
func (a *App) confirmMoveTempDir(target string) {
	if a.Store.Config.LockedBy("download.temp_dir") != "" {
		return
	}
	e := &a.set.edit
	e.init()
	pc := &pendingChange{
		title:     locales.StorageConfirmMoveTitle(),
		body:      locales.StorageConfirmMoveBody(),
		verb:      locales.StorageConfirmMoveVerb(),
		detail:    target,
		configKey: "download.temp_dir",
	}
	pc.apply = func() {
		if a.confirmStale(pc) {
			return
		}
		delete(e.text, "download.temp_dir")
		a.Store.SetConfig("download.temp_dir", target)
	}
	a.openConfirm(pc)
}

func (e *fieldEdit) init() {
	if e.text == nil {
		e.text, e.focus, e.errs = map[string]string{}, map[string]bool{}, map[string]string{}
	}
	if e.confirmSig == nil {
		e.confirmSig = ui.NewSignal(e.confirm != nil && e.confirm.open)
	}
}

// valueText writes a configuration value as a field shows it.
func valueText(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

// strs is a list value as strings: as the server sends it, or as a change
// waiting for its answer holds it.
func strs(v any) []string {
	if l, ok := v.([]string); ok {
		return l
	}
	l, _ := v.([]any)
	out := make([]string, 0, len(l))
	for _, x := range l {
		out = append(out, valueText(x))
	}
	return out
}

type localAccountStatus uint8

const (
	localAccountOK localAccountStatus = iota
	localAccountMissing
	localAccountAllDisabled
)

func isUsableLocalAccount(a client.Account) bool {
	if a.State == client.AccountMissing || a.Locked || a.NeedsLogin || a.DeviceLimitReached {
		return false
	}
	if a.State == client.AccountActive && !a.Enabled {
		return false
	}
	return true
}

// allLocalAccountsDisabled reports whether local accounts exist and are signed
// in (AccountActive) yet every one of them is disabled (Enabled == false), with
// no active remote wrapper serving requests instead.
func allLocalAccountsDisabled(accounts []client.Account, w *client.WrapperStatus) bool {
	if len(accounts) == 0 {
		return false
	}
	if w != nil && w.Remote != nil && w.Remote.Active && w.Remote.Ready {
		return false
	}
	hasDisabledActive := false
	for _, acc := range accounts {
		if isUsableLocalAccount(acc) {
			return false
		}
		if acc.State == client.AccountActive && !acc.Enabled && !acc.Locked && !acc.NeedsLogin && !acc.DeviceLimitReached {
			hasDisabledActive = true
		}
	}
	return hasDisabledActive
}

// localAccountState distinguishes three account states for settings notices:
// usable local account (OK), signed-in accounts all disabled (AllDisabled),
// and no signed-in local account (Missing).
func (a *App) localAccountState() localAccountStatus {
	if a.Store == nil {
		return localAccountOK
	}
	sv := &a.Store.Server
	if sv.Accounts != nil {
		hasDisabledActive := false
		for _, acct := range sv.Accounts {
			if isUsableLocalAccount(acct) {
				return localAccountOK
			}
			if acct.State == client.AccountActive && !acct.Enabled && !acct.Locked && !acct.NeedsLogin && !acct.DeviceLimitReached {
				hasDisabledActive = true
			}
		}
		if hasDisabledActive {
			return localAccountAllDisabled
		}
		return localAccountMissing
	}
	if sv.Wrapper == nil {
		return localAccountOK
	}
	remoteActive := sv.Wrapper.Remote != nil && sv.Wrapper.Remote.Active
	if !sv.Wrapper.LoggedIn || remoteActive {
		return localAccountMissing
	}
	return localAccountOK
}

// computeLocalAccountMissing reports whether the backend has answered
// wrapper/account state and currently has no usable local Apple account.
func (a *App) computeLocalAccountMissing() bool {
	return a.localAccountState() != localAccountOK
}

// friendlyProbeErr turns a raw Go HTTP/network proxy probe error (such as
// `Head "https://amp-api.music.apple.com/...": dial tcp ...: connection refused`)
// into a concise localized message instead of clipping on the URL prefix.
func friendlyProbeErr(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	switch {
	case strings.Contains(lower, "connection refused"), strings.Contains(lower, "connectex"):
		return locales.ConnErrRefused()
	case strings.Contains(lower, "no such host"), strings.Contains(lower, "lookup "):
		return locales.ConnErrHostNotFound()
	case strings.Contains(lower, "timeout"), strings.Contains(lower, "deadline exceeded"):
		return locales.ConnErrTimeout()
	}
	if i := strings.LastIndex(trimmed, ": "); i >= 0 && i+2 < len(trimmed) {
		if strings.HasPrefix(lower, "head ") || strings.HasPrefix(lower, "get ") || strings.HasPrefix(lower, "post ") {
			return trimmed[i+2:]
		}
	}
	return trimmed
}

func (a *App) remoteCaps() *client.RemoteCapabilities {
	if a.Store == nil {
		return nil
	}
	w := a.Store.Server.Wrapper
	if w == nil || w.Remote == nil || !w.Remote.Active || !w.Remote.Ready || w.Remote.Capabilities == nil {
		return nil
	}
	return w.Remote.Capabilities
}

func remoteCapsSupportsLicenseType(caps *client.RemoteCapabilities, kind drm.Kind) bool {
	if caps == nil || !caps.License {
		return false
	}
	want := ""
	switch kind {
	case drm.KindPlayReady:
		want = "pr"
	case drm.KindWidevine:
		want = "wv"
	default:
		return false
	}
	for _, dt := range caps.LicenseDRMTypes {
		v := strings.ToLower(strings.TrimSpace(dt))
		if v == want || (want == "pr" && v == "com.microsoft.playready") || (want == "wv" && v == "com.widevine.alpha") {
			return true
		}
	}
	return false
}

func remoteCapsSupportsLicense(caps *client.RemoteCapabilities) bool {
	return remoteCapsSupportsLicenseType(caps, drm.KindWidevine) || remoteCapsSupportsLicenseType(caps, drm.KindPlayReady)
}

func (a *App) drmKindSupported(kind drm.Kind) bool {
	if !a.localAccountMissing() {
		return true
	}
	caps := a.remoteCaps()
	return caps != nil && caps.WebPlayback && remoteCapsSupportsLicenseType(caps, kind)
}

func (a *App) effectiveDRMCaps() (hasEnabled, can4K bool) {
	if a.Store == nil || !a.drmPoolSupported() {
		return false, false
	}
	if !a.localAccountMissing() {
		return a.Store.DRM.Capabilities.HasEnabled, a.Store.DRM.Capabilities.Can4K
	}
	// Subscribe to server revisions so live license_drm_types changes update 4K eligibility.
	_ = a.sig.revServer.Get()
	if len(a.Store.DRM.Credentials) == 0 {
		return a.Store.DRM.Capabilities.HasEnabled, a.Store.DRM.Capabilities.Can4K
	}
	for _, c := range a.Store.DRM.Credentials {
		if !c.Enabled || c.Status == drm.StatusRejected || !a.drmKindSupported(c.Kind) {
			continue
		}
		hasEnabled = true
		if c.MaxQuality == drm.Quality2160p {
			can4K = true
		}
	}
	return hasEnabled, can4K
}

func (a *App) computeClassicSupported() bool {
	if !a.computeLocalAccountMissing() {
		return true
	}
	caps := a.remoteCaps()
	return caps != nil && caps.Classic
}

func (a *App) computeMVSupported() bool {
	if !a.computeLocalAccountMissing() {
		return true
	}
	caps := a.remoteCaps()
	if caps == nil {
		return false
	}
	return caps.Classic || (caps.WebPlayback && (caps.MVFairPlayKey || remoteCapsSupportsLicense(caps)))
}

func (a *App) computeDRMPoolSupported() bool {
	if !a.computeLocalAccountMissing() {
		return true
	}
	caps := a.remoteCaps()
	return caps != nil && caps.WebPlayback && remoteCapsSupportsLicense(caps)
}

// localAccountMissing subscribes to the root-owned noLocalAccount signal so
// unrelated Server polls (errors, active workers, stats) do not wake Settings
// field bindings and child scope disposals never orphan the subscription.
func (a *App) localAccountMissing() bool {
	a.ensureSignals()
	return a.sig.noLocalAccount.Get()
}

func (a *App) computeLibrarySyncBusy() bool {
	return a.Store != nil && a.Store.LibrarySyncEnabling()
}

func (a *App) computeSyncMasterUnloaded() bool {
	return a.Store == nil || (a.Store.Server.Accounts == nil && a.Store.Server.Wrapper == nil)
}

func (a *App) librarySyncBusy() bool {
	a.ensureSignals()
	_ = a.sig.librarySyncBusy.Get()
	return a.computeLibrarySyncBusy()
}

func (a *App) syncMasterUnloaded() bool {
	a.ensureSignals()
	_ = a.sig.syncMasterUnloaded.Get()
	return a.computeSyncMasterUnloaded()
}

func (a *App) classicSupported() bool {
	a.ensureSignals()
	return a.sig.classicCapable.Get()
}

func (a *App) classicMissing() bool { return !a.classicSupported() }

func (a *App) mvSupported() bool {
	a.ensureSignals()
	return a.sig.mvCapable.Get()
}

func (a *App) mvMissing() bool { return !a.mvSupported() }

func (a *App) drmPoolSupported() bool {
	a.ensureSignals()
	return a.sig.drmPoolCapable.Get()
}

func (a *App) drmPoolMissing() bool { return !a.drmPoolSupported() }

// fieldOff reports when a prerequisite is missing. A dependent group hides
// its children together, while standalone controls stay visible and dim.
func (a *App) fieldOff(f *configField) bool {
	if f.kind == fieldALACBroken || f.key == "download.alac_escape_repair" {
		on, _ := a.configVal("download.check_integrity").(bool)
		return !on
	}
	if f.key == "download.alac_repair_remote_url" || f.key == "download.alac_repair_remote_token" {
		on, _ := a.configVal("download.check_integrity").(bool)
		remoteOn, _ := a.configVal("download.alac_repair_remote_enabled").(bool)
		return !on || !remoteOn
	}
	if f.section == "library_sync" || f.key == "download.radio_duration_seconds" {
		if a.localAccountMissing() {
			return true
		}
	}
	if f.key == "library_sync.enabled" {
		if a.librarySyncBusy() {
			return true
		}
		if on, _ := a.configVal(f.key).(bool); !on && a.syncMasterUnloaded() {
			return true
		}
	}
	if f.section == "music_video" && !a.mvSupported() {
		return true
	}
	if f.key == "wrapper.max_requests_per_second" && a.remoteServerMaxRPS() > 0 {
		return true
	}
	switch f.key {
	case "download.alac_max_sample_rate", "download.alac_max_bit_depth", "download.lossless_format":
		return !slices.Contains(strs(a.configVal("download.quality_priority")), "alac")
	case "download.embed_cover_size", "download.embed_cover_format":
		on, _ := a.configVal("download.embed_cover").(bool)
		return !on
	case "download.motion_cover_quality":
		return len(strs(a.configVal("download.motion_cover_files"))) == 0
	case "download.lyrics_timing", "download.lyrics_extras":
		on, _ := a.configVal("download.embed_lyrics").(bool)
		override := "download.lyrics_file_timing"
		if f.key == "download.lyrics_extras" {
			override = "download.lyrics_file_extras"
		}
		return !on && (!slices.Contains(strs(a.configVal("download.lyrics_files")), "lrc") || valueText(a.configVal(override)) != "")
	case "download.lyrics_file_timing", "download.lyrics_file_extras":
		return !slices.Contains(strs(a.configVal("download.lyrics_files")), "lrc")
	case "library_sync.interval_minutes":
		on, _ := a.configVal("library_sync.enabled").(bool)
		return !on
	case "download.music_video_codec":
		return a.mvEffectiveQuality() == "2160p"
	case "download.music_video_dynamic_range":
		return a.mvEffectiveCodec() == "h264"
	}
	return false
}

// fieldHidden reports a field that has nothing to set now. The storefront
// applies only while no account is known, so it shows only once the
// accounts list is read and empty, together with the sign-in.
func (a *App) fieldHidden(f *configField) bool {
	if a.BrowserFiles != nil && f.key == "download.temp_dir" {
		return true // Scratch storage belongs to the browser, not a host path.
	}
	if f.key == "catalog.default_storefront" {
		sv := &a.Store.Server
		return sv.Wrapper == nil || sv.Accounts == nil || len(sv.Accounts) > 0
	}
	return false
}

// lockLabel returns the short badge text for an override lock source.
func lockLabel(src string) string {
	switch src {
	case "file":
		return "config.yaml"
	case "env":
		return "env"
	case "cli":
		return "CLI"
	default:
		return src
	}
}

// lockTooltip explains why a field is locked and how to unlock it.
func lockTooltip(src string) string {
	switch src {
	case "file":
		return locales.SettingsLockedTooltipFile()
	case "env":
		return locales.SettingsLockedTooltipEnv()
	case "cli":
		return locales.SettingsLockedTooltipCLI()
	default:
		return ""
	}
}

// lockChip renders the read-only source chip shown beside a locked field's label.
func lockChip(src string) {
	row := ui.Row().Style(style.NoShrink(true), style.Gap(4), style.Align(style.Center))
	if tip := lockTooltip(src); tip != "" {
		row = row.Tooltip(tip)
	}
	row.Children(func() {
		ui.Icon(icLock).Style(style.FontSize(11), style.TextColor(adaptiveInk.Faint))
		uikit.Mono(lockLabel(src), 10.5).Style(style.TextColor(adaptiveInk.Faint))
	})
}

// fieldRow is one field: its label, and its help where it has one, on the
// left, the control on the right, or under them for the wide ones.
func (a *App) fieldRow(f *configField) {
	if a.BrowserFiles != nil && f.key == "download.overwrite_existing" {
		// Don't change the section's hidden mask: that would remount all
		// file settings instead of animating just the dependent row.
		a.settingsChildren(func() bool {
			s := a.set.browserFiles
			return s != nil && s.Get().Supported && s.Get().State == "granted"
		}, func() { a.childFieldRow(f) })
		return
	}
	a.settingsFieldRow(f, false)
}
func (a *App) childFieldRow(f *configField) { a.settingsFieldRow(f, true) }

func (a *App) settingsFieldRow(f *configField, child bool) {
	if a.BrowserFiles != nil && f.key == "download.downloads_dir" {
		a.browserFilesRow(a.BrowserFiles)
		return
	}
	c := ui.Current()
	a.ensureSignals()
	a.set.edit.init()
	cf := &a.Store.Config
	lockedBy := func() string {
		_ = a.sig.revConfig.Get()
		return cf.LockedBy(f.key)
	}
	off := a.controlOff(f)
	wide := f.kind == fieldPath || f.kind == fieldTemplate || f.kind == fieldList
	compactSwitch := f.kind == fieldSwitch || f.kind == fieldALACBroken
	stacked := func() bool {
		if wide || compactSwitch {
			return false
		}
		if f.kind == fieldNumber {
			return a.isPhone()
		}
		return settingsRowStacked()
	}
	row := ui.Column().Key(f.key).Style(
		style.Gap(10), style.Padding(10, 0), style.MinHeight(settingsRowHeight), style.Justify(style.Center),
	)
	if f.kind == fieldSelect || f.kind == fieldNumber || f.kind == fieldText || f.kind == fieldToken {
		row.Style(style.Padding(8, 0))
	}
	if f.key == mediaCDNConfigKey {
		// mediaCDNOptimizerDrawer owns its top spacing inside its clipped body
		// so mounting/unmounting does not add or drop a 10 DIP flex gap.
		row.Style(style.Gap(0))
	}
	row.Children(func() {
		line := ui.Row().Style(style.Gap(12), style.Dynamic(func() style.Attr {
			if stacked() {
				return style.Of(style.Direction(style.Vertical), style.Align(style.Stretch), style.Gap(8))
			}
			return style.Of(style.Direction(style.Horizontal), style.Align(style.Center))
		}))
		if f.kind == fieldText || f.kind == fieldToken {
			line.Style(a.settingsInputColumns())
		}
		line.Children(func() {
			ui.Column().Style(style.MinWidth(0), style.Gap(2), settingsLabelOpacity(off), style.Dynamic(func() style.Attr {
				if stacked() {
					return style.Of(style.Grow(0), style.Shrink(0), style.Width(style.Fill))
				}
				return style.Of(style.Grow(1), style.Shrink(1))
			})).Children(func() {
				help := f.Help()
				renderProbe := func() {
					type probeRowKey struct {
						hasProbe  bool
						succeeded bool
						latency   int64
						detail    string
						err       string
					}
					ui.DynamicOn(func() probeRowKey {
						_ = a.sig.revConfig.Get()
						_ = a.sig.revSettingsForm.Get()
						curVal := valueText(a.configVal(f.key))
						if draft, edited := a.set.edit.text[f.key]; edited {
							curVal = draft
						}
						if p, ok := cf.Probes[f.key]; ok && p.Done && p.Value == curVal {
							return probeRowKey{
								hasProbe:  true,
								succeeded: p.Succeeded,
								latency:   p.LatencyMS,
								detail:    p.Detail,
								err:       p.Err,
							}
						}
						return probeRowKey{}
					}, func(pk probeRowKey) {
						if !pk.hasProbe {
							return
						}
						if pk.succeeded {
							msg := strconv.FormatInt(pk.latency, 10) + " ms"
							if pk.detail != "" {
								msg += " · " + pk.detail
							}
							ui.Row().Style(style.Gap(4), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Tooltip(msg).Children(func() {
								ui.Icon(icCheck).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.OK), style.NoShrink(true))
								ui.Text(msg).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.OK), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
							})
							return
						}
						friendlyErr := friendlyProbeErr(pk.err)
						ui.Row().Style(style.Gap(4), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Tooltip(pk.err).Children(func() {
							ui.Icon(icCross).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Bad), style.NoShrink(true))
							ui.Text(friendlyErr).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Bad), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
						})
					})
				}
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true), style.MinWidth(0)).Children(func() {
					label := ui.Text(f.Label()).TooltipTruncated().Style(style.FontSize(13), style.FontWeight(600), style.Dynamic(func() style.Attr {
						if stacked() || a.isPhone() {
							return style.Of(style.Shrink(1), style.MinWidth(0), style.SingleLine(false), style.LineHeight(1.3))
						}
						return style.Of(style.Shrink(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
					}))
					if child {
						label.Style(childLabel())
					}
					ui.DynamicOn(lockedBy, func(src string) {
						if src != "" {
							lockChip(src)
						}
					})
					// A save that lands quickly shows nothing: the word would
					// only flash.
					ui.Show(func() bool {
						_ = a.sig.revConfig.Get()
						since, ok := cf.SavingFor(f.key, c.Now())
						if !ok {
							return false
						}
						return a.waited(true, c.Now().Add(-since))
					}, func() {
						ui.Text(locales.FieldSaving()).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Faint), style.NoShrink(true))
					})
					if f.probeTarget != "" {
						renderProbe()
					}
				})
				if f.key == "download.downloads_dir" || f.key == "download.temp_dir" {
					a.folderState(f.key)
				} else if f.helpValFn != nil {
					helpFn := func() string { return f.helpValFn(a.configVal(f.key)) }
					settingsHelp(helpFn)
				} else if f.key == "download.radio_duration_seconds" {
					settingsHelp(func() string {
						if a.localAccountMissing() {
							return locales.SettingsRequiresLocalAccount()
						}
						return f.Help()
					})
				} else if f.key == "wrapper.max_requests_per_second" {
					settingsHelp(func() string {
						_ = a.sig.revServer.Get()
						if a.remoteServerMaxRPS() > 0 {
							return locales.FieldWrapperRateLimitServerManaged()
						}
						return f.Help()
					})
				} else if help != "" {
					settingsHelp(func() string { return help })
				}
			})
			if !wide {
				a.fieldControl(f, off)
			}
		})
		if wide {
			a.fieldControl(f, off)
		}
		if f.key == mediaCDNConfigKey {
			a.mediaCDNOptimizerDrawer(off)
		}
		if f.kind == fieldTemplate {
			a.templateExample(f)
		}
		errMsg := func() string {
			_ = a.sig.revConfig.Get()
			_ = a.sig.revSettingsForm.Get()
			if f.key == "wrapper.max_requests_per_second" {
				_ = a.sig.revServer.Get()
				if a.remoteServerMaxRPS() > 0 {
					return ""
				}
			}
			if msg := a.set.edit.errs[f.key]; msg != "" {
				return msg
			}
			return cf.Failed[f.key]
		}
		ui.Show(func() bool { return errMsg() != "" }, func() {
			errStyle := []style.Attr{style.FontSize(12), style.TextColor(adaptiveInk.Bad), style.LineHeight(1.45), a.revealMotion()}
			if f.key == mediaCDNConfigKey {
				errStyle = append(errStyle, style.Padding(10, 0, 0, 0))
			}
			ui.Text(errMsg).Style(errStyle...)
		})
		switch f.key {
		case "download.lossless_format":
			a.losslessFormatNotes(f)
		case "download.embed_cover_format":
			a.flacPNGWarningBanner(f.key)
		}
	})
}

func (a *App) remoteServerMaxRPS() float64 {
	if a.Store == nil {
		return 0
	}
	w := a.Store.Server.Wrapper
	if w == nil || w.Remote == nil || !w.Remote.Active || !w.Remote.Ready || w.Remote.Limits == nil {
		return 0
	}
	if w.Remote.Limits.MaxRequestsPerSecond > 0 {
		return w.Remote.Limits.MaxRequestsPerSecond
	}
	return 0
}

func (a *App) flacSelected() bool {
	return strings.EqualFold(valueText(a.configVal("download.lossless_format")), "flac")
}

// Place conversion guidance below its selector when FLAC is selected.
func (a *App) losslessFormatNotes(f *configField) {
	ui.Show(a.flacSelected, func() {
		ui.Row().Style(style.Justify(style.End), a.settingsReveal()).Children(func() {
			settingsHelp(locales.FieldLosslessFormatHelp)
		})
	})
	a.flacPNGWarningBanner(f.key)
	a.flacMigrationPromptBanner(f)
}

func (a *App) flacPNGWarningBanner(fieldKey string) {
	ui.Show(func() bool {
		_ = a.sig.revConfig.Get()
		_ = a.sig.revSettingsForm.Get()
		if a.set.flacPNGWarnDismissed {
			return false
		}
		if !a.flacSelected() {
			return false
		}
		effectiveFmt := valueText(a.configVal("download.embed_cover_format"))
		if effectiveFmt == "" {
			effectiveFmt = valueText(a.configVal("download.cover_format"))
		}
		if !strings.EqualFold(effectiveFmt, "png") && !strings.EqualFold(effectiveFmt, config.CoverFormatJPG100) {
			return false
		}
		if embed, ok := a.configVal("download.embed_cover").(bool); ok && !embed {
			return false
		}
		return true
	}, func() {
		uikit.InlineBanner("flac-png-warn-"+fieldKey, bannerWarn,
			style.Padding(7, 10, 7, 11),
			a.settingsReveal(),
		).Children(func() {
			ui.Icon(icWarn).Style(style.FontSize(13.5), style.TextColor(adaptiveInk.Warn), style.NoShrink(true))
			ui.Text(locales.FieldFLACPNGWarning()).Style(
				style.Grow(1), style.Shrink(1), style.MinWidth(0),
				style.FontSize(12), style.TextColor(adaptiveInk.Warn), style.LineHeight(1.45),
			)
			ui.Show(func() bool {
				_ = a.sig.revConfig.Get()
				return a.Store.Config.LockedBy("download.embed_cover_format") == ""
			}, func() {
				button(buttonPlain, locales.FieldFLACPNGSwitchJPEG(), nil).Key("switch-cover-jpeg-"+fieldKey).Style(
					style.Height(28), style.Padding(0, 10), style.NoShrink(true),
				).OnClick(func() {
					a.Store.SetConfig("download.embed_cover_format", "jpg")
					a.Sync()
				})
			})
			ui.ButtonBase().Key("dismiss-flac-png-warn-"+fieldKey).Label(locales.ActionClose()).Style(
				style.Width(26), style.Height(26), style.Radius(radiusInner),
				style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
				style.Cursor(style.CursorPointer), style.Hover(style.Background(adaptiveInk.Wash)),
			).OnClick(func() {
				a.set.flacPNGWarnDismissed = true
				a.Sync()
			}).Children(func() {
				ui.Icon(icCross).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted))
			})
		})
	})
}

func (a *App) flacMigrationPromptBanner(f *configField) {
	show := func() bool {
		_ = a.sig.revConfig.Get()
		_ = a.sig.revServer.Get()
		_ = a.sig.revSettingsForm.Get()
		if !a.flacSelected() {
			return false
		}
		if a.fieldOff(f) {
			return false
		}
		t := a.upgradeTool(client.UpgradeToolALACToFLAC)
		if t != nil && (t.State == client.UpgradeStateRunning || t.State == client.UpgradeStateScanning) {
			return true
		}
		if !a.set.flacMigratePrompt {
			return false
		}
		if t != nil && (t.State == client.UpgradeStateDone || (t.Probe != nil && t.Probe.Actionable == 0)) {
			return false
		}
		return true
	}
	ui.Show(show, func() {
		uikit.InlineBanner("flac-migrate-prompt", bannerAccent,
			style.Padding(7, 10, 7, 11),
			a.settingsReveal(),
		).Children(func() {
			ui.Icon(icBolt).Style(style.FontSize(13.5), style.TextColor(adaptiveInk.Accent), style.NoShrink(true))
			ui.Text(func() string {
				_ = a.sig.revServer.Get()
				if t := a.upgradeTool(client.UpgradeToolALACToFLAC); t != nil {
					if t.State == client.UpgradeStateRunning || t.State == client.UpgradeStateScanning {
						return locales.FieldFLACMigrateRunning()
					}
					if t.Probe != nil && t.Probe.Actionable > 0 {
						return locales.FieldFLACMigratePromptCount(t.Probe.Actionable)
					}
				}
				return locales.FieldFLACMigratePrompt()
			}).Style(
				style.Grow(1), style.Shrink(1), style.MinWidth(0),
				style.FontSize(12), style.TextColor(adaptiveInk.Fg), style.LineHeight(1.45),
			)
			ui.DynamicOn(func() bool {
				_ = a.sig.revServer.Get()
				t := a.upgradeTool(client.UpgradeToolALACToFLAC)
				return t != nil && (t.State == client.UpgradeStateRunning || t.State == client.UpgradeStateScanning)
			}, func(active bool) {
				openLbl := locales.FieldFLACMigrateOpenGuide()
				progLbl := locales.SettingsMigrationsViewProgress()
				lbl := openLbl
				if active {
					lbl = progLbl
				}
				uikit.ButtonRooms(buttonPlain, lbl, nil, false, openLbl, progLbl).Key("open-flac-migration-guide").Style(
					style.Height(28), style.Padding(0, 10), style.NoShrink(true),
				).OnClick(func() {
					a.OpenUpgradeToolGuide(client.UpgradeToolALACToFLAC, false)
				})
				if !active {
					ui.ButtonBase().Key("dismiss-flac-migrate-prompt").Label(locales.ActionClose()).Style(
						style.Width(26), style.Height(26), style.Radius(radiusInner),
						style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
						style.Cursor(style.CursorPointer), style.Hover(style.Background(adaptiveInk.Wash)),
					).OnClick(func() {
						a.set.flacMigratePrompt = false
						a.Sync()
					}).Children(func() {
						ui.Icon(icCross).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted))
					})
				}
			})
		})
	})
}

func (a *App) fieldControl(f *configField, off func() bool) {
	cf := &a.Store.Config
	switch f.kind {
	case fieldALACBroken:
		enabled := func() bool { return !slices.Contains(strs(a.configVal(f.key)), alacBrokenTagName) }
		on := ui.NewSignal(ui.Untrack(enabled))
		ui.Watch(enabled, func(v, _ bool) { on.Set(v) })
		uikit.Toggle(alacBrokenTagName, on, f.Label()).Disabled(off).OnChange(func() {
			a.setEmbeddedTag(alacBrokenTagName, on.Peek())
		})
	case fieldSwitch:
		initOn, _ := cf.Value(f.key).(bool)
		sig := ui.NewSignal(initOn)
		ui.Watch(func() bool {
			on, _ := a.configVal(f.key).(bool)
			return on
		}, func(v, _ bool) {
			sig.Set(v)
		})
		uikit.Toggle(f.key, sig, f.Label()).Disabled(off).OnChange(func() {
			next := sig.Peek()
			if f.key == "library_sync.enabled" && next {
				sig.Set(false)
				if a.computeLibrarySyncBusy() || a.computeSyncMasterUnloaded() {
					return
				}
				a.openSyncGuide(syncGuideFromMaster, "")
				return
			}
			if f.key == "download.embed_cover" {
				a.set.flacPNGWarnDismissed = false
			}
			a.Store.SetConfig(f.key, next)
			a.Sync()
		})
	case fieldSelect:
		a.selectField(f, off)
	case fieldNumber:
		e := &a.set.edit
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			ui.Show(func() bool {
				_ = a.sig.revConfig.Get()
				_ = a.sig.revSettingsForm.Get()
				if off() {
					return false
				}
				if e.errs[f.key] != "" {
					return true
				}
				_, refused := cf.Refused[f.key]
				_, edited := e.text[f.key]
				return refused && !edited
			}, func() {
				button(buttonPlain, locales.ActionRevert(), nil).Key(f.key + "-revert").KeepFocus().Style(style.Height(32)).OnClick(func() {
					a.clearFieldDraft(f.key)
					a.Sync()
				})
			})
			in := a.textField(f, func() string {
				if f.key == "wrapper.max_requests_per_second" {
					_ = a.sig.revServer.Get()
					if serverMax := a.remoteServerMaxRPS(); serverMax > 0 {
						return strconv.FormatFloat(serverMax, 'f', -1, 64)
					}
				}
				return valueText(a.configVal(f.key))
			}, numberWidth(f), off, func(s string) {
				n, err := strconv.Atoi(s)
				switch {
				case err != nil || n < f.min || (f.max > 0 && n > f.max):
					a.set.edit.errs[f.key] = rangeText(f)
				default:
					a.Store.SetConfig(f.key, n)
				}
			})
			in.OnTextKey(func(k ui.TextKey) bool {
				if k.Mods != 0 || k.Key != ui.KeyEscape {
					return false
				}
				_, edited := e.text[f.key]
				_, refused := cf.Refused[f.key]
				if !edited && !refused && e.errs[f.key] == "" {
					return false
				}
				a.clearFieldDraft(f.key)
				a.Sync()
				return true
			})
		})
	case fieldPath, fieldTemplate, fieldText:
		a.pathField(f, off)
	case fieldToken:
		a.tokenField(f, off)
	case fieldList:
		a.orderField(f, off)
	case fieldSet:
		a.setField(f, off)
	}
}

// numberWidth is a number field's width: room for the digits of its
// largest value (at least minNumberDigits, or numberDigits without a cap) and
// its unit at its right, with a usable minimum target width so short 2-digit
// fields never collapse into tiny hit targets.
func numberWidth(f *configField) float32 {
	digits := numberDigits
	if f.max > 0 {
		digits = max(len(strconv.Itoa(f.max)), minNumberDigits)
	}
	w := ui.ShapeText(strings.Repeat("0", digits), style.Of(style.Font(MonoFont), style.FontSize(12)), 0).Width
	w += 2*fieldPadX + 4
	if unit := f.Unit(); unit != "" {
		u := ui.ShapeText(unit, style.FontSize(12), 0).Width
		w += fieldUnitGap + u
	}
	w = max(w, minNumberWidth)
	if f.section == "library_sync" {
		w = max(w, 110)
	}
	return float32(math.Ceil(float64(w)))
}

// numberDigits is the digits a number field without a largest value has
// room for; minNumberDigits and minNumberWidth keep short bounded fields
// comfortably clickable on both desktop and touch screens.
const (
	numberDigits    = 6
	minNumberDigits = 4
	minNumberWidth  = 64
)

func rangeText(f *configField) string {
	if f.max > 0 {
		return locales.FieldRangeBetween(f.min, f.max)
	}
	return locales.FieldRangeAtLeast(f.min)
}

// bindFieldSignal keeps a text/token field's signal aligned with saved,
// draft, refused, and server/lock-overridden state, clearing stale drafts
// whenever the key becomes locked or server-managed.
func (a *App) bindFieldSignal(f *configField, savedFn func() string) *ui.Signal[string] {
	type fieldTextState struct {
		text       string
		overridden bool
	}
	e, cf := &a.set.edit, &a.Store.Config
	isOverridden := func() bool {
		return (f.key == "wrapper.max_requests_per_second" && a.remoteServerMaxRPS() > 0) || cf.LockedBy(f.key) != ""
	}
	if isOverridden() {
		a.clearFieldDraft(f.key)
	}
	readState := func() fieldTextState {
		_ = a.sig.revConfig.Get()
		_ = a.sig.revSettingsForm.Get()
		if f.key == "wrapper.max_requests_per_second" {
			_ = a.sig.revServer.Get()
		}
		over := isOverridden()
		txt := savedFn()
		if !over {
			if draft, editing := e.text[f.key]; editing {
				txt = draft
			} else if v, refused := cf.Refused[f.key]; refused {
				txt = valueText(v)
			}
		}
		return fieldTextState{text: txt, overridden: over}
	}
	sig := ui.NewSignal(ui.Untrack(readState).text)
	ui.Watch(readState, func(v, _ fieldTextState) {
		if v.overridden && a.clearFieldDraft(f.key) {
			a.Sync()
		}
		sig.Set(v.text)
	})
	return sig
}

func (a *App) bindFieldFocus(f *configField, in *ui.TextInputElement, savedFn func() string, doCommit func()) {
	e := &a.set.edit
	hasFocus := false
	ui.OnCleanup(func() {
		if hasFocus {
			hasFocus = false
			delete(e.focus, f.key)
		}
	})
	in.OnFocus(func(focused bool) {
		was := hasFocus
		hasFocus = focused
		e.focus[f.key] = focused
		if !focused && f.confirm {
			if txt, edited := e.text[f.key]; edited && txt == ui.Untrack(savedFn) {
				delete(e.text, f.key)
				a.Sync()
			}
			return
		}
		if was && !focused && f.kind != fieldTemplate {
			doCommit()
		}
	})
}

// textField is a one-line input that sends its text with commit on Return
// or when it loses the keyboard, unless it is the saved value, disabled, or a
// template/confirm-required field (which only commits on Return or Apply).
// While it is not edited it shows saved, or the change the backend refused,
// whose reason shows under it until the text is edited.
func (a *App) textField(f *configField, savedFn func() string, width float32, off func() bool, commit func(string)) *ui.TextInputElement {
	e, cf := &a.set.edit, &a.Store.Config
	sig := a.bindFieldSignal(f, savedFn)
	box, in := fieldBoxUnitLabeled(f.key, f.Label(), sig, f.placeholder, true, f.Unit())
	if width > 0 {
		box.Style(style.Grow(0), style.Width(width))
	}
	box.Style(
		style.Background(func() style.Color {
			if off() {
				return adaptiveInk.Wash
			}
			return adaptiveInk.Raise2
		}),
		style.BorderColor(func() style.Color {
			if off() {
				return adaptiveInk.Line
			}
			return adaptiveInk.Line2
		}),
		ui.LiveOpacity(func() float32 {
			if off() {
				return 0.6
			}
			return 1
		}),
	)
	doCommit := func() {
		if ui.Untrack(off) {
			return
		}
		if txt, edited := e.text[f.key]; edited {
			delete(e.text, f.key)
			if txt != ui.Untrack(savedFn) {
				commit(txt)
				if e.errs[f.key] != "" {
					e.text[f.key] = txt
				}
			} else {
				delete(e.errs, f.key)
			}
			a.Sync()
		}
	}
	in.OnChange(func() {
		e.text[f.key] = sig.Peek()
		delete(e.errs, f.key)
		cf.ForgetRefusal(f.key)
		cf.ClearProbe(f.key)
		a.Sync()
	})
	in.OnSubmit(func() {
		doCommit()
		if e.errs[f.key] == "" {
			if c := a.uiCtx(); c != nil {
				c.Blur()
			}
		}
	})
	a.bindFieldFocus(f, in, savedFn, doCommit)
	box.Disabled(off).DimDisabled(false)
	in.Disabled(off)
	return in
}

// A saved set can arrive in either order, as JSON or as a pending edit.
func (o option) matches(v any) bool {
	if set, ok := o.value.([]string); ok {
		actual := strs(v)
		return !slices.ContainsFunc(set, func(x string) bool { return !slices.Contains(actual, x) }) &&
			!slices.ContainsFunc(actual, func(x string) bool { return !slices.Contains(set, x) })
	}
	return valueText(o.value) == valueText(v)
}

// selectField keeps fixed choices and editable presets distinct. Only a field
// explicitly accepting custom values may send text to the backend.
func (a *App) selectField(f *configField, off func() bool) {
	if f.custom {
		a.editableSelect(f, off)
		return
	}
	choices := make([]settingsChoice, 0, len(f.options))
	for _, o := range f.options {
		choices = append(choices, settingsChoice{value: valueText(o.value), label: o.Label()})
	}
	computeCur := func() string {
		v := a.configVal(f.key)
		if f.section == "music_video" {
			_ = a.sig.revDRM.Get()
			switch f.key {
			case "download.music_video_quality":
				return a.mvEffectiveQuality()
			case "download.music_video_codec":
				return a.mvEffectiveCodec()
			}
		}
		for _, o := range f.options {
			if o.matches(v) {
				return valueText(o.value)
			}
		}
		return ""
	}
	width := float32(settingsChoiceWidth)
	for _, ch := range choices {
		labelW := ui.ShapeText(ch.label, style.FontSize(12.5), 0).Width
		width = max(width, float32(math.Ceil(float64(labelW)))+2*fieldPadX+8+12+2)
	}
	curSig := ui.NewSignal(ui.Untrack(computeCur))
	ui.Watch(computeCur, func(v, _ string) { curSig.Set(v) })
	ui.Column().Style(style.Dynamic(func() style.Attr {
		if settingsRowStacked() {
			return style.Of(style.Width(style.Fill), style.Align(style.Stretch))
		}
		return style.Of(style.Align(style.End))
	})).Children(func() {
		var trigger ui.Element
		if f.key == "download.music_video_quality" {
			sel := ui.SelectBase(curSig)
			trigger = settingsSelectRichOptions(f.key, f.Label(), width, curSig, sel, func() []settingsRichChoice {
				_ = a.sig.revDRM.Get()
				_, can4K := a.effectiveDRMCaps()
				out := make([]settingsRichChoice, 0, len(f.options))
				for _, o := range f.options {
					v := valueText(o.value)
					ch := settingsRichChoice{value: v, label: o.Label()}
					if v == "2160p" && !can4K {
						ch.disabled = true
						ch.badge = locales.FieldMVNeeds4KKey()
					}
					out = append(out, ch)
				}
				return out
			}).Disabled(off)
		} else {
			trigger = settingsSelect(f.key, f.Label(), width, curSig, choices).Disabled(off)
		}
		trigger.OnChange(func() {
			chosen := curSig.Peek()
			prevVal := valueText(a.Store.Config.Value(f.key))
			for _, o := range f.options {
				if valueText(o.value) == chosen {
					a.Store.SetConfig(f.key, o.value)
					if f.key == "download.lossless_format" {
						a.set.flacPNGWarnDismissed = false
						nextVal := valueText(o.value)
						wasALAC := prevVal == "" || strings.EqualFold(prevVal, "alac")
						if wasALAC && strings.EqualFold(nextVal, "flac") {
							a.set.flacMigratePrompt = true
							if a.Store.Client() != nil && !a.Store.Upgrades.Loaded && !a.Store.Upgrades.Loading {
								a.Store.LoadUpgrades(nil)
							}
						} else if !strings.EqualFold(nextVal, "flac") {
							a.set.flacMigratePrompt = false
						}
					} else if f.key == "download.cover_format" || f.key == "download.embed_cover_format" {
						a.set.flacPNGWarnDismissed = false
					}
				}
			}
			a.Sync()
		})
	})
}

// chooseLocalFolder scopes a system picker to its original view, local
// store and field. The native dialog may outlive any of the three.
func (a *App) chooseLocalFolder(key, start string, apply func(string)) {
	s, screen := a.Store, a.Screen
	available := func() bool {
		return s != nil && s == a.Store && a.Screen == screen &&
			a.Settings.Mode == mode.Standalone && a.BrowserFiles == nil &&
			s.Config.LockedBy(key) == "" && (screen != ScreenSetup || a.su.mode == mode.Standalone)
	}
	if !available() {
		return
	}
	a.folderPickSeq++
	seq, gen := a.folderPickSeq, s.ConnGen()
	a.Act.ChooseFolder(start, func(dir string) {
		if dir == "" || seq != a.folderPickSeq || s.ConnGen() != gen || !available() {
			return
		}
		a.folderPickSeq++
		apply(dir)
	})
}

// pathField edits a folder or a file name template. A key that asks first
// shows Apply and Revert while it differs from the saved value; the others
// apply on Return or when the field loses the keyboard. A change the backend
// refused shows Revert, back to the saved value. In standalone mode the
// folders are this computer's, so a folder chooser helps.
func (a *App) pathField(f *configField, off func() bool) {
	e, cf := &a.set.edit, &a.Store.Config
	savedFn := func() string {
		return valueText(a.configVal(f.key))
	}
	renderActions := func(in *ui.TextInputElement) {
		if f.kind == fieldTemplate {
			a.templateVariables(f, in, off)
		}
		type pathBtnsKey struct {
			isOff      bool
			testing    bool
			cdnOptOpen bool
			cdnOptRun  bool
			showApply  bool
			showRev    bool
			choose     bool
		}
		ui.DynamicOn(func() pathBtnsKey {
			_ = a.sig.revConfig.Get()
			_ = a.sig.revSettingsForm.Get()
			saved := valueText(a.configVal(f.key))
			draft, edited := e.text[f.key]
			_, refused := cf.Refused[f.key]
			isOff := off()
			return pathBtnsKey{
				isOff:      isOff,
				testing:    f.probeTarget != "" && cf.Probes[f.key].Testing,
				cdnOptOpen: f.key == mediaCDNConfigKey && a.set.cdnOptOpen,
				cdnOptRun:  f.key == mediaCDNConfigKey && cf.MediaCDNOptimize.Running(),
				showApply:  !isOff && f.confirm && edited && draft != saved,
				showRev:    !isOff && refused && !edited,
				choose:     f.kind == fieldPath && a.sig.appRuntime.Get().Settings.Mode == mode.Standalone,
			}
		}, func(bk pathBtnsKey) {
			if f.key == mediaCDNConfigKey {
				verb := locales.CdnOptTrigger()
				if bk.cdnOptOpen {
					if bk.cdnOptRun {
						verb = locales.ActionCancel()
					} else {
						verb = locales.CdnOptClose()
					}
				}
				uikit.ButtonRooms(buttonPlain, verb, nil, bk.isOff, locales.CdnOptTrigger(), locales.ActionCancel(), locales.CdnOptClose()).KeepFocus().Style(style.Height(32)).OnClick(func() {
					if ui.Untrack(off) {
						return
					}
					if a.set.cdnOptOpen {
						a.Store.DismissMediaCDNCheck()
						if cf.MediaCDNOptimize.Running() {
							a.Store.CancelMediaCDNOptimize()
						}
						a.set.cdnOptOpen = false
						a.set.cdnOptAlternativesOpen = false
						a.Sync()
						return
					}
					a.set.cdnOptOpen = true
					a.set.cdnOptRetried = false
					a.Store.OpenMediaCDNOptimize(a.currentMediaCDNValue())
					a.Sync()
				})
			}
			if f.probeTarget != "" {
				verb := locales.ActionTest()
				if f.key == mediaCDNConfigKey {
					verb = locales.CdnOptTestLatency()
				}
				rooms := []string{verb, locales.ActionTesting()}
				if f.probeTarget == "remote_wrapper" {
					rooms = wrapperActionLabels()
				}
				if bk.testing {
					verb = locales.ActionTesting()
				}
				uikit.ButtonRooms(buttonPlain, verb, nil, bk.isOff || bk.testing, rooms...).KeepFocus().Style(style.Height(32)).OnClick(func() {
					if ui.Untrack(off) || cf.Probes[f.key].Testing {
						return
					}
					curVal := valueText(cf.Value(f.key))
					if draft, edited := e.text[f.key]; edited {
						curVal = draft
					}
					if f.probeTarget == "remote_wrapper" {
						tok := valueText(cf.Value("wrapper.token"))
						if draftTok, ok := e.text["wrapper.token"]; ok {
							tok = draftTok
						}
						a.Store.TestNetworkWithToken(f.key, f.probeTarget, curVal, tok)
					} else if f.probeTarget == "alac_repair_remote" {
						tok := valueText(cf.Value("download.alac_repair_remote_token"))
						if draftTok, ok := e.text["download.alac_repair_remote_token"]; ok {
							tok = draftTok
						}
						a.Store.TestNetworkWithToken(f.key, f.probeTarget, curVal, tok)
					} else {
						a.Store.TestNetwork(f.key, f.probeTarget, curVal)
					}
					a.Sync()
				})
			}
			if bk.choose {
				uikit.ButtonOff(buttonPlain, locales.ActionChooseEllipsis(), nil, bk.isOff).KeepFocus().Style(style.Height(32)).OnClick(func() {
					if ui.Untrack(off) {
						return
					}
					current := func() string {
						if draft, edited := e.text[f.key]; edited {
							return draft
						}
						return valueText(cf.Value(f.key))
					}
					start := current()
					a.chooseLocalFolder(f.key, start, func(dir string) {
						if ui.Untrack(off) || current() != start {
							return
						}
						if dir == valueText(cf.Value(f.key)) {
							a.clearFieldDraft(f.key)
							a.Sync()
							return
						}
						if f.confirm {
							a.confirmField(f, dir)
							return
						}
						a.clearFieldDraft(f.key)
						a.Store.SetConfig(f.key, dir)
						a.Sync()
					})
				})
			}
			switch {
			case bk.showApply:
				uikit.ButtonOff(buttonPrimary, locales.ActionApplyEllipsis(), nil, bk.isOff).Style(style.Height(32)).OnClick(func() {
					if ui.Untrack(off) {
						return
					}
					if draft, edited := e.text[f.key]; edited {
						a.confirmField(f, draft)
					}
				})
				button(buttonPlain, locales.ActionRevert(), nil).KeepFocus().Style(style.Height(32)).OnClick(func() {
					a.clearFieldDraft(f.key)
					a.Sync()
				})
			case bk.showRev:
				// Applying it again would be refused again: edit it, or go back.
				button(buttonPlain, locales.ActionRevert(), nil).KeepFocus().Style(style.Height(32)).OnClick(func() {
					a.clearFieldDraft(f.key)
					a.Sync()
				})
			}
		})
	}
	renderInput := func() *ui.TextInputElement {
		return a.textField(f, savedFn, 0, off, func(s string) {
			if f.confirm {
				a.confirmField(f, s)
				return
			}
			a.Store.SetConfig(f.key, s)
		})
	}
	ui.DynamicOn(a.isPhone, func(phone bool) {
		if phone {
			ui.Column().Style(style.Width(style.Fill), style.Align(style.Stretch), style.Gap(8)).Children(func() {
				in := renderInput()
				ui.Row().Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
					renderActions(in)
				})
			})
			return
		}
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			in := renderInput()
			renderActions(in)
		})
	})
	if f.key == "download.temp_dir" {
		a.storageAdviceCard()
	}

}

// Both wrapper rows reserve the same action column, even during a probe.
func wrapperActionLabels() []string {
	return []string{locales.ActionTest(), locales.ActionTesting(), locales.ActionShow(), locales.ActionHide()}
}

// The token stays masked until revealed and commits on Return or blur.
func (a *App) tokenField(f *configField, off func() bool) {
	e, cf := &a.set.edit, &a.Store.Config
	savedFn := func() string {
		return valueText(a.configVal(f.key))
	}
	sig := a.bindFieldSignal(f, savedFn)
	shown := ui.NewSignal(false)
	doCommit := func() {
		if ui.Untrack(off) {
			return
		}
		if txt, edited := e.text[f.key]; edited {
			delete(e.text, f.key)
			if txt != ui.Untrack(savedFn) {
				a.Store.SetConfig(f.key, txt)
			}
			a.Sync()
		}
	}
	ui.Row().Style(style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
		_, in := fieldBoxLabeled(f.key, f.Label(), sig, locales.FieldPasteKey(), true)
		in.Password(func() bool { return !shown.Get() })
		in.OnChange(func() {
			e.text[f.key] = sig.Peek()
			delete(e.errs, f.key)
			cf.ForgetRefusal(f.key)
			cf.ClearProbe("wrapper.address")
			a.Sync()
		})
		in.OnSubmit(func() {
			doCommit()
			if e.errs[f.key] == "" {
				if c := a.uiCtx(); c != nil {
					c.Blur()
				}
			}
		})
		a.bindFieldFocus(f, in, savedFn, doCommit)
		in.Disabled(off)
		ui.Show(func() bool {
			_ = a.sig.revConfig.Get()
			_ = a.sig.revSettingsForm.Get()
			if off() {
				return false
			}
			_, refused := cf.Refused[f.key]
			_, edited := e.text[f.key]
			return refused && !edited
		}, func() {
			button(buttonPlain, locales.ActionRevert(), nil).KeepFocus().Style(style.Height(32)).OnClick(func() {
				a.clearFieldDraft(f.key)
				a.Sync()
			})
		})
		ui.DynamicOn(shown.Get, func(visible bool) {
			label := uikit.Pick(visible, locales.ActionHide(), locales.ActionShow())
			uikit.ButtonRooms(buttonPlain, label, nil, false, wrapperActionLabels()...).Key(f.key + "-visibility").KeepFocus().Style(style.Height(32)).OnClick(func() {
				shown.Set(!shown.Peek())
			})
		})
	})
}

// withOption preserves the field's display order and sends an empty list
// instead of null when the last option is switched off.
func (f *configField) withOption(items []string, value string, enabled bool) []string {
	next := make([]string, 0, len(f.options))
	for _, opt := range f.options {
		id := valueText(opt.value)
		if (id == value && enabled) || (id != value && slices.Contains(items, id)) {
			next = append(next, id)
		}
	}
	return next
}

// setField is a row of options to switch on and off; each change applies at
// once, in the options' order.
func (a *App) setField(f *configField, off func() bool) {
	cf := &a.Store.Config
	ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(func() {
		for _, opt := range f.options {
			o := opt
			v := valueText(o.value)
			lbl := o.Label()
			isOn := func() bool {
				return slices.Contains(strs(a.configVal(f.key)), v)
			}
			b := ui.ButtonBase().Key(v).Role(ui.RoleToggleButton).Label(lbl).Checked(isOn).Disabled(off).Style(
				style.Height(28), style.Padding(0, 10, 0, 10), style.Radius(radiusControl),
				style.Align(style.Center), uikit.StPointerCursor,
				style.BorderWidth(1),
				style.Background(adaptiveInk.Raise2), style.BorderColor(adaptiveInk.Line2),
				style.Checked(style.Background(adaptiveInk.AccentSoft), style.BorderColor(adaptiveInk.Accent)),
			)
			b.OnClick(func() {
				items := strs(cf.Value(f.key))
				on := slices.Contains(items, v)
				a.Store.SetConfig(f.key, f.withOption(items, v, !on))
				a.Sync()
			})
			// The fill, border and ink say it is on; the label keeps one
			// weight, so choosing an option moves nothing.
			b.Children(func() {
				ui.Text(lbl).Style(
					style.FontSize(12.5), style.FontWeight(600),
					style.TextColor(func() style.Color {
						if isOn() {
							return adaptiveInk.Accent
						}
						return adaptiveInk.Muted
					}),
				)
			})
		}
	})
}

// confirmDialog asks before a change that cannot be taken back, or that
// makes libraries download again, applies.
func (a *App) confirmDialog() {
	e := &a.set.edit
	e.init()
	ui.Watch(func() bool {
		_ = a.sig.revSettingsForm.Get()
		_ = a.sig.revConfig.Get()
		_ = a.sig.revConn.Get()
		return e.confirm != nil && e.confirm.open && !a.confirmStale(e.confirm)
	}, func(open, _ bool) {
		if !open && e.confirm != nil && e.confirm.open && a.confirmStale(e.confirm) {
			e.closeConfirm()
			return
		}
		e.confirmSig.Set(open)
	})
	ui.Watch(e.confirmSig.Get, func(open, prev bool) {
		if prev && !open && e.confirm != nil {
			e.confirm.open = false
			e.confirm = nil
			a.Sync()
		}
	})
	a.dialogBase(e.confirmSig, func(_, panel ui.Element) {
		c := ui.Current()
		pc := e.confirm
		if pc == nil {
			return
		}
		panel.Key("confirm").Label(pc.title).Style(a.dialogWidth(460))
		if pc.danger {
			panel.Role(ui.RoleAlertDialog)
		}
		ui.Text(pc.title).Style(style.FontSize(15), style.FontWeight(650))
		bodyEl := ui.Text(pc.body).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.5))
		panel.DescribedBy(bodyEl)
		if pc.detail != "" {
			uikit.Mono(pc.detail, 12).Style(style.TextColor(adaptiveInk.Fg), style.MaxLines(3), style.Ellipsis("…"))
		}
		ui.Row().Style(style.Gap(8), style.Wrap(true), style.Justify(style.End), style.Padding(6, 0, 0, 0)).Children(func() {
			button(buttonPlain, locales.ActionCancel(), nil).OnClick(func() {
				pc.open = false
				if e.confirm == pc {
					e.confirm = nil
				}
				e.confirmSig.Set(false)
				a.Sync()
			})
			ok := button(buttonPrimary, pc.verb, nil)
			if pc.danger {
				ok.Style(style.Background(adaptiveInk.Bad))
			}
			ok.OnClick(func() {
				keyed := ok.FocusVisible()
				after := pc.afterConfirm
				wantSeq := a.inputSeq
				if !a.confirmStale(pc) {
					pc.apply()
				}
				pc.open = false
				if e.confirm == pc {
					e.confirm = nil
				}
				e.confirmSig.Set(false)
				a.Sync()
				if after != nil {
					c.Post(func() {
						if a.inputSeq == wantSeq && !c.FocusInOverlay() {
							after(keyed)
						}
					})
				}
			})
		})
	})
}
