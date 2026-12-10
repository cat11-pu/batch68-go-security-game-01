package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-secoc-freshness"
)

const (
	secocKeyOne = "key-gen-one"
	secocKeyTwo = "key-gen-two"
)

func testSecOCConfig() impl.Config {
	return impl.Config{
		MaxECUs:       6,
		MaxWindow:     16,
		MaxKeyHistory: 3,
		MaxScan:       32,
	}
}

func newSecOCGuard(t *testing.T) *impl.SecOCFreshnessGuard {
	t.Helper()
	return impl.NewSecOCFreshnessGuard(testSecOCConfig())
}

func mustProvision(t *testing.T, guard *impl.SecOCFreshnessGuard, ecuID, keyID string, generation uint64) impl.KeyView {
	t.Helper()
	view, err := guard.ProvisionKey(ecuID, keyID, generation)
	if err != nil {
		t.Fatalf("ProvisionKey(%s): %v", ecuID, err)
	}
	return view
}

func mustRotateKey(t *testing.T, guard *impl.SecOCFreshnessGuard, ecuID, keyID string, generation uint64) impl.KeyView {
	t.Helper()
	view, err := guard.RotateKey(ecuID, keyID, generation)
	if err != nil {
		t.Fatalf("RotateKey(%s, %d): %v", ecuID, generation, err)
	}
	return view
}

func mustBeginFrame(t *testing.T, guard *impl.SecOCFreshnessGuard, ecuID string, counter uint64, mac string, generation uint64) impl.BeginView {
	t.Helper()
	view, err := guard.BeginFrame(ecuID, counter, mac, generation)
	if err != nil {
		t.Fatalf("BeginFrame(%s, %d): %v", ecuID, counter, err)
	}
	if view.BeginID == "" {
		t.Fatalf("BeginFrame(%s, %d) returned an empty handle", ecuID, counter)
	}
	return view
}

func mustCommitFrame(t *testing.T, guard *impl.SecOCFreshnessGuard, begin impl.BeginView, generation uint64) impl.ReceiveReceipt {
	t.Helper()
	receipt, err := guard.CommitFrame(begin.BeginID, generation)
	if err != nil {
		t.Fatalf("CommitFrame(%s): %v", begin.BeginID, err)
	}
	return receipt
}

func mustReceiveFrame(t *testing.T, guard *impl.SecOCFreshnessGuard, ecuID string, counter uint64, mac string, generation uint64) impl.ReceiveReceipt {
	t.Helper()
	receipt, err := guard.ReceiveFrame(ecuID, counter, mac, generation)
	if err != nil {
		t.Fatalf("ReceiveFrame(%s, %d): %v", ecuID, counter, err)
	}
	return receipt
}

func checkSecOCScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantSecOCStrings(t *testing.T, what string, got, want []string) {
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

func TestNewSecOCGuardReportsEmptyState(t *testing.T) {
	guard := impl.NewSecOCFreshnessGuard(testSecOCConfig())
	if got := guard.Config(); got != testSecOCConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testSecOCConfig())
	}
	if got := guard.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := guard.ECUCount(); got != 0 {
		t.Fatalf("ECUCount() = %d, want 0", got)
	}
	if got := guard.ECUs(); len(got) != 0 {
		t.Fatalf("ECUs() = %v, want none", got)
	}
	if view, ok := guard.ECUState("ecu1"); ok || view.ECUID != "" {
		t.Fatalf("ECU(ecu1) = %+v/%v, want no ECU", view, ok)
	}
	if got := guard.KeyHistory("ecu1"); len(got) != 0 {
		t.Fatalf("KeyHistory(ecu1) = %v, want none", got)
	}
	if got := guard.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() = %d, want 0", got)
	}
	if view, ok := guard.Begin("b1"); ok || view.BeginID != "" {
		t.Fatalf("Begin(b1) = %+v/%v, want none", view, ok)
	}
	if guard.Received("ecu1", 1) {
		t.Fatalf("Received(ecu1, 1) = true, want false")
	}
	if got := guard.ReceivedCount("ecu1"); got != 0 {
		t.Fatalf("ReceivedCount(ecu1) = %d, want 0", got)
	}
	if view, ok := guard.Window("ecu1"); ok || view.ECUID != "" {
		t.Fatalf("Window(ecu1) = %+v/%v, want none", view, ok)
	}
	if got := guard.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := guard.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := guard.LastReceive(); got != (impl.ReceiveReceipt{}) {
		t.Fatalf("LastReceive() = %+v, want zero", got)
	}
	if got := guard.LastRotation(); got != (impl.KeyView{}) {
		t.Fatalf("LastRotation() = %+v, want zero", got)
	}
	if got := guard.LastResync(); got != (impl.ResyncReceipt{}) {
		t.Fatalf("LastResync() = %+v, want zero", got)
	}
	if got := guard.LastSweep(); got != (impl.SweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate() on an empty guard: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	guard := newSecOCGuard(t)
	mustProvision(t, guard, "ecu1", secocKeyOne, 1)
	mustProvision(t, guard, "ecu2", secocKeyTwo, 1)
	original := guard.Config()
	for _, cfg := range []impl.Config{
		{},
		{MaxECUs: -1, MaxWindow: 16, MaxKeyHistory: 3, MaxScan: 32},
		{MaxECUs: 6, MaxWindow: 0, MaxKeyHistory: 3, MaxScan: 32},
		{MaxECUs: 6, MaxWindow: 16, MaxKeyHistory: 0, MaxScan: 32},
		{MaxECUs: 6, MaxWindow: 16, MaxKeyHistory: 3, MaxScan: 0},
		{MaxECUs: 1, MaxWindow: 16, MaxKeyHistory: 3, MaxScan: 32},
	} {
		if err := guard.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", cfg, err)
		}
	}
	if got := guard.Config(); got != original {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, original)
	}
	wider := impl.Config{
		MaxECUs:       6,
		MaxWindow:     32,
		MaxKeyHistory: 5,
		MaxScan:       48,
	}
	if err := guard.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	if got := guard.Config(); got != wider {
		t.Fatalf("Config() = %+v, want %+v", got, wider)
	}
	mustProvision(t, guard, "ecu3", secocKeyOne, 1)
	stats := guard.Stats()
	if stats.Provisioned != 3 || stats.Rejected != 6 || stats.ECUs != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three ECUs and six rejections", stats)
	}
	if got := guard.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestProvisionAndRotateKeys(t *testing.T) {
	guard := newSecOCGuard(t)
	provisioned := mustProvision(t, guard, "ecu1", secocKeyOne, 1)
	if provisioned != (impl.KeyView{ECUID: "ecu1", KeyID: secocKeyOne, KeyGeneration: 1, Revision: 1}) {
		t.Fatalf("ProvisionKey = %+v, want the first key generation at revision 1", provisioned)
	}
	if view, ok := guard.ECUState("ecu1"); !ok || view != (impl.ECUView{
		ECUID: "ecu1", KeyID: secocKeyOne, KeyGeneration: 1, Revision: 1,
	}) {
		t.Fatalf("ECU(ecu1) = %+v/%v, want the fresh ECU", view, ok)
	}
	if got := guard.KeyHistory("ecu1"); len(got) != 0 {
		t.Fatalf("KeyHistory(ecu1) = %v, want none", got)
	}
	rotated := mustRotateKey(t, guard, "ecu1", secocKeyTwo, 1)
	if rotated != (impl.KeyView{ECUID: "ecu1", KeyID: secocKeyTwo, KeyGeneration: 2, Revision: 2}) {
		t.Fatalf("RotateKey = %+v, want the second key generation at revision 2", rotated)
	}
	if got := guard.LastRotation(); got != rotated {
		t.Fatalf("LastRotation() = %+v, want %+v", got, rotated)
	}
	wantSecOCStrings(t, "KeyHistory(ecu1)", guard.KeyHistory("ecu1"), []string{secocKeyOne})
	if view, ok := guard.ECUState("ecu1"); !ok || view.KeyID != secocKeyTwo || view.KeyGeneration != 2 || view.Revision != 2 {
		t.Fatalf("ECU(ecu1) = %+v/%v, want the rotated key", view, ok)
	}
	stats := guard.Stats()
	if stats.Provisioned != 1 || stats.Rotations != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one provision and one rotation", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBeginAndCommitAcceptFrame(t *testing.T) {
	guard := newSecOCGuard(t)
	mustProvision(t, guard, "ecu1", secocKeyOne, 1)
	begin := mustBeginFrame(t, guard, "ecu1", 100, secocKeyOne, 1)
	if begin != (impl.BeginView{
		BeginID: begin.BeginID, ECUID: "ecu1", Counter: 100, KeyGeneration: 1, Revision: 2,
	}) {
		t.Fatalf("BeginFrame = %+v, want an open phase at revision 2", begin)
	}
	if view, ok := guard.Begin(begin.BeginID); !ok || view != begin {
		t.Fatalf("Begin() = %+v/%v, want %+v", view, ok, begin)
	}
	if got := guard.PendingCount(); got != 1 {
		t.Fatalf("PendingCount() = %d, want 1", got)
	}
	receipt := mustCommitFrame(t, guard, begin, 1)
	if receipt != (impl.ReceiveReceipt{
		ECUID: "ecu1", Counter: 100, KeyGeneration: 1, Advanced: true, Revision: 3,
	}) {
		t.Fatalf("CommitFrame = %+v, want the first counter at revision 3", receipt)
	}
	if got := guard.LastReceive(); got != receipt {
		t.Fatalf("LastReceive() = %+v, want %+v", got, receipt)
	}
	if got := guard.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() = %d, want 0", got)
	}
	if !guard.Received("ecu1", 100) {
		t.Fatalf("Received(ecu1, 100) = false, want true")
	}
	if got := guard.ReceivedCount("ecu1"); got != 1 {
		t.Fatalf("ReceivedCount(ecu1) = %d, want 1", got)
	}
	if view, ok := guard.Window("ecu1"); !ok || view != (impl.WindowView{
		ECUID: "ecu1", KeyGeneration: 1, Low: 85, High: 100, Entries: 1, Revision: 3,
	}) {
		t.Fatalf("Window(ecu1) = %+v/%v, want the fresh window", view, ok)
	}
	if got := guard.Summary(); got != (impl.Summary{ECUs: 1, Frames: 1, Pending: 0, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want one accepted frame", got)
	}
	stats := guard.Stats()
	if stats.Begins != 1 || stats.Commits != 1 || stats.Rejected != 0 || stats.Frames != 1 {
		t.Fatalf("Stats() = %+v, want one two-phase acceptance", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOutOfOrderCountersInsideWindow(t *testing.T) {
	guard := newSecOCGuard(t)
	mustProvision(t, guard, "ecu1", secocKeyOne, 1)
	first := mustReceiveFrame(t, guard, "ecu1", 100, secocKeyOne, 1)
	if !first.Advanced || first.Revision != 2 {
		t.Fatalf("ReceiveFrame(100) = %+v, want the first counter at revision 2", first)
	}
	second := mustReceiveFrame(t, guard, "ecu1", 105, secocKeyOne, 1)
	if !second.Advanced || second.Revision != 3 {
		t.Fatalf("ReceiveFrame(105) = %+v, want the high watermark advanced", second)
	}
	third := mustReceiveFrame(t, guard, "ecu1", 102, secocKeyOne, 1)
	if third.Advanced || third.Revision != 4 {
		t.Fatalf("ReceiveFrame(102) = %+v, want an in-window out-of-order frame", third)
	}
	if view, ok := guard.Window("ecu1"); !ok || view != (impl.WindowView{
		ECUID: "ecu1", KeyGeneration: 1, Low: 90, High: 105, Entries: 3, Revision: 4,
	}) {
		t.Fatalf("Window(ecu1) = %+v/%v, want three counters", view, ok)
	}
	if _, err := guard.ReceiveFrame("ecu1", 100, secocKeyOne, 1); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("repeated counter = %v, want ErrReplay", err)
	}
	lowest := mustReceiveFrame(t, guard, "ecu1", 90, secocKeyOne, 1)
	if lowest.Advanced || lowest.Revision != 5 {
		t.Fatalf("ReceiveFrame(90) = %+v, want the low watermark accepted", lowest)
	}
	if _, err := guard.ReceiveFrame("ecu1", 89, secocKeyOne, 1); !errors.Is(err, impl.ErrStaleCounter) {
		t.Fatalf("counter below the window = %v, want ErrStaleCounter", err)
	}
	stats := guard.Stats()
	if stats.Receives != 4 || stats.Rejected != 2 || stats.Frames != 4 {
		t.Fatalf("Stats() = %+v, want four accepted frames and two rejections", stats)
	}
	if got := guard.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRotateKeyAndReceiveNextGeneration(t *testing.T) {
	guard := newSecOCGuard(t)
	mustProvision(t, guard, "ecu1", secocKeyOne, 1)
	mustReceiveFrame(t, guard, "ecu1", 100, secocKeyOne, 1)
	mustRotateKey(t, guard, "ecu1", secocKeyTwo, 1)
	receipt := mustReceiveFrame(t, guard, "ecu1", 101, secocKeyTwo, 2)
	if receipt.KeyGeneration != 2 || !receipt.Advanced || receipt.Revision != 4 {
		t.Fatalf("ReceiveFrame(101) = %+v, want the second key generation", receipt)
	}
	if view, ok := guard.Window("ecu1"); !ok || view.KeyGeneration != 2 || view.High != 101 {
		t.Fatalf("Window(ecu1) = %+v/%v, want the window under generation 2", view, ok)
	}
	stats := guard.Stats()
	if stats.Rotations != 1 || stats.Receives != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one rotation and two accepted frames", stats)
	}
	if got := guard.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestResyncJumpsWindow(t *testing.T) {
	guard := newSecOCGuard(t)
	mustProvision(t, guard, "ecu1", secocKeyOne, 1)
	mustReceiveFrame(t, guard, "ecu1", 10, secocKeyOne, 1)
	receipt, err := guard.Resync("ecu1", 1000, 1)
	if err != nil {
		t.Fatalf("Resync: %v", err)
	}
	if receipt != (impl.ResyncReceipt{ECUID: "ecu1", Counter: 1000, KeyGeneration: 1, Skipped: 990, Revision: 3}) {
		t.Fatalf("Resync = %+v, want a jump of 990 at revision 3", receipt)
	}
	if got := guard.LastResync(); got != receipt {
		t.Fatalf("LastResync() = %+v, want %+v", got, receipt)
	}
	if view, ok := guard.Window("ecu1"); !ok || view != (impl.WindowView{
		ECUID: "ecu1", KeyGeneration: 1, Low: 985, High: 1000, Entries: 1, Revision: 3,
	}) {
		t.Fatalf("Window(ecu1) = %+v/%v, want the resynchronized window", view, ok)
	}
	if !guard.Received("ecu1", 1000) || guard.Received("ecu1", 10) {
		t.Fatalf("Received did not follow the resynchronization")
	}
	if got := guard.ReceivedCount("ecu1"); got != 1 {
		t.Fatalf("ReceivedCount(ecu1) = %d, want 1", got)
	}
	mustReceiveFrame(t, guard, "ecu1", 1001, secocKeyOne, 1)
	stats := guard.Stats()
	if stats.Resyncs != 1 || stats.Receives != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one resynchronization", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadProvisionAndBeginArguments(t *testing.T) {
	guard := newSecOCGuard(t)
	if _, err := guard.ProvisionKey("", secocKeyOne, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ProvisionKey with an empty ECU = %v, want ErrArgument", err)
	}
	if _, err := guard.ProvisionKey("ecu1", "", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ProvisionKey with an empty key = %v, want ErrArgument", err)
	}
	if _, err := guard.ProvisionKey("ecu1", secocKeyOne, 2); !errors.Is(err, impl.ErrKeyGeneration) {
		t.Fatalf("ProvisionKey with a generation above one = %v, want ErrKeyGeneration", err)
	}
	mustProvision(t, guard, "ecu1", secocKeyOne, 1)
	if _, err := guard.ProvisionKey("ecu1", secocKeyTwo, 1); !errors.Is(err, impl.ErrDuplicateECU) {
		t.Fatalf("repeated ProvisionKey = %v, want ErrDuplicateECU", err)
	}
	if _, err := guard.BeginFrame("", 100, secocKeyOne, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginFrame with an empty ECU = %v, want ErrArgument", err)
	}
	if _, err := guard.BeginFrame("ecu1", 0, secocKeyOne, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginFrame with a zero counter = %v, want ErrArgument", err)
	}
	if _, err := guard.BeginFrame("ecu1", 100, "", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginFrame with an empty MAC = %v, want ErrArgument", err)
	}
	if _, err := guard.BeginFrame("ghost", 100, secocKeyOne, 1); !errors.Is(err, impl.ErrUnknownECU) {
		t.Fatalf("BeginFrame for an unknown ECU = %v, want ErrUnknownECU", err)
	}
	if _, err := guard.BeginFrame("ecu1", 100, "wrong-mac", 1); !errors.Is(err, impl.ErrMACMismatch) {
		t.Fatalf("BeginFrame with a wrong MAC = %v, want ErrMACMismatch", err)
	}
	if got := guard.Stats().Rejected; got != 9 {
		t.Fatalf("Stats().Rejected = %d, want 9", got)
	}
	if got := guard.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() = %d, want rejected begins to leave it empty", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadBeginAndCommitState(t *testing.T) {
	guard := newSecOCGuard(t)
	mustProvision(t, guard, "ecu1", secocKeyOne, 1)
	if _, err := guard.BeginFrame("ecu1", 100, secocKeyOne, 2); !errors.Is(err, impl.ErrKeyGeneration) {
		t.Fatalf("BeginFrame with a future generation = %v, want ErrKeyGeneration", err)
	}
	begin := mustBeginFrame(t, guard, "ecu1", 100, secocKeyOne, 1)
	if _, err := guard.BeginFrame("ecu1", 100, secocKeyOne, 1); !errors.Is(err, impl.ErrDuplicateBegin) {
		t.Fatalf("repeated BeginFrame for the same counter = %v, want ErrDuplicateBegin", err)
	}
	if _, err := guard.CommitFrame(begin.BeginID, 2); !errors.Is(err, impl.ErrKeyGeneration) {
		t.Fatalf("CommitFrame with a future generation = %v, want ErrKeyGeneration", err)
	}
	if got := guard.PendingCount(); got != 1 {
		t.Fatalf("PendingCount() = %d, want the rejected commit to leave the phase open", got)
	}
	mustCommitFrame(t, guard, begin, 1)
	if _, err := guard.CommitFrame(begin.BeginID, 1); !errors.Is(err, impl.ErrUnknownBegin) {
		t.Fatalf("repeated CommitFrame = %v, want ErrUnknownBegin", err)
	}
	if err := guard.AbortFrame("ghost"); !errors.Is(err, impl.ErrUnknownBegin) {
		t.Fatalf("AbortFrame for an unknown phase = %v, want ErrUnknownBegin", err)
	}
	stats := guard.Stats()
	if stats.Begins != 1 || stats.Commits != 1 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want one commit and five rejections", stats)
	}
	if got := guard.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectReplayStaleAndMAC(t *testing.T) {
	guard := newSecOCGuard(t)
	mustProvision(t, guard, "ecu1", secocKeyOne, 1)
	mustReceiveFrame(t, guard, "ecu1", 100, secocKeyOne, 1)
	if _, err := guard.ReceiveFrame("ecu1", 100, secocKeyOne, 1); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("repeated counter = %v, want ErrReplay", err)
	}
	if _, err := guard.ReceiveFrame("ecu1", 84, secocKeyOne, 1); !errors.Is(err, impl.ErrStaleCounter) {
		t.Fatalf("counter below the window = %v, want ErrStaleCounter", err)
	}
	lowest := mustReceiveFrame(t, guard, "ecu1", 85, secocKeyOne, 1)
	if lowest.Advanced || lowest.Revision != 3 {
		t.Fatalf("ReceiveFrame(85) = %+v, want an in-window counter", lowest)
	}
	if _, err := guard.ReceiveFrame("ecu1", 101, secocKeyTwo, 1); !errors.Is(err, impl.ErrMACMismatch) {
		t.Fatalf("frame with a wrong MAC = %v, want ErrMACMismatch", err)
	}
	if _, err := guard.BeginFrame("ecu1", 100, secocKeyOne, 1); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("BeginFrame for an accepted counter = %v, want ErrReplay", err)
	}
	stats := guard.Stats()
	if stats.Receives != 2 || stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want two accepted frames and four rejections", stats)
	}
	if got := guard.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestECUAndWindowQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxECUs:       2,
		MaxWindow:     2,
		MaxKeyHistory: 2,
		MaxScan:       32,
	}
	guard := impl.NewSecOCFreshnessGuard(cfg)
	mustProvision(t, guard, "ecu1", secocKeyOne, 1)
	mustProvision(t, guard, "ecu2", secocKeyTwo, 1)
	if _, err := guard.ProvisionKey("ecu3", secocKeyOne, 1); !errors.Is(err, impl.ErrECULimit) {
		t.Fatalf("ProvisionKey past the capacity = %v, want ErrECULimit", err)
	}
	mustReceiveFrame(t, guard, "ecu1", 100, secocKeyOne, 1)
	if _, err := guard.ReceiveFrame("ecu1", 98, secocKeyOne, 1); !errors.Is(err, impl.ErrStaleCounter) {
		t.Fatalf("counter outside the two-entry window = %v, want ErrStaleCounter", err)
	}
	tightECUs := cfg
	tightECUs.MaxECUs = 1
	if err := guard.Configure(tightECUs); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the ECU count = %v, want ErrConfig", err)
	}
	zeroWindow := cfg
	zeroWindow.MaxWindow = 0
	if err := guard.Configure(zeroWindow); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero window = %v, want ErrConfig", err)
	}
	zeroHistory := cfg
	zeroHistory.MaxKeyHistory = 0
	if err := guard.Configure(zeroHistory); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero key history = %v, want ErrConfig", err)
	}
	zeroScan := cfg
	zeroScan.MaxScan = 0
	if err := guard.Configure(zeroScan); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero scan budget = %v, want ErrConfig", err)
	}
	wider := cfg
	wider.MaxECUs = 3
	if err := guard.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	mustProvision(t, guard, "ecu3", secocKeyOne, 1)
	stats := guard.Stats()
	if stats.Provisioned != 3 || stats.Receives != 1 || stats.Rejected != 6 {
		t.Fatalf("Stats() = %+v, want three ECUs and six rejections", stats)
	}
	if got := guard.Summary(); got != (impl.Summary{ECUs: 3, Frames: 1, Pending: 0, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want three ECUs over one frame", got)
	}
	if got := guard.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestKeyHistoryAndWindowSweep(t *testing.T) {
	cfg := impl.Config{
		MaxECUs:       2,
		MaxWindow:     8,
		MaxKeyHistory: 2,
		MaxScan:       32,
	}
	guard := impl.NewSecOCFreshnessGuard(cfg)
	mustProvision(t, guard, "ecu1", secocKeyOne, 1)
	generation := uint64(1)
	for _, keyID := range []string{"key-gen-two-a", "key-gen-two-b", "key-gen-two-c"} {
		rotated, err := guard.RotateKey("ecu1", keyID, generation)
		if err != nil {
			t.Fatalf("RotateKey(%s): %v", keyID, err)
		}
		generation = rotated.KeyGeneration
	}
	if generation != 4 {
		t.Fatalf("key generation after three rotations = %d, want 4", generation)
	}
	if got := guard.ECUCount(); got != 1 {
		t.Fatalf("ECUCount() = %d, want 1", got)
	}
	for _, counter := range []uint64{10, 11, 12, 13} {
		mustReceiveFrame(t, guard, "ecu1", counter, "key-gen-two-c", 4)
	}
	report, err := guard.SweepWindows(2)
	if err != nil {
		t.Fatalf("SweepWindows(2): %v", err)
	}
	checkSecOCScan(t, report.Scanned, cfg.MaxScan)
	report.Scanned = 0
	if report != (impl.SweepReport{Swept: 2, Remaining: 2, Revision: 9}) {
		t.Fatalf("SweepWindows(2) = %+v, want two counters swept at revision 9", report)
	}
	if got := guard.LastSweep(); got != report {
		t.Fatalf("LastSweep() = %+v, want %+v", got, report)
	}
	if view, ok := guard.Window("ecu1"); !ok || view.KeyGeneration != 4 || view.High != 13 || view.Entries != 2 || view.Revision != 9 {
		t.Fatalf("Window(ecu1) = %+v/%v, want the swept window", view, ok)
	}
	if _, err := guard.ReceiveFrame("ecu1", 12, "key-gen-two-c", 4); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("counter still inside the window = %v, want ErrReplay", err)
	}
	next := mustReceiveFrame(t, guard, "ecu1", 14, "key-gen-two-c", 4)
	if !next.Advanced || next.Revision != 10 {
		t.Fatalf("ReceiveFrame(14) = %+v, want the window advanced at revision 10", next)
	}
	stats := guard.Stats()
	if stats.Sweeps != 1 || stats.Rejected != 1 || stats.Receives != 5 {
		t.Fatalf("Stats() = %+v, want one sweep and five accepted frames", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsWindows(t *testing.T) {
	source := newSecOCGuard(t)
	mustProvision(t, source, "ecu1", secocKeyOne, 1)
	mustReceiveFrame(t, source, "ecu1", 100, secocKeyOne, 1)
	mustReceiveFrame(t, source, "ecu1", 102, secocKeyOne, 1)
	mustRotateKey(t, source, "ecu1", secocKeyTwo, 1)
	mustReceiveFrame(t, source, "ecu1", 103, secocKeyTwo, 2)
	if got := source.Generation(); got != 5 {
		t.Fatalf("Generation() before the snapshot = %d, want 5", got)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewSecOCFreshnessGuard(impl.Config{
		MaxECUs:       10,
		MaxWindow:     64,
		MaxKeyHistory: 6,
		MaxScan:       48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testSecOCConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testSecOCConfig())
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() after restore = %d, want 5", got)
	}
	wantSecOCStrings(t, "ECUs() after restore", fresh.ECUs(), []string{"ecu1"})
	wantSecOCStrings(t, "KeyHistory() after restore", fresh.KeyHistory("ecu1"), []string{secocKeyOne})
	if view, ok := fresh.ECUState("ecu1"); !ok || view != (impl.ECUView{
		ECUID: "ecu1", KeyID: secocKeyTwo, KeyGeneration: 2, Counter: 103, Low: 88, High: 103, Received: 3, Revision: 5,
	}) {
		t.Fatalf("ECU(ecu1) after restore = %+v/%v, want the snapshot state", view, ok)
	}
	if view, ok := fresh.Window("ecu1"); !ok || view != (impl.WindowView{
		ECUID: "ecu1", KeyGeneration: 2, Low: 88, High: 103, Entries: 3, Revision: 5,
	}) {
		t.Fatalf("Window(ecu1) after restore = %+v/%v, want the snapshot window", view, ok)
	}
	next := mustReceiveFrame(t, fresh, "ecu1", 104, secocKeyTwo, 2)
	if next.Revision != 6 || !next.Advanced {
		t.Fatalf("ReceiveFrame(104) after restore = %+v, want revision 6", next)
	}
	for i, malformed := range [][]byte{nil, []byte("not-a-freshness-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(malformed); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(malformed), err)
		}
		if got := fresh.Generation(); got != 6 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 6", i, got)
		}
		if !fresh.Received("ecu1", 104) {
			t.Fatalf("Received(ecu1, 104) after rejected payload %d = false, want true", i)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConcurrentFramesOnDistinctECUs(t *testing.T) {
	cfg := impl.Config{
		MaxECUs:       6,
		MaxWindow:     16,
		MaxKeyHistory: 2,
		MaxScan:       32,
	}
	guard := impl.NewSecOCFreshnessGuard(cfg)
	ecus := []string{"ecu0", "ecu1", "ecu2", "ecu3", "ecu4", "ecu5"}
	for _, ecuID := range ecus {
		mustProvision(t, guard, ecuID, secocKeyOne, 1)
	}
	failures := make(chan error, len(ecus))
	var wg sync.WaitGroup
	for _, ecuID := range ecus {
		wg.Add(1)
		go func(ecuID string) {
			defer wg.Done()
			if _, err := guard.ReceiveFrame(ecuID, 100, secocKeyOne, 1); err != nil {
				failures <- err
			}
		}(ecuID)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("ReceiveFrame: %v", err)
	}
	if got := guard.Summary(); got != (impl.Summary{ECUs: 6, Frames: 6, Pending: 0, Revision: 12}) {
		t.Fatalf("Summary() = %+v, want six accepted frames", got)
	}
	stats := guard.Stats()
	if stats.Receives != 6 || stats.Rejected != 0 || stats.ECUs != 6 {
		t.Fatalf("Stats() = %+v, want six parallel frames", stats)
	}
	for _, ecuID := range ecus {
		if !guard.Received(ecuID, 100) {
			t.Fatalf("Received(%s, 100) = false, want true", ecuID)
		}
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRotationResyncAndReceiptsStayAligned(t *testing.T) {
	guard := newSecOCGuard(t)
	mustProvision(t, guard, "ecu1", secocKeyOne, 1)
	mustProvision(t, guard, "ecu2", "key-gen-two", 1)
	mustReceiveFrame(t, guard, "ecu1", 100, secocKeyOne, 1)
	mustReceiveFrame(t, guard, "ecu2", 200, "key-gen-two", 1)
	mustRotateKey(t, guard, "ecu1", secocKeyTwo, 1)
	mustReceiveFrame(t, guard, "ecu1", 101, secocKeyTwo, 2)
	begin := mustBeginFrame(t, guard, "ecu2", 201, "key-gen-two", 1)
	mustCommitFrame(t, guard, begin, 1)
	if _, err := guard.Resync("ecu1", 300, 2); err != nil {
		t.Fatalf("Resync: %v", err)
	}
	mustReceiveFrame(t, guard, "ecu2", 202, "key-gen-two", 1)
	if view, ok := guard.ECUState("ecu1"); !ok || view.Counter != 300 || view.KeyGeneration != 2 || view.Received != 3 {
		t.Fatalf("ECU(ecu1) = %+v/%v, want three accepted counters at 300", view, ok)
	}
	if view, ok := guard.ECUState("ecu2"); !ok || view.Counter != 202 || view.Received != 3 {
		t.Fatalf("ECU(ecu2) = %+v/%v, want three accepted counters at 202", view, ok)
	}
	wantSecOCStrings(t, "KeyHistory(ecu1)", guard.KeyHistory("ecu1"), []string{secocKeyOne})
	if got := guard.Summary(); got != (impl.Summary{ECUs: 2, Frames: 6, Pending: 0, Revision: 10}) {
		t.Fatalf("Summary() = %+v, want two ECUs over six frames", got)
	}
	stats := guard.Stats()
	if stats.Provisioned != 2 || stats.Rotations != 1 || stats.Begins != 1 || stats.Commits != 1 ||
		stats.Receives != 4 || stats.Resyncs != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one rotation, one resync and four direct frames", stats)
	}
	if got := guard.Generation(); got != 10 {
		t.Fatalf("Generation() = %d, want 10", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
