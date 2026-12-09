package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-cert-pin-wide"
)

func testTrustConfig() impl.TrustConfig {
	return impl.TrustConfig{
		MaxHosts:       8,
		MaxPinsPerHost: 4,
		MaxVerifyScan:  64,
	}
}

func newStore(t *testing.T) *impl.PinTrustStore {
	t.Helper()
	return impl.NewPinTrustStore(testTrustConfig())
}

func addPin(t *testing.T, store *impl.PinTrustStore, host, material string) impl.PinRecord {
	t.Helper()
	record, err := store.AddPin(host, material)
	if err != nil {
		t.Fatalf("AddPin(%s, %s): %v", host, material, err)
	}
	return record
}

func recordSet(records []impl.PinRecord) map[string]impl.PinRecord {
	set := make(map[string]impl.PinRecord, len(records))
	for _, record := range records {
		set[record.Fingerprint] = record
	}
	return set
}

func TestNewPinTrustStoreReportsEmptyPolicies(t *testing.T) {
	store := newStore(t)
	if got := store.Config(); got != testTrustConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testTrustConfig())
	}
	if _, ok := store.Policy("a.example"); ok {
		t.Fatal("Policy reported a host that was never registered")
	}
	if got := store.LiveCount("a.example"); got != 0 {
		t.Fatalf("LiveCount(a.example) = %d, want 0", got)
	}
	if _, ok := store.Pins("a.example"); ok {
		t.Fatal("Pins reported material for a host that was never registered")
	}
	if hosts := store.Hosts(); len(hosts) != 0 {
		t.Fatalf("Hosts() = %v, want no hosts", hosts)
	}
	if got := store.Stats(); got != (impl.TrustStats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if store.Generation() != 0 {
		t.Fatalf("Generation() = %d, want 0 on an empty store", store.Generation())
	}
	record := addPin(t, store, "a.example", "pin-alpha")
	if record.Fingerprint == "" || record.Fingerprint == "pin-alpha" {
		t.Fatalf("PinRecord = %+v, want an opaque fingerprint", record)
	}
	if record.State != impl.PinLive || record.Generation != 1 {
		t.Fatalf("PinRecord = %+v, want one live material at revision 1", record)
	}
	policy, ok := store.Policy("a.example")
	if !ok || policy.Host != "a.example" || policy.Generation != 1 || policy.Live != 1 || policy.Retired != 0 {
		t.Fatalf("Policy(a.example) = %+v/%v, want one live material", policy, ok)
	}
	stats := store.Stats()
	if stats.Hosts != 1 || stats.Live != 1 || stats.Retired != 0 || stats.Added != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one stored material", stats)
	}
	if store.Generation() != 1 {
		t.Fatalf("Generation() = %d, want 1 after the first write", store.Generation())
	}
}

func TestReconfigureShrinksPerHostPinBudget(t *testing.T) {
	store := newStore(t)
	tight := impl.TrustConfig{MaxHosts: 8, MaxPinsPerHost: 2, MaxVerifyScan: 64}
	if err := store.Reconfigure(tight); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if got := store.Config(); got != tight {
		t.Fatalf("Config() = %+v, want %+v", got, tight)
	}
	addPin(t, store, "a.example", "pin-1")
	addPin(t, store, "a.example", "pin-2")
	if _, err := store.AddPin("a.example", "pin-3"); !errors.Is(err, impl.ErrPinPerHostLimit) {
		t.Fatalf("AddPin past the configured per-host budget = %v, want ErrPinPerHostLimit", err)
	}
	stats := store.Stats()
	if stats.Live != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two live materials and one rejection", stats)
	}
	policy, ok := store.Policy("a.example")
	if !ok || policy.Live != 2 || policy.Retired != 0 {
		t.Fatalf("Policy(a.example) = %+v/%v, want two live materials", policy, ok)
	}
}

func TestReconfigureWidensHostCapacity(t *testing.T) {
	cfg := testTrustConfig()
	cfg.MaxHosts = 2
	store := impl.NewPinTrustStore(cfg)
	addPin(t, store, "one.example", "pin-1")
	addPin(t, store, "two.example", "pin-2")
	if _, err := store.AddPin("three.example", "pin-3"); !errors.Is(err, impl.ErrHostLimit) {
		t.Fatalf("AddPin past the host capacity = %v, want ErrHostLimit", err)
	}
	wider := cfg
	wider.MaxHosts = 4
	if err := store.Reconfigure(wider); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if got := store.Config(); got != wider {
		t.Fatalf("Config() = %+v, want %+v", got, wider)
	}
	addPin(t, store, "three.example", "pin-3")
	if hosts := store.Hosts(); len(hosts) != 3 {
		t.Fatalf("Hosts() = %v, want three hosts", hosts)
	}
	stats := store.Stats()
	if stats.Hosts != 3 || stats.Live != 3 || stats.Rejected != 1 || stats.Added != 3 {
		t.Fatalf("Stats() = %+v, want three stored materials and one rejection", stats)
	}
	if store.Generation() != 3 {
		t.Fatalf("Generation() = %d, want 3 after three writes", store.Generation())
	}
}

func TestAddPinActivatesPolicyMaterial(t *testing.T) {
	store := newStore(t)
	first := addPin(t, store, "a.example", "pin-1")
	second := addPin(t, store, "a.example", "pin-2")
	if first.Generation != 1 || second.Generation != 2 {
		t.Fatalf("pin revisions = %d/%d, want 1 then 2", first.Generation, second.Generation)
	}
	policy, ok := store.Policy("a.example")
	if !ok || policy.Generation != 2 || policy.Live != 2 || policy.Retired != 0 {
		t.Fatalf("Policy(a.example) = %+v/%v, want two live materials at revision 2", policy, ok)
	}
	if got := store.LiveCount("a.example"); got != 2 {
		t.Fatalf("LiveCount(a.example) = %d, want 2", got)
	}
	records, ok := store.Pins("a.example")
	if !ok || len(records) != 2 {
		t.Fatalf("Pins(a.example) = %v/%v, want two records", records, ok)
	}
	set := recordSet(records)
	for _, record := range []impl.PinRecord{first, second} {
		stored, found := set[record.Fingerprint]
		if !found || stored.State != impl.PinLive {
			t.Fatalf("Pins(a.example) missing live record %+v: %+v", record, set)
		}
	}
	stats := store.Stats()
	if stats.Added != 2 || stats.Live != 2 || stats.Retired != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two live materials", stats)
	}
	if store.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2 after two writes", store.Generation())
	}
}

func TestVerifyAcceptsLiveMaterial(t *testing.T) {
	store := newStore(t)
	first := addPin(t, store, "a.example", "pin-1")
	addPin(t, store, "a.example", "pin-2")
	verdict, err := store.Verify("a.example", "pin-1")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !verdict.Accepted || verdict.Reason != "" {
		t.Fatalf("Verify(pin-1) = %+v, want an acceptance", verdict)
	}
	if verdict.Fingerprint != first.Fingerprint {
		t.Fatalf("Verify(pin-1).Fingerprint = %q, want %q", verdict.Fingerprint, first.Fingerprint)
	}
	if verdict.Generation != 2 {
		t.Fatalf("Verify(pin-1).Generation = %d, want policy revision 2", verdict.Generation)
	}
	if verdict.Comparisons < 1 || verdict.Comparisons > 64 {
		t.Fatalf("Verify(pin-1).Comparisons = %d, want between 1 and 64", verdict.Comparisons)
	}
	second, err := store.Verify("a.example", "pin-2")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !second.Accepted || second.Generation != 2 {
		t.Fatalf("Verify(pin-2) = %+v, want an acceptance at revision 2", second)
	}
	stats := store.Stats()
	if stats.Verifications != 2 || stats.Accepted != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two acceptances", stats)
	}
	if stats.Comparisons != uint64(verdict.Comparisons+second.Comparisons) {
		t.Fatalf("Stats().Comparisons = %d, want %d", stats.Comparisons, verdict.Comparisons+second.Comparisons)
	}
}

func TestRotateRetiresPreviousAndPromotesMaterial(t *testing.T) {
	store := newStore(t)
	addPin(t, store, "a.example", "pin-1")
	addPin(t, store, "a.example", "pin-2")
	policy, err := store.Rotate("a.example", "pin-3")
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if policy.Host != "a.example" || policy.Generation != 3 || policy.Live != 1 || policy.Retired != 2 {
		t.Fatalf("Rotate(a.example) = %+v, want one live and two retired at revision 3", policy)
	}
	old, err := store.Verify("a.example", "pin-1")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if old.Accepted || old.Reason != impl.ReasonRetired || old.Generation != 3 {
		t.Fatalf("Verify(pin-1) after rotation = %+v, want a retirement at revision 3", old)
	}
	current, err := store.Verify("a.example", "pin-3")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !current.Accepted || current.Generation != 3 {
		t.Fatalf("Verify(pin-3) = %+v, want an acceptance at revision 3", current)
	}
	stats := store.Stats()
	if stats.Rotations != 1 || stats.Live != 1 || stats.Retired != 2 || stats.Accepted != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one rotation and one retired rejection", stats)
	}
	if store.Generation() != 3 {
		t.Fatalf("Generation() = %d, want 3 after two additions and one rotation", store.Generation())
	}
}

func TestRetirePinNarrowsLivePolicy(t *testing.T) {
	store := newStore(t)
	addPin(t, store, "a.example", "pin-1")
	addPin(t, store, "a.example", "pin-2")
	if err := store.RetirePin("a.example", "pin-1"); err != nil {
		t.Fatalf("RetirePin: %v", err)
	}
	policy, ok := store.Policy("a.example")
	if !ok || policy.Generation != 3 || policy.Live != 1 || policy.Retired != 1 {
		t.Fatalf("Policy(a.example) = %+v/%v, want one live and one retired", policy, ok)
	}
	old, err := store.Verify("a.example", "pin-1")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if old.Accepted || old.Reason != impl.ReasonRetired {
		t.Fatalf("Verify(pin-1) = %+v, want a retired material", old)
	}
	current, err := store.Verify("a.example", "pin-2")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !current.Accepted || current.Generation != 3 {
		t.Fatalf("Verify(pin-2) = %+v, want an acceptance at revision 3", current)
	}
	if err := store.RetirePin("a.example", "pin-1"); !errors.Is(err, impl.ErrPinMissing) {
		t.Fatalf("repeated RetirePin = %v, want ErrPinMissing", err)
	}
	if err := store.RetireHost("a.example"); err != nil {
		t.Fatalf("RetireHost: %v", err)
	}
	policy, ok = store.Policy("a.example")
	if !ok || policy.Generation != 4 || policy.Live != 0 || policy.Retired != 2 {
		t.Fatalf("Policy(a.example) after RetireHost = %+v/%v, want nothing live", policy, ok)
	}
	last, err := store.Verify("a.example", "pin-2")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if last.Accepted || last.Reason != impl.ReasonRetired {
		t.Fatalf("Verify(pin-2) after RetireHost = %+v, want a retired material", last)
	}
	stats := store.Stats()
	if stats.Live != 0 || stats.Retired != 2 || stats.Accepted != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want nothing live and three rejections", stats)
	}
}

func TestAddPinRejectsEmptyHostOrMaterial(t *testing.T) {
	store := newStore(t)
	cases := [][2]string{
		{"", "pin-1"},
		{"a.example", ""},
	}
	for _, item := range cases {
		if _, err := store.AddPin(item[0], item[1]); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("AddPin(%q, %q) = %v, want ErrInvalidRequest", item[0], item[1], err)
		}
	}
	stats := store.Stats()
	if stats.Rejected != 2 || stats.Hosts != 0 || stats.Live != 0 {
		t.Fatalf("Stats() = %+v, want two rejections and no policy", stats)
	}
	if hosts := store.Hosts(); len(hosts) != 0 {
		t.Fatalf("Hosts() = %v, want no hosts", hosts)
	}
}

func TestAddPinRejectsDuplicateMaterial(t *testing.T) {
	store := newStore(t)
	first := addPin(t, store, "a.example", "pin-1")
	if _, err := store.AddPin("a.example", "pin-1"); !errors.Is(err, impl.ErrPinDuplicate) {
		t.Fatalf("duplicate AddPin = %v, want ErrPinDuplicate", err)
	}
	records, ok := store.Pins("a.example")
	if !ok || len(records) != 1 || records[0].Fingerprint != first.Fingerprint {
		t.Fatalf("Pins(a.example) = %v/%v, want the single original record", records, ok)
	}
	stats := store.Stats()
	if stats.Added != 1 || stats.Live != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one addition and one rejection", stats)
	}
	if got := store.LiveCount("a.example"); got != 1 {
		t.Fatalf("LiveCount(a.example) = %d, want 1", got)
	}
}

func TestVerifyRejectsUnknownHostAndRetiredMaterial(t *testing.T) {
	store := newStore(t)
	if _, err := store.Verify("missing.example", "pin-1"); !errors.Is(err, impl.ErrHostMissing) {
		t.Fatalf("Verify for an unknown host = %v, want ErrHostMissing", err)
	}
	addPin(t, store, "a.example", "pin-1")
	addPin(t, store, "a.example", "pin-2")
	if err := store.RetirePin("a.example", "pin-1"); err != nil {
		t.Fatalf("RetirePin: %v", err)
	}
	retired, err := store.Verify("a.example", "pin-1")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if retired.Accepted || retired.Reason != impl.ReasonRetired {
		t.Fatalf("Verify(pin-1) = %+v, want a retired material", retired)
	}
	unknown, err := store.Verify("a.example", "pin-9")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if unknown.Accepted || unknown.Reason != impl.ReasonMismatch {
		t.Fatalf("Verify(pin-9) = %+v, want a mismatch", unknown)
	}
	stats := store.Stats()
	if stats.Verifications != 3 || stats.Accepted != 0 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want three rejected verifications", stats)
	}
	if stats.Hosts != 1 || stats.Live != 1 || stats.Retired != 1 {
		t.Fatalf("Stats() = %+v, want one host with one live and one retired material", stats)
	}
}

func TestVerifyStaysWithinComparisonBudget(t *testing.T) {
	cfg := testTrustConfig()
	cfg.MaxPinsPerHost = 64
	cfg.MaxVerifyScan = 64
	store := impl.NewPinTrustStore(cfg)
	host := "wide.example"
	for i := 0; i < 40; i++ {
		addPin(t, store, host, fmt.Sprintf("pin-%02d", i))
	}
	if got := store.LiveCount(host); got != 40 {
		t.Fatalf("LiveCount(%s) = %d, want 40", host, got)
	}
	total := 0
	for i := 0; i < 40; i++ {
		verdict, err := store.Verify(host, fmt.Sprintf("pin-%02d", i))
		if err != nil {
			t.Fatalf("Verify(pin-%02d): %v", i, err)
		}
		if !verdict.Accepted || verdict.Generation != 40 {
			t.Fatalf("Verify(pin-%02d) = %+v, want an acceptance at revision 40", i, verdict)
		}
		if verdict.Comparisons < 1 || verdict.Comparisons > cfg.MaxVerifyScan {
			t.Fatalf("Verify(pin-%02d).Comparisons = %d, want between 1 and %d", i, verdict.Comparisons, cfg.MaxVerifyScan)
		}
		total += verdict.Comparisons
	}
	stats := store.Stats()
	if stats.Verifications != 40 || stats.Accepted != 40 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want forty acceptances", stats)
	}
	if stats.Comparisons != uint64(total) {
		t.Fatalf("Stats().Comparisons = %d, want %d", stats.Comparisons, total)
	}
	if total > 40*cfg.MaxVerifyScan {
		t.Fatalf("total comparisons = %d, want at most %d", total, 40*cfg.MaxVerifyScan)
	}
}

func TestCompactionDropsRetiredMaterialsWithinBudget(t *testing.T) {
	cfg := testTrustConfig()
	cfg.MaxPinsPerHost = 64
	store := impl.NewPinTrustStore(cfg)
	host := "compact.example"
	addPin(t, store, host, "pin-live")
	for i := 0; i < 30; i++ {
		material := fmt.Sprintf("pin-retired-%02d", i)
		addPin(t, store, host, material)
		if err := store.RetirePin(host, material); err != nil {
			t.Fatalf("RetirePin(%s): %v", material, err)
		}
	}
	before := store.PinSummary()
	if before.Hosts != 1 || before.Stored != 31 || before.Live != 1 || before.Retired != 30 {
		t.Fatalf("PinSummary() = %+v, want 31 stored with 30 retired", before)
	}
	report, err := store.Compact()
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if report.Before != 31 || report.After != 1 || report.Dropped != 30 {
		t.Fatalf("Compact() = %+v, want 31 folded into one live record", report)
	}
	if report.Generation != store.Generation() || store.Generation() != 62 {
		t.Fatalf("compaction revision = %d, store generation = %d, want 62", report.Generation, store.Generation())
	}
	if got := store.LastCompaction(); got != report {
		t.Fatalf("LastCompaction() = %+v, want %+v", got, report)
	}
	after := store.PinSummary()
	if after.Hosts != 1 || after.Stored != 1 || after.Live != 1 || after.Retired != 0 {
		t.Fatalf("PinSummary() after compaction = %+v, want one live record", after)
	}
	if got := store.LiveCount(host); got != 1 {
		t.Fatalf("LiveCount(%s) = %d, want 1", host, got)
	}
	verdict, err := store.Verify(host, "pin-live")
	if err != nil {
		t.Fatalf("Verify after compaction: %v", err)
	}
	if !verdict.Accepted {
		t.Fatalf("Verify(pin-live) after compaction = %+v, want an acceptance", verdict)
	}
	stats := store.Stats()
	if stats.Compactions != 1 || stats.Live != 1 || stats.Retired != 0 || stats.Added != 31 {
		t.Fatalf("Stats() = %+v, want one compaction and one live material", stats)
	}
	addPin(t, store, host, "pin-next")
	if got := store.LiveCount(host); got != 2 {
		t.Fatalf("LiveCount(%s) after a new addition = %d, want 2", host, got)
	}
}

func TestCheckpointRoundTripKeepsPolicyVerifiable(t *testing.T) {
	store := newStore(t)
	addPin(t, store, "a.example", "pin-1")
	addPin(t, store, "a.example", "pin-2")
	if _, err := store.Rotate("a.example", "pin-3"); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	data, err := store.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewPinTrustStore(impl.TrustConfig{MaxHosts: 4, MaxPinsPerHost: 8, MaxVerifyScan: 16})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	policy, ok := fresh.Policy("a.example")
	if !ok || policy.Generation != 3 || policy.Live != 1 || policy.Retired != 2 {
		t.Fatalf("Policy(a.example) after restore = %+v/%v, want one live and two retired", policy, ok)
	}
	records, ok := fresh.Pins("a.example")
	if !ok || len(records) != 3 {
		t.Fatalf("Pins(a.example) after restore = %v/%v, want three records", records, ok)
	}
	current, err := fresh.Verify("a.example", "pin-3")
	if err != nil {
		t.Fatalf("Verify after restore: %v", err)
	}
	if !current.Accepted || current.Generation != 3 {
		t.Fatalf("Verify(pin-3) after restore = %+v, want an acceptance at revision 3", current)
	}
	old, err := fresh.Verify("a.example", "pin-1")
	if err != nil {
		t.Fatalf("Verify after restore: %v", err)
	}
	if old.Accepted || old.Reason != impl.ReasonRetired {
		t.Fatalf("Verify(pin-1) after restore = %+v, want a retired material", old)
	}
	addPin(t, fresh, "a.example", "pin-4")
	policy, ok = fresh.Policy("a.example")
	if !ok || policy.Generation != 4 || policy.Live != 2 || policy.Retired != 2 {
		t.Fatalf("Policy(a.example) after a new addition = %+v/%v, want two live and two retired", policy, ok)
	}
	stats := fresh.Stats()
	if stats.Hosts != 1 || stats.Added != 4 || stats.Rotations != 1 || stats.Live != 2 || stats.Retired != 2 || stats.Restores != 1 {
		t.Fatalf("Stats() after restore and addition = %+v, want one restored host", stats)
	}
}

func TestPinCheckpointRejectsUnreadablePayload(t *testing.T) {
	store := newStore(t)
	addPin(t, store, "a.example", "pin-1")
	addPin(t, store, "a.example", "pin-2")
	if err := store.RetirePin("a.example", "pin-1"); err != nil {
		t.Fatalf("RetirePin: %v", err)
	}
	good, err := store.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	payloads := [][]byte{
		nil,
		[]byte("not-a-pin-store-snapshot"),
		good[:len(good)/2],
		good[:len(good)-1],
	}
	for i, payload := range payloads {
		if err := store.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrBadSnapshot", i, len(payload), err)
		}
		policy, ok := store.Policy("a.example")
		if !ok || policy.Generation != 3 || policy.Live != 1 || policy.Retired != 1 {
			t.Fatalf("Policy(a.example) after rejected payload %d = %+v/%v, want the live policy unchanged", i, policy, ok)
		}
	}
	current, err := store.Verify("a.example", "pin-2")
	if err != nil {
		t.Fatalf("Verify after rejected payloads: %v", err)
	}
	if !current.Accepted || current.Generation != 3 {
		t.Fatalf("Verify(pin-2) after rejected payloads = %+v, want the store still usable", current)
	}
	old, err := store.Verify("a.example", "pin-1")
	if err != nil {
		t.Fatalf("Verify after rejected payloads: %v", err)
	}
	if old.Accepted || old.Reason != impl.ReasonRetired {
		t.Fatalf("Verify(pin-1) after rejected payloads = %+v, want a retired material", old)
	}
	if stats := store.Stats(); stats.Restores != 0 {
		t.Fatalf("Stats().Restores = %d, want no successful restore", stats.Restores)
	}
}

func TestParallelVerificationsOnDistinctHosts(t *testing.T) {
	store := newStore(t)
	hosts := []string{"one.example", "two.example", "three.example", "four.example", "five.example", "six.example"}
	for i, host := range hosts {
		addPin(t, store, host, fmt.Sprintf("pin-%d", i))
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(hosts))
	for i, host := range hosts {
		wg.Add(1)
		go func(index int, name string) {
			defer wg.Done()
			verdict, err := store.Verify(name, fmt.Sprintf("pin-%d", index))
			if err != nil {
				failures <- err
				return
			}
			if !verdict.Accepted || verdict.Generation != 1 {
				failures <- fmt.Errorf("Verify(%s) = %+v, want an acceptance at revision 1", name, verdict)
			}
		}(i, host)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Verify: %v", err)
	}
	for _, host := range hosts {
		if got := store.LiveCount(host); got != 1 {
			t.Fatalf("LiveCount(%s) = %d, want 1", host, got)
		}
	}
	stats := store.Stats()
	if stats.Hosts != 6 || stats.Live != 6 || stats.Verifications != 6 || stats.Accepted != 6 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want six acceptances on six hosts", stats)
	}
	if store.Generation() != 6 {
		t.Fatalf("Generation() = %d, want 6 after six writes", store.Generation())
	}
}
