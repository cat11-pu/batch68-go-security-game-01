package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the quota broker.
var (
	ErrConfig          = errors.New("invalid broker config")
	ErrArgument        = errors.New("invalid broker argument")
	ErrDuplicateTenant = errors.New("tenant already registered")
	ErrTenantLimit     = errors.New("tenant budget exhausted")
	ErrUnknownTenant   = errors.New("unknown tenant")
	ErrQuota           = errors.New("tenant quota would be exceeded")
	ErrUsage           = errors.New("tenant usage is too small")
	ErrGuarantee       = errors.New("quota is below the guarantee")
	ErrCapacity        = errors.New("total quota would exceed the capacity")
	ErrNoPending       = errors.New("reclaim amount exceeds the pending excess")
	ErrGuaranteeFloor  = errors.New("reclaim would break a guarantee")
	ErrPlanLimit       = errors.New("reclaim plan budget exhausted")
	ErrNoPlan          = errors.New("unknown reclaim plan")
	ErrStaleGeneration = errors.New("stale generation")
	ErrPlanStale       = errors.New("reclaim plan no longer matches the tenants")
	ErrSnapshot        = errors.New("malformed broker snapshot")
	ErrInvariant       = errors.New("broker invariant violated")
)

// Config bounds one quota broker.
type Config struct {
	MaxTenants int // tenants the broker may hold
	MaxPlans   int // reclaim plans that may stay open
	MaxScan    int // entries one reclaim decision may inspect
}

// TenantView reports one tenant.
type TenantView struct {
	Name      string
	Priority  int
	Guarantee int
	Quota     int
	Usage     int
	Revision  uint64
}

// TenantQuota is one row of the quota table.
type TenantQuota struct {
	Name      string
	Priority  int
	Guarantee int
	Quota     int
}

// TenantUsage is one row of the usage table.
type TenantUsage struct {
	Name  string
	Quota int
	Usage int
}

// CapacityView reports the total capacity and the reclaim still pending.
type CapacityView struct {
	Capacity int
	Used     int
	Pending  int
	Revision uint64
}

// ConsumeReceipt is the outcome of one accepted consumption.
type ConsumeReceipt struct {
	Tenant   string
	Amount   int
	Usage    int
	Quota    int
	Scanned  int
	Revision uint64
}

// ReleaseReceipt is the outcome of one accepted release.
type ReleaseReceipt struct {
	Tenant   string
	Amount   int
	Usage    int
	Quota    int
	Scanned  int
	Revision uint64
}

// QuotaReceipt is the outcome of one accepted quota change.
type QuotaReceipt struct {
	Tenant     string
	Quota      int
	Guarantee  int
	TotalQuota int
	Capacity   int
	Revision   uint64
}

// PreemptPlan is one prepared, not yet committed reclaim.
type PreemptPlan struct {
	ID         uint64
	Amount     int
	Pending    int
	Victims    int
	Generation uint64
}

// PreemptReport is the outcome of one accepted reclaim.
type PreemptReport struct {
	ID        uint64
	Amount    int
	Reclaimed int
	Victims   int
	Pending   int
	Scanned   int
	Revision  uint64
}

// Summary reports the shape of the broker.
type Summary struct {
	Tenants   int
	Capacity  int
	Used      int
	Quota     int
	Guarantee int
	Pending   int
	Plans     int
	Revision  uint64
}

// Stats counts the activity of one broker.
type Stats struct {
	Added     int64
	Consumed  int64
	Released  int64
	Resized   int64
	Preempted int64
	Reclaimed int64
	Rejected  int64
	Restores  int64
	Tenants   int
	Capacity  int
	Used      int
	Pending   int
	Scanned   int
	Revision  uint64
}

// tenantRow is one registered tenant.
type tenantRow struct {
	name      string
	priority  int
	guarantee int
	quota     int
	usage     int
	revision  uint64
}

// victimRow is one tenant targeted by an open reclaim plan.
type victimRow struct {
	tenant string
	amount int
}

// planRow is one open reclaim plan.
type planRow struct {
	id         uint64
	amount     int
	pending    int
	generation uint64
	victims    []victimRow
}

// QuotaPreemptReclaim arbitrates the tenant quota table and the usage table.
// The quota side keeps every tenant's priority, guarantee and quota; the usage
// side keeps the consumption and the pending excess. Both sides share one
// tenant budget, one plan budget, one total capacity, one generation and one
// set of counters.
type QuotaPreemptReclaim struct {
	cfg Config

	mu           sync.Mutex
	capacity     int
	generation   uint64
	nextPlan     uint64
	tenants      map[string]*tenantRow
	plans        map[uint64]*planRow
	stats        Stats
	lastConsume  ConsumeReceipt
	lastRelease  ReleaseReceipt
	lastQuota    QuotaReceipt
	lastPreempt  PreemptReport
	lastCapacity CapacityView
}

// NewQuotaPreemptReclaim builds an empty broker with the given bounds and total
// capacity.
func NewQuotaPreemptReclaim(cfg Config, capacity int) *QuotaPreemptReclaim {
	return &QuotaPreemptReclaim{
		cfg:      cfg,
		capacity: capacity,
		tenants:  make(map[string]*tenantRow),
		plans:    make(map[uint64]*planRow),
	}
}

// Config returns the bounds the broker was built with.
func (b *QuotaPreemptReclaim) Config() Config {
	return b.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the tenants or plans already held.
func (b *QuotaPreemptReclaim) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision.
func (b *QuotaPreemptReclaim) Generation() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return 0
}

// Capacity reports the total capacity.
func (b *QuotaPreemptReclaim) Capacity() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return 0
}

// SetCapacity changes the total capacity. The new capacity may sit below the
// usage already booked; the excess becomes pending reclaim and no tenant is
// trimmed by the call itself.
func (b *QuotaPreemptReclaim) SetCapacity(capacity int) (CapacityView, error) {
	return CapacityView{}, errNotImplemented
}

// Pending reports how much usage sits above the total capacity.
func (b *QuotaPreemptReclaim) Pending() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return 0
}

// AddTenant registers one tenant with a priority, a guarantee and an initial
// quota.
func (b *QuotaPreemptReclaim) AddTenant(name string, priority, guarantee, quota int) (TenantView, error) {
	return TenantView{}, errNotImplemented
}

// Tenant reports one registered tenant.
func (b *QuotaPreemptReclaim) Tenant(name string) (TenantView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return TenantView{}, false
}

// Tenants lists every registered tenant in ascending name order.
func (b *QuotaPreemptReclaim) Tenants() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return nil
}

// PriorityOrder lists every tenant from the most important priority to the
// least important one, ties broken by ascending name.
func (b *QuotaPreemptReclaim) PriorityOrder() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return nil
}

// QuotaTable lists the quota side of every tenant in ascending name order.
func (b *QuotaPreemptReclaim) QuotaTable() []TenantQuota {
	b.mu.Lock()
	defer b.mu.Unlock()
	return nil
}

// UsageTable lists the usage side of every tenant in ascending name order.
func (b *QuotaPreemptReclaim) UsageTable() []TenantUsage {
	b.mu.Lock()
	defer b.mu.Unlock()
	return nil
}

// Consume books usage against one tenant quota.
func (b *QuotaPreemptReclaim) Consume(tenant string, amount int) (ConsumeReceipt, error) {
	return ConsumeReceipt{}, errNotImplemented
}

// Release returns usage to one tenant.
func (b *QuotaPreemptReclaim) Release(tenant string, amount int) (ReleaseReceipt, error) {
	return ReleaseReceipt{}, errNotImplemented
}

// RequestQuota changes one tenant quota. The new quota must cover the current
// usage, stay above the guarantee and keep the summed quota inside the total
// capacity.
func (b *QuotaPreemptReclaim) RequestQuota(tenant string, quota int) (QuotaReceipt, error) {
	return QuotaReceipt{}, errNotImplemented
}

// PreparePreempt prepares a reclaim of the given amount. Victims are chosen
// from the least important priority first and never below their guarantee. The
// plan is bound to the generation it was prepared at.
func (b *QuotaPreemptReclaim) PreparePreempt(amount int, generation uint64) (PreemptPlan, error) {
	return PreemptPlan{}, errNotImplemented
}

// CommitPreempt applies one prepared reclaim. The plan and the given
// generation must both belong to the current generation, and the pending
// excess and every victim usage must still cover the plan.
func (b *QuotaPreemptReclaim) CommitPreempt(id uint64, generation uint64) (PreemptReport, error) {
	return PreemptReport{}, errNotImplemented
}

// AbortPreempt drops one open plan without touching any tenant.
func (b *QuotaPreemptReclaim) AbortPreempt(id uint64) error {
	return errNotImplemented
}

// Preempt prepares and commits one reclaim in a single call.
func (b *QuotaPreemptReclaim) Preempt(amount int) (PreemptReport, error) {
	return PreemptReport{}, errNotImplemented
}

// PlanCount reports how many reclaim plans are open.
func (b *QuotaPreemptReclaim) PlanCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return 0
}

// Snapshot exports the broker as opaque bytes.
func (b *QuotaPreemptReclaim) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole broker with one exported earlier. The bounds,
// capacity, generation, tenants, open plans and counters of the snapshot are
// restored together; a malformed payload is rejected atomically.
func (b *QuotaPreemptReclaim) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the broker. Usage above the
// capacity and summed quota above the capacity are normal pending states.
func (b *QuotaPreemptReclaim) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the broker.
func (b *QuotaPreemptReclaim) Summary() Summary {
	b.mu.Lock()
	defer b.mu.Unlock()
	return Summary{}
}

// Stats reports the counters of the broker.
func (b *QuotaPreemptReclaim) Stats() Stats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return Stats{}
}

// LastConsume reports the most recent accepted consumption.
func (b *QuotaPreemptReclaim) LastConsume() ConsumeReceipt {
	b.mu.Lock()
	defer b.mu.Unlock()
	return ConsumeReceipt{}
}

// LastRelease reports the most recent accepted release.
func (b *QuotaPreemptReclaim) LastRelease() ReleaseReceipt {
	b.mu.Lock()
	defer b.mu.Unlock()
	return ReleaseReceipt{}
}

// LastQuota reports the most recent accepted quota change.
func (b *QuotaPreemptReclaim) LastQuota() QuotaReceipt {
	b.mu.Lock()
	defer b.mu.Unlock()
	return QuotaReceipt{}
}

// LastPreempt reports the most recent accepted reclaim.
func (b *QuotaPreemptReclaim) LastPreempt() PreemptReport {
	b.mu.Lock()
	defer b.mu.Unlock()
	return PreemptReport{}
}

// LastCapacity reports the most recent accepted capacity change.
func (b *QuotaPreemptReclaim) LastCapacity() CapacityView {
	b.mu.Lock()
	defer b.mu.Unlock()
	return CapacityView{}
}
