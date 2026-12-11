package task

import (
	"encoding/json"
	"fmt"
)

// restoreArena validates a complete export and reconstructs an isolated arena
// instance. The caller can therefore replace the live arena atomically only
// after every cross-reference has been checked.
func restoreArena(data []byte) (*WriteBackArena, error) {
	if len(data) == 0 {
		return nil, ErrBadArena
	}
	var snapshot arenaSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil, ErrBadArena
	}
	if snapshot.Version != arenaSnapshotVersion || !validArenaConfig(snapshot.Limits) || snapshot.Ticket <= uint64(len(snapshot.Extents)) {
		return nil, ErrBadArena
	}
	if len(snapshot.Disks) > snapshot.Limits.MaxDisks {
		return nil, ErrBadArena
	}

	extents := make(map[string]*extentEntry, len(snapshot.Extents))
	canonicalDiskIDs := make(map[string]string, len(snapshot.Disks))
	for _, disk := range snapshot.Disks {
		canonicalDiskIDs[disk.View.DiskID] = disk.View.DiskID
	}
	for _, view := range snapshot.Extents {
		if !validExtentView(view) {
			return nil, ErrBadArena
		}
		if _, exists := extents[view.ExtentID]; exists {
			return nil, ErrBadArena
		}
		if canonical, exists := canonicalDiskIDs[view.DiskID]; exists {
			view.DiskID = canonical
		} else {
			canonicalDiskIDs[view.DiskID] = view.DiskID
			view.DiskID = canonicalDiskIDs[view.DiskID]
		}
		extents[view.ExtentID] = &extentEntry{view: view}
	}
	if err := validateMergedExtents(extents); err != nil {
		return nil, fmt.Errorf("merged extents: %w", err)
	}

	arena := &WriteBackArena{
		limits:  snapshot.Limits,
		ticket:  snapshot.Ticket,
		disks:   make(map[string]*diskEntry, len(snapshot.Disks)),
		extents: extents,
		batches: make(map[string]*flushBatchRecord, len(snapshot.Batches)),
		order:   make([]string, 0, len(snapshot.Disks)),
		stats:   snapshot.Stats,
	}
	groupByDiskEpoch := make(map[string]map[uint64]*epochGroup)
	groupsByExtent := make(map[string]*epochGroup, len(snapshot.Extents))

	for _, diskSnapshot := range snapshot.Disks {
		view := diskSnapshot.View
		if view.DiskID == "" || view.Epoch == 0 || view.Extents < 0 || view.DirtyBlocks < 0 || view.Watermark < 0 || view.Pending < 0 {
			return nil, ErrBadArena
		}
		if _, exists := arena.disks[view.DiskID]; exists {
			return nil, ErrBadArena
		}
		if len(diskSnapshot.Groups) == 0 {
			return nil, ErrBadArena
		}
		disk := &diskEntry{
			view:       view,
			barrier:    diskSnapshot.Barrier,
			barrierSet: diskSnapshot.BarrierSet,
			batchIDs:   append([]string(nil), diskSnapshot.BatchIDs...),
		}
		if disk.barrierSet {
			if disk.barrier.DiskID != view.DiskID || disk.barrier.Epoch != view.Epoch || disk.barrier.Extents < 0 || disk.barrier.Blocks < 0 {
				return nil, ErrBadArena
			}
		} else if disk.barrier != (Barrier{}) || view.Epoch != 1 {
			return nil, ErrBadArena
		}

		epochs := make(map[uint64]*epochGroup, len(diskSnapshot.Groups))
		var lastEpoch uint64
		for index, groupSnapshot := range diskSnapshot.Groups {
			if groupSnapshot.Epoch == 0 || (index > 0 && groupSnapshot.Epoch <= lastEpoch) {
				return nil, ErrBadArena
			}
			isCurrent := index == len(diskSnapshot.Groups)-1
			if groupSnapshot.Sealed == isCurrent {
				return nil, ErrBadArena
			}
			if isCurrent {
				if groupSnapshot.Epoch != view.Epoch || !groupSnapshot.Accounted || groupSnapshot.Next != 0 || groupSnapshot.Pending != 0 || groupSnapshot.Remaining != groupSnapshot.Count {
					return nil, ErrBadArena
				}
			} else if groupSnapshot.Epoch >= view.Epoch || groupSnapshot.Count != len(groupSnapshot.Extents) ||
				(groupSnapshot.Accounted && (groupSnapshot.Next != 0 || groupSnapshot.Pending != 0)) ||
				(!groupSnapshot.Accounted && groupSnapshot.Next == 0 && groupSnapshot.Pending == 0) {
				return nil, ErrBadArena
			}
			if groupSnapshot.Next < 0 || groupSnapshot.Next > len(groupSnapshot.Extents) || groupSnapshot.Pending < 0 || groupSnapshot.Remaining < 0 || groupSnapshot.Count < 0 || groupSnapshot.Blocks < 0 {
				return nil, ErrBadArena
			}
			group := &epochGroup{
				epoch:       groupSnapshot.Epoch,
				sealed:      groupSnapshot.Sealed,
				accounted:   groupSnapshot.Accounted,
				next:        groupSnapshot.Next,
				pending:     groupSnapshot.Pending,
				remaining:   groupSnapshot.Remaining,
				count:       groupSnapshot.Count,
				dirtyBlocks: groupSnapshot.Blocks,
				extents:     make([]*extentEntry, 0, len(groupSnapshot.Extents)),
			}
			for _, extentID := range groupSnapshot.Extents {
				extent, exists := extents[extentID]
				if !exists || extent.view.DiskID != view.DiskID || extent.view.Epoch != group.epoch {
					return nil, ErrBadArena
				}
				if _, seen := groupsByExtent[extentID]; seen {
					return nil, ErrBadArena
				}
				groupsByExtent[extentID] = group
				extent.group = group
				group.extents = append(group.extents, extent)
			}
			epochs[group.epoch] = group
			lastEpoch = group.epoch
			if isCurrent {
				disk.current = group
			} else {
				disk.groups = append(disk.groups, group)
			}
		}
		groupByDiskEpoch[view.DiskID] = epochs
		arena.disks[view.DiskID] = disk
		arena.order = append(arena.order, view.DiskID)
	}

	for _, disk := range arena.disks {
		for _, group := range append(append([]*epochGroup(nil), disk.groups...), disk.current) {
			if err := validateGroupStates(group, extents); err != nil {
				return nil, fmt.Errorf("group epoch %d: %w", group.epoch, err)
			}
		}
	}
	for extentID, extent := range extents {
		group, grouped := groupsByExtent[extentID]
		switch extent.view.State {
		case ExtentStaged, ExtentInflight:
			if !grouped || group == nil {
				return nil, ErrBadArena
			}
		case ExtentMerged:
			if grouped {
				return nil, ErrBadArena
			}
		case ExtentClean, ExtentDropped:
			if grouped && group == nil {
				return nil, ErrBadArena
			}
		}
	}

	batchMembership := make(map[string]string, len(snapshot.Batches))
	sequences := make(map[uint64]struct{}, len(snapshot.Batches))
	openByDisk := make(map[string]int)
	openByGroup := make(map[*epochGroup]int)
	for _, batchSnapshot := range snapshot.Batches {
		if batchSnapshot.Seq == 0 || batchSnapshot.Seq >= snapshot.Ticket {
			return nil, ErrBadArena
		}
		if _, exists := sequences[batchSnapshot.Seq]; exists {
			return nil, ErrBadArena
		}
		sequences[batchSnapshot.Seq] = struct{}{}
		if _, exists := arena.batches[batchSnapshot.Batch.BatchID]; exists {
			return nil, ErrBadArena
		}
		if err := validateBatch(batchSnapshot, arena, groupByDiskEpoch, extents, batchMembership); err != nil {
			return nil, fmt.Errorf("batch %s: %w", batchSnapshot.Batch.BatchID, err)
		}
		var group *epochGroup
		if !batchSnapshot.Closed {
			group = findGroup(groupByDiskEpoch, batchSnapshot.Batch.DiskID, batchSnapshot.Batch.Epoch)
		}
		record := &flushBatchRecord{
			batch:  copyBatch(batchSnapshot.Batch),
			closed: batchSnapshot.Closed,
			seq:    batchSnapshot.Seq,
			group:  group,
		}
		arena.batches[batchSnapshot.Batch.BatchID] = record
		if !batchSnapshot.Closed {
			openByDisk[batchSnapshot.Batch.DiskID]++
			if group != nil {
				openByGroup[group]++
			}
		}
	}
	for _, disk := range arena.disks {
		for _, group := range append(append([]*epochGroup(nil), disk.groups...), disk.current) {
			if group.pending != openByGroup[group] {
				return nil, fmt.Errorf("group epoch %d pending: %w", group.epoch, ErrBadArena)
			}
		}
	}

	listedBatches := make(map[string]struct{})
	listedByDisk := make(map[string]map[string]struct{}, len(snapshot.Disks))
	listedOpen := make(map[string]struct{})
	for _, diskSnapshot := range snapshot.Disks {
		disk := arena.disks[diskSnapshot.View.DiskID]
		listed := make(map[string]struct{}, len(diskSnapshot.BatchIDs))
		var lastSequence uint64
		for index, batchID := range diskSnapshot.BatchIDs {
			record, exists := arena.batches[batchID]
			if !exists || record.batch.DiskID != disk.view.DiskID {
				return nil, ErrBadArena
			}
			if _, duplicate := listedBatches[batchID]; duplicate {
				return nil, ErrBadArena
			}
			listedBatches[batchID] = struct{}{}
			listed[batchID] = struct{}{}
			if index > 0 && record.seq <= lastSequence {
				return nil, ErrBadArena
			}
			lastSequence = record.seq
			if !record.closed {
				listedOpen[batchID] = struct{}{}
			}
		}
		listedByDisk[disk.view.DiskID] = listed
	}
	for batchID, record := range arena.batches {
		if record.closed {
			continue
		}
		if _, listed := listedOpen[batchID]; !listed {
			return nil, fmt.Errorf("%w: open batch %s is not owned by an attached disk", ErrBadArena, batchID)
		}
	}

	orderMembership := make(map[string]struct{})
	for _, diskSnapshot := range snapshot.Disks {
		disk := arena.disks[diskSnapshot.View.DiskID]
		var lastSequence uint64
		for index, batchID := range diskSnapshot.BatchOrder {
			record, exists := arena.batches[batchID]
			if !exists || record.batch.DiskID != disk.view.DiskID {
				return nil, ErrBadArena
			}
			if _, duplicate := orderMembership[batchID]; duplicate {
				return nil, ErrBadArena
			}
			if _, listed := listedByDisk[disk.view.DiskID][batchID]; !listed {
				return nil, ErrBadArena
			}
			orderMembership[batchID] = struct{}{}
			if index > 0 && record.seq <= lastSequence {
				return nil, ErrBadArena
			}
			lastSequence = record.seq
			if index == 0 && record.closed {
				return nil, ErrBadArena
			}
		}
		disk.batchOrder = append([]string(nil), diskSnapshot.BatchOrder...)
		if openByDisk[disk.view.DiskID] != disk.view.Pending {
			return nil, ErrBadArena
		}
		expectedWatermark := int64(0)
		for _, batchID := range diskSnapshot.BatchIDs {
			record := arena.batches[batchID]
			if !record.closed {
				continue
			}
			if _, stillOrdered := orderMembership[batchID]; stillOrdered {
				continue
			}
			if record.batch.End > expectedWatermark {
				expectedWatermark = record.batch.End
			}
		}
		if disk.view.Watermark != expectedWatermark {
			return nil, ErrBadArena
		}
	}
	for batchID, record := range arena.batches {
		if !record.closed {
			if _, exists := orderMembership[batchID]; !exists {
				return nil, ErrBadArena
			}
		}
	}

	if err := validateCurrentState(arena, groupsByExtent, batchMembership); err != nil {
		return nil, fmt.Errorf("current state: %w", err)
	}
	if err := arena.rebuildCurrentTrees(); err != nil {
		return nil, fmt.Errorf("rebuild: %w", err)
	}
	return arena, nil
}

func validExtentView(view ExtentView) bool {
	if view.ExtentID == "" || view.DiskID == "" || !validExtentEnd(view.Start, view.Blocks) || view.Epoch == 0 {
		return false
	}
	if view.Op != OpRead && view.Op != OpWrite {
		return false
	}
	switch view.State {
	case ExtentStaged, ExtentInflight, ExtentClean, ExtentMerged, ExtentDropped:
	default:
		return false
	}
	if view.State == ExtentMerged {
		return view.MergedInto != "" && view.MergedInto != view.ExtentID
	}
	return view.MergedInto == ""
}

func validateMergedExtents(extents map[string]*extentEntry) error {
	state := make(map[string]uint8)
	for id, extent := range extents {
		if extent.view.State != ExtentMerged {
			continue
		}
		path := make([]string, 0, 4)
		current := id
		for {
			switch state[current] {
			case 2:
				for _, visited := range path {
					state[visited] = 2
				}
				current = ""
			case 1:
				return ErrBadArena
			default:
				state[current] = 1
				path = append(path, current)
				entry, exists := extents[current]
				if !exists {
					return ErrBadArena
				}
				target, exists := extents[entry.view.MergedInto]
				if !exists || target == entry || target.view.DiskID != entry.view.DiskID || target.view.Op != entry.view.Op {
					return ErrBadArena
				}
				if target.view.Start > entry.view.Start || extentEnd(target.view) < extentEnd(entry.view) {
					return ErrBadArena
				}
				if target.view.State != ExtentMerged {
					for _, visited := range path {
						state[visited] = 2
					}
					current = ""
				} else {
					current = target.view.ExtentID
				}
			}
			if current == "" {
				break
			}
		}
	}
	return nil
}

func validateGroupStates(group *epochGroup, extents map[string]*extentEntry) error {
	if group == nil {
		return ErrBadArena
	}
	staged := 0
	inflight := 0
	var stagedBlocks int64
	for index, extent := range group.extents {
		if index > 0 {
			previous := group.extents[index-1]
			if previous.view.Start > extent.view.Start || (previous.view.Start == extent.view.Start && previous.view.ExtentID >= extent.view.ExtentID) {
				return ErrBadArena
			}
			if extentEnd(previous.view) > extent.view.Start {
				return ErrBadArena
			}
		}
		if !group.sealed {
			if extent.view.State != ExtentStaged {
				return ErrBadArena
			}
		} else if index < group.next {
			if extent.view.State == ExtentStaged {
				return ErrBadArena
			}
		} else if extent.view.State != ExtentStaged && extent.view.State != ExtentDropped {
			return ErrBadArena
		}
		switch extent.view.State {
		case ExtentStaged:
			staged++
			next, ok := addChecked(stagedBlocks, extent.view.Blocks)
			if !ok {
				return ErrBadArena
			}
			stagedBlocks = next
		case ExtentInflight:
			inflight++
		}
	}
	if staged != group.remaining || stagedBlocks != group.dirtyBlocks || (group.pending > 0 && inflight == 0) || group.pending > inflight {
		return ErrBadArena
	}
	if group.sealed {
		if group.count != len(group.extents) {
			return ErrBadArena
		}
	} else if group.count != len(group.extents) || group.count != staged {
		return ErrBadArena
	}
	return nil
}

func validateBatch(snapshot batchSnapshot, arena *WriteBackArena, groups map[string]map[uint64]*epochGroup, extents map[string]*extentEntry, membership map[string]string) error {
	batch := snapshot.Batch
	if batch.BatchID == "" || batch.DiskID == "" || batch.Epoch == 0 || len(batch.Extents) == 0 || batch.Start < 0 || batch.End < batch.Start || batch.Blocks <= 0 {
		return ErrBadArena
	}
	disk, exists := arena.disks[batch.DiskID]
	if !exists && !snapshot.Closed {
		return ErrBadArena
	}
	start := int64(maxBlock)
	end := int64(0)
	var blocks int64
	for index, view := range batch.Extents {
		if index > 0 {
			previous := batch.Extents[index-1]
			if view.Start < previous.Start || extentEnd(previous) > view.Start {
				return ErrBadArena
			}
		}
		extent, exists := extents[view.ExtentID]
		if !exists || extent.view.DiskID != batch.DiskID || extent.view.Epoch != batch.Epoch ||
			extent.view.Start != view.Start || extent.view.Blocks != view.Blocks || extent.view.Op != view.Op || view.State != ExtentInflight {
			return ErrBadArena
		}
		if _, duplicate := membership[view.ExtentID]; duplicate {
			return ErrBadArena
		}
		membership[view.ExtentID] = batch.BatchID
		if snapshot.Closed {
			if extent.view.State != ExtentClean {
				return ErrBadArena
			}
		} else if extent.view.State != ExtentInflight {
			return ErrBadArena
		}
		if view.Start < start {
			start = view.Start
		}
		if extentEnd(view) > end {
			end = extentEnd(view)
		}
		next, ok := addChecked(blocks, view.Blocks)
		if !ok {
			return ErrBadArena
		}
		blocks = next
	}
	if start != batch.Start || end != batch.End || blocks != batch.Blocks {
		return ErrBadArena
	}
	group := findGroup(groups, batch.DiskID, batch.Epoch)
	if !snapshot.Closed {
		if group == nil || !group.sealed || disk.view.Epoch <= batch.Epoch {
			return ErrBadArena
		}
	}
	return nil
}

func findGroup(groups map[string]map[uint64]*epochGroup, diskID string, epoch uint64) *epochGroup {
	if byEpoch, exists := groups[diskID]; exists {
		return byEpoch[epoch]
	}
	return nil
}

func validateCurrentState(arena *WriteBackArena, groups map[string]*epochGroup, batchMembership map[string]string) error {
	live := 0
	dirty := 0
	inflight := 0
	merged := 0
	clean := 0
	dropped := 0
	var dirtyBlocks int64
	var cleanBlocks int64
	perDiskStaged := make(map[string]int)
	perDiskBlocks := make(map[string]int64)
	perDiskAccounted := make(map[string]int)
	perDiskAccountedBlocks := make(map[string]int64)
	perDiskInflight := make(map[string]int)
	for extentID, extent := range arena.extents {
		switch extent.view.State {
		case ExtentStaged:
			live++
			dirty++
			next, ok := addChecked(dirtyBlocks, extent.view.Blocks)
			if !ok {
				return ErrBadArena
			}
			dirtyBlocks = next
			perDiskStaged[extent.view.DiskID]++
			next, ok = addChecked(perDiskBlocks[extent.view.DiskID], extent.view.Blocks)
			if !ok {
				return ErrBadArena
			}
			perDiskBlocks[extent.view.DiskID] = next
			group, exists := groups[extentID]
			if !exists || group == nil {
				return fmt.Errorf("%w: staged extent %s has no group", ErrBadArena, extentID)
			}
			if group.accounted {
				perDiskAccounted[extent.view.DiskID]++
				next, ok = addChecked(perDiskAccountedBlocks[extent.view.DiskID], extent.view.Blocks)
				if !ok {
					return ErrBadArena
				}
				perDiskAccountedBlocks[extent.view.DiskID] = next
			}
		case ExtentInflight:
			live++
			inflight++
			perDiskInflight[extent.view.DiskID]++
			if _, exists := batchMembership[extentID]; !exists {
				return fmt.Errorf("%w: inflight extent %s has no batch", ErrBadArena, extentID)
			}
		case ExtentClean:
			if _, exists := batchMembership[extentID]; !exists {
				return fmt.Errorf("%w: clean extent %s has no batch", ErrBadArena, extentID)
			}
			clean++
			next, ok := addChecked(cleanBlocks, extent.view.Blocks)
			if !ok {
				return ErrBadArena
			}
			cleanBlocks = next
		case ExtentMerged:
			merged++
		case ExtentDropped:
			dropped++
		default:
			return fmt.Errorf("%w: extent %s has state %s", ErrBadArena, extentID, extent.view.State)
		}
	}
	stats := arena.stats
	if stats.Disks != len(arena.disks) || stats.Staged != int64(len(arena.extents)) || stats.Coalesced < 0 || stats.Coalesced > stats.Staged ||
		stats.Clean != int64(clean) || stats.Dropped != int64(dropped) || stats.Extents != live || stats.Dirty != dirty ||
		stats.Inflight != inflight || stats.Batches != int64(len(arena.batches)) || stats.DirtyBlocks != dirtyBlocks ||
		stats.CleanBlocks != cleanBlocks || stats.Barriers < 0 || stats.Rejected < 0 {
		return fmt.Errorf("%w: stats=%+v live=%d dirty=%d inflight=%d dirtyBlocks=%d cleanBlocks=%d merged=%d clean=%d dropped=%d", ErrBadArena, stats, live, dirty, inflight, dirtyBlocks, cleanBlocks, merged, clean, dropped)
	}
	remainingBarriers := uint64(stats.Barriers)
	for _, disk := range arena.disks {
		seals := disk.view.Epoch - 1
		if seals > remainingBarriers {
			return ErrBadArena
		}
		remainingBarriers -= seals
	}
	for _, disk := range arena.disks {
		disk.staged = perDiskStaged[disk.view.DiskID]
		disk.stagedSize = perDiskBlocks[disk.view.DiskID]
		if disk.view.Extents != perDiskAccounted[disk.view.DiskID] || disk.view.DirtyBlocks != perDiskAccountedBlocks[disk.view.DiskID] {
			return fmt.Errorf("%w: disk %s view=%+v accounted=%d/%d", ErrBadArena, disk.view.DiskID, disk.view, perDiskAccounted[disk.view.DiskID], perDiskAccountedBlocks[disk.view.DiskID])
		}
		if disk.staged > arena.limits.MaxExtents || disk.stagedSize > arena.limits.MaxDirtyBlocks {
			return fmt.Errorf("%w: disk %s staged=%d/%d limits=%+v", ErrBadArena, disk.view.DiskID, disk.staged, disk.stagedSize, arena.limits)
		}
	}
	return nil
}

func addChecked(left, right int64) (int64, bool) {
	if right < 0 || left > maxBlock-right {
		return 0, false
	}
	return left + right, true
}

func (a *WriteBackArena) rebuildCurrentTrees() error {
	counter := a.ticket
	for _, diskID := range a.order {
		disk := a.disks[diskID]
		if disk.current == nil {
			return ErrBadArena
		}
		for _, extent := range disk.current.extents {
			counter++
			node := &extentNode{
				entry:    extent,
				priority: splitmix64(counter),
			}
			extent.node = node
			disk.tree = treapInsert(disk.tree, node)
		}
	}
	return nil
}
