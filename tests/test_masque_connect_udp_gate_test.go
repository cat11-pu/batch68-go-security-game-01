package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-net-10"
)

func defaultMasqueConfig() impl.MasqueConfig {
	return impl.MasqueConfig{
		Credentials: map[string]string{
			"peer-a": "secret-a",
			"peer-b": "secret-b",
		},
		MaxTunnelsPerClient:   3,
		MaxDatagramsPerSecond: 10,
		MaxDatagramBytes:      64,
		MaxBytesPerClient:     1 << 20,
		IdleTimeout:           30,
	}
}

func newMasqueGate(t *testing.T, cfg impl.MasqueConfig) *impl.MasqueConnectUdpGate {
	t.Helper()
	gate, err := impl.NewMasqueConnectUdpGate(cfg)
	if err != nil {
		t.Fatalf("new gateway: %v", err)
	}
	return gate
}

func authenticate(t *testing.T, gate *impl.MasqueConnectUdpGate, clientID, credential string) {
	t.Helper()
	if err := gate.Authenticate(clientID, credential); err != nil {
		t.Fatalf("authenticate %s: %v", clientID, err)
	}
}

func establish(t *testing.T, gate *impl.MasqueConnectUdpGate, clientID, requestID, host string) impl.UdpTunnel {
	t.Helper()
	tunnel, err := gate.Establish(impl.TunnelRequest{
		ClientID:      clientID,
		RequestID:     requestID,
		TargetHost:    host,
		TargetPort:    443,
		Encapsulation: "connect-udp",
	})
	if err != nil {
		t.Fatalf("establish %s for %s: %v", requestID, host, err)
	}
	return tunnel
}

func TestAuthenticateAndEstablishTunnel(t *testing.T) {
	gate := newMasqueGate(t, defaultMasqueConfig())
	authenticate(t, gate, "peer-a", "secret-a")
	if err := gate.SetResolution("origin.example", []string{"203.0.113.7"}); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	tunnel := establish(t, gate, "peer-a", "req-1", "origin.example")
	if tunnel.State != "open" || tunnel.PinnedAddress != "203.0.113.7" || tunnel.TargetPort != 443 {
		t.Fatalf("tunnel = %+v, want open pinned tunnel", tunnel)
	}
	if tunnel.PolicyGeneration != 1 || tunnel.Encapsulation != "connect-udp" {
		t.Fatalf("tunnel policy/encapsulation = %+v", tunnel)
	}
	quota, ok := gate.Quota("peer-a")
	if !ok || quota.OpenTunnels != 1 {
		t.Fatalf("quota = %+v/%v, want one open tunnel", quota, ok)
	}
	if gate.Stats().Established != 1 {
		t.Fatalf("established counter = %d, want 1", gate.Stats().Established)
	}
}

func TestAuthenticationFailures(t *testing.T) {
	gate := newMasqueGate(t, defaultMasqueConfig())
	if err := gate.Authenticate("peer-a", "wrong"); !errors.Is(err, impl.ErrBadCredential) {
		t.Fatalf("wrong credential err = %v, want ErrBadCredential", err)
	}
	if err := gate.SetResolution("origin.example", []string{"203.0.113.7"}); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	if _, err := gate.Establish(impl.TunnelRequest{ClientID: "peer-a", RequestID: "req-1", TargetHost: "origin.example", TargetPort: 443, Encapsulation: "connect-udp"}); !errors.Is(err, impl.ErrNotAuthenticated) {
		t.Fatalf("unauthenticated establish err = %v, want ErrNotAuthenticated", err)
	}
	if err := gate.Authenticate("ghost", "secret"); !errors.Is(err, impl.ErrBadCredential) {
		t.Fatalf("unknown requester err = %v, want ErrBadCredential", err)
	}
}

func TestBuiltInSensitiveTargetsDenied(t *testing.T) {
	gate := newMasqueGate(t, defaultMasqueConfig())
	authenticate(t, gate, "peer-a", "secret-a")
	for host, address := range map[string]string{
		"loop.example":   "127.0.0.1",
		"meta.example":   "169.254.169.254",
		"v6loop.example": "::1",
	} {
		if err := gate.SetResolution(host, []string{address}); err != nil {
			t.Fatalf("set resolution %s: %v", host, err)
		}
		if _, err := gate.Establish(impl.TunnelRequest{ClientID: "peer-a", RequestID: "req-" + host, TargetHost: host, TargetPort: 443, Encapsulation: "connect-udp"}); !errors.Is(err, impl.ErrTargetDenied) {
			t.Fatalf("target %s err = %v, want ErrTargetDenied", host, err)
		}
	}
	if gate.Stats().PolicyDenied != 3 {
		t.Fatalf("policy denied counter = %d, want 3", gate.Stats().PolicyDenied)
	}
}

func TestConfiguredDeniedPrefix(t *testing.T) {
	cfg := defaultMasqueConfig()
	cfg.DeniedPrefixes = []string{"198.51.100.0/24"}
	gate := newMasqueGate(t, cfg)
	authenticate(t, gate, "peer-a", "secret-a")
	if err := gate.SetResolution("blocked.example", []string{"198.51.100.9"}); err != nil {
		t.Fatalf("set blocked resolution: %v", err)
	}
	if _, err := gate.Establish(impl.TunnelRequest{ClientID: "peer-a", RequestID: "req-blocked", TargetHost: "blocked.example", TargetPort: 443, Encapsulation: "connect-udp"}); !errors.Is(err, impl.ErrTargetDenied) {
		t.Fatalf("blocked target err = %v, want ErrTargetDenied", err)
	}
	if err := gate.SetResolution("allowed.example", []string{"203.0.113.9"}); err != nil {
		t.Fatalf("set allowed resolution: %v", err)
	}
	tunnel := establish(t, gate, "peer-a", "req-allowed", "allowed.example")
	if tunnel.PinnedAddress != "203.0.113.9" {
		t.Fatalf("pinned address = %q, want 203.0.113.9", tunnel.PinnedAddress)
	}
}

func TestPinnedAddressSurvivesRebinding(t *testing.T) {
	gate := newMasqueGate(t, defaultMasqueConfig())
	authenticate(t, gate, "peer-a", "secret-a")
	if err := gate.SetResolution("origin.example", []string{"203.0.113.7"}); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	tunnel := establish(t, gate, "peer-a", "req-1", "origin.example")
	if err := gate.SetResolution("origin.example", []string{"127.0.0.1"}); err != nil {
		t.Fatalf("rebind resolution: %v", err)
	}
	if err := gate.SendDatagram(tunnel.ID, []byte("d1")); err != nil {
		t.Fatalf("send datagram after rebinding: %v", err)
	}
	pinned, err := gate.PinnedAddress(tunnel.ID)
	if err != nil || pinned != "203.0.113.7" {
		t.Fatalf("pinned address = %q/%v, want original", pinned, err)
	}
	view, _ := gate.Tunnel(tunnel.ID)
	if view.Datagrams != 1 || view.Bytes != 2 {
		t.Fatalf("tunnel counters = %+v, want one two-byte datagram", view)
	}
	if gate.Stats().DatagramsForwarded != 1 {
		t.Fatalf("forwarded datagrams = %d, want 1", gate.Stats().DatagramsForwarded)
	}
}

func TestUnresolvableTargetRejected(t *testing.T) {
	gate := newMasqueGate(t, defaultMasqueConfig())
	authenticate(t, gate, "peer-a", "secret-a")
	if _, err := gate.Establish(impl.TunnelRequest{ClientID: "peer-a", RequestID: "req-1", TargetHost: "missing.example", TargetPort: 443, Encapsulation: "connect-udp"}); !errors.Is(err, impl.ErrResolveFailed) {
		t.Fatalf("unresolvable target err = %v, want ErrResolveFailed", err)
	}
	quota, _ := gate.Quota("peer-a")
	if quota.OpenTunnels != 0 {
		t.Fatalf("open tunnels = %d, want 0", quota.OpenTunnels)
	}
}

func TestTunnelQuotaSharedPerRequester(t *testing.T) {
	cfg := defaultMasqueConfig()
	cfg.MaxTunnelsPerClient = 2
	gate := newMasqueGate(t, cfg)
	authenticate(t, gate, "peer-a", "secret-a")
	if err := gate.SetResolution("origin.example", []string{"203.0.113.7"}); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	first := establish(t, gate, "peer-a", "req-1", "origin.example")
	establish(t, gate, "peer-a", "req-2", "origin.example")
	if _, err := gate.Establish(impl.TunnelRequest{ClientID: "peer-a", RequestID: "req-3", TargetHost: "origin.example", TargetPort: 443, Encapsulation: "connect-udp"}); !errors.Is(err, impl.ErrTunnelQuota) {
		t.Fatalf("over tunnel quota err = %v, want ErrTunnelQuota", err)
	}
	quota, _ := gate.Quota("peer-a")
	if quota.OpenTunnels != 2 {
		t.Fatalf("open tunnels = %d, want 2", quota.OpenTunnels)
	}
	if err := gate.CloseTunnel(first.ID); err != nil {
		t.Fatalf("close tunnel: %v", err)
	}
	establish(t, gate, "peer-a", "req-4", "origin.example")
	quota, _ = gate.Quota("peer-a")
	if quota.OpenTunnels != 2 {
		t.Fatalf("open tunnels after replacement = %d, want 2", quota.OpenTunnels)
	}
}

func TestDatagramRateSharedAcrossTunnels(t *testing.T) {
	cfg := defaultMasqueConfig()
	cfg.MaxDatagramsPerSecond = 2
	gate := newMasqueGate(t, cfg)
	authenticate(t, gate, "peer-a", "secret-a")
	if err := gate.SetResolution("origin.example", []string{"203.0.113.7"}); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	first := establish(t, gate, "peer-a", "req-1", "origin.example")
	second := establish(t, gate, "peer-a", "req-2", "origin.example")
	if err := gate.SendDatagram(first.ID, []byte("a")); err != nil {
		t.Fatalf("first datagram: %v", err)
	}
	if err := gate.SendDatagram(second.ID, []byte("b")); err != nil {
		t.Fatalf("second datagram: %v", err)
	}
	if err := gate.SendDatagram(first.ID, []byte("c")); !errors.Is(err, impl.ErrDatagramRate) {
		t.Fatalf("over rate err = %v, want ErrDatagramRate", err)
	}
	quota, _ := gate.Quota("peer-a")
	if quota.DatagramsThisSecond != 2 {
		t.Fatalf("datagrams this second = %d, want 2", quota.DatagramsThisSecond)
	}
	gate.SetNow(1)
	if err := gate.SendDatagram(first.ID, []byte("c")); err != nil {
		t.Fatalf("datagram after second change: %v", err)
	}
	quota, _ = gate.Quota("peer-a")
	if quota.DatagramsThisSecond != 1 {
		t.Fatalf("datagrams after reset = %d, want 1", quota.DatagramsThisSecond)
	}
}

func TestDatagramSizeLimits(t *testing.T) {
	cfg := defaultMasqueConfig()
	cfg.MaxDatagramBytes = 8
	gate := newMasqueGate(t, cfg)
	authenticate(t, gate, "peer-a", "secret-a")
	if err := gate.SetResolution("origin.example", []string{"203.0.113.7"}); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	tunnel := establish(t, gate, "peer-a", "req-1", "origin.example")
	if err := gate.SendDatagram(tunnel.ID, []byte("123456789")); !errors.Is(err, impl.ErrDatagramTooLarge) {
		t.Fatalf("oversized datagram err = %v, want ErrDatagramTooLarge", err)
	}
	if err := gate.SendDatagram(tunnel.ID, nil); !errors.Is(err, impl.ErrBadDatagram) {
		t.Fatalf("empty datagram err = %v, want ErrBadDatagram", err)
	}
	view, _ := gate.Tunnel(tunnel.ID)
	if view.Datagrams != 0 || view.Bytes != 0 {
		t.Fatalf("rejected datagrams counted: %+v", view)
	}
	if gate.Stats().DatagramsForwarded != 0 || gate.Stats().DatagramsDropped != 2 {
		t.Fatalf("stats = %+v, want two dropped", gate.Stats())
	}
}

func TestByteBudgetSharedPerRequester(t *testing.T) {
	cfg := defaultMasqueConfig()
	cfg.MaxBytesPerClient = 10
	gate := newMasqueGate(t, cfg)
	authenticate(t, gate, "peer-a", "secret-a")
	if err := gate.SetResolution("origin.example", []string{"203.0.113.7"}); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	tunnel := establish(t, gate, "peer-a", "req-1", "origin.example")
	if err := gate.SendDatagram(tunnel.ID, []byte("123456")); err != nil {
		t.Fatalf("first datagram: %v", err)
	}
	if err := gate.SendDatagram(tunnel.ID, []byte("7890")); err != nil {
		t.Fatalf("second datagram: %v", err)
	}
	if err := gate.SendDatagram(tunnel.ID, []byte("x")); !errors.Is(err, impl.ErrClientByteBudget) {
		t.Fatalf("over byte budget err = %v, want ErrClientByteBudget", err)
	}
	quota, _ := gate.Quota("peer-a")
	if quota.BytesUsed != 10 {
		t.Fatalf("bytes used = %d, want 10", quota.BytesUsed)
	}
}

func TestIdleSweepClosesTunnel(t *testing.T) {
	gate := newMasqueGate(t, defaultMasqueConfig())
	authenticate(t, gate, "peer-a", "secret-a")
	if err := gate.SetResolution("origin.example", []string{"203.0.113.7"}); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	tunnel := establish(t, gate, "peer-a", "req-1", "origin.example")
	gate.SetNow(29)
	if closed := gate.SweepIdle(); len(closed) != 0 {
		t.Fatalf("sweep before idle = %v, want none", closed)
	}
	gate.SetNow(30)
	closed := gate.SweepIdle()
	if len(closed) != 1 || closed[0] != tunnel.ID {
		t.Fatalf("sweep after idle = %v, want [%s]", closed, tunnel.ID)
	}
	view, _ := gate.Tunnel(tunnel.ID)
	if view.State != "closed" {
		t.Fatalf("tunnel state = %q, want closed", view.State)
	}
	if err := gate.SendDatagram(tunnel.ID, []byte("late")); !errors.Is(err, impl.ErrUnknownTunnel) {
		t.Fatalf("send to idle tunnel err = %v, want ErrUnknownTunnel", err)
	}
	quota, _ := gate.Quota("peer-a")
	if quota.OpenTunnels != 0 {
		t.Fatalf("open tunnels = %d, want 0", quota.OpenTunnels)
	}
}

func TestPolicyGenerationSnapshotsPerTunnel(t *testing.T) {
	gate := newMasqueGate(t, defaultMasqueConfig())
	authenticate(t, gate, "peer-a", "secret-a")
	if err := gate.SetResolution("origin.example", []string{"203.0.113.7"}); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	tunnel := establish(t, gate, "peer-a", "req-1", "origin.example")
	if err := gate.SetPolicy(1, []string{"203.0.113.0/24"}); !errors.Is(err, impl.ErrBadPolicyGeneration) {
		t.Fatalf("stale policy generation err = %v, want ErrBadPolicyGeneration", err)
	}
	if err := gate.SetPolicy(2, []string{"203.0.113.0/24"}); err != nil {
		t.Fatalf("set policy: %v", err)
	}
	if err := gate.SendDatagram(tunnel.ID, []byte("still-open")); err != nil {
		t.Fatalf("existing tunnel must keep its policy generation: %v", err)
	}
	if _, err := gate.Establish(impl.TunnelRequest{ClientID: "peer-a", RequestID: "req-2", TargetHost: "origin.example", TargetPort: 443, Encapsulation: "connect-udp"}); !errors.Is(err, impl.ErrTargetDenied) {
		t.Fatalf("new tunnel under new policy err = %v, want ErrTargetDenied", err)
	}
	if err := gate.SetResolution("other.example", []string{"203.0.114.8"}); err != nil {
		t.Fatalf("set other resolution: %v", err)
	}
	fresh := establish(t, gate, "peer-a", "req-3", "other.example")
	if fresh.PolicyGeneration != 2 {
		t.Fatalf("fresh tunnel policy generation = %d, want 2", fresh.PolicyGeneration)
	}
}

func TestCloseTunnelReleasesQuota(t *testing.T) {
	gate := newMasqueGate(t, defaultMasqueConfig())
	authenticate(t, gate, "peer-a", "secret-a")
	if err := gate.SetResolution("origin.example", []string{"203.0.113.7"}); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	tunnel := establish(t, gate, "peer-a", "req-1", "origin.example")
	if err := gate.CloseTunnel(tunnel.ID); err != nil {
		t.Fatalf("close tunnel: %v", err)
	}
	view, ok := gate.Tunnel(tunnel.ID)
	if !ok || view.State != "closed" {
		t.Fatalf("tunnel = %+v/%v, want closed", view, ok)
	}
	quota, _ := gate.Quota("peer-a")
	if quota.OpenTunnels != 0 {
		t.Fatalf("open tunnels = %d, want 0", quota.OpenTunnels)
	}
	if err := gate.CloseTunnel(tunnel.ID); !errors.Is(err, impl.ErrUnknownTunnel) {
		t.Fatalf("repeated close err = %v, want ErrUnknownTunnel", err)
	}
	establish(t, gate, "peer-a", "req-2", "origin.example")
	quota, _ = gate.Quota("peer-a")
	if quota.OpenTunnels != 1 {
		t.Fatalf("open tunnels after replacement = %d, want 1", quota.OpenTunnels)
	}
}

func TestConcurrentEstablishRespectsQuota(t *testing.T) {
	cfg := defaultMasqueConfig()
	cfg.MaxTunnelsPerClient = 3
	gate := newMasqueGate(t, cfg)
	authenticate(t, gate, "peer-a", "secret-a")
	if err := gate.SetResolution("origin.example", []string{"203.0.113.7"}); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			_, errs[slot] = gate.Establish(impl.TunnelRequest{
				ClientID:      "peer-a",
				RequestID:     "req-" + string(rune('a'+slot)),
				TargetHost:    "origin.example",
				TargetPort:    443,
				Encapsulation: "connect-udp",
			})
		}(i)
	}
	wg.Wait()
	established, refused := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			established++
		case errors.Is(err, impl.ErrTunnelQuota):
			refused++
		}
	}
	if established != 3 || refused != 7 {
		t.Fatalf("established=%d refused=%d, want 3 and 7", established, refused)
	}
	quota, _ := gate.Quota("peer-a")
	if quota.OpenTunnels != 3 {
		t.Fatalf("open tunnels = %d, want 3", quota.OpenTunnels)
	}
}

func TestSnapshotRestoreKeepsPinnedTunnel(t *testing.T) {
	gate := newMasqueGate(t, defaultMasqueConfig())
	authenticate(t, gate, "peer-a", "secret-a")
	if err := gate.SetResolution("origin.example", []string{"203.0.113.7"}); err != nil {
		t.Fatalf("set resolution: %v", err)
	}
	tunnel := establish(t, gate, "peer-a", "req-1", "origin.example")
	if err := gate.SendDatagram(tunnel.ID, []byte("abc")); err != nil {
		t.Fatalf("send datagram: %v", err)
	}
	data, err := gate.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	restored := newMasqueGate(t, defaultMasqueConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore: %v", err)
	}
	view, ok := restored.Tunnel(tunnel.ID)
	if !ok || view.PinnedAddress != "203.0.113.7" || view.State != "open" {
		t.Fatalf("restored tunnel = %+v/%v", view, ok)
	}
	quota, _ := restored.Quota("peer-a")
	if quota.BytesUsed != 3 {
		t.Fatalf("restored bytes used = %d, want 3", quota.BytesUsed)
	}
	if err := restored.SendDatagram(tunnel.ID, []byte("def")); err != nil {
		t.Fatalf("send after restore: %v", err)
	}
	if err := restored.Restore([]byte("{")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore err = %v, want ErrBadSnapshot", err)
	}
	if view, ok := restored.Tunnel(tunnel.ID); !ok || view.PinnedAddress != "203.0.113.7" {
		t.Fatal("rejected restore must keep the previous tunnel table")
	}
}
