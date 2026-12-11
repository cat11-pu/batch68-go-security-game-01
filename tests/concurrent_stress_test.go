package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-ssh-hostkey-rotation-ledger"
)

// 每个窗口被多个 goroutine 并发封印，全局只能成功一次，代际恰好前移一代。
func TestConcurrentSealIsIdempotentUnderContention(t *testing.T) {
	const hosts = 32
	const sealers = 6
	limits := testRotationLimits()
	limits.MaxHosts = hosts
	limits.MaxOpenWindows = hosts
	limits.MaxKeysPerHost = 4
	l := impl.NewHostKeyRotationLedger(limits)
	windowByHost := make(map[string]string, hosts)
	for i := 0; i < hosts; i++ {
		host := fmt.Sprintf("h%02d", i)
		enrollTestHost(t, l, host)
		if _, err := l.OfferKey(host, "old"); err != nil {
			t.Fatal(err)
		}
		if _, err := l.OfferKey(host, "new"); err != nil {
			t.Fatal(err)
		}
		windowByHost[host] = openTestWindow(t, l, host, "new", 9).WindowID
	}

	var wg sync.WaitGroup
	success := make([]int, hosts)
	var successMu sync.Mutex
	wg.Add(hosts * sealers)
	for i := 0; i < hosts; i++ {
		host := fmt.Sprintf("h%02d", i)
		for s := 0; s < sealers; s++ {
			go func(host string) {
				defer wg.Done()
				view, err := l.SealWindow(windowByHost[host])
				if err == nil {
					if view.Generation != 2 || view.Primary != "new" {
						t.Errorf("seal view = %+v, want gen 2 new", view)
					}
					successMu.Lock()
					success[hostIndex(host)]++
					successMu.Unlock()
					return
				}
				if !errors.Is(err, impl.ErrWindowSealed) {
					t.Errorf("seal %s error = %v, want ErrWindowSealed", host, err)
				}
			}(host)
		}
	}
	wg.Wait()
	for i := 0; i < hosts; i++ {
		if success[i] != 1 {
			t.Fatalf("host %d successful seals = %d, want exactly 1", i, success[i])
		}
		host := fmt.Sprintf("h%02d", i)
		view, ok := l.HostOf(host)
		if !ok || view.Generation != 2 || view.Primary != "new" {
			t.Fatalf("host %s = %+v/%v, want gen 2 primary new", host, view, ok)
		}
		if _, err := l.VerifyOffer("c", host, "old", 1); !errors.Is(err, impl.ErrKeyRetired) {
			t.Fatalf("old key for %s error = %v, want ErrKeyRetired", host, err)
		}
	}
}

func hostIndex(host string) int {
	var n int
	fmt.Sscanf(host, "h%02d", &n)
	return n
}
