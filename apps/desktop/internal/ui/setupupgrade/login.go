package setupupgrade

import (
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
)

// LoginForm is what the Account section's form holds between frames. The
// password stays only until its answer is in: what was typed stays on screen
// until then, so a step that answers within a frame moves nothing.
type LoginForm struct {
	User, Pass, Code string
	// sent is set when a step left, and ends with its answer (settle).
	Sent bool
	// logout is the Apple ID typed to log out an account the wrapper does
	// not name; logoutOpen shows its dialog and logoutAsk keeps the input
	// visible while the user types.
	Logout     string
	LogoutAsk  bool
	LogoutOpen bool
	// adding shows the login while accounts are logged in, until one more
	// is.
	Adding bool

	UserSig       *ui.Signal[string]
	PassSig       *ui.Signal[string]
	CodeSig       *ui.Signal[string]
	LogoutSig     *ui.Signal[string]
	LogoutOpenSig *ui.Signal[bool]
}

func (f *LoginForm) EnsureSignals() {
	if f.UserSig == nil {
		f.UserSig = ui.NewSignal(f.User)
	}
	if f.PassSig == nil {
		f.PassSig = ui.NewSignal(f.Pass)
	}
	if f.CodeSig == nil {
		f.CodeSig = ui.NewSignal(f.Code)
	}
	if f.LogoutSig == nil {
		f.LogoutSig = ui.NewSignal(f.Logout)
	}
	if f.LogoutOpenSig == nil {
		f.LogoutOpenSig = ui.NewSignal(f.LogoutOpen)
	}
}

func (f *LoginForm) SyncSignals() {
	f.EnsureSignals()
	f.UserSig.Set(f.User)
	f.PassSig.Set(f.Pass)
	f.CodeSig.Set(f.Code)
	f.LogoutSig.Set(f.Logout)
	f.LogoutOpenSig.Set(f.LogoutOpen)
}

// Settle forgets the password and the code once the step they went with has
// its answer, and closes Add account (clearing the Apple ID draft) once the
// login is through.
func (f *LoginForm) Settle(l store.Login) {
	if f.Sent && !l.Busy {
		if l.Err == "" && l.LoginID == "" {
			f.Adding = false
			f.User = ""
		}
		f.Pass, f.Code, f.Sent = "", "", false
	}
}

// SixDigits reports a two-step code as Apple sends it.
func SixDigits(s string) bool {
	if len(s) != 6 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
