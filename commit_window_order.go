package task

import "sort"

// SetWindow replaces the out-of-order commit window of one file. The window is
// a per-file boundary measured from the current frontier and is persisted across
// freeze/thaw instead of falling back to the configured default.
func (v *ChunkTreeVerifier) SetWindow(id string, chunks int) (FileView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if chunks <= 0 || chunks > v.limits.MaxWindowChunks {
		v.stats.Rejected++
		return FileView{}, ErrInvalidArgument
	}
	entry, ok := v.files[id]
	if !ok {
		v.stats.Rejected++
		return FileView{}, ErrFileMissing
	}
	switch entry.view.State {
	case FileAbandoned:
		v.stats.Rejected++
		return FileView{}, ErrFileAbandoned
	case FileSealed, FileFinalized:
		v.stats.Rejected++
		return FileView{}, ErrFileSealed
	}
	entry.view.Window = chunks
	return entry.view, nil
}

// WindowOf reports the commit window of one file.
func (v *ChunkTreeVerifier) WindowOf(id string) (int, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	entry, ok := v.files[id]
	if !ok {
		return 0, false
	}
	return entry.view.Window, true
}

// SubmitChunk records one chunk at its index, possibly out of order. The hot
// path is O(1) for the common case: one map probe plus a frontier walk that
// only covers records the submission itself makes contiguous.
func (v *ChunkTreeVerifier) SubmitChunk(id string, index int, digest string) (ChunkView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	inspected := int64(0)
	defer func() {
		v.scans = inspected
		v.stats.Scans += inspected
	}()

	entry, ok := v.files[id]
	if !ok {
		v.stats.Rejected++
		return ChunkView{}, ErrFileMissing
	}
	switch entry.view.State {
	case FileAbandoned:
		v.stats.Rejected++
		return ChunkView{}, ErrFileAbandoned
	case FileSealed, FileFinalized:
		v.stats.Rejected++
		return ChunkView{}, ErrFileSealed
	}

	chunks := entry.view.Chunks
	if index < 0 || index >= chunks {
		v.stats.Rejected++
		return ChunkView{}, ErrChunkOutOfSpan
	}

	// A retransmitted index already in the manifest is settled by the ledger
	// before the window boundary is applied: identical digests are idempotent,
	// conflicting digests are rejected and never overwrite the first record.
	if existing, found := entry.chunks[index]; found {
		inspected++
		if existing.Digest == digest {
			v.stats.Duplicates++
			return *existing, nil
		}
		v.stats.Rejected++
		return ChunkView{}, ErrDigestConflict
	}

	// The admissible span ends at frontier + window, inclusive. The frontier is
	// the first index still missing, so index == frontier is always admissible.
	if index > entry.frontier+entry.view.Window {
		v.stats.Rejected++
		return ChunkView{}, ErrChunkAheadOfWindow
	}

	record := &ChunkView{
		FileID:     id,
		Index:      index,
		Digest:     digest,
		Size:       chunkByteSize(entry.view.Bytes, entry.view.ChunkSize, index, chunks),
		State:      ChunkCommitted,
		Generation: entry.view.Generation,
	}
	entry.chunks[index] = record
	v.stats.Submitted++

	advanced := 0
	for entry.frontier < chunks {
		next := entry.frontier
		if _, present := entry.chunks[next]; !present {
			break
		}
		entry.frontier = next + 1
		advanced++
		inspected++
	}
	v.stats.Advanced += int64(advanced)
	return *record, nil
}

// ChunkOf returns one submitted chunk.
func (v *ChunkTreeVerifier) ChunkOf(id string, index int) (ChunkView, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	entry, ok := v.files[id]
	if !ok {
		return ChunkView{}, false
	}
	chunk, ok := entry.chunks[index]
	if !ok {
		return ChunkView{}, false
	}
	return *chunk, true
}

// PendingChunks lists submitted chunk indexes the frontier has not covered.
func (v *ChunkTreeVerifier) PendingChunks(id string) []int {
	v.mu.Lock()
	defer v.mu.Unlock()
	entry, ok := v.files[id]
	if !ok {
		return nil
	}
	pending := make([]int, 0)
	for index := range entry.chunks {
		if index >= entry.frontier {
			pending = append(pending, index)
		}
	}
	sort.Ints(pending)
	return pending
}

// Frontier reports the contiguous committed chunk count of one file.
func (v *ChunkTreeVerifier) Frontier(id string) (int, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	entry, ok := v.files[id]
	if !ok {
		return 0, false
	}
	return entry.frontier, true
}

// Seal closes one file to further chunk submissions. Sealing is only allowed
// once the frontier covers every planned chunk; a file with holes is rejected
// with ErrChunksMissing and stays accepting.
func (v *ChunkTreeVerifier) Seal(id string) (FileView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.files[id]
	if !ok {
		v.stats.Rejected++
		return FileView{}, ErrFileMissing
	}
	switch entry.view.State {
	case FileAbandoned:
		v.stats.Rejected++
		return FileView{}, ErrFileAbandoned
	case FileSealed, FileFinalized:
		v.stats.Rejected++
		return entry.view, ErrFileSealed
	}
	if entry.frontier < entry.view.Chunks {
		v.stats.Rejected++
		return entry.view, ErrChunksMissing
	}
	entry.view.State = FileSealed
	v.stats.Sealed++
	return entry.view, nil
}
