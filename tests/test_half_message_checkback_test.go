package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-half-message-checkback"
)

func testCheckbackConfig() impl.Config {
	return impl.Config{
		MaxMessages:   10,
		MaxCheckbacks: 2,
		MaxBatch:      3,
		MaxPlans:      2,
		MaxScan:       32,
	}
}

func newTable(t *testing.T) *impl.HalfMessageCheckback {
	t.Helper()
	return impl.NewHalfMessageCheckback(testCheckbackConfig())
}

func mustSend(t *testing.T, table *impl.HalfMessageCheckback, key string) impl.MessageView {
	t.Helper()
	view, err := table.Send(key)
	if err != nil {
		t.Fatalf("Send(%s): %v", key, err)
	}
	return view
}

func mustCheckback(t *testing.T, table *impl.HalfMessageCheckback, id uint64) impl.CheckbackReceipt {
	t.Helper()
	receipt, err := table.Checkback(id)
	if err != nil {
		t.Fatalf("Checkback(%d): %v", id, err)
	}
	checkScanned(t, receipt.Scanned, table.Config().MaxScan)
	return receipt
}

func mustCommit(t *testing.T, table *impl.HalfMessageCheckback, id uint64) impl.ResolveReceipt {
	t.Helper()
	receipt, err := table.Commit(id)
	if err != nil {
		t.Fatalf("Commit(%d): %v", id, err)
	}
	checkScanned(t, receipt.Scanned, table.Config().MaxScan)
	return receipt
}

func mustRollback(t *testing.T, table *impl.HalfMessageCheckback, id uint64) impl.ResolveReceipt {
	t.Helper()
	receipt, err := table.Rollback(id)
	if err != nil {
		t.Fatalf("Rollback(%d): %v", id, err)
	}
	checkScanned(t, receipt.Scanned, table.Config().MaxScan)
	return receipt
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantIDs(t *testing.T, what string, got, want []uint64) {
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

func TestNewTableReportsEmptyState(t *testing.T) {
	table := impl.NewHalfMessageCheckback(testCheckbackConfig())
	if got := table.Config(); got != testCheckbackConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testCheckbackConfig())
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := table.MessageCount(); got != 0 {
		t.Fatalf("MessageCount() = %d, want 0", got)
	}
	if got := table.Messages(); len(got) != 0 {
		t.Fatalf("Messages() = %v, want none", got)
	}
	if got := table.Pending(); len(got) != 0 {
		t.Fatalf("Pending() = %v, want none", got)
	}
	if got := table.Committed(); len(got) != 0 {
		t.Fatalf("Committed() = %v, want none", got)
	}
	if got := table.RolledBack(); len(got) != 0 {
		t.Fatalf("RolledBack() = %v, want none", got)
	}
	if got := table.Expired(); len(got) != 0 {
		t.Fatalf("Expired() = %v, want none", got)
	}
	if got := table.CheckbackIndex(); len(got) != 0 {
		t.Fatalf("CheckbackIndex() = %v, want none", got)
	}
	if got := table.IndexDepth(); got != 0 {
		t.Fatalf("IndexDepth() = %d, want 0", got)
	}
	if got := table.Expirable(); len(got) != 0 {
		t.Fatalf("Expirable() = %v, want none", got)
	}
	if view, ok := table.Message(1); ok || view.ID != 0 {
		t.Fatalf("Message(1) = %+v/%v, want an unknown message", view, ok)
	}
	if got := table.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() = %d, want 0", got)
	}
	if got := table.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := table.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := table.LastCheckback(); got != (impl.CheckbackReceipt{}) {
		t.Fatalf("LastCheckback() = %+v, want zero", got)
	}
	if got := table.LastResolve(); got != (impl.ResolveReceipt{}) {
		t.Fatalf("LastResolve() = %+v, want zero", got)
	}
	if got := table.LastExpire(); got != (impl.ExpireReport{}) {
		t.Fatalf("LastExpire() = %+v, want zero", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate() on an empty table: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	table := newTable(t)
	mustSend(t, table, "order-1")
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxMessages = 0 },
		func(c *impl.Config) { c.MaxCheckbacks = 0 },
		func(c *impl.Config) { c.MaxBatch = 0 },
		func(c *impl.Config) { c.MaxPlans = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		bad := testCheckbackConfig()
		patch(&bad)
		if err := table.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := table.Config(); got != testCheckbackConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := table.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected bounds to leave it at 1", got)
	}
	if got := table.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	table := newTable(t)
	wide := impl.Config{
		MaxMessages:   20,
		MaxCheckbacks: 4,
		MaxBatch:      6,
		MaxPlans:      3,
		MaxScan:       64,
	}
	if err := table.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := table.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want a wider bound set to leave the revision at 0", got)
	}
	view := mustSend(t, table, "order-1")
	if view != (impl.MessageView{ID: 1, Key: "order-1", State: impl.StatePending, Revision: 1}) {
		t.Fatalf("Send(order-1) = %+v, want a pending message at revision 1", view)
	}
	receipt := mustCheckback(t, table, 1)
	if receipt != (impl.CheckbackReceipt{ID: 1, Key: "order-1", Checkbacks: 1, Remaining: 3, Indexed: true, Scanned: 1, Revision: 2}) {
		t.Fatalf("Checkback(1) = %+v, want one checkback with three still left", receipt)
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSendAndCommitKeepsIndexAligned(t *testing.T) {
	table := newTable(t)
	mustSend(t, table, "order-1")
	mustSend(t, table, "order-2")
	resolved := mustCommit(t, table, 1)
	if resolved != (impl.ResolveReceipt{ID: 1, Key: "order-1", State: impl.StateCommitted, Pending: 1, Scanned: 1, Revision: 3}) {
		t.Fatalf("Commit(1) = %+v, want the first message committed at revision 3", resolved)
	}
	if view, ok := table.Message(1); !ok || view.State != impl.StateCommitted || view.Checkbacks != 0 {
		t.Fatalf("Message(1) = %+v/%v, want a committed message", view, ok)
	}
	wantIDs(t, "Messages()", table.Messages(), []uint64{1, 2})
	wantIDs(t, "Pending()", table.Pending(), []uint64{2})
	wantIDs(t, "Committed()", table.Committed(), []uint64{1})
	wantIDs(t, "RolledBack()", table.RolledBack(), nil)
	wantIDs(t, "CheckbackIndex()", table.CheckbackIndex(), []uint64{2})
	if got := table.MessageCount(); got != 2 {
		t.Fatalf("MessageCount() = %d, want 2", got)
	}
	if got := table.IndexDepth(); got != 1 {
		t.Fatalf("IndexDepth() = %d, want 1", got)
	}
	if got := table.Summary(); got != (impl.Summary{Messages: 2, Pending: 1, Committed: 1, Index: 1, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want one committed and one pending message", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckbackSpendsBudgetAndLeavesIndex(t *testing.T) {
	table := newTable(t)
	mustSend(t, table, "order-1")
	mustSend(t, table, "order-2")
	first := mustCheckback(t, table, 1)
	if first != (impl.CheckbackReceipt{ID: 1, Key: "order-1", Checkbacks: 1, Remaining: 1, Indexed: true, Scanned: 1, Revision: 3}) {
		t.Fatalf("Checkback(1) = %+v, want one checkback with one still left", first)
	}
	wantIDs(t, "CheckbackIndex() after one checkback", table.CheckbackIndex(), []uint64{1, 2})
	second := mustCheckback(t, table, 1)
	if second != (impl.CheckbackReceipt{ID: 1, Key: "order-1", Checkbacks: 2, Remaining: 0, Exhausted: true, Scanned: 1, Revision: 4}) {
		t.Fatalf("Checkback(1) again = %+v, want the budget spent and the message out of the index", second)
	}
	wantIDs(t, "CheckbackIndex() after the budget is spent", table.CheckbackIndex(), []uint64{2})
	wantIDs(t, "Expirable()", table.Expirable(), []uint64{1})
	if _, err := table.Checkback(1); !errors.Is(err, impl.ErrCheckbackBudget) {
		t.Fatalf("Checkback past the budget = %v, want ErrCheckbackBudget", err)
	}
	if got := table.Stats().Checked; got != 2 {
		t.Fatalf("Stats().Checked = %d, want 2", got)
	}
	if got := table.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBatchCheckbackWalksTheHead(t *testing.T) {
	table := newTable(t)
	mustSend(t, table, "order-1")
	mustSend(t, table, "order-2")
	mustSend(t, table, "order-3")
	first, err := table.CheckbackBatch(2)
	if err != nil {
		t.Fatalf("CheckbackBatch(2): %v", err)
	}
	if !slices.Equal(first.Checked, []uint64{1, 2}) || first.Depth != 1 || first.Revision != 4 {
		t.Fatalf("CheckbackBatch(2) = %+v, want the first two messages checked at revision 4", first)
	}
	checkScanned(t, first.Scanned, testCheckbackConfig().MaxScan)
	wantIDs(t, "CheckbackIndex() after the first batch", table.CheckbackIndex(), []uint64{3})
	second, err := table.CheckbackBatch(3)
	if err != nil {
		t.Fatalf("CheckbackBatch(3): %v", err)
	}
	if !slices.Equal(second.Checked, []uint64{3}) || second.Depth != 1 || second.Revision != 5 {
		t.Fatalf("CheckbackBatch(3) = %+v, want the third message checked at revision 5", second)
	}
	third, err := table.CheckbackBatch(3)
	if err != nil {
		t.Fatalf("CheckbackBatch(3): %v", err)
	}
	if !slices.Equal(third.Checked, []uint64{3}) || third.Depth != 0 || third.Revision != 6 {
		t.Fatalf("CheckbackBatch(3) = %+v, want the third message spent and out of the index", third)
	}
	empty, err := table.CheckbackBatch(3)
	if err != nil {
		t.Fatalf("CheckbackBatch(3) on an empty index: %v", err)
	}
	if len(empty.Checked) != 0 || empty.Depth != 0 || empty.Revision != 6 {
		t.Fatalf("CheckbackBatch(3) on an empty index = %+v, want an untouched revision", empty)
	}
	if got := table.Stats().Checked; got != 4 {
		t.Fatalf("Stats().Checked = %d, want 4", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExpirePlanTwoPhaseDropsSpentMessages(t *testing.T) {
	table := newTable(t)
	mustSend(t, table, "order-1")
	mustCheckback(t, table, 1)
	mustCheckback(t, table, 1)
	plan, err := table.BeginExpire(3)
	if err != nil {
		t.Fatalf("BeginExpire(3): %v", err)
	}
	if plan != (impl.ExpirePlan{ID: 1, Targets: 1, Generation: 3}) {
		t.Fatalf("BeginExpire(3) = %+v, want one target at revision 3", plan)
	}
	if got := table.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want preparing an expire to leave the revision alone", got)
	}
	if got := table.PlanCount(); got != 1 {
		t.Fatalf("PlanCount() = %d, want 1", got)
	}
	report, err := table.CommitExpire(plan.ID, 3)
	if err != nil {
		t.Fatalf("CommitExpire(1, 3): %v", err)
	}
	if report != (impl.ExpireReport{ID: 1, Expired: 1, Pending: 0, Scanned: 1, Revision: 4}) {
		t.Fatalf("CommitExpire(1, 3) = %+v, want one expired message at revision 4", report)
	}
	if view, ok := table.Message(1); !ok || view.State != impl.StateExpired {
		t.Fatalf("Message(1) = %+v/%v, want an expired message", view, ok)
	}
	wantIDs(t, "Expired()", table.Expired(), []uint64{1})
	wantIDs(t, "Expirable()", table.Expirable(), nil)
	wantIDs(t, "CheckbackIndex()", table.CheckbackIndex(), nil)
	wantIDs(t, "Messages()", table.Messages(), []uint64{1})
	if got := table.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() = %d, want the commit to close the plan", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEmptyDuplicateAndUnknownKeys(t *testing.T) {
	table := newTable(t)
	if _, err := table.Send(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Send with an empty key = %v, want ErrArgument", err)
	}
	mustSend(t, table, "order-1")
	mustSend(t, table, "order-2")
	if _, err := table.Send("order-1"); !errors.Is(err, impl.ErrDuplicateKey) {
		t.Fatalf("repeated Send = %v, want ErrDuplicateKey", err)
	}
	if _, err := table.Checkback(99); !errors.Is(err, impl.ErrUnknownMessage) {
		t.Fatalf("Checkback for an unknown message = %v, want ErrUnknownMessage", err)
	}
	if _, err := table.Commit(99); !errors.Is(err, impl.ErrUnknownMessage) {
		t.Fatalf("Commit for an unknown message = %v, want ErrUnknownMessage", err)
	}
	if _, err := table.Rollback(99); !errors.Is(err, impl.ErrUnknownMessage) {
		t.Fatalf("Rollback for an unknown message = %v, want ErrUnknownMessage", err)
	}
	if got := table.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if got := table.MessageCount(); got != 2 {
		t.Fatalf("MessageCount() = %d, want the rejected sends to change nothing", got)
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectCheckbackOnResolvedMessages(t *testing.T) {
	table := newTable(t)
	mustSend(t, table, "order-1")
	mustSend(t, table, "order-2")
	mustCommit(t, table, 1)
	mustRollback(t, table, 2)
	if _, err := table.Checkback(1); !errors.Is(err, impl.ErrNotPending) {
		t.Fatalf("Checkback on a committed message = %v, want ErrNotPending", err)
	}
	if _, err := table.Checkback(2); !errors.Is(err, impl.ErrNotPending) {
		t.Fatalf("Checkback on a rolled back message = %v, want ErrNotPending", err)
	}
	if _, err := table.Expire(4); !errors.Is(err, impl.ErrNothingToExpire) {
		t.Fatalf("Expire without spent messages = %v, want ErrNothingToExpire", err)
	}
	wantIDs(t, "CheckbackIndex()", table.CheckbackIndex(), nil)
	if got := table.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if got := table.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDoubleResolve(t *testing.T) {
	table := newTable(t)
	mustSend(t, table, "order-1")
	first := mustCommit(t, table, 1)
	if first.State != impl.StateCommitted || first.Pending != 0 || first.Revision != 2 {
		t.Fatalf("Commit(1) = %+v, want the only pending message resolved", first)
	}
	if _, err := table.Commit(1); !errors.Is(err, impl.ErrNotPending) {
		t.Fatalf("repeated Commit = %v, want ErrNotPending", err)
	}
	if _, err := table.Rollback(1); !errors.Is(err, impl.ErrNotPending) {
		t.Fatalf("Rollback after Commit = %v, want ErrNotPending", err)
	}
	if got := table.Stats().Committed; got != 1 {
		t.Fatalf("Stats().Committed = %d, want 1", got)
	}
	if got := table.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if got := table.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMessageQuotaRejectsExtraMessages(t *testing.T) {
	cfg := impl.Config{
		MaxMessages:   3,
		MaxCheckbacks: 2,
		MaxBatch:      2,
		MaxPlans:      1,
		MaxScan:       16,
	}
	table := impl.NewHalfMessageCheckback(cfg)
	mustSend(t, table, "order-1")
	mustSend(t, table, "order-2")
	mustSend(t, table, "order-3")
	if _, err := table.Send("order-4"); !errors.Is(err, impl.ErrMessageLimit) {
		t.Fatalf("Send past the message budget = %v, want ErrMessageLimit", err)
	}
	wider := cfg
	wider.MaxMessages = 5
	if err := table.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	view := mustSend(t, table, "order-4")
	if view.ID != 4 || view.Revision != 4 {
		t.Fatalf("Send(order-4) = %+v, want the fourth message at revision 4", view)
	}
	if got := table.MessageCount(); got != 4 {
		t.Fatalf("MessageCount() = %d, want 4", got)
	}
	if got := table.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if got := table.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBatchAndCheckbackBudgets(t *testing.T) {
	cfg := impl.Config{
		MaxMessages:   6,
		MaxCheckbacks: 1,
		MaxBatch:      2,
		MaxPlans:      1,
		MaxScan:       16,
	}
	table := impl.NewHalfMessageCheckback(cfg)
	mustSend(t, table, "order-1")
	mustSend(t, table, "order-2")
	mustSend(t, table, "order-3")
	if _, err := table.CheckbackBatch(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CheckbackBatch with a zero limit = %v, want ErrArgument", err)
	}
	if _, err := table.CheckbackBatch(3); !errors.Is(err, impl.ErrBatch) {
		t.Fatalf("CheckbackBatch above the batch budget = %v, want ErrBatch", err)
	}
	mustCheckback(t, table, 1)
	if _, err := table.Checkback(1); !errors.Is(err, impl.ErrCheckbackBudget) {
		t.Fatalf("Checkback past a single checkback budget = %v, want ErrCheckbackBudget", err)
	}
	batch, err := table.CheckbackBatch(2)
	if err != nil {
		t.Fatalf("CheckbackBatch(2): %v", err)
	}
	if !slices.Equal(batch.Checked, []uint64{2, 3}) || batch.Depth != 0 {
		t.Fatalf("CheckbackBatch(2) = %+v, want the remaining two messages spent", batch)
	}
	wantIDs(t, "Expirable()", table.Expirable(), []uint64{1, 2, 3})
	report, err := table.Expire(table.Generation())
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Expired != 3 || report.Pending != 0 {
		t.Fatalf("Expire = %+v, want three expired messages", report)
	}
	if got := table.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if got := table.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsCheckbackIndex(t *testing.T) {
	source := newTable(t)
	mustSend(t, source, "order-1")
	mustSend(t, source, "order-2")
	mustSend(t, source, "order-3")
	mustCheckback(t, source, 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewHalfMessageCheckback(impl.Config{
		MaxMessages:   4,
		MaxCheckbacks: 1,
		MaxBatch:      1,
		MaxPlans:      1,
		MaxScan:       8,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testCheckbackConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testCheckbackConfig())
	}
	if got := fresh.Generation(); got != 4 {
		t.Fatalf("Generation() after restore = %d, want 4", got)
	}
	if got := fresh.MessageCount(); got != 3 {
		t.Fatalf("MessageCount() after restore = %d, want 3", got)
	}
	if view, ok := fresh.Message(1); !ok || view.State != impl.StatePending || view.Checkbacks != 1 {
		t.Fatalf("Message(1) after restore = %+v/%v, want one spent checkback", view, ok)
	}
	wantIDs(t, "CheckbackIndex() after restore", fresh.CheckbackIndex(), []uint64{1, 2, 3})
	if got := fresh.IndexDepth(); got != 3 {
		t.Fatalf("IndexDepth() after restore = %d, want 3", got)
	}
	checked := mustCheckback(t, fresh, 2)
	if checked.Checkbacks != 1 || checked.Revision != 5 {
		t.Fatalf("Checkback(2) after restore = %+v, want the counted checkback", checked)
	}
	resolved := mustCommit(t, fresh, 3)
	if resolved.State != impl.StateCommitted || resolved.Pending != 2 || resolved.Revision != 6 {
		t.Fatalf("Commit(3) after restore = %+v, want the third message resolved", resolved)
	}
	wantIDs(t, "Pending() after restore and commit", fresh.Pending(), []uint64{1, 2})
	wantIDs(t, "Committed()", fresh.Committed(), []uint64{3})
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsTruncatedPayload(t *testing.T) {
	source := newTable(t)
	mustSend(t, source, "order-1")
	mustCommit(t, source, 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newTable(t)
	for i, payload := range [][]byte{nil, []byte("not-a-checkback-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.MessageCount(); got != 0 {
			t.Fatalf("MessageCount() after rejected payload %d = %d, want an unchanged table", i, got)
		}
		if got := fresh.Generation(); got != 0 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 0", i, got)
		}
	}
	if got := fresh.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore(valid): %v", err)
	}
	if got := fresh.MessageCount(); got != 1 {
		t.Fatalf("MessageCount() after a valid restore = %d, want 1", got)
	}
	if view, ok := fresh.Message(1); !ok || view.State != impl.StateCommitted {
		t.Fatalf("Message(1) after a valid restore = %+v/%v, want the committed state", view, ok)
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() after a valid restore = %d, want the snapshot revision 2", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelCheckbacksOnDistinctMessages(t *testing.T) {
	table := newTable(t)
	ids := make([]uint64, 0, 6)
	for i := 0; i < 6; i++ {
		view := mustSend(t, table, "order-"+string(rune('a'+i)))
		ids = append(ids, view.ID)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(ids))
	for _, id := range ids {
		wg.Add(1)
		go func(message uint64) {
			defer wg.Done()
			if _, err := table.Checkback(message); err != nil {
				failures <- err
			}
		}(id)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Checkback: %v", err)
	}
	for _, id := range ids {
		view, ok := table.Message(id)
		if !ok || view.Checkbacks != 1 || view.State != impl.StatePending {
			t.Fatalf("Message(%d) = %+v/%v, want one checkback on a pending message", id, view, ok)
		}
	}
	if got := table.IndexDepth(); got != 6 {
		t.Fatalf("IndexDepth() = %d, want 6", got)
	}
	if got := table.Stats().Checked; got != 6 {
		t.Fatalf("Stats().Checked = %d, want 6", got)
	}
	if got := table.Generation(); got != 12 {
		t.Fatalf("Generation() = %d, want 12", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
