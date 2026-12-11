package task

import (
	"errors"
	"sort"
	"sync"
)

const invalidHandle uint32 = 0xffffffff

const (
	outcomePass byte = iota
	outcomeFail
)

// errNotImplemented is retained by the original scaffold. The ledger below
// implements every exported operation.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the backup offsite drill ledger.
var (
	ErrConfig            = errors.New("invalid backup drill config")
	ErrArgument          = errors.New("invalid backup drill argument")
	ErrUnknownBackup     = errors.New("unknown backup")
	ErrDuplicateBackup   = errors.New("backup already exists")
	ErrBackupLimit       = errors.New("backup table full")
	ErrLagLimit          = errors.New("replication lag exceeds the configured bound")
	ErrNotReplicated     = errors.New("backup has no completed offsite copy")
	ErrUnknownCheckpoint = errors.New("unknown recoverable point")
	ErrDuplicatePoint    = errors.New("recoverable point already exists")
	ErrCheckpointLimit   = errors.New("recoverable point table full")
	ErrPointStale        = errors.New("recoverable point belongs to an older offsite generation")
	ErrDrillLimit        = errors.New("drill ledger full")
	ErrOutcome           = errors.New("unknown drill outcome")
	ErrRetireOrder       = errors.New("backup cannot be retired in its current state")
	ErrSnapshot          = errors.New("malformed backup drill snapshot")
	ErrInvariant         = errors.New("backup drill ledger invariant violated")
)

// Config bounds one backup offsite drill ledger. MaxLag is the largest
// replication lag a single offsite copy may report.
type Config struct {
	MaxBackups     int
	MaxCheckpoints int
	MaxDrills      int
	MaxLag         uint64
	MaxScan        int
}

type BackupView struct {
	Backup         string
	Bytes          int64
	Replicated     bool
	CopyGeneration uint64
	Lag            uint64
	Revision       uint64
}

type ReplicationReceipt struct {
	Backup         string
	CopyGeneration uint64
	Lag            uint64
	Pending        int
	Scanned        int
	Revision       uint64
}

type CheckpointView struct {
	Checkpoint     string
	Backup         string
	CopyGeneration uint64
	Offsite        bool
	Drills         int
	Revision       uint64
}

type RestoreReport struct {
	Checkpoint     string
	Backup         string
	CopyGeneration uint64
	Bytes          int64
	Scanned        int
	Revision       uint64
}

type DrillView struct {
	Checkpoint string
	Outcome    string
	Lag        uint64
	Revision   uint64
}

type DrillReceipt struct {
	Checkpoint string
	Outcome    string
	Drills     int
	Covered    int
	Points     int
	Scanned    int
	Revision   uint64
}

type OffsiteView struct {
	Backup         string
	CopyGeneration uint64
	Lag            uint64
	Checksum       string
}

type LagSummary struct {
	Copies   int
	MaxLag   uint64
	TotalLag uint64
	Pending  int
}

type CoverageSummary struct {
	Points  int
	Drills  int
	Covered int
	Missing int
}

type RetireReport struct {
	Backup      string
	Checkpoints int
	Drills      int
	Offsite     bool
	Scanned     int
	Revision    uint64
}

type Summary struct {
	Backups     int
	Offsite     int
	Pending     int
	Checkpoints int
	Drills      int
	Revision    uint64
}

type Stats struct {
	Creates      int64
	Replications int64
	Checkpoints  int64
	Recovers     int64
	Drills       int64
	Retires      int64
	Rejected     int64
	Restores     int64
	Backups      int
	Points       int
	Scanned      int
	Revision     uint64
}

// backupRecord is the compact local-backup row. Handles are slice indices and
// remain stable until an explicit retirement compaction.
type backupRecord struct {
	id              string
	bytes           int64
	copyGeneration  uint64
	lag             uint64
	checksum        string
	revision        uint64
	firstCheckpoint uint32
	lastCheckpoint  uint32
	liveCheckpoints int32
	coveredLive     int32
}

// checkpointRecord is one recoverable point bound to one offsite generation.
// Superseded rows remain indexed as history until their backup is retired, but
// isLiveCheckpoint excludes them from the recoverable-point surface.
type checkpointRecord struct {
	id             string
	backup         uint32
	copyGeneration uint64
	revision       uint64
	firstDrill     uint32
	lastDrill      uint32
	drillCount     uint32
	nextBackup     uint32
}

// drillRecord is one append-only recording-order drill entry.
type drillRecord struct {
	checkpoint uint32
	revision   uint64
	lag        uint64
	next       uint32
	outcome    byte
}

type BackupOffsiteDrill struct {
	cfg Config

	mu       sync.Mutex
	revision uint64

	backupIndex     *stringIndex
	checkpointIndex *stringIndex
	backups         []backupRecord
	checkpoints     []checkpointRecord
	drills          []drillRecord

	stats          Stats
	pendingBackups int
	offsiteCopies  int
	livePoints     int
	coveredPoints  int
	drillRecords   int

	lastReplication ReplicationReceipt
	lastCheckpoint  CheckpointView
	lastRecover     RestoreReport
	lastDrill       DrillReceipt
}

func NewBackupOffsiteDrill(cfg Config) *BackupOffsiteDrill {
	s := &BackupOffsiteDrill{
		cfg:         cfg,
		backups:     make([]backupRecord, 0, max(16, cfg.MaxBackups)),
		checkpoints: make([]checkpointRecord, 0, max(16, cfg.MaxCheckpoints)),
		drills:      make([]drillRecord, 0, 16),
	}
	s.backupIndex = newStringIndexWithHint(cfg.MaxBackups)
	s.backupIndex.keyOf = func(handle uint32) string { return s.backups[handle].id }
	s.checkpointIndex = newStringIndexWithHint(cfg.MaxCheckpoints)
	s.checkpointIndex.keyOf = func(handle uint32) string { return s.checkpoints[handle].id }
	return s
}

func validConfig(cfg Config) bool {
	return cfg.MaxBackups > 0 &&
		cfg.MaxCheckpoints > 0 &&
		cfg.MaxDrills > 0 &&
		cfg.MaxLag > 0 &&
		cfg.MaxScan > 0
}

func outcomeByte(outcome string) byte {
	if outcome == "fail" {
		return outcomeFail
	}
	return outcomePass
}

func outcomeString(outcome byte) string {
	if outcome == outcomeFail {
		return "fail"
	}
	return "pass"
}

func (s *BackupOffsiteDrill) backupView(h uint32) BackupView {
	row := &s.backups[h]
	return BackupView{
		Backup:         row.id,
		Bytes:          row.bytes,
		Replicated:     row.copyGeneration != 0,
		CopyGeneration: row.copyGeneration,
		Lag:            row.lag,
		Revision:       row.revision,
	}
}

func (s *BackupOffsiteDrill) isLiveCheckpoint(h uint32) bool {
	if h == invalidHandle || int(h) >= len(s.checkpoints) {
		return false
	}
	cp := &s.checkpoints[h]
	if cp.backup == invalidHandle || int(cp.backup) >= len(s.backups) {
		return false
	}
	owner := &s.backups[cp.backup]
	return cp.copyGeneration != 0 && owner.copyGeneration == cp.copyGeneration
}

func sortedStrings(values []string) []string {
	sort.Strings(values)
	return values
}

func (s *BackupOffsiteDrill) checkpointView(h uint32) CheckpointView {
	cp := &s.checkpoints[h]
	owner := &s.backups[cp.backup]
	return CheckpointView{
		Checkpoint:     cp.id,
		Backup:         owner.id,
		CopyGeneration: cp.copyGeneration,
		Offsite:        true,
		Drills:         int(cp.drillCount),
		Revision:       cp.revision,
	}
}

func (s *BackupOffsiteDrill) drillViews(h uint32) []DrillView {
	cp := &s.checkpoints[h]
	views := make([]DrillView, 0, cp.drillCount)
	for index := cp.firstDrill; index != invalidHandle; index = s.drills[index].next {
		record := &s.drills[index]
		views = append(views, DrillView{
			Checkpoint: cp.id,
			Outcome:    outcomeString(record.outcome),
			Lag:        record.lag,
			Revision:   record.revision,
		})
	}
	return views
}

func (s *BackupOffsiteDrill) rejectLocked() {
	s.stats.Rejected++
}

func (s *BackupOffsiteDrill) Config() Config { return s.cfg }

func (s *BackupOffsiteDrill) Configure(cfg Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validConfig(cfg) ||
		cfg.MaxBackups < s.backupIndex.Len() ||
		cfg.MaxCheckpoints < s.checkpointIndex.Len() ||
		cfg.MaxDrills < s.drillRecords {
		s.rejectLocked()
		return ErrConfig
	}
	s.cfg = cfg
	return nil
}

func (s *BackupOffsiteDrill) Generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revision
}

func (s *BackupOffsiteDrill) CreateBackup(backup string, bytes int64) (BackupView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if backup == "" || bytes <= 0 {
		s.rejectLocked()
		return BackupView{}, ErrArgument
	}
	if _, exists := s.backupIndex.Lookup(backup); exists {
		s.rejectLocked()
		return BackupView{}, ErrDuplicateBackup
	}
	if s.backupIndex.Len() >= s.cfg.MaxBackups {
		s.rejectLocked()
		return BackupView{}, ErrBackupLimit
	}

	s.revision++
	handle := uint32(len(s.backups))
	s.backups = append(s.backups, backupRecord{
		id:              backup,
		bytes:           bytes,
		revision:        s.revision,
		firstCheckpoint: invalidHandle,
		lastCheckpoint:  invalidHandle,
	})
	s.backupIndex.Put(backup, handle)
	s.pendingBackups++

	s.stats.Creates++
	s.stats.Backups = s.backupIndex.Len()
	s.stats.Points = s.livePoints
	s.stats.Scanned = 1
	s.stats.Revision = s.revision
	return s.backupView(handle), nil
}

func (s *BackupOffsiteDrill) Backup(backup string) (BackupView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	handle, ok := s.backupIndex.Lookup(backup)
	if !ok {
		return BackupView{}, false
	}
	return s.backupView(handle), true
}

func (s *BackupOffsiteDrill) Backups() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, s.backupIndex.Len())
	for _, row := range s.backups {
		ids = append(ids, row.id)
	}
	return sortedStrings(ids)
}

func (s *BackupOffsiteDrill) Replicate(backup string, lag uint64, checksum string) (ReplicationReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if backup == "" {
		s.rejectLocked()
		return ReplicationReceipt{}, ErrArgument
	}
	handle, exists := s.backupIndex.Lookup(backup)
	if !exists {
		s.rejectLocked()
		return ReplicationReceipt{}, ErrUnknownBackup
	}
	if lag == 0 {
		s.rejectLocked()
		return ReplicationReceipt{}, ErrArgument
	}
	if lag > s.cfg.MaxLag {
		s.rejectLocked()
		return ReplicationReceipt{}, ErrLagLimit
	}
	if checksum == "" {
		s.rejectLocked()
		return ReplicationReceipt{}, ErrArgument
	}

	row := &s.backups[handle]
	s.revision++
	revision := s.revision
	if row.copyGeneration == 0 {
		s.pendingBackups--
		s.offsiteCopies++
	}
	row.copyGeneration++
	row.lag = lag
	row.checksum = checksum
	row.revision = revision

	s.livePoints -= int(row.liveCheckpoints)
	s.coveredPoints -= int(row.coveredLive)
	row.liveCheckpoints = 0
	row.coveredLive = 0

	s.stats.Replications++
	s.stats.Backups = s.backupIndex.Len()
	s.stats.Points = s.livePoints
	s.stats.Scanned = 1
	s.stats.Revision = revision

	receipt := ReplicationReceipt{
		Backup:         backup,
		CopyGeneration: row.copyGeneration,
		Lag:            lag,
		Pending:        s.pendingBackups,
		Scanned:        1,
		Revision:       revision,
	}
	s.lastReplication = receipt
	return receipt, nil
}

func (s *BackupOffsiteDrill) PendingReplications() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	ids := make([]string, 0, s.pendingBackups)
	for _, row := range s.backups {
		if row.copyGeneration == 0 {
			ids = append(ids, row.id)
		}
	}
	sort.Strings(ids)
	return ids
}

func (s *BackupOffsiteDrill) Checkpoint(backup, checkpoint string) (CheckpointView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if backup == "" || checkpoint == "" {
		s.rejectLocked()
		return CheckpointView{}, ErrArgument
	}
	backupHandle, exists := s.backupIndex.Lookup(backup)
	if !exists {
		s.rejectLocked()
		return CheckpointView{}, ErrUnknownBackup
	}
	owner := &s.backups[backupHandle]
	if owner.copyGeneration == 0 {
		s.rejectLocked()
		return CheckpointView{}, ErrNotReplicated
	}
	if _, exists := s.checkpointIndex.Lookup(checkpoint); exists {
		s.rejectLocked()
		return CheckpointView{}, ErrDuplicatePoint
	}
	if s.checkpointIndex.Len() >= s.cfg.MaxCheckpoints {
		s.rejectLocked()
		return CheckpointView{}, ErrCheckpointLimit
	}

	s.revision++
	revision := s.revision
	cpHandle := uint32(len(s.checkpoints))
	s.checkpoints = append(s.checkpoints, checkpointRecord{
		id:             checkpoint,
		backup:         backupHandle,
		copyGeneration: owner.copyGeneration,
		revision:       revision,
		firstDrill:     invalidHandle,
		lastDrill:      invalidHandle,
		nextBackup:     invalidHandle,
	})
	s.checkpointIndex.Put(checkpoint, cpHandle)

	if owner.lastCheckpoint == invalidHandle {
		owner.firstCheckpoint = cpHandle
		owner.lastCheckpoint = cpHandle
	} else {
		s.checkpoints[owner.lastCheckpoint].nextBackup = cpHandle
		owner.lastCheckpoint = cpHandle
	}

	s.livePoints++
	owner.liveCheckpoints++

	s.stats.Checkpoints++
	s.stats.Backups = s.backupIndex.Len()
	s.stats.Points = s.livePoints
	s.stats.Scanned = 2
	s.stats.Revision = revision

	view := s.checkpointView(cpHandle)
	s.lastCheckpoint = view
	return view, nil
}

func (s *BackupOffsiteDrill) Checkpoints() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	ids := make([]string, 0, s.livePoints)
	for handle := range s.checkpoints {
		if s.isLiveCheckpoint(uint32(handle)) {
			ids = append(ids, s.checkpoints[handle].id)
		}
	}
	sort.Strings(ids)
	return ids
}

func (s *BackupOffsiteDrill) CheckpointAt(checkpoint string) (CheckpointView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	handle, ok := s.checkpointIndex.Lookup(checkpoint)
	if !ok || !s.isLiveCheckpoint(handle) {
		return CheckpointView{}, false
	}
	return s.checkpointView(handle), true
}

func (s *BackupOffsiteDrill) Recover(checkpoint string) (RestoreReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if checkpoint == "" {
		s.rejectLocked()
		return RestoreReport{}, ErrArgument
	}
	cpHandle, ok := s.checkpointIndex.Lookup(checkpoint)
	if !ok {
		s.rejectLocked()
		return RestoreReport{}, ErrUnknownCheckpoint
	}
	if !s.isLiveCheckpoint(cpHandle) {
		s.rejectLocked()
		return RestoreReport{}, ErrPointStale
	}
	cp := &s.checkpoints[cpHandle]
	owner := &s.backups[cp.backup]

	report := RestoreReport{
		Checkpoint:     checkpoint,
		Backup:         owner.id,
		CopyGeneration: cp.copyGeneration,
		Bytes:          owner.bytes,
		Scanned:        2,
		Revision:       s.revision,
	}
	s.stats.Recovers++
	s.stats.Scanned = 2
	s.stats.Revision = s.revision
	s.lastRecover = report
	return report, nil
}

func (s *BackupOffsiteDrill) Drill(checkpoint, outcome string) (DrillReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if checkpoint == "" {
		s.rejectLocked()
		return DrillReceipt{}, ErrArgument
	}
	if outcome != "pass" && outcome != "fail" {
		if outcome != "" {
			s.rejectLocked()
		}
		return DrillReceipt{}, ErrOutcome
	}
	cpHandle, ok := s.checkpointIndex.Lookup(checkpoint)
	if !ok {
		s.rejectLocked()
		return DrillReceipt{}, ErrUnknownCheckpoint
	}
	if !s.isLiveCheckpoint(cpHandle) {
		s.rejectLocked()
		return DrillReceipt{}, ErrPointStale
	}
	if s.drillRecords >= s.cfg.MaxDrills {
		s.rejectLocked()
		return DrillReceipt{}, ErrDrillLimit
	}

	cp := &s.checkpoints[cpHandle]
	owner := &s.backups[cp.backup]
	s.revision++
	revision := s.revision
	drillHandle := uint32(len(s.drills))
	s.drills = append(s.drills, drillRecord{
		checkpoint: cpHandle,
		revision:   revision,
		lag:        owner.lag,
		next:       invalidHandle,
		outcome:    outcomeByte(outcome),
	})
	if cp.firstDrill == invalidHandle {
		cp.firstDrill = drillHandle
		cp.lastDrill = drillHandle
	} else {
		s.drills[cp.lastDrill].next = drillHandle
		cp.lastDrill = drillHandle
	}
	cp.drillCount++
	s.drillRecords++
	if cp.drillCount == 1 {
		s.coveredPoints++
		owner.coveredLive++
	}

	s.stats.Drills++
	s.stats.Points = s.livePoints
	s.stats.Scanned = 2
	s.stats.Revision = revision

	receipt := DrillReceipt{
		Checkpoint: checkpoint,
		Outcome:    outcome,
		Drills:     int(cp.drillCount),
		Covered:    s.coveredPoints,
		Points:     s.livePoints,
		Scanned:    2,
		Revision:   revision,
	}
	s.lastDrill = receipt
	return receipt, nil
}

func (s *BackupOffsiteDrill) Drills() []DrillView {
	s.mu.Lock()
	defer s.mu.Unlock()

	views := make([]DrillView, 0, len(s.drills))
	for _, record := range s.drills {
		if record.checkpoint == invalidHandle || int(record.checkpoint) >= len(s.checkpoints) {
			continue
		}
		cp := &s.checkpoints[record.checkpoint]
		views = append(views, DrillView{
			Checkpoint: cp.id,
			Outcome:    outcomeString(record.outcome),
			Lag:        record.lag,
			Revision:   record.revision,
		})
	}
	return views
}

func (s *BackupOffsiteDrill) DrillsFor(checkpoint string) []DrillView {
	s.mu.Lock()
	defer s.mu.Unlock()

	handle, ok := s.checkpointIndex.Lookup(checkpoint)
	if !ok || !s.isLiveCheckpoint(handle) {
		return nil
	}
	return s.drillViews(handle)
}

func (s *BackupOffsiteDrill) OffsiteCopies() []OffsiteView {
	s.mu.Lock()
	defer s.mu.Unlock()

	ids := make([]string, 0, s.backupIndex.Len())
	for _, row := range s.backups {
		ids = append(ids, row.id)
	}
	sortedStrings(ids)
	copies := make([]OffsiteView, 0, s.offsiteCopies)
	for _, id := range ids {
		handle, _ := s.backupIndex.Lookup(id)
		row := &s.backups[handle]
		if row.copyGeneration == 0 {
			continue
		}
		copies = append(copies, OffsiteView{
			Backup:         row.id,
			CopyGeneration: row.copyGeneration,
			Lag:            row.lag,
			Checksum:       row.checksum,
		})
	}
	return copies
}

func (s *BackupOffsiteDrill) Lag() LagSummary {
	s.mu.Lock()
	defer s.mu.Unlock()

	summary := LagSummary{Pending: s.pendingBackups}
	for _, row := range s.backups {
		if row.copyGeneration == 0 {
			continue
		}
		summary.Copies++
		summary.TotalLag += row.lag
		if row.lag > summary.MaxLag {
			summary.MaxLag = row.lag
		}
	}
	return summary
}

func (s *BackupOffsiteDrill) Coverage() CoverageSummary {
	s.mu.Lock()
	defer s.mu.Unlock()

	return CoverageSummary{
		Points:  s.livePoints,
		Drills:  s.drillRecords,
		Covered: s.coveredPoints,
		Missing: s.livePoints - s.coveredPoints,
	}
}

func (s *BackupOffsiteDrill) Retire(backup string) (RetireReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if backup == "" {
		s.rejectLocked()
		return RetireReport{}, ErrArgument
	}
	backupHandle, exists := s.backupIndex.Lookup(backup)
	if !exists {
		s.rejectLocked()
		return RetireReport{}, ErrUnknownBackup
	}
	row := &s.backups[backupHandle]

	retiredCheckpoints := make([]uint32, 0)
	removedDrills := 0
	for cpHandle := row.firstCheckpoint; cpHandle != invalidHandle; cpHandle = s.checkpoints[cpHandle].nextBackup {
		if int(cpHandle) >= len(s.checkpoints) || s.checkpoints[cpHandle].backup != backupHandle {
			s.rejectLocked()
			return RetireReport{}, ErrInvariant
		}
		cp := &s.checkpoints[cpHandle]
		retiredCheckpoints = append(retiredCheckpoints, cpHandle)
		removedDrills += int(cp.drillCount)
	}

	removedCheckpoints := len(retiredCheckpoints)
	offsite := row.copyGeneration != 0
	s.livePoints -= int(row.liveCheckpoints)
	s.coveredPoints -= int(row.coveredLive)
	s.drillRecords -= removedDrills
	if row.copyGeneration == 0 {
		s.pendingBackups--
	} else {
		s.offsiteCopies--
	}

	s.revision++
	revision := s.revision
	report := RetireReport{
		Backup:      backup,
		Checkpoints: removedCheckpoints,
		Drills:      removedDrills,
		Offsite:     offsite,
		Scanned:     1,
		Revision:    revision,
	}

	s.compactAfterRetireLocked(backupHandle, retiredCheckpoints)

	s.stats.Retires++
	s.stats.Backups = s.backupIndex.Len()
	s.stats.Points = s.livePoints
	s.stats.Scanned = 1
	s.stats.Revision = revision
	return report, nil
}

// compactAfterRetireLocked removes the retired backup and its checkpoint and
// drill records in place, remaps moved handles, then rebuilds chains and the
// compact identifier indexes. Retirement is outside the latency p99 path.
func (s *BackupOffsiteDrill) compactAfterRetireLocked(retiredBackup uint32, retiredCPs []uint32) {
	retiredSet := make(map[uint32]struct{}, len(retiredCPs))
	for _, handle := range retiredCPs {
		retiredSet[handle] = struct{}{}
	}

	lastBackup := uint32(len(s.backups) - 1)
	if retiredBackup != lastBackup {
		movedBackup := s.backups[lastBackup]
		s.backups[retiredBackup] = movedBackup
		for cpHandle := movedBackup.firstCheckpoint; cpHandle != invalidHandle; cpHandle = s.checkpoints[cpHandle].nextBackup {
			if int(cpHandle) >= len(s.checkpoints) || s.checkpoints[cpHandle].backup != lastBackup {
				break
			}
			s.checkpoints[cpHandle].backup = retiredBackup
		}
	}
	s.backups = s.backups[:len(s.backups)-1]

	cpRemap := make([]uint32, len(s.checkpoints))
	for i := range cpRemap {
		cpRemap[i] = invalidHandle
	}
	checkpointWrite := 0
	for oldHandle, cp := range s.checkpoints {
		if _, retired := retiredSet[uint32(oldHandle)]; retired {
			continue
		}
		newHandle := uint32(checkpointWrite)
		cp.firstDrill = invalidHandle
		cp.lastDrill = invalidHandle
		cp.drillCount = 0
		cp.nextBackup = invalidHandle
		s.checkpoints[checkpointWrite] = cp
		cpRemap[oldHandle] = newHandle
		checkpointWrite++
	}
	s.checkpoints = s.checkpoints[:checkpointWrite]

	drillWrite := 0
	for _, record := range s.drills {
		if _, retired := retiredSet[record.checkpoint]; retired {
			continue
		}
		newCheckpoint := cpRemap[record.checkpoint]
		if newCheckpoint == invalidHandle {
			continue
		}
		record.checkpoint = newCheckpoint
		record.next = invalidHandle
		s.drills[drillWrite] = record
		drillWrite++
	}
	s.drills = s.drills[:drillWrite]

	for i := range s.backups {
		s.backups[i].firstCheckpoint = invalidHandle
		s.backups[i].lastCheckpoint = invalidHandle
	}
	for checkpointHandle := range s.checkpoints {
		cp := &s.checkpoints[checkpointHandle]
		owner := &s.backups[cp.backup]
		handle := uint32(checkpointHandle)
		if owner.lastCheckpoint == invalidHandle {
			owner.firstCheckpoint = handle
			owner.lastCheckpoint = handle
		} else {
			s.checkpoints[owner.lastCheckpoint].nextBackup = handle
			owner.lastCheckpoint = handle
		}
	}
	for drillHandle := range s.drills {
		record := &s.drills[drillHandle]
		cp := &s.checkpoints[record.checkpoint]
		handle := uint32(drillHandle)
		if cp.firstDrill == invalidHandle {
			cp.firstDrill = handle
			cp.lastDrill = handle
		} else {
			s.drills[cp.lastDrill].next = handle
			cp.lastDrill = handle
		}
		cp.drillCount++
	}

	s.backupIndex = buildStringIndex(len(s.backups), func(handle uint32) string {
		return s.backups[handle].id
	})
	s.checkpointIndex = buildStringIndex(len(s.checkpoints), func(handle uint32) string {
		return s.checkpoints[handle].id
	})
	s.recomputeAggregatesLocked()
}

func (s *BackupOffsiteDrill) Summary() Summary {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Summary{
		Backups:     s.backupIndex.Len(),
		Offsite:     s.offsiteCopies,
		Pending:     s.pendingBackups,
		Checkpoints: s.livePoints,
		Drills:      s.drillRecords,
		Revision:    s.revision,
	}
}

func (s *BackupOffsiteDrill) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats.Backups = s.backupIndex.Len()
	s.stats.Points = s.livePoints
	s.stats.Revision = s.revision
	return s.stats
}

func (s *BackupOffsiteDrill) LastReplication() ReplicationReceipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastReplication
}

func (s *BackupOffsiteDrill) LastCheckpoint() CheckpointView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastCheckpoint
}

func (s *BackupOffsiteDrill) LastRecover() RestoreReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastRecover
}

func (s *BackupOffsiteDrill) LastDrill() DrillReceipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastDrill
}
