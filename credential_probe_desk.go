package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the credential probe desk.
var (
	ErrInvalidArgument       = errors.New("invalid argument")
	ErrLimitsShrink          = errors.New("limits below live usage")
	ErrShardExists           = errors.New("leak shard already mounted")
	ErrShardUnknown          = errors.New("leak shard not mounted")
	ErrShardCap              = errors.New("leak shard capacity exhausted")
	ErrSuffixCap             = errors.New("shard suffix capacity exhausted")
	ErrCredentialExists      = errors.New("credential already enrolled")
	ErrCredentialUnknown     = errors.New("credential not enrolled")
	ErrCredentialCap         = errors.New("credential capacity exhausted")
	ErrCredentialQuarantined = errors.New("credential quarantined")
	ErrTicketUnknown         = errors.New("probe ticket not found")
	ErrTicketSettled         = errors.New("probe ticket already settled")
	ErrTicketRevoked         = errors.New("probe ticket revoked")
	ErrTicketExpired         = errors.New("probe ticket expired by a catalog advance")
	ErrTicketCap             = errors.New("open probe ticket capacity exhausted")
	ErrBadLedger             = errors.New("malformed credential ledger")
)

// Credential and ticket states kept by the desk.
const (
	CredentialClear       = "clear"
	CredentialQuarantined = "quarantined"
	CredentialRemoved     = "removed"
	TicketIssued          = "issued"
	TicketSettled         = "settled"
	TicketRevoked         = "revoked"
	TicketExpired         = "expired"
)

// ProbeLimits bounds one credential probe desk. MaxOpenTickets counts probe
// tickets that have been issued but not yet settled or revoked.
type ProbeLimits struct {
	MaxShards           int
	MaxSuffixesPerShard int
	MaxCredentials      int
	MaxOpenTickets      int
}

// ShardView is the externally visible state of one mounted leak shard. The
// revision records the leak catalog revision that produced the shard.
type ShardView struct {
	Prefix   string
	Suffixes int
	Revision int
}

// CredentialView is the externally visible state of one enrolled credential.
type CredentialView struct {
	Account string
	State   string
	Hits    int
}

// TicketView is the externally visible state of one one-shot probe ticket.
type TicketView struct {
	ID              string
	Account         string
	State           string
	CatalogRevision int
}

// ProbeResult is the outcome of one settled probe ticket. Compared counts the
// suffixes examined for this ticket.
type ProbeResult struct {
	Ticket          string
	Account         string
	Exposed         bool
	Hits            int
	CatalogRevision int
	Compared        int
}

// CredentialProbeDesk answers leaked-password queries through one-shot probe
// tickets that are pinned to the current leak catalog revision. Mounted shards,
// enrolled credentials and live tickets share the desk's limits.
type CredentialProbeDesk struct {
	cfg             ProbeLimits
	mu              sync.Mutex
	catalogRevision int
	seq             uint64
	shards          map[string]*shardEntry
	credentials     map[string]*credentialEntry
	tickets         map[string]*ticketEntry
	openTickets     int
}

// NewCredentialProbeDesk builds an empty desk with the given limits.
func NewCredentialProbeDesk(limits ProbeLimits) *CredentialProbeDesk {
	return &CredentialProbeDesk{
		cfg:             limits,
		catalogRevision: 1,
		shards:          make(map[string]*shardEntry),
		credentials:     make(map[string]*credentialEntry),
		tickets:         make(map[string]*ticketEntry),
	}
}

// ApplyLimits replaces the limits of the desk.
func (d *CredentialProbeDesk) ApplyLimits(limits ProbeLimits) error {
	return errNotImplemented
}

// Limits returns the limits the desk was built with.
func (d *CredentialProbeDesk) Limits() ProbeLimits {
	return ProbeLimits{}
}

// MountShard mounts one leaked suffix shard under the current catalog revision.
func (d *CredentialProbeDesk) MountShard(prefix string, suffixes []string) (ShardView, error) {
	return ShardView{}, errNotImplemented
}

// AdvanceCatalog moves the leak catalog to its next revision and returns it.
func (d *CredentialProbeDesk) AdvanceCatalog() (int, error) {
	return 0, errNotImplemented
}

// ShardAt returns the public view of one mounted shard.
func (d *CredentialProbeDesk) ShardAt(prefix string) (ShardView, bool) {
	return ShardView{}, false
}

// DropShard unmounts one leak shard.
func (d *CredentialProbeDesk) DropShard(prefix string) error {
	return errNotImplemented
}

// EnrollCredential registers one account whose login probes may be settled.
func (d *CredentialProbeDesk) EnrollCredential(account string) (CredentialView, error) {
	return CredentialView{}, errNotImplemented
}

// CredentialAt returns the public view of one enrolled credential.
func (d *CredentialProbeDesk) CredentialAt(account string) (CredentialView, bool) {
	return CredentialView{}, false
}

// QuarantineCredential marks one credential as awaiting a password reset.
func (d *CredentialProbeDesk) QuarantineCredential(account string) (CredentialView, error) {
	return CredentialView{}, errNotImplemented
}

// ReleaseCredential clears the quarantine of one credential.
func (d *CredentialProbeDesk) ReleaseCredential(account string) (CredentialView, error) {
	return CredentialView{}, errNotImplemented
}

// RemoveCredential deletes one enrolled credential and its hit ledger.
func (d *CredentialProbeDesk) RemoveCredential(account string) error {
	return errNotImplemented
}

// IssueTicket issues one one-shot probe ticket for an enrolled credential.
func (d *CredentialProbeDesk) IssueTicket(account string) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// TicketAt returns the public view of one probe ticket.
func (d *CredentialProbeDesk) TicketAt(id string) (TicketView, bool) {
	return TicketView{}, false
}

// SettleTicket settles one probe ticket against the current catalog revision.
func (d *CredentialProbeDesk) SettleTicket(ticketID, prefix, suffix string) (ProbeResult, error) {
	return ProbeResult{}, errNotImplemented
}

// RevokeTicket voids one live probe ticket.
func (d *CredentialProbeDesk) RevokeTicket(id string) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// Hits reports how many exposed suffixes one credential has recorded.
func (d *CredentialProbeDesk) Hits(account string) int {
	return 0
}

// CredentialCount reports how many credentials are enrolled.
func (d *CredentialProbeDesk) CredentialCount() int {
	return 0
}

// ShardCount reports how many leak shards are mounted.
func (d *CredentialProbeDesk) ShardCount() int {
	return 0
}

// SuffixCount reports how many leaked suffixes are mounted.
func (d *CredentialProbeDesk) SuffixCount() int {
	return 0
}

// Sequence reports the next logical sequence number.
func (d *CredentialProbeDesk) Sequence() uint64 {
	return 0
}

// ExportLedger exports shards, credentials, tickets and the catalog revision.
func (d *CredentialProbeDesk) ExportLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadLedger replaces the whole desk state with an exported ledger.
func (d *CredentialProbeDesk) LoadLedger(data []byte) error {
	return errNotImplemented
}
