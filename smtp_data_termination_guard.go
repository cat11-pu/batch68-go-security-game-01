package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while entering the data phase, scanning lines, tracking
// chunk sequence numbers and committing a transaction.
var (
	ErrTransactionActive = errors.New("transaction already active")
	ErrNoTransaction     = errors.New("no active transaction")
	ErrRecipientLimit    = errors.New("recipient limit reached")
	ErrProtocolViolation = errors.New("line terminator is not carriage return line feed")
	ErrLineLimit         = errors.New("line byte limit exceeded")
	ErrMessageLimit      = errors.New("message byte limit exceeded")
	ErrDrainLimit        = errors.New("drain byte limit exceeded")
	ErrChunkSequence     = errors.New("chunk sequence gap")
	ErrFinalChunkTwice   = errors.New("final chunk already seen")
	ErrModeMix           = errors.New("data line in chunked mode")
	ErrNotTerminated     = errors.New("terminator line not received")
	ErrBadSnapshot       = errors.New("snapshot rejected")
)

// Phase is the connection transaction phase.
type Phase int

const (
	// PhaseCommand accepts commands and recipients.
	PhaseCommand Phase = iota
	// PhaseData is scanning ordinary data lines.
	PhaseData
	// PhaseChunked is receiving numbered chunks.
	PhaseChunked
	// PhaseClosed is terminal.
	PhaseClosed
)

// String renders a phase for diagnostics.
func (p Phase) String() string {
	switch p {
	case PhaseData:
		return "data"
	case PhaseChunked:
		return "chunked"
	case PhaseClosed:
		return "closed"
	default:
		return "command"
	}
}

// DataAction tells the caller how to continue feeding the data phase.
type DataAction int

const (
	// ActionContinue keeps reading data lines or chunks.
	ActionContinue DataAction = iota
	// ActionTerminated means the terminator or final chunk was accepted.
	ActionTerminated
	// ActionDrained means the drain budget is exhausted and bytes are discarded.
	ActionDrained
)

// String renders an action for diagnostics.
func (a DataAction) String() string {
	switch a {
	case ActionTerminated:
		return "terminated"
	case ActionDrained:
		return "drained"
	default:
		return "continue"
	}
}

// Limits carries the hard bounds of one data transaction.
type Limits struct {
	MaxLineBytes    int
	MaxMessageBytes int
	MaxRecipients   int
	MaxDrainBytes   int
}

// TransactionResult is the outcome returned when a transaction is finished.
type TransactionResult struct {
	Accepted     bool
	Reason       string
	MessageBytes int
	Recipients   int
}

// DataSnapshot is the frozen transaction state.
type DataSnapshot struct {
	Phase        Phase
	Buffered     []byte
	Recipients   int
	RejectReason string
	Terminated   bool
}

// DataStats counts transactions since creation.
type DataStats struct {
	Transactions int
	Accepted     int
	Rejected     int
	Drained      int
}

// SmtpDataTerminationGuard scans the SMTP data phase, applies dot
// transparency and only commits a message after a legal terminator.
type SmtpDataTerminationGuard struct {
	limits Limits
}

// NewSmtpDataTerminationGuard returns a guard in the command phase.
func NewSmtpDataTerminationGuard(limits Limits) *SmtpDataTerminationGuard {
	return &SmtpDataTerminationGuard{limits: limits}
}

// BeginData enters the ordinary data phase.
func (s *SmtpDataTerminationGuard) BeginData() error {
	return errNotImplemented
}

// BeginChunked enters the chunked data phase.
func (s *SmtpDataTerminationGuard) BeginChunked() error {
	return errNotImplemented
}

// AddRecipient records one envelope recipient before data begins.
func (s *SmtpDataTerminationGuard) AddRecipient() error {
	return errNotImplemented
}

// FeedLine consumes one complete line including its terminator.
func (s *SmtpDataTerminationGuard) FeedLine(line []byte) (DataAction, error) {
	return ActionContinue, errNotImplemented
}

// FeedChunk consumes one numbered chunk in the chunked data phase.
func (s *SmtpDataTerminationGuard) FeedChunk(seq int, payload []byte) (DataAction, error) {
	return ActionContinue, errNotImplemented
}

// EndChunk marks the single final chunk of a chunked transaction.
func (s *SmtpDataTerminationGuard) EndChunk() (DataAction, error) {
	return ActionContinue, errNotImplemented
}

// FinishTransaction commits or rejects the transaction and returns to the
// command phase.
func (s *SmtpDataTerminationGuard) FinishTransaction() (TransactionResult, error) {
	return TransactionResult{}, errNotImplemented
}

// Abort discards the active transaction and returns to the command phase.
func (s *SmtpDataTerminationGuard) Abort() {
}

// Reset discards any transaction state and returns to the command phase.
func (s *SmtpDataTerminationGuard) Reset() error {
	return errNotImplemented
}

// Phase reports the current transaction phase.
func (s *SmtpDataTerminationGuard) Phase() Phase {
	return PhaseCommand
}

// Content reports the buffered message bytes excluding the terminator.
func (s *SmtpDataTerminationGuard) Content() []byte {
	return nil
}

// Snapshot freezes the active transaction state.
func (s *SmtpDataTerminationGuard) Snapshot() DataSnapshot {
	return DataSnapshot{}
}

// Restore reinstates a frozen transaction state.
func (s *SmtpDataTerminationGuard) Restore(snap DataSnapshot) error {
	return errNotImplemented
}

// Stats reports accumulated transaction counters.
func (s *SmtpDataTerminationGuard) Stats() DataStats {
	return DataStats{}
}
