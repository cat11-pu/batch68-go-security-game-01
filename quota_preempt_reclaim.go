package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

// errNotImplemented marks operations left unimplemented by a task stub.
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
	name        string
	priority    int
	guarantee   int
	quota       int
	usage       int
	revision    uint64
	victimIndex int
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

// excessIndex is a segment tree over the victim order. A leaf is one exactly
// when its tenant has usage above its guarantee. The tree lets a reclaim skip
// every tenant with nothing to reclaim without walking the tenant table.
type excessIndex struct {
	size int
	tree []int
}

func (x *excessIndex) rebuild(rows []*tenantRow) {
	size := 1
	for size < len(rows) {
		size <<= 1
	}
	if x.size != size || len(x.tree) != 2*size {
		x.size = size
		x.tree = make([]int, 2*size)
	} else {
		for i := range x.tree {
			x.tree[i] = 0
		}
	}
	for i, row := range rows {
		if row.usage > row.guarantee {
			x.tree[size+i] = 1
		}
	}
	for i := size - 1; i > 0; i-- {
		x.tree[i] = x.tree[2*i] + x.tree[2*i+1]
	}
}

func (x *excessIndex) set(index int, present bool) {
	if index < 0 || index >= x.size {
		return
	}
	value := 0
	if present {
		value = 1
	}
	position := x.size + index
	if x.tree[position] == value {
		return
	}
	x.tree[position] = value
	for position >>= 1; position > 0; position >>= 1 {
		x.tree[position] = x.tree[2*position] + x.tree[2*position+1]
	}
}

func (x *excessIndex) firstFrom(start int) int {
	if x.size == 0 || start < 0 {
		start = 0
	}
	if start >= x.size {
		return -1
	}
	return x.first(start, 1, 0, x.size)
}

func (x *excessIndex) first(start, node, left, right int) int {
	if right <= start || x.tree[node] == 0 {
		return -1
	}
	if right-left == 1 {
		return left
	}
	middle := (left + right) / 2
	if found := x.first(start, 2*node, left, middle); found >= 0 {
		return found
	}
	return x.first(start, 2*node+1, middle, right)
}

// QuotaPreemptReclaim arbitrates the tenant quota table and the usage table.
// The quota side keeps every tenant's priority, guarantee and quota; the usage
// side keeps the consumption and the pending excess. Both sides share one
// tenant budget, one plan budget, one total capacity, one generation and one
// set of counters.
type QuotaPreemptReclaim struct {
	cfg Config

	mu             sync.Mutex
	capacity       int
	generation     uint64
	nextPlan       uint64
	tenants        map[string]*tenantRow
	plans          map[uint64]*planRow
	totalUsage     int
	totalQuota     int
	totalGuarantee int
	victimOrder    []*tenantRow
	excess         excessIndex
	stats          Stats
	lastConsume    ConsumeReceipt
	lastRelease    ReleaseReceipt
	lastQuota      QuotaReceipt
	lastPreempt    PreemptReport
	lastCapacity   CapacityView
}

// NewQuotaPreemptReclaim builds an empty broker with the given bounds and total
// capacity.
func NewQuotaPreemptReclaim(cfg Config, capacity int) *QuotaPreemptReclaim {
	return &QuotaPreemptReclaim{
		cfg:         cfg,
		capacity:    capacity,
		nextPlan:    1,
		tenants:     make(map[string]*tenantRow),
		plans:       make(map[uint64]*planRow),
		victimOrder: make([]*tenantRow, 0),
	}
}

// Config returns the bounds the broker was built with.
func (b *QuotaPreemptReclaim) Config() Config {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the tenants or plans already held.
func (b *QuotaPreemptReclaim) Configure(cfg Config) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if cfg.MaxTenants <= 0 || cfg.MaxPlans <= 0 || cfg.MaxScan <= 0 ||
		cfg.MaxTenants < len(b.tenants) || cfg.MaxPlans < len(b.plans) {
		b.stats.Rejected++
		return ErrConfig
	}
	b.cfg = cfg
	b.generation++
	b.stats.Scanned = 1
	return nil
}

// Generation reports the current revision.
func (b *QuotaPreemptReclaim) Generation() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.generation
}

// Capacity reports the total capacity.
func (b *QuotaPreemptReclaim) Capacity() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.capacity
}

func pendingFor(used, capacity int) int {
	if used <= capacity {
		return 0
	}
	return used - capacity
}

func (b *QuotaPreemptReclaim) pendingLocked() int {
	return pendingFor(b.totalUsage, b.capacity)
}

// SetCapacity changes the total capacity. The new capacity may sit below the
// usage already booked; the excess becomes pending reclaim and no tenant is
// trimmed by the call itself.
func (b *QuotaPreemptReclaim) SetCapacity(capacity int) (CapacityView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if capacity <= 0 {
		b.stats.Rejected++
		return CapacityView{}, ErrArgument
	}
	b.capacity = capacity
	b.generation++
	view := CapacityView{
		Capacity: capacity,
		Used:     b.totalUsage,
		Pending:  b.pendingLocked(),
		Revision: b.generation,
	}
	b.lastCapacity = view
	b.stats.Resized++
	b.stats.Scanned = 1
	return view, nil
}

// Pending reports how much usage sits above the total capacity.
func (b *QuotaPreemptReclaim) Pending() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pendingLocked()
}

func victimBefore(a, b *tenantRow) bool {
	if a.priority != b.priority {
		return a.priority < b.priority
	}
	return a.name < b.name
}

// AddTenant registers one tenant with a priority, a guarantee and an initial
// quota.
func (b *QuotaPreemptReclaim) AddTenant(name string, priority, guarantee, quota int) (TenantView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if name == "" || priority <= 0 || guarantee <= 0 || quota < guarantee {
		b.stats.Rejected++
		return TenantView{}, ErrArgument
	}
	if _, exists := b.tenants[name]; exists {
		b.stats.Rejected++
		return TenantView{}, ErrDuplicateTenant
	}
	if len(b.tenants) >= b.cfg.MaxTenants {
		b.stats.Rejected++
		return TenantView{}, ErrTenantLimit
	}
	if quota > b.capacity-b.totalQuota {
		b.stats.Rejected++
		return TenantView{}, ErrCapacity
	}

	b.generation++
	row := &tenantRow{
		name:        name,
		priority:    priority,
		guarantee:   guarantee,
		quota:       quota,
		revision:    b.generation,
		victimIndex: -1,
	}
	b.tenants[name] = row
	b.totalQuota += quota
	b.totalGuarantee += guarantee
	b.insertVictimLocked(row)
	b.stats.Added++
	b.stats.Scanned = 1
	return tenantView(row), nil
}

func tenantView(row *tenantRow) TenantView {
	return TenantView{
		Name:      row.name,
		Priority:  row.priority,
		Guarantee: row.guarantee,
		Quota:     row.quota,
		Usage:     row.usage,
		Revision:  row.revision,
	}
}

func (b *QuotaPreemptReclaim) insertVictimLocked(row *tenantRow) {
	position := sort.Search(len(b.victimOrder), func(i int) bool {
		return victimBefore(row, b.victimOrder[i])
	})
	b.victimOrder = append(b.victimOrder, nil)
	copy(b.victimOrder[position+1:], b.victimOrder[position:])
	b.victimOrder[position] = row
	for i := position; i < len(b.victimOrder); i++ {
		b.victimOrder[i].victimIndex = i
	}
	b.excess.rebuild(b.victimOrder)
}

func (b *QuotaPreemptReclaim) updateExcessLocked(row *tenantRow) {
	b.excess.set(row.victimIndex, row.usage > row.guarantee)
}

// Tenant reports one registered tenant.
func (b *QuotaPreemptReclaim) Tenant(name string) (TenantView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	row, ok := b.tenants[name]
	if !ok {
		return TenantView{}, false
	}
	return tenantView(row), true
}

func (b *QuotaPreemptReclaim) sortedTenantsLocked() []*tenantRow {
	rows := make([]*tenantRow, 0, len(b.tenants))
	for _, row := range b.tenants {
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].name < rows[j].name })
	return rows
}

// Tenants lists every registered tenant in ascending name order.
func (b *QuotaPreemptReclaim) Tenants() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	rows := b.sortedTenantsLocked()
	result := make([]string, len(rows))
	for i, row := range rows {
		result[i] = row.name
	}
	return result
}

// PriorityOrder lists every tenant from the most important priority to the
// least important one, ties broken by ascending name.
func (b *QuotaPreemptReclaim) PriorityOrder() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	rows := make([]*tenantRow, 0, len(b.tenants))
	for _, row := range b.tenants {
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].priority != rows[j].priority {
			return rows[i].priority > rows[j].priority
		}
		return rows[i].name < rows[j].name
	})
	result := make([]string, len(rows))
	for i, row := range rows {
		result[i] = row.name
	}
	return result
}

// QuotaTable lists the quota side of every tenant in ascending name order.
func (b *QuotaPreemptReclaim) QuotaTable() []TenantQuota {
	b.mu.Lock()
	defer b.mu.Unlock()
	rows := b.sortedTenantsLocked()
	result := make([]TenantQuota, len(rows))
	for i, row := range rows {
		result[i] = TenantQuota{
			Name:      row.name,
			Priority:  row.priority,
			Guarantee: row.guarantee,
			Quota:     row.quota,
		}
	}
	return result
}

// UsageTable lists the usage side of every tenant in ascending name order.
func (b *QuotaPreemptReclaim) UsageTable() []TenantUsage {
	b.mu.Lock()
	defer b.mu.Unlock()
	rows := b.sortedTenantsLocked()
	result := make([]TenantUsage, len(rows))
	for i, row := range rows {
		result[i] = TenantUsage{Name: row.name, Quota: row.quota, Usage: row.usage}
	}
	return result
}

// Consume books usage against one tenant quota.
func (b *QuotaPreemptReclaim) Consume(tenant string, amount int) (ConsumeReceipt, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	row, ok := b.tenants[tenant]
	if !ok {
		b.stats.Rejected++
		return ConsumeReceipt{}, ErrUnknownTenant
	}
	if amount <= 0 {
		b.stats.Rejected++
		return ConsumeReceipt{}, ErrArgument
	}
	if amount > row.quota-row.usage {
		b.stats.Rejected++
		return ConsumeReceipt{}, ErrQuota
	}
	b.generation++
	row.usage += amount
	row.revision = b.generation
	b.totalUsage += amount
	b.updateExcessLocked(row)
	receipt := ConsumeReceipt{
		Tenant:   tenant,
		Amount:   amount,
		Usage:    row.usage,
		Quota:    row.quota,
		Scanned:  1,
		Revision: b.generation,
	}
	b.lastConsume = receipt
	b.stats.Consumed++
	b.stats.Scanned = 1
	return receipt, nil
}

// Release returns usage to one tenant.
func (b *QuotaPreemptReclaim) Release(tenant string, amount int) (ReleaseReceipt, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	row, ok := b.tenants[tenant]
	if !ok {
		b.stats.Rejected++
		return ReleaseReceipt{}, ErrUnknownTenant
	}
	if amount <= 0 {
		b.stats.Rejected++
		return ReleaseReceipt{}, ErrArgument
	}
	if amount > row.usage {
		b.stats.Rejected++
		return ReleaseReceipt{}, ErrUsage
	}
	b.generation++
	row.usage -= amount
	row.revision = b.generation
	b.totalUsage -= amount
	b.updateExcessLocked(row)
	receipt := ReleaseReceipt{
		Tenant:   tenant,
		Amount:   amount,
		Usage:    row.usage,
		Quota:    row.quota,
		Scanned:  1,
		Revision: b.generation,
	}
	b.lastRelease = receipt
	b.stats.Released++
	b.stats.Scanned = 1
	return receipt, nil
}

// RequestQuota changes one tenant quota. The new quota must cover the current
// usage, stay above the guarantee and keep the summed quota inside the total
// capacity.
func (b *QuotaPreemptReclaim) RequestQuota(tenant string, quota int) (QuotaReceipt, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	row, ok := b.tenants[tenant]
	if !ok {
		b.stats.Rejected++
		return QuotaReceipt{}, ErrUnknownTenant
	}
	if quota <= 0 {
		b.stats.Rejected++
		return QuotaReceipt{}, ErrArgument
	}
	if quota < row.guarantee {
		b.stats.Rejected++
		return QuotaReceipt{}, ErrGuarantee
	}
	if quota < row.usage {
		b.stats.Rejected++
		return QuotaReceipt{}, ErrUsage
	}
	base := b.totalQuota - row.quota
	if quota > b.capacity-base {
		b.stats.Rejected++
		return QuotaReceipt{}, ErrCapacity
	}
	b.generation++
	b.totalQuota = base + quota
	row.quota = quota
	row.revision = b.generation
	receipt := QuotaReceipt{
		Tenant:     tenant,
		Quota:      row.quota,
		Guarantee:  row.guarantee,
		TotalQuota: b.totalQuota,
		Capacity:   b.capacity,
		Revision:   b.generation,
	}
	b.lastQuota = receipt
	b.stats.Resized++
	b.stats.Scanned = 1
	return receipt, nil
}

func (b *QuotaPreemptReclaim) selectVictimsLocked(amount int) ([]victimRow, int, error) {
	victims := make([]victimRow, 0, 1)
	remaining := amount
	start := 0
	scanned := 0
	for remaining > 0 {
		position := b.excess.firstFrom(start)
		if position < 0 || position >= len(b.victimOrder) {
			return nil, scanned, ErrGuaranteeFloor
		}
		if scanned >= b.cfg.MaxScan {
			return nil, scanned, ErrPlanLimit
		}
		row := b.victimOrder[position]
		available := row.usage - row.guarantee
		if available <= 0 {
			start = position + 1
			continue
		}
		scanned++
		take := available
		if take > remaining {
			take = remaining
		}
		victims = append(victims, victimRow{tenant: row.name, amount: take})
		remaining -= take
		start = position + 1
	}
	return victims, scanned, nil
}

func (b *QuotaPreemptReclaim) prepareLocked(amount int, generation uint64) (PreemptPlan, int, error) {
	if amount <= 0 {
		return PreemptPlan{}, 0, ErrArgument
	}
	if generation != b.generation {
		return PreemptPlan{}, 0, ErrStaleGeneration
	}
	pending := b.pendingLocked()
	if amount > pending {
		return PreemptPlan{}, 0, ErrNoPending
	}
	if len(b.plans) >= b.cfg.MaxPlans {
		return PreemptPlan{}, 0, ErrPlanLimit
	}
	victims, scanned, err := b.selectVictimsLocked(amount)
	if err != nil {
		return PreemptPlan{}, scanned, err
	}
	id := b.nextPlan
	if id == 0 {
		id = 1
	}
	b.nextPlan = id + 1
	b.plans[id] = &planRow{
		id:         id,
		amount:     amount,
		pending:    pending,
		generation: b.generation,
		victims:    victims,
	}
	b.stats.Scanned = scanned
	return PreemptPlan{
		ID:         id,
		Amount:     amount,
		Pending:    pending,
		Victims:    len(victims),
		Generation: b.generation,
	}, scanned, nil
}

// PreparePreempt prepares a reclaim of the given amount. Victims are chosen
// from the least important priority first and never below their guarantee. The
// plan is bound to the generation it was prepared at.
func (b *QuotaPreemptReclaim) PreparePreempt(amount int, generation uint64) (PreemptPlan, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	plan, _, err := b.prepareLocked(amount, generation)
	if err != nil {
		b.stats.Rejected++
		return PreemptPlan{}, err
	}
	return plan, nil
}

func (b *QuotaPreemptReclaim) commitLocked(id uint64, generation uint64) (PreemptReport, error) {
	plan, ok := b.plans[id]
	if !ok {
		return PreemptReport{}, ErrNoPlan
	}
	if generation != b.generation || plan.generation != b.generation {
		return PreemptReport{}, ErrStaleGeneration
	}
	if len(plan.victims) == 0 || plan.amount <= 0 || plan.pending < plan.amount ||
		plan.amount > b.pendingLocked() || len(plan.victims) > b.cfg.MaxScan {
		return PreemptReport{}, ErrPlanStale
	}
	sum := 0
	seen := make(map[string]struct{}, len(plan.victims))
	for _, victim := range plan.victims {
		row, exists := b.tenants[victim.tenant]
		if !exists || victim.amount <= 0 {
			return PreemptReport{}, ErrPlanStale
		}
		if _, duplicate := seen[victim.tenant]; duplicate {
			return PreemptReport{}, ErrPlanStale
		}
		seen[victim.tenant] = struct{}{}
		if row.usage < victim.amount || row.usage-victim.amount < row.guarantee ||
			row.quota < victim.amount || row.quota-victim.amount < row.guarantee {
			return PreemptReport{}, ErrPlanStale
		}
		sum += victim.amount
	}
	if sum != plan.amount {
		return PreemptReport{}, ErrPlanStale
	}

	b.generation++
	for _, victim := range plan.victims {
		row := b.tenants[victim.tenant]
		row.usage -= victim.amount
		row.quota -= victim.amount
		row.revision = b.generation
		b.updateExcessLocked(row)
	}
	b.totalUsage -= plan.amount
	b.totalQuota -= plan.amount
	delete(b.plans, id)
	report := PreemptReport{
		ID:        id,
		Amount:    plan.amount,
		Reclaimed: plan.amount,
		Victims:   len(plan.victims),
		Pending:   b.pendingLocked(),
		Scanned:   len(plan.victims),
		Revision:  b.generation,
	}
	b.lastPreempt = report
	b.stats.Preempted++
	b.stats.Reclaimed += int64(plan.amount)
	b.stats.Scanned = report.Scanned
	return report, nil
}

// CommitPreempt applies one prepared reclaim. The plan and the given
// generation must both belong to the current generation, and the pending
// excess and every victim usage must still cover the plan.
func (b *QuotaPreemptReclaim) CommitPreempt(id uint64, generation uint64) (PreemptReport, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	report, err := b.commitLocked(id, generation)
	if err != nil {
		b.stats.Rejected++
		return PreemptReport{}, err
	}
	return report, nil
}

// AbortPreempt drops one open plan without touching any tenant.
func (b *QuotaPreemptReclaim) AbortPreempt(id uint64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.plans[id]; !ok {
		b.stats.Rejected++
		return ErrNoPlan
	}
	delete(b.plans, id)
	return nil
}

// Preempt prepares and commits one reclaim in a single call.
func (b *QuotaPreemptReclaim) Preempt(amount int) (PreemptReport, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	plan, _, err := b.prepareLocked(amount, b.generation)
	if err != nil {
		b.stats.Rejected++
		return PreemptReport{}, err
	}
	report, err := b.commitLocked(plan.ID, b.generation)
	if err != nil {
		delete(b.plans, plan.ID)
		b.stats.Rejected++
		return PreemptReport{}, err
	}
	return report, nil
}

// PlanCount reports how many reclaim plans are open.
func (b *QuotaPreemptReclaim) PlanCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.plans)
}

const snapshotMagic = "quota-preempt-reclaim"
const snapshotVersion = 1

type snapshotTenant struct {
	Name      string `json:"name"`
	Priority  int    `json:"priority"`
	Guarantee int    `json:"guarantee"`
	Quota     int    `json:"quota"`
	Usage     int    `json:"usage"`
	Revision  uint64 `json:"revision"`
}

type snapshotVictim struct {
	Tenant string `json:"tenant"`
	Amount int    `json:"amount"`
}

type snapshotPlan struct {
	ID         uint64           `json:"id"`
	Amount     int              `json:"amount"`
	Pending    int              `json:"pending"`
	Generation uint64           `json:"generation"`
	Victims    []snapshotVictim `json:"victims"`
}

type snapshotEnvelope struct {
	Magic        string           `json:"magic"`
	Version      int              `json:"version"`
	Config       Config           `json:"config"`
	Capacity     int              `json:"capacity"`
	Generation   uint64           `json:"generation"`
	NextPlan     uint64           `json:"next_plan"`
	Tenants      []snapshotTenant `json:"tenants"`
	Plans        []snapshotPlan   `json:"plans"`
	Stats        Stats            `json:"stats"`
	LastConsume  ConsumeReceipt   `json:"last_consume"`
	LastRelease  ReleaseReceipt   `json:"last_release"`
	LastQuota    QuotaReceipt     `json:"last_quota"`
	LastPreempt  PreemptReport    `json:"last_preempt"`
	LastCapacity CapacityView     `json:"last_capacity"`
}

func (b *QuotaPreemptReclaim) syncStatsLocked() {
	b.stats.Tenants = len(b.tenants)
	b.stats.Capacity = b.capacity
	b.stats.Used = b.totalUsage
	b.stats.Pending = b.pendingLocked()
	b.stats.Revision = b.generation
}

// Snapshot exports the broker as opaque bytes.
func (b *QuotaPreemptReclaim) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.syncStatsLocked()
	envelope := snapshotEnvelope{
		Magic:        snapshotMagic,
		Version:      snapshotVersion,
		Config:       b.cfg,
		Capacity:     b.capacity,
		Generation:   b.generation,
		NextPlan:     b.nextPlan,
		Stats:        b.stats,
		LastConsume:  b.lastConsume,
		LastRelease:  b.lastRelease,
		LastQuota:    b.lastQuota,
		LastPreempt:  b.lastPreempt,
		LastCapacity: b.lastCapacity,
	}
	rows := b.sortedTenantsLocked()
	envelope.Tenants = make([]snapshotTenant, len(rows))
	for i, row := range rows {
		envelope.Tenants[i] = snapshotTenant{
			Name:      row.name,
			Priority:  row.priority,
			Guarantee: row.guarantee,
			Quota:     row.quota,
			Usage:     row.usage,
			Revision:  row.revision,
		}
	}
	ids := make([]uint64, 0, len(b.plans))
	for id := range b.plans {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	envelope.Plans = make([]snapshotPlan, 0, len(ids))
	for _, id := range ids {
		plan := b.plans[id]
		wirePlan := snapshotPlan{
			ID:         plan.id,
			Amount:     plan.amount,
			Pending:    plan.pending,
			Generation: plan.generation,
			Victims:    make([]snapshotVictim, len(plan.victims)),
		}
		for i, victim := range plan.victims {
			wirePlan.Victims[i] = snapshotVictim{Tenant: victim.tenant, Amount: victim.amount}
		}
		envelope.Plans = append(envelope.Plans, wirePlan)
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, ErrSnapshot
	}
	return data, nil
}

func decodeSnapshot(data []byte) (*QuotaPreemptReclaim, error) {
	if len(data) == 0 {
		return nil, ErrSnapshot
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var envelope snapshotEnvelope
	if err := decoder.Decode(&envelope); err != nil {
		return nil, ErrSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, ErrSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion ||
		envelope.Config.MaxTenants <= 0 || envelope.Config.MaxPlans <= 0 ||
		envelope.Config.MaxScan <= 0 || envelope.Capacity <= 0 {
		return nil, ErrSnapshot
	}
	broker := &QuotaPreemptReclaim{
		cfg:          envelope.Config,
		capacity:     envelope.Capacity,
		generation:   envelope.Generation,
		nextPlan:     envelope.NextPlan,
		tenants:      make(map[string]*tenantRow, len(envelope.Tenants)),
		plans:        make(map[uint64]*planRow, len(envelope.Plans)),
		victimOrder:  make([]*tenantRow, 0, len(envelope.Tenants)),
		stats:        envelope.Stats,
		lastConsume:  envelope.LastConsume,
		lastRelease:  envelope.LastRelease,
		lastQuota:    envelope.LastQuota,
		lastPreempt:  envelope.LastPreempt,
		lastCapacity: envelope.LastCapacity,
	}
	for _, wire := range envelope.Tenants {
		if wire.Name == "" {
			return nil, ErrSnapshot
		}
		if _, exists := broker.tenants[wire.Name]; exists {
			return nil, ErrSnapshot
		}
		row := &tenantRow{
			name:        wire.Name,
			priority:    wire.Priority,
			guarantee:   wire.Guarantee,
			quota:       wire.Quota,
			usage:       wire.Usage,
			revision:    wire.Revision,
			victimIndex: -1,
		}
		broker.tenants[row.name] = row
		broker.totalQuota += row.quota
		broker.totalUsage += row.usage
		broker.totalGuarantee += row.guarantee
		broker.victimOrder = append(broker.victimOrder, row)
	}
	sort.Slice(broker.victimOrder, func(i, j int) bool {
		return victimBefore(broker.victimOrder[i], broker.victimOrder[j])
	})
	for i, row := range broker.victimOrder {
		row.victimIndex = i
	}
	broker.excess.rebuild(broker.victimOrder)
	for _, wire := range envelope.Plans {
		if _, exists := broker.plans[wire.ID]; exists {
			return nil, ErrSnapshot
		}
		plan := &planRow{
			id:         wire.ID,
			amount:     wire.Amount,
			pending:    wire.Pending,
			generation: wire.Generation,
			victims:    make([]victimRow, len(wire.Victims)),
		}
		for i, victim := range wire.Victims {
			plan.victims[i] = victimRow{tenant: victim.Tenant, amount: victim.Amount}
		}
		broker.plans[plan.id] = plan
	}
	if broker.nextPlan == 0 {
		broker.nextPlan = 1
	}
	if err := broker.validateLocked(); err != nil {
		return nil, ErrSnapshot
	}
	broker.stats.Restores++
	broker.syncStatsLocked()
	return broker, nil
}

// Restore replaces the whole broker with one exported earlier. The bounds,
// capacity, generation, tenants, open plans and counters of the snapshot are
// restored together; a malformed payload is rejected atomically.
func (b *QuotaPreemptReclaim) Restore(data []byte) error {
	restored, err := decodeSnapshot(data)
	if err != nil {
		b.mu.Lock()
		b.stats.Rejected++
		b.mu.Unlock()
		return ErrSnapshot
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = restored.cfg
	b.capacity = restored.capacity
	b.generation = restored.generation
	b.nextPlan = restored.nextPlan
	b.tenants = restored.tenants
	b.plans = restored.plans
	b.totalUsage = restored.totalUsage
	b.totalQuota = restored.totalQuota
	b.totalGuarantee = restored.totalGuarantee
	b.victimOrder = restored.victimOrder
	b.excess = restored.excess
	b.stats = restored.stats
	b.lastConsume = restored.lastConsume
	b.lastRelease = restored.lastRelease
	b.lastQuota = restored.lastQuota
	b.lastPreempt = restored.lastPreempt
	b.lastCapacity = restored.lastCapacity
	return nil
}

func (b *QuotaPreemptReclaim) validateLocked() error {
	if b.cfg.MaxTenants <= 0 || b.cfg.MaxPlans <= 0 || b.cfg.MaxScan <= 0 ||
		b.capacity <= 0 || len(b.tenants) > b.cfg.MaxTenants ||
		len(b.plans) > b.cfg.MaxPlans || b.nextPlan == 0 {
		return ErrInvariant
	}
	usageTotal := 0
	quotaTotal := 0
	guaranteeTotal := 0
	for name, row := range b.tenants {
		if row == nil || name == "" || row.name != name || row.priority <= 0 ||
			row.guarantee <= 0 || row.quota < row.guarantee || row.usage < 0 ||
			row.usage > row.quota || row.revision == 0 || row.revision > b.generation {
			return ErrInvariant
		}
		usageTotal += row.usage
		quotaTotal += row.quota
		guaranteeTotal += row.guarantee
	}
	if usageTotal != b.totalUsage || quotaTotal != b.totalQuota ||
		guaranteeTotal != b.totalGuarantee || b.totalUsage < 0 ||
		b.totalQuota < 0 || b.totalGuarantee < 0 {
		return ErrInvariant
	}
	if len(b.victimOrder) != len(b.tenants) {
		return ErrInvariant
	}
	for i, row := range b.victimOrder {
		if row == nil || row.victimIndex != i {
			return ErrInvariant
		}
		if i > 0 && victimBefore(row, b.victimOrder[i-1]) {
			return ErrInvariant
		}
	}
	maxID := uint64(0)
	for id, plan := range b.plans {
		if plan == nil || id == 0 || plan.id != id || plan.amount <= 0 ||
			plan.pending < plan.amount || plan.generation > b.generation ||
			len(plan.victims) == 0 {
			return ErrInvariant
		}
		if id > maxID {
			maxID = id
		}
		sum := 0
		seen := make(map[string]struct{}, len(plan.victims))
		for _, victim := range plan.victims {
			if victim.amount <= 0 {
				return ErrInvariant
			}
			if _, exists := b.tenants[victim.tenant]; !exists {
				return ErrInvariant
			}
			if _, duplicate := seen[victim.tenant]; duplicate {
				return ErrInvariant
			}
			seen[victim.tenant] = struct{}{}
			sum += victim.amount
		}
		if sum != plan.amount {
			return ErrInvariant
		}
	}
	if maxID > 0 && b.nextPlan <= maxID {
		return ErrInvariant
	}
	return nil
}

// Validate checks the internal consistency of the broker. Usage above the
// capacity and summed quota above the capacity are normal pending states.
func (b *QuotaPreemptReclaim) Validate() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.validateLocked()
}

// Summary reports the shape of the broker.
func (b *QuotaPreemptReclaim) Summary() Summary {
	b.mu.Lock()
	defer b.mu.Unlock()
	return Summary{
		Tenants:   len(b.tenants),
		Capacity:  b.capacity,
		Used:      b.totalUsage,
		Quota:     b.totalQuota,
		Guarantee: b.totalGuarantee,
		Pending:   b.pendingLocked(),
		Plans:     len(b.plans),
		Revision:  b.generation,
	}
}

// Stats reports the counters of the broker.
func (b *QuotaPreemptReclaim) Stats() Stats {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.syncStatsLocked()
	return b.stats
}

// LastConsume reports the most recent accepted consumption.
func (b *QuotaPreemptReclaim) LastConsume() ConsumeReceipt {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastConsume
}

// LastRelease reports the most recent accepted release.
func (b *QuotaPreemptReclaim) LastRelease() ReleaseReceipt {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastRelease
}

// LastQuota reports the most recent accepted quota change.
func (b *QuotaPreemptReclaim) LastQuota() QuotaReceipt {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastQuota
}

// LastPreempt reports the most recent accepted reclaim.
func (b *QuotaPreemptReclaim) LastPreempt() PreemptReport {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastPreempt
}

// LastCapacity reports the most recent accepted capacity change.
func (b *QuotaPreemptReclaim) LastCapacity() CapacityView {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastCapacity
}
