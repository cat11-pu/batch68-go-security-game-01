package task

import (
	"bytes"
	"container/heap"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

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

const (
	ohttpAES128GCM        = "aes-128-gcm"
	ohttpX25519           = "x25519"
	ohttpFingerprintHex   = 64
	ohttpResponseNonceLen = 12
	ohttpNonceTTLSeconds  = int64(300)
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

type requestBinding struct {
	context   RequestContext
	createdAt int64
	expiresAt int64
}

type replayEntry struct {
	digest     string
	requestID  string
	acceptedAt int64
	expiresAt  int64
	context    RequestContext
	config     KeyConfig
}

type acceptedRequest struct {
	context    RequestContext
	digest     string
	acceptedAt int64
	expiresAt  int64
	config     KeyConfig
}

type responseNonceRecord struct {
	context   ResponseContext
	expiresAt int64
}

type replayExpiryItem struct {
	digest    string
	requestID string
	record    *acceptedRequest
	expiresAt int64
	index     int
}

type replayExpiryHeap []*replayExpiryItem

func (h replayExpiryHeap) Len() int { return len(h) }

func (h replayExpiryHeap) Less(i, j int) bool { return h[i].expiresAt < h[j].expiresAt }

func (h replayExpiryHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].index = i
	h[j].index = j
}

func (h *replayExpiryHeap) Push(value any) {
	item := value.(*replayExpiryItem)
	item.index = len(*h)
	*h = append(*h, item)
}

func (h *replayExpiryHeap) Pop() any {
	old := *h
	n := len(old)
	item := old[n-1]
	old[n-1] = nil
	item.index = -1
	*h = old[:n-1]
	return item
}

type bindingExpiryItem struct {
	digest    string
	binding   *requestBinding
	expiresAt int64
	index     int
}

type bindingExpiryHeap []*bindingExpiryItem

func (h bindingExpiryHeap) Len() int { return len(h) }

func (h bindingExpiryHeap) Less(i, j int) bool { return h[i].expiresAt < h[j].expiresAt }

func (h bindingExpiryHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].index = i
	h[j].index = j
}

func (h *bindingExpiryHeap) Push(value any) {
	item := value.(*bindingExpiryItem)
	item.index = len(*h)
	*h = append(*h, item)
}

func (h *bindingExpiryHeap) Pop() any {
	old := *h
	n := len(old)
	item := old[n-1]
	old[n-1] = nil
	item.index = -1
	*h = old[:n-1]
	return item
}

type nonceQueueItem struct {
	key       string
	expiresAt int64
}

// OhttpRelayGateway terminates encapsulated requests, rejects replayed
// ciphertext digests and seals responses with a fresh nonce.
type OhttpRelayGateway struct {
	mu             sync.Mutex
	maxCipherBytes int
	replayWindow   int64
	configs        map[uint32]KeyConfig
	configOrder    []uint32
	bindings       map[string]*requestBinding
	replay         map[string]*replayEntry
	replayQueue    replayExpiryHeap
	bindingQueue   bindingExpiryHeap
	accepted       map[string]*acceptedRequest
	nonces         map[string]*responseNonceRecord
	nonceQueue     []nonceQueueItem
	nonceHead      int
	stats          GatewayStats
	masterSecret   []byte
}

// NewOhttpRelayGateway returns a gateway with the given ciphertext and replay
// retention limits.
func NewOhttpRelayGateway(maxCipherBytes int, replayWindow int64) *OhttpRelayGateway {
	if maxCipherBytes < 0 {
		maxCipherBytes = 0
	}
	if replayWindow < 0 {
		replayWindow = 0
	}
	master := make([]byte, 32)
	if _, err := rand.Read(master); err != nil {
		for i := range master {
			master[i] = byte(i + 1)
		}
	}
	return &OhttpRelayGateway{
		maxCipherBytes: maxCipherBytes,
		replayWindow:   replayWindow,
		configs:        make(map[uint32]KeyConfig),
		bindings:       make(map[string]*requestBinding),
		replay:         make(map[string]*replayEntry),
		accepted:       make(map[string]*acceptedRequest),
		nonces:         make(map[string]*responseNonceRecord),
		masterSecret:   master,
	}
}

// InstallConfig registers a gateway key configuration.
func (g *OhttpRelayGateway) InstallConfig(cfg KeyConfig) error {
	if err := validateKeyConfig(cfg); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if _, exists := g.configs[cfg.KeyID]; exists {
		return ErrDuplicateConfig
	}
	g.configs[cfg.KeyID] = cloneKeyConfig(cfg)
	g.configOrder = append(g.configOrder, cfg.KeyID)
	return nil
}

// RotateConfig replaces a configuration for requests encapsulated after the
// rotation.
func (g *OhttpRelayGateway) RotateConfig(cfg KeyConfig, now int64) error {
	if err := validateKeyConfig(cfg); err != nil {
		return err
	}
	if !configUsableAt(cfg, now) {
		return ErrConfigExpired
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if old, exists := g.configs[cfg.KeyID]; exists && cfg.NotBefore < old.NotBefore {
		return ErrBadConfig
	}
	_, existed := g.configs[cfg.KeyID]
	g.configs[cfg.KeyID] = cloneKeyConfig(cfg)
	if !existed {
		g.configOrder = append(g.configOrder, cfg.KeyID)
	}
	return nil
}

// ConfigForKey reports the configuration usable at now for a key identifier.
func (g *OhttpRelayGateway) ConfigForKey(id uint32, now int64) (KeyConfig, error) {
	g.mu.Lock()
	cfg, ok := g.configs[id]
	g.mu.Unlock()
	if !ok {
		return KeyConfig{}, ErrConfigMissing
	}
	if !configUsableAt(cfg, now) {
		return KeyConfig{}, ErrConfigExpired
	}
	return cloneKeyConfig(cfg), nil
}

// Encapsulate seals a request with the key identifier pinned in ctx.
func (g *OhttpRelayGateway) Encapsulate(ctx RequestContext, payload []byte, padding int, now int64) (EncapRequest, error) {
	if padding < 0 {
		return EncapRequest{}, ErrBadPadding
	}
	if len(payload) > g.maxCipherBytes || padding > g.maxCipherBytes-len(payload) {
		return EncapRequest{}, ErrCipherTooLarge
	}
	if ctx.KeyID == 0 {
		return EncapRequest{}, ErrBadConfig
	}

	g.mu.Lock()
	cfg, ok := g.configs[ctx.KeyID]
	g.mu.Unlock()
	if !ok {
		return EncapRequest{}, ErrConfigMissing
	}
	if ctx.SymAlg != "" && cfg.SymAlg != "" && ctx.SymAlg != cfg.SymAlg {
		return EncapRequest{}, ErrBadConfig
	}
	if !configUsableAt(cfg, now) {
		return EncapRequest{}, ErrConfigExpired
	}

	pinned := cloneRequestContext(ctx)
	if strings.TrimSpace(pinned.RequestID) == "" {
		pinned.RequestID = newRandomIdentifier("req-")
	}
	paddedLength := len(payload) + padding
	padded := make([]byte, 0, paddedLength)
	padded = append(padded, payload...)
	if padding > 0 {
		paddingBytes := make([]byte, padding)
		if _, err := rand.Read(paddingBytes); err != nil {
			for i := range paddingBytes {
				paddingBytes[i] = byte(i)
			}
		}
		padded = append(padded, paddingBytes...)
	}

	requestKey := g.deriveRequestKey(cfg, pinned, now)
	ciphertext := ohttpStreamXOR(padded, requestKey, "ohttp-request-v1")
	digest := fingerprintCiphertext(ciphertext)
	expiresAt := now + g.replayWindow

	g.mu.Lock()
	g.expireBindingsLocked(now)
	binding := &requestBinding{context: pinned, createdAt: now, expiresAt: expiresAt}
	g.bindings[digest] = binding
	heap.Push(&g.bindingQueue, &bindingExpiryItem{digest: digest, binding: binding, expiresAt: expiresAt})
	g.mu.Unlock()

	return EncapRequest{KeyID: ctx.KeyID, Ciphertext: ciphertext, PaddedLength: paddedLength}, nil
}

// RelayFingerprint computes the digest the relay uses to identify one
// encapsulated request without reading it.
func (g *OhttpRelayGateway) RelayFingerprint(req EncapRequest) (string, error) {
	if req.PaddedLength < 0 || len(req.Ciphertext) != req.PaddedLength {
		return "", ErrBadPadding
	}
	return fingerprintCiphertext(req.Ciphertext), nil
}

// Accept decrypts and admits one encapsulated request unless its digest was
// already accepted inside the replay window.
func (g *OhttpRelayGateway) Accept(req EncapRequest, now int64) (RequestContext, error) {
	digest, err := g.RelayFingerprint(req)
	if err != nil {
		return RequestContext{}, err
	}
	if req.PaddedLength > g.maxCipherBytes {
		return RequestContext{}, ErrCipherTooLarge
	}
	if req.KeyID == 0 {
		return RequestContext{}, ErrBadConfig
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.expireReplayLocked(now)
	g.expireBindingsLocked(now)

	if _, ok := g.replay[digest]; ok {
		g.stats.Replayed++
		g.stats.Rejected++
		return RequestContext{}, ErrReplay
	}

	cfg, ok := g.configs[req.KeyID]
	if !ok {
		g.stats.Rejected++
		return RequestContext{}, ErrConfigMissing
	}
	if !configUsableAt(cfg, now) {
		g.stats.Rejected++
		return RequestContext{}, ErrConfigExpired
	}

	ctx := g.resolveContextLocked(digest, req, cfg, now)
	if ctx.KeyID != req.KeyID || strings.TrimSpace(ctx.RequestID) == "" {
		g.stats.Rejected++
		return RequestContext{}, ErrDecrypt
	}
	if ctx.SymAlg != "" && cfg.SymAlg != "" && ctx.SymAlg != cfg.SymAlg {
		g.stats.Rejected++
		return RequestContext{}, ErrBadConfig
	}

	expiresAt := now + g.replayWindow
	acceptedRecord := &acceptedRequest{
		context:    cloneRequestContext(ctx),
		digest:     digest,
		acceptedAt: now,
		expiresAt:  expiresAt,
		config:     cloneKeyConfig(cfg),
	}
	g.replay[digest] = &replayEntry{
		digest:     digest,
		requestID:  ctx.RequestID,
		acceptedAt: now,
		expiresAt:  expiresAt,
		context:    cloneRequestContext(ctx),
		config:     cloneKeyConfig(cfg),
	}
	g.accepted[ctx.RequestID] = acceptedRecord
	heap.Push(&g.replayQueue, &replayExpiryItem{
		digest:    digest,
		requestID: ctx.RequestID,
		record:    acceptedRecord,
		expiresAt: expiresAt,
	})
	g.stats.Accepted++
	return cloneRequestContext(ctx), nil
}

// FetchSource binds a source response to an accepted request context.
func (g *OhttpRelayGateway) FetchSource(ctx RequestContext, body []byte) (ResponseContext, error) {
	_ = body
	if strings.TrimSpace(ctx.RequestID) == "" || ctx.KeyID == 0 {
		return ResponseContext{}, ErrUnknownRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	record, ok := g.accepted[ctx.RequestID]
	if !ok || !requestContextEqual(record.context, ctx) {
		return ResponseContext{}, ErrUnknownRequest
	}

	g.stats.Fetched++
	return ResponseContext{
		RequestID: ctx.RequestID,
		KeyID:     ctx.KeyID,
		SymAlg:    ctx.SymAlg,
	}, nil
}

// Respond seals a response with a fresh nonce bound to the request context.
func (g *OhttpRelayGateway) Respond(ctx ResponseContext, body []byte, nonce []byte) (EncapResponse, error) {
	if len(nonce) == 0 {
		return EncapResponse{}, ErrBadNonce
	}
	if strings.TrimSpace(ctx.RequestID) == "" || ctx.KeyID == 0 {
		return EncapResponse{}, ErrUnknownRequest
	}

	g.mu.Lock()
	pinnedConfig, err := g.pinnedConfigForResponseLocked(ctx)
	if err != nil {
		g.mu.Unlock()
		return EncapResponse{}, err
	}
	nonceKey := responseNonceKey(nonce)
	nowUnix := time.Now().Unix()
	g.expireNoncesLocked(nowUnix)
	if record, ok := g.nonces[nonceKey]; ok && nowUnix < record.expiresAt {
		g.mu.Unlock()
		return EncapResponse{}, ErrNonceReused
	}
	g.nonces[nonceKey] = &responseNonceRecord{
		context:   cloneResponseContext(ctx, nonce),
		expiresAt: nowUnix + ohttpNonceTTLSeconds,
	}
	g.nonceQueue = append(g.nonceQueue, nonceQueueItem{key: nonceKey, expiresAt: nowUnix + ohttpNonceTTLSeconds})
	g.compactNonceQueueLocked()
	g.mu.Unlock()

	sealed, err := sealResponse(body, pinnedConfig, ctx, nonce, g.masterSecret)
	if err != nil {
		return EncapResponse{}, ErrDecrypt
	}
	return EncapResponse{KeyID: ctx.KeyID, Ciphertext: sealed, Nonce: append([]byte(nil), nonce...)}, nil
}

// DecryptResponse opens a response using the request context pinned at
// encapsulation time.
func (g *OhttpRelayGateway) DecryptResponse(ctx ResponseContext, resp EncapResponse, now int64) ([]byte, error) {
	if len(resp.Nonce) == 0 {
		return nil, ErrBadNonce
	}
	if strings.TrimSpace(ctx.RequestID) == "" || ctx.KeyID == 0 {
		return nil, ErrContextMismatch
	}
	if resp.KeyID != ctx.KeyID {
		return nil, ErrContextMismatch
	}
	if len(ctx.Nonce) != 0 && !bytes.Equal(resp.Nonce, ctx.Nonce) {
		return nil, ErrContextMismatch
	}

	g.mu.Lock()
	nonceRecord, nonceKnown := g.nonces[responseNonceKey(resp.Nonce)]
	if nonceKnown && !responseContextEqual(nonceRecord.context, ctx) {
		g.mu.Unlock()
		return nil, ErrContextMismatch
	}

	cfg, err := g.pinnedConfigForResponseLocked(ctx)
	if err != nil {
		g.mu.Unlock()
		return nil, err
	}
	g.mu.Unlock()

	if !configUsableAt(cfg, now) {
		return nil, ErrConfigExpired
	}
	body, err := openResponse(resp.Ciphertext, cfg, ctx, resp.Nonce, g.masterSecret)
	if err != nil {
		return nil, ErrDecrypt
	}
	return body, nil
}

// ReplayCount reports how many replay entries are retained.
func (g *OhttpRelayGateway) ReplayCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.replay)
}

// Purge removes replay entries older than the retention window.
func (g *OhttpRelayGateway) Purge(now int64) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	removed := g.expireReplayLocked(now)
	g.expireBindingsLocked(now)
	g.expireNoncesLocked(time.Now().Unix())
	g.stats.Purged += removed
	return removed
}

// Snapshot freezes the installed configurations and replay entries.
func (g *OhttpRelayGateway) Snapshot() GatewaySnapshot {
	g.mu.Lock()
	defer g.mu.Unlock()

	configs := make([]KeyConfig, 0, len(g.configOrder))
	for _, id := range g.configOrder {
		if cfg, ok := g.configs[id]; ok {
			configs = append(configs, cloneKeyConfig(cfg))
		}
	}
	pending := make([]string, 0, len(g.replay))
	for digest := range g.replay {
		pending = append(pending, digest)
	}
	sort.Strings(pending)
	return GatewaySnapshot{Configs: configs, Pending: pending, ReplayEntries: len(g.replay)}
}

// Stats reports accumulated gateway counters.
func (g *OhttpRelayGateway) Stats() GatewayStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

func validateKeyConfig(cfg KeyConfig) error {
	if cfg.KeyID == 0 || len(cfg.PublicKey) == 0 {
		return ErrBadConfig
	}
	if cfg.NotAfter <= cfg.NotBefore {
		return ErrBadConfig
	}
	if cfg.KEM != "" && cfg.KEM != ohttpX25519 {
		return ErrBadConfig
	}
	if cfg.SymAlg != "" && cfg.SymAlg != ohttpAES128GCM {
		return ErrBadConfig
	}
	return nil
}

func configUsableAt(cfg KeyConfig, now int64) bool {
	return now >= cfg.NotBefore && now < cfg.NotAfter
}

func cloneKeyConfig(cfg KeyConfig) KeyConfig {
	cfg.PublicKey = append([]byte(nil), cfg.PublicKey...)
	return cfg
}

func cloneRequestContext(ctx RequestContext) RequestContext {
	return ctx
}

func cloneResponseContext(ctx ResponseContext, nonce []byte) ResponseContext {
	ctx.Nonce = append([]byte(nil), nonce...)
	return ctx
}

func requestContextEqual(a, b RequestContext) bool {
	return a.RequestID == b.RequestID && a.KeyID == b.KeyID && a.SymAlg == b.SymAlg && a.CreatedAt == b.CreatedAt
}

func responseContextEqual(a, b ResponseContext) bool {
	return a.RequestID == b.RequestID && a.KeyID == b.KeyID && a.SymAlg == b.SymAlg
}

func fingerprintCiphertext(ciphertext []byte) string {
	sum := sha256.Sum256(ciphertext)
	return hex.EncodeToString(sum[:])
}

func responseNonceKey(nonce []byte) string {
	sum := sha256.Sum256(nonce)
	return hex.EncodeToString(sum[:])
}

func newRandomIdentifier(prefix string) string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		binary.BigEndian.PutUint64(raw[:8], uint64(time.Now().UnixNano()))
		binary.BigEndian.PutUint64(raw[8:], uint64(time.Now().UnixNano()>>1))
	}
	return prefix + hex.EncodeToString(raw[:])
}

func (g *OhttpRelayGateway) deriveRequestKey(cfg KeyConfig, ctx RequestContext, now int64) []byte {
	mac := hmac.New(sha256.New, g.masterSecret)
	_, _ = mac.Write([]byte("ohttp-request-key-v1"))
	writeConfigMaterial(mac, cfg)
	_, _ = mac.Write([]byte(ctx.RequestID))
	var timeBytes [8]byte
	binary.BigEndian.PutUint64(timeBytes[:], uint64(now))
	_, _ = mac.Write(timeBytes[:])
	return mac.Sum(nil)
}

func (g *OhttpRelayGateway) resolveContextLocked(digest string, req EncapRequest, cfg KeyConfig, now int64) RequestContext {
	if binding, ok := g.bindings[digest]; ok {
		return cloneRequestContext(binding.context)
	}
	return RequestContext{RequestID: "req-" + digest[:32], KeyID: req.KeyID, SymAlg: cfg.SymAlg, CreatedAt: now}
}

func (g *OhttpRelayGateway) pinnedConfigForResponseLocked(ctx ResponseContext) (KeyConfig, error) {
	if record, ok := g.accepted[ctx.RequestID]; ok {
		if record.context.KeyID != ctx.KeyID || record.context.SymAlg != ctx.SymAlg {
			return KeyConfig{}, ErrContextMismatch
		}
		return cloneKeyConfig(record.config), nil
	}
	cfg, ok := g.configs[ctx.KeyID]
	if !ok {
		return KeyConfig{}, ErrConfigMissing
	}
	if ctx.SymAlg != "" && cfg.SymAlg != "" && ctx.SymAlg != cfg.SymAlg {
		return KeyConfig{}, ErrBadConfig
	}
	return cloneKeyConfig(cfg), nil
}

func writeConfigMaterial(mac hashWriter, cfg KeyConfig) {
	_, _ = mac.Write([]byte(cfg.KEM))
	_, _ = mac.Write([]byte(cfg.SymAlg))
	var idBytes [4]byte
	binary.BigEndian.PutUint32(idBytes[:], cfg.KeyID)
	_, _ = mac.Write(idBytes[:])
	var keyLengthBytes [2]byte
	binary.BigEndian.PutUint16(keyLengthBytes[:], uint16(len(cfg.PublicKey)))
	_, _ = mac.Write(keyLengthBytes[:])
	_, _ = mac.Write(cfg.PublicKey)
}

type hashWriter interface {
	Write(p []byte) (int, error)
}

func ohttpStreamXOR(data, key []byte, domain string) []byte {
	out := make([]byte, len(data))
	keystream := make([]byte, 0, sha256.Size)
	for offset, counter := 0, uint64(0); offset < len(data); counter++ {
		mac := hmac.New(sha256.New, key)
		_, _ = mac.Write([]byte(domain))
		var counterBytes [8]byte
		binary.BigEndian.PutUint64(counterBytes[:], counter)
		_, _ = mac.Write(counterBytes[:])
		keystream = mac.Sum(keystream[:0])
		n := copy(out[offset:], keystream)
		for i := 0; i < n; i++ {
			out[offset+i] ^= data[offset+i]
		}
		offset += n
	}
	return out
}

func sealResponse(body []byte, cfg KeyConfig, ctx ResponseContext, nonce []byte, master []byte) ([]byte, error) {
	key := deriveResponseKey(master, cfg, ctx)
	block, err := aes.NewCipher(key[:16])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	iv := deriveResponseIV(nonce, key)
	return gcm.Seal(nil, iv[:ohttpResponseNonceLen], body, responseAAD(cfg, ctx)), nil
}

func openResponse(sealed []byte, cfg KeyConfig, ctx ResponseContext, nonce []byte, master []byte) ([]byte, error) {
	key := deriveResponseKey(master, cfg, ctx)
	block, err := aes.NewCipher(key[:16])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	iv := deriveResponseIV(nonce, key)
	return gcm.Open(nil, iv[:ohttpResponseNonceLen], sealed, responseAAD(cfg, ctx))
}

func deriveResponseKey(master []byte, cfg KeyConfig, ctx ResponseContext) [32]byte {
	mac := hmac.New(sha256.New, master)
	_, _ = mac.Write([]byte("ohttp-response-key-v1"))
	writeConfigMaterial(mac, cfg)
	_, _ = mac.Write([]byte(ctx.RequestID))
	_, _ = mac.Write([]byte(ctx.SymAlg))
	var key [32]byte
	copy(key[:], mac.Sum(nil))
	return key
}

func deriveResponseIV(nonce []byte, key [32]byte) [32]byte {
	mac := hmac.New(sha256.New, key[:])
	_, _ = mac.Write([]byte("ohttp-response-iv-v1"))
	_, _ = mac.Write(nonce)
	var iv [32]byte
	copy(iv[:], mac.Sum(nil))
	return iv
}

func responseAAD(cfg KeyConfig, ctx ResponseContext) []byte {
	h := sha256.New()
	_, _ = h.Write([]byte("ohttp-response-aad-v1"))
	var id [4]byte
	binary.BigEndian.PutUint32(id[:], ctx.KeyID)
	_, _ = h.Write(id[:])
	_, _ = h.Write([]byte(ctx.RequestID))
	_, _ = h.Write([]byte(ctx.SymAlg))
	_, _ = h.Write([]byte(cfg.KEM))
	_, _ = h.Write(cfg.PublicKey)
	return h.Sum(nil)
}

func (g *OhttpRelayGateway) expireReplayLocked(now int64) int {
	removed := 0
	for g.replayQueue.Len() > 0 {
		item := g.replayQueue[0]
		if now < item.expiresAt {
			break
		}
		heap.Pop(&g.replayQueue)
		if entry, ok := g.replay[item.digest]; ok && entry.expiresAt == item.expiresAt {
			delete(g.replay, item.digest)
			if current, exists := g.accepted[item.requestID]; exists && current == item.record {
				delete(g.accepted, item.requestID)
			}
			removed++
		}
	}
	return removed
}

func (g *OhttpRelayGateway) expireBindingsLocked(now int64) {
	for g.bindingQueue.Len() > 0 {
		item := g.bindingQueue[0]
		if now < item.expiresAt {
			break
		}
		heap.Pop(&g.bindingQueue)
		if current, ok := g.bindings[item.digest]; ok && current == item.binding {
			delete(g.bindings, item.digest)
		}
	}
}

func (g *OhttpRelayGateway) expireNoncesLocked(nowUnix int64) {
	for g.nonceHead < len(g.nonceQueue) {
		item := g.nonceQueue[g.nonceHead]
		if nowUnix < item.expiresAt {
			break
		}
		g.nonceHead++
		if record, ok := g.nonces[item.key]; ok && record.expiresAt == item.expiresAt {
			delete(g.nonces, item.key)
		}
	}
	g.compactNonceQueueLocked()
}

func (g *OhttpRelayGateway) compactNonceQueueLocked() {
	if g.nonceHead == 0 {
		return
	}
	if g.nonceHead >= len(g.nonceQueue) {
		g.nonceQueue = nil
		g.nonceHead = 0
		return
	}
	if g.nonceHead >= 1024 && g.nonceHead*2 >= len(g.nonceQueue) {
		g.nonceQueue = append([]nonceQueueItem(nil), g.nonceQueue[g.nonceHead:]...)
		g.nonceHead = 0
	}
}
