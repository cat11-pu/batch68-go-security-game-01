package task

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-tls-session-resumption-cache"
)

func mustMintTicket(t *testing.T, c *impl.SessionTicketCache, ticketID, session string) impl.Ticket {
	t.Helper()
	ticket, err := c.MintTicket(ticketID, session)
	if err != nil {
		t.Fatalf("MintTicket(%q, %q) failed: %v", ticketID, session, err)
	}
	return ticket
}

func mustSnapshotCache(t *testing.T, c *impl.SessionTicketCache) []byte {
	t.Helper()
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	return data
}

func TestDefaultCacheBoundsAndCapacity(t *testing.T) {
	c := impl.NewSessionTicketCache(impl.CacheConfig{})
	cfg := c.Config()
	if cfg.RetainGenerations != 3 || cfg.MaxTickets != 8192 {
		t.Fatalf("Config() = %+v, want 3 retained generations and 8192 tickets", cfg)
	}
	if got := c.Capacity(); got != 8192 {
		t.Fatalf("Capacity() = %d, want 8192", got)
	}
	if c.Generation() != 1 || c.LiveTickets() != 0 {
		t.Fatalf("fresh cache = generation %d live %d, want 1/0", c.Generation(), c.LiveTickets())
	}
	stats := c.Stats()
	if stats.Tickets != 0 || stats.Capacity != 8192 || stats.Generation != 1 {
		t.Fatalf("Stats() = %+v, want an empty cache at generation one", stats)
	}
	stamp, err := c.KeyReport(1)
	if err != nil {
		t.Fatalf("KeyReport(1) failed: %v", err)
	}
	want := impl.KeyStamp{Generation: 1, State: impl.KeyCurrent, Issued: 0, Live: 0}
	if stamp != want {
		t.Fatalf("KeyReport(1) = %+v, want %+v", stamp, want)
	}
}

func TestCacheConfigClipsOutOfRange(t *testing.T) {
	wide := impl.NewSessionTicketCache(impl.CacheConfig{RetainGenerations: 99, MaxTickets: 99999})
	cfg := wide.Config()
	if cfg.RetainGenerations != 8 || cfg.MaxTickets != 8192 {
		t.Fatalf("wide config = %+v, want 8 retained generations and 8192 tickets", cfg)
	}
	narrow := impl.NewSessionTicketCache(impl.CacheConfig{RetainGenerations: 0, MaxTickets: -3})
	narrowCfg := narrow.Config()
	if narrowCfg.RetainGenerations != 3 || narrowCfg.MaxTickets != 8192 {
		t.Fatalf("narrow config = %+v, want 3 retained generations and 8192 tickets", narrowCfg)
	}
	small := impl.NewSessionTicketCache(impl.CacheConfig{RetainGenerations: 2, MaxTickets: 16})
	if got := small.Capacity(); got != 16 {
		t.Fatalf("small Capacity() = %d, want 16", got)
	}
	if _, err := small.MintTicket("0123456789abcdef", "session-alpha"); err != nil {
		t.Fatalf("MintTicket() failed: %v", err)
	}
}

func TestInitialKeyReportMarksCurrentGeneration(t *testing.T) {
	c := impl.NewSessionTicketCache(impl.CacheConfig{})
	stamp, err := c.KeyReport(1)
	if err != nil {
		t.Fatalf("KeyReport(1) failed: %v", err)
	}
	if stamp.Generation != 1 || stamp.State != impl.KeyCurrent || stamp.Issued != 0 || stamp.Live != 0 {
		t.Fatalf("KeyReport(1) = %+v, want generation 1 as the current generation with no tickets", stamp)
	}
	if _, err := c.KeyReport(2); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("KeyReport(2) error = %v, want ErrKeyUnknown", err)
	}
	if got := c.Stats().Generation; got != 1 {
		t.Fatalf("Stats().Generation = %d, want 1", got)
	}
}

func TestMintTicketRecordsGeneration(t *testing.T) {
	c := impl.NewSessionTicketCache(impl.CacheConfig{})
	first := mustMintTicket(t, c, "0011223344556677", "session-alpha")
	if first.ID != "0011223344556677" || first.Session != "session-alpha" || first.Generation != 1 || first.Sequence != 1 {
		t.Fatalf("first ticket = %+v, want generation 1 sequence 1", first)
	}
	if first.Consumed || first.Revoked {
		t.Fatalf("first ticket = %+v, want a fresh redeemable ticket", first)
	}
	second := mustMintTicket(t, c, "8899aabbccddeeff", "session-beta")
	if second.Generation != 1 || second.Sequence != 2 {
		t.Fatalf("second ticket = %+v, want generation 1 sequence 2", second)
	}
	if got := c.LiveTickets(); got != 2 {
		t.Fatalf("LiveTickets() = %d, want 2", got)
	}
	stats := c.Stats()
	if stats.Issued != 2 || stats.Tickets != 2 {
		t.Fatalf("Stats() = %+v, want two issued tickets", stats)
	}
	detail, err := c.TicketDetail("0011223344556677")
	if err != nil {
		t.Fatalf("TicketDetail() failed: %v", err)
	}
	if detail != first {
		t.Fatalf("TicketDetail() = %+v, want %+v", detail, first)
	}
	stamp, err := c.KeyReport(1)
	if err != nil {
		t.Fatalf("KeyReport(1) failed: %v", err)
	}
	if stamp.Issued != 2 || stamp.Live != 2 || stamp.State != impl.KeyCurrent {
		t.Fatalf("KeyReport(1) = %+v, want two issued and two live tickets", stamp)
	}
}

func TestRedeemTicketReturnsSessionOnce(t *testing.T) {
	c := impl.NewSessionTicketCache(impl.CacheConfig{})
	ticket := mustMintTicket(t, c, "0011223344556677", "session-alpha")
	state, err := c.RedeemTicket(ticket.ID)
	if err != nil {
		t.Fatalf("RedeemTicket() failed: %v", err)
	}
	want := impl.SessionState{TicketID: ticket.ID, Session: "session-alpha", Generation: 1, Sequence: 1}
	if state != want {
		t.Fatalf("RedeemTicket() = %+v, want %+v", state, want)
	}
	if got := c.LiveTickets(); got != 0 {
		t.Fatalf("LiveTickets() = %d, want 0 after redemption", got)
	}
	if _, err := c.RedeemTicket(ticket.ID); !errors.Is(err, impl.ErrTicketConsumed) {
		t.Fatalf("second RedeemTicket() error = %v, want ErrTicketConsumed", err)
	}
	stats := c.Stats()
	if stats.Redeemed != 1 || stats.Reused != 1 || stats.Lookups != 2 {
		t.Fatalf("Stats() = %+v, want one redemption, one reuse and two lookups", stats)
	}
	detail, err := c.TicketDetail(ticket.ID)
	if err != nil {
		t.Fatalf("TicketDetail() failed: %v", err)
	}
	if !detail.Consumed || detail.Revoked {
		t.Fatalf("TicketDetail() = %+v, want a consumed and not revoked ticket", detail)
	}
}

func TestRotateKeyMovesGenerationToGrace(t *testing.T) {
	c := impl.NewSessionTicketCache(impl.CacheConfig{})
	old := mustMintTicket(t, c, "0011223344556677", "session-alpha")
	stamp, err := c.RotateKey()
	if err != nil {
		t.Fatalf("RotateKey() failed: %v", err)
	}
	wantStamp := impl.KeyStamp{Generation: 2, State: impl.KeyCurrent, Issued: 0, Live: 0}
	if stamp != wantStamp {
		t.Fatalf("RotateKey() = %+v, want %+v", stamp, wantStamp)
	}
	oldKey, err := c.KeyReport(1)
	if err != nil {
		t.Fatalf("KeyReport(1) failed: %v", err)
	}
	wantOld := impl.KeyStamp{Generation: 1, State: impl.KeyGrace, Issued: 1, Live: 1}
	if oldKey != wantOld {
		t.Fatalf("KeyReport(1) = %+v, want %+v", oldKey, wantOld)
	}
	fresh := mustMintTicket(t, c, "8899aabbccddeeff", "session-beta")
	if fresh.Generation != 2 || fresh.Sequence != 2 {
		t.Fatalf("ticket after rotation = %+v, want generation 2 sequence 2", fresh)
	}
	state, err := c.RedeemTicket(old.ID)
	if err != nil {
		t.Fatalf("RedeemTicket() of grace generation ticket failed: %v", err)
	}
	if state.Generation != 1 || state.Session != "session-alpha" {
		t.Fatalf("redeemed state = %+v, want the generation 1 session", state)
	}
	if got := c.Stats().Rotations; got != 1 {
		t.Fatalf("Stats().Rotations = %d, want 1", got)
	}
}

func TestRetireKeyInvalidatesTickets(t *testing.T) {
	c := impl.NewSessionTicketCache(impl.CacheConfig{})
	first := mustMintTicket(t, c, "1111111111111111", "session-alpha")
	second := mustMintTicket(t, c, "2222222222222222", "session-beta")
	if _, err := c.RotateKey(); err != nil {
		t.Fatalf("RotateKey() failed: %v", err)
	}
	mustMintTicket(t, c, "3333333333333333", "session-gamma")
	if _, err := c.RotateKey(); err != nil {
		t.Fatalf("second RotateKey() failed: %v", err)
	}
	invalidated, err := c.RetireKey(1)
	if err != nil {
		t.Fatalf("RetireKey(1) failed: %v", err)
	}
	if invalidated != 2 {
		t.Fatalf("RetireKey(1) invalidated %d tickets, want 2", invalidated)
	}
	oldKey, err := c.KeyReport(1)
	if err != nil {
		t.Fatalf("KeyReport(1) failed: %v", err)
	}
	if oldKey.State != impl.KeyRetired || oldKey.Live != 0 {
		t.Fatalf("KeyReport(1) = %+v, want a retired generation with no live tickets", oldKey)
	}
	if _, err := c.RedeemTicket(first.ID); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("RedeemTicket() of retired generation error = %v, want ErrTicketExpired", err)
	}
	if _, err := c.RedeemTicket(second.ID); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("second RedeemTicket() of retired generation error = %v, want ErrTicketExpired", err)
	}
	if got := c.Stats().Expired; got != 2 {
		t.Fatalf("Stats().Expired = %d, want 2", got)
	}
	fresh := mustMintTicket(t, c, "4444444444444444", "session-delta")
	state, err := c.RedeemTicket(fresh.ID)
	if err != nil {
		t.Fatalf("RedeemTicket() of current generation failed: %v", err)
	}
	if state.Session != "session-delta" || state.Generation != 3 {
		t.Fatalf("redeemed state = %+v, want the generation 3 session", state)
	}
	if _, err := c.RetireKey(3); !errors.Is(err, impl.ErrKeyCurrent) {
		t.Fatalf("RetireKey(current) error = %v, want ErrKeyCurrent", err)
	}
	if _, err := c.RetireKey(9); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("RetireKey(9) error = %v, want ErrKeyUnknown", err)
	}
}

func TestMintTicketRejectsMalformedInput(t *testing.T) {
	c := impl.NewSessionTicketCache(impl.CacheConfig{})
	badIDs := []string{
		"",
		"abc",
		strings.Repeat("a", 65),
		strings.Repeat("A", 16),
		strings.Repeat("z", 16),
		"001122334455667g",
	}
	for _, id := range badIDs {
		if _, err := c.MintTicket(id, "session-alpha"); !errors.Is(err, impl.ErrInvalidTicket) {
			t.Fatalf("MintTicket(%q) error = %v, want ErrInvalidTicket", id, err)
		}
	}
	badSessions := []string{
		"",
		strings.Repeat("s", 65),
		"bad\nsession",
		"bad session",
	}
	for _, session := range badSessions {
		if _, err := c.MintTicket("0011223344556677", session); !errors.Is(err, impl.ErrInvalidTicket) {
			t.Fatalf("MintTicket() with session %q error = %v, want ErrInvalidTicket", session, err)
		}
	}
	stats := c.Stats()
	if stats.Invalid != uint64(len(badIDs)+len(badSessions)) || stats.Issued != 0 || c.LiveTickets() != 0 {
		t.Fatalf("state after malformed inputs = %+v live %d, want only invalid inputs", stats, c.LiveTickets())
	}
	edge := mustMintTicket(t, c, "0123456789abcdef", "s")
	if edge.Generation != 1 || edge.Sequence != 1 {
		t.Fatalf("shortest valid ticket = %+v, want generation 1 sequence 1", edge)
	}
	if _, err := c.MintTicket("0123456789abcdef", "session-alpha"); !errors.Is(err, impl.ErrTicketDuplicate) {
		t.Fatalf("duplicate MintTicket() error = %v, want ErrTicketDuplicate", err)
	}
}

func TestRedeemUnknownAndConsumedTicket(t *testing.T) {
	c := impl.NewSessionTicketCache(impl.CacheConfig{})
	ticket := mustMintTicket(t, c, "abcdefabcdefabcd", "session-alpha")
	if _, err := c.RedeemTicket("ffffffffffffffff"); !errors.Is(err, impl.ErrTicketUnknown) {
		t.Fatalf("RedeemTicket() of unknown ticket error = %v, want ErrTicketUnknown", err)
	}
	revoked := mustMintTicket(t, c, "1111222233334444", "session-beta")
	if err := c.RevokeTicket(revoked.ID); err != nil {
		t.Fatalf("RevokeTicket() failed: %v", err)
	}
	if _, err := c.RedeemTicket(revoked.ID); !errors.Is(err, impl.ErrTicketRevoked) {
		t.Fatalf("RedeemTicket() of revoked ticket error = %v, want ErrTicketRevoked", err)
	}
	state, err := c.RedeemTicket(ticket.ID)
	if err != nil {
		t.Fatalf("RedeemTicket() failed: %v", err)
	}
	if state.Session != "session-alpha" || state.Sequence != 1 {
		t.Fatalf("redeemed state = %+v, want the first session", state)
	}
	if _, err := c.RedeemTicket(ticket.ID); !errors.Is(err, impl.ErrTicketConsumed) {
		t.Fatalf("second RedeemTicket() error = %v, want ErrTicketConsumed", err)
	}
	if got := c.Stats().Revoked; got != 1 {
		t.Fatalf("Stats().Revoked = %d, want 1", got)
	}
}

func TestRetireCurrentGenerationRejected(t *testing.T) {
	c := impl.NewSessionTicketCache(impl.CacheConfig{})
	if _, err := c.RetireKey(1); !errors.Is(err, impl.ErrKeyCurrent) {
		t.Fatalf("RetireKey(1) on fresh cache error = %v, want ErrKeyCurrent", err)
	}
	if _, err := c.RotateKey(); err != nil {
		t.Fatalf("RotateKey() failed: %v", err)
	}
	if _, err := c.RetireKey(2); !errors.Is(err, impl.ErrKeyCurrent) {
		t.Fatalf("RetireKey(2) error = %v, want ErrKeyCurrent", err)
	}
	if _, err := c.RetireKey(7); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("RetireKey(7) error = %v, want ErrKeyUnknown", err)
	}
	stamp, err := c.KeyReport(1)
	if err != nil {
		t.Fatalf("KeyReport(1) failed: %v", err)
	}
	if stamp.State != impl.KeyGrace {
		t.Fatalf("KeyReport(1).State = %v, want KeyGrace", stamp.State)
	}
	if got := c.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
}

func TestRedeemCacheLookupBudget(t *testing.T) {
	c := impl.NewSessionTicketCache(impl.CacheConfig{RetainGenerations: 3, MaxTickets: 256})
	const issued = 100
	ids := make([]string, 0, issued)
	for i := 0; i < issued; i++ {
		id := fmt.Sprintf("%032x", i+1)
		ids = append(ids, id)
		mustMintTicket(t, c, id, fmt.Sprintf("session-%03d", i))
	}
	if got := c.Stats().Issued; got != issued {
		t.Fatalf("Stats().Issued = %d, want %d", got, issued)
	}
	for _, id := range ids {
		if _, err := c.RedeemTicket(id); err != nil {
			t.Fatalf("RedeemTicket(%q) failed: %v", id, err)
		}
	}
	stats := c.Stats()
	if stats.Lookups != issued || stats.Redeemed != issued || c.LiveTickets() != 0 {
		t.Fatalf("Stats() = %+v live %d, want %d redemptions and exactly %d lookups", stats, c.LiveTickets(), issued, issued)
	}
	const repeats = 20
	for i := 0; i < repeats; i++ {
		if _, err := c.RedeemTicket(ids[i]); !errors.Is(err, impl.ErrTicketConsumed) {
			t.Fatalf("repeat %d error = %v, want ErrTicketConsumed", i, err)
		}
	}
	stats = c.Stats()
	if stats.Lookups != issued+repeats || stats.Reused != repeats {
		t.Fatalf("Stats() = %+v, want %d lookups and %d reused tickets", stats, issued+repeats, repeats)
	}
}

func TestTicketCapacityEvictsOldest(t *testing.T) {
	cache := impl.NewSessionTicketCache(impl.CacheConfig{RetainGenerations: 3, MaxTickets: 4})
	first := mustMintTicket(t, cache, "0000000000000001", "session-alpha")
	mustMintTicket(t, cache, "0000000000000002", "session-beta")
	mustMintTicket(t, cache, "0000000000000003", "session-gamma")
	mustMintTicket(t, cache, "0000000000000004", "session-delta")
	if got := cache.LiveTickets(); got != 4 {
		t.Fatalf("LiveTickets() = %d, want 4", got)
	}
	fifth := mustMintTicket(t, cache, "0000000000000005", "session-epsilon")
	stats := cache.Stats()
	if stats.Evicted != 1 || stats.Tickets != 4 || cache.LiveTickets() != 4 {
		t.Fatalf("Stats() = %+v live %d, want one eviction and four live tickets", stats, cache.LiveTickets())
	}
	if _, err := cache.TicketDetail(first.ID); !errors.Is(err, impl.ErrTicketUnknown) {
		t.Fatalf("TicketDetail() of evicted ticket error = %v, want ErrTicketUnknown", err)
	}
	state, err := cache.RedeemTicket(fifth.ID)
	if err != nil {
		t.Fatalf("RedeemTicket() of newest ticket failed: %v", err)
	}
	if state.Session != "session-epsilon" || state.Sequence != 5 {
		t.Fatalf("redeemed state = %+v, want the fifth session", state)
	}
}

func TestCacheSnapshotRoundTrip(t *testing.T) {
	src := impl.NewSessionTicketCache(impl.CacheConfig{})
	first := mustMintTicket(t, src, "0000000000000001", "session-alpha")
	second := mustMintTicket(t, src, "0000000000000002", "session-beta")
	if _, err := src.RedeemTicket(first.ID); err != nil {
		t.Fatalf("RedeemTicket() failed: %v", err)
	}
	if _, err := src.RotateKey(); err != nil {
		t.Fatalf("RotateKey() failed: %v", err)
	}
	third := mustMintTicket(t, src, "0000000000000003", "session-gamma")
	before := src.Stats()
	data := mustSnapshotCache(t, src)
	if len(data) == 0 {
		t.Fatal("Snapshot() returned no bytes")
	}
	dst := impl.NewSessionTicketCache(impl.CacheConfig{RetainGenerations: 2, MaxTickets: 8})
	if err := dst.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if got := dst.Config(); got.RetainGenerations != 3 || got.MaxTickets != 8192 {
		t.Fatalf("restored config = %+v, want 3 retained generations and 8192 tickets", got)
	}
	if dst.Generation() != 2 || dst.LiveTickets() != 2 {
		t.Fatalf("restored cache = generation %d live %d, want 2/2", dst.Generation(), dst.LiveTickets())
	}
	if got := dst.Stats(); !reflect.DeepEqual(got, before) {
		t.Fatalf("restored Stats() = %+v, want %+v", got, before)
	}
	oldKey, err := dst.KeyReport(1)
	if err != nil {
		t.Fatalf("KeyReport(1) after restore failed: %v", err)
	}
	wantOld := impl.KeyStamp{Generation: 1, State: impl.KeyGrace, Issued: 2, Live: 1}
	if oldKey != wantOld {
		t.Fatalf("KeyReport(1) = %+v, want %+v", oldKey, wantOld)
	}
	newKey, err := dst.KeyReport(2)
	if err != nil {
		t.Fatalf("KeyReport(2) after restore failed: %v", err)
	}
	if newKey.State != impl.KeyCurrent || newKey.Issued != 1 || newKey.Live != 1 {
		t.Fatalf("KeyReport(2) = %+v, want the current generation with one live ticket", newKey)
	}
	detail, err := dst.TicketDetail(first.ID)
	if err != nil {
		t.Fatalf("TicketDetail() of redeemed ticket after restore failed: %v", err)
	}
	if !detail.Consumed {
		t.Fatalf("TicketDetail() = %+v, want the redeemed ticket marked consumed", detail)
	}
	stored, err := dst.TicketDetail(second.ID)
	if err != nil {
		t.Fatalf("TicketDetail() of grace generation ticket after restore failed: %v", err)
	}
	if stored.Consumed || stored.Revoked || stored.Generation != 1 {
		t.Fatalf("TicketDetail() = %+v, want the untouched grace generation ticket", stored)
	}
	state, err := dst.RedeemTicket(third.ID)
	if err != nil {
		t.Fatalf("RedeemTicket() of current generation ticket after restore failed: %v", err)
	}
	if state.Session != "session-gamma" || state.Generation != 2 || state.Sequence != 3 {
		t.Fatalf("redeemed state = %+v, want the generation 2 gamma session", state)
	}
	if got := dst.LiveTickets(); got != 1 {
		t.Fatalf("LiveTickets() after redemption = %d, want 1", got)
	}
}

func TestMalformedCacheSnapshotRejected(t *testing.T) {
	c := impl.NewSessionTicketCache(impl.CacheConfig{})
	first := mustMintTicket(t, c, "0011223344556677", "session-alpha")
	good := mustSnapshotCache(t, c)
	second := mustMintTicket(t, c, "8899aabbccddeeff", "session-beta")
	before := c.Stats()
	bad := [][]byte{
		nil,
		{},
		[]byte("not-a-cache"),
		good[:len(good)/2],
	}
	for i, payload := range bad {
		if err := c.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore case %d error = %v, want ErrBadSnapshot", i, err)
		}
		if got := c.Stats(); !reflect.DeepEqual(got, before) {
			t.Fatalf("case %d Stats() = %+v, want %+v", i, got, before)
		}
		if got := c.LiveTickets(); got != 2 {
			t.Fatalf("case %d LiveTickets() = %d, want 2", i, got)
		}
		if _, err := c.TicketDetail(first.ID); err != nil {
			t.Fatalf("case %d lost the first ticket: %v", i, err)
		}
		if _, err := c.TicketDetail(second.ID); err != nil {
			t.Fatalf("case %d lost the second ticket: %v", i, err)
		}
	}
}

func TestConcurrentMintDistinctTickets(t *testing.T) {
	c := impl.NewSessionTicketCache(impl.CacheConfig{})
	const workers = 64
	type outcome struct {
		ticket impl.Ticket
		err    error
	}
	results := make(chan outcome, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ticket, err := c.MintTicket(fmt.Sprintf("%032x", 0x4000+i), fmt.Sprintf("session-%03d", i))
			results <- outcome{ticket: ticket, err: err}
		}(i)
	}
	wg.Wait()
	close(results)
	sequences := make(map[uint64]bool, workers)
	for result := range results {
		if result.err != nil {
			t.Fatalf("concurrent MintTicket failed: %v", result.err)
		}
		if result.ticket.Sequence == 0 {
			t.Fatalf("concurrent ticket has sequence zero: %+v", result.ticket)
		}
		if sequences[result.ticket.Sequence] {
			t.Fatalf("duplicate issue sequence %d", result.ticket.Sequence)
		}
		sequences[result.ticket.Sequence] = true
	}
	if len(sequences) != workers {
		t.Fatalf("distinct sequences = %d, want %d", len(sequences), workers)
	}
	if got := c.LiveTickets(); got != workers {
		t.Fatalf("LiveTickets() = %d, want %d", got, workers)
	}
	stats := c.Stats()
	if stats.Issued != workers || stats.Tickets != workers {
		t.Fatalf("Stats() = %+v, want %d issued tickets", stats, workers)
	}
	if got := c.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}
