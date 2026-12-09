package task

import (
	"errors"
	"testing"
)

// White-box invariants that the black-box suite cannot observe: root
// generations are append-only, epochs are contiguous and strictly increasing,
// every rotation mints an independent secret, and a token forged for the
// active new epoch with an old generation key is rejected by the chain check.
func TestMac74373WhiteboxGenerationHistoryAndKeySeparation(t *testing.T) {
	// Two rotations build a three-generation append-only history.
	history := NewMacaroonCaveatAttenuation(MacaroonConfig{
		MaxCaveats: 4, MaxDischargeDepth: 2, TokenTTLSec: 1000, RevocationLimit: 4096,
	})
	if _, err := history.RegisterRoot("issuer-1", "root-secret"); err != nil {
		t.Fatalf("RegisterRoot: %v", err)
	}
	if _, err := history.RotateRoot("issuer-1"); err != nil {
		t.Fatalf("rotate 1: %v", err)
	}
	if _, err := history.RotateRoot("issuer-1"); err != nil {
		t.Fatalf("rotate 2: %v", err)
	}
	generations := history.roots["issuer-1"]
	if len(generations) != 3 {
		t.Fatalf("generations = %d, want 3 (append-only history)", len(generations))
	}
	for index, generation := range generations {
		if generation.key.Epoch != index+1 {
			t.Fatalf("generation %d epoch = %d, want %d", index, generation.key.Epoch, index+1)
		}
		if generation.key.Issuer != "issuer-1" {
			t.Fatalf("generation %d issuer = %q", index, generation.key.Issuer)
		}
	}
	if generations[0].key.Active || generations[1].key.Active || !generations[2].key.Active {
		t.Fatalf("active flags = [%v %v %v], want [false false true]",
			generations[0].key.Active, generations[1].key.Active, generations[2].key.Active)
	}
	if generations[0].secret == generations[1].secret || generations[1].secret == generations[2].secret ||
		generations[0].secret == generations[2].secret {
		t.Fatal("rotated generations must use independent root secrets")
	}

	// One rotation: epoch 2 is active with a fresh key. A token claiming
	// epoch 2 but chained with the epoch-1 secret must fail the chain check.
	service := NewMacaroonCaveatAttenuation(MacaroonConfig{
		MaxCaveats: 4, MaxDischargeDepth: 2, TokenTTLSec: 1000, RevocationLimit: 4096,
	})
	if _, err := service.RegisterRoot("issuer-1", "root-secret"); err != nil {
		t.Fatalf("RegisterRoot: %v", err)
	}
	firstSecret := service.roots["issuer-1"][0].secret
	root2, err := service.RotateRoot("issuer-1")
	if err != nil || root2.Epoch != 2 || !root2.Active {
		t.Fatalf("rotation = %+v, %v", root2, err)
	}
	forged := CapabilityToken{
		ID:        "forge-id",
		Issuer:    "issuer-1",
		Epoch:     2,
		Subject:   "alice",
		Caveats:   []string{"role=admin"},
		IssuedAt:  1000,
		ExpiresAt: 2000,
	}
	forged.Signature = chainSignature(firstSecret, forged)
	if err := service.Verify(forged, map[string]string{"role": "admin"}, 1000); !errors.Is(err, ErrSignatureMismatch) {
		t.Fatalf("old-key forged active-epoch token err = %v, want ErrSignatureMismatch", err)
	}

	// A token for a retired epoch is rejected as inactive even if its chain
	// was valid for that generation.
	retired := CapabilityToken{
		ID: "retired", Issuer: "issuer-1", Epoch: 1, Subject: "alice",
		Caveats: []string{}, IssuedAt: 1000, ExpiresAt: 2000,
	}
	retired.Signature = chainSignature(firstSecret, retired)
	if err := service.Verify(retired, nil, 1000); !errors.Is(err, ErrRootInactive) {
		t.Fatalf("valid-chain retired epoch err = %v, want ErrRootInactive", err)
	}

	ghostEpoch := CapabilityToken{
		ID: "ghost", Issuer: "issuer-1", Epoch: 99, Subject: "alice",
		Signature: "00", IssuedAt: 1, ExpiresAt: 2,
	}
	if err := service.Verify(ghostEpoch, nil, 1); !errors.Is(err, ErrRootInactive) {
		t.Fatalf("unknown epoch err = %v, want ErrRootInactive", err)
	}

	// Restore must rebuild the full generation history including secrets.
	data, err := history.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	restored := NewMacaroonCaveatAttenuation(history.cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	restoredGenerations := restored.roots["issuer-1"]
	if len(restoredGenerations) != 3 {
		t.Fatalf("restored generations = %d, want 3", len(restoredGenerations))
	}
	for index, generation := range restoredGenerations {
		if generation.key.Epoch != index+1 || generation.secret != generations[index].secret ||
			generation.key.Active != generations[index].key.Active {
			t.Fatalf("restored generation %d mismatch: %+v vs %+v", index, generation.key, generations[index].key)
		}
	}
}

// The canonical framing must be collision-free for the discharge binding even
// when fields contain length-like or separator bytes.
func TestMac74373WhiteboxFramingCollisionFree(t *testing.T) {
	pairs := [][2]string{
		{"a", "b\x00alice"},
		{"a\x00b", "alice"},
		{"a", "b"},
		{"a\x00", "alice"},
		{"a", "\x00alice"},
		{"", "x"},
	}
	seen := make(map[string]bool)
	for i, pair := range pairs {
		mac := dischargeMAC("root-secret", "issuer-1", pair[0], pair[1], 1)
		if seen[mac] {
			t.Fatalf("framing collision between pair %d (%q,%q) and an earlier pair", i, pair[0], pair[1])
		}
		seen[mac] = true
	}
}
