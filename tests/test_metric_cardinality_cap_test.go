package task

import (
	"errors"
	"slices"
	"sort"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-metric-cardinality-cap"
)

func testCapConfig() impl.Config {
	return impl.Config{
		MaxSeries:  12,
		MaxLabels:  3,
		EvictBatch: 2,
		MaxScan:    24,
	}
}

func newCap(t *testing.T) *impl.MetricCardinalityCap {
	t.Helper()
	return impl.NewMetricCardinalityCap(testCapConfig())
}

func mustRegister(t *testing.T, table *impl.MetricCardinalityCap, name string, labels ...impl.Label) impl.SeriesView {
	t.Helper()
	view, err := table.RegisterSeries(impl.SeriesSpec{Name: name, Labels: labels})
	if err != nil {
		t.Fatalf("RegisterSeries(%s, %v): %v", name, labels, err)
	}
	return view
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantNames(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func wantLabels(t *testing.T, what string, got, want []impl.Label) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewCapReportsEmptyState(t *testing.T) {
	table := impl.NewMetricCardinalityCap(testCapConfig())
	if got := table.Config(); got != testCapConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testCapConfig())
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := table.Tick(); got != 0 {
		t.Fatalf("Tick() = %d, want 0", got)
	}
	if got := table.SeriesIDs(); len(got) != 0 {
		t.Fatalf("SeriesIDs() = %v, want none", got)
	}
	if got := table.LabelNames(); len(got) != 0 {
		t.Fatalf("LabelNames() = %v, want none", got)
	}
	if got := table.LabelValues("zone"); len(got) != 0 {
		t.Fatalf("LabelValues(zone) = %v, want none", got)
	}
	if got := table.Headroom(); got != 12 {
		t.Fatalf("Headroom() = %d, want 12", got)
	}
	if got := table.Cardinality(); got != (impl.CardinalitySummary{Capacity: 12}) {
		t.Fatalf("Cardinality() = %+v, want an empty table holding twelve series", got)
	}
	if got := table.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero", got)
	}
	if got := table.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero", got)
	}
	if view, ok := table.Series("ghost"); ok || view.ID != "" {
		t.Fatalf("Series(ghost) = %+v/%v, want an unknown series", view, ok)
	}
	if view, ok := table.Lookup("ghost", []impl.Label{{Name: "zone", Value: "a"}}); ok || view.ID != "" {
		t.Fatalf("Lookup(ghost) = %+v/%v, want an unknown series", view, ok)
	}
	if got := table.LastRegister(); got.ID != "" {
		t.Fatalf("LastRegister() = %+v, want zero", got)
	}
	if got := table.LastTouch(); got != (impl.TouchReceipt{}) {
		t.Fatalf("LastTouch() = %+v, want zero", got)
	}
	if got := table.LastSweep(); got != (impl.SweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate() on an empty table: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	table := newCap(t)
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxSeries = 0 },
		func(c *impl.Config) { c.MaxLabels = -1 },
		func(c *impl.Config) { c.EvictBatch = 0 },
		func(c *impl.Config) { c.MaxScan = 0 },
	} {
		bad := testCapConfig()
		patch(&bad)
		if err := table.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := table.Config(); got != testCapConfig() {
		t.Fatalf("Config() after rejected configure = %+v, want %+v", got, testCapConfig())
	}
	if got := table.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsLowerCardinalityCap(t *testing.T) {
	table := newCap(t)
	for i := 0; i < 5; i++ {
		mustRegister(t, table, "job", impl.Label{Name: "zone", Value: "z" + string(rune('0'+i))})
	}
	tight := testCapConfig()
	tight.MaxSeries = 3
	if err := table.Configure(tight); err != nil {
		t.Fatalf("Configure(%+v): %v", tight, err)
	}
	if got := table.Config(); got != tight {
		t.Fatalf("Config() = %+v, want %+v", got, tight)
	}
	if got := table.Headroom(); got != 0 {
		t.Fatalf("Headroom() below the held series = %d, want 0", got)
	}
	if _, err := table.RegisterSeries(impl.SeriesSpec{
		Name: "job", Labels: []impl.Label{{Name: "zone", Value: "z5"}},
	}); !errors.Is(err, impl.ErrSeriesLimit) {
		t.Fatalf("RegisterSeries above the tightened capacity = %v, want ErrSeriesLimit", err)
	}
	wide := testCapConfig()
	wide.MaxSeries = 8
	if err := table.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	view := mustRegister(t, table, "job", impl.Label{Name: "zone", Value: "z5"})
	if view.Ordinal != 6 || view.Revision != 6 {
		t.Fatalf("RegisterSeries = %+v, want ordinal 6 at revision 6", view)
	}
	if got := table.Headroom(); got != 2 {
		t.Fatalf("Headroom() = %d, want 2", got)
	}
}

func TestRegisterAndLookupSeries(t *testing.T) {
	table := newCap(t)
	first := mustRegister(t, table, "http_requests", impl.Label{Name: "code", Value: "200"})
	if first.Name != "http_requests" || first.Ordinal != 1 || first.LastSeen != 1 || first.Revision != 1 || first.ID == "" {
		t.Fatalf("RegisterSeries(first) = %+v, want ordinal 1 at tick 1", first)
	}
	wantLabels(t, "Labels", first.Labels, []impl.Label{{Name: "code", Value: "200"}})
	second := mustRegister(t, table, "http_requests", impl.Label{Name: "code", Value: "500"})
	third := mustRegister(t, table, "db_latency", impl.Label{Name: "op", Value: "read"})
	if second.Ordinal != 2 || third.Ordinal != 3 {
		t.Fatalf("ordinals = %d/%d, want 2/3", second.Ordinal, third.Ordinal)
	}
	ids := table.SeriesIDs()
	if len(ids) != 3 {
		t.Fatalf("SeriesIDs() = %v, want three identifiers", ids)
	}
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	wantNames(t, "SeriesIDs() ordering", ids, sorted)
	if got, ok := table.Series(second.ID); !ok || got.Name != "http_requests" || got.Ordinal != 2 {
		t.Fatalf("Series(%s) = %+v/%v, want the second series", second.ID, got, ok)
	}
	if got, ok := table.Lookup("http_requests", []impl.Label{{Name: "code", Value: "500"}}); !ok || got.ID != second.ID {
		t.Fatalf("Lookup(http_requests, code=500) = %+v/%v, want the second series", got, ok)
	}
	if _, ok := table.Lookup("http_requests", []impl.Label{{Name: "code", Value: "404"}}); ok {
		t.Fatalf("Lookup of an unregistered combination = ok, want no series")
	}
	if got := table.Cardinality(); got != (impl.CardinalitySummary{
		Series: 3, Capacity: 12, Headroom: 9, LabelNames: 2, LabelValues: 3, Revision: 3,
	}) {
		t.Fatalf("Cardinality() = %+v, want three series over two label names", got)
	}
	if got := table.Summary(); got != (impl.Summary{
		Series: 3, LabelNames: 2, LabelValues: 3, LabelPairs: 3, Revision: 3,
	}) {
		t.Fatalf("Summary() = %+v, want three series and three label pairs", got)
	}
	if got := table.Stats().Registers; got != 3 {
		t.Fatalf("Stats().Registers = %d, want 3", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTouchAndSweepColdSeries(t *testing.T) {
	table := newCap(t)
	ids := make([]string, 0, 5)
	for i := 0; i < 5; i++ {
		view := mustRegister(t, table, "node", impl.Label{Name: "slot", Value: "s" + string(rune('0'+i))})
		ids = append(ids, view.ID)
	}
	receipt, err := table.Touch(ids[0])
	if err != nil {
		t.Fatalf("Touch: %v", err)
	}
	if receipt != (impl.TouchReceipt{ID: ids[0], LastSeen: 6, Revision: 6}) {
		t.Fatalf("Touch = %+v, want the newest tick at revision 6", receipt)
	}
	report, err := table.Sweep(4)
	if err != nil {
		t.Fatalf("Sweep(4): %v", err)
	}
	checkScanned(t, report.Scanned, testCapConfig().MaxScan)
	report.Scanned = 0
	if report != (impl.SweepReport{Watermark: 4, Before: 5, After: 3, Dropped: 2, Revision: 7}) {
		t.Fatalf("Sweep(4) = %+v, want two cold series dropped", report)
	}
	remaining := table.SeriesIDs()
	if len(remaining) != 3 {
		t.Fatalf("SeriesIDs() = %v, want three series left", remaining)
	}
	for _, id := range []string{ids[1], ids[2]} {
		if _, ok := table.Series(id); ok {
			t.Fatalf("Series(%s) = ok, want the swept series gone", id)
		}
	}
	for _, id := range []string{ids[0], ids[3], ids[4]} {
		if _, ok := table.Series(id); !ok {
			t.Fatalf("Series(%s) missing, want it kept", id)
		}
	}
	if got := table.Stats().Evicted; got != 2 {
		t.Fatalf("Stats().Evicted = %d, want 2", got)
	}
	if _, err := table.Sweep(4); !errors.Is(err, impl.ErrSweepOrder) {
		t.Fatalf("repeated Sweep(4) = %v, want ErrSweepOrder", err)
	}
	if _, err := table.Sweep(100); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Sweep beyond the newest tick = %v, want ErrArgument", err)
	}
	if got := table.Summary().Revision; got != 7 {
		t.Fatalf("Summary().Revision = %d, want rejected sweeps to leave it at 7", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRetireReleasesSeriesAndLabel(t *testing.T) {
	table := newCap(t)
	mustRegister(t, table, "job", impl.Label{Name: "zone", Value: "a"})
	retired := mustRegister(t, table, "job", impl.Label{Name: "zone", Value: "b"})
	mustRegister(t, table, "job", impl.Label{Name: "zone", Value: "c"})
	if err := table.Retire(retired.ID); err != nil {
		t.Fatalf("Retire: %v", err)
	}
	if _, ok := table.Series(retired.ID); ok {
		t.Fatalf("Series(retired) = ok, want it removed")
	}
	wantNames(t, "LabelValues(zone)", table.LabelValues("zone"), []string{"a", "c"})
	if got := table.Headroom(); got != 10 {
		t.Fatalf("Headroom() = %d, want 10", got)
	}
	again := mustRegister(t, table, "job", impl.Label{Name: "zone", Value: "b"})
	if again.Ordinal != 4 || again.Revision != 5 {
		t.Fatalf("RegisterSeries after retire = %+v, want ordinal 4 at revision 5", again)
	}
	wantNames(t, "LabelValues(zone)", table.LabelValues("zone"), []string{"a", "b", "c"})
	stats := table.Stats()
	if stats.Registers != 4 || stats.Retires != 1 || stats.Series != 3 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want three series after one retirement", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestLabelIndexQueries(t *testing.T) {
	table := newCap(t)
	webUS := mustRegister(t, table, "http", impl.Label{Name: "region", Value: "us"}, impl.Label{Name: "tier", Value: "web"})
	euro := mustRegister(t, table, "http", impl.Label{Name: "region", Value: "eu"}, impl.Label{Name: "tier", Value: "web"})
	dbUS := mustRegister(t, table, "db", impl.Label{Name: "region", Value: "us"}, impl.Label{Name: "tier", Value: "db"})
	wantNames(t, "LabelNames()", table.LabelNames(), []string{"region", "tier"})
	wantNames(t, "LabelValues(region)", table.LabelValues("region"), []string{"eu", "us"})
	wantNames(t, "LabelValues(tier)", table.LabelValues("tier"), []string{"db", "web"})
	got := table.SeriesByLabel("region", "us")
	want := []string{webUS.ID, dbUS.ID}
	sort.Strings(want)
	wantNames(t, "SeriesByLabel(region, us)", got, want)
	if got := table.SeriesByLabel("region", "apac"); len(got) != 0 {
		t.Fatalf("SeriesByLabel(region, apac) = %v, want none", got)
	}
	if _, ok := table.Series(euro.ID); !ok {
		t.Fatalf("Series(eu) missing, want it registered")
	}
	if got := table.Cardinality(); got != (impl.CardinalitySummary{
		Series: 3, Capacity: 12, Headroom: 9, LabelNames: 2, LabelValues: 4, Revision: 3,
	}) {
		t.Fatalf("Cardinality() = %+v, want four distinct label values", got)
	}
}

func TestRejectMalformedSeries(t *testing.T) {
	table := newCap(t)
	if _, err := table.RegisterSeries(impl.SeriesSpec{
		Name: "", Labels: []impl.Label{{Name: "zone", Value: "a"}},
	}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterSeries with an empty name = %v, want ErrArgument", err)
	}
	if _, err := table.RegisterSeries(impl.SeriesSpec{Name: "job"}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterSeries without labels = %v, want ErrArgument", err)
	}
	if _, err := table.RegisterSeries(impl.SeriesSpec{
		Name: "job", Labels: []impl.Label{{Name: "", Value: "a"}},
	}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterSeries with an empty label name = %v, want ErrArgument", err)
	}
	if _, err := table.RegisterSeries(impl.SeriesSpec{
		Name: "job", Labels: []impl.Label{{Name: "zone", Value: ""}},
	}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterSeries with an empty label value = %v, want ErrArgument", err)
	}
	if _, err := table.RegisterSeries(impl.SeriesSpec{
		Name: "job", Labels: []impl.Label{{Name: "zone", Value: "a"}, {Name: "zone", Value: "b"}},
	}); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterSeries with a repeated label name = %v, want ErrArgument", err)
	}
	if _, err := table.RegisterSeries(impl.SeriesSpec{
		Name: "job",
		Labels: []impl.Label{
			{Name: "zone", Value: "a"}, {Name: "tier", Value: "web"},
			{Name: "shard", Value: "1"}, {Name: "cell", Value: "x"},
		},
	}); !errors.Is(err, impl.ErrLabelLimit) {
		t.Fatalf("RegisterSeries above the label bound = %v, want ErrLabelLimit", err)
	}
	spec := impl.SeriesSpec{Name: "job", Labels: []impl.Label{{Name: "zone", Value: "a"}}}
	if _, err := table.RegisterSeries(spec); err != nil {
		t.Fatalf("RegisterSeries: %v", err)
	}
	if _, err := table.RegisterSeries(spec); !errors.Is(err, impl.ErrDuplicateSeries) {
		t.Fatalf("repeated RegisterSeries = %v, want ErrDuplicateSeries", err)
	}
	if got := table.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if got := table.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want accepted writes only", got)
	}
	if got := table.SeriesIDs(); len(got) != 1 {
		t.Fatalf("SeriesIDs() = %v, want one series", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectUnknownSeries(t *testing.T) {
	table := newCap(t)
	if _, ok := table.Series("ghost"); ok {
		t.Fatalf("Series(ghost) = ok, want unknown")
	}
	if _, err := table.Touch("ghost"); !errors.Is(err, impl.ErrUnknownSeries) {
		t.Fatalf("Touch(ghost) = %v, want ErrUnknownSeries", err)
	}
	if err := table.Retire("ghost"); !errors.Is(err, impl.ErrUnknownSeries) {
		t.Fatalf("Retire(ghost) = %v, want ErrUnknownSeries", err)
	}
	if got := table.LabelValues("zone"); len(got) != 0 {
		t.Fatalf("LabelValues(zone) = %v, want none", got)
	}
	if got := table.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if got := table.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it alone", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSweeps(t *testing.T) {
	table := newCap(t)
	first := mustRegister(t, table, "job", impl.Label{Name: "zone", Value: "a"})
	mustRegister(t, table, "job", impl.Label{Name: "zone", Value: "b"})
	if _, err := table.Sweep(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Sweep(0) = %v, want ErrArgument", err)
	}
	if _, err := table.Sweep(10); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Sweep beyond the newest tick = %v, want ErrArgument", err)
	}
	report, err := table.Sweep(2)
	if err != nil {
		t.Fatalf("Sweep(2): %v", err)
	}
	checkScanned(t, report.Scanned, testCapConfig().MaxScan)
	if report.Dropped != 1 || report.After != 1 {
		t.Fatalf("Sweep(2) = %+v, want the first series dropped", report)
	}
	if _, ok := table.Series(first.ID); ok {
		t.Fatalf("Series(first) = ok, want the swept series gone")
	}
	if _, err := table.Sweep(2); !errors.Is(err, impl.ErrSweepOrder) {
		t.Fatalf("repeated Sweep(2) = %v, want ErrSweepOrder", err)
	}
	if _, err := table.Sweep(1); !errors.Is(err, impl.ErrSweepOrder) {
		t.Fatalf("backward Sweep(1) = %v, want ErrSweepOrder", err)
	}
	if got := table.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := table.Stats().Sweeps; got != 1 {
		t.Fatalf("Stats().Sweeps = %d, want 1", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSeriesQuota(t *testing.T) {
	table := newCap(t)
	for i := 0; i < 12; i++ {
		mustRegister(t, table, "job", impl.Label{Name: "zone", Value: "z" + string(rune('a'+i))})
	}
	if _, err := table.RegisterSeries(impl.SeriesSpec{
		Name: "job", Labels: []impl.Label{{Name: "zone", Value: "zz"}},
	}); !errors.Is(err, impl.ErrSeriesLimit) {
		t.Fatalf("RegisterSeries past the quota = %v, want ErrSeriesLimit", err)
	}
	removed := table.SeriesIDs()[0]
	if err := table.Retire(removed); err != nil {
		t.Fatalf("Retire: %v", err)
	}
	view := mustRegister(t, table, "job", impl.Label{Name: "zone", Value: "zz"})
	if view.Ordinal != 13 || view.Revision != 14 {
		t.Fatalf("RegisterSeries after retire = %+v, want ordinal 13 at revision 14", view)
	}
	stats := table.Stats()
	if stats.Series != 12 || stats.Registers != 13 || stats.Retires != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want a full table after one retirement", stats)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSweepRespectsBatch(t *testing.T) {
	table := newCap(t)
	for i := 0; i < 6; i++ {
		mustRegister(t, table, "job", impl.Label{Name: "zone", Value: "z" + string(rune('0'+i))})
	}
	first, err := table.Sweep(7)
	if err != nil {
		t.Fatalf("Sweep(7): %v", err)
	}
	if first != (impl.SweepReport{Watermark: 7, Before: 6, After: 4, Dropped: 2, Revision: 7}) {
		t.Fatalf("Sweep(7) = %+v, want the first batch", first)
	}
	second, err := table.Sweep(8)
	if err != nil {
		t.Fatalf("Sweep(8): %v", err)
	}
	if second.Dropped != 2 || second.After != 2 || second.Revision != 8 {
		t.Fatalf("Sweep(8) = %+v, want the second batch", second)
	}
	third, err := table.Sweep(9)
	if err != nil {
		t.Fatalf("Sweep(9): %v", err)
	}
	if third.Dropped != 2 || third.After != 0 || third.Revision != 9 {
		t.Fatalf("Sweep(9) = %+v, want the last batch", third)
	}
	if got := table.Summary(); got != (impl.Summary{Revision: 9}) {
		t.Fatalf("Summary() = %+v, want an empty table at revision 9", got)
	}
	if got := table.LabelNames(); len(got) != 0 {
		t.Fatalf("LabelNames() = %v, want the label index released", got)
	}
	if got := table.Headroom(); got != 12 {
		t.Fatalf("Headroom() = %d, want the full quota back", got)
	}
	if got := table.Stats().Evicted; got != 6 {
		t.Fatalf("Stats().Evicted = %d, want 6", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsCardinality(t *testing.T) {
	source := newCap(t)
	first := mustRegister(t, source, "job", impl.Label{Name: "zone", Value: "a"})
	second := mustRegister(t, source, "job", impl.Label{Name: "zone", Value: "b"})
	mustRegister(t, source, "job", impl.Label{Name: "zone", Value: "c"})
	if _, err := source.Touch(first.ID); err != nil {
		t.Fatalf("Touch: %v", err)
	}
	if err := source.Retire(second.ID); err != nil {
		t.Fatalf("Retire: %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewMetricCardinalityCap(impl.Config{
		MaxSeries:  20,
		MaxLabels:  4,
		EvictBatch: 3,
		MaxScan:    40,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testCapConfig() {
		t.Fatalf("Config() after restore = %+v, want %+v", got, testCapConfig())
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() after restore = %d, want 5", got)
	}
	if got := fresh.Tick(); got != 4 {
		t.Fatalf("Tick() after restore = %d, want 4", got)
	}
	if got := fresh.SeriesIDs(); len(got) != 2 {
		t.Fatalf("SeriesIDs() after restore = %v, want two series", got)
	}
	wantNames(t, "LabelValues(zone) after restore", fresh.LabelValues("zone"), []string{"a", "c"})
	if got := fresh.Cardinality(); got != (impl.CardinalitySummary{
		Series: 2, Capacity: 12, Headroom: 10, LabelNames: 1, LabelValues: 2, Revision: 5,
	}) {
		t.Fatalf("Cardinality() after restore = %+v, want two series", got)
	}
	stats := fresh.Stats()
	if stats.Registers != 3 || stats.Touches != 1 || stats.Retires != 1 ||
		stats.Restores != 1 || stats.Series != 2 || stats.Revision != 5 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	next := mustRegister(t, fresh, "job", impl.Label{Name: "zone", Value: "d"})
	if next.Ordinal != 4 || next.LastSeen != 5 || next.Revision != 6 {
		t.Fatalf("RegisterSeries after restore = %+v, want ordinal 4 at tick 5", next)
	}
	swept, err := fresh.Sweep(5)
	if err != nil {
		t.Fatalf("Sweep(5): %v", err)
	}
	if swept.Dropped != 2 || swept.After != 1 || swept.Revision != 7 {
		t.Fatalf("Sweep(5) = %+v, want the two cold series dropped", swept)
	}
	wantNames(t, "LabelValues(zone)", fresh.LabelValues("zone"), []string{"d"})
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	source := newCap(t)
	mustRegister(t, source, "job", impl.Label{Name: "zone", Value: "a"})
	mustRegister(t, source, "job", impl.Label{Name: "zone", Value: "b"})
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewMetricCardinalityCap(testCapConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore(valid): %v", err)
	}
	if got := fresh.Generation(); got != 2 {
		t.Fatalf("Generation() after restore = %d, want 2", got)
	}
	payloads := [][]byte{nil, []byte("not-a-cardinality-snapshot"), data[:len(data)/2]}
	for i, payload := range payloads {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != 2 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 2", i, got)
		}
		if got := fresh.SeriesIDs(); len(got) != 2 {
			t.Fatalf("SeriesIDs() after rejected payload %d = %v, want two series", i, got)
		}
		if got := fresh.Stats().Restores; got != 1 {
			t.Fatalf("Stats().Restores after rejected payload %d = %d, want 1", i, got)
		}
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelRegistersOnDistinctSeries(t *testing.T) {
	table := newCap(t)
	values := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	var wg sync.WaitGroup
	failures := make(chan error, len(values))
	for _, value := range values {
		wg.Add(1)
		go func(label string) {
			defer wg.Done()
			if _, err := table.RegisterSeries(impl.SeriesSpec{
				Name:   "job",
				Labels: []impl.Label{{Name: "zone", Value: label}},
			}); err != nil {
				failures <- err
			}
		}(value)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("RegisterSeries: %v", err)
	}
	if got := table.SeriesIDs(); len(got) != 8 {
		t.Fatalf("SeriesIDs() = %v, want eight series", got)
	}
	wantNames(t, "LabelValues(zone)", table.LabelValues("zone"), values)
	stats := table.Stats()
	if stats.Registers != 8 || stats.Rejected != 0 || stats.Series != 8 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want eight registrations at revision 8", stats)
	}
	if got := table.Tick(); got != 8 {
		t.Fatalf("Tick() = %d, want 8", got)
	}
	if got := table.Headroom(); got != 4 {
		t.Fatalf("Headroom() = %d, want 4", got)
	}
	if err := table.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
