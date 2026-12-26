package uikit

import (
	"amdl/apps/desktop/internal/region"
	"amdl/internal/client"
)

// AccountLabel names an account: its Apple ID and region, either alone, or
// its id when the backend knows neither yet.
func AccountLabel(a client.Account) string { return region.Label(a.Name, a.Region, a.ID) }
