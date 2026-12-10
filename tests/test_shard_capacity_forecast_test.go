package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-shard-capacity-forecast"
)

func testForecastConfig() impl.Config {
	return impl.Config{
		MaxShards:  4,
		MaxBatches: 4,
		Headroom:   50,
		HoldTicks:  10,
		MaxScan:    16,
	}
}

func newForecaster(t *testing.T) *impl.ShardForecaster {
	t.Helper()
	return impl.NewShardForecaster(testForecastConfig())
}

func registerShard(t *testing.T, ledger *impl.ShardForecaster, shard string, ceiling int32) impl.ShardView {
	t.Helper()
	view, err := ledger.RegisterShard(impl.ShardSpec{Shard: shard, Ceiling: ceiling})
	if err != nil {
		t.Fatalf("RegisterShard(%s): %v", shard, err)
	}
	return view
}

func observePeak(t *testing.T, ledger *impl.ShardForecaster, shard string, players int32) impl.ShardView {
	t.Helper()
	view, err := ledger.Observe(shard, players)
	if err != nil {
		t.Fatalf("Observe(%s, %d): %v", shard, players, err)
	}
	return view
}

func forecastBatch(t *testing.T, ledger *impl.ShardForecaster, batch string) impl.ForecastReceipt {
	t.Helper()
	receipt, err := ledger.Forecast(batch)
	if err != nil {
		t.Fatalf("Forecast(%s): %v", batch, err)
	}
	checkForecastScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func reserveCapacity(t *testing.T, ledger *impl.ShardForecaster, batch, shard string, capacity int32) impl.ReserveReceipt {
	t.Helper()
	receipt, err := ledger.Reserve(batch, shard, capacity)
	if err != nil {
		t.Fatalf("Reserve(%s, %s, %d): %v", batch, shard, capacity, err)
	}
	checkForecastScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func releaseReservation(t *testing.T, ledger *impl.ShardForecaster, batch, shard string) impl.ReleaseReceipt {
	t.Helper()
	receipt, err := ledger.Release(batch, shard)
	if err != nil {
		t.Fatalf("Release(%s, %s): %v", batch, shard, err)
	}
	checkForecastScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func sealBatch(t *testing.T, ledger *impl.ShardForecaster, batch string) impl.SealReport {
	t.Helper()
	report, err := ledger.Seal(batch)
	if err != nil {
		t.Fatalf("Seal(%s): %v", batch, err)
	}
	checkForecastScan(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func advanceForecastClock(t *testing.T, ledger *impl.ShardForecaster, tick uint64) impl.AdvanceReport {
	t.Helper()
	report, err := ledger.Advance(tick)
	if err != nil {
		t.Fatalf("Advance(%d): %v", tick, err)
	}
	checkForecastScan(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func checkForecastScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantForecastStrings(t *testing.T, what string, got, want []string) {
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

func TestNewForecasterReportsEmptyState(t *testing.T) {
	ledger := impl.NewShardForecaster(testForecastConfig())
	if got := ledger.Config(); got != testForecastConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testForecastConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.Now(); got != 1 {
		t.Fatalf("Now() = %d, want 1", got)
	}
	if got := ledger.Shards(); len(got) != 0 {
		t.Fatalf("Shards() = %v, want none", got)
	}
	if view, ok := ledger.Shard("shard-a"); ok || view.Shard != "" {
		t.Fatalf("Shard(shard-a) = %+v/%v, want no shard", view, ok)
	}
	if got := ledger.Peak("shard-a"); got != 0 {
		t.Fatalf("Peak(shard-a) = %d, want 0", got)
	}
	if got := ledger.Batches(); len(got) != 0 {
		t.Fatalf("Batches() = %v, want none", got)
	}
	if view, ok := ledger.Batch("peak-1"); ok || view.Batch != "" {
		t.Fatalf("Batch(peak-1) = %+v/%v, want no batch", view, ok)
	}
	if view, ok := ledger.CurrentBatch(); ok || view.Batch != "" {
		t.Fatalf("CurrentBatch() = %+v/%v, want no batch", view, ok)
	}
	if got := ledger.BatchGeneration("peak-1"); got != 0 {
		t.Fatalf("BatchGeneration(peak-1) = %d, want 0", got)
	}
	if view, ok := ledger.Reservation("peak-1", "shard-a"); ok || view.Shard != "" {
		t.Fatalf("Reservation(peak-1, shard-a) = %+v/%v, want none", view, ok)
	}
	if got := ledger.Reservations("peak-1"); len(got) != 0 {
		t.Fatalf("Reservations(peak-1) = %v, want none", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastForecast(); got.Batch != "" || got.Generation != 0 || len(got.Shards) != 0 || got.Capacity != 0 {
		t.Fatalf("LastForecast() = %+v, want zero", got)
	}
	if got := ledger.LastReserve(); got.Reservation.Shard != "" || got.Reserved != 0 || got.Forecast != 0 {
		t.Fatalf("LastReserve() = %+v, want zero", got)
	}
	if got := ledger.LastSeal(); got.Batch != "" || got.Sealed != 0 || len(got.Dropped) != 0 {
		t.Fatalf("LastSeal() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newForecaster(t)
	registerShard(t, ledger, "shard-a", 1000)
	registerShard(t, ledger, "shard-b", 400)
	observePeak(t, ledger, "shard-a", 300)
	before := ledger.Generation()
	tight := testForecastConfig()
	tight.MaxShards = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the shard count = %v, want ErrConfig", err)
	}
	tight = testForecastConfig()
	tight.MaxBatches = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no batch budget = %v, want ErrConfig", err)
	}
	tight = testForecastConfig()
	tight.Headroom = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no headroom = %v, want ErrConfig", err)
	}
	tight = testForecastConfig()
	tight.HoldTicks = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no hold window = %v, want ErrConfig", err)
	}
	tight = testForecastConfig()
	tight.MaxScan = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no scan budget = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testForecastConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	if got := ledger.Generation(); got != before {
		t.Fatalf("Generation() after rejected configures = %d, want %d", got, before)
	}
	wide := impl.Config{
		MaxShards:  6,
		MaxBatches: 6,
		Headroom:   60,
		HoldTicks:  12,
		MaxScan:    24,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if got := ledger.Generation(); got != before {
		t.Fatalf("Generation() after an accepted configure = %d, want %d", got, before)
	}
	registerShard(t, ledger, "shard-c", 800)
	observePeak(t, ledger, "shard-c", 100)
	stats := ledger.Stats()
	if stats.Registered != 3 || stats.Observes != 2 || stats.Rejected != 5 || stats.Revision != before+2 {
		t.Fatalf("Stats() = %+v, want three shards, two observations and five rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterShardsAndObservePeaks(t *testing.T) {
	ledger := newForecaster(t)
	first := registerShard(t, ledger, "shard-a", 1000)
	if first != (impl.ShardView{Shard: "shard-a", Ceiling: 1000, Peak: 0, Forecast: 0, Reserved: 0, Deadline: 0}) {
		t.Fatalf("RegisterShard(shard-a) = %+v, want an empty shard", first)
	}
	registerShard(t, ledger, "shard-b", 400)
	wantForecastStrings(t, "Shards()", ledger.Shards(), []string{"shard-a", "shard-b"})
	if view := observePeak(t, ledger, "shard-a", 300); view.Peak != 300 {
		t.Fatalf("Observe(shard-a, 300).Peak = %d, want 300", view.Peak)
	}
	if view := observePeak(t, ledger, "shard-a", 200); view.Peak != 300 {
		t.Fatalf("Observe(shard-a, 200).Peak = %d, want the peak kept", view.Peak)
	}
	if view := observePeak(t, ledger, "shard-a", 450); view.Peak != 450 {
		t.Fatalf("Observe(shard-a, 450).Peak = %d, want the higher peak", view.Peak)
	}
	if got := ledger.Peak("shard-a"); got != 450 {
		t.Fatalf("Peak(shard-a) = %d, want 450", got)
	}
	if _, err := ledger.RegisterShard(impl.ShardSpec{Shard: "shard-a", Ceiling: 10}); !errors.Is(err, impl.ErrDuplicateShard) {
		t.Fatalf("repeated RegisterShard = %v, want ErrDuplicateShard", err)
	}
	if _, err := ledger.RegisterShard(impl.ShardSpec{Shard: "", Ceiling: 10}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterShard with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.RegisterShard(impl.ShardSpec{Shard: "shard-x", Ceiling: 0}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterShard with no ceiling = %v, want ErrArgument", err)
	}
	if _, err := ledger.RegisterShard(impl.ShardSpec{Shard: "shard-y", Ceiling: -1}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterShard with a negative ceiling = %v, want ErrArgument", err)
	}
	if _, err := ledger.Observe("shard-9", 10); !errors.Is(err, impl.ErrUnknownShard) {
		t.Fatalf("Observe on an unknown shard = %v, want ErrUnknownShard", err)
	}
	if _, err := ledger.Observe("shard-a", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Observe with no players = %v, want ErrArgument", err)
	}
	if _, err := ledger.Observe("shard-a", -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Observe with a negative player count = %v, want ErrArgument", err)
	}
	stats := ledger.Stats()
	if stats.Registered != 2 || stats.Observes != 3 || stats.Rejected != 7 {
		t.Fatalf("Stats() = %+v, want two shards, three observations and seven rejections", stats)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestForecastCapturesPeakCapacity(t *testing.T) {
	ledger := newForecaster(t)
	registerShard(t, ledger, "shard-a", 1000)
	registerShard(t, ledger, "shard-b", 400)
	observePeak(t, ledger, "shard-a", 300)
	observePeak(t, ledger, "shard-b", 380)
	first := forecastBatch(t, ledger, "peak-1")
	if first.Batch != "peak-1" || first.Generation != 1 || first.Tick != 1 || first.Capacity != 750 {
		t.Fatalf("Forecast(peak-1) = %+v, want 750 units at generation 1", first)
	}
	wantForecastStrings(t, "Forecast(peak-1).Shards", first.Shards, []string{"shard-a", "shard-b"})
	if got := ledger.LastForecast(); got.Batch != "peak-1" || !slices.Equal(got.Shards, []string{"shard-a", "shard-b"}) {
		t.Fatalf("LastForecast() = %+v, want the accepted forecast", got)
	}
	if view, ok := ledger.Batch("peak-1"); !ok || view != (impl.BatchView{
		Batch: "peak-1", Generation: 1, Tick: 1, Shards: 2, Capacity: 750, Reserved: 0, Sealed: false, Current: true,
	}) {
		t.Fatalf("Batch(peak-1) = %+v/%v, want a current batch over two shards", view, ok)
	}
	if view, ok := ledger.CurrentBatch(); !ok || view.Batch != "peak-1" {
		t.Fatalf("CurrentBatch() = %+v/%v, want peak-1", view, ok)
	}
	if got := ledger.BatchGeneration("peak-1"); got != 1 {
		t.Fatalf("BatchGeneration(peak-1) = %d, want 1", got)
	}
	if view, ok := ledger.Shard("shard-a"); !ok || view.Forecast != 350 || view.Peak != 300 || view.Reserved != 0 {
		t.Fatalf("Shard(shard-a) = %+v/%v, want 350 forecast from a 300 peak", view, ok)
	}
	if view, ok := ledger.Shard("shard-b"); !ok || view.Forecast != 400 {
		t.Fatalf("Shard(shard-b) = %+v/%v, want the ceiling to cap the forecast", view, ok)
	}
	second := forecastBatch(t, ledger, "peak-2")
	if second.Generation != 2 || second.Capacity != 750 {
		t.Fatalf("Forecast(peak-2) = %+v, want the next generation over the same peaks", second)
	}
	if view, ok := ledger.Batch("peak-1"); !ok || view.Current {
		t.Fatalf("Batch(peak-1) = %+v/%v, want a retained but no longer current batch", view, ok)
	}
	if got := ledger.BatchGeneration("peak-2"); got != 2 {
		t.Fatalf("BatchGeneration(peak-2) = %d, want 2", got)
	}
	wantForecastStrings(t, "Batches()", ledger.Batches(), []string{"peak-1", "peak-2"})
	stats := ledger.Stats()
	if stats.Forecasts != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two forecasts", stats)
	}
	if got := ledger.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReserveHoldsForecastCapacity(t *testing.T) {
	ledger := newForecaster(t)
	registerShard(t, ledger, "shard-a", 1000)
	registerShard(t, ledger, "shard-b", 400)
	observePeak(t, ledger, "shard-a", 300)
	observePeak(t, ledger, "shard-b", 380)
	forecastBatch(t, ledger, "peak-1")
	first := reserveCapacity(t, ledger, "peak-1", "shard-a", 200)
	if first.Reservation != (impl.Reservation{Batch: "peak-1", Shard: "shard-a", Capacity: 200, Generation: 1, Deadline: 11}) {
		t.Fatalf("Reserve(peak-1, shard-a, 200) = %+v, want 200 units until tick 11", first.Reservation)
	}
	if first.Reserved != 200 || first.Forecast != 350 {
		t.Fatalf("Reserve slots = %d/%d, want 200 of 350", first.Reserved, first.Forecast)
	}
	if got := ledger.LastReserve(); got.Reservation != first.Reservation || got.Reserved != 200 {
		t.Fatalf("LastReserve() = %+v, want the accepted reservation", got)
	}
	if view, ok := ledger.Reservation("peak-1", "shard-a"); !ok || view != first.Reservation {
		t.Fatalf("Reservation(peak-1, shard-a) = %+v/%v, want the accepted row", view, ok)
	}
	wantForecastStrings(t, "Reservations(peak-1)", ledger.Reservations("peak-1"), []string{"shard-a"})
	if view, ok := ledger.Shard("shard-a"); !ok || view.Forecast != 350 || view.Reserved != 200 || view.Deadline != 11 {
		t.Fatalf("Shard(shard-a) = %+v/%v, want 200 of 350 reserved until tick 11", view, ok)
	}
	if view, ok := ledger.Batch("peak-1"); !ok || view.Reserved != 200 || view.Capacity != 750 {
		t.Fatalf("Batch(peak-1) = %+v/%v, want 200 reserved over 750", view, ok)
	}
	if _, err := ledger.Reserve("peak-1", "shard-a", 100); !errors.Is(err, impl.ErrDuplicateReserve) {
		t.Fatalf("repeated Reserve = %v, want ErrDuplicateReserve", err)
	}
	if _, err := ledger.Reserve("peak-1", "shard-b", 500); !errors.Is(err, impl.ErrOverCapacity) {
		t.Fatalf("Reserve past the forecast capacity = %v, want ErrOverCapacity", err)
	}
	second := reserveCapacity(t, ledger, "peak-1", "shard-b", 400)
	if second.Reserved != 400 || second.Forecast != 400 {
		t.Fatalf("Reserve(peak-1, shard-b, 400) = %+v, want the shard filled to its forecast", second)
	}
	advance := advanceForecastClock(t, ledger, 4)
	if advance.Tick != 4 || advance.Previous != 1 || advance.Expired != 0 || advance.Released != 0 {
		t.Fatalf("Advance(4) = %+v, want two live reservations inside their window", advance)
	}
	if view, ok := ledger.Reservation("peak-1", "shard-a"); !ok || view.Deadline != 11 {
		t.Fatalf("Reservation(peak-1, shard-a) after the advance = %+v/%v, want the deadline unchanged", view, ok)
	}
	stats := ledger.Stats()
	if stats.Reserves != 2 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two reservations and two rejections", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Shards: 2, Batches: 1, Reservations: 2, Capacity: 750, Reserved: 600, BatchGeneration: 1, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want 600 reserved of 750", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestReleaseReturnsCapacity(t *testing.T) {
	ledger := newForecaster(t)
	registerShard(t, ledger, "shard-a", 1000)
	observePeak(t, ledger, "shard-a", 300)
	forecastBatch(t, ledger, "peak-1")
	reserveCapacity(t, ledger, "peak-1", "shard-a", 200)
	released := releaseReservation(t, ledger, "peak-1", "shard-a")
	if released.Batch != "peak-1" || released.Shard != "shard-a" || released.Capacity != 200 || released.Reserved != 0 {
		t.Fatalf("Release(peak-1, shard-a) = %+v, want the capacity returned", released)
	}
	if view, ok := ledger.Reservation("peak-1", "shard-a"); ok || view.Shard != "" {
		t.Fatalf("Reservation(peak-1, shard-a) after the release = %+v/%v, want none", view, ok)
	}
	wantForecastStrings(t, "Reservations(peak-1)", ledger.Reservations("peak-1"), nil)
	if view, ok := ledger.Shard("shard-a"); !ok || view.Reserved != 0 || view.Deadline != 0 {
		t.Fatalf("Shard(shard-a) = %+v/%v, want no reservation left", view, ok)
	}
	if _, err := ledger.Release("peak-1", "shard-a"); !errors.Is(err, impl.ErrUnknownReserve) {
		t.Fatalf("repeated Release = %v, want ErrUnknownReserve", err)
	}
	reserveCapacity(t, ledger, "peak-1", "shard-a", 350)
	if got := ledger.Summary(); got.Reserved != 350 || got.Reservations != 1 {
		t.Fatalf("Summary() = %+v, want the full forecast capacity reserved again", got)
	}
	stats := ledger.Stats()
	if stats.Releases != 1 || stats.Reserves != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two reservations, one release and one rejection", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSealDropsEarlierBatches(t *testing.T) {
	ledger := newForecaster(t)
	registerShard(t, ledger, "shard-a", 1000)
	registerShard(t, ledger, "shard-b", 400)
	observePeak(t, ledger, "shard-a", 300)
	observePeak(t, ledger, "shard-b", 380)
	forecastBatch(t, ledger, "peak-1")
	reserveCapacity(t, ledger, "peak-1", "shard-a", 200)
	reserveCapacity(t, ledger, "peak-1", "shard-b", 400)
	forecastBatch(t, ledger, "peak-2")
	reserveCapacity(t, ledger, "peak-2", "shard-a", 100)
	report := sealBatch(t, ledger, "peak-2")
	if report.Batch != "peak-2" || report.Sealed != 1 || report.Reserved != 100 {
		t.Fatalf("Seal(peak-2) = %+v, want one reservation sealed", report)
	}
	wantForecastStrings(t, "Seal(peak-2).Dropped", report.Dropped, []string{"peak-1"})
	if got := ledger.LastSeal(); got.Batch != "peak-2" || got.Sealed != 1 {
		t.Fatalf("LastSeal() = %+v, want the accepted seal", got)
	}
	if view, ok := ledger.Batch("peak-1"); ok || view.Batch != "" {
		t.Fatalf("Batch(peak-1) after the seal = %+v/%v, want the earlier batch dropped", view, ok)
	}
	if got := ledger.BatchGeneration("peak-1"); got != 0 {
		t.Fatalf("BatchGeneration(peak-1) after the seal = %d, want 0", got)
	}
	wantForecastStrings(t, "Batches()", ledger.Batches(), []string{"peak-2"})
	if view, ok := ledger.Batch("peak-2"); !ok || !view.Sealed || !view.Current || view.Reserved != 100 {
		t.Fatalf("Batch(peak-2) = %+v/%v, want the sealed current batch", view, ok)
	}
	if _, err := ledger.Reserve("peak-2", "shard-b", 100); !errors.Is(err, impl.ErrBatchSealed) {
		t.Fatalf("Reserve on a sealed batch = %v, want ErrBatchSealed", err)
	}
	if _, err := ledger.Seal("peak-2"); !errors.Is(err, impl.ErrBatchSealed) {
		t.Fatalf("repeated Seal = %v, want ErrBatchSealed", err)
	}
	third := forecastBatch(t, ledger, "peak-3")
	if third.Generation != 3 {
		t.Fatalf("Forecast(peak-3) = %+v, want the third generation", third)
	}
	if view, ok := ledger.Batch("peak-2"); !ok || view.Current || !view.Sealed {
		t.Fatalf("Batch(peak-2) = %+v/%v, want it retained but no longer current", view, ok)
	}
	final := sealBatch(t, ledger, "peak-3")
	wantForecastStrings(t, "Seal(peak-3).Dropped", final.Dropped, []string{"peak-2"})
	if got := len(ledger.Batches()); got != 1 {
		t.Fatalf("Batches() = %d entries, want only the sealed current batch", got)
	}
	stats := ledger.Stats()
	if stats.Seals != 2 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two seals and two rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedReservations(t *testing.T) {
	ledger := newForecaster(t)
	registerShard(t, ledger, "shard-a", 1000)
	observePeak(t, ledger, "shard-a", 300)
	forecastBatch(t, ledger, "peak-1")
	if _, err := ledger.Reserve("", "shard-a", 10); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Reserve with an empty batch = %v, want ErrArgument", err)
	}
	if _, err := ledger.Reserve("peak-1", "", 10); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Reserve with an empty shard = %v, want ErrArgument", err)
	}
	if _, err := ledger.Reserve("peak-9", "shard-a", 10); !errors.Is(err, impl.ErrUnknownBatch) {
		t.Fatalf("Reserve in an unknown batch = %v, want ErrUnknownBatch", err)
	}
	if _, err := ledger.Reserve("peak-1", "shard-9", 10); !errors.Is(err, impl.ErrUnknownShard) {
		t.Fatalf("Reserve for an unknown shard = %v, want ErrUnknownShard", err)
	}
	if _, err := ledger.Reserve("peak-1", "shard-a", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Reserve with no capacity = %v, want ErrArgument", err)
	}
	if _, err := ledger.Reserve("peak-1", "shard-a", -5); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Reserve with a negative capacity = %v, want ErrArgument", err)
	}
	if _, err := ledger.Reserve("peak-1", "shard-a", 500); !errors.Is(err, impl.ErrOverCapacity) {
		t.Fatalf("Reserve past the forecast capacity = %v, want ErrOverCapacity", err)
	}
	accepted := reserveCapacity(t, ledger, "peak-1", "shard-a", 200)
	if _, err := ledger.Reserve("peak-1", "shard-a", 100); !errors.Is(err, impl.ErrDuplicateReserve) {
		t.Fatalf("repeated Reserve = %v, want ErrDuplicateReserve", err)
	}
	if view, ok := ledger.Reservation("peak-1", "shard-a"); !ok || view != accepted.Reservation {
		t.Fatalf("Reservation(peak-1, shard-a) = %+v/%v, want the accepted row", view, ok)
	}
	stats := ledger.Stats()
	if stats.Reserves != 1 || stats.Rejected != 8 {
		t.Fatalf("Stats() = %+v, want one reservation and eight rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectSealedAndUnknownBatches(t *testing.T) {
	ledger := newForecaster(t)
	registerShard(t, ledger, "shard-a", 1000)
	observePeak(t, ledger, "shard-a", 300)
	forecastBatch(t, ledger, "peak-1")
	reserveCapacity(t, ledger, "peak-1", "shard-a", 200)
	forecastBatch(t, ledger, "peak-2")
	if _, err := ledger.Release("peak-9", "shard-a"); !errors.Is(err, impl.ErrUnknownBatch) {
		t.Fatalf("Release in an unknown batch = %v, want ErrUnknownBatch", err)
	}
	if _, err := ledger.Release("peak-2", "shard-a"); !errors.Is(err, impl.ErrUnknownReserve) {
		t.Fatalf("Release without a reservation = %v, want ErrUnknownReserve", err)
	}
	if _, err := ledger.Seal("peak-9"); !errors.Is(err, impl.ErrUnknownBatch) {
		t.Fatalf("Seal of an unknown batch = %v, want ErrUnknownBatch", err)
	}
	sealBatch(t, ledger, "peak-2")
	if _, err := ledger.Reserve("peak-2", "shard-a", 100); !errors.Is(err, impl.ErrBatchSealed) {
		t.Fatalf("Reserve on a sealed batch = %v, want ErrBatchSealed", err)
	}
	if _, err := ledger.Release("peak-2", "shard-a"); !errors.Is(err, impl.ErrBatchSealed) {
		t.Fatalf("Release on a sealed batch = %v, want ErrBatchSealed", err)
	}
	if _, err := ledger.Forecast("peak-2"); !errors.Is(err, impl.ErrDuplicateBatch) {
		t.Fatalf("repeated Forecast = %v, want ErrDuplicateBatch", err)
	}
	stats := ledger.Stats()
	if stats.Rejected != 6 || stats.Seals != 1 || stats.Reserves != 1 {
		t.Fatalf("Stats() = %+v, want one seal, one reservation and six rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectForecastAndClockMisuse(t *testing.T) {
	ledger := newForecaster(t)
	registerShard(t, ledger, "shard-a", 1000)
	if _, err := ledger.Forecast(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Forecast with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.Observe("shard-9", 10); !errors.Is(err, impl.ErrUnknownShard) {
		t.Fatalf("Observe on an unknown shard = %v, want ErrUnknownShard", err)
	}
	if _, err := ledger.Observe("shard-a", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Observe with no players = %v, want ErrArgument", err)
	}
	if _, err := ledger.Advance(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Advance to tick zero = %v, want ErrArgument", err)
	}
	advanceForecastClock(t, ledger, 5)
	if _, err := ledger.Advance(5); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("Advance to the current tick = %v, want ErrTickOrder", err)
	}
	if _, err := ledger.Advance(3); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("Advance backwards = %v, want ErrTickOrder", err)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	tight := testForecastConfig()
	tight.MaxShards = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no shard budget = %v, want ErrConfig", err)
	}
	tight = testForecastConfig()
	tight.Headroom = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no headroom = %v, want ErrConfig", err)
	}
	tight = testForecastConfig()
	tight.HoldTicks = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no hold window = %v, want ErrConfig", err)
	}
	tight = testForecastConfig()
	tight.MaxScan = 0
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with no scan budget = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testForecastConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	stats := ledger.Stats()
	if stats.Rejected != 11 || stats.Forecasts != 0 {
		t.Fatalf("Stats() = %+v, want eleven rejections and no forecast", stats)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestShardAndBatchCaps(t *testing.T) {
	cfg := impl.Config{
		MaxShards:  2,
		MaxBatches: 2,
		Headroom:   50,
		HoldTicks:  10,
		MaxScan:    8,
	}
	ledger := impl.NewShardForecaster(cfg)
	registerShard(t, ledger, "shard-a", 1000)
	registerShard(t, ledger, "shard-b", 400)
	if _, err := ledger.RegisterShard(impl.ShardSpec{Shard: "shard-c", Ceiling: 100}); !errors.Is(err, impl.ErrShardLimit) {
		t.Fatalf("RegisterShard past the shard cap = %v, want ErrShardLimit", err)
	}
	observePeak(t, ledger, "shard-a", 300)
	observePeak(t, ledger, "shard-b", 100)
	forecastBatch(t, ledger, "peak-1")
	forecastBatch(t, ledger, "peak-2")
	if _, err := ledger.Forecast("peak-3"); !errors.Is(err, impl.ErrBatchLimit) {
		t.Fatalf("Forecast past the batch cap = %v, want ErrBatchLimit", err)
	}
	reserveCapacity(t, ledger, "peak-2", "shard-a", 100)
	sealBatch(t, ledger, "peak-2")
	third := forecastBatch(t, ledger, "peak-3")
	if third.Generation != 3 {
		t.Fatalf("Forecast(peak-3) = %+v, want the third generation after the seal", third)
	}
	tight := cfg
	tight.MaxShards = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the shard count = %v, want ErrConfig", err)
	}
	tight = cfg
	tight.MaxBatches = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the batch count = %v, want ErrConfig", err)
	}
	if got := ledger.Summary(); got.Shards != 2 || got.Batches != 2 || got.Reservations != 1 {
		t.Fatalf("Summary() = %+v, want two shards, two retained batches and the sealed reservation", got)
	}
	stats := ledger.Stats()
	if stats.Rejected != 4 || stats.Forecasts != 3 || stats.Seals != 1 {
		t.Fatalf("Stats() = %+v, want three forecasts, one seal and four rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnForecastOperations(t *testing.T) {
	ledger := impl.NewShardForecaster(impl.Config{
		MaxShards:  4,
		MaxBatches: 4,
		Headroom:   50,
		HoldTicks:  10,
		MaxScan:    16,
	})
	for _, shard := range []string{"p0", "p1", "p2", "p3"} {
		registerShard(t, ledger, shard, 1000)
		observePeak(t, ledger, shard, 200)
	}
	forecastBatch(t, ledger, "peak-1")
	for _, shard := range []string{"p0", "p1", "p2"} {
		reserveCapacity(t, ledger, "peak-1", shard, 100)
	}
	advanceForecastClock(t, ledger, 3)
	releaseReservation(t, ledger, "peak-1", "p1")
	sealBatch(t, ledger, "peak-1")
	if got := ledger.Stats().Scanned; got < 1 || got > 16 {
		t.Fatalf("Stats().Scanned = %d, want between 1 and 16", got)
	}
	if got := ledger.Summary(); got.Reserved != 200 || got.Reservations != 2 {
		t.Fatalf("Summary() = %+v, want two reservations left", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsLedger(t *testing.T) {
	source := newForecaster(t)
	registerShard(t, source, "shard-a", 1000)
	registerShard(t, source, "shard-b", 400)
	observePeak(t, source, "shard-a", 300)
	observePeak(t, source, "shard-b", 380)
	forecastBatch(t, source, "peak-1")
	reserveCapacity(t, source, "peak-1", "shard-a", 200)
	advanceForecastClock(t, source, 4)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewShardForecaster(impl.Config{
		MaxShards:  8,
		MaxBatches: 8,
		Headroom:   80,
		HoldTicks:  20,
		MaxScan:    32,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testForecastConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Now(); got != 4 {
		t.Fatalf("Now() after restore = %d, want 4", got)
	}
	if got := fresh.Generation(); got != source.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, source.Generation())
	}
	if got := fresh.BatchGeneration("peak-1"); got != 1 {
		t.Fatalf("BatchGeneration(peak-1) after restore = %d, want 1", got)
	}
	if view, ok := fresh.Shard("shard-a"); !ok || view.Forecast != 350 || view.Reserved != 200 || view.Peak != 300 || view.Deadline != 11 {
		t.Fatalf("Shard(shard-a) after restore = %+v/%v, want the captured forecast and reservation", view, ok)
	}
	if view, ok := fresh.Reservation("peak-1", "shard-a"); !ok || view != (impl.Reservation{Batch: "peak-1", Shard: "shard-a", Capacity: 200, Generation: 1, Deadline: 11}) {
		t.Fatalf("Reservation(peak-1, shard-a) after restore = %+v/%v, want the same row", view, ok)
	}
	if view, ok := fresh.Batch("peak-1"); !ok || !view.Current || view.Reserved != 200 || view.Capacity != 750 {
		t.Fatalf("Batch(peak-1) after restore = %+v/%v, want the current batch", view, ok)
	}
	reserveCapacity(t, fresh, "peak-1", "shard-b", 400)
	releaseReservation(t, fresh, "peak-1", "shard-a")
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if got := fresh.Summary(); got.Reservations != 1 || got.Reserved != 400 {
		t.Fatalf("Summary() = %+v, want the second reservation left", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	ledger := newForecaster(t)
	registerShard(t, ledger, "shard-a", 1000)
	observePeak(t, ledger, "shard-a", 300)
	forecastBatch(t, ledger, "peak-1")
	reserveCapacity(t, ledger, "peak-1", "shard-a", 200)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	before := ledger.Generation()
	for i, payload := range [][]byte{nil, []byte("not-a-forecast-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := ledger.Generation(); got != before {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", i, got, before)
		}
		if view, ok := ledger.Reservation("peak-1", "shard-a"); !ok || view.Capacity != 200 || view.Deadline != 11 {
			t.Fatalf("Reservation(peak-1, shard-a) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if got := ledger.Stats().Restores; got != 0 {
			t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
		}
	}
	if err := ledger.Restore(data); err != nil {
		t.Fatalf("Restore of the self-produced payload: %v", err)
	}
	if got := ledger.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if got := ledger.BatchGeneration("peak-1"); got != 1 {
		t.Fatalf("BatchGeneration(peak-1) after restore = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelReservesOnDistinctShards(t *testing.T) {
	ledger := impl.NewShardForecaster(impl.Config{
		MaxShards:  4,
		MaxBatches: 4,
		Headroom:   50,
		HoldTicks:  10,
		MaxScan:    16,
	})
	shards := []string{"shard-a", "shard-b", "shard-c", "shard-d"}
	for _, shard := range shards {
		registerShard(t, ledger, shard, 1000)
		observePeak(t, ledger, shard, 200)
	}
	forecastBatch(t, ledger, "peak-1")
	var wg sync.WaitGroup
	failures := make(chan error, len(shards))
	for _, shard := range shards {
		wg.Add(1)
		go func(shard string) {
			defer wg.Done()
			if _, err := ledger.Reserve("peak-1", shard, 100); err != nil {
				failures <- err
			}
		}(shard)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Reserve: %v", err)
	}
	wantForecastStrings(t, "Reservations(peak-1)", ledger.Reservations("peak-1"), shards)
	for _, shard := range shards {
		if view, ok := ledger.Reservation("peak-1", shard); !ok || view.Capacity != 100 || view.Generation != 1 {
			t.Fatalf("Reservation(peak-1, %s) = %+v/%v, want the accepted row", shard, view, ok)
		}
	}
	stats := ledger.Stats()
	if stats.Reserves != 4 || stats.Rejected != 0 || stats.Reservations != 4 {
		t.Fatalf("Stats() = %+v, want four reservations over distinct shards", stats)
	}
	if got := ledger.Summary(); got != (impl.Summary{Shards: 4, Batches: 1, Reservations: 4, Capacity: 1000, Reserved: 400, BatchGeneration: 1, Revision: 13}) {
		t.Fatalf("Summary() = %+v, want 400 reserved of 1000", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
