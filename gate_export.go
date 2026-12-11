package task

import (
	"encoding/json"
	"hash/crc32"
)

const (
	ledgerEnvelopeMagic   = "gsb-attempt-gate-ledger/v1"
	ledgerEnvelopeVersion = 1
)

// ledgerEnvelope wraps the canonical JSON account snapshot with a checksum so
// truncation, corruption and arbitrary byte mutation fail closed.
type ledgerEnvelope struct {
	Magic   string          `json:"magic"`
	Version int             `json:"version"`
	Payload json.RawMessage `json:"payload"`
	CRC32   uint32          `json:"crc32"`
}

// FreezeLedger writes the gate as an opaque ledger payload.
func (g *AttemptGateLedger) FreezeLedger() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	payload := g.buildPayloadLocked()
	rawPayload, err := marshalGatePayload(payload)
	if err != nil {
		return nil, ErrBadLedger
	}

	envelope := ledgerEnvelope{
		Magic:   ledgerEnvelopeMagic,
		Version: ledgerEnvelopeVersion,
		Payload: rawPayload,
		CRC32:   crc32.ChecksumIEEE(rawPayload),
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, ErrBadLedger
	}
	return data, nil
}

// ThawLedger replaces the whole gate state with one payload. A malformed or
// semantically inconsistent payload is rejected before the current state is
// touched.
func (g *AttemptGateLedger) ThawLedger(data []byte) error {
	if len(data) == 0 {
		return ErrBadLedger
	}

	var envelope ledgerEnvelope
	var payload gatePayload
	if err := json.Unmarshal(data, &envelope); err == nil &&
		envelope.Magic == ledgerEnvelopeMagic && envelope.Version == ledgerEnvelopeVersion {
		if crc32.ChecksumIEEE(envelope.Payload) != envelope.CRC32 {
			return ErrBadLedger
		}
		if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
			return ErrBadLedger
		}
	} else {
		if err := json.Unmarshal(data, &payload); err != nil {
			return ErrBadLedger
		}
	}
	restored, err := decodeGatePayload(payload)
	if err != nil {
		return ErrBadLedger
	}
	return g.installRestoredLedger(restored)
}

func (g *AttemptGateLedger) installRestoredLedger(restored *AttemptGateLedger) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.policy = restored.policy
	g.now = restored.now
	g.seq = restored.seq
	g.openTickets = restored.openTickets
	g.principals = restored.principals
	g.sources = restored.sources
	g.tickets = restored.tickets
	g.stats = restored.stats
	return nil
}

func (g *AttemptGateLedger) buildPayloadLocked() gatePayload {
	payload := gatePayload{
		Policy:               g.policy,
		Now:                  g.now,
		Seq:                  g.seq,
		Principals:           make([]PrincipalView, 0, len(g.principals)),
		Sources:              make([]SourceView, 0, len(g.sources)),
		Tickets:              make([]Ticket, 0, len(g.tickets)),
		Stats:                g.statsSnapshotLocked(),
		PrincipalAnchors:     make(map[string]int, len(g.principals)),
		PrincipalTicketOrder: make(map[string][]string, len(g.principals)),
	}

	for principalID, principal := range g.principals {
		payload.Principals = append(payload.Principals, principal.view)
		payload.PrincipalAnchors[principalID] = principal.lastRefill
		payload.PrincipalTicketOrder[principalID] = append([]string(nil), principal.ticketIDs...)
	}
	for _, source := range g.sources {
		payload.Sources = append(payload.Sources, source.view)
	}
	for _, record := range g.tickets {
		payload.Tickets = append(payload.Tickets, record.ticket)
	}
	return payload
}

func decodeGatePayload(payload gatePayload) (*AttemptGateLedger, error) {
	if !validGatePolicy(payload.Policy) || payload.Now < 0 {
		return nil, ErrBadLedger
	}
	if len(payload.Principals) > payload.Policy.MaxPrincipals ||
		len(payload.Sources) > payload.Policy.MaxSources {
		return nil, ErrBadLedger
	}

	restored := NewAttemptGateLedger(payload.Policy)
	restored.now = payload.Now
	restored.seq = payload.Seq
	restored.stats = payload.Stats

	for _, view := range payload.Principals {
		if view.Principal == "" || !validPrincipalState(view.State) || !validRung(view.Rung) {
			return nil, ErrBadLedger
		}
		if _, exists := restored.principals[view.Principal]; exists {
			return nil, ErrBadLedger
		}
		if view.Strikes < 0 || view.Open < 0 || view.Open > 1 ||
			view.Budget < 0 || view.Budget > payload.Policy.BudgetPerEpoch ||
			view.HoldUntil < 0 || view.LockedUntil < 0 {
			return nil, ErrBadLedger
		}

		anchor, hasAnchor := payload.PrincipalAnchors[view.Principal]
		if payload.PrincipalAnchors != nil && !hasAnchor {
			return nil, ErrBadLedger
		}
		if !hasAnchor {
			anchor = payload.Now
		}
		if anchor < 0 || anchor > payload.Now {
			return nil, ErrBadLedger
		}

		entry := &principalEntry{
			view:       view,
			lastRefill: anchor,
			ticketIDs:  make([]string, 0),
		}
		if order, ok := payload.PrincipalTicketOrder[view.Principal]; ok {
			entry.ticketIDs = append(entry.ticketIDs, order...)
		}
		restored.principals[view.Principal] = entry
	}

	for principalID := range payload.PrincipalAnchors {
		if _, ok := restored.principals[principalID]; !ok {
			return nil, ErrBadLedger
		}
	}
	for principalID := range payload.PrincipalTicketOrder {
		if _, ok := restored.principals[principalID]; !ok {
			return nil, ErrBadLedger
		}
	}

	for _, view := range payload.Sources {
		if view.Source == "" || !validSourceState(view.State) || view.Opened < 0 {
			return nil, ErrBadLedger
		}
		if _, exists := restored.sources[view.Source]; exists {
			return nil, ErrBadLedger
		}
		restored.sources[view.Source] = &sourceEntry{
			view:          view,
			openTicketIDs: make(map[string]struct{}),
		}
	}

	openCounts := make(map[string]int, len(payload.Principals))
	seenTickets := make(map[string]struct{}, len(payload.Tickets))
	for _, ticket := range payload.Tickets {
		if ticket.ID == "" || !validTicketState(ticket.State) {
			return nil, ErrBadLedger
		}
		if _, duplicate := seenTickets[ticket.ID]; duplicate {
			return nil, ErrBadLedger
		}
		seenTickets[ticket.ID] = struct{}{}
		if ticket.OpenedAt < 0 || ticket.LeaseUntil < ticket.OpenedAt {
			return nil, ErrBadLedger
		}

		principal, ok := restored.principals[ticket.Principal]
		if !ok {
			return nil, ErrBadLedger
		}
		source, ok := restored.sources[ticket.Source]
		if !ok {
			return nil, ErrBadLedger
		}

		restored.tickets[ticket.ID] = &ticketEntry{
			ticket:  ticket,
			settled: ticket.State == TicketSettled,
		}

		if ticket.State == TicketOpen {
			if ticket.Gen != principal.view.StrikeGen || principal.currentTicketID != "" {
				return nil, ErrBadLedger
			}
			principal.currentTicketID = ticket.ID
			openCounts[ticket.Principal]++
			source.openTicketIDs[ticket.ID] = struct{}{}
			restored.openTickets++
		}
	}

	if restored.openTickets > payload.Policy.MaxOpenTickets {
		return nil, ErrBadLedger
	}
	for _, view := range payload.Principals {
		if openCounts[view.Principal] != view.Open {
			return nil, ErrBadLedger
		}
	}

	for principalID, principal := range restored.principals {
		order, hasOrder := payload.PrincipalTicketOrder[principalID]
		if !hasOrder {
			for _, ticket := range payload.Tickets {
				if ticket.Principal == principalID {
					principal.ticketIDs = append(principal.ticketIDs, ticket.ID)
				}
			}
			continue
		}

		seenOrder := make(map[string]struct{}, len(order))
		for _, ticketID := range order {
			record, ok := restored.tickets[ticketID]
			if !ok || record.ticket.Principal != principalID {
				return nil, ErrBadLedger
			}
			if _, duplicate := seenOrder[ticketID]; duplicate {
				return nil, ErrBadLedger
			}
			seenOrder[ticketID] = struct{}{}
			principal.ticketIDs = append(principal.ticketIDs, ticketID)
		}
		for ticketID, record := range restored.tickets {
			if record.ticket.Principal == principalID {
				if _, listed := seenOrder[ticketID]; !listed {
					return nil, ErrBadLedger
				}
			}
		}
	}

	return restored, nil
}
