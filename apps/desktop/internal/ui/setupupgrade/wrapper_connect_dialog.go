package setupupgrade

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
)

type redeemedWrapperCred struct {
	server    string
	ticket    string
	token     string
	hasMaxRPS bool
	maxRPS    int
}

func (redeemedWrapperCred) String() string   { return "[redacted]" }
func (redeemedWrapperCred) GoString() string { return "redeemedWrapperCred{redacted}" }

type WrapperConnectState struct {
	Req          WrapperConnectRequest
	Open         bool
	Busy         bool
	TicketBurned bool
	ErrMsg       string
	seq          uint64
	redeemed     *redeemedWrapperCred
}

func (st *WrapperConnectState) clearSecrets() {
	if st == nil {
		return
	}
	st.Req.Ticket, st.Req.Token = "", ""
	if st.redeemed != nil {
		*st.redeemed = redeemedWrapperCred{}
		st.redeemed = nil
	}
}

func (st *WrapperConnectState) reusableRedeemed(req WrapperConnectRequest) (token string, maxRPS *int, ok bool) {
	if st == nil || st.redeemed == nil || req.Server == "" || req.Ticket == "" {
		return "", nil, false
	}
	r := st.redeemed
	if r.server != req.Server || r.ticket != req.Ticket || strings.TrimSpace(r.token) == "" {
		return "", nil, false
	}
	if r.hasMaxRPS {
		v := r.maxRPS
		return r.token, &v, true
	}
	return r.token, nil, true
}

func redactConnectError(msg string, secrets ...string) string {
	for _, s := range secrets {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		msg = strings.ReplaceAll(msg, s, "[redacted]")
		if esc := url.QueryEscape(s); esc != s {
			msg = strings.ReplaceAll(msg, esc, "[redacted]")
		}
	}
	return msg
}

// OpenWrapperConnect opens the confirmation dialog for a validated
// amdl://wrapper/connect request without performing any network I/O.
func (a View) OpenWrapperConnect(req WrapperConnectRequest) {
	a.EnsureSignals()
	var nextSeq uint64 = 1
	if (*a.WrapperState()) != nil {
		nextSeq = (*a.WrapperState()).seq + 1
		(*a.WrapperState()).Open = false
		(*a.WrapperState()).Busy = false
		(*a.WrapperState()).seq = nextSeq
		(*a.WrapperState()).clearSecrets()
	}
	(*a.WrapperState()) = &WrapperConnectState{
		Req:  req,
		Open: true,
		seq:  nextSeq,
	}
	a.Sync()
}

// CloseWrapperConnect dismisses the remote wrapper connect confirmation dialog,
// clears any in-memory credentials, and invalidates any in-flight callbacks.
func (a View) CloseWrapperConnect() {
	if (*a.WrapperState()) == nil {
		return
	}
	if !(*a.WrapperState()).Open {
		(*a.WrapperState()).clearSecrets()
		return
	}
	(*a.WrapperState()).Open = false
	(*a.WrapperState()).Busy = false
	(*a.WrapperState()).seq++
	(*a.WrapperState()).clearSecrets()
	a.Sync()
}

func (a View) currentRemoteWrapperHost() string {
	var raw string
	if a.Store() != nil {
		if w := a.Store().Server.Wrapper; w != nil && w.Remote != nil && w.Remote.Configured && strings.TrimSpace(w.Remote.Address) != "" {
			raw = w.Remote.Address
		} else if v := strings.TrimSpace(uikit.ValueText(a.Store().Config.Value("wrapper.address"))); v != "" {
			raw = v
		}
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return raw
}

func (a View) wrapperConnectBackendReady() bool {
	if a.Store() == nil || a.Store().Client() == nil {
		return false
	}
	if a.Actions() != nil && (a.Actions().Starting() || a.Actions().StartErr() != "") {
		return false
	}
	return true
}

func wrapperRedeemErrorText(res WrapperRedeemResult) string {
	switch res.HTTPStatus {
	case http.StatusGone:
		return locales.WrapperConnectErrExpired()
	case http.StatusForbidden:
		return locales.WrapperConnectErrForbidden()
	case http.StatusTooManyRequests:
		return locales.WrapperConnectErrRateLimited()
	case http.StatusBadRequest:
		return locales.WrapperConnectErrBadRequest()
	default:
		if msg := strings.TrimSpace(res.Err); msg != "" {
			return msg
		}
		return locales.WrapperConnectInvalidLink()
	}
}

func (a View) ConfirmWrapperConnect() {
	st := (*a.WrapperState())
	if st == nil || !st.Open || st.Busy || st.TicketBurned {
		return
	}
	if !a.wrapperConnectBackendReady() {
		return
	}
	req := st.Req
	reusedToken, reusedMaxRPS, reuseRedeemed := st.reusableRedeemed(req)
	if !reuseRedeemed && st.redeemed != nil {
		*st.redeemed = redeemedWrapperCred{}
		st.redeemed = nil
	}
	st.Busy = true
	st.ErrMsg = ""
	st.seq++
	seq := st.seq
	a.Sync()

	stale := func() bool {
		return (*a.WrapperState()) != st || st.seq != seq || !st.Open ||
			st.Req.Server != req.Server || st.Req.Ticket != req.Ticket || st.Req.Token != req.Token
	}

	saveToken := func(token string, maxRPS *int) {
		if a.Store() == nil {
			if !stale() {
				st.Busy = false
				st.ErrMsg = locales.StoreNotConnected()
				a.Sync()
			}
			return
		}
		// Always persist the user-confirmed req.Server (same-origin pinned).
		a.Store().SetRemoteWrapperWithRateLimit(req.Server, token, maxRPS, func(errMsg string) {
			if stale() {
				return
			}
			st.Busy = false
			if errMsg == store.ErrSaveSuperseded {
				a.Sync()
				return
			}
			if errMsg != "" {
				st.ErrMsg = redactConnectError(errMsg, req.Ticket, req.Token, token)
				a.Sync()
				return
			}
			st.Open = false
			st.seq++
			st.clearSecrets()
			// Clear stale manual drafts/errors/refusals and let Setup transition straight to ready.
			a.ClearFieldDraft("wrapper.address")
			a.ClearFieldDraft("wrapper.token")
			a.ClearFieldDraft("wrapper.max_requests_per_second")
			a.SetupForm().ForceSignIn = false
			a.SetupForm().RemoteWrapperMode = false
			a.SetupForm().RwSaving = false
			a.SetupForm().RwSeq++
			a.SetupForm().rwErr = ""
			a.Store().AccountNotice(locales.WrapperConnectSuccess(req.Host), false)
			a.Sync()
		})
	}

	if reuseRedeemed {
		saveToken(reusedToken, reusedMaxRPS)
		return
	}

	if req.Ticket != "" {
		if a.Actions() == nil {
			st.Busy = false
			st.ErrMsg = locales.StoreNotConnected()
			a.Sync()
			return
		}
		a.Actions().RedeemWrapperTicket(req.Server, req.Ticket, func(res WrapperRedeemResult) {
			if stale() {
				return
			}
			if res.Err != "" || strings.TrimSpace(res.Token) == "" {
				st.Busy = false
				st.ErrMsg = redactConnectError(wrapperRedeemErrorText(res), req.Ticket, req.Token, res.Token)
				if res.HTTPStatus == http.StatusGone || res.HTTPStatus == http.StatusForbidden || res.HTTPStatus == http.StatusBadRequest {
					st.TicketBurned = true
					st.clearSecrets()
				}
				a.Sync()
				return
			}
			cred := &redeemedWrapperCred{server: req.Server, ticket: req.Ticket, token: res.Token}
			var maxRPS *int
			if strings.EqualFold(strings.TrimSpace(res.Tier), "unlimited") && res.ServerMaxRPS <= 0 {
				zero := 0
				maxRPS = &zero
				cred.hasMaxRPS, cred.maxRPS = true, 0
			}
			st.redeemed = cred
			saveToken(res.Token, maxRPS)
		})
		return
	}

	saveToken(req.Token, nil)
}

func (a View) WrapperConnectDialog() {
	a.EnsureSignals()
	ui.Watch(a.WrapperConnectOpen().Get, func(open, prev bool) {
		if prev && !open && (*a.WrapperState()) != nil && (*a.WrapperState()).Open {
			a.CloseWrapperConnect()
		}
	})
	a.DialogBase(a.WrapperConnectOpen(), func(_, panel ui.Element) {
		panel.Key("wrapper-connect-dialog").Label(locales.SetupRemoteWrapperTitle()).Style(a.DialogWidth(460))

		type dialogSnap struct {
			open         bool
			host         string
			server       string
			name         string
			existingHost string
			busy         bool
			backendReady bool
			ticketBurned bool
			errMsg       string
		}
		readSnap := func() dialogSnap {
			_ = a.RevWrapperConnect().Get()
			_ = a.RevServer().Get()
			_ = a.RevConfig().Get()
			_ = a.RevConn().Get()
			_ = a.RuntimeSettings()
			st := (*a.WrapperState())
			if st == nil || !st.Open {
				return dialogSnap{}
			}
			return dialogSnap{
				open:         st.Open,
				host:         st.Req.Host,
				server:       st.Req.Server,
				name:         st.Req.Name,
				existingHost: a.currentRemoteWrapperHost(),
				busy:         st.Busy,
				backendReady: a.wrapperConnectBackendReady(),
				ticketBurned: st.TicketBurned,
				errMsg:       st.ErrMsg,
			}
		}

		ui.DynamicOn(readSnap, func(sn dialogSnap) {
			if !sn.open {
				return
			}
			ui.Column().Style(style.Gap(4), style.Width(style.Fill)).Children(func() {
				ui.Text(locales.WrapperConnectTitle()).Role(ui.RoleHeading).Level(2).Style(
					style.FontSize(15.5), style.FontWeight(650),
				)
				ui.Text(locales.WrapperConnectBody()).Style(
					style.FontSize(12.5), style.TextColor(uitheme.AdaptiveInk.Muted), style.LineHeight(1.45),
				)
			})

			// Authoritative server host block: soft tonal surface without inner hard border
			// or nested icon box (U-01/U-02); host is primary, optional name is secondary hint.
			uikit.InsetWell("wrapper-connect-target",
				style.Width(style.Fill),
				style.Padding(12, 14),
				style.Gap(12),
				style.Direction(style.Horizontal),
				style.Align(style.Center),
			).Children(func() {
				ui.Icon(uitheme.IcServer).Style(style.FontSize(18), style.TextColor(uitheme.AdaptiveInk.Accent), style.NoShrink(true))
				ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Row().Style(style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
						ui.Text(sn.host).Key("wrapper-connect-host").Style(
							style.FontSize(14.5), style.FontWeight(650),
							style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0),
						)
						if sn.name != "" && !strings.EqualFold(sn.name, sn.host) {
							ui.Text("· "+sn.name).Style(
								style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted),
								style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0),
							)
						}
					})
					uikit.Mono(sn.server, 11.5).Style(
						style.TextColor(uitheme.AdaptiveInk.Muted),
						style.SingleLine(true), style.Ellipsis("…"),
					).Tooltip(sn.server)
				})
			})

			if sn.existingHost != "" {
				warnText := locales.WrapperConnectReplaceWarning(sn.existingHost)
				if strings.EqualFold(sn.existingHost, sn.host) {
					warnText = locales.WrapperConnectUpdateWarning(sn.existingHost)
				}
				uikit.InlineBanner("wrapper-connect-replace", uikit.BannerWarn,
					style.Padding(9, 12), style.Align(style.Start),
				).Children(func() {
					ui.Icon(uitheme.IcWarn).Style(style.FontSize(14), style.TextColor(uitheme.AdaptiveInk.Warn), style.NoShrink(true), style.Margin(2, 0, 0, 0))
					ui.Text(warnText).TooltipTruncated().Style(
						style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Fg), style.LineHeight(1.45),
						style.Grow(1), style.Shrink(1), style.MinWidth(0),
					)
				})
			}

			if !sn.backendReady && !sn.busy {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Spinner().Style(style.FontSize(13), style.TextColor(uitheme.AdaptiveInk.Accent))
					ui.Text(locales.SetupStartingAMDL()).Style(
						style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted),
					)
				})
			}

			if sn.errMsg != "" {
				ui.Text(sn.errMsg).Key("wrapper-connect-error").Style(
					style.FontSize(12.5), style.TextColor(uitheme.AdaptiveInk.Bad), style.LineHeight(1.45),
				)
			}

			ui.Row().Style(style.Gap(8), style.Wrap(true), style.Justify(style.End), style.Padding(4, 0, 0, 0)).Children(func() {
				uikit.Button(uikit.ButtonPlain, locales.ActionCancel(), nil).Key("wrapper-connect-cancel").OnClick(func() {
					a.CloseWrapperConnect()
				})
				verb := locales.WrapperConnectAction()
				if sn.busy {
					verb = locales.WrapperConnectConnecting()
				}
				uikit.ButtonRooms(uikit.ButtonPrimary, verb, nil, sn.busy || !sn.backendReady || sn.ticketBurned,
					locales.WrapperConnectAction(), locales.WrapperConnectConnecting(),
				).Key("wrapper-connect-confirm").OnClick(func() {
					a.ConfirmWrapperConnect()
				})
			})
		})
	})
}
