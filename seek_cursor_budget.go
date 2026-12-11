package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
)

// Seek maps a target time onto the nearest GOP start not later than the
// target. The cursor advances through the merged table and inspects at most
// MaxComparePerSeek GOP records.
func (s *SeekIndex) Seek(id string, targetMs int) (SeekView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reject := func(err error) (SeekView, error) {
		s.stats.Rejected++
		return SeekView{}, err
	}
	entry, ok := s.sources[id]
	if !ok {
		return reject(ErrSourceMissing)
	}
	if targetMs < 0 || targetMs >= entry.view.DurationMs {
		return reject(ErrTimestampOutOfRange)
	}
	if len(entry.byTime) == 0 {
		return reject(ErrGOPMissing)
	}
	lo, hi := 0, len(entry.byTime)
	compared := 0
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		compared++
		if entry.byTime[mid].startMs <= targetMs {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	idx := lo - 1
	if idx < 0 {
		return reject(ErrGOPMissing)
	}
	rec := entry.byTime[idx]
	s.stats.Seeks++
	s.stats.Compares += int64(compared)
	return SeekView{
		SourceID:   id,
		TargetMs:   targetMs,
		Generation: rec.generation,
		Ordinal:    idx,
		StartFrame: rec.startFrame,
		StartMs:    rec.startMs,
		EndMs:      rec.endMs,
		Exact:      rec.startMs == targetMs,
		Crossed:    rec.generation != entry.view.Generation,
		Compared:   compared,
	}, nil
}

// Locate returns the GOP whose coverage window contains one timestamp. The
// per-source tolerance may extend the window inside the source duration only.
func (s *SeekIndex) Locate(id string, timestampMs int) (GOPView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reject := func(err error) (GOPView, error) {
		s.stats.Rejected++
		return GOPView{}, err
	}
	entry, ok := s.sources[id]
	if !ok {
		return reject(ErrSourceMissing)
	}
	if timestampMs < 0 || timestampMs >= entry.view.DurationMs {
		return reject(ErrTimestampOutOfRange)
	}
	pos := entry.timePos(timestampMs + 1)
	idx := pos - 1
	if idx < 0 {
		return reject(ErrGOPMissing)
	}
	rec := entry.byTime[idx]
	if timestampMs > rec.endMs+entry.view.ToleranceMs {
		return reject(ErrGOPMissing)
	}
	return entry.gopView(rec, idx), nil
}

// Stats reports the counters of the index.
func (s *SeekIndex) Stats() SeekStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

// Snapshot exports the sources, merged GOPs, tolerances and counters as an
// opaque byte string. The encoding is not part of the API contract.
func (s *SeekIndex) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := seekSnapshot{
		Config:  s.cfg,
		Seq:     s.seq,
		Stats:   s.stats,
		Sources: make([]sourceSnapshot, 0, len(s.sources)),
	}
	ids := make([]string, 0, len(s.sources))
	for id := range s.sources {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		entry := s.sources[id]
		src := sourceSnapshot{
			View:      entry.view,
			Tolerance: entry.view.ToleranceMs,
			GOPs:      make([]GOPView, 0, len(entry.byTime)),
		}
		for i, rec := range entry.byTime {
			src.GOPs = append(src.GOPs, entry.gopView(rec, i))
		}
		snap.Sources = append(snap.Sources, src)
	}
	payload, err := marshalSeekSnapshot(snap)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	return json.Marshal(snapshotEnvelope{
		Sum:     hex.EncodeToString(sum[:]),
		Payload: payload,
	})
}

// Restore replaces the whole index state with a snapshot after validating the
// complete payload. A malformed payload leaves the index untouched.
func (s *SeekIndex) Restore(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	reject := func(err error) error {
		s.stats.Rejected++
		return err
	}
	var env snapshotEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return reject(ErrBadSnapshot)
	}
	sum := sha256.Sum256(env.Payload)
	if hex.EncodeToString(sum[:]) != env.Sum {
		return reject(ErrBadSnapshot)
	}
	var snap seekSnapshot
	if err := json.Unmarshal(env.Payload, &snap); err != nil {
		return reject(ErrBadSnapshot)
	}
	sources, err := buildSnapshotState(&snap)
	if err != nil {
		return reject(err)
	}
	s.cfg = snap.Config
	s.seq = snap.Seq
	s.sources = sources
	s.stats = snap.Stats
	return nil
}

// snapshotEnvelope seals the serialized payload behind a checksum so a
// corrupted snapshot is rejected as a whole.
type snapshotEnvelope struct {
	Sum     string `json:"sum"`
	Payload []byte `json:"payload"`
}

// seekSnapshot is the internal form sealed inside the opaque snapshot
// envelope. It carries the current generation, inherited GOPs, tolerances and
// counters so a restored index resumes at the same accounting point.
type seekSnapshot struct {
	Config  SeekConfig
	Seq     uint64
	Sources []sourceSnapshot
	Stats   SeekStats
}

// sourceSnapshot is the serialized state of one source.
type sourceSnapshot struct {
	View      SourceView
	Tolerance int
	GOPs      []GOPView
}

// marshalSeekSnapshot encodes the payload that Snapshot seals into its opaque
// envelope.
func marshalSeekSnapshot(snap seekSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// buildSnapshotState validates a decoded snapshot in full and materializes
// the per-source tables. Any inconsistency rejects the whole payload.
func buildSnapshotState(snap *seekSnapshot) (map[string]*sourceEntry, error) {
	if !validSeekConfig(snap.Config) {
		return nil, ErrBadSnapshot
	}
	stats := snap.Stats
	if stats.Sources < 0 || stats.Registers < 0 || stats.Removes < 0 || stats.GOPs < 0 ||
		stats.Merges < 0 || stats.Seeks < 0 || stats.Rebuilds < 0 || stats.Rejected < 0 ||
		stats.Compares < 0 {
		return nil, ErrBadSnapshot
	}
	if len(snap.Sources) > snap.Config.MaxSources || stats.Sources != len(snap.Sources) {
		return nil, ErrBadSnapshot
	}
	sources := make(map[string]*sourceEntry, len(snap.Sources))
	totalGOPs := 0
	for _, src := range snap.Sources {
		entry, err := buildSourceEntry(snap.Config, src)
		if err != nil {
			return nil, err
		}
		if _, dup := sources[src.View.SourceID]; dup {
			return nil, ErrBadSnapshot
		}
		sources[src.View.SourceID] = entry
		totalGOPs += len(entry.byTime)
	}
	if stats.GOPs != totalGOPs {
		return nil, ErrBadSnapshot
	}
	return sources, nil
}

// buildSourceEntry validates one serialized source and rebuilds its merged
// GOP tables.
func buildSourceEntry(cfg SeekConfig, src sourceSnapshot) (*sourceEntry, error) {
	view := src.View
	if view.SourceID == "" || view.Frames <= 0 || view.DurationMs <= 0 ||
		view.Generation == 0 || src.Tolerance < 0 || view.ToleranceMs != src.Tolerance ||
		view.GOPs != len(src.GOPs) || len(src.GOPs) > cfg.MaxGOPs {
		return nil, ErrBadSnapshot
	}
	entry := &sourceEntry{view: view}
	inherited := 0
	for i, g := range src.GOPs {
		if g.SourceID != view.SourceID || g.Ordinal != i ||
			g.Generation == 0 || g.Generation > view.Generation ||
			g.StartFrame < 0 || g.EndFrame < g.StartFrame || g.EndFrame >= view.Frames ||
			g.StartMs < 0 || g.EndMs < g.StartMs ||
			g.EndMs-g.StartMs > cfg.MaxSpanMs {
			return nil, ErrBadSnapshot
		}
		if i > 0 && src.GOPs[i-1].EndMs >= g.StartMs {
			return nil, ErrBadSnapshot
		}
		if g.Generation < view.Generation {
			inherited++
		}
		entry.byTime = append(entry.byTime, &gopRecord{
			generation: g.Generation,
			startFrame: g.StartFrame,
			endFrame:   g.EndFrame,
			startMs:    g.StartMs,
			endMs:      g.EndMs,
		})
	}
	if view.InheritedGOPs != inherited {
		return nil, ErrBadSnapshot
	}
	entry.byFrame = append(entry.byFrame, entry.byTime...)
	sortRecordsByFrame(entry.byFrame)
	for i := 1; i < len(entry.byFrame); i++ {
		if entry.byFrame[i-1].endFrame >= entry.byFrame[i].startFrame {
			return nil, ErrBadSnapshot
		}
	}
	return entry, nil
}
