package task

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sync"
	"sync/atomic"
)

// Service levels accepted by the context.
const (
	GssIntegrity = "integrity"
	GssPrivacy   = "privacy"
)

// Errors reported while establishing contexts and admitting remote calls.
var (
	ErrBadConfig            = errors.New("invalid gss configuration")
	ErrUnknownPrincipal     = errors.New("principal missing from identity table")
	ErrBadServiceLevel      = errors.New("unsupported service level")
	ErrBadLifetime          = errors.New("context lifetime outside allowed range")
	ErrUnknownContext       = errors.New("context handle not known")
	ErrContextExpired       = errors.New("context lifetime exhausted")
	ErrServiceLevelMismatch = errors.New("call service level differs from context")
	ErrRequestTooLarge      = errors.New("call exceeds request byte budget")
	ErrCallBudget           = errors.New("concurrent call budget exhausted")
	ErrBadChecksum          = errors.New("call checksum mismatch")
	ErrReplay               = errors.New("sequence not above accepted high water")
	ErrSeqOutsideWindow     = errors.New("sequence outside acceptance window")
	ErrBadCiphertext        = errors.New("privacy body cannot be opened")
	ErrBadSnapshot          = errors.New("malformed snapshot")
)

var (
	errHandleGeneration = errors.New("gss: cannot generate a unique context handle")
	errSnapshotEncoding = errors.New("gss: cannot encode snapshot")
)

const (
	checksumDomain  = "rpcs-gss-checksum-v1"
	aeadDomain      = "rpcs-gss-privacy-v1"
	snapshotVersion = 1

	// Replay tracking memory is bounded. The effective window never exceeds
	// MaxWindow; it is only narrowed for absurdly large configurations.
	maxTrackingWindow uint64 = 1 << 22
)

// GssConfig carries the principal to local identity table and the hard limits
// applied to sequences, context lifetime, request bytes and concurrent calls.
type GssConfig struct {
	Principals         map[string]string
	MaxWindow          uint64
	MaxLifetime        int64
	MaxRequestBytes    int
	MaxConcurrentCalls int
}

// GssContext is one established security context. The handle is only valid for
// the lifetime of the serving process.
type GssContext struct {
	Handle        string
	Principal     string
	LocalIdentity string
	ServiceLevel  string
	HighWater     uint64
	ExpiresAt     int64
	State         string
}

// GssCall is one remote procedure call protected by a context.
type GssCall struct {
	Handle       string
	Seq          uint64
	ServiceLevel string
	Checksum     string
	Body         string
}

// GssOutcome reports whether the procedure ran and what arguments it saw.
type GssOutcome struct {
	Executed bool
	Identity string
	Args     string
}

// GssStats reports context and call counters.
type GssStats struct {
	Established  int
	Executed     int
	Rejected     int
	Replays      int
	Expired      int
	BadChecksums int
}

type contextEntry struct {
	mu sync.Mutex

	handle        string
	principal     string
	localIdentity string
	serviceLevel  string
	expiresAt     int64

	macKey [sha256.Size]byte
	aead   cipher.AEAD

	window    uint64
	highWater uint64
	seen      *seqBitmap
	started   bool
	observed  bool
	revoked   bool
}

// RpcsecGssContext models the server side of an RPC security context: it
// establishes contexts, verifies call credentials and admits procedures only
// after every check succeeds.
type RpcsecGssContext struct {
	cfg GssConfig

	now   atomic.Int64
	mu    sync.Mutex
	ctxs  map[string]*contextEntry
	slots chan struct{}

	established  atomic.Int64
	executed     atomic.Int64
	rejected     atomic.Int64
	replays      atomic.Int64
	expired      atomic.Int64
	badChecksums atomic.Int64
}

// NewRpcsecGssContext builds a context table with the supplied identity map
// and limits.
func NewRpcsecGssContext(cfg GssConfig) (*RpcsecGssContext, error) {
	if cfg.MaxWindow == 0 || cfg.MaxLifetime <= 0 || cfg.MaxRequestBytes <= 0 || cfg.MaxConcurrentCalls <= 0 {
		return nil, ErrBadConfig
	}
	if len(cfg.Principals) == 0 {
		return nil, ErrBadConfig
	}

	principals := make(map[string]string, len(cfg.Principals))
	for principal, identity := range cfg.Principals {
		if principal == "" {
			return nil, ErrBadConfig
		}
		principals[principal] = identity
	}
	cfg.Principals = principals

	return &RpcsecGssContext{
		cfg:   cfg,
		ctxs:  make(map[string]*contextEntry),
		slots: make(chan struct{}, cfg.MaxConcurrentCalls),
	}, nil
}

// SetNow moves the logical clock used for context expiry.
func (r *RpcsecGssContext) SetNow(now int64) {
	r.now.Store(now)
}

// Establish creates a context for a mapped principal and returns its handle.
func (r *RpcsecGssContext) Establish(principal, serviceLevel string, lifetime int64) (GssContext, error) {
	if serviceLevel != GssIntegrity && serviceLevel != GssPrivacy {
		return GssContext{}, ErrBadServiceLevel
	}
	if lifetime <= 0 || lifetime > r.cfg.MaxLifetime {
		return GssContext{}, ErrBadLifetime
	}
	localIdentity, ok := r.cfg.Principals[principal]
	if !ok || principal == "" || localIdentity == "" {
		return GssContext{}, ErrUnknownPrincipal
	}

	macKey, aead, err := newContextMaterial()
	if err != nil {
		return GssContext{}, err
	}

	expiresAt := addLifetime(r.now.Load(), lifetime)
	window := r.cfg.MaxWindow
	if window > maxTrackingWindow {
		window = maxTrackingWindow
	}

	r.mu.Lock()
	handle, err := r.newHandleLocked()
	if err != nil {
		r.mu.Unlock()
		return GssContext{}, err
	}
	entry := &contextEntry{
		handle:        handle,
		principal:     principal,
		localIdentity: localIdentity,
		serviceLevel:  serviceLevel,
		expiresAt:     expiresAt,
		macKey:        macKey,
		aead:          aead,
		window:        window,
		seen:          newSeqBitmap(window),
	}
	r.ctxs[handle] = entry
	r.mu.Unlock()

	r.established.Add(1)
	return entry.view(r.now.Load()), nil
}

// Context returns the current view of one context handle.
func (r *RpcsecGssContext) Context(handle string) (GssContext, bool) {
	entry, ok := r.lookup(handle)
	if !ok {
		return GssContext{}, false
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.revoked {
		return GssContext{}, false
	}
	return entry.view(r.now.Load()), true
}

// ChecksumFor derives the checksum the server expects over the call header and
// the carried body.
func (r *RpcsecGssContext) ChecksumFor(handle string, seq uint64, body string) (string, error) {
	entry, ok := r.lookup(handle)
	if !ok {
		return "", ErrUnknownContext
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.revoked {
		return "", ErrUnknownContext
	}
	if r.now.Load() >= entry.expiresAt {
		return "", ErrContextExpired
	}
	return entry.checksum(seq, body), nil
}

// SealArgs protects procedure arguments under the context key for a privacy
// call.
func (r *RpcsecGssContext) SealArgs(handle string, seq uint64, args string) (string, error) {
	entry, ok := r.lookup(handle)
	if !ok {
		return "", ErrUnknownContext
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.revoked {
		return "", ErrUnknownContext
	}
	if r.now.Load() >= entry.expiresAt {
		return "", ErrContextExpired
	}
	if entry.serviceLevel != GssPrivacy {
		return "", ErrServiceLevelMismatch
	}
	return entry.seal(seq, args)
}

// Execute verifies a call in full before running the procedure, admitting one
// sequence number at most once.
func (r *RpcsecGssContext) Execute(call GssCall) (GssOutcome, error) {
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	default:
		r.rejected.Add(1)
		return GssOutcome{}, ErrCallBudget
	}

	entry, ok := r.lookup(call.Handle)
	if !ok {
		r.rejected.Add(1)
		return GssOutcome{}, ErrUnknownContext
	}

	entry.mu.Lock()
	defer entry.mu.Unlock()

	if entry.revoked {
		r.rejected.Add(1)
		return GssOutcome{}, ErrUnknownContext
	}
	if r.now.Load() >= entry.expiresAt {
		r.expired.Add(1)
		r.rejected.Add(1)
		return GssOutcome{}, ErrContextExpired
	}
	if call.ServiceLevel != entry.serviceLevel {
		r.rejected.Add(1)
		return GssOutcome{}, ErrServiceLevelMismatch
	}
	if len(call.Body) > r.cfg.MaxRequestBytes {
		r.rejected.Add(1)
		return GssOutcome{}, ErrRequestTooLarge
	}

	if !hmac.Equal([]byte(entry.checksum(call.Seq, call.Body)), []byte(call.Checksum)) {
		entry.observed = true
		r.badChecksums.Add(1)
		r.rejected.Add(1)
		return GssOutcome{}, ErrBadChecksum
	}

	if err := entry.admitSequence(call.Seq); err != nil {
		switch err {
		case ErrReplay:
			r.replays.Add(1)
		}
		r.rejected.Add(1)
		return GssOutcome{}, err
	}

	args := call.Body
	if entry.serviceLevel == GssPrivacy {
		plain, err := entry.open(call.Seq, call.Body)
		if err != nil {
			r.rejected.Add(1)
			return GssOutcome{}, ErrBadCiphertext
		}
		args = plain
	}

	entry.commitSequence(call.Seq)
	entry.observed = true
	r.executed.Add(1)
	return GssOutcome{Executed: true, Identity: entry.localIdentity, Args: args}, nil
}

// State returns the state of one context handle.
func (r *RpcsecGssContext) State(handle string) string {
	entry, ok := r.lookup(handle)
	if !ok {
		return ""
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.revoked {
		return ""
	}
	if r.now.Load() >= entry.expiresAt {
		return "expired"
	}
	return "active"
}

// HighWater returns the highest accepted sequence of one context.
func (r *RpcsecGssContext) HighWater(handle string) (uint64, bool) {
	entry, ok := r.lookup(handle)
	if !ok {
		return 0, false
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.revoked {
		return 0, false
	}
	return entry.highWater, entry.observed
}

// Revoke drops a context and its key material.
func (r *RpcsecGssContext) Revoke(handle string) error {
	r.mu.Lock()
	entry, ok := r.ctxs[handle]
	if !ok {
		r.mu.Unlock()
		return ErrUnknownContext
	}
	delete(r.ctxs, handle)
	r.mu.Unlock()

	entry.mu.Lock()
	entry.revoked = true
	entry.aead = nil
	entry.seen = nil
	for i := range entry.macKey {
		entry.macKey[i] = 0
	}
	entry.mu.Unlock()
	return nil
}

// Snapshot serialises counters that outlive a process restart.
func (r *RpcsecGssContext) Snapshot() ([]byte, error) {
	data, err := json.Marshal(r.Stats())
	if err != nil {
		return nil, errSnapshotEncoding
	}
	return data, nil
}

// Restore loads counters from a snapshot and leaves the context table empty.
func (r *RpcsecGssContext) Restore(data []byte) error {
	stats, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	r.mu.Lock()
	old := r.ctxs
	r.ctxs = make(map[string]*contextEntry)
	r.mu.Unlock()

	for _, entry := range old {
		entry.mu.Lock()
		entry.revoked = true
		entry.aead = nil
		entry.seen = nil
		for i := range entry.macKey {
			entry.macKey[i] = 0
		}
		entry.mu.Unlock()
	}

	r.setStats(stats)
	return nil
}

// Stats returns context and call counters.
func (r *RpcsecGssContext) Stats() GssStats {
	return GssStats{
		Established:  int(r.established.Load()),
		Executed:     int(r.executed.Load()),
		Rejected:     int(r.rejected.Load()),
		Replays:      int(r.replays.Load()),
		Expired:      int(r.expired.Load()),
		BadChecksums: int(r.badChecksums.Load()),
	}
}

func (r *RpcsecGssContext) setStats(stats GssStats) {
	r.established.Store(int64(stats.Established))
	r.executed.Store(int64(stats.Executed))
	r.rejected.Store(int64(stats.Rejected))
	r.replays.Store(int64(stats.Replays))
	r.expired.Store(int64(stats.Expired))
	r.badChecksums.Store(int64(stats.BadChecksums))
}

func (r *RpcsecGssContext) lookup(handle string) (*contextEntry, bool) {
	if handle == "" {
		return nil, false
	}
	r.mu.Lock()
	entry, ok := r.ctxs[handle]
	r.mu.Unlock()
	return entry, ok
}

func (r *RpcsecGssContext) newHandleLocked() (string, error) {
	var raw [16]byte
	for attempt := 0; attempt < 16; attempt++ {
		if _, err := rand.Read(raw[:]); err != nil {
			return "", err
		}
		handle := hex.EncodeToString(raw[:])
		if _, exists := r.ctxs[handle]; !exists {
			return handle, nil
		}
	}
	return "", errHandleGeneration
}

func (e *contextEntry) view(now int64) GssContext {
	state := "active"
	if e.revoked {
		state = ""
	} else if now >= e.expiresAt {
		state = "expired"
	}
	return GssContext{
		Handle:        e.handle,
		Principal:     e.principal,
		LocalIdentity: e.localIdentity,
		ServiceLevel:  e.serviceLevel,
		HighWater:     e.highWater,
		ExpiresAt:     e.expiresAt,
		State:         state,
	}
}

// admitSequence validates a sequence without mutating replay state. At most
// two comparisons are spent on the window before one O(1) bitmap probe.
func (e *contextEntry) admitSequence(seq uint64) error {
	if seq == 0 {
		return ErrReplay
	}
	if !e.started {
		return nil
	}
	if seq > e.highWater {
		if seq-e.highWater > e.window {
			return ErrSeqOutsideWindow
		}
	} else if e.highWater-seq > e.window {
		return ErrSeqOutsideWindow
	}
	if e.seen.has(seq) {
		return ErrReplay
	}
	return nil
}

// commitSequence records an admitted sequence. The caller holds e.mu, so the
// check above and this commit are one atomic admission.
func (e *contextEntry) commitSequence(seq uint64) {
	if e.started {
		if seq > e.highWater {
			oldLow := uint64(0)
			if e.highWater >= e.window {
				oldLow = e.highWater - e.window
			}
			newLow := uint64(0)
			if seq >= e.window {
				newLow = seq - e.window
			}
			if oldLow < newLow {
				e.seen.clearRange(oldLow, newLow)
			}
			e.highWater = seq
		}
	} else {
		e.highWater = seq
		e.started = true
	}
	e.seen.add(seq)
}

func newContextMaterial() ([sha256.Size]byte, cipher.AEAD, error) {
	var macKey [sha256.Size]byte
	if _, err := rand.Read(macKey[:]); err != nil {
		return macKey, nil, err
	}
	var encKey [32]byte
	if _, err := rand.Read(encKey[:]); err != nil {
		return macKey, nil, err
	}
	block, err := aes.NewCipher(encKey[:])
	if err != nil {
		return macKey, nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return macKey, nil, err
	}
	return macKey, aead, nil
}

func (e *contextEntry) checksum(seq uint64, body string) string {
	mac := hmac.New(sha256.New, e.macKey[:])
	mac.Write([]byte(checksumDomain))
	mac.Write([]byte{0})
	mac.Write([]byte(e.handle))
	mac.Write([]byte{0})
	var seqBytes [8]byte
	binary.BigEndian.PutUint64(seqBytes[:], seq)
	mac.Write(seqBytes[:])
	mac.Write([]byte{0})
	mac.Write([]byte(body))
	return hex.EncodeToString(mac.Sum(nil))
}

func (e *contextEntry) aad(seq uint64) []byte {
	aad := make([]byte, 0, len(aeadDomain)+1+len(e.handle)+1+8)
	aad = append(aad, aeadDomain...)
	aad = append(aad, 0)
	aad = append(aad, e.handle...)
	aad = append(aad, 0)
	var seqBytes [8]byte
	binary.BigEndian.PutUint64(seqBytes[:], seq)
	aad = append(aad, seqBytes[:]...)
	return aad
}

func (e *contextEntry) seal(seq uint64, args string) (string, error) {
	nonce := make([]byte, e.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := e.aead.Seal(nil, nonce, []byte(args), e.aad(seq))
	out := make([]byte, 0, len(nonce)+len(sealed))
	out = append(out, nonce...)
	out = append(out, sealed...)
	return base64.StdEncoding.EncodeToString(out), nil
}

func (e *contextEntry) open(seq uint64, body string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(body)
	if err != nil {
		return "", ErrBadCiphertext
	}
	nonceSize := e.aead.NonceSize()
	if len(raw) < nonceSize {
		return "", ErrBadCiphertext
	}
	nonce := raw[:nonceSize]
	ciphertext := raw[nonceSize:]
	plain, err := e.aead.Open(nil, nonce, ciphertext, e.aad(seq))
	if err != nil {
		return "", ErrBadCiphertext
	}
	return string(plain), nil
}

func addLifetime(now, lifetime int64) int64 {
	sum := now + lifetime
	if sum < now {
		return math.MaxInt64
	}
	return sum
}

func decodeSnapshot(data []byte) (GssStats, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return GssStats{}, ErrBadSnapshot
	}

	var fields map[string]json.RawMessage
	if err := decodeJSON(trimmed, &fields, false); err != nil {
		return GssStats{}, ErrBadSnapshot
	}

	if rawVersion, versioned := fields["version"]; versioned {
		if len(fields) != 2 {
			return GssStats{}, ErrBadSnapshot
		}
		var version int
		if json.Unmarshal(rawVersion, &version) != nil || version != snapshotVersion {
			return GssStats{}, ErrBadSnapshot
		}
		rawStats, ok := fields["stats"]
		if !ok {
			return GssStats{}, ErrBadSnapshot
		}
		var stats GssStats
		if err := decodeJSON(rawStats, &stats, true); err != nil || !validStats(stats) {
			return GssStats{}, ErrBadSnapshot
		}
		return stats, nil
	}

	if len(fields) == 0 {
		return GssStats{}, ErrBadSnapshot
	}
	var stats GssStats
	if err := decodeJSON(trimmed, &stats, true); err != nil || !validStats(stats) {
		return GssStats{}, ErrBadSnapshot
	}
	return stats, nil
}

func decodeJSON(data []byte, target any, disallowUnknown bool) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return ErrBadSnapshot
	}
	return nil
}

func validStats(stats GssStats) bool {
	return stats.Established >= 0 && stats.Executed >= 0 && stats.Rejected >= 0 &&
		stats.Replays >= 0 && stats.Expired >= 0 && stats.BadChecksums >= 0
}

// seqBitmap is a fixed-size ring of seen sequence bits. Since the ring holds
// more bits than the widest accepted sequence span, distinct live sequences
// never alias, so a duplicate check is one shift, one mask and one XOR.
type seqBitmap struct {
	bits  uint64
	words []uint64
}

func newSeqBitmap(window uint64) *seqBitmap {
	bits := 2*window + 1
	return &seqBitmap{
		bits:  bits,
		words: make([]uint64, (bits+63)/64),
	}
}

func (b *seqBitmap) has(seq uint64) bool {
	if b == nil {
		return false
	}
	idx := seq % b.bits
	return b.words[idx>>6]&(uint64(1)<<(idx&63)) != 0
}

func (b *seqBitmap) add(seq uint64) {
	if b == nil {
		return
	}
	idx := seq % b.bits
	b.words[idx>>6] |= uint64(1) << (idx & 63)
}

func (b *seqBitmap) clearRange(start, end uint64) {
	if b == nil || start >= end {
		return
	}
	count := end - start
	idx := start % b.bits
	for count > 0 {
		run := b.bits - idx
		if run > count {
			run = count
		}
		b.clearRun(idx, run)
		count -= run
		idx = 0
	}
}

func (b *seqBitmap) clearRun(start, count uint64) {
	for count > 0 {
		idx := start >> 6
		off := start & 63
		take := uint64(64) - off
		if take > count {
			take = count
		}
		var mask uint64
		if take == 64 {
			mask = ^uint64(0)
		} else {
			mask = (uint64(1)<<take - 1) << off
		}
		b.words[idx] &^= mask
		start += take
		count -= take
	}
}
