package task

import (
	"encoding/json"
	"sort"
)

// EpochOf reports the current barrier epoch of one disk.
func (a *WriteBackArena) EpochOf(diskID string) (uint64, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	disk, exists := a.disks[diskID]
	if !exists {
		return 0, false
	}
	return disk.view.Epoch, true
}

// SealBarrier closes the current epoch of one disk. The dirty extents staged
// under that epoch become the sealed group that a later flush must drain.
func (a *WriteBackArena) SealBarrier(diskID string) (Barrier, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	disk, exists := a.disks[diskID]
	if !exists {
		a.stats.Rejected++
		return Barrier{}, ErrDiskNotFound
	}
	current := disk.current
	if current == nil || current.count == 0 {
		a.stats.Rejected++
		return Barrier{}, ErrEmptyBarrier
	}

	current.extents = treapInOrder(disk.tree)
	current.count = len(current.extents)
	current.remaining = current.count
	current.next = 0
	current.pending = 0
	current.sealed = true
	for _, extent := range current.extents {
		extent.node = nil
	}
	disk.tree = nil
	disk.groups = append(disk.groups, current)

	barrier := Barrier{
		DiskID:  diskID,
		Epoch:   current.epoch + 1,
		Extents: current.count,
		Blocks:  current.dirtyBlocks,
	}
	disk.current = &epochGroup{epoch: barrier.Epoch, accounted: true}
	disk.view.Epoch = barrier.Epoch
	disk.barrier = barrier
	disk.barrierSet = true
	a.stats.Barriers++
	return barrier, nil
}

// BarrierOf reports the last barrier captured for one disk.
func (a *WriteBackArena) BarrierOf(diskID string) (Barrier, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	disk, exists := a.disks[diskID]
	if !exists || !disk.barrierSet {
		return Barrier{}, false
	}
	return disk.barrier, true
}

// Flush hands up to max extents of the oldest sealed group to one disk in
// start order. Only extents from an earlier epoch than the current one are
// eligible.
func (a *WriteBackArena) Flush(diskID string, max int) (FlushBatch, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	disk, exists := a.disks[diskID]
	if !exists {
		a.stats.Rejected++
		return FlushBatch{}, ErrDiskNotFound
	}
	if max <= 0 || max > a.limits.MaxFlushBatch {
		a.stats.Rejected++
		return FlushBatch{}, ErrFlushBatch
	}
	if len(disk.groups) == 0 || disk.groups[0].remaining == 0 {
		a.stats.Rejected++
		return FlushBatch{}, ErrNoSealedGroup
	}

	group := disk.groups[0]
	if group.accounted {
		disk.view.Extents -= group.remaining
		disk.view.DirtyBlocks -= group.dirtyBlocks
		group.accounted = false
	}
	selected := make([]*extentEntry, 0, minInt(max, group.remaining))
	for group.next < len(group.extents) && len(selected) < max {
		extent := group.extents[group.next]
		group.next++
		if extent.view.State != ExtentStaged {
			continue
		}
		selected = append(selected, extent)
	}
	if len(selected) == 0 {
		pruneSealedGroups(disk)
		a.stats.Rejected++
		return FlushBatch{}, ErrNoSealedGroup
	}

	batchID, sequence := a.nextBatchID()
	batch := FlushBatch{
		BatchID: batchID,
		DiskID:  diskID,
		Epoch:   group.epoch,
		Extents: make([]ExtentView, 0, len(selected)),
		Start:   selected[0].view.Start,
		End:     extentEnd(selected[0].view),
		Blocks:  0,
	}
	for _, extent := range selected {
		extent.view.State = ExtentInflight
		extent.node = nil
		if extent.view.Start < batch.Start {
			batch.Start = extent.view.Start
		}
		if end := extentEnd(extent.view); end > batch.End {
			batch.End = end
		}
		batch.Blocks += extent.view.Blocks
		batch.Extents = append(batch.Extents, extent.view)

		disk.staged--
		disk.stagedSize -= extent.view.Blocks
		group.dirtyBlocks -= extent.view.Blocks
		group.remaining--
		a.stats.Dirty--
		a.stats.DirtyBlocks -= extent.view.Blocks
		a.stats.Inflight++
	}
	group.pending++
	disk.view.Pending++
	a.stats.Batches++
	record := &flushBatchRecord{
		batch: batch,
		seq:   sequence,
		group: group,
	}
	a.batches[batchID] = record
	disk.batchOrder = append(disk.batchOrder, batchID)
	disk.batchIDs = append(disk.batchIDs, batchID)
	return copyBatch(batch), nil
}

// AckFlush settles one flushed batch, marks its extents clean and advances the
// disk watermark.
func (a *WriteBackArena) AckFlush(batchID string) (FlushBatch, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	record, exists := a.batches[batchID]
	if !exists {
		a.stats.Rejected++
		return FlushBatch{}, ErrBatchNotFound
	}
	if record.closed {
		a.stats.Rejected++
		return FlushBatch{}, ErrBatchClosed
	}
	disk, exists := a.disks[record.batch.DiskID]
	if !exists {
		a.stats.Rejected++
		return FlushBatch{}, ErrDiskNotFound
	}

	record.closed = true
	if record.group != nil && record.group.pending > 0 {
		record.group.pending--
	}
	if disk.view.Pending > 0 {
		disk.view.Pending--
	}
	for _, view := range record.batch.Extents {
		extent, exists := a.extents[view.ExtentID]
		if !exists || extent.view.State != ExtentInflight {
			continue
		}
		extent.view.State = ExtentClean
		a.stats.Inflight--
		a.stats.Extents--
		a.stats.Clean++
		a.stats.CleanBlocks += extent.view.Blocks
	}

	// Watermark advances only across a contiguous acknowledged prefix. A late
	// acknowledgement stays queued until every older batch has landed.
	for len(disk.batchOrder) > 0 {
		front := a.batches[disk.batchOrder[0]]
		if front == nil || !front.closed {
			break
		}
		if front.batch.End > disk.view.Watermark {
			disk.view.Watermark = front.batch.End
		}
		disk.batchOrder[0] = ""
		disk.batchOrder = disk.batchOrder[1:]
	}
	pruneSealedGroups(disk)
	return copyBatch(record.batch), nil
}

// Drop discards one staged extent that has not entered a flush batch.
func (a *WriteBackArena) Drop(extentID string) (ExtentView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	extent, exists := a.extents[extentID]
	if !exists {
		a.stats.Rejected++
		return ExtentView{}, ErrExtentNotFound
	}
	switch extent.view.State {
	case ExtentInflight:
		a.stats.Rejected++
		return ExtentView{}, ErrExtentInflight
	case ExtentClean, ExtentDropped:
		a.stats.Rejected++
		return ExtentView{}, ErrExtentClosed
	case ExtentMerged:
		a.stats.Rejected++
		return ExtentView{}, ErrExtentMerged
	}

	disk, exists := a.disks[extent.view.DiskID]
	if !exists {
		a.stats.Rejected++
		return ExtentView{}, ErrDiskNotFound
	}
	group := extent.group
	if group != nil {
		if extent.node != nil {
			disk.tree = treapErase(disk.tree, extent.node)
			extent.node = nil
		}
		if group.sealed {
			group.remaining--
		} else {
			group.count--
		}
		group.dirtyBlocks -= extent.view.Blocks
	}

	extent.view.State = ExtentDropped
	disk.staged--
	disk.stagedSize -= extent.view.Blocks
	if group != nil && group.accounted {
		disk.view.Extents--
		disk.view.DirtyBlocks -= extent.view.Blocks
	}
	a.stats.Extents--
	a.stats.Dirty--
	a.stats.Dropped++
	a.stats.DirtyBlocks -= extent.view.Blocks
	if group != nil && group.sealed {
		pruneSealedGroups(disk)
	}
	return extent.view, nil
}

// BatchOf reports one flush batch.
func (a *WriteBackArena) BatchOf(batchID string) (FlushBatch, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	record, exists := a.batches[batchID]
	if !exists {
		return FlushBatch{}, false
	}
	return copyBatch(record.batch), true
}

// PendingBatches reports how many flushed batches on one disk are still
// waiting for acknowledgement.
func (a *WriteBackArena) PendingBatches(diskID string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	disk, exists := a.disks[diskID]
	if !exists {
		return 0
	}
	return disk.view.Pending
}

// CleanBlocks reports how many blocks are durable on one disk.
func (a *WriteBackArena) CleanBlocks(diskID string) (int64, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	disk, exists := a.disks[diskID]
	if !exists {
		return 0, false
	}
	return disk.view.Watermark, true
}

// Stats reports the counters of the arena.
func (a *WriteBackArena) Stats() ArenaStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// ExportArena exports disks, extents, barriers, batches and counters as an
// opaque byte string.
func (a *WriteBackArena) ExportArena() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return marshalArenaSnapshot(snapshotLocked(a))
}

// LoadArena replaces the whole arena state with an export after validating the
// complete payload. A malformed payload leaves the arena untouched.
func (a *WriteBackArena) LoadArena(data []byte) error {
	loaded, err := restoreArena(data)
	if err != nil {
		return ErrBadArena
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.limits = loaded.limits
	a.ticket = loaded.ticket
	a.disks = loaded.disks
	a.extents = loaded.extents
	a.batches = loaded.batches
	a.order = loaded.order
	a.stats = loaded.stats
	return nil
}

// arenaSnapshot is the internal form sealed inside the opaque arena export. It
// carries barrier epochs and extent order so a loaded arena flushes the same
// groups.
type arenaSnapshot struct {
	Version int
	Limits  ArenaConfig
	Ticket  uint64
	Disks   []diskSnapshot
	Extents []ExtentView
	Batches []batchSnapshot
	Stats   ArenaStats
}

// diskSnapshot is the serialized state of one disk.
type diskSnapshot struct {
	View       DiskView
	Barrier    Barrier
	BarrierSet bool
	Groups     []groupSnapshot
	BatchOrder []string
	BatchIDs   []string
}

// groupSnapshot preserves the start order and dispatch cursor of one epoch.
type groupSnapshot struct {
	Epoch     uint64
	Sealed    bool
	Accounted bool
	Extents   []string
	Next      int
	Pending   int
	Remaining int
	Count     int
	Blocks    int64
}

// batchSnapshot keeps settlement information that is not in FlushBatch.
type batchSnapshot struct {
	Batch  FlushBatch
	Closed bool
	Seq    uint64
}

const arenaSnapshotVersion = 1

func snapshotLocked(a *WriteBackArena) arenaSnapshot {
	snapshot := arenaSnapshot{
		Version: arenaSnapshotVersion,
		Limits:  a.limits,
		Ticket:  a.ticket,
		Disks:   make([]diskSnapshot, 0, len(a.order)),
		Extents: make([]ExtentView, 0, len(a.extents)),
		Batches: make([]batchSnapshot, 0, len(a.batches)),
		Stats:   a.stats,
	}

	for _, diskID := range a.order {
		disk := a.disks[diskID]
		ds := diskSnapshot{
			View:       disk.view,
			Barrier:    disk.barrier,
			BarrierSet: disk.barrierSet,
			Groups:     make([]groupSnapshot, 0, len(disk.groups)+1),
			BatchOrder: append([]string(nil), disk.batchOrder...),
			BatchIDs:   append([]string(nil), disk.batchIDs...),
		}
		for _, group := range disk.groups {
			ds.Groups = append(ds.Groups, snapshotGroup(group, false))
		}
		ds.Groups = append(ds.Groups, snapshotCurrentGroup(disk))
		snapshot.Disks = append(snapshot.Disks, ds)
	}

	extentIDs := make([]string, 0, len(a.extents))
	for extentID := range a.extents {
		extentIDs = append(extentIDs, extentID)
	}
	sort.Strings(extentIDs)
	for _, extentID := range extentIDs {
		snapshot.Extents = append(snapshot.Extents, a.extents[extentID].view)
	}

	records := make([]*flushBatchRecord, 0, len(a.batches))
	for _, record := range a.batches {
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].seq < records[j].seq })
	for _, record := range records {
		snapshot.Batches = append(snapshot.Batches, batchSnapshot{
			Batch:  copyBatch(record.batch),
			Closed: record.closed,
			Seq:    record.seq,
		})
	}
	return snapshot
}

func snapshotGroup(group *epochGroup, current bool) groupSnapshot {
	if group == nil {
		return groupSnapshot{}
	}
	extentIDs := make([]string, 0, len(group.extents))
	for _, extent := range group.extents {
		extentIDs = append(extentIDs, extent.view.ExtentID)
	}
	if current {
		return groupSnapshot{
			Epoch:     group.epoch,
			Sealed:    false,
			Accounted: true,
			Extents:   extentIDs,
			Remaining: group.count,
			Count:     group.count,
			Blocks:    group.dirtyBlocks,
		}
	}
	return groupSnapshot{
		Epoch:     group.epoch,
		Sealed:    true,
		Accounted: group.accounted,
		Extents:   extentIDs,
		Next:      group.next,
		Pending:   group.pending,
		Remaining: group.remaining,
		Count:     group.count,
		Blocks:    group.dirtyBlocks,
	}
}

func snapshotCurrentGroup(disk *diskEntry) groupSnapshot {
	if disk.current == nil {
		return groupSnapshot{}
	}
	entries := treapInOrder(disk.tree)
	extentIDs := make([]string, 0, len(entries))
	for _, extent := range entries {
		extentIDs = append(extentIDs, extent.view.ExtentID)
	}
	return groupSnapshot{
		Epoch:     disk.current.epoch,
		Sealed:    false,
		Accounted: true,
		Extents:   extentIDs,
		Remaining: disk.current.count,
		Count:     disk.current.count,
		Blocks:    disk.current.dirtyBlocks,
	}
}

// marshalArenaSnapshot encodes the payload that ExportArena seals into its
// opaque envelope.
func marshalArenaSnapshot(snap arenaSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

func pruneSealedGroups(disk *diskEntry) {
	for len(disk.groups) > 0 {
		group := disk.groups[0]
		if group.pending != 0 || group.remaining != 0 {
			break
		}
		disk.groups[0] = nil
		disk.groups = disk.groups[1:]
	}
	if len(disk.groups) == 0 {
		disk.groups = nil
	}
}

func minInt(left, right int) int {
	if left < right {
		return left
	}
	return right
}
