package task

import (
	"encoding/json"
	"errors"
	"testing"

	impl "gsb/batch69-go-security-ssh-hostkey-rotation-ledger"
)

// 篡改冻结载荷的各种形态都必须被拒绝，且当前账本保持不变。
func TestLoadRejectsTamperedPayloads(t *testing.T) {
	l := impl.NewHostKeyRotationLedger(testRotationLimits())
	enrollTestHost(t, l, "h")
	offerTestKey(t, l, "h", "k1")
	offerTestKey(t, l, "h", "k2")
	openTestWindow(t, l, "h", "k2", 5)
	good, err := l.FreezeLedger()
	if err != nil {
		t.Fatal(err)
	}

	var base map[string]json.RawMessage
	if err := json.Unmarshal(good, &base); err != nil {
		t.Fatal(err)
	}
	tamper := func(mutate func(map[string]json.RawMessage)) []byte {
		clone := make(map[string]json.RawMessage, len(base))
		for k, v := range base {
			clone[k] = v
		}
		mutate(clone)
		data, err := json.Marshal(clone)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}

	cases := map[string][]byte{
		"zero-limits": tamper(func(m map[string]json.RawMessage) {
			m["Limits"] = json.RawMessage(`{"MaxHosts":0,"MaxKeysPerHost":6,"MaxOpenWindows":4,"MaxOverlap":30,"MaxComparePerVerify":8}`)
		}),
		"bad-host-state": tamper(func(m map[string]json.RawMessage) {
			m["Hosts"] = json.RawMessage(`[{"Host":"h","Generation":1,"Primary":"k1","Staged":0,"State":"zombie"}]`)
		}),
		"dangling-window-host": tamper(func(m map[string]json.RawMessage) {
			m["Windows"] = json.RawMessage(`[{"WindowID":"window-x","Host":"ghost","Candidate":"k2","FromGeneration":1,"ToGeneration":2,"State":"open","Remaining":5}]`)
		}),
		"window-generation-gap": tamper(func(m map[string]json.RawMessage) {
			m["Windows"] = json.RawMessage(`[{"WindowID":"window-1","Host":"h","Candidate":"k2","FromGeneration":1,"ToGeneration":9,"State":"open","Remaining":5}]`)
		}),
		"negative-remaining": tamper(func(m map[string]json.RawMessage) {
			m["Windows"] = json.RawMessage(`[{"WindowID":"window-1","Host":"h","Candidate":"k2","FromGeneration":1,"ToGeneration":2,"State":"open","Remaining":-1}]`)
		}),
		"overlap-over-cap": tamper(func(m map[string]json.RawMessage) {
			m["Windows"] = json.RawMessage(`[{"WindowID":"window-1","Host":"h","Candidate":"k2","FromGeneration":1,"ToGeneration":2,"State":"open","Remaining":999}]`)
		}),
		"duplicate-key": tamper(func(m map[string]json.RawMessage) {
			m["Keys"] = json.RawMessage(`[
				{"Host":"h","Fingerprint":"k1","Generation":1,"State":"primary"},
				{"Host":"h","Fingerprint":"k1","Generation":1,"State":"offered"}]`)
		}),
		"two-primaries-one-generation": tamper(func(m map[string]json.RawMessage) {
			m["Keys"] = json.RawMessage(`[
				{"Host":"h","Fingerprint":"k1","Generation":1,"State":"primary"},
				{"Host":"h","Fingerprint":"k2","Generation":1,"State":"primary"}]`)
		}),
		"pin-to-unknown-key": tamper(func(m map[string]json.RawMessage) {
			m["Pins"] = json.RawMessage(`[{"Client":"c","Host":"h","Fingerprint":"ghost","Generation":1}]`)
		}),
	}
	for name, payload := range cases {
		t.Run(name, func(t *testing.T) {
			if err := l.LoadLedger(payload); !errors.Is(err, impl.ErrBadLedger) {
				t.Fatalf("LoadLedger error = %v, want ErrBadLedger", err)
			}
		})
	}

	// 全部拒绝后账本保持原样。
	host, ok := l.HostOf("h")
	if !ok || host.Generation != 1 || host.Primary != "k1" || host.Staged != 1 {
		t.Fatalf("host after tampered loads = %+v/%v, want untouched state", host, ok)
	}
	if count := l.WindowCount(); count != 1 {
		t.Fatalf("WindowCount = %d, want 1 (untouched)", count)
	}
}

// 已退休主机即使冻结载荷里被改回 enrolled 也无法通过自洽校验，正常载入不复活。
func TestLoadDoesNotReviveRetiredOrRollBackGeneration(t *testing.T) {
	l := impl.NewHostKeyRotationLedger(testRotationLimits())
	enrollTestHost(t, l, "h")
	offerTestKey(t, l, "h", "k1")
	offerTestKey(t, l, "h", "k2")
	window := openTestWindow(t, l, "h", "k2", 5)
	if _, err := l.SealWindow(window.WindowID); err != nil {
		t.Fatal(err)
	}
	if _, err := l.RetireHost("h"); err != nil {
		t.Fatal(err)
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
	if host.State != impl.HostRetired || host.Generation != 2 || host.Primary != "k2" {
		t.Fatalf("loaded host = %+v, want retired at generation 2 with k2", host)
	}

	// 篡改：试图把退休主机回滚为 enrolled/一代，必须被拒。
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	raw["Hosts"] = json.RawMessage(`[{"Host":"h","Generation":1,"Primary":"k1","Staged":0,"State":"enrolled"}]`)
	rolled, _ := json.Marshal(raw)
	if err := loaded.LoadLedger(rolled); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("rollback load error = %v, want ErrBadLedger", err)
	}
	host, _ = loaded.HostOf("h")
	if host.State != impl.HostRetired || host.Generation != 2 {
		t.Fatalf("host after rejected rollback = %+v, want retired gen 2 untouched", host)
	}
}
