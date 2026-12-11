package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-cloud-save-merge"
)

func testCloudSaveConfig() impl.Config {
	return impl.Config{
		MaxAccounts: 4,
		MaxSlots:    3,
		MaxScan:     16,
	}
}

func newCloudSave(t *testing.T) *impl.CloudSaveMerge {
	t.Helper()
	return impl.NewCloudSaveMerge(testCloudSaveConfig())
}

func openAccount(t *testing.T, ledger *impl.CloudSaveMerge, account string) impl.AccountView {
	t.Helper()
	view, err := ledger.OpenAccount(account)
	if err != nil {
		t.Fatalf("OpenAccount(%s): %v", account, err)
	}
	return view
}

func putSlot(t *testing.T, ledger *impl.CloudSaveMerge, account, slot string, value int64) impl.PutReceipt {
	t.Helper()
	receipt, err := ledger.Put(account, slot, value)
	if err != nil {
		t.Fatalf("Put(%s, %s, %d): %v", account, slot, value, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func pushAccount(t *testing.T, ledger *impl.CloudSaveMerge, account string) impl.PushReport {
	t.Helper()
	report, err := ledger.Push(account)
	if err != nil {
		t.Fatalf("Push(%s): %v", account, err)
	}
	checkScanned(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func pullAccount(t *testing.T, ledger *impl.CloudSaveMerge, account string) impl.PullReport {
	t.Helper()
	report, err := ledger.Pull(account)
	if err != nil {
		t.Fatalf("Pull(%s): %v", account, err)
	}
	checkScanned(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func mergeAccount(t *testing.T, ledger *impl.CloudSaveMerge, account string) impl.MergeReport {
	t.Helper()
	report, err := ledger.Merge(account)
	if err != nil {
		t.Fatalf("Merge(%s): %v", account, err)
	}
	checkScanned(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewCloudSaveReportsEmptyLedger(t *testing.T) {
	ledger := impl.NewCloudSaveMerge(testCloudSaveConfig())
	if got := ledger.Config(); got != testCloudSaveConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testCloudSaveConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.AccountCount(); got != 0 {
		t.Fatalf("AccountCount() = %d, want 0", got)
	}
	wantStrings(t, "Accounts()", ledger.Accounts(), nil)
	if view, ok := ledger.Account("u-1"); ok || view.Account != "" {
		t.Fatalf("Account(u-1) = %+v/%v, want no account", view, ok)
	}
	if view, ok := ledger.Slot("u-1", "slot-1"); ok || view.Slot != "" {
		t.Fatalf("Slot(u-1, slot-1) = %+v/%v, want no slot", view, ok)
	}
	wantStrings(t, "Slots(u-1)", ledger.Slots("u-1"), nil)
	if view, ok := ledger.RemoteSlot("u-1", "slot-1"); ok || view.Slot != "" {
		t.Fatalf("RemoteSlot(u-1, slot-1) = %+v/%v, want no slot", view, ok)
	}
	wantStrings(t, "RemoteSlots(u-1)", ledger.RemoteSlots("u-1"), nil)
	if got := ledger.Conflicts("u-1"); len(got) != 0 {
		t.Fatalf("Conflicts(u-1) = %v, want none", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastPut(); got != (impl.PutReceipt{}) {
		t.Fatalf("LastPut() = %+v, want zero", got)
	}
	if got := ledger.LastPush(); got != (impl.PushReport{}) {
		t.Fatalf("LastPush() = %+v, want zero", got)
	}
	if got := ledger.LastPull(); got != (impl.PullReport{}) {
		t.Fatalf("LastPull() = %+v, want zero", got)
	}
	if got := ledger.LastMerge(); got != (impl.MergeReport{}) {
		t.Fatalf("LastMerge() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newCloudSave(t)
	openAccount(t, ledger, "u-1")
	openAccount(t, ledger, "u-2")
	tightAccounts := testCloudSaveConfig()
	tightAccounts.MaxAccounts = 1
	if err := ledger.Configure(tightAccounts); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the account count = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testCloudSaveConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	wide := impl.Config{
		MaxAccounts: 8,
		MaxSlots:    5,
		MaxScan:     24,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	if err := ledger.Configure(impl.Config{
		MaxAccounts: 8,
		MaxSlots:    5,
		MaxScan:     -2,
	}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative scan ceiling = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, wide)
	}
	put := putSlot(t, ledger, "u-1", "slot-1", 4)
	if put.Revision != 3 || put.Stamp != 1 {
		t.Fatalf("Put after the wider bounds = %+v, want the first stamp at revision 3", put)
	}
	stats := ledger.Stats()
	if stats.Puts != 1 || stats.Rejects != 3 || stats.Accounts != 2 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one write and three rejections", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOpenAccountTable(t *testing.T) {
	ledger := impl.NewCloudSaveMerge(impl.Config{MaxAccounts: 3, MaxSlots: 3, MaxScan: 16})
	openAccount(t, ledger, "u-1")
	openAccount(t, ledger, "u-2")
	openAccount(t, ledger, "u-3")
	if _, err := ledger.OpenAccount("u-1"); !errors.Is(err, impl.ErrDuplicateAccount) {
		t.Fatalf("repeated OpenAccount = %v, want ErrDuplicateAccount", err)
	}
	if _, err := ledger.OpenAccount(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenAccount with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.OpenAccount("u-4"); !errors.Is(err, impl.ErrAccountLimit) {
		t.Fatalf("OpenAccount past the account capacity = %v, want ErrAccountLimit", err)
	}
	if got := ledger.AccountCount(); got != 3 {
		t.Fatalf("AccountCount() = %d, want 3", got)
	}
	wantStrings(t, "Accounts()", ledger.Accounts(), []string{"u-1", "u-2", "u-3"})
	if view, ok := ledger.Account("u-1"); !ok || view != (impl.AccountView{Account: "u-1", Revision: 1}) {
		t.Fatalf("Account(u-1) = %+v/%v, want an empty account at revision 1", view, ok)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if got := ledger.Stats().Rejects; got != 3 {
		t.Fatalf("Stats().Rejects = %d, want 3", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Accounts: 3, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want three empty accounts", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPutWritesLocalSlotIndex(t *testing.T) {
	ledger := newCloudSave(t)
	openAccount(t, ledger, "u-1")
	first := putSlot(t, ledger, "u-1", "slot-1", 4)
	if first != (impl.PutReceipt{
		Account: "u-1", Slot: "slot-1", Value: 4, Slots: 1, Stamp: 1, Scanned: first.Scanned, Revision: 2,
	}) {
		t.Fatalf("Put(slot-1, 4) = %+v, want the first version at revision 2", first)
	}
	second := putSlot(t, ledger, "u-1", "slot-2", 2)
	if second.Value != 2 || second.Slots != 2 || second.Stamp != 2 || second.Revision != 3 {
		t.Fatalf("Put(slot-2, 2) = %+v, want the second version at revision 3", second)
	}
	wantStrings(t, "Slots(u-1)", ledger.Slots("u-1"), []string{"slot-1", "slot-2"})
	if view, ok := ledger.Slot("u-1", "slot-1"); !ok || view != (impl.SlotView{
		Account: "u-1", Slot: "slot-1", Value: 4, Stamp: 1, Synced: false,
	}) {
		t.Fatalf("Slot(slot-1) = %+v/%v, want the local version", view, ok)
	}
	if view, ok := ledger.Account("u-1"); !ok || view != (impl.AccountView{
		Account: "u-1", Slots: 2, Remote: 0, Conflicts: 0, Revision: 3,
	}) {
		t.Fatalf("Account(u-1) = %+v/%v, want two local slots and no remote ones", view, ok)
	}
	if view, ok := ledger.RemoteSlot("u-1", "slot-1"); ok || view.Slot != "" {
		t.Fatalf("RemoteSlot(slot-1) = %+v/%v, want the remote side still empty", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Accounts: 1, Slots: 2, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want two local slots", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPushAndPullMirrorSlots(t *testing.T) {
	ledger := newCloudSave(t)
	openAccount(t, ledger, "u-1")
	putSlot(t, ledger, "u-1", "slot-1", 4)
	putSlot(t, ledger, "u-1", "slot-2", 2)
	pushed := pushAccount(t, ledger, "u-1")
	if pushed != (impl.PushReport{Account: "u-1", Pushed: 2, Slots: 2, Scanned: pushed.Scanned, Revision: 4}) {
		t.Fatalf("Push(u-1) = %+v, want two slots uploaded at revision 4", pushed)
	}
	wantStrings(t, "RemoteSlots(u-1)", ledger.RemoteSlots("u-1"), []string{"slot-1", "slot-2"})
	if view, ok := ledger.RemoteSlot("u-1", "slot-1"); !ok || view != (impl.SlotView{
		Account: "u-1", Slot: "slot-1", Value: 4, Stamp: 1, Synced: true,
	}) {
		t.Fatalf("RemoteSlot(slot-1) = %+v/%v, want the uploaded version", view, ok)
	}
	if view, ok := ledger.Slot("u-1", "slot-1"); !ok || !view.Synced || view.Value != 4 {
		t.Fatalf("Slot(slot-1) = %+v/%v, want it marked in step with the remote side", view, ok)
	}
	local := putSlot(t, ledger, "u-1", "slot-1", 7)
	if local.Stamp != 3 || local.Revision != 5 {
		t.Fatalf("Put(slot-1, 7) = %+v, want the third version at revision 5", local)
	}
	if view, ok := ledger.Slot("u-1", "slot-1"); !ok || view.Synced || view.Value != 7 {
		t.Fatalf("Slot(slot-1) = %+v/%v, want the newer local version out of step", view, ok)
	}
	pulled := pullAccount(t, ledger, "u-1")
	if pulled != (impl.PullReport{Account: "u-1", Pulled: 2, Slots: 2, Scanned: pulled.Scanned, Revision: 6}) {
		t.Fatalf("Pull(u-1) = %+v, want two slots downloaded at revision 6", pulled)
	}
	if view, ok := ledger.Slot("u-1", "slot-1"); !ok || view != (impl.SlotView{
		Account: "u-1", Slot: "slot-1", Value: 4, Stamp: 4, Synced: true,
	}) {
		t.Fatalf("Slot(slot-1) after the pull = %+v/%v, want the remote value under a fresh stamp", view, ok)
	}
	stats := ledger.Stats()
	if stats.Puts != 3 || stats.Pushes != 1 || stats.Pulls != 1 || stats.Slots != 2 {
		t.Fatalf("Stats() = %+v, want three writes, one upload and one download", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMergeResolvesNewerVersionStamp(t *testing.T) {
	ledger := newCloudSave(t)
	openAccount(t, ledger, "u-1")
	putSlot(t, ledger, "u-1", "slot-1", 4)
	putSlot(t, ledger, "u-1", "slot-2", 2)
	pushAccount(t, ledger, "u-1")
	putSlot(t, ledger, "u-1", "slot-1", 9)
	report := mergeAccount(t, ledger, "u-1")
	if report != (impl.MergeReport{
		Account: "u-1", Compared: 2, Merged: 1, Conflicts: 1, Scanned: report.Scanned, Revision: 6,
	}) {
		t.Fatalf("Merge(u-1) = %+v, want the newer local version to win at revision 6", report)
	}
	if view, ok := ledger.Slot("u-1", "slot-1"); !ok || view.Value != 9 {
		t.Fatalf("Slot(slot-1) = %+v/%v, want the winning value in the local table", view, ok)
	}
	if view, ok := ledger.Slot("u-1", "slot-2"); !ok || view.Value != 2 {
		t.Fatalf("Slot(slot-2) = %+v/%v, want the untouched slot kept", view, ok)
	}
	wantConflicts := []impl.ConflictView{{Account: "u-1", Slot: "slot-1", Local: 9, Remote: 4, Winner: "local"}}
	if got := ledger.Conflicts("u-1"); !slices.Equal(got, wantConflicts) {
		t.Fatalf("Conflicts(u-1) = %+v, want one recorded conflict", got)
	}
	if view, ok := ledger.Account("u-1"); !ok || view != (impl.AccountView{
		Account: "u-1", Slots: 2, Remote: 2, Conflicts: 1, Revision: 6,
	}) {
		t.Fatalf("Account(u-1) = %+v/%v, want two slots and one conflict", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Accounts: 1, Slots: 2, Remote: 2, Conflicts: 1, Revision: 6,
	}) {
		t.Fatalf("Summary() = %+v, want the merged shape", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDropRemovesBothSides(t *testing.T) {
	ledger := newCloudSave(t)
	openAccount(t, ledger, "u-1")
	putSlot(t, ledger, "u-1", "slot-1", 4)
	putSlot(t, ledger, "u-1", "slot-2", 2)
	pushAccount(t, ledger, "u-1")
	dropped, err := ledger.Drop("u-1", "slot-1")
	if err != nil {
		t.Fatalf("Drop(u-1, slot-1): %v", err)
	}
	if dropped != (impl.SlotView{Account: "u-1", Slot: "slot-1", Value: 4, Stamp: 1, Synced: true}) {
		t.Fatalf("Drop(u-1, slot-1) = %+v, want the removed slot", dropped)
	}
	wantStrings(t, "Slots(u-1)", ledger.Slots("u-1"), []string{"slot-2"})
	wantStrings(t, "RemoteSlots(u-1)", ledger.RemoteSlots("u-1"), []string{"slot-2"})
	if _, err := ledger.Drop("u-1", "slot-1"); !errors.Is(err, impl.ErrUnknownSlot) {
		t.Fatalf("repeated Drop = %v, want ErrUnknownSlot", err)
	}
	if view, ok := ledger.Account("u-1"); !ok || view != (impl.AccountView{
		Account: "u-1", Slots: 1, Remote: 1, Conflicts: 0, Revision: 5,
	}) {
		t.Fatalf("Account(u-1) after the drop = %+v/%v, want one slot on each side", view, ok)
	}
	if got := ledger.Stats().Drops; got != 1 {
		t.Fatalf("Stats().Drops = %d, want 1", got)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownAndDuplicateAccounts(t *testing.T) {
	ledger := newCloudSave(t)
	if _, err := ledger.OpenAccount(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenAccount with an empty identifier = %v, want ErrArgument", err)
	}
	openAccount(t, ledger, "u-1")
	if _, err := ledger.OpenAccount("u-1"); !errors.Is(err, impl.ErrDuplicateAccount) {
		t.Fatalf("repeated OpenAccount = %v, want ErrDuplicateAccount", err)
	}
	if _, err := ledger.Put("ghost", "slot-1", 1); !errors.Is(err, impl.ErrUnknownAccount) {
		t.Fatalf("Put on an unknown account = %v, want ErrUnknownAccount", err)
	}
	if _, err := ledger.Put("u-1", "", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Put on an empty slot = %v, want ErrArgument", err)
	}
	if _, err := ledger.Drop("ghost", "slot-1"); !errors.Is(err, impl.ErrUnknownAccount) {
		t.Fatalf("Drop on an unknown account = %v, want ErrUnknownAccount", err)
	}
	if view, ok := ledger.Slot("u-1", "slot-1"); ok || view.Slot != "" {
		t.Fatalf("Slot(slot-1) = %+v/%v, want the rejections to leave the table empty", view, ok)
	}
	if got := ledger.Stats().Rejects; got != 5 {
		t.Fatalf("Stats().Rejects = %d, want 5", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectSlotCeilingAndMissingSlots(t *testing.T) {
	cfg := testCloudSaveConfig()
	cfg.MaxSlots = 2
	ledger := impl.NewCloudSaveMerge(cfg)
	openAccount(t, ledger, "u-1")
	putSlot(t, ledger, "u-1", "slot-1", 4)
	putSlot(t, ledger, "u-1", "slot-2", 2)
	if _, err := ledger.Put("u-1", "slot-3", 7); !errors.Is(err, impl.ErrSlotLimit) {
		t.Fatalf("Put past the slot ceiling = %v, want ErrSlotLimit", err)
	}
	updated := putSlot(t, ledger, "u-1", "slot-1", 8)
	if updated.Slots != 2 {
		t.Fatalf("Put on an existing slot = %+v, want the slot table left at two", updated)
	}
	if _, err := ledger.Drop("u-1", "slot-9"); !errors.Is(err, impl.ErrUnknownSlot) {
		t.Fatalf("Drop of an unknown slot = %v, want ErrUnknownSlot", err)
	}
	if _, err := ledger.Pull(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Pull with an empty account = %v, want ErrArgument", err)
	}
	wantStrings(t, "Slots(u-1)", ledger.Slots("u-1"), []string{"slot-1", "slot-2"})
	if got := ledger.Stats().Rejects; got != 3 {
		t.Fatalf("Stats().Rejects = %d, want 3", got)
	}
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectPushPullMergeOnUnknownAccount(t *testing.T) {
	ledger := newCloudSave(t)
	if _, err := ledger.Push("ghost"); !errors.Is(err, impl.ErrUnknownAccount) {
		t.Fatalf("Push on an unknown account = %v, want ErrUnknownAccount", err)
	}
	if _, err := ledger.Pull("ghost"); !errors.Is(err, impl.ErrUnknownAccount) {
		t.Fatalf("Pull on an unknown account = %v, want ErrUnknownAccount", err)
	}
	if _, err := ledger.Merge("ghost"); !errors.Is(err, impl.ErrUnknownAccount) {
		t.Fatalf("Merge on an unknown account = %v, want ErrUnknownAccount", err)
	}
	if _, err := ledger.Merge(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Merge with an empty account = %v, want ErrArgument", err)
	}
	if got := ledger.Stats().Rejects; got != 4 {
		t.Fatalf("Stats().Rejects = %d, want 4", got)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAccountAndSlotQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxAccounts: 2,
		MaxSlots:    2,
		MaxScan:     16,
	}
	ledger := impl.NewCloudSaveMerge(cfg)
	openAccount(t, ledger, "u-1")
	openAccount(t, ledger, "u-2")
	if _, err := ledger.OpenAccount("u-3"); !errors.Is(err, impl.ErrAccountLimit) {
		t.Fatalf("OpenAccount past the account capacity = %v, want ErrAccountLimit", err)
	}
	putSlot(t, ledger, "u-1", "slot-1", 4)
	putSlot(t, ledger, "u-1", "slot-2", 2)
	if _, err := ledger.Put("u-1", "slot-3", 1); !errors.Is(err, impl.ErrSlotLimit) {
		t.Fatalf("Put past the slot capacity = %v, want ErrSlotLimit", err)
	}
	if _, err := ledger.Put("u-2", "slot-1", 1); err != nil {
		t.Fatalf("Put on the second account: %v", err)
	}
	stats := ledger.Stats()
	if stats.Accounts != 2 || stats.Slots != 3 || stats.Puts != 3 || stats.Rejects != 2 {
		t.Fatalf("Stats() = %+v, want three writes over two accounts and two rejections", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Accounts: 2, Slots: 3, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want three slots at revision 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetAndComparisonCount(t *testing.T) {
	ledger := impl.NewCloudSaveMerge(impl.Config{MaxAccounts: 4, MaxSlots: 4, MaxScan: 16})
	openAccount(t, ledger, "u-1")
	putSlot(t, ledger, "u-1", "slot-1", 1)
	putSlot(t, ledger, "u-1", "slot-2", 2)
	putSlot(t, ledger, "u-1", "slot-3", 3)
	pushAccount(t, ledger, "u-1")
	putSlot(t, ledger, "u-1", "slot-1", 9)
	putSlot(t, ledger, "u-1", "slot-4", 4)
	report := mergeAccount(t, ledger, "u-1")
	if report.Compared != 3 || report.Merged != 2 || report.Conflicts != 1 {
		t.Fatalf("Merge(u-1) = %+v, want three comparisons, two reconciliations and one conflict", report)
	}
	if report.Scanned > ledger.Config().MaxScan {
		t.Fatalf("Merge().Scanned = %d, want at most %d", report.Scanned, ledger.Config().MaxScan)
	}
	stats := ledger.Stats()
	if stats.Compared != 3 || stats.Merges != 1 || stats.Puts != 5 {
		t.Fatalf("Stats() = %+v, want three comparisons over five writes", stats)
	}
	if stats.Scanned < 1 || stats.Scanned > ledger.Config().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", stats.Scanned, ledger.Config().MaxScan)
	}
	if got := len(ledger.Conflicts("u-1")); got != 1 {
		t.Fatalf("len(Conflicts(u-1)) = %d, want one row for the conflicted slot", got)
	}
	if got := ledger.Summary().Conflicts; got != 1 {
		t.Fatalf("Summary().Conflicts = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsSlots(t *testing.T) {
	source := newCloudSave(t)
	openAccount(t, source, "u-1")
	openAccount(t, source, "u-2")
	putSlot(t, source, "u-1", "slot-1", 4)
	putSlot(t, source, "u-1", "slot-2", 2)
	pushAccount(t, source, "u-1")
	putSlot(t, source, "u-1", "slot-1", 9)
	mergeAccount(t, source, "u-1")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewCloudSaveMerge(impl.Config{
		MaxAccounts: 20,
		MaxSlots:    10,
		MaxScan:     64,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testCloudSaveConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testCloudSaveConfig())
	}
	if got := fresh.Generation(); got != source.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation())
	}
	wantStrings(t, "Accounts()", fresh.Accounts(), []string{"u-1", "u-2"})
	wantStrings(t, "Slots(u-1)", fresh.Slots("u-1"), []string{"slot-1", "slot-2"})
	wantStrings(t, "RemoteSlots(u-1)", fresh.RemoteSlots("u-1"), []string{"slot-1", "slot-2"})
	if view, ok := fresh.Slot("u-1", "slot-1"); !ok || view != (impl.SlotView{
		Account: "u-1", Slot: "slot-1", Value: 9, Stamp: 3, Synced: true,
	}) {
		t.Fatalf("Slot(slot-1) after restore = %+v/%v, want the merged version", view, ok)
	}
	if got := fresh.Conflicts("u-1"); len(got) != 1 || got[0].Winner != "local" {
		t.Fatalf("Conflicts(u-1) after restore = %+v, want the recorded conflict", got)
	}
	if view, ok := fresh.Account("u-2"); !ok || view.Slots != 0 || view.Revision != 2 {
		t.Fatalf("Account(u-2) after restore = %+v/%v, want the empty second account", view, ok)
	}
	opened := openAccount(t, fresh, "u-3")
	if opened.Revision != 8 {
		t.Fatalf("OpenAccount after restore = %+v, want revision 8", opened)
	}
	put := putSlot(t, fresh, "u-2", "slot-1", 5)
	if put.Stamp != 4 || put.Revision != 9 {
		t.Fatalf("Put after restore = %+v, want the next stamp at revision 9", put)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSnapshots(t *testing.T) {
	source := newCloudSave(t)
	openAccount(t, source, "u-1")
	putSlot(t, source, "u-1", "slot-1", 4)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newCloudSave(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	revision := fresh.Generation()
	for i, payload := range [][]byte{nil, []byte("not-a-cloud-save"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.Slot("u-1", "slot-1"); !ok || view.Value != 4 {
			t.Fatalf("Slot(slot-1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if got := fresh.Generation(); got != revision {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, revision)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelPutsOnDistinctAccounts(t *testing.T) {
	ledger := newCloudSave(t)
	accounts := []string{"u-1", "u-2", "u-3", "u-4"}
	for _, account := range accounts {
		openAccount(t, ledger, account)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(accounts))
	for i, account := range accounts {
		wg.Add(1)
		go func(account string, value int64) {
			defer wg.Done()
			if _, err := ledger.Put(account, "slot-1", value); err != nil {
				failures <- err
			}
		}(account, int64(i+1))
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Put: %v", err)
	}
	for i, account := range accounts {
		view, ok := ledger.Slot(account, "slot-1")
		if !ok || view.Value != int64(i+1) || view.Synced {
			t.Fatalf("Slot(%s, slot-1) = %+v/%v, want the value written by its own goroutine", account, view, ok)
		}
	}
	stats := ledger.Stats()
	if stats.Puts != int64(len(accounts)) || stats.Rejects != 0 || stats.Slots != len(accounts) {
		t.Fatalf("Stats() = %+v, want four parallel writes over four slots", stats)
	}
	if got := ledger.Generation(); got != 8 {
		t.Fatalf("Generation() = %d, want 8", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
