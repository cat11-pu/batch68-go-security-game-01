package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-module-signature-gate"
)

func testGateConfig() impl.GateConfig {
	return impl.GateConfig{
		MaxSigners:          4,
		MaxModules:          8,
		MaxModulesPerSigner: 4,
		MaxComparisons:      8,
	}
}

func newTestGate(t *testing.T) *impl.ModuleSignatureGate {
	t.Helper()
	return impl.NewModuleSignatureGate(testGateConfig())
}

func addTestSigner(t *testing.T, g *impl.ModuleSignatureGate, name string) impl.Signer {
	t.Helper()
	signer, err := g.AddSigner(name)
	if err != nil {
		t.Fatalf("AddSigner(%q) failed: %v", name, err)
	}
	return signer
}

func submitTestModule(t *testing.T, g *impl.ModuleSignatureGate, name, version, signer, digest string) impl.Module {
	t.Helper()
	module, err := g.Submit(name, version, signer, digest)
	if err != nil {
		t.Fatalf("Submit(%q) failed: %v", name, err)
	}
	return module
}

func TestConfigureReplacesGateBounds(t *testing.T) {
	g := newTestGate(t)
	next := impl.GateConfig{
		MaxSigners:          8,
		MaxModules:          16,
		MaxModulesPerSigner: 6,
		MaxComparisons:      4,
	}
	if err := g.Configure(next); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}
	if got := g.Config(); got != next {
		t.Fatalf("Config() = %+v, want %+v", got, next)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	g := newTestGate(t)
	cases := []impl.GateConfig{
		{MaxSigners: 0, MaxModules: 4, MaxModulesPerSigner: 2, MaxComparisons: 4},
		{MaxSigners: 4, MaxModules: 0, MaxModulesPerSigner: 2, MaxComparisons: 4},
		{MaxSigners: 4, MaxModules: 4, MaxModulesPerSigner: 0, MaxComparisons: 4},
		{MaxSigners: 4, MaxModules: 4, MaxModulesPerSigner: 2, MaxComparisons: 0},
	}
	for i, cfg := range cases {
		if err := g.Configure(cfg); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: Configure(%+v) error = %v, want ErrInvalidArgument", i, cfg, err)
		}
	}
	if got := g.Config(); got != testGateConfig() {
		t.Fatalf("Config() = %+v, want the original bounds", got)
	}
}

func TestFreshGateStartsEmpty(t *testing.T) {
	g := newTestGate(t)
	if seq := g.Sequence(); seq != 1 {
		t.Fatalf("Sequence() = %d, want 1", seq)
	}
	if n := g.Signers(); n != 0 {
		t.Fatalf("Signers() = %d, want 0", n)
	}
	if n := g.Modules(); n != 0 {
		t.Fatalf("Modules() = %d, want 0", n)
	}
	if n := g.LoadedModules(); n != 0 {
		t.Fatalf("LoadedModules() = %d, want 0", n)
	}
	stats := g.Stats()
	if stats.Signers != 0 || stats.Modules != 0 || stats.Submitted != 0 || stats.Loads != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
	if _, ok := g.Signer("signer-missing"); ok {
		t.Fatalf("Signer of a missing id reported ok")
	}
	if _, ok := g.Module("module-missing"); ok {
		t.Fatalf("Module of a missing id reported ok")
	}
	if g.DigestBlocked("sha256:any") {
		t.Fatalf("DigestBlocked = true for an empty blocklist")
	}
}

func TestAddSignerRecordsGeneration(t *testing.T) {
	g := newTestGate(t)
	signer := addTestSigner(t, g, "kbuild")
	if signer.Name != "kbuild" || signer.KVNO != 1 || signer.State != impl.SignerActive || signer.Modules != 0 {
		t.Fatalf("signer = %+v, want kbuild at generation 1", signer)
	}
	stored, ok := g.Signer("kbuild")
	if !ok || stored.KVNO != 1 || stored.State != impl.SignerActive {
		t.Fatalf("Signer(kbuild) = %+v/%v, want the registered signer", stored, ok)
	}
	if kvno, ok := g.SignerKey("kbuild"); !ok || kvno != 1 {
		t.Fatalf("SignerKey(kbuild) = %d/%v, want 1/true", kvno, ok)
	}
	if stats := g.Stats(); stats.Signers != 1 {
		t.Fatalf("Stats() = %+v, want one signer", stats)
	}
	if _, err := g.AddSigner("kbuild"); !errors.Is(err, impl.ErrSignerExists) {
		t.Fatalf("duplicate signer error = %v, want ErrSignerExists", err)
	}
	if _, err := g.AddSigner(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty signer error = %v, want ErrInvalidArgument", err)
	}
}

func TestSubmitVerifiesModule(t *testing.T) {
	g := newTestGate(t)
	addTestSigner(t, g, "kbuild")
	module := submitTestModule(t, g, "nvme", "1.0", "kbuild", "sha256:aaa")
	if module.Name != "nvme" || module.Version != "1.0" || module.Signer != "kbuild" || module.SignerGeneration != 1 || module.State != impl.ModuleVerified || module.Sequence != 1 || module.Loads != 0 {
		t.Fatalf("module = %+v, want nvme verified at generation 1", module)
	}
	stored, ok := g.Module("nvme")
	if !ok || stored.Digest != "sha256:aaa" || stored.State != impl.ModuleVerified {
		t.Fatalf("Module(nvme) = %+v/%v, want the submitted module", stored, ok)
	}
	if modules := g.ModulesOf("kbuild"); len(modules) != 1 || modules[0].Name != "nvme" {
		t.Fatalf("ModulesOf(kbuild) = %+v, want nvme", modules)
	}
	if n := g.Modules(); n != 1 {
		t.Fatalf("Modules() = %d, want 1", n)
	}
	if stats := g.Stats(); stats.Submitted != 1 || stats.Modules != 1 {
		t.Fatalf("Stats() = %+v, want one submitted module", stats)
	}
	if _, err := g.Submit("nvme", "2.0", "kbuild", "sha256:bbb"); !errors.Is(err, impl.ErrModuleExists) {
		t.Fatalf("duplicate module error = %v, want ErrModuleExists", err)
	}
	if _, err := g.Submit("other", "1.0", "kbuild", ""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty digest error = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Submit("other", "1.0", "missing", "sha256:ccc"); !errors.Is(err, impl.ErrSignerNotFound) {
		t.Fatalf("unknown signer error = %v, want ErrSignerNotFound", err)
	}
}

func TestLoadAndUnloadModule(t *testing.T) {
	g := newTestGate(t)
	addTestSigner(t, g, "kbuild")
	submitTestModule(t, g, "nvme", "1.0", "kbuild", "sha256:aaa")
	loaded, err := g.Load("nvme")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if loaded.State != impl.ModuleLoaded || loaded.Loads != 1 {
		t.Fatalf("loaded module = %+v, want loaded with one load", loaded)
	}
	if n := g.LoadedModules(); n != 1 {
		t.Fatalf("LoadedModules() = %d, want 1", n)
	}
	if _, err := g.Load("nvme"); !errors.Is(err, impl.ErrModuleLoaded) {
		t.Fatalf("second load error = %v, want ErrModuleLoaded", err)
	}
	unloaded, err := g.Unload("nvme")
	if err != nil {
		t.Fatalf("Unload failed: %v", err)
	}
	if unloaded.State != impl.ModuleVerified {
		t.Fatalf("unloaded module = %+v, want verified", unloaded)
	}
	if n := g.LoadedModules(); n != 0 {
		t.Fatalf("LoadedModules() = %d, want 0", n)
	}
	if _, err := g.Load("nvme"); err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if stats := g.Stats(); stats.Loads != 2 || stats.Unloads != 1 {
		t.Fatalf("Stats() = %+v, want two loads and one unload", stats)
	}
}

func TestBlockDigestRejectsModule(t *testing.T) {
	g := newTestGate(t)
	addTestSigner(t, g, "kbuild")
	submitTestModule(t, g, "bad", "1.0", "kbuild", "sha256:bad")
	if err := g.BlockDigest("sha256:bad"); err != nil {
		t.Fatalf("BlockDigest failed: %v", err)
	}
	if !g.DigestBlocked("sha256:bad") {
		t.Fatalf("DigestBlocked = false, want true")
	}
	if _, err := g.Submit("other", "1.0", "kbuild", "sha256:bad"); !errors.Is(err, impl.ErrDigestBlocked) {
		t.Fatalf("submit of a blocked digest error = %v, want ErrDigestBlocked", err)
	}
	if _, err := g.Load("bad"); !errors.Is(err, impl.ErrDigestBlocked) {
		t.Fatalf("load of a blocked digest error = %v, want ErrDigestBlocked", err)
	}
	if err := g.UnblockDigest("sha256:bad"); err != nil {
		t.Fatalf("UnblockDigest failed: %v", err)
	}
	if g.DigestBlocked("sha256:bad") {
		t.Fatalf("DigestBlocked = true after unblock")
	}
	if _, err := g.Load("bad"); err != nil {
		t.Fatalf("load after unblock failed: %v", err)
	}
	if err := g.BlockDigest(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty digest error = %v, want ErrInvalidArgument", err)
	}
	if stats := g.Stats(); stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two rejections", stats)
	}
}

func TestBlockedModuleRejectsLoad(t *testing.T) {
	g := newTestGate(t)
	addTestSigner(t, g, "kbuild")
	submitTestModule(t, g, "nvme", "1.0", "kbuild", "sha256:aaa")
	blocked, err := g.Block("nvme")
	if err != nil {
		t.Fatalf("Block failed: %v", err)
	}
	if blocked.State != impl.ModuleBlocked {
		t.Fatalf("blocked module = %+v, want blocked", blocked)
	}
	if _, err := g.Load("nvme"); !errors.Is(err, impl.ErrModuleBlocked) {
		t.Fatalf("load of blocked module error = %v, want ErrModuleBlocked", err)
	}
	if _, err := g.Block("nvme"); !errors.Is(err, impl.ErrModuleBlocked) {
		t.Fatalf("second block error = %v, want ErrModuleBlocked", err)
	}
	if _, err := g.Unload("nvme"); !errors.Is(err, impl.ErrModuleNotLoaded) {
		t.Fatalf("unload of blocked module error = %v, want ErrModuleNotLoaded", err)
	}
	submitTestModule(t, g, "ext4", "1.0", "kbuild", "sha256:bbb")
	if _, err := g.Load("ext4"); err != nil {
		t.Fatalf("Load(ext4) failed: %v", err)
	}
	if _, err := g.Block("ext4"); !errors.Is(err, impl.ErrModuleLoaded) {
		t.Fatalf("block of a loaded module error = %v, want ErrModuleLoaded", err)
	}
	if err := g.Purge("nvme"); err != nil {
		t.Fatalf("Purge of a blocked module failed: %v", err)
	}
	if _, ok := g.Module("nvme"); ok {
		t.Fatalf("blocked module still present after purge")
	}
	if stats := g.Stats(); stats.Blocked != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want one blocked module and three rejections", stats)
	}
}

func TestRotateSignerInvalidatesModules(t *testing.T) {
	g := newTestGate(t)
	addTestSigner(t, g, "kbuild")
	submitTestModule(t, g, "nvme", "1.0", "kbuild", "sha256:aaa")
	submitTestModule(t, g, "ext4", "1.0", "kbuild", "sha256:bbb")
	if _, err := g.Load("nvme"); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if _, _, err := g.RotateSigner("kbuild"); !errors.Is(err, impl.ErrSignerInUse) {
		t.Fatalf("rotation with a loaded module error = %v, want ErrSignerInUse", err)
	}
	if _, err := g.Unload("nvme"); err != nil {
		t.Fatalf("Unload failed: %v", err)
	}
	signer, stale, err := g.RotateSigner("kbuild")
	if err != nil {
		t.Fatalf("RotateSigner failed: %v", err)
	}
	if signer.KVNO != 2 || stale != 2 || signer.State != impl.SignerActive {
		t.Fatalf("signer after rotation = %+v stale=%d, want generation 2 with two stale modules", signer, stale)
	}
	for _, name := range []string{"nvme", "ext4"} {
		stored, ok := g.Module(name)
		if !ok || stored.State != impl.ModuleStale {
			t.Fatalf("module %s = %+v/%v, want stale", name, stored, ok)
		}
	}
	if _, err := g.Load("nvme"); !errors.Is(err, impl.ErrModuleStale) {
		t.Fatalf("load of stale module error = %v, want ErrModuleStale", err)
	}
	fresh := submitTestModule(t, g, "xfs", "2.0", "kbuild", "sha256:ccc")
	if fresh.SignerGeneration != 2 || fresh.Sequence != 3 {
		t.Fatalf("fresh module = %+v, want generation 2 at sequence 3", fresh)
	}
	if _, err := g.Load("xfs"); err != nil {
		t.Fatalf("load of a fresh module failed: %v", err)
	}
	for _, name := range []string{"nvme", "ext4"} {
		if err := g.Purge(name); err != nil {
			t.Fatalf("Purge(%s) failed: %v", name, err)
		}
	}
	if _, _, err := g.RotateSigner("missing"); !errors.Is(err, impl.ErrSignerNotFound) {
		t.Fatalf("unknown signer rotation error = %v, want ErrSignerNotFound", err)
	}
	if stats := g.Stats(); stats.Stale != 2 || stats.Loaded != 1 {
		t.Fatalf("Stats() = %+v, want two stale modules and one loaded", stats)
	}
}

func TestRevokeSignerRejectsNewModules(t *testing.T) {
	g := newTestGate(t)
	addTestSigner(t, g, "kbuild")
	submitTestModule(t, g, "nvme", "1.0", "kbuild", "sha256:aaa")
	stale, err := g.RevokeSigner("kbuild")
	if err != nil {
		t.Fatalf("RevokeSigner failed: %v", err)
	}
	if stale != 1 {
		t.Fatalf("RevokeSigner count = %d, want 1", stale)
	}
	signer, ok := g.Signer("kbuild")
	if !ok || signer.State != impl.SignerRevoked {
		t.Fatalf("Signer(kbuild) = %+v/%v, want revoked", signer, ok)
	}
	if stored, ok := g.Module("nvme"); !ok || stored.State != impl.ModuleStale {
		t.Fatalf("module = %+v/%v, want stale", stored, ok)
	}
	if _, err := g.Submit("ext4", "1.0", "kbuild", "sha256:bbb"); !errors.Is(err, impl.ErrSignerRevoked) {
		t.Fatalf("submit under a revoked signer error = %v, want ErrSignerRevoked", err)
	}
	if _, err := g.Load("nvme"); !errors.Is(err, impl.ErrModuleStale) {
		t.Fatalf("load of a stale module error = %v, want ErrModuleStale", err)
	}
	if _, _, err := g.RotateSigner("kbuild"); !errors.Is(err, impl.ErrSignerRevoked) {
		t.Fatalf("rotation of a revoked signer error = %v, want ErrSignerRevoked", err)
	}
	if _, err := g.RevokeSigner("missing"); !errors.Is(err, impl.ErrSignerNotFound) {
		t.Fatalf("unknown signer revocation error = %v, want ErrSignerNotFound", err)
	}
	if stats := g.Stats(); stats.RevokedSigners != 1 || stats.Stale != 1 {
		t.Fatalf("Stats() = %+v, want one revoked signer and one stale module", stats)
	}
}

func TestModuleCapacityEnforcedAndReleased(t *testing.T) {
	cfg := testGateConfig()
	cfg.MaxModules = 2
	g := impl.NewModuleSignatureGate(cfg)
	addTestSigner(t, g, "kbuild")
	addTestSigner(t, g, "vendor")
	submitTestModule(t, g, "m1", "1.0", "kbuild", "sha256:a1")
	submitTestModule(t, g, "m2", "1.0", "vendor", "sha256:a2")
	if _, err := g.Submit("m3", "1.0", "kbuild", "sha256:a3"); !errors.Is(err, impl.ErrModuleCap) {
		t.Fatalf("over module capacity error = %v, want ErrModuleCap", err)
	}
	if n := g.Modules(); n != 2 {
		t.Fatalf("Modules() = %d, want 2", n)
	}
	if err := g.Purge("m1"); err != nil {
		t.Fatalf("Purge failed: %v", err)
	}
	submitTestModule(t, g, "m3", "1.0", "kbuild", "sha256:a3")
	if n := g.Modules(); n != 2 {
		t.Fatalf("Modules() = %d, want 2 after release", n)
	}
	if stats := g.Stats(); stats.Submitted != 3 || stats.Modules != 2 {
		t.Fatalf("Stats() = %+v, want three submissions and two records", stats)
	}
}

func TestSignerModuleCapacityEnforcedAndReleased(t *testing.T) {
	cfg := testGateConfig()
	cfg.MaxModulesPerSigner = 2
	g := impl.NewModuleSignatureGate(cfg)
	addTestSigner(t, g, "kbuild")
	addTestSigner(t, g, "vendor")
	submitTestModule(t, g, "m1", "1.0", "kbuild", "sha256:a1")
	submitTestModule(t, g, "m2", "1.0", "kbuild", "sha256:a2")
	if _, err := g.Submit("m3", "1.0", "kbuild", "sha256:a3"); !errors.Is(err, impl.ErrSignerModuleCap) {
		t.Fatalf("over signer capacity error = %v, want ErrSignerModuleCap", err)
	}
	if modules := g.ModulesOf("kbuild"); len(modules) != 2 {
		t.Fatalf("ModulesOf(kbuild) = %+v, want two modules", modules)
	}
	if err := g.Purge("m1"); err != nil {
		t.Fatalf("Purge failed: %v", err)
	}
	submitTestModule(t, g, "m3", "1.0", "kbuild", "sha256:a3")
	modules := g.ModulesOf("kbuild")
	if len(modules) != 2 || modules[0].Name != "m2" || modules[1].Name != "m3" {
		t.Fatalf("ModulesOf(kbuild) = %+v, want m2 and m3 in submission order", modules)
	}
	if n := g.Modules(); n != 2 {
		t.Fatalf("Modules() = %d, want 2", n)
	}
}

func TestSnapshotCarriesSignersAndModules(t *testing.T) {
	g := newTestGate(t)
	addTestSigner(t, g, "kbuild")
	addTestSigner(t, g, "vendor")
	submitTestModule(t, g, "m1", "1.0", "kbuild", "sha256:a1")
	submitTestModule(t, g, "m2", "1.0", "kbuild", "sha256:a2")
	submitTestModule(t, g, "m3", "1.0", "vendor", "sha256:a3")
	if _, err := g.Load("m2"); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if err := g.BlockDigest("sha256:blocked"); err != nil {
		t.Fatalf("BlockDigest failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewModuleSignatureGate(impl.GateConfig{
		MaxSigners:          8,
		MaxModules:          32,
		MaxModulesPerSigner: 8,
		MaxComparisons:      8,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Config(); got != testGateConfig() {
		t.Fatalf("restored config = %+v, want the saved bounds", got)
	}
	signer, ok := restored.Signer("kbuild")
	if !ok || signer.KVNO != 1 || signer.Modules != 2 {
		t.Fatalf("restored signer = %+v/%v, want generation 1 with two modules", signer, ok)
	}
	modules := restored.ModulesOf("kbuild")
	if len(modules) != 2 || modules[0].Name != "m1" || modules[1].Name != "m2" {
		t.Fatalf("restored modules = %+v, want m1 and m2", modules)
	}
	loaded, ok := restored.Module("m2")
	if !ok || loaded.State != impl.ModuleLoaded || loaded.Loads != 1 || loaded.Sequence != 2 {
		t.Fatalf("restored m2 = %+v/%v, want loaded", loaded, ok)
	}
	if !restored.DigestBlocked("sha256:blocked") {
		t.Fatalf("blocklist lost after restore")
	}
	if _, err := restored.Load("m1"); err != nil {
		t.Fatalf("load after restore failed: %v", err)
	}
	if _, _, err := restored.RotateSigner("kbuild"); !errors.Is(err, impl.ErrSignerInUse) {
		t.Fatalf("rotation with loaded modules error = %v, want ErrSignerInUse", err)
	}
	if _, err := restored.Unload("m1"); err != nil {
		t.Fatalf("Unload(m1) failed: %v", err)
	}
	if _, err := restored.Unload("m2"); err != nil {
		t.Fatalf("Unload(m2) failed: %v", err)
	}
	rotated, stale, err := restored.RotateSigner("kbuild")
	if err != nil {
		t.Fatalf("RotateSigner after restore failed: %v", err)
	}
	if rotated.KVNO != 2 || stale != 2 {
		t.Fatalf("rotation = %+v stale=%d, want generation 2 with two stale modules", rotated, stale)
	}
	if vendorModule, ok := restored.Module("m3"); !ok || vendorModule.State != impl.ModuleVerified {
		t.Fatalf("vendor module = %+v/%v, want verified and unaffected", vendorModule, ok)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newTestGate(t)
	addTestSigner(t, g, "kbuild")
	submitTestModule(t, g, "nvme", "1.0", "kbuild", "sha256:aaa")
	if _, err := g.Load("nvme"); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("truncated snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("{not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage snapshot error = %v, want ErrBadSnapshot", err)
	}
	stored, ok := g.Module("nvme")
	if !ok || stored.State != impl.ModuleLoaded || stored.SignerGeneration != 1 {
		t.Fatalf("module after rejected restores = %+v/%v, want it untouched", stored, ok)
	}
	if n := g.LoadedModules(); n != 1 {
		t.Fatalf("LoadedModules() = %d, want 1", n)
	}
	if _, err := g.Unload("nvme"); err != nil {
		t.Fatalf("Unload after rejected restores failed: %v", err)
	}
	if stats := g.Stats(); stats.Loads != 1 || stats.Stale != 0 {
		t.Fatalf("Stats() = %+v, want the untouched counters", stats)
	}
}

func TestConcurrentLoadsForDistinctModules(t *testing.T) {
	cfg := testGateConfig()
	cfg.MaxModules = 16
	cfg.MaxModulesPerSigner = 8
	g := impl.NewModuleSignatureGate(cfg)
	addTestSigner(t, g, "kbuild")
	const workers = 8
	for i := 0; i < workers; i++ {
		submitTestModule(t, g, fmt.Sprintf("mod-%02d", i), "1.0", "kbuild", fmt.Sprintf("sha256:%02d", i))
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = g.Load(fmt.Sprintf("mod-%02d", i))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("load %d failed: %v", i, err)
		}
	}
	for i := 0; i < workers; i++ {
		stored, ok := g.Module(fmt.Sprintf("mod-%02d", i))
		if !ok || stored.State != impl.ModuleLoaded || stored.Loads != 1 {
			t.Fatalf("module %d = %+v/%v, want one load", i, stored, ok)
		}
	}
	if n := g.LoadedModules(); n != workers {
		t.Fatalf("LoadedModules() = %d, want %d", n, workers)
	}
	if stats := g.Stats(); stats.Loads != workers || stats.Loaded != workers {
		t.Fatalf("Stats() = %+v, want %d loads", stats, workers)
	}
}
