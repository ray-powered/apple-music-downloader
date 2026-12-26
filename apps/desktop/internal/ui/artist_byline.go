package ui

import (
	"cmp"
	"context"
	"fmt"

	"github.com/SyngUp/amcore-hiro-go/ampapi"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

func clientCredits(src []ampapi.ArtistCredit) []client.ArtistCredit {
	if len(src) == 0 {
		return nil
	}
	out := make([]client.ArtistCredit, len(src))
	for i, cr := range src {
		out[i] = client.ArtistCredit{ID: cr.ID, Name: cr.Name}
	}
	return out
}

func ampCredits(src []client.ArtistCredit) []ampapi.ArtistCredit {
	if len(src) == 0 {
		return nil
	}
	out := make([]ampapi.ArtistCredit, len(src))
	for i, cr := range src {
		out[i] = ampapi.ArtistCredit{ID: cr.ID, Name: cr.Name}
	}
	return out
}

// trackArtistByline builds clickable artist segments for a playback track
// using the same conservative credit rules as album and queue heroes.
func trackArtistByline(t listening.Track) artistByline {
	b := artistByline{Text: t.Artist, Storefront: t.Storefront}
	if len(t.ArtistCredits) > 0 {
		return b.WithCredits(clientCredits(t.ArtistCredits))
	}
	if t.Artist != "" && ampapi.IsCatalogID(t.ArtistID) {
		b.Credits = []client.ArtistCredit{{ID: t.ArtistID, Name: t.Artist}}
	}
	return b
}

// resolveTrackCredits watches current and lazily fills missing catalog IDs and
// structured artist credits without attaching stale responses after skipping.
func (a *App) resolveTrackCredits(current func() listening.Track) func() listening.Track {
	type creditsKey struct {
		entry, id, storefront, artist, artistID, album, albumID string
		isVideo                                                 bool
		creditsLen                                              int
	}
	p := a.Player
	track := ui.NewSignalFunc(ui.Untrack(current), listening.Track.Equal)
	ui.Watch(func() creditsKey {
		t := current()
		return creditsKey{
			entry: t.Entry, id: t.ID, storefront: t.Storefront,
			artist: t.Artist, artistID: t.ArtistID, album: t.Album, albumID: t.AlbumID,
			isVideo: t.IsVideo, creditsLen: len(t.ArtistCredits),
		}
	}, func(_, _ creditsKey) {
		t := ui.Untrack(current)
		track.Set(t)
		if t.Storefront == "" || !ampapi.IsCatalogID(t.ID) {
			return
		}
		if t.IsVideo {
			if len(t.ArtistCredits) > 0 || a.Store == nil {
				return
			}
			c := a.Store.Client()
			if c == nil {
				return
			}
			url := "https://music.apple.com/" + t.Storefront + "/music-video/" + t.ID
			read := ui.NewAsync[struct{}](nil, func(ctx context.Context, _ struct{}) (*client.Lookup, error) {
				lk, err := c.Lookup(ctx, url)
				if err != nil || lk.Type != "music-video" || lk.ID != t.ID {
					return nil, nil
				}
				return &lk, nil
			})
			ui.Watch(read.Get, func(lk, _ *client.Lookup) {
				if lk == nil {
					return
				}
				got := t
				if len(got.ArtistCredits) == 0 && len(lk.ArtistCredits) > 0 {
					got.ArtistCredits = ampCredits(lk.ArtistCredits)
				}
				if !ampapi.IsCatalogID(got.ArtistID) && ampapi.IsCatalogID(lk.ArtistID) {
					got.ArtistID = lk.ArtistID
				}
				if got.Artist == "" {
					got.Artist = lk.ArtistName
				}
				track.Set(got)
			})
			return
		}
		resolve := p.SongCredits
		if resolve == nil || (len(t.ArtistCredits) > 0 && t.Artist != "" && t.Album != "" && ampapi.IsCatalogID(t.ArtistID) && ampapi.IsCatalogID(t.AlbumID)) {
			return
		}
		read := ui.NewAsync[struct{}](nil, func(ctx context.Context, _ struct{}) (*listening.Track, error) {
			got := resolve(ctx, t)
			return &got, nil
		})
		ui.Watch(read.Get, func(got, _ *listening.Track) {
			if got != nil && got.ID == t.ID && got.Storefront == t.Storefront {
				track.Set(*got)
			}
		})
	})
	return track.Get
}

// playerArtistLinks renders a single-line artist credit row whose catalog
// artists are individually clickable and underline only on hover or keyboard
// focus, keeping separators plain and non-interactive.
func (a *App) playerArtistLinks(keyPrefix string, b artistByline, textStyle, containerStyle s.Attr, focusRing bool, passThrough func() bool, onClick func(client.ArtistCredit), register func(ui.Element)) {
	if b.Text == "" {
		return
	}
	hasLink := false
	for _, credit := range b.Credits {
		if ampapi.IsCatalogID(credit.ID) {
			hasLink = true
			break
		}
	}
	if !hasLink {
		ui.Text(b.Text).Style(textStyle, containerStyle, s.TextColor(deckMuted))
		return
	}
	ui.Row().Style(containerStyle, s.Align(s.Center), s.Overflow(s.Clip)).Children(func() {
		for i, credit := range b.Credits {
			if i > 0 {
				ui.Text(b.Separator(i)).Style(textStyle, s.TextColor(deckMuted), s.NoShrink(true), s.Shrink(0))
			}
			displayText := b.CreditText(i)
			if !ampapi.IsCatalogID(credit.ID) {
				ui.Text(displayText).Style(textStyle, s.TextColor(deckMuted), s.Shrink(1), s.MinWidth(0))
				continue
			}
			cr := credit
			cr.Name = cmp.Or(cr.Name, displayText)
			el := ui.ButtonBase().Key(fmt.Sprintf("%s-%d", keyPrefix, i)).Role(ui.RoleLink).Label(cr.Name).
				Style(s.Shrink(1), s.MinWidth(0), s.Cursor(s.CursorPointer), s.TextColor(deckMuted),
					s.Hover(s.TextColor(deckWhite), s.Underline(true)),
					s.FocusVisible(s.Underline(true))).
				OnClick(func() { onClick(cr) })
			if displayText != cr.Name {
				el.Tooltip(locales.TileOpenItem(cr.Name))
			}
			if !focusRing {
				el.FocusRing(false)
			}
			if passThrough != nil {
				el.PassThrough(passThrough)
			}
			if register != nil {
				register(el)
			}
			el.Children(func() {
				ui.Text(displayText).Style(textStyle, s.Shrink(1), s.MinWidth(0))
			})
		}
	})
}

func (a *App) artistText(read func() artistByline, color func() s.Color) ui.Element {
	line := ui.NewMemoFunc(read, func(x, y artistByline) bool {
		return x.Equal(y)
	})
	return ui.RichText(func() {
		ui.Dynamic(func() {
			b := line.Get()
			if len(b.Credits) == 0 {
				ui.Text(b.Text)
				return
			}
			for i, credit := range b.Credits {
				if i > 0 {
					ui.Text(b.Separator(i))
				}
				displayText := b.CreditText(i)
				el := ui.Text(displayText)
				if !ampapi.IsCatalogID(credit.ID) {
					continue
				}
				targetName := cmp.Or(credit.Name, displayText)
				label := locales.TileOpenItem(targetName)
				el.Label(label).Tooltip(label).Style(s.TextColor(color)).OnClick(func() {
					a.openArtistDirect(client.SearchHit{Type: "artist", ID: credit.ID, Name: targetName}, b.Storefront)
				})
			}
		})
	}).Style(s.TextColor(color), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
}

// Jobs persist a display name and one artist URL, not the full relationship.
// Resolve only the mounted hero via the backend's cached catalog preview.
func (a *App) jobByline(current func() *store.Job) func() artistByline {
	type request struct {
		c             *client.Client
		url, kind, id string
	}
	loaded := ui.NewSignal[*client.Lookup](nil)
	ui.Watch(func() request {
		_ = a.sig.revJobStatus.Get()
		j := current()
		if j == nil || j.ArtistName == "" || (j.Type != "album" && j.Type != "song" && !j.IsMusicVideo()) {
			return request{}
		}
		kind := j.Type
		if j.IsMusicVideo() {
			kind = "music-video"
		}
		return request{a.Store.Client(), j.Input, kind, j.ResourceID}
	}, func(req, _ request) {
		loaded.Set(nil)
		if req.c == nil || req.url == "" {
			return
		}
		read := ui.NewAsync[struct{}](nil, func(ctx context.Context, _ struct{}) (*client.Lookup, error) {
			lk, err := req.c.Lookup(ctx, req.url)
			if err != nil || lk.Type != req.kind || (req.kind == "album" || req.kind == "music-video") && req.id != "" && req.id != lk.ID {
				return nil, nil // optional links; the job's own text stays visible
			}
			return &lk, nil
		})
		ui.Watch(read.Get, func(v, _ *client.Lookup) { loaded.Set(v) })
	})
	return func() artistByline {
		_ = a.sig.revJobStatus.Get()
		j := current()
		if j == nil {
			return artistByline{}
		}
		b := artistByline{Text: j.By(), Storefront: cmp.Or(j.Storefront, store.LinkStorefront(j.Input), store.LinkStorefront(j.ArtistURL))}
		if lk := loaded.Get(); lk != nil {
			return b.WithCredits(lk.ArtistCredits)
		} else if j.Type == "artist" && j.ArtistName != "" {
			b.Credits = []client.ArtistCredit{{Name: j.ArtistName, ID: ampapi.ArtistIDFromURL(j.Input)}}
		} else if j.IsMusicVideo() && j.ArtistName != "" {
			id, artistURL := ampapi.ArtistIDFromURL(j.ArtistURL), j.ArtistURL
			if id == "" {
				if r := a.videoRecord(j); r != nil {
					id, artistURL = cmp.Or(r.ArtistID, ampapi.ArtistIDFromURL(r.ArtistURL)), cmp.Or(artistURL, r.ArtistURL)
				}
			}
			if id != "" {
				b.Storefront = cmp.Or(b.Storefront, store.LinkStorefront(artistURL))
				b.Credits = []client.ArtistCredit{{Name: j.ArtistName, ID: id}}
			}
		}
		return b
	}
}
