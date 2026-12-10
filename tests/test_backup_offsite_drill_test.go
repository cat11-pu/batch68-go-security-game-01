package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-backup-offsite-drill"
)

func testDrillConfig() impl.Config {
	return impl.Config{
		MaxBackups:     6,
		MaxCheckpoints: 6,
		MaxDrills:      8,
		MaxLag:         900,
		MaxScan:        24,
	}
}

func newDrill(t *testing.T) *impl.BackupOffsiteDrill {
	t.Helper()
	return impl.NewBackupOffsiteDrill(testDrillConfig())
}

func mustCreateBackup(t *testing.T, ledger *impl.BackupOffsiteDrill, backup string, bytes int64) impl.BackupView {
	t.Helper()
	view, err := ledger.CreateBackup(backup, bytes)
	if err != nil {
		t.Fatalf("CreateBackup(%s, %d): %v", backup, bytes, err)
	}
	return view
}

func mustReplicate(t *testing.T, ledger *impl.BackupOffsiteDrill, backup string, lag uint64, checksum string) impl.ReplicationReceipt {
	t.Helper()
	receipt, err := ledger.Replicate(backup, lag, checksum)
	if err != nil {
		t.Fatalf("Replicate(%s, %d, %s): %v", backup, lag, checksum, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func mustCheckpoint(t *testing.T, ledger *impl.BackupOffsiteDrill, backup, checkpoint string) impl.CheckpointView {
	t.Helper()
	view, err := ledger.Checkpoint(backup, checkpoint)
	if err != nil {
		t.Fatalf("Checkpoint(%s, %s): %v", backup, checkpoint, err)
	}
	return view
}

func mustDrill(t *testing.T, ledger *impl.BackupOffsiteDrill, checkpoint, outcome string) impl.DrillReceipt {
	t.Helper()
	receipt, err := ledger.Drill(checkpoint, outcome)
	if err != nil {
		t.Fatalf("Drill(%s, %s): %v", checkpoint, outcome, err)
	}
	checkScanned(t, receipt.Scanned, ledger.Config().MaxScan)
	return receipt
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantBackups(t *testing.T, what string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s = %v, want %v", what, got, want)
		}
	}
}

func TestNewDrillReportsEmptyState(t *testing.T) {
	ledger := impl.NewBackupOffsiteDrill(testDrillConfig())
	if got := ledger.Config(); got != testDrillConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testDrillConfig())
	}
	if got := ledger.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := ledger.Backups(); len(got) != 0 {
		t.Fatalf("Backups() = %v, want none", got)
	}
	if got := ledger.PendingReplications(); len(got) != 0 {
		t.Fatalf("PendingReplications() = %v, want none", got)
	}
	if got := ledger.Checkpoints(); len(got) != 0 {
		t.Fatalf("Checkpoints() = %v, want none", got)
	}
	if got := ledger.OffsiteCopies(); len(got) != 0 {
		t.Fatalf("OffsiteCopies() = %+v, want none", got)
	}
	if got := ledger.Drills(); len(got) != 0 {
		t.Fatalf("Drills() = %+v, want none", got)
	}
	if got := ledger.Lag(); got != (impl.LagSummary{}) {
		t.Fatalf("Lag() = %+v, want zero", got)
	}
	if got := ledger.Coverage(); got != (impl.CoverageSummary{}) {
		t.Fatalf("Coverage() = %+v, want zero", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero", got)
	}
	if got := ledger.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero", got)
	}
	if got := ledger.LastReplication(); got != (impl.ReplicationReceipt{}) {
		t.Fatalf("LastReplication() = %+v, want zero", got)
	}
	if got := ledger.LastCheckpoint(); got != (impl.CheckpointView{}) {
		t.Fatalf("LastCheckpoint() = %+v, want zero", got)
	}
	if got := ledger.LastRecover(); got != (impl.RestoreReport{}) {
		t.Fatalf("LastRecover() = %+v, want zero", got)
	}
	if got := ledger.LastDrill(); got != (impl.DrillReceipt{}) {
		t.Fatalf("LastDrill() = %+v, want zero", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate() on an empty ledger: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ledger := newDrill(t)
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxBackups = 0 },
		func(c *impl.Config) { c.MaxCheckpoints = -1 },
		func(c *impl.Config) { c.MaxDrills = 0 },
		func(c *impl.Config) { c.MaxLag = 0 },
		func(c *impl.Config) { c.MaxScan = 0 },
	} {
		bad := testDrillConfig()
		patch(&bad)
		if err := ledger.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := ledger.Config(); got != testDrillConfig() {
		t.Fatalf("Config() after rejected configure = %+v, want %+v", got, testDrillConfig())
	}
	mustCreateBackup(t, ledger, "b-2", 512)
	mustCreateBackup(t, ledger, "b-3", 512)
	tight := testDrillConfig()
	tight.MaxBackups = 1
	if err := ledger.Configure(tight); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the backup count = %v, want ErrConfig", err)
	}
	if got := ledger.Config(); got != testDrillConfig() {
		t.Fatalf("Config() = %+v, want the original bounds", got)
	}
	if got := ledger.Stats().Rejected; got != int64(rejections)+1 {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections+1)
	}
	if got := ledger.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	ledger := newDrill(t)
	wide := impl.Config{
		MaxBackups:     8,
		MaxCheckpoints: 9,
		MaxDrills:      10,
		MaxLag:         1200,
		MaxScan:        32,
	}
	if err := ledger.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ledger.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	view := mustCreateBackup(t, ledger, "b-1", 2048)
	if view != (impl.BackupView{Backup: "b-1", Bytes: 2048, Revision: 1}) {
		t.Fatalf("CreateBackup = %+v, want a local-only backup at revision 1", view)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if got := ledger.PendingReplications(); len(got) != 1 || got[0] != "b-1" {
		t.Fatalf("PendingReplications() = %v, want [b-1]", got)
	}
}

func TestCreateBackupAndReplicateOffsite(t *testing.T) {
	ledger := newDrill(t)
	first := mustCreateBackup(t, ledger, "b-1", 4096)
	if first != (impl.BackupView{Backup: "b-1", Bytes: 4096, Revision: 1}) {
		t.Fatalf("CreateBackup(b-1) = %+v, want revision 1", first)
	}
	second := mustCreateBackup(t, ledger, "b-2", 8192)
	if second != (impl.BackupView{Backup: "b-2", Bytes: 8192, Revision: 2}) {
		t.Fatalf("CreateBackup(b-2) = %+v, want revision 2", second)
	}
	wantBackups(t, "Backups()", ledger.Backups(), []string{"b-1", "b-2"})
	wantBackups(t, "PendingReplications()", ledger.PendingReplications(), []string{"b-1", "b-2"})
	receipt := mustReplicate(t, ledger, "b-1", 120, "sum-1")
	receipt.Scanned = 0
	want := impl.ReplicationReceipt{
		Backup:         "b-1",
		CopyGeneration: 1,
		Lag:            120,
		Pending:        1,
		Revision:       3,
	}
	if receipt != want {
		t.Fatalf("Replicate(b-1) = %+v, want %+v", receipt, want)
	}
	view, ok := ledger.Backup("b-1")
	if !ok || view != (impl.BackupView{
		Backup: "b-1", Bytes: 4096, Replicated: true, CopyGeneration: 1, Lag: 120, Revision: 3,
	}) {
		t.Fatalf("Backup(b-1) = %+v/%v, want the offsite copy at generation 1", view, ok)
	}
	wantBackups(t, "PendingReplications()", ledger.PendingReplications(), []string{"b-2"})
	copies := ledger.OffsiteCopies()
	if len(copies) != 1 || copies[0] != (impl.OffsiteView{Backup: "b-1", CopyGeneration: 1, Lag: 120, Checksum: "sum-1"}) {
		t.Fatalf("OffsiteCopies() = %+v, want one copy of b-1", copies)
	}
	if got := ledger.Lag(); got != (impl.LagSummary{Copies: 1, MaxLag: 120, TotalLag: 120, Pending: 1}) {
		t.Fatalf("Lag() = %+v, want one copy at lag 120 and one pending", got)
	}
	stats := ledger.Stats()
	if stats.Creates != 2 || stats.Replications != 1 || stats.Rejected != 0 ||
		stats.Backups != 2 || stats.Points != 0 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want two backups and one replication", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointMintsRecoverablePoint(t *testing.T) {
	ledger := newDrill(t)
	mustCreateBackup(t, ledger, "b-1", 4096)
	mustReplicate(t, ledger, "b-1", 60, "sum-1")
	view := mustCheckpoint(t, ledger, "b-1", "cp-1")
	if view != (impl.CheckpointView{
		Checkpoint: "cp-1", Backup: "b-1", CopyGeneration: 1, Offsite: true, Drills: 0, Revision: 3,
	}) {
		t.Fatalf("Checkpoint(b-1, cp-1) = %+v, want the point at revision 3", view)
	}
	wantBackups(t, "Checkpoints()", ledger.Checkpoints(), []string{"cp-1"})
	got, ok := ledger.CheckpointAt("cp-1")
	if !ok || got != view {
		t.Fatalf("CheckpointAt(cp-1) = %+v/%v, want the minted point", got, ok)
	}
	if _, ok := ledger.CheckpointAt("cp-2"); ok {
		t.Fatalf("CheckpointAt(cp-2) = ok, want no point")
	}
	if got := ledger.Coverage(); got != (impl.CoverageSummary{Points: 1, Drills: 0, Covered: 0, Missing: 1}) {
		t.Fatalf("Coverage() = %+v, want one undrilled point", got)
	}
	stats := ledger.Stats()
	if stats.Checkpoints != 1 || stats.Points != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one point at revision 3", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRecoverFromOffsiteCheckpoint(t *testing.T) {
	ledger := newDrill(t)
	mustCreateBackup(t, ledger, "b-1", 4096)
	mustReplicate(t, ledger, "b-1", 60, "sum-1")
	mustCheckpoint(t, ledger, "b-1", "cp-1")
	report, err := ledger.Recover("cp-1")
	if err != nil {
		t.Fatalf("Recover(cp-1): %v", err)
	}
	checkScanned(t, report.Scanned, testDrillConfig().MaxScan)
	report.Scanned = 0
	want := impl.RestoreReport{
		Checkpoint: "cp-1", Backup: "b-1", CopyGeneration: 1, Bytes: 4096, Revision: 3,
	}
	if report != want {
		t.Fatalf("Recover(cp-1) = %+v, want %+v", report, want)
	}
	last := ledger.LastRecover()
	last.Scanned = 0
	if last != want {
		t.Fatalf("LastRecover() = %+v, want %+v", last, want)
	}
	if got := ledger.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want recovery to leave it at 3", got)
	}
	if got := ledger.Stats().Recovers; got != 1 {
		t.Fatalf("Stats().Recovers = %d, want 1", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDrillRecordsCoverage(t *testing.T) {
	ledger := newDrill(t)
	mustCreateBackup(t, ledger, "b-1", 4096)
	mustCreateBackup(t, ledger, "b-2", 8192)
	mustReplicate(t, ledger, "b-1", 40, "sum-1")
	mustReplicate(t, ledger, "b-2", 90, "sum-2")
	mustCheckpoint(t, ledger, "b-1", "cp-1")
	mustCheckpoint(t, ledger, "b-2", "cp-2")
	first := mustDrill(t, ledger, "cp-1", "pass")
	first.Scanned = 0
	if first != (impl.DrillReceipt{
		Checkpoint: "cp-1", Outcome: "pass", Drills: 1, Covered: 1, Points: 2, Revision: 7,
	}) {
		t.Fatalf("Drill(cp-1, pass) = %+v, want the first drill at revision 7", first)
	}
	second := mustDrill(t, ledger, "cp-2", "fail")
	second.Scanned = 0
	if second != (impl.DrillReceipt{
		Checkpoint: "cp-2", Outcome: "fail", Drills: 1, Covered: 2, Points: 2, Revision: 8,
	}) {
		t.Fatalf("Drill(cp-2, fail) = %+v, want two covered points at revision 8", second)
	}
	third := mustDrill(t, ledger, "cp-1", "pass")
	third.Scanned = 0
	if third != (impl.DrillReceipt{
		Checkpoint: "cp-1", Outcome: "pass", Drills: 2, Covered: 2, Points: 2, Revision: 9,
	}) {
		t.Fatalf("Drill(cp-1, pass) again = %+v, want two drills for the point", third)
	}
	drills := ledger.Drills()
	if len(drills) != 3 {
		t.Fatalf("Drills() = %+v, want three records", drills)
	}
	if drills[0] != (impl.DrillView{Checkpoint: "cp-1", Outcome: "pass", Lag: 40, Revision: 7}) ||
		drills[1] != (impl.DrillView{Checkpoint: "cp-2", Outcome: "fail", Lag: 90, Revision: 8}) ||
		drills[2] != (impl.DrillView{Checkpoint: "cp-1", Outcome: "pass", Lag: 40, Revision: 9}) {
		t.Fatalf("Drills() = %+v, want recording order with the copy lag", drills)
	}
	forPoint := ledger.DrillsFor("cp-1")
	if len(forPoint) != 2 || forPoint[0].Outcome != "pass" || forPoint[1].Revision != 9 {
		t.Fatalf("DrillsFor(cp-1) = %+v, want the two pass records", forPoint)
	}
	if got := ledger.Coverage(); got != (impl.CoverageSummary{Points: 2, Drills: 3, Covered: 2, Missing: 0}) {
		t.Fatalf("Coverage() = %+v, want two covered points", got)
	}
	stats := ledger.Stats()
	if stats.Drills != 3 || stats.Points != 2 || stats.Revision != 9 {
		t.Fatalf("Stats() = %+v, want three drills at revision 9", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedBackups(t *testing.T) {
	ledger := newDrill(t)
	if _, err := ledger.CreateBackup("", 100); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateBackup with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := ledger.CreateBackup("b-1", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateBackup with zero bytes = %v, want ErrArgument", err)
	}
	if _, err := ledger.CreateBackup("b-1", -1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("CreateBackup with negative bytes = %v, want ErrArgument", err)
	}
	mustCreateBackup(t, ledger, "b-1", 512)
	if _, err := ledger.CreateBackup("b-1", 512); !errors.Is(err, impl.ErrDuplicateBackup) {
		t.Fatalf("repeated CreateBackup = %v, want ErrDuplicateBackup", err)
	}
	if got := ledger.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want accepted writes only", got)
	}
	wantBackups(t, "Backups()", ledger.Backups(), []string{"b-1"})
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedReplications(t *testing.T) {
	ledger := newDrill(t)
	mustCreateBackup(t, ledger, "b-1", 512)
	if _, err := ledger.Replicate("ghost", 10, "sum"); !errors.Is(err, impl.ErrUnknownBackup) {
		t.Fatalf("Replicate for an unknown backup = %v, want ErrUnknownBackup", err)
	}
	if _, err := ledger.Replicate("b-1", 0, "sum"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Replicate with zero lag = %v, want ErrArgument", err)
	}
	if _, err := ledger.Replicate("b-1", 901, "sum"); !errors.Is(err, impl.ErrLagLimit) {
		t.Fatalf("Replicate above the lag bound = %v, want ErrLagLimit", err)
	}
	if _, err := ledger.Replicate("b-1", 10, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Replicate with an empty checksum = %v, want ErrArgument", err)
	}
	if got := ledger.Stats().Rejected; got != 4 {
		t.Fatalf("Stats().Rejected = %d, want 4", got)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want accepted writes only", got)
	}
	view, ok := ledger.Backup("b-1")
	if !ok || view.Replicated || view.CopyGeneration != 0 {
		t.Fatalf("Backup(b-1) = %+v/%v, want no offsite copy", view, ok)
	}
	wantBackups(t, "PendingReplications()", ledger.PendingReplications(), []string{"b-1"})
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedPointsAndDrills(t *testing.T) {
	ledger := newDrill(t)
	mustCreateBackup(t, ledger, "b-1", 512)
	mustReplicate(t, ledger, "b-1", 30, "sum-1")
	if _, err := ledger.Checkpoint("ghost", "cp-1"); !errors.Is(err, impl.ErrUnknownBackup) {
		t.Fatalf("Checkpoint for an unknown backup = %v, want ErrUnknownBackup", err)
	}
	if _, err := ledger.Checkpoint("b-1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Checkpoint with an empty identifier = %v, want ErrArgument", err)
	}
	mustCheckpoint(t, ledger, "b-1", "cp-1")
	if _, err := ledger.Checkpoint("b-1", "cp-1"); !errors.Is(err, impl.ErrDuplicatePoint) {
		t.Fatalf("repeated Checkpoint = %v, want ErrDuplicatePoint", err)
	}
	if _, err := ledger.Recover("cp-9"); !errors.Is(err, impl.ErrUnknownCheckpoint) {
		t.Fatalf("Recover for an unknown point = %v, want ErrUnknownCheckpoint", err)
	}
	if _, err := ledger.Drill("cp-9", "pass"); !errors.Is(err, impl.ErrUnknownCheckpoint) {
		t.Fatalf("Drill for an unknown point = %v, want ErrUnknownCheckpoint", err)
	}
	if _, err := ledger.Drill("cp-1", "weird"); !errors.Is(err, impl.ErrOutcome) {
		t.Fatalf("Drill with an unknown outcome = %v, want ErrOutcome", err)
	}
	if _, err := ledger.Drill("cp-1", ""); !errors.Is(err, impl.ErrOutcome) {
		t.Fatalf("Drill with an empty outcome = %v, want ErrOutcome", err)
	}
	if got := ledger.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Backups: 1, Offsite: 1, Pending: 0, Checkpoints: 1, Drills: 0, Revision: 3,
	}) {
		t.Fatalf("Summary() = %+v, want one backup and one point at revision 3", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBackupQuota(t *testing.T) {
	ledger := newDrill(t)
	for i := 0; i < 6; i++ {
		mustCreateBackup(t, ledger, "b-"+string(rune('0'+i)), 256)
	}
	if _, err := ledger.CreateBackup("b-x", 256); !errors.Is(err, impl.ErrBackupLimit) {
		t.Fatalf("CreateBackup past the quota = %v, want ErrBackupLimit", err)
	}
	if got := ledger.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if got := ledger.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if got := ledger.Stats().Backups; got != 6 {
		t.Fatalf("Stats().Backups = %d, want 6", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPointAndDrillQuotas(t *testing.T) {
	ledger := newDrill(t)
	for i := 0; i < 6; i++ {
		name := "b-" + string(rune('0'+i))
		mustCreateBackup(t, ledger, name, 256)
		mustReplicate(t, ledger, name, uint64(10+i), "sum-"+name)
		mustCheckpoint(t, ledger, name, "cp-"+string(rune('0'+i)))
	}
	if _, err := ledger.Checkpoint("b-0", "cp-x"); !errors.Is(err, impl.ErrCheckpointLimit) {
		t.Fatalf("Checkpoint past the quota = %v, want ErrCheckpointLimit", err)
	}
	for i := 0; i < 6; i++ {
		mustDrill(t, ledger, "cp-"+string(rune('0'+i)), "pass")
	}
	mustDrill(t, ledger, "cp-0", "pass")
	mustDrill(t, ledger, "cp-0", "fail")
	if _, err := ledger.Drill("cp-1", "pass"); !errors.Is(err, impl.ErrDrillLimit) {
		t.Fatalf("Drill past the quota = %v, want ErrDrillLimit", err)
	}
	if got := ledger.Stats().Drills; got != 8 {
		t.Fatalf("Stats().Drills = %d, want 8", got)
	}
	if got := ledger.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if got := ledger.Summary(); got != (impl.Summary{
		Backups: 6, Offsite: 6, Pending: 0, Checkpoints: 6, Drills: 8, Revision: 26,
	}) {
		t.Fatalf("Summary() = %+v, want six backups and eight drills at revision 26", got)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsDrillLedger(t *testing.T) {
	source := newDrill(t)
	mustCreateBackup(t, source, "b-1", 4096)
	mustCreateBackup(t, source, "b-2", 8192)
	mustReplicate(t, source, "b-1", 60, "sum-1")
	mustReplicate(t, source, "b-2", 150, "sum-2")
	mustCheckpoint(t, source, "b-1", "cp-1")
	mustCheckpoint(t, source, "b-2", "cp-2")
	mustDrill(t, source, "cp-1", "pass")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewBackupOffsiteDrill(impl.Config{
		MaxBackups:     10,
		MaxCheckpoints: 10,
		MaxDrills:      12,
		MaxLag:         2000,
		MaxScan:        48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testDrillConfig() {
		t.Fatalf("Config() after restore = %+v, want %+v", got, testDrillConfig())
	}
	if got := fresh.Generation(); got != 7 {
		t.Fatalf("Generation() after restore = %d, want 7", got)
	}
	wantBackups(t, "Backups() after restore", fresh.Backups(), []string{"b-1", "b-2"})
	copies := fresh.OffsiteCopies()
	if len(copies) != 2 ||
		copies[0] != (impl.OffsiteView{Backup: "b-1", CopyGeneration: 1, Lag: 60, Checksum: "sum-1"}) ||
		copies[1] != (impl.OffsiteView{Backup: "b-2", CopyGeneration: 1, Lag: 150, Checksum: "sum-2"}) {
		t.Fatalf("OffsiteCopies() after restore = %+v, want both copies", copies)
	}
	point, ok := fresh.CheckpointAt("cp-1")
	if !ok || point != (impl.CheckpointView{
		Checkpoint: "cp-1", Backup: "b-1", CopyGeneration: 1, Offsite: true, Drills: 1, Revision: 5,
	}) {
		t.Fatalf("CheckpointAt(cp-1) after restore = %+v/%v, want the drilled point", point, ok)
	}
	if got := fresh.Drills(); len(got) != 1 || got[0].Checkpoint != "cp-1" || got[0].Outcome != "pass" {
		t.Fatalf("Drills() after restore = %+v, want the pass record", got)
	}
	if got := fresh.Lag(); got != (impl.LagSummary{Copies: 2, MaxLag: 150, TotalLag: 210, Pending: 0}) {
		t.Fatalf("Lag() after restore = %+v, want both copies", got)
	}
	if got := fresh.Coverage(); got != (impl.CoverageSummary{Points: 2, Drills: 1, Covered: 1, Missing: 1}) {
		t.Fatalf("Coverage() after restore = %+v, want one covered point", got)
	}
	stats := fresh.Stats()
	if stats.Creates != 2 || stats.Replications != 2 || stats.Checkpoints != 2 ||
		stats.Drills != 1 || stats.Restores != 1 || stats.Revision != 7 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	receipt := mustDrill(t, fresh, "cp-2", "pass")
	if receipt.Revision != 8 || receipt.Covered != 2 {
		t.Fatalf("Drill(cp-2) after restore = %+v, want revision 8 and full coverage", receipt)
	}
	if got := fresh.Coverage(); got != (impl.CoverageSummary{Points: 2, Drills: 2, Covered: 2, Missing: 0}) {
		t.Fatalf("Coverage() = %+v, want both points covered", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	source := newDrill(t)
	mustCreateBackup(t, source, "b-1", 1024)
	mustReplicate(t, source, "b-1", 30, "sum-1")
	mustCheckpoint(t, source, "b-1", "cp-1")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewBackupOffsiteDrill(testDrillConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore(valid): %v", err)
	}
	if got := fresh.Generation(); got != 3 {
		t.Fatalf("Generation() after restore = %d, want 3", got)
	}
	payloads := [][]byte{nil, []byte("not-a-backup-drill-snapshot"), data[:len(data)/2]}
	for i, payload := range payloads {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := fresh.Generation(); got != 3 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 3", i, got)
		}
		wantBackups(t, "Backups() after rejected payload", fresh.Backups(), []string{"b-1"})
		wantBackups(t, "Checkpoints() after rejected payload", fresh.Checkpoints(), []string{"cp-1"})
		if got := fresh.Stats().Restores; got != 1 {
			t.Fatalf("Stats().Restores after rejected payload %d = %d, want 1", i, got)
		}
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelReplicationsOnDistinctBackups(t *testing.T) {
	ledger := newDrill(t)
	names := []string{"b-0", "b-1", "b-2", "b-3", "b-4", "b-5"}
	for _, name := range names {
		mustCreateBackup(t, ledger, name, 512)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(names))
	for i, name := range names {
		wg.Add(1)
		go func(index int, backup string) {
			defer wg.Done()
			if _, err := ledger.Replicate(backup, uint64(10*(index+1)), "sum-"+backup); err != nil {
				failures <- err
			}
		}(i, name)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Replicate: %v", err)
	}
	if got := ledger.OffsiteCopies(); len(got) != 6 {
		t.Fatalf("OffsiteCopies() = %+v, want six copies", got)
	}
	wantBackups(t, "PendingReplications()", ledger.PendingReplications(), nil)
	if got := ledger.Lag(); got != (impl.LagSummary{Copies: 6, MaxLag: 60, TotalLag: 210, Pending: 0}) {
		t.Fatalf("Lag() = %+v, want six copies with lags 10 to 60", got)
	}
	stats := ledger.Stats()
	if stats.Replications != 6 || stats.Rejected != 0 || stats.Backups != 6 || stats.Revision != 12 {
		t.Fatalf("Stats() = %+v, want six replications at revision 12", stats)
	}
	if err := ledger.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
