package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-directory-lease-fence"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxClients:     6,
		MaxDirectories: 6,
		MaxEntries:     4,
		MaxLeases:      4,
		MaxTickets:     3,
		LeaseTTL:       5,
		ExpireBatch:    2,
		MaxScan:        16,
	}
}

func newLedger(t *testing.T) *impl.DirectoryLeaseFence {
	t.Helper()
	return impl.NewDirectoryLeaseFence(testConfig())
}

func mustRegister(t *testing.T, ledger *impl.DirectoryLeaseFence, client string) impl.ClientView {
	t.Helper()
	view, err := ledger.RegisterClient(client)
	if err != nil {
		t.Fatalf("RegisterClient(%s): %v", client, err)
	}
	return view
}

func mustCreateDirectory(t *testing.T, ledger *impl.DirectoryLeaseFence, directory string) impl.DirectoryView {
	t.Helper()
	view, err := ledger.CreateDirectory(directory)
	if err != nil {
		t.Fatalf("CreateDirectory(%s): %v", directory, err)
	}
	return view
}

func mustAcquire(t *testing.T, ledger *impl.DirectoryLeaseFence, directory, client string) impl.LeaseView {
	t.Helper()
	view, err := ledger.AcquireLease(directory, client)
	if err != nil {
		t.Fatalf("AcquireLease(%s, %s): %v", directory, client, err)
	}
	return view
}

func mustBeginEntry(t *testing.T, ledger *impl.DirectoryLeaseFence, directory, client string, lease uint64, name string) impl.EntryTicket {
	t.Helper()
	ticket, err := ledger.BeginEntry(directory, client, lease, name)
	if err != nil {
		t.Fatalf("BeginEntry(%s, %s, %d, %s): %v", directory, client, lease, name, err)
	}
	return ticket
}

func mustCommitEntry(t *testing.T, ledger *impl.DirectoryLeaseFence, ticket uint64, payload string) impl.EntryReceipt {
	t.Helper()
	receipt, err := ledger.CommitEntry(ticket, payload)
	if err != nil {
		t.Fatalf("CommitEntry(%d): %v", ticket, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func mustWriteEntry(t *testing.T, ledger *impl.DirectoryLeaseFence, directory, client string, lease uint64, name string, payload string) impl.EntryReceipt {
	t.Helper()
	ticket := mustBeginEntry(t, ledger, directory, client, lease, name)
	return mustCommitEntry(t, ledger, ticket.ID, payload)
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

func wantEntryNames(t *testing.T, what string, got []impl.EntryView, want []string) {
	t.Helper()
	names := make([]string, 0, len(got))
	for _, view := range got {
		names = append(names, view.Name)
	}
	if !slices.Equal(names, want) {
		t.Fatalf("%s names = %v, want %v", what, names, want)
	}
}

func TestNewLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewDirectoryLeaseFence(testConfig())
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.Clock(); got != 0 {
		t.Fatalf("Clock() = %d, want 0", got)
	}
	if got := ledger.Clients(); len(got) != 0 {
		t.Fatalf("Clients() = %v, want none", got)
	}
	if view, ok := ledger.Client("alice"); ok || view.ID != "" {
		t.Fatalf("Client(alice) = %+v/%v, want an unknown client", view, ok)
	}
	if got := ledger.Directories(); len(got) != 0 {
		t.Fatalf("Directories() = %v, want none", got)
	}
	if view, ok := ledger.Directory("dir-7"); ok || view.ID != "" {
		t.Fatalf("Directory(dir-7) = %+v/%v, want an unknown directory", view, ok)
	}
	if got := ledger.Leases(); len(got) != 0 {
		t.Fatalf("Leases() = %+v, want none", got)
	}
	if view, ok := ledger.Lease("dir-7"); ok || view.Directory != "" {
		t.Fatalf("Lease(dir-7) = %+v/%v, want no lease", view, ok)
	}
	if got := ledger.Owner("dir-7"); got != "" {
		t.Fatalf("Owner(dir-7) = %q, want none", got)
	}
	if got := ledger.Entries("dir-7"); len(got) != 0 {
		t.Fatalf("Entries(dir-7) = %+v, want none", got)
	}
	if view, ok := ledger.Entry("dir-7", "entry-1"); ok || view.Name != "" {
		t.Fatalf("Entry(dir-7, entry-1) = %+v/%v, want no entry", view, ok)
	}
	if got := ledger.PendingEntries(); len(got) != 0 {
		t.Fatalf("PendingEntries() = %+v, want none", got)
	}
	if view, ok := ledger.Ticket(1); ok || view.Directory != "" {
		t.Fatalf("Ticket(1) = %+v/%v, want an unknown ticket", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want the zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastLease(); got.Directory != "" {
		t.Fatalf("LastLease() = %+v, want zero", got)
	}
	if got := ledger.LastEntry(); got.Name != "" {
		t.Fatalf("LastEntry() = %+v, want zero", got)
	}
	if got := ledger.LastExpire(); got.Expired != 0 || got.Remaining != 0 {
		t.Fatalf("LastExpire() = %+v, want zero", got)
	}
	if got := ledger.LastRelease(); got.Directory != "" {
		t.Fatalf("LastRelease() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureWidensBounds(t *testing.T) {
	ledger := newLedger(t)
	mustRegister(t, ledger, "alice")
	mustRegister(t, ledger, "bob")
	mustCreateDirectory(t, ledger, "dir-a")
	mustCreateDirectory(t, ledger, "dir-b")
	mustAcquire(t, ledger, "dir-a", "alice")
	mustAcquire(t, ledger, "dir-b", "bob")

	tightClients := testConfig()
	tightClients.MaxClients = 1
	if err := ledger.Configure(tightClients); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the client count = %v, want ErrConfig", err)
	}
	tightDirectories := testConfig()
	tightDirectories.MaxDirectories = 1
	if err := ledger.Configure(tightDirectories); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the directory count = %v, want ErrConfig", err)
	}
	tightLeases := testConfig()
	tightLeases.MaxLeases = 1
	if err := ledger.Configure(tightLeases); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the active lease count = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original bounds", got)
	}

	wide := impl.Config{
		MaxClients:     8,
		MaxDirectories: 8,
		MaxEntries:     6,
		MaxLeases:      6,
		MaxTickets:     5,
		LeaseTTL:       5,
		ExpireBatch:    3,
		MaxScan:        20,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	mustRegister(t, ledger, "carol")
	mustCreateDirectory(t, ledger, "dir-c")
	mustAcquire(t, ledger, "dir-c", "carol")
	if got := ledger.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if got := ledger.Summary(); got.Clients != 3 || got.Directories != 3 || got.Leases != 3 || got.Entries != 0 {
		t.Fatalf("Summary() = %+v, want three clients, three directories and three leases", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := newLedger(t)
	bad := []impl.Config{
		{},
		{MaxClients: 4, MaxDirectories: 4, MaxEntries: 4, MaxLeases: 2, MaxTickets: 2, LeaseTTL: 0, ExpireBatch: 1, MaxScan: 10},
		{MaxClients: 4, MaxDirectories: 4, MaxEntries: 4, MaxLeases: 2, MaxTickets: 2, LeaseTTL: 4, ExpireBatch: 0, MaxScan: 10},
		{MaxClients: 4, MaxDirectories: 4, MaxEntries: -1, MaxLeases: 2, MaxTickets: 2, LeaseTTL: 4, ExpireBatch: 1, MaxScan: 10},
		{MaxClients: 4, MaxDirectories: 4, MaxEntries: 4, MaxLeases: 2, MaxTickets: 0, LeaseTTL: 4, ExpireBatch: 1, MaxScan: 10},
		{MaxClients: 4, MaxDirectories: 4, MaxEntries: 4, MaxLeases: 2, MaxTickets: 2, LeaseTTL: 4, ExpireBatch: 1, MaxScan: 0},
	}
	for index, cfg := range bad {
		if err := ledger.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(bad %d, %+v) = %v, want ErrConfig", index, cfg, err)
		}
	}
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() after six rejected bounds = %+v, want the original bounds", got)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestLeaseLifecycleTracksExpiry(t *testing.T) {
	ledger := newLedger(t)
	mustRegister(t, ledger, "alice")
	mustRegister(t, ledger, "bob")
	mustCreateDirectory(t, ledger, "dir-7")
	lease := mustAcquire(t, ledger, "dir-7", "alice")
	if lease.Directory != "dir-7" || lease.Client != "alice" || lease.Lease == 0 || lease.Generation != 1 || lease.TTL != 5 || lease.Expiry != 5 || !lease.Active || lease.Renewals != 0 {
		t.Fatalf("AcquireLease(dir-7, alice) = %+v, want a five tick lease at generation one", lease)
	}
	if got := ledger.Owner("dir-7"); got != "alice" {
		t.Fatalf("Owner(dir-7) = %q, want alice", got)
	}
	renewed, err := ledger.RenewLease("dir-7", "alice", lease.Lease)
	if err != nil {
		t.Fatalf("RenewLease(dir-7, alice): %v", err)
	}
	if renewed.Expiry != 10 || renewed.Renewals != 1 || !renewed.Active || renewed.Generation != lease.Generation {
		t.Fatalf("RenewLease(dir-7, alice) = %+v, want a lease extended to tick ten", renewed)
	}
	report, err := ledger.AdvanceClock(10)
	if err != nil {
		t.Fatalf("AdvanceClock(10): %v", err)
	}
	if report.Clock != 10 || report.Advanced != 10 || report.Leases != 0 || report.Expired != 1 {
		t.Fatalf("AdvanceClock(10) = %+v, want one expired lease at tick ten", report)
	}
	if got := ledger.Owner("dir-7"); got != "" {
		t.Fatalf("Owner(dir-7) after expiry = %q, want none", got)
	}
	expired, ok := ledger.Lease("dir-7")
	if !ok || expired.Active || expired.Lease != lease.Lease {
		t.Fatalf("Lease(dir-7) after expiry = %+v/%v, want the expired row", expired, ok)
	}
	taken := mustAcquire(t, ledger, "dir-7", "bob")
	if taken.Client != "bob" || taken.Generation != 2 || !taken.Active || taken.Expiry != 15 || taken.Lease == lease.Lease {
		t.Fatalf("AcquireLease(dir-7, bob) = %+v, want a second generation lease", taken)
	}
	if got := ledger.Owner("dir-7"); got != "bob" {
		t.Fatalf("Owner(dir-7) after takeover = %q, want bob", got)
	}
	if got := ledger.Leases(); len(got) != 1 || got[0].Client != "bob" {
		t.Fatalf("Leases() = %+v, want only the takeover", got)
	}
	if report, err := ledger.AdvanceClock(10); err != nil || report.Expired != 1 || report.Leases != 0 {
		t.Fatalf("AdvanceClock(10) = %+v/%v, want the takeover to expire too", report, err)
	}
	cleaned, err := ledger.ExpireLeases(1)
	if err != nil {
		t.Fatalf("ExpireLeases(1): %v", err)
	}
	if cleaned.Expired != 1 || cleaned.Remaining != 0 || len(cleaned.Leases) != 1 || cleaned.Leases[0] != "dir-7" {
		t.Fatalf("ExpireLeases(1) = %+v, want the expired directory dropped", cleaned)
	}
	if _, ok := ledger.Lease("dir-7"); ok {
		t.Fatalf("Lease(dir-7) still exists, want the cleanup to drop it")
	}
	if got := ledger.Stats(); got.Acquires != 2 || got.Renews != 1 || got.Expirations != 1 || got.Ticks != 2 {
		t.Fatalf("Stats() = %+v, want two acquisitions, one renewal and one expiration", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestEntryWritesNeedCurrentLease(t *testing.T) {
	ledger := newLedger(t)
	mustRegister(t, ledger, "alice")
	mustCreateDirectory(t, ledger, "dir-7")
	lease := mustAcquire(t, ledger, "dir-7", "alice")
	ticket := mustBeginEntry(t, ledger, "dir-7", "alice", lease.Lease, "entry-1")
	if ticket.Directory != "dir-7" || ticket.Name != "entry-1" || ticket.Client != "alice" || ticket.Lease != lease.Lease || ticket.Generation != lease.Generation || !ticket.Pending {
		t.Fatalf("BeginEntry(dir-7, entry-1) = %+v, want a pending ticket", ticket)
	}
	if got := ledger.PendingEntries(); len(got) != 1 || got[0].ID != ticket.ID {
		t.Fatalf("PendingEntries() = %+v, want one ticket", got)
	}
	receipt := mustCommitEntry(t, ledger, ticket.ID, "one")
	if receipt.Directory != "dir-7" || receipt.Name != "entry-1" || receipt.Client != "alice" || receipt.Entries != 1 {
		t.Fatalf("CommitEntry(%d) = %+v, want the first entry", ticket.ID, receipt)
	}
	entry, ok := ledger.Entry("dir-7", "entry-1")
	if !ok || entry.Client != "alice" || entry.Payload != "one" || entry.Generation != lease.Generation {
		t.Fatalf("Entry(dir-7, entry-1) = %+v/%v, want the committed entry", entry, ok)
	}
	mustWriteEntry(t, ledger, "dir-7", "alice", lease.Lease, "entry-2", "two")
	wantEntryNames(t, "Entries(dir-7)", ledger.Entries("dir-7"), []string{"entry-1", "entry-2"})
	if got, ok := ledger.Directory("dir-7"); !ok || got.Owner != "alice" || got.Lease != lease.Lease || got.Entries != 2 {
		t.Fatalf("Directory(dir-7) = %+v/%v, want two entries under the lease", got, ok)
	}
	if got := ledger.LastEntry(); got.Name != "entry-2" || got.Entries != 2 {
		t.Fatalf("LastEntry() = %+v, want the most recent entry", got)
	}
	if got := ledger.Summary(); got.Clients != 1 || got.Directories != 1 || got.Leases != 1 || got.Entries != 2 || got.Tickets != 0 {
		t.Fatalf("Summary() = %+v, want one directory with two entries", got)
	}
	if got := ledger.Stats(); got.Registers != 1 || got.Directories != 1 || got.Acquires != 1 || got.Begins != 2 || got.Commits != 2 || got.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two committed entries", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDeleteEntryAndLeaseHandoff(t *testing.T) {
	ledger := newLedger(t)
	mustRegister(t, ledger, "alice")
	mustRegister(t, ledger, "bob")
	mustCreateDirectory(t, ledger, "dir-7")
	first := mustAcquire(t, ledger, "dir-7", "alice")
	mustWriteEntry(t, ledger, "dir-7", "alice", first.Lease, "entry-1", "one")
	mustWriteEntry(t, ledger, "dir-7", "alice", first.Lease, "entry-2", "two")
	report, err := ledger.DeleteEntry("dir-7", "alice", first.Lease, "entry-1")
	if err != nil {
		t.Fatalf("DeleteEntry(dir-7, entry-1): %v", err)
	}
	if report.Directory != "dir-7" || report.Name != "entry-1" || report.Client != "alice" || report.Entries != 1 {
		t.Fatalf("DeleteEntry(dir-7, entry-1) = %+v, want one entry left", report)
	}
	if _, ok := ledger.Entry("dir-7", "entry-1"); ok {
		t.Fatalf("Entry(dir-7, entry-1) still exists, want it deleted")
	}
	released, err := ledger.ReleaseLease("dir-7", "alice", first.Lease)
	if err != nil {
		t.Fatalf("ReleaseLease(dir-7, alice): %v", err)
	}
	if released.Directory != "dir-7" || released.Client != "alice" || released.Lease != first.Lease {
		t.Fatalf("ReleaseLease(dir-7, alice) = %+v, want the released lease", released)
	}
	if _, ok := ledger.Lease("dir-7"); ok {
		t.Fatalf("Lease(dir-7) still exists, want the release to clear the lease table")
	}
	if got := ledger.Owner("dir-7"); got != "" {
		t.Fatalf("Owner(dir-7) after release = %q, want none", got)
	}
	second := mustAcquire(t, ledger, "dir-7", "bob")
	if second.Client != "bob" || second.Generation <= first.Generation || second.Lease == first.Lease {
		t.Fatalf("AcquireLease(dir-7, bob) = %+v, want a later generation", second)
	}
	if got := ledger.Owner("dir-7"); got != "bob" {
		t.Fatalf("Owner(dir-7) = %q, want bob", got)
	}
	mustWriteEntry(t, ledger, "dir-7", "bob", second.Lease, "entry-9", "nine")
	if entry, ok := ledger.Entry("dir-7", "entry-9"); !ok || entry.Client != "bob" || entry.Payload != "nine" {
		t.Fatalf("Entry(dir-7, entry-9) = %+v/%v, want the takeover's entry", entry, ok)
	}
	if got := ledger.Stats(); got.Releases != 1 || got.Deletes != 1 || got.Acquires != 2 || got.Commits != 3 {
		t.Fatalf("Stats() = %+v, want one release and one delete", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestInventoryListsAndReceipts(t *testing.T) {
	ledger := newLedger(t)
	mustRegister(t, ledger, "alice")
	mustRegister(t, ledger, "bob")
	mustCreateDirectory(t, ledger, "dir-a")
	mustCreateDirectory(t, ledger, "dir-b")
	leaseA := mustAcquire(t, ledger, "dir-a", "alice")
	leaseB := mustAcquire(t, ledger, "dir-b", "bob")
	mustWriteEntry(t, ledger, "dir-a", "alice", leaseA.Lease, "alpha", "a1")
	mustWriteEntry(t, ledger, "dir-a", "alice", leaseA.Lease, "beta", "a2")
	mustWriteEntry(t, ledger, "dir-b", "bob", leaseB.Lease, "gamma", "b1")
	wantNames(t, "Clients()", ledger.Clients(), []string{"alice", "bob"})
	wantNames(t, "Directories()", ledger.Directories(), []string{"dir-a", "dir-b"})
	leases := ledger.Leases()
	if len(leases) != 2 || leases[0].Directory != "dir-a" || leases[1].Directory != "dir-b" {
		t.Fatalf("Leases() = %+v, want both leases in directory order", leases)
	}
	if got := ledger.LastLease(); got.Directory != "dir-b" || got.Client != "bob" {
		t.Fatalf("LastLease() = %+v, want the most recent acquisition", got)
	}
	wantEntryNames(t, "Entries(dir-a)", ledger.Entries("dir-a"), []string{"alpha", "beta"})
	if view, ok := ledger.Client("bob"); !ok || view.Leases != 1 || view.Entries != 1 {
		t.Fatalf("Client(bob) = %+v/%v, want one lease and one entry", view, ok)
	}
	summary := ledger.Summary()
	if summary.Clients != 2 || summary.Directories != 2 || summary.Leases != 2 || summary.Expired != 0 || summary.Entries != 3 || summary.Tickets != 0 {
		t.Fatalf("Summary() = %+v, want two directories over three entries", summary)
	}
	stats := ledger.Stats()
	if stats.Registers != 2 || stats.Directories != 2 || stats.Acquires != 2 || stats.Begins != 3 || stats.Commits != 3 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want three committed entries", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectClientDirectoryAndLeaseArguments(t *testing.T) {
	ledger := newLedger(t)
	if _, err := ledger.RegisterClient(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RegisterClient with an empty identifier = %v, want ErrArgument", err)
	}
	mustRegister(t, ledger, "alice")
	if _, err := ledger.RegisterClient("alice"); !errors.Is(err, impl.ErrDuplicateClient) {
		t.Fatalf("repeated RegisterClient = %v, want ErrDuplicateClient", err)
	}
	if _, err := ledger.CreateDirectory(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateDirectory with an empty identifier = %v, want ErrArgument", err)
	}
	mustCreateDirectory(t, ledger, "dir-7")
	if _, err := ledger.CreateDirectory("dir-7"); !errors.Is(err, impl.ErrDuplicateDirectory) {
		t.Fatalf("repeated CreateDirectory = %v, want ErrDuplicateDirectory", err)
	}
	if _, err := ledger.AcquireLease("ghost", "alice"); !errors.Is(err, impl.ErrUnknownDirectory) {
		t.Fatalf("AcquireLease for an unknown directory = %v, want ErrUnknownDirectory", err)
	}
	if _, err := ledger.AcquireLease("dir-7", "ghost"); !errors.Is(err, impl.ErrUnknownClient) {
		t.Fatalf("AcquireLease for an unknown client = %v, want ErrUnknownClient", err)
	}
	lease := mustAcquire(t, ledger, "dir-7", "alice")
	if _, err := ledger.AcquireLease("dir-7", "alice"); !errors.Is(err, impl.ErrLeaseHeld) {
		t.Fatalf("AcquireLease on a held directory = %v, want ErrLeaseHeld", err)
	}
	if _, err := ledger.RenewLease("dir-7", "alice", 99); !errors.Is(err, impl.ErrUnknownLease) {
		t.Fatalf("RenewLease with an unknown lease = %v, want ErrUnknownLease", err)
	}
	mustRegister(t, ledger, "bob")
	if _, err := ledger.RenewLease("dir-7", "bob", lease.Lease); !errors.Is(err, impl.ErrLeaseHolder) {
		t.Fatalf("RenewLease by another client = %v, want ErrLeaseHolder", err)
	}
	if _, err := ledger.ReleaseLease("dir-7", "bob", lease.Lease); !errors.Is(err, impl.ErrLeaseHolder) {
		t.Fatalf("ReleaseLease by another client = %v, want ErrLeaseHolder", err)
	}
	if _, err := ledger.AdvanceClock(0); !errors.Is(err, impl.ErrClock) {
		t.Fatalf("AdvanceClock(0) = %v, want ErrClock", err)
	}
	if _, err := ledger.AdvanceClock(-1); !errors.Is(err, impl.ErrClock) {
		t.Fatalf("AdvanceClock(-1) = %v, want ErrClock", err)
	}
	if got := ledger.Owner("dir-7"); got != "alice" {
		t.Fatalf("Owner(dir-7) = %q, want the lease to survive the rejected calls", got)
	}
	if got := ledger.Stats().Rejected; got != 12 {
		t.Fatalf("Stats().Rejected = %d, want 12", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEntryArguments(t *testing.T) {
	ledger := newLedger(t)
	mustRegister(t, ledger, "alice")
	mustRegister(t, ledger, "bob")
	mustCreateDirectory(t, ledger, "dir-7")
	lease := mustAcquire(t, ledger, "dir-7", "alice")
	if _, err := ledger.BeginEntry("ghost", "alice", lease.Lease, "entry-1"); !errors.Is(err, impl.ErrUnknownDirectory) {
		t.Fatalf("BeginEntry for an unknown directory = %v, want ErrUnknownDirectory", err)
	}
	if _, err := ledger.BeginEntry("dir-7", "ghost", lease.Lease, "entry-1"); !errors.Is(err, impl.ErrUnknownClient) {
		t.Fatalf("BeginEntry for an unknown client = %v, want ErrUnknownClient", err)
	}
	if _, err := ledger.BeginEntry("dir-7", "bob", lease.Lease, "entry-1"); !errors.Is(err, impl.ErrLeaseHolder) {
		t.Fatalf("BeginEntry under another client's lease = %v, want ErrLeaseHolder", err)
	}
	if _, err := ledger.BeginEntry("dir-7", "alice", 99, "entry-1"); !errors.Is(err, impl.ErrUnknownLease) {
		t.Fatalf("BeginEntry with an unknown lease = %v, want ErrUnknownLease", err)
	}
	if _, err := ledger.BeginEntry("dir-7", "alice", lease.Lease, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginEntry with an empty name = %v, want ErrArgument", err)
	}
	mustWriteEntry(t, ledger, "dir-7", "alice", lease.Lease, "entry-1", "one")
	if _, err := ledger.BeginEntry("dir-7", "alice", lease.Lease, "entry-1"); !errors.Is(err, impl.ErrDuplicateEntry) {
		t.Fatalf("BeginEntry on a present name = %v, want ErrDuplicateEntry", err)
	}
	if _, err := ledger.DeleteEntry("dir-7", "alice", lease.Lease, "ghost"); !errors.Is(err, impl.ErrUnknownEntry) {
		t.Fatalf("DeleteEntry for an unknown name = %v, want ErrUnknownEntry", err)
	}
	if _, err := ledger.DeleteEntry("dir-7", "bob", lease.Lease, "entry-1"); !errors.Is(err, impl.ErrLeaseHolder) {
		t.Fatalf("DeleteEntry by another client = %v, want ErrLeaseHolder", err)
	}
	if _, ok := ledger.Entry("ghost", "entry-1"); ok {
		t.Fatalf("Entry(ghost, entry-1) exists, want an unknown directory to report no entry")
	}
	if got := ledger.Entries("dir-7"); len(got) != 1 || got[0].Name != "entry-1" {
		t.Fatalf("Entries(dir-7) = %+v, want the accepted entry", got)
	}
	if got := ledger.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEntryTicketSequence(t *testing.T) {
	ledger := newLedger(t)
	mustRegister(t, ledger, "alice")
	mustCreateDirectory(t, ledger, "dir-7")
	lease := mustAcquire(t, ledger, "dir-7", "alice")
	first := mustBeginEntry(t, ledger, "dir-7", "alice", lease.Lease, "entry-1")
	mustCommitEntry(t, ledger, first.ID, "one")
	if _, err := ledger.CommitEntry(first.ID, "again"); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated CommitEntry = %v, want ErrTicketClosed", err)
	}
	second := mustBeginEntry(t, ledger, "dir-7", "alice", lease.Lease, "entry-2")
	report, err := ledger.AbandonEntry(second.ID)
	if err != nil {
		t.Fatalf("AbandonEntry(%d): %v", second.ID, err)
	}
	if report.Ticket != second.ID || report.Name != "entry-2" || report.Pending != 0 {
		t.Fatalf("AbandonEntry(%d) = %+v, want the abandoned ticket", second.ID, report)
	}
	if _, err := ledger.CommitEntry(second.ID, "late"); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("CommitEntry after an abandon = %v, want ErrTicketClosed", err)
	}
	if _, err := ledger.AbandonEntry(second.ID); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated AbandonEntry = %v, want ErrTicketClosed", err)
	}
	if _, err := ledger.CommitEntry(99, "ghost"); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CommitEntry for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	if _, err := ledger.AbandonEntry(99); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("AbandonEntry for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	third := mustBeginEntry(t, ledger, "dir-7", "alice", lease.Lease, "entry-3")
	if _, err := ledger.CommitEntry(third.ID, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CommitEntry with an empty payload = %v, want ErrArgument", err)
	}
	if _, ok := ledger.Ticket(third.ID); !ok {
		t.Fatalf("Ticket(%d) is gone, want the rejected payload to leave the ticket open", third.ID)
	}
	if got := ledger.PendingEntries(); len(got) != 1 || got[0].ID != third.ID {
		t.Fatalf("PendingEntries() = %+v, want the open ticket", got)
	}
	if got := ledger.Entries("dir-7"); len(got) != 1 || got[0].Name != "entry-1" {
		t.Fatalf("Entries(dir-7) = %+v, want only the committed entry", got)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestClientDirectoryAndLeaseQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxClients:     2,
		MaxDirectories: 2,
		MaxEntries:     2,
		MaxLeases:      1,
		MaxTickets:     1,
		LeaseTTL:       5,
		ExpireBatch:    1,
		MaxScan:        12,
	}
	ledger := impl.NewDirectoryLeaseFence(cfg)
	mustRegister(t, ledger, "alice")
	mustRegister(t, ledger, "bob")
	if _, err := ledger.RegisterClient("carol"); !errors.Is(err, impl.ErrClientLimit) {
		t.Fatalf("RegisterClient past the client cap = %v, want ErrClientLimit", err)
	}
	mustCreateDirectory(t, ledger, "dir-a")
	mustCreateDirectory(t, ledger, "dir-b")
	if _, err := ledger.CreateDirectory("dir-c"); !errors.Is(err, impl.ErrDirectoryLimit) {
		t.Fatalf("CreateDirectory past the directory cap = %v, want ErrDirectoryLimit", err)
	}
	lease := mustAcquire(t, ledger, "dir-a", "alice")
	if _, err := ledger.AcquireLease("dir-b", "bob"); !errors.Is(err, impl.ErrLeaseLimit) {
		t.Fatalf("AcquireLease past the active lease cap = %v, want ErrLeaseLimit", err)
	}
	pending := mustBeginEntry(t, ledger, "dir-a", "alice", lease.Lease, "one")
	if _, err := ledger.BeginEntry("dir-a", "alice", lease.Lease, "two"); !errors.Is(err, impl.ErrTicketLimit) {
		t.Fatalf("BeginEntry past the ticket budget = %v, want ErrTicketLimit", err)
	}
	mustCommitEntry(t, ledger, pending.ID, "one")
	if _, err := ledger.BeginEntry("dir-a", "alice", lease.Lease, "two"); err != nil {
		t.Fatalf("BeginEntry after the ticket closed: %v", err)
	}
	mustWriteEntry(t, ledger, "dir-a", "alice", lease.Lease, "two", "two")
	if _, err := ledger.BeginEntry("dir-a", "alice", lease.Lease, "three"); !errors.Is(err, impl.ErrEntryLimit) {
		t.Fatalf("BeginEntry past the entry cap = %v, want ErrEntryLimit", err)
	}
	wide := cfg
	wide.MaxClients = 3
	wide.MaxDirectories = 3
	wide.MaxEntries = 3
	wide.MaxLeases = 2
	wide.MaxTickets = 2
	wide.ExpireBatch = 2
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustRegister(t, ledger, "carol")
	mustCreateDirectory(t, ledger, "dir-c")
	mustAcquire(t, ledger, "dir-b", "bob")
	mustWriteEntry(t, ledger, "dir-a", "alice", lease.Lease, "three", "three")
	if got := ledger.Summary(); got.Clients != 3 || got.Directories != 3 || got.Leases != 2 || got.Entries != 3 {
		t.Fatalf("Summary() = %+v, want three clients, three directories and three entries", got)
	}
	if got := ledger.Stats().Rejected; got != 5 {
		t.Fatalf("Stats().Rejected = %d, want 5", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestExpireBatchReleasesOnlyExpiredLeases(t *testing.T) {
	cfg := testConfig()
	cfg.MaxDirectories = 8
	cfg.MaxLeases = 8
	cfg.LeaseTTL = 1
	cfg.ExpireBatch = 2
	ledger := impl.NewDirectoryLeaseFence(cfg)
	mustRegister(t, ledger, "alice")
	mustRegister(t, ledger, "bob")
	for _, directory := range []string{"dir-a", "dir-b", "dir-c"} {
		mustCreateDirectory(t, ledger, directory)
		mustAcquire(t, ledger, directory, "alice")
	}
	if report, err := ledger.AdvanceClock(2); err != nil || report.Expired != 3 || report.Leases != 0 {
		t.Fatalf("AdvanceClock(2) = %+v/%v, want three expired leases", report, err)
	}
	mustCreateDirectory(t, ledger, "dir-d")
	fresh := mustAcquire(t, ledger, "dir-d", "bob")
	if fresh.Expiry != 3 || !fresh.Active {
		t.Fatalf("AcquireLease(dir-d, bob) = %+v, want a live lease", fresh)
	}
	if _, err := ledger.ExpireLeases(3); !errors.Is(err, impl.ErrExpireLimit) {
		t.Fatalf("ExpireLeases past the configured batch = %v, want ErrExpireLimit", err)
	}
	if _, err := ledger.ExpireLeases(0); !errors.Is(err, impl.ErrExpireLimit) {
		t.Fatalf("ExpireLeases with a zero limit = %v, want ErrExpireLimit", err)
	}
	first, err := ledger.ExpireLeases(2)
	if err != nil {
		t.Fatalf("ExpireLeases(2): %v", err)
	}
	if first.Expired != 2 || first.Remaining != 1 || len(first.Leases) != 2 {
		t.Fatalf("ExpireLeases(2) = %+v, want two of three expired leases dropped", first)
	}
	second, err := ledger.ExpireLeases(2)
	if err != nil {
		t.Fatalf("ExpireLeases(2): %v", err)
	}
	if second.Expired != 1 || second.Remaining != 0 || second.Leases[0] != "dir-c" {
		t.Fatalf("ExpireLeases(2) = %+v, want the last expired lease dropped", second)
	}
	if got := ledger.Owner("dir-d"); got != "bob" {
		t.Fatalf("Owner(dir-d) = %q, want the live lease to survive cleanup", got)
	}
	revision := ledger.Generation()
	empty, err := ledger.ExpireLeases(2)
	if err != nil {
		t.Fatalf("ExpireLeases(2) with no expired leases: %v", err)
	}
	if empty.Expired != 0 || empty.Remaining != 0 {
		t.Fatalf("ExpireLeases(2) with no expired leases = %+v, want no work", empty)
	}
	if got := ledger.Generation(); got != revision {
		t.Fatalf("Generation() = %d, want an empty pass to leave it at %d", got, revision)
	}
	if got := ledger.Leases(); len(got) != 1 || got[0].Directory != "dir-d" {
		t.Fatalf("Leases() = %+v, want only the live lease", got)
	}
	if got := ledger.Stats(); got.Expirations != 3 || got.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want three expirations and two rejections", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsLedger(t *testing.T) {
	source := newLedger(t)
	mustRegister(t, source, "alice")
	mustRegister(t, source, "bob")
	mustCreateDirectory(t, source, "dir-a")
	mustCreateDirectory(t, source, "dir-b")
	leaseA := mustAcquire(t, source, "dir-a", "alice")
	mustWriteEntry(t, source, "dir-a", "alice", leaseA.Lease, "entry-1", "one")
	mustWriteEntry(t, source, "dir-a", "alice", leaseA.Lease, "entry-2", "two")
	leaseB := mustAcquire(t, source, "dir-b", "bob")
	pending := mustBeginEntry(t, source, "dir-b", "bob", leaseB.Lease, "entry-9")
	if _, err := source.AdvanceClock(2); err != nil {
		t.Fatalf("AdvanceClock(2): %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewDirectoryLeaseFence(impl.Config{
		MaxClients:     9,
		MaxDirectories: 9,
		MaxEntries:     7,
		MaxLeases:      7,
		MaxTickets:     6,
		LeaseTTL:       9,
		ExpireBatch:    5,
		MaxScan:        24,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got, want := fresh.Generation(), source.Generation(); got != want {
		t.Fatalf("Generation() after restore = %d, want %d", got, want)
	}
	if got, want := fresh.Clock(), source.Clock(); got != want {
		t.Fatalf("Clock() after restore = %d, want %d", got, want)
	}
	wantNames(t, "Clients() after restore", fresh.Clients(), []string{"alice", "bob"})
	wantNames(t, "Directories() after restore", fresh.Directories(), []string{"dir-a", "dir-b"})
	if got := fresh.Owner("dir-a"); got != "alice" {
		t.Fatalf("Owner(dir-a) after restore = %q, want alice", got)
	}
	if got, ok := fresh.Lease("dir-b"); !ok || got.Client != "bob" || got.Expiry != leaseB.Expiry || got.Generation != leaseB.Generation {
		t.Fatalf("Lease(dir-b) after restore = %+v/%v, want the original row", got, ok)
	}
	wantEntryNames(t, "Entries(dir-a) after restore", fresh.Entries("dir-a"), []string{"entry-1", "entry-2"})
	if got, ok := fresh.Entry("dir-a", "entry-2"); !ok || got.Payload != "two" || got.Client != "alice" {
		t.Fatalf("Entry(dir-a, entry-2) after restore = %+v/%v, want the original payload", got, ok)
	}
	if got := fresh.PendingEntries(); len(got) != 1 || got[0].ID != pending.ID || got[0].Name != "entry-9" {
		t.Fatalf("PendingEntries() after restore = %+v, want the open ticket", got)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if receipt := mustCommitEntry(t, fresh, pending.ID, "nine"); receipt.Name != "entry-9" || receipt.Entries != 1 {
		t.Fatalf("CommitEntry(%d) after restore = %+v, want the restored lease to accept it", pending.ID, receipt)
	}
	if got := fresh.Owner("dir-a"); got != "alice" {
		t.Fatalf("Owner(dir-a) after the commit = %q, want alice", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSnapshots(t *testing.T) {
	ledger := newLedger(t)
	mustRegister(t, ledger, "alice")
	mustCreateDirectory(t, ledger, "dir-7")
	lease := mustAcquire(t, ledger, "dir-7", "alice")
	mustWriteEntry(t, ledger, "dir-7", "alice", lease.Lease, "entry-1", "one")
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	before, _ := ledger.Directory("dir-7")
	revision := ledger.Generation()
	for index, payload := range [][]byte{nil, []byte("not-a-lease-fence-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", index, len(payload), err)
		}
		after, ok := ledger.Directory("dir-7")
		if !ok || after != before {
			t.Fatalf("Directory(dir-7) after rejected payload %d = %+v/%v, want it unchanged", index, after, ok)
		}
		if got := ledger.Generation(); got != revision {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", index, got, revision)
		}
	}
	if got := ledger.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if got := ledger.Owner("dir-7"); got != "alice" {
		t.Fatalf("Owner(dir-7) after rejected payloads = %q, want alice", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelLeasesOnDistinctDirectories(t *testing.T) {
	ledger := impl.NewDirectoryLeaseFence(impl.Config{
		MaxClients:     6,
		MaxDirectories: 6,
		MaxEntries:     4,
		MaxLeases:      6,
		MaxTickets:     6,
		LeaseTTL:       5,
		ExpireBatch:    2,
		MaxScan:        16,
	})
	directories := []string{"dir-a", "dir-b", "dir-c", "dir-d"}
	var wg sync.WaitGroup
	failures := make(chan error, len(directories))
	for index, directory := range directories {
		wg.Add(1)
		go func(directory string, index int) {
			defer wg.Done()
			client := "client-" + directory
			if _, err := ledger.RegisterClient(client); err != nil {
				failures <- err
				return
			}
			if _, err := ledger.CreateDirectory(directory); err != nil {
				failures <- err
				return
			}
			lease, err := ledger.AcquireLease(directory, client)
			if err != nil {
				failures <- err
				return
			}
			name := "entry-" + directory
			ticket, err := ledger.BeginEntry(directory, client, lease.Lease, name)
			if err != nil {
				failures <- err
				return
			}
			if _, err := ledger.CommitEntry(ticket.ID, directory); err != nil {
				failures <- err
			}
		}(directory, index)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel lease: %v", err)
	}
	wantNames(t, "Directories()", ledger.Directories(), directories)
	for _, directory := range directories {
		client := "client-" + directory
		if got := ledger.Owner(directory); got != client {
			t.Fatalf("Owner(%s) = %q, want %s", directory, got, client)
		}
		entry, ok := ledger.Entry(directory, "entry-"+directory)
		if !ok || entry.Client != client || entry.Payload != directory {
			t.Fatalf("Entry(%s) = %+v/%v, want the committed entry", directory, entry, ok)
		}
	}
	if got := ledger.Generation(); got != 20 {
		t.Fatalf("Generation() = %d, want 20 accepted writes", got)
	}
	summary := ledger.Summary()
	if summary.Clients != 4 || summary.Directories != 4 || summary.Leases != 4 || summary.Entries != 4 || summary.Tickets != 0 {
		t.Fatalf("Summary() = %+v, want four leased directories", summary)
	}
	if got := ledger.Stats().Rejected; got != 0 {
		t.Fatalf("Stats().Rejected = %d, want 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
