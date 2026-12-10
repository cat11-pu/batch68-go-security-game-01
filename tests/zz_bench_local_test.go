package task

import (
	"testing"

	impl "gsb/batch68-go-game-trade-request-queue"
)

func BenchmarkZZSweep50kOnce(b *testing.B) {
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		q := zzLocalBuildWideQueue(b, 50000, true)
		b.StartTimer()
		report, err := q.Sweep(1000)
		if err != nil || report.Expired != 50000 {
			b.Fatalf("report=%+v err=%v", report, err)
		}
	}
}

func BenchmarkZZSubmit50k(b *testing.B) {
	cfg := impl.TradeConfig{MaxRequests: 100000, MaxSessions: 100000, MaxScan: 50000, RequestTTL: 1000}
	for i := 0; i < b.N; i++ {
		q := impl.NewTradeQueue(cfg)
		for j := 0; j < 50000; j++ {
			_, err := q.Submit(impl.TradeRequest{
				ID:   "b-req-" + string(rune('a'+j%26)) + "-" + itoaBench(j),
				From: "b-from-" + itoaBench(j),
				To:   "b-to-" + itoaBench(j),
			}, 0)
			if err != nil {
				b.Fatal(err)
			}
		}
	}
}

func itoaBench(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
