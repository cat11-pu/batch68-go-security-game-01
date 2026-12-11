package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sort"
)

const (
	ledgerVersion             = 1
	maxFingerprintComparisons = 96
)

// MergeOutcome is the result of one merge attempt. Compared is the number of
// cluster signatures inspected and never exceeds MaxComparePerMerge.
type MergeOutcome struct {
	ClusterID  string
	Merged     bool
	Similarity int
	Threshold  int
	Compared   int
	Samples    int
}

// MergerStats counts the activity of one merger.
type MergerStats struct {
	Generations        int
	OpenGenerations    int
	Samples            int
	PendingSamples     int
	MergedSamples      int
	QuarantinedSamples int
	Clusters           int
	OpenClusters       int
	Merges             int
	DuplicateRejects   int
	StaleRejects       int
	ThresholdRejects   int
	Compared           int
}

// SubmitSample records one leak sample under an open generation and derives
// its fingerprint signature from the text with the current window.
func (m *LeakMerger) SubmitSample(generation int, sampleID, text string) (SampleView, error) {
	if sampleID == "" || generation <= 0 {
		return SampleView{}, ErrInvalidArgument
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.samples[sampleID]; ok {
		m.stats.DuplicateRejects++
		return SampleView{}, ErrSampleExists
	}
	entry, ok := m.generations[generation]
	if !ok {
		return SampleView{}, ErrGenerationUnknown
	}
	if entry.view.State != GenerationOpen {
		return SampleView{}, ErrGenerationState
	}
	if len(m.samples) >= m.cfg.MaxSamples {
		return SampleView{}, ErrSampleCap
	}

	signature, runes := deriveSignature(text, m.cfg.WindowSize)
	view := SampleView{
		SampleID:   sampleID,
		Generation: generation,
		Signature:  signature,
		Runes:      runes,
		State:      SamplePending,
	}
	m.samples[sampleID] = &sampleEntry{
		view:   view,
		text:   text,
		epoch:  m.windowEpoch,
		window: m.cfg.WindowSize,
	}
	entry.view.Samples++
	m.seq++
	return cloneSampleView(view), nil
}

// Sample returns the public view of one sample.
func (m *LeakMerger) Sample(sampleID string) (SampleView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.samples[sampleID]
	if !ok {
		return SampleView{}, false
	}
	return cloneSampleView(entry.view), true
}

// Samples lists the samples of one generation in identifier order.
func (m *LeakMerger) Samples(generation int) []SampleView {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]string, 0)
	for sampleID, entry := range m.samples {
		if entry.view.Generation == generation {
			ids = append(ids, sampleID)
		}
	}
	sort.Strings(ids)
	out := make([]SampleView, 0, len(ids))
	for _, sampleID := range ids {
		out = append(out, cloneSampleView(m.samples[sampleID].view))
	}
	return out
}

// DiscardSample drops one pending or quarantined sample and releases its slot.
func (m *LeakMerger) DiscardSample(sampleID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.samples[sampleID]
	if !ok {
		return ErrSampleUnknown
	}
	if entry.view.State != SamplePending && entry.view.State != SampleQuarantined {
		return ErrSampleState
	}
	if generation := m.generations[entry.view.Generation]; generation != nil && generation.view.Samples > 0 {
		generation.view.Samples--
	}
	delete(m.samples, sampleID)
	m.seq++
	return nil
}

// RecomputeSignature derives a fresh signature for one pending or quarantined
// sample under the current window and epoch. A quarantined sample becomes
// pending again so it can be reconsidered by the merge path.
func (m *LeakMerger) RecomputeSignature(sampleID string) (SampleView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.samples[sampleID]
	if !ok {
		return SampleView{}, ErrSampleUnknown
	}
	if entry.view.State != SamplePending && entry.view.State != SampleQuarantined {
		return SampleView{}, ErrSampleState
	}
	signature, runes := deriveSignature(entry.text, m.cfg.WindowSize)
	entry.view.Signature = signature
	entry.view.Runes = runes
	entry.view.State = SamplePending
	entry.epoch = m.windowEpoch
	entry.window = m.cfg.WindowSize
	m.seq++
	return cloneSampleView(entry.view), nil
}

// SampleCount reports how many samples are held.
func (m *LeakMerger) SampleCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.samples)
}

// MergeSample merges one pending sample into the best matching open cluster of
// its generation, or opens the first cluster of that generation.
func (m *LeakMerger) MergeSample(sampleID string) (MergeOutcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	entry, ok := m.samples[sampleID]
	if !ok {
		return MergeOutcome{}, ErrSampleUnknown
	}
	threshold := m.cfg.MergeThreshold
	if entry.view.State != SamplePending {
		return MergeOutcome{Threshold: threshold}, ErrSampleState
	}
	if entry.epoch != m.windowEpoch {
		m.stats.StaleRejects++
		return MergeOutcome{Threshold: threshold}, ErrStaleSignature
	}
	generation, ok := m.generations[entry.view.Generation]
	if !ok {
		return MergeOutcome{Threshold: threshold}, ErrGenerationUnknown
	}

	compareLimit := m.cfg.MaxComparePerMerge
	if compareLimit > maxFingerprintComparisons {
		compareLimit = maxFingerprintComparisons
	}
	compared := 0
	maxSimilarity := 0
	bestAnySimilarity := -1
	bestOpenSimilarity := -1
	var bestAny *clusterEntry
	var bestOpen *clusterEntry

	for _, clusterID := range generation.openClusters {
		if compared >= compareLimit {
			break
		}
		cluster, ok := m.clusters[clusterID]
		if !ok || cluster.generation != entry.view.Generation || cluster.view.State != ClusterOpen || cluster.epoch != m.windowEpoch {
			continue
		}
		compared++
		similarity := overlapPercent(entry.view.Signature, cluster.fingerprints)
		if similarity > maxSimilarity {
			maxSimilarity = similarity
		}
		if similarity < threshold {
			continue
		}
		if similarity > bestAnySimilarity {
			bestAny = cluster
			bestAnySimilarity = similarity
		}
		full := cluster.view.Samples >= m.cfg.MaxClusterSize
		if !full && similarity > bestOpenSimilarity {
			bestOpen = cluster
			bestOpenSimilarity = similarity
		}
	}

	if bestOpen != nil {
		bestOpen.members = append(bestOpen.members, sampleID)
		bestOpen.view.Samples++
		for _, fingerprint := range entry.view.Signature {
			bestOpen.fingerprints[fingerprint] = true
		}
		bestOpen.view.Fingerprints = len(bestOpen.fingerprints)
		entry.view.State = SampleMerged
		entry.view.ClusterID = bestOpen.view.ClusterID
		m.stats.Merges++
		m.stats.Compared += compared
		m.seq++
		return MergeOutcome{
			ClusterID:  bestOpen.view.ClusterID,
			Merged:     true,
			Similarity: bestOpenSimilarity,
			Threshold:  threshold,
			Compared:   compared,
			Samples:    bestOpen.view.Samples,
		}, nil
	}

	if bestAny != nil {
		m.stats.Compared += compared
		return MergeOutcome{
			Similarity: bestAnySimilarity,
			Threshold:  threshold,
			Compared:   compared,
			Samples:    bestAny.view.Samples,
		}, ErrClusterFull
	}

	if compared > 0 {
		entry.view.State = SampleQuarantined
		m.stats.ThresholdRejects++
		m.stats.Compared += compared
		m.seq++
		return MergeOutcome{
			Similarity: maxSimilarity,
			Threshold:  threshold,
			Compared:   compared,
		}, ErrBelowThreshold
	}

	if len(m.clusters) >= m.cfg.MaxClusters {
		return MergeOutcome{Threshold: threshold}, ErrClusterCap
	}

	m.seq++
	clusterID := m.clusterIDLocked()
	fingerprints := make(map[uint64]bool, len(entry.view.Signature))
	for _, fingerprint := range entry.view.Signature {
		fingerprints[fingerprint] = true
	}
	cluster := &clusterEntry{
		view: ClusterView{
			ClusterID:    clusterID,
			Generation:   entry.view.Generation,
			Label:        clusterID,
			State:        ClusterOpen,
			Samples:      1,
			Fingerprints: len(fingerprints),
		},
		generation:   entry.view.Generation,
		epoch:        m.windowEpoch,
		members:      []string{sampleID},
		fingerprints: fingerprints,
	}
	m.clusters[clusterID] = cluster
	m.clusterOrder = append(m.clusterOrder, clusterID)
	generation.openClusters = append(generation.openClusters, clusterID)
	entry.view.State = SampleMerged
	entry.view.ClusterID = clusterID
	m.stats.Merges++
	return MergeOutcome{
		ClusterID:  clusterID,
		Merged:     true,
		Similarity: 100,
		Threshold:  threshold,
		Compared:   0,
		Samples:    1,
	}, nil
}

// Cluster returns the public view of one leak cluster.
func (m *LeakMerger) Cluster(clusterID string) (ClusterView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cluster, ok := m.clusters[clusterID]
	if !ok {
		return ClusterView{}, false
	}
	return cluster.view, true
}

// Clusters lists every leak cluster in identifier order.
func (m *LeakMerger) Clusters() []ClusterView {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ClusterView, 0, len(m.clusters))
	for _, cluster := range m.clusters {
		out = append(out, cluster.view)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ClusterID < out[j].ClusterID })
	return out
}

// CloseCluster stops one open cluster from accepting further samples.
func (m *LeakMerger) CloseCluster(clusterID string) (ClusterView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cluster, ok := m.clusters[clusterID]
	if !ok {
		return ClusterView{}, ErrClusterUnknown
	}
	if cluster.view.State != ClusterOpen {
		return ClusterView{}, ErrClusterState
	}
	cluster.view.State = ClusterClosed
	m.removeOpenClusterLocked(cluster.generation, clusterID)
	m.seq++
	return cluster.view, nil
}

// EvictCluster removes one closed cluster and releases its quota. Its samples
// return to pending state, preserving the samples themselves while dropping
// the obsolete family membership.
func (m *LeakMerger) EvictCluster(clusterID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cluster, ok := m.clusters[clusterID]
	if !ok {
		return ErrClusterUnknown
	}
	if cluster.view.State != ClusterClosed {
		return ErrClusterState
	}
	for _, sampleID := range cluster.members {
		if sample, ok := m.samples[sampleID]; ok && sample.view.ClusterID == clusterID {
			sample.view.State = SamplePending
			sample.view.ClusterID = ""
		}
	}
	delete(m.clusters, clusterID)
	m.clusterOrder = removeString(m.clusterOrder, clusterID)
	m.removeOpenClusterLocked(cluster.generation, clusterID)
	m.seq++
	return nil
}

// ClusterCount reports how many leak clusters are held.
func (m *LeakMerger) ClusterCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.clusters)
}

// Sequence reports the next logical sequence number.
func (m *LeakMerger) Sequence() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.seq
}

// Stats reports the counters of the merger.
func (m *LeakMerger) Stats() MergerStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotStatsLocked()
}

func (m *LeakMerger) snapshotStatsLocked() MergerStats {
	stats := m.stats
	stats.Generations = len(m.generations)
	stats.Samples = len(m.samples)
	stats.Clusters = len(m.clusters)
	stats.OpenGenerations = 0
	for _, generation := range m.generations {
		if generation.view.State == GenerationOpen {
			stats.OpenGenerations++
		}
	}
	stats.PendingSamples = 0
	stats.MergedSamples = 0
	stats.QuarantinedSamples = 0
	for _, sample := range m.samples {
		switch sample.view.State {
		case SamplePending:
			stats.PendingSamples++
		case SampleMerged:
			stats.MergedSamples++
		case SampleQuarantined:
			stats.QuarantinedSamples++
		}
	}
	stats.OpenClusters = 0
	for _, cluster := range m.clusters {
		if cluster.view.State == ClusterOpen {
			stats.OpenClusters++
		}
	}
	return stats
}

type ledgerEnvelope struct {
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

type ledgerSnapshot struct {
	Limits      MergerLimits       `json:"limits"`
	WindowEpoch int                `json:"window_epoch"`
	Sequence    uint64             `json:"sequence"`
	Generations []ledgerGeneration `json:"generations"`
	Samples     []ledgerSample     `json:"samples"`
	Clusters    []ledgerCluster    `json:"clusters"`
	Stats       MergerStats        `json:"stats"`
}

type ledgerGeneration struct {
	Generation int    `json:"generation"`
	Label      string `json:"label"`
	State      string `json:"state"`
	Samples    int    `json:"samples"`
}

type ledgerSample struct {
	SampleID   string   `json:"sample_id"`
	Generation int      `json:"generation"`
	Signature  []uint64 `json:"signature"`
	Runes      int      `json:"runes"`
	State      string   `json:"state"`
	ClusterID  string   `json:"cluster_id"`
	Text       string   `json:"text"`
	Epoch      int      `json:"epoch"`
	Window     int      `json:"window"`
}

type ledgerCluster struct {
	ClusterID    string   `json:"cluster_id"`
	Generation   int      `json:"generation"`
	Label        string   `json:"label"`
	State        string   `json:"state"`
	Samples      int      `json:"samples"`
	Fingerprints int      `json:"fingerprint_count"`
	Members      []string `json:"members"`
	Fingerprint  []uint64 `json:"fingerprints"`
	Epoch        int      `json:"epoch"`
}

// ExportLedger exports generations, samples, signatures, clusters, the window
// epoch and counters as opaque bytes.
func (m *LeakMerger) ExportLedger() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	snapshot := ledgerSnapshot{
		Limits:      m.cfg,
		WindowEpoch: m.windowEpoch,
		Sequence:    m.seq,
		Stats:       m.snapshotStatsLocked(),
	}

	generationNumbers := make([]int, 0, len(m.generations))
	for generation := range m.generations {
		generationNumbers = append(generationNumbers, generation)
	}
	sort.Ints(generationNumbers)
	for _, generation := range generationNumbers {
		entry := m.generations[generation]
		snapshot.Generations = append(snapshot.Generations, ledgerGeneration{
			Generation: entry.view.Generation,
			Label:      entry.view.Label,
			State:      entry.view.State,
			Samples:    entry.view.Samples,
		})
	}

	sampleIDs := make([]string, 0, len(m.samples))
	for sampleID := range m.samples {
		sampleIDs = append(sampleIDs, sampleID)
	}
	sort.Strings(sampleIDs)
	for _, sampleID := range sampleIDs {
		entry := m.samples[sampleID]
		snapshot.Samples = append(snapshot.Samples, ledgerSample{
			SampleID:   entry.view.SampleID,
			Generation: entry.view.Generation,
			Signature:  cloneSignature(entry.view.Signature),
			Runes:      entry.view.Runes,
			State:      entry.view.State,
			ClusterID:  entry.view.ClusterID,
			Text:       entry.text,
			Epoch:      entry.epoch,
			Window:     entry.window,
		})
	}

	seenClusters := make(map[string]bool, len(m.clusters))
	for _, clusterID := range m.clusterOrder {
		cluster, ok := m.clusters[clusterID]
		if !ok || seenClusters[clusterID] {
			continue
		}
		seenClusters[clusterID] = true
		snapshot.Clusters = append(snapshot.Clusters, ledgerClusterFromEntry(cluster))
	}
	remaining := make([]string, 0)
	for clusterID := range m.clusters {
		if !seenClusters[clusterID] {
			remaining = append(remaining, clusterID)
		}
	}
	sort.Strings(remaining)
	for _, clusterID := range remaining {
		snapshot.Clusters = append(snapshot.Clusters, ledgerClusterFromEntry(m.clusters[clusterID]))
	}

	payload, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(payload)
	envelope := ledgerEnvelope{
		Version:  ledgerVersion,
		Checksum: hex.EncodeToString(digest[:]),
		Payload:  json.RawMessage(payload),
	}
	return json.Marshal(envelope)
}

func ledgerClusterFromEntry(cluster *clusterEntry) ledgerCluster {
	fingerprints := make([]uint64, 0, len(cluster.fingerprints))
	for fingerprint := range cluster.fingerprints {
		fingerprints = append(fingerprints, fingerprint)
	}
	sort.Slice(fingerprints, func(i, j int) bool { return fingerprints[i] < fingerprints[j] })
	return ledgerCluster{
		ClusterID:    cluster.view.ClusterID,
		Generation:   cluster.view.Generation,
		Label:        cluster.view.Label,
		State:        cluster.view.State,
		Samples:      cluster.view.Samples,
		Fingerprints: cluster.view.Fingerprints,
		Members:      append([]string(nil), cluster.members...),
		Fingerprint:  fingerprints,
		Epoch:        cluster.epoch,
	}
}

// LoadLedger replaces the whole merger state with an exported ledger. Loading
// is atomic: malformed or inconsistent input leaves the current state intact.
func (m *LeakMerger) LoadLedger(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return badLedgerf("empty payload")
	}
	var envelope ledgerEnvelope
	if err := decodeStrictJSON(data, &envelope); err != nil {
		return badLedgerf("decode envelope: %v", err)
	}
	if envelope.Version != ledgerVersion {
		return badLedgerf("unsupported version %d", envelope.Version)
	}
	if len(envelope.Payload) == 0 {
		return badLedgerf("empty ledger payload")
	}
	digest := sha256.Sum256(envelope.Payload)
	if hex.EncodeToString(digest[:]) != envelope.Checksum {
		return badLedgerf("checksum mismatch")
	}

	var snapshot ledgerSnapshot
	if err := decodeStrictJSON(envelope.Payload, &snapshot); err != nil {
		return badLedgerf("decode payload: %v", err)
	}
	loaded, err := mergerFromSnapshot(snapshot)
	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg = loaded.cfg
	m.seq = loaded.seq
	m.windowEpoch = loaded.windowEpoch
	m.generations = loaded.generations
	m.samples = loaded.samples
	m.clusters = loaded.clusters
	m.clusterOrder = loaded.clusterOrder
	m.stats = loaded.stats
	return nil
}

func mergerFromSnapshot(snapshot ledgerSnapshot) (*LeakMerger, error) {
	if !validLimits(snapshot.Limits) {
		return nil, badLedgerf("invalid limits")
	}
	if snapshot.WindowEpoch < 1 {
		return nil, badLedgerf("invalid window epoch")
	}
	if !validStats(snapshot.Stats) {
		return nil, badLedgerf("invalid statistics")
	}

	loaded := &LeakMerger{
		cfg:          snapshot.Limits,
		seq:          snapshot.Sequence,
		windowEpoch:  snapshot.WindowEpoch,
		generations:  make(map[int]*generationEntry, len(snapshot.Generations)),
		samples:      make(map[string]*sampleEntry, len(snapshot.Samples)),
		clusters:     make(map[string]*clusterEntry, len(snapshot.Clusters)),
		clusterOrder: make([]string, 0, len(snapshot.Clusters)),
		stats:        snapshot.Stats,
	}

	for _, generation := range snapshot.Generations {
		if generation.Generation <= 0 {
			return nil, badLedgerf("invalid generation %d", generation.Generation)
		}
		if _, ok := loaded.generations[generation.Generation]; ok {
			return nil, badLedgerf("duplicate generation %d", generation.Generation)
		}
		if generation.State != GenerationDraft && generation.State != GenerationOpen && generation.State != GenerationSealed {
			return nil, badLedgerf("invalid generation state %q", generation.State)
		}
		if generation.Samples < 0 {
			return nil, badLedgerf("negative sample count for generation %d", generation.Generation)
		}
		loaded.generations[generation.Generation] = &generationEntry{
			view: GenerationView{
				Generation: generation.Generation,
				Label:      generation.Label,
				State:      generation.State,
				Samples:    generation.Samples,
			},
		}
	}
	for generation := 1; generation <= len(loaded.generations); generation++ {
		if _, ok := loaded.generations[generation]; !ok {
			return nil, badLedgerf("generation sequence has a gap at %d", generation)
		}
	}

	for _, sample := range snapshot.Samples {
		if sample.SampleID == "" {
			return nil, badLedgerf("empty sample identifier")
		}
		if _, ok := loaded.samples[sample.SampleID]; ok {
			return nil, badLedgerf("duplicate sample %q", sample.SampleID)
		}
		if _, ok := loaded.generations[sample.Generation]; !ok {
			return nil, badLedgerf("sample %q has unknown generation %d", sample.SampleID, sample.Generation)
		}
		if sample.State != SamplePending && sample.State != SampleMerged && sample.State != SampleQuarantined {
			return nil, badLedgerf("sample %q has invalid state %q", sample.SampleID, sample.State)
		}
		if sample.Window <= 0 {
			return nil, badLedgerf("sample %q has invalid window", sample.SampleID)
		}
		if sample.Epoch < 1 || sample.Epoch > snapshot.WindowEpoch {
			return nil, badLedgerf("sample %q has invalid epoch", sample.SampleID)
		}
		if sample.Runes < 0 {
			return nil, badLedgerf("sample %q has negative rune count", sample.SampleID)
		}
		if sample.State == SampleMerged {
			if sample.ClusterID == "" {
				return nil, badLedgerf("merged sample %q has no cluster", sample.SampleID)
			}
		} else if sample.ClusterID != "" {
			return nil, badLedgerf("unmerged sample %q references a cluster", sample.SampleID)
		}
		signature, runes := deriveSignature(sample.Text, sample.Window)
		if runes != sample.Runes || !equalFingerprints(signature, sample.Signature) {
			return nil, badLedgerf("sample %q signature does not match its text", sample.SampleID)
		}
		loaded.samples[sample.SampleID] = &sampleEntry{
			view: SampleView{
				SampleID:   sample.SampleID,
				Generation: sample.Generation,
				Signature:  cloneSignature(sample.Signature),
				Runes:      sample.Runes,
				State:      sample.State,
				ClusterID:  sample.ClusterID,
			},
			text:   sample.Text,
			epoch:  sample.Epoch,
			window: sample.Window,
		}
	}

	generationCounts := make(map[int]int, len(loaded.generations))
	for _, sample := range loaded.samples {
		generationCounts[sample.view.Generation]++
	}
	for generation, entry := range loaded.generations {
		if entry.view.Samples != generationCounts[generation] {
			return nil, badLedgerf("generation %d sample count mismatch", generation)
		}
		if entry.view.State == GenerationDraft && generationCounts[generation] != 0 {
			return nil, badLedgerf("draft generation %d contains samples", generation)
		}
	}

	memberOfCluster := make(map[string]bool, len(loaded.samples))
	for _, cluster := range snapshot.Clusters {
		if cluster.ClusterID == "" {
			return nil, badLedgerf("empty cluster identifier")
		}
		if _, ok := loaded.clusters[cluster.ClusterID]; ok {
			return nil, badLedgerf("duplicate cluster %q", cluster.ClusterID)
		}
		generation, ok := loaded.generations[cluster.Generation]
		if !ok {
			return nil, badLedgerf("cluster %q has unknown generation", cluster.ClusterID)
		}
		if cluster.State != ClusterOpen && cluster.State != ClusterClosed {
			return nil, badLedgerf("cluster %q has invalid state", cluster.ClusterID)
		}
		if cluster.Samples <= 0 || cluster.Samples != len(cluster.Members) {
			return nil, badLedgerf("cluster %q member count mismatch", cluster.ClusterID)
		}
		if cluster.Epoch < 1 || cluster.Epoch > snapshot.WindowEpoch {
			return nil, badLedgerf("cluster %q has invalid epoch", cluster.ClusterID)
		}

		members := make([]string, 0, len(cluster.Members))
		seenMembers := make(map[string]bool, len(cluster.Members))
		fingerprints := make(map[uint64]bool)
		for _, sampleID := range cluster.Members {
			if seenMembers[sampleID] {
				return nil, badLedgerf("cluster %q repeats member %q", cluster.ClusterID, sampleID)
			}
			seenMembers[sampleID] = true
			sample, ok := loaded.samples[sampleID]
			if !ok {
				return nil, badLedgerf("cluster %q has unknown member %q", cluster.ClusterID, sampleID)
			}
			if memberOfCluster[sampleID] {
				return nil, badLedgerf("sample %q belongs to multiple clusters", sampleID)
			}
			if sample.view.State != SampleMerged || sample.view.ClusterID != cluster.ClusterID {
				return nil, badLedgerf("sample %q membership does not match cluster %q", sampleID, cluster.ClusterID)
			}
			if sample.view.Generation != cluster.Generation {
				return nil, badLedgerf("sample %q generation does not match cluster %q", sampleID, cluster.ClusterID)
			}
			if sample.epoch != cluster.Epoch {
				return nil, badLedgerf("sample %q epoch does not match cluster %q", sampleID, cluster.ClusterID)
			}
			memberOfCluster[sampleID] = true
			members = append(members, sampleID)
			for _, fingerprint := range sample.view.Signature {
				fingerprints[fingerprint] = true
			}
		}
		if !equalFingerprintSets(fingerprints, cluster.Fingerprint) {
			return nil, badLedgerf("cluster %q fingerprint set mismatch", cluster.ClusterID)
		}
		if cluster.Fingerprints != len(fingerprints) {
			return nil, badLedgerf("cluster %q fingerprint count mismatch", cluster.ClusterID)
		}

		entry := &clusterEntry{
			view: ClusterView{
				ClusterID:    cluster.ClusterID,
				Generation:   cluster.Generation,
				Label:        cluster.Label,
				State:        cluster.State,
				Samples:      cluster.Samples,
				Fingerprints: cluster.Fingerprints,
			},
			generation:   cluster.Generation,
			epoch:        cluster.Epoch,
			members:      members,
			fingerprints: fingerprints,
		}
		loaded.clusters[cluster.ClusterID] = entry
		loaded.clusterOrder = append(loaded.clusterOrder, cluster.ClusterID)
		if cluster.State == ClusterOpen {
			generation.openClusters = append(generation.openClusters, cluster.ClusterID)
		}
	}

	for sampleID, sample := range loaded.samples {
		if sample.view.State == SampleMerged && !memberOfCluster[sampleID] {
			return nil, badLedgerf("merged sample %q is not a cluster member", sampleID)
		}
	}
	actual := loaded.snapshotStatsLocked()
	if snapshot.Stats.Generations != actual.Generations ||
		snapshot.Stats.OpenGenerations != actual.OpenGenerations ||
		snapshot.Stats.Samples != actual.Samples ||
		snapshot.Stats.PendingSamples != actual.PendingSamples ||
		snapshot.Stats.MergedSamples != actual.MergedSamples ||
		snapshot.Stats.QuarantinedSamples != actual.QuarantinedSamples ||
		snapshot.Stats.Clusters != actual.Clusters ||
		snapshot.Stats.OpenClusters != actual.OpenClusters {
		return nil, badLedgerf("ledger statistics do not match the recorded state")
	}
	return loaded, nil
}

func decodeStrictJSON(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("trailing JSON value")
		}
		return err
	}
	return nil
}

func badLedgerf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBadLedger, fmt.Sprintf(format, args...))
}

func validStats(stats MergerStats) bool {
	return stats.Generations >= 0 &&
		stats.OpenGenerations >= 0 &&
		stats.Samples >= 0 &&
		stats.PendingSamples >= 0 &&
		stats.MergedSamples >= 0 &&
		stats.QuarantinedSamples >= 0 &&
		stats.Clusters >= 0 &&
		stats.OpenClusters >= 0 &&
		stats.Merges >= 0 &&
		stats.DuplicateRejects >= 0 &&
		stats.StaleRejects >= 0 &&
		stats.ThresholdRejects >= 0 &&
		stats.Compared >= 0
}

func equalFingerprints(left, right []uint64) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func equalFingerprintSets(set map[uint64]bool, fingerprints []uint64) bool {
	seen := make(map[uint64]bool, len(fingerprints))
	for _, fingerprint := range fingerprints {
		if seen[fingerprint] {
			return false
		}
		seen[fingerprint] = true
		if !set[fingerprint] {
			return false
		}
	}
	return len(seen) == len(set)
}
