package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-oauth-refresh-rotation-family"
)

func testLedgerLimits() impl.Limits {
	return impl.Limits{
		MaxAccounts:          6,
		MaxChainsPerAccount:  4,
		MaxRotationsPerChain: 6,
		MaxFenceChecks:       3,
	}
}

func enrollTestAccount(t *testing.T, l *impl.RotationLedger, account, device string) impl.AccountView {
	t.Helper()
	view, err := l.EnrollAccount(account, device)
	if err != nil {
		t.Fatalf("EnrollAccount(%q, %q) failed: %v", account, device, err)
	}
	return view
}

func openTestChain(t *testing.T, l *impl.RotationLedger, account, device string) impl.LeaseView {
	t.Helper()
	lease, err := l.OpenChain(account, device)
	if err != nil {
		t.Fatalf("OpenChain(%q, %q) failed: %v", account, device, err)
	}
	return lease
}

func rotateTestLease(t *testing.T, l *impl.RotationLedger, leaseID, device, proof string) impl.Rotation {
	t.Helper()
	rotation, err := l.Rotate(leaseID, device, proof)
	if err != nil {
		t.Fatalf("Rotate(%q, %q) failed: %v", leaseID, device, err)
	}
	return rotation
}

func TestApplyLimitsAdoptsFenceBudget(t *testing.T) {
	l := impl.NewRotationLedger(testLedgerLimits())
	want := impl.Limits{
		MaxAccounts:          3,
		MaxChainsPerAccount:  5,
		MaxRotationsPerChain: 7,
		MaxFenceChecks:       4,
	}
	if err := l.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := l.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	for i := 0; i < 3; i++ {
		enrollTestAccount(t, l, fmt.Sprintf("account-%02d", i), "device-shared")
	}
	if stats := l.Stats(); stats.Accounts != 3 || stats.Chains != 0 {
		t.Fatalf("Stats() = %+v, want three enrolled accounts and no chains", stats)
	}
}

func TestApplyLimitsRejectsDegenerateLimits(t *testing.T) {
	l := impl.NewRotationLedger(testLedgerLimits())
	cases := []impl.Limits{
		{MaxAccounts: 0, MaxChainsPerAccount: 4, MaxRotationsPerChain: 4, MaxFenceChecks: 3},
		{MaxAccounts: 4, MaxChainsPerAccount: 0, MaxRotationsPerChain: 4, MaxFenceChecks: 3},
		{MaxAccounts: 4, MaxChainsPerAccount: 4, MaxRotationsPerChain: 0, MaxFenceChecks: 3},
		{MaxAccounts: 4, MaxChainsPerAccount: 4, MaxRotationsPerChain: 4, MaxFenceChecks: 0},
	}
	for i, limits := range cases {
		if err := l.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", i, limits, err)
		}
	}
	if got := l.Limits(); got != testLedgerLimits() {
		t.Fatalf("Limits() = %+v, want the original limits %+v", got, testLedgerLimits())
	}
}

func TestEnrollAccountBindsFirstDeviceGeneration(t *testing.T) {
	l := impl.NewRotationLedger(testLedgerLimits())
	view, err := l.EnrollAccount("account-a", "device-1")
	if err != nil {
		t.Fatalf("EnrollAccount failed: %v", err)
	}
	if view.ID != "account-a" || view.Device != "device-1" || view.DeviceGeneration != 1 {
		t.Fatalf("account view = %+v, want device-1 at generation 1", view)
	}
	if _, err := l.EnrollAccount("account-a", "device-2"); !errors.Is(err, impl.ErrAccountExists) {
		t.Fatalf("duplicate EnrollAccount error = %v, want ErrAccountExists", err)
	}
	if _, err := l.EnrollAccount("", "device-1"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty account error = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.EnrollAccount("account-b", ""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty device error = %v, want ErrInvalidArgument", err)
	}
	accounts := l.Accounts()
	if len(accounts) != 1 || accounts[0].ID != "account-a" {
		t.Fatalf("Accounts() = %+v, want exactly account-a", accounts)
	}
	if _, ok := l.Account("account-b"); ok {
		t.Fatal("Account reports an account that was never enrolled")
	}
}

func TestOpenChainIssuesEpochOneLease(t *testing.T) {
	l := impl.NewRotationLedger(testLedgerLimits())
	enrollTestAccount(t, l, "account-a", "device-1")
	lease, err := l.OpenChain("account-a", "device-1")
	if err != nil {
		t.Fatalf("OpenChain failed: %v", err)
	}
	if lease.ID == "" || lease.Chain == "" || lease.Account != "account-a" {
		t.Fatalf("lease view = %+v, want a bound first lease", lease)
	}
	if lease.Epoch != 1 || lease.State != impl.LeaseIssued || lease.DeviceGeneration != 1 {
		t.Fatalf("lease = %+v, want epoch 1 issued at device generation 1", lease)
	}
	chain, ok := l.Chain(lease.Chain)
	if !ok {
		t.Fatalf("Chain(%q) not found", lease.Chain)
	}
	if chain.Epoch != 1 || chain.Floor != 1 || chain.State != impl.ChainOpen || chain.Rotations != 0 {
		t.Fatalf("chain = %+v, want an open chain at epoch 1 with floor 1", chain)
	}
	if _, err := l.OpenChain("account-a", "device-2"); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("OpenChain on another device error = %v, want ErrDeviceMismatch", err)
	}
	if _, err := l.OpenChain("ghost", "device-1"); !errors.Is(err, impl.ErrAccountUnknown) {
		t.Fatalf("OpenChain for an unknown account error = %v, want ErrAccountUnknown", err)
	}
	outstanding, err := l.Outstanding(lease.Chain)
	if err != nil {
		t.Fatalf("Outstanding failed: %v", err)
	}
	if outstanding != 1 {
		t.Fatalf("Outstanding() = %d, want 1", outstanding)
	}
	leases, err := l.LeasesOf(lease.Chain)
	if err != nil {
		t.Fatalf("LeasesOf failed: %v", err)
	}
	if len(leases) != 1 || leases[0].ID != lease.ID {
		t.Fatalf("LeasesOf() = %+v, want the first lease only", leases)
	}
}

func TestRotateConsumesLeaseAndAdvancesEpoch(t *testing.T) {
	l := impl.NewRotationLedger(testLedgerLimits())
	enrollTestAccount(t, l, "account-a", "device-1")
	lease := openTestChain(t, l, "account-a", "device-1")
	rotation, err := l.Rotate(lease.ID, "device-1", "proof-token")
	if err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	if rotation.Spent.ID != lease.ID || rotation.Spent.State != impl.LeaseSpent || rotation.Spent.Epoch != 1 {
		t.Fatalf("spent lease = %+v, want the first lease marked spent", rotation.Spent)
	}
	if rotation.Next.Chain != lease.Chain || rotation.Next.Epoch != 2 || rotation.Next.State != impl.LeaseIssued {
		t.Fatalf("next lease = %+v, want epoch 2 of the same chain", rotation.Next)
	}
	if rotation.Next.Device != "device-1" || rotation.Next.DeviceGeneration != 1 {
		t.Fatalf("next lease = %+v, want the same device binding", rotation.Next)
	}
	if rotation.FenceChecks < 1 || rotation.FenceChecks > testLedgerLimits().MaxFenceChecks {
		t.Fatalf("FenceChecks = %d, want 1..%d", rotation.FenceChecks, testLedgerLimits().MaxFenceChecks)
	}
	chain, ok := l.Chain(lease.Chain)
	if !ok {
		t.Fatalf("Chain(%q) not found after rotation", lease.Chain)
	}
	if chain.Epoch != 2 || chain.Floor != 1 || chain.Rotations != 1 {
		t.Fatalf("chain = %+v, want epoch 2, floor 1 and one rotation", chain)
	}
}

func TestRotateKeepsAccountBindingAcrossEpochs(t *testing.T) {
	l := impl.NewRotationLedger(testLedgerLimits())
	enrollTestAccount(t, l, "account-a", "device-1")
	lease := openTestChain(t, l, "account-a", "device-1")
	first := rotateTestLease(t, l, lease.ID, "device-1", "proof-1")
	second := rotateTestLease(t, l, first.Next.ID, "device-1", "proof-2")
	third := rotateTestLease(t, l, second.Next.ID, "device-1", "proof-3")
	if second.Next.Epoch != 3 || third.Next.Epoch != 4 {
		t.Fatalf("epochs after three rotations = %d then %d, want 3 then 4", second.Next.Epoch, third.Next.Epoch)
	}
	for _, successor := range []impl.LeaseView{first.Next, second.Next, third.Next} {
		if successor.Account != "account-a" || successor.Device != "device-1" || successor.DeviceGeneration != 1 {
			t.Fatalf("successor = %+v, want the original account and device binding", successor)
		}
	}
	chain, ok := l.Chain(lease.Chain)
	if !ok {
		t.Fatalf("Chain(%q) not found", lease.Chain)
	}
	if chain.Epoch != 4 || chain.Rotations != 3 {
		t.Fatalf("chain = %+v, want epoch 4 with three rotations", chain)
	}
	outstanding, err := l.Outstanding(lease.Chain)
	if err != nil {
		t.Fatalf("Outstanding failed: %v", err)
	}
	if outstanding != 1 {
		t.Fatalf("Outstanding() = %d, want exactly one live lease", outstanding)
	}
}

func TestRebindDeviceRetiresOutstandingLeases(t *testing.T) {
	limits := testLedgerLimits()
	limits.MaxChainsPerAccount = 3
	l := impl.NewRotationLedger(limits)
	enrollTestAccount(t, l, "account-a", "device-1")
	first := openTestChain(t, l, "account-a", "device-1")
	second := openTestChain(t, l, "account-a", "device-1")
	third := openTestChain(t, l, "account-a", "device-1")
	rotation := rotateTestLease(t, l, first.ID, "device-1", "proof-token")

	retired, err := l.RebindDevice("account-a", "device-2")
	if err != nil {
		t.Fatalf("RebindDevice failed: %v", err)
	}
	if retired != 3 {
		t.Fatalf("RebindDevice retired %d leases, want 3", retired)
	}
	account, ok := l.Account("account-a")
	if !ok {
		t.Fatal("Account(account-a) not found after rebinding")
	}
	if account.Device != "device-2" || account.DeviceGeneration != 2 {
		t.Fatalf("account = %+v, want device-2 at generation 2", account)
	}
	for _, lease := range []impl.LeaseView{rotation.Next, second, third} {
		if _, err := l.Rotate(lease.ID, "device-1", "proof-token"); !errors.Is(err, impl.ErrStaleEpoch) {
			t.Fatalf("Rotate(%q) after rebinding error = %v, want ErrStaleEpoch", lease.ID, err)
		}
	}
	firstChain, _ := l.Chain(first.Chain)
	if firstChain.Floor != 3 || firstChain.Epoch != 2 {
		t.Fatalf("first chain = %+v, want epoch 2 and floor 3 after rebinding", firstChain)
	}
	secondChain, _ := l.Chain(second.Chain)
	if secondChain.Floor != 2 || secondChain.Epoch != 1 {
		t.Fatalf("second chain = %+v, want epoch 1 and floor 2 after rebinding", secondChain)
	}
	for _, chainID := range []string{first.Chain, second.Chain, third.Chain} {
		outstanding, err := l.Outstanding(chainID)
		if err != nil {
			t.Fatalf("Outstanding(%q) failed: %v", chainID, err)
		}
		if outstanding != 0 {
			t.Fatalf("Outstanding(%q) = %d, want 0 after rebinding", chainID, outstanding)
		}
	}
	rebound := openTestChain(t, l, "account-a", "device-2")
	if rebound.DeviceGeneration != 2 {
		t.Fatalf("lease after rebinding = %+v, want device generation 2", rebound)
	}
	if stats := l.Stats(); stats.Rebinds != 1 {
		t.Fatalf("Stats() = %+v, want one recorded rebinding", stats)
	}
}

func TestAccountChainQuotaReleasesOnSeal(t *testing.T) {
	limits := testLedgerLimits()
	limits.MaxChainsPerAccount = 2
	l := impl.NewRotationLedger(limits)
	enrollTestAccount(t, l, "account-a", "device-1")
	first := openTestChain(t, l, "account-a", "device-1")
	second := openTestChain(t, l, "account-a", "device-1")
	if _, err := l.OpenChain("account-a", "device-1"); !errors.Is(err, impl.ErrChainCap) {
		t.Fatalf("third OpenChain error = %v, want ErrChainCap", err)
	}
	if err := l.SealChain(first.Chain); err != nil {
		t.Fatalf("SealChain failed: %v", err)
	}
	third := openTestChain(t, l, "account-a", "device-1")
	if third.Chain == "" {
		t.Fatal("OpenChain after sealing did not return a chain")
	}
	account, ok := l.Account("account-a")
	if !ok {
		t.Fatal("Account(account-a) not found")
	}
	if account.Chains != 3 || account.OpenChains != 2 {
		t.Fatalf("account = %+v, want three chains with two open", account)
	}
	if stats := l.Stats(); stats.Chains != 3 || stats.OpenChains != 2 {
		t.Fatalf("Stats() = %+v, want three chains with two open", stats)
	}
	_ = second
}

func TestRotationCapStopsAtConfiguredLimit(t *testing.T) {
	limits := testLedgerLimits()
	limits.MaxRotationsPerChain = 2
	l := impl.NewRotationLedger(limits)
	enrollTestAccount(t, l, "account-a", "device-1")
	lease := openTestChain(t, l, "account-a", "device-1")
	first := rotateTestLease(t, l, lease.ID, "device-1", "proof-1")
	second := rotateTestLease(t, l, first.Next.ID, "device-1", "proof-2")
	if second.Next.Epoch != 3 {
		t.Fatalf("second rotation issued epoch %d, want 3", second.Next.Epoch)
	}
	if _, err := l.Rotate(second.Next.ID, "device-1", "proof-3"); !errors.Is(err, impl.ErrRotationCap) {
		t.Fatalf("rotation past the cap error = %v, want ErrRotationCap", err)
	}
	chain, ok := l.Chain(lease.Chain)
	if !ok {
		t.Fatalf("Chain(%q) not found", lease.Chain)
	}
	if chain.Epoch != 3 || chain.Rotations != 2 {
		t.Fatalf("chain = %+v, want epoch 3 with two rotations", chain)
	}
	if live, ok := l.Lease(second.Next.ID); !ok || live.State != impl.LeaseIssued {
		t.Fatalf("live lease = %+v, want the epoch 3 lease still issued", live)
	}
	if stats := l.Stats(); stats.Rotations != 2 {
		t.Fatalf("Stats() = %+v, want two rotations", stats)
	}
}

func TestExportLedgerLoadRestoresFence(t *testing.T) {
	l := impl.NewRotationLedger(testLedgerLimits())
	enrollTestAccount(t, l, "account-a", "device-1")
	lease := openTestChain(t, l, "account-a", "device-1")
	rotation := rotateTestLease(t, l, lease.ID, "device-1", "proof-token")
	data, err := l.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportLedger returned an empty ledger")
	}

	loaded := impl.NewRotationLedger(impl.Limits{})
	if err := loaded.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger failed: %v", err)
	}
	if got := loaded.Limits(); got != testLedgerLimits() {
		t.Fatalf("loaded Limits() = %+v, want %+v", got, testLedgerLimits())
	}
	account, ok := loaded.Account("account-a")
	if !ok || account.Device != "device-1" || account.DeviceGeneration != 1 {
		t.Fatalf("loaded account = %+v, want the original device binding", account)
	}
	chain, ok := loaded.Chain(lease.Chain)
	if !ok || chain.Epoch != 2 || chain.Floor != 1 || chain.Rotations != 1 {
		t.Fatalf("loaded chain = %+v, want epoch 2, floor 1 and one rotation", chain)
	}
	next, err := loaded.Rotate(rotation.Next.ID, "device-1", "proof-next")
	if err != nil {
		t.Fatalf("Rotate after LoadLedger failed: %v", err)
	}
	if next.Next.Epoch != 3 {
		t.Fatalf("successor epoch = %d, want 3 after loading", next.Next.Epoch)
	}

	replay := impl.NewRotationLedger(impl.Limits{})
	if err := replay.LoadLedger(data); err != nil {
		t.Fatalf("second LoadLedger failed: %v", err)
	}
	if _, err := replay.Rotate(rotation.Spent.ID, "device-1", "proof-token"); !errors.Is(err, impl.ErrReplayDetected) {
		t.Fatalf("replay after LoadLedger error = %v, want ErrReplayDetected", err)
	}
}

func TestLoadLedgerRejectsMalformedWithoutChange(t *testing.T) {
	l := impl.NewRotationLedger(testLedgerLimits())
	enrollTestAccount(t, l, "account-a", "device-1")
	lease := openTestChain(t, l, "account-a", "device-1")
	rotation := rotateTestLease(t, l, lease.ID, "device-1", "proof-token")
	payloads := [][]byte{
		nil,
		[]byte(""),
		[]byte("{"),
		[]byte("null"),
		[]byte(`{"Limits":{}}`),
	}
	for i, payload := range payloads {
		if err := l.LoadLedger(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("case %d: LoadLedger error = %v, want ErrBadLedger", i, err)
		}
	}
	next, err := l.Rotate(rotation.Next.ID, "device-1", "proof-next")
	if err != nil {
		t.Fatalf("Rotate after a rejected ledger failed: %v", err)
	}
	if next.Next.Epoch != 3 {
		t.Fatalf("successor epoch = %d, want 3 with the original ledger intact", next.Next.Epoch)
	}
}

func TestConcurrentRotateDistinctChains(t *testing.T) {
	limits := testLedgerLimits()
	limits.MaxChainsPerAccount = 8
	limits.MaxAccounts = 1
	l := impl.NewRotationLedger(limits)
	enrollTestAccount(t, l, "account-a", "device-1")
	leases := make([]impl.LeaseView, 8)
	for i := range leases {
		leases[i] = openTestChain(t, l, "account-a", "device-1")
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(leases))
	for _, lease := range leases {
		lease := lease
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := l.Rotate(lease.ID, "device-1", "proof-token"); err != nil {
				failures <- err
			}
		}()
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("concurrent rotation on a distinct chain failed: %v", err)
	}
	if stats := l.Stats(); stats.Rotations != 8 || stats.Rejections != 0 {
		t.Fatalf("Stats() = %+v, want eight rotations and no rejections", stats)
	}
	for _, lease := range leases {
		chain, ok := l.Chain(lease.Chain)
		if !ok {
			t.Fatalf("Chain(%q) not found", lease.Chain)
		}
		if chain.Epoch != 2 || chain.Rotations != 1 {
			t.Fatalf("chain = %+v, want epoch 2 after one rotation", chain)
		}
	}
}
