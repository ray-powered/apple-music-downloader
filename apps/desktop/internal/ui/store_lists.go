package ui

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/ruleshooks"
	"amdl/internal/domain"
)

type accountSnap struct {
	ID                 string
	Name               string
	Region             string
	State              string
	Default            bool
	IsDefaultRow       bool
	Position           int
	Enabled            bool
	LibrarySync        bool
	AppleLibrary       bool
	NeedsLogin         bool
	DeviceLimitReached bool
	Locked             bool
	SubKind            uint8
	SubExpiresNano     int64
}

const (
	accountSubNone uint8 = iota
	accountSubActive
	accountSubExpired
	accountSubInactive
)

type failedAddSnap struct {
	ID         int64
	Kind       domain.PendingAddKind
	CatalogID  string
	Storefront string
	LastError  string
}

const maxOmniArtistShelves = 6

type omniArtistShelfSnap struct {
	ID         string
	Label      string
	Count      int
	TrackCount int
	Selected   bool
}

type omniLinkSnap struct {
	URL              string
	State            store.LinkState
	Err              string
	ErrCode          string
	LookupType       string
	LookupID         string
	Title            string
	ArtistName       string
	CuratorName      string
	ArtworkURL       string
	BgColor          string
	TextColor1       string
	TextColor2       string
	TextColor3       string
	TextColor4       string
	TrackCount       int
	DurationMS       int
	Storefront       string
	ContentRating    string
	Refused          string
	HasClient        bool
	Running          bool
	Held             bool
	Openable         bool
	ArtistReleases   int
	ArtistTracks     int
	ArtistVideos     int
	ArtistNoShelves  bool
	ArtistShelfCount int
	ArtistShelves    [maxOmniArtistShelves]omniArtistShelfSnap
}

type panelMiniSnap struct {
	ID          string
	Title       string
	Type        string
	ArtistName  string
	CuratorName string
	Input       string
	ArtworkURL  string
	BgColor     string
	Text1       string
	Text2       string
	Text3       string
	Text4       string
	Status      domain.JobStatus
	Done        int
	TotalItems  int
	Percent     int
}

type wallJobSnap struct {
	ID               string
	Title            string
	Type             string
	ArtistName       string
	CuratorName      string
	Input            string
	ArtworkURL       string
	MotionArtworkURL string
	BgColor          string
	Text1            string
	Text2            string
	Text3            string
	Text4            string
	MotionBgColor    string
	MotionText1      string
	MotionText2      string
	MotionText3      string
	MotionText4      string
}

func (s panelMiniSnap) asJob() *store.Job {
	return &store.Job{
		Job: domain.Job{
			ID:                s.ID,
			Title:             s.Title,
			Type:              s.Type,
			ArtistName:        s.ArtistName,
			CuratorName:       s.CuratorName,
			Input:             s.Input,
			ArtworkURL:        s.ArtworkURL,
			ArtworkBgColor:    s.BgColor,
			ArtworkTextColor1: s.Text1,
			ArtworkTextColor2: s.Text2,
			ArtworkTextColor3: s.Text3,
			ArtworkTextColor4: s.Text4,
			Status:            s.Status,
			TotalItems:        s.TotalItems,
		},
	}
}

func (s wallJobSnap) asJob() *store.Job {
	return &store.Job{
		Job: domain.Job{
			ID:                      s.ID,
			Title:                   s.Title,
			Type:                    s.Type,
			ArtistName:              s.ArtistName,
			CuratorName:             s.CuratorName,
			Input:                   s.Input,
			ArtworkURL:              s.ArtworkURL,
			MotionArtworkURL:        s.MotionArtworkURL,
			ArtworkBgColor:          s.BgColor,
			ArtworkTextColor1:       s.Text1,
			ArtworkTextColor2:       s.Text2,
			ArtworkTextColor3:       s.Text3,
			ArtworkTextColor4:       s.Text4,
			MotionArtworkBgColor:    s.MotionBgColor,
			MotionArtworkTextColor1: s.MotionText1,
			MotionArtworkTextColor2: s.MotionText2,
			MotionArtworkTextColor3: s.MotionText3,
			MotionArtworkTextColor4: s.MotionText4,
		},
	}
}

func (a *App) snapshotHooks() []hookSnap {
	if a.Store == nil || a.Store.Server.Hooks == nil {
		return nil
	}
	h := a.Store.Server.Hooks
	out := make([]hookSnap, len(h.Entries))
	for i, e := range h.Entries {
		var evMask uint16
		for idx, ev := range ruleshooks.AllHookEvents {
			if slices.Contains(e.Events, ev.Id) {
				evMask |= 1 << idx
			}
		}
		var typeMask uint8
		for idx, tp := range ruleshooks.HookTypes {
			if slices.Contains(e.JobTypes, tp.Id) {
				typeMask |= 1 << idx
			}
		}
		var okCnt, failCnt int
		if st := a.Store.Server.Stats; st != nil {
			for _, o := range st.Hooks {
				if o.Name == e.Name {
					okCnt, failCnt = o.Succeeded, o.Failed
					break
				}
			}
		}
		p, pFound := a.findPreset(e.Preset)
		snap := hookSnap{
			Key:          e.Name + "\x00" + e.Type + "\x00" + e.Preset,
			Name:         e.Name,
			Type:         e.Type,
			Preset:       e.Preset,
			Origin:       e.Origin,
			Enabled:      e.Enabled,
			HooksEnabled: h.Enabled,
			PresetFound:  pFound,
			PresetKind:   p.Kind,
			PresetName:   ruleshooks.HookPresetName(p),
			EventsMask:   evMask,
			JobTypesMask: typeMask,
			StatsOK:      okCnt,
			StatsFail:    failCnt,
		}
		if t, ok := a.Store.HookTests[e.Name]; ok {
			snap.TestHas = true
			snap.TestRunning = t.Running
			snap.TestSucceeded = t.Succeeded
			snap.TestErr = t.Error
			if !t.At.IsZero() {
				snap.TestAtNano = t.At.UnixNano()
			}
		}
		out[i] = snap
	}
	return out
}

func (a *App) snapshotAccounts() []accountSnap {
	if a.Store == nil {
		return nil
	}
	list := a.Store.Server.Accounts
	out := make([]accountSnap, len(list))
	for i, acc := range list {
		var subKind uint8
		var expNano int64
		if st, ok := a.Store.AccountSubs[acc.ID]; ok && st.Sub != nil {
			if st.Sub.Active != nil {
				if *st.Sub.Active {
					subKind = accountSubActive
				} else if strings.EqualFold(st.Sub.State, "expired") {
					subKind = accountSubExpired
				} else {
					subKind = accountSubInactive
				}
			}
			if st.Sub.ExpiresAt != nil {
				expNano = st.Sub.ExpiresAt.UnixNano()
			}
		}
		out[i] = accountSnap{
			ID:                 acc.ID,
			Name:               acc.Name,
			Region:             acc.Region,
			State:              acc.State,
			Default:            acc.Default,
			IsDefaultRow:       acc.Enabled && i == 0 && len(list) > 1,
			Position:           acc.Position,
			Enabled:            acc.Enabled,
			LibrarySync:        acc.LibrarySync,
			AppleLibrary:       acc.AppleLibrary,
			NeedsLogin:         acc.NeedsLogin,
			DeviceLimitReached: acc.DeviceLimitReached,
			Locked:             acc.Locked,
			SubKind:            subKind,
			SubExpiresNano:     expNano,
		}
	}
	return out
}

func (a *App) snapshotFailedAdds() []failedAddSnap {
	if a.Store == nil {
		return nil
	}
	adds := a.Store.Queue.Adds
	out := make([]failedAddSnap, len(adds))
	for i, p := range adds {
		out[i] = failedAddSnap{
			ID:         p.ID,
			Kind:       p.Kind,
			CatalogID:  p.CatalogID,
			Storefront: p.Storefront,
			LastError:  p.LastError,
		}
	}
	return out
}

func (a *App) snapshotOmniLinks() []omniLinkSnap {
	if a.Store == nil {
		return nil
	}
	s := a.Store
	links := s.Omni.Links
	out := make([]omniLinkSnap, len(links))
	hasClient := s.Client() != nil
	for i, l := range links {
		lk := l.Lookup
		snap := omniLinkSnap{
			URL:           l.URL,
			State:         l.State,
			Err:           l.Err,
			ErrCode:       l.ErrCode,
			LookupType:    lk.Type,
			LookupID:      lk.ID,
			Title:         lk.Title,
			ArtistName:    lk.ArtistName,
			CuratorName:   lk.CuratorName,
			ArtworkURL:    lk.ArtworkURL,
			BgColor:       lk.ArtworkBgColor,
			TextColor1:    lk.ArtworkTextColor1,
			TextColor2:    lk.ArtworkTextColor2,
			TextColor3:    lk.ArtworkTextColor3,
			TextColor4:    lk.ArtworkTextColor4,
			TrackCount:    lk.TrackCount,
			DurationMS:    lk.DurationMS,
			Storefront:    lk.Storefront,
			ContentRating: lk.ContentRating,
			Refused:       refused(s, l),
			HasClient:     hasClient,
			Running:       s.RunningID(l) != "",
			Held:          s.Held(l),
			Openable:      a.linkOpenAction(l) != nil,
		}
		if lk.Type == "artist" && len(l.ArtistSections) > 0 {
			snap.ArtistReleases, snap.ArtistTracks, snap.ArtistVideos = l.ArtistSelectedCounts()
			snap.ArtistNoShelves = l.ArtistInclude() == ""
			n := min(len(l.ArtistSections), maxOmniArtistShelves)
			snap.ArtistShelfCount = n
			for j := range n {
				sec := l.ArtistSections[j]
				snap.ArtistShelves[j] = omniArtistShelfSnap{
					ID:         sec.ID,
					Label:      sec.Label,
					Count:      sec.Count,
					TrackCount: sec.TrackCount,
					Selected:   l.SelectedShelves[sec.ID],
				}
			}
		}
		out[i] = snap
	}
	return out
}

func (a *App) snapshotPanelMini() []panelMiniSnap {
	if a.Store == nil {
		return nil
	}
	s := a.Store
	now := s.Now()
	out := make([]panelMiniSnap, 0, panelMiniRows)
	appendJobs := func(list []*store.Job) {
		for _, j := range list {
			if len(out) == panelMiniRows {
				return
			}
			if j == now {
				continue
			}
			out = append(out, panelMiniSnap{
				ID:          j.ID,
				Title:       j.Title,
				Type:        j.Type,
				ArtistName:  j.ArtistName,
				CuratorName: j.CuratorName,
				Input:       j.Input,
				ArtworkURL:  j.ArtworkURL,
				BgColor:     j.ArtworkBgColor,
				Text1:       j.ArtworkTextColor1,
				Text2:       j.ArtworkTextColor2,
				Text3:       j.ArtworkTextColor3,
				Text4:       j.ArtworkTextColor4,
				Status:      j.Status,
				Done:        j.Done(),
				TotalItems:  j.TotalItems,
				Percent:     j.Percent(),
			})
		}
	}
	appendJobs(s.RunningJobs())
	appendJobs(s.Queued())
	return out
}

func makeWallJobSnaps(jobs []*store.Job) []wallJobSnap {
	out := make([]wallJobSnap, len(jobs))
	for i, j := range jobs {
		out[i] = wallJobSnap{
			ID:               j.ID,
			Title:            j.Title,
			Type:             j.Type,
			ArtistName:       j.ArtistName,
			CuratorName:      j.CuratorName,
			Input:            j.Input,
			ArtworkURL:       j.ArtworkURL,
			MotionArtworkURL: j.MotionArtworkURL,
			BgColor:          j.ArtworkBgColor,
			Text1:            j.ArtworkTextColor1,
			Text2:            j.ArtworkTextColor2,
			Text3:            j.ArtworkTextColor3,
			Text4:            j.ArtworkTextColor4,
			MotionBgColor:    j.MotionArtworkBgColor,
			MotionText1:      j.MotionArtworkTextColor1,
			MotionText2:      j.MotionArtworkTextColor2,
			MotionText3:      j.MotionArtworkTextColor3,
			MotionText4:      j.MotionArtworkTextColor4,
		}
	}
	return out
}

func (a *App) hooksListStore() *ui.Store[[]hookSnap] {
	a.ensureSignals()
	if a.sig.hooksStore == nil {
		a.sig.hooksStore = ui.NewStore(a.snapshotHooks())
	}
	return a.sig.hooksStore
}

func (a *App) rulesListStore() *ui.Store[[]ruleSnap] {
	a.ensureSignals()
	if a.sig.rulesStore == nil {
		a.sig.rulesStore = ui.NewStore(a.snapshotRules())
	}
	return a.sig.rulesStore
}

func (a *App) accountsListStore() *ui.Store[[]accountSnap] {
	a.ensureSignals()
	if a.sig.accountsStore == nil {
		a.sig.accountsStore = ui.NewStore(a.snapshotAccounts())
	}
	return a.sig.accountsStore
}

func (a *App) failedAddsListStore() *ui.Store[[]failedAddSnap] {
	a.ensureSignals()
	if a.sig.failedAddsStore == nil {
		a.sig.failedAddsStore = ui.NewStore(a.snapshotFailedAdds())
	}
	return a.sig.failedAddsStore
}

func (a *App) omniLinksListStore() *ui.Store[[]omniLinkSnap] {
	a.ensureSignals()
	if a.sig.omniLinksStore == nil {
		a.sig.omniLinksStore = ui.NewStore(a.snapshotOmniLinks())
	}
	return a.sig.omniLinksStore
}

func (a *App) reconcileBoundedLists(mask store.DirtyDomain, forceAll bool) {
	if a.sig.hooksStore != nil && (forceAll || mask&(store.DirtyHooks|store.DirtyServer) != 0) {
		fresh := a.snapshotHooks()
		a.sig.hooksStore.Update(func(dst *[]hookSnap) {
			ui.Reconcile(dst, fresh, func(s hookSnap) string { return s.Key })
		})
	}
	if a.sig.rulesStore != nil && (forceAll || mask&(store.DirtyRules|store.DirtyServer) != 0) {
		fresh := a.snapshotRules()
		a.sig.rulesStore.Update(func(dst *[]ruleSnap) {
			ui.Reconcile(dst, fresh, func(s ruleSnap) string { return s.ID })
		})
	}
	if a.sig.accountsStore != nil && (forceAll || mask&store.DirtyServer != 0) {
		fresh := a.snapshotAccounts()
		a.sig.accountsStore.Update(func(dst *[]accountSnap) {
			ui.Reconcile(dst, fresh, func(s accountSnap) string { return s.ID })
		})
	}
	if a.sig.failedAddsStore != nil && (forceAll || mask&store.DirtyQueue != 0) {
		fresh := a.snapshotFailedAdds()
		a.sig.failedAddsStore.Update(func(dst *[]failedAddSnap) {
			ui.Reconcile(dst, fresh, func(s failedAddSnap) int64 { return s.ID })
		})
	}
	if a.sig.omniLinksStore != nil && (forceAll || mask&(store.DirtyOmni|store.DirtyJobStatus|store.DirtyRecords) != 0) {
		fresh := a.snapshotOmniLinks()
		a.sig.omniLinksStore.Update(func(dst *[]omniLinkSnap) {
			ui.Reconcile(dst, fresh, func(s omniLinkSnap) string { return s.URL })
		})
	}
	if a.sig.panelMiniStore != nil && a.sig.panelOpen && (forceAll || mask&(store.DirtyJobStatus|store.DirtyJobs) != 0) {
		fresh := a.snapshotPanelMini()
		a.sig.panelMiniStore.Update(func(dst *[]panelMiniSnap) {
			ui.Reconcile(dst, fresh, func(s panelMiniSnap) string { return s.ID })
		})
	}
}
