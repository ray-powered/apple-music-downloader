package player

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
)

func TestSearchPlaybackMatchesAlbumRowByCatalogID(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	p := NewPlayback()
	p.Begin([]listening.Track{{ID: "song-42", Entry: "", Title: "Search Song", Artist: "Band"}}, listening.Start{})
	if !p.MatchesTrack("song-42", "album:alb-1:0", true) {
		t.Fatal("search-started track with empty Entry should match first album row with same catalog ID")
	}
	if p.MatchesTrack("song-42", "album:alb-1:5", false) {
		t.Fatal("search-started track with empty Entry should not double-highlight duplicate occurrence")
	}
	if p.MatchesTrack("song-99", "album:alb-1:0", true) {
		t.Fatal("unrelated catalog ID must not match")
	}
	// When Entry is populated, exact Entry matching stays strict for duplicate rows.
	p.Begin([]listening.Track{{ID: "song-42", Entry: "album:alb-1:5", Title: "Search Song", Artist: "Band"}}, listening.Start{})
	if p.MatchesTrack("song-42", "album:alb-1:0", true) {
		t.Fatal("exact Entry playback must not match different row occurrence")
	}
	if !p.MatchesTrack("song-42", "album:alb-1:5", false) {
		t.Fatal("exact Entry playback must match its own occurrence")
	}
}
