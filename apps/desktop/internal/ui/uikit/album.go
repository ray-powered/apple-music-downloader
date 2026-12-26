package uikit

import (
	"amdl/apps/desktop/internal/store"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/locales"
)

// AlbumFacts are what the album screen shows of an album: the album once
// read, else the hit it opened from.
type AlbumFacts struct {
	Title, Artist, Artwork, Genre, ReleaseDate string
	Traits                                     []string
	Explicit                                   bool
	Tracks                                     int
	Pal                                        uitheme.Palette
	// motion is the album's motion cover once it is read, and motionPal
	// that cover's own palette (jobPalette says why).
	Motion    string
	MotionPal uitheme.Palette
}

func AlbumOf(p *store.AlbumPage) AlbumFacts {
	h := p.Hit
	f := AlbumFacts{Title: h.Name, Artist: h.ArtistName, Artwork: h.ArtworkURL, Genre: h.Genre, Traits: h.AudioTraits,
		Explicit: h.ContentRating == "explicit", Tracks: h.TrackCount, Pal: HitPalette(h)}
	date := h.ReleaseDate
	if p.Status == store.SearchReady {
		al := p.Album
		f.Title = FirstNonEmptyStr(al.Title, f.Title)
		f.Artist = FirstNonEmptyStr(al.ArtistName, f.Artist)
		f.Artwork = FirstNonEmptyStr(al.ArtworkURL, f.Artwork)
		f.Genre = FirstNonEmptyStr(al.Genre, f.Genre)
		date = FirstNonEmptyStr(al.ReleaseDate, date)
		if len(al.AudioTraits) > 0 {
			f.Traits = al.AudioTraits
		}
		f.Explicit = f.Explicit || al.ContentRating == "explicit"
		f.Tracks = len(al.Tracks)
		if pal := uitheme.ParsePalette(al.ArtworkBgColor, al.ArtworkTextColor1, al.ArtworkTextColor2, al.ArtworkTextColor3, al.ArtworkTextColor4); pal.OK {
			f.Pal = pal
		}
		if f.Motion = al.MotionArtworkURL; f.Motion != "" {
			f.MotionPal = uitheme.ParsePalette(al.MotionArtworkBgColor, al.MotionArtworkTextColor1, al.MotionArtworkTextColor2, al.MotionArtworkTextColor3, al.MotionArtworkTextColor4)
		}
	}
	f.ReleaseDate = date
	f.Title = FirstNonEmptyStr(f.Title, locales.KindAlbum())
	return f
}
