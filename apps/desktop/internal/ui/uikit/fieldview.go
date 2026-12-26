package uikit

import (
	"amdl/internal/client"
)

func IsUsableLocalAccount(a client.Account) bool {
	if a.State == client.AccountMissing || a.Locked || a.NeedsLogin || a.DeviceLimitReached {
		return false
	}
	if a.State == client.AccountActive && !a.Enabled {
		return false
	}
	return true
}
