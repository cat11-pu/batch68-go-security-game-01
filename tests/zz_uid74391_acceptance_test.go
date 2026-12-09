package task

import (
	"bytes"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch68-go-safety-net-05"
)

func uid74391Config(id uint32, material byte, notBefore, notAfter int64) impl.KeyConfig {
	return impl.KeyConfig{
		KeyID:     id,
		KEM:       "x25519",
		PublicKey: bytes.Repeat([]byte{material}, 32),
		SymAlg:    "aes-128-gcm",
		NotBefore: notBefore,
		NotAfter:  notAfter,
	}
}

func uid74391Request(id string, keyID uint32, createdAt int64) impl.RequestContext {
	return impl.RequestContext{RequestID: id, KeyID: keyID, SymAlg: "aes-128-gcm", CreatedAt: createdAt}
}

func uid74391RoundTrip(t *testing.T, gateway *impl.OhttpRelayGateway, ctx impl.RequestContext, body []byte, nonce []byte, now int64) []byte {
	t.Helper()
	req, err := gateway.Encapsulate(ctx, body, 0, now)
	if err != nil {
		t.Fatalf("encapsulate %q: %v", ctx.RequestID, err)
	}
	accepted, err := gateway.Accept(req, now)
	if err != nil {
		t.Fatalf("accept %q: %v", ctx.RequestID, err)
	}
	responseCtx, err := gateway.FetchSource(accepted, body)
	if err != nil {
		t.Fatalf("fetch source %q: %v", ctx.RequestID, err)
	}
	response, err := gateway.Respond(responseCtx, body, nonce)
	if err != nil {
		t.Fatalf("respond %q: %v", ctx.RequestID, err)
	}
	opened, err := gateway.DecryptResponse(responseCtx, response, now+1)
	if err != nil {
		t.Fatalf("decrypt response %q: %v", ctx.RequestID, err)
	}
	return opened
}

func TestUID74391GateOneConcurrentReplayHasExactlyOneOriginFetch(t *testing.T) {
	const rounds = 8
	const workers = 96

	for round := 0; round < rounds; round++ {
		gateway := impl.NewOhttpRelayGateway(4096, 1000)
		if err := gateway.InstallConfig(uid74391Config(5, 7, 0, 100000)); err != nil {
			t.Fatalf("install config round %d: %v", round, err)
		}
		ctx := uid74391Request(fmt.Sprintf("uid74391-concurrent-%d", round), 5, 100)
		payload := []byte("uid74391-concurrent-replay-payload")
		req, err := gateway.Encapsulate(ctx, payload, 4, 100)
		if err != nil {
			t.Fatalf("encapsulate round %d: %v", round, err)
		}
		digest, err := gateway.RelayFingerprint(req)
		if err != nil || len(digest) != 64 {
			t.Fatalf("fingerprint = %q, %v", digest, err)
		}

		var wins, replays, unexpected, originCalls atomic.Int64
		errs := make(chan error, workers)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for worker := 0; worker < workers; worker++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				accepted, acceptErr := gateway.Accept(req, 100)
				if acceptErr != nil {
					switch {
					case errors.Is(acceptErr, impl.ErrReplay):
						replays.Add(1)
					default:
						unexpected.Add(1)
						errs <- acceptErr
					}
					return
				}
				wins.Add(1)
				originCalls.Add(1)
				responseCtx, fetchErr := gateway.FetchSource(accepted, []byte("origin-body"))
				if fetchErr != nil {
					errs <- fetchErr
					return
				}
				if _, respondErr := gateway.Respond(responseCtx, []byte("origin-body"), []byte(fmt.Sprintf("uid74391-winner-nonce-%d", round))); respondErr != nil {
					errs <- respondErr
				}
			}()
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("round %d worker error: %v", round, err)
		}

		if wins.Load() != 1 || replays.Load() != workers-1 || unexpected.Load() != 0 {
			t.Fatalf("round %d outcomes wins=%d replays=%d unexpected=%d", round, wins.Load(), replays.Load(), unexpected.Load())
		}
		if originCalls.Load() != 1 {
			t.Fatalf("round %d origin calls=%d, want 1", round, originCalls.Load())
		}
		if got := gateway.ReplayCount(); got != 1 {
			t.Fatalf("round %d replay count=%d, want 1", round, got)
		}
		snapshot := gateway.Snapshot()
		if snapshot.ReplayEntries != 1 || len(snapshot.Pending) != 1 || snapshot.Pending[0] != digest {
			t.Fatalf("round %d snapshot=%+v pending=%v digest=%s", round, snapshot, snapshot.Pending, digest)
		}
		stats := gateway.Stats()
		if stats.Accepted != 1 || stats.Replayed != workers-1 || stats.Rejected != workers-1 || stats.Fetched != 1 {
			t.Fatalf("round %d stats=%+v", round, stats)
		}
	}
}

func TestUID74391GateTwoOneEntryPerDigestAndZeroExpiredResidue(t *testing.T) {
	const entries = 1000
	gateway := impl.NewOhttpRelayGateway(1<<20, 50)
	if err := gateway.InstallConfig(uid74391Config(5, 7, 0, 100000)); err != nil {
		t.Fatalf("install: %v", err)
	}

	lastRequest := impl.EncapRequest{}
	digests := make(map[string]struct{}, entries)
	for i := 0; i < entries; i++ {
		ctx := uid74391Request(fmt.Sprintf("uid74391-cache-%04d", i), 5, 0)
		body := []byte(fmt.Sprintf("uid74391-cache-payload-%04d", i))
		req, err := gateway.Encapsulate(ctx, body, i%5, 0)
		if err != nil {
			t.Fatalf("encapsulate %d: %v", i, err)
		}
		if _, err := gateway.Accept(req, 0); err != nil {
			t.Fatalf("first accept %d: %v", i, err)
		}
		if _, err := gateway.Accept(req, 0); !errors.Is(err, impl.ErrReplay) {
			t.Fatalf("duplicate %d error=%v, want ErrReplay", i, err)
		}
		digest, err := gateway.RelayFingerprint(req)
		if err != nil {
			t.Fatalf("fingerprint %d: %v", i, err)
		}
		digests[digest] = struct{}{}
		lastRequest = req
	}

	if len(digests) != entries {
		t.Fatalf("unique digests=%d, want %d", len(digests), entries)
	}
	if got := gateway.ReplayCount(); got != entries {
		t.Fatalf("count before cleanup=%d, want %d", got, entries)
	}
	snapshot := gateway.Snapshot()
	if snapshot.ReplayEntries != entries || len(snapshot.Pending) != entries {
		t.Fatalf("snapshot before cleanup=%+v pending=%d", snapshot, len(snapshot.Pending))
	}

	if removed := gateway.Purge(49); removed != 0 {
		t.Fatalf("purge before window boundary removed=%d, want 0", removed)
	}
	if got := gateway.ReplayCount(); got != entries {
		t.Fatalf("count at age 49=%d, want %d", got, entries)
	}
	if _, err := gateway.Accept(lastRequest, 49); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("replay inside window at age 49 error=%v, want ErrReplay", err)
	}

	if removed := gateway.Purge(50); removed != entries {
		t.Fatalf("purge at window boundary removed=%d, want %d", removed, entries)
	}
	if got := gateway.ReplayCount(); got != 0 {
		t.Fatalf("count after cleanup=%d, want 0", got)
	}
	if snapshot := gateway.Snapshot(); snapshot.ReplayEntries != 0 || len(snapshot.Pending) != 0 {
		t.Fatalf("snapshot after cleanup=%+v", snapshot)
	}
	if removed := gateway.Purge(1000); removed != 0 {
		t.Fatalf("second purge removed=%d, want 0", removed)
	}
	if stats := gateway.Stats(); stats.Purged != entries {
		t.Fatalf("purged stats=%d, want %d", stats.Purged, entries)
	}

	if _, err := gateway.Accept(lastRequest, 50); err != nil {
		t.Fatalf("expired digest should be admissible after retention cleanup: %v", err)
	}
	if got := gateway.ReplayCount(); got != 1 {
		t.Fatalf("re-admitted count=%d, want 1", got)
	}
}

func TestUID74391PinnedContextSurvivesRotationAndValidity(t *testing.T) {
	gateway := impl.NewOhttpRelayGateway(4096, 1000)
	oldConfig := uid74391Config(1, 1, 0, 100)
	if err := gateway.InstallConfig(oldConfig); err != nil {
		t.Fatalf("install old: %v", err)
	}
	oldCtx := uid74391Request("uid74391-old-pinned", 1, 10)
	oldBody := []byte("uid74391-old-origin-body")
	oldReq, err := gateway.Encapsulate(oldCtx, oldBody, 2, 10)
	if err != nil {
		t.Fatalf("encapsulate old: %v", err)
	}
	oldAccepted, err := gateway.Accept(oldReq, 20)
	if err != nil {
		t.Fatalf("accept old: %v", err)
	}
	oldResponseCtx, err := gateway.FetchSource(oldAccepted, oldBody)
	if err != nil {
		t.Fatalf("fetch old: %v", err)
	}
	oldResponse, err := gateway.Respond(oldResponseCtx, oldBody, []byte("uid74391-old-response-nonce"))
	if err != nil {
		t.Fatalf("respond old: %v", err)
	}
	if opened, err := gateway.DecryptResponse(oldResponseCtx, oldResponse, 50); err != nil || !bytes.Equal(opened, oldBody) {
		t.Fatalf("old pinned decrypt at 50 = %q, %v", opened, err)
	}
	if opened, err := gateway.DecryptResponse(oldResponseCtx, oldResponse, 99); err != nil || !bytes.Equal(opened, oldBody) {
		t.Fatalf("old pinned decrypt at 99 = %q, %v", opened, err)
	}

	newConfig := uid74391Config(2, 2, 100, 1000)
	if err := gateway.RotateConfig(newConfig, 100); err != nil {
		t.Fatalf("rotate new key: %v", err)
	}
	if _, err := gateway.ConfigForKey(1, 100); !errors.Is(err, impl.ErrConfigExpired) {
		t.Fatalf("old config at NotAfter error=%v, want ErrConfigExpired", err)
	}
	newCtx := uid74391Request("uid74391-new-pinned", 2, 100)
	if opened := uid74391RoundTrip(t, gateway, newCtx, []byte("uid74391-new-origin-body"), []byte("uid74391-new-response-nonce"), 100); !bytes.Equal(opened, []byte("uid74391-new-origin-body")) {
		t.Fatalf("new rotated roundtrip = %q", opened)
	}
	if _, err := gateway.Accept(oldReq, 100); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("old replay after rotation error=%v, want ErrReplay", err)
	}
	lateOldReq, err := gateway.Encapsulate(oldCtx, []byte("uid74391-late-old"), 0, 90)
	if err != nil {
		t.Fatalf("encapsulate late old before expiry: %v", err)
	}
	if _, err := gateway.Accept(lateOldReq, 100); !errors.Is(err, impl.ErrConfigExpired) {
		t.Fatalf("accept late old at expiry error=%v, want ErrConfigExpired", err)
	}
	if _, err := gateway.Encapsulate(oldCtx, []byte("uid74391-expired-new"), 0, 100); !errors.Is(err, impl.ErrConfigExpired) {
		t.Fatalf("encapsulate with expired old key error=%v, want ErrConfigExpired", err)
	}
	if _, err := gateway.DecryptResponse(oldResponseCtx, oldResponse, 100); !errors.Is(err, impl.ErrConfigExpired) {
		t.Fatalf("decrypt old response after validity error=%v, want ErrConfigExpired", err)
	}

	sameIDGateway := impl.NewOhttpRelayGateway(4096, 1000)
	if err := sameIDGateway.InstallConfig(uid74391Config(7, 7, 0, 1000)); err != nil {
		t.Fatalf("install same id old: %v", err)
	}
	sameOldCtx := uid74391Request("uid74391-same-id-old", 7, 10)
	sameOldBody := []byte("uid74391-same-id-old-body")
	sameOldReq, err := sameIDGateway.Encapsulate(sameOldCtx, sameOldBody, 0, 10)
	if err != nil {
		t.Fatalf("same id encapsulate old: %v", err)
	}
	sameOldAccepted, err := sameIDGateway.Accept(sameOldReq, 20)
	if err != nil {
		t.Fatalf("same id accept old: %v", err)
	}
	sameOldRC, err := sameIDGateway.FetchSource(sameOldAccepted, sameOldBody)
	if err != nil {
		t.Fatalf("same id fetch old: %v", err)
	}
	sameOldResp, err := sameIDGateway.Respond(sameOldRC, sameOldBody, []byte("uid74391-same-id-old-nonce"))
	if err != nil {
		t.Fatalf("same id respond old: %v", err)
	}
	if err := sameIDGateway.RotateConfig(uid74391Config(7, 8, 0, 2000), 30); err != nil {
		t.Fatalf("rotate same key id: %v", err)
	}
	current, err := sameIDGateway.ConfigForKey(7, 40)
	if err != nil || current.PublicKey[0] != 8 {
		t.Fatalf("current same-id config=%+v err=%v, want material 8", current, err)
	}
	if opened, err := sameIDGateway.DecryptResponse(sameOldRC, sameOldResp, 40); err != nil || !bytes.Equal(opened, sameOldBody) {
		t.Fatalf("pinned same-id old response after material rotation = %q, %v", opened, err)
	}
	newSameCtx := uid74391Request("uid74391-same-id-new", 7, 40)
	if opened := uid74391RoundTrip(t, sameIDGateway, newSameCtx, []byte("uid74391-same-id-new-body"), []byte("uid74391-same-id-new-nonce"), 40); !bytes.Equal(opened, []byte("uid74391-same-id-new-body")) {
		t.Fatalf("same-id new roundtrip = %q", opened)
	}
}

func TestUID74391BoundaryMatrix(t *testing.T) {
	gateway := impl.NewOhttpRelayGateway(16, 100)
	if err := gateway.InstallConfig(uid74391Config(5, 7, 0, 1000)); err != nil {
		t.Fatalf("install: %v", err)
	}
	ctx := uid74391Request("uid74391-boundary", 5, 0)

	emptyGateway := impl.NewOhttpRelayGateway(1024, 100)
	if err := emptyGateway.InstallConfig(uid74391Config(5, 7, 0, 1000)); err != nil {
		t.Fatalf("install empty gateway: %v", err)
	}
	emptyContext := uid74391Request("uid74391-empty-payload", 5, 0)
	if opened := uid74391RoundTrip(t, emptyGateway, emptyContext, nil, []byte("uid74391-empty-nonce"), 0); len(opened) != 0 {
		t.Fatalf("empty payload roundtrip length=%d, want 0", len(opened))
	}
	emptyRequestIDContext := impl.RequestContext{KeyID: 5, SymAlg: "aes-128-gcm", CreatedAt: 0}
	if opened := uid74391RoundTrip(t, emptyGateway, emptyRequestIDContext, []byte("empty-request-id"), []byte("uid74391-empty-request-id-nonce"), 0); string(opened) != "empty-request-id" {
		t.Fatalf("empty request id roundtrip=%q", opened)
	}

	if _, err := gateway.Encapsulate(ctx, nil, 0, 0); err != nil {
		t.Fatalf("empty payload encapsulate: %v", err)
	}
	if _, err := gateway.Encapsulate(ctx, make([]byte, 16), 0, 0); err != nil {
		t.Fatalf("exact limit payload: %v", err)
	}
	if _, err := gateway.Encapsulate(ctx, make([]byte, 15), 1, 0); err != nil {
		t.Fatalf("payload plus padding at limit: %v", err)
	}
	if _, err := gateway.Encapsulate(ctx, make([]byte, 16), 1, 0); !errors.Is(err, impl.ErrCipherTooLarge) {
		t.Fatalf("payload plus padding over limit error=%v, want ErrCipherTooLarge", err)
	}
	if _, err := gateway.Encapsulate(ctx, []byte("x"), -1, 0); !errors.Is(err, impl.ErrBadPadding) {
		t.Fatalf("negative padding error=%v, want ErrBadPadding", err)
	}
	if _, err := gateway.FetchSource(impl.RequestContext{}, nil); !errors.Is(err, impl.ErrUnknownRequest) {
		t.Fatalf("unknown fetch error=%v, want ErrUnknownRequest", err)
	}

	for _, cfg := range []impl.KeyConfig{
		uid74391Config(0, 1, 0, 10),
		func() impl.KeyConfig { c := uid74391Config(8, 1, 0, 10); c.PublicKey = nil; return c }(),
		func() impl.KeyConfig { c := uid74391Config(9, 1, 20, 10); return c }(),
	} {
		if err := gateway.InstallConfig(cfg); !errors.Is(err, impl.ErrBadConfig) {
			t.Fatalf("invalid config %+v error=%v, want ErrBadConfig", cfg, err)
		}
	}

	windowGateway := impl.NewOhttpRelayGateway(1024, 100)
	if err := windowGateway.InstallConfig(uid74391Config(9, 1, 10, 20)); err != nil {
		t.Fatalf("install window: %v", err)
	}
	if _, err := windowGateway.ConfigForKey(9, 9); !errors.Is(err, impl.ErrConfigExpired) {
		t.Fatalf("before NotBefore error=%v, want ErrConfigExpired", err)
	}
	if _, err := windowGateway.ConfigForKey(9, 10); err != nil {
		t.Fatalf("at NotBefore: %v", err)
	}
	if _, err := windowGateway.ConfigForKey(9, 20); !errors.Is(err, impl.ErrConfigExpired) {
		t.Fatalf("at NotAfter error=%v, want ErrConfigExpired", err)
	}

	body := []byte("boundary-body")
	req, err := gateway.Encapsulate(ctx, body, 0, 0)
	if err != nil {
		t.Fatalf("encapsulate flow: %v", err)
	}
	accepted, err := gateway.Accept(req, 0)
	if err != nil {
		t.Fatalf("accept flow: %v", err)
	}
	rc, err := gateway.FetchSource(accepted, body)
	if err != nil {
		t.Fatalf("fetch flow: %v", err)
	}
	resp, err := gateway.Respond(rc, body, []byte("uid74391-boundary-nonce"))
	if err != nil {
		t.Fatalf("respond: %v", err)
	}
	if _, err := gateway.Respond(rc, body, []byte("uid74391-boundary-nonce")); !errors.Is(err, impl.ErrNonceReused) {
		t.Fatalf("reused nonce error=%v, want ErrNonceReused", err)
	}
	tampered := resp
	tampered.Ciphertext = append([]byte(nil), resp.Ciphertext...)
	tampered.Ciphertext[0] ^= 0xff
	if _, err := gateway.DecryptResponse(rc, tampered, 1); !errors.Is(err, impl.ErrDecrypt) {
		t.Fatalf("tampered response error=%v, want ErrDecrypt", err)
	}
	keyMismatch := resp
	keyMismatch.KeyID = 999
	if _, err := gateway.DecryptResponse(rc, keyMismatch, 1); !errors.Is(err, impl.ErrContextMismatch) {
		t.Fatalf("response key mismatch error=%v, want ErrContextMismatch", err)
	}
	wrongContext := rc
	wrongContext.RequestID = "uid74391-other-request"
	if _, err := gateway.DecryptResponse(wrongContext, resp, 1); !errors.Is(err, impl.ErrContextMismatch) {
		t.Fatalf("wrong context error=%v, want ErrContextMismatch", err)
	}
}

func TestUID74391ConcurrentMixedStressAndCleanup(t *testing.T) {
	const workers = 16
	const cycles = 250
	gateway := impl.NewOhttpRelayGateway(4096, 10000)
	if err := gateway.InstallConfig(uid74391Config(5, 7, 0, 1000000)); err != nil {
		t.Fatalf("install: %v", err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, workers*cycles)
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for cycle := 0; cycle < cycles; cycle++ {
				requestID := fmt.Sprintf("uid74391-stress-%d-%d", worker, cycle)
				body := []byte(fmt.Sprintf("uid74391-stress-body-%d-%d", worker, cycle))
				ctx := uid74391Request(requestID, 5, 0)
				req, err := gateway.Encapsulate(ctx, body, cycle%4, 0)
				if err != nil {
					errs <- err
					return
				}
				accepted, err := gateway.Accept(req, 0)
				if err != nil {
					errs <- err
					return
				}
				rc, err := gateway.FetchSource(accepted, body)
				if err != nil {
					errs <- err
					return
				}
				nonce := []byte(fmt.Sprintf("uid74391-stress-nonce-%d-%d", worker, cycle))
				resp, err := gateway.Respond(rc, body, nonce)
				if err != nil {
					errs <- err
					return
				}
				opened, err := gateway.DecryptResponse(rc, resp, 1)
				if err != nil || !bytes.Equal(opened, body) {
					errs <- fmt.Errorf("roundtrip %s: %w body=%q", requestID, err, opened)
					return
				}
				if _, err := gateway.Accept(req, 0); !errors.Is(err, impl.ErrReplay) {
					errs <- fmt.Errorf("stress replay %s: %w", requestID, err)
					return
				}
			}
		}(worker)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	total := workers * cycles
	stats := gateway.Stats()
	if stats.Accepted != total || stats.Replayed != total || stats.Fetched != total {
		t.Fatalf("stress stats=%+v, want accepted/replayed/fetched=%d", stats, total)
	}
	if got := gateway.ReplayCount(); got != total {
		t.Fatalf("stress replay count=%d, want %d", got, total)
	}
	if removed := gateway.Purge(100000); removed != total {
		t.Fatalf("stress purge removed=%d, want %d", removed, total)
	}
	if got := gateway.ReplayCount(); got != 0 {
		t.Fatalf("stress residual after purge=%d, want 0", got)
	}
}

func TestUID74391ConcurrentPurgeInterleaving(t *testing.T) {
	const requests = 4000
	gateway := impl.NewOhttpRelayGateway(4096, 1000)
	if err := gateway.InstallConfig(uid74391Config(5, 7, 0, 1_000_000)); err != nil {
		t.Fatalf("install: %v", err)
	}

	requestList := make([]impl.EncapRequest, requests)
	for i := 0; i < requests; i++ {
		ctx := uid74391Request(fmt.Sprintf("uid74391-interleave-%04d", i), 5, 0)
		req, err := gateway.Encapsulate(ctx, []byte(fmt.Sprintf("interleave-%04d", i)), 0, 0)
		if err != nil {
			t.Fatalf("encapsulate %d: %v", i, err)
		}
		requestList[i] = req
	}

	var workersWG sync.WaitGroup
	errs := make(chan error, requests)
	for worker := 0; worker < 16; worker++ {
		workersWG.Add(1)
		go func(worker int) {
			defer workersWG.Done()
			for i := worker; i < requests; i += 16 {
				if _, err := gateway.Accept(requestList[i], 0); err != nil {
					errs <- err
					return
				}
			}
		}(worker)
	}

	var purgerWG sync.WaitGroup
	purgerWG.Add(1)
	go func() {
		defer purgerWG.Done()
		for round := 0; round < 200; round++ {
			gateway.Purge(int64(1000 + round*10))
			runtime.Gosched()
		}
	}()

	workersWG.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent accept error: %v", err)
	}
	purgerWG.Wait()

	if removed := gateway.Purge(1 << 62); removed < 0 {
		t.Fatalf("final purge returned %d", removed)
	}
	if got := gateway.ReplayCount(); got != 0 {
		t.Fatalf("residual after interleaved purge=%d, want 0", got)
	}
}
