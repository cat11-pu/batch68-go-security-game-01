package task

import (
	"fmt"
	"testing"

	impl "gsb/batch69-go-security-ssh-hostkey-rotation-ledger"
)

func buildScaleLedger(b *testing.B) *impl.HostKeyRotationLedger {
	b.Helper()
	const hosts = 60000
	const extraKeys = 90000
	l := impl.NewHostKeyRotationLedger(impl.RotationLimits{
		MaxHosts: 70000, MaxKeysPerHost: 8, MaxOpenWindows: 40000,
		MaxOverlap: 60, MaxComparePerVerify: 10,
	})
	for i := 0; i < hosts; i++ {
		host := fmt.Sprintf("h%05d.example", i)
		if _, err := l.EnrollHost(host); err != nil {
			b.Fatal(err)
		}
		if _, err := l.OfferKey(host, fmt.Sprintf("fp-%05d-a", i)); err != nil {
			b.Fatal(err)
		}
	}
	for i := 0; i < extraKeys; i++ {
		host := fmt.Sprintf("h%05d.example", i%hosts)
		if _, err := l.OfferKey(host, fmt.Sprintf("fp-%05d-x%d", i%hosts, i)); err != nil {
			b.Fatal(err)
		}
	}
	return l
}

func BenchmarkVerifyOffer(b *testing.B) {
	l := buildScaleLedger(b)
	const hosts = 60000
	hostNames := make([]string, hosts)
	fingerprints := make([]string, hosts)
	for i := range hostNames {
		hostNames[i] = fmt.Sprintf("h%05d.example", i)
		fingerprints[i] = fmt.Sprintf("fp-%05d-a", i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		idx := (i * 7919) % hosts
		v, err := l.VerifyOffer("bench-client", hostNames[idx], fingerprints[idx], 1)
		if err != nil || !v.Trusted || v.Comparisons > 10 {
			b.Fatalf("verify = %+v/%v", v, err)
		}
	}
}
