package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"sync"
)

// Errors reported by the uniform upload arena.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrInvalidLimits   = errors.New("invalid limits")
	ErrBadLedger       = errors.New("malformed ledger")
	ErrBatchMissing    = errors.New("batch not found")
	ErrBatchStale      = errors.New("batch rolled back")
	ErrBatchClosed     = errors.New("batch not open")
	ErrBatchNotSealed  = errors.New("current batch not sealed")
	ErrTicketMissing   = errors.New("ticket not found")
	ErrTicketPending   = errors.New("ticket not published yet")
	ErrTicketPublished = errors.New("ticket already published")
	ErrPayloadOverrun  = errors.New("payload exceeds reservation")
	ErrTicketCap       = errors.New("ticket capacity exhausted")
	ErrBudgetExceeded  = errors.New("arena budget exceeded")
	ErrPinMissing      = errors.New("pin token not found")
)

// Ticket states.
const (
	TicketReserved  = "reserved"
	TicketPublished = "published"
	TicketSealed    = "sealed"
)

// Batch states.
const (
	BatchOpen   = "open"
	BatchSealed = "sealed"
)

const (
	ledgerFormat  = "gsb-uniform-arena-ledger"
	ledgerVersion = 1
)

type ticketRecordState uint8

const (
	recordReserved ticketRecordState = iota + 1
	recordPublished
	recordSealed
)

// ArenaLimits bounds one uniform upload arena. MaxScanPerReserve is the
// number of ticket records one reservation may inspect.
type ArenaLimits struct {
	MaxBatchBytes     int64
	MaxTickets        int
	MaxArenaBytes     int64
	MaxScanPerReserve int
}

// Ticket is the externally visible state of one reservation.
type Ticket struct {
	ID       uint64
	Batch    uint64
	Offset   int64
	Reserved int
	Bytes    int
	State    string
}

// Record is one published slice of a batch.
type Record struct {
	TicketID uint64
	Batch    uint64
	Offset   int64
	Bytes    int
}

// BatchView is the externally visible state of one batch.
type BatchView struct {
	Batch   uint64
	State   string
	Tickets int
	Bytes   int64
	Pins    int
}

// PinToken keeps one batch alive across rotations.
type PinToken struct {
	Batch uint64
	Token uint64
}

// ArenaCounters counts the activity of one arena.
type ArenaCounters struct {
	Opens      int64 `json:"opens"`
	Reserves   int64 `json:"reserves"`
	Publishes  int64 `json:"publishes"`
	Drops      int64 `json:"drops"`
	Seals      int64 `json:"seals"`
	Reclaims   int64 `json:"reclaims"`
	Pins       int64 `json:"pins"`
	Unpins     int64 `json:"unpins"`
	Rejected   int64 `json:"rejected"`
	Stale      int64 `json:"stale"`
	InUseBytes int64 `json:"in_use_bytes"`
	FreeBytes  int64 `json:"free_bytes"`
	Tickets    int   `json:"tickets"`
	Scans      int64 `json:"scans"`
}

type ticketRecord struct {
	Batch     uint64
	Offset    int64
	Reserved  int64
	Published int64
	State     ticketRecordState
}

// batchRow keeps the reservations of one batch.
type batchRow struct {
	view       BatchView
	nextOffset int64
	ticketIDs  []uint64
	pinTokens  map[uint64]struct{}
}

// UniformArena tracks per-batch uniform reservations, their published payload
// bytes and the arena-wide byte budget.
type UniformArena struct {
	limits       ArenaLimits
	mu           sync.Mutex
	batches      map[uint64]*batchRow
	knownBatches map[uint64]struct{}
	ticketIndex  map[uint64]*ticketRecord
	pinIndex     map[uint64]uint64
	frontier     uint64
	ticketSeq    uint64
	pinSeq       uint64
	inUse        int64
	counters     ArenaCounters
	loadedLedger bool
}

type ledgerDocument struct {
	Format       string        `json:"format"`
	Version      int           `json:"version"`
	Limits       ArenaLimits   `json:"limits"`
	Frontier     uint64        `json:"frontier"`
	TicketSeq    uint64        `json:"ticket_seq"`
	PinSeq       uint64        `json:"pin_seq"`
	InUseBytes   int64         `json:"in_use_bytes"`
	Counters     ArenaCounters `json:"counters"`
	KnownBatches []uint64      `json:"known_batches,omitempty"`
	Batches      []ledgerBatch `json:"batches"`
}

type ledgerBatch struct {
	Batch      uint64         `json:"batch"`
	State      string         `json:"state"`
	NextOffset int64          `json:"next_offset"`
	UsedBytes  int64          `json:"used_bytes"`
	Tickets    []ledgerTicket `json:"tickets"`
	Pins       []PinToken     `json:"pins"`
}

type ledgerTicket struct {
	ID        uint64 `json:"id"`
	Batch     uint64 `json:"batch"`
	Offset    int64  `json:"offset"`
	Reserved  int64  `json:"reserved"`
	Published int64  `json:"published"`
	State     string `json:"state"`
}

// NewUniformArena builds an empty arena with the given bounds.
func NewUniformArena(limits ArenaLimits) *UniformArena {
	return &UniformArena{
		limits:       limits,
		batches:      make(map[uint64]*batchRow),
		knownBatches: make(map[uint64]struct{}),
		ticketIndex:  make(map[uint64]*ticketRecord),
		pinIndex:     make(map[uint64]uint64),
	}
}

func validLimits(limits ArenaLimits) bool {
	return limits.MaxBatchBytes > 0 &&
		limits.MaxTickets > 0 &&
		limits.MaxArenaBytes > 0 &&
		limits.MaxScanPerReserve > 0
}

func ticketStateString(state ticketRecordState) string {
	switch state {
	case recordReserved:
		return TicketReserved
	case recordPublished:
		return TicketPublished
	case recordSealed:
		return TicketSealed
	default:
		return ""
	}
}

func ticketStateFromWire(state string) (ticketRecordState, bool) {
	switch state {
	case TicketReserved:
		return recordReserved, true
	case TicketPublished:
		return recordPublished, true
	case TicketSealed:
		return recordSealed, true
	default:
		return 0, false
	}
}

func badLedger(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBadLedger, fmt.Sprintf(format, args...))
}

func newBatchRow(batch uint64) *batchRow {
	return &batchRow{
		view: BatchView{
			Batch: batch,
			State: BatchOpen,
		},
		pinTokens: make(map[uint64]struct{}),
	}
}

func (a *UniformArena) rejectLocked(err error) error {
	a.counters.Rejected++
	return err
}

func (a *UniformArena) rejectStaleLocked(err error) error {
	a.counters.Stale++
	a.counters.Rejected++
	return err
}

func (a *UniformArena) currentCountersLocked() ArenaCounters {
	counters := a.counters
	counters.InUseBytes = a.inUse
	counters.FreeBytes = a.limits.MaxArenaBytes - a.inUse
	if !a.loadedLedger {
		counters.Tickets = len(a.ticketIndex)
	}
	return counters
}

func (a *UniformArena) ticketViewLocked(id uint64, record *ticketRecord) Ticket {
	return Ticket{
		ID:       id,
		Batch:    record.Batch,
		Offset:   record.Offset,
		Reserved: int(record.Reserved),
		Bytes:    int(record.Published),
		State:    ticketStateString(record.State),
	}
}

func (a *UniformArena) classifyBatchLocked(batch uint64) (*batchRow, error) {
	row, ok := a.batches[batch]
	if !ok {
		if _, known := a.knownBatches[batch]; known {
			return nil, a.rejectStaleLocked(fmt.Errorf("%w: batch %d", ErrBatchStale, batch))
		}
		return nil, a.rejectLocked(fmt.Errorf("%w: batch %d", ErrBatchMissing, batch))
	}
	if row.view.State != BatchOpen {
		return nil, a.rejectLocked(fmt.Errorf("%w: batch %d", ErrBatchClosed, batch))
	}
	return row, nil
}

func (a *UniformArena) reclaimBatchLocked(batch uint64, row *batchRow) {
	for _, ticketID := range row.ticketIDs {
		delete(a.ticketIndex, ticketID)
	}
	for token := range row.pinTokens {
		delete(a.pinIndex, token)
	}
	a.inUse -= row.view.Bytes
	a.counters.Tickets -= row.view.Tickets
	delete(a.batches, batch)
}

// Limits returns the bounds the arena was built with.
func (a *UniformArena) Limits() ArenaLimits {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.limits
}

// Rebind replaces the arena bounds without discarding live batches.
func (a *UniformArena) Rebind(limits ArenaLimits) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validLimits(limits) {
		return ErrInvalidLimits
	}
	if limits.MaxArenaBytes < a.inUse {
		return a.rejectLocked(fmt.Errorf("%w: new arena budget %d is below in-use %d", ErrBudgetExceeded, limits.MaxArenaBytes, a.inUse))
	}
	for _, row := range a.batches {
		if row.view.Bytes > limits.MaxBatchBytes {
			return a.rejectLocked(fmt.Errorf("%w: batch %d bytes %d exceed new batch limit %d", ErrBudgetExceeded, row.view.Batch, row.view.Bytes, limits.MaxBatchBytes))
		}
		if row.view.Tickets > limits.MaxTickets {
			return a.rejectLocked(fmt.Errorf("%w: batch %d tickets %d exceed new ticket limit %d", ErrTicketCap, row.view.Batch, row.view.Tickets, limits.MaxTickets))
		}
	}
	a.limits = limits
	return nil
}

// Rotate advances the batch frontier and reclaims sealed batches that are no
// longer pinned.
func (a *UniformArena) Rotate(toBatch uint64) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if toBatch == 0 {
		return 0, a.rejectLocked(fmt.Errorf("%w: batch number must be positive", ErrInvalidArgument))
	}
	if toBatch <= a.frontier {
		return 0, a.rejectStaleLocked(fmt.Errorf("%w: rotate to %d from frontier %d", ErrBatchStale, toBatch, a.frontier))
	}
	if a.frontier != 0 {
		current := a.batches[a.frontier]
		if current == nil {
			return 0, a.rejectLocked(fmt.Errorf("%w: frontier batch %d", ErrBatchMissing, a.frontier))
		}
		if current.view.State != BatchSealed {
			return 0, a.rejectLocked(fmt.Errorf("%w: frontier batch %d", ErrBatchNotSealed, a.frontier))
		}
	}

	reclaimed := 0
	for batchID, row := range a.batches {
		if row.view.State == BatchSealed && len(row.pinTokens) == 0 {
			a.reclaimBatchLocked(batchID, row)
			reclaimed++
		}
	}

	a.batches[toBatch] = newBatchRow(toBatch)
	a.knownBatches[toBatch] = struct{}{}
	a.frontier = toBatch
	a.counters.Opens++
	a.counters.Reclaims += int64(reclaimed)
	return reclaimed, nil
}

// Reserve reserves bytes in the current batch.
func (a *UniformArena) Reserve(size int) (Ticket, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.reserveLocked(a.frontier, size)
}

// ReserveIn reserves bytes in one batch.
func (a *UniformArena) ReserveIn(batch uint64, size int) (Ticket, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.reserveLocked(batch, size)
}

func (a *UniformArena) reserveLocked(batch uint64, size int) (Ticket, error) {
	if size <= 0 {
		return Ticket{}, a.rejectLocked(fmt.Errorf("%w: reservation size %d", ErrInvalidArgument, size))
	}
	reservedBytes := int64(size)
	if reservedBytes > a.limits.MaxBatchBytes {
		return Ticket{}, a.rejectLocked(fmt.Errorf("%w: reservation %d exceeds batch limit %d", ErrPayloadOverrun, reservedBytes, a.limits.MaxBatchBytes))
	}

	row, err := a.classifyBatchLocked(batch)
	if err != nil {
		return Ticket{}, err
	}
	if row.view.Tickets >= a.limits.MaxTickets {
		return Ticket{}, a.rejectLocked(fmt.Errorf("%w: batch %d", ErrTicketCap, batch))
	}
	if row.view.Bytes+reservedBytes > a.limits.MaxBatchBytes {
		return Ticket{}, a.rejectLocked(fmt.Errorf("%w: batch %d", ErrBudgetExceeded, batch))
	}
	if a.inUse+reservedBytes > a.limits.MaxArenaBytes {
		return Ticket{}, a.rejectLocked(fmt.Errorf("%w: arena", ErrBudgetExceeded))
	}

	a.ticketSeq++
	ticketID := a.ticketSeq
	offset := row.nextOffset
	record := &ticketRecord{
		Batch:    batch,
		Offset:   offset,
		Reserved: reservedBytes,
		State:    recordReserved,
	}

	a.ticketIndex[ticketID] = record
	row.ticketIDs = append(row.ticketIDs, ticketID)
	row.nextOffset = offset + reservedBytes
	row.view.Tickets++
	row.view.Bytes += reservedBytes
	a.inUse += reservedBytes
	a.counters.Reserves++
	if !a.loadedLedger {
		a.counters.Tickets = len(a.ticketIndex)
	}

	return a.ticketViewLocked(ticketID, record), nil
}

// Publish records the payload bytes of one reservation.
func (a *UniformArena) Publish(ticketID uint64, payloadBytes int) (Record, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.ticketIndex[ticketID]
	if !ok {
		return Record{}, a.rejectLocked(fmt.Errorf("%w: ticket %d", ErrTicketMissing, ticketID))
	}
	if record.State != recordReserved {
		return Record{}, a.rejectLocked(fmt.Errorf("%w: ticket %d", ErrTicketPublished, ticketID))
	}
	publishedBytes := int64(payloadBytes)
	if publishedBytes < 0 || publishedBytes > record.Reserved {
		return Record{}, a.rejectLocked(fmt.Errorf("%w: ticket %d", ErrPayloadOverrun, ticketID))
	}

	record.Published = publishedBytes
	record.State = recordPublished
	a.counters.Publishes++

	return Record{
		TicketID: ticketID,
		Batch:    record.Batch,
		Offset:   record.Offset,
		Bytes:    payloadBytes,
	}, nil
}

// Drop forgets one reservation that was never published.
func (a *UniformArena) Drop(ticketID uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.ticketIndex[ticketID]
	if !ok {
		return a.rejectLocked(fmt.Errorf("%w: ticket %d", ErrTicketMissing, ticketID))
	}
	if record.State != recordReserved {
		return a.rejectLocked(fmt.Errorf("%w: ticket %d", ErrTicketPublished, ticketID))
	}
	row, ok := a.batches[record.Batch]
	if !ok {
		return a.rejectLocked(fmt.Errorf("%w: batch %d", ErrBatchMissing, record.Batch))
	}

	for index, existingID := range row.ticketIDs {
		if existingID == ticketID {
			row.ticketIDs = append(row.ticketIDs[:index], row.ticketIDs[index+1:]...)
			break
		}
	}
	delete(a.ticketIndex, ticketID)
	row.view.Tickets--
	row.view.Bytes -= record.Reserved
	a.inUse -= record.Reserved
	a.counters.Drops++
	a.counters.Tickets = len(a.ticketIndex)
	return nil
}

// SealBatch moves every published ticket of one batch to the sealed state.
func (a *UniformArena) SealBatch(batch uint64) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	row, ok := a.batches[batch]
	if !ok {
		if _, known := a.knownBatches[batch]; known {
			return 0, a.rejectStaleLocked(fmt.Errorf("%w: batch %d", ErrBatchStale, batch))
		}
		return 0, a.rejectLocked(fmt.Errorf("%w: batch %d", ErrBatchMissing, batch))
	}
	if row.view.State != BatchOpen {
		return 0, a.rejectLocked(fmt.Errorf("%w: batch %d", ErrBatchClosed, batch))
	}

	for _, ticketID := range row.ticketIDs {
		record := a.ticketIndex[ticketID]
		if record == nil || record.State == recordReserved {
			return 0, a.rejectLocked(fmt.Errorf("%w: ticket %d in batch %d", ErrTicketPending, ticketID, batch))
		}
	}

	sealed := len(row.ticketIDs)
	for _, ticketID := range row.ticketIDs {
		a.ticketIndex[ticketID].State = recordSealed
	}
	row.view.State = BatchSealed
	a.counters.Seals++
	return sealed, nil
}

// Pin keeps one batch alive across rotations.
func (a *UniformArena) Pin(batch uint64) (PinToken, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	row, ok := a.batches[batch]
	if !ok {
		if _, known := a.knownBatches[batch]; known {
			return PinToken{}, a.rejectStaleLocked(fmt.Errorf("%w: batch %d", ErrBatchStale, batch))
		}
		return PinToken{}, a.rejectLocked(fmt.Errorf("%w: batch %d", ErrBatchMissing, batch))
	}
	a.pinSeq++
	tokenValue := a.pinSeq
	token := PinToken{Batch: batch, Token: tokenValue}
	row.pinTokens[tokenValue] = struct{}{}
	a.pinIndex[tokenValue] = batch
	row.view.Pins = len(row.pinTokens)
	a.counters.Pins++
	return token, nil
}

// Unpin releases one pin token.
func (a *UniformArena) Unpin(token PinToken) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	batch, ok := a.pinIndex[token.Token]
	if !ok || batch != token.Batch {
		return a.rejectLocked(fmt.Errorf("%w: token %d for batch %d", ErrPinMissing, token.Token, token.Batch))
	}
	row, ok := a.batches[batch]
	if !ok {
		return a.rejectLocked(fmt.Errorf("%w: batch %d", ErrBatchMissing, batch))
	}

	delete(row.pinTokens, token.Token)
	delete(a.pinIndex, token.Token)
	row.view.Pins = len(row.pinTokens)
	a.counters.Unpins++
	return nil
}

// BatchInfo reports one batch.
func (a *UniformArena) BatchInfo(batch uint64) (BatchView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	row, ok := a.batches[batch]
	if !ok {
		return BatchView{}, false
	}
	return row.view, true
}

// TicketInfo reports one ticket.
func (a *UniformArena) TicketInfo(id uint64) (Ticket, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.ticketIndex[id]
	if !ok {
		return Ticket{}, false
	}
	return a.ticketViewLocked(id, record), true
}

// ListRecords reports the published records of one batch by ticket order.
func (a *UniformArena) ListRecords(batch uint64) []Record {
	a.mu.Lock()
	defer a.mu.Unlock()

	row, ok := a.batches[batch]
	if !ok {
		return nil
	}
	records := make([]Record, 0, len(row.ticketIDs))
	for _, ticketID := range row.ticketIDs {
		record := a.ticketIndex[ticketID]
		if record == nil || record.State == recordReserved {
			continue
		}
		records = append(records, Record{
			TicketID: ticketID,
			Batch:    record.Batch,
			Offset:   record.Offset,
			Bytes:    int(record.Published),
		})
	}
	return records
}

// ListBatches reports every live batch ordered by batch number.
func (a *UniformArena) ListBatches() []BatchView {
	a.mu.Lock()
	defer a.mu.Unlock()

	batches := make([]BatchView, 0, len(a.batches))
	for _, row := range a.batches {
		batches = append(batches, row.view)
	}
	sort.Slice(batches, func(i, j int) bool {
		return batches[i].Batch < batches[j].Batch
	})
	return batches
}

// BatchUsage reports the ticket count and reserved bytes of one batch.
func (a *UniformArena) BatchUsage(batch uint64) (int, int64) {
	a.mu.Lock()
	defer a.mu.Unlock()

	row, ok := a.batches[batch]
	if !ok {
		return 0, 0
	}
	return row.view.Tickets, row.view.Bytes
}

// InUseBytes reports the reserved bytes of every live batch.
func (a *UniformArena) InUseBytes() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.inUse
}

// Headroom reports the bytes still available in the arena.
func (a *UniformArena) Headroom() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.limits.MaxArenaBytes - a.inUse
}

// Frontier reports the batch opened most recently.
func (a *UniformArena) Frontier() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.frontier
}

// Pins reports how many pin tokens are active.
func (a *UniformArena) Pins() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.pinIndex)
}

// Counters reports the counters of the arena.
func (a *UniformArena) Counters() ArenaCounters {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.currentCountersLocked()
}

// ExportLedger serializes the arena state for later loading.
func (a *UniformArena) ExportLedger() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	knownBatches := make([]uint64, 0, len(a.knownBatches))
	for batchID := range a.knownBatches {
		knownBatches = append(knownBatches, batchID)
	}
	sort.Slice(knownBatches, func(i, j int) bool { return knownBatches[i] < knownBatches[j] })

	batchIDs := make([]uint64, 0, len(a.batches))
	for batchID := range a.batches {
		batchIDs = append(batchIDs, batchID)
	}
	sort.Slice(batchIDs, func(i, j int) bool { return batchIDs[i] < batchIDs[j] })

	document := ledgerDocument{
		Format:       ledgerFormat,
		Version:      ledgerVersion,
		Limits:       a.limits,
		Frontier:     a.frontier,
		TicketSeq:    a.ticketSeq,
		PinSeq:       a.pinSeq,
		InUseBytes:   a.inUse,
		Counters:     a.currentCountersLocked(),
		KnownBatches: knownBatches,
		Batches:      make([]ledgerBatch, 0, len(batchIDs)),
	}

	for _, batchID := range batchIDs {
		row := a.batches[batchID]
		batch := ledgerBatch{
			Batch:      batchID,
			State:      row.view.State,
			NextOffset: row.nextOffset,
			UsedBytes:  row.view.Bytes,
			Tickets:    make([]ledgerTicket, 0, len(row.ticketIDs)),
			Pins:       make([]PinToken, 0, len(row.pinTokens)),
		}
		for _, ticketID := range row.ticketIDs {
			record := a.ticketIndex[ticketID]
			batch.Tickets = append(batch.Tickets, ledgerTicket{
				ID:        ticketID,
				Batch:     batchID,
				Offset:    record.Offset,
				Reserved:  record.Reserved,
				Published: record.Published,
				State:     ticketStateString(record.State),
			})
		}
		for token := range row.pinTokens {
			batch.Pins = append(batch.Pins, PinToken{Batch: batchID, Token: token})
		}
		sort.Slice(batch.Pins, func(i, j int) bool { return batch.Pins[i].Token < batch.Pins[j].Token })
		document.Batches = append(document.Batches, batch)
	}

	data, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("%w: export failed: %v", ErrBadLedger, err)
	}
	return data, nil
}

// LoadLedger replaces the whole arena state with a ledger atomically.
func (a *UniformArena) LoadLedger(data []byte) error {
	if len(data) == 0 {
		return badLedger("empty ledger")
	}

	var document ledgerDocument
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&document); err != nil {
		return fmt.Errorf("%w: %v", ErrBadLedger, err)
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return badLedger("trailing data after ledger document")
	}

	loaded, err := buildLedgerState(&document)
	if err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.limits = loaded.limits
	a.batches = loaded.batches
	a.knownBatches = loaded.knownBatches
	a.ticketIndex = loaded.ticketIndex
	a.pinIndex = loaded.pinIndex
	a.frontier = loaded.frontier
	a.ticketSeq = loaded.ticketSeq
	a.pinSeq = loaded.pinSeq
	a.inUse = loaded.inUse
	a.counters = loaded.counters
	a.loadedLedger = true
	return nil
}

func buildLedgerState(document *ledgerDocument) (*UniformArena, error) {
	if document.Format != ledgerFormat || document.Version != ledgerVersion {
		return nil, badLedger("unsupported ledger format or version")
	}
	if !validLimits(document.Limits) {
		return nil, badLedger("invalid limits")
	}
	if document.Frontier == 0 && len(document.Batches) != 0 {
		return nil, badLedger("batches require a frontier")
	}
	if document.InUseBytes < 0 {
		return nil, badLedger("negative in-use bytes")
	}

	loaded := NewUniformArena(document.Limits)
	loaded.frontier = document.Frontier
	loaded.ticketSeq = document.TicketSeq
	loaded.pinSeq = document.PinSeq
	loaded.counters = document.Counters

	knownBatches := make(map[uint64]struct{}, len(document.KnownBatches)+len(document.Batches))
	for _, batchID := range document.KnownBatches {
		if batchID == 0 {
			return nil, badLedger("zero known batch")
		}
		knownBatches[batchID] = struct{}{}
	}

	knownTickets := make(map[uint64]struct{})
	knownPins := make(map[uint64]struct{})
	var inUse int64
	liveTickets := 0
	var maxTicketID uint64
	var maxPinToken uint64
	var frontierRow *batchRow
	openBatches := 0

	for batchIndex := range document.Batches {
		batch := &document.Batches[batchIndex]
		if batch.Batch == 0 {
			return nil, badLedger("zero batch number")
		}
		if _, exists := loaded.batches[batch.Batch]; exists {
			return nil, badLedger("duplicate batch %d", batch.Batch)
		}
		if batch.State != BatchOpen && batch.State != BatchSealed {
			return nil, badLedger("invalid batch state %q", batch.State)
		}
		if batch.NextOffset < 0 || batch.UsedBytes < 0 {
			return nil, badLedger("negative batch offset or usage")
		}

		row := &batchRow{
			view: BatchView{
				Batch: batch.Batch,
				State: batch.State,
			},
			nextOffset: batch.NextOffset,
			pinTokens:  make(map[uint64]struct{}),
		}
		var usedBytes int64

		for ticketIndex := range batch.Tickets {
			ticket := &batch.Tickets[ticketIndex]
			if ticket.ID == 0 || ticket.Batch != batch.Batch {
				return nil, badLedger("invalid ticket identity")
			}
			if _, duplicate := knownTickets[ticket.ID]; duplicate {
				return nil, badLedger("duplicate ticket %d", ticket.ID)
			}
			state, validState := ticketStateFromWire(ticket.State)
			if !validState {
				return nil, badLedger("invalid ticket state %q", ticket.State)
			}
			if ticket.Offset < 0 || ticket.Reserved <= 0 || ticket.Published < 0 || ticket.Published > ticket.Reserved {
				return nil, badLedger("invalid ticket accounting for %d", ticket.ID)
			}
			if ticket.Offset > math.MaxInt64-ticket.Reserved {
				return nil, badLedger("ticket offset overflow for %d", ticket.ID)
			}
			endOffset := ticket.Offset + ticket.Reserved
			if endOffset > batch.NextOffset {
				return nil, badLedger("ticket %d extends beyond batch frontier", ticket.ID)
			}
			if ticketIndex > 0 {
				previous := batch.Tickets[ticketIndex-1]
				if previous.Offset > math.MaxInt64-previous.Reserved {
					return nil, badLedger("previous ticket offset overflow")
				}
				if ticket.Offset < previous.Offset+previous.Reserved {
					return nil, badLedger("overlapping or out-of-order ticket %d", ticket.ID)
				}
			}
			if state == recordReserved && ticket.Published != 0 {
				return nil, badLedger("reserved ticket %d has published bytes", ticket.ID)
			}
			if batch.State == BatchSealed && state != recordSealed {
				return nil, badLedger("sealed batch %d contains unsealed ticket", batch.Batch)
			}
			if batch.State == BatchOpen && state == recordSealed {
				return nil, badLedger("open batch %d contains sealed ticket", batch.Batch)
			}

			record := &ticketRecord{
				Batch:     batch.Batch,
				Offset:    ticket.Offset,
				Reserved:  ticket.Reserved,
				Published: ticket.Published,
				State:     state,
			}
			loaded.ticketIndex[ticket.ID] = record
			row.ticketIDs = append(row.ticketIDs, ticket.ID)
			knownTickets[ticket.ID] = struct{}{}
			usedBytes += ticket.Reserved
			liveTickets++
			if ticket.ID > maxTicketID {
				maxTicketID = ticket.ID
			}
		}

		if usedBytes != batch.UsedBytes {
			return nil, badLedger("batch %d usage mismatch: ledger %d, tickets %d", batch.Batch, batch.UsedBytes, usedBytes)
		}
		row.view.Tickets = len(row.ticketIDs)
		row.view.Bytes = usedBytes

		for _, pin := range batch.Pins {
			if pin.Token == 0 || pin.Batch != batch.Batch {
				return nil, badLedger("invalid pin token")
			}
			if _, duplicate := knownPins[pin.Token]; duplicate {
				return nil, badLedger("duplicate pin token %d", pin.Token)
			}
			row.pinTokens[pin.Token] = struct{}{}
			loaded.pinIndex[pin.Token] = batch.Batch
			knownPins[pin.Token] = struct{}{}
			if pin.Token > maxPinToken {
				maxPinToken = pin.Token
			}
		}
		row.view.Pins = len(row.pinTokens)

		loaded.batches[batch.Batch] = row
		knownBatches[batch.Batch] = struct{}{}
		inUse += usedBytes
		if batch.Batch == document.Frontier {
			frontierRow = row
		}
		if batch.State == BatchOpen {
			openBatches++
		}
	}

	if document.Frontier != 0 && frontierRow == nil {
		return nil, badLedger("frontier batch %d is missing", document.Frontier)
	}
	if openBatches > 1 {
		return nil, badLedger("ledger contains %d open batches", openBatches)
	}
	if inUse != document.InUseBytes {
		return nil, badLedger("arena in-use mismatch: ledger %d, tickets %d", document.InUseBytes, inUse)
	}
	if document.TicketSeq < maxTicketID {
		return nil, badLedger("ticket sequence %d below ticket %d", document.TicketSeq, maxTicketID)
	}
	if document.PinSeq < maxPinToken {
		return nil, badLedger("pin sequence %d below token %d", document.PinSeq, maxPinToken)
	}
	if document.Limits.MaxArenaBytes < inUse {
		return nil, badLedger("ledger usage exceeds arena limit")
	}

	loaded.knownBatches = knownBatches
	loaded.inUse = inUse
	loaded.counters.Tickets = liveTickets
	loaded.counters.InUseBytes = inUse
	loaded.counters.FreeBytes = document.Limits.MaxArenaBytes - inUse
	loaded.loadedLedger = true
	return loaded, nil
}
