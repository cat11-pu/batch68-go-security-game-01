package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-bpf-token-delegation"
)

func testTokenConfig() impl.Config {
	return impl.Config{
		MaxMounts:         4,
		MaxTokensPerMount: 4,
		MaxPermissions:    4,
		MaxScan:           32,
	}
}

func newTokenLedger(t *testing.T) *impl.BPFTokenDelegation {
	t.Helper()
	return impl.NewBPFTokenDelegation(testTokenConfig())
}

func mustMount(t *testing.T, ledger *impl.BPFTokenDelegation, mount, path string) impl.MountView {
	t.Helper()
	view, err := ledger.AddMount(mount, path)
	if err != nil {
		t.Fatalf("AddMount(%s, %s): %v", mount, path, err)
	}
	return view
}

func mustIssue(t *testing.T, ledger *impl.BPFTokenDelegation, mount string, perms []string, expected uint64) impl.IssueReceipt {
	t.Helper()
	receipt, err := ledger.IssueToken(mount, perms, expected)
	if err != nil {
		t.Fatalf("IssueToken(%s, %v, %d): %v", mount, perms, expected, err)
	}
	checkScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func mustUse(t *testing.T, ledger *impl.BPFTokenDelegation, token, perm string) impl.UseReceipt {
	t.Helper()
	receipt, err := ledger.UseToken(token, perm)
	if err != nil {
		t.Fatalf("UseToken(%s, %s): %v", token, perm, err)
	}
	checkScan(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func checkScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func TestNewLedgerReportsEmptyShape(t *testing.T) {
	ledger := impl.NewBPFTokenDelegation(testTokenConfig())
	if got := ledger.Config(); got != testTokenConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testTokenConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.MountCount(); got != 0 {
		t.Fatalf("MountCount() = %d, want 0", got)
	}
	if got := ledger.Mounts(); len(got) != 0 {
		t.Fatalf("Mounts() = %v, want none", got)
	}
	if view, ok := ledger.Mount("m1"); ok || view.Mount != "" {
		t.Fatalf("Mount(m1) = %+v/%v, want no mount", view, ok)
	}
	if view, ok := ledger.Token("t1"); ok || view.Token != "" {
		t.Fatalf("Token(t1) = %+v/%v, want no token", view, ok)
	}
	if got := ledger.Tokens("m1"); len(got) != 0 {
		t.Fatalf("Tokens(m1) = %v, want none", got)
	}
	if got := ledger.TokenCount("m1"); got != 0 {
		t.Fatalf("TokenCount(m1) = %d, want 0", got)
	}
	if got := ledger.Permissions("t1"); len(got) != 0 {
		t.Fatalf("Permissions(t1) = %v, want none", got)
	}
	if got := ledger.DelegationCount(); got != 0 {
		t.Fatalf("DelegationCount() = %d, want 0", got)
	}
	if ticket, ok := ledger.PendingSwap("m1"); ok || ticket.Ticket != "" {
		t.Fatalf("PendingSwap(m1) = %+v/%v, want no ticket", ticket, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastUse(); got != (impl.UseReceipt{}) {
		t.Fatalf("LastUse() = %+v, want zero", got)
	}
	if got := ledger.LastSwap(); got != (impl.SwapReport{}) {
		t.Fatalf("LastSwap() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	ledger := newTokenLedger(t)
	mustMount(t, ledger, "m1", "/sys/fs/bpf")
	mustMount(t, ledger, "m2", "/sys/fs/bpf2")
	tight := testTokenConfig()
	tight.MaxMounts = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the current mount count = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testTokenConfig() {
		t.Fatalf("Config() after a rejected configure = %+v, want the original bounds", got)
	}
	if err := ledger.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := testTokenConfig()
	negative.MaxPermissions = -1
	if err := ledger.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative permission bound = %v, want ErrConfig", err)
	}
	wide := impl.Config{
		MaxMounts:         6,
		MaxTokensPerMount: 6,
		MaxPermissions:    6,
		MaxScan:           40,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := mustMount(t, ledger, "m3", "/sys/fs/bpf3")
	if view != (impl.MountView{Mount: "m3", Path: "/sys/fs/bpf3"}) {
		t.Fatalf("AddMount(m3) = %+v, want a fresh mount", view)
	}
	stats := ledger.Stats()
	if stats.Added != 3 || stats.Rejected != 3 || stats.Mounts != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three mounts and three rejections", stats)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAddMountsAndIssueTokens(t *testing.T) {
	ledger := newTokenLedger(t)
	view := mustMount(t, ledger, "m1", "/sys/fs/bpf")
	if view != (impl.MountView{Mount: "m1", Path: "/sys/fs/bpf"}) {
		t.Fatalf("AddMount(m1) = %+v, want generation zero without tokens", view)
	}
	mustMount(t, ledger, "m2", "/sys/fs/bpf2")
	issued := mustIssue(t, ledger, "m1", []string{"prog_load", "map_create"}, 0)
	if issued.Token != "t1" || issued.Mount != "m1" || issued.MountGeneration != 0 ||
		issued.Revision != 0 || issued.Ledger != 3 || !slices.Equal(issued.Permissions, []string{"map_create", "prog_load"}) {
		t.Fatalf("IssueToken(m1) = %+v, want t1 with two sorted permissions", issued)
	}
	token, ok := ledger.Token("t1")
	if !ok || token.Token != "t1" || token.Mount != "m1" || token.Revoked ||
		token.MountGeneration != 0 || token.Revision != 0 ||
		!slices.Equal(token.Permissions, []string{"map_create", "prog_load"}) {
		t.Fatalf("Token(t1) = %+v/%v, want the issued token", token, ok)
	}
	if got := ledger.TokenCount("m1"); got != 1 {
		t.Fatalf("TokenCount(m1) = %d, want 1", got)
	}
	if got := ledger.Tokens("m1"); !slices.Equal(got, []string{"t1"}) {
		t.Fatalf("Tokens(m1) = %v, want t1", got)
	}
	if got, ok := ledger.Mount("m1"); !ok || got.Tokens != 1 {
		t.Fatalf("Mount(m1) = %+v/%v, want one live token", got, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{Mounts: 2, Tokens: 1, LiveTokens: 1, Permissions: 2, Revision: 3}) {
		t.Fatalf("Summary() = %+v, want one token over two mounts", got)
	}
	stats := ledger.Stats()
	if stats.Added != 2 || stats.Issued != 1 || stats.Rejected != 0 ||
		stats.Mounts != 2 || stats.Tokens != 1 || stats.LiveTokens != 1 || stats.Permissions != 2 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want two mounts and one token", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUseTokenWithinGrantedPermissions(t *testing.T) {
	ledger := newTokenLedger(t)
	mustMount(t, ledger, "m1", "/sys/fs/bpf")
	issued := mustIssue(t, ledger, "m1", []string{"map_create", "prog_load"}, 0)
	first := mustUse(t, ledger, issued.Token, "map_create")
	if !first.Allowed || first.Cached || first.TokenRevision != 0 || first.MountGeneration != 0 || first.Ledger != 2 {
		t.Fatalf("UseToken(t1, map_create) = %+v, want a fresh allow", first)
	}
	second := mustUse(t, ledger, issued.Token, "map_create")
	if !second.Allowed || !second.Cached || second.TokenRevision != 0 || second.Ledger != 2 {
		t.Fatalf("UseToken(t1, map_create) again = %+v, want the cached allow", second)
	}
	third := mustUse(t, ledger, issued.Token, "prog_load")
	if !third.Allowed || !third.Cached || third.TokenRevision != 0 || third.Ledger != 2 {
		t.Fatalf("UseToken(t1, prog_load) = %+v, want the cached token grant", third)
	}
	if got := ledger.LastUse(); got != third {
		t.Fatalf("LastUse() = %+v, want the most recent use %+v", got, third)
	}
	if got := ledger.DelegationCount(); got != 1 {
		t.Fatalf("DelegationCount() = %d, want one cached token grant", got)
	}
	stats := ledger.Stats()
	if stats.Decisions != 3 || stats.CacheHits != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want three decisions and two cache hits", stats)
	}
	if got := ledger.Summary().Delegations; got != 1 {
		t.Fatalf("Summary().Delegations = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRevokePermissionRemovesGrant(t *testing.T) {
	ledger := newTokenLedger(t)
	mustMount(t, ledger, "m1", "/sys/fs/bpf")
	issued := mustIssue(t, ledger, "m1", []string{"map_create", "prog_load"}, 0)
	receipt, err := ledger.RevokePermission(issued.Token, "prog_load", 0)
	if err != nil {
		t.Fatalf("RevokePermission(t1, prog_load, 0): %v", err)
	}
	checkScan(t, receipt.Scanned, ledger.Config().MaxScan)
	if receipt.Token != "t1" || receipt.Permission != "prog_load" || receipt.Granted ||
		receipt.Permissions != 1 || receipt.Revision != 1 || receipt.Ledger != 3 {
		t.Fatalf("RevokePermission(t1, prog_load) = %+v, want one permission left at revision 1", receipt)
	}
	if got := ledger.Permissions("t1"); !slices.Equal(got, []string{"map_create"}) {
		t.Fatalf("Permissions(t1) = %v, want map_create only", got)
	}
	if view, ok := ledger.Token("t1"); !ok || view.Revision != 1 || view.Revoked {
		t.Fatalf("Token(t1) = %+v/%v, want revision 1 and still live", view, ok)
	}
	use := mustUse(t, ledger, issued.Token, "map_create")
	if !use.Allowed || use.TokenRevision != 1 || use.Ledger != 3 {
		t.Fatalf("UseToken(t1, map_create) = %+v, want the remaining permission to allow", use)
	}
	if _, err := ledger.RevokePermission(issued.Token, "prog_load", 1); !errors.Is(err, impl.ErrUnknownPermission) {
		t.Fatalf("RevokePermission for an absent permission = %v, want ErrUnknownPermission", err)
	}
	stats := ledger.Stats()
	if stats.RevokedPerm != 1 || stats.Rejected != 1 || stats.Decisions != 1 {
		t.Fatalf("Stats() = %+v, want one permission revocation", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestGrantPermissionExtendsToken(t *testing.T) {
	ledger := newTokenLedger(t)
	mustMount(t, ledger, "m1", "/sys/fs/bpf")
	issued := mustIssue(t, ledger, "m1", []string{"map_create"}, 0)
	receipt, err := ledger.GrantPermission(issued.Token, "prog_load", 0)
	if err != nil {
		t.Fatalf("GrantPermission(t1, prog_load, 0): %v", err)
	}
	checkScan(t, receipt.Scanned, ledger.Config().MaxScan)
	if receipt.Token != "t1" || receipt.Permission != "prog_load" || !receipt.Granted ||
		receipt.Permissions != 2 || receipt.Revision != 1 || receipt.Ledger != 3 {
		t.Fatalf("GrantPermission(t1, prog_load) = %+v, want two permissions at revision 1", receipt)
	}
	if got := ledger.Permissions("t1"); !slices.Equal(got, []string{"map_create", "prog_load"}) {
		t.Fatalf("Permissions(t1) = %v, want both permissions", got)
	}
	use := mustUse(t, ledger, issued.Token, "prog_load")
	if !use.Allowed || use.Cached || use.TokenRevision != 1 || use.Ledger != 3 {
		t.Fatalf("UseToken(t1, prog_load) = %+v, want a fresh allow after the grant", use)
	}
	if _, err := ledger.GrantPermission(issued.Token, "prog_load", 1); !errors.Is(err, impl.ErrDuplicatePermission) {
		t.Fatalf("repeated GrantPermission = %v, want ErrDuplicatePermission", err)
	}
	stats := ledger.Stats()
	if stats.GrantedPerm != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one grant and one rejection", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRevokeTokenMarksToken(t *testing.T) {
	ledger := newTokenLedger(t)
	mustMount(t, ledger, "m1", "/sys/fs/bpf")
	first := mustIssue(t, ledger, "m1", []string{"map_create"}, 0)
	second := mustIssue(t, ledger, "m1", []string{"prog_load"}, 0)
	if first.Token == second.Token {
		t.Fatalf("IssueToken returned the same identifier twice: %s", first.Token)
	}
	receipt, err := ledger.RevokeToken(first.Token, 0)
	if err != nil {
		t.Fatalf("RevokeToken(%s, 0): %v", first.Token, err)
	}
	checkScan(t, receipt.Scanned, ledger.Config().MaxScan)
	if receipt.Token != first.Token || receipt.Mount != "m1" || !receipt.Revoked ||
		receipt.Permissions != 1 || receipt.Revision != 1 || receipt.Ledger != 4 {
		t.Fatalf("RevokeToken(%s) = %+v, want the token retired at revision 1", first.Token, receipt)
	}
	if view, ok := ledger.Token(first.Token); !ok || !view.Revoked || view.Revision != 1 {
		t.Fatalf("Token(%s) = %+v/%v, want it marked revoked", first.Token, view, ok)
	}
	if got := ledger.TokenCount("m1"); got != 1 {
		t.Fatalf("TokenCount(m1) = %d, want 1", got)
	}
	if got := ledger.Tokens("m1"); !slices.Equal(got, []string{second.Token}) {
		t.Fatalf("Tokens(m1) = %v, want only %s", got, second.Token)
	}
	if got, ok := ledger.Mount("m1"); !ok || got.Tokens != 1 {
		t.Fatalf("Mount(m1) = %+v/%v, want one live token", got, ok)
	}
	if _, err := ledger.RevokeToken(first.Token, 1); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("repeated RevokeToken = %v, want ErrTokenRevoked", err)
	}
	if got := ledger.Summary(); got != (impl.Summary{Mounts: 1, Tokens: 2, LiveTokens: 1, Permissions: 2, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want two records and one live token", got)
	}
	stats := ledger.Stats()
	if stats.RevokedToken != 1 || stats.Rejected != 1 || stats.Issued != 2 {
		t.Fatalf("Stats() = %+v, want one revocation and two issuances", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfirmMountSwapMovesPath(t *testing.T) {
	ledger := newTokenLedger(t)
	mustMount(t, ledger, "m1", "/sys/fs/bpf")
	mustIssue(t, ledger, "m1", []string{"map_create"}, 0)
	ticket, err := ledger.BeginMountSwap("m1", "/sys/fs/bpf-new")
	if err != nil {
		t.Fatalf("BeginMountSwap(m1): %v", err)
	}
	if ticket != (impl.SwapTicket{
		Ticket: "sw-1", Mount: "m1", FromPath: "/sys/fs/bpf", ToPath: "/sys/fs/bpf-new", Generation: 0,
	}) {
		t.Fatalf("BeginMountSwap(m1) = %+v, want the first ticket", ticket)
	}
	if pending, ok := ledger.PendingSwap("m1"); !ok || pending != ticket {
		t.Fatalf("PendingSwap(m1) = %+v/%v, want the open ticket", pending, ok)
	}
	report, err := ledger.ConfirmMountSwap(ticket.Ticket)
	if err != nil {
		t.Fatalf("ConfirmMountSwap(%s): %v", ticket.Ticket, err)
	}
	checkScan(t, report.Scanned, ledger.Config().MaxScan)
	if report.Mount != "m1" || report.FromPath != "/sys/fs/bpf" || report.ToPath != "/sys/fs/bpf-new" ||
		report.Generation != 1 || report.Tokens != 1 || report.Invalidated != 0 || report.Ledger != 4 {
		t.Fatalf("ConfirmMountSwap = %+v, want the path swapped at mount generation 1", report)
	}
	if view, ok := ledger.Mount("m1"); !ok || view.Path != "/sys/fs/bpf-new" || view.Generation != 1 || view.Tokens != 1 {
		t.Fatalf("Mount(m1) = %+v/%v, want the new path", view, ok)
	}
	fresh := mustIssue(t, ledger, "m1", []string{"map_create"}, 1)
	if fresh.MountGeneration != 1 || fresh.Ledger != 5 {
		t.Fatalf("IssueToken after the swap = %+v, want a token for generation 1", fresh)
	}
	use := mustUse(t, ledger, fresh.Token, "map_create")
	if !use.Allowed || use.Cached || use.MountGeneration != 1 || use.Ledger != 5 {
		t.Fatalf("UseToken after the swap = %+v, want a fresh allow", use)
	}
	if got := ledger.LastSwap(); got != report {
		t.Fatalf("LastSwap() = %+v, want %+v", got, report)
	}
	if got := ledger.Stats().Swaps; got != 1 {
		t.Fatalf("Stats().Swaps = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAbortMountSwapKeepsMount(t *testing.T) {
	ledger := newTokenLedger(t)
	mustMount(t, ledger, "m1", "/sys/fs/bpf")
	issued := mustIssue(t, ledger, "m1", []string{"map_create"}, 0)
	ticket, err := ledger.BeginMountSwap("m1", "/sys/fs/bpf-new")
	if err != nil {
		t.Fatalf("BeginMountSwap(m1): %v", err)
	}
	if err := ledger.AbortMountSwap(ticket.Ticket); err != nil {
		t.Fatalf("AbortMountSwap(%s): %v", ticket.Ticket, err)
	}
	if _, ok := ledger.PendingSwap("m1"); ok {
		t.Fatalf("PendingSwap(m1) = true, want the ticket closed")
	}
	if view, ok := ledger.Mount("m1"); !ok || view.Path != "/sys/fs/bpf" || view.Generation != 0 {
		t.Fatalf("Mount(m1) = %+v/%v, want the original path and generation", view, ok)
	}
	use := mustUse(t, ledger, issued.Token, "map_create")
	if !use.Allowed || use.Cached || use.MountGeneration != 0 || use.Ledger != 4 {
		t.Fatalf("UseToken(t1, map_create) = %+v, want the token still usable", use)
	}
	stats := ledger.Stats()
	if stats.Tickets != 1 || stats.Aborts != 1 || stats.Swaps != 0 || stats.Mounts != 1 {
		t.Fatalf("Stats() = %+v, want one ticket and one abort", stats)
	}
	if got := ledger.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedTokenArguments(t *testing.T) {
	ledger := newTokenLedger(t)
	if _, err := ledger.AddMount("", "/sys/fs/bpf"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddMount with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.AddMount("m1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AddMount with an empty path = %v, want ErrArgument", err)
	}
	mustMount(t, ledger, "m1", "/sys/fs/bpf")
	if _, err := ledger.AddMount("m1", "/sys/fs/bpf2"); !errors.Is(err, impl.ErrDuplicateMount) {
		t.Fatalf("repeated AddMount = %v, want ErrDuplicateMount", err)
	}
	if _, err := ledger.IssueToken("ghost", []string{"map_create"}, 0); !errors.Is(err, impl.ErrUnknownMount) {
		t.Fatalf("IssueToken for an unknown mount = %v, want ErrUnknownMount", err)
	}
	if _, err := ledger.IssueToken("m1", nil, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("IssueToken without permissions = %v, want ErrArgument", err)
	}
	if _, err := ledger.IssueToken("m1", []string{""}, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("IssueToken with an empty permission = %v, want ErrArgument", err)
	}
	if _, err := ledger.IssueToken("m1", []string{"map_create", "map_create"}, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("IssueToken with a repeated permission = %v, want ErrArgument", err)
	}
	if _, err := ledger.IssueToken("m1", []string{"map_create"}, 9); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("IssueToken with a stale generation = %v, want ErrStaleGeneration", err)
	}
	issued := mustIssue(t, ledger, "m1", []string{"map_create"}, 0)
	if _, err := ledger.UseToken("ghost", "map_create"); !errors.Is(err, impl.ErrUnknownToken) {
		t.Fatalf("UseToken for an unknown token = %v, want ErrUnknownToken", err)
	}
	if _, err := ledger.UseToken(issued.Token, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("UseToken with an empty permission = %v, want ErrArgument", err)
	}
	if _, err := ledger.ConfirmMountSwap("ghost"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("ConfirmMountSwap for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	if got := ledger.MountCount(); got != 1 {
		t.Fatalf("MountCount() = %d, want rejected calls to leave one mount", got)
	}
	stats := ledger.Stats()
	if stats.Added != 1 || stats.Issued != 1 || stats.Rejected != 11 {
		t.Fatalf("Stats() = %+v, want one mount, one token and eleven rejections", stats)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 2", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectClosedTicketsAndRetiredTokens(t *testing.T) {
	ledger := newTokenLedger(t)
	mustMount(t, ledger, "m1", "/sys/fs/bpf")
	issued := mustIssue(t, ledger, "m1", []string{"map_create"}, 0)
	if _, err := ledger.RevokeToken(issued.Token, 0); err != nil {
		t.Fatalf("RevokeToken(%s, 0): %v", issued.Token, err)
	}
	if _, err := ledger.RevokeToken(issued.Token, 1); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("repeated RevokeToken = %v, want ErrTokenRevoked", err)
	}
	if _, err := ledger.GrantPermission(issued.Token, "prog_load", 1); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("GrantPermission on a retired token = %v, want ErrTokenRevoked", err)
	}
	ticket, err := ledger.BeginMountSwap("m1", "/sys/fs/bpf-new")
	if err != nil {
		t.Fatalf("BeginMountSwap(m1): %v", err)
	}
	if _, err := ledger.ConfirmMountSwap(ticket.Ticket); err != nil {
		t.Fatalf("ConfirmMountSwap(%s): %v", ticket.Ticket, err)
	}
	if _, err := ledger.ConfirmMountSwap(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated ConfirmMountSwap = %v, want ErrTicketClosed", err)
	}
	if err := ledger.AbortMountSwap(ticket.Ticket); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("AbortMountSwap after the confirmation = %v, want ErrTicketClosed", err)
	}
	if got := ledger.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if view, ok := ledger.Token(issued.Token); !ok || !view.Revoked {
		t.Fatalf("Token(%s) = %+v/%v, want it retired", issued.Token, view, ok)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMountTokenAndPermissionLimits(t *testing.T) {
	cfg := impl.Config{
		MaxMounts:         2,
		MaxTokensPerMount: 2,
		MaxPermissions:    2,
		MaxScan:           32,
	}
	ledger := impl.NewBPFTokenDelegation(cfg)
	mustMount(t, ledger, "m1", "/sys/fs/bpf")
	mustMount(t, ledger, "m2", "/sys/fs/bpf2")
	if _, err := ledger.AddMount("m3", "/sys/fs/bpf3"); !errors.Is(err, impl.ErrMountLimit) {
		t.Fatalf("AddMount past the mount capacity = %v, want ErrMountLimit", err)
	}
	mustIssue(t, ledger, "m1", []string{"map_create"}, 0)
	mustIssue(t, ledger, "m1", []string{"map_create"}, 0)
	if _, err := ledger.IssueToken("m1", []string{"map_create"}, 0); !errors.Is(err, impl.ErrTokenLimit) {
		t.Fatalf("IssueToken past the mount token capacity = %v, want ErrTokenLimit", err)
	}
	if _, err := ledger.IssueToken("m2", []string{"a", "b", "c"}, 0); !errors.Is(err, impl.ErrPermissionLimit) {
		t.Fatalf("IssueToken past the permission capacity = %v, want ErrPermissionLimit", err)
	}
	stats := ledger.Stats()
	if stats.Mounts != 2 || stats.Tokens != 2 || stats.LiveTokens != 2 || stats.Permissions != 2 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want two tokens and three rejections", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnUseAndSwap(t *testing.T) {
	ledger := newTokenLedger(t)
	mustMount(t, ledger, "m1", "/sys/fs/bpf")
	issued := mustIssue(t, ledger, "m1", []string{"map_create", "prog_load"}, 0)
	max := ledger.Config().MaxScan
	use := mustUse(t, ledger, issued.Token, "map_create")
	if !use.Allowed {
		t.Fatalf("UseToken(t1, map_create) = %+v, want an allow", use)
	}
	revoke, err := ledger.RevokePermission(issued.Token, "prog_load", 0)
	if err != nil {
		t.Fatalf("RevokePermission(t1, prog_load, 0): %v", err)
	}
	checkScan(t, revoke.Scanned, max)
	ticket, err := ledger.BeginMountSwap("m1", "/sys/fs/bpf-new")
	if err != nil {
		t.Fatalf("BeginMountSwap(m1): %v", err)
	}
	report, err := ledger.ConfirmMountSwap(ticket.Ticket)
	if err != nil {
		t.Fatalf("ConfirmMountSwap(%s): %v", ticket.Ticket, err)
	}
	checkScan(t, report.Scanned, max)
	if got := ledger.Stats().Scanned; got < 1 || got > max {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", got, max)
	}
	if got := ledger.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsLedger(t *testing.T) {
	source := newTokenLedger(t)
	mustMount(t, source, "m1", "/sys/fs/bpf")
	first := mustIssue(t, source, "m1", []string{"map_create", "prog_load"}, 0)
	if _, err := source.RevokePermission(first.Token, "prog_load", 0); err != nil {
		t.Fatalf("RevokePermission(t1, prog_load, 0): %v", err)
	}
	mustMount(t, source, "m2", "/sys/fs/bpf2")
	second := mustIssue(t, source, "m2", []string{"map_create"}, 0)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewBPFTokenDelegation(impl.Config{
		MaxMounts:         9,
		MaxTokensPerMount: 9,
		MaxPermissions:    9,
		MaxScan:           48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testTokenConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() after restore = %d, want 5", got)
	}
	if got := fresh.MountCount(); got != 2 {
		t.Fatalf("MountCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Mount("m1"); !ok || view.Path != "/sys/fs/bpf" || view.Generation != 0 || view.Tokens != 1 {
		t.Fatalf("Mount(m1) after restore = %+v/%v, want the original mount", view, ok)
	}
	if view, ok := fresh.Token(first.Token); !ok || view.Revision != 1 || view.Revoked ||
		!slices.Equal(view.Permissions, []string{"map_create"}) {
		t.Fatalf("Token(%s) after restore = %+v/%v, want the narrowed token", first.Token, view, ok)
	}
	if view, ok := fresh.Token(second.Token); !ok || view.Mount != "m2" || view.MountGeneration != 0 {
		t.Fatalf("Token(%s) after restore = %+v/%v, want the second token", second.Token, view, ok)
	}
	granted, err := fresh.GrantPermission(first.Token, "prog_load", 1)
	if err != nil {
		t.Fatalf("GrantPermission after restore: %v", err)
	}
	if granted.Revision != 2 || granted.Permissions != 2 || granted.Ledger != 6 {
		t.Fatalf("GrantPermission after restore = %+v, want revision 2", granted)
	}
	use := mustUse(t, fresh, first.Token, "prog_load")
	if !use.Allowed || use.Cached || use.TokenRevision != 2 || use.Ledger != 6 {
		t.Fatalf("UseToken after restore = %+v, want a fresh allow", use)
	}
	ticket, err := fresh.BeginMountSwap("m1", "/sys/fs/bpf-moved")
	if err != nil {
		t.Fatalf("BeginMountSwap after restore: %v", err)
	}
	if _, err := fresh.ConfirmMountSwap(ticket.Ticket); err != nil {
		t.Fatalf("ConfirmMountSwap after restore: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-token-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.MountCount(); got != 2 {
			t.Fatalf("MountCount() after rejected payload %d = %d, want 2", i, got)
		}
		if view, ok := fresh.Mount("m1"); !ok || view.Generation != 1 {
			t.Fatalf("Mount(m1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelUseOnDistinctTokens(t *testing.T) {
	ledger := newTokenLedger(t)
	mounts := []string{"m1", "m2", "m3", "m4"}
	tokens := make([]string, 0, len(mounts))
	for _, mount := range mounts {
		mustMount(t, ledger, mount, "/sys/fs/"+mount)
	}
	for _, mount := range mounts {
		tokens = append(tokens, mustIssue(t, ledger, mount, []string{"map_create"}, 0).Token)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(tokens))
	for _, token := range tokens {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := ledger.UseToken(id, "map_create"); err != nil {
				failures <- err
			}
		}(token)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("UseToken: %v", err)
	}
	if got := ledger.Stats().Decisions; got != 4 {
		t.Fatalf("Stats().Decisions = %d, want 4", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{Mounts: 4, Tokens: 4, LiveTokens: 4, Permissions: 4, Delegations: 4, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want four granted tokens", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
