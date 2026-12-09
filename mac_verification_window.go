package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Errors reported by the verification window.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrBadConfig       = errors.New("invalid configuration")
	ErrBadSnapshot     = errors.New("malformed checkpoint")
	ErrUnknownKey      = errors.New("unknown key")
	ErrKeyCapacity     = errors.New("key table full")
	ErrStaleSequence   = errors.New("stale sequence")
	ErrReplay          = errors.New("replayed message")
	ErrTagMismatch     = errors.New("message authentication failed")
	ErrTrackedCapacity = errors.New("window tracking limit reached")
)

const snapshotVersion = 1

// WindowConfig bounds one verification window.
type WindowConfig struct {
	WindowSize int
	MaxKeys    int
	MaxTracked int
}

// Message is one authenticated message presented to the window.
type Message struct {
	KeyID    string
	Sequence uint64
	Payload  []byte
	Tag      []byte
}

// KeyInfo reports the visible progress of one key window.
type KeyInfo struct {
	KeyID      string
	Active     bool
	Floor      uint64
	Ceiling    uint64
	Tracked    int
	Generation uint64
}

// VerifyVerdict reports the outcome of one verification.
type VerifyVerdict struct {
	Accepted   bool
	KeyID      string
	Sequence   uint64
	Floor      uint64
	Ceiling    uint64
	Generation uint64
}

// WindowStats counts the activity of one window.
type WindowStats struct {
	Accepted   int `json:"accepted"`
	Rejected   int `json:"rejected"`
	MACCalls   int `json:"mac_calls"`
	Installed  int `json:"installed"`
	Retired    int `json:"retired"`
	Slides     int `json:"slides"`
	Restored   int `json:"restored"`
	ActiveKeys int `json:"active_keys"`
	Tracked    int `json:"tracked"`
}

type keyWindow struct {
	material []byte
	active   bool
	floor    uint64
	ceiling  uint64
	seen     map[uint64]struct{}
}

type checkpointKey struct {
	KeyID     string   `json:"key_id"`
	Material  []byte   `json:"material"`
	Floor     uint64   `json:"floor"`
	Ceiling   uint64   `json:"ceiling"`
	Sequences []uint64 `json:"sequences"`
}

type checkpointDoc struct {
	Version    int             `json:"version"`
	Generation uint64          `json:"generation"`
	Keys       []checkpointKey `json:"keys"`
	Stats      WindowStats     `json:"stats"`
}

// MACVerificationWindow arbitrates replay-protected message authentication.
type MACVerificationWindow struct {
	cfg        WindowConfig
	mu         sync.Mutex
	generation uint64
	keys       map[string]*keyWindow
	stats      WindowStats
}

// NewMACVerificationWindow builds a usable, empty window.
func NewMACVerificationWindow(cfg WindowConfig) *MACVerificationWindow {
	if cfg.WindowSize <= 0 {
		cfg.WindowSize = 64
	}
	if cfg.MaxKeys <= 0 {
		cfg.MaxKeys = 16
	}
	if cfg.MaxTracked <= 0 {
		cfg.MaxTracked = cfg.MaxKeys * cfg.WindowSize
	}
	return &MACVerificationWindow{
		cfg:        cfg,
		generation: 1,
		keys:       make(map[string]*keyWindow),
	}
}

// Config returns the bounds the window was built with.
func (w *MACVerificationWindow) Config() WindowConfig {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg
}

// Configure replaces the bounds without disturbing installed keys.
func (w *MACVerificationWindow) Configure(cfg WindowConfig) error {
	if !validConfig(cfg) {
		return ErrBadConfig
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cfg = cfg
	return nil
}

// Generation reports the current window generation.
func (w *MACVerificationWindow) Generation() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.generation
}

// InstallKey registers key material for one key identifier.
func (w *MACVerificationWindow) InstallKey(keyID string, material []byte) error {
	if keyID == "" || len(material) == 0 {
		return ErrInvalidArgument
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if existing, ok := w.keys[keyID]; ok && existing.active {
		return ErrInvalidArgument
	}
	if w.activeKeyCountLocked() >= w.cfg.MaxKeys {
		return ErrKeyCapacity
	}

	w.keys[keyID] = &keyWindow{
		material: append([]byte(nil), material...),
		active:   true,
		seen:     make(map[uint64]struct{}),
	}
	w.stats.Installed++
	return nil
}

// RetireKey removes one key and frees its window slot.
func (w *MACVerificationWindow) RetireKey(keyID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	key, ok := w.keys[keyID]
	if !ok || !key.active {
		return ErrUnknownKey
	}
	delete(w.keys, keyID)
	w.stats.Retired++
	return nil
}

// ComputeTag produces the authentication tag for one outgoing message.
func (w *MACVerificationWindow) ComputeTag(keyID string, sequence uint64, payload []byte) ([]byte, error) {
	if keyID == "" {
		return nil, ErrInvalidArgument
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	key, ok := w.keys[keyID]
	if !ok || !key.active {
		return nil, ErrUnknownKey
	}
	return computeTag(key.material, keyID, sequence, payload), nil
}

// VerifyMAC authenticates one message and advances the acceptance window.
func (w *MACVerificationWindow) VerifyMAC(msg Message) (VerifyVerdict, error) {
	if msg.KeyID == "" {
		w.mu.Lock()
		w.stats.Rejected++
		w.mu.Unlock()
		return VerifyVerdict{}, ErrInvalidArgument
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	key, ok := w.keys[msg.KeyID]
	if !ok || !key.active {
		w.stats.Rejected++
		return VerifyVerdict{}, ErrUnknownKey
	}

	expected := computeTag(key.material, msg.KeyID, msg.Sequence, msg.Payload)
	w.stats.MACCalls++
	if !hmac.Equal(expected, msg.Tag) {
		w.stats.Rejected++
		return VerifyVerdict{}, ErrTagMismatch
	}

	if msg.Sequence < key.floor {
		w.stats.Rejected++
		return VerifyVerdict{}, ErrStaleSequence
	}
	if _, seen := key.seen[msg.Sequence]; seen {
		w.stats.Rejected++
		return VerifyVerdict{}, ErrReplay
	}

	newFloor, removed := key.planAdvanceLocked(msg.Sequence, w.cfg.WindowSize)
	projectedTracked := w.trackedCountLocked() - removed + 1
	if projectedTracked > w.cfg.MaxTracked {
		w.stats.Rejected++
		return VerifyVerdict{}, ErrTrackedCapacity
	}

	advanced := msg.Sequence > key.ceiling
	if advanced {
		key.ceiling = msg.Sequence
		if newFloor > key.floor {
			key.floor = newFloor
			w.stats.Slides++
		}
	}
	for sequence := range key.seen {
		if sequence < key.floor {
			delete(key.seen, sequence)
		}
	}
	key.seen[msg.Sequence] = struct{}{}
	w.stats.Accepted++

	return VerifyVerdict{
		Accepted:   true,
		KeyID:      msg.KeyID,
		Sequence:   msg.Sequence,
		Floor:      key.floor,
		Ceiling:    key.ceiling,
		Generation: w.generation,
	}, nil
}

// Window reports the visible progress of one key window.
func (w *MACVerificationWindow) Window(keyID string) (KeyInfo, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	key, ok := w.keys[keyID]
	if !ok || !key.active {
		return KeyInfo{}, false
	}
	return KeyInfo{
		KeyID:      keyID,
		Active:     true,
		Floor:      key.floor,
		Ceiling:    key.ceiling,
		Tracked:    len(key.seen),
		Generation: w.generation,
	}, true
}

// Keys lists the installed key identifiers in lexical order.
func (w *MACVerificationWindow) Keys() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]string, 0, len(w.keys))
	for keyID, key := range w.keys {
		if key.active {
			out = append(out, keyID)
		}
	}
	sort.Strings(out)
	return out
}

// Stats reports the counters and derived occupancy of the window.
func (w *MACVerificationWindow) Stats() WindowStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.currentStatsLocked()
}

// Snapshot serializes key material, window progress and counters.
func (w *MACVerificationWindow) Snapshot() ([]byte, error) {
	w.mu.Lock()
	doc := checkpointDoc{
		Version:    snapshotVersion,
		Generation: w.generation,
		Stats:      w.currentStatsLocked(),
		Keys:       make([]checkpointKey, 0, len(w.keys)),
	}
	for keyID, key := range w.keys {
		if !key.active {
			continue
		}
		sequences := make([]uint64, 0, len(key.seen))
		for sequence := range key.seen {
			sequences = append(sequences, sequence)
		}
		sort.Slice(sequences, func(i, j int) bool { return sequences[i] < sequences[j] })
		doc.Keys = append(doc.Keys, checkpointKey{
			KeyID:     keyID,
			Material:  append([]byte(nil), key.material...),
			Floor:     key.floor,
			Ceiling:   key.ceiling,
			Sequences: sequences,
		})
	}
	sort.Slice(doc.Keys, func(i, j int) bool { return doc.Keys[i].KeyID < doc.Keys[j].KeyID })
	w.mu.Unlock()

	data, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("marshal checkpoint: %w", err)
	}
	return data, nil
}

// Restore replaces the whole window state with one checkpoint atomically.
func (w *MACVerificationWindow) Restore(data []byte) error {
	var doc checkpointDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if doc.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	if !validStats(doc.Stats) {
		return ErrBadSnapshot
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	keys, totalTracked, err := buildCheckpointKeysLocked(doc, w.cfg)
	if err != nil {
		return err
	}
	w.keys = keys
	w.stats = doc.Stats
	w.stats.ActiveKeys = len(keys)
	w.stats.Tracked = totalTracked
	w.stats.Restored++
	w.generation = nextGeneration(w.generation, doc.Generation)
	return nil
}

func buildCheckpointKeysLocked(doc checkpointDoc, cfg WindowConfig) (map[string]*keyWindow, int, error) {
	keys := make(map[string]*keyWindow, len(doc.Keys))
	totalTracked := 0
	for _, checkpoint := range doc.Keys {
		if checkpoint.KeyID == "" || len(checkpoint.Material) == 0 {
			return nil, 0, ErrBadSnapshot
		}
		if _, duplicate := keys[checkpoint.KeyID]; duplicate {
			return nil, 0, ErrBadSnapshot
		}
		if checkpoint.Floor > checkpoint.Ceiling {
			return nil, 0, ErrBadSnapshot
		}
		if len(checkpoint.Sequences) > cfg.WindowSize {
			return nil, 0, ErrBadSnapshot
		}

		seen := make(map[uint64]struct{}, len(checkpoint.Sequences))
		for _, sequence := range checkpoint.Sequences {
			if sequence < checkpoint.Floor || sequence > checkpoint.Ceiling {
				return nil, 0, ErrBadSnapshot
			}
			if _, duplicate := seen[sequence]; duplicate {
				return nil, 0, ErrBadSnapshot
			}
			seen[sequence] = struct{}{}
		}

		keys[checkpoint.KeyID] = &keyWindow{
			material: append([]byte(nil), checkpoint.Material...),
			active:   true,
			floor:    checkpoint.Floor,
			ceiling:  checkpoint.Ceiling,
			seen:     seen,
		}
		totalTracked += len(seen)
	}

	if len(doc.Keys) > cfg.MaxKeys || totalTracked > cfg.MaxTracked {
		return nil, 0, ErrBadSnapshot
	}
	return keys, totalTracked, nil
}

func validConfig(cfg WindowConfig) bool {
	return cfg.WindowSize > 0 && cfg.MaxKeys > 0 && cfg.MaxTracked >= 0
}

func validStats(stats WindowStats) bool {
	return stats.Accepted >= 0 && stats.Rejected >= 0 && stats.MACCalls >= 0 &&
		stats.Installed >= 0 && stats.Retired >= 0 && stats.Slides >= 0 &&
		stats.Restored >= 0 && stats.ActiveKeys >= 0 && stats.Tracked >= 0
}

func (w *MACVerificationWindow) activeKeyCountLocked() int {
	count := 0
	for _, key := range w.keys {
		if key.active {
			count++
		}
	}
	return count
}

func (w *MACVerificationWindow) trackedCountLocked() int {
	total := 0
	for _, key := range w.keys {
		if key.active {
			total += len(key.seen)
		}
	}
	return total
}

func (w *MACVerificationWindow) currentStatsLocked() WindowStats {
	stats := w.stats
	stats.ActiveKeys = w.activeKeyCountLocked()
	stats.Tracked = w.trackedCountLocked()
	return stats
}

// planAdvanceLocked returns the floor after admitting sequence and the number
// of currently tracked marks that would leave the window. It does not mutate
// the window so budget rejection remains atomic.
func (key *keyWindow) planAdvanceLocked(sequence uint64, windowSize int) (uint64, int) {
	newFloor := key.floor
	if sequence > key.ceiling {
		if candidate := floorForCeiling(sequence, windowSize); candidate > newFloor {
			newFloor = candidate
		}
	}

	removed := 0
	for tracked := range key.seen {
		if tracked < newFloor {
			removed++
		}
	}
	return newFloor, removed
}

func floorForCeiling(ceiling uint64, windowSize int) uint64 {
	span := uint64(windowSize - 1)
	if ceiling <= span {
		return 0
	}
	return ceiling - span
}

func nextGeneration(current, checkpoint uint64) uint64 {
	larger := current
	if checkpoint > larger {
		larger = checkpoint
	}
	if larger == ^uint64(0) {
		return larger
	}
	return larger + 1
}

func computeTag(material []byte, keyID string, sequence uint64, payload []byte) []byte {
	mac := hmac.New(sha256.New, material)
	mac.Write(authenticationInput(keyID, sequence, payload))
	return mac.Sum(nil)
}

func authenticationInput(keyID string, sequence uint64, payload []byte) []byte {
	input := make([]byte, 0, len(keyID)+len(payload)+24)
	input = append(input, "gsb.mac-verification-window.v1"...)
	input = binary.AppendUvarint(input, uint64(len(keyID)))
	input = append(input, keyID...)

	var fixed [8]byte
	binary.BigEndian.PutUint64(fixed[:], sequence)
	input = append(input, fixed[:]...)
	binary.BigEndian.PutUint64(fixed[:], uint64(len(payload)))
	input = append(input, fixed[:]...)
	input = append(input, payload...)
	return input
}
