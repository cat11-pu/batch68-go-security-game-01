package task

import "container/heap"

type closedCandidate struct {
	sequence uint64
	reportID string
}

type closedReportHeap []closedCandidate

func (h closedReportHeap) Len() int {
	return len(h)
}

func (h closedReportHeap) Less(i, j int) bool {
	return h[i].sequence < h[j].sequence
}

func (h closedReportHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
}

func (h *closedReportHeap) Push(value any) {
	*h = append(*h, value.(closedCandidate))
}

func (h *closedReportHeap) Pop() any {
	current := *h
	last := len(current) - 1
	candidate := current[last]
	*h = current[:last]
	return candidate
}

func (l *AbuseReportLedger) pushClosedCandidateLocked(entry *reportEntry) {
	heap.Push(&l.closedHeap, closedCandidate{
		sequence: entry.report.Sequence,
		reportID: entry.report.ID,
	})
}

func (l *AbuseReportLedger) popOldestClosedLocked() (*reportEntry, error) {
	for l.closedHeap.Len() > 0 {
		candidate := heap.Pop(&l.closedHeap).(closedCandidate)
		entry := l.reports[candidate.reportID]
		if entry == nil {
			continue
		}
		if entry.report.Sequence != candidate.sequence {
			continue
		}
		if entry.report.Status != StatusClosed {
			continue
		}
		return entry, nil
	}
	return nil, ErrCapacity
}

func rebuildClosedHeapLocked(reports map[string]*reportEntry) closedReportHeap {
	heapState := make(closedReportHeap, 0, len(reports))
	for _, entry := range reports {
		if entry.report.Status == StatusClosed {
			heapState = append(heapState, closedCandidate{
				sequence: entry.report.Sequence,
				reportID: entry.report.ID,
			})
		}
	}
	heap.Init(&heapState)
	return heapState
}
