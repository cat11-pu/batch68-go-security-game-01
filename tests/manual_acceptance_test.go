package task

import (
	"errors"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-infra-audit-hash-chain"
)

func TestManualChainAlertAndLoad(t *testing.T) {
	cfg := testDeskLimits()
	cfg.MaxSegments = 16
	cfg.MaxEntries = 1024
	cfg.MaxSegmentEntries = 32
	cfg.MaxPayloadBytes = 1024
	cfg.MaxAlerts = 128
	d := impl.NewAuditAnchorDesk(cfg)
	if err := d.SetPayloadBudget(1 << 20); err != nil {
		t.Fatal(err)
	}

	openTestSegment(t, d, 1)
	appendTestEntry(t, d, "ops", "restart", "abc")
	closeTestSegment(t, d, 1)
	a1 := anchorTestSegment(t, d, 1)
	if _, err := d.AppendEntry("ops", "late", []byte("x")); !errors.Is(err, impl.ErrSegmentSealed) {
		t.Fatalf("late append: %v", err)
	}
	openTestSegment(t, d, 2)
	appendTestEntry(t, d, "ops", "deploy", "def")
	closeTestSegment(t, d, 2)
	a2 := anchorTestSegment(t, d, 2)
	if a2.PreviousDigest != a1.RootDigest || a2.RootDigest == a1.RootDigest {
		t.Fatalf("anchor chain: %+v then %+v", a1, a2)
	}

	alerts := d.ListAlerts()
	if len(alerts) != 1 {
		t.Fatalf("alerts = %+v", alerts)
	}
	alert := alerts[0]
	if _, err := d.AcknowledgeAlert(alert.AlertID, "ops"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.CloseAlert(alert.AlertID, "sha256:closed"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.AppendEntry("ops", "late", []byte("x")); !errors.Is(err, impl.ErrSegmentSealed) {
		t.Fatalf("late append after alert close: %v", err)
	}
	alerts = d.ListAlerts()
	if len(alerts) != 2 {
		t.Fatalf("alerts after close: %+v", alerts)
	}
	reopened := alerts[1]
	if reopened.AlertID == alert.AlertID || reopened.State != impl.AlertOpen {
		t.Fatalf("alert did not reopen: old=%+v new=%+v", alert, reopened)
	}

	data, err := d.ExportDesk()
	if err != nil {
		t.Fatal(err)
	}
	restored := impl.NewAuditAnchorDesk(cfg)
	if err := restored.LoadDesk(data); err != nil {
		t.Fatal(err)
	}
	if got, _ := restored.HeadAnchor(); got != a2 {
		t.Fatalf("head after load = %+v, want %+v", got, a2)
	}
	if _, err := restored.AppendEntry("ops", "late", []byte("x")); !errors.Is(err, impl.ErrSegmentSealed) {
		t.Fatalf("append after load into anchored head = %v", err)
	}

	bad := append([]byte(nil), data...)
	for i := range bad {
		if bad[i] == '2' {
			bad[i] = '3'
			break
		}
	}
	if err := restored.LoadDesk(bad); !errors.Is(err, impl.ErrBadDesk) {
		t.Fatalf("tampered load = %v", err)
	}
}

func TestManualConcurrentSameAck(t *testing.T) {
	d := impl.NewAuditAnchorDesk(testDeskLimits())
	openTestSegment(t, d, 1)
	appendTestEntry(t, d, "ops", "restart", "abc")
	closeTestSegment(t, d, 1)
	anchorTestSegment(t, d, 1)
	raiseTestAlert(t, d, impl.AlertDrift, 1, "late-write")
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = d.AcknowledgeAlert(1, "ops")
		}(i)
	}
	wg.Wait()
	if errs[0] == nil && errs[1] == nil {
		t.Fatal("both acknowledgements succeeded")
	}
	if d.Stats().Acknowledged != 1 {
		t.Fatalf("Acknowledged = %d", d.Stats().Acknowledged)
	}
}

func TestManualAppendScale(t *testing.T) {
	for _, count := range []int{50000, 100000} {
		t.Run(time.Duration(count).String(), func(t *testing.T) {
			cfg := impl.DeskLimits{
				MaxSegments:         count/1024 + 1,
				MaxEntries:          count,
				MaxSegmentEntries:   1024,
				MaxPayloadBytes:     128,
				MaxAlerts:           128,
				MaxComparePerAppend: 96,
			}
			d := impl.NewAuditAnchorDesk(cfg)
			if err := d.SetPayloadBudget(count * 128); err != nil {
				t.Fatal(err)
			}
			payload := []byte("0123456789abcdef")
			durations := make([]time.Duration, 0, count)
			for i := 0; i < count; i++ {
				if i%cfg.MaxSegmentEntries == 0 {
					if i > 0 {
						if _, err := d.CloseSegment(uint64(i / cfg.MaxSegmentEntries)); err != nil {
							t.Fatal(err)
						}
					}
					if _, err := d.OpenSegment(uint64(i/cfg.MaxSegmentEntries + 1)); err != nil {
						t.Fatal(err)
					}
				}
				start := time.Now()
				if _, err := d.AppendEntry("ops", "event", payload); err != nil {
					t.Fatal(err)
				}
				durations = append(durations, time.Since(start))
			}
			sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
			p99 := durations[(len(durations)*99)/100]
			runtime.GC()
			var ms runtime.MemStats
			runtime.ReadMemStats(&ms)
			runtime.KeepAlive(d)
			t.Logf("count=%d p99=%s heap=%d MiB", count, p99, ms.Alloc>>20)
			if p99 > 1200*time.Microsecond {
				t.Fatalf("p99 = %s", p99)
			}
			if ms.Alloc > 112<<20 {
				t.Fatalf("heap = %d MiB", ms.Alloc>>20)
			}
		})
	}
}
