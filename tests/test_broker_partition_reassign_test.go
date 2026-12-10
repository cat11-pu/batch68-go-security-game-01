package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-broker-partition-reassign"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxBrokers:    5,
		MaxPartitions: 40,
		MaxHandovers:  4,
		MaxScan:       32,
	}
}

func newLedger(t *testing.T) *impl.PartitionOwnershipLedger {
	t.Helper()
	return impl.NewPartitionOwnershipLedger(testConfig())
}

func mustBroker(t *testing.T, ledger *impl.PartitionOwnershipLedger, broker string) impl.BrokerView {
	t.Helper()
	view, err := ledger.RegisterBroker(broker)
	if err != nil {
		t.Fatalf("RegisterBroker(%s): %v", broker, err)
	}
	return view
}

func mustPartition(t *testing.T, ledger *impl.PartitionOwnershipLedger, partition, broker string) impl.PartitionView {
	t.Helper()
	view, err := ledger.CreatePartition(partition, broker)
	if err != nil {
		t.Fatalf("CreatePartition(%s, %s): %v", partition, broker, err)
	}
	return view
}

func mustAppend(t *testing.T, ledger *impl.PartitionOwnershipLedger, partition, broker string, epoch uint64) impl.AppendReceipt {
	t.Helper()
	receipt, err := ledger.Append(partition, broker, epoch)
	if err != nil {
		t.Fatalf("Append(%s, %s, %d): %v", partition, broker, epoch, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func mustSeal(t *testing.T, ledger *impl.PartitionOwnershipLedger, partition string, epoch uint64) impl.SealReceipt {
	t.Helper()
	receipt, err := ledger.Seal(partition, epoch)
	if err != nil {
		t.Fatalf("Seal(%s, %d): %v", partition, epoch, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func sortedIDs(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return out
}

func wantIDs(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(sortedIDs(got), sortedIDs(want)) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func sortedOwnership(in []impl.OwnershipView) []impl.OwnershipView {
	out := slices.Clone(in)
	slices.SortFunc(out, func(a, b impl.OwnershipView) int {
		if a.Partition < b.Partition {
			return -1
		}
		if a.Partition > b.Partition {
			return 1
		}
		return 0
	})
	return out
}

func TestNewLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewPartitionOwnershipLedger(testConfig())
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := ledger.Revision(); got != 0 {
		t.Fatalf("Revision() = %d, want 0", got)
	}
	if got := ledger.BrokerCount(); got != 0 {
		t.Fatalf("BrokerCount() = %d, want 0", got)
	}
	if got := ledger.Brokers(); len(got) != 0 {
		t.Fatalf("Brokers() = %v, want none", got)
	}
	if view, ok := ledger.Broker("b1"); ok || view.Broker != "" {
		t.Fatalf("Broker(b1) = %+v/%v, want an unknown broker", view, ok)
	}
	if got := ledger.PartitionCount(); got != 0 {
		t.Fatalf("PartitionCount() = %d, want 0", got)
	}
	if got := ledger.Partitions(); len(got) != 0 {
		t.Fatalf("Partitions() = %v, want none", got)
	}
	if view, ok := ledger.Partition("p1"); ok || view.Partition != "" {
		t.Fatalf("Partition(p1) = %+v/%v, want an unknown partition", view, ok)
	}
	if view, ok := ledger.Ownership("p1"); ok || view.Owner != "" {
		t.Fatalf("Ownership(p1) = %+v/%v, want an unknown partition", view, ok)
	}
	if got := ledger.BrokerPartitions("b1"); len(got) != 0 {
		t.Fatalf("BrokerPartitions(b1) = %v, want none", got)
	}
	if got := ledger.Assignments(); len(got) != 0 {
		t.Fatalf("Assignments() = %v, want none", got)
	}
	if got := ledger.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() = %d, want 0", got)
	}
	if got := ledger.Plans(); len(got) != 0 {
		t.Fatalf("Plans() = %v, want none", got)
	}
	if plan, ok := ledger.Plan(1); ok || plan.Partition != "" {
		t.Fatalf("Plan(1) = %+v/%v, want no plan", plan, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastAppend(); got != (impl.AppendReceipt{}) {
		t.Fatalf("LastAppend() = %+v, want zero", got)
	}
	if got := ledger.LastHandover(); got != (impl.HandoverReport{}) {
		t.Fatalf("LastHandover() = %+v, want zero", got)
	}
	if got := ledger.LastSeal(); got != (impl.SealReceipt{}) {
		t.Fatalf("LastSeal() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := newLedger(t)
	mustBroker(t, ledger, "b1")
	mustPartition(t, ledger, "p1", "b1")
	mustAppend(t, ledger, "p1", "b1", 1)
	if got := ledger.Revision(); got != 3 {
		t.Fatalf("Revision() = %d, want 3", got)
	}
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxBrokers = 0 },
		func(c *impl.Config) { c.MaxPartitions = 0 },
		func(c *impl.Config) { c.MaxHandovers = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		bad := testConfig()
		patch(&bad)
		if err := ledger.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := ledger.Revision(); got != 3 {
		t.Fatalf("Revision() after rejected bounds = %d, want 3", got)
	}
	if got := ledger.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsTighterAndWiderBounds(t *testing.T) {
	ledger := newLedger(t)
	tight := impl.Config{MaxBrokers: 2, MaxPartitions: 20, MaxHandovers: 2, MaxScan: 16}
	if err := ledger.Configure(tight); err != nil {
		t.Fatalf("Configure(%+v): %v", tight, err)
	}
	if got := ledger.Config(); got != tight {
		t.Fatalf("Config() = %+v, want %+v", got, tight)
	}
	if got := ledger.Revision(); got != 0 {
		t.Fatalf("Revision() after Configure = %d, want 0", got)
	}
	wide := impl.Config{MaxBrokers: 8, MaxPartitions: 60, MaxHandovers: 6, MaxScan: 48}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustBroker(t, ledger, "b1")
	mustBroker(t, ledger, "b2")
	mustBroker(t, ledger, "b3")
	mustPartition(t, ledger, "p1", "b1")
	mustPartition(t, ledger, "p2", "b2")
	if got := ledger.Revision(); got != 5 {
		t.Fatalf("Revision() = %d, want 5", got)
	}
	if got := ledger.Stats().Rejected; got != 0 {
		t.Fatalf("Stats().Rejected = %d, want 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterBrokerAndCreatePartition(t *testing.T) {
	ledger := newLedger(t)
	first := mustBroker(t, ledger, "b1")
	if first != (impl.BrokerView{Broker: "b1", Partitions: 0, Revision: 1}) {
		t.Fatalf("RegisterBroker(b1) = %+v, want an empty broker at revision 1", first)
	}
	second := mustBroker(t, ledger, "b2")
	if second != (impl.BrokerView{Broker: "b2", Partitions: 0, Revision: 2}) {
		t.Fatalf("RegisterBroker(b2) = %+v, want an empty broker at revision 2", second)
	}
	view := mustPartition(t, ledger, "p1", "b1")
	wantView := impl.PartitionView{Partition: "p1", Owner: "b1", Epoch: 1, Offset: 0, Sealed: false, SealedEpoch: 0, Revision: 3}
	if view != wantView {
		t.Fatalf("CreatePartition(p1, b1) = %+v, want %+v", view, wantView)
	}
	mustPartition(t, ledger, "p2", "b1")
	mustPartition(t, ledger, "p3", "b2")
	if got, ok := ledger.Broker("b1"); !ok || got != (impl.BrokerView{Broker: "b1", Partitions: 2, Revision: 4}) {
		t.Fatalf("Broker(b1) = %+v/%v, want two partitions at revision 4", got, ok)
	}
	if got, ok := ledger.Broker("b2"); !ok || got != (impl.BrokerView{Broker: "b2", Partitions: 1, Revision: 5}) {
		t.Fatalf("Broker(b2) = %+v/%v, want one partition at revision 5", got, ok)
	}
	if got, ok := ledger.Partition("p1"); !ok || got != wantView {
		t.Fatalf("Partition(p1) = %+v/%v, want the created view", got, ok)
	}
	wantIDs(t, "BrokerPartitions(b1)", ledger.BrokerPartitions("b1"), []string{"p1", "p2"})
	wantIDs(t, "BrokerPartitions(b2)", ledger.BrokerPartitions("b2"), []string{"p3"})
	want := []impl.OwnershipView{
		{Partition: "p1", Owner: "b1", Epoch: 1},
		{Partition: "p2", Owner: "b1", Epoch: 1},
		{Partition: "p3", Owner: "b2", Epoch: 1},
	}
	if got := sortedOwnership(ledger.Assignments()); !slices.Equal(got, want) {
		t.Fatalf("Assignments() = %+v, want %+v", got, want)
	}
	if got, ok := ledger.Ownership("p2"); !ok || got != (impl.OwnershipView{Partition: "p2", Owner: "b1", Epoch: 1}) {
		t.Fatalf("Ownership(p2) = %+v/%v, want the first broker at epoch 1", got, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Brokers: 2, Partitions: 3, OpenPlans: 0, Sealed: 0, Offset: 0, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want two brokers over three partitions", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{Registered: 2, Created: 3, Brokers: 2, Partitions: 3, Revision: 5}) {
		t.Fatalf("Stats() = %+v, want two registrations and three partitions", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAppendAdvancesOffset(t *testing.T) {
	ledger := newLedger(t)
	mustBroker(t, ledger, "b1")
	mustPartition(t, ledger, "p1", "b1")
	first := mustAppend(t, ledger, "p1", "b1", 1)
	first.Scanned = 0
	if first != (impl.AppendReceipt{Partition: "p1", Broker: "b1", Epoch: 1, Offset: 1, Revision: 3}) {
		t.Fatalf("Append(p1, b1, 1) = %+v, want the first offset at revision 3", first)
	}
	second := mustAppend(t, ledger, "p1", "b1", 1)
	second.Scanned = 0
	if second != (impl.AppendReceipt{Partition: "p1", Broker: "b1", Epoch: 1, Offset: 2, Revision: 4}) {
		t.Fatalf("Append(p1, b1, 1) = %+v, want the second offset at revision 4", second)
	}
	wantView := impl.PartitionView{Partition: "p1", Owner: "b1", Epoch: 1, Offset: 2, Sealed: false, SealedEpoch: 0, Revision: 4}
	if got, ok := ledger.Partition("p1"); !ok || got != wantView {
		t.Fatalf("Partition(p1) = %+v/%v, want offset 2", got, ok)
	}
	lastAppend := ledger.LastAppend()
	lastAppend.Scanned = 0
	if lastAppend != second {
		t.Fatalf("LastAppend() = %+v, want %+v", lastAppend, second)
	}
	stats := ledger.Stats()
	if stats.Appended != 2 || stats.Offset != 2 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two appends at offset 2", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Brokers: 1, Partitions: 1, Offset: 2, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want one partition at offset 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestHandoverMovesOwnershipAndEpoch(t *testing.T) {
	ledger := newLedger(t)
	mustBroker(t, ledger, "b1")
	mustBroker(t, ledger, "b2")
	mustPartition(t, ledger, "p1", "b1")
	mustAppend(t, ledger, "p1", "b1", 1)
	report, err := ledger.Handover("p1", "b2", 1)
	if err != nil {
		t.Fatalf("Handover(p1, b2, 1): %v", err)
	}
	checkScanned(t, report.Scanned, testConfig().MaxScan)
	report.Scanned = 0
	if report != (impl.HandoverReport{ID: 1, Partition: "p1", From: "b1", To: "b2", Epoch: 2, Moved: 1, Revision: 5}) {
		t.Fatalf("Handover(p1, b2, 1) = %+v, want the second epoch at revision 5", report)
	}
	if got, ok := ledger.Ownership("p1"); !ok || got != (impl.OwnershipView{Partition: "p1", Owner: "b2", Epoch: 2}) {
		t.Fatalf("Ownership(p1) = %+v/%v, want the second broker at epoch 2", got, ok)
	}
	wantView := impl.PartitionView{Partition: "p1", Owner: "b2", Epoch: 2, Offset: 1, Sealed: false, SealedEpoch: 0, Revision: 5}
	if got, ok := ledger.Partition("p1"); !ok || got != wantView {
		t.Fatalf("Partition(p1) = %+v/%v, want the ownership pair moved", got, ok)
	}
	wantIDs(t, "BrokerPartitions(b1)", ledger.BrokerPartitions("b1"), nil)
	wantIDs(t, "BrokerPartitions(b2)", ledger.BrokerPartitions("b2"), []string{"p1"})
	receipt := mustAppend(t, ledger, "p1", "b2", 2)
	receipt.Scanned = 0
	if receipt != (impl.AppendReceipt{Partition: "p1", Broker: "b2", Epoch: 2, Offset: 2, Revision: 6}) {
		t.Fatalf("Append(p1, b2, 2) = %+v, want the new epoch to continue the offset", receipt)
	}
	stats := ledger.Stats()
	if stats.Handovers != 1 || stats.Appended != 2 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want one handover and two appends", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTwoPhaseHandoverCommit(t *testing.T) {
	ledger := newLedger(t)
	mustBroker(t, ledger, "b1")
	mustBroker(t, ledger, "b2")
	mustBroker(t, ledger, "b3")
	mustPartition(t, ledger, "p1", "b1")
	mustPartition(t, ledger, "p2", "b1")
	plan, err := ledger.BeginHandover("p1", "b2", 1)
	if err != nil {
		t.Fatalf("BeginHandover(p1, b2, 1): %v", err)
	}
	wantPlan := impl.HandoverPlan{ID: 1, Partition: "p1", From: "b1", To: "b2", Epoch: 1, Revision: 5}
	if plan != wantPlan {
		t.Fatalf("BeginHandover(p1, b2, 1) = %+v, want %+v", plan, wantPlan)
	}
	if got := ledger.Revision(); got != 5 {
		t.Fatalf("Revision() after Begin = %d, want 5", got)
	}
	if got := ledger.PlanCount(); got != 1 {
		t.Fatalf("PlanCount() = %d, want 1", got)
	}
	if got, ok := ledger.Plan(plan.ID); !ok || got != wantPlan {
		t.Fatalf("Plan(1) = %+v/%v, want the open plan", got, ok)
	}
	if got := ledger.Plans(); len(got) != 1 || got[0] != wantPlan {
		t.Fatalf("Plans() = %+v, want the open plan", got)
	}
	report, err := ledger.CommitHandover(plan.ID, 1)
	if err != nil {
		t.Fatalf("CommitHandover(1, 1): %v", err)
	}
	checkScanned(t, report.Scanned, testConfig().MaxScan)
	report.Scanned = 0
	if report != (impl.HandoverReport{ID: 1, Partition: "p1", From: "b1", To: "b2", Epoch: 2, Moved: 1, Revision: 6}) {
		t.Fatalf("CommitHandover(1, 1) = %+v, want the move at revision 6", report)
	}
	if got := ledger.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() after Commit = %d, want 0", got)
	}
	second, err := ledger.BeginHandover("p2", "b3", 1)
	if err != nil {
		t.Fatalf("BeginHandover(p2, b3, 1): %v", err)
	}
	if second.ID != 2 || second.Revision != 6 {
		t.Fatalf("BeginHandover(p2, b3, 1) = %+v, want plan 2 prepared at revision 6", second)
	}
	if err := ledger.AbortHandover(second.ID); err != nil {
		t.Fatalf("AbortHandover(%d): %v", second.ID, err)
	}
	if got := ledger.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() after Abort = %d, want 0", got)
	}
	if got := ledger.Revision(); got != 6 {
		t.Fatalf("Revision() after Abort = %d, want 6", got)
	}
	third, err := ledger.BeginHandover("p2", "b3", 1)
	if err != nil {
		t.Fatalf("BeginHandover(p2, b3, 1) again: %v", err)
	}
	if third.ID != 3 {
		t.Fatalf("BeginHandover again = %+v, want plan 3", third)
	}
	if _, err := ledger.CommitHandover(third.ID, 1); err != nil {
		t.Fatalf("CommitHandover(%d, 1): %v", third.ID, err)
	}
	if got, ok := ledger.Ownership("p2"); !ok || got != (impl.OwnershipView{Partition: "p2", Owner: "b3", Epoch: 2}) {
		t.Fatalf("Ownership(p2) = %+v/%v, want the third broker at epoch 2", got, ok)
	}
	stats := ledger.Stats()
	if stats.Handovers != 2 || stats.OpenPlans != 0 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want two handovers at revision 7", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEmptyIdentifiersAndUnknownTargets(t *testing.T) {
	ledger := newLedger(t)
	if _, err := ledger.RegisterBroker(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterBroker with an empty broker = %v, want ErrArgument", err)
	}
	mustBroker(t, ledger, "b1")
	if _, err := ledger.CreatePartition("", "b1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreatePartition with an empty partition = %v, want ErrArgument", err)
	}
	if _, err := ledger.CreatePartition("p1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreatePartition with an empty broker = %v, want ErrArgument", err)
	}
	if _, err := ledger.CreatePartition("p1", "ghost"); !errors.Is(err, impl.ErrBrokerNotFound) {
		t.Fatalf("CreatePartition on a missing broker = %v, want ErrBrokerNotFound", err)
	}
	if _, err := ledger.Append("p9", "b1", 1); !errors.Is(err, impl.ErrPartitionMiss) {
		t.Fatalf("Append on a missing partition = %v, want ErrPartitionMiss", err)
	}
	mustPartition(t, ledger, "p1", "b1")
	if _, err := ledger.Append("p1", "ghost", 1); !errors.Is(err, impl.ErrBrokerNotFound) {
		t.Fatalf("Append by a missing broker = %v, want ErrBrokerNotFound", err)
	}
	if _, err := ledger.BeginHandover("p1", "ghost", 1); !errors.Is(err, impl.ErrBrokerNotFound) {
		t.Fatalf("BeginHandover to a missing broker = %v, want ErrBrokerNotFound", err)
	}
	if _, err := ledger.BeginHandover("p9", "b1", 1); !errors.Is(err, impl.ErrPartitionMiss) {
		t.Fatalf("BeginHandover of a missing partition = %v, want ErrPartitionMiss", err)
	}
	if got := ledger.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if got := ledger.Revision(); got != 2 {
		t.Fatalf("Revision() = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDuplicateAndSameBroker(t *testing.T) {
	ledger := newLedger(t)
	mustBroker(t, ledger, "b1")
	mustBroker(t, ledger, "b2")
	if _, err := ledger.RegisterBroker("b1"); !errors.Is(err, impl.ErrBrokerExists) {
		t.Fatalf("RegisterBroker twice = %v, want ErrBrokerExists", err)
	}
	mustPartition(t, ledger, "p1", "b1")
	if _, err := ledger.CreatePartition("p1", "b2"); !errors.Is(err, impl.ErrPartitionExists) {
		t.Fatalf("CreatePartition twice = %v, want ErrPartitionExists", err)
	}
	if _, err := ledger.BeginHandover("p1", "b1", 1); !errors.Is(err, impl.ErrSameBroker) {
		t.Fatalf("BeginHandover to the current owner = %v, want ErrSameBroker", err)
	}
	if _, err := ledger.BeginHandover("p1", "b2", 5); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("BeginHandover with a foreign epoch = %v, want ErrStaleEpoch", err)
	}
	if _, err := ledger.CommitHandover(99, 1); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("CommitHandover(99) = %v, want ErrPlanNotFound", err)
	}
	if err := ledger.AbortHandover(99); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("AbortHandover(99) = %v, want ErrPlanNotFound", err)
	}
	if got := ledger.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() = %d, want 0", got)
	}
	if got := ledger.Revision(); got != 3 {
		t.Fatalf("Revision() = %d, want rejected plans to leave it at 3", got)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSealRejectsFurtherAppends(t *testing.T) {
	ledger := newLedger(t)
	mustBroker(t, ledger, "b1")
	mustPartition(t, ledger, "p1", "b1")
	mustAppend(t, ledger, "p1", "b1", 1)
	seal := mustSeal(t, ledger, "p1", 1)
	seal.Scanned = 0
	if seal != (impl.SealReceipt{Partition: "p1", Epoch: 1, Watermark: 1, Sealed: 1, Revision: 4}) {
		t.Fatalf("Seal(p1, 1) = %+v, want the first epoch sealed at revision 4", seal)
	}
	if _, err := ledger.Seal("p1", 1); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("Seal twice = %v, want ErrSealed", err)
	}
	if _, err := ledger.Append("p1", "b1", 1); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("Append on a sealed partition = %v, want ErrSealed", err)
	}
	mustPartition(t, ledger, "p2", "b1")
	if _, err := ledger.Seal("p2", 9); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("Seal with a foreign epoch = %v, want ErrStaleEpoch", err)
	}
	if got, ok := ledger.Partition("p1"); !ok || !got.Sealed || got.SealedEpoch != 1 {
		t.Fatalf("Partition(p1) = %+v/%v, want the first epoch sealed", got, ok)
	}
	lastSeal := ledger.LastSeal()
	lastSeal.Scanned = 0
	if lastSeal != seal {
		t.Fatalf("LastSeal() = %+v, want %+v", lastSeal, seal)
	}
	if got := ledger.Summary(); got != (impl.Summary{Brokers: 1, Partitions: 2, OpenPlans: 0, Sealed: 1, Offset: 1, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want one sealed partition", got)
	}
	stats := ledger.Stats()
	if stats.Seals != 1 || stats.Rejected != 3 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one seal and three rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBrokerQuotaRejectsExtraBrokers(t *testing.T) {
	cfg := testConfig()
	cfg.MaxBrokers = 3
	ledger := impl.NewPartitionOwnershipLedger(cfg)
	for i := 1; i <= 3; i++ {
		mustBroker(t, ledger, fmt.Sprintf("b%d", i))
	}
	if _, err := ledger.RegisterBroker("b4"); !errors.Is(err, impl.ErrBrokerLimit) {
		t.Fatalf("RegisterBroker past the budget = %v, want ErrBrokerLimit", err)
	}
	if got := ledger.BrokerCount(); got != 3 {
		t.Fatalf("BrokerCount() = %d, want 3", got)
	}
	if got := ledger.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPartitionAndHandoverQuotas(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPartitions = 4
	cfg.MaxHandovers = 1
	ledger := impl.NewPartitionOwnershipLedger(cfg)
	mustBroker(t, ledger, "b1")
	mustBroker(t, ledger, "b2")
	for i := 1; i <= 4; i++ {
		mustPartition(t, ledger, fmt.Sprintf("p%d", i), "b1")
	}
	if _, err := ledger.CreatePartition("p5", "b1"); !errors.Is(err, impl.ErrPartitionLimit) {
		t.Fatalf("CreatePartition past the budget = %v, want ErrPartitionLimit", err)
	}
	if _, err := ledger.BeginHandover("p1", "b2", 1); err != nil {
		t.Fatalf("BeginHandover(p1, b2, 1): %v", err)
	}
	if _, err := ledger.BeginHandover("p2", "b2", 1); !errors.Is(err, impl.ErrHandoverLimit) {
		t.Fatalf("BeginHandover past the plan budget = %v, want ErrHandoverLimit", err)
	}
	if got := ledger.PartitionCount(); got != 4 {
		t.Fatalf("PartitionCount() = %d, want 4", got)
	}
	if got := ledger.PlanCount(); got != 1 {
		t.Fatalf("PlanCount() = %d, want 1", got)
	}
	if got := ledger.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsLedger(t *testing.T) {
	source := newLedger(t)
	mustBroker(t, source, "b1")
	mustBroker(t, source, "b2")
	mustPartition(t, source, "p1", "b1")
	mustPartition(t, source, "p2", "b1")
	mustPartition(t, source, "p3", "b1")
	mustAppend(t, source, "p1", "b1", 1)
	mustAppend(t, source, "p2", "b1", 1)
	if _, err := source.Handover("p1", "b2", 1); err != nil {
		t.Fatalf("Handover(p1, b2, 1): %v", err)
	}
	mustSeal(t, source, "p2", 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewPartitionOwnershipLedger(impl.Config{
		MaxBrokers:    9,
		MaxPartitions: 90,
		MaxHandovers:  9,
		MaxScan:       64,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Revision(); got != 9 {
		t.Fatalf("Revision() after restore = %d, want 9", got)
	}
	if got := fresh.BrokerCount(); got != 2 {
		t.Fatalf("BrokerCount() after restore = %d, want 2", got)
	}
	if got := fresh.PartitionCount(); got != 3 {
		t.Fatalf("PartitionCount() after restore = %d, want 3", got)
	}
	if got, ok := fresh.Ownership("p1"); !ok || got != (impl.OwnershipView{Partition: "p1", Owner: "b2", Epoch: 2}) {
		t.Fatalf("Ownership(p1) after restore = %+v/%v, want the moved pair", got, ok)
	}
	if got, ok := fresh.Partition("p2"); !ok || !got.Sealed || got.SealedEpoch != 1 || got.Offset != 1 {
		t.Fatalf("Partition(p2) after restore = %+v/%v, want the sealed first epoch", got, ok)
	}
	if got, ok := fresh.Ownership("p3"); !ok || got != (impl.OwnershipView{Partition: "p3", Owner: "b1", Epoch: 1}) {
		t.Fatalf("Ownership(p3) after restore = %+v/%v, want the original pair", got, ok)
	}
	wantIDs(t, "BrokerPartitions(b1) after restore", fresh.BrokerPartitions("b1"), []string{"p2", "p3"})
	wantIDs(t, "BrokerPartitions(b2) after restore", fresh.BrokerPartitions("b2"), []string{"p1"})
	want := []impl.OwnershipView{
		{Partition: "p1", Owner: "b2", Epoch: 2},
		{Partition: "p2", Owner: "b1", Epoch: 1},
		{Partition: "p3", Owner: "b1", Epoch: 1},
	}
	if got := sortedOwnership(fresh.Assignments()); !slices.Equal(got, want) {
		t.Fatalf("Assignments() after restore = %+v, want %+v", got, want)
	}
	if got := fresh.Summary(); got != (impl.Summary{Brokers: 2, Partitions: 3, OpenPlans: 0, Sealed: 1, Offset: 2, Revision: 9}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Handovers != 1 || stats.Seals != 1 || stats.Appended != 2 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	receipt := mustAppend(t, fresh, "p1", "b2", 2)
	receipt.Scanned = 0
	if receipt != (impl.AppendReceipt{Partition: "p1", Broker: "b2", Epoch: 2, Offset: 2, Revision: 10}) {
		t.Fatalf("Append after restore = %+v, want the moved pair to continue at revision 10", receipt)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	ledger := newLedger(t)
	mustBroker(t, ledger, "b1")
	mustPartition(t, ledger, "p1", "b1")
	mustAppend(t, ledger, "p1", "b1", 1)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-an-ownership-ledger"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := ledger.Revision(); got != 3 {
			t.Fatalf("Revision() after rejected payload %d = %d, want 3", i, got)
		}
		if got, ok := ledger.Partition("p1"); !ok || got.Offset != 1 || got.Owner != "b1" || got.Epoch != 1 {
			t.Fatalf("Partition(p1) after rejected payload %d = %+v/%v, want it unchanged", i, got, ok)
		}
	}
	if got := ledger.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelAppendsOnDistinctPartitions(t *testing.T) {
	ledger := newLedger(t)
	mustBroker(t, ledger, "b1")
	const partitions = 20
	for i := 0; i < partitions; i++ {
		mustPartition(t, ledger, fmt.Sprintf("p%02d", i), "b1")
	}
	var wg sync.WaitGroup
	failures := make(chan error, partitions)
	for i := 0; i < partitions; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			if _, err := ledger.Append(fmt.Sprintf("p%02d", id), "b1", 1); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Append: %v", err)
	}
	if got := ledger.PartitionCount(); got != partitions {
		t.Fatalf("PartitionCount() = %d, want %d", got, partitions)
	}
	if got := ledger.Stats().Appended; got != partitions {
		t.Fatalf("Stats().Appended = %d, want %d", got, partitions)
	}
	if got := ledger.Revision(); got != 41 {
		t.Fatalf("Revision() = %d, want 41", got)
	}
	for i := 0; i < partitions; i++ {
		view, ok := ledger.Partition(fmt.Sprintf("p%02d", i))
		if !ok || view.Offset != 1 || view.Epoch != 1 || view.Owner != "b1" {
			t.Fatalf("Partition(p%02d) = %+v/%v, want one append at the first epoch", i, view, ok)
		}
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
