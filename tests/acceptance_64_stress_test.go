package task

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	impl "gsb/batch68-go-safety-auth-11"
)

const (
	accWorkers      = 64
	accIterations   = 60
	accLimiters     = 12
	accLimitAttempt = 25
	accConfigBound  = 8
)

func accStressGate(t *testing.T) *impl.TLSECHRetryConfigGate {
	t.Helper()
	gate, err := impl.NewTLSECHRetryConfigGate(impl.TLSECHConfig{
		MaxConfigEntries: accConfigBound,
		MaxRetryEntries:  8,
		MaxPublicNameLen: 64,
		MaxRetryLifetime: 5 * time.Minute,
	})
	if err != nil {
		t.Fatalf("NewTLSECHRetryConfigGate failed: %v", err)
	}
	gate.SetNow(echNow)
	return gate
}

func accRotationData(gen int64) []byte {
	entries := []echEntry{
		defaultECHEntry("alpha.example.net", 0xfe0c, 1),
		defaultECHEntry("alpha.example.net", 0xfe0d, 2),
		defaultECHEntry("beta.example.net", 0xfe0c, 3),
		defaultECHEntry("beta.example.net", 0xfe0d, 4),
		defaultECHEntry("gamma.example.net", 0xfe0c, 5),
		defaultECHEntry("gamma.example.net", 0xfe0d, 6),
		defaultECHEntry(fmt.Sprintf("rot-%d.example.net", gen), 0xfe0d, 7),
	}
	return encodeECHConfigList(entries...)
}

func accOverLimitData() []byte {
	entries := make([]echEntry, 0, accConfigBound+1)
	for i := 0; i < accConfigBound+1; i++ {
		entries = append(entries, defaultECHEntry(
			fmt.Sprintf("limit-%d.example.net", i), 0xfe0d, uint8(i+1)))
	}
	return encodeECHConfigList(entries...)
}

// TestAcceptance64WayRotationSampling is the in-repo form of acceptance
// surface one and two: 64 goroutines continuously rotate generations and sample
// exact-name selections while 12 goroutines storm the entry upper bound. Every
// successful selection must bind PublicName == requested outerSNI and match an
// entry retained in the generation history; every over-limit install must be
// rejected with ErrConfigListLimit.
func TestAcceptance64WayRotationSampling(t *testing.T) {
	gate := accStressGate(t)
	if err := gate.InstallConfigList(1, accRotationData(1)); err != nil {
		t.Fatalf("base install failed: %v", err)
	}
	names := []string{"alpha.example.net", "beta.example.net", "gamma.example.net"}

	var genSeq int64 = 1
	var limitSeq int64
	var selectOK, bindingViol, decisionErrors, historyBad, probeBad int64
	var limitOK, limitBad, rotationOK, rotationReject, rotationError int64

	var detailMu sync.Mutex
	var details []string
	record := func(format string, args ...any) {
		detailMu.Lock()
		defer detailMu.Unlock()
		if len(details) < 20 {
			details = append(details, fmt.Sprintf(format, args...))
		}
	}

	start := make(chan struct{})
	var wg sync.WaitGroup

	for worker := 0; worker < accWorkers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-start
			for i := 0; i < accIterations; i++ {
				gen := int(atomic.AddInt64(&genSeq, 1))
				switch err := gate.InstallConfigList(gen, accRotationData(int64(gen))); {
				case err == nil:
					atomic.AddInt64(&rotationOK, 1)
				case errors.Is(err, impl.ErrGenerationRollback), errors.Is(err, impl.ErrDuplicateGeneration):
					atomic.AddInt64(&rotationReject, 1)
				default:
					atomic.AddInt64(&rotationError, 1)
					record("rotation worker=%d gen=%d err=%v", worker, gen, err)
				}

				outer := names[(worker+i)%len(names)]
				selection, err := gate.Select(outer, []uint16{0xfe0c, 0xfe0d})
				if err != nil {
					atomic.AddInt64(&decisionErrors, 1)
					record("select worker=%d outer=%s err=%v", worker, outer, err)
				} else {
					atomic.AddInt64(&selectOK, 1)
					if selection.PublicName != outer || selection.OuterSNI != outer {
						atomic.AddInt64(&bindingViol, 1)
						record("binding mismatch outer=%s public=%q outerSel=%q gen=%d",
							outer, selection.PublicName, selection.OuterSNI, selection.Generation)
					}
					if selection.Version != 0xfe0d || selection.ConfigID == 0 || selection.Retry {
						atomic.AddInt64(&historyBad, 1)
						record("unexpected selection %+v", selection)
					}
					configs, ok := gate.ConfigList(selection.Generation)
					if !ok {
						atomic.AddInt64(&historyBad, 1)
						record("ConfigList missing generation=%d", selection.Generation)
					} else {
						found := false
						for _, entry := range configs {
							if entry.PublicName == outer &&
								entry.Version == selection.Version &&
								entry.ConfigID == selection.ConfigID {
								found = true
								break
							}
						}
						if !found {
							atomic.AddInt64(&historyBad, 1)
							record("history mismatch selection=%+v", selection)
						}
					}
				}

				if i%20 == 19 {
					if _, err := gate.Select("example.net", []uint16{0xfe0d}); !errors.Is(err, impl.ErrOuterSNIMismatch) {
						atomic.AddInt64(&probeBad, 1)
						record("suffix probe err=%v want ErrOuterSNIMismatch", err)
					}
				}
				if i%20 == 18 {
					if _, err := gate.Select("Alpha.Example.Net", []uint16{0xfe0d}); !errors.Is(err, impl.ErrInvalidPublicName) {
						atomic.AddInt64(&probeBad, 1)
						record("uppercase probe err=%v want ErrInvalidPublicName", err)
					}
				}
			}
		}(worker)
	}

	overLimit := accOverLimitData()
	for limiter := 0; limiter < accLimiters; limiter++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < accLimitAttempt; i++ {
				gen := int(atomic.AddInt64(&limitSeq, 1_000_000))
				err := gate.InstallConfigList(gen, overLimit)
				if errors.Is(err, impl.ErrConfigListLimit) {
					atomic.AddInt64(&limitOK, 1)
				} else {
					atomic.AddInt64(&limitBad, 1)
					record("limit attempt gen=%d err=%v", gen, err)
				}
			}
		}()
	}

	close(start)
	wg.Wait()

	if bindingViol != 0 || decisionErrors != 0 || historyBad != 0 || probeBad != 0 ||
		rotationError != 0 || limitBad != 0 {
		t.Fatalf("64-way acceptance violations: binding=%d decision=%d history=%d probe=%d "+
			"rotationError=%d limitBad=%d details=%v",
			bindingViol, decisionErrors, historyBad, probeBad, rotationError, limitBad, details)
	}
	if want := int64(accWorkers * accIterations); selectOK != want {
		t.Fatalf("successful stable selections=%d, want %d", selectOK, want)
	}
	if want := int64(accLimiters * accLimitAttempt); limitOK != want {
		t.Fatalf("concurrent limit rejections=%d, want %d (100%%)", limitOK, want)
	}

	generationBefore := gate.CurrentGeneration()
	for i := 0; i < 100; i++ {
		err := gate.InstallConfigList(2_000_000+i, overLimit)
		if !errors.Is(err, impl.ErrConfigListLimit) {
			t.Fatalf("sequential limit attempt %d err=%v, want ErrConfigListLimit", i, err)
		}
	}
	if got := gate.CurrentGeneration(); got != generationBefore {
		t.Fatalf("generation moved after limit storm: %d -> %d", generationBefore, got)
	}

	t.Logf("64-way campaign OK: selections=%d rotationsAccepted=%d "+
		"rotationsLinearRejected=%d concurrentLimitRejected=%d sequentialLimitRejected=100",
		selectOK, rotationOK, rotationReject, limitOK)
}

// TestAcceptanceSnapshotCorruptionConcurrent hammers a live gate with corrupted
// snapshots while select/retry/cache traffic runs. Every corrupt restore must
// return ErrBadSnapshot and leave generation, retry cache and counters intact;
// a valid snapshot taken before the storm must still restore the exact stats.
func TestAcceptanceSnapshotCorruptionConcurrent(t *testing.T) {
	gate := newECHGate(t, impl.TLSECHConfig{})
	if err := gate.InstallConfigList(1, encodeECHConfigList(
		defaultECHEntry("cover.example.net", 0xfe0d, 1))); err != nil {
		t.Fatalf("install failed: %v", err)
	}
	retry := impl.RetryConfigs{
		Generation: 2,
		ValidUntil: echNow.Add(2 * time.Minute),
		Data:       encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 2)),
	}
	if err := gate.AcceptRetryConfigs("cover.example.net", retry); err != nil {
		t.Fatalf("accept retry failed: %v", err)
	}
	if _, err := gate.Select("cover.example.net", []uint16{0xfe0d}); err != nil {
		t.Fatalf("pre-snapshot select failed: %v", err)
	}
	wantStats := gate.Stats()
	good, err := gate.Snapshot()
	if err != nil {
		t.Fatalf("snapshot failed: %v", err)
	}

	flippedMiddle := append([]byte(nil), good...)
	flippedMiddle[len(flippedMiddle)/2] ^= 0xff
	flippedTail := append([]byte(nil), good...)
	flippedTail[len(flippedTail)-10] ^= 0x01
	corruptions := [][]byte{
		[]byte("not-a-snapshot"),
		[]byte("{}"),
		[]byte(`{"payload":"","checksum":""}`),
		good[:len(good)/2],
		flippedMiddle,
		flippedTail,
		bytes.Repeat([]byte{0x7f}, 64),
		nil,
	}

	const workers = 32
	var restoreRejected, restoreAccepted int64
	var selectViolation, selectError, retryViolation, retryError int64
	start := make(chan struct{})
	var wg sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-start
			for i := 0; i < 40; i++ {
				switch worker % 4 {
				case 0:
					bad := corruptions[(worker+i)%len(corruptions)]
					if err := gate.Restore(bad); errors.Is(err, impl.ErrBadSnapshot) {
						atomic.AddInt64(&restoreRejected, 1)
					} else {
						atomic.AddInt64(&restoreAccepted, 1)
					}
				case 1:
					selection, err := gate.Select("cover.example.net", []uint16{0xfe0d})
					if err != nil {
						atomic.AddInt64(&selectError, 1)
						continue
					}
					if selection.PublicName != "cover.example.net" || selection.Generation != 1 {
						atomic.AddInt64(&selectViolation, 1)
					}
				case 2:
					selection, err := gate.UseRetryConfig("cover.example.net")
					if err != nil {
						atomic.AddInt64(&retryError, 1)
						continue
					}
					if !selection.Retry || selection.Generation != 2 ||
						selection.PublicName != "cover.example.net" {
						atomic.AddInt64(&retryViolation, 1)
					}
				default:
					entry, ok := gate.RetryCache("cover.example.net")
					if !ok || entry.Generation != 2 {
						atomic.AddInt64(&retryError, 1)
					}
					_ = gate.Stats()
				}
			}
		}(worker)
	}
	close(start)
	wg.Wait()

	if restoreAccepted != 0 || selectViolation != 0 || selectError != 0 ||
		retryViolation != 0 || retryError != 0 {
		t.Fatalf("corruption concurrency violations: restoreBadReturned=%d "+
			"selectViol=%d selectErr=%d retryViol=%d retryErr=%d restoreRejected=%d",
			restoreAccepted, selectViolation, selectError, retryViolation, retryError, restoreRejected)
	}
	if got := gate.CurrentGeneration(); got != 1 {
		t.Fatalf("generation polluted after corruption storm: %d, want 1", got)
	}
	entry, ok := gate.RetryCache("cover.example.net")
	if !ok || entry.Generation != 2 {
		t.Fatalf("retry cache polluted after corruption storm: entry=%+v ok=%v", entry, ok)
	}
	if err := gate.Restore(good); err != nil {
		t.Fatalf("valid snapshot restore after corruption storm failed: %v", err)
	}
	if got := gate.Stats(); got != wantStats {
		t.Fatalf("stats after valid restore = %+v, want %+v", got, wantStats)
	}
	t.Logf("snapshot corruption storm OK: bad restores rejected=%d, concurrent traffic clean", restoreRejected)
}

// TestAcceptanceBoundaryMatrix exercises the tricky boundaries called out in
// the task: null values, duplicates, length bounds, time expiry, generation
// rollback and snapshot corruption, asserting state is never polluted.
func TestAcceptanceBoundaryMatrix(t *testing.T) {
	t.Run("name length boundary", func(t *testing.T) {
		gate := newECHGate(t, impl.TLSECHConfig{
			MaxConfigEntries: 4, MaxRetryEntries: 4,
			MaxPublicNameLen: 10, MaxRetryLifetime: time.Minute,
		})
		exact := encodeECHConfigList(defaultECHEntry("ab.example", 0xfe0d, 1))
		if err := gate.InstallConfigList(1, exact); err != nil {
			t.Fatalf("name exactly at limit rejected: %v", err)
		}
		if _, err := gate.Select("ab.example", []uint16{0xfe0d}); err != nil {
			t.Fatalf("select at length limit failed: %v", err)
		}
		tooLong := encodeECHConfigList(defaultECHEntry("abc.example", 0xfe0d, 2))
		if err := gate.InstallConfigList(2, tooLong); !errors.Is(err, impl.ErrInvalidPublicName) {
			t.Fatalf("name over limit install err=%v, want ErrInvalidPublicName", err)
		}
		if got := gate.CurrentGeneration(); got != 1 {
			t.Fatalf("generation after over-limit name = %d, want 1", got)
		}
		if _, err := gate.Select("abc.example", []uint16{0xfe0d}); !errors.Is(err, impl.ErrInvalidPublicName) {
			t.Fatalf("outer over limit select err=%v, want ErrInvalidPublicName", err)
		}
	})

	t.Run("null and empty values", func(t *testing.T) {
		gate := newECHGate(t, impl.TLSECHConfig{})
		if err := gate.InstallConfigList(1, nil); !errors.Is(err, impl.ErrEmptyConfigList) {
			t.Fatalf("nil install err=%v, want ErrEmptyConfigList", err)
		}
		if err := gate.InstallConfigList(1, []byte{}); !errors.Is(err, impl.ErrEmptyConfigList) {
			t.Fatalf("empty install err=%v, want ErrEmptyConfigList", err)
		}
		emptyRetry := impl.RetryConfigs{Generation: 2, ValidUntil: echNow.Add(time.Minute)}
		if err := gate.AcceptRetryConfigs("cover.example.net", emptyRetry); !errors.Is(err, impl.ErrEmptyConfigList) {
			t.Fatalf("empty retry err=%v, want ErrEmptyConfigList", err)
		}
		if _, err := gate.Select("", []uint16{0xfe0d}); !errors.Is(err, impl.ErrInvalidPublicName) {
			t.Fatalf("empty outer select err=%v, want ErrInvalidPublicName", err)
		}
		if _, ok := gate.RetryCache(""); ok {
			t.Fatal("RetryCache(\"\") reported an entry")
		}
		if _, err := gate.UseRetryConfig(""); !errors.Is(err, impl.ErrNoRetryConfig) {
			t.Fatalf("UseRetryConfig(\"\") err=%v, want ErrNoRetryConfig", err)
		}
		if err := gate.RevokeRetry(""); !errors.Is(err, impl.ErrNoRetryConfig) {
			t.Fatalf("RevokeRetry(\"\") err=%v, want ErrNoRetryConfig", err)
		}
		if got := gate.CurrentGeneration(); got != 0 {
			t.Fatalf("generation after null/empty rejections = %d, want 0", got)
		}
	})

	t.Run("duplicate entries", func(t *testing.T) {
		gate := newECHGate(t, impl.TLSECHConfig{})
		duplicateID := encodeECHConfigList(
			defaultECHEntry("a.example.net", 0xfe0d, 1),
			defaultECHEntry("b.example.net", 0xfe0d, 1),
		)
		if err := gate.InstallConfigList(1, duplicateID); !errors.Is(err, impl.ErrDuplicateConfigID) {
			t.Fatalf("duplicate id err=%v, want ErrDuplicateConfigID", err)
		}
		duplicatePair := encodeECHConfigList(
			defaultECHEntry("a.example.net", 0xfe0d, 1),
			defaultECHEntry("a.example.net", 0xfe0d, 2),
		)
		if err := gate.InstallConfigList(1, duplicatePair); !errors.Is(err, impl.ErrDuplicatePublicName) {
			t.Fatalf("duplicate pair err=%v, want ErrDuplicatePublicName", err)
		}
		if got := gate.CurrentGeneration(); got != 0 {
			t.Fatalf("generation after duplicate rejections = %d, want 0", got)
		}
	})

	t.Run("expiry takes precedence over stale generation", func(t *testing.T) {
		gate := newECHGate(t, impl.TLSECHConfig{})
		if err := gate.InstallConfigList(1, encodeECHConfigList(
			defaultECHEntry("cover.example.net", 0xfe0d, 1))); err != nil {
			t.Fatalf("install failed: %v", err)
		}
		validUntil := echNow.Add(30 * time.Second)
		retry := impl.RetryConfigs{
			Generation: 2,
			ValidUntil: validUntil,
			Data:       encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 2)),
		}
		if err := gate.AcceptRetryConfigs("cover.example.net", retry); err != nil {
			t.Fatalf("accept retry failed: %v", err)
		}
		gate.SetNow(validUntil)
		if err := gate.InstallConfigList(2, encodeECHConfigList(
			defaultECHEntry("cover.example.net", 0xfe0d, 3))); err != nil {
			t.Fatalf("rotation at expiry instant failed: %v", err)
		}
		if _, err := gate.UseRetryConfig("cover.example.net"); !errors.Is(err, impl.ErrRetryExpired) {
			t.Fatalf("cross-injected use err=%v, want ErrRetryExpired", err)
		}
		if _, ok := gate.RetryCache("cover.example.net"); ok {
			t.Fatal("expired entry must be reported absent by RetryCache")
		}
	})

	t.Run("retry generation rollback preserves cached generation", func(t *testing.T) {
		gate := newECHGate(t, impl.TLSECHConfig{})
		if err := gate.InstallConfigList(5, encodeECHConfigList(
			defaultECHEntry("cover.example.net", 0xfe0d, 1))); err != nil {
			t.Fatalf("install gen5 failed: %v", err)
		}
		good := impl.RetryConfigs{
			Generation: 6,
			ValidUntil: echNow.Add(time.Minute),
			Data:       encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 2)),
		}
		if err := gate.AcceptRetryConfigs("cover.example.net", good); err != nil {
			t.Fatalf("valid retry rejected: %v", err)
		}
		beforeStored := gate.Stats().RetryStored
		older := impl.RetryConfigs{
			Generation: 4,
			ValidUntil: echNow.Add(time.Minute),
			Data:       encodeECHConfigList(defaultECHEntry("cover.example.net", 0xfe0d, 3)),
		}
		if err := gate.AcceptRetryConfigs("cover.example.net", older); !errors.Is(err, impl.ErrRetryGeneration) {
			t.Fatalf("older retry err=%v, want ErrRetryGeneration", err)
		}
		if got := gate.Stats().RetryStored; got != beforeStored {
			t.Fatalf("RetryStored changed after rollback: %d -> %d", beforeStored, got)
		}
		entry, ok := gate.RetryCache("cover.example.net")
		if !ok || entry.Generation != 6 {
			t.Fatalf("cache generation polluted: entry=%+v ok=%v, want gen6", entry, ok)
		}
	})

	t.Run("corrupt snapshots leave stats untouched", func(t *testing.T) {
		gate := newECHGate(t, impl.TLSECHConfig{})
		if err := gate.InstallConfigList(1, encodeECHConfigList(
			defaultECHEntry("cover.example.net", 0xfe0d, 1))); err != nil {
			t.Fatalf("install failed: %v", err)
		}
		if _, err := gate.Select("cover.example.net", []uint16{0xfe0d}); err != nil {
			t.Fatalf("select failed: %v", err)
		}
		before := gate.Stats()
		corrupt := [][]byte{nil, []byte("x"), []byte("{bad"), []byte("[]"), []byte(`{"checksum":"nope"}`)}
		for i, data := range corrupt {
			if err := gate.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
				t.Fatalf("corrupt snapshot %d err=%v, want ErrBadSnapshot", i, err)
			}
		}
		if got := gate.Stats(); got != before {
			t.Fatalf("stats changed after failed restores: %+v -> %+v", before, got)
		}
		if got := gate.CurrentGeneration(); got != 1 {
			t.Fatalf("generation changed after failed restores: want 1 got %d", got)
		}
	})
}
