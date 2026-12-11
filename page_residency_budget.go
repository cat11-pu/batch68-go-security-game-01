package task

import (
	"encoding/json"
	"sort"
)

// AdmitPage makes one page resident for a reader without a lease. Resident
// pages are charged against the shared page budget.
func (l *WindowResidencyLedger) AdmitPage(readerID string, pageNo int64) (PageView, error) {
	if pageNo < 0 {
		l.mu.Lock()
		l.reject()
		l.mu.Unlock()
		return PageView{}, ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	reader, ok := l.readers[readerID]
	if !ok {
		if _, isDetached := l.detached[readerID]; isDetached {
			l.reject()
			return PageView{}, ErrReaderDetached
		}
		l.reject()
		return PageView{}, ErrReaderUnknown
	}
	if entry, exists := reader.lookupPage(pageNo); exists && entry.view.State == PageResident {
		l.reject()
		return PageView{}, ErrPageResident
	}
	if l.resident >= l.limits.MaxResident {
		l.reject()
		return PageView{}, ErrResidentCap
	}

	entry := &pageEntry{
		view: PageView{
			ReaderID: readerID,
			PageNo:   pageNo,
			Epoch:    reader.view.Epoch,
			State:    PageResident,
		},
	}
	reader.insertPage(entry)
	l.resident++
	reader.view.Resident++
	l.stats.Admits++
	return entry.view, nil
}

// ReleasePage drops one resident page. A pinned page cannot be released.
func (l *WindowResidencyLedger) ReleasePage(readerID string, pageNo int64) (PageView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	reader, ok := l.readers[readerID]
	if !ok {
		if _, isDetached := l.detached[readerID]; isDetached {
			l.reject()
			return PageView{}, ErrReaderDetached
		}
		l.reject()
		return PageView{}, ErrReaderUnknown
	}
	entry, exists := reader.lookupPage(pageNo)
	if !exists {
		l.reject()
		return PageView{}, ErrPageNotResident
	}
	if entry.view.Pins > 0 {
		l.reject()
		return PageView{}, ErrPagePinned
	}
	view := entry.view
	if entry.view.State == PageResident {
		view.State = PageDropped
		l.resident--
		reader.view.Resident--
		l.stats.Drops++
	}
	reader.removePage(pageNo)
	return view, nil
}

// PinPage pins one resident page so that a trim keeps it resident.
func (l *WindowResidencyLedger) PinPage(readerID string, pageNo int64) (PageView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	reader, ok := l.readers[readerID]
	if !ok {
		if _, isDetached := l.detached[readerID]; isDetached {
			l.reject()
			return PageView{}, ErrReaderDetached
		}
		l.reject()
		return PageView{}, ErrReaderUnknown
	}
	entry, exists := reader.lookupPage(pageNo)
	if !exists || entry.view.State != PageResident {
		l.reject()
		return PageView{}, ErrPageNotResident
	}
	entry.view.Pins++
	reader.view.Pinned++
	l.stats.Pins++
	return entry.view, nil
}

// UnpinPage removes one pin from a resident page.
func (l *WindowResidencyLedger) UnpinPage(readerID string, pageNo int64) (PageView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	reader, ok := l.readers[readerID]
	if !ok {
		if _, isDetached := l.detached[readerID]; isDetached {
			l.reject()
			return PageView{}, ErrReaderDetached
		}
		l.reject()
		return PageView{}, ErrReaderUnknown
	}
	entry, exists := reader.lookupPage(pageNo)
	if !exists || entry.view.State != PageResident {
		l.reject()
		return PageView{}, ErrPageNotResident
	}
	if entry.view.Pins == 0 {
		l.reject()
		return PageView{}, ErrPageNotPinned
	}
	entry.view.Pins--
	reader.view.Pinned--
	return entry.view, nil
}

// PageOf returns one tracked page of a reader.
func (l *WindowResidencyLedger) PageOf(readerID string, pageNo int64) (PageView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	reader, ok := l.readers[readerID]
	if !ok {
		return PageView{}, false
	}
	entry, exists := reader.lookupPage(pageNo)
	if !exists {
		return PageView{}, false
	}
	return entry.view, true
}

// PagesOf lists the resident pages of one reader in page order.
func (l *WindowResidencyLedger) PagesOf(readerID string) []PageView {
	l.mu.Lock()
	defer l.mu.Unlock()
	reader, ok := l.readers[readerID]
	if !ok {
		return nil
	}
	views := make([]PageView, 0, len(reader.pages))
	for _, entry := range reader.pages {
		if entry.view.State == PageResident {
			views = append(views, entry.view)
		}
	}
	return views
}

// ResidentCount reports how many pages are resident across all readers.
func (l *WindowResidencyLedger) ResidentCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.resident
}

// ResidentBytes reports the bytes held by resident pages.
func (l *WindowResidencyLedger) ResidentBytes() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return int64(l.resident) * l.limits.PageBytes
}

// Stats reports the counters of the ledger.
func (l *WindowResidencyLedger) Stats() ResidencyStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats
}

// ExportLedger seals readers, leases, pages and counters into an opaque
// payload.
func (l *WindowResidencyLedger) ExportLedger() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	snap := ledgerSnapshot{
		Limits:    l.limits,
		Seq:       l.seq,
		NextLease: l.nextLease,
		Stats:     l.stats,
	}
	readerIDs := make([]string, 0, len(l.readers))
	for id := range l.readers {
		readerIDs = append(readerIDs, id)
	}
	sort.Strings(readerIDs)
	for _, id := range readerIDs {
		reader := l.readers[id]
		snap.Readers = append(snap.Readers, reader.view)
		for _, entry := range reader.pages {
			snap.Pages = append(snap.Pages, entry.view)
		}
	}
	leaseIDs := make([]string, 0, len(l.leases))
	for id := range l.leases {
		leaseIDs = append(leaseIDs, id)
	}
	sort.Strings(leaseIDs)
	for _, id := range leaseIDs {
		snap.Leases = append(snap.Leases, l.leases[id].view)
	}
	return marshalLedgerSnapshot(snap)
}

// LoadLedger replaces the whole ledger with a payload after validating it. A
// malformed payload leaves the ledger untouched.
func (l *WindowResidencyLedger) LoadLedger(data []byte) error {
	if len(data) == 0 {
		l.mu.Lock()
		l.reject()
		l.mu.Unlock()
		return ErrBadLedger
	}
	var snap ledgerSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		l.mu.Lock()
		l.reject()
		l.mu.Unlock()
		return ErrBadLedger
	}
	if err := validateSnapshot(snap); err != nil {
		l.mu.Lock()
		l.reject()
		l.mu.Unlock()
		return err
	}

	readers := make(map[string]*readerEntry, len(snap.Readers))
	leases := make(map[string]*leaseEntry, len(snap.Leases))
	resident := 0
	for _, view := range snap.Readers {
		if _, dup := readers[view.ReaderID]; dup {
			return l.rejectBadLedger()
		}
		view.Resident = 0
		view.Pinned = 0
		view.Leases = 0
		readers[view.ReaderID] = &readerEntry{view: view}
	}
	for _, view := range snap.Leases {
		reader, ok := readers[view.ReaderID]
		if !ok {
			return l.rejectBadLedger()
		}
		if _, dup := leases[view.LeaseID]; dup {
			return l.rejectBadLedger()
		}
		lease := &leaseEntry{view: view}
		leases[view.LeaseID] = lease
		if view.State == LeaseGranted {
			if view.Epoch != reader.view.Epoch {
				return l.rejectBadLedger()
			}
			reader.active = append(reader.active, lease)
			reader.view.Leases++
		}
	}
	for _, view := range snap.Pages {
		reader, ok := readers[view.ReaderID]
		if !ok {
			return l.rejectBadLedger()
		}
		entry := &pageEntry{view: view}
		reader.insertPage(entry)
		switch view.State {
		case PageResident:
			resident++
			reader.view.Resident++
			if view.Pins > 0 {
				reader.view.Pinned += view.Pins
			}
		case PageDropped:
		default:
			return l.rejectBadLedger()
		}
	}
	for _, reader := range readers {
		view := reader.view
		if view.Resident != countResident(reader) || view.Pinned != countPins(reader) {
			return l.rejectBadLedger()
		}
		if view.Leases < 0 || view.Pinned < 0 || view.Resident < 0 {
			return l.rejectBadLedger()
		}
		if view.Credit < 0 || view.Credit > snap.Limits.MaxLeasePages {
			return l.rejectBadLedger()
		}
	}
	if int64(resident) != snap.Stats.Admits-snap.Stats.Drops || resident > snap.Limits.MaxResident {
		return l.rejectBadLedger()
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.limits = snap.Limits
	l.seq = snap.Seq
	l.nextLease = snap.NextLease
	l.readers = readers
	l.detached = make(map[string]*readerEntry)
	l.leases = leases
	l.resident = resident
	l.stats = snap.Stats
	return nil
}

// rejectBadLedger accounts for a rejected load and returns the ledger error.
func (l *WindowResidencyLedger) rejectBadLedger() error {
	l.mu.Lock()
	l.reject()
	l.mu.Unlock()
	return ErrBadLedger
}

// validateSnapshot checks the structural invariants of a decoded payload.
func validateSnapshot(snap ledgerSnapshot) error {
	if !validResidencyLimits(snap.Limits) {
		return ErrBadLedger
	}
	if snap.Seq == 0 || snap.NextLease == 0 {
		return ErrBadLedger
	}
	if len(snap.Readers) > snap.Limits.MaxReaders {
		return ErrBadLedger
	}
	knownReaders := make(map[string]bool, len(snap.Readers))
	for _, reader := range snap.Readers {
		if reader.ReaderID == "" || reader.Epoch == 0 {
			return ErrBadLedger
		}
		if knownReaders[reader.ReaderID] {
			return ErrBadLedger
		}
		knownReaders[reader.ReaderID] = true
	}
	knownLeases := make(map[string]bool, len(snap.Leases))
	for _, lease := range snap.Leases {
		if lease.LeaseID == "" || lease.Pages <= 0 || lease.StartPage < 0 {
			return ErrBadLedger
		}
		if !knownReaders[lease.ReaderID] || knownLeases[lease.LeaseID] {
			return ErrBadLedger
		}
		knownLeases[lease.LeaseID] = true
		switch lease.State {
		case LeaseGranted, LeaseSettled, LeaseExpired:
		default:
			return ErrBadLedger
		}
	}
	seenPages := make(map[pageKey]bool)
	for _, page := range snap.Pages {
		if page.PageNo < 0 || !knownReaders[page.ReaderID] || page.Pins < 0 {
			return ErrBadLedger
		}
		key := pageKey{reader: page.ReaderID, page: page.PageNo}
		if seenPages[key] {
			return ErrBadLedger
		}
		seenPages[key] = true
	}
	return nil
}

// countResident counts the resident pages of one reader.
func countResident(reader *readerEntry) int {
	total := 0
	for _, entry := range reader.pages {
		if entry.view.State == PageResident {
			total++
		}
	}
	return total
}

// countPins counts the pins held across the resident pages of one reader.
func countPins(reader *readerEntry) int {
	total := 0
	for _, entry := range reader.pages {
		if entry.view.State == PageResident {
			total += entry.view.Pins
		}
	}
	return total
}

// pageKey identifies one page of one reader inside a snapshot.
type pageKey struct {
	reader string
	page   int64
}

// ledgerSnapshot is the internal form sealed inside the opaque payload. It
// carries the reader epochs, lease states, pinned pages and counters so a
// restored ledger resumes at the same accounting point.
type ledgerSnapshot struct {
	Limits    ResidencyLimits
	Seq       uint64
	NextLease uint64
	Readers   []ReaderView
	Leases    []LeaseView
	Pages     []PageView
	Stats     ResidencyStats
}

// marshalLedgerSnapshot encodes the payload that ExportLedger seals.
func marshalLedgerSnapshot(snap ledgerSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}
