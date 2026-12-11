package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
)

// Establish moves one opened session into the established state. The session
// must hold an accepted key epoch before it can accept signed requests.
func (w *ReplayWindowLedger) Establish(peer string) (SessionView, error) {
	if peer == "" {
		return SessionView{}, ErrInvalidArgument
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	entry, ok := w.peers[peer]
	if !ok {
		return SessionView{}, ErrSessionMissing
	}
	if entry.view.State != SessionOpened {
		return SessionView{}, ErrSessionState
	}
	if _, ok := entry.acceptedEpoch(); !ok {
		return SessionView{}, ErrEpochNotAccepted
	}
	entry.view.State = SessionEstablished
	return entry.view, nil
}

// Drain moves one established session into draining so that in-flight readers
// can finish while no new request is accepted.
func (w *ReplayWindowLedger) Drain(peer string) (SessionView, error) {
	if peer == "" {
		return SessionView{}, ErrInvalidArgument
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	entry, ok := w.peers[peer]
	if !ok {
		return SessionView{}, ErrSessionMissing
	}
	if entry.view.State != SessionEstablished {
		return SessionView{}, ErrSessionState
	}
	entry.view.State = SessionDraining
	return entry.view, nil
}

// OfferEpoch adds one key epoch to a peer session in the offered state. Epoch
// numbers must move forward and stay inside the per-session capacity.
func (w *ReplayWindowLedger) OfferEpoch(peer string, epoch uint64) (EpochView, error) {
	if peer == "" || epoch == 0 {
		return EpochView{}, ErrInvalidArgument
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	entry, ok := w.peers[peer]
	if !ok {
		return EpochView{}, ErrSessionMissing
	}
	if entry.view.State == SessionClosed {
		return EpochView{}, ErrSessionState
	}
	for i := range entry.epochs {
		if entry.epochs[i].view.Epoch >= epoch {
			return EpochView{}, ErrInvalidArgument
		}
	}
	if len(entry.epochs) >= w.cfg.MaxEpochs {
		return EpochView{}, ErrEpochCap
	}
	view := EpochView{Peer: peer, Epoch: epoch, State: EpochOffered}
	entry.epochs = append(entry.epochs, epochEntry{view: view})
	return view, nil
}

// AcceptEpoch promotes one offered epoch to accepted and retires the epoch that
// was accepted before it.
func (w *ReplayWindowLedger) AcceptEpoch(peer string, epoch uint64) (EpochView, error) {
	if peer == "" || epoch == 0 {
		return EpochView{}, ErrInvalidArgument
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	entry, ok := w.peers[peer]
	if !ok {
		return EpochView{}, ErrSessionMissing
	}
	if entry.view.State == SessionClosed {
		return EpochView{}, ErrSessionState
	}
	target := -1
	for i := range entry.epochs {
		if entry.epochs[i].view.Epoch == epoch {
			target = i
			break
		}
	}
	if target < 0 {
		return EpochView{}, ErrEpochMissing
	}
	switch entry.epochs[target].view.State {
	case EpochRetired:
		return EpochView{}, ErrEpochRetired
	case EpochAccepted:
		return EpochView{}, ErrInvalidArgument
	case EpochOffered:
	default:
		return EpochView{}, ErrEpochNotAccepted
	}
	if current, ok := entry.acceptedEpoch(); ok && epoch < current.Epoch {
		return EpochView{}, ErrInvalidArgument
	}

	for i := range entry.epochs {
		if entry.epochs[i].view.State == EpochAccepted {
			entry.epochs[i].view.State = EpochRetired
		}
	}
	entry.epochs[target].view.State = EpochAccepted
	entry.view.Epoch = epoch
	return entry.epochs[target].view, nil
}

// RetireEpoch retires one accepted epoch so that its signatures stop verifying.
func (w *ReplayWindowLedger) RetireEpoch(peer string, epoch uint64) (EpochView, error) {
	if peer == "" || epoch == 0 {
		return EpochView{}, ErrInvalidArgument
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	entry, ok := w.peers[peer]
	if !ok {
		return EpochView{}, ErrSessionMissing
	}
	if entry.view.State == SessionClosed {
		return EpochView{}, ErrSessionState
	}
	target := -1
	for i := range entry.epochs {
		if entry.epochs[i].view.Epoch == epoch {
			target = i
			break
		}
	}
	if target < 0 {
		return EpochView{}, ErrEpochMissing
	}
	switch entry.epochs[target].view.State {
	case EpochRetired:
		return EpochView{}, ErrEpochRetired
	case EpochOffered:
		return EpochView{}, ErrEpochNotAccepted
	case EpochAccepted:
	default:
		return EpochView{}, ErrEpochNotAccepted
	}
	entry.epochs[target].view.State = EpochRetired
	if entry.view.Epoch == epoch {
		entry.view.Epoch = 0
	}
	return entry.epochs[target].view, nil
}

// EpochOf reports the currently accepted key epoch of one peer session.
func (w *ReplayWindowLedger) EpochOf(peer string) (EpochView, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	entry, ok := w.peers[peer]
	if !ok || entry.view.Epoch == 0 {
		return EpochView{}, false
	}
	return entry.epochView(entry.view.Epoch)
}

// HighestSeq reports the highest sequence number accepted by one session, or
// zero before the first acceptance.
func (w *ReplayWindowLedger) HighestSeq(peer string) int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	if entry, ok := w.peers[peer]; ok {
		return entry.view.HighestSeq
	}
	return 0
}

// WindowStart reports the lowest sequence number still covered by the window of
// one session.
func (w *ReplayWindowLedger) WindowStart(peer string) int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	if entry, ok := w.peers[peer]; ok {
		return entry.view.WindowStart
	}
	return 0
}

// Sign produces the opaque signature of one request bound to the accepted key
// epoch of a peer session.
func (w *ReplayWindowLedger) Sign(peer string, epoch uint64, seq int64, timestampMillis int64) (string, error) {
	if peer == "" || epoch == 0 || seq <= 0 {
		return "", ErrInvalidArgument
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	entry, ok := w.peers[peer]
	if !ok {
		return "", ErrSessionMissing
	}
	view, ok := entry.epochView(epoch)
	if !ok {
		return "", ErrEpochMissing
	}
	if view.State == EpochRetired {
		return "", ErrEpochRetired
	}
	if view.State != EpochAccepted || entry.view.Epoch != epoch {
		return "", ErrEpochNotAccepted
	}
	return w.signatureFor(peer, epoch, seq, timestampMillis), nil
}

func (w *ReplayWindowLedger) signatureFor(peer string, epoch uint64, seq int64, timestampMillis int64) string {
	mac := hmac.New(sha256.New, w.secret[:])
	mac.Write([]byte(peer))
	var fields [24]byte
	binary.LittleEndian.PutUint64(fields[0:8], epoch)
	binary.LittleEndian.PutUint64(fields[8:16], uint64(seq))
	binary.LittleEndian.PutUint64(fields[16:24], uint64(timestampMillis))
	mac.Write(fields[:])
	return hex.EncodeToString(mac.Sum(nil))
}
