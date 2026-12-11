// Package task implements a disk readahead window that leases pages ahead of
// a reader cursor and accounts which of those pages stay resident.
package task

import (
	"errors"
	"sync"
)

// Errors reported by the residency ledger.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrReaderExists    = errors.New("reader already attached")
	ErrReaderUnknown   = errors.New("reader is not attached")
	ErrReaderDetached  = errors.New("reader is detached")
	ErrReaderCap       = errors.New("reader capacity exhausted")
	ErrLeaseOverlap    = errors.New("lease overlaps an active lease")
	ErrLeaseCap        = errors.New("lease page count exceeds the limit")
	ErrLeaseCredit     = errors.New("lease credit is exhausted")
	ErrLeaseMissing    = errors.New("lease not found")
	ErrLeaseExpired    = errors.New("lease has expired")
	ErrLeaseSettled    = errors.New("lease is already settled")
	ErrResidentCap     = errors.New("resident page budget exhausted")
	ErrPageResident    = errors.New("page is already resident")
	ErrPageNotResident = errors.New("page is not resident")
	ErrPagePinned      = errors.New("page is pinned")
	ErrPageNotPinned   = errors.New("page is not pinned")
	ErrBadLedger       = errors.New("malformed ledger payload")
)

// Reader phases kept by the ledger.
const (
	PhaseIdle      = "idle"
	PhaseWarming   = "warming"
	PhaseStreaming = "streaming"
	PhaseCooling   = "cooling"
	PhaseDetached  = "detached"
)

// Lease states kept by the ledger.
const (
	LeaseGranted = "granted"
	LeaseSettled = "settled"
	LeaseExpired = "expired"
)

// Page states kept by the ledger.
const (
	PageResident = "resident"
	PageDropped  = "dropped"
)

// Cursor directions reported for one advance.
const (
	DirNone    = "none"
	DirForward = "forward"
	DirRewind  = "rewind"
	DirJump    = "jump"
)

// ResidencyLimits bounds one residency ledger. MinAheadPages and MaxAheadPages
// bound the window a reader may lease, MaxLeasePages bounds one lease, and
// MaxResident bounds the pages that may stay resident across all readers.
type ResidencyLimits struct {
	MaxReaders    int
	MaxResident   int
	MinAheadPages int
	MaxAheadPages int
	MaxLeasePages int
	PageBytes     int64
}

// ReaderView is the externally visible state of one reader. Credit is the
// number of lease pages still available to the reader and Pinned counts the
// resident pages that survive a trim.
type ReaderView struct {
	ReaderID  string
	Phase     string
	Epoch     uint64
	Cursor    int64
	Ahead     int
	Credit    int
	Direction string
	Pinned    int
	Resident  int
	Leases    int
}

// WindowPlan is the readahead a reader may lease next. Reused counts the pages
// inside the window that are already resident and Compared counts the page
// records inspected while building the plan.
type WindowPlan struct {
	ReaderID  string
	Epoch     uint64
	Phase     string
	Direction string
	FromPage  int64
	ToPage    int64
	Ahead     int
	Credit    int
	Reused    int
	Compared  int
}

// LeaseView is one window lease. Its pages start at StartPage and span Pages
// consecutive pages.
type LeaseView struct {
	LeaseID   string
	ReaderID  string
	Epoch     uint64
	StartPage int64
	Pages     int
	State     string
}

// PageView is one tracked page. Pins counts the readers that pinned the page
// and survives a trim.
type PageView struct {
	ReaderID string
	PageNo   int64
	LeaseID  string
	Epoch    uint64
	State    string
	Pins     int
}

// ResidencyStats counts the activity of one ledger.
type ResidencyStats struct {
	Readers  int
	Attached int64
	Detached int64
	Advances int64
	Leases   int64
	Settled  int64
	Expired  int64
	Admits   int64
	Drops    int64
	Pins     int64
	Trims    int64
	Rejected int64
}

// WindowResidencyLedger tracks reader phases, window leases and the pages that
// stay resident for each reader.
type WindowResidencyLedger struct {
	limits    ResidencyLimits
	mu        sync.Mutex
	seq       uint64
	nextLease uint64
	readers   map[string]*readerEntry
	detached  map[string]*readerEntry
	leases    map[string]*leaseEntry
	resident  int
	stats     ResidencyStats
}

// readerEntry is one reader and the state that is not part of its public view.
type readerEntry struct {
	view   ReaderView
	active []*leaseEntry
	pages  []*pageEntry
}

// pageEntry is one tracked page.
type pageEntry struct {
	view PageView
}

// leaseEntry is one window lease.
type leaseEntry struct {
	view LeaseView
}

// NewWindowResidencyLedger builds an empty ledger with the given limits.
func NewWindowResidencyLedger(limits ResidencyLimits) *WindowResidencyLedger {
	return &WindowResidencyLedger{
		limits:    limits,
		seq:       1,
		nextLease: 1,
		readers:   make(map[string]*readerEntry),
		detached:  make(map[string]*readerEntry),
		leases:    make(map[string]*leaseEntry),
	}
}

// ApplyLimits replaces the limits of the ledger. Invalid limits are rejected
// and leave the previous limits in place.
func (l *WindowResidencyLedger) ApplyLimits(limits ResidencyLimits) error {
	if !validResidencyLimits(limits) {
		return ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.limits = limits
	return nil
}

// Limits returns the limits the ledger was built with.
func (l *WindowResidencyLedger) Limits() ResidencyLimits {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.limits
}

// validResidencyLimits reports whether the limits are usable.
func validResidencyLimits(limits ResidencyLimits) bool {
	return limits.MaxReaders > 0 &&
		limits.MaxResident > 0 &&
		limits.MinAheadPages > 0 &&
		limits.MaxAheadPages > limits.MinAheadPages &&
		limits.MaxLeasePages > 0 &&
		limits.MaxLeasePages <= limits.MaxAheadPages &&
		limits.PageBytes > 0
}

// pageIndex returns the index of pageNo in the reader's sorted page slice, or
// the insertion point (with ok == false) when the page is not tracked.
func (r *readerEntry) pageIndex(pageNo int64) (int, bool) {
	pages := r.pages
	lo, hi := 0, len(pages)
	for lo < hi {
		mid := lo + (hi-lo)/2
		switch {
		case pages[mid].view.PageNo < pageNo:
			lo = mid + 1
		case pages[mid].view.PageNo > pageNo:
			hi = mid
		default:
			return mid, true
		}
	}
	return lo, false
}

// lookupPage returns the tracked page entry for pageNo.
func (r *readerEntry) lookupPage(pageNo int64) (*pageEntry, bool) {
	if idx, ok := r.pageIndex(pageNo); ok {
		return r.pages[idx], true
	}
	return nil, false
}

// insertPage keeps the reader pages sorted by page number.
func (r *readerEntry) insertPage(entry *pageEntry) {
	idx, ok := r.pageIndex(entry.view.PageNo)
	if ok {
		r.pages[idx] = entry
		return
	}
	r.pages = append(r.pages, nil)
	copy(r.pages[idx+1:], r.pages[idx:])
	r.pages[idx] = entry
}

// removePage drops one page while keeping the slice sorted.
func (r *readerEntry) removePage(pageNo int64) bool {
	idx, ok := r.pageIndex(pageNo)
	if !ok {
		return false
	}
	copy(r.pages[idx:], r.pages[idx+1:])
	r.pages[len(r.pages)-1] = nil
	r.pages = r.pages[:len(r.pages)-1]
	return true
}

// overlapsActive reports whether [startPage, startPage+pages) overlaps an
// active lease of the reader. Active leases are kept in page order.
func (r *readerEntry) overlapsActive(startPage int64, pages int) bool {
	endPage := startPage + int64(pages)
	for _, lease := range r.active {
		leaseEnd := lease.view.StartPage + int64(lease.view.Pages)
		if lease.view.StartPage >= endPage {
			return false
		}
		if startPage < leaseEnd {
			return true
		}
	}
	return false
}

// reject records a rejected operation.
func (l *WindowResidencyLedger) reject() {
	l.stats.Rejected++
}

// classifyDirection maps a cursor move to a direction. A move to the page
// directly after the cursor is forward, a move to an earlier page is rewind
// and any other move is a jump.
func classifyDirection(cursor, pageNo int64) string {
	switch {
	case pageNo == cursor+1:
		return DirForward
	case pageNo < cursor:
		return DirRewind
	default:
		return DirJump
	}
}
