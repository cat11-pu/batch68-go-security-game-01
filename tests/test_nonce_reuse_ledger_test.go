package task

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-nonce-reuse-ledger"
)

func mustAcceptNonce(t *testing.T, l *impl.NonceReuseLedger, nonce string) impl.NonceReceipt {
	t.Helper()
	receipt, err := l.AcceptNonce(nonce)
	if err != nil {
		t.Fatalf("AcceptNonce(%q) failed: %v", nonce, err)
	}
	return receipt
}

func mustSnapshotLedger(t *testing.T, l *impl.NonceReuseLedger) []byte {
	t.Helper()
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	return data
}

func TestDefaultLedgerBounds(t *testing.T) {
	l := impl.NewNonceReuseLedger(impl.LedgerConfig{})
	cfg := l.Config()
	if cfg.EpochSpan != 512 || cfg.RetainEpochs != 16 {
		t.Fatalf("Config() = %+v, want epoch span 512 and 16 retained epochs", cfg)
	}
	if got := l.Capacity(); got != 8192 {
		t.Fatalf("Capacity() = %d, want 8192", got)
	}
	if l.Generation() != 0 || l.SeenCount() != 0 {
		t.Fatalf("fresh ledger = generation %d seen %d, want 0/0", l.Generation(), l.SeenCount())
	}
	if _, err := l.SealEpoch(); !errors.Is(err, impl.ErrEpochEmpty) {
		t.Fatalf("SealEpoch() on empty ledger error = %v, want ErrEpochEmpty", err)
	}
}

func TestLedgerConfigClipsOutOfRange(t *testing.T) {
	wide := impl.NewNonceReuseLedger(impl.LedgerConfig{EpochSpan: 99999, RetainEpochs: -4})
	cfg := wide.Config()
	if cfg.EpochSpan != 2048 || cfg.RetainEpochs != 16 {
		t.Fatalf("clipped config = %+v, want epoch span 2048 and 16 retained epochs", cfg)
	}
	if got := wide.Capacity(); got != 8192 {
		t.Fatalf("Capacity() = %d, want 8192", got)
	}
	narrow := impl.NewNonceReuseLedger(impl.LedgerConfig{EpochSpan: 1, RetainEpochs: 100})
	narrowCfg := narrow.Config()
	if narrowCfg.EpochSpan != 1 || narrowCfg.RetainEpochs != 32 {
		t.Fatalf("narrow config = %+v, want epoch span 1 and 32 retained epochs", narrowCfg)
	}
	if got := narrow.Capacity(); got != 32 {
		t.Fatalf("narrow Capacity() = %d, want 32", got)
	}
	if _, err := narrow.AcceptNonce("0123456789abcdef"); err != nil {
		t.Fatalf("AcceptNonce() failed: %v", err)
	}
}

func TestCapacityScalesWithEpochPlan(t *testing.T) {
	l := impl.NewNonceReuseLedger(impl.LedgerConfig{EpochSpan: 256, RetainEpochs: 8})
	if got := l.Capacity(); got != 2048 {
		t.Fatalf("Capacity() = %d, want 2048", got)
	}
	stats := l.Stats()
	if stats.Capacity != 2048 || stats.Seen != 0 || stats.Generation != 0 {
		t.Fatalf("Stats() = %+v, want capacity 2048 with an empty generation zero ledger", stats)
	}
	receipt, err := l.AcceptNonce("0011223344556677")
	if err != nil {
		t.Fatalf("AcceptNonce() failed: %v", err)
	}
	if receipt.Record.Epoch != 0 || receipt.Record.Sequence != 1 || receipt.Sealed || receipt.Retired != 0 {
		t.Fatalf("receipt = %+v, want epoch 0 sequence 1 with no seal and no retirement", receipt)
	}
}

func TestAcceptNonceRecordsEpochAndSequence(t *testing.T) {
	l := impl.NewNonceReuseLedger(impl.LedgerConfig{EpochSpan: 256, RetainEpochs: 8})
	nonces := []string{"0011223344556677", "8899aabbccddeeff", "0123456789abcdef"}
	for i, nonce := range nonces {
		receipt := mustAcceptNonce(t, l, nonce)
		if receipt.Record.Nonce != nonce || receipt.Record.Epoch != 0 || receipt.Record.Sequence != uint64(i+1) {
			t.Fatalf("receipt %d = %+v, want nonce %q in epoch 0 with sequence %d", i, receipt, nonce, i+1)
		}
		if receipt.Sealed || receipt.Retired != 0 {
			t.Fatalf("receipt %d = %+v, want no seal and no retirement", i, receipt)
		}
	}
	if got := l.SeenCount(); got != 3 {
		t.Fatalf("SeenCount() = %d, want 3", got)
	}
	stats := l.Stats()
	if stats.Accepted != 3 || stats.Reused != 0 || stats.Invalid != 0 || stats.Lookups != 3 || stats.Seen != 3 || stats.Generation != 0 {
		t.Fatalf("Stats() = %+v, want three accepted nonces and three lookups in generation zero", stats)
	}
	for i, nonce := range nonces {
		record, err := l.ResolveNonce(nonce)
		if err != nil {
			t.Fatalf("ResolveNonce(%q) failed: %v", nonce, err)
		}
		want := impl.NonceRecord{Nonce: nonce, Epoch: 0, Sequence: uint64(i + 1)}
		if record != want {
			t.Fatalf("ResolveNonce(%q) = %+v, want %+v", nonce, record, want)
		}
	}
}

func TestAcceptNonceSealsEpochAtSpan(t *testing.T) {
	l := impl.NewNonceReuseLedger(impl.LedgerConfig{EpochSpan: 2, RetainEpochs: 4})
	first := mustAcceptNonce(t, l, "aaaaaaaaaaaaaaaa")
	if first.Record.Sequence != 1 || first.Sealed {
		t.Fatalf("first receipt = %+v, want sequence 1 without a seal", first)
	}
	second := mustAcceptNonce(t, l, "bbbbbbbbbbbbbbbb")
	if second.Record.Sequence != 2 || !second.Sealed {
		t.Fatalf("second receipt = %+v, want sequence 2 that seals the epoch", second)
	}
	if got := l.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	stamp, err := l.EpochReport(0)
	if err != nil {
		t.Fatalf("EpochReport(0) failed: %v", err)
	}
	wantStamp := impl.EpochStamp{Epoch: 0, Entries: 2, FirstSeq: 1, LastSeq: 2, Sealed: true}
	if stamp != wantStamp {
		t.Fatalf("EpochReport(0) = %+v, want %+v", stamp, wantStamp)
	}
	third := mustAcceptNonce(t, l, "cccccccccccccccc")
	if third.Record.Epoch != 1 || third.Record.Sequence != 3 || third.Sealed {
		t.Fatalf("third receipt = %+v, want epoch 1 sequence 3 without a seal", third)
	}
	wantEpochs := []impl.EpochStamp{
		{Epoch: 1, Entries: 1, FirstSeq: 3, LastSeq: 3, Sealed: false},
		{Epoch: 0, Entries: 2, FirstSeq: 1, LastSeq: 2, Sealed: true},
	}
	if got := l.RecentEpochs(); !reflect.DeepEqual(got, wantEpochs) {
		t.Fatalf("RecentEpochs() = %+v, want %+v", got, wantEpochs)
	}
	if got := l.Stats().Sealed; got != 1 {
		t.Fatalf("Stats().Sealed = %d, want 1", got)
	}
}

func TestResolveNonceAcrossSealedEpoch(t *testing.T) {
	l := impl.NewNonceReuseLedger(impl.LedgerConfig{EpochSpan: 2, RetainEpochs: 4})
	mustAcceptNonce(t, l, "1111111111111111")
	mustAcceptNonce(t, l, "2222222222222222")
	mustAcceptNonce(t, l, "3333333333333333")
	record, err := l.ResolveNonce("1111111111111111")
	if err != nil {
		t.Fatalf("ResolveNonce() of sealed epoch nonce failed: %v", err)
	}
	want := impl.NonceRecord{Nonce: "1111111111111111", Epoch: 0, Sequence: 1}
	if record != want {
		t.Fatalf("ResolveNonce() = %+v, want %+v", record, want)
	}
	open, err := l.ResolveNonce("3333333333333333")
	if err != nil {
		t.Fatalf("ResolveNonce() of open epoch nonce failed: %v", err)
	}
	wantOpen := impl.NonceRecord{Nonce: "3333333333333333", Epoch: 1, Sequence: 3}
	if open != wantOpen {
		t.Fatalf("ResolveNonce() = %+v, want %+v", open, wantOpen)
	}
	if got := l.SeenCount(); got != 3 {
		t.Fatalf("SeenCount() = %d, want 3", got)
	}
	if _, err := l.ResolveNonce("ffffffffffffffff"); !errors.Is(err, impl.ErrNonceUnknown) {
		t.Fatalf("ResolveNonce() of unknown nonce error = %v, want ErrNonceUnknown", err)
	}
	if got := l.Stats().Reused; got != 0 {
		t.Fatalf("Stats().Reused = %d, want 0", got)
	}
}

func TestSealEpochAdvancesGeneration(t *testing.T) {
	l := impl.NewNonceReuseLedger(impl.LedgerConfig{})
	mustAcceptNonce(t, l, "abcdefabcdefabcd")
	stamp, err := l.SealEpoch()
	if err != nil {
		t.Fatalf("SealEpoch() failed: %v", err)
	}
	want := impl.EpochStamp{Epoch: 0, Entries: 1, FirstSeq: 1, LastSeq: 1, Sealed: true}
	if stamp != want {
		t.Fatalf("SealEpoch() = %+v, want %+v", stamp, want)
	}
	if got := l.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	receipt := mustAcceptNonce(t, l, "bcdefabcdefabcde")
	if receipt.Record.Epoch != 1 || receipt.Record.Sequence != 2 {
		t.Fatalf("receipt after seal = %+v, want epoch 1 sequence 2", receipt)
	}
	wantEpochs := []impl.EpochStamp{
		{Epoch: 1, Entries: 1, FirstSeq: 2, LastSeq: 2, Sealed: false},
		{Epoch: 0, Entries: 1, FirstSeq: 1, LastSeq: 1, Sealed: true},
	}
	if got := l.RecentEpochs(); !reflect.DeepEqual(got, wantEpochs) {
		t.Fatalf("RecentEpochs() = %+v, want %+v", got, wantEpochs)
	}
	if got := l.Stats().Sealed; got != 1 {
		t.Fatalf("Stats().Sealed = %d, want 1", got)
	}
}

func TestAcceptNonceRejectsMalformedInput(t *testing.T) {
	l := impl.NewNonceReuseLedger(impl.LedgerConfig{})
	bad := []string{
		"",
		"abc",
		strings.Repeat("a", 65),
		strings.Repeat("A", 16),
		strings.Repeat("z", 16),
		"0123456789abcdeg",
	}
	for _, nonce := range bad {
		if _, err := l.AcceptNonce(nonce); !errors.Is(err, impl.ErrInvalidNonce) {
			t.Fatalf("AcceptNonce(%q) error = %v, want ErrInvalidNonce", nonce, err)
		}
	}
	stats := l.Stats()
	if stats.Invalid != uint64(len(bad)) || stats.Accepted != 0 || stats.Lookups != 0 || l.SeenCount() != 0 {
		t.Fatalf("state after malformed inputs = %+v seen %d, want only %d invalid inputs", stats, l.SeenCount(), len(bad))
	}
	edge := mustAcceptNonce(t, l, "0123abcd")
	if edge.Record.Nonce != "0123abcd" || edge.Record.Sequence != 1 {
		t.Fatalf("receipt for shortest valid nonce = %+v, want sequence 1", edge)
	}
}

func TestAcceptNonceRejectsRepeatedNonce(t *testing.T) {
	l := impl.NewNonceReuseLedger(impl.LedgerConfig{})
	const nonce = "0011223344556677"
	first := mustAcceptNonce(t, l, nonce)
	if _, err := l.AcceptNonce(nonce); !errors.Is(err, impl.ErrNonceReused) {
		t.Fatalf("repeated AcceptNonce error = %v, want ErrNonceReused", err)
	}
	if got := l.SeenCount(); got != 1 {
		t.Fatalf("SeenCount() = %d, want 1", got)
	}
	stats := l.Stats()
	if stats.Accepted != 1 || stats.Reused != 1 || stats.Lookups != 2 || stats.Seen != 1 {
		t.Fatalf("Stats() = %+v, want one accepted nonce, one reuse and two lookups", stats)
	}
	record, err := l.ResolveNonce(nonce)
	if err != nil {
		t.Fatalf("ResolveNonce() failed: %v", err)
	}
	if record != first.Record {
		t.Fatalf("ResolveNonce() = %+v, want the original record %+v", record, first.Record)
	}
	stamp, err := l.EpochReport(0)
	if err != nil {
		t.Fatalf("EpochReport(0) failed: %v", err)
	}
	if stamp.Entries != 1 {
		t.Fatalf("EpochReport(0).Entries = %d, want 1", stamp.Entries)
	}
}

func TestSealEmptyEpochRejected(t *testing.T) {
	l := impl.NewNonceReuseLedger(impl.LedgerConfig{})
	if _, err := l.SealEpoch(); !errors.Is(err, impl.ErrEpochEmpty) {
		t.Fatalf("SealEpoch() on empty epoch error = %v, want ErrEpochEmpty", err)
	}
	if _, err := l.RetireEpoch(0); !errors.Is(err, impl.ErrEpochOpen) {
		t.Fatalf("RetireEpoch(0) on open epoch error = %v, want ErrEpochOpen", err)
	}
	if _, err := l.RetireEpoch(7); !errors.Is(err, impl.ErrEpochUnknown) {
		t.Fatalf("RetireEpoch(7) error = %v, want ErrEpochUnknown", err)
	}
	if _, err := l.EpochReport(7); !errors.Is(err, impl.ErrEpochUnknown) {
		t.Fatalf("EpochReport(7) error = %v, want ErrEpochUnknown", err)
	}
	if _, err := l.ResolveNonce("0011223344556677"); !errors.Is(err, impl.ErrNonceUnknown) {
		t.Fatalf("ResolveNonce() on empty ledger error = %v, want ErrNonceUnknown", err)
	}
	mustAcceptNonce(t, l, "0011223344556677")
	stamp, err := l.SealEpoch()
	if err != nil {
		t.Fatalf("SealEpoch() after one acceptance failed: %v", err)
	}
	if stamp.Entries != 1 || !stamp.Sealed {
		t.Fatalf("SealEpoch() = %+v, want one sealed entry", stamp)
	}
	if _, err := l.EpochReport(0); err != nil {
		t.Fatalf("EpochReport(0) after seal failed: %v", err)
	}
	if got := l.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}

func TestAcceptNonceIndexLookupBudget(t *testing.T) {
	l := impl.NewNonceReuseLedger(impl.LedgerConfig{EpochSpan: 64, RetainEpochs: 4})
	const accepted = 100
	for i := 0; i < accepted; i++ {
		receipt := mustAcceptNonce(t, l, fmt.Sprintf("%016x", i+0x1000))
		if receipt.Record.Sequence != uint64(i+1) {
			t.Fatalf("receipt %d sequence = %d, want %d", i, receipt.Record.Sequence, i+1)
		}
	}
	stats := l.Stats()
	if stats.Lookups != accepted || stats.Accepted != accepted || stats.Seen != accepted {
		t.Fatalf("Stats() = %+v, want %d accepted nonces and exactly %d lookups", stats, accepted, accepted)
	}
	const repeats = 20
	for i := 0; i < repeats; i++ {
		if _, err := l.AcceptNonce(fmt.Sprintf("%016x", i+0x1000)); !errors.Is(err, impl.ErrNonceReused) {
			t.Fatalf("repeat %d error = %v, want ErrNonceReused", i, err)
		}
	}
	stats = l.Stats()
	if stats.Lookups != accepted+repeats || stats.Reused != repeats || l.SeenCount() != accepted {
		t.Fatalf("Stats() = %+v seen %d, want %d lookups and %d live nonces", stats, l.SeenCount(), accepted+repeats, accepted)
	}
}

func TestNonceCapacityRetiresOldestEpoch(t *testing.T) {
	l := impl.NewNonceReuseLedger(impl.LedgerConfig{EpochSpan: 4, RetainEpochs: 2})
	for i := 0; i < 8; i++ {
		receipt := mustAcceptNonce(t, l, fmt.Sprintf("%016x", i))
		if receipt.Retired != 0 {
			t.Fatalf("receipt %d retired %d nonces, want none", i, receipt.Retired)
		}
	}
	if got := l.SeenCount(); got != 8 {
		t.Fatalf("SeenCount() = %d, want 8", got)
	}
	if got := l.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	ninth := mustAcceptNonce(t, l, fmt.Sprintf("%016x", 8))
	if ninth.Retired != 4 {
		t.Fatalf("ninth receipt retired %d nonces, want the oldest epoch of 4", ninth.Retired)
	}
	if got := l.SeenCount(); got != 5 {
		t.Fatalf("SeenCount() = %d, want 5", got)
	}
	stats := l.Stats()
	if stats.Retired != 4 || stats.Seen != 5 {
		t.Fatalf("Stats() = %+v, want 4 retired and 5 live nonces", stats)
	}
	if _, err := l.EpochReport(0); !errors.Is(err, impl.ErrEpochUnknown) {
		t.Fatalf("EpochReport(0) after retirement error = %v, want ErrEpochUnknown", err)
	}
	if _, err := l.ResolveNonce(fmt.Sprintf("%016x", 0)); !errors.Is(err, impl.ErrNonceUnknown) {
		t.Fatalf("ResolveNonce() of retired nonce error = %v, want ErrNonceUnknown", err)
	}
	if _, err := l.ResolveNonce(fmt.Sprintf("%016x", 4)); err != nil {
		t.Fatalf("ResolveNonce() of retained nonce failed: %v", err)
	}
	if epochs := l.RecentEpochs(); len(epochs) != 2 {
		t.Fatalf("RecentEpochs() = %+v, want the open epoch and one sealed epoch", epochs)
	}
}

func TestLedgerSnapshotRoundTrip(t *testing.T) {
	src := impl.NewNonceReuseLedger(impl.LedgerConfig{EpochSpan: 4, RetainEpochs: 4})
	nonces := []string{
		"0000000000000000",
		"1111111111111111",
		"2222222222222222",
		"3333333333333333",
		"4444444444444444",
	}
	for _, nonce := range nonces {
		mustAcceptNonce(t, src, nonce)
	}
	before := src.Stats()
	data := mustSnapshotLedger(t, src)
	if len(data) == 0 {
		t.Fatal("Snapshot() returned no bytes")
	}
	dst := impl.NewNonceReuseLedger(impl.LedgerConfig{EpochSpan: 1024, RetainEpochs: 2})
	if err := dst.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if got := dst.Config(); got.EpochSpan != 4 || got.RetainEpochs != 4 {
		t.Fatalf("restored config = %+v, want epoch span 4 and 4 retained epochs", got)
	}
	if got := dst.Capacity(); got != 16 {
		t.Fatalf("restored Capacity() = %d, want 16", got)
	}
	if dst.Generation() != 1 {
		t.Fatalf("restored Generation() = %d, want 1", dst.Generation())
	}
	if got := dst.Stats().Generation; got != before.Generation {
		t.Fatalf("restored Stats().Generation = %d, want %d", got, before.Generation)
	}
	stamp, err := dst.EpochReport(0)
	if err != nil {
		t.Fatalf("EpochReport(0) after restore failed: %v", err)
	}
	wantStamp := impl.EpochStamp{Epoch: 0, Entries: 4, FirstSeq: 1, LastSeq: 4, Sealed: true}
	if stamp != wantStamp {
		t.Fatalf("EpochReport(0) = %+v, want %+v", stamp, wantStamp)
	}
	record, err := dst.ResolveNonce(nonces[4])
	if err != nil {
		t.Fatalf("ResolveNonce() of open epoch nonce after restore failed: %v", err)
	}
	wantRecord := impl.NonceRecord{Nonce: nonces[4], Epoch: 1, Sequence: 5}
	if record != wantRecord {
		t.Fatalf("ResolveNonce() = %+v, want %+v", record, wantRecord)
	}
	fresh := mustAcceptNonce(t, dst, "aaaaaaaabbbbbbbb")
	if fresh.Record.Epoch != 1 || fresh.Record.Sequence != 6 {
		t.Fatalf("receipt after restore = %+v, want epoch 1 sequence 6", fresh)
	}
}

func TestMalformedLedgerSnapshotRejected(t *testing.T) {
	l := impl.NewNonceReuseLedger(impl.LedgerConfig{})
	mustAcceptNonce(t, l, "0011223344556677")
	good := mustSnapshotLedger(t, l)
	mustAcceptNonce(t, l, "8899aabbccddeeff")
	before := l.Stats()
	beforeSeen := l.SeenCount()
	bad := [][]byte{
		nil,
		{},
		[]byte("not-a-ledger"),
		good[:len(good)/2],
	}
	for i, payload := range bad {
		if err := l.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore case %d error = %v, want ErrBadSnapshot", i, err)
		}
		if got := l.Stats(); !reflect.DeepEqual(got, before) {
			t.Fatalf("case %d Stats() = %+v, want %+v", i, got, before)
		}
		if got := l.SeenCount(); got != beforeSeen {
			t.Fatalf("case %d SeenCount() = %d, want %d", i, got, beforeSeen)
		}
		if _, err := l.ResolveNonce("0011223344556677"); err != nil {
			t.Fatalf("case %d lost the first nonce: %v", i, err)
		}
		if _, err := l.ResolveNonce("8899aabbccddeeff"); err != nil {
			t.Fatalf("case %d lost the second nonce: %v", i, err)
		}
	}
}

func TestConcurrentAcceptsUniqueNonces(t *testing.T) {
	l := impl.NewNonceReuseLedger(impl.LedgerConfig{EpochSpan: 32, RetainEpochs: 4})
	const workers = 64
	type outcome struct {
		receipt impl.NonceReceipt
		err     error
	}
	results := make(chan outcome, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			receipt, err := l.AcceptNonce(fmt.Sprintf("%016x", 0x8000+i))
			results <- outcome{receipt: receipt, err: err}
		}(i)
	}
	wg.Wait()
	close(results)
	sequences := make(map[uint64]bool, workers)
	for result := range results {
		if result.err != nil {
			t.Fatalf("concurrent AcceptNonce failed: %v", result.err)
		}
		if result.receipt.Record.Sequence == 0 {
			t.Fatalf("concurrent receipt has sequence zero: %+v", result.receipt)
		}
		if sequences[result.receipt.Record.Sequence] {
			t.Fatalf("duplicate acceptance sequence %d", result.receipt.Record.Sequence)
		}
		sequences[result.receipt.Record.Sequence] = true
	}
	if len(sequences) != workers {
		t.Fatalf("distinct sequences = %d, want %d", len(sequences), workers)
	}
	if got := l.SeenCount(); got != workers {
		t.Fatalf("SeenCount() = %d, want %d", got, workers)
	}
	stats := l.Stats()
	if stats.Accepted != workers || stats.Lookups != workers || stats.Reused != 0 {
		t.Fatalf("Stats() = %+v, want %d accepted nonces and %d lookups", stats, workers, workers)
	}
	if got := l.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2 after %d acceptances of a 32 nonce epoch", got, workers)
	}
}
