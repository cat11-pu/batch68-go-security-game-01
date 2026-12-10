package task

import (
	"container/heap"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
)

const (
	snapshotMagic   = "gsb/batch68-go-game-spawn-cooldown-index/snapshot"
	snapshotVersion = 1
)

type snapshotEnvelope struct {
	Magic    string          `json:"magic"`
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

type snapshotSpawn struct {
	SpawnID  string `json:"spawn_id"`
	Zone     string `json:"zone"`
	Sequence uint64 `json:"sequence"`
	ReadyAt  uint64 `json:"ready_at"`
	Ready    bool   `json:"ready"`
	Claims   uint64 `json:"claims"`
}

type snapshotData struct {
	Config     Config              `json:"config"`
	Clock      uint64              `json:"clock"`
	Generation uint64              `json:"generation"`
	Sequence   uint64              `json:"sequence"`
	ClaimOrder uint64              `json:"claim_order"`
	Live       []snapshotSpawn     `json:"live"`
	Retired    []snapshotSpawn     `json:"retired"`
	ReadyZones map[string][]string `json:"ready_zones"`
	DueBuckets map[uint64][]string `json:"due_buckets"`
	Claims     []ClaimRecord       `json:"claims"`
	Stats      Stats               `json:"stats"`
}

type restoredState struct {
	cfg        Config
	clock      uint64
	generation uint64
	sequence   uint64
	claimOrder uint64
	records    map[string]*spawnRecord
	readyZones map[string]*readyQueue
	zoneLive   map[string]int
	dueBuckets map[uint64][]*spawnRecord
	dueKeys    dueKeyHeap
	claims     []ClaimRecord
	retired    []*spawnRecord
	readyCount int
	stats      Stats
}

// Snapshot returns a self-contained, checksummed image of the index.
func (s *SpawnCooldownIndex) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	liveRecords := make([]*spawnRecord, 0, len(s.records))
	for _, record := range s.records {
		liveRecords = append(liveRecords, record)
	}
	sort.Slice(liveRecords, func(i, j int) bool {
		return liveRecords[i].sequence < liveRecords[j].sequence
	})

	live := make([]snapshotSpawn, 0, len(liveRecords))
	for _, record := range liveRecords {
		live = append(live, snapshotSpawn{
			SpawnID:  record.id,
			Zone:     record.zone,
			Sequence: record.sequence,
			ReadyAt:  record.readyAt,
			Ready:    record.ready,
			Claims:   record.claims,
		})
	}

	retired := make([]snapshotSpawn, 0, len(s.retired))
	for _, record := range s.retired {
		if record == nil {
			continue
		}
		retired = append(retired, snapshotSpawn{
			SpawnID:  record.id,
			Zone:     record.zone,
			Sequence: record.sequence,
			ReadyAt:  record.readyAt,
			Ready:    record.ready,
			Claims:   record.claims,
		})
	}

	readyZones := make(map[string][]string, len(s.readyZones))
	for zone, queue := range s.readyZones {
		ids := make([]string, 0, queue.size)
		for record := queue.head; record != nil; record = record.next {
			ids = append(ids, record.id)
		}
		readyZones[zone] = ids
	}

	dueBuckets := make(map[uint64][]string, len(s.dueBuckets))
	for key, bucket := range s.dueBuckets {
		ids := make([]string, 0, len(bucket))
		for _, record := range bucket {
			ids = append(ids, record.id)
		}
		dueBuckets[key] = ids
	}

	stats := s.stats
	stats.Clock = s.clock
	stats.Generation = s.generation
	stats.Tracked = len(s.records)
	stats.Ready = s.readyCount
	stats.Cooling = stats.Tracked - stats.Ready

	payload := snapshotData{
		Config:     s.cfg,
		Clock:      s.clock,
		Generation: s.generation,
		Sequence:   s.sequence,
		ClaimOrder: s.claimOrder,
		Live:       live,
		Retired:    retired,
		ReadyZones: readyZones,
		DueBuckets: dueBuckets,
		Claims:     s.orderedClaimsLocked(),
		Stats:      stats,
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	checksum := sha256.Sum256(payloadBytes)
	envelope := snapshotEnvelope{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(checksum[:]),
		Payload:  payloadBytes,
	}
	return json.Marshal(envelope)
}

// Restore validates an image completely and then replaces the current state.
func (s *SpawnCooldownIndex) Restore(data []byte) error {
	state, err := decodeSpawnSnapshot(data)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.replaceRestoredStateLocked(state)
	s.stats.Restores++
	return nil
}

// Verify checks the ledger, ready queues, due buckets and counters.
func (s *SpawnCooldownIndex) Verify() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	readyMembership := make(map[*spawnRecord]int)
	for zone, queue := range s.readyZones {
		if queue == nil || queue.head == nil || queue.tail == nil || queue.size <= 0 {
			return fmt.Errorf("%w: empty ready queue for %q", ErrInconsistent, zone)
		}

		var previous *spawnRecord
		count := 0
		for record := queue.head; record != nil; record = record.next {
			count++
			if record.zone != zone || !record.ready {
				return fmt.Errorf("%w: ready record has wrong zone/state", ErrInconsistent)
			}
			if record.prev != previous {
				return fmt.Errorf("%w: broken ready previous link", ErrInconsistent)
			}
			if previous != nil && previous.next != record {
				return fmt.Errorf("%w: broken ready next link", ErrInconsistent)
			}
			readyMembership[record]++
			previous = record
		}
		if count != queue.size || queue.tail != previous {
			return fmt.Errorf("%w: ready queue length/tail mismatch", ErrInconsistent)
		}
		if queue.head.prev != nil || queue.tail.next != nil {
			return fmt.Errorf("%w: ready queue boundary link", ErrInconsistent)
		}
	}

	dueMembership := make(map[*spawnRecord]int)
	for key, bucket := range s.dueBuckets {
		if len(bucket) == 0 {
			return fmt.Errorf("%w: empty due bucket", ErrInconsistent)
		}
		for _, record := range bucket {
			if record == nil || record.ready || record.readyAt != key {
				return fmt.Errorf("%w: due record has wrong state/key", ErrInconsistent)
			}
			dueMembership[record]++
		}
	}

	livePointers := make(map[*spawnRecord]struct{}, len(s.records))
	readyTotal := 0
	for spawnID, record := range s.records {
		if record.id != spawnID {
			return fmt.Errorf("%w: map key does not match record id", ErrInconsistent)
		}
		livePointers[record] = struct{}{}
		if record.ready {
			readyTotal++
			if readyMembership[record] != 1 || dueMembership[record] != 0 {
				return fmt.Errorf("%w: ready membership mismatch", ErrInconsistent)
			}
		} else {
			if readyMembership[record] != 0 || dueMembership[record] != 1 {
				return fmt.Errorf("%w: cooling membership mismatch", ErrInconsistent)
			}
		}
	}
	if readyTotal != s.readyCount {
		return fmt.Errorf("%w: ready gauge mismatch", ErrInconsistent)
	}
	for record, count := range readyMembership {
		if count != 1 {
			return fmt.Errorf("%w: duplicate ready membership", ErrInconsistent)
		}
		if _, live := livePointers[record]; !live {
			return fmt.Errorf("%w: ready index points outside ledger", ErrInconsistent)
		}
	}
	for record, count := range dueMembership {
		if count != 1 {
			return fmt.Errorf("%w: duplicate due membership", ErrInconsistent)
		}
		if _, live := livePointers[record]; !live {
			return fmt.Errorf("%w: due index points outside ledger", ErrInconsistent)
		}
	}

	zoneCounts := make(map[string]int)
	for _, record := range s.records {
		zoneCounts[record.zone]++
	}
	if len(zoneCounts) != len(s.zoneLive) {
		return fmt.Errorf("%w: zone account map mismatch", ErrInconsistent)
	}
	for zone, count := range zoneCounts {
		if s.zoneLive[zone] != count {
			return fmt.Errorf("%w: zone count for %q", ErrInconsistent, zone)
		}
	}

	for _, shell := range s.retired {
		if shell == nil {
			return fmt.Errorf("%w: nil retired shell", ErrInconsistent)
		}
		if _, live := livePointers[shell]; live {
			return fmt.Errorf("%w: retired shell still in ledger", ErrInconsistent)
		}
	}
	if s.stats.Registrations != s.sequence {
		return fmt.Errorf("%w: registration counter/sequence mismatch", ErrInconsistent)
	}
	if s.stats.Claims != s.claimOrder {
		return fmt.Errorf("%w: claim counter/order mismatch", ErrInconsistent)
	}
	if s.claimSize > s.cfg.MaxTracked {
		return fmt.Errorf("%w: claim history exceeds bound", ErrInconsistent)
	}
	return nil
}

func decodeSpawnSnapshot(data []byte) (*restoredState, error) {
	badSnapshot := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s", ErrBadSnapshot, fmt.Sprintf(format, args...))
	}

	if len(data) == 0 {
		return nil, badSnapshot("empty image")
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, badSnapshot("envelope: %v", err)
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion {
		return nil, badSnapshot("unknown magic or version")
	}

	checksum := sha256.Sum256(envelope.Payload)
	if envelope.Checksum != hex.EncodeToString(checksum[:]) {
		return nil, badSnapshot("checksum mismatch")
	}

	var snapshot snapshotData
	if err := json.Unmarshal(envelope.Payload, &snapshot); err != nil {
		return nil, badSnapshot("payload: %v", err)
	}
	if err := validateSpawnConfig(snapshot.Config); err != nil {
		return nil, badSnapshot("configuration")
	}
	if snapshot.Generation == 0 {
		return nil, badSnapshot("generation")
	}
	if snapshot.Stats.Registrations != snapshot.Sequence || snapshot.Stats.Claims != snapshot.ClaimOrder {
		return nil, badSnapshot("sequence/counter accounting")
	}
	if len(snapshot.Claims) > snapshot.Config.MaxTracked {
		return nil, badSnapshot("claim history bound")
	}

	seenSequences := make(map[uint64]struct{})
	shellFromSnapshot := func(item snapshotSpawn) (*spawnRecord, error) {
		if !validSpawnToken(item.SpawnID, MaxSpawnIDLength) ||
			!validSpawnToken(item.Zone, MaxZoneLength) {
			return nil, badSnapshot("invalid shell identifier")
		}
		if item.Sequence == 0 {
			return nil, badSnapshot("zero sequence")
		}
		if _, exists := seenSequences[item.Sequence]; exists {
			return nil, badSnapshot("duplicate sequence")
		}
		seenSequences[item.Sequence] = struct{}{}
		return &spawnRecord{
			id:       item.SpawnID,
			zone:     item.Zone,
			sequence: item.Sequence,
			readyAt:  item.ReadyAt,
			claims:   item.Claims,
			ready:    item.Ready,
		}, nil
	}

	records := make(map[string]*spawnRecord, len(snapshot.Live))
	for _, item := range snapshot.Live {
		record, err := shellFromSnapshot(item)
		if err != nil {
			return nil, err
		}
		if _, exists := records[record.id]; exists {
			return nil, badSnapshot("duplicate live spawn id")
		}
		records[record.id] = record
	}

	retired := make([]*spawnRecord, 0, len(snapshot.Retired))
	for _, item := range snapshot.Retired {
		record, err := shellFromSnapshot(item)
		if err != nil {
			return nil, err
		}
		retired = append(retired, record)
	}

	zoneLive := make(map[string]int)
	for _, record := range records {
		zoneLive[record.zone]++
	}

	readyZones := make(map[string]*readyQueue)
	seenReady := make(map[string]struct{})
	readyCount := 0
	for zone, ids := range snapshot.ReadyZones {
		if !validSpawnToken(zone, MaxZoneLength) || len(ids) == 0 {
			return nil, badSnapshot("invalid or empty ready zone list")
		}
		queue := &readyQueue{}
		readyZones[zone] = queue
		for _, spawnID := range ids {
			record := records[spawnID]
			if record == nil || record.zone != zone || !record.ready {
				return nil, badSnapshot("ready list points to a non-ready record")
			}
			if _, exists := seenReady[spawnID]; exists {
				return nil, badSnapshot("spawn appears in multiple ready lists")
			}
			seenReady[spawnID] = struct{}{}

			record.prev = queue.tail
			record.next = nil
			if queue.tail != nil {
				queue.tail.next = record
			} else {
				queue.head = record
			}
			queue.tail = record
			queue.size++
			readyCount++
		}
	}

	dueBuckets := make(map[uint64][]*spawnRecord)
	seenDue := make(map[string]struct{})
	for key, ids := range snapshot.DueBuckets {
		if len(ids) == 0 {
			return nil, badSnapshot("empty due bucket")
		}
		bucket := make([]*spawnRecord, 0, len(ids))
		for _, spawnID := range ids {
			record := records[spawnID]
			if record == nil || record.ready || record.readyAt != key {
				return nil, badSnapshot("due bucket points to wrong record")
			}
			if _, exists := seenDue[spawnID]; exists {
				return nil, badSnapshot("spawn appears in multiple due buckets")
			}
			seenDue[spawnID] = struct{}{}
			bucket = append(bucket, record)
		}
		dueBuckets[key] = bucket
	}

	for spawnID, record := range records {
		_, readyListed := seenReady[spawnID]
		_, dueListed := seenDue[spawnID]
		if record.ready && (!readyListed || dueListed) {
			return nil, badSnapshot("ready ledger/index disagreement")
		}
		if !record.ready && (!dueListed || readyListed) {
			return nil, badSnapshot("cooling ledger/index disagreement")
		}
	}

	claims := make([]ClaimRecord, len(snapshot.Claims))
	copy(claims, snapshot.Claims)
	seenOrders := make(map[uint64]struct{})
	for _, record := range claims {
		if !validSpawnToken(record.SpawnID, MaxSpawnIDLength) ||
			!validSpawnToken(record.Zone, MaxZoneLength) || record.Order == 0 {
			return nil, badSnapshot("invalid claim history record")
		}
		if _, exists := seenOrders[record.Order]; exists {
			return nil, badSnapshot("duplicate claim order")
		}
		seenOrders[record.Order] = struct{}{}
	}

	dueKeys := make(dueKeyHeap, 0, len(dueBuckets))
	for key := range dueBuckets {
		dueKeys = append(dueKeys, key)
	}
	heap.Init(&dueKeys)

	stats := snapshot.Stats
	stats.Clock = snapshot.Clock
	stats.Generation = snapshot.Generation
	stats.Tracked = len(records)
	stats.Ready = readyCount
	stats.Cooling = len(records) - readyCount

	return &restoredState{
		cfg:        snapshot.Config,
		clock:      snapshot.Clock,
		generation: snapshot.Generation,
		sequence:   snapshot.Sequence,
		claimOrder: snapshot.ClaimOrder,
		records:    records,
		readyZones: readyZones,
		zoneLive:   zoneLive,
		dueBuckets: dueBuckets,
		dueKeys:    dueKeys,
		claims:     claims,
		retired:    retired,
		readyCount: readyCount,
		stats:      stats,
	}, nil
}

func (s *SpawnCooldownIndex) replaceRestoredStateLocked(state *restoredState) {
	s.cfg = state.cfg
	s.clock = state.clock
	s.generation = state.generation
	s.sequence = state.sequence
	s.claimOrder = state.claimOrder
	s.records = state.records
	s.readyZones = state.readyZones
	s.zoneLive = state.zoneLive
	s.dueBuckets = state.dueBuckets
	s.dueKeys = state.dueKeys
	s.claims = state.claims
	s.claimHead = 0
	s.claimSize = len(state.claims)
	s.retired = state.retired
	s.readyCount = state.readyCount
	s.stats = state.stats
}
