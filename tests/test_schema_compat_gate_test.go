package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-infra-schema-compat-gate"
)

func testGateLimits() impl.GateLimits {
	return impl.GateLimits{
		MaxSlots:            8,
		MaxContractsPerSlot: 4,
		MaxFields:           8,
		MaxTagCompares:      48,
	}
}

func openTestSlot(t *testing.T, g *impl.CompatGate, topic, mode string) impl.SlotView {
	t.Helper()
	view, err := g.OpenSlot(topic, mode)
	if err != nil {
		t.Fatalf("OpenSlot(%q, %q): %v", topic, mode, err)
	}
	return view
}

func submitTestContract(t *testing.T, g *impl.CompatGate, topic string, revision int, fields []impl.Field) impl.ContractView {
	t.Helper()
	view, err := g.SubmitContract(topic, revision, fields)
	if err != nil {
		t.Fatalf("SubmitContract(%q, %d): %v", topic, revision, err)
	}
	return view
}

func TestApplyLimitsAdoptsGateBounds(t *testing.T) {
	g := impl.NewCompatGate(testGateLimits())
	next := impl.GateLimits{MaxSlots: 12, MaxContractsPerSlot: 8, MaxFields: 24, MaxTagCompares: 96}
	if err := g.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := g.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
	bad := next
	bad.MaxTagCompares = 0
	if err := g.ApplyLimits(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyLimits with a zero tag budget = %v, want ErrInvalidArgument", err)
	}
	if got := g.Limits(); got != next {
		t.Fatalf("Limits() after a rejected ApplyLimits = %+v, want the previous bounds %+v", got, next)
	}
}

func TestOpenSlotStartsEmptyAtMode(t *testing.T) {
	g := impl.NewCompatGate(testGateLimits())
	view := openTestSlot(t, g, "orders.created", impl.ModeBackward)
	if view.Topic != "orders.created" || view.Mode != impl.ModeBackward || view.State != impl.SlotOpen {
		t.Fatalf("OpenSlot = %+v, want an open backward slot", view)
	}
	if view.Serving != 0 || view.Retained != 0 || view.Draining != 0 || view.Sealed {
		t.Fatalf("OpenSlot = %+v, want no serving revision, empty ring and no freeze", view)
	}
	stored, ok := g.Slot("orders.created")
	if !ok || stored != view {
		t.Fatalf("Slot = %+v/%v, want the opened slot", stored, ok)
	}
	if mode, ok := g.Mode("orders.created"); !ok || mode != impl.ModeBackward {
		t.Fatalf("Mode = %q/%v, want backward/true", mode, ok)
	}
	if list := g.Slots(); len(list) != 1 || list[0] != "orders.created" {
		t.Fatalf("Slots() = %+v, want the opened topic", list)
	}
}

func TestSubmitStagesContractWithTags(t *testing.T) {
	g := impl.NewCompatGate(testGateLimits())
	openTestSlot(t, g, "orders.created", impl.ModeBackward)
	fields := []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
		{Name: "amount", Tag: 2, Required: true},
		{Name: "currency", Tag: 3},
	}
	view := submitTestContract(t, g, "orders.created", 1, fields)
	if view.Topic != "orders.created" || view.Revision != 1 || view.Fields != 3 || view.Tags != 3 {
		t.Fatalf("SubmitContract = %+v, want a three-tag revision one", view)
	}
	if view.State != impl.ContractStaged || !view.Admitted || view.Fingerprint == "" {
		t.Fatalf("SubmitContract = %+v, want a staged admitted revision with a fingerprint", view)
	}
	if got := g.ServingRevision("orders.created"); got != 0 {
		t.Fatalf("ServingRevision = %d, want zero until a revision is promoted", got)
	}
	tags, err := g.FieldTags("orders.created", 1)
	if err != nil {
		t.Fatalf("FieldTags: %v", err)
	}
	if len(tags) != 3 || tags[0] != 1 || tags[1] != 2 || tags[2] != 3 {
		t.Fatalf("FieldTags = %+v, want tags 1,2,3", tags)
	}
	if got := g.TagCount("orders.created", 1); got != 3 {
		t.Fatalf("TagCount = %d, want 3", got)
	}
	if !g.IsAdmitted("orders.created", 1) {
		t.Fatal("IsAdmitted reports false for the retained revision")
	}
	if got := g.Retained("orders.created"); got != 1 {
		t.Fatalf("Retained = %d, want 1", got)
	}
}

func TestPromoteServesAndDrainsPrevious(t *testing.T) {
	g := impl.NewCompatGate(testGateLimits())
	openTestSlot(t, g, "orders.created", impl.ModeBackward)
	submitTestContract(t, g, "orders.created", 1, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
		{Name: "amount", Tag: 2, Required: true},
	})
	submitTestContract(t, g, "orders.created", 2, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
		{Name: "amount", Tag: 2, Required: true},
		{Name: "currency", Tag: 3},
	})
	if _, err := g.Promote("orders.created", 1); err != nil {
		t.Fatalf("Promote revision 1: %v", err)
	}
	promoted, err := g.Promote("orders.created", 2)
	if err != nil {
		t.Fatalf("Promote revision 2: %v", err)
	}
	if promoted.State != impl.ContractServing || promoted.Revision != 2 {
		t.Fatalf("Promote = %+v, want revision 2 serving", promoted)
	}
	if got := g.ServingRevision("orders.created"); got != 2 {
		t.Fatalf("ServingRevision = %d, want 2", got)
	}
	previous, ok := g.ContractAt("orders.created", 1)
	if !ok || previous.State != impl.ContractDraining {
		t.Fatalf("previous revision = %+v/%v, want it draining", previous, ok)
	}
	if got := g.PendingDrains("orders.created"); got != 1 {
		t.Fatalf("PendingDrains = %d, want 1", got)
	}
	slot, ok := g.Slot("orders.created")
	if !ok || slot.Serving != 2 || slot.Retained != 2 || slot.Draining != 1 {
		t.Fatalf("Slot = %+v/%v, want revision 2 serving with one drain", slot, ok)
	}
}

func TestAdmissionReportTracksTagDelta(t *testing.T) {
	g := impl.NewCompatGate(testGateLimits())
	openTestSlot(t, g, "orders.created", impl.ModeBackward)
	submitTestContract(t, g, "orders.created", 1, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
		{Name: "amount", Tag: 2, Required: true},
		{Name: "currency", Tag: 3},
	})
	if _, err := g.Promote("orders.created", 1); err != nil {
		t.Fatalf("Promote: %v", err)
	}
	report, err := g.CheckAdmission("orders.created", 2, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
		{Name: "amount", Tag: 2, Required: true},
		{Name: "currency", Tag: 3},
		{Name: "channel", Tag: 4},
	})
	if err != nil {
		t.Fatalf("CheckAdmission: %v", err)
	}
	if !report.Admitted || len(report.Missing) != 0 || len(report.Added) != 1 || report.Added[0] != 4 {
		t.Fatalf("report = %+v, want an admitted revision adding tag 4", report)
	}
	if report.RequiredAdded != 0 {
		t.Fatalf("report = %+v, want zero required additions", report)
	}
	if report.Compared != 3 || report.Compared > g.AdmissionBudget() {
		t.Fatalf("report compared %d tags against a budget of %d", report.Compared, g.AdmissionBudget())
	}
}

func TestBackwardModeRejectsDroppedTag(t *testing.T) {
	g := impl.NewCompatGate(testGateLimits())
	openTestSlot(t, g, "orders.created", impl.ModeBackward)
	submitTestContract(t, g, "orders.created", 1, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
		{Name: "amount", Tag: 2, Required: true},
	})
	if _, err := g.Promote("orders.created", 1); err != nil {
		t.Fatalf("Promote: %v", err)
	}
	report, err := g.CheckAdmission("orders.created", 2, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
	})
	if !errors.Is(err, impl.ErrModeViolation) {
		t.Fatalf("CheckAdmission dropping tag 2 = %v, want ErrModeViolation", err)
	}
	if report.Admitted || len(report.Missing) != 1 || report.Missing[0] != 2 {
		t.Fatalf("report = %+v, want tag 2 reported missing", report)
	}
	if _, err := g.SubmitContract("orders.created", 2, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
	}); !errors.Is(err, impl.ErrModeViolation) {
		t.Fatalf("SubmitContract dropping tag 2 = %v, want ErrModeViolation", err)
	}
	if got := g.ServingRevision("orders.created"); got != 1 {
		t.Fatalf("ServingRevision = %d, want the original 1", got)
	}
	if got := g.Retained("orders.created"); got != 1 {
		t.Fatalf("Retained = %d, want the rejected revision absent", got)
	}
}

func TestForwardAndFullModesRejectDirection(t *testing.T) {
	g := impl.NewCompatGate(testGateLimits())
	openTestSlot(t, g, "orders.forward", impl.ModeForward)
	submitTestContract(t, g, "orders.forward", 1, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
		{Name: "amount", Tag: 2, Required: true},
	})
	if _, err := g.Promote("orders.forward", 1); err != nil {
		t.Fatalf("Promote forward revision 1: %v", err)
	}
	report, err := g.CheckAdmission("orders.forward", 2, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
		{Name: "channel", Tag: 3, Required: true},
	})
	if !errors.Is(err, impl.ErrModeViolation) {
		t.Fatalf("forward mode adding a required tag = %v, want ErrModeViolation", err)
	}
	if report.Admitted || report.RequiredAdded != 1 {
		t.Fatalf("report = %+v, want one rejected required addition", report)
	}
	report, err = g.CheckAdmission("orders.forward", 2, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
		{Name: "channel", Tag: 3},
	})
	if err != nil || !report.Admitted {
		t.Fatalf("forward mode adding an optional tag = %+v/%v, want admitted", report, err)
	}

	openTestSlot(t, g, "orders.full", impl.ModeFull)
	submitTestContract(t, g, "orders.full", 1, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
		{Name: "amount", Tag: 2, Required: true},
	})
	if _, err := g.Promote("orders.full", 1); err != nil {
		t.Fatalf("Promote full revision 1: %v", err)
	}
	if _, err := g.CheckAdmission("orders.full", 2, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
	}); !errors.Is(err, impl.ErrModeViolation) {
		t.Fatalf("full mode dropping a tag = %v, want ErrModeViolation", err)
	}
	if _, err := g.CheckAdmission("orders.full", 2, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
		{Name: "amount", Tag: 2, Required: true},
		{Name: "channel", Tag: 3, Required: true},
	}); !errors.Is(err, impl.ErrModeViolation) {
		t.Fatalf("full mode adding a required tag = %v, want ErrModeViolation", err)
	}
}

func TestSubmitRejectsDuplicateRevisionAndTagConflict(t *testing.T) {
	g := impl.NewCompatGate(testGateLimits())
	openTestSlot(t, g, "orders.created", impl.ModeBackward)
	submitTestContract(t, g, "orders.created", 1, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
		{Name: "amount", Tag: 2, Required: true},
	})
	if _, err := g.SubmitContract("orders.created", 1, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
	}); !errors.Is(err, impl.ErrRevisionExists) {
		t.Fatalf("duplicate revision = %v, want ErrRevisionExists", err)
	}
	if _, err := g.SubmitContract("orders.created", 2, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
		{Name: "duplicate", Tag: 1},
	}); !errors.Is(err, impl.ErrTagConflict) {
		t.Fatalf("duplicate tag = %v, want ErrTagConflict", err)
	}
	if _, err := g.SubmitContract("orders.created", 2, []impl.Field{
		{Name: "order_id", Tag: 0},
	}); !errors.Is(err, impl.ErrTagConflict) {
		t.Fatalf("non-positive tag = %v, want ErrTagConflict", err)
	}
	if _, err := g.SubmitContract("ghost", 1, []impl.Field{
		{Name: "order_id", Tag: 1},
	}); !errors.Is(err, impl.ErrSlotMissing) {
		t.Fatalf("unknown slot = %v, want ErrSlotMissing", err)
	}
	if _, err := g.OpenSlot("orders.created", impl.ModeBackward); !errors.Is(err, impl.ErrSlotExists) {
		t.Fatalf("duplicate slot = %v, want ErrSlotExists", err)
	}
	if _, err := g.OpenSlot("orders.payments", "sideways"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("unknown mode = %v, want ErrInvalidArgument", err)
	}
}

func TestFrozenSlotRejectsWrites(t *testing.T) {
	g := impl.NewCompatGate(testGateLimits())
	openTestSlot(t, g, "orders.created", impl.ModeBackward)
	submitTestContract(t, g, "orders.created", 1, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
	})
	if _, err := g.Promote("orders.created", 1); err != nil {
		t.Fatalf("Promote: %v", err)
	}
	frozen, err := g.FreezeSlot("orders.created")
	if err != nil {
		t.Fatalf("FreezeSlot: %v", err)
	}
	if !frozen.Sealed || frozen.State != impl.SlotFrozen {
		t.Fatalf("FreezeSlot = %+v, want a sealed slot", frozen)
	}
	if !g.Sealed("orders.created") {
		t.Fatal("Sealed reports false for the frozen slot")
	}
	if _, err := g.SubmitContract("orders.created", 2, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
	}); !errors.Is(err, impl.ErrSlotFrozen) {
		t.Fatalf("SubmitContract on a frozen slot = %v, want ErrSlotFrozen", err)
	}
	if _, err := g.Promote("orders.created", 1); !errors.Is(err, impl.ErrSlotFrozen) {
		t.Fatalf("Promote on a frozen slot = %v, want ErrSlotFrozen", err)
	}
	if _, err := g.EvictOldest("orders.created"); !errors.Is(err, impl.ErrSlotFrozen) {
		t.Fatalf("EvictOldest on a frozen slot = %v, want ErrSlotFrozen", err)
	}
	if got := g.ServingRevision("orders.created"); got != 1 {
		t.Fatalf("ServingRevision = %d, want the sealed revision 1", got)
	}
}

func TestRingEvictsOldestRetainedContract(t *testing.T) {
	g := impl.NewCompatGate(testGateLimits())
	openTestSlot(t, g, "orders.created", impl.ModeBackward)
	submitTestContract(t, g, "orders.created", 1, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
	})
	if _, err := g.Promote("orders.created", 1); err != nil {
		t.Fatalf("Promote revision 1: %v", err)
	}
	submitTestContract(t, g, "orders.created", 2, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
		{Name: "amount", Tag: 2, Required: true},
	})
	if _, err := g.Promote("orders.created", 2); err != nil {
		t.Fatalf("Promote revision 2: %v", err)
	}
	evicted, err := g.EvictOldest("orders.created")
	if err != nil {
		t.Fatalf("EvictOldest: %v", err)
	}
	if evicted.Revision != 1 || evicted.State != impl.ContractEvicted {
		t.Fatalf("EvictOldest = %+v, want revision 1 evicted", evicted)
	}
	if got := g.Retained("orders.created"); got != 1 {
		t.Fatalf("Retained = %d, want 1", got)
	}
	if _, ok := g.ContractAt("orders.created", 1); ok {
		t.Fatal("ContractAt still reports the evicted revision")
	}
	if list := g.Contracts("orders.created"); len(list) != 1 || list[0].Revision != 2 {
		t.Fatalf("Contracts = %+v, want the serving revision only", list)
	}
	if got := g.PendingDrains("orders.created"); got != 0 {
		t.Fatalf("PendingDrains = %d, want the drained revision gone", got)
	}
	if _, err := g.EvictOldest("orders.created"); !errors.Is(err, impl.ErrNotServing) {
		t.Fatalf("evicting the serving revision = %v, want ErrNotServing", err)
	}
}

func TestSlotAndContractCapsEnforced(t *testing.T) {
	cfg := testGateLimits()
	cfg.MaxSlots = 2
	cfg.MaxContractsPerSlot = 2
	cfg.MaxFields = 4
	g := impl.NewCompatGate(cfg)
	openTestSlot(t, g, "orders.created", impl.ModeBackward)
	openTestSlot(t, g, "orders.paid", impl.ModeBackward)
	if _, err := g.OpenSlot("orders.shipped", impl.ModeBackward); !errors.Is(err, impl.ErrSlotCap) {
		t.Fatalf("slot over the cap = %v, want ErrSlotCap", err)
	}
	submitTestContract(t, g, "orders.created", 1, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
	})
	submitTestContract(t, g, "orders.created", 2, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
		{Name: "amount", Tag: 2, Required: true},
	})
	if _, err := g.SubmitContract("orders.created", 3, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
		{Name: "amount", Tag: 2, Required: true},
		{Name: "currency", Tag: 3},
	}); !errors.Is(err, impl.ErrRingFull) {
		t.Fatalf("revision over the ring cap = %v, want ErrRingFull", err)
	}
	if _, err := g.SubmitContract("orders.created", 3, []impl.Field{
		{Name: "a", Tag: 1},
		{Name: "b", Tag: 2},
		{Name: "c", Tag: 3},
		{Name: "d", Tag: 4},
		{Name: "e", Tag: 5},
	}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("contract over the field cap = %v, want ErrInvalidArgument", err)
	}
	if got := g.Retained("orders.created"); got != 2 {
		t.Fatalf("Retained = %d, want two retained revisions", got)
	}
}

func TestExportRingCarriesModeAndRetained(t *testing.T) {
	g := impl.NewCompatGate(testGateLimits())
	openTestSlot(t, g, "orders.created", impl.ModeFull)
	submitTestContract(t, g, "orders.created", 1, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
	})
	if _, err := g.Promote("orders.created", 1); err != nil {
		t.Fatalf("Promote revision 1: %v", err)
	}
	submitTestContract(t, g, "orders.created", 2, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
		{Name: "amount", Tag: 2},
	})
	if _, err := g.Promote("orders.created", 2); err != nil {
		t.Fatalf("Promote revision 2: %v", err)
	}
	submitTestContract(t, g, "orders.created", 3, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
		{Name: "amount", Tag: 2},
		{Name: "currency", Tag: 3},
	})
	data, err := g.ExportRing()
	if err != nil {
		t.Fatalf("ExportRing: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportRing returned an empty payload")
	}

	target := impl.NewCompatGate(impl.GateLimits{MaxSlots: 1, MaxContractsPerSlot: 1, MaxFields: 1, MaxTagCompares: 1})
	if err := target.LoadRing(data); err != nil {
		t.Fatalf("LoadRing: %v", err)
	}
	if got := target.Limits(); got != testGateLimits() {
		t.Fatalf("Limits after load = %+v, want %+v", got, testGateLimits())
	}
	if mode, ok := target.Mode("orders.created"); !ok || mode != impl.ModeFull {
		t.Fatalf("Mode after load = %q/%v, want full/true", mode, ok)
	}
	if got := target.ServingRevision("orders.created"); got != 2 {
		t.Fatalf("ServingRevision after load = %d, want 2", got)
	}
	if got := target.Retained("orders.created"); got != 3 {
		t.Fatalf("Retained after load = %d, want 3", got)
	}
	if got := target.PendingDrains("orders.created"); got != 1 {
		t.Fatalf("PendingDrains after load = %d, want 1", got)
	}
	pending, ok := target.ContractAt("orders.created", 3)
	if !ok || pending.State != impl.ContractStaged || !pending.Admitted {
		t.Fatalf("staged revision after load = %+v/%v, want it restored", pending, ok)
	}
	tags, err := target.FieldTags("orders.created", 1)
	if err != nil || len(tags) != 1 || tags[0] != 1 {
		t.Fatalf("FieldTags after load = %+v/%v, want tag 1", tags, err)
	}
	if stats := target.Stats(); stats.Slots != 1 || stats.Contracts != 3 {
		t.Fatalf("Stats after load = %+v, want one slot with three contracts", stats)
	}
}

func TestLoadRingRejectsMalformedPayload(t *testing.T) {
	g := impl.NewCompatGate(testGateLimits())
	openTestSlot(t, g, "orders.created", impl.ModeBackward)
	submitTestContract(t, g, "orders.created", 1, []impl.Field{
		{Name: "order_id", Tag: 1, Required: true},
	})
	if _, err := g.Promote("orders.created", 1); err != nil {
		t.Fatalf("Promote: %v", err)
	}
	data, err := g.ExportRing()
	if err != nil {
		t.Fatalf("ExportRing: %v", err)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{
		nil,
		{},
		[]byte("not-a-ring-state"),
		data[:len(data)/2],
		corrupt,
		append([]byte{0}, data...),
	}
	for i, payload := range bad {
		if err := g.LoadRing(payload); !errors.Is(err, impl.ErrBadRingState) {
			t.Fatalf("LoadRing(payload %d) = %v, want ErrBadRingState", i, err)
		}
		if got := g.ServingRevision("orders.created"); got != 1 {
			t.Fatalf("ServingRevision after rejected payload %d = %d, want 1", i, got)
		}
		if got := g.Retained("orders.created"); got != 1 {
			t.Fatalf("Retained after rejected payload %d = %d, want 1", i, got)
		}
		if mode, ok := g.Mode("orders.created"); !ok || mode != impl.ModeBackward {
			t.Fatalf("Mode after rejected payload %d = %q/%v, want backward/true", i, mode, ok)
		}
	}
}

func TestConcurrentDifferentSlotsOpenIndependently(t *testing.T) {
	cfg := testGateLimits()
	cfg.MaxSlots = 16
	g := impl.NewCompatGate(cfg)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.OpenSlot(fmt.Sprintf("topic-%02d", n), impl.ModeBackward)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("OpenSlot(topic-%02d) failed: %v", i, err)
		}
	}
	if list := g.Slots(); len(list) != workers {
		t.Fatalf("Slots() = %+v, want %d slots", list, workers)
	}
	if stats := g.Stats(); stats.Slots != workers || stats.Frozen != 0 {
		t.Fatalf("Stats() = %+v, want %d open slots", stats, workers)
	}
}

func TestWideAdmissionMeetsTagBudget(t *testing.T) {
	const (
		slots     = 50000
		revisions = 4
		tagBudget = 48
	)
	cfg := impl.GateLimits{
		MaxSlots:            slots,
		MaxContractsPerSlot: revisions,
		MaxFields:           32,
		MaxTagCompares:      tagBudget,
	}
	g := impl.NewCompatGate(cfg)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := 0; i < slots; i++ {
		topic := fmt.Sprintf("topic-%05d", i)
		if _, err := g.OpenSlot(topic, impl.ModeBackward); err != nil {
			t.Fatalf("OpenSlot(%q): %v", topic, err)
		}
		for r := 1; r <= revisions; r++ {
			fields := make([]impl.Field, 0, 8)
			for f := 1; f <= 8; f++ {
				fields = append(fields, impl.Field{Name: fmt.Sprintf("field_%02d", f), Tag: f, Required: f <= 2})
			}
			if _, err := g.SubmitContract(topic, r, fields); err != nil {
				t.Fatalf("SubmitContract(%q, %d): %v", topic, r, err)
			}
			if _, err := g.Promote(topic, r); err != nil {
				t.Fatalf("Promote(%q, %d): %v", topic, r, err)
			}
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 96<<20 {
		t.Fatalf("%d slots use %d bytes, want at most 96 MiB", slots, used)
	}

	const probes = 2000
	latencies := make([]time.Duration, 0, probes)
	for i := 0; i < probes; i++ {
		topic := fmt.Sprintf("topic-%05d", (i*7919)%slots)
		fields := make([]impl.Field, 0, 8)
		for f := 1; f <= 8; f++ {
			fields = append(fields, impl.Field{Name: fmt.Sprintf("field_%02d", f), Tag: f, Required: f <= 2})
		}
		start := time.Now()
		report, err := g.CheckAdmission(topic, revisions+1, fields)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("CheckAdmission(%q): %v", topic, err)
		}
		if report.Compared > tagBudget {
			t.Fatalf("CheckAdmission(%q) compared %d tags, want at most %d", topic, report.Compared, tagBudget)
		}
		latencies = append(latencies, elapsed)
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p99 := latencies[len(latencies)*99/100-1]
	if p99 > 850*time.Microsecond {
		t.Fatalf("p99 admission = %v, want at most 850us", p99)
	}
}
