package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-nonce-ledger-wide"
)

func ledgerTestConfig(span, retain, maxLive, genSpan, batch int) impl.Config {
	return impl.Config{
		EpochSpan:      span,
		RetainEpochs:   retain,
		MaxLive:        maxLive,
		GenerationSpan: genSpan,
		CompactBatch:   batch,
	}
}

func ledgerNonce(i int) string {
	return fmt.Sprintf("%016x", i)
}

func mustAcceptNonce(t *testing.T, ledger *impl.NonceEpochLedger, nonce string) impl.Acceptance {
	t.Helper()
	acceptance, err := ledger.Accept(nonce)
	if err != nil {
		t.Fatalf("Accept(%q) failed: %v", nonce, err)
	}
	return acceptance
}

func TestConstructorNormalizesZeroLedgerConfig(t *testing.T) {
	ledger := impl.NewNonceEpochLedger(impl.Config{})
	want := impl.Config{
		EpochSpan:      1024,
		RetainEpochs:   16,
		MaxLive:        1000000,
		GenerationSpan: 8,
		CompactBatch:   4096,
	}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1 for a fresh ledger", got)
	}
	if err := ledger.Configure(ledgerTestConfig(4, 4, 16, 8, 4)); err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
}

func TestConfigureRejectsZeroEpochSpan(t *testing.T) {
	ledger := impl.NewNonceEpochLedger(ledgerTestConfig(4, 4, 16, 8, 4))
	bad := ledgerTestConfig(0, 4, 16, 8, 4)
	if err := ledger.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero span) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestConfigureRejectsCeilingBelowLiveUsage(t *testing.T) {
	ledger := impl.NewNonceEpochLedger(ledgerTestConfig(2, 4, 8, 4, 4))
	for i := 1; i <= 4; i++ {
		mustAcceptNonce(t, ledger, ledgerNonce(i))
	}
	if err := ledger.Configure(ledgerTestConfig(2, 4, 3, 4, 4)); !errors.Is(err, impl.ErrBudgetBelowUsage) {
		t.Fatalf("Configure(ceiling below usage) = %v, want %v", err, impl.ErrBudgetBelowUsage)
	}
}

func TestAcceptFirstNonceAssignsSequenceAndEpoch(t *testing.T) {
	ledger := impl.NewNonceEpochLedger(ledgerTestConfig(4, 4, 16, 8, 4))
	nonce := ledgerNonce(1)
	acceptance := mustAcceptNonce(t, ledger, nonce)

	if acceptance.Nonce != nonce || acceptance.Epoch != 1 || acceptance.Sequence != 1 || acceptance.Generation != 1 {
		t.Fatalf("acceptance = %+v, want nonce %q in epoch 1, sequence 1, generation 1", acceptance, nonce)
	}
	if acceptance.Sealed || acceptance.Retired != 0 {
		t.Fatalf("acceptance = %+v, want an open epoch and no retirement", acceptance)
	}

	record, err := ledger.Resolve(nonce)
	if err != nil {
		t.Fatalf("Resolve() failed: %v", err)
	}
	if record != acceptance.Record {
		t.Fatalf("Resolve() = %+v, want %+v", record, acceptance.Record)
	}
	check, err := ledger.Check(nonce)
	if err != nil || !check.Accepted || check.Epoch != 1 || check.Sequence != 1 || check.Generation != 1 {
		t.Fatalf("Check() = %+v/%v, want the accepted record", check, err)
	}

	stats := ledger.Stats()
	if stats.Accepted != 1 || stats.Live != 1 || stats.Epochs != 1 || stats.Generation != 1 {
		t.Fatalf("stats = %+v, want one accepted nonce in one open epoch", stats)
	}
}

func TestAcceptSealsEpochAtSpan(t *testing.T) {
	ledger := impl.NewNonceEpochLedger(ledgerTestConfig(3, 4, 12, 8, 4))
	for i := 1; i <= 2; i++ {
		if acceptance := mustAcceptNonce(t, ledger, ledgerNonce(i)); acceptance.Sealed {
			t.Fatalf("acceptance %d = %+v, want the epoch still open", i, acceptance)
		}
	}
	third := mustAcceptNonce(t, ledger, ledgerNonce(3))
	if !third.Sealed || third.Retired != 0 || third.Epoch != 1 || third.Sequence != 3 {
		t.Fatalf("third acceptance = %+v, want epoch 1 sealed at sequence 3", third)
	}
	if _, err := ledger.OpenEpoch(); !errors.Is(err, impl.ErrEpochEmpty) {
		t.Fatalf("OpenEpoch() = %v, want %v after the seal", err, impl.ErrEpochEmpty)
	}

	stamp, err := ledger.EpochReport(1)
	if err != nil {
		t.Fatalf("EpochReport(1) failed: %v", err)
	}
	if stamp.Epoch != 1 || stamp.Generation != 1 || stamp.Entries != 3 || stamp.FirstSeq != 1 || stamp.LastSeq != 3 || !stamp.Sealed {
		t.Fatalf("epoch stamp = %+v, want a sealed epoch of three entries", stamp)
	}

	fourth := mustAcceptNonce(t, ledger, ledgerNonce(4))
	if fourth.Epoch != 2 || fourth.Sequence != 4 || fourth.Generation != 1 || fourth.Sealed {
		t.Fatalf("fourth acceptance = %+v, want a fresh epoch 2", fourth)
	}
	open, err := ledger.OpenEpoch()
	if err != nil || open.Epoch != 2 || open.Entries != 1 || open.FirstSeq != 4 || open.LastSeq != 4 || open.Sealed {
		t.Fatalf("OpenEpoch() = %+v/%v, want epoch 2 with one entry", open, err)
	}
	if count := ledger.EpochCount(); count != 2 {
		t.Fatalf("EpochCount() = %d, want one sealed and one open epoch", count)
	}
	stats := ledger.Stats()
	if stats.Accepted != 4 || stats.Sealed != 1 || stats.Live != 4 {
		t.Fatalf("stats = %+v, want four acceptances and one sealed epoch", stats)
	}
}

func TestAcceptAdvancesGenerationAfterGenerationSpan(t *testing.T) {
	ledger := impl.NewNonceEpochLedger(ledgerTestConfig(2, 4, 8, 2, 4))
	for i := 1; i <= 4; i++ {
		mustAcceptNonce(t, ledger, ledgerNonce(i))
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2 after two sealed epochs", got)
	}

	first, err := ledger.GenerationReport(1)
	if err != nil {
		t.Fatalf("GenerationReport(1) failed: %v", err)
	}
	if first.Generation != 1 || first.FirstEpoch != 1 || first.LastEpoch != 2 || first.Epochs != 2 || first.Sealed != 2 || first.Live != 4 || first.Current {
		t.Fatalf("generation 1 stamp = %+v, want two sealed epochs and four live nonces", first)
	}

	fifth := mustAcceptNonce(t, ledger, ledgerNonce(5))
	if fifth.Epoch != 3 || fifth.Sequence != 5 || fifth.Generation != 2 {
		t.Fatalf("fifth acceptance = %+v, want epoch 3 in generation 2", fifth)
	}
	second, err := ledger.GenerationReport(2)
	if err != nil {
		t.Fatalf("GenerationReport(2) failed: %v", err)
	}
	if second.Generation != 2 || second.FirstEpoch != 3 || second.LastEpoch != 3 || second.Epochs != 1 || second.Sealed != 0 || second.Live != 1 || !second.Current {
		t.Fatalf("generation 2 stamp = %+v, want one open epoch", second)
	}
	stats := ledger.Stats()
	if stats.Accepted != 5 || stats.Sealed != 2 || stats.Live != 5 {
		t.Fatalf("stats = %+v, want five acceptances and two sealed epochs", stats)
	}
}

func TestResolveAndCheckReportSearchableState(t *testing.T) {
	ledger := impl.NewNonceEpochLedger(ledgerTestConfig(4, 4, 16, 8, 4))
	nonce := ledgerNonce(1)
	mustAcceptNonce(t, ledger, nonce)

	record, err := ledger.Resolve(nonce)
	if err != nil || record.Nonce != nonce || record.Epoch != 1 || record.Sequence != 1 || record.Generation != 1 {
		t.Fatalf("Resolve() = %+v/%v, want the accepted record", record, err)
	}
	if _, err := ledger.Resolve(ledgerNonce(2)); !errors.Is(err, impl.ErrNonceUnknown) {
		t.Fatalf("Resolve(unknown) = %v, want %v", err, impl.ErrNonceUnknown)
	}

	check, err := ledger.Check(ledgerNonce(2))
	if err != nil {
		t.Fatalf("Check(unknown) failed: %v", err)
	}
	if check.Accepted || check.Epoch != 0 || check.Sequence != 0 || check.Generation != 0 {
		t.Fatalf("Check(unknown) = %+v, want an unaccepted zero record", check)
	}
	if _, err := ledger.EpochReport(9); !errors.Is(err, impl.ErrEpochUnknown) {
		t.Fatalf("EpochReport(9) = %v, want %v", err, impl.ErrEpochUnknown)
	}
	if _, err := ledger.GenerationReport(9); !errors.Is(err, impl.ErrGenerationUnknown) {
		t.Fatalf("GenerationReport(9) = %v, want %v", err, impl.ErrGenerationUnknown)
	}

	stats := ledger.Stats()
	if stats.Lookups != 4 || stats.Accepted != 1 || stats.Live != 1 {
		t.Fatalf("stats = %+v, want one lookup per valid accept, resolve and check", stats)
	}
}

func TestRotateGenerationSealsOpenEpoch(t *testing.T) {
	ledger := impl.NewNonceEpochLedger(ledgerTestConfig(4, 4, 16, 8, 4))
	mustAcceptNonce(t, ledger, ledgerNonce(1))
	mustAcceptNonce(t, ledger, ledgerNonce(2))

	stamp, err := ledger.RotateGeneration()
	if err != nil {
		t.Fatalf("RotateGeneration() failed: %v", err)
	}
	if stamp.Generation != 2 || stamp.Epochs != 0 || stamp.Live != 0 || stamp.Current != true {
		t.Fatalf("rotation stamp = %+v, want an empty current generation 2", stamp)
	}

	sealed, err := ledger.EpochReport(1)
	if err != nil {
		t.Fatalf("EpochReport(1) failed: %v", err)
	}
	if !sealed.Sealed || sealed.Entries != 2 || sealed.FirstSeq != 1 || sealed.LastSeq != 2 || sealed.Generation != 1 {
		t.Fatalf("rotated epoch = %+v, want the open epoch sealed in place", sealed)
	}

	third := mustAcceptNonce(t, ledger, ledgerNonce(3))
	if third.Epoch != 2 || third.Sequence != 3 || third.Generation != 2 {
		t.Fatalf("acceptance after rotation = %+v, want epoch 2 in generation 2", third)
	}
	if count := ledger.EpochCount(); count != 2 {
		t.Fatalf("EpochCount() = %d, want one sealed and one open epoch", count)
	}
}

func TestRetireEpochDropsNoncesAndRejectsOpenEpoch(t *testing.T) {
	ledger := impl.NewNonceEpochLedger(ledgerTestConfig(2, 4, 8, 4, 4))
	for i := 1; i <= 4; i++ {
		mustAcceptNonce(t, ledger, ledgerNonce(i))
	}

	retired, err := ledger.RetireEpoch(1)
	if err != nil || retired != 2 {
		t.Fatalf("RetireEpoch(1) = %d/%v, want two retired nonces", retired, err)
	}
	if _, err := ledger.Resolve(ledgerNonce(1)); !errors.Is(err, impl.ErrNonceUnknown) {
		t.Fatalf("Resolve(retired) = %v, want %v", err, impl.ErrNonceUnknown)
	}
	if _, err := ledger.EpochReport(1); !errors.Is(err, impl.ErrEpochUnknown) {
		t.Fatalf("EpochReport(retired) = %v, want %v", err, impl.ErrEpochUnknown)
	}
	if _, err := ledger.RetireEpoch(1); !errors.Is(err, impl.ErrEpochUnknown) {
		t.Fatalf("RetireEpoch(retired) = %v, want %v", err, impl.ErrEpochUnknown)
	}

	mustAcceptNonce(t, ledger, ledgerNonce(5))
	if _, err := ledger.RetireEpoch(3); !errors.Is(err, impl.ErrEpochOpen) {
		t.Fatalf("RetireEpoch(open) = %v, want %v", err, impl.ErrEpochOpen)
	}
	recent, err := ledger.RecentEpochs(4)
	if err != nil {
		t.Fatalf("RecentEpochs() failed: %v", err)
	}
	if len(recent) != 2 || recent[0].Epoch != 3 || recent[0].Sealed || recent[1].Epoch != 2 || !recent[1].Sealed {
		t.Fatalf("RecentEpochs() = %+v, want the open epoch 3 then sealed epoch 2", recent)
	}

	generation, err := ledger.GenerationReport(1)
	if err != nil || generation.Epochs != 2 || generation.Sealed != 1 || generation.Live != 3 || generation.FirstEpoch != 2 || generation.LastEpoch != 3 {
		t.Fatalf("GenerationReport(1) = %+v/%v, want epochs 2 and 3 left", generation, err)
	}
	stats := ledger.Stats()
	if stats.Retired != 2 || stats.Live != 3 || stats.Accepted != 5 || stats.Sealed != 2 {
		t.Fatalf("stats = %+v, want two retired nonces and three searchable", stats)
	}
}

func TestAcceptRejectsMalformedNonce(t *testing.T) {
	ledger := impl.NewNonceEpochLedger(ledgerTestConfig(4, 4, 16, 8, 4))
	cases := []string{
		"",
		"abc",
		strings.Repeat("A", 16),
		strings.Repeat("g", 16),
		strings.Repeat("a", impl.MaxNonceLength+1),
	}
	for _, nonce := range cases {
		if _, err := ledger.Accept(nonce); !errors.Is(err, impl.ErrInvalidNonce) {
			t.Fatalf("Accept(%q) = %v, want %v", nonce, err, impl.ErrInvalidNonce)
		}
	}
	if _, err := ledger.Check(strings.Repeat("Z", 16)); !errors.Is(err, impl.ErrInvalidNonce) {
		t.Fatalf("Check(invalid) = %v, want %v", err, impl.ErrInvalidNonce)
	}
	stats := ledger.Stats()
	if stats.Invalid != uint64(len(cases)+1) || stats.Accepted != 0 || stats.Lookups != 0 || stats.Live != 0 {
		t.Fatalf("stats = %+v, want rejected nonces only and no searchable lookup", stats)
	}
}

func TestAcceptRejectsReusedNonce(t *testing.T) {
	ledger := impl.NewNonceEpochLedger(ledgerTestConfig(4, 4, 16, 8, 4))
	nonce := ledgerNonce(7)
	first := mustAcceptNonce(t, ledger, nonce)

	if _, err := ledger.Accept(nonce); !errors.Is(err, impl.ErrNonceReused) {
		t.Fatalf("Accept(reused) = %v, want %v", err, impl.ErrNonceReused)
	}
	record, err := ledger.Resolve(nonce)
	if err != nil || record != first.Record {
		t.Fatalf("Resolve() after reuse = %+v/%v, want the first record", record, err)
	}
	stats := ledger.Stats()
	if stats.Accepted != 1 || stats.Reused != 1 || stats.Lookups != 3 || stats.Live != 1 {
		t.Fatalf("stats = %+v, want one acceptance, one reuse, and one lookup for each valid Accept/Resolve attempt", stats)
	}
}

func TestRetentionRetiresOldestEpoch(t *testing.T) {
	ledger := impl.NewNonceEpochLedger(ledgerTestConfig(3, 2, 9, 8, 4))
	var last impl.Acceptance
	for i := 1; i <= 9; i++ {
		last = mustAcceptNonce(t, ledger, ledgerNonce(i))
	}
	if !last.Sealed || last.Retired != 3 || last.Epoch != 3 || last.Sequence != 9 {
		t.Fatalf("ninth acceptance = %+v, want epoch 3 sealed with three retired nonces", last)
	}
	if _, err := ledger.EpochReport(1); !errors.Is(err, impl.ErrEpochUnknown) {
		t.Fatalf("EpochReport(1) = %v, want the oldest epoch retired", err)
	}
	if count := ledger.LiveCount(); count != 6 {
		t.Fatalf("LiveCount() = %d, want six searchable nonces", count)
	}
	if count := ledger.EpochCount(); count != 2 {
		t.Fatalf("EpochCount() = %d, want the two newest sealed epochs", count)
	}
	recent, err := ledger.RecentEpochs(5)
	if err != nil {
		t.Fatalf("RecentEpochs() failed: %v", err)
	}
	if len(recent) != 2 || recent[0].Epoch != 3 || recent[1].Epoch != 2 {
		t.Fatalf("RecentEpochs() = %+v, want epochs 3 and 2 newest first", recent)
	}
	stats := ledger.Stats()
	if stats.Accepted != 9 || stats.Sealed != 3 || stats.Retired != 3 || stats.Live != 6 {
		t.Fatalf("stats = %+v, want nine acceptances, three seals and three retirements", stats)
	}
}

func TestAcceptBatchEnforcesLiveCeiling(t *testing.T) {
	ledger := impl.NewNonceEpochLedger(ledgerTestConfig(2, 2, 4, 4, 4))
	nonces := make([]string, 0, 6)
	for i := 1; i <= 6; i++ {
		nonces = append(nonces, ledgerNonce(i))
	}
	batch, err := ledger.AcceptBatch(nonces)
	if err != nil {
		t.Fatalf("AcceptBatch() failed: %v", err)
	}
	if batch.Applied != 6 || batch.Sealed != 3 || batch.Retired != 2 || batch.Generation != 1 {
		t.Fatalf("batch = %+v, want six applied, three seals, two retired in generation 1", batch)
	}
	if count := ledger.LiveCount(); count != 4 {
		t.Fatalf("LiveCount() = %d, want four searchable nonces", count)
	}
	for i := 1; i <= 2; i++ {
		if _, err := ledger.Resolve(ledgerNonce(i)); !errors.Is(err, impl.ErrNonceUnknown) {
			t.Fatalf("Resolve(%q) = %v, want a retired nonce", ledgerNonce(i), err)
		}
	}
	for i := 3; i <= 6; i++ {
		if record, err := ledger.Resolve(ledgerNonce(i)); err != nil || record.Sequence != uint64(i) {
			t.Fatalf("Resolve(%q) = %+v/%v, want sequence %d", ledgerNonce(i), record, err, i)
		}
	}
	stats := ledger.Stats()
	if stats.Accepted != 6 || stats.Sealed != 3 || stats.Retired != 2 || stats.Live != 4 {
		t.Fatalf("stats = %+v, want six acceptances, three seals and two retirements", stats)
	}
}

func TestSnapshotRestorePreservesLedger(t *testing.T) {
	ledger := impl.NewNonceEpochLedger(ledgerTestConfig(2, 3, 6, 2, 4))
	for i := 1; i <= 4; i++ {
		mustAcceptNonce(t, ledger, ledgerNonce(i))
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() before snapshot = %d, want 2", got)
	}

	snapshot, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}

	mustAcceptNonce(t, ledger, ledgerNonce(5))
	mustAcceptNonce(t, ledger, ledgerNonce(6))
	rotated, err := ledger.RotateGeneration()
	if err != nil || rotated.Generation != 3 {
		t.Fatalf("RotateGeneration() = %+v/%v, want generation 3", rotated, err)
	}

	if err := ledger.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() after restore = %d, want the snapshot generation 2", got)
	}
	if count := ledger.LiveCount(); count != 4 {
		t.Fatalf("LiveCount() after restore = %d, want 4", count)
	}
	if count := ledger.EpochCount(); count != 2 {
		t.Fatalf("EpochCount() after restore = %d, want two sealed epochs", count)
	}
	for i := 1; i <= 4; i++ {
		if record, err := ledger.Resolve(ledgerNonce(i)); err != nil || record.Sequence != uint64(i) || record.Epoch != uint64((i+1)/2) {
			t.Fatalf("Resolve(%q) = %+v/%v, want sequence %d in epoch %d", ledgerNonce(i), record, err, i, (i+1)/2)
		}
	}
	for i := 5; i <= 6; i++ {
		if _, err := ledger.Resolve(ledgerNonce(i)); !errors.Is(err, impl.ErrNonceUnknown) {
			t.Fatalf("Resolve(%q) after restore = %v, want an unknown nonce", ledgerNonce(i), err)
		}
	}
	if _, err := ledger.EpochReport(3); !errors.Is(err, impl.ErrEpochUnknown) {
		t.Fatalf("EpochReport(3) after restore = %v, want the post-snapshot epoch gone", err)
	}
	if _, err := ledger.GenerationReport(3); !errors.Is(err, impl.ErrGenerationUnknown) {
		t.Fatalf("GenerationReport(3) after restore = %v, want the post-snapshot generation gone", err)
	}

	seventh := mustAcceptNonce(t, ledger, ledgerNonce(7))
	if seventh.Epoch != 3 || seventh.Sequence != 5 || seventh.Generation != 2 || seventh.Sealed {
		t.Fatalf("acceptance after restore = %+v, want epoch 3, sequence 5, generation 2", seventh)
	}
	stats := ledger.Stats()
	if stats.Accepted != 5 || stats.Restores != 1 || stats.Live != 5 || stats.Epochs != 3 || stats.Generation != 2 {
		t.Fatalf("stats = %+v, want the restored ledger continued by one acceptance", stats)
	}

	if err := ledger.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if record, err := ledger.Resolve(ledgerNonce(7)); err != nil || record.Sequence != 5 {
		t.Fatalf("Resolve() after broken restore = %+v/%v, want the previous state kept", record, err)
	}
}

func TestConcurrentDistinctNoncesAcceptedOnce(t *testing.T) {
	ledger := impl.NewNonceEpochLedger(ledgerTestConfig(4, 16, 64, 16, 8))

	const workers = 32
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := ledger.Accept(ledgerNonce(i + 1)); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	if failed := len(errs); failed != 0 {
		t.Fatalf("%d concurrent acceptances failed: %v", failed, <-errs)
	}

	stats := ledger.Stats()
	if stats.Accepted != workers || stats.Live != workers || stats.Epochs != workers/4 || stats.Generation != 1 || stats.Lookups != workers {
		t.Fatalf("stats = %+v, want %d unique acceptances in eight epochs", stats, workers)
	}

	sequences := make(map[uint64]struct{}, workers)
	for i := 1; i <= workers; i++ {
		record, err := ledger.Resolve(ledgerNonce(i))
		if err != nil {
			t.Fatalf("Resolve(%q) failed: %v", ledgerNonce(i), err)
		}
		if record.Nonce != ledgerNonce(i) || record.Generation != 1 || record.Epoch < 1 || record.Epoch > workers/4 {
			t.Fatalf("record = %+v, want the original nonce in generation 1", record)
		}
		sequences[record.Sequence] = struct{}{}
	}
	if len(sequences) != workers {
		t.Fatalf("distinct sequences = %d, want %d", len(sequences), workers)
	}
	if _, ok := sequences[workers]; !ok {
		t.Fatalf("sequences = %v, want the contiguous range 1..%d", sequences, workers)
	}
}
