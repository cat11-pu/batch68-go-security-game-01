package task

import "crypto/hmac"

// Verify checks one signed request against the session state, the accepted key
// epoch, the timestamp skew and the sliding sequence window, and consumes its
// sequence position once. The signature is checked last.
func (w *ReplayWindowLedger) Verify(peer string, epoch uint64, seq int64, timestampMillis int64, signature string) (AcceptanceView, error) {
	if peer == "" || epoch == 0 || seq <= 0 {
		return AcceptanceView{}, ErrInvalidArgument
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	entry, ok := w.peers[peer]
	if !ok {
		return AcceptanceView{}, ErrSessionMissing
	}
	entry.lastCompared = 0
	view := AcceptanceView{
		Peer:        peer,
		Epoch:       epoch,
		Seq:         seq,
		HighestSeq:  entry.view.HighestSeq,
		WindowStart: entry.view.WindowStart,
	}
	if entry.view.State != SessionEstablished {
		return view, ErrSessionState
	}

	epochView, ok := entry.epochView(epoch)
	if !ok {
		w.stats.EpochRejects++
		return view, ErrEpochMissing
	}
	switch epochView.State {
	case EpochRetired:
		w.stats.EpochRejects++
		return view, ErrEpochRetired
	case EpochOffered:
		w.stats.EpochRejects++
		return view, ErrEpochNotAccepted
	case EpochAccepted:
		if entry.view.Epoch != epoch {
			w.stats.EpochRejects++
			return view, ErrEpochNotAccepted
		}
	default:
		w.stats.EpochRejects++
		return view, ErrEpochNotAccepted
	}

	if skewExceeds(timestampMillis, entry.lastTimestamp, w.cfg.MaxSkewMillis) {
		w.stats.SkewRejects++
		return view, ErrTimestampSkew
	}

	compared := 1
	entry.lastCompared = compared
	w.stats.Compared += compared
	view.Compared = compared

	windowStart := windowStartFor(entry.view.HighestSeq, entry.view.Width)
	if entry.view.HighestSeq > 0 && seq < windowStart {
		return view, ErrSequenceTooOld
	}
	if seq <= entry.view.HighestSeq {
		pos := seq - windowStart
		if entry.words[pos/64]&(uint64(1)<<uint(pos%64)) != 0 {
			entry.view.Replays++
			w.stats.ReplayRejects++
			return view, ErrSequenceReplay
		}
	}

	if !hmac.Equal([]byte(signature), []byte(w.signatureFor(peer, epoch, seq, timestampMillis))) {
		return view, ErrSignatureInvalid
	}

	entry.markAccepted(seq)
	entry.view.Accepted++
	w.stats.Accepted++
	if timestampMillis > entry.lastTimestamp {
		entry.lastTimestamp = timestampMillis
	}
	if timestampMillis > w.now {
		w.now = timestampMillis
	}
	view.Accepted = true
	view.Reason = ReasonAccepted
	view.HighestSeq = entry.view.HighestSeq
	view.WindowStart = entry.view.WindowStart
	return view, nil
}

// VerifySigned checks one signed request value.
func (w *ReplayWindowLedger) VerifySigned(req SignedRequest) (AcceptanceView, error) {
	return w.Verify(req.Peer, req.Epoch, req.Seq, req.TimestampMillis, req.Signature)
}

// Seen reports whether one sequence position is currently marked inside the
// window of one session.
func (w *ReplayWindowLedger) Seen(peer string, seq int64) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	entry, ok := w.peers[peer]
	return ok && entry.seen(seq)
}

// AcceptCount reports how many requests one session has accepted.
func (w *ReplayWindowLedger) AcceptCount(peer string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if entry, ok := w.peers[peer]; ok {
		return entry.view.Accepted
	}
	return 0
}

// ReplayCount reports how many requests one session rejected as replays.
func (w *ReplayWindowLedger) ReplayCount(peer string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if entry, ok := w.peers[peer]; ok {
		return entry.view.Replays
	}
	return 0
}

// CompareWords reports how many sequence bitmap words the last verification of
// one session inspected.
func (w *ReplayWindowLedger) CompareWords(peer string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if entry, ok := w.peers[peer]; ok {
		return entry.lastCompared
	}
	return 0
}

func skewExceeds(value, reference, limit int64) bool {
	var difference uint64
	if value >= reference {
		difference = uint64(value) - uint64(reference)
	} else {
		difference = uint64(reference) - uint64(value)
	}
	return difference > uint64(limit)
}
