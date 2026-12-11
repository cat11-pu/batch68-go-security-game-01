package task

// AttachReader registers one reader at the given start page. The reader begins
// in the idle phase with the minimum readahead window and the full lease
// credit.
func (l *WindowResidencyLedger) AttachReader(readerID string, startPage int64) (ReaderView, error) {
	if readerID == "" || startPage < 0 {
		l.mu.Lock()
		l.reject()
		l.mu.Unlock()
		return ReaderView{}, ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.readers[readerID]; ok {
		l.reject()
		return ReaderView{}, ErrReaderExists
	}
	if len(l.readers) >= l.limits.MaxReaders {
		l.reject()
		return ReaderView{}, ErrReaderCap
	}
	view := ReaderView{
		ReaderID:  readerID,
		Phase:     PhaseIdle,
		Epoch:     1,
		Cursor:    startPage,
		Ahead:     l.limits.MinAheadPages,
		Credit:    l.limits.MaxLeasePages,
		Direction: DirNone,
	}
	l.readers[readerID] = &readerEntry{view: view}
	l.stats.Readers++
	l.stats.Attached++
	return view, nil
}

// AdvanceCursor moves one reader cursor to the given page. A page directly
// after the cursor warms the window and doubles it up to the maximum; a
// backward or distant page cools the reader, shrinks the window and expires
// the leases that were granted under the previous direction.
func (l *WindowResidencyLedger) AdvanceCursor(readerID string, pageNo int64) (ReaderView, error) {
	if pageNo < 0 {
		l.mu.Lock()
		l.reject()
		l.mu.Unlock()
		return ReaderView{}, ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	reader, ok := l.readers[readerID]
	if !ok {
		if tomb, isDetached := l.detached[readerID]; isDetached && tomb.view.Phase == PhaseDetached {
			l.reject()
			return ReaderView{}, ErrReaderDetached
		}
		l.reject()
		return ReaderView{}, ErrReaderUnknown
	}
	if reader.view.Phase == PhaseDetached {
		l.reject()
		return ReaderView{}, ErrReaderDetached
	}

	reader.view.Direction = classifyDirection(reader.view.Cursor, pageNo)
	reader.view.Cursor = pageNo
	if reader.view.Direction == DirForward {
		if reader.view.Phase == PhaseIdle || reader.view.Phase == PhaseCooling {
			reader.view.Phase = PhaseWarming
		} else {
			reader.view.Phase = PhaseStreaming
		}
		nextAhead := reader.view.Ahead * 2
		if nextAhead > l.limits.MaxAheadPages {
			nextAhead = l.limits.MaxAheadPages
		}
		reader.view.Ahead = nextAhead
	} else {
		reader.view.Phase = PhaseCooling
		reader.view.Ahead = l.limits.MinAheadPages
		reader.view.Epoch++
		l.expireReaderLeases(reader)
	}
	l.stats.Advances++
	return reader.view, nil
}

// PlanWindow reports the window a reader may lease next, clamped by the
// current ahead span, the lease limit and the reader credit.
func (l *WindowResidencyLedger) PlanWindow(readerID string, maxPages int) (WindowPlan, error) {
	if maxPages < 0 {
		l.mu.Lock()
		l.reject()
		l.mu.Unlock()
		return WindowPlan{}, ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	reader, ok := l.readers[readerID]
	if !ok {
		if tomb, isDetached := l.detached[readerID]; isDetached && tomb.view.Phase == PhaseDetached {
			l.reject()
			return WindowPlan{}, ErrReaderDetached
		}
		l.reject()
		return WindowPlan{}, ErrReaderUnknown
	}

	span := reader.view.Ahead
	if span > l.limits.MaxLeasePages {
		span = l.limits.MaxLeasePages
	}
	if span > reader.view.Credit {
		span = reader.view.Credit
	}
	if maxPages > 0 && span > maxPages {
		span = maxPages
	}

	fromPage := reader.view.Cursor + 1
	plan := WindowPlan{
		ReaderID:  readerID,
		Epoch:     reader.view.Epoch,
		Phase:     reader.view.Phase,
		Direction: reader.view.Direction,
		FromPage:  fromPage,
		ToPage:    fromPage - 1,
		Ahead:     reader.view.Ahead,
		Credit:    reader.view.Credit,
	}
	if span == 0 {
		return plan, nil
	}
	plan.ToPage = fromPage + int64(span) - 1
	plan.Compared = span
	for offset := 0; offset < span; offset++ {
		if entry, ok := reader.lookupPage(fromPage + int64(offset)); ok && entry.view.State == PageResident {
			plan.Reused++
		}
	}
	return plan, nil
}

// TrimReader drops the unpinned pages of one reader, expires its open leases
// and advances the reader epoch. Pinned pages survive the trim.
func (l *WindowResidencyLedger) TrimReader(readerID string) (ReaderView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	reader, ok := l.readers[readerID]
	if !ok {
		if tomb, isDetached := l.detached[readerID]; isDetached && tomb.view.Phase == PhaseDetached {
			l.reject()
			return ReaderView{}, ErrReaderDetached
		}
		l.reject()
		return ReaderView{}, ErrReaderUnknown
	}

	l.expireReaderLeases(reader)
	l.dropUnpinnedPages(reader)

	reader.view.Epoch++
	reader.view.Phase = PhaseIdle
	reader.view.Ahead = l.limits.MinAheadPages
	reader.view.Credit = l.limits.MaxLeasePages
	reader.view.Direction = DirNone
	reader.view.Leases = 0
	l.stats.Trims++
	return reader.view, nil
}

// DetachReader forgets one reader after dropping its pages. A reader that
// still has pinned pages is refused.
func (l *WindowResidencyLedger) DetachReader(readerID string) (ReaderView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	reader, ok := l.readers[readerID]
	if !ok {
		if _, isDetached := l.detached[readerID]; isDetached {
			l.reject()
			return ReaderView{}, ErrReaderDetached
		}
		l.reject()
		return ReaderView{}, ErrReaderUnknown
	}
	if reader.view.Pinned > 0 {
		l.reject()
		return ReaderView{}, ErrPagePinned
	}

	l.expireReaderLeases(reader)
	l.dropAllPages(reader)

	view := reader.view
	view.Epoch++
	view.Phase = PhaseDetached
	view.Ahead = 0
	view.Credit = 0
	view.Direction = DirNone
	view.Leases = 0
	view.Resident = 0
	reader.view = view
	reader.active = nil
	reader.pages = nil
	delete(l.readers, readerID)
	l.detached[readerID] = reader
	l.stats.Readers--
	l.stats.Detached++
	return view, nil
}

// ReaderOf returns the public view of one reader.
func (l *WindowResidencyLedger) ReaderOf(readerID string) (ReaderView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	reader, ok := l.readers[readerID]
	if !ok {
		return ReaderView{}, false
	}
	return reader.view, true
}

// expireReaderLeases marks every still-granted lease of the reader expired.
// The lease records stay in the global ledger so their state stays auditable,
// but they leave the reader's active set and can never settle again.
func (l *WindowResidencyLedger) expireReaderLeases(reader *readerEntry) {
	for _, lease := range reader.active {
		if lease.view.State == LeaseGranted {
			lease.view.State = LeaseExpired
			l.stats.Expired++
		}
	}
	reader.active = reader.active[:0]
	reader.view.Leases = 0
}

// dropUnpinnedPages releases every page that currently has no pin and leaves
// pinned pages resident with their pin marks intact.
func (l *WindowResidencyLedger) dropUnpinnedPages(reader *readerEntry) {
	kept := reader.pages[:0]
	for _, entry := range reader.pages {
		if entry.view.State == PageResident && entry.view.Pins > 0 {
			kept = append(kept, entry)
			continue
		}
		if entry.view.State == PageResident {
			l.resident--
			l.stats.Drops++
		}
	}
	reader.pages = kept
	reader.view.Resident = len(kept)
}

// dropAllPages releases every resident page of the reader.
func (l *WindowResidencyLedger) dropAllPages(reader *readerEntry) {
	for _, entry := range reader.pages {
		if entry.view.State == PageResident {
			l.resident--
			l.stats.Drops++
		}
	}
	reader.pages = nil
	reader.view.Resident = 0
}
