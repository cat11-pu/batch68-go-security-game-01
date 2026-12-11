package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-field-tokenization-vault"
)

func testVaultLimits() impl.VaultLimits {
	return impl.VaultLimits{
		MaxSubjects:          8,
		MaxRecords:           16,
		MaxHandles:           12,
		MaxHandlesPerSubject: 4,
		MaxEpochs:            3,
		MaxFieldBytes:        256,
		MaxLeaseTicks:        10,
	}
}

func addTestSubject(t *testing.T, l *impl.SealedFieldLedger, subject string) impl.SubjectView {
	t.Helper()
	view, err := l.AddSubject(subject)
	if err != nil {
		t.Fatalf("AddSubject(%q): %v", subject, err)
	}
	return view
}

func sealTestField(t *testing.T, l *impl.SealedFieldLedger, subject, field, value string) impl.FieldRecord {
	t.Helper()
	record, err := l.SealField(subject, field, value)
	if err != nil {
		t.Fatalf("SealField(%q,%q): %v", subject, field, err)
	}
	return record
}

func issueTestHandle(t *testing.T, l *impl.SealedFieldLedger, subject, field string, lease int) impl.Handle {
	t.Helper()
	handle, err := l.IssueHandle(subject, field, lease)
	if err != nil {
		t.Fatalf("IssueHandle(%q,%q,%d): %v", subject, field, lease, err)
	}
	return handle
}

func TestApplyLimitsAdoptsSealedBounds(t *testing.T) {
	l := impl.NewSealedFieldLedger(testVaultLimits())
	if got := l.Limits(); got != testVaultLimits() {
		t.Fatalf("Limits() = %+v, want %+v", got, testVaultLimits())
	}
	next := impl.VaultLimits{
		MaxSubjects:          10,
		MaxRecords:           24,
		MaxHandles:           16,
		MaxHandlesPerSubject: 5,
		MaxEpochs:            4,
		MaxFieldBytes:        512,
		MaxLeaseTicks:        12,
	}
	if err := l.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := l.Limits(); got != next {
		t.Fatalf("Limits() after ApplyLimits = %+v, want %+v", got, next)
	}
	bad := next
	bad.MaxEpochs = 0
	if err := l.ApplyLimits(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyLimits with zero epochs = %v, want ErrInvalidArgument", err)
	}
	if got := l.Limits(); got != next {
		t.Fatalf("Limits() after a rejected ApplyLimits = %+v, want the previous bounds %+v", got, next)
	}
	if stats := l.Stats(); stats.Subjects != 0 || stats.Records != 0 || stats.Handles != 0 {
		t.Fatalf("Stats() = %+v, want an empty ledger", stats)
	}
	if now := l.Now(); now != 0 {
		t.Fatalf("Now() = %d, want 0", now)
	}
}

func TestAddSubjectReportsEmptyLedger(t *testing.T) {
	l := impl.NewSealedFieldLedger(testVaultLimits())
	view, err := l.AddSubject("alice")
	if err != nil {
		t.Fatalf("AddSubject: %v", err)
	}
	want := impl.SubjectView{Subject: "alice", Records: 0, Handles: 0, State: impl.SubjectActive}
	if view != want {
		t.Fatalf("AddSubject = %+v, want %+v", view, want)
	}
	stored, ok := l.SubjectAt("alice")
	if !ok || stored != want {
		t.Fatalf("SubjectAt = %+v/%v, want the registered subject", stored, ok)
	}
	if count := l.SubjectCount(); count != 1 {
		t.Fatalf("SubjectCount() = %d, want 1", count)
	}
	if stats := l.Stats(); stats.Subjects != 1 || stats.Seals != 0 {
		t.Fatalf("Stats() = %+v, want one subject and no seals", stats)
	}
	if _, err := l.AddSubject("alice"); !errors.Is(err, impl.ErrSubjectExists) {
		t.Fatalf("duplicate subject error = %v, want ErrSubjectExists", err)
	}
	if _, err := l.AddSubject(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty subject error = %v, want ErrInvalidArgument", err)
	}
	if count := l.SubjectCount(); count != 1 {
		t.Fatalf("SubjectCount() = %d after rejected registrations, want 1", count)
	}
}

func TestSealFieldDeduplicatesSameValue(t *testing.T) {
	l := impl.NewSealedFieldLedger(testVaultLimits())
	addTestSubject(t, l, "alice")
	record := sealTestField(t, l, "alice", "card", "4111-1111")
	want := impl.FieldRecord{Subject: "alice", Field: "card", Epoch: 1, Bytes: 9, State: impl.RecordSealed}
	if record != want {
		t.Fatalf("SealField = %+v, want %+v", record, want)
	}
	stored, ok := l.FieldAt("alice", "card")
	if !ok || stored != want {
		t.Fatalf("FieldAt = %+v/%v, want the sealed record", stored, ok)
	}
	again := sealTestField(t, l, "alice", "card", "4111-1111")
	if again != record {
		t.Fatalf("second SealField = %+v, want the existing record %+v", again, record)
	}
	if stats := l.Stats(); stats.Records != 1 || stats.Seals != 2 || stats.DedupHits != 1 {
		t.Fatalf("Stats() = %+v, want one record, two seals and one dedup hit", stats)
	}
	if subject, ok := l.SubjectAt("alice"); !ok || subject.Records != 1 || subject.Handles != 0 {
		t.Fatalf("SubjectAt = %+v/%v, want one record and no handles", subject, ok)
	}
}

func TestSealFieldRejectsChangedValue(t *testing.T) {
	l := impl.NewSealedFieldLedger(testVaultLimits())
	addTestSubject(t, l, "alice")
	record := sealTestField(t, l, "alice", "card", "4111-1111")
	if _, err := l.SealField("alice", "card", "4111-2222"); !errors.Is(err, impl.ErrValueMismatch) {
		t.Fatalf("re-sealing a changed value = %v, want ErrValueMismatch", err)
	}
	stored, ok := l.FieldAt("alice", "card")
	if !ok || stored != record {
		t.Fatalf("FieldAt after a rejected seal = %+v/%v, want the original record", stored, ok)
	}
	if _, err := l.SealField("alice", "ssn", ""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("sealing an empty value = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.SealField("alice", "", "value"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("sealing an empty field name = %v, want ErrInvalidArgument", err)
	}
	if stats := l.Stats(); stats.Records != 1 || stats.Rejects != 3 {
		t.Fatalf("Stats() = %+v, want one record and three rejections", stats)
	}
}

func TestIssueHandleBindsEpochAndLease(t *testing.T) {
	l := impl.NewSealedFieldLedger(testVaultLimits())
	addTestSubject(t, l, "alice")
	sealTestField(t, l, "alice", "card", "4111-1111")
	handle := issueTestHandle(t, l, "alice", "card", 4)
	if handle.ID == "" {
		t.Fatal("IssueHandle returned an empty handle id")
	}
	if handle.Subject != "alice" || handle.Field != "card" || handle.Epoch != 1 || handle.LeaseUntil != 4 || handle.State != impl.HandleLive {
		t.Fatalf("IssueHandle = %+v, want a live epoch-one handle leased until tick 4", handle)
	}
	stored, ok := l.HandleAt(handle.ID)
	if !ok || stored != handle {
		t.Fatalf("HandleAt = %+v/%v, want the issued handle", stored, ok)
	}
	if subject, ok := l.SubjectAt("alice"); !ok || subject.Handles != 1 || subject.Records != 1 {
		t.Fatalf("SubjectAt = %+v/%v, want one record and one handle", subject, ok)
	}
	if stats := l.Stats(); stats.Handles != 1 || stats.LiveHandles != 1 || stats.Records != 1 {
		t.Fatalf("Stats() = %+v, want one live handle over one record", stats)
	}
	if _, err := l.IssueHandle("alice", "card", 0); !errors.Is(err, impl.ErrLeaseInvalid) {
		t.Fatalf("zero lease error = %v, want ErrLeaseInvalid", err)
	}
	if _, err := l.IssueHandle("alice", "card", testVaultLimits().MaxLeaseTicks+1); !errors.Is(err, impl.ErrLeaseInvalid) {
		t.Fatalf("lease over the limit = %v, want ErrLeaseInvalid", err)
	}
}

func TestOpenFieldRevealsToOwningSubject(t *testing.T) {
	l := impl.NewSealedFieldLedger(testVaultLimits())
	addTestSubject(t, l, "alice")
	sealTestField(t, l, "alice", "card", "4111-1111")
	handle := issueTestHandle(t, l, "alice", "card", 5)
	if err := l.AdvanceClock(1); err != nil {
		t.Fatalf("AdvanceClock: %v", err)
	}
	result, err := l.OpenField(handle.ID, "alice")
	if err != nil {
		t.Fatalf("OpenField: %v", err)
	}
	want := impl.OpenResult{Handle: handle.ID, Subject: "alice", Field: "card", Value: "4111-1111"}
	if result != want {
		t.Fatalf("OpenField = %+v, want %+v", result, want)
	}
	again, err := l.OpenField(handle.ID, "alice")
	if err != nil || again != want {
		t.Fatalf("second OpenField = %+v/%v, want the same value", again, err)
	}
	if stats := l.Stats(); stats.Opens != 2 || stats.Handles != 1 {
		t.Fatalf("Stats() = %+v, want two opens over one handle", stats)
	}
}

func TestOpenRejectsForeignUnknownAndExpiredHandles(t *testing.T) {
	l := impl.NewSealedFieldLedger(testVaultLimits())
	addTestSubject(t, l, "alice")
	addTestSubject(t, l, "bob")
	sealTestField(t, l, "alice", "card", "4111-1111")
	handle := issueTestHandle(t, l, "alice", "card", 2)
	if _, err := l.OpenField(handle.ID, "bob"); !errors.Is(err, impl.ErrHandleForeign) {
		t.Fatalf("opening another subject's handle = %v, want ErrHandleForeign", err)
	}
	if _, err := l.OpenField("ghost", "alice"); !errors.Is(err, impl.ErrHandleUnknown) {
		t.Fatalf("opening an unknown handle = %v, want ErrHandleUnknown", err)
	}
	if err := l.AdvanceClock(3); err != nil {
		t.Fatalf("AdvanceClock: %v", err)
	}
	if _, err := l.OpenField(handle.ID, "alice"); !errors.Is(err, impl.ErrHandleExpired) {
		t.Fatalf("opening an expired handle = %v, want ErrHandleExpired", err)
	}
	if stats := l.Stats(); stats.Rejects != 3 || stats.Opens != 0 {
		t.Fatalf("Stats() = %+v, want three rejections and no opens", stats)
	}
}

func TestRotateEpochAndRebind(t *testing.T) {
	l := impl.NewSealedFieldLedger(testVaultLimits())
	addTestSubject(t, l, "alice")
	sealTestField(t, l, "alice", "card", "4111-1111")
	handle := issueTestHandle(t, l, "alice", "card", 6)
	rotated, err := l.RotateEpoch()
	if err != nil {
		t.Fatalf("RotateEpoch: %v", err)
	}
	if rotated.Epoch != 2 || rotated.State != impl.EpochActive {
		t.Fatalf("RotateEpoch = %+v, want the active epoch two", rotated)
	}
	if current := l.CurrentEpoch(); current != 2 {
		t.Fatalf("CurrentEpoch() = %d, want 2", current)
	}
	old, ok := l.EpochAt(1)
	if !ok || old.State != impl.EpochRetiring || old.Handles != 1 {
		t.Fatalf("EpochAt(1) = %+v/%v, want the retiring epoch with one handle", old, ok)
	}
	if err := l.RetireEpoch(1); !errors.Is(err, impl.ErrEpochHeld) {
		t.Fatalf("retiring an epoch with a live handle = %v, want ErrEpochHeld", err)
	}
	rebound, err := l.RebindHandle(handle.ID)
	if err != nil {
		t.Fatalf("RebindHandle: %v", err)
	}
	if rebound.Epoch != 2 || rebound.LeaseUntil != 6 || rebound.State != impl.HandleLive {
		t.Fatalf("RebindHandle = %+v, want an epoch-two handle with the same lease", rebound)
	}
	record, ok := l.FieldAt("alice", "card")
	if !ok || record.Epoch != 2 {
		t.Fatalf("FieldAt after rebind = %+v/%v, want the epoch-two record", record, ok)
	}
	if err := l.RetireEpoch(1); err != nil {
		t.Fatalf("RetireEpoch(1): %v", err)
	}
	if old, ok := l.EpochAt(1); !ok || old.State != impl.EpochRetired {
		t.Fatalf("EpochAt(1) = %+v/%v, want the retired epoch", old, ok)
	}
	if result, err := l.OpenField(handle.ID, "alice"); err != nil || result.Value != "4111-1111" {
		t.Fatalf("OpenField after rebind = %+v/%v, want the original value", result, err)
	}
	if err := l.RetireEpoch(2); !errors.Is(err, impl.ErrEpochCurrent) {
		t.Fatalf("retiring the current epoch = %v, want ErrEpochCurrent", err)
	}
	if err := l.RetireEpoch(1); !errors.Is(err, impl.ErrEpochRetired) {
		t.Fatalf("retiring an already retired epoch = %v, want ErrEpochRetired", err)
	}
	if err := l.RetireEpoch(9); !errors.Is(err, impl.ErrEpochUnknown) {
		t.Fatalf("retiring an unknown epoch = %v, want ErrEpochUnknown", err)
	}
	if stats := l.Stats(); stats.Rotations != 1 || stats.Retirements != 1 || stats.Rebinds != 1 {
		t.Fatalf("Stats() = %+v, want one rotation, retirement and rebind", stats)
	}
}

func TestRenewHandleExtendsFromNow(t *testing.T) {
	l := impl.NewSealedFieldLedger(testVaultLimits())
	addTestSubject(t, l, "alice")
	sealTestField(t, l, "alice", "card", "4111-1111")
	handle := issueTestHandle(t, l, "alice", "card", 3)
	if err := l.AdvanceClock(2); err != nil {
		t.Fatalf("AdvanceClock: %v", err)
	}
	renewed, err := l.RenewHandle(handle.ID, 4)
	if err != nil {
		t.Fatalf("RenewHandle: %v", err)
	}
	if renewed.LeaseUntil != 6 || renewed.State != impl.HandleLive {
		t.Fatalf("RenewHandle = %+v, want a lease until tick 6", renewed)
	}
	if err := l.AdvanceClock(5); err != nil {
		t.Fatalf("AdvanceClock: %v", err)
	}
	if _, err := l.OpenField(handle.ID, "alice"); !errors.Is(err, impl.ErrHandleExpired) {
		t.Fatalf("opening after the renewed lease = %v, want ErrHandleExpired", err)
	}
	if _, err := l.RenewHandle(handle.ID, 4); !errors.Is(err, impl.ErrHandleExpired) {
		t.Fatalf("renewing an expired handle = %v, want ErrHandleExpired", err)
	}
}

func TestShredHandleBlocksOpen(t *testing.T) {
	l := impl.NewSealedFieldLedger(testVaultLimits())
	addTestSubject(t, l, "alice")
	sealTestField(t, l, "alice", "card", "4111-1111")
	handle := issueTestHandle(t, l, "alice", "card", 5)
	shredded, err := l.ShredHandle(handle.ID)
	if err != nil {
		t.Fatalf("ShredHandle: %v", err)
	}
	if shredded.State != impl.HandleShredded {
		t.Fatalf("ShredHandle = %+v, want a shredded handle", shredded)
	}
	if _, err := l.OpenField(handle.ID, "alice"); !errors.Is(err, impl.ErrHandleRetired) {
		t.Fatalf("opening a shredded handle = %v, want ErrHandleRetired", err)
	}
	if _, err := l.ShredHandle(handle.ID); !errors.Is(err, impl.ErrHandleRetired) {
		t.Fatalf("second ShredHandle = %v, want ErrHandleRetired", err)
	}
	if stats := l.Stats(); stats.Shreds != 1 || stats.LiveHandles != 0 || stats.Handles != 1 {
		t.Fatalf("Stats() = %+v, want one shredded and no live handles", stats)
	}
}

func TestFrozenSubjectRejectsSealAndOpen(t *testing.T) {
	l := impl.NewSealedFieldLedger(testVaultLimits())
	addTestSubject(t, l, "alice")
	sealTestField(t, l, "alice", "card", "4111-1111")
	handle := issueTestHandle(t, l, "alice", "card", 5)
	frozen, err := l.FreezeSubject("alice")
	if err != nil {
		t.Fatalf("FreezeSubject: %v", err)
	}
	if frozen.State != impl.SubjectFrozen {
		t.Fatalf("FreezeSubject = %+v, want a frozen subject", frozen)
	}
	if _, err := l.SealField("alice", "ssn", "123-45-6789"); !errors.Is(err, impl.ErrSubjectFrozen) {
		t.Fatalf("sealing for a frozen subject = %v, want ErrSubjectFrozen", err)
	}
	if _, err := l.IssueHandle("alice", "card", 3); !errors.Is(err, impl.ErrSubjectFrozen) {
		t.Fatalf("issuing a handle for a frozen subject = %v, want ErrSubjectFrozen", err)
	}
	if _, err := l.OpenField(handle.ID, "alice"); !errors.Is(err, impl.ErrSubjectFrozen) {
		t.Fatalf("opening a frozen subject's handle = %v, want ErrSubjectFrozen", err)
	}
	thawed, err := l.ThawSubject("alice")
	if err != nil {
		t.Fatalf("ThawSubject: %v", err)
	}
	if thawed.State != impl.SubjectActive {
		t.Fatalf("ThawSubject = %+v, want an active subject", thawed)
	}
	if _, err := l.SealField("alice", "ssn", "123-45-6789"); err != nil {
		t.Fatalf("sealing after thaw: %v", err)
	}
	if result, err := l.OpenField(handle.ID, "alice"); err != nil || result.Value != "4111-1111" {
		t.Fatalf("OpenField after thaw = %+v/%v, want the original value", result, err)
	}
}

func TestRecordCapEnforced(t *testing.T) {
	limits := testVaultLimits()
	limits.MaxRecords = 2
	l := impl.NewSealedFieldLedger(limits)
	addTestSubject(t, l, "alice")
	addTestSubject(t, l, "bob")
	addTestSubject(t, l, "carol")
	sealTestField(t, l, "alice", "card", "4111-1111")
	sealTestField(t, l, "bob", "card", "4222-2222")
	if _, err := l.SealField("carol", "card", "4333-3333"); !errors.Is(err, impl.ErrRecordCap) {
		t.Fatalf("sealing over the record cap = %v, want ErrRecordCap", err)
	}
	if stats := l.Stats(); stats.Records != 2 || stats.Rejects != 1 {
		t.Fatalf("Stats() = %+v, want two records and one rejection", stats)
	}
	if _, ok := l.FieldAt("carol", "card"); ok {
		t.Fatal("FieldAt reports a record that exceeded the cap")
	}
	if _, ok := l.FieldAt("alice", "card"); !ok {
		t.Fatal("FieldAt lost the first record")
	}
}

func TestHandleQuotaEnforcedPerSubject(t *testing.T) {
	limits := testVaultLimits()
	limits.MaxHandles = 4
	limits.MaxHandlesPerSubject = 2
	limits.MaxRecords = 8
	l := impl.NewSealedFieldLedger(limits)
	addTestSubject(t, l, "alice")
	addTestSubject(t, l, "bob")
	for _, field := range []string{"card", "ssn", "iban"} {
		sealTestField(t, l, "alice", field, field+"-value")
	}
	sealTestField(t, l, "bob", "card", "4222-2222")
	issueTestHandle(t, l, "alice", "card", 4)
	issueTestHandle(t, l, "alice", "ssn", 4)
	if _, err := l.IssueHandle("alice", "iban", 4); !errors.Is(err, impl.ErrHandleCap) {
		t.Fatalf("issuing over the per-subject handle quota = %v, want ErrHandleCap", err)
	}
	issueTestHandle(t, l, "bob", "card", 4)
	if stats := l.Stats(); stats.Handles != 3 || stats.LiveHandles != 3 {
		t.Fatalf("Stats() = %+v, want three live handles", stats)
	}
	if subject, ok := l.SubjectAt("alice"); !ok || subject.Handles != 2 {
		t.Fatalf("SubjectAt = %+v/%v, want two handles", subject, ok)
	}
}

func TestExportSealedRoundTripKeepsEpochsAndLeases(t *testing.T) {
	l := impl.NewSealedFieldLedger(testVaultLimits())
	addTestSubject(t, l, "alice")
	addTestSubject(t, l, "bob")
	sealTestField(t, l, "alice", "card", "4111-1111")
	sealTestField(t, l, "bob", "card", "4222-2222")
	handle := issueTestHandle(t, l, "alice", "card", 6)
	if err := l.AdvanceClock(2); err != nil {
		t.Fatalf("AdvanceClock: %v", err)
	}
	if _, err := l.RotateEpoch(); err != nil {
		t.Fatalf("RotateEpoch: %v", err)
	}
	if _, err := l.RebindHandle(handle.ID); err != nil {
		t.Fatalf("RebindHandle: %v", err)
	}
	data, err := l.ExportSealed()
	if err != nil {
		t.Fatalf("ExportSealed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportSealed returned an empty payload")
	}

	target := impl.NewSealedFieldLedger(impl.VaultLimits{
		MaxSubjects:          1,
		MaxRecords:           1,
		MaxHandles:           1,
		MaxHandlesPerSubject: 1,
		MaxEpochs:            1,
		MaxFieldBytes:        8,
		MaxLeaseTicks:        1,
	})
	if _, err := target.AddSubject("ghost"); err != nil {
		t.Fatalf("AddSubject(ghost): %v", err)
	}
	if err := target.LoadSealed(data); err != nil {
		t.Fatalf("LoadSealed: %v", err)
	}
	if got := target.Limits(); got != testVaultLimits() {
		t.Fatalf("Limits() after LoadSealed = %+v, want %+v", got, testVaultLimits())
	}
	if now := target.Now(); now != 2 {
		t.Fatalf("Now() after LoadSealed = %d, want 2", now)
	}
	if current := target.CurrentEpoch(); current != 2 {
		t.Fatalf("CurrentEpoch() after LoadSealed = %d, want 2", current)
	}
	old, ok := target.EpochAt(1)
	if !ok || old.State != impl.EpochRetiring {
		t.Fatalf("EpochAt(1) after LoadSealed = %+v/%v, want the retiring epoch", old, ok)
	}
	if _, ok := target.SubjectAt("ghost"); ok {
		t.Fatal("LoadSealed kept a subject that was not in the payload")
	}
	subject, ok := target.SubjectAt("alice")
	if !ok || subject.Records != 1 || subject.Handles != 1 || subject.State != impl.SubjectActive {
		t.Fatalf("SubjectAt(alice) after LoadSealed = %+v/%v, want one record and one handle", subject, ok)
	}
	stored, ok := target.HandleAt(handle.ID)
	if !ok || stored.Epoch != 2 || stored.LeaseUntil != 6 {
		t.Fatalf("HandleAt after LoadSealed = %+v/%v, want the epoch-two handle leased until 6", stored, ok)
	}
	if result, err := target.OpenField(handle.ID, "alice"); err != nil || result.Value != "4111-1111" {
		t.Fatalf("OpenField after LoadSealed = %+v/%v, want the original value", result, err)
	}
	if err := target.AdvanceClock(5); err != nil {
		t.Fatalf("AdvanceClock after LoadSealed: %v", err)
	}
	if _, err := target.OpenField(handle.ID, "alice"); !errors.Is(err, impl.ErrHandleExpired) {
		t.Fatalf("opening after the loaded lease expired = %v, want ErrHandleExpired", err)
	}
	if stats := target.Stats(); stats.Records != 2 || stats.Handles != 1 || stats.Rebinds != 1 {
		t.Fatalf("Stats() after LoadSealed = %+v, want two records, one handle and one rebind", stats)
	}
}

func TestLoadSealedRejectsMalformedPayload(t *testing.T) {
	source := impl.NewSealedFieldLedger(testVaultLimits())
	addTestSubject(t, source, "alice")
	sealTestField(t, source, "alice", "card", "4111-1111")
	data, err := source.ExportSealed()
	if err != nil {
		t.Fatalf("ExportSealed: %v", err)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{
		nil,
		{},
		[]byte("not-a-sealed-ledger"),
		data[:len(data)/2],
		corrupt,
		append([]byte{0}, data...),
	}
	target := impl.NewSealedFieldLedger(testVaultLimits())
	addTestSubject(t, target, "bob")
	for i, payload := range bad {
		if err := target.LoadSealed(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("LoadSealed(payload %d) = %v, want ErrBadLedger", i, err)
		}
		if _, ok := target.SubjectAt("bob"); !ok {
			t.Fatalf("rejected payload %d removed the existing subject", i)
		}
		if _, ok := target.SubjectAt("alice"); ok {
			t.Fatalf("rejected payload %d installed the payload subjects", i)
		}
		if now := target.Now(); now != 0 {
			t.Fatalf("Now() after rejected payload %d = %d, want 0", i, now)
		}
	}
}

func TestConcurrentDistinctFieldsSealOnce(t *testing.T) {
	limits := testVaultLimits()
	limits.MaxRecords = 16
	limits.MaxHandlesPerSubject = 8
	l := impl.NewSealedFieldLedger(limits)
	addTestSubject(t, l, "alice")
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = l.SealField("alice", fmt.Sprintf("field-%02d", i), fmt.Sprintf("value-%02d", i))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("seal %d failed: %v", i, err)
		}
	}
	subject, ok := l.SubjectAt("alice")
	if !ok || subject.Records != workers {
		t.Fatalf("SubjectAt = %+v/%v, want %d records", subject, ok, workers)
	}
	if stats := l.Stats(); stats.Records != workers || stats.Seals != workers || stats.Rejects != 0 {
		t.Fatalf("Stats() = %+v, want %d records and seals without rejection", stats, workers)
	}
	for i := 0; i < workers; i++ {
		if record, ok := l.FieldAt("alice", fmt.Sprintf("field-%02d", i)); !ok || record.Bytes != 8 {
			t.Fatalf("FieldAt(field-%02d) = %+v/%v, want the sealed record", i, record, ok)
		}
	}
}
