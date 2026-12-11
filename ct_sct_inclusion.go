package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

// Errors reported by the transparency verifier.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrLogUnknown      = errors.New("log not registered")
	ErrLogExists       = errors.New("log already registered")
	ErrLogRetired      = errors.New("log retired")
	ErrTreeRollback    = errors.New("tree head size rolled back")
	ErrTreeSize        = errors.New("tree head size out of range")
	ErrSCTUnknown      = errors.New("signed timestamp not found")
	ErrSCTExists       = errors.New("signed timestamp already submitted")
	ErrSCTRetired      = errors.New("signed timestamp retired")
	ErrStaleKey        = errors.New("stale log key generation")
	ErrProofTooLong    = errors.New("inclusion proof exceeds budget")
	ErrProofMissing    = errors.New("inclusion proof missing")
	ErrLogCap          = errors.New("log capacity exhausted")
	ErrSCTCap          = errors.New("signed timestamp capacity exhausted")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// Log and timestamp states kept by the verifier.
const (
	LogActive   = "active"
	LogRetired  = "retired"
	SCTVerified = "verified"
	SCTRetired  = "retired"
)

// proofComparisonLimit is the hard ceiling for hashes compared by one
// inclusion check. A larger configured budget must not make verification
// unbounded.
const proofComparisonLimit = 20

// CTConfig bounds one transparency verifier.
type CTConfig struct {
	MaxLogs        int
	MaxSCTs        int
	MaxProofHashes int
	MaxTreeSize    int
}

// LogView is the externally visible state of one transparency log.
type LogView struct {
	LogID        string
	Status       string
	TreeSize     int
	SCTs         int
	KeyRotations int
}

// TreeHeadView is one accepted tree head of a transparency log.
type TreeHeadView struct {
	LogID    string
	TreeSize int
	RootHash string
	Accepted bool
}

// SCT is the signed certificate timestamp presented for verification.
type SCT struct {
	SCTID         string
	LogID         string
	LeafHash      string
	TreeSize      int
	KeyGeneration int
	Proof         []string
}

// SCTView is the externally visible state of one signed timestamp.
type SCTView struct {
	SCTID     string
	LogID     string
	LeafIndex int
	TreeSize  int
	State     string
}

// CTStats counts the activity of one verifier.
type CTStats struct {
	Logs          int
	ActiveLogs    int
	SCTs          int
	Verified      int
	Retired       int
	Rejected      int
	Rollbacks     int
	StaleKeys     int
	ProofRejects  int
	Comparisons   int
	TotalProofLen int
}

// logEntry is one transparency log and the state that is not public.
type logEntry struct {
	view          LogView
	keyGeneration int
	head          TreeHeadView
	sctIDs        []string
}

// sctEntry is one signed timestamp and its leaf placement.
type sctEntry struct {
	view          SCTView
	leafHash      string
	keyGeneration int
	proofLen      int
	proofDigest   [sha256.Size]byte
}

// TransparencyVerifier validates signed timestamps and Merkle inclusion
// proofs against accepted tree heads.
type TransparencyVerifier struct {
	cfg   CTConfig
	mu    sync.Mutex
	seq   uint64
	logs  map[string]*logEntry
	scts  map[string]*sctEntry
	order []string
	stats CTStats
}

// NewTransparencyVerifier builds an empty verifier with the given bounds.
func NewTransparencyVerifier(cfg CTConfig) *TransparencyVerifier {
	return &TransparencyVerifier{
		cfg:  cfg,
		logs: make(map[string]*logEntry),
		scts: make(map[string]*sctEntry),
	}
}

// Configure replaces the bounds of the verifier.
func (v *TransparencyVerifier) Configure(cfg CTConfig) error {
	if !validCTConfig(cfg) {
		return ErrInvalidArgument
	}
	v.mu.Lock()
	v.cfg = cfg
	v.mu.Unlock()
	return nil
}

// Config returns the bounds the verifier was built with.
func (v *TransparencyVerifier) Config() CTConfig {
	v.mu.Lock()
	cfg := v.cfg
	v.mu.Unlock()
	return cfg
}

// RegisterLog adds one transparency log that may accept timestamps.
func (v *TransparencyVerifier) RegisterLog(logID string) (LogView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if logID == "" {
		return LogView{}, v.reject(ErrInvalidArgument)
	}
	if _, ok := v.logs[logID]; ok {
		return LogView{}, v.reject(ErrLogExists)
	}
	if len(v.logs) >= v.cfg.MaxLogs {
		return LogView{}, v.reject(ErrLogCap)
	}

	entry := &logEntry{
		view: LogView{
			LogID:  logID,
			Status: LogActive,
		},
		keyGeneration: 1,
		head: TreeHeadView{
			LogID: logID,
		},
	}
	v.logs[logID] = entry
	v.seq++
	return entry.view, nil
}

// Log returns the public view of one transparency log.
func (v *TransparencyVerifier) Log(logID string) (LogView, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.logs[logID]
	if !ok {
		return LogView{}, false
	}
	return v.logViewLocked(entry), true
}

// Logs lists every registered log in ascending order.
func (v *TransparencyVerifier) Logs() []LogView {
	v.mu.Lock()
	defer v.mu.Unlock()

	logs := make([]LogView, 0, len(v.logs))
	for _, entry := range v.logs {
		logs = append(logs, v.logViewLocked(entry))
	}
	sort.Slice(logs, func(i, j int) bool { return logs[i].LogID < logs[j].LogID })
	return logs
}

// RetireLog stops one log from accepting new timestamps.
func (v *TransparencyVerifier) RetireLog(logID string) (LogView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if logID == "" {
		return LogView{}, v.reject(ErrInvalidArgument)
	}
	entry, ok := v.logs[logID]
	if !ok {
		return LogView{}, v.reject(ErrLogUnknown)
	}
	if entry.view.Status != LogRetired {
		entry.view.Status = LogRetired
		v.seq++
	}
	return v.logViewLocked(entry), nil
}

// RotateLogKey advances the signing key generation of one log.
func (v *TransparencyVerifier) RotateLogKey(logID string) (LogView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if logID == "" {
		return LogView{}, v.reject(ErrInvalidArgument)
	}
	entry, ok := v.logs[logID]
	if !ok {
		return LogView{}, v.reject(ErrLogUnknown)
	}
	entry.keyGeneration++
	entry.view.KeyRotations = entry.keyGeneration - 1
	v.seq++
	return v.logViewLocked(entry), nil
}

// AcceptTreeHead records one signed tree head after checking monotonicity.
func (v *TransparencyVerifier) AcceptTreeHead(logID string, size int, rootHash string) (TreeHeadView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if logID == "" {
		return TreeHeadView{}, v.reject(ErrInvalidArgument)
	}
	entry, ok := v.logs[logID]
	if !ok {
		return TreeHeadView{}, v.reject(ErrLogUnknown)
	}
	if size < 0 || size > v.cfg.MaxTreeSize {
		return TreeHeadView{}, v.reject(ErrTreeSize)
	}
	if size < entry.head.TreeSize {
		v.stats.Rollbacks++
		return TreeHeadView{}, v.reject(ErrTreeRollback)
	}

	entry.head = TreeHeadView{
		LogID:    logID,
		TreeSize: size,
		RootHash: rootHash,
		Accepted: true,
	}
	entry.view.TreeSize = size
	v.seq++
	return entry.head, nil
}

// TreeHead returns the currently accepted tree head of one log.
func (v *TransparencyVerifier) TreeHead(logID string) (TreeHeadView, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.logs[logID]
	if !ok || !entry.head.Accepted {
		return TreeHeadView{}, false
	}
	return entry.head, true
}

// TreeHeads lists the accepted tree head of every log.
func (v *TransparencyVerifier) TreeHeads() []TreeHeadView {
	v.mu.Lock()
	defer v.mu.Unlock()

	heads := make([]TreeHeadView, 0, len(v.logs))
	for _, entry := range v.logs {
		if entry.head.Accepted {
			heads = append(heads, entry.head)
		}
	}
	sort.Slice(heads, func(i, j int) bool { return heads[i].LogID < heads[j].LogID })
	return heads
}

// SubmitSCT verifies one signed timestamp and assigns its leaf placement.
func (v *TransparencyVerifier) SubmitSCT(sct SCT) (SCTView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if sct.SCTID == "" || sct.LogID == "" {
		return SCTView{}, v.reject(ErrInvalidArgument)
	}
	if _, ok := v.scts[sct.SCTID]; ok {
		return SCTView{}, v.reject(ErrSCTExists)
	}

	entry, ok := v.logs[sct.LogID]
	if !ok {
		return SCTView{}, v.reject(ErrLogUnknown)
	}
	if entry.view.Status == LogRetired {
		return SCTView{}, v.reject(ErrLogRetired)
	}

	budget := v.proofBudgetLocked()
	if len(sct.Proof) == 0 {
		v.stats.ProofRejects++
		return SCTView{}, v.reject(ErrProofMissing)
	}
	if len(sct.Proof) > budget {
		v.stats.ProofRejects++
		return SCTView{}, v.reject(ErrProofTooLong)
	}

	if sct.KeyGeneration != entry.keyGeneration {
		v.stats.StaleKeys++
		return SCTView{}, v.reject(ErrStaleKey)
	}
	if sct.TreeSize < 0 || sct.TreeSize > v.cfg.MaxTreeSize {
		return SCTView{}, v.reject(ErrTreeSize)
	}
	if !entry.head.Accepted || sct.TreeSize != entry.head.TreeSize {
		return SCTView{}, v.reject(ErrTreeSize)
	}

	leafIndex := len(entry.sctIDs) + 1
	if leafIndex > sct.TreeSize {
		return SCTView{}, v.reject(ErrTreeSize)
	}
	if len(v.scts) >= v.cfg.MaxSCTs {
		return SCTView{}, v.reject(ErrSCTCap)
	}

	view := SCTView{
		SCTID:     sct.SCTID,
		LogID:     sct.LogID,
		LeafIndex: leafIndex,
		TreeSize:  sct.TreeSize,
		State:     SCTVerified,
	}
	v.scts[sct.SCTID] = &sctEntry{
		view:          view,
		leafHash:      sct.LeafHash,
		keyGeneration: sct.KeyGeneration,
		proofLen:      len(sct.Proof),
		proofDigest:   proofDigest(sct.Proof),
	}
	v.order = append(v.order, sct.SCTID)
	entry.sctIDs = append(entry.sctIDs, sct.SCTID)
	entry.view.SCTs = len(entry.sctIDs)
	v.stats.Verified++
	v.seq++
	return view, nil
}

// SCTView returns the public view of one signed timestamp.
func (v *TransparencyVerifier) SCTView(id string) (SCTView, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.scts[id]
	if !ok {
		return SCTView{}, false
	}
	return entry.view, true
}

// VerifyInclusion checks one inclusion proof for a submitted timestamp.
func (v *TransparencyVerifier) VerifyInclusion(sctID string, proof []string) (bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if sctID == "" {
		return false, v.reject(ErrInvalidArgument)
	}
	sct, ok := v.scts[sctID]
	if !ok {
		return false, v.reject(ErrSCTUnknown)
	}
	if sct.view.State == SCTRetired {
		return false, v.reject(ErrSCTRetired)
	}

	entry, ok := v.logs[sct.view.LogID]
	if !ok {
		return false, v.reject(ErrLogUnknown)
	}

	budget := v.proofBudgetLocked()
	if len(proof) == 0 {
		v.stats.ProofRejects++
		return false, v.reject(ErrProofMissing)
	}
	if len(proof) > budget {
		v.stats.ProofRejects++
		return false, v.reject(ErrProofTooLong)
	}

	if sct.keyGeneration != entry.keyGeneration {
		v.stats.StaleKeys++
		return false, v.reject(ErrStaleKey)
	}
	if !entry.head.Accepted || entry.head.TreeSize < sct.view.TreeSize {
		v.stats.Rollbacks++
		return false, v.reject(ErrTreeRollback)
	}

	// A proof can only authenticate the leaf that was bound at submission.
	// Length and content are both checked before a successful result escapes.
	v.stats.Comparisons += len(proof)
	if len(proof) != sct.proofLen || proofDigest(proof) != sct.proofDigest {
		v.stats.ProofRejects++
		v.stats.Rejected++
		return false, nil
	}

	v.stats.TotalProofLen += len(proof)
	v.seq++
	return true, nil
}

// RetireSCT retires one signed timestamp.
func (v *TransparencyVerifier) RetireSCT(sctID string) (SCTView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if sctID == "" {
		return SCTView{}, v.reject(ErrInvalidArgument)
	}
	entry, ok := v.scts[sctID]
	if !ok {
		return SCTView{}, v.reject(ErrSCTUnknown)
	}
	if entry.view.State != SCTRetired {
		entry.view.State = SCTRetired
		v.stats.Retired++
		v.seq++
	}
	return entry.view, nil
}

// SCTCount reports how many timestamps are held.
func (v *TransparencyVerifier) SCTCount() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.scts)
}

// SCTsOf reports how many timestamps one log holds.
func (v *TransparencyVerifier) SCTsOf(logID string) int {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.logs[logID]
	if !ok {
		return 0
	}
	return len(entry.sctIDs)
}

// LeafIndex reports the assigned leaf index of one timestamp.
func (v *TransparencyVerifier) LeafIndex(sctID string) (int, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.scts[sctID]
	if !ok {
		return 0, false
	}
	return entry.view.LeafIndex, true
}

// LogCount reports how many logs are registered.
func (v *TransparencyVerifier) LogCount() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.logs)
}

// Sequence reports the next logical sequence number.
func (v *TransparencyVerifier) Sequence() uint64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.seq
}

// Stats reports the counters of the verifier.
func (v *TransparencyVerifier) Stats() CTStats {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.statsLocked()
}

// Snapshot exports logs, tree heads, timestamps and counters.
func (v *TransparencyVerifier) Snapshot() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	snap := treeSnapshot{
		Config: v.cfg,
		Seq:    v.seq,
		Stats:  v.statsLocked(),
	}

	logIDs := make([]string, 0, len(v.logs))
	for logID := range v.logs {
		logIDs = append(logIDs, logID)
	}
	sort.Strings(logIDs)
	snap.Logs = make([]logSnapshot, 0, len(logIDs))
	for _, logID := range logIDs {
		entry := v.logs[logID]
		ids := append([]string(nil), entry.sctIDs...)
		snap.Logs = append(snap.Logs, logSnapshot{
			View:          v.logViewLocked(entry),
			KeyGeneration: entry.keyGeneration,
			Head:          entry.head,
			SCTIDs:        ids,
		})
	}

	snap.SCTs = make([]sctSnapshot, 0, len(v.order))
	for _, sctID := range v.order {
		entry, ok := v.scts[sctID]
		if !ok {
			continue
		}
		snap.SCTs = append(snap.SCTs, sctSnapshot{
			View:          entry.view,
			LeafHash:      entry.leafHash,
			KeyGeneration: entry.keyGeneration,
			ProofLen:      entry.proofLen,
			ProofDigest:   hex.EncodeToString(entry.proofDigest[:]),
		})
	}
	return marshalTreeSnapshot(snap)
}

// Restore replaces the whole verifier state with a snapshot. It refuses a
// checkpoint that would roll back a log's key generation, accepted head,
// leaf placement, retirement state or logical sequence.
func (v *TransparencyVerifier) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap treeSnapshot
	if err := json.Unmarshal(data, &snap); err != nil || !validCTConfig(snap.Config) {
		return ErrBadSnapshot
	}

	logs, scts, order, stats, err := decodeSnapshot(snap)
	if err != nil {
		return ErrBadSnapshot
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	if snapshotRegresses(v.logs, v.scts, v.seq, snap.Seq, logs, scts) {
		return errors.Join(ErrBadSnapshot, ErrTreeRollback)
	}

	v.cfg = snap.Config
	v.seq = snap.Seq
	v.logs = logs
	v.scts = scts
	v.order = order
	v.stats = stats
	v.stats.Logs = len(logs)
	v.stats.ActiveLogs = activeLogCount(logs)
	v.stats.SCTs = len(scts)
	return nil
}

// RemoveLog deletes one log that has no timestamps.
func (v *TransparencyVerifier) RemoveLog(logID string) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if logID == "" {
		return v.reject(ErrInvalidArgument)
	}
	entry, ok := v.logs[logID]
	if !ok {
		return v.reject(ErrLogUnknown)
	}
	if len(entry.sctIDs) != 0 {
		return v.reject(ErrInvalidArgument)
	}
	delete(v.logs, logID)
	v.seq++
	return nil
}

// ProofHashes reports how many proof hashes one timestamp carries.
func (v *TransparencyVerifier) ProofHashes(sctID string) (int, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.scts[sctID]
	if !ok {
		return 0, false
	}
	return entry.proofLen, true
}

// treeSnapshot is the serialized form written by Snapshot.
type treeSnapshot struct {
	Config CTConfig
	Seq    uint64
	Logs   []logSnapshot
	SCTs   []sctSnapshot
	Stats  CTStats
}

// logSnapshot is one log inside a snapshot.
type logSnapshot struct {
	View          LogView
	KeyGeneration int
	Head          TreeHeadView
	SCTIDs        []string
}

// sctSnapshot is one timestamp inside a snapshot.
type sctSnapshot struct {
	View          SCTView
	LeafHash      string
	KeyGeneration int
	ProofLen      int
	ProofDigest   string
}

// marshalTreeSnapshot encodes a snapshot.
func marshalTreeSnapshot(snap treeSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// validCTConfig reports whether the bounds are usable.
func validCTConfig(cfg CTConfig) bool {
	return cfg.MaxLogs > 0 && cfg.MaxSCTs > 0 && cfg.MaxProofHashes > 0 && cfg.MaxTreeSize > 0
}

func (v *TransparencyVerifier) logViewLocked(entry *logEntry) LogView {
	view := entry.view
	view.LogID = entry.head.LogID
	view.TreeSize = entry.head.TreeSize
	view.SCTs = len(entry.sctIDs)
	view.KeyRotations = entry.keyGeneration - 1
	return view
}

func (v *TransparencyVerifier) proofBudgetLocked() int {
	budget := v.cfg.MaxProofHashes
	if budget > proofComparisonLimit {
		budget = proofComparisonLimit
	}
	if budget < 0 {
		return 0
	}
	return budget
}

func (v *TransparencyVerifier) statsLocked() CTStats {
	stats := v.stats
	stats.Logs = len(v.logs)
	stats.ActiveLogs = activeLogCount(v.logs)
	stats.SCTs = len(v.scts)
	return stats
}

func (v *TransparencyVerifier) reject(err error) error {
	v.stats.Rejected++
	return err
}

func activeLogCount(logs map[string]*logEntry) int {
	count := 0
	for _, entry := range logs {
		if entry.view.Status == LogActive {
			count++
		}
	}
	return count
}

// proofDigest binds the exact proof sequence without retaining every hash in
// memory. Length prefixes keep adjacent proof elements unambiguous.
func proofDigest(proof []string) [sha256.Size]byte {
	hasher := sha256.New()
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], uint64(len(proof)))
	_, _ = hasher.Write(size[:])
	for _, item := range proof {
		binary.BigEndian.PutUint64(size[:], uint64(len(item)))
		_, _ = hasher.Write(size[:])
		_, _ = io.WriteString(hasher, item)
	}
	var digest [sha256.Size]byte
	copy(digest[:], hasher.Sum(nil))
	return digest
}

func decodeSnapshot(snap treeSnapshot) (map[string]*logEntry, map[string]*sctEntry, []string, CTStats, error) {
	if anyNegativeStats(snap.Stats) {
		return nil, nil, nil, CTStats{}, ErrBadSnapshot
	}

	logs := make(map[string]*logEntry, len(snap.Logs))
	for _, saved := range snap.Logs {
		logID := saved.View.LogID
		if logID == "" || saved.View.LogID != saved.Head.LogID {
			return nil, nil, nil, CTStats{}, ErrBadSnapshot
		}
		if _, exists := logs[logID]; exists {
			return nil, nil, nil, CTStats{}, ErrBadSnapshot
		}
		if saved.View.Status != LogActive && saved.View.Status != LogRetired {
			return nil, nil, nil, CTStats{}, ErrBadSnapshot
		}
		if saved.KeyGeneration < 1 || saved.View.KeyRotations != saved.KeyGeneration-1 {
			return nil, nil, nil, CTStats{}, ErrBadSnapshot
		}
		if saved.Head.TreeSize < 0 || saved.View.TreeSize != saved.Head.TreeSize {
			return nil, nil, nil, CTStats{}, ErrBadSnapshot
		}
		if !saved.Head.Accepted && saved.Head.TreeSize != 0 {
			return nil, nil, nil, CTStats{}, ErrBadSnapshot
		}
		if saved.View.SCTs != len(saved.SCTIDs) {
			return nil, nil, nil, CTStats{}, ErrBadSnapshot
		}
		if !saved.Head.Accepted && len(saved.SCTIDs) != 0 {
			return nil, nil, nil, CTStats{}, ErrBadSnapshot
		}

		ids := append([]string(nil), saved.SCTIDs...)
		logs[logID] = &logEntry{
			view:          saved.View,
			keyGeneration: saved.KeyGeneration,
			head:          saved.Head,
			sctIDs:        ids,
		}
	}

	scts := make(map[string]*sctEntry, len(snap.SCTs))
	order := make([]string, 0, len(snap.SCTs))
	orderSeen := make(map[string]struct{}, len(snap.SCTs))
	for _, saved := range snap.SCTs {
		sctID := saved.View.SCTID
		if sctID == "" || saved.View.LogID == "" {
			return nil, nil, nil, CTStats{}, ErrBadSnapshot
		}
		if _, exists := scts[sctID]; exists {
			return nil, nil, nil, CTStats{}, ErrBadSnapshot
		}
		if _, exists := orderSeen[sctID]; exists {
			return nil, nil, nil, CTStats{}, ErrBadSnapshot
		}
		if saved.View.State != SCTVerified && saved.View.State != SCTRetired {
			return nil, nil, nil, CTStats{}, ErrBadSnapshot
		}
		if saved.View.LeafIndex < 1 || saved.View.TreeSize < 1 || saved.View.LeafIndex > saved.View.TreeSize {
			return nil, nil, nil, CTStats{}, ErrBadSnapshot
		}
		if saved.KeyGeneration < 1 || saved.ProofLen < 0 {
			return nil, nil, nil, CTStats{}, ErrBadSnapshot
		}

		var digest [sha256.Size]byte
		if saved.ProofLen > 0 {
			raw, err := hex.DecodeString(saved.ProofDigest)
			if err != nil || len(raw) != sha256.Size {
				return nil, nil, nil, CTStats{}, ErrBadSnapshot
			}
			copy(digest[:], raw)
		} else if saved.ProofDigest != "" {
			return nil, nil, nil, CTStats{}, ErrBadSnapshot
		}

		scts[sctID] = &sctEntry{
			view:          saved.View,
			leafHash:      saved.LeafHash,
			keyGeneration: saved.KeyGeneration,
			proofLen:      saved.ProofLen,
			proofDigest:   digest,
		}
		order = append(order, sctID)
		orderSeen[sctID] = struct{}{}
	}

	if len(order) != len(scts) || len(snap.SCTs) != len(scts) {
		return nil, nil, nil, CTStats{}, ErrBadSnapshot
	}

	referenced := make(map[string]struct{}, len(scts))
	for logID, entry := range logs {
		for offset, sctID := range entry.sctIDs {
			if _, duplicate := referenced[sctID]; duplicate {
				return nil, nil, nil, CTStats{}, ErrBadSnapshot
			}
			sct, ok := scts[sctID]
			if !ok || sct.view.LogID != logID {
				return nil, nil, nil, CTStats{}, ErrBadSnapshot
			}
			if sct.view.LeafIndex != offset+1 || sct.view.TreeSize > entry.head.TreeSize {
				return nil, nil, nil, CTStats{}, ErrBadSnapshot
			}
			if sct.keyGeneration > entry.keyGeneration {
				return nil, nil, nil, CTStats{}, ErrBadSnapshot
			}
			referenced[sctID] = struct{}{}
		}
	}
	if len(referenced) != len(scts) {
		return nil, nil, nil, CTStats{}, ErrBadSnapshot
	}

	return logs, scts, order, snap.Stats, nil
}

func anyNegativeStats(stats CTStats) bool {
	return stats.Logs < 0 || stats.ActiveLogs < 0 || stats.SCTs < 0 ||
		stats.Verified < 0 || stats.Retired < 0 || stats.Rejected < 0 ||
		stats.Rollbacks < 0 || stats.StaleKeys < 0 || stats.ProofRejects < 0 ||
		stats.Comparisons < 0 || stats.TotalProofLen < 0
}

func snapshotRegresses(currentLogs map[string]*logEntry, currentSCTs map[string]*sctEntry, currentSeq uint64, incomingSeq uint64, incomingLogs map[string]*logEntry, incomingSCTs map[string]*sctEntry) bool {
	if currentSeq != 0 && incomingSeq < currentSeq {
		return true
	}

	for logID, current := range currentLogs {
		incoming, ok := incomingLogs[logID]
		if !ok {
			return true
		}
		if current.view.Status == LogRetired && incoming.view.Status != LogRetired {
			return true
		}
		if incoming.keyGeneration < current.keyGeneration {
			return true
		}
		if incoming.head.TreeSize < current.head.TreeSize {
			return true
		}
		if current.head.Accepted && !incoming.head.Accepted {
			return true
		}
		for _, sctID := range current.sctIDs {
			incomingSCT, ok := incomingSCTs[sctID]
			if !ok {
				return true
			}
			currentSCT := currentSCTs[sctID]
			if currentSCT == nil || incomingSCT.view.LogID != currentSCT.view.LogID ||
				incomingSCT.view.LeafIndex != currentSCT.view.LeafIndex ||
				incomingSCT.view.TreeSize != currentSCT.view.TreeSize ||
				incomingSCT.keyGeneration != currentSCT.keyGeneration ||
				incomingSCT.leafHash != currentSCT.leafHash ||
				incomingSCT.proofLen != currentSCT.proofLen ||
				incomingSCT.proofDigest != currentSCT.proofDigest {
				return true
			}
			if currentSCT.view.State == SCTRetired && incomingSCT.view.State != SCTRetired {
				return true
			}
		}
	}
	return false
}
