package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-infra-request-decompress-quota"
)

func testBudgetLimits() impl.BudgetLimits {
	return impl.BudgetLimits{
		MaxConnections:   8,
		GlobalPlainBytes: 65536,
		MaxFramePlain:    4096,
		MaxRatio:         4,
		RatioWarmupBytes: 1024,
		ReservationBytes: 2048,
	}
}

func openTestConn(t *testing.T, l *impl.InflateCreditLedger, connID string, encodings []string) impl.ConnView {
	t.Helper()
	view, err := l.OpenConnection(connID, encodings)
	if err != nil {
		t.Fatalf("OpenConnection(%q, %v): %v", connID, encodings, err)
	}
	return view
}

func chargeTestFrame(t *testing.T, l *impl.InflateCreditLedger, connID string, epoch uint64, wireBytes, plainBytes int64) impl.FrameReceipt {
	t.Helper()
	receipt, err := l.ChargeFrame(connID, epoch, wireBytes, plainBytes)
	if err != nil {
		t.Fatalf("ChargeFrame(%q, %d, %d, %d): %v", connID, epoch, wireBytes, plainBytes, err)
	}
	return receipt
}

func TestFreshGateHoldsFullQuota(t *testing.T) {
	l := impl.NewInflateCreditLedger(testBudgetLimits())
	if got := l.Limits(); got != testBudgetLimits() {
		t.Fatalf("Limits() = %+v, want %+v", got, testBudgetLimits())
	}
	if quota := l.RemainingQuota(); quota != 65536 {
		t.Fatalf("RemainingQuota() = %d, want 65536", quota)
	}
	if active := l.ActiveConnections(); active != 0 {
		t.Fatalf("ActiveConnections() = %d, want 0", active)
	}
	if ids := l.ConnIDs(); len(ids) != 0 {
		t.Fatalf("ConnIDs() = %v, want no connections", ids)
	}
	if _, ok := l.ConnOf("conn-a"); ok {
		t.Fatal("ConnOf returned a connection for an empty gate")
	}
	if stats := l.Stats(); stats.Opened != 0 || stats.Frames != 0 || stats.PlainBytes != 0 || stats.Open != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
}

func TestApplyLimitsReplacesBoundsAndRejectsInvalid(t *testing.T) {
	l := impl.NewInflateCreditLedger(testBudgetLimits())
	want := impl.BudgetLimits{
		MaxConnections:   16,
		GlobalPlainBytes: 131072,
		MaxFramePlain:    8192,
		MaxRatio:         8,
		RatioWarmupBytes: 2048,
		ReservationBytes: 4096,
	}
	if err := l.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := l.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want %+v", got, want)
	}
	bad := []impl.BudgetLimits{
		{MaxConnections: 0, GlobalPlainBytes: 65536, MaxFramePlain: 4096, MaxRatio: 4, RatioWarmupBytes: 1024, ReservationBytes: 2048},
		{MaxConnections: 8, GlobalPlainBytes: 0, MaxFramePlain: 4096, MaxRatio: 4, RatioWarmupBytes: 1024, ReservationBytes: 2048},
		{MaxConnections: 8, GlobalPlainBytes: 65536, MaxFramePlain: 0, MaxRatio: 4, RatioWarmupBytes: 1024, ReservationBytes: 2048},
		{MaxConnections: 8, GlobalPlainBytes: 65536, MaxFramePlain: 4096, MaxRatio: 1, RatioWarmupBytes: 1024, ReservationBytes: 2048},
		{MaxConnections: 8, GlobalPlainBytes: 65536, MaxFramePlain: 4096, MaxRatio: 4, RatioWarmupBytes: -1, ReservationBytes: 2048},
		{MaxConnections: 8, GlobalPlainBytes: 65536, MaxFramePlain: 4096, MaxRatio: 4, RatioWarmupBytes: 1024, ReservationBytes: 0},
		{MaxConnections: 8, GlobalPlainBytes: 4096, MaxFramePlain: 4096, MaxRatio: 4, RatioWarmupBytes: 1024, ReservationBytes: 8192},
	}
	for i, limits := range bad {
		if err := l.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("bad limits %d: ApplyLimits error = %v, want ErrInvalidArgument", i, err)
		}
	}
	if got := l.Limits(); got != want {
		t.Fatalf("Limits() after rejected changes = %+v, want %+v", got, want)
	}
}

func TestOpenConnectionNegotiatesEncoding(t *testing.T) {
	l := impl.NewInflateCreditLedger(testBudgetLimits())
	view := openTestConn(t, l, "conn-a", []string{"br", "gzip", "deflate"})
	want := impl.ConnView{
		ConnID:   "conn-a",
		Encoding: "gzip",
		Epoch:    1,
		State:    impl.ConnStreaming,
		Reserved: 2048,
		Spent:    0,
		Frames:   0,
		Wire:     0,
		Plain:    0,
		Ratio:    0,
		Reason:   "",
	}
	if view != want {
		t.Fatalf("OpenConnection = %+v, want %+v", view, want)
	}
	stored, ok := l.ConnOf("conn-a")
	if !ok || stored != want {
		t.Fatalf("ConnOf = %+v/%v, want the open connection", stored, ok)
	}
	if quota := l.RemainingQuota(); quota != 63488 {
		t.Fatalf("RemainingQuota() = %d, want 63488 after the reservation", quota)
	}
	if ids := l.ConnIDs(); len(ids) != 1 || ids[0] != "conn-a" {
		t.Fatalf("ConnIDs() = %v, want conn-a", ids)
	}
	if active := l.ActiveConnections(); active != 1 {
		t.Fatalf("ActiveConnections() = %d, want 1", active)
	}
	if stats := l.Stats(); stats.Opened != 1 || stats.Open != 1 || stats.ReservedBytes != 2048 {
		t.Fatalf("Stats() = %+v, want one open connection and one reservation", stats)
	}
}

func TestOpenRejectsUnsupportedEncodingAndDuplicate(t *testing.T) {
	l := impl.NewInflateCreditLedger(testBudgetLimits())
	if _, err := l.OpenConnection("", []string{"gzip"}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty connection identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.OpenConnection("conn-x", nil); !errors.Is(err, impl.ErrEncodingUnsupported) {
		t.Fatalf("empty encoding list = %v, want ErrEncodingUnsupported", err)
	}
	if _, err := l.OpenConnection("conn-x", []string{"br", "lzma"}); !errors.Is(err, impl.ErrEncodingUnsupported) {
		t.Fatalf("unsupported encodings = %v, want ErrEncodingUnsupported", err)
	}
	openTestConn(t, l, "conn-a", []string{"gzip"})
	if _, err := l.OpenConnection("conn-a", []string{"deflate"}); !errors.Is(err, impl.ErrConnExists) {
		t.Fatalf("duplicate connection = %v, want ErrConnExists", err)
	}
	if stats := l.Stats(); stats.Opened != 1 || stats.Open != 1 {
		t.Fatalf("Stats() = %+v, want one opened connection", stats)
	}
}

func TestOpenRejectsConnectionCapAndPoolShortfall(t *testing.T) {
	limits := testBudgetLimits()
	limits.MaxConnections = 1
	l := impl.NewInflateCreditLedger(limits)
	openTestConn(t, l, "conn-a", []string{"gzip"})
	if _, err := l.OpenConnection("conn-b", []string{"gzip"}); !errors.Is(err, impl.ErrConnCap) {
		t.Fatalf("connection over the cap = %v, want ErrConnCap", err)
	}

	tight := testBudgetLimits()
	tight.GlobalPlainBytes = 2048
	tight.ReservationBytes = 2048
	m := impl.NewInflateCreditLedger(tight)
	openTestConn(t, m, "conn-a", []string{"deflate"})
	if _, err := m.OpenConnection("conn-b", []string{"gzip"}); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("connection without reserved credit = %v, want ErrQuotaExhausted", err)
	}
	if quota := m.RemainingQuota(); quota != 0 {
		t.Fatalf("RemainingQuota() = %d, want 0", quota)
	}
}

func TestChargeFrameConsumesReservation(t *testing.T) {
	l := impl.NewInflateCreditLedger(testBudgetLimits())
	openTestConn(t, l, "conn-a", []string{"gzip"})
	receipt := chargeTestFrame(t, l, "conn-a", 1, 100, 300)
	if receipt.ConnID != "conn-a" || receipt.FrameNo != 1 || receipt.Epoch != 1 {
		t.Fatalf("ChargeFrame = %+v, want the first frame of the first epoch", receipt)
	}
	if receipt.WireBytes != 100 || receipt.PlainBytes != 300 || receipt.TotalWire != 100 || receipt.TotalPlain != 300 {
		t.Fatalf("ChargeFrame = %+v, want 100 wire and 300 plain bytes", receipt)
	}
	if receipt.WindowRatio < 2.9 || receipt.WindowRatio > 3.1 {
		t.Fatalf("ChargeFrame ratio = %v, want about 3", receipt.WindowRatio)
	}
	if receipt.Compared <= 0 || receipt.Compared > 16 {
		t.Fatalf("ChargeFrame compared %d frames, want 1..16", receipt.Compared)
	}
	view, ok := l.ConnOf("conn-a")
	if !ok || view.Reserved != 1748 || view.Spent != 300 || view.Frames != 1 || view.Wire != 100 || view.Plain != 300 {
		t.Fatalf("ConnOf = %+v/%v, want 1748 reserved and one charged frame", view, ok)
	}
	if quota := l.RemainingQuota(); quota != 63488 {
		t.Fatalf("RemainingQuota() = %d, want the untouched pool of 63488", quota)
	}
	second := chargeTestFrame(t, l, "conn-a", 1, 200, 2000)
	if second.FrameNo != 2 || second.TotalWire != 300 || second.TotalPlain != 2300 {
		t.Fatalf("ChargeFrame = %+v, want the second frame with cumulative totals", second)
	}
	if second.WindowRatio < 7.6 || second.WindowRatio > 7.7 {
		t.Fatalf("ChargeFrame ratio = %v, want about 7.67", second.WindowRatio)
	}
	if view, ok := l.ConnOf("conn-a"); !ok || view.Reserved != 0 {
		t.Fatalf("ConnOf = %+v/%v, want the reservation fully spent by the second frame", view, ok)
	}
	if quota := l.RemainingQuota(); quota != 63236 {
		t.Fatalf("RemainingQuota() = %d, want 63236 after the 252 byte top-up", quota)
	}
	if stats := l.Stats(); stats.Frames != 2 || stats.PlainBytes != 2300 || stats.WireBytes != 300 {
		t.Fatalf("Stats() = %+v, want two frames and the charged bytes", stats)
	}
}

func TestChargeRejectsStaleEpochAndSuspended(t *testing.T) {
	l := impl.NewInflateCreditLedger(testBudgetLimits())
	openTestConn(t, l, "conn-a", []string{"gzip"})
	if _, err := l.ChargeFrame("conn-a", 2, 100, 100); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("frame under a stale epoch = %v, want ErrStaleEpoch", err)
	}
	if count := l.FrameCount("conn-a"); count != 0 {
		t.Fatalf("FrameCount() = %d, want 0 after a stale frame", count)
	}
	chargeTestFrame(t, l, "conn-a", 1, 600, 2400)
	chargeTestFrame(t, l, "conn-a", 1, 400, 1600)
	if _, err := l.ChargeFrame("conn-a", 1, 100, 700); !errors.Is(err, impl.ErrRatioExceeded) {
		t.Fatalf("frame over the ratio gate = %v, want ErrRatioExceeded", err)
	}
	view, ok := l.ConnOf("conn-a")
	if !ok || view.State != impl.ConnSuspended {
		t.Fatalf("ConnOf = %+v/%v, want the suspended connection", view, ok)
	}
	if _, err := l.ChargeFrame("conn-a", 1, 10, 10); !errors.Is(err, impl.ErrConnSuspended) {
		t.Fatalf("frame on a suspended connection = %v, want ErrConnSuspended", err)
	}
	if count := l.FrameCount("conn-a"); count != 2 {
		t.Fatalf("FrameCount() = %d, want 2 after the rejected frames", count)
	}
	if stats := l.Stats(); stats.RatioRejects != 1 || stats.EpochRejects != 1 {
		t.Fatalf("Stats() = %+v, want one ratio and one epoch rejection", stats)
	}
}

func TestFrameInspectorsFollowTheEpoch(t *testing.T) {
	l := impl.NewInflateCreditLedger(testBudgetLimits())
	openTestConn(t, l, "conn-a", []string{"gzip"})
	chargeTestFrame(t, l, "conn-a", 1, 100, 200)
	chargeTestFrame(t, l, "conn-a", 1, 100, 400)
	if count := l.FrameCount("conn-a"); count != 2 {
		t.Fatalf("FrameCount() = %d, want 2", count)
	}
	first, ok := l.FrameAt("conn-a", 1)
	if !ok || first.PlainBytes != 200 || first.FrameNo != 1 {
		t.Fatalf("FrameAt(1) = %+v/%v, want the first frame", first, ok)
	}
	if _, ok := l.FrameAt("conn-a", 3); ok {
		t.Fatal("FrameAt(3) reports a frame that was never charged")
	}
	if frames := l.FrameLedgerOf("conn-a"); len(frames) != 2 || frames[1].PlainBytes != 400 {
		t.Fatalf("FrameLedgerOf = %+v, want two frame receipts", frames)
	}
	if _, err := l.Renegotiate("conn-a", "deflate"); err != nil {
		t.Fatalf("Renegotiate: %v", err)
	}
	if count := l.FrameCount("conn-a"); count != 0 {
		t.Fatalf("FrameCount() after renegotiation = %d, want 0", count)
	}
	if frames := l.FrameLedgerOf("conn-a"); len(frames) != 0 {
		t.Fatalf("FrameLedgerOf after renegotiation = %+v, want no frames", frames)
	}
	receipt := chargeTestFrame(t, l, "conn-a", 2, 50, 150)
	if receipt.FrameNo != 1 || receipt.Epoch != 2 {
		t.Fatalf("ChargeFrame after renegotiation = %+v, want frame 1 of epoch 2", receipt)
	}
	if plain := l.PlainOf("conn-a"); plain != 750 {
		t.Fatalf("PlainOf() = %d, want the cumulative 750 bytes", plain)
	}
}

func TestRenegotiateRotatesEpochAndResumes(t *testing.T) {
	l := impl.NewInflateCreditLedger(testBudgetLimits())
	openTestConn(t, l, "conn-a", []string{"gzip"})
	chargeTestFrame(t, l, "conn-a", 1, 600, 2400)
	chargeTestFrame(t, l, "conn-a", 1, 400, 1600)
	if _, err := l.ChargeFrame("conn-a", 1, 100, 700); !errors.Is(err, impl.ErrRatioExceeded) {
		t.Fatalf("ratio gate error = %v, want ErrRatioExceeded", err)
	}
	view, err := l.Renegotiate("conn-a", "zstd")
	if err != nil {
		t.Fatalf("Renegotiate: %v", err)
	}
	if view.Epoch != 2 || view.State != impl.ConnStreaming || view.Encoding != "zstd" || view.Frames != 0 {
		t.Fatalf("Renegotiate = %+v, want the streaming second-generation connection", view)
	}
	if view.Plain != 4000 || view.Wire != 1000 || view.Spent != 4000 {
		t.Fatalf("Renegotiate = %+v, want the cumulative byte totals preserved", view)
	}
	receipt := chargeTestFrame(t, l, "conn-a", 2, 200, 500)
	if receipt.Epoch != 2 || receipt.FrameNo != 1 || receipt.TotalPlain != 4500 {
		t.Fatalf("ChargeFrame after renegotiation = %+v, want the first frame of the new epoch", receipt)
	}
	if _, err := l.ChargeFrame("conn-a", 1, 10, 10); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("frame under the old epoch = %v, want ErrStaleEpoch", err)
	}
	if _, err := l.Renegotiate("conn-a", "br"); !errors.Is(err, impl.ErrEncodingUnsupported) {
		t.Fatalf("renegotiation to an unsupported encoding = %v, want ErrEncodingUnsupported", err)
	}
	if stats := l.Stats(); stats.Renegotiated != 1 {
		t.Fatalf("Stats() = %+v, want one renegotiation", stats)
	}
}

func TestFrameCapRejectsOversizedPlain(t *testing.T) {
	l := impl.NewInflateCreditLedger(testBudgetLimits())
	openTestConn(t, l, "conn-a", []string{"gzip"})
	if _, err := l.ChargeFrame("conn-a", 1, 10, 4097); !errors.Is(err, impl.ErrFrameCap) {
		t.Fatalf("frame over the plaintext cap = %v, want ErrFrameCap", err)
	}
	if _, err := l.ChargeFrame("conn-a", 1, -1, 10); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("frame with negative wire bytes = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.ChargeFrame("conn-a", 1, 10, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("frame with zero plaintext = %v, want ErrInvalidArgument", err)
	}
	view, ok := l.ConnOf("conn-a")
	if !ok || view.State != impl.ConnStreaming || view.Frames != 0 || view.Reserved != 2048 {
		t.Fatalf("ConnOf = %+v/%v, want the untouched streaming connection", view, ok)
	}
	if stats := l.Stats(); stats.FrameRejects != 1 {
		t.Fatalf("Stats() = %+v, want one frame rejection", stats)
	}
}

func TestGlobalQuotaExhaustionAndReleaseFrees(t *testing.T) {
	limits := testBudgetLimits()
	limits.GlobalPlainBytes = 6144
	limits.MaxRatio = 100
	limits.RatioWarmupBytes = 64
	l := impl.NewInflateCreditLedger(limits)
	openTestConn(t, l, "conn-a", []string{"gzip"})
	openTestConn(t, l, "conn-b", []string{"deflate"})
	chargeTestFrame(t, l, "conn-a", 1, 4096, 4096)
	if _, err := l.ChargeFrame("conn-b", 1, 4096, 4096); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("frame without quota = %v, want ErrQuotaExhausted", err)
	}
	if view, ok := l.ConnOf("conn-b"); !ok || view.State != impl.ConnStreaming {
		t.Fatalf("ConnOf(conn-b) = %+v/%v, want the streaming connection after a quota rejection", view, ok)
	}
	closed, err := l.CloseConnection("conn-b")
	if err != nil {
		t.Fatalf("CloseConnection: %v", err)
	}
	if closed.Reserved != 0 {
		t.Fatalf("CloseConnection = %+v, want the reservation released", closed)
	}
	if quota := l.RemainingQuota(); quota != 2048 {
		t.Fatalf("RemainingQuota() = %d, want the released 2048 bytes", quota)
	}
	if _, err := l.ReserveCredit("conn-a", 1000); err != nil {
		t.Fatalf("ReserveCredit: %v", err)
	}
	chargeTestFrame(t, l, "conn-a", 1, 1000, 1000)
	if stats := l.Stats(); stats.BudgetRejects != 1 {
		t.Fatalf("Stats() = %+v, want one budget rejection", stats)
	}
}

func TestReserveAndReleaseCredit(t *testing.T) {
	l := impl.NewInflateCreditLedger(testBudgetLimits())
	openTestConn(t, l, "conn-a", []string{"gzip"})
	view, err := l.ReserveCredit("conn-a", 2048)
	if err != nil {
		t.Fatalf("ReserveCredit: %v", err)
	}
	if view.Reserved != 4096 {
		t.Fatalf("ReserveCredit = %+v, want 4096 reserved", view)
	}
	if quota := l.RemainingQuota(); quota != 61440 {
		t.Fatalf("RemainingQuota() = %d, want 61440", quota)
	}
	view, err = l.ReleaseCredit("conn-a", 1024)
	if err != nil {
		t.Fatalf("ReleaseCredit: %v", err)
	}
	if view.Reserved != 3072 {
		t.Fatalf("ReleaseCredit = %+v, want 3072 reserved", view)
	}
	if quota := l.RemainingQuota(); quota != 62464 {
		t.Fatalf("RemainingQuota() = %d, want 62464", quota)
	}
	if _, err := l.ReleaseCredit("conn-a", 4096); !errors.Is(err, impl.ErrCreditOverdraw) {
		t.Fatalf("over release = %v, want ErrCreditOverdraw", err)
	}
	if reserved := l.ReservedOf("conn-a"); reserved != 3072 {
		t.Fatalf("ReservedOf() = %d, want 3072 after the rejected release", reserved)
	}
	if _, err := l.ReserveCredit("conn-a", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero reserve = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.ReleaseCredit("conn-a", -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative release = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.ReserveCredit("ghost", 1); !errors.Is(err, impl.ErrConnUnknown) {
		t.Fatalf("reserve on an unknown connection = %v, want ErrConnUnknown", err)
	}
	if stats := l.Stats(); stats.ReservedBytes != 4096 || stats.ReleasedBytes != 1024 {
		t.Fatalf("Stats() = %+v, want the reserved and released byte counters", stats)
	}
}

func TestCloseReleasesReservation(t *testing.T) {
	l := impl.NewInflateCreditLedger(testBudgetLimits())
	openTestConn(t, l, "conn-a", []string{"gzip"})
	chargeTestFrame(t, l, "conn-a", 1, 100, 500)
	view, err := l.CloseConnection("conn-a")
	if err != nil {
		t.Fatalf("CloseConnection: %v", err)
	}
	if view.State != impl.ConnClosed || view.Reserved != 0 || view.Plain != 500 {
		t.Fatalf("CloseConnection = %+v, want the closed connection with its bytes kept", view)
	}
	if quota := l.RemainingQuota(); quota != 65536 {
		t.Fatalf("RemainingQuota() = %d, want the full quota back", quota)
	}
	if active := l.ActiveConnections(); active != 0 {
		t.Fatalf("ActiveConnections() = %d, want 0", active)
	}
	if _, err := l.CloseConnection("conn-a"); !errors.Is(err, impl.ErrConnClosed) {
		t.Fatalf("second CloseConnection = %v, want ErrConnClosed", err)
	}
	if _, err := l.ChargeFrame("conn-a", 1, 10, 10); !errors.Is(err, impl.ErrConnClosed) {
		t.Fatalf("frame on a closed connection = %v, want ErrConnClosed", err)
	}
	if stats := l.Stats(); stats.Closed != 1 || stats.Open != 0 {
		t.Fatalf("Stats() = %+v, want one closed connection", stats)
	}
}

func TestAbortRecordsReasonAndReleases(t *testing.T) {
	l := impl.NewInflateCreditLedger(testBudgetLimits())
	openTestConn(t, l, "conn-a", []string{"gzip"})
	chargeTestFrame(t, l, "conn-a", 1, 100, 300)
	view, err := l.AbortConnection("conn-a", "upstream reset the connection")
	if err != nil {
		t.Fatalf("AbortConnection: %v", err)
	}
	if view.State != impl.ConnAborted || view.Reason != "upstream reset the connection" || view.Reserved != 0 {
		t.Fatalf("AbortConnection = %+v, want the aborted connection with its reason", view)
	}
	stored, ok := l.ConnOf("conn-a")
	if !ok || stored.State != impl.ConnAborted || stored.Plain != 300 {
		t.Fatalf("ConnOf = %+v/%v, want the aborted connection kept for inspection", stored, ok)
	}
	if reason := l.ReasonOf("conn-a"); reason != "upstream reset the connection" {
		t.Fatalf("ReasonOf() = %q, want the abort reason", reason)
	}
	if quota := l.RemainingQuota(); quota != 65536 {
		t.Fatalf("RemainingQuota() = %d, want the full quota back", quota)
	}
	if _, err := l.AbortConnection("conn-a", "again"); !errors.Is(err, impl.ErrConnAborted) {
		t.Fatalf("second AbortConnection = %v, want ErrConnAborted", err)
	}
	if _, err := l.ChargeFrame("conn-a", 1, 10, 10); !errors.Is(err, impl.ErrConnAborted) {
		t.Fatalf("frame on an aborted connection = %v, want ErrConnAborted", err)
	}
	if stats := l.Stats(); stats.Aborted != 1 {
		t.Fatalf("Stats() = %+v, want one aborted connection", stats)
	}
}

func TestExportLedgerResumesQuotaAndEpoch(t *testing.T) {
	l := impl.NewInflateCreditLedger(testBudgetLimits())
	openTestConn(t, l, "conn-a", []string{"gzip"})
	chargeTestFrame(t, l, "conn-a", 1, 100, 300)
	if _, err := l.Renegotiate("conn-a", "deflate"); err != nil {
		t.Fatalf("Renegotiate: %v", err)
	}
	chargeTestFrame(t, l, "conn-a", 2, 200, 700)
	openTestConn(t, l, "conn-b", []string{"zstd"})
	chargeTestFrame(t, l, "conn-b", 3, 100, 400)
	data, err := l.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportLedger returned an empty payload")
	}
	target := impl.NewInflateCreditLedger(impl.BudgetLimits{
		MaxConnections:   1,
		GlobalPlainBytes: 4096,
		MaxFramePlain:    1,
		MaxRatio:         2,
		RatioWarmupBytes: 0,
		ReservationBytes: 1,
	})
	if err := target.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger: %v", err)
	}
	if got := target.Limits(); got != testBudgetLimits() {
		t.Fatalf("Limits() after load = %+v, want %+v", got, testBudgetLimits())
	}
	first, ok := target.ConnOf("conn-a")
	if !ok || first.Epoch != 2 || first.Encoding != "deflate" || first.Frames != 1 || first.Plain != 1000 || first.Spent != 1000 {
		t.Fatalf("ConnOf(conn-a) after load = %+v/%v, want the renegotiated connection", first, ok)
	}
	second, ok := target.ConnOf("conn-b")
	if !ok || second.Epoch != 3 || second.State != impl.ConnStreaming || second.Plain != 400 {
		t.Fatalf("ConnOf(conn-b) after load = %+v/%v, want the streaming connection", second, ok)
	}
	if receipt, ok := target.FrameAt("conn-a", 1); !ok || receipt.PlainBytes != 700 || receipt.Epoch != 2 {
		t.Fatalf("FrameAt(conn-a, 1) after load = %+v/%v, want the epoch-two frame", receipt, ok)
	}
	if quota := target.RemainingQuota(); quota != 61440 {
		t.Fatalf("RemainingQuota() after load = %d, want the restored 61440", quota)
	}
	if _, err := target.ChargeFrame("conn-a", 1, 10, 10); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("frame under the restored old epoch = %v, want ErrStaleEpoch", err)
	}
	resumed := chargeTestFrame(t, target, "conn-a", 2, 100, 200)
	if resumed.FrameNo != 2 || resumed.TotalPlain != 1200 {
		t.Fatalf("ChargeFrame after load = %+v, want frame 2 with the restored totals", resumed)
	}
	if stats := target.Stats(); stats.Frames != 4 || stats.Renegotiated != 1 || stats.Opened != 2 {
		t.Fatalf("Stats() after load = %+v, want the restored counters plus one frame", stats)
	}
}

func TestLoadLedgerRejectsMalformedPayloads(t *testing.T) {
	l := impl.NewInflateCreditLedger(testBudgetLimits())
	openTestConn(t, l, "conn-a", []string{"gzip"})
	chargeTestFrame(t, l, "conn-a", 1, 100, 300)
	data, err := l.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger: %v", err)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{
		nil,
		{},
		[]byte("not-an-inflate-ledger"),
		data[:len(data)/2],
		corrupt,
		append([]byte{0}, data...),
	}
	for i, payload := range bad {
		if err := l.LoadLedger(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("LoadLedger(payload %d) = %v, want ErrBadLedger", i, err)
		}
		view, ok := l.ConnOf("conn-a")
		if !ok || view.Frames != 1 || view.Plain != 300 || view.Epoch != 1 {
			t.Fatalf("connection after rejected payload %d = %+v/%v, want the untouched connection", i, view, ok)
		}
		if quota := l.RemainingQuota(); quota != 63488 {
			t.Fatalf("RemainingQuota after rejected payload %d = %d, want 63488", i, quota)
		}
	}
}

func TestConcurrentDifferentConnectionsCharge(t *testing.T) {
	limits := testBudgetLimits()
	limits.MaxConnections = 16
	l := impl.NewInflateCreditLedger(limits)
	const workers = 8
	for i := 0; i < workers; i++ {
		openTestConn(t, l, fmt.Sprintf("conn-c%02d", i), []string{"gzip"})
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = l.ChargeFrame(fmt.Sprintf("conn-c%02d", i), 1, 64, 256)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("connection %d failed: %v", i, err)
		}
	}
	for i := 0; i < workers; i++ {
		id := fmt.Sprintf("conn-c%02d", i)
		view, ok := l.ConnOf(id)
		if !ok || view.Frames != 1 || view.Plain != 256 || view.Reserved != 1792 {
			t.Fatalf("ConnOf(%q) = %+v/%v, want one charged frame", id, view, ok)
		}
	}
	if quota := l.RemainingQuota(); quota != 65536-workers*2048 {
		t.Fatalf("RemainingQuota() = %d, want one reservation per connection", quota)
	}
	if stats := l.Stats(); stats.Frames != workers || stats.PlainBytes != workers*256 {
		t.Fatalf("Stats() = %+v, want %d charged frames", stats, workers)
	}
}

func TestWideFrameChargeMeetsBudget(t *testing.T) {
	const conns = 50000
	const frames = 100000
	const compareBudget = 16
	limits := impl.BudgetLimits{
		MaxConnections:   conns + 8,
		GlobalPlainBytes: 128000000,
		MaxFramePlain:    4096,
		MaxRatio:         10000,
		RatioWarmupBytes: 0,
		ReservationBytes: 2048,
	}
	l := impl.NewInflateCreditLedger(limits)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := 0; i < conns; i++ {
		id := fmt.Sprintf("conn-%06d", i)
		if _, err := l.OpenConnection(id, []string{"gzip"}); err != nil {
			t.Fatalf("OpenConnection(%q): %v", id, err)
		}
		for frame := 0; frame < 2; frame++ {
			if _, err := l.ChargeFrame(id, 1, 64, 512); err != nil {
				t.Fatalf("ChargeFrame(%q, frame %d): %v", id, frame, err)
			}
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 80<<20 {
		t.Fatalf("%d connections and %d frames use %d bytes, want at most 80 MiB", conns, frames, used)
	}
	if stats := l.Stats(); stats.Frames != frames {
		t.Fatalf("Stats() = %+v, want %d charged frames", stats, frames)
	}
	if _, err := l.OpenConnection("probe", []string{"deflate"}); err != nil {
		t.Fatalf("OpenConnection(probe): %v", err)
	}
	const probes = 2000
	latencies := make([]time.Duration, 0, probes)
	for i := 0; i < probes; i++ {
		start := time.Now()
		receipt, err := l.ChargeFrame("probe", 1, 64, 64)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("ChargeFrame(probe): %v", err)
		}
		if receipt.FrameNo != i+1 {
			t.Fatalf("ChargeFrame(probe) frame = %d, want %d", receipt.FrameNo, i+1)
		}
		if receipt.Compared <= 0 || receipt.Compared > compareBudget {
			t.Fatalf("ChargeFrame(probe) compared %d frames, want 1..%d", receipt.Compared, compareBudget)
		}
		latencies = append(latencies, elapsed)
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p99 := latencies[len(latencies)*99/100-1]
	if p99 > 120*time.Microsecond {
		t.Fatalf("%d connections p99 frame charge = %v, want at most 120us", conns, p99)
	}
}
