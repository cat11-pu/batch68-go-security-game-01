package task

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math"
)

const (
	snapshotMagic   = "BODRILL2"
	snapshotVersion = uint16(2)
)

type snapshotEncoder struct {
	buf []byte
}

func (e *snapshotEncoder) u8(value byte) { e.buf = append(e.buf, value) }

func (e *snapshotEncoder) u64(value uint64) {
	var encoded [8]byte
	binary.LittleEndian.PutUint64(encoded[:], value)
	e.buf = append(e.buf, encoded[:]...)
}

func (e *snapshotEncoder) u32(value uint32) {
	var encoded [4]byte
	binary.LittleEndian.PutUint32(encoded[:], value)
	e.buf = append(e.buf, encoded[:]...)
}

func (e *snapshotEncoder) string(value string) {
	e.u32(uint32(len(value)))
	e.buf = append(e.buf, value...)
}

type snapshotDecoder struct {
	data []byte
	pos  int
}

func (d *snapshotDecoder) u8() (byte, error) {
	if d.pos+1 > len(d.data) {
		return 0, ErrSnapshot
	}
	value := d.data[d.pos]
	d.pos++
	return value, nil
}

func (d *snapshotDecoder) u64() (uint64, error) {
	if d.pos+8 > len(d.data) {
		return 0, ErrSnapshot
	}
	value := binary.LittleEndian.Uint64(d.data[d.pos:])
	d.pos += 8
	return value, nil
}

func (d *snapshotDecoder) u32() (uint32, error) {
	if d.pos+4 > len(d.data) {
		return 0, ErrSnapshot
	}
	value := binary.LittleEndian.Uint32(d.data[d.pos:])
	d.pos += 4
	return value, nil
}

func (d *snapshotDecoder) stringValue() (string, error) {
	length, err := d.u32()
	if err != nil {
		return "", err
	}
	if uint64(length) > uint64(len(d.data)-d.pos) {
		return "", ErrSnapshot
	}
	end := d.pos + int(length)
	if end < d.pos {
		return "", ErrSnapshot
	}
	value := string(d.data[d.pos:end])
	d.pos = end
	return value, nil
}

func decodeSnapshotConfig(d *snapshotDecoder) (Config, error) {
	rawMaxBackups, err := d.u64()
	if err != nil {
		return Config{}, err
	}
	rawMaxCheckpoints, err := d.u64()
	if err != nil {
		return Config{}, err
	}
	rawMaxDrills, err := d.u64()
	if err != nil {
		return Config{}, err
	}
	maxLag, err := d.u64()
	if err != nil {
		return Config{}, err
	}
	rawMaxScan, err := d.u64()
	if err != nil {
		return Config{}, err
	}
	if rawMaxBackups > math.MaxInt || rawMaxCheckpoints > math.MaxInt ||
		rawMaxDrills > math.MaxInt || rawMaxScan > math.MaxInt {
		return Config{}, fmt.Errorf("%w: config bound is outside int range", ErrSnapshot)
	}
	cfg := Config{
		MaxBackups:     int(rawMaxBackups),
		MaxCheckpoints: int(rawMaxCheckpoints),
		MaxDrills:      int(rawMaxDrills),
		MaxLag:         maxLag,
		MaxScan:        int(rawMaxScan),
	}
	if !validConfig(cfg) {
		return Config{}, fmt.Errorf("%w: invalid restored config", ErrSnapshot)
	}
	return cfg, nil
}

func decodeSnapshotStats(d *snapshotDecoder, revision uint64) (Stats, error) {
	stats := Stats{Revision: revision}
	fields := []*int64{
		&stats.Creates, &stats.Replications, &stats.Checkpoints, &stats.Recovers,
		&stats.Drills, &stats.Retires, &stats.Rejected, &stats.Restores,
	}
	for _, field := range fields {
		value, err := d.u64()
		if err != nil {
			return Stats{}, err
		}
		if value > math.MaxInt64 {
			return Stats{}, fmt.Errorf("%w: stats counter is outside int64 range", ErrSnapshot)
		}
		*field = int64(value)
	}
	scanned, err := d.u64()
	if err != nil {
		return Stats{}, err
	}
	if scanned > math.MaxInt {
		return Stats{}, fmt.Errorf("%w: scanned value is outside int range", ErrSnapshot)
	}
	stats.Scanned = int(scanned)
	return stats, nil
}

func (s *BackupOffsiteDrill) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	payload := make([]byte, 0, 4096)
	payload = append(payload, snapshotMagic...)
	var versionBytes [2]byte
	binary.LittleEndian.PutUint16(versionBytes[:], snapshotVersion)
	payload = append(payload, versionBytes[:]...)
	e := &snapshotEncoder{buf: payload}

	e.u64(uint64(s.cfg.MaxBackups))
	e.u64(uint64(s.cfg.MaxCheckpoints))
	e.u64(uint64(s.cfg.MaxDrills))
	e.u64(s.cfg.MaxLag)
	e.u64(uint64(s.cfg.MaxScan))
	e.u64(s.revision)

	e.u64(uint64(s.stats.Creates))
	e.u64(uint64(s.stats.Replications))
	e.u64(uint64(s.stats.Checkpoints))
	e.u64(uint64(s.stats.Recovers))
	e.u64(uint64(s.stats.Drills))
	e.u64(uint64(s.stats.Retires))
	e.u64(uint64(s.stats.Rejected))
	e.u64(uint64(s.stats.Restores))
	e.u64(uint64(s.stats.Scanned))

	backupIDs := make([]string, 0, s.backupIndex.Len())
	for _, row := range s.backups {
		backupIDs = append(backupIDs, row.id)
	}
	sortedStrings(backupIDs)
	e.u64(uint64(len(backupIDs)))
	for _, id := range backupIDs {
		handle, _ := s.backupIndex.Lookup(id)
		row := &s.backups[handle]
		e.string(row.id)
		e.u64(uint64(row.bytes))
		e.u64(row.copyGeneration)
		e.u64(row.lag)
		e.string(row.checksum)
		e.u64(row.revision)
	}

	checkpointIDs := make([]string, 0, s.checkpointIndex.Len())
	for _, cp := range s.checkpoints {
		checkpointIDs = append(checkpointIDs, cp.id)
	}
	sortedStrings(checkpointIDs)
	e.u64(uint64(len(checkpointIDs)))
	for _, id := range checkpointIDs {
		handle, _ := s.checkpointIndex.Lookup(id)
		cp := &s.checkpoints[handle]
		owner := &s.backups[cp.backup]
		e.string(cp.id)
		e.string(owner.id)
		e.u64(cp.copyGeneration)
		e.u64(cp.revision)
	}

	e.u64(uint64(len(s.drills)))
	for _, record := range s.drills {
		cp := &s.checkpoints[record.checkpoint]
		e.string(cp.id)
		e.u8(record.outcome)
		e.u64(record.revision)
		e.u64(record.lag)
	}

	checksum := crc32.ChecksumIEEE(e.buf)
	e.u32(checksum)
	return e.buf, nil
}

func decodeSnapshot(data []byte) (*BackupOffsiteDrill, error) {
	if len(data) < len(snapshotMagic)+2+4 || string(data[:len(snapshotMagic)]) != snapshotMagic {
		return nil, ErrSnapshot
	}
	version := binary.LittleEndian.Uint16(data[len(snapshotMagic) : len(snapshotMagic)+2])
	if version != snapshotVersion {
		return nil, fmt.Errorf("%w: unsupported version %d", ErrSnapshot, version)
	}
	checksumOffset := len(data) - 4
	storedChecksum := binary.LittleEndian.Uint32(data[checksumOffset:])
	if crc32.ChecksumIEEE(data[:checksumOffset]) != storedChecksum {
		return nil, fmt.Errorf("%w: checksum mismatch", ErrSnapshot)
	}

	d := &snapshotDecoder{data: data[len(snapshotMagic)+2 : checksumOffset]}
	cfg, err := decodeSnapshotConfig(d)
	if err != nil {
		return nil, err
	}
	revision, err := d.u64()
	if err != nil {
		return nil, err
	}
	stats, err := decodeSnapshotStats(d, revision)
	if err != nil {
		return nil, err
	}
	candidate := &BackupOffsiteDrill{
		cfg:             cfg,
		revision:        revision,
		stats:           stats,
		backupIndex:     newStringIndex(),
		checkpointIndex: newStringIndex(),
	}
	candidate.backupIndex.keyOf = func(handle uint32) string { return candidate.backups[handle].id }
	candidate.checkpointIndex.keyOf = func(handle uint32) string { return candidate.checkpoints[handle].id }

	backupCount, err := d.u64()
	if err != nil {
		return nil, err
	}
	if backupCount > uint64(cfg.MaxBackups) || backupCount > math.MaxUint32 {
		return nil, fmt.Errorf("%w: backup count exceeds restored bounds", ErrSnapshot)
	}
	candidate.backups = make([]backupRecord, 0, int(backupCount))
	for i := uint64(0); i < backupCount; i++ {
		id, err := d.stringValue()
		if err != nil {
			return nil, err
		}
		bytesValue, err := d.u64()
		if err != nil {
			return nil, err
		}
		copyGeneration, err := d.u64()
		if err != nil {
			return nil, err
		}
		lag, err := d.u64()
		if err != nil {
			return nil, err
		}
		checksum, err := d.stringValue()
		if err != nil {
			return nil, err
		}
		rowRevision, err := d.u64()
		if err != nil {
			return nil, err
		}
		if id == "" {
			return nil, fmt.Errorf("%w: empty backup identifier", ErrSnapshot)
		}
		if _, exists := candidate.backupIndex.Lookup(id); exists {
			return nil, fmt.Errorf("%w: duplicate backup %q", ErrSnapshot, id)
		}
		if bytesValue == 0 || bytesValue > math.MaxInt64 {
			return nil, fmt.Errorf("%w: invalid bytes for backup %q", ErrSnapshot, id)
		}
		handle := uint32(len(candidate.backups))
		candidate.backups = append(candidate.backups, backupRecord{
			id:              id,
			bytes:           int64(bytesValue),
			copyGeneration:  copyGeneration,
			lag:             lag,
			checksum:        checksum,
			revision:        rowRevision,
			firstCheckpoint: invalidHandle,
			lastCheckpoint:  invalidHandle,
		})
		candidate.backupIndex.Put(id, handle)
	}

	checkpointCount, err := d.u64()
	if err != nil {
		return nil, err
	}
	if checkpointCount > uint64(cfg.MaxCheckpoints) || checkpointCount > math.MaxUint32 {
		return nil, fmt.Errorf("%w: checkpoint count exceeds restored bounds", ErrSnapshot)
	}
	candidate.checkpoints = make([]checkpointRecord, 0, int(checkpointCount))
	for i := uint64(0); i < checkpointCount; i++ {
		id, err := d.stringValue()
		if err != nil {
			return nil, err
		}
		backupID, err := d.stringValue()
		if err != nil {
			return nil, err
		}
		copyGeneration, err := d.u64()
		if err != nil {
			return nil, err
		}
		rowRevision, err := d.u64()
		if err != nil {
			return nil, err
		}
		if id == "" {
			return nil, fmt.Errorf("%w: empty checkpoint identifier", ErrSnapshot)
		}
		if _, exists := candidate.checkpointIndex.Lookup(id); exists {
			return nil, fmt.Errorf("%w: duplicate checkpoint %q", ErrSnapshot, id)
		}
		backupHandle, exists := candidate.backupIndex.Lookup(backupID)
		if !exists {
			return nil, fmt.Errorf("%w: checkpoint %q references unknown backup %q", ErrSnapshot, id, backupID)
		}
		handle := uint32(len(candidate.checkpoints))
		candidate.checkpoints = append(candidate.checkpoints, checkpointRecord{
			id:             id,
			backup:         backupHandle,
			copyGeneration: copyGeneration,
			revision:       rowRevision,
			firstDrill:     invalidHandle,
			lastDrill:      invalidHandle,
			nextBackup:     invalidHandle,
		})
		candidate.checkpointIndex.Put(id, handle)
	}

	drillCount, err := d.u64()
	if err != nil {
		return nil, err
	}
	if drillCount > uint64(cfg.MaxDrills) || drillCount > math.MaxUint32 {
		return nil, fmt.Errorf("%w: drill count exceeds restored bounds", ErrSnapshot)
	}
	candidate.drills = make([]drillRecord, 0, int(drillCount))
	for i := uint64(0); i < drillCount; i++ {
		checkpointID, err := d.stringValue()
		if err != nil {
			return nil, err
		}
		outcome, err := d.u8()
		if err != nil {
			return nil, err
		}
		revision, err := d.u64()
		if err != nil {
			return nil, err
		}
		lag, err := d.u64()
		if err != nil {
			return nil, err
		}
		if outcome > outcomeFail {
			return nil, fmt.Errorf("%w: invalid drill outcome byte %d", ErrSnapshot, outcome)
		}
		checkpointHandle, exists := candidate.checkpointIndex.Lookup(checkpointID)
		if !exists {
			return nil, fmt.Errorf("%w: drill references unknown checkpoint %q", ErrSnapshot, checkpointID)
		}
		drillHandle := uint32(len(candidate.drills))
		candidate.drills = append(candidate.drills, drillRecord{
			checkpoint: checkpointHandle,
			revision:   revision,
			lag:        lag,
			next:       invalidHandle,
			outcome:    outcome,
		})
		cp := &candidate.checkpoints[checkpointHandle]
		if cp.firstDrill == invalidHandle {
			cp.firstDrill = drillHandle
			cp.lastDrill = drillHandle
		} else {
			candidate.drills[cp.lastDrill].next = drillHandle
			cp.lastDrill = drillHandle
		}
		cp.drillCount++
	}

	if d.pos != len(d.data) {
		return nil, fmt.Errorf("%w: trailing snapshot bytes", ErrSnapshot)
	}
	for handle := range candidate.checkpoints {
		cp := &candidate.checkpoints[handle]
		owner := &candidate.backups[cp.backup]
		if owner.lastCheckpoint == invalidHandle {
			owner.firstCheckpoint = uint32(handle)
			owner.lastCheckpoint = uint32(handle)
		} else {
			candidate.checkpoints[owner.lastCheckpoint].nextBackup = uint32(handle)
			owner.lastCheckpoint = uint32(handle)
		}
	}
	candidate.recomputeAggregatesLocked()
	if err := candidate.validateState(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSnapshot, err)
	}
	return candidate, nil
}

func (s *BackupOffsiteDrill) recomputeAggregatesLocked() {
	s.pendingBackups = 0
	s.offsiteCopies = 0
	s.livePoints = 0
	s.coveredPoints = 0
	s.drillRecords = len(s.drills)
	for i := range s.backups {
		s.backups[i].liveCheckpoints = 0
		s.backups[i].coveredLive = 0
	}
	for handle := range s.checkpoints {
		if !s.isLiveCheckpoint(uint32(handle)) {
			continue
		}
		cp := &s.checkpoints[handle]
		owner := &s.backups[cp.backup]
		s.livePoints++
		owner.liveCheckpoints++
		if cp.drillCount > 0 {
			s.coveredPoints++
			owner.coveredLive++
		}
	}
	for _, row := range s.backups {
		if row.copyGeneration == 0 {
			s.pendingBackups++
		} else {
			s.offsiteCopies++
		}
	}
	s.stats.Backups = s.backupIndex.Len()
	s.stats.Points = s.livePoints
	s.stats.Revision = s.revision
}

func (s *BackupOffsiteDrill) validateState() error {
	if !validConfig(s.cfg) || s.stats.Revision != s.revision {
		return ErrInvariant
	}
	if s.backupIndex.Len() > s.cfg.MaxBackups || s.checkpointIndex.Len() > s.cfg.MaxCheckpoints ||
		len(s.drills) > s.cfg.MaxDrills || uint64(len(s.backups)) > math.MaxUint32 ||
		uint64(len(s.checkpoints)) > math.MaxUint32 || uint64(len(s.drills)) > math.MaxUint32 {
		return ErrInvariant
	}
	if s.backupIndex.Len() != len(s.backups) || s.checkpointIndex.Len() != len(s.checkpoints) {
		return ErrInvariant
	}

	pendingBackups := 0
	offsiteCopies := 0
	for handle, row := range s.backups {
		if row.id == "" {
			return fmt.Errorf("backup dense row %d is empty", handle)
		}
		mapped, ok := s.backupIndex.Lookup(row.id)
		if !ok || mapped != uint32(handle) {
			return fmt.Errorf("backup index/row mismatch for %q", row.id)
		}
		if row.bytes <= 0 || row.revision == 0 || row.revision > s.revision {
			return fmt.Errorf("invalid backup row %q", row.id)
		}
		if (row.firstCheckpoint == invalidHandle) != (row.lastCheckpoint == invalidHandle) {
			return fmt.Errorf("backup %q has a partial checkpoint chain", row.id)
		}
		if row.copyGeneration == 0 {
			pendingBackups++
			if row.lag != 0 || row.checksum != "" {
				return fmt.Errorf("pending backup %q has copy metadata", row.id)
			}
		} else {
			offsiteCopies++
			if row.lag == 0 || row.lag > s.cfg.MaxLag || row.checksum == "" {
				return fmt.Errorf("invalid offsite copy for %q", row.id)
			}
		}
	}

	livePoints := 0
	coveredPoints := 0
	drillRecords := 0
	for handle, cp := range s.checkpoints {
		if cp.id == "" {
			return fmt.Errorf("checkpoint dense row %d is empty", handle)
		}
		mapped, ok := s.checkpointIndex.Lookup(cp.id)
		if !ok || mapped != uint32(handle) {
			return fmt.Errorf("checkpoint index/row mismatch for %q", cp.id)
		}
		if cp.backup == invalidHandle || int(cp.backup) >= len(s.backups) || s.backups[cp.backup].id == "" {
			return fmt.Errorf("checkpoint %q has an invalid owner", cp.id)
		}
		owner := &s.backups[cp.backup]
		if cp.copyGeneration == 0 || cp.copyGeneration > owner.copyGeneration ||
			cp.revision == 0 || cp.revision > s.revision {
			return fmt.Errorf("invalid generation/revision for checkpoint %q", cp.id)
		}
		if (cp.firstDrill == invalidHandle) != (cp.lastDrill == invalidHandle) ||
			(cp.drillCount == 0) != (cp.firstDrill == invalidHandle) {
			return fmt.Errorf("checkpoint %q drill chain metadata mismatch", cp.id)
		}

		var chainCount uint32
		var previous uint32 = invalidHandle
		for drillHandle := cp.firstDrill; drillHandle != invalidHandle; drillHandle = s.drills[drillHandle].next {
			if int(drillHandle) >= len(s.drills) {
				return fmt.Errorf("checkpoint %q references invalid drill handle", cp.id)
			}
			record := &s.drills[drillHandle]
			if record.checkpoint != uint32(handle) || record.outcome > outcomeFail ||
				record.revision == 0 || record.revision > s.revision || record.lag == 0 {
				return fmt.Errorf("invalid drill record for checkpoint %q", cp.id)
			}
			if previous != invalidHandle && s.drills[previous].next != drillHandle {
				return fmt.Errorf("checkpoint %q drill chain is broken", cp.id)
			}
			previous = drillHandle
			chainCount++
			if chainCount > cp.drillCount {
				return fmt.Errorf("checkpoint %q drill chain exceeds count", cp.id)
			}
		}
		if chainCount != cp.drillCount || cp.lastDrill != previous {
			return fmt.Errorf("checkpoint %q drill chain/count mismatch", cp.id)
		}

		drillRecords += int(cp.drillCount)
		if s.isLiveCheckpoint(uint32(handle)) {
			livePoints++
			if cp.drillCount > 0 {
				coveredPoints++
			}
		}
	}

	for handle, row := range s.backups {
		if row.id == "" {
			continue
		}
		var chainCount int
		var liveCount int
		var coveredCount int
		previous := invalidHandle
		for cpHandle := row.firstCheckpoint; cpHandle != invalidHandle; cpHandle = s.checkpoints[cpHandle].nextBackup {
			if int(cpHandle) >= len(s.checkpoints) {
				return fmt.Errorf("backup %q references invalid checkpoint handle", row.id)
			}
			cp := &s.checkpoints[cpHandle]
			if cp.backup != uint32(handle) {
				return fmt.Errorf("backup %q checkpoint chain has foreign owner", row.id)
			}
			if previous != invalidHandle && s.checkpoints[previous].nextBackup != cpHandle {
				return fmt.Errorf("backup %q checkpoint chain is broken", row.id)
			}
			previous = cpHandle
			chainCount++
			if s.isLiveCheckpoint(cpHandle) {
				liveCount++
				if cp.drillCount > 0 {
					coveredCount++
				}
			}
		}
		if row.lastCheckpoint != previous || int(row.liveCheckpoints) != liveCount ||
			int(row.coveredLive) != coveredCount {
			return fmt.Errorf("backup %q checkpoint chain or coverage aggregate mismatch", row.id)
		}
	}

	for drillHandle, record := range s.drills {
		if record.checkpoint == invalidHandle || int(record.checkpoint) >= len(s.checkpoints) {
			return fmt.Errorf("drill %d has invalid checkpoint", drillHandle)
		}
		if s.checkpoints[record.checkpoint].firstDrill == invalidHandle {
			return fmt.Errorf("drill %d is absent from its checkpoint chain", drillHandle)
		}
	}
	if pendingBackups != s.pendingBackups || offsiteCopies != s.offsiteCopies ||
		livePoints != s.livePoints || coveredPoints != s.coveredPoints || drillRecords != s.drillRecords ||
		s.stats.Backups != s.backupIndex.Len() || s.stats.Points != livePoints || s.stats.Revision != s.revision {
		return ErrInvariant
	}
	return nil
}

func (s *BackupOffsiteDrill) Validate() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.validateState()
}

func (s *BackupOffsiteDrill) Restore(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	candidate, err := decodeSnapshot(data)
	if err != nil {
		s.rejectLocked()
		return err
	}
	s.cfg = candidate.cfg
	s.revision = candidate.revision
	s.backupIndex = candidate.backupIndex
	s.checkpointIndex = candidate.checkpointIndex
	s.backups = candidate.backups
	s.checkpoints = candidate.checkpoints
	s.drills = candidate.drills
	s.stats = candidate.stats
	s.pendingBackups = candidate.pendingBackups
	s.offsiteCopies = candidate.offsiteCopies
	s.livePoints = candidate.livePoints
	s.coveredPoints = candidate.coveredPoints
	s.drillRecords = candidate.drillRecords
	s.lastReplication = ReplicationReceipt{}
	s.lastCheckpoint = CheckpointView{}
	s.lastRecover = RestoreReport{}
	s.lastDrill = DrillReceipt{}
	s.backupIndex.keyOf = func(handle uint32) string { return s.backups[handle].id }
	s.checkpointIndex.keyOf = func(handle uint32) string { return s.checkpoints[handle].id }
	s.stats.Restores++
	return nil
}
