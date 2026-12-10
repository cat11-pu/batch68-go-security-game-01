package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-ec-matrix-reencode"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxStripes:        100,
		DataBlocks:        4,
		ParityBlocks:      2,
		MaxMatrixVersions: 4,
		ReencodeBatch:     2,
		MaxScan:           32,
	}
}

func newStore(t *testing.T) *impl.ECMatrixReencode {
	t.Helper()
	return impl.NewECMatrixReencode(testConfig())
}

func mustWrite(t *testing.T, store *impl.ECMatrixReencode, id string, payload uint64, matrixVersion uint64) impl.WriteReceipt {
	t.Helper()
	receipt, err := store.Write(impl.StripeSpec{ID: id, Payload: payload}, matrixVersion)
	if err != nil {
		t.Fatalf("Write(%s, %d): %v", id, matrixVersion, err)
	}
	checkScanned(t, receipt.Scanned, store.Config().MaxScan)
	return receipt
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("read inspected %d stripes, want between 1 and %d", scanned, max)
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
	store := impl.NewECMatrixReencode(testConfig())
	if got := store.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := store.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := store.MatrixVersion(); got != 1 {
		t.Fatalf("MatrixVersion() = %d, want 1", got)
	}
	if data, parity := store.Matrix(); data != 4 || parity != 2 {
		t.Fatalf("Matrix() = %d/%d, want 4/2", data, parity)
	}
	if got := store.Stripes(); len(got) != 0 {
		t.Fatalf("Stripes() = %v, want none", got)
	}
	if got := store.StripesAtVersion(1); len(got) != 0 {
		t.Fatalf("StripesAtVersion(1) = %v, want none", got)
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
	if view, ok := store.Stripe("s1"); ok || view.ID != "" {
		t.Fatalf("Stripe(s1) = %+v/%v, want an unknown stripe", view, ok)
	}
	want := impl.Summary{Stripes: 0, MatrixVersion: 1, Data: 4, Parity: 2, Reencoded: 0, Pending: 0, Watermark: 0, Revision: 0}
	if got := store.Summary(); got != want {
		t.Fatalf("Summary() = %+v, want %+v", got, want)
	}
	if got := store.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := store.LastRead(); got != (impl.ReadView{}) {
		t.Fatalf("LastRead() = %+v, want zero", got)
	}
	if got := store.LastUpgrade(); got != (impl.UpgradeReport{}) {
		t.Fatalf("LastUpgrade() = %+v, want zero", got)
	}
	if got := store.LastReencode(); got != (impl.ReencodeReport{}) {
		t.Fatalf("LastReencode() = %+v, want zero", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate() on an empty store: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	store := newStore(t)
	mustWrite(t, store, "s1", 11, 1)
	mustWrite(t, store, "s2", 22, 1)
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxStripes = 0 },
		func(c *impl.Config) { c.DataBlocks = 0 },
		func(c *impl.Config) { c.ParityBlocks = 0 },
		func(c *impl.Config) { c.MaxMatrixVersions = 0 },
		func(c *impl.Config) { c.ReencodeBatch = 0 },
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
	if data, parity := store.Matrix(); data != 4 || parity != 2 {
		t.Fatalf("Matrix() after rejected bounds = %d/%d, want 4/2", data, parity)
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
		MaxStripes:        200,
		DataBlocks:        4,
		ParityBlocks:      2,
		MaxMatrixVersions: 6,
		ReencodeBatch:     3,
		MaxScan:           48,
	}
	if err := store.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := store.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	for i := 1; i <= 50; i++ {
		mustWrite(t, store, fmt.Sprintf("s%02d", i), uint64(i), 1)
	}
	if got := len(store.Stripes()); got != 50 {
		t.Fatalf("Stripes() has %d entries, want 50", got)
	}
	if got := store.Generation(); got != 50 {
		t.Fatalf("Generation() = %d, want 50", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWriteAndReadStripes(t *testing.T) {
	store := newStore(t)
	first := mustWrite(t, store, "s1", 11, 1)
	if first.ID != "s1" || first.MatrixVersion != 1 || first.Data != 4 || first.Parity != 2 || first.Stripes != 1 || first.Revision != 1 {
		t.Fatalf("Write(s1) = %+v, want the first stripe under the 4+2 matrix", first)
	}
	second := mustWrite(t, store, "s2", 22, 1)
	if second.Stripes != 2 || second.Revision != 2 {
		t.Fatalf("Write(s2) = %+v, want two stripes at revision 2", second)
	}
	view, err := store.Read("s1", 1)
	if err != nil {
		t.Fatalf("Read(s1, 1): %v", err)
	}
	if view != (impl.ReadView{ID: "s1", Payload: 11, MatrixVersion: 1, Data: 4, Parity: 2, Found: true}) {
		t.Fatalf("Read(s1, 1) = %+v, want the stored stripe", view)
	}
	if _, err := store.Read("s1", 2); !errors.Is(err, impl.ErrStaleMatrix) {
		t.Fatalf("Read(s1, 2) = %v, want ErrStaleMatrix", err)
	}
	wantIDs(t, "Stripes()", store.Stripes(), []string{"s1", "s2"})
	stripe, ok := store.Stripe("s1")
	if !ok || stripe.MatrixVersion != 1 || stripe.Data != 4 || stripe.Parity != 2 || stripe.Reencoded {
		t.Fatalf("Stripe(s1) = %+v/%v, want the first matrix", stripe, ok)
	}
	stats := store.Stats()
	if stats.Writes != 2 || stats.Reads != 1 || stats.Stale != 1 || stats.Stripes != 2 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want two writes and one stale read", stats)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUpgradeMatrixMarksStripesPending(t *testing.T) {
	store := newStore(t)
	for i := 1; i <= 3; i++ {
		mustWrite(t, store, fmt.Sprintf("s%d", i), uint64(i*11), 1)
	}
	report, err := store.UpgradeMatrix(6, 3)
	if err != nil {
		t.Fatalf("UpgradeMatrix(6, 3): %v", err)
	}
	if report.MatrixVersion != 2 || report.Previous != 1 || report.Data != 6 || report.Parity != 3 || report.Pending != 3 || report.Revision != 4 {
		t.Fatalf("UpgradeMatrix(6, 3) = %+v, want three pending stripes at revision 4", report)
	}
	if got := store.MatrixVersion(); got != 2 {
		t.Fatalf("MatrixVersion() = %d, want 2", got)
	}
	if data, parity := store.Matrix(); data != 6 || parity != 3 {
		t.Fatalf("Matrix() = %d/%d, want 6/3", data, parity)
	}
	if got := store.Pending(); got != 3 {
		t.Fatalf("Pending() = %d, want 3", got)
	}
	if got := store.Watermark(); got != 0 {
		t.Fatalf("Watermark() = %d, want 0 until stripes are re-encoded", got)
	}
	wantIDs(t, "StripesAtVersion(1)", store.StripesAtVersion(1), []string{"s1", "s2", "s3"})
	if got := store.StripesAtVersion(2); len(got) != 0 {
		t.Fatalf("StripesAtVersion(2) = %v, want none", got)
	}
	summary := store.Summary()
	if summary.Stripes != 3 || summary.MatrixVersion != 2 || summary.Data != 6 || summary.Parity != 3 || summary.Pending != 3 || summary.Watermark != 0 {
		t.Fatalf("Summary() = %+v, want three pending stripes", summary)
	}
	if got := store.Stats().Upgrades; got != 1 {
		t.Fatalf("Stats().Upgrades = %d, want 1", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReencodeAllConvertsStripes(t *testing.T) {
	store := newStore(t)
	for i := 1; i <= 3; i++ {
		mustWrite(t, store, fmt.Sprintf("s%d", i), uint64(i*11), 1)
	}
	if _, err := store.UpgradeMatrix(6, 3); err != nil {
		t.Fatalf("UpgradeMatrix(6, 3): %v", err)
	}
	report, err := store.ReencodeAll(2)
	if err != nil {
		t.Fatalf("ReencodeAll(2): %v", err)
	}
	if report.MatrixVersion != 2 || report.Reencoded != 3 || report.Remaining != 0 || report.Watermark != 3 {
		t.Fatalf("ReencodeAll(2) = %+v, want every stripe converted", report)
	}
	if got := store.Pending(); got != 0 {
		t.Fatalf("Pending() = %d, want 0", got)
	}
	if got := store.Watermark(); got != 3 {
		t.Fatalf("Watermark() = %d, want 3", got)
	}
	view, err := store.Read("s2", 2)
	if err != nil {
		t.Fatalf("Read(s2, 2): %v", err)
	}
	if view.Payload != 22 || view.MatrixVersion != 2 || view.Data != 6 || view.Parity != 3 {
		t.Fatalf("Read(s2, 2) = %+v, want the converted stripe", view)
	}
	summary := store.Summary()
	if summary.Reencoded != 3 || summary.Pending != 0 || summary.Watermark != 3 {
		t.Fatalf("Summary() = %+v, want three converted stripes", summary)
	}
	if got := store.Stats().Reencoded; got != 3 {
		t.Fatalf("Stats().Reencoded = %d, want 3", got)
	}
	if _, err := store.ReencodeAll(2); !errors.Is(err, impl.ErrNoReencode) {
		t.Fatalf("ReencodeAll with nothing pending = %v, want ErrNoReencode", err)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReencodeBatchAdvancesWatermark(t *testing.T) {
	store := newStore(t)
	for i := 1; i <= 5; i++ {
		mustWrite(t, store, fmt.Sprintf("s%d", i), uint64(i), 1)
	}
	upgrade, err := store.UpgradeMatrix(6, 3)
	if err != nil {
		t.Fatalf("UpgradeMatrix(6, 3): %v", err)
	}
	plan, err := store.BeginReencode(2)
	if err != nil {
		t.Fatalf("BeginReencode(2): %v", err)
	}
	if plan.MatrixVersion != 2 || plan.Stripes != 2 || plan.Generation != upgrade.Revision {
		t.Fatalf("BeginReencode(2) = %+v, want a two-stripe round at the current revision", plan)
	}
	first, err := store.CommitReencode(plan.ID, 2)
	if err != nil {
		t.Fatalf("CommitReencode(%d): %v", plan.ID, err)
	}
	if first.Reencoded != 2 || first.Remaining != 3 || first.Watermark != 2 {
		t.Fatalf("first round = %+v, want two converted and three remaining", first)
	}
	second, err := store.BeginReencode(2)
	if err != nil {
		t.Fatalf("BeginReencode(2) again: %v", err)
	}
	if second.Stripes != 2 {
		t.Fatalf("second plan.Stripes = %d, want 2", second.Stripes)
	}
	middle, err := store.CommitReencode(second.ID, 2)
	if err != nil {
		t.Fatalf("CommitReencode(%d): %v", second.ID, err)
	}
	if middle.Reencoded != 2 || middle.Remaining != 1 || middle.Watermark != 4 {
		t.Fatalf("second round = %+v, want four converted and one remaining", middle)
	}
	third, err := store.BeginReencode(2)
	if err != nil {
		t.Fatalf("BeginReencode(2) a third time: %v", err)
	}
	if third.Stripes != 1 {
		t.Fatalf("third plan.Stripes = %d, want 1", third.Stripes)
	}
	last, err := store.CommitReencode(third.ID, 2)
	if err != nil {
		t.Fatalf("CommitReencode(%d): %v", third.ID, err)
	}
	if last.Reencoded != 1 || last.Remaining != 0 || last.Watermark != 5 {
		t.Fatalf("third round = %+v, want the fifth stripe converted", last)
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

func TestStripeViewReportsMatrix(t *testing.T) {
	store := newStore(t)
	mustWrite(t, store, "s1", 11, 1)
	mustWrite(t, store, "s2", 22, 1)
	before, ok := store.Stripe("s1")
	if !ok || before.MatrixVersion != 1 || before.Data != 4 || before.Parity != 2 || before.Reencoded {
		t.Fatalf("Stripe(s1) = %+v/%v, want the first matrix before the upgrade", before, ok)
	}
	if _, err := store.UpgradeMatrix(6, 3); err != nil {
		t.Fatalf("UpgradeMatrix(6, 3): %v", err)
	}
	if _, err := store.ReencodeAll(2); err != nil {
		t.Fatalf("ReencodeAll(2): %v", err)
	}
	after, ok := store.Stripe("s1")
	if !ok || after.MatrixVersion != 2 || after.Data != 6 || after.Parity != 3 || !after.Reencoded {
		t.Fatalf("Stripe(s1) = %+v/%v, want the second matrix after conversion", after, ok)
	}
	if _, ok := store.Stripe("s9"); ok {
		t.Fatalf("Stripe(s9) reported a stripe that was never written")
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownStripesAndArguments(t *testing.T) {
	store := newStore(t)
	mustWrite(t, store, "s1", 11, 1)
	if _, err := store.Write(impl.StripeSpec{ID: "", Payload: 1}, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Write with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := store.Write(impl.StripeSpec{ID: "s2", Payload: 2}, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Write under matrix zero = %v, want ErrArgument", err)
	}
	if _, err := store.Read("", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Read with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := store.Read("s404", 1); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("Read of a missing stripe = %v, want ErrNotFound", err)
	}
	if err := store.Delete("s404"); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("Delete of a missing stripe = %v, want ErrNotFound", err)
	}
	if _, err := store.Read("s1", 9); !errors.Is(err, impl.ErrStaleMatrix) {
		t.Fatalf("Read under an unused matrix = %v, want ErrStaleMatrix", err)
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

func TestRejectBadReencodePlans(t *testing.T) {
	store := newStore(t)
	if _, err := store.BeginReencode(0); !errors.Is(err, impl.ErrStaleMatrix) {
		t.Fatalf("BeginReencode(0) = %v, want ErrStaleMatrix", err)
	}
	if _, err := store.BeginReencode(1); !errors.Is(err, impl.ErrNoReencode) {
		t.Fatalf("BeginReencode on an empty store = %v, want ErrNoReencode", err)
	}
	if _, err := store.CommitReencode(99, 1); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("CommitReencode(99) = %v, want ErrNoPlan", err)
	}
	if err := store.AbortReencode(99); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("AbortReencode(99) = %v, want ErrNoPlan", err)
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
	mustWrite(t, store, "s1", 11, 1)
	if _, err := store.Write(impl.StripeSpec{ID: "s1", Payload: 99}, 1); !errors.Is(err, impl.ErrStripeExists) {
		t.Fatalf("Write of a duplicate stripe = %v, want ErrStripeExists", err)
	}
	if err := store.Delete("s1"); err != nil {
		t.Fatalf("Delete(s1): %v", err)
	}
	if err := store.Delete("s1"); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("repeated Delete(s1) = %v, want ErrNotFound", err)
	}
	if _, err := store.Read("s1", 1); !errors.Is(err, impl.ErrNotFound) {
		t.Fatalf("Read of a deleted stripe = %v, want ErrNotFound", err)
	}
	if got := len(store.Stripes()); got != 0 {
		t.Fatalf("Stripes() has %d entries, want none", got)
	}
	if got := store.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestStripeQuotaRejectsExtraWrites(t *testing.T) {
	cfg := testConfig()
	cfg.MaxStripes = 20
	store := impl.NewECMatrixReencode(cfg)
	for i := 1; i <= 20; i++ {
		mustWrite(t, store, fmt.Sprintf("s%02d", i), uint64(i), 1)
	}
	if _, err := store.Write(impl.StripeSpec{ID: "s21", Payload: 21}, 1); !errors.Is(err, impl.ErrFull) {
		t.Fatalf("Write past the stripe budget = %v, want ErrFull", err)
	}
	if got := len(store.Stripes()); got != 20 {
		t.Fatalf("Stripes() has %d entries, want 20", got)
	}
	if got := store.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := store.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReencodeBatchAndMatrixBudgets(t *testing.T) {
	store := newStore(t)
	for i := 1; i <= 5; i++ {
		mustWrite(t, store, fmt.Sprintf("s%d", i), uint64(i), 1)
	}
	if _, err := store.UpgradeMatrix(6, 3); err != nil {
		t.Fatalf("UpgradeMatrix(6, 3): %v", err)
	}
	plan, err := store.BeginReencode(2)
	if err != nil {
		t.Fatalf("BeginReencode(2): %v", err)
	}
	if plan.Stripes != 2 {
		t.Fatalf("plan.Stripes = %d, want the per-round budget of 2", plan.Stripes)
	}
	report, err := store.CommitReencode(plan.ID, 2)
	if err != nil {
		t.Fatalf("CommitReencode(%d): %v", plan.ID, err)
	}
	if report.PeakResident < 1 || report.PeakResident > 4*(6+3) {
		t.Fatalf("report.PeakResident = %d, want a bounded residency for two stripes", report.PeakResident)
	}
	fresh := impl.NewECMatrixReencode(impl.Config{
		MaxStripes:        20,
		DataBlocks:        4,
		ParityBlocks:      2,
		MaxMatrixVersions: 4,
		ReencodeBatch:     2,
		MaxScan:           32,
	})
	for i := 0; i < 3; i++ {
		if _, err := fresh.UpgradeMatrix(6+i, 3+i); err != nil {
			t.Fatalf("UpgradeMatrix %d: %v", i+1, err)
		}
	}
	if got := fresh.MatrixVersion(); got != 4 {
		t.Fatalf("MatrixVersion() = %d, want 4", got)
	}
	if _, err := fresh.UpgradeMatrix(12, 6); !errors.Is(err, impl.ErrVersionLimit) {
		t.Fatalf("UpgradeMatrix past the version budget = %v, want ErrVersionLimit", err)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsStore(t *testing.T) {
	source := newStore(t)
	for i := 1; i <= 3; i++ {
		mustWrite(t, source, fmt.Sprintf("s%d", i), uint64(i*11), 1)
	}
	if _, err := source.UpgradeMatrix(6, 3); err != nil {
		t.Fatalf("UpgradeMatrix(6, 3): %v", err)
	}
	if _, err := source.ReencodeAll(2); err != nil {
		t.Fatalf("ReencodeAll(2): %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewECMatrixReencode(impl.Config{
		MaxStripes:        200,
		DataBlocks:        4,
		ParityBlocks:      2,
		MaxMatrixVersions: 6,
		ReencodeBatch:     3,
		MaxScan:           48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.MatrixVersion(); got != 2 {
		t.Fatalf("MatrixVersion() after restore = %d, want 2", got)
	}
	if dataBlocks, parity := fresh.Matrix(); dataBlocks != 6 || parity != 3 {
		t.Fatalf("Matrix() after restore = %d/%d, want 6/3", dataBlocks, parity)
	}
	if got := fresh.Watermark(); got != 3 {
		t.Fatalf("Watermark() after restore = %d, want 3", got)
	}
	if got := fresh.Pending(); got != 0 {
		t.Fatalf("Pending() after restore = %d, want 0", got)
	}
	if got := len(fresh.Stripes()); got != 3 {
		t.Fatalf("Stripes() after restore has %d entries, want 3", got)
	}
	view, err := fresh.Read("s1", 2)
	if err != nil {
		t.Fatalf("Read(s1, 2) after restore: %v", err)
	}
	if view.Payload != 11 || view.MatrixVersion != 2 || view.Data != 6 || view.Parity != 3 {
		t.Fatalf("Read(s1, 2) after restore = %+v, want the converted stripe", view)
	}
	before := fresh.Generation()
	mustWrite(t, fresh, "s4", 44, 2)
	for i, payload := range [][]byte{nil, []byte("not-a-stripe-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != before+1 {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, before+1)
		}
		if got := len(fresh.Stripes()); got != 4 {
			t.Fatalf("Stripes() after rejected payload %d has %d entries, want 4", i, got)
		}
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelWritesOnDistinctStripes(t *testing.T) {
	store := newStore(t)
	const workers = 40
	var wg sync.WaitGroup
	failures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			spec := impl.StripeSpec{ID: fmt.Sprintf("p%02d", id), Payload: uint64(id)}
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
	if got := len(store.Stripes()); got != workers {
		t.Fatalf("Stripes() has %d entries, want %d", got, workers)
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
