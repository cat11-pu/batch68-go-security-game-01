package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch69-go-game-adaptive-segment-scheduler"
)

func testPlanLimits() impl.PlanLimits {
	return impl.PlanLimits{
		MaxSectors:        8,
		MaxWeight:         12,
		MaxGrantSegments:  64,
		MaxLeaseBlocks:    4,
		MaxComparePerPlan: 32,
	}
}

func registerSector(t *testing.T, p *impl.SegmentLeasePlanner, id string, class, weight int) impl.SectorView {
	t.Helper()
	view, err := p.RegisterSector(id, class, weight)
	if err != nil {
		t.Fatalf("RegisterSector(%q,%d,%d) failed: %v", id, class, weight, err)
	}
	return view
}

func grantSector(t *testing.T, p *impl.SegmentLeasePlanner, id string, frame, budget int) impl.GrantView {
	t.Helper()
	grants, err := p.GrantFrame(frame, budget)
	if err != nil {
		t.Fatalf("GrantFrame(%d,%d) failed: %v", frame, budget, err)
	}
	for _, grant := range grants {
		if grant.SectorID == id {
			return grant
		}
	}
	t.Fatalf("GrantFrame(%d,%d) returned no lease for %q: %+v", frame, budget, id, grants)
	return impl.GrantView{}
}

func commitSector(t *testing.T, p *impl.SegmentLeasePlanner, id string, token uint64, segments int) impl.GrantView {
	t.Helper()
	view, err := p.CommitLease(id, token, segments)
	if err != nil {
		t.Fatalf("CommitLease(%q,%d,%d) failed: %v", id, token, segments, err)
	}
	return view
}

func TestApplyLimitsAdoptsBounds(t *testing.T) {
	p := impl.NewSegmentLeasePlanner(testPlanLimits())
	want := impl.PlanLimits{
		MaxSectors:        10,
		MaxWeight:         20,
		MaxGrantSegments:  96,
		MaxLeaseBlocks:    6,
		MaxComparePerPlan: 48,
	}
	if err := p.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := p.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	if stats := p.Stats(); stats.Active != 0 || stats.Leases != 0 || stats.Resident != 0 {
		t.Fatalf("Stats() = %+v, want an empty planner", stats)
	}
	invalid := want
	invalid.MaxSectors = 0
	if err := p.ApplyLimits(invalid); !errors.Is(err, impl.ErrInvalidLimits) {
		t.Fatalf("ApplyLimits with zero sectors = %v, want ErrInvalidLimits", err)
	}
	if got := p.Limits(); got != want {
		t.Fatalf("Limits() after a rejected update = %+v, want %+v", got, want)
	}
}

func TestRegisterSectorReportsEpoch(t *testing.T) {
	p := impl.NewSegmentLeasePlanner(testPlanLimits())
	view := registerSector(t, p, "ridge", 2, 3)
	if view.SectorID != "ridge" || view.Class != 2 || view.Weight != 3 || view.Epoch != 1 {
		t.Fatalf("RegisterSector = %+v, want ridge class 2 weight 3 epoch 1", view)
	}
	if view.Segments != 0 || view.Resident || view.LeaseToken != 0 || view.GrantFrame != 0 {
		t.Fatalf("RegisterSector = %+v, want an empty non-resident sector", view)
	}
	stored, ok := p.SectorInfo("ridge")
	if !ok || stored != view {
		t.Fatalf("SectorInfo = %+v/%v, want the registered sector", stored, ok)
	}
	if stats := p.Stats(); stats.Active != 1 || stats.Registered != 1 {
		t.Fatalf("Stats() = %+v, want one active sector", stats)
	}
	if _, err := p.RegisterSector("ridge", 1, 1); !errors.Is(err, impl.ErrSectorExists) {
		t.Fatalf("duplicate RegisterSector = %v, want ErrSectorExists", err)
	}
	if stored, ok := p.SectorInfo("ridge"); !ok || stored != view {
		t.Fatalf("SectorInfo after a duplicate = %+v/%v, want the original sector", stored, ok)
	}
}

func TestSetClassAndWeight(t *testing.T) {
	p := impl.NewSegmentLeasePlanner(testPlanLimits())
	registerSector(t, p, "ridge", 0, 1)
	registerSector(t, p, "valley", 0, 2)
	if _, err := p.SetWeight("ridge", 5); err != nil {
		t.Fatalf("SetWeight failed: %v", err)
	}
	moved, err := p.SetClass("ridge", 1)
	if err != nil {
		t.Fatalf("SetClass failed: %v", err)
	}
	if moved.Class != 1 || moved.Weight != 5 {
		t.Fatalf("SetClass = %+v, want class 1 weight 5", moved)
	}
	if _, err := p.SetWeight("ridge", 0); !errors.Is(err, impl.ErrWeightInvalid) {
		t.Fatalf("SetWeight(0) = %v, want ErrWeightInvalid", err)
	}
	if _, err := p.SetClass("ridge", 9); !errors.Is(err, impl.ErrClassInvalid) {
		t.Fatalf("SetClass(9) = %v, want ErrClassInvalid", err)
	}
	if _, err := p.SetWeight("ghost", 1); !errors.Is(err, impl.ErrSectorMissing) {
		t.Fatalf("SetWeight on an unknown sector = %v, want ErrSectorMissing", err)
	}
	sectors := p.ListSectors()
	if len(sectors) != 2 || sectors[0].SectorID != "ridge" || sectors[1].SectorID != "valley" {
		t.Fatalf("ListSectors() = %+v, want ridge then valley", sectors)
	}
}

func TestGrantFrameIssuesOneLeasePerSector(t *testing.T) {
	p := impl.NewSegmentLeasePlanner(testPlanLimits())
	registerSector(t, p, "north", 0, 1)
	registerSector(t, p, "south", 1, 1)
	grants, err := p.GrantFrame(10, 24)
	if err != nil {
		t.Fatalf("GrantFrame failed: %v", err)
	}
	if len(grants) != 2 {
		t.Fatalf("GrantFrame returned %d grants, want 2", len(grants))
	}
	spent := 0
	seen := make(map[uint64]bool)
	for _, grant := range grants {
		if grant.SectorID == "" || grant.Token == 0 || grant.Segments <= 0 {
			t.Fatalf("grant = %+v, want a token backed grant with segments", grant)
		}
		if grant.Frame != 10 || grant.Expiry != 14 || grant.Epoch != 1 {
			t.Fatalf("grant = %+v, want frame 10 expiry 14 epoch 1", grant)
		}
		if seen[grant.Token] {
			t.Fatalf("duplicate lease token %d in %+v", grant.Token, grants)
		}
		seen[grant.Token] = true
		spent += grant.Segments
	}
	if spent > 24 {
		t.Fatalf("GrantFrame spent %d segments, want at most 24", spent)
	}
	if outstanding := p.OutstandingLeases(); outstanding != 2 {
		t.Fatalf("OutstandingLeases() = %d, want 2", outstanding)
	}
	if pending := p.PendingSectors(); pending != 2 {
		t.Fatalf("PendingSectors() = %d, want 2 before any commit", pending)
	}
	again, err := p.GrantFrame(10, 24)
	if err != nil {
		t.Fatalf("second GrantFrame failed: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("second GrantFrame returned %+v, want no duplicate leases", again)
	}
	if stats := p.Stats(); stats.Grants != 1 || stats.Leases != 2 {
		t.Fatalf("Stats() = %+v, want one planning pass with two leases", stats)
	}
}

func TestCommitLeaseMarksResident(t *testing.T) {
	p := impl.NewSegmentLeasePlanner(testPlanLimits())
	registerSector(t, p, "ridge", 0, 1)
	grant := grantSector(t, p, "ridge", 4, 16)
	commitSector(t, p, "ridge", grant.Token, 12)
	view, ok := p.SectorInfo("ridge")
	if !ok || view.Segments != 12 || !view.Resident {
		t.Fatalf("SectorInfo = %+v/%v, want 12 resident segments", view, ok)
	}
	if view.LeaseToken != 0 || view.GrantFrame != 0 {
		t.Fatalf("SectorInfo = %+v, want the committed lease cleared", view)
	}
	if total := p.ResidentTotal(); total != 12 {
		t.Fatalf("ResidentTotal() = %d, want 12", total)
	}
	if residents := p.ResidentSectors(); residents != 1 {
		t.Fatalf("ResidentSectors() = %d, want 1", residents)
	}
	if pending := p.PendingSectors(); pending != 0 {
		t.Fatalf("PendingSectors() = %d, want 0", pending)
	}
	if stats := p.Stats(); stats.Commits != 1 || stats.Segments != 12 || stats.Leases != 0 {
		t.Fatalf("Stats() = %+v, want one commit of 12 segments", stats)
	}
	if _, err := p.CommitLease("ridge", grant.Token, 12); !errors.Is(err, impl.ErrLeaseSpent) {
		t.Fatalf("second CommitLease = %v, want ErrLeaseSpent", err)
	}
	if total := p.ResidentTotal(); total != 12 {
		t.Fatalf("ResidentTotal() after a spent commit = %d, want 12", total)
	}
}

func TestReleaseResidentReturnsSegments(t *testing.T) {
	p := impl.NewSegmentLeasePlanner(testPlanLimits())
	registerSector(t, p, "ridge", 0, 1)
	grant := grantSector(t, p, "ridge", 2, 16)
	commitSector(t, p, "ridge", grant.Token, 9)
	released, err := p.ReleaseResident("ridge")
	if err != nil {
		t.Fatalf("ReleaseResident failed: %v", err)
	}
	if released != 9 {
		t.Fatalf("ReleaseResident = %d, want 9", released)
	}
	if total := p.ResidentTotal(); total != 0 {
		t.Fatalf("ResidentTotal() = %d, want 0", total)
	}
	view, ok := p.SectorInfo("ridge")
	if !ok || view.Resident || view.Segments != 0 {
		t.Fatalf("SectorInfo = %+v/%v, want no resident segments", view, ok)
	}
	released, err = p.ReleaseResident("ridge")
	if err != nil || released != 0 {
		t.Fatalf("second ReleaseResident = %d/%v, want 0/nil", released, err)
	}
	if _, err := p.ReleaseResident("ghost"); !errors.Is(err, impl.ErrSectorMissing) {
		t.Fatalf("ReleaseResident on an unknown sector = %v, want ErrSectorMissing", err)
	}
	if stats := p.Stats(); stats.Released != 9 {
		t.Fatalf("Stats() = %+v, want 9 released segments", stats)
	}
}

func TestRebalanceClassWeights(t *testing.T) {
	p := impl.NewSegmentLeasePlanner(testPlanLimits())
	registerSector(t, p, "a", 0, 1)
	registerSector(t, p, "b", 0, 1)
	registerSector(t, p, "c", 1, 2)
	moved, err := p.Rebalance(0, 4)
	if err != nil {
		t.Fatalf("Rebalance failed: %v", err)
	}
	if moved != 2 {
		t.Fatalf("Rebalance moved %d sectors, want 2", moved)
	}
	a, _ := p.SectorInfo("a")
	b, _ := p.SectorInfo("b")
	c, _ := p.SectorInfo("c")
	if a.Weight != 4 || b.Weight != 4 || c.Weight != 2 {
		t.Fatalf("weights after Rebalance = %d/%d/%d, want 4/4/2", a.Weight, b.Weight, c.Weight)
	}
	if _, err := p.Rebalance(0, 0); !errors.Is(err, impl.ErrWeightInvalid) {
		t.Fatalf("Rebalance with zero weight = %v, want ErrWeightInvalid", err)
	}
	if _, err := p.Rebalance(7, 1); !errors.Is(err, impl.ErrClassInvalid) {
		t.Fatalf("Rebalance with a bad class = %v, want ErrClassInvalid", err)
	}
	if moved, err := p.Rebalance(5, 1); err != nil || moved != 0 {
		t.Fatalf("Rebalance for an empty class = %d/%v, want 0/nil", moved, err)
	}
}

func TestRegisterRejectsInvalidSector(t *testing.T) {
	p := impl.NewSegmentLeasePlanner(testPlanLimits())
	if _, err := p.RegisterSector("", 0, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("RegisterSector with an empty id = %v, want ErrInvalidArgument", err)
	}
	if _, err := p.RegisterSector("ridge", -1, 1); !errors.Is(err, impl.ErrClassInvalid) {
		t.Fatalf("RegisterSector with a bad class = %v, want ErrClassInvalid", err)
	}
	if _, err := p.RegisterSector("ridge", 0, 0); !errors.Is(err, impl.ErrWeightInvalid) {
		t.Fatalf("RegisterSector with zero weight = %v, want ErrWeightInvalid", err)
	}
	if _, err := p.RegisterSector("ridge", 0, testPlanLimits().MaxWeight+1); !errors.Is(err, impl.ErrWeightInvalid) {
		t.Fatalf("RegisterSector past the weight ceiling = %v, want ErrWeightInvalid", err)
	}
	if stats := p.Stats(); stats.Active != 0 || stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want four rejections and no sectors", stats)
	}
}

func TestGrantRejectsBudgetOutOfRange(t *testing.T) {
	p := impl.NewSegmentLeasePlanner(testPlanLimits())
	registerSector(t, p, "ridge", 0, 1)
	if _, err := p.GrantFrame(0, 0); !errors.Is(err, impl.ErrBudgetOutOfRange) {
		t.Fatalf("GrantFrame with zero budget = %v, want ErrBudgetOutOfRange", err)
	}
	if _, err := p.GrantFrame(0, testPlanLimits().MaxGrantSegments+1); !errors.Is(err, impl.ErrBudgetOutOfRange) {
		t.Fatalf("GrantFrame past the budget ceiling = %v, want ErrBudgetOutOfRange", err)
	}
	if outstanding := p.OutstandingLeases(); outstanding != 0 {
		t.Fatalf("OutstandingLeases() = %d, want 0 after rejected planning", outstanding)
	}
	if stats := p.Stats(); stats.Grants != 0 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two rejections without planning", stats)
	}
}

func TestCommitRejectsStaleEpoch(t *testing.T) {
	p := impl.NewSegmentLeasePlanner(testPlanLimits())
	registerSector(t, p, "ridge", 0, 1)
	grant := grantSector(t, p, "ridge", 5, 16)
	view, err := p.AdvanceEpoch("ridge", 2)
	if err != nil {
		t.Fatalf("AdvanceEpoch failed: %v", err)
	}
	if view.Epoch != 2 || view.LeaseToken != 0 {
		t.Fatalf("AdvanceEpoch = %+v, want epoch 2 without a lease", view)
	}
	if _, err := p.CommitLease("ridge", grant.Token, 8); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("CommitLease from the old epoch = %v, want ErrEpochStale", err)
	}
	if total := p.ResidentTotal(); total != 0 {
		t.Fatalf("ResidentTotal() = %d, want 0 after a stale commit", total)
	}
	if _, err := p.AdvanceEpoch("ridge", 1); !errors.Is(err, impl.ErrEpochRewind) {
		t.Fatalf("AdvanceEpoch backwards = %v, want ErrEpochRewind", err)
	}
	fresh := grantSector(t, p, "ridge", 6, 16)
	if fresh.Epoch != 2 {
		t.Fatalf("fresh grant = %+v, want epoch 2", fresh)
	}
	commitSector(t, p, "ridge", fresh.Token, 8)
	if total := p.ResidentTotal(); total != 8 {
		t.Fatalf("ResidentTotal() = %d, want 8 after the fresh commit", total)
	}
}

func TestExpireLeasesDropsGrants(t *testing.T) {
	p := impl.NewSegmentLeasePlanner(testPlanLimits())
	registerSector(t, p, "ridge", 0, 1)
	grant := grantSector(t, p, "ridge", 10, 16)
	if _, ok := p.LeaseInfo("ridge"); !ok {
		t.Fatalf("LeaseInfo = false, want the outstanding lease")
	}
	expired, err := p.ExpireLeases(13)
	if err != nil || expired != 0 {
		t.Fatalf("ExpireLeases(13) = %d/%v, want 0/nil", expired, err)
	}
	expired, err = p.ExpireLeases(grant.Expiry)
	if err != nil || expired != 1 {
		t.Fatalf("ExpireLeases(%d) = %d/%v, want 1/nil", grant.Expiry, expired, err)
	}
	if _, ok := p.LeaseInfo("ridge"); ok {
		t.Fatalf("LeaseInfo = true, want no lease after expiry")
	}
	if outstanding := p.OutstandingLeases(); outstanding != 0 {
		t.Fatalf("OutstandingLeases() = %d, want 0", outstanding)
	}
	if _, err := p.CommitLease("ridge", grant.Token, 4); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("CommitLease after expiry = %v, want ErrLeaseMissing", err)
	}
	if stats := p.Stats(); stats.Expiries != 1 || stats.Commits != 0 {
		t.Fatalf("Stats() = %+v, want one expiry without commits", stats)
	}
}

func TestSectorCapacityQuota(t *testing.T) {
	limits := testPlanLimits()
	limits.MaxSectors = 2
	p := impl.NewSegmentLeasePlanner(limits)
	registerSector(t, p, "a", 0, 1)
	registerSector(t, p, "b", 0, 1)
	if _, err := p.RegisterSector("c", 0, 1); !errors.Is(err, impl.ErrSectorCapacity) {
		t.Fatalf("RegisterSector over capacity = %v, want ErrSectorCapacity", err)
	}
	if stats := p.Stats(); stats.Active != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two active sectors and one rejection", stats)
	}
	if err := p.RetireSector("a"); err != nil {
		t.Fatalf("RetireSector failed: %v", err)
	}
	if _, ok := p.SectorInfo("a"); ok {
		t.Fatalf("SectorInfo(a) = true after retirement, want false")
	}
	registerSector(t, p, "c", 0, 1)
	if stats := p.Stats(); stats.Active != 2 || stats.Retired != 1 {
		t.Fatalf("Stats() = %+v, want two active sectors after replacement", stats)
	}
}

func TestWeightBudgetQuota(t *testing.T) {
	limits := testPlanLimits()
	limits.MaxWeight = 5
	p := impl.NewSegmentLeasePlanner(limits)
	registerSector(t, p, "a", 0, 3)
	if _, err := p.RegisterSector("b", 0, 3); !errors.Is(err, impl.ErrWeightBudget) {
		t.Fatalf("RegisterSector past the weight budget = %v, want ErrWeightBudget", err)
	}
	if stats := p.Stats(); stats.Active != 1 {
		t.Fatalf("Stats() = %+v, want one sector after the rejected registration", stats)
	}
	registerSector(t, p, "b", 0, 2)
	if _, err := p.SetWeight("a", 4); !errors.Is(err, impl.ErrWeightBudget) {
		t.Fatalf("SetWeight past the weight budget = %v, want ErrWeightBudget", err)
	}
	a, _ := p.SectorInfo("a")
	if a.Weight != 3 {
		t.Fatalf("weight after a rejected update = %d, want 3", a.Weight)
	}
	if _, err := p.Rebalance(0, 3); !errors.Is(err, impl.ErrWeightBudget) {
		t.Fatalf("Rebalance past the weight budget = %v, want ErrWeightBudget", err)
	}
}

func TestExportImportLedgerRestores(t *testing.T) {
	p := impl.NewSegmentLeasePlanner(testPlanLimits())
	registerSector(t, p, "north", 0, 1)
	registerSector(t, p, "south", 1, 2)
	northGrant := grantSector(t, p, "north", 5, 20)
	commitSector(t, p, "north", northGrant.Token, 8)
	southGrant := grantSector(t, p, "south", 6, 20)
	data, err := p.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	restored := impl.NewSegmentLeasePlanner(testPlanLimits())
	if err := restored.ImportLedger(data); err != nil {
		t.Fatalf("ImportLedger failed: %v", err)
	}
	north, ok := restored.SectorInfo("north")
	if !ok || north.Segments != 8 || !north.Resident || north.Epoch != 1 {
		t.Fatalf("restored north = %+v/%v, want 8 resident segments", north, ok)
	}
	south, ok := restored.SectorInfo("south")
	if !ok || south.LeaseToken != southGrant.Token {
		t.Fatalf("restored south = %+v/%v, want the outstanding lease", south, ok)
	}
	if outstanding := restored.OutstandingLeases(); outstanding != 1 {
		t.Fatalf("OutstandingLeases() = %d, want 1", outstanding)
	}
	if total := restored.ResidentTotal(); total != 8 {
		t.Fatalf("ResidentTotal() = %d, want 8", total)
	}
	if err := restored.AuditLedger(); err != nil {
		t.Fatalf("AuditLedger failed: %v", err)
	}
	commitSector(t, restored, "south", southGrant.Token, 5)
	if total := restored.ResidentTotal(); total != 13 {
		t.Fatalf("ResidentTotal() after resumed commit = %d, want 13", total)
	}
}

func TestImportRejectsMalformedLedger(t *testing.T) {
	p := impl.NewSegmentLeasePlanner(testPlanLimits())
	registerSector(t, p, "ridge", 0, 1)
	bad := [][]byte{nil, {}, []byte("{"), []byte(`{"sectors":`)}
	for i, payload := range bad {
		if err := p.ImportLedger(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("ImportLedger(payload %d) = %v, want ErrBadLedger", i, err)
		}
	}
	view, ok := p.SectorInfo("ridge")
	if !ok || view.SectorID != "ridge" || view.Epoch != 1 {
		t.Fatalf("SectorInfo after rejected imports = %+v/%v, want the original sector", view, ok)
	}
	if stats := p.Stats(); stats.Active != 1 || stats.Leases != 0 {
		t.Fatalf("Stats() = %+v, want the original planner untouched", stats)
	}
}

func TestConcurrentCommitsOnDistinctSectors(t *testing.T) {
	limits := testPlanLimits()
	limits.MaxSectors = 8
	p := impl.NewSegmentLeasePlanner(limits)
	ids := []string{"p1", "p2", "p3", "p4"}
	for _, id := range ids {
		registerSector(t, p, id, 0, 1)
	}
	grants := make(map[string]uint64, len(ids))
	all, err := p.GrantFrame(1, 40)
	if err != nil {
		t.Fatalf("GrantFrame failed: %v", err)
	}
	for _, grant := range all {
		grants[grant.SectorID] = grant.Token
	}
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		token, ok := grants[id]
		if !ok {
			t.Fatalf("GrantFrame issued no lease for %q: %+v", id, all)
		}
		wg.Add(1)
		go func(index int, sector string, lease uint64) {
			defer wg.Done()
			_, errs[index] = p.CommitLease(sector, lease, 10)
		}(i, id, token)
	}
	wg.Wait()
	for i, id := range ids {
		if errs[i] != nil {
			t.Fatalf("CommitLease(%q) failed: %v", id, errs[i])
		}
	}
	if total := p.ResidentTotal(); total != len(ids)*10 {
		t.Fatalf("ResidentTotal() = %d, want %d", total, len(ids)*10)
	}
	if residents := p.ResidentSectors(); residents != len(ids) {
		t.Fatalf("ResidentSectors() = %d, want %d", residents, len(ids))
	}
	if outstanding := p.OutstandingLeases(); outstanding != 0 {
		t.Fatalf("OutstandingLeases() = %d, want 0", outstanding)
	}
}
