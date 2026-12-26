package uikit

import (
	"amdl/apps/desktop/internal/store"
	"amdl/internal/client"
)

// HitName is what a hit is called: an album's title without its kind's
// suffix (store.AlbumKind), as everywhere else.
func HitName(h client.SearchHit) string {
	if h.Type == "album" {
		_, name := store.AlbumKind(h.Name)
		return name
	}
	return h.Name
}
