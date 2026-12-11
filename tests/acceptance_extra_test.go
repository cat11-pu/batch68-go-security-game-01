package task

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-ssh-hostkey-rotation-ledger"
)

func bigLimits() impl.RotationLimits {
	return impl.RotationLimits{
		MaxHosts:            70000,
		MaxKeysPerHost:      8,
		MaxOpenWindows:      40000,
		MaxOverlap:          60,
		MaxComparePerVerify: 10,
	}
}

func enrollOffer(t *testing.T, l *impl.HostKeyRotationLedger, host, fp string) {
	t.Helper()
	if _, err := l.EnrollHost(host); err != nil {
		t.Fatalf("EnrollHost(%q): %v", host, err)
	}
	if _, err := l.OfferKey(host, fp); err != nil {
		t.Fatalf("OfferKey(%q,%q): %v", host, fp, err)
	}
}

// 同一窗口的两条并发封印请求只能成功一次，代际只前移一代。
func TestDoubleSealAdvancesGenerationOnce(t *testing.T) {
	l := impl.NewHostKeyRotationLedger(testRotationLimits())
	enrollOffer(t, l, "h", "old")
	if _, err := l.OfferKey("h", "new"); err != nil {
		t.Fatal(err)
	}
	window := openTestWindow(t, l, "h", "new", 5)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	for i := 0; i < 2; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = l.SealWindow(window.WindowID)
		}(i)
	}
	wg.Wait()

	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		} else if !errors.Is(err, impl.ErrWindowSealed) {
			t.Fatalf("second seal error = %v, want ErrWindowSealed", err)
		}
	}
	if ok != 1 {
		t.Fatalf("successful seals = %d, want exactly 1", ok)
	}
	host, _ := l.HostOf("h")
	if host.Generation != 2 || host.Primary != "new" {
		t.Fatalf("host = %+v, want generation 2 with new primary", host)
	}
	if _, err := l.SealWindow(window.WindowID); !errors.Is(err, impl.ErrWindowSealed) {
		t.Fatalf("third seal error = %v, want ErrWindowSealed", err)
	}
	if host, _ = l.HostOf("h"); host.Generation != 2 {
		t.Fatalf("generation drifted to %d, want 2", host.Generation)
	}
}

// 关窗后候选钥立即退出可验证集合，主钥与代际保持不变。
func TestClosedWindowCandidateRejected(t *testing.T) {
	l := impl.NewHostKeyRotationLedger(testRotationLimits())
	enrollOffer(t, l, "h", "old")
	if _, err := l.OfferKey("h", "new"); err != nil {
		t.Fatal(err)
	}
	window := openTestWindow(t, l, "h", "new", 5)

	// 窗口打开期间候选钥可被接受。
	v, err := l.VerifyOffer("c", "h", "new", 1)
	if err != nil || !v.Trusted || v.Comparisons > 10 {
		t.Fatalf("open-window verify = %+v/%v", v, err)
	}
	if _, err := l.CloseWindow(window.WindowID); err != nil {
		t.Fatal(err)
	}
	if _, err := l.VerifyOffer("c", "h", "new", 1); !errors.Is(err, impl.ErrKeyRetired) {
		t.Fatalf("closed candidate error = %v, want ErrKeyRetired", err)
	}
	host, _ := l.HostOf("h")
	if host.Generation != 1 || host.Primary != "old" || host.Staged != 0 {
		t.Fatalf("host after close = %+v, want unchanged primary", host)
	}
	if _, err := l.CloseWindow(window.WindowID); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("double close error = %v, want ErrWindowClosed", err)
	}
}

// 主机退休后旧主钥与全部密钥都无法再通过验证，冻结载入也不复活。
func TestRetiredHostKeysRejectedAndSurviveFreeze(t *testing.T) {
	l := impl.NewHostKeyRotationLedger(testRotationLimits())
	enrollOffer(t, l, "h", "old")
	if _, err := l.OfferKey("h", "new"); err != nil {
		t.Fatal(err)
	}
	window := openTestWindow(t, l, "h", "new", 5)
	if _, err := l.SealWindow(window.WindowID); err != nil {
		t.Fatal(err)
	}
	if _, err := l.RetireHost("h"); err != nil {
		t.Fatal(err)
	}
	for _, offer := range []struct {
		fp string
		g  int
	}{
		{"old", 1},
		{"new", 2},
	} {
		if _, err := l.VerifyOffer("c", "h", offer.fp, offer.g); !errors.Is(err, impl.ErrHostRetired) {
			t.Fatalf("retired verify %v error = %v, want ErrHostRetired", offer, err)
		}
	}

	data, err := l.FreezeLedger()
	if err != nil {
		t.Fatal(err)
	}
	loaded := impl.NewHostKeyRotationLedger(testRotationLimits())
	if err := loaded.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger: %v", err)
	}
	host, ok := loaded.HostOf("h")
	if !ok || host.State != impl.HostRetired || host.Generation != 2 || host.Primary != "new" {
		t.Fatalf("loaded retired host = %+v/%v", host, ok)
	}
	if _, err := loaded.VerifyOffer("c", "h", "old", 1); !errors.Is(err, impl.ErrHostRetired) {
		t.Fatalf("retired verify after load error = %v", err)
	}
}

// 多代轮换后冻结再载入，代际、窗口剩余重叠与钉扎逐项一致且不回退。
func TestFreezeLoadPreservesGenerationsWindowsPins(t *testing.T) {
	l := impl.NewHostKeyRotationLedger(testRotationLimits())
	enrollOffer(t, l, "h", "k1")
	if _, err := l.OfferKey("h", "k2"); err != nil {
		t.Fatal(err)
	}
	w1 := openTestWindow(t, l, "h", "k2", 7)
	if _, err := l.SealWindow(w1.WindowID); err != nil {
		t.Fatal(err)
	}
	if _, err := l.OfferKey("h", "k3"); err != nil {
		t.Fatal(err)
	}
	w2 := openTestWindow(t, l, "h", "k3", 4)
	if _, err := l.PinClient("c", "h", "k2", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := l.PinClient("c", "h", "k3", 2); err != nil {
		t.Fatalf("pin staged key generation = %v", err)
	}
	if pin, err := l.PinClient("c", "h", "k3", 2); err != nil || pin.Generation != 2 {
		t.Fatalf("pin = %+v err=%v", pin, err)
	}

	data, err := l.FreezeLedger()
	if err != nil {
		t.Fatal(err)
	}
	loaded := impl.NewHostKeyRotationLedger(testRotationLimits())
	if err := loaded.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger: %v", err)
	}
	host, _ := loaded.HostOf("h")
	if host.Generation != 2 || host.Primary != "k2" || host.Staged != 1 {
		t.Fatalf("loaded host = %+v, want gen 2 primary k2 staged 1", host)
	}
	win, ok := loaded.WindowOf(w2.WindowID)
	if !ok || win.State != impl.WindowOpen || win.Remaining != 4 ||
		win.FromGeneration != 2 || win.ToGeneration != 3 {
		t.Fatalf("loaded window = %+v/%v", win, ok)
	}
	pin, ok := loaded.PinOf("c", "h")
	if !ok || pin.Fingerprint != "k3" || pin.Generation != 2 {
		t.Fatalf("loaded pin = %+v/%v", pin, ok)
	}
	// 载入后继续封印仍只前移一代，旧主钥退休。
	sealed, err := loaded.SealWindow(w2.WindowID)
	if err != nil {
		t.Fatal(err)
	}
	if sealed.Generation != 3 || sealed.Primary != "k3" {
		t.Fatalf("sealed after load = %+v", sealed)
	}
	if k2, _ := loaded.KeyOf("h", "k2"); k2.State != impl.KeyRetired {
		t.Fatalf("k2 = %+v, want retired", k2)
	}
	if _, err := loaded.VerifyOffer("unpinned-client", "h", "k2", 2); !errors.Is(err, impl.ErrKeyRetired) {
		t.Fatalf("old primary after seal error = %v, want ErrKeyRetired", err)
	}
}

// 拒绝路径必须 100% 覆盖且无副作用。
func TestRejectionPathsHaveNoSideEffects(t *testing.T) {
	l := impl.NewHostKeyRotationLedger(testRotationLimits())
	enrollOffer(t, l, "h", "k1")
	if _, err := l.OfferKey("h", "k2"); err != nil {
		t.Fatal(err)
	}
	window := openTestWindow(t, l, "h", "k2", 5)

	// 重复指纹。
	if _, err := l.OfferKey("h", "k2"); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("dup key error = %v", err)
	}
	// 已吊销密钥。
	if _, err := l.RevokeKey("h", "k2"); err != nil {
		t.Fatal(err)
	}
	if _, err := l.VerifyOffer("c", "h", "k2", 1); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("revoked verify error not ErrKeyRevoked")
	}
	// 已封窗口拒绝重复开窗/封印。
	if _, err := l.SealWindow(window.WindowID); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("seal revoked candidate error = %v", err)
	}
	if _, err := l.OpenWindow("h", "k2", 5); !errors.Is(err, impl.ErrWindowExists) {
		t.Fatalf("reopen while open error = %v, want ErrWindowExists", err)
	}
	if _, err := l.CloseWindow(window.WindowID); err != nil {
		t.Fatalf("CloseWindow: %v", err)
	}
	if _, err := l.OpenWindow("h", "k2", 5); !errors.Is(err, impl.ErrKeyRetired) {
		t.Fatalf("open retired candidate error = %v, want ErrKeyRetired", err)
	}
	// 未知主机与未知密钥。
	if _, err := l.VerifyOffer("c", "ghost", "k1", 1); !errors.Is(err, impl.ErrHostUnknown) {
		t.Fatalf("unknown host error mismatch")
	}
	if _, err := l.VerifyOffer("c", "h", "ghost", 1); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("unknown key error mismatch")
	}
	// 钉扎不符：先吊销状态不影响钉扎判断。
	if _, err := l.PinClient("c", "h", "k1", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := l.VerifyOffer("c", "h", "k1", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("bad generation error mismatch")
	}
	if _, err := l.VerifyOffer("c", "h", "other", 1); !errors.Is(err, impl.ErrPinMismatch) {
		t.Fatalf("pin mismatch error mismatch")
	}
	if _, err := l.VerifyOffer("c", "h", "k1", 1); err != nil {
		t.Fatalf("pinned primary verify failed: %v", err)
	}
	// 无副作用：窗口仍开着、计数稳定。
	if win, _ := l.WindowOf(window.WindowID); win.State != impl.WindowClosed {
		t.Fatalf("window state = %s, want closed after explicit close", win.State)
	}
	if l.HostCount() != 1 || l.KeyCount("h") != 2 || l.WindowCount() != 1 {
		t.Fatalf("counts drifted: hosts=%d keys=%d windows=%d", l.HostCount(), l.KeyCount("h"), l.WindowCount())
	}
}

// 六万台主机 / 十五万把密钥下验证 p99 <= 700us，比较次数 <= 10。
func TestScaleVerificationLatency(t *testing.T) {
	if testing.Short() {
		t.Skip("scale test skipped in short mode")
	}
	const hosts = 60000
	const extraKeys = 90000
	l := impl.NewHostKeyRotationLedger(bigLimits())
	for i := 0; i < hosts; i++ {
		host := fmt.Sprintf("h%05d.example", i)
		enrollOffer(t, l, host, fmt.Sprintf("fp-%05d-a", i))
	}
	for i := 0; i < extraKeys; i++ {
		host := fmt.Sprintf("h%05d.example", i%hosts)
		if _, err := l.OfferKey(host, fmt.Sprintf("fp-%05d-x%d", i%hosts, i)); err != nil {
			t.Fatalf("extra offer %d: %v", i, err)
		}
	}
	if got := l.HostCount(); got != hosts {
		t.Fatalf("HostCount = %d, want %d", got, hosts)
	}

	const samples = 20000
	latencies := make([]int64, samples)
	for i := 0; i < samples; i++ {
		host := fmt.Sprintf("h%05d.example", (i*7919)%hosts)
		fp := fmt.Sprintf("fp-%05d-a", (i*7919)%hosts)
		start := nanotime()
		v, err := l.VerifyOffer(fmt.Sprintf("client-%d", i), host, fp, 1)
		latencies[i] = nanotime() - start
		if err != nil || !v.Trusted {
			t.Fatalf("verify %d = %+v/%v", i, v, err)
		}
		if v.Comparisons > 10 {
			t.Fatalf("comparisons = %d, want <= 10", v.Comparisons)
		}
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p99 := latencies[int(float64(samples)*0.99)]
	p99us := float64(p99) / 1000.0
	t.Logf("p99 = %.1f us, max = %.1f us", p99us, float64(latencies[samples-1])/1000.0)
	if p99us > 700.0 {
		t.Fatalf("p99 = %.1f us, want <= 700", p99us)
	}
}
