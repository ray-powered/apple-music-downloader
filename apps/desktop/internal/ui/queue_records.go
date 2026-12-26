package ui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/SyngUp/amcore-hiro-go/ampapi"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

// queueRow is one row of the queue below Up next: a record, shown as its
// run while one is under way, or a station's run.
func (a *App) queueRow(item queueListItem, compact func() bool) {
	if !item.hasRecord {
		initial := ui.Untrack(func() *store.Job {
			if j := a.Store.Job(item.jobID); j != nil {
				return j
			}
			return a.Store.Queue.FindRun(item.jobID)
		})
		a.jobRow(item.jobID, initial, compact, nil)
		return
	}
	ref := item.ref
	initial := ui.Untrack(func() *store.Record { return a.Store.Queue.Find(ref) })
	ui.DynamicOn(func() string {
		_ = a.sig.revQueue.Get()
		_ = a.sig.revRecords.Get()
		_ = a.sig.revJobStatus.Get()
		rec := a.Store.Queue.Find(ref)
		if rec == nil {
			rec = initial
		}
		if rec == nil {
			return ""
		}
		if live := a.Store.LiveRun(rec); live != nil {
			return "job:" + live.ID
		}
		return "rec"
	}, func(mode string) {
		if id, ok := strings.CutPrefix(mode, "job:"); ok {
			a.jobRow(id, a.Store.Job(id), compact, nil)
			return
		}
		if mode == "rec" {
			cur := ui.Untrack(func() *store.Record {
				if r := a.Store.Queue.Find(ref); r != nil {
					return r
				}
				return initial
			})
			if cur != nil {
				a.recordRow(ref, cur, compact)
			}
		}
	})
}

// recordRow is a record without a run under way, laid out as a job's row:
// cover, names, how much is downloaded, its state, and a menu.
func (a *App) recordRow(ref domain.ResourceRef, initial *store.Record, compact func() bool) {
	s := a.Store
	curRecord := func() *store.Record {
		if r := s.Queue.Find(ref); r != nil {
			return r
		}
		return initial
	}
	from := a.recordFrom(ref)
	ui.Watch(func() string {
		_ = a.recordRev(ref)
		if ref.Kind == domain.ResourceMusicVideo && curRecord().VideoFile != nil {
			return ""
		}
		if last := s.LastRun(ref); last != nil {
			_ = a.jobRev(last.ID)
			if last.Status == domain.JobCompleted {
				return last.ID
			}
		}
		return ""
	}, func(id, _ string) {
		if id != "" {
			if last := s.LastRun(ref); last != nil {
				wantRowTracks(s, last)
			}
		}
	})
	row := ui.Row().Key(a.rowKey(from)).Style(style.Dynamic(func() style.Attr {
		if a.isPhone() {
			return style.Of(
				style.Height(queueRowPhone),
				style.Padding(10, 16),
				style.Gap(12),
				style.Align(style.Center),
				style.BorderColor(adaptiveInk.Line),
				style.BorderWidth(0, 0, 1, 0),
			)
		}
		return uikit.StQueueRow
	})).Focusable().Label(func() string {
		_ = a.recordRev(ref)
		_ = a.sig.revQueue.Get()
		return a.recordDisplayName(curRecord())
	})
	a.paintRowHover(row, adaptiveInk.Track.Alpha(0.5), nil)
	row.OnClick(func() {
		a.rememberDetailReturn(row, row.FocusVisible())
		r := curRecord()
		a.showDetails(r, nil, from)
	})
	menu := func(m *ui.Menu) { a.rowMenu(m, curRecord(), nil) }
	row.ContextMenu(menu)
	row.Children(func() {
		cover := a.rowCover(func() rowCoverState {
			_ = a.recordRev(ref)
			r := curRecord()
			pal := ParsePalette(r.Artwork.Colors.Bg, r.Artwork.Colors.Text1, r.Artwork.Colors.Text2, r.Artwork.Colors.Text3, r.Artwork.Colors.Text4)
			return rowCoverState{url: r.Artwork.URL, pal: pal, color: 1, dim: 0}
		})
		a.inScreen(ScreenQueue, func() {
			a.flySourceCover(cover, from, radiusInner, 1, 0, 0, style.Color{})
		})
		ui.DynamicOn(a.isPhone, func(phone bool) {
			if phone {
				ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(4)).Children(func() {
					ui.Text(func() string {
						_ = a.recordRev(ref)
						_ = a.sig.revQueue.Get()
						return a.recordDisplayName(curRecord())
					}).Style(uikit.StRowTitle)
					metaLine := func() string {
						_ = a.recordRev(ref)
						_ = a.sig.revQueue.Get()
						r := curRecord()
						parts := []string{}
						if r.By != "" {
							parts = append(parts, r.By)
						}
						if ref.Kind != domain.ResourceMusicVideo && r.TracksWanted > 0 {
							parts = append(parts, a.texts.rowCount.of(rowCountKey{total: r.TracksWanted, done: r.TracksDone}, func(n rowCountKey) string {
								return fmt.Sprintf("%d/%d", n.done, n.total)
							}))
						}
						last := s.LastRun(ref)
						if last != nil {
							_ = a.jobRev(last.ID)
						}
						if note, _ := a.recordNote(r, last); note != "" {
							parts = append(parts, note)
						}
						return strings.Join(parts, " · ")
					}
					metaCol := func() style.Color {
						_ = a.recordRev(ref)
						r := curRecord()
						last := s.LastRun(ref)
						if last != nil {
							_ = a.jobRev(last.ID)
						}
						if note, col := a.recordNote(r, last); note != "" && (r.TracksFailed+r.TracksGivenUp+r.TracksMissing > 0) {
							return col
						}
						return adaptiveInk.Muted
					}
					ui.Row().Style(style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
						ui.DynamicOn(func() string {
							_ = a.recordRev(ref)
							_ = a.sig.revServer.Get()
							return a.recordRegion(curRecord())
						}, func(reg string) {
							if reg != "" {
								regionTag(reg)
							}
						})
						ui.Text(metaLine).Style(uikit.StRowSub, style.TextColor(metaCol), style.Shrink(1))
					})
					ui.Show(func() bool {
						_ = a.recordRev(ref)
						r := curRecord()
						return failedOf(r) || (r.TracksWanted > 0 && r.TracksDone < r.TracksWanted) || r.ActiveJobID != ""
					}, func() {
						c := ui.Current()
						widgets.ShowAlbumBar("bar-mobile", func() widgets.AlbumBar {
							_ = a.recordRev(ref)
							r := curRecord()
							pal := ParsePalette(r.Artwork.Colors.Bg, r.Artwork.Colors.Text1, r.Artwork.Colors.Text2, r.Artwork.Colors.Text3, r.Artwork.Colors.Text4)
							al := a.countsAlbum(r.TracksDone, 0, r.TracksFailed+r.TracksGivenUp, 0, r.TracksWanted, failedOf(r) && r.TracksWanted == 0)
							return widgets.AlbumBar{
								Album:     al,
								Completed: adaptiveInk.OK,
								Skipped:   adaptiveInk.Skip,
								Failed:    adaptiveInk.Bad,
								Cancelled: adaptiveInk.Muted,
								Working:   AccentFor(pal, a.rawTokens(c)),
								Live:      adaptiveInk.Fg.Alpha(0.32),
								Track:     adaptiveInk.Track,
								Height:    3,
							}
						})
					})
				})
				uikit.MoreIconButton("more", menu).Style(style.Width(40), style.Height(40)).Label(a.moreActionsLabel())
				return
			}
			ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(func() string {
					_ = a.recordRev(ref)
					_ = a.sig.revQueue.Get()
					return a.recordDisplayName(curRecord())
				}).Style(uikit.StRowTitle)
				a.rowSubFn(func() string {
					_ = a.recordRev(ref)
					_ = a.sig.revQueue.Get()
					return a.recordSub(curRecord())
				}, func() string {
					_ = a.recordRev(ref)
					_ = a.sig.revQueue.Get()
					_ = a.sig.revServer.Get()
					return a.recordRegion(curRecord())
				})
			})
			if ref.Kind == domain.ResourceMusicVideo {
				a.videoRecordFacts(curRecord, compact)
			} else {
				ui.Column().Style(style.Width(220), style.Gap(6)).Children(func() {
					c := ui.Current()
					widgets.ShowAlbumBar("bar", func() widgets.AlbumBar {
						_ = a.recordRev(ref)
						_ = a.sig.revQueue.Get()
						r := curRecord()
						pal := ParsePalette(r.Artwork.Colors.Bg, r.Artwork.Colors.Text1, r.Artwork.Colors.Text2, r.Artwork.Colors.Text3, r.Artwork.Colors.Text4)
						al := a.countsAlbum(r.TracksDone, 0, r.TracksFailed+r.TracksGivenUp, 0, r.TracksWanted, failedOf(r) && r.TracksWanted == 0)
						return widgets.AlbumBar{
							Album:     al,
							Completed: adaptiveInk.OK,
							Skipped:   adaptiveInk.Skip,
							Failed:    adaptiveInk.Bad,
							Cancelled: adaptiveInk.Muted,
							Working:   AccentFor(pal, a.rawTokens(c)),
							Live:      adaptiveInk.Fg.Alpha(0.32),
							Track:     adaptiveInk.Track,
						}
					})
					ui.Row().Children(func() {
						monoFn(func() string {
							_ = a.recordRev(ref)
							_ = a.sig.revQueue.Get()
							r := curRecord()
							if r.TracksWanted > 0 {
								return a.texts.rowCount.of(rowCountKey{total: r.TracksWanted, done: r.TracksDone}, func(n rowCountKey) string {
									return fmt.Sprintf("%d/%d", n.done, n.total)
								})
							}
							return "—"
						}, 11).Style(style.TextColor(adaptiveInk.Muted))
						ui.Spacer()
						metaTextFn(func() string {
							_ = a.recordRev(ref)
							_ = a.sig.revQueue.Get()
							r := curRecord()
							last := s.LastRun(ref)
							if last != nil {
								_ = a.jobRev(last.ID)
							}
							note, _ := a.recordNote(r, last)
							return note
						}, 11).Style(style.TextColor(func() style.Color {
							_ = a.recordRev(ref)
							_ = a.sig.revQueue.Get()
							r := curRecord()
							last := s.LastRun(ref)
							if last != nil {
								_ = a.jobRev(last.ID)
							}
							_, col := a.recordNote(r, last)
							return col
						}), style.Ellipsis("…"))
					})
				})
			}
			renderResumeBtn := func() {
				b := ui.ButtonBase().Key("resume-"+ref.ID).Label(locales.ActionResume()).Tooltip(locales.ActionResume()).Style(
					style.Width(28), style.Height(28), style.NoShrink(true),
					style.Radius(radiusControl), style.Align(style.Center), style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(adaptiveInk.Track)),
				).OnClick(func() {
					s.Resume(ref)
					a.Sync()
				})
				b.Children(func() {
					ui.Icon(icPlayerPlay).Style(style.FontSize(13), style.TextColor(adaptiveInk.Fg))
				})
			}
			isPausedIncomplete := func() bool {
				_ = a.recordRev(ref)
				_ = a.sig.revQueue.Get()
				r := curRecord()
				return r != nil && r.Paused && r.State != domain.RecordComplete
			}
			ui.Show(func() bool { return !compact() }, func() {
				ui.Row().Style(style.Width(pillColumn), style.Gap(6), style.Align(style.Center)).Children(func() {
					ui.DynamicOn(func() recordPillKey {
						_ = a.recordRev(ref)
						_ = a.sig.revQueue.Get()
						r := *curRecord()
						return recordPillKey{
							active:     r.ActiveJobID != "",
							paused:     r.Paused,
							catalog:    r.Catalog,
							failed:     r.TracksFailed+r.TracksGivenUp > 0,
							missing:    r.TracksMissing > 0,
							state:      r.State,
							done:       r.TracksDone,
							wanted:     r.TracksWanted,
							resolvedAt: r.ResolvedAt,
						}
					}, func(_ recordPillKey) {
						a.recordPill(*curRecord())
					})
					ui.Show(isPausedIncomplete, renderResumeBtn)
				})
			})
			ui.Show(func() bool {
				return compact() && isPausedIncomplete()
			}, renderResumeBtn)
			uikit.MoreIconButton("more", menu).Label(a.moreActionsLabel())
		})
	})
}

type recordPillKey struct {
	active     bool
	paused     bool
	catalog    domain.CatalogState
	failed     bool
	missing    bool
	state      domain.RecordState
	done       int
	wanted     int
	resolvedAt bool
}

type rowCoverState struct {
	url   string
	pal   Palette
	color float32
	dim   float32
}

// rowCover is a row's cover slot, always drawn: the artwork over its
// palette's ground, or, without artwork, the ground (the track color
// without a palette) with a note, as the Apple grid shows a missing cover.
// It returns the cover, which the album page flies from.
func (a *App) rowCover(read func() rowCoverState) ui.Element {
	var cover ui.Element
	stMemo := ui.NewMemo(read)
	noURL := ui.NewMemo(func() bool { return stMemo.Get().url == "" })
	ui.Box().Style(style.Width(44), style.Height(44), style.NoShrink(true)).Children(func() {
		cover = widgets.ShowCover(func() widgets.Cover {
			st := stMemo.Get()
			ground := st.pal.Bg
			if !st.pal.OK {
				ground = adaptiveInk.Track
			}
			return widgets.Cover{
				ArtTemplate: st.url,
				ArtPx:       88,
				HoldArt:     a.holdArt,
				ArtKey:      artKey,
				Placeholder: ground,
				Size:        44,
				Radius:      radiusInner,
				Color:       st.color,
				Dim:         st.dim,
			}
		})
		ui.Show(noURL.Get, func() {
			ui.Box().Style(
				style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
				style.Align(style.Center), style.Justify(style.Center),
			).PassThrough(true).Children(func() {
				ui.Icon(icNote).Style(style.FontSize(15), style.TextColor(adaptiveInk.Faint))
			})
		})
	})
	return cover
}

// pillColumn is the width of a row's state column: the pill in it is as
// wide as its words.
const pillColumn = 130

// recordFrom is the name of a record row, which its page flies from.
func (a *App) recordFrom(ref domain.ResourceRef) string {
	return a.texts.recordFrom.of(ref, func(r domain.ResourceRef) string { return "row:" + string(r.Kind) + ":" + r.ID })
}

// failedOf reports whether r is on the Failed tab (store.Record.Failed).
func failedOf(r *store.Record) bool { return r.Failed() }

// recordDisplayName returns the row title for a queue record, surfacing the
// single track's title when a partial album download contains just 1 track
// whose item metadata has been loaded.
func (a *App) recordDisplayName(r *store.Record) string {
	if r == nil {
		return ""
	}
	if r.Ref.Kind == domain.ResourceAlbum && !r.WantedAll && r.TracksWanted == 1 {
		if last := a.Store.LastRun(r.Ref); last != nil {
			_ = a.jobRev(last.ID)
			if track := a.singleTrackTitle(last, r); track != "" {
				return track
			}
		}
	}
	return recordName(*r)
}

// recordSub is a record's second line: its artist or curator and its kind,
// as a job's row says them.
func (a *App) recordSub(r *store.Record) string {
	typ := "album"
	switch r.Ref.Kind {
	case domain.ResourcePlaylist:
		typ = "playlist"
	case domain.ResourceMusicVideo:
		return videoFacts(r.By, "MV", a.songLength(r.DurationMS))
	}
	if r.Ref.Kind == domain.ResourceAlbum && !r.WantedAll && r.TracksWanted == 1 {
		if last := a.Store.LastRun(r.Ref); last != nil {
			_ = a.jobRev(last.ID)
			if track := a.singleTrackTitle(last, r); track != "" {
				alb := recordName(*r)
				if alb != "" && !strings.EqualFold(alb, track) {
					if r.By != "" {
						return r.By + " · " + alb
					}
					return alb
				}
			}
		}
	}
	return a.texts.rowSub.of(rowSubKey{by: r.By, typ: typ, title: r.Name}, func(k rowSubKey) string {
		return rowSubtitle(&store.Job{Job: domain.Job{ArtistName: k.by, Type: k.typ, Title: k.title, Status: domain.JobQueued}})
	})
}

type recordNoteKey struct{ failed, givenUp, missing, withheld int }

// recordNote is what a record's row says under its bar's right end: the
// tracks that failed, gave up or went missing, else the quality of its
// last run.
func (a *App) recordNote(r *store.Record, last *store.Job) (string, style.Color) {
	if r.TracksFailed+r.TracksGivenUp+r.TracksMissing > 0 {
		col := adaptiveInk.Bad
		if r.TracksFailed+r.TracksGivenUp == 0 {
			col = adaptiveInk.Warn
		}
		return a.texts.recordNote.of(recordNoteKey{r.TracksFailed, r.TracksGivenUp, r.TracksMissing, 0}, func(n recordNoteKey) string {
			var parts []string
			if n.failed > 0 {
				parts = append(parts, locales.RecordFailedCount(n.failed))
			}
			if n.givenUp > 0 {
				parts = append(parts, locales.RecordGivenUpCount(n.givenUp))
			}
			if n.missing > 0 {
				parts = append(parts, locales.RecordMissingCount(n.missing))
			}
			return strings.Join(parts, " · ")
		}), col
	}
	if last != nil && last.Status == domain.JobCompleted {
		return a.jobQualityText(last), adaptiveInk.Muted
	}
	return "", adaptiveInk.Muted
}

// rowSubFn is a row's reactive second line, after its region's tag when the
// accounts span regions.
func (a *App) rowSubFn(sub, region func() string) {
	ui.Row().Style(style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
		ui.DynamicOn(region, func(reg string) {
			if reg != "" {
				regionTag(reg)
			}
		})
		ui.Text(sub).Style(uikit.StRowSub, style.TextColor(adaptiveInk.Muted), style.Shrink(1))
	})
}

// regionTag is a storefront as a small tag, as an audio fact's.
func regionTag(region string) {
	el, ink := uikit.TagBox(0, adaptiveInk.Muted)
	el.Style(style.Height(15), style.Padding(0, 5, 0, 5))
	el.Children(func() {
		uikit.Mono(region, 9.5).Style(style.FontWeight(650), style.TextColor(ink))
	})
}

// region is the tag of storefront sf, "" for the default account's, while
// the accounts span two regions or more; "" with one, where every row
// would say the same.
func (a *App) region(sf string) string {
	regions := a.Store.SearchRegions()
	if len(regions) < 2 {
		return ""
	}
	if sf == "" {
		sf = regions[0]
	}
	return a.texts.region.of(sf, strings.ToUpper)
}

func (a *App) recordRegion(r *store.Record) string { return a.region(r.Storefront) }

// recordName is a record's name, or its id while it was never read.
func recordName(r store.Record) string {
	if r.Name != "" {
		if r.Ref.Kind == domain.ResourceAlbum {
			_, name := store.AlbumKind(r.Name)
			return name
		}
		return r.Name
	}
	return locales.RecordNotReadYetID(r.Ref.ID)
}

// recordPill is a record's state: in the queue wins, then paused, then
// gone from Apple, then failed tracks, then how much is downloaded.
func (a *App) recordPill(r store.Record) {
	switch {
	case r.ActiveJobID != "":
		uikit.Pill(pillRun, icDown, locales.TileInQueue())
	case r.Paused && r.State != domain.RecordComplete:
		uikit.Pill(pillWait, icPause, locales.TilePaused())
	case r.Catalog == domain.CatalogGone:
		uikit.Pill(pillWarn, icWarn, locales.RecordStatusGoneFromApple())
	case r.Catalog == domain.CatalogNotInStorefront:
		uikit.Pill(pillWarn, icWarn, locales.RecordStatusNotInRegion())
	case r.TracksFailed+r.TracksGivenUp > 0:
		uikit.Pill(pillBad, icCross, locales.QueueStatusFailed())
	case r.TracksMissing > 0:
		uikit.Pill(pillWarn, icWarn, locales.RecordStatusMissing())
	case r.State == domain.RecordComplete:
		uikit.Pill(pillOK, icCheck, locales.QueueStatusDone())
	case r.State == domain.RecordPartial:
		uikit.Pill(pillWait, nil, a.texts.rowCount.of(rowCountKey{total: r.TracksWanted, done: r.TracksDone, percent: -1}, func(n rowCountKey) string {
			return locales.SidebarTracksProgress(n.done, n.total)
		}))
	case !r.ResolvedAt:
		uikit.Pill(pillWait, icClock, locales.RecordStatusNotReadYet())
	default:
		uikit.Pill(pillWait, nil, locales.RecordStatusNotDownloaded())
	}
}

// recordHit is an album record as the hit its page opens from.
func recordHit(r store.Record) client.SearchHit {
	c := r.Artwork.Colors
	typ := "album"
	switch r.Ref.Kind {
	case domain.ResourcePlaylist:
		typ = "playlist"
	case domain.ResourceMusicVideo:
		typ = "music-video"
	}
	var link string
	if r.Storefront != "" {
		link = r.Link()
	}
	return client.SearchHit{Type: typ, ID: r.Ref.ID, URL: link, Name: r.Name, ArtistName: r.By,
		ArtistID: cmp.Or(r.ArtistID, ampapi.ArtistIDFromURL(r.ArtistURL)), ArtworkURL: r.Artwork.URL,
		ArtworkBgColor: c.Bg, ArtworkTextColor1: c.Text1, ArtworkTextColor2: c.Text2, ArtworkTextColor3: c.Text3, ArtworkTextColor4: c.Text4,
		DurationMS: r.DurationMS, TrackCount: r.TrackCount(), Resource: r.Mark()}
}

// showDetails uniformly opens the job detail page for any queue row (running,
// queued, paused, completed, failed, or unresolved) across albums, playlists,
// music videos, and stations. from names the cover the page flies from.
func (a *App) showDetails(r *store.Record, j *store.Job, from string) {
	a.openRowSeq++
	seq := a.openRowSeq
	screen := a.Screen
	var rec store.Record
	open := func(found *store.Job) {
		if found == nil || seq != a.openRowSeq || screen != a.Screen {
			return
		}
		if !found.RecordOnly && rec.Ref.Kind == domain.ResourceMusicVideo {
			if f := rec.VideoFile; f != nil && f.LastJobID == found.ID {
				found.VideoFile = f
			}
		}
		a.openingFrom(from)
		a.OpenJob(found.ID)
		a.Sync()
	}
	if j != nil {
		a.Store.LoadRun(j.ID, open)
	} else if r != nil {
		rec = *r
		a.Store.LoadRecordRun(&rec, open)
	}
}

// rowRecord is the record of j, a record's run, as the queue last read it,
// or as j names it; nil for a station's run.
func (a *App) rowRecord(j *store.Job) *store.Record {
	if j.ResourceID == "" {
		return nil
	}
	ref := domain.ResourceRef{Kind: j.ResourceKind, ID: j.ResourceID}
	if r := a.Store.Queue.Find(ref); r != nil {
		return r
	}
	r := &store.Record{Ref: ref, Name: j.Title, By: j.By(), Storefront: j.Storefront, ResolvedAt: j.TotalItems > 0, ActiveJobID: j.ID}
	r.Artwork.URL = j.ArtworkURL
	if m := a.Store.RecordMark(ref.Kind, ref.ID); m != nil {
		r.Rollup = domain.Rollup{State: m.State, TracksDone: m.TracksDone, TracksWanted: m.TracksWanted}
		r.Paused, r.WithheldCount, r.WantedAll = m.Paused, m.WithheldCount, m.WantedAll
	}
	return r
}

// rowMenu is what can be done with a row in its state: a record r, with
// its run j when one is under way, or a station's run j.
func (a *App) rowMenu(m *ui.Menu, r *store.Record, j *store.Job) {
	s := a.Store
	from := ""
	switch {
	case j != nil:
		from = "row:" + j.ID
	case r != nil:
		from = a.recordFrom(r.Ref)
	}
	if r != nil && j == nil {
		j = s.LiveRun(r)
	}
	live := j != nil && !j.Status.IsTerminal()
	if r != nil || j != nil {
		m.Item(locales.RecordMenuShowDetails()).OnClick(func() {
			a.showDetails(r, j, from)
		})
	}
	if j != nil && j.Status == domain.JobRunning && len(s.RunningJobs()) > 1 {
		if now := s.Now(); now == nil || now.ID != j.ID {
			m.Item(locales.QueueFocusHero()).OnClick(func() {
				s.FocusNow(j.ID)
				a.Sync()
			})
		}
	}
	if j != nil && j.Status == domain.JobQueued {
		if q := s.Queued(); len(q) > 1 {
			at := slices.Index(q, j)
			if at > 0 {
				m.Item(locales.RecordMenuRunNext()).OnClick(func() {
					s.MoveJob(j.ID, 0)
					a.Sync()
				})
			}
			if at >= 0 && at < len(q)-1 {
				lastIdx := len(q) - 1
				m.Item(locales.RecordMenuRunLast()).OnClick(func() {
					s.MoveJob(j.ID, lastIdx)
					a.Sync()
				})
			}
		}
	}
	name := ""
	if r != nil {
		name = recordName(*r)
	}
	paused := r != nil && r.Paused && r.State != domain.RecordComplete
	switch {
	case live && r != nil:
		m.Item(locales.ActionPause()).OnClick(func() {
			s.Pause(r.Ref)
			a.Sync()
		})
	case live:
		m.Item(locales.ActionCancel()).OnClick(func() {
			s.Cancel(j.ID)
			a.Sync()
		})
	case paused:
		m.Item(locales.ActionResume()).OnClick(func() {
			s.Resume(r.Ref)
			a.Sync()
		})
	case r != nil && failedOf(r):
		m.Item(locales.ActionRetry()).OnClick(func() {
			s.DownloadRecordNow(r.Ref, name)
			a.Sync()
		})
	case r != nil && r.State != domain.RecordComplete:
		m.Item(locales.ActionDownload()).OnClick(func() {
			s.DownloadRecord(r.Ref, name)
			a.Sync()
		})
	case r == nil && j != nil && (j.Status == domain.JobFailed || j.Status == domain.JobCancelled):
		m.Item(locales.ActionRetry()).OnClick(func() {
			s.Retry(j.ID)
			a.Sync()
		})
	}
	if r != nil && !live && r.TracksDone > 0 {
		// A row synthesized from a historical run retains its terminal job ID.
		if (r.ActiveJobID == "" || j != nil && r.ActiveJobID == j.ID) && s.LiveRun(r) == nil &&
			r.Ref.Valid() && r.Ref.Kind != domain.ResourceMusicVideo && a.canOpenCloud() {
			rec := *r
			m.Item(locales.CloudRecord()).OnClick(func() { a.openCloudUploadRecord(rec) })
		}
		if !paused {
			rec := *r
			m.Item(locales.ActionDownloadAgain()).OnClick(func() {
				a.downloadAgainRecord(&rec)
			})
		}
	}
	run := j
	if run == nil && r != nil {
		run = s.LastRun(r.Ref)
	}
	if run != nil {
		if files := a.BrowserFiles; files != nil && files.RetryZip != nil {
			if retry := files.RetryZip(run.ID); retry != nil {
				m.Item(locales.BrowserFilesZip()).OnClick(retry)
			}
		}
		if dir := a.revealDir(run); dir != "" {
			m.Item(revealLabel()).OnClick(func() {
				a.Act.Reveal(dir)
			})
		}
	}
	m.Separator()
	m.Item(locales.ActionCopyLink()).OnClick(func() {
		if r != nil {
			a.Act.CopyText(r.Link())
		} else if j != nil {
			a.Act.CopyText(j.Input)
		}
	})
	switch {
	case r != nil && !live:
		m.Separator()
		m.Item(locales.RecordMenuRemoveFromAMDL()).OnClick(func() {
			rr := *r
			a.removing, a.removeOpen = &rr, true
			a.Sync()
		})
	case r == nil && j != nil && j.Status.IsTerminal():
		m.Separator()
		m.Item(locales.ActionDelete() + "…").OnClick(func() {
			a.askDelete(j)
		})
	}
}

// downloadAgainRecord opens the redownload overwrite confirmation sheet for
// queue record r instead of resetting its files without confirmation.
func (a *App) downloadAgainRecord(r *store.Record) {
	if r == nil {
		return
	}
	hit := recordHit(*r)
	if hit.URL == "" {
		hit.URL = r.Link()
	}
	if p := &a.Store.Search.Album; p.ID == r.Ref.ID && p.Kind() == r.Ref.Kind && p.Status == store.SearchReady && len(p.Album.AudioTraits) > 0 {
		hit.AudioTraits = p.Album.AudioTraits
	}
	a.downloadAgain(hit)
}

// removeDialog confirms a record's removal, which keeps its files.
func (a *App) removeDialog() {
	a.ensureSignals()
	ui.Watch(a.sig.removeOpen.Get, func(open, _ bool) {
		if !open {
			a.removeOpen = false
			a.removing = nil
		}
	})
	a.dialogBase(a.sig.removeOpen, func(_, panel ui.Element) {
		r := a.removing
		if r == nil {
			return
		}
		title := locales.RecordRemoveTitle(clip(recordName(*r), 48))
		panel.Key("remove").Role(ui.RoleAlertDialog).Label(title).Style(a.dialogWidth(440))
		ui.Text(title).Style(style.FontSize(15), style.FontWeight(650), style.MaxLines(2), style.Ellipsis("…"))
		bodyEl := ui.Text(locales.RecordRemoveBody()).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.5))
		panel.DescribedBy(bodyEl)
		ui.Row().Style(style.Gap(8), style.Wrap(true), style.Justify(style.End), style.Padding(6, 0, 0, 0)).Children(func() {
			button(buttonPlain, locales.ActionCancel(), nil).OnClick(func() {
				a.removeOpen = false
				a.removing = nil
				a.Sync()
			})
			button(buttonPrimary, locales.ActionRemove(), nil).Style(style.Background(adaptiveInk.Bad)).OnClick(func() {
				a.Store.RemoveRecord(r.Ref, recordName(*r))
				a.removeOpen = false
				a.removing = nil
				a.Sync()
			})
		})
	})
}

func (a *App) hasMissingFiles() bool {
	_ = a.sig.revQueue.Get()
	_ = a.sig.revRecords.Get()
	_ = a.sig.revJobStatus.Get()
	sum := a.Store.Queue.Summary
	return sum != nil && sum.Albums.Flags[store.FilterMissing]+sum.Playlists.Flags[store.FilterMissing]+sum.MusicVideos.Flags[store.FilterMissing] > 0
}

// missingBar heads Failed while records have files a disk check found
// missing: a button to download them again.
func (a *App) missingBar() {
	s := a.Store
	ui.Show(a.hasMissingFiles, func() {
		button(buttonPlain, locales.RecordDownloadMissing(), icDown).OnClick(func() {
			s.ResetFlagged(store.FilterMissing)
			a.Sync()
		})
	})
}

// ago is how long ago t was, in the largest unit.
func ago(t time.Time) string {
	return locales.FormatAgo(t)
}

// failedAdds are the links the backend could not read into records, at
// the top of Failed, each with Try again and Remove.
func (a *App) failedAdds() {
	s := a.Store
	addsStore := a.failedAddsListStore()
	ui.Column().Style(style.Dynamic(func() style.Attr {
		padX := float32(18)
		if a.isPhone() {
			padX = 16
		}
		return style.Padding(10, padX, 10, padX)
	}), style.Gap(6)).Children(func() {
		ui.Text(func() string {
			_ = a.sig.revQueue.Get()
			return locales.RecordCouldntAddCount(len(s.Queue.Adds))
		}).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(adaptiveInk.Bad))
		ui.ForStore(addsStore, func(p failedAddSnap) int64 { return p.ID }, func(item *ui.Store[failedAddSnap]) {
			id := item.Peek().ID
			sfMemo := item.Select(func(p *failedAddSnap) string { return p.Storefront })
			regionMemo := ui.NewMemo(func() string {
				_ = a.sig.revServer.Get()
				return a.region(sfMemo.Get())
			})
			kindMemo := item.Select(func(p *failedAddSnap) string { return pendingWord(p.Kind) })
			catIDMemo := item.Select(func(p *failedAddSnap) string { return p.CatalogID })
			errMemo := item.Select(func(p *failedAddSnap) string { return p.LastError })
			uikit.InlineBanner(id, bannerBad, style.Wrap(true)).Children(func() {
				ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
						ui.DynamicOn(regionMemo.Get, func(reg string) {
							if reg != "" {
								regionTag(reg)
							}
						})
						ui.Textf("%s %s", kindMemo, catIDMemo).Style(style.FontSize(13), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1))
					})
					ui.Show(func() bool { return errMemo.Get() != "" }, func() {
						ui.Text(errMemo.Get).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"))
					})
				})
				button(buttonPlain, locales.ActionTryAgain(), nil).OnClick(func() {
					s.RetryAdd(id)
					a.Sync()
				})
				button(buttonGhost, locales.ActionRemove(), nil).Label(locales.RecordRemoveAddLabel()).OnClick(func() {
					s.DropAdd(id)
					a.Sync()
				})
			})
		})
	})
}

// queueFailed stands for a tab's list when its first read failed, with a
// retry.
func queueFailed(why string, retry func()) {
	ui.Column().Style(style.Height(260), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
		ui.Icon(icWarn).Style(style.FontSize(26), style.TextColor(adaptiveInk.Bad))
		ui.Text(locales.RecordQueueCouldNotRead()).Style(style.FontSize(15), style.FontWeight(650))
		ui.Text(why).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Muted), style.MaxWidth(420), style.TextAlign(style.Center), style.MaxLines(3), style.Ellipsis("…"))
		button(buttonPlain, locales.ActionTryAgain(), nil).OnClick(func() {
			retry()
		})
	})
}

func pendingWord(k domain.PendingAddKind) string {
	switch k {
	case domain.PendingSong:
		return locales.KindSong()
	case domain.PendingArtist:
		return locales.KindArtist()
	case domain.PendingPlaylist:
		return locales.KindPlaylist()
	}
	return locales.KindAlbum()
}
