package ui

import (
	"strings"
	"time"

	"github.com/SyngUp/amcore-hiro-go/ampapi"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

// Library buttons start playback, never control the current session. Only
// keyboard focus should keep them visible once the pointer leaves on desktop;
// touch screens keep them subtly visible so playback stays discoverable.
func (a *App) libraryPlayButton(label string) ui.Element {
	return ui.ButtonBase().Key("library-play").Label(label).Style(
		s.Position(s.Absolute), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			if a.isTouch() {
				return s.Opacity(.88)
			}
			return s.Of(s.Opacity(0), s.GroupHover(s.Opacity(1)), s.FocusVisible(s.Opacity(1)))
		}),
		ui.Animate(&ui.Transition{Animation: uikit.CtxSlowed(ui.Current(), ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}), Opacity: true}),
	)
}

func appleSongPlayableID(it domain.AppleLibraryItem) string {
	if it.CatalogID != "" {
		return it.CatalogID
	}
	if it.Uploaded && ampapi.IsLibrarySongID(it.ID) {
		return it.ID
	}
	return ""
}

func appleSongHit(it domain.AppleLibraryItem) client.SearchHit {
	return client.SearchHit{
		Type: "song", ID: appleSongPlayableID(it), Name: it.Name, URL: it.URL, Resource: it.Resource,
		ArtistName: it.ArtistName, AlbumName: it.AlbumName, ArtworkURL: it.ArtworkURL, DurationMS: it.DurationMS,
	}
}

func appleSongEntry(account string, it domain.AppleLibraryItem) string {
	id := uikit.FirstNonEmptyStr(it.ID, it.CatalogID)
	if id == "" {
		return ""
	}
	return "apple-song:" + account + ":" + id
}

func (a *App) appleFilterQuery() string {
	return strings.TrimSpace(a.lib.currentFilter(false))
}

func (a *App) appleSongTrack(it domain.AppleLibraryItem, account string) listening.Track {
	h := appleSongHit(it)
	t := listening.Track{
		Entry:      appleSongEntry(account, it),
		ID:         h.ID,
		Title:      h.Name,
		Artist:     h.ArtistName,
		Album:      h.AlbumName,
		Cover:      h.ArtworkURL,
		Account:    account,
		Storefront: uikit.FirstNonEmptyStr(a.Store.PlaybackStorefront(h.URL, account), a.Store.SearchRegion()),
		Duration:   time.Duration(h.DurationMS) * time.Millisecond,
	}
	t.AlbumID = songAlbumID(h.AlbumID, h.ID, h.URL)
	return t
}

func (a *App) appleSongQueue(selected domain.AppleLibraryItem) ([]listening.Track, int) {
	if a.Player == nil || !a.Player.Enabled() {
		return nil, -1
	}
	account := a.appleLibraryAccount()
	items := filterAppleItems(a.Store.Library.Apple.Items, a.appleFilterQuery())
	q := make([]listening.Track, 0, len(items))
	start := -1
	selEntry := appleSongEntry(account, selected)
	for _, it := range items {
		if !a.canPlaySong(appleSongHit(it)) {
			continue
		}
		if start < 0 && appleSongEntry(account, it) == selEntry {
			start = len(q)
		}
		q = append(q, a.appleSongTrack(it, account))
	}
	if start < 0 && a.canPlaySong(appleSongHit(selected)) {
		return []listening.Track{a.appleSongTrack(selected, account)}, 0
	}
	return q, start
}

func (a *App) playAppleLibrarySong(selected domain.AppleLibraryItem) {
	if a.Player == nil {
		return
	}
	q, idx := a.appleSongQueue(selected)
	a.Player.play(q, idx)
}

func (a *App) appleSongCurrent(it domain.AppleLibraryItem) bool {
	playID := appleSongPlayableID(it)
	if a.Player == nil || !a.Player.Enabled() || playID == "" {
		return false
	}
	cur := a.Player.Current()
	if cur.ID == "" || cur.ID != playID {
		return false
	}
	entry := appleSongEntry(a.appleLibraryAccount(), it)
	return entry == "" || cur.Entry == "" || cur.Entry == entry
}

func (a *App) appleSongPlay(item func() domain.AppleLibraryItem) {
	if a.Player == nil {
		return
	}
	ui.DynamicOn(item, func(it domain.AppleLibraryItem) {
		h := appleSongHit(it)
		ui.Show(func() bool { return a.canPlaySong(h) }, func() {
			a.libraryPlayButton(locales.PlayerPlay()).Description(h.Name).OnClick(func() {
				a.playAppleLibrarySong(it)
			}).Style(
				s.Left(0), s.Top(0), s.Width(s.Fill), s.Height(s.Fill), s.Radius(radiusInner),
				s.Background(s.RGBA(0, 0, 0, .35)),
			).Children(func() {
				ui.Icon(icPlayerPlay).Style(s.FontSize(17), s.TextColor(deckWhite))
			})
		})
	})
}

func (a *App) playAppleLibraryVideo(it domain.AppleLibraryItem) {
	if a.Player == nil || !a.Player.CanPlayVideo() || !ampapi.IsCatalogID(it.CatalogID) {
		return
	}
	account := a.appleLibraryAccount()
	t := listening.Track{
		ID:         it.CatalogID,
		Title:      it.Name,
		Artist:     it.ArtistName,
		Album:      it.AlbumName,
		Cover:      it.ArtworkURL,
		Account:    account,
		Storefront: uikit.FirstNonEmptyStr(a.Store.PlaybackStorefront(it.URL, account), a.Store.SearchRegion()),
		Duration:   time.Duration(it.DurationMS) * time.Millisecond,
		IsVideo:    true,
	}
	t.AlbumID = songAlbumID("", it.CatalogID, it.URL)
	a.Player.play([]listening.Track{t}, 0)
	a.Player.expanded.Set(true)
}

func (a *App) appleTilePlay(kind string, item func() domain.AppleLibraryItem) {
	p := a.Player
	if p == nil {
		return
	}
	ui.Show(func() bool {
		it := item()
		if kind == "music-videos" {
			return p.CanPlayVideo() && ampapi.IsCatalogID(it.CatalogID)
		}
		if !p.Enabled() {
			return false
		}
		return kind == "albums" && (ampapi.IsCatalogID(it.CatalogID) || (ampapi.IsLibraryAlbumID(it.ID) && it.TrackCount > 0)) || kind == "playlists" && it.ID != ""
	}, func() {
		label := locales.PlayerPlayAll()
		if kind == "music-videos" {
			label = locales.PlayerPlay()
		}
		b := a.libraryPlayButton(label).Description(func() string {
			name, _ := appleTileMeta(kind, item())
			return name
		}).
			Style(s.Left(8), s.Bottom(8), s.Width(tileControlSize), s.Height(tileControlSize), s.Radius(radiusFull))
		b.OnClick(func() {
			it := item()
			if kind == "music-videos" {
				a.playAppleLibraryVideo(it)
				return
			}
			if p.Enabled() {
				a.playApplePage(a.applePage(kind, it))
			}
		})
		markLook{glass: true, interactive: true}.style(b)
		b.Children(func() {
			ui.Icon(icPlayerPlay).Style(s.FontSize(16), s.TextColor(adaptiveInk.Fg))
		})
	})
}

func (p *Playback) cancelPage() {
	p.resumePage = nil
	p.cancelRead()
}

func (p *Playback) cancelRead() {
	if p.cancelPlayRead != nil {
		p.cancelPlayRead()
		p.cancelPlayRead = nil
	}
}

func (a *App) playApplePage(h client.SearchHit, from store.PageSource) {
	p := a.Player
	st := p.State.Peek()
	// Interrupt the old output and unlock browser audio on the gesture
	// stack. The collection is display-only: never pass its ID as a song.
	if p.PreparePage != nil {
		volume, err := p.PreparePage()
		if err != nil {
			p.Clear()
			a.Store.PlaybackError(err.Error())
			a.SyncStore()
			return
		}
		st.Volume = volume
	}
	preview := listening.Track{Title: hitName(h), Artist: h.ArtistName, Cover: h.ArtworkURL, Background: h.ArtworkBgColor, Account: from.Account}
	p.ClearSwitchingStream()
	p.Begin([]listening.Track{preview}, listening.Start{Volume: st.Volume, Repeat: st.Repeat, Shuffle: st.Shuffle})
	account := a.Store.Library.AppleAccount
	p.resumePage = func() {
		if p.Enabled() && account == a.Store.Library.AppleAccount {
			a.playApplePage(h, from)
		} else {
			p.Clear()
		}
	}
	p.cancelPlayRead = a.Store.ReadPlaybackPage(h, from, func(page *store.AlbumPage, err error) {
		if !p.Enabled() || account != a.Store.Library.AppleAccount {
			p.Clear()
			return
		}
		if err != nil {
			p.Clear()
			a.Store.PlaybackError(err.Error())
			return
		}
		// The open detail job can belong to a different collection. Start at
		// the first playable entry after filtering, not necessarily track 1.
		q, _ := a.pageQueue(page, 0, nil)
		if len(q) == 0 {
			p.Clear()
			a.Store.PlaybackError(locales.PlayerNoPlayableSongs())
			return
		}
		p.playAll(q, 0)
	})
	if p.cancelPlayRead == nil {
		p.Clear()
		a.SyncStore()
	}
}
