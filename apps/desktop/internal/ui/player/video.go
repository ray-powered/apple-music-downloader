package player

import (
	"amdl/apps/desktop/internal/store"
	"amdl/internal/domain"
)

func VideoItem(j *store.Job) *domain.JobItem {
	if !j.IsMusicVideo() || len(j.Items) == 0 {
		return nil
	}
	return &j.Items[0]
}
