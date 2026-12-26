package settings

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/ui/cdnopt"
	"amdl/apps/desktop/internal/ui/setupupgrade"
	uitheme "amdl/apps/desktop/internal/ui/theme"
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
	Text  map[string]string
	focus map[string]bool
	// errs is why a value was not sent, by key.
	Errs map[string]string
	// confirm is the change its dialog asks about, or nil.
	Confirm    *uikit.PendingChange
	ConfirmSig *ui.Signal[bool]
	// Connection that owns the drafts and confirmation state.
	ConnGen uint64
}

// OpenConfirm opens the confirmation dialog for pc.
func (a View) OpenConfirm(pc *uikit.PendingChange) {
	e := &a.Form().Edit
	e.Init()
	if a.Store() != nil {
		gen := a.Store().ConnGen()
		if e.ConnGen == 0 {
			e.ConnGen = gen
		}
		pc.ConnGen = gen
	}
	pc.Open = true
	e.Confirm = pc
	e.ConfirmSig.Set(true)
	a.Sync()
}

// CloseConfirm dismisses any open settings confirmation dialog.
func (e *fieldEdit) CloseConfirm() {
	if e.Confirm != nil {
		e.Confirm.Open = false
		e.Confirm = nil
	}
	if e.ConfirmSig != nil && e.ConfirmSig.Peek() {
		e.ConfirmSig.Set(false)
	}
}

// ResetForConnection drops drafts, validation errors, confirmation modals, and
// pending folder picker callbacks belonging to a previous backend connection.
func (e *fieldEdit) ResetForConnection() {
	e.CloseConfirm()
	clear(e.Text)
	clear(e.Errs)
	clear(e.focus)
}

func (a View) confirmStale(pc *uikit.PendingChange) bool {
	if pc == nil {
		return false
	}
	if a.Store() != nil && pc.ConnGen != 0 && a.Store().ConnGen() != pc.ConnGen {
		return true
	}
	return pc.ConfigKey != "" && a.Store() != nil && a.Store().Config.LockedBy(pc.ConfigKey) != ""
}

func (a View) ClearFieldDraft(key string) bool {
	e, cf := &a.Form().Edit, &a.Store().Config
	_, hadDraft := e.Text[key]
	_, hadErr := e.Errs[key]
	_, hadRefused := cf.Refused[key]
	_, hadFailed := cf.Failed[key]
	_, hadProbe := cf.Probes[key]
	delete(e.Text, key)
	delete(e.Errs, key)
	cf.ForgetRefusal(key)
	cf.ClearProbe(key)
	return hadDraft || hadErr || hadRefused || hadFailed || hadProbe
}

// confirmField asks before f takes value: a downloads folder or file names
// that tracks saved under the old one are not found by.
func (a View) confirmField(f *ConfigField, value string) {
	if a.Store().Config.LockedBy(f.Key) != "" {
		return
	}
	e := &a.Form().Edit
	e.Init()
	e.Text[f.Key] = value
	pc := &uikit.PendingChange{Detail: value, ConfigKey: f.Key,
		Title: locales.FieldConfirmNamesTitle(), Verb: locales.FieldConfirmNamesVerb(),
		Body: locales.FieldConfirmNamesBody()}
	if f.Kind == fieldPath {
		pc.Title, pc.Verb = locales.FieldConfirmFolderTitle(), locales.FieldConfirmFolderVerb()
		pc.Body = locales.FieldConfirmFolderBody()
	}
	pc.Apply = func() {
		if a.confirmStale(pc) {
			return
		}
		delete(e.Text, f.Key)
		a.Store().SetConfig(f.Key, value)
	}
	a.OpenConfirm(pc)
}

// ConfirmMoveTempDir asks before updating download.temp_dir to a suggested
// same-volume folder.
func (a View) ConfirmMoveTempDir(target string) {
	if a.Store().Config.LockedBy("download.temp_dir") != "" {
		return
	}
	e := &a.Form().Edit
	e.Init()
	pc := &uikit.PendingChange{
		Title:     locales.StorageConfirmMoveTitle(),
		Body:      locales.StorageConfirmMoveBody(),
		Verb:      locales.StorageConfirmMoveVerb(),
		Detail:    target,
		ConfigKey: "download.temp_dir",
	}
	pc.Apply = func() {
		if a.confirmStale(pc) {
			return
		}
		delete(e.Text, "download.temp_dir")
		a.Store().SetConfig("download.temp_dir", target)
	}
	a.OpenConfirm(pc)
}

func (e *fieldEdit) Init() {
	if e.Text == nil {
		e.Text, e.focus, e.Errs = map[string]string{}, map[string]bool{}, map[string]string{}
	}
	if e.ConfirmSig == nil {
		e.ConfirmSig = ui.NewSignal(e.Confirm != nil && e.Confirm.Open)
	}
}

type LocalAccountStatus uint8

const (
	localAccountOK LocalAccountStatus = iota
	localAccountMissing
	LocalAccountAllDisabled
)

// AllLocalAccountsDisabled reports whether local accounts exist and are signed
// in (AccountActive) yet every one of them is disabled (Enabled == false), with
// no active remote wrapper serving requests instead.
func AllLocalAccountsDisabled(accounts []client.Account, w *client.WrapperStatus) bool {
	if len(accounts) == 0 {
		return false
	}
	if w != nil && w.Remote != nil && w.Remote.Active && w.Remote.Ready {
		return false
	}
	hasDisabledActive := false
	for _, acc := range accounts {
		if uikit.IsUsableLocalAccount(acc) {
			return false
		}
		if acc.State == client.AccountActive && !acc.Enabled && !acc.Locked && !acc.NeedsLogin && !acc.DeviceLimitReached {
			hasDisabledActive = true
		}
	}
	return hasDisabledActive
}

// LocalAccountState distinguishes three account states for settings notices:
// usable local account (OK), signed-in accounts all disabled (AllDisabled),
// and no signed-in local account (Missing).
func (a View) LocalAccountState() LocalAccountStatus {
	if a.Store() == nil {
		return localAccountOK
	}
	sv := &a.Store().Server
	if sv.Accounts != nil {
		hasDisabledActive := false
		for _, acct := range sv.Accounts {
			if uikit.IsUsableLocalAccount(acct) {
				return localAccountOK
			}
			if acct.State == client.AccountActive && !acct.Enabled && !acct.Locked && !acct.NeedsLogin && !acct.DeviceLimitReached {
				hasDisabledActive = true
			}
		}
		if hasDisabledActive {
			return LocalAccountAllDisabled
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

// ComputeLocalAccountMissing reports whether the backend has answered
// wrapper/account state and currently has no usable local Apple account.
func (a View) ComputeLocalAccountMissing() bool {
	return a.LocalAccountState() != localAccountOK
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

func (a View) remoteCaps() *client.RemoteCapabilities {
	if a.Store() == nil {
		return nil
	}
	w := a.Store().Server.Wrapper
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

func RemoteCapsSupportsLicense(caps *client.RemoteCapabilities) bool {
	return remoteCapsSupportsLicenseType(caps, drm.KindWidevine) || remoteCapsSupportsLicenseType(caps, drm.KindPlayReady)
}

func (a View) drmKindSupported(kind drm.Kind) bool {
	if !a.LocalAccountMissing() {
		return true
	}
	caps := a.remoteCaps()
	return caps != nil && caps.WebPlayback && remoteCapsSupportsLicenseType(caps, kind)
}

func (a View) EffectiveDRMCaps() (hasEnabled, can4K bool) {
	if a.Store() == nil || !a.DrmPoolSupported() {
		return false, false
	}
	if !a.LocalAccountMissing() {
		return a.Store().DRM.Capabilities.HasEnabled, a.Store().DRM.Capabilities.Can4K
	}
	// Subscribe to server revisions so live license_drm_types changes update 4K eligibility.
	_ = a.RevServer().Get()
	if len(a.Store().DRM.Credentials) == 0 {
		return a.Store().DRM.Capabilities.HasEnabled, a.Store().DRM.Capabilities.Can4K
	}
	for _, c := range a.Store().DRM.Credentials {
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

func (a View) ComputeClassicSupported() bool {
	if !a.ComputeLocalAccountMissing() {
		return true
	}
	caps := a.remoteCaps()
	return caps != nil && caps.Classic
}

func (a View) ComputeMVSupported() bool {
	if !a.ComputeLocalAccountMissing() {
		return true
	}
	caps := a.remoteCaps()
	if caps == nil {
		return false
	}
	return caps.Classic || (caps.WebPlayback && (caps.MVFairPlayKey || RemoteCapsSupportsLicense(caps)))
}

func (a View) ComputeDRMPoolSupported() bool {
	if !a.ComputeLocalAccountMissing() {
		return true
	}
	caps := a.remoteCaps()
	return caps != nil && caps.WebPlayback && RemoteCapsSupportsLicense(caps)
}

// LocalAccountMissing subscribes to the root-owned noLocalAccount signal so
// unrelated Server polls (errors, active workers, stats) do not wake Settings
// field bindings and child scope disposals never orphan the subscription.
func (a View) LocalAccountMissing() bool {
	a.EnsureSignals()
	return a.NoLocalAccount().Get()
}

func (a View) ComputeLibrarySyncBusy() bool {
	return a.Store() != nil && a.Store().LibrarySyncEnabling()
}

func (a View) ComputeSyncMasterUnloaded() bool {
	return a.Store() == nil || (a.Store().Server.Accounts == nil && a.Store().Server.Wrapper == nil)
}

func (a View) LibrarySyncBusy() bool {
	a.EnsureSignals()
	_ = a.LibrarySyncBusySignal().Get()
	return a.ComputeLibrarySyncBusy()
}

func (a View) syncMasterUnloaded() bool {
	a.EnsureSignals()
	_ = a.SyncMasterUnloaded().Get()
	return a.ComputeSyncMasterUnloaded()
}

func (a View) ClassicSupported() bool {
	a.EnsureSignals()
	return a.ClassicCapable().Get()
}

func (a View) classicMissing() bool { return !a.ClassicSupported() }

func (a View) MvSupported() bool {
	a.EnsureSignals()
	return a.MvCapable().Get()
}

func (a View) mvMissing() bool { return !a.MvSupported() }

func (a View) DrmPoolSupported() bool {
	a.EnsureSignals()
	return a.DrmPoolCapable().Get()
}

func (a View) drmPoolMissing() bool { return !a.DrmPoolSupported() }

// FieldOff reports when a prerequisite is missing. A dependent group hides
// its children together, while standalone controls stay visible and dim.
func (a View) FieldOff(f *ConfigField) bool {
	if f.Kind == FieldALACBroken || f.Key == "download.alac_escape_repair" {
		on, _ := a.ConfigVal("download.check_integrity").(bool)
		return !on
	}
	if f.Key == "download.alac_repair_remote_url" || f.Key == "download.alac_repair_remote_token" {
		on, _ := a.ConfigVal("download.check_integrity").(bool)
		remoteOn, _ := a.ConfigVal("download.alac_repair_remote_enabled").(bool)
		return !on || !remoteOn
	}
	if f.section == "library_sync" || f.Key == "download.radio_duration_seconds" {
		if a.LocalAccountMissing() {
			return true
		}
	}
	if f.Key == "library_sync.enabled" {
		if a.LibrarySyncBusy() {
			return true
		}
		if on, _ := a.ConfigVal(f.Key).(bool); !on && a.syncMasterUnloaded() {
			return true
		}
	}
	if f.section == "music_video" && !a.MvSupported() {
		return true
	}
	if f.Key == "wrapper.max_requests_per_second" && a.RemoteServerMaxRPS() > 0 {
		return true
	}
	switch f.Key {
	case "download.alac_max_sample_rate", "download.alac_max_bit_depth", "download.lossless_format":
		return !slices.Contains(uikit.Strs(a.ConfigVal("download.quality_priority")), "alac")
	case "download.embed_cover_size", "download.embed_cover_format":
		on, _ := a.ConfigVal("download.embed_cover").(bool)
		return !on
	case "download.motion_cover_quality":
		return len(uikit.Strs(a.ConfigVal("download.motion_cover_files"))) == 0
	case "download.lyrics_timing", "download.lyrics_extras":
		on, _ := a.ConfigVal("download.embed_lyrics").(bool)
		override := "download.lyrics_file_timing"
		if f.Key == "download.lyrics_extras" {
			override = "download.lyrics_file_extras"
		}
		return !on && (!slices.Contains(uikit.Strs(a.ConfigVal("download.lyrics_files")), "lrc") || uikit.ValueText(a.ConfigVal(override)) != "")
	case "download.lyrics_file_timing", "download.lyrics_file_extras":
		return !slices.Contains(uikit.Strs(a.ConfigVal("download.lyrics_files")), "lrc")
	case "library_sync.interval_minutes":
		on, _ := a.ConfigVal("library_sync.enabled").(bool)
		return !on
	case "download.music_video_codec":
		return a.MvEffectiveQuality() == "2160p"
	case "download.music_video_dynamic_range":
		return a.MvEffectiveCodec() == "h264"
	}
	return false
}

// FieldHidden reports a field that has nothing to set now. The storefront
// applies only while no account is known, so it shows only once the
// accounts list is read and empty, together with the sign-in.
func (a View) FieldHidden(f *ConfigField) bool {
	if a.BrowserFiles() != nil && f.Key == "download.temp_dir" {
		return true // Scratch storage belongs to the browser, not a host path.
	}
	if f.Key == "catalog.default_storefront" {
		sv := &a.Store().Server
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

// LockTooltip explains why a field is locked and how to unlock it.
func LockTooltip(src string) string {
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
	if tip := LockTooltip(src); tip != "" {
		row = row.Tooltip(tip)
	}
	row.Children(func() {
		ui.Icon(uitheme.IcLock).Style(style.FontSize(11), style.TextColor(uitheme.AdaptiveInk.Faint))
		uikit.Mono(lockLabel(src), 10.5).Style(style.TextColor(uitheme.AdaptiveInk.Faint))
	})
}

// FieldRow is one field: its label, and its help where it has one, on the
// left, the control on the right, or under them for the wide ones.
func (a View) FieldRow(f *ConfigField) {
	if a.BrowserFiles() != nil && f.Key == "download.overwrite_existing" {
		// Don't change the section's hidden mask: that would remount all
		// file settings instead of animating just the dependent row.
		a.SettingsChildren(func() bool {
			s := a.Form().BrowserFiles
			return s != nil && s.Get().Supported && s.Get().State == "granted"
		}, func() { a.childFieldRow(f) })
		return
	}
	a.settingsFieldRow(f, false)
}
func (a View) childFieldRow(f *ConfigField) { a.settingsFieldRow(f, true) }

func (a View) settingsFieldRow(f *ConfigField, child bool) {
	if a.BrowserFiles() != nil && f.Key == "download.downloads_dir" {
		a.BrowserFilesRow(a.BrowserFiles())
		return
	}
	c := ui.Current()
	a.EnsureSignals()
	a.Form().Edit.Init()
	cf := &a.Store().Config
	lockedBy := func() string {
		_ = a.RevConfig().Get()
		return cf.LockedBy(f.Key)
	}
	off := a.controlOff(f)
	wide := f.Kind == fieldPath || f.Kind == fieldTemplate || f.Kind == fieldList
	compactSwitch := f.Kind == FieldSwitch || f.Kind == FieldALACBroken
	stacked := func() bool {
		if wide || compactSwitch {
			return false
		}
		if f.Kind == fieldNumber {
			return a.IsPhone()
		}
		return uikit.SettingsRowStacked()
	}
	row := ui.Column().Key(f.Key).Style(
		style.Gap(10), style.Padding(10, 0), style.MinHeight(uikit.SettingsRowHeight), style.Justify(style.Center),
	)
	if f.Kind == FieldSelect || f.Kind == fieldNumber || f.Kind == fieldText || f.Kind == fieldToken {
		row.Style(style.Padding(8, 0))
	}
	if f.Key == cdnopt.MediaCDNConfigKey {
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
		if f.Kind == fieldText || f.Kind == fieldToken {
			line.Style(a.settingsInputColumns())
		}
		line.Children(func() {
			ui.Column().Style(style.MinWidth(0), style.Gap(2), uikit.SettingsLabelOpacity(off), style.Dynamic(func() style.Attr {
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
						_ = a.RevConfig().Get()
						_ = a.RevSettingsForm().Get()
						curVal := uikit.ValueText(a.ConfigVal(f.Key))
						if draft, edited := a.Form().Edit.Text[f.Key]; edited {
							curVal = draft
						}
						if p, ok := cf.Probes[f.Key]; ok && p.Done && p.Value == curVal {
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
								ui.Icon(uitheme.IcCheck).Style(style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.OK), style.NoShrink(true))
								ui.Text(msg).Style(style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.OK), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
							})
							return
						}
						friendlyErr := friendlyProbeErr(pk.err)
						ui.Row().Style(style.Gap(4), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Tooltip(pk.err).Children(func() {
							ui.Icon(uitheme.IcCross).Style(style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.Bad), style.NoShrink(true))
							ui.Text(friendlyErr).Style(style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.Bad), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
						})
					})
				}
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true), style.MinWidth(0)).Children(func() {
					label := ui.Text(f.Label()).TooltipTruncated().Style(style.FontSize(13), style.FontWeight(600), style.Dynamic(func() style.Attr {
						if stacked() || a.IsPhone() {
							return style.Of(style.Shrink(1), style.MinWidth(0), style.SingleLine(false), style.LineHeight(1.3))
						}
						return style.Of(style.Shrink(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
					}))
					if child {
						label.Style(uikit.ChildLabel())
					}
					ui.DynamicOn(lockedBy, func(src string) {
						if src != "" {
							lockChip(src)
						}
					})
					// A save that lands quickly shows nothing: the word would
					// only flash.
					ui.Show(func() bool {
						_ = a.RevConfig().Get()
						since, ok := cf.SavingFor(f.Key, c.Now())
						if !ok {
							return false
						}
						return a.Waited(true, c.Now().Add(-since))
					}, func() {
						ui.Text(locales.FieldSaving()).Style(style.FontSize(11.5), style.TextColor(uitheme.AdaptiveInk.Faint), style.NoShrink(true))
					})
					if f.probeTarget != "" {
						renderProbe()
					}
				})
				if f.Key == "download.downloads_dir" || f.Key == "download.temp_dir" {
					a.FolderState(f.Key)
				} else if f.HelpValFn != nil {
					helpFn := func() string { return f.HelpValFn(a.ConfigVal(f.Key)) }
					uikit.SettingsHelp(helpFn)
				} else if f.Key == "download.radio_duration_seconds" {
					uikit.SettingsHelp(func() string {
						if a.LocalAccountMissing() {
							return locales.SettingsRequiresLocalAccount()
						}
						return f.Help()
					})
				} else if f.Key == "wrapper.max_requests_per_second" {
					uikit.SettingsHelp(func() string {
						_ = a.RevServer().Get()
						if a.RemoteServerMaxRPS() > 0 {
							return locales.FieldWrapperRateLimitServerManaged()
						}
						return f.Help()
					})
				} else if help != "" {
					uikit.SettingsHelp(func() string { return help })
				}
			})
			if !wide {
				a.fieldControl(f, off)
			}
		})
		if wide {
			a.fieldControl(f, off)
		}
		if f.Key == cdnopt.MediaCDNConfigKey {
			a.MediaCDNOptimizerDrawer(off)
		}
		if f.Kind == fieldTemplate {
			a.templateExample(f)
		}
		errMsg := func() string {
			_ = a.RevConfig().Get()
			_ = a.RevSettingsForm().Get()
			if f.Key == "wrapper.max_requests_per_second" {
				_ = a.RevServer().Get()
				if a.RemoteServerMaxRPS() > 0 {
					return ""
				}
			}
			if msg := a.Form().Edit.Errs[f.Key]; msg != "" {
				return msg
			}
			return cf.Failed[f.Key]
		}
		ui.Show(func() bool { return errMsg() != "" }, func() {
			errStyle := []style.Attr{style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Bad), style.LineHeight(1.45), a.RevealMotion()}
			if f.Key == cdnopt.MediaCDNConfigKey {
				errStyle = append(errStyle, style.Padding(10, 0, 0, 0))
			}
			ui.Text(errMsg).Style(errStyle...)
		})
		switch f.Key {
		case "download.lossless_format":
			a.losslessFormatNotes(f)
		case "download.embed_cover_format":
			a.flacPNGWarningBanner(f.Key)
		}
	})
}

func (a View) RemoteServerMaxRPS() float64 {
	if a.Store() == nil {
		return 0
	}
	w := a.Store().Server.Wrapper
	if w == nil || w.Remote == nil || !w.Remote.Active || !w.Remote.Ready || w.Remote.Limits == nil {
		return 0
	}
	if w.Remote.Limits.MaxRequestsPerSecond > 0 {
		return w.Remote.Limits.MaxRequestsPerSecond
	}
	return 0
}

func (a View) flacSelected() bool {
	return strings.EqualFold(uikit.ValueText(a.ConfigVal("download.lossless_format")), "flac")
}

// Place conversion guidance below its selector when FLAC is selected.
func (a View) losslessFormatNotes(f *ConfigField) {
	ui.Show(a.flacSelected, func() {
		ui.Row().Style(style.Justify(style.End), a.SettingsReveal()).Children(func() {
			uikit.SettingsHelp(locales.FieldLosslessFormatHelp)
		})
	})
	a.flacPNGWarningBanner(f.Key)
	a.flacMigrationPromptBanner(f)
}

func (a View) flacPNGWarningBanner(fieldKey string) {
	ui.Show(func() bool {
		_ = a.RevConfig().Get()
		_ = a.RevSettingsForm().Get()
		if a.Form().FlacPNGWarnDismissed {
			return false
		}
		if !a.flacSelected() {
			return false
		}
		effectiveFmt := uikit.ValueText(a.ConfigVal("download.embed_cover_format"))
		if effectiveFmt == "" {
			effectiveFmt = uikit.ValueText(a.ConfigVal("download.cover_format"))
		}
		if !strings.EqualFold(effectiveFmt, "png") && !strings.EqualFold(effectiveFmt, config.CoverFormatJPG100) {
			return false
		}
		if embed, ok := a.ConfigVal("download.embed_cover").(bool); ok && !embed {
			return false
		}
		return true
	}, func() {
		uikit.InlineBanner("flac-png-warn-"+fieldKey, uikit.BannerWarn,
			style.Padding(7, 10, 7, 11),
			a.SettingsReveal(),
		).Children(func() {
			ui.Icon(uitheme.IcWarn).Style(style.FontSize(13.5), style.TextColor(uitheme.AdaptiveInk.Warn), style.NoShrink(true))
			ui.Text(locales.FieldFLACPNGWarning()).Style(
				style.Grow(1), style.Shrink(1), style.MinWidth(0),
				style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Warn), style.LineHeight(1.45),
			)
			ui.Show(func() bool {
				_ = a.RevConfig().Get()
				return a.Store().Config.LockedBy("download.embed_cover_format") == ""
			}, func() {
				uikit.Button(uikit.ButtonPlain, locales.FieldFLACPNGSwitchJPEG(), nil).Key("switch-cover-jpeg-"+fieldKey).Style(
					style.Height(28), style.Padding(0, 10), style.NoShrink(true),
				).OnClick(func() {
					a.Store().SetConfig("download.embed_cover_format", "jpg")
					a.Sync()
				})
			})
			ui.ButtonBase().Key("dismiss-flac-png-warn-"+fieldKey).Label(locales.ActionClose()).Style(
				style.Width(26), style.Height(26), style.Radius(uitheme.RadiusInner),
				style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
				style.Cursor(style.CursorPointer), style.Hover(style.Background(uitheme.AdaptiveInk.Wash)),
			).OnClick(func() {
				a.Form().FlacPNGWarnDismissed = true
				a.Sync()
			}).Children(func() {
				ui.Icon(uitheme.IcCross).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted))
			})
		})
	})
}

func (a View) flacMigrationPromptBanner(f *ConfigField) {
	show := func() bool {
		_ = a.RevConfig().Get()
		_ = a.RevServer().Get()
		_ = a.RevSettingsForm().Get()
		if !a.flacSelected() {
			return false
		}
		if a.FieldOff(f) {
			return false
		}
		t := a.UpgradeTool(client.UpgradeToolALACToFLAC)
		if t != nil && (t.State == client.UpgradeStateRunning || t.State == client.UpgradeStateScanning) {
			return true
		}
		if !a.Form().FlacMigratePrompt {
			return false
		}
		if t != nil && (t.State == client.UpgradeStateDone || (t.Probe != nil && t.Probe.Actionable == 0)) {
			return false
		}
		return true
	}
	ui.Show(show, func() {
		uikit.InlineBanner("flac-migrate-prompt", uikit.BannerAccent,
			style.Padding(7, 10, 7, 11),
			a.SettingsReveal(),
		).Children(func() {
			ui.Icon(uitheme.IcBolt).Style(style.FontSize(13.5), style.TextColor(uitheme.AdaptiveInk.Accent), style.NoShrink(true))
			ui.Text(func() string {
				_ = a.RevServer().Get()
				if t := a.UpgradeTool(client.UpgradeToolALACToFLAC); t != nil {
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
				style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Fg), style.LineHeight(1.45),
			)
			ui.DynamicOn(func() bool {
				_ = a.RevServer().Get()
				t := a.UpgradeTool(client.UpgradeToolALACToFLAC)
				return t != nil && (t.State == client.UpgradeStateRunning || t.State == client.UpgradeStateScanning)
			}, func(active bool) {
				openLbl := locales.FieldFLACMigrateOpenGuide()
				progLbl := locales.SettingsMigrationsViewProgress()
				lbl := openLbl
				if active {
					lbl = progLbl
				}
				uikit.ButtonRooms(uikit.ButtonPlain, lbl, nil, false, openLbl, progLbl).Key("open-flac-migration-guide").Style(
					style.Height(28), style.Padding(0, 10), style.NoShrink(true),
				).OnClick(func() {
					a.OpenUpgradeToolGuide(client.UpgradeToolALACToFLAC, false)
				})
				if !active {
					ui.ButtonBase().Key("dismiss-flac-migrate-prompt").Label(locales.ActionClose()).Style(
						style.Width(26), style.Height(26), style.Radius(uitheme.RadiusInner),
						style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
						style.Cursor(style.CursorPointer), style.Hover(style.Background(uitheme.AdaptiveInk.Wash)),
					).OnClick(func() {
						a.Form().FlacMigratePrompt = false
						a.Sync()
					}).Children(func() {
						ui.Icon(uitheme.IcCross).Style(style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted))
					})
				}
			})
		})
	})
}

func (a View) fieldControl(f *ConfigField, off func() bool) {
	cf := &a.Store().Config
	switch f.Kind {
	case FieldALACBroken:
		enabled := func() bool { return !slices.Contains(uikit.Strs(a.ConfigVal(f.Key)), AlacBrokenTagName) }
		on := ui.NewSignal(ui.Untrack(enabled))
		ui.Watch(enabled, func(v, _ bool) { on.Set(v) })
		uikit.Toggle(AlacBrokenTagName, on, f.Label()).Disabled(off).OnChange(func() {
			a.setEmbeddedTag(AlacBrokenTagName, on.Peek())
		})
	case FieldSwitch:
		initOn, _ := cf.Value(f.Key).(bool)
		sig := ui.NewSignal(initOn)
		ui.Watch(func() bool {
			on, _ := a.ConfigVal(f.Key).(bool)
			return on
		}, func(v, _ bool) {
			sig.Set(v)
		})
		uikit.Toggle(f.Key, sig, f.Label()).Disabled(off).OnChange(func() {
			next := sig.Peek()
			if f.Key == "library_sync.enabled" && next {
				sig.Set(false)
				if a.ComputeLibrarySyncBusy() || a.ComputeSyncMasterUnloaded() {
					return
				}
				a.OpenSyncGuide(setupupgrade.SyncGuideFromMaster, "")
				return
			}
			if f.Key == "download.embed_cover" {
				a.Form().FlacPNGWarnDismissed = false
			}
			a.Store().SetConfig(f.Key, next)
			a.Sync()
		})
	case FieldSelect:
		a.selectField(f, off)
	case fieldNumber:
		e := &a.Form().Edit
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			ui.Show(func() bool {
				_ = a.RevConfig().Get()
				_ = a.RevSettingsForm().Get()
				if off() {
					return false
				}
				if e.Errs[f.Key] != "" {
					return true
				}
				_, refused := cf.Refused[f.Key]
				_, edited := e.Text[f.Key]
				return refused && !edited
			}, func() {
				uikit.Button(uikit.ButtonPlain, locales.ActionRevert(), nil).Key(f.Key + "-revert").KeepFocus().Style(style.Height(32)).OnClick(func() {
					a.ClearFieldDraft(f.Key)
					a.Sync()
				})
			})
			in := a.textField(f, func() string {
				if f.Key == "wrapper.max_requests_per_second" {
					_ = a.RevServer().Get()
					if serverMax := a.RemoteServerMaxRPS(); serverMax > 0 {
						return strconv.FormatFloat(serverMax, 'f', -1, 64)
					}
				}
				return uikit.ValueText(a.ConfigVal(f.Key))
			}, numberWidth(f), off, func(s string) {
				n, err := strconv.Atoi(s)
				switch {
				case err != nil || n < f.min || (f.max > 0 && n > f.max):
					a.Form().Edit.Errs[f.Key] = rangeText(f)
				default:
					a.Store().SetConfig(f.Key, n)
				}
			})
			in.OnTextKey(func(k ui.TextKey) bool {
				if k.Mods != 0 || k.Key != ui.KeyEscape {
					return false
				}
				_, edited := e.Text[f.Key]
				_, refused := cf.Refused[f.Key]
				if !edited && !refused && e.Errs[f.Key] == "" {
					return false
				}
				a.ClearFieldDraft(f.Key)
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
func numberWidth(f *ConfigField) float32 {
	digits := numberDigits
	if f.max > 0 {
		digits = max(len(strconv.Itoa(f.max)), minNumberDigits)
	}
	w := ui.ShapeText(strings.Repeat("0", digits), style.Of(style.Font(uitheme.MonoFont), style.FontSize(12)), 0).Width
	w += 2*uikit.FieldPadX + 4
	if unit := f.Unit(); unit != "" {
		u := ui.ShapeText(unit, style.FontSize(12), 0).Width
		w += uikit.FieldUnitGap + u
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

func rangeText(f *ConfigField) string {
	if f.max > 0 {
		return locales.FieldRangeBetween(f.min, f.max)
	}
	return locales.FieldRangeAtLeast(f.min)
}

// bindFieldSignal keeps a text/token field's signal aligned with saved,
// draft, refused, and server/lock-overridden state, clearing stale drafts
// whenever the key becomes locked or server-managed.
func (a View) bindFieldSignal(f *ConfigField, savedFn func() string) *ui.Signal[string] {
	type fieldTextState struct {
		text       string
		overridden bool
	}
	e, cf := &a.Form().Edit, &a.Store().Config
	isOverridden := func() bool {
		return (f.Key == "wrapper.max_requests_per_second" && a.RemoteServerMaxRPS() > 0) || cf.LockedBy(f.Key) != ""
	}
	if isOverridden() {
		a.ClearFieldDraft(f.Key)
	}
	readState := func() fieldTextState {
		_ = a.RevConfig().Get()
		_ = a.RevSettingsForm().Get()
		if f.Key == "wrapper.max_requests_per_second" {
			_ = a.RevServer().Get()
		}
		over := isOverridden()
		txt := savedFn()
		if !over {
			if draft, editing := e.Text[f.Key]; editing {
				txt = draft
			} else if v, refused := cf.Refused[f.Key]; refused {
				txt = uikit.ValueText(v)
			}
		}
		return fieldTextState{text: txt, overridden: over}
	}
	sig := ui.NewSignal(ui.Untrack(readState).text)
	ui.Watch(readState, func(v, _ fieldTextState) {
		if v.overridden && a.ClearFieldDraft(f.Key) {
			a.Sync()
		}
		sig.Set(v.text)
	})
	return sig
}

func (a View) bindFieldFocus(f *ConfigField, in *ui.TextInputElement, savedFn func() string, doCommit func()) {
	e := &a.Form().Edit
	hasFocus := false
	ui.OnCleanup(func() {
		if hasFocus {
			hasFocus = false
			delete(e.focus, f.Key)
		}
	})
	in.OnFocus(func(focused bool) {
		was := hasFocus
		hasFocus = focused
		e.focus[f.Key] = focused
		if !focused && f.confirm {
			if txt, edited := e.Text[f.Key]; edited && txt == ui.Untrack(savedFn) {
				delete(e.Text, f.Key)
				a.Sync()
			}
			return
		}
		if was && !focused && f.Kind != fieldTemplate {
			doCommit()
		}
	})
}

// textField is a one-line input that sends its text with commit on Return
// or when it loses the keyboard, unless it is the saved value, disabled, or a
// template/confirm-required field (which only commits on Return or Apply).
// While it is not edited it shows saved, or the change the backend refused,
// whose reason shows under it until the text is edited.
func (a View) textField(f *ConfigField, savedFn func() string, width float32, off func() bool, commit func(string)) *ui.TextInputElement {
	e, cf := &a.Form().Edit, &a.Store().Config
	sig := a.bindFieldSignal(f, savedFn)
	box, in := uikit.FieldBoxUnitLabeled(f.Key, f.Label(), sig, f.placeholder, true, f.Unit())
	if width > 0 {
		box.Style(style.Grow(0), style.Width(width))
	}
	box.Style(
		style.Background(func() style.Color {
			if off() {
				return uitheme.AdaptiveInk.Wash
			}
			return uitheme.AdaptiveInk.Raise2
		}),
		style.BorderColor(func() style.Color {
			if off() {
				return uitheme.AdaptiveInk.Line
			}
			return uitheme.AdaptiveInk.Line2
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
		if txt, edited := e.Text[f.Key]; edited {
			delete(e.Text, f.Key)
			if txt != ui.Untrack(savedFn) {
				commit(txt)
				if e.Errs[f.Key] != "" {
					e.Text[f.Key] = txt
				}
			} else {
				delete(e.Errs, f.Key)
			}
			a.Sync()
		}
	}
	in.OnChange(func() {
		e.Text[f.Key] = sig.Peek()
		delete(e.Errs, f.Key)
		cf.ForgetRefusal(f.Key)
		cf.ClearProbe(f.Key)
		a.Sync()
	})
	in.OnSubmit(func() {
		doCommit()
		if e.Errs[f.Key] == "" {
			if c := a.UiCtx(); c != nil {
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
		actual := uikit.Strs(v)
		return !slices.ContainsFunc(set, func(x string) bool { return !slices.Contains(actual, x) }) &&
			!slices.ContainsFunc(actual, func(x string) bool { return !slices.Contains(set, x) })
	}
	return uikit.ValueText(o.value) == uikit.ValueText(v)
}

// selectField keeps fixed choices and editable presets distinct. Only a field
// explicitly accepting custom values may send text to the backend.
func (a View) selectField(f *ConfigField, off func() bool) {
	if f.custom {
		a.editableSelect(f, off)
		return
	}
	choices := make([]uikit.SettingsChoice, 0, len(f.options))
	for _, o := range f.options {
		choices = append(choices, uikit.SettingsChoice{Value: uikit.ValueText(o.value), Label: o.Label()})
	}
	computeCur := func() string {
		v := a.ConfigVal(f.Key)
		if f.section == "music_video" {
			_ = a.RevDRM().Get()
			switch f.Key {
			case "download.music_video_quality":
				return a.MvEffectiveQuality()
			case "download.music_video_codec":
				return a.MvEffectiveCodec()
			}
		}
		for _, o := range f.options {
			if o.matches(v) {
				return uikit.ValueText(o.value)
			}
		}
		return ""
	}
	width := float32(uikit.SettingsChoiceWidth)
	for _, ch := range choices {
		labelW := ui.ShapeText(ch.Label, style.FontSize(12.5), 0).Width
		width = max(width, float32(math.Ceil(float64(labelW)))+2*uikit.FieldPadX+8+12+2)
	}
	curSig := ui.NewSignal(ui.Untrack(computeCur))
	ui.Watch(computeCur, func(v, _ string) { curSig.Set(v) })
	ui.Column().Style(style.Dynamic(func() style.Attr {
		if uikit.SettingsRowStacked() {
			return style.Of(style.Width(style.Fill), style.Align(style.Stretch))
		}
		return style.Of(style.Align(style.End))
	})).Children(func() {
		var trigger ui.Element
		if f.Key == "download.music_video_quality" {
			sel := ui.SelectBase(curSig)
			trigger = uikit.SettingsSelectRichOptions(f.Key, f.Label(), width, curSig, sel, func() []uikit.SettingsRichChoice {
				_ = a.RevDRM().Get()
				_, can4K := a.EffectiveDRMCaps()
				out := make([]uikit.SettingsRichChoice, 0, len(f.options))
				for _, o := range f.options {
					v := uikit.ValueText(o.value)
					ch := uikit.SettingsRichChoice{Value: v, Label: o.Label()}
					if v == "2160p" && !can4K {
						ch.Disabled = true
						ch.Badge = locales.FieldMVNeeds4KKey()
					}
					out = append(out, ch)
				}
				return out
			}).Disabled(off)
		} else {
			trigger = uikit.SettingsSelect(f.Key, f.Label(), width, curSig, choices).Disabled(off)
		}
		trigger.OnChange(func() {
			chosen := curSig.Peek()
			prevVal := uikit.ValueText(a.Store().Config.Value(f.Key))
			for _, o := range f.options {
				if uikit.ValueText(o.value) == chosen {
					a.Store().SetConfig(f.Key, o.value)
					if f.Key == "download.lossless_format" {
						a.Form().FlacPNGWarnDismissed = false
						nextVal := uikit.ValueText(o.value)
						wasALAC := prevVal == "" || strings.EqualFold(prevVal, "alac")
						if wasALAC && strings.EqualFold(nextVal, "flac") {
							a.Form().FlacMigratePrompt = true
							if a.Store().Client() != nil && !a.Store().Upgrades.Loaded && !a.Store().Upgrades.Loading {
								a.Store().LoadUpgrades(nil)
							}
						} else if !strings.EqualFold(nextVal, "flac") {
							a.Form().FlacMigratePrompt = false
						}
					} else if f.Key == "download.cover_format" || f.Key == "download.embed_cover_format" {
						a.Form().FlacPNGWarnDismissed = false
					}
				}
			}
			a.Sync()
		})
	})
}

// ChooseLocalFolder scopes a system picker to its original view, local
// store and field. The native dialog may outlive any of the three.
func (a View) ChooseLocalFolder(key, start string, apply func(string)) {
	s, screen := a.Store(), a.Screen()
	available := func() bool {
		return s != nil && s == a.Store() && a.Screen() == screen &&
			a.Settings().Mode == mode.Standalone && a.BrowserFiles() == nil &&
			s.Config.LockedBy(key) == "" && (screen != uikit.ScreenSetup || a.Su().Mode == mode.Standalone)
	}
	if !available() {
		return
	}
	(*a.FolderPickSeq())++
	seq, gen := (*a.FolderPickSeq()), s.ConnGen()
	a.Actions().ChooseFolder(start, func(dir string) {
		if dir == "" || seq != (*a.FolderPickSeq()) || s.ConnGen() != gen || !available() {
			return
		}
		(*a.FolderPickSeq())++
		apply(dir)
	})
}

// pathField edits a folder or a file name template. A key that asks first
// shows Apply and Revert while it differs from the saved value; the others
// apply on Return or when the field loses the keyboard. A change the backend
// refused shows Revert, back to the saved value. In standalone mode the
// folders are this computer's, so a folder chooser helps.
func (a View) pathField(f *ConfigField, off func() bool) {
	e, cf := &a.Form().Edit, &a.Store().Config
	savedFn := func() string {
		return uikit.ValueText(a.ConfigVal(f.Key))
	}
	renderActions := func(in *ui.TextInputElement) {
		if f.Kind == fieldTemplate {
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
			_ = a.RevConfig().Get()
			_ = a.RevSettingsForm().Get()
			saved := uikit.ValueText(a.ConfigVal(f.Key))
			draft, edited := e.Text[f.Key]
			_, refused := cf.Refused[f.Key]
			isOff := off()
			return pathBtnsKey{
				isOff:      isOff,
				testing:    f.probeTarget != "" && cf.Probes[f.Key].Testing,
				cdnOptOpen: f.Key == cdnopt.MediaCDNConfigKey && a.Form().CdnOptOpen,
				cdnOptRun:  f.Key == cdnopt.MediaCDNConfigKey && cf.MediaCDNOptimize.Running(),
				showApply:  !isOff && f.confirm && edited && draft != saved,
				showRev:    !isOff && refused && !edited,
				choose:     f.Kind == fieldPath && a.RuntimeSettings().Mode == mode.Standalone,
			}
		}, func(bk pathBtnsKey) {
			if f.Key == cdnopt.MediaCDNConfigKey {
				verb := locales.CdnOptTrigger()
				if bk.cdnOptOpen {
					if bk.cdnOptRun {
						verb = locales.ActionCancel()
					} else {
						verb = locales.CdnOptClose()
					}
				}
				uikit.ButtonRooms(uikit.ButtonPlain, verb, nil, bk.isOff, locales.CdnOptTrigger(), locales.ActionCancel(), locales.CdnOptClose()).KeepFocus().Style(style.Height(32)).OnClick(func() {
					if ui.Untrack(off) {
						return
					}
					if a.Form().CdnOptOpen {
						a.Store().DismissMediaCDNCheck()
						if cf.MediaCDNOptimize.Running() {
							a.Store().CancelMediaCDNOptimize()
						}
						a.Form().CdnOptOpen = false
						a.Form().CdnOptAlternativesOpen = false
						a.Sync()
						return
					}
					a.Form().CdnOptOpen = true
					a.Form().CdnOptRetried = false
					a.Store().OpenMediaCDNOptimize(a.CurrentMediaCDNValue())
					a.Sync()
				})
			}
			if f.probeTarget != "" {
				verb := locales.ActionTest()
				if f.Key == cdnopt.MediaCDNConfigKey {
					verb = locales.CdnOptTestLatency()
				}
				rooms := []string{verb, locales.ActionTesting()}
				if f.probeTarget == "remote_wrapper" {
					rooms = WrapperActionLabels()
				}
				if bk.testing {
					verb = locales.ActionTesting()
				}
				uikit.ButtonRooms(uikit.ButtonPlain, verb, nil, bk.isOff || bk.testing, rooms...).KeepFocus().Style(style.Height(32)).OnClick(func() {
					if ui.Untrack(off) || cf.Probes[f.Key].Testing {
						return
					}
					curVal := uikit.ValueText(cf.Value(f.Key))
					if draft, edited := e.Text[f.Key]; edited {
						curVal = draft
					}
					if f.probeTarget == "remote_wrapper" {
						tok := uikit.ValueText(cf.Value("wrapper.token"))
						if draftTok, ok := e.Text["wrapper.token"]; ok {
							tok = draftTok
						}
						a.Store().TestNetworkWithToken(f.Key, f.probeTarget, curVal, tok)
					} else if f.probeTarget == "alac_repair_remote" {
						tok := uikit.ValueText(cf.Value("download.alac_repair_remote_token"))
						if draftTok, ok := e.Text["download.alac_repair_remote_token"]; ok {
							tok = draftTok
						}
						a.Store().TestNetworkWithToken(f.Key, f.probeTarget, curVal, tok)
					} else {
						a.Store().TestNetwork(f.Key, f.probeTarget, curVal)
					}
					a.Sync()
				})
			}
			if bk.choose {
				uikit.ButtonOff(uikit.ButtonPlain, locales.ActionChooseEllipsis(), nil, bk.isOff).KeepFocus().Style(style.Height(32)).OnClick(func() {
					if ui.Untrack(off) {
						return
					}
					current := func() string {
						if draft, edited := e.Text[f.Key]; edited {
							return draft
						}
						return uikit.ValueText(cf.Value(f.Key))
					}
					start := current()
					a.ChooseLocalFolder(f.Key, start, func(dir string) {
						if ui.Untrack(off) || current() != start {
							return
						}
						if dir == uikit.ValueText(cf.Value(f.Key)) {
							a.ClearFieldDraft(f.Key)
							a.Sync()
							return
						}
						if f.confirm {
							a.confirmField(f, dir)
							return
						}
						a.ClearFieldDraft(f.Key)
						a.Store().SetConfig(f.Key, dir)
						a.Sync()
					})
				})
			}
			switch {
			case bk.showApply:
				uikit.ButtonOff(uikit.ButtonPrimary, locales.ActionApplyEllipsis(), nil, bk.isOff).Style(style.Height(32)).OnClick(func() {
					if ui.Untrack(off) {
						return
					}
					if draft, edited := e.Text[f.Key]; edited {
						a.confirmField(f, draft)
					}
				})
				uikit.Button(uikit.ButtonPlain, locales.ActionRevert(), nil).KeepFocus().Style(style.Height(32)).OnClick(func() {
					a.ClearFieldDraft(f.Key)
					a.Sync()
				})
			case bk.showRev:
				// Applying it again would be refused again: edit it, or go back.
				uikit.Button(uikit.ButtonPlain, locales.ActionRevert(), nil).KeepFocus().Style(style.Height(32)).OnClick(func() {
					a.ClearFieldDraft(f.Key)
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
			a.Store().SetConfig(f.Key, s)
		})
	}
	ui.DynamicOn(a.IsPhone, func(phone bool) {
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
	if f.Key == "download.temp_dir" {
		a.StorageAdviceCard()
	}

}

// Both wrapper rows reserve the same action column, even during a probe.
func WrapperActionLabels() []string {
	return []string{locales.ActionTest(), locales.ActionTesting(), locales.ActionShow(), locales.ActionHide()}
}

// The token stays masked until revealed and commits on Return or blur.
func (a View) tokenField(f *ConfigField, off func() bool) {
	e, cf := &a.Form().Edit, &a.Store().Config
	savedFn := func() string {
		return uikit.ValueText(a.ConfigVal(f.Key))
	}
	sig := a.bindFieldSignal(f, savedFn)
	shown := ui.NewSignal(false)
	doCommit := func() {
		if ui.Untrack(off) {
			return
		}
		if txt, edited := e.Text[f.Key]; edited {
			delete(e.Text, f.Key)
			if txt != ui.Untrack(savedFn) {
				a.Store().SetConfig(f.Key, txt)
			}
			a.Sync()
		}
	}
	ui.Row().Style(style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
		_, in := uikit.FieldBoxLabeled(f.Key, f.Label(), sig, locales.FieldPasteKey(), true)
		in.Password(func() bool { return !shown.Get() })
		in.OnChange(func() {
			e.Text[f.Key] = sig.Peek()
			delete(e.Errs, f.Key)
			cf.ForgetRefusal(f.Key)
			cf.ClearProbe("wrapper.address")
			a.Sync()
		})
		in.OnSubmit(func() {
			doCommit()
			if e.Errs[f.Key] == "" {
				if c := a.UiCtx(); c != nil {
					c.Blur()
				}
			}
		})
		a.bindFieldFocus(f, in, savedFn, doCommit)
		in.Disabled(off)
		ui.Show(func() bool {
			_ = a.RevConfig().Get()
			_ = a.RevSettingsForm().Get()
			if off() {
				return false
			}
			_, refused := cf.Refused[f.Key]
			_, edited := e.Text[f.Key]
			return refused && !edited
		}, func() {
			uikit.Button(uikit.ButtonPlain, locales.ActionRevert(), nil).KeepFocus().Style(style.Height(32)).OnClick(func() {
				a.ClearFieldDraft(f.Key)
				a.Sync()
			})
		})
		ui.DynamicOn(shown.Get, func(visible bool) {
			label := uikit.Pick(visible, locales.ActionHide(), locales.ActionShow())
			uikit.ButtonRooms(uikit.ButtonPlain, label, nil, false, WrapperActionLabels()...).Key(f.Key + "-visibility").KeepFocus().Style(style.Height(32)).OnClick(func() {
				shown.Set(!shown.Peek())
			})
		})
	})
}

// withOption preserves the field's display order and sends an empty list
// instead of null when the last option is switched off.
func (f *ConfigField) withOption(items []string, value string, enabled bool) []string {
	next := make([]string, 0, len(f.options))
	for _, opt := range f.options {
		id := uikit.ValueText(opt.value)
		if (id == value && enabled) || (id != value && slices.Contains(items, id)) {
			next = append(next, id)
		}
	}
	return next
}

// setField is a row of options to switch on and off; each change applies at
// once, in the options' order.
func (a View) setField(f *ConfigField, off func() bool) {
	cf := &a.Store().Config
	ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(func() {
		for _, opt := range f.options {
			o := opt
			v := uikit.ValueText(o.value)
			lbl := o.Label()
			isOn := func() bool {
				return slices.Contains(uikit.Strs(a.ConfigVal(f.Key)), v)
			}
			b := ui.ButtonBase().Key(v).Role(ui.RoleToggleButton).Label(lbl).Checked(isOn).Disabled(off).Style(
				style.Height(28), style.Padding(0, 10, 0, 10), style.Radius(uitheme.RadiusControl),
				style.Align(style.Center), uikit.StPointerCursor,
				style.BorderWidth(1),
				style.Background(uitheme.AdaptiveInk.Raise2), style.BorderColor(uitheme.AdaptiveInk.Line2),
				style.Checked(style.Background(uitheme.AdaptiveInk.AccentSoft), style.BorderColor(uitheme.AdaptiveInk.Accent)),
			)
			b.OnClick(func() {
				items := uikit.Strs(cf.Value(f.Key))
				on := slices.Contains(items, v)
				a.Store().SetConfig(f.Key, f.withOption(items, v, !on))
				a.Sync()
			})
			// The fill, border and ink say it is on; the label keeps one
			// weight, so choosing an option moves nothing.
			b.Children(func() {
				ui.Text(lbl).Style(
					style.FontSize(12.5), style.FontWeight(600),
					style.TextColor(func() style.Color {
						if isOn() {
							return uitheme.AdaptiveInk.Accent
						}
						return uitheme.AdaptiveInk.Muted
					}),
				)
			})
		}
	})
}

// confirmDialog asks before a change that cannot be taken back, or that
// makes libraries download again, applies.
func (a View) confirmDialog() {
	e := &a.Form().Edit
	e.Init()
	ui.Watch(func() bool {
		_ = a.RevSettingsForm().Get()
		_ = a.RevConfig().Get()
		_ = a.RevConn().Get()
		return e.Confirm != nil && e.Confirm.Open && !a.confirmStale(e.Confirm)
	}, func(open, _ bool) {
		if !open && e.Confirm != nil && e.Confirm.Open && a.confirmStale(e.Confirm) {
			e.CloseConfirm()
			return
		}
		e.ConfirmSig.Set(open)
	})
	ui.Watch(e.ConfirmSig.Get, func(open, prev bool) {
		if prev && !open && e.Confirm != nil {
			e.Confirm.Open = false
			e.Confirm = nil
			a.Sync()
		}
	})
	a.DialogBase(e.ConfirmSig, func(_, panel ui.Element) {
		c := ui.Current()
		pc := e.Confirm
		if pc == nil {
			return
		}
		panel.Key("confirm").Label(pc.Title).Style(a.DialogWidth(460))
		if pc.Danger {
			panel.Role(ui.RoleAlertDialog)
		}
		ui.Text(pc.Title).Style(style.FontSize(15), style.FontWeight(650))
		bodyEl := ui.Text(pc.Body).Style(style.FontSize(12.5), style.TextColor(uitheme.AdaptiveInk.Muted), style.LineHeight(1.5))
		panel.DescribedBy(bodyEl)
		if pc.Detail != "" {
			uikit.Mono(pc.Detail, 12).Style(style.TextColor(uitheme.AdaptiveInk.Fg), style.MaxLines(3), style.Ellipsis("…"))
		}
		ui.Row().Style(style.Gap(8), style.Wrap(true), style.Justify(style.End), style.Padding(6, 0, 0, 0)).Children(func() {
			uikit.Button(uikit.ButtonPlain, locales.ActionCancel(), nil).OnClick(func() {
				pc.Open = false
				if e.Confirm == pc {
					e.Confirm = nil
				}
				e.ConfirmSig.Set(false)
				a.Sync()
			})
			ok := uikit.Button(uikit.ButtonPrimary, pc.Verb, nil)
			if pc.Danger {
				ok.Style(style.Background(uitheme.AdaptiveInk.Bad))
			}
			ok.OnClick(func() {
				keyed := ok.FocusVisible()
				after := pc.AfterConfirm
				wantSeq := a.InputSeq()
				if !a.confirmStale(pc) {
					pc.Apply()
				}
				pc.Open = false
				if e.Confirm == pc {
					e.Confirm = nil
				}
				e.ConfirmSig.Set(false)
				a.Sync()
				if after != nil {
					c.Post(func() {
						if a.InputSeq() == wantSeq && !c.FocusInOverlay() {
							after(keyed)
						}
					})
				}
			})
		})
	})
}
