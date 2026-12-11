package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-infra-tcp-retransmit-ledger"
)

func testLedgerLimits() impl.LedgerLimits {
	return impl.LedgerLimits{
		MaxConnections:     8,
		MaxGroupsPerConn:   8,
		CongestionWindow:   4,
		MaxTicketsPerEpoch: 2,
		MaxCompareTickets:  6,
		MaxRetransmitBytes: 4000,
	}
}

func openTestConnection(t *testing.T, l *impl.RetransmitLedger, connID string, initialSeq int64) impl.ConnectionView {
	t.Helper()
	view, err := l.OpenConnection(connID, initialSeq)
	if err != nil {
		t.Fatalf("OpenConnection(%q, %d): %v", connID, initialSeq, err)
	}
	return view
}

func establishTestConnection(t *testing.T, l *impl.RetransmitLedger, connID string, initialSeq int64) impl.ConnectionView {
	t.Helper()
	openTestConnection(t, l, connID, initialSeq)
	view, err := l.EstablishConnection(connID)
	if err != nil {
		t.Fatalf("EstablishConnection(%q): %v", connID, err)
	}
	return view
}

func sendTestGroup(t *testing.T, l *impl.RetransmitLedger, connID string, seq, length int64) impl.GroupView {
	t.Helper()
	view, err := l.SendGroup(connID, seq, length)
	if err != nil {
		t.Fatalf("SendGroup(%q, %d, %d): %v", connID, seq, length, err)
	}
	return view
}

func dropTestGroup(t *testing.T, l *impl.RetransmitLedger, connID string, seq int64) impl.GroupView {
	t.Helper()
	view, err := l.DropGroup(connID, seq)
	if err != nil {
		t.Fatalf("DropGroup(%q, %d): %v", connID, seq, err)
	}
	return view
}

func grantTestTicket(t *testing.T, l *impl.RetransmitLedger, connID string, seq int64) impl.GrantView {
	t.Helper()
	view, err := l.GrantTicket(connID, seq)
	if err != nil {
		t.Fatalf("GrantTicket(%q, %d): %v", connID, seq, err)
	}
	return view
}

func TestSetBudgetAdoptsLedgerLimits(t *testing.T) {
	l := impl.NewRetransmitLedger(testLedgerLimits())
	next := impl.LedgerLimits{
		MaxConnections:     16,
		MaxGroupsPerConn:   12,
		CongestionWindow:   8,
		MaxTicketsPerEpoch: 4,
		MaxCompareTickets:  8,
		MaxRetransmitBytes: 8000,
	}
	if err := l.SetBudget(next); err != nil {
		t.Fatalf("SetBudget: %v", err)
	}
	if got := l.Budget(); got != next {
		t.Fatalf("Budget() = %+v, want %+v", got, next)
	}
	bad := next
	bad.MaxRetransmitBytes = 0
	if err := l.SetBudget(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("SetBudget with a zero byte budget = %v, want ErrInvalidArgument", err)
	}
	if got := l.Budget(); got != next {
		t.Fatalf("Budget() after a rejected SetBudget = %+v, want the previous bounds %+v", got, next)
	}
}

func TestOpenConnectionStartsSynSent(t *testing.T) {
	l := impl.NewRetransmitLedger(testLedgerLimits())
	view := openTestConnection(t, l, "conn-a", 100)
	if view.ConnID != "conn-a" || view.State != impl.ConnSynSent || view.Congestion != impl.CongestionSlowStart {
		t.Fatalf("OpenConnection = %+v, want a syn_sent connection in slow start", view)
	}
	if view.Epoch != 1 || view.Cwnd != 4 || view.SndNxt != 100 || view.BudgetLeft != 4000 {
		t.Fatalf("OpenConnection = %+v, want epoch 1, window 4 and the full budget", view)
	}
	if view.Pending != 0 || view.Sacked != 0 || view.Outstanding != 0 {
		t.Fatalf("OpenConnection = %+v, want an empty flight and ticket account", view)
	}
	stored, ok := l.Connection("conn-a")
	if !ok || stored != view {
		t.Fatalf("Connection = %+v/%v, want the opened connection", stored, ok)
	}
	if list := l.Connections(); len(list) != 1 || list[0] != "conn-a" {
		t.Fatalf("Connections() = %+v, want the opened connection", list)
	}
	if got := l.CongestionWindow("conn-a"); got != 4 {
		t.Fatalf("CongestionWindow = %d, want 4", got)
	}
	if got := l.CongestionEpoch("conn-a"); got != 1 {
		t.Fatalf("CongestionEpoch = %d, want 1", got)
	}
	if got := l.PendingGroups("conn-a"); got != 0 {
		t.Fatalf("PendingGroups = %d, want 0", got)
	}
	if got := l.InFlightBytes("conn-a"); got != 0 {
		t.Fatalf("InFlightBytes = %d, want 0", got)
	}
	if _, err := l.OpenConnection("conn-a", 200); !errors.Is(err, impl.ErrConnectionExists) {
		t.Fatalf("duplicate connection = %v, want ErrConnectionExists", err)
	}
	if _, err := l.OpenConnection("", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty connection identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.OpenConnection("conn-b", -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative initial sequence = %v, want ErrInvalidArgument", err)
	}
}

func TestEstablishConnectionEntersSlowStart(t *testing.T) {
	l := impl.NewRetransmitLedger(testLedgerLimits())
	view := establishTestConnection(t, l, "conn-a", 100)
	if view.State != impl.ConnEstablished || view.Congestion != impl.CongestionSlowStart {
		t.Fatalf("EstablishConnection = %+v, want an established slow-start connection", view)
	}
	if view.Epoch != 1 || view.Cwnd != 4 || view.Outstanding != 0 {
		t.Fatalf("EstablishConnection = %+v, want epoch 1 with the configured window", view)
	}
	if _, err := l.EstablishConnection("conn-a"); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("second EstablishConnection = %v, want ErrConnectionState", err)
	}
	if _, err := l.EstablishConnection("ghost"); !errors.Is(err, impl.ErrConnectionMissing) {
		t.Fatalf("EstablishConnection on an unknown connection = %v, want ErrConnectionMissing", err)
	}
}

func TestSendGroupsReportInFlight(t *testing.T) {
	l := impl.NewRetransmitLedger(testLedgerLimits())
	establishTestConnection(t, l, "conn-a", 100)
	first := sendTestGroup(t, l, "conn-a", 100, 100)
	if first.ConnID != "conn-a" || first.Seq != 100 || first.Length != 100 || first.State != impl.GroupSent {
		t.Fatalf("SendGroup = %+v, want a sent hundred-byte group at sequence 100", first)
	}
	if first.Attempts != 0 || first.Epoch != 1 {
		t.Fatalf("SendGroup = %+v, want no attempts in epoch 1", first)
	}
	second := sendTestGroup(t, l, "conn-a", 200, 150)
	conn, ok := l.Connection("conn-a")
	if !ok || conn.SndNxt != 350 || conn.Pending != 2 {
		t.Fatalf("Connection = %+v/%v, want SndNxt 350 with two pending groups", conn, ok)
	}
	if got := l.InFlightBytes("conn-a"); got != 250 {
		t.Fatalf("InFlightBytes = %d, want 250", got)
	}
	stored, ok := l.GroupAt("conn-a", 200)
	if !ok || stored != second {
		t.Fatalf("GroupAt = %+v/%v, want the second group", stored, ok)
	}
	if _, err := l.SendGroup("conn-a", 999, 10); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("group with a sequence gap = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.SendGroup("conn-a", 350, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero-length group = %v, want ErrInvalidArgument", err)
	}
	if stats := l.Stats(); stats.Groups != 2 || stats.Pending != 2 {
		t.Fatalf("Stats() = %+v, want two pending groups", stats)
	}
}

func TestSackGroupAdvancesPending(t *testing.T) {
	l := impl.NewRetransmitLedger(testLedgerLimits())
	establishTestConnection(t, l, "conn-a", 100)
	sendTestGroup(t, l, "conn-a", 100, 100)
	sendTestGroup(t, l, "conn-a", 200, 100)
	sendTestGroup(t, l, "conn-a", 300, 100)
	sack, err := l.SackGroup("conn-a", 100)
	if err != nil {
		t.Fatalf("SackGroup: %v", err)
	}
	if sack.ConnID != "conn-a" || sack.Seq != 100 || sack.Sacked != 1 || sack.Pending != 2 || sack.Epoch != 1 {
		t.Fatalf("SackGroup = %+v, want one sacked group with two pending", sack)
	}
	if got := l.SackedCount("conn-a"); got != 1 {
		t.Fatalf("SackedCount = %d, want 1", got)
	}
	if got := l.PendingGroups("conn-a"); got != 2 {
		t.Fatalf("PendingGroups = %d, want 2", got)
	}
	if got := l.InFlightBytes("conn-a"); got != 200 {
		t.Fatalf("InFlightBytes = %d, want 200", got)
	}
	group, ok := l.GroupAt("conn-a", 100)
	if !ok || group.State != impl.GroupSacked {
		t.Fatalf("GroupAt = %+v/%v, want the group sacked", group, ok)
	}
	if _, err := l.SackGroup("conn-a", 100); !errors.Is(err, impl.ErrGroupSacked) {
		t.Fatalf("second SackGroup = %v, want ErrGroupSacked", err)
	}
	if _, err := l.SackGroup("conn-a", 999); !errors.Is(err, impl.ErrGroupMissing) {
		t.Fatalf("SackGroup on an unknown group = %v, want ErrGroupMissing", err)
	}
}

func TestDropGroupMarksLostAndGrantTicket(t *testing.T) {
	l := impl.NewRetransmitLedger(testLedgerLimits())
	establishTestConnection(t, l, "conn-a", 100)
	sendTestGroup(t, l, "conn-a", 100, 100)
	lost := dropTestGroup(t, l, "conn-a", 100)
	if lost.State != impl.GroupLost {
		t.Fatalf("DropGroup = %+v, want the group lost", lost)
	}
	grant := grantTestTicket(t, l, "conn-a", 100)
	if grant.Ticket.ConnID != "conn-a" || grant.Ticket.Seq != 100 || grant.Ticket.State != impl.TicketIssued {
		t.Fatalf("GrantTicket = %+v, want an issued ticket for sequence 100", grant)
	}
	if grant.Ticket.Bytes != 100 || grant.Ticket.Epoch != 1 || grant.BudgetLeft != 3900 {
		t.Fatalf("GrantTicket = %+v, want 100 bytes reserved in epoch 1", grant)
	}
	if grant.Compared < 0 || grant.Compared > 6 {
		t.Fatalf("GrantTicket compared %d tickets, want 0..6", grant.Compared)
	}
	group, ok := l.GroupAt("conn-a", 100)
	if !ok || group.State != impl.GroupRetransmitted || group.Attempts != 1 || group.Epoch != 1 {
		t.Fatalf("GroupAt = %+v/%v, want the group retransmitted once", group, ok)
	}
	if got := l.OutstandingTickets("conn-a"); got != 1 {
		t.Fatalf("OutstandingTickets = %d, want 1", got)
	}
	conn, ok := l.Connection("conn-a")
	if !ok || conn.BudgetLeft != 3900 || conn.Outstanding != 1 {
		t.Fatalf("Connection = %+v/%v, want the reserved budget and one ticket", conn, ok)
	}
	redeemed, err := l.RedeemTicket("conn-a", grant.Ticket.TicketID)
	if err != nil {
		t.Fatalf("RedeemTicket: %v", err)
	}
	if redeemed.State != impl.TicketRedeemed {
		t.Fatalf("RedeemTicket = %+v, want the ticket redeemed", redeemed)
	}
	if got := l.OutstandingTickets("conn-a"); got != 0 {
		t.Fatalf("OutstandingTickets = %d, want 0", got)
	}
	if _, err := l.RedeemTicket("conn-a", grant.Ticket.TicketID); !errors.Is(err, impl.ErrTicketSpent) {
		t.Fatalf("second RedeemTicket = %v, want ErrTicketSpent", err)
	}
	if _, err := l.RevokeTicket("conn-a", grant.Ticket.TicketID); !errors.Is(err, impl.ErrTicketSpent) {
		t.Fatalf("RevokeTicket after redemption = %v, want ErrTicketSpent", err)
	}
	if tickets := l.TicketsOf("conn-a"); len(tickets) != 1 || tickets[0].State != impl.TicketRedeemed {
		t.Fatalf("TicketsOf = %+v, want the single redeemed ticket", tickets)
	}
}

func TestGrantTicketRejectsDuplicateAndRedeemOnce(t *testing.T) {
	l := impl.NewRetransmitLedger(testLedgerLimits())
	establishTestConnection(t, l, "conn-a", 100)
	sendTestGroup(t, l, "conn-a", 100, 100)
	dropTestGroup(t, l, "conn-a", 100)
	first := grantTestTicket(t, l, "conn-a", 100)
	if _, err := l.GrantTicket("conn-a", 100); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("second grant in the same epoch = %v, want ErrTicketExists", err)
	}
	if _, err := l.RedeemTicket("conn-a", first.Ticket.TicketID); err != nil {
		t.Fatalf("RedeemTicket: %v", err)
	}
	dropTestGroup(t, l, "conn-a", 100)
	if _, err := l.GrantTicket("conn-a", 100); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("grant after redemption in the same epoch = %v, want ErrTicketExists", err)
	}
	if _, err := l.GrantTicket("conn-a", 999); !errors.Is(err, impl.ErrGroupMissing) {
		t.Fatalf("grant on an unknown group = %v, want ErrGroupMissing", err)
	}
	if _, err := l.GrantTicket("ghost", 100); !errors.Is(err, impl.ErrConnectionMissing) {
		t.Fatalf("grant on an unknown connection = %v, want ErrConnectionMissing", err)
	}
	if _, err := l.RedeemTicket("conn-a", 9999); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("redeem of an unknown ticket = %v, want ErrTicketMissing", err)
	}
}

func TestSackRejectsSackedAndMissingGroup(t *testing.T) {
	l := impl.NewRetransmitLedger(testLedgerLimits())
	establishTestConnection(t, l, "conn-a", 100)
	sendTestGroup(t, l, "conn-a", 100, 100)
	sendTestGroup(t, l, "conn-a", 200, 100)
	sendTestGroup(t, l, "conn-a", 300, 100)
	if _, err := l.SackGroup("conn-a", 200); err != nil {
		t.Fatalf("SackGroup 200: %v", err)
	}
	if _, err := l.GrantTicket("conn-a", 200); !errors.Is(err, impl.ErrGroupSacked) {
		t.Fatalf("grant on a sacked group = %v, want ErrGroupSacked", err)
	}
	if _, err := l.DropGroup("conn-a", 200); !errors.Is(err, impl.ErrGroupSacked) {
		t.Fatalf("drop of a sacked group = %v, want ErrGroupSacked", err)
	}
	if _, err := l.GrantTicket("conn-a", 300); !errors.Is(err, impl.ErrGroupNotLost) {
		t.Fatalf("grant on a sent group = %v, want ErrGroupNotLost", err)
	}
	if _, err := l.DropGroup("conn-a", 999); !errors.Is(err, impl.ErrGroupMissing) {
		t.Fatalf("drop of an unknown group = %v, want ErrGroupMissing", err)
	}
	if _, err := l.SackGroup("conn-a", 999); !errors.Is(err, impl.ErrGroupMissing) {
		t.Fatalf("sack of an unknown group = %v, want ErrGroupMissing", err)
	}
}

func TestCongestionWindowCapRejectsSend(t *testing.T) {
	cfg := testLedgerLimits()
	cfg.CongestionWindow = 2
	l := impl.NewRetransmitLedger(cfg)
	establishTestConnection(t, l, "conn-a", 100)
	sendTestGroup(t, l, "conn-a", 100, 100)
	sendTestGroup(t, l, "conn-a", 200, 100)
	if _, err := l.SendGroup("conn-a", 300, 100); !errors.Is(err, impl.ErrCongestionWindow) {
		t.Fatalf("send over the congestion window = %v, want ErrCongestionWindow", err)
	}
	if got := l.PendingGroups("conn-a"); got != 2 {
		t.Fatalf("PendingGroups = %d, want 2", got)
	}
	if _, err := l.SackGroup("conn-a", 100); err != nil {
		t.Fatalf("SackGroup: %v", err)
	}
	if _, err := l.SendGroup("conn-a", 300, 100); err != nil {
		t.Fatalf("send after freeing the window: %v", err)
	}
}

func TestTicketAndByteBudgetCaps(t *testing.T) {
	cfg := testLedgerLimits()
	cfg.MaxConnections = 2
	cfg.MaxGroupsPerConn = 2
	cfg.MaxTicketsPerEpoch = 1
	cfg.MaxRetransmitBytes = 250
	l := impl.NewRetransmitLedger(cfg)
	establishTestConnection(t, l, "conn-a", 0)
	sendTestGroup(t, l, "conn-a", 0, 100)
	sendTestGroup(t, l, "conn-a", 100, 100)
	if _, err := l.SendGroup("conn-a", 200, 100); !errors.Is(err, impl.ErrGroupCap) {
		t.Fatalf("group over the per-connection cap = %v, want ErrGroupCap", err)
	}
	dropTestGroup(t, l, "conn-a", 0)
	grantTestTicket(t, l, "conn-a", 0)
	dropTestGroup(t, l, "conn-a", 100)
	if _, err := l.GrantTicket("conn-a", 100); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("second ticket in one epoch = %v, want ErrTicketCap", err)
	}

	establishTestConnection(t, l, "conn-b", 0)
	sendTestGroup(t, l, "conn-b", 0, 300)
	dropTestGroup(t, l, "conn-b", 0)
	if _, err := l.GrantTicket("conn-b", 0); !errors.Is(err, impl.ErrRetransmitBudget) {
		t.Fatalf("ticket over the byte budget = %v, want ErrRetransmitBudget", err)
	}
	sendTestGroup(t, l, "conn-b", 300, 100)
	dropTestGroup(t, l, "conn-b", 300)
	grant := grantTestTicket(t, l, "conn-b", 300)
	if grant.BudgetLeft != 150 {
		t.Fatalf("BudgetLeft = %d, want 150 after reserving 100 bytes", grant.BudgetLeft)
	}
	revoked, err := l.RevokeTicket("conn-b", grant.Ticket.TicketID)
	if err != nil {
		t.Fatalf("RevokeTicket: %v", err)
	}
	if revoked.State != impl.TicketRevoked {
		t.Fatalf("RevokeTicket = %+v, want the ticket revoked", revoked)
	}
	if got := l.OutstandingTickets("conn-b"); got != 0 {
		t.Fatalf("OutstandingTickets = %d, want 0 after revocation", got)
	}
	conn, ok := l.Connection("conn-b")
	if !ok || conn.BudgetLeft != 250 {
		t.Fatalf("Connection = %+v/%v, want the budget refunded to 250", conn, ok)
	}
	if _, err := l.RevokeTicket("conn-b", grant.Ticket.TicketID); !errors.Is(err, impl.ErrTicketSpent) {
		t.Fatalf("second RevokeTicket = %v, want ErrTicketSpent", err)
	}
	if _, err := l.OpenConnection("conn-c", 0); !errors.Is(err, impl.ErrConnectionCap) {
		t.Fatalf("connection over the cap = %v, want ErrConnectionCap", err)
	}
}

func TestRecoveryEpochResetsTickets(t *testing.T) {
	l := impl.NewRetransmitLedger(testLedgerLimits())
	establishTestConnection(t, l, "conn-a", 100)
	sendTestGroup(t, l, "conn-a", 100, 100)
	dropTestGroup(t, l, "conn-a", 100)
	old := grantTestTicket(t, l, "conn-a", 100)
	recovering, err := l.EnterRecovery("conn-a")
	if err != nil {
		t.Fatalf("EnterRecovery: %v", err)
	}
	if recovering.State != impl.ConnRecovery || recovering.Congestion != impl.CongestionRecovery || recovering.Epoch != 2 {
		t.Fatalf("EnterRecovery = %+v, want recovery in epoch 2", recovering)
	}
	if _, err := l.RedeemTicket("conn-a", old.Ticket.TicketID); !errors.Is(err, impl.ErrTicketStale) {
		t.Fatalf("redeem of a retired-epoch ticket = %v, want ErrTicketStale", err)
	}
	if got := l.OutstandingTickets("conn-a"); got != 0 {
		t.Fatalf("OutstandingTickets = %d, want the retired epoch cleared", got)
	}
	established, err := l.ExitRecovery("conn-a")
	if err != nil {
		t.Fatalf("ExitRecovery: %v", err)
	}
	if established.State != impl.ConnEstablished || established.Congestion != impl.CongestionAvoidance || established.Epoch != 2 {
		t.Fatalf("ExitRecovery = %+v, want avoidance in epoch 2", established)
	}
	dropTestGroup(t, l, "conn-a", 100)
	fresh := grantTestTicket(t, l, "conn-a", 100)
	if fresh.Ticket.Epoch != 2 || fresh.Ticket.State != impl.TicketIssued {
		t.Fatalf("fresh ticket = %+v, want an issued epoch-two ticket", fresh)
	}
	if _, err := l.RedeemTicket("conn-a", fresh.Ticket.TicketID); err != nil {
		t.Fatalf("redeem of the fresh ticket: %v", err)
	}
	sendTestGroup(t, l, "conn-a", 200, 100)
	sendTestGroup(t, l, "conn-a", 300, 100)
	dropTestGroup(t, l, "conn-a", 200)
	grantTestTicket(t, l, "conn-a", 200)
	dropTestGroup(t, l, "conn-a", 300)
	if _, err := l.GrantTicket("conn-a", 300); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("third ticket in epoch two = %v, want ErrTicketCap", err)
	}
}

func TestCloseConnectionRejectsWrites(t *testing.T) {
	l := impl.NewRetransmitLedger(testLedgerLimits())
	openTestConnection(t, l, "conn-a", 100)
	if _, err := l.SendGroup("conn-a", 100, 100); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("send before establishment = %v, want ErrConnectionState", err)
	}
	if _, err := l.GrantTicket("conn-a", 100); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("grant before establishment = %v, want ErrConnectionState", err)
	}
	if _, err := l.EnterRecovery("conn-a"); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("recovery before establishment = %v, want ErrConnectionState", err)
	}
	if _, err := l.EstablishConnection("conn-a"); err != nil {
		t.Fatalf("EstablishConnection: %v", err)
	}
	sendTestGroup(t, l, "conn-a", 100, 100)
	closed, err := l.CloseConnection("conn-a")
	if err != nil {
		t.Fatalf("CloseConnection: %v", err)
	}
	if closed.State != impl.ConnClosed {
		t.Fatalf("CloseConnection = %+v, want the connection closed", closed)
	}
	if _, err := l.SendGroup("conn-a", 200, 100); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("send on a closed connection = %v, want ErrConnectionState", err)
	}
	if _, err := l.SackGroup("conn-a", 100); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("sack on a closed connection = %v, want ErrConnectionState", err)
	}
	if _, err := l.DropGroup("conn-a", 100); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("drop on a closed connection = %v, want ErrConnectionState", err)
	}
	if _, err := l.GrantTicket("conn-a", 100); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("grant on a closed connection = %v, want ErrConnectionState", err)
	}
	if _, err := l.EnterRecovery("conn-a"); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("recovery on a closed connection = %v, want ErrConnectionState", err)
	}
	if _, err := l.CloseConnection("conn-a"); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("second CloseConnection = %v, want ErrConnectionState", err)
	}
	if _, err := l.CloseConnection("ghost"); !errors.Is(err, impl.ErrConnectionMissing) {
		t.Fatalf("CloseConnection on an unknown connection = %v, want ErrConnectionMissing", err)
	}
}

func TestExportLedgerCarriesBitmapAndEpoch(t *testing.T) {
	l := impl.NewRetransmitLedger(testLedgerLimits())
	establishTestConnection(t, l, "conn-a", 100)
	sendTestGroup(t, l, "conn-a", 100, 100)
	sendTestGroup(t, l, "conn-a", 200, 100)
	sendTestGroup(t, l, "conn-a", 300, 100)
	if _, err := l.SackGroup("conn-a", 100); err != nil {
		t.Fatalf("SackGroup: %v", err)
	}
	dropTestGroup(t, l, "conn-a", 200)
	grant := grantTestTicket(t, l, "conn-a", 200)
	data, err := l.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportLedger returned an empty payload")
	}

	target := impl.NewRetransmitLedger(impl.LedgerLimits{
		MaxConnections:     1,
		MaxGroupsPerConn:   1,
		CongestionWindow:   1,
		MaxTicketsPerEpoch: 1,
		MaxCompareTickets:  1,
		MaxRetransmitBytes: 1,
	})
	if err := target.LoadLedger(data); err != nil {
		t.Fatalf("LoadLedger: %v", err)
	}
	if got := target.Budget(); got != testLedgerLimits() {
		t.Fatalf("Budget after load = %+v, want %+v", got, testLedgerLimits())
	}
	conn, ok := target.Connection("conn-a")
	if !ok || conn.State != impl.ConnEstablished || conn.Epoch != 1 || conn.Cwnd != 4 {
		t.Fatalf("Connection after load = %+v/%v, want the established epoch-one connection", conn, ok)
	}
	if conn.SndNxt != 400 || conn.Pending != 2 || conn.Sacked != 1 || conn.Outstanding != 1 || conn.BudgetLeft != 3900 {
		t.Fatalf("Connection after load = %+v, want the exported flight and ticket account", conn)
	}
	sacked, ok := target.GroupAt("conn-a", 100)
	if !ok || sacked.State != impl.GroupSacked {
		t.Fatalf("GroupAt(100) after load = %+v/%v, want it sacked", sacked, ok)
	}
	lost, ok := target.GroupAt("conn-a", 200)
	if !ok || lost.State != impl.GroupRetransmitted || lost.Attempts != 1 || lost.Epoch != 1 {
		t.Fatalf("GroupAt(200) after load = %+v/%v, want it retransmitted once", lost, ok)
	}
	pending, ok := target.GroupAt("conn-a", 300)
	if !ok || pending.State != impl.GroupSent {
		t.Fatalf("GroupAt(300) after load = %+v/%v, want it sent", pending, ok)
	}
	if got := target.PendingGroups("conn-a"); got != 2 {
		t.Fatalf("PendingGroups after load = %d, want 2", got)
	}
	if got := target.InFlightBytes("conn-a"); got != 200 {
		t.Fatalf("InFlightBytes after load = %d, want 200", got)
	}
	if got := target.SackedCount("conn-a"); got != 1 {
		t.Fatalf("SackedCount after load = %d, want 1", got)
	}
	if got := target.OutstandingTickets("conn-a"); got != 1 {
		t.Fatalf("OutstandingTickets after load = %d, want 1", got)
	}
	tickets := target.TicketsOf("conn-a")
	if len(tickets) != 1 || tickets[0].State != impl.TicketIssued || tickets[0].Epoch != 1 {
		t.Fatalf("TicketsOf after load = %+v, want the issued epoch-one ticket", tickets)
	}
	if _, err := target.RedeemTicket("conn-a", grant.Ticket.TicketID); err != nil {
		t.Fatalf("RedeemTicket after load: %v", err)
	}
	if got := target.OutstandingTickets("conn-a"); got != 0 {
		t.Fatalf("OutstandingTickets after redemption = %d, want 0", got)
	}
	if stats := target.Stats(); stats.Connections != 1 || stats.Groups != 3 || stats.Sacked != 1 || stats.Retransmits != 1 {
		t.Fatalf("Stats after load = %+v, want one connection with three groups", stats)
	}
}

func TestLoadLedgerRejectsMalformedPayload(t *testing.T) {
	l := impl.NewRetransmitLedger(testLedgerLimits())
	establishTestConnection(t, l, "conn-a", 100)
	sendTestGroup(t, l, "conn-a", 100, 100)
	sendTestGroup(t, l, "conn-a", 200, 100)
	if _, err := l.SackGroup("conn-a", 100); err != nil {
		t.Fatalf("SackGroup: %v", err)
	}
	dropTestGroup(t, l, "conn-a", 200)
	grantTestTicket(t, l, "conn-a", 200)
	data, err := l.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger: %v", err)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{
		nil,
		{},
		[]byte("not-a-ledger-state"),
		data[:len(data)/2],
		corrupt,
		append([]byte{0}, data...),
	}
	for i, payload := range bad {
		if err := l.LoadLedger(payload); !errors.Is(err, impl.ErrBadLedgerState) {
			t.Fatalf("LoadLedger(payload %d) = %v, want ErrBadLedgerState", i, err)
		}
		conn, ok := l.Connection("conn-a")
		if !ok || conn.State != impl.ConnEstablished || conn.Outstanding != 1 {
			t.Fatalf("connection after rejected payload %d = %+v/%v, want it untouched", i, conn, ok)
		}
		if group, ok := l.GroupAt("conn-a", 100); !ok || group.State != impl.GroupSacked {
			t.Fatalf("group after rejected payload %d = %+v/%v, want it untouched", i, group, ok)
		}
	}
}

func TestConcurrentDifferentConnectionsSendIndependently(t *testing.T) {
	cfg := testLedgerLimits()
	cfg.MaxConnections = 16
	l := impl.NewRetransmitLedger(cfg)
	const workers = 8
	for i := 0; i < workers; i++ {
		connID := fmt.Sprintf("conn-%02d", i)
		openTestConnection(t, l, connID, 100)
		if _, err := l.EstablishConnection(connID); err != nil {
			t.Fatalf("EstablishConnection(%q): %v", connID, err)
		}
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(n int) {
			defer wg.Done()
			_, errs[n] = l.SendGroup(fmt.Sprintf("conn-%02d", n), 100, 100)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("conn-%02d send failed: %v", i, err)
		}
	}
	for i := 0; i < workers; i++ {
		connID := fmt.Sprintf("conn-%02d", i)
		conn, ok := l.Connection(connID)
		if !ok || conn.SndNxt != 200 || conn.Pending != 1 {
			t.Fatalf("%s after send = %+v/%v, want SndNxt 200 with one pending group", connID, conn, ok)
		}
	}
	if stats := l.Stats(); stats.Connections != workers || stats.Groups != workers || stats.Pending != workers {
		t.Fatalf("Stats() = %+v, want %d connections with one group each", stats, workers)
	}
}

func TestWideTicketGrantMeetsBudget(t *testing.T) {
	const (
		conns        = 30000
		groupsEach   = 9
		ticketBudget = 6
		probes       = 2000
	)
	cfg := impl.LedgerLimits{
		MaxConnections:     conns,
		MaxGroupsPerConn:   groupsEach,
		CongestionWindow:   groupsEach,
		MaxTicketsPerEpoch: 8,
		MaxCompareTickets:  ticketBudget,
		MaxRetransmitBytes: 1 << 30,
	}
	l := impl.NewRetransmitLedger(cfg)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := 0; i < conns; i++ {
		connID := fmt.Sprintf("conn-%05d", i)
		if _, err := l.OpenConnection(connID, 0); err != nil {
			t.Fatalf("OpenConnection(%q): %v", connID, err)
		}
		if _, err := l.EstablishConnection(connID); err != nil {
			t.Fatalf("EstablishConnection(%q): %v", connID, err)
		}
		for g := 0; g < groupsEach; g++ {
			if _, err := l.SendGroup(connID, int64(g*100), 100); err != nil {
				t.Fatalf("SendGroup(%q, %d): %v", connID, g*100, err)
			}
		}
		for g := 0; g < groupsEach; g += 2 {
			seq := int64(g * 100)
			if _, err := l.DropGroup(connID, seq); err != nil {
				t.Fatalf("DropGroup(%q, %d): %v", connID, seq, err)
			}
			if _, err := l.GrantTicket(connID, seq); err != nil {
				t.Fatalf("GrantTicket(%q, %d): %v", connID, seq, err)
			}
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 72<<20 {
		t.Fatalf("%d connections use %d bytes, want at most 72 MiB", conns, used)
	}

	latencies := make([]time.Duration, 0, probes)
	for i := 0; i < probes; i++ {
		connID := fmt.Sprintf("conn-%05d", (i*13)%conns)
		seq := int64(100)
		if _, err := l.DropGroup(connID, seq); err != nil {
			t.Fatalf("DropGroup(%q, %d): %v", connID, seq, err)
		}
		start := time.Now()
		grant, err := l.GrantTicket(connID, seq)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("GrantTicket(%q, %d): %v", connID, seq, err)
		}
		if grant.Compared > ticketBudget {
			t.Fatalf("GrantTicket(%q, %d) compared %d tickets, want at most %d", connID, seq, grant.Compared, ticketBudget)
		}
		latencies = append(latencies, elapsed)
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p99 := latencies[len(latencies)*99/100-1]
	if p99 > 480*time.Microsecond {
		t.Fatalf("p99 ticket grant = %v, want at most 480us", p99)
	}
}
