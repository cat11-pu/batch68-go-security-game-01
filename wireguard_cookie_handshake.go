package task

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
)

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

	maxKeyRingSize = 3
	maxInFlight    = 4096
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
	return strings.TrimSpace(s.IP) != "" && s.Port != 0
}

// String renders the source address as a stable cookie binding key.
func (s SourceAddr) String() string {
	return net.JoinHostPort(strings.TrimSpace(s.IP), strconv.Itoa(int(s.Port)))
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
	return HandshakeInitSize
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
	return HandshakeResponseSize
}

// CookieReply carries a sealed source-bound cookie challenge.
type CookieReply struct {
	ReceiverIndex uint32
	Nonce         [12]byte
	Ciphertext    [CookieValueSize + 16]byte
}

// Size reports the encoded cookie reply size.
func (m CookieReply) Size() int {
	return CookieReplySize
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

type inFlightInitiation struct {
	init    HandshakeInit
	source  SourceAddr
	cookie  *Cookie
	order   uint64
	nonce   [12]byte
	sealed  [CookieValueSize + 16]byte
	chall   Cookie
	challOK bool
}

// WireGuardCookieHandshake coordinates source-bound cookie challenges,
// handshake replay protection, key rotation and session establishment.
type WireGuardCookieHandshake struct {
	mu sync.Mutex

	cfg    Config
	secret [KeyMaterialSize]byte

	keys       []KeyState
	currentID  uint32
	pendingID  uint32
	previousID uint32

	cookies  map[string]Cookie
	sessions map[uint32]Session
	nextSess uint32

	greatest map[uint32]int64
	inFlight map[uint32]*inFlightInitiation

	underLoad bool

	budgetStart     int64
	budgetRemaining int64

	epoch    uint64
	nonceSeq uint64
	stats    Stats
}

// DefaultConfig returns a complete, valid configuration.
func DefaultConfig() Config {
	return Config{
		MaxCookies:          1024,
		MaxSessions:         1024,
		CookieTTL:           60,
		ReplayWindow:        300,
		PreviousKeyGrace:    60,
		SessionTTL:          3600,
		AmplificationFactor: 3,
		ResponseByteBudget:  1 << 20,
		BudgetWindow:        1,
	}
}

func configValid(cfg Config) bool {
	return cfg.MaxCookies > 0 &&
		cfg.MaxSessions > 0 &&
		cfg.CookieTTL > 0 &&
		cfg.ReplayWindow > 0 &&
		cfg.PreviousKeyGrace > 0 &&
		cfg.SessionTTL > 0 &&
		cfg.AmplificationFactor > 0 &&
		cfg.ResponseByteBudget > 0 &&
		cfg.BudgetWindow > 0
}

// NewWireGuardCookieHandshake validates cfg and returns an empty handshake
// state machine.
func NewWireGuardCookieHandshake(cfg Config) (*WireGuardCookieHandshake, error) {
	if !configValid(cfg) {
		return nil, ErrBadConfig
	}
	h := &WireGuardCookieHandshake{
		cfg:      cfg,
		cookies:  make(map[string]Cookie),
		sessions: make(map[uint32]Session),
		nextSess: 1,
		greatest: make(map[uint32]int64),
		inFlight: make(map[uint32]*inFlightInitiation),
		keys:     make([]KeyState, 0, maxKeyRingSize),
		epoch:    1,
		nonceSeq: 1,
	}
	if _, err := rand.Read(h.secret[:]); err != nil {
		h.secret = sha256.Sum256([]byte("wireguard-cookie-handshake-fallback-secret"))
	}
	return h, nil
}

// InstallKey registers a key identifier and its material for a validity
// window. The first key becomes current, the next becomes pending.
func (h *WireGuardCookieHandshake) InstallKey(id uint32, material []byte, validFrom, validUntil int64) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	if id == 0 {
		return ErrBadKey
	}
	if len(material) != KeyMaterialSize {
		return ErrBadKeyMaterial
	}
	if validFrom >= validUntil {
		return ErrBadValidity
	}
	if h.keyIndexLocked(id) >= 0 {
		return ErrDuplicateKey
	}

	phase := KeyPhasePending
	if h.currentID == 0 {
		phase = KeyPhaseCurrent
	} else if h.pendingID != 0 {
		return ErrKeyLimit
	}
	if len(h.keys) >= maxKeyRingSize && h.currentID != 0 && h.pendingID != 0 {
		return ErrKeyLimit
	}

	var mat [KeyMaterialSize]byte
	copy(mat[:], material)
	key := KeyState{
		ID:         id,
		Material:   mat,
		ValidFrom:  validFrom,
		ValidUntil: validUntil,
		Phase:      phase,
	}
	h.keys = append(h.keys, key)
	if phase == KeyPhaseCurrent {
		h.currentID = id
	} else {
		h.pendingID = id
	}
	return nil
}

// RotateKey promotes the pending key to current and moves the old current key
// into the previous-key grace period.
func (h *WireGuardCookieHandshake) RotateKey(now int64) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	if now < 0 {
		return ErrBadTimestamp
	}
	if h.pendingID == 0 {
		return ErrNoPendingKey
	}
	pendingIndex := h.keyIndexLocked(h.pendingID)
	if pendingIndex < 0 {
		return ErrNoPendingKey
	}
	pending := &h.keys[pendingIndex]
	if !keyWindowValid(*pending, now) {
		return ErrKeyExpired
	}

	if h.previousID != 0 {
		prevIndex := h.keyIndexLocked(h.previousID)
		if prevIndex < 0 {
			h.previousID = 0
		} else if now >= h.previousEndLocked(h.keys[prevIndex]) {
			h.removeKeyAtLocked(prevIndex)
		}
	}
	if h.previousID != 0 {
		return ErrKeyLimit
	}

	oldID := h.currentID
	oldIndex := -1
	if oldID != 0 {
		oldIndex = h.keyIndexLocked(oldID)
	}
	if oldIndex >= 0 {
		old := &h.keys[oldIndex]
		if now < old.ValidUntil {
			old.Phase = KeyPhasePrevious
			old.RetiredAt = now
			h.previousID = old.ID
		} else {
			h.removeKeyAtLocked(oldIndex)
			h.previousID = 0
		}
	} else {
		h.previousID = 0
	}

	pendingIndex = h.keyIndexLocked(h.pendingID)
	if pendingIndex < 0 {
		return ErrNoPendingKey
	}
	h.keys[pendingIndex].Phase = KeyPhaseCurrent
	h.keys[pendingIndex].RetiredAt = 0
	h.currentID = h.pendingID
	h.pendingID = 0
	return nil
}

// RetireKeys removes previous and pending keys whose grace or validity ended.
func (h *WireGuardCookieHandshake) RetireKeys(now int64) []uint32 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.retireKeysLocked(now)
}

// CurrentKeyID reports the active handshake key identifier.
func (h *WireGuardCookieHandshake) CurrentKeyID() uint32 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.currentID
}

// PreviousKeyID reports the grace-period handshake key identifier.
func (h *WireGuardCookieHandshake) PreviousKeyID() uint32 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.previousID
}

// KeyState reports the recorded state of one key.
func (h *WireGuardCookieHandshake) KeyState(id uint32) (KeyState, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	index := h.keyIndexLocked(id)
	if index < 0 {
		return KeyState{}, false
	}
	return h.keys[index], true
}

// IssueCookie returns the live source-bound cookie, issuing one when needed.
func (h *WireGuardCookieHandshake) IssueCookie(source SourceAddr, now int64) (Cookie, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !source.Valid() {
		return Cookie{}, ErrBadSource
	}
	if now <= 0 {
		return Cookie{}, ErrBadTimestamp
	}
	return h.issueCookieLocked(source, now)
}

// BuildInitiation builds a MAC1 and optional MAC2 protected initiation and
// records the sender index as in flight.
func (h *WireGuardCookieHandshake) BuildInitiation(peerID, senderIndex uint32, source SourceAddr, timestamp int64, cookie *Cookie) (HandshakeInit, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if peerID == 0 {
		return HandshakeInit{}, ErrBadPeer
	}
	if senderIndex == 0 {
		return HandshakeInit{}, ErrBadIndex
	}
	if !source.Valid() {
		return HandshakeInit{}, ErrBadSource
	}
	if timestamp <= 0 {
		return HandshakeInit{}, ErrBadTimestamp
	}
	if _, exists := h.inFlight[senderIndex]; exists {
		return HandshakeInit{}, ErrDuplicateIndex
	}

	index := h.keyIndexLocked(h.currentID)
	if index < 0 {
		return HandshakeInit{}, ErrKeyNotFound
	}
	key := h.keys[index]
	if !keyWindowValid(key, timestamp) {
		return HandshakeInit{}, ErrKeyExpired
	}
	if cookie != nil {
		if cookie.Source != source {
			return HandshakeInit{}, ErrCookieMismatch
		}
		if timestamp < cookie.IssuedAt || timestamp >= cookie.ExpiresAt {
			return HandshakeInit{}, ErrCookieExpired
		}
	}

	init := HandshakeInit{
		PeerID:      peerID,
		SenderIndex: senderIndex,
		Timestamp:   timestamp,
	}
	ephemeral := h.generateBytesLocked(KeyMaterialSize, "initiation-ephemeral")
	stat := h.generateBytesLocked(KeyMaterialSize, "initiation-static")
	copy(init.Ephemeral[:], ephemeral)
	copy(init.Static[:], stat)
	init.MAC1 = mac16(key.Material[:], initiationMACBase(init))
	if cookie != nil {
		init.MAC2 = mac16(key.Material[:], initiationMAC2Base(init, source, cookie.Value))
	}

	if len(h.inFlight) >= maxInFlight {
		h.evictOldestInFlightLocked()
	}
	var cookieCopy *Cookie
	if cookie != nil {
		c := *cookie
		cookieCopy = &c
	}
	h.nonceSeq++
	h.inFlight[senderIndex] = &inFlightInitiation{
		init:   init,
		source: source,
		cookie: cookieCopy,
		order:  h.nonceSeq,
	}
	return init, nil
}

// HandleInitiation validates MAC1, the load-triggered MAC2 cookie, the replay
// window, resource limits and the response budget before returning a response.
func (h *WireGuardCookieHandshake) HandleInitiation(init HandshakeInit, source SourceAddr, now int64) (HandshakeResponse, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.stats.BytesReceived += int64(init.Size())
	if !source.Valid() {
		return h.rejectLocked(ErrBadSource)
	}
	if init.PeerID == 0 {
		return h.rejectLocked(ErrBadPeer)
	}
	if init.SenderIndex == 0 {
		return h.rejectLocked(ErrBadIndex)
	}
	if now <= 0 || init.Timestamp <= 0 || init.Timestamp > now {
		return h.rejectLocked(ErrBadTimestamp)
	}

	h.cleanupCookiesLocked(now)
	h.retireKeysLocked(now)
	h.retireExpiredSessionsLocked(now)
	h.pruneReplayLocked(now)

	if len(h.keys) == 0 {
		return h.rejectLocked(ErrKeyNotFound)
	}
	keys := h.verifyKeysLocked(now)
	if len(keys) == 0 {
		return h.rejectLocked(ErrKeyExpired)
	}

	base := initiationMACBase(init)
	var matched *KeyState
	for i := range keys {
		want := mac16(keys[i].Material[:], base)
		if hmac.Equal(init.MAC1[:], want[:]) {
			matched = &keys[i]
			break
		}
	}
	if matched == nil {
		return h.rejectLocked(ErrMACMismatch)
	}

	if rec := h.inFlight[init.SenderIndex]; rec != nil && rec.source != source {
		return h.rejectLocked(ErrCookieMismatch)
	}

	replay := now-init.Timestamp > h.cfg.ReplayWindow
	if greatest, ok := h.greatest[init.PeerID]; ok && init.Timestamp <= greatest {
		replay = true
	}
	if replay {
		if h.underLoad && init.MAC2 != ([16]byte{}) {
			if cookie, err := h.cookieForSourceLocked(init, source, now); err == nil {
				want := mac16(matched.Material[:], initiationMAC2Base(init, source, cookie.Value))
				if !hmac.Equal(init.MAC2[:], want[:]) {
					return h.rejectLocked(ErrCookieMismatch)
				}
			}
		}
		return h.rejectLocked(ErrReplay)
	}

	if h.underLoad {
		cookie, recErr := h.cookieForSourceLocked(init, source, now)
		if recErr != nil {
			return h.rejectLocked(recErr)
		}
		want := mac16(matched.Material[:], initiationMAC2Base(init, source, cookie.Value))
		if !hmac.Equal(init.MAC2[:], want[:]) {
			return h.rejectLocked(ErrCookieMismatch)
		}
	}

	if len(h.sessions) >= h.cfg.MaxSessions {
		return h.rejectLocked(ErrSessionLimit)
	}
	if !h.chargeBudgetLocked(now, HandshakeInitSize, HandshakeResponseSize) {
		return h.rejectLocked(ErrAmplification)
	}

	localIndex, ok := h.allocateSessionIndexLocked()
	if !ok {
		h.refundBudgetLocked(HandshakeResponseSize)
		return h.rejectLocked(ErrSessionLimit)
	}

	sendKey := deriveSessionKey(h.secret[:], []byte("send"), matched.Material[:], init, source, localIndex, h.epoch)
	receiveKey := deriveSessionKey(h.secret[:], []byte("receive"), matched.Material[:], init, source, localIndex, h.epoch)
	session := Session{
		LocalIndex:  localIndex,
		RemoteIndex: init.SenderIndex,
		PeerID:      init.PeerID,
		Source:      source,
		SendKey:     sendKey,
		ReceiveKey:  receiveKey,
		CreatedAt:   now,
		ExpiresAt:   addSat(now, h.cfg.SessionTTL),
		Epoch:       h.epoch,
	}
	h.sessions[localIndex] = session
	h.epoch++
	h.greatest[init.PeerID] = init.Timestamp
	h.stats.HandshakesAccepted++
	h.stats.BytesSent += int64(HandshakeResponseSize)
	delete(h.inFlight, init.SenderIndex)

	response := HandshakeResponse{
		LocalIndex:  localIndex,
		RemoteIndex: init.SenderIndex,
		PeerID:      init.PeerID,
		Timestamp:   now,
	}
	ephemeral := h.generateBytesLocked(KeyMaterialSize, "response-ephemeral")
	copy(response.Ephemeral[:], ephemeral)
	response.MAC1 = mac16(sendKey[:], responseMACBase(response))
	return response, nil
}

// CookieReplyFor seals a new source-bound cookie for an in-flight initiation.
func (h *WireGuardCookieHandshake) CookieReplyFor(init HandshakeInit, source SourceAddr, now int64) (CookieReply, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if !source.Valid() {
		return CookieReply{}, ErrBadSource
	}
	if now <= 0 || init.Timestamp <= 0 || init.Timestamp > now {
		return CookieReply{}, ErrBadTimestamp
	}
	if now-init.Timestamp > h.cfg.ReplayWindow {
		return CookieReply{}, ErrReplay
	}
	rec := h.inFlight[init.SenderIndex]
	if rec == nil {
		return CookieReply{}, ErrUnknownInitiation
	}
	if rec.init != init {
		return CookieReply{}, ErrMACMismatch
	}
	if rec.source != source {
		return CookieReply{}, ErrCookieMismatch
	}

	if rec.challOK && rec.chall.ExpiresAt > now {
		if !h.chargeBudgetLocked(now, HandshakeInitSize, CookieReplySize) {
			h.stats.BudgetExhausted++
			return CookieReply{}, ErrAmplification
		}
		h.stats.CookieReplies++
		h.stats.BytesSent += int64(CookieReplySize)
		return CookieReply{ReceiverIndex: init.SenderIndex, Nonce: rec.nonce, Ciphertext: rec.sealed}, nil
	}

	if !h.chargeBudgetLocked(now, HandshakeInitSize, CookieReplySize) {
		h.stats.BudgetExhausted++
		return CookieReply{}, ErrAmplification
	}
	cookie, err := h.issueCookieLocked(source, now)
	if err != nil {
		h.refundBudgetLocked(CookieReplySize)
		return CookieReply{}, err
	}

	h.nonceSeq++
	nonce := h.generateBytesLocked(12, "cookie-nonce")
	var nonceArr [12]byte
	copy(nonceArr[:], nonce)
	sealed := h.sealCookieLocked(cookie, init.SenderIndex, source, nonceArr)
	rec.nonce = nonceArr
	rec.sealed = sealed
	rec.chall = cookie
	rec.challOK = true

	h.stats.CookieReplies++
	h.stats.BytesSent += int64(CookieReplySize)
	return CookieReply{ReceiverIndex: init.SenderIndex, Nonce: nonceArr, Ciphertext: sealed}, nil
}

// AcceptCookieReply opens a cookie reply only when it is bound to the source
// recorded by the matching initiation.
func (h *WireGuardCookieHandshake) AcceptCookieReply(reply CookieReply, source SourceAddr, now int64) (Cookie, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if !source.Valid() {
		return Cookie{}, ErrBadSource
	}
	if now <= 0 {
		return Cookie{}, ErrBadTimestamp
	}
	rec := h.inFlight[reply.ReceiverIndex]
	if rec == nil {
		return Cookie{}, ErrUnknownInitiation
	}
	if rec.source != source {
		return Cookie{}, ErrCookieMismatch
	}
	if !rec.challOK {
		return Cookie{}, ErrUnknownInitiation
	}
	if now >= rec.chall.ExpiresAt {
		h.cleanupCookiesLocked(now)
		return Cookie{}, ErrCookieExpired
	}
	if reply.Nonce != rec.nonce || reply.Ciphertext != rec.sealed {
		return Cookie{}, ErrCookieMismatch
	}
	value, ok := h.openCookieLocked(reply.Ciphertext, reply.Nonce, reply.ReceiverIndex, source)
	if !ok || value != rec.chall.Value {
		return Cookie{}, ErrCookieMismatch
	}
	current, ok := h.cookies[source.String()]
	if !ok {
		return Cookie{}, ErrCookieExpired
	}
	if current.Value != value {
		return Cookie{}, ErrCookieMismatch
	}
	delete(h.inFlight, reply.ReceiverIndex)
	return rec.chall, nil
}

// SetUnderLoad switches whether MAC2 cookies are mandatory.
func (h *WireGuardCookieHandshake) SetUnderLoad(load bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.underLoad = load
}

// UnderLoad reports whether MAC2 cookies are mandatory.
func (h *WireGuardCookieHandshake) UnderLoad() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.underLoad
}

// Session reports one established session by local index.
func (h *WireGuardCookieHandshake) Session(localIndex uint32) (Session, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, ok := h.sessions[localIndex]
	return s, ok
}

// SessionCount reports the number of live sessions.
func (h *WireGuardCookieHandshake) SessionCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.sessions)
}

// RetireSessions removes expired sessions and reports their local indices.
func (h *WireGuardCookieHandshake) RetireSessions(now int64) []uint32 {
	h.mu.Lock()
	defer h.mu.Unlock()
	ids := h.retireExpiredSessionsLocked(now)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// Snapshot deep-copies the complete handshake state.
func (h *WireGuardCookieHandshake) Snapshot() Snapshot {
	h.mu.Lock()
	defer h.mu.Unlock()

	keys := make([]KeyState, len(h.keys))
	copy(keys, h.keys)
	sessions := make([]Session, 0, len(h.sessions))
	for _, session := range h.sessions {
		sessions = append(sessions, session)
	}
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].LocalIndex < sessions[j].LocalIndex })
	cookies := make([]Cookie, 0, len(h.cookies))
	for _, cookie := range h.cookies {
		cookies = append(cookies, cookie)
	}
	sort.Slice(cookies, func(i, j int) bool { return cookies[i].Source.String() < cookies[j].Source.String() })
	greatest := make(map[uint32]int64, len(h.greatest))
	for peer, timestamp := range h.greatest {
		greatest[peer] = timestamp
	}
	return Snapshot{
		Version:            SnapshotVersion,
		Config:             h.cfg,
		CurrentKeyID:       h.currentID,
		PreviousKeyID:      h.previousID,
		Keys:               keys,
		Sessions:           sessions,
		Cookies:            cookies,
		GreatestTimestamps: greatest,
		UnderLoad:          h.underLoad,
		Stats:              h.statsLocked(),
	}
}

type restoreState struct {
	keys       []KeyState
	keysByID   map[uint32]KeyState
	cookies    map[string]Cookie
	sessions   map[uint32]Session
	greatest   map[uint32]int64
	currentID  uint32
	previousID uint32
	pendingID  uint32
	stats      Stats
	underLoad  bool
	epoch      uint64
}

// Restore validates a snapshot and replaces the live state atomically. Any
// validation failure leaves the live state unchanged.
func (h *WireGuardCookieHandshake) Restore(snap Snapshot, now int64) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	state, ok := validateSnapshot(snap, h.cfg, now)
	if !ok {
		return ErrBadSnapshot
	}
	h.keys = state.keys
	h.currentID = state.currentID
	h.previousID = state.previousID
	h.pendingID = state.pendingID
	h.cookies = state.cookies
	h.sessions = state.sessions
	h.greatest = state.greatest
	h.stats = state.stats
	h.underLoad = state.underLoad
	h.epoch = state.epoch
	h.inFlight = make(map[uint32]*inFlightInitiation)
	return nil
}

// Stats reports counters and current resource usage.
func (h *WireGuardCookieHandshake) Stats() Stats {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.statsLocked()
}

func (h *WireGuardCookieHandshake) statsLocked() Stats {
	stats := h.stats
	stats.CookiesActive = len(h.cookies)
	stats.SessionsActive = len(h.sessions)
	return stats
}

func (h *WireGuardCookieHandshake) rejectLocked(err error) (HandshakeResponse, error) {
	h.stats.HandshakesRejected++
	if errors.Is(err, ErrReplay) {
		h.stats.ReplaysRejected++
	}
	if errors.Is(err, ErrCookieRequired) || errors.Is(err, ErrCookieMismatch) || errors.Is(err, ErrCookieExpired) {
		h.stats.CookieRejections++
	}
	if errors.Is(err, ErrAmplification) {
		h.stats.BudgetExhausted++
	}
	return HandshakeResponse{}, err
}

func (h *WireGuardCookieHandshake) cookieForSourceLocked(init HandshakeInit, source SourceAddr, now int64) (Cookie, error) {
	if init.MAC2 == ([16]byte{}) {
		return Cookie{}, ErrCookieRequired
	}
	cookie, ok := h.cookies[source.String()]
	if !ok {
		if rec := h.inFlight[init.SenderIndex]; rec != nil && rec.cookie != nil && rec.cookie.Source == source && now >= rec.cookie.ExpiresAt {
			return Cookie{}, ErrCookieExpired
		}
		return Cookie{}, ErrCookieRequired
	}
	if now >= cookie.ExpiresAt {
		delete(h.cookies, source.String())
		return Cookie{}, ErrCookieExpired
	}
	return cookie, nil
}

func (h *WireGuardCookieHandshake) issueCookieLocked(source SourceAddr, now int64) (Cookie, error) {
	h.cleanupCookiesLocked(now)
	key := source.String()
	if cookie, ok := h.cookies[key]; ok {
		return cookie, nil
	}
	if len(h.cookies) >= h.cfg.MaxCookies {
		return Cookie{}, ErrCookieLimit
	}
	h.nonceSeq++
	valueBytes := h.generateBytesLocked(CookieValueSize, "cookie-value-"+key)
	var value [CookieValueSize]byte
	copy(value[:], valueBytes)
	cookie := Cookie{
		Value:     value,
		Source:    source,
		IssuedAt:  now,
		ExpiresAt: addSat(now, h.cfg.CookieTTL),
	}
	h.cookies[key] = cookie
	h.stats.CookiesIssued++
	return cookie, nil
}

func (h *WireGuardCookieHandshake) cleanupCookiesLocked(now int64) {
	for key, cookie := range h.cookies {
		if now >= cookie.ExpiresAt {
			delete(h.cookies, key)
		}
	}
}

func (h *WireGuardCookieHandshake) retireExpiredSessionsLocked(now int64) []uint32 {
	removed := make([]uint32, 0)
	for id, session := range h.sessions {
		if now >= session.ExpiresAt {
			delete(h.sessions, id)
			removed = append(removed, id)
		}
	}
	return removed
}

func (h *WireGuardCookieHandshake) keyIndexLocked(id uint32) int {
	for i := range h.keys {
		if h.keys[i].ID == id {
			return i
		}
	}
	return -1
}

func (h *WireGuardCookieHandshake) removeKeyAtLocked(index int) {
	if index < 0 || index >= len(h.keys) {
		return
	}
	key := h.keys[index]
	switch key.Phase {
	case KeyPhaseCurrent:
		if h.currentID == key.ID {
			h.currentID = 0
		}
	case KeyPhasePending:
		if h.pendingID == key.ID {
			h.pendingID = 0
		}
	case KeyPhasePrevious:
		if h.previousID == key.ID {
			h.previousID = 0
		}
	}
	h.keys = append(h.keys[:index], h.keys[index+1:]...)
}

func (h *WireGuardCookieHandshake) previousEndLocked(key KeyState) int64 {
	end := addSat(key.RetiredAt, h.cfg.PreviousKeyGrace)
	if key.ValidUntil < end {
		return key.ValidUntil
	}
	return end
}

func (h *WireGuardCookieHandshake) retireKeysLocked(now int64) []uint32 {
	removed := make([]uint32, 0)
	for i := len(h.keys) - 1; i >= 0; i-- {
		key := h.keys[i]
		remove := false
		switch key.Phase {
		case KeyPhasePending:
			remove = now >= key.ValidUntil
		case KeyPhasePrevious:
			remove = now >= h.previousEndLocked(key)
		}
		if remove {
			removed = append(removed, key.ID)
			h.removeKeyAtLocked(i)
		}
	}
	sort.Slice(removed, func(i, j int) bool { return removed[i] < removed[j] })
	return removed
}

func (h *WireGuardCookieHandshake) verifyKeysLocked(now int64) []KeyState {
	keys := make([]KeyState, 0, 2)
	if index := h.keyIndexLocked(h.currentID); index >= 0 && keyWindowValid(h.keys[index], now) {
		keys = append(keys, h.keys[index])
	}
	if index := h.keyIndexLocked(h.previousID); index >= 0 {
		key := h.keys[index]
		if now >= key.ValidFrom && now < key.ValidUntil && now < h.previousEndLocked(key) {
			keys = append(keys, key)
		}
	}
	return keys
}

func keyWindowValid(key KeyState, now int64) bool {
	return now >= key.ValidFrom && now < key.ValidUntil
}

func (h *WireGuardCookieHandshake) chargeBudgetLocked(now int64, requestSize, responseSize int) bool {
	amplificationCap := int64(math.MaxInt64)
	if int64(h.cfg.AmplificationFactor) <= math.MaxInt64/int64(requestSize) {
		amplificationCap = int64(h.cfg.AmplificationFactor) * int64(requestSize)
	}
	if int64(responseSize) > amplificationCap {
		return false
	}
	if h.budgetStart == 0 || (now >= h.budgetStart && now-h.budgetStart >= h.cfg.BudgetWindow) {
		h.budgetStart = now
		h.budgetRemaining = h.cfg.ResponseByteBudget
	}
	if h.budgetRemaining < int64(responseSize) {
		return false
	}
	h.budgetRemaining -= int64(responseSize)
	return true
}

func (h *WireGuardCookieHandshake) refundBudgetLocked(size int) {
	h.budgetRemaining += int64(size)
	if h.budgetRemaining > h.cfg.ResponseByteBudget {
		h.budgetRemaining = h.cfg.ResponseByteBudget
	}
}

func (h *WireGuardCookieHandshake) allocateSessionIndexLocked() (uint32, bool) {
	attempts := len(h.sessions) + 1
	if h.nextSess == 0 {
		h.nextSess = 1
	}
	for i := 0; i < attempts; i++ {
		id := h.nextSess
		h.nextSess = id + 1
		if h.nextSess == 0 {
			h.nextSess = 1
		}
		if _, exists := h.sessions[id]; !exists {
			return id, true
		}
	}
	return 0, false
}

func (h *WireGuardCookieHandshake) evictOldestInFlightLocked() {
	var oldestID uint32
	var oldestOrder uint64
	first := true
	for id, rec := range h.inFlight {
		if first || rec.order < oldestOrder {
			first = false
			oldestID = id
			oldestOrder = rec.order
		}
	}
	if !first {
		delete(h.inFlight, oldestID)
	}
}

func (h *WireGuardCookieHandshake) pruneReplayLocked(now int64) {
	if len(h.greatest) <= 1024 {
		return
	}
	floor := int64(0)
	if now > h.cfg.ReplayWindow {
		floor = now - h.cfg.ReplayWindow
	}
	for peer, timestamp := range h.greatest {
		if timestamp < floor {
			delete(h.greatest, peer)
		}
	}
}

func (h *WireGuardCookieHandshake) generateBytesLocked(size int, label string) []byte {
	out := make([]byte, 0, size)
	var counter [8]byte
	for block := uint64(1); len(out) < size; block++ {
		binary.BigEndian.PutUint64(counter[:], h.nonceSeq+block)
		mac := hmacSum(h.secret[:], []byte(label), counter[:])
		out = append(out, mac...)
	}
	h.nonceSeq += 2
	return out[:size]
}

func (h *WireGuardCookieHandshake) sealCookieLocked(cookie Cookie, receiver uint32, source SourceAddr, nonce [12]byte) [CookieValueSize + 16]byte {
	var receiverBytes [4]byte
	binary.BigEndian.PutUint32(receiverBytes[:], receiver)
	key := hmacSum(h.secret[:], []byte("cookie-seal-key"), nonce[:], receiverBytes[:], []byte(source.String()))
	stream := hmacSum(key, []byte("cookie-stream"))
	var sealed [CookieValueSize + 16]byte
	for i := 0; i < CookieValueSize; i++ {
		sealed[i] = cookie.Value[i] ^ stream[i]
	}
	tag := hmacSum(key, []byte("cookie-tag"), sealed[:CookieValueSize], nonce[:], receiverBytes[:], []byte(source.String()))
	copy(sealed[CookieValueSize:], tag[:16])
	return sealed
}

func (h *WireGuardCookieHandshake) openCookieLocked(sealed [CookieValueSize + 16]byte, nonce [12]byte, receiver uint32, source SourceAddr) ([CookieValueSize]byte, bool) {
	var value [CookieValueSize]byte
	var receiverBytes [4]byte
	binary.BigEndian.PutUint32(receiverBytes[:], receiver)
	key := hmacSum(h.secret[:], []byte("cookie-seal-key"), nonce[:], receiverBytes[:], []byte(source.String()))
	tag := hmacSum(key, []byte("cookie-tag"), sealed[:CookieValueSize], nonce[:], receiverBytes[:], []byte(source.String()))
	if !hmac.Equal(sealed[CookieValueSize:], tag[:16]) {
		return value, false
	}
	stream := hmacSum(key, []byte("cookie-stream"))
	for i := 0; i < CookieValueSize; i++ {
		value[i] = sealed[i] ^ stream[i]
	}
	return value, true
}

func initiationMACBase(init HandshakeInit) []byte {
	base := make([]byte, 0, HandshakeInitSize-32)
	var buf [8]byte
	binary.BigEndian.PutUint32(buf[:4], init.PeerID)
	base = append(base, buf[:4]...)
	binary.BigEndian.PutUint32(buf[:4], init.SenderIndex)
	base = append(base, buf[:4]...)
	base = append(base, init.Ephemeral[:]...)
	base = append(base, init.Static[:]...)
	binary.BigEndian.PutUint64(buf[:8], uint64(init.Timestamp))
	base = append(base, buf[:8]...)
	return base
}

func initiationMAC2Base(init HandshakeInit, source SourceAddr, cookie [CookieValueSize]byte) []byte {
	base := initiationMACBase(init)
	base = append(base, init.MAC1[:]...)
	sourceKey := source.String()
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(sourceKey)))
	base = append(base, size[:]...)
	base = append(base, sourceKey...)
	base = append(base, cookie[:]...)
	return base
}

func responseMACBase(response HandshakeResponse) []byte {
	base := make([]byte, 0, HandshakeResponseSize-16)
	var buf [8]byte
	binary.BigEndian.PutUint32(buf[:4], response.LocalIndex)
	base = append(base, buf[:4]...)
	binary.BigEndian.PutUint32(buf[:4], response.RemoteIndex)
	base = append(base, buf[:4]...)
	binary.BigEndian.PutUint32(buf[:4], response.PeerID)
	base = append(base, buf[:4]...)
	base = append(base, response.Ephemeral[:]...)
	binary.BigEndian.PutUint64(buf[:8], uint64(response.Timestamp))
	base = append(base, buf[:8]...)
	return base
}

func deriveSessionKey(secret, label, material []byte, init HandshakeInit, source SourceAddr, localIndex uint32, epoch uint64) [KeyMaterialSize]byte {
	base := initiationMACBase(init)
	var buf [8]byte
	binary.BigEndian.PutUint32(buf[:4], localIndex)
	base = append(base, buf[:4]...)
	binary.BigEndian.PutUint64(buf[:8], epoch)
	base = append(base, buf[:8]...)
	base = append(base, []byte(source.String())...)
	sum := hmacSum(secret, []byte(label), material, base)
	var key [KeyMaterialSize]byte
	copy(key[:], sum[:KeyMaterialSize])
	return key
}

func mac16(key, msg []byte) [16]byte {
	sum := hmacSum(key, msg)
	var out [16]byte
	copy(out[:], sum[:16])
	return out
}

func hmacSum(key []byte, parts ...[]byte) []byte {
	mac := hmac.New(sha256.New, key)
	for _, part := range parts {
		_, _ = mac.Write(part)
	}
	return mac.Sum(nil)
}

func addSat(a, b int64) int64 {
	if b <= 0 {
		return a
	}
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

func validateSnapshot(snap Snapshot, liveConfig Config, now int64) (restoreState, bool) {
	var state restoreState
	if snap.Version != SnapshotVersion || snap.Config != liveConfig || now < 0 {
		return state, false
	}
	if len(snap.Keys) > maxKeyRingSize || len(snap.Cookies) > liveConfig.MaxCookies || len(snap.Sessions) > liveConfig.MaxSessions {
		return state, false
	}

	state.keys = make([]KeyState, len(snap.Keys))
	copy(state.keys, snap.Keys)
	state.keysByID = make(map[uint32]KeyState, len(state.keys))
	currentCount, pendingCount, previousCount := 0, 0, 0
	for _, key := range state.keys {
		if key.ID == 0 || key.ValidFrom >= key.ValidUntil || key.ValidUntil <= now {
			return state, false
		}
		if _, exists := state.keysByID[key.ID]; exists {
			return state, false
		}
		state.keysByID[key.ID] = key
		switch key.Phase {
		case KeyPhaseCurrent:
			currentCount++
			if key.RetiredAt != 0 {
				return state, false
			}
		case KeyPhasePending:
			pendingCount++
			if key.RetiredAt != 0 {
				return state, false
			}
		case KeyPhasePrevious:
			previousCount++
			if key.RetiredAt <= 0 || key.RetiredAt > now {
				return state, false
			}
			end := addSat(key.RetiredAt, liveConfig.PreviousKeyGrace)
			if key.ValidUntil < end {
				end = key.ValidUntil
			}
			if end <= now {
				return state, false
			}
		default:
			return state, false
		}
	}
	if currentCount > 1 || pendingCount > 1 || previousCount > 1 {
		return state, false
	}
	if len(state.keys) > 0 && currentCount != 1 {
		return state, false
	}
	if snap.CurrentKeyID != 0 {
		key, exists := state.keysByID[snap.CurrentKeyID]
		if !exists || key.Phase != KeyPhaseCurrent {
			return state, false
		}
	} else if currentCount != 0 {
		return state, false
	}
	if snap.PreviousKeyID != 0 {
		key, exists := state.keysByID[snap.PreviousKeyID]
		if !exists || key.Phase != KeyPhasePrevious {
			return state, false
		}
	} else if previousCount != 0 {
		return state, false
	}
	state.currentID = snap.CurrentKeyID
	state.previousID = snap.PreviousKeyID
	for _, key := range state.keys {
		if key.Phase == KeyPhasePending {
			state.pendingID = key.ID
			break
		}
	}

	state.cookies = make(map[string]Cookie, len(snap.Cookies))
	for _, cookie := range snap.Cookies {
		if !cookie.Source.Valid() || cookie.Value == ([CookieValueSize]byte{}) ||
			cookie.IssuedAt <= 0 || cookie.IssuedAt > now || cookie.IssuedAt >= cookie.ExpiresAt || cookie.ExpiresAt <= now {
			return state, false
		}
		key := cookie.Source.String()
		if _, exists := state.cookies[key]; exists {
			return state, false
		}
		state.cookies[key] = cookie
	}

	state.sessions = make(map[uint32]Session, len(snap.Sessions))
	if len(snap.Sessions) > 0 && state.currentID == 0 {
		return state, false
	}
	type remoteKey struct {
		peer   uint32
		remote uint32
	}
	remotes := make(map[remoteKey]struct{}, len(snap.Sessions))
	maxEpoch := uint64(0)
	for _, session := range snap.Sessions {
		if session.LocalIndex == 0 || session.RemoteIndex == 0 || session.PeerID == 0 || !session.Source.Valid() ||
			session.CreatedAt <= 0 || session.CreatedAt > now || session.CreatedAt >= session.ExpiresAt || session.ExpiresAt <= now {
			return state, false
		}
		if _, exists := state.sessions[session.LocalIndex]; exists {
			return state, false
		}
		rk := remoteKey{peer: session.PeerID, remote: session.RemoteIndex}
		if _, exists := remotes[rk]; exists {
			return state, false
		}
		remotes[rk] = struct{}{}
		state.sessions[session.LocalIndex] = session
		if session.Epoch > maxEpoch {
			maxEpoch = session.Epoch
		}
	}
	state.epoch = maxEpoch + 1
	if state.epoch == 0 {
		state.epoch = 1
	}

	state.greatest = make(map[uint32]int64, len(snap.GreatestTimestamps))
	for peer, timestamp := range snap.GreatestTimestamps {
		if peer == 0 || timestamp <= 0 || timestamp > now {
			return state, false
		}
		state.greatest[peer] = timestamp
	}

	if snap.Stats.CookiesIssued < 0 || snap.Stats.CookiesActive < 0 || snap.Stats.CookieReplies < 0 ||
		snap.Stats.HandshakesAccepted < 0 || snap.Stats.HandshakesRejected < 0 || snap.Stats.ReplaysRejected < 0 ||
		snap.Stats.CookieRejections < 0 || snap.Stats.SessionsActive < 0 || snap.Stats.BytesReceived < 0 ||
		snap.Stats.BytesSent < 0 || snap.Stats.BudgetExhausted < 0 {
		return state, false
	}
	if snap.Stats.CookiesActive != len(state.cookies) || snap.Stats.SessionsActive != len(state.sessions) {
		return state, false
	}
	state.stats = snap.Stats
	state.underLoad = snap.UnderLoad
	return state, true
}
