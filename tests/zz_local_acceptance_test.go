package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch68-go-infra-backup-offsite-drill"
)

func localAcceptanceConfig() impl.Config {
	return impl.Config{
		MaxBackups:     12,
		MaxCheckpoints: 24,
		MaxDrills:      24,
		MaxLag:         1000,
		MaxScan:        32,
	}
}

func TestLocalNarrativeAdmissionGenerationAndRetireRebuild(t *testing.T) {
	ledger := impl.NewBackupOffsiteDrill(localAcceptanceConfig())

	mustCreateBackup(t, ledger, "b-1", 1024)
	mustCreateBackup(t, ledger, "b-2", 2048)
	mustCreateBackup(t, ledger, "b-3", 4096)
	mustReplicate(t, ledger, "b-1", 10, "sum-1-gen1")
	mustReplicate(t, ledger, "b-2", 20, "sum-2-gen1")

	if _, err := ledger.Checkpoint("b-3", "cp-pending"); !errors.Is(err, impl.ErrNotReplicated) {
		t.Fatalf("pending backup checkpoint = %v, want ErrNotReplicated", err)
	}

	mustCheckpoint(t, ledger, "b-1", "cp-1")
	mustCheckpoint(t, ledger, "b-2", "cp-2")
	if got := ledger.Checkpoints(); !reflect.DeepEqual(got, []string{"cp-1", "cp-2"}) {
		t.Fatalf("Checkpoints() = %v, want cp-1 and cp-2", got)
	}
	copies := ledger.OffsiteCopies()
	if len(copies) != 2 || copies[0].Backup != "b-1" || copies[1].Backup != "b-2" {
		t.Fatalf("OffsiteCopies() = %+v, want only the two completed copies", copies)
	}
	if pending := ledger.PendingReplications(); !reflect.DeepEqual(pending, []string{"b-3"}) {
		t.Fatalf("PendingReplications() = %v, want [b-3]", pending)
	}
	if _, err := ledger.Recover("cp-1"); err != nil {
		t.Fatalf("Recover live cp-1: %v", err)
	}
	if _, err := ledger.Drill("cp-1", "pass"); err != nil {
		t.Fatalf("Drill cp-1: %v", err)
	}
	if _, err := ledger.Drill("cp-2", "fail"); err != nil {
		t.Fatalf("Drill cp-2: %v", err)
	}

	second, err := ledger.Replicate("b-1", 12, "sum-1-gen2")
	if err != nil || second.CopyGeneration != 2 {
		t.Fatalf("second Replicate(b-1) = %+v, %v", second, err)
	}
	if got := ledger.Checkpoints(); !reflect.DeepEqual(got, []string{"cp-2"}) {
		t.Fatalf("after recopy Checkpoints() = %v, want only cp-2", got)
	}
	if _, ok := ledger.CheckpointAt("cp-1"); ok {
		t.Fatal("old-generation cp-1 is still visible")
	}
	if _, err := ledger.Recover("cp-1"); !errors.Is(err, impl.ErrPointStale) {
		t.Fatalf("Recover old cp-1 = %v, want ErrPointStale", err)
	}
	if _, err := ledger.Drill("cp-1", "pass"); !errors.Is(err, impl.ErrPointStale) {
		t.Fatalf("Drill old cp-1 = %v, want ErrPointStale", err)
	}
	if _, err := ledger.Recover("cp-2"); err != nil {
		t.Fatalf("Recover current cp-2 after b-1 recopy: %v", err)
	}
	coverage := ledger.Coverage()
	if coverage != (impl.CoverageSummary{Points: 1, Drills: 2, Covered: 1, Missing: 0}) {
		t.Fatalf("Coverage after generation advance = %+v", coverage)
	}
	if drills := ledger.DrillsFor("cp-1"); len(drills) != 0 {
		t.Fatalf("DrillsFor stale cp-1 = %+v, want no live-point drills", drills)
	}
	if allDrills := ledger.Drills(); len(allDrills) != 2 {
		t.Fatalf("Drills() history after generation advance = %+v, want both recorded entries", allDrills)
	}

	snapshot, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	restored := impl.NewBackupOffsiteDrill(impl.Config{
		MaxBackups: 99, MaxCheckpoints: 99, MaxDrills: 99, MaxLag: 9999, MaxScan: 99,
	})
	if err := restored.Restore(snapshot); err != nil {
		t.Fatalf("Restore stale-generation snapshot: %v", err)
	}
	if got := restored.Config(); got != localAcceptanceConfig() {
		t.Fatalf("restored Config() = %+v, want source config", got)
	}
	if got := restored.Checkpoints(); !reflect.DeepEqual(got, []string{"cp-2"}) {
		t.Fatalf("restored Checkpoints() = %v", got)
	}
	if _, err := restored.Recover("cp-1"); !errors.Is(err, impl.ErrPointStale) {
		t.Fatalf("restored Recover old cp-1 = %v, want ErrPointStale", err)
	}
	if got := restored.Coverage(); got.Covered != 1 || got.Points != 1 {
		t.Fatalf("restored Coverage = %+v", got)
	}
	if drills := restored.DrillsFor("cp-1"); len(drills) != 0 {
		t.Fatalf("restored DrillsFor stale cp-1 = %+v, want empty", drills)
	}
	if drills := restored.DrillsFor("cp-2"); len(drills) != 1 || drills[0].Outcome != "fail" {
		t.Fatalf("restored DrillsFor cp-2 = %+v", drills)
	}
	mustCreateBackup(t, restored, "b-4", 1234)
	mustReplicate(t, restored, "b-4", 5, "sum-4-after-restore")
	mustCheckpoint(t, restored, "b-4", "cp-after-restore")
	mustDrill(t, restored, "cp-after-restore", "pass")
	if report, err := restored.Recover("cp-after-restore"); err != nil || report.Backup != "b-4" {
		t.Fatalf("post-restore recover new point = %+v, %v", report, err)
	}
	if got := restored.Checkpoints(); !reflect.DeepEqual(got, []string{"cp-2", "cp-after-restore"}) {
		t.Fatalf("post-restore Checkpoints() = %v", got)
	}
	if err := restored.Validate(); err != nil {
		t.Fatalf("restored Validate: %v", err)
	}

	retireReport, err := ledger.Retire("b-2")
	if err != nil {
		t.Fatalf("Retire b-2: %v", err)
	}
	if retireReport.Checkpoints != 1 || retireReport.Drills != 1 {
		t.Fatalf("Retire report = %+v, want one checkpoint and one drill", retireReport)
	}
	if got := ledger.Backups(); !reflect.DeepEqual(got, []string{"b-1", "b-3"}) {
		t.Fatalf("Backups after retire = %v", got)
	}
	if got := ledger.Checkpoints(); len(got) != 0 {
		t.Fatalf("Checkpoints after retire = %v, want none", got)
	}
	if got := ledger.Drills(); len(got) != 1 {
		t.Fatalf("Drills after retiring b-2 should retain b-1 history, got %+v", got)
	}
	coverage = ledger.Coverage()
	if coverage.Points != 0 || coverage.Covered != 0 || coverage.Missing != 0 {
		t.Fatalf("Coverage after retire = %+v, want no live coverage", coverage)
	}

	if _, err := ledger.CreateBackup("b-2", 8192); err != nil {
		t.Fatalf("recreate retired b-2: %v", err)
	}
	if view, ok := ledger.Backup("b-2"); !ok || view.CopyGeneration != 0 || view.Bytes != 8192 {
		t.Fatalf("recreated b-2 = %+v/%v, want fresh pending row", view, ok)
	}
	if got := ledger.Checkpoints(); len(got) != 0 {
		t.Fatalf("recreated b-2 inherited checkpoints: %v", got)
	}
	if got := ledger.DrillsFor("cp-2"); len(got) != 0 {
		t.Fatalf("recreated b-2 inherited drills: %+v", got)
	}
	mustReplicate(t, ledger, "b-2", 30, "sum-2-reborn")
	mustCheckpoint(t, ledger, "b-2", "cp-reborn")
	mustDrill(t, ledger, "cp-reborn", "pass")
	if got := ledger.Coverage(); got != (impl.CoverageSummary{Points: 1, Drills: 2, Covered: 1, Missing: 0}) {
		t.Fatalf("coverage after rebuild drill = %+v", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("final Validate: %v", err)
	}
}

func TestLocalRetireReleasesDrillQuotaAndRejectsBadSnapshotAtomically(t *testing.T) {
	cfg := impl.Config{MaxBackups: 1, MaxCheckpoints: 1, MaxDrills: 2, MaxLag: 10, MaxScan: 32}
	ledger := impl.NewBackupOffsiteDrill(cfg)
	mustCreateBackup(t, ledger, "b-1", 512)
	mustReplicate(t, ledger, "b-1", 1, "sum-1")
	mustCheckpoint(t, ledger, "b-1", "cp-1")
	mustDrill(t, ledger, "cp-1", "pass")
	mustDrill(t, ledger, "cp-1", "fail")
	if _, err := ledger.Drill("cp-1", "pass"); !errors.Is(err, impl.ErrDrillLimit) {
		t.Fatalf("third drill = %v, want ErrDrillLimit", err)
	}

	if _, err := ledger.Retire("b-1"); err != nil {
		t.Fatalf("Retire: %v", err)
	}
	if got := ledger.Coverage(); got != (impl.CoverageSummary{}) {
		t.Fatalf("Coverage after quota-clearing retire = %+v", got)
	}
	mustCreateBackup(t, ledger, "b-1", 512)
	mustReplicate(t, ledger, "b-1", 1, "sum-1-reborn")
	mustCheckpoint(t, ledger, "b-1", "cp-2")
	if _, err := ledger.Drill("cp-2", "pass"); err != nil {
		t.Fatalf("drill after same-name rebuild should use released quota: %v", err)
	}

	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	bad := append([]byte(nil), data...)
	bad[len(bad)-5] ^= 0xff
	beforeGeneration := ledger.Generation()
	beforeRestores := ledger.Stats().Restores
	if err := ledger.Restore(bad); !errors.Is(err, impl.ErrSnapshot) {
		t.Fatalf("Restore(corrupt) = %v, want ErrSnapshot", err)
	}
	if got := ledger.Generation(); got != beforeGeneration {
		t.Fatalf("Generation changed after bad snapshot: %d want %d", got, beforeGeneration)
	}
	if got := ledger.Stats().Restores; got != beforeRestores {
		t.Fatalf("Restores changed after bad snapshot: %d want %d", got, beforeRestores)
	}
	if got := ledger.Checkpoints(); !reflect.DeepEqual(got, []string{"cp-2"}) {
		t.Fatalf("state changed after bad snapshot: checkpoints=%v", got)
	}
}

func TestLocalMultipleRetiresRemapMovedHandles(t *testing.T) {
	cfg := impl.Config{MaxBackups: 5, MaxCheckpoints: 20, MaxDrills: 20, MaxLag: 10, MaxScan: 32}
	ledger := impl.NewBackupOffsiteDrill(cfg)
	for _, name := range []string{"a", "b", "c"} {
		mustCreateBackup(t, ledger, name, 128)
		mustReplicate(t, ledger, name, 1, "sum-"+name)
		mustCheckpoint(t, ledger, name, "cp-"+name)
	}
	mustDrill(t, ledger, "cp-a", "pass")
	mustDrill(t, ledger, "cp-b", "pass")
	mustDrill(t, ledger, "cp-c", "fail")

	if _, err := ledger.Retire("b"); err != nil {
		t.Fatalf("Retire b: %v", err)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate after retiring middle backup: %v", err)
	}
	if got := ledger.Backups(); !reflect.DeepEqual(got, []string{"a", "c"}) {
		t.Fatalf("Backups after middle retire = %v", got)
	}
	if got := ledger.Checkpoints(); !reflect.DeepEqual(got, []string{"cp-a", "cp-c"}) {
		t.Fatalf("Checkpoints after middle retire = %v", got)
	}
	if drills := ledger.DrillsFor("cp-c"); len(drills) != 1 || drills[0].Outcome != "fail" {
		t.Fatalf("DrillsFor moved cp-c = %+v", drills)
	}
	if got := ledger.Coverage(); got != (impl.CoverageSummary{Points: 2, Drills: 2, Covered: 2, Missing: 0}) {
		t.Fatalf("Coverage after middle retire = %+v", got)
	}

	if _, err := ledger.Retire("c"); err != nil {
		t.Fatalf("Retire moved c: %v", err)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate after retiring moved backup: %v", err)
	}
	if got := ledger.Backups(); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("Backups after second retire = %v", got)
	}
	if got := ledger.Checkpoints(); !reflect.DeepEqual(got, []string{"cp-a"}) {
		t.Fatalf("Checkpoints after second retire = %v", got)
	}
	if got := ledger.Drills(); len(got) != 1 || got[0].Checkpoint != "cp-a" {
		t.Fatalf("Drills after second retire = %+v", got)
	}

	mustCreateBackup(t, ledger, "c", 256)
	mustReplicate(t, ledger, "c", 2, "sum-c-new")
	mustCheckpoint(t, ledger, "c", "cp-c-new")
	mustDrill(t, ledger, "cp-c-new", "pass")
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate after recreate c: %v", err)
	}
	if got := ledger.Checkpoints(); !reflect.DeepEqual(got, []string{"cp-a", "cp-c-new"}) {
		t.Fatalf("Checkpoints after recreate = %v", got)
	}
	if got := ledger.Coverage(); got != (impl.CoverageSummary{Points: 2, Drills: 2, Covered: 2, Missing: 0}) {
		t.Fatalf("Coverage after recreate = %+v", got)
	}
}
