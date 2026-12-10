package task

import (
	"unicode"
)

func validLowerHex(value string, minLength, maxLength int) bool {
	if len(value) < minLength || len(value) > maxLength {
		return false
	}
	for index := 0; index < len(value); index++ {
		char := value[index]
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}

func validReportID(value string) bool {
	return validLowerHex(value, MinReportIDLength, MaxReportIDLength)
}

func validFingerprint(value string) bool {
	return validLowerHex(value, MinFingerprintLength, MaxFingerprintLength)
}

func validTarget(value string) bool {
	if len(value) < MinTargetLength || len(value) > MaxTargetLength {
		return false
	}
	for _, char := range value {
		if unicode.IsControl(char) {
			return false
		}
	}
	return true
}

func validateSubmissionShape(item Submission) error {
	if !validReportID(item.ID) {
		return ErrInvalidReport
	}
	if !validTarget(item.Target) {
		return ErrInvalidTarget
	}
	if !validFingerprint(item.Fingerprint) {
		return ErrInvalidFingerprint
	}
	return nil
}

func (l *AbuseReportLedger) configure(cfg Config) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := validateAbuseConfig(cfg); err != nil {
		return err
	}
	if cfg.Capacity < len(l.reports) {
		return ErrCapacityBelowUsage
	}
	l.cfg = cfg
	return nil
}

func (l *AbuseReportLedger) submit(item Submission) (SubmissionResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.submitLocked(item)
}

func (l *AbuseReportLedger) submitLocked(item Submission) (SubmissionResult, error) {
	if !validReportID(item.ID) {
		l.stats.Invalid++
		return SubmissionResult{}, ErrInvalidReport
	}
	if !validTarget(item.Target) {
		l.stats.Invalid++
		return SubmissionResult{}, ErrInvalidTarget
	}
	if !validFingerprint(item.Fingerprint) {
		l.stats.Invalid++
		return SubmissionResult{}, ErrInvalidFingerprint
	}

	l.stats.Lookups++
	canonicalID, indexHit := l.dedup[item.Fingerprint]

	if _, suppressed := l.suppressed[item.Fingerprint]; suppressed {
		l.stats.Suppressed++
		return SubmissionResult{}, ErrFingerprintSuppressed
	}

	if existing, bound := l.reports[item.ID]; bound && existing.fingerprint != item.Fingerprint {
		l.stats.Conflicts++
		return SubmissionResult{}, ErrReportIDConflict
	}

	if indexHit {
		canonical := l.reports[canonicalID]
		if canonical == nil ||
			canonical.fingerprint != item.Fingerprint ||
			canonical.report.Segment != l.segment {
			return SubmissionResult{}, ErrInconsistent
		}
		return l.foldLocked(canonical, item.Now), nil
	}

	if _, bound := l.reports[item.ID]; bound {
		return SubmissionResult{}, ErrReportIDConflict
	}

	if len(l.reports) >= l.cfg.Capacity {
		evicted, err := l.popOldestClosedLocked()
		if err != nil {
			return SubmissionResult{}, err
		}
		l.removeReportLocked(evicted, true)
	}

	return l.createLocked(item), nil
}

func (l *AbuseReportLedger) foldLocked(canonical *reportEntry, now int64) SubmissionResult {
	canonical.report.Duplicates++
	canonical.report.UpdatedAt = now
	l.currentSegmentBucketLocked().stamp.Duplicates++
	l.stats.Duplicates++
	return SubmissionResult{
		Report:     canonical.report,
		Duplicate:  true,
		Duplicates: canonical.report.Duplicates,
	}
}

func (l *AbuseReportLedger) createLocked(item Submission) SubmissionResult {
	sequence := l.sequence + 1
	report := Report{
		ID:        item.ID,
		Target:    item.Target,
		Segment:   l.segment,
		Sequence:  sequence,
		Status:    StatusOpen,
		CreatedAt: item.Now,
		UpdatedAt: item.Now,
	}
	entry := &reportEntry{report: report, fingerprint: item.Fingerprint}
	l.reports[item.ID] = entry
	l.dedup[item.Fingerprint] = item.ID
	l.sequence = sequence
	l.stats.Accepted++
	l.currentSegmentBucketLocked().stamp.Reports++
	return SubmissionResult{Report: report}
}

func (l *AbuseReportLedger) removeReportLocked(entry *reportEntry, countEviction bool) {
	reportID := entry.report.ID
	delete(l.reports, reportID)
	if l.dedup[entry.fingerprint] == reportID {
		delete(l.dedup, entry.fingerprint)
	}
	if bucket := l.segmentBucketLocked(entry.report.Segment); bucket != nil && !bucket.stamp.Retired {
		bucket.stamp.Reports--
		bucket.stamp.Duplicates -= entry.report.Duplicates
	}
	if countEviction {
		l.stats.Evicted++
	}
}

func (l *AbuseReportLedger) currentSegmentBucketLocked() *segmentBucket {
	return l.segments[len(l.segments)-1]
}

func (l *AbuseReportLedger) segmentBucketLocked(segment uint64) *segmentBucket {
	for _, bucket := range l.segments {
		if bucket.stamp.Segment == segment {
			return bucket
		}
	}
	return nil
}

func (l *AbuseReportLedger) submitBatch(items []Submission) (BatchResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	result := BatchResult{Segment: l.segment}
	if len(items) == 0 {
		return result, nil
	}
	for _, item := range items {
		if err := validateSubmissionShape(item); err != nil {
			return BatchResult{}, err
		}
	}

	backup, err := l.snapshotLocked()
	if err != nil {
		return BatchResult{}, err
	}
	evictedBefore := l.stats.Evicted

	for _, item := range items {
		submission, err := l.submitLocked(item)
		if err != nil {
			if restoreErr := l.restoreSnapshotBytesLocked(backup, false); restoreErr != nil {
				return BatchResult{}, restoreErr
			}
			return BatchResult{}, err
		}
		if submission.Duplicate {
			result.Duplicates++
		} else {
			result.Applied++
		}
	}

	result.Evicted = int(l.stats.Evicted - evictedBefore)
	result.Segment = l.segment
	return result, nil
}

func (l *AbuseReportLedger) report(id string) (Report, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validReportID(id) {
		return Report{}, ErrInvalidReport
	}
	entry, ok := l.reports[id]
	if !ok {
		return Report{}, ErrReportUnknown
	}
	return entry.report, nil
}

func (l *AbuseReportLedger) status(id string) (Status, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validReportID(id) {
		return StatusOpen, ErrInvalidReport
	}
	entry, ok := l.reports[id]
	if !ok {
		return StatusOpen, ErrReportUnknown
	}
	return entry.report.Status, nil
}

func (l *AbuseReportLedger) triage(id string) (Report, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, err := l.lookupReportForTransitionLocked(id)
	if err != nil {
		return Report{}, err
	}
	if entry.report.Status != StatusOpen {
		return Report{}, ErrBadTransition
	}
	entry.report.Status = StatusTriaged
	l.stats.Triaged++
	return entry.report, nil
}

func (l *AbuseReportLedger) closeReport(id string) (Report, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, err := l.lookupReportForTransitionLocked(id)
	if err != nil {
		return Report{}, err
	}
	if entry.report.Status != StatusTriaged {
		return Report{}, ErrBadTransition
	}
	entry.report.Status = StatusClosed
	l.stats.Closed++
	l.pushClosedCandidateLocked(entry)
	return entry.report, nil
}

func (l *AbuseReportLedger) reopen(id string) (Report, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, err := l.lookupReportForTransitionLocked(id)
	if err != nil {
		return Report{}, err
	}
	if entry.report.Status != StatusClosed {
		return Report{}, ErrBadTransition
	}
	entry.report.Status = StatusOpen
	l.stats.Reopened++
	return entry.report, nil
}

func (l *AbuseReportLedger) lookupReportForTransitionLocked(id string) (*reportEntry, error) {
	if !validReportID(id) {
		return nil, ErrInvalidReport
	}
	entry, ok := l.reports[id]
	if !ok {
		return nil, ErrReportUnknown
	}
	return entry, nil
}

func (l *AbuseReportLedger) suppress(fingerprint string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validFingerprint(fingerprint) {
		return 0, ErrInvalidFingerprint
	}
	count := 0
	for _, entry := range l.reports {
		if entry.fingerprint == fingerprint {
			count++
		}
	}
	l.suppressed[fingerprint] = struct{}{}
	return count, nil
}

func (l *AbuseReportLedger) unsuppress(fingerprint string) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validFingerprint(fingerprint) {
		return false, ErrInvalidFingerprint
	}
	_, suppressed := l.suppressed[fingerprint]
	delete(l.suppressed, fingerprint)
	return suppressed, nil
}

func (l *AbuseReportLedger) fingerprintReport(fingerprint string) (FingerprintStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validFingerprint(fingerprint) {
		return FingerprintStamp{}, ErrInvalidFingerprint
	}
	stamp := FingerprintStamp{Suppressed: l.isSuppressedLocked(fingerprint)}
	segments := make(map[uint64]struct{})
	for _, entry := range l.reports {
		if entry.fingerprint != fingerprint {
			continue
		}
		stamp.Reports++
		stamp.Duplicates += entry.report.Duplicates
		segments[entry.report.Segment] = struct{}{}
	}
	stamp.Segments = len(segments)
	return stamp, nil
}

func (l *AbuseReportLedger) isSuppressedLocked(fingerprint string) bool {
	_, ok := l.suppressed[fingerprint]
	return ok
}

func (l *AbuseReportLedger) rotateWindow() (SegmentStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	current := l.currentSegmentBucketLocked()
	current.stamp.Current = false

	l.segment++
	bucket := &segmentBucket{stamp: SegmentStamp{
		Segment: l.segment,
		Current: true,
	}}
	l.segments = append(l.segments, bucket)
	l.dedup = make(map[string]string)
	l.stats.Rotations++
	return bucket.stamp, nil
}

func (l *AbuseReportLedger) segmentReport(segment uint64) (SegmentStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	bucket := l.segmentBucketLocked(segment)
	if bucket == nil {
		return SegmentStamp{}, ErrSegmentUnknown
	}
	return bucket.stamp, nil
}

func (l *AbuseReportLedger) recentSegments(limit int) ([]SegmentStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if limit < 1 {
		return []SegmentStamp{}, nil
	}
	count := limit
	if count > len(l.segments) {
		count = len(l.segments)
	}
	stamps := make([]SegmentStamp, 0, count)
	for index := len(l.segments) - 1; index >= 0 && len(stamps) < limit; index-- {
		stamps = append(stamps, l.segments[index].stamp)
	}
	return stamps, nil
}

func (l *AbuseReportLedger) retireSegment(segment uint64) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	bucket := l.segmentBucketLocked(segment)
	if bucket == nil || bucket.stamp.Retired {
		return 0, ErrSegmentUnknown
	}
	if bucket.stamp.Current || segment == l.segment {
		return 0, ErrSegmentCurrent
	}

	removed := 0
	for _, entry := range l.reports {
		if entry.report.Segment == segment {
			l.removeReportLocked(entry, false)
			removed++
		}
	}
	bucket.stamp.Reports = 0
	bucket.stamp.Duplicates = 0
	bucket.stamp.Current = false
	bucket.stamp.Retired = true
	bucket.pending += removed
	l.stats.Retired += uint64(removed)
	return removed, nil
}

func (l *AbuseReportLedger) sweep() (SweepResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	budget := l.cfg.SweepBatch
	freed := 0
	for _, bucket := range l.segments {
		if !bucket.stamp.Retired || bucket.pending == 0 || budget == 0 {
			continue
		}
		taken := bucket.pending
		if taken > budget {
			taken = budget
		}
		bucket.pending -= taken
		freed += taken
		budget -= taken
	}

	dropped := 0
	for l.countRetiredSegmentsLocked() > l.cfg.RetainSegments {
		index := -1
		for candidate, bucket := range l.segments {
			if bucket.stamp.Retired && bucket.pending == 0 {
				index = candidate
				break
			}
		}
		if index == -1 {
			break
		}
		l.segments = append(l.segments[:index], l.segments[index+1:]...)
		dropped++
	}

	remaining := 0
	for _, bucket := range l.segments {
		if bucket.stamp.Retired {
			remaining += bucket.pending
		}
	}
	l.stats.Sweeps++
	return SweepResult{
		FreedReports:    freed,
		DroppedSegments: dropped,
		Remaining:       remaining,
		Live:            len(l.reports),
		Segment:         l.segment,
	}, nil
}

func (l *AbuseReportLedger) countRetiredSegmentsLocked() int {
	count := 0
	for _, bucket := range l.segments {
		if bucket.stamp.Retired {
			count++
		}
	}
	return count
}

func (l *AbuseReportLedger) targetReport(target string) (TargetStamp, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validTarget(target) {
		return TargetStamp{}, ErrInvalidTarget
	}
	return l.targetReportLocked(target), nil
}

func (l *AbuseReportLedger) targetReportLocked(target string) TargetStamp {
	stamp := TargetStamp{}
	for _, entry := range l.reports {
		report := entry.report
		if report.Target != target {
			continue
		}
		stamp.Reports++
		stamp.Duplicates += report.Duplicates
		switch report.Status {
		case StatusOpen:
			stamp.Open++
		case StatusClosed:
			stamp.Closed++
		}
		if stamp.FirstSeq == 0 || report.Sequence < stamp.FirstSeq {
			stamp.FirstSeq = report.Sequence
		}
		if report.Sequence > stamp.LastSeq {
			stamp.LastSeq = report.Sequence
		}
	}
	return stamp
}

func (l *AbuseReportLedger) verify() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.verifyLocked()
}
