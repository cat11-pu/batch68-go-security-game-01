package task

import (
	"hash/fnv"
	"strconv"
)

// CatchUpReport describes one bounded catch-up over the change log.
type CatchUpReport struct {
	Applied  int
	Skipped  int
	Indexed  int
	Position uint64
	Window   int
}

// RewindReport describes one rollback and replay to a checkpoint.
type RewindReport struct {
	Rewound  int
	Replayed int
	Position uint64
}

// VerifyStamp is the outcome of comparing the index against a replay of the
// applied change log.
type VerifyStamp struct {
	Position uint64
	Records  int
	Digest   string
	Clean    bool
}

// replayKey rebuilds the expected current state of one key by replaying every
// applied record of the log prefix in sequence order. The returned entry is
// nil when the key ends up deleted or never written inside the prefix.
// The caller must hold x.mu.
func (x *IndexTailer) replayKey(key string) *IndexRecord {
	var expected *IndexRecord
	for i := 0; i < int(x.pos); i++ {
		record := x.log[i]
		if record.Key != key {
			continue
		}
		if record.Op == OpPut {
			expected = &IndexRecord{
				Key:   record.Key,
				Value: record.Value,
				Seq:   record.Seq,
				State: IndexCurrent,
			}
		} else {
			expected = nil
		}
	}
	return expected
}

// Checkpoint captures the current position and generation of the tailer.
func (x *IndexTailer) Checkpoint() (TailerCheckpoint, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return TailerCheckpoint{
		Position:   x.pos,
		RecordSeq:  x.seq - 1,
		Generation: x.gen,
	}, nil
}

// Rewind rolls the index back to one checkpoint and replays the log prefix.
// A checkpoint is stale once the generation has advanced, and a position that
// does not fall inside the retained log is rejected. On success the position,
// the index and every verification stamp move back to the checkpoint moment
// together under a new generation.
func (x *IndexTailer) Rewind(checkpoint TailerCheckpoint) (RewindReport, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	if checkpoint.Generation != x.gen {
		x.rejected++
		return RewindReport{}, ErrCheckpointStale
	}
	if checkpoint.Position > x.seq-1 {
		x.rejected++
		return RewindReport{}, ErrCheckpointStale
	}

	rewound := int(x.pos) - int(checkpoint.Position)
	if rewound < 0 {
		rewound = 0
	}

	// Rebuild the index from the checkpoint prefix in sequence order so the
	// materialised state can never drift from the replayed log prefix.
	rebuilt := make(map[string]*IndexRecord, len(x.index))
	for i := 0; i < int(checkpoint.Position); i++ {
		record := x.log[i]
		if record.Op == OpPut {
			rebuilt[record.Key] = &IndexRecord{
				Key:   record.Key,
				Value: record.Value,
				Seq:   record.Seq,
				State: IndexCurrent,
			}
		} else {
			delete(rebuilt, record.Key)
		}
	}

	// Records past the checkpoint become pending again and replay from the
	// checkpoint restores their state when they are re-applied.
	for i := int(checkpoint.Position); i < len(x.log); i++ {
		x.log[i].State = ChangeLogged
	}

	x.index = rebuilt
	x.pos = checkpoint.Position
	x.gen++
	x.rewinds++

	return RewindReport{
		Rewound:  rewound,
		Replayed: int(checkpoint.Position),
		Position: x.pos,
	}, nil
}

// RepairDivergence rebuilds one key from the applied log prefix.
func (x *IndexTailer) RepairDivergence(key string) (IndexRecord, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	expected := x.replayKey(key)
	actual, exists := x.index[key]

	if expected == nil {
		if !exists {
			return IndexRecord{}, ErrNotDiverged
		}
		delete(x.index, key)
		return IndexRecord{}, ErrParityDiverged
	}

	if exists && actual.Value == expected.Value && actual.Seq == expected.Seq &&
		actual.State == IndexCurrent {
		return IndexRecord{}, ErrNotDiverged
	}

	repaired := *expected
	repaired.Repaired = true
	x.index[key] = &repaired
	return repaired, nil
}

// DivergentCount reports how many keys differ between the index and a replay
// of the applied log.
func (x *IndexTailer) DivergentCount() int {
	x.mu.Lock()
	defer x.mu.Unlock()

	diverged := 0
	seen := make(map[string]struct{}, len(x.index))
	for key, actual := range x.index {
		seen[key] = struct{}{}
		expected := x.replayKey(key)
		if expected == nil || actual.Value != expected.Value ||
			actual.Seq != expected.Seq || actual.State != IndexCurrent {
			diverged++
		}
	}
	for i := 0; i < int(x.pos); i++ {
		key := x.log[i].Key
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		if expected := x.replayKey(key); expected != nil {
			diverged++
		}
	}
	return diverged
}

// VerifyWindow compares the index against a replay of the applied log prefix
// and returns a stamp for the checked range. Only the tail of the applied
// prefix is read, capped at verifyReadLimit records, and every key touched by
// that tail is reconciled against the replay of the bounded range so deletes
// and rewinds cannot leave a value that still hits the index.
func (x *IndexTailer) VerifyWindow(records int) (VerifyStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	if records <= 0 {
		return VerifyStamp{}, ErrInvalidArgument
	}

	check := records
	if check > int(x.pos) {
		check = int(x.pos)
	}
	if check > verifyReadLimit {
		check = verifyReadLimit
	}

	// Only the tail of the applied prefix is read. The expected state of each
	// touched key is derived from that bounded range alone, seeded with its
	// current index entry when the window does not cover its whole history,
	// so the cost stays proportional to the number of records actually read
	// instead of replaying the whole prefix per key.
	clean := true
	start := int(x.pos) - check
	expected := make(map[string]*IndexRecord, check)
	order := make([]string, 0, check)
	for i := start; i < int(x.pos); i++ {
		record := x.log[i]
		if _, seen := expected[record.Key]; !seen {
			if current, ok := x.index[record.Key]; ok {
				seed := *current
				expected[record.Key] = &seed
			} else {
				expected[record.Key] = nil
			}
			order = append(order, record.Key)
		}
		if record.Op == OpPut {
			expected[record.Key] = &IndexRecord{
				Key:   record.Key,
				Value: record.Value,
				Seq:   record.Seq,
				State: IndexCurrent,
			}
		} else {
			expected[record.Key] = nil
		}
	}
	for _, key := range order {
		want := expected[key]
		actual, exists := x.index[key]
		switch {
		case want == nil:
			if exists {
				clean = false
			}
		case !exists:
			clean = false
		case actual.Value != want.Value || actual.Seq != want.Seq ||
			actual.State != IndexCurrent:
			clean = false
		}
	}

	hasher := fnv.New64a()
	hasher.Write([]byte(strconv.FormatUint(x.pos, 10)))
	hasher.Write([]byte{':'})
	hasher.Write([]byte(strconv.Itoa(check)))
	if clean {
		hasher.Write([]byte(":clean"))
	} else {
		hasher.Write([]byte(":diverged"))
	}

	return VerifyStamp{
		Position: x.pos,
		Records:  check,
		Digest:   strconv.FormatUint(hasher.Sum64(), 16),
		Clean:    clean,
	}, nil
}

// ValidateParity checks every current index record against the log replay.
func (x *IndexTailer) ValidateParity() error {
	x.mu.Lock()
	defer x.mu.Unlock()

	seen := make(map[string]struct{}, len(x.index))
	for key, actual := range x.index {
		seen[key] = struct{}{}
		expected := x.replayKey(key)
		if expected == nil || actual.Value != expected.Value ||
			actual.Seq != expected.Seq || actual.State != IndexCurrent {
			return ErrParityDiverged
		}
	}
	for i := 0; i < int(x.pos); i++ {
		key := x.log[i].Key
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		if expected := x.replayKey(key); expected != nil {
			return ErrParityDiverged
		}
	}
	return nil
}
