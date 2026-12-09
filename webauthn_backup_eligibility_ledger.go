package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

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

const (
	snapshotFormat  = "gsb/batch68-go-safety-auth-08/webauthn-backup-eligibility-ledger"
	snapshotVersion = 1
)

type deviceRecord struct {
	view BackupDevice
}

type credentialRecord struct {
	view         BackupCredential
	counterArmed bool
}

type grantRecord struct {
	grant UserVerificationGrant
}

type ledgerCounters struct {
	Assertions   int `json:"assertions"`
	Accepted     int `json:"accepted"`
	Rejected     int `json:"rejected"`
	Syncs        int `json:"syncs"`
	SyncRejected int `json:"sync_rejected"`
	Quarantined  int `json:"quarantined_total"`
	Revoked      int `json:"revoked_total"`
}

type snapshotCredential struct {
	View         BackupCredential `json:"view"`
	CounterArmed bool             `json:"counter_armed"`
}

type snapshotData struct {
	Format      string                  `json:"format"`
	Version     int                     `json:"version"`
	Config      BackupLedgerConfig      `json:"config"`
	Devices     []BackupDevice          `json:"devices"`
	Credentials []snapshotCredential    `json:"credentials"`
	Grants      []UserVerificationGrant `json:"grants"`
	CloneEvents []CloneEvent            `json:"clone_events"`
	SyncNonces  []string                `json:"sync_nonces"`
	GrantSeq    uint64                  `json:"grant_seq"`
	Counters    ledgerCounters          `json:"counters"`
}

// WebauthnBackupEligibilityLedger owns devices, credentials, single-use user
// verification grants, clone evidence and backup sync nonces. Every public
// operation runs inside one mutex critical section so the whole validation
// and commit pipeline is linearizable.
type WebauthnBackupEligibilityLedger struct {
	cfg         BackupLedgerConfig
	mu          sync.Mutex
	devices     map[string]*deviceRecord
	credentials map[string]*credentialRecord
	grants      map[string]*grantRecord
	cloneEvents []CloneEvent
	syncNonces  map[string]struct{}
	grantSeq    uint64
	counters    ledgerCounters
}

func validateConfig(cfg BackupLedgerConfig) error {
	if cfg.MaxDevices < 1 || cfg.MaxDevices > 4096 {
		return ErrInvalidConfig
	}
	if cfg.MaxCredentials < 1 || cfg.MaxCredentials > 1_000_000 {
		return ErrInvalidConfig
	}
	if cfg.MaxUserGrants < 1 || cfg.MaxUserGrants > 1_000_000 {
		return ErrInvalidConfig
	}
	if cfg.MaxCloneEvents < 1 || cfg.MaxCloneEvents > 100_000 {
		return ErrInvalidConfig
	}
	if cfg.MaxSyncNonces < 1 || cfg.MaxSyncNonces > 1_000_000 {
		return ErrInvalidConfig
	}
	if cfg.CloneStrikeLimit < 1 || cfg.CloneStrikeLimit > 64 {
		return ErrInvalidConfig
	}
	if cfg.MaxCounterJump < 1 || cfg.MaxCounterJump > 1<<20 {
		return ErrInvalidConfig
	}
	if cfg.MaxCounterValue < cfg.MaxCounterJump || cfg.MaxCounterValue > 1<<31 {
		return ErrInvalidConfig
	}
	if cfg.MaxGenerations < 2 || cfg.MaxGenerations > 1<<20 {
		return ErrInvalidConfig
	}
	return nil
}

// NewWebauthnBackupEligibilityLedger validates cfg and builds an empty ledger.
func NewWebauthnBackupEligibilityLedger(cfg BackupLedgerConfig) (*WebauthnBackupEligibilityLedger, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	return &WebauthnBackupEligibilityLedger{
		cfg:         cfg,
		devices:     make(map[string]*deviceRecord),
		credentials: make(map[string]*credentialRecord),
		grants:      make(map[string]*grantRecord),
		syncNonces:  make(map[string]struct{}),
	}, nil
}

// Config returns the validated ledger configuration.
func (l *WebauthnBackupEligibilityLedger) Config() (BackupLedgerConfig, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg, nil
}

func credentialStatusError(status CredentialStatus) error {
	switch status {
	case CredentialQuarantined:
		return ErrCredentialQuarantined
	case CredentialRevoked:
		return ErrCredentialRevoked
	default:
		return nil
	}
}

// authorizeDeviceLocked resolves the presenting device and enforces user
// ownership. Eligible credentials may be presented from any device of the
// same user; ineligible credentials are pinned to their origin device.
func (l *WebauthnBackupEligibilityLedger) authorizeDeviceLocked(cred *credentialRecord, deviceID string) (*deviceRecord, error) {
	if deviceID == "" {
		return nil, ErrInvalidRequest
	}
	device, ok := l.devices[deviceID]
	if !ok {
		return nil, ErrDeviceUnknown
	}
	if device.view.UserID != cred.view.UserID {
		return nil, ErrDeviceMismatch
	}
	if cred.view.Eligibility == EligibilityIneligible && deviceID != cred.view.DeviceID {
		return nil, ErrDeviceMismatch
	}
	return device, nil
}

func (l *WebauthnBackupEligibilityLedger) dropGrantsForCredentialLocked(credentialID string) {
	for grantID, record := range l.grants {
		if record.grant.CredentialID == credentialID {
			delete(l.grants, grantID)
		}
	}
}

// RegisterDevice registers one device for a user.
func (l *WebauthnBackupEligibilityLedger) RegisterDevice(deviceID, userID string) (BackupDevice, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if deviceID == "" || userID == "" {
		return BackupDevice{}, ErrInvalidRequest
	}
	if _, exists := l.devices[deviceID]; exists {
		return BackupDevice{}, ErrDeviceExists
	}
	if len(l.devices) >= l.cfg.MaxDevices {
		return BackupDevice{}, ErrDeviceLimit
	}
	device := &deviceRecord{view: BackupDevice{ID: deviceID, UserID: userID}}
	l.devices[deviceID] = device
	return device.view, nil
}

// RegisterCredential enrolls one credential on an already registered device.
func (l *WebauthnBackupEligibilityLedger) RegisterCredential(spec CredentialSpec) (BackupCredential, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if spec.ID == "" || spec.UserID == "" || spec.DeviceID == "" {
		return BackupCredential{}, ErrInvalidRequest
	}
	device, ok := l.devices[spec.DeviceID]
	if !ok {
		return BackupCredential{}, ErrDeviceUnknown
	}
	if device.view.UserID != spec.UserID {
		return BackupCredential{}, ErrDeviceMismatch
	}
	if spec.Eligibility != EligibilityIneligible && spec.Eligibility != EligibilityEligible {
		return BackupCredential{}, ErrEligibilityInvalid
	}
	if spec.BackupState != BackupStateNotBackedUp && spec.BackupState != BackupStateBackedUp {
		return BackupCredential{}, ErrBackupStateInvalid
	}
	if spec.Eligibility == EligibilityIneligible && spec.BackupState != BackupStateNotBackedUp {
		return BackupCredential{}, ErrBackupStateInvalid
	}
	if _, exists := l.credentials[spec.ID]; exists {
		return BackupCredential{}, ErrCredentialExists
	}
	if len(l.credentials) >= l.cfg.MaxCredentials {
		return BackupCredential{}, ErrCredentialLimit
	}
	record := &credentialRecord{
		view: BackupCredential{
			ID:          spec.ID,
			UserID:      spec.UserID,
			DeviceID:    spec.DeviceID,
			Eligibility: spec.Eligibility,
			BackupState: spec.BackupState,
			Generation:  1,
			SignCounter: 0,
			Strikes:     0,
			Status:      CredentialActive,
		},
	}
	l.credentials[spec.ID] = record
	return record.view, nil
}

// ProveUserVerification issues one single-use user verification grant for a
// credential.
func (l *WebauthnBackupEligibilityLedger) ProveUserVerification(credentialID string) (UserVerificationGrant, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if credentialID == "" {
		return UserVerificationGrant{}, ErrInvalidRequest
	}
	cred, ok := l.credentials[credentialID]
	if !ok {
		return UserVerificationGrant{}, ErrCredentialUnknown
	}
	if err := credentialStatusError(cred.view.Status); err != nil {
		return UserVerificationGrant{}, err
	}
	if len(l.grants) >= l.cfg.MaxUserGrants {
		return UserVerificationGrant{}, ErrUserVerificationLimit
	}
	l.grantSeq++
	grant := UserVerificationGrant{
		ID:           fmt.Sprintf("uv-%d", l.grantSeq),
		CredentialID: credentialID,
	}
	l.grants[grant.ID] = &grantRecord{grant: grant}
	return grant, nil
}

// recordCloneEvidenceLocked appends one clone event and advances the strike
// count. The global evidence capacity is enforced before any strike is
// recorded, so a full ledger rejects the attempt without mutating the
// credential.
func (l *WebauthnBackupEligibilityLedger) recordCloneEvidenceLocked(cred *credentialRecord, evidence AssertionEvidence, reason CloneReason) (AssertionReceipt, error) {
	if len(l.cloneEvents) >= l.cfg.MaxCloneEvents {
		return AssertionReceipt{}, ErrCloneLedgerFull
	}
	cred.view.Strikes++
	if cred.view.Status == CredentialActive && cred.view.Strikes >= l.cfg.CloneStrikeLimit {
		cred.view.Status = CredentialQuarantined
		l.counters.Quarantined++
	}
	event := CloneEvent{
		CredentialID:    cred.view.ID,
		DeviceID:        evidence.DeviceID,
		Generation:      cred.view.Generation,
		ObservedCounter: evidence.SignCounter,
		ExpectedCounter: cred.view.SignCounter,
		Reason:          reason,
		Strikes:         cred.view.Strikes,
	}
	l.cloneEvents = append(l.cloneEvents, event)
	if reason == CloneReasonCounterJump {
		return AssertionReceipt{}, ErrCounterJump
	}
	return AssertionReceipt{}, ErrCounterRegression
}

func (l *WebauthnBackupEligibilityLedger) assertLocked(evidence AssertionEvidence) (AssertionReceipt, error) {
	if evidence.CredentialID == "" || evidence.DeviceID == "" {
		return AssertionReceipt{}, ErrInvalidRequest
	}
	cred, ok := l.credentials[evidence.CredentialID]
	if !ok {
		return AssertionReceipt{}, ErrCredentialUnknown
	}
	if err := credentialStatusError(cred.view.Status); err != nil {
		return AssertionReceipt{}, err
	}
	if _, err := l.authorizeDeviceLocked(cred, evidence.DeviceID); err != nil {
		return AssertionReceipt{}, err
	}
	if evidence.Generation != cred.view.Generation {
		return AssertionReceipt{}, ErrGenerationStale
	}
	if evidence.GrantID == "" {
		return AssertionReceipt{}, ErrUserVerificationRequired
	}
	grant, ok := l.grants[evidence.GrantID]
	if !ok || grant.grant.CredentialID != cred.view.ID {
		return AssertionReceipt{}, ErrUserVerificationInvalid
	}
	if evidence.Eligibility != cred.view.Eligibility {
		return AssertionReceipt{}, ErrBackupEligibilityMismatch
	}
	if evidence.BackupState != cred.view.BackupState {
		return AssertionReceipt{}, ErrBackupStateMismatch
	}

	observed := evidence.SignCounter
	if observed > l.cfg.MaxCounterValue {
		return AssertionReceipt{}, ErrCounterCeiling
	}
	stored := cred.view.SignCounter
	switch {
	case !cred.counterArmed:
		cred.counterArmed = true
		cred.view.SignCounter = observed
	case stored == 0 && observed == 0:
		cred.view.SignCounter = 0
	case observed <= stored:
		return l.recordCloneEvidenceLocked(cred, evidence, CloneReasonCounterRegression)
	case observed-stored > l.cfg.MaxCounterJump:
		return l.recordCloneEvidenceLocked(cred, evidence, CloneReasonCounterJump)
	default:
		cred.view.SignCounter = observed
	}

	delete(l.grants, evidence.GrantID)
	return AssertionReceipt{
		CredentialID: cred.view.ID,
		DeviceID:     evidence.DeviceID,
		SignCounter:  observed,
		Generation:   cred.view.Generation,
		BackupState:  cred.view.BackupState,
		Accepted:     true,
	}, nil
}

// Assert evaluates one assertion: device ownership, generation, user
// verification, backup eligibility and state, then the signature counter.
// The grant is consumed only after every gate passes; a rejected assertion
// leaves the grant available for a retry.
func (l *WebauthnBackupEligibilityLedger) Assert(evidence AssertionEvidence) (AssertionReceipt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.counters.Assertions++
	receipt, err := l.assertLocked(evidence)
	if err != nil {
		l.counters.Rejected++
		return receipt, err
	}
	l.counters.Accepted++
	return receipt, nil
}

func (l *WebauthnBackupEligibilityLedger) syncLocked(envelope SyncEnvelope) (BackupCredential, error) {
	if envelope.CredentialID == "" || envelope.DeviceID == "" || envelope.Nonce == "" {
		return BackupCredential{}, ErrInvalidRequest
	}
	cred, ok := l.credentials[envelope.CredentialID]
	if !ok {
		return BackupCredential{}, ErrCredentialUnknown
	}
	if err := credentialStatusError(cred.view.Status); err != nil {
		return BackupCredential{}, err
	}
	device, err := l.authorizeDeviceLocked(cred, envelope.DeviceID)
	if err != nil {
		return BackupCredential{}, err
	}
	if envelope.NextBackupState != BackupStateNotBackedUp && envelope.NextBackupState != BackupStateBackedUp {
		return BackupCredential{}, ErrBackupStateInvalid
	}
	if envelope.ExpectedGeneration != cred.view.Generation {
		return BackupCredential{}, ErrGenerationStale
	}
	if cred.view.Eligibility == EligibilityIneligible {
		return BackupCredential{}, ErrBackupStateInvalid
	}
	changed := envelope.NextBackupState != cred.view.BackupState
	if changed && cred.view.Generation >= l.cfg.MaxGenerations {
		return BackupCredential{}, ErrGenerationLimit
	}
	if _, used := l.syncNonces[envelope.Nonce]; used {
		return BackupCredential{}, ErrDuplicateSync
	}
	if len(l.syncNonces) >= l.cfg.MaxSyncNonces {
		return BackupCredential{}, ErrSyncLimit
	}

	l.syncNonces[envelope.Nonce] = struct{}{}
	device.view.Syncs++
	if changed {
		cred.view.BackupState = envelope.NextBackupState
		cred.view.Generation++
	}
	return cred.view, nil
}

// SyncBackupState applies one cross-device backup state transition guarded by
// the expected generation and a single-use nonce. A same-state replay with a
// fresh nonce is an accepted no-op; only an actual state migration advances
// the generation.
func (l *WebauthnBackupEligibilityLedger) SyncBackupState(envelope SyncEnvelope) (BackupCredential, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	credential, err := l.syncLocked(envelope)
	if err != nil {
		l.counters.SyncRejected++
		return BackupCredential{}, err
	}
	l.counters.Syncs++
	return credential, nil
}

// RenewCredential starts the next credential generation, resets the signature
// counter and backup state, and drops outstanding user verification grants.
func (l *WebauthnBackupEligibilityLedger) RenewCredential(credentialID, deviceID string) (BackupCredential, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if credentialID == "" || deviceID == "" {
		return BackupCredential{}, ErrInvalidRequest
	}
	cred, ok := l.credentials[credentialID]
	if !ok {
		return BackupCredential{}, ErrCredentialUnknown
	}
	if err := credentialStatusError(cred.view.Status); err != nil {
		return BackupCredential{}, err
	}
	if _, err := l.authorizeDeviceLocked(cred, deviceID); err != nil {
		return BackupCredential{}, err
	}
	if cred.view.Generation >= l.cfg.MaxGenerations {
		return BackupCredential{}, ErrGenerationLimit
	}
	cred.view.Generation++
	cred.view.SignCounter = 0
	cred.counterArmed = false
	cred.view.BackupState = BackupStateNotBackedUp
	cred.view.Status = CredentialActive
	l.dropGrantsForCredentialLocked(credentialID)
	return cred.view, nil
}

// RevokeCredential revokes one credential and drops its outstanding user
// verification grants. A quarantined credential can be revoked; both
// lifecycle counters are cumulative.
func (l *WebauthnBackupEligibilityLedger) RevokeCredential(credentialID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if credentialID == "" {
		return ErrInvalidRequest
	}
	cred, ok := l.credentials[credentialID]
	if !ok {
		return ErrCredentialUnknown
	}
	if cred.view.Status == CredentialRevoked {
		return ErrCredentialRevoked
	}
	cred.view.Status = CredentialRevoked
	l.counters.Revoked++
	l.dropGrantsForCredentialLocked(credentialID)
	return nil
}

// Credential returns the public view of one credential.
func (l *WebauthnBackupEligibilityLedger) Credential(credentialID string) (BackupCredential, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if credentialID == "" {
		return BackupCredential{}, ErrInvalidRequest
	}
	cred, ok := l.credentials[credentialID]
	if !ok {
		return BackupCredential{}, ErrCredentialUnknown
	}
	return cred.view, nil
}

// Device returns the public view of one device.
func (l *WebauthnBackupEligibilityLedger) Device(deviceID string) (BackupDevice, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if deviceID == "" {
		return BackupDevice{}, ErrInvalidRequest
	}
	device, ok := l.devices[deviceID]
	if !ok {
		return BackupDevice{}, ErrDeviceUnknown
	}
	return device.view, nil
}

// CloneEvents returns the clone evidence for one credential, or all evidence
// when credentialID is blank.
func (l *WebauthnBackupEligibilityLedger) CloneEvents(credentialID string) ([]CloneEvent, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if credentialID == "" {
		return append([]CloneEvent(nil), l.cloneEvents...), nil
	}
	if _, ok := l.credentials[credentialID]; !ok {
		return nil, ErrCredentialUnknown
	}
	events := make([]CloneEvent, 0)
	for _, event := range l.cloneEvents {
		if event.CredentialID == credentialID {
			events = append(events, event)
		}
	}
	return events, nil
}

// Stats reports device, credential, assertion, sync and clone counters.
func (l *WebauthnBackupEligibilityLedger) Stats() (BackupLedgerStats, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return BackupLedgerStats{
		Devices:            len(l.devices),
		Credentials:        len(l.credentials),
		OutstandingGrants:  len(l.grants),
		Assertions:         l.counters.Assertions,
		AssertionsAccepted: l.counters.Accepted,
		AssertionsRejected: l.counters.Rejected,
		Syncs:              l.counters.Syncs,
		SyncRejected:       l.counters.SyncRejected,
		CloneEvents:        len(l.cloneEvents),
		Quarantined:        l.counters.Quarantined,
		Revoked:            l.counters.Revoked,
	}, nil
}

func (l *WebauthnBackupEligibilityLedger) buildSnapshotLocked() snapshotData {
	devices := make([]BackupDevice, 0, len(l.devices))
	for _, device := range l.devices {
		devices = append(devices, device.view)
	}
	sort.Slice(devices, func(i, j int) bool { return devices[i].ID < devices[j].ID })

	credentials := make([]snapshotCredential, 0, len(l.credentials))
	for _, cred := range l.credentials {
		credentials = append(credentials, snapshotCredential{View: cred.view, CounterArmed: cred.counterArmed})
	}
	sort.Slice(credentials, func(i, j int) bool { return credentials[i].View.ID < credentials[j].View.ID })

	grants := make([]UserVerificationGrant, 0, len(l.grants))
	for _, record := range l.grants {
		grants = append(grants, record.grant)
	}
	sort.Slice(grants, func(i, j int) bool { return grants[i].ID < grants[j].ID })

	nonces := make([]string, 0, len(l.syncNonces))
	for nonce := range l.syncNonces {
		nonces = append(nonces, nonce)
	}
	sort.Strings(nonces)

	return snapshotData{
		Format:      snapshotFormat,
		Version:     snapshotVersion,
		Config:      l.cfg,
		Devices:     devices,
		Credentials: credentials,
		Grants:      grants,
		CloneEvents: append([]CloneEvent(nil), l.cloneEvents...),
		SyncNonces:  nonces,
		GrantSeq:    l.grantSeq,
		Counters:    l.counters,
	}
}

// Snapshot exports devices, credentials, grants, clone evidence, sync nonces,
// configuration and counters.
func (l *WebauthnBackupEligibilityLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	data, err := json.Marshal(l.buildSnapshotLocked())
	if err != nil {
		return nil, fmt.Errorf("encode snapshot: %w", err)
	}
	return data, nil
}

func validateSnapshotData(data *snapshotData) error {
	if data.Format != snapshotFormat || data.Version != snapshotVersion {
		return errors.New("unrecognized snapshot format")
	}
	if err := validateConfig(data.Config); err != nil {
		return err
	}
	if len(data.Devices) > data.Config.MaxDevices {
		return errors.New("device count exceeds configuration")
	}
	deviceIDs := make(map[string]struct{}, len(data.Devices))
	for _, device := range data.Devices {
		if device.ID == "" || device.UserID == "" || device.Syncs < 0 {
			return errors.New("invalid device record")
		}
		if _, dup := deviceIDs[device.ID]; dup {
			return errors.New("duplicate device in snapshot")
		}
		deviceIDs[device.ID] = struct{}{}
	}

	if len(data.Credentials) > data.Config.MaxCredentials {
		return errors.New("credential count exceeds configuration")
	}
	credentialIDs := make(map[string]CredentialStatus, len(data.Credentials))
	for _, item := range data.Credentials {
		cred := item.View
		if cred.ID == "" || cred.UserID == "" || cred.DeviceID == "" {
			return errors.New("invalid credential record")
		}
		if _, dup := credentialIDs[cred.ID]; dup {
			return errors.New("duplicate credential in snapshot")
		}
		device, ok := deviceIDs[cred.DeviceID]
		if !ok {
			return errors.New("credential references unknown device")
		}
		_ = device
		var deviceView *BackupDevice
		for i := range data.Devices {
			if data.Devices[i].ID == cred.DeviceID {
				deviceView = &data.Devices[i]
				break
			}
		}
		if deviceView == nil || deviceView.UserID != cred.UserID {
			return errors.New("credential/device user mismatch")
		}
		if cred.Eligibility != EligibilityIneligible && cred.Eligibility != EligibilityEligible {
			return errors.New("invalid eligibility in snapshot")
		}
		if cred.BackupState != BackupStateNotBackedUp && cred.BackupState != BackupStateBackedUp {
			return errors.New("invalid backup state in snapshot")
		}
		if cred.Eligibility == EligibilityIneligible && cred.BackupState != BackupStateNotBackedUp {
			return errors.New("ineligible credential marked backed up in snapshot")
		}
		if cred.Generation < 1 || cred.Generation > data.Config.MaxGenerations {
			return errors.New("generation out of bounds in snapshot")
		}
		if cred.SignCounter > data.Config.MaxCounterValue || cred.Strikes < 0 {
			return errors.New("counter or strikes out of bounds in snapshot")
		}
		switch cred.Status {
		case CredentialActive:
			if cred.Strikes >= data.Config.CloneStrikeLimit {
				return errors.New("active credential beyond strike limit in snapshot")
			}
		case CredentialQuarantined:
			if cred.Strikes < data.Config.CloneStrikeLimit {
				return errors.New("quarantined credential below strike limit in snapshot")
			}
		case CredentialRevoked:
		default:
			return errors.New("invalid credential status in snapshot")
		}
		credentialIDs[cred.ID] = cred.Status
	}

	if len(data.Grants) > data.Config.MaxUserGrants {
		return errors.New("grant count exceeds configuration")
	}
	grantIDs := make(map[string]struct{}, len(data.Grants))
	for _, grant := range data.Grants {
		if grant.ID == "" || grant.CredentialID == "" {
			return errors.New("invalid grant record")
		}
		if _, dup := grantIDs[grant.ID]; dup {
			return errors.New("duplicate grant in snapshot")
		}
		grantIDs[grant.ID] = struct{}{}
		status, ok := credentialIDs[grant.CredentialID]
		if !ok {
			return errors.New("grant references unknown credential")
		}
		if status == CredentialRevoked {
			return errors.New("outstanding grant for revoked credential")
		}
	}

	if len(data.CloneEvents) > data.Config.MaxCloneEvents {
		return errors.New("clone event count exceeds configuration")
	}
	for _, event := range data.CloneEvents {
		if _, ok := credentialIDs[event.CredentialID]; !ok {
			return errors.New("clone event references unknown credential")
		}
		if event.Reason != CloneReasonCounterRegression && event.Reason != CloneReasonCounterJump {
			return errors.New("invalid clone reason in snapshot")
		}
		if event.Generation < 1 || event.Generation > data.Config.MaxGenerations {
			return errors.New("clone generation out of bounds in snapshot")
		}
		if event.Strikes < 1 || event.ObservedCounter > data.Config.MaxCounterValue || event.ExpectedCounter > data.Config.MaxCounterValue {
			return errors.New("clone event counters out of bounds in snapshot")
		}
	}

	if len(data.SyncNonces) > data.Config.MaxSyncNonces {
		return errors.New("sync nonce count exceeds configuration")
	}
	nonceIDs := make(map[string]struct{}, len(data.SyncNonces))
	for _, nonce := range data.SyncNonces {
		if nonce == "" {
			return errors.New("empty sync nonce in snapshot")
		}
		if _, dup := nonceIDs[nonce]; dup {
			return errors.New("duplicate sync nonce in snapshot")
		}
		nonceIDs[nonce] = struct{}{}
	}

	if data.Counters.Assertions != data.Counters.Accepted+data.Counters.Rejected {
		return errors.New("assertion counters inconsistent in snapshot")
	}
	if data.Counters.Assertions < 0 || data.Counters.Accepted < 0 || data.Counters.Rejected < 0 ||
		data.Counters.Syncs < 0 || data.Counters.SyncRejected < 0 ||
		data.Counters.Quarantined < 0 || data.Counters.Revoked < 0 {
		return errors.New("negative counters in snapshot")
	}
	return nil
}

// Restore validates data completely and then replaces the whole ledger state;
// a malformed snapshot leaves the current state untouched. All decoding and
// validation happens before any field of the live ledger is replaced.
func (l *WebauthnBackupEligibilityLedger) Restore(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(data) == 0 {
		return fmt.Errorf("%w: empty snapshot", ErrBadSnapshot)
	}
	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: decode: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshotData(&snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	devices := make(map[string]*deviceRecord, len(snapshot.Devices))
	for _, device := range snapshot.Devices {
		devices[device.ID] = &deviceRecord{view: device}
	}
	credentials := make(map[string]*credentialRecord, len(snapshot.Credentials))
	for _, item := range snapshot.Credentials {
		credentials[item.View.ID] = &credentialRecord{view: item.View, counterArmed: item.CounterArmed}
	}
	grants := make(map[string]*grantRecord, len(snapshot.Grants))
	for _, grant := range snapshot.Grants {
		grants[grant.ID] = &grantRecord{grant: grant}
	}
	nonces := make(map[string]struct{}, len(snapshot.SyncNonces))
	for _, nonce := range snapshot.SyncNonces {
		nonces[nonce] = struct{}{}
	}

	l.cfg = snapshot.Config
	l.devices = devices
	l.credentials = credentials
	l.grants = grants
	l.cloneEvents = append([]CloneEvent(nil), snapshot.CloneEvents...)
	l.syncNonces = nonces
	l.grantSeq = snapshot.GrantSeq
	l.counters = snapshot.Counters
	return nil
}
