package task

import (
	"errors"
	"slices"
	"testing"

	impl "gsb/batch68-go-game-cloud-save-merge"
)

func TestAcceptanceShrinkSlotCeilingKeepsIndexAndSnapshot(t *testing.T) {
	cfg := impl.Config{MaxAccounts: 4, MaxSlots: 3, MaxScan: 32}
	ledger := impl.NewCloudSaveMerge(cfg)
	openAccount(t, ledger, "u-1")
	putSlot(t, ledger, "u-1", "slot-1", 1)
	putSlot(t, ledger, "u-1", "slot-2", 2)
	putSlot(t, ledger, "u-1", "slot-3", 3)
	pushAccount(t, ledger, "u-1")
	putSlot(t, ledger, "u-1", "slot-1", 10)
	mergeAccount(t, ledger, "u-1")

	tight := impl.Config{MaxAccounts: 4, MaxSlots: 1, MaxScan: 32}
	if err := ledger.Configure(tight); err != nil {
		t.Fatalf("Configure to a smaller slot ceiling: %v", err)
	}
	if got := ledger.Config(); got != tight {
		t.Fatalf("Config() = %+v, want tightened bounds %+v", got, tight)
	}
	if view, ok := ledger.Account("u-1"); !ok || view != (impl.AccountView{
		Account: "u-1", Slots: 3, Remote: 3, Conflicts: 1, Revision: 7,
	}) {
		t.Fatalf("Account after shrink = %+v/%v, want all three slots retained", view, ok)
	}

	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after shrink: %v", err)
	}
	restored := impl.NewCloudSaveMerge(impl.Config{MaxAccounts: 100, MaxSlots: 100, MaxScan: 100})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore tightened snapshot into a wide instance: %v", err)
	}
	if got := restored.Config(); got != tight {
		t.Fatalf("Config after restore = %+v, want snapshot ceiling %+v", got, tight)
	}
	wantSlots := []string{"slot-1", "slot-2", "slot-3"}
	wantStrings(t, "restored Slots", restored.Slots("u-1"), wantSlots)
	wantStrings(t, "restored RemoteSlots", restored.RemoteSlots("u-1"), wantSlots)
	if view, ok := restored.Slot("u-1", "slot-1"); !ok || view != (impl.SlotView{
		Account: "u-1", Slot: "slot-1", Value: 10, Stamp: 4, Synced: true,
	}) {
		t.Fatalf("restored conflict winner = %+v/%v", view, ok)
	}
	wantConflicts := []impl.ConflictView{{Account: "u-1", Slot: "slot-1", Local: 10, Remote: 1, Winner: "local"}}
	if got := restored.Conflicts("u-1"); !slices.Equal(got, wantConflicts) {
		t.Fatalf("restored conflicts = %+v, want %+v", got, wantConflicts)
	}

	if updated, err := restored.Put("u-1", "slot-2", 20); err != nil || updated.Slots != 3 || updated.Stamp != 5 || updated.Revision != 8 {
		t.Fatalf("update existing slot under tightened ceiling = %+v, %v", updated, err)
	}
	if _, err := restored.Put("u-1", "slot-4", 4); !errors.Is(err, impl.ErrSlotLimit) {
		t.Fatalf("new slot under tightened ceiling = %v, want ErrSlotLimit", err)
	}
	wantStrings(t, "Slots after rejected expansion", restored.Slots("u-1"), wantSlots)
	if err := restored.Validate(); err != nil {
		t.Fatalf("Validate restored ledger: %v", err)
	}
}

func TestAcceptanceRepeatedMergeReplacesConflictInsteadOfAccumulating(t *testing.T) {
	cfg := impl.Config{MaxAccounts: 4, MaxSlots: 4, MaxScan: 32}
	ledger := impl.NewCloudSaveMerge(cfg)
	openAccount(t, ledger, "u-1")
	putSlot(t, ledger, "u-1", "slot-a", 1)
	putSlot(t, ledger, "u-1", "slot-b", 2)
	pushAccount(t, ledger, "u-1")
	putSlot(t, ledger, "u-1", "slot-a", 10)
	putSlot(t, ledger, "u-1", "slot-c", 3)

	first := mergeAccount(t, ledger, "u-1")
	if first.Compared != 2 || first.Merged != 2 || first.Conflicts != 1 {
		t.Fatalf("first merge = %+v, want 2 common comparisons, 2 reconciliations and 1 conflict", first)
	}
	wantWinner := impl.SlotView{Account: "u-1", Slot: "slot-a", Value: 10, Stamp: 3, Synced: true}
	if local, ok := ledger.Slot("u-1", "slot-a"); !ok || local != wantWinner {
		t.Fatalf("local winner = %+v/%v, want %+v", local, ok, wantWinner)
	}
	if remote, ok := ledger.RemoteSlot("u-1", "slot-a"); !ok || remote != wantWinner {
		t.Fatalf("remote winner = %+v/%v, want both sides converged to %+v", remote, ok, wantWinner)
	}

	for range 100 {
		report := mergeAccount(t, ledger, "u-1")
		if report.Compared != 3 || report.Merged != 0 || report.Conflicts != 0 {
			t.Fatalf("idle repeated merge = %+v, want no new reconciliation", report)
		}
	}
	if got := len(ledger.Conflicts("u-1")); got != 1 {
		t.Fatalf("conflict rows after 101 merges = %d, want exactly 1", got)
	}
	if summary := ledger.Summary(); summary.Conflicts != 1 || summary.Slots != 3 || summary.Remote != 3 {
		t.Fatalf("summary after repeated merges = %+v", summary)
	}
	stats := ledger.Stats()
	if stats.Merges != 101 || stats.Compared != 302 {
		t.Fatalf("merge stats = %+v, want 101 merges and 302 comparisons", stats)
	}

	putSlot(t, ledger, "u-1", "slot-a", 11)
	if got := len(ledger.Conflicts("u-1")); got != 0 {
		t.Fatalf("a later local write should clear the old conflict, got %d rows", got)
	}
	next := mergeAccount(t, ledger, "u-1")
	if next.Conflicts != 1 {
		t.Fatalf("renewed conflict merge = %+v, want one conflict", next)
	}
	wantReplaced := []impl.ConflictView{{Account: "u-1", Slot: "slot-a", Local: 11, Remote: 10, Winner: "local"}}
	if got := ledger.Conflicts("u-1"); !slices.Equal(got, wantReplaced) {
		t.Fatalf("conflict ledger after renewed conflict = %+v, want replaced row %+v", got, wantReplaced)
	}
	wantNewWinner := impl.SlotView{Account: "u-1", Slot: "slot-a", Value: 11, Stamp: 5, Synced: true}
	if local, _ := ledger.Slot("u-1", "slot-a"); local != wantNewWinner {
		t.Fatalf("local after renewed merge = %+v, want %+v", local, wantNewWinner)
	}
	if remote, _ := ledger.RemoteSlot("u-1", "slot-a"); remote != wantNewWinner {
		t.Fatalf("remote after renewed merge = %+v, want %+v", remote, wantNewWinner)
	}
	for range 10 {
		mergeAccount(t, ledger, "u-1")
	}
	if got := len(ledger.Conflicts("u-1")); got != 1 {
		t.Fatalf("conflict rows after another repeated run = %d, want exactly 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate after repeated merges: %v", err)
	}
}

func TestAcceptanceAllIdentifierAndCapacityRejectionsStayAtomic(t *testing.T) {
	ledger := impl.NewCloudSaveMerge(impl.Config{MaxAccounts: 2, MaxSlots: 2, MaxScan: 16})
	if _, err := ledger.OpenAccount(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenAccount empty = %v, want ErrArgument", err)
	}
	openAccount(t, ledger, "u-1")
	putSlot(t, ledger, "u-1", "s-1", 1)
	pushAccount(t, ledger, "u-1")
	beforeRevision := ledger.Generation()

	rejections := []struct {
		name string
		run  func() error
		want error
	}{
		{"empty account put", func() error { _, err := ledger.Put("", "s-1", 1); return err }, impl.ErrArgument},
		{"unknown account put", func() error { _, err := ledger.Put("ghost", "s-1", 1); return err }, impl.ErrUnknownAccount},
		{"empty slot put", func() error { _, err := ledger.Put("u-1", "", 1); return err }, impl.ErrArgument},
		{"unknown account drop", func() error { _, err := ledger.Drop("ghost", "s-1"); return err }, impl.ErrUnknownAccount},
		{"unknown slot drop", func() error { _, err := ledger.Drop("u-1", "missing"); return err }, impl.ErrUnknownSlot},
		{"unknown account push", func() error { _, err := ledger.Push("ghost"); return err }, impl.ErrUnknownAccount},
		{"empty account push", func() error { _, err := ledger.Push(""); return err }, impl.ErrArgument},
		{"unknown account pull", func() error { _, err := ledger.Pull("ghost"); return err }, impl.ErrUnknownAccount},
		{"empty account pull", func() error { _, err := ledger.Pull(""); return err }, impl.ErrArgument},
		{"unknown account merge", func() error { _, err := ledger.Merge("ghost"); return err }, impl.ErrUnknownAccount},
		{"empty account merge", func() error { _, err := ledger.Merge(""); return err }, impl.ErrArgument},
	}
	for _, rejection := range rejections {
		if err := rejection.run(); !errors.Is(err, rejection.want) {
			t.Fatalf("%s = %v, want %v", rejection.name, err, rejection.want)
		}
	}
	if _, err := ledger.OpenAccount("u-2"); err != nil {
		t.Fatalf("opening second account should fit capacity 2: %v", err)
	}
	if _, err := ledger.OpenAccount("u-3"); !errors.Is(err, impl.ErrAccountLimit) {
		t.Fatalf("third account = %v, want ErrAccountLimit", err)
	}
	if _, err := ledger.Put("u-1", "s-2", 2); err != nil {
		t.Fatalf("second existing-capacity slot: %v", err)
	}
	if _, err := ledger.Put("u-1", "s-3", 3); !errors.Is(err, impl.ErrSlotLimit) {
		t.Fatalf("third slot = %v, want ErrSlotLimit", err)
	}

	after := ledger.Summary()
	if after.Accounts != 2 || after.Slots != 2 || after.Remote != 1 || after.Conflicts != 0 {
		t.Fatalf("summary after rejections and valid expansion = %+v", after)
	}
	if ledger.Generation() <= beforeRevision {
		t.Fatalf("generation should advance only for accepted calls: before=%d after=%d", beforeRevision, ledger.Generation())
	}
	if got := ledger.Slots("u-1"); !slices.Equal(got, []string{"s-1", "s-2"}) {
		t.Fatalf("Slots(u-1) = %v, want s-1,s-2", got)
	}
	if got := ledger.RemoteSlots("u-1"); !slices.Equal(got, []string{"s-1"}) {
		t.Fatalf("RemoteSlots(u-1) = %v, want only uploaded s-1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate after rejection matrix: %v", err)
	}
}

func TestAcceptanceStaleSnapshotIsRejectedAtomically(t *testing.T) {
	source := impl.NewCloudSaveMerge(impl.Config{MaxAccounts: 2, MaxSlots: 2, MaxScan: 16})
	openAccount(t, source, "u-1")
	putSlot(t, source, "u-1", "slot-1", 4)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	target := newCloudSave(t)
	if err := target.Restore(data); err != nil {
		t.Fatalf("initial Restore: %v", err)
	}
	if _, err := target.Put("u-1", "slot-1", 9); err != nil {
		t.Fatalf("Put after Restore: %v", err)
	}
	revision := target.Generation()
	if err := target.Restore(data); !errors.Is(err, impl.ErrStaleSnapshot) {
		t.Fatalf("Restore older snapshot = %v, want ErrStaleSnapshot", err)
	}
	if view, ok := target.Slot("u-1", "slot-1"); !ok || view.Value != 9 {
		t.Fatalf("slot changed after stale Restore: %+v/%v", view, ok)
	}
	if got := target.Generation(); got != revision {
		t.Fatalf("Generation after stale Restore = %d, want %d", got, revision)
	}
	if got := target.Stats().Restores; got != 1 {
		t.Fatalf("Restores = %d, want rejected stale payload not counted", got)
	}
	if err := target.Validate(); err != nil {
		t.Fatalf("Validate after stale Restore: %v", err)
	}
}
