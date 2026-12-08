package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while accumulating suppression, pinning targets and moving
// the ledger across snapshots.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrCoverUnknown    = errors.New("cover not found")
	ErrCoverInactive   = errors.New("cover is not active")
	ErrAlreadyInCover  = errors.New("already behind a cover")
	ErrNotInCover      = errors.New("not behind that cover")
	ErrDuplicateShot   = errors.New("duplicate shot id")
	ErrShotOrder       = errors.New("shot sequence out of order")
	ErrDuplicateSource = errors.New("support source already registered")
	ErrSupportUnknown  = errors.New("support source not found")
	ErrSourceCap       = errors.New("support source limit reached")
	ErrBadSnapshot     = errors.New("bad suppression snapshot")
)

// CoverState is one cover the target can occupy.
type CoverState struct {
	ID     string `json:"id"`
	Active bool   `json:"active"`
}

// SuppressConfig carries the gain values, the decay rate and the thresholds of
// one suppression ledger.
type SuppressConfig struct {
	MaxSuppression      int
	NearMissRadius      int
	NearMissGain        int
	CoverHitGain        int
	DirectHitGain       int
	DecayPerSecond      int
	PinThreshold        int
	UnpinThreshold      int
	CoverRetainPercent  int
	SupportRadius       int
	SupportBonusPercent int
	MaxSupportPercent   int
	MaxGainPerShot      int
	MaxSources          int
}

// ShotEvent is one incoming round relative to the target cover.
type ShotEvent struct {
	ShotID     string
	ShooterID  string
	Sequence   int
	CoverID    string
	DistanceMM int
	AngleDeg   int
	DirectHit  bool
	HitCover   bool
}

// SuppressionResult reports one gain, decay or cover-loss outcome.
type SuppressionResult struct {
	Gain           int
	Suppression    int
	Pinned         bool
	CoverID        string
	SupportPercent int
}

// SuppressionStats reports cumulative counters and the current occupancy.
type SuppressionStats struct {
	Shots          int
	Rejected       int
	DirectHits     int
	CoverHits      int
	NearMisses     int
	PinnedEvents   int
	UnpinnedEvents int
	Decays         int
	SupportSources int
	CoverLosses    int
}

type supportSource struct {
	distance int
}

// SuppressionPinWarden owns the suppression value, the pinned state, the cover
// occupancy and the per-shooter accounting of one target.
type SuppressionPinWarden struct {
	mu          sync.Mutex
	cfg         SuppressConfig
	covers      map[string]bool
	coverOrder  []string
	current     string
	suppression int
	pinned      bool
	supports    map[string]supportSource
	lastSeq     map[string]int
	seen        map[string]bool
	sourceTotal map[string]int
	stats       SuppressionStats
}

// NewSuppressionPinWarden builds an unpinned warden with the registered covers.
func NewSuppressionPinWarden(cfg SuppressConfig, covers []CoverState) *SuppressionPinWarden {
	w := &SuppressionPinWarden{
		cfg:         cfg,
		covers:      make(map[string]bool),
		supports:    make(map[string]supportSource),
		lastSeq:     make(map[string]int),
		seen:        make(map[string]bool),
		sourceTotal: make(map[string]int),
	}
	for _, cover := range covers {
		if _, ok := w.covers[cover.ID]; ok {
			continue
		}
		w.covers[cover.ID] = cover.Active
		w.coverOrder = append(w.coverOrder, cover.ID)
	}
	return w
}

// Config returns the limits the warden was built with.
func (w *SuppressionPinWarden) Config() SuppressConfig {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg
}

// Covers returns the registered covers in registration order.
func (w *SuppressionPinWarden) Covers() []CoverState {
	w.mu.Lock()
	defer w.mu.Unlock()
	return nil
}

// CurrentCover returns the cover the target currently occupies.
func (w *SuppressionPinWarden) CurrentCover() (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return "", false
}

// EnterCover moves the target behind one active cover.
func (w *SuppressionPinWarden) EnterCover(coverID string) error {
	return errNotImplemented
}

// LeaveCover drops the current cover and scales the suppression value down.
func (w *SuppressionPinWarden) LeaveCover(coverID string) (SuppressionResult, error) {
	return SuppressionResult{}, errNotImplemented
}

// DestroyCover removes one active cover and scales the suppression value down.
func (w *SuppressionPinWarden) DestroyCover(coverID string) (SuppressionResult, error) {
	return SuppressionResult{}, errNotImplemented
}

// RegisterSupport adds one nearby support source.
func (w *SuppressionPinWarden) RegisterSupport(sourceID string, distanceMM int) error {
	return errNotImplemented
}

// ClearSupport removes one registered support source.
func (w *SuppressionPinWarden) ClearSupport(sourceID string) error {
	return errNotImplemented
}

// ApplyShot accumulates suppression for one shot at its sequence number.
func (w *SuppressionPinWarden) ApplyShot(event ShotEvent) (SuppressionResult, error) {
	return SuppressionResult{}, errNotImplemented
}

// Advance decays suppression for the given number of seconds.
func (w *SuppressionPinWarden) Advance(seconds int) (SuppressionResult, error) {
	return SuppressionResult{}, errNotImplemented
}

// Suppression returns the current suppression value.
func (w *SuppressionPinWarden) Suppression() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return 0
}

// Pinned reports whether the target is currently pinned.
func (w *SuppressionPinWarden) Pinned() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return false
}

// SourceTotals returns the credited suppression of each shooter.
func (w *SuppressionPinWarden) SourceTotals() map[string]int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return nil
}

// Stats reports cumulative counters and the current occupancy.
func (w *SuppressionPinWarden) Stats() SuppressionStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	return SuppressionStats{}
}

// Snapshot exports suppression, pinned state, covers, supports, sequences and
// source totals.
func (w *SuppressionPinWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the warden state from a snapshot.
func (w *SuppressionPinWarden) Restore(data []byte) error {
	return errNotImplemented
}
