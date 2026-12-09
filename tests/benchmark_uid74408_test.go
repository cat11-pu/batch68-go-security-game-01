package task

import (
	"testing"

	impl "gsb/batch68-go-safety-sys-08"
)

func BenchmarkAuthorizeThreeSteps74408(b *testing.B) {
	g := newGate(8, 64, 16)
	socket, err := g.BindSocket(74408, "bench-ns")
	if err != nil {
		b.Fatal(err)
	}
	if err := g.RegisterSender(socket, impl.Sender{
		Cred: impl.Credential{PID: 4242, UID: 1000, GID: 1000, Namespace: "bench-ns"},
		Caps: impl.CapNetAdmin,
	}); err != nil {
		b.Fatal(err)
	}
	request, err := g.SubmitRequest(socket, 1, "get-route", []byte("benchmark-payload"), nil)
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := g.Authorize(request, impl.CapNetAdmin); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSampleRejectionPath74408(b *testing.B) {
	g := newGate(0, 0, 16)
	socket, err := g.BindSocket(74409, "bench-ns")
	if err != nil {
		b.Fatal(err)
	}
	if err := g.RegisterSender(socket, impl.Sender{
		Cred: impl.Credential{PID: 4242, UID: 1000, GID: 1000, Namespace: "bench-ns"},
		Caps: impl.CapNetAdmin,
	}); err != nil {
		b.Fatal(err)
	}
	kernel := impl.Credential{PID: 4242, UID: 1000, GID: 1000, Namespace: "bench-ns"}
	fake := kernel
	fake.UID = 0
	payload := []byte("benchmark-payload")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := g.SubmitRequest(socket, 1, "get", payload, &fake)
		if err != impl.ErrSourceUnknown {
			b.Fatalf("forged rejection error = %v, want %v", err, impl.ErrSourceUnknown)
		}
	}
}
