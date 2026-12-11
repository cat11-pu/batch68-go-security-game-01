package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-ssh-hostkey-rotation-ledger"
)

func testRotationLimits() impl.RotationLimits {
	return impl.RotationLimits{
		MaxHosts:            8,
		MaxKeysPerHost:      6,
		MaxOpenWindows:      4,
		MaxOverlap:          30,
		MaxComparePerVerify: 8,
	}
}

func enrollTestHost(t *testing.T, l *impl.HostKeyRotationLedger, host string) impl.HostView {
	t.Helper()
	view, err := l.EnrollHost(host)
	if err != nil {
		t.Fatalf("EnrollHost(%q) failed: %v", host, err)
	}
	return view
}

func offerTestKey(t *testing.T, l *impl.HostKeyRotationLedger, host, fingerprint string) impl.KeyView {
	t.Helper()
	view, err := l.OfferKey(host, fingerprint)
	if err != nil {
		t.Fatalf("OfferKey(%q, %q) failed: %v", host, fingerprint, err)
	}
	return view
}

func openTestWindow(t *testing.T, l *impl.HostKeyRotationLedger, host, fingerprint string, overlap int) impl.WindowView {
	t.Helper()
	view, err := l.OpenWindow(host, fingerprint, overlap)
	if err != nil {
		t.Fatalf("OpenWindow(%q, %q, %d) failed: %v", host, fingerprint, overlap, err)
	}
	return view
}

func TestApplyLimitsReplacesRotationBounds(t *testing.T) {
	l := impl.NewHostKeyRotationLedger(testRotationLimits())
	if got := l.Limits(); got != testRotationLimits() {
		t.Fatalf("Limits() = %+v, want the constructor bounds", got)
	}
	next := impl.RotationLimits{
		MaxHosts:            16,
		MaxKeysPerHost:      10,
		MaxOpenWindows:      8,
		MaxOverlap:          60,
		MaxComparePerVerify: 12,
	}
	if err := l.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := l.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	l := impl.NewHostKeyRotationLedger(testRotationLimits())
	cases := []impl.RotationLimits{
		{MaxHosts: 0, MaxKeysPerHost: 6, MaxOpenWindows: 4, MaxOverlap: 30, MaxComparePerVerify: 8},
		{MaxHosts: 8, MaxKeysPerHost: 0, MaxOpenWindows: 4, MaxOverlap: 30, MaxComparePerVerify: 8},
		{MaxHosts: 8, MaxKeysPerHost: 6, MaxOpenWindows: 0, MaxOverlap: 30, MaxComparePerVerify: 8},
		{MaxHosts: 8, MaxKeysPerHost: 6, MaxOpenWindows: 4, MaxOverlap: 0, MaxComparePerVerify: 8},
		{MaxHosts: 8, MaxKeysPerHost: 6, MaxOpenWindows: 4, MaxOverlap: 30, MaxComparePerVerify: 0},
	}
	for n, limits := range cases {
		if err := l.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", n, limits, err)
		}
	}
	if got := l.Limits(); got != testRotationLimits() {
		t.Fatalf("Limits() = %+v, want the original bounds", got)
	}
}

func TestEnrollHostStartsAtGenerationOne(t *testing.T) {
	l := impl.NewHostKeyRotationLedger(testRotationLimits())
	view := enrollTestHost(t, l, "ssh-a.example")
	if view.Host != "ssh-a.example" || view.Generation != 1 || view.State != impl.HostEnrolled {
		t.Fatalf("host view = %+v, want an enrolled host at generation one", view)
	}
	if view.Primary != "" || view.Staged != 0 {
		t.Fatalf("host view = %+v, want no primary and no staged key", view)
	}
	if stored, ok := l.HostOf("ssh-a.example"); !ok || stored.Generation != 1 {
		t.Fatalf("HostOf = %+v/%v, want the enrolled host", stored, ok)
	}
	if hosts := l.Hosts(); len(hosts) != 1 || hosts[0].Host != "ssh-a.example" {
		t.Fatalf("Hosts = %+v, want the enrolled host", hosts)
	}
	if count := l.HostCount(); count != 1 {
		t.Fatalf("HostCount = %d, want 1", count)
	}
}

func TestOfferFirstKeyBecomesPrimary(t *testing.T) {
	l := impl.NewHostKeyRotationLedger(testRotationLimits())
	enrollTestHost(t, l, "ssh-a.example")
	key := offerTestKey(t, l, "ssh-a.example", "SHA256:alpha")
	if key.Fingerprint != "SHA256:alpha" || key.Generation != 1 || key.State != impl.KeyPrimary {
		t.Fatalf("key = %+v, want the first key as primary at generation one", key)
	}
	host, ok := l.HostOf("ssh-a.example")
	if !ok || host.Primary != "SHA256:alpha" || host.Generation != 1 {
		t.Fatalf("HostOf = %+v/%v, want the primary fingerprint", host, ok)
	}
	if stored, ok := l.KeyOf("ssh-a.example", "SHA256:alpha"); !ok || stored.State != impl.KeyPrimary {
		t.Fatalf("KeyOf = %+v/%v, want the primary key", stored, ok)
	}
	if keys := l.KeysOf("ssh-a.example"); len(keys) != 1 || keys[0].Fingerprint != "SHA256:alpha" {
		t.Fatalf("KeysOf = %+v, want the primary key", keys)
	}
	if count := l.KeyCount("ssh-a.example"); count != 1 {
		t.Fatalf("KeyCount = %d, want 1", count)
	}
}

func TestOpenWindowStagesCandidate(t *testing.T) {
	l := impl.NewHostKeyRotationLedger(testRotationLimits())
	enrollTestHost(t, l, "ssh-a.example")
	offerTestKey(t, l, "ssh-a.example", "SHA256:alpha")
	offerTestKey(t, l, "ssh-a.example", "SHA256:beta")
	window := openTestWindow(t, l, "ssh-a.example", "SHA256:beta", 10)
	if window.WindowID == "" || window.Host != "ssh-a.example" || window.Candidate != "SHA256:beta" {
		t.Fatalf("window = %+v, want a rotation window for the candidate", window)
	}
	if window.FromGeneration != 1 || window.ToGeneration != 2 || window.State != impl.WindowOpen || window.Remaining != 10 {
		t.Fatalf("window = %+v, want generation one to two with overlap 10", window)
	}
	if stored, ok := l.KeyOf("ssh-a.example", "SHA256:beta"); !ok || stored.State != impl.KeyStaged {
		t.Fatalf("candidate = %+v/%v, want the staged key", stored, ok)
	}
	host, ok := l.HostOf("ssh-a.example")
	if !ok || host.Staged != 1 || host.Primary != "SHA256:alpha" {
		t.Fatalf("HostOf = %+v/%v, want one staged key under the old primary", host, ok)
	}
	if stored, ok := l.WindowOf(window.WindowID); !ok || stored.State != impl.WindowOpen {
		t.Fatalf("WindowOf = %+v/%v, want the open window", stored, ok)
	}
	if windows := l.WindowsOf("ssh-a.example"); len(windows) != 1 {
		t.Fatalf("WindowsOf = %+v, want one window", windows)
	}
	if count := l.WindowCount(); count != 1 {
		t.Fatalf("WindowCount = %d, want 1", count)
	}
}

func TestSealWindowPromotesAndAdvancesGeneration(t *testing.T) {
	l := impl.NewHostKeyRotationLedger(testRotationLimits())
	enrollTestHost(t, l, "ssh-a.example")
	offerTestKey(t, l, "ssh-a.example", "SHA256:alpha")
	offerTestKey(t, l, "ssh-a.example", "SHA256:beta")
	window := openTestWindow(t, l, "ssh-a.example", "SHA256:beta", 10)
	host, err := l.SealWindow(window.WindowID)
	if err != nil {
		t.Fatalf("SealWindow failed: %v", err)
	}
	if host.Generation != 2 || host.Primary != "SHA256:beta" || host.Staged != 0 {
		t.Fatalf("host = %+v, want generation two with the new primary", host)
	}
	if stored, ok := l.KeyOf("ssh-a.example", "SHA256:alpha"); !ok || stored.State != impl.KeyRetired {
		t.Fatalf("old primary = %+v/%v, want the retired key", stored, ok)
	}
	if stored, ok := l.KeyOf("ssh-a.example", "SHA256:beta"); !ok || stored.State != impl.KeyPrimary || stored.Generation != 2 {
		t.Fatalf("new primary = %+v/%v, want the generation two primary", stored, ok)
	}
	if _, err := l.VerifyOffer("client-a", "ssh-a.example", "SHA256:alpha", 1); !errors.Is(err, impl.ErrKeyRetired) {
		t.Fatalf("old key verify error = %v, want ErrKeyRetired", err)
	}
	verification, err := l.VerifyOffer("client-a", "ssh-a.example", "SHA256:beta", 2)
	if err != nil {
		t.Fatalf("VerifyOffer failed: %v", err)
	}
	if !verification.Trusted || verification.Generation != 2 {
		t.Fatalf("verification = %+v, want the trusted new primary", verification)
	}
}

func TestPinClientAndPinOf(t *testing.T) {
	l := impl.NewHostKeyRotationLedger(testRotationLimits())
	enrollTestHost(t, l, "ssh-a.example")
	offerTestKey(t, l, "ssh-a.example", "SHA256:alpha")
	pin, err := l.PinClient("client-a", "ssh-a.example", "SHA256:alpha", 1)
	if err != nil {
		t.Fatalf("PinClient failed: %v", err)
	}
	if pin.Client != "client-a" || pin.Host != "ssh-a.example" || pin.Fingerprint != "SHA256:alpha" || pin.Generation != 1 {
		t.Fatalf("pin = %+v, want the client pin", pin)
	}
	if stored, ok := l.PinOf("client-a", "ssh-a.example"); !ok || stored.Fingerprint != "SHA256:alpha" {
		t.Fatalf("PinOf = %+v/%v, want the client pin", stored, ok)
	}
	if _, err := l.VerifyOffer("client-a", "ssh-a.example", "SHA256:other", 1); !errors.Is(err, impl.ErrPinMismatch) {
		t.Fatalf("pin mismatch error = %v, want ErrPinMismatch", err)
	}
	verification, err := l.VerifyOffer("client-a", "ssh-a.example", "SHA256:alpha", 1)
	if err != nil {
		t.Fatalf("pinned VerifyOffer failed: %v", err)
	}
	if !verification.Trusted {
		t.Fatalf("verification = %+v, want a trusted pinned offer", verification)
	}
}

func TestEnrollRejectsEmptyDuplicateAndDuplicateKey(t *testing.T) {
	l := impl.NewHostKeyRotationLedger(testRotationLimits())
	if _, err := l.EnrollHost(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty host error = %v, want ErrInvalidArgument", err)
	}
	enrollTestHost(t, l, "ssh-a.example")
	if _, err := l.EnrollHost("ssh-a.example"); !errors.Is(err, impl.ErrHostExists) {
		t.Fatalf("duplicate host error = %v, want ErrHostExists", err)
	}
	offerTestKey(t, l, "ssh-a.example", "SHA256:alpha")
	if _, err := l.OfferKey("ssh-a.example", "SHA256:alpha"); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate key error = %v, want ErrKeyExists", err)
	}
	if count := l.HostCount(); count != 1 {
		t.Fatalf("HostCount = %d, want 1", count)
	}
}

func TestRetireHostBlocksOfferAndVerify(t *testing.T) {
	l := impl.NewHostKeyRotationLedger(testRotationLimits())
	enrollTestHost(t, l, "ssh-a.example")
	offerTestKey(t, l, "ssh-a.example", "SHA256:alpha")
	retired, err := l.RetireHost("ssh-a.example")
	if err != nil {
		t.Fatalf("RetireHost failed: %v", err)
	}
	if retired.State != impl.HostRetired {
		t.Fatalf("host = %+v, want the retired host", retired)
	}
	if _, err := l.OfferKey("ssh-a.example", "SHA256:beta"); !errors.Is(err, impl.ErrHostRetired) {
		t.Fatalf("retired host offer error = %v, want ErrHostRetired", err)
	}
	if _, err := l.VerifyOffer("client-a", "ssh-a.example", "SHA256:alpha", 1); !errors.Is(err, impl.ErrHostRetired) {
		t.Fatalf("retired host verify error = %v, want ErrHostRetired", err)
	}
}

func TestRevokeKeyBlocksVerification(t *testing.T) {
	l := impl.NewHostKeyRotationLedger(testRotationLimits())
	enrollTestHost(t, l, "ssh-a.example")
	offerTestKey(t, l, "ssh-a.example", "SHA256:alpha")
	key, err := l.RevokeKey("ssh-a.example", "SHA256:alpha")
	if err != nil {
		t.Fatalf("RevokeKey failed: %v", err)
	}
	if key.State != impl.KeyRevoked {
		t.Fatalf("key = %+v, want the revoked key", key)
	}
	if _, err := l.VerifyOffer("client-a", "ssh-a.example", "SHA256:alpha", 1); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("revoked key verify error = %v, want ErrKeyRevoked", err)
	}
	if _, err := l.RevokeKey("ssh-a.example", "SHA256:alpha"); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("second revoke error = %v, want ErrKeyRevoked", err)
	}
}

func TestCloseWindowRetiresCandidate(t *testing.T) {
	l := impl.NewHostKeyRotationLedger(testRotationLimits())
	enrollTestHost(t, l, "ssh-a.example")
	offerTestKey(t, l, "ssh-a.example", "SHA256:alpha")
	offerTestKey(t, l, "ssh-a.example", "SHA256:beta")
	window := openTestWindow(t, l, "ssh-a.example", "SHA256:beta", 10)
	closed, err := l.CloseWindow(window.WindowID)
	if err != nil {
		t.Fatalf("CloseWindow failed: %v", err)
	}
	if closed.State != impl.WindowClosed {
		t.Fatalf("window = %+v, want the closed window", closed)
	}
	if stored, ok := l.KeyOf("ssh-a.example", "SHA256:beta"); !ok || stored.State != impl.KeyRetired {
		t.Fatalf("candidate = %+v/%v, want the retired candidate", stored, ok)
	}
	host, ok := l.HostOf("ssh-a.example")
	if !ok || host.Generation != 1 || host.Primary != "SHA256:alpha" || host.Staged != 0 {
		t.Fatalf("host = %+v/%v, want the unchanged primary at generation one", host, ok)
	}
	if _, err := l.VerifyOffer("client-a", "ssh-a.example", "SHA256:beta", 2); !errors.Is(err, impl.ErrKeyRetired) {
		t.Fatalf("closed candidate verify error = %v, want ErrKeyRetired", err)
	}
}

func TestHostAndKeyCapsEnforced(t *testing.T) {
	limits := testRotationLimits()
	limits.MaxHosts = 1
	limits.MaxKeysPerHost = 1
	l := impl.NewHostKeyRotationLedger(limits)
	enrollTestHost(t, l, "ssh-a.example")
	if _, err := l.EnrollHost("ssh-b.example"); !errors.Is(err, impl.ErrHostCap) {
		t.Fatalf("over host cap error = %v, want ErrHostCap", err)
	}
	offerTestKey(t, l, "ssh-a.example", "SHA256:alpha")
	if _, err := l.OfferKey("ssh-a.example", "SHA256:beta"); !errors.Is(err, impl.ErrKeyCap) {
		t.Fatalf("over key cap error = %v, want ErrKeyCap", err)
	}
	if count := l.HostCount(); count != 1 {
		t.Fatalf("HostCount = %d, want 1", count)
	}
}

func TestWindowCapAndDuplicateWindowEnforced(t *testing.T) {
	limits := testRotationLimits()
	limits.MaxHosts = 4
	limits.MaxKeysPerHost = 3
	limits.MaxOpenWindows = 1
	l := impl.NewHostKeyRotationLedger(limits)
	enrollTestHost(t, l, "ssh-a.example")
	offerTestKey(t, l, "ssh-a.example", "SHA256:a1")
	offerTestKey(t, l, "ssh-a.example", "SHA256:a2")
	openTestWindow(t, l, "ssh-a.example", "SHA256:a2", 5)
	if _, err := l.OpenWindow("ssh-a.example", "SHA256:a2", 5); !errors.Is(err, impl.ErrWindowExists) {
		t.Fatalf("duplicate window error = %v, want ErrWindowExists", err)
	}
	enrollTestHost(t, l, "ssh-b.example")
	offerTestKey(t, l, "ssh-b.example", "SHA256:b1")
	offerTestKey(t, l, "ssh-b.example", "SHA256:b2")
	if _, err := l.OpenWindow("ssh-b.example", "SHA256:b2", 5); !errors.Is(err, impl.ErrWindowCap) {
		t.Fatalf("over window cap error = %v, want ErrWindowCap", err)
	}
	if count := l.WindowCount(); count != 1 {
		t.Fatalf("WindowCount = %d, want 1", count)
	}
}

func TestFreezeLedgerLoadLedgerRoundTrip(t *testing.T) {
	l := impl.NewHostKeyRotationLedger(testRotationLimits())
	enrollTestHost(t, l, "ssh-a.example")
	offerTestKey(t, l, "ssh-a.example", "SHA256:alpha")
	offerTestKey(t, l, "ssh-a.example", "SHA256:beta")
	window := openTestWindow(t, l, "ssh-a.example", "SHA256:beta", 10)
	data, err := l.FreezeLedger()
	if err != nil {
		t.Fatalf("FreezeLedger failed: %v", err)
	}
	loaded := impl.NewHostKeyRotationLedger(testRotationLimits())
	if err := loaded.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger failed: %v", err)
	}
	if stored, ok := loaded.HostOf("ssh-a.example"); !ok || stored.Generation != 1 || stored.Primary != "SHA256:alpha" {
		t.Fatalf("loaded host = %+v/%v, want generation one with the old primary", stored, ok)
	}
	if stored, ok := loaded.WindowOf(window.WindowID); !ok || stored.State != impl.WindowOpen || stored.Candidate != "SHA256:beta" {
		t.Fatalf("loaded window = %+v/%v, want the open rotation window", stored, ok)
	}
	host, err := loaded.SealWindow(window.WindowID)
	if err != nil {
		t.Fatalf("SealWindow after load failed: %v", err)
	}
	if host.Generation != 2 || host.Primary != "SHA256:beta" {
		t.Fatalf("host after load and seal = %+v, want generation two", host)
	}
}

func TestLoadLedgerRejectsMalformedState(t *testing.T) {
	l := impl.NewHostKeyRotationLedger(testRotationLimits())
	enrollTestHost(t, l, "ssh-a.example")
	offerTestKey(t, l, "ssh-a.example", "SHA256:alpha")
	data, err := l.FreezeLedger()
	if err != nil {
		t.Fatalf("FreezeLedger failed: %v", err)
	}
	if err := l.LoadLedger(nil); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("nil load error = %v, want ErrBadLedger", err)
	}
	if err := l.LoadLedger(data[:len(data)/2]); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("truncated load error = %v, want ErrBadLedger", err)
	}
	if err := l.LoadLedger([]byte("{not-a-ledger")); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("garbage load error = %v, want ErrBadLedger", err)
	}
	if count := l.HostCount(); count != 1 {
		t.Fatalf("HostCount after rejected loads = %d, want 1", count)
	}
	if stored, ok := l.KeyOf("ssh-a.example", "SHA256:alpha"); !ok || stored.State != impl.KeyPrimary {
		t.Fatalf("key after rejected loads = %+v/%v, want the untouched primary", stored, ok)
	}
}

func TestConcurrentDistinctHostsSealWindows(t *testing.T) {
	limits := testRotationLimits()
	limits.MaxHosts = 16
	limits.MaxOpenWindows = 8
	l := impl.NewHostKeyRotationLedger(limits)
	const workers = 8
	windowIDs := make([]string, workers)
	for n := 0; n < workers; n++ {
		host := fmt.Sprintf("ssh-%02d.example", n)
		enrollTestHost(t, l, host)
		offerTestKey(t, l, host, "SHA256:old-"+host)
		offerTestKey(t, l, host, "SHA256:new-"+host)
		windowIDs[n] = openTestWindow(t, l, host, "SHA256:new-"+host, 10).WindowID
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for n := 0; n < workers; n++ {
		go func(n int) {
			defer wg.Done()
			_, errs[n] = l.SealWindow(windowIDs[n])
		}(n)
	}
	wg.Wait()
	for n, err := range errs {
		if err != nil {
			t.Fatalf("seal %d failed: %v", n, err)
		}
	}
	for n := 0; n < workers; n++ {
		host := fmt.Sprintf("ssh-%02d.example", n)
		view, ok := l.HostOf(host)
		if !ok || view.Generation != 2 || view.Primary != "SHA256:new-"+host {
			t.Fatalf("host %d = %+v/%v, want generation two", n, view, ok)
		}
	}
}
