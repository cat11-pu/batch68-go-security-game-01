package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-sbom-vuln-gate"
)

func testReachLimits() impl.ReachLimits {
	return impl.ReachLimits{
		MaxModules:  12,
		MaxEdges:    24,
		MaxFindings: 8,
		MaxWaivers:  6,
	}
}

func registerTestModule(t *testing.T, r *impl.ReachAdjudicator, module string) impl.ModuleView {
	t.Helper()
	view, err := r.RegisterModule(module)
	if err != nil {
		t.Fatalf("RegisterModule(%q) failed: %v", module, err)
	}
	return view
}

func linkTestCall(t *testing.T, r *impl.ReachAdjudicator, from, to string) impl.CallEdge {
	t.Helper()
	edge, err := r.LinkCall(from, to)
	if err != nil {
		t.Fatalf("LinkCall(%q, %q) failed: %v", from, to, err)
	}
	return edge
}

func pinTestRoot(t *testing.T, r *impl.ReachAdjudicator, root, module, entry string) impl.RootView {
	t.Helper()
	view, err := r.PinRoot(root, module, entry)
	if err != nil {
		t.Fatalf("PinRoot(%q, %q, %q) failed: %v", root, module, entry, err)
	}
	return view
}

func fileTestFinding(t *testing.T, r *impl.ReachAdjudicator, findingID, module, symbol string) impl.FindingView {
	t.Helper()
	view, err := r.FileFinding(impl.FindingView{FindingID: findingID, Module: module, Symbol: symbol})
	if err != nil {
		t.Fatalf("FileFinding(%q, %q, %q) failed: %v", findingID, module, symbol, err)
	}
	return view
}

func TestApplyLimitsAdoptsBounds(t *testing.T) {
	r := impl.NewReachAdjudicator(testReachLimits())
	next := impl.ReachLimits{MaxModules: 20, MaxEdges: 40, MaxFindings: 12, MaxWaivers: 10}
	if err := r.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := r.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
	if epoch := r.CurrentEpoch(); epoch != 0 {
		t.Fatalf("CurrentEpoch() = %d, want the initial epoch 0", epoch)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	r := impl.NewReachAdjudicator(testReachLimits())
	cases := []impl.ReachLimits{
		{MaxModules: 0, MaxEdges: 4, MaxFindings: 4, MaxWaivers: 4},
		{MaxModules: 4, MaxEdges: 0, MaxFindings: 4, MaxWaivers: 4},
		{MaxModules: 4, MaxEdges: 4, MaxFindings: 0, MaxWaivers: 4},
		{MaxModules: 4, MaxEdges: 4, MaxFindings: 4, MaxWaivers: 0},
	}
	for i, limits := range cases {
		if err := r.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, limits, err)
		}
	}
	if got := r.Limits(); got != testReachLimits() {
		t.Fatalf("Limits() = %+v, want the original bounds", got)
	}
}

func TestRegisterModuleReportsZeroGraph(t *testing.T) {
	r := impl.NewReachAdjudicator(testReachLimits())
	view := registerTestModule(t, r, "checkout")
	if view.Module != "checkout" || view.Calls != 0 || view.Findings != 0 || view.PinnedRoots != 0 {
		t.Fatalf("module view = %+v, want an isolated module with no counts", view)
	}
	stored, ok := r.ModuleAt("checkout")
	if !ok || stored != view {
		t.Fatalf("ModuleAt = %+v/%v, want the registered module", stored, ok)
	}
	if _, ok := r.ModuleAt("missing"); ok {
		t.Fatal("ModuleAt reports an unknown module")
	}
}

func TestLinkCallAdvancesEpoch(t *testing.T) {
	r := impl.NewReachAdjudicator(testReachLimits())
	registerTestModule(t, r, "checkout")
	registerTestModule(t, r, "pricing")
	before := r.CurrentEpoch()
	edge := linkTestCall(t, r, "checkout", "pricing")
	after := r.CurrentEpoch()
	if after <= before {
		t.Fatalf("CurrentEpoch() = %d after LinkCall, want it above %d", after, before)
	}
	if edge.From != "checkout" || edge.To != "pricing" || edge.Epoch != after {
		t.Fatalf("call edge = %+v, want checkout to pricing at epoch %d", edge, after)
	}
	calls := r.CallsOf("checkout")
	if len(calls) != 1 || calls[0].To != "pricing" {
		t.Fatalf("CallsOf(checkout) = %+v, want the single pricing edge", calls)
	}
	if calls := r.CallsOf("pricing"); len(calls) != 0 {
		t.Fatalf("CallsOf(pricing) = %+v, want no outgoing edge", calls)
	}
	view, ok := r.ModuleAt("checkout")
	if !ok || view.Calls != 1 {
		t.Fatalf("ModuleAt(checkout) = %+v/%v, want one outgoing call", view, ok)
	}
}

func TestFileFindingAnchorsToSymbol(t *testing.T) {
	r := impl.NewReachAdjudicator(testReachLimits())
	registerTestModule(t, r, "checkout")
	view := fileTestFinding(t, r, "F-1", "checkout", "deserialize")
	if view.FindingID != "F-1" || view.Module != "checkout" || view.Symbol != "deserialize" || view.State != impl.FindingActive {
		t.Fatalf("finding = %+v, want an active finding on checkout.deserialize", view)
	}
	stored, ok := r.FindingAt("F-1")
	if !ok || stored != view {
		t.Fatalf("FindingAt = %+v/%v, want the filed finding", stored, ok)
	}
	if err := r.RetractFinding("F-1"); err != nil {
		t.Fatalf("RetractFinding failed: %v", err)
	}
	retracted, ok := r.FindingAt("F-1")
	if !ok || retracted.State != impl.FindingRetracted {
		t.Fatalf("FindingAt after retract = %+v/%v, want a retracted finding", retracted, ok)
	}
	if _, err := r.FileFinding(impl.FindingView{FindingID: "F-1", Module: "checkout", Symbol: "other"}); !errors.Is(err, impl.ErrFindingExists) {
		t.Fatalf("re-file retracted identifier error = %v, want ErrFindingExists", err)
	}
	fileTestFinding(t, r, "F-2", "checkout", "other")
}

func TestAdjudicateLocalFindingBlocksAndRetractClears(t *testing.T) {
	r := impl.NewReachAdjudicator(testReachLimits())
	registerTestModule(t, r, "checkout")
	pinTestRoot(t, r, "build-1", "checkout", "main")
	fileTestFinding(t, r, "F-1", "checkout", "deserialize")
	verdict, err := r.Adjudicate("build-1")
	if !errors.Is(err, impl.ErrBlocked) {
		t.Fatalf("blocked adjudication error = %v, want ErrBlocked", err)
	}
	if verdict.State != impl.VerdictBlocked || !verdict.Blocked || verdict.Waived {
		t.Fatalf("verdict = %+v, want a blocked verdict", verdict)
	}
	if verdict.FindingID != "F-1" || verdict.Hops != 0 || len(verdict.Path) != 1 || verdict.Path[0] != "checkout" {
		t.Fatalf("verdict = %+v, want the local finding at hop zero", verdict)
	}
	if _, err := r.Adjudicate("build-1"); !errors.Is(err, impl.ErrVerdictSealed) {
		t.Fatalf("repeat adjudication error = %v, want ErrVerdictSealed", err)
	}
	if err := r.RetractFinding("F-1"); err != nil {
		t.Fatalf("RetractFinding failed: %v", err)
	}
	cleared, err := r.Adjudicate("build-1")
	if err != nil {
		t.Fatalf("adjudication after retract failed: %v", err)
	}
	if cleared.State != impl.VerdictClear || cleared.Blocked || cleared.FindingID != "" {
		t.Fatalf("verdict after retract = %+v, want a clear verdict", cleared)
	}
	if stored, ok := r.VerdictOf("build-1"); !ok || stored.State != impl.VerdictClear {
		t.Fatalf("VerdictOf = %+v/%v, want the clear verdict", stored, ok)
	}
}

func TestAdjudicateTransitivePathBlocks(t *testing.T) {
	r := impl.NewReachAdjudicator(testReachLimits())
	registerTestModule(t, r, "gateway")
	registerTestModule(t, r, "orders")
	registerTestModule(t, r, "codec")
	linkTestCall(t, r, "gateway", "orders")
	linkTestCall(t, r, "orders", "codec")
	pinTestRoot(t, r, "build-1", "gateway", "serve")
	fileTestFinding(t, r, "F-1", "codec", "decode")
	verdict, err := r.Adjudicate("build-1")
	if !errors.Is(err, impl.ErrBlocked) {
		t.Fatalf("transitive adjudication error = %v, want ErrBlocked", err)
	}
	if verdict.Hops != 2 || len(verdict.Path) != 3 {
		t.Fatalf("verdict = %+v, want a two hop path", verdict)
	}
	want := []string{"gateway", "orders", "codec"}
	for i, module := range want {
		if verdict.Path[i] != module {
			t.Fatalf("path = %+v, want %+v", verdict.Path, want)
		}
	}
	if verdict.FindingID != "F-1" || verdict.Epoch != r.CurrentEpoch() {
		t.Fatalf("verdict = %+v, want the finding at the current epoch", verdict)
	}
}

func TestAdjudicateUnreachableFindingClears(t *testing.T) {
	r := impl.NewReachAdjudicator(testReachLimits())
	registerTestModule(t, r, "gateway")
	registerTestModule(t, r, "orders")
	registerTestModule(t, r, "island")
	linkTestCall(t, r, "gateway", "orders")
	pinTestRoot(t, r, "build-1", "gateway", "serve")
	fileTestFinding(t, r, "F-1", "island", "decode")
	verdict, err := r.Adjudicate("build-1")
	if err != nil {
		t.Fatalf("clear adjudication failed: %v", err)
	}
	if verdict.State != impl.VerdictClear || verdict.Blocked || verdict.Waived || verdict.Hops != 0 || len(verdict.Path) != 0 {
		t.Fatalf("verdict = %+v, want a clear verdict without a path", verdict)
	}
	if verdict.Root != "build-1" {
		t.Fatalf("verdict root = %q, want build-1", verdict.Root)
	}
}

func TestAdjudicateRejectsUnknownRoot(t *testing.T) {
	r := impl.NewReachAdjudicator(testReachLimits())
	registerTestModule(t, r, "checkout")
	if _, err := r.Adjudicate(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty root error = %v, want ErrInvalidArgument", err)
	}
	if _, err := r.Adjudicate("ghost"); !errors.Is(err, impl.ErrRootUnknown) {
		t.Fatalf("unknown root error = %v, want ErrRootUnknown", err)
	}
	if _, err := r.PinRoot("build-1", "missing", "main"); !errors.Is(err, impl.ErrModuleUnknown) {
		t.Fatalf("pin on unknown module error = %v, want ErrModuleUnknown", err)
	}
	if _, err := r.PinRoot("", "checkout", "main"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty pin root error = %v, want ErrInvalidArgument", err)
	}
	pinTestRoot(t, r, "build-1", "checkout", "main")
	if _, err := r.PinRoot("build-1", "checkout", "other"); !errors.Is(err, impl.ErrRootExists) {
		t.Fatalf("duplicate root error = %v, want ErrRootExists", err)
	}
	if err := r.UnpinRoot("ghost"); !errors.Is(err, impl.ErrRootUnknown) {
		t.Fatalf("unpin unknown root error = %v, want ErrRootUnknown", err)
	}
	if _, ok := r.VerdictOf("ghost"); ok {
		t.Fatal("VerdictOf reports a verdict for an unknown root")
	}
}

func TestRegisterModuleRejectsDuplicate(t *testing.T) {
	r := impl.NewReachAdjudicator(testReachLimits())
	if _, err := r.RegisterModule(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty module error = %v, want ErrInvalidArgument", err)
	}
	registerTestModule(t, r, "checkout")
	if _, err := r.RegisterModule("checkout"); !errors.Is(err, impl.ErrModuleExists) {
		t.Fatalf("duplicate module error = %v, want ErrModuleExists", err)
	}
	if err := r.RemoveModule("missing"); !errors.Is(err, impl.ErrModuleUnknown) {
		t.Fatalf("remove unknown module error = %v, want ErrModuleUnknown", err)
	}
	if err := r.RemoveModule("checkout"); err != nil {
		t.Fatalf("RemoveModule failed: %v", err)
	}
	if _, ok := r.ModuleAt("checkout"); ok {
		t.Fatal("ModuleAt still reports the removed module")
	}
	registerTestModule(t, r, "checkout")
}

func TestLinkCallRejectsUnknownAndDuplicate(t *testing.T) {
	r := impl.NewReachAdjudicator(testReachLimits())
	registerTestModule(t, r, "checkout")
	registerTestModule(t, r, "pricing")
	if _, err := r.LinkCall("", "pricing"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty from error = %v, want ErrInvalidArgument", err)
	}
	if _, err := r.LinkCall("checkout", "checkout"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("self call error = %v, want ErrInvalidArgument", err)
	}
	if _, err := r.LinkCall("checkout", "missing"); !errors.Is(err, impl.ErrModuleUnknown) {
		t.Fatalf("unknown target error = %v, want ErrModuleUnknown", err)
	}
	linkTestCall(t, r, "checkout", "pricing")
	if _, err := r.LinkCall("checkout", "pricing"); !errors.Is(err, impl.ErrEdgeExists) {
		t.Fatalf("duplicate call error = %v, want ErrEdgeExists", err)
	}
	if err := r.UnlinkCall("pricing", "checkout"); !errors.Is(err, impl.ErrEdgeUnknown) {
		t.Fatalf("unlink unknown call error = %v, want ErrEdgeUnknown", err)
	}
	if err := r.UnlinkCall("checkout", "pricing"); err != nil {
		t.Fatalf("UnlinkCall failed: %v", err)
	}
	if calls := r.CallsOf("checkout"); len(calls) != 0 {
		t.Fatalf("CallsOf after unlink = %+v, want no calls", calls)
	}
}

func TestWaiverDefersUntilExpiryEpoch(t *testing.T) {
	r := impl.NewReachAdjudicator(testReachLimits())
	registerTestModule(t, r, "checkout")
	pinTestRoot(t, r, "build-1", "checkout", "main")
	fileTestFinding(t, r, "F-1", "checkout", "deserialize")
	if _, err := r.Adjudicate("build-1"); !errors.Is(err, impl.ErrBlocked) {
		t.Fatalf("pre-waiver adjudication error = %v, want ErrBlocked", err)
	}
	epoch := r.CurrentEpoch()
	waiver, err := r.GrantWaiver("build-1", "F-1", epoch+1)
	if err != nil {
		t.Fatalf("GrantWaiver failed: %v", err)
	}
	if waiver.Root != "build-1" || waiver.FindingID != "F-1" ||
		waiver.GrantEpoch != epoch || waiver.ExpiryEpoch != epoch+1 || waiver.State != impl.WaiverActive {
		t.Fatalf("waiver = %+v, want an active waiver until epoch %d", waiver, epoch+1)
	}
	verdict, err := r.Adjudicate("build-1")
	if err != nil {
		t.Fatalf("waived adjudication failed: %v", err)
	}
	if verdict.State != impl.VerdictWaived || !verdict.Waived || verdict.Blocked || verdict.FindingID != "F-1" {
		t.Fatalf("verdict = %+v, want a waived verdict", verdict)
	}
	if next, err := r.AdvanceEpoch(); err != nil || next != epoch+1 {
		t.Fatalf("AdvanceEpoch = %d/%v, want %d", next, err, epoch+1)
	}
	if _, err := r.Adjudicate("build-1"); !errors.Is(err, impl.ErrBlocked) {
		t.Fatalf("adjudication at the expiry epoch error = %v, want ErrBlocked", err)
	}
	expired, ok := r.WaiverAt("build-1", "F-1")
	if !ok || expired.State != impl.WaiverExpired {
		t.Fatalf("WaiverAt = %+v/%v, want an expired waiver", expired, ok)
	}
}

func TestWaiverRejectsInvalidGrantAndRevocation(t *testing.T) {
	r := impl.NewReachAdjudicator(testReachLimits())
	registerTestModule(t, r, "checkout")
	registerTestModule(t, r, "island")
	pinTestRoot(t, r, "build-1", "checkout", "main")
	fileTestFinding(t, r, "F-1", "checkout", "deserialize")
	fileTestFinding(t, r, "F-2", "island", "decode")
	epoch := r.CurrentEpoch()
	if _, err := r.GrantWaiver("", "F-1", epoch+1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty root waiver error = %v, want ErrInvalidArgument", err)
	}
	if _, err := r.GrantWaiver("build-1", "F-1", epoch); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("expired grant error = %v, want ErrInvalidArgument", err)
	}
	if _, err := r.GrantWaiver("ghost", "F-1", epoch+1); !errors.Is(err, impl.ErrRootUnknown) {
		t.Fatalf("unknown root waiver error = %v, want ErrRootUnknown", err)
	}
	if _, err := r.GrantWaiver("build-1", "F-missing", epoch+1); !errors.Is(err, impl.ErrFindingUnknown) {
		t.Fatalf("unknown finding waiver error = %v, want ErrFindingUnknown", err)
	}
	if _, err := r.GrantWaiver("build-1", "F-1", epoch+1); err != nil {
		t.Fatalf("GrantWaiver failed: %v", err)
	}
	if _, err := r.GrantWaiver("build-1", "F-1", epoch+2); !errors.Is(err, impl.ErrWaiverExists) {
		t.Fatalf("duplicate waiver error = %v, want ErrWaiverExists", err)
	}
	if err := r.RevokeWaiver("build-1", "F-2"); !errors.Is(err, impl.ErrWaiverUnknown) {
		t.Fatalf("revoke unknown waiver error = %v, want ErrWaiverUnknown", err)
	}
	if err := r.RevokeWaiver("build-1", "F-1"); err != nil {
		t.Fatalf("RevokeWaiver failed: %v", err)
	}
	revoked, ok := r.WaiverAt("build-1", "F-1")
	if !ok || revoked.State != impl.WaiverRevoked {
		t.Fatalf("WaiverAt after revoke = %+v/%v, want a revoked waiver", revoked, ok)
	}
	if _, err := r.Adjudicate("build-1"); !errors.Is(err, impl.ErrBlocked) {
		t.Fatalf("adjudication after revoke error = %v, want ErrBlocked", err)
	}
}

func TestModuleAndEdgeCapsEnforced(t *testing.T) {
	moduleCfg := testReachLimits()
	moduleCfg.MaxModules = 2
	r := impl.NewReachAdjudicator(moduleCfg)
	registerTestModule(t, r, "one")
	registerTestModule(t, r, "two")
	if _, err := r.RegisterModule("three"); !errors.Is(err, impl.ErrModuleCap) {
		t.Fatalf("over module cap error = %v, want ErrModuleCap", err)
	}
	if err := r.RemoveModule("one"); err != nil {
		t.Fatalf("RemoveModule failed: %v", err)
	}
	registerTestModule(t, r, "three")

	edgeCfg := testReachLimits()
	edgeCfg.MaxModules = 4
	edgeCfg.MaxEdges = 2
	e := impl.NewReachAdjudicator(edgeCfg)
	registerTestModule(t, e, "a")
	registerTestModule(t, e, "b")
	registerTestModule(t, e, "c")
	linkTestCall(t, e, "a", "b")
	linkTestCall(t, e, "b", "c")
	if _, err := e.LinkCall("a", "c"); !errors.Is(err, impl.ErrEdgeCap) {
		t.Fatalf("over edge cap error = %v, want ErrEdgeCap", err)
	}
	if err := e.RemoveModule("b"); err != nil {
		t.Fatalf("RemoveModule(b) failed: %v", err)
	}
	if calls := e.CallsOf("a"); len(calls) != 0 {
		t.Fatalf("CallsOf(a) after removing b = %+v, want the incident edge dropped", calls)
	}
	linkTestCall(t, e, "a", "c")
}

func TestFindingAndWaiverCapsEnforced(t *testing.T) {
	findingCfg := testReachLimits()
	findingCfg.MaxFindings = 2
	r := impl.NewReachAdjudicator(findingCfg)
	registerTestModule(t, r, "checkout")
	fileTestFinding(t, r, "F-1", "checkout", "one")
	fileTestFinding(t, r, "F-2", "checkout", "two")
	if _, err := r.FileFinding(impl.FindingView{FindingID: "F-3", Module: "checkout", Symbol: "three"}); !errors.Is(err, impl.ErrFindingCap) {
		t.Fatalf("over finding cap error = %v, want ErrFindingCap", err)
	}
	if err := r.RetractFinding("F-1"); err != nil {
		t.Fatalf("RetractFinding failed: %v", err)
	}
	fileTestFinding(t, r, "F-3", "checkout", "three")

	waiverCfg := testReachLimits()
	waiverCfg.MaxFindings = 3
	waiverCfg.MaxWaivers = 2
	w := impl.NewReachAdjudicator(waiverCfg)
	registerTestModule(t, w, "checkout")
	pinTestRoot(t, w, "root-1", "checkout", "main")
	pinTestRoot(t, w, "root-2", "checkout", "main")
	pinTestRoot(t, w, "root-3", "checkout", "main")
	fileTestFinding(t, w, "F-1", "checkout", "one")
	fileTestFinding(t, w, "F-2", "checkout", "two")
	epoch := w.CurrentEpoch()
	if _, err := w.GrantWaiver("root-1", "F-1", epoch+2); err != nil {
		t.Fatalf("GrantWaiver(root-1) failed: %v", err)
	}
	if _, err := w.GrantWaiver("root-2", "F-2", epoch+2); err != nil {
		t.Fatalf("GrantWaiver(root-2) failed: %v", err)
	}
	if _, err := w.GrantWaiver("root-3", "F-1", epoch+2); !errors.Is(err, impl.ErrWaiverCap) {
		t.Fatalf("over waiver cap error = %v, want ErrWaiverCap", err)
	}
	if err := w.RevokeWaiver("root-1", "F-1"); err != nil {
		t.Fatalf("RevokeWaiver failed: %v", err)
	}
	if _, err := w.GrantWaiver("root-3", "F-1", epoch+2); err != nil {
		t.Fatalf("GrantWaiver after revoke failed: %v", err)
	}
}

func TestExportLedgerRestoresEpochAndWaivers(t *testing.T) {
	r := impl.NewReachAdjudicator(testReachLimits())
	registerTestModule(t, r, "gateway")
	registerTestModule(t, r, "codec")
	linkTestCall(t, r, "gateway", "codec")
	pinTestRoot(t, r, "build-1", "gateway", "serve")
	fileTestFinding(t, r, "F-1", "codec", "decode")
	if _, err := r.Adjudicate("build-1"); !errors.Is(err, impl.ErrBlocked) {
		t.Fatalf("pre-waiver adjudication error = %v, want ErrBlocked", err)
	}
	epoch := r.CurrentEpoch()
	if _, err := r.GrantWaiver("build-1", "F-1", epoch+2); err != nil {
		t.Fatalf("GrantWaiver failed: %v", err)
	}
	if _, err := r.Adjudicate("build-1"); err != nil {
		t.Fatalf("waived adjudication failed: %v", err)
	}
	data, err := r.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportLedger returned an empty ledger")
	}
	restored := impl.NewReachAdjudicator(testReachLimits())
	if err := restored.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger failed: %v", err)
	}
	if got := restored.CurrentEpoch(); got != epoch {
		t.Fatalf("restored CurrentEpoch = %d, want %d", got, epoch)
	}
	if _, ok := restored.ModuleAt("codec"); !ok {
		t.Fatal("restored ledger is missing the codec module")
	}
	if finding, ok := restored.FindingAt("F-1"); !ok || finding.Symbol != "decode" {
		t.Fatalf("restored finding = %+v/%v, want the decode finding", finding, ok)
	}
	if waiver, ok := restored.WaiverAt("build-1", "F-1"); !ok || waiver.State != impl.WaiverActive || waiver.ExpiryEpoch != epoch+2 {
		t.Fatalf("restored waiver = %+v/%v, want an active waiver expiring at %d", waiver, ok, epoch+2)
	}
	if verdict, ok := restored.VerdictOf("build-1"); !ok || verdict.State != impl.VerdictWaived {
		t.Fatalf("restored verdict = %+v/%v, want the waived verdict", verdict, ok)
	}
	if _, err := restored.AdvanceEpoch(); err != nil {
		t.Fatalf("AdvanceEpoch failed: %v", err)
	}
	partial, err := restored.Adjudicate("build-1")
	if err != nil || partial.State != impl.VerdictWaived {
		t.Fatalf("adjudication one epoch before expiry = %+v/%v, want waived", partial, err)
	}
	if _, err := restored.AdvanceEpoch(); err != nil {
		t.Fatalf("AdvanceEpoch failed: %v", err)
	}
	if _, err := restored.Adjudicate("build-1"); !errors.Is(err, impl.ErrBlocked) {
		t.Fatalf("adjudication at restored expiry error = %v, want ErrBlocked", err)
	}
}

func TestLoadLedgerRejectsMalformed(t *testing.T) {
	r := impl.NewReachAdjudicator(testReachLimits())
	registerTestModule(t, r, "checkout")
	fileTestFinding(t, r, "F-1", "checkout", "deserialize")
	epoch := r.CurrentEpoch()
	data, err := r.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	if err := r.LoadLedger(nil); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("nil ledger error = %v, want ErrBadLedger", err)
	}
	if err := r.LoadLedger(data[:len(data)/2]); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("truncated ledger error = %v, want ErrBadLedger", err)
	}
	if err := r.LoadLedger([]byte("{not-a-ledger")); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("garbage ledger error = %v, want ErrBadLedger", err)
	}
	if err := r.LoadLedger([]byte("{}")); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("empty object ledger error = %v, want ErrBadLedger", err)
	}
	if _, ok := r.ModuleAt("checkout"); !ok {
		t.Fatal("module disappeared after rejected ledgers")
	}
	if finding, ok := r.FindingAt("F-1"); !ok || finding.Symbol != "deserialize" {
		t.Fatalf("finding after rejected ledgers = %+v/%v, want the original finding", finding, ok)
	}
	if got := r.CurrentEpoch(); got != epoch {
		t.Fatalf("CurrentEpoch after rejected ledgers = %d, want %d", got, epoch)
	}
}

func TestConcurrentDistinctRootsAdjudicated(t *testing.T) {
	limits := testReachLimits()
	limits.MaxModules = 16
	limits.MaxEdges = 32
	limits.MaxFindings = 16
	limits.MaxWaivers = 16
	r := impl.NewReachAdjudicator(limits)
	const workers = 8
	for i := 0; i < workers; i++ {
		module := fmt.Sprintf("mod-%02d", i)
		registerTestModule(t, r, module)
		fileTestFinding(t, r, fmt.Sprintf("F-%02d", i), module, "entry")
		pinTestRoot(t, r, fmt.Sprintf("root-%02d", i), module, "main")
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = r.Adjudicate(fmt.Sprintf("root-%02d", i))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if !errors.Is(err, impl.ErrBlocked) {
			t.Fatalf("adjudication %d error = %v, want ErrBlocked", i, err)
		}
	}
	for i := 0; i < workers; i++ {
		verdict, ok := r.VerdictOf(fmt.Sprintf("root-%02d", i))
		if !ok || !verdict.Blocked || verdict.FindingID != fmt.Sprintf("F-%02d", i) {
			t.Fatalf("verdict %d = %+v/%v, want the matching blocked verdict", i, verdict, ok)
		}
	}
}
