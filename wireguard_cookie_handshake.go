package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while configuring the handshake state machine, handling
// cookie challenges, rotating keys and restoring snapshots.
var (
	ErrBadConfig         = errors.New("wireguard cookie handshake: invalid configuration")
	ErrBadKey            = errors.New("wireguard cookie handshake: invalid key identifier")
	ErrBadKeyMaterial    = errors.New("wireguard cookie handshake: invalid key material")
	ErrBadValidity       = errors.New("wireguard cookie handshake: invalid key validity window")
	ErrDuplicateKey      = errors.New("wireguard cookie handshake: duplicate key identifier")
	ErrKeyLimit          = errors.New("wireguard cookie handshake: key ring limit reached")
	ErrKeyNotFound       = errors.New("wireguard cookie handshake: key not found")
	ErrKeyExpired        = errors.New("wireguard cookie handshake: key expired")
	ErrNoPendingKey      = errors.New("wireguard cookie handshake: no pending key")
	ErrBadPeer           = errors.New("wireguard cookie handshake: invalid peer identifier")
	ErrBadSource         = errors.New("wireguard cookie handshake: invalid source address")
	ErrBadIndex          = errors.New("wireguard cookie handshake: invalid handshake index")
	ErrBadTimestamp      = errors.New("wireguard cookie handshake: invalid timestamp")
	ErrDuplicateIndex    = errors.New("wireguard cookie handshake: handshake index already in flight")
	ErrUnknownInitiation = errors.New("wireguard cookie handshake: unknown initiation")
	ErrMACMismatch       = errors.New("wireguard cookie handshake: authentication tag mismatch")
	ErrCookieRequired    = errors.New("wireguard cookie handshake: cookie required under load")
	ErrCookieMismatch    = errors.New("wireguard cookie handshake: cookie does not match source")
	ErrCookieExpired     = errors.New("wireguard cookie handshake: cookie expired")
	ErrCookieLimit       = errors.New("wireguard cookie handshake: cookie limit reached")
	ErrReplay            = errors.New("wireguard cookie handshake: handshake replay rejected")
	ErrSessionLimit      = errors.New("wireguard cookie handshake: session limit reached")
	ErrAmplification     = errors.New("wireguard cookie handshake: response budget exhausted")
	ErrBadSnapshot       = errors.New("wireguard cookie handshake: snapshot rejected")
)

// Wire protocol sizes used by the fixed handshake messages.
const (
	KeyMaterialSize       = 32
	CookieValueSize       = 16
	HandshakeInitSize     = 112
	HandshakeResponseSize = 68
	CookieReplySize       = 48
	SnapshotVersion       = 1
)

// Config bounds the handshake state machine. Every field is mandatory and is
// validated by NewWireGuardCookieHandshake.
type Config struct {
	// MaxCookies is the largest number of live source-bound cookies.
	MaxCookies int
	// MaxSessions is the largest number of established sessions.
	MaxSessions int
	// CookieTTL is how long an issued cookie stays valid.
	CookieTTL int64
	// ReplayWindow is the oldest accepted handshake timestamp distance.
	ReplayWindow int64
	// PreviousKeyGrace is how long a rotated-out key remains usable.
	PreviousKeyGrace int64
	// SessionTTL is the lifetime of an established session.
	SessionTTL int64
	// AmplificationFactor caps a response at this multiple of the request.
	AmplificationFactor int
	// ResponseByteBudget is the response byte allowance per BudgetWindow.
	ResponseByteBudget int64
	// BudgetWindow is the refill interval for ResponseByteBudget.
	BudgetWindow int64
}

// SourceAddr identifies the transport source a cookie is bound to.
type SourceAddr struct {
	IP   string
	Port uint16
}

// Valid reports whether both the address and the port are present.
func (s SourceAddr) Valid() bool {
	return false
}

// String renders the source address as a stable cookie binding key.
func (s SourceAddr) String() string {
	return ""
}

// KeyPhase is the position of one key inside the handshake key ring.
type KeyPhase uint8

const (
	// KeyPhasePending is installed but not yet the active send key.
	KeyPhasePending KeyPhase = iota + 1
	// KeyPhaseCurrent is the active handshake key.
	KeyPhaseCurrent
	// KeyPhasePrevious is retained only for the rotation grace period.
	KeyPhasePrevious
	// KeyPhaseRetired is a key that must no longer validate handshakes.
	KeyPhaseRetired
)

// KeyState is the recorded state of one handshake key.
type KeyState struct {
	ID         uint32
	Material   [KeyMaterialSize]byte
	ValidFrom  int64
	ValidUntil int64
	Phase      KeyPhase
	RetiredAt  int64
}

// Cookie is a source-bound challenge value.
type Cookie struct {
	Value     [CookieValueSize]byte
	Source    SourceAddr
	IssuedAt  int64
	ExpiresAt int64
}

// HandshakeInit is the fixed-shape initiation message. MAC1 covers every field
// except MAC1 and MAC2. MAC2 additionally covers the source-bound cookie.
type HandshakeInit struct {
	PeerID      uint32
	SenderIndex uint32
	Ephemeral   [KeyMaterialSize]byte
	Static      [KeyMaterialSize]byte
	Timestamp   int64
	MAC1        [16]byte
	MAC2        [16]byte
}

// Size reports the encoded initiation size.
func (m HandshakeInit) Size() int {
	return 0
}

// HandshakeResponse is the fixed-shape response returned for an accepted
// initiation.
type HandshakeResponse struct {
	LocalIndex  uint32
	RemoteIndex uint32
	PeerID      uint32
	Ephemeral   [KeyMaterialSize]byte
	Timestamp   int64
	MAC1        [16]byte
}

// Size reports the encoded response size.
func (m HandshakeResponse) Size() int {
	return 0
}

// CookieReply carries a sealed source-bound cookie challenge.
type CookieReply struct {
	ReceiverIndex uint32
	Nonce         [12]byte
	Ciphertext    [CookieValueSize + 16]byte
}

// Size reports the encoded cookie reply size.
func (m CookieReply) Size() int {
	return 0
}

// Session is one established handshake session.
type Session struct {
	LocalIndex  uint32
	RemoteIndex uint32
	PeerID      uint32
	Source      SourceAddr
	SendKey     [KeyMaterialSize]byte
	ReceiveKey  [KeyMaterialSize]byte
	CreatedAt   int64
	ExpiresAt   int64
	Epoch       uint64
}

// Snapshot is a frozen copy of the complete handshake state.
type Snapshot struct {
	Version            int
	Config             Config
	CurrentKeyID       uint32
	PreviousKeyID      uint32
	Keys               []KeyState
	Sessions           []Session
	Cookies            []Cookie
	GreatestTimestamps map[uint32]int64
	UnderLoad          bool
	Stats              Stats
}

// Stats reports counters and current resource usage.
type Stats struct {
	CookiesIssued      int
	CookiesActive      int
	CookieReplies      int
	HandshakesAccepted int
	HandshakesRejected int
	ReplaysRejected    int
	CookieRejections   int
	SessionsActive     int
	BytesReceived      int64
	BytesSent          int64
	BudgetExhausted    int
}

// WireGuardCookieHandshake coordinates source-bound cookie challenges,
// handshake replay protection, key rotation and session establishment.
type WireGuardCookieHandshake struct {
	cfg Config
}

// DefaultConfig returns a complete, valid configuration.
func DefaultConfig() Config {
	return Config{}
}

// NewWireGuardCookieHandshake validates cfg and returns an empty handshake
// state machine.
func NewWireGuardCookieHandshake(cfg Config) (*WireGuardCookieHandshake, error) {
	return nil, errNotImplemented
}

// InstallKey registers a key identifier and its material for a validity
// window. The first key becomes current, the next becomes pending.
func (h *WireGuardCookieHandshake) InstallKey(id uint32, material []byte, validFrom, validUntil int64) error {
	return errNotImplemented
}

// RotateKey promotes the pending key to current and moves the old current key
// into the previous-key grace period.
func (h *WireGuardCookieHandshake) RotateKey(now int64) error {
	return errNotImplemented
}

// RetireKeys removes previous and pending keys whose grace or validity ended.
func (h *WireGuardCookieHandshake) RetireKeys(now int64) []uint32 {
	return nil
}

// CurrentKeyID reports the active handshake key identifier.
func (h *WireGuardCookieHandshake) CurrentKeyID() uint32 {
	return 0
}

// PreviousKeyID reports the grace-period handshake key identifier.
func (h *WireGuardCookieHandshake) PreviousKeyID() uint32 {
	return 0
}

// KeyState reports the recorded state of one key.
func (h *WireGuardCookieHandshake) KeyState(id uint32) (KeyState, bool) {
	return KeyState{}, false
}

// IssueCookie returns the live source-bound cookie, issuing one when needed.
func (h *WireGuardCookieHandshake) IssueCookie(source SourceAddr, now int64) (Cookie, error) {
	return Cookie{}, errNotImplemented
}

// BuildInitiation builds a MAC1 and optional MAC2 protected initiation and
// records the sender index as in flight.
func (h *WireGuardCookieHandshake) BuildInitiation(peerID, senderIndex uint32, source SourceAddr, timestamp int64, cookie *Cookie) (HandshakeInit, error) {
	return HandshakeInit{}, errNotImplemented
}

// HandleInitiation validates MAC1, the load-triggered MAC2 cookie, the replay
// window, resource limits and the response budget before returning a response.
func (h *WireGuardCookieHandshake) HandleInitiation(init HandshakeInit, source SourceAddr, now int64) (HandshakeResponse, error) {
	return HandshakeResponse{}, errNotImplemented
}

// CookieReplyFor seals a new source-bound cookie for an in-flight initiation.
func (h *WireGuardCookieHandshake) CookieReplyFor(init HandshakeInit, source SourceAddr, now int64) (CookieReply, error) {
	return CookieReply{}, errNotImplemented
}

// AcceptCookieReply opens a cookie reply only when it is bound to the source
// recorded by the matching initiation.
func (h *WireGuardCookieHandshake) AcceptCookieReply(reply CookieReply, source SourceAddr, now int64) (Cookie, error) {
	return Cookie{}, errNotImplemented
}

// SetUnderLoad switches whether MAC2 cookies are mandatory.
func (h *WireGuardCookieHandshake) SetUnderLoad(load bool) {
}

// UnderLoad reports whether MAC2 cookies are mandatory.
func (h *WireGuardCookieHandshake) UnderLoad() bool {
	return false
}

// Session reports one established session by local index.
func (h *WireGuardCookieHandshake) Session(localIndex uint32) (Session, bool) {
	return Session{}, false
}

// SessionCount reports the number of live sessions.
func (h *WireGuardCookieHandshake) SessionCount() int {
	return 0
}

// RetireSessions removes expired sessions and reports their local indices.
func (h *WireGuardCookieHandshake) RetireSessions(now int64) []uint32 {
	return nil
}

// Snapshot deep-copies the complete handshake state.
func (h *WireGuardCookieHandshake) Snapshot() Snapshot {
	return Snapshot{}
}

// Restore validates a snapshot and replaces the live state atomically. Any
// validation failure leaves the live state unchanged.
func (h *WireGuardCookieHandshake) Restore(snap Snapshot, now int64) error {
	return errNotImplemented
}

// Stats reports counters and current resource usage.
func (h *WireGuardCookieHandshake) Stats() Stats {
	return Stats{}
}
