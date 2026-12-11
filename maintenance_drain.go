package task

import (
	"encoding/json"
	"errors"
	"slices"
	"sync"
)

// ErrNotImplemented marks every operation whose behaviour still has to be
// supplied.
var ErrNotImplemented = errors.New("not implemented")

// Errors reported by the maintenance drain ledger.
var (
	ErrConfig            = errors.New("invalid maintenance config")
	ErrArgument          = errors.New("invalid maintenance argument")
	ErrUnknownSession    = errors.New("unknown session")
	ErrDuplicateSession  = errors.New("session already admitted")
	ErrSessionLimit      = errors.New("session table full")
	ErrSessionState      = errors.New("session is not in the required state")
	ErrMaintenanceActive = errors.New("maintenance window already open")
	ErrMaintenanceIdle   = errors.New("maintenance window is not open")
	ErrBatchLimit        = errors.New("drain batch is full")
	ErrNoBatch           = errors.New("drain batch holds no session")
	ErrBatchOpen         = errors.New("drain batch is still open")
	ErrSealLimit         = errors.New("sealed batch table full")
	ErrStaleGeneration   = errors.New("stale maintenance generation")
	ErrSnapshot          = errors.New("malformed maintenance snapshot")
	ErrInvariant         = errors.New("maintenance ledger invariant violated")
)

// Config bounds one maintenance drain ledger.
type Config struct {
	MaxSessions int // sessions the ledger may hold at once
	MaxBatch    int // sessions one drain batch may hold
	MaxSeals    int // sealed batches the ledger may retain
	MaxScan     int // sessions one decision may inspect
}

// SessionView reports one session and the tables it belongs to.
type SessionView struct {
	Session  string
	Pending  bool
	Online   bool
	Drained  bool
	Sealed   bool
	Epoch    uint64
	Revision uint64
}

// MaintenanceView reports one maintenance window.
type MaintenanceView struct {
	Active   bool
	Epoch    uint64
	Sessions int
	Drained  int
	Sealed   int
	Revision uint64
}

// DrainReceipt is the outcome of one accepted session drain.
type DrainReceipt struct {
	Session  string
	Batch    uint64
	Online   int
	Drained  int
	Scanned  int
	Revision uint64
}

// SealReport is the outcome of one accepted batch seal.
type SealReport struct {
	Batch       uint64
	Sealed      int
	TotalSealed int
	Online      int
	Drained     int
	Scanned     int
	Revision    uint64
}

// BatchView reports one retained sealed batch.
type BatchView struct {
	Batch    uint64
	Sealed   int
	Revision uint64
}

// Summary reports the shape of the maintenance ledger.
type Summary struct {
	Sessions int
	Pending  int
	Online   int
	Drained  int
	Sealed   int
	Batches  int
	Revision uint64
}

// Stats counts the activity of one maintenance ledger.
type Stats struct {
	Begins         int64
	Commits        int64
	Aborts         int64
	Drains         int64
	Seals          int64
	SealedSessions int64
	Rejected       int64
	Restores       int64
	Sessions       int
	Pending        int
	Online         int
	Drained        int
	Sealed         int
	Scanned        int
	Revision       uint64
}

// sessionRow is one session and its position in the maintenance tables.
type sessionRow struct {
	session  string
	pending  bool
	online   bool
	drained  bool
	sealed   bool
	epoch    uint64
	revision uint64
	batch    uint64
}

// MaintenanceDrain arbitrates the session table and the maintenance ledger.
type MaintenanceDrain struct {
	cfg Config

	mu        sync.Mutex
	epoch     uint64
	active    bool
	revision  uint64
	nextBatch uint64
	batch     []string
	batches   []BatchView
	sessions  map[string]*sessionRow

	lastSession SessionView
	lastDrain   DrainReceipt
	lastSeal    SealReport
	stats       Stats
}

const (
	snapshotMagic   = "gsb-batch68-maintenance-drain"
	snapshotVersion = 1
)

type snapshotDTO struct {
	Magic       string        `json:"magic"`
	Version     int           `json:"version"`
	Config      Config        `json:"config"`
	Epoch       uint64        `json:"epoch"`
	Active      bool          `json:"active"`
	Revision    uint64        `json:"revision"`
	NextBatch   uint64        `json:"next_batch"`
	Batch       []string      `json:"batch"`
	Batches     []BatchView   `json:"batches"`
	Sessions    []sessionSnap `json:"sessions"`
	Stats       Stats         `json:"stats"`
	LastSession SessionView   `json:"last_session"`
	LastDrain   DrainReceipt  `json:"last_drain"`
	LastSeal    SealReport    `json:"last_seal"`
}

type sessionSnap struct {
	ID       string `json:"id"`
	Pending  bool   `json:"pending"`
	Online   bool   `json:"online"`
	Drained  bool   `json:"drained"`
	Sealed   bool   `json:"sealed"`
	Epoch    uint64 `json:"epoch"`
	Revision uint64 `json:"revision"`
	Batch    uint64 `json:"batch"`
}

// NewMaintenanceDrain builds a usable, empty ledger with the given bounds.
func NewMaintenanceDrain(cfg Config) *MaintenanceDrain {
	return &MaintenanceDrain{
		cfg:       cfg,
		nextBatch: 1,
		sessions:  make(map[string]*sessionRow),
	}
}

// Config returns the bounds the ledger was built with.
func (m *MaintenanceDrain) Config() Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// Configure replaces the bounds used by later operations.
func (m *MaintenanceDrain) Configure(cfg Config) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if cfg.MaxSessions <= 0 || cfg.MaxBatch <= 0 || cfg.MaxSeals <= 0 || cfg.MaxScan <= 0 {
		return m.rejectLocked(ErrConfig)
	}
	if cfg.MaxSessions < len(m.sessions) || cfg.MaxBatch < len(m.batch) || cfg.MaxSeals < len(m.batches) {
		return m.rejectLocked(ErrConfig)
	}

	m.cfg = cfg
	return nil
}

// Generation reports the current maintenance generation.
func (m *MaintenanceDrain) Generation() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.epoch
}

// BeginSession stages one session admission and records the generation it was
// taken at.
func (m *MaintenanceDrain) BeginSession(session string) (SessionView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if session == "" {
		return SessionView{}, m.rejectLocked(ErrArgument)
	}
	if _, exists := m.sessions[session]; exists {
		return SessionView{}, m.rejectLocked(ErrDuplicateSession)
	}
	if len(m.sessions) >= m.cfg.MaxSessions {
		return SessionView{}, m.rejectLocked(ErrSessionLimit)
	}

	revision := m.bumpRevisionLocked()
	row := &sessionRow{
		session:  session,
		pending:  true,
		epoch:    m.epoch,
		revision: revision,
	}
	m.sessions[session] = row

	m.stats.Begins++
	m.stats.Sessions = len(m.sessions)
	m.stats.Pending++

	view := m.sessionViewLocked(row)
	m.lastSession = view
	return view, nil
}

// CommitSession publishes one staged admission.
func (m *MaintenanceDrain) CommitSession(session string, epoch uint64) (SessionView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if session == "" {
		return SessionView{}, m.rejectLocked(ErrArgument)
	}
	row, exists := m.sessions[session]
	if !exists {
		return SessionView{}, m.rejectLocked(ErrUnknownSession)
	}
	if epoch != m.epoch {
		return SessionView{}, m.rejectLocked(ErrStaleGeneration)
	}
	if m.active {
		return SessionView{}, m.rejectLocked(ErrMaintenanceActive)
	}
	if !row.pending {
		return SessionView{}, m.rejectLocked(ErrSessionState)
	}

	revision := m.bumpRevisionLocked()
	row.pending = false
	row.online = true
	row.revision = revision

	m.stats.Commits++
	m.stats.Pending--
	m.stats.Online++
	m.stats.Sessions = len(m.sessions)

	view := m.sessionViewLocked(row)
	m.lastSession = view
	return view, nil
}

// AbortSession drops one staged admission. Only a pending session may be
// aborted.
func (m *MaintenanceDrain) AbortSession(session string) (SessionView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if session == "" {
		return SessionView{}, m.rejectLocked(ErrArgument)
	}
	row, exists := m.sessions[session]
	if !exists {
		return SessionView{}, m.rejectLocked(ErrUnknownSession)
	}
	if !row.pending {
		return SessionView{}, m.rejectLocked(ErrSessionState)
	}

	revision := m.bumpRevisionLocked()
	delete(m.sessions, session)

	m.stats.Aborts++
	m.stats.Sessions = len(m.sessions)
	m.stats.Pending--

	view := SessionView{Session: session, Revision: revision}
	m.lastSession = view
	return view, nil
}

// Session reports one session.
func (m *MaintenanceDrain) Session(session string) (SessionView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	row, exists := m.sessions[session]
	if !exists {
		return SessionView{}, false
	}
	return m.sessionViewLocked(row), true
}

// Sessions lists the online sessions in ascending identifier order.
func (m *MaintenanceDrain) Sessions() []string {
	m.mu.Lock()
	defer m.mu.Unlock()

	online := make([]string, 0, m.stats.Online)
	for id, row := range m.sessions {
		if row.online {
			online = append(online, id)
		}
	}
	slices.Sort(online)
	return online
}

// PendingSessions lists the staged admissions in ascending identifier order.
func (m *MaintenanceDrain) PendingSessions() []string {
	m.mu.Lock()
	defer m.mu.Unlock()

	pending := make([]string, 0, m.stats.Pending)
	for id, row := range m.sessions {
		if row.pending {
			pending = append(pending, id)
		}
	}
	slices.Sort(pending)
	return pending
}

// DrainedSessions lists the sessions of the open drain batch in ascending
// identifier order.
func (m *MaintenanceDrain) DrainedSessions() []string {
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.batch) == 0 {
		return nil
	}
	drained := append([]string(nil), m.batch...)
	slices.Sort(drained)
	return drained
}

// SessionCount reports how many sessions the ledger holds.
func (m *MaintenanceDrain) SessionCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}

// BeginMaintenance opens a maintenance window and advances the generation.
func (m *MaintenanceDrain) BeginMaintenance() (MaintenanceView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.active {
		return MaintenanceView{}, m.rejectLocked(ErrMaintenanceActive)
	}

	m.active = true
	m.epoch++
	m.bumpRevisionLocked()
	return m.maintenanceViewLocked(), nil
}

// EndMaintenance closes the open window and advances the generation again.
func (m *MaintenanceDrain) EndMaintenance(epoch uint64) (MaintenanceView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.active {
		return MaintenanceView{}, m.rejectLocked(ErrMaintenanceIdle)
	}
	if epoch != m.epoch {
		return MaintenanceView{}, m.rejectLocked(ErrStaleGeneration)
	}
	if len(m.batch) > 0 {
		return MaintenanceView{}, m.rejectLocked(ErrBatchOpen)
	}

	m.active = false
	m.epoch++
	m.bumpRevisionLocked()
	return m.maintenanceViewLocked(), nil
}

// Maintenance reports the current maintenance window.
func (m *MaintenanceDrain) Maintenance() (MaintenanceView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.maintenanceViewLocked(), m.active
}

// DrainSession moves one online session into the open drain batch.
func (m *MaintenanceDrain) DrainSession(session string, epoch uint64) (DrainReceipt, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.active {
		return DrainReceipt{}, m.rejectLocked(ErrMaintenanceIdle)
	}
	if epoch != m.epoch {
		return DrainReceipt{}, m.rejectLocked(ErrStaleGeneration)
	}
	if session == "" {
		return DrainReceipt{}, m.rejectLocked(ErrArgument)
	}
	row, exists := m.sessions[session]
	if !exists {
		return DrainReceipt{}, m.rejectLocked(ErrUnknownSession)
	}
	if !row.online {
		return DrainReceipt{}, m.rejectLocked(ErrSessionState)
	}
	if len(m.batch) >= m.cfg.MaxBatch {
		return DrainReceipt{}, m.rejectLocked(ErrBatchLimit)
	}

	revision := m.bumpRevisionLocked()
	row.online = false
	row.drained = true
	row.sealed = false
	row.batch = m.nextBatch
	row.revision = revision
	m.batch = append(m.batch, session)

	m.stats.Drains++
	m.stats.Online--
	m.stats.Drained++
	m.stats.Scanned = 1

	receipt := DrainReceipt{
		Session:  session,
		Batch:    m.nextBatch,
		Online:   m.stats.Online,
		Drained:  m.stats.Drained,
		Scanned:  1,
		Revision: revision,
	}
	m.lastDrain = receipt
	return receipt, nil
}

// SealBatch closes the open drain batch and retains it.
func (m *MaintenanceDrain) SealBatch(epoch uint64) (SealReport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.active {
		return SealReport{}, m.rejectLocked(ErrMaintenanceIdle)
	}
	if epoch != m.epoch {
		return SealReport{}, m.rejectLocked(ErrStaleGeneration)
	}
	if len(m.batch) == 0 {
		return SealReport{}, m.rejectLocked(ErrNoBatch)
	}
	if len(m.batches) >= m.cfg.MaxSeals {
		return SealReport{}, m.rejectLocked(ErrSealLimit)
	}

	batchID := m.nextBatch
	sealedCount := len(m.batch)
	revision := m.bumpRevisionLocked()

	m.batches = append(m.batches, BatchView{
		Batch:    batchID,
		Sealed:   sealedCount,
		Revision: revision,
	})
	m.batch = nil
	m.nextBatch++

	m.stats.Seals++
	m.stats.SealedSessions += int64(sealedCount)
	m.stats.Sealed += sealedCount
	m.stats.Drained = 0
	m.stats.Scanned = 1

	report := SealReport{
		Batch:       batchID,
		Sealed:      sealedCount,
		TotalSealed: m.stats.Sealed,
		Online:      m.stats.Online,
		Drained:     0,
		Scanned:     1,
		Revision:    revision,
	}
	m.lastSeal = report
	return report, nil
}

// DrainedCount reports how many sessions the open drain batch holds.
func (m *MaintenanceDrain) DrainedCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.batch)
}

// Batches lists the retained sealed batches in ascending batch order.
func (m *MaintenanceDrain) Batches() []BatchView {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.batches) == 0 {
		return nil
	}
	return append([]BatchView(nil), m.batches...)
}

// Summary reports the shape of the maintenance ledger.
func (m *MaintenanceDrain) Summary() Summary {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.summaryLocked()
}

// Stats reports the counters of the maintenance ledger.
func (m *MaintenanceDrain) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stats
}

// LastSession reports the most recent accepted session transition.
func (m *MaintenanceDrain) LastSession() SessionView {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastSession
}

// LastDrain reports the most recent accepted drain.
func (m *MaintenanceDrain) LastDrain() DrainReceipt {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastDrain
}

// LastSeal reports the most recent accepted batch seal.
func (m *MaintenanceDrain) LastSeal() SealReport {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastSeal
}

// Snapshot exports the complete ledger as opaque bytes.
func (m *MaintenanceDrain) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	dto := snapshotDTO{
		Magic:       snapshotMagic,
		Version:     snapshotVersion,
		Config:      m.cfg,
		Epoch:       m.epoch,
		Active:      m.active,
		Revision:    m.revision,
		NextBatch:   m.nextBatch,
		Batch:       append([]string(nil), m.batch...),
		Batches:     append([]BatchView(nil), m.batches...),
		Sessions:    make([]sessionSnap, 0, len(m.sessions)),
		Stats:       m.stats,
		LastSession: m.lastSession,
		LastDrain:   m.lastDrain,
		LastSeal:    m.lastSeal,
	}
	for id, row := range m.sessions {
		dto.Sessions = append(dto.Sessions, sessionSnap{
			ID:       id,
			Pending:  row.pending,
			Online:   row.online,
			Drained:  row.drained,
			Sealed:   row.sealed,
			Epoch:    row.epoch,
			Revision: row.revision,
			Batch:    row.batch,
		})
	}

	data, err := json.Marshal(&dto)
	if err != nil {
		return nil, ErrSnapshot
	}
	return data, nil
}

// Restore replaces the whole ledger with one exported earlier.
func (m *MaintenanceDrain) Restore(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	dto, err := decodeSnapshot(data)
	if err != nil {
		return m.rejectLocked(ErrSnapshot)
	}
	candidate, err := buildSnapshotCandidate(dto)
	if err != nil {
		return m.rejectLocked(ErrSnapshot)
	}

	m.cfg = candidate.cfg
	m.epoch = candidate.epoch
	m.active = candidate.active
	m.revision = candidate.revision
	m.nextBatch = candidate.nextBatch
	m.batch = candidate.batch
	m.batches = candidate.batches
	m.sessions = candidate.sessions
	m.lastSession = candidate.lastSession
	m.lastDrain = candidate.lastDrain
	m.lastSeal = candidate.lastSeal
	m.stats = candidate.stats
	m.stats.Restores++
	return nil
}

// Validate checks the internal consistency of the complete ledger.
func (m *MaintenanceDrain) Validate() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.validateLocked(); err != nil {
		return ErrInvariant
	}
	return nil
}

func (m *MaintenanceDrain) rejectLocked(err error) error {
	m.stats.Rejected++
	return err
}

func (m *MaintenanceDrain) bumpRevisionLocked() uint64 {
	m.revision++
	m.stats.Revision = m.revision
	return m.revision
}

func (m *MaintenanceDrain) sessionViewLocked(row *sessionRow) SessionView {
	view := SessionView{
		Session: row.session,
		Epoch:   row.epoch,
	}

	switch {
	case row.pending:
		view.Pending = true
		view.Revision = row.revision
	case row.online:
		view.Online = true
		view.Revision = row.revision
	case row.drained:
		if row.batch == m.nextBatch {
			view.Drained = true
			view.Revision = row.revision
			break
		}
		if row.batch > 0 && row.batch <= uint64(len(m.batches)) && m.batches[row.batch-1].Batch == row.batch {
			view.Sealed = true
			view.Revision = m.batches[row.batch-1].Revision
			break
		}
		view.Drained = true
		view.Revision = row.revision
	case row.sealed:
		view.Sealed = true
		view.Revision = row.revision
	}

	return view
}

func (m *MaintenanceDrain) maintenanceViewLocked() MaintenanceView {
	return MaintenanceView{
		Active:   m.active,
		Epoch:    m.epoch,
		Sessions: m.stats.Online,
		Drained:  len(m.batch),
		Sealed:   m.stats.Sealed,
		Revision: m.revision,
	}
}

func (m *MaintenanceDrain) summaryLocked() Summary {
	return Summary{
		Sessions: len(m.sessions),
		Pending:  m.stats.Pending,
		Online:   m.stats.Online,
		Drained:  len(m.batch),
		Sealed:   m.stats.Sealed,
		Batches:  len(m.batches),
		Revision: m.revision,
	}
}

func decodeSnapshot(data []byte) (*snapshotDTO, error) {
	var dto snapshotDTO
	if err := json.Unmarshal(data, &dto); err != nil {
		return nil, err
	}
	if dto.Magic != snapshotMagic || dto.Version != snapshotVersion {
		return nil, ErrSnapshot
	}
	return &dto, nil
}

func buildSnapshotCandidate(dto *snapshotDTO) (*MaintenanceDrain, error) {
	candidate := &MaintenanceDrain{
		cfg:         dto.Config,
		epoch:       dto.Epoch,
		active:      dto.Active,
		revision:    dto.Revision,
		nextBatch:   dto.NextBatch,
		batch:       dto.Batch,
		batches:     dto.Batches,
		sessions:    make(map[string]*sessionRow, len(dto.Sessions)),
		lastSession: dto.LastSession,
		lastDrain:   dto.LastDrain,
		lastSeal:    dto.LastSeal,
		stats:       dto.Stats,
	}

	for _, item := range dto.Sessions {
		if item.ID == "" {
			return nil, ErrSnapshot
		}
		if _, exists := candidate.sessions[item.ID]; exists {
			return nil, ErrSnapshot
		}
		candidate.sessions[item.ID] = &sessionRow{
			session:  item.ID,
			pending:  item.Pending,
			online:   item.Online,
			drained:  item.Drained,
			sealed:   item.Sealed,
			epoch:    item.Epoch,
			revision: item.Revision,
			batch:    item.Batch,
		}
	}

	if err := candidate.validateLocked(); err != nil {
		return nil, err
	}
	return candidate, nil
}

func (m *MaintenanceDrain) validateLocked() error {
	cfg := m.cfg
	if cfg.MaxSessions <= 0 || cfg.MaxBatch <= 0 || cfg.MaxSeals <= 0 || cfg.MaxScan <= 0 {
		return ErrInvariant
	}
	if len(m.sessions) > cfg.MaxSessions || len(m.batch) > cfg.MaxBatch || len(m.batches) > cfg.MaxSeals {
		return ErrInvariant
	}
	if m.nextBatch == 0 || m.nextBatch != uint64(len(m.batches)+1) {
		return ErrInvariant
	}
	if m.active {
		if m.epoch == 0 || m.epoch%2 == 0 {
			return ErrInvariant
		}
	} else if m.epoch%2 == 1 || len(m.batch) != 0 {
		return ErrInvariant
	}
	if m.stats.Revision != m.revision {
		return ErrInvariant
	}

	sealedTotal := 0
	var previousBatchRevision uint64
	for index, batch := range m.batches {
		if batch.Batch != uint64(index+1) || batch.Sealed <= 0 || batch.Revision == 0 {
			return ErrInvariant
		}
		if batch.Revision <= previousBatchRevision || batch.Revision > m.revision {
			return ErrInvariant
		}
		previousBatchRevision = batch.Revision
		sealedTotal += batch.Sealed
	}

	currentBatchIDs := make(map[string]struct{}, len(m.batch))
	for _, id := range m.batch {
		if id == "" {
			return ErrInvariant
		}
		if _, duplicated := currentBatchIDs[id]; duplicated {
			return ErrInvariant
		}
		currentBatchIDs[id] = struct{}{}

		row, exists := m.sessions[id]
		if !exists || !row.drained || row.pending || row.online || row.sealed || row.batch != m.nextBatch {
			return ErrInvariant
		}
	}

	pendingCount := 0
	onlineCount := 0
	currentDrainedCount := 0
	sealedRowCount := 0
	sealedByBatch := make(map[uint64]int, len(m.batches))

	for id, row := range m.sessions {
		if id == "" || row.session != id || row.revision == 0 || row.revision > m.revision || row.epoch > m.epoch {
			return ErrInvariant
		}

		switch {
		case row.pending:
			if row.online || row.drained || row.sealed || row.batch != 0 {
				return ErrInvariant
			}
			pendingCount++
		case row.online:
			if row.pending || row.drained || row.sealed || row.batch != 0 {
				return ErrInvariant
			}
			onlineCount++
		case row.drained:
			if row.pending || row.online {
				return ErrInvariant
			}
			if row.batch == m.nextBatch {
				if row.sealed {
					return ErrInvariant
				}
				currentDrainedCount++
				if _, inBatch := currentBatchIDs[id]; !inBatch {
					return ErrInvariant
				}
			} else {
				if row.batch == 0 || row.batch > uint64(len(m.batches)) || m.batches[row.batch-1].Batch != row.batch {
					return ErrInvariant
				}
				sealedByBatch[row.batch]++
				sealedRowCount++
			}
		case row.sealed:
			if row.pending || row.online || row.drained {
				return ErrInvariant
			}
			if row.batch == 0 || row.batch > uint64(len(m.batches)) || m.batches[row.batch-1].Batch != row.batch {
				return ErrInvariant
			}
			sealedByBatch[row.batch]++
			sealedRowCount++
		default:
			return ErrInvariant
		}
	}

	if currentDrainedCount != len(m.batch) {
		return ErrInvariant
	}
	if len(sealedByBatch) != len(m.batches) || sealedRowCount != sealedTotal {
		return ErrInvariant
	}
	for _, batch := range m.batches {
		if sealedByBatch[batch.Batch] != batch.Sealed {
			return ErrInvariant
		}
	}

	if m.stats.Sessions != len(m.sessions) ||
		m.stats.Pending != pendingCount ||
		m.stats.Online != onlineCount ||
		m.stats.Drained != len(m.batch) ||
		m.stats.Sealed != sealedRowCount ||
		m.stats.SealedSessions != int64(sealedRowCount) {
		return ErrInvariant
	}

	return nil
}
