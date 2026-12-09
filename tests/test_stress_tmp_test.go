package task

import (
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-auth-19"
)

func TestTmpOnlineChurnStress(t *testing.T) {
	cfg := defaultNtlmConfig()
	cfg.MaxSessions = 4
	svc := newNtlmService(t, cfg)
	const workers = 8
	const cycles = 1000
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < cycles; i++ {
				connID := fmt.Sprintf("conn-%d-%d", worker, i)
				if _, err := svc.Negotiate(connID, ntlmFlags); err != nil {
					errs <- err
					return
				}
				if _, err := svc.Authenticate(connID, ntlmExchange(t, svc), ntlmPassword); err != nil {
					errs <- err
					return
				}
				for sequence := 0; sequence < 10; sequence++ {
					msg, err := svc.Protect(connID, impl.DirClient, []byte("payload"))
					if err != nil {
						errs <- err
						return
					}
					if _, err := svc.Unprotect(connID, msg); err != nil {
						errs <- err
						return
					}
				}
				if err := svc.CloseConn(connID); err != nil {
					errs <- err
					return
				}
			}
		}(worker)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("stress error: %v", err)
	}
	stats := svc.Stats()
	if stats.Sessions != 0 || stats.Protected != workers*cycles*10 || stats.Unprotected != workers*cycles*10 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestTmpConcurrentProtectUnprotectStress(t *testing.T) {
	svc := newNtlmService(t, defaultNtlmConfig())
	connID := authenticatedNtlmSession(t, svc)
	const messages = 500
	for i := 0; i < messages; i++ {
		msg := sealNtlmMessage(t, svc, connID, impl.DirClient, fmt.Sprintf("payload-%d", i))
		if _, err := svc.Unprotect(connID, msg); err != nil {
			t.Fatalf("sequential message %d failed: %v", i, err)
		}
	}
}
