package task

import (
	"encoding/json"
	"fmt"
	"sort"
)

// StageRange adds one byte extent to the current staging window of a store.
// The extent must sit inside the store capacity, must match the current store
// generation, must not duplicate another staged extent and must not exceed the
// per-window range quota.
func (s *ExtentMergeService) StageRange(storeID string, start, end int64, generation uint64) (ExtentView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.stores[storeID]
	if !ok {
		s.stats.Rejected++
		return ExtentView{}, ErrStoreMissing
	}
	if entry.view.Phase == StoreRetired {
		s.stats.Rejected++
		return ExtentView{}, ErrStoreRetired
	}
	if entry.sealed {
		s.stats.Rejected++
		return ExtentView{}, ErrWindowPhase
	}
	if start < 0 || end <= start || end > entry.view.Capacity ||
		end-start > s.limits.MaxExtentBytes {
		s.stats.Rejected++
		return ExtentView{}, ErrExtentRange
	}
	if generation != entry.generation {
		s.stats.Rejected++
		return ExtentView{}, ErrGenerationStale
	}
	key := Range{Start: start, End: end}
	if _, dup := entry.extents[key]; dup {
		s.stats.Duplicate++
		return ExtentView{}, ErrExtentDuplicate
	}
	if len(entry.extents) >= s.limits.MaxStageRanges {
		s.stats.Rejected++
		return ExtentView{}, ErrStageQuota
	}
	s.idSeq++
	extent := &ExtentView{
		ExtentID:   fmt.Sprintf("ext-%d", s.idSeq),
		StoreID:    storeID,
		Start:      start,
		End:        end,
		Phase:      ExtentStaged,
		Generation: generation,
		Window:     entry.window,
	}
	entry.extents[key] = extent
	entry.stagedNow++
	entry.stagedTotal++
	entry.view.Staged++
	s.stats.Staged++
	return *extent, nil
}

// SealWindow freezes the current staging window so that no new extent can
// enter it.
func (s *ExtentMergeService) SealWindow(storeID string) (WindowView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.stores[storeID]
	if !ok {
		return WindowView{}, ErrStoreMissing
	}
	if entry.view.Phase == StoreRetired {
		return WindowView{}, ErrStoreRetired
	}
	if entry.sealed {
		return WindowView{}, ErrWindowPhase
	}
	entry.sealed = true
	for _, extent := range entry.extents {
		extent.Phase = ExtentSealed
	}
	entry.sealedTotal += entry.stagedNow
	s.stats.Sealed += entry.stagedNow
	entry.stagedNow = 0
	entry.view.Staged = 0
	return WindowView{
		StoreID:    storeID,
		Generation: entry.generation,
		Window:     entry.window,
		Staged:     entry.stagedTotal,
		Sealed:     entry.sealedTotal,
		Merged:     entry.mergedTotal,
	}, nil
}

// MergeWindow folds the sealed extents of the current window into one segment,
// merging adjacent or overlapping ranges inside the configured gap.
func (s *ExtentMergeService) MergeWindow(storeID string) (SegmentView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.stores[storeID]
	if !ok {
		return SegmentView{}, ErrStoreMissing
	}
	if entry.view.Phase == StoreRetired {
		return SegmentView{}, ErrStoreRetired
	}
	if !entry.sealed || len(entry.extents) == 0 {
		return SegmentView{}, ErrWindowPhase
	}
	count := len(entry.extents)
	if count > s.limits.MaxComparePerMerge {
		return SegmentView{}, ErrMergeBudget
	}
	ordered := make([]Range, 0, count)
	for key := range entry.extents {
		ordered = append(ordered, key)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Start != ordered[j].Start {
			return ordered[i].Start < ordered[j].Start
		}
		return ordered[i].End < ordered[j].End
	})
	gap := s.limits.MergeGapBytes
	merged := make([]Range, 0, count)
	current := ordered[0]
	for _, next := range ordered[1:] {
		if next.Start <= current.End+gap {
			if next.End > current.End {
				current.End = next.End
			}
			continue
		}
		merged = append(merged, current)
		current = next
	}
	merged = append(merged, current)
	var bytes int64
	for _, r := range merged {
		bytes += r.End - r.Start
	}
	s.idSeq++
	segment := &SegmentView{
		SegmentID:  fmt.Sprintf("seg-%d", s.idSeq),
		StoreID:    storeID,
		Window:     entry.window,
		Generation: entry.generation,
		Ranges:     merged,
		Bytes:      bytes,
		Phase:      SegmentBuilt,
	}
	s.segments[segment.SegmentID] = segment
	entry.segmentIDs = append(entry.segmentIDs, segment.SegmentID)
	entry.mergedTotal += count
	entry.view.Segments++
	entry.extents = make(map[Range]*ExtentView)
	entry.sealed = false
	entry.window++
	s.stats.Compared += int64(count)
	s.stats.Merged += count
	s.stats.Segments++
	return copySegment(segment), nil
}

// ServeSegment hands out one built segment for serving. A segment can be
// served only once.
func (s *ExtentMergeService) ServeSegment(segmentID string) (SegmentView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	segment, ok := s.segments[segmentID]
	if !ok {
		return SegmentView{}, ErrSegmentMissing
	}
	if segment.Phase != SegmentBuilt {
		return SegmentView{}, ErrSegmentPhase
	}
	segment.Phase = SegmentServing
	s.stats.Served++
	return copySegment(segment), nil
}

// ReleaseSegment retires one serving segment and reports its reclaimed bytes.
func (s *ExtentMergeService) ReleaseSegment(segmentID string) (SegmentView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	segment, ok := s.segments[segmentID]
	if !ok {
		return SegmentView{}, ErrSegmentMissing
	}
	if segment.Phase != SegmentServing {
		return SegmentView{}, ErrSegmentPhase
	}
	segment.Phase = SegmentRetired
	s.stats.Retired++
	return copySegment(segment), nil
}

// SegmentOf returns the public view of one merged segment.
func (s *ExtentMergeService) SegmentOf(segmentID string) (SegmentView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	segment, ok := s.segments[segmentID]
	if !ok {
		return SegmentView{}, false
	}
	return copySegment(segment), true
}

// SegmentsOf lists every segment produced for one store.
func (s *ExtentMergeService) SegmentsOf(storeID string) []SegmentView {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.stores[storeID]
	if !ok || len(entry.segmentIDs) == 0 {
		return nil
	}
	segments := make([]SegmentView, 0, len(entry.segmentIDs))
	for _, id := range entry.segmentIDs {
		if segment, ok := s.segments[id]; ok {
			segments = append(segments, copySegment(segment))
		}
	}
	return segments
}

// PendingExtents reports how many extents are still staged or sealed in the
// current window of one store.
func (s *ExtentMergeService) PendingExtents(storeID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.stores[storeID]
	if !ok {
		return 0
	}
	return len(entry.extents)
}

// RangesOf lists the merged ranges of one segment.
func (s *ExtentMergeService) RangesOf(segmentID string) []Range {
	s.mu.Lock()
	defer s.mu.Unlock()
	segment, ok := s.segments[segmentID]
	if !ok {
		return nil
	}
	ranges := make([]Range, len(segment.Ranges))
	copy(ranges, segment.Ranges)
	return ranges
}

// Stats reports the counters of the service.
func (s *ExtentMergeService) Stats() MergeStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

// copySegment duplicates one segment view so callers cannot mutate shared
// state.
func copySegment(segment *SegmentView) SegmentView {
	view := *segment
	view.Ranges = make([]Range, len(segment.Ranges))
	copy(view.Ranges, segment.Ranges)
	return view
}

// mergeManifest is the exported shape of the whole service state.
type mergeManifest struct {
	Generation uint64            `json:"generation"`
	IDSeq      uint64            `json:"id_seq"`
	Limits     MergeLimits       `json:"limits"`
	Stats      MergeStats        `json:"stats"`
	Stores     []manifestStore   `json:"stores"`
	Segments   []manifestSegment `json:"segments"`
}

type manifestStore struct {
	StoreID      string           `json:"store_id"`
	Capacity     int64            `json:"capacity"`
	Phase        string           `json:"phase"`
	Generation   uint64           `json:"generation"`
	Window       uint64           `json:"window"`
	Sealed       bool             `json:"sealed"`
	StagedNow    int              `json:"staged_now"`
	StagedTotal  int              `json:"staged_total"`
	SealedTotal  int              `json:"sealed_total"`
	MergedTotal  int              `json:"merged_total"`
	SegmentCount int              `json:"segment_count"`
	Extents      []manifestExtent `json:"extents"`
}

type manifestExtent struct {
	ExtentID   string `json:"extent_id"`
	Start      int64  `json:"start"`
	End        int64  `json:"end"`
	Phase      string `json:"phase"`
	Generation uint64 `json:"generation"`
	Window     uint64 `json:"window"`
}

type manifestSegment struct {
	SegmentID  string  `json:"segment_id"`
	StoreID    string  `json:"store_id"`
	Window     uint64  `json:"window"`
	Generation uint64  `json:"generation"`
	Ranges     []Range `json:"ranges"`
	Bytes      int64   `json:"bytes"`
	Phase      string  `json:"phase"`
}

// ExportMergeManifest exports stores, staging windows, segments and counters
// as an opaque byte string.
func (s *ExtentMergeService) ExportMergeManifest() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	manifest := mergeManifest{
		Generation: s.seq,
		IDSeq:      s.idSeq,
		Limits:     s.limits,
		Stats:      s.stats,
		Stores:     make([]manifestStore, 0, len(s.stores)),
		Segments:   make([]manifestSegment, 0, len(s.segments)),
	}
	for _, entry := range s.stores {
		stored := manifestStore{
			StoreID:      entry.view.StoreID,
			Capacity:     entry.view.Capacity,
			Phase:        entry.view.Phase,
			Generation:   entry.generation,
			Window:       entry.window,
			Sealed:       entry.sealed,
			StagedNow:    entry.stagedNow,
			StagedTotal:  entry.stagedTotal,
			SealedTotal:  entry.sealedTotal,
			MergedTotal:  entry.mergedTotal,
			SegmentCount: entry.view.Segments,
			Extents:      make([]manifestExtent, 0, len(entry.extents)),
		}
		for _, extent := range entry.extents {
			stored.Extents = append(stored.Extents, manifestExtent{
				ExtentID:   extent.ExtentID,
				Start:      extent.Start,
				End:        extent.End,
				Phase:      extent.Phase,
				Generation: extent.Generation,
				Window:     extent.Window,
			})
		}
		manifest.Stores = append(manifest.Stores, stored)
	}
	for _, segment := range s.segments {
		ranges := make([]Range, len(segment.Ranges))
		copy(ranges, segment.Ranges)
		manifest.Segments = append(manifest.Segments, manifestSegment{
			SegmentID:  segment.SegmentID,
			StoreID:    segment.StoreID,
			Window:     segment.Window,
			Generation: segment.Generation,
			Ranges:     ranges,
			Bytes:      segment.Bytes,
			Phase:      segment.Phase,
		})
	}
	return json.Marshal(manifest)
}

// LoadMergeManifest replaces the whole service state with an exported manifest
// after validating the complete payload.
func (s *ExtentMergeService) LoadMergeManifest(data []byte) error {
	if len(data) == 0 {
		return ErrBadManifest
	}
	var manifest mergeManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return ErrBadManifest
	}
	if manifest.Generation == 0 || !validMergeLimits(manifest.Limits) ||
		!validManifestStats(manifest.Stats) {
		return ErrBadManifest
	}
	stores := make(map[string]*storeEntry, len(manifest.Stores))
	segments := make(map[string]*SegmentView, len(manifest.Segments))
	for _, stored := range manifest.Stores {
		if stored.StoreID == "" || stored.Capacity <= 0 || stored.Window == 0 ||
			stored.StagedNow < 0 || stored.StagedTotal < 0 || stored.SealedTotal < 0 ||
			stored.MergedTotal < 0 || stored.SegmentCount < 0 ||
			!validStorePhase(stored.Phase) {
			return ErrBadManifest
		}
		if _, dup := stores[stored.StoreID]; dup {
			return ErrBadManifest
		}
		entry := &storeEntry{
			view: StoreView{
				StoreID:    stored.StoreID,
				Capacity:   stored.Capacity,
				Phase:      stored.Phase,
				Generation: stored.Generation,
				Staged:     stored.StagedNow,
				Segments:   stored.SegmentCount,
			},
			window:      stored.Window,
			generation:  stored.Generation,
			sealed:      stored.Sealed,
			stagedNow:   stored.StagedNow,
			stagedTotal: stored.StagedTotal,
			sealedTotal: stored.SealedTotal,
			mergedTotal: stored.MergedTotal,
			extents:     make(map[Range]*ExtentView, len(stored.Extents)),
		}
		for _, extent := range stored.Extents {
			if extent.ExtentID == "" || extent.End <= extent.Start ||
				extent.Start < 0 || extent.End > stored.Capacity ||
				(extent.Phase != ExtentStaged && extent.Phase != ExtentSealed) {
				return ErrBadManifest
			}
			key := Range{Start: extent.Start, End: extent.End}
			if _, dup := entry.extents[key]; dup {
				return ErrBadManifest
			}
			entry.extents[key] = &ExtentView{
				ExtentID:   extent.ExtentID,
				StoreID:    stored.StoreID,
				Start:      extent.Start,
				End:        extent.End,
				Phase:      extent.Phase,
				Generation: extent.Generation,
				Window:     extent.Window,
			}
		}
		if stored.Sealed {
			if stored.StagedNow != 0 {
				return ErrBadManifest
			}
		} else if len(entry.extents) != stored.StagedNow {
			return ErrBadManifest
		}
		stores[stored.StoreID] = entry
	}
	for _, recorded := range manifest.Segments {
		if recorded.SegmentID == "" || recorded.Bytes < 0 ||
			!validSegmentPhase(recorded.Phase) {
			return ErrBadManifest
		}
		entry, ok := stores[recorded.StoreID]
		if !ok {
			return ErrBadManifest
		}
		if _, dup := segments[recorded.SegmentID]; dup {
			return ErrBadManifest
		}
		var bytes int64
		for _, r := range recorded.Ranges {
			if r.End <= r.Start {
				return ErrBadManifest
			}
			bytes += r.End - r.Start
		}
		if bytes != recorded.Bytes {
			return ErrBadManifest
		}
		ranges := make([]Range, len(recorded.Ranges))
		copy(ranges, recorded.Ranges)
		segments[recorded.SegmentID] = &SegmentView{
			SegmentID:  recorded.SegmentID,
			StoreID:    recorded.StoreID,
			Window:     recorded.Window,
			Generation: recorded.Generation,
			Ranges:     ranges,
			Bytes:      recorded.Bytes,
			Phase:      recorded.Phase,
		}
		entry.segmentIDs = append(entry.segmentIDs, recorded.SegmentID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq = manifest.Generation
	s.idSeq = manifest.IDSeq
	s.limits = manifest.Limits
	s.stats = manifest.Stats
	s.stores = stores
	s.segments = segments
	return nil
}

// validManifestStats reports whether exported counters are sane.
func validManifestStats(stats MergeStats) bool {
	return stats.Stores >= 0 && stats.Open >= 0 && stats.Staged >= 0 &&
		stats.Sealed >= 0 && stats.Merged >= 0 && stats.Segments >= 0 &&
		stats.Served >= 0 && stats.Retired >= 0 && stats.Rejected >= 0 &&
		stats.Duplicate >= 0 && stats.Compared >= 0
}

// validStorePhase reports whether the phase names a known store phase.
func validStorePhase(phase string) bool {
	return phase == StoreOpen || phase == StoreDraining || phase == StoreRetired
}

// validSegmentPhase reports whether the phase names a known segment phase.
func validSegmentPhase(phase string) bool {
	return phase == SegmentBuilt || phase == SegmentServing || phase == SegmentRetired
}
