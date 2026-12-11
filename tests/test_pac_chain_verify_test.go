package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-kerberos-s4u-delegation"
)

func testChainLimits() impl.ChainLimits {
	return impl.ChainLimits{
		MaxPACs:             8,
		MaxGroups:           8,
		MaxExpansion:        3,
		MaxChainDepth:       4,
		MaxPACBytes:         256,
		MaxComparePerVerify: 8,
	}
}

func newVerifier(t *testing.T) *impl.PacChainVerifier {
	t.Helper()
	return newVerifierWith(t, testChainLimits())
}

func newVerifierWith(t *testing.T, limits impl.ChainLimits) *impl.PacChainVerifier {
	t.Helper()
	v := impl.NewPacChainVerifier(limits)
	if err := v.AdvanceRealmKey("EXAMPLE", 1); err != nil {
		t.Fatalf("AdvanceRealmKey failed: %v", err)
	}
	return v
}

func openRoot(t *testing.T, v *impl.PacChainVerifier, principal string, groups []string) impl.PACView {
	t.Helper()
	view, err := v.OpenPAC(principal, "EXAMPLE", "", groups)
	if err != nil {
		t.Fatalf("OpenPAC(%q) failed: %v", principal, err)
	}
	return view
}

func openChild(t *testing.T, v *impl.PacChainVerifier, principal, parent string, groups []string) impl.PACView {
	t.Helper()
	view, err := v.OpenPAC(principal, "EXAMPLE", parent, groups)
	if err != nil {
		t.Fatalf("OpenPAC(%q, parent %q) failed: %v", principal, parent, err)
	}
	return view
}

func signPAC(t *testing.T, v *impl.PacChainVerifier, pacID string) impl.PACView {
	t.Helper()
	view, err := v.SignPAC(pacID)
	if err != nil {
		t.Fatalf("SignPAC(%q) failed: %v", pacID, err)
	}
	return view
}

func verifyPAC(t *testing.T, v *impl.PacChainVerifier, pacID string) impl.VerifyResult {
	t.Helper()
	result, err := v.Verify(pacID)
	if err != nil {
		t.Fatalf("Verify(%q) failed: %v", pacID, err)
	}
	return result
}

func hasGroups(groups []string, want ...string) bool {
	present := make(map[string]bool, len(groups))
	for _, group := range groups {
		present[group] = true
	}
	for _, group := range want {
		if !present[group] {
			return false
		}
	}
	return true
}

func TestApplyLimitsReplacesBounds(t *testing.T) {
	v := impl.NewPacChainVerifier(testChainLimits())
	next := impl.ChainLimits{
		MaxPACs:             6,
		MaxGroups:           10,
		MaxExpansion:        4,
		MaxChainDepth:       5,
		MaxPACBytes:         512,
		MaxComparePerVerify: 12,
	}
	if err := v.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := v.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
	for n := 1; n <= 6; n++ {
		root := openRoot(t, v, fmt.Sprintf("svc/root-%d", n), []string{"users"})
		signPAC(t, v, root.PACID)
	}
	if got := v.PACCount(); got != 6 {
		t.Fatalf("PACCount() = %d, want 6", got)
	}
	if got := v.ActivePACs(); got != 6 {
		t.Fatalf("ActivePACs() = %d, want 6", got)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	base := testChainLimits()
	v := impl.NewPacChainVerifier(base)
	cases := []impl.ChainLimits{
		{MaxPACs: 0, MaxGroups: 8, MaxExpansion: 3, MaxChainDepth: 4, MaxPACBytes: 256, MaxComparePerVerify: 8},
		{MaxPACs: 8, MaxGroups: 0, MaxExpansion: 3, MaxChainDepth: 4, MaxPACBytes: 256, MaxComparePerVerify: 8},
		{MaxPACs: 8, MaxGroups: 8, MaxExpansion: 0, MaxChainDepth: 4, MaxPACBytes: 256, MaxComparePerVerify: 8},
		{MaxPACs: 8, MaxGroups: 8, MaxExpansion: 3, MaxChainDepth: 0, MaxPACBytes: 256, MaxComparePerVerify: 8},
		{MaxPACs: 8, MaxGroups: 8, MaxExpansion: 3, MaxChainDepth: 4, MaxPACBytes: 0, MaxComparePerVerify: 8},
		{MaxPACs: 8, MaxGroups: 8, MaxExpansion: 3, MaxChainDepth: 4, MaxPACBytes: 256, MaxComparePerVerify: 0},
	}
	for n, limits := range cases {
		if err := v.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", n, limits, err)
		}
	}
	if got := v.Limits(); got != base {
		t.Fatalf("Limits() = %+v, want the original bounds %+v", got, base)
	}
}

func TestRealmKeyAdvancesMonotonically(t *testing.T) {
	v := impl.NewPacChainVerifier(testChainLimits())
	if err := v.AdvanceRealmKey("EXAMPLE", 1); err != nil {
		t.Fatalf("AdvanceRealmKey(EXAMPLE, 1) failed: %v", err)
	}
	if generation, ok := v.RealmKey("EXAMPLE"); !ok || generation != 1 {
		t.Fatalf("RealmKey(EXAMPLE) = %d/%v, want 1/true", generation, ok)
	}
	if err := v.AdvanceRealmKey("EXAMPLE", 1); !errors.Is(err, impl.ErrRealmKeyRegressed) {
		t.Fatalf("repeated generation error = %v, want ErrRealmKeyRegressed", err)
	}
	if err := v.AdvanceRealmKey("EXAMPLE", 3); err != nil {
		t.Fatalf("AdvanceRealmKey(EXAMPLE, 3) failed: %v", err)
	}
	if generation, ok := v.RealmKey("EXAMPLE"); !ok || generation != 3 {
		t.Fatalf("RealmKey(EXAMPLE) = %d/%v, want 3/true", generation, ok)
	}
	if err := v.AdvanceRealmKey("", 4); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty realm error = %v, want ErrInvalidArgument", err)
	}
	if stats := v.Stats(); stats.Realms != 1 {
		t.Fatalf("stats = %+v, want one realm", stats)
	}
}

func TestOpenPACStartsDraft(t *testing.T) {
	v := newVerifier(t)
	view := openRoot(t, v, "svc/report", []string{"users", "devs"})
	if view.PACID == "" || view.Principal != "svc/report" || view.Realm != "EXAMPLE" || view.ParentID != "" {
		t.Fatalf("pac view = %+v, want a root buffer for svc/report", view)
	}
	if view.State != impl.PACDraft || view.Generation != 0 || view.Depth != 0 || view.ChainState != impl.ChainIntact {
		t.Fatalf("pac view = %+v, want a draft intact root at generation zero", view)
	}
	if len(view.Groups) != 2 || !hasGroups(view.Groups, "users", "devs") {
		t.Fatalf("groups = %+v, want users and devs", view.Groups)
	}
	if stored, ok := v.PAC(view.PACID); !ok || stored.State != impl.PACDraft {
		t.Fatalf("PAC = %+v/%v, want the draft buffer", stored, ok)
	}
	if pacs := v.PACs("svc/report"); len(pacs) != 1 || pacs[0].PACID != view.PACID {
		t.Fatalf("PACs = %+v, want the opened buffer", pacs)
	}
	if got := v.PACCount(); got != 1 {
		t.Fatalf("PACCount() = %d, want 1", got)
	}
	if got := v.ActivePACs(); got != 0 {
		t.Fatalf("ActivePACs() = %d, want 0 while only a draft exists", got)
	}
	if got := v.ChainDepthOf(view.PACID); got != 0 {
		t.Fatalf("ChainDepthOf() = %d, want 0", got)
	}
	if stats := v.Stats(); stats.DraftPACs != 1 || stats.SignedPACs != 0 {
		t.Fatalf("stats = %+v, want one draft buffer", stats)
	}
}

func TestSignPACTracksGeneration(t *testing.T) {
	v := newVerifier(t)
	root := openRoot(t, v, "svc/report", []string{"users"})
	signed := signPAC(t, v, root.PACID)
	if signed.State != impl.PACSigned || signed.Generation != 1 {
		t.Fatalf("signed pac = %+v, want a signed buffer at generation one", signed)
	}
	if got := v.ActivePACs(); got != 1 {
		t.Fatalf("ActivePACs() = %d, want 1", got)
	}
	if stats := v.Stats(); stats.SignedPACs != 1 || stats.DraftPACs != 0 {
		t.Fatalf("stats = %+v, want one signed buffer", stats)
	}
	links, err := v.ChainOf(root.PACID)
	if err != nil {
		t.Fatalf("ChainOf failed: %v", err)
	}
	if len(links) != 1 || links[0].PACID != root.PACID || links[0].Generation != 1 || links[0].Groups != 1 || links[0].Added != 0 {
		t.Fatalf("links = %+v, want one root link at generation one", links)
	}
	if got := v.Sequence(); got < 2 {
		t.Fatalf("Sequence() = %d, want at least 2 after opening and signing", got)
	}
}

func TestChildExtendsGroupsAndVerifies(t *testing.T) {
	v := newVerifier(t)
	root := openRoot(t, v, "svc/root", []string{"users"})
	signPAC(t, v, root.PACID)
	child := openChild(t, v, "svc/child", root.PACID, []string{"users", "devs"})
	if child.Depth != 1 || child.ParentID != root.PACID || child.State != impl.PACDraft {
		t.Fatalf("child = %+v, want a draft one hop below %q", child, root.PACID)
	}
	headroom, ok := v.ExpansionHeadroom(child.PACID)
	if !ok || headroom != 2 {
		t.Fatalf("ExpansionHeadroom = %d/%v, want 2/true", headroom, ok)
	}
	extended, err := v.ExtendGroups(child.PACID, []string{"ops"})
	if err != nil {
		t.Fatalf("ExtendGroups failed: %v", err)
	}
	if len(extended.Groups) != 3 || !hasGroups(extended.Groups, "users", "devs", "ops") {
		t.Fatalf("groups = %+v, want users, devs and ops", extended.Groups)
	}
	signPAC(t, v, child.PACID)
	result := verifyPAC(t, v, child.PACID)
	if !result.Valid || result.Links != 2 || result.Generation != 1 || result.PACID != child.PACID {
		t.Fatalf("verify result = %+v, want a valid two-link chain at generation one", result)
	}
	if !hasGroups(result.Groups, "users", "devs", "ops") {
		t.Fatalf("verified groups = %+v, want the expanded group set", result.Groups)
	}
	if groups, err := v.ExpandedGroups(child.PACID); err != nil || len(groups) != 3 {
		t.Fatalf("ExpandedGroups = %+v/%v, want three groups", groups, err)
	}
	if stats := v.Stats(); stats.Verifies != 1 || stats.SignedPACs != 2 {
		t.Fatalf("stats = %+v, want one verify and two signed buffers", stats)
	}
}

func TestTrimGroupsOnDraft(t *testing.T) {
	v := newVerifier(t)
	root := openRoot(t, v, "svc/root", []string{"users", "devs", "ops"})
	trimmed, err := v.TrimGroups(root.PACID, []string{"ops"})
	if err != nil {
		t.Fatalf("TrimGroups failed: %v", err)
	}
	if len(trimmed.Groups) != 2 || hasGroups(trimmed.Groups, "ops") || !hasGroups(trimmed.Groups, "users", "devs") {
		t.Fatalf("groups = %+v, want users and devs", trimmed.Groups)
	}
	if _, err := v.TrimGroups(root.PACID, []string{"missing"}); !errors.Is(err, impl.ErrGroupUnknown) {
		t.Fatalf("unknown trim error = %v, want ErrGroupUnknown", err)
	}
	signPAC(t, v, root.PACID)
	if _, err := v.TrimGroups(root.PACID, []string{"devs"}); !errors.Is(err, impl.ErrPACSealed) {
		t.Fatalf("trim signed error = %v, want ErrPACSealed", err)
	}
}

func TestOpenPACRejectsUnknownParent(t *testing.T) {
	v := newVerifier(t)
	if _, err := v.OpenPAC("svc/child", "EXAMPLE", "missing-parent", []string{"users"}); !errors.Is(err, impl.ErrChainBreak) {
		t.Fatalf("unknown parent error = %v, want ErrChainBreak", err)
	}
	if got := v.PACCount(); got != 0 {
		t.Fatalf("PACCount() = %d, want 0", got)
	}
}

func TestOpenPACRejectsDraftParent(t *testing.T) {
	v := newVerifier(t)
	root := openRoot(t, v, "svc/root", []string{"users"})
	if _, err := v.OpenPAC("svc/child", "EXAMPLE", root.PACID, []string{"users", "devs"}); !errors.Is(err, impl.ErrParentDraft) {
		t.Fatalf("draft parent error = %v, want ErrParentDraft", err)
	}
	if got := v.PACCount(); got != 1 {
		t.Fatalf("PACCount() = %d, want only the parent", got)
	}
}

func TestGroupBudgetsRejectDuplicatesAndOverflow(t *testing.T) {
	limits := testChainLimits()
	limits.MaxExpansion = 1
	limits.MaxGroups = 4
	limits.MaxPACBytes = 64
	v := newVerifierWith(t, limits)
	root := openRoot(t, v, "svc/root", []string{"users"})
	if _, err := v.ExtendGroups(root.PACID, []string{"devs", "devs"}); !errors.Is(err, impl.ErrGroupDuplicate) {
		t.Fatalf("duplicate group error = %v, want ErrGroupDuplicate", err)
	}
	if _, err := v.ExtendGroups(root.PACID, []string{"devs", "ops"}); !errors.Is(err, impl.ErrExpansionCap) {
		t.Fatalf("over expansion error = %v, want ErrExpansionCap", err)
	}
	if _, err := v.ExtendGroups(root.PACID, []string{"devs"}); err != nil {
		t.Fatalf("ExtendGroups within budget failed: %v", err)
	}
	if _, err := v.ExtendGroups(root.PACID, []string{"ops"}); !errors.Is(err, impl.ErrExpansionCap) {
		t.Fatalf("cumulative expansion error = %v, want ErrExpansionCap", err)
	}
	groupLimits := testChainLimits()
	groupLimits.MaxGroups = 2
	groupV := newVerifierWith(t, groupLimits)
	groupRoot := openRoot(t, groupV, "svc/root", []string{"users"})
	if _, err := groupV.ExtendGroups(groupRoot.PACID, []string{"devs", "ops"}); !errors.Is(err, impl.ErrGroupBudget) {
		t.Fatalf("group budget error = %v, want ErrGroupBudget", err)
	}
	byteLimits := testChainLimits()
	byteLimits.MaxPACBytes = 12
	byteV := newVerifierWith(t, byteLimits)
	if _, err := byteV.OpenPAC("svc/root", "EXAMPLE", "", []string{"aaaaaaaa", "bbbbbbbb"}); !errors.Is(err, impl.ErrPACBytes) {
		t.Fatalf("pac bytes error = %v, want ErrPACBytes", err)
	}
}

func TestVerifyRejectsStaleSignature(t *testing.T) {
	v := newVerifier(t)
	root := openRoot(t, v, "svc/root", []string{"users"})
	signPAC(t, v, root.PACID)
	if err := v.AdvanceRealmKey("EXAMPLE", 2); err != nil {
		t.Fatalf("AdvanceRealmKey failed: %v", err)
	}
	if _, err := v.Verify(root.PACID); !errors.Is(err, impl.ErrStaleSignature) {
		t.Fatalf("stale signature error = %v, want ErrStaleSignature", err)
	}
	if stats := v.Stats(); stats.StaleRejects != 1 {
		t.Fatalf("stats = %+v, want one stale rejection", stats)
	}
	fresh := openRoot(t, v, "svc/fresh", []string{"users"})
	signPAC(t, v, fresh.PACID)
	if result := verifyPAC(t, v, fresh.PACID); !result.Valid || result.Generation != 2 {
		t.Fatalf("fresh verification = %+v, want a valid generation two chain", result)
	}
}

func TestVerifyRejectsBrokenChainAndRepairs(t *testing.T) {
	v := newVerifier(t)
	root := openRoot(t, v, "svc/root", []string{"users"})
	signPAC(t, v, root.PACID)
	child := openChild(t, v, "svc/child", root.PACID, []string{"users", "devs"})
	signPAC(t, v, child.PACID)
	verifyPAC(t, v, child.PACID)
	broken, err := v.BreakChain(child.PACID)
	if err != nil {
		t.Fatalf("BreakChain failed: %v", err)
	}
	if broken.ChainState != impl.ChainBroken {
		t.Fatalf("ChainState = %q, want broken", broken.ChainState)
	}
	if _, err := v.Verify(child.PACID); !errors.Is(err, impl.ErrChainBroken) {
		t.Fatalf("broken chain error = %v, want ErrChainBroken", err)
	}
	repaired, err := v.RepairChain(child.PACID)
	if err != nil {
		t.Fatalf("RepairChain failed: %v", err)
	}
	if repaired.ChainState != impl.ChainIntact {
		t.Fatalf("ChainState = %q, want intact", repaired.ChainState)
	}
	if result := verifyPAC(t, v, child.PACID); !result.Valid || result.Links != 2 {
		t.Fatalf("verification after repair = %+v, want a valid two-link chain", result)
	}
	if _, err := v.BreakChain("missing"); !errors.Is(err, impl.ErrPACUnknown) {
		t.Fatalf("break unknown error = %v, want ErrPACUnknown", err)
	}
}

func TestRetireRejectsVerification(t *testing.T) {
	v := newVerifier(t)
	root := openRoot(t, v, "svc/root", []string{"users"})
	signPAC(t, v, root.PACID)
	retired, err := v.RetirePAC(root.PACID)
	if err != nil {
		t.Fatalf("RetirePAC failed: %v", err)
	}
	if retired.State != impl.PACRetired {
		t.Fatalf("state = %q, want retired", retired.State)
	}
	if got := v.ActivePACs(); got != 0 {
		t.Fatalf("ActivePACs() = %d, want 0", got)
	}
	if _, err := v.Verify(root.PACID); !errors.Is(err, impl.ErrPACRetired) {
		t.Fatalf("retired verification error = %v, want ErrPACRetired", err)
	}
	if _, err := v.RetirePAC(root.PACID); !errors.Is(err, impl.ErrPACRetired) {
		t.Fatalf("second retire error = %v, want ErrPACRetired", err)
	}
	if _, err := v.ExtendGroups(root.PACID, []string{"ops"}); !errors.Is(err, impl.ErrPACSealed) {
		t.Fatalf("extend retired error = %v, want ErrPACSealed", err)
	}
	if stats := v.Stats(); stats.RetiredPACs != 1 {
		t.Fatalf("stats = %+v, want one retired buffer", stats)
	}
}

func TestPACCapEnforced(t *testing.T) {
	limits := testChainLimits()
	limits.MaxPACs = 2
	v := newVerifierWith(t, limits)
	first := openRoot(t, v, "svc/first", []string{"users"})
	second := openRoot(t, v, "svc/second", []string{"users"})
	if _, err := v.OpenPAC("svc/third", "EXAMPLE", "", []string{"users"}); !errors.Is(err, impl.ErrPACCap) {
		t.Fatalf("over pac cap error = %v, want ErrPACCap", err)
	}
	removed, err := v.PurgePAC(second.PACID)
	if err != nil || removed != 1 {
		t.Fatalf("PurgePAC = %d/%v, want 1/nil", removed, err)
	}
	third := openRoot(t, v, "svc/third", []string{"users"})
	if got := v.PACCount(); got != 2 {
		t.Fatalf("PACCount() = %d, want 2", got)
	}
	signPAC(t, v, first.PACID)
	if _, err := v.PurgePAC(first.PACID); !errors.Is(err, impl.ErrPACSealed) {
		t.Fatalf("purge signed error = %v, want ErrPACSealed", err)
	}
	if third.PACID == "" || third.Depth != 0 {
		t.Fatalf("third pac = %+v, want a root buffer", third)
	}
}

func TestChainDepthCapEnforced(t *testing.T) {
	limits := testChainLimits()
	limits.MaxChainDepth = 2
	v := newVerifierWith(t, limits)
	root := openRoot(t, v, "svc/root", []string{"users"})
	signPAC(t, v, root.PACID)
	child := openChild(t, v, "svc/child", root.PACID, []string{"users"})
	signPAC(t, v, child.PACID)
	grand := openChild(t, v, "svc/grand", child.PACID, []string{"users"})
	if grand.Depth != 2 {
		t.Fatalf("depth = %d, want 2", grand.Depth)
	}
	signPAC(t, v, grand.PACID)
	if _, err := v.OpenPAC("svc/great", "EXAMPLE", grand.PACID, []string{"users"}); !errors.Is(err, impl.ErrChainDepth) {
		t.Fatalf("over depth error = %v, want ErrChainDepth", err)
	}
	if got := v.ChainDepthOf(grand.PACID); got != 2 {
		t.Fatalf("ChainDepthOf() = %d, want 2", got)
	}
}

func TestExportLedgerRoundTrip(t *testing.T) {
	v := newVerifier(t)
	root := openRoot(t, v, "svc/root", []string{"users"})
	signPAC(t, v, root.PACID)
	child := openChild(t, v, "svc/child", root.PACID, []string{"users", "devs"})
	signPAC(t, v, child.PACID)
	retiredRoot := openRoot(t, v, "svc/legacy", []string{"users"})
	signPAC(t, v, retiredRoot.PACID)
	if _, err := v.RetirePAC(retiredRoot.PACID); err != nil {
		t.Fatalf("RetirePAC failed: %v", err)
	}
	data, err := v.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	restored := impl.NewPacChainVerifier(testChainLimits())
	if err := restored.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger failed: %v", err)
	}
	if generation, ok := restored.RealmKey("EXAMPLE"); !ok || generation != 1 {
		t.Fatalf("RealmKey(EXAMPLE) = %d/%v, want 1/true", generation, ok)
	}
	if got := restored.PACCount(); got != 3 {
		t.Fatalf("PACCount() = %d, want 3", got)
	}
	if got := restored.ActivePACs(); got != 2 {
		t.Fatalf("ActivePACs() = %d, want 2", got)
	}
	if result := verifyPAC(t, restored, child.PACID); !result.Valid || result.Links != 2 {
		t.Fatalf("restored verification = %+v, want a valid two-link chain", result)
	}
	if _, err := restored.Verify(retiredRoot.PACID); !errors.Is(err, impl.ErrPACRetired) {
		t.Fatalf("restored retired verification error = %v, want ErrPACRetired", err)
	}
	if links, err := restored.ChainOf(child.PACID); err != nil || len(links) != 2 {
		t.Fatalf("ChainOf = %+v/%v, want two links", links, err)
	}
	fresh := openRoot(t, restored, "svc/fresh", []string{"users"})
	signPAC(t, restored, fresh.PACID)
	if result := verifyPAC(t, restored, fresh.PACID); !result.Valid || result.Generation != 1 {
		t.Fatalf("fresh verification = %+v, want a valid generation one chain", result)
	}
	if stats := restored.Stats(); stats.PACs != 3 {
		t.Fatalf("stats = %+v, want three restored buffers", stats)
	}
}

func TestLoadLedgerRejectsMalformed(t *testing.T) {
	v := newVerifier(t)
	root := openRoot(t, v, "svc/root", []string{"users"})
	signPAC(t, v, root.PACID)
	child := openChild(t, v, "svc/child", root.PACID, []string{"users", "devs"})
	signPAC(t, v, child.PACID)
	data, err := v.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	payloads := [][]byte{nil, data[:len(data)/2], []byte("{not-a-ledger")}
	for n, payload := range payloads {
		if err := v.LoadLedger(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("payload %d: LoadLedger error = %v, want ErrBadLedger", n, err)
		}
	}
	if got := v.PACCount(); got != 2 {
		t.Fatalf("PACCount() = %d, want the original two buffers", got)
	}
	if result := verifyPAC(t, v, child.PACID); !result.Valid {
		t.Fatalf("verification after rejected loads = %+v, want the untouched chain", result)
	}
}

func TestConcurrentDistinctPrincipals(t *testing.T) {
	limits := testChainLimits()
	limits.MaxPACs = 8
	v := newVerifierWith(t, limits)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for n := 0; n < workers; n++ {
		go func(n int) {
			defer wg.Done()
			principal := fmt.Sprintf("svc/p%02d", n)
			view, err := v.OpenPAC(principal, "EXAMPLE", "", []string{"users"})
			if err != nil {
				errs[n] = err
				return
			}
			if _, err := v.SignPAC(view.PACID); err != nil {
				errs[n] = err
				return
			}
			result, err := v.Verify(view.PACID)
			if err != nil {
				errs[n] = err
				return
			}
			if !result.Valid || result.Links != 1 {
				errs[n] = fmt.Errorf("verification = %+v, want one valid link", result)
			}
		}(n)
	}
	wg.Wait()
	for n, err := range errs {
		if err != nil {
			t.Fatalf("worker %d failed: %v", n, err)
		}
	}
	if got := v.PACCount(); got != workers {
		t.Fatalf("PACCount() = %d, want %d", got, workers)
	}
	if got := v.ActivePACs(); got != workers {
		t.Fatalf("ActivePACs() = %d, want %d", got, workers)
	}
	if stats := v.Stats(); stats.SignedPACs != workers || stats.Verifies != workers {
		t.Fatalf("stats = %+v, want %d signed buffers and %d verifications", stats, workers, workers)
	}
}
