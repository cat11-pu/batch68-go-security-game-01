package task

import (
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the chunk tree verifier.
var (
	ErrInvalidArgument    = errors.New("invalid argument")
	ErrFileExists         = errors.New("file already registered")
	ErrFileMissing        = errors.New("file not registered")
	ErrChunkOutOfSpan     = errors.New("chunk index outside the file span")
	ErrChunkAheadOfWindow = errors.New("chunk index is ahead of the commit window")
	ErrDigestConflict     = errors.New("chunk digest conflicts with the committed digest")
	ErrChunksMissing      = errors.New("file has unsubmitted chunks")
	ErrFileSealed         = errors.New("file is already sealed")
	ErrFileAbandoned      = errors.New("file is abandoned")
	ErrChunkCap           = errors.New("chunk capacity exhausted")
	ErrFileCap            = errors.New("file capacity exhausted")
	ErrBadFreeze          = errors.New("malformed freeze state")
)

// File states kept by the verifier.
const (
	FileAccepting = "accepting"
	FileSealed    = "sealed"
	FileFinalized = "finalized"
	FileAbandoned = "abandoned"
)

// Chunk states kept by the verifier.
const (
	ChunkPending   = "pending"
	ChunkCommitted = "committed"
	ChunkVerified  = "verified"
)

// TreeConfig bounds one verifier.
type TreeConfig struct {
	MaxFiles         int
	MaxChunks        int
	MaxChunkBytes    int64
	MaxFileBytes     int64
	MaxWindowChunks  int
	MaxScanPerSubmit int
}

// FileView is the externally visible state of one registered file.
type FileView struct {
	FileID     string
	Generation uint64
	Chunks     int
	ChunkSize  int64
	Bytes      int64
	Window     int
	State      string
}

// ChunkView is one submitted chunk of a file.
type ChunkView struct {
	FileID     string
	Index      int
	Digest     string
	Size       int64
	State      string
	Generation uint64
}

// VerifyReport is the outcome of one range verification.
type VerifyReport struct {
	FileID     string
	From       int
	To         int
	Leaves     int
	Verified   int
	RootDigest string
	Generation uint64
	Scanned    int64
}

// RootView is the root digest produced by one file finalization.
type RootView struct {
	FileID     string
	RootDigest string
	Leaves     int
	Bytes      int64
	Generation uint64
	At         uint64
}

// TreeStats counts the activity of one verifier.
type TreeStats struct {
	Files      int
	Registers  int64
	Drops      int64
	Submitted  int64
	Duplicates int64
	Advanced   int64
	Verified   int64
	Sealed     int64
	Finalized  int64
	Abandoned  int64
	Rejected   int64
	Scans      int64
}

// ChunkTreeVerifier keeps the chunk plan, out-of-order commit window, frontier
// and root digest of every registered file.
type ChunkTreeVerifier struct {
	limits      TreeConfig
	mu          sync.Mutex
	seq         uint64
	files       map[string]*fileEntry
	generations map[string]uint64
	stats       TreeStats
	scans       int64
}

// fileEntry keeps the state of one file that is not part of its public view.
type fileEntry struct {
	view     FileView
	chunks   map[int]*ChunkView
	frontier int
	root     RootView
}

// NewChunkTreeVerifier builds an empty verifier with the given limits.
func NewChunkTreeVerifier(cfg TreeConfig) *ChunkTreeVerifier {
	return &ChunkTreeVerifier{
		limits:      cfg,
		seq:         1,
		files:       make(map[string]*fileEntry),
		generations: make(map[string]uint64),
	}
}

// ApplyLimits replaces the limits of the verifier. Invalid bounds are rejected
// and the previous limits stay in force.
func (v *ChunkTreeVerifier) ApplyLimits(cfg TreeConfig) error {
	if !validTreeConfig(cfg) {
		return ErrInvalidArgument
	}
	v.mu.Lock()
	v.limits = cfg
	v.mu.Unlock()
	return nil
}

// Limits returns the limits the verifier was built with.
func (v *ChunkTreeVerifier) Limits() TreeConfig {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.limits
}

// RegisterFile records one file and its chunk plan.
func (v *ChunkTreeVerifier) RegisterFile(id string, size, chunkSize int64) (FileView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if id == "" || size <= 0 || chunkSize <= 0 || !validTreeConfig(v.limits) {
		v.stats.Rejected++
		return FileView{}, ErrInvalidArgument
	}
	if chunkSize > v.limits.MaxChunkBytes || size > v.limits.MaxFileBytes {
		v.stats.Rejected++
		return FileView{}, ErrInvalidArgument
	}
	total := (size-1)/chunkSize + 1
	if total > int64(v.limits.MaxChunks) {
		v.stats.Rejected++
		return FileView{}, ErrChunkCap
	}
	if _, exists := v.files[id]; exists {
		v.stats.Rejected++
		return FileView{}, ErrFileExists
	}
	if len(v.files) >= v.limits.MaxFiles {
		v.stats.Rejected++
		return FileView{}, ErrFileCap
	}

	// The generation is the per-file-id incarnation counter. The first
	// registration of an id is generation 1; dropping the file keeps the
	// counter, so re-registering the same id starts a fresh generation that
	// old chunks and roots can never be mistaken for.
	generation := v.generations[id] + 1
	v.generations[id] = generation
	chunks := int(total)
	view := FileView{
		FileID:     id,
		Generation: generation,
		Chunks:     chunks,
		ChunkSize:  chunkSize,
		Bytes:      size,
		Window:     v.limits.MaxWindowChunks,
		State:      FileAccepting,
	}
	v.files[id] = &fileEntry{
		view:   view,
		chunks: make(map[int]*ChunkView, chunks),
	}
	v.stats.Files++
	v.stats.Registers++
	return view, nil
}

// DropFile removes one file and every chunk recorded for it.
func (v *ChunkTreeVerifier) DropFile(id string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, ok := v.files[id]; !ok {
		v.stats.Rejected++
		return ErrFileMissing
	}
	delete(v.files, id)
	v.stats.Files--
	v.stats.Drops++
	return nil
}

// FileInfo returns the public view of one file.
func (v *ChunkTreeVerifier) FileInfo(id string) (FileView, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	entry, ok := v.files[id]
	if !ok {
		return FileView{}, false
	}
	return entry.view, true
}

// ListFiles returns the public view of every file.
func (v *ChunkTreeVerifier) ListFiles() []FileView {
	v.mu.Lock()
	defer v.mu.Unlock()
	views := make([]FileView, 0, len(v.files))
	for _, entry := range v.files {
		views = append(views, entry.view)
	}
	sort.Slice(views, func(i, j int) bool { return views[i].FileID < views[j].FileID })
	return views
}

// ChunkCount reports how many chunks one file has submitted.
func (v *ChunkTreeVerifier) ChunkCount(id string) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	entry, ok := v.files[id]
	if !ok {
		return 0
	}
	return len(entry.chunks)
}

// validTreeConfig reports whether the limits are usable.
func validTreeConfig(cfg TreeConfig) bool {
	return cfg.MaxFiles > 0 &&
		cfg.MaxChunks > 0 &&
		cfg.MaxChunkBytes > 0 &&
		cfg.MaxFileBytes > 0 &&
		cfg.MaxWindowChunks > 0 &&
		cfg.MaxScanPerSubmit > 0
}

// chunkByteSize reports the planned byte length of one chunk index. The final
// chunk may be shorter than the configured chunk size.
func chunkByteSize(bytes, chunkSize int64, index, chunks int) int64 {
	if index == chunks-1 {
		if last := bytes - int64(chunks-1)*chunkSize; last > 0 {
			return last
		}
	}
	return chunkSize
}
