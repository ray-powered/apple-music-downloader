package player

import (
	"github.com/SyngUp/amcore-hiro-go/ampapi"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/internal/client"
)

// Only the expanded deck resolves missing IDs. The watch owns its read, so
// a slow response after skipping cannot attach links to the wrong song.
func (a View) playerCredits(line s.Attr) {
	p := a.Player()
	resolved := a.ResolveTrackCredits(p.Current)
	shown := ui.NewMemoFunc(func() listening.Track {
		if p.failed() {
			return listening.Track{}
		}
		return resolved()
	}, listening.Track.Equal)
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
		ui.DynamicOn(func() string {
			t := shown.Get()
			return t.ID
		}, func(string) {
			ui.Dynamic(func() {
				t := shown.Get()
				if t.ID == "" {
					ui.Text(p.artistOrError).Style(line, s.FontWeight(550), s.TextColor(s.Hex("#ffd4c8")))
					return
				}
				both := t.Artist != "" && t.Album != ""
				artistSize := s.Of(s.MinWidth(0), s.Shrink(1))
				if both {
					artistSize = s.Of(s.MinWidth(0), s.NoShrink(true), s.MaxWidth(s.Percent(58)))
				}
				byline := uikit.TrackArtistByline(t)
				a.PlayerArtistLinks("player-artist", byline, line, artistSize, true, nil, func(cr client.ArtistCredit) {
					p.Expanded.Set(false)
					a.OpenArtistDirect(client.SearchHit{Type: "artist", ID: cr.ID, Name: cr.Name}, byline.Storefront)
				}, nil)
				if both {
					ui.Text("—").Style(line, s.Margin(0, 5), s.TextColor(DeckMuted), s.NoShrink(true))
				}
				if t.Album == "" {
					return
				}
				_, albumName := store.AlbumKind(t.Album)
				albumSize := s.Of(s.MinWidth(0), s.Shrink(1))
				if !ampapi.IsCatalogID(t.AlbumID) {
					ui.Text(albumName).Style(line, albumSize, s.TextColor(DeckMuted))
					return
				}
				b := ui.ButtonBase().Key("player-album").Role(ui.RoleLink).Label(albumName).
					Style(albumSize, s.Cursor(s.CursorPointer), s.TextColor(DeckMuted),
						s.Hover(s.TextColor(DeckWhite), s.Underline(true)),
						s.FocusVisible(s.Underline(true))).OnClick(func() {
					p.Expanded.Set(false)
					h := client.SearchHit{Type: "album", ID: t.AlbumID, Name: t.Album, ArtistName: t.Artist, ArtworkURL: t.Cover, ArtworkBgColor: t.Background}
					if t.Storefront != "" {
						h.URL = "https://music.apple.com/" + t.Storefront + "/album/" + h.ID
					}
					a.OpenAlbum(h)
				})
				b.Children(func() {
					ui.Text(albumName).Style(line, s.Shrink(1), s.MinWidth(0))
				})
			})
		})
	})
}
