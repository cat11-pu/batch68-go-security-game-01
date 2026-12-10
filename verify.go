package task

import "fmt"

func (l *AbuseReportLedger) verifyLocked() error {
	if err := validateAbuseConfig(l.cfg); err != nil {
		return fmt.Errorf("%w: effective configuration", ErrInconsistent)
	}
	if l.segment == 0 || len(l.segments) == 0 {
		return fmt.Errorf("%w: missing current window", ErrInconsistent)
	}

	segmentByID := make(map[uint64]*segmentBucket, len(l.segments))
	currentCount := 0
	for index, bucket := range l.segments {
		if bucket == nil {
			return fmt.Errorf("%w: nil window bucket", ErrInconsistent)
		}
		segmentID := bucket.stamp.Segment
		if segmentID == 0 {
			return fmt.Errorf("%w: zero window id", ErrInconsistent)
		}
		if index > 0 && segmentID <= l.segments[index-1].stamp.Segment {
			return fmt.Errorf("%w: window order", ErrInconsistent)
		}
		if _, exists := segmentByID[segmentID]; exists {
			return fmt.Errorf("%w: duplicate window", ErrInconsistent)
		}
		segmentByID[segmentID] = bucket
		if bucket.stamp.Current {
			currentCount++
			if segmentID != l.segment {
				return fmt.Errorf("%w: current window pointer", ErrInconsistent)
			}
		}
		if bucket.pending < 0 {
			return fmt.Errorf("%w: negative pending entries", ErrInconsistent)
		}
		if bucket.stamp.Retired && bucket.stamp.Current {
			return fmt.Errorf("%w: retired current window", ErrInconsistent)
		}
	}
	if currentCount != 1 {
		return fmt.Errorf("%w: expected one current window", ErrInconsistent)
	}
	lastBucket := l.segments[len(l.segments)-1]
	if lastBucket.stamp.Segment != l.segment || !lastBucket.stamp.Current {
		return fmt.Errorf("%w: current window is not newest", ErrInconsistent)
	}

	sequences := make(map[uint64]struct{}, len(l.reports))
	reportCountBySegment := make(map[uint64]int)
	duplicateCountBySegment := make(map[uint64]int)
	for reportID, entry := range l.reports {
		if entry == nil {
			return fmt.Errorf("%w: nil report entry", ErrInconsistent)
		}
		report := entry.report
		if report.ID != reportID {
			return fmt.Errorf("%w: report table key mismatch", ErrInconsistent)
		}
		if !validReportID(reportID) ||
			!validTarget(report.Target) ||
			!validFingerprint(entry.fingerprint) {
			return fmt.Errorf("%w: invalid tracked report", ErrInconsistent)
		}
		if report.Sequence == 0 || report.Sequence > l.sequence {
			return fmt.Errorf("%w: report sequence range", ErrInconsistent)
		}
		if _, exists := sequences[report.Sequence]; exists {
			return fmt.Errorf("%w: duplicate acceptance sequence", ErrInconsistent)
		}
		sequences[report.Sequence] = struct{}{}
		if _, exists := segmentByID[report.Segment]; !exists {
			return fmt.Errorf("%w: report missing window", ErrInconsistent)
		}
		if report.Status != StatusOpen && report.Status != StatusTriaged && report.Status != StatusClosed {
			return fmt.Errorf("%w: invalid report status", ErrInconsistent)
		}
		if report.Duplicates < 0 {
			return fmt.Errorf("%w: negative duplicate count", ErrInconsistent)
		}
		reportCountBySegment[report.Segment]++
		duplicateCountBySegment[report.Segment] += report.Duplicates
	}

	for fingerprint, reportID := range l.dedup {
		if !validFingerprint(fingerprint) {
			return fmt.Errorf("%w: invalid dedup fingerprint", ErrInconsistent)
		}
		entry, exists := l.reports[reportID]
		if !exists {
			return fmt.Errorf("%w: dedup points to missing report", ErrInconsistent)
		}
		if entry.fingerprint != fingerprint || entry.report.Segment != l.segment {
			return fmt.Errorf("%w: stale dedup entry", ErrInconsistent)
		}
	}
	for reportID, entry := range l.reports {
		if entry.report.Segment != l.segment {
			continue
		}
		if l.dedup[entry.fingerprint] != reportID {
			return fmt.Errorf("%w: current report missing dedup entry", ErrInconsistent)
		}
	}

	for segmentID, bucket := range segmentByID {
		stamp := bucket.stamp
		if stamp.Retired {
			if stamp.Reports != 0 || stamp.Duplicates != 0 {
				return fmt.Errorf("%w: retired shell counts", ErrInconsistent)
			}
			continue
		}
		if stamp.Reports != reportCountBySegment[segmentID] ||
			stamp.Duplicates != duplicateCountBySegment[segmentID] {
			return fmt.Errorf("%w: window accounting mismatch", ErrInconsistent)
		}
	}

	for fingerprint := range l.suppressed {
		if !validFingerprint(fingerprint) {
			return fmt.Errorf("%w: invalid suppressed fingerprint", ErrInconsistent)
		}
	}

	if l.stats.Accepted != l.sequence {
		return fmt.Errorf("%w: acceptance sequence counters", ErrInconsistent)
	}
	accounted := uint64(len(l.reports)) + l.stats.Evicted + l.stats.Retired
	if l.stats.Accepted != accounted {
		return fmt.Errorf("%w: acceptance accounting", ErrInconsistent)
	}
	if l.stats.Rotations != l.segment-1 {
		return fmt.Errorf("%w: rotation accounting", ErrInconsistent)
	}
	return nil
}
