package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-game-dev-16"
)

var offlineCfg = impl.OfflineConfig{
	BaseRatePerHour:   3600,
	MaxOfflineSeconds: 7200,
	MaxBandSeconds:    3600,
	MaxYield:          100000,
	ClockTolerance:    0,
	ClaimLogLimit:     4,
	ApprovalCode:      "ops-approve",
}

func newLedger(cfg impl.OfflineConfig) *impl.OfflineYieldSettlement {
	return impl.NewOfflineYieldSettlement(cfg)
}

func mustStart(t *testing.T, l *impl.OfflineYieldSettlement, serverNow int64) {
	t.Helper()
	if err := l.StartOffline(serverNow); err != nil {
		t.Fatalf("StartOffline(%d) failed: %v", serverNow, err)
	}
}

func mustSchedule(t *testing.T, l *impl.OfflineYieldSettlement, finishAt, rate int64) {
	t.Helper()
	if err := l.ScheduleUpgrade(finishAt, rate); err != nil {
		t.Fatalf("ScheduleUpgrade(%d, %d) failed: %v", finishAt, rate, err)
	}
}

func mustClose(t *testing.T, l *impl.OfflineYieldSettlement, serverNow int64) impl.OfflineSettlement {
	t.Helper()
	settlement, err := l.CloseOffline(serverNow)
	if err != nil {
		t.Fatalf("CloseOffline(%d) failed: %v", serverNow, err)
	}
	return settlement
}

func mustClaim(t *testing.T, l *impl.OfflineYieldSettlement, requestID string, serverNow int64) impl.ClaimReceipt {
	t.Helper()
	receipt, err := l.Claim(requestID, serverNow)
	if err != nil {
		t.Fatalf("Claim(%q, %d) failed: %v", requestID, serverNow, err)
	}
	return receipt
}

func TestNewLedgerStartsIdle(t *testing.T) {
	l := newLedger(offlineCfg)
	if got := l.Config(); got.BaseRatePerHour != 3600 || got.MaxOfflineSeconds != 7200 || got.ClaimLogLimit != 4 {
		t.Fatalf("Config() = %+v, want the configured bounds", got)
	}
	if l.Watermark() != 0 || l.PendingYield() != 0 {
		t.Fatalf("initial watermark/pending = %d/%d, want 0/0", l.Watermark(), l.PendingYield())
	}
	if flagged, reason := l.AnomalyFlag(); flagged || reason != "" {
		t.Fatalf("initial anomaly = %v/%q, want false and empty", flagged, reason)
	}
	if len(l.Bands()) != 0 || len(l.BandDurations()) != 0 {
		t.Fatalf("initial bands = %v/%v, want empty", l.Bands(), l.BandDurations())
	}
	stats := l.Stats()
	if stats.Offline || stats.Settlements != 0 || stats.Claims != 0 {
		t.Fatalf("initial stats = %+v, want idle counters", stats)
	}
	if _, err := l.Claim("c1", 100); !errors.Is(err, impl.ErrNothingToClaim) {
		t.Fatalf("claim on an empty ledger error = %v, want ErrNothingToClaim", err)
	}
}

func TestScheduleUpgradeValidatesInput(t *testing.T) {
	l := newLedger(offlineCfg)
	if err := l.ScheduleUpgrade(2000, 7200); !errors.Is(err, impl.ErrNotOffline) {
		t.Fatalf("upgrade before logout error = %v, want ErrNotOffline", err)
	}
	mustStart(t, l, 1000)
	if err := l.ScheduleUpgrade(900, 7200); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("upgrade before logout time error = %v, want ErrInvalidRequest", err)
	}
	if err := l.ScheduleUpgrade(2000, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero rate error = %v, want ErrInvalidRequest", err)
	}
	mustSchedule(t, l, 2000, 7200)
	if err := l.ScheduleUpgrade(2000, 9000); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate finish time error = %v, want ErrInvalidRequest", err)
	}
}

func TestStartOfflineRecordsWatermark(t *testing.T) {
	l := newLedger(offlineCfg)
	mustStart(t, l, 1000)
	if l.Watermark() != 1000 {
		t.Fatalf("watermark = %d, want 1000", l.Watermark())
	}
	if !l.Stats().Offline {
		t.Fatalf("stats.Offline = false after StartOffline, want true")
	}
	if err := l.StartOffline(1100); !errors.Is(err, impl.ErrAlreadyOffline) {
		t.Fatalf("second logout error = %v, want ErrAlreadyOffline", err)
	}
}

func TestCloseOfflineUsesServerDelta(t *testing.T) {
	l := newLedger(offlineCfg)
	mustStart(t, l, 1000)
	settlement := mustClose(t, l, 4000)
	if settlement.OfflineSeconds != 3000 || settlement.Produced != 3000 {
		t.Fatalf("settlement = %+v, want 3000 seconds and 3000 yield", settlement)
	}
	if len(settlement.Bands) != 1 || len(settlement.BandSeconds) != 1 {
		t.Fatalf("bands = %+v/%v, want a single band", settlement.Bands, settlement.BandSeconds)
	}
	if settlement.Bands[0].StartAt != 1000 || settlement.Bands[0].EndAt != 4000 || settlement.Bands[0].RatePerHour != 3600 {
		t.Fatalf("band = %+v, want [1000,4000) at 3600 per hour", settlement.Bands[0])
	}
	if settlement.BandSeconds[0] != 3000 || settlement.Watermark != 4000 {
		t.Fatalf("band seconds/watermark = %d/%d, want 3000/4000", settlement.BandSeconds[0], settlement.Watermark)
	}
	if l.PendingYield() != 3000 || l.Watermark() != 4000 {
		t.Fatalf("pending/watermark = %d/%d, want 3000/4000", l.PendingYield(), l.Watermark())
	}
	if _, err := l.CloseOffline(4100); !errors.Is(err, impl.ErrNotOffline) {
		t.Fatalf("second close error = %v, want ErrNotOffline", err)
	}
}

func TestOfflineDurationAndBandAreCapped(t *testing.T) {
	l := newLedger(offlineCfg)
	mustStart(t, l, 0)
	settlement := mustClose(t, l, 20000)
	if settlement.OfflineSeconds != 7200 {
		t.Fatalf("offline seconds = %d, want the 7200 cap", settlement.OfflineSeconds)
	}
	if len(settlement.BandSeconds) != 1 || settlement.BandSeconds[0] != 3600 {
		t.Fatalf("band seconds = %v, want the 3600 band cap", settlement.BandSeconds)
	}
	if settlement.Produced != 3600 || l.PendingYield() != 3600 {
		t.Fatalf("produced/pending = %d/%d, want 3600/3600", settlement.Produced, l.PendingYield())
	}
}

func TestUpgradeSplitsRateBands(t *testing.T) {
	l := newLedger(offlineCfg)
	mustStart(t, l, 0)
	mustSchedule(t, l, 1000, 7200)
	settlement := mustClose(t, l, 3000)
	if len(settlement.Bands) != 2 {
		t.Fatalf("bands = %+v, want two bands", settlement.Bands)
	}
	if settlement.Bands[0].StartAt != 0 || settlement.Bands[0].EndAt != 1000 || settlement.Bands[0].RatePerHour != 3600 {
		t.Fatalf("first band = %+v, want [0,1000) at 3600", settlement.Bands[0])
	}
	if settlement.Bands[1].StartAt != 1000 || settlement.Bands[1].EndAt != 3000 || settlement.Bands[1].RatePerHour != 7200 {
		t.Fatalf("second band = %+v, want [1000,3000) at 7200", settlement.Bands[1])
	}
	if len(settlement.BandSeconds) != 2 || settlement.BandSeconds[0] != 1000 || settlement.BandSeconds[1] != 2000 {
		t.Fatalf("band seconds = %v, want [1000 2000]", settlement.BandSeconds)
	}
	if settlement.Produced != 5000 {
		t.Fatalf("produced = %d, want 1000 from the first band plus 4000 from the second", settlement.Produced)
	}
}

func TestBandYieldFloorsPerBand(t *testing.T) {
	cfg := offlineCfg
	cfg.BaseRatePerHour = 1000
	l := newLedger(cfg)
	mustStart(t, l, 0)
	mustSchedule(t, l, 1, 7200)
	settlement := mustClose(t, l, 2)
	if settlement.Produced != 2 {
		t.Fatalf("produced = %d, want 0 from the first band and 2 from the second", settlement.Produced)
	}
	if len(settlement.BandSeconds) != 2 || settlement.BandSeconds[0] != 1 || settlement.BandSeconds[1] != 1 {
		t.Fatalf("band seconds = %v, want [1 1]", settlement.BandSeconds)
	}
}

func TestPendingYieldIsCapped(t *testing.T) {
	cfg := offlineCfg
	cfg.MaxYield = 2500
	cfg.MaxBandSeconds = 7200
	l := newLedger(cfg)
	mustStart(t, l, 0)
	settlement := mustClose(t, l, 5000)
	if settlement.Produced != 2500 || l.PendingYield() != 2500 {
		t.Fatalf("produced/pending = %d/%d, want both capped at 2500", settlement.Produced, l.PendingYield())
	}
}

func TestClaimWritesOnceAndReplays(t *testing.T) {
	l := newLedger(offlineCfg)
	mustStart(t, l, 1000)
	mustClose(t, l, 4000)
	first := mustClaim(t, l, "c1", 4000)
	if first.Amount != 3000 || first.Total != 3000 || first.Replay {
		t.Fatalf("first claim = %+v, want 3000 credited once", first)
	}
	if l.PendingYield() != 0 {
		t.Fatalf("pending after claim = %d, want 0", l.PendingYield())
	}
	replay := mustClaim(t, l, "c1", 4100)
	if replay.Amount != 3000 || replay.Total != 3000 || !replay.Replay {
		t.Fatalf("replay = %+v, want the first amount and the replay flag", replay)
	}
	if l.PendingYield() != 0 {
		t.Fatalf("pending after replay = %d, want 0", l.PendingYield())
	}
	if _, err := l.Claim("c2", 4200); !errors.Is(err, impl.ErrNothingToClaim) {
		t.Fatalf("claim with an empty balance error = %v, want ErrNothingToClaim", err)
	}
	stats := l.Stats()
	if stats.Claims != 1 || stats.Replays != 1 || stats.Claimed != 3000 {
		t.Fatalf("stats = %+v, want one claim, one replay and 3000 claimed", stats)
	}
}

func TestClaimLogLimitRejectsNewIDs(t *testing.T) {
	cfg := offlineCfg
	cfg.ClaimLogLimit = 1
	l := newLedger(cfg)
	mustStart(t, l, 0)
	mustClose(t, l, 3000)
	mustClaim(t, l, "c1", 3000)
	mustStart(t, l, 4000)
	mustClose(t, l, 5000)
	if _, err := l.Claim("c2", 5000); !errors.Is(err, impl.ErrClaimLogFull) {
		t.Fatalf("claim at the log limit error = %v, want ErrClaimLogFull", err)
	}
	if l.PendingYield() != 1000 {
		t.Fatalf("pending after rejected claim = %d, want the new 1000 untouched", l.PendingYield())
	}
	replay := mustClaim(t, l, "c1", 5100)
	if !replay.Replay || replay.Amount != 3000 {
		t.Fatalf("replay at the log limit = %+v, want the first receipt", replay)
	}
}

func TestStartOfflineRejectsClockRollback(t *testing.T) {
	l := newLedger(offlineCfg)
	mustStart(t, l, 1000)
	mustClose(t, l, 5000)
	if err := l.StartOffline(4000); !errors.Is(err, impl.ErrClockRollback) {
		t.Fatalf("rollback logout error = %v, want ErrClockRollback", err)
	}
	flagged, reason := l.AnomalyFlag()
	if !flagged || reason == "" {
		t.Fatalf("anomaly after rollback = %v/%q, want a flagged reason", flagged, reason)
	}
	if l.Watermark() != 5000 {
		t.Fatalf("watermark after rollback = %d, want it kept at 5000", l.Watermark())
	}
	if l.Stats().Anomalies != 1 {
		t.Fatalf("anomaly count = %d, want 1", l.Stats().Anomalies)
	}
}

func TestCloseOfflineRollbackKeepsPending(t *testing.T) {
	l := newLedger(offlineCfg)
	mustStart(t, l, 1000)
	mustClose(t, l, 5000)
	mustStart(t, l, 5000)
	mustSchedule(t, l, 6000, 7200)
	settlement, err := l.CloseOffline(4000)
	if !errors.Is(err, impl.ErrClockRollback) {
		t.Fatalf("rollback close error = %v, want ErrClockRollback", err)
	}
	if settlement.Produced != 0 || l.PendingYield() != 4000 {
		t.Fatalf("produced/pending = %d/%d, want no new production and the 4000 kept", settlement.Produced, l.PendingYield())
	}
	if l.Watermark() != 5000 {
		t.Fatalf("watermark after rollback close = %d, want 5000", l.Watermark())
	}
	if flagged, _ := l.AnomalyFlag(); !flagged {
		t.Fatalf("anomaly after rollback close = false, want true")
	}
	if l.Stats().Offline {
		t.Fatalf("stats.Offline = true after rollback close, want false")
	}
}

func TestAnomalyBlocksClaimUntilManualClear(t *testing.T) {
	l := newLedger(offlineCfg)
	mustStart(t, l, 1000)
	mustClose(t, l, 5000)
	mustStart(t, l, 5000)
	if _, err := l.CloseOffline(4000); !errors.Is(err, impl.ErrClockRollback) {
		t.Fatalf("rollback close error = %v, want ErrClockRollback", err)
	}
	if _, err := l.Claim("c1", 5100); !errors.Is(err, impl.ErrAnomaly) {
		t.Fatalf("claim under anomaly error = %v, want ErrAnomaly", err)
	}
	if err := l.ClearAnomaly("wrong-code"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("wrong approval error = %v, want ErrInvalidRequest", err)
	}
	if flagged, _ := l.AnomalyFlag(); !flagged {
		t.Fatalf("anomaly cleared by a wrong approval")
	}
	if err := l.ClearAnomaly("ops-approve"); err != nil {
		t.Fatalf("manual clear failed: %v", err)
	}
	if flagged, reason := l.AnomalyFlag(); flagged || reason != "" {
		t.Fatalf("anomaly after clear = %v/%q, want cleared", flagged, reason)
	}
	receipt := mustClaim(t, l, "c1", 5200)
	if receipt.Amount != 4000 || receipt.Replay {
		t.Fatalf("claim after clear = %+v, want the 4000 pending credited", receipt)
	}
}

func TestSnapshotRestoreKeepsLedger(t *testing.T) {
	l := newLedger(offlineCfg)
	mustStart(t, l, 0)
	mustSchedule(t, l, 1000, 7200)
	mustClose(t, l, 3000)
	mustClaim(t, l, "c1", 3000)
	data, err := l.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want data", len(data), err)
	}
	restored := newLedger(offlineCfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Watermark() != 3000 || restored.PendingYield() != 0 {
		t.Fatalf("restored watermark/pending = %d/%d, want 3000/0", restored.Watermark(), restored.PendingYield())
	}
	if len(restored.Bands()) != 2 {
		t.Fatalf("restored bands = %+v, want the two settled bands", restored.Bands())
	}
	replay := mustClaim(t, restored, "c1", 3100)
	if !replay.Replay || replay.Amount != 5000 {
		t.Fatalf("replay after restore = %+v, want the first 5000 receipt", replay)
	}
	mustStart(t, restored, 4000)
	next := mustClose(t, restored, 5000)
	if next.Produced != 1000 {
		t.Fatalf("settlement after restore produced = %d, want 1000", next.Produced)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	l := newLedger(offlineCfg)
	mustStart(t, l, 0)
	mustClose(t, l, 2000)
	if err := l.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := l.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := l.Restore([]byte(`{"version":99}`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("wrong version restore error = %v, want ErrBadSnapshot", err)
	}
	if l.PendingYield() != 2000 || l.Watermark() != 2000 {
		t.Fatalf("pending/watermark after bad restores = %d/%d, want 2000/2000", l.PendingYield(), l.Watermark())
	}
	receipt := mustClaim(t, l, "c1", 2000)
	if receipt.Amount != 2000 {
		t.Fatalf("claim after bad restores = %+v, want 2000", receipt)
	}
}
