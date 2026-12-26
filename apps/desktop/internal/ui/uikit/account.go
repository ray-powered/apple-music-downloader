package uikit

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/region"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

// AccountLabel names an account: its Apple ID and region, either alone, or
// its id when the backend knows neither yet.
func AccountLabel(a client.Account) string { return region.Label(a.Name, a.Region, a.ID) }

type AccountSnap struct {
	ID                 string
	Name               string
	Region             string
	State              string
	Default            bool
	IsDefaultRow       bool
	Position           int
	Enabled            bool
	LibrarySync        bool
	AppleLibrary       bool
	NeedsLogin         bool
	DeviceLimitReached bool
	Locked             bool
	SubKind            uint8
	SubExpiresNano     int64
}

const (
	AccountSubNone uint8 = iota
	AccountSubActive
	AccountSubExpired
	AccountSubInactive
)

// Account is the Apple Music account's state in words: what the Account
// card shows and what Health lists as a problem.
type Account struct {
	Word, state string
	Kind        pillKind
	icon        *ui.SVG
	// note is the next step, or what went wrong.
	Note string
	// problem is Health's line; empty when downloads can decrypt.
	Problem string
	// signIn means an account can log in through the API now.
	SignIn bool
}

// AccountState summarizes the Apple Music engine and account readiness for
// the Status page. Health's line stays localized and matches client.WrapperStatus.Problem.
func AccountState(w *client.WrapperStatus, err string) Account {
	if w == nil {
		return Account{Word: locales.StatusUnreachable(), state: locales.StatusNoAnswer(), Kind: PillBad, icon: uitheme.IcCross, Note: err, Problem: locales.StatusWrapperNoAnswer()}
	}
	st := wrapperWords(w)
	switch {
	case !w.Ready:
		st.Problem = locales.StatusEngineNotReady()
	case !w.LoggedIn:
		if w.Remote != nil && w.Remote.Configured && w.Remote.Error != "" {
			st.Problem = locales.StatusRemoteWrapperUnreachable(w.Remote.Error)
		} else {
			st.Problem = locales.StatusNoAppleIDSignedIn()
		}
	}
	return st
}

func wrapperWords(w *client.WrapperStatus) Account {
	switch {
	case !w.Ready:
		return Account{Word: locales.StatusStarting(), state: locales.StatusNotReady(), Kind: PillWait, Note: locales.StatusWrapperNotReady()}
	case !w.LoggedIn:
		note := locales.StatusLogInWrapperMachine()
		if w.LoginSupported {
			note = locales.StatusLogInToDecrypt()
		}
		return Account{Word: locales.StatusSignedOut(), state: locales.StatusNoAccount(), Kind: PillWarn, icon: uitheme.IcWarn, Note: note, SignIn: w.LoginSupported}
	}
	note := locales.StatusSignedIn()
	if len(w.Regions) > 0 {
		note = locales.StatusStorefronts(strings.ToUpper(strings.Join(w.Regions, ", ")))
	}
	return Account{Word: locales.StatusSignedIn(), state: locales.SetupReady(), Kind: PillOK, icon: uitheme.IcCheck, Note: note}
}

func ShortCommit(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}
