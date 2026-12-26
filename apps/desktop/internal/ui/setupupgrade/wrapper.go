package setupupgrade

// WrapperConnectRequest holds a validated amdl://wrapper/connect deep link
// awaiting explicit user confirmation before any network I/O or config write.
type WrapperConnectRequest struct {
	Server string // canonical validated base URL (e.g. https://hm.amdl.dev)
	Host   string // authoritative host shown in confirmation UI (e.g. hm.amdl.dev)
	Ticket string // one-time ticket (ticket mode)
	Token  string // static bearer token (direct mode)
	Name   string // optional display label hint only
}

// WrapperRedeemResult reports the outcome of POST <server>/connect/redeem.
type WrapperRedeemResult struct {
	Address      string
	Token        string
	Name         string
	Tier         string
	ServerMaxRPS float64
	HTTPStatus   int
	Err          string
}
