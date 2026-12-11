package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"sort"
)

// treeDomain separates the chunk hash tree from every other digest use so that
// a leaf or node digest can never be confused with another domain.
const treeDomain = "gsb/batch69-go-infra-multipart-resume-merge\x00hash-tree\x00v1"

// VerifyRange incrementally verifies the chunk range [from, to) of one file.
// The branch digest is recomputed from the live committed leaf records on every
// call: no intermediate root is cached across submissions, so a leaf that
// arrives after an earlier partial verification always triggers a recompute.
func (v *ChunkTreeVerifier) VerifyRange(id string, from, to int) (VerifyReport, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.files[id]
	if !ok {
		v.stats.Rejected++
		return VerifyReport{}, ErrFileMissing
	}
	if entry.view.State == FileAbandoned {
		v.stats.Rejected++
		return VerifyReport{}, ErrFileAbandoned
	}

	chunks := entry.view.Chunks
	if from < 0 || to < from || to > chunks {
		v.stats.Rejected++
		return VerifyReport{}, ErrChunkOutOfSpan
	}

	scanned := int64(0)
	for index := from; index < to; index++ {
		if _, present := entry.chunks[index]; !present {
			v.stats.Rejected++
			return VerifyReport{}, ErrChunksMissing
		}
		scanned++
	}

	leaves := to - from
	v.stats.Verified += int64(leaves)
	return VerifyReport{
		FileID:     id,
		From:       from,
		To:         to,
		Leaves:     leaves,
		Verified:   leaves,
		RootDigest: foldBranch(entry, from, to),
		Generation: entry.view.Generation,
		Scanned:    scanned,
	}, nil
}

// FinalizeRoot computes the root digest of one sealed (or fully submitted)
// file and fixes it for the current generation. A finalized file returns its
// fixed root on repeated calls instead of recomputing or moving it.
func (v *ChunkTreeVerifier) FinalizeRoot(id string) (RootView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.files[id]
	if !ok {
		v.stats.Rejected++
		return RootView{}, ErrFileMissing
	}
	switch entry.view.State {
	case FileAbandoned:
		v.stats.Rejected++
		return RootView{}, ErrFileAbandoned
	case FileFinalized:
		return entry.root, nil
	}
	if entry.frontier < entry.view.Chunks {
		v.stats.Rejected++
		return RootView{}, ErrChunksMissing
	}

	at := v.seq
	v.seq++
	root := RootView{
		FileID:     id,
		RootDigest: foldBranch(entry, 0, entry.view.Chunks),
		Leaves:     entry.view.Chunks,
		Bytes:      entry.view.Bytes,
		Generation: entry.view.Generation,
		At:         at,
	}
	entry.root = root
	entry.view.State = FileFinalized
	v.stats.Finalized++
	return root, nil
}

// RootOf returns the root digest of one finalized file.
func (v *ChunkTreeVerifier) RootOf(id string) (RootView, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	entry, ok := v.files[id]
	if !ok || entry.root.RootDigest == "" {
		return RootView{}, false
	}
	return entry.root, true
}

// Abandon retires one file without producing a root digest.
func (v *ChunkTreeVerifier) Abandon(id string) (FileView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.files[id]
	if !ok {
		v.stats.Rejected++
		return FileView{}, ErrFileMissing
	}
	if entry.view.State == FileAbandoned {
		return entry.view, nil
	}
	if entry.view.State == FileFinalized {
		v.stats.Rejected++
		return FileView{}, ErrFileSealed
	}
	entry.view.State = FileAbandoned
	entry.root = RootView{}
	v.stats.Abandoned++
	return entry.view, nil
}

// Stats reports the counters of the verifier.
func (v *ChunkTreeVerifier) Stats() TreeStats {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.stats
}

// Scans reports how many chunk records the last submission inspected.
func (v *ChunkTreeVerifier) Scans() int64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.scans
}

// FreezeState exports files, windows, frontiers, roots and counters.
func (v *ChunkTreeVerifier) FreezeState() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	frozen := frozenTree{
		Limits:   v.limits,
		Seq:      v.seq,
		Files:    make([]FileView, 0, len(v.files)),
		Chunks:   make([]ChunkView, 0),
		Roots:    make([]RootView, 0),
		Frontier: make(map[string]int, len(v.files)),
		Stats:    v.stats,
	}
	for id, entry := range v.files {
		frozen.Files = append(frozen.Files, entry.view)
		frozen.Frontier[id] = entry.frontier
		if entry.root.RootDigest != "" {
			frozen.Roots = append(frozen.Roots, entry.root)
		}
		for _, chunk := range entry.chunks {
			frozen.Chunks = append(frozen.Chunks, *chunk)
		}
	}
	sort.Slice(frozen.Files, func(i, j int) bool { return frozen.Files[i].FileID < frozen.Files[j].FileID })
	sort.Slice(frozen.Chunks, func(i, j int) bool {
		if frozen.Chunks[i].FileID != frozen.Chunks[j].FileID {
			return frozen.Chunks[i].FileID < frozen.Chunks[j].FileID
		}
		return frozen.Chunks[i].Index < frozen.Chunks[j].Index
	})
	sort.Slice(frozen.Roots, func(i, j int) bool { return frozen.Roots[i].FileID < frozen.Roots[j].FileID })
	return json.Marshal(&frozen)
}

// ThawState replaces the whole verifier state with a frozen state. The payload
// is decoded and fully validated before the live state is touched, so a bad
// payload returns ErrBadFreeze and leaves the current verifier unchanged.
func (v *ChunkTreeVerifier) ThawState(data []byte) error {
	var frozen frozenTree
	if err := json.Unmarshal(data, &frozen); err != nil {
		return ErrBadFreeze
	}
	if err := validateFrozen(&frozen); err != nil {
		return ErrBadFreeze
	}

	entries := make(map[string]*fileEntry, len(frozen.Files))
	for _, view := range frozen.Files {
		entries[view.FileID] = &fileEntry{
			view:     view,
			chunks:   make(map[int]*ChunkView, view.Chunks),
			frontier: frozen.Frontier[view.FileID],
		}
	}
	for i := range frozen.Chunks {
		chunk := frozen.Chunks[i]
		record := chunk
		entries[chunk.FileID].chunks[chunk.Index] = &record
	}
	for _, root := range frozen.Roots {
		entries[root.FileID].root = root
	}

	generations := make(map[string]uint64, len(frozen.Files))
	for _, view := range frozen.Files {
		generations[view.FileID] = view.Generation
	}

	v.mu.Lock()
	v.limits = frozen.Limits
	v.seq = frozen.Seq
	v.files = entries
	v.generations = generations
	v.stats = frozen.Stats
	v.scans = 0
	v.mu.Unlock()
	return nil
}

// frozenTree is the serialized form written by FreezeState.
type frozenTree struct {
	Limits   TreeConfig
	Seq      uint64
	Files    []FileView
	Chunks   []ChunkView
	Roots    []RootView
	Frontier map[string]int
	Stats    TreeStats
}

// validateFrozen checks every cross-reference in a frozen payload. It never
// repairs or partially applies the state.
func validateFrozen(frozen *frozenTree) error {
	if !validTreeConfig(frozen.Limits) || frozen.Seq == 0 {
		return ErrBadFreeze
	}
	if frozen.Frontier == nil || len(frozen.Files) == 0 {
		return ErrBadFreeze
	}
	if frozen.Stats.Files != len(frozen.Files) {
		return ErrBadFreeze
	}

	views := make(map[string]FileView, len(frozen.Files))
	for _, view := range frozen.Files {
		if view.FileID == "" || view.Generation == 0 || view.Chunks <= 0 ||
			view.ChunkSize <= 0 || view.Bytes <= 0 || view.Window < 1 {
			return ErrBadFreeze
		}
		// The recorded plan and per-file window are the authoritative manifest
		// at freeze time; later limit changes must not make a coherent snapshot
		// un-thawable. Referential and state consistency are checked below.
		switch view.State {
		case FileAccepting, FileSealed, FileFinalized, FileAbandoned:
		default:
			return ErrBadFreeze
		}
		frontier, ok := frozen.Frontier[view.FileID]
		if !ok || frontier < 0 || frontier > view.Chunks {
			return ErrBadFreeze
		}
		if _, duplicated := views[view.FileID]; duplicated {
			return ErrBadFreeze
		}
		views[view.FileID] = view
	}

	seenChunk := make(map[string]map[int]struct{}, len(frozen.Chunks))
	for _, chunk := range frozen.Chunks {
		view, ok := views[chunk.FileID]
		if !ok || chunk.Index < 0 || chunk.Index >= view.Chunks ||
			chunk.Generation != view.Generation || chunk.State == "" {
			return ErrBadFreeze
		}
		indexes, ok := seenChunk[chunk.FileID]
		if !ok {
			indexes = make(map[int]struct{})
			seenChunk[chunk.FileID] = indexes
		}
		if _, duplicated := indexes[chunk.Index]; duplicated {
			return ErrBadFreeze
		}
		indexes[chunk.Index] = struct{}{}
	}

	rootFiles := make(map[string]struct{}, len(frozen.Roots))
	for _, root := range frozen.Roots {
		view, ok := views[root.FileID]
		if !ok || root.RootDigest == "" || root.Generation != view.Generation ||
			root.Leaves != view.Chunks || root.Bytes != view.Bytes {
			return ErrBadFreeze
		}
		if view.State != FileFinalized {
			return ErrBadFreeze
		}
		if _, duplicated := rootFiles[root.FileID]; duplicated {
			return ErrBadFreeze
		}
		rootFiles[root.FileID] = struct{}{}
	}
	for id, view := range views {
		_, hasRoot := rootFiles[id]
		if (view.State == FileFinalized) != hasRoot {
			return ErrBadFreeze
		}
	}
	return nil
}

// hashLeaf binds one ordered leaf position and its committed digest into the
// tree domain.
func hashLeaf(index int, digest string) string {
	hasher := sha256.New()
	hasher.Write([]byte(treeDomain))
	var position [8]byte
	binary.BigEndian.PutUint64(position[:], uint64(index))
	hasher.Write(position[:])
	hasher.Write([]byte{0})
	hasher.Write([]byte(digest))
	return "sha256:" + hex.EncodeToString(hasher.Sum(nil))
}

// hashNode folds an already accumulated branch with the next leaf.
func hashNode(accumulator, leaf string) string {
	hasher := sha256.New()
	hasher.Write([]byte(treeDomain))
	hasher.Write([]byte{1})
	hasher.Write([]byte(accumulator))
	hasher.Write([]byte(leaf))
	return "sha256:" + hex.EncodeToString(hasher.Sum(nil))
}

// foldBranch recomputes the deterministic branch digest for [from, to) from
// the live leaf records. A full-file fold ([0, chunks)) is exactly the root
// fixed by FinalizeRoot.
func foldBranch(entry *fileEntry, from, to int) string {
	if from >= to {
		hasher := sha256.New()
		hasher.Write([]byte(treeDomain))
		hasher.Write([]byte{2})
		return "sha256:" + hex.EncodeToString(hasher.Sum(nil))
	}
	accumulator := hashLeaf(from, entry.chunks[from].Digest)
	for index := from + 1; index < to; index++ {
		accumulator = hashNode(accumulator, hashLeaf(index, entry.chunks[index].Digest))
	}
	return accumulator
}
