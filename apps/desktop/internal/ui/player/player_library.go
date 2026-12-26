package player

import (
	"time"

	"github.com/SyngUp/amcore-hiro-go/ampapi"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/store"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

// Library buttons start playback, never control the current session. Only
// keyboard focus should keep them visible once the pointer leaves on desktop;
// touch screens keep them subtly visible so playback stays discoverable.
func (a View) libraryPlayButton(label string) ui.Element {
	return ui.ButtonBase().Key("library-play").Label(label).Style(
		s.Position(s.Absolute), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			if a.IsTouch() {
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

func AppleSongHit(it domain.AppleLibraryItem) client.SearchHit {
	return client.SearchHit{
		Type: "song", ID: appleSongPlayableID(it), Name: it.Name, URL: it.URL, Resource: it.Resource,
		ArtistName: it.ArtistName, AlbumName: it.AlbumName, ArtworkURL: it.ArtworkURL, DurationMS: it.DurationMS,
	}
}

func AppleSongEntry(account string, it domain.AppleLibraryItem) string {
	id := uikit.FirstNonEmptyStr(it.ID, it.CatalogID)
	if id == "" {
		return ""
	}
	return "apple-song:" + account + ":" + id
}

func (a View) appleSongTrack(it domain.AppleLibraryItem, account string) listening.Track {
	h := AppleSongHit(it)
	t := listening.Track{
		Entry:      AppleSongEntry(account, it),
		ID:         h.ID,
		Title:      h.Name,
		Artist:     h.ArtistName,
		Album:      h.AlbumName,
		Cover:      h.ArtworkURL,
		Account:    account,
		Storefront: uikit.FirstNonEmptyStr(a.Store().PlaybackStorefront(h.URL, account), a.Store().SearchRegion()),
		Duration:   time.Duration(h.DurationMS) * time.Millisecond,
	}
	t.AlbumID = SongAlbumID(h.AlbumID, h.ID, h.URL)
	return t
}

func (a View) AppleSongQueue(selected domain.AppleLibraryItem) ([]listening.Track, int) {
	if a.Player() == nil || !a.Player().Enabled() {
		return nil, -1
	}
	account := a.AppleLibraryAccount()
	items := a.FilterAppleItems(a.Store().Library.Apple.Items, a.AppleFilterQuery())
	q := make([]listening.Track, 0, len(items))
	start := -1
	selEntry := AppleSongEntry(account, selected)
	for _, it := range items {
		if !a.CanPlaySong(AppleSongHit(it)) {
			continue
		}
		if start < 0 && AppleSongEntry(account, it) == selEntry {
			start = len(q)
		}
		q = append(q, a.appleSongTrack(it, account))
	}
	if start < 0 && a.CanPlaySong(AppleSongHit(selected)) {
		return []listening.Track{a.appleSongTrack(selected, account)}, 0
	}
	return q, start
}

func (a View) PlayAppleLibrarySong(selected domain.AppleLibraryItem) {
	if a.Player() == nil {
		return
	}
	q, idx := a.AppleSongQueue(selected)
	a.Player().PlayQueue(q, idx)
}

func (a View) AppleSongCurrent(it domain.AppleLibraryItem) bool {
	playID := appleSongPlayableID(it)
	if a.Player() == nil || !a.Player().Enabled() || playID == "" {
		return false
	}
	cur := a.Player().Current()
	if cur.ID == "" || cur.ID != playID {
		return false
	}
	entry := AppleSongEntry(a.AppleLibraryAccount(), it)
	return entry == "" || cur.Entry == "" || cur.Entry == entry
}

func (a View) AppleSongPlay(item func() domain.AppleLibraryItem) {
	if a.Player() == nil {
		return
	}
	ui.DynamicOn(item, func(it domain.AppleLibraryItem) {
		h := AppleSongHit(it)
		ui.Show(func() bool { return a.CanPlaySong(h) }, func() {
			a.libraryPlayButton(locales.PlayerPlay()).Description(h.Name).OnClick(func() {
				a.PlayAppleLibrarySong(it)
			}).Style(
				s.Left(0), s.Top(0), s.Width(s.Fill), s.Height(s.Fill), s.Radius(uitheme.RadiusInner),
				s.Background(s.RGBA(0, 0, 0, .35)),
			).Children(func() {
				ui.Icon(uitheme.IcPlayerPlay).Style(s.FontSize(17), s.TextColor(DeckWhite))
			})
		})
	})
}

func (a View) PlayAppleLibraryVideo(it domain.AppleLibraryItem) {
	if a.Player() == nil || !a.Player().CanPlayVideo() || !ampapi.IsCatalogID(it.CatalogID) {
		return
	}
	account := a.AppleLibraryAccount()
	t := listening.Track{
		ID:         it.CatalogID,
		Title:      it.Name,
		Artist:     it.ArtistName,
		Album:      it.AlbumName,
		Cover:      it.ArtworkURL,
		Account:    account,
		Storefront: uikit.FirstNonEmptyStr(a.Store().PlaybackStorefront(it.URL, account), a.Store().SearchRegion()),
		Duration:   time.Duration(it.DurationMS) * time.Millisecond,
		IsVideo:    true,
	}
	t.AlbumID = SongAlbumID("", it.CatalogID, it.URL)
	a.Player().PlayQueue([]listening.Track{t}, 0)
	a.Player().Expanded.Set(true)
}

func (a View) AppleTilePlay(kind string, item func() domain.AppleLibraryItem) {
	p := a.Player()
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
			name, _ := a.AppleTileMeta(kind, item())
			return name
		}).
			Style(s.Left(8), s.Bottom(8), s.Width(uikit.TileControlSize), s.Height(uikit.TileControlSize), s.Radius(uitheme.RadiusFull))
		b.OnClick(func() {
			it := item()
			if kind == "music-videos" {
				a.PlayAppleLibraryVideo(it)
				return
			}
			if p.Enabled() {
				a.PlayApplePage(a.ApplePage(kind, it))
			}
		})
		a.StyleLibraryPlayTile(b)
		b.Children(func() {
			ui.Icon(uitheme.IcPlayerPlay).Style(s.FontSize(16), s.TextColor(uitheme.AdaptiveInk.Fg))
		})
	})
}

func (p *Playback) cancelPage() {
	p.ResumePage = nil
	p.cancelRead()
}

func (p *Playback) cancelRead() {
	if p.CancelPlayRead != nil {
		p.CancelPlayRead()
		p.CancelPlayRead = nil
	}
}

func (a View) PlayApplePage(h client.SearchHit, from store.PageSource) {
	p := a.Player()
	st := p.State.Peek()
	// Interrupt the old output and unlock browser audio on the gesture
	// stack. The collection is display-only: never pass its ID as a song.
	if p.PreparePage != nil {
		volume, err := p.PreparePage()
		if err != nil {
			p.Clear()
			a.Store().PlaybackError(err.Error())
			a.SyncStore()
			return
		}
		st.Volume = volume
	}
	preview := listening.Track{Title: uikit.HitName(h), Artist: h.ArtistName, Cover: h.ArtworkURL, Background: h.ArtworkBgColor, Account: from.Account}
	p.ClearSwitchingStream()
	p.Begin([]listening.Track{preview}, listening.Start{Volume: st.Volume, Repeat: st.Repeat, Shuffle: st.Shuffle})
	account := a.Store().Library.AppleAccount
	p.ResumePage = func() {
		if p.Enabled() && account == a.Store().Library.AppleAccount {
			a.PlayApplePage(h, from)
		} else {
			p.Clear()
		}
	}
	p.CancelPlayRead = a.Store().ReadPlaybackPage(h, from, func(page *store.AlbumPage, err error) {
		if !p.Enabled() || account != a.Store().Library.AppleAccount {
			p.Clear()
			return
		}
		if err != nil {
			p.Clear()
			a.Store().PlaybackError(err.Error())
			return
		}
		// The open detail job can belong to a different collection. Start at
		// the first playable entry after filtering, not necessarily track 1.
		q, _ := a.PageQueue(page, 0, nil)
		if len(q) == 0 {
			p.Clear()
			a.Store().PlaybackError(locales.PlayerNoPlayableSongs())
			return
		}
		p.PlayAll(q, 0)
	})
	if p.CancelPlayRead == nil {
		p.Clear()
		a.SyncStore()
	}
}
