package task

import (
	"errors"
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
	Registers  int
	Drops      int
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
	limits TreeConfig
	mu     sync.Mutex
	seq    uint64
	files  map[string]*fileEntry
	stats  TreeStats
	scans  int64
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
		limits: cfg,
		seq:    1,
		files:  make(map[string]*fileEntry),
	}
}

// ApplyLimits replaces the limits of the verifier.
func (v *ChunkTreeVerifier) ApplyLimits(cfg TreeConfig) error {
	return errNotImplemented
}

// Limits returns the limits the verifier was built with.
func (v *ChunkTreeVerifier) Limits() TreeConfig {
	return TreeConfig{}
}

// RegisterFile records one file and its chunk plan.
func (v *ChunkTreeVerifier) RegisterFile(id string, size, chunkSize int64) (FileView, error) {
	return FileView{}, errNotImplemented
}

// DropFile removes one file and every chunk recorded for it.
func (v *ChunkTreeVerifier) DropFile(id string) error {
	return errNotImplemented
}

// FileInfo returns the public view of one file.
func (v *ChunkTreeVerifier) FileInfo(id string) (FileView, bool) {
	return FileView{}, false
}

// ListFiles returns the public view of every file.
func (v *ChunkTreeVerifier) ListFiles() []FileView {
	return nil
}

// ChunkCount reports how many chunks one file has submitted.
func (v *ChunkTreeVerifier) ChunkCount(id string) int {
	return 0
}

// validTreeConfig reports whether the limits are usable.
func validTreeConfig(cfg TreeConfig) bool {
	return false
}
