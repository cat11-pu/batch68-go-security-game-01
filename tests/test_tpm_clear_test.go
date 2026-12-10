package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-tpm-clear-ceremony"
)

func testTPMConfig() impl.Config {
	return impl.Config{
		MaxTPMs:          4,
		MaxObjectsPerTPM: 4,
		MaxAuthFailures:  3,
		MaxScan:          32,
	}
}

func newTPMLedger(t *testing.T) *impl.TPMClearCeremony {
	t.Helper()
	return impl.NewTPMClearCeremony(testTPMConfig())
}

func mustTPM(t *testing.T, ledger *impl.TPMClearCeremony, tpm string) impl.TPMView {
	t.Helper()
	view, err := ledger.AddTPM(tpm)
	if err != nil {
		t.Fatalf("AddTPM(%s): %v", tpm, err)
	}
	return view
}

func mustOwn(t *testing.T, ledger *impl.TPMClearCeremony, tpm, auth string, expected uint64) impl.OwnerView {
	t.Helper()
	view, err := ledger.TakeOwnership(tpm, auth, expected)
	if err != nil {
		t.Fatalf("TakeOwnership(%s, %s, %d): %v", tpm, auth, expected, err)
	}
	return view
}

func mustObject(t *testing.T, ledger *impl.TPMClearCeremony, tpm, object string, handle uint32, size int32, auth string) impl.ObjectView {
	t.Helper()
	view, err := ledger.CreateObject(tpm, object, handle, size, auth)
	if err != nil {
		t.Fatalf("CreateObject(%s, %s, %d, %d, %s): %v", tpm, object, handle, size, auth, err)
	}
	return view
}

func mustRead(t *testing.T, ledger *impl.TPMClearCeremony, tpm, object, auth string) impl.ReadReceipt {
	t.Helper()
	receipt, err := ledger.ReadObject(tpm, object, auth)
	if err != nil {
		t.Fatalf("ReadObject(%s, %s, %s): %v", tpm, object, auth, err)
	}
	return receipt
}

func checkScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func TestNewLedgerReportsEmptyShape(t *testing.T) {
	ledger := impl.NewTPMClearCeremony(testTPMConfig())
	if got := ledger.Config(); got != testTPMConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testTPMConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.TPMCount(); got != 0 {
		t.Fatalf("TPMCount() = %d, want 0", got)
	}
	if got := ledger.Slots(); len(got) != 0 {
		t.Fatalf("TPMs() = %v, want none", got)
	}
	if view, ok := ledger.Slot("t1"); ok || view.TPM != "" {
		t.Fatalf("TPM(t1) = %+v/%v, want none", view, ok)
	}
	if view, ok := ledger.Owner("t1"); ok || view.Owner != "" {
		t.Fatalf("Owner(t1) = %+v/%v, want none", view, ok)
	}
	if view, ok := ledger.Object("t1", "obj1"); ok || view.Object != "" {
		t.Fatalf("Object(t1, obj1) = %+v/%v, want none", view, ok)
	}
	if got := ledger.Objects("t1"); len(got) != 0 {
		t.Fatalf("Objects(t1) = %v, want none", got)
	}
	if got := ledger.ObjectCount("t1"); got != 0 {
		t.Fatalf("ObjectCount(t1) = %d, want 0", got)
	}
	if got := ledger.DictionaryCount("t1"); got != 0 {
		t.Fatalf("DictionaryCount(t1) = %d, want 0", got)
	}
	if got := ledger.DictionaryLimit(); got != testTPMConfig().MaxAuthFailures {
		t.Fatalf("DictionaryLimit() = %d, want %d", got, testTPMConfig().MaxAuthFailures)
	}
	if ledger.Locked("t1") {
		t.Fatalf("Locked(t1) = true, want false")
	}
	if ticket, ok := ledger.PendingClear("t1"); ok || ticket.Ticket != "" {
		t.Fatalf("PendingClear(t1) = %+v/%v, want none", ticket, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastEvict(); got != (impl.EvictReceipt{}) {
		t.Fatalf("LastEvict() = %+v, want zero", got)
	}
	if got := ledger.LastClear(); got != (impl.ClearReport{}) {
		t.Fatalf("LastClear() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newTPMLedger(t)
	mustTPM(t, ledger, "t1")
	mustTPM(t, ledger, "t2")
	tight := testTPMConfig()
	tight.MaxTPMs = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the current tpm count = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testTPMConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := testTPMConfig()
	negative.MaxAuthFailures = -1
	if err := ledger.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative failure threshold = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxTPMs:          6,
		MaxObjectsPerTPM: 6,
		MaxAuthFailures:  4,
		MaxScan:          40,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := mustTPM(t, ledger, "t3")
	if view != (impl.TPMView{TPM: "t3"}) {
		t.Fatalf("AddTPM(t3) = %+v, want a fresh unowned slot", view)
	}
	stats := ledger.Stats()
	if stats.Added != 3 || stats.Rejected != 3 || stats.TPMs != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three tpms and three rejections", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAddTPMTakeOwnershipAndCreateObjects(t *testing.T) {
	ledger := newTPMLedger(t)
	view := mustTPM(t, ledger, "t1")
	if view != (impl.TPMView{TPM: "t1"}) {
		t.Fatalf("AddTPM(t1) = %+v, want an unowned slot at epoch zero", view)
	}
	owner := mustOwn(t, ledger, "t1", "a1", 0)
	if owner != (impl.OwnerView{TPM: "t1", Owner: "a1", Epoch: 1}) {
		t.Fatalf("TakeOwnership(t1, a1, 0) = %+v, want epoch one", owner)
	}
	first := mustObject(t, ledger, "t1", "obj1", 0x81000001, 16, "a1")
	if first != (impl.ObjectView{TPM: "t1", Object: "obj1", Handle: 0x81000001, Size: 16, Owner: "a1", Epoch: 1}) {
		t.Fatalf("CreateObject(obj1) = %+v, want the first persistent object", first)
	}
	second := mustObject(t, ledger, "t1", "obj2", 0x81000002, 32, "a1")
	if second.Object != "obj2" || second.Handle != 0x81000002 || second.Size != 32 {
		t.Fatalf("CreateObject(obj2) = %+v, want the second persistent object", second)
	}
	if got, ok := ledger.Object("t1", "obj1"); !ok || got != first {
		t.Fatalf("Object(t1, obj1) = %+v/%v, want the stored object", got, ok)
	}
	if got := ledger.Objects("t1"); !slices.Equal(got, []impl.ObjectView{first, second}) {
		t.Fatalf("Objects(t1) = %+v, want obj1 then obj2", got)
	}
	if got := ledger.ObjectCount("t1"); got != 2 {
		t.Fatalf("ObjectCount(t1) = %d, want 2", got)
	}
	if got, ok := ledger.Slot("t1"); !ok || got != (impl.TPMView{
		TPM: "t1", Owner: "a1", Epoch: 1, Objects: 2,
	}) {
		t.Fatalf("TPM(t1) = %+v/%v, want two objects", got, ok)
	}
	if got, ok := ledger.Owner("t1"); !ok || got != owner {
		t.Fatalf("Owner(t1) = %+v/%v, want a1", got, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{TPMs: 1, Owned: 1, Objects: 2, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want one owned tpm with two objects", got)
	}
	stats := ledger.Stats()
	if stats.Added != 1 || stats.Owned != 1 || stats.CreatedObject != 2 ||
		stats.TPMs != 1 || stats.ObjectsHeld != 2 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one owner and two objects", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReadObjectCountsFailedAuthorizations(t *testing.T) {
	ledger := newTPMLedger(t)
	mustTPM(t, ledger, "t1")
	mustOwn(t, ledger, "t1", "a1", 0)
	object := mustObject(t, ledger, "t1", "obj1", 0x81000001, 16, "a1")
	receipt := mustRead(t, ledger, "t1", "obj1", "a1")
	if receipt != (impl.ReadReceipt{TPM: "t1", Object: "obj1", Handle: 0x81000001, Size: 16, Epoch: 1, Ledger: 3}) {
		t.Fatalf("ReadObject(t1, obj1, a1) = %+v, want the stored object", receipt)
	}
	if got := ledger.DictionaryCount("t1"); got != 0 {
		t.Fatalf("DictionaryCount(t1) = %d, want 0", got)
	}
	for i := 0; i < 3; i++ {
		if _, err := ledger.ReadObject("t1", "obj1", "wrong"); !errors.Is(err, impl.ErrUnauthorized) {
			t.Fatalf("ReadObject with a wrong authorization = %v, want ErrUnauthorized", err)
		}
	}
	if got := ledger.DictionaryCount("t1"); got != 3 {
		t.Fatalf("DictionaryCount(t1) = %d, want 3", got)
	}
	if !ledger.Locked("t1") {
		t.Fatalf("Locked(t1) = false, want the lockout")
	}
	if _, err := ledger.ReadObject("t1", "obj1", "a1"); !errors.Is(err, impl.ErrLocked) {
		t.Fatalf("ReadObject while locked = %v, want ErrLocked", err)
	}
	if view, ok := ledger.Object("t1", "obj1"); !ok || view != object {
		t.Fatalf("Object(t1, obj1) = %+v/%v, want it unchanged", view, ok)
	}
	stats := ledger.Stats()
	if stats.Reads != 1 || stats.AuthFailures != 3 || stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want one read, three failures and four rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEvictObjectReleasesHandle(t *testing.T) {
	ledger := newTPMLedger(t)
	mustTPM(t, ledger, "t1")
	mustOwn(t, ledger, "t1", "a1", 0)
	mustObject(t, ledger, "t1", "obj1", 0x81000001, 16, "a1")
	mustObject(t, ledger, "t1", "obj2", 0x81000002, 32, "a1")
	receipt, err := ledger.EvictObject("t1", "obj1", 1)
	if err != nil {
		t.Fatalf("EvictObject(t1, obj1, 1): %v", err)
	}
	checkScan(t, receipt.Scanned, ledger.Config().MaxScan)
	if receipt.TPM != "t1" || receipt.Object != "obj1" || !receipt.Removed ||
		receipt.Objects != 1 || receipt.Epoch != 1 || receipt.Ledger != 5 {
		t.Fatalf("EvictObject(t1, obj1, 1) = %+v, want one object left", receipt)
	}
	if view, ok := ledger.Object("t1", "obj1"); ok || view.Object != "" {
		t.Fatalf("Object(t1, obj1) = %+v/%v, want it evicted", view, ok)
	}
	if got := ledger.ObjectCount("t1"); got != 1 {
		t.Fatalf("ObjectCount(t1) = %d, want 1", got)
	}
	if _, err := ledger.EvictObject("t1", "obj1", 1); !errors.Is(err, impl.ErrUnknownObject) {
		t.Fatalf("repeated EvictObject = %v, want ErrUnknownObject", err)
	}
	if _, err := ledger.EvictObject("t1", "obj2", 0); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("EvictObject with a stale epoch = %v, want ErrStaleEpoch", err)
	}
	if got := ledger.LastEvict(); got != receipt {
		t.Fatalf("LastEvict() = %+v, want %+v", got, receipt)
	}
	stats := ledger.Stats()
	if stats.Evicted != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one eviction and two rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfirmClearDropsOwnershipAndObjects(t *testing.T) {
	ledger := newTPMLedger(t)
	mustTPM(t, ledger, "t1")
	mustOwn(t, ledger, "t1", "a1", 0)
	mustObject(t, ledger, "t1", "obj1", 0x81000001, 16, "a1")
	mustObject(t, ledger, "t1", "obj2", 0x81000002, 32, "a1")
	ticket, err := ledger.BeginClear("t1", "a1", 1)
	if err != nil {
		t.Fatalf("BeginClear(t1, a1, 1): %v", err)
	}
	if ticket != (impl.ClearTicket{Ticket: "cl-1", TPM: "t1", Epoch: 1, Objects: 2}) {
		t.Fatalf("BeginClear(t1, a1, 1) = %+v, want the first ticket over two objects", ticket)
	}
	if pending, ok := ledger.PendingClear("t1"); !ok || pending != ticket {
		t.Fatalf("PendingClear(t1) = %+v/%v, want the open ticket", pending, ok)
	}
	if _, err := ledger.BeginClear("t1", "a1", 1); !errors.Is(err, impl.ErrDuplicateTicket) {
		t.Fatalf("second BeginClear = %v, want ErrDuplicateTicket", err)
	}
	report, err := ledger.ConfirmClear(ticket.Ticket)
	if err != nil {
		t.Fatalf("ConfirmClear(%s): %v", ticket.Ticket, err)
	}
	checkScan(t, report.Scanned, ledger.Config().MaxScan)
	if report.TPM != "t1" || report.Ticket != "cl-1" || report.Epoch != 2 ||
		report.Objects != 2 || report.Dictionary != 0 || report.Ledger != 6 {
		t.Fatalf("ConfirmClear = %+v, want two objects evicted and epoch two", report)
	}
	if view, ok := ledger.Slot("t1"); !ok || view != (impl.TPMView{TPM: "t1", Epoch: 2}) {
		t.Fatalf("TPM(t1) = %+v/%v, want an unowned tpm at epoch two", view, ok)
	}
	if got := ledger.Objects("t1"); len(got) != 0 {
		t.Fatalf("Objects(t1) = %+v, want none", got)
	}
	if _, ok := ledger.Owner("t1"); ok {
		t.Fatalf("Owner(t1) = true, want no owner")
	}
	if got := ledger.LastClear(); got != report {
		t.Fatalf("LastClear() = %+v, want %+v", got, report)
	}
	stats := ledger.Stats()
	if stats.Clears != 1 || stats.Rejected != 1 || stats.ObjectsHeld != 0 {
		t.Fatalf("Stats() = %+v, want one clear and one rejection", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAbortClearKeepsOwnership(t *testing.T) {
	ledger := newTPMLedger(t)
	mustTPM(t, ledger, "t1")
	mustOwn(t, ledger, "t1", "a1", 0)
	mustObject(t, ledger, "t1", "obj1", 0x81000001, 16, "a1")
	ticket, err := ledger.BeginClear("t1", "a1", 1)
	if err != nil {
		t.Fatalf("BeginClear(t1, a1, 1): %v", err)
	}
	if err := ledger.AbortClear(ticket.Ticket); err != nil {
		t.Fatalf("AbortClear(%s): %v", ticket.Ticket, err)
	}
	if _, ok := ledger.PendingClear("t1"); ok {
		t.Fatalf("PendingClear(t1) = true, want the ticket closed")
	}
	if view, ok := ledger.Slot("t1"); !ok || view.Owner != "a1" || view.Epoch != 1 || view.Objects != 1 {
		t.Fatalf("TPM(t1) = %+v/%v, want the tpm untouched", view, ok)
	}
	if _, err := ledger.ConfirmClear(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("ConfirmClear after the abort = %v, want ErrTicketClosed", err)
	}
	if err := ledger.AbortClear(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated AbortClear = %v, want ErrTicketClosed", err)
	}
	if got := ledger.ObjectCount("t1"); got != 1 {
		t.Fatalf("ObjectCount(t1) = %d, want the object kept", got)
	}
	stats := ledger.Stats()
	if stats.Aborts != 1 || stats.Clears != 0 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one abort and two rejections", stats)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestResetDictionaryUnlocksTPM(t *testing.T) {
	ledger := newTPMLedger(t)
	mustTPM(t, ledger, "t1")
	mustOwn(t, ledger, "t1", "a1", 0)
	mustObject(t, ledger, "t1", "obj1", 0x81000001, 16, "a1")
	if _, err := ledger.ReadObject("t1", "obj1", "wrong"); !errors.Is(err, impl.ErrUnauthorized) {
		t.Fatalf("ReadObject with a wrong authorization = %v, want ErrUnauthorized", err)
	}
	if got := ledger.DictionaryCount("t1"); got != 1 {
		t.Fatalf("DictionaryCount(t1) = %d, want 1", got)
	}
	reset, err := ledger.ResetDictionary("t1", "a1")
	if err != nil {
		t.Fatalf("ResetDictionary(t1, a1): %v", err)
	}
	if reset != (impl.ResetReport{TPM: "t1", Dictionary: 0, Locked: false, Ledger: 4}) {
		t.Fatalf("ResetDictionary(t1, a1) = %+v, want the counter cleared", reset)
	}
	for i := 0; i < 3; i++ {
		if _, err := ledger.ReadObject("t1", "obj1", "wrong"); !errors.Is(err, impl.ErrUnauthorized) {
			t.Fatalf("ReadObject with a wrong authorization = %v, want ErrUnauthorized", err)
		}
	}
	if !ledger.Locked("t1") {
		t.Fatalf("Locked(t1) = false, want the lockout")
	}
	unlocked, err := ledger.ResetDictionary("t1", "a1")
	if err != nil {
		t.Fatalf("ResetDictionary while locked: %v", err)
	}
	if unlocked.Dictionary != 0 || unlocked.Locked || unlocked.Ledger != 5 {
		t.Fatalf("ResetDictionary while locked = %+v, want the lockout cleared", unlocked)
	}
	if ledger.Locked("t1") {
		t.Fatalf("Locked(t1) = true, want the lockout cleared")
	}
	stats := ledger.Stats()
	if stats.Resets != 2 || stats.AuthFailures != 4 || stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want two resets and four failures", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTakeOwnershipEvictsOldObjects(t *testing.T) {
	ledger := newTPMLedger(t)
	mustTPM(t, ledger, "t1")
	mustOwn(t, ledger, "t1", "a1", 0)
	mustObject(t, ledger, "t1", "obj1", 0x81000001, 16, "a1")
	second := mustOwn(t, ledger, "t1", "a2", 1)
	if second != (impl.OwnerView{TPM: "t1", Owner: "a2", Epoch: 2}) {
		t.Fatalf("TakeOwnership(t1, a2, 1) = %+v, want epoch two", second)
	}
	if got := ledger.ObjectCount("t1"); got != 0 {
		t.Fatalf("ObjectCount(t1) = %d, want the previous objects evicted", got)
	}
	if _, err := ledger.ReadObject("t1", "obj1", "a1"); !errors.Is(err, impl.ErrUnknownObject) {
		t.Fatalf("ReadObject of the previous object = %v, want ErrUnknownObject", err)
	}
	if view, ok := ledger.Owner("t1"); !ok || view != second {
		t.Fatalf("Owner(t1) = %+v/%v, want a2", view, ok)
	}
	third := mustOwn(t, ledger, "t1", "a2", 2)
	if third.Epoch != 3 {
		t.Fatalf("TakeOwnership(t1, a2, 2) = %+v, want epoch three", third)
	}
	if got := ledger.Stats().Owned; got != 3 {
		t.Fatalf("Stats().Owned = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedTPMArguments(t *testing.T) {
	ledger := newTPMLedger(t)
	if _, err := ledger.AddTPM(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddTPM with an empty identifier = %v, want ErrArgument", err)
	}
	mustTPM(t, ledger, "t1")
	if _, err := ledger.AddTPM("t1"); !errors.Is(err, impl.ErrDuplicateTPM) {
		t.Fatalf("repeated AddTPM = %v, want ErrDuplicateTPM", err)
	}
	if _, err := ledger.TakeOwnership("ghost", "a1", 0); !errors.Is(err, impl.ErrUnknownTPM) {
		t.Fatalf("TakeOwnership for an unknown tpm = %v, want ErrUnknownTPM", err)
	}
	if _, err := ledger.TakeOwnership("t1", "", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("TakeOwnership with an empty authorization = %v, want ErrArgument", err)
	}
	if _, err := ledger.CreateObject("t1", "obj1", 0x81000001, 16, "a1"); !errors.Is(err, impl.ErrNotOwned) {
		t.Fatalf("CreateObject on an unowned tpm = %v, want ErrNotOwned", err)
	}
	mustOwn(t, ledger, "t1", "a1", 0)
	if _, err := ledger.CreateObject("t1", "", 0x81000001, 16, "a1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateObject with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.CreateObject("t1", "obj1", 0, 16, "a1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateObject with a zero handle = %v, want ErrArgument", err)
	}
	if _, err := ledger.CreateObject("t1", "obj1", 0x81000001, -1, "a1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateObject with a negative size = %v, want ErrArgument", err)
	}
	if _, err := ledger.CreateObject("t1", "obj1", 0x81000001, 16, "wrong"); !errors.Is(err, impl.ErrUnauthorized) {
		t.Fatalf("CreateObject with a wrong authorization = %v, want ErrUnauthorized", err)
	}
	if _, err := ledger.BeginClear("t1", "a1", 9); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("BeginClear with a stale epoch = %v, want ErrStaleEpoch", err)
	}
	if _, err := ledger.ConfirmClear("ghost"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("ConfirmClear for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	if _, err := ledger.ReadObject("ghost", "obj1", "a1"); !errors.Is(err, impl.ErrUnknownTPM) {
		t.Fatalf("ReadObject for an unknown tpm = %v, want ErrUnknownTPM", err)
	}
	if got := ledger.ObjectCount("t1"); got != 0 {
		t.Fatalf("ObjectCount(t1) = %d, want rejected writes to leave it empty", got)
	}
	stats := ledger.Stats()
	if stats.Added != 1 || stats.Owned != 1 || stats.Rejected != 12 || stats.AuthFailures != 1 {
		t.Fatalf("Stats() = %+v, want one owner, one failure and twelve rejections", stats)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectClosedTicketsAndLockedTPM(t *testing.T) {
	ledger := newTPMLedger(t)
	mustTPM(t, ledger, "t1")
	mustOwn(t, ledger, "t1", "a1", 0)
	mustObject(t, ledger, "t1", "obj1", 0x81000001, 16, "a1")
	ticket, err := ledger.BeginClear("t1", "a1", 1)
	if err != nil {
		t.Fatalf("BeginClear(t1, a1, 1): %v", err)
	}
	if err := ledger.AbortClear(ticket.Ticket); err != nil {
		t.Fatalf("AbortClear(%s): %v", ticket.Ticket, err)
	}
	if _, err := ledger.ConfirmClear(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("ConfirmClear after the abort = %v, want ErrTicketClosed", err)
	}
	if err := ledger.AbortClear(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated AbortClear = %v, want ErrTicketClosed", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := ledger.ReadObject("t1", "obj1", "wrong"); !errors.Is(err, impl.ErrUnauthorized) {
			t.Fatalf("ReadObject with a wrong authorization = %v, want ErrUnauthorized", err)
		}
	}
	if _, err := ledger.ReadObject("t1", "obj1", "a1"); !errors.Is(err, impl.ErrLocked) {
		t.Fatalf("ReadObject while locked = %v, want ErrLocked", err)
	}
	if _, err := ledger.BeginClear("t1", "a1", 1); !errors.Is(err, impl.ErrLocked) {
		t.Fatalf("BeginClear while locked = %v, want ErrLocked", err)
	}
	if got := ledger.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTPMObjectAndHandleLimits(t *testing.T) {
	cfg := impl.Config{
		MaxTPMs:          2,
		MaxObjectsPerTPM: 3,
		MaxAuthFailures:  3,
		MaxScan:          32,
	}
	ledger := impl.NewTPMClearCeremony(cfg)
	mustTPM(t, ledger, "t1")
	mustTPM(t, ledger, "t2")
	if _, err := ledger.AddTPM("t3"); !errors.Is(err, impl.ErrTPMLimit) {
		t.Fatalf("AddTPM past the tpm capacity = %v, want ErrTPMLimit", err)
	}
	mustOwn(t, ledger, "t1", "a1", 0)
	mustObject(t, ledger, "t1", "obj1", 0x81000001, 16, "a1")
	mustObject(t, ledger, "t1", "obj2", 0x81000002, 16, "a1")
	if _, err := ledger.CreateObject("t1", "obj1", 0x81000003, 16, "a1"); !errors.Is(err, impl.ErrDuplicateObject) {
		t.Fatalf("CreateObject with a repeated identifier = %v, want ErrDuplicateObject", err)
	}
	if _, err := ledger.CreateObject("t1", "obj9", 0x81000001, 16, "a1"); !errors.Is(err, impl.ErrDuplicateHandle) {
		t.Fatalf("CreateObject with a repeated handle = %v, want ErrDuplicateHandle", err)
	}
	mustObject(t, ledger, "t1", "obj3", 0x81000003, 16, "a1")
	if _, err := ledger.CreateObject("t1", "obj4", 0x81000004, 16, "a1"); !errors.Is(err, impl.ErrObjectLimit) {
		t.Fatalf("CreateObject past the object capacity = %v, want ErrObjectLimit", err)
	}
	stats := ledger.Stats()
	if stats.TPMs != 2 || stats.ObjectsHeld != 3 || stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want three objects and four rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnEvictAndClear(t *testing.T) {
	ledger := newTPMLedger(t)
	max := ledger.Config().MaxScan
	mustTPM(t, ledger, "t1")
	mustOwn(t, ledger, "t1", "a1", 0)
	mustObject(t, ledger, "t1", "obj1", 0x81000001, 16, "a1")
	mustRead(t, ledger, "t1", "obj1", "a1")
	evict, err := ledger.EvictObject("t1", "obj1", 1)
	if err != nil {
		t.Fatalf("EvictObject(t1, obj1, 1): %v", err)
	}
	checkScan(t, evict.Scanned, max)
	mustObject(t, ledger, "t1", "obj2", 0x81000002, 16, "a1")
	ticket, err := ledger.BeginClear("t1", "a1", 1)
	if err != nil {
		t.Fatalf("BeginClear(t1, a1, 1): %v", err)
	}
	report, err := ledger.ConfirmClear(ticket.Ticket)
	if err != nil {
		t.Fatalf("ConfirmClear(%s): %v", ticket.Ticket, err)
	}
	checkScan(t, report.Scanned, max)
	if got := ledger.Stats().Scanned; got < 1 || got > max {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", got, max)
	}
	if got := ledger.Generation(); got != 7 {
		t.Fatalf("Generation() = %d, want 7", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsLedger(t *testing.T) {
	source := newTPMLedger(t)
	mustTPM(t, source, "t1")
	mustOwn(t, source, "t1", "a1", 0)
	first := mustObject(t, source, "t1", "obj1", 0x81000001, 16, "a1")
	mustObject(t, source, "t1", "obj2", 0x81000002, 32, "a1")
	mustTPM(t, source, "t2")
	mustOwn(t, source, "t2", "a2", 0)
	third := mustObject(t, source, "t2", "obj3", 0x81000003, 8, "a2")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewTPMClearCeremony(impl.Config{
		MaxTPMs:          9,
		MaxObjectsPerTPM: 9,
		MaxAuthFailures:  5,
		MaxScan:          48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testTPMConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 7 {
		t.Fatalf("Generation() after restore = %d, want 7", got)
	}
	if got := fresh.TPMCount(); got != 2 {
		t.Fatalf("TPMCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Slot("t1"); !ok || view != (impl.TPMView{
		TPM: "t1", Owner: "a1", Epoch: 1, Objects: 2,
	}) {
		t.Fatalf("TPM(t1) after restore = %+v/%v, want a1 with two objects", view, ok)
	}
	if got := fresh.Objects("t1"); len(got) != 2 || got[0] != first {
		t.Fatalf("Objects(t1) after restore = %+v, want the two snapshot objects", got)
	}
	if view, ok := fresh.Object("t2", "obj3"); !ok || view != third {
		t.Fatalf("Object(t2, obj3) after restore = %+v/%v, want the second tpm object", view, ok)
	}
	mustObject(t, fresh, "t1", "obj4", 0x81000004, 8, "a1")
	if got := fresh.ObjectCount("t1"); got != 3 {
		t.Fatalf("ObjectCount(t1) after restore = %d, want 3", got)
	}
	if _, err := fresh.EvictObject("t1", "obj1", 1); err != nil {
		t.Fatalf("EvictObject after restore: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-tpm-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.ObjectCount("t1"); got != 2 {
			t.Fatalf("ObjectCount(t1) after rejected payload %d = %d, want 2", i, got)
		}
		if view, ok := fresh.Object("t1", "obj2"); !ok || view.Handle != 0x81000002 {
			t.Fatalf("Object(t1, obj2) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelReadsOnDistinctTPMs(t *testing.T) {
	ledger := newTPMLedger(t)
	tpms := []string{"t1", "t2", "t3", "t4"}
	for i, tpm := range tpms {
		mustTPM(t, ledger, tpm)
		mustOwn(t, ledger, tpm, "owner-"+tpm, 0)
		mustObject(t, ledger, tpm, "obj-"+tpm, uint32(0x81000001+i), 16, "owner-"+tpm)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(tpms))
	for _, tpm := range tpms {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := ledger.ReadObject(id, "obj-"+id, "owner-"+id); err != nil {
				failures <- err
			}
		}(tpm)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("ReadObject: %v", err)
	}
	if got := ledger.Stats().Reads; got != 4 {
		t.Fatalf("Stats().Reads = %d, want 4", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{TPMs: 4, Owned: 4, Objects: 4, Revision: 12}) {
		t.Fatalf("Summary() = %+v, want four owned tpms", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
