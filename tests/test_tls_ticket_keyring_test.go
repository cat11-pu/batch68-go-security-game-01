package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-infra-tls-ticket-keyring"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxKeys:    6,
		MaxOverlap: 2,
		MaxTickets: 24,
		SealBatch:  2,
		MaxScan:    16,
	}
}

func newRing(t *testing.T) *impl.TLSTicketKeyring {
	t.Helper()
	return impl.NewTLSTicketKeyring(testConfig())
}

func mustRotate(t *testing.T, ring *impl.TLSTicketKeyring, secret string) impl.RotateReceipt {
	t.Helper()
	receipt, err := ring.RotateKey(secret)
	if err != nil {
		t.Fatalf("RotateKey(%s): %v", secret, err)
	}
	checkScanned(t, receipt.Scanned, ring.Config().MaxScan)
	return receipt
}

func mustIssue(t *testing.T, ring *impl.TLSTicketKeyring, session string, keyGeneration uint64) impl.TicketReceipt {
	t.Helper()
	receipt, err := ring.IssueTicket(session, keyGeneration)
	if err != nil {
		t.Fatalf("IssueTicket(%s, %d): %v", session, keyGeneration, err)
	}
	checkScanned(t, receipt.Scanned, ring.Config().MaxScan)
	return receipt
}

func mustResume(t *testing.T, ring *impl.TLSTicketKeyring, ticket string, keyGeneration uint64) impl.SessionReceipt {
	t.Helper()
	receipt, err := ring.ResumeSession(ticket, keyGeneration)
	if err != nil {
		t.Fatalf("ResumeSession(%s, %d): %v", ticket, keyGeneration, err)
	}
	return receipt
}

func mustDecrypt(t *testing.T, ring *impl.TLSTicketKeyring, ticket string, keyGeneration uint64) impl.DecryptReceipt {
	t.Helper()
	receipt, err := ring.DecryptTicket(ticket, keyGeneration)
	if err != nil {
		t.Fatalf("DecryptTicket(%s, %d): %v", ticket, keyGeneration, err)
	}
	checkScanned(t, receipt.Scanned, ring.Config().MaxScan)
	return receipt
}

func checkScanned(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation inspected %d entries, want between 1 and %d", scanned, max)
	}
}

func wantNames(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewKeyringReportsEmptyState(t *testing.T) {
	ring := impl.NewTLSTicketKeyring(testConfig())
	if got := ring.Config(); got != testConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testConfig())
	}
	if got := ring.KeyringGeneration(); got != 0 {
		t.Fatalf("KeyringGeneration() = %d, want 0", got)
	}
	if view, ok := ring.ActiveKey(); ok || view.Generation != 0 {
		t.Fatalf("ActiveKey() = %+v/%v, want no active key", view, ok)
	}
	if view, ok := ring.Key(1); ok || view.Generation != 0 {
		t.Fatalf("Key(1) = %+v/%v, want an unknown key", view, ok)
	}
	if got := ring.Keys(); len(got) != 0 {
		t.Fatalf("Keys() = %+v, want none", got)
	}
	if got := ring.Tickets(); len(got) != 0 {
		t.Fatalf("Tickets() = %v, want none", got)
	}
	if got := ring.OpenTickets(); len(got) != 0 {
		t.Fatalf("OpenTickets() = %v, want none", got)
	}
	if got := ring.TicketCount(); got != 0 {
		t.Fatalf("TicketCount() = %d, want 0", got)
	}
	if view, ok := ring.Ticket("t-001"); ok || view.ID != "" {
		t.Fatalf("Ticket(t-001) = %+v/%v, want an unknown ticket", view, ok)
	}
	if got := ring.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want the zero shape", got)
	}
	if got := ring.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := ring.LastRotate(); got.Generation != 0 || got.Revision != 0 || len(got.Retired) != 0 {
		t.Fatalf("LastRotate() = %+v, want zero", got)
	}
	if got := ring.LastSeal(); got.Before != 0 || got.Revision != 0 || len(got.Sealed) != 0 {
		t.Fatalf("LastSeal() = %+v, want zero", got)
	}
	if got := ring.LastTicket(); got != (impl.TicketReceipt{}) {
		t.Fatalf("LastTicket() = %+v, want zero", got)
	}
	if got := ring.LastResume(); got != (impl.SessionReceipt{}) {
		t.Fatalf("LastResume() = %+v, want zero", got)
	}
	if got := ring.LastDecrypt(); got != (impl.DecryptReceipt{}) {
		t.Fatalf("LastDecrypt() = %+v, want zero", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate() on an empty keyring: %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	ring := newRing(t)
	mustRotate(t, ring, "secret-1")
	mustRotate(t, ring, "secret-2")
	rejections := 0
	for _, patch := range []func(*impl.Config){
		func(c *impl.Config) { c.MaxKeys = 0 },
		func(c *impl.Config) { c.MaxOverlap = 0 },
		func(c *impl.Config) { c.MaxTickets = 0 },
		func(c *impl.Config) { c.SealBatch = 0 },
		func(c *impl.Config) { c.MaxScan = -1 },
	} {
		bad := testConfig()
		patch(&bad)
		if err := ring.Configure(bad); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", bad, err)
		}
		rejections++
	}
	if got := ring.Config(); got != testConfig() {
		t.Fatalf("Config() after rejected bounds = %+v, want the original", got)
	}
	if got := ring.KeyringGeneration(); got != 2 {
		t.Fatalf("KeyringGeneration() = %d, want rejected bounds to leave it at 2", got)
	}
	if got := ring.Stats().Rejected; got != int64(rejections) {
		t.Fatalf("Stats().Rejected = %d, want %d", got, rejections)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureAcceptsWiderBounds(t *testing.T) {
	ring := newRing(t)
	wide := impl.Config{
		MaxKeys:    12,
		MaxOverlap: 3,
		MaxTickets: 48,
		SealBatch:  4,
		MaxScan:    32,
	}
	if err := ring.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := ring.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	for i := 1; i <= 3; i++ {
		mustRotate(t, ring, fmt.Sprintf("secret-%d", i))
	}
	mustIssue(t, ring, "sess-a", 3)
	if got := ring.KeyringGeneration(); got != 3 {
		t.Fatalf("KeyringGeneration() = %d, want 3", got)
	}
	if got := ring.TicketCount(); got != 1 {
		t.Fatalf("TicketCount() = %d, want 1", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRotateKeysRetainsOverlap(t *testing.T) {
	ring := newRing(t)
	first := mustRotate(t, ring, "secret-1")
	first.Scanned = 0
	if first.Generation != 1 || first.Previous != 0 || first.Keys != 1 || first.Revision != 1 ||
		len(first.Retired) != 0 || len(first.Sealed) != 0 {
		t.Fatalf("RotateKey(secret-1) = %+v, want the first generation", first)
	}
	if view, ok := ring.ActiveKey(); !ok || view != (impl.KeyView{Generation: 1, Status: "active", Tickets: 0, Resumed: 0, Revision: 1}) {
		t.Fatalf("ActiveKey() = %+v/%v, want the first active key", view, ok)
	}
	second := mustRotate(t, ring, "secret-2")
	second.Scanned = 0
	if second.Generation != 2 || second.Previous != 1 || second.Keys != 2 || second.Revision != 2 ||
		!slices.Equal(second.Retired, []uint64{1}) || len(second.Sealed) != 0 {
		t.Fatalf("RotateKey(secret-2) = %+v, want the first key retired", second)
	}
	if view, ok := ring.Key(1); !ok || view != (impl.KeyView{Generation: 1, Status: "retired", Tickets: 0, Resumed: 0, Revision: 2}) {
		t.Fatalf("Key(1) = %+v/%v, want the retired key", view, ok)
	}
	if view, ok := ring.Key(2); !ok || view != (impl.KeyView{Generation: 2, Status: "active", Tickets: 0, Resumed: 0, Revision: 2}) {
		t.Fatalf("Key(2) = %+v/%v, want the active key", view, ok)
	}
	if got := ring.Keys(); len(got) != 2 || got[0].Generation != 1 || got[1].Generation != 2 {
		t.Fatalf("Keys() = %+v, want both generations in order", got)
	}
	if got := ring.Summary(); got != (impl.Summary{Keys: 2, Active: 2, Retired: 1, Sealed: 0, Tickets: 0, Resumed: 0, Revision: 2}) {
		t.Fatalf("Summary() = %+v, want one retired key", got)
	}
	if got := ring.Stats().Rotations; got != 2 {
		t.Fatalf("Stats().Rotations = %d, want 2", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestIssueAndResumeTicket(t *testing.T) {
	ring := newRing(t)
	mustRotate(t, ring, "secret-1")
	issued := mustIssue(t, ring, "sess-a", 1)
	issued.Scanned = 0
	if issued != (impl.TicketReceipt{ID: "t-001", Session: "sess-a", KeyGeneration: 1, Tickets: 1, Revision: 2}) {
		t.Fatalf("IssueTicket(sess-a) = %+v, want the first ticket", issued)
	}
	view, ok := ring.Ticket("t-001")
	if !ok || view != (impl.TicketView{ID: "t-001", Session: "sess-a", KeyGeneration: 1, Consumed: false, ResumedAt: 0, Revision: 2}) {
		t.Fatalf("Ticket(t-001) = %+v/%v, want the open ticket", view, ok)
	}
	resumed := mustResume(t, ring, "t-001", 1)
	if resumed != (impl.SessionReceipt{Ticket: "t-001", Session: "sess-a", KeyGeneration: 1, Resumes: 1, Revision: 3}) {
		t.Fatalf("ResumeSession(t-001) = %+v, want one resumption", resumed)
	}
	view, ok = ring.Ticket("t-001")
	if !ok || view.Consumed != true || view.ResumedAt != 3 || view.Revision != 3 {
		t.Fatalf("Ticket(t-001) after the resumption = %+v/%v, want it consumed", view, ok)
	}
	if got := ring.TicketCount(); got != 1 {
		t.Fatalf("TicketCount() = %d, want 1", got)
	}
	wantNames(t, "OpenTickets()", ring.OpenTickets(), nil)
	if view, ok := ring.Key(1); !ok || view != (impl.KeyView{Generation: 1, Status: "active", Tickets: 1, Resumed: 1, Revision: 3}) {
		t.Fatalf("Key(1) = %+v/%v, want one issued and one resumed ticket", view, ok)
	}
	stats := ring.Stats()
	if stats.Tickets != 1 || stats.Live != 0 || stats.Resumes != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want one ticket and one resumption", stats)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestIssueAfterRotationUsesActiveKey(t *testing.T) {
	ring := newRing(t)
	mustRotate(t, ring, "secret-1")
	mustIssue(t, ring, "sess-a", 1)
	mustRotate(t, ring, "secret-2")
	issued := mustIssue(t, ring, "sess-b", 2)
	issued.Scanned = 0
	if issued != (impl.TicketReceipt{ID: "t-002", Session: "sess-b", KeyGeneration: 2, Tickets: 2, Revision: 4}) {
		t.Fatalf("IssueTicket(sess-b) = %+v, want a ticket under the second key", issued)
	}
	mustResume(t, ring, "t-002", 2)
	wantNames(t, "OpenTickets()", ring.OpenTickets(), []string{"t-001"})
	if view, ok := ring.Key(1); !ok || view != (impl.KeyView{Generation: 1, Status: "retired", Tickets: 1, Resumed: 0, Revision: 3}) {
		t.Fatalf("Key(1) = %+v/%v, want the retired key with one open ticket", view, ok)
	}
	if view, ok := ring.Key(2); !ok || view != (impl.KeyView{Generation: 2, Status: "active", Tickets: 1, Resumed: 1, Revision: 5}) {
		t.Fatalf("Key(2) = %+v/%v, want the active key with one resumption", view, ok)
	}
	stats := ring.Stats()
	if stats.Tickets != 2 || stats.Live != 1 || stats.Resumes != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want two tickets and one resumption", stats)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestDecryptRetiredTicketWithinOverlap(t *testing.T) {
	ring := newRing(t)
	mustRotate(t, ring, "secret-1")
	mustIssue(t, ring, "sess-a", 1)
	mustRotate(t, ring, "secret-2")
	mustRotate(t, ring, "secret-3")
	decrypted := mustDecrypt(t, ring, "t-001", 1)
	decrypted.Scanned = 0
	if decrypted.Ticket != "t-001" || decrypted.Session != "sess-a" || decrypted.KeyGeneration != 1 ||
		decrypted.Status != "retired" || decrypted.Decrypts != 1 {
		t.Fatalf("DecryptTicket(t-001) = %+v, want the retired key within the overlap", decrypted)
	}
	if got := ring.KeyringGeneration(); got != 3 {
		t.Fatalf("KeyringGeneration() = %d, want the decryption to leave it at 3", got)
	}
	wantNames(t, "OpenTickets()", ring.OpenTickets(), []string{"t-001"})
	stats := ring.Stats()
	if stats.Decrypts != 1 || stats.Live != 1 || stats.Sealed != 0 {
		t.Fatalf("Stats() = %+v, want one decryption and no sealed key", stats)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectEmptyAndUnknownTickets(t *testing.T) {
	ring := newRing(t)
	if _, err := ring.RotateKey(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("RotateKey with an empty secret = %v, want ErrArgument", err)
	}
	mustRotate(t, ring, "secret-1")
	if _, err := ring.IssueTicket("", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("IssueTicket with an empty session = %v, want ErrArgument", err)
	}
	if _, err := ring.IssueTicket("sess-a", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("IssueTicket at generation zero = %v, want ErrArgument", err)
	}
	if _, err := ring.IssueTicket("sess-a", 2); !errors.Is(err, impl.ErrKeyGeneration) {
		t.Fatalf("IssueTicket under an inactive generation = %v, want ErrKeyGeneration", err)
	}
	if _, err := ring.ResumeSession("", 1); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("ResumeSession with an empty ticket = %v, want ErrArgument", err)
	}
	if _, err := ring.ResumeSession("t-999", 1); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("ResumeSession for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	if _, err := ring.DecryptTicket("t-999", 1); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("DecryptTicket for an unknown ticket = %v, want ErrUnknownTicket", err)
	}
	if _, err := ring.SealKeys(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SealKeys(before 0) = %v, want ErrArgument", err)
	}
	if _, err := ring.SealKeys(5); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SealKeys past the active generation = %v, want ErrArgument", err)
	}
	if got := ring.Stats().Rejected; got != 9 {
		t.Fatalf("Stats().Rejected = %d, want 9", got)
	}
	if got := ring.KeyringGeneration(); got != 1 {
		t.Fatalf("KeyringGeneration() = %d, want rejected calls to leave it at 1", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectConsumedAndMismatchedTickets(t *testing.T) {
	ring := newRing(t)
	mustRotate(t, ring, "secret-1")
	mustIssue(t, ring, "sess-a", 1)
	mustResume(t, ring, "t-001", 1)
	if _, err := ring.ResumeSession("t-001", 1); !errors.Is(err, impl.ErrTicketConsumed) {
		t.Fatalf("repeated ResumeSession = %v, want ErrTicketConsumed", err)
	}
	mustIssue(t, ring, "sess-b", 1)
	if _, err := ring.ResumeSession("t-002", 2); !errors.Is(err, impl.ErrTicketGeneration) {
		t.Fatalf("ResumeSession under another generation = %v, want ErrTicketGeneration", err)
	}
	if _, err := ring.DecryptTicket("t-002", 2); !errors.Is(err, impl.ErrTicketGeneration) {
		t.Fatalf("DecryptTicket under another generation = %v, want ErrTicketGeneration", err)
	}
	if view, ok := ring.Ticket("t-002"); !ok || view.Consumed {
		t.Fatalf("Ticket(t-002) = %+v/%v, want it still open", view, ok)
	}
	if got := ring.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if got := ring.Stats().Resumes; got != 1 {
		t.Fatalf("Stats().Resumes = %d, want 1", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectSealBoundsAndKeySlots(t *testing.T) {
	ring := impl.NewTLSTicketKeyring(impl.Config{
		MaxKeys:    1,
		MaxOverlap: 1,
		MaxTickets: 8,
		SealBatch:  1,
		MaxScan:    16,
	})
	mustRotate(t, ring, "secret-1")
	if _, err := ring.RotateKey("secret-2"); !errors.Is(err, impl.ErrKeyLimit) {
		t.Fatalf("RotateKey with a full ring = %v, want ErrKeyLimit", err)
	}
	if _, err := ring.SealKeys(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SealKeys(before 0) = %v, want ErrArgument", err)
	}
	if _, err := ring.SealKeys(2); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("SealKeys past the active generation = %v, want ErrArgument", err)
	}
	report, err := ring.SealKeys(1)
	if err != nil {
		t.Fatalf("SealKeys(1): %v", err)
	}
	if len(report.Sealed) != 0 || report.Revision != 1 {
		t.Fatalf("SealKeys(1) = %+v, want nothing to seal", report)
	}
	if view, ok := ring.Key(9); ok || view.Generation != 0 {
		t.Fatalf("Key(9) = %+v/%v, want an unknown key", view, ok)
	}
	if got := ring.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTicketQuotaAndSealDropsConsumed(t *testing.T) {
	cfg := impl.Config{
		MaxKeys:    4,
		MaxOverlap: 2,
		MaxTickets: 3,
		SealBatch:  2,
		MaxScan:    16,
	}
	ring := impl.NewTLSTicketKeyring(cfg)
	mustRotate(t, ring, "secret-1")
	mustIssue(t, ring, "sess-a", 1)
	mustIssue(t, ring, "sess-b", 1)
	mustIssue(t, ring, "sess-c", 1)
	if _, err := ring.IssueTicket("sess-d", 1); !errors.Is(err, impl.ErrTicketLimit) {
		t.Fatalf("IssueTicket past the ticket cap = %v, want ErrTicketLimit", err)
	}
	mustResume(t, ring, "t-001", 1)
	mustRotate(t, ring, "secret-2")
	sealed, err := ring.SealKeys(2)
	if err != nil {
		t.Fatalf("SealKeys(2): %v", err)
	}
	checkScanned(t, sealed.Scanned, cfg.MaxScan)
	sealed.Scanned = 0
	if sealed.Before != 2 || !slices.Equal(sealed.Sealed, []uint64{1}) || sealed.Keys != 2 ||
		sealed.Tickets != 2 || sealed.Dropped != 1 || sealed.Revision != 7 {
		t.Fatalf("SealKeys(2) = %+v, want the retired key sealed and its consumed ticket dropped", sealed)
	}
	if view, ok := ring.Ticket("t-001"); ok || view.ID != "" {
		t.Fatalf("Ticket(t-001) after the seal = %+v/%v, want the consumed ticket dropped", view, ok)
	}
	if got := ring.TicketCount(); got != 2 {
		t.Fatalf("TicketCount() = %d, want 2", got)
	}
	wantNames(t, "Tickets()", ring.Tickets(), []string{"t-002", "t-003"})
	issued := mustIssue(t, ring, "sess-d", 2)
	issued.Scanned = 0
	if issued != (impl.TicketReceipt{ID: "t-004", Session: "sess-d", KeyGeneration: 2, Tickets: 3, Revision: 8}) {
		t.Fatalf("IssueTicket(sess-d) = %+v, want the freed slot", issued)
	}
	stats := ring.Stats()
	if stats.Tickets != 4 || stats.Live != 3 || stats.Resumes != 1 || stats.Sealed != 1 || stats.Keys != 2 {
		t.Fatalf("Stats() = %+v, want four issued tickets and one sealed key", stats)
	}
	if got := ring.Summary(); got != (impl.Summary{Keys: 2, Active: 2, Retired: 0, Sealed: 1, Tickets: 3, Resumed: 1, Revision: 8}) {
		t.Fatalf("Summary() = %+v, want one sealed key", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestKeyCapacityAutoSealsOldest(t *testing.T) {
	cfg := impl.Config{
		MaxKeys:    2,
		MaxOverlap: 1,
		MaxTickets: 8,
		SealBatch:  1,
		MaxScan:    16,
	}
	ring := impl.NewTLSTicketKeyring(cfg)
	mustRotate(t, ring, "secret-1")
	mustRotate(t, ring, "secret-2")
	third := mustRotate(t, ring, "secret-3")
	third.Scanned = 0
	if !slices.Equal(third.Sealed, []uint64{1}) || !slices.Equal(third.Retired, []uint64{2}) || third.Revision != 3 {
		t.Fatalf("RotateKey(secret-3) = %+v, want the oldest key sealed to make room", third)
	}
	mustRotate(t, ring, "secret-4")
	fifth := mustRotate(t, ring, "secret-5")
	if !slices.Equal(fifth.Sealed, []uint64{3}) {
		t.Fatalf("RotateKey(secret-5) = %+v, want the third key sealed", fifth)
	}
	if view, ok := ring.Key(1); !ok || view.Status != "sealed" {
		t.Fatalf("Key(1) = %+v/%v, want a sealed key", view, ok)
	}
	if view, ok := ring.Key(4); !ok || view.Status != "retired" {
		t.Fatalf("Key(4) = %+v/%v, want a retired key", view, ok)
	}
	if view, ok := ring.ActiveKey(); !ok || view.Generation != 5 || view.Status != "active" {
		t.Fatalf("ActiveKey() = %+v/%v, want generation 5", view, ok)
	}
	if got := ring.Keys(); len(got) != 5 || got[0].Generation != 1 || got[4].Generation != 5 {
		t.Fatalf("Keys() = %+v, want five generations in order", got)
	}
	if got := ring.Summary(); got != (impl.Summary{Keys: 5, Active: 5, Retired: 1, Sealed: 3, Tickets: 0, Resumed: 0, Revision: 5}) {
		t.Fatalf("Summary() = %+v, want three sealed keys", got)
	}
	tiny := impl.NewTLSTicketKeyring(impl.Config{
		MaxKeys:    1,
		MaxOverlap: 1,
		MaxTickets: 8,
		SealBatch:  1,
		MaxScan:    16,
	})
	mustRotate(t, tiny, "secret-1")
	if _, err := tiny.RotateKey("secret-2"); !errors.Is(err, impl.ErrKeyLimit) {
		t.Fatalf("RotateKey with a single-slot ring = %v, want ErrKeyLimit", err)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOperationScanBudget(t *testing.T) {
	ring := newRing(t)
	mustRotate(t, ring, "secret-1")
	mustIssue(t, ring, "sess-a", 1)
	mustIssue(t, ring, "sess-b", 1)
	mustIssue(t, ring, "sess-c", 1)
	mustResume(t, ring, "t-001", 1)
	mustRotate(t, ring, "secret-2")
	mustDecrypt(t, ring, "t-002", 1)
	sealed, err := ring.SealKeys(2)
	if err != nil {
		t.Fatalf("SealKeys(2): %v", err)
	}
	checkScanned(t, sealed.Scanned, ring.Config().MaxScan)
	if got := ring.Stats().Scanned; got < 1 || got > ring.Config().MaxScan {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", got, ring.Config().MaxScan)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsKeyring(t *testing.T) {
	source := newRing(t)
	mustRotate(t, source, "secret-1")
	mustIssue(t, source, "sess-a", 1)
	mustRotate(t, source, "secret-2")
	mustIssue(t, source, "sess-b", 2)
	mustResume(t, source, "t-002", 2)
	mustDecrypt(t, source, "t-001", 1)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewTLSTicketKeyring(impl.Config{
		MaxKeys:    10,
		MaxOverlap: 4,
		MaxTickets: 40,
		SealBatch:  3,
		MaxScan:    40,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.KeyringGeneration(); got != 2 {
		t.Fatalf("KeyringGeneration() after restore = %d, want 2", got)
	}
	if view, ok := fresh.ActiveKey(); !ok || view != (impl.KeyView{Generation: 2, Status: "active", Tickets: 1, Resumed: 1, Revision: 5}) {
		t.Fatalf("ActiveKey() after restore = %+v/%v, want the second key", view, ok)
	}
	if view, ok := fresh.Key(1); !ok || view != (impl.KeyView{Generation: 1, Status: "retired", Tickets: 1, Resumed: 0, Revision: 3}) {
		t.Fatalf("Key(1) after restore = %+v/%v, want the retired key", view, ok)
	}
	open, ok := fresh.Ticket("t-001")
	if !ok || open != (impl.TicketView{ID: "t-001", Session: "sess-a", KeyGeneration: 1, Consumed: false, ResumedAt: 0, Revision: 2}) {
		t.Fatalf("Ticket(t-001) after restore = %+v/%v, want it open", open, ok)
	}
	if view, ok := fresh.Ticket("t-002"); !ok || !view.Consumed || view.ResumedAt != 5 {
		t.Fatalf("Ticket(t-002) after restore = %+v/%v, want it consumed", view, ok)
	}
	wantNames(t, "OpenTickets() after restore", fresh.OpenTickets(), []string{"t-001"})
	wantNames(t, "Tickets() after restore", fresh.Tickets(), []string{"t-001", "t-002"})
	stats := fresh.Stats()
	if stats.Rotations != 2 || stats.Tickets != 2 || stats.Live != 1 || stats.Resumes != 1 ||
		stats.Decrypts != 1 || stats.Restores != 1 || stats.Keys != 2 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus one restore", stats)
	}
	if got := fresh.Summary(); got != (impl.Summary{Keys: 2, Active: 2, Retired: 1, Sealed: 0, Tickets: 2, Resumed: 1, Revision: 5}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	mustIssue(t, fresh, "sess-c", 2)
	mustResume(t, fresh, "t-003", 2)
	mustRotate(t, fresh, "secret-3")
	if got := fresh.KeyringGeneration(); got != 3 {
		t.Fatalf("KeyringGeneration() after one more rotation = %d, want 3", got)
	}
	if got := fresh.KeyringGeneration(); got != 3 {
		t.Fatalf("KeyringGeneration() = %d, want rejected payloads to leave it at 3", got)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-keyring-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := fresh.ActiveKey(); !ok || view.Generation != 3 {
			t.Fatalf("ActiveKey() after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if got := fresh.TicketCount(); got != 3 {
		t.Fatalf("TicketCount() = %d, want rejected payloads to leave it at 3", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelResumesOnDistinctTickets(t *testing.T) {
	ring := newRing(t)
	mustRotate(t, ring, "secret-1")
	for i := 1; i <= 6; i++ {
		mustIssue(t, ring, fmt.Sprintf("sess-%d", i), 1)
	}
	var wg sync.WaitGroup
	failures := make(chan error, 6)
	for i := 1; i <= 6; i++ {
		wg.Add(1)
		go func(ticket string) {
			defer wg.Done()
			if _, err := ring.ResumeSession(ticket, 1); err != nil {
				failures <- err
			}
		}(fmt.Sprintf("t-%03d", i))
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel ResumeSession: %v", err)
	}
	for i := 1; i <= 6; i++ {
		view, ok := ring.Ticket(fmt.Sprintf("t-%03d", i))
		if !ok || !view.Consumed || view.ResumedAt != uint64(6+i) {
			t.Fatalf("Ticket(t-%03d) = %+v/%v, want it consumed once", i, view, ok)
		}
	}
	stats := ring.Stats()
	if stats.Tickets != 6 || stats.Live != 0 || stats.Resumes != 6 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want six parallel resumptions", stats)
	}
	if got := ring.KeyringGeneration(); got != 1 {
		t.Fatalf("KeyringGeneration() = %d, want 1", got)
	}
	if err := ring.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
