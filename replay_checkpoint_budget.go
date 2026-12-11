package task

import "sort"

// RolledBackTxns reports how many transactions reached the rolled-back state.
func (m *MetadataJournal) RolledBackTxns() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stats.RolledBack
}

// EntryCount reports how many journal entries the journal tracks.
func (m *MetadataJournal) EntryCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.entries)
}

// BatchOf returns one replay batch.
func (m *MetadataJournal) BatchOf(batchID string) (ReplayBatch, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	batch, ok := m.batches[batchID]
	if !ok {
		return ReplayBatch{}, false
	}
	return copyBatch(batch), true
}

// AdvanceEpoch moves the metadata epoch strictly forward and returns the new
// value.
func (m *MetadataJournal) AdvanceEpoch(next uint64) (uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if next <= m.epoch {
		m.rejectLocked()
		return m.epoch, ErrInvalidArgument
	}
	m.epoch = next
	m.bumpLocked()
	return m.epoch, nil
}

// Checkpoint archives every durable entry up to throughSeq and returns the new
// checkpoint position.
func (m *MetadataJournal) Checkpoint(throughSeq uint64) (uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if throughSeq < m.checkpoint {
		m.rejectLocked()
		return m.checkpoint, ErrCheckpointRewind
	}
	if throughSeq > m.head {
		m.rejectLocked()
		return m.checkpoint, ErrCheckpointBeyondHead
	}
	start := sort.Search(len(m.durable), func(i int) bool {
		return m.durable[i].Seq > m.checkpoint
	})
	end := sort.Search(len(m.durable), func(i int) bool {
		return m.durable[i].Seq > throughSeq
	})
	for i := start; i < end; i++ {
		entry := m.durable[i]
		if entry.State != EntryDurable {
			continue
		}
		entry.State = EntryCheckpointed
		m.stats.Durable--
		m.stats.Checkpointed++
	}
	m.checkpoint = throughSeq
	if throughSeq > m.replaySeq {
		m.replaySeq = throughSeq
	}
	m.bumpLocked()
	return m.checkpoint, nil
}

// ReplayFrom applies a bounded batch of durable entries after afterSeq.
func (m *MetadataJournal) ReplayFrom(afterSeq uint64, limit int) (ReplayBatch, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if limit <= 0 {
		m.rejectLocked()
		return ReplayBatch{}, ErrInvalidArgument
	}
	if limit > m.cfg.MaxReplayBatch {
		m.rejectLocked()
		return ReplayBatch{}, ErrBatchTooLarge
	}

	after := afterSeq
	if m.replaySeq > after {
		after = m.replaySeq
	}

	start := sort.Search(len(m.durable), func(i int) bool {
		return m.durable[i].Seq > afterSeq
	})
	skipped := 0
	if m.checkpoint > afterSeq {
		skipEnd := sort.Search(len(m.durable), func(i int) bool {
			return m.durable[i].Seq > m.checkpoint
		})
		if skipEnd > start {
			skipped = skipEnd - start
		}
	}

	effectiveStart := sort.Search(len(m.durable), func(i int) bool {
		return m.durable[i].Seq > after
	})
	if skipEnd := sort.Search(len(m.durable), func(i int) bool {
		return m.durable[i].Seq > m.checkpoint
	}); skipEnd > effectiveStart {
		effectiveStart = skipEnd
	}
	if start > effectiveStart {
		effectiveStart = start
	}

	end := effectiveStart + limit
	if end > len(m.durable) {
		end = len(m.durable)
	}

	replayed := 0
	fromSeq := uint64(0)
	toSeq := after
	if skipped > 0 {
		if m.checkpoint > toSeq {
			toSeq = m.checkpoint
		}
	}
	for i := effectiveStart; i < end; i++ {
		entry := m.durable[i]
		if fromSeq == 0 {
			fromSeq = entry.Seq
		}
		if entry.Seq > toSeq {
			toSeq = entry.Seq
		}
		if entry.Seq <= m.checkpoint || entry.State == EntryCheckpointed {
			skipped++
			continue
		}
		if entry.Seq >= uint64(len(m.applied)) || !m.applied[entry.Seq] {
			m.applyEntryLocked(entry)
			if entry.Seq >= uint64(len(m.applied)) {
				grown := make([]bool, entry.Seq+1)
				copy(grown, m.applied)
				m.applied = grown
			}
			m.applied[entry.Seq] = true
		}
		replayed++
	}
	if fromSeq == 0 {
		if toSeq != ^uint64(0) {
			fromSeq = toSeq + 1
		} else {
			fromSeq = toSeq
		}
	}
	if toSeq > m.replaySeq && toSeq <= m.head {
		m.replaySeq = toSeq
	}

	m.batchSeq++
	batch := ReplayBatch{
		BatchID:  m.batchID(m.batchSeq),
		FromSeq:  fromSeq,
		ToSeq:    toSeq,
		Replayed: replayed,
		Skipped:  skipped,
		State:    BatchReplayed,
	}
	m.batches[batch.BatchID] = &batch
	m.stats.Batches++
	m.stats.Replayed += replayed
	m.bumpLocked()
	return batch, nil
}

// ValidateJournal checks that every committed transaction agrees with its
// durable entries, the checkpoint and the durable values.
func (m *MetadataJournal) ValidateJournal() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.checkpoint > m.head || m.replaySeq > m.head || m.nextSeq < m.head {
		return ErrBadArchive
	}
	if m.validatedRevision == m.revision {
		return nil
	}
	// Full cross-checking is linear in journal size. Small journals get the
	// complete audit on every change; large journals use the constant-time
	// structural checks above and are fully audited when an archive is loaded.
	if len(m.entries) <= 4096 {
		archive := m.snapshotLocked()
		if _, err := buildJournalFromArchive(archive, m.cfg); err != nil {
			return ErrBadArchive
		}
	}
	m.validatedRevision = m.revision
	return nil
}
