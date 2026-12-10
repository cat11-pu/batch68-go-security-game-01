package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-grpc-stream-auth"
)

const (
	grpcMethod = "GetUser"
)

func testGRPCConfig() impl.Config {
	return impl.Config{
		MaxActiveStreams: 8,
		MaxCredentials:   4,
		MaxTickets:       6,
		MaxScan:          16,
	}
}

func newGRPCAuth(t *testing.T) *impl.GRPCStreamAuth {
	t.Helper()
	return impl.NewGRPCStreamAuth(testGRPCConfig())
}

func mustBind(t *testing.T, auth *impl.GRPCStreamAuth, caller, role string) impl.CredentialView {
	t.Helper()
	view, err := auth.BindCredential(caller, role)
	if err != nil {
		t.Fatalf("BindCredential(%s): %v", caller, err)
	}
	return view
}

func mustIssue(t *testing.T, auth *impl.GRPCStreamAuth, caller string) impl.TicketView {
	t.Helper()
	view, err := auth.IssueTicket(caller)
	if err != nil {
		t.Fatalf("IssueTicket(%s): %v", caller, err)
	}
	return view
}

func mustOpen(t *testing.T, auth *impl.GRPCStreamAuth, caller, ticketID string) impl.OpenReceipt {
	t.Helper()
	receipt, err := auth.OpenStream(caller, ticketID, grpcMethod)
	if err != nil {
		t.Fatalf("OpenStream(%s, %s): %v", caller, ticketID, err)
	}
	return receipt
}

func mustContinue(t *testing.T, auth *impl.GRPCStreamAuth, streamID string, seq uint64) impl.RPCView {
	t.Helper()
	view, err := auth.ContinueStream(streamID, seq)
	if err != nil {
		t.Fatalf("ContinueStream(%s, %d): %v", streamID, seq, err)
	}
	return view
}

func mustClose(t *testing.T, auth *impl.GRPCStreamAuth, streamID string) impl.CloseReport {
	t.Helper()
	report, err := auth.CloseStream(streamID)
	if err != nil {
		t.Fatalf("CloseStream(%s): %v", streamID, err)
	}
	return report
}

func wantGRPCStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewGRPCAuthReportsEmptyState(t *testing.T) {
	auth := impl.NewGRPCStreamAuth(testGRPCConfig())
	if got := auth.Config(); got != testGRPCConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testGRPCConfig())
	}
	if got := auth.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := auth.CredentialCount(); got != 0 {
		t.Fatalf("CredentialCount() = %d, want 0", got)
	}
	if got := auth.Credentials(); len(got) != 0 {
		t.Fatalf("Credentials() = %v, want none", got)
	}
	if view, ok := auth.Credential("caller1"); ok || view.Caller != "" {
		t.Fatalf("Credential(caller1) = %+v/%v, want no caller", view, ok)
	}
	if got := auth.TicketCount(); got != 0 {
		t.Fatalf("TicketCount() = %d, want 0", got)
	}
	if got := auth.Tickets(); len(got) != 0 {
		t.Fatalf("Tickets() = %v, want none", got)
	}
	if view, ok := auth.Ticket("t1"); ok || view.TicketID != "" {
		t.Fatalf("Ticket(t1) = %+v/%v, want no ticket", view, ok)
	}
	if got := auth.StreamCount(); got != 0 {
		t.Fatalf("StreamCount() = %d, want 0", got)
	}
	if got := auth.Streams(); len(got) != 0 {
		t.Fatalf("Streams() = %v, want none", got)
	}
	if view, ok := auth.Stream("s1"); ok || view.StreamID != "" {
		t.Fatalf("Stream(s1) = %+v/%v, want no stream", view, ok)
	}
	if got := auth.ActiveStreams(); got != 0 {
		t.Fatalf("ActiveStreams() = %d, want 0", got)
	}
	if got := auth.SealedBefore(); got != 0 {
		t.Fatalf("SealedBefore() = %d, want 0", got)
	}
	if got := auth.Quota(); got != (impl.QuotaView{Active: 0, Limit: 8, Tickets: 0, TicketLimit: 6, Credentials: 0, CredentialLimit: 4}) {
		t.Fatalf("Quota() = %+v, want an empty quota", got)
	}
	if got := auth.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := auth.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := auth.LastBind(); got != (impl.CredentialView{}) {
		t.Fatalf("LastBind() = %+v, want zero", got)
	}
	if got := auth.LastIssue(); got != (impl.TicketView{}) {
		t.Fatalf("LastIssue() = %+v, want zero", got)
	}
	if got := auth.LastOpen(); got != (impl.OpenReceipt{}) {
		t.Fatalf("LastOpen() = %+v, want zero", got)
	}
	if got := auth.LastContinue(); got != (impl.RPCView{}) {
		t.Fatalf("LastContinue() = %+v, want zero", got)
	}
	if got := auth.LastSeal(); got != (impl.SealReport{}) {
		t.Fatalf("LastSeal() = %+v, want zero", got)
	}
	if got := auth.LastRevoke(); got != (impl.RevokeReport{}) {
		t.Fatalf("LastRevoke() = %+v, want zero", got)
	}
	if err := auth.Validate(); err != nil {
		t.Fatalf("Validate() on an empty authorizer: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	auth := newGRPCAuth(t)
	mustBind(t, auth, "caller1", "reader")
	mustBind(t, auth, "caller2", "writer")
	tightCredentials := testGRPCConfig()
	tightCredentials.MaxCredentials = 1
	if err := auth.Configure(tightCredentials); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the credential count = %v, want ErrConfig", err)
	}
	noStreams := testGRPCConfig()
	noStreams.MaxActiveStreams = 0
	if err := auth.Configure(noStreams); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero stream bound = %v, want ErrConfig", err)
	}
	noTickets := testGRPCConfig()
	noTickets.MaxTickets = 0
	if err := auth.Configure(noTickets); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero ticket budget = %v, want ErrConfig", err)
	}
	noScan := testGRPCConfig()
	noScan.MaxScan = 0
	if err := auth.Configure(noScan); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a zero scan budget = %v, want ErrConfig", err)
	}
	if got := auth.Config(); got != testGRPCConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	wide := impl.Config{
		MaxActiveStreams: 12,
		MaxCredentials:   6,
		MaxTickets:       8,
		MaxScan:          24,
	}
	if err := auth.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	if got := auth.Config(); got != wide {
		t.Fatalf("Config() = %+v, want %+v", got, wide)
	}
	if view := mustBind(t, auth, "caller3", "reader"); view.Revision != 3 {
		t.Fatalf("BindCredential(caller3) = %+v, want revision 3", view)
	}
	stats := auth.Stats()
	if stats.Credentials != 3 || stats.Rejected != 4 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three credentials and four rejections at revision 3", stats)
	}
	if err := auth.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestBindCredentialAndIssueTicket(t *testing.T) {
	auth := newGRPCAuth(t)
	bound := mustBind(t, auth, "caller1", "reader")
	if bound != (impl.CredentialView{Caller: "caller1", Role: "reader", Epoch: 1, Revoked: false, Streams: 0, Revision: 1}) {
		t.Fatalf("BindCredential(caller1) = %+v, want the first epoch at revision 1", bound)
	}
	if view, ok := auth.Credential("caller1"); !ok || view != bound {
		t.Fatalf("Credential(caller1) = %+v/%v, want the bound caller", view, ok)
	}
	if _, err := auth.BindCredential("caller1", "writer"); !errors.Is(err, impl.ErrDuplicateCaller) {
		t.Fatalf("repeated BindCredential = %v, want ErrDuplicateCaller", err)
	}
	if _, err := auth.BindCredential("", "reader"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BindCredential with an empty caller = %v, want ErrArgument", err)
	}
	if _, err := auth.BindCredential("caller2", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BindCredential with an empty role = %v, want ErrArgument", err)
	}
	ticket := mustIssue(t, auth, "caller1")
	if ticket.TicketID == "" || ticket.Caller != "caller1" || ticket.Seq != 1 || ticket.Used || ticket.Sealed || ticket.Revision != 2 {
		t.Fatalf("IssueTicket(caller1) = %+v, want the first ticket at revision 2", ticket)
	}
	if view, ok := auth.Ticket(ticket.TicketID); !ok || view != ticket {
		t.Fatalf("Ticket(%s) = %+v/%v, want the issued ticket", ticket.TicketID, view, ok)
	}
	if _, err := auth.IssueTicket("ghost"); !errors.Is(err, impl.ErrUnknownCaller) {
		t.Fatalf("IssueTicket for an unknown caller = %v, want ErrUnknownCaller", err)
	}
	stats := auth.Stats()
	if stats.Credentials != 1 || stats.Tickets != 1 || stats.Rejected != 3 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want three rejections at revision 2", stats)
	}
	if err := auth.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOpenAndContinueStream(t *testing.T) {
	auth := newGRPCAuth(t)
	mustBind(t, auth, "caller1", "reader")
	ticket := mustIssue(t, auth, "caller1")
	opened := mustOpen(t, auth, "caller1", ticket.TicketID)
	if opened.StreamID == "" || opened.TicketID != ticket.TicketID || opened.Caller != "caller1" ||
		opened.Method != grpcMethod || opened.Active != 1 || opened.Limit != 8 || opened.Revision != 3 {
		t.Fatalf("OpenStream = %+v, want the first stream at revision 3", opened)
	}
	if view, ok := auth.Stream(opened.StreamID); !ok || view != (impl.StreamView{
		StreamID: opened.StreamID, TicketID: ticket.TicketID, Caller: "caller1", Method: grpcMethod,
		Closed: false, Revoked: false, Calls: 0, Seq: 0, Revision: 3,
	}) {
		t.Fatalf("Stream(%s) = %+v/%v, want the open stream", opened.StreamID, view, ok)
	}
	first := mustContinue(t, auth, opened.StreamID, 1)
	if first != (impl.RPCView{StreamID: opened.StreamID, Caller: "caller1", Method: grpcMethod, Seq: 1, Calls: 1, Revision: 4}) {
		t.Fatalf("ContinueStream(%s, 1) = %+v, want the first RPC at revision 4", opened.StreamID, first)
	}
	second := mustContinue(t, auth, opened.StreamID, 2)
	if second.Seq != 2 || second.Calls != 2 || second.Revision != 5 {
		t.Fatalf("ContinueStream(%s, 2) = %+v, want the second RPC at revision 5", opened.StreamID, second)
	}
	closed := mustClose(t, auth, opened.StreamID)
	if closed != (impl.CloseReport{StreamID: opened.StreamID, Active: 0, Revision: 6}) {
		t.Fatalf("CloseStream(%s) = %+v, want the slot freed at revision 6", opened.StreamID, closed)
	}
	if view, ok := auth.Stream(opened.StreamID); !ok || !view.Closed || view.Calls != 2 {
		t.Fatalf("Stream(%s) after the close = %+v/%v, want it closed with two calls", opened.StreamID, view, ok)
	}
	stats := auth.Stats()
	if stats.Opens != 1 || stats.Continues != 2 || stats.Closes != 1 || stats.Active != 0 || stats.Revision != 6 {
		t.Fatalf("Stats() = %+v, want two RPCs at revision 6", stats)
	}
	if err := auth.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestMultipleStreamsAndTicketReuse(t *testing.T) {
	auth := newGRPCAuth(t)
	mustBind(t, auth, "caller1", "reader")
	first := mustIssue(t, auth, "caller1")
	second := mustIssue(t, auth, "caller1")
	streamOne := mustOpen(t, auth, "caller1", first.TicketID)
	streamTwo := mustOpen(t, auth, "caller1", second.TicketID)
	if got := auth.ActiveStreams(); got != 2 {
		t.Fatalf("ActiveStreams() = %d, want 2", got)
	}
	if got := auth.StreamCount(); got != 2 {
		t.Fatalf("StreamCount() = %d, want 2", got)
	}
	if _, err := auth.OpenStream("caller1", first.TicketID, grpcMethod); !errors.Is(err, impl.ErrTicketUsed) {
		t.Fatalf("second OpenStream with the same ticket = %v, want ErrTicketUsed", err)
	}
	closed := mustClose(t, auth, streamOne.StreamID)
	if closed.Active != 1 {
		t.Fatalf("CloseStream(%s) = %+v, want one active stream left", streamOne.StreamID, closed)
	}
	if _, err := auth.OpenStream("caller1", first.TicketID, grpcMethod); !errors.Is(err, impl.ErrTicketUsed) {
		t.Fatalf("OpenStream with a closed stream ticket = %v, want ErrTicketUsed", err)
	}
	progress := mustContinue(t, auth, streamTwo.StreamID, 7)
	if progress.Seq != 7 || progress.Revision != 7 {
		t.Fatalf("ContinueStream(%s) = %+v, want revision 7", streamTwo.StreamID, progress)
	}
	stats := auth.Stats()
	if stats.Opens != 2 || stats.Closes != 1 || stats.Rejected != 2 || stats.Active != 1 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want two opens and one close at revision 7", stats)
	}
	if err := auth.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRevokeAndReinstateCredential(t *testing.T) {
	auth := newGRPCAuth(t)
	mustBind(t, auth, "caller1", "reader")
	ticket := mustIssue(t, auth, "caller1")
	mustOpen(t, auth, "caller1", ticket.TicketID)
	report, err := auth.RevokeCredential("caller1")
	if err != nil {
		t.Fatalf("RevokeCredential(caller1): %v", err)
	}
	if report != (impl.RevokeReport{Caller: "caller1", Revision: 4}) {
		t.Fatalf("RevokeCredential(caller1) = %+v, want revision 4", report)
	}
	if view, ok := auth.Credential("caller1"); !ok || !view.Revoked || view.Epoch != 2 {
		t.Fatalf("Credential(caller1) after the revocation = %+v/%v, want it revoked at epoch 2", view, ok)
	}
	if _, err := auth.IssueTicket("caller1"); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("IssueTicket for a revoked caller = %v, want ErrRevoked", err)
	}
	restored, err := auth.ReinstateCredential("caller1")
	if err != nil {
		t.Fatalf("ReinstateCredential(caller1): %v", err)
	}
	if restored.Revoked || restored.Epoch != 3 || restored.Revision != 5 {
		t.Fatalf("ReinstateCredential(caller1) = %+v, want the third epoch at revision 5", restored)
	}
	fresh := mustIssue(t, auth, "caller1")
	opened := mustOpen(t, auth, "caller1", fresh.TicketID)
	if opened.Active != 1 || opened.Revision != 7 {
		t.Fatalf("OpenStream after the reinstatement = %+v, want one active stream at revision 7", opened)
	}
	stats := auth.Stats()
	if stats.Revokes != 1 || stats.Issues != 2 || stats.Opens != 2 || stats.Rejected != 1 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want one revocation at revision 7", stats)
	}
	if err := auth.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSealTicketsKeepsNewest(t *testing.T) {
	auth := newGRPCAuth(t)
	mustBind(t, auth, "caller1", "reader")
	tickets := make([]impl.TicketView, 0, 5)
	for i := 0; i < 5; i++ {
		tickets = append(tickets, mustIssue(t, auth, "caller1"))
	}
	for i := 0; i < 3; i++ {
		mustOpen(t, auth, "caller1", tickets[i].TicketID)
	}
	report, err := auth.SealTickets(2)
	if err != nil {
		t.Fatalf("SealTickets(2): %v", err)
	}
	if report.Sealed != 3 || report.Remaining != 2 || report.Scanned != 5 || report.Revision != 10 {
		t.Fatalf("SealTickets(2) = %+v, want three tickets sealed at revision 10", report)
	}
	if got := auth.LastSeal(); got != report {
		t.Fatalf("LastSeal() = %+v, want %+v", got, report)
	}
	if got := auth.TicketCount(); got != 2 {
		t.Fatalf("TicketCount() = %d, want 2", got)
	}
	if view, ok := auth.Ticket(tickets[0].TicketID); ok || view.TicketID != "" {
		t.Fatalf("Ticket(%s) = %+v/%v, want the sealed ticket dropped", tickets[0].TicketID, view, ok)
	}
	if view, ok := auth.Ticket(tickets[4].TicketID); !ok || view.Seq != 5 {
		t.Fatalf("Ticket(%s) = %+v/%v, want the newest ticket kept", tickets[4].TicketID, view, ok)
	}
	stats := auth.Stats()
	if stats.Seals != 1 || stats.SealedCount != 3 || stats.Rejected != 0 || stats.Revision != 10 {
		t.Fatalf("Stats() = %+v, want one seal pass at revision 10", stats)
	}
	if err := auth.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadStreamArguments(t *testing.T) {
	auth := newGRPCAuth(t)
	mustBind(t, auth, "caller1", "reader")
	ticket := mustIssue(t, auth, "caller1")
	if _, err := auth.OpenStream("", ticket.TicketID, grpcMethod); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenStream with an empty caller = %v, want ErrArgument", err)
	}
	if _, err := auth.OpenStream("caller1", "bogus", grpcMethod); !errors.Is(err, impl.ErrUnknownTicket) {
		t.Fatalf("OpenStream with a malformed ticket = %v, want ErrUnknownTicket", err)
	}
	if _, err := auth.OpenStream("caller1", ticket.TicketID, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenStream with an empty method = %v, want ErrArgument", err)
	}
	if _, err := auth.OpenStream("ghost", ticket.TicketID, grpcMethod); !errors.Is(err, impl.ErrUnknownCaller) {
		t.Fatalf("OpenStream for an unknown caller = %v, want ErrUnknownCaller", err)
	}
	opened := mustOpen(t, auth, "caller1", ticket.TicketID)
	if _, err := auth.OpenStream("caller1", ticket.TicketID, grpcMethod); !errors.Is(err, impl.ErrTicketUsed) {
		t.Fatalf("second OpenStream with the same ticket = %v, want ErrTicketUsed", err)
	}
	if _, err := auth.ContinueStream("s-99", 1); !errors.Is(err, impl.ErrUnknownStream) {
		t.Fatalf("ContinueStream for an unknown stream = %v, want ErrUnknownStream", err)
	}
	if _, err := auth.ContinueStream(opened.StreamID, 0); !errors.Is(err, impl.ErrSequence) {
		t.Fatalf("ContinueStream with a zero sequence = %v, want ErrSequence", err)
	}
	mustContinue(t, auth, opened.StreamID, 1)
	if _, err := auth.ContinueStream(opened.StreamID, 1); !errors.Is(err, impl.ErrSequence) {
		t.Fatalf("repeated sequence = %v, want ErrSequence", err)
	}
	if _, err := auth.ContinueStream(opened.StreamID, 0); !errors.Is(err, impl.ErrSequence) {
		t.Fatalf("sequence below the last one = %v, want ErrSequence", err)
	}
	if _, err := auth.CloseStream("s-99"); !errors.Is(err, impl.ErrUnknownStream) {
		t.Fatalf("CloseStream for an unknown stream = %v, want ErrUnknownStream", err)
	}
	mustClose(t, auth, opened.StreamID)
	if _, err := auth.ContinueStream(opened.StreamID, 2); !errors.Is(err, impl.ErrStreamClosed) {
		t.Fatalf("ContinueStream on a closed stream = %v, want ErrStreamClosed", err)
	}
	if _, err := auth.CloseStream(opened.StreamID); !errors.Is(err, impl.ErrStreamClosed) {
		t.Fatalf("repeated CloseStream = %v, want ErrStreamClosed", err)
	}
	stats := auth.Stats()
	if stats.Rejected != 12 || stats.Opens != 1 || stats.Closes != 1 || stats.Revision != 5 {
		t.Fatalf("Stats() = %+v, want twelve rejections at revision 5", stats)
	}
	if err := auth.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadCredentialAndTicketArguments(t *testing.T) {
	auth := newGRPCAuth(t)
	if _, err := auth.BindCredential("", "reader"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BindCredential with an empty caller = %v, want ErrArgument", err)
	}
	if _, err := auth.BindCredential("caller1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BindCredential with an empty role = %v, want ErrArgument", err)
	}
	mustBind(t, auth, "caller1", "reader")
	if _, err := auth.BindCredential("caller1", "writer"); !errors.Is(err, impl.ErrDuplicateCaller) {
		t.Fatalf("repeated BindCredential = %v, want ErrDuplicateCaller", err)
	}
	if _, err := auth.IssueTicket("ghost"); !errors.Is(err, impl.ErrUnknownCaller) {
		t.Fatalf("IssueTicket for an unknown caller = %v, want ErrUnknownCaller", err)
	}
	if _, err := auth.RevokeCredential("ghost"); !errors.Is(err, impl.ErrUnknownCaller) {
		t.Fatalf("RevokeCredential for an unknown caller = %v, want ErrUnknownCaller", err)
	}
	if _, err := auth.RevokeCredential("caller1"); err != nil {
		t.Fatalf("RevokeCredential(caller1): %v", err)
	}
	if _, err := auth.RevokeCredential("caller1"); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("repeated RevokeCredential = %v, want ErrRevoked", err)
	}
	if _, err := auth.ReinstateCredential("caller1"); err != nil {
		t.Fatalf("ReinstateCredential(caller1): %v", err)
	}
	if _, err := auth.ReinstateCredential("caller1"); !errors.Is(err, impl.ErrNotRevoked) {
		t.Fatalf("repeated ReinstateCredential = %v, want ErrNotRevoked", err)
	}
	stats := auth.Stats()
	if stats.Rejected != 7 || stats.Revokes != 1 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want seven rejections at revision 3", stats)
	}
	if err := auth.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadSealAndStreamLookups(t *testing.T) {
	auth := newGRPCAuth(t)
	mustBind(t, auth, "caller1", "reader")
	mustIssue(t, auth, "caller1")
	if _, err := auth.SealTickets(0); !errors.Is(err, impl.ErrSealKeep) {
		t.Fatalf("SealTickets with a zero budget = %v, want ErrSealKeep", err)
	}
	if _, err := auth.SealTickets(-1); !errors.Is(err, impl.ErrSealKeep) {
		t.Fatalf("SealTickets with a negative budget = %v, want ErrSealKeep", err)
	}
	if _, err := auth.CloseStream("s-99"); !errors.Is(err, impl.ErrUnknownStream) {
		t.Fatalf("CloseStream for an unknown stream = %v, want ErrUnknownStream", err)
	}
	if _, err := auth.ContinueStream("s-99", 1); !errors.Is(err, impl.ErrUnknownStream) {
		t.Fatalf("ContinueStream for an unknown stream = %v, want ErrUnknownStream", err)
	}
	if _, err := auth.RevokeCredential("ghost"); !errors.Is(err, impl.ErrUnknownCaller) {
		t.Fatalf("RevokeCredential for an unknown caller = %v, want ErrUnknownCaller", err)
	}
	if _, err := auth.ReinstateCredential("ghost"); !errors.Is(err, impl.ErrUnknownCaller) {
		t.Fatalf("ReinstateCredential for an unknown caller = %v, want ErrUnknownCaller", err)
	}
	if view, ok := auth.Credential("ghost"); ok || view.Caller != "" {
		t.Fatalf("Credential(ghost) = %+v/%v, want no caller", view, ok)
	}
	stats := auth.Stats()
	if stats.Rejected != 6 || stats.Revision != 2 {
		t.Fatalf("Stats() = %+v, want six rejections at revision 2", stats)
	}
	if err := auth.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestStreamCredentialAndTicketQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxActiveStreams: 2,
		MaxCredentials:   2,
		MaxTickets:       2,
		MaxScan:          8,
	}
	auth := impl.NewGRPCStreamAuth(cfg)
	mustBind(t, auth, "caller1", "reader")
	mustBind(t, auth, "caller2", "reader")
	if _, err := auth.BindCredential("caller3", "reader"); !errors.Is(err, impl.ErrCredentialLimit) {
		t.Fatalf("BindCredential past the credential budget = %v, want ErrCredentialLimit", err)
	}
	first := mustIssue(t, auth, "caller1")
	second := mustIssue(t, auth, "caller2")
	if _, err := auth.IssueTicket("caller1"); !errors.Is(err, impl.ErrTicketLimit) {
		t.Fatalf("IssueTicket past the ticket budget = %v, want ErrTicketLimit", err)
	}
	streamOne := mustOpen(t, auth, "caller1", first.TicketID)
	mustOpen(t, auth, "caller2", second.TicketID)
	sealed, err := auth.SealTickets(1)
	if err != nil {
		t.Fatalf("SealTickets(1): %v", err)
	}
	if sealed.Sealed != 1 || sealed.Remaining != 1 {
		t.Fatalf("SealTickets(1) = %+v, want one ticket sealed", sealed)
	}
	third := mustIssue(t, auth, "caller1")
	if _, err := auth.OpenStream("caller1", third.TicketID, grpcMethod); !errors.Is(err, impl.ErrStreamLimit) {
		t.Fatalf("OpenStream past the active-stream bound = %v, want ErrStreamLimit", err)
	}
	closed := mustClose(t, auth, streamOne.StreamID)
	if closed.Active != 1 {
		t.Fatalf("CloseStream(%s) = %+v, want one active stream left", streamOne.StreamID, closed)
	}
	opened := mustOpen(t, auth, "caller1", third.TicketID)
	if opened.Active != 2 {
		t.Fatalf("OpenStream after the close = %+v, want two active streams", opened)
	}
	stats := auth.Stats()
	if stats.Rejected != 3 || stats.Seals != 1 || stats.Revision != 10 {
		t.Fatalf("Stats() = %+v, want three rejections at revision 10", stats)
	}
	if err := auth.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSealBudgetAndScan(t *testing.T) {
	auth := newGRPCAuth(t)
	mustBind(t, auth, "caller1", "reader")
	for i := 0; i < 6; i++ {
		mustIssue(t, auth, "caller1")
	}
	first, err := auth.SealTickets(3)
	if err != nil {
		t.Fatalf("SealTickets(3): %v", err)
	}
	if first.Sealed != 3 || first.Remaining != 3 || first.Scanned != 6 || first.Revision != 8 {
		t.Fatalf("SealTickets(3) = %+v, want three tickets sealed at revision 8", first)
	}
	if got := auth.TicketCount(); got != 3 {
		t.Fatalf("TicketCount() = %d, want 3", got)
	}
	again, err := auth.SealTickets(3)
	if err != nil {
		t.Fatalf("repeated SealTickets(3): %v", err)
	}
	if again.Sealed != 0 || again.Remaining != 3 || again.Scanned != 3 || again.Revision != 8 {
		t.Fatalf("repeated SealTickets(3) = %+v, want no change at revision 8", again)
	}
	if _, err := auth.SealTickets(0); !errors.Is(err, impl.ErrSealKeep) {
		t.Fatalf("SealTickets with a zero budget = %v, want ErrSealKeep", err)
	}
	stats := auth.Stats()
	if stats.Seals != 2 || stats.SealedCount != 3 || stats.Rejected != 1 || stats.Revision != 8 {
		t.Fatalf("Stats() = %+v, want one effective seal at revision 8", stats)
	}
	if err := auth.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsStreams(t *testing.T) {
	source := newGRPCAuth(t)
	mustBind(t, source, "caller1", "reader")
	mustBind(t, source, "caller2", "writer")
	first := mustIssue(t, source, "caller1")
	second := mustIssue(t, source, "caller1")
	stream := mustOpen(t, source, "caller1", first.TicketID)
	mustContinue(t, source, stream.StreamID, 1)
	mustIssue(t, source, "caller1")
	if _, err := source.SealTickets(2); err != nil {
		t.Fatalf("SealTickets(2): %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := impl.NewGRPCStreamAuth(impl.Config{
		MaxActiveStreams: 12,
		MaxCredentials:   8,
		MaxTickets:       10,
		MaxScan:          32,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testGRPCConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 8 {
		t.Fatalf("Generation() after restore = %d, want 8", got)
	}
	if got := fresh.CredentialCount(); got != 2 {
		t.Fatalf("CredentialCount() after restore = %d, want 2", got)
	}
	if got := fresh.TicketCount(); got != 2 {
		t.Fatalf("TicketCount() after restore = %d, want 2", got)
	}
	if got := fresh.StreamCount(); got != 1 {
		t.Fatalf("StreamCount() after restore = %d, want 1", got)
	}
	if got := fresh.ActiveStreams(); got != 1 {
		t.Fatalf("ActiveStreams() after restore = %d, want 1", got)
	}
	progress := mustContinue(t, fresh, stream.StreamID, 2)
	if progress.Seq != 2 || progress.Calls != 2 || progress.Revision != 9 {
		t.Fatalf("ContinueStream after restore = %+v, want the second RPC at revision 9", progress)
	}
	opened := mustOpen(t, fresh, "caller1", second.TicketID)
	if opened.Caller != "caller1" || opened.Revision != 10 {
		t.Fatalf("OpenStream after restore = %+v, want revision 10", opened)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Continues != 2 || stats.Opens != 2 || stats.Revision != 10 {
		t.Fatalf("Stats() after restore = %+v, want the snapshot counters plus the continued work", stats)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoreRejectsMalformedPayloads(t *testing.T) {
	auth := newGRPCAuth(t)
	mustBind(t, auth, "caller1", "reader")
	ticket := mustIssue(t, auth, "caller1")
	mustOpen(t, auth, "caller1", ticket.TicketID)
	data, err := auth.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-stream-auth-snapshot"), data[:len(data)/2]} {
		if err := auth.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if got := auth.Generation(); got != 3 {
			t.Fatalf("Generation() after rejected payload %d = %d, want 3", i, got)
		}
		if got := auth.CredentialCount(); got != 1 {
			t.Fatalf("CredentialCount() after rejected payload %d = %d, want 1", i, got)
		}
		if got := auth.StreamCount(); got != 1 {
			t.Fatalf("StreamCount() after rejected payload %d = %d, want 1", i, got)
		}
		if got := auth.ActiveStreams(); got != 1 {
			t.Fatalf("ActiveStreams() after rejected payload %d = %d, want 1", i, got)
		}
	}
	if got := auth.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want 0", got)
	}
	if err := auth.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConcurrentOpensOnDistinctCallers(t *testing.T) {
	auth := newGRPCAuth(t)
	callers := []string{"p0", "p1", "p2", "p3"}
	tickets := make(map[string]impl.TicketView, len(callers))
	for _, caller := range callers {
		mustBind(t, auth, caller, "reader")
		tickets[caller] = mustIssue(t, auth, caller)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(callers))
	for _, caller := range callers {
		wg.Add(1)
		go func(name string, ticketID string) {
			defer wg.Done()
			if _, err := auth.OpenStream(name, ticketID, grpcMethod); err != nil {
				failures <- err
			}
		}(caller, tickets[caller].TicketID)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("OpenStream: %v", err)
	}
	if got := auth.ActiveStreams(); got != 4 {
		t.Fatalf("ActiveStreams() = %d, want 4", got)
	}
	for _, caller := range callers {
		if view, ok := auth.Credential(caller); !ok || view.Streams != 1 {
			t.Fatalf("Credential(%s) = %+v/%v, want one stream", caller, view, ok)
		}
	}
	stats := auth.Stats()
	if stats.Opens != 4 || stats.Credentials != 4 || stats.Tickets != 4 || stats.Rejected != 0 || stats.Revision != 12 {
		t.Fatalf("Stats() = %+v, want four concurrent opens at revision 12", stats)
	}
	if err := auth.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}
