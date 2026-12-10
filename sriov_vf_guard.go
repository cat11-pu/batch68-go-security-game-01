package task

import (
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the SR-IOV virtual-function guard.
var (
	ErrConfig        = errors.New("invalid sriov config")
	ErrArgument      = errors.New("invalid sriov argument")
	ErrUnknownPF     = errors.New("unknown sriov physical function")
	ErrDuplicatePF   = errors.New("sriov physical function already registered")
	ErrPFLimit       = errors.New("physical function table full")
	ErrUnknownVF     = errors.New("unknown virtual function")
	ErrDuplicateVF   = errors.New("virtual function already registered")
	ErrVFLimit       = errors.New("virtual function table full")
	ErrVFGeneration  = errors.New("virtual function generation does not match")
	ErrVFDisabled    = errors.New("virtual function is disabled")
	ErrDuplicateMAC  = errors.New("mac address already assigned")
	ErrVLANLimit     = errors.New("vlan table full")
	ErrDuplicateVLAN = errors.New("vlan already assigned")
	ErrTrustDisabled = errors.New("trust bit is disabled by the pf policy")
	ErrTrustLimit    = errors.New("trusted virtual function table full")
	ErrTrustInUse    = errors.New("trusted virtual functions still present")
	ErrSpoof         = errors.New("frame source does not match the virtual function")
	ErrSnapshot      = errors.New("malformed sriov snapshot")
	ErrInvariant     = errors.New("sriov guard invariant violated")
)

// Config bounds one SR-IOV guard. Every bound must be positive. The virtual
// function cap gates new allocations only; existing virtual functions are never
// rejected for exceeding it.
type Config struct {
	MaxPFs          int // physical functions that may be registered at once
	MaxVFsPerPF     int // virtual functions one physical function may hold
	MaxVLANsPerVF   int // vlans one virtual function may carry
	MaxTrustedPerPF int // trusted virtual functions one physical function may hold
	MaxScan         int // entries one operation may inspect
}

// PFView reports one physical function.
type PFView struct {
	PF         string
	VFs        int
	Enabled    int
	Trusted    int
	MACs       int
	VLANs      int
	AllowTrust bool
}

// VFView reports one virtual function.
type VFView struct {
	PF         string
	Index      int
	MAC        string
	VLANs      []uint16
	Enabled    bool
	Trusted    bool
	SpoofCheck bool
	Generation uint64
}

// MACOwnerView reports which virtual function owns one mac address.
type MACOwnerView struct {
	PF    string
	MAC   string
	Index int
}

// FrameReceipt is the outcome of one accepted frame.
type FrameReceipt struct {
	PF         string
	Index      int
	MAC        string
	VLAN       uint16
	Generation uint64
	Trusted    bool
	Scanned    int
	Revision   uint64
}

// ResetReport describes one virtual-function reset.
type ResetReport struct {
	PF         string
	Index      int
	Generation uint64
	MACs       int
	VLANs      int
	Revision   uint64
}

// TrustReport describes one accepted trust-policy change.
type TrustReport struct {
	PF         string
	AllowTrust bool
	Trusted    int
	Revision   uint64
}

// ExpireReport describes one reclaim pass over disabled virtual functions.
type ExpireReport struct {
	PF       string
	Dropped  int
	VFs      int
	Scanned  int
	Revision uint64
}

// Summary reports the shape of the guard.
type Summary struct {
	PFs      int
	VFs      int
	Enabled  int
	Trusted  int
	MACs     int
	VLANs    int
	Revision uint64
}

// Stats counts the activity of one guard.
type Stats struct {
	PFs         int64
	VFs         int64
	Configured  int64
	Enabled     int64
	Disabled    int64
	Resets      int64
	Frames      int64
	Spoofs      int64
	Expired     int64
	Rejected    int64
	Restores    int64
	Scanned     int
	PFsHeld     int
	VFsHeld     int
	TrustedHeld int
	Revision    uint64
}

// vfRow keeps one virtual function and its filters.
type vfRow struct {
	index      int
	mac        string
	vlans      map[uint16]struct{}
	enabled    bool
	trusted    bool
	spoofCheck bool
	generation uint64
}

// pfRow keeps one physical function and its reverse filter indexes.
type pfRow struct {
	pf         string
	allowTrust bool
	vfs        map[int]*vfRow
	macs       map[string]int
	vlans      map[uint16]map[int]struct{}
}

// SRIOVVFGuard arbitrates the physical-function table and the virtual-function
// tables. The physical-function side keeps the trust policy and the reverse
// filters of every virtual function; the virtual-function side keeps the
// generation, the assigned mac, the vlan set and the trust and spoof bits. Both
// sides share one physical-function cap, one virtual-function cap, one vlan cap,
// one trusted cap, one ledger revision and one set of counters.
type SRIOVVFGuard struct {
	cfg Config

	mu         sync.Mutex
	revision   uint64
	pfs        map[string]*pfRow
	lastFrame  FrameReceipt
	lastExpire ExpireReport
	stats      Stats
}

// NewSRIOVVFGuard builds an empty guard with the given bounds.
func NewSRIOVVFGuard(cfg Config) *SRIOVVFGuard {
	return &SRIOVVFGuard{
		cfg: cfg,
		pfs: make(map[string]*pfRow),
	}
}

// Config returns the bounds the guard was built with.
func (g *SRIOVVFGuard) Config() Config {
	return g.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive. The virtual-function and vlan caps gate new allocations only, so a
// configuration may shrink below the virtual functions or vlans already held;
// existing virtual functions keep their filters. A rejected configuration leaves
// the previous bounds untouched.
func (g *SRIOVVFGuard) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision of the whole guard.
func (g *SRIOVVFGuard) Generation() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.revision
}

// PFCount reports how many physical functions are registered.
func (g *SRIOVVFGuard) PFCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.pfs)
}

// PFs lists the registered physical functions in ascending identifier order.
func (g *SRIOVVFGuard) PFs() []PFView {
	g.mu.Lock()
	defer g.mu.Unlock()
	ids := make([]string, 0, len(g.pfs))
	for id := range g.pfs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]PFView, 0, len(ids))
	for _, id := range ids {
		views = append(views, g.pfView(g.pfs[id]))
	}
	return views
}

// PF reports one registered physical function.
func (g *SRIOVVFGuard) PF(pf string) (PFView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	row, ok := g.pfs[pf]
	if !ok {
		return PFView{}, false
	}
	return g.pfView(row), true
}

// VFCount reports how many virtual functions one physical function holds.
func (g *SRIOVVFGuard) VFCount(pf string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	row, ok := g.pfs[pf]
	if !ok {
		return 0
	}
	return len(row.vfs)
}

// VFs lists the virtual functions of one physical function in ascending index
// order.
func (g *SRIOVVFGuard) VFs(pf string) []VFView {
	g.mu.Lock()
	defer g.mu.Unlock()
	row, ok := g.pfs[pf]
	if !ok {
		return nil
	}
	indexes := make([]int, 0, len(row.vfs))
	for index := range row.vfs {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	views := make([]VFView, 0, len(indexes))
	for _, index := range indexes {
		views = append(views, vfView(row.pf, row.vfs[index]))
	}
	return views
}

// VF reports one virtual function.
func (g *SRIOVVFGuard) VF(pf string, index int) (VFView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	row, ok := g.pfs[pf]
	if !ok {
		return VFView{}, false
	}
	vf, ok := row.vfs[index]
	if !ok {
		return VFView{}, false
	}
	return vfView(row.pf, vf), true
}

// MACOwner reports which virtual function owns one mac address.
func (g *SRIOVVFGuard) MACOwner(pf string, mac string) (MACOwnerView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	row, ok := g.pfs[pf]
	if !ok {
		return MACOwnerView{}, false
	}
	index, ok := row.macs[mac]
	if !ok {
		return MACOwnerView{}, false
	}
	return MACOwnerView{PF: pf, MAC: mac, Index: index}, true
}

// VLANMembers lists, in ascending index order, the virtual functions of one
// physical function that carry one vlan.
func (g *SRIOVVFGuard) VLANMembers(pf string, vlan uint16) []int {
	g.mu.Lock()
	defer g.mu.Unlock()
	row, ok := g.pfs[pf]
	if !ok {
		return nil
	}
	members := row.vlans[vlan]
	indexes := make([]int, 0, len(members))
	for index := range members {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	return indexes
}

// TrustedCount reports how many trusted virtual functions one physical function
// holds.
func (g *SRIOVVFGuard) TrustedCount(pf string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	row, ok := g.pfs[pf]
	if !ok {
		return 0
	}
	return trustedCount(row)
}

// AddPF registers one physical function. The identifier must be non-empty, must
// be unique and the physical-function table must still have room. A new physical
// function allows the trust bit, starts at revision zero and holds no virtual
// functions.
func (g *SRIOVVFGuard) AddPF(pf string) (PFView, error) {
	return PFView{}, errNotImplemented
}

// AddVF registers one virtual function. The index must be positive and unique
// inside the physical function, and the virtual-function cap must still have
// room. A new virtual function is enabled at generation one with spoof checking
// on, the trust bit off and no mac or vlan filters.
func (g *SRIOVVFGuard) AddVF(pf string, index int) (VFView, error) {
	return VFView{}, errNotImplemented
}

// ConfigureVF assigns the mac, the vlan set, the spoof-check bit and the trust
// bit of one virtual function. The expected generation must equal the current
// one, the mac must be non-empty and not owned by another virtual function, the
// vlan set must fit the vlan cap and carry no duplicates, and the trust bit
// requires the physical function to allow it and the trusted cap to have room.
// Reconfiguring releases the previous mac and vlan filters.
func (g *SRIOVVFGuard) ConfigureVF(pf string, index int, mac string, vlans []uint16, spoofCheck bool, trusted bool, expectedGen uint64) (VFView, error) {
	return VFView{}, errNotImplemented
}

// EnableVF enables one virtual function. The expected generation must equal the
// current one.
func (g *SRIOVVFGuard) EnableVF(pf string, index int, expectedGen uint64) (VFView, error) {
	return VFView{}, errNotImplemented
}

// DisableVF disables one virtual function and releases its mac and vlan filters.
// The expected generation must equal the current one.
func (g *SRIOVVFGuard) DisableVF(pf string, index int, expectedGen uint64) (VFView, error) {
	return VFView{}, errNotImplemented
}

// ResetVF resets one virtual function. The expected generation must equal the
// current one. An accepted reset disables the virtual function, clears its mac,
// vlan set and trust bit, releases the filters and advances the generation by
// one, so frames carrying the previous generation are rejected.
func (g *SRIOVVFGuard) ResetVF(pf string, index int, expectedGen uint64) (ResetReport, error) {
	return ResetReport{}, errNotImplemented
}

// SetTrustPolicy sets the trust policy of one physical function. Disabling the
// trust bit while trusted virtual functions still exist is rejected.
func (g *SRIOVVFGuard) SetTrustPolicy(pf string, allow bool) (TrustReport, error) {
	return TrustReport{}, errNotImplemented
}

// CheckFrame validates one frame against one virtual function. The virtual
// function must exist and be enabled, the frame generation must equal the
// virtual function generation and the vlan must fit the assigned set. An
// untrusted virtual function must use its assigned mac; a trusted virtual
// function may use any source.
func (g *SRIOVVFGuard) CheckFrame(pf string, index int, srcMAC string, vlan uint16, generation uint64) (FrameReceipt, error) {
	return FrameReceipt{}, errNotImplemented
}

// ExpireDisabled removes the disabled virtual functions of one physical
// function and frees their slots. A pass that removes nothing leaves the revision
// untouched.
func (g *SRIOVVFGuard) ExpireDisabled(pf string) (ExpireReport, error) {
	return ExpireReport{}, errNotImplemented
}

// Snapshot exports the whole guard as opaque bytes.
func (g *SRIOVVFGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard with one exported earlier. Bounds, revision,
// physical functions, trust policies, virtual functions, generations, mac and
// vlan filters and counters are restored together. A payload is never rejected
// because its virtual functions exceed its own cap: the cap gates new
// allocations only. A malformed payload is rejected without changing the current
// guard.
func (g *SRIOVVFGuard) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the guard.
func (g *SRIOVVFGuard) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the guard.
func (g *SRIOVVFGuard) Summary() Summary {
	g.mu.Lock()
	defer g.mu.Unlock()
	summary := Summary{PFs: len(g.pfs), Revision: g.revision}
	for _, row := range g.pfs {
		summary.VFs += len(row.vfs)
		summary.MACs += len(row.macs)
		summary.VLANs += len(row.vlans)
		for _, vf := range row.vfs {
			if vf.enabled {
				summary.Enabled++
			}
			if vf.trusted {
				summary.Trusted++
			}
		}
	}
	return summary
}

// Stats reports the counters of the guard.
func (g *SRIOVVFGuard) Stats() Stats {
	g.mu.Lock()
	defer g.mu.Unlock()
	stats := g.stats
	stats.PFsHeld = len(g.pfs)
	stats.VFsHeld = 0
	stats.TrustedHeld = 0
	for _, row := range g.pfs {
		stats.VFsHeld += len(row.vfs)
		stats.TrustedHeld += trustedCount(row)
	}
	stats.Revision = g.revision
	return stats
}

// LastFrame reports the most recent accepted frame.
func (g *SRIOVVFGuard) LastFrame() FrameReceipt {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lastFrame
}

// LastExpire reports the most recent reclaim pass.
func (g *SRIOVVFGuard) LastExpire() ExpireReport {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lastExpire
}

func (g *SRIOVVFGuard) pfView(row *pfRow) PFView {
	view := PFView{
		PF:         row.pf,
		VFs:        len(row.vfs),
		MACs:       len(row.macs),
		VLANs:      len(row.vlans),
		AllowTrust: row.allowTrust,
		Trusted:    trustedCount(row),
	}
	for _, vf := range row.vfs {
		if vf.enabled {
			view.Enabled++
		}
	}
	return view
}

func vfView(pf string, row *vfRow) VFView {
	vlans := make([]uint16, 0, len(row.vlans))
	for vlan := range row.vlans {
		vlans = append(vlans, vlan)
	}
	sort.Slice(vlans, func(i, j int) bool { return vlans[i] < vlans[j] })
	return VFView{
		PF:         pf,
		Index:      row.index,
		MAC:        row.mac,
		VLANs:      vlans,
		Enabled:    row.enabled,
		Trusted:    row.trusted,
		SpoofCheck: row.spoofCheck,
		Generation: row.generation,
	}
}

func trustedCount(row *pfRow) int {
	count := 0
	for _, vf := range row.vfs {
		if vf.trusted {
			count++
		}
	}
	return count
}
