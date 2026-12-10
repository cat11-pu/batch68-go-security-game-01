package task

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"sort"
)

const (
	snapshotMagic   = "gsb-abuse-report-ledger-snapshot"
	snapshotVersion = 1
)

type snapshotEnvelope struct {
	Magic    string          `json:"magic"`
	Version  int             `json:"version"`
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

type snapshotReport struct {
	Report      Report `json:"report"`
	Fingerprint string `json:"fingerprint"`
}

type snapshotSegment struct {
	Stamp   SegmentStamp `json:"stamp"`
	Pending int          `json:"pending"`
}

type snapshotData struct {
	Config     Config            `json:"config"`
	Segment    uint64            `json:"segment"`
	Sequence   uint64            `json:"sequence"`
	Stats      Stats             `json:"stats"`
	Reports    []snapshotReport  `json:"reports"`
	Dedup      map[string]string `json:"dedup"`
	Segments   []snapshotSegment `json:"segments"`
	Suppressed []string          `json:"suppressed"`
}

func (l *AbuseReportLedger) snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.snapshotLocked()
}

func (l *AbuseReportLedger) snapshotLocked() ([]byte, error) {
	stats := l.stats
	stats.Live = len(l.reports)
	stats.Capacity = l.cfg.Capacity
	stats.Segments = len(l.segments)
	stats.Segment = l.segment

	reports := make([]snapshotReport, 0, len(l.reports))
	for _, entry := range l.reports {
		reports = append(reports, snapshotReport{
			Report:      entry.report,
			Fingerprint: entry.fingerprint,
		})
	}
	sort.Slice(reports, func(i, j int) bool {
		return reports[i].Report.Sequence < reports[j].Report.Sequence
	})

	segments := make([]snapshotSegment, 0, len(l.segments))
	for _, bucket := range l.segments {
		segments = append(segments, snapshotSegment{
			Stamp:   bucket.stamp,
			Pending: bucket.pending,
		})
	}

	suppressed := make([]string, 0, len(l.suppressed))
	for fingerprint := range l.suppressed {
		suppressed = append(suppressed, fingerprint)
	}
	sort.Strings(suppressed)

	data := snapshotData{
		Config:     l.cfg,
		Segment:    l.segment,
		Sequence:   l.sequence,
		Stats:      stats,
		Reports:    reports,
		Dedup:      make(map[string]string, len(l.dedup)),
		Segments:   segments,
		Suppressed: suppressed,
	}
	for fingerprint, reportID := range l.dedup {
		data.Dedup[fingerprint] = reportID
	}

	payload, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(payload)
	envelope := snapshotEnvelope{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Payload:  payload,
		Checksum: hex.EncodeToString(digest[:]),
	}
	return json.Marshal(envelope)
}

func (l *AbuseReportLedger) restore(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	state, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}
	l.replaceSnapshotLocked(state, true)
	return nil
}

func (l *AbuseReportLedger) restoreSnapshotBytesLocked(data []byte, countRestore bool) error {
	state, err := decodeSnapshot(data)
	if err != nil {
		return err
	}
	l.replaceSnapshotLocked(state, countRestore)
	return nil
}

func decodeSnapshot(data []byte) (*snapshotData, error) {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic ||
		envelope.Version != snapshotVersion ||
		len(envelope.Payload) == 0 {
		return nil, ErrBadSnapshot
	}

	digest := sha256.Sum256(envelope.Payload)
	expectedChecksum := hex.EncodeToString(digest[:])
	if subtle.ConstantTimeCompare([]byte(expectedChecksum), []byte(envelope.Checksum)) != 1 {
		return nil, ErrBadSnapshot
	}

	var state snapshotData
	if err := json.Unmarshal(envelope.Payload, &state); err != nil {
		return nil, ErrBadSnapshot
	}
	if err := validateSnapshotData(&state); err != nil {
		return nil, ErrBadSnapshot
	}
	return &state, nil
}

func validateSnapshotData(state *snapshotData) error {
	if validateAbuseConfig(state.Config) != nil {
		return ErrBadSnapshot
	}
	if state.Segment == 0 || state.Sequence == 0 && len(state.Reports) != 0 {
		return ErrBadSnapshot
	}
	if len(state.Segments) == 0 {
		return ErrBadSnapshot
	}

	segments := make(map[uint64]snapshotSegment, len(state.Segments))
	currentSegments := 0
	for index, segment := range state.Segments {
		stamp := segment.Stamp
		if stamp.Segment == 0 || segment.Pending < 0 {
			return ErrBadSnapshot
		}
		if index > 0 && stamp.Segment <= state.Segments[index-1].Stamp.Segment {
			return ErrBadSnapshot
		}
		if _, exists := segments[stamp.Segment]; exists {
			return ErrBadSnapshot
		}
		segments[stamp.Segment] = segment
		if stamp.Current {
			currentSegments++
			if stamp.Segment != state.Segment {
				return ErrBadSnapshot
			}
		}
		if stamp.Retired && stamp.Current {
			return ErrBadSnapshot
		}
	}
	if currentSegments != 1 || state.Segments[len(state.Segments)-1].Stamp.Segment != state.Segment {
		return ErrBadSnapshot
	}
	if state.Segments[len(state.Segments)-1].Stamp.Current != true {
		return ErrBadSnapshot
	}

	reports := make(map[string]snapshotReport, len(state.Reports))
	sequences := make(map[uint64]struct{}, len(state.Reports))
	reportCountBySegment := make(map[uint64]int)
	duplicateCountBySegment := make(map[uint64]int)
	for _, item := range state.Reports {
		report := item.Report
		if !validReportID(report.ID) ||
			!validTarget(report.Target) ||
			!validFingerprint(item.Fingerprint) ||
			report.ID == "" {
			return ErrBadSnapshot
		}
		if _, exists := reports[report.ID]; exists {
			return ErrBadSnapshot
		}
		if report.Sequence == 0 || report.Sequence > state.Sequence {
			return ErrBadSnapshot
		}
		if _, exists := sequences[report.Sequence]; exists {
			return ErrBadSnapshot
		}
		if _, exists := segments[report.Segment]; !exists {
			return ErrBadSnapshot
		}
		if report.Status != StatusOpen && report.Status != StatusTriaged && report.Status != StatusClosed {
			return ErrBadSnapshot
		}
		if report.Duplicates < 0 {
			return ErrBadSnapshot
		}
		reports[report.ID] = item
		sequences[report.Sequence] = struct{}{}
		reportCountBySegment[report.Segment]++
		duplicateCountBySegment[report.Segment] += report.Duplicates
	}

	for fingerprint, reportID := range state.Dedup {
		if !validFingerprint(fingerprint) {
			return ErrBadSnapshot
		}
		item, exists := reports[reportID]
		if !exists || item.Fingerprint != fingerprint || item.Report.Segment != state.Segment {
			return ErrBadSnapshot
		}
	}
	for reportID, item := range reports {
		if item.Report.Segment == state.Segment && state.Dedup[item.Fingerprint] != reportID {
			return ErrBadSnapshot
		}
	}

	for segmentID, segment := range segments {
		stamp := segment.Stamp
		if stamp.Retired {
			if stamp.Reports != 0 || stamp.Duplicates != 0 {
				return ErrBadSnapshot
			}
			continue
		}
		if stamp.Reports != reportCountBySegment[segmentID] ||
			stamp.Duplicates != duplicateCountBySegment[segmentID] {
			return ErrBadSnapshot
		}
	}

	suppressed := make(map[string]struct{}, len(state.Suppressed))
	for _, fingerprint := range state.Suppressed {
		if !validFingerprint(fingerprint) {
			return ErrBadSnapshot
		}
		if _, exists := suppressed[fingerprint]; exists {
			return ErrBadSnapshot
		}
		suppressed[fingerprint] = struct{}{}
	}

	if state.Stats.Live != len(state.Reports) ||
		state.Stats.Capacity != state.Config.Capacity ||
		state.Stats.Segments != len(state.Segments) ||
		state.Stats.Segment != state.Segment {
		return ErrBadSnapshot
	}
	if state.Stats.Accepted != state.Sequence {
		return ErrBadSnapshot
	}
	expectedLive := uint64(len(state.Reports)) + state.Stats.Evicted + state.Stats.Retired
	if state.Stats.Accepted != expectedLive {
		return ErrBadSnapshot
	}
	if state.Stats.Rotations != state.Segment-1 {
		return ErrBadSnapshot
	}
	return nil
}

func (l *AbuseReportLedger) replaceSnapshotLocked(state *snapshotData, countRestore bool) {
	reports := make(map[string]*reportEntry, len(state.Reports))
	for _, item := range state.Reports {
		report := item.Report
		reports[report.ID] = &reportEntry{
			report:      report,
			fingerprint: item.Fingerprint,
		}
	}

	dedup := make(map[string]string, len(state.Dedup))
	for fingerprint, reportID := range state.Dedup {
		dedup[fingerprint] = reportID
	}

	segments := make([]*segmentBucket, 0, len(state.Segments))
	for _, item := range state.Segments {
		segments = append(segments, &segmentBucket{
			stamp:   item.Stamp,
			pending: item.Pending,
		})
	}

	suppressed := make(map[string]struct{}, len(state.Suppressed))
	for _, fingerprint := range state.Suppressed {
		suppressed[fingerprint] = struct{}{}
	}

	stats := state.Stats
	if countRestore {
		stats.Restores++
	}

	l.cfg = state.Config
	l.segment = state.Segment
	l.sequence = state.Sequence
	l.reports = reports
	l.dedup = dedup
	l.segments = segments
	l.suppressed = suppressed
	l.stats = stats
	l.closedHeap = rebuildClosedHeapLocked(reports)
}
