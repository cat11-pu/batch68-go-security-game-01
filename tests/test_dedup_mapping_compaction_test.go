package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-dedup-mapping-compaction"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxLogical:    64,
		MaxPhysical:   12,
		MaxTickets:    3,
		CompactBatch:  3,
		RelocateBatch: 4,
		WarmBatch:     2,
		MaxScan:       16,
	}
}

func newLedger(t *testing.T) *impl.DedupMappingCompaction {
	t.Helper()
	return impl.NewDedupMappingCompaction(testConfig())
}

func mustWrite(t *testing.T, ledger *impl.DedupMappingCompaction, logical uint64, data string) impl.WriteReceipt {
	t.Helper()
	receipt, err := ledger.WriteBlock(logical, data)
	if err != nil {
		t.Fatalf("WriteBlock(%d): %v", logical, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func mustLookup(t *testing.T, ledger *impl.DedupMappingCompaction, logical uint64) impl.LookupView {
	t.Helper()
	view, err := ledger.Lookup(logical)
	if err != nil {
		t.Fatalf("Lookup(%d): %v", logical, err)
	}
	if view.Steps < 1 || view.Steps > ledger.Config().MaxScan {
		t.Fatalf("Lookup(%d) took %d steps, want between 1 and %d", logical, view.Steps, ledger.Config().MaxScan)
	}
	return view
}

func mustCompact(t *testing.T, ledger *impl.DedupMappingCompaction, limit int) impl.MappingCompactReport {
	t.Helper()
	report, err := ledger.CompactMapping(limit)
	if err != nil {
		t.Fatalf("CompactMapping(%d): %v", limit, err)
	}
	checkScanned(t, report.Scanned, ledger.Config().MaxScan)
	return report
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantLogical(t *testing.T, what string, got []impl.MappingView, want []uint64) {
	t.Helper()
	numbers := make([]uint64, 0, len(got))
	for _, view := range got {
		numbers = append(numbers, view.Logical)
	}
	if !slices.Equal(numbers, want) {
		t.Fatalf("%s logical numbers = %v, want %v", what, numbers, want)
	}
}

func TestNewLedgerReportsEmptyState(t *testing.T) {
	ledger := impl.NewDedupMappingCompaction(testConfig())
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.LogicalBlocks(); len(got) != 0 {
		t.Fatalf("LogicalBlocks() = %+v, want none", got)
	}
	if view, ok := ledger.LogicalBlock(1); ok || view.Logical != 0 {
		t.Fatalf("LogicalBlock(1) = %+v/%v, want no mapping", view, ok)
	}
	if got := ledger.PhysicalBlocks(); len(got) != 0 {
		t.Fatalf("PhysicalBlocks() = %+v, want none", got)
	}
	if view, ok := ledger.PhysicalBlock(1); ok || view.Number != 0 {
		t.Fatalf("PhysicalBlock(1) = %+v/%v, want no block", view, ok)
	}
	if number, ok := ledger.Resolve("digest"); ok || number != 0 {
		t.Fatalf("Resolve(digest) = %d/%v, want no block", number, ok)
	}
	if got := ledger.MappingBlocks(); len(got) != 0 {
		t.Fatalf("MappingBlocks() = %+v, want none", got)
	}
	if view, ok := ledger.MappingBlock(1); ok || view.ID != 0 {
		t.Fatalf("MappingBlock(1) = %+v/%v, want no compressed block", view, ok)
	}
	if got := ledger.Cache(); got != (impl.CacheView{}) {
		t.Fatalf("Cache() = %+v, want the zero shape", got)
	}
	if got := ledger.PendingRelocations(); len(got) != 0 {
		t.Fatalf("PendingRelocations() = %+v, want none", got)
	}
	if view, ok := ledger.Ticket(1); ok || view.Blocks != 0 {
		t.Fatalf("Ticket(1) = %+v/%v, want an unknown ticket", view, ok)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want the zero shape", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ledger.LastWrite(); got.Logical != 0 {
		t.Fatalf("LastWrite() = %+v, want zero", got)
	}
	if got := ledger.LastLookup(); got.Logical != 0 {
		t.Fatalf("LastLookup() = %+v, want zero", got)
	}
	if got := ledger.LastCompact(); got.Packed != 0 || got.Blocks != 0 {
		t.Fatalf("LastCompact() = %+v, want zero", got)
	}
	if got := ledger.LastRelocate(); got.Blocks != 0 {
		t.Fatalf("LastRelocate() = %+v, want zero", got)
	}
	if got := ledger.LastDelete(); got.Logical != 0 {
		t.Fatalf("LastDelete() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureWidensBounds(t *testing.T) {
	ledger := newLedger(t)
	mustWrite(t, ledger, 1, "alpha")
	mustWrite(t, ledger, 2, "beta")
	mustCompact(t, ledger, 2)
	tightLogical := testConfig()
	tightLogical.MaxLogical = 1
	if err := ledger.Configure(tightLogical); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the highest logical block = %v, want ErrConfig", err)
	}
	tightPhysical := testConfig()
	tightPhysical.MaxPhysical = 1
	if err := ledger.Configure(tightPhysical); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the physical block count = %v, want ErrConfig", err)
	}
	tightBatch := testConfig()
	tightBatch.CompactBatch = 1
	if err := ledger.Configure(tightBatch); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the packed entries per block = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original bounds", got)
	}
	wide := impl.Config{
		MaxLogical:    96,
		MaxPhysical:   20,
		MaxTickets:    5,
		CompactBatch:  4,
		RelocateBatch: 6,
		WarmBatch:     3,
		MaxScan:       24,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	mustWrite(t, ledger, 3, "gamma")
	if got := ledger.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if got := ledger.Summary().Logical; got != 3 {
		t.Fatalf("Summary().Logical = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := newLedger(t)
	bad := []impl.Config{
		{},
		{MaxLogical: 16, MaxPhysical: -1, MaxTickets: 2, CompactBatch: 2, RelocateBatch: 2, WarmBatch: 1, MaxScan: 8},
		{MaxLogical: 16, MaxPhysical: 4, MaxTickets: 2, CompactBatch: 0, RelocateBatch: 2, WarmBatch: 1, MaxScan: 8},
		{MaxLogical: 16, MaxPhysical: 4, MaxTickets: 2, CompactBatch: 2, RelocateBatch: 0, WarmBatch: 1, MaxScan: 8},
		{MaxLogical: 16, MaxPhysical: 4, MaxTickets: 2, CompactBatch: 2, RelocateBatch: 2, WarmBatch: 0, MaxScan: 8},
		{MaxLogical: 16, MaxPhysical: 4, MaxTickets: 0, CompactBatch: 2, RelocateBatch: 2, WarmBatch: 1, MaxScan: 8},
		{MaxLogical: 16, MaxPhysical: 4, MaxTickets: 2, CompactBatch: 2, RelocateBatch: 2, WarmBatch: 1, MaxScan: 0},
	}
	for index, cfg := range bad {
		if err := ledger.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(bad %d, %+v) = %v, want ErrConfig", index, cfg, err)
		}
	}
	if got := ledger.Config(); got != testConfig() {
		t.Fatalf("Config() after seven rejected bounds = %+v, want the original bounds", got)
	}
	if got := ledger.Stats().Rejected; got != 7 {
		t.Fatalf("Stats().Rejected = %d, want 7", got)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want rejected configures to leave it at 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestWriteBlockDeduplicatesContent(t *testing.T) {
	ledger := newLedger(t)
	first := mustWrite(t, ledger, 1, "alpha")
	if first.Logical != 1 || first.Physical == 0 || first.Reused || first.LogicalCount != 1 || first.PhysicalCount != 1 {
		t.Fatalf("WriteBlock(1, alpha) = %+v, want a fresh physical block", first)
	}
	second := mustWrite(t, ledger, 2, "alpha")
	if second.Physical != first.Physical || !second.Reused || second.LogicalCount != 2 || second.PhysicalCount != 1 {
		t.Fatalf("WriteBlock(2, alpha) = %+v, want the first physical block reused", second)
	}
	third := mustWrite(t, ledger, 3, "beta")
	if third.Physical == first.Physical || third.Reused || third.PhysicalCount != 2 {
		t.Fatalf("WriteBlock(3, beta) = %+v, want a second physical block", third)
	}
	wantLogical(t, "LogicalBlocks()", ledger.LogicalBlocks(), []uint64{1, 2, 3})
	if view, ok := ledger.LogicalBlock(2); !ok || view.Physical != first.Physical || view.Digest == "" {
		t.Fatalf("LogicalBlock(2) = %+v/%v, want the shared physical block", view, ok)
	}
	if view, ok := ledger.PhysicalBlock(first.Physical); !ok || view.Refs != 2 || view.Size != 5 || view.Digest == "" {
		t.Fatalf("PhysicalBlock(%d) = %+v/%v, want two references", first.Physical, view, ok)
	}
	if number, ok := ledger.Resolve(mustPhysicalDigest(t, ledger, first.Physical)); !ok || number != first.Physical {
		t.Fatalf("Resolve(digest) = %d/%v, want the existing block", number, ok)
	}
	if number, ok := ledger.Resolve("no-such-digest"); ok || number != 0 {
		t.Fatalf("Resolve(no-such-digest) = %d/%v, want no block", number, ok)
	}
	if got := ledger.LastWrite(); got.Logical != 3 || got.Physical != third.Physical {
		t.Fatalf("LastWrite() = %+v, want the most recent write", got)
	}
	summary := ledger.Summary()
	if summary.Logical != 3 || summary.Physical != 2 || summary.Live != 2 || summary.Entries != 0 || summary.MappingBlocks != 0 {
		t.Fatalf("Summary() = %+v, want three mappings over two blocks", summary)
	}
	if got := ledger.Stats(); got.Writes != 3 || got.Dedups != 1 || got.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want three writes and one dedup", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func mustPhysicalDigest(t *testing.T, ledger *impl.DedupMappingCompaction, number uint64) string {
	t.Helper()
	view, ok := ledger.PhysicalBlock(number)
	if !ok {
		t.Fatalf("PhysicalBlock(%d) is missing", number)
	}
	return view.Digest
}

func TestCompactMappingPacksEntries(t *testing.T) {
	ledger := newLedger(t)
	for logical := uint64(1); logical <= 6; logical++ {
		mustWrite(t, ledger, logical, "content")
	}
	first := mustCompact(t, ledger, 3)
	if first.Packed != 3 || first.Created != 1 || first.Blocks != 1 || first.Entries != 3 {
		t.Fatalf("CompactMapping(3) = %+v, want the first three entries packed", first)
	}
	second := mustCompact(t, ledger, 3)
	if second.Packed != 3 || second.Created != 1 || second.Blocks != 2 || second.Entries != 6 {
		t.Fatalf("CompactMapping(3) = %+v, want the remaining entries packed", second)
	}
	blocks := ledger.MappingBlocks()
	if len(blocks) != 2 || blocks[0].Start != 1 || blocks[0].End != 3 || len(blocks[0].Entries) != 3 {
		t.Fatalf("MappingBlocks() = %+v, want two blocks over three entries each", blocks)
	}
	if got, ok := ledger.MappingBlock(blocks[0].ID); !ok || got.Start != 1 || len(got.Entries) != 3 {
		t.Fatalf("MappingBlock(%d) = %+v/%v, want the first compressed block", blocks[0].ID, got, ok)
	}
	if blocks[0].Entries[0].Logical != 1 || blocks[0].Entries[2].Physical == 0 {
		t.Fatalf("MappingBlocks()[0].Entries = %+v, want the packed mappings", blocks[0].Entries)
	}
	view := mustLookup(t, ledger, 5)
	if view.Physical != 5 || view.Digest == "" {
		t.Fatalf("Lookup(5) = %+v, want the fifth physical block", view)
	}
	if got := ledger.LastLookup(); got.Logical != 5 || got.Steps < 1 {
		t.Fatalf("LastLookup() = %+v, want the most recent lookup", got)
	}
	if got := ledger.LastCompact(); got.Packed != 3 || got.Blocks != 2 {
		t.Fatalf("LastCompact() = %+v, want the most recent pass", got)
	}
	if got := ledger.Stats(); got.Compactions != 2 || got.Packed != 6 || got.Lookups != 1 {
		t.Fatalf("Stats() = %+v, want two passes and one lookup", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRelocateRenumbersPhysicalBlocks(t *testing.T) {
	ledger := newLedger(t)
	mustWrite(t, ledger, 1, "one")
	mustWrite(t, ledger, 2, "two")
	mustWrite(t, ledger, 3, "three")
	report, err := ledger.DeleteMapping(2)
	if err != nil {
		t.Fatalf("DeleteMapping(2): %v", err)
	}
	if report.Logical != 2 || report.Physical != 2 || report.Refs != 0 || report.Mappings != 2 {
		t.Fatalf("DeleteMapping(2) = %+v, want the second block released", report)
	}
	if _, ok := ledger.PhysicalBlock(2); ok {
		t.Fatalf("PhysicalBlock(2) still exists, want the unreferenced block dropped")
	}
	ticket, err := ledger.BeginRelocate(4)
	if err != nil {
		t.Fatalf("BeginRelocate(4): %v", err)
	}
	if ticket.Blocks != 2 || !ticket.Pending {
		t.Fatalf("BeginRelocate(4) = %+v, want a two block plan", ticket)
	}
	if got := ledger.PendingRelocations(); len(got) != 1 || got[0].ID != ticket.ID {
		t.Fatalf("PendingRelocations() = %+v, want the open plan", got)
	}
	committed, err := ledger.CommitRelocate(ticket.ID)
	if err != nil {
		t.Fatalf("CommitRelocate(%d): %v", ticket.ID, err)
	}
	if committed.Blocks != 2 || committed.Mappings != 2 || committed.Remapped != 1 {
		t.Fatalf("CommitRelocate(%d) = %+v, want one block renumbered", ticket.ID, committed)
	}
	if got := ledger.LastRelocate(); got.Blocks != 2 || got.Remapped != 1 {
		t.Fatalf("LastRelocate() = %+v, want the committed plan", got)
	}
	if view := mustLookup(t, ledger, 3); view.Physical != 2 {
		t.Fatalf("Lookup(3) = %+v, want the renumbered block two", view)
	}
	if _, ok := ledger.PhysicalBlock(3); ok {
		t.Fatalf("PhysicalBlock(3) still exists, want the renumbering to move it")
	}
	if view, ok := ledger.PhysicalBlock(2); !ok || view.Refs != 1 {
		t.Fatalf("PhysicalBlock(2) = %+v/%v, want the renumbered block", view, ok)
	}
	if view := mustLookup(t, ledger, 1); view.Physical != 1 {
		t.Fatalf("Lookup(1) = %+v, want the first block unchanged", view)
	}
	if got := ledger.Summary(); got.Logical != 2 || got.Physical != 2 || got.Live != 2 {
		t.Fatalf("Summary() = %+v, want two mappings over two blocks", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestInventoryListsAndReceipts(t *testing.T) {
	ledger := newLedger(t)
	mustWrite(t, ledger, 1, "one")
	mustWrite(t, ledger, 2, "two")
	mustWrite(t, ledger, 3, "three")
	mustCompact(t, ledger, 2)
	if _, err := ledger.WarmCache(1); err != nil {
		t.Fatalf("WarmCache(1): %v", err)
	}
	ticket, err := ledger.BeginRelocate(2)
	if err != nil {
		t.Fatalf("BeginRelocate(2): %v", err)
	}
	wantLogical(t, "LogicalBlocks()", ledger.LogicalBlocks(), []uint64{1, 2, 3})
	blocks := ledger.PhysicalBlocks()
	if len(blocks) != 3 || blocks[0].Number != 1 || blocks[2].Number != 3 {
		t.Fatalf("PhysicalBlocks() = %+v, want three blocks in number order", blocks)
	}
	if got, ok := ledger.Ticket(ticket.ID); !ok || !got.Pending || got.Blocks != 3 {
		t.Fatalf("Ticket(%d) = %+v/%v, want the pending plan", ticket.ID, got, ok)
	}
	if got := ledger.Cache(); got.Blocks != 1 || got.Entries != 2 {
		t.Fatalf("Cache() = %+v, want one warmed block", got)
	}
	if got := ledger.LastDelete(); got.Logical != 0 {
		t.Fatalf("LastDelete() = %+v, want zero before any deletion", got)
	}
	summary := ledger.Summary()
	if summary.Logical != 3 || summary.Physical != 3 || summary.Live != 3 || summary.MappingBlocks != 1 || summary.Entries != 2 || summary.Cached != 1 {
		t.Fatalf("Summary() = %+v, want three mappings and one compressed block", summary)
	}
	stats := ledger.Stats()
	if stats.Writes != 3 || stats.Compactions != 1 || stats.Warms != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want three writes and one compaction", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectWriteBoundaries(t *testing.T) {
	ledger := newLedger(t)
	if _, err := ledger.WriteBlock(0, "zero"); !errors.Is(err, impl.ErrLogicalRange) {
		t.Fatalf("WriteBlock with logical zero = %v, want ErrLogicalRange", err)
	}
	if _, err := ledger.WriteBlock(65, "past"); !errors.Is(err, impl.ErrLogicalRange) {
		t.Fatalf("WriteBlock past the logical range = %v, want ErrLogicalRange", err)
	}
	if _, err := ledger.WriteBlock(1, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("WriteBlock with empty content = %v, want ErrArgument", err)
	}
	mustWrite(t, ledger, 1, "alpha")
	if _, err := ledger.WriteBlock(1, "beta"); !errors.Is(err, impl.ErrDuplicateLogical) {
		t.Fatalf("repeated WriteBlock = %v, want ErrDuplicateLogical", err)
	}
	if got, ok := ledger.LogicalBlock(1); !ok || got.Logical != 1 {
		t.Fatalf("LogicalBlock(1) = %+v/%v, want the accepted mapping", got, ok)
	}
	if got := ledger.PhysicalBlocks(); len(got) != 1 {
		t.Fatalf("PhysicalBlocks() = %+v, want the rejected writes to leave one block", got)
	}
	if got := ledger.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectLookupDeleteAndBatchArguments(t *testing.T) {
	ledger := newLedger(t)
	if _, err := ledger.Lookup(9); !errors.Is(err, impl.ErrUnknownLogical) {
		t.Fatalf("Lookup for an unmapped logical block = %v, want ErrUnknownLogical", err)
	}
	if _, err := ledger.DeleteMapping(9); !errors.Is(err, impl.ErrUnknownLogical) {
		t.Fatalf("DeleteMapping for an unmapped logical block = %v, want ErrUnknownLogical", err)
	}
	if _, err := ledger.CompactMapping(0); !errors.Is(err, impl.ErrCompactLimit) {
		t.Fatalf("CompactMapping with a zero limit = %v, want ErrCompactLimit", err)
	}
	if _, err := ledger.CompactMapping(4); !errors.Is(err, impl.ErrCompactLimit) {
		t.Fatalf("CompactMapping past the configured batch = %v, want ErrCompactLimit", err)
	}
	if _, err := ledger.WarmCache(0); !errors.Is(err, impl.ErrWarmLimit) {
		t.Fatalf("WarmCache with a zero limit = %v, want ErrWarmLimit", err)
	}
	if _, err := ledger.WarmCache(3); !errors.Is(err, impl.ErrWarmLimit) {
		t.Fatalf("WarmCache past the configured batch = %v, want ErrWarmLimit", err)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectRelocationTicketSequence(t *testing.T) {
	ledger := newLedger(t)
	mustWrite(t, ledger, 1, "one")
	mustWrite(t, ledger, 2, "two")
	mustWrite(t, ledger, 3, "three")
	if _, err := ledger.BeginRelocate(0); !errors.Is(err, impl.ErrRelocateLimit) {
		t.Fatalf("BeginRelocate with a zero limit = %v, want ErrRelocateLimit", err)
	}
	if _, err := ledger.BeginRelocate(5); !errors.Is(err, impl.ErrRelocateLimit) {
		t.Fatalf("BeginRelocate past the configured batch = %v, want ErrRelocateLimit", err)
	}
	first, err := ledger.BeginRelocate(3)
	if err != nil {
		t.Fatalf("BeginRelocate(3): %v", err)
	}
	if _, err := ledger.CommitRelocate(first.ID); err != nil {
		t.Fatalf("CommitRelocate(%d): %v", first.ID, err)
	}
	if _, err := ledger.CommitRelocate(first.ID); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated CommitRelocate = %v, want ErrTicketClosed", err)
	}
	second, err := ledger.BeginRelocate(3)
	if err != nil {
		t.Fatalf("BeginRelocate(3): %v", err)
	}
	if _, err := ledger.AbandonRelocate(second.ID); err != nil {
		t.Fatalf("AbandonRelocate(%d): %v", second.ID, err)
	}
	if _, err := ledger.CommitRelocate(second.ID); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("CommitRelocate after an abandon = %v, want ErrTicketClosed", err)
	}
	if _, err := ledger.AbandonRelocate(second.ID); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("repeated AbandonRelocate = %v, want ErrTicketClosed", err)
	}
	stale, err := ledger.BeginRelocate(3)
	if err != nil {
		t.Fatalf("BeginRelocate(3): %v", err)
	}
	mustWrite(t, ledger, 4, "four")
	if _, err := ledger.CommitRelocate(stale.ID); !errors.Is(err, impl.ErrStaleTicket) {
		t.Fatalf("CommitRelocate after a write = %v, want ErrStaleTicket", err)
	}
	if _, err := ledger.CommitRelocate(99); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("CommitRelocate for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	if _, err := ledger.AbandonRelocate(99); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("AbandonRelocate for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	if got := ledger.PendingRelocations(); len(got) != 1 || got[0].ID != stale.ID {
		t.Fatalf("PendingRelocations() = %+v, want only the stale plan", got)
	}
	if got := ledger.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestLogicalAndPhysicalQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxLogical:    4,
		MaxPhysical:   2,
		MaxTickets:    1,
		CompactBatch:  2,
		RelocateBatch: 2,
		WarmBatch:     1,
		MaxScan:       10,
	}
	ledger := impl.NewDedupMappingCompaction(cfg)
	mustWrite(t, ledger, 1, "one")
	mustWrite(t, ledger, 2, "two")
	if _, err := ledger.WriteBlock(3, "three"); !errors.Is(err, impl.ErrPhysicalLimit) {
		t.Fatalf("WriteBlock past the physical cap = %v, want ErrPhysicalLimit", err)
	}
	if _, err := ledger.WriteBlock(5, "five"); !errors.Is(err, impl.ErrLogicalRange) {
		t.Fatalf("WriteBlock past the logical range = %v, want ErrLogicalRange", err)
	}
	reused, err := ledger.WriteBlock(3, "one")
	if err != nil {
		t.Fatalf("WriteBlock(3, one): %v", err)
	}
	if !reused.Reused || reused.Physical != 1 {
		t.Fatalf("WriteBlock(3, one) = %+v, want the existing block reused", reused)
	}
	first, err := ledger.BeginRelocate(2)
	if err != nil {
		t.Fatalf("BeginRelocate(2): %v", err)
	}
	if _, err := ledger.BeginRelocate(2); !errors.Is(err, impl.ErrTicketLimit) {
		t.Fatalf("BeginRelocate past the ticket budget = %v, want ErrTicketLimit", err)
	}
	if _, err := ledger.CommitRelocate(first.ID); err != nil {
		t.Fatalf("CommitRelocate(%d): %v", first.ID, err)
	}
	wide := cfg
	wide.MaxLogical = 8
	wide.MaxPhysical = 4
	wide.MaxTickets = 2
	wide.CompactBatch = 3
	wide.RelocateBatch = 3
	wide.WarmBatch = 2
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustWrite(t, ledger, 4, "four")
	if got := ledger.Summary(); got.Logical != 4 || got.Physical != 3 {
		t.Fatalf("Summary() = %+v, want four mappings over three blocks", got)
	}
	if got := ledger.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompactionBatchAndLookupSteps(t *testing.T) {
	ledger := newLedger(t)
	for logical := uint64(1); logical <= 7; logical++ {
		mustWrite(t, ledger, logical, fmt.Sprintf("payload-%d", logical))
	}
	for pass := 0; pass < 3; pass++ {
		report := mustCompact(t, ledger, 2)
		if report.Packed != 2 || report.Blocks != pass+1 {
			t.Fatalf("CompactMapping(2) pass %d = %+v, want two entries per pass", pass, report)
		}
	}
	last := mustCompact(t, ledger, 2)
	if last.Packed != 1 || last.Created != 1 || last.Blocks != 4 {
		t.Fatalf("CompactMapping(2) = %+v, want the last entry packed", last)
	}
	revision := ledger.Generation()
	empty, err := ledger.CompactMapping(2)
	if err != nil {
		t.Fatalf("CompactMapping(2) with no mappings left: %v", err)
	}
	if empty.Packed != 0 || empty.Created != 0 {
		t.Fatalf("CompactMapping(2) with no mappings left = %+v, want no work", empty)
	}
	if got := ledger.Generation(); got != revision {
		t.Fatalf("Generation() = %d, want an empty pass to leave it at %d", got, revision)
	}
	blocks := ledger.MappingBlocks()
	if len(blocks) != 4 || len(blocks[0].Entries) != 2 || len(blocks[3].Entries) != 1 {
		t.Fatalf("MappingBlocks() = %+v, want four blocks over seven entries", blocks)
	}
	for logical := uint64(1); logical <= 7; logical++ {
		view := mustLookup(t, ledger, logical)
		if view.Physical == 0 || view.Physical != logical {
			t.Fatalf("Lookup(%d) = %+v, want the matching physical block", logical, view)
		}
	}
	if got := ledger.Stats(); got.Packed != 7 || got.Compactions != 4 || got.Lookups != 7 {
		t.Fatalf("Stats() = %+v, want seven packed entries and seven lookups", got)
	}
	if got := ledger.Summary(); got.Entries != 7 || got.MappingBlocks != 4 {
		t.Fatalf("Summary() = %+v, want seven entries in four blocks", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsMapping(t *testing.T) {
	source := newLedger(t)
	for logical := uint64(1); logical <= 5; logical++ {
		mustWrite(t, source, logical, "shared")
	}
	mustWrite(t, source, 6, "sixth")
	mustCompact(t, source, 3)
	mustCompact(t, source, 3)
	if _, err := source.WarmCache(1); err != nil {
		t.Fatalf("WarmCache(1): %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewDedupMappingCompaction(impl.Config{
		MaxLogical:    96,
		MaxPhysical:   20,
		MaxTickets:    5,
		CompactBatch:  4,
		RelocateBatch: 5,
		WarmBatch:     3,
		MaxScan:       24,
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
	wantLogical(t, "LogicalBlocks() after restore", fresh.LogicalBlocks(), []uint64{1, 2, 3, 4, 5, 6})
	blocks := fresh.MappingBlocks()
	if len(blocks) != 2 || len(blocks[0].Entries) != 3 || len(blocks[1].Entries) != 3 {
		t.Fatalf("MappingBlocks() after restore = %+v, want two blocks over three entries", blocks)
	}
	if got := fresh.Summary(); got.Logical != 6 || got.Physical != 2 || got.Entries != 6 || got.MappingBlocks != 2 {
		t.Fatalf("Summary() after restore = %+v, want six mappings over two blocks", got)
	}
	for logical := uint64(1); logical <= 5; logical++ {
		if view := mustLookup(t, fresh, logical); view.Physical != 1 {
			t.Fatalf("Lookup(%d) after restore = %+v, want the shared block one", logical, view)
		}
	}
	if view := mustLookup(t, fresh, 6); view.Physical != 2 {
		t.Fatalf("Lookup(6) after restore = %+v, want the second block", view)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	mustWrite(t, fresh, 7, "seventh")
	if report := mustCompact(t, fresh, 3); report.Packed != 1 {
		t.Fatalf("CompactMapping(3) after restore = %+v, want the new mapping packed", report)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedSnapshots(t *testing.T) {
	ledger := newLedger(t)
	mustWrite(t, ledger, 1, "one")
	mustWrite(t, ledger, 2, "two")
	mustCompact(t, ledger, 2)
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	before, _ := ledger.LogicalBlock(1)
	revision := ledger.Generation()
	for index, payload := range [][]byte{nil, []byte("not-a-mapping-snapshot"), data[:len(data)/2]} {
		if err := ledger.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", index, len(payload), err)
		}
		after, ok := ledger.LogicalBlock(1)
		if !ok || after != before {
			t.Fatalf("LogicalBlock(1) after rejected payload %d = %+v/%v, want it unchanged", index, after, ok)
		}
		if got := ledger.Generation(); got != revision {
			t.Fatalf("Generation() after rejected payload %d = %d, want %d", index, got, revision)
		}
	}
	if got := ledger.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if got := ledger.MappingBlocks(); len(got) != 1 {
		t.Fatalf("MappingBlocks() after rejected payloads = %+v, want the packed block", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelWritesOnDistinctLogicalBlocks(t *testing.T) {
	ledger := impl.NewDedupMappingCompaction(impl.Config{
		MaxLogical:    64,
		MaxPhysical:   20,
		MaxTickets:    4,
		CompactBatch:  4,
		RelocateBatch: 4,
		WarmBatch:     2,
		MaxScan:       16,
	})
	var wg sync.WaitGroup
	failures := make(chan error, 4)
	for worker := 0; worker < 4; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			base := uint64(worker * 2)
			for offset := uint64(1); offset <= 2; offset++ {
				logical := base + offset
				if _, err := ledger.WriteBlock(logical, fmt.Sprintf("payload-%d-%d", worker, offset)); err != nil {
					failures <- err
					return
				}
				view, err := ledger.Lookup(logical)
				if err != nil {
					failures <- err
					return
				}
				if view.Physical == 0 {
					failures <- errors.New("lookup returned no physical block")
					return
				}
			}
		}(worker)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel write: %v", err)
	}
	if got := len(ledger.LogicalBlocks()); got != 8 {
		t.Fatalf("len(LogicalBlocks()) = %d, want 8", got)
	}
	if got := len(ledger.PhysicalBlocks()); got != 8 {
		t.Fatalf("len(PhysicalBlocks()) = %d, want 8", got)
	}
	if got := ledger.Generation(); got != 8 {
		t.Fatalf("Generation() = %d, want 8 accepted writes", got)
	}
	report := mustCompact(t, ledger, 4)
	if report.Packed != 4 || report.Blocks != 1 {
		t.Fatalf("CompactMapping(4) = %+v, want the first four mappings packed", report)
	}
	report = mustCompact(t, ledger, 4)
	if report.Packed != 4 || report.Blocks != 2 {
		t.Fatalf("CompactMapping(4) = %+v, want the remaining mappings packed", report)
	}
	for logical := uint64(1); logical <= 8; logical++ {
		mustLookup(t, ledger, logical)
	}
	if got := ledger.Stats().Rejected; got != 0 {
		t.Fatalf("Stats().Rejected = %d, want 0", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
