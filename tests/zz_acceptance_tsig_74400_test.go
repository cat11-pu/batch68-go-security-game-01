package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	impl "gsb/batch68-go-safety-net-14"
)

const acceptanceKey74400 = "accept-74400"

func acceptanceConfig74400(fudge, maxFudge int64, chainLimit, replaySize int) impl.MacConfig {
	return impl.MacConfig{
		FudgeSeconds:    fudge,
		MaxFudgeSeconds: maxFudge,
		MinMacLength:    8,
		MaxMacLength:    32,
		ReplayCacheSize: replaySize,
		MaxChainLength:  chainLimit,
	}
}

func registerAcceptanceKey74400(t *testing.T, m *impl.TsigMacWindow) {
	t.Helper()
	err := m.RegisterKey(impl.KeyRecord{
		Name:         acceptanceKey74400,
		Algorithm:    "hmac-sha256",
		Secret:       []byte("acceptance-shared-secret-for-uid-74400"),
		MinMacLength: 10,
		MaxMacLength: 16,
	})
	if err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
}

func signAcceptanceMessage74400(t *testing.T, m *impl.TsigMacWindow, tick int64, id uint16, raw string) impl.SignedMessage {
	t.Helper()
	msg := impl.SignedMessage{
		Raw:        []byte(raw),
		KeyName:    acceptanceKey74400,
		OriginalID: id,
	}
	signed, err := m.Sign(msg, tick)
	if err != nil {
		t.Fatalf("Sign(%s, %d, %d) failed: %v", raw, tick, id, err)
	}
	return signed
}

func assertSignedReply74400(t *testing.T, m *impl.TsigMacWindow, outcome impl.VerifyOutcome, request impl.SignedMessage) {
	t.Helper()
	if len(outcome.Reply.Mac) == 0 {
		t.Fatalf("reply for %s has no MAC: %+v", outcome.Code, outcome.Reply)
	}
	if outcome.Reply.ServerTime != outcome.ServerTime || outcome.Reply.ServerTime == 0 {
		t.Fatalf("reply server time = %d, outcome server time = %d", outcome.Reply.ServerTime, outcome.ServerTime)
	}
	if outcome.Reply.Code != outcome.Code || outcome.Reply.KeyName != acceptanceKey74400 {
		t.Fatalf("reply metadata = %+v, want code %s and key %s", outcome.Reply, outcome.Code, acceptanceKey74400)
	}
	if !m.VerifyReply(outcome.Reply, request) {
		t.Fatalf("reply signature does not verify for code %s", outcome.Code)
	}
}

func absInt6474400(value int64) int64 {
	if value < 0 {
		return -value
	}
	return value
}

func TestAcceptanceOutOfWindowZeroExecutionAndSignedTimeReplies74400(t *testing.T) {
	const base int64 = 1700000000

	for _, fudge := range []int64{5, 10, 25, 30, 60} {
		t.Run(fmt.Sprintf("fudge-%d", fudge), func(t *testing.T) {
			m := impl.NewTsigMacWindow(acceptanceConfig74400(fudge, 60, 64, 4096))
			registerAcceptanceKey74400(t, m)

			accepted := 0
			outsideExecuted := 0
			timeRejects := 0
			signedTimeReplies := 0
			offsetIndex := uint16(0)

			for offset := int64(-120); offset <= 120; offset++ {
				offsetIndex++
				raw := fmt.Sprintf("fixed-clock-fudge-%d-offset-%d", fudge, offset)
				signed := signAcceptanceMessage74400(t, m, base, offsetIndex, raw)
				outcome, err := m.Execute(signed, base+offset)
				if err != nil {
					t.Fatalf("Execute offset=%d returned error: %v", offset, err)
				}

				inWindow := absInt6474400(offset) <= fudge
				if inWindow {
					if !outcome.OK || outcome.Code != impl.CodeNoError {
						t.Fatalf("offset=%d inside fudge=%d rejected: %+v", offset, fudge, outcome)
					}
					assertSignedReply74400(t, m, outcome, signed)
					accepted++
					continue
				}

				if outcome.OK {
					outsideExecuted++
					t.Errorf("outside offset=%d fudge=%d was executed: %+v", offset, fudge, outcome)
					continue
				}
				if outcome.Code != impl.CodeTimeErr {
					t.Fatalf("offset=%d outside fudge=%d code = %s, want TIMEERR", offset, fudge, outcome.Code)
				}
				if outcome.ServerTime != base+offset {
					t.Fatalf("server time = %d, want %d", outcome.ServerTime, base+offset)
				}
				assertSignedReply74400(t, m, outcome, signed)
				timeRejects++
				signedTimeReplies++
			}

			stats := m.Stats()
			if outsideExecuted != 0 {
				t.Fatalf("outside-window executions = %d, want 0", outsideExecuted)
			}
			if timeRejects != 241-accepted || stats.TimeErrors != timeRejects {
				t.Fatalf("time rejects local=%d stats=%d accepted=%d", timeRejects, stats.TimeErrors, accepted)
			}
			if signedTimeReplies != timeRejects {
				t.Fatalf("signed time replies = %d/%d", signedTimeReplies, timeRejects)
			}
			if m.Applied() != accepted || stats.Executed != accepted {
				t.Fatalf("applied=%d statsExecuted=%d accepted=%d", m.Applied(), stats.Executed, accepted)
			}
		})
	}

	t.Run("live-wall-clock-samples", func(t *testing.T) {
		m := impl.NewTsigMacWindow(acceptanceConfig74400(25, 60, 64, 4096))
		registerAcceptanceKey74400(t, m)
		now := time.Now().Unix()
		appliedBefore := m.Applied()
		rejects := 0
		for index, offset := range []int64{-60, -31, -26, -25, -24, -1, 0, 1, 24, 25, 26, 31, 60} {
			signTime := now - offset
			signed := signAcceptanceMessage74400(t, m, signTime, uint16(index+1),
				fmt.Sprintf("live-clock-offset-%d", offset))
			outcome, err := m.Execute(signed, now)
			if err != nil {
				t.Fatalf("live Execute offset=%d: %v", offset, err)
			}
			if absInt6474400(offset) <= 25 {
				if !outcome.OK {
					t.Fatalf("live in-window offset=%d rejected: %+v", offset, outcome)
				}
				assertSignedReply74400(t, m, outcome, signed)
				continue
			}
			if outcome.Code != impl.CodeTimeErr || outcome.ServerTime != now {
				t.Fatalf("live outside offset=%d outcome=%+v", offset, outcome)
			}
			assertSignedReply74400(t, m, outcome, signed)
			rejects++
		}
		if rejects != 6 {
			t.Fatalf("live time rejects = %d, want 6", rejects)
		}
		if m.Applied()-appliedBefore != 7 {
			t.Fatalf("live applied delta = %d, want 7 in-window samples", m.Applied()-appliedBefore)
		}
	})
}

func TestAcceptanceChainLinksAllSegmentsAndRejectsBrokenPrefix74400(t *testing.T) {
	m := impl.NewTsigMacWindow(acceptanceConfig74400(30, 60, 128, 4096))
	registerAcceptanceKey74400(t, m)
	const peer = "chain-uid74400"
	if err := m.StartStream(peer); err != nil {
		t.Fatalf("StartStream: %v", err)
	}

	var previous []byte
	for segment := 1; segment <= 32; segment++ {
		tick := int64(2000 + segment)
		signed := signAcceptanceMessage74400(t, m, tick, uint16(segment), fmt.Sprintf("chain-segment-%02d", segment))
		outcome, err := m.AdvanceStream(peer, signed, tick)
		if err != nil {
			t.Fatalf("segment %d Advance error: %v", segment, err)
		}
		if !outcome.OK || outcome.Code != impl.CodeNoError {
			t.Fatalf("segment %d outcome=%+v", segment, outcome)
		}
		assertSignedReply74400(t, m, outcome, signed)
		digest := m.StreamDigest(peer)
		if len(digest) != sha256Size74400() {
			t.Fatalf("segment %d digest length=%d", segment, len(digest))
		}
		if previous != nil && bytes.Equal(digest, previous) {
			t.Fatalf("segment %d digest did not advance", segment)
		}
		if !bytes.Equal(outcome.Reply.ChainedOn, digest) {
			t.Fatalf("segment %d reply ChainedOn is not the current chain digest", segment)
		}
		previous = append([]byte(nil), digest...)
	}
	if stats := m.Stats(); stats.Chained != 32 || stats.Verified < 32 || stats.Requests != 32 {
		t.Fatalf("chain stats=%+v, want Chained=32 Requests=32", stats)
	}

	breakCases := []struct {
		name   string
		peer   string
		first  uint16
		second uint16
		raw2   string
	}{
		{name: "skip-segment", peer: "break-skip", first: 1, second: 3, raw2: "skip-third-id"},
		{name: "out-of-order", peer: "break-order", first: 0, second: 2, raw2: "second-id-first"},
		{name: "duplicate-previous-id", peer: "break-duplicate", first: 1, second: 1, raw2: "duplicate-first-id"},
	}
	for _, tc := range breakCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := m.StartStream(tc.peer); err != nil {
				t.Fatalf("StartStream %s: %v", tc.peer, err)
			}
			if tc.first != 0 {
				first := signAcceptanceMessage74400(t, m, 3000, tc.first, tc.peer+"-first")
				if outcome, err := m.AdvanceStream(tc.peer, first, 3000); err != nil || !outcome.OK {
					t.Fatalf("first advance = %+v/%v", outcome, err)
				}
			}
			second := signAcceptanceMessage74400(t, m, 3001, tc.second, tc.raw2)
			outcome, err := m.AdvanceStream(tc.peer, second, 3001)
			if err != nil {
				t.Fatalf("broken advance returned transport error: %v", err)
			}
			if outcome.OK || outcome.Code != impl.CodeChainErr {
				t.Fatalf("broken chain outcome=%+v, want CHAINERR", outcome)
			}
			if outcome.ServerTime != 3001 || len(outcome.Reply.Mac) == 0 || !m.VerifyReply(outcome.Reply, second) {
				t.Fatalf("chain error reply invalid: %+v", outcome.Reply)
			}
			if _, err := m.AdvanceStream(tc.peer, second, 3002); !errors.Is(err, impl.ErrNoStream) {
				t.Fatalf("advance after broken chain error=%v, want ErrNoStream", err)
			}
		})
	}

	t.Run("chain-length-boundary", func(t *testing.T) {
		limited := impl.NewTsigMacWindow(acceptanceConfig74400(30, 60, 2, 16))
		registerAcceptanceKey74400(t, limited)
		peer := "limit-two"
		if err := limited.StartStream(peer); err != nil {
			t.Fatal(err)
		}
		for id := uint16(1); id <= 2; id++ {
			msg := signAcceptanceMessage74400(t, limited, 4000+int64(id), id, fmt.Sprintf("limit-%d", id))
			if out, err := limited.AdvanceStream(peer, msg, 4000+int64(id)); err != nil || !out.OK {
				t.Fatalf("id=%d advance=%+v/%v", id, out, err)
			}
		}
		third := signAcceptanceMessage74400(t, limited, 4003, 3, "limit-third")
		out, err := limited.AdvanceStream(peer, third, 4003)
		if err != nil || out.Code != impl.CodeChainErr {
			t.Fatalf("third chain = %+v/%v, want CHAINERR", out, err)
		}
		if _, err := limited.AdvanceStream(peer, third, 4004); !errors.Is(err, impl.ErrNoStream) {
			t.Fatalf("post-limit advance error=%v, want ErrNoStream", err)
		}
	})
}

func sha256Size74400() int { return 32 }

func TestAcceptanceSnapshotResumesChainAndReplayCache74400(t *testing.T) {
	cfg := acceptanceConfig74400(30, 60, 64, 64)
	source := impl.NewTsigMacWindow(cfg)
	registerAcceptanceKey74400(t, source)

	replayed := signAcceptanceMessage74400(t, source, 5000, 1, "snapshot-replay-request")
	if out, err := source.Execute(replayed, 5001); err != nil || !out.OK {
		t.Fatalf("seed execute = %+v/%v", out, err)
	}
	peer := "snapshot-chain"
	if err := source.StartStream(peer); err != nil {
		t.Fatal(err)
	}
	for id := uint16(1); id <= 4; id++ {
		msg := signAcceptanceMessage74400(t, source, 5100+int64(id), id, fmt.Sprintf("snap-chain-%d", id))
		if out, err := source.AdvanceStream(peer, msg, 5100+int64(id)); err != nil || !out.OK {
			t.Fatalf("seed chain id=%d: %+v/%v", id, out, err)
		}
	}
	originalDigest := source.StreamDigest(peer)
	snapshot, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	restored := impl.NewTsigMacWindow(cfg)
	if err := restored.Restore(snapshot); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if !bytes.Equal(restored.StreamDigest(peer), originalDigest) {
		t.Fatal("restored chain digest differs")
	}
	if restored.Applied() != source.Applied() || restored.Stats() != source.Stats() {
		t.Fatalf("restored state applied=%d stats=%+v; source applied=%d stats=%+v",
			restored.Applied(), restored.Stats(), source.Applied(), source.Stats())
	}
	if out, err := restored.Execute(replayed, 5002); err != nil || out.Code != impl.CodeReplay {
		t.Fatalf("restored replay = %+v/%v, want REPLAY", out, err)
	}
	next := signAcceptanceMessage74400(t, restored, 5200, 5, "snap-chain-5")
	out, err := restored.AdvanceStream(peer, next, 5200)
	if err != nil || !out.OK {
		t.Fatalf("restored chain continuation = %+v/%v", out, err)
	}
	if !bytes.Equal(out.Reply.ChainedOn, restored.StreamDigest(peer)) {
		t.Fatal("restored continuation reply chain anchor mismatch")
	}
}

func TestAcceptanceUint16SequenceWrapViaSnapshot74400(t *testing.T) {
	cfg := acceptanceConfig74400(30, 60, 16, 16)
	m := impl.NewTsigMacWindow(cfg)
	registerAcceptanceKey74400(t, m)
	peer := "wrap"
	if err := m.StartStream(peer); err != nil {
		t.Fatal(err)
	}
	first := signAcceptanceMessage74400(t, m, 6000, 1, "wrap-first")
	if out, err := m.AdvanceStream(peer, first, 6000); err != nil || !out.OK {
		t.Fatalf("first wrap setup = %+v/%v", out, err)
	}
	snapshot, err := m.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(snapshot, &document); err != nil {
		t.Fatal(err)
	}
	streams := document["streams"].([]any)
	streamDocument := streams[0].(map[string]any)
	streamDocument["next_id"] = float64(math.MaxUint16)
	streamDocument["messages"] = float64(1)
	wrappedSnapshot, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	restored := impl.NewTsigMacWindow(cfg)
	if err := restored.Restore(wrappedSnapshot); err != nil {
		t.Fatalf("restore wrap state: %v", err)
	}
	maxID := signAcceptanceMessage74400(t, restored, 6100, math.MaxUint16, "wrap-max-id")
	if out, err := restored.AdvanceStream(peer, maxID, 6100); err != nil || !out.OK {
		t.Fatalf("MaxUint16 segment = %+v/%v", out, err)
	}
	zeroID := signAcceptanceMessage74400(t, restored, 6101, 0, "wrap-zero-id")
	if out, err := restored.AdvanceStream(peer, zeroID, 6101); err != nil || !out.OK {
		t.Fatalf("zero after wrap segment = %+v/%v", out, err)
	}
}

func TestAcceptanceTruncationAndBoundaryInputs74400(t *testing.T) {
	cfg := acceptanceConfig74400(30, 60, 64, 64)
	m := impl.NewTsigMacWindow(cfg)
	registerAcceptanceKey74400(t, m)
	valid := signAcceptanceMessage74400(t, m, 7000, 1, "truncation-base")
	beforeApplied := m.Applied()

	for _, length := range []int{0, 1, 4, 7, 9} {
		t.Run(fmt.Sprintf("short-mac-%d", length), func(t *testing.T) {
			bad := valid
			bad.Mac = append([]byte(nil), valid.Mac[:length]...)
			outcome, err := m.Execute(bad, 7005)
			if err != nil {
				t.Fatalf("Execute short MAC: %v", err)
			}
			if outcome.OK || outcome.Code != impl.CodeTruncErr {
				t.Fatalf("length=%d outcome=%+v, want TRUNCERR", length, outcome)
			}
			assertSignedReply74400(t, m, outcome, bad)
		})
	}

	longMAC := append(append([]byte(nil), valid.Mac...), make([]byte, 7)...)
	badLong := valid
	badLong.Mac = longMAC
	outcome, err := m.Execute(badLong, 7005)
	if err != nil || outcome.Code != impl.CodeTruncErr {
		t.Fatalf("long MAC outcome=%+v err=%v, want TRUNCERR", outcome, err)
	}
	assertSignedReply74400(t, m, outcome, badLong)

	tampered := valid
	tampered.Mac = append([]byte(nil), valid.Mac...)
	tampered.Mac[0] ^= 0xff
	outcome, err = m.Execute(tampered, 7005)
	if err != nil || outcome.Code != impl.CodeMacError {
		t.Fatalf("tampered MAC outcome=%+v err=%v, want MACERR", outcome, err)
	}
	assertSignedReply74400(t, m, outcome, tampered)

	if m.Applied() != beforeApplied {
		t.Fatalf("truncation/tamper path applied %d times, want 0", m.Applied()-beforeApplied)
	}
	if stats := m.Stats(); stats.Truncated != 6 || stats.MacErrors != 1 {
		t.Fatalf("stats=%+v, want Truncated=6 MacErrors=1", stats)
	}

	t.Run("empty-key-and-missing-stream", func(t *testing.T) {
		emptyKey := impl.SignedMessage{Raw: []byte("x"), KeyName: "", OriginalID: 1}
		outcome, err := m.Execute(emptyKey, 7005)
		if err != nil || outcome.Code != impl.CodeKeyError {
			t.Fatalf("empty key outcome=%+v err=%v", outcome, err)
		}
		if _, err := m.AdvanceStream("", valid, 7005); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("empty peer error=%v, want ErrInvalidArgument", err)
		}
		if _, err := m.AdvanceStream("missing-peer", valid, 7005); !errors.Is(err, impl.ErrNoStream) {
			t.Fatalf("missing peer error=%v, want ErrNoStream", err)
		}
		if err := m.CloseStream("missing-peer"); !errors.Is(err, impl.ErrNoStream) {
			t.Fatalf("close missing stream error=%v, want ErrNoStream", err)
		}
	})

	t.Run("extreme-timestamps-and-max-cap", func(t *testing.T) {
		extreme := impl.NewTsigMacWindow(acceptanceConfig74400(math.MaxInt64, 60, 16, 16))
		registerAcceptanceKey74400(t, extreme)
		atMax := signAcceptanceMessage74400(t, extreme, math.MaxInt64, 10, "extreme-max")
		if out, err := extreme.Execute(atMax, math.MaxInt64); err != nil || !out.OK {
			t.Fatalf("MaxInt64 same-time = %+v/%v", out, err)
		}
		expired := atMax
		if out, err := extreme.Execute(expired, math.MinInt64); err != nil || out.Code != impl.CodeTimeErr {
			t.Fatalf("extreme opposite timestamp = %+v/%v, want TIMEERR", out, err)
		} else if !extreme.VerifyReply(out.Reply, expired) {
			t.Fatal("extreme time reply signature invalid")
		}

		capped := impl.NewTsigMacWindow(acceptanceConfig74400(100, 60, 16, 16))
		registerAcceptanceKey74400(t, capped)
		msg := signAcceptanceMessage74400(t, capped, 8000, 11, "fudge-over-max")
		if out, err := capped.Execute(msg, 8060); err != nil || !out.OK {
			t.Fatalf("offset at MaxFudge=60 = %+v/%v, want accept", out, err)
		}
		msg2 := signAcceptanceMessage74400(t, capped, 8100, 12, "fudge-over-max-expired")
		out, err := capped.Execute(msg2, 8161)
		if err != nil || out.Code != impl.CodeTimeErr {
			t.Fatalf("offset 61 under cap = %+v/%v, want TIMEERR", out, err)
		}
	})

	t.Run("failed-restore-keeps-live-state", func(t *testing.T) {
		snapshot, err := m.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range [][]byte{nil, []byte("not-json"), []byte("{}"), []byte(`{"version":99}`), snapshot[:len(snapshot)-1]} {
			if err := m.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
				t.Fatalf("Restore(%q) error=%v, want ErrBadSnapshot", bad, err)
			}
		}
		if m.Applied() != beforeApplied {
			t.Fatalf("live applied changed after failed restores: %d", m.Applied())
		}
		if _, ok := m.KeyInfo(acceptanceKey74400); !ok {
			t.Fatal("key disappeared after failed restore")
		}
	})
}

func TestAcceptanceConcurrentStabilityAndSingleExecution74400(t *testing.T) {
	cfg := acceptanceConfig74400(30, 60, 512, 16384)
	m := impl.NewTsigMacWindow(cfg)
	registerAcceptanceKey74400(t, m)

	const executeWorkers = 32
	const executePerWorker = 200
	const streamWorkers = 16
	const streamSegments = 128

	var wg sync.WaitGroup
	start := make(chan struct{})
	var executeOK atomic.Int64
	var chainOK atomic.Int64
	var unexpected atomic.Int64

	for worker := 0; worker < executeWorkers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-start
			for i := 0; i < executePerWorker; i++ {
				id := uint16(worker*executePerWorker + i + 1)
				tick := int64(90000) + int64(id)
				msg := signAcceptanceMessage74400(t, m, tick, id, fmt.Sprintf("concurrent-execute-%d-%d", worker, i))
				outcome, err := m.Execute(msg, tick)
				if err != nil || !outcome.OK || !m.VerifyReply(outcome.Reply, msg) {
					unexpected.Add(1)
					t.Errorf("execute worker=%d i=%d outcome=%+v err=%v", worker, i, outcome, err)
					return
				}
				executeOK.Add(1)
			}
		}(worker)
	}

	for worker := 0; worker < streamWorkers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-start
			peer := fmt.Sprintf("concurrent-stream-%02d", worker)
			if err := m.StartStream(peer); err != nil {
				unexpected.Add(1)
				t.Errorf("StartStream %s: %v", peer, err)
				return
			}
			for segment := 1; segment <= streamSegments; segment++ {
				tick := int64(95000 + worker*1000 + segment)
				msg := signAcceptanceMessage74400(t, m, tick, uint16(segment),
					fmt.Sprintf("concurrent-chain-%d-%d", worker, segment))
				outcome, err := m.AdvanceStream(peer, msg, tick)
				if err != nil || !outcome.OK || !m.VerifyReply(outcome.Reply, msg) {
					unexpected.Add(1)
					t.Errorf("chain worker=%d segment=%d outcome=%+v err=%v", worker, segment, outcome, err)
					return
				}
				chainOK.Add(1)
			}
		}(worker)
	}

	for reader := 0; reader < 8; reader++ {
		wg.Add(1)
		go func(reader int) {
			defer wg.Done()
			<-start
			for i := 0; i < 250; i++ {
				_ = m.Stats()
				_ = m.Applied()
				_ = m.Config()
				_, _ = m.KeyInfo(acceptanceKey74400)
				_ = m.StreamDigest(fmt.Sprintf("concurrent-stream-%02d", i%streamWorkers))
				if i%25 == 0 {
					snapshot, err := m.Snapshot()
					if err != nil || !json.Valid(snapshot) {
						unexpected.Add(1)
						t.Errorf("reader snapshot i=%d err=%v valid=%v", i, err, json.Valid(snapshot))
					}
				}
			}
		}(reader)
	}

	beforeGoroutines := runtime.NumGoroutine()
	close(start)
	wg.Wait()
	runtime.GC()

	if unexpected.Load() != 0 || executeOK.Load() != executeWorkers*executePerWorker || chainOK.Load() != streamWorkers*streamSegments {
		t.Fatalf("concurrent results execute=%d chain=%d unexpected=%d", executeOK.Load(), chainOK.Load(), unexpected.Load())
	}
	stats := m.Stats()
	if m.Applied() != executeWorkers*executePerWorker || stats.Executed != executeWorkers*executePerWorker {
		t.Fatalf("applied=%d executed=%d want %d", m.Applied(), stats.Executed, executeWorkers*executePerWorker)
	}
	if stats.Chained != streamWorkers*streamSegments {
		t.Fatalf("chained=%d want %d", stats.Chained, streamWorkers*streamSegments)
	}
	if stats.Requests != executeWorkers*executePerWorker+streamWorkers*streamSegments {
		t.Fatalf("requests=%d want %d", stats.Requests, executeWorkers*executePerWorker+streamWorkers*streamSegments)
	}

	snapshot, err := m.Snapshot()
	if err != nil {
		t.Fatalf("final snapshot: %v", err)
	}
	restored := impl.NewTsigMacWindow(cfg)
	if err := restored.Restore(snapshot); err != nil {
		t.Fatalf("restore concurrent snapshot: %v", err)
	}
	if restored.Stats() != stats || restored.Applied() != m.Applied() {
		t.Fatalf("concurrent snapshot restore mismatch: restored %+v/%d live %+v/%d",
			restored.Stats(), restored.Applied(), stats, m.Applied())
	}

	t.Run("same-message-concurrent-duplicate-executes-once", func(t *testing.T) {
		duplicate := impl.NewTsigMacWindow(acceptanceConfig74400(30, 60, 16, 64))
		registerAcceptanceKey74400(t, duplicate)
		shared := signAcceptanceMessage74400(t, duplicate, 99000, 1, "same-message-barrier")
		const goroutines = 64
		var barrier sync.WaitGroup
		var startOnce sync.Once
		startChannel := make(chan struct{})
		var successes, replays, other atomic.Int64
		for i := 0; i < goroutines; i++ {
			barrier.Add(1)
			go func() {
				defer barrier.Done()
				<-startChannel
				outcome, err := duplicate.Execute(shared, 99001)
				if err != nil {
					other.Add(1)
					t.Errorf("concurrent duplicate error: %v", err)
					return
				}
				switch {
				case outcome.OK:
					successes.Add(1)
				case outcome.Code == impl.CodeReplay:
					replays.Add(1)
				default:
					other.Add(1)
					t.Errorf("unexpected code %s", outcome.Code)
				}
			}()
		}
		startOnce.Do(func() { close(startChannel) })
		barrier.Wait()
		if successes.Load() != 1 || replays.Load() != goroutines-1 || other.Load() != 0 {
			t.Fatalf("duplicate concurrency success=%d replay=%d other=%d", successes.Load(), replays.Load(), other.Load())
		}
		if duplicate.Applied() != 1 || duplicate.Stats().Replays != goroutines-1 {
			t.Fatalf("applied=%d replays=%d, want 1/%d", duplicate.Applied(), duplicate.Stats().Replays, goroutines-1)
		}
	})

	afterGoroutines := runtime.NumGoroutine()
	if afterGoroutines > beforeGoroutines+4 {
		t.Fatalf("goroutine count grew from %d to %d", beforeGoroutines, afterGoroutines)
	}
}
