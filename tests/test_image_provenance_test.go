package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-image-provenance"
)

func proofTestConfig(maxProofs, maxPerImage, maxChainDepth int, retainGenerations uint64, compactBatch int) impl.Config {
	return impl.Config{
		MaxProofs:         maxProofs,
		MaxPerImage:       maxPerImage,
		MaxChainDepth:     maxChainDepth,
		RetainGenerations: retainGenerations,
		CompactBatch:      compactBatch,
	}
}

func mustRegisterImage(t *testing.T, ledger *impl.ImageProvenanceLedger, digest string) impl.ImageStamp {
	t.Helper()
	stamp, err := ledger.RegisterImage(impl.ImageRef{Digest: digest, Repository: "repo/" + digest, Tag: "v1"})
	if err != nil {
		t.Fatalf("RegisterImage(%q) failed: %v", digest, err)
	}
	return stamp
}

func proofSpec(id, imageDigest, parentID, builder, source string) impl.ProofSpec {
	return impl.ProofSpec{
		ID:             id,
		ImageDigest:    imageDigest,
		ParentID:       parentID,
		Builder:        builder,
		Source:         source,
		MaterialDigest: "sha256:material-" + id,
		Statement:      "built from " + source,
	}
}

func mustAttachProof(t *testing.T, ledger *impl.ImageProvenanceLedger, id, imageDigest, parentID, builder, source string) impl.ProofView {
	t.Helper()
	view, err := ledger.AttachProof(proofSpec(id, imageDigest, parentID, builder, source))
	if err != nil {
		t.Fatalf("AttachProof(%q) failed: %v", id, err)
	}
	return view
}

func mustVerifyProof(t *testing.T, ledger *impl.ImageProvenanceLedger, id string, expectedVersion uint64) impl.ProofView {
	t.Helper()
	view, err := ledger.VerifyProof(id, expectedVersion)
	if err != nil {
		t.Fatalf("VerifyProof(%q, %d) failed: %v", id, expectedVersion, err)
	}
	return view
}

func proofIDs(views []impl.ProofView) []string {
	ids := make([]string, 0, len(views))
	for _, view := range views {
		ids = append(ids, view.ID)
	}
	return ids
}

func TestConstructorNormalizesZeroConfig(t *testing.T) {
	ledger := impl.NewImageProvenanceLedger(impl.Config{})
	want := impl.Config{
		MaxProofs:         200000,
		MaxPerImage:       4096,
		MaxChainDepth:     64,
		RetainGenerations: 2,
		CompactBatch:      1024,
	}
	if got := ledger.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := ledger.Capacity(); got != impl.DefaultMaxProofs {
		t.Fatalf("Capacity() = %d, want %d", got, impl.DefaultMaxProofs)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1 for a fresh ledger", got)
	}
	if err := ledger.Configure(proofTestConfig(32, 8, 8, 2, 4)); err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
}

func TestConfigureRejectsMalformedBounds(t *testing.T) {
	ledger := impl.NewImageProvenanceLedger(proofTestConfig(32, 8, 8, 2, 4))
	cases := []impl.Config{
		proofTestConfig(0, 8, 8, 2, 4),
		proofTestConfig(32, 0, 8, 2, 4),
		proofTestConfig(32, 8, 0, 2, 4),
		proofTestConfig(32, 8, 8, 0, 4),
		proofTestConfig(32, 8, 8, 2, 0),
		proofTestConfig(impl.MaxProofCeiling+1, 8, 8, 2, 4),
		proofTestConfig(32, impl.MaxPerImageCeiling+1, 8, 2, 4),
		proofTestConfig(32, 8, impl.MaxChainDepthCeiling+1, 2, 4),
	}
	for _, cfg := range cases {
		if err := ledger.Configure(cfg); !errors.Is(err, impl.ErrBadConfig) {
			t.Fatalf("Configure(%+v) = %v, want %v", cfg, err, impl.ErrBadConfig)
		}
	}
}

func TestConfigureRejectsProofCeilingBelowUsage(t *testing.T) {
	ledger := impl.NewImageProvenanceLedger(proofTestConfig(8, 4, 8, 2, 4))
	mustRegisterImage(t, ledger, "sha256:image-a")
	mustRegisterImage(t, ledger, "sha256:image-b")
	mustAttachProof(t, ledger, "proof-a", "sha256:image-a", "", "builder-a", "git/a")
	mustAttachProof(t, ledger, "proof-b", "sha256:image-b", "", "builder-b", "git/b")
	if err := ledger.Configure(proofTestConfig(1, 4, 8, 2, 4)); !errors.Is(err, impl.ErrBudgetBelowUsage) {
		t.Fatalf("Configure(ceiling below usage) = %v, want %v", err, impl.ErrBudgetBelowUsage)
	}
	if got := ledger.Capacity(); got != 8 {
		t.Fatalf("Capacity() after rejected Configure = %d, want 8", got)
	}
}

func TestRegisterImageAndAttachRoot(t *testing.T) {
	ledger := impl.NewImageProvenanceLedger(proofTestConfig(16, 8, 8, 2, 4))
	image := mustRegisterImage(t, ledger, "sha256:image-a")
	if image.Digest != "sha256:image-a" || image.Sequence != 1 || image.Proofs != 0 || image.Depth != 0 || image.Head != "" {
		t.Fatalf("image stamp = %+v, want a fresh image at sequence 1", image)
	}

	root := mustAttachProof(t, ledger, "proof-root", "sha256:image-a", "", "builder-a", "git/a")
	if root.Status != impl.StatusPending || root.Version != 1 || root.Depth != 1 || root.ParentID != "" {
		t.Fatalf("root proof = %+v, want a pending root at depth 1", root)
	}
	if root.Sequence != 2 || root.Generation != 1 || root.TerminalGeneration != 0 {
		t.Fatalf("root placement = %+v, want sequence 2 in generation 1", root)
	}
	if got, err := ledger.GetProof("proof-root"); err != nil || got != root {
		t.Fatalf("GetProof() = %+v/%v, want %+v", got, err, root)
	}
	chain, err := ledger.ChainOf("sha256:image-a", 5)
	if err != nil || len(chain) != 1 || chain[0].ID != "proof-root" {
		t.Fatalf("ChainOf() = %+v/%v, want the root proof", chain, err)
	}
	head, err := ledger.ChainHead("sha256:image-a")
	if err != nil || head.ID != "proof-root" {
		t.Fatalf("ChainHead() = %+v/%v, want the pending root", head, err)
	}
	report, err := ledger.ImageReport("sha256:image-a")
	if err != nil || report.Proofs != 1 || report.Depth != 1 || report.Verified != 0 || report.Head != "proof-root" || report.Sequence != 2 {
		t.Fatalf("ImageReport() = %+v/%v, want one pending proof", report, err)
	}
	stats := ledger.Stats()
	if stats.Attachments != 1 || stats.Proofs != 1 || stats.Pending != 1 || stats.Images != 1 || stats.Chains != 1 {
		t.Fatalf("stats = %+v, want one pending proof", stats)
	}
}

func TestVerifyRootAndAttachChild(t *testing.T) {
	ledger := impl.NewImageProvenanceLedger(proofTestConfig(16, 8, 8, 2, 4))
	mustRegisterImage(t, ledger, "sha256:image-a")
	mustAttachProof(t, ledger, "proof-root", "sha256:image-a", "", "builder-a", "git/a")

	root := mustVerifyProof(t, ledger, "proof-root", 1)
	if root.Status != impl.StatusVerified || root.Version != 2 {
		t.Fatalf("verified root = %+v, want verified version 2", root)
	}
	child := mustAttachProof(t, ledger, "proof-child", "sha256:image-a", "proof-root", "builder-a", "git/b")
	if child.ParentID != "proof-root" || child.Depth != 2 || child.Status != impl.StatusPending || child.Sequence != 3 {
		t.Fatalf("child proof = %+v, want depth 2 pending at sequence 3", child)
	}
	report, err := ledger.ChainReport("sha256:image-a")
	if err != nil || report.Depth != 2 || report.Verified != 1 || report.Head != "proof-child" || report.Root != "proof-root" || report.Generation != 1 {
		t.Fatalf("ChainReport() = %+v/%v, want depth 2 with one verified and the child as head", report, err)
	}
	at, err := ledger.ProofAt("sha256:image-a", 2)
	if err != nil || at.ID != "proof-child" {
		t.Fatalf("ProofAt(2) = %+v/%v, want the child", at, err)
	}
	verifiedChild := mustVerifyProof(t, ledger, "proof-child", 1)
	if verifiedChild.Status != impl.StatusVerified || verifiedChild.Version != 2 {
		t.Fatalf("verified child = %+v, want verified version 2", verifiedChild)
	}
	report, err = ledger.ChainReport("sha256:image-a")
	if err != nil || report.Depth != 2 || report.Verified != 2 || report.Head != "proof-child" {
		t.Fatalf("ChainReport() = %+v/%v, want two verified proofs", report, err)
	}
	stats := ledger.Stats()
	if stats.Verifications != 2 || stats.Verified != 2 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want two verified proofs", stats)
	}
}

func TestRevokeHeadUpdatesChain(t *testing.T) {
	ledger := impl.NewImageProvenanceLedger(proofTestConfig(16, 8, 8, 2, 4))
	mustRegisterImage(t, ledger, "sha256:image-a")
	mustAttachProof(t, ledger, "proof-root", "sha256:image-a", "", "builder-a", "git/a")
	mustVerifyProof(t, ledger, "proof-root", 1)
	mustAttachProof(t, ledger, "proof-child", "sha256:image-a", "proof-root", "builder-a", "git/b")
	mustVerifyProof(t, ledger, "proof-child", 1)

	revoked, err := ledger.RevokeProof("proof-child", 2)
	if err != nil {
		t.Fatalf("RevokeProof() failed: %v", err)
	}
	if revoked.Status != impl.StatusRevoked || revoked.Version != 3 || revoked.TerminalGeneration != 1 {
		t.Fatalf("revoked view = %+v, want revoked version 3 in generation 1", revoked)
	}
	report, err := ledger.ChainReport("sha256:image-a")
	if err != nil || report.Depth != 2 || report.Verified != 1 || report.Head != "proof-root" {
		t.Fatalf("ChainReport() = %+v/%v, want the retained chain with the root as head", report, err)
	}
	chain, err := ledger.ChainOf("sha256:image-a", 5)
	if err != nil || len(chain) != 2 || chain[0].Status != impl.StatusVerified || chain[1].Status != impl.StatusRevoked {
		t.Fatalf("ChainOf() = %+v/%v, want verified root then revoked child", chain, err)
	}
	head, err := ledger.ChainHead("sha256:image-a")
	if err != nil || head.ID != "proof-root" {
		t.Fatalf("ChainHead() = %+v/%v, want the root", head, err)
	}
	if _, err := ledger.RevokeProof("proof-root", 2); !errors.Is(err, impl.ErrChainLocked) {
		t.Fatalf("RevokeProof(non-head) = %v, want %v", err, impl.ErrChainLocked)
	}
	if _, err := ledger.RevokeProof("proof-child", 3); !errors.Is(err, impl.ErrInvalidState) {
		t.Fatalf("RevokeProof(revoked) = %v, want %v", err, impl.ErrInvalidState)
	}
	stats := ledger.Stats()
	if stats.Revocations != 1 || stats.Revoked != 1 || stats.Verified != 1 || stats.Proofs != 2 {
		t.Fatalf("stats = %+v, want one revoked shell and one verified proof", stats)
	}
}

func TestBuilderAndSourceIndexes(t *testing.T) {
	ledger := impl.NewImageProvenanceLedger(proofTestConfig(16, 8, 8, 2, 4))
	mustRegisterImage(t, ledger, "sha256:image-a")
	mustRegisterImage(t, ledger, "sha256:image-b")
	mustAttachProof(t, ledger, "proof-1", "sha256:image-a", "", "builder-a", "git/a")
	mustVerifyProof(t, ledger, "proof-1", 1)
	mustAttachProof(t, ledger, "proof-2", "sha256:image-a", "proof-1", "builder-a", "git/b")
	mustAttachProof(t, ledger, "proof-3", "sha256:image-b", "", "builder-b", "git/a")

	byBuilder, err := ledger.ProofsByBuilder("builder-a", 5)
	if err != nil {
		t.Fatalf("ProofsByBuilder() failed: %v", err)
	}
	if got := proofIDs(byBuilder); len(got) != 2 || got[0] != "proof-1" || got[1] != "proof-2" {
		t.Fatalf("ProofsByBuilder() = %v, want proof-1 then proof-2", got)
	}
	bySource, err := ledger.ProofsBySource("git/a", 5)
	if err != nil {
		t.Fatalf("ProofsBySource() failed: %v", err)
	}
	if got := proofIDs(bySource); len(got) != 2 || got[0] != "proof-1" || got[1] != "proof-3" {
		t.Fatalf("ProofsBySource() = %v, want proof-1 then proof-3", got)
	}
	limited, err := ledger.ProofsByBuilder("builder-a", 1)
	if err != nil || len(limited) != 1 || limited[0].ID != "proof-1" {
		t.Fatalf("ProofsByBuilder(1) = %+v/%v, want proof-1", limited, err)
	}
	if empty, err := ledger.ProofsBySource("git/a", 0); err != nil || len(empty) != 0 {
		t.Fatalf("ProofsBySource(0) = %+v/%v, want empty", empty, err)
	}
}

func TestRotateIndexAndCompactRevoked(t *testing.T) {
	ledger := impl.NewImageProvenanceLedger(proofTestConfig(16, 8, 8, 1, 4))
	mustRegisterImage(t, ledger, "sha256:image-a")
	mustAttachProof(t, ledger, "proof-root", "sha256:image-a", "", "builder-a", "git/a")
	mustVerifyProof(t, ledger, "proof-root", 1)
	mustAttachProof(t, ledger, "proof-child", "sha256:image-a", "proof-root", "builder-a", "git/b")
	mustVerifyProof(t, ledger, "proof-child", 1)
	if _, err := ledger.RevokeProof("proof-child", 2); err != nil {
		t.Fatalf("RevokeProof() failed: %v", err)
	}

	stamp, err := ledger.RotateIndex()
	if err != nil || stamp.Generation != 2 || stamp.Proofs != 2 || stamp.Images != 1 || stamp.Retained != 1 {
		t.Fatalf("RotateIndex() = %+v/%v, want generation 2 with two proofs and one shell", stamp, err)
	}
	compact, err := ledger.Compact()
	if err != nil || compact.Freed != 1 || compact.Remaining != 0 || compact.Proofs != 1 || compact.Generation != 2 {
		t.Fatalf("Compact() = %+v/%v, want the revoked child freed", compact, err)
	}
	if _, err := ledger.GetProof("proof-child"); !errors.Is(err, impl.ErrProofUnknown) {
		t.Fatalf("GetProof(compacted) = %v, want %v", err, impl.ErrProofUnknown)
	}
	chain, err := ledger.ChainOf("sha256:image-a", 5)
	if err != nil || len(chain) != 1 || chain[0].ID != "proof-root" {
		t.Fatalf("ChainOf() = %+v/%v, want only the root left", chain, err)
	}
	report, err := ledger.ChainReport("sha256:image-a")
	if err != nil || report.Depth != 1 || report.Verified != 1 || report.Head != "proof-root" {
		t.Fatalf("ChainReport() = %+v/%v, want the root-only chain", report, err)
	}
	stats := ledger.Stats()
	if stats.Compactions != 1 || stats.Proofs != 1 || stats.Revoked != 0 {
		t.Fatalf("stats = %+v, want one compaction", stats)
	}
}

func TestVerifyRejectsStaleVersionAndWrongState(t *testing.T) {
	ledger := impl.NewImageProvenanceLedger(proofTestConfig(16, 8, 8, 2, 4))
	mustRegisterImage(t, ledger, "sha256:image-a")
	mustAttachProof(t, ledger, "proof-root", "sha256:image-a", "", "builder-a", "git/a")

	if _, err := ledger.VerifyProof("proof-root", 9); !errors.Is(err, impl.ErrVersionConflict) {
		t.Fatalf("VerifyProof(stale) = %v, want %v", err, impl.ErrVersionConflict)
	}
	mustVerifyProof(t, ledger, "proof-root", 1)
	if _, err := ledger.VerifyProof("proof-root", 2); !errors.Is(err, impl.ErrInvalidState) {
		t.Fatalf("VerifyProof(verified) = %v, want %v", err, impl.ErrInvalidState)
	}
	stats := ledger.Stats()
	if stats.Verifications != 1 || stats.Denied != 2 {
		t.Fatalf("stats = %+v, want one verification and two denied calls", stats)
	}
}

func TestAttachRejectsUnverifiedParentAndBadInput(t *testing.T) {
	ledger := impl.NewImageProvenanceLedger(proofTestConfig(16, 8, 8, 2, 4))
	mustRegisterImage(t, ledger, "sha256:image-a")

	if _, err := ledger.AttachProof(proofSpec("", "sha256:image-a", "", "builder-a", "git/a")); !errors.Is(err, impl.ErrInvalidProof) {
		t.Fatalf("AttachProof(empty id) = %v, want %v", err, impl.ErrInvalidProof)
	}
	if _, err := ledger.AttachProof(proofSpec("proof-orphan", "sha256:image-a", "missing", "builder-a", "git/a")); !errors.Is(err, impl.ErrProofUnknown) {
		t.Fatalf("AttachProof(unknown parent) = %v, want %v", err, impl.ErrProofUnknown)
	}
	if _, err := ledger.AttachProof(proofSpec("proof-far", "sha256:image-x", "", "builder-a", "git/a")); !errors.Is(err, impl.ErrImageUnknown) {
		t.Fatalf("AttachProof(unknown image) = %v, want %v", err, impl.ErrImageUnknown)
	}
	mustAttachProof(t, ledger, "proof-root", "sha256:image-a", "", "builder-a", "git/a")
	if _, err := ledger.AttachProof(proofSpec("proof-child", "sha256:image-a", "proof-root", "builder-a", "git/b")); !errors.Is(err, impl.ErrParentUnverified) {
		t.Fatalf("AttachProof(unverified parent) = %v, want %v", err, impl.ErrParentUnverified)
	}
	if _, err := ledger.RegisterImage(impl.ImageRef{Digest: "", Repository: "repo/a", Tag: "v1"}); !errors.Is(err, impl.ErrInvalidImage) {
		t.Fatalf("RegisterImage(empty digest) = %v, want %v", err, impl.ErrInvalidImage)
	}
	stats := ledger.Stats()
	if stats.Denied != 5 || stats.Proofs != 1 {
		t.Fatalf("stats = %+v, want one attached proof and five denied calls", stats)
	}
}

func TestDuplicateRootAndUnknownProof(t *testing.T) {
	ledger := impl.NewImageProvenanceLedger(proofTestConfig(16, 8, 8, 2, 4))
	mustRegisterImage(t, ledger, "sha256:image-a")
	mustAttachProof(t, ledger, "proof-root", "sha256:image-a", "", "builder-a", "git/a")

	if _, err := ledger.AttachProof(proofSpec("proof-second-root", "sha256:image-a", "", "builder-a", "git/a")); !errors.Is(err, impl.ErrChainExists) {
		t.Fatalf("AttachProof(second root) = %v, want %v", err, impl.ErrChainExists)
	}
	if _, err := ledger.GetProof("missing"); !errors.Is(err, impl.ErrProofUnknown) {
		t.Fatalf("GetProof(unknown) = %v, want %v", err, impl.ErrProofUnknown)
	}
	if _, err := ledger.ProofAt("sha256:image-a", 5); !errors.Is(err, impl.ErrProofUnknown) {
		t.Fatalf("ProofAt(out of range) = %v, want %v", err, impl.ErrProofUnknown)
	}
	if _, err := ledger.ChainHead("sha256:image-x"); !errors.Is(err, impl.ErrImageUnknown) {
		t.Fatalf("ChainHead(unknown image) = %v, want %v", err, impl.ErrImageUnknown)
	}
	if _, err := ledger.ChainReport("sha256:image-x"); !errors.Is(err, impl.ErrImageUnknown) {
		t.Fatalf("ChainReport(unknown image) = %v, want %v", err, impl.ErrImageUnknown)
	}
	if _, err := ledger.RegisterImage(impl.ImageRef{Digest: "sha256:image-a", Repository: "repo/a", Tag: "v2"}); !errors.Is(err, impl.ErrImageExists) {
		t.Fatalf("RegisterImage(duplicate) = %v, want %v", err, impl.ErrImageExists)
	}
}

func TestProofQuotaRejectsOverflow(t *testing.T) {
	ledger := impl.NewImageProvenanceLedger(proofTestConfig(2, 8, 8, 2, 4))
	mustRegisterImage(t, ledger, "sha256:image-a")
	mustRegisterImage(t, ledger, "sha256:image-b")
	mustAttachProof(t, ledger, "proof-root", "sha256:image-a", "", "builder-a", "git/a")
	mustVerifyProof(t, ledger, "proof-root", 1)
	mustAttachProof(t, ledger, "proof-child", "sha256:image-a", "proof-root", "builder-a", "git/b")
	if _, err := ledger.AttachProof(proofSpec("proof-b", "sha256:image-b", "", "builder-b", "git/b")); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("AttachProof(over ceiling) = %v, want %v", err, impl.ErrQuotaExceeded)
	}
	if got := ledger.ProofCount(); got != 2 {
		t.Fatalf("ProofCount() = %d, want 2", got)
	}
}

func TestPerImageQuotaAndChainDepth(t *testing.T) {
	perImage := impl.NewImageProvenanceLedger(proofTestConfig(10, 2, 8, 2, 4))
	mustRegisterImage(t, perImage, "sha256:image-a")
	mustAttachProof(t, perImage, "proof-root", "sha256:image-a", "", "builder-a", "git/a")
	mustVerifyProof(t, perImage, "proof-root", 1)
	mustAttachProof(t, perImage, "proof-child", "sha256:image-a", "proof-root", "builder-a", "git/b")
	mustVerifyProof(t, perImage, "proof-child", 1)
	if _, err := perImage.AttachProof(proofSpec("proof-third", "sha256:image-a", "proof-child", "builder-a", "git/c")); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("AttachProof(over per-image ceiling) = %v, want %v", err, impl.ErrQuotaExceeded)
	}

	depth := impl.NewImageProvenanceLedger(proofTestConfig(10, 8, 2, 2, 4))
	mustRegisterImage(t, depth, "sha256:image-b")
	mustAttachProof(t, depth, "proof-root", "sha256:image-b", "", "builder-b", "git/a")
	mustVerifyProof(t, depth, "proof-root", 1)
	mustAttachProof(t, depth, "proof-child", "sha256:image-b", "proof-root", "builder-b", "git/b")
	mustVerifyProof(t, depth, "proof-child", 1)
	if _, err := depth.AttachProof(proofSpec("proof-grandchild", "sha256:image-b", "proof-child", "builder-b", "git/c")); !errors.Is(err, impl.ErrChainTooDeep) {
		t.Fatalf("AttachProof(over depth) = %v, want %v", err, impl.ErrChainTooDeep)
	}
}

func TestSnapshotRestorePreservesChains(t *testing.T) {
	ledger := impl.NewImageProvenanceLedger(proofTestConfig(16, 8, 8, 2, 4))
	mustRegisterImage(t, ledger, "sha256:image-a")
	mustAttachProof(t, ledger, "proof-root", "sha256:image-a", "", "builder-a", "git/a")
	mustVerifyProof(t, ledger, "proof-root", 1)

	snapshot, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}

	mustAttachProof(t, ledger, "proof-child", "sha256:image-a", "proof-root", "builder-a", "git/b")
	mustVerifyProof(t, ledger, "proof-child", 1)
	if _, err := ledger.RevokeProof("proof-child", 2); err != nil {
		t.Fatalf("RevokeProof() failed: %v", err)
	}
	if _, err := ledger.RotateIndex(); err != nil {
		t.Fatalf("RotateIndex() failed: %v", err)
	}

	if err := ledger.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	root, err := ledger.GetProof("proof-root")
	if err != nil || root.Status != impl.StatusVerified || root.Version != 2 {
		t.Fatalf("GetProof() after restore = %+v/%v, want verified version 2", root, err)
	}
	if _, err := ledger.GetProof("proof-child"); !errors.Is(err, impl.ErrProofUnknown) {
		t.Fatalf("GetProof(post-snapshot) = %v, want %v", err, impl.ErrProofUnknown)
	}
	if got := ledger.Generation(); got != 1 {
		t.Fatalf("Generation() after restore = %d, want 1", got)
	}
	if got := ledger.LatestSequence(); got != 2 {
		t.Fatalf("LatestSequence() after restore = %d, want 2", got)
	}
	report, err := ledger.ChainReport("sha256:image-a")
	if err != nil || report.Depth != 1 || report.Verified != 1 || report.Head != "proof-root" {
		t.Fatalf("ChainReport() = %+v/%v, want the root-only chain", report, err)
	}

	resumed := mustAttachProof(t, ledger, "proof-child", "sha256:image-a", "proof-root", "builder-a", "git/b")
	if resumed.Sequence != 3 {
		t.Fatalf("attach after restore sequence = %d, want 3", resumed.Sequence)
	}
	verified := mustVerifyProof(t, ledger, "proof-child", 1)
	if verified.Status != impl.StatusVerified || verified.Version != 2 {
		t.Fatalf("verify after restore = %+v, want verified version 2", verified)
	}
	if err := ledger.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if kept, err := ledger.GetProof("proof-child"); err != nil || kept.Status != impl.StatusVerified {
		t.Fatalf("GetProof() after broken restore = %+v/%v, want the state kept", kept, err)
	}
	stats := ledger.Stats()
	if stats.Verifications != 2 || stats.Verified != 2 || stats.Proofs != 2 {
		t.Fatalf("stats = %+v, want the restored ledger continued by one verification", stats)
	}
}

func TestConcurrentDistinctProofsVerifyIndependently(t *testing.T) {
	const workers = 12
	ledger := impl.NewImageProvenanceLedger(proofTestConfig(64, 8, 8, 2, 8))
	ids := make([]string, 0, workers)
	for i := 1; i <= workers; i++ {
		imageDigest := fmt.Sprintf("sha256:image-%02d", i)
		proofID := fmt.Sprintf("proof-%02d", i)
		mustRegisterImage(t, ledger, imageDigest)
		mustAttachProof(t, ledger, proofID, imageDigest, "", "builder-"+proofID, "git/"+proofID)
		ids = append(ids, proofID)
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := ledger.VerifyProof(id, 1); err != nil {
				errs <- err
			}
		}(id)
	}
	wg.Wait()
	close(errs)
	if failed := len(errs); failed != 0 {
		t.Fatalf("%d concurrent verifications failed: %v", failed, <-errs)
	}

	for _, id := range ids {
		view, err := ledger.GetProof(id)
		if err != nil {
			t.Fatalf("GetProof(%q) failed: %v", id, err)
		}
		if view.Status != impl.StatusVerified || view.Version != 2 {
			t.Fatalf("proof = %+v, want verified version 2", view)
		}
	}
	stats := ledger.Stats()
	if stats.Verifications != workers || stats.Verified != workers || stats.Proofs != workers || stats.Images != workers {
		t.Fatalf("stats = %+v, want %d verified proofs", stats, workers)
	}
}
