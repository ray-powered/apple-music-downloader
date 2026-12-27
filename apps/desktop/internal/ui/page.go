package ui

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/region"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
	"amdl/internal/format"
)

// OpenAlbum shows the page of the record an album or playlist hit stands
// for, which reads its songs; Back returns to the screen it was opened from.
// The page is its record's from wherever it opens: its state, track counts
// and region come from the record, and a run of it only adds the figures
// that are live while it works.
func (a *App) OpenAlbum(h client.SearchHit) { a.openAlbumFrom(h, store.PageSource{}) }

// openAlbumFrom is OpenAlbum reading the songs from from.
func (a *App) openAlbumFrom(h client.SearchHit, from store.PageSource) {
	if a.SetupBlocksNavigation() {
		return
	}
	origin := a.leaveRoute(false)
	s := a.Store
	prevScreen := a.Screen

	a.openedByJob = false
	a.albumCatalogOnly = false
	a.fromLibraryAlbum = false
	ref := domain.ResourceRef{Kind: store.PageKind(h), ID: h.ID}
	s.OpenAlbumFrom(h, from)
	job := s.AlbumJob(ref.Kind, ref.ID)
	// A run is the page only of an album whose record wants it whole: of one
	// downloaded in part (!WantedAll), the run holds just the songs added by
	// hand, queued or finished (1 of 1), so the page shows the album and its
	// record's share, with the rest to add. A whole-album record whose run
	// partially failed keeps its run so failed tracks, progress, activity, and
	// Retry/Remove remain visible.
	if j := s.Job(job); j != nil {
		hit := a.albumPageHit(&s.Search.Album)
		if r := s.HitRecord(hit); r != nil && !r.WantedAll {
			rec := s.Queue.Find(ref)
			failedRun := j.Status == domain.JobFailed || (rec != nil && rec.Failed())
			if !failedRun {
				if mark, _ := s.HitMark(hit); mark == store.MarkPartial {
					job = ""
				}
			}
		}
	}
	newKey := a.pageIdentityKey(ref, job)
	a.openPage(ref, job)
	if job != "" {
		s.OpenDetail(job)
	} else {
		s.CloseDetail()
	}
	recordOrigin := prevScreen != ScreenSetup && (prevScreen != ScreenAlbum || (origin.pageKey != "" && origin.pageKey != newKey))
	a.pushWithOrigin(ScreenAlbum, origin, recordOrigin)
}

// OpenAlbumCatalog switches from an open job detail page to the associated
// album or playlist catalog view without auto-binding an existing download run
// until a new active download starts.
func (a *App) OpenAlbumCatalog(h client.SearchHit) {
	if a.SetupBlocksNavigation() {
		return
	}
	a.leaveRoute(false)
	s := a.Store
	a.navEpoch = s.DBEpoch()
	a.openedByJob = false
	a.albumCatalogOnly = true
	a.fromLibraryAlbum = false
	ref := domain.ResourceRef{Kind: store.PageKind(h), ID: h.ID}
	s.CloseDetail()
	s.OpenAlbum(h)
	a.albumSeen = s.AlbumJob(ref.Kind, ref.ID)
	a.pageKey = a.pageIdentityKey(ref, "")
	if a.Screen != ScreenAlbum {
		a.openPage(ref, "")
		a.push(ScreenAlbum)
		return
	}
	a.Sync()
}

// OpenJob shows the page of the record run id is a run of: an album's or a
// playlist's with its songs, else the run's own page. Back returns to the
// screen it was opened from.
func (a *App) OpenJob(id string) {
	if a.SetupBlocksNavigation() {
		return
	}
	origin := a.leaveRoute(false)
	s := a.Store
	prevScreen := a.Screen

	a.openedByJob = true
	a.albumCatalogOnly = false
	a.fromLibraryAlbum = false
	j := s.Job(id)
	h, album := s.JobAlbum(j)
	if j.IsMusicVideo() {
		// Standalone music videos open into a full-bleed widescreen cinema
		// theater rather than a small hero card; fade cleanly without
		// stretching a square or boxed thumbnail across the viewport.
		a.fly.next = ""
	}
	if album {
		s.OpenAlbum(h)
	} else {
		s.CloseAlbum()
	}
	ref := domain.ResourceRef{Kind: store.PageKind(h), ID: h.ID}
	newKey := a.pageIdentityKey(ref, id)
	a.openPage(ref, id)
	s.OpenDetail(id)
	recordOrigin := prevScreen != ScreenSetup && (prevScreen != ScreenAlbum || (origin.pageKey != "" && origin.pageKey != newKey))
	a.pushWithOrigin(ScreenAlbum, origin, recordOrigin)
}

// pageIdentityKey identifies the album/playlist page source and active job so
// switching across accounts, storefronts, or library vs. catalog copies with
// the same ID resets tracklist scroll, while in-place updates (or playlist
// version refreshes of the same source) keep scroll steady.
func (a *App) pageIdentityKey(album domain.ResourceRef, job string) string {
	var sf string
	var from store.PageSource
	if a.Store != nil && album.ID != "" {
		p := &a.Store.Search.Album
		if p.ID == album.ID && p.Kind() == album.Kind {
			sf, from = p.Storefront, p.From
		}
	} else if a.Store != nil && job != "" {
		if j := a.Store.Job(job); j != nil && j.PreviewOnly && j.IsMusicVideo() {
			sf = j.Storefront
			from.Account = j.PreviewAccount
		}
	}
	return strings.Join([]string{
		string(album.Kind),
		album.ID,
		sf,
		strings.TrimSpace(from.Account),
		from.Playlist,
		from.LibraryAlbum,
		job,
	}, "\x00")
}

// openPage notes the album and the download the page opens on: another
// pair opens at the top of its songs, and a download of the album that
// starts later takes the page (followAlbumJob).
func (a *App) openPage(album domain.ResourceRef, job string) {
	f := &a.fly
	f.from, f.next, f.closeDetail = f.next, "", false
	if a.Screen != ScreenAlbum {
		// Setup and phone screens leave the window to the page at once (phone
		// uses a centered vertical layout instead of desktop hero cross-morphs).
		phone := a.isPhoneNow()
		f.under, f.instant = a.Screen, a.Screen == ScreenSetup || phone
		f.grow = !phone && a.growsFromPage(f.from) && a.PageMotion && !f.still && !f.instant
		f.growFrom, f.growRadius = ui.Rect{}, 0
		a.discReveal.reset()
		if a.PageMotion && !f.instant {
			a.beginMotionCapture("Album open", max(650*time.Millisecond, time.Duration(a.tune.In*2.2)*time.Millisecond))
		}
	}
	if key := a.pageIdentityKey(album, job); key != a.pageKey {
		a.pageKey = key
		a.clearPendingScroll("album")
		a.clearPendingScroll("album-mobile")
		a.setAlbumMobilePane(0)
		a.discReveal.reset()
		if st := a.scrolls["album"]; st != nil {
			st.ScrollTo(0, 0)
			a.scrollSeen["album"] = 0
		}
		if st := a.scrolls["album-mobile"]; st != nil {
			st.ScrollTo(0, 0)
			a.scrollSeen["album-mobile"] = 0
		}
		if a.albumList != nil {
			a.albumList.ScrollTo(0, 0)
		}
	}
	a.albumSeen = ""
	if album.ID != "" {
		a.albumSeen = a.Store.AlbumJob(album.Kind, album.ID)
	} else if j := a.Store.Job(job); j.IsMusicVideo() && j.ResourceID != "" {
		a.albumSeen = a.Store.AlbumJob(domain.ResourceMusicVideo, j.ResourceID)
	}
}

// followAlbumJob moves the page to the album's download when that changes:
// one started from the page, or the next one after the shown one was
// deleted. The download the page opened on stays beside a newer one that
// already ran.
func (a *App) followAlbumJob() {
	s := a.Store
	p := &s.Search.Album
	if p.ID == "" {
		if j := s.Detail(); j.IsMusicVideo() && j.ResourceID != "" {
			if j.PreviewOnly && !j.PreviewPromoting {
				return
			}
			if id := s.AlbumJob(domain.ResourceMusicVideo, j.ResourceID); id != a.albumSeen {
				next := s.Job(id)
				if id == "" || next != nil {
					a.albumSeen = id
					if next != nil && !next.Status.IsTerminal() {
						s.OpenDetail(id)
					}
				}
			}
		}
		return
	}
	if !a.openedByJob && p.Status == store.SearchReady {
		if j := s.Detail(); j != nil && j.Status == domain.JobCompleted {
			hit := a.albumPageHit(p)
			if r := s.HitRecord(hit); r != nil && !r.WantedAll {
				if mark, _ := s.HitMark(hit); mark == store.MarkPartial {
					s.CloseDetail()
					return
				}
			}
		}
	}
	if id := s.AlbumJob(p.Kind(), p.ID); id != a.albumSeen {
		a.albumSeen = id
		if id != "" {
			if a.albumCatalogOnly {
				if next := s.Job(id); next != nil && !next.Status.IsTerminal() {
					a.albumCatalogOnly = false
					s.OpenDetail(id)
				}
			} else {
				s.OpenDetail(id)
			}
		}
	}
}

// revealAlbum chooses, back on home, the album the page showed, so the
// keys go on from it. The results keep the place they were left at, where
// it was in view when it opened.
func (a *App) revealAlbum() {
	h := a.Store.Search.Album.Hit
	for _, x := range a.Store.Search.ShownHits() {
		if store.HitKey(x) == store.HitKey(h) {
			a.searchSel, a.searchReveal, a.searchKeyed = store.HitKey(h), false, false
			return
		}
	}
}

// backLabel names the screen Back returns to.
func (a *App) backLabel() string {
	s := a.Store
	if top, ok := a.peekNavEntry(); ok {
		switch top.kind {
		case navEntryArtist:
			if name := uikit.FirstNonEmptyStr(top.title, top.hit.Name, s.Search.Artist.Artist.Name); name != "" {
				return clip(name, 28)
			}
		case navEntryAlbum:
			if name := uikit.FirstNonEmptyStr(top.title, top.hit.Name); name != "" {
				return clip(name, 28)
			}
		}
	}
	switch a.backTo() {
	case ScreenHome:
		if s.Search.Artist.ID != "" && s.Search.Artist.Artist.Name != "" {
			return clip(s.Search.Artist.Artist.Name, 28)
		}
		if s.Search.Term != "" {
			return locales.NavResults()
		}
		return locales.NavHome()
	case ScreenSettings:
		return locales.NavSettings()
	case ScreenLibrary:
		return locales.NavLibrary()
	case ScreenRecognize:
		return locales.NavRecognize()
	}
	return locales.NavQueue()
}

// clip cuts s to n characters, an ellipsis last.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// pagePalette lights the album screen: the motion cover's palette while
// that plays, else its download's, else the album's.
func (a *App) pagePalette() Palette {
	s := a.Store
	if master, pal := a.pageMotion(); pal.OK && a.motionShown(master) {
		return pal
	}
	if j := s.Detail(); j != nil {
		if pal := jobPalette(j, false); pal.OK {
			return pal
		}
	}
	return uikit.AlbumOf(&s.Search.Album).Pal
}

// pageMotion is the album screen's motion cover and its palette: its
// download's, else the album's, which an album not downloaded yet is read
// with.
func (a *App) pageMotion() (string, Palette) {
	s := a.Store
	if j := s.Detail(); j != nil && j.MotionArtworkURL != "" {
		return j.MotionArtworkURL, jobPalette(j, true)
	}
	al := uikit.AlbumOf(&s.Search.Album)
	return al.Motion, al.MotionPal
}

// albumScreen is the one page of an album's or a playlist's record, or of a
// run that belongs to no record. The head is the cover and title over the
// palette, four figures and, while a run holds the page, its bar, and what
// can be done; the lower panel lists the songs, with the run's activity
// beside them.
func (a *App) albumScreen(_ float32) {
	a.ensureSignals()
	c := ui.Current()
	a.attachCtx(c)
	s := a.Store
	winSize := c.Size()

	// Synchronize store watches and back-navigation when detail/album disappears.
	if a.Screen == ScreenAlbum {
		a.followAlbumJob()
	}
	if p, j := &s.Search.Album, s.Detail(); p.ID != "" || j != nil {
		s.WatchRun(a.pageNeedsRun(p, j))
		s.WatchConfig()
	}
	ui.Watch(func() uint64 {
		_ = a.sig.screen.Get()
		return a.sig.revJobStatus.Get() ^ (a.sig.revAlbum.Get() << 16) ^ (a.sig.revRecords.Get() << 32)
	}, func(_, _ uint64) {
		in := a.Screen == ScreenAlbum
		if in {
			a.followAlbumJob()
		}
		p, j := &s.Search.Album, s.Detail()
		s.WatchRun(a.pageNeedsRun(p, j))
		if p.ID == "" && j == nil {
			if in {
				a.Back()
			}
			return
		}
		s.WatchConfig()
	})

	hcLive := a.newHeroColorsLive(c, func() heroColors {
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revAlbum.Get()
		_ = a.sig.revRecords.Get()
		_ = a.sig.fly.Get()
		return heroColorsFor(a.pagePalette(), a.rawTokens(c))
	})

	isVideo := func() bool {
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revAlbum.Get()
		return s.Search.Album.ID == "" && s.Detail().IsMusicVideo()
	}

	ui.DynamicOn(isVideo, func(video bool) {
		if video {
			a.videoDetailScreen()
			return
		}
		a.collectionAlbumScreen(c, winSize, &hcLive)
	})
}

func (a *App) collectionAlbumScreen(c *ui.Context, winSize ui.Reader[ui.Size], hcLive *heroColorsLive) {
	s := a.Store
	layoutFn := func() heroLayout {
		return pageHero(a.pageWidth(), a.heroCompact())
	}

	ui.DynamicOn(a.isPhone, func(phone bool) {
		if phone {
			a.albumScreenMobile(c, layoutFn, hcLive)
			return
		}
		// Build the hero before the lower panel so DOM, accessibility, and Tab
		// traversal follow visual top-to-bottom order (TitleBar -> Hero -> Tracks),
		// while ZIndex(1) keeps hero parts painting above the lower panel during
		// flights.
		type pageHeroMountKey struct {
			albumID string
			jobID   string
			compact bool
		}

		ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.ZIndex(1)).Children(func() {
			ui.DynamicOn(func() pageHeroMountKey {
				_ = a.sig.revJobStatus.Get()
				_ = a.sig.revAlbum.Get()
				_ = a.sig.screen.Get()
				_ = winSize.Get()
				p, j := &s.Search.Album, s.Detail()
				if p.ID == "" && j == nil {
					return pageHeroMountKey{}
				}
				jid := ""
				if p.ID == "" && j != nil {
					jid = j.ID
				}
				return pageHeroMountKey{albumID: p.ID, jobID: jid, compact: a.heroCompact()}
			}, func(mk pageHeroMountKey) {
				if mk.albumID == "" && mk.jobID == "" {
					return
				}
				var jobLine func() artistByline
				if mk.albumID == "" {
					jobLine = a.jobByline(s.Detail)
				}
				specFn := func() heroSpec {
					_ = a.sig.revJobStatus.Get()
					_ = a.sig.revAlbum.Get()
					_ = a.sig.revRecords.Get()
					_ = a.sig.revSearch.Get()
					p, j := &s.Search.Album, s.Detail()
					if p.ID == "" && j == nil {
						return heroSpec{live: hcLive}
					}
					pal := a.pagePalette()
					hc := heroColorsFor(pal, a.rawTokens(c))
					h := a.pageHead(ui.Untrack(layoutFn), p, j, pal, hc, hcLive)
					if jobLine != nil {
						h.byline = jobLine()
					}
					return h
				}
				coverFn := func(size float32) ui.Element {
					holdArt, holdMotion, place := a.holdArt, a.holdMotion, a.placeCover
					el := widgets.ShowCover(func() widgets.Cover {
						_ = a.sig.revJobStatus.Get()
						_ = a.sig.revAlbum.Get()
						_ = a.sig.fly.Get()
						p, j := &s.Search.Album, s.Detail()
						artwork := uikit.AlbumOf(p).Artwork
						if j != nil && j.ArtworkURL != "" {
							artwork = j.ArtworkURL
						}
						master, _ := a.pageMotion()
						video := a.motionPlayer(master)
						tone, dim, _, border, videoFade, jump := a.flyCover()
						entityKey := p.ID
						if entityKey == "" && j != nil {
							entityKey = "job:" + j.ID
						}
						return widgets.Cover{
							ArtTemplate:     artwork,
							ArtPx:           max(512, int(size*2)),
							Image:           a.Art.Preview(artwork),
							HoldArt:         holdArt,
							ArtKey:          artKey,
							UpdateArtSource: a.updateArtSource,
							EntityKey:       entityKey,
							Placeholder:     a.pagePalette().Bg,
							Size:            size,
							Radius:          radiusCover,
							Color:           tone,
							Dim:             dim,
							Jump:            jump,
							Shadow:          0,
							Border:          border,
							Video:           video,
							VideoFadeOut:    videoFade,
							HoldVideo:       holdMotion,
							Place:           place,
						}
					}).Label(locales.AlbumArtworkLabel())
					a.flyCoverSlot(el)
					return el
				}
				bandFn := func() {
					a.pageBand(layoutFn, hcLive)
				}
				a.collectionHero(layoutFn, hcLive, specFn, coverFn, bandFn)
			})
		})

		// flyPanel feathers the top transition smoothly into detailGround on
		// classic themes and stays transparent over wallpaper themes so the
		// backdrop never suffers a hard horizontal cut (w03-02).
		lower := ui.Row().Style(
			style.Position(style.Absolute),
			style.Top(func() style.Length { return style.Px(layoutFn().height()) }),
			style.Left(0), style.Right(0), style.Bottom(0),
			style.Align(style.Stretch),
		).Label(locales.AlbumTracksLabel())
		a.flyPanel(lower)
		lower.Children(func() {
			rows := ui.Row().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Align(style.Stretch))
			a.flyRows(rows)
			rows.Children(func() {
				a.pageTracks(hcLive.accent.Get)
				ui.DynamicOn(func() string {
					_ = a.sig.revJobStatus.Get()
					if j := s.Detail(); j != nil {
						return j.ID
					}
					return ""
				}, func(jobID string) {
					if jobID == "" {
						return
					}
					a.activity(jobID, func() float32 {
						if a.pageWidth() < 1000 {
							return 240
						}
						return 280
					})
				})
			})
		})
		a.flightCopies()
	})
}

// albumScreenMobile renders the dedicated single-column phone album/playlist/job
// detail view inside a unified vertical ScrollView ("album-mobile").
func (a *App) albumScreenMobile(c *ui.Context, layoutFn func() heroLayout, hcLive *heroColorsLive) {
	s := a.Store
	st := a.scrollState("album-mobile")
	sc := ui.ScrollView().Key("album-mobile").Style(
		style.Position(style.Absolute),
		style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
	).TrackScroll(st)
	a.bindScrollbar(sc)
	a.watchScroll("album-mobile", st)

	type mobileHeroMountKey struct {
		albumID string
		jobID   string
	}

	sc.Children(func() {
		ui.Column().Style(
			style.Width(style.Fill),
			style.Dynamic(func() style.Attr {
				return style.Padding(0, 0, a.pageBottomInset()+20, 0)
			}),
			style.Gap(14),
		).Children(func() {
			ui.DynamicOn(func() mobileHeroMountKey {
				_ = a.sig.revJobStatus.Get()
				_ = a.sig.revAlbum.Get()
				_ = a.sig.screen.Get()
				p, j := &s.Search.Album, s.Detail()
				if p.ID == "" && j == nil {
					return mobileHeroMountKey{}
				}
				jid := ""
				if p.ID == "" && j != nil {
					jid = j.ID
				}
				return mobileHeroMountKey{albumID: p.ID, jobID: jid}
			}, func(mk mobileHeroMountKey) {
				if mk.albumID == "" && mk.jobID == "" {
					return
				}
				var jobLine func() artistByline
				if mk.albumID == "" {
					jobLine = a.jobByline(s.Detail)
				}
				specFn := func() heroSpec {
					_ = a.sig.revJobStatus.Get()
					_ = a.sig.revAlbum.Get()
					_ = a.sig.revRecords.Get()
					_ = a.sig.revSearch.Get()
					p, j := &s.Search.Album, s.Detail()
					if p.ID == "" && j == nil {
						return heroSpec{live: hcLive}
					}
					pal := a.pagePalette()
					hc := heroColorsFor(pal, a.rawTokens(c))
					h := a.pageHead(ui.Untrack(layoutFn), p, j, pal, hc, hcLive)
					if jobLine != nil {
						h.byline = jobLine()
					}
					return h
				}
				coverFn := func(size float32) ui.Element {
					holdArt, holdMotion := a.holdArt, a.holdMotion
					return widgets.ShowCover(func() widgets.Cover {
						_ = a.sig.revJobStatus.Get()
						_ = a.sig.revAlbum.Get()
						p, j := &s.Search.Album, s.Detail()
						artwork := uikit.AlbumOf(p).Artwork
						if j != nil && j.ArtworkURL != "" {
							artwork = j.ArtworkURL
						}
						master, _ := a.pageMotion()
						video := a.motionPlayer(master)
						entityKey := p.ID
						if entityKey == "" && j != nil {
							entityKey = "job:" + j.ID
						}
						return widgets.Cover{
							ArtTemplate:     artwork,
							ArtPx:           512,
							Image:           a.Art.Preview(artwork),
							HoldArt:         holdArt,
							ArtKey:          artKey,
							UpdateArtSource: a.updateArtSource,
							EntityKey:       entityKey,
							Placeholder:     a.pagePalette().Bg,
							Size:            size,
							Radius:          radiusCover,
							Color:           1,
							Shadow:          0,
							Video:           video,
							HoldVideo:       holdMotion,
						}
					}).Label(locales.AlbumArtworkLabel())
				}
				metaLineFn := func() {
					a.pageMetaLineMobile(layoutFn, hcLive)
				}
				actionsFn := func() {
					a.pageHeroActionsMobile(hcLive)
				}
				progressFn := func() {
					a.pageProgressMobile(hcLive)
				}
				a.collectionHeroMobile(hcLive, specFn, coverFn, metaLineFn, actionsFn, progressFn)
			})

			hasJob := func() bool {
				_ = a.sig.revJobStatus.Get()
				return s.Detail() != nil
			}
			ui.Column().Style(
				style.Width(style.Fill),
				style.Padding(12, 16, 0, 16),
				style.Gap(10),
				style.BorderColor(adaptiveInk.Line),
				style.BorderWidth(1, 0, 0, 0),
			).Children(func() {
				ui.Show(hasJob, func() {
					ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center)).Children(func() {
						uikit.Segmented("album-mobile-pane", a.sig.albumMobilePane, []string{
							locales.AlbumTracksLabel(),
							locales.DetailActivity(),
						}, nil)
					})
				})
				ui.DynamicOn(func() string {
					_ = a.sig.revJobStatus.Get()
					j := s.Detail()
					if j != nil && a.albumMobilePane() == 1 {
						return "activity:" + j.ID
					}
					return "tracks"
				}, func(mode string) {
					if id, ok := strings.CutPrefix(mode, "activity:"); ok {
						a.activityMobile(id)
						return
					}
					a.pageTracksMobile(hcLive.accent.Get)
				})
			})
		})
	})
}

// pageMetaLineMobile renders a single calm, centered native-mobile metadata
// line under the artist (e.g. "ポップ · 2024 · 31 首曲目 · 123 分钟" or live
// transfer summary), replacing desktop's 4-column telemetry grid while keeping
// the release-date year/full-date toggle interactive.
func (a *App) pageMetaLineMobile(layoutFn func() heroLayout, hcLive *heroColorsLive) {
	s := a.Store
	type metaSeg struct {
		text    string
		toggle  bool
		tooltip string
	}
	type metaLineSnap struct {
		segs [4]metaSeg
		n    int
	}
	widthCache := &figWidthCache{}
	snapMemo := ui.NewMemo(func() metaLineSnap {
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revAlbum.Get()
		_ = a.sig.revRecords.Get()
		_ = a.sig.revServer.Get()
		_ = a.sig.etaTick.Get()
		_ = a.sig.appRuntime.Get()
		p, j := &s.Search.Album, s.Detail()
		if j != nil {
			_ = a.jobRev(j.ID)
		}
		if p.ID == "" && j == nil {
			return metaLineSnap{}
		}
		figs := a.pageFiguresWith(layoutFn(), p, j, uikit.AlbumOf(p), widthCache)
		var out metaLineSnap
		add := func(seg metaSeg) {
			if seg.text == "" || seg.text == "—" || out.n >= len(out.segs) {
				return
			}
			out.segs[out.n] = seg
			out.n++
		}
		isCatalog := j == nil && p.ID != "" && func() bool {
			mark, _ := s.HitMark(a.albumPageHit(p))
			return mark != store.MarkDone
		}()
		isPlaylist := p.ID != "" && p.Kind() == domain.ResourcePlaylist
		if isCatalog && !isPlaylist && len(figs) == 4 {
			// Order like Apple Music iOS: Genre · Released · Tracks · Length.
			if v := strings.TrimSpace(figs[1].value); v != "" && v != "—" {
				add(metaSeg{text: v})
			}
			if v := strings.TrimSpace(figs[0].value + figs[0].suffix); v != "" && v != "—" {
				add(metaSeg{text: v, toggle: figs[0].toggle, tooltip: figs[0].tooltip})
			}
			if v := strings.TrimSpace(figs[3].value); v != "" && v != "—" {
				if n, err := strconv.Atoi(v); err == nil && n > 0 {
					add(metaSeg{text: locales.CountTracks(n)})
				} else {
					add(metaSeg{text: v + " " + locales.AlbumFigureTracks()})
				}
			}
			if v := strings.TrimSpace(figs[2].value); v != "" && v != "—" {
				add(metaSeg{text: v + figs[2].unit})
			}
			return out
		}
		for idx, f := range figs {
			val := strings.TrimSpace(f.value + f.suffix + f.unit)
			if val == "" || val == "—" {
				continue
			}
			if idx == 3 {
				if n, err := strconv.Atoi(strings.TrimSpace(f.value)); err == nil && n > 0 {
					val = locales.CountTracks(n)
				}
			}
			add(metaSeg{text: val, toggle: f.toggle, tooltip: f.tooltip})
		}
		return out
	})

	ui.Show(func() bool { return snapMemo.Get().n > 0 }, func() {
		ui.Row().Key("meta-line-mobile").Style(
			style.Width(style.Fill),
			style.Wrap(true),
			style.Gap(5),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Padding(2, 4, 0, 4),
		).Children(func() {
			metaCol := func() style.Color { return hcLive.meta.Get().Alpha(0.88) }
			ui.DynamicOn(snapMemo.Get, func(ms metaLineSnap) {
				for i := range ms.n {
					seg := ms.segs[i]
					if i > 0 {
						ui.Text("·").Style(metaTextStyle(12.5), style.TextColor(func() style.Color {
							return hcLive.meta.Get().Alpha(0.55)
						}))
					}
					if seg.toggle {
						btn := ui.ButtonBase().Key("meta-date-toggle").Label(seg.text).Tooltip(seg.tooltip).Style(
							style.Padding(1, 3), style.Radius(radiusInner), style.Cursor(style.CursorPointer),
							style.Pressed(style.Opacity(0.65)),
						)
						btn.OnClick(a.ToggleReleaseDateFormat)
						btn.Children(func() {
							ui.Text(seg.text).Style(metaTextStyle(12.5), style.FontWeight(550), style.TextColor(metaCol))
						})
					} else {
						ui.Text(seg.text).Style(metaTextStyle(12.5), style.FontWeight(500), style.TextColor(metaCol))
					}
				}
			})
		})
	})
}

// pageProgressMobile renders the full-width download progress bar under the
// mobile Album Hero CTAs only when a download job is attached.
func (a *App) pageProgressMobile(hcLive *heroColorsLive) {
	s := a.Store
	ui.Show(func() bool {
		_ = a.sig.revJobStatus.Get()
		return s.Detail() != nil
	}, func() {
		ui.Column().Key("bar-mobile").Style(style.Width(style.Fill), style.Padding(4, 0, 0, 0)).Children(func() {
			ui.DynamicOn(func() string {
				_ = a.sig.revJobStatus.Get()
				if j := s.Detail(); j != nil {
					return j.ID
				}
				return ""
			}, func(jobID string) {
				if jobID == "" {
					return
				}
				albumProgressFn(
					func() *store.Job {
						_ = a.jobRev(jobID)
						_ = a.sig.revJobStatus.Get()
						_ = a.sig.etaTick.Get()
						return s.Detail()
					},
					"album-mobile",
					8,
					hcLive.title.Get,
					func() style.Color { return hcLive.title.Get().Alpha(0.16) },
					hcLive.accent.Get,
					hcLive.meta.Get,
					12,
					true,
				)
			})
		})
	})
}

// placeCover places the album page's cover as this frame of a flight has
// it (flyPage), before its picture is built (widgets.Cover's Place).
func (a *App) placeCover(el ui.Element) widgets.Placement {
	return a.flyPage(el, partCover, "", radiusCover)
}

// pageBand renders the four stat figures and optional progress bar under the
// hero title, retaining each stat slot so unchanged figures stay steady across
// SearchReady while changed figures fade in cleanly.
func (a *App) pageBand(layoutFn func() heroLayout, hcLive *heroColorsLive) {
	s := a.Store
	l0 := ui.Untrack(layoutFn)
	type bandFigs struct {
		figs [4]figure
		n    int
		live bool
	}
	widthCache := &figWidthCache{}
	figsMemo := ui.NewMemo(func() bandFigs {
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revAlbum.Get()
		_ = a.sig.revRecords.Get()
		_ = a.sig.revServer.Get()
		_ = a.sig.etaTick.Get()
		_ = a.sig.appRuntime.Get()
		p, j := &s.Search.Album, s.Detail()
		if j != nil {
			_ = a.jobRev(j.ID)
		}
		if p.ID == "" && j == nil {
			return bandFigs{}
		}
		list := a.pageFiguresWith(layoutFn(), p, j, uikit.AlbumOf(p), widthCache)
		var out bandFigs
		out.n = min(len(list), 4)
		for idx := range out.n {
			out.figs[idx] = list[idx]
		}
		out.live = j != nil && !j.Status.IsTerminal()
		return out
	})
	statSize, statLineH := l0.statMetrics()
	// Reserve the unit's baseline offset even for loading dashes. Otherwise
	// the bottom-aligned band jumps up when the duration gains its unit.
	statRowH := l0.statRowHeight(a.uiCtx())
	type statValKey struct {
		key  string
		unit string
	}
	ui.Row().Style(style.Gap(heroGap), style.MaxWidth(heroBand), style.Align(style.Start)).Children(func() {
		for idx := range 4 {
			i := idx
			nameMemo := ui.NewMemo(func() string {
				bf := figsMemo.Get()
				if i >= bf.n {
					return ""
				}
				return bf.figs[i].name
			})
			valKeyMemo := ui.NewMemo(func() statValKey {
				bf := figsMemo.Get()
				if i >= bf.n {
					return statValKey{}
				}
				f := bf.figs[i]
				if bf.live {
					return statValKey{key: "live", unit: f.unit}
				}
				return statValKey{key: f.value, unit: f.unit}
			})
			suffixMemo := ui.NewMemo(func() string {
				bf := figsMemo.Get()
				if i >= bf.n || bf.live {
					return ""
				}
				return bf.figs[i].suffix
			})
			fullTextMemo := ui.NewMemo(func() string {
				bf := figsMemo.Get()
				if i >= bf.n {
					return ""
				}
				f := bf.figs[i]
				return f.value + f.suffix + f.unit
			})
			liveValMemo := ui.NewMemo(func() string {
				bf := figsMemo.Get()
				if i >= bf.n {
					return ""
				}
				return bf.figs[i].value
			})
			toggleMemo := ui.NewMemo(func() bool {
				bf := figsMemo.Get()
				if i >= bf.n {
					return false
				}
				return bf.figs[i].toggle
			})
			tooltipMemo := ui.NewMemo(func() string {
				bf := figsMemo.Get()
				if i >= bf.n {
					return ""
				}
				return bf.figs[i].tooltip
			})
			hot := ui.NewSignal(false)
			var hotFade *ui.Animated
			if a.PageMotion {
				hotFade = ui.AnimateTo(func() float32 {
					if hot.Get() {
						return 1
					}
					return 0
				}, ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut})
			}
			fg := func() style.Color {
				col := hcLive.title.Get()
				if !toggleMemo.Get() {
					return col
				}
				var t float32
				if hotFade != nil {
					t = hotFade.Get()
				} else if hot.Get() {
					t = 1
				}
				if t > 0 {
					return col.Alpha(1 - 0.24*t)
				}
				return col
			}
			ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.DynamicOn(nameMemo.Get, func(name string) {
					if name == "" {
						return
					}
					lbl := uikit.Label(name).Key("lbl:" + name).Style(style.TextColor(func() style.Color {
						return hcLive.meta.Get().Alpha(0.8)
					}))
					a.restFadeTransition(lbl)
				})
				// Keep the value subtree mounted in place when toggle flips
				// (e.g. Library album SearchReady resolving "—" -> "2025") so
				// all four figures share one restFadeTransition timeline
				// instead of remounting Released and snapping on frame 1.
				ui.Box().Key("val-slot").Style(
					style.MaxWidth(style.Fill),
					style.Dynamic(func() style.Attr {
						if toggleMemo.Get() {
							// Keep the date button fitted to the text itself.
							return style.AlignSelf(style.Start)
						}
						return style.Of(style.Width(style.Fill), style.MinHeight(statRowH))
					}),
				).Children(func() {
					box := ui.Box().Key("val").Style(
						style.MaxWidth(style.Fill),
						style.Dynamic(func() style.Attr {
							if toggleMemo.Get() {
								return style.Attr{}
							}
							return style.Width(style.Fill)
						}),
					).AccessHidden(toggleMemo.Get)
					box.Tooltip(func() string {
						if toggleMemo.Get() {
							return ""
						}
						return tooltipMemo.Get()
					})
					box.Children(func() {
						ui.DynamicOn(valKeyMemo.Get, func(vk statValKey) {
							if vk.key == "" {
								return
							}
							row := ui.Row().Key(vk.key+"\x00"+vk.unit).Style(style.Align(style.Baseline), style.MinHeight(statLineH))
							a.restFadeTransition(row)
							row.Children(func() {
								if vk.key == "live" {
									ui.Text(liveValMemo.Get).Style(metaTextStyle(statSize), style.FixedLineHeight(statLineH), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1))
								} else {
									uikit.MetaText(vk.key, statSize).Style(style.FixedLineHeight(statLineH), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1))
									ui.DynamicOn(suffixMemo.Get, func(suffix string) {
										if suffix == "" {
											return
										}
										el := uikit.MetaText(suffix, statSize).Key("sfx:"+suffix).Style(
											style.FixedLineHeight(statLineH),
											style.FontWeight(600),
											style.TextColor(fg),
											style.SingleLine(true),
											style.NoShrink(true),
										)
										a.statSuffixTransition(el)
									})
								}
								if vk.unit != "" {
									uikit.MetaText(vk.unit, statUnitSize).Style(style.FixedLineHeight(statLineH), style.TextColor(func() style.Color {
										return hcLive.meta.Get().Alpha(0.8)
									}))
								}
							})
						})
					})
					ui.Show(toggleMemo.Get, func() {
						ui.OnCleanup(func() { hot.Set(false) })
						btn := ui.ButtonBase().Key("val-toggle").Style(
							style.Position(style.Absolute),
							style.Top(0), style.Right(0), style.Bottom(0), style.Left(0),
							style.Radius(radiusInner),
							style.Cursor(style.CursorPointer),
						).Label(fullTextMemo.Get).Tooltip(tooltipMemo.Get)
						btn.OnHover(func(in bool) { hot.Set(in) })
						btn.OnClick(a.ToggleReleaseDateFormat)
					})
				})
			})
		}
	})
	ui.Show(func() bool {
		_ = a.sig.revJobStatus.Get()
		return s.Detail() != nil
	}, func() {
		barAttrs := []style.Attr{style.Width(style.Fill), style.MaxWidth(heroBand)}
		if a.PageMotion {
			barAttrs = append(barAttrs, style.Dynamic(func() style.Attr {
				_ = a.sig.fly.Get()
				if a.fly.moving {
					return ui.Animate(nil)
				}
				return a.barMotion()
			}))
		}
		bar := ui.Column().Key("bar").Style(barAttrs...)
		bar.Children(func() {
			// Key by job ID so widgets.ShowAlbumBar retains its Animated
			// springs across SSE progress updates and eases smoothly.
			ui.DynamicOn(func() string {
				_ = a.sig.revJobStatus.Get()
				if j := s.Detail(); j != nil {
					return j.ID
				}
				return ""
			}, func(jobID string) {
				if jobID == "" {
					return
				}
				albumProgressFn(

					func() *store.Job {
						_ = a.jobRev(jobID)
						_ = a.sig.revJobStatus.Get()
						_ = a.sig.etaTick.Get()
						return s.Detail()
					},
					"album",
					8,
					hcLive.title.Get,
					func() style.Color { return hcLive.title.Get().Alpha(0.16) },
					hcLive.accent.Get,
					hcLive.meta.Get,
					12,
					true,
				)
			})
		})
	})
}

// pageHead is the album screen's head: the record's names once read, else
// what its run holds; the run's cover, which stays while the album is read
// under another address of the same picture. Its kicker is the type alone;
// the four figures are pageFigures.
func (a *App) pageHead(l heroLayout, p *store.AlbumPage, j *store.Job, pal Palette, hc heroColors, hcLive *heroColorsLive) heroSpec {
	album := p.ID != ""
	f := uikit.AlbumOf(p)
	h := heroSpec{colors: hc, live: hcLive}
	var kind string
	switch {
	case album && p.Kind() == domain.ResourcePlaylist:
		kind, h.title, h.byline.Text = "Playlist", f.Title, f.Artist
	case album:
		kind, h.title = store.AlbumKind(f.Title)
		h.byline.Text = f.Artist
		if p.Status == store.SearchReady {
			al := p.Album
			h.byline.Storefront = cmp.Or(al.Storefront, p.Storefront, store.LinkStorefront(al.ArtistURL))
			h.byline = h.byline.WithCredits(al.ArtistCredits)
		}
	default:
		kind, h.title, h.byline.Text = j.Kind(), j.Name(), j.By()
	}
	h.kicker = locales.MediaKind(kind)
	if !album && j.IsMusicVideo() {
		_ = a.jobRev(j.ID)
		_, year := releaseDateForms(j.ReleaseDate)
		h.kicker = videoFacts(locales.LinkMusicVideo(), year, a.videoDuration(a.videoRecord(j), j))
		return h
	}
	// What the download made of it, once known, stands for what the album
	// offers.
	var it *domain.JobItem
	if j != nil {
		it = firstWithSpec(j)
	}
	if it != nil {
		h.quality, h.hi = uikit.QualitySpec(it.Codec, it.BitDepth, it.SampleRate, it.Bitrate)
	} else if hints := uikit.QualityHints(f.Traits); len(hints) > 0 {
		h.quality, h.hi, h.hints = uikit.LocalizeQualityHint(hints[0]), hints[0] == "Hi-Res Lossless", hints[1:]
	}
	h.alacBadge, h.alacWarn = albumALACStatusBadge(p, j)
	h.fallbackBadge, h.fallbackWarn = albumFallbackBadge(p, j)
	h.explicit = f.Explicit
	return h
}

// heroBand is the widest the head's figures and bar run, in a wide window,
// and heroGap the room between figures.
const (
	heroBand = 900
	heroGap  = 12
)

// figure is one figure of the head's band: its name, value, optional animated
// suffix (such as .MM.DD beside YYYY), unit, and optional inline toggle
// metadata (used by Released to switch YYYY.MM.DD <-> YYYY).
type figure struct {
	name, value, suffix, unit string
	toggle                    bool
	tooltip                   string
}

// pageFigures are the four figures under the head's title, in four equal
// columns whatever the state: the fourth is always the tracks. The record
// decides the state: with no run live, an album or playlist shows what it
// is (when it came out, its genre, its length) until its record is whole,
// and then what it made (its size, how long it took, its region). A run
// adds only what is live while it works: the bytes moved, its speed and
// the time it has left.
type figWidthKey struct {
	kind   uint8 // 0 release, 1 region
	text   string
	suffix string
	size   float32
	colW   float32
	cjk    bool
}

type figWidthCache struct {
	entries map[figWidthKey]bool
}

func (c *figWidthCache) fitsRelease(full, year, suffix string, size, colW float32) bool {
	if colW <= 0 {
		return false
	}
	k := figWidthKey{kind: 0, text: full, suffix: suffix, size: size, colW: colW, cjk: isCJK()}
	if c != nil {
		if ok, found := c.entries[k]; found {
			return ok
		}
	}
	st := style.Of(uikit.MetaStyle(size), style.FontWeight(600), style.SingleLine(true))
	fullW := max(
		ui.ShapeText(full, st, 0).Width,
		ui.ShapeText(year, st, 0).Width+ui.ShapeText(suffix, st, 0).Width,
	)
	fits := fullW <= colW
	if c != nil {
		if c.entries == nil {
			c.entries = map[figWidthKey]bool{}
		} else if len(c.entries) >= 32 {
			clear(c.entries)
		}
		c.entries[k] = fits
	}
	return fits
}

func (c *figWidthCache) fitsRegion(name string, size, colW float32) bool {
	if colW <= 0 {
		return false
	}
	k := figWidthKey{kind: 1, text: name, size: size, colW: colW, cjk: isCJK()}
	if c != nil {
		if ok, found := c.entries[k]; found {
			return ok
		}
	}
	st := style.Of(style.FontSize(size), style.FontWeight(600))
	if !k.cjk {
		st = style.Of(style.Font(MonoFont), style.FontSize(size), style.FontWeight(600))
	}
	fits := ui.ShapeText(name, st, 0).Width <= colW
	if c != nil {
		if c.entries == nil {
			c.entries = map[figWidthKey]bool{}
		} else if len(c.entries) >= 32 {
			clear(c.entries)
		}
		c.entries[k] = fits
	}
	return fits
}

func (a *App) pageFiguresWith(l heroLayout, p *store.AlbumPage, j *store.Job, f albumFacts, wc *figWidthCache) []figure {
	c := a.uiCtx()
	s := a.Store
	size := func(n int64) figure {
		if n <= 0 {
			return figure{name: locales.AlbumFigureSize(), value: "—"}
		}
		num, unit, _ := strings.Cut(format.Bytes(n), " ")
		return figure{name: locales.AlbumFigureSize(), value: num, unit: " " + unit}
	}
	took := func(d time.Duration) figure {
		if d <= 0 {
			return figure{name: locales.AlbumFigureTotalTime(), value: "—"}
		}
		return figure{name: locales.AlbumFigureTotalTime(), value: format.Duration(d)}
	}
	where := a.regionFigureWith(l, a.pageRegion(p, j), wc)
	count := func(done, total int) figure {
		if total <= 0 {
			if done > 0 {
				return figure{name: locales.AlbumFigureTracks(), value: fmt.Sprintf("%d / —", done)}
			}
			return figure{name: locales.AlbumFigureTracks(), value: "—"}
		}
		if done >= total {
			return figure{name: locales.AlbumFigureTracks(), value: strconv.Itoa(total)}
		}
		return figure{name: locales.AlbumFigureTracks(), value: fmt.Sprintf("%d / %d", done, max(total, done))}
	}
	switch {
	case j != nil && !j.Status.IsTerminal():
		b := j.Transferred()
		out := []figure{size(b), {name: locales.AlbumFigureSpeed(), value: "—"}, {name: locales.AlbumFigureLeft(), value: "—"}}
		if sp := j.ShownSpeed(c.Now()); sp > 0 {
			v, u := format.Scale(sp)
			out[1] = figure{name: locales.AlbumFigureSpeed(), value: format.Number(v, 1), unit: " " + u + "/s"}
		}
		if r := locales.FormatRemaining(j.RemainingAt(c.Now())); r != "" {
			out[2] = figure{name: locales.AlbumFigureLeft(), value: r}
		}
		if p.ID == "" && j.IsMusicVideo() {
			return out
		}
		done, total := jobTracks(j)
		return append(out, count(done, total))
	case j != nil:
		var d time.Duration
		if j.StartedAt != nil && j.FinishedAt != nil {
			d = j.FinishedAt.Sub(*j.StartedAt)
		}
		if p.ID == "" && j.IsMusicVideo() {
			file := videoFile(a.videoRecord(j), j)
			out := []figure{}
			if file.QualityLabel != "" {
				out = append(out, figure{name: locales.VideoQuality(), value: file.QualityLabel})
			}
			return append(out, size(file.FileSize), took(d))
		}
		done, total := jobTracks(j)
		if j.Status == domain.JobCompleted && p.ID != "" {
			hit := a.albumPageHit(p)
			if r := s.HitRecord(hit); r != nil {
				if full := store.MarkTotal(r, hit.TrackCount); full > total {
					done, total = r.TracksDone, full
				}
			}
		}
		return []figure{size(j.Bytes()), took(d), where, count(done, total)}
	case p.ID == "":
		return []figure{size(0), took(0), where, count(0, 0)}
	}
	hit := a.albumPageHit(p)
	mark, _ := s.HitMark(hit)
	displayTracks := max(f.Tracks, p.Hit.TrackCount)
	if a.fromLibraryAlbum && p.Status != store.SearchReady {
		displayTracks = 0
	}
	total := displayTracks
	r := s.HitRecord(hit)
	unknownAlbumTotal := r != nil && r.Kind == domain.ResourceAlbum && !r.WantedAll && displayTracks == 0
	if mark == store.MarkDone && r != nil {
		doneTotal := store.MarkTotal(r, hit.TrackCount)
		if unknownAlbumTotal {
			doneTotal = 0
		}
		return []figure{size(p.Run.Size), took(p.Run.Took), where, count(r.TracksDone, doneTotal)}
	}
	tracksVal := "—"
	if total > 0 {
		tracksVal = strconv.Itoa(total)
	}
	n := figure{name: locales.AlbumFigureTracks(), value: tracksVal}
	if mark == store.MarkPartial && r != nil {
		partialTotal := store.MarkTotal(r, hit.TrackCount)
		if unknownAlbumTotal {
			partialTotal = 0
		}
		n = count(r.TracksDone, partialTotal)
	}
	// Only a catalog band's duration and playlist count need the tracks.
	// Cover and palette reads run throughout a flight.
	var duration time.Duration
	playlist := p.Kind() == domain.ResourcePlaylist
	artists := map[string]bool{}
	if p.Status == store.SearchReady {
		for i := range p.Album.Tracks {
			t := &p.Album.Tracks[i]
			duration += time.Duration(t.DurationMS) * time.Millisecond
			if playlist {
				artists[t.ArtistName] = true
			}
		}
	}
	length := figure{name: locales.AlbumFigureLength(), value: "—"}
	if m := int(duration.Round(time.Minute) / time.Minute); m > 0 {
		length = figure{name: locales.AlbumFigureLength(), value: strconv.Itoa(m), unit: locales.AlbumFigureMinUnit()}
	} else if duration > 0 {
		length = figure{name: locales.AlbumFigureLength(), value: format.Duration(duration)}
	}
	if playlist {
		count := "—"
		if len(artists) > 0 {
			count = strconv.Itoa(len(artists))
		}
		return []figure{{name: locales.AlbumFigureArtists(), value: count}, length, where, n}
	}
	return []figure{a.releaseFigureWith(l, f.ReleaseDate, wc), {name: locales.AlbumFigureGenre(), value: uikit.FirstNonEmptyStr(f.Genre, "—")}, length, n}
}

// jobTracks is how many of a run's tracks are on disk and how many it
// holds, from its album bar, or its counters before all tracks arrive.
func jobTracks(j *store.Job) (done, total int) {
	al := j.Album()
	if al.Total == 0 || len(j.Items) < j.TotalItems {
		return j.Done(), j.TotalItems
	}
	return al.OnDisk, al.Total
}

// trackALACDamage returns the effective ALAC damage warning and sample rate for
// a track on an album page, preferring a completed item's own damage report and
// otherwise keeping persisted record file damage (from SQLite files across all
// slots, refreshed by WatchRun whenever the selected run finishes). This ensures
// "Lyrics again", clean "Add quality" extra-slot runs, and "Download the rest"
// follow-up runs never hide an existing damaged copy still on disk.
func trackALACDamage(p *store.AlbumPage, songID string, it *domain.JobItem) (*domain.ALACDamage, int) {
	var rf *client.RecordFileDamage
	if p != nil && songID != "" {
		if v, ok := p.Run.ALACDamage[songID]; ok && v.Damage.HasRecord() {
			rf = &v
		}
	}
	if p != nil && p.Run.OK && rf != nil && rf.Damage.IsRemoteRepaired() {
		return rf.Damage, rf.SampleRate
	}
	if it != nil && it.Status == domain.ItemCompleted && it.ALACDamage.HasDamage() {
		return it.ALACDamage, it.SampleRate
	}
	if rf != nil && rf.Damage.HasDamage() {
		return rf.Damage, rf.SampleRate
	}
	if it != nil && it.Status == domain.ItemCompleted && it.ALACDamage.IsRemoteRepaired() {
		return it.ALACDamage, it.SampleRate
	}
	if rf != nil {
		return rf.Damage, rf.SampleRate
	}
	return nil, 0
}

// albumALACStatusBadge returns the header ALAC status pill text and whether it
// represents an unrepaired warning (warn=true) vs a verified remote lossless
// repair marker (warn=false). Confirmed escape-frame damage takes precedence
// over patched-only repairs, which take precedence over repaired markers.
func albumALACStatusBadge(p *store.AlbumPage, j *store.Job) (badge string, warn bool) {
	var confirmedEscape, patchedOnly, remoteRepaired bool
	record := func(dmg *domain.ALACDamage) {
		if dmg.HasEscapeDamage() {
			confirmedEscape = true
		} else if dmg.HasDamage() {
			patchedOnly = true
		} else if dmg.IsRemoteRepaired() {
			remoteRepaired = true
		}
	}
	if j != nil {
		for i := range j.Items {
			it := &j.Items[i]
			if it.Status == domain.ItemCompleted {
				if p != nil && p.Run.OK && it.AdamID != "" {
					if rf, ok := p.Run.ALACDamage[it.AdamID]; ok && rf.Damage.IsRemoteRepaired() {
						record(rf.Damage)
						continue
					}
				}
				record(it.ALACDamage)
			}
		}
	}
	if p != nil && !confirmedEscape {
		for _, rf := range p.Run.ALACDamage {
			record(rf.Damage)
			if confirmedEscape {
				break
			}
		}
	}
	if confirmedEscape {
		return locales.AlbumBadgeALACDamaged(), true
	}
	if patchedOnly {
		return locales.AlbumBadgeALACPatched(), true
	}
	if remoteRepaired {
		return locales.AlbumBadgeALACRepaired(), false
	}
	return "", false
}

// albumHasEscapeALACDamage reports whether an album/playlist has at least one
// confirmed, unrepaired ALAC escape-frame damaged track eligible for remote
// exact repair.
func albumHasEscapeALACDamage(p *store.AlbumPage, j *store.Job) bool {
	if j != nil {
		for i := range j.Items {
			it := &j.Items[i]
			if it.Status == domain.ItemCompleted && it.ALACDamage.HasEscapeDamage() {
				if p != nil && p.Run.OK && it.AdamID != "" {
					if rf, ok := p.Run.ALACDamage[it.AdamID]; ok && rf.Damage.IsRemoteRepaired() {
						continue
					}
				}
				return true
			}
		}
	}
	if p != nil {
		for _, rf := range p.Run.ALACDamage {
			if rf.Damage.HasEscapeDamage() {
				return true
			}
		}
	}
	return false
}

// trackCodecFallback returns the effective persisted codec fallback for a
// track on an album page, preferring a completed item's own fallback metadata
// and otherwise keeping persisted record file metadata across all slots on disk.
func trackCodecFallback(p *store.AlbumPage, songID string, it *domain.JobItem) *domain.CodecFallback {
	if it != nil && it.Status == domain.ItemCompleted && it.CodecFallback.HasFallback() {
		return it.CodecFallback
	}
	if p != nil && songID != "" {
		if fb, ok := p.Run.CodecFallback[songID]; ok && fb.HasFallback() {
			return fb
		}
	}
	return nil
}

// albumFallbackBadge returns the header fallback/downgrade badge text and
// whether it warrants amber warning styling (lossy downgrade vs calm lateral
// fallback), merging completed items from the selected run with persisted file
// metadata across all slots on disk.
func albumFallbackBadge(p *store.AlbumPage, j *store.Job) (badge string, warn bool) {
	var downCodecs, latCodecs []string
	add := func(fb *domain.CodecFallback) {
		if !fb.HasFallback() {
			return
		}
		if fb.IsLossyDowngrade() {
			downCodecs = append(downCodecs, fb.ActualCodec)
		} else {
			latCodecs = append(latCodecs, fb.ActualCodec)
		}
	}
	if j != nil {
		for i := range j.Items {
			it := &j.Items[i]
			if it.Status == domain.ItemCompleted {
				add(it.CodecFallback)
			}
		}
	}
	if p != nil {
		for _, fb := range p.Run.CodecFallback {
			add(fb)
		}
	}
	return formatFallbackBadge(downCodecs, latCodecs)
}

func formatFallbackBadge(downCodecs, latCodecs []string) (badge string, warn bool) {
	uniform := func(list []string) string {
		if len(list) == 0 {
			return ""
		}
		first := list[0]
		for _, c := range list[1:] {
			if c != first {
				return ""
			}
		}
		return first
	}
	if len(downCodecs) > 0 {
		if c := uniform(downCodecs); c != "" {
			return locales.AlbumBadgeDowngradedCodec(locales.CodecName(c)), true
		}
		return locales.AlbumBadgeDowngraded(), true
	}
	if len(latCodecs) > 0 {
		if c := uniform(latCodecs); c != "" {
			return locales.AlbumBadgeFallbackCodec(locales.CodecName(c)), false
		}
		return locales.AlbumBadgeFallback(), false
	}
	return "", false
}

// pageNeedsRun reports a page whose record has saved tracks, so WatchRun loads
// its persisted file sizes, storefront, and any persisted ALAC damage warnings
// (including earlier tracks outside a follow-up "Download the rest" run).
func (a *App) pageNeedsRun(p *store.AlbumPage, _ *store.Job) bool {
	if p.ID == "" || p.Status != store.SearchReady {
		return false
	}
	mark, _ := a.Store.HitMark(a.albumPageHit(p))
	return mark == store.MarkDone || mark == store.MarkPartial
}

// pageRegion is the region the page's record was read in, by name: a run's
// storefront, else the record's (read with its size), else the one the page
// was read from, else the default account's; "—" when none is known.
func (a *App) pageRegion(p *store.AlbumPage, j *store.Job) string {
	sf := ""
	if j != nil {
		sf = j.Storefront
	}
	if sf == "" {
		sf = p.Run.Storefront
	}
	if sf == "" {
		sf = p.Storefront
	}
	if rs := a.Store.SearchRegions(); sf == "" && len(rs) > 0 {
		sf = rs[0]
	}
	return sf
}

// ToggleReleaseDateFormat switches the album screen's Released figure between
// the default four-digit year (YYYY) and the dot-separated full date
// (YYYY.MM.DD), persisting the preference without disturbing pending Settings
// form drafts.
func (a *App) ToggleReleaseDateFormat() {
	next := a.Settings
	next.ReleaseDateFull = !next.ReleaseDateFull
	a.Settings = next
	a.set.Draft.ReleaseDateFull = next.ReleaseDateFull
	if a.PageMotion {
		a.beginMotionCapture("Release date", max(260*time.Millisecond, a.tune.scaleDuration(statSuffixTransitionSpec.Animation.Duration)+80*time.Millisecond))
	}
	if a.Act != nil {
		a.Act.ApplySettings(next)
	}
	a.Sync()
}

// releaseFigureWith formats an album's release date as its four-digit year (YYYY)
// by default, expanding to dot-separated YYYY.MM.DD (or YYYY.MM when day is
// absent) once toggled on while it fits the column. Only dates carrying
// month/day detail that fit the current column act as toggles: collapsed years
// show the full date directly on hover, expanded dates prompt to show year
// only, and narrow fallbacks degrade cleanly to YYYY with a full-date tooltip.
func (a *App) releaseFigureWith(l heroLayout, raw string, wc *figWidthCache) figure {
	full, year := releaseDateForms(raw)
	if year == "" {
		return figure{name: locales.AlbumFigureReleased(), value: "—"}
	}
	suffix, hasDetail := strings.CutPrefix(full, year)
	if !hasDetail || suffix == "" {
		return figure{name: locales.AlbumFigureReleased(), value: year}
	}
	size, _ := l.statMetrics()
	band := min(float32(heroBand), l.width)
	colW := (band - 3*heroGap) / 4
	if a.isPhone() {
		size = 16
		colW = max(float32(120), (a.pageWidth()-32-heroGap)/2)
	}
	if !wc.fitsRelease(full, year, suffix, size, colW) {
		return figure{name: locales.AlbumFigureReleased(), value: year, tooltip: full}
	}
	if a.Settings.ReleaseDateFull {
		return figure{
			name:    locales.AlbumFigureReleased(),
			value:   year,
			suffix:  suffix,
			toggle:  true,
			tooltip: locales.AlbumReleaseDateShowYear(),
		}
	}
	return figure{
		name:    locales.AlbumFigureReleased(),
		value:   year,
		toggle:  true,
		tooltip: full,
	}
}

// regionFigureWith is the Region figure for storefront sf: its name where the
// name fits its column at the figure's size, else its code in capitals, and
// "—" for none; never an ellipsis.
func (a *App) regionFigureWith(l heroLayout, sf string, wc *figWidthCache) figure {
	if sf == "" {
		return figure{name: locales.AlbumFigureRegion(), value: "—"}
	}
	size, _ := l.statMetrics()
	band := min(float32(heroBand), l.width)
	name := region.Name(sf)
	colW := (band - 3*heroGap) / 4
	if a.isPhone() {
		size = 16
		colW = max(float32(120), (a.pageWidth()-32-heroGap)/2)
	}
	if !wc.fitsRegion(name, size, colW) {
		name = strings.ToUpper(sf)
	}
	return figure{name: locales.AlbumFigureRegion(), value: name}
}

// pageActions are what the record's state lets be done, at the title bar's
// end, as a toolbar's: a download of it, or the rest of it, or a download
// again once it is whole; and, while a run of it is in the store, that
// run's folder, cancel or retry, and delete once it ended. They act only
// while live: the page going out shows them as they were.
func (a *App) pageActions(p *store.AlbumPage, j *store.Job, hc *ui.Memo[heroColors], live bool) {
	c := ui.Current()
	s := a.Store
	h := p.Hit
	if j == nil {
		h = a.albumPageHit(p)
	} else if p.ID == "" && j.IsMusicVideo() {
		h = a.videoJobHit(j)
	}
	curHit := func() client.SearchHit {
		p, j := &s.Search.Album, s.Detail()
		if j == nil {
			return a.albumPageHit(p)
		}
		if p.ID == "" && j.IsMusicVideo() {
			return a.videoJobHit(j)
		}
		ch := p.Hit
		if p.Status == store.SearchReady && len(ch.AudioTraits) == 0 && len(p.Album.AudioTraits) > 0 {
			ch.AudioTraits = p.Album.AudioTraits
		}
		return ch
	}
	standaloneMV := p.ID == "" && j != nil && j.IsMusicVideo()
	topBtn := func(text string, ic *ui.SVG, off bool) ui.Element {
		if standaloneMV {
			return videoTheaterTopBtn(text, ic, off)
		}
		return uikit.ButtonOff(buttonOnArt, text, ic, off)
	}
	if link := a.pageURL(p, j); link != "" {
		if !standaloneMV {
			ui.Show(func() bool {
				_ = a.sig.revConfig.Get()
				_ = a.sig.revAlbum.Get()
				_ = a.sig.revJobStatus.Get()
				if !a.alacRemoteRepairActive() {
					return false
				}
				curP, curJ := &s.Search.Album, s.Detail()
				if curJ != nil && !curJ.Status.IsTerminal() {
					return false
				}
				if !albumHasEscapeALACDamage(curP, curJ) {
					return false
				}
				recID := curP.ID
				if recID == "" && curJ != nil {
					recID = curJ.ResourceID
				}
				return recID != ""
			}, func() {
				curP, curJ := &s.Search.Album, s.Detail()
				kind := curP.Kind()
				recID := curP.ID
				if recID == "" && curJ != nil {
					kind = curJ.ResourceKind
					recID = curJ.ResourceID
				}
				if kind == "" {
					kind = domain.ResourceAlbum
				}
				ui.DynamicOn(func() bool {
					return a.sig.albumRepairingID.Get() == recID && recID != ""
				}, func(busy bool) {
					lbl := locales.ActionRepairALAC()
					if busy {
						lbl = locales.ActionRepairingALAC()
					}
					uikit.ButtonRooms(buttonOnArt, lbl, icBolt, busy, locales.ActionRepairALAC(), locales.ActionRepairingALAC()).OnClick(func() {
						if !live || a.sig.albumRepairingID.Peek() != "" || recID == "" {
							return
						}
						a.sig.albumRepairingID.Set(recID)
						s.ALACRepairNoticeKind(locales.AlacRepairStarting(), store.NoticePending)
						a.Sync()
						s.RepairRecordALAC(kind, recID, "", func(res client.RecordALACRepairResult, err error) {
							a.sig.albumRepairingID.Set("")
							switch {
							case err != nil:
								s.ALACRepairNoticeKind(err.Error(), store.NoticeError)
							case res.Repaired > 0 && res.Failed > 0:
								s.ALACRepairNoticeKind(locales.AlacRepairPartialFailed(strconv.Itoa(res.Repaired), strconv.Itoa(res.Failed)), store.NoticeWarn)
							case res.Repaired > 0:
								s.ALACRepairNoticeKind(locales.AlacRepairSuccess(strconv.Itoa(res.Repaired)), store.NoticeOK)
							case res.Failed > 0:
								if reason := firstALACRepairFailureReason(res); reason != "" {
									s.ALACRepairNoticeKind(locales.AlacRepairFailedReason(reason), store.NoticeError)
								} else {
									s.ALACRepairNoticeKind(locales.AlacRepairFailed(strconv.Itoa(res.Failed)), store.NoticeError)
								}
							default:
								s.ALACRepairNoticeKind(locales.AlacRepairNoMatch(), store.NoticeWarn)
							}
							a.Sync()
						})
					})
				})
			})
			ui.Show(func() bool { return a.cloudTransferAvailable(p, j) }, func() {
				label := locales.CloudFromPage()
				button(buttonOnArt, "", icUpload).Label(label).Tooltip(label).OnClick(func() {
					if !live {
						return
					}
					if src, ok := a.cloudTransferSourceFor(&s.Search.Album, s.Detail()); ok {
						a.openCloudTransfer(src)
					}
				})
			})
		}
		copied := a.copiedURL == link && !a.copiedAt.IsZero() && c.Now().Sub(a.copiedAt) < 1500*time.Millisecond
		ic, lbl := icLink, locales.ActionCopyLink()
		if copied {
			ic, lbl = icCheck, locales.ActionCopied()
		}
		topBtn("", ic, false).Label(lbl).Tooltip(lbl).OnClick(func() {
			if !live {
				return
			}
			curLink := a.pageURL(&s.Search.Album, s.Detail())
			if curLink == "" {
				return
			}
			a.Act.CopyText(curLink)
			a.copiedURL, a.copiedAt = curLink, c.Now()
			a.Sync()
			c.After(1500*time.Millisecond, func() {
				if a.copiedURL == curLink {
					a.copiedURL = ""
					a.copiedAt = time.Time{}
					a.Sync()
				}
			})
		})
	}
	if !standaloneMV {
		a.playerCollection(live)
	}
	// A start that answers within a frame keeps the buttons as they were.
	since, starting := s.Search.Starting[store.HitKey(h)]
	wait := (p.ID != "" || (j != nil && j.IsMusicVideo())) && a.waited(starting, since)
	downloadLive := func(forceAgain bool) func() {
		return func() {
			if !live {
				return
			}
			ch := curHit()
			if _, busy := s.Search.Starting[store.HitKey(ch)]; busy {
				return
			}
			if forceAgain {
				a.downloadAgain(ch)
			} else {
				a.download(ch)
			}
		}
	}
	again := func() {
		topBtn(locales.ActionDownloadAgain(), nil, wait).Label(locales.AlbumDownloadAgainLabel(h.Name)).OnClick(downloadLive(true))
	}
	if j == nil && h.URL == "" {
		// A playlist only the Apple library has downloads song by song.
		return
	}
	if j == nil {
		ui.Row().Style(style.Height(30), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			switch mark, _ := s.HitMark(h); {
			case mark == store.MarkDone:
				again()
			case mark == store.MarkPartial:
				uikit.ArtButtonFn(locales.AlbumDownloadRest(), func() style.Color { return hc.Get().title }, func() style.Color { return hc.Get().ink }).Label(locales.AlbumDownloadRestLabel(h.Name)).OnClick(downloadLive(false))
			case mark == store.MarkActive:
				// The record names a run the store does not hold.
				uikit.Pill(pillRun, icDown, locales.TileInQueue())
			case mark == store.MarkPaused:
				button(buttonOnArt, locales.ActionResume(), nil).Label(locales.AlbumResumeLabel(h.Name)).OnClick(func() {
					if !live {
						return
					}
					a.download(curHit())
				})
			case wait:
				uikit.Pill(pillWait, nil, locales.LinkStarting())
			default:
				uikit.ArtButtonFn(locales.ActionDownload(), func() style.Color { return hc.Get().title }, func() style.Color { return hc.Get().ink }).Label(locales.TileDownloadItem(h.Name)).OnClick(downloadLive(false))
			}
		})
		return
	}
	if !standaloneMV {
		if dir := a.revealDir(j); dir != "" {
			button(buttonOnArt, revealLabel(), nil).OnClick(func() {
				if !live {
					return
				}
				if cur := s.Detail(); cur != nil {
					if d := a.revealDir(cur); d != "" {
						a.Act.Reveal(d)
					}
				}
			})
		}
	}
	switch j.Status {
	case domain.JobQueued, domain.JobRunning:
		topBtn(cancelWord(j), nil, false).OnClick(func() {
			if !live {
				return
			}
			if cur := s.Detail(); cur != nil {
				s.Cancel(cur.ID)
				a.Sync()
			}
		})
	case domain.JobFailed, domain.JobCancelled:
		if !standaloneMV {
			if j.Status == domain.JobFailed {
				if issue, acctName := store.ClassifyJobAccountIssue(j); issue != store.AccountIssueNone {
					targetAcct := acctName
					button(buttonOnArt, locales.AccountManageDevices(), nil).OnClick(func() {
						if !live {
							return
						}
						a.openAccountDevicesForJob(s.Detail(), targetAcct)
					})
				}
			}
			button(buttonOnArt, retryWord(j), nil).OnClick(func() {
				if !live {
					return
				}
				if cur := s.Detail(); cur != nil {
					s.Retry(cur.ID)
					a.Sync()
				}
			})
		}
	case domain.JobCompleted:
		if files := a.BrowserFiles; files != nil && files.RetryZip != nil {
			if retry := files.RetryZip(j.ID); retry != nil {
				topBtn(locales.BrowserFilesZip(), nil, false).OnClick(func() {
					if live {
						retry()
					}
				})
			}
		}
		if p.ID != "" || (j.IsMusicVideo() && h.URL != "") {
			again()
		}
	}
	if j.Status.IsTerminal() {
		word, lbl := locales.ActionDelete(), locales.AlbumDeleteDownloadLabel()
		if j.ResourceID != "" {
			word, lbl = locales.ActionRemove(), locales.AlbumRemoveFromAMDLLabel()
		}
		topBtn(word, nil, false).Label(lbl).OnClick(func() {
			if !live {
				return
			}
			if cur := s.Detail(); cur != nil {
				a.askDeleteRun(cur)
			}
		})
	}
}

// titleActionsBar mounts the album page's title bar buttons inside a keyed
// ui.DynamicOn so 30 Hz download progress ticks never rebuild the buttons.
func (a *App) titleActionsBar(liveFn func() bool) {
	c := ui.Current()
	type actionsKey struct {
		show         bool
		live         bool
		phone        bool
		openedByJob  bool
		pageID       string
		hitURL       string
		hitName      string
		jobID        string
		jobStatus    domain.JobStatus
		previewOnly  bool
		accountIssue store.AccountIssueKind
		accountName  string
		hasRes       bool
		revealDir    string
		link         string
		copied       bool
		wait         bool
		mark         store.MarkState
	}
	hcMemo := ui.NewMemo(func() heroColors {
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revAlbum.Get()
		_ = a.sig.revRecords.Get()
		return heroColorsFor(a.pagePalette(), a.rawTokens(c))
	})
	ui.DynamicOn(func() actionsKey {
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revAlbum.Get()
		_ = a.sig.revRecords.Get()
		_ = a.sig.revSearch.Get()
		_ = a.sig.copiedURL.Get()
		live := liveFn()
		s := a.Store
		p, j := &s.Search.Album, s.Detail()
		if p.ID == "" && j == nil {
			return actionsKey{}
		}
		h := p.Hit
		if j == nil {
			h = a.albumPageHit(p)
		} else if p.ID == "" && j.IsMusicVideo() {
			h = a.videoJobHit(j)
		}
		link := a.pageURL(p, j)
		copied := link != "" && a.copiedURL == link && !a.copiedAt.IsZero() && c.Now().Sub(a.copiedAt) < 1500*time.Millisecond
		since, starting := s.Search.Starting[store.HitKey(h)]
		wait := (p.ID != "" || (j != nil && j.IsMusicVideo())) && a.waited(starting, since)
		ak := actionsKey{
			show:        true,
			live:        live,
			phone:       a.isPhone(),
			openedByJob: a.openedByJob,
			pageID:      p.ID,
			hitURL:      h.URL,
			hitName:     h.Name,
			link:        link,
			copied:      copied,
			wait:        wait,
		}
		if j != nil {
			ak.jobID = j.ID
			ak.jobStatus = j.Status
			ak.previewOnly = j.PreviewOnly
			if j.Status == domain.JobFailed {
				ak.accountIssue, ak.accountName = store.ClassifyJobAccountIssue(j)
			}
			ak.hasRes = j.ResourceID != ""
			ak.revealDir = a.revealDir(j)
		} else {
			ak.mark, _ = s.HitMark(h)
		}
		return ak
	}, func(ak actionsKey) {
		if !ak.show {
			return
		}
		if ak.phone {
			p, j := &a.Store.Search.Album, a.Store.Detail()
			if p.ID == "" && j == nil {
				return
			}
			a.pageActionsMobile(p, j, hcMemo, ak.live)
			return
		}
		a.titleActions(hcMemo, ak.live)
	})
}

// pageHeroActionsMobile renders thumb-reachable Apple Music-style primary Play
// and Download/Job CTA buttons inside the phone Album Hero right below the
// title and tags so the most common actions stay comfortably in the middle
// thumb zone instead of the unreachable top-right corner.
func (a *App) pageHeroActionsMobile(hcLive *heroColorsLive) {
	s := a.Store
	type heroActKey struct {
		pageID    string
		hitURL    string
		hitName   string
		jobID     string
		jobStatus domain.JobStatus
		mark      store.MarkState
		wait      bool
		playable  bool
	}
	ui.DynamicOn(func() heroActKey {
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revAlbum.Get()
		_ = a.sig.revRecords.Get()
		_ = a.sig.revSearch.Get()
		p, j := &s.Search.Album, s.Detail()
		if p.ID == "" && j == nil {
			return heroActKey{}
		}
		h := p.Hit
		if j == nil {
			h = a.albumPageHit(p)
		}
		since, starting := s.Search.Starting[store.HitKey(h)]
		wait := p.ID != "" && a.waited(starting, since)
		playable := false
		if a.Player != nil && a.Player.Enabled() {
			idx, item := a.firstPlayable()
			playable = idx >= 0 || item != "" || a.collectionPlayableLoading()
		}
		k := heroActKey{
			pageID:   p.ID,
			hitURL:   h.URL,
			hitName:  h.Name,
			wait:     wait,
			playable: playable,
		}
		if j != nil {
			k.jobID = j.ID
			k.jobStatus = j.Status
		} else {
			k.mark, _ = s.HitMark(h)
		}
		return k
	}, func(ak heroActKey) {
		p, j := &s.Search.Album, s.Detail()
		if p.ID == "" && j == nil {
			return
		}
		h := p.Hit
		if j == nil {
			h = a.albumPageHit(p)
		}
		curHit := func() client.SearchHit {
			p, j := &s.Search.Album, s.Detail()
			if j == nil {
				return a.albumPageHit(p)
			}
			ch := p.Hit
			if p.Status == store.SearchReady && len(ch.AudioTraits) == 0 && len(p.Album.AudioTraits) > 0 {
				ch.AudioTraits = p.Album.AudioTraits
			}
			return ch
		}
		downloadLive := func(forceAgain bool) func() {
			return func() {
				ch := curHit()
				if _, busy := s.Search.Starting[store.HitKey(ch)]; busy {
					return
				}
				if forceAgain {
					a.downloadAgain(ch)
				} else {
					a.download(ch)
				}
			}
		}

		// Determine primary right-hand CTA (if any).
		var primaryKind string
		if j == nil && h.URL != "" {
			switch {
			case ak.mark == store.MarkPartial:
				primaryKind = "download-rest"
			case ak.mark == store.MarkPaused:
				primaryKind = "resume"
			case ak.mark == store.MarkActive:
				primaryKind = "in-queue"
			case ak.wait:
				primaryKind = "starting"
			case ak.mark == store.MarkNone:
				primaryKind = "download"
			}
		} else if j != nil {
			switch j.Status {
			case domain.JobQueued, domain.JobRunning:
				primaryKind = "cancel"
			case domain.JobFailed, domain.JobCancelled:
				primaryKind = "retry"
			}
		}
		if !ak.playable && primaryKind == "" {
			return
		}

		heroCTA := func(key, text, accLabel string, ic *ui.SVG, primary bool, onClick func()) {
			bg := func() style.Color {
				if primary {
					return hcLive.title.Get()
				}
				return hcLive.title.Get().Alpha(0.14)
			}
			fg := func() style.Color {
				if primary {
					return hcLive.ink.Get()
				}
				return hcLive.title.Get()
			}
			b := ui.ButtonBase().Key(key).Label(accLabel).Style(
				style.Grow(1), style.Basis(0), style.MinWidth(0),
				style.Height(44), style.Padding(0, 14), style.Gap(7),
				style.Radius(radiusControl),
				style.Align(style.Center), style.Justify(style.Center),
				style.Background(bg),
				style.Cursor(style.CursorPointer),
				style.Hover(style.Opacity(0.92)),
				style.Pressed(style.Opacity(0.76)),
			)
			if !primary {
				b.Style(style.BorderWidth(1), style.BorderColor(func() style.Color {
					return hcLive.title.Get().Alpha(0.18)
				}))
			}
			b.OnClick(onClick)
			b.Children(func() {
				if ic != nil {
					ui.Icon(ic).Style(style.FontSize(14), style.TextColor(fg), style.NoShrink(true))
				}
				ui.Text(text).Style(
					style.FontSize(13.5), style.FontWeight(650),
					style.TextColor(fg), style.SingleLine(true), style.Ellipsis("…"),
				)
			})
		}

		ui.Row().Key("hero-actions-mobile").Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
			if ak.playable {
				heroCTA("play-all-mobile", locales.PlayerPlay(), locales.PlayerPlayAll(), icPlayerPlay, primaryKind == "", func() {
					if a.Player == nil || !a.Player.Enabled() {
						return
					}
					if index, item := a.firstPlayable(); index >= 0 {
						a.Player.PlayAll(a.albumQueue(index))
					} else if item != "" {
						a.Player.PlayAll(a.jobQueue(item))
					}
				})
			}
			switch primaryKind {
			case "download":
				heroCTA("download-mobile", locales.ActionDownload(), locales.TileDownloadItem(h.Name), icDown, true, downloadLive(false))
			case "download-rest":
				heroCTA("download-rest-mobile", locales.AlbumDownloadRest(), locales.AlbumDownloadRestLabel(h.Name), icDown, true, downloadLive(false))
			case "resume":
				heroCTA("resume-mobile", locales.ActionResume(), locales.AlbumResumeLabel(h.Name), icDown, true, func() {
					a.download(curHit())
				})
			case "cancel":
				heroCTA("cancel-mobile", cancelWord(j), cancelWord(j), icCross, false, func() {
					if cur := s.Detail(); cur != nil {
						s.Cancel(cur.ID)
						a.Sync()
					}
				})
			case "retry":
				heroCTA("retry-mobile", retryWord(j), retryWord(j), icSync, true, func() {
					if cur := s.Detail(); cur != nil {
						s.Retry(cur.ID)
						a.Sync()
					}
				})
			case "in-queue":
				ui.Row().Style(
					style.Grow(1), style.Basis(0), style.Height(42), style.Radius(radiusControl),
					style.Background(adaptiveInk.AccentSoft), style.Gap(6),
					style.Align(style.Center), style.Justify(style.Center),
				).Children(func() {
					ui.Icon(icDown).Style(style.FontSize(13), style.TextColor(adaptiveInk.Accent))
					ui.Text(locales.TileInQueue()).Style(style.FontSize(13), style.FontWeight(650), style.TextColor(adaptiveInk.Accent), style.SingleLine(true))
				})
			case "starting":
				ui.Row().Style(
					style.Grow(1), style.Basis(0), style.Height(42), style.Radius(radiusControl),
					style.Background(adaptiveInk.Track), style.Align(style.Center), style.Justify(style.Center),
				).Children(func() {
					ui.Text(locales.LinkStarting()).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(adaptiveInk.Muted), style.SingleLine(true))
				})
			}
		})
	})
}

// pageActionsMobile keeps the phone top bar serene by placing only the
// secondary overflow menu in the top-right corner; primary Play / Download /
// Pause / Retry actions live in the thumb-reachable hero CTA row below.
func (a *App) pageActionsMobile(p *store.AlbumPage, j *store.Job, _ *ui.Memo[heroColors], live bool) {
	c := ui.Current()
	s := a.Store
	standaloneMV := p.ID == "" && j != nil && j.IsMusicVideo()
	h := p.Hit
	if j == nil {
		h = a.albumPageHit(p)
	} else if standaloneMV {
		h = a.videoJobHit(j)
	}
	curHit := func() client.SearchHit {
		p, j := &s.Search.Album, s.Detail()
		if j == nil {
			return a.albumPageHit(p)
		}
		if p.ID == "" && j.IsMusicVideo() {
			return a.videoJobHit(j)
		}
		ch := p.Hit
		if p.Status == store.SearchReady && len(ch.AudioTraits) == 0 && len(p.Album.AudioTraits) > 0 {
			ch.AudioTraits = p.Album.AudioTraits
		}
		return ch
	}
	downloadLive := func(forceAgain bool) func() {
		return func() {
			if !live {
				return
			}
			ch := curHit()
			if _, busy := s.Search.Starting[store.HitKey(ch)]; busy {
				return
			}
			if forceAgain {
				a.downloadAgain(ch)
			} else {
				a.download(ch)
			}
		}
	}

	// Secondary actions tucked into a comfortable 38×38 overflow popover menu.
	// Standalone MV pages do not mount pageHeroActionsMobile, so their active
	// Pause/Cancel and completed Download-again controls live here on phone.
	link := a.pageURL(p, j)
	canCancel := standaloneMV && (j.Status == domain.JobQueued || j.Status == domain.JobRunning)
	canAgain := (j == nil && h.URL != "" && func() bool { mark, _ := s.HitMark(h); return mark == store.MarkDone }()) ||
		(j != nil && j.Status == domain.JobCompleted && (p.ID != "" || (standaloneMV && h.URL != "")))
	hasReveal := j != nil && a.revealDir(j) != ""
	var issue store.AccountIssueKind
	var acctName string
	if j != nil && j.Status == domain.JobFailed {
		issue, acctName = store.ClassifyJobAccountIssue(j)
	}
	hasRetryZip := j != nil && j.Status == domain.JobCompleted && a.BrowserFiles != nil && a.BrowserFiles.RetryZip != nil && a.BrowserFiles.RetryZip(j.ID) != nil
	hasOpenCollection := a.openedByJob && j != nil && p.ID != "" && !standaloneMV
	hasDelete := j != nil && j.Status.IsTerminal()

	if link != "" || canCancel || canAgain || hasReveal || hasOpenCollection || issue != store.AccountIssueNone || hasRetryZip || hasDelete {
		var more ui.Element
		if standaloneMV {
			more = videoTheaterTopBtn("", icMore, false)
		} else {
			more = button(buttonOnArt, "", icMore)
		}
		more.Key("page-actions-more").Label(locales.ActionMoreActions()).
			Style(style.Width(38), style.Height(38), style.Padding(0), style.Radius(radiusFull))
		more.PopoverMenuButton(func(m *ui.Menu) {
			if !live {
				return
			}
			if hasOpenCollection {
				openLbl := locales.ActionOpenAlbum()
				if p.Kind() == domain.ResourcePlaylist {
					openLbl = locales.ActionOpenPlaylist()
				}
				m.Item(openLbl).OnClick(func() {
					a.OpenAlbumCatalog(a.albumPageHit(&s.Search.Album))
				})
			}
			if canCancel {
				m.Item(cancelWord(j)).OnClick(func() {
					if cur := s.Detail(); cur != nil {
						s.Cancel(cur.ID)
						a.Sync()
					}
				})
			}
			if link != "" {
				m.Item(locales.ActionCopyLink()).OnClick(func() {
					curLink := a.pageURL(&s.Search.Album, s.Detail())
					if curLink == "" {
						return
					}
					a.Act.CopyText(curLink)
					a.copiedURL, a.copiedAt = curLink, c.Now()
					a.Sync()
					c.After(1500*time.Millisecond, func() {
						if a.copiedURL == curLink {
							a.copiedURL = ""
							a.copiedAt = time.Time{}
							a.Sync()
						}
					})
				})
			}
			if hasReveal {
				m.Item(revealLabel()).OnClick(func() {
					if cur := s.Detail(); cur != nil {
						if d := a.revealDir(cur); d != "" {
							a.Act.Reveal(d)
						}
					}
				})
			}
			if issue != store.AccountIssueNone {
				targetAcct := acctName
				m.Item(locales.AccountManageDevices()).OnClick(func() {
					a.openAccountDevicesForJob(s.Detail(), targetAcct)
				})
			}
			if hasRetryZip {
				m.Item(locales.BrowserFilesZip()).OnClick(func() {
					if cur := s.Detail(); cur != nil && a.BrowserFiles != nil && a.BrowserFiles.RetryZip != nil {
						if retry := a.BrowserFiles.RetryZip(cur.ID); retry != nil {
							retry()
						}
					}
				})
			}
			if canAgain {
				m.Item(locales.ActionDownloadAgain()).OnClick(downloadLive(true))
			}
			if hasDelete {
				m.Separator()
				word := locales.ActionDelete()
				if j.ResourceID != "" {
					word = locales.ActionRemove()
				}
				m.Item(word).OnClick(func() {
					if cur := s.Detail(); cur != nil {
						a.askDeleteRun(cur)
					}
				})
			}
		})
	}
}

// titleActions are the album page's buttons in the title bar, while the
// page shows.
func (a *App) titleActions(hc *ui.Memo[heroColors], live bool) {
	s := a.Store
	p, j := &s.Search.Album, s.Detail()
	if p.ID == "" && j == nil {
		return
	}
	a.pageActions(p, j, hc, live)
}

func firstALACRepairFailureReason(res client.RecordALACRepairResult) string {
	for _, it := range res.Items {
		raw := strings.TrimSpace(it.Error)
		if raw == "" && strings.EqualFold(it.Status, "error") {
			raw = strings.TrimSpace(it.Reason)
		}
		if raw == "" {
			continue
		}
		raw = strings.TrimSpace(strings.TrimPrefix(raw, "alacrepair:"))
		return raw
	}
	return ""
}

// pageURL returns the Apple Music URL of the open album/playlist/job, or "".
func (a *App) pageURL(p *store.AlbumPage, j *store.Job) string {
	if p != nil && p.Hit.URL != "" {
		return p.Hit.URL
	}
	if j != nil && strings.HasPrefix(j.Input, "http") {
		return j.Input
	}
	if p != nil && p.Status == store.SearchReady && p.Album.URL != "" {
		return p.Album.URL
	}
	return ""
}

// openArtistDirect jumps to Home and opens artist h directly by its exact
// Apple Music catalog ID, without running a name search. It pushes the current
// screen (including any source Album/Playlist and its scroll position) onto the
// navigation return stack so Back walks cleanly back through multi-level
// drill-downs.
func (a *App) openArtistDirect(h client.SearchHit, storefront string) {
	if h.ID == "" || a.SetupBlocksNavigation() {
		return
	}
	a.cancelPendingRouteJob()
	origin := a.leaveRoute(false)
	prev := a.Screen

	if a.rootTab() != ScreenHome && len(a.Store.Omni.Links) > 0 {
		a.Store.SetOmniText("")
	}
	a.searchSel, a.searchReveal, a.searchKeyed = "", false, false
	a.backKeyed, a.focusArtistBack = false, false
	a.clearPendingScroll("home-artist")
	if st := a.scrolls["home-artist"]; st != nil {
		st.ScrollTo(0, 0)
	}
	a.artistFly.reset()
	a.artistFly.instant = true
	a.mobileSettingsPending = ""
	a.closeSidebarDrawer()
	a.cancelSettingsWarm()
	a.fly.instant = true
	if prev == ScreenAlbum {
		a.Store.CloseDetail()
	}
	if prev != ScreenLibrary {
		a.Store.CloseLibrary()
	}
	if prev != ScreenSetup {
		// Avoid duplicating the exact same artist if already viewing it.
		sameArtist := origin.kind == navEntryArtist && origin.hit.ID == h.ID && origin.storefront == storefront
		if !sameArtist {
			a.pushNavEntry(origin)
		}
	}
	if a.rootTab() == ScreenHome {
		a.savedHomeView = nil
	}
	a.Store.OpenArtistIn(h, storefront)
	a.focusField = false
	a.setScreen(ScreenHome)
	a.Sync()
}
