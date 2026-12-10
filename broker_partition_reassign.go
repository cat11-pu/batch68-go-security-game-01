package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the partition ownership ledger.
var (
	ErrConfig          = errors.New("invalid ownership ledger config")
	ErrArgument        = errors.New("invalid ownership ledger argument")
	ErrBrokerExists    = errors.New("broker already registered")
	ErrBrokerNotFound  = errors.New("unknown broker")
	ErrBrokerLimit     = errors.New("broker budget exhausted")
	ErrPartitionExists = errors.New("partition already created")
	ErrPartitionLimit  = errors.New("partition budget exhausted")
	ErrPartitionMiss   = errors.New("unknown partition")
	ErrSameBroker      = errors.New("partition already lives on that broker")
	ErrHandoverLimit   = errors.New("handover plan budget exhausted")
	ErrPlanNotFound    = errors.New("unknown handover plan")
	ErrStaleEpoch      = errors.New("stale ownership epoch")
	ErrSealed          = errors.New("partition sealed at that epoch")
	ErrSnapshot        = errors.New("malformed ownership ledger snapshot")
	ErrInvariant       = errors.New("ownership ledger invariant violated")
)

// Config bounds one partition ownership ledger.
type Config struct {
	MaxBrokers    int // brokers that may be registered at once
	MaxPartitions int // partitions the ledger may hold
	MaxHandovers  int // handover plans that may stay open at once
	MaxScan       int // entries one operation may inspect
}

// BrokerView reports one registered broker. Revision is the ledger revision at
// which the broker last changed.
type BrokerView struct {
	Broker     string
	Partitions int
	Revision   uint64
}

// PartitionView reports one partition and its current ownership.
type PartitionView struct {
	Partition   string
	Owner       string
	Epoch       uint64
	Offset      uint64
	Sealed      bool
	SealedEpoch uint64
	Revision    uint64
}

// OwnershipView is the owner and the ownership epoch of one partition. The two
// fields are always reported as a pair.
type OwnershipView struct {
	Partition string
	Owner     string
	Epoch     uint64
}

// AppendReceipt is the outcome of one accepted append.
type AppendReceipt struct {
	Partition string
	Broker    string
	Epoch     uint64
	Offset    uint64
	Scanned   int
	Revision  uint64
}

// SealReceipt is the outcome of one accepted seal.
type SealReceipt struct {
	Partition string
	Epoch     uint64
	Watermark uint64
	Sealed    int
	Scanned   int
	Revision  uint64
}

// HandoverPlan is one prepared, not yet committed ownership handover.
type HandoverPlan struct {
	ID        uint64
	Partition string
	From      string
	To        string
	Epoch     uint64
	Revision  uint64
}

// HandoverReport is the outcome of one accepted handover.
type HandoverReport struct {
	ID        uint64
	Partition string
	From      string
	To        string
	Epoch     uint64
	Moved     int
	Scanned   int
	Revision  uint64
}

// Summary reports the shape of the ownership ledger.
type Summary struct {
	Brokers    int
	Partitions int
	OpenPlans  int
	Sealed     int
	Offset     uint64
	Revision   uint64
}

// Stats counts the activity of one ownership ledger.
type Stats struct {
	Registered int64
	Created    int64
	Appended   int64
	Handovers  int64
	Seals      int64
	Rejected   int64
	Restores   int64
	Brokers    int
	Partitions int
	OpenPlans  int
	Offset     uint64
	Revision   uint64
}

// brokerRow is one registered broker and the partitions it currently owns.
type brokerRow struct {
	broker     string
	partitions map[string]struct{}
	revision   uint64
}

// partitionRow is one partition with its ownership pair, applied offset and
// sealed epoch.
type partitionRow struct {
	partition   string
	owner       string
	epoch       uint64
	offset      uint64
	sealed      bool
	sealedEpoch uint64
	revision    uint64
}

// handoverRow is one open two-phase ownership handover.
type handoverRow struct {
	id        uint64
	partition string
	from      string
	to        string
	epoch     uint64
	revision  uint64
}

// PartitionOwnershipLedger arbitrates the partition table and the broker index.
// The partition table keeps one owner and one ownership epoch per partition;
// the broker index keeps the partition set of every broker, the open handover
// plans and the sealed watermarks. Both subsystems share one broker budget, one
// partition budget, one handover budget, one revision and one set of counters.
type PartitionOwnershipLedger struct {
	cfg Config

	mu         sync.Mutex
	revision   uint64
	nextPlan   uint64
	brokers    map[string]*brokerRow
	partitions map[string]*partitionRow
	plans      map[uint64]*handoverRow
	stats      Stats
	lastAppend AppendReceipt
	lastMove   HandoverReport
	lastSeal   SealReceipt
}

// NewPartitionOwnershipLedger builds an empty ownership ledger with the given
// bounds. The ledger starts at revision zero.
func NewPartitionOwnershipLedger(cfg Config) *PartitionOwnershipLedger {
	return &PartitionOwnershipLedger{
		cfg:        cfg,
		brokers:    make(map[string]*brokerRow),
		partitions: make(map[string]*partitionRow),
		plans:      make(map[uint64]*handoverRow),
	}
}

// Config returns the bounds the ledger was built with.
func (l *PartitionOwnershipLedger) Config() Config {
	return l.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive. A bound may be tightened below the current usage: existing brokers
// and partitions are kept, and the excess is reported rather than dropped.
func (l *PartitionOwnershipLedger) Configure(cfg Config) error {
	return errNotImplemented
}

// Revision reports the current revision.
func (l *PartitionOwnershipLedger) Revision() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return 0
}

// RegisterBroker registers one broker.
func (l *PartitionOwnershipLedger) RegisterBroker(broker string) (BrokerView, error) {
	return BrokerView{}, errNotImplemented
}

// Broker reports one registered broker.
func (l *PartitionOwnershipLedger) Broker(broker string) (BrokerView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return BrokerView{}, false
}

// Brokers lists every registered broker in ascending order.
func (l *PartitionOwnershipLedger) Brokers() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return nil
}

// BrokerCount reports how many brokers are registered.
func (l *PartitionOwnershipLedger) BrokerCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return 0
}

// CreatePartition creates one partition with an initial owner. The initial
// ownership epoch is one.
func (l *PartitionOwnershipLedger) CreatePartition(partition, broker string) (PartitionView, error) {
	return PartitionView{}, errNotImplemented
}

// Partition reports one partition.
func (l *PartitionOwnershipLedger) Partition(partition string) (PartitionView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return PartitionView{}, false
}

// Partitions lists every partition in ascending order.
func (l *PartitionOwnershipLedger) Partitions() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return nil
}

// PartitionCount reports how many partitions exist.
func (l *PartitionOwnershipLedger) PartitionCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return 0
}

// BrokerPartitions lists, in ascending partition order, the partitions one
// broker currently owns.
func (l *PartitionOwnershipLedger) BrokerPartitions(broker string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return nil
}

// Assignments lists every partition with its owner and ownership epoch in
// ascending partition order.
func (l *PartitionOwnershipLedger) Assignments() []OwnershipView {
	l.mu.Lock()
	defer l.mu.Unlock()
	return nil
}

// Ownership reports one partition's owner and ownership epoch as a pair.
func (l *PartitionOwnershipLedger) Ownership(partition string) (OwnershipView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return OwnershipView{}, false
}

// Append accepts one write for one partition. The writing broker must be the
// current owner, the epoch must equal the current ownership epoch of the
// partition, and the partition must not be sealed at that epoch.
func (l *PartitionOwnershipLedger) Append(partition, broker string, epoch uint64) (AppendReceipt, error) {
	return AppendReceipt{}, errNotImplemented
}

// Seal seals one partition at its current ownership epoch. A sealed partition
// accepts no further append at that epoch; the next ownership epoch starts
// unsealed.
func (l *PartitionOwnershipLedger) Seal(partition string, epoch uint64) (SealReceipt, error) {
	return SealReceipt{}, errNotImplemented
}

// BeginHandover prepares one ownership handover. The target broker must be
// registered, must not already be the owner, and the given epoch must equal the
// current ownership epoch of the partition. Preparing a handover does not
// change the revision or the ownership pair.
func (l *PartitionOwnershipLedger) BeginHandover(partition, to string, epoch uint64) (HandoverPlan, error) {
	return HandoverPlan{}, errNotImplemented
}

// CommitHandover applies one prepared handover. The plan, the given epoch and
// the partition must all still belong to the revision at which the plan was
// prepared; the target must still be registered. On success the owner changes,
// the ownership epoch advances by one, and the seal of the previous epoch is
// cleared.
func (l *PartitionOwnershipLedger) CommitHandover(id uint64, epoch uint64) (HandoverReport, error) {
	return HandoverReport{}, errNotImplemented
}

// AbortHandover drops one open plan without touching any partition.
func (l *PartitionOwnershipLedger) AbortHandover(id uint64) error {
	return errNotImplemented
}

// Handover prepares and commits one ownership handover in a single call.
func (l *PartitionOwnershipLedger) Handover(partition, to string, epoch uint64) (HandoverReport, error) {
	return HandoverReport{}, errNotImplemented
}

// Plan reports one open handover plan.
func (l *PartitionOwnershipLedger) Plan(id uint64) (HandoverPlan, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return HandoverPlan{}, false
}

// Plans lists every open handover plan in ascending plan number order.
func (l *PartitionOwnershipLedger) Plans() []HandoverPlan {
	l.mu.Lock()
	defer l.mu.Unlock()
	return nil
}

// PlanCount reports how many handover plans are open.
func (l *PartitionOwnershipLedger) PlanCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return 0
}

// Snapshot exports the ledger as opaque bytes.
func (l *PartitionOwnershipLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger with one exported earlier. The bounds,
// revision, broker index, partition table, ownership pairs, offsets, seals,
// open plans and counters of the snapshot are restored together; a malformed
// payload is rejected atomically.
func (l *PartitionOwnershipLedger) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the ledger.
func (l *PartitionOwnershipLedger) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the ledger.
func (l *PartitionOwnershipLedger) Summary() Summary {
	l.mu.Lock()
	defer l.mu.Unlock()
	return Summary{}
}

// Stats reports the counters of the ledger.
func (l *PartitionOwnershipLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return Stats{}
}

// LastAppend reports the most recent accepted append.
func (l *PartitionOwnershipLedger) LastAppend() AppendReceipt {
	l.mu.Lock()
	defer l.mu.Unlock()
	return AppendReceipt{}
}

// LastHandover reports the most recent accepted handover.
func (l *PartitionOwnershipLedger) LastHandover() HandoverReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return HandoverReport{}
}

// LastSeal reports the most recent accepted seal.
func (l *PartitionOwnershipLedger) LastSeal() SealReceipt {
	l.mu.Lock()
	defer l.mu.Unlock()
	return SealReceipt{}
}
