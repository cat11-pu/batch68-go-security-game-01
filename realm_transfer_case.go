package task

import (
	"errors"
	"sync"
)

// errNotImplemented is reported by every entry point whose qualification,
// quota reservation, commit or snapshot handling is still missing.
var errNotImplemented = errors.New("not implemented")

// Errors reported while registering realms, moving a role or restoring a
// snapshot.
var (
	ErrInvalidConfig   = errors.New("invalid transfer config")
	ErrDuplicateRealm  = errors.New("duplicate realm id")
	ErrDuplicateRole   = errors.New("duplicate role id or name")
	ErrRealmBudget     = errors.New("realm budget exceeded")
	ErrInvalidRequest  = errors.New("invalid transfer request")
	ErrRoleNotFound    = errors.New("role not found")
	ErrNameOccupied    = errors.New("target role name occupied")
	ErrNoSlot          = errors.New("target realm has no free role slot")
	ErrQuotaExhausted  = errors.New("target realm quota exhausted")
	ErrCarryLimit      = errors.New("carry currency over limit")
	ErrRoleLocked      = errors.New("role already locked")
	ErrCooldown        = errors.New("transfer cooldown active")
	ErrCaseExists      = errors.New("active case for role")
	ErrRoleTransferred = errors.New("role already transferred")
	ErrStageFailed     = errors.New("transfer stage failed")
	ErrBadSnapshot     = errors.New("malformed transfer snapshot")
	ErrFrameOrder      = errors.New("frame order violated")
)

// Qualification item names reported in QualifyResult.FailedItem.
const (
	QualifyRank     = "rank"
	QualifyCooldown = "cooldown"
	QualifyAuction  = "auction"
	QualifyGuild    = "guild"
	QualifyMail     = "mail"
	QualifyCarry    = "carry"
)

// Logical case states reported by Case.
const (
	CaseSubmitted     = "submitted"
	CaseQualified     = "qualified"
	CaseQuotaReserved = "quota_reserved"
	CaseLocked        = "locked"
	CaseCommitted     = "committed"
	CaseRolledBack    = "rolled_back"
	CaseRejected      = "rejected"
)

// TransferConfig bounds one transfer manager.
type TransferConfig struct {
	PerRealmQuota    int
	CarryCurrencyCap int64
	CooldownFrames   int64
	MaxCases         int
	MaxRealms        int
	MaxQualifyItems  int
	MinRank          int
}

// RoleSeed is one pre-registered role of a realm.
type RoleSeed struct {
	RoleID string
	Name   string
}

// RealmSpec describes one realm and its pre-registered roles.
type RealmSpec struct {
	RealmID   string
	Name      string
	RoleSlots int
	Roles     []RoleSeed
}

// RoleProfile carries the qualification inputs of the role being moved.
type RoleProfile struct {
	RoleID        string
	Name          string
	Realm         string
	Rank          int
	OpenAuction   bool
	GuildRole     string
	UnreadMail    int
	CooldownUntil int64
	Currency      int64
	Items         []string
	BoundItems    []string
}

// TransferRequest asks for one realm transfer case.
type TransferRequest struct {
	CaseID      string
	AccountID   string
	SourceRealm string
	TargetRealm string
	RoleName    string
	Profile     RoleProfile
}

// QualifyResult reports whether every qualification item passed.
type QualifyResult struct {
	Passed     bool
	FailedItem string
}

// CaseInfo is the public snapshot of one transfer case.
type CaseInfo struct {
	CaseID         string
	State          string
	RoleID         string
	SourceRealm    string
	TargetRealm    string
	LockGeneration int
	SnapshotRole   string
	CarriedItems   []string
	Reason         string
}

// RealmQuota reports the target realm quota counters.
type RealmQuota struct {
	Realm     string
	Total     int
	Used      int
	Remaining int
}

// RoleState reports the writable and transfer state of one role.
type RoleState struct {
	Realm         string
	RoleID        string
	Name          string
	Writable      bool
	Transferred   bool
	CooldownUntil int64
}

// TransferStats reports how many cases were submitted, committed or rolled
// back.
type TransferStats struct {
	Submitted        int
	Qualified        int
	QuotaReserved    int
	Committed        int
	RolledBack       int
	CooldownRejected int
	NameRejected     int
	QuotaRejected    int
}

// RealmTransferCase owns the realms, their roles, the quota reservations and
// the transfer cases.
type RealmTransferCase struct {
	cfg TransferConfig
	mu  sync.Mutex
}

// NewRealmTransferCase builds a transfer manager for the given limits.
func NewRealmTransferCase(cfg TransferConfig) *RealmTransferCase {
	return &RealmTransferCase{cfg: cfg}
}

// Config returns the limits the manager was built with.
func (t *RealmTransferCase) Config() TransferConfig {
	return t.cfg
}

// RegisterRealm validates and registers one realm with its roles.
func (t *RealmTransferCase) RegisterRealm(spec RealmSpec) error {
	return errNotImplemented
}

// Submit validates a transfer request and creates a case without locking the
// source role.
func (t *RealmTransferCase) Submit(req TransferRequest) (CaseInfo, error) {
	return CaseInfo{}, errNotImplemented
}

// Qualify evaluates every qualification item of one case.
func (t *RealmTransferCase) Qualify(caseID string) (QualifyResult, error) {
	return QualifyResult{}, errNotImplemented
}

// ReserveQuota reserves one target realm quota slot for a qualified case.
func (t *RealmTransferCase) ReserveQuota(caseID string) error {
	return errNotImplemented
}

// LockRole turns the source role read-only and advances its lock generation.
func (t *RealmTransferCase) LockRole(caseID string) error {
	return errNotImplemented
}

// Commit creates the target role, rewrites references, moves the allowed
// payload and releases the source role.
func (t *RealmTransferCase) Commit(caseID string) (CaseInfo, error) {
	return CaseInfo{}, errNotImplemented
}

// Rollback reverses a case in reverse stage order.
func (t *RealmTransferCase) Rollback(caseID string, reason string) error {
	return errNotImplemented
}

// InjectFault makes the next commit fail at the named stage.
func (t *RealmTransferCase) InjectFault(caseID, stage string) error {
	return errNotImplemented
}

// Case returns one transfer case by identifier.
func (t *RealmTransferCase) Case(caseID string) (CaseInfo, error) {
	return CaseInfo{}, errNotImplemented
}

// Quota returns the quota counters of one realm.
func (t *RealmTransferCase) Quota(realm string) (RealmQuota, error) {
	return RealmQuota{}, errNotImplemented
}

// RoleState returns one registered role.
func (t *RealmTransferCase) RoleState(realm, roleID string) (RoleState, error) {
	return RoleState{}, errNotImplemented
}

// AdvanceFrame moves the logical frame cursor forward.
func (t *RealmTransferCase) AdvanceFrame(frame int64) error {
	return errNotImplemented
}

// Stats returns submit, qualification, commit and rollback counters.
func (t *RealmTransferCase) Stats() TransferStats {
	return TransferStats{}
}

// Snapshot exports the realms, roles, quotas, cases, cooldowns and counters.
func (t *RealmTransferCase) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole transfer manager state from a snapshot.
func (t *RealmTransferCase) Restore(data []byte) error {
	return errNotImplemented
}
