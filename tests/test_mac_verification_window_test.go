package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-mac-verification-window"
)

func testWindowConfig() impl.WindowConfig {
	return impl.WindowConfig{
		WindowSize: 64,
		MaxKeys:    8,
		MaxTracked: 512,
	}
}

func installKey(t *testing.T, w *impl.MACVerificationWindow, keyID string, material []byte) {
	t.Helper()
	if err := w.InstallKey(keyID, material); err != nil {
		t.Fatalf("InstallKey(%q): %v", keyID, err)
	}
}

func seal(t *testing.T, w *impl.MACVerificationWindow, keyID string, sequence uint64, payload []byte) impl.Message {
	t.Helper()
	tag, err := w.ComputeTag(keyID, sequence, payload)
	if err != nil {
		t.Fatalf("ComputeTag(%q, %d): %v", keyID, sequence, err)
	}
	return impl.Message{KeyID: keyID, Sequence: sequence, Payload: payload, Tag: tag}
}

func accept(t *testing.T, w *impl.MACVerificationWindow, msg impl.Message) impl.VerifyVerdict {
	t.Helper()
	verdict, err := w.VerifyMAC(msg)
	if err != nil {
		t.Fatalf("VerifyMAC(%+v): %v", msg, err)
	}
	if !verdict.Accepted {
		t.Fatalf("VerifyMAC(%+v) = %+v, want accepted", msg, verdict)
	}
	return verdict
}

func TestInstallKeyBindsWindowIdentity(t *testing.T) {
	w := impl.NewMACVerificationWindow(testWindowConfig())
	installKey(t, w, "edge-a", []byte("material-alpha"))
	info, ok := w.Window("edge-a")
	if !ok {
		t.Fatal("Window lost the installed key")
	}
	if !info.Active || info.Floor != 0 || info.Ceiling != 0 || info.Tracked != 0 || info.Generation != 1 {
		t.Fatalf("window = %+v, want an empty active window at generation 1", info)
	}
	keys := w.Keys()
	if len(keys) != 1 || keys[0] != "edge-a" {
		t.Fatalf("keys = %v, want [edge-a]", keys)
	}
	if _, ok := w.Window("edge-missing"); ok {
		t.Fatal("Window reported progress for a key that was never installed")
	}
	stats := w.Stats()
	if stats.Installed != 1 || stats.ActiveKeys != 1 || stats.Tracked != 0 {
		t.Fatalf("stats = %+v, want one installed key and no tracked sequences", stats)
	}
	if got := w.Config(); got != testWindowConfig() {
		t.Fatalf("config = %+v, want %+v", got, testWindowConfig())
	}
}

func TestWindowConfigValidation(t *testing.T) {
	w := impl.NewMACVerificationWindow(testWindowConfig())
	bad := []impl.WindowConfig{
		{WindowSize: 0, MaxKeys: 8},
		{WindowSize: 64, MaxKeys: 0},
		{WindowSize: 64, MaxKeys: 8, MaxTracked: -1},
	}
	for _, cfg := range bad {
		if err := w.Configure(cfg); !errors.Is(err, impl.ErrBadConfig) {
			t.Fatalf("Configure(%+v) error = %v, want ErrBadConfig", cfg, err)
		}
	}
	good := impl.WindowConfig{WindowSize: 128, MaxKeys: 4, MaxTracked: 512}
	if err := w.Configure(good); err != nil {
		t.Fatalf("Configure(%+v): %v", good, err)
	}
	if got := w.Config(); got != good {
		t.Fatalf("config after Configure = %+v, want %+v", got, good)
	}
}

func TestKeyCapacityAndRetirement(t *testing.T) {
	cfg := testWindowConfig()
	cfg.MaxKeys = 2
	w := impl.NewMACVerificationWindow(cfg)
	installKey(t, w, "edge-a", []byte("material-a"))
	installKey(t, w, "edge-b", []byte("material-b"))
	if err := w.InstallKey("edge-c", []byte("material-c")); !errors.Is(err, impl.ErrKeyCapacity) {
		t.Fatalf("third key error = %v, want ErrKeyCapacity", err)
	}
	if err := w.RetireKey("edge-a"); err != nil {
		t.Fatalf("RetireKey: %v", err)
	}
	if _, ok := w.Window("edge-a"); ok {
		t.Fatal("retired key still reports a window")
	}
	if _, err := w.VerifyMAC(impl.Message{KeyID: "edge-a", Sequence: 1, Payload: []byte("x"), Tag: []byte("tag")}); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("message for the retired key error = %v, want ErrUnknownKey", err)
	}
	installKey(t, w, "edge-c", []byte("material-c"))
	stats := w.Stats()
	if stats.ActiveKeys != 2 || stats.Installed != 3 || stats.Retired != 1 {
		t.Fatalf("stats = %+v, want two active keys, three installs and one retirement", stats)
	}
}

func TestInstallKeyRejectsInvalidMaterial(t *testing.T) {
	w := impl.NewMACVerificationWindow(testWindowConfig())
	if err := w.InstallKey("", []byte("material")); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty key identifier error = %v, want ErrInvalidArgument", err)
	}
	if err := w.InstallKey("edge-a", nil); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty material error = %v, want ErrInvalidArgument", err)
	}
	installKey(t, w, "edge-a", []byte("material-a"))
	if err := w.InstallKey("edge-a", []byte("material-b")); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("duplicate key error = %v, want ErrInvalidArgument", err)
	}
	if stats := w.Stats(); stats.Installed != 1 || stats.ActiveKeys != 1 {
		t.Fatalf("stats = %+v, want exactly one installed key", stats)
	}
}

func TestVerifyAcceptsSequentialMessages(t *testing.T) {
	w := impl.NewMACVerificationWindow(testWindowConfig())
	installKey(t, w, "edge-a", []byte("material-alpha"))
	for seq := uint64(1); seq <= 3; seq++ {
		msg := seal(t, w, "edge-a", seq, []byte(fmt.Sprintf("payload-%d", seq)))
		verdict := accept(t, w, msg)
		if verdict.KeyID != "edge-a" || verdict.Sequence != seq {
			t.Fatalf("verdict = %+v, want key edge-a sequence %d", verdict, seq)
		}
		if verdict.Floor != 0 || verdict.Ceiling != seq || verdict.Generation != 1 {
			t.Fatalf("verdict = %+v, want floor 0 ceiling %d generation 1", verdict, seq)
		}
	}
	info, ok := w.Window("edge-a")
	if !ok || info.Floor != 0 || info.Ceiling != 3 || info.Tracked != 3 {
		t.Fatalf("window = %+v/%v, want floor 0 ceiling 3 with three tracked sequences", info, ok)
	}
	stats := w.Stats()
	if stats.Accepted != 3 || stats.Rejected != 0 || stats.MACCalls != 3 {
		t.Fatalf("stats = %+v, want three accepted messages and three authentication computations", stats)
	}
}

func TestVerifyRejectsTamperedTag(t *testing.T) {
	w := impl.NewMACVerificationWindow(testWindowConfig())
	installKey(t, w, "edge-a", []byte("material-alpha"))
	msg := seal(t, w, "edge-a", 1, []byte("payload"))
	tampered := msg
	tampered.Tag = append([]byte(nil), msg.Tag...)
	tampered.Tag[0] ^= 0x5a
	if _, err := w.VerifyMAC(tampered); !errors.Is(err, impl.ErrTagMismatch) {
		t.Fatalf("tampered tag error = %v, want ErrTagMismatch", err)
	}
	if stats := w.Stats(); stats.Accepted != 0 || stats.Rejected != 1 || stats.MACCalls != 1 {
		t.Fatalf("stats = %+v, want one rejected message and one authentication computation", stats)
	}
	accept(t, w, seal(t, w, "edge-a", 1, []byte("payload")))
	stats := w.Stats()
	if stats.Accepted != 1 || stats.Rejected != 1 || stats.MACCalls != 2 {
		t.Fatalf("stats = %+v, want the untampered message accepted exactly once", stats)
	}
}

func TestVerifyDetectsReplayWithinWindow(t *testing.T) {
	w := impl.NewMACVerificationWindow(testWindowConfig())
	installKey(t, w, "edge-a", []byte("material-alpha"))
	msg := seal(t, w, "edge-a", 5, []byte("payload"))
	accept(t, w, msg)
	if _, err := w.VerifyMAC(msg); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("second verification error = %v, want ErrReplay", err)
	}
	info, ok := w.Window("edge-a")
	if !ok || info.Ceiling != 5 || info.Tracked != 1 {
		t.Fatalf("window = %+v/%v, want one tracked sequence at ceiling 5", info, ok)
	}
	stats := w.Stats()
	if stats.Accepted != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one acceptance and one replay rejection", stats)
	}
}

func TestVerifyRejectsStaleSequence(t *testing.T) {
	cfg := testWindowConfig()
	cfg.WindowSize = 8
	w := impl.NewMACVerificationWindow(cfg)
	installKey(t, w, "edge-a", []byte("material-alpha"))
	accept(t, w, seal(t, w, "edge-a", 20, []byte("first")))
	if _, err := w.VerifyMAC(seal(t, w, "edge-a", 10, []byte("old"))); !errors.Is(err, impl.ErrStaleSequence) {
		t.Fatalf("old sequence error = %v, want ErrStaleSequence", err)
	}
	accept(t, w, seal(t, w, "edge-a", 21, []byte("next")))
	info, ok := w.Window("edge-a")
	if !ok || info.Floor != 14 || info.Ceiling != 21 || info.Tracked != 2 {
		t.Fatalf("window = %+v/%v, want floor 14 ceiling 21 with two tracked sequences", info, ok)
	}
}

func TestVerifyAdvancesWindowCeiling(t *testing.T) {
	cfg := testWindowConfig()
	cfg.WindowSize = 8
	w := impl.NewMACVerificationWindow(cfg)
	installKey(t, w, "edge-a", []byte("material-alpha"))
	accept(t, w, seal(t, w, "edge-a", 10, []byte("ten")))
	info, ok := w.Window("edge-a")
	if !ok || info.Floor != 3 || info.Ceiling != 10 || info.Tracked != 1 {
		t.Fatalf("window = %+v/%v, want floor 3 ceiling 10 with one tracked sequence", info, ok)
	}
	accept(t, w, seal(t, w, "edge-a", 11, []byte("eleven")))
	info, ok = w.Window("edge-a")
	if !ok || info.Floor != 4 || info.Ceiling != 11 || info.Tracked != 2 {
		t.Fatalf("window = %+v/%v, want floor 4 ceiling 11 with two tracked sequences", info, ok)
	}
	accept(t, w, seal(t, w, "edge-a", 12, []byte("twelve")))
	info, ok = w.Window("edge-a")
	if !ok || info.Floor != 5 || info.Ceiling != 12 || info.Tracked != 3 {
		t.Fatalf("window = %+v/%v, want floor 5 ceiling 12 with three tracked sequences", info, ok)
	}
	if _, err := w.VerifyMAC(seal(t, w, "edge-a", 9, []byte("stale"))); !errors.Is(err, impl.ErrStaleSequence) {
		t.Fatalf("sequence below the floor error = %v, want ErrStaleSequence", err)
	}
	accept(t, w, seal(t, w, "edge-a", 13, []byte("thirteen")))
	info, ok = w.Window("edge-a")
	if !ok || info.Floor != 6 || info.Ceiling != 13 || info.Tracked != 1 {
		t.Fatalf("window = %+v/%v, want floor 6 ceiling 13 with the single newest sequence", info, ok)
	}
}

func TestVerifyRejectsUnknownAndRetiredKey(t *testing.T) {
	w := impl.NewMACVerificationWindow(testWindowConfig())
	if _, err := w.VerifyMAC(impl.Message{KeyID: "edge-missing", Sequence: 1, Payload: []byte("x"), Tag: []byte("tag")}); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("unknown key error = %v, want ErrUnknownKey", err)
	}
	installKey(t, w, "edge-a", []byte("material-alpha"))
	if err := w.RetireKey("edge-a"); err != nil {
		t.Fatalf("RetireKey: %v", err)
	}
	if _, err := w.VerifyMAC(impl.Message{KeyID: "edge-a", Sequence: 1, Payload: []byte("x"), Tag: []byte("tag")}); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("retired key error = %v, want ErrUnknownKey", err)
	}
	if err := w.RetireKey("edge-missing"); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("retiring an unknown key error = %v, want ErrUnknownKey", err)
	}
}

func TestVerifyStaysWithinTrackedBudget(t *testing.T) {
	cfg := impl.WindowConfig{WindowSize: 4, MaxKeys: 2, MaxTracked: 6}
	w := impl.NewMACVerificationWindow(cfg)
	installKey(t, w, "edge-a", []byte("material-a"))
	for seq := uint64(1); seq <= 4; seq++ {
		accept(t, w, seal(t, w, "edge-a", seq, []byte("a")))
	}
	installKey(t, w, "edge-b", []byte("material-b"))
	for seq := uint64(1); seq <= 2; seq++ {
		accept(t, w, seal(t, w, "edge-b", seq, []byte("b")))
	}
	if _, err := w.VerifyMAC(seal(t, w, "edge-b", 3, []byte("b"))); !errors.Is(err, impl.ErrTrackedCapacity) {
		t.Fatalf("over-budget sequence error = %v, want ErrTrackedCapacity", err)
	}
	infoA, okA := w.Window("edge-a")
	infoB, okB := w.Window("edge-b")
	if !okA || infoA.Tracked != 4 || !okB || infoB.Tracked != 2 {
		t.Fatalf("windows = %+v/%v and %+v/%v, want four and two tracked sequences", infoA, okA, infoB, okB)
	}
	if stats := w.Stats(); stats.Tracked != 6 || stats.Accepted != 6 {
		t.Fatalf("stats = %+v, want six tracked sequences and six acceptances", stats)
	}
}

func TestVerifyComputesOneTagPerDecision(t *testing.T) {
	w := impl.NewMACVerificationWindow(testWindowConfig())
	installKey(t, w, "edge-a", []byte("material-alpha"))
	for seq := uint64(1); seq <= 5; seq++ {
		accept(t, w, seal(t, w, "edge-a", seq, []byte("ok")))
	}
	if stats := w.Stats(); stats.MACCalls != 5 {
		t.Fatalf("authentication computations = %d, want exactly 5 for five accepted messages", stats.MACCalls)
	}
	tampered := seal(t, w, "edge-a", 6, []byte("tampered"))
	tampered.Tag[0] ^= 0xff
	if _, err := w.VerifyMAC(tampered); !errors.Is(err, impl.ErrTagMismatch) {
		t.Fatalf("tampered tag error = %v, want ErrTagMismatch", err)
	}
	if stats := w.Stats(); stats.MACCalls != 6 {
		t.Fatalf("authentication computations = %d, want 6 after one tampered message", stats.MACCalls)
	}
	replay := seal(t, w, "edge-a", 1, []byte("ok"))
	if _, err := w.VerifyMAC(replay); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("replayed message error = %v, want ErrReplay", err)
	}
	stats := w.Stats()
	if stats.Accepted != 5 || stats.Rejected != 2 {
		t.Fatalf("stats = %+v, want five acceptances and two rejections", stats)
	}
	if stats.MACCalls < 6 || stats.MACCalls > 7 {
		t.Fatalf("authentication computations = %d, want at most one per decision", stats.MACCalls)
	}
}

func TestConcurrentVerifyDistinctSequences(t *testing.T) {
	w := impl.NewMACVerificationWindow(testWindowConfig())
	installKey(t, w, "edge-a", []byte("material-alpha"))
	messages := make([]impl.Message, 8)
	for i := range messages {
		messages[i] = seal(t, w, "edge-a", uint64(i+1), []byte(fmt.Sprintf("payload-%d", i+1)))
	}
	var wg sync.WaitGroup
	errs := make(chan error, len(messages))
	for i := range messages {
		wg.Add(1)
		go func(msg impl.Message) {
			defer wg.Done()
			verdict, err := w.VerifyMAC(msg)
			if err != nil {
				errs <- err
				return
			}
			if !verdict.Accepted {
				errs <- fmt.Errorf("message %d was not accepted", msg.Sequence)
			}
		}(messages[i])
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent VerifyMAC: %v", err)
	}
	stats := w.Stats()
	if stats.Accepted != 8 || stats.Rejected != 0 || stats.Tracked != 8 {
		t.Fatalf("stats = %+v, want eight accepted and eight tracked sequences", stats)
	}
}

func TestCheckpointContinuesFreshVerification(t *testing.T) {
	w := impl.NewMACVerificationWindow(testWindowConfig())
	installKey(t, w, "edge-a", []byte("material-alpha"))
	for seq := uint64(10); seq <= 12; seq++ {
		accept(t, w, seal(t, w, "edge-a", seq, []byte("checkpointed")))
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	restored := impl.NewMACVerificationWindow(testWindowConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if restored.Generation() <= w.Generation() {
		t.Fatalf("restored generation = %d, want more than %d", restored.Generation(), w.Generation())
	}
	stats := restored.Stats()
	if stats.ActiveKeys != 1 || stats.Restored != 1 {
		t.Fatalf("restored stats = %+v, want one active key and one restore", stats)
	}
	installKey(t, restored, "edge-b", []byte("material-beta"))
	verdict := accept(t, restored, seal(t, restored, "edge-b", 1, []byte("fresh")))
	if verdict.Generation != restored.Generation() || verdict.Floor != 0 || verdict.Ceiling != 1 {
		t.Fatalf("fresh verdict = %+v, want a fresh window at the restored generation", verdict)
	}
}

func TestMalformedMACCheckpointRejected(t *testing.T) {
	w := impl.NewMACVerificationWindow(testWindowConfig())
	installKey(t, w, "edge-a", []byte("material-alpha"))
	accept(t, w, seal(t, w, "edge-a", 1, []byte("payload")))
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if err := w.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil checkpoint error = %v, want ErrBadSnapshot", err)
	}
	if err := w.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("half checkpoint error = %v, want ErrBadSnapshot", err)
	}
	if err := w.Restore([]byte("{not-a-checkpoint")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("unreadable checkpoint error = %v, want ErrBadSnapshot", err)
	}
	info, ok := w.Window("edge-a")
	if !ok || info.Floor != 0 || info.Ceiling != 1 || info.Tracked != 1 {
		t.Fatalf("window after rejected restores = %+v/%v, want the original progress", info, ok)
	}
	if stats := w.Stats(); stats.Accepted != 1 || stats.Tracked != 1 {
		t.Fatalf("stats after rejected restores = %+v, want the original counters", stats)
	}
}
