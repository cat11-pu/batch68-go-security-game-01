package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-block-reencrypt-watermark"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxBlocks:      100,
		MaxKeyVersions: 4,
		ReencryptBatch: 2,
		MaxScan:        32,
	}
}

func newStore(t *testing.T) *impl.BlockReencryptWatermark {
	t.Helper()
	return impl.NewBlockReencryptWatermark(testConfig())
}

func mustWrite(t *testing.T, store *impl.BlockReencryptWatermark, id string, payload uint64, keyVersion uint64) impl.WriteReceipt {
	t.Helper()
	receipt, err := store.Write(impl.BlockSpec{ID: id, Payload: payload}, keyVersion)
	if err != nil {
		t.Fatalf("Write(%s, %d): %v", id, keyVersion, err)
	}
	checkScanned(t, receipt.Scanned, store.Config().MaxScan)
	return receipt
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("read inspected %d blocks, want between 1 and %d", scanned, max)
	}
}

func wantIDs(t *testing.T, what string, got, want []string) {
	t.Helper()
	g := slices.Clone(got)
	slices.Sort(g)
	w := slices.Clone(want)
	slices.Sort(w)
	if !slices.Equal(g, w) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewStoreReportsEmptyState(t *testing.T) {
	store := impl.NewBlockReencryptWatermark(testConfig())
	if got := store.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := store.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := store.KeyVersion(); got != 1 {
		t.Fatalf("KeyVersion() = %d, want 1", got)
	}
	if got := store.Blocks(); len(got) != 0 {
		t.Fatalf("Blocks() = %v, want none", got)
	}
	if got := store.BlocksAtVersion(1); len(got) != 0 {
		t.Fatalf("BlocksAtVersion(1) = %v, want none", got)
	}
	if got := store.Pending(); got != 0 {
		t.Fatalf("Pending() = %d, want 0", got)
	}
	if got := store.Watermark(); got != 0 {
		t.Fatalf("Watermark() = %d, want 0", got)
	}
	if got := store.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() = %d, want 0", got)
	}
	if view, ok := store.Block("b1"); ok || view.ID != "" {
		t.Fatalf("Block(b1) = %+v/%v, want an unknown block", view, ok)
	}
	want := impl.Summary{Blocks: 0, KeyVersion: 1, Versioned: 0, Pending: 0, Watermark: 0, Revision: 0}
	if got := store.Summary(); got != want {
		t.Fatalf("Summary() = %+v, want %+v", got, want)
	}
	if got := store.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := store.LastRead(); got != (impl.ReadView{}) {
		t.Fatalf("LastRead() = %+v, want zero", got)
	}
	if got := store.LastRotate(); got != (impl.RotateReport{}) {
		t.Fatalf("LastRotate() = %+v, want zero", got)
	}
	if got := store.LastReencrypt(); got != (impl.ReencryptReport{}) {
		t.Fatalf("LastReencrypt() = %+v, want zero", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate() on an empty store: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	store := newStore(t)
	mustWrite(t, store, "b1", 11, 1)
	mustWrite(t, store, "b2", 22, 1)
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxBlocks = 0 },
		func(c *impl.Config) { c.MaxKeyVersions = 0 },
		func(c *impl.Config) { c.ReencryptBatch = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		bad := testConfig()
		patch(&bad)
		if err := store.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := store.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := store.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected bounds to leave it at 2", got)
	}
	if got := store.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	store := newStore(t)
	wide := impl.Config{
		MaxBlocks:      200,
		MaxKeyVersions: 6,
		ReencryptBatch: 3,
		MaxScan:        48,
	}
	if err := store.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := store.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	for i := 1; i <= 50; i++ {
		mustWrite(t, store, fmt.Sprintf("b%02d", i), uint64(i), 1)
	}
	if got := len(store.Blocks()); got != 50 {
		t.Fatalf("Blocks() has %d entries, want 50", got)
	}
	if got := store.Generation(); got != 50 {
		t.Fatalf("Generation() = %d, want 50", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWriteAndReadBlocks(t *testing.T) {
	store := newStore(t)
	first := mustWrite(t, store, "b1", 11, 1)
	if first.ID != "b1" || first.KeyVersion != 1 || first.Blocks != 1 || first.Revision != 1 {
		t.Fatalf("Write(b1) = %+v, want the first block at generation one", first)
	}
	second := mustWrite(t, store, "b2", 22, 1)
	if second.Blocks != 2 || second.Revision != 2 {
		t.Fatalf("Write(b2) = %+v, want two blocks at revision 2", second)
	}
	view, err := store.Read("b1", 1)
	if err != nil {
		t.Fatalf("Read(b1, 1): %v", err)
	}
	if view != (impl.ReadView{ID: "b1", Payload: 11, KeyVersion: 1, Found: true}) {
		t.Fatalf("Read(b1, 1) = %+v, want the stored payload", view)
	}
	wantIDs(t, "Blocks()", store.Blocks(), []string{"b1", "b2"})
	block, ok := store.Block("b1")
	if !ok || block.ID != "b1" || block.KeyVersion != 1 || block.Reencoded {
		t.Fatalf("Block(b1) = %+v/%v, want the first block at the first generation", block, ok)
	}
	stats := store.Stats()
	if stats.Writes != 2 || stats.Reads != 1 || stats.Blocks != 2 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two writes and one read", stats)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRotateMarksBlocksPending(t *testing.T) {
	store := newStore(t)
	for i := 1; i <= 3; i++ {
		mustWrite(t, store, fmt.Sprintf("b%d", i), uint64(i*11), 1)
	}
	report, err := store.Rotate()
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if report.KeyVersion != 2 || report.Previous != 1 || report.Pending != 3 || report.Revision != 4 {
		t.Fatalf("Rotate() = %+v, want three pending blocks at revision 4", report)
	}
	if got := store.KeyVersion(); got != 2 {
		t.Fatalf("KeyVersion() = %d, want 2", got)
	}
	if got := store.Pending(); got != 3 {
		t.Fatalf("Pending() = %d, want 3", got)
	}
	if got := store.Watermark(); got != 0 {
		t.Fatalf("Watermark() = %d, want 0 until blocks are converted", got)
	}
	wantIDs(t, "BlocksAtVersion(1)", store.BlocksAtVersion(1), []string{"b1", "b2", "b3"})
	if got := store.BlocksAtVersion(2); len(got) != 0 {
		t.Fatalf("BlocksAtVersion(2) = %v, want none", got)
	}
	summary := store.Summary()
	if summary.Blocks != 3 || summary.KeyVersion != 2 || summary.Versioned != 0 || summary.Pending != 3 || summary.Watermark != 0 {
		t.Fatalf("Summary() = %+v, want three pending blocks", summary)
	}
	if got := store.Stats().Rotations; got != 1 {
		t.Fatalf("Stats().Rotations = %d, want 1", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReencryptAllConvertsBlocks(t *testing.T) {
	store := newStore(t)
	for i := 1; i <= 3; i++ {
		mustWrite(t, store, fmt.Sprintf("b%d", i), uint64(i*11), 1)
	}
	if _, err := store.Rotate(); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	report, err := store.ReencryptAll(2)
	if err != nil {
		t.Fatalf("ReencryptAll(2): %v", err)
	}
	if report.KeyVersion != 2 || report.Reencoded != 3 || report.Remaining != 0 || report.Watermark != 3 {
		t.Fatalf("ReencryptAll(2) = %+v, want every block converted", report)
	}
	if got := store.Pending(); got != 0 {
		t.Fatalf("Pending() = %d, want 0", got)
	}
	if got := store.Watermark(); got != 3 {
		t.Fatalf("Watermark() = %d, want 3", got)
	}
	view, err := store.Read("b2", 2)
	if err != nil {
		t.Fatalf("Read(b2, 2): %v", err)
	}
	if view.Payload != 22 || view.KeyVersion != 2 {
		t.Fatalf("Read(b2, 2) = %+v, want the converted payload", view)
	}
	summary := store.Summary()
	if summary.Versioned != 3 || summary.Pending != 0 || summary.Watermark != 3 {
		t.Fatalf("Summary() = %+v, want three converted blocks", summary)
	}
	if got := store.Stats().Reencoded; got != 3 {
		t.Fatalf("Stats().Reencoded = %d, want 3", got)
	}
	if _, err := store.ReencryptAll(2); !errors.Is(err, impl.ErrNoReencrypt) {
		t.Fatalf("ReencryptAll with nothing pending = %v, want ErrNoReencrypt", err)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReencryptBatchAdvancesWatermark(t *testing.T) {
	store := newStore(t)
	for i := 1; i <= 5; i++ {
		mustWrite(t, store, fmt.Sprintf("b%d", i), uint64(i), 1)
	}
	rotation, err := store.Rotate()
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	plan, err := store.BeginReencrypt(2)
	if err != nil {
		t.Fatalf("BeginReencrypt(2): %v", err)
	}
	if plan.KeyVersion != 2 || plan.Blocks != 2 || plan.Generation != rotation.Revision {
		t.Fatalf("BeginReencrypt(2) = %+v, want a two-block round at the current revision", plan)
	}
	first, err := store.CommitReencrypt(plan.ID, 2)
	if err != nil {
		t.Fatalf("CommitReencrypt(%d): %v", plan.ID, err)
	}
	if first.Reencoded != 2 || first.Remaining != 3 || first.Watermark != 2 {
		t.Fatalf("first round = %+v, want two converted and three remaining", first)
	}
	second, err := store.BeginReencrypt(2)
	if err != nil {
		t.Fatalf("BeginReencrypt(2) again: %v", err)
	}
	if second.Blocks != 2 {
		t.Fatalf("second plan.Blocks = %d, want 2", second.Blocks)
	}
	middle, err := store.CommitReencrypt(second.ID, 2)
	if err != nil {
		t.Fatalf("CommitReencrypt(%d): %v", second.ID, err)
	}
	if middle.Reencoded != 2 || middle.Remaining != 1 || middle.Watermark != 4 {
		t.Fatalf("second round = %+v, want four converted and one remaining", middle)
	}
	third, err := store.BeginReencrypt(2)
	if err != nil {
		t.Fatalf("BeginReencrypt(2) a third time: %v", err)
	}
	if third.Blocks != 1 {
		t.Fatalf("third plan.Blocks = %d, want 1", third.Blocks)
	}
	last, err := store.CommitReencrypt(third.ID, 2)
	if err != nil {
		t.Fatalf("CommitReencrypt(%d): %v", third.ID, err)
	}
	if last.Reencoded != 1 || last.Remaining != 0 || last.Watermark != 5 {
		t.Fatalf("third round = %+v, want the fifth block converted", last)
	}
	if got := store.Watermark(); got != 5 {
		t.Fatalf("Watermark() = %d, want 5", got)
	}
	if got := store.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() = %d, want 0", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBlockViewReportsVersions(t *testing.T) {
	store := newStore(t)
	mustWrite(t, store, "b1", 11, 1)
	mustWrite(t, store, "b2", 22, 1)
	before, ok := store.Block("b1")
	if !ok || before.KeyVersion != 1 || before.Reencoded {
		t.Fatalf("Block(b1) = %+v/%v, want the first generation before rotation", before, ok)
	}
	if _, err := store.Rotate(); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if _, err := store.ReencryptAll(2); err != nil {
		t.Fatalf("ReencryptAll(2): %v", err)
	}
	after, ok := store.Block("b1")
	if !ok || after.KeyVersion != 2 || !after.Reencoded {
		t.Fatalf("Block(b1) = %+v/%v, want the second generation after conversion", after, ok)
	}
	if _, ok := store.Block("b9"); ok {
		t.Fatalf("Block(b9) reported a block that was never written")
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownBlocksAndArguments(t *testing.T) {
	store := newStore(t)
	mustWrite(t, store, "b1", 11, 1)
	if _, err := store.Write(impl.BlockSpec{ID: "", Payload: 1}, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Write with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := store.Write(impl.BlockSpec{ID: "b2", Payload: 2}, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Write at generation zero = %v, want ErrArgument", err)
	}
	if _, err := store.Read("", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Read with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := store.Read("b404", 1); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("Read of a missing block = %v, want ErrNotFound", err)
	}
	if err := store.Delete("b404"); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("Delete of a missing block = %v, want ErrNotFound", err)
	}
	if _, err := store.Read("b1", 9); !errors.Is(err, impl.ErrStaleKey) {
		t.Fatalf("Read at an unused key generation = %v, want ErrStaleKey", err)
	}
	if got := store.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := store.Stats().Stale; got != 1 {
		t.Fatalf("Stats().Stale = %d, want 1", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadReencryptPlans(t *testing.T) {
	store := newStore(t)
	if _, err := store.BeginReencrypt(0); !errors.Is(err, impl.ErrStaleKey) {
		t.Fatalf("BeginReencrypt(0) = %v, want ErrStaleKey", err)
	}
	if _, err := store.BeginReencrypt(1); !errors.Is(err, impl.ErrNoReencrypt) {
		t.Fatalf("BeginReencrypt on an empty store = %v, want ErrNoReencrypt", err)
	}
	if _, err := store.CommitReencrypt(99, 1); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("CommitReencrypt(99) = %v, want ErrNoPlan", err)
	}
	if err := store.AbortReencrypt(99); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("AbortReencrypt(99) = %v, want ErrNoPlan", err)
	}
	if got := store.PlanCount(); got != 0 {
		t.Fatalf("PlanCount() after rejected plans = %d, want 0", got)
	}
	if got := store.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectDuplicateWritesAndDeletes(t *testing.T) {
	store := newStore(t)
	mustWrite(t, store, "b1", 11, 1)
	if _, err := store.Write(impl.BlockSpec{ID: "b1", Payload: 99}, 1); !errors.Is(err, impl.ErrBlockExists) {
		t.Fatalf("Write of a duplicate block = %v, want ErrBlockExists", err)
	}
	if err := store.Delete("b1"); err != nil {
		t.Fatalf("Delete(b1): %v", err)
	}
	if err := store.Delete("b1"); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("repeated Delete(b1) = %v, want ErrNotFound", err)
	}
	if _, err := store.Read("b1", 1); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("Read of a deleted block = %v, want ErrNotFound", err)
	}
	if got := len(store.Blocks()); got != 0 {
		t.Fatalf("Blocks() has %d entries, want none", got)
	}
	if got := store.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBlockQuotaRejectsExtraWrites(t *testing.T) {
	cfg := testConfig()
	cfg.MaxBlocks = 20
	store := impl.NewBlockReencryptWatermark(cfg)
	for i := 1; i <= 20; i++ {
		mustWrite(t, store, fmt.Sprintf("b%02d", i), uint64(i), 1)
	}
	if _, err := store.Write(impl.BlockSpec{ID: "b21", Payload: 21}, 1); !errors.Is(err, impl.ErrFull) {
		t.Fatalf("Write past the block budget = %v, want ErrFull", err)
	}
	if got := len(store.Blocks()); got != 20 {
		t.Fatalf("Blocks() has %d entries, want 20", got)
	}
	if got := store.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReencryptBatchAndVersionBudgets(t *testing.T) {
	store := newStore(t)
	for i := 1; i <= 5; i++ {
		mustWrite(t, store, fmt.Sprintf("b%d", i), uint64(i), 1)
	}
	if _, err := store.Rotate(); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	plan, err := store.BeginReencrypt(2)
	if err != nil {
		t.Fatalf("BeginReencrypt(2): %v", err)
	}
	if plan.Blocks != 2 {
		t.Fatalf("plan.Blocks = %d, want the per-round budget of 2", plan.Blocks)
	}
	if err := store.AbortReencrypt(plan.ID); err != nil {
		t.Fatalf("AbortReencrypt(%d): %v", plan.ID, err)
	}
	fresh := impl.NewBlockReencryptWatermark(impl.Config{
		MaxBlocks:      20,
		MaxKeyVersions: 4,
		ReencryptBatch: 2,
		MaxScan:        32,
	})
	for i := 0; i < 3; i++ {
		if _, err := fresh.Rotate(); err != nil {
			t.Fatalf("Rotate %d: %v", i+1, err)
		}
	}
	if got := fresh.KeyVersion(); got != 4 {
		t.Fatalf("KeyVersion() = %d, want 4", got)
	}
	if _, err := fresh.Rotate(); !errors.Is(err, impl.ErrVersionLimit) {
		t.Fatalf("Rotate past the version budget = %v, want ErrVersionLimit", err)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsStore(t *testing.T) {
	source := newStore(t)
	for i := 1; i <= 3; i++ {
		mustWrite(t, source, fmt.Sprintf("b%d", i), uint64(i*11), 1)
	}
	if _, err := source.Rotate(); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if _, err := source.ReencryptAll(2); err != nil {
		t.Fatalf("ReencryptAll(2): %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewBlockReencryptWatermark(impl.Config{
		MaxBlocks:      200,
		MaxKeyVersions: 6,
		ReencryptBatch: 3,
		MaxScan:        48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.KeyVersion(); got != 2 {
		t.Fatalf("KeyVersion() after restore = %d, want 2", got)
	}
	if got := fresh.Watermark(); got != 3 {
		t.Fatalf("Watermark() after restore = %d, want 3", got)
	}
	if got := fresh.Pending(); got != 0 {
		t.Fatalf("Pending() after restore = %d, want 0", got)
	}
	if got := len(fresh.Blocks()); got != 3 {
		t.Fatalf("Blocks() after restore has %d entries, want 3", got)
	}
	view, err := fresh.Read("b1", 2)
	if err != nil {
		t.Fatalf("Read(b1, 2) after restore: %v", err)
	}
	if view.Payload != 11 || view.KeyVersion != 2 {
		t.Fatalf("Read(b1, 2) after restore = %+v, want the converted payload", view)
	}
	before := fresh.Generation()
	mustWrite(t, fresh, "b4", 44, 2)
	for i, payload := range [][]byte{nil, []byte("not-a-block-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != before+1 {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, before+1)
		}
		if got := len(fresh.Blocks()); got != 4 {
			t.Fatalf("Blocks() after rejected payload %d has %d entries, want 4", i, got)
		}
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelWritesOnDistinctBlocks(t *testing.T) {
	store := newStore(t)
	const workers = 40
	var wg sync.WaitGroup
	failures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			spec := impl.BlockSpec{ID: fmt.Sprintf("p%02d", id), Payload: uint64(id)}
			if _, err := store.Write(spec, 1); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Write: %v", err)
	}
	if got := len(store.Blocks()); got != workers {
		t.Fatalf("Blocks() has %d entries, want %d", got, workers)
	}
	if got := store.Stats().Writes; got != workers {
		t.Fatalf("Stats().Writes = %d, want %d", got, workers)
	}
	for i := 0; i < workers; i++ {
		id := fmt.Sprintf("p%02d", i)
		view, err := store.Read(id, 1)
		if err != nil {
			t.Fatalf("Read(%s, 1): %v", id, err)
		}
		if view.Payload != uint64(i) {
			t.Fatalf("Read(%s, 1) = %+v, want payload %d", id, view, i)
		}
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
