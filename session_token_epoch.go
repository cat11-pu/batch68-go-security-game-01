package task

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the session epoch gate.
var (
	ErrInvalidIdentity    = errors.New("invalid identity")
	ErrInvalidEpochConfig = errors.New("invalid epoch config")
	ErrBadEpochSnapshot   = errors.New("malformed snapshot")
	ErrSessionLimit       = errors.New("session limit reached")
	ErrSessionUnknown     = errors.New("session not found")
	ErrInvalidToken       = errors.New("invalid token")
	ErrStaleEpoch         = errors.New("stale epoch")
)

// Epoch states reported by the gate.
const (
	EpochStateActive  = "active"
	EpochStateRetired = "retired"
)

const (
	snapshotMagic      = "SEGATE01"
	snapshotDigestSize = sha256.Size
)

// TokenEpochConfig bounds one session epoch gate.
type TokenEpochConfig struct {
	MaxEpochs           int
	MaxSessionsPerEpoch int
	MaxEpochCompares    int
}

// EpochToken is a session credential bound to one epoch.
type EpochToken struct {
	ID       string
	Identity string
	Epoch    uint64
	Proof    []byte
}

// EpochClaim is the identity carried by a validated token.
type EpochClaim struct {
	ID       string
	Identity string
	Epoch    uint64
}

// EpochRecordView reports the observable state of one retained epoch.
type EpochRecordView struct {
	Number uint64
	State  string
	Issued int
}

// EpochGateStats counts the activity of one gate.
type EpochGateStats struct {
	Issued         int64 `json:"issued"`
	Validated      int64 `json:"validated"`
	Rotations      int64 `json:"rotations"`
	Rejected       int64 `json:"rejected"`
	EpochCompares  int64 `json:"epoch_compares"`
	ActiveSessions int   `json:"active_sessions"`
	RetainedEpochs int   `json:"retained_epochs"`
}

// epochRecord is one retained epoch and its private proof material.
type epochRecord struct {
	number uint64
	key    [32]byte
	state  string
	issued int
	live   int
}

// sessionRecord is one issued session.
type sessionRecord struct {
	identity string
	epoch    uint64
	proof    []byte
}

type snapshotState struct {
	Generation uint64            `json:"generation"`
	Base       []byte            `json:"base"`
	Epochs     []snapshotEpoch   `json:"epochs"`
	Sessions   []snapshotSession `json:"sessions"`
	Counters   snapshotCounters  `json:"counters"`
}

type snapshotEpoch struct {
	Number uint64 `json:"number"`
	Key    []byte `json:"key"`
	State  string `json:"state"`
	Issued int    `json:"issued"`
}

type snapshotSession struct {
	ID       string `json:"id"`
	Identity string `json:"identity"`
	Epoch    uint64 `json:"epoch"`
	Proof    []byte `json:"proof"`
}

type snapshotCounters struct {
	Issued        int64 `json:"issued"`
	Validated     int64 `json:"validated"`
	Rotations     int64 `json:"rotations"`
	Rejected      int64 `json:"rejected"`
	EpochCompares int64 `json:"epoch_compares"`
}

// SessionEpochGate issues and validates session tokens per epoch.
type SessionEpochGate struct {
	cfg TokenEpochConfig

	mu         sync.Mutex
	generation uint64
	base       [32]byte
	epochs     map[uint64]*epochRecord
	sessions   map[string]sessionRecord
	stats      EpochGateStats
}

// NewSessionEpochGate builds a usable gate with the given bounds.
func NewSessionEpochGate(cfg TokenEpochConfig) *SessionEpochGate {
	base := randomBase()
	return &SessionEpochGate{
		cfg:        cfg,
		generation: 1,
		base:       base,
		epochs: map[uint64]*epochRecord{
			1: {number: 1, key: deriveEpochKey(base, 1), state: EpochStateActive},
		},
		sessions: make(map[string]sessionRecord),
	}
}

// Config returns the bounds the gate was built with.
func (g *SessionEpochGate) Config() TokenEpochConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// Configure replaces the bounds without touching retained epochs.
func (g *SessionEpochGate) Configure(cfg TokenEpochConfig) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if cfg.MaxEpochs <= 0 || cfg.MaxSessionsPerEpoch <= 0 || cfg.MaxEpochCompares <= 0 {
		g.stats.Rejected++
		return ErrInvalidEpochConfig
	}
	g.cfg = cfg
	return nil
}

// IssueSession issues one session token in the current epoch.
func (g *SessionEpochGate) IssueSession(identity string) (EpochToken, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(identity) == "" {
		g.stats.Rejected++
		return EpochToken{}, ErrInvalidIdentity
	}
	record := g.epochs[g.generation]
	if record == nil {
		g.stats.Rejected++
		return EpochToken{}, ErrStaleEpoch
	}
	if g.cfg.MaxSessionsPerEpoch <= 0 {
		g.stats.Rejected++
		return EpochToken{}, ErrInvalidEpochConfig
	}
	if record.live >= g.cfg.MaxSessionsPerEpoch {
		g.stats.Rejected++
		return EpochToken{}, ErrSessionLimit
	}

	id := fmt.Sprintf("sess-%d", g.stats.Issued+1)
	proof := proofFor(record.key, id, identity, g.generation)
	g.sessions[id] = sessionRecord{
		identity: identity,
		epoch:    g.generation,
		proof:    cloneBytes(proof),
	}
	record.live++
	record.issued++
	g.stats.Issued++

	return EpochToken{
		ID:       id,
		Identity: identity,
		Epoch:    g.generation,
		Proof:    cloneBytes(proof),
	}, nil
}

// RetireSession ends one session immediately.
func (g *SessionEpochGate) RetireSession(token EpochToken) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	session, ok := g.sessions[token.ID]
	if !ok {
		g.stats.Rejected++
		return ErrSessionUnknown
	}
	if token.Epoch != session.epoch {
		g.stats.Rejected++
		return ErrStaleEpoch
	}
	record := g.epochs[session.epoch]
	if record == nil {
		g.stats.Rejected++
		return ErrStaleEpoch
	}
	expected := proofFor(record.key, token.ID, token.Identity, token.Epoch)
	if token.Identity != session.identity || !hmac.Equal(expected, token.Proof) {
		g.stats.Rejected++
		return ErrInvalidToken
	}

	delete(g.sessions, token.ID)
	if record.live > 0 {
		record.live--
	}
	return nil
}

// ValidateSession checks one token against the current epoch.
func (g *SessionEpochGate) ValidateSession(token EpochToken) (EpochClaim, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.stats.EpochCompares++
	if token.Epoch != g.generation {
		g.stats.Rejected++
		return EpochClaim{}, ErrStaleEpoch
	}
	record := g.epochs[token.Epoch]
	if record == nil || record.state != EpochStateActive {
		g.stats.Rejected++
		return EpochClaim{}, ErrStaleEpoch
	}
	session, ok := g.sessions[token.ID]
	if !ok {
		g.stats.Rejected++
		return EpochClaim{}, ErrSessionUnknown
	}
	if session.epoch != token.Epoch || session.identity != token.Identity {
		g.stats.Rejected++
		return EpochClaim{}, ErrInvalidToken
	}
	expected := proofFor(record.key, token.ID, token.Identity, token.Epoch)
	if !hmac.Equal(expected, token.Proof) {
		g.stats.Rejected++
		return EpochClaim{}, ErrInvalidToken
	}

	g.stats.Validated++
	return EpochClaim{ID: token.ID, Identity: token.Identity, Epoch: token.Epoch}, nil
}

// RotateEpoch creates the next epoch and retires the current one.
func (g *SessionEpochGate) RotateEpoch() (EpochRecordView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if record := g.epochs[g.generation]; record != nil {
		record.state = EpochStateRetired
	}
	for _, record := range g.epochs {
		record.live = 0
	}
	g.sessions = make(map[string]sessionRecord)

	next := g.generation + 1
	record := &epochRecord{
		number: next,
		key:    deriveEpochKey(g.base, next),
		state:  EpochStateActive,
	}
	g.epochs[next] = record
	g.generation = next
	g.trimEpochsLocked()
	g.stats.Rotations++
	return viewOfEpoch(record), nil
}

// EpochManifest reports the retained epochs in ascending order.
func (g *SessionEpochGate) EpochManifest() []EpochRecordView {
	g.mu.Lock()
	defer g.mu.Unlock()

	manifest := make([]EpochRecordView, 0, len(g.epochs))
	for _, record := range g.epochs {
		manifest = append(manifest, viewOfEpoch(record))
	}
	sort.Slice(manifest, func(i, j int) bool {
		return manifest[i].Number < manifest[j].Number
	})
	return manifest
}

// Lookup returns the issued session with the given identifier.
func (g *SessionEpochGate) Lookup(id string) (EpochToken, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	session, ok := g.sessions[id]
	if !ok {
		return EpochToken{}, false
	}
	return EpochToken{
		ID:       id,
		Identity: session.identity,
		Epoch:    session.epoch,
		Proof:    cloneBytes(session.proof),
	}, true
}

// Generation reports the current epoch number.
func (g *SessionEpochGate) Generation() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.generation
}

// Stats reports the counters of the gate.
func (g *SessionEpochGate) Stats() EpochGateStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := g.stats
	stats.RetainedEpochs = len(g.epochs)
	if active := g.epochs[g.generation]; active != nil {
		stats.ActiveSessions = active.live
	}
	return stats
}

// Snapshot serializes the retained epochs, sessions and counters.
func (g *SessionEpochGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	state := snapshotState{
		Generation: g.generation,
		Base:       cloneBytes(g.base[:]),
		Epochs:     make([]snapshotEpoch, 0, len(g.epochs)),
		Sessions:   make([]snapshotSession, 0, len(g.sessions)),
		Counters: snapshotCounters{
			Issued:        g.stats.Issued,
			Validated:     g.stats.Validated,
			Rotations:     g.stats.Rotations,
			Rejected:      g.stats.Rejected,
			EpochCompares: g.stats.EpochCompares,
		},
	}
	for _, record := range g.epochs {
		state.Epochs = append(state.Epochs, snapshotEpoch{
			Number: record.number,
			Key:    cloneBytes(record.key[:]),
			State:  record.state,
			Issued: record.issued,
		})
	}
	for id, session := range g.sessions {
		state.Sessions = append(state.Sessions, snapshotSession{
			ID:       id,
			Identity: session.identity,
			Epoch:    session.epoch,
			Proof:    cloneBytes(session.proof),
		})
	}
	sort.Slice(state.Epochs, func(i, j int) bool {
		return state.Epochs[i].Number < state.Epochs[j].Number
	})
	sort.Slice(state.Sessions, func(i, j int) bool {
		return state.Sessions[i].ID < state.Sessions[j].ID
	})

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(payload)
	data := make([]byte, 0, len(snapshotMagic)+len(payload)+snapshotDigestSize)
	data = append(data, []byte(snapshotMagic)...)
	data = append(data, payload...)
	data = append(data, digest[:]...)
	return data, nil
}

// Restore replaces the whole gate state with one snapshot atomically.
func (g *SessionEpochGate) Restore(data []byte) error {
	payload, digest, ok := splitSnapshot(data)
	if !ok {
		return ErrBadEpochSnapshot
	}
	expected := sha256.Sum256(payload)
	if !hmac.Equal(digest, expected[:]) {
		return ErrBadEpochSnapshot
	}

	var state snapshotState
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		return ErrBadEpochSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadEpochSnapshot
	}

	generation, base, epochs, sessions, stats, err := rebuildState(state)
	if err != nil {
		return ErrBadEpochSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.generation = generation
	g.base = base
	g.epochs = epochs
	g.sessions = sessions
	g.stats = stats
	return nil
}

func (g *SessionEpochGate) trimEpochsLocked() {
	limit := g.cfg.MaxEpochs
	if limit < 1 {
		limit = 1
	}
	for len(g.epochs) > limit {
		var oldest uint64
		first := true
		for number := range g.epochs {
			if first || number < oldest {
				oldest = number
				first = false
			}
		}
		delete(g.epochs, oldest)
		for id, session := range g.sessions {
			if session.epoch == oldest {
				delete(g.sessions, id)
			}
		}
	}
}

func viewOfEpoch(record *epochRecord) EpochRecordView {
	return EpochRecordView{
		Number: record.number,
		State:  record.state,
		Issued: record.issued,
	}
}

func randomBase() [32]byte {
	var base [32]byte
	if _, err := rand.Read(base[:]); err == nil {
		return base
	}
	fallback := sha256.Sum256([]byte("session-epoch-gate-fallback"))
	copy(base[:], fallback[:])
	return base
}

func deriveEpochKey(base [32]byte, number uint64) [32]byte {
	mac := hmac.New(sha256.New, base[:])
	fmt.Fprintf(mac, "epoch-key:%d", number)
	var key [32]byte
	copy(key[:], mac.Sum(nil))
	return key
}

func proofFor(key [32]byte, id, identity string, epoch uint64) []byte {
	mac := hmac.New(sha256.New, key[:])
	mac.Write([]byte("session-proof"))
	mac.Write([]byte{0})
	mac.Write([]byte(id))
	mac.Write([]byte{0})
	mac.Write([]byte(identity))
	mac.Write([]byte{0})
	fmt.Fprintf(mac, "%d", epoch)
	return mac.Sum(nil)
}

func cloneBytes(data []byte) []byte {
	if data == nil {
		return nil
	}
	cloned := make([]byte, len(data))
	copy(cloned, data)
	return cloned
}

func splitSnapshot(data []byte) ([]byte, []byte, bool) {
	if len(data) <= len(snapshotMagic)+snapshotDigestSize {
		return nil, nil, false
	}
	if string(data[:len(snapshotMagic)]) != snapshotMagic {
		return nil, nil, false
	}
	payload := data[len(snapshotMagic) : len(data)-snapshotDigestSize]
	digest := data[len(data)-snapshotDigestSize:]
	return payload, digest, true
}

func rebuildState(state snapshotState) (uint64, [32]byte, map[uint64]*epochRecord, map[string]sessionRecord, EpochGateStats, error) {
	var base [32]byte
	var stats EpochGateStats
	if len(state.Base) != len(base) || state.Generation == 0 || len(state.Epochs) == 0 {
		return 0, base, nil, nil, stats, errors.New("invalid snapshot header")
	}
	copy(base[:], state.Base)

	epochs := make(map[uint64]*epochRecord, len(state.Epochs))
	active := 0
	for _, epoch := range state.Epochs {
		if epoch.Number == 0 || epoch.Issued < 0 || len(epoch.Key) != len(base) {
			return 0, base, nil, nil, stats, errors.New("invalid snapshot epoch")
		}
		if epoch.State != EpochStateActive && epoch.State != EpochStateRetired {
			return 0, base, nil, nil, stats, errors.New("invalid snapshot epoch state")
		}
		if _, exists := epochs[epoch.Number]; exists {
			return 0, base, nil, nil, stats, errors.New("duplicate snapshot epoch")
		}
		var key [32]byte
		copy(key[:], epoch.Key)
		epochs[epoch.Number] = &epochRecord{
			number: epoch.Number,
			key:    key,
			state:  epoch.State,
			issued: epoch.Issued,
		}
		if epoch.State == EpochStateActive {
			active++
			if epoch.Number != state.Generation {
				return 0, base, nil, nil, stats, errors.New("snapshot generation is not active")
			}
		}
	}
	if active != 1 {
		return 0, base, nil, nil, stats, errors.New("snapshot must have one active epoch")
	}
	if current := epochs[state.Generation]; current == nil || current.state != EpochStateActive {
		return 0, base, nil, nil, stats, errors.New("snapshot current epoch is missing")
	}

	sessions := make(map[string]sessionRecord, len(state.Sessions))
	for _, session := range state.Sessions {
		if session.ID == "" || strings.TrimSpace(session.Identity) == "" || len(session.Proof) != sha256.Size {
			return 0, base, nil, nil, stats, errors.New("invalid snapshot session")
		}
		if _, exists := sessions[session.ID]; exists {
			return 0, base, nil, nil, stats, errors.New("duplicate snapshot session")
		}
		if epochs[session.Epoch] == nil {
			return 0, base, nil, nil, stats, errors.New("snapshot session references unknown epoch")
		}
		sessions[session.ID] = sessionRecord{
			identity: session.Identity,
			epoch:    session.Epoch,
			proof:    cloneBytes(session.Proof),
		}
	}
	for _, record := range epochs {
		record.live = 0
	}
	for _, session := range sessions {
		epochs[session.epoch].live++
	}
	for _, record := range epochs {
		if record.live > record.issued {
			return 0, base, nil, nil, stats, errors.New("snapshot live session count exceeds issued count")
		}
	}

	counters := state.Counters
	if counters.Issued < 0 || counters.Validated < 0 || counters.Rotations < 0 || counters.Rejected < 0 || counters.EpochCompares < 0 {
		return 0, base, nil, nil, stats, errors.New("invalid snapshot counters")
	}
	if counters.Issued < int64(len(sessions)) {
		return 0, base, nil, nil, stats, errors.New("snapshot issued count is too small")
	}
	stats = EpochGateStats{
		Issued:        counters.Issued,
		Validated:     counters.Validated,
		Rotations:     counters.Rotations,
		Rejected:      counters.Rejected,
		EpochCompares: counters.EpochCompares,
	}
	return state.Generation, base, epochs, sessions, stats, nil
}
