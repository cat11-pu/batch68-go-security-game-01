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
	snapshotMagic   = "gsb/batch68-go-game-pet-skill-cooldown/snapshot"
	snapshotVersion = 1
)

type snapshotEnvelope struct {
	Magic    string          `json:"magic"`
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

type snapshotSlot struct {
	PetID    string `json:"pet_id"`
	SkillID  string `json:"skill_id"`
	OwnerID  string `json:"owner_id"`
	Sequence uint64 `json:"sequence"`
	ReadyAt  uint64 `json:"ready_at"`
	Ready    bool   `json:"ready"`
	Casts    uint64 `json:"casts"`
}

type slotRef struct {
	PetID   string `json:"pet_id"`
	SkillID string `json:"skill_id"`
}

type snapshotData struct {
	Config      Config               `json:"config"`
	Clock       uint64               `json:"clock"`
	Generation  uint64               `json:"generation"`
	Sequence    uint64               `json:"sequence"`
	CastOrder   uint64               `json:"cast_order"`
	Live        []snapshotSlot       `json:"live"`
	Retired     []snapshotSlot       `json:"retired"`
	ReadyOwners map[string][]slotRef `json:"ready_owners"`
	DueBuckets  map[uint64][]slotRef `json:"due_buckets"`
	Casts       []CastRecord         `json:"casts"`
	Stats       Stats                `json:"stats"`
}

type restoredState struct {
	cfg         Config
	clock       uint64
	generation  uint64
	sequence    uint64
	castOrder   uint64
	records     map[slotKey]*slotRecord
	owners      map[string]*ownerAccount
	readyOwners map[string]*readyQueue
	dueBuckets  map[uint64][]*slotRecord
	dueKeys     dueKeyHeap
	casts       []CastRecord
	retired     []*slotRecord
	readyCount  int
	stats       Stats
}

func (b *PetSkillCooldownBoard) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	liveRecords := make([]*slotRecord, 0, len(b.records))
	for _, record := range b.records {
		liveRecords = append(liveRecords, record)
	}
	sort.Slice(liveRecords, func(i, j int) bool {
		return liveRecords[i].sequence < liveRecords[j].sequence
	})

	live := make([]snapshotSlot, 0, len(liveRecords))
	for _, record := range liveRecords {
		live = append(live, snapshotSlot{
			PetID:    record.petID,
			SkillID:  record.skillID,
			OwnerID:  record.ownerID,
			Sequence: record.sequence,
			ReadyAt:  record.readyAt,
			Ready:    record.ready,
			Casts:    record.casts,
		})
	}

	retired := make([]snapshotSlot, 0, len(b.retired))
	for _, record := range b.retired {
		if record == nil {
			continue
		}
		retired = append(retired, snapshotSlot{
			PetID:    record.petID,
			SkillID:  record.skillID,
			OwnerID:  record.ownerID,
			Sequence: record.sequence,
			ReadyAt:  record.readyAt,
			Ready:    record.ready,
			Casts:    record.casts,
		})
	}

	readyOwners := make(map[string][]slotRef, len(b.readyOwners))
	for ownerID, queue := range b.readyOwners {
		refs := make([]slotRef, 0, queue.size)
		for record := queue.head; record != nil; record = record.next {
			refs = append(refs, slotRef{PetID: record.petID, SkillID: record.skillID})
		}
		readyOwners[ownerID] = refs
	}

	dueBuckets := make(map[uint64][]slotRef, len(b.dueBuckets))
	for key, bucket := range b.dueBuckets {
		refs := make([]slotRef, 0, len(bucket))
		for _, record := range bucket {
			refs = append(refs, slotRef{PetID: record.petID, SkillID: record.skillID})
		}
		dueBuckets[key] = refs
	}

	stats := b.stats
	stats.Clock = b.clock
	stats.Generation = b.generation
	stats.Tracked = len(b.records)
	stats.Ready = b.readyCount
	stats.Cooling = stats.Tracked - b.readyCount

	payload := snapshotData{
		Config:      b.cfg,
		Clock:       b.clock,
		Generation:  b.generation,
		Sequence:    b.sequence,
		CastOrder:   b.castOrder,
		Live:        live,
		Retired:     retired,
		ReadyOwners: readyOwners,
		DueBuckets:  dueBuckets,
		Casts:       b.orderedCastsLocked(),
		Stats:       stats,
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

func (b *PetSkillCooldownBoard) Restore(data []byte) error {
	state, err := decodePetSnapshot(data)
	if err != nil {
		return err
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.replaceRestoredStateLocked(state)
	b.stats.Restores++
	return nil
}

func (b *PetSkillCooldownBoard) Verify() error {
	b.mu.Lock()
	defer b.mu.Unlock()

	readyMembership := make(map[*slotRecord]int)
	readyByOwner := make(map[string]int)
	for ownerID, queue := range b.readyOwners {
		if queue == nil || queue.head == nil || queue.tail == nil || queue.size <= 0 {
			return fmt.Errorf("%w: empty ready queue for %q", ErrInconsistent, ownerID)
		}

		var previous *slotRecord
		count := 0
		for record := queue.head; record != nil; record = record.next {
			count++
			if record.ownerID != ownerID || !record.ready {
				return fmt.Errorf("%w: ready record has wrong owner/state", ErrInconsistent)
			}
			if record.prev != previous {
				return fmt.Errorf("%w: broken ready previous link", ErrInconsistent)
			}
			if previous != nil && previous.next != record {
				return fmt.Errorf("%w: broken ready next link", ErrInconsistent)
			}
			if previous != nil && readyOrderLess(record, previous) {
				return fmt.Errorf("%w: ready order is not activation order", ErrInconsistent)
			}
			readyMembership[record]++
			readyByOwner[ownerID]++
			previous = record
		}
		if count != queue.size || queue.tail != previous {
			return fmt.Errorf("%w: ready queue length/tail mismatch", ErrInconsistent)
		}
		if queue.head.prev != nil || queue.tail.next != nil {
			return fmt.Errorf("%w: ready queue boundary link", ErrInconsistent)
		}
	}

	dueMembership := make(map[*slotRecord]int)
	for key, bucket := range b.dueBuckets {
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

	livePointers := make(map[*slotRecord]struct{}, len(b.records))
	readyTotal := 0
	ownerCounts := make(map[string]int)
	ownerCasts := make(map[string]uint64)
	for key, record := range b.records {
		if record == nil || record.petID != key.petID || record.skillID != key.skillID {
			return fmt.Errorf("%w: map key does not match record", ErrInconsistent)
		}
		livePointers[record] = struct{}{}
		ownerCounts[record.ownerID]++
		ownerCasts[record.ownerID] += record.casts
		if record.ready {
			readyTotal++
			if readyMembership[record] != 1 || dueMembership[record] != 0 {
				return fmt.Errorf("%w: ready membership mismatch", ErrInconsistent)
			}
		} else if readyMembership[record] != 0 || dueMembership[record] != 1 {
			return fmt.Errorf("%w: cooling membership mismatch", ErrInconsistent)
		}
	}
	if readyTotal != b.readyCount {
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

	if len(b.owners) != len(ownerCounts) {
		return fmt.Errorf("%w: owner account map mismatch", ErrInconsistent)
	}
	for ownerID, count := range ownerCounts {
		account := b.owners[ownerID]
		if account == nil || account.live != count || account.casts != ownerCasts[ownerID] {
			return fmt.Errorf("%w: owner account for %q", ErrInconsistent, ownerID)
		}
		if readyByOwner[ownerID] != readyQueueSize(b.readyOwners, ownerID) {
			return fmt.Errorf("%w: owner ready count for %q", ErrInconsistent, ownerID)
		}
	}
	for ownerID, account := range b.owners {
		if account == nil || account.live <= 0 {
			return fmt.Errorf("%w: invalid owner account %q", ErrInconsistent, ownerID)
		}
	}

	for _, shell := range b.retired {
		if shell == nil {
			return fmt.Errorf("%w: nil retired shell", ErrInconsistent)
		}
		if _, live := livePointers[shell]; live {
			return fmt.Errorf("%w: retired shell still in ledger", ErrInconsistent)
		}
	}
	if b.stats.Registrations != b.sequence {
		return fmt.Errorf("%w: registration counter/sequence mismatch", ErrInconsistent)
	}
	if b.stats.Casts != b.castOrder {
		return fmt.Errorf("%w: cast counter/order mismatch", ErrInconsistent)
	}
	if b.castSize > b.cfg.MaxTracked || len(b.casts) < b.castSize {
		return fmt.Errorf("%w: cast history bounds", ErrInconsistent)
	}

	orderedCasts := b.orderedCastsLocked()
	previousOrder := uint64(0)
	for _, record := range orderedCasts {
		if record.Order <= previousOrder {
			return fmt.Errorf("%w: cast history order mismatch", ErrInconsistent)
		}
		previousOrder = record.Order
	}
	if b.castSize > 0 && orderedCasts[len(orderedCasts)-1].Order != b.castOrder {
		return fmt.Errorf("%w: cast history tail does not follow cast order", ErrInconsistent)
	}
	return nil
}

func readyQueueSize(queues map[string]*readyQueue, ownerID string) int {
	queue := queues[ownerID]
	if queue == nil {
		return 0
	}
	return queue.size
}

func readyOrderLess(left, right *slotRecord) bool {
	if left.readyAt != right.readyAt {
		return left.readyAt < right.readyAt
	}
	return left.sequence < right.sequence
}

func decodePetSnapshot(data []byte) (*restoredState, error) {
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
	if err := validatePetConfig(snapshot.Config); err != nil {
		return nil, badSnapshot("configuration")
	}
	if snapshot.Generation == 0 {
		return nil, badSnapshot("generation")
	}
	if snapshot.Stats.Registrations != snapshot.Sequence || snapshot.Stats.Casts != snapshot.CastOrder {
		return nil, badSnapshot("sequence/counter accounting")
	}
	if len(snapshot.Casts) > snapshot.Config.MaxTracked {
		return nil, badSnapshot("cast history bound")
	}

	seenSequences := make(map[uint64]struct{})
	slotFromSnapshot := func(item snapshotSlot) (*slotRecord, error) {
		if !validIdentifier(item.PetID, MaxPetIDLength) ||
			!validIdentifier(item.SkillID, MaxSkillIDLength) ||
			!validIdentifier(item.OwnerID, MaxOwnerIDLength) {
			return nil, badSnapshot("invalid slot identifier")
		}
		if item.Sequence == 0 {
			return nil, badSnapshot("zero sequence")
		}
		if _, exists := seenSequences[item.Sequence]; exists {
			return nil, badSnapshot("duplicate sequence")
		}
		seenSequences[item.Sequence] = struct{}{}
		return &slotRecord{
			petID:    item.PetID,
			skillID:  item.SkillID,
			ownerID:  item.OwnerID,
			sequence: item.Sequence,
			readyAt:  item.ReadyAt,
			ready:    item.Ready,
			casts:    item.Casts,
		}, nil
	}

	records := make(map[slotKey]*slotRecord, len(snapshot.Live))
	for _, item := range snapshot.Live {
		record, err := slotFromSnapshot(item)
		if err != nil {
			return nil, err
		}
		key := slotKey{petID: record.petID, skillID: record.skillID}
		if _, exists := records[key]; exists {
			return nil, badSnapshot("duplicate live slot")
		}
		records[key] = record
	}

	retired := make([]*slotRecord, 0, len(snapshot.Retired))
	for _, item := range snapshot.Retired {
		record, err := slotFromSnapshot(item)
		if err != nil {
			return nil, err
		}
		retired = append(retired, record)
	}

	owners := make(map[string]*ownerAccount)
	for _, record := range records {
		account := owners[record.ownerID]
		if account == nil {
			account = &ownerAccount{}
			owners[record.ownerID] = account
		}
		account.live++
		account.casts += record.casts
	}

	readyOwners := make(map[string]*readyQueue)
	seenReady := make(map[slotKey]struct{})
	readyCount := 0
	for ownerID, refs := range snapshot.ReadyOwners {
		if !validIdentifier(ownerID, MaxOwnerIDLength) || len(refs) == 0 {
			return nil, badSnapshot("invalid or empty ready owner list")
		}
		queue := &readyQueue{}
		readyOwners[ownerID] = queue
		var previous *slotRecord
		for _, ref := range refs {
			if !validIdentifier(ref.PetID, MaxPetIDLength) ||
				!validIdentifier(ref.SkillID, MaxSkillIDLength) {
				return nil, badSnapshot("invalid ready reference")
			}
			key := slotKey{petID: ref.PetID, skillID: ref.SkillID}
			record := records[key]
			if record == nil || record.ownerID != ownerID || !record.ready {
				return nil, badSnapshot("ready list points to a non-ready record")
			}
			if _, exists := seenReady[key]; exists {
				return nil, badSnapshot("slot appears in multiple ready lists")
			}
			seenReady[key] = struct{}{}
			if previous != nil && readyOrderLess(record, previous) {
				return nil, badSnapshot("ready list order")
			}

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
			previous = record
		}
	}

	dueBuckets := make(map[uint64][]*slotRecord)
	seenDue := make(map[slotKey]struct{})
	for key, refs := range snapshot.DueBuckets {
		if len(refs) == 0 {
			return nil, badSnapshot("empty due bucket")
		}
		bucket := make([]*slotRecord, 0, len(refs))
		for _, ref := range refs {
			if !validIdentifier(ref.PetID, MaxPetIDLength) ||
				!validIdentifier(ref.SkillID, MaxSkillIDLength) {
				return nil, badSnapshot("invalid due reference")
			}
			slot := slotKey{petID: ref.PetID, skillID: ref.SkillID}
			record := records[slot]
			if record == nil || record.ready || record.readyAt != key {
				return nil, badSnapshot("due bucket points to wrong record")
			}
			if _, exists := seenDue[slot]; exists {
				return nil, badSnapshot("slot appears in multiple due buckets")
			}
			seenDue[slot] = struct{}{}
			bucket = append(bucket, record)
		}
		dueBuckets[key] = bucket
	}

	for key, record := range records {
		_, readyListed := seenReady[key]
		_, dueListed := seenDue[key]
		if record.ready && (!readyListed || dueListed) {
			return nil, badSnapshot("ready ledger/index disagreement")
		}
		if !record.ready && (!dueListed || readyListed) {
			return nil, badSnapshot("cooling ledger/index disagreement")
		}
	}

	casts := make([]CastRecord, len(snapshot.Casts))
	copy(casts, snapshot.Casts)
	seenOrders := make(map[uint64]struct{})
	previousOrder := uint64(0)
	for _, record := range casts {
		if !validIdentifier(record.PetID, MaxPetIDLength) ||
			!validIdentifier(record.SkillID, MaxSkillIDLength) ||
			!validIdentifier(record.OwnerID, MaxOwnerIDLength) ||
			record.Order == 0 || record.ReadyAt < record.Clock {
			return nil, badSnapshot("invalid cast history record")
		}
		if _, exists := seenOrders[record.Order]; exists {
			return nil, badSnapshot("duplicate cast order")
		}
		seenOrders[record.Order] = struct{}{}
		if record.Order <= previousOrder {
			return nil, badSnapshot("cast history order")
		}
		previousOrder = record.Order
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
		cfg:         snapshot.Config,
		clock:       snapshot.Clock,
		generation:  snapshot.Generation,
		sequence:    snapshot.Sequence,
		castOrder:   snapshot.CastOrder,
		records:     records,
		owners:      owners,
		readyOwners: readyOwners,
		dueBuckets:  dueBuckets,
		dueKeys:     dueKeys,
		casts:       casts,
		retired:     retired,
		readyCount:  readyCount,
		stats:       stats,
	}, nil
}

func (b *PetSkillCooldownBoard) replaceRestoredStateLocked(state *restoredState) {
	b.cfg = state.cfg
	b.clock = state.clock
	b.generation = state.generation
	b.sequence = state.sequence
	b.castOrder = state.castOrder
	b.records = state.records
	b.owners = state.owners
	b.readyOwners = state.readyOwners
	b.dueBuckets = state.dueBuckets
	b.dueKeys = state.dueKeys
	b.casts = state.casts
	b.castHead = 0
	b.castSize = len(state.casts)
	b.retired = state.retired
	b.readyCount = state.readyCount
	b.stats = state.stats
}
