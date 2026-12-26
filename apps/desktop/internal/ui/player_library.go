package ui

import (
	"strings"
)

func (a *App) appleFilterQuery() string {
	return strings.TrimSpace(a.lib.currentFilter(false))
}
