package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering fixed files, personas and submissions.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrInvalidIndex      = errors.New("fixed file index out of range")
	ErrFileBusy          = errors.New("fixed file slot is busy")
	ErrFileNotFound      = errors.New("fixed file slot not found")
	ErrPersonaExists     = errors.New("persona already registered")
	ErrPersonaNotFound   = errors.New("persona not found")
	ErrPersonaRevoked    = errors.New("persona is unregistered")
	ErrStaleGeneration   = errors.New("stale generation")
	ErrInflightBudget    = errors.New("in flight budget exceeded")
	ErrRingClosed        = errors.New("ring is closed")
	ErrSeqExhausted      = errors.New("submission sequence exhausted")
	ErrTicketNotFound    = errors.New("submission ticket not found")
	ErrTicketDone        = errors.New("submission ticket already finished")
	ErrInflightRemaining = errors.New("ring still has in flight submissions")
	ErrBadSnapshot       = errors.New("malformed ring snapshot")
)

// Persona is one credential persona slot.
type Persona struct {
	ID         string
	Credential string
	Generation uint64
	Active     bool
	Pending    bool
	Inflight   int
	Submits    int
}

// FixedFile is one registered fixed file slot.
type FixedFile struct {
	Index      int
	Name       string
	Generation uint64
	Active     bool
	Pending    bool
	Inflight   int
}

// RingRequest asks the ring to queue one submission.
type RingRequest struct {
	PersonaID         string
	PersonaGeneration uint64
	FileIndex         int
	FileGeneration    uint64
	Operation         string
}

// SubmitTicket is the immutable snapshot of one accepted submission.
type SubmitTicket struct {
	Seq               uint64
	PersonaID         string
	Credential        string
	PersonaGeneration uint64
	FileIndex         int
	FileName          string
	FileGeneration    uint64
	Operation         string
	Completed         bool
	Aborted           bool
}

// DrainReport describes one drain or abort pass.
type DrainReport struct {
	Completed []uint64
	Remaining int
	Closed    bool
}

// RingConfig carries the bounds used by the ring.
type RingConfig struct {
	MaxFiles    int
	MaxPersonas int
	MaxInflight int
	MaxSeq      uint64
}

// RingStats reports counters for the whole ring.
type RingStats struct {
	Personas        int
	Files           int
	Inflight        int
	Submitted       int
	Rejected        int
	Completed       int
	Aborted         int
	GenerationBumps int
	Draining        bool
	Closed          bool
}

// UringCredentialRegistry owns fixed file slots, persona snapshots and the
// in flight submission table.
type UringCredentialRegistry struct {
	cfg RingConfig
	mu  sync.Mutex
}

// NewUringCredentialRegistry builds an empty ring with the given bounds.
func NewUringCredentialRegistry(cfg RingConfig) *UringCredentialRegistry {
	return &UringCredentialRegistry{cfg: cfg}
}

// Config returns the resolved bounds.
func (r *UringCredentialRegistry) Config() RingConfig {
	return r.cfg
}

// RegisterFixedFile registers or reuses one fixed file slot.
func (r *UringCredentialRegistry) RegisterFixedFile(index int, name string) (FixedFile, error) {
	return FixedFile{}, errNotImplemented
}

// ReleaseFixedFile retires one fixed file slot after its in flight work.
func (r *UringCredentialRegistry) ReleaseFixedFile(index int) (FixedFile, error) {
	return FixedFile{}, errNotImplemented
}

// RegisterPersona registers or reuses one credential persona.
func (r *UringCredentialRegistry) RegisterPersona(id, credential string) (Persona, error) {
	return Persona{}, errNotImplemented
}

// UnregisterPersona stops new submissions that reference the persona.
func (r *UringCredentialRegistry) UnregisterPersona(id string) (Persona, error) {
	return Persona{}, errNotImplemented
}

// Submit queues one submission and snapshots its credentials.
func (r *UringCredentialRegistry) Submit(req RingRequest) (SubmitTicket, error) {
	return SubmitTicket{}, errNotImplemented
}

// Complete finishes one in flight submission from its snapshot.
func (r *UringCredentialRegistry) Complete(seq uint64) (SubmitTicket, error) {
	return SubmitTicket{}, errNotImplemented
}

// BeginClose stops accepting new submissions.
func (r *UringCredentialRegistry) BeginClose() (RingStats, error) {
	return RingStats{}, errNotImplemented
}

// Drain completes up to max in flight submissions in sequence order.
func (r *UringCredentialRegistry) Drain(max int) (DrainReport, error) {
	return DrainReport{}, errNotImplemented
}

// AbortAll aborts every remaining in flight submission.
func (r *UringCredentialRegistry) AbortAll() (DrainReport, error) {
	return DrainReport{}, errNotImplemented
}

// FinishClose releases the ring after every submission is finished.
func (r *UringCredentialRegistry) FinishClose() (RingStats, error) {
	return RingStats{}, errNotImplemented
}

// Ticket returns one submission ticket by sequence.
func (r *UringCredentialRegistry) Ticket(seq uint64) (SubmitTicket, bool) {
	return SubmitTicket{}, false
}

// Inflight returns the in flight tickets ordered by sequence.
func (r *UringCredentialRegistry) Inflight() []SubmitTicket {
	return nil
}

// FixedFile returns one fixed file slot by index.
func (r *UringCredentialRegistry) FixedFile(index int) (FixedFile, bool) {
	return FixedFile{}, false
}

// Persona returns one persona by identifier.
func (r *UringCredentialRegistry) Persona(id string) (Persona, bool) {
	return Persona{}, false
}

// Stats reports the current ring counters.
func (r *UringCredentialRegistry) Stats() RingStats {
	return RingStats{}
}

// Snapshot exports slots, personas, tickets and the sequence cursor.
func (r *UringCredentialRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ring state from a snapshot.
func (r *UringCredentialRegistry) Restore(data []byte) error {
	return errNotImplemented
}
