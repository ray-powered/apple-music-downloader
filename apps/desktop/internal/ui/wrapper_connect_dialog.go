package ui

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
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

type wrapperConnectState struct {
	req          WrapperConnectRequest
	open         bool
	busy         bool
	ticketBurned bool
	errMsg       string
	seq          uint64
	redeemed     *redeemedWrapperCred
}

func (st *wrapperConnectState) clearSecrets() {
	if st == nil {
		return
	}
	st.req.Ticket, st.req.Token = "", ""
	if st.redeemed != nil {
		*st.redeemed = redeemedWrapperCred{}
		st.redeemed = nil
	}
}

func (st *wrapperConnectState) reusableRedeemed(req WrapperConnectRequest) (token string, maxRPS *int, ok bool) {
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
func (a *App) OpenWrapperConnect(req WrapperConnectRequest) {
	a.ensureSignals()
	var nextSeq uint64 = 1
	if a.wrapperConnect != nil {
		nextSeq = a.wrapperConnect.seq + 1
		a.wrapperConnect.open = false
		a.wrapperConnect.busy = false
		a.wrapperConnect.seq = nextSeq
		a.wrapperConnect.clearSecrets()
	}
	a.wrapperConnect = &wrapperConnectState{
		req:  req,
		open: true,
		seq:  nextSeq,
	}
	a.Sync()
}

// CloseWrapperConnect dismisses the remote wrapper connect confirmation dialog,
// clears any in-memory credentials, and invalidates any in-flight callbacks.
func (a *App) CloseWrapperConnect() {
	if a.wrapperConnect == nil {
		return
	}
	if !a.wrapperConnect.open {
		a.wrapperConnect.clearSecrets()
		return
	}
	a.wrapperConnect.open = false
	a.wrapperConnect.busy = false
	a.wrapperConnect.seq++
	a.wrapperConnect.clearSecrets()
	a.Sync()
}

func (a *App) currentRemoteWrapperHost() string {
	var raw string
	if a.Store != nil {
		if w := a.Store.Server.Wrapper; w != nil && w.Remote != nil && w.Remote.Configured && strings.TrimSpace(w.Remote.Address) != "" {
			raw = w.Remote.Address
		} else if v := strings.TrimSpace(uikit.ValueText(a.Store.Config.Value("wrapper.address"))); v != "" {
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

func (a *App) wrapperConnectBackendReady() bool {
	if a.Store == nil || a.Store.Client() == nil {
		return false
	}
	if a.Act != nil && (a.Act.Starting() || a.Act.StartErr() != "") {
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

func (a *App) confirmWrapperConnect() {
	st := a.wrapperConnect
	if st == nil || !st.open || st.busy || st.ticketBurned {
		return
	}
	if !a.wrapperConnectBackendReady() {
		return
	}
	req := st.req
	reusedToken, reusedMaxRPS, reuseRedeemed := st.reusableRedeemed(req)
	if !reuseRedeemed && st.redeemed != nil {
		*st.redeemed = redeemedWrapperCred{}
		st.redeemed = nil
	}
	st.busy = true
	st.errMsg = ""
	st.seq++
	seq := st.seq
	a.Sync()

	stale := func() bool {
		return a.wrapperConnect != st || st.seq != seq || !st.open ||
			st.req.Server != req.Server || st.req.Ticket != req.Ticket || st.req.Token != req.Token
	}

	saveToken := func(token string, maxRPS *int) {
		if a.Store == nil {
			if !stale() {
				st.busy = false
				st.errMsg = locales.StoreNotConnected()
				a.Sync()
			}
			return
		}
		// Always persist the user-confirmed req.Server (same-origin pinned).
		a.Store.SetRemoteWrapperWithRateLimit(req.Server, token, maxRPS, func(errMsg string) {
			if stale() {
				return
			}
			st.busy = false
			if errMsg == store.ErrSaveSuperseded {
				a.Sync()
				return
			}
			if errMsg != "" {
				st.errMsg = redactConnectError(errMsg, req.Ticket, req.Token, token)
				a.Sync()
				return
			}
			st.open = false
			st.seq++
			st.clearSecrets()
			// Clear stale manual drafts/errors/refusals and let Setup transition straight to ready.
			a.clearFieldDraft("wrapper.address")
			a.clearFieldDraft("wrapper.token")
			a.clearFieldDraft("wrapper.max_requests_per_second")
			a.su.forceSignIn = false
			a.su.remoteWrapperMode = false
			a.su.rwSaving = false
			a.su.rwSeq++
			a.su.rwErr = ""
			a.Store.AccountNotice(locales.WrapperConnectSuccess(req.Host), false)
			a.Sync()
		})
	}

	if reuseRedeemed {
		saveToken(reusedToken, reusedMaxRPS)
		return
	}

	if req.Ticket != "" {
		if a.Act == nil {
			st.busy = false
			st.errMsg = locales.StoreNotConnected()
			a.Sync()
			return
		}
		a.Act.RedeemWrapperTicket(req.Server, req.Ticket, func(res WrapperRedeemResult) {
			if stale() {
				return
			}
			if res.Err != "" || strings.TrimSpace(res.Token) == "" {
				st.busy = false
				st.errMsg = redactConnectError(wrapperRedeemErrorText(res), req.Ticket, req.Token, res.Token)
				if res.HTTPStatus == http.StatusGone || res.HTTPStatus == http.StatusForbidden || res.HTTPStatus == http.StatusBadRequest {
					st.ticketBurned = true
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

func (a *App) wrapperConnectDialog() {
	a.ensureSignals()
	ui.Watch(a.sig.wrapperConnectOpen.Get, func(open, prev bool) {
		if prev && !open && a.wrapperConnect != nil && a.wrapperConnect.open {
			a.CloseWrapperConnect()
		}
	})
	a.dialogBase(a.sig.wrapperConnectOpen, func(_, panel ui.Element) {
		panel.Key("wrapper-connect-dialog").Label(locales.SetupRemoteWrapperTitle()).Style(a.dialogWidth(460))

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
			_ = a.sig.revWrapperConnect.Get()
			_ = a.sig.revServer.Get()
			_ = a.sig.revConfig.Get()
			_ = a.sig.revConn.Get()
			_ = a.sig.appRuntime.Get()
			st := a.wrapperConnect
			if st == nil || !st.open {
				return dialogSnap{}
			}
			return dialogSnap{
				open:         st.open,
				host:         st.req.Host,
				server:       st.req.Server,
				name:         st.req.Name,
				existingHost: a.currentRemoteWrapperHost(),
				busy:         st.busy,
				backendReady: a.wrapperConnectBackendReady(),
				ticketBurned: st.ticketBurned,
				errMsg:       st.errMsg,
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
					style.FontSize(12.5), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.45),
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
				ui.Icon(icServer).Style(style.FontSize(18), style.TextColor(adaptiveInk.Accent), style.NoShrink(true))
				ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Row().Style(style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
						ui.Text(sn.host).Key("wrapper-connect-host").Style(
							style.FontSize(14.5), style.FontWeight(650),
							style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0),
						)
						if sn.name != "" && !strings.EqualFold(sn.name, sn.host) {
							ui.Text("· "+sn.name).Style(
								style.FontSize(12), style.TextColor(adaptiveInk.Muted),
								style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0),
							)
						}
					})
					uikit.Mono(sn.server, 11.5).Style(
						style.TextColor(adaptiveInk.Muted),
						style.SingleLine(true), style.Ellipsis("…"),
					).Tooltip(sn.server)
				})
			})

			if sn.existingHost != "" {
				warnText := locales.WrapperConnectReplaceWarning(sn.existingHost)
				if strings.EqualFold(sn.existingHost, sn.host) {
					warnText = locales.WrapperConnectUpdateWarning(sn.existingHost)
				}
				uikit.InlineBanner("wrapper-connect-replace", bannerWarn,
					style.Padding(9, 12), style.Align(style.Start),
				).Children(func() {
					ui.Icon(icWarn).Style(style.FontSize(14), style.TextColor(adaptiveInk.Warn), style.NoShrink(true), style.Margin(2, 0, 0, 0))
					ui.Text(warnText).TooltipTruncated().Style(
						style.FontSize(12), style.TextColor(adaptiveInk.Fg), style.LineHeight(1.45),
						style.Grow(1), style.Shrink(1), style.MinWidth(0),
					)
				})
			}

			if !sn.backendReady && !sn.busy {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Spinner().Style(style.FontSize(13), style.TextColor(adaptiveInk.Accent))
					ui.Text(locales.SetupStartingAMDL()).Style(
						style.FontSize(12), style.TextColor(adaptiveInk.Muted),
					)
				})
			}

			if sn.errMsg != "" {
				ui.Text(sn.errMsg).Key("wrapper-connect-error").Style(
					style.FontSize(12.5), style.TextColor(adaptiveInk.Bad), style.LineHeight(1.45),
				)
			}

			ui.Row().Style(style.Gap(8), style.Wrap(true), style.Justify(style.End), style.Padding(4, 0, 0, 0)).Children(func() {
				button(buttonPlain, locales.ActionCancel(), nil).Key("wrapper-connect-cancel").OnClick(func() {
					a.CloseWrapperConnect()
				})
				verb := locales.WrapperConnectAction()
				if sn.busy {
					verb = locales.WrapperConnectConnecting()
				}
				uikit.ButtonRooms(buttonPrimary, verb, nil, sn.busy || !sn.backendReady || sn.ticketBurned,
					locales.WrapperConnectAction(), locales.WrapperConnectConnecting(),
				).Key("wrapper-connect-confirm").OnClick(func() {
					a.confirmWrapperConnect()
				})
			})
		})
	})
}
