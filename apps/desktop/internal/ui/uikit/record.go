package uikit

import (
	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/locales"
	"amdl/internal/domain"
)

// RecordName is a record's name, or its id while it was never read.
func RecordName(r store.Record) string {
	if r.Name != "" {
		if r.Ref.Kind == domain.ResourceAlbum {
			_, name := store.AlbumKind(r.Name)
			return name
		}
		return r.Name
	}
	return locales.RecordNotReadYetID(r.Ref.ID)
}
