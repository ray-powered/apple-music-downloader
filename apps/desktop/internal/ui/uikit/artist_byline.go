package uikit

import (
	"slices"
	"strings"

	"github.com/SyngUp/amcore-hiro-go/ampapi"

	"amdl/apps/desktop/internal/listening"
	"amdl/internal/client"
)

type ArtistByline struct {
	Text, Storefront string
	Credits          []client.ArtistCredit
	lastSeparator    string
}

func (b ArtistByline) Separator(i int) string {
	if i == len(b.Credits)-1 {
		return b.lastSeparator
	}
	return ", "
}

// CreditText returns the visible text for credit i. A single authoritative
// credit preserves Apple Music's display artistName when it differs from the
// canonical artist entity name (such as localized/romanized aliases or
// character-voice credits) while still linking the whole byline to that artist.
func (b ArtistByline) CreditText(i int) string {
	if len(b.Credits) == 1 && b.Text != "" {
		return b.Text
	}
	return b.Credits[i].Name
}

// Build the flight text and the inline links from the same ordered credits.
// A lone catalog credit keeps Apple Music's full display artistName intact and
// links the whole byline to that artist entity without guessing substrings.
func (b ArtistByline) WithCredits(credits []client.ArtistCredit) ArtistByline {
	if len(credits) == 0 {
		return b
	}
	if len(credits) == 1 {
		if b.Text == "" {
			b.Text = credits[0].Name
		}
		b.Credits = credits
		return b
	}
	b.Credits = credits
	names := make([]string, len(credits)-1)
	for i := range names {
		names[i] = credits[i].Name
	}
	first, last := strings.Join(names, ", "), credits[len(credits)-1].Name
	// Preserve comma-only labels across the queue/detail transition.
	b.lastSeparator = " & "
	if b.Text == first+", "+last {
		b.lastSeparator = ", "
	}
	b.Text = first + b.lastSeparator + last
	return b
}

func (b ArtistByline) Equal(o ArtistByline) bool {
	return b.Text == o.Text && b.Storefront == o.Storefront && b.lastSeparator == o.lastSeparator && slices.Equal(b.Credits, o.Credits)
}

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

func AmpCredits(src []client.ArtistCredit) []ampapi.ArtistCredit {
	if len(src) == 0 {
		return nil
	}
	out := make([]ampapi.ArtistCredit, len(src))
	for i, cr := range src {
		out[i] = ampapi.ArtistCredit{ID: cr.ID, Name: cr.Name}
	}
	return out
}

// TrackArtistByline builds clickable artist segments for a playback track
// using the same conservative credit rules as album and queue heroes.
func TrackArtistByline(t listening.Track) ArtistByline {
	b := ArtistByline{Text: t.Artist, Storefront: t.Storefront}
	if len(t.ArtistCredits) > 0 {
		return b.WithCredits(clientCredits(t.ArtistCredits))
	}
	if t.Artist != "" && ampapi.IsCatalogID(t.ArtistID) {
		b.Credits = []client.ArtistCredit{{ID: t.ArtistID, Name: t.Artist}}
	}
	return b
}
