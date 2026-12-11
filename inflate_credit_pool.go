package task

// OpenConnection negotiates the first supported content encoding of a request
// body and reserves its initial plaintext credit. The connection starts
// streaming under a fresh epoch.
func (l *InflateCreditLedger) OpenConnection(connID string, encodings []string) (ConnView, error) {
	if connID == "" {
		return ConnView{}, ErrInvalidArgument
	}

	encoding := ""
	for _, candidate := range encodings {
		if supportedEncoding(candidate) {
			encoding = candidate
			break
		}
	}
	if encoding == "" {
		return ConnView{}, ErrEncodingUnsupported
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if _, exists := l.conns[connID]; exists {
		return ConnView{}, ErrConnExists
	}
	if l.stats.Open >= int64(l.limits.MaxConnections) {
		return ConnView{}, ErrConnCap
	}
	if l.remaining < l.limits.ReservationBytes {
		l.stats.BudgetRejects++
		return ConnView{}, ErrQuotaExhausted
	}

	epoch := l.openEpochLocked()
	l.remaining -= l.limits.ReservationBytes
	view := ConnView{
		ConnID:   connID,
		Encoding: encoding,
		Epoch:    epoch,
		State:    ConnStreaming,
		Reserved: l.limits.ReservationBytes,
	}
	l.conns[connID] = &connEntry{view: view}
	l.stats.Open++
	l.stats.Opened++
	l.stats.ReservedBytes += l.limits.ReservationBytes
	return view, nil
}

// ReserveCredit grows the prepaid plaintext credit of one connection from the
// shared pool.
func (l *InflateCreditLedger) ReserveCredit(connID string, extra int64) (ConnView, error) {
	if connID == "" || extra <= 0 {
		return ConnView{}, ErrInvalidArgument
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	conn, ok := l.conns[connID]
	if !ok {
		return ConnView{}, ErrConnUnknown
	}
	if err := connStateError(conn.view.State); err != nil {
		return ConnView{}, err
	}
	if extra > l.remaining {
		l.stats.BudgetRejects++
		return ConnView{}, ErrQuotaExhausted
	}

	l.remaining -= extra
	conn.view.Reserved += extra
	l.stats.ReservedBytes += extra
	return conn.view, nil
}

// ReleaseCredit returns unused prepaid credit of one connection to the shared
// pool. Releasing more than the reservation is refused.
func (l *InflateCreditLedger) ReleaseCredit(connID string, amount int64) (ConnView, error) {
	if connID == "" || amount <= 0 {
		return ConnView{}, ErrInvalidArgument
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	conn, ok := l.conns[connID]
	if !ok {
		return ConnView{}, ErrConnUnknown
	}
	if err := connStateError(conn.view.State); err != nil {
		return ConnView{}, err
	}
	if amount > conn.view.Reserved {
		return ConnView{}, ErrCreditOverdraw
	}

	conn.view.Reserved -= amount
	l.remaining += amount
	l.stats.ReleasedBytes += amount
	return conn.view, nil
}

// Renegotiate swaps the content encoding of one connection and rotates its
// epoch. The frame window restarts while the cumulative byte totals and the
// reservation are kept.
func (l *InflateCreditLedger) Renegotiate(connID, encoding string) (ConnView, error) {
	if connID == "" {
		return ConnView{}, ErrInvalidArgument
	}
	if !supportedEncoding(encoding) {
		return ConnView{}, ErrEncodingUnsupported
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	conn, ok := l.conns[connID]
	if !ok {
		return ConnView{}, ErrConnUnknown
	}
	if err := connStateError(conn.view.State); err != nil {
		return ConnView{}, err
	}

	epoch := l.nextRotatedEpochLocked(conn.view.Epoch)
	conn.view.Encoding = encoding
	conn.view.Epoch = epoch
	conn.view.State = ConnStreaming
	conn.view.Frames = 0
	conn.view.Ratio = 0
	conn.view.Reason = ""
	conn.windowWire = 0
	conn.windowPlain = 0
	conn.frames = nil
	l.stats.Renegotiated++
	return conn.view, nil
}

// CloseConnection drains one connection and returns its unused credit to the
// shared pool.
func (l *InflateCreditLedger) CloseConnection(connID string) (ConnView, error) {
	if connID == "" {
		return ConnView{}, ErrInvalidArgument
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	conn, ok := l.conns[connID]
	if !ok {
		return ConnView{}, ErrConnUnknown
	}
	if conn.view.State == ConnClosed {
		return ConnView{}, ErrConnClosed
	}
	if conn.view.State == ConnAborted {
		return ConnView{}, ErrConnAborted
	}

	l.releaseAllLocked(conn)
	conn.view.State = ConnClosed
	l.stats.Open--
	l.stats.Closed++
	return conn.view, nil
}

// AbortConnection discards one connection, records the reason and returns its
// unused credit to the shared pool.
func (l *InflateCreditLedger) AbortConnection(connID, reason string) (ConnView, error) {
	if connID == "" {
		return ConnView{}, ErrInvalidArgument
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	conn, ok := l.conns[connID]
	if !ok {
		return ConnView{}, ErrConnUnknown
	}
	if conn.view.State == ConnClosed {
		return ConnView{}, ErrConnClosed
	}
	if conn.view.State == ConnAborted {
		return ConnView{}, ErrConnAborted
	}

	l.releaseAllLocked(conn)
	conn.view.State = ConnAborted
	conn.view.Reason = reason
	l.stats.Open--
	l.stats.Aborted++
	return conn.view, nil
}

func connStateError(state string) error {
	switch state {
	case ConnClosed:
		return ErrConnClosed
	case ConnAborted:
		return ErrConnAborted
	default:
		return nil
	}
}

// releaseAllLocked returns the connection's whole allocation to the shared
// pool. While a connection is in flight, both its unspent reservation and its
// charged plaintext are held against the global budget.
func (l *InflateCreditLedger) releaseAllLocked(conn *connEntry) {
	released := conn.view.Reserved + conn.view.Spent
	conn.view.Reserved = 0
	l.remaining += released
	l.stats.ReleasedBytes += released
}

// Connections opened before any renegotiation share the initial generation.
// Once a renegotiation starts rotating generations, every later open receives
// a fresh allocator value so an old replay cannot masquerade as a new one.
func (l *InflateCreditLedger) openEpochLocked() uint64 {
	if !l.rotated {
		return 1
	}
	epoch := l.epoch
	l.epoch++
	return epoch
}

func (l *InflateCreditLedger) nextRotatedEpochLocked(connEpoch uint64) uint64 {
	epoch := l.epoch
	if epoch <= connEpoch {
		epoch = connEpoch + 1
	}
	l.epoch = epoch + 1
	l.rotated = true
	return epoch
}
