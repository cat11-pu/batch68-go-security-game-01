package task

import "encoding/json"

// EpochOf reports the current barrier epoch of one disk.
func (a *WriteBackArena) EpochOf(diskID string) (uint64, bool) {
	return 0, false
}

// SealBarrier closes the current epoch of one disk. The dirty extents staged
// under that epoch become the sealed group that a later flush must drain.
func (a *WriteBackArena) SealBarrier(diskID string) (Barrier, error) {
	return Barrier{}, errNotImplemented
}

// BarrierOf reports the last barrier captured for one disk.
func (a *WriteBackArena) BarrierOf(diskID string) (Barrier, bool) {
	return Barrier{}, false
}

// Flush hands up to max extents of the oldest sealed group to one disk in
// start order. Only extents from an earlier epoch than the current one are
// eligible.
func (a *WriteBackArena) Flush(diskID string, max int) (FlushBatch, error) {
	return FlushBatch{}, errNotImplemented
}

// AckFlush settles one flushed batch, marks its extents clean and advances the
// disk watermark.
func (a *WriteBackArena) AckFlush(batchID string) (FlushBatch, error) {
	return FlushBatch{}, errNotImplemented
}

// Drop discards one staged extent that has not entered a flush batch.
func (a *WriteBackArena) Drop(extentID string) (ExtentView, error) {
	return ExtentView{}, errNotImplemented
}

// BatchOf reports one flush batch.
func (a *WriteBackArena) BatchOf(batchID string) (FlushBatch, bool) {
	return FlushBatch{}, false
}

// PendingBatches reports how many flushed batches on one disk are still
// waiting for acknowledgement.
func (a *WriteBackArena) PendingBatches(diskID string) int {
	return 0
}

// CleanBlocks reports how many blocks are durable on one disk.
func (a *WriteBackArena) CleanBlocks(diskID string) (int64, bool) {
	return 0, false
}

// Stats reports the counters of the arena.
func (a *WriteBackArena) Stats() ArenaStats {
	return ArenaStats{}
}

// ExportArena exports disks, extents, barriers, batches and counters as an
// opaque byte string.
func (a *WriteBackArena) ExportArena() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadArena replaces the whole arena state with an export after validating the
// complete payload. A malformed payload leaves the arena untouched.
func (a *WriteBackArena) LoadArena(data []byte) error {
	return errNotImplemented
}

// arenaSnapshot is the internal form sealed inside the opaque arena export. It
// carries barrier epochs and extent order so a loaded arena flushes the same
// groups.
type arenaSnapshot struct {
	Limits  ArenaConfig
	Ticket  uint64
	Disks   []diskSnapshot
	Extents []ExtentView
	Batches []FlushBatch
	Stats   ArenaStats
}

// diskSnapshot is the serialized state of one disk.
type diskSnapshot struct {
	View    DiskView
	Barrier Barrier
	Dirty   []string
}

// marshalArenaSnapshot encodes the payload that ExportArena seals into its
// opaque envelope.
func marshalArenaSnapshot(snap arenaSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}
