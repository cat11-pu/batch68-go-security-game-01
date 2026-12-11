package task

// GrantLease reserves a run of pages immediately ahead of one reader cursor.
// The lease must fit the reader credit, the per-lease page limit and must not
// overlap another active lease of the same reader.
func (l *WindowResidencyLedger) GrantLease(readerID string, pages int) (LeaseView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	reader, ok := l.readers[readerID]
	if !ok {
		if _, isDetached := l.detached[readerID]; isDetached {
			l.reject()
			return LeaseView{}, ErrReaderDetached
		}
		l.reject()
		return LeaseView{}, ErrReaderUnknown
	}
	if pages <= 0 {
		l.reject()
		return LeaseView{}, ErrInvalidArgument
	}
	if pages > l.limits.MaxLeasePages {
		l.reject()
		return LeaseView{}, ErrLeaseCap
	}
	startPage := reader.view.Cursor + 1
	if pages > reader.view.Credit {
		l.reject()
		return LeaseView{}, ErrLeaseCredit
	}
	if reader.overlapsActive(startPage, pages) {
		l.reject()
		return LeaseView{}, ErrLeaseOverlap
	}

	leaseID := l.allocateLeaseID()
	lease := &leaseEntry{
		view: LeaseView{
			LeaseID:   leaseID,
			ReaderID:  readerID,
			Epoch:     reader.view.Epoch,
			StartPage: startPage,
			Pages:     pages,
			State:     LeaseGranted,
		},
	}
	l.leases[leaseID] = lease
	reader.active = append(reader.active, lease)
	reader.view.Credit -= pages
	reader.view.Leases++
	l.stats.Leases++
	return lease.view, nil
}

// SettleLease turns a granted lease into resident pages. A lease that was
// expired by a direction change or a trim settles no pages.
func (l *WindowResidencyLedger) SettleLease(leaseID string) (LeaseView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	lease, ok := l.leases[leaseID]
	if !ok {
		l.reject()
		return LeaseView{}, ErrLeaseMissing
	}
	switch lease.view.State {
	case LeaseSettled:
		l.reject()
		return LeaseView{}, ErrLeaseSettled
	case LeaseExpired:
		l.reject()
		return LeaseView{}, ErrLeaseExpired
	}

	reader, ok := l.readers[lease.view.ReaderID]
	if !ok || reader.view.Phase == PhaseDetached {
		lease.view.State = LeaseExpired
		l.stats.Expired++
		l.reject()
		return LeaseView{}, ErrLeaseExpired
	}
	if lease.view.Epoch != reader.view.Epoch {
		lease.view.State = LeaseExpired
		l.stats.Expired++
		l.reject()
		return LeaseView{}, ErrLeaseExpired
	}

	admissions := 0
	for offset := 0; offset < lease.view.Pages; offset++ {
		pageNo := lease.view.StartPage + int64(offset)
		if _, exists := reader.lookupPage(pageNo); exists {
			continue
		}
		if l.resident >= l.limits.MaxResident {
			l.reject()
			return LeaseView{}, ErrResidentCap
		}
		entry := &pageEntry{
			view: PageView{
				ReaderID: lease.view.ReaderID,
				PageNo:   pageNo,
				LeaseID:  leaseID,
				Epoch:    lease.view.Epoch,
				State:    PageResident,
			},
		}
		reader.insertPage(entry)
		l.resident++
		admissions++
	}

	lease.view.State = LeaseSettled
	reader.removeActiveLease(leaseID)
	reader.view.Leases--
	reader.view.Resident += admissions
	l.stats.Admits += int64(admissions)
	l.stats.Settled++
	if reader.view.Phase == PhaseIdle || reader.view.Phase == PhaseWarming {
		reader.view.Credit += lease.view.Pages
		if reader.view.Credit > l.limits.MaxLeasePages {
			reader.view.Credit = l.limits.MaxLeasePages
		}
	}
	return lease.view, nil
}

// LeaseOf returns the public view of one lease.
func (l *WindowResidencyLedger) LeaseOf(leaseID string) (LeaseView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	lease, ok := l.leases[leaseID]
	if !ok {
		return LeaseView{}, false
	}
	return lease.view, true
}

// allocateLeaseID mints the next process-unique lease identifier.
func (l *WindowResidencyLedger) allocateLeaseID() string {
	id := "lease-" + uintToString(l.nextLease)
	l.nextLease++
	return id
}

// removeActiveLease drops one settled lease from the reader's active set.
func (r *readerEntry) removeActiveLease(leaseID string) {
	for i, lease := range r.active {
		if lease.view.LeaseID == leaseID {
			copy(r.active[i:], r.active[i+1:])
			r.active[len(r.active)-1] = nil
			r.active = r.active[:len(r.active)-1]
			return
		}
	}
}

// uintToString formats a uint64 without pulling in strconv for the hot path.
func uintToString(value uint64) string {
	if value == 0 {
		return "0"
	}
	var buffer [20]byte
	pos := len(buffer)
	for value > 0 {
		pos--
		buffer[pos] = byte('0' + value%10)
		value /= 10
	}
	return string(buffer[pos:])
}
