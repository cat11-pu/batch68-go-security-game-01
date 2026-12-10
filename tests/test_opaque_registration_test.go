package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-opaque-registration"
)

func testOpaqueConfig() impl.Config {
	return impl.Config{
		MaxUsers:          6,
		MaxRecords:        8,
		MaxKeyGenerations: 4,
		MaxScan:           32,
	}
}

func newOpaque(t *testing.T) *impl.OpaqueRegistration {
	t.Helper()
	return impl.NewOpaqueRegistration(testOpaqueConfig())
}

func mustRegister(t *testing.T, ledger *impl.OpaqueRegistration, user, password string) impl.RegistrationView {
	t.Helper()
	view, err := ledger.Register(user, password)
	if err != nil {
		t.Fatalf("Register(%s): %v", user, err)
	}
	return view
}

func mustReregister(t *testing.T, ledger *impl.OpaqueRegistration, user, password string) impl.RegistrationView {
	t.Helper()
	view, err := ledger.ReRegister(user, password)
	if err != nil {
		t.Fatalf("ReRegister(%s): %v", user, err)
	}
	return view
}

func mustEnvelope(t *testing.T, ledger *impl.OpaqueRegistration, user string) []byte {
	t.Helper()
	data, err := ledger.Envelope(user)
	if err != nil {
		t.Fatalf("Envelope(%s): %v", user, err)
	}
	if len(data) == 0 {
		t.Fatalf("Envelope(%s) returned no bytes", user)
	}
	return data
}

func mustLogin(t *testing.T, ledger *impl.OpaqueRegistration, user, password string, envelope []byte) impl.LoginReceipt {
	t.Helper()
	receipt, err := ledger.Login(user, password, envelope)
	if err != nil {
		t.Fatalf("Login(%s): %v", user, err)
	}
	return receipt
}

func checkScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantUint64s(t *testing.T, what string, got, want []uint64) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewOpaqueRegistration(testOpaqueConfig())
	if got := ledger.Config(); got != testOpaqueConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testOpaqueConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.ActiveKeyGeneration(); got != 1 {
		t.Fatalf("ActiveKeyGeneration() = %d, want 1", got)
	}
	if got := ledger.KeyGenerations(); !slices.Equal(got, []uint64{1}) {
		t.Fatalf("KeyGenerations() = %v, want the initial generation", got)
	}
	if got := ledger.GenerationCount(); got != 1 {
		t.Fatalf("GenerationCount() = %d, want 1", got)
	}
	if view, ok := ledger.KeyGeneration(1); !ok || view.Generation != 1 || !view.Active || view.Records != 0 {
		t.Fatalf("KeyGeneration(1) = %+v/%v, want the active generation", view, ok)
	}
	if view, ok := ledger.KeyGeneration(2); ok || view.Generation != 0 {
		t.Fatalf("KeyGeneration(2) = %+v/%v, want no such generation", view, ok)
	}
	if got := ledger.UserCount(); got != 0 {
		t.Fatalf("UserCount() = %d, want 0", got)
	}
	if got := ledger.Users(); len(got) != 0 {
		t.Fatalf("Users() = %v, want none", got)
	}
	if got := ledger.RecordCount(); got != 0 {
		t.Fatalf("RecordCount() = %d, want 0", got)
	}
	if view, ok := ledger.Registration("alice"); ok || view.User != "" {
		t.Fatalf("Registration(alice) = %+v/%v, want no record", view, ok)
	}
	if view, ok := ledger.EnvelopeInfo("alice"); ok || view.User != "" {
		t.Fatalf("EnvelopeInfo(alice) = %+v/%v, want no envelope", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastRegistration(); got != (impl.RegistrationView{}) {
		t.Fatalf("LastRegistration() = %+v, want zero", got)
	}
	if got := ledger.LastLogin(); got != (impl.LoginReceipt{}) {
		t.Fatalf("LastLogin() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newOpaque(t)
	mustRegister(t, ledger, "alice", "p1")
	original := ledger.Config()
	for _, cfg := range []impl.Config{
		{},
		{MaxUsers: -1, MaxRecords: 8, MaxKeyGenerations: 4, MaxScan: 32},
		{MaxUsers: 0, MaxRecords: 8, MaxKeyGenerations: 4, MaxScan: 32},
		{MaxUsers: 6, MaxRecords: 0, MaxKeyGenerations: 4, MaxScan: 32},
		{MaxUsers: 6, MaxRecords: 8, MaxKeyGenerations: 0, MaxScan: 32},
		{MaxUsers: 6, MaxRecords: 8, MaxKeyGenerations: 4, MaxScan: 0},
	} {
		if err := ledger.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", cfg, err)
		}
	}
	if got := ledger.Config(); got != original {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, original)
	}
	belowUsers := original
	belowUsers.MaxUsers = 0
	if err := ledger.Configure(belowUsers); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the user count = %v, want ErrConfig", err)
	}
	wider := impl.Config{
		MaxUsers:          10,
		MaxRecords:        16,
		MaxKeyGenerations: 6,
		MaxScan:           48,
	}
	if err := ledger.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	if got := ledger.Config(); got != wider {
		t.Fatalf("Config() = %+v, want %+v", got, wider)
	}
	mustRegister(t, ledger, "bob", "p2")
	if got := ledger.UserCount(); got != 2 {
		t.Fatalf("UserCount() = %d, want 2", got)
	}
	stats := ledger.Stats()
	if stats.Registrations != 2 || stats.Rejected != 7 {
		t.Fatalf("Stats() = %+v, want two registrations and seven rejections", stats)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestKeyGenerationIndexTracksRotation(t *testing.T) {
	ledger := newOpaque(t)
	if got := ledger.ActiveKeyGeneration(); got != 1 {
		t.Fatalf("ActiveKeyGeneration() = %d, want 1", got)
	}
	rotated, err := ledger.RotateServerKey()
	if err != nil {
		t.Fatalf("RotateServerKey: %v", err)
	}
	if rotated.Generation != 2 || !rotated.Active || rotated.Records != 0 {
		t.Fatalf("RotateServerKey() = %+v, want the second active generation", rotated)
	}
	if got := ledger.ActiveKeyGeneration(); got != 2 {
		t.Fatalf("ActiveKeyGeneration() = %d, want 2", got)
	}
	wantUint64s(t, "KeyGenerations()", ledger.KeyGenerations(), []uint64{1, 2})
	if got := ledger.GenerationCount(); got != 2 {
		t.Fatalf("GenerationCount() = %d, want 2", got)
	}
	if view, ok := ledger.KeyGeneration(1); !ok || view.Active {
		t.Fatalf("KeyGeneration(1) = %+v/%v, want the first generation retired", view, ok)
	}
	third, err := ledger.RotateServerKey()
	if err != nil {
		t.Fatalf("RotateServerKey: %v", err)
	}
	if third.Generation != 3 || !third.Active {
		t.Fatalf("RotateServerKey() = %+v, want the third active generation", third)
	}
	wantUint64s(t, "KeyGenerations() after the second rotation", ledger.KeyGenerations(), []uint64{1, 2, 3})
	if view, ok := ledger.KeyGeneration(2); !ok || view.Active {
		t.Fatalf("KeyGeneration(2) = %+v/%v, want the second generation retired", view, ok)
	}
	stats := ledger.Stats()
	if stats.Rotations != 2 || stats.Generations != 3 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two rotations over three generations", stats)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterCreatesRecordAndEnvelope(t *testing.T) {
	ledger := newOpaque(t)
	view := mustRegister(t, ledger, "alice", "p1")
	if view.User != "alice" || view.RecordID == "" || view.OPRFKeyID == "" {
		t.Fatalf("Register(alice) = %+v, want a record with opaque identifiers", view)
	}
	if view.RegistrationGeneration != 1 || view.KeyGeneration != 1 || view.Revision != 1 {
		t.Fatalf("Register(alice) = %+v, want the first record of the first key generation", view)
	}
	envelope := mustEnvelope(t, ledger, "alice")
	info, ok := ledger.EnvelopeInfo("alice")
	if !ok || info != (impl.EnvelopeView{
		User: "alice", RecordID: view.RecordID, Length: len(envelope),
		RegistrationGeneration: 1, KeyGeneration: 1, Revision: 1,
	}) {
		t.Fatalf("EnvelopeInfo(alice) = %+v/%v, want the current envelope at revision 1", info, ok)
	}
	receipt := mustLogin(t, ledger, "alice", "p1", envelope)
	if receipt != (impl.LoginReceipt{
		User: "alice", RecordID: view.RecordID, RegistrationGeneration: 1, KeyGeneration: 1, Revision: 2,
	}) {
		t.Fatalf("Login(alice) = %+v, want the first record at revision 2", receipt)
	}
	if got := ledger.LastRegistration(); got != view {
		t.Fatalf("LastRegistration() = %+v, want %+v", got, view)
	}
	if got := ledger.LastLogin(); got != receipt {
		t.Fatalf("LastLogin() = %+v, want %+v", got, receipt)
	}
	if got := ledger.UserCount(); got != 1 {
		t.Fatalf("UserCount() = %d, want 1", got)
	}
	if got := ledger.RecordCount(); got != 1 {
		t.Fatalf("RecordCount() = %d, want 1", got)
	}
	if gen, ok := ledger.KeyGeneration(1); !ok || gen.Records != 1 {
		t.Fatalf("KeyGeneration(1) = %+v/%v, want one live record", gen, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Users: 1, Records: 1, Generations: 1, ActiveGenerations: 1, RetiredRecords: 0, Revision: 2,
	}) {
		t.Fatalf("Summary() = %+v, want one live record", got)
	}
	stats := ledger.Stats()
	if stats.Registrations != 1 || stats.Logins != 1 || stats.Rejected != 0 || stats.Users != 1 || stats.Records != 1 {
		t.Fatalf("Stats() = %+v, want one registration and one login", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReRegisterIssuesNewRecord(t *testing.T) {
	ledger := newOpaque(t)
	first := mustRegister(t, ledger, "alice", "p1")
	firstEnvelope := mustEnvelope(t, ledger, "alice")
	second := mustReregister(t, ledger, "alice", "p2")
	if second.User != "alice" || second.RecordID == "" || second.RecordID == first.RecordID {
		t.Fatalf("ReRegister(alice) = %+v, want a fresh record identifier", second)
	}
	if second.RegistrationGeneration != 2 || second.KeyGeneration != 1 || second.Revision != 2 {
		t.Fatalf("ReRegister(alice) = %+v, want the second registration generation at revision 2", second)
	}
	secondEnvelope := mustEnvelope(t, ledger, "alice")
	if slices.Equal(firstEnvelope, secondEnvelope) {
		t.Fatalf("the re-registration reused the previous envelope")
	}
	if got, ok := ledger.Registration("alice"); !ok || got != second {
		t.Fatalf("Registration(alice) = %+v/%v, want the current record", got, ok)
	}
	receipt := mustLogin(t, ledger, "alice", "p2", secondEnvelope)
	if receipt.RegistrationGeneration != 2 || receipt.KeyGeneration != 1 || receipt.RecordID != second.RecordID {
		t.Fatalf("Login(alice) = %+v, want the current record", receipt)
	}
	if got := ledger.UserCount(); got != 1 {
		t.Fatalf("UserCount() = %d, want 1", got)
	}
	if got := ledger.RecordCount(); got != 1 {
		t.Fatalf("RecordCount() = %d, want 1 live record", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Users: 1, Records: 1, Generations: 1, ActiveGenerations: 1, RetiredRecords: 1, Revision: 3,
	}) {
		t.Fatalf("Summary() = %+v, want one live record and one retired record", got)
	}
	stats := ledger.Stats()
	if stats.Registrations != 1 || stats.Reregistrations != 1 || stats.Logins != 1 {
		t.Fatalf("Stats() = %+v, want one registration, one re-registration and one login", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRotateServerKeyRetiresOldRecords(t *testing.T) {
	ledger := newOpaque(t)
	alice := mustRegister(t, ledger, "alice", "p1")
	oldEnvelope := mustEnvelope(t, ledger, "alice")
	rotated, err := ledger.RotateServerKey()
	if err != nil {
		t.Fatalf("RotateServerKey: %v", err)
	}
	if rotated.Generation != 2 || !rotated.Active {
		t.Fatalf("RotateServerKey() = %+v, want the second active generation", rotated)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Users: 1, Records: 0, Generations: 2, ActiveGenerations: 1, RetiredRecords: 1, Revision: 2,
	}) {
		t.Fatalf("Summary() after the rotation = %+v, want the old record retired", got)
	}
	if _, err := ledger.Login("alice", "p1", oldEnvelope); !errors.Is(err, impl.ErrKeyGenerationRetired) {
		t.Fatalf("Login with a retired generation = %v, want ErrKeyGenerationRetired", err)
	}
	bob := mustRegister(t, ledger, "bob", "p2")
	if bob.KeyGeneration != 2 || bob.RegistrationGeneration != 1 {
		t.Fatalf("Register(bob) = %+v, want the second key generation", bob)
	}
	bobEnvelope := mustEnvelope(t, ledger, "bob")
	mustLogin(t, ledger, "bob", "p2", bobEnvelope)
	aliceAgain := mustReregister(t, ledger, "alice", "p1")
	if aliceAgain.RegistrationGeneration != 2 || aliceAgain.KeyGeneration != 2 {
		t.Fatalf("ReRegister(alice) = %+v, want the second record on the active generation", aliceAgain)
	}
	aliceEnvelope := mustEnvelope(t, ledger, "alice")
	mustLogin(t, ledger, "alice", "p1", aliceEnvelope)
	if got := ledger.RecordCount(); got != 2 {
		t.Fatalf("RecordCount() = %d, want two live records", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Users: 2, Records: 2, Generations: 2, ActiveGenerations: 1, RetiredRecords: 1, Revision: 6,
	}) {
		t.Fatalf("Summary() = %+v, want two live records and one retired record", got)
	}
	_ = alice
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRevokeRegistrationRemovesRecord(t *testing.T) {
	ledger := newOpaque(t)
	mustRegister(t, ledger, "alice", "p1")
	mustRegister(t, ledger, "bob", "p2")
	if err := ledger.RevokeRegistration("alice"); err != nil {
		t.Fatalf("RevokeRegistration(alice): %v", err)
	}
	if view, ok := ledger.Registration("alice"); ok || view.User != "" {
		t.Fatalf("Registration(alice) = %+v/%v, want the record removed", view, ok)
	}
	if got := ledger.UserCount(); got != 1 {
		t.Fatalf("UserCount() = %d, want 1", got)
	}
	if got := ledger.RecordCount(); got != 1 {
		t.Fatalf("RecordCount() = %d, want 1", got)
	}
	if _, err := ledger.Envelope("alice"); !errors.Is(err, impl.ErrUnknownUser) {
		t.Fatalf("Envelope of a revoked user = %v, want ErrUnknownUser", err)
	}
	if _, err := ledger.Login("alice", "p1", []byte("stale")); !errors.Is(err, impl.ErrUnknownUser) {
		t.Fatalf("Login of a revoked user = %v, want ErrUnknownUser", err)
	}
	again := mustRegister(t, ledger, "alice", "p3")
	if again.RegistrationGeneration != 1 || again.KeyGeneration != 1 {
		t.Fatalf("Register(alice) after the revoke = %+v, want a fresh first registration", again)
	}
	envelope := mustEnvelope(t, ledger, "alice")
	mustLogin(t, ledger, "alice", "p3", envelope)
	if got := ledger.Summary(); got != (impl.Summary{
		Users: 2, Records: 2, Generations: 1, ActiveGenerations: 1, RetiredRecords: 0, Revision: 5,
	}) {
		t.Fatalf("Summary() = %+v, want two live records", got)
	}
	stats := ledger.Stats()
	if stats.Registrations != 3 || stats.Revokes != 1 || stats.Logins != 1 {
		t.Fatalf("Stats() = %+v, want three registrations, one revoke and one login", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompactLeavesLiveRecords(t *testing.T) {
	ledger := newOpaque(t)
	mustRegister(t, ledger, "alice", "p1")
	current := mustReregister(t, ledger, "alice", "p2")
	envelope := mustEnvelope(t, ledger, "alice")
	report, err := ledger.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	checkScan(t, report.Scanned, testOpaqueConfig().MaxScan)
	report.Scanned = 0
	if report != (impl.CompactReport{
		RemovedRecords: 1, RemovedGenerations: 0, RemainingRecords: 1, RemainingGenerations: 1, Revision: 3,
	}) {
		t.Fatalf("Compact() = %+v, want the retired record dropped at revision 3", report)
	}
	if view, ok := ledger.Registration("alice"); !ok || view != current {
		t.Fatalf("Registration(alice) after the compaction = %+v/%v, want the live record", view, ok)
	}
	mustLogin(t, ledger, "alice", "p2", envelope)
	if got := ledger.Summary(); got != (impl.Summary{
		Users: 1, Records: 1, Generations: 1, ActiveGenerations: 1, RetiredRecords: 0, Revision: 4,
	}) {
		t.Fatalf("Summary() after the compaction = %+v, want no retired record", got)
	}
	if got := ledger.Stats().Compactions; got != 1 {
		t.Fatalf("Stats().Compactions = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownUserAndBadArguments(t *testing.T) {
	ledger := newOpaque(t)
	if _, err := ledger.Register("", "p1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Register with an empty user = %v, want ErrArgument", err)
	}
	if _, err := ledger.Register("alice", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Register with an empty password = %v, want ErrArgument", err)
	}
	if _, err := ledger.Login("ghost", "p1", []byte("envelope")); !errors.Is(err, impl.ErrUnknownUser) {
		t.Fatalf("Login of an unknown user = %v, want ErrUnknownUser", err)
	}
	if _, err := ledger.ReRegister("ghost", "p1"); !errors.Is(err, impl.ErrUnknownUser) {
		t.Fatalf("ReRegister of an unknown user = %v, want ErrUnknownUser", err)
	}
	if _, err := ledger.Envelope("ghost"); !errors.Is(err, impl.ErrUnknownUser) {
		t.Fatalf("Envelope of an unknown user = %v, want ErrUnknownUser", err)
	}
	if err := ledger.RevokeRegistration("ghost"); !errors.Is(err, impl.ErrUnknownUser) {
		t.Fatalf("RevokeRegistration of an unknown user = %v, want ErrUnknownUser", err)
	}
	if view, ok := ledger.Registration("ghost"); ok || view.User != "" {
		t.Fatalf("Registration(ghost) = %+v/%v, want no record", view, ok)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDuplicateAndBadEnvelope(t *testing.T) {
	ledger := newOpaque(t)
	mustRegister(t, ledger, "alice", "p1")
	if _, err := ledger.Register("alice", "p2"); !errors.Is(err, impl.ErrDuplicateUser) {
		t.Fatalf("repeated Register = %v, want ErrDuplicateUser", err)
	}
	mustRegister(t, ledger, "bob", "p2")
	aliceEnvelope := mustEnvelope(t, ledger, "alice")
	bobEnvelope := mustEnvelope(t, ledger, "bob")
	if _, err := ledger.Login("alice", "p1", nil); !errors.Is(err, impl.ErrEnvelope) {
		t.Fatalf("Login without an envelope = %v, want ErrEnvelope", err)
	}
	if _, err := ledger.Login("alice", "p1", []byte("bogus")); !errors.Is(err, impl.ErrEnvelope) {
		t.Fatalf("Login with a malformed envelope = %v, want ErrEnvelope", err)
	}
	if _, err := ledger.Login("alice", "p1", bobEnvelope); !errors.Is(err, impl.ErrEnvelope) {
		t.Fatalf("Login with another user's envelope = %v, want ErrEnvelope", err)
	}
	if _, err := ledger.Login("alice", "wrong", aliceEnvelope); !errors.Is(err, impl.ErrCredentials) {
		t.Fatalf("Login with a wrong password = %v, want ErrCredentials", err)
	}
	if _, err := ledger.ReRegister("alice", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ReRegister with an empty password = %v, want ErrArgument", err)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := ledger.UserCount(); got != 2 {
		t.Fatalf("UserCount() = %d, want the accepted registrations unchanged", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectRetiredGenerationLogin(t *testing.T) {
	ledger := newOpaque(t)
	mustRegister(t, ledger, "alice", "p1")
	oldEnvelope := mustEnvelope(t, ledger, "alice")
	if _, err := ledger.RotateServerKey(); err != nil {
		t.Fatalf("RotateServerKey: %v", err)
	}
	if _, err := ledger.Login("alice", "p1", oldEnvelope); !errors.Is(err, impl.ErrKeyGenerationRetired) {
		t.Fatalf("Login with a retired generation = %v, want ErrKeyGenerationRetired", err)
	}
	if _, err := ledger.Login("alice", "p2", oldEnvelope); !errors.Is(err, impl.ErrKeyGenerationRetired) {
		t.Fatalf("Login with a retired generation and a wrong password = %v, want ErrKeyGenerationRetired", err)
	}
	if view, ok := ledger.KeyGeneration(1); !ok || view.Active {
		t.Fatalf("KeyGeneration(1) = %+v/%v, want it retired", view, ok)
	}
	mustReregister(t, ledger, "alice", "p2")
	newEnvelope := mustEnvelope(t, ledger, "alice")
	mustLogin(t, ledger, "alice", "p2", newEnvelope)
	if _, err := ledger.Login("alice", "p2", nil); !errors.Is(err, impl.ErrEnvelope) {
		t.Fatalf("Login without an envelope after re-registration = %v, want ErrEnvelope", err)
	}
	if got := ledger.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUserRecordAndGenerationQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxUsers:          3,
		MaxRecords:        4,
		MaxKeyGenerations: 2,
		MaxScan:           32,
	}
	ledger := impl.NewOpaqueRegistration(cfg)
	mustRegister(t, ledger, "u1", "p1")
	mustRegister(t, ledger, "u2", "p2")
	mustRegister(t, ledger, "u3", "p3")
	if _, err := ledger.Register("u4", "p4"); !errors.Is(err, impl.ErrUserLimit) {
		t.Fatalf("Register past the user capacity = %v, want ErrUserLimit", err)
	}
	mustReregister(t, ledger, "u1", "p1b")
	if _, err := ledger.ReRegister("u2", "p2b"); !errors.Is(err, impl.ErrRecordLimit) {
		t.Fatalf("ReRegister past the record capacity = %v, want ErrRecordLimit", err)
	}
	report, err := ledger.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	checkScan(t, report.Scanned, cfg.MaxScan)
	report.Scanned = 0
	if report != (impl.CompactReport{
		RemovedRecords: 1, RemovedGenerations: 0, RemainingRecords: 3, RemainingGenerations: 1, Revision: 5,
	}) {
		t.Fatalf("Compact() = %+v, want one retired record dropped at revision 5", report)
	}
	mustReregister(t, ledger, "u2", "p2b")
	if _, err := ledger.RotateServerKey(); err != nil {
		t.Fatalf("RotateServerKey: %v", err)
	}
	if _, err := ledger.RotateServerKey(); !errors.Is(err, impl.ErrGenerationLimit) {
		t.Fatalf("RotateServerKey past the generation capacity = %v, want ErrGenerationLimit", err)
	}
	report, err = ledger.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	checkScan(t, report.Scanned, cfg.MaxScan)
	report.Scanned = 0
	if report != (impl.CompactReport{
		RemovedRecords: 4, RemovedGenerations: 1, RemainingRecords: 0, RemainingGenerations: 1, Revision: 8,
	}) {
		t.Fatalf("Compact() = %+v, want the retired material dropped at revision 8", report)
	}
	if _, err := ledger.RotateServerKey(); err != nil {
		t.Fatalf("RotateServerKey after the compaction: %v", err)
	}
	wantUint64s(t, "KeyGenerations()", ledger.KeyGenerations(), []uint64{2, 3})
	if view, ok := ledger.KeyGeneration(2); !ok || view.Active {
		t.Fatalf("KeyGeneration(2) = %+v/%v, want it retired", view, ok)
	}
	if got := ledger.ActiveKeyGeneration(); got != 3 {
		t.Fatalf("ActiveKeyGeneration() = %d, want 3", got)
	}
	if got := ledger.GenerationCount(); got != 2 {
		t.Fatalf("GenerationCount() = %d, want 2", got)
	}
	stats := ledger.Stats()
	if stats.Rejected != 3 || stats.Registrations != 3 || stats.Reregistrations != 2 || stats.Rotations != 2 || stats.Compactions != 2 {
		t.Fatalf("Stats() = %+v, want three rejections, two re-registrations and two compactions", stats)
	}
	if stats.Users != 3 || stats.Records != 0 || stats.Generations != 2 {
		t.Fatalf("Stats() = %+v, want three users over two generations", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Users: 3, Records: 0, Generations: 2, ActiveGenerations: 1, RetiredRecords: 0, Revision: 9,
	}) {
		t.Fatalf("Summary() = %+v, want no live records after the rotation", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompactReportAndBudget(t *testing.T) {
	cfg := impl.Config{
		MaxUsers:          4,
		MaxRecords:        8,
		MaxKeyGenerations: 4,
		MaxScan:           32,
	}
	ledger := impl.NewOpaqueRegistration(cfg)
	mustRegister(t, ledger, "u1", "p1")
	mustRegister(t, ledger, "u2", "p2")
	mustReregister(t, ledger, "u1", "p1b")
	mustReregister(t, ledger, "u2", "p2b")
	if _, err := ledger.RotateServerKey(); err != nil {
		t.Fatalf("RotateServerKey: %v", err)
	}
	report, err := ledger.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	checkScan(t, report.Scanned, cfg.MaxScan)
	report.Scanned = 0
	if report != (impl.CompactReport{
		RemovedRecords: 4, RemovedGenerations: 1, RemainingRecords: 0, RemainingGenerations: 1, Revision: 6,
	}) {
		t.Fatalf("Compact() = %+v, want the retired material dropped at revision 6", report)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Users: 2, Records: 0, Generations: 1, ActiveGenerations: 1, RetiredRecords: 0, Revision: 6,
	}) {
		t.Fatalf("Summary() = %+v, want one active generation and no live record", got)
	}
	wantUint64s(t, "KeyGenerations()", ledger.KeyGenerations(), []uint64{2})
	again, err := ledger.Compact()
	if err != nil {
		t.Fatalf("repeated Compact: %v", err)
	}
	again.Scanned = 0
	if again != (impl.CompactReport{
		RemovedRecords: 0, RemovedGenerations: 0, RemainingRecords: 0, RemainingGenerations: 1, Revision: 6,
	}) {
		t.Fatalf("repeated Compact() = %+v, want no change at revision 6", again)
	}
	mustReregister(t, ledger, "u1", "p1c")
	if got := ledger.RecordCount(); got != 1 {
		t.Fatalf("RecordCount() = %d, want 1", got)
	}
	stats := ledger.Stats()
	if stats.Compactions != 2 || stats.Rotations != 1 || stats.Registrations != 2 || stats.Reregistrations != 3 {
		t.Fatalf("Stats() = %+v, want two compactions and three re-registrations", stats)
	}
	if got := ledger.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsLedger(t *testing.T) {
	source := newOpaque(t)
	alice := mustRegister(t, source, "alice", "p1")
	bob := mustRegister(t, source, "bob", "p2")
	aliceEnvelope := mustEnvelope(t, source, "alice")
	bobEnvelope := mustEnvelope(t, source, "bob")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewOpaqueRegistration(impl.Config{
		MaxUsers:          12,
		MaxRecords:        20,
		MaxKeyGenerations: 6,
		MaxScan:           48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testOpaqueConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testOpaqueConfig())
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() after restore = %d, want 2", got)
	}
	if got := fresh.ActiveKeyGeneration(); got != 1 {
		t.Fatalf("ActiveKeyGeneration() after restore = %d, want 1", got)
	}
	if got := fresh.Users(); !slices.Equal(got, []string{"alice", "bob"}) {
		t.Fatalf("Users() after restore = %v, want alice and bob", got)
	}
	if view, ok := fresh.Registration("alice"); !ok || view != alice {
		t.Fatalf("Registration(alice) after restore = %+v/%v, want %+v", view, ok, alice)
	}
	if view, ok := fresh.Registration("bob"); !ok || view != bob {
		t.Fatalf("Registration(bob) after restore = %+v/%v, want %+v", view, ok, bob)
	}
	if got := fresh.Summary(); got != (impl.Summary{
		Users: 2, Records: 2, Generations: 1, ActiveGenerations: 1, RetiredRecords: 0, Revision: 2,
	}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	first := mustLogin(t, fresh, "alice", "p1", aliceEnvelope)
	second := mustLogin(t, fresh, "bob", "p2", bobEnvelope)
	if first.RecordID != alice.RecordID || second.RecordID != bob.RecordID {
		t.Fatalf("login after restore = %+v / %+v, want the snapshot records", first, second)
	}
	carol := mustRegister(t, fresh, "carol", "p3")
	if carol.RegistrationGeneration != 1 || carol.KeyGeneration != 1 {
		t.Fatalf("Register(carol) after restore = %+v, want the first record", carol)
	}
	if got := fresh.RecordCount(); got != 3 {
		t.Fatalf("RecordCount() after restore = %d, want 3", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-an-opaque-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.UserCount(); got != 3 {
			t.Fatalf("UserCount() after rejected payload %d = %d, want 3", i, got)
		}
		if view, ok := fresh.Registration("carol"); !ok || view != carol {
			t.Fatalf("Registration(carol) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConcurrentRegistrationsOnDistinctUsers(t *testing.T) {
	cfg := testOpaqueConfig()
	cfg.MaxUsers = 6
	cfg.MaxRecords = 6
	ledger := impl.NewOpaqueRegistration(cfg)
	users := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
	type result struct {
		envelope []byte
	}
	results := make([]result, len(users))
	var wg sync.WaitGroup
	failures := make(chan error, len(users)*2)
	for i, user := range users {
		wg.Add(1)
		go func(index int, user string) {
			defer wg.Done()
			if _, err := ledger.Register(user, "pw-"+user); err != nil {
				failures <- err
				return
			}
			envelope, err := ledger.Envelope(user)
			if err != nil {
				failures <- err
				return
			}
			results[index] = result{envelope: envelope}
		}(i, user)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("registration: %v", err)
	}
	if got := ledger.UserCount(); got != len(users) {
		t.Fatalf("UserCount() = %d, want %d", got, len(users))
	}
	if got := ledger.RecordCount(); got != len(users) {
		t.Fatalf("RecordCount() = %d, want %d", got, len(users))
	}
	var loginWG sync.WaitGroup
	loginFailures := make(chan error, len(users))
	for i, user := range users {
		loginWG.Add(1)
		go func(user string, envelope []byte) {
			defer loginWG.Done()
			if _, err := ledger.Login(user, "pw-"+user, envelope); err != nil {
				loginFailures <- err
			}
		}(user, results[i].envelope)
	}
	loginWG.Wait()
	close(loginFailures)
	for err := range loginFailures {
		t.Fatalf("login: %v", err)
	}
	if gen, ok := ledger.KeyGeneration(1); !ok || gen.Records != len(users) {
		t.Fatalf("KeyGeneration(1) = %+v/%v, want one live record per user", gen, ok)
	}
	stats := ledger.Stats()
	if stats.Registrations != 6 || stats.Logins != 6 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want six registrations and six logins", stats)
	}
	if got := ledger.Generation(); got != 12 {
		t.Fatalf("Generation() = %d, want 12", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
