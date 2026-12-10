package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-tpm-nv-index-guard"
)

const (
	nvHandleOne   uint32 = 0x01500017
	nvHandleTwo   uint32 = 0x01500018
	nvHandleThree uint32 = 0x01500019
	nvHandleFour  uint32 = 0x0150001a
)

func testNVConfig() impl.Config {
	return impl.Config{
		MaxIndices:     4,
		MaxIndexBytes:  16,
		MaxTotalBytes:  64,
		MaxTombstones:  4,
		MaxAuthHistory: 3,
		MaxScan:        32,
	}
}

func newNVGuard(t *testing.T) *impl.NVIndexGuard {
	t.Helper()
	return impl.NewNVIndexGuard(testNVConfig())
}

func mustDefineNV(t *testing.T, guard *impl.NVIndexGuard, handle uint32, owner, authID string, size int, attributes uint32, generation uint64) impl.DefineReceipt {
	t.Helper()
	receipt, err := guard.DefineNVIndex(handle, owner, authID, size, attributes, generation)
	if err != nil {
		t.Fatalf("DefineNVIndex(%#x): %v", handle, err)
	}
	return receipt
}

func mustRedefineNV(t *testing.T, guard *impl.NVIndexGuard, handle uint32, owner, authID string, size int, attributes uint32, generation uint64) impl.DefineReceipt {
	t.Helper()
	receipt, err := guard.RedefineNVIndex(handle, owner, authID, size, attributes, generation)
	if err != nil {
		t.Fatalf("RedefineNVIndex(%#x): %v", handle, err)
	}
	return receipt
}

func mustWriteNV(t *testing.T, guard *impl.NVIndexGuard, handle uint32, authID, payload string, generation uint64) impl.WriteReceipt {
	t.Helper()
	receipt, err := guard.WriteNV(handle, authID, payload, generation)
	if err != nil {
		t.Fatalf("WriteNV(%#x): %v", handle, err)
	}
	return receipt
}

func mustReadNV(t *testing.T, guard *impl.NVIndexGuard, handle uint32, authID string, generation uint64) impl.ReadView {
	t.Helper()
	view, err := guard.ReadNV(handle, authID, generation)
	if err != nil {
		t.Fatalf("ReadNV(%#x): %v", handle, err)
	}
	return view
}

func checkNVScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantNVHandles(t *testing.T, what string, got, want []uint32) {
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

func wantNVStrings(t *testing.T, what string, got, want []string) {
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

func TestNewNVGuardReportsEmptyState(t *testing.T) {
	guard := impl.NewNVIndexGuard(testNVConfig())
	if got := guard.Config(); got != testNVConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testNVConfig())
	}
	if got := guard.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := guard.IndexCount(); got != 0 {
		t.Fatalf("IndexCount() = %d, want 0", got)
	}
	if got := guard.Indices(); len(got) != 0 {
		t.Fatalf("Indices() = %v, want none", got)
	}
	if view, ok := guard.Index(nvHandleOne); ok || view.Handle != 0 {
		t.Fatalf("Index(%#x) = %+v/%v, want no index", nvHandleOne, view, ok)
	}
	if generation, ok := guard.HandleGeneration(nvHandleOne); ok || generation != 0 {
		t.Fatalf("HandleGeneration(%#x) = %d/%v, want no handle", nvHandleOne, generation, ok)
	}
	if got := guard.AuthHistory(nvHandleOne); len(got) != 0 {
		t.Fatalf("AuthHistory(%#x) = %v, want none", nvHandleOne, got)
	}
	if got := guard.OwnerCount(); got != 0 {
		t.Fatalf("OwnerCount() = %d, want 0", got)
	}
	if got := guard.Owners(); len(got) != 0 {
		t.Fatalf("Owners() = %v, want none", got)
	}
	if view, ok := guard.Owner("o1"); ok || view.Owner != "" {
		t.Fatalf("Owner(o1) = %+v/%v, want no owner", view, ok)
	}
	if got := guard.TombstoneCount(); got != 0 {
		t.Fatalf("TombstoneCount() = %d, want 0", got)
	}
	if got := guard.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := guard.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := guard.LastDefine(); got != (impl.DefineReceipt{}) {
		t.Fatalf("LastDefine() = %+v, want zero", got)
	}
	if got := guard.LastUndefine(); got != (impl.UndefineReceipt{}) {
		t.Fatalf("LastUndefine() = %+v, want zero", got)
	}
	if got := guard.LastWrite(); got != (impl.WriteReceipt{}) {
		t.Fatalf("LastWrite() = %+v, want zero", got)
	}
	if got := guard.LastRead(); got != (impl.ReadView{}) {
		t.Fatalf("LastRead() = %+v, want zero", got)
	}
	if got := guard.LastSweep(); got != (impl.SweepReport{}) {
		t.Fatalf("LastSweep() = %+v, want zero", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate() on an empty guard: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	guard := newNVGuard(t)
	mustDefineNV(t, guard, nvHandleOne, "o1", "a1", 8, 0x1, 0)
	mustDefineNV(t, guard, nvHandleTwo, "o2", "a2", 16, 0x2, 0)
	original := guard.Config()
	for _, cfg := range []impl.Config{
		{},
		{MaxIndices: -1, MaxIndexBytes: 16, MaxTotalBytes: 64, MaxTombstones: 4, MaxAuthHistory: 3, MaxScan: 32},
		{MaxIndices: 4, MaxIndexBytes: 8, MaxTotalBytes: 64, MaxTombstones: 4, MaxAuthHistory: 3, MaxScan: 32},
		{MaxIndices: 4, MaxIndexBytes: 16, MaxTotalBytes: 20, MaxTombstones: 4, MaxAuthHistory: 3, MaxScan: 32},
		{MaxIndices: 4, MaxIndexBytes: 16, MaxTotalBytes: 64, MaxTombstones: 0, MaxAuthHistory: 3, MaxScan: 32},
		{MaxIndices: 4, MaxIndexBytes: 16, MaxTotalBytes: 64, MaxTombstones: 4, MaxAuthHistory: 0, MaxScan: 32},
		{MaxIndices: 4, MaxIndexBytes: 16, MaxTotalBytes: 64, MaxTombstones: 4, MaxAuthHistory: 3, MaxScan: 0},
		{MaxIndices: 1, MaxIndexBytes: 16, MaxTotalBytes: 64, MaxTombstones: 4, MaxAuthHistory: 3, MaxScan: 32},
	} {
		if err := guard.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", cfg, err)
		}
	}
	if got := guard.Config(); got != original {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, original)
	}
	wider := impl.Config{
		MaxIndices:     6,
		MaxIndexBytes:  32,
		MaxTotalBytes:  128,
		MaxTombstones:  6,
		MaxAuthHistory: 5,
		MaxScan:        48,
	}
	if err := guard.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	if got := guard.Config(); got != wider {
		t.Fatalf("Config() = %+v, want %+v", got, wider)
	}
	mustDefineNV(t, guard, nvHandleThree, "o1", "a3", 16, 0x3, 0)
	stats := guard.Stats()
	if stats.Defined != 3 || stats.Rejected != 8 || stats.Indices != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three definitions and eight rejections", stats)
	}
	if got := guard.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want 3", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDefineWriteAndReadIndex(t *testing.T) {
	guard := newNVGuard(t)
	defined := mustDefineNV(t, guard, nvHandleOne, "o1", "a1", 8, 0x1, 0)
	if defined != (impl.DefineReceipt{
		Handle: nvHandleOne, Owner: "o1", AuthID: "a1", Size: 8, Attributes: 0x1, Generation: 1, Revision: 1,
	}) {
		t.Fatalf("DefineNVIndex = %+v, want the first generation at revision 1", defined)
	}
	if got := guard.LastDefine(); got != defined {
		t.Fatalf("LastDefine() = %+v, want %+v", got, defined)
	}
	wantNVHandles(t, "Indices()", guard.Indices(), []uint32{nvHandleOne})
	if got := guard.IndexCount(); got != 1 {
		t.Fatalf("IndexCount() = %d, want 1", got)
	}
	if view, ok := guard.Index(nvHandleOne); !ok || view != (impl.IndexView{
		Handle: nvHandleOne, Owner: "o1", AuthID: "a1", Size: 8, Attributes: 0x1,
		Generation: 1, Locked: false, Bytes: 0, Revision: 1,
	}) {
		t.Fatalf("Index() = %+v/%v, want the fresh index", view, ok)
	}
	written := mustWriteNV(t, guard, nvHandleOne, "a1", "abcd1234", 1)
	if written != (impl.WriteReceipt{Handle: nvHandleOne, Generation: 1, Bytes: 8, Revision: 2}) {
		t.Fatalf("WriteNV = %+v, want eight bytes at revision 2", written)
	}
	if got := guard.LastWrite(); got != written {
		t.Fatalf("LastWrite() = %+v, want %+v", got, written)
	}
	read := mustReadNV(t, guard, nvHandleOne, "a1", 1)
	if read != (impl.ReadView{
		Handle: nvHandleOne, Generation: 1, Size: 8, Attributes: 0x1, Payload: "abcd1234", Revision: 2,
	}) {
		t.Fatalf("ReadNV = %+v, want the written payload", read)
	}
	if got := guard.LastRead(); got != read {
		t.Fatalf("LastRead() = %+v, want %+v", got, read)
	}
	if got := guard.Summary(); got != (impl.Summary{Indices: 1, Owners: 1, Bytes: 8, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want one index over eight bytes", got)
	}
	stats := guard.Stats()
	if stats.Defined != 1 || stats.Writes != 1 || stats.Reads != 1 || stats.Rejected != 0 ||
		stats.Indices != 1 || stats.Owners != 1 || stats.Bytes != 8 {
		t.Fatalf("Stats() = %+v, want one definition, one write and one read", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRedefineClearsPayloadAndAdvances(t *testing.T) {
	guard := newNVGuard(t)
	mustDefineNV(t, guard, nvHandleOne, "o1", "a1", 8, 0x1, 0)
	mustWriteNV(t, guard, nvHandleOne, "a1", "12345678", 1)
	redefined := mustRedefineNV(t, guard, nvHandleOne, "o1", "a2", 16, 0x2, 1)
	if redefined != (impl.DefineReceipt{
		Handle: nvHandleOne, Owner: "o1", AuthID: "a2", Size: 16, Attributes: 0x2, Generation: 2, Revision: 3,
	}) {
		t.Fatalf("RedefineNVIndex = %+v, want the second generation at revision 3", redefined)
	}
	wantNVStrings(t, "AuthHistory()", guard.AuthHistory(nvHandleOne), []string{"a1"})
	if view, ok := guard.Index(nvHandleOne); !ok || view != (impl.IndexView{
		Handle: nvHandleOne, Owner: "o1", AuthID: "a2", Size: 16, Attributes: 0x2,
		Generation: 2, Locked: false, Bytes: 0, Revision: 3,
	}) {
		t.Fatalf("Index() = %+v/%v, want the redefined index with a cleared payload", view, ok)
	}
	read := mustReadNV(t, guard, nvHandleOne, "a2", 2)
	if read.Payload != "" || read.Size != 16 || read.Generation != 2 || read.Revision != 3 {
		t.Fatalf("ReadNV = %+v, want an empty payload at generation 2", read)
	}
	mustWriteNV(t, guard, nvHandleOne, "a2", "0123456789abcdef", 2)
	stats := guard.Stats()
	if stats.Defined != 1 || stats.Redefined != 1 || stats.Writes != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one redefine and two writes", stats)
	}
	if got := guard.Summary(); got != (impl.Summary{Indices: 1, Owners: 1, Bytes: 16, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want sixteen bytes after the redefine", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSetAuthAndLockIndex(t *testing.T) {
	guard := newNVGuard(t)
	mustDefineNV(t, guard, nvHandleOne, "o1", "a1", 8, 0x1, 0)
	auth, err := guard.SetAuth(nvHandleOne, "a1", "a1b", 1)
	if err != nil {
		t.Fatalf("SetAuth: %v", err)
	}
	if auth != (impl.AuthView{Handle: nvHandleOne, AuthID: "a1b", Generation: 1, Revision: 2}) {
		t.Fatalf("SetAuth = %+v, want the new authorization at revision 2", auth)
	}
	wantNVStrings(t, "AuthHistory()", guard.AuthHistory(nvHandleOne), []string{"a1"})
	locked, err := guard.LockNVIndex(nvHandleOne, "a1b", 1)
	if err != nil {
		t.Fatalf("LockNVIndex: %v", err)
	}
	if locked != (impl.LockView{Handle: nvHandleOne, Locked: true, Generation: 1, Revision: 3}) {
		t.Fatalf("LockNVIndex = %+v, want a locked index at revision 3", locked)
	}
	if _, err := guard.WriteNV(nvHandleOne, "a1b", "12345678", 1); !errors.Is(err, impl.ErrLocked) {
		t.Fatalf("WriteNV on a locked index = %v, want ErrLocked", err)
	}
	if _, err := guard.ReadNV(nvHandleOne, "a1b", 1); err != nil {
		t.Fatalf("ReadNV on a locked index: %v", err)
	}
	unlocked, err := guard.UnlockNVIndex(nvHandleOne, "a1b", 1)
	if err != nil {
		t.Fatalf("UnlockNVIndex: %v", err)
	}
	if unlocked != (impl.LockView{Handle: nvHandleOne, Locked: false, Generation: 1, Revision: 4}) {
		t.Fatalf("UnlockNVIndex = %+v, want an unlocked index at revision 4", unlocked)
	}
	mustWriteNV(t, guard, nvHandleOne, "a1b", "12345678", 1)
	stats := guard.Stats()
	if stats.AuthChanges != 1 || stats.Locks != 1 || stats.Unlocks != 1 || stats.Writes != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one authorization change, one lock and one unlock", stats)
	}
	if got := guard.Generation(); got != 5 {
		t.Fatalf("Generation() = %d, want 5", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestUndefineRetainsTombstone(t *testing.T) {
	guard := newNVGuard(t)
	mustDefineNV(t, guard, nvHandleOne, "o1", "a1", 8, 0x1, 0)
	mustDefineNV(t, guard, nvHandleTwo, "o1", "a2", 8, 0x2, 0)
	receipt, err := guard.UndefineNVIndex(nvHandleOne, "a1", 1)
	if err != nil {
		t.Fatalf("UndefineNVIndex: %v", err)
	}
	if receipt != (impl.UndefineReceipt{Handle: nvHandleOne, Generation: 1, Released: 8, Revision: 3}) {
		t.Fatalf("UndefineNVIndex = %+v, want eight bytes released at revision 3", receipt)
	}
	if got := guard.LastUndefine(); got != receipt {
		t.Fatalf("LastUndefine() = %+v, want %+v", got, receipt)
	}
	if view, ok := guard.Index(nvHandleOne); ok || view.Handle != 0 {
		t.Fatalf("Index(%#x) = %+v/%v, want it undefined", nvHandleOne, view, ok)
	}
	if got := guard.TombstoneCount(); got != 1 {
		t.Fatalf("TombstoneCount() = %d, want 1", got)
	}
	if generation, ok := guard.HandleGeneration(nvHandleOne); !ok || generation != 1 {
		t.Fatalf("HandleGeneration(%#x) = %d/%v, want the retained generation", nvHandleOne, generation, ok)
	}
	if _, err := guard.WriteNV(nvHandleOne, "a1", "12345678", 1); !errors.Is(err, impl.ErrUnknownIndex) {
		t.Fatalf("WriteNV on an undefined handle = %v, want ErrUnknownIndex", err)
	}
	if _, err := guard.UndefineNVIndex(nvHandleTwo, "a2", 1); err != nil {
		t.Fatalf("UndefineNVIndex(h2): %v", err)
	}
	if got := guard.TombstoneCount(); got != 2 {
		t.Fatalf("TombstoneCount() = %d, want 2", got)
	}
	stats := guard.Stats()
	if stats.Defined != 2 || stats.Undefined != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two definitions and two undefines", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSweepTombstonesKeepsNewest(t *testing.T) {
	guard := newNVGuard(t)
	for _, handle := range []uint32{nvHandleOne, nvHandleTwo, nvHandleThree} {
		mustDefineNV(t, guard, handle, "o1", "a1", 8, 0x1, 0)
	}
	for _, handle := range []uint32{nvHandleOne, nvHandleTwo} {
		if _, err := guard.UndefineNVIndex(handle, "a1", 1); err != nil {
			t.Fatalf("UndefineNVIndex(%#x): %v", handle, err)
		}
	}
	if got := guard.TombstoneCount(); got != 2 {
		t.Fatalf("TombstoneCount() = %d, want 2", got)
	}
	report, err := guard.SweepTombstones(1)
	if err != nil {
		t.Fatalf("SweepTombstones(1): %v", err)
	}
	checkNVScan(t, report.Scanned, testNVConfig().MaxScan)
	report.Scanned = 0
	if report != (impl.SweepReport{Swept: 1, Remaining: 1, Revision: 6}) {
		t.Fatalf("SweepTombstones(1) = %+v, want one tombstone dropped at revision 6", report)
	}
	if got := guard.LastSweep(); got != report {
		t.Fatalf("LastSweep() = %+v, want %+v", got, report)
	}
	if got := guard.TombstoneCount(); got != 1 {
		t.Fatalf("TombstoneCount() = %d, want 1", got)
	}
	if _, ok := guard.HandleGeneration(nvHandleOne); ok {
		t.Fatalf("HandleGeneration(%#x) still reported after the sweep", nvHandleOne)
	}
	if generation, ok := guard.HandleGeneration(nvHandleTwo); !ok || generation != 1 {
		t.Fatalf("HandleGeneration(%#x) = %d/%v, want the newest tombstone kept", nvHandleTwo, generation, ok)
	}
	again, err := guard.SweepTombstones(2)
	if err != nil {
		t.Fatalf("SweepTombstones(2): %v", err)
	}
	checkNVScan(t, again.Scanned, testNVConfig().MaxScan)
	again.Scanned = 0
	if again != (impl.SweepReport{Remaining: 1, Revision: 6}) {
		t.Fatalf("SweepTombstones(2) = %+v, want no change at revision 6", again)
	}
	stats := guard.Stats()
	if stats.Sweeps != 1 || stats.Defined != 3 || stats.Undefined != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one effective sweep", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadDefineArguments(t *testing.T) {
	guard := newNVGuard(t)
	if _, err := guard.DefineNVIndex(0, "o1", "a1", 8, 0x1, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DefineNVIndex with a zero handle = %v, want ErrArgument", err)
	}
	if _, err := guard.DefineNVIndex(nvHandleOne, "", "a1", 8, 0x1, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DefineNVIndex with an empty owner = %v, want ErrArgument", err)
	}
	if _, err := guard.DefineNVIndex(nvHandleOne, "o1", "", 8, 0x1, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DefineNVIndex with an empty authorization = %v, want ErrArgument", err)
	}
	if _, err := guard.DefineNVIndex(nvHandleOne, "o1", "a1", 0, 0x1, 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("DefineNVIndex with a zero size = %v, want ErrArgument", err)
	}
	if _, err := guard.DefineNVIndex(nvHandleOne, "o1", "a1", 17, 0x1, 0); !errors.Is(err, impl.ErrIndexBytes) {
		t.Fatalf("DefineNVIndex past the per-index bound = %v, want ErrIndexBytes", err)
	}
	if _, err := guard.DefineNVIndex(nvHandleOne, "o1", "a1", 8, 0x1, 1); !errors.Is(err, impl.ErrGeneration) {
		t.Fatalf("DefineNVIndex with a generation for a fresh handle = %v, want ErrGeneration", err)
	}
	mustDefineNV(t, guard, nvHandleOne, "o1", "a1", 8, 0x1, 0)
	if _, err := guard.DefineNVIndex(nvHandleOne, "o1", "a2", 8, 0x2, 0); !errors.Is(err, impl.ErrDuplicateIndex) {
		t.Fatalf("repeated DefineNVIndex = %v, want ErrDuplicateIndex", err)
	}
	if _, err := guard.WriteNV(nvHandleTwo, "a1", "12345678", 1); !errors.Is(err, impl.ErrUnknownIndex) {
		t.Fatalf("WriteNV on an unknown handle = %v, want ErrUnknownIndex", err)
	}
	if got := guard.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if got := guard.IndexCount(); got != 1 {
		t.Fatalf("IndexCount() = %d, want the accepted index only", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadAuthGenerationAndSize(t *testing.T) {
	guard := newNVGuard(t)
	mustDefineNV(t, guard, nvHandleOne, "o1", "a1", 8, 0x1, 0)
	if _, err := guard.WriteNV(nvHandleOne, "other", "12345678", 1); !errors.Is(err, impl.ErrAuthMismatch) {
		t.Fatalf("WriteNV with another authorization = %v, want ErrAuthMismatch", err)
	}
	if _, err := guard.WriteNV(nvHandleOne, "a1", "12345678", 2); !errors.Is(err, impl.ErrGeneration) {
		t.Fatalf("WriteNV with a future generation = %v, want ErrGeneration", err)
	}
	if _, err := guard.WriteNV(nvHandleOne, "a1", "1234567", 1); !errors.Is(err, impl.ErrSizeMismatch) {
		t.Fatalf("WriteNV with a short payload = %v, want ErrSizeMismatch", err)
	}
	if _, err := guard.ReadNV(nvHandleOne, "other", 1); !errors.Is(err, impl.ErrAuthMismatch) {
		t.Fatalf("ReadNV with another authorization = %v, want ErrAuthMismatch", err)
	}
	if _, err := guard.ReadNV(nvHandleOne, "a1", 2); !errors.Is(err, impl.ErrGeneration) {
		t.Fatalf("ReadNV with a future generation = %v, want ErrGeneration", err)
	}
	if _, err := guard.UndefineNVIndex(nvHandleOne, "other", 1); !errors.Is(err, impl.ErrAuthMismatch) {
		t.Fatalf("UndefineNVIndex with another authorization = %v, want ErrAuthMismatch", err)
	}
	if view, ok := guard.Index(nvHandleOne); !ok || view.Generation != 1 || view.Bytes != 0 {
		t.Fatalf("Index() = %+v/%v, want the rejected writes to leave it untouched", view, ok)
	}
	if got := guard.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := guard.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want rejected writes to leave it at 1", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadRedefineAndUndefine(t *testing.T) {
	guard := newNVGuard(t)
	mustDefineNV(t, guard, nvHandleOne, "o1", "a1", 8, 0x1, 0)
	if _, err := guard.RedefineNVIndex(nvHandleOne, "o1", "other", 8, 0x2, 1); !errors.Is(err, impl.ErrAuthMismatch) {
		t.Fatalf("RedefineNVIndex with another authorization = %v, want ErrAuthMismatch", err)
	}
	if _, err := guard.RedefineNVIndex(nvHandleOne, "o1", "a1", 8, 0x2, 2); !errors.Is(err, impl.ErrGeneration) {
		t.Fatalf("RedefineNVIndex with a future generation = %v, want ErrGeneration", err)
	}
	if _, err := guard.RedefineNVIndex(nvHandleOne, "o1", "a1", 0, 0x2, 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RedefineNVIndex with a zero size = %v, want ErrArgument", err)
	}
	if _, err := guard.RedefineNVIndex(nvHandleOne, "o1", "a1", 17, 0x2, 1); !errors.Is(err, impl.ErrIndexBytes) {
		t.Fatalf("RedefineNVIndex past the per-index bound = %v, want ErrIndexBytes", err)
	}
	if _, err := guard.UndefineNVIndex(nvHandleOne, "a1", 2); !errors.Is(err, impl.ErrGeneration) {
		t.Fatalf("UndefineNVIndex with a future generation = %v, want ErrGeneration", err)
	}
	if _, err := guard.UndefineNVIndex(nvHandleOne, "other", 1); !errors.Is(err, impl.ErrAuthMismatch) {
		t.Fatalf("UndefineNVIndex with another authorization = %v, want ErrAuthMismatch", err)
	}
	if _, err := guard.UndefineNVIndex(nvHandleOne, "a1", 1); err != nil {
		t.Fatalf("UndefineNVIndex: %v", err)
	}
	if _, err := guard.WriteNV(nvHandleOne, "a1", "12345678", 1); !errors.Is(err, impl.ErrUnknownIndex) {
		t.Fatalf("WriteNV after the undefine = %v, want ErrUnknownIndex", err)
	}
	if _, err := guard.RedefineNVIndex(nvHandleOne, "o1", "a1", 8, 0x2, 1); !errors.Is(err, impl.ErrUnknownIndex) {
		t.Fatalf("RedefineNVIndex on an undefined handle = %v, want ErrUnknownIndex", err)
	}
	if got := guard.Stats().Rejected; got != 8 {
		t.Fatalf("Stats().Rejected = %d, want 8", got)
	}
	if got := guard.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestIndexAndTotalQuotas(t *testing.T) {
	small := impl.NewNVIndexGuard(impl.Config{
		MaxIndices:     2,
		MaxIndexBytes:  16,
		MaxTotalBytes:  64,
		MaxTombstones:  4,
		MaxAuthHistory: 3,
		MaxScan:        32,
	})
	mustDefineNV(t, small, nvHandleOne, "o1", "a1", 8, 0x1, 0)
	mustDefineNV(t, small, nvHandleTwo, "o1", "a2", 8, 0x2, 0)
	if _, err := small.DefineNVIndex(nvHandleThree, "o1", "a3", 8, 0x3, 0); !errors.Is(err, impl.ErrIndexLimit) {
		t.Fatalf("DefineNVIndex past the index capacity = %v, want ErrIndexLimit", err)
	}
	bytes := impl.NewNVIndexGuard(impl.Config{
		MaxIndices:     4,
		MaxIndexBytes:  16,
		MaxTotalBytes:  24,
		MaxTombstones:  4,
		MaxAuthHistory: 3,
		MaxScan:        32,
	})
	mustDefineNV(t, bytes, nvHandleOne, "o1", "a1", 16, 0x1, 0)
	mustDefineNV(t, bytes, nvHandleTwo, "o1", "a2", 8, 0x2, 0)
	if _, err := bytes.DefineNVIndex(nvHandleThree, "o1", "a3", 1, 0x3, 0); !errors.Is(err, impl.ErrTotalBytes) {
		t.Fatalf("DefineNVIndex past the total space = %v, want ErrTotalBytes", err)
	}
	if _, err := bytes.DefineNVIndex(nvHandleFour, "o1", "a4", 17, 0x4, 0); !errors.Is(err, impl.ErrIndexBytes) {
		t.Fatalf("DefineNVIndex past the per-index bound = %v, want ErrIndexBytes", err)
	}
	if _, err := bytes.UndefineNVIndex(nvHandleTwo, "a2", 1); err != nil {
		t.Fatalf("UndefineNVIndex: %v", err)
	}
	mustDefineNV(t, bytes, nvHandleThree, "o1", "a3", 8, 0x3, 0)
	tightIndices := bytes.Config()
	tightIndices.MaxIndices = 1
	if err := bytes.Configure(tightIndices); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the index count = %v, want ErrConfig", err)
	}
	tightBytes := bytes.Config()
	tightBytes.MaxTotalBytes = 16
	if err := bytes.Configure(tightBytes); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the byte usage = %v, want ErrConfig", err)
	}
	tightIndexSize := bytes.Config()
	tightIndexSize.MaxIndexBytes = 8
	if err := bytes.Configure(tightIndexSize); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below an existing index size = %v, want ErrConfig", err)
	}
	if got := bytes.Summary(); got != (impl.Summary{
		Indices: 2, Tombstones: 1, Owners: 1, Bytes: 24, Locked: 0, Revision: 4,
	}) {
		t.Fatalf("Summary() = %+v, want two indices over twenty-four bytes", got)
	}
	stats := small.Stats()
	if stats.Defined != 2 || stats.Rejected != 1 {
		t.Fatalf("small Stats() = %+v, want two definitions and one rejection", stats)
	}
	stats = bytes.Stats()
	if stats.Defined != 3 || stats.Undefined != 1 || stats.Rejected != 5 {
		t.Fatalf("bytes Stats() = %+v, want three definitions and five rejections", stats)
	}
	if err := small.Validate(); err != nil {
		t.Fatalf("small Validate(): %v", err)
	}
	if err := bytes.Validate(); err != nil {
		t.Fatalf("bytes Validate(): %v", err)
	}
}

func TestOwnerQuotaAccounting(t *testing.T) {
	cfg := impl.Config{
		MaxIndices:     4,
		MaxIndexBytes:  64,
		MaxTotalBytes:  128,
		MaxTombstones:  4,
		MaxAuthHistory: 3,
		MaxScan:        32,
	}
	guard := impl.NewNVIndexGuard(cfg)
	if err := guard.SetOwnerQuota("o1", 64); err != nil {
		t.Fatalf("SetOwnerQuota: %v", err)
	}
	if view, ok := guard.Owner("o1"); !ok || view != (impl.OwnerView{
		Owner: "o1", Indices: 0, Bytes: 0, Quota: 64, Revision: 0,
	}) {
		t.Fatalf("Owner(o1) = %+v/%v, want an empty owner with a quota", view, ok)
	}
	mustDefineNV(t, guard, nvHandleOne, "o1", "a1", 48, 0x1, 0)
	if _, err := guard.DefineNVIndex(nvHandleTwo, "o1", "a2", 32, 0x2, 0); !errors.Is(err, impl.ErrOwnerQuota) {
		t.Fatalf("DefineNVIndex past the owner quota = %v, want ErrOwnerQuota", err)
	}
	mustDefineNV(t, guard, nvHandleTwo, "o2", "a2", 32, 0x2, 0)
	if view, ok := guard.Owner("o1"); !ok || view != (impl.OwnerView{
		Owner: "o1", Indices: 1, Bytes: 48, Quota: 64, Revision: 1,
	}) {
		t.Fatalf("Owner(o1) = %+v/%v, want forty-eight bytes used", view, ok)
	}
	if view, ok := guard.Owner("o2"); !ok || view != (impl.OwnerView{
		Owner: "o2", Indices: 1, Bytes: 32, Quota: 128, Revision: 2,
	}) {
		t.Fatalf("Owner(o2) = %+v/%v, want the default quota", view, ok)
	}
	if err := guard.SetOwnerQuota("o1", 32); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("SetOwnerQuota below the current usage = %v, want ErrConfig", err)
	}
	if err := guard.SetOwnerQuota("", 10); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SetOwnerQuota with an empty owner = %v, want ErrArgument", err)
	}
	wantNVStrings(t, "Owners()", guard.Owners(), []string{"o1", "o2"})
	if got := guard.OwnerCount(); got != 2 {
		t.Fatalf("OwnerCount() = %d, want 2", got)
	}
	stats := guard.Stats()
	if stats.Defined != 2 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want two definitions and three rejections", stats)
	}
	if got := guard.Summary(); got != (impl.Summary{Indices: 2, Owners: 2, Bytes: 80, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want two owners over eighty bytes", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsIndices(t *testing.T) {
	source := newNVGuard(t)
	mustDefineNV(t, source, nvHandleOne, "o1", "a1", 8, 0x1, 0)
	mustWriteNV(t, source, nvHandleOne, "a1", "12345678", 1)
	auth, err := source.SetAuth(nvHandleOne, "a1", "a1b", 1)
	if err != nil {
		t.Fatalf("SetAuth: %v", err)
	}
	if auth.Revision != 3 {
		t.Fatalf("SetAuth = %+v, want revision 3", auth)
	}
	mustDefineNV(t, source, nvHandleTwo, "o2", "a2", 4, 0x2, 0)
	if _, err := source.LockNVIndex(nvHandleOne, "a1b", 1); err != nil {
		t.Fatalf("LockNVIndex: %v", err)
	}
	if got := source.Generation(); got != 5 {
		t.Fatalf("Generation() before the snapshot = %d, want 5", got)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewNVIndexGuard(impl.Config{
		MaxIndices:     8,
		MaxIndexBytes:  32,
		MaxTotalBytes:  256,
		MaxTombstones:  8,
		MaxAuthHistory: 5,
		MaxScan:        48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testNVConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testNVConfig())
	}
	if got := fresh.Generation(); got != 5 {
		t.Fatalf("Generation() after restore = %d, want 5", got)
	}
	wantNVHandles(t, "Indices() after restore", fresh.Indices(), []uint32{nvHandleOne, nvHandleTwo})
	if view, ok := fresh.Index(nvHandleOne); !ok || view != (impl.IndexView{
		Handle: nvHandleOne, Owner: "o1", AuthID: "a1b", Size: 8, Attributes: 0x1,
		Generation: 1, Locked: true, Bytes: 8, Revision: 5,
	}) {
		t.Fatalf("Index() after restore = %+v/%v, want the locked index", view, ok)
	}
	if view := mustReadNV(t, fresh, nvHandleOne, "a1b", 1); view.Payload != "12345678" || view.Revision != 5 {
		t.Fatalf("ReadNV after restore = %+v, want the restored payload", view)
	}
	wantNVStrings(t, "AuthHistory() after restore", fresh.AuthHistory(nvHandleOne), []string{"a1"})
	if view, ok := fresh.Owner("o2"); !ok || view.Bytes != 4 || view.Quota != testNVConfig().MaxTotalBytes {
		t.Fatalf("Owner(o2) after restore = %+v/%v, want four bytes", view, ok)
	}
	if got := fresh.Summary(); got != (impl.Summary{
		Indices: 2, Tombstones: 0, Owners: 2, Bytes: 12, Locked: 1, Revision: 5,
	}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	unlocked, err := fresh.UnlockNVIndex(nvHandleOne, "a1b", 1)
	if err != nil {
		t.Fatalf("UnlockNVIndex: %v", err)
	}
	if unlocked.Revision != 6 {
		t.Fatalf("UnlockNVIndex = %+v, want revision 6", unlocked)
	}
	for i, malformed := range [][]byte{nil, []byte("not-a-nv-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(malformed); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(malformed), err)
		}
		if got := fresh.Generation(); got != 6 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 6", i, got)
		}
		if view, ok := fresh.Index(nvHandleOne); !ok || view.Locked {
			t.Fatalf("Index() after rejected payload %d = %+v/%v, want it unlocked", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConcurrentWritesOnDistinctIndices(t *testing.T) {
	cfg := impl.Config{
		MaxIndices:     6,
		MaxIndexBytes:  8,
		MaxTotalBytes:  64,
		MaxTombstones:  4,
		MaxAuthHistory: 2,
		MaxScan:        32,
	}
	guard := impl.NewNVIndexGuard(cfg)
	handles := []uint32{0x01500020, 0x01500021, 0x01500022, 0x01500023, 0x01500024, 0x01500025}
	for i, handle := range handles {
		mustDefineNV(t, guard, handle, "o1", "auth-"+string(rune('a'+i)), 8, 0x1, 0)
	}
	failures := make(chan error, len(handles))
	var wg sync.WaitGroup
	for i, handle := range handles {
		wg.Add(1)
		go func(handle uint32, authID string) {
			defer wg.Done()
			if _, err := guard.WriteNV(handle, authID, "parallel", 1); err != nil {
				failures <- err
			}
		}(handle, "auth-"+string(rune('a'+i)))
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("WriteNV: %v", err)
	}
	reads := make(chan error, len(handles))
	var readWG sync.WaitGroup
	for i, handle := range handles {
		readWG.Add(1)
		go func(handle uint32, authID string) {
			defer readWG.Done()
			view, err := guard.ReadNV(handle, authID, 1)
			if err != nil {
				reads <- err
				return
			}
			if view.Payload != "parallel" {
				reads <- errors.New("payload mismatch")
			}
		}(handle, "auth-"+string(rune('a'+i)))
	}
	readWG.Wait()
	close(reads)
	for err := range reads {
		t.Fatalf("ReadNV: %v", err)
	}
	if got := guard.Summary(); got != (impl.Summary{Indices: 6, Owners: 1, Bytes: 48, Revision: 12}) {
		t.Fatalf("Summary() = %+v, want six written indices", got)
	}
	stats := guard.Stats()
	if stats.Defined != 6 || stats.Writes != 6 || stats.Reads != 6 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want six parallel writes and reads", stats)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRedefineAuthAndUndefineKeepLedgerAligned(t *testing.T) {
	guard := newNVGuard(t)
	mustDefineNV(t, guard, nvHandleOne, "o1", "a1", 8, 0x1, 0)
	mustDefineNV(t, guard, nvHandleTwo, "o1", "a2", 4, 0x2, 0)
	mustRedefineNV(t, guard, nvHandleOne, "o1", "a1b", 16, 0x3, 1)
	if _, err := guard.SetAuth(nvHandleTwo, "a2", "a2b", 1); err != nil {
		t.Fatalf("SetAuth: %v", err)
	}
	if _, err := guard.LockNVIndex(nvHandleOne, "a1b", 2); err != nil {
		t.Fatalf("LockNVIndex: %v", err)
	}
	mustWriteNV(t, guard, nvHandleTwo, "a2b", "abcd", 1)
	mustReadNV(t, guard, nvHandleTwo, "a2b", 1)
	if _, err := guard.UndefineNVIndex(nvHandleTwo, "a2b", 1); err != nil {
		t.Fatalf("UndefineNVIndex: %v", err)
	}
	mustDefineNV(t, guard, nvHandleThree, "o1", "a3", 8, 0x4, 0)
	if view, ok := guard.Index(nvHandleOne); !ok || view.Generation != 2 || !view.Locked || view.Bytes != 0 {
		t.Fatalf("Index(h1) = %+v/%v, want the redefined locked index", view, ok)
	}
	if generation, ok := guard.HandleGeneration(nvHandleTwo); !ok || generation != 1 {
		t.Fatalf("HandleGeneration(h2) = %d/%v, want the tombstone generation", generation, ok)
	}
	if got := guard.Summary(); got != (impl.Summary{
		Indices: 2, Tombstones: 1, Owners: 1, Bytes: 24, Locked: 1, Revision: 8,
	}) {
		t.Fatalf("Summary() = %+v, want two indices and one tombstone", got)
	}
	stats := guard.Stats()
	if stats.Defined != 3 || stats.Redefined != 1 || stats.Undefined != 1 || stats.Writes != 1 ||
		stats.Reads != 1 || stats.AuthChanges != 1 || stats.Locks != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want one redefine and one undefine", stats)
	}
	if got := guard.Generation(); got != 8 {
		t.Fatalf("Generation() = %d, want 8", got)
	}
	if err := guard.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
