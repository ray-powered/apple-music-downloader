package ui

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/SyngUp/amcore-hiro-go/ampapi"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/store"
	playerui "amdl/apps/desktop/internal/ui/player"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
	"amdl/internal/format"
)

func (a *App) videoDuration(r *store.Record, j *store.Job) string {
	if it := playerui.VideoItem(j); it != nil && it.DurationMS > 0 {
		return a.songLength(it.DurationMS)
	}
	if r != nil {
		return a.songLength(r.DurationMS)
	}
	return ""
}

// The selected tier can change during fallback. Advertise only the saved
// slot's label, never the preference, an event message or the file name.
func videoFile(r *store.Record, j *store.Job) domain.VideoFileSpec {
	if j != nil && (j.PreviewOnly || j.Status != domain.JobCompleted) {
		return domain.VideoFileSpec{}
	}
	if r != nil {
		if r.TracksMissing > 0 {
			return domain.VideoFileSpec{}
		}
		if f := r.VideoFile; f != nil && (j == nil || j.RecordOnly || f.LastJobID == j.ID) {
			return *f
		}
	}
	if j != nil && j.VideoFile != nil && (j.RecordOnly || j.VideoFile.LastJobID == j.ID) {
		return *j.VideoFile
	}
	if it := playerui.VideoItem(j); it != nil && it.Finished() {
		return domain.VideoFileSpec{Codec: it.Codec, QualityLabel: it.QualityLabel, FileSize: it.FileSize}
	}
	return domain.VideoFileSpec{}
}

func videoFacts(parts ...string) string {
	out := parts[:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}

func (a *App) videoFileText(r *store.Record, j *store.Job) string {
	file := videoFile(r, j)
	var size string
	if file.FileSize > 0 {
		size = format.Bytes(file.FileSize)
	}
	return videoFacts(file.QualityLabel, a.qualityText(file.Codec, 0, 0, 0), size)
}

// A video in a collection keeps its position and track controls. Leave the
// parent's square art alone when the catalog supplied no independent poster.
func (a *App) embeddedVideoArt(url, parent string) {
	if url == "" || url == parent {
		uikit.MetaText("MV", 11).Style(s.TextColor(adaptiveInk.Muted))
		return
	}
	widgets.Cover{
		ArtTemplate: url, ArtPx: 112, HoldArt: a.holdArt, ArtKey: artKey,
		Size: 56, Wide: true, Color: 1, Radius: radiusInner, Placeholder: adaptiveInk.Wash,
	}.Show().Style(s.NoShrink(true))
}

func (a *App) embeddedVideoPlayable(url, parent, id string, index int, item string, playable func() bool) {
	p := a.Player
	if p == nil || !ampapi.IsCatalogID(id) {
		a.embeddedVideoArt(url, parent)
		return
	}
	entry := item
	play := func() { a.playJob(item) }
	if item == "" {
		entry = playerui.AlbumEntry(a.Store.Search.Album.ID, index)
		play = func() { a.playAlbum(index) }
	}
	canPlay := func() bool {
		return p.CanPlayVideo() && (playable == nil || playable())
	}
	current := func() bool { return p.Current().ID == id && p.Current().Entry == entry }
	playing := func() bool { return current() && p.PlayingSignal.Get() }

	hasArt := url != "" && url != parent
	ui.Box().Style(s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		if hasArt {
			widgets.Cover{
				ArtTemplate: url, ArtPx: 112, HoldArt: a.holdArt, ArtKey: artKey,
				Size: 56, Wide: true, Color: 1, Radius: radiusInner, Placeholder: adaptiveInk.Wash,
			}.Show().Style(s.NoShrink(true))
		} else {
			badge := uikit.MetaText("MV", 11).Style(s.TextColor(adaptiveInk.Muted), s.Width(28), s.TextAlign(s.Center))
			badge.Style(
				s.When(canPlay, s.GroupHover(s.Opacity(0)), s.GroupFocusWithin(s.Opacity(0))),
				s.When(func() bool { return canPlay() && current() }, s.Opacity(0)),
			)
		}
		ui.Show(canPlay, func() {
			label := func() string {
				if playing() {
					return locales.PlayerPause()
				}
				return locales.PlayerPlay()
			}
			b := ui.ButtonBase().Key("play-mv-"+id).Label(label).OnClick(func() {
				if current() {
					p.Toggle()
				} else {
					play()
				}
			}).Style(
				s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
				s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
				s.Radius(radiusInner), s.Opacity(0),
				s.GroupHover(s.Opacity(1)), s.GroupFocusWithin(s.Opacity(1)),
				s.When(current, s.Opacity(1)),
			)
			if hasArt {
				b.Style(s.Background(s.RGBA(0, 0, 0, .52)), s.Hover(s.Background(s.RGBA(0, 0, 0, .64))))
			}
			b.Children(func() {
				icCol := func() s.Color {
					if hasArt {
						return s.RGB(255, 255, 255)
					}
					if current() {
						return adaptiveInk.Accent
					}
					return adaptiveInk.Fg
				}
				ui.Icon(func() *ui.SVG {
					if playing() {
						return icPlayerPause
					}
					return icPlayerPlay
				}).Style(s.FontSize(14), s.TextColor(icCol))
			})
		})
	})
}

func (a *App) playVideoHit(h client.SearchHit) {
	if a.Player == nil || !ampapi.IsCatalogID(h.ID) {
		return
	}
	t := listening.Track{
		ID: h.ID, Title: h.Name, Artist: h.ArtistName, ArtistID: h.ArtistID, ArtistCredits: uikit.AmpCredits(h.ArtistCredits), Album: h.AlbumName,
		Cover: h.ArtworkURL, Background: h.ArtworkBgColor,
		Storefront: uikit.FirstNonEmptyStr(store.LinkStorefront(h.URL), a.Store.SearchRegion()),
		Duration:   time.Duration(h.DurationMS) * time.Millisecond,
		IsVideo:    true,
	}
	t.AlbumID = playerui.SongAlbumID(h.AlbumID, h.ID, h.URL)
	a.Player.PlayQueue([]listening.Track{t}, 0)
	a.Player.Expanded.Set(true)
}

func (a *App) videoPreviewAccount(j *store.Job) string {
	if j == nil || !j.PreviewOnly {
		return ""
	}
	acct := strings.TrimSpace(j.PreviewAccount)
	if acct == "" || a.Store == nil {
		return acct
	}
	if j.PreviewDBEpoch != 0 && j.PreviewDBEpoch != a.Store.DBEpoch() {
		return ""
	}
	if !a.Store.AccountUsable(acct) {
		return ""
	}
	return acct
}

func (a *App) openVideoPreviewFor(h client.SearchHit, account string) {
	a.openVideoPreviewFrom(h, account, Route{})
}

func (a *App) openVideoPreviewFrom(h client.SearchHit, account string, back Route) {
	if h.ID == "" || a.SetupBlocksNavigation() {
		return
	}
	origin := a.leaveRoute(false)
	prevScreen := a.Screen

	j := a.Store.OpenVideoPreviewFor(h, account)
	if j == nil {
		return
	}
	a.openedByJob = true
	a.albumCatalogOnly = false
	a.fromLibraryAlbum = false
	a.fly.next = ""
	a.Store.CloseAlbum()
	newKey := a.pageIdentityKey(domain.ResourceRef{}, j.ID)
	a.openPage(domain.ResourceRef{}, j.ID)
	a.Store.OpenDetail(j.ID)
	recordOrigin := prevScreen != ScreenSetup && (prevScreen != ScreenAlbum || (origin.pageKey != "" && origin.pageKey != newKey))
	if back.Kind != "" {
		a.clearNavStack()
		recordOrigin = true
		origin = navEntry{kind: navEntryScreen, screen: ScreenHome}
		switch back.Kind {
		case RouteLibrary:
			origin.screen = ScreenLibrary
		case RouteQueue:
			origin.screen = ScreenQueue
		case RouteRecognize:
			origin.screen = ScreenRecognize
		case RouteArtist:
			if back.ID != "" {
				origin = navEntry{kind: navEntryArtist, screen: ScreenHome, storefront: back.Storefront,
					hit: client.SearchHit{ID: back.ID, Type: "artist"}, include: back.Include, dbEpoch: a.Store.DBEpoch()}
			}
		}
	}
	a.pushWithOrigin(ScreenAlbum, origin, recordOrigin)
}

func (a *App) playVideoJob(j *store.Job) {
	if a.Player == nil || j == nil {
		return
	}
	vidID := j.ResourceID
	var dur time.Duration
	var itemID string
	if it := playerui.VideoItem(j); it != nil {
		if vidID == "" {
			vidID = it.AdamID
		}
		if it.DurationMS > 0 {
			dur = time.Duration(it.DurationMS) * time.Millisecond
		}
		itemID = it.ID
	}
	if !ampapi.IsCatalogID(vidID) {
		return
	}
	if dur == 0 {
		if r := a.videoRecord(j); r != nil && r.DurationMS > 0 {
			dur = time.Duration(r.DurationMS) * time.Millisecond
		}
	}
	artistID := ampapi.ArtistIDFromURL(j.ArtistURL)
	artistURL := j.ArtistURL
	if artistID == "" {
		if r := a.videoRecord(j); r != nil {
			artistID = uikit.FirstNonEmptyStr(r.ArtistID, ampapi.ArtistIDFromURL(r.ArtistURL))
			artistURL = uikit.FirstNonEmptyStr(artistURL, r.ArtistURL)
		}
	}
	acct := a.videoPreviewAccount(j)
	t := listening.Track{
		Entry:      itemID,
		ID:         vidID,
		Title:      j.Name(),
		Artist:     j.By(),
		ArtistID:   artistID,
		Cover:      j.ArtworkURL,
		Background: j.ArtworkBgColor,
		Account:    acct,
		Storefront: uikit.FirstNonEmptyStr(j.Storefront, a.Store.PlaybackStorefront(j.Input, acct), store.LinkStorefront(j.Input), store.LinkStorefront(artistURL), a.Store.SearchRegion()),
		Duration:   dur,
		Origin:     playerui.JobOrigin(j),
		IsVideo:    true,
	}
	a.Player.PlayQueue([]listening.Track{t}, 0)
	a.Player.Expanded.Set(true)
}

// videoPosterPlayButton renders the independent play/pause button anchored at
// the bottom-left of a 16:9 MV poster (always visible on the standalone detail
// hero; hover/active reveal on search and library grid tiles).
func (a *App) videoPosterPlayButton(id string, hero bool, play func()) {
	p := a.Player
	if p == nil || !ampapi.IsCatalogID(id) {
		return
	}
	canPlay := func() bool {
		if !p.CanPlayVideo() {
			return false
		}
		if hero {
			_ = a.sig.fly.Get()
			if a.fly.moving {
				return false
			}
		}
		return true
	}
	current := func() bool { return p.Current().ID == id && p.Current().IsVideo }
	playing := func() bool { return current() && p.PlayingSignal.Get() }
	size, inset, iconSize := float32(34), float32(10), float32(15)
	if hero {
		size, inset, iconSize = 42, 14, 18
	}
	ui.Show(canPlay, func() {
		label := func() string {
			if playing() {
				return locales.PlayerPause()
			}
			return locales.PlayerPlay()
		}
		b := ui.ButtonBase().Key("video-play-"+id).Label(label).OnClick(func() {
			if current() {
				p.Toggle()
			} else {
				play()
			}
		}).Style(
			s.Position(s.Absolute), s.Left(inset), s.Bottom(inset),
			s.Width(size), s.Height(size), s.Radius(size/2),
			s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
			s.Background(s.RGBA(12, 14, 20, .78)),
			s.Hover(s.Background(s.RGBA(12, 14, 20, .92))),
			s.Pressed(s.Scale(.90)),
			s.BorderWidth(1), s.BorderColor(s.RGB(255, 255, 255).Alpha(.18)),
			s.Shadow(s.BoxShadow{X: 0, Y: 6, Blur: 16, Spread: -2, Color: s.RGBA(0, 0, 0, .45)}),
			ui.Animate(playerui.DeckTouch),
		)
		if !hero {
			b.TabStop(false)
			b.Style(s.Opacity(0), s.GroupHover(s.Opacity(1)), s.GroupFocusWithin(s.Opacity(1)), s.When(a.isTouch, s.Opacity(1)), s.When(current, s.Opacity(1)))
		}
		b.Children(func() {
			ui.Icon(func() *ui.SVG {
				if playing() {
					return icPlayerPause
				}
				return icPlayerPlay
			}).Style(s.FontSize(iconSize), s.TextColor(s.RGB(255, 255, 255)))
		})
	})
}

func (a *App) videoJobHit(j *store.Job) client.SearchHit {
	if !j.IsMusicVideo() {
		return client.SearchHit{}
	}
	id := j.ResourceID
	var dur int
	if it := playerui.VideoItem(j); it != nil {
		id = cmp.Or(id, it.AdamID)
		dur = it.DurationMS
	}
	url := a.pageURL(nil, j)
	if url == "" && id != "" {
		sf := cmp.Or(j.Storefront, a.Store.SearchRegion(), "us")
		url = fmt.Sprintf("https://music.apple.com/%s/music-video/%s", sf, id)
	}
	return client.SearchHit{
		ID:             id,
		Type:           "music-video",
		Name:           j.Name(),
		ArtistName:     j.By(),
		ArtworkURL:     j.ArtworkURL,
		ArtworkBgColor: j.ArtworkBgColor,
		URL:            url,
		DurationMS:     dur,
	}
}

func (a *App) videoPreviewHit(j *store.Job) client.SearchHit {
	if !j.IsMusicVideo() {
		return client.SearchHit{}
	}
	id := j.ResourceID
	var dur int
	var albumName string
	if it := playerui.VideoItem(j); it != nil {
		id = cmp.Or(id, it.AdamID)
		dur = it.DurationMS
		albumName = it.Album
	}
	link := a.pageURL(nil, j)
	if link == "" && id != "" {
		sf := cmp.Or(j.Storefront, a.Store.PlaybackStorefront("", a.videoPreviewAccount(j)), a.Store.SearchRegion(), "us")
		link = fmt.Sprintf("https://music.apple.com/%s/music-video/%s", sf, id)
	}
	return client.SearchHit{
		ID:                id,
		Type:              "music-video",
		Name:              j.Title,
		ArtistName:        j.ArtistName,
		ArtistID:          ampapi.ArtistIDFromURL(j.ArtistURL),
		AlbumName:         albumName,
		ArtworkURL:        j.ArtworkURL,
		ArtworkBgColor:    j.ArtworkBgColor,
		ArtworkTextColor1: j.ArtworkTextColor1,
		ArtworkTextColor2: j.ArtworkTextColor2,
		ArtworkTextColor3: j.ArtworkTextColor3,
		ArtworkTextColor4: j.ArtworkTextColor4,
		ReleaseDate:       j.ReleaseDate,
		Genre:             j.Genre,
		URL:               link,
		DurationMS:        dur,
	}
}

func videoStage(j *store.Job) string {
	if j.Status == domain.JobQueued {
		return locales.QueueStatusQueued()
	}
	if it := playerui.VideoItem(j); it != nil {
		switch it.Status {
		case domain.ItemDownloading:
			return locales.QueueStatusDownloading()
		case domain.ItemDecrypting:
			return locales.QueueStatusDecrypting()
		default:
			return trackStateDisplay(it).text
		}
	}
	return locales.QueueStatusResolving()
}

func (a *App) videoRecord(j *store.Job) *store.Record {
	if !j.IsMusicVideo() || j.ResourceID == "" {
		return nil
	}
	ref := domain.ResourceRef{Kind: domain.ResourceMusicVideo, ID: j.ResourceID}
	_ = a.recordRev(ref)
	_ = a.sig.revQueue.Get()
	return a.Store.Queue.Find(ref)
}

// Keep the progress column at the same width in history and in the live
// queue. A single saved file needs neither a full green bar nor a 1/1 count.
func (a *App) videoRecordFacts(record func() *store.Record, compact func() bool) {
	ui.Row().Style(s.Width(220), s.Align(s.Center)).Children(func() {
		metaTextFn(func() string {
			r := record()
			_ = a.recordRev(r.Ref)
			if r.TracksMissing > 0 {
				return locales.RecordStatusMissing()
			}
			last := a.Store.LastRun(r.Ref)
			if last != nil {
				_ = a.jobRev(last.ID)
			}
			if r.Failed() {
				if last != nil && last.Error != "" {
					return store.FriendlyDownloadError(last.Error)
				}
				return locales.QueueStatusFailed()
			}
			if r.State == domain.RecordComplete {
				if r.VideoFile != nil {
					return a.videoFileText(r, nil)
				}
				return a.videoFileText(r, last)
			}
			if compact() && r.Paused {
				return locales.TilePaused()
			}
			return ""
		}, 12).Style(s.TextColor(adaptiveInk.Muted), s.MinWidth(0), s.Shrink(1), s.SingleLine(true), s.Ellipsis("…"))
	})
}
