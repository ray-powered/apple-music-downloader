package ui

import (
	"reflect"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/locales"
	"amdl/internal/domain"
)

// appRuntimeSnap holds flat, comparable App settings and backend runtime flags
// synced into a single signal so unchanged Sync() calls are zero-cost no-ops.
type appRuntimeSnap struct {
	Settings     mode.Settings
	Starting     bool
	StartErr     string
	Shared       string
	ChosenLocale string
}

func configValEqual(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	switch va := a.(type) {
	case string:
		vb, ok := b.(string)
		return ok && va == vb
	case bool:
		vb, ok := b.(bool)
		return ok && va == vb
	case int:
		vb, ok := b.(int)
		return ok && va == vb
	case int64:
		vb, ok := b.(int64)
		return ok && va == vb
	case float64:
		vb, ok := b.(float64)
		return ok && va == vb
	case []string:
		vb, ok := b.([]string)
		if !ok || len(va) != len(vb) {
			return false
		}
		for i := range va {
			if va[i] != vb[i] {
				return false
			}
		}
		return true
	case []any:
		vb, ok := b.([]any)
		if !ok || len(va) != len(vb) {
			return false
		}
		for i := range va {
			if !configValEqual(va[i], vb[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		vb, ok := b.(map[string]any)
		if !ok || len(va) != len(vb) {
			return false
		}
		for k, val := range va {
			other, exists := vb[k]
			if !exists || !configValEqual(val, other) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(a, b)
	}
}

// entityRev pairs a per-entity revision signal with an active subscriber
// refcount and a preallocated cleanup closure so mounted Memo/Effect re-runs
// reuse the same signal with zero per-tick closure allocations while unmounted
// virtual-list rows release and prune dead keys.
type entityRev struct {
	sig     *ui.Signal[uint64]
	refs    int
	release func()
}

// appSignals holds the reactive MyGo 1.0 signals driving App's retained view.
// Lazily initialized on first use so struct-literal &App{} construction in
// tests and app.go works without a separate constructor.
type appSignals struct {
	ready bool
	ctx   *ui.Context
	batch *ui.Store[struct{}]

	// Domain revision signals driven by Store.TakeDirty() in SyncStore().
	revJobs            *ui.Signal[uint64]
	revJobStatus       *ui.Signal[uint64]
	revQueue           *ui.Signal[uint64]
	revRecords         *ui.Signal[uint64]
	revSummary         *ui.Signal[uint64]
	revConn            *ui.Signal[uint64]
	revSearch          *ui.Signal[uint64]
	revArtist          *ui.Signal[uint64]
	revAlbum           *ui.Signal[uint64]
	revOmni            *ui.Signal[uint64]
	revLibrary         *ui.Signal[uint64]
	revServer          *ui.Signal[uint64]
	noLocalAccount     *ui.Signal[bool]
	librarySyncBusy    *ui.Signal[bool]
	syncMasterUnloaded *ui.Signal[bool]
	classicCapable     *ui.Signal[bool]
	mvCapable          *ui.Signal[bool]
	drmPoolCapable     *ui.Signal[bool]
	setupBlocks        *ui.Signal[bool]
	revConfig          *ui.Signal[uint64]
	revLogin           *ui.Signal[uint64]
	revHooks           *ui.Signal[uint64]
	revRules           *ui.Signal[uint64]
	revNotice          *ui.Signal[uint64]
	revActivity        *ui.Signal[uint64]
	revThemes          *ui.Signal[uint64]
	revDRM             *ui.Signal[uint64]
	revCloud           *ui.Signal[uint64]
	revRecognize       *ui.Signal[uint64]
	cloudOpen          *ui.Signal[bool]

	// Non-store domain revisions: Setup, Updater, and scoped per-feature UI
	// form/drag revisions (each read only by its own feature subtree).
	revSetup              *ui.Signal[uint64]
	revUpdater            *ui.Signal[uint64]
	revSettingsForm       *ui.Signal[uint64]
	revOrderDrag          *ui.Signal[uint64]
	revDRMDrag            *ui.Signal[uint64]
	revQueueDrag          *ui.Signal[uint64]
	revHookForm           *ui.Signal[uint64]
	revRuleForm           *ui.Signal[uint64]
	revTune               *ui.Signal[uint64]
	revSearchUI           *ui.Signal[uint64]
	revLibraryUI          *ui.Signal[uint64]
	revThemeDraft         *ui.Signal[uint64]
	revWallpaper          *ui.Signal[uint64]
	revWallpaperPresented *ui.Signal[uint64]
	revHeroShadow         *ui.Signal[uint64]
	revWrapperConnect     *ui.Signal[uint64]
	revRoute              *ui.Signal[uint64]

	// Per-key Config value signals created via ui.NewSignalFunc with
	// slice/map-safe deep equality (never panicking on []any values).
	configSigs map[string]*ui.Signal[any]

	// Flat comparable App runtime and transient state signals.
	appRuntime    *ui.Signal[appRuntimeSnap]
	copiedURL     *ui.Signal[string]
	dropping      *ui.Signal[string]
	dropSinceNano *ui.Signal[int64]
	downloadAsk   *ui.Signal[*downloadAsk]
	syncGuide     *ui.Signal[*syncGuideState]
	focusFieldReq *ui.Signal[uint64]

	// Entity-level revision signals driven by Store.TakeDirty() delta maps
	// so ticking one job or one track wakes only readers of that entity.
	// Ref-counted via ui.OnCleanup so unmounted virtual rows are reclaimed.
	jobRevs           map[string]*entityRev
	itemRevs          map[store.ItemKey]*entityRev
	recordRevs        map[domain.ResourceRef]*entityRev
	entityPruneQueued bool

	// Bounded reactive stores reconciled via ui.Reconcile + ui.ForStore.
	hooksStore      *ui.Store[[]hookSnap]
	rulesStore      *ui.Store[[]ruleSnap]
	accountsStore   *ui.Store[[]accountSnap]
	failedAddsStore *ui.Store[[]failedAddSnap]
	omniLinksStore  *ui.Store[[]omniLinkSnap]
	panelMiniStore  *ui.Store[[]panelMiniSnap]
	revNowHandoff   *ui.Signal[uint64]

	// Hidden-window deferral: while the main window is hidden and the tray
	// panel is closed, background Store domain + entity deltas accumulate here
	// and flush in a single batch when either window becomes visible.
	mainHidden    bool
	panelOpen     bool
	deferredDelta store.DirtyDelta

	// fly bumps during shared-element flight and slide animation frames.
	fly *ui.Signal[uint64]
	// scrolled bumps when scrollbar hold/fade transitions need to run.
	scrolled *ui.Signal[uint64]
	// scrolling tracks whether any scroll container moved within scrollHold,
	// avoiding per-frame wakeups on stage/album bars while scrolling continues.
	scrolling *ui.Signal[bool]
	// scrollAlpha drives per-container Element.ScrollbarStyle opacity during
	// overlay scrollbar hold/fade without invoking window-wide SetTheme.
	scrollAlpha *ui.Signal[float32]
	// edgeFades mirrors App.EdgeFades so fadeEdges effects only wake when the
	// setting toggles rather than on every store revision tick.
	edgeFades *ui.Signal[bool]
	// etaTick bumps periodically while a job runs so speed and ETA age cleanly
	// during stalls without rebuilding the rest of the window.
	etaTick *ui.Signal[uint64]

	screen           *ui.Signal[Screen]
	tab              *ui.Signal[int]
	theme            *ui.Signal[string]
	opaque           *ui.Signal[bool]
	sidebar          *ui.Signal[bool]
	sideWidth        *ui.Signal[float32]
	mainSize         *ui.Signal[ui.Size]
	suppressHoverTip *ui.Signal[bool]
	linkOver         *ui.Signal[bool]
	fileOver         *ui.Signal[bool]

	webSafeArea           *ui.Signal[ui.Insets]
	drawerOpen            *ui.Signal[bool]
	mobileSettingsSection *ui.Signal[string]
	albumMobilePane       *ui.Signal[int]

	deleteOpen         *ui.Signal[bool]
	removeOpen         *ui.Signal[bool]
	clearOpen          *ui.Signal[bool]
	artistConfirmOpen  *ui.Signal[bool]
	downloadOpen       *ui.Signal[bool]
	hookOpen           *ui.Signal[bool]
	ruleOpen           *ui.Signal[bool]
	tuneOpen           *ui.Signal[bool]
	updateNotesOpen    *ui.Signal[bool]
	wrapperConnectOpen *ui.Signal[bool]

	fieldTxt         *ui.Signal[string]
	fieldComposing   *ui.Signal[string]
	suggestions      *ui.Signal[*suggestionMenu]
	suggestionsVis   *ui.Signal[bool]
	searchSel        *ui.Signal[string]
	searchSelIdx     *ui.Selector[string]
	rovingHit        *ui.Signal[string]
	rovingHitIdx     *ui.Selector[string]
	searchKeyed      *ui.Signal[bool]
	searchReveal     *ui.Signal[uint64]
	artistActive     *ui.Signal[bool]
	gridFocusReq     *ui.Signal[uint64]
	overviewGlide    *ui.Signal[bool]
	albumRepairingID *ui.Signal[string]
}

func (a *App) ensureSignals() {
	if a.sig.ready {
		return
	}
	a.sig.ready = true
	a.sig.batch = ui.NewStore(struct{}{})
	a.sig.revJobs = ui.NewSignal(uint64(1))
	a.sig.revJobStatus = ui.NewSignal(uint64(1))
	a.sig.revQueue = ui.NewSignal(uint64(1))
	a.sig.revRecords = ui.NewSignal(uint64(1))
	a.sig.revSummary = ui.NewSignal(uint64(1))
	a.sig.revConn = ui.NewSignal(uint64(1))
	a.sig.revSearch = ui.NewSignal(uint64(1))
	a.sig.revArtist = ui.NewSignal(uint64(1))
	a.sig.revAlbum = ui.NewSignal(uint64(1))
	a.sig.revOmni = ui.NewSignal(uint64(1))
	a.sig.revLibrary = ui.NewSignal(uint64(1))
	a.sig.revServer = ui.NewSignal(uint64(1))
	a.sig.noLocalAccount = ui.NewSignal(a.computeLocalAccountMissing())
	a.sig.librarySyncBusy = ui.NewSignal(a.computeLibrarySyncBusy())
	a.sig.syncMasterUnloaded = ui.NewSignal(a.computeSyncMasterUnloaded())
	a.sig.classicCapable = ui.NewSignal(a.computeClassicSupported())
	a.sig.mvCapable = ui.NewSignal(a.computeMVSupported())
	a.sig.drmPoolCapable = ui.NewSignal(a.computeDRMPoolSupported())
	a.sig.setupBlocks = ui.NewSignal(a.SetupBlocksNavigation())
	a.sig.revConfig = ui.NewSignal(uint64(1))
	a.sig.revLogin = ui.NewSignal(uint64(1))
	a.sig.revHooks = ui.NewSignal(uint64(1))
	a.sig.revRules = ui.NewSignal(uint64(1))
	a.sig.revNotice = ui.NewSignal(uint64(1))
	a.sig.revActivity = ui.NewSignal(uint64(1))
	a.sig.revThemes = ui.NewSignal(uint64(1))
	a.sig.revDRM = ui.NewSignal(uint64(1))
	a.sig.revCloud = ui.NewSignal(uint64(1))
	a.sig.revRecognize = ui.NewSignal(uint64(1))
	a.sig.cloudOpen = ui.NewSignal(false)
	a.sig.revSetup = ui.NewSignal(uint64(1))
	a.sig.revUpdater = ui.NewSignal(uint64(1))
	a.sig.revSettingsForm = ui.NewSignal(uint64(1))
	a.sig.revOrderDrag = ui.NewSignal(uint64(1))
	a.sig.revDRMDrag = ui.NewSignal(uint64(1))
	a.sig.revQueueDrag = ui.NewSignal(uint64(1))
	a.sig.revHookForm = ui.NewSignal(uint64(1))
	a.sig.revRuleForm = ui.NewSignal(uint64(1))
	a.sig.revTune = ui.NewSignal(uint64(1))
	a.sig.revNowHandoff = ui.NewSignal(uint64(1))
	a.sig.revSearchUI = ui.NewSignal(uint64(1))
	a.sig.revLibraryUI = ui.NewSignal(uint64(1))
	a.sig.revThemeDraft = ui.NewSignal(uint64(1))
	a.sig.revWallpaper = ui.NewSignal(uint64(1))
	a.sig.revWallpaperPresented = ui.NewSignal(uint64(1))
	a.sig.revHeroShadow = ui.NewSignal(uint64(1))
	a.sig.revWrapperConnect = ui.NewSignal(uint64(1))
	a.sig.revRoute = ui.NewSignal(a.routeResolveSeq)
	a.sig.configSigs = map[string]*ui.Signal[any]{}
	a.sig.appRuntime = ui.NewSignal(a.snapshotAppRuntime())
	a.sig.copiedURL = ui.NewSignal(a.copiedURL)
	a.sig.dropping = ui.NewSignal(a.dropping)
	var dropNano int64
	if !a.dropSince.IsZero() {
		dropNano = a.dropSince.UnixNano()
	}
	a.sig.dropSinceNano = ui.NewSignal(dropNano)
	a.sig.downloadAsk = ui.NewSignal(a.asking)
	a.sig.syncGuide = ui.NewSignal(a.set.SyncGuide)
	a.sig.albumRepairingID = ui.NewSignal("")
	a.sig.focusFieldReq = ui.NewSignal(uint64(0))
	a.sig.jobRevs = map[string]*entityRev{}
	a.sig.itemRevs = map[store.ItemKey]*entityRev{}
	a.sig.recordRevs = map[domain.ResourceRef]*entityRev{}
	a.sig.fly = ui.NewSignal(uint64(1))
	a.sig.scrolled = ui.NewSignal(uint64(1))
	a.sig.scrolling = ui.NewSignal(false)
	initScrollAlpha := float32(0)
	if a.ScrollbarsAlways {
		initScrollAlpha = 0.34
	}
	a.sig.scrollAlpha = ui.NewSignal(initScrollAlpha)
	a.sig.edgeFades = ui.NewSignal(a.EdgeFades)
	a.sig.etaTick = ui.NewSignal(uint64(1))

	a.sig.screen = ui.NewSignal(a.Screen)
	a.sig.tab = ui.NewSignal(a.Tab)
	a.sig.theme = ui.NewSignal(a.effectiveTheme())
	a.sig.opaque = ui.NewSignal(a.Opaque)
	a.sig.sidebar = ui.NewSignal(a.SidebarShown())
	a.sig.sideWidth = ui.NewSignal(float32(0))
	a.sig.mainSize = ui.NewSignal(ui.Size{})
	a.sig.suppressHoverTip = ui.NewSignal(false)
	a.sig.linkOver = ui.NewSignal(a.linkOver)
	a.sig.fileOver = ui.NewSignal(a.fileOver)
	a.sig.webSafeArea = ui.NewSignal(ui.Insets{})
	a.sig.drawerOpen = ui.NewSignal(false)
	a.sig.mobileSettingsSection = ui.NewSignal("")
	a.sig.albumMobilePane = ui.NewSignal(0)

	a.sig.deleteOpen = ui.NewSignal(a.deleteOpen)
	a.sig.removeOpen = ui.NewSignal(a.removeOpen)
	a.sig.clearOpen = ui.NewSignal(a.clearOpen)
	a.sig.artistConfirmOpen = ui.NewSignal(a.artistConfirmOpen)
	a.sig.downloadOpen = ui.NewSignal(a.asking != nil && a.asking.open)
	a.sig.hookOpen = ui.NewSignal(a.HookAsk != nil && a.HookAsk.Open)
	a.sig.ruleOpen = ui.NewSignal(a.RuleAsk != nil && a.RuleAsk.Open)
	a.sig.tuneOpen = ui.NewSignal(a.tune.open)
	a.sig.updateNotesOpen = ui.NewSignal(a.updateNotesOpen)
	a.sig.wrapperConnectOpen = ui.NewSignal(a.wrapperConnect != nil && a.wrapperConnect.Open)

	txt := a.fieldTxt
	if a.Store != nil && txt == "" {
		txt = a.Store.Omni.Text
	}
	a.sig.fieldTxt = ui.NewSignal(txt)
	a.sig.fieldComposing = ui.NewSignal("")
	a.sig.suggestions = ui.NewSignal[*suggestionMenu](nil)
	a.sig.suggestionsVis = ui.NewSignal(false)
	a.sig.searchSel = ui.NewSignal(a.searchSel)
	a.sig.searchSelIdx = ui.NewSelector(a.sig.searchSel)
	a.sig.rovingHit = ui.NewSignal(a.computeRovingHitKey())
	a.sig.rovingHitIdx = ui.NewSelector(a.sig.rovingHit)
	a.sig.searchKeyed = ui.NewSignal(a.searchKeyed)
	a.sig.searchReveal = ui.NewSignal(uint64(0))
	a.sig.artistActive = ui.NewSignal(a.Store != nil && a.Store.Search.Artist.ID != "")
	a.sig.gridFocusReq = ui.NewSignal(uint64(0))
	a.sig.overviewGlide = ui.NewSignal(false)
	a.set.Order.EnsureSignals()
	a.qd.ensureSignals()
}

func (a *App) effectiveTheme() string {
	if a.Theme != "" {
		return a.Theme
	}
	return a.Settings.Theme
}

func (a *App) newEntityRev() *entityRev {
	e := &entityRev{sig: ui.NewSignal(uint64(1))}
	e.release = func() {
		if e.refs > 0 {
			e.refs--
			if e.refs == 0 {
				a.scheduleEntityPrune()
			}
		}
	}
	return e
}

func (a *App) scheduleEntityPrune() {
	if a.sig.entityPruneQueued || a.sig.ctx == nil {
		return
	}
	a.sig.entityPruneQueued = true
	a.sig.ctx.Post(a.pruneEntityRevs)
}

func (a *App) pruneEntityRevs() {
	a.sig.entityPruneQueued = false
	for id, e := range a.sig.jobRevs {
		if e.refs <= 0 {
			delete(a.sig.jobRevs, id)
		}
	}
	for ik, e := range a.sig.itemRevs {
		if e.refs <= 0 {
			delete(a.sig.itemRevs, ik)
		}
	}
	for ref, e := range a.sig.recordRevs {
		if e.refs <= 0 {
			delete(a.sig.recordRevs, ref)
		}
	}
}

// jobRev subscribes the caller to mutations of a single job ID without waking
// on other jobs' progress ticks.
func (a *App) jobRev(id string) uint64 {
	if id == "" {
		return 0
	}
	a.ensureSignals()
	e := a.sig.jobRevs[id]
	if e == nil {
		e = a.newEntityRev()
		a.sig.jobRevs[id] = e
	}
	e.refs++
	ui.OnCleanup(e.release)
	return e.sig.Get()
}

// itemRev subscribes the caller to mutations of a single track item within a
// job so progress ticks on track i never wake sibling track rows.
func (a *App) itemRev(jobID, itemID string) uint64 {
	if jobID == "" || itemID == "" {
		return 0
	}
	a.ensureSignals()
	k := store.ItemKey{JobID: jobID, ItemID: itemID}
	e := a.sig.itemRevs[k]
	if e == nil {
		e = a.newEntityRev()
		a.sig.itemRevs[k] = e
	}
	e.refs++
	ui.OnCleanup(e.release)
	return e.sig.Get()
}

// recordRev subscribes the caller to mutations of a single ResourceRef record.
func (a *App) recordRev(ref domain.ResourceRef) uint64 {
	if ref.ID == "" {
		return 0
	}
	a.ensureSignals()
	e := a.sig.recordRevs[ref]
	if e == nil {
		e = a.newEntityRev()
		a.sig.recordRevs[ref] = e
	}
	e.refs++
	ui.OnCleanup(e.release)
	return e.sig.Get()
}

// configVal subscribes the caller to a single backend Config key using a
// slice/map-safe ui.NewSignalFunc comparator so mutating one key (including
// []any values like download.quality_priority) never panics or wakes other keys.
func (a *App) configVal(key string) any {
	if key == "" {
		return nil
	}
	a.ensureSignals()
	sig := a.sig.configSigs[key]
	if sig == nil {
		var initVal any
		if a.Store != nil {
			initVal = a.Store.Config.Value(key)
		}
		sig = ui.NewSignalFunc(initVal, configValEqual)
		a.sig.configSigs[key] = sig
	}
	return sig.Get()
}

func (a *App) snapshotAppRuntime() appRuntimeSnap {
	snap := appRuntimeSnap{
		Settings: a.Settings,
	}
	if a.Act != nil {
		snap.Starting = a.Act.Starting()
		snap.StartErr = a.Act.StartErr()
		snap.Shared = a.Act.Shared()
		snap.ChosenLocale = a.Act.ChosenLocale()
	}
	return snap
}

func (a *App) syncSettingsConnGen() bool {
	if a.Store == nil {
		return false
	}
	gen := a.Store.ConnGen()
	e := &a.set.Edit
	if e.ConnGen == 0 {
		e.ConnGen = gen
		return false
	}
	if e.ConnGen != gen {
		e.ConnGen = gen
		e.ResetForConnection()
		a.savedHomeView = nil
		a.pendingScrolls = nil
		return true
	}
	return false
}

func (a *App) syncSheetConnGen() (hookChanged, ruleChanged bool) {
	if a.Store == nil {
		return false, false
	}
	gen := a.Store.ConnGen()
	if d := a.HookAsk; d != nil && d.Busy && d.SaveConnGen != 0 && d.SaveConnGen != gen {
		d.Busy = false
		d.SaveSeq++
		d.SaveConnGen = 0
		d.Err = locales.StoreNotConnected()
		hookChanged = true
	}
	if d := a.RuleAsk; d != nil && d.Busy && d.SaveConnGen != 0 && d.SaveConnGen != gen {
		d.Busy = false
		d.SaveSeq++
		d.SaveConnGen = 0
		d.Err = locales.StoreNotConnected()
		ruleChanged = true
	}
	return hookChanged, ruleChanged
}

// Sync mirrors plain fields of App into its reactive signals and wakes view
// bindings across domains. Safe to call from event handlers, setup/update
// callers, and tests (never from inside a view body or Effect). Background
// Store posts use SyncStore() instead to wake only dirty domains.
func (a *App) Sync() {
	a.ensureSignals()
	if a.Store != nil {
		a.syncSettingsConnGen()
		a.syncSheetConnGen()
		if delta := a.Store.TakeDirty(); delta.Reset && a.dropping != "" && a.Store.ConnGen() != a.dropConnGen {
			a.clearDropState()
		}
		if a.Screen == ScreenAlbum {
			a.followAlbumJob()
			if delta := a.Store.TakeDirty(); delta.Reset && a.dropping != "" && a.Store.ConnGen() != a.dropConnGen {
				a.clearDropState()
			}
		}
	}
	a.batch(func() {
		a.syncAppFields()
		a.flushStoreDelta(store.DirtyDelta{Domains: store.DirtyAll, AllJobs: true, Reset: true})
		bumpSignal(a.sig.revSetup)
		bumpSignal(a.sig.revUpdater)
		bumpSignal(a.sig.revSettingsForm)
		bumpSignal(a.sig.revOrderDrag)
		bumpSignal(a.sig.revDRMDrag)
		bumpSignal(a.sig.revQueueDrag)
		bumpSignal(a.sig.revHookForm)
		bumpSignal(a.sig.revRuleForm)
		bumpSignal(a.sig.revTune)
		bumpSignal(a.sig.revSearchUI)
		bumpSignal(a.sig.revLibraryUI)
		bumpSignal(a.sig.revWrapperConnect)
	})
}

func (a *App) batch(fn func()) {
	a.sig.batch.Update(func(*struct{}) { fn() })
}

// SyncStore drains Store.TakeDirty() and bumps only the domain and entity
// signals that changed, deferring updates while the main window is hidden and
// the tray panel is closed.
func (a *App) SyncStore() {
	a.ensureSignals()
	if a.Store == nil {
		return
	}
	delta := a.Store.TakeDirty()
	if delta.Empty() {
		return
	}
	if delta.Reset {
		if a.syncSettingsConnGen() {
			bumpSignal(a.sig.revSettingsForm)
		}
		hookChanged, ruleChanged := a.syncSheetConnGen()
		if hookChanged {
			bumpSignal(a.sig.revHookForm)
		}
		if ruleChanged {
			bumpSignal(a.sig.revRuleForm)
		}
		if a.dropping != "" && a.Store.ConnGen() != a.dropConnGen {
			a.clearDropState()
		}
	}
	a.settleRouteJobEpoch()
	if a.micStop != nil && (delta.Reset || delta.Domains&store.DirtyRecognize != 0) &&
		(!a.Store.Recognize.Listening || a.Store.RecognizeSeq() != a.micSeq) {
		fn := a.micStop
		a.micStop = nil
		fn(!delta.Reset)
	}
	if a.Screen == ScreenAlbum && (delta.Domains&(store.DirtyJobs|store.DirtyJobStatus|store.DirtyRecords|store.DirtyAlbum) != 0) {
		a.followAlbumJob()
		if extra := a.Store.TakeDirty(); !extra.Empty() {
			delta.Merge(extra)
		}
	}
	if a.sig.mainHidden && !a.sig.panelOpen {
		a.sig.deferredDelta.Merge(delta)
		return
	}
	a.flushStoreDelta(delta)
}

// SyncSetup wakes views observing setup.Flow state.
func (a *App) SyncSetup() {
	a.ensureSignals()
	a.settleRouteJobEpoch()
	a.sig.setupBlocks.Set(a.SetupBlocksNavigation())
	a.sig.revRoute.Set(a.routeResolveSeq)
	bumpSignal(a.sig.revSetup)
}

// SyncUpdater wakes views observing updater.Updater state.
func (a *App) SyncUpdater() {
	a.ensureSignals()
	if a.updateNotesOpen && (a.Updater == nil || a.Updater.Available == nil) {
		a.updateNotesOpen = false
		a.sig.updateNotesOpen.Set(false)
	}
	bumpSignal(a.sig.revUpdater)
}

// SetWindowHidden updates whether the main window is hidden; restoring
// visibility flushes any Store deltas deferred while hidden.
func (a *App) SetWindowHidden(hidden bool) {
	a.ensureSignals()
	a.sig.mainHidden = hidden
	if !hidden && !a.sig.deferredDelta.Empty() {
		delta := a.sig.deferredDelta
		a.sig.deferredDelta = store.DirtyDelta{}
		a.flushStoreDelta(delta)
	}
}

// PanelOpened marks the tray flyout panel open and flushes any Store deltas
// deferred while both windows were hidden.
func (a *App) PanelOpened() {
	a.ensureSignals()
	a.sig.panelOpen = true
	if !a.sig.deferredDelta.Empty() {
		delta := a.sig.deferredDelta
		a.sig.deferredDelta = store.DirtyDelta{}
		a.flushStoreDelta(delta)
	}
	if a.sig.panelMiniStore != nil {
		fresh := a.snapshotPanelMini()
		a.sig.panelMiniStore.Update(func(dst *[]panelMiniSnap) {
			ui.Reconcile(dst, fresh, func(s panelMiniSnap) string { return s.ID })
		})
	}
}

func (a *App) syncAppFields() {
	if a.Screen == ScreenSetup {
		a.linkOver = false
		a.fileOver = false
	}
	a.sig.screen.Set(a.Screen)
	a.sig.tab.Set(a.Tab)
	a.sig.theme.Set(a.effectiveTheme())
	a.sig.opaque.Set(a.Opaque)
	a.sig.edgeFades.Set(a.EdgeFades)
	a.sig.sidebar.Set(a.SidebarShown())
	a.settleRouteJobEpoch()
	a.sig.setupBlocks.Set(a.SetupBlocksNavigation())
	a.sig.revRoute.Set(a.routeResolveSeq)
	a.sig.librarySyncBusy.Set(a.computeLibrarySyncBusy())
	a.sig.syncMasterUnloaded.Set(a.computeSyncMasterUnloaded())
	a.sig.linkOver.Set(a.linkOver)
	a.sig.fileOver.Set(a.fileOver)
	a.sig.deleteOpen.Set(a.deleteOpen)
	a.sig.removeOpen.Set(a.removeOpen)
	a.sig.clearOpen.Set(a.clearOpen)
	a.sig.artistConfirmOpen.Set(a.artistConfirmOpen)
	a.sig.downloadOpen.Set(a.asking != nil && a.asking.open)
	a.sig.hookOpen.Set(a.HookAsk != nil && a.HookAsk.Open)
	a.sig.ruleOpen.Set(a.RuleAsk != nil && a.RuleAsk.Open)
	a.sig.tuneOpen.Set(a.tune.open)
	if a.updateNotesOpen && (a.Updater == nil || a.Updater.Available == nil) {
		a.updateNotesOpen = false
	}
	a.sig.updateNotesOpen.Set(a.updateNotesOpen)
	a.sig.wrapperConnectOpen.Set(a.wrapperConnect != nil && a.wrapperConnect.Open)
	a.sig.appRuntime.Set(a.snapshotAppRuntime())
	a.sig.copiedURL.Set(a.copiedURL)
	a.sig.dropping.Set(a.dropping)
	var dropNano int64
	if !a.dropSince.IsZero() {
		dropNano = a.dropSince.UnixNano()
	}
	a.sig.dropSinceNano.Set(dropNano)
	a.sig.downloadAsk.Set(a.asking)
	a.sig.syncGuide.Set(a.set.SyncGuide)
	if a.focusField {
		bumpSignal(a.sig.focusFieldReq)
	}
	if a.Store != nil && a.fieldTxt != a.Store.Omni.Text {
		a.fieldTxt = a.Store.Omni.Text
	}
	if a.sig.fieldTxt.Peek() != a.fieldTxt {
		a.sig.fieldTxt.Set(a.fieldTxt)
	}
	a.syncSearchSel()
}

func (a *App) flushStoreDelta(delta store.DirtyDelta) {
	if delta.Empty() {
		return
	}
	mask := delta.Domains
	a.batch(func() {
		if mask&store.DirtyJobs != 0 {
			bumpSignal(a.sig.revJobs)
		}
		if mask&store.DirtyJobStatus != 0 {
			bumpSignal(a.sig.revJobStatus)
		}
		if mask&store.DirtyQueue != 0 {
			bumpSignal(a.sig.revQueue)
		}
		if mask&store.DirtyRecords != 0 {
			bumpSignal(a.sig.revRecords)
		}
		if mask&store.DirtySummary != 0 {
			bumpSignal(a.sig.revSummary)
		}
		if mask&store.DirtyConn != 0 {
			bumpSignal(a.sig.revConn)
		}
		if mask&store.DirtySearch != 0 {
			bumpSignal(a.sig.revSearch)
			a.sig.rovingHit.Set(a.computeRovingHitKey())
		}
		if mask&store.DirtyArtist != 0 {
			bumpSignal(a.sig.revArtist)
			a.sig.artistActive.Set(a.Store != nil && a.Store.Search.Artist.ID != "")
			a.sig.rovingHit.Set(a.computeRovingHitKey())
		}
		if mask&store.DirtyAlbum != 0 {
			bumpSignal(a.sig.revAlbum)
		}
		if mask&store.DirtyOmni != 0 {
			bumpSignal(a.sig.revOmni)
			if a.Store != nil && a.fieldTxt != a.Store.Omni.Text {
				a.fieldTxt = a.Store.Omni.Text
			}
			if a.sig.fieldTxt.Peek() != a.fieldTxt {
				a.sig.fieldTxt.Set(a.fieldTxt)
			}
		}
		if mask&store.DirtyLibrary != 0 {
			bumpSignal(a.sig.revLibrary)
		}
		if mask&store.DirtyServer != 0 {
			bumpSignal(a.sig.revServer)
			a.sig.noLocalAccount.Set(a.computeLocalAccountMissing())
			a.sig.librarySyncBusy.Set(a.computeLibrarySyncBusy())
			a.sig.syncMasterUnloaded.Set(a.computeSyncMasterUnloaded())
			a.sig.classicCapable.Set(a.computeClassicSupported())
			a.sig.mvCapable.Set(a.computeMVSupported())
			a.sig.drmPoolCapable.Set(a.computeDRMPoolSupported())
			a.sig.setupBlocks.Set(a.SetupBlocksNavigation())
		}
		if mask&store.DirtyConfig != 0 {
			bumpSignal(a.sig.revConfig)
			if a.Store != nil {
				for k, sig := range a.sig.configSigs {
					sig.Set(a.Store.Config.Value(k))
				}
			}
		}
		if mask&store.DirtyLogin != 0 {
			bumpSignal(a.sig.revLogin)
		}
		if mask&store.DirtyHooks != 0 {
			bumpSignal(a.sig.revHooks)
		}
		if mask&store.DirtyRules != 0 {
			bumpSignal(a.sig.revRules)
		}
		if mask&store.DirtyNotice != 0 {
			bumpSignal(a.sig.revNotice)
		}
		if mask&store.DirtyActivity != 0 {
			bumpSignal(a.sig.revActivity)
		}
		if mask&store.DirtyThemes != 0 {
			bumpSignal(a.sig.revThemes)
		}
		if mask&store.DirtyCloudLibrary != 0 {
			bumpSignal(a.sig.revCloud)
		}
		if mask&store.DirtyRecognize != 0 {
			bumpSignal(a.sig.revRecognize)
		}
		if mask&store.DirtyServer != 0 && a.Store != nil && !a.Demo && a.BrowserDemo == nil {
			a.Store.PrimeCloudActivity()
		}
		if mask&store.DirtyDRM != 0 {
			bumpSignal(a.sig.revDRM)
		}

		// Entity-level signals: wake only actively subscribed mutated jobs,
		// items, and records, pruning any unmounted entries on the spot.
		if delta.AllJobs || delta.Reset {
			for id, e := range a.sig.jobRevs {
				if e.refs <= 0 {
					delete(a.sig.jobRevs, id)
					continue
				}
				bumpSignal(e.sig)
			}
			for ik, e := range a.sig.itemRevs {
				if e.refs <= 0 {
					delete(a.sig.itemRevs, ik)
					continue
				}
				bumpSignal(e.sig)
			}
		} else {
			for id := range delta.Jobs {
				if e := a.sig.jobRevs[id]; e != nil {
					if e.refs <= 0 {
						delete(a.sig.jobRevs, id)
						continue
					}
					bumpSignal(e.sig)
				}
			}
			for ik := range delta.Items {
				if e := a.sig.itemRevs[ik]; e != nil {
					if e.refs <= 0 {
						delete(a.sig.itemRevs, ik)
						continue
					}
					bumpSignal(e.sig)
				}
			}
		}
		if delta.Reset {
			for ref, e := range a.sig.recordRevs {
				if e.refs <= 0 {
					delete(a.sig.recordRevs, ref)
					continue
				}
				bumpSignal(e.sig)
			}
		} else {
			for ref := range delta.Records {
				if e := a.sig.recordRevs[ref]; e != nil {
					if e.refs <= 0 {
						delete(a.sig.recordRevs, ref)
						continue
					}
					bumpSignal(e.sig)
				}
			}
		}

		// Reconcile mounted bounded ui.Store lists only for their dirty domains.
		a.reconcileBoundedLists(mask, delta.AllJobs || delta.Reset)
	})
}

// syncSearchSel mirrors search selection and artist-layer state into targeted
// signals + O(1) Selectors without waking unrelated domain subscribers.
func (a *App) syncSearchSel() {
	a.ensureSignals()
	a.sig.searchSel.Set(a.searchSel)
	a.sig.rovingHit.Set(a.computeRovingHitKey())
	a.sig.searchKeyed.Set(a.searchKeyed)
	a.sig.artistActive.Set(a.Store != nil && a.Store.Search.Artist.ID != "")
	if a.searchReveal {
		a.sig.searchReveal.Set(a.sig.searchReveal.Peek() + 1)
	}
}

// Bump wakes reactive readers after a store, artwork, motion, setup, updater,
// or handler state mutation.
func (a *App) Bump() { a.Sync() }

// bumpFly wakes flight-bound styles and layers on an animation frame.
func (a *App) bumpFly() {
	a.ensureSignals()
	a.sig.fly.Set(a.sig.fly.Peek() + 1)
}

// bumpScrolled wakes scrollbar fade and edge-fade listeners.
func (a *App) bumpScrolled() {
	a.ensureSignals()
	a.sig.scrolled.Set(a.sig.scrolled.Peek() + 1)
}

// bumpETA wakes running-job speed and remaining-time readers without bumping rev.
func (a *App) bumpETA() {
	a.ensureSignals()
	a.sig.etaTick.Set(a.sig.etaTick.Peek() + 1)
}

// SetOpaque updates a.Opaque and notifies the view.
func (a *App) SetOpaque(opaque bool) {
	a.Opaque = opaque
	a.ensureSignals()
	a.sig.opaque.Set(opaque)
}

// attachCtx records the mounted window context on App for reactive helpers
// evaluated during synchronous signal flushes.
func (a *App) attachCtx(c *ui.Context) {
	a.ensureSignals()
	prev := a.sig.ctx
	a.sig.ctx = c
	ui.OnCleanup(func() {
		if a.sig.ctx == c {
			a.sig.ctx = prev
		}
		a.pruneEntityRevs()
	})
}

func (a *App) uiCtx() *ui.Context {
	if a.sig.ctx != nil {
		return a.sig.ctx
	}
	return ui.Current()
}

// sidebarOpen reports whether the sidebar is open for the current window width,
// subscribing reactive callers to both user toggles and window resizes.
func (a *App) sidebarOpen() bool {
	if a.sig.ready {
		_ = a.sig.sidebar.Get()
		if c := a.uiCtx(); c != nil {
			if w := c.Size().Get().Width; w > 0 && a.winW != w {
				a.followWidth(w)
			}
		}
	}
	return a.SidebarShown()
}

// isCompact reports whether the content column is narrower than compactContent,
// subscribing reactive callers to width, sidebar, and screen changes.
func (a *App) isCompact() bool {
	if a.sig.ready {
		if c := a.uiCtx(); c != nil {
			w := c.Size().Get().Width
			target := float32(0)
			if a.sidebarPushOpen() {
				target = sidebarWidth
			}
			a.compact = w-target < compactContent
			return a.compact
		}
	}
	return a.compact
}
