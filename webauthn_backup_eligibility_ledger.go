package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while enrolling devices and credentials, evaluating
// assertions, syncing backup state and restoring snapshots.
var (
	ErrInvalidConfig             = errors.New("invalid ledger configuration")
	ErrInvalidRequest            = errors.New("invalid request")
	ErrDeviceExists              = errors.New("device already registered")
	ErrDeviceUnknown             = errors.New("device not registered")
	ErrDeviceMismatch            = errors.New("device does not belong to the credential user")
	ErrDeviceLimit               = errors.New("device limit reached")
	ErrCredentialExists          = errors.New("credential already registered")
	ErrCredentialUnknown         = errors.New("credential not registered")
	ErrCredentialLimit           = errors.New("credential limit reached")
	ErrEligibilityInvalid        = errors.New("backup eligibility invalid")
	ErrBackupStateInvalid        = errors.New("backup state invalid for the credential eligibility")
	ErrBackupEligibilityMismatch = errors.New("asserted backup eligibility does not match the credential")
	ErrBackupStateMismatch       = errors.New("asserted backup state does not match the credential")
	ErrUserVerificationRequired  = errors.New("user verification grant required")
	ErrUserVerificationInvalid   = errors.New("user verification grant invalid")
	ErrUserVerificationLimit     = errors.New("user verification grant limit reached")
	ErrCounterRegression         = errors.New("signature counter did not increase")
	ErrCounterJump               = errors.New("signature counter jump exceeds the limit")
	ErrCounterCeiling            = errors.New("signature counter exceeds the ceiling")
	ErrCloneLedgerFull           = errors.New("clone evidence ledger is full")
	ErrCredentialQuarantined     = errors.New("credential quarantined after clone evidence")
	ErrCredentialRevoked         = errors.New("credential revoked")
	ErrGenerationStale           = errors.New("credential generation is stale")
	ErrGenerationLimit           = errors.New("credential generation limit reached")
	ErrDuplicateSync             = errors.New("backup sync nonce already used")
	ErrSyncLimit                 = errors.New("backup sync nonce limit reached")
	ErrBadSnapshot               = errors.New("malformed snapshot")
)

// BackupEligibility reports whether a credential may be backed up at all.
// Eligibility is fixed when the credential is enrolled.
type BackupEligibility int

const (
	EligibilityUnknown BackupEligibility = iota
	EligibilityIneligible
	EligibilityEligible
)

// BackupState reports whether the credential material is currently present
// on more than one authenticator.
type BackupState int

const (
	BackupStateUnknown BackupState = iota
	BackupStateNotBackedUp
	BackupStateBackedUp
)

// CredentialStatus is the lifecycle state of one credential.
type CredentialStatus int

const (
	CredentialActive CredentialStatus = iota
	CredentialQuarantined
	CredentialRevoked
)

// CloneReason explains why one assertion was treated as clone evidence.
type CloneReason int

const (
	CloneReasonNone CloneReason = iota
	CloneReasonCounterRegression
	CloneReasonCounterJump
)

// BackupLedgerConfig bounds one ledger. Every field is validated when the
// ledger is built and embedded into snapshots.
type BackupLedgerConfig struct {
	// MaxDevices is the number of registered devices, in [1, 4096].
	MaxDevices int
	// MaxCredentials is the number of enrolled credentials, in [1, 1000000].
	MaxCredentials int
	// MaxUserGrants is the number of outstanding user verification grants,
	// in [1, 1000000].
	MaxUserGrants int
	// MaxCloneEvents is the clone evidence ledger capacity, in [1, 100000].
	MaxCloneEvents int
	// MaxSyncNonces is the number of retained backup sync nonces, in
	// [1, 1000000].
	MaxSyncNonces int
	// CloneStrikeLimit is the number of clone evidence records that
	// quarantines a credential, in [1, 64].
	CloneStrikeLimit int
	// MaxCounterJump is the largest accepted forward signature counter step
	// within one generation, in [1, 1<<20].
	MaxCounterJump uint32
	// MaxCounterValue is the largest accepted signature counter, in
	// [MaxCounterJump, 1<<31].
	MaxCounterValue uint32
	// MaxGenerations is the largest credential generation, in
	// [2, 1<<20].
	MaxGenerations uint64
}

// BackupDevice is the public view of one registered device.
type BackupDevice struct {
	ID     string
	UserID string
	Syncs  int
}

// CredentialSpec describes a credential at enrollment time.
type CredentialSpec struct {
	ID          string
	UserID      string
	DeviceID    string
	Eligibility BackupEligibility
	BackupState BackupState
}

// BackupCredential is the public view of one credential. DeviceID is the
// origin device; only ineligible credentials are pinned to it.
type BackupCredential struct {
	ID          string
	UserID      string
	DeviceID    string
	Eligibility BackupEligibility
	BackupState BackupState
	Generation  uint64
	SignCounter uint32
	Strikes     int
	Status      CredentialStatus
}

// UserVerificationGrant is a single-use user verification receipt required
// before an assertion is evaluated.
type UserVerificationGrant struct {
	ID           string
	CredentialID string
}

// AssertionEvidence is one authenticator assertion presented to the ledger.
type AssertionEvidence struct {
	CredentialID string
	DeviceID     string
	GrantID      string
	SignCounter  uint32
	Eligibility  BackupEligibility
	BackupState  BackupState
	Generation   uint64
}

// AssertionReceipt reports one accepted assertion.
type AssertionReceipt struct {
	CredentialID string
	DeviceID     string
	SignCounter  uint32
	Generation   uint64
	BackupState  BackupState
	Accepted     bool
}

// SyncEnvelope carries one cross-device backup state transition. The
// expected generation makes the transition an optimistic concurrency write,
// and the nonce makes it idempotent.
type SyncEnvelope struct {
	CredentialID       string
	DeviceID           string
	ExpectedGeneration uint64
	NextBackupState    BackupState
	Nonce              string
}

// CloneEvent records one assertion whose signature counter was not
// acceptable within its credential generation.
type CloneEvent struct {
	CredentialID    string
	DeviceID        string
	Generation      uint64
	ObservedCounter uint32
	ExpectedCounter uint32
	Reason          CloneReason
	Strikes         int
}

// BackupLedgerStats reports device, credential, assertion, sync and clone
// counters.
type BackupLedgerStats struct {
	Devices            int
	Credentials        int
	OutstandingGrants  int
	Assertions         int
	AssertionsAccepted int
	AssertionsRejected int
	Syncs              int
	SyncRejected       int
	CloneEvents        int
	Quarantined        int
	Revoked            int
}

// WebauthnBackupEligibilityLedger owns devices, credentials, single-use user
// verification grants, clone evidence and backup sync nonces.
type WebauthnBackupEligibilityLedger struct {
	cfg BackupLedgerConfig
	mu  sync.Mutex
}

// NewWebauthnBackupEligibilityLedger validates cfg and builds an empty ledger.
func NewWebauthnBackupEligibilityLedger(cfg BackupLedgerConfig) (*WebauthnBackupEligibilityLedger, error) {
	return nil, errNotImplemented
}

// Config returns the validated ledger configuration.
func (l *WebauthnBackupEligibilityLedger) Config() (BackupLedgerConfig, error) {
	return BackupLedgerConfig{}, errNotImplemented
}

// RegisterDevice registers one device for a user.
func (l *WebauthnBackupEligibilityLedger) RegisterDevice(deviceID, userID string) (BackupDevice, error) {
	return BackupDevice{}, errNotImplemented
}

// RegisterCredential enrolls one credential on an already registered device.
func (l *WebauthnBackupEligibilityLedger) RegisterCredential(spec CredentialSpec) (BackupCredential, error) {
	return BackupCredential{}, errNotImplemented
}

// ProveUserVerification issues one single-use user verification grant for a
// credential.
func (l *WebauthnBackupEligibilityLedger) ProveUserVerification(credentialID string) (UserVerificationGrant, error) {
	return UserVerificationGrant{}, errNotImplemented
}

// Assert evaluates one assertion: device ownership, generation, user
// verification, backup eligibility and state, then the signature counter.
func (l *WebauthnBackupEligibilityLedger) Assert(evidence AssertionEvidence) (AssertionReceipt, error) {
	return AssertionReceipt{}, errNotImplemented
}

// SyncBackupState applies one cross-device backup state transition guarded by
// the expected generation and a single-use nonce.
func (l *WebauthnBackupEligibilityLedger) SyncBackupState(envelope SyncEnvelope) (BackupCredential, error) {
	return BackupCredential{}, errNotImplemented
}

// RenewCredential starts the next credential generation, resets the signature
// counter and backup state, and drops outstanding user verification grants.
func (l *WebauthnBackupEligibilityLedger) RenewCredential(credentialID, deviceID string) (BackupCredential, error) {
	return BackupCredential{}, errNotImplemented
}

// RevokeCredential revokes one credential and drops its outstanding user
// verification grants.
func (l *WebauthnBackupEligibilityLedger) RevokeCredential(credentialID string) error {
	return errNotImplemented
}

// Credential returns the public view of one credential.
func (l *WebauthnBackupEligibilityLedger) Credential(credentialID string) (BackupCredential, error) {
	return BackupCredential{}, errNotImplemented
}

// Device returns the public view of one device.
func (l *WebauthnBackupEligibilityLedger) Device(deviceID string) (BackupDevice, error) {
	return BackupDevice{}, errNotImplemented
}

// CloneEvents returns the clone evidence for one credential, or all evidence
// when credentialID is blank.
func (l *WebauthnBackupEligibilityLedger) CloneEvents(credentialID string) ([]CloneEvent, error) {
	return nil, errNotImplemented
}

// Stats reports device, credential, assertion, sync and clone counters.
func (l *WebauthnBackupEligibilityLedger) Stats() (BackupLedgerStats, error) {
	return BackupLedgerStats{}, errNotImplemented
}

// Snapshot exports devices, credentials, grants, clone evidence, sync nonces,
// configuration and counters.
func (l *WebauthnBackupEligibilityLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates data completely and then replaces the whole ledger state;
// a malformed snapshot leaves the current state untouched.
func (l *WebauthnBackupEligibilityLedger) Restore(data []byte) error {
	return errNotImplemented
}
