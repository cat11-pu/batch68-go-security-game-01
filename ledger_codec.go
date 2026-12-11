package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

var ledgerMagic = []byte("ADMGR1\n")

const ledgerHeaderSize = 8 + sha256.Size

type frozenLedger struct {
	Version       int             `json:"version"`
	Config        AdmissionConfig `json:"config"`
	Epoch         uint64          `json:"epoch"`
	NextTicketSeq uint64          `json:"next_ticket_seq"`
	NextEdgeSeq   uint64          `json:"next_edge_seq"`
	NextGrantSeq  uint64          `json:"next_grant_seq"`
	Tickets       []frozenTicket  `json:"tickets"`
	Edges         []WaitEdge      `json:"edges"`
	Locks         []frozenLock    `json:"locks"`
	Stats         LedgerStats     `json:"stats"`
}

type frozenTicket struct {
	Ticket Ticket   `json:"ticket"`
	Held   []string `json:"held,omitempty"`
}

type frozenLock struct {
	View  LockView `json:"view"`
	Queue []string `json:"queue,omitempty"`
}

// FreezeLedger exports tickets, wait edges, locks and counters as opaque
// bytes.
func (l *AdmissionLedger) FreezeLedger() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	state := l.snapshotLocked()
	payload, err := json.Marshal(state)
	if err != nil {
		return nil, ErrBadLedger
	}
	sum := sha256.Sum256(payload)
	out := make([]byte, 0, len(ledgerMagic)+ledgerHeaderSize+len(payload))
	out = append(out, ledgerMagic...)
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], uint64(len(payload)))
	out = append(out, size[:]...)
	out = append(out, sum[:]...)
	out = append(out, payload...)
	return out, nil
}

// LoadLedger replaces the whole ledger state with frozen bytes.
func (l *AdmissionLedger) LoadLedger(data []byte) error {
	payload, err := decodeLedgerEnvelope(data)
	if err != nil {
		return ErrBadLedger
	}
	var state frozenLedger
	if err := json.Unmarshal(payload, &state); err != nil {
		return ErrBadLedger
	}
	candidate, err := buildLedgerFromFrozen(state)
	if err != nil {
		return ErrBadLedger
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.cfg = candidate.cfg
	l.epoch = candidate.epoch
	l.ticketSeq = candidate.ticketSeq
	l.edgeSeq = candidate.edgeSeq
	l.grantSeq = candidate.grantSeq
	l.tickets = candidate.tickets
	l.edges = candidate.edges
	l.locks = candidate.locks
	l.ownerActive = candidate.ownerActive
	l.index = candidate.index
	l.stats = candidate.stats
	return nil
}

func decodeLedgerEnvelope(data []byte) ([]byte, error) {
	minSize := len(ledgerMagic) + ledgerHeaderSize
	if len(data) < minSize {
		return nil, ErrBadLedger
	}
	if !bytes.Equal(data[:len(ledgerMagic)], ledgerMagic) {
		return nil, ErrBadLedger
	}
	offset := len(ledgerMagic)
	size := binary.BigEndian.Uint64(data[offset : offset+8])
	offset += 8
	want := data[offset : offset+sha256.Size]
	offset += sha256.Size
	payload := data[offset:]
	if size != uint64(len(payload)) {
		return nil, ErrBadLedger
	}
	sum := sha256.Sum256(payload)
	if !bytes.Equal(want, sum[:]) {
		return nil, ErrBadLedger
	}
	return payload, nil
}

func (l *AdmissionLedger) snapshotLocked() frozenLedger {
	state := frozenLedger{
		Version:       1,
		Config:        l.cfg,
		Epoch:         l.epoch,
		NextTicketSeq: l.ticketSeq,
		NextEdgeSeq:   l.edgeSeq,
		NextGrantSeq:  l.grantSeq,
		Stats:         l.stats,
	}

	ticketIDs := make([]string, 0, len(l.tickets))
	for id := range l.tickets {
		ticketIDs = append(ticketIDs, id)
	}
	sort.Strings(ticketIDs)
	state.Tickets = make([]frozenTicket, 0, len(ticketIDs))
	for _, id := range ticketIDs {
		t := l.tickets[id]
		state.Tickets = append(state.Tickets, frozenTicket{
			Ticket: t.ticket,
			Held:   append([]string(nil), t.heldOrder...),
		})
	}

	edgeIDs := make([]string, 0, len(l.edges))
	for id := range l.edges {
		edgeIDs = append(edgeIDs, id)
	}
	sort.Strings(edgeIDs)
	state.Edges = make([]WaitEdge, 0, len(edgeIDs))
	for _, id := range edgeIDs {
		state.Edges = append(state.Edges, l.edges[id].edge)
	}

	lockIDs := make([]string, 0, len(l.locks))
	for id := range l.locks {
		lockIDs = append(lockIDs, id)
	}
	sort.Strings(lockIDs)
	state.Locks = make([]frozenLock, 0, len(lockIDs))
	for _, id := range lockIDs {
		lock := l.locks[id]
		queue := make([]string, 0, lock.view.QueueDepth)
		for node := lock.head; node != nil; node = node.next {
			queue = append(queue, node.ticketID)
		}
		view := lock.view
		view.QueueDepth = len(queue)
		state.Locks = append(state.Locks, frozenLock{View: view, Queue: queue})
	}
	return state
}

func derivedStats(tickets map[string]*ticketRecord, locks map[string]*lockRecord, edges map[string]*edgeRecord, stats LedgerStats) LedgerStats {
	stats.Tickets = len(tickets)
	stats.Open, stats.Waiting, stats.Granted, stats.Released, stats.Expired = 0, 0, 0, 0, 0
	stats.WaitEdges = 0
	for _, t := range tickets {
		switch t.ticket.State {
		case TicketOpen:
			stats.Open++
		case TicketWaiting:
			stats.Waiting++
		case TicketGranted:
			stats.Granted++
		case TicketReleased:
			stats.Released++
		case TicketExpired:
			stats.Expired++
		}
	}
	for _, e := range edges {
		if e.edge.State == EdgeAdmitted {
			stats.WaitEdges++
		}
	}
	stats.Locks = len(locks)
	stats.HeldLocks = 0
	for _, lock := range locks {
		if lock.view.State == LockHeld {
			stats.HeldLocks++
		}
	}
	return stats
}

func validStatsBase(stats LedgerStats) bool {
	if stats.Tickets < 0 || stats.Open < 0 || stats.Waiting < 0 || stats.Granted < 0 ||
		stats.Released < 0 || stats.Expired < 0 || stats.Closed < 0 || stats.Locks < 0 ||
		stats.HeldLocks < 0 || stats.WaitEdges < 0 || stats.Grants < 0 ||
		stats.Expirations < 0 || stats.Rejections < 0 || stats.CycleRefusals < 0 ||
		stats.QueueOverflows < 0 {
		return false
	}
	if stats.Expirations < stats.Expired || stats.Grants < stats.HeldLocks ||
		stats.CycleRefusals > stats.Rejections || stats.QueueOverflows > stats.Rejections {
		return false
	}
	return true
}

func validFrozenStats(stats, derived LedgerStats) bool {
	if !validStatsBase(stats) {
		return false
	}
	if stats.Tickets != derived.Tickets || stats.Open != derived.Open ||
		stats.Granted != derived.Granted || stats.Released != derived.Released ||
		stats.Expired != derived.Expired || stats.Locks != derived.Locks ||
		stats.HeldLocks != derived.HeldLocks {
		return false
	}
	// A refused cycle attempt is intentionally retained in the activity
	// counters by the public contract, while it never enters the graph.
	if stats.Waiting != derived.Waiting+stats.CycleRefusals ||
		stats.WaitEdges != derived.WaitEdges+stats.CycleRefusals {
		return false
	}
	return true
}

func buildLedgerFromFrozen(state frozenLedger) (*AdmissionLedger, error) {
	if state.Version != 1 || !validAdmissionConfig(state.Config) || state.Epoch == 0 ||
		!validStatsBase(state.Stats) {
		return nil, ErrBadLedger
	}
	if state.NextTicketSeq == 0 || state.NextEdgeSeq == 0 || state.NextGrantSeq == 0 {
		return nil, ErrBadLedger
	}
	if state.NextGrantSeq != uint64(state.Stats.Grants)+1 {
		return nil, ErrBadLedger
	}
	if len(state.Tickets) > state.Config.MaxTickets || len(state.Locks) > state.Config.MaxLocks {
		return nil, ErrBadLedger
	}

	l := &AdmissionLedger{
		cfg:         state.Config,
		epoch:       state.Epoch,
		ticketSeq:   state.NextTicketSeq,
		edgeSeq:     state.NextEdgeSeq,
		grantSeq:    state.NextGrantSeq,
		tickets:     make(map[string]*ticketRecord, len(state.Tickets)),
		edges:       make(map[string]*edgeRecord, len(state.Edges)),
		locks:       make(map[string]*lockRecord, len(state.Locks)),
		ownerActive: make(map[string]string),
		stats:       state.Stats,
		index:       newWaitGraphIndex(len(state.Tickets) + len(state.Locks) + 1),
	}

	ticketSeqs := make(map[uint64]struct{}, len(state.Tickets))
	maxTicketSeq := uint64(0)
	for _, ft := range state.Tickets {
		tk := ft.Ticket
		if tk.TicketID == "" || tk.Owner == "" || tk.Sequence == 0 ||
			tk.Sequence >= state.NextTicketSeq || tk.Epoch == 0 || tk.Epoch > state.Epoch ||
			!validTicketState(tk.State) || tk.State == TicketClosed {
			return nil, ErrBadLedger
		}
		if _, exists := l.tickets[tk.TicketID]; exists {
			return nil, ErrBadLedger
		}
		if _, exists := ticketSeqs[tk.Sequence]; exists {
			return nil, ErrBadLedger
		}
		ticketSeqs[tk.Sequence] = struct{}{}
		if n, ok := ticketOrdinal(tk.TicketID); ok && n >= state.NextTicketSeq {
			return nil, ErrBadLedger
		}
		if tk.Sequence > maxTicketSeq {
			maxTicketSeq = tk.Sequence
		}
		t := &ticketRecord{
			ticket: tk,
			held:   make(map[string]struct{}, len(ft.Held)),
			node:   l.index.addNode(),
		}
		if len(ft.Held) > 0 {
			t.heldOrder = append([]string(nil), ft.Held...)
			for _, lockID := range ft.Held {
				if lockID == "" {
					return nil, ErrBadLedger
				}
				if _, dup := t.held[lockID]; dup {
					return nil, ErrBadLedger
				}
				t.held[lockID] = struct{}{}
			}
		}
		if len(t.held) == 0 {
			if tk.HeldLock != "" {
				return nil, ErrBadLedger
			}
		} else if tk.HeldLock != t.heldOrder[len(t.heldOrder)-1] {
			return nil, ErrBadLedger
		}
		if !isTerminalTicket(tk.State) {
			if _, exists := l.ownerActive[tk.Owner]; exists {
				return nil, ErrBadLedger
			}
			l.ownerActive[tk.Owner] = tk.TicketID
		} else if len(t.held) != 0 {
			return nil, ErrBadLedger
		}
		l.tickets[tk.TicketID] = t
	}
	if state.NextTicketSeq <= maxTicketSeq {
		return nil, ErrBadLedger
	}

	for _, fl := range state.Locks {
		view := fl.View
		if view.LockID == "" || view.Epoch == 0 || view.Epoch > state.Epoch ||
			(view.State != LockIdle && view.State != LockHeld) {
			return nil, ErrBadLedger
		}
		if _, exists := l.locks[view.LockID]; exists {
			return nil, ErrBadLedger
		}
		if view.State == LockIdle && view.Holder != "" {
			return nil, ErrBadLedger
		}
		if view.State == LockHeld {
			t := l.tickets[view.Holder]
			if t == nil || (t.ticket.State != TicketGranted && t.ticket.State != TicketWaiting) {
				return nil, ErrBadLedger
			}
			if _, ok := t.held[view.LockID]; !ok {
				return nil, ErrBadLedger
			}
		}
		if view.QueueDepth != len(fl.Queue) || view.QueueDepth > state.Config.MaxQueueDepth {
			return nil, ErrBadLedger
		}
		lock := &lockRecord{view: view, node: l.index.addNode()}
		seen := make(map[string]struct{}, len(fl.Queue))
		for _, ticketID := range fl.Queue {
			t := l.tickets[ticketID]
			if t == nil || t.ticket.State != TicketWaiting {
				return nil, ErrBadLedger
			}
			if _, dup := seen[ticketID]; dup {
				return nil, ErrBadLedger
			}
			seen[ticketID] = struct{}{}
			node := &queueNode{ticketID: ticketID, lock: lock, prev: lock.tail}
			if lock.tail == nil {
				lock.head = node
			} else {
				lock.tail.next = node
			}
			lock.tail = node
			if t.queue != nil {
				return nil, ErrBadLedger
			}
			t.queue = node
		}
		l.locks[view.LockID] = lock
	}

	edgeSeqs := make(map[uint64]struct{}, len(state.Edges))
	maxEdgeSeq := uint64(0)
	for _, edge := range state.Edges {
		t := l.tickets[edge.TicketID]
		if t == nil || edge.LockID == "" || edge.Owner != t.ticket.Owner ||
			edge.Sequence == 0 || edge.Sequence >= state.NextEdgeSeq ||
			edge.Epoch == 0 || edge.Epoch > state.Epoch {
			return nil, ErrBadLedger
		}
		if edge.State != EdgeAdmitted && edge.State != EdgeCleared {
			return nil, ErrBadLedger
		}
		if _, exists := l.edges[edge.TicketID]; exists {
			return nil, ErrBadLedger
		}
		if _, exists := edgeSeqs[edge.Sequence]; exists {
			return nil, ErrBadLedger
		}
		edgeSeqs[edge.Sequence] = struct{}{}
		if edge.Sequence > maxEdgeSeq {
			maxEdgeSeq = edge.Sequence
		}
		lock := l.locks[edge.LockID]
		if lock == nil || edge.Epoch > lock.view.Epoch {
			return nil, ErrBadLedger
		}
		l.edges[edge.TicketID] = &edgeRecord{edge: edge}
		if edge.State == EdgeAdmitted {
			if t.ticket.State != TicketWaiting || t.queue == nil || t.queue.lock.view.LockID != edge.LockID {
				return nil, ErrBadLedger
			}
		}
	}
	if state.NextEdgeSeq <= maxEdgeSeq {
		return nil, ErrBadLedger
	}

	for _, t := range l.tickets {
		active := false
		if e := l.edges[t.ticket.TicketID]; e != nil && e.edge.State == EdgeAdmitted {
			active = true
		}
		switch t.ticket.State {
		case TicketOpen:
			if active || len(t.held) != 0 {
				return nil, ErrBadLedger
			}
		case TicketWaiting:
			if !active || t.queue == nil {
				return nil, ErrBadLedger
			}
		case TicketGranted:
			if active || len(t.held) == 0 {
				return nil, ErrBadLedger
			}
		case TicketReleased, TicketExpired:
			if active || len(t.held) != 0 {
				return nil, ErrBadLedger
			}
		}
	}

	for _, lock := range l.locks {
		lastEdgeSeq := uint64(0)
		for node := lock.head; node != nil; node = node.next {
			t := l.tickets[node.ticketID]
			if t == nil || t.queue != node {
				return nil, ErrBadLedger
			}
			e := l.edges[node.ticketID]
			if e == nil || e.edge.State != EdgeAdmitted || e.edge.LockID != lock.view.LockID {
				return nil, ErrBadLedger
			}
			if e.edge.Sequence <= lastEdgeSeq {
				return nil, ErrBadLedger
			}
			lastEdgeSeq = e.edge.Sequence
		}
		if lock.view.State == LockHeld {
			t := l.tickets[lock.view.Holder]
			if t == nil {
				return nil, ErrBadLedger
			}
			if _, ok := t.held[lock.view.LockID]; !ok {
				return nil, ErrBadLedger
			}
		}
	}
	for _, t := range l.tickets {
		for _, lockID := range t.heldOrder {
			lock := l.locks[lockID]
			if lock == nil || lock.view.State != LockHeld || lock.view.Holder != t.ticket.TicketID {
				return nil, ErrBadLedger
			}
		}
	}

	wantStats := derivedStats(l.tickets, l.locks, l.edges, state.Stats)
	if !validFrozenStats(state.Stats, wantStats) {
		return nil, ErrBadLedger
	}

	// Attach active wait edges and held locks. Connectivity is checked before
	// every link, so a frozen ledger containing a cycle is rejected whole.
	for _, edge := range state.Edges {
		if edge.State != EdgeAdmitted {
			continue
		}
		t := l.tickets[edge.TicketID]
		lock := l.locks[edge.LockID]
		if l.index.connected(t.node, lock.node) {
			return nil, ErrBadLedger
		}
		l.index.link(t.node, lock.node)
	}
	for _, lock := range l.locks {
		if lock.view.State != LockHeld {
			continue
		}
		t := l.tickets[lock.view.Holder]
		if l.index.connected(lock.node, t.node) {
			return nil, ErrBadLedger
		}
		l.index.link(lock.node, t.node)
	}

	return l, nil
}

func validTicketState(state string) bool {
	switch state {
	case TicketOpen, TicketWaiting, TicketGranted, TicketReleased, TicketExpired:
		return true
	default:
		return false
	}
}

func ticketOrdinal(id string) (uint64, bool) {
	if !strings.HasPrefix(id, "tkt-") {
		return 0, false
	}
	n, err := strconv.ParseUint(strings.TrimPrefix(id, "tkt-"), 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}
