package task

import (
	"testing"
	"time"
)

// encodeCacheProbe builds one valid single-entry ECHConfigList using the same
// wire layout as ParseECHConfigList.
func encodeCacheProbe(name string, configID uint8, version uint16) []byte {
	key := []byte("probe-key-" + name)
	body := []byte{configID, byte(len(name)), byte(len(name))}
	body = append(body, name...)
	body = append(body, byte(len(key)>>8), byte(len(key)))
	body = append(body, key...)
	body = append(body, 1)
	body = append(body, 0x13, 0x01)

	entry := []byte{byte(version >> 8), byte(version)}
	entry = append(entry, byte(len(body)>>8), byte(len(body)))
	entry = append(entry, body...)

	list := []byte{byte(len(entry) >> 8), byte(len(entry))}
	return append(list, entry...)
}

func TestDecisionCacheScopedToGeneration(t *testing.T) {
	gate, err := NewTLSECHRetryConfigGate(TLSECHConfig{
		MaxConfigEntries: 4,
		MaxRetryEntries:  4,
		MaxPublicNameLen: 64,
		MaxRetryLifetime: time.Minute,
	})
	if err != nil {
		t.Fatalf("NewTLSECHRetryConfigGate failed: %v", err)
	}
	gate.SetNow(time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC))

	if err := gate.InstallConfigList(1, encodeCacheProbe("cache.example.net", 1, 0xfe0d)); err != nil {
		t.Fatalf("install gen1 failed: %v", err)
	}
	if _, err := gate.Select("cache.example.net", []uint16{0xfe0d}); err != nil {
		t.Fatalf("first select failed: %v", err)
	}
	if len(gate.decisions) != 1 {
		t.Fatalf("decision cache len after first select = %d, want 1", len(gate.decisions))
	}
	if _, err := gate.Select("cache.example.net", []uint16{0xfe0d}); err != nil {
		t.Fatalf("cached select failed: %v", err)
	}
	if len(gate.decisions) != 1 {
		t.Fatalf("cache hit must not grow the cache, len=%d want 1", len(gate.decisions))
	}

	if err := gate.InstallConfigList(2, encodeCacheProbe("rotated.example.net", 2, 0xfe0d)); err != nil {
		t.Fatalf("rotation install failed: %v", err)
	}
	if len(gate.decisions) != 0 {
		t.Fatalf("decision cache survived rotation: len=%d, want 0", len(gate.decisions))
	}
	if _, err := gate.Select("rotated.example.net", []uint16{0xfe0d}); err != nil {
		t.Fatalf("select after rotation failed: %v", err)
	}
	if len(gate.decisions) != 1 {
		t.Fatalf("cache after post-rotation select len=%d, want 1", len(gate.decisions))
	}

	snapshot, err := gate.Snapshot()
	if err != nil {
		t.Fatalf("snapshot failed: %v", err)
	}
	if err := gate.Restore(snapshot); err != nil {
		t.Fatalf("restore failed: %v", err)
	}
	if len(gate.decisions) != 0 {
		t.Fatalf("decision cache survived restore: len=%d, want 0", len(gate.decisions))
	}
}
