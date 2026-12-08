package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while authenticating requesters, opening datagram tunnels
// and forwarding datagrams.
var (
	ErrBadConfig           = errors.New("invalid gateway configuration")
	ErrBadCredential       = errors.New("credential mismatch")
	ErrUnknownClient       = errors.New("requester not authenticated")
	ErrNotAuthenticated    = errors.New("requester has no authenticated session")
	ErrBadRequest          = errors.New("invalid tunnel request")
	ErrBadEncapsulation    = errors.New("unsupported encapsulation")
	ErrResolveFailed       = errors.New("target cannot be resolved")
	ErrTargetDenied        = errors.New("target address denied by egress policy")
	ErrTunnelQuota         = errors.New("concurrent tunnel quota exhausted")
	ErrUnknownTunnel       = errors.New("tunnel not open")
	ErrBadDatagram         = errors.New("invalid datagram")
	ErrDatagramTooLarge    = errors.New("datagram exceeds byte limit")
	ErrDatagramRate        = errors.New("datagram rate quota exhausted")
	ErrClientByteBudget    = errors.New("requester byte budget exhausted")
	ErrBadPolicyGeneration = errors.New("policy generation not newer")
	ErrBadSnapshot         = errors.New("malformed snapshot")
)

// MasqueConfig carries credentials, denied egress prefixes and the hard limits
// applied to tunnels, datagram rate, datagram bytes, total bytes and idle
// lifetime.
type MasqueConfig struct {
	Credentials           map[string]string
	DeniedPrefixes        []string
	MaxTunnelsPerClient   int
	MaxDatagramsPerSecond int
	MaxDatagramBytes      int
	MaxBytesPerClient     int64
	IdleTimeout           int64
}

// TunnelRequest is one extended CONNECT request for a datagram tunnel.
type TunnelRequest struct {
	ClientID      string
	RequestID     string
	TargetHost    string
	TargetPort    int
	Encapsulation string
}

// UdpTunnel is the state of one established datagram tunnel.
type UdpTunnel struct {
	ID               string
	ClientID         string
	RequestID        string
	TargetHost       string
	TargetPort       int
	PinnedAddress    string
	PolicyGeneration int
	Encapsulation    string
	State            string
	LastActivity     int64
	Datagrams        int
	Bytes            int64
}

// ClientQuota is the quota view shared by every tunnel of one requester.
type ClientQuota struct {
	ClientID            string
	OpenTunnels         int
	DatagramsThisSecond int
	BytesUsed           int64
	Second              int64
}

// MasqueStats reports tunnel, datagram and rejection counters.
type MasqueStats struct {
	Authenticated      int
	Established        int
	Rejected           int
	DatagramsForwarded int
	DatagramsDropped   int
	BytesForwarded     int64
	TunnelsClosed      int
	PolicyDenied       int
	QuotaDenied        int
}

// MasqueConnectUdpGate models the proxy side of CONNECT-UDP: it authenticates
// requesters, pins one resolved target address per tunnel and enforces shared
// per-client quotas.
type MasqueConnectUdpGate struct {
	cfg MasqueConfig
	now int64
	mu  sync.Mutex
}

// NewMasqueConnectUdpGate builds a gateway with the supplied credentials,
// denied prefixes and limits.
func NewMasqueConnectUdpGate(cfg MasqueConfig) (*MasqueConnectUdpGate, error) {
	return nil, errNotImplemented
}

// SetNow moves the logical clock used for rate windows and idle expiry.
func (m *MasqueConnectUdpGate) SetNow(now int64) {
}

// SetResolution records the address list currently resolved for a target host.
func (m *MasqueConnectUdpGate) SetResolution(host string, addresses []string) error {
	return errNotImplemented
}

// SetPolicy installs a newer egress policy generation with its denied
// prefixes.
func (m *MasqueConnectUdpGate) SetPolicy(generation int, deniedPrefixes []string) error {
	return errNotImplemented
}

// Authenticate checks the requester credential and opens a session for it.
func (m *MasqueConnectUdpGate) Authenticate(clientID, credential string) error {
	return errNotImplemented
}

// Establish authenticates the request, applies egress policy, resolves the
// target once, pins the address and opens the tunnel.
func (m *MasqueConnectUdpGate) Establish(req TunnelRequest) (UdpTunnel, error) {
	return UdpTunnel{}, errNotImplemented
}

// SendDatagram forwards one outbound datagram to the pinned address after the
// size, rate and byte checks.
func (m *MasqueConnectUdpGate) SendDatagram(tunnelID string, payload []byte) error {
	return errNotImplemented
}

// ReceiveDatagram forwards one inbound datagram to the requester after the
// size, rate and byte checks.
func (m *MasqueConnectUdpGate) ReceiveDatagram(tunnelID string, payload []byte) error {
	return errNotImplemented
}

// CloseTunnel releases one tunnel and its socket state.
func (m *MasqueConnectUdpGate) CloseTunnel(tunnelID string) error {
	return errNotImplemented
}

// SweepIdle closes the tunnels whose idle lifetime has elapsed and returns
// their identifiers in sorted order.
func (m *MasqueConnectUdpGate) SweepIdle() []string {
	return nil
}

// Tunnel returns the current view of one tunnel.
func (m *MasqueConnectUdpGate) Tunnel(tunnelID string) (UdpTunnel, bool) {
	return UdpTunnel{}, false
}

// PinnedAddress returns the address pinned to one tunnel.
func (m *MasqueConnectUdpGate) PinnedAddress(tunnelID string) (string, error) {
	return "", errNotImplemented
}

// Quota returns the shared quota view of one requester.
func (m *MasqueConnectUdpGate) Quota(clientID string) (ClientQuota, bool) {
	return ClientQuota{}, false
}

// Snapshot serialises tunnels, resolutions, policy, sessions, quotas and
// counters.
func (m *MasqueConnectUdpGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces tunnels, resolutions, policy, sessions, quotas and counters
// from a snapshot.
func (m *MasqueConnectUdpGate) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns tunnel, datagram and rejection counters.
func (m *MasqueConnectUdpGate) Stats() MasqueStats {
	return MasqueStats{}
}
