package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering seals, approving usage and stamping
// files.
var (
	ErrInvalidConfig  = errors.New("invalid ledger configuration")
	ErrInvalidRequest = errors.New("invalid usage request")
	ErrSealExists     = errors.New("seal already registered")
	ErrSealUnknown    = errors.New("seal not registered")
	ErrSealBudget     = errors.New("seal budget exhausted")
	ErrTicketExists   = errors.New("ticket already submitted")
	ErrTicketUnknown  = errors.New("ticket not found")
	ErrTicketState    = errors.New("ticket is not in the required state")
	ErrTicketBudget   = errors.New("ticket budget exhausted")
	ErrFileMismatch   = errors.New("file digest does not match the ticket")
	ErrUseBudget      = errors.New("authorized uses exhausted")
	ErrTicketExpired  = errors.New("ticket already expired")
	ErrCustodian      = errors.New("custodian or seal generation changed")
	ErrFileBudget     = errors.New("file size exceeds the limit")
	ErrBadSnapshot    = errors.New("malformed seal ledger snapshot")
)

// LedgerConfig carries the seal, ticket, use and validity limits.
type LedgerConfig struct {
	MaxSeals           int
	MaxTickets         int
	MaxUses            int
	MaxValiditySeconds int64
	MaxFileBytes       int64
	MaxTraces          int
}

// SealRecord is one registered seal and its custodian generation.
type SealRecord struct {
	ID         string
	Custodian  string
	Generation string
	Active     bool
}

// UsageRequest is one application for a seal usage authorization.
type UsageRequest struct {
	SealID     string
	FileDigest string
	Reason     string
	Applicant  string
	FileSize   int64
}

// UsageTicket is the authorization issued for one file digest and seal.
type UsageTicket struct {
	ID         string
	SealID     string
	FileDigest string
	Reason     string
	Applicant  string
	Approver   string
	MaxUses    int
	UsedUses   int
	ExpiresAt  int64
	Generation string
	Custodian  string
	State      string
}

// StampTrace is one stamp attempt kept for later inspection.
type StampTrace struct {
	TicketID   string
	FileDigest string
	Operator   string
	At         int64
	Duplicate  bool
	Rejected   bool
	Reason     string
}

// StampResult is the outcome of one stamp attempt.
type StampResult struct {
	TicketID  string
	Remaining int
	Duplicate bool
	Allowed   bool
	Reason    string
}

// LedgerStats reports the accumulated counters of the ledger.
type LedgerStats struct {
	Seals      int
	Tickets    int
	Stamps     int
	Duplicates int
	Rejected   int
	Revoked    int
	Expired    int
}

// SealUsageLedger owns the seals, the usage tickets and the stamp traces.
type SealUsageLedger struct {
	cfg LedgerConfig
	mu  sync.Mutex
}

// NewSealUsageLedger builds an empty ledger with the given limits.
func NewSealUsageLedger(cfg LedgerConfig) *SealUsageLedger {
	return &SealUsageLedger{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (g *SealUsageLedger) Config() LedgerConfig {
	return g.cfg
}

// RegisterSeal registers one seal owned by a custodian.
func (g *SealUsageLedger) RegisterSeal(sealID, custodian string) error {
	return errNotImplemented
}

// ChangeCustodian transfers one seal and starts a new seal generation.
func (g *SealUsageLedger) ChangeCustodian(sealID, custodian string) error {
	return errNotImplemented
}

// SealOf returns the state of one seal.
func (g *SealUsageLedger) SealOf(sealID string) (SealRecord, bool) {
	return SealRecord{}, false
}

// SubmitUsage registers a usage application and returns its pending ticket.
func (g *SealUsageLedger) SubmitUsage(req UsageRequest) (UsageTicket, error) {
	return UsageTicket{}, errNotImplemented
}

// Approve issues the usage authorization with a use limit and an expiry.
func (g *SealUsageLedger) Approve(ticketID, approver string, maxUses int, now, expiresAt int64) error {
	return errNotImplemented
}

// Revoke invalidates one ticket without returning the consumed uses.
func (g *SealUsageLedger) Revoke(ticketID string, now int64) error {
	return errNotImplemented
}

// Stamp consumes one authorized use and records the stamped file digest.
func (g *SealUsageLedger) Stamp(ticketID, fileDigest, operator string, at int64) (StampResult, error) {
	return StampResult{}, errNotImplemented
}

// TicketOf returns the current state of one ticket.
func (g *SealUsageLedger) TicketOf(ticketID string) (UsageTicket, bool) {
	return UsageTicket{}, false
}

// Traces returns the stamp traces of one ticket in recording order.
func (g *SealUsageLedger) Traces(ticketID string) []StampTrace {
	return nil
}

// Stats reports the accumulated counters.
func (g *SealUsageLedger) Stats() LedgerStats {
	return LedgerStats{}
}

// Snapshot exports the seals, the tickets and the stamp traces.
func (g *SealUsageLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger state from a snapshot.
func (g *SealUsageLedger) Restore(data []byte) error {
	return errNotImplemented
}
