package task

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
	return SampleView{}, errNotImplemented
}

// Sample returns the public view of one sample.
func (m *LeakMerger) Sample(sampleID string) (SampleView, bool) {
	return SampleView{}, false
}

// Samples lists the samples of one generation in identifier order.
func (m *LeakMerger) Samples(generation int) []SampleView {
	return nil
}

// DiscardSample drops one pending or quarantined sample and releases its slot.
func (m *LeakMerger) DiscardSample(sampleID string) error {
	return errNotImplemented
}

// RecomputeSignature derives a fresh signature for one pending or quarantined
// sample under the current window and epoch.
func (m *LeakMerger) RecomputeSignature(sampleID string) (SampleView, error) {
	return SampleView{}, errNotImplemented
}

// SampleCount reports how many samples are held.
func (m *LeakMerger) SampleCount() int {
	return 0
}

// MergeSample merges one pending sample into the best matching open cluster of
// its generation, or opens the first cluster of that generation.
func (m *LeakMerger) MergeSample(sampleID string) (MergeOutcome, error) {
	return MergeOutcome{}, errNotImplemented
}

// Cluster returns the public view of one leak cluster.
func (m *LeakMerger) Cluster(clusterID string) (ClusterView, bool) {
	return ClusterView{}, false
}

// Clusters lists every leak cluster in identifier order.
func (m *LeakMerger) Clusters() []ClusterView {
	return nil
}

// CloseCluster stops one open cluster from accepting further samples.
func (m *LeakMerger) CloseCluster(clusterID string) (ClusterView, error) {
	return ClusterView{}, errNotImplemented
}

// EvictCluster removes one closed cluster and releases its quota.
func (m *LeakMerger) EvictCluster(clusterID string) error {
	return errNotImplemented
}

// ClusterCount reports how many leak clusters are held.
func (m *LeakMerger) ClusterCount() int {
	return 0
}

// Sequence reports the next logical sequence number.
func (m *LeakMerger) Sequence() uint64 {
	return 0
}

// Stats reports the counters of the merger.
func (m *LeakMerger) Stats() MergerStats {
	return MergerStats{}
}

// ExportLedger exports generations, samples, signatures, clusters, the window
// epoch and counters as opaque bytes.
func (m *LeakMerger) ExportLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadLedger replaces the whole merger state with an exported ledger.
func (m *LeakMerger) LoadLedger(data []byte) error {
	return errNotImplemented
}
