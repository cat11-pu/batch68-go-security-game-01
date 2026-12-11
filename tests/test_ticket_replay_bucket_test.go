package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-proof-of-work-login-challenge"
)

func testBucketLimits() impl.BucketLimits {
	return impl.BucketLimits{
		MaxSubjects:    8,
		Capacity:       4,
		RefillTicks:    3,
		WindowTicks:    5,
		MaxTicketAge:   20,
		BaseDifficulty: 6,
		ScanBudget:     3,
	}
}

func trackTestBucketSubject(t *testing.T, b *impl.TicketReplayBucket, subject string) impl.SubjectView {
	t.Helper()
	view, err := b.TrackSubject(subject)
	if err != nil {
		t.Fatalf("TrackSubject(%q): %v", subject, err)
	}
	return view
}

func drawTestTicket(t *testing.T, b *impl.TicketReplayBucket, subject string) impl.TicketView {
	t.Helper()
	ticket, err := b.DrawTicket(subject)
	if err != nil {
		t.Fatalf("DrawTicket(%q): %v", subject, err)
	}
	return ticket
}

func TestApplyLimitsAdoptsBucketBounds(t *testing.T) {
	b := impl.NewTicketReplayBucket(testBucketLimits())
	if got := b.Limits(); got != testBucketLimits() {
		t.Fatalf("Limits() = %+v, want %+v", got, testBucketLimits())
	}
	next := impl.BucketLimits{
		MaxSubjects:    16,
		Capacity:       8,
		RefillTicks:    2,
		WindowTicks:    7,
		MaxTicketAge:   30,
		BaseDifficulty: 9,
		ScanBudget:     5,
	}
	if err := b.ApplyLimits(next); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := b.Limits(); got != next {
		t.Fatalf("Limits() after ApplyLimits = %+v, want %+v", got, next)
	}
	if stats := b.Stats(); stats.Subjects != 0 || stats.Issued != 0 || stats.Redeemed != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want an empty bucket gate", stats)
	}
	if seq := b.Sequence(); seq != 0 {
		t.Fatalf("Sequence() = %d, want 0 for a fresh gate", seq)
	}
}

func TestApplyLimitsRejectsInvalidBounds(t *testing.T) {
	b := impl.NewTicketReplayBucket(testBucketLimits())
	cases := []impl.BucketLimits{
		{MaxSubjects: 0, Capacity: 4, RefillTicks: 3, WindowTicks: 5, MaxTicketAge: 20, BaseDifficulty: 6, ScanBudget: 3},
		{MaxSubjects: 8, Capacity: 0, RefillTicks: 3, WindowTicks: 5, MaxTicketAge: 20, BaseDifficulty: 6, ScanBudget: 3},
		{MaxSubjects: 8, Capacity: 4, RefillTicks: 0, WindowTicks: 5, MaxTicketAge: 20, BaseDifficulty: 6, ScanBudget: 3},
		{MaxSubjects: 8, Capacity: 4, RefillTicks: 3, WindowTicks: 0, MaxTicketAge: 20, BaseDifficulty: 6, ScanBudget: 3},
		{MaxSubjects: 8, Capacity: 4, RefillTicks: 3, WindowTicks: 5, MaxTicketAge: 0, BaseDifficulty: 6, ScanBudget: 3},
		{MaxSubjects: 8, Capacity: 4, RefillTicks: 3, WindowTicks: 5, MaxTicketAge: 20, BaseDifficulty: 0, ScanBudget: 3},
		{MaxSubjects: 8, Capacity: 4, RefillTicks: 3, WindowTicks: 5, MaxTicketAge: 20, BaseDifficulty: 6, ScanBudget: 0},
	}
	for i, limits := range cases {
		if err := b.ApplyLimits(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyLimits(%+v) = %v, want ErrInvalidArgument", i, limits, err)
		}
	}
	if got := b.Limits(); got != testBucketLimits() {
		t.Fatalf("Limits() = %+v, want the original bounds", got)
	}
}

func TestNewGateStartsAtGenerationOne(t *testing.T) {
	b := impl.NewTicketReplayBucket(testBucketLimits())
	if gen := b.Generation(); gen != 1 {
		t.Fatalf("Generation() = %d, want 1", gen)
	}
	if now := b.Now(); now != 0 {
		t.Fatalf("Now() = %d, want 0", now)
	}
	if count := b.SubjectCount(); count != 0 {
		t.Fatalf("SubjectCount() = %d, want 0", count)
	}
	if stats := b.Stats(); stats.Subjects != 0 || stats.Issued != 0 || stats.Replays != 0 {
		t.Fatalf("Stats() = %+v, want an empty gate", stats)
	}
}

func TestTrackSubjectStartsFullBucket(t *testing.T) {
	b := impl.NewTicketReplayBucket(testBucketLimits())
	view := trackTestBucketSubject(t, b, "alice")
	if view.Subject != "alice" || view.Tokens != testBucketLimits().Capacity || view.Difficulty != testBucketLimits().BaseDifficulty {
		t.Fatalf("TrackSubject = %+v, want a full bucket at the base difficulty", view)
	}
	if view.Live != 0 || view.Redeemed != 0 {
		t.Fatalf("TrackSubject = %+v, want no tickets yet", view)
	}
	stored, ok := b.Subject("alice")
	if !ok || stored != view {
		t.Fatalf("Subject = %+v/%v, want the tracked bucket", stored, ok)
	}
	if count := b.SubjectCount(); count != 1 {
		t.Fatalf("SubjectCount() = %d, want 1", count)
	}
	if stats := b.Stats(); stats.Subjects != 1 || stats.Issued != 0 {
		t.Fatalf("Stats() = %+v, want one subject and no ticket", stats)
	}
}

func TestDrawTicketConsumesToken(t *testing.T) {
	b := impl.NewTicketReplayBucket(testBucketLimits())
	trackTestBucketSubject(t, b, "alice")
	ticket := drawTestTicket(t, b, "alice")
	if ticket.ID == "" || ticket.Subject != "alice" || ticket.Generation != 1 {
		t.Fatalf("DrawTicket = %+v, want a generation-one ticket for alice", ticket)
	}
	if ticket.Difficulty != testBucketLimits().BaseDifficulty || ticket.State != impl.TicketLive || ticket.IssuedTick != 0 {
		t.Fatalf("DrawTicket = %+v, want a live ticket at the base difficulty on tick zero", ticket)
	}
	if ticket.Scanned < 1 || ticket.Scanned > testBucketLimits().ScanBudget {
		t.Fatalf("DrawTicket scanned %d records, want 1..%d", ticket.Scanned, testBucketLimits().ScanBudget)
	}
	view, ok := b.Subject("alice")
	if !ok || view.Tokens != testBucketLimits().Capacity-1 || view.Live != 1 {
		t.Fatalf("Subject = %+v/%v, want one token spent and one live ticket", view, ok)
	}
	stored, ok := b.Ticket(ticket.ID)
	if !ok || stored != ticket {
		t.Fatalf("Ticket = %+v/%v, want the drawn ticket", stored, ok)
	}
	if pending, err := b.PendingCount("alice"); err != nil || pending != 1 {
		t.Fatalf("PendingCount = %d/%v, want 1", pending, err)
	}
	if stats := b.Stats(); stats.Issued != 1 || stats.Redeemed != 0 {
		t.Fatalf("Stats() = %+v, want one issued ticket", stats)
	}
}

func TestRedeemOnceIssuesAccess(t *testing.T) {
	b := impl.NewTicketReplayBucket(testBucketLimits())
	trackTestBucketSubject(t, b, "alice")
	ticket := drawTestTicket(t, b, "alice")
	outcome, err := b.Redeem(ticket.ID, "alice")
	if err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if outcome.Ticket != ticket.ID || outcome.Subject != "alice" || outcome.Generation != 1 || outcome.Difficulty != ticket.Difficulty {
		t.Fatalf("Redeem = %+v, want the ticket admission for alice", outcome)
	}
	if outcome.TokensLeft != testBucketLimits().Capacity-1 {
		t.Fatalf("Redeem left %d tokens, want %d", outcome.TokensLeft, testBucketLimits().Capacity-1)
	}
	stored, ok := b.Ticket(ticket.ID)
	if !ok || stored.State != impl.TicketRedeemed {
		t.Fatalf("Ticket = %+v/%v, want the redeemed state", stored, ok)
	}
	if pending, err := b.PendingCount("alice"); err != nil || pending != 0 {
		t.Fatalf("PendingCount = %d/%v, want 0", pending, err)
	}
	if redeemed, err := b.RedeemedCount("alice"); err != nil || redeemed != 1 {
		t.Fatalf("RedeemedCount = %d/%v, want 1", redeemed, err)
	}
	if _, err := b.Redeem(ticket.ID, "alice"); !errors.Is(err, impl.ErrTicketReplay) {
		t.Fatalf("second Redeem = %v, want ErrTicketReplay", err)
	}
	if stats := b.Stats(); stats.Redeemed != 1 || stats.Replays != 1 || stats.Issued != 1 {
		t.Fatalf("Stats() = %+v, want one redemption and one replay", stats)
	}
}

func TestAdvanceTickRefillsBucket(t *testing.T) {
	b := impl.NewTicketReplayBucket(testBucketLimits())
	trackTestBucketSubject(t, b, "alice")
	drawTestTicket(t, b, "alice")
	drawTestTicket(t, b, "alice")
	view, ok := b.Subject("alice")
	if !ok || view.Tokens != testBucketLimits().Capacity-2 {
		t.Fatalf("Subject = %+v/%v, want two tokens spent", view, ok)
	}
	if err := b.AdvanceTick(testBucketLimits().RefillTicks - 1); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	if view, ok = b.Subject("alice"); !ok || view.Tokens != testBucketLimits().Capacity-2 {
		t.Fatalf("Subject = %+v/%v, want no token before a full refill interval", view, ok)
	}
	if err := b.AdvanceTick(1); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	if view, ok = b.Subject("alice"); !ok || view.Tokens != testBucketLimits().Capacity-1 {
		t.Fatalf("Subject = %+v/%v, want one refilled token", view, ok)
	}
	if err := b.AdvanceTick(100); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	view, ok = b.Subject("alice")
	if !ok || view.Tokens != testBucketLimits().Capacity {
		t.Fatalf("Subject = %+v/%v, want the bucket capped at capacity", view, ok)
	}
	if stats := b.Stats(); stats.Refilled <= 0 {
		t.Fatalf("Stats() = %+v, want refilled tokens counted", stats)
	}
}

func TestSubjectDifficultyAdaptsToReplays(t *testing.T) {
	b := impl.NewTicketReplayBucket(testBucketLimits())
	trackTestBucketSubject(t, b, "alice")
	if difficulty, ok := b.Difficulty("alice"); !ok || difficulty != testBucketLimits().BaseDifficulty {
		t.Fatalf("Difficulty = %d/%v, want the base difficulty", difficulty, ok)
	}
	ticket := drawTestTicket(t, b, "alice")
	if _, err := b.Redeem(ticket.ID, "alice"); err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if _, err := b.Redeem(ticket.ID, "alice"); !errors.Is(err, impl.ErrTicketReplay) {
		t.Fatalf("first replay = %v, want ErrTicketReplay", err)
	}
	if difficulty, ok := b.Difficulty("alice"); !ok || difficulty != testBucketLimits().BaseDifficulty+1 {
		t.Fatalf("Difficulty after one replay = %d/%v, want %d", difficulty, ok, testBucketLimits().BaseDifficulty+1)
	}
	if _, err := b.Redeem(ticket.ID, "alice"); !errors.Is(err, impl.ErrTicketReplay) {
		t.Fatalf("second replay = %v, want ErrTicketReplay", err)
	}
	if difficulty, ok := b.Difficulty("alice"); !ok || difficulty != testBucketLimits().BaseDifficulty+2 {
		t.Fatalf("Difficulty after two replays = %d/%v, want %d", difficulty, ok, testBucketLimits().BaseDifficulty+2)
	}
	if _, ok := b.Difficulty("ghost"); ok {
		t.Fatal("Difficulty reports an untracked subject")
	}
}

func TestRedeemRejectsUnknownAndMismatchedSubject(t *testing.T) {
	b := impl.NewTicketReplayBucket(testBucketLimits())
	if _, err := b.Redeem("missing", "alice"); !errors.Is(err, impl.ErrTicketUnknown) {
		t.Fatalf("unknown ticket error = %v, want ErrTicketUnknown", err)
	}
	trackTestBucketSubject(t, b, "alice")
	trackTestBucketSubject(t, b, "bob")
	ticket := drawTestTicket(t, b, "alice")
	if _, err := b.Redeem(ticket.ID, "bob"); !errors.Is(err, impl.ErrTicketSubject) {
		t.Fatalf("mismatched subject error = %v, want ErrTicketSubject", err)
	}
	stored, ok := b.Ticket(ticket.ID)
	if !ok || stored.State != impl.TicketLive {
		t.Fatalf("Ticket = %+v/%v, want the ticket still live", stored, ok)
	}
	view, ok := b.Subject("alice")
	if !ok || view.Tokens != testBucketLimits().Capacity-1 {
		t.Fatalf("Subject = %+v/%v, want the draw to stay the only spend", view, ok)
	}
	if stats := b.Stats(); stats.Rejected != 1 || stats.Redeemed != 0 {
		t.Fatalf("Stats() = %+v, want one rejection and no redemption", stats)
	}
}

func TestRedeemRejectsReplayInsideWindow(t *testing.T) {
	b := impl.NewTicketReplayBucket(testBucketLimits())
	trackTestBucketSubject(t, b, "alice")
	ticket := drawTestTicket(t, b, "alice")
	if _, err := b.Redeem(ticket.ID, "alice"); err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if err := b.AdvanceTick(testBucketLimits().WindowTicks); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	if _, err := b.Redeem(ticket.ID, "alice"); !errors.Is(err, impl.ErrTicketReplay) {
		t.Fatalf("replay at the window edge = %v, want ErrTicketReplay", err)
	}
	if err := b.AdvanceTick(1); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	if _, err := b.Redeem(ticket.ID, "alice"); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("replay after the window = %v, want ErrTicketExpired", err)
	}
	if stats := b.Stats(); stats.Replays != 1 || stats.Expired != 1 {
		t.Fatalf("Stats() = %+v, want one replay and one expiry", stats)
	}
}

func TestRollGenerationExpiresLiveTickets(t *testing.T) {
	b := impl.NewTicketReplayBucket(testBucketLimits())
	trackTestBucketSubject(t, b, "alice")
	ticket := drawTestTicket(t, b, "alice")
	gen, err := b.RollGeneration()
	if err != nil {
		t.Fatalf("RollGeneration: %v", err)
	}
	if gen != 2 || b.Generation() != 2 {
		t.Fatalf("RollGeneration = %d, want generation 2", gen)
	}
	if _, err := b.Redeem(ticket.ID, "alice"); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("redemption across a generation roll = %v, want ErrTicketExpired", err)
	}
	stored, ok := b.Ticket(ticket.ID)
	if !ok || stored.State != impl.TicketExpired {
		t.Fatalf("Ticket = %+v/%v, want the expired state", stored, ok)
	}
	fresh := drawTestTicket(t, b, "alice")
	if fresh.Generation != 2 {
		t.Fatalf("DrawTicket after the roll = %+v, want generation 2", fresh)
	}
	if _, err := b.Redeem(fresh.ID, "alice"); err != nil {
		t.Fatalf("Redeem of a fresh generation-two ticket: %v", err)
	}
	if stats := b.Stats(); stats.Expired != 1 || stats.Redeemed != 1 {
		t.Fatalf("Stats() = %+v, want one expiry and one redemption", stats)
	}
}

func TestRetireTicketStopsRedeem(t *testing.T) {
	b := impl.NewTicketReplayBucket(testBucketLimits())
	trackTestBucketSubject(t, b, "alice")
	ticket := drawTestTicket(t, b, "alice")
	if err := b.RetireTicket(ticket.ID); err != nil {
		t.Fatalf("RetireTicket: %v", err)
	}
	if _, err := b.Redeem(ticket.ID, "alice"); !errors.Is(err, impl.ErrTicketRetired) {
		t.Fatalf("redeem of a retired ticket = %v, want ErrTicketRetired", err)
	}
	stored, ok := b.Ticket(ticket.ID)
	if !ok || stored.State != impl.TicketRetired {
		t.Fatalf("Ticket = %+v/%v, want the retired state", stored, ok)
	}
	if pending, err := b.PendingCount("alice"); err != nil || pending != 0 {
		t.Fatalf("PendingCount = %d/%v, want 0", pending, err)
	}
	if stats := b.Stats(); stats.Retired != 1 || stats.Redeemed != 0 {
		t.Fatalf("Stats() = %+v, want one retired ticket", stats)
	}
}

func TestSubjectCapEnforced(t *testing.T) {
	limits := testBucketLimits()
	limits.MaxSubjects = 2
	b := impl.NewTicketReplayBucket(limits)
	trackTestBucketSubject(t, b, "alice")
	trackTestBucketSubject(t, b, "bob")
	if _, err := b.TrackSubject("carol"); !errors.Is(err, impl.ErrSubjectCap) {
		t.Fatalf("tracking over the subject cap = %v, want ErrSubjectCap", err)
	}
	if count := b.SubjectCount(); count != 2 {
		t.Fatalf("SubjectCount() = %d, want 2", count)
	}
	if stats := b.Stats(); stats.Subjects != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two subjects and one rejection", stats)
	}
}

func TestBucketCapacityAndDrawBudget(t *testing.T) {
	limits := testBucketLimits()
	limits.Capacity = 2
	limits.ScanBudget = 2
	b := impl.NewTicketReplayBucket(limits)
	trackTestBucketSubject(t, b, "alice")
	first := drawTestTicket(t, b, "alice")
	second := drawTestTicket(t, b, "alice")
	for _, ticket := range []impl.TicketView{first, second} {
		if ticket.Scanned < 1 || ticket.Scanned > limits.ScanBudget {
			t.Fatalf("DrawTicket scanned %d records, want 1..%d", ticket.Scanned, limits.ScanBudget)
		}
	}
	if _, err := b.DrawTicket("alice"); !errors.Is(err, impl.ErrBucketEmpty) {
		t.Fatalf("draw on an empty bucket = %v, want ErrBucketEmpty", err)
	}
	if stats := b.Stats(); stats.Issued != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two issued tickets and one rejection", stats)
	}
	if stats := b.Stats(); stats.Scans > int64(2*limits.ScanBudget) {
		t.Fatalf("Stats() = %+v, want scans within the draw budget", stats)
	}
}

func TestExportResumeKeepsBucketsAndWindow(t *testing.T) {
	b := impl.NewTicketReplayBucket(testBucketLimits())
	trackTestBucketSubject(t, b, "alice")
	redeemed := drawTestTicket(t, b, "alice")
	if _, err := b.Redeem(redeemed.ID, "alice"); err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	live := drawTestTicket(t, b, "alice")
	if err := b.AdvanceTick(2); err != nil {
		t.Fatalf("AdvanceTick: %v", err)
	}
	data, err := b.ExportTickets()
	if err != nil {
		t.Fatalf("ExportTickets: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportTickets returned an empty payload")
	}
	target := impl.NewTicketReplayBucket(impl.BucketLimits{
		MaxSubjects:    1,
		Capacity:       1,
		RefillTicks:    1,
		WindowTicks:    1,
		MaxTicketAge:   1,
		BaseDifficulty: 1,
		ScanBudget:     1,
	})
	if err := target.LoadTickets(data); err != nil {
		t.Fatalf("LoadTickets: %v", err)
	}
	if got := target.Limits(); got != testBucketLimits() {
		t.Fatalf("Limits() after LoadTickets = %+v, want %+v", got, testBucketLimits())
	}
	if target.Generation() != 1 || target.Now() != 2 {
		t.Fatalf("Generation/Now after LoadTickets = %d/%d, want 1/2", target.Generation(), target.Now())
	}
	view, ok := target.Subject("alice")
	if !ok {
		t.Fatal("alice missing after LoadTickets")
	}
	if view.Tokens != testBucketLimits().Capacity-2 || view.Difficulty != testBucketLimits().BaseDifficulty || view.Redeemed != 1 || view.Live != 1 {
		t.Fatalf("Subject after LoadTickets = %+v, want the preserved bucket and counters", view)
	}
	if stored, ok := target.Ticket(redeemed.ID); !ok || stored.State != impl.TicketRedeemed {
		t.Fatalf("redeemed ticket after LoadTickets = %+v/%v, want redeemed", stored, ok)
	}
	if stored, ok := target.Ticket(live.ID); !ok || stored.State != impl.TicketLive {
		t.Fatalf("live ticket after LoadTickets = %+v/%v, want live", stored, ok)
	}
	if _, err := target.Redeem(redeemed.ID, "alice"); !errors.Is(err, impl.ErrTicketReplay) {
		t.Fatalf("replay after LoadTickets = %v, want ErrTicketReplay", err)
	}
	if err := target.AdvanceTick(testBucketLimits().WindowTicks + 1); err != nil {
		t.Fatalf("AdvanceTick after LoadTickets: %v", err)
	}
	if _, err := target.Redeem(redeemed.ID, "alice"); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("replay after the loaded window = %v, want ErrTicketExpired", err)
	}
	outcome, err := target.Redeem(live.ID, "alice")
	if err != nil {
		t.Fatalf("Redeem of the loaded live ticket: %v", err)
	}
	if outcome.Generation != 1 || outcome.Subject != "alice" {
		t.Fatalf("Redeem after LoadTickets = %+v, want a generation-one admission", outcome)
	}
}

func TestLoadTicketsRejectsMalformedPayload(t *testing.T) {
	b := impl.NewTicketReplayBucket(testBucketLimits())
	trackTestBucketSubject(t, b, "alice")
	ticket := drawTestTicket(t, b, "alice")
	data, err := b.ExportTickets()
	if err != nil {
		t.Fatalf("ExportTickets: %v", err)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{
		nil,
		{},
		[]byte("not-a-ticket-bucket"),
		data[:len(data)/2],
		corrupt,
		append([]byte{0}, data...),
	}
	for i, payload := range bad {
		if err := b.LoadTickets(payload); !errors.Is(err, impl.ErrBadPayload) {
			t.Fatalf("LoadTickets(payload %d) = %v, want ErrBadPayload", i, err)
		}
		if stored, ok := b.Ticket(ticket.ID); !ok || stored.State != impl.TicketLive {
			t.Fatalf("ticket after rejected payload %d = %+v/%v, want the untouched live ticket", i, stored, ok)
		}
		if view, ok := b.Subject("alice"); !ok || view.Tokens != testBucketLimits().Capacity-1 {
			t.Fatalf("subject after rejected payload %d = %+v/%v, want the untouched bucket", i, view, ok)
		}
	}
}

func TestConcurrentRedeemsOnDistinctSubjects(t *testing.T) {
	limits := testBucketLimits()
	limits.MaxSubjects = 16
	b := impl.NewTicketReplayBucket(limits)
	const workers = 8
	tickets := make([]impl.TicketView, workers)
	for i := 0; i < workers; i++ {
		subject := fmt.Sprintf("user-%02d", i)
		trackTestBucketSubject(t, b, subject)
		tickets[i] = drawTestTicket(t, b, subject)
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	outcomes := make([]impl.RedeemOutcome, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			outcomes[i], errs[i] = b.Redeem(tickets[i].ID, fmt.Sprintf("user-%02d", i))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("redeem %d failed: %v", i, err)
		}
		if outcomes[i].Generation != 1 {
			t.Fatalf("redeem %d = %+v, want a generation-one admission", i, outcomes[i])
		}
	}
	if stats := b.Stats(); stats.Redeemed != workers || stats.Replays != 0 || stats.Issued != workers {
		t.Fatalf("Stats() = %+v, want %d issuances and redemptions", stats, workers)
	}
	for i := 0; i < workers; i++ {
		subject := fmt.Sprintf("user-%02d", i)
		if pending, err := b.PendingCount(subject); err != nil || pending != 0 {
			t.Fatalf("PendingCount(%q) = %d/%v, want 0", subject, pending, err)
		}
		view, ok := b.Subject(subject)
		if !ok || view.Tokens != limits.Capacity-1 || view.Redeemed != 1 {
			t.Fatalf("Subject(%q) = %+v/%v, want one spent token and one redemption", subject, view, ok)
		}
	}
}
