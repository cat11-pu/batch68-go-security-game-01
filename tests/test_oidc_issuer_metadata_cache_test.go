package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-security-oidc-issuer-metadata-cache"
)

func testDirectoryPolicy() impl.Policy {
	return impl.Policy{
		FreshTicks:        5,
		StaleGraceTicks:   3,
		MaxIssuers:        6,
		MaxRefreshLeases:  4,
		MaxMetadataChecks: 3,
	}
}

func admitTestIssuer(t *testing.T, d *impl.DiscoveryDirectory, issuer, audience string) impl.EntryView {
	t.Helper()
	view, err := d.AdmitIssuer(issuer, audience)
	if err != nil {
		t.Fatalf("AdmitIssuer(%q, %q) failed: %v", issuer, audience, err)
	}
	return view
}

func publishTestMetadata(t *testing.T, d *impl.DiscoveryDirectory, issuer, jwksURI, authEndpoint string) impl.Document {
	t.Helper()
	doc, err := d.PublishMetadata(issuer, jwksURI, authEndpoint)
	if err != nil {
		t.Fatalf("PublishMetadata(%q) failed: %v", issuer, err)
	}
	return doc
}

func acquireTestRefresh(t *testing.T, d *impl.DiscoveryDirectory, issuer string, version int) impl.RefreshLease {
	t.Helper()
	lease, err := d.AcquireRefresh(issuer, version)
	if err != nil {
		t.Fatalf("AcquireRefresh(%q, %d) failed: %v", issuer, version, err)
	}
	return lease
}

func TestApplyPolicyAdoptsTickWindows(t *testing.T) {
	d := impl.NewDiscoveryDirectory(testDirectoryPolicy())
	want := impl.Policy{
		FreshTicks:        8,
		StaleGraceTicks:   4,
		MaxIssuers:        5,
		MaxRefreshLeases:  6,
		MaxMetadataChecks: 4,
	}
	if err := d.ApplyPolicy(want); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := d.Policy(); got != want {
		t.Fatalf("Policy() = %+v, want %+v", got, want)
	}
	for i := 0; i < 3; i++ {
		admitTestIssuer(t, d, fmt.Sprintf("https://issuer-%d.example", i), "tenant-a")
	}
	if stats := d.Stats(); stats.Issuers != 3 || stats.Warm != 0 {
		t.Fatalf("Stats() = %+v, want three admitted issuers without metadata", stats)
	}
}

func TestApplyPolicyRejectsDegenerateWindows(t *testing.T) {
	d := impl.NewDiscoveryDirectory(testDirectoryPolicy())
	cases := []impl.Policy{
		{FreshTicks: 0, StaleGraceTicks: 3, MaxIssuers: 4, MaxRefreshLeases: 4, MaxMetadataChecks: 3},
		{FreshTicks: 5, StaleGraceTicks: 0, MaxIssuers: 4, MaxRefreshLeases: 4, MaxMetadataChecks: 3},
		{FreshTicks: 5, StaleGraceTicks: 3, MaxIssuers: 0, MaxRefreshLeases: 4, MaxMetadataChecks: 3},
		{FreshTicks: 5, StaleGraceTicks: 3, MaxIssuers: 4, MaxRefreshLeases: 0, MaxMetadataChecks: 3},
		{FreshTicks: 5, StaleGraceTicks: 3, MaxIssuers: 4, MaxRefreshLeases: 4, MaxMetadataChecks: 0},
	}
	for i, policy := range cases {
		if err := d.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyPolicy(%+v) error = %v, want ErrInvalidArgument", i, policy, err)
		}
	}
	if got := d.Policy(); got != testDirectoryPolicy() {
		t.Fatalf("Policy() = %+v, want the original policy %+v", got, testDirectoryPolicy())
	}
}

func TestAdmitIssuerStartsRegistered(t *testing.T) {
	d := impl.NewDiscoveryDirectory(testDirectoryPolicy())
	view, err := d.AdmitIssuer("https://idp.example.com", "tenant-a")
	if err != nil {
		t.Fatalf("AdmitIssuer failed: %v", err)
	}
	if view.Issuer != "https://idp.example.com" || view.Audience != "tenant-a" {
		t.Fatalf("issuer view = %+v, want the requested issuer and audience", view)
	}
	if view.State != impl.EntryRegistered || view.Version != 0 {
		t.Fatalf("issuer view = %+v, want a registered issuer at version 0", view)
	}
	if _, err := d.AdmitIssuer("https://idp.example.com", "tenant-b"); !errors.Is(err, impl.ErrIssuerExists) {
		t.Fatalf("duplicate AdmitIssuer error = %v, want ErrIssuerExists", err)
	}
	if _, err := d.AdmitIssuer("", "tenant-a"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty issuer error = %v, want ErrInvalidArgument", err)
	}
	if _, err := d.AdmitIssuer("https://idp2.example.com", ""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty audience error = %v, want ErrInvalidArgument", err)
	}
	if entries := d.Entries(); len(entries) != 1 || entries[0].Issuer != "https://idp.example.com" {
		t.Fatalf("Entries() = %+v, want exactly the admitted issuer", entries)
	}
	if _, ok := d.Entry("https://ghost.example.com"); ok {
		t.Fatal("Entry reports an issuer that was never admitted")
	}
	issuers, err := d.AudienceIssuers("tenant-a")
	if err != nil {
		t.Fatalf("AudienceIssuers failed: %v", err)
	}
	if len(issuers) != 1 || issuers[0].Issuer != "https://idp.example.com" {
		t.Fatalf("AudienceIssuers(tenant-a) = %+v, want the admitted issuer", issuers)
	}
}

func TestPublishMetadataOpensWarmVersion(t *testing.T) {
	d := impl.NewDiscoveryDirectory(testDirectoryPolicy())
	issuer := "https://idp.example.com"
	admitTestIssuer(t, d, issuer, "tenant-a")
	doc := publishTestMetadata(t, d, issuer, "https://idp.example.com/jwks", "https://idp.example.com/auth")
	if doc.Version != 1 || doc.Issuer != issuer || doc.Audience != "tenant-a" {
		t.Fatalf("document = %+v, want version 1 of the admitted issuer", doc)
	}
	if doc.JWKSURI != "https://idp.example.com/jwks" || doc.AuthEndpoint != "https://idp.example.com/auth" {
		t.Fatalf("document = %+v, want the published endpoints", doc)
	}
	if doc.PublishedAt != d.Now() {
		t.Fatalf("PublishedAt = %d, want the current tick %d", doc.PublishedAt, d.Now())
	}
	entry, ok := d.Entry(issuer)
	if !ok {
		t.Fatalf("Entry(%q) not found", issuer)
	}
	if entry.State != impl.EntryWarm || entry.Version != 1 {
		t.Fatalf("entry = %+v, want a warm version 1 entry", entry)
	}
	if err := d.AdvanceTicks(2); err != nil {
		t.Fatalf("AdvanceTicks failed: %v", err)
	}
	if age, err := d.Age(issuer); err != nil || age != 2 {
		t.Fatalf("Age() = %d, %v, want 2", age, err)
	}
	second := publishTestMetadata(t, d, issuer, "https://idp.example.com/jwks-2", "https://idp.example.com/auth-2")
	if second.Version != 2 || second.PublishedAt != 2 {
		t.Fatalf("second document = %+v, want version 2 published at tick 2", second)
	}
}

func TestResolveServesWarmDocument(t *testing.T) {
	d := impl.NewDiscoveryDirectory(testDirectoryPolicy())
	issuer := "https://idp.example.com"
	admitTestIssuer(t, d, issuer, "tenant-a")
	publishTestMetadata(t, d, issuer, "https://idp.example.com/jwks", "https://idp.example.com/auth")
	resolution, err := d.Resolve(issuer)
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if resolution.Document.Version != 1 || resolution.Document.JWKSURI != "https://idp.example.com/jwks" {
		t.Fatalf("resolution = %+v, want the current document", resolution)
	}
	if resolution.Freshness != impl.FreshnessFresh || resolution.AgeTicks != 0 {
		t.Fatalf("resolution = %+v, want a fresh document at age 0", resolution)
	}
	if resolution.Checks < 1 || resolution.Checks > testDirectoryPolicy().MaxMetadataChecks {
		t.Fatalf("Checks = %d, want 1..%d", resolution.Checks, testDirectoryPolicy().MaxMetadataChecks)
	}
	if _, err := d.Resolve("https://ghost.example.com"); !errors.Is(err, impl.ErrIssuerUnknown) {
		t.Fatalf("unknown issuer error = %v, want ErrIssuerUnknown", err)
	}
	admitTestIssuer(t, d, "https://unpublished.example.com", "tenant-a")
	if _, err := d.Resolve("https://unpublished.example.com"); !errors.Is(err, impl.ErrMetadataMissing) {
		t.Fatalf("unpublished issuer error = %v, want ErrMetadataMissing", err)
	}
}

func TestStaleEntryServedWithinGrace(t *testing.T) {
	d := impl.NewDiscoveryDirectory(testDirectoryPolicy())
	issuer := "https://idp.example.com"
	admitTestIssuer(t, d, issuer, "tenant-a")
	publishTestMetadata(t, d, issuer, "https://idp.example.com/jwks", "https://idp.example.com/auth")
	if err := d.AdvanceTicks(6); err != nil {
		t.Fatalf("AdvanceTicks failed: %v", err)
	}
	entry, ok := d.Entry(issuer)
	if !ok {
		t.Fatalf("Entry(%q) not found", issuer)
	}
	if entry.State != impl.EntryStale {
		t.Fatalf("entry state = %q, want %q at age 6", entry.State, impl.EntryStale)
	}
	resolution, err := d.Resolve(issuer)
	if err != nil {
		t.Fatalf("Resolve within the stale grace failed: %v", err)
	}
	if resolution.Freshness != impl.FreshnessStale || resolution.AgeTicks != 6 {
		t.Fatalf("resolution = %+v, want a stale document at age 6", resolution)
	}
	if resolution.Checks < 1 || resolution.Checks > testDirectoryPolicy().MaxMetadataChecks {
		t.Fatalf("Checks = %d, want 1..%d", resolution.Checks, testDirectoryPolicy().MaxMetadataChecks)
	}
}

func TestExpiredEntryRejectedUntilRepublish(t *testing.T) {
	d := impl.NewDiscoveryDirectory(testDirectoryPolicy())
	issuer := "https://idp.example.com"
	admitTestIssuer(t, d, issuer, "tenant-a")
	publishTestMetadata(t, d, issuer, "https://idp.example.com/jwks", "https://idp.example.com/auth")
	if err := d.AdvanceTicks(9); err != nil {
		t.Fatalf("AdvanceTicks failed: %v", err)
	}
	if _, err := d.Resolve(issuer); !errors.Is(err, impl.ErrMetadataExpired) {
		t.Fatalf("expired resolution error = %v, want ErrMetadataExpired", err)
	}
	entry, ok := d.Entry(issuer)
	if !ok {
		t.Fatalf("Entry(%q) not found", issuer)
	}
	if entry.State != impl.EntryExpired {
		t.Fatalf("entry state = %q, want %q at age 9", entry.State, impl.EntryExpired)
	}
	doc := publishTestMetadata(t, d, issuer, "https://idp.example.com/jwks-2", "https://idp.example.com/auth-2")
	if doc.Version != 2 || doc.PublishedAt != 9 {
		t.Fatalf("republished document = %+v, want version 2 at tick 9", doc)
	}
	resolution, err := d.Resolve(issuer)
	if err != nil {
		t.Fatalf("Resolve after republication failed: %v", err)
	}
	if resolution.Document.Version != 2 || resolution.Freshness != impl.FreshnessFresh {
		t.Fatalf("resolution = %+v, want a fresh version 2 document", resolution)
	}
}

func TestRefreshLeaseCoalescesSameGeneration(t *testing.T) {
	d := impl.NewDiscoveryDirectory(testDirectoryPolicy())
	issuer := "https://idp.example.com"
	admitTestIssuer(t, d, issuer, "tenant-a")
	publishTestMetadata(t, d, issuer, "https://idp.example.com/jwks", "https://idp.example.com/auth")
	lease := acquireTestRefresh(t, d, issuer, 1)
	if lease.ID == "" || lease.State != impl.LeaseHeld || lease.ObservedVersion != 1 {
		t.Fatalf("lease = %+v, want a held lease of version 1", lease)
	}
	if _, err := d.AcquireRefresh(issuer, 1); !errors.Is(err, impl.ErrRefreshInFlight) {
		t.Fatalf("second AcquireRefresh error = %v, want ErrRefreshInFlight", err)
	}
	outstanding, err := d.OutstandingRefresh(issuer)
	if err != nil {
		t.Fatalf("OutstandingRefresh failed: %v", err)
	}
	if outstanding != 1 || d.ActiveRefreshLeases() != 1 {
		t.Fatalf("outstanding = %d active = %d, want one held lease", outstanding, d.ActiveRefreshLeases())
	}
	if err := d.AbandonRefresh(lease.ID); err != nil {
		t.Fatalf("AbandonRefresh failed: %v", err)
	}
	again := acquireTestRefresh(t, d, issuer, 1)
	if again.State != impl.LeaseHeld {
		t.Fatalf("lease after abandoning = %+v, want a new held lease", again)
	}
	if stats := d.Stats(); stats.Coalesced != 1 {
		t.Fatalf("Stats() = %+v, want one coalesced refresh", stats)
	}
}

func TestCommitRefreshAdvancesVersion(t *testing.T) {
	d := impl.NewDiscoveryDirectory(testDirectoryPolicy())
	issuer := "https://idp.example.com"
	admitTestIssuer(t, d, issuer, "tenant-a")
	publishTestMetadata(t, d, issuer, "https://idp.example.com/jwks", "https://idp.example.com/auth")
	lease := acquireTestRefresh(t, d, issuer, 1)
	doc, err := d.CommitRefresh(lease.ID, "https://idp.example.com/jwks-2")
	if err != nil {
		t.Fatalf("CommitRefresh failed: %v", err)
	}
	if doc.Version != 2 || doc.JWKSURI != "https://idp.example.com/jwks-2" {
		t.Fatalf("document = %+v, want version 2 with the new key set URI", doc)
	}
	committed, ok := d.RefreshLease(lease.ID)
	if !ok || committed.State != impl.LeaseCommitted {
		t.Fatalf("lease = %+v, want it committed", committed)
	}
	if d.ActiveRefreshLeases() != 0 {
		t.Fatalf("ActiveRefreshLeases() = %d, want 0", d.ActiveRefreshLeases())
	}
	resolution, err := d.Resolve(issuer)
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if resolution.Document.Version != 2 || resolution.Document.JWKSURI != "https://idp.example.com/jwks-2" {
		t.Fatalf("resolution = %+v, want the committed version 2 document", resolution)
	}
	if stats := d.Stats(); stats.Refreshes != 1 {
		t.Fatalf("Stats() = %+v, want one refresh", stats)
	}
}

func TestCommitSupersededLeaseRejected(t *testing.T) {
	d := impl.NewDiscoveryDirectory(testDirectoryPolicy())
	issuer := "https://idp.example.com"
	admitTestIssuer(t, d, issuer, "tenant-a")
	publishTestMetadata(t, d, issuer, "https://idp.example.com/jwks", "https://idp.example.com/auth")
	lease := acquireTestRefresh(t, d, issuer, 1)
	publishTestMetadata(t, d, issuer, "https://idp.example.com/jwks-2", "https://idp.example.com/auth-2")
	if _, err := d.CommitRefresh(lease.ID, "https://idp.example.com/jwks-3"); !errors.Is(err, impl.ErrRefreshSuperseded) {
		t.Fatalf("superseded commit error = %v, want ErrRefreshSuperseded", err)
	}
	superseded, ok := d.RefreshLease(lease.ID)
	if !ok || superseded.State != impl.LeaseSuperseded {
		t.Fatalf("lease = %+v, want it superseded", superseded)
	}
	if version, err := d.Version(issuer); err != nil || version != 2 {
		t.Fatalf("Version() = %d, %v, want 2", version, err)
	}
	outstanding, err := d.OutstandingRefresh(issuer)
	if err != nil {
		t.Fatalf("OutstandingRefresh failed: %v", err)
	}
	if outstanding != 0 {
		t.Fatalf("OutstandingRefresh() = %d, want 0", outstanding)
	}
}

func TestAbandonRefreshReleasesGeneration(t *testing.T) {
	d := impl.NewDiscoveryDirectory(testDirectoryPolicy())
	issuer := "https://idp.example.com"
	admitTestIssuer(t, d, issuer, "tenant-a")
	publishTestMetadata(t, d, issuer, "https://idp.example.com/jwks", "https://idp.example.com/auth")
	lease := acquireTestRefresh(t, d, issuer, 1)
	if err := d.AbandonRefresh(lease.ID); err != nil {
		t.Fatalf("AbandonRefresh failed: %v", err)
	}
	abandoned, ok := d.RefreshLease(lease.ID)
	if !ok || abandoned.State != impl.LeaseAbandoned {
		t.Fatalf("lease = %+v, want it abandoned", abandoned)
	}
	if err := d.AbandonRefresh(lease.ID); !errors.Is(err, impl.ErrLeaseClosed) {
		t.Fatalf("second AbandonRefresh error = %v, want ErrLeaseClosed", err)
	}
	outstanding, err := d.OutstandingRefresh(issuer)
	if err != nil {
		t.Fatalf("OutstandingRefresh failed: %v", err)
	}
	if outstanding != 0 || d.ActiveRefreshLeases() != 0 {
		t.Fatalf("outstanding = %d active = %d, want none after abandoning", outstanding, d.ActiveRefreshLeases())
	}
	if stats := d.Stats(); stats.Abandoned != 1 {
		t.Fatalf("Stats() = %+v, want one abandoned refresh", stats)
	}
	if next := acquireTestRefresh(t, d, issuer, 1); next.State != impl.LeaseHeld {
		t.Fatalf("lease after abandoning = %+v, want a held lease", next)
	}
}

func TestRetractIssuerStopsResolveAndRefresh(t *testing.T) {
	d := impl.NewDiscoveryDirectory(testDirectoryPolicy())
	issuer := "https://idp.example.com"
	admitTestIssuer(t, d, issuer, "tenant-a")
	publishTestMetadata(t, d, issuer, "https://idp.example.com/jwks", "https://idp.example.com/auth")
	lease := acquireTestRefresh(t, d, issuer, 1)
	if err := d.RetractIssuer(issuer, "signing key compromised"); err != nil {
		t.Fatalf("RetractIssuer failed: %v", err)
	}
	entry, ok := d.Entry(issuer)
	if !ok || entry.State != impl.EntryRetracted {
		t.Fatalf("entry = %+v, want a retracted issuer", entry)
	}
	if _, err := d.Resolve(issuer); !errors.Is(err, impl.ErrIssuerRetracted) {
		t.Fatalf("Resolve after retraction error = %v, want ErrIssuerRetracted", err)
	}
	if _, err := d.AcquireRefresh(issuer, 1); !errors.Is(err, impl.ErrIssuerRetracted) {
		t.Fatalf("AcquireRefresh after retraction error = %v, want ErrIssuerRetracted", err)
	}
	if _, err := d.CommitRefresh(lease.ID, "https://idp.example.com/jwks-3"); !errors.Is(err, impl.ErrIssuerRetracted) {
		t.Fatalf("CommitRefresh after retraction error = %v, want ErrIssuerRetracted", err)
	}
	if err := d.RetractIssuer(issuer, "second attempt"); !errors.Is(err, impl.ErrIssuerRetracted) {
		t.Fatalf("second RetractIssuer error = %v, want ErrIssuerRetracted", err)
	}
}

func TestIssuerQuotaReleasesOnRetraction(t *testing.T) {
	policy := testDirectoryPolicy()
	policy.MaxIssuers = 2
	d := impl.NewDiscoveryDirectory(policy)
	first := admitTestIssuer(t, d, "https://a.example.com", "tenant-a")
	admitTestIssuer(t, d, "https://b.example.com", "tenant-a")
	if _, err := d.AdmitIssuer("https://c.example.com", "tenant-a"); !errors.Is(err, impl.ErrIssuerCap) {
		t.Fatalf("third AdmitIssuer error = %v, want ErrIssuerCap", err)
	}
	if err := d.RetractIssuer(first.Issuer, "tenant offboarded"); err != nil {
		t.Fatalf("RetractIssuer failed: %v", err)
	}
	admitTestIssuer(t, d, "https://c.example.com", "tenant-a")
	entries := d.Entries()
	if len(entries) != 3 {
		t.Fatalf("Entries() = %+v, want three retained issuer records", entries)
	}
	issuers, err := d.AudienceIssuers("tenant-a")
	if err != nil {
		t.Fatalf("AudienceIssuers failed: %v", err)
	}
	if len(issuers) != 2 {
		t.Fatalf("AudienceIssuers(tenant-a) = %+v, want two live issuers after retraction", issuers)
	}
}

func TestAudienceIndexReconciles(t *testing.T) {
	d := impl.NewDiscoveryDirectory(testDirectoryPolicy())
	admitTestIssuer(t, d, "https://a.example.com", "tenant-a")
	admitTestIssuer(t, d, "https://b.example.com", "tenant-a")
	admitTestIssuer(t, d, "https://c.example.com", "tenant-b")
	first, err := d.AudienceIssuers("tenant-a")
	if err != nil {
		t.Fatalf("AudienceIssuers(tenant-a) failed: %v", err)
	}
	if len(first) != 2 || first[0].Issuer != "https://a.example.com" || first[1].Issuer != "https://b.example.com" {
		t.Fatalf("AudienceIssuers(tenant-a) = %+v, want a.example then b.example", first)
	}
	second, err := d.AudienceIssuers("tenant-b")
	if err != nil {
		t.Fatalf("AudienceIssuers(tenant-b) failed: %v", err)
	}
	if len(second) != 1 || second[0].Issuer != "https://c.example.com" {
		t.Fatalf("AudienceIssuers(tenant-b) = %+v, want c.example", second)
	}
	empty, err := d.AudienceIssuers("tenant-c")
	if err != nil {
		t.Fatalf("AudienceIssuers(tenant-c) failed: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("AudienceIssuers(tenant-c) = %+v, want none", empty)
	}
	if _, err := d.AudienceIssuers(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty audience error = %v, want ErrInvalidArgument", err)
	}
	if err := d.RetractIssuer("https://a.example.com", "retired"); err != nil {
		t.Fatalf("RetractIssuer failed: %v", err)
	}
	after, err := d.AudienceIssuers("tenant-a")
	if err != nil {
		t.Fatalf("AudienceIssuers after retraction failed: %v", err)
	}
	if len(after) != 1 || after[0].Issuer != "https://b.example.com" {
		t.Fatalf("AudienceIssuers after retraction = %+v, want b.example only", after)
	}
}

func TestExportDirectoryLoadRestoresTicks(t *testing.T) {
	d := impl.NewDiscoveryDirectory(testDirectoryPolicy())
	issuer := "https://idp.example.com"
	admitTestIssuer(t, d, issuer, "tenant-a")
	publishTestMetadata(t, d, issuer, "https://idp.example.com/jwks", "https://idp.example.com/auth")
	if err := d.AdvanceTicks(4); err != nil {
		t.Fatalf("AdvanceTicks failed: %v", err)
	}
	lease := acquireTestRefresh(t, d, issuer, 1)
	if _, err := d.CommitRefresh(lease.ID, "https://idp.example.com/jwks-2"); err != nil {
		t.Fatalf("CommitRefresh failed: %v", err)
	}
	if err := d.AdvanceTicks(2); err != nil {
		t.Fatalf("AdvanceTicks failed: %v", err)
	}
	data, err := d.ExportDirectory()
	if err != nil {
		t.Fatalf("ExportDirectory failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportDirectory returned an empty directory")
	}

	loaded := impl.NewDiscoveryDirectory(impl.Policy{})
	if err := loaded.LoadDirectory(data); err != nil {
		t.Fatalf("LoadDirectory failed: %v", err)
	}
	if got := loaded.Policy(); got != testDirectoryPolicy() {
		t.Fatalf("loaded Policy() = %+v, want %+v", got, testDirectoryPolicy())
	}
	if loaded.Now() != 6 {
		t.Fatalf("loaded Now() = %d, want 6", loaded.Now())
	}
	version, err := loaded.Version(issuer)
	if err != nil || version != 2 {
		t.Fatalf("loaded Version() = %d, %v, want 2", version, err)
	}
	age, err := loaded.Age(issuer)
	if err != nil || age != 2 {
		t.Fatalf("loaded Age() = %d, %v, want 2", age, err)
	}
	resolution, err := loaded.Resolve(issuer)
	if err != nil {
		t.Fatalf("Resolve after LoadDirectory failed: %v", err)
	}
	if resolution.Document.JWKSURI != "https://idp.example.com/jwks-2" || resolution.AgeTicks != 2 {
		t.Fatalf("resolution = %+v, want the restored version 2 document at age 2", resolution)
	}
	next := acquireTestRefresh(t, loaded, issuer, 2)
	if _, err := loaded.CommitRefresh(next.ID, "https://idp.example.com/jwks-3"); err != nil {
		t.Fatalf("CommitRefresh after LoadDirectory failed: %v", err)
	}
	if version, err := loaded.Version(issuer); err != nil || version != 3 {
		t.Fatalf("Version() after commit = %d, %v, want 3", version, err)
	}
}

func TestLoadDirectoryRejectsMalformed(t *testing.T) {
	d := impl.NewDiscoveryDirectory(testDirectoryPolicy())
	issuer := "https://idp.example.com"
	admitTestIssuer(t, d, issuer, "tenant-a")
	publishTestMetadata(t, d, issuer, "https://idp.example.com/jwks", "https://idp.example.com/auth")
	payloads := [][]byte{
		nil,
		[]byte(""),
		[]byte("{"),
		[]byte("null"),
		[]byte(`{"Policy":{}}`),
	}
	for i, payload := range payloads {
		if err := d.LoadDirectory(payload); !errors.Is(err, impl.ErrBadDirectory) {
			t.Fatalf("case %d: LoadDirectory error = %v, want ErrBadDirectory", i, err)
		}
	}
	if version, err := d.Version(issuer); err != nil || version != 1 {
		t.Fatalf("Version() after rejected loads = %d, %v, want 1", version, err)
	}
	if _, err := d.Resolve(issuer); err != nil {
		t.Fatalf("Resolve after rejected loads failed: %v", err)
	}
}

func TestConcurrentRefreshDistinctIssuers(t *testing.T) {
	policy := testDirectoryPolicy()
	policy.MaxIssuers = 8
	policy.MaxRefreshLeases = 8
	d := impl.NewDiscoveryDirectory(policy)
	issuers := make([]string, 8)
	leases := make([]impl.RefreshLease, 8)
	for i := range issuers {
		issuers[i] = fmt.Sprintf("https://issuer-%d.example", i)
		admitTestIssuer(t, d, issuers[i], "tenant-a")
		publishTestMetadata(t, d, issuers[i], "https://issuer.example/jwks", "https://issuer.example/auth")
		leases[i] = acquireTestRefresh(t, d, issuers[i], 1)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(leases))
	for i, lease := range leases {
		i, lease := i, lease
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := d.CommitRefresh(lease.ID, fmt.Sprintf("https://issuer-%d.example/jwks-2", i)); err != nil {
				failures <- err
			}
		}()
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("concurrent refresh on a distinct issuer failed: %v", err)
	}
	if stats := d.Stats(); stats.Refreshes != 8 {
		t.Fatalf("Stats() = %+v, want eight refreshes", stats)
	}
	if d.ActiveRefreshLeases() != 0 {
		t.Fatalf("ActiveRefreshLeases() = %d, want 0", d.ActiveRefreshLeases())
	}
	for i, issuer := range issuers {
		entry, ok := d.Entry(issuer)
		if !ok || entry.Version != 2 || entry.State != impl.EntryWarm {
			t.Fatalf("issuer %d entry = %+v, want a warm version 2 entry", i, entry)
		}
	}
}

func TestWideDirectoryMeetsResolveBudget(t *testing.T) {
	const checkBudget = 3
	for _, total := range []int{50000, 100000} {
		policy := impl.Policy{
			FreshTicks:        1000000,
			StaleGraceTicks:   100,
			MaxIssuers:        total,
			MaxRefreshLeases:  total,
			MaxMetadataChecks: checkBudget,
		}
		d := impl.NewDiscoveryDirectory(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		issuers := make([]string, 0, total)
		for i := 0; i < total; i++ {
			issuer := fmt.Sprintf("https://issuer-%06d.example", i)
			admitTestIssuer(t, d, issuer, "wide-tenant")
			publishTestMetadata(t, d, issuer, "https://issuer.example/jwks", "https://issuer.example/auth")
			issuers = append(issuers, issuer)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 72<<20 {
			t.Fatalf("%d issuers use %d bytes, want at most 72 MiB", total, used)
		}

		const probes = 2000
		latencies := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			issuer := issuers[(i*7919)%total]
			start := time.Now()
			resolution, err := d.Resolve(issuer)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("Resolve on a wide directory failed: %v", err)
			}
			if resolution.Checks < 1 || resolution.Checks > checkBudget {
				t.Fatalf("Checks = %d, want 1..%d", resolution.Checks, checkBudget)
			}
			latencies = append(latencies, elapsed)
		}
		sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
		p99 := latencies[len(latencies)*99/100-1]
		if p99 > 700*time.Microsecond {
			t.Fatalf("%d issuers p99 resolve = %v, want at most 700us", total, p99)
		}
		if stats := d.Stats(); stats.Issuers != total || stats.Warm != total {
			t.Fatalf("Stats() = %+v, want %d warm issuers", stats, total)
		}
	}
}
