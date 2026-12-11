package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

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
	cfg   WindowLimits
	mu    sync.Mutex
	now   int64
	peers map[string]*peerEntry
	stats WindowStats
}

// peerEntry keeps one peer session, its epochs and its sequence bitmap.
type peerEntry struct {
	view   SessionView
	epochs map[uint64]*epochEntry
	words  []uint64
}

// epochEntry keeps one key epoch of one peer session.
type epochEntry struct {
	view EpochView
}

// NewReplayWindowLedger builds an empty ledger with the given bounds.
func NewReplayWindowLedger(cfg WindowLimits) *ReplayWindowLedger {
	return &ReplayWindowLedger{
		cfg:   cfg,
		peers: make(map[string]*peerEntry),
	}
}

// Rebind replaces the bounds of the ledger without discarding open sessions.
func (w *ReplayWindowLedger) Rebind(cfg WindowLimits) error {
	return errNotImplemented
}

// Limits returns the bounds the ledger was built with.
func (w *ReplayWindowLedger) Limits() WindowLimits {
	return WindowLimits{}
}

// OpenSession opens one peer session at an offered key epoch with a sequence
// window width. A fresh session is opened, has accepted nothing and is not yet
// established.
func (w *ReplayWindowLedger) OpenSession(peer string, epoch uint64, width int) (SessionView, error) {
	return SessionView{}, errNotImplemented
}

// Session reports the public view of one peer session.
func (w *ReplayWindowLedger) Session(peer string) (SessionView, bool) {
	return SessionView{}, false
}

// Sessions lists every peer session in peer order.
func (w *ReplayWindowLedger) Sessions() []string {
	return nil
}

// CloseSession closes one peer session and rejects every later request.
func (w *ReplayWindowLedger) CloseSession(peer string) (SessionView, error) {
	return SessionView{}, errNotImplemented
}

// Stats reports the counters of the ledger.
func (w *ReplayWindowLedger) Stats() WindowStats {
	return WindowStats{}
}

// ExportWindow serializes sessions, key epochs, sequence bitmaps, window
// references and counters as an opaque byte string.
func (w *ReplayWindowLedger) ExportWindow() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadWindow replaces the whole ledger state with an exported payload after
// validating all of it. A malformed payload leaves the ledger untouched.
func (w *ReplayWindowLedger) LoadWindow(data []byte) error {
	return errNotImplemented
}

// validWindowLimits reports whether the bounds are usable.
func validWindowLimits(cfg WindowLimits) bool {
	return cfg.MaxSessions > 0 &&
		cfg.WindowWidth > 0 &&
		cfg.MaxEpochs > 0 &&
		cfg.MaxSkewMillis > 0 &&
		cfg.MaxCompareWords > 0
}
