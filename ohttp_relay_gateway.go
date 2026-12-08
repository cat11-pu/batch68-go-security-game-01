package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while installing gateway key configurations, accepting
// encapsulated requests and sealing or opening responses.
var (
	ErrBadConfig       = errors.New("key configuration invalid")
	ErrDuplicateConfig = errors.New("key identifier already installed")
	ErrConfigMissing   = errors.New("key configuration not found")
	ErrConfigExpired   = errors.New("key configuration outside validity")
	ErrCipherTooLarge  = errors.New("ciphertext and padding exceed limit")
	ErrBadPadding      = errors.New("padding length invalid")
	ErrReplay          = errors.New("ciphertext digest already accepted")
	ErrUnknownRequest  = errors.New("request context not accepted")
	ErrBadNonce        = errors.New("response nonce invalid")
	ErrNonceReused     = errors.New("response nonce already used")
	ErrContextMismatch = errors.New("response context does not match request")
	ErrDecrypt         = errors.New("response decryption failed")
	ErrBadSnapshot     = errors.New("snapshot rejected")
)

// KeyConfig is one gateway key configuration published to clients.
type KeyConfig struct {
	KeyID     uint32
	KEM       string
	PublicKey []byte
	SymAlg    string
	NotBefore int64
	NotAfter  int64
}

// RequestContext is the client side context pinned for one encapsulated
// request.
type RequestContext struct {
	RequestID string
	KeyID     uint32
	SymAlg    string
	CreatedAt int64
}

// EncapRequest is the opaque request handed to the relay.
type EncapRequest struct {
	KeyID        uint32
	Ciphertext   []byte
	PaddedLength int
}

// ResponseContext binds one fetched response to the original request context.
type ResponseContext struct {
	RequestID string
	KeyID     uint32
	SymAlg    string
	Nonce     []byte
}

// EncapResponse is the sealed response returned through the relay.
type EncapResponse struct {
	KeyID      uint32
	Ciphertext []byte
	Nonce      []byte
}

// GatewayStats counts gateway outcomes since creation.
type GatewayStats struct {
	Accepted int
	Replayed int
	Rejected int
	Fetched  int
	Purged   int
}

// GatewaySnapshot freezes the installed configurations and replay state.
type GatewaySnapshot struct {
	Configs       []KeyConfig
	Pending       []string
	ReplayEntries int
}

// OhttpRelayGateway terminates encapsulated requests, rejects replayed
// ciphertext digests and seals responses with a fresh nonce.
type OhttpRelayGateway struct {
	maxCipherBytes int
	replayWindow   int64
}

// NewOhttpRelayGateway returns a gateway with the given ciphertext and replay
// retention limits.
func NewOhttpRelayGateway(maxCipherBytes int, replayWindow int64) *OhttpRelayGateway {
	return &OhttpRelayGateway{maxCipherBytes: maxCipherBytes, replayWindow: replayWindow}
}

// InstallConfig registers a gateway key configuration.
func (g *OhttpRelayGateway) InstallConfig(cfg KeyConfig) error {
	return errNotImplemented
}

// RotateConfig replaces a configuration for requests encapsulated after the
// rotation.
func (g *OhttpRelayGateway) RotateConfig(cfg KeyConfig, now int64) error {
	return errNotImplemented
}

// ConfigForKey reports the configuration usable at now for a key identifier.
func (g *OhttpRelayGateway) ConfigForKey(id uint32, now int64) (KeyConfig, error) {
	return KeyConfig{}, errNotImplemented
}

// Encapsulate seals a request with the key identifier pinned in ctx.
func (g *OhttpRelayGateway) Encapsulate(ctx RequestContext, payload []byte, padding int, now int64) (EncapRequest, error) {
	return EncapRequest{}, errNotImplemented
}

// RelayFingerprint computes the digest the relay uses to identify one
// encapsulated request without reading it.
func (g *OhttpRelayGateway) RelayFingerprint(req EncapRequest) (string, error) {
	return "", errNotImplemented
}

// Accept decrypts and admits one encapsulated request unless its digest was
// already accepted inside the replay window.
func (g *OhttpRelayGateway) Accept(req EncapRequest, now int64) (RequestContext, error) {
	return RequestContext{}, errNotImplemented
}

// FetchSource binds a source response to an accepted request context.
func (g *OhttpRelayGateway) FetchSource(ctx RequestContext, body []byte) (ResponseContext, error) {
	return ResponseContext{}, errNotImplemented
}

// Respond seals a response with a fresh nonce bound to the request context.
func (g *OhttpRelayGateway) Respond(ctx ResponseContext, body []byte, nonce []byte) (EncapResponse, error) {
	return EncapResponse{}, errNotImplemented
}

// DecryptResponse opens a response using the request context pinned at
// encapsulation time.
func (g *OhttpRelayGateway) DecryptResponse(ctx ResponseContext, resp EncapResponse, now int64) ([]byte, error) {
	return nil, errNotImplemented
}

// ReplayCount reports how many replay entries are retained.
func (g *OhttpRelayGateway) ReplayCount() int {
	return 0
}

// Purge removes replay entries older than the retention window.
func (g *OhttpRelayGateway) Purge(now int64) int {
	return 0
}

// Snapshot freezes the installed configurations and replay entries.
func (g *OhttpRelayGateway) Snapshot() GatewaySnapshot {
	return GatewaySnapshot{}
}

// Stats reports accumulated gateway counters.
func (g *OhttpRelayGateway) Stats() GatewayStats {
	return GatewayStats{}
}
