package task

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

const ledgerFormatV1 = "referral-hop-broker/ledger-v1"

type ledgerDocument struct {
	Format      string                  `json:"format"`
	Seq         uint64                  `json:"seq"`
	Limits      BindLimits              `json:"limits"`
	Directories []directoryLedgerRecord `json:"directories"`
	Sessions    []sessionLedgerRecord   `json:"sessions"`
	Tickets     []ticketLedgerRecord    `json:"tickets"`
}

type directoryLedgerRecord struct {
	ID           string                     `json:"id"`
	Revision     int                        `json:"revision"`
	State        string                     `json:"state"`
	OpenSessions int                        `json:"open_sessions"`
	Principals   map[string]principalRecord `json:"principals"`
}

type principalRecord struct {
	Secret string `json:"secret"`
	State  string `json:"state"`
}

type sessionLedgerRecord struct {
	ID              string `json:"id"`
	Directory       string `json:"directory"`
	DN              string `json:"dn"`
	State           string `json:"state"`
	Hops            int    `json:"hops"`
	HopBudget       int    `json:"hop_budget"`
	OriginDirectory string `json:"origin_directory"`
	OriginDN        string `json:"origin_dn"`
	CurrentRevision int    `json:"current_revision"`
}

type ticketLedgerRecord struct {
	ID             string `json:"id"`
	Session        string `json:"session"`
	Directory      string `json:"directory"`
	DN             string `json:"dn"`
	State          string `json:"state"`
	AnchorRevision int    `json:"anchor_revision"`
}

type loadedLedger struct {
	limits             BindLimits
	seq                uint64
	directories        map[string]*directoryEntry
	sessions           map[string]*sessionEntry
	tickets            map[string]*ticketEntry
	activeSessions     int
	outstandingTickets int
}

func ledgerSequence(id string) (uint64, bool) {
	prefix, suffix, found := strings.Cut(id, "-")
	if !found || (prefix != "session" && prefix != "ticket") {
		return 0, false
	}
	value, err := strconv.ParseUint(suffix, 10, 64)
	if err != nil || suffix != fmt.Sprintf("%012d", value) {
		return 0, false
	}
	return value, true
}

func malformedLedger(detail string) error {
	return fmt.Errorf("%w: %s", ErrBadLedger, detail)
}

func validDirectoryLedgerState(state string) bool {
	return state == DirectoryAnchored ||
		state == DirectoryQuarantined ||
		state == DirectoryRetired
}

func validPrincipalLedgerState(state string) bool {
	return state == PrincipalEnrolled || state == PrincipalLocked
}

func validSessionLedgerState(state string) bool {
	return state == SessionOpen ||
		state == SessionFollowing ||
		state == SessionSettled ||
		state == SessionAbandoned
}

func validTicketLedgerState(state string) bool {
	return state == ContinuationMinted || state == ContinuationConsumed
}

// ExportLedger exports directory anchors, principals, sessions and tickets.
func (b *ReferralHopBroker) ExportLedger() ([]byte, error) {
	b.mu.Lock()
	document := ledgerDocument{
		Format: ledgerFormatV1,
		Seq:    b.seq,
		Limits: b.cfg,
	}

	for _, directory := range b.directories {
		record := directoryLedgerRecord{
			ID:           directory.view.ID,
			Revision:     directory.view.Revision,
			State:        directory.view.State,
			OpenSessions: directory.openSessions,
			Principals:   make(map[string]principalRecord, len(directory.principals)),
		}
		for dn, principal := range directory.principals {
			record.Principals[dn] = principalRecord{
				Secret: principal.secret,
				State:  principal.state,
			}
		}
		document.Directories = append(document.Directories, record)
	}
	sort.Slice(document.Directories, func(i, j int) bool {
		return document.Directories[i].ID < document.Directories[j].ID
	})

	for _, session := range b.sessions {
		document.Sessions = append(document.Sessions, sessionLedgerRecord{
			ID:              session.view.ID,
			Directory:       session.view.Directory,
			DN:              session.view.DN,
			State:           session.view.State,
			Hops:            session.view.Hops,
			HopBudget:       session.view.HopBudget,
			OriginDirectory: session.originDirectory,
			OriginDN:        session.originDN,
			CurrentRevision: session.currentRevision,
		})
	}
	sort.Slice(document.Sessions, func(i, j int) bool {
		return document.Sessions[i].ID < document.Sessions[j].ID
	})

	for _, ticket := range b.tickets {
		document.Tickets = append(document.Tickets, ticketLedgerRecord{
			ID:             ticket.view.ID,
			Session:        ticket.view.Session,
			Directory:      ticket.view.Directory,
			DN:             ticket.view.DN,
			State:          ticket.view.State,
			AnchorRevision: ticket.view.AnchorRevision,
		})
	}
	sort.Slice(document.Tickets, func(i, j int) bool {
		return document.Tickets[i].ID < document.Tickets[j].ID
	})

	b.mu.Unlock()

	data, err := json.Marshal(document)
	if err != nil {
		return nil, malformedLedger(fmt.Sprintf("encode failed: %v", err))
	}
	return data, nil
}

// LoadLedger replaces the whole broker state with an exported ledger.
func (b *ReferralHopBroker) LoadLedger(data []byte) error {
	if len(data) == 0 {
		return malformedLedger("empty ledger")
	}

	var document ledgerDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return fmt.Errorf("%w: %v", ErrBadLedger, err)
	}

	loaded, err := decodeLedger(&document)
	if err != nil {
		return err
	}

	b.mu.Lock()
	b.cfg = loaded.limits
	b.seq = loaded.seq
	b.directories = loaded.directories
	b.sessions = loaded.sessions
	b.tickets = loaded.tickets
	b.activeSessions = loaded.activeSessions
	b.outstandingTickets = loaded.outstandingTickets
	b.mu.Unlock()
	return nil
}

func decodeLedger(document *ledgerDocument) (*loadedLedger, error) {
	if document.Format != ledgerFormatV1 {
		return nil, malformedLedger("unsupported ledger format")
	}
	if !validBindLimits(document.Limits) {
		return nil, malformedLedger("invalid ledger limits")
	}

	loaded := &loadedLedger{
		limits:      document.Limits,
		seq:         document.Seq,
		directories: make(map[string]*directoryEntry, len(document.Directories)),
		sessions:    make(map[string]*sessionEntry, len(document.Sessions)),
		tickets:     make(map[string]*ticketEntry, len(document.Tickets)),
	}
	var maxSequence uint64
	openSessionCounts := make(map[string]int, len(document.Directories))
	consumedTicketsBySession := make(map[string]int)

	for index := range document.Directories {
		record := &document.Directories[index]
		if record.ID == "" || record.Revision < 1 || record.OpenSessions < 0 || !validDirectoryLedgerState(record.State) {
			return nil, malformedLedger("invalid directory anchor")
		}
		if _, exists := loaded.directories[record.ID]; exists {
			return nil, malformedLedger(fmt.Sprintf("duplicate directory %q", record.ID))
		}

		directory := &directoryEntry{
			view: AnchorView{
				ID:       record.ID,
				Revision: record.Revision,
				State:    record.State,
			},
			principals: make(map[string]*principalEntry, len(record.Principals)),
		}
		for dn, principal := range record.Principals {
			if dn == "" || !validPrincipalLedgerState(principal.State) {
				return nil, malformedLedger("invalid principal record")
			}
			if _, exists := directory.principals[dn]; exists {
				return nil, malformedLedger(fmt.Sprintf("duplicate principal %q", dn))
			}
			directory.principals[dn] = &principalEntry{
				secret: principal.Secret,
				state:  principal.State,
			}
		}
		loaded.directories[record.ID] = directory
	}

	if len(loaded.directories) > loaded.limits.MaxDirectories {
		return nil, malformedLedger("directory count exceeds limits")
	}
	for _, directory := range loaded.directories {
		if len(directory.principals) > loaded.limits.MaxPrincipalsPerDirectory {
			return nil, malformedLedger("principal count exceeds limits")
		}
	}

	for index := range document.Sessions {
		record := &document.Sessions[index]
		if record.ID == "" || !validSessionLedgerState(record.State) ||
			record.Hops < 0 || record.HopBudget <= 0 || record.Hops > record.HopBudget ||
			record.CurrentRevision < 1 || record.DN == "" ||
			record.OriginDirectory == "" || record.OriginDN == "" {
			return nil, malformedLedger("invalid session record")
		}
		if _, exists := loaded.sessions[record.ID]; exists {
			return nil, malformedLedger(fmt.Sprintf("duplicate session %q", record.ID))
		}
		sequence, validSequence := ledgerSequence(record.ID)
		if !validSequence {
			return nil, malformedLedger("invalid session sequence")
		}
		if sequence > maxSequence {
			maxSequence = sequence
		}

		currentDirectory, ok := loaded.directories[record.Directory]
		if !ok {
			return nil, malformedLedger("session references unknown directory")
		}
		originDirectory, ok := loaded.directories[record.OriginDirectory]
		if !ok {
			return nil, malformedLedger("session origin references unknown directory")
		}
		if _, ok := originDirectory.principals[record.OriginDN]; !ok {
			return nil, malformedLedger("session origin principal is missing")
		}
		if record.State == SessionOpen && record.Hops != 0 {
			return nil, malformedLedger("open session has hops")
		}
		if record.State == SessionFollowing && record.Hops == 0 {
			return nil, malformedLedger("following session has no hops")
		}

		session := &sessionEntry{
			view: SessionView{
				ID:        record.ID,
				Directory: record.Directory,
				DN:        record.DN,
				State:     record.State,
				Hops:      record.Hops,
				HopBudget: record.HopBudget,
			},
			originDirectory: record.OriginDirectory,
			originDN:        record.OriginDN,
			currentRevision: record.CurrentRevision,
		}
		loaded.sessions[record.ID] = session

		if record.State == SessionOpen || record.State == SessionFollowing {
			loaded.activeSessions++
			currentDirectory.openSessions++
			openSessionCounts[record.Directory]++
		}
	}

	if loaded.activeSessions > loaded.limits.MaxSessions {
		return nil, malformedLedger("active session count exceeds limits")
	}
	for _, record := range document.Directories {
		if record.OpenSessions != openSessionCounts[record.ID] {
			return nil, malformedLedger("directory session count mismatch")
		}
	}

	for index := range document.Tickets {
		record := &document.Tickets[index]
		if record.ID == "" || !validTicketLedgerState(record.State) ||
			record.Session == "" || record.Directory == "" || record.DN == "" || record.AnchorRevision < 1 {
			return nil, malformedLedger("invalid ticket record")
		}
		if _, exists := loaded.tickets[record.ID]; exists {
			return nil, malformedLedger(fmt.Sprintf("duplicate ticket %q", record.ID))
		}
		sequence, validSequence := ledgerSequence(record.ID)
		if !validSequence {
			return nil, malformedLedger("invalid ticket sequence")
		}
		if sequence > maxSequence {
			maxSequence = sequence
		}
		if _, ok := loaded.sessions[record.Session]; !ok {
			return nil, malformedLedger("ticket references unknown session")
		}
		if _, ok := loaded.directories[record.Directory]; !ok {
			return nil, malformedLedger("ticket references unknown directory")
		}

		loaded.tickets[record.ID] = &ticketEntry{
			view: ContinuationView{
				ID:             record.ID,
				Session:        record.Session,
				Directory:      record.Directory,
				DN:             record.DN,
				State:          record.State,
				AnchorRevision: record.AnchorRevision,
			},
		}
		if record.State == ContinuationMinted {
			loaded.outstandingTickets++
		} else if record.State == ContinuationConsumed {
			consumedTicketsBySession[record.Session]++
		}
	}

	if loaded.outstandingTickets > loaded.limits.MaxTickets {
		return nil, malformedLedger("outstanding ticket count exceeds limits")
	}
	if document.Seq < maxSequence {
		return nil, malformedLedger("ledger sequence high-water mark rolled back")
	}
	for _, record := range document.Sessions {
		if record.Hops != consumedTicketsBySession[record.ID] {
			return nil, malformedLedger("session hop count does not match consumed tickets")
		}
		if record.CurrentRevision > loaded.directories[record.Directory].view.Revision {
			return nil, malformedLedger("session anchor revision is ahead of directory")
		}
	}
	for _, record := range document.Tickets {
		if record.AnchorRevision > loaded.directories[record.Directory].view.Revision {
			return nil, malformedLedger("ticket anchor revision is ahead of directory")
		}
	}

	return loaded, nil
}
