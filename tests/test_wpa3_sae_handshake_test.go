package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-wpa3-sae-handshake"
)

const (
	saeGroupMain = uint16(19)
	saeGroupAlt  = uint16(20)
	saePassword  = "pw-one"
	saePassword2 = "pw-two"
)

func testSAEConfig() impl.Config {
	return impl.Config{
		MaxSTAs:   4,
		MaxGroups: 4,
		MaxPMKSAs: 6,
		MaxTokens: 6,
		MaxScan:   16,
	}
}

func newSAEGuard(t *testing.T) *impl.SAEHandshakeGuard {
	t.Helper()
	return impl.NewSAEHandshakeGuard(testSAEConfig())
}

func mustRegisterGroup(t *testing.T, guard *impl.SAEHandshakeGuard, groupID uint16, password string) impl.GroupView {
	t.Helper()
	view, err := guard.RegisterGroup(groupID, password)
	if err != nil {
		t.Fatalf("RegisterGroup(%d): %v", groupID, err)
	}
	return view
}

func mustRegisterSTA(t *testing.T, guard *impl.SAEHandshakeGuard, staID string, groupID uint16) impl.STAView {
	t.Helper()
	view, err := guard.RegisterSTA(staID, groupID)
	if err != nil {
		t.Fatalf("RegisterSTA(%s): %v", staID, err)
	}
	return view
}

func mustIssueToken(t *testing.T, guard *impl.SAEHandshakeGuard) impl.TokenView {
	t.Helper()
	view, err := guard.IssueToken()
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}
	return view
}

func mustBeginHandshake(t *testing.T, guard *impl.SAEHandshakeGuard, staID, tokenID string) impl.HandshakeView {
	t.Helper()
	view, err := guard.BeginHandshake(staID, tokenID, "commit-"+staID)
	if err != nil {
		t.Fatalf("BeginHandshake(%s): %v", staID, err)
	}
	return view
}

func mustFinishHandshake(t *testing.T, guard *impl.SAEHandshakeGuard, handshakeID string) impl.PMKSAReceipt {
	t.Helper()
	receipt, err := guard.FinishHandshake(handshakeID, "confirm")
	if err != nil {
		t.Fatalf("FinishHandshake(%s): %v", handshakeID, err)
	}
	return receipt
}

func mustHandshakeOnce(t *testing.T, guard *impl.SAEHandshakeGuard, staID string) impl.PMKSAReceipt {
	t.Helper()
	token := mustIssueToken(t, guard)
	receipt, err := guard.HandshakeOnce(staID, token.TokenID, "commit", "confirm")
	if err != nil {
		t.Fatalf("HandshakeOnce(%s): %v", staID, err)
	}
	return receipt
}

func mustAssociate(t *testing.T, guard *impl.SAEHandshakeGuard, pmksaID string) impl.AssocReceipt {
	t.Helper()
	receipt, err := guard.Associate(pmksaID)
	if err != nil {
		t.Fatalf("Associate(%s): %v", pmksaID, err)
	}
	return receipt
}

func wantSAEGroups(t *testing.T, what string, got, want []uint16) {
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

func wantSAEStrings(t *testing.T, what string, got, want []string) {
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

func TestNewSAEGuardReportsEmptyState(t *testing.T) {
	guard := impl.NewSAEHandshakeGuard(testSAEConfig())
	if got := guard.Config(); got != testSAEConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testSAEConfig())
	}
	if got := guard.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := guard.PasswordEpoch(); got != 1 {
		t.Fatalf("PasswordEpoch() = %d, want 1", got)
	}
	if got := guard.GroupCount(); got != 0 {
		t.Fatalf("GroupCount() = %d, want 0", got)
	}
	if got := guard.Groups(); len(got) != 0 {
		t.Fatalf("Groups() = %v, want none", got)
	}
	if view, ok := guard.Group(saeGroupMain); ok || view.GroupID != 0 {
		t.Fatalf("Group(19) = %+v/%v, want no group", view, ok)
	}
	if got := guard.STACount(); got != 0 {
		t.Fatalf("STACount() = %d, want 0", got)
	}
	if got := guard.STAs(); len(got) != 0 {
		t.Fatalf("STAs() = %v, want none", got)
	}
	if view, ok := guard.STA("sta1"); ok || view.STAID != "" {
		t.Fatalf("STA(sta1) = %+v/%v, want no station", view, ok)
	}
	if got := guard.TokenCount(); got != 0 {
		t.Fatalf("TokenCount() = %d, want 0", got)
	}
	if got := guard.Tokens(); len(got) != 0 {
		t.Fatalf("Tokens() = %v, want none", got)
	}
	if view, ok := guard.Token("tok-1"); ok || view.TokenID != "" {
		t.Fatalf("Token(tok-1) = %+v/%v, want no token", view, ok)
	}
	if got := guard.PendingHandshakes(); got != 0 {
		t.Fatalf("PendingHandshakes() = %d, want 0", got)
	}
	if view, ok := guard.Handshake("hs-1"); ok || view.HandshakeID != "" {
		t.Fatalf("Handshake(hs-1) = %+v/%v, want no handshake", view, ok)
	}
	if got := guard.PMKSACount(); got != 0 {
		t.Fatalf("PMKSACount() = %d, want 0", got)
	}
	if got := guard.PMKSAs(); len(got) != 0 {
		t.Fatalf("PMKSAs() = %v, want none", got)
	}
	if view, ok := guard.PMKSA("pmksa-1"); ok || view.PMKSAID != "" {
		t.Fatalf("PMKSA(pmksa-1) = %+v/%v, want no PMKSA", view, ok)
	}
	if got := guard.AssociatedCount(); got != 0 {
		t.Fatalf("AssociatedCount() = %d, want 0", got)
	}
	if got := guard.AssociatedSTAs(); len(got) != 0 {
		t.Fatalf("AssociatedSTAs() = %v, want none", got)
	}
	if got := guard.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := guard.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := guard.LastToken(); got != (impl.TokenView{}) {
		t.Fatalf("LastToken() = %+v, want zero", got)
	}
	if got := guard.LastHandshake(); got != (impl.PMKSAReceipt{}) {
		t.Fatalf("LastHandshake() = %+v, want zero", got)
	}
	if got := guard.LastPMKSA(); got != (impl.PMKSAReceipt{}) {
		t.Fatalf("LastPMKSA() = %+v, want zero", got)
	}
	if got := guard.LastAssoc(); got != (impl.AssocReceipt{}) {
		t.Fatalf("LastAssoc() = %+v, want zero", got)
	}
	if got := guard.LastSweep(); got != (impl.TokenSweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate() on an empty guard: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	guard := newSAEGuard(t)
	mustRegisterGroup(t, guard, saeGroupMain, saePassword)
	mustRegisterSTA(t, guard, "sta1", saeGroupMain)
	mustRegisterSTA(t, guard, "sta2", saeGroupMain)
	tightSTAs := testSAEConfig()
	tightSTAs.MaxSTAs = 1
	if err := guard.Configure(tightSTAs); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the station count = %v, want ErrConfig", err)
	}
	noGroups := testSAEConfig()
	noGroups.MaxGroups = 0
	if err := guard.Configure(noGroups); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero group budget = %v, want ErrConfig", err)
	}
	noTokens := testSAEConfig()
	noTokens.MaxTokens = 0
	if err := guard.Configure(noTokens); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero token budget = %v, want ErrConfig", err)
	}
	noScan := testSAEConfig()
	noScan.MaxScan = 0
	if err := guard.Configure(noScan); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero scan budget = %v, want ErrConfig", err)
	}
	if got := guard.Config(); got != testSAEConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	wide := impl.Config{
		MaxSTAs:   8,
		MaxGroups: 6,
		MaxPMKSAs: 10,
		MaxTokens: 10,
		MaxScan:   32,
	}
	if err := guard.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := guard.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if view := mustRegisterGroup(t, guard, saeGroupAlt, saePassword2); view.Revision != 4 {
		t.Fatalf("RegisterGroup(20) = %+v, want revision 4", view)
	}
	stats := guard.Stats()
	if stats.Groups != 2 || stats.STAs != 2 || stats.Rejected != 4 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want two groups, two stations and four rejections", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterGroupAndSTA(t *testing.T) {
	guard := newSAEGuard(t)
	group := mustRegisterGroup(t, guard, saeGroupMain, saePassword)
	if group != (impl.GroupView{GroupID: saeGroupMain, PasswordEpoch: 1, STAs: 0, Revision: 1}) {
		t.Fatalf("RegisterGroup(19) = %+v, want the first password epoch at revision 1", group)
	}
	if view, ok := guard.Group(saeGroupMain); !ok || view != group {
		t.Fatalf("Group(19) = %+v/%v, want the registered group", view, ok)
	}
	if _, err := guard.RegisterGroup(saeGroupMain, saePassword2); !errors.Is(err, impl.ErrDuplicateGroup) {
		t.Fatalf("repeated RegisterGroup = %v, want ErrDuplicateGroup", err)
	}
	if _, err := guard.RegisterGroup(0, saePassword); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterGroup with a zero identifier = %v, want ErrArgument", err)
	}
	if _, err := guard.RegisterGroup(21, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterGroup with an empty password = %v, want ErrArgument", err)
	}
	sta := mustRegisterSTA(t, guard, "sta1", saeGroupMain)
	if sta != (impl.STAView{STAID: "sta1", GroupID: saeGroupMain, PasswordEpoch: 1, PMKSA: "", Associated: false, Revision: 2}) {
		t.Fatalf("RegisterSTA(sta1) = %+v, want the first password epoch at revision 2", sta)
	}
	if view, ok := guard.STA("sta1"); !ok || view != sta {
		t.Fatalf("STA(sta1) = %+v/%v, want the registered station", view, ok)
	}
	if _, err := guard.RegisterSTA("sta1", saeGroupMain); !errors.Is(err, impl.ErrDuplicateSTA) {
		t.Fatalf("repeated RegisterSTA = %v, want ErrDuplicateSTA", err)
	}
	if _, err := guard.RegisterSTA("", saeGroupMain); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterSTA with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := guard.RegisterSTA("sta2", 99); !errors.Is(err, impl.ErrUnknownGroup) {
		t.Fatalf("RegisterSTA on an unknown group = %v, want ErrUnknownGroup", err)
	}
	mustRegisterSTA(t, guard, "sta2", saeGroupMain)
	if view, ok := guard.Group(saeGroupMain); !ok || view.STAs != 2 {
		t.Fatalf("Group(19) after two registrations = %+v/%v, want two stations", view, ok)
	}
	stats := guard.Stats()
	if stats.Groups != 1 || stats.STAs != 2 || stats.Rejected != 5 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want five rejections at revision 3", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBeginAndFinishHandshakeCachesPMKSA(t *testing.T) {
	guard := newSAEGuard(t)
	mustRegisterGroup(t, guard, saeGroupMain, saePassword)
	mustRegisterSTA(t, guard, "sta1", saeGroupMain)
	token := mustIssueToken(t, guard)
	if token.TokenID == "" || token.Seq != 1 || token.Consumed || token.Revision != 3 {
		t.Fatalf("IssueToken() = %+v, want the first token at revision 3", token)
	}
	handshake := mustBeginHandshake(t, guard, "sta1", token.TokenID)
	if handshake.HandshakeID == "" || handshake.STAID != "sta1" || handshake.GroupID != saeGroupMain ||
		handshake.TokenID != token.TokenID || handshake.PasswordEpoch != 1 || handshake.Finished || handshake.Revision != 4 {
		t.Fatalf("BeginHandshake(sta1) = %+v, want the first phase at revision 4", handshake)
	}
	if view, ok := guard.Handshake(handshake.HandshakeID); !ok || view != handshake {
		t.Fatalf("Handshake(%s) = %+v/%v, want the opened handshake", handshake.HandshakeID, view, ok)
	}
	if view, ok := guard.Token(token.TokenID); !ok || !view.Consumed {
		t.Fatalf("Token(%s) = %+v/%v, want the token consumed", token.TokenID, view, ok)
	}
	if got := guard.PendingHandshakes(); got != 1 {
		t.Fatalf("PendingHandshakes() = %d, want 1", got)
	}
	receipt := mustFinishHandshake(t, guard, handshake.HandshakeID)
	if receipt.PMKSAID == "" || receipt.STAID != "sta1" || receipt.GroupID != saeGroupMain ||
		receipt.PasswordEpoch != 1 || receipt.Uses != 0 || receipt.Revision != 5 {
		t.Fatalf("FinishHandshake = %+v, want the cached credential at revision 5", receipt)
	}
	if view, ok := guard.PMKSA(receipt.PMKSAID); !ok || view != (impl.PMKSAView{
		PMKSAID: receipt.PMKSAID, STAID: "sta1", GroupID: saeGroupMain, PasswordEpoch: 1, Uses: 0, Associated: false, Revision: 5,
	}) {
		t.Fatalf("PMKSA(%s) = %+v/%v, want the cached credential", receipt.PMKSAID, view, ok)
	}
	if view, ok := guard.STA("sta1"); !ok || view.PMKSA != receipt.PMKSAID || view.Associated {
		t.Fatalf("STA(sta1) after the handshake = %+v/%v, want the credential bound but not associated", view, ok)
	}
	if got := guard.PendingHandshakes(); got != 0 {
		t.Fatalf("PendingHandshakes() after the finish = %d, want 0", got)
	}
	stats := guard.Stats()
	if stats.Issued != 1 || stats.Begins != 1 || stats.Finishes != 1 || stats.Rejected != 0 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want one finish at revision 5", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAssociateAndDisassociateWithPMKSA(t *testing.T) {
	guard := newSAEGuard(t)
	mustRegisterGroup(t, guard, saeGroupMain, saePassword)
	mustRegisterSTA(t, guard, "sta1", saeGroupMain)
	pmksa := mustHandshakeOnce(t, guard, "sta1")
	assoc := mustAssociate(t, guard, pmksa.PMKSAID)
	if assoc != (impl.AssocReceipt{STAID: "sta1", PMKSAID: pmksa.PMKSAID, GroupID: saeGroupMain, PasswordEpoch: 1, Active: 1, Revision: 5}) {
		t.Fatalf("Associate = %+v, want one active station at revision 5", assoc)
	}
	if view, ok := guard.PMKSA(pmksa.PMKSAID); !ok || view.Uses != 1 || !view.Associated {
		t.Fatalf("PMKSA(%s) after the association = %+v/%v, want one use", pmksa.PMKSAID, view, ok)
	}
	if view, ok := guard.STA("sta1"); !ok || !view.Associated {
		t.Fatalf("STA(sta1) after the association = %+v/%v, want it associated", view, ok)
	}
	if _, err := guard.Associate(pmksa.PMKSAID); !errors.Is(err, impl.ErrAlreadyAssociated) {
		t.Fatalf("repeated Associate = %v, want ErrAlreadyAssociated", err)
	}
	released, err := guard.Disassociate("sta1")
	if err != nil {
		t.Fatalf("Disassociate(sta1): %v", err)
	}
	if released.Associated || released.Revision != 6 {
		t.Fatalf("Disassociate(sta1) = %+v, want the association cleared at revision 6", released)
	}
	if view, ok := guard.PMKSA(pmksa.PMKSAID); !ok || view.Associated {
		t.Fatalf("PMKSA(%s) after the disassociation = %+v/%v, want it released", pmksa.PMKSAID, view, ok)
	}
	if _, err := guard.Disassociate("sta1"); !errors.Is(err, impl.ErrNotAssociated) {
		t.Fatalf("repeated Disassociate = %v, want ErrNotAssociated", err)
	}
	second := mustAssociate(t, guard, pmksa.PMKSAID)
	if second.Active != 1 || second.Revision != 7 {
		t.Fatalf("second Associate = %+v, want one active station at revision 7", second)
	}
	if got := guard.AssociatedCount(); got != 1 {
		t.Fatalf("AssociatedCount() = %d, want 1", got)
	}
	wantSAEStrings(t, "AssociatedSTAs()", guard.AssociatedSTAs(), []string{"sta1"})
	stats := guard.Stats()
	if stats.Associations != 2 || stats.Disassociations != 1 || stats.Finishes != 1 || stats.Rejected != 2 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want two associations at revision 7", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestChangePasswordAdvancesEpoch(t *testing.T) {
	guard := newSAEGuard(t)
	mustRegisterGroup(t, guard, saeGroupMain, saePassword)
	mustRegisterSTA(t, guard, "sta1", saeGroupMain)
	old := mustHandshakeOnce(t, guard, "sta1")
	change, err := guard.ChangePassword(1, 2)
	if err != nil {
		t.Fatalf("ChangePassword(1, 2): %v", err)
	}
	if change != (impl.PasswordView{Epoch: 2, Previous: 1, Retired: 1, Revision: 6}) {
		t.Fatalf("ChangePassword(1, 2) = %+v, want the second epoch at revision 6", change)
	}
	if got := guard.PasswordEpoch(); got != 2 {
		t.Fatalf("PasswordEpoch() = %d, want 2", got)
	}
	if view := mustRegisterGroup(t, guard, saeGroupAlt, saePassword2); view.PasswordEpoch != 2 || view.Revision != 7 {
		t.Fatalf("RegisterGroup(20) after the change = %+v, want the second epoch", view)
	}
	if view := mustRegisterSTA(t, guard, "sta2", saeGroupAlt); view.PasswordEpoch != 2 || view.Revision != 8 {
		t.Fatalf("RegisterSTA(sta2) after the change = %+v, want the second epoch", view)
	}
	if _, err := guard.Associate(old.PMKSAID); !errors.Is(err, impl.ErrPasswordEpoch) {
		t.Fatalf("Associate with a credential of the old epoch = %v, want ErrPasswordEpoch", err)
	}
	if view, ok := guard.PMKSA(old.PMKSAID); !ok || view.PasswordEpoch != 1 {
		t.Fatalf("PMKSA(%s) after the change = %+v/%v, want the old epoch retained but unusable", old.PMKSAID, view, ok)
	}
	fresh := mustHandshakeOnce(t, guard, "sta1")
	if fresh.PasswordEpoch != 2 {
		t.Fatalf("HandshakeOnce after the change = %+v, want the second epoch", fresh)
	}
	assoc := mustAssociate(t, guard, fresh.PMKSAID)
	if assoc.PasswordEpoch != 2 || assoc.Active != 1 {
		t.Fatalf("Associate with the fresh credential = %+v, want the second epoch", assoc)
	}
	stats := guard.Stats()
	if stats.PasswordChanges != 1 || stats.Finishes != 2 || stats.Associations != 1 || stats.Rejected != 1 || stats.Revision != 12 {
		t.Fatalf("Stats() = %+v, want one password change at revision 12", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSweepTokensKeepsNewestBudget(t *testing.T) {
	guard := newSAEGuard(t)
	mustRegisterGroup(t, guard, saeGroupMain, saePassword)
	mustRegisterSTA(t, guard, "sta1", saeGroupMain)
	tokens := make([]impl.TokenView, 0, 5)
	for i := 0; i < 5; i++ {
		tokens = append(tokens, mustIssueToken(t, guard))
	}
	report, err := guard.SweepTokens(2)
	if err != nil {
		t.Fatalf("SweepTokens(2): %v", err)
	}
	if report.Swept != 3 || report.Remaining != 2 || report.Scanned != 5 || report.Revision != 8 {
		t.Fatalf("SweepTokens(2) = %+v, want three tokens swept at revision 8", report)
	}
	if got := guard.LastSweep(); got != report {
		t.Fatalf("LastSweep() = %+v, want %+v", got, report)
	}
	if got := guard.TokenCount(); got != 2 {
		t.Fatalf("TokenCount() = %d, want 2", got)
	}
	if view, ok := guard.Token(tokens[0].TokenID); ok || view.TokenID != "" {
		t.Fatalf("Token(%s) = %+v/%v, want the swept token gone", tokens[0].TokenID, view, ok)
	}
	if view, ok := guard.Token(tokens[4].TokenID); !ok || view.Seq != 5 {
		t.Fatalf("Token(%s) = %+v/%v, want the newest token kept", tokens[4].TokenID, view, ok)
	}
	mustIssueToken(t, guard)
	handshake := mustBeginHandshake(t, guard, "sta1", tokens[4].TokenID)
	if handshake.PasswordEpoch != 1 {
		t.Fatalf("BeginHandshake with the newest token = %+v, want the current epoch", handshake)
	}
	mustFinishHandshake(t, guard, handshake.HandshakeID)
	stats := guard.Stats()
	if stats.Issued != 6 || stats.Sweeps != 1 || stats.Begins != 1 || stats.Finishes != 1 || stats.Rejected != 0 || stats.Revision != 11 {
		t.Fatalf("Stats() = %+v, want one sweep and one finish at revision 11", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadGroupAndSTAArguments(t *testing.T) {
	guard := newSAEGuard(t)
	if _, err := guard.RegisterGroup(0, saePassword); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterGroup with a zero identifier = %v, want ErrArgument", err)
	}
	if _, err := guard.RegisterGroup(saeGroupMain, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterGroup with an empty password = %v, want ErrArgument", err)
	}
	mustRegisterGroup(t, guard, saeGroupMain, saePassword)
	if _, err := guard.RegisterGroup(saeGroupMain, saePassword2); !errors.Is(err, impl.ErrDuplicateGroup) {
		t.Fatalf("repeated RegisterGroup = %v, want ErrDuplicateGroup", err)
	}
	if _, err := guard.RegisterSTA("", saeGroupMain); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterSTA with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := guard.RegisterSTA("sta1", 99); !errors.Is(err, impl.ErrUnknownGroup) {
		t.Fatalf("RegisterSTA on an unknown group = %v, want ErrUnknownGroup", err)
	}
	mustRegisterSTA(t, guard, "sta1", saeGroupMain)
	if _, err := guard.RegisterSTA("sta1", saeGroupMain); !errors.Is(err, impl.ErrDuplicateSTA) {
		t.Fatalf("repeated RegisterSTA = %v, want ErrDuplicateSTA", err)
	}
	stats := guard.Stats()
	if stats.Groups != 1 || stats.STAs != 1 || stats.Rejected != 5 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want five rejections at revision 2", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadTokensAndHandshakes(t *testing.T) {
	guard := newSAEGuard(t)
	mustRegisterGroup(t, guard, saeGroupMain, saePassword)
	mustRegisterSTA(t, guard, "sta1", saeGroupMain)
	if _, err := guard.BeginHandshake("sta1", "tok-99", "commit"); !errors.Is(err, impl.ErrUnknownToken) {
		t.Fatalf("BeginHandshake with an unissued token = %v, want ErrUnknownToken", err)
	}
	token := mustIssueToken(t, guard)
	if _, err := guard.BeginHandshake("ghost", token.TokenID, "commit"); !errors.Is(err, impl.ErrUnknownSTA) {
		t.Fatalf("BeginHandshake for an unknown station = %v, want ErrUnknownSTA", err)
	}
	if _, err := guard.BeginHandshake("sta1", token.TokenID, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginHandshake with an empty commit = %v, want ErrArgument", err)
	}
	handshake := mustBeginHandshake(t, guard, "sta1", token.TokenID)
	second := mustIssueToken(t, guard)
	if _, err := guard.BeginHandshake("sta1", second.TokenID, "commit"); !errors.Is(err, impl.ErrHandshakeOpen) {
		t.Fatalf("BeginHandshake while one is open = %v, want ErrHandshakeOpen", err)
	}
	if _, err := guard.FinishHandshake("hs-99", "confirm"); !errors.Is(err, impl.ErrUnknownHandshake) {
		t.Fatalf("FinishHandshake for an unknown handshake = %v, want ErrUnknownHandshake", err)
	}
	if _, err := guard.FinishHandshake(handshake.HandshakeID, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("FinishHandshake with an empty confirm = %v, want ErrArgument", err)
	}
	if err := guard.AbortHandshake("hs-99"); !errors.Is(err, impl.ErrUnknownHandshake) {
		t.Fatalf("AbortHandshake for an unknown handshake = %v, want ErrUnknownHandshake", err)
	}
	if err := guard.AbortHandshake(handshake.HandshakeID); err != nil {
		t.Fatalf("AbortHandshake: %v", err)
	}
	if _, err := guard.BeginHandshake("sta1", token.TokenID, "commit"); !errors.Is(err, impl.ErrTokenUsed) {
		t.Fatalf("BeginHandshake with a spent token = %v, want ErrTokenUsed", err)
	}
	third := mustIssueToken(t, guard)
	reopened := mustBeginHandshake(t, guard, "sta1", third.TokenID)
	mustFinishHandshake(t, guard, reopened.HandshakeID)
	stats := guard.Stats()
	if stats.Rejected != 8 || stats.Issued != 3 || stats.Begins != 2 || stats.Aborts != 1 || stats.Finishes != 1 || stats.Revision != 9 {
		t.Fatalf("Stats() = %+v, want eight rejections at revision 9", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadPMKSAAndAssociation(t *testing.T) {
	guard := newSAEGuard(t)
	mustRegisterGroup(t, guard, saeGroupMain, saePassword)
	mustRegisterSTA(t, guard, "sta1", saeGroupMain)
	pmksa := mustHandshakeOnce(t, guard, "sta1")
	if _, err := guard.Associate("pmksa-99"); !errors.Is(err, impl.ErrUnknownPMKSA) {
		t.Fatalf("Associate with an unknown credential = %v, want ErrUnknownPMKSA", err)
	}
	mustAssociate(t, guard, pmksa.PMKSAID)
	if _, err := guard.Associate(pmksa.PMKSAID); !errors.Is(err, impl.ErrAlreadyAssociated) {
		t.Fatalf("repeated Associate = %v, want ErrAlreadyAssociated", err)
	}
	if _, err := guard.Disassociate("ghost"); !errors.Is(err, impl.ErrUnknownSTA) {
		t.Fatalf("Disassociate for an unknown station = %v, want ErrUnknownSTA", err)
	}
	if _, err := guard.Disassociate("sta1"); err != nil {
		t.Fatalf("Disassociate(sta1): %v", err)
	}
	if _, err := guard.Disassociate("sta1"); !errors.Is(err, impl.ErrNotAssociated) {
		t.Fatalf("repeated Disassociate = %v, want ErrNotAssociated", err)
	}
	if _, err := guard.ChangePassword(1, 2); err != nil {
		t.Fatalf("ChangePassword(1, 2): %v", err)
	}
	if _, err := guard.Associate(pmksa.PMKSAID); !errors.Is(err, impl.ErrPasswordEpoch) {
		t.Fatalf("Associate with a superseded credential = %v, want ErrPasswordEpoch", err)
	}
	stats := guard.Stats()
	if stats.Rejected != 4 || stats.Associations != 1 || stats.Disassociations != 1 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want four rejections at revision 8", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSTAGroupAndTokenQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxSTAs:   2,
		MaxGroups: 2,
		MaxPMKSAs: 4,
		MaxTokens: 2,
		MaxScan:   8,
	}
	guard := impl.NewSAEHandshakeGuard(cfg)
	mustRegisterGroup(t, guard, saeGroupMain, saePassword)
	mustRegisterGroup(t, guard, saeGroupAlt, saePassword2)
	mustRegisterSTA(t, guard, "sta1", saeGroupMain)
	mustRegisterSTA(t, guard, "sta2", saeGroupAlt)
	if _, err := guard.RegisterSTA("sta3", saeGroupMain); !errors.Is(err, impl.ErrSTALimit) {
		t.Fatalf("RegisterSTA past the station budget = %v, want ErrSTALimit", err)
	}
	if _, err := guard.RegisterGroup(21, "pw-three"); !errors.Is(err, impl.ErrGroupLimit) {
		t.Fatalf("RegisterGroup past the group budget = %v, want ErrGroupLimit", err)
	}
	mustIssueToken(t, guard)
	mustIssueToken(t, guard)
	if _, err := guard.IssueToken(); !errors.Is(err, impl.ErrTokenLimit) {
		t.Fatalf("IssueToken past the token budget = %v, want ErrTokenLimit", err)
	}
	report, err := guard.SweepTokens(1)
	if err != nil {
		t.Fatalf("SweepTokens(1): %v", err)
	}
	if report.Swept != 1 || report.Remaining != 1 || report.Scanned != 2 || report.Revision != 7 {
		t.Fatalf("SweepTokens(1) = %+v, want the oldest token swept at revision 7", report)
	}
	mustIssueToken(t, guard)
	stats := guard.Stats()
	if stats.Rejected != 3 || stats.Sweeps != 1 || stats.Issued != 3 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want three rejections at revision 8", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPMKSACacheBudgetAndCompaction(t *testing.T) {
	cfg := impl.Config{
		MaxSTAs:   4,
		MaxGroups: 2,
		MaxPMKSAs: 2,
		MaxTokens: 6,
		MaxScan:   12,
	}
	guard := impl.NewSAEHandshakeGuard(cfg)
	mustRegisterGroup(t, guard, saeGroupMain, saePassword)
	mustRegisterSTA(t, guard, "sta1", saeGroupMain)
	mustRegisterSTA(t, guard, "sta2", saeGroupMain)
	mustRegisterSTA(t, guard, "sta3", saeGroupMain)
	mustHandshakeOnce(t, guard, "sta1")
	mustHandshakeOnce(t, guard, "sta2")
	token := mustIssueToken(t, guard)
	handshake := mustBeginHandshake(t, guard, "sta3", token.TokenID)
	if _, err := guard.FinishHandshake(handshake.HandshakeID, "confirm"); !errors.Is(err, impl.ErrPMKSALimit) {
		t.Fatalf("FinishHandshake past the PMKSA budget = %v, want ErrPMKSALimit", err)
	}
	if got := guard.PMKSACount(); got != 2 {
		t.Fatalf("PMKSACount() = %d, want 2", got)
	}
	report, err := guard.CompactPMKSA(1)
	if err != nil {
		t.Fatalf("CompactPMKSA(1): %v", err)
	}
	if report != (impl.PMKSASweepReport{Evicted: 1, Remaining: 1, Scanned: 2, Revision: 13}) {
		t.Fatalf("CompactPMKSA(1) = %+v, want one credential evicted at revision 13", report)
	}
	receipt := mustFinishHandshake(t, guard, handshake.HandshakeID)
	if receipt.PasswordEpoch != 1 || receipt.Revision != 14 {
		t.Fatalf("FinishHandshake after the compaction = %+v, want the credential cached at revision 14", receipt)
	}
	if got := guard.PMKSACount(); got != 2 {
		t.Fatalf("PMKSACount() after the retry = %d, want 2", got)
	}
	stats := guard.Stats()
	if stats.Rejected != 1 || stats.Evictions != 1 || stats.Evicted != 1 || stats.Revision != 14 {
		t.Fatalf("Stats() = %+v, want one eviction at revision 14", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsCredentials(t *testing.T) {
	source := newSAEGuard(t)
	mustRegisterGroup(t, source, saeGroupMain, saePassword)
	mustRegisterGroup(t, source, saeGroupAlt, saePassword2)
	mustRegisterSTA(t, source, "sta1", saeGroupMain)
	mustRegisterSTA(t, source, "sta2", saeGroupAlt)
	first := mustIssueToken(t, source)
	open := mustBeginHandshake(t, source, "sta1", first.TokenID)
	second := mustIssueToken(t, source)
	pending := mustBeginHandshake(t, source, "sta2", second.TokenID)
	cached := mustFinishHandshake(t, source, open.HandshakeID)
	mustAssociate(t, source, cached.PMKSAID)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewSAEHandshakeGuard(impl.Config{
		MaxSTAs:   8,
		MaxGroups: 8,
		MaxPMKSAs: 10,
		MaxTokens: 10,
		MaxScan:   32,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testSAEConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.PasswordEpoch(); got != 1 {
		t.Fatalf("PasswordEpoch() after restore = %d, want 1", got)
	}
	if got := fresh.Generation(); got != 10 {
		t.Fatalf("Generation() after restore = %d, want 10", got)
	}
	if got := fresh.GroupCount(); got != 2 {
		t.Fatalf("GroupCount() after restore = %d, want 2", got)
	}
	if got := fresh.STACount(); got != 2 {
		t.Fatalf("STACount() after restore = %d, want 2", got)
	}
	if got := fresh.PMKSACount(); got != 1 {
		t.Fatalf("PMKSACount() after restore = %d, want 1", got)
	}
	if got := fresh.AssociatedCount(); got != 1 {
		t.Fatalf("AssociatedCount() after restore = %d, want 1", got)
	}
	if got := fresh.PendingHandshakes(); got != 1 {
		t.Fatalf("PendingHandshakes() after restore = %d, want 1", got)
	}
	if got := fresh.TokenCount(); got != 2 {
		t.Fatalf("TokenCount() after restore = %d, want 2", got)
	}
	finished := mustFinishHandshake(t, fresh, pending.HandshakeID)
	if finished.STAID != "sta2" || finished.Revision != 11 {
		t.Fatalf("FinishHandshake after restore = %+v, want the opened handshake resumed at revision 11", finished)
	}
	associated := mustAssociate(t, fresh, finished.PMKSAID)
	if associated.Active != 2 || associated.Revision != 12 {
		t.Fatalf("Associate after restore = %+v, want two active stations at revision 12", associated)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Finishes != 2 || stats.Associations != 2 || stats.Revision != 12 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus the continued work", stats)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	guard := newSAEGuard(t)
	mustRegisterGroup(t, guard, saeGroupMain, saePassword)
	mustRegisterSTA(t, guard, "sta1", saeGroupMain)
	token := mustIssueToken(t, guard)
	mustBeginHandshake(t, guard, "sta1", token.TokenID)
	data, err := guard.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-sae-snapshot"), data[:len(data)/2]} {
		if err := guard.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := guard.Generation(); got != 4 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 4", i, got)
		}
		if got := guard.GroupCount(); got != 1 {
			t.Fatalf("GroupCount() after rejected payload %d = %d, want 1", i, got)
		}
		if got := guard.PendingHandshakes(); got != 1 {
			t.Fatalf("PendingHandshakes() after rejected payload %d = %d, want 1", i, got)
		}
		if got := guard.PasswordEpoch(); got != 1 {
			t.Fatalf("PasswordEpoch() after rejected payload %d = %d, want 1", i, got)
		}
	}
	if got := guard.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want 0", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConcurrentHandshakesOnDistinctSTAs(t *testing.T) {
	guard := newSAEGuard(t)
	mustRegisterGroup(t, guard, saeGroupMain, saePassword)
	stations := []string{"p0", "p1", "p2", "p3"}
	for _, sta := range stations {
		mustRegisterSTA(t, guard, sta, saeGroupMain)
	}
	tokens := make(map[string]impl.TokenView, len(stations))
	for _, sta := range stations {
		tokens[sta] = mustIssueToken(t, guard)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(stations))
	for _, sta := range stations {
		wg.Add(1)
		go func(staID string, tokenID string) {
			defer wg.Done()
			if _, err := guard.HandshakeOnce(staID, tokenID, "commit", "confirm"); err != nil {
				failures <- err
			}
		}(sta, tokens[sta].TokenID)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("HandshakeOnce: %v", err)
	}
	if got := guard.PMKSACount(); got != 4 {
		t.Fatalf("PMKSACount() = %d, want 4", got)
	}
	for _, sta := range stations {
		if view, ok := guard.STA(sta); !ok || view.PMKSA == "" || view.Associated {
			t.Fatalf("STA(%s) = %+v/%v, want a cached credential", sta, view, ok)
		}
	}
	stats := guard.Stats()
	if stats.Begins != 4 || stats.Finishes != 4 || stats.Issued != 4 || stats.Rejected != 0 || stats.Revision != 17 {
		t.Fatalf("Stats() = %+v, want four concurrent finishes at revision 17", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
