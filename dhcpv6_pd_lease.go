package task

import (
	"container/heap"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Errors reported by the prefix delegator.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrPoolExists      = errors.New("prefix pool already registered")
	ErrPoolNotFound    = errors.New("prefix pool not found")
	ErrPoolInUse       = errors.New("prefix pool still in use")
	ErrPoolExhausted   = errors.New("prefix pool exhausted")
	ErrDUIDCap         = errors.New("client lease capacity exhausted")
	ErrLeaseCap        = errors.New("delegated lease capacity exhausted")
	ErrLeaseNotFound   = errors.New("lease not found")
	ErrDUIDMismatch    = errors.New("lease belongs to another client")
	ErrLeaseReleased   = errors.New("lease already released")
	ErrLeaseDeclined   = errors.New("lease already declined")
	ErrLeaseExpired    = errors.New("lease expired")
	ErrStaleLease      = errors.New("lease generation is stale")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// Lease states kept by the delegator.
const (
	LeaseActive   = "active"
	LeaseReleased = "released"
	LeaseDeclined = "declined"
	LeaseExpired  = "expired"
	LeaseStale    = "stale"
)

const (
	prefixFree uint8 = iota
	prefixActive
	prefixQuarantined
)

const maxCandidateComparisons = 16

// DelegatorConfig bounds one prefix delegator.
type DelegatorConfig struct {
	MaxPools         int
	MaxLeases        int
	MaxLeasesPerDUID int
	MaxComparisons   int
	QuarantineTTL    int64
}

// Pool is the externally visible state of one prefix pool.
type Pool struct {
	ID          string
	Base        string
	Capacity    int
	Allocated   int
	Quarantined int
	Generation  uint64
}

// Lease is one delegated prefix bound to a client duid.
type Lease struct {
	ID         string
	DUID       string
	Pool       string
	Prefix     string
	State      string
	Expires    int64
	Generation uint64
}

// DelegatorStats counts the activity of one delegator.
type DelegatorStats struct {
	Pools       int
	Leases      int
	Active      int
	Delegated   int
	Renewals    int
	Released    int
	Declined    int
	Expired     int
	Stale       int
	Rejected    int
	Comparisons int
}

// PrefixDelegator allocates prefixes from bounded pools, binds each lease to
// a client duid and quarantines declined prefixes.
type PrefixDelegator struct {
	cfg        DelegatorConfig
	mu         sync.Mutex
	seq        uint64
	pools      map[string]*poolEntry
	leases     map[string]*leaseEntry
	byDUID     map[string]map[string]bool
	quarantine map[string]map[int]int64
	stats      DelegatorStats
}

// poolEntry is one pool and its allocation state. Prefix state is kept in a
// byte per prefix, so finding a free prefix is independent of the number of
// active leases. The heaps make release and expiry O(log n).
type poolEntry struct {
	pool               Pool
	states             []uint8
	cursor             int
	free               intMinHeap
	expiry             leaseExpiryHeap
	quarantine         map[int]int64
	quarantineExpiries quarantineExpiryHeap
}

// leaseEntry is one lease and the state that is not part of its public view.
type leaseEntry struct {
	lease       Lease
	index       int
	order       uint64
	expiryIndex int
}

type intMinHeap []int

func (h intMinHeap) Len() int           { return len(h) }
func (h intMinHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h intMinHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *intMinHeap) Push(x any)        { *h = append(*h, x.(int)) }
func (h *intMinHeap) Pop() any {
	n := len(*h)
	v := (*h)[n-1]
	(*h)[n-1] = 0
	*h = (*h)[:n-1]
	return v
}

type leaseExpiryHeap struct {
	items []*leaseEntry
}

func (h leaseExpiryHeap) Len() int { return len(h.items) }
func (h leaseExpiryHeap) Less(i, j int) bool {
	a, b := h.items[i], h.items[j]
	if a.lease.Expires == b.lease.Expires {
		return a.order < b.order
	}
	return a.lease.Expires < b.lease.Expires
}
func (h leaseExpiryHeap) Swap(i, j int) {
	h.items[i], h.items[j] = h.items[j], h.items[i]
	h.items[i].expiryIndex = i
	h.items[j].expiryIndex = j
}
func (h *leaseExpiryHeap) Push(x any) {
	le := x.(*leaseEntry)
	le.expiryIndex = len(h.items)
	h.items = append(h.items, le)
}
func (h *leaseExpiryHeap) Pop() any {
	n := len(h.items)
	le := h.items[n-1]
	h.items[n-1] = nil
	h.items = h.items[:n-1]
	le.expiryIndex = -1
	return le
}

type quarantineExpiry struct {
	index   int
	expires int64
}

type quarantineExpiryHeap []quarantineExpiry

func (h quarantineExpiryHeap) Len() int { return len(h) }
func (h quarantineExpiryHeap) Less(i, j int) bool {
	if h[i].expires == h[j].expires {
		return h[i].index < h[j].index
	}
	return h[i].expires < h[j].expires
}
func (h quarantineExpiryHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *quarantineExpiryHeap) Push(x any) {
	*h = append(*h, x.(quarantineExpiry))
}
func (h *quarantineExpiryHeap) Pop() any {
	old := *h
	n := len(old)
	v := old[n-1]
	old[n-1] = quarantineExpiry{}
	*h = old[:n-1]
	return v
}

// NewPrefixDelegator builds an empty delegator with the given bounds.
func NewPrefixDelegator(cfg DelegatorConfig) *PrefixDelegator {
	return &PrefixDelegator{
		cfg:        cfg,
		seq:        1,
		pools:      make(map[string]*poolEntry),
		leases:     make(map[string]*leaseEntry),
		byDUID:     make(map[string]map[string]bool),
		quarantine: make(map[string]map[int]int64),
	}
}

// Configure replaces the bounds of the delegator.
func (d *PrefixDelegator) Configure(cfg DelegatorConfig) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !validDelegatorConfig(cfg) {
		return ErrInvalidArgument
	}
	d.cfg = cfg
	return nil
}

// Config returns the bounds the delegator was built with.
func (d *PrefixDelegator) Config() DelegatorConfig {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg
}

// Sequence reports the next logical sequence number.
func (d *PrefixDelegator) Sequence() uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.seq
}

// AddPool registers one prefix pool with the given capacity.
func (d *PrefixDelegator) AddPool(id, base string, capacity int) (Pool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if id == "" || base == "" || capacity <= 0 {
		return Pool{}, ErrInvalidArgument
	}
	if _, ok := d.pools[id]; ok {
		return Pool{}, ErrPoolExists
	}
	if len(d.pools) >= d.cfg.MaxPools {
		return Pool{}, ErrInvalidArgument
	}

	p := &poolEntry{
		pool: Pool{
			ID:         id,
			Base:       base,
			Capacity:   capacity,
			Generation: 1,
		},
		states: make([]uint8, capacity),
	}
	d.pools[id] = p
	d.stats.Pools = len(d.pools)
	return p.pool, nil
}

// Pool returns the public view of one pool.
func (d *PrefixDelegator) Pool(id string) (Pool, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, ok := d.pools[id]
	if !ok {
		return Pool{}, false
	}
	return p.pool, true
}

// Pools reports how many pools are registered.
func (d *PrefixDelegator) Pools() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.pools)
}

// PoolGeneration reports the current generation of one pool.
func (d *PrefixDelegator) PoolGeneration(id string) (uint64, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, ok := d.pools[id]
	if !ok {
		return 0, false
	}
	return p.pool.Generation, true
}

// RemovePool drops one pool that has no active or quarantined prefixes.
func (d *PrefixDelegator) RemovePool(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if id == "" {
		return ErrInvalidArgument
	}
	p, ok := d.pools[id]
	if !ok {
		return ErrPoolNotFound
	}
	if p.pool.Allocated != 0 || p.pool.Quarantined != 0 || len(p.expiry.items) != 0 {
		return ErrPoolInUse
	}
	delete(d.pools, id)
	delete(d.quarantine, id)
	d.stats.Pools = len(d.pools)
	return nil
}

// RenumberPool replaces the base and capacity of a pool, advances its
// generation and invalidates every lease issued under the old generation.
func (d *PrefixDelegator) RenumberPool(id, base string, capacity int) (Pool, int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if id == "" || base == "" || capacity <= 0 {
		return Pool{}, 0, ErrInvalidArgument
	}
	p, ok := d.pools[id]
	if !ok {
		return Pool{}, 0, ErrPoolNotFound
	}
	if p.pool.Generation == math.MaxUint64 {
		return Pool{}, 0, ErrInvalidArgument
	}

	revoked := 0
	for _, le := range p.expiry.items {
		if le.lease.State == LeaseActive {
			le.lease.State = LeaseStale
			d.removeFromDUID(le)
			revoked++
		}
		le.expiryIndex = -1
	}
	p.expiry.items = nil
	d.stats.Active -= revoked
	d.stats.Stale += revoked

	p.pool.Base = base
	p.pool.Capacity = capacity
	p.pool.Allocated = 0
	p.pool.Quarantined = 0
	p.pool.Generation++
	p.states = make([]uint8, capacity)
	p.cursor = 0
	p.free = nil
	p.quarantine = nil
	p.quarantineExpiries = nil
	delete(d.quarantine, id)
	return p.pool, revoked, nil
}

// Delegate allocates one prefix from a pool to a client duid.
func (d *PrefixDelegator) Delegate(duid, pool string, now, ttl int64) (Lease, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if duid == "" || pool == "" || ttl <= 0 || now > math.MaxInt64-ttl {
		return Lease{}, d.reject(ErrInvalidArgument)
	}
	p, ok := d.pools[pool]
	if !ok {
		return Lease{}, d.reject(ErrPoolNotFound)
	}
	if len(d.byDUID[duid]) >= d.cfg.MaxLeasesPerDUID {
		return Lease{}, d.reject(ErrDUIDCap)
	}
	if d.stats.Active >= d.cfg.MaxLeases {
		return Lease{}, d.reject(ErrLeaseCap)
	}

	d.releaseExpiredQuarantines(p, now)
	index, ok := d.takePrefix(p)
	if !ok {
		return Lease{}, d.reject(ErrPoolExhausted)
	}

	order := d.seq
	d.seq++
	le := &leaseEntry{
		lease: Lease{
			ID:         "lease-" + strconv.FormatUint(order, 10),
			DUID:       duid,
			Pool:       pool,
			Prefix:     p.pool.Base + strconv.Itoa(index),
			State:      LeaseActive,
			Expires:    now + ttl,
			Generation: p.pool.Generation,
		},
		index:       index,
		order:       order,
		expiryIndex: -1,
	}
	d.leases[le.lease.ID] = le
	d.addToDUID(le)
	heap.Push(&p.expiry, le)

	p.pool.Allocated++
	d.stats.Active++
	d.stats.Delegated++
	return le.lease, nil
}

// Renew extends one active lease of a client duid.
func (d *PrefixDelegator) Renew(leaseID, duid string, now, ttl int64) (Lease, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if leaseID == "" || duid == "" || ttl <= 0 || now > math.MaxInt64-ttl {
		return Lease{}, d.reject(ErrInvalidArgument)
	}
	le, ok := d.leases[leaseID]
	if !ok {
		return Lease{}, d.reject(ErrLeaseNotFound)
	}
	if le.lease.DUID != duid {
		return Lease{}, d.reject(ErrDUIDMismatch)
	}
	if err := leaseStateError(le.lease.State); err != nil {
		return Lease{}, d.reject(err)
	}
	p, ok := d.pools[le.lease.Pool]
	if !ok || le.lease.Generation != p.pool.Generation {
		d.markStale(le)
		return Lease{}, d.reject(ErrStaleLease)
	}
	if now >= le.lease.Expires {
		return Lease{}, d.reject(ErrLeaseExpired)
	}

	le.lease.Expires = now + ttl
	if le.expiryIndex >= 0 && le.expiryIndex < len(p.expiry.items) {
		heap.Fix(&p.expiry, le.expiryIndex)
	}
	d.stats.Renewals++
	return le.lease, nil
}

// Release returns one active lease to its pool.
func (d *PrefixDelegator) Release(leaseID, duid string, now int64) (Lease, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if leaseID == "" || duid == "" {
		return Lease{}, d.reject(ErrInvalidArgument)
	}
	le, ok := d.leases[leaseID]
	if !ok {
		return Lease{}, d.reject(ErrLeaseNotFound)
	}
	if le.lease.DUID != duid {
		return Lease{}, d.reject(ErrDUIDMismatch)
	}
	if err := leaseStateError(le.lease.State); err != nil {
		return Lease{}, d.reject(err)
	}
	p, ok := d.pools[le.lease.Pool]
	if !ok || le.lease.Generation != p.pool.Generation {
		d.markStale(le)
		return Lease{}, d.reject(ErrStaleLease)
	}
	if now >= le.lease.Expires {
		return Lease{}, d.reject(ErrLeaseExpired)
	}

	d.detachActive(p, le)
	le.lease.State = LeaseReleased
	if le.index >= 0 && le.index < len(p.states) {
		p.states[le.index] = prefixFree
		heap.Push(&p.free, le.index)
	}
	d.stats.Released++
	return le.lease, nil
}

// Decline quarantines one active lease's prefix and marks the lease declined.
func (d *PrefixDelegator) Decline(leaseID, duid string, now int64) (Lease, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if leaseID == "" || duid == "" {
		return Lease{}, d.reject(ErrInvalidArgument)
	}
	le, ok := d.leases[leaseID]
	if !ok {
		return Lease{}, d.reject(ErrLeaseNotFound)
	}
	if le.lease.DUID != duid {
		return Lease{}, d.reject(ErrDUIDMismatch)
	}
	if err := leaseStateError(le.lease.State); err != nil {
		return Lease{}, d.reject(err)
	}
	p, ok := d.pools[le.lease.Pool]
	if !ok || le.lease.Generation != p.pool.Generation {
		d.markStale(le)
		return Lease{}, d.reject(ErrStaleLease)
	}
	if now >= le.lease.Expires {
		return Lease{}, d.reject(ErrLeaseExpired)
	}

	d.detachActive(p, le)
	le.lease.State = LeaseDeclined
	d.stats.Declined++
	if le.index < 0 || le.index >= len(p.states) {
		return le.lease, nil
	}
	if d.cfg.QuarantineTTL == 0 {
		p.states[le.index] = prefixFree
		heap.Push(&p.free, le.index)
		return le.lease, nil
	}

	expires := saturatingAdd(now, d.cfg.QuarantineTTL)
	p.states[le.index] = prefixQuarantined
	if p.quarantine == nil {
		p.quarantine = make(map[int]int64)
	}
	p.quarantine[le.index] = expires
	heap.Push(&p.quarantineExpiries, quarantineExpiry{index: le.index, expires: expires})
	p.pool.Quarantined++
	return le.lease, nil
}

// Lease returns one lease.
func (d *PrefixDelegator) Lease(id string) (Lease, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	le, ok := d.leases[id]
	if !ok {
		return Lease{}, false
	}
	return le.lease, true
}

// LeasesOf lists the active leases of one client duid in ascending order.
func (d *PrefixDelegator) LeasesOf(duid string) []Lease {
	d.mu.Lock()
	defer d.mu.Unlock()
	ids := d.byDUID[duid]
	if len(ids) == 0 {
		return nil
	}
	entries := make([]*leaseEntry, 0, len(ids))
	for id := range ids {
		if le, ok := d.leases[id]; ok {
			entries = append(entries, le)
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].order < entries[j].order })
	out := make([]Lease, len(entries))
	for i, le := range entries {
		out[i] = le.lease
	}
	return out
}

// PoolLeases lists the active leases of one pool in ascending order.
func (d *PrefixDelegator) PoolLeases(pool string) []Lease {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, ok := d.pools[pool]
	if !ok || len(p.expiry.items) == 0 {
		return nil
	}
	entries := append([]*leaseEntry(nil), p.expiry.items...)
	sort.Slice(entries, func(i, j int) bool { return entries[i].order < entries[j].order })
	out := make([]Lease, len(entries))
	for i, le := range entries {
		out[i] = le.lease
	}
	return out
}

// ActiveLeases reports how many leases are active.
func (d *PrefixDelegator) ActiveLeases() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stats.Active
}

// DUIDCount reports how many active leases one client holds.
func (d *PrefixDelegator) DUIDCount(duid string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.byDUID[duid])
}

// PoolFree reports how many prefixes of one pool may still be delegated.
func (d *PrefixDelegator) PoolFree(pool string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, ok := d.pools[pool]
	if !ok {
		return 0
	}
	free := p.pool.Capacity - p.pool.Allocated - p.pool.Quarantined
	if free < 0 {
		return 0
	}
	return free
}

// Expire releases every active lease that expired at or before now.
func (d *PrefixDelegator) Expire(now int64) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	removed := 0
	for _, p := range d.pools {
		for len(p.expiry.items) > 0 && p.expiry.items[0].lease.Expires <= now {
			le := heap.Pop(&p.expiry).(*leaseEntry)
			if le.lease.State != LeaseActive {
				continue
			}
			le.lease.State = LeaseExpired
			d.removeFromDUID(le)
			d.stats.Active--
			if p.pool.Allocated > 0 {
				p.pool.Allocated--
			}
			if le.index >= 0 && le.index < len(p.states) {
				p.states[le.index] = prefixFree
				heap.Push(&p.free, le.index)
			}
			d.stats.Expired++
			removed++
		}
	}
	return removed
}

// NextExpiry reports the earliest active lease expiry of one pool.
func (d *PrefixDelegator) NextExpiry(pool string) (int64, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, ok := d.pools[pool]
	if !ok || len(p.expiry.items) == 0 {
		return 0, false
	}
	return p.expiry.items[0].lease.Expires, true
}

// Stats reports the counters of the delegator.
func (d *PrefixDelegator) Stats() DelegatorStats {
	d.mu.Lock()
	defer d.mu.Unlock()
	stats := d.stats
	stats.Pools = len(d.pools)
	stats.Leases = len(d.leases)
	return stats
}

// Snapshot exports pools, leases, quarantine state and counters.
func (d *PrefixDelegator) Snapshot() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	pools := make([]Pool, 0, len(d.pools))
	for _, p := range d.pools {
		pools = append(pools, p.pool)
	}
	sort.Slice(pools, func(i, j int) bool { return pools[i].ID < pools[j].ID })

	leases := make([]Lease, 0, len(d.leases))
	for _, le := range d.leases {
		leases = append(leases, le.lease)
	}
	sort.Slice(leases, func(i, j int) bool {
		if leases[i].ID == leases[j].ID {
			return leases[i].Prefix < leases[j].Prefix
		}
		return leaseOrder(leases[i].ID) < leaseOrder(leases[j].ID)
	})

	quarantine := make(map[string]map[int]int64)
	for id, p := range d.pools {
		if len(p.quarantine) == 0 {
			continue
		}
		entries := make(map[int]int64, len(p.quarantine))
		for index, expires := range p.quarantine {
			entries[index] = expires
		}
		quarantine[id] = entries
	}

	stats := d.stats
	stats.Pools = len(d.pools)
	stats.Leases = len(d.leases)
	return marshalDelegatorSnapshot(delegatorSnapshot{
		Config:     d.cfg,
		Seq:        d.seq,
		Pools:      pools,
		Leases:     leases,
		Quarantine: quarantine,
		Stats:      stats,
	})
}

// Restore replaces the whole delegator state with a snapshot.
func (d *PrefixDelegator) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap delegatorSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if !validDelegatorConfig(snap.Config) || snap.Seq == 0 || len(snap.Pools) > snap.Config.MaxPools {
		return ErrBadSnapshot
	}

	pools := make(map[string]*poolEntry, len(snap.Pools))
	expectedAllocated := make(map[string]int, len(snap.Pools))
	expectedQuarantined := make(map[string]int, len(snap.Pools))
	for _, pool := range snap.Pools {
		if pool.ID == "" || pool.Base == "" || pool.Capacity <= 0 || pool.Generation == 0 ||
			pool.Allocated < 0 || pool.Quarantined < 0 || pool.Allocated+pool.Quarantined > pool.Capacity {
			return ErrBadSnapshot
		}
		if _, exists := pools[pool.ID]; exists {
			return ErrBadSnapshot
		}
		expectedAllocated[pool.ID] = pool.Allocated
		expectedQuarantined[pool.ID] = pool.Quarantined
		pool.Allocated = 0
		pool.Quarantined = 0
		pools[pool.ID] = &poolEntry{
			pool:   pool,
			states: make([]uint8, pool.Capacity),
		}
	}

	leases := make(map[string]*leaseEntry, len(snap.Leases))
	byDUID := make(map[string]map[string]bool)
	activeByPool := make(map[string]int)
	activePrefixes := make(map[string]map[int]bool)
	activeCount := 0
	var maxOrder uint64
	for _, lease := range snap.Leases {
		if lease.ID == "" || lease.DUID == "" || lease.Pool == "" || lease.Prefix == "" || lease.Generation == 0 ||
			!validLeaseState(lease.State) {
			return ErrBadSnapshot
		}
		order, ok := leaseOrderValue(lease.ID)
		if !ok {
			return ErrBadSnapshot
		}
		if order > maxOrder {
			maxOrder = order
		}
		if _, exists := leases[lease.ID]; exists {
			return ErrBadSnapshot
		}
		p, ok := pools[lease.Pool]
		if !ok {
			return ErrBadSnapshot
		}
		le := &leaseEntry{lease: lease, index: -1, order: order, expiryIndex: -1}
		if lease.State == LeaseActive {
			if lease.Generation != p.pool.Generation {
				return ErrBadSnapshot
			}
			index, ok := prefixIndex(p.pool.Base, lease.Prefix)
			if !ok || index >= p.pool.Capacity {
				return ErrBadSnapshot
			}
			if activePrefixes[lease.Pool] == nil {
				activePrefixes[lease.Pool] = make(map[int]bool)
			}
			if activePrefixes[lease.Pool][index] || p.states[index] != prefixFree {
				return ErrBadSnapshot
			}
			activePrefixes[lease.Pool][index] = true
			p.states[index] = prefixActive
			le.index = index
			activeByPool[lease.Pool]++
			activeCount++
			if byDUID[lease.DUID] == nil {
				byDUID[lease.DUID] = make(map[string]bool)
			}
			byDUID[lease.DUID][lease.ID] = true
			heap.Push(&p.expiry, le)
		}
		leases[lease.ID] = le
	}
	if activeCount > snap.Config.MaxLeases || snap.Seq <= maxOrder {
		return ErrBadSnapshot
	}
	for duid, ids := range byDUID {
		if len(ids) > snap.Config.MaxLeasesPerDUID || duid == "" {
			return ErrBadSnapshot
		}
	}

	for poolID, entries := range snap.Quarantine {
		p, ok := pools[poolID]
		if !ok {
			return ErrBadSnapshot
		}
		if len(entries) > 0 && p.quarantine == nil {
			p.quarantine = make(map[int]int64, len(entries))
		}
		for index, expires := range entries {
			if index < 0 || index >= p.pool.Capacity || p.states[index] != prefixFree {
				return ErrBadSnapshot
			}
			p.states[index] = prefixQuarantined
			p.quarantine[index] = expires
			heap.Push(&p.quarantineExpiries, quarantineExpiry{index: index, expires: expires})
			p.pool.Quarantined++
		}
	}

	for id, p := range pools {
		if p.pool.Allocated != 0 {
			return ErrBadSnapshot
		}
		if expectedAllocated[id] != activeByPool[id] || expectedQuarantined[id] != p.pool.Quarantined {
			return ErrBadSnapshot
		}
		p.pool.Allocated = activeByPool[id]
		p.cursor = p.pool.Capacity
		for index, state := range p.states {
			if state == prefixFree {
				p.free = append(p.free, index)
			}
		}
		heap.Init(&p.free)
	}

	stats := snap.Stats
	if !validStats(stats) || stats.Pools != len(snap.Pools) || stats.Leases != len(snap.Leases) || stats.Active != activeCount {
		return ErrBadSnapshot
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	d.cfg = snap.Config
	d.seq = snap.Seq
	d.pools = pools
	d.leases = leases
	d.byDUID = byDUID
	d.quarantine = make(map[string]map[int]int64)
	for id, p := range pools {
		if len(p.quarantine) > 0 {
			d.quarantine[id] = p.quarantine
		}
	}
	d.stats = stats
	return nil
}

// delegatorSnapshot is the serialized form written by Snapshot.
type delegatorSnapshot struct {
	Config     DelegatorConfig
	Seq        uint64
	Pools      []Pool
	Leases     []Lease
	Quarantine map[string]map[int]int64
	Stats      DelegatorStats
}

// marshalDelegatorSnapshot encodes a snapshot.
func marshalDelegatorSnapshot(snap delegatorSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// validDelegatorConfig reports whether the bounds are usable.
func validDelegatorConfig(cfg DelegatorConfig) bool {
	return cfg.MaxPools > 0 && cfg.MaxLeases > 0 && cfg.MaxLeasesPerDUID > 0 && cfg.MaxComparisons > 0 && cfg.QuarantineTTL >= 0
}

func (d *PrefixDelegator) reject(err error) error {
	d.stats.Rejected++
	return err
}

func (d *PrefixDelegator) addToDUID(le *leaseEntry) {
	ids := d.byDUID[le.lease.DUID]
	if ids == nil {
		ids = make(map[string]bool)
		d.byDUID[le.lease.DUID] = ids
	}
	ids[le.lease.ID] = true
}

func (d *PrefixDelegator) removeFromDUID(le *leaseEntry) {
	ids := d.byDUID[le.lease.DUID]
	if ids == nil {
		return
	}
	delete(ids, le.lease.ID)
	if len(ids) == 0 {
		delete(d.byDUID, le.lease.DUID)
	}
}

func (d *PrefixDelegator) detachActive(p *poolEntry, le *leaseEntry) {
	if le.expiryIndex >= 0 {
		heap.Remove(&p.expiry, le.expiryIndex)
	}
	d.removeFromDUID(le)
	d.stats.Active--
	if p.pool.Allocated > 0 {
		p.pool.Allocated--
	}
}

func (d *PrefixDelegator) markStale(le *leaseEntry) {
	if le.lease.State != LeaseActive {
		return
	}
	p, ok := d.pools[le.lease.Pool]
	if ok {
		d.detachActive(p, le)
		if le.index >= 0 && le.index < len(p.states) && p.states[le.index] == prefixActive {
			p.states[le.index] = prefixFree
			heap.Push(&p.free, le.index)
		}
	} else {
		d.removeFromDUID(le)
		d.stats.Active--
	}
	le.lease.State = LeaseStale
	d.stats.Stale++
}

func (d *PrefixDelegator) comparisonBudget() int {
	budget := d.cfg.MaxComparisons
	if budget > maxCandidateComparisons {
		budget = maxCandidateComparisons
	}
	if budget < 0 {
		return 0
	}
	return budget
}

func (d *PrefixDelegator) releaseExpiredQuarantines(p *poolEntry, now int64) {
	for budget := d.comparisonBudget(); budget > 0 && len(p.quarantineExpiries) > 0; budget-- {
		next := p.quarantineExpiries[0]
		if next.expires > now {
			return
		}
		heap.Pop(&p.quarantineExpiries)
		expires, ok := p.quarantine[next.index]
		if !ok || expires != next.expires || p.states[next.index] != prefixQuarantined {
			continue
		}
		delete(p.quarantine, next.index)
		p.states[next.index] = prefixFree
		if p.pool.Quarantined > 0 {
			p.pool.Quarantined--
		}
		heap.Push(&p.free, next.index)
	}
}

func (d *PrefixDelegator) takePrefix(p *poolEntry) (int, bool) {
	for len(p.free) > 0 {
		index := heap.Pop(&p.free).(int)
		if p.states[index] != prefixFree {
			continue
		}
		p.states[index] = prefixActive
		d.stats.Comparisons++
		return index, true
	}
	if p.cursor < p.pool.Capacity {
		index := p.cursor
		p.cursor++
		p.states[index] = prefixActive
		d.stats.Comparisons++
		return index, true
	}
	return 0, false
}

func leaseStateError(state string) error {
	switch state {
	case LeaseActive:
		return nil
	case LeaseReleased:
		return ErrLeaseReleased
	case LeaseDeclined:
		return ErrLeaseDeclined
	case LeaseExpired:
		return ErrLeaseExpired
	case LeaseStale:
		return ErrStaleLease
	default:
		return ErrLeaseNotFound
	}
}

func validLeaseState(state string) bool {
	switch state {
	case LeaseActive, LeaseReleased, LeaseDeclined, LeaseExpired, LeaseStale:
		return true
	default:
		return false
	}
}

func validStats(stats DelegatorStats) bool {
	return stats.Pools >= 0 && stats.Leases >= 0 && stats.Active >= 0 && stats.Delegated >= 0 &&
		stats.Renewals >= 0 && stats.Released >= 0 && stats.Declined >= 0 && stats.Expired >= 0 &&
		stats.Stale >= 0 && stats.Rejected >= 0 && stats.Comparisons >= 0
}

func leaseOrder(id string) uint64 {
	order, _ := leaseOrderValue(id)
	return order
}

func leaseOrderValue(id string) (uint64, bool) {
	const prefix = "lease-"
	if !strings.HasPrefix(id, prefix) {
		return 0, false
	}
	order, err := strconv.ParseUint(id[len(prefix):], 10, 64)
	if err != nil || order == 0 {
		return 0, false
	}
	return order, true
}

func prefixIndex(base, prefix string) (int, bool) {
	if !strings.HasPrefix(prefix, base) {
		return 0, false
	}
	index, err := strconv.Atoi(prefix[len(base):])
	if err != nil || index < 0 {
		return 0, false
	}
	return index, true
}

func saturatingAdd(a, b int64) int64 {
	if b > 0 && a > math.MaxInt64-b {
		return math.MaxInt64
	}
	if b < 0 && a < math.MinInt64-b {
		return math.MinInt64
	}
	return a + b
}
