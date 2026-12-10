package task

import (
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the control evidence ledger.
var (
	ErrConfig           = errors.New("invalid control evidence config")
	ErrArgument         = errors.New("invalid control evidence argument")
	ErrUnknownControl   = errors.New("unknown control")
	ErrDuplicateControl = errors.New("control already registered")
	ErrControlLimit     = errors.New("control table full")
	ErrVersionOrder     = errors.New("control version must move forward")
	ErrScopeLimit       = errors.New("control scope exceeds the bound")
	ErrDuplicateScope   = errors.New("scope item already declared")
	ErrUnknownTicket    = errors.New("unknown collection ticket")
	ErrStaleTicket      = errors.New("collection ticket is stale")
	ErrEvidenceLimit    = errors.New("evidence table full")
	ErrRoundOrder       = errors.New("round must move forward")
	ErrEvidenceScope    = errors.New("evidence covers an unknown scope item")
	ErrUnknownException = errors.New("unknown exception")
	ErrExceptionClosed  = errors.New("exception already closed")
	ErrExceptionLimit   = errors.New("exception table full")
	ErrSnapshot         = errors.New("malformed control evidence snapshot")
	ErrInvariant        = errors.New("control evidence invariant violated")
)

// Config bounds one control evidence ledger. Every bound must be positive. The
// control and evidence caps gate new registrations only; existing controls,
// evidence records and exceptions are never rejected for exceeding them.
type Config struct {
	MaxControls    int    // controls that may be registered at once
	MaxScopeItems  int    // scope items one control may declare
	MaxEvidence    int    // evidence records the ledger may hold
	MaxExceptions  int    // exceptions the ledger may hold
	EvidenceRounds uint64 // rounds an evidence record stays valid
	MaxScan        int    // entries one operation may inspect
}

// ControlSpec declares one control with its framework and its scope.
type ControlSpec struct {
	ID        string
	Framework string
	Scope     []string
}

// ControlView reports one registered control.
type ControlView struct {
	ID        string
	Framework string
	Version   uint64
	Scope     int
	Evidence  int
	Open      int
}

// EvidenceView reports one collected evidence record.
type EvidenceView struct {
	ID             string
	Control        string
	ControlVersion uint64
	Round          uint64
	Expires        uint64
	Covered        int
	Complete       bool
}

// CollectionTicket reports one prepared collection.
type CollectionTicket struct {
	ID             string
	Control        string
	ControlVersion uint64
	Round          uint64
	Revision       uint64
}

// EvaluationReport is the outcome of one control evaluation.
type EvaluationReport struct {
	Control   string
	Version   uint64
	Round     uint64
	Compliant bool
	Covered   int
	Missing   int
	Open      int
	Scanned   int
	Revision  uint64
}

// ExceptionView reports one evidence exception.
type ExceptionView struct {
	ID      string
	Control string
	Reason  string
	Round   uint64
	Expires uint64
	Open    bool
}

// ExpireReport describes one expiry pass over the evidence table.
type ExpireReport struct {
	Round    uint64
	Dropped  int
	Evidence int
	Scanned  int
	Revision uint64
}

// CoverageReport reports how much of the control set is covered by complete,
// current-version evidence.
type CoverageReport struct {
	Controls int
	Complete int
	Missing  int
	Evidence int
	Open     int
}

// Summary reports the shape of the ledger.
type Summary struct {
	Controls int
	Complete int
	Evidence int
	Open     int
	Scope    int
	Revision uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Controls     int64
	Updates      int64
	Collections  int64
	Evaluations  int64
	Exceptions   int64
	Closed       int64
	Expired      int64
	Rejected     int64
	Restores     int64
	Scanned      int
	ControlsHeld int
	EvidenceHeld int
	Revision     uint64
}

// controlRow keeps one control, its scope, its evidence and its exceptions.
type controlRow struct {
	id         string
	framework  string
	version    uint64
	scope      map[string]struct{}
	evidence   map[string]*evidenceRow
	exceptions map[string]*exceptionRow
	lastRound  uint64
}

// evidenceRow keeps one evidence record bound to one control version.
type evidenceRow struct {
	id             string
	control        string
	controlVersion uint64
	round          uint64
	expires        uint64
	covered        map[string]struct{}
	completeFlag   bool
}

// exceptionRow keeps one evidence exception with its validity window.
type exceptionRow struct {
	id      string
	control string
	reason  string
	round   uint64
	expires uint64
	open    bool
}

// collectionRow keeps one prepared collection.
type collectionRow struct {
	id             string
	control        string
	controlVersion uint64
	round          uint64
}

// ControlEvidenceLedger arbitrates the control table and the evidence table.
// The control side keeps the version, the framework and the scope of every
// control; the evidence side keeps the evidence records bound to a control
// version, their rounds, their validity windows and the exceptions. Both sides
// share one control cap, one evidence cap, one exception cap, one evidence
// lifetime, one revision and one set of counters.
type ControlEvidenceLedger struct {
	cfg Config

	mu             sync.Mutex
	revision       uint64
	nextEvidence   uint64
	nextException  uint64
	nextTicket     uint64
	controls       map[string]*controlRow
	tickets        map[string]*collectionRow
	lastCollection EvidenceView
	lastEvaluation EvaluationReport
	stats          Stats
}

// NewControlEvidenceLedger builds a usable, empty ledger with the given bounds.
func NewControlEvidenceLedger(cfg Config) *ControlEvidenceLedger {
	return &ControlEvidenceLedger{
		cfg:      cfg,
		controls: make(map[string]*controlRow),
		tickets:  make(map[string]*collectionRow),
	}
}

// Config returns the bounds the ledger was built with.
func (l *ControlEvidenceLedger) Config() Config {
	return l.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive. The control, evidence and exception caps gate new registrations
// only, so a configuration may shrink below the controls, evidence or
// exceptions already held; existing records keep their scope and their
// validity. A rejected configuration leaves the previous bounds untouched.
func (l *ControlEvidenceLedger) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision of the ledger.
func (l *ControlEvidenceLedger) Generation() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.revision
}

// ControlCount reports how many controls are registered.
func (l *ControlEvidenceLedger) ControlCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.controls)
}

// Controls lists the registered controls in ascending identifier order.
func (l *ControlEvidenceLedger) Controls() []ControlView {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, 0, len(l.controls))
	for id := range l.controls {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]ControlView, 0, len(ids))
	for _, id := range ids {
		views = append(views, l.controlView(l.controls[id]))
	}
	return views
}

// Control reports one registered control.
func (l *ControlEvidenceLedger) Control(id string) (ControlView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.controls[id]
	if !ok {
		return ControlView{}, false
	}
	return l.controlView(row), true
}

// ControlVersion reports the current version of one control.
func (l *ControlEvidenceLedger) ControlVersion(id string) uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.controls[id]
	if !ok {
		return 0
	}
	return row.version
}

// ScopeMembers lists the scope items of one control in ascending order.
func (l *ControlEvidenceLedger) ScopeMembers(id string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.controls[id]
	if !ok {
		return nil
	}
	return sortedKeys(row.scope)
}

// Evidence reports the latest evidence record of one control.
func (l *ControlEvidenceLedger) Evidence(control string) (EvidenceView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.controls[control]
	if !ok {
		return EvidenceView{}, false
	}
	latest := latestEvidence(row)
	if latest == nil {
		return EvidenceView{}, false
	}
	return evidenceView(latest), true
}

// EvidenceCount reports how many evidence records one control holds.
func (l *ControlEvidenceLedger) EvidenceCount(control string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.controls[control]
	if !ok {
		return 0
	}
	return len(row.evidence)
}

// Exceptions lists the exceptions in ascending identifier order.
func (l *ControlEvidenceLedger) Exceptions() []ExceptionView {
	l.mu.Lock()
	defer l.mu.Unlock()
	views := make([]ExceptionView, 0)
	for _, row := range l.controls {
		for _, item := range row.exceptions {
			views = append(views, exceptionView(item))
		}
	}
	sort.Slice(views, func(i, j int) bool { return views[i].ID < views[j].ID })
	return views
}

// Exception reports one exception.
func (l *ControlEvidenceLedger) Exception(id string) (ExceptionView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, row := range l.controls {
		if item, ok := row.exceptions[id]; ok {
			return exceptionView(item), true
		}
	}
	return ExceptionView{}, false
}

// Coverage reports how much of the control set current-version evidence covers.
func (l *ControlEvidenceLedger) Coverage() CoverageReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	report := CoverageReport{Controls: len(l.controls)}
	for _, row := range l.controls {
		report.Evidence += len(row.evidence)
		for _, item := range row.exceptions {
			if item.open {
				report.Open++
			}
		}
		if completeEvidence(row) != nil {
			report.Complete++
		} else {
			report.Missing++
		}
	}
	return report
}

// Summary reports the shape of the ledger.
func (l *ControlEvidenceLedger) Summary() Summary {
	l.mu.Lock()
	defer l.mu.Unlock()
	summary := Summary{Controls: len(l.controls), Revision: l.revision}
	for _, row := range l.controls {
		summary.Scope += len(row.scope)
		summary.Evidence += len(row.evidence)
		for _, item := range row.exceptions {
			if item.open {
				summary.Open++
			}
		}
		if completeEvidence(row) != nil {
			summary.Complete++
		}
	}
	return summary
}

// Stats reports the counters of the ledger.
func (l *ControlEvidenceLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	stats := l.stats
	stats.ControlsHeld = len(l.controls)
	stats.EvidenceHeld = 0
	for _, row := range l.controls {
		stats.EvidenceHeld += len(row.evidence)
	}
	stats.Revision = l.revision
	return stats
}

// LastCollection reports the most recent accepted collection.
func (l *ControlEvidenceLedger) LastCollection() EvidenceView {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastCollection
}

// LastEvaluation reports the most recent accepted evaluation.
func (l *ControlEvidenceLedger) LastEvaluation() EvaluationReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastEvaluation
}

// RegisterControl registers one control at version one. The identifier and the
// framework must be non-empty, the scope must be non-empty, free of duplicates
// and inside the scope bound, and the control table must still have room.
func (l *ControlEvidenceLedger) RegisterControl(spec ControlSpec) (ControlView, error) {
	return ControlView{}, errNotImplemented
}

// UpdateControl replaces the version and the scope of one control. The new
// version must be strictly greater than the current one, the scope must satisfy
// the same rules as on registration, and existing evidence keeps the version it
// was collected under.
func (l *ControlEvidenceLedger) UpdateControl(id string, version uint64, scope []string) (ControlView, error) {
	return ControlView{}, errNotImplemented
}

// BeginCollection prepares one evidence collection for one control and one
// round. The control must exist, the round must be positive and must not move
// backwards; the ticket binds the control version observed at preparation.
func (l *ControlEvidenceLedger) BeginCollection(control string, round uint64) (CollectionTicket, error) {
	return CollectionTicket{}, errNotImplemented
}

// CommitCollection turns one prepared collection into an evidence record. The
// ticket must still be pending and the control version bound at preparation must
// still be the control's current version; otherwise the ticket is stale. Every
// covered item must belong to the current scope, the record must stay inside the
// evidence cap and its validity window starts at the collection round.
func (l *ControlEvidenceLedger) CommitCollection(ticketID string, covered []string) (EvidenceView, error) {
	return EvidenceView{}, errNotImplemented
}

// CollectEvidence prepares and commits one collection in a single step.
func (l *ControlEvidenceLedger) CollectEvidence(control string, round uint64, covered []string) (EvidenceView, error) {
	return EvidenceView{}, errNotImplemented
}

// EvaluateControl evaluates one control on one round. Only evidence collected
// under the control's current version and still inside its validity window may
// support a compliant verdict; a complete record must cover the whole current
// scope.
func (l *ControlEvidenceLedger) EvaluateControl(control string, round uint64) (EvaluationReport, error) {
	return EvaluationReport{}, errNotImplemented
}

// OpenException opens one evidence exception for one control. The control must
// exist, the reason must be non-empty, the window must be positive and the
// exception table must still have room.
func (l *ControlEvidenceLedger) OpenException(control string, round uint64, reason string, rounds uint64) (ExceptionView, error) {
	return ExceptionView{}, errNotImplemented
}

// CloseException closes one open exception.
func (l *ControlEvidenceLedger) CloseException(id string) (ExceptionView, error) {
	return ExceptionView{}, errNotImplemented
}

// ExpireEvidence drops the evidence records whose validity window ended before
// the given round. A pass that drops nothing leaves the revision untouched.
func (l *ControlEvidenceLedger) ExpireEvidence(round uint64) (ExpireReport, error) {
	return ExpireReport{}, errNotImplemented
}

// Snapshot exports the whole ledger as opaque bytes.
func (l *ControlEvidenceLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger with one exported earlier. Bounds, the
// revision, the controls with their version and scope, the evidence records
// with the control version they were collected under, the exceptions and the
// counters are restored together. The control and evidence caps gate new
// registrations only, so a payload is never rejected because its records exceed
// its own caps. A malformed payload is rejected atomically.
func (l *ControlEvidenceLedger) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the ledger.
func (l *ControlEvidenceLedger) Validate() error {
	return errNotImplemented
}

func (l *ControlEvidenceLedger) controlView(row *controlRow) ControlView {
	view := ControlView{
		ID:        row.id,
		Framework: row.framework,
		Version:   row.version,
		Scope:     len(row.scope),
		Evidence:  len(row.evidence),
	}
	for _, item := range row.exceptions {
		if item.open {
			view.Open++
		}
	}
	return view
}

func evidenceView(row *evidenceRow) EvidenceView {
	return EvidenceView{
		ID:             row.id,
		Control:        row.control,
		ControlVersion: row.controlVersion,
		Round:          row.round,
		Expires:        row.expires,
		Covered:        len(row.covered),
		Complete:       row.completeFlag,
	}
}

func exceptionView(row *exceptionRow) ExceptionView {
	return ExceptionView{
		ID:      row.id,
		Control: row.control,
		Reason:  row.reason,
		Round:   row.round,
		Expires: row.expires,
		Open:    row.open,
	}
}

func latestEvidence(row *controlRow) *evidenceRow {
	var latest *evidenceRow
	for _, item := range row.evidence {
		if latest == nil || item.round > latest.round || (item.round == latest.round && item.id > latest.id) {
			latest = item
		}
	}
	return latest
}

func completeEvidence(row *controlRow) *evidenceRow {
	var latest *evidenceRow
	for _, item := range row.evidence {
		if item.controlVersion != row.version || !item.completeFlag {
			continue
		}
		if latest == nil || item.round > latest.round {
			latest = item
		}
	}
	return latest
}

func sortedKeys(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for item := range set {
		out = append(out, item)
	}
	sort.Strings(out)
	return out
}
