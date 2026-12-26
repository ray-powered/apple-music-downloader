// Package ui builds the desktop app's screens with MyGo's native UI, to the
// design canvas: home with its one field for links and catalog search, the
// queue with the album-lit "downloading now" hero, the album page, settings,
// system, the menu bar panel, and their empty, loading and error states, dark
// and light.
package ui

import (
	"context"
	"time"

	"github.com/SyngUp/amcore-hiro-go/cloudlibrary"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/cliinstall"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/motion"
	"amdl/apps/desktop/internal/setup"
	"amdl/apps/desktop/internal/shareext"
	"amdl/apps/desktop/internal/shell"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/updater"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/fontpack"
	"amdl/internal/themes"
)

// Screen is a page of the main window.
type Screen int

// Screens. Home, the zero Screen, is the one the window opens on.
const (
	ScreenHome Screen = iota
	ScreenQueue
	ScreenSettings
	// ScreenAlbum is the one page of an album and of a download (OpenAlbum,
	// OpenJob).
	ScreenAlbum
	// ScreenSetup checks and installs what a mode needs (OpenSetup).
	ScreenSetup
	// ScreenLibrary is amdl's records and the Apple Music library.
	ScreenLibrary
	// ScreenRecognize identifies songs from audio clips.
	ScreenRecognize
)

// Actions are what the screens ask of the app around them.
type Actions interface {
	// ApplySettings saves the settings and, when the mode or its address
	// changed, connects again.
	ApplySettings(s mode.Settings)
	// TestServer runs a connection test and hands its checks back on the UI
	// thread.
	TestServer(address string, done func([]mode.Check))
	// Reveal shows a file or folder of the backend's machine in the file
	// manager, when it is this computer.
	Reveal(path string)
	// CopyText puts text on the clipboard.
	CopyText(s string)
	// ClipboardText returns the plain text or URLs currently on the clipboard.
	ClipboardText() string
	// ChooseFolder asks for a folder of this computer, starting at start,
	// and hands it to done on the UI thread unless the user cancels.
	ChooseFolder(start string, done func(dir string))
	// ShowWindow brings the main window forward, closing the tray panel.
	ShowWindow()
	// FitPanel sizes the tray panel to its content's height in DIPs.
	FitPanel(height float32)
	// Starting reports a standalone backend that is starting, and StartErr
	// why the last start failed.
	Starting() bool
	StartErr() string
	// Shared names the backend another program on this computer runs, such
	// as amdl service, which standalone mode uses instead of its own; "" when
	// the app runs its own.
	Shared() string
	// Reconnect connects to the backend the settings name again, restarting
	// the one standalone mode runs, so that it picks up a guest or a tool
	// installed since it started.
	Reconnect()
	// ChooseFile asks for a file of this computer and hands it to done on
	// the UI thread unless the user cancels.
	ChooseFile(title string, done func(path string))
	// ExportRuleJSON saves a rule on the client. Cancellation returns false, nil.
	ExportRuleJSON(filename, data string, done func(saved bool, err error))
	// ExportDiagnostics exports a sanitized troubleshooting .zip bundle off the
	// UI thread (native save dialog on desktop, browser file download on
	// js/wasm), calling done on the UI thread with the saved path or filename,
	// or an error message (both empty if cancelled).
	ExportDiagnostics(done func(path, err string))
	// ExportPortableConfig downloads portable preferences JSON from the backend
	// and saves it on the client (native save dialog or browser download).
	// Both arguments are empty when the user cancels.
	ExportPortableConfig(done func(savedName, errText string))
	// ImportPortableConfig picks a portable preferences JSON file on the client
	// and posts it to POST /api/v1/config/import, updating the store snapshot.
	// cancelled is true when the user dismisses the file picker.
	ImportPortableConfig(done func(res client.ConfigImportResult, cancelled bool, errText string))
	// CanManageLocalCredentials reports whether in-process local account
	// credential export, import, and locked-account reset are available
	// (true only when Desktop owns its embedded backend).
	CanManageLocalCredentials() bool
	// ExportAccountBundle exports validated plaintext credentials for selector
	// into a user-chosen .zip file (0600 permissions) off the UI thread.
	// Both arguments are empty when cancelled.
	ExportAccountBundle(selector, defaultName string, done func(savedName, errText string))
	// ImportAccountBundle opens a native file picker (.zip or raw .json files)
	// and imports the account in-process.
	ImportAccountBundle(done func(res AccountImportResult))
	// ImportWrapperDir opens a native folder picker for a legacy Wrapper or
	// Native Lite data directory and imports the account in-process.
	ImportWrapperDir(done func(res AccountImportResult))
	// ResetLockedAccount explicitly removes confirmed credential files for a
	// locked account in-process so the user can sign in again.
	ResetLockedAccount(selector string, done func(errText string))
	// OpenURL opens a web page in the browser.
	OpenURL(url string)
	// ChosenLocale returns the explicit locale chosen by the user, or "" while
	// following the system language.
	ChosenLocale() string
	// SetLocale switches the app's UI language at once ("" follows the system).
	SetLocale(tag string)
	// ClearLegacyWrapper removes pre-2.4 local wrapper leftovers off the UI
	// thread, starts the clean embedded backend, and calls done on the UI
	// thread with "" on success or an error string on failure.
	ClearLegacyWrapper(done func(err string))
	// SkipLegacyWrapper dismisses the v2.4 upgrade guide without modifying the
	// existing wrapper config and starts the backend as configured.
	SkipLegacyWrapper()
	// CLIStatus returns the current desktop-bundled `amdl` CLI install status.
	CLIStatus() cliinstall.Status
	// InstallCLI installs the desktop-bundled `amdl` CLI into PATH off the UI
	// thread, calling done on the UI thread with the refreshed status and any
	// error message (empty on success or user cancellation).
	InstallCLI(force bool, done func(cliinstall.Status, string))
	// UninstallCLI removes the desktop-installed `amdl` CLI off the UI thread,
	// calling done on the UI thread with the refreshed status and any error.
	UninstallCLI(done func(cliinstall.Status, string))
	// ShareExtensionStatus returns the cached macOS Share Extension status.
	ShareExtensionStatus() shareext.Status
	// SetShareExtensionEnabled enables or disables the bundled macOS Share
	// Extension off the UI thread, calling done on the UI thread with the
	// refreshed status and any error message.
	SetShareExtensionEnabled(enabled bool, done func(shareext.Status, string))
	// OpenShareExtensionSettings opens macOS System Settings directly on the
	// Sharing extensions list.
	OpenShareExtensionSettings()
	// FontPackStatus returns the optional IBM Plex Sans SC/JP pack status.
	FontPackStatus() fontpack.Status
	// InstallFontPack downloads and verifies the optional IBM Plex Sans SC/JP pack.
	InstallFontPack()
	// UninstallFontPack removes the managed font pack cache.
	UninstallFontPack()
	// PlexFontsReady reports whether IBM Plex Sans SC/JP faces are loaded.
	PlexFontsReady() bool
	// RedeemWrapperTicket exchanges a one-time connect ticket at
	// POST <server>/connect/redeem off the UI thread (only after explicit user
	// confirmation) and calls done on the UI thread.
	RedeemWrapperTicket(server, ticket string, done func(WrapperRedeemResult))
}

// WrapperConnectRequest holds a validated amdl://wrapper/connect deep link
// awaiting explicit user confirmation before any network I/O or config write.
type WrapperConnectRequest struct {
	Server string // canonical validated base URL (e.g. https://hm.amdl.dev)
	Host   string // authoritative host shown in confirmation UI (e.g. hm.amdl.dev)
	Ticket string // one-time ticket (ticket mode)
	Token  string // static bearer token (direct mode)
	Name   string // optional display label hint only
}

// WrapperRedeemResult reports the outcome of POST <server>/connect/redeem.
type WrapperRedeemResult struct {
	Address      string
	Token        string
	Name         string
	Tier         string
	ServerMaxRPS float64
	HTTPStatus   int
	Err          string
}

// LocalBackendState describes this computer's local backend on disk without
// creating or mutating any files.
type LocalBackendState struct {
	Initialized  bool
	DownloadsDir string
}

// AccountImportResult reports the outcome of an in-process account credential
// bundle import.
type AccountImportResult struct {
	Cancelled      bool
	Exists         bool
	AccountID      string
	AccountName    string
	Region         string
	Warnings       []string
	Err            string
	RetryOverwrite func(done func(AccountImportResult))
}

// PickedAudioFile represents one local audio file picked or dropped for Apple
// Music Cloud Library upload. Native desktop builds supply Path (streamed
// lazily from disk); browser/Wasm builds and tests supply Data in memory.
type PickedAudioFile struct {
	Name       string
	Path       string
	Data       []byte
	Size       int64
	SHA256Hex  string
	Probed     cloudlibrary.UploadMetadata
	HasArtwork bool
	Artwork    []byte
}

// AudioSelection is the normalized result of selecting files, choosing an
// album folder, or dropping files/folders from the OS.
type AudioSelection struct {
	Files       []PickedAudioFile
	FolderName  string
	FolderCover []byte
	Skipped     int
	Truncated   bool
	Err         string
}

// App is the main window's view and the state of its screens. Use it on the
// UI thread.
type App struct {
	cloud           *cloudForm
	sig             appSignals
	sideWidthFn     func() float32
	lastToastLocale string

	Store *store.Store
	Art   *artwork.Cache
	// Motion plays motion covers; nil shows the stills only.
	Motion   *motion.Cache
	Settings mode.Settings
	Dirs     mode.Dirs
	Act      Actions
	// Setup checks and installs what standalone mode needs here.
	Setup *setup.Setup
	// Updater checks for and installs desktop app updates.
	Updater *updater.Updater
	// Player is shared by desktop and Wasm hosts that provide playback.
	Player *Playback
	// AppVersion holds the running desktop build's version string (preferring
	// mygo.App.Version() over buildinfo.Get().Version) for release welcome
	// titles and last-seen persistence.
	AppVersion string
	// Theme overrides the system appearance for screenshots: "light",
	// "dark", or "" to follow the settings.
	Theme string
	// NoMotion shows stills in place of motion covers, for a render of the
	// view beside its window.
	NoMotion bool
	// Opaque is set while the desktop asks for opaque surfaces (Reduce
	// Transparency, Windows's transparency effects off): the sidebar draws
	// its own ground over the window's material.
	Opaque bool
	// Demo is set while the app runs the demo (package demo): there is no
	// backend of this computer to offer.
	Demo bool
	// BrowserConsole is set while the app runs as the production /wasm/ web
	// console hosted by amdl serve. Desktop-only controls (standalone mode,
	// cross-origin URL editor, local filesystem reveal/export) stay hidden and
	// a switch back to the classic web console is offered.
	BrowserConsole bool
	// SwitchToClassicConsole switches a BrowserConsole session back to
	// ../console/ and updates the server preference cookie.
	SwitchToClassicConsole func()
	// The public standalone browser host runs a real backend, unlike Demo.
	BrowserDemo *BrowserDemo
	// BrowserFiles replaces host path editors only for in-browser backends.
	BrowserFiles *BrowserFiles
	// InspectLocalBackend probes whether this computer's local embedded
	// backend database is already initialized and reads its persisted download
	// folder without mutating files on disk (nil on browser/demo builds).
	InspectLocalBackend func() LocalBackendState
	// MarkWASMWelcomeSeen records the current AMDL version in this browser's
	// localStorage once the user dismisses the first-time WASM console welcome.
	MarkWASMWelcomeSeen func(version string)
	// MarkBrowserSetupDone records in localStorage that the self-hosted
	// standalone browser app completed or skipped its first-run setup screen.
	MarkBrowserSetupDone func()
	// NotifyPermission reports the browser's HTML5 notification capability and
	// permission state (nil on native desktop builds).
	NotifyPermission func() shell.NotifyPermission
	// RequestNotifyPermission triggers Notification.requestPermission inside
	// the active user gesture and invokes done on the UI thread.
	RequestNotifyPermission func(done func(shell.NotifyPermission))
	// PickImageFile opens a native or browser file chooser for PNG/JPEG/WebP
	// theme background images and invokes done on the UI thread.
	PickImageFile func(done func(name, contentType string, data []byte, err string))
	// PickCoverImageFile opens a native or browser file chooser for JPEG/PNG
	// cloud upload cover artwork (up to 32 MiB) and invokes done on the UI thread.
	PickCoverImageFile func(done func(name, contentType string, data []byte, err string))
	// PickDRMFile opens a native or browser file chooser for PlayReady (.prd)
	// or Widevine (.wvd) device credentials and invokes done on the UI thread.
	PickDRMFile func(done func(name string, data []byte, err string))
	// PickAudioFiles opens a native or browser multi-file chooser for
	// M4A/MP3/FLAC audio files to upload to Apple Music Cloud Library.
	PickAudioFiles func(done func(AudioSelection))
	// PickAudioFolder opens a native or browser folder chooser and recursively
	// scans M4A/MP3/FLAC audio files inside the selected folder(s).
	PickAudioFolder func(done func(AudioSelection))
	// ScanAudioPaths recursively scans OS-dropped file and folder paths off
	// the UI thread and invokes done on the UI thread.
	ScanAudioPaths func(paths []string, done func(AudioSelection))
	// PickRecognizeFile opens a native or browser file chooser for audio/video
	// clips to recognize and invokes done on the UI thread.
	PickRecognizeFile func(done func(name string, data []byte, err string))
	// ReadRecognizePath reads a local dropped file path off the UI thread.
	ReadRecognizePath func(path string, done func(name string, data []byte, err string))
	// DecodeRecognizeAudio optionally decodes audio to 16 kHz mono PCM on the
	// client (used in browser Wasm to avoid uploading raw audio files).
	DecodeRecognizeAudio func(ctx context.Context, name string, data []byte, done func(pcm []int16, err string))
	// StartAudioCapture begins live 16 kHz mono capture from either the
	// microphone or system loopback audio and returns an idempotent stop
	// function that immediately releases the hardware input.
	StartAudioCapture func(source AudioCaptureSource, onChunk func(pcm []int16, level float32), onError func(msg string)) (stop func(), err error)
	// CanCaptureSystemAudio reports whether system (or browser tab) audio
	// loopback capture is supported on the current platform/OS version.
	CanCaptureSystemAudio func() bool
	// SystemAudioIsTabOnly indicates browser getDisplayMedia primarily targets
	// a browser tab (macOS/Linux Chromium) rather than whole-OS system audio.
	SystemAudioIsTabOnly bool
	// micStop holds the active capture stop handle, if any.
	micStop            func(resumePlayer bool)
	micSeq             uint64
	micPlayback        recognizePlayback
	recognizeSource    AudioCaptureSource
	recognizeSourceSet bool
	// DemoScenario, when non-nil in interactive demo / WASM builds (never in
	// -shots or tests), handles switching upgrade guide showcase scenarios.
	DemoScenario func(name string)
	// DemoActiveScenario names the active interactive demo scenario pill.
	DemoActiveScenario string
	// PageMotion moves the album page in and out over the screen it opens
	// from (flight.go), glides shared search groups between Overview and a
	// single group (groupMotion), and slides independent segmented views
	// between tabs (switch_motion.go); without it the screens change at once,
	// as tests need, whose clock stands still between Advances.
	PageMotion bool
	// EdgeFades fades the scroll containers' edges (scrollArea) through a
	// shader, which a GPU draws in no time and a headless Tester runs on
	// the CPU many times slower than the rest of a frame: tests that look
	// at the edges set it.
	EdgeFades bool
	// FlatBackdrop leaves the backdrop's lit discs out (widgets.Backdrop's
	// Flat), whose shader a headless Tester runs on the CPU for every pixel
	// of every frame, a frame's most part: tests that do not look at the
	// light set it.
	FlatBackdrop bool

	Screen Screen
	// trail holds the screens Back returns to, kept in sync with navStack for
	// callers and tests that inspect the screen-level breadcrumb.
	trail []Screen
	// navStack holds the full multi-level browsing return stack (including
	// source albums, playlists, artists, and their scroll positions).
	navStack []navEntry
	// savedHomeView keeps an open Home album/playlist/artist view and its
	// return stack alive when the user switches to another sidebar tab and
	// switches back to Home.
	savedHomeView *navSnapshot
	navEpoch      uint64 // Epoch when this page opened, before a possible cursor reset.
	// Only opaque browser entry IDs index the bounded in-memory history.
	routeStates      map[string]*navSnapshot
	routeStateOrder  []string
	curRouteStateKey string
	// pendingScrolls restores saved scroll offsets once a restored scroll
	// container finishes its first layout pass with MaxY > 0.
	pendingScrolls map[string]pendingScrollTarget
	// pageKey is the album and download the album screen last opened on,
	// albumSeen the album's download as it was then (followAlbumJob),
	// openedByJob records whether the screen was opened directly via OpenJob,
	// and fromLibraryAlbum marks an album opened from the Apple Library tab
	// whose Hit.TrackCount is a saved-song subset count until SearchReady.
	pageKey          string
	albumSeen        string
	openedByJob      bool
	albumCatalogOnly bool
	fromLibraryAlbum bool
	openRowSeq       uint64
	copiedURL        string
	copiedAt         time.Time
	// fly is the album page's way in and out.
	fly flight
	// queueHeroCoverEl tracks the mounted Queue hero cover so Backdrop can
	// composite its soft drop shadow in float32 before dithering (0-FBO).
	queueHeroCoverEl   ui.Element
	mainBackdropShadow widgets.BackdropShadowSource
	growBackdropShadow widgets.BackdropShadowSource
	// tune is how the album page grows, which the tuning panel changes.
	tune motionTune
	// Tab is the queue's filter, and tabShown the one its list last read for.
	Tab      int
	tabShown int
	qf       queueForm

	// winW is the window's width as last built; compact is set while the
	// page is narrower than compactContent. openNarrow is set while the
	// user keeps the sidebar open in a window too narrow for it.
	winW       float32
	compact    bool
	openNarrow bool

	// ScrollbarsAlways shows the scroll thumbs at all times, as the desktop
	// does where its setting says so; otherwise they show while a list
	// moves (scrollbars).
	ScrollbarsAlways bool
	// scrolls are the places of the scroll containers by key, scrollSeen
	// where each was last built, and scrolledAt when one last moved.
	scrolls       map[string]*ui.ScrollState
	scrollSeen    map[string]float32
	scrolledAt    time.Time
	appliedThemes map[*ui.Context]appliedTheme
	darkMemos     map[*ui.Context]*ui.Memo[bool]
	wallLive      map[*ui.Context]*wallpaperLiveState
	backdropLit   *ui.Memo[bool]

	albumList       *ui.ScrollState
	albumListKey    string
	discReveal      discRevealState
	activityList    *ui.ScrollState
	activityListKey string
	lib             libraryForm

	artistConfirmOpen bool
	artistConfirm     artistDownloadConfirm
	// artistReturn remembers the non-Home screen that jumped directly into an
	// artist view (via openArtistDirect) so Back shows and returns to that screen.
	artistReturn         Screen
	artistReturnTrail    []Screen
	artistReturnDetailID string
	// field is home's field, and fieldTxt its text, which follows the
	// store's Omni.Text.
	field    *ui.TextAreaElement
	fieldTxt string
	// fieldDrawn is the height the field was dragged to, in DIPs, which it
	// keeps whatever its text until it empties; 0 while it fits its text.
	fieldDrawn float32
	// docked is whether home's field was at the top as home last built it,
	// and dockedAt when it last went there.
	docked   bool
	dockedAt time.Time
	// focusField asks home to put the keyboard in its field as it builds
	// it, in the view that does: a render beside the window binds the
	// field too, which an unaddressed Handle.Focus refuses.
	focusField            bool
	set                   settingsForm
	mobileSettingsPending string
	su                    setupForm
	// searchSel is the HitKey of the hit the search acts on; searchReveal
	// scrolls it into view once, after the keyboard moved it. searchKeyed
	// is set while the keys chose it, which rings it: one chosen otherwise,
	// as the album Back returns to, is only where the keys go on from.
	searchSel          string
	searchReveal       bool
	searchKeyed        bool
	searchColAnchor    float64
	searchColAnchorSet bool
	// searchHitEls maps active layer + hit key to each mounted result card's
	// primary focusable button so roving tabindex and arrow keys move real
	// keyboard focus directly between cards. tabsTrack/activeTab and artistBack
	// connect the top bar into the same vertical flow; tabsKeyed/backKeyed show
	// their focus ring when entered via Up even if focus arrived after a click.
	searchHitEls       map[string]ui.Element
	tabsTrack          ui.Element
	activeTab          ui.Element
	artistBack         ui.Element
	focusGrid          bool
	focusTabs          bool
	focusArtistBack    bool
	tabsKeyed          bool
	backKeyed          bool
	artistOpenedByKeys bool
	// Detail/sidebar/screen focus handoff state for accessible navigation.
	rootEl                ui.Element
	inputSeq              uint64
	tabSeq                uint64
	lastInputKey          ui.Key
	lastInputMods         ui.Modifiers
	gridFocusSeq          uint64
	albumFocusSeq         uint64
	setupFocusSeq         uint64
	albumBackEl           ui.Element
	focusAlbumBack        bool
	albumOpenedByKeys     bool
	detailReturnStack     []detailReturnTarget
	nextDetailReturn      detailReturnTarget
	hasNextDetailReturn   bool
	pendingDetailReturn   *detailReturnTarget
	pendingDetailReturnTo Screen
	backKeyedReturn       bool
	sidebarNavEl          map[Screen]ui.Element
	sidebarFooterEl       ui.Element
	// Setup/upgrade dialog and rule/hook delete return-focus tracking.
	setupReturnKey        string
	setupReturnKeyed      bool
	setupCloseKeyed       bool
	pendingReturnKey      string
	pendingReturnKeyed    bool
	pendingReturnSeq      uint64
	ruleAddBtn            ui.Element
	ruleMoreBtns          map[string]ui.Element
	pendingRuleDeleteID   string
	pendingRuleFocus      []string
	pendingRuleFocusKeyed bool
	hookAddBtn            ui.Element
	hookToggleBtn         ui.Element
	hookMoreBtns          map[string]ui.Element
	pendingHookDeleteName string
	pendingHookFocus      []string
	pendingHookFocusKeyed bool
	// searchWidth is the results container's last laid-out width, in DIPs,
	// so 2D grid navigation uses the exact rendered column count.
	searchWidth float32
	// keys are the window and panel shortcuts' actions (shortcuts, Panel).
	keys struct{ toggle, field, home, queue, library, settings, tune, panelPaste func() }
	// searchSlide and artistSlide drive unified 140 ms directional micro-slides
	// for search single-group/region switches and artist shelf switches;
	// overviewGlide scopes Overview <-> single-group shared-element transitions
	// to active tab switches so resizes and sidebar slides never lag or overlap.
	searchSlide   searchSlideState
	overviewGlide overviewGlideState
	artistSlide   artistSlideState
	// artistFly moves an artist's avatar between its search tile and the
	// inline artist header while the two views crossfade.
	artistFly artistFlight
	// texts keeps the words lists made, for the frames after (words),
	// scoped to textsLocale so locale switches never show stale cached strings.
	texts       texts
	textsLocale string
	// deleting is the job whose delete waits for its dialog's answer;
	// deleteOpen keeps the dialog up.
	deleting   *store.Job
	deleteOpen bool
	// removing is the record whose removal waits for its dialog's answer;
	// removeOpen keeps the dialog up.
	removing   *store.Record
	removeOpen bool
	// clearAsk is the bulk queue/history clear waiting for its dialog's answer;
	// clearOpen keeps the dialog up.
	clearAsk  *queueClearAsk
	clearOpen bool
	// asking is the download whose sheet is up, or nil.
	asking *downloadAsk
	// qd is a queued job dragged through Up next.
	qd queueDrag
	// linkOver is set while links dragged from another app are over the
	// window; dropping is the dropped link being looked up since
	// dropSince, tracked by monotonic request id dropSeq and store
	// connection generation dropConnGen.
	linkOver    bool
	fileOver    bool
	dropping    string
	dropSince   time.Time
	dropSeq     uint64
	dropConnGen uint64
	// A native folder picker can outlive a screen or a setup mode switch.
	folderPickSeq uint64
	// routeJobSeq fences asynchronous #/queue/<jobID> deep-link loads so stale
	// responses never override newer user or browser navigation.
	routeJobSeq     uint64
	routeJobPending bool
	routeJobEpoch   uint64
	routeResolveSeq uint64
	// hookAsk is the hook sheet that is up, or nil.
	hookAsk *hookSheet
	// ruleAsk is the processing-rule sheet that is up, or nil.
	ruleAsk *ruleSheet
	// updateNotesOpen shows the in-app structured release notes dialog.
	updateNotesOpen bool
	wrapperConnect  *wrapperConnectState
	// nowShown is the job the sidebar's now card shows, kept while the
	// card closes after it.
	nowShown *store.Job
	// nowHandoff holds the just-finished running job briefly while a queued
	// job is about to be claimed by the backend worker (typically 1-16ms),
	// preventing a 1-frame latestHero flash and sidebar nowSlot bounce.
	nowHandoff      *store.Job
	nowHandoffUntil time.Time
	// heroNamesW is how wide each queue hero's names were last laid out,
	// the one downloading now's and the latest download's, which its
	// title breaks at (titleBreak).
	heroNamesW [2]float32
	// panelH is the height the tray panel was last fitted to.
	panelH float32
	// wallpapers caches decoded custom background image bitmaps.
	wallpapers         *wallpaperCache
	wallpaperPresented presentedWallpaper
	wallpaperErrURL    string
	wallpaperErrMsg    string
	// themeEd holds the in-place Appearance Theme Studio live draft state.
	themeEd *themeEditorState
}

// registerDarkMemo creates the single per-window Memo reading c.Theme().Dark
// so non-dark theme updates (such as inactive-window dimming) never wake WCAG,
// backdrop, or flight consumers.
func (a *App) registerDarkMemo(c *ui.Context) *ui.Memo[bool] {
	a.ensureSignals()
	m := ui.NewMemo(func() bool {
		return a.resolveDark(c)
	})
	if a.darkMemos == nil {
		a.darkMemos = map[*ui.Context]*ui.Memo[bool]{}
	}
	a.darkMemos[c] = m
	ui.OnCleanup(func() { delete(a.darkMemos, c) })
	return m
}

// localBackendState inspects this computer's local embedded backend state on
// disk (read-only), returning the zero value when no local inspector is wired.
func (a *App) localBackendState() LocalBackendState {
	if a.InspectLocalBackend == nil {
		return LocalBackendState{}
	}
	return a.InspectLocalBackend()
}

// localDownloadsDir returns the persisted local downloads_dir if known on disk.
func (a *App) localDownloadsDir() string {
	return a.localBackendState().DownloadsDir
}

func (a *App) effectiveAppearanceMode() string {
	if a.themeEd != nil && a.themeEd.open && (a.themeEd.previewSide == "light" || a.themeEd.previewSide == "dark") {
		return a.themeEd.previewSide
	}
	return a.effectiveTheme()
}

func (a *App) activeThemeSelection() themes.Selection {
	if a.Store != nil && a.Store.Themes.Active.ThemeID != "" {
		return a.Store.Themes.Active
	}
	return themes.Selection{ThemeID: "default"}
}

// themeByID borrows the current definition. Editors clone it before writing.
func (a *App) themeByID(id string) *themes.Theme {
	if id == "" {
		id = "default"
	}
	if a.Store != nil {
		if custom := a.Store.Themes.CustomTheme(id); custom != nil {
			return custom
		}
	}
	if preset := builtinTheme(id); preset != nil {
		return preset
	}
	return builtinTheme("default")
}

// activeThemeDefFor returns a read-only view for this render.
func (a *App) activeThemeDefFor(dark bool) *themes.Theme {
	if a.themeEd != nil && a.themeEd.open {
		return &a.themeEd.draft
	}
	sel := a.activeThemeSelection()
	id := sel.ThemeID
	if dark && sel.DarkThemeID != "" {
		id = sel.DarkThemeID
	} else if !dark && sel.LightThemeID != "" {
		id = sel.LightThemeID
	}
	return a.themeByID(id)
}

func (a *App) activeThemeDef() *themes.Theme {
	return a.activeThemeDefFor(a.isDark(a.sig.ctx))
}

func (a *App) resolveDark(c *ui.Context) bool {
	dark := true
	if c != nil {
		dark = c.Theme().Dark
	}
	if a.sig.ready {
		_ = a.sig.theme.Get()
		_ = a.sig.revThemeDraft.Get()
	}
	switch a.effectiveAppearanceMode() {
	case "light":
		return false
	case "dark":
		return true
	default:
		return dark
	}
}

// isDark reports whether c's window theme is dark, subscribing reactive
// callers to the per-window dark Memo rather than raw c.Theme().
func (a *App) isDark(c *ui.Context) bool {
	if c != nil {
		if m := a.darkMemos[c]; m != nil {
			return m.Get()
		}
	}
	return a.resolveDark(c)
}

// hasWallpaper reports whether the active theme enables a visible wallpaper on
// c's current dark/light appearance side.
func (a *App) hasWallpaper(c *ui.Context) bool {
	return ThemeHasWallpaperFor(a.activeThemeDef(), a.isDark(c))
}

// hasWallpaperNow reports whether the active theme enables a visible wallpaper
// on the current appearance side without subscribing to reactive signals (safe
// for imperative handlers like growsFromPage).
func (a *App) hasWallpaperNow() bool {
	return ui.Untrack(func() bool {
		return ThemeHasWallpaperFor(a.activeThemeDef(), a.isDark(a.sig.ctx))
	})
}

// rawTokens returns the concrete sRGB Tokens for c's active appearance and
// active theme (for WCAG contrast, backdrop shaders, and per-frame flight
// color interpolation).
func (a *App) rawTokens(c *ui.Context) *Tokens {
	if a.sig.ready {
		_ = a.sig.revThemes.Get()
		_ = a.sig.revThemeDraft.Get()
	}
	dark := a.isDark(c)
	th := a.activeThemeDefFor(dark)
	var osAccent style.Color
	if c != nil {
		osAccent = ui.Untrack(func() style.Color { return c.Preferences().Accent })
	}
	tok := CompileTokens(th, dark, osAccent)
	return &tok
}

// tokens returns the concrete sRGB colors of the current appearance.
func (a *App) tokens() *Tokens {
	return a.tokensFor(a.uiCtx())
}

func (a *App) tokensFor(c *ui.Context) *Tokens {
	return a.rawTokens(c)
}

// autoFocusHome reports whether navigating into Home should automatically
// focus the search field. Browser/WASM sessions skip automatic focus so mobile
// browsers do not immediately pop up the on-screen keyboard on entry; explicit
// actions (tapping the field or pressing Cmd/Ctrl+L) still focus it.
func (a *App) autoFocusHome() bool {
	return !a.isBrowserHost() && !a.isTouchNow()
}

// Go switches the main window to a screen, forgetting where Back would
// return. Home puts the keyboard in its field on desktop.
func (a *App) Go(s Screen) { a.goScreen(s, a.autoFocusHome()) }

func (a *App) goScreen(s Screen, focusHome bool) {
	if a.SetupBlocksNavigation() {
		return
	}
	a.goScreenAllowed(s, focusHome)
}

func (a *App) goScreenAllowed(s Screen, focusHome bool) {
	a.cancelPendingRouteJob()
	if s == ScreenSettings && a.sig.ctx != nil && a.Screen != ScreenSettings && a.Screen != ScreenSetup && a.settingsNeedsWarm() {
		if a.Screen == ScreenRecognize || a.micStop != nil {
			a.endRecognition(true)
		}
		if a.Settings.Mode == "" && !a.set.pinSet {
			a.showSection("connection")
		}
		a.beginSettingsWarm()
		return
	}
	a.cancelSettingsWarm()
	a.enterScreenNow(s, focusHome)
}

// dismissScreenDialogs clears transient screen-scoped modal state when leaving
// prev so unmounted dialogs never resurrect upon returning, without touching
// unsaved form drafts.
func (a *App) dismissScreenDialogs(prev, next Screen) {
	if prev == next {
		return
	}
	switch prev {
	case ScreenLibrary:
		if a.Store != nil && a.Store.Library.Bulk.Open {
			a.Store.CloseAppleBulkDownload()
		}
		if a.lib.bulkOpen != nil && a.lib.bulkOpen.Peek() {
			a.lib.bulkOpen.Set(false)
		}
	case ScreenSettings:
		if a.Store != nil {
			a.Store.DismissMediaCDNCheck()
		}
		a.set.dismissSyncGuide()
		a.set.edit.closeConfirm()
		a.dismissAccountSectionDialogs()
	}
}

func (a *App) dismissAccountSectionDialogs() {
	a.set.login.logoutOpen = false
	if a.set.login.logoutOpenSig != nil && a.set.login.logoutOpenSig.Peek() {
		a.set.login.logoutOpenSig.Set(false)
	}
	if a.Store != nil && a.Store.DeviceSlots.Open {
		a.Store.CloseDeviceSlots()
	}
}

// RouteAsyncPending reports whether an asynchronous #/queue/<jobID> route load
// is currently in flight and has not been superseded by newer navigation or a
// database replacement.
func (a *App) RouteAsyncPending() bool {
	return a.routeJobPending && (a.Store == nil || a.Store.DBEpoch() == a.routeJobEpoch)
}

func (a *App) settleRouteJobEpoch() {
	if a.routeJobPending && a.Store != nil && a.Store.DBEpoch() != a.routeJobEpoch {
		a.cancelPendingRouteJob()
	}
}

func (a *App) cancelPendingRouteJob() {
	a.routeJobSeq++
	if a.routeJobPending {
		a.routeJobPending = false
		a.routeResolveSeq++
		if a.sig.ready && a.sig.revRoute != nil {
			a.sig.revRoute.Set(a.routeResolveSeq)
		}
	}
}

// All navigation paths, including Back and forced setup, retire dialogs
// and pending recognition callbacks owned by the screen being left.
func (a *App) setScreen(next Screen) {
	a.cancelPendingRouteJob()
	previous := a.Screen
	if previous != next {
		a.folderPickSeq++
	}
	a.Screen = next
	if a.Store != nil {
		a.navEpoch = a.Store.DBEpoch()
	}
	a.dismissScreenDialogs(previous, next)
	if next != ScreenRecognize && (previous == ScreenRecognize || a.micStop != nil) {
		a.endRecognition(true)
	}
}

func (a *App) enterScreenNow(s Screen, focusHome bool) {
	a.cancelPendingRouteJob()
	a.mobileSettingsPending = ""
	a.closeSidebarDrawer()
	leavingHome := a.rootTab() == ScreenHome
	keepHome := s != ScreenHome && leavingHome && (a.Screen == ScreenAlbum ||
		(a.Screen == ScreenHome && a.Store != nil && a.Store.Search.Artist.ID != ""))
	if leavingHome && !keepHome {
		a.savedHomeView = nil
	}
	if s == ScreenHome && !leavingHome && a.restoreNavSnapshot(a.savedHomeView) {
		return
	}
	a.leaveRoute(keepHome)

	// Returning to Home from another top-level tab restores any kept-alive
	// Home detail view; otherwise landing on Home (whether re-clicking Home or
	// exiting a non-Home detail such as Queue -> Artist) resets to Home root
	// and closes any lingering artist view.
	if s == ScreenHome {
		a.savedHomeView = nil
		if a.Store != nil && a.Store.Search.Artist.ID != "" {
			a.artistFly.reset()
			a.Store.OpenArtist("")
		}
	} else if !leavingHome && a.Store != nil && a.Store.Search.Artist.ID != "" {
		// Leaving a non-Home-owned artist view (e.g. Queue -> Artist -> Library)
		// must close that artist so it never leaks into Home later.
		a.artistFly.reset()
		a.Store.OpenArtist("")
	}

	if s != ScreenAlbum {
		a.Store.CloseDetail()
	}
	if s != ScreenHome {
		a.artistFly.snap()
	}
	a.fly.instant = true
	a.clearNavStack()
	a.setScreen(s)
	if s != ScreenLibrary {
		a.Store.CloseLibrary()
	}
	if s == ScreenHome && focusHome {
		a.requestFieldFocus()
	} else if s == ScreenHome {
		a.focusField = false
	}
	if s == ScreenSettings && a.Settings.Mode == "" && !a.set.pinSet {
		// With nothing set up, Connection is where Settings opens; once
		// there, the page scrolls freely.
		a.showSection("connection")
	}
	a.Sync()
}

// goHomeRoot resets Home directly to its root search/links view, discarding
// any kept-alive album/playlist/artist view and return stack.
func (a *App) goHomeRoot(focusHome bool) {
	if a.SetupBlocksNavigation() {
		return
	}
	a.cancelPendingRouteJob()
	a.leaveRoute(false)
	a.cancelSettingsWarm()
	a.savedHomeView = nil
	a.mobileSettingsPending = ""
	a.closeSidebarDrawer()
	if a.Store != nil {
		a.Store.CloseDetail()
		a.Store.CloseLibrary()
		if a.Store.Search.Artist.ID != "" {
			a.artistFly.reset()
			a.Store.OpenArtist("")
		}
	}
	a.fly.instant = true
	a.clearNavStack()
	a.setScreen(ScreenHome)
	if focusHome {
		a.requestFieldFocus()
	} else {
		a.focusField = false
	}
	a.Sync()
}

type detailReturnTarget struct {
	el          ui.Element
	hitKey      string
	artistLayer bool
	keyed       bool
	seq         uint64
}

func (a *App) observeUserInput(ev ui.InputEvent) {
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button == 0 {
			a.inputSeq++
		}
	case ui.InputKeyDown:
		a.inputSeq++
		a.lastInputKey = ev.Key
		a.lastInputMods = ev.Mods
		if ev.Key == ui.KeyTab && ev.Mods&^ui.Shift == 0 {
			a.tabSeq++
		}
	}
}

// focusMovedAway reports whether newer user input, an active overlay, or focus
// landing outside container has superseded a deferred focus request from wantSeq.
func (a *App) focusMovedAway(c *ui.Context, wantSeq uint64, container ui.Element) bool {
	if a.inputSeq != wantSeq {
		return true
	}
	if c != nil && c.FocusInOverlay() {
		return true
	}
	if a.rootEl.Valid() && a.rootEl.FocusWithin() && (!container.Valid() || !container.FocusWithin()) {
		return true
	}
	return false
}

func (a *App) rememberDetailReturn(el ui.Element, keyed bool) {
	a.nextDetailReturn = detailReturnTarget{el: el, keyed: keyed}
	a.hasNextDetailReturn = true
}

func (a *App) rememberSearchDetailReturn(hitKey string, artistLayer, keyed bool) {
	a.nextDetailReturn = detailReturnTarget{hitKey: hitKey, artistLayer: artistLayer, keyed: keyed}
	a.hasNextDetailReturn = true
}

func (a *App) registerSidebarNavFocus(s Screen, el ui.Element) {
	if a.sidebarNavEl == nil {
		a.sidebarNavEl = map[Screen]ui.Element{}
	}
	a.sidebarNavEl[s] = el
	ui.OnCleanup(func() {
		if cur, ok := a.sidebarNavEl[s]; ok && cur == el {
			delete(a.sidebarNavEl, s)
		}
	})
}

func (a *App) registerSidebarFooterFocus(el ui.Element) {
	a.sidebarFooterEl = el
	ui.OnCleanup(func() {
		if a.sidebarFooterEl == el {
			a.sidebarFooterEl = ui.Element{}
		}
	})
}

func (a *App) rememberSetupReturn(key string, keyed bool) {
	a.setupReturnKey = key
	a.setupReturnKeyed = keyed
	a.setupCloseKeyed = false
}

func (a *App) bindReturnFocus(key string, el ui.Element) {
	if a.pendingReturnKey != key || key == "" {
		return
	}
	c := ui.Current()
	keyed := a.pendingReturnKeyed
	wantSeq := a.pendingReturnSeq
	a.pendingReturnKey = ""
	a.pendingReturnKeyed = false
	uikit.AfterNextFrame(func() {
		if a.inputSeq != wantSeq || (c != nil && c.FocusInOverlay()) {
			return
		}
		if el.Valid() {
			el.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: keyed, NoRing: !keyed})
		}
	})
}

func (a *App) focusAdjacentSidebar(keyed bool) bool {
	opts := ui.FocusOptions{PreventScroll: true, FocusVisible: keyed, NoRing: !keyed}
	if a.sidebarFooterEl.Valid() {
		a.sidebarFooterEl.Focus(opts)
		return true
	}
	if el, ok := a.sidebarNavEl[a.navScreen()]; ok && el.Valid() {
		el.Focus(opts)
		return true
	}
	for _, sc := range []Screen{ScreenSettings, ScreenRecognize, ScreenLibrary, ScreenQueue, ScreenHome} {
		if el, ok := a.sidebarNavEl[sc]; ok && el.Valid() {
			el.Focus(opts)
			return true
		}
	}
	return false
}

// push shows s, which Back leaves for the screen shown now. Setup is left
// behind: Back never returns to it.
func (a *App) push(s Screen) {
	if a.SetupBlocksNavigation() {
		return
	}
	a.pushWithOrigin(s, a.captureCurrentNavEntry(), a.Screen != s && a.Screen != ScreenSetup)
}

func (a *App) pushWithOrigin(s Screen, origin navEntry, recordOrigin bool) {
	if a.SetupBlocksNavigation() {
		return
	}
	a.closeSidebarDrawer()
	a.cancelSettingsWarm()
	if a.Screen == ScreenHome && s != ScreenHome {
		a.artistFly.snap()
	}
	var ret detailReturnTarget
	if a.hasNextDetailReturn {
		ret = a.nextDetailReturn
		a.hasNextDetailReturn = false
		a.nextDetailReturn = detailReturnTarget{}
	}
	if recordOrigin {
		origin.returnTarget = ret
		a.pushNavEntry(origin)
	}
	if s == ScreenAlbum {
		a.focusAlbumBack = true
		a.albumOpenedByKeys = ret.keyed
		a.albumFocusSeq = a.inputSeq
	}
	if a.rootTab() == ScreenHome {
		a.savedHomeView = nil
	}
	a.setScreen(s)
	a.Sync()
}

// backTo is the screen Back returns to: the one the album screen was opened
// from, else the queue, as for a download opened from a notification over
// setup.
func (a *App) backTo() Screen {
	if top, ok := a.peekNavEntry(); ok {
		switch top.kind {
		case navEntryScreen:
			return top.screen
		case navEntryArtist:
			return ScreenHome
		case navEntryAlbum:
			return ScreenAlbum
		}
	}
	return ScreenQueue
}

// navScreen is the sidebar's screen for the one shown: the album screen
// lights the root tab it was opened from.
func (a *App) navScreen() Screen {
	if a.Screen == ScreenAlbum {
		return a.rootTab()
	}
	return a.Screen
}

// Back returns to the previous entry in the navigation stack: an album returns
// to its source artist, source album, search results, queue, or library,
// restoring scroll position and keeping search state intact.
func (a *App) Back() {
	a.cancelPendingRouteJob()
	a.leaveRoute(false)
	a.cancelSettingsWarm()
	a.albumCatalogOnly = false
	entry, hasEntry := a.popNavEntry()
	if !hasEntry {
		entry = navEntry{kind: navEntryScreen, screen: ScreenQueue}
	}
	ret := entry.returnTarget
	keyed := a.backKeyedReturn || ret.keyed
	a.backKeyedReturn = false
	a.focusAlbumBack = false
	applyHomeReturnFocus := func() {
		if ret.hitKey != "" && keyed {
			a.searchSel = ret.hitKey
			a.searchKeyed = true
			a.focusField = false
			retCopy := detailReturnTarget{hitKey: ret.hitKey, artistLayer: ret.artistLayer, keyed: true, seq: a.inputSeq}
			a.pendingDetailReturn = &retCopy
			a.pendingDetailReturnTo = ScreenHome
		} else if a.autoFocusHome() {
			a.requestFieldFocus()
		} else {
			a.focusField = false
		}
	}
	switch entry.kind {
	case navEntryAlbum:
		a.focusAlbumBack = true
		a.albumOpenedByKeys = keyed
		a.albumFocusSeq = a.inputSeq
		a.restoreAlbumEntry(entry)
		return
	case navEntryArtist:
		// Restore the source artist on Home before transitioning back.
		if a.Store != nil && entry.hit.ID != "" {
			if a.Store.Search.Artist.ID != entry.hit.ID || a.Store.Search.Artist.Storefront != entry.storefront {
				a.Store.OpenArtistIn(entry.hit, entry.storefront)
			}
			if entry.include != "" && a.Store.Search.Artist.Include != entry.include {
				a.Store.SelectArtistInclude(entry.include)
			}
			a.setPendingScroll("home-artist", entry.hit.ID, entry.scroll.artistY)
			if entry.scroll.artistY > 0 {
				if st := a.scrolls["home-artist"]; st != nil {
					st.ScrollTo(0, entry.scroll.artistY)
					if a.scrollSeen != nil {
						a.scrollSeen["home-artist"] = entry.scroll.artistY
					}
				}
			}
		}
		if a.PageMotion && a.Screen == ScreenAlbum {
			a.beginMotionCapture("Album close", max(650*time.Millisecond, time.Duration(a.tune.Out*2.2)*time.Millisecond))
			a.fly.under, a.fly.closeDetail = ScreenHome, true
		} else {
			a.Store.CloseDetail()
		}
		if a.Screen == ScreenAlbum {
			a.revealAlbum()
		}
		applyHomeReturnFocus()
		a.setScreen(ScreenHome)
		a.Sync()
		return
	default:
		to := entry.screen
		if a.PageMotion && a.Screen == ScreenAlbum {
			a.beginMotionCapture("Album close", max(650*time.Millisecond, time.Duration(a.tune.Out*2.2)*time.Millisecond))
			a.fly.under, a.fly.closeDetail = to, true
		} else {
			a.Store.CloseDetail()
		}
		if to == ScreenHome {
			// Returning directly to Home root closes any stale artist layer so
			// search results/home show cleanly.
			if a.Store != nil && a.Store.Search.Artist.ID != "" && len(a.navStack) == 0 {
				a.artistFly.reset()
				a.Store.OpenArtist("")
			}
			if a.Screen == ScreenAlbum {
				a.revealAlbum()
			}
			applyHomeReturnFocus()
		} else {
			retCopy := ret
			retCopy.keyed = keyed
			retCopy.seq = a.inputSeq
			a.pendingDetailReturn = &retCopy
			a.pendingDetailReturnTo = to
		}
		a.setScreen(to)
		a.Sync()
	}
}

// FocusField shows home and puts the keyboard in its field.
func (a *App) FocusField() {
	if a.SetupBlocksNavigation() {
		return
	}
	if a.sig.suppressHoverTip != nil && !a.sig.suppressHoverTip.Peek() {
		a.sig.suppressHoverTip.Set(true)
	}
	if a.Screen == ScreenHome {
		a.requestFieldFocus()
		return
	}
	a.goHomeRoot(true)
}

// PanelClosed forgets the tray panel's size, so the next one fits again.
func (a *App) PanelClosed() {
	a.panelH = 0
	if a.sig.ready {
		a.sig.panelOpen = false
	}
}

// ClearTextCache drops cached per-frame formatted strings, e.g. when the UI
// language changes.
func (a *App) ClearTextCache() {
	a.texts = texts{}
	a.textsLocale = ""
}

// syncTextsLocale clears cached per-frame formatted strings automatically when
// the active UI locale changes.
func (a *App) syncTextsLocale() {
	if loc := locales.Current(); a.textsLocale != loc {
		a.texts = texts{}
		a.textsLocale = loc
	}
}
