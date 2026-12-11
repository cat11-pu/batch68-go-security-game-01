package task

import (
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Errors reported by the leak merger.
var (
	ErrInvalidArgument     = errors.New("invalid argument")
	ErrGenerationExists    = errors.New("generation already declared")
	ErrGenerationUnknown   = errors.New("generation not declared")
	ErrGenerationRegressed = errors.New("generation must advance by one")
	ErrGenerationState     = errors.New("generation state forbids the operation")
	ErrGenerationCap       = errors.New("generation capacity exhausted")
	ErrSampleExists        = errors.New("sample already submitted")
	ErrSampleUnknown       = errors.New("sample not submitted")
	ErrSampleState         = errors.New("sample state forbids the operation")
	ErrSampleCap           = errors.New("sample capacity exhausted")
	ErrStaleSignature      = errors.New("sample signature belongs to an old window epoch")
	ErrClusterUnknown      = errors.New("leak cluster not found")
	ErrClusterState        = errors.New("leak cluster state forbids the operation")
	ErrClusterCap          = errors.New("leak cluster capacity exhausted")
	ErrClusterFull         = errors.New("leak cluster member capacity exhausted")
	ErrBelowThreshold      = errors.New("sample overlap below the merge threshold")
	ErrBadLedger           = errors.New("malformed ledger")
)

// Generation and sample states kept by the merger.
const (
	GenerationDraft  = "draft"
	GenerationOpen   = "open"
	GenerationSealed = "sealed"

	SamplePending     = "pending"
	SampleMerged      = "merged"
	SampleQuarantined = "quarantined"

	ClusterOpen   = "open"
	ClusterClosed = "closed"
)

// MergerLimits bounds one leak merger. WindowSize is the text window used to
// derive the signature of a sample, MergeThreshold the minimum overlap
// percentage required to join a cluster, and MaxComparePerMerge the number of
// cluster signatures one merge may inspect.
type MergerLimits struct {
	MaxGenerations     int
	MaxSamples         int
	MaxClusters        int
	MaxClusterSize     int
	WindowSize         int
	MergeThreshold     int
	MaxComparePerMerge int
}

// GenerationView is the externally visible state of one distribution
// generation.
type GenerationView struct {
	Generation int
	Label      string
	State      string
	Samples    int
}

// SampleView is the externally visible state of one leaked text sample.
// Signature holds the fingerprints derived from the sample text and Runes the
// number of runes in that text.
type SampleView struct {
	SampleID   string
	Generation int
	Signature  []uint64
	Runes      int
	State      string
	ClusterID  string
}

// ClusterView is the externally visible state of one leak cluster.
// Fingerprints counts the distinct fingerprints held by the cluster members.
type ClusterView struct {
	ClusterID    string
	Generation   int
	Label        string
	State        string
	Samples      int
	Fingerprints int
}

// generationEntry is one distribution generation.
type generationEntry struct {
	view         GenerationView
	openClusters []string
}

// sampleEntry is one submitted sample and the raw text it was derived from.
// window records the window used for the current signature. It may differ
// from the merger's live window for samples signed in an older epoch.
type sampleEntry struct {
	view   SampleView
	text   string
	epoch  int
	window int
}

// clusterEntry is one leak cluster and the fingerprints of its members.
// epoch pins the cluster to the signature epoch in which it was created.
type clusterEntry struct {
	view         ClusterView
	generation   int
	epoch        int
	members      []string
	fingerprints map[uint64]bool
}

// LeakMerger merges leaked text samples into leak clusters by fingerprint
// overlap and keeps the clusters aligned with distribution generations.
type LeakMerger struct {
	cfg          MergerLimits
	mu           sync.Mutex
	seq          uint64
	windowEpoch  int
	generations  map[int]*generationEntry
	samples      map[string]*sampleEntry
	clusters     map[string]*clusterEntry
	clusterOrder []string
	stats        MergerStats
}

// NewLeakMerger builds an empty merger with the given bounds.
func NewLeakMerger(limits MergerLimits) *LeakMerger {
	return &LeakMerger{
		cfg:          limits,
		windowEpoch:  1,
		generations:  make(map[int]*generationEntry),
		samples:      make(map[string]*sampleEntry),
		clusters:     make(map[string]*clusterEntry),
		clusterOrder: make([]string, 0),
	}
}

func validLimits(limits MergerLimits) bool {
	return limits.MaxGenerations > 0 &&
		limits.MaxSamples > 0 &&
		limits.MaxClusters > 0 &&
		limits.MaxClusterSize > 0 &&
		limits.WindowSize > 0 &&
		limits.MergeThreshold >= 0 &&
		limits.MergeThreshold <= 100 &&
		limits.MaxComparePerMerge > 0
}

// ApplyLimits replaces the bounds of the merger. A changed window size starts a
// new signature epoch, so samples signed under the old window become stale.
func (m *LeakMerger) ApplyLimits(limits MergerLimits) error {
	if !validLimits(limits) {
		return ErrInvalidArgument
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if limits.WindowSize != m.cfg.WindowSize {
		m.windowEpoch++
	}
	m.cfg = limits
	return nil
}

// Limits returns the bounds the merger was built with.
func (m *LeakMerger) Limits() MergerLimits {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// DeclareGeneration appends the next distribution generation. Declared
// generations start at one and must advance by exactly one.
func (m *LeakMerger) DeclareGeneration(generation int, label string) (GenerationView, error) {
	if generation <= 0 {
		return GenerationView{}, ErrInvalidArgument
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.generations[generation]; ok {
		return GenerationView{}, ErrGenerationExists
	}
	if generation != m.nextGenerationLocked() {
		return GenerationView{}, ErrGenerationRegressed
	}
	if len(m.generations) >= m.cfg.MaxGenerations {
		return GenerationView{}, ErrGenerationCap
	}
	entry := &generationEntry{
		view: GenerationView{Generation: generation, Label: label, State: GenerationDraft},
	}
	m.generations[generation] = entry
	m.seq++
	return entry.view, nil
}

// ActivateGeneration moves one draft generation to open so it accepts samples.
func (m *LeakMerger) ActivateGeneration(generation int) (GenerationView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.generations[generation]
	if !ok {
		return GenerationView{}, ErrGenerationUnknown
	}
	if entry.view.State != GenerationDraft {
		return GenerationView{}, ErrGenerationState
	}
	entry.view.State = GenerationOpen
	m.seq++
	return entry.view, nil
}

// SealGeneration closes one open generation to further samples.
func (m *LeakMerger) SealGeneration(generation int) (GenerationView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.generations[generation]
	if !ok {
		return GenerationView{}, ErrGenerationUnknown
	}
	if entry.view.State != GenerationOpen {
		return GenerationView{}, ErrGenerationState
	}
	entry.view.State = GenerationSealed
	m.seq++
	return entry.view, nil
}

// Generation returns the public view of one generation.
func (m *LeakMerger) Generation(generation int) (GenerationView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.generations[generation]
	if !ok {
		return GenerationView{}, false
	}
	return entry.view, true
}

// Generations lists every declared generation in ascending order.
func (m *LeakMerger) Generations() []GenerationView {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]GenerationView, 0, len(m.generations))
	for _, entry := range m.generations {
		out = append(out, entry.view)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Generation < out[j].Generation })
	return out
}

// ActiveGeneration reports the highest open generation, or zero when none is
// open.
func (m *LeakMerger) ActiveGeneration() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	active := 0
	for generation, entry := range m.generations {
		if entry.view.State == GenerationOpen && generation > active {
			active = generation
		}
	}
	return active
}

func (m *LeakMerger) nextGenerationLocked() int {
	next := 1
	for generation := range m.generations {
		if generation >= next {
			next = generation + 1
		}
	}
	return next
}

func cloneSignature(signature []uint64) []uint64 {
	if signature == nil {
		return nil
	}
	out := make([]uint64, len(signature))
	copy(out, signature)
	return out
}

func cloneSampleView(view SampleView) SampleView {
	view.Signature = cloneSignature(view.Signature)
	return view
}

// deriveSignature computes the rolling fingerprints of every rune window in
// text. It returns both the fingerprints and the rune count so callers do not
// have to scan the text twice.
func deriveSignature(text string, window int) ([]uint64, int) {
	runes := []rune(text)
	if window <= 0 || len(runes) < window {
		return []uint64{}, len(runes)
	}
	const base uint64 = 1099511628211
	pow := uint64(1)
	for i := 1; i < window; i++ {
		pow *= base
	}
	signature := make([]uint64, len(runes)-window+1)
	var hash uint64
	for i := 0; i < window; i++ {
		hash = hash*base + uint64(runes[i]) + 1
	}
	signature[0] = hash
	for i := 0; i+window < len(runes); i++ {
		oldest := uint64(runes[i]) + 1
		next := uint64(runes[i+window]) + 1
		hash = (hash-oldest*pow)*base + next
		signature[i+1] = hash
	}
	return signature, len(runes)
}

func removeString(ids []string, target string) []string {
	for i, id := range ids {
		if id == target {
			copy(ids[i:], ids[i+1:])
			return ids[:len(ids)-1]
		}
	}
	return ids
}

func (m *LeakMerger) removeOpenClusterLocked(generation int, clusterID string) {
	entry, ok := m.generations[generation]
	if !ok {
		return
	}
	entry.openClusters = removeString(entry.openClusters, clusterID)
}

func overlapPercent(signature []uint64, fingerprints map[uint64]bool) int {
	if len(signature) == 0 {
		return 0
	}
	common := 0
	for _, fingerprint := range signature {
		if fingerprints[fingerprint] {
			common++
		}
	}
	percent := common * 100 / len(signature)
	if percent > 100 {
		percent = 100
	}
	return percent
}

func (m *LeakMerger) clusterIDLocked() string {
	return fmt.Sprintf("cluster-%016d", m.seq)
}
