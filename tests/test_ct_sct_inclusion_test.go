package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-ct-sct-inclusion"
)

func testCTConfig() impl.CTConfig {
	return impl.CTConfig{
		MaxLogs:        4,
		MaxSCTs:        8,
		MaxProofHashes: 4,
		MaxTreeSize:    1000,
	}
}

func registerTestLog(t *testing.T, v *impl.TransparencyVerifier, logID string) impl.LogView {
	t.Helper()
	view, err := v.RegisterLog(logID)
	if err != nil {
		t.Fatalf("RegisterLog(%q) failed: %v", logID, err)
	}
	return view
}

func acceptTestHead(t *testing.T, v *impl.TransparencyVerifier, logID string, size int) impl.TreeHeadView {
	t.Helper()
	head, err := v.AcceptTreeHead(logID, size, "root-hash")
	if err != nil {
		t.Fatalf("AcceptTreeHead(%q, %d) failed: %v", logID, size, err)
	}
	return head
}

func submitTestSCT(t *testing.T, v *impl.TransparencyVerifier, id, logID string, treeSize int) impl.SCTView {
	t.Helper()
	view, err := v.SubmitSCT(impl.SCT{
		SCTID:         id,
		LogID:         logID,
		LeafHash:      "leaf-" + id,
		TreeSize:      treeSize,
		KeyGeneration: 1,
		Proof:         []string{"h1", "h2"},
	})
	if err != nil {
		t.Fatalf("SubmitSCT(%q) failed: %v", id, err)
	}
	return view
}

func TestConfigureAppliesCTBounds(t *testing.T) {
	v := impl.NewTransparencyVerifier(testCTConfig())
	next := impl.CTConfig{
		MaxLogs:        8,
		MaxSCTs:        16,
		MaxProofHashes: 6,
		MaxTreeSize:    5000,
	}
	if err := v.Configure(next); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}
	if got := v.Config(); got != next {
		t.Fatalf("Config() = %+v, want %+v", got, next)
	}
	for i := 0; i < 6; i++ {
		registerTestLog(t, v, fmt.Sprintf("log-%d", i))
	}
	if stats := v.Stats(); stats.Logs != 6 || stats.ActiveLogs != 6 {
		t.Fatalf("stats = %+v, want six active logs", stats)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	v := impl.NewTransparencyVerifier(testCTConfig())
	cases := []impl.CTConfig{
		{MaxLogs: 0, MaxSCTs: 8, MaxProofHashes: 4, MaxTreeSize: 1000},
		{MaxLogs: 4, MaxSCTs: 0, MaxProofHashes: 4, MaxTreeSize: 1000},
		{MaxLogs: 4, MaxSCTs: 8, MaxProofHashes: 0, MaxTreeSize: 1000},
		{MaxLogs: 4, MaxSCTs: 8, MaxProofHashes: 4, MaxTreeSize: 0},
	}
	for i, cfg := range cases {
		if err := v.Configure(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: Configure(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := v.Config(); got != testCTConfig() {
		t.Fatalf("Config() = %+v, want the original bounds", got)
	}
}

func TestRegisterLogRejectsEmptyIdentifier(t *testing.T) {
	v := impl.NewTransparencyVerifier(testCTConfig())
	if _, err := v.RegisterLog(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty log error = %v, want ErrInvalidArgument", err)
	}
	registerTestLog(t, v, "log-1")
	if _, err := v.RegisterLog("log-1"); !errors.Is(err, impl.ErrLogExists) {
		t.Fatalf("duplicate log error = %v, want ErrLogExists", err)
	}
	if _, err := v.SubmitSCT(impl.SCT{SCTID: "sct-x", LogID: "missing", LeafHash: "leaf", TreeSize: 1, KeyGeneration: 1, Proof: []string{"h"}}); !errors.Is(err, impl.ErrLogUnknown) {
		t.Fatalf("unknown log error = %v, want ErrLogUnknown", err)
	}
	if stats := v.Stats(); stats.Logs != 1 || stats.SCTs != 0 {
		t.Fatalf("stats = %+v, want one log and no timestamps", stats)
	}
}

func TestRegisterLogRecordsTreeHead(t *testing.T) {
	v := impl.NewTransparencyVerifier(testCTConfig())
	view := registerTestLog(t, v, "log-1")
	if view.LogID != "log-1" || view.Status != impl.LogActive || view.TreeSize != 0 || view.SCTs != 0 || view.KeyRotations != 0 {
		t.Fatalf("log view = %+v, want an empty active log", view)
	}
	head := acceptTestHead(t, v, "log-1", 100)
	if head.LogID != "log-1" || head.TreeSize != 100 || head.RootHash != "root-hash" || !head.Accepted {
		t.Fatalf("tree head = %+v, want the accepted 100-leaf head", head)
	}
	if stored, ok := v.TreeHead("log-1"); !ok || stored.TreeSize != 100 {
		t.Fatalf("TreeHead = %+v/%v, want the 100-leaf head", stored, ok)
	}
	if stored, ok := v.Log("log-1"); !ok || stored.TreeSize != 100 {
		t.Fatalf("Log = %+v/%v, want tree size 100", stored, ok)
	}
	if heads := v.TreeHeads(); len(heads) != 1 || heads[0].TreeSize != 100 {
		t.Fatalf("TreeHeads = %+v, want the accepted head", heads)
	}
}

func TestAcceptTreeHeadAdvancesSize(t *testing.T) {
	v := impl.NewTransparencyVerifier(testCTConfig())
	registerTestLog(t, v, "log-1")
	acceptTestHead(t, v, "log-1", 100)
	advanced, err := v.AcceptTreeHead("log-1", 120, "root-hash-2")
	if err != nil {
		t.Fatalf("AcceptTreeHead failed: %v", err)
	}
	if advanced.TreeSize != 120 || advanced.RootHash != "root-hash-2" {
		t.Fatalf("tree head = %+v, want the 120-leaf head", advanced)
	}
	if stored, ok := v.TreeHead("log-1"); !ok || stored.TreeSize != 120 {
		t.Fatalf("TreeHead = %+v/%v, want the advanced head", stored, ok)
	}
	if stored, ok := v.Log("log-1"); !ok || stored.TreeSize != 120 {
		t.Fatalf("Log = %+v/%v, want tree size 120", stored, ok)
	}
}

func TestSubmitSCTAssignsLeafIndex(t *testing.T) {
	v := impl.NewTransparencyVerifier(testCTConfig())
	registerTestLog(t, v, "log-1")
	acceptTestHead(t, v, "log-1", 100)
	first := submitTestSCT(t, v, "sct-1", "log-1", 100)
	if first.SCTID != "sct-1" || first.LogID != "log-1" || first.LeafIndex != 1 || first.TreeSize != 100 || first.State != impl.SCTVerified {
		t.Fatalf("timestamp = %+v, want the first verified leaf", first)
	}
	second := submitTestSCT(t, v, "sct-2", "log-1", 100)
	if second.LeafIndex != 2 {
		t.Fatalf("second leaf index = %d, want 2", second.LeafIndex)
	}
	if stored, ok := v.SCTView("sct-1"); !ok || stored.LeafIndex != 1 {
		t.Fatalf("SCTView = %+v/%v, want the first timestamp", stored, ok)
	}
	if count := v.SCTsOf("log-1"); count != 2 {
		t.Fatalf("SCTsOf = %d, want 2", count)
	}
	if count := v.SCTCount(); count != 2 {
		t.Fatalf("SCTCount = %d, want 2", count)
	}
	if stats := v.Stats(); stats.Verified != 2 || stats.SCTs != 2 {
		t.Fatalf("stats = %+v, want two verified timestamps", stats)
	}
}

func TestVerifyInclusionAcceptsProof(t *testing.T) {
	v := impl.NewTransparencyVerifier(testCTConfig())
	registerTestLog(t, v, "log-1")
	acceptTestHead(t, v, "log-1", 100)
	submitTestSCT(t, v, "sct-1", "log-1", 100)
	ok, err := v.VerifyInclusion("sct-1", []string{"h1", "h2"})
	if err != nil {
		t.Fatalf("VerifyInclusion failed: %v", err)
	}
	if !ok {
		t.Fatalf("VerifyInclusion = false, want a valid proof")
	}
	if count, ok := v.ProofHashes("sct-1"); !ok || count != 2 {
		t.Fatalf("ProofHashes = %d/%v, want 2", count, ok)
	}
	if index, ok := v.LeafIndex("sct-1"); !ok || index != 1 {
		t.Fatalf("LeafIndex = %d/%v, want 1", index, ok)
	}
}

func TestSubmitSCTRejectsRetiredLog(t *testing.T) {
	v := impl.NewTransparencyVerifier(testCTConfig())
	registerTestLog(t, v, "log-1")
	acceptTestHead(t, v, "log-1", 100)
	if _, err := v.RetireLog("log-1"); err != nil {
		t.Fatalf("RetireLog failed: %v", err)
	}
	if _, err := v.SubmitSCT(impl.SCT{SCTID: "sct-1", LogID: "log-1", LeafHash: "leaf", TreeSize: 100, KeyGeneration: 1, Proof: []string{"h"}}); !errors.Is(err, impl.ErrLogRetired) {
		t.Fatalf("retired log error = %v, want ErrLogRetired", err)
	}
	if view, ok := v.Log("log-1"); !ok || view.Status != impl.LogRetired {
		t.Fatalf("Log = %+v/%v, want the retired log", view, ok)
	}
	if count := v.SCTCount(); count != 0 {
		t.Fatalf("SCTCount = %d, want 0", count)
	}
}

func TestSubmitSCTRejectsStaleKey(t *testing.T) {
	v := impl.NewTransparencyVerifier(testCTConfig())
	registerTestLog(t, v, "log-1")
	acceptTestHead(t, v, "log-1", 100)
	if _, err := v.RotateLogKey("log-1"); err != nil {
		t.Fatalf("RotateLogKey failed: %v", err)
	}
	if _, err := v.SubmitSCT(impl.SCT{SCTID: "sct-old", LogID: "log-1", LeafHash: "leaf", TreeSize: 100, KeyGeneration: 1, Proof: []string{"h"}}); !errors.Is(err, impl.ErrStaleKey) {
		t.Fatalf("stale key error = %v, want ErrStaleKey", err)
	}
	if _, err := v.SubmitSCT(impl.SCT{SCTID: "sct-new", LogID: "log-1", LeafHash: "leaf", TreeSize: 100, KeyGeneration: 2, Proof: []string{"h"}}); err != nil {
		t.Fatalf("SubmitSCT with the current key failed: %v", err)
	}
	if view, ok := v.Log("log-1"); !ok || view.KeyRotations != 1 {
		t.Fatalf("Log = %+v/%v, want one key rotation", view, ok)
	}
}

func TestAcceptTreeHeadRejectsRollback(t *testing.T) {
	v := impl.NewTransparencyVerifier(testCTConfig())
	registerTestLog(t, v, "log-1")
	acceptTestHead(t, v, "log-1", 100)
	if _, err := v.AcceptTreeHead("log-1", 90, "root-old"); !errors.Is(err, impl.ErrTreeRollback) {
		t.Fatalf("rollback error = %v, want ErrTreeRollback", err)
	}
	if stored, ok := v.TreeHead("log-1"); !ok || stored.TreeSize != 100 {
		t.Fatalf("TreeHead = %+v/%v, want the 100-leaf head", stored, ok)
	}
	if stats := v.Stats(); stats.Rollbacks != 1 {
		t.Fatalf("stats = %+v, want one rollback rejection", stats)
	}
}

func TestLogCapEnforced(t *testing.T) {
	cfg := testCTConfig()
	cfg.MaxLogs = 2
	v := impl.NewTransparencyVerifier(cfg)
	registerTestLog(t, v, "log-1")
	registerTestLog(t, v, "log-2")
	if _, err := v.RegisterLog("log-3"); !errors.Is(err, impl.ErrLogCap) {
		t.Fatalf("over log cap error = %v, want ErrLogCap", err)
	}
	if err := v.RemoveLog("log-1"); err != nil {
		t.Fatalf("RemoveLog failed: %v", err)
	}
	if _, err := v.RegisterLog("log-3"); err != nil {
		t.Fatalf("RegisterLog after release failed: %v", err)
	}
	if stats := v.Stats(); stats.Logs != 2 || stats.ActiveLogs != 2 {
		t.Fatalf("stats = %+v, want two active logs", stats)
	}
}

func TestSCTCapEnforced(t *testing.T) {
	cfg := testCTConfig()
	cfg.MaxSCTs = 2
	v := impl.NewTransparencyVerifier(cfg)
	registerTestLog(t, v, "log-1")
	acceptTestHead(t, v, "log-1", 100)
	submitTestSCT(t, v, "sct-1", "log-1", 100)
	submitTestSCT(t, v, "sct-2", "log-1", 100)
	if _, err := v.SubmitSCT(impl.SCT{SCTID: "sct-3", LogID: "log-1", LeafHash: "leaf", TreeSize: 100, KeyGeneration: 1, Proof: []string{"h"}}); !errors.Is(err, impl.ErrSCTCap) {
		t.Fatalf("over timestamp cap error = %v, want ErrSCTCap", err)
	}
	if count := v.SCTCount(); count != 2 {
		t.Fatalf("SCTCount = %d, want 2", count)
	}
}

func TestSnapshotRestoresLogsAndSCTs(t *testing.T) {
	v := impl.NewTransparencyVerifier(testCTConfig())
	registerTestLog(t, v, "log-1")
	acceptTestHead(t, v, "log-1", 100)
	submitTestSCT(t, v, "sct-1", "log-1", 100)
	if _, err := v.VerifyInclusion("sct-1", []string{"h1", "h2"}); err != nil {
		t.Fatalf("VerifyInclusion failed: %v", err)
	}
	data, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewTransparencyVerifier(testCTConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if view, ok := restored.Log("log-1"); !ok || view.TreeSize != 100 || view.SCTs != 1 {
		t.Fatalf("restored log = %+v/%v, want tree size 100 and one timestamp", view, ok)
	}
	if index, ok := restored.LeafIndex("sct-1"); !ok || index != 1 {
		t.Fatalf("restored leaf index = %d/%v, want 1", index, ok)
	}
	if ok, err := restored.VerifyInclusion("sct-1", []string{"h1", "h2"}); err != nil || !ok {
		t.Fatalf("VerifyInclusion after restore = %v/%v, want true", ok, err)
	}
	submitTestSCT(t, restored, "sct-2", "log-1", 100)
	if count := restored.SCTCount(); count != 2 {
		t.Fatalf("SCTCount = %d, want 2", count)
	}
	if stored, ok := restored.SCTView("sct-2"); !ok || stored.LeafIndex != 2 {
		t.Fatalf("second timestamp = %+v/%v, want leaf index 2", stored, ok)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	v := impl.NewTransparencyVerifier(testCTConfig())
	registerTestLog(t, v, "log-1")
	acceptTestHead(t, v, "log-1", 100)
	submitTestSCT(t, v, "sct-1", "log-1", 100)
	data, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := v.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := v.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := v.Restore([]byte("{not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage snapshot error = %v, want ErrBadSnapshot", err)
	}
	if view, ok := v.Log("log-1"); !ok || view.TreeSize != 100 || view.SCTs != 1 {
		t.Fatalf("log after rejected restores = %+v/%v, want the untouched log", view, ok)
	}
	if count := v.SCTCount(); count != 1 {
		t.Fatalf("SCTCount = %d, want 1", count)
	}
}

func TestConcurrentDistinctSCTsVerified(t *testing.T) {
	cfg := testCTConfig()
	cfg.MaxSCTs = 16
	v := impl.NewTransparencyVerifier(cfg)
	registerTestLog(t, v, "log-1")
	acceptTestHead(t, v, "log-1", 100)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = v.SubmitSCT(impl.SCT{
				SCTID:         fmt.Sprintf("sct-%02d", i),
				LogID:         "log-1",
				LeafHash:      fmt.Sprintf("leaf-%02d", i),
				TreeSize:      100,
				KeyGeneration: 1,
				Proof:         []string{"h1"},
			})
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("submit %d failed: %v", i, err)
		}
	}
	if stats := v.Stats(); stats.Verified != workers || stats.SCTs != workers {
		t.Fatalf("stats = %+v, want %d verified timestamps", stats, workers)
	}
	for i := 0; i < workers; i++ {
		if _, ok := v.SCTView(fmt.Sprintf("sct-%02d", i)); !ok {
			t.Fatalf("timestamp %d missing after concurrent submission", i)
		}
	}
}
