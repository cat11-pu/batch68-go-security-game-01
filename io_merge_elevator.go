package task

import (
	"errors"
	"fmt"
	"sort"
	"sync"
)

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
	extents map[string]*extentEntry
	batches map[string]*flushBatchRecord
	order   []string
	stats   ArenaStats
}

// extentEntry keeps the public extent view plus its group and current-epoch
// index node.
type extentEntry struct {
	view  ExtentView
	group *epochGroup
	node  *extentNode
}

// epochGroup is one barrier generation. The current group is unsealed and is
// indexed by diskEntry.tree; sealed groups keep a start-ordered snapshot so a
// later stage can never reorder work that has already crossed a barrier.
type epochGroup struct {
	epoch       uint64
	sealed      bool
	accounted   bool
	extents     []*extentEntry
	next        int
	pending     int
	remaining   int
	count       int
	dirtyBlocks int64
}

// flushBatchRecord adds settlement state to a public batch.
type flushBatchRecord struct {
	batch  FlushBatch
	closed bool
	seq    uint64
	group  *epochGroup
}

// diskEntry is one attached disk and the state that is not part of its public
// view.
type diskEntry struct {
	view       DiskView
	barrier    Barrier
	barrierSet bool
	staged     int
	stagedSize int64
	current    *epochGroup
	groups     []*epochGroup
	tree       *extentNode
	batchOrder []string
	batchIDs   []string
}

// NewWriteBackArena builds an empty arena with the given bounds.
func NewWriteBackArena(limits ArenaConfig) *WriteBackArena {
	return &WriteBackArena{
		limits:  limits,
		ticket:  1,
		disks:   make(map[string]*diskEntry),
		extents: make(map[string]*extentEntry),
		batches: make(map[string]*flushBatchRecord),
	}
}

// ApplyLimits replaces the bounds of the arena. Every bound must be positive
// except MergeGap, which may be zero; a rejected update leaves the previous
// bounds in place.
func (a *WriteBackArena) ApplyLimits(limits ArenaConfig) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !validArenaConfig(limits) || len(a.disks) > limits.MaxDisks {
		a.stats.Rejected++
		return ErrInvalidArgument
	}
	for _, disk := range a.disks {
		if disk.staged > limits.MaxExtents || disk.stagedSize > limits.MaxDirtyBlocks {
			a.stats.Rejected++
			return ErrInvalidArgument
		}
	}
	a.limits = limits
	return nil
}

// Limits returns the bounds the arena was built with.
func (a *WriteBackArena) Limits() ArenaConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.limits
}

// Ticket reports the next logical ticket handed to extents and batches.
func (a *WriteBackArena) Ticket() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ticket
}

// AttachDisk records one block device with an empty dirty set.
func (a *WriteBackArena) AttachDisk(diskID string) (DiskView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if diskID == "" {
		a.stats.Rejected++
		return DiskView{}, ErrInvalidArgument
	}
	if _, exists := a.disks[diskID]; exists {
		a.stats.Rejected++
		return DiskView{}, ErrDiskExists
	}
	if len(a.disks) >= a.limits.MaxDisks {
		a.stats.Rejected++
		return DiskView{}, ErrDiskCap
	}
	disk := &diskEntry{
		view:    DiskView{DiskID: diskID, Epoch: 1},
		current: &epochGroup{epoch: 1, accounted: true},
	}
	a.disks[diskID] = disk
	a.order = append(a.order, diskID)
	a.stats.Disks = len(a.disks)
	return disk.view, nil
}

// DetachDisk forgets one disk that holds no dirty extents and no pending
// batches.
func (a *WriteBackArena) DetachDisk(diskID string) (DiskView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	disk, exists := a.disks[diskID]
	if !exists {
		a.stats.Rejected++
		return DiskView{}, ErrDiskNotFound
	}
	if disk.staged != 0 || disk.view.Pending != 0 || len(disk.groups) != 0 || disk.current == nil || disk.current.count != 0 {
		a.stats.Rejected++
		return DiskView{}, ErrDiskBusy
	}
	delete(a.disks, diskID)
	for i, id := range a.order {
		if id == diskID {
			a.order = append(a.order[:i], a.order[i+1:]...)
			break
		}
	}
	a.stats.Disks = len(a.disks)
	return disk.view, nil
}

// DiskOf reports the public view of one disk.
func (a *WriteBackArena) DiskOf(diskID string) (DiskView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	disk, exists := a.disks[diskID]
	if !exists {
		return DiskView{}, false
	}
	return disk.view, true
}

// DiskIDs lists every attached disk in attachment order.
func (a *WriteBackArena) DiskIDs() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.order...)
}

// Stage records one block extent, coalescing it with an adjacent or
// overlapping same-operation extent when one exists.
func (a *WriteBackArena) Stage(diskID, extentID string, start, blocks int64, op string) (StageResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	disk, exists := a.disks[diskID]
	if !exists {
		a.stats.Rejected++
		return StageResult{}, ErrDiskNotFound
	}
	if extentID == "" || start < 0 || blocks <= 0 || (op != OpRead && op != OpWrite) || !validExtentEnd(start, blocks) {
		a.stats.Rejected++
		return StageResult{}, ErrInvalidArgument
	}
	if _, exists := a.extents[extentID]; exists {
		a.stats.Rejected++
		return StageResult{}, ErrExtentExists
	}

	end := start + blocks
	current := disk.current
	gap := a.limits.MergeGap
	var target *extentEntry
	absorbed := make([]*extentEntry, 0, 2)
	visited := make([]*extentEntry, 0, 4)
	unionStart, unionEnd := start, end

	// Start one node before the merge window so an extent whose start is old
	// but whose tail reaches the new range is still examined. The walk stops as
	// soon as even the open merge gap cannot reach the current union.
	node := treapLowerBoundStart(disk.tree, subSat(start, gap))
	if node == nil {
		node = treapMax(disk.tree)
	} else if previous := treapPrev(node); previous != nil {
		node = previous
	}
	for node != nil {
		extent := node.entry
		visited = append(visited, extent)
		if extent.view.Start > addSat(unionEnd, gap) {
			break
		}
		if extent.view.Op == op {
			if extent.view.Start <= addSat(unionEnd, gap) && addSat(extentEnd(extent.view), gap) >= start {
				if target == nil {
					target = extent
				}
				absorbed = append(absorbed, extent)
				if extent.view.Start < unionStart {
					unionStart = extent.view.Start
				}
				if extentEnd(extent.view) > unionEnd {
					unionEnd = extentEnd(extent.view)
				}
			}
		}
		node = treapNext(node)
	}

	// A newly extended union can bridge another same-operation extent on its
	// left. Walk that short predecessor chain too, stopping once even the merge
	// gap cannot reach the current left edge.
	if len(visited) > 0 {
		for node = treapPrev(visited[0].node); node != nil; node = treapPrev(node) {
			extent := node.entry
			if addSat(extentEnd(extent.view), gap) < unionStart {
				break
			}
			visited = append(visited, extent)
			if extent.view.Op != op {
				continue
			}
			absorbed = append(absorbed, extent)
			if target == nil || extent.view.Start < target.view.Start {
				target = extent
			}
			if extent.view.Start < unionStart {
				unionStart = extent.view.Start
			}
		}
	}

	// A later same-operation extent can extend the union across an intervening
	// different-operation extent. Re-check the completed coverage before making
	// any mutation.
	for _, extent := range visited {
		if extent.view.Op != op && extent.view.Start < unionEnd && extentEnd(extent.view) > unionStart {
			a.stats.Rejected++
			return StageResult{}, ErrExtentConflict
		}
	}

	ticket := a.ticket
	mergedEntry := &extentEntry{
		view: ExtentView{
			ExtentID: extentID,
			DiskID:   disk.view.DiskID,
			Start:    start,
			Blocks:   blocks,
			Op:       op,
			Epoch:    current.epoch,
		},
		group: current,
	}

	if target == nil {
		if disk.staged >= a.limits.MaxExtents {
			a.stats.Rejected++
			return StageResult{}, ErrExtentCap
		}
		if blocks > a.limits.MaxDirtyBlocks-disk.stagedSize {
			a.stats.Rejected++
			return StageResult{}, ErrDirtyBudget
		}
		mergedEntry.view.State = ExtentStaged
		node = &extentNode{
			entry:    mergedEntry,
			priority: splitmix64(ticket),
		}
		mergedEntry.node = node
		disk.tree = treapInsert(disk.tree, node)
		current.count++
		current.dirtyBlocks += blocks
		disk.staged++
		disk.stagedSize += blocks
		disk.view.Extents++
		disk.view.DirtyBlocks += blocks
		a.stats.Extents++
		a.stats.Dirty++
		a.stats.Staged++
		a.stats.DirtyBlocks += blocks
		a.ticket++
		a.extents[extentID] = mergedEntry
		return StageResult{Extent: mergedEntry.view}, nil
	}

	covered := target.view.Blocks
	for _, extent := range absorbed {
		if extent != target {
			covered += extent.view.Blocks
		}
	}
	finalBlocks := unionEnd - unionStart
	delta := finalBlocks - covered
	if delta < 0 {
		delta = 0
	}
	if delta > a.limits.MaxDirtyBlocks-disk.stagedSize {
		a.stats.Rejected++
		return StageResult{}, ErrDirtyBudget
	}

	targetNode := target.node
	disk.tree = treapErase(disk.tree, targetNode)
	for _, extent := range absorbed {
		if extent == target {
			continue
		}
		if extent.node != nil {
			disk.tree = treapErase(disk.tree, extent.node)
			extent.node = nil
		}
		extent.view.State = ExtentMerged
		extent.view.MergedInto = target.view.ExtentID
	}

	target.view.Start = unionStart
	target.view.Blocks = finalBlocks
	target.node = targetNode
	disk.tree = treapInsert(disk.tree, targetNode)

	mergedEntry.view.State = ExtentMerged
	mergedEntry.view.MergedInto = target.view.ExtentID
	a.extents[extentID] = mergedEntry

	removed := len(absorbed) - 1
	current.count -= removed
	disk.staged -= removed
	disk.stagedSize += delta
	disk.view.Extents -= removed
	a.stats.Extents -= removed
	a.stats.Dirty -= removed
	disk.view.DirtyBlocks += delta
	current.dirtyBlocks += delta
	a.stats.DirtyBlocks += delta
	a.stats.Staged++
	a.stats.Coalesced++
	a.ticket++

	return StageResult{Extent: target.view, Coalesced: true, TargetID: target.view.ExtentID}, nil
}

// ExtentOf reports the public view of one extent.
func (a *WriteBackArena) ExtentOf(extentID string) (ExtentView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	extent, exists := a.extents[extentID]
	if !exists {
		return ExtentView{}, false
	}
	return extent.view, true
}

// ExtentsOf lists the live extents of one disk in start order.
func (a *WriteBackArena) ExtentsOf(diskID string) []ExtentView {
	a.mu.Lock()
	defer a.mu.Unlock()
	disk, exists := a.disks[diskID]
	if !exists {
		return nil
	}
	views := make([]ExtentView, 0, disk.view.Extents)
	for _, group := range disk.groups {
		for _, extent := range group.extents {
			if isLiveState(extent.view.State) {
				views = append(views, extent.view)
			}
		}
	}
	for _, extent := range treapInOrder(disk.tree) {
		if isLiveState(extent.view.State) {
			views = append(views, extent.view)
		}
	}
	sort.Slice(views, func(i, j int) bool {
		if views[i].Start != views[j].Start {
			return views[i].Start < views[j].Start
		}
		return views[i].ExtentID < views[j].ExtentID
	})
	return views
}

// DirtyBlocks reports how many blocks are staged on one disk.
func (a *WriteBackArena) DirtyBlocks(diskID string) (int64, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	disk, exists := a.disks[diskID]
	if !exists {
		return 0, false
	}
	return disk.view.DirtyBlocks, true
}

// DirtyExtents reports how many staged extents one disk holds.
func (a *WriteBackArena) DirtyExtents(diskID string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	disk, exists := a.disks[diskID]
	if !exists {
		return 0
	}
	return disk.view.Extents
}

// Watermark reports the durable block watermark of one disk.
func (a *WriteBackArena) Watermark(diskID string) (int64, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	disk, exists := a.disks[diskID]
	if !exists {
		return 0, false
	}
	return disk.view.Watermark, true
}

// validArenaConfig reports whether the bounds are usable.
func validArenaConfig(limits ArenaConfig) bool {
	return limits.MaxDisks > 0 &&
		limits.MaxExtents > 0 &&
		limits.MaxDirtyBlocks > 0 &&
		limits.MaxFlushBatch > 0 &&
		limits.MergeGap >= 0
}

const maxBlock = int64(^uint64(0) >> 1)

func validExtentEnd(start, blocks int64) bool {
	return start >= 0 && blocks > 0 && start <= maxBlock-blocks
}

func extentEnd(view ExtentView) int64 {
	return view.Start + view.Blocks
}

func addSat(value, delta int64) int64 {
	if delta <= 0 {
		return value
	}
	if value > maxBlock-delta {
		return maxBlock
	}
	return value + delta
}

func subSat(value, delta int64) int64 {
	if delta <= 0 {
		return value
	}
	if value < delta {
		return 0
	}
	return value - delta
}

func isLiveState(state string) bool {
	return state == ExtentStaged || state == ExtentInflight
}

func copyBatch(batch FlushBatch) FlushBatch {
	batch.Extents = append([]ExtentView(nil), batch.Extents...)
	return batch
}

func (a *WriteBackArena) nextBatchID() (string, uint64) {
	ticket := a.ticket
	a.ticket++
	return fmt.Sprintf("batch-%d", ticket), ticket
}
