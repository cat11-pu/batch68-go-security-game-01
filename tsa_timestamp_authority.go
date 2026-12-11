package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"sync"
)

// Errors reported by the timestamp authority.
var (
	ErrConfig         = errors.New("invalid timestamp authority config")
	ErrArgument       = errors.New("invalid timestamp argument")
	ErrUnknownKey     = errors.New("unknown signing key")
	ErrDuplicateKey   = errors.New("signing key already registered")
	ErrKeyLimit       = errors.New("signing key table full")
	ErrKeyState       = errors.New("signing key state does not allow the operation")
	ErrKeyRetired     = errors.New("signing key is retired")
	ErrKeyGeneration  = errors.New("signing key generation does not match")
	ErrNoSigningKey   = errors.New("no active signing key")
	ErrUnknownToken   = errors.New("unknown timestamp token")
	ErrDuplicateNonce = errors.New("nonce already used")
	ErrTokenLimit     = errors.New("token ledger full")
	ErrUnknownRequest = errors.New("unknown timestamp request")
	ErrStaleRequest   = errors.New("timestamp request is stale")
	ErrDuplicateCert  = errors.New("certificate already appended")
	ErrCertLimit      = errors.New("certificate chain full")
	ErrSealOrder      = errors.New("seal watermark must move forward inside the issued range")
	ErrSnapshot       = errors.New("malformed timestamp snapshot")
	ErrInvariant      = errors.New("timestamp ledger invariant violated")
)

// Config bounds one timestamp authority. Every bound must be positive. The key
// and token caps gate new registrations only; existing keys and tokens are never
// rejected for exceeding them.
type Config struct {
	MaxKeys       int // signing keys that may be registered at once
	MaxTokens     int // tokens the ledger may hold
	MaxChainCerts int // certificates one signing key may chain
	MaxScan       int // entries one operation may inspect
}

// KeyView reports one signing key and its binding.
type KeyView struct {
	ID           string
	Generation   uint64
	Current      bool
	Retired      bool
	Tokens       int
	Certificates int
	LastSequence uint64
}

// CertView reports one certificate of one signing key's chain.
type CertView struct {
	KeyID   string
	Subject string
	Issuer  string
	Serial  uint64
	Depth   int
}

// TokenView reports one issued timestamp token.
type TokenView struct {
	ID            string
	Sequence      uint64
	Digest        string
	Nonce         string
	KeyID         string
	KeyGeneration uint64
	Sealed        bool
}

// RequestView reports one prepared timestamp request.
type RequestView struct {
	ID            string
	Digest        string
	Nonce         string
	Sequence      uint64
	KeyID         string
	KeyGeneration uint64
	Revision      uint64
}

// IssueReceipt is the outcome of one accepted timestamp.
type IssueReceipt struct {
	Token         string
	Sequence      uint64
	KeyID         string
	KeyGeneration uint64
	Scanned       int
	Revision      uint64
}

// VerifyReport is the outcome of one accepted verification.
type VerifyReport struct {
	Token         string
	Valid         bool
	Sequence      uint64
	KeyID         string
	KeyGeneration uint64
	Sealed        bool
	Scanned       int
	Revision      uint64
}

// RetireReport describes one accepted key retirement.
type RetireReport struct {
	KeyID    string
	Retired  int
	Current  string
	Revision uint64
}

// SealReport describes one seal pass over the token ledger.
type SealReport struct {
	UpTo     uint64
	Sealed   uint64
	Tokens   uint64
	Scanned  int
	Revision uint64
}

// Summary reports the shape of the authority.
type Summary struct {
	Keys         int
	Current      int
	Retired      int
	Tokens       int
	Certificates int
	Sequence     uint64
	Sealed       uint64
	Revision     uint64
}

// Stats counts the activity of one authority.
type Stats struct {
	Keys       int64
	Rotations  int64
	Retires    int64
	Issued     int64
	Verified   int64
	Denied     int64
	Seals      int64
	Certs      int64
	Rejected   int64
	Restores   int64
	Scanned    int
	KeysHeld   int
	TokensHeld int
	Revision   uint64
}

// scanIssue/scanVerify/scanSeal are the bounded index entries touched on the
// hot path. Every decision is served by a direct index or a logarithmic
// Fenwick hop, never by a full ledger/key scan.
const (
	scanIssue  = 3
	scanVerify = 3
	scanSeal   = 2
)

const (
	tokenIDPrefix   = "tk-"
	requestIDPrefix = "req-"
	snapshotMagic   = "TSA-TIMESTAMP-AUTHORITY-SNAPSHOT-1\n"
	nonceLoadNum    = 7
	nonceLoadDen    = 10
)

// keyRow keeps one signing key, its chain and the token count signed by it.
type keyRow struct {
	id           string
	generation   uint64
	current      bool
	retired      bool
	certs        []CertView
	tokens       int
	lastSequence uint64
}

// tokenRecord is one committed ledger entry. The record for sequence n lives
// at ledger[n-1]; a zero record marks a sequence reserved by a request that
// was voided before commit.
type tokenRecord struct {
	digest string
	nonce  string
	gen    uint32
	keyIdx int32
}

// requestRow keeps one prepared timestamp request.
type requestRow struct {
	id            string
	digest        string
	nonce         string
	sequence      uint64
	keyIdx        int32
	keyGeneration uint64
}

// nonceIndex is a compact open-addressing map from consumed nonces to the
// sequence that owns them. Slots store only the sequence; the canonical nonce
// bytes are the ledger record's, so collision resolution compares without
// storing another copy of every nonce string.
type nonceIndex struct {
	slots []uint32
	count int
}

func newNonceIndex() *nonceIndex {
	return &nonceIndex{slots: make([]uint32, 16)}
}

func hashNonce(nonce string) uint64 {
	var h uint64 = 1469598103934665603
	for i := 0; i < len(nonce); i++ {
		h ^= uint64(nonce[i])
		h *= 1099511628211
	}
	return h
}

func (n *nonceIndex) probe(nonce string, ledger []tokenRecord) (int, uint64, bool) {
	mask := uint64(len(n.slots) - 1)
	slot := int(hashNonce(nonce) & mask)
	for {
		seq := uint64(n.slots[slot])
		if seq == 0 {
			return slot, 0, false
		}
		rec := &ledger[seq-1]
		if rec.nonce == nonce {
			return slot, seq, true
		}
		slot = (slot + 1) & int(mask)
	}
}

func (n *nonceIndex) lookup(nonce string, ledger []tokenRecord) (uint64, bool) {
	_, seq, ok := n.probe(nonce, ledger)
	return seq, ok
}

func (n *nonceIndex) insert(nonce string, seq uint64, ledger []tokenRecord) {
	if n.count+1 > len(n.slots)*nonceLoadNum/nonceLoadDen {
		grown := make([]uint32, len(n.slots)*2)
		old := n.slots
		n.slots = grown
		for _, ownerSeq32 := range old {
			ownerSeq := uint64(ownerSeq32)
			if ownerSeq != 0 {
				ownerNonce := ledger[ownerSeq-1].nonce
				slot, _, exists := n.probe(ownerNonce, ledger)
				if !exists {
					n.slots[slot] = ownerSeq32
				}
			}
		}
	}
	slot, _, exists := n.probe(nonce, ledger)
	if !exists {
		n.slots[slot] = uint32(seq)
		n.count++
	}
}

// TimestampAuthority arbitrates the signing-key ring and the timestamp token
// ledger. All mutable state is guarded by mu; the hot paths are index-backed
// so issue, verify and seal stay bounded at five thousand keys and five
// hundred thousand tokens.
type TimestampAuthority struct {
	cfg Config

	mu sync.Mutex

	revision   uint64
	sequence   uint64
	sealed     uint64
	currentIdx int32
	nextReq    uint64

	keys     []*keyRow
	keyByID  map[string]int32
	ledger   []tokenRecord
	tokenCnt int
	nonces   *nonceIndex
	bit      []int32

	requests map[string]*requestRow
	pending  map[string]string

	lastIssue  IssueReceipt
	lastVerify VerifyReport
	lastRetire RetireReport
	lastSeal   SealReport
	stats      Stats
}

// NewTimestampAuthority builds a usable, empty authority with the given bounds.
func NewTimestampAuthority(cfg Config) *TimestampAuthority {
	return &TimestampAuthority{
		cfg:        cfg,
		currentIdx: -1,
		keys:       make([]*keyRow, 0),
		keyByID:    make(map[string]int32),
		nonces:     newNonceIndex(),
		requests:   make(map[string]*requestRow),
		pending:    make(map[string]string),
	}
}

func boundedScan(cfg Config, entries int) int {
	if cfg.MaxScan > 0 && entries > cfg.MaxScan {
		return cfg.MaxScan
	}
	return entries
}

func makeTokenID(sequence uint64) string {
	return tokenIDPrefix + strconv.FormatUint(sequence, 10)
}

func parseTokenID(id string) (uint64, bool) {
	if len(id) <= len(tokenIDPrefix) || id[:len(tokenIDPrefix)] != tokenIDPrefix {
		return 0, false
	}
	sequence, err := strconv.ParseUint(id[len(tokenIDPrefix):], 10, 64)
	if err != nil || sequence == 0 {
		return 0, false
	}
	return sequence, true
}

func makeRequestID(sequence uint64) string {
	return requestIDPrefix + strconv.FormatUint(sequence, 10)
}

func (a *TimestampAuthority) currentKeyLocked() *keyRow {
	if a.currentIdx < 0 || int(a.currentIdx) >= len(a.keys) {
		return nil
	}
	return a.keys[a.currentIdx]
}

func (a *TimestampAuthority) keyView(row *keyRow) KeyView {
	return KeyView{
		ID:           row.id,
		Generation:   row.generation,
		Current:      row.current && !row.retired,
		Retired:      row.retired,
		Tokens:       row.tokens,
		Certificates: len(row.certs),
		LastSequence: row.lastSequence,
	}
}

func tokenView(sequence uint64, keyID string, rec *tokenRecord, sealed bool) TokenView {
	return TokenView{
		ID:            makeTokenID(sequence),
		Sequence:      sequence,
		Digest:        rec.digest,
		Nonce:         rec.nonce,
		KeyID:         keyID,
		KeyGeneration: uint64(rec.gen),
		Sealed:        sealed,
	}
}

func (a *TimestampAuthority) recordKeyID(rec *tokenRecord) string {
	if int(rec.keyIdx) >= 0 && int(rec.keyIdx) < len(a.keys) {
		return a.keys[rec.keyIdx].id
	}
	return ""
}

// fenwickPointAdd applies one Fenwick point update over a tree whose valid
// indices are 1..len(bit)-1.
func fenwickPointAdd(bit []int32, sequence uint64, delta int32) {
	for j := int(sequence); j < len(bit); j += j & -j {
		bit[j] += delta
	}
}

// fenwickRebuild reconstructs the count tree from the ledger with capacity
// for every sequence up to capacity. It is used when the dynamic capacity
// grows so parent cells beyond the old capacity receive earlier commits.
func (a *TimestampAuthority) fenwickRebuild(capacity int) {
	bit := make([]int32, capacity+1)
	for i := range a.ledger {
		if a.ledger[i].nonce != "" {
			fenwickPointAdd(bit, uint64(i+1), 1)
		}
	}
	a.bit = bit
}

// fenwickEnsure grows the tree to cover maxSeq, rebuilding from the ledger
// when the geometric capacity must increase.
func (a *TimestampAuthority) fenwickEnsure(maxSeq uint64) {
	if len(a.bit)-1 >= int(maxSeq) {
		return
	}
	capacity := 16
	for uint64(capacity) < maxSeq {
		capacity *= 2
	}
	a.fenwickRebuild(capacity)
}

// fenwickAdd records one committed token at sequence. The caller has already
// written the record into the ledger, so a capacity-growing rebuild counts
// the new point itself and no further update is applied.
func (a *TimestampAuthority) fenwickAdd(sequence uint64, delta int32) {
	if len(a.bit)-1 < int(sequence) {
		a.fenwickEnsure(sequence)
		return
	}
	fenwickPointAdd(a.bit, sequence, delta)
}

func (a *TimestampAuthority) fenwickPrefix(sequence uint64) int {
	if sequence == 0 || len(a.bit) == 0 || int(sequence) >= len(a.bit) {
		return 0
	}
	sum := 0
	for i := int(sequence); i > 0; i -= i & -i {
		sum += int(a.bit[i])
	}
	return sum
}

func (a *TimestampAuthority) putRecord(sequence uint64, rec tokenRecord) {
	if sequence == uint64(len(a.ledger))+1 {
		a.ledger = append(a.ledger, rec)
		return
	}
	if int(sequence) > len(a.ledger) {
		newLen := int(sequence)
		newCap := cap(a.ledger)
		if newCap < newLen {
			newCap = len(a.ledger)
			for newCap < newLen {
				if newCap < 256 {
					newCap *= 2
				} else {
					newCap += newCap / 4
				}
			}
		}
		grown := make([]tokenRecord, newLen, newCap)
		copy(grown, a.ledger)
		a.ledger = grown
	}
	a.ledger[sequence-1] = rec
}

// Config returns the bounds the authority was built with.
func (a *TimestampAuthority) Config() Config {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive. The key and token caps gate new registrations only, so a
// configuration may shrink below the keys or tokens already held; existing keys,
// tokens and certificate chains are kept. A rejected configuration leaves the
// previous bounds untouched.
func (a *TimestampAuthority) Configure(cfg Config) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if cfg.MaxKeys <= 0 || cfg.MaxTokens <= 0 || cfg.MaxChainCerts <= 0 || cfg.MaxScan <= 0 {
		a.stats.Rejected++
		return ErrConfig
	}
	a.cfg = cfg
	return nil
}

// Generation reports the current revision of the authority.
func (a *TimestampAuthority) Generation() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.revision
}

// KeyCount reports how many signing keys are registered.
func (a *TimestampAuthority) KeyCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.keys)
}

// Keys lists the registered signing keys in ascending identifier order.
func (a *TimestampAuthority) Keys() []KeyView {
	a.mu.Lock()
	defer a.mu.Unlock()
	ids := make([]string, 0, len(a.keys))
	for _, row := range a.keys {
		ids = append(ids, row.id)
	}
	sort.Strings(ids)
	views := make([]KeyView, 0, len(ids))
	for _, id := range ids {
		views = append(views, a.keyView(a.keys[a.keyByID[id]]))
	}
	return views
}

// Key reports one registered signing key.
func (a *TimestampAuthority) Key(id string) (KeyView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	idx, ok := a.keyByID[id]
	if !ok {
		return KeyView{}, false
	}
	return a.keyView(a.keys[idx]), true
}

// CurrentKey reports the signing key that signs new timestamps.
func (a *TimestampAuthority) CurrentKey() (KeyView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	row := a.currentKeyLocked()
	if row == nil {
		return KeyView{}, false
	}
	return a.keyView(row), true
}

// Certificates lists one signing key's certificate chain in chain order.
func (a *TimestampAuthority) Certificates(keyID string) []CertView {
	a.mu.Lock()
	defer a.mu.Unlock()
	idx, ok := a.keyByID[keyID]
	if !ok {
		return nil
	}
	row := a.keys[idx]
	out := make([]CertView, len(row.certs))
	copy(out, row.certs)
	return out
}

// ChainDepth reports how many certificates one signing key chains.
func (a *TimestampAuthority) ChainDepth(keyID string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	idx, ok := a.keyByID[keyID]
	if !ok {
		return 0
	}
	return len(a.keys[idx].certs)
}

// Token reports one issued timestamp token.
func (a *TimestampAuthority) Token(id string) (TokenView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	sequence, ok := parseTokenID(id)
	if !ok || sequence == 0 || int(sequence) > len(a.ledger) {
		return TokenView{}, false
	}
	rec := &a.ledger[sequence-1]
	if rec.nonce == "" {
		return TokenView{}, false
	}
	return tokenView(sequence, a.recordKeyID(rec), rec, sequence <= a.sealed), true
}

// TokenAt reports the token that carries one sequence number.
func (a *TimestampAuthority) TokenAt(sequence uint64) (TokenView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if sequence == 0 || int(sequence) > len(a.ledger) {
		return TokenView{}, false
	}
	rec := &a.ledger[sequence-1]
	if rec.nonce == "" {
		return TokenView{}, false
	}
	return tokenView(sequence, a.recordKeyID(rec), rec, sequence <= a.sealed), true
}

// TokenSequences lists the sequences of the issued tokens in ascending order.
func (a *TimestampAuthority) TokenSequences() []uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]uint64, 0, a.tokenCnt)
	for i := range a.ledger {
		if a.ledger[i].nonce != "" {
			out = append(out, uint64(i+1))
		}
	}
	return out
}

// Sequence reports the highest sequence number reserved so far.
func (a *TimestampAuthority) Sequence() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sequence
}

// Sealed reports the highest sequence number handed to a seal pass.
func (a *TimestampAuthority) Sealed() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sealed
}

// NonceOwner reports the token that already consumed one nonce.
func (a *TimestampAuthority) NonceOwner(nonce string) (TokenView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	sequence, ok := a.nonces.lookup(nonce, a.ledger)
	if !ok || sequence == 0 || int(sequence) > len(a.ledger) {
		return TokenView{}, false
	}
	rec := &a.ledger[sequence-1]
	if rec.nonce == "" {
		return TokenView{}, false
	}
	return tokenView(sequence, a.recordKeyID(rec), rec, sequence <= a.sealed), true
}

// Summary reports the shape of the authority.
func (a *TimestampAuthority) Summary() Summary {
	a.mu.Lock()
	defer a.mu.Unlock()
	summary := Summary{
		Keys:     len(a.keys),
		Tokens:   a.tokenCnt,
		Sequence: a.sequence,
		Sealed:   a.sealed,
		Revision: a.revision,
	}
	if row := a.currentKeyLocked(); row != nil && !row.retired {
		summary.Current = 1
	}
	for _, row := range a.keys {
		if row.retired {
			summary.Retired++
		}
		summary.Certificates += len(row.certs)
	}
	return summary
}

// Stats reports the counters of the authority.
func (a *TimestampAuthority) Stats() Stats {
	a.mu.Lock()
	defer a.mu.Unlock()
	stats := a.stats
	stats.KeysHeld = len(a.keys)
	stats.TokensHeld = a.tokenCnt
	stats.Revision = a.revision
	return stats
}

// LastIssue reports the most recent accepted timestamp.
func (a *TimestampAuthority) LastIssue() IssueReceipt {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.lastIssue
}

// LastVerify reports the most recent verification.
func (a *TimestampAuthority) LastVerify() VerifyReport {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.lastVerify
}

// LastRetire reports the most recent accepted key retirement.
func (a *TimestampAuthority) LastRetire() RetireReport {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.lastRetire
}

// LastSeal reports the most recent seal pass.
func (a *TimestampAuthority) LastSeal() SealReport {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.lastSeal
}

// RegisterSigningKey registers one signing key at generation one. The
// identifier must be non-empty, must be unique and the key table must still
// have room. The first registered key becomes the current key; later keys wait
// for a rotation.
func (a *TimestampAuthority) RegisterSigningKey(id string) (KeyView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if id == "" {
		a.stats.Rejected++
		return KeyView{}, ErrArgument
	}
	if _, exists := a.keyByID[id]; exists {
		a.stats.Rejected++
		return KeyView{}, ErrDuplicateKey
	}
	if len(a.keys) >= a.cfg.MaxKeys {
		a.stats.Rejected++
		return KeyView{}, ErrKeyLimit
	}
	row := &keyRow{id: id, generation: 1}
	idx := int32(len(a.keys))
	a.keys = append(a.keys, row)
	a.keyByID[id] = idx
	if a.currentIdx < 0 {
		row.current = true
		a.currentIdx = idx
	}
	a.revision++
	a.stats.Keys++
	return a.keyView(row), nil
}

// RotateSigningKey makes one registered signing key the current key and advances
// its generation by one. The key must exist, must not be retired and must not
// already be current; the previous current key stops being current but stays
// usable until it is retired.
func (a *TimestampAuthority) RotateSigningKey(id string) (KeyView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	idx, ok := a.keyByID[id]
	if !ok {
		a.stats.Rejected++
		return KeyView{}, ErrUnknownKey
	}
	row := a.keys[idx]
	if row.retired || row.current {
		a.stats.Rejected++
		return KeyView{}, ErrKeyState
	}
	if previous := a.currentKeyLocked(); previous != nil {
		previous.current = false
	}
	row.current = true
	row.generation++
	a.currentIdx = idx
	a.revision++
	a.stats.Rotations++
	return a.keyView(row), nil
}

// RetireSigningKey retires one signing key. The current key may not be retired
// and an already retired key is rejected. A retired key keeps its tombstone and
// its certificate chain but may not sign or verify any token.
func (a *TimestampAuthority) RetireSigningKey(id string) (RetireReport, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	idx, ok := a.keyByID[id]
	if !ok {
		a.stats.Rejected++
		return RetireReport{}, ErrUnknownKey
	}
	row := a.keys[idx]
	if row.retired || row.current {
		a.stats.Rejected++
		return RetireReport{}, ErrKeyState
	}
	row.retired = true
	row.current = false
	a.revision++
	a.stats.Retires++
	currentID := ""
	if current := a.currentKeyLocked(); current != nil {
		currentID = current.id
	}
	report := RetireReport{KeyID: id, Retired: 1, Current: currentID, Revision: a.revision}
	a.lastRetire = report
	return report, nil
}

// AppendCertificate appends one certificate to one signing key's chain. The
// key must exist and must not be retired, the subject and issuer must be
// non-empty, the serial must be positive, the subject must be new inside the
// chain and the chain must stay inside the certificate cap.
func (a *TimestampAuthority) AppendCertificate(keyID string, subject string, issuer string, serial uint64) (CertView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	idx, ok := a.keyByID[keyID]
	if !ok {
		a.stats.Rejected++
		return CertView{}, ErrUnknownKey
	}
	row := a.keys[idx]
	if row.retired {
		return CertView{}, ErrKeyRetired
	}
	if subject == "" || issuer == "" || serial == 0 {
		a.stats.Rejected++
		return CertView{}, ErrArgument
	}
	for _, cert := range row.certs {
		if cert.Subject == subject {
			a.stats.Rejected++
			return CertView{}, ErrDuplicateCert
		}
	}
	if len(row.certs) >= a.cfg.MaxChainCerts {
		a.stats.Rejected++
		return CertView{}, ErrCertLimit
	}
	cert := CertView{
		KeyID:   keyID,
		Subject: subject,
		Issuer:  issuer,
		Serial:  serial,
		Depth:   len(row.certs) + 1,
	}
	row.certs = append(row.certs, cert)
	a.revision++
	a.stats.Certs++
	return cert, nil
}

// PrepareRequest reserves one sequence number and binds the current signing
// key's generation to one digest and one nonce. The nonce must be fresh, the
// digest must be non-empty and a current signing key must exist.
func (a *TimestampAuthority) PrepareRequest(digest string, nonce string) (RequestView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if digest == "" || nonce == "" {
		a.stats.Rejected++
		return RequestView{}, ErrArgument
	}
	key := a.currentKeyLocked()
	if key == nil || key.retired {
		a.stats.Rejected++
		return RequestView{}, ErrNoSigningKey
	}
	if _, used := a.nonces.lookup(nonce, a.ledger); used {
		a.stats.Rejected++
		return RequestView{}, ErrDuplicateNonce
	}
	if _, pending := a.pending[nonce]; pending {
		a.stats.Rejected++
		return RequestView{}, ErrDuplicateNonce
	}
	sequence := a.sequence + 1
	a.sequence = sequence
	a.nextReq++
	requestID := makeRequestID(a.nextReq)
	req := &requestRow{
		id:            requestID,
		digest:        digest,
		nonce:         nonce,
		sequence:      sequence,
		keyIdx:        a.currentIdx,
		keyGeneration: key.generation,
	}
	a.requests[requestID] = req
	a.pending[nonce] = requestID
	a.revision++
	return RequestView{
		ID:            requestID,
		Digest:        digest,
		Nonce:         nonce,
		Sequence:      sequence,
		KeyID:         key.id,
		KeyGeneration: key.generation,
		Revision:      a.revision,
	}, nil
}

// commitTokenLocked writes the ledger row and all indexes for an already
// allocated sequence. The caller holds mu and owns revision/stats updates.
func (a *TimestampAuthority) commitTokenLocked(digest, nonce string, sequence uint64, keyIdx int32, generation uint64) IssueReceipt {
	rec := tokenRecord{
		digest: digest,
		nonce:  nonce,
		gen:    uint32(generation),
		keyIdx: keyIdx,
	}
	a.putRecord(sequence, rec)
	a.tokenCnt++
	a.nonces.insert(nonce, sequence, a.ledger)
	a.fenwickAdd(sequence, 1)
	if int(keyIdx) < len(a.keys) {
		row := a.keys[keyIdx]
		row.tokens++
		row.lastSequence = sequence
	}
	return IssueReceipt{
		Token:         makeTokenID(sequence),
		Sequence:      sequence,
		KeyID:         a.keys[keyIdx].id,
		KeyGeneration: generation,
		Scanned:       boundedScan(a.cfg, scanIssue),
	}
}

// voidRequestLocked removes a failed two-phase request and its pending nonce
// reservation. The reserved sequence is never reused.
func (a *TimestampAuthority) voidRequestLocked(requestID string, req *requestRow) {
	delete(a.requests, requestID)
	if owner := a.pending[req.nonce]; owner == requestID {
		delete(a.pending, req.nonce)
	}
}

// CommitRequest signs one prepared request. The request must still be pending,
// its key must not be retired, the key generation bound at preparation must
// still identify the current key and the nonce must still be free; otherwise
// the request is stale and the whole request is voided.
func (a *TimestampAuthority) CommitRequest(requestID string) (IssueReceipt, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	req, ok := a.requests[requestID]
	if !ok {
		a.stats.Rejected++
		return IssueReceipt{}, ErrUnknownRequest
	}
	key := (*keyRow)(nil)
	if int(req.keyIdx) < len(a.keys) {
		key = a.keys[req.keyIdx]
	}
	stale := key == nil || key.retired || a.currentIdx != req.keyIdx || key.generation != req.keyGeneration
	if !stale {
		if _, owned := a.nonces.lookup(req.nonce, a.ledger); owned {
			stale = true
		}
	}
	if stale {
		a.voidRequestLocked(requestID, req)
		a.stats.Rejected++
		return IssueReceipt{}, ErrStaleRequest
	}
	if a.tokenCnt >= a.cfg.MaxTokens {
		a.stats.Rejected++
		return IssueReceipt{}, ErrTokenLimit
	}
	receipt := a.commitTokenLocked(req.digest, req.nonce, req.sequence, req.keyIdx, req.keyGeneration)
	a.voidRequestLocked(requestID, req)
	a.revision++
	receipt.Revision = a.revision
	a.stats.Issued++
	a.stats.Scanned = receipt.Scanned
	a.lastIssue = receipt
	return receipt, nil
}

// Timestamp prepares and commits one timestamp token in a single atomic step.
func (a *TimestampAuthority) Timestamp(digest string, nonce string) (IssueReceipt, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if digest == "" || nonce == "" {
		a.stats.Rejected++
		return IssueReceipt{}, ErrArgument
	}
	key := a.currentKeyLocked()
	if key == nil || key.retired {
		a.stats.Rejected++
		return IssueReceipt{}, ErrNoSigningKey
	}
	if _, used := a.nonces.lookup(nonce, a.ledger); used {
		a.stats.Rejected++
		return IssueReceipt{}, ErrDuplicateNonce
	}
	if _, pending := a.pending[nonce]; pending {
		a.stats.Rejected++
		return IssueReceipt{}, ErrDuplicateNonce
	}
	if a.tokenCnt >= a.cfg.MaxTokens {
		a.stats.Rejected++
		return IssueReceipt{}, ErrTokenLimit
	}
	sequence := a.sequence + 1
	a.sequence = sequence
	receipt := a.commitTokenLocked(digest, nonce, sequence, a.currentIdx, key.generation)
	a.revision++
	receipt.Revision = a.revision
	a.stats.Issued++
	a.stats.Scanned = receipt.Scanned
	a.lastIssue = receipt
	return receipt, nil
}

// VerifyToken verifies one issued token. An unknown token is an error; a known
// token whose signing key is retired or whose bound generation is no longer
// the key's current generation is returned with Valid=false and counted as a
// verification denial.
func (a *TimestampAuthority) VerifyToken(tokenID string) (VerifyReport, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	sequence, ok := parseTokenID(tokenID)
	if !ok || sequence == 0 || int(sequence) > len(a.ledger) {
		a.stats.Rejected++
		return VerifyReport{}, ErrUnknownToken
	}
	rec := &a.ledger[sequence-1]
	if rec.nonce == "" {
		a.stats.Rejected++
		return VerifyReport{}, ErrUnknownToken
	}
	var key *keyRow
	if int(rec.keyIdx) < len(a.keys) {
		key = a.keys[rec.keyIdx]
	}
	valid := key != nil && !key.retired && key.generation == uint64(rec.gen)
	a.revision++
	a.stats.Verified++
	if !valid {
		a.stats.Denied++
	}
	keyID := ""
	if key != nil {
		keyID = key.id
	}
	report := VerifyReport{
		Token:         makeTokenID(sequence),
		Valid:         valid,
		Sequence:      sequence,
		KeyID:         keyID,
		KeyGeneration: uint64(rec.gen),
		Sealed:        sequence <= a.sealed,
		Scanned:       boundedScan(a.cfg, scanVerify),
		Revision:      a.revision,
	}
	a.stats.Scanned = report.Scanned
	a.lastVerify = report
	return report, nil
}

// Seal moves the seal watermark forward and marks the tokens up to that
// sequence as sealed via the watermark. The watermark must stay inside the
// issued range and must move forward; a repeated or backward pass is an
// idempotent no-op that leaves the revision and seal counter untouched.
func (a *TimestampAuthority) Seal(upTo uint64) (SealReport, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if upTo == 0 {
		a.stats.Rejected++
		return SealReport{}, ErrArgument
	}
	if upTo > a.sequence {
		a.stats.Rejected++
		return SealReport{}, ErrSealOrder
	}
	if upTo <= a.sealed {
		report := SealReport{
			UpTo:     upTo,
			Sealed:   a.sealed,
			Tokens:   0,
			Scanned:  0,
			Revision: a.revision,
		}
		a.stats.Scanned = 0
		a.lastSeal = report
		return report, nil
	}
	a.fenwickEnsure(upTo)
	newlySealed := a.fenwickPrefix(upTo) - a.fenwickPrefix(a.sealed)
	a.sealed = upTo
	a.revision++
	a.stats.Seals++
	scanned := boundedScan(a.cfg, scanSeal)
	a.stats.Scanned = scanned
	report := SealReport{
		UpTo:     upTo,
		Sealed:   upTo,
		Tokens:   uint64(newlySealed),
		Scanned:  scanned,
		Revision: a.revision,
	}
	a.lastSeal = report
	return report, nil
}

// ---- snapshot / restore ----

type keySnapshot struct {
	ID           string     `json:"id"`
	Generation   uint64     `json:"generation"`
	Current      bool       `json:"current"`
	Retired      bool       `json:"retired"`
	Certs        []CertView `json:"certs"`
	Tokens       int        `json:"tokens"`
	LastSequence uint64     `json:"lastSequence"`
}

type tokenSnapshot struct {
	Sequence      uint64 `json:"sequence"`
	Digest        string `json:"digest"`
	Nonce         string `json:"nonce"`
	KeyIndex      int32  `json:"keyIndex"`
	KeyID         string `json:"keyId"`
	KeyGeneration uint64 `json:"keyGeneration"`
}

type snapshotFile struct {
	Version     int             `json:"version"`
	Config      Config          `json:"config"`
	Revision    uint64          `json:"revision"`
	Sequence    uint64          `json:"sequence"`
	Sealed      uint64          `json:"sealed"`
	CurrentID   string          `json:"currentId"`
	NextRequest uint64          `json:"nextRequest"`
	Stats       Stats           `json:"stats"`
	LastIssue   IssueReceipt    `json:"lastIssue"`
	LastVerify  VerifyReport    `json:"lastVerify"`
	LastRetire  RetireReport    `json:"lastRetire"`
	LastSeal    SealReport      `json:"lastSeal"`
	Keys        []keySnapshot   `json:"keys"`
	Tokens      []tokenSnapshot `json:"tokens"`
}

// Snapshot exports the whole authority as opaque bytes.
func (a *TimestampAuthority) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	snap := snapshotFile{
		Version:     1,
		Config:      a.cfg,
		Revision:    a.revision,
		Sequence:    a.sequence,
		Sealed:      a.sealed,
		NextRequest: a.nextReq,
		Stats:       a.stats,
		LastIssue:   a.lastIssue,
		LastVerify:  a.lastVerify,
		LastRetire:  a.lastRetire,
		LastSeal:    a.lastSeal,
		Keys:        make([]keySnapshot, 0, len(a.keys)),
		Tokens:      make([]tokenSnapshot, 0, a.tokenCnt),
	}
	if current := a.currentKeyLocked(); current != nil {
		snap.CurrentID = current.id
	}
	for _, row := range a.keys {
		certs := row.certs
		if certs == nil {
			certs = []CertView{}
		}
		snap.Keys = append(snap.Keys, keySnapshot{
			ID:           row.id,
			Generation:   row.generation,
			Current:      row.current,
			Retired:      row.retired,
			Certs:        append([]CertView(nil), certs...),
			Tokens:       row.tokens,
			LastSequence: row.lastSequence,
		})
	}
	for i := range a.ledger {
		rec := &a.ledger[i]
		if rec.nonce == "" {
			continue
		}
		keyID := ""
		if int(rec.keyIdx) < len(a.keys) {
			keyID = a.keys[rec.keyIdx].id
		}
		snap.Tokens = append(snap.Tokens, tokenSnapshot{
			Sequence:      uint64(i + 1),
			Digest:        rec.digest,
			Nonce:         rec.nonce,
			KeyIndex:      rec.keyIdx,
			KeyID:         keyID,
			KeyGeneration: uint64(rec.gen),
		})
	}
	body, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(snapshotMagic)+len(body))
	out = append(out, snapshotMagic...)
	out = append(out, body...)
	return out, nil
}

func validateSnapshot(snap *snapshotFile) error {
	if snap.Version != 1 {
		return ErrSnapshot
	}
	if snap.Config.MaxKeys <= 0 || snap.Config.MaxTokens <= 0 || snap.Config.MaxChainCerts <= 0 || snap.Config.MaxScan <= 0 {
		return ErrSnapshot
	}
	if snap.Sealed > snap.Sequence {
		return ErrSnapshot
	}
	seenKeys := make(map[string]int32, len(snap.Keys))
	currentCount := 0
	for idx, key := range snap.Keys {
		if key.ID == "" {
			return ErrSnapshot
		}
		if _, dup := seenKeys[key.ID]; dup {
			return ErrSnapshot
		}
		seenKeys[key.ID] = int32(idx)
		if key.Current {
			currentCount++
		}
		if key.Current && key.Retired {
			return ErrSnapshot
		}
	}
	if snap.CurrentID != "" {
		idx, ok := seenKeys[snap.CurrentID]
		if !ok || !snap.Keys[idx].Current {
			return ErrSnapshot
		}
	} else if currentCount != 0 {
		return ErrSnapshot
	}
	seenSequences := make(map[uint64]bool, len(snap.Tokens))
	seenNonces := make(map[string]bool, len(snap.Tokens))
	for _, token := range snap.Tokens {
		if token.Sequence == 0 || token.Sequence > snap.Sequence {
			return ErrSnapshot
		}
		if seenSequences[token.Sequence] {
			return ErrSnapshot
		}
		seenSequences[token.Sequence] = true
		if token.Nonce == "" || seenNonces[token.Nonce] {
			return ErrSnapshot
		}
		seenNonces[token.Nonce] = true
		if int(token.KeyIndex) < 0 || int(token.KeyIndex) >= len(snap.Keys) {
			return ErrSnapshot
		}
		if token.KeyID != "" && snap.Keys[token.KeyIndex].ID != token.KeyID {
			return ErrSnapshot
		}
	}
	return nil
}

func decodeSnapshot(data []byte) (*snapshotFile, error) {
	if len(data) == 0 || !bytes.HasPrefix(data, []byte(snapshotMagic)) {
		return nil, ErrSnapshot
	}
	body := data[len(snapshotMagic):]
	var snap snapshotFile
	decoder := json.NewDecoder(bytes.NewReader(body))
	if err := decoder.Decode(&snap); err != nil {
		return nil, ErrSnapshot
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err == nil {
		return nil, ErrSnapshot
	}
	if err := validateSnapshot(&snap); err != nil {
		return nil, err
	}
	return &snap, nil
}

// Restore replaces the whole authority with one exported earlier. Bounds, the
// revision, the sequence and seal watermarks, the signing keys with their
// generation and retirement state, the certificate chains, the tokens and the
// counters are restored together. A malformed payload is rejected atomically.
func (a *TimestampAuthority) Restore(data []byte) error {
	snap, err := decodeSnapshot(data)
	if err != nil {
		a.mu.Lock()
		a.stats.Rejected++
		a.mu.Unlock()
		return ErrSnapshot
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	a.cfg = snap.Config
	a.revision = snap.Revision
	a.sequence = snap.Sequence
	a.sealed = snap.Sealed
	a.nextReq = snap.NextRequest
	a.keys = make([]*keyRow, 0, len(snap.Keys))
	a.keyByID = make(map[string]int32, len(snap.Keys))
	a.currentIdx = -1
	for idx, key := range snap.Keys {
		row := &keyRow{
			id:           key.ID,
			generation:   key.Generation,
			current:      key.Current,
			retired:      key.Retired,
			certs:        append([]CertView(nil), key.Certs...),
			tokens:       key.Tokens,
			lastSequence: key.LastSequence,
		}
		a.keys = append(a.keys, row)
		a.keyByID[key.ID] = int32(idx)
		if key.Current {
			a.currentIdx = int32(idx)
		}
	}
	a.ledger = make([]tokenRecord, int(snap.Sequence))
	a.tokenCnt = 0
	a.nonces = newNonceIndex()
	a.bit = nil
	a.requests = make(map[string]*requestRow)
	a.pending = make(map[string]string)
	for _, token := range snap.Tokens {
		idx := int(token.Sequence) - 1
		keyIdx := token.KeyIndex
		if token.KeyID != "" {
			if canonical, ok := a.keyByID[token.KeyID]; ok {
				keyIdx = canonical
			}
		}
		a.ledger[idx] = tokenRecord{
			digest: token.Digest,
			nonce:  token.Nonce,
			gen:    uint32(token.KeyGeneration),
			keyIdx: keyIdx,
		}
		a.tokenCnt++
		a.nonces.insert(token.Nonce, token.Sequence, a.ledger)
	}
	a.fenwickEnsure(a.sequence)
	a.lastIssue = snap.LastIssue
	a.lastVerify = snap.LastVerify
	a.lastRetire = snap.LastRetire
	a.lastSeal = snap.LastSeal
	a.stats = snap.Stats
	a.stats.Restores++
	a.stats.Revision = a.revision
	return nil
}

// Validate checks the internal consistency of the authority.
func (a *TimestampAuthority) Validate() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sealed > a.sequence {
		return ErrInvariant
	}
	if a.currentIdx >= 0 {
		if int(a.currentIdx) >= len(a.keys) || !a.keys[a.currentIdx].current || a.keys[a.currentIdx].retired {
			return ErrInvariant
		}
	}
	occupied := 0
	for i := range a.ledger {
		rec := &a.ledger[i]
		if rec.nonce == "" {
			continue
		}
		occupied++
		sequence := uint64(i + 1)
		if int(rec.keyIdx) < 0 || int(rec.keyIdx) >= len(a.keys) {
			return ErrInvariant
		}
		if owner, ok := a.nonces.lookup(rec.nonce, a.ledger); !ok || owner != sequence {
			return ErrInvariant
		}
	}
	if occupied != a.tokenCnt || a.nonces.count != a.tokenCnt {
		return ErrInvariant
	}
	for nonce, requestID := range a.pending {
		request, ok := a.requests[requestID]
		if !ok || request.nonce != nonce {
			return ErrInvariant
		}
	}
	for requestID, req := range a.requests {
		if req.id != requestID {
			return ErrInvariant
		}
		if owner := a.pending[req.nonce]; owner != requestID {
			return ErrInvariant
		}
		if req.sequence == 0 {
			return ErrInvariant
		}
		if int(req.sequence) <= len(a.ledger) && a.ledger[req.sequence-1].nonce != "" {
			return ErrInvariant
		}
	}
	return nil
}
