package task

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"sort"
	"sync"
)

// Errors reported by the replay window ledger.
var (
	ErrInvalidArgument  = errors.New("invalid argument")
	ErrSessionExists    = errors.New("peer session already open")
	ErrSessionMissing   = errors.New("peer session not open")
	ErrSessionState     = errors.New("peer session does not accept requests")
	ErrEpochMissing     = errors.New("key epoch not offered")
	ErrEpochRetired     = errors.New("key epoch already retired")
	ErrEpochNotAccepted = errors.New("key epoch is not accepted")
	ErrSequenceTooOld   = errors.New("sequence number is below the window")
	ErrSequenceReplay   = errors.New("sequence number already accepted in the window")
	ErrSignatureInvalid = errors.New("signature does not match the request")
	ErrTimestampSkew    = errors.New("timestamp outside the accepted skew")
	ErrSessionCap       = errors.New("peer session capacity exhausted")
	ErrEpochCap         = errors.New("key epoch capacity exhausted")
	ErrBadWindowState   = errors.New("malformed window state payload")
)

// Session states kept by the ledger.
const (
	SessionOpened      = "opened"
	SessionEstablished = "established"
	SessionDraining    = "draining"
	SessionClosed      = "closed"
)

// Key epoch states kept by the ledger.
const (
	EpochOffered  = "offered"
	EpochAccepted = "accepted"
	EpochRetired  = "retired"
)

// ReasonAccepted labels the only accepted disposition.
const ReasonAccepted = "accepted"

// WindowLimits bounds one replay window ledger. MaxCompareWords is the number
// of sequence bitmap words one verification may inspect.
type WindowLimits struct {
	MaxSessions     int
	WindowWidth     int
	MaxEpochs       int
	MaxSkewMillis   int64
	MaxCompareWords int
}

// SessionView is the externally visible state of one peer session. Width is the
// adopted sequence window width and WindowStart the lowest sequence still
// inside the window.
type SessionView struct {
	Peer        string
	State       string
	Epoch       uint64
	HighestSeq  int64
	WindowStart int64
	Width       int
	Accepted    int
	Replays     int
}

// EpochView is the externally visible state of one key epoch.
type EpochView struct {
	Peer  string
	Epoch uint64
	State string
}

// SignedRequest is one signed request presented to the ledger.
type SignedRequest struct {
	Peer            string
	Epoch           uint64
	Seq             int64
	TimestampMillis int64
	Signature       string
}

// AcceptanceView is the outcome of one verification. Compared is the number of
// sequence bitmap words inspected and never exceeds the configured word budget.
type AcceptanceView struct {
	Peer        string
	Epoch       uint64
	Seq         int64
	Accepted    bool
	Reason      string
	HighestSeq  int64
	WindowStart int64
	Compared    int
}

// WindowStats counts the activity of one ledger.
type WindowStats struct {
	Sessions      int
	Open          int
	Draining      int
	Closed        int
	Epochs        int
	Accepted      int
	ReplayRejects int
	SkewRejects   int
	EpochRejects  int
	Compared      int
}

// ReplayWindowLedger accepts signed requests per peer session inside a sliding
// sequence window and refuses every position that was already accepted.
type ReplayWindowLedger struct {
	cfg    WindowLimits
	mu     sync.Mutex
	now    int64
	peers  map[string]*peerEntry
	stats  WindowStats
	secret [32]byte
}

// peerEntry keeps one peer session, its epochs and its sequence bitmap.
type peerEntry struct {
	view          SessionView
	epochs        []epochEntry
	words         []uint64
	lastTimestamp int64
	lastCompared  int
}

// epochEntry keeps one key epoch of one peer session.
type epochEntry struct {
	view EpochView
}

// NewReplayWindowLedger builds an empty ledger with the given bounds.
func NewReplayWindowLedger(cfg WindowLimits) *ReplayWindowLedger {
	w := &ReplayWindowLedger{
		cfg:   cfg,
		peers: make(map[string]*peerEntry),
	}
	if _, err := rand.Read(w.secret[:]); err != nil {
		w.secret = sha256.Sum256([]byte("gsb/batch69-go-infra-signature-replay-window"))
	}
	return w
}

// Rebind replaces the bounds of the ledger without discarding open sessions.
func (w *ReplayWindowLedger) Rebind(cfg WindowLimits) error {
	if !validWindowLimits(cfg) {
		return ErrInvalidArgument
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if len(w.peers) > cfg.MaxSessions {
		return ErrInvalidArgument
	}
	for _, peer := range w.peers {
		if peer.view.Width > cfg.WindowWidth || wordCount(peer.view.Width) > cfg.MaxCompareWords {
			return ErrInvalidArgument
		}
		if len(peer.epochs) > cfg.MaxEpochs {
			return ErrInvalidArgument
		}
	}
	w.cfg = cfg
	return nil
}

// Limits returns the bounds the ledger was built with.
func (w *ReplayWindowLedger) Limits() WindowLimits {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg
}

// OpenSession opens one peer session at an offered key epoch with a sequence
// window width. A fresh session is opened, has accepted nothing and is not yet
// established.
func (w *ReplayWindowLedger) OpenSession(peer string, epoch uint64, width int) (SessionView, error) {
	if peer == "" || epoch == 0 || width <= 0 {
		return SessionView{}, ErrInvalidArgument
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if !validWindowLimits(w.cfg) || width > w.cfg.WindowWidth || wordCount(width) > w.cfg.MaxCompareWords {
		return SessionView{}, ErrInvalidArgument
	}
	if _, ok := w.peers[peer]; ok {
		return SessionView{}, ErrSessionExists
	}
	if len(w.peers) >= w.cfg.MaxSessions {
		return SessionView{}, ErrSessionCap
	}
	if w.cfg.MaxEpochs < 1 {
		return SessionView{}, ErrEpochCap
	}

	entry := &peerEntry{
		view: SessionView{
			Peer:  peer,
			State: SessionOpened,
			Epoch: epoch,
			Width: width,
		},
		epochs: []epochEntry{{
			view: EpochView{Peer: peer, Epoch: epoch, State: EpochOffered},
		}},
		words: make([]uint64, wordCount(width)),
	}
	w.peers[peer] = entry
	return entry.view, nil
}

// Session reports the public view of one peer session.
func (w *ReplayWindowLedger) Session(peer string) (SessionView, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	entry, ok := w.peers[peer]
	if !ok {
		return SessionView{}, false
	}
	return entry.view, true
}

// Sessions lists every peer session in peer order.
func (w *ReplayWindowLedger) Sessions() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	peers := make([]string, 0, len(w.peers))
	for peer := range w.peers {
		peers = append(peers, peer)
	}
	sort.Strings(peers)
	return peers
}

// CloseSession closes one peer session and rejects every later request.
func (w *ReplayWindowLedger) CloseSession(peer string) (SessionView, error) {
	if peer == "" {
		return SessionView{}, ErrInvalidArgument
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	entry, ok := w.peers[peer]
	if !ok {
		return SessionView{}, ErrSessionMissing
	}
	if entry.view.State == SessionClosed {
		return SessionView{}, ErrSessionState
	}
	entry.view.State = SessionClosed
	return entry.view, nil
}

// Stats reports the counters of the ledger.
func (w *ReplayWindowLedger) Stats() WindowStats {
	w.mu.Lock()
	defer w.mu.Unlock()

	out := w.stats
	out.Sessions = len(w.peers)
	out.Open = 0
	out.Draining = 0
	out.Closed = 0
	out.Epochs = 0
	for _, entry := range w.peers {
		switch entry.view.State {
		case SessionOpened:
			out.Open++
		case SessionDraining:
			out.Draining++
		case SessionClosed:
			out.Closed++
		}
		out.Epochs += len(entry.epochs)
	}
	return out
}

// validWindowLimits reports whether the bounds are usable.
func validWindowLimits(cfg WindowLimits) bool {
	return cfg.MaxSessions > 0 &&
		cfg.WindowWidth > 0 &&
		cfg.MaxEpochs > 0 &&
		cfg.MaxSkewMillis > 0 &&
		cfg.MaxCompareWords > 0
}

func wordCount(width int) int {
	if width <= 0 {
		return 0
	}
	return width/64 + (width%64+63)/64
}

func windowStartFor(highest int64, width int) int64 {
	if highest <= 0 {
		return 0
	}
	start := highest - int64(width) + 1
	if start < 1 {
		return 1
	}
	return start
}

func (p *peerEntry) epochView(epoch uint64) (EpochView, bool) {
	for i := range p.epochs {
		if p.epochs[i].view.Epoch == epoch {
			return p.epochs[i].view, true
		}
	}
	return EpochView{}, false
}

func (p *peerEntry) acceptedEpoch() (EpochView, bool) {
	if p.view.Epoch == 0 {
		return EpochView{}, false
	}
	epoch, ok := p.epochView(p.view.Epoch)
	if !ok || epoch.State != EpochAccepted {
		return EpochView{}, false
	}
	return epoch, true
}

func (p *peerEntry) markAccepted(seq int64) {
	oldHighest := p.view.HighestSeq
	width := p.view.Width
	oldStart := windowStartFor(oldHighest, width)
	if seq > oldHighest {
		newStart := windowStartFor(seq, width)
		if newStart > oldStart {
			shiftWindow(p.words, width, int(newStart-oldStart))
		}
		p.view.HighestSeq = seq
		p.view.WindowStart = newStart
	}
	pos := seq - p.view.WindowStart
	p.words[pos/64] |= uint64(1) << uint(pos%64)
}

func shiftWindow(words []uint64, width, delta int) {
	if delta <= 0 || len(words) == 0 {
		return
	}
	if delta >= width {
		for i := range words {
			words[i] = 0
		}
		return
	}

	wordShift := delta / 64
	bitShift := uint(delta % 64)
	for i := range words {
		from := i + wordShift
		var value uint64
		if from < len(words) {
			value = words[from] >> bitShift
			if bitShift != 0 && from+1 < len(words) {
				value |= words[from+1] << (64 - bitShift)
			}
		}
		words[i] = value
	}
	maskWindowTail(words, width)
}

func maskWindowTail(words []uint64, width int) {
	if len(words) == 0 {
		return
	}
	bits := width % 64
	if bits == 0 {
		return
	}
	words[len(words)-1] &= (uint64(1) << uint(bits)) - 1
}

func (p *peerEntry) seen(seq int64) bool {
	start := windowStartFor(p.view.HighestSeq, p.view.Width)
	if p.view.HighestSeq == 0 || seq < start || seq > p.view.HighestSeq {
		return false
	}
	pos := seq - start
	return p.words[pos/64]&(uint64(1)<<uint(pos%64)) != 0
}
