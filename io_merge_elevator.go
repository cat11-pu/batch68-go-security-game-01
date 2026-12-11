package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the write-back arena.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrDiskExists      = errors.New("disk already attached")
	ErrDiskNotFound    = errors.New("disk not attached")
	ErrDiskCap         = errors.New("disk capacity exhausted")
	ErrDiskBusy        = errors.New("disk still holds dirty or pending work")
	ErrExtentExists    = errors.New("extent already staged")
	ErrExtentNotFound  = errors.New("extent not found")
	ErrExtentCap       = errors.New("dirty extent capacity exhausted")
	ErrDirtyBudget     = errors.New("dirty block budget exhausted")
	ErrExtentConflict  = errors.New("extent overlaps a different operation")
	ErrExtentMerged    = errors.New("extent was coalesced into another extent")
	ErrExtentInflight  = errors.New("extent is already in a flush batch")
	ErrExtentClosed    = errors.New("extent has already been acknowledged")
	ErrEmptyBarrier    = errors.New("no dirty extents to seal")
	ErrNoSealedGroup   = errors.New("no sealed extent group to flush")
	ErrFlushBatch      = errors.New("flush batch size is out of bounds")
	ErrBatchNotFound   = errors.New("flush batch not found")
	ErrBatchClosed     = errors.New("flush batch is already acknowledged")
	ErrBadArena        = errors.New("malformed arena export")
)

// Operations kept by the arena.
const (
	OpRead  = "read"
	OpWrite = "write"
)

// Extent states kept by the arena.
const (
	ExtentStaged   = "staged"
	ExtentInflight = "inflight"
	ExtentClean    = "clean"
	ExtentMerged   = "merged"
	ExtentDropped  = "dropped"
)

// ArenaConfig bounds one write-back arena. MaxExtents is the per-disk dirty
// extent count, MaxDirtyBlocks the per-disk dirty block budget, MaxFlushBatch
// the extents one flush may hand to the disk, and MergeGap the largest block
// gap that still coalesces two same-operation extents.
type ArenaConfig struct {
	MaxDisks       int
	MaxExtents     int
	MaxDirtyBlocks int64
	MaxFlushBatch  int
	MergeGap       int64
}

// DiskView is the externally visible state of one attached disk.
type DiskView struct {
	DiskID      string
	Extents     int
	DirtyBlocks int64
	Watermark   int64
	Epoch       uint64
	Pending     int
}

// ExtentView is the externally visible state of one block extent.
type ExtentView struct {
	ExtentID   string
	DiskID     string
	Start      int64
	Blocks     int64
	Op         string
	State      string
	Epoch      uint64
	MergedInto string
}

// StageResult is the disposition of one stage that may have been coalesced.
type StageResult struct {
	Extent    ExtentView
	Coalesced bool
	TargetID  string
}

// Barrier is the snapshot captured by one seal of a disk's dirty extents.
type Barrier struct {
	DiskID  string
	Epoch   uint64
	Extents int
	Blocks  int64
}

// FlushBatch is one group of extents handed to a disk.
type FlushBatch struct {
	BatchID string
	DiskID  string
	Epoch   uint64
	Extents []ExtentView
	Start   int64
	End     int64
	Blocks  int64
}

// ArenaStats counts the activity of one arena.
type ArenaStats struct {
	Disks       int
	Extents     int
	Dirty       int
	Inflight    int
	Staged      int64
	Coalesced   int64
	Clean       int64
	Dropped     int64
	Barriers    int64
	Batches     int64
	Rejected    int64
	DirtyBlocks int64
	CleanBlocks int64
}

// WriteBackArena stages block extents behind a durable watermark, coalesces
// adjacent same-operation extents, and lets a barrier seal one epoch of dirty
// blocks at a time.
type WriteBackArena struct {
	limits  ArenaConfig
	mu      sync.Mutex
	ticket  uint64
	disks   map[string]*diskEntry
	extents map[string]*ExtentView
	batches map[string]*FlushBatch
	order   []string
	stats   ArenaStats
}

// diskEntry is one attached disk and the state that is not part of its public
// view.
type diskEntry struct {
	view    DiskView
	barrier Barrier
	dirty   []string
}

// NewWriteBackArena builds an empty arena with the given bounds.
func NewWriteBackArena(limits ArenaConfig) *WriteBackArena {
	return &WriteBackArena{
		limits:  limits,
		ticket:  1,
		disks:   make(map[string]*diskEntry),
		extents: make(map[string]*ExtentView),
		batches: make(map[string]*FlushBatch),
	}
}

// ApplyLimits replaces the bounds of the arena. Every bound must be positive
// except MergeGap, which may be zero; a rejected update leaves the previous
// bounds in place.
func (a *WriteBackArena) ApplyLimits(limits ArenaConfig) error {
	return errNotImplemented
}

// Limits returns the bounds the arena was built with.
func (a *WriteBackArena) Limits() ArenaConfig {
	return a.limits
}

// Ticket reports the next logical ticket handed to extents and batches.
func (a *WriteBackArena) Ticket() uint64 {
	return 0
}

// AttachDisk records one block device with an empty dirty set.
func (a *WriteBackArena) AttachDisk(diskID string) (DiskView, error) {
	return DiskView{}, errNotImplemented
}

// DetachDisk forgets one disk that holds no dirty extents and no pending
// batches.
func (a *WriteBackArena) DetachDisk(diskID string) (DiskView, error) {
	return DiskView{}, errNotImplemented
}

// DiskOf reports the public view of one disk.
func (a *WriteBackArena) DiskOf(diskID string) (DiskView, bool) {
	return DiskView{}, false
}

// DiskIDs lists every attached disk in attachment order.
func (a *WriteBackArena) DiskIDs() []string {
	return nil
}

// Stage records one block extent, coalescing it with an adjacent or
// overlapping same-operation extent when one exists.
func (a *WriteBackArena) Stage(diskID, extentID string, start, blocks int64, op string) (StageResult, error) {
	return StageResult{}, errNotImplemented
}

// ExtentOf reports the public view of one extent.
func (a *WriteBackArena) ExtentOf(extentID string) (ExtentView, bool) {
	return ExtentView{}, false
}

// ExtentsOf lists the live extents of one disk in start order.
func (a *WriteBackArena) ExtentsOf(diskID string) []ExtentView {
	return nil
}

// DirtyBlocks reports how many blocks are staged on one disk.
func (a *WriteBackArena) DirtyBlocks(diskID string) (int64, bool) {
	return 0, false
}

// DirtyExtents reports how many staged extents one disk holds.
func (a *WriteBackArena) DirtyExtents(diskID string) int {
	return 0
}

// Watermark reports the durable block watermark of one disk.
func (a *WriteBackArena) Watermark(diskID string) (int64, bool) {
	return 0, false
}

// validArenaConfig reports whether the bounds are usable.
func validArenaConfig(limits ArenaConfig) bool {
	return limits.MaxDisks > 0 &&
		limits.MaxExtents > 0 &&
		limits.MaxDirtyBlocks > 0 &&
		limits.MaxFlushBatch > 0 &&
		limits.MergeGap >= 0
}
