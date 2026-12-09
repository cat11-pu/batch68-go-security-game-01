package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-auth-08"
)

func ledgerConfig() impl.BackupLedgerConfig {
	return impl.BackupLedgerConfig{
		MaxDevices:       8,
		MaxCredentials:   8,
		MaxUserGrants:    32,
		MaxCloneEvents:   16,
		MaxSyncNonces:    16,
		CloneStrikeLimit: 3,
		MaxCounterJump:   100,
		MaxCounterValue:  1 << 20,
		MaxGenerations:   16,
	}
}

func newLedger(t *testing.T, cfg impl.BackupLedgerConfig) *impl.WebauthnBackupEligibilityLedger {
	t.Helper()
	ledger, err := impl.NewWebauthnBackupEligibilityLedger(cfg)
	if err != nil {
		t.Fatalf("NewWebauthnBackupEligibilityLedger() failed: %v", err)
	}
	if ledger == nil {
		t.Fatal("NewWebauthnBackupEligibilityLedger() returned nil without an error")
	}
	return ledger
}

func mustRegisterDevice(t *testing.T, ledger *impl.WebauthnBackupEligibilityLedger, deviceID, userID string) impl.BackupDevice {
	t.Helper()
	device, err := ledger.RegisterDevice(deviceID, userID)
	if err != nil {
		t.Fatalf("RegisterDevice(%q, %q) failed: %v", deviceID, userID, err)
	}
	return device
}

func mustRegisterCredential(t *testing.T, ledger *impl.WebauthnBackupEligibilityLedger, spec impl.CredentialSpec) impl.BackupCredential {
	t.Helper()
	credential, err := ledger.RegisterCredential(spec)
	if err != nil {
		t.Fatalf("RegisterCredential(%q) failed: %v", spec.ID, err)
	}
	return credential
}

func mustGrant(t *testing.T, ledger *impl.WebauthnBackupEligibilityLedger, credentialID string) impl.UserVerificationGrant {
	t.Helper()
	grant, err := ledger.ProveUserVerification(credentialID)
	if err != nil {
		t.Fatalf("ProveUserVerification(%q) failed: %v", credentialID, err)
	}
	if grant.ID == "" {
		t.Fatalf("ProveUserVerification(%q) returned an empty grant id", credentialID)
	}
	return grant
}

func mustAssert(t *testing.T, ledger *impl.WebauthnBackupEligibilityLedger, evidence impl.AssertionEvidence) impl.AssertionReceipt {
	t.Helper()
	receipt, err := ledger.Assert(evidence)
	if err != nil {
		t.Fatalf("Assert(%q) failed: %v", evidence.CredentialID, err)
	}
	return receipt
}

func mustSync(t *testing.T, ledger *impl.WebauthnBackupEligibilityLedger, envelope impl.SyncEnvelope) impl.BackupCredential {
	t.Helper()
	credential, err := ledger.SyncBackupState(envelope)
	if err != nil {
		t.Fatalf("SyncBackupState(%q) failed: %v", envelope.CredentialID, err)
	}
	return credential
}

func currentCredential(t *testing.T, ledger *impl.WebauthnBackupEligibilityLedger, credentialID string) impl.BackupCredential {
	t.Helper()
	credential, err := ledger.Credential(credentialID)
	if err != nil {
		t.Fatalf("Credential(%q) failed: %v", credentialID, err)
	}
	return credential
}

func currentDevice(t *testing.T, ledger *impl.WebauthnBackupEligibilityLedger, deviceID string) impl.BackupDevice {
	t.Helper()
	device, err := ledger.Device(deviceID)
	if err != nil {
		t.Fatalf("Device(%q) failed: %v", deviceID, err)
	}
	return device
}

func ledgerStats(t *testing.T, ledger *impl.WebauthnBackupEligibilityLedger) impl.BackupLedgerStats {
	t.Helper()
	stats, err := ledger.Stats()
	if err != nil {
		t.Fatalf("Stats() failed: %v", err)
	}
	return stats
}

func cloneEvents(t *testing.T, ledger *impl.WebauthnBackupEligibilityLedger, credentialID string) []impl.CloneEvent {
	t.Helper()
	events, err := ledger.CloneEvents(credentialID)
	if err != nil {
		t.Fatalf("CloneEvents(%q) failed: %v", credentialID, err)
	}
	return events
}

func wantLedgerError(t *testing.T, err error, target error, context string) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("%s: error = %v, want %v", context, err, target)
	}
}

func eligibleSpec(credentialID, userID, deviceID string) impl.CredentialSpec {
	return impl.CredentialSpec{
		ID:          credentialID,
		UserID:      userID,
		DeviceID:    deviceID,
		Eligibility: impl.EligibilityEligible,
		BackupState: impl.BackupStateNotBackedUp,
	}
}

func ineligibleSpec(credentialID, userID, deviceID string) impl.CredentialSpec {
	return impl.CredentialSpec{
		ID:          credentialID,
		UserID:      userID,
		DeviceID:    deviceID,
		Eligibility: impl.EligibilityIneligible,
		BackupState: impl.BackupStateNotBackedUp,
	}
}

func syncEnvelope(credentialID, deviceID string, generation uint64, state impl.BackupState, nonce string) impl.SyncEnvelope {
	return impl.SyncEnvelope{
		CredentialID:       credentialID,
		DeviceID:           deviceID,
		ExpectedGeneration: generation,
		NextBackupState:    state,
		Nonce:              nonce,
	}
}

func TestBackupLedgerConfigBounds(t *testing.T) {
	valid := ledgerConfig()
	ledger := newLedger(t, valid)
	got, err := ledger.Config()
	if err != nil {
		t.Fatalf("Config() failed: %v", err)
	}
	if got != valid {
		t.Fatalf("Config() = %+v, want %+v", got, valid)
	}

	modify := func(apply func(*impl.BackupLedgerConfig)) impl.BackupLedgerConfig {
		cfg := valid
		apply(&cfg)
		return cfg
	}
	badConfigs := []struct {
		name string
		cfg  impl.BackupLedgerConfig
	}{
		{"MaxDevices zero", modify(func(c *impl.BackupLedgerConfig) { c.MaxDevices = 0 })},
		{"MaxDevices negative", modify(func(c *impl.BackupLedgerConfig) { c.MaxDevices = -1 })},
		{"MaxDevices high", modify(func(c *impl.BackupLedgerConfig) { c.MaxDevices = 4097 })},
		{"MaxCredentials zero", modify(func(c *impl.BackupLedgerConfig) { c.MaxCredentials = 0 })},
		{"MaxCredentials negative", modify(func(c *impl.BackupLedgerConfig) { c.MaxCredentials = -1 })},
		{"MaxCredentials high", modify(func(c *impl.BackupLedgerConfig) { c.MaxCredentials = 1000001 })},
		{"MaxUserGrants zero", modify(func(c *impl.BackupLedgerConfig) { c.MaxUserGrants = 0 })},
		{"MaxUserGrants negative", modify(func(c *impl.BackupLedgerConfig) { c.MaxUserGrants = -1 })},
		{"MaxUserGrants high", modify(func(c *impl.BackupLedgerConfig) { c.MaxUserGrants = 1000001 })},
		{"MaxCloneEvents zero", modify(func(c *impl.BackupLedgerConfig) { c.MaxCloneEvents = 0 })},
		{"MaxCloneEvents negative", modify(func(c *impl.BackupLedgerConfig) { c.MaxCloneEvents = -1 })},
		{"MaxCloneEvents high", modify(func(c *impl.BackupLedgerConfig) { c.MaxCloneEvents = 100001 })},
		{"MaxSyncNonces zero", modify(func(c *impl.BackupLedgerConfig) { c.MaxSyncNonces = 0 })},
		{"MaxSyncNonces negative", modify(func(c *impl.BackupLedgerConfig) { c.MaxSyncNonces = -1 })},
		{"MaxSyncNonces high", modify(func(c *impl.BackupLedgerConfig) { c.MaxSyncNonces = 1000001 })},
		{"CloneStrikeLimit zero", modify(func(c *impl.BackupLedgerConfig) { c.CloneStrikeLimit = 0 })},
		{"CloneStrikeLimit negative", modify(func(c *impl.BackupLedgerConfig) { c.CloneStrikeLimit = -1 })},
		{"CloneStrikeLimit high", modify(func(c *impl.BackupLedgerConfig) { c.CloneStrikeLimit = 65 })},
		{"MaxCounterJump zero", modify(func(c *impl.BackupLedgerConfig) { c.MaxCounterJump = 0 })},
		{"MaxCounterJump high", modify(func(c *impl.BackupLedgerConfig) { c.MaxCounterJump = 1<<20 + 1 })},
		{"MaxCounterValue zero", modify(func(c *impl.BackupLedgerConfig) { c.MaxCounterValue = 0 })},
		{"MaxCounterValue below jump", modify(func(c *impl.BackupLedgerConfig) { c.MaxCounterValue = c.MaxCounterJump - 1 })},
		{"MaxCounterValue high", modify(func(c *impl.BackupLedgerConfig) { c.MaxCounterValue = 1<<31 + 1 })},
		{"MaxGenerations zero", modify(func(c *impl.BackupLedgerConfig) { c.MaxGenerations = 0 })},
		{"MaxGenerations one", modify(func(c *impl.BackupLedgerConfig) { c.MaxGenerations = 1 })},
		{"MaxGenerations high", modify(func(c *impl.BackupLedgerConfig) { c.MaxGenerations = 1<<20 + 1 })},
	}
	for _, testCase := range badConfigs {
		if _, err := impl.NewWebauthnBackupEligibilityLedger(testCase.cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("%s: error = %v, want ErrInvalidConfig", testCase.name, err)
		}
	}

	boundary := impl.BackupLedgerConfig{
		MaxDevices:       4096,
		MaxCredentials:   1000000,
		MaxUserGrants:    1000000,
		MaxCloneEvents:   100000,
		MaxSyncNonces:    1000000,
		CloneStrikeLimit: 64,
		MaxCounterJump:   1 << 20,
		MaxCounterValue:  1 << 31,
		MaxGenerations:   1 << 20,
	}
	boundaryLedger, err := impl.NewWebauthnBackupEligibilityLedger(boundary)
	if err != nil {
		t.Fatalf("boundary configuration rejected: %v", err)
	}
	if boundaryLedger == nil {
		t.Fatal("boundary configuration returned a nil ledger")
	}
	got, err = boundaryLedger.Config()
	if err != nil {
		t.Fatalf("boundary Config() failed: %v", err)
	}
	if got != boundary {
		t.Fatalf("boundary Config() = %+v, want %+v", got, boundary)
	}
}

func TestRegisterDeviceValidationAndLimits(t *testing.T) {
	cfg := ledgerConfig()
	cfg.MaxDevices = 2
	ledger := newLedger(t, cfg)

	if _, err := ledger.RegisterDevice("", "alice"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank device id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := ledger.RegisterDevice("dev-1", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank user id error = %v, want ErrInvalidRequest", err)
	}

	device := mustRegisterDevice(t, ledger, "dev-1", "alice")
	if device.ID != "dev-1" || device.UserID != "alice" || device.Syncs != 0 {
		t.Fatalf("device = %+v, want dev-1/alice with no syncs", device)
	}
	if _, err := ledger.RegisterDevice("dev-1", "alice"); !errors.Is(err, impl.ErrDeviceExists) {
		t.Fatalf("duplicate device error = %v, want ErrDeviceExists", err)
	}
	mustRegisterDevice(t, ledger, "dev-2", "alice")
	if _, err := ledger.RegisterDevice("dev-3", "alice"); !errors.Is(err, impl.ErrDeviceLimit) {
		t.Fatalf("device limit error = %v, want ErrDeviceLimit", err)
	}

	view := currentDevice(t, ledger, "dev-1")
	if view != device {
		t.Fatalf("Device(dev-1) = %+v, want %+v", view, device)
	}
	if _, err := ledger.Device("dev-ghost"); !errors.Is(err, impl.ErrDeviceUnknown) {
		t.Fatalf("unknown device error = %v, want ErrDeviceUnknown", err)
	}
	if _, err := ledger.Device(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank Device() error = %v, want ErrInvalidRequest", err)
	}
	if stats := ledgerStats(t, ledger); stats.Devices != 2 {
		t.Fatalf("Devices = %d, want 2", stats.Devices)
	}
}

func TestCredentialRegistrationValidation(t *testing.T) {
	cfg := ledgerConfig()
	cfg.MaxDevices = 3
	cfg.MaxCredentials = 2
	ledger := newLedger(t, cfg)
	mustRegisterDevice(t, ledger, "dev-a", "alice")
	mustRegisterDevice(t, ledger, "dev-b", "bob")

	if _, err := ledger.RegisterCredential(impl.CredentialSpec{
		ID: "", UserID: "alice", DeviceID: "dev-a",
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp,
	}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank credential id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := ledger.RegisterCredential(impl.CredentialSpec{
		ID: "cred-x", UserID: "", DeviceID: "dev-a",
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp,
	}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank user id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := ledger.RegisterCredential(impl.CredentialSpec{
		ID: "cred-x", UserID: "alice", DeviceID: "",
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp,
	}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank device id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := ledger.RegisterCredential(eligibleSpec("cred-x", "alice", "dev-ghost")); !errors.Is(err, impl.ErrDeviceUnknown) {
		t.Fatalf("unknown device error = %v, want ErrDeviceUnknown", err)
	}
	if _, err := ledger.RegisterCredential(eligibleSpec("cred-x", "alice", "dev-b")); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("foreign device error = %v, want ErrDeviceMismatch", err)
	}
	if _, err := ledger.RegisterCredential(impl.CredentialSpec{
		ID: "cred-x", UserID: "alice", DeviceID: "dev-a",
		Eligibility: impl.EligibilityUnknown, BackupState: impl.BackupStateNotBackedUp,
	}); !errors.Is(err, impl.ErrEligibilityInvalid) {
		t.Fatalf("unknown eligibility error = %v, want ErrEligibilityInvalid", err)
	}
	if _, err := ledger.RegisterCredential(impl.CredentialSpec{
		ID: "cred-x", UserID: "alice", DeviceID: "dev-a",
		Eligibility: impl.BackupEligibility(99), BackupState: impl.BackupStateNotBackedUp,
	}); !errors.Is(err, impl.ErrEligibilityInvalid) {
		t.Fatalf("out of range eligibility error = %v, want ErrEligibilityInvalid", err)
	}
	if _, err := ledger.RegisterCredential(impl.CredentialSpec{
		ID: "cred-x", UserID: "alice", DeviceID: "dev-a",
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateUnknown,
	}); !errors.Is(err, impl.ErrBackupStateInvalid) {
		t.Fatalf("unknown backup state error = %v, want ErrBackupStateInvalid", err)
	}
	if _, err := ledger.RegisterCredential(impl.CredentialSpec{
		ID: "cred-x", UserID: "alice", DeviceID: "dev-a",
		Eligibility: impl.EligibilityIneligible, BackupState: impl.BackupStateBackedUp,
	}); !errors.Is(err, impl.ErrBackupStateInvalid) {
		t.Fatalf("ineligible backed up error = %v, want ErrBackupStateInvalid", err)
	}

	first := mustRegisterCredential(t, ledger, ineligibleSpec("cred-1", "alice", "dev-a"))
	if first.Generation != 1 || first.SignCounter != 0 || first.Strikes != 0 || first.Status != impl.CredentialActive {
		t.Fatalf("first credential = %+v, want a fresh active generation 1 credential", first)
	}
	if first.Eligibility != impl.EligibilityIneligible || first.BackupState != impl.BackupStateNotBackedUp {
		t.Fatalf("first credential flags = %+v, want ineligible and not backed up", first)
	}
	second := mustRegisterCredential(t, ledger, impl.CredentialSpec{
		ID: "cred-2", UserID: "bob", DeviceID: "dev-b",
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateBackedUp,
	})
	if second.BackupState != impl.BackupStateBackedUp {
		t.Fatalf("second credential backup state = %v, want backed up", second.BackupState)
	}

	if _, err := ledger.RegisterCredential(ineligibleSpec("cred-1", "alice", "dev-a")); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate credential at limit error = %v, want ErrCredentialExists", err)
	}
	if _, err := ledger.RegisterCredential(eligibleSpec("cred-3", "alice", "dev-a")); !errors.Is(err, impl.ErrCredentialLimit) {
		t.Fatalf("credential limit error = %v, want ErrCredentialLimit", err)
	}
	if stats := ledgerStats(t, ledger); stats.Credentials != 2 {
		t.Fatalf("Credentials = %d, want 2", stats.Credentials)
	}
}

func TestCredentialAndDeviceViewsAreSnapshots(t *testing.T) {
	ledger := newLedger(t, ledgerConfig())
	device := mustRegisterDevice(t, ledger, "dev-1", "alice")
	credential := mustRegisterCredential(t, ledger, eligibleSpec("cred-1", "alice", "dev-1"))

	device.ID = "tampered"
	device.UserID = "tampered"
	device.Syncs = 99
	storedDevice := currentDevice(t, ledger, "dev-1")
	if storedDevice.ID != "dev-1" || storedDevice.UserID != "alice" || storedDevice.Syncs != 0 {
		t.Fatalf("Device() exposed mutable state: %+v", storedDevice)
	}

	credential.ID = "tampered"
	credential.UserID = "tampered"
	credential.BackupState = impl.BackupStateBackedUp
	credential.Generation = 99
	credential.SignCounter = 99
	credential.Status = impl.CredentialRevoked
	storedCredential := currentCredential(t, ledger, "cred-1")
	if storedCredential.ID != "cred-1" || storedCredential.UserID != "alice" ||
		storedCredential.BackupState != impl.BackupStateNotBackedUp ||
		storedCredential.Generation != 1 || storedCredential.SignCounter != 0 ||
		storedCredential.Status != impl.CredentialActive {
		t.Fatalf("Credential() exposed mutable state: %+v", storedCredential)
	}
	if storedCredential.Eligibility != impl.EligibilityEligible || storedCredential.DeviceID != "dev-1" {
		t.Fatalf("stored credential identity = %+v", storedCredential)
	}

	if _, err := ledger.Credential(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank Credential() error = %v, want ErrInvalidRequest", err)
	}
	if _, err := ledger.Credential("cred-ghost"); !errors.Is(err, impl.ErrCredentialUnknown) {
		t.Fatalf("unknown credential error = %v, want ErrCredentialUnknown", err)
	}
	if stats := ledgerStats(t, ledger); stats.Devices != 1 || stats.Credentials != 1 {
		t.Fatalf("stats = %+v, want one device and one credential", stats)
	}
}

func TestUserVerificationPrecondition(t *testing.T) {
	cfg := ledgerConfig()
	cfg.MaxUserGrants = 2
	ledger := newLedger(t, cfg)
	mustRegisterDevice(t, ledger, "dev-1", "alice")
	mustRegisterCredential(t, ledger, eligibleSpec("cred-a", "alice", "dev-1"))
	mustRegisterCredential(t, ledger, eligibleSpec("cred-b", "alice", "dev-1"))

	if _, err := ledger.ProveUserVerification(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank ProveUserVerification error = %v, want ErrInvalidRequest", err)
	}
	if _, err := ledger.ProveUserVerification("cred-ghost"); !errors.Is(err, impl.ErrCredentialUnknown) {
		t.Fatalf("unknown ProveUserVerification error = %v, want ErrCredentialUnknown", err)
	}

	missing := impl.AssertionEvidence{
		CredentialID: "cred-a", DeviceID: "dev-1", SignCounter: 1,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
	}
	if _, err := ledger.Assert(missing); !errors.Is(err, impl.ErrUserVerificationRequired) {
		t.Fatalf("missing grant error = %v, want ErrUserVerificationRequired", err)
	}
	forged := missing
	forged.GrantID = "uv-forged"
	if _, err := ledger.Assert(forged); !errors.Is(err, impl.ErrUserVerificationInvalid) {
		t.Fatalf("forged grant error = %v, want ErrUserVerificationInvalid", err)
	}

	grantA := mustGrant(t, ledger, "cred-a")
	grantB := mustGrant(t, ledger, "cred-b")
	wrongCredential := missing
	wrongCredential.GrantID = grantB.ID
	if _, err := ledger.Assert(wrongCredential); !errors.Is(err, impl.ErrUserVerificationInvalid) {
		t.Fatalf("grant for another credential error = %v, want ErrUserVerificationInvalid", err)
	}
	if _, err := ledger.ProveUserVerification("cred-a"); !errors.Is(err, impl.ErrUserVerificationLimit) {
		t.Fatalf("grant limit error = %v, want ErrUserVerificationLimit", err)
	}

	valid := missing
	valid.GrantID = grantA.ID
	receipt := mustAssert(t, ledger, valid)
	if !receipt.Accepted || receipt.SignCounter != 1 || receipt.Generation != 1 || receipt.BackupState != impl.BackupStateNotBackedUp {
		t.Fatalf("receipt = %+v, want an accepted generation 1 counter 1 assertion", receipt)
	}
	replay := valid
	replay.SignCounter = 2
	if _, err := ledger.Assert(replay); !errors.Is(err, impl.ErrUserVerificationInvalid) {
		t.Fatalf("grant replay error = %v, want ErrUserVerificationInvalid", err)
	}
	if got := currentCredential(t, ledger, "cred-a").SignCounter; got != 1 {
		t.Fatalf("counter after replay = %d, want 1", got)
	}
	if stats := ledgerStats(t, ledger); stats.OutstandingGrants != 1 {
		t.Fatalf("outstanding grants = %d, want 1", stats.OutstandingGrants)
	}

	grantA2 := mustGrant(t, ledger, "cred-a")
	if stats := ledgerStats(t, ledger); stats.OutstandingGrants != 2 {
		t.Fatalf("outstanding grants = %d, want 2", stats.OutstandingGrants)
	}
	if _, err := ledger.ProveUserVerification("cred-b"); !errors.Is(err, impl.ErrUserVerificationLimit) {
		t.Fatalf("second grant limit error = %v, want ErrUserVerificationLimit", err)
	}
	valid.GrantID = grantA2.ID
	valid.SignCounter = 2
	second := mustAssert(t, ledger, valid)
	if !second.Accepted || second.SignCounter != 2 {
		t.Fatalf("second receipt = %+v, want accepted counter 2", second)
	}
	grantB2 := mustGrant(t, ledger, "cred-b")

	validB := impl.AssertionEvidence{
		CredentialID: "cred-b", DeviceID: "dev-1", SignCounter: 1,
		GrantID: grantB.ID, Eligibility: impl.EligibilityEligible,
		BackupState: impl.BackupStateNotBackedUp, Generation: 1,
	}
	mustAssert(t, ledger, validB)
	validB.GrantID = grantB2.ID
	validB.SignCounter = 2
	mustAssert(t, ledger, validB)

	stats := ledgerStats(t, ledger)
	if stats.Assertions != 8 || stats.AssertionsAccepted != 4 || stats.AssertionsRejected != 4 {
		t.Fatalf("assertion stats = %+v, want 8 assertions with 4 accepted and 4 rejected", stats)
	}
	if stats.OutstandingGrants != 0 {
		t.Fatalf("outstanding grants = %d, want 0", stats.OutstandingGrants)
	}
	if got := currentCredential(t, ledger, "cred-a").SignCounter; got != 2 {
		t.Fatalf("cred-a counter = %d, want 2", got)
	}
	if got := currentCredential(t, ledger, "cred-b").SignCounter; got != 2 {
		t.Fatalf("cred-b counter = %d, want 2", got)
	}
}

func TestGenerationRenewalAndRevocation(t *testing.T) {
	cfg := ledgerConfig()
	cfg.MaxGenerations = 3
	ledger := newLedger(t, cfg)
	mustRegisterDevice(t, ledger, "dev-1", "alice")
	mustRegisterCredential(t, ledger, eligibleSpec("cred-1", "alice", "dev-1"))

	grant := mustGrant(t, ledger, "cred-1")
	first := impl.AssertionEvidence{
		CredentialID: "cred-1", DeviceID: "dev-1", GrantID: grant.ID, SignCounter: 40,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
	}
	mustAssert(t, ledger, first)

	synced := mustSync(t, ledger, syncEnvelope("cred-1", "dev-1", 1, impl.BackupStateBackedUp, "nonce-1"))
	if synced.Generation != 2 || synced.BackupState != impl.BackupStateBackedUp {
		t.Fatalf("synced credential = %+v, want generation 2 backed up", synced)
	}

	staleGrant := mustGrant(t, ledger, "cred-1")
	stale := impl.AssertionEvidence{
		CredentialID: "cred-1", DeviceID: "dev-1", GrantID: staleGrant.ID, SignCounter: 41,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
	}
	if _, err := ledger.Assert(stale); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("stale generation error = %v, want ErrGenerationStale", err)
	}

	renewed, err := ledger.RenewCredential("cred-1", "dev-1")
	if err != nil {
		t.Fatalf("RenewCredential() failed: %v", err)
	}
	if renewed.Generation != 3 || renewed.SignCounter != 0 || renewed.BackupState != impl.BackupStateNotBackedUp || renewed.Status != impl.CredentialActive {
		t.Fatalf("renewed credential = %+v, want generation 3 with a reset counter", renewed)
	}

	if _, err := ledger.RenewCredential("cred-1", "dev-1"); !errors.Is(err, impl.ErrGenerationLimit) {
		t.Fatalf("generation limit error = %v, want ErrGenerationLimit", err)
	}
	if got := currentCredential(t, ledger, "cred-1").Generation; got != 3 {
		t.Fatalf("generation after rejected renewal = %d, want 3", got)
	}

	oldGrant := impl.AssertionEvidence{
		CredentialID: "cred-1", DeviceID: "dev-1", GrantID: staleGrant.ID, SignCounter: 1,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 3,
	}
	if _, err := ledger.Assert(oldGrant); !errors.Is(err, impl.ErrUserVerificationInvalid) {
		t.Fatalf("grant after renewal error = %v, want ErrUserVerificationInvalid", err)
	}

	newGrant := mustGrant(t, ledger, "cred-1")
	afterRenewal := oldGrant
	afterRenewal.GrantID = newGrant.ID
	afterRenewal.SignCounter = 5
	receipt := mustAssert(t, ledger, afterRenewal)
	if receipt.SignCounter != 5 || receipt.Generation != 3 {
		t.Fatalf("post renewal receipt = %+v, want generation 3 counter 5", receipt)
	}

	if err := ledger.RevokeCredential("cred-1"); err != nil {
		t.Fatalf("RevokeCredential() failed: %v", err)
	}
	revoked := currentCredential(t, ledger, "cred-1")
	if revoked.Status != impl.CredentialRevoked {
		t.Fatalf("revoked status = %v, want revoked", revoked.Status)
	}
	if err := ledger.RevokeCredential("cred-1"); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("second revocation error = %v, want ErrCredentialRevoked", err)
	}
	if err := ledger.RevokeCredential(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank revocation error = %v, want ErrInvalidRequest", err)
	}
	if err := ledger.RevokeCredential("cred-ghost"); !errors.Is(err, impl.ErrCredentialUnknown) {
		t.Fatalf("unknown revocation error = %v, want ErrCredentialUnknown", err)
	}

	revokedEvidence := impl.AssertionEvidence{
		CredentialID: "cred-1", DeviceID: "dev-1", GrantID: "uv-any", SignCounter: 6,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 3,
	}
	if _, err := ledger.Assert(revokedEvidence); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("assertion on revoked credential error = %v, want ErrCredentialRevoked", err)
	}
	if _, err := ledger.ProveUserVerification("cred-1"); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("grant on revoked credential error = %v, want ErrCredentialRevoked", err)
	}
	if _, err := ledger.SyncBackupState(syncEnvelope("cred-1", "dev-1", 3, impl.BackupStateBackedUp, "nonce-r")); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("sync on revoked credential error = %v, want ErrCredentialRevoked", err)
	}
	if _, err := ledger.RenewCredential("cred-1", "dev-1"); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("renewal on revoked credential error = %v, want ErrCredentialRevoked", err)
	}
	if stats := ledgerStats(t, ledger); stats.Revoked != 1 {
		t.Fatalf("Revoked = %d, want 1", stats.Revoked)
	}
}

func TestSignatureCounterMonotonicity(t *testing.T) {
	cfg := ledgerConfig()
	cfg.CloneStrikeLimit = 4
	ledger := newLedger(t, cfg)
	mustRegisterDevice(t, ledger, "dev-1", "alice")
	mustRegisterCredential(t, ledger, eligibleSpec("cred-1", "alice", "dev-1"))

	evidence := func(grantID string, counter uint32) impl.AssertionEvidence {
		return impl.AssertionEvidence{
			CredentialID: "cred-1", DeviceID: "dev-1", GrantID: grantID, SignCounter: counter,
			Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
		}
	}

	grant1 := mustGrant(t, ledger, "cred-1")
	first := mustAssert(t, ledger, evidence(grant1.ID, 0))
	if first.SignCounter != 0 {
		t.Fatalf("zero counter receipt = %+v, want counter 0", first)
	}
	grant2 := mustGrant(t, ledger, "cred-1")
	mustAssert(t, ledger, evidence(grant2.ID, 0))
	grant3 := mustGrant(t, ledger, "cred-1")
	mustAssert(t, ledger, evidence(grant3.ID, 1))

	grant4 := mustGrant(t, ledger, "cred-1")
	if _, err := ledger.Assert(evidence(grant4.ID, 1)); !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("equal counter error = %v, want ErrCounterRegression", err)
	}
	if got := currentCredential(t, ledger, "cred-1"); got.SignCounter != 1 || got.Strikes != 1 {
		t.Fatalf("credential after equal counter = %+v, want counter 1 and one strike", got)
	}
	mustAssert(t, ledger, evidence(grant4.ID, 2))

	grant5 := mustGrant(t, ledger, "cred-1")
	if _, err := ledger.Assert(evidence(grant5.ID, 1)); !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("lower counter error = %v, want ErrCounterRegression", err)
	}
	mustAssert(t, ledger, evidence(grant5.ID, 3))

	grant6 := mustGrant(t, ledger, "cred-1")
	if _, err := ledger.Assert(evidence(grant6.ID, 0)); !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("zero after positive counter error = %v, want ErrCounterRegression", err)
	}
	mustAssert(t, ledger, evidence(grant6.ID, 4))

	final := currentCredential(t, ledger, "cred-1")
	if final.SignCounter != 4 || final.Strikes != 3 || final.Status != impl.CredentialActive {
		t.Fatalf("final credential = %+v, want counter 4, three strikes and active", final)
	}
	events := cloneEvents(t, ledger, "cred-1")
	if len(events) != 3 {
		t.Fatalf("clone events = %d, want 3", len(events))
	}
	wantObserved := []uint32{1, 1, 0}
	wantExpected := []uint32{1, 2, 3}
	for index, event := range events {
		if event.Reason != impl.CloneReasonCounterRegression || event.CredentialID != "cred-1" ||
			event.Generation != 1 || event.DeviceID != "dev-1" {
			t.Fatalf("event %d = %+v, want a generation 1 regression event", index, event)
		}
		if event.ObservedCounter != wantObserved[index] || event.ExpectedCounter != wantExpected[index] {
			t.Fatalf("event %d counters = %d/%d, want %d/%d", index,
				event.ObservedCounter, event.ExpectedCounter, wantObserved[index], wantExpected[index])
		}
		if event.Strikes != index+1 {
			t.Fatalf("event %d strikes = %d, want %d", index, event.Strikes, index+1)
		}
	}
	stats := ledgerStats(t, ledger)
	if stats.Assertions != 9 || stats.AssertionsAccepted != 6 || stats.AssertionsRejected != 3 {
		t.Fatalf("assertion stats = %+v, want 9/6/3", stats)
	}
	if stats.CloneEvents != 3 || stats.OutstandingGrants != 0 {
		t.Fatalf("clone/grant stats = %+v, want 3 clone events and no outstanding grants", stats)
	}
}

func TestCounterJumpAndCeilingBoundaries(t *testing.T) {
	cfg := ledgerConfig()
	cfg.MaxCounterJump = 10
	cfg.MaxCounterValue = 100000
	cfg.CloneStrikeLimit = 5
	cfg.MaxCloneEvents = 8
	ledger := newLedger(t, cfg)
	mustRegisterDevice(t, ledger, "dev-1", "alice")
	mustRegisterCredential(t, ledger, eligibleSpec("cred-1", "alice", "dev-1"))

	evidence := func(grantID string, counter uint32) impl.AssertionEvidence {
		return impl.AssertionEvidence{
			CredentialID: "cred-1", DeviceID: "dev-1", GrantID: grantID, SignCounter: counter,
			Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
		}
	}

	grant1 := mustGrant(t, ledger, "cred-1")
	mustAssert(t, ledger, evidence(grant1.ID, 500))
	grant2 := mustGrant(t, ledger, "cred-1")
	mustAssert(t, ledger, evidence(grant2.ID, 510))

	grant3 := mustGrant(t, ledger, "cred-1")
	if _, err := ledger.Assert(evidence(grant3.ID, 521)); !errors.Is(err, impl.ErrCounterJump) {
		t.Fatalf("counter jump error = %v, want ErrCounterJump", err)
	}
	if got := currentCredential(t, ledger, "cred-1"); got.SignCounter != 510 || got.Strikes != 1 {
		t.Fatalf("credential after jump = %+v, want counter 510 and one strike", got)
	}
	mustAssert(t, ledger, evidence(grant3.ID, 520))

	grant4 := mustGrant(t, ledger, "cred-1")
	if _, err := ledger.Assert(evidence(grant4.ID, 100001)); !errors.Is(err, impl.ErrCounterCeiling) {
		t.Fatalf("counter ceiling error = %v, want ErrCounterCeiling", err)
	}
	afterCeiling := currentCredential(t, ledger, "cred-1")
	if afterCeiling.SignCounter != 520 || afterCeiling.Strikes != 1 {
		t.Fatalf("credential after ceiling = %+v, want counter 520 and one strike", afterCeiling)
	}
	if events := cloneEvents(t, ledger, "cred-1"); len(events) != 1 {
		t.Fatalf("clone events after ceiling = %d, want 1", len(events))
	}
	mustAssert(t, ledger, evidence(grant4.ID, 530))

	final := currentCredential(t, ledger, "cred-1")
	if final.SignCounter != 530 || final.Strikes != 1 || final.Status != impl.CredentialActive {
		t.Fatalf("final credential = %+v, want counter 530, one strike and active", final)
	}
	events := cloneEvents(t, ledger, "cred-1")
	if len(events) != 1 {
		t.Fatalf("clone events = %d, want 1", len(events))
	}
	if events[0].Reason != impl.CloneReasonCounterJump || events[0].ObservedCounter != 521 || events[0].ExpectedCounter != 510 {
		t.Fatalf("jump event = %+v, want observed 521 against 510", events[0])
	}
	stats := ledgerStats(t, ledger)
	if stats.Assertions != 6 || stats.AssertionsAccepted != 4 || stats.AssertionsRejected != 2 {
		t.Fatalf("assertion stats = %+v, want 6/4/2", stats)
	}
}

func TestCloneEvidenceQuarantinesCredential(t *testing.T) {
	cfg := ledgerConfig()
	cfg.CloneStrikeLimit = 2
	ledger := newLedger(t, cfg)
	mustRegisterDevice(t, ledger, "dev-1", "alice")
	mustRegisterCredential(t, ledger, eligibleSpec("cred-1", "alice", "dev-1"))

	grant := mustGrant(t, ledger, "cred-1")
	evidence := impl.AssertionEvidence{
		CredentialID: "cred-1", DeviceID: "dev-1", GrantID: grant.ID, SignCounter: 50,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
	}
	mustAssert(t, ledger, evidence)
	evidence.GrantID = mustGrant(t, ledger, "cred-1").ID

	if _, err := ledger.Assert(evidence); !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("first clone evidence error = %v, want ErrCounterRegression", err)
	}
	afterFirst := currentCredential(t, ledger, "cred-1")
	if afterFirst.Strikes != 1 || afterFirst.Status != impl.CredentialActive {
		t.Fatalf("credential after first strike = %+v, want one strike and active", afterFirst)
	}
	evidence.SignCounter = 49
	if _, err := ledger.Assert(evidence); !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("second clone evidence error = %v, want ErrCounterRegression", err)
	}
	afterSecond := currentCredential(t, ledger, "cred-1")
	if afterSecond.Strikes != 2 || afterSecond.Status != impl.CredentialQuarantined {
		t.Fatalf("credential after second strike = %+v, want two strikes and quarantined", afterSecond)
	}
	events := cloneEvents(t, ledger, "cred-1")
	if len(events) != 2 || events[0].Strikes != 1 || events[1].Strikes != 2 {
		t.Fatalf("clone events = %+v, want two events with strikes 1 and 2", events)
	}

	if _, err := ledger.ProveUserVerification("cred-1"); !errors.Is(err, impl.ErrCredentialQuarantined) {
		t.Fatalf("grant on quarantined credential error = %v, want ErrCredentialQuarantined", err)
	}
	evidence.SignCounter = 51
	if _, err := ledger.Assert(evidence); !errors.Is(err, impl.ErrCredentialQuarantined) {
		t.Fatalf("assertion on quarantined credential error = %v, want ErrCredentialQuarantined", err)
	}
	if _, err := ledger.SyncBackupState(syncEnvelope("cred-1", "dev-1", 1, impl.BackupStateBackedUp, "nonce-q")); !errors.Is(err, impl.ErrCredentialQuarantined) {
		t.Fatalf("sync on quarantined credential error = %v, want ErrCredentialQuarantined", err)
	}
	if _, err := ledger.RenewCredential("cred-1", "dev-1"); !errors.Is(err, impl.ErrCredentialQuarantined) {
		t.Fatalf("renewal on quarantined credential error = %v, want ErrCredentialQuarantined", err)
	}

	stats := ledgerStats(t, ledger)
	if stats.Quarantined != 1 || stats.CloneEvents != 2 {
		t.Fatalf("quarantine stats = %+v, want one quarantine and two events", stats)
	}

	if err := ledger.RevokeCredential("cred-1"); err != nil {
		t.Fatalf("RevokeCredential() on quarantined credential failed: %v", err)
	}
	revokedEvidence := evidence
	revokedEvidence.GrantID = "uv-any"
	revokedEvidence.SignCounter = 52
	if _, err := ledger.Assert(revokedEvidence); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("assertion on revoked quarantined credential error = %v, want ErrCredentialRevoked", err)
	}
	finalStats := ledgerStats(t, ledger)
	if finalStats.Revoked != 1 || finalStats.Quarantined != 1 {
		t.Fatalf("final stats = %+v, want one revoked and one quarantined", finalStats)
	}
	if finalStats.Assertions != 5 || finalStats.AssertionsAccepted != 1 || finalStats.AssertionsRejected != 4 {
		t.Fatalf("final assertion stats = %+v, want 5/1/4", finalStats)
	}
}

func TestCloneLedgerCapacityIsStrict(t *testing.T) {
	cfg := ledgerConfig()
	cfg.MaxCloneEvents = 1
	cfg.CloneStrikeLimit = 5
	ledger := newLedger(t, cfg)
	mustRegisterDevice(t, ledger, "dev-1", "alice")
	mustRegisterCredential(t, ledger, eligibleSpec("cred-a", "alice", "dev-1"))
	mustRegisterCredential(t, ledger, eligibleSpec("cred-b", "alice", "dev-1"))

	grantA1 := mustGrant(t, ledger, "cred-a")
	mustAssert(t, ledger, impl.AssertionEvidence{
		CredentialID: "cred-a", DeviceID: "dev-1", GrantID: grantA1.ID, SignCounter: 10,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
	})
	grantB1 := mustGrant(t, ledger, "cred-b")
	mustAssert(t, ledger, impl.AssertionEvidence{
		CredentialID: "cred-b", DeviceID: "dev-1", GrantID: grantB1.ID, SignCounter: 10,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
	})

	grantA2 := mustGrant(t, ledger, "cred-a")
	if _, err := ledger.Assert(impl.AssertionEvidence{
		CredentialID: "cred-a", DeviceID: "dev-1", GrantID: grantA2.ID, SignCounter: 10,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
	}); !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("first clone event error = %v, want ErrCounterRegression", err)
	}
	if events := cloneEvents(t, ledger, "cred-a"); len(events) != 1 {
		t.Fatalf("cred-a clone events = %d, want 1", len(events))
	}
	if events := cloneEvents(t, ledger, "cred-b"); len(events) != 0 {
		t.Fatalf("cred-b clone events = %d, want 0 before its attempt", len(events))
	}

	grantB2 := mustGrant(t, ledger, "cred-b")
	if _, err := ledger.Assert(impl.AssertionEvidence{
		CredentialID: "cred-b", DeviceID: "dev-1", GrantID: grantB2.ID, SignCounter: 10,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
	}); !errors.Is(err, impl.ErrCloneLedgerFull) {
		t.Fatalf("full clone ledger error = %v, want ErrCloneLedgerFull", err)
	}
	credentialB := currentCredential(t, ledger, "cred-b")
	if credentialB.Strikes != 0 || credentialB.SignCounter != 10 || credentialB.Status != impl.CredentialActive {
		t.Fatalf("cred-b after full ledger = %+v, want no strike, counter 10 and active", credentialB)
	}
	if events := cloneEvents(t, ledger, "cred-b"); len(events) != 0 {
		t.Fatalf("cred-b clone events after full ledger = %d, want 0", len(events))
	}
	if events := cloneEvents(t, ledger, ""); len(events) != 1 {
		t.Fatalf("all clone events = %d, want 1", len(events))
	}
	if _, err := ledger.CloneEvents("cred-ghost"); !errors.Is(err, impl.ErrCredentialUnknown) {
		t.Fatalf("unknown credential clone events error = %v, want ErrCredentialUnknown", err)
	}

	mustAssert(t, ledger, impl.AssertionEvidence{
		CredentialID: "cred-b", DeviceID: "dev-1", GrantID: grantB2.ID, SignCounter: 11,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
	})
	mustAssert(t, ledger, impl.AssertionEvidence{
		CredentialID: "cred-a", DeviceID: "dev-1", GrantID: grantA2.ID, SignCounter: 11,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
	})
	if got := currentCredential(t, ledger, "cred-b").SignCounter; got != 11 {
		t.Fatalf("cred-b counter = %d, want 11", got)
	}
	if got := currentCredential(t, ledger, "cred-a").SignCounter; got != 11 {
		t.Fatalf("cred-a counter = %d, want 11", got)
	}
	stats := ledgerStats(t, ledger)
	if stats.Assertions != 6 || stats.AssertionsAccepted != 4 || stats.AssertionsRejected != 2 {
		t.Fatalf("assertion stats = %+v, want 6/4/2", stats)
	}
	if stats.CloneEvents != 1 || stats.OutstandingGrants != 0 {
		t.Fatalf("clone/grant stats = %+v, want one event and no outstanding grants", stats)
	}
}

func TestBackupSyncStateMachine(t *testing.T) {
	cfg := ledgerConfig()
	cfg.MaxSyncNonces = 4
	ledger := newLedger(t, cfg)
	mustRegisterDevice(t, ledger, "dev-1", "alice")
	mustRegisterDevice(t, ledger, "dev-2", "alice")
	mustRegisterDevice(t, ledger, "dev-3", "bob")
	mustRegisterCredential(t, ledger, eligibleSpec("cred-1", "alice", "dev-1"))
	mustRegisterCredential(t, ledger, ineligibleSpec("cred-2", "alice", "dev-1"))

	if _, err := ledger.SyncBackupState(syncEnvelope("", "dev-1", 1, impl.BackupStateBackedUp, "nonce-0")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank credential sync error = %v, want ErrInvalidRequest", err)
	}
	if _, err := ledger.SyncBackupState(syncEnvelope("cred-1", "", 1, impl.BackupStateBackedUp, "nonce-0")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank device sync error = %v, want ErrInvalidRequest", err)
	}
	if _, err := ledger.SyncBackupState(syncEnvelope("cred-1", "dev-1", 1, impl.BackupStateBackedUp, "")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank nonce sync error = %v, want ErrInvalidRequest", err)
	}
	if _, err := ledger.SyncBackupState(syncEnvelope("cred-ghost", "dev-1", 1, impl.BackupStateBackedUp, "nonce-x")); !errors.Is(err, impl.ErrCredentialUnknown) {
		t.Fatalf("unknown credential sync error = %v, want ErrCredentialUnknown", err)
	}
	if _, err := ledger.SyncBackupState(syncEnvelope("cred-1", "dev-ghost", 1, impl.BackupStateBackedUp, "nonce-x")); !errors.Is(err, impl.ErrDeviceUnknown) {
		t.Fatalf("unknown device sync error = %v, want ErrDeviceUnknown", err)
	}
	if _, err := ledger.SyncBackupState(syncEnvelope("cred-1", "dev-3", 1, impl.BackupStateBackedUp, "nonce-x")); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("foreign device sync error = %v, want ErrDeviceMismatch", err)
	}
	if _, err := ledger.SyncBackupState(syncEnvelope("cred-1", "dev-2", 1, impl.BackupStateUnknown, "nonce-x")); !errors.Is(err, impl.ErrBackupStateInvalid) {
		t.Fatalf("unknown backup state sync error = %v, want ErrBackupStateInvalid", err)
	}
	if _, err := ledger.SyncBackupState(syncEnvelope("cred-1", "dev-2", 2, impl.BackupStateBackedUp, "nonce-x")); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("future generation sync error = %v, want ErrGenerationStale", err)
	}
	if _, err := ledger.SyncBackupState(syncEnvelope("cred-2", "dev-1", 1, impl.BackupStateBackedUp, "nonce-3")); !errors.Is(err, impl.ErrBackupStateInvalid) {
		t.Fatalf("ineligible backed up sync error = %v, want ErrBackupStateInvalid", err)
	}
	if _, err := ledger.SyncBackupState(syncEnvelope("cred-2", "dev-1", 1, impl.BackupStateNotBackedUp, "nonce-3")); !errors.Is(err, impl.ErrBackupStateInvalid) {
		t.Fatalf("ineligible same state sync error = %v, want ErrBackupStateInvalid", err)
	}

	synced := mustSync(t, ledger, syncEnvelope("cred-1", "dev-2", 1, impl.BackupStateBackedUp, "nonce-1"))
	if synced.Generation != 2 || synced.BackupState != impl.BackupStateBackedUp || synced.SignCounter != 0 {
		t.Fatalf("first sync = %+v, want generation 2 backed up", synced)
	}
	if _, err := ledger.SyncBackupState(syncEnvelope("cred-1", "dev-2", 2, impl.BackupStateBackedUp, "nonce-1")); !errors.Is(err, impl.ErrDuplicateSync) {
		t.Fatalf("duplicate nonce error = %v, want ErrDuplicateSync", err)
	}
	noop := mustSync(t, ledger, syncEnvelope("cred-1", "dev-2", 2, impl.BackupStateBackedUp, "nonce-2"))
	if noop.Generation != 2 || noop.BackupState != impl.BackupStateBackedUp {
		t.Fatalf("noop sync = %+v, want generation 2 backed up", noop)
	}
	third := mustSync(t, ledger, syncEnvelope("cred-1", "dev-2", 2, impl.BackupStateNotBackedUp, "nonce-3"))
	if third.Generation != 3 || third.BackupState != impl.BackupStateNotBackedUp {
		t.Fatalf("third sync = %+v, want generation 3 not backed up", third)
	}
	fourth := mustSync(t, ledger, syncEnvelope("cred-1", "dev-2", 3, impl.BackupStateBackedUp, "nonce-4"))
	if fourth.Generation != 4 || fourth.BackupState != impl.BackupStateBackedUp {
		t.Fatalf("fourth sync = %+v, want generation 4 backed up", fourth)
	}
	if _, err := ledger.SyncBackupState(syncEnvelope("cred-1", "dev-2", 4, impl.BackupStateNotBackedUp, "nonce-5")); !errors.Is(err, impl.ErrSyncLimit) {
		t.Fatalf("sync nonce limit error = %v, want ErrSyncLimit", err)
	}
	if got := currentCredential(t, ledger, "cred-1"); got.Generation != 4 || got.BackupState != impl.BackupStateBackedUp {
		t.Fatalf("credential after sync limit = %+v, want generation 4 backed up", got)
	}
	if device := currentDevice(t, ledger, "dev-2"); device.Syncs != 4 {
		t.Fatalf("dev-2 syncs = %d, want 4", device.Syncs)
	}

	grantFirst := mustGrant(t, ledger, "cred-1")
	validFirst := impl.AssertionEvidence{
		CredentialID: "cred-1", DeviceID: "dev-2", GrantID: grantFirst.ID, SignCounter: 1,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateBackedUp, Generation: 4,
	}
	mustAssert(t, ledger, validFirst)

	grantSecond := mustGrant(t, ledger, "cred-1")
	wrongState := impl.AssertionEvidence{
		CredentialID: "cred-1", DeviceID: "dev-2", GrantID: grantSecond.ID, SignCounter: 1,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 4,
	}
	if _, err := ledger.Assert(wrongState); !errors.Is(err, impl.ErrBackupStateMismatch) {
		t.Fatalf("stale backup state assertion error = %v, want ErrBackupStateMismatch", err)
	}
	validSecond := wrongState
	validSecond.SignCounter = 2
	validSecond.BackupState = impl.BackupStateBackedUp
	mustAssert(t, ledger, validSecond)

	grantThird := mustGrant(t, ledger, "cred-1")
	wrongEligibility := impl.AssertionEvidence{
		CredentialID: "cred-1", DeviceID: "dev-2", GrantID: grantThird.ID, SignCounter: 3,
		Eligibility: impl.EligibilityIneligible, BackupState: impl.BackupStateBackedUp, Generation: 4,
	}
	if _, err := ledger.Assert(wrongEligibility); !errors.Is(err, impl.ErrBackupEligibilityMismatch) {
		t.Fatalf("eligibility mismatch assertion error = %v, want ErrBackupEligibilityMismatch", err)
	}

	grant2 := mustGrant(t, ledger, "cred-2")
	crossDevice := impl.AssertionEvidence{
		CredentialID: "cred-2", DeviceID: "dev-2", GrantID: grant2.ID, SignCounter: 1,
		Eligibility: impl.EligibilityIneligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
	}
	if _, err := ledger.Assert(crossDevice); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("ineligible cross device assertion error = %v, want ErrDeviceMismatch", err)
	}
	crossDevice.DeviceID = "dev-1"
	mustAssert(t, ledger, crossDevice)

	stats := ledgerStats(t, ledger)
	if stats.Syncs != 4 || stats.SyncRejected != 12 {
		t.Fatalf("sync stats = %+v, want 4 accepted and 12 rejected", stats)
	}
	if stats.Assertions != 6 || stats.AssertionsAccepted != 3 || stats.AssertionsRejected != 3 {
		t.Fatalf("assertion stats = %+v, want 6/3/3", stats)
	}
	if stats.OutstandingGrants != 1 {
		t.Fatalf("outstanding grants = %d, want 1", stats.OutstandingGrants)
	}
}

func TestSyncGenerationConflictAndLimit(t *testing.T) {
	cfg := ledgerConfig()
	cfg.MaxDevices = 16
	cfg.MaxGenerations = 4
	cfg.MaxSyncNonces = 32
	ledger := newLedger(t, cfg)
	const devices = 8
	for index := 0; index < devices; index++ {
		mustRegisterDevice(t, ledger, "dev-"+string(rune('0'+index)), "alice")
	}
	mustRegisterCredential(t, ledger, eligibleSpec("cred-1", "alice", "dev-0"))

	start := make(chan struct{})
	errs := make(chan error, devices)
	var ready sync.WaitGroup
	ready.Add(devices)
	for index := 0; index < devices; index++ {
		deviceID := "dev-" + string(rune('0'+index))
		nonce := "race-" + string(rune('0'+index))
		go func() {
			ready.Done()
			<-start
			_, err := ledger.SyncBackupState(syncEnvelope("cred-1", deviceID, 1, impl.BackupStateBackedUp, nonce))
			errs <- err
		}()
	}
	ready.Wait()
	close(start)

	accepted := 0
	stale := 0
	for index := 0; index < devices; index++ {
		err := <-errs
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrGenerationStale):
			stale++
		default:
			t.Fatalf("concurrent sync %d error = %v, want nil or ErrGenerationStale", index, err)
		}
	}
	if accepted != 1 || stale != devices-1 {
		t.Fatalf("concurrent syncs = %d accepted and %d stale, want 1 and %d", accepted, stale, devices-1)
	}
	afterRace := currentCredential(t, ledger, "cred-1")
	if afterRace.Generation != 2 || afterRace.BackupState != impl.BackupStateBackedUp {
		t.Fatalf("credential after concurrent sync = %+v, want generation 2 backed up", afterRace)
	}

	mustSync(t, ledger, syncEnvelope("cred-1", "dev-0", 2, impl.BackupStateNotBackedUp, "seq-1"))
	mustSync(t, ledger, syncEnvelope("cred-1", "dev-0", 3, impl.BackupStateBackedUp, "seq-2"))
	if _, err := ledger.SyncBackupState(syncEnvelope("cred-1", "dev-0", 4, impl.BackupStateNotBackedUp, "seq-3")); !errors.Is(err, impl.ErrGenerationLimit) {
		t.Fatalf("generation limit sync error = %v, want ErrGenerationLimit", err)
	}
	if _, err := ledger.SyncBackupState(syncEnvelope("cred-1", "dev-0", 0, impl.BackupStateBackedUp, "seq-0")); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("zero generation sync error = %v, want ErrGenerationStale", err)
	}
	afterLimit := currentCredential(t, ledger, "cred-1")
	if afterLimit.Generation != 4 || afterLimit.BackupState != impl.BackupStateBackedUp {
		t.Fatalf("credential after generation limit = %+v, want generation 4 backed up", afterLimit)
	}
	stats := ledgerStats(t, ledger)
	if stats.Syncs != 3 || stats.SyncRejected != 9 {
		t.Fatalf("sync stats = %+v, want 3 accepted and 9 rejected", stats)
	}
	totalSyncs := 0
	for index := 0; index < devices; index++ {
		totalSyncs += currentDevice(t, ledger, "dev-"+string(rune('0'+index))).Syncs
	}
	if totalSyncs != 3 {
		t.Fatalf("total device syncs = %d, want 3", totalSyncs)
	}
}

func TestAssertionBackupFlagsMustMatch(t *testing.T) {
	ledger := newLedger(t, ledgerConfig())
	mustRegisterDevice(t, ledger, "dev-1", "alice")
	mustRegisterDevice(t, ledger, "dev-2", "alice")
	mustRegisterCredential(t, ledger, eligibleSpec("cred-a", "alice", "dev-1"))
	mustRegisterCredential(t, ledger, ineligibleSpec("cred-b", "alice", "dev-1"))
	mustSync(t, ledger, syncEnvelope("cred-a", "dev-1", 1, impl.BackupStateBackedUp, "nonce-a"))

	grantA := mustGrant(t, ledger, "cred-a")
	evidence := impl.AssertionEvidence{
		CredentialID: "cred-a", DeviceID: "dev-1", GrantID: grantA.ID, SignCounter: 1,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateBackedUp, Generation: 2,
	}

	staleGeneration := evidence
	staleGeneration.Generation = 1
	staleGeneration.BackupState = impl.BackupStateNotBackedUp
	if _, err := ledger.Assert(staleGeneration); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("stale generation before flags error = %v, want ErrGenerationStale", err)
	}

	staleState := evidence
	staleState.BackupState = impl.BackupStateNotBackedUp
	if _, err := ledger.Assert(staleState); !errors.Is(err, impl.ErrBackupStateMismatch) {
		t.Fatalf("backup state mismatch error = %v, want ErrBackupStateMismatch", err)
	}
	wrongEligibility := evidence
	wrongEligibility.Eligibility = impl.EligibilityIneligible
	if _, err := ledger.Assert(wrongEligibility); !errors.Is(err, impl.ErrBackupEligibilityMismatch) {
		t.Fatalf("eligibility mismatch error = %v, want ErrBackupEligibilityMismatch", err)
	}
	unknownEligibility := evidence
	unknownEligibility.Eligibility = impl.EligibilityUnknown
	if _, err := ledger.Assert(unknownEligibility); !errors.Is(err, impl.ErrBackupEligibilityMismatch) {
		t.Fatalf("unknown eligibility mismatch error = %v, want ErrBackupEligibilityMismatch", err)
	}
	unknownState := evidence
	unknownState.BackupState = impl.BackupStateUnknown
	if _, err := ledger.Assert(unknownState); !errors.Is(err, impl.ErrBackupStateMismatch) {
		t.Fatalf("unknown backup state mismatch error = %v, want ErrBackupStateMismatch", err)
	}
	mustAssert(t, ledger, evidence)

	grantB := mustGrant(t, ledger, "cred-b")
	invalidIneligible := impl.AssertionEvidence{
		CredentialID: "cred-b", DeviceID: "dev-1", GrantID: grantB.ID, SignCounter: 1,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
	}
	if _, err := ledger.Assert(invalidIneligible); !errors.Is(err, impl.ErrBackupEligibilityMismatch) {
		t.Fatalf("ineligible credential with eligible claim error = %v, want ErrBackupEligibilityMismatch", err)
	}
	backedUpIneligible := invalidIneligible
	backedUpIneligible.Eligibility = impl.EligibilityIneligible
	backedUpIneligible.BackupState = impl.BackupStateBackedUp
	if _, err := ledger.Assert(backedUpIneligible); !errors.Is(err, impl.ErrBackupStateMismatch) {
		t.Fatalf("ineligible credential backed up error = %v, want ErrBackupStateMismatch", err)
	}
	validIneligible := invalidIneligible
	validIneligible.Eligibility = impl.EligibilityIneligible
	mustAssert(t, ledger, validIneligible)

	grantCross := mustGrant(t, ledger, "cred-b")
	crossDevice := validIneligible
	crossDevice.DeviceID = "dev-2"
	crossDevice.GrantID = grantCross.ID
	crossDevice.SignCounter = 2
	if _, err := ledger.Assert(crossDevice); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("ineligible cross device error = %v, want ErrDeviceMismatch", err)
	}

	stats := ledgerStats(t, ledger)
	if stats.Assertions != 10 || stats.AssertionsAccepted != 2 || stats.AssertionsRejected != 8 {
		t.Fatalf("assertion stats = %+v, want 10/2/8", stats)
	}
	if stats.OutstandingGrants != 1 {
		t.Fatalf("outstanding grants = %d, want 1", stats.OutstandingGrants)
	}
	if got := currentCredential(t, ledger, "cred-a").SignCounter; got != 1 {
		t.Fatalf("cred-a counter = %d, want 1", got)
	}
	if got := currentCredential(t, ledger, "cred-b").SignCounter; got != 1 {
		t.Fatalf("cred-b counter = %d, want 1", got)
	}
}

func TestConcurrentAssertionsLinearize(t *testing.T) {
	cfg := ledgerConfig()
	cfg.MaxUserGrants = 64
	cfg.MaxCloneEvents = 128
	cfg.CloneStrikeLimit = 64
	ledger := newLedger(t, cfg)
	mustRegisterDevice(t, ledger, "dev-1", "alice")
	mustRegisterCredential(t, ledger, eligibleSpec("cred-1", "alice", "dev-1"))

	initial := mustGrant(t, ledger, "cred-1")
	mustAssert(t, ledger, impl.AssertionEvidence{
		CredentialID: "cred-1", DeviceID: "dev-1", GrantID: initial.ID, SignCounter: 100,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
	})

	const contenders = 16
	grants := make([]impl.UserVerificationGrant, contenders)
	for index := range grants {
		grants[index] = mustGrant(t, ledger, "cred-1")
	}

	start := make(chan struct{})
	errs := make(chan error, contenders)
	var ready sync.WaitGroup
	ready.Add(contenders)
	for index := 0; index < contenders; index++ {
		grantID := grants[index].ID
		go func() {
			ready.Done()
			<-start
			_, err := ledger.Assert(impl.AssertionEvidence{
				CredentialID: "cred-1", DeviceID: "dev-1", GrantID: grantID, SignCounter: 101,
				Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
			})
			errs <- err
		}()
	}
	ready.Wait()
	close(start)

	accepted := 0
	rejected := 0
	for index := 0; index < contenders; index++ {
		err := <-errs
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrCounterRegression):
			rejected++
		default:
			t.Fatalf("contender error = %v, want nil or ErrCounterRegression", err)
		}
	}
	if accepted != 1 || rejected != contenders-1 {
		t.Fatalf("contenders = %d accepted and %d rejected, want 1 and %d", accepted, rejected, contenders-1)
	}

	credential := currentCredential(t, ledger, "cred-1")
	if credential.SignCounter != 101 || credential.Strikes != contenders-1 || credential.Status != impl.CredentialActive {
		t.Fatalf("credential after race = %+v, want counter 101, %d strikes and active", credential, contenders-1)
	}
	events := cloneEvents(t, ledger, "cred-1")
	if len(events) != contenders-1 {
		t.Fatalf("clone events = %d, want %d", len(events), contenders-1)
	}
	for index, event := range events {
		if event.Generation != 1 || event.ObservedCounter != 101 || event.ExpectedCounter != 101 ||
			event.Reason != impl.CloneReasonCounterRegression {
			t.Fatalf("event %d = %+v, want generation 1 counters 101/101 regression", index, event)
		}
	}
	stats := ledgerStats(t, ledger)
	if stats.Assertions != contenders+1 || stats.AssertionsAccepted != 2 || stats.AssertionsRejected != contenders-1 {
		t.Fatalf("assertion stats = %+v, want %d/%d/%d", stats, contenders+1, 2, contenders-1)
	}
	if stats.CloneEvents != contenders-1 || stats.OutstandingGrants != contenders-1 {
		t.Fatalf("clone/grant stats = %+v, want %d events and %d outstanding grants", stats, contenders-1, contenders-1)
	}
}

func TestSnapshotRestoreRoundTripAndAtomicFailure(t *testing.T) {
	cfg := ledgerConfig()
	cfg.MaxDevices = 4
	cfg.MaxCredentials = 4
	cfg.MaxUserGrants = 8
	cfg.MaxCloneEvents = 8
	cfg.MaxSyncNonces = 8
	cfg.CloneStrikeLimit = 2
	cfg.MaxCounterJump = 10
	cfg.MaxCounterValue = 10000
	cfg.MaxGenerations = 8
	ledger := newLedger(t, cfg)
	mustRegisterDevice(t, ledger, "dev-1", "alice")
	mustRegisterDevice(t, ledger, "dev-2", "alice")
	mustRegisterDevice(t, ledger, "dev-3", "bob")
	mustRegisterCredential(t, ledger, eligibleSpec("cred-a", "alice", "dev-1"))
	mustRegisterCredential(t, ledger, ineligibleSpec("cred-b", "alice", "dev-2"))
	mustRegisterCredential(t, ledger, eligibleSpec("cred-c", "alice", "dev-1"))

	mustSync(t, ledger, syncEnvelope("cred-a", "dev-1", 1, impl.BackupStateBackedUp, "nonce-a"))
	grantA1 := mustGrant(t, ledger, "cred-a")
	mustAssert(t, ledger, impl.AssertionEvidence{
		CredentialID: "cred-a", DeviceID: "dev-1", GrantID: grantA1.ID, SignCounter: 5,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateBackedUp, Generation: 2,
	})
	regression := impl.AssertionEvidence{
		CredentialID: "cred-a", DeviceID: "dev-1", GrantID: mustGrant(t, ledger, "cred-a").ID, SignCounter: 5,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateBackedUp, Generation: 2,
	}
	if _, err := ledger.Assert(regression); !errors.Is(err, impl.ErrCounterRegression) {
		t.Fatalf("regression before snapshot error = %v, want ErrCounterRegression", err)
	}
	mustAssert(t, ledger, impl.AssertionEvidence{
		CredentialID: "cred-a", DeviceID: "dev-1", GrantID: regression.GrantID, SignCounter: 6,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateBackedUp, Generation: 2,
	})
	grantB := mustGrant(t, ledger, "cred-b")
	mustAssert(t, ledger, impl.AssertionEvidence{
		CredentialID: "cred-b", DeviceID: "dev-2", GrantID: grantB.ID, SignCounter: 7,
		Eligibility: impl.EligibilityIneligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
	})
	if err := ledger.RevokeCredential("cred-c"); err != nil {
		t.Fatalf("RevokeCredential(cred-c) failed: %v", err)
	}

	statsBefore := ledgerStats(t, ledger)
	credentialABefore := currentCredential(t, ledger, "cred-a")
	credentialBBefore := currentCredential(t, ledger, "cred-b")
	credentialCBefore := currentCredential(t, ledger, "cred-c")
	deviceBefore := currentDevice(t, ledger, "dev-2")
	eventsBefore := cloneEvents(t, ledger, "cred-a")

	snapshot, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatal("Snapshot() returned an empty payload")
	}

	restored := newLedger(t, cfg)
	if err := restored.Restore(snapshot); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	restoredConfig, err := restored.Config()
	if err != nil {
		t.Fatalf("restored Config() failed: %v", err)
	}
	if restoredConfig != cfg {
		t.Fatalf("restored config = %+v, want %+v", restoredConfig, cfg)
	}
	if got := ledgerStats(t, restored); got != statsBefore {
		t.Fatalf("restored stats = %+v, want %+v", got, statsBefore)
	}
	if got := currentCredential(t, restored, "cred-a"); got != credentialABefore {
		t.Fatalf("restored cred-a = %+v, want %+v", got, credentialABefore)
	}
	if got := currentCredential(t, restored, "cred-b"); got != credentialBBefore {
		t.Fatalf("restored cred-b = %+v, want %+v", got, credentialBBefore)
	}
	if got := currentCredential(t, restored, "cred-c"); got != credentialCBefore || got.Status != impl.CredentialRevoked {
		t.Fatalf("restored cred-c = %+v, want %+v", got, credentialCBefore)
	}
	if got := currentDevice(t, restored, "dev-2"); got != deviceBefore {
		t.Fatalf("restored dev-2 = %+v, want %+v", got, deviceBefore)
	}
	if got := cloneEvents(t, restored, "cred-a"); !reflect.DeepEqual(got, eventsBefore) {
		t.Fatalf("restored clone events = %+v, want %+v", got, eventsBefore)
	}

	afterRestoreGrant := mustGrant(t, restored, "cred-a")
	mustAssert(t, restored, impl.AssertionEvidence{
		CredentialID: "cred-a", DeviceID: "dev-1", GrantID: afterRestoreGrant.ID, SignCounter: 7,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateBackedUp, Generation: 2,
	})
	if _, err := restored.SyncBackupState(syncEnvelope("cred-a", "dev-1", 2, impl.BackupStateBackedUp, "nonce-a")); !errors.Is(err, impl.ErrDuplicateSync) {
		t.Fatalf("duplicate nonce after restore error = %v, want ErrDuplicateSync", err)
	}
	if _, err := restored.Assert(impl.AssertionEvidence{
		CredentialID: "cred-c", DeviceID: "dev-1", GrantID: "uv-any", SignCounter: 1,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateNotBackedUp, Generation: 1,
	}); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("revoked credential after restore error = %v, want ErrCredentialRevoked", err)
	}

	beforeBad := ledgerStats(t, restored)
	badSnapshots := [][]byte{
		nil,
		[]byte("garbage"),
		snapshot[:len(snapshot)/2],
		[]byte("{}"),
		{0x00},
	}
	for index, bad := range badSnapshots {
		if err := restored.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("bad snapshot %d error = %v, want ErrBadSnapshot", index, err)
		}
		if got := ledgerStats(t, restored); got != beforeBad {
			t.Fatalf("bad snapshot %d changed stats to %+v, want %+v", index, got, beforeBad)
		}
		credential := currentCredential(t, restored, "cred-a")
		if credential.SignCounter != 7 || credential.Generation != 2 || credential.BackupState != impl.BackupStateBackedUp {
			t.Fatalf("bad snapshot %d changed cred-a to %+v", index, credential)
		}
		if got := len(cloneEvents(t, restored, "cred-a")); got != len(eventsBefore) {
			t.Fatalf("bad snapshot %d changed clone events to %d, want %d", index, got, len(eventsBefore))
		}
	}

	finalGrant := mustGrant(t, restored, "cred-a")
	mustAssert(t, restored, impl.AssertionEvidence{
		CredentialID: "cred-a", DeviceID: "dev-1", GrantID: finalGrant.ID, SignCounter: 8,
		Eligibility: impl.EligibilityEligible, BackupState: impl.BackupStateBackedUp, Generation: 2,
	})
	if got := currentCredential(t, restored, "cred-a").SignCounter; got != 8 {
		t.Fatalf("counter after failed restores = %d, want 8", got)
	}
	finalStats := ledgerStats(t, restored)
	if finalStats.Assertions != 7 || finalStats.AssertionsAccepted != 5 || finalStats.AssertionsRejected != 2 {
		t.Fatalf("final assertion stats = %+v, want 7/5/2", finalStats)
	}
	secondSnapshot, err := restored.Snapshot()
	if err != nil {
		t.Fatalf("second Snapshot() failed: %v", err)
	}
	if len(secondSnapshot) == 0 {
		t.Fatal("second Snapshot() returned an empty payload")
	}
}
