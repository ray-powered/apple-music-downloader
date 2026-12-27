// Package app runs the desktop app: it loads the settings, connects to a
// remote backend or starts the embedded one, owns the main window, the tray
// and the store, and does what the screens ask of it.
package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/artwork"
	"amdl/apps/desktop/internal/brand"
	"amdl/apps/desktop/internal/cliinstall"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/motion"
	"amdl/apps/desktop/internal/setup"
	"amdl/apps/desktop/internal/shareext"
	"amdl/apps/desktop/internal/shell"
	"amdl/apps/desktop/internal/store"
	appui "amdl/apps/desktop/internal/ui"
	"amdl/apps/desktop/internal/updater"
	"amdl/apps/desktop/locales"
	"amdl/internal/buildinfo"
	"amdl/internal/client"
	"amdl/internal/logging"
)

// Options are the command line's choices. The flags exist for development
// and screenshots; a person launches the app without any.
type Options struct {
	// DataDir replaces the user data directory, to keep a test run apart.
	DataDir string
	// Remote starts in remote mode with that address instead of the saved
	// settings, without saving it.
	Remote string
	// Theme forces "light" or "dark".
	Theme string
	// Lang forces a BCP 47 UI language tag (or pseudo-locale such as en-XA)
	// for this run without persisting it.
	Lang string
	// Shots captures every screen into this directory as PNGs, then quits.
	Shots string
	// Only restricts -shots to comma-separated shot names or substrings.
	Only string
	// Headless renders -shots offscreen via MyGo's ui.Tester without opening
	// a window, avoiding window-manager resizing or focus stealing.
	Headless bool
	// Size sets the default live capture size in DIPs as "WxH" (default 1280x800).
	Size string
	// Scale sets the live capture pixel scale factor for -headless (default 2).
	Scale float64
	// ScaleSet reports whether Scale was explicitly provided (so 0 is rejected
	// instead of falling back to the default).
	ScaleSet bool
	// Submit downloads this link once the list loads, before the shots.
	Submit string
	// Demo runs the app on a made-up backend in memory (package demo), as
	// the browser build always does: it reads and writes no files.
	Demo bool
	// Tune opens the motion debugger overlay automatically on launch.
	Tune bool
	// Preview records deterministic 60fps UI preview frame sequences and
	// motion-player/motion-lint metadata into this directory via MyGo's
	// plugins/render (headless GPU by default), then quits.
	Preview string
	// PreviewScenes selects comma-separated scene IDs (or "all" / "list").
	PreviewScenes string
	// PreviewFPS is the capture frame rate for -preview (default 60).
	PreviewFPS float64
	// PreviewFrames is the number of output frames per scene (default 50).
	PreviewFrames int
	// PreviewTrigger is the 0-based trigger frame index within each scene (default 4).
	PreviewTrigger int
	// PreviewFormat is the output frame image format ("png" or "jpg", default "png").
	PreviewFormat string
	// PreviewRenderer selects the render backend ("auto", "gpu", or "cpu").
	PreviewRenderer string
	// PreviewThemePreset optionally overrides the active built-in theme preset ID
	// (for example "default" or "album-glass") without persisting settings.
	PreviewThemePreset string
	// PreviewQuery sets the catalog search query for search/album preview scenes.
	PreviewQuery string
	// BrowserConsole marks a production /wasm/ browser session hosted by amdl
	// serve (as opposed to the desktop app or standalone browser demo).
	BrowserConsole bool
	// BrowserStandalone runs the full AMDL backend in-process inside js/wasm
	// using the Wisp v1 relay and the browser virtual filesystem.
	BrowserStandalone bool
	// fastShaders skips CPU-interpreted backdrop and edge-fade shaders in unit
	// tests so `-race` runs stay fast; production `-headless` runs keep real
	// shaders enabled.
	fastShaders bool
}

// App is the running desktop app. Its fields belong to the UI thread.
type App struct {
	opts       Options
	shotW      int
	shotH      int
	shotScale  float32
	shotOnly   shotFilter
	headless   *headlessLoop
	preview    *previewQueue
	clientLogs *logging.System
	log        *slog.Logger
	dirs       mode.Dirs
	settings   mode.Settings

	win *mygo.Window
	// panel is the tray icon's open panel, or nil.
	panel      *mygo.Window
	notch      *notchHost
	mainHidden bool
	store      *store.Store
	shell      *shell.Shell
	updater    *updater.Updater
	view       *appui.App
	player     playerHost

	// panelH is the height in DIPs the panel last fitted its content to,
	// which the next one opens at, or 0 before the first.
	panelH int

	// standaloneBackend is the backend standalone mode runs or uses.
	standaloneBackend
	// demo is the backend the demo runs on, or nil.
	demo       *demoBackend
	demoCancel context.CancelFunc
	starting   bool
	startErr   string
	// gen counts connections, so a backend that finishes starting after the
	// settings changed again is stopped instead of used.
	gen            int
	pendingUpgrade bool
	welcomeBoot    bool
	quitting       bool
	quitCh         chan struct{}
	// menuSet is set once the menu bar is installed, with the sidebar's
	// state, setup containment, locale, and CLI install state its items name
	// (syncMenu).
	menuSet, menuSidebar          bool
	menuSetupBlocked, menuInSetup bool
	menuLocale                    string
	menuCLIState                  cliinstall.State
	menuCLIBusy                   bool
	// cliStatus is the cached desktop-bundled `amdl` CLI install status.
	cliStatus cliinstall.Status
	cliBusy   bool
	// shareExtStatus is the cached macOS Share Extension PlugInKit state.
	shareExtStatus shareext.Status
	shareExtBusy   bool
	// fontPack manages the optional IBM Plex Sans SC/JP pack on Linux/Windows
	// and /wasm/ browser console sessions.
	fontPack fontPackHost
	// appearance is the theme source last handed to MyGo (syncAppearance).
	appearance mygo.ThemeSource
	// iconSynced / iconDark track the last appearance applied to the runtime
	// Dock / taskbar / tray icons so theme updates stay idempotent.
	iconSynced bool
	iconDark   bool
	// stopSafeArea detaches browser safe-area/visualViewport listeners on quit.
	stopSafeArea func()
	// stopBrowserDeepLinks detaches browser hashchange listeners on quit.
	stopBrowserDeepLinks func()
	// browserRouter synchronizes in-app navigation with window.location.hash in
	// js/wasm builds; stopBrowserRouter detaches popstate/hashchange listeners.
	browserRouter     *browserRouteController
	stopBrowserRouter func()
	// deepLinkMu guards cold-start deep links arriving via OnOpenURL before
	// ready() finishes building the window and view.
	deepLinkMu       sync.Mutex
	readyDone        bool
	pendingDeepLinks []string
}

// Run runs the app until it quits.
func Run(opts Options) error {
	switch {
	case opts.BrowserStandalone:
		buildinfo.SetApp("browser-standalone")
	case opts.BrowserConsole || runtime.GOOS == "js":
		buildinfo.SetApp("web")
	default:
		buildinfo.SetApp("desktop")
	}
	shotW, shotH, err := parseShotSize(opts.Size)
	if err != nil {
		return err
	}
	shotScale, err := parseShotScale(opts.Scale, opts.ScaleSet)
	if err != nil {
		return err
	}
	shotOnly, err := parseShotOnly(opts.Only)
	if err != nil {
		return err
	}
	if shotOnly.active() && opts.Shots == "" {
		return errors.New("-only requires -shots")
	}
	if opts.Lang != "" {
		tag := i18n.Normalize(opts.Lang)
		if tag == "" {
			return fmt.Errorf("invalid -lang %q: want a BCP 47 tag (e.g. en, zh-Hans, zh-Hant, ja) or pseudo-locale (en-XA)", opts.Lang)
		}
		_ = os.Setenv("MYGO_LOCALE", tag)
	}
	if opts.Preview != "" {
		if opts.Shots != "" || opts.Headless {
			return errors.New("-preview cannot be combined with -shots or -headless")
		}
		if runtime.GOOS == "js" {
			return errors.New("-preview is not supported in the browser build")
		}
	} else if opts.Headless {
		if opts.Shots == "" {
			return errors.New("-headless requires -shots")
		}
		if runtime.GOOS == "js" {
			return errors.New("-headless is not supported in the browser build")
		}
	} else if opts.Size != "" && (shotW < minHeadedWidth || shotH < minHeadedHeight) {
		return fmt.Errorf("headed -size must be at least %dx%d; use -headless for smaller captures", minHeadedWidth, minHeadedHeight)
	}
	clientLogs := newClientLogging("")
	a := &App{
		opts:       opts,
		shotW:      shotW,
		shotH:      shotH,
		shotScale:  shotScale,
		shotOnly:   shotOnly,
		quitCh:     make(chan struct{}),
		clientLogs: clientLogs,
		log:        clientLogs.Logger,
	}
	mygo.App.SetName("AMDL")
	if opts.DataDir != "" {
		// A test run downloads under its own directory too, not into the
		// user's music folder.
		mygo.App.SetPath(mygo.PathMusic, filepath.Join(opts.DataDir, "music"))
		mygo.App.SetPath(mygo.PathUserData, filepath.Join(opts.DataDir, "data"))
		mygo.App.SetPath(mygo.PathCache, filepath.Join(opts.DataDir, "cache"))
		mygo.App.SetPath(mygo.PathLogs, filepath.Join(opts.DataDir, "logs"))
	}
	if opts.Preview != "" {
		return a.runPreview()
	}
	if opts.Headless {
		return a.runHeadless()
	}
	if shouldUseSingleInstance(opts) {
		if !mygo.App.RequestSingleInstanceLock() {
			return nil
		}
		mygo.App.OnSecondInstance(func([]string, string) {
			a.post(func() { a.ShowWindow() })
		})
	}
	if shouldRegisterURLScheme(opts) && !mygo.App.IsURLSchemeRegistered(customURLScheme) {
		if err := mygo.App.RegisterURLScheme(customURLScheme); err != nil {
			a.log.Debug("register url scheme skipped", "scheme", customURLScheme, "error", err)
		}
	}
	if runtime.GOOS != "js" && opts.Shots == "" && opts.Preview == "" && !opts.Headless {
		mygo.App.OnOpenURL(a.handleOpenURL)
	}
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { a.quit() })
	mygo.App.WhenReady(a.ready)
	return mygo.App.Run()
}

func (a *App) initView() error {
	if err := a.load(); err != nil {
		return err
	}
	if a.demo == nil && a.dirs.Logs != "" {
		nextLogs := newClientLogging(filepath.Join(a.dirs.Logs, "desktop.jsonl"))
		if a.clientLogs != nil {
			_ = a.clientLogs.Close()
		}
		a.clientLogs = nextLogs
		a.log = nextLogs.Logger
	}
	if err := appui.RegisterFonts(); err != nil {
		// The system's monospace face stands in; the app still works.
		a.log.Warn("embedded fonts unreadable", "error", err)
	}
	dirs := a.dirs

	a.store = store.New(a.postStore, nil)
	a.store.SetQuietPost(a.postStoreMaybe)
	var art *artwork.Cache
	switch {
	case a.demo != nil:
		art = artwork.NewWith(a.postNoSync, a.demo.Transport())
	case runtime.GOOS == "js":
		art = artwork.NewWith(a.postNoSync, http.DefaultTransport).WithBrowserCache()
	default:
		art = artwork.New(a.postNoSync).WithDisk(filepath.Join(dirs.Cache, "artwork"))
	}
	// Shots capture each screen as it settles, not on its way in.
	a.view = &appui.App{
		Store:                 a.store,
		Art:                   art,
		Settings:              a.settings,
		Dirs:                  dirs,
		Act:                   a,
		InspectLocalBackend:   a.inspectLocalBackend,
		PickImageFile:         a.pickImageFile,
		PickCoverImageFile:    a.pickCoverImageFile,
		PickDRMFile:           a.pickDRMFile,
		PickAudioFiles:        a.pickAudioFiles,
		PickAudioFolder:       a.pickAudioFolder,
		ScanAudioPaths:        a.scanAudioPaths,
		PickRecognizeFile:     a.pickRecognizeFile,
		ReadRecognizePath:     a.readRecognizePath,
		DecodeRecognizeAudio:  a.decodeRecognizeAudio,
		StartAudioCapture:     a.startAudioCapture,
		CanCaptureSystemAudio: a.canCaptureSystemAudio,
		SystemAudioIsTabOnly:  a.systemAudioIsTabOnly(),
		Theme:                 a.opts.Theme,
		Demo:                  a.demo != nil,
		BrowserConsole:        a.opts.BrowserConsole,
		PageMotion:            a.opts.Shots == "",
		EdgeFades:             true,
	}
	if a.opts.BrowserConsole {
		a.view.SwitchToClassicConsole = switchToClassicConsole
		a.view.MarkWASMWelcomeSeen = saveBrowserWASMWelcomeVersion
	}
	if a.opts.BrowserStandalone {
		a.view.BrowserDemo = browserDemoSettings(func() { a.postUpdater(func() {}) })
		a.view.BrowserFiles = browserFileSettings()
		a.view.MarkBrowserSetupDone = saveBrowserSetupDone
	}
	if a.opts.BrowserConsole || (runtime.GOOS == "js" && a.demo == nil) {
		a.view.NotifyPermission = shell.BrowserNotificationPermission
		a.view.RequestNotifyPermission = func(done func(shell.NotifyPermission)) {
			shell.RequestBrowserNotificationPermission(func(perm shell.NotifyPermission) {
				go a.post(func() {
					if done != nil {
						done(perm)
					}
				})
			})
		}
	}
	motionDir := ""
	if dirs.Cache != "" {
		motionDir = filepath.Join(dirs.Cache, "motion")
	}
	a.view.Motion = motion.New(a.postNoSync, motionDir, a.log)
	a.initPlayer()
	a.initFontPack()
	a.view.ScrollbarsAlways = scrollbarsAlways()
	deps := setup.SystemDeps()
	deps.Diagnose = func(ctx context.Context, address string) setup.Server {
		c, err := a.newClient(address)
		if err != nil {
			return setup.Server{Address: address, State: setup.Failed, Reach: setup.Line{State: setup.Failed, Text: err.Error()}}
		}
		return setup.DiagnoseClient(ctx, c, address, buildinfo.Get().Version)
	}
	a.view.Setup = setup.New(a.postSetup, deps)
	upDeps := updater.SystemDeps()
	if a.demo != nil || a.opts.Shots != "" || a.opts.Preview != "" || runtime.GOOS == "js" {
		upDeps = updater.DemoDeps("")
	} else {
		origRelaunch := upDeps.Relaunch
		upDeps.Relaunch = func() {
			if a.updater != nil && mode.ShouldForceWelcomeOnUpdate(a.updater.Current, a.updater.Installed) {
				next := a.settings
				next.PendingWelcomeVersion = mode.ReleaseMinor(a.updater.Installed)
				a.settings = next
				if a.view != nil {
					a.view.Settings = next
				}
				if err := mode.SaveSettings(a.dirs.Data, next); err != nil {
					a.log.Warn("save pending welcome before relaunch", "error", err)
				}
			}
			if origRelaunch != nil {
				origRelaunch()
			}
		}
	}
	a.updater = updater.New(a.postUpdater, upDeps)
	a.updater.ApplyPreferences(updaterPrefs(a.settings))
	a.view.Updater = a.updater
	a.view.AppVersion = a.currentReleaseVersion()
	if !a.opts.BrowserConsole && a.demo == nil && runtime.GOOS != "js" {
		a.cliStatus = cliinstall.Check()
	}
	a.view.Opaque = a.opaque()
	a.appearance = appearanceOf(a.view)
	a.applyInitialScreen()
	return nil
}

// applyInitialScreen picks the window's very first screen synchronously before
// the window is created, so post-update launches open straight onto the release
// welcome guide without flashing the main screen first.
func (a *App) applyInitialScreen() {
	switch {
	case a.settings.Mode == "":
		a.view.OpenSetup("")
		if a.demo == nil && a.opts.Shots == "" && a.opts.Preview == "" {
			// Default first launch straight into local Standalone mode so the
			// embedded backend starts immediately and lands on Apple ID sign-in
			// without an extra "Start" click. OpenSetup("") already recorded
			// first=true before Mode is populated.
			a.settings.Mode = mode.Standalone
			a.settings.V24UpgradeDismissed = true
			a.settings.MarkReleaseWelcomeSeen(a.currentReleaseVersion())
			a.view.Settings = a.settings
			if a.dirs.Data != "" {
				if err := mode.SaveSettings(a.dirs.Data, a.settings); err != nil {
					a.log.Error("settings not saved", "error", err)
				}
			}
		}
	case a.demo != nil:
		if a.opts.Shots == "" {
			if sc := normalizeDemoScenario(initialDemoUpgradeScenario()); sc != "" {
				a.view.DemoScenario = a.applyDemoScenario
				a.applyInitialDemoScenario(sc)
				break
			}
		}
		// The demo opens where its jobs move.
		a.view.Go(appui.ScreenQueue)
	case a.opts.Shots == "":
		if a.opts.BrowserConsole {
			if shouldShowWASMWelcome(a.opts.BrowserConsole, a.demo != nil, a.opts.Shots, loadBrowserWASMWelcomeVersion(), a.currentReleaseVersion()) {
				a.view.OpenWASMConsoleWelcome(true)
			} else {
				a.view.Go(appui.ScreenHome)
			}
			break
		}
		if shouldShowBrowserFirstSetup(
			a.opts.BrowserStandalone,
			a.view.BrowserDemo != nil,
			a.demo != nil,
			a.opts.Shots,
			loadBrowserSetupDone(),
		) {
			a.view.OpenFirstSetup()
			break
		}
		var legacy *mode.LegacyWrapper
		if a.settings.Mode == mode.Standalone && !a.settings.V24UpgradeDismissed && a.dirs.Data != "" {
			var err error
			legacy, err = a.detectLegacyWrapper()
			if err != nil {
				a.log.Warn("legacy wrapper detection failed", "error", err)
				legacy = nil
			}
		}
		hasLegacy := legacy != nil && legacy.HasAnything()
		showWelcome := runtime.GOOS != "js" && a.settings.ShouldShowReleaseWelcome(a.currentReleaseVersion())
		if showWelcome || hasLegacy {
			a.pendingUpgrade = hasLegacy
			a.welcomeBoot = showWelcome
			includeFaststart := showWelcome && !a.settings.UpgradeDismissed(client.UpgradeToolFaststartM4A)
			a.view.OpenReleaseUpgrade(showWelcome, legacy, includeFaststart, true)
		} else {
			a.view.Go(appui.ScreenHome)
		}
	default:
		a.view.Go(appui.ScreenHome)
	}
}

func (a *App) currentReleaseVersion() string {
	if a.updater != nil && a.updater.Current != "" {
		return a.updater.Current
	}
	return buildinfo.Get().Version
}

func (a *App) mainWindowOptions(winW, winH int) mygo.WindowOptions {
	return a.mainWindowOptionsFor(winW, winH, minHeadedWidth, minHeadedHeight)
}

func (a *App) mainWindowOptionsFor(winW, winH, minW, minH int) mygo.WindowOptions {
	return mygo.WindowOptions{
		Title:           "AMDL",
		Width:           winW,
		Height:          winH,
		MinWidth:        minW,
		MinHeight:       minH,
		StateKey:        "main",
		TitleBarStyle:   mygo.TitleBarHidden,
		Vibrancy:        vibrancy(),
		BackgroundColor: "light-dark(#f6f7fa, #111219)",
		Content: ui.View(func() {
			a.view.View()
			a.view.WatchChrome(func() {
				a.syncAppearance()
				a.syncMenu()
			})
			if a.browserRouter != nil {
				a.view.WatchRoute(func(r appui.Route, ok bool) {
					a.browserRouter.OnViewRoute(r, ok)
				})
			}
		}),
	}
}

// clampWindowSizeToWorkArea ensures initial window dimensions and minimum size
// hints never overflow a short or narrow display's usable work area.
func clampWindowSizeToWorkArea(w, h, minW, minH int, area mygo.Rectangle) (outW, outH, effMinW, effMinH int) {
	outW, outH, effMinW, effMinH = w, h, minW, minH
	if area.Width > 0 {
		if effMinW > area.Width {
			effMinW = area.Width
		}
		if outW > area.Width {
			outW = area.Width
		}
		if outW < effMinW {
			outW = effMinW
		}
	}
	if area.Height > 0 {
		if effMinH > area.Height {
			effMinH = area.Height
		}
		if outH > area.Height {
			outH = area.Height
		}
		if outH < effMinH {
			outH = effMinH
		}
	}
	return outW, outH, effMinW, effMinH
}

func (a *App) ready() {
	if err := a.initView(); err != nil {
		mygo.Dialog.Error(locales.AppCannotStart(), err.Error())
		mygo.App.Quit()
		return
	}
	if a.opts.Tune || initialTuneOpen() {
		a.view.SetTuneOpen(true)
	}
	mygo.Theme.SetSource(a.appearance)
	winW, winH := defaultShotWidth, defaultShotHeight
	minW, minH := minHeadedWidth, minHeadedHeight
	if a.opts.Shots != "" {
		winW, winH = a.shotW, a.shotH
	} else if runtime.GOOS != "js" {
		area := mygo.Screen.PrimaryDisplay().WorkArea
		winW, winH, minW, minH = clampWindowSizeToWorkArea(winW, winH, minW, minH, area)
	}
	a.initBrowserRouter()
	a.win = mygo.NewWindow(a.mainWindowOptionsFor(winW, winH, minW, minH))
	keepOnScreen(a.win)
	a.stopSafeArea = a.watchWebSafeArea()
	mygo.Theme.OnUpdated(func() {
		opaque := a.opaque()
		dark := mygo.Theme.IsDark()
		a.post(func() {
			a.view.SetOpaque(opaque)
			a.syncAppIcon(dark)
		})
	})
	mygo.App.OnLocaleChanged(func(string) {
		a.post(func() {
			a.view.ClearTextCache()
			a.syncMenu()
			if a.shell != nil {
				a.shell.RebuildMenu()
				a.shell.Sync(a.store.Summary())
			}
		})
	})
	initialDark := mygo.Theme.IsDark()
	a.shell = shell.New(shell.Options{
		Open:               a.showWindow,
		OpenJob:            func(id string) { a.view.OpenJob(id); a.showWindow() },
		OpenQueue:          func() { a.view.Go(appui.ScreenQueue); a.showWindow() },
		Panel:              a.togglePanel,
		Notify:             func() bool { return a.settings.Notify },
		KeepAwake:          func() bool { return a.settings.KeepAwake },
		OnPermissionChange: a.handleBrowserNotificationPermissionChange,
		InitialDark:        initialDark,
		Log:                a.log,
	})
	a.syncAppIcon(initialDark)
	a.store.SetNotifier(a.shell)
	if runtime.GOOS == "darwin" && a.demo == nil && a.opts.Shots == "" && a.opts.Preview == "" {
		a.notch = newNotchHost(a)
	}
	a.win.OnClose(func(e *mygo.CloseEvent) {
		// With a tray icon, closing the window keeps downloads and their
		// notifications going; the tray's Quit ends the app. Pause and release
		// decoded artwork (when neither the tray panel nor the notch player needs
		// it) and pause motion video players while the window is hidden.
		if !a.quitting && a.shell.HasTray() {
			e.PreventDefault()
			a.mainHidden = true
			a.win.Hide()
			if a.view != nil {
				a.view.SetWindowHidden(true)
				if a.view.Motion != nil {
					a.view.Motion.Pause()
				}
				a.syncArtLifecycle()
			}
		}
	})
	if runtime.GOOS == "windows" {
		a.win.OnFocus(func() {
			if a.shell != nil {
				a.shell.ClearNotifications()
			}
		})
	}
	mygo.App.OnDidBecomeActive(func() {
		if a.shell != nil {
			a.shell.ClearNotifications()
		}
		a.refreshShareExtensionStatus()
	})
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		a.handleActivate(hasVisibleWindows, a.ShowWindow)
	})
	if a.view != nil && a.view.Player != nil && a.win != nil {
		p := a.view.Player
		p.Fullscreen.Set(a.win.IsFullScreen())
		p.ToggleFullscreen = func() {
			if a.win != nil {
				a.win.ToggleFullScreen()
			}
		}
		a.win.OnEnterFullScreen(func() {
			a.postNoSync(func() { p.Fullscreen.Set(true) })
		})
		a.win.OnLeaveFullScreen(func() {
			a.postNoSync(func() { p.Fullscreen.Set(false) })
		})
	}
	if !a.pendingUpgrade {
		a.connect()
	}
	if a.demo != nil && a.opts.Shots == "" {
		a.store.LoadUpgrades(nil)
	} else if a.demo == nil && a.opts.Shots == "" && !a.pendingUpgrade && runtime.GOOS != "js" {
		if a.welcomeBoot {
			a.preloadUpgradeTools()
		} else if a.settings.LastSeenVersion == "" && mode.ReleaseMinor(a.currentReleaseVersion()) == "" {
			a.schedulePostBackendUpgradeCheck()
		}
	}
	if a.updater != nil {
		a.updater.Start()
	}
	if a.opts.Shots != "" {
		go func() { _ = a.captureScreens(a.opts.Shots) }()
	}
	a.stopBrowserDeepLinks = a.watchBrowserDeepLinks()
	a.stopBrowserRouter = a.startBrowserRouter()
	a.drainPendingDeepLink()
	a.initShareExtension()
}

// load reads the app's directories and settings, with the command line's
// choices over the settings. The demo has neither: it starts on its own
// backend and keeps its settings in memory.
func (a *App) load() error {
	if a.opts.Demo {
		ctx, cancel := context.WithCancel(context.Background())
		if d, addr := startDemoBackend(ctx); d != nil {
			a.demoCancel = cancel
			a.demo = d
			a.settings = mode.DefaultSettings()
			a.settings.Mode, a.settings.RemoteURL = mode.Remote, addr
			return nil
		}
		cancel()
	}
	if runtime.GOOS == "js" {
		a.loadBrowserRemote()
		return nil
	}
	dirs, err := mode.AppDirs()
	if err != nil {
		return err
	}
	a.dirs = dirs
	if a.settings, err = mode.LoadSettings(dirs.Data); err != nil {
		a.log.Warn("settings unreadable; starting from the defaults", "error", err)
	}
	switch {
	case a.opts.Remote != "":
		a.settings.Mode, a.settings.RemoteURL = mode.Remote, a.opts.Remote
	}
	return nil
}

// newClient is a client of the backend at address: in the demo, the demo's
// backend, whatever the address.
func (a *App) newClient(address string) (*client.Client, error) {
	if a.demo != nil {
		return client.NewWith(address, a.demo.Transport())
	}
	if a.opts.BrowserConsole || runtime.GOOS == "js" {
		return client.NewAtBase(address)
	}
	return client.New(address)
}

// keepOnScreen moves w inside the work area of the display nearest it.
// MyGo restores a remembered frame as long as part of it shows, so after a
// display shrank the hidden title bar, the one strip that drags the window,
// can sit above the screen.
func keepOnScreen(w *mygo.Window) {
	b := w.Bounds()
	d := mygo.Screen.DisplayNearestPoint(mygo.Point{X: b.X + b.Width/2, Y: b.Y + b.Height/2}).WorkArea
	if d.Width == 0 || d.Height == 0 {
		return
	}
	width, height := b.Width, b.Height
	if width > d.Width || height > d.Height {
		width = min(width, d.Width)
		height = min(height, d.Height)
		w.SetSize(width, height)
	}
	x := min(max(b.X, d.X), d.X+max(d.Width-width, 0))
	y := min(max(b.Y, d.Y), d.Y+max(d.Height-height, 0))
	if x != b.X || y != b.Y {
		w.SetPosition(x, y)
	}
}

// vibrancy is the window's material, which shows through the sidebar (as
// MyGo 云音乐's): the sidebar material on macOS, which blurs the desktop
// behind the window, and Mica, the closest backdrop, on Windows 11 22H2
// and later (windowsMaterial). Older Windows and Linux have none, and the
// sidebar draws its own ground there (ui.Context.Vibrancy).
func vibrancy() mygo.Vibrancy {
	if runtime.GOOS == "darwin" || windowsMaterial() {
		return mygo.VibrancySidebar
	}
	return mygo.VibrancyNone
}

// opaque reports whether the sidebar draws its own ground over the
// window's material: the desktop asks for opaque surfaces, or the run
// captures screens, which Window.CapturePage renders without the material.
func (a *App) opaque() bool {
	return a.opts.Shots != "" || a.opts.Preview != "" || mygo.Theme.Preferences().ReduceTransparency
}

// syncAppearance has the window's own appearance, which its material and
// window controls take, follow the theme the view shows (appearanceOf)
// once a frame changed it. Without it a light theme would sit on a dark
// material where the system is dark. The call goes through the main loop,
// not inside the frame.
func (a *App) syncAppearance() {
	if src := appearanceOf(a.view); src != a.appearance {
		a.appearance = src
		go func() {
			mygo.Theme.SetSource(src)
			dark := mygo.Theme.IsDark()
			a.post(func() { a.syncAppIcon(dark) })
		}()
	}
}

// syncAppIcon updates the runtime Dock / taskbar icon and non-template tray
// icon to match AMDL's light (Apple Ceramic) or dark (Anodized Matte) theme.
func (a *App) syncAppIcon(dark bool) {
	if a.iconSynced && a.iconDark == dark {
		return
	}
	a.iconSynced = true
	a.iconDark = dark
	if runtime.GOOS == "js" || a.opts.Shots != "" || a.opts.Preview != "" {
		return
	}
	if a.shell != nil {
		a.shell.SetDark(dark)
	}
	iconPNG := brand.DockIcon(runtime.GOOS, dark)
	go func() {
		_ = mygo.App.Dock.SetIcon(iconPNG)
	}()
}

// appearanceOf is the appearance v shows: the screenshots' or the
// settings' choice, else the system's.
func appearanceOf(v *appui.App) mygo.ThemeSource {
	theme := v.Theme
	if theme == "" {
		theme = v.Settings.Theme
	}
	switch theme {
	case "light":
		return mygo.ThemeLight
	case "dark":
		return mygo.ThemeDark
	}
	return mygo.ThemeSystem
}

// post runs fn on the UI thread, then refreshes what the shell shows, and
// redraws the window.
func (a *App) post(fn func()) {
	_ = a.tryPost(fn)
}

// postNoSync runs fn on the UI thread inside the window's reactive batch
// without calling a.view.Sync() or refreshing the tray shell. Used by
// retained caches (artwork, motion) that update per-entry reactive signals.
func (a *App) postNoSync(fn func()) {
	if a.preview != nil {
		_ = a.preview.tryPostNoSync(fn)
		return
	}
	if a.headless != nil {
		_ = a.headless.tryPostNoSync(fn)
		return
	}
	if a.win == nil {
		mygo.RunOnMain(fn)
		return
	}
	a.win.Update(fn)
}

// tryPost queues fn on the UI thread, refreshes what the shell shows, and
// redraws the window. In headless mode it returns false once the UI loop has
// exited.
func (a *App) tryPost(fn func()) bool {
	if a.preview != nil {
		return a.preview.tryPost(fn)
	}
	if a.headless != nil {
		return a.headless.tryPost(fn)
	}
	a.win.Update(func() {
		fn()
		a.afterStoreChange()
	})
	return true
}

// runOnMain runs fn on the UI thread without requesting a window redraw.
// It reports false once the UI loop has shut down.
func (a *App) runOnMain(fn func()) bool {
	if a.preview != nil {
		return a.preview.do(fn)
	}
	if a.headless != nil {
		return a.headless.do(fn)
	}
	ran := false
	mygo.RunOnMain(func() {
		ran = true
		fn()
	})
	return ran
}

// postStore runs a store callback on the UI thread, waking only dirty store
// domains in the view and refreshing the tray shell.
func (a *App) postStore(fn func()) {
	if a.preview != nil {
		_ = a.preview.tryPostWith(fn, func() {
			if a.view != nil {
				a.view.SyncStore()
			}
		})
		return
	}
	if a.headless != nil {
		_ = a.headless.tryPostWith(fn, func() {
			if a.view != nil {
				a.view.SyncStore()
			}
		})
		return
	}
	if a.win == nil {
		mygo.RunOnMain(func() {
			fn()
			a.afterStoreDomainChange()
		})
		return
	}
	a.win.Update(func() {
		fn()
		a.afterStoreDomainChange()
	})
}

// postStoreMaybe runs a store callback on the UI thread and wakes dirty store
// domains + tray shell only when fn reports a visible state change.
func (a *App) postStoreMaybe(fn func() bool) {
	if a.preview != nil {
		_ = a.preview.tryPostNoSync(func() {
			if fn() && a.view != nil {
				a.view.SyncStore()
			}
		})
		return
	}
	if a.headless != nil {
		_ = a.headless.tryPostNoSync(func() {
			if fn() && a.view != nil {
				a.view.SyncStore()
			}
		})
		return
	}
	mygo.RunOnMain(func() {
		if fn() {
			a.afterStoreDomainChange()
		}
	})
}

// postSetup runs a setup callback on the UI thread and wakes only setup views.
func (a *App) postSetup(fn func()) {
	if a.preview != nil {
		_ = a.preview.tryPostWith(fn, func() {
			if a.view != nil {
				a.view.SyncSetup()
			}
		})
		return
	}
	if a.headless != nil {
		_ = a.headless.tryPostWith(fn, func() {
			if a.view != nil {
				a.view.SyncSetup()
			}
		})
		return
	}
	if a.win == nil {
		mygo.RunOnMain(func() {
			fn()
			if a.view != nil {
				a.view.SyncSetup()
			}
		})
		return
	}
	a.win.Update(func() {
		fn()
		if a.view != nil {
			a.view.SyncSetup()
		}
	})
}

// postUpdater runs an updater callback on the UI thread and wakes only updater views.
func (a *App) postUpdater(fn func()) {
	if a.preview != nil {
		_ = a.preview.tryPostWith(fn, func() {
			if a.view != nil {
				a.view.SyncUpdater()
			}
		})
		return
	}
	if a.headless != nil {
		_ = a.headless.tryPostWith(fn, func() {
			if a.view != nil {
				a.view.SyncUpdater()
			}
		})
		return
	}
	if a.win == nil {
		mygo.RunOnMain(func() {
			fn()
			if a.view != nil {
				a.view.SyncUpdater()
			}
		})
		return
	}
	a.win.Update(func() {
		fn()
		if a.view != nil {
			a.view.SyncUpdater()
		}
	})
}

func (a *App) afterStoreDomainChange() {
	const shellDomains = store.DirtySummary | store.DirtyJobStatus | store.DirtyJobs
	var syncShell bool
	if a.shell != nil && a.store != nil {
		syncShell = a.store.DirtyMask()&shellDomains != 0
	}
	if a.view != nil {
		a.view.SyncStore()
	}
	if syncShell {
		a.shell.Sync(a.store.Summary())
	}
}

func (a *App) afterStoreChange() {
	if a.view != nil {
		a.view.Sync()
	}
	if a.shell != nil {
		a.shell.Sync(a.store.Summary())
	}
}

func (a *App) stopCh() <-chan struct{} {
	if a.preview != nil {
		return a.preview.done
	}
	if a.headless != nil {
		return a.headless.done
	}
	return a.quitCh
}

// togglePanel opens the tray icon's panel next to the icon, or closes it.
func (a *App) togglePanel() {
	if a.panel != nil {
		a.panel.Close()
		return
	}
	tray := a.shell.Tray()
	if tray == nil {
		a.showWindow()
		return
	}
	if a.view != nil {
		a.view.PanelOpened()
		if a.view.Art != nil {
			a.view.Art.Resume()
		}
	}
	a.panel = mygo.NewFlyout(mygo.FlyoutOptions{
		Tray:      tray,
		Placement: mygo.PlacementBottom,
		Gap:       4,
		Width:     appui.PanelWidth,
		// Opened at the height the last one fitted, it does not show at
		// another for the frames before the view measures its content.
		Height:    cmp.Or(a.panelH, 460),
		Focusable: true,
		Shadow:    true,
		Popover:   runtime.GOOS == "darwin",
		Content:   ui.View(a.view.Panel),
	})
	a.panel.OnClosed(func() {
		a.panel = nil
		a.view.PanelClosed()
		a.syncArtLifecycle()
	})
}

func (a *App) syncArtLifecycle() {
	if a.view == nil || a.view.Art == nil {
		return
	}
	if !a.mainHidden || a.panel != nil || (a.notch != nil && a.notch.needsArtwork()) {
		a.view.Art.Resume()
		return
	}
	a.view.Art.Pause()
	a.view.Art.ReleaseDecoded()
}

// handleActivate restores the main window when the OS re-activates the app
// (for example, clicking the macOS Dock icon after closing the window to the
// tray, or while the tray flyout is open and the main window stays hidden).
func (a *App) handleActivate(hasVisibleWindows bool, show func()) {
	if a.quitting || show == nil {
		return
	}
	if !hasVisibleWindows || a.mainHidden {
		show()
	}
}

func (a *App) showWindow() {
	if a.win == nil {
		return
	}
	a.mainHidden = false
	if a.win.IsMinimized() {
		a.win.Restore()
	}
	a.win.Show()
	a.win.Focus()
	if a.view != nil {
		a.view.SetWindowHidden(false)
		if a.view.Art != nil {
			a.view.Art.Resume()
		}
		if a.view.Motion != nil {
			a.view.Motion.Resume()
		}
		a.view.Sync()
	}
}

// connect follows the backend the settings name, starting the embedded one
// in standalone mode.
func (a *App) connect() {
	a.disconnectPlayer()
	a.gen++
	gen := a.gen
	a.startErr = ""
	old := a.backend
	a.standaloneBackend = standaloneBackend{}
	a.store.Connect(nil)
	a.store.AutoRestart = false
	switch a.settings.Mode {
	case mode.Remote:
		if old != nil {
			go a.stopBackend(old)
		}
		c, err := a.newClient(a.settings.RemoteURL)
		if err != nil {
			a.startErr = err.Error()
			return
		}
		a.store.Connect(c)
		a.attachRemotePlayer(c, true)
		a.onFontPackConnected()
	case mode.Standalone:
		a.startLocal(gen, old)
	default:
		if old != nil {
			go a.stopBackend(old)
		}
	}
}

func (a *App) quit() {
	if a.quitting {
		return
	}
	a.quitting = true
	if a.view != nil {
		a.view.ShutdownRecognition()
	}
	if a.stopSafeArea != nil {
		a.stopSafeArea()
		a.stopSafeArea = nil
	}
	if a.stopBrowserDeepLinks != nil {
		a.stopBrowserDeepLinks()
		a.stopBrowserDeepLinks = nil
	}
	if a.stopBrowserRouter != nil {
		a.stopBrowserRouter()
		a.stopBrowserRouter = nil
	}
	if a.notch != nil {
		a.notch.close()
		a.notch = nil
	}
	playerDone := a.disconnectPlayer()
	a.closeFontPack()
	if a.quitCh != nil {
		close(a.quitCh)
	}
	if a.updater != nil {
		a.updater.Close()
	}
	if a.store != nil {
		a.store.Close()
	}
	if a.view != nil && a.view.Motion != nil {
		// Stops active motion cover players and in-flight fetches so no
		// partial rendition file is left behind.
		a.view.Motion.Close()
	}
	if a.shell != nil {
		a.shell.Close()
	}
	if a.backend != nil {
		// The backend saves its state and stops its workers; unfinished
		// jobs resume on the next launch.
		if runtime.GOOS == "js" {
			// Let the final history RPC finish before the in-page server
			// stops. Both may need another turn of the browser event loop.
			backend := a.backend
			go func() {
				if playerDone != nil {
					<-playerDone
				}
				a.stopBackend(backend)
			}()
		} else {
			a.stopBackend(a.backend)
		}
	}
	if a.clientLogs != nil {
		_ = a.clientLogs.Close()
	}
	if a.demoCancel != nil {
		a.demoCancel()
	}
}
