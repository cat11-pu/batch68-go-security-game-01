package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"sync"
	"time"
)

// Errors reported while configuring the gate and processing encrypted
// assertions.
var (
	ErrInvalidConfig     = errors.New("invalid configuration")
	ErrAssertionRejected = errors.New("encrypted assertion rejected")
	ErrBadSnapshot       = errors.New("malformed snapshot")
)

// GateConfig carries the single accepted key transport algorithm, the single
// accepted content encryption algorithm, the recipient fingerprint and the
// processing limits.
type GateConfig struct {
	KeyTransportAlgorithm string
	ContentAlgorithm      string
	RecipientFingerprint  string
	MaxCiphertextBytes    int
	MaxDecryptAttempts    int
	ClockSkew             time.Duration
}

// AssertionExpectations carries the issuer, audience and recipient values the
// decrypted assertion must match.
type AssertionExpectations struct {
	Issuer    string
	Audience  string
	Recipient string
}

// EncryptedKey is one encrypted content key beneath an encrypted assertion.
type EncryptedKey struct {
	Algorithm string
	Recipient string
	Value     string
}

// EncryptedAssertion is one encrypted assertion element together with its
// encrypted keys.
type EncryptedAssertion struct {
	Ciphertext       string
	Keys             []EncryptedKey
	ContentAlgorithm string
}

// EncryptedAssertionResponse is the response carrying encrypted assertions.
type EncryptedAssertionResponse struct {
	Assertions []EncryptedAssertion
}

// DecryptedAssertion is what the injected decryptor returns after unwrapping
// the content key and decrypting the assertion bytes.
type DecryptedAssertion struct {
	ID           string
	Issuer       string
	Audience     string
	Recipient    string
	NotBefore    time.Time
	NotOnOrAfter time.Time
	SignedBytes  []byte
	Signature    []byte
}

// AssertionDecryptor unwraps the content key, decrypts the ciphertext and
// verifies the inner signature over the exact decrypted bytes.
type AssertionDecryptor interface {
	Decrypt(key EncryptedKey, ciphertext string) (DecryptedAssertion, error)
	Verify(assertion DecryptedAssertion) bool
}

// AssertionResult reports the assertion consumed by a successful processing
// step.
type AssertionResult struct {
	AssertionID string
	Issuer      string
	Audience    string
	ConsumedAt  time.Time
}

// GateStats reports the counters kept by the gate.
type GateStats struct {
	Received          int
	Rejected          int
	Decrypted         int
	Verified          int
	Consumed          int
	AttemptsExhausted int
}

// SamlEncryptedAssertionGate validates encrypted assertion structure,
// decrypts it through the injected decryptor, verifies the inner signature and
// consumes assertion identifiers exactly once.
type SamlEncryptedAssertionGate struct {
	cfg           GateConfig
	decryptor     AssertionDecryptor
	mu            sync.Mutex
	now           time.Time
	expectations  AssertionExpectations
	consumed      map[string]AssertionResult
	consumedBody  map[string]struct{}
	inFlight      map[inFlightToken]struct{}
	failedDecrypt int
	closed        bool
	generation    uint64
	stats         GateStats
}

// NewSamlEncryptedAssertionGate builds a gate with the given limits and
// decryptor dependency.
func NewSamlEncryptedAssertionGate(cfg GateConfig, decryptor AssertionDecryptor) (*SamlEncryptedAssertionGate, error) {
	if isNil(decryptor) || !validConfig(cfg) {
		return nil, ErrInvalidConfig
	}
	return &SamlEncryptedAssertionGate{
		cfg:          cfg,
		decryptor:    decryptor,
		now:          time.Now(),
		consumed:     make(map[string]AssertionResult),
		consumedBody: make(map[string]struct{}),
		inFlight:     make(map[inFlightToken]struct{}),
	}, nil
}

func isNil(value any) bool {
	if value == nil {
		return true
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return reflected.IsNil()
	default:
		return false
	}
}

func validConfig(cfg GateConfig) bool {
	return !blank(cfg.KeyTransportAlgorithm) &&
		!blank(cfg.ContentAlgorithm) &&
		!blank(cfg.RecipientFingerprint) &&
		cfg.MaxCiphertextBytes > 0 &&
		cfg.MaxDecryptAttempts > 0 &&
		cfg.ClockSkew >= 0
}

func blank(value string) bool {
	return strings.TrimSpace(value) == ""
}

// Config returns the limits the gate was built with.
func (g *SamlEncryptedAssertionGate) Config() GateConfig {
	return g.cfg
}

// SetNow moves the module clock used for assertion validity checks.
func (g *SamlEncryptedAssertionGate) SetNow(now time.Time) {
	g.mu.Lock()
	g.now = now
	g.mu.Unlock()
}

// SetExpectations sets the issuer, audience and recipient values required from
// every decrypted assertion.
func (g *SamlEncryptedAssertionGate) SetExpectations(exp AssertionExpectations) error {
	if blank(exp.Issuer) || blank(exp.Audience) || blank(exp.Recipient) {
		return ErrInvalidConfig
	}
	g.mu.Lock()
	g.expectations = exp
	g.mu.Unlock()
	return nil
}

// Expectations returns the currently required issuer, audience and recipient.
func (g *SamlEncryptedAssertionGate) Expectations() AssertionExpectations {
	g.mu.Lock()
	exp := g.expectations
	g.mu.Unlock()
	return exp
}

// ValidateStructure checks the uniqueness, algorithms, recipient fingerprint
// and ciphertext size of a response, returning the uniform rejection error.
func (g *SamlEncryptedAssertionGate) ValidateStructure(response EncryptedAssertionResponse) error {
	_, _, err := validateStructure(g.cfg, response)
	return err
}

// StructureDigest returns the digest of the encrypted structure used to detect
// changes between receipt and decryption.
func (g *SamlEncryptedAssertionGate) StructureDigest(response EncryptedAssertionResponse) (string, error) {
	response = copyResponse(response)
	if err := structureError(g.cfg, response); err != nil {
		return "", err
	}
	return digestResponse(response), nil
}

// Process decrypts, verifies, validates and consumes one encrypted assertion
// in a single atomic step.
func (g *SamlEncryptedAssertionGate) Process(response EncryptedAssertionResponse) (AssertionResult, error) {
	g.mu.Lock()
	g.stats.Received++
	if g.closed {
		g.stats.Rejected++
		g.mu.Unlock()
		return AssertionResult{}, ErrAssertionRejected
	}
	generation := g.generation
	now := g.now
	exp := g.expectations
	g.mu.Unlock()

	response = copyResponse(response)
	assertion, key, err := validateStructure(g.cfg, response)
	if err != nil {
		g.rejectProcessing(generation)
		return AssertionResult{}, ErrAssertionRejected
	}
	bodyDigest := digestResponse(response)
	token := inFlightToken{generation: generation, digest: bodyDigest}

	g.mu.Lock()
	if g.generation != generation {
		g.mu.Unlock()
		return AssertionResult{}, ErrAssertionRejected
	}
	if g.closed {
		g.stats.Rejected++
		g.mu.Unlock()
		return AssertionResult{}, ErrAssertionRejected
	}
	if _, ok := g.consumedBody[bodyDigest]; ok {
		g.stats.Rejected++
		g.mu.Unlock()
		return AssertionResult{}, ErrAssertionRejected
	}
	if _, ok := g.inFlight[token]; ok {
		g.stats.Rejected++
		g.mu.Unlock()
		return AssertionResult{}, ErrAssertionRejected
	}
	g.inFlight[token] = struct{}{}
	g.mu.Unlock()

	doc, decryptErr := decryptSafely(g.decryptor, key, assertion.Ciphertext)

	g.mu.Lock()
	delete(g.inFlight, token)
	if g.generation != generation {
		g.mu.Unlock()
		return AssertionResult{}, ErrAssertionRejected
	}
	if decryptErr != nil {
		g.stats.Rejected++
		g.failedDecrypt++
		if !g.closed && g.failedDecrypt >= g.cfg.MaxDecryptAttempts {
			g.closed = true
			g.stats.AttemptsExhausted++
		}
		g.mu.Unlock()
		return AssertionResult{}, ErrAssertionRejected
	}
	g.stats.Decrypted++
	g.mu.Unlock()

	doc = copyDecrypted(doc)
	verified, verifyPanicked := verifySafely(g.decryptor, doc)
	if verifyPanicked || !verified {
		g.rejectProcessing(generation)
		return AssertionResult{}, ErrAssertionRejected
	}

	g.mu.Lock()
	if g.generation != generation {
		g.mu.Unlock()
		return AssertionResult{}, ErrAssertionRejected
	}
	g.stats.Verified++
	g.mu.Unlock()

	if !assertionMatches(doc, exp, now, g.cfg.ClockSkew) {
		g.rejectProcessing(generation)
		return AssertionResult{}, ErrAssertionRejected
	}

	result := AssertionResult{
		AssertionID: doc.ID,
		Issuer:      doc.Issuer,
		Audience:    doc.Audience,
		ConsumedAt:  now,
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.generation != generation {
		return AssertionResult{}, ErrAssertionRejected
	}
	if g.closed {
		g.stats.Rejected++
		return AssertionResult{}, ErrAssertionRejected
	}
	if _, ok := g.consumed[doc.ID]; ok {
		g.stats.Rejected++
		return AssertionResult{}, ErrAssertionRejected
	}
	g.consumed[doc.ID] = result
	g.consumedBody[bodyDigest] = struct{}{}
	g.stats.Consumed++
	return result, nil
}

type inFlightToken struct {
	generation uint64
	digest     string
}

func (g *SamlEncryptedAssertionGate) rejectProcessing(generation uint64) {
	g.mu.Lock()
	if g.generation == generation {
		g.stats.Rejected++
	}
	g.mu.Unlock()
}

func decryptSafely(decryptor AssertionDecryptor, key EncryptedKey, ciphertext string) (doc DecryptedAssertion, err error) {
	deferred := true
	defer func() {
		if deferred {
			if recovered := recover(); recovered != nil {
				doc = DecryptedAssertion{}
				err = ErrAssertionRejected
			}
		}
	}()
	doc, err = decryptor.Decrypt(key, ciphertext)
	if err != nil {
		err = ErrAssertionRejected
	}
	deferred = false
	return doc, err
}

func verifySafely(decryptor AssertionDecryptor, assertion DecryptedAssertion) (ok bool, panicked bool) {
	defer func() {
		if recover() != nil {
			ok = false
			panicked = true
		}
	}()
	return decryptor.Verify(assertion), false
}

func copyResponse(response EncryptedAssertionResponse) EncryptedAssertionResponse {
	copied := EncryptedAssertionResponse{Assertions: make([]EncryptedAssertion, len(response.Assertions))}
	for i, assertion := range response.Assertions {
		copied.Assertions[i].Ciphertext = assertion.Ciphertext
		copied.Assertions[i].ContentAlgorithm = assertion.ContentAlgorithm
		copied.Assertions[i].Keys = make([]EncryptedKey, len(assertion.Keys))
		copy(copied.Assertions[i].Keys, assertion.Keys)
	}
	return copied
}

func copyDecrypted(doc DecryptedAssertion) DecryptedAssertion {
	doc.SignedBytes = append([]byte(nil), doc.SignedBytes...)
	doc.Signature = append([]byte(nil), doc.Signature...)
	return doc
}

func validateStructure(cfg GateConfig, response EncryptedAssertionResponse) (EncryptedAssertion, EncryptedKey, error) {
	if err := structureError(cfg, response); err != nil {
		return EncryptedAssertion{}, EncryptedKey{}, err
	}
	return response.Assertions[0], response.Assertions[0].Keys[0], nil
}

func structureError(cfg GateConfig, response EncryptedAssertionResponse) error {
	if len(response.Assertions) != 1 {
		return ErrAssertionRejected
	}
	assertion := response.Assertions[0]
	if assertion.ContentAlgorithm != cfg.ContentAlgorithm {
		return ErrAssertionRejected
	}
	if blank(assertion.Ciphertext) || len(assertion.Ciphertext) > cfg.MaxCiphertextBytes {
		return ErrAssertionRejected
	}
	if len(assertion.Keys) != 1 {
		return ErrAssertionRejected
	}
	key := assertion.Keys[0]
	if key.Algorithm != cfg.KeyTransportAlgorithm || key.Recipient != cfg.RecipientFingerprint || blank(key.Value) {
		return ErrAssertionRejected
	}
	return nil
}

func digestResponse(response EncryptedAssertionResponse) string {
	hash := sha256.New()
	writeHashString(hash, "saml-encrypted-assertion-response-v1")
	writeHashInt(hash, len(response.Assertions))
	for _, assertion := range response.Assertions {
		writeHashString(hash, assertion.Ciphertext)
		writeHashString(hash, assertion.ContentAlgorithm)
		writeHashInt(hash, len(assertion.Keys))
		for _, key := range assertion.Keys {
			writeHashString(hash, key.Algorithm)
			writeHashString(hash, key.Recipient)
			writeHashString(hash, key.Value)
		}
	}
	return hex.EncodeToString(hash.Sum(nil))
}

type hashWriter interface {
	Write([]byte) (int, error)
}

func writeHashString(writer hashWriter, value string) {
	writeHashInt(writer, len(value))
	_, _ = writer.Write([]byte(value))
}

func writeHashInt(writer hashWriter, value int) {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], uint64(value))
	_, _ = writer.Write(encoded[:])
}

func assertionMatches(doc DecryptedAssertion, exp AssertionExpectations, now time.Time, skew time.Duration) bool {
	if blank(doc.ID) || len(doc.SignedBytes) == 0 || len(doc.Signature) == 0 {
		return false
	}
	if doc.Issuer != exp.Issuer || doc.Audience != exp.Audience || doc.Recipient != exp.Recipient {
		return false
	}
	if doc.NotBefore.IsZero() || doc.NotOnOrAfter.IsZero() {
		return false
	}
	validFrom := doc.NotBefore.Add(-skew)
	validUntil := doc.NotOnOrAfter.Add(skew)
	return !now.Before(validFrom) && now.Before(validUntil)
}

// Consumed reports whether an assertion identifier was already consumed.
func (g *SamlEncryptedAssertionGate) Consumed(assertionID string) bool {
	g.mu.Lock()
	_, ok := g.consumed[assertionID]
	g.mu.Unlock()
	return ok
}

// RemainingAttempts returns the decryption attempts left before the gate
// closes.
func (g *SamlEncryptedAssertionGate) RemainingAttempts() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return 0
	}
	remaining := g.cfg.MaxDecryptAttempts - g.failedDecrypt
	if remaining < 0 {
		return 0
	}
	return remaining
}

// Stats reports receipt, rejection, decryption, verification and consumption
// counters.
func (g *SamlEncryptedAssertionGate) Stats() GateStats {
	g.mu.Lock()
	stats := g.stats
	g.mu.Unlock()
	return stats
}

const snapshotFormat = "saml-encrypted-assertion-gate-v1"

type snapshotEnvelope struct {
	Format   string          `json:"format"`
	Checksum string          `json:"checksum"`
	State    json.RawMessage `json:"state"`
}

type snapshotState struct {
	Consumed       map[string]AssertionResult `json:"consumed"`
	ConsumedBodies []string                   `json:"consumed_bodies"`
	FailedDecrypt  int                        `json:"failed_decrypt"`
	Closed         bool                       `json:"closed"`
	Stats          GateStats                  `json:"stats"`
}

// Snapshot exports consumed identifiers, failure counters, closure state and
// counters as one batch.
func (g *SamlEncryptedAssertionGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	state := snapshotState{
		Consumed:       make(map[string]AssertionResult, len(g.consumed)),
		ConsumedBodies: make([]string, 0, len(g.consumedBody)),
		FailedDecrypt:  g.failedDecrypt,
		Closed:         g.closed,
		Stats:          g.stats,
	}
	for id, result := range g.consumed {
		state.Consumed[id] = result
	}
	for digest := range g.consumedBody {
		state.ConsumedBodies = append(state.ConsumedBodies, digest)
	}
	g.mu.Unlock()
	sortSnapshotBodies(state.ConsumedBodies)

	stateBytes, err := json.Marshal(state)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	envelope := snapshotEnvelope{
		Format:   snapshotFormat,
		Checksum: checksum(stateBytes),
		State:    stateBytes,
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

func sortSnapshotBodies(bodies []string) {
	for i := 1; i < len(bodies); i++ {
		for j := i; j > 0 && bodies[j] < bodies[j-1]; j-- {
			bodies[j], bodies[j-1] = bodies[j-1], bodies[j]
		}
	}
}

func checksum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Restore replaces the whole gate state from a snapshot.
func (g *SamlEncryptedAssertionGate) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := decodeStrict(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if len(envelope.State) == 0 || len(envelope.Checksum) != sha256.Size*2 {
		return ErrBadSnapshot
	}
	if envelope.Format != snapshotFormat || envelope.Checksum != checksum(envelope.State) {
		return ErrBadSnapshot
	}
	var state snapshotState
	if err := decodeStrict(envelope.State, &state); err != nil {
		return ErrBadSnapshot
	}
	if state.Consumed == nil || !validSnapshotState(state, g.cfg.MaxDecryptAttempts) {
		return ErrBadSnapshot
	}
	for id, result := range state.Consumed {
		if blank(id) || result.AssertionID != id || blank(result.Issuer) || blank(result.Audience) {
			return ErrBadSnapshot
		}
	}
	bodies := make(map[string]struct{}, len(state.ConsumedBodies))
	for _, body := range state.ConsumedBodies {
		if len(body) != sha256.Size*2 {
			return ErrBadSnapshot
		}
		if _, err := hex.DecodeString(body); err != nil {
			return ErrBadSnapshot
		}
		if _, ok := bodies[body]; ok {
			return ErrBadSnapshot
		}
		bodies[body] = struct{}{}
	}

	g.mu.Lock()
	g.consumed = make(map[string]AssertionResult, len(state.Consumed))
	for id, result := range state.Consumed {
		g.consumed[id] = result
	}
	g.consumedBody = bodies
	g.inFlight = make(map[inFlightToken]struct{})
	g.failedDecrypt = state.FailedDecrypt
	g.closed = state.Closed
	g.generation++
	g.stats = state.Stats
	g.mu.Unlock()
	return nil
}

func decodeStrict(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("trailing snapshot data")
	}
	return nil
}

func validSnapshotState(state snapshotState, maxAttempts int) bool {
	if state.FailedDecrypt < 0 || state.FailedDecrypt > maxAttempts {
		return false
	}
	if state.Closed && state.FailedDecrypt < maxAttempts {
		return false
	}
	if !state.Closed && state.FailedDecrypt >= maxAttempts {
		return false
	}
	if state.Stats.Received < 0 || state.Stats.Rejected < 0 || state.Stats.Decrypted < 0 ||
		state.Stats.Verified < 0 || state.Stats.Consumed < 0 || state.Stats.AttemptsExhausted < 0 {
		return false
	}
	return true
}
