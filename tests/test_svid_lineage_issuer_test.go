package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-spiffe-svid-issuance"
)

func testIssuanceLimits() impl.IssuanceLimits {
	return impl.IssuanceLimits{
		MaxDomains:         6,
		MaxEvidence:        12,
		MaxSVIDsPerLineage: 4,
		MaxLineageDepth:    4,
		MaxLeaseTTL:        120,
	}
}

func openTestDomain(t *testing.T, i *impl.SVIDLineageIssuer, name string) impl.DomainView {
	t.Helper()
	view, err := i.OpenDomain(name)
	if err != nil {
		t.Fatalf("OpenDomain(%q) failed: %v", name, err)
	}
	return view
}

func attestTestEvidence(t *testing.T, i *impl.SVIDLineageIssuer, domain, selector string, ttl int) impl.EvidenceView {
	t.Helper()
	view, err := i.Attest(domain, selector, ttl)
	if err != nil {
		t.Fatalf("Attest(%q, %q, %d) failed: %v", domain, selector, ttl, err)
	}
	return view
}

func redeemTestEvidence(t *testing.T, i *impl.SVIDLineageIssuer, ticketID string) impl.SVIDView {
	t.Helper()
	view, err := i.RedeemEvidence(ticketID)
	if err != nil {
		t.Fatalf("RedeemEvidence(%q) failed: %v", ticketID, err)
	}
	return view
}

func TestApplyLimitsReplacesIssuanceBounds(t *testing.T) {
	i := impl.NewSVIDLineageIssuer(testIssuanceLimits())
	if got := i.Limits(); got != testIssuanceLimits() {
		t.Fatalf("Limits() = %+v, want the constructor bounds", got)
	}
	next := impl.IssuanceLimits{
		MaxDomains:         12,
		MaxEvidence:        40,
		MaxSVIDsPerLineage: 8,
		MaxLineageDepth:    8,
		MaxLeaseTTL:        240,
	}
	if err := i.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits failed: %v", err)
	}
	if got := i.Limits(); got != next {
		t.Fatalf("Limits() = %+v, want %+v", got, next)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	i := impl.NewSVIDLineageIssuer(testIssuanceLimits())
	cases := []impl.IssuanceLimits{
		{MaxDomains: 0, MaxEvidence: 12, MaxSVIDsPerLineage: 4, MaxLineageDepth: 4, MaxLeaseTTL: 120},
		{MaxDomains: 6, MaxEvidence: 0, MaxSVIDsPerLineage: 4, MaxLineageDepth: 4, MaxLeaseTTL: 120},
		{MaxDomains: 6, MaxEvidence: 12, MaxSVIDsPerLineage: 0, MaxLineageDepth: 4, MaxLeaseTTL: 120},
		{MaxDomains: 6, MaxEvidence: 12, MaxSVIDsPerLineage: 4, MaxLineageDepth: 0, MaxLeaseTTL: 120},
		{MaxDomains: 6, MaxEvidence: 12, MaxSVIDsPerLineage: 4, MaxLineageDepth: 4, MaxLeaseTTL: 0},
	}
	for n, limits := range cases {
		if err := i.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) error = %v, want ErrInvalidArgument", n, limits, err)
		}
	}
	if got := i.Limits(); got != testIssuanceLimits() {
		t.Fatalf("Limits() = %+v, want the original bounds", got)
	}
}

func TestOpenDomainStartsAtBundleOne(t *testing.T) {
	i := impl.NewSVIDLineageIssuer(testIssuanceLimits())
	view := openTestDomain(t, i, "spiffe.example")
	if view.Name != "spiffe.example" || view.BundleVersion != 1 || view.State != impl.DomainOpen || view.SVIDs != 0 {
		t.Fatalf("domain view = %+v, want an open domain at bundle version one", view)
	}
	if stored, ok := i.DomainOf("spiffe.example"); !ok || stored.BundleVersion != 1 {
		t.Fatalf("DomainOf = %+v/%v, want the open domain", stored, ok)
	}
	if domains := i.Domains(); len(domains) != 1 || domains[0].Name != "spiffe.example" {
		t.Fatalf("Domains = %+v, want the open domain", domains)
	}
	if count := i.DomainCount(); count != 1 {
		t.Fatalf("DomainCount = %d, want 1", count)
	}
}

func TestAttestRecordsSelectorAndTTL(t *testing.T) {
	i := impl.NewSVIDLineageIssuer(testIssuanceLimits())
	openTestDomain(t, i, "spiffe.example")
	view := attestTestEvidence(t, i, "spiffe.example", "k8s:ns:payments", 45)
	if view.TicketID == "" || view.Domain != "spiffe.example" || view.Selector != "k8s:ns:payments" {
		t.Fatalf("evidence view = %+v, want the attested selector", view)
	}
	if view.State != impl.EvidenceAttested || view.RemainingTTL != 45 {
		t.Fatalf("evidence view = %+v, want attested with ttl 45", view)
	}
	if stored, ok := i.EvidenceOf(view.TicketID); !ok || stored.Selector != "k8s:ns:payments" {
		t.Fatalf("EvidenceOf = %+v/%v, want the attested ticket", stored, ok)
	}
}

func TestRedeemEvidenceIssuesRootSVID(t *testing.T) {
	i := impl.NewSVIDLineageIssuer(testIssuanceLimits())
	openTestDomain(t, i, "spiffe.example")
	evidence := attestTestEvidence(t, i, "spiffe.example", "k8s:sa:payments", 60)
	svid := redeemTestEvidence(t, i, evidence.TicketID)
	if svid.SVIDID == "" || svid.Domain != "spiffe.example" || svid.LineageID == "" {
		t.Fatalf("svid = %+v, want a rooted identity document", svid)
	}
	if svid.ParentID != "" || svid.Depth != 0 || svid.BundleVersion != 1 || svid.State != impl.SVIDCurrent || svid.RemainingTTL != 60 {
		t.Fatalf("svid = %+v, want a current root at depth zero and bundle one", svid)
	}
	if stored, ok := i.SVIDOf(svid.SVIDID); !ok || stored.LineageID != svid.LineageID {
		t.Fatalf("SVIDOf = %+v/%v, want the issued document", stored, ok)
	}
	if stored, ok := i.EvidenceOf(evidence.TicketID); !ok || stored.State != impl.EvidenceRedeemed {
		t.Fatalf("evidence = %+v/%v, want the redeemed ticket", stored, ok)
	}
}

func TestRenewSVIDAdvancesLineageDepth(t *testing.T) {
	i := impl.NewSVIDLineageIssuer(testIssuanceLimits())
	openTestDomain(t, i, "spiffe.example")
	root := redeemTestEvidence(t, i, attestTestEvidence(t, i, "spiffe.example", "k8s:sa:payments", 60).TicketID)
	child, err := i.RenewSVID(root.SVIDID)
	if err != nil {
		t.Fatalf("RenewSVID failed: %v", err)
	}
	if child.ParentID != root.SVIDID || child.LineageID != root.LineageID || child.Depth != 1 {
		t.Fatalf("child = %+v, want depth one in the same lineage", child)
	}
	if child.BundleVersion != 1 || child.State != impl.SVIDCurrent {
		t.Fatalf("child = %+v, want a current bundle-one document", child)
	}
	if stored, ok := i.SVIDOf(root.SVIDID); !ok || stored.State != impl.SVIDSuperseded {
		t.Fatalf("parent = %+v/%v, want the superseded document", stored, ok)
	}
	if _, err := i.VerifySVID(root.SVIDID); !errors.Is(err, impl.ErrSVIDSuperseded) {
		t.Fatalf("superseded parent verify error = %v, want ErrSVIDSuperseded", err)
	}
}

func TestVerifySVIDReturnsClaimAndExpires(t *testing.T) {
	i := impl.NewSVIDLineageIssuer(testIssuanceLimits())
	openTestDomain(t, i, "spiffe.example")
	svid := redeemTestEvidence(t, i, attestTestEvidence(t, i, "spiffe.example", "k8s:sa:payments", 30).TicketID)
	claim, err := i.VerifySVID(svid.SVIDID)
	if err != nil {
		t.Fatalf("VerifySVID failed: %v", err)
	}
	if !claim.Valid || claim.SVIDID != svid.SVIDID || claim.Domain != "spiffe.example" || claim.LineageID != svid.LineageID {
		t.Fatalf("claim = %+v, want the issued identity", claim)
	}
	if claim.Depth != 0 || claim.BundleVersion != 1 {
		t.Fatalf("claim = %+v, want depth zero and bundle one", claim)
	}
	if _, err := i.AdvanceLease(31); err != nil {
		t.Fatalf("AdvanceLease failed: %v", err)
	}
	if _, err := i.VerifySVID(svid.SVIDID); !errors.Is(err, impl.ErrSVIDExpired) {
		t.Fatalf("expired verify error = %v, want ErrSVIDExpired", err)
	}
}

func TestPublishBundleStalesOlderDocuments(t *testing.T) {
	i := impl.NewSVIDLineageIssuer(testIssuanceLimits())
	openTestDomain(t, i, "spiffe.example")
	svid := redeemTestEvidence(t, i, attestTestEvidence(t, i, "spiffe.example", "k8s:sa:payments", 60).TicketID)
	published, err := i.PublishBundle("spiffe.example")
	if err != nil {
		t.Fatalf("PublishBundle failed: %v", err)
	}
	if published.BundleVersion != 2 {
		t.Fatalf("bundle version = %d, want 2", published.BundleVersion)
	}
	if _, err := i.VerifySVID(svid.SVIDID); !errors.Is(err, impl.ErrBundleStale) {
		t.Fatalf("stale bundle verify error = %v, want ErrBundleStale", err)
	}
	fresh := redeemTestEvidence(t, i, attestTestEvidence(t, i, "spiffe.example", "k8s:sa:ledger", 60).TicketID)
	if fresh.BundleVersion != 2 {
		t.Fatalf("fresh bundle version = %d, want 2", fresh.BundleVersion)
	}
	if claim, err := i.VerifySVID(fresh.SVIDID); err != nil || !claim.Valid {
		t.Fatalf("fresh VerifySVID = %+v/%v, want a valid claim", claim, err)
	}
}

func TestAttestRejectsEmptySelectorAndDuplicateDomain(t *testing.T) {
	i := impl.NewSVIDLineageIssuer(testIssuanceLimits())
	openTestDomain(t, i, "spiffe.example")
	if _, err := i.Attest("spiffe.example", "", 30); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty selector error = %v, want ErrInvalidArgument", err)
	}
	if _, err := i.Attest("missing.example", "k8s:sa:payments", 30); !errors.Is(err, impl.ErrDomainUnknown) {
		t.Fatalf("unknown domain error = %v, want ErrDomainUnknown", err)
	}
	if _, err := i.OpenDomain("spiffe.example"); !errors.Is(err, impl.ErrDomainExists) {
		t.Fatalf("duplicate domain error = %v, want ErrDomainExists", err)
	}
	if count := i.DomainCount(); count != 1 {
		t.Fatalf("DomainCount = %d, want 1", count)
	}
}

func TestRedeemEvidenceRejectsReuse(t *testing.T) {
	i := impl.NewSVIDLineageIssuer(testIssuanceLimits())
	openTestDomain(t, i, "spiffe.example")
	evidence := attestTestEvidence(t, i, "spiffe.example", "k8s:sa:payments", 60)
	redeemTestEvidence(t, i, evidence.TicketID)
	if _, err := i.RedeemEvidence(evidence.TicketID); !errors.Is(err, impl.ErrEvidenceRedeemed) {
		t.Fatalf("reused evidence error = %v, want ErrEvidenceRedeemed", err)
	}
	if _, err := i.RedeemEvidence("ticket-missing"); !errors.Is(err, impl.ErrEvidenceUnknown) {
		t.Fatalf("unknown evidence error = %v, want ErrEvidenceUnknown", err)
	}
}

func TestVerifySVIDRejectsRevokedLineage(t *testing.T) {
	i := impl.NewSVIDLineageIssuer(testIssuanceLimits())
	openTestDomain(t, i, "spiffe.example")
	root := redeemTestEvidence(t, i, attestTestEvidence(t, i, "spiffe.example", "k8s:sa:payments", 60).TicketID)
	child, err := i.RenewSVID(root.SVIDID)
	if err != nil {
		t.Fatalf("RenewSVID failed: %v", err)
	}
	revoked, err := i.RevokeLineage(root.SVIDID)
	if err != nil {
		t.Fatalf("RevokeLineage failed: %v", err)
	}
	if revoked != 2 {
		t.Fatalf("revoked = %d, want 2 documents", revoked)
	}
	if _, err := i.VerifySVID(child.SVIDID); !errors.Is(err, impl.ErrSVIDRevoked) {
		t.Fatalf("revoked lineage verify error = %v, want ErrSVIDRevoked", err)
	}
	if stored, ok := i.SVIDOf(child.SVIDID); !ok || stored.State != impl.SVIDRevoked {
		t.Fatalf("child = %+v/%v, want the revoked document", stored, ok)
	}
}

func TestFederateAndWithdrawPeerBundle(t *testing.T) {
	i := impl.NewSVIDLineageIssuer(testIssuanceLimits())
	openTestDomain(t, i, "spiffe.example")
	peer, err := i.FederateBundle("peer.example", "spiffe.example", 1)
	if err != nil {
		t.Fatalf("FederateBundle failed: %v", err)
	}
	if peer.Peer != "peer.example" || peer.Domain != "spiffe.example" || peer.BundleVersion != 1 || peer.State != impl.PeerFederated {
		t.Fatalf("peer = %+v, want a federated bundle version one", peer)
	}
	if stored, ok := i.PeerBundle("peer.example"); !ok || stored.State != impl.PeerFederated {
		t.Fatalf("PeerBundle = %+v/%v, want the federated peer", stored, ok)
	}
	if _, err := i.FederateBundle("peer.example", "spiffe.example", 1); !errors.Is(err, impl.ErrPeerExists) {
		t.Fatalf("duplicate peer error = %v, want ErrPeerExists", err)
	}
	withdrawn, err := i.WithdrawPeer("peer.example")
	if err != nil {
		t.Fatalf("WithdrawPeer failed: %v", err)
	}
	if withdrawn.State != impl.PeerWithdrawn {
		t.Fatalf("peer = %+v, want the withdrawn peer", withdrawn)
	}
	if _, err := i.WithdrawPeer("peer.example"); !errors.Is(err, impl.ErrPeerWithdrawn) {
		t.Fatalf("second withdraw error = %v, want ErrPeerWithdrawn", err)
	}
}

func TestDomainAndEvidenceCapsEnforced(t *testing.T) {
	limits := testIssuanceLimits()
	limits.MaxDomains = 1
	limits.MaxEvidence = 2
	i := impl.NewSVIDLineageIssuer(limits)
	openTestDomain(t, i, "spiffe.example")
	if _, err := i.OpenDomain("other.example"); !errors.Is(err, impl.ErrDomainCap) {
		t.Fatalf("over domain cap error = %v, want ErrDomainCap", err)
	}
	attestTestEvidence(t, i, "spiffe.example", "k8s:sa:one", 30)
	attestTestEvidence(t, i, "spiffe.example", "k8s:sa:two", 30)
	if _, err := i.Attest("spiffe.example", "k8s:sa:three", 30); !errors.Is(err, impl.ErrEvidenceCap) {
		t.Fatalf("over evidence cap error = %v, want ErrEvidenceCap", err)
	}
	if count := i.DomainCount(); count != 1 {
		t.Fatalf("DomainCount = %d, want 1", count)
	}
}

func TestLineageDepthAndDocumentCapEnforced(t *testing.T) {
	depthLimits := testIssuanceLimits()
	depthLimits.MaxLineageDepth = 1
	depthLimits.MaxSVIDsPerLineage = 4
	depthIssuer := impl.NewSVIDLineageIssuer(depthLimits)
	openTestDomain(t, depthIssuer, "spiffe.example")
	root := redeemTestEvidence(t, depthIssuer, attestTestEvidence(t, depthIssuer, "spiffe.example", "k8s:sa:one", 60).TicketID)
	child, err := depthIssuer.RenewSVID(root.SVIDID)
	if err != nil {
		t.Fatalf("first RenewSVID failed: %v", err)
	}
	if _, err := depthIssuer.RenewSVID(child.SVIDID); !errors.Is(err, impl.ErrLineageDepth) {
		t.Fatalf("depth limit error = %v, want ErrLineageDepth", err)
	}

	capLimits := testIssuanceLimits()
	capLimits.MaxLineageDepth = 6
	capLimits.MaxSVIDsPerLineage = 2
	capIssuer := impl.NewSVIDLineageIssuer(capLimits)
	openTestDomain(t, capIssuer, "spiffe.example")
	capRoot := redeemTestEvidence(t, capIssuer, attestTestEvidence(t, capIssuer, "spiffe.example", "k8s:sa:two", 60).TicketID)
	capChild, err := capIssuer.RenewSVID(capRoot.SVIDID)
	if err != nil {
		t.Fatalf("cap RenewSVID failed: %v", err)
	}
	if _, err := capIssuer.RenewSVID(capChild.SVIDID); !errors.Is(err, impl.ErrLineageCap) {
		t.Fatalf("lineage cap error = %v, want ErrLineageCap", err)
	}
}

func TestExportStateImportStateRoundTrip(t *testing.T) {
	i := impl.NewSVIDLineageIssuer(testIssuanceLimits())
	openTestDomain(t, i, "spiffe.example")
	root := redeemTestEvidence(t, i, attestTestEvidence(t, i, "spiffe.example", "k8s:sa:payments", 60).TicketID)
	child, err := i.RenewSVID(root.SVIDID)
	if err != nil {
		t.Fatalf("RenewSVID failed: %v", err)
	}
	data, err := i.ExportState()
	if err != nil {
		t.Fatalf("ExportState failed: %v", err)
	}
	imported := impl.NewSVIDLineageIssuer(testIssuanceLimits())
	if err := imported.ImportState(data); err != nil {
		t.Fatalf("ImportState failed: %v", err)
	}
	if claim, err := imported.VerifySVID(child.SVIDID); err != nil || !claim.Valid || claim.Depth != 1 {
		t.Fatalf("imported VerifySVID = %+v/%v, want the depth-one document", claim, err)
	}
	if stored, ok := imported.SVIDOf(root.SVIDID); !ok || stored.State != impl.SVIDSuperseded {
		t.Fatalf("imported parent = %+v/%v, want the superseded document", stored, ok)
	}
	if count := imported.SVIDCount(); count != 2 {
		t.Fatalf("SVIDCount after import = %d, want 2", count)
	}
}

func TestImportStateRejectsMalformedPayload(t *testing.T) {
	i := impl.NewSVIDLineageIssuer(testIssuanceLimits())
	openTestDomain(t, i, "spiffe.example")
	svid := redeemTestEvidence(t, i, attestTestEvidence(t, i, "spiffe.example", "k8s:sa:payments", 60).TicketID)
	data, err := i.ExportState()
	if err != nil {
		t.Fatalf("ExportState failed: %v", err)
	}
	if err := i.ImportState(nil); !errors.Is(err, impl.ErrBadIssuance) {
		t.Fatalf("nil import error = %v, want ErrBadIssuance", err)
	}
	if err := i.ImportState(data[:len(data)/2]); !errors.Is(err, impl.ErrBadIssuance) {
		t.Fatalf("truncated import error = %v, want ErrBadIssuance", err)
	}
	if err := i.ImportState([]byte("{not-a-state")); !errors.Is(err, impl.ErrBadIssuance) {
		t.Fatalf("garbage import error = %v, want ErrBadIssuance", err)
	}
	if claim, err := i.VerifySVID(svid.SVIDID); err != nil || !claim.Valid {
		t.Fatalf("VerifySVID after rejected imports = %+v/%v, want the untouched document", claim, err)
	}
	if count := i.SVIDCount(); count != 1 {
		t.Fatalf("SVIDCount = %d, want 1", count)
	}
}

func TestConcurrentDistinctEvidenceRedemption(t *testing.T) {
	i := impl.NewSVIDLineageIssuer(testIssuanceLimits())
	openTestDomain(t, i, "spiffe.example")
	const workers = 8
	tickets := make([]string, workers)
	for n := 0; n < workers; n++ {
		tickets[n] = attestTestEvidence(t, i, "spiffe.example", fmt.Sprintf("k8s:sa:worker-%02d", n), 60).TicketID
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for n := 0; n < workers; n++ {
		go func(n int) {
			defer wg.Done()
			_, errs[n] = i.RedeemEvidence(tickets[n])
		}(n)
	}
	wg.Wait()
	for n, err := range errs {
		if err != nil {
			t.Fatalf("redemption %d failed: %v", n, err)
		}
	}
	if count := i.SVIDCount(); count != workers {
		t.Fatalf("SVIDCount = %d, want %d", count, workers)
	}
}
