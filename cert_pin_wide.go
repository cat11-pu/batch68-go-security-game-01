package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"sort"
	"sync"
)

// Errors reported by the pin trust store.
var (
	ErrInvalidConfig   = errors.New("invalid trust config")
	ErrInvalidRequest  = errors.New("invalid trust request")
	ErrHostLimit       = errors.New("host limit reached")
	ErrHostMissing     = errors.New("host policy not found")
	ErrPinPerHostLimit = errors.New("per-host pin limit reached")
	ErrPinDuplicate    = errors.New("pin material already stored")
	ErrPinMissing      = errors.New("pin material not found")
	ErrBadSnapshot     = errors.New("malformed trust snapshot")
	ErrInvariant       = errors.New("pin policy invariant violated")
)

// Pin states reported by the store.
const (
	PinLive    = "live"
	PinRetired = "retired"
)

// Reasons reported by one verification.
const (
	ReasonRetired  = "retired"
	ReasonMismatch = "mismatch"
)

// TrustConfig bounds one pin trust store.
type TrustConfig struct {
	MaxHosts       int
	MaxPinsPerHost int
	MaxVerifyScan  int
}

// PinRecord is the externally visible state of one stored material.
type PinRecord struct {
	Fingerprint string
	State       string
	Generation  uint64
}

// Verdict is the disposition of one verification.
type Verdict struct {
	Accepted    bool
	Reason      string
	Fingerprint string
	Generation  uint64
	Comparisons int
}

// HostPolicy is the visible policy of one host after a change.
type HostPolicy struct {
	Host       string
	Generation uint64
	Live       int
	Retired    int
}

// PinSummary reports the shape of the stored material.
type PinSummary struct {
	Hosts   int
	Stored  int
	Live    int
	Retired int
}

// CompactionReport describes one compaction pass.
type CompactionReport struct {
	Generation uint64
	Before     int
	After      int
	Dropped    int
}

// TrustStats counts the activity of one pin trust store.
type TrustStats struct {
	Hosts         int
	Live          int
	Retired       int
	Added         uint64
	Rotations     uint64
	Verifications uint64
	Accepted      uint64
	Rejected      uint64
	Comparisons   uint64
	Compactions   uint64
	Restores      uint64
}

const (
	snapshotMagic0    byte   = 'C'
	snapshotMagic1    byte   = 'P'
	snapshotMagic2    byte   = 'W'
	snapshotMagic3    byte   = '1'
	snapshotVersion   uint16 = 1
	snapshotHeaderLen        = 14

	snapStateLive    byte = 1
	snapStateRetired byte = 2
)

// pinCell is one internal material record, keyed by its hex fingerprint.
type pinCell struct {
	fingerprint string
	state       string
	generation  uint64
}

// hostCell is one internal host policy.
type hostCell struct {
	generation uint64
	cells      map[string]pinCell
}

// PinTrustStore stores pin material and arbitrates rotation per host.
//
// Every state transition and every verification runs under the same mutex.
// Verification locates a record through the fingerprint index in O(1), so
// the cost of a check does not grow with the number of stored fingerprints.
type PinTrustStore struct {
	cfg TrustConfig

	mu          sync.Mutex
	generation  uint64
	hosts       map[string]*hostCell
	lastCompact CompactionReport
	stats       TrustStats
}

// NewPinTrustStore builds an empty store with the given bounds.
func NewPinTrustStore(cfg TrustConfig) *PinTrustStore {
	return &PinTrustStore{
		cfg:   cfg,
		hosts: make(map[string]*hostCell),
	}
}

// fingerprintOf returns the opaque SHA-256 digest of one raw material.
func fingerprintOf(material string) string {
	sum := sha256.Sum256([]byte(material))
	return hex.EncodeToString(sum[:])
}

func validTrustConfig(cfg TrustConfig) bool {
	return cfg.MaxHosts > 0 && cfg.MaxPinsPerHost > 0 && cfg.MaxVerifyScan > 0
}

// Config returns the bounds the store was built with.
func (s *PinTrustStore) Config() TrustConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// Reconfigure replaces the bounds used by later operations.
func (s *PinTrustStore) Reconfigure(cfg TrustConfig) error {
	if !validTrustConfig(cfg) {
		return ErrInvalidConfig
	}
	s.mu.Lock()
	s.cfg = cfg
	s.mu.Unlock()
	return nil
}

// policyLocked builds the visible policy of a host. Caller holds s.mu.
func (s *PinTrustStore) policyLocked(host string, h *hostCell) HostPolicy {
	policy := HostPolicy{Host: host, Generation: h.generation}
	for _, cell := range h.cells {
		switch cell.state {
		case PinLive:
			policy.Live++
		case PinRetired:
			policy.Retired++
		}
	}
	return policy
}

// totalsLocked counts hosts and records across the store. Caller holds s.mu.
func (s *PinTrustStore) totalsLocked() (hostCount, stored, live, retired int) {
	hostCount = len(s.hosts)
	for _, h := range s.hosts {
		for _, cell := range h.cells {
			stored++
			if cell.state == PinLive {
				live++
			} else {
				retired++
			}
		}
	}
	return hostCount, stored, live, retired
}

func sortedFingerprints(h *hostCell) []string {
	fingerprints := make([]string, 0, len(h.cells))
	for fingerprint := range h.cells {
		fingerprints = append(fingerprints, fingerprint)
	}
	sort.Strings(fingerprints)
	return fingerprints
}

// AddPin stores one active material for a host.
func (s *PinTrustStore) AddPin(host, material string) (PinRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if host == "" || material == "" {
		s.stats.Rejected++
		return PinRecord{}, ErrInvalidRequest
	}

	h := s.hosts[host]
	if h == nil {
		if len(s.hosts) >= s.cfg.MaxHosts {
			s.stats.Rejected++
			return PinRecord{}, ErrHostLimit
		}
		h = &hostCell{cells: make(map[string]pinCell)}
		s.hosts[host] = h
	}

	fingerprint := fingerprintOf(material)
	if _, exists := h.cells[fingerprint]; exists {
		s.stats.Rejected++
		return PinRecord{}, ErrPinDuplicate
	}
	if len(h.cells) >= s.cfg.MaxPinsPerHost {
		s.stats.Rejected++
		return PinRecord{}, ErrPinPerHostLimit
	}

	h.generation++
	s.generation++
	h.cells[fingerprint] = pinCell{
		fingerprint: fingerprint,
		state:       PinLive,
		generation:  h.generation,
	}
	s.stats.Added++

	return PinRecord{Fingerprint: fingerprint, State: PinLive, Generation: h.generation}, nil
}

// RetirePin retires one stored live material of a host.
func (s *PinTrustStore) RetirePin(host, material string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if host == "" || material == "" {
		s.stats.Rejected++
		return ErrInvalidRequest
	}
	h := s.hosts[host]
	if h == nil {
		s.stats.Rejected++
		return ErrHostMissing
	}

	fingerprint := fingerprintOf(material)
	cell, exists := h.cells[fingerprint]
	if !exists || cell.state != PinLive {
		s.stats.Rejected++
		return ErrPinMissing
	}

	cell.state = PinRetired
	h.cells[fingerprint] = cell
	h.generation++
	s.generation++
	return nil
}

// RetireHost retires every live material of a host.
func (s *PinTrustStore) RetireHost(host string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if host == "" {
		s.stats.Rejected++
		return ErrInvalidRequest
	}
	h := s.hosts[host]
	if h == nil {
		s.stats.Rejected++
		return ErrHostMissing
	}

	for fingerprint, cell := range h.cells {
		if cell.state == PinLive {
			cell.state = PinRetired
			h.cells[fingerprint] = cell
		}
	}
	h.generation++
	s.generation++
	return nil
}

// Rotate retires the live set of a host and promotes one new material.
//
// Retiring the old set and installing the promoted fingerprint happen in a
// single critical section. A concurrent Verify therefore observes exactly one
// policy revision: the previous live set or the rotated one, never a
// half-rotated state.
func (s *PinTrustStore) Rotate(host, material string) (HostPolicy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if host == "" || material == "" {
		s.stats.Rejected++
		return HostPolicy{}, ErrInvalidRequest
	}

	h := s.hosts[host]
	if h == nil {
		if len(s.hosts) >= s.cfg.MaxHosts {
			s.stats.Rejected++
			return HostPolicy{}, ErrHostLimit
		}
		h = &hostCell{cells: make(map[string]pinCell)}
		s.hosts[host] = h
	}

	fingerprint := fingerprintOf(material)
	cell, exists := h.cells[fingerprint]
	if !exists && len(h.cells) >= s.cfg.MaxPinsPerHost {
		s.stats.Rejected++
		return HostPolicy{}, ErrPinPerHostLimit
	}

	for currentFingerprint, current := range h.cells {
		if current.state == PinLive && currentFingerprint != fingerprint {
			current.state = PinRetired
			h.cells[currentFingerprint] = current
		}
	}

	h.generation++
	s.generation++
	if !exists {
		h.cells[fingerprint] = pinCell{
			fingerprint: fingerprint,
			state:       PinLive,
			generation:  h.generation,
		}
		s.stats.Added++
	} else {
		cell.state = PinLive
		h.cells[fingerprint] = cell
	}
	s.stats.Rotations++

	return s.policyLocked(host, h), nil
}

// ReplacePolicy replaces the whole live set of a host with the given
// materials. Materials duplicated inside the request are rejected; live
// pins that disappear from the list become retired records.
func (s *PinTrustStore) ReplacePolicy(host string, materials []string) (HostPolicy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if host == "" {
		s.stats.Rejected++
		return HostPolicy{}, ErrInvalidRequest
	}
	if len(materials) == 0 {
		s.stats.Rejected++
		return HostPolicy{}, ErrInvalidRequest
	}

	digests := make([]string, 0, len(materials))
	seen := make(map[string]struct{}, len(materials))
	for _, material := range materials {
		if material == "" {
			s.stats.Rejected++
			return HostPolicy{}, ErrInvalidRequest
		}
		fingerprint := fingerprintOf(material)
		if _, duplicated := seen[fingerprint]; duplicated {
			s.stats.Rejected++
			return HostPolicy{}, ErrPinDuplicate
		}
		seen[fingerprint] = struct{}{}
		digests = append(digests, fingerprint)
	}
	if len(digests) > s.cfg.MaxPinsPerHost {
		s.stats.Rejected++
		return HostPolicy{}, ErrPinPerHostLimit
	}

	h := s.hosts[host]
	if h == nil {
		if len(s.hosts) >= s.cfg.MaxHosts {
			s.stats.Rejected++
			return HostPolicy{}, ErrHostLimit
		}
		h = &hostCell{cells: make(map[string]pinCell)}
		s.hosts[host] = h
	}

	target := make(map[string]struct{}, len(digests))
	for _, fingerprint := range digests {
		target[fingerprint] = struct{}{}
	}
	for fingerprint, cell := range h.cells {
		if cell.state == PinLive {
			if _, keep := target[fingerprint]; !keep {
				cell.state = PinRetired
				h.cells[fingerprint] = cell
			}
		}
	}

	h.generation++
	s.generation++
	for _, fingerprint := range digests {
		cell, exists := h.cells[fingerprint]
		if !exists {
			h.cells[fingerprint] = pinCell{
				fingerprint: fingerprint,
				state:       PinLive,
				generation:  h.generation,
			}
			s.stats.Added++
		} else {
			cell.state = PinLive
			h.cells[fingerprint] = cell
		}
	}

	return s.policyLocked(host, h), nil
}

// Verify checks one presented material against the policy of a host.
// The digest index makes the lookup constant-time; Comparisons reports the
// number of digest comparisons performed for this check.
func (s *PinTrustStore) Verify(host, material string) (Verdict, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.stats.Verifications++
	if host == "" || material == "" {
		s.stats.Rejected++
		return Verdict{}, ErrInvalidRequest
	}
	h := s.hosts[host]
	if h == nil {
		s.stats.Rejected++
		return Verdict{}, ErrHostMissing
	}

	fingerprint := fingerprintOf(material)
	const comparisons = 1
	s.stats.Comparisons += uint64(comparisons)
	generation := h.generation

	cell, found := h.cells[fingerprint]
	if !found {
		s.stats.Rejected++
		return Verdict{
			Accepted:    false,
			Reason:      ReasonMismatch,
			Fingerprint: fingerprint,
			Generation:  generation,
			Comparisons: comparisons,
		}, nil
	}
	if cell.state == PinLive {
		s.stats.Accepted++
		return Verdict{
			Accepted:    true,
			Reason:      "",
			Fingerprint: cell.fingerprint,
			Generation:  generation,
			Comparisons: comparisons,
		}, nil
	}

	s.stats.Rejected++
	return Verdict{
		Accepted:    false,
		Reason:      ReasonRetired,
		Fingerprint: cell.fingerprint,
		Generation:  generation,
		Comparisons: comparisons,
	}, nil
}

// Policy reports the visible policy of one host.
func (s *PinTrustStore) Policy(host string) (HostPolicy, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hosts[host]
	if h == nil {
		return HostPolicy{Host: host}, false
	}
	return s.policyLocked(host, h), true
}

// Pins lists the stored material of one host in fingerprint order.
func (s *PinTrustStore) Pins(host string) ([]PinRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hosts[host]
	if h == nil {
		return nil, false
	}
	fingerprints := sortedFingerprints(h)
	records := make([]PinRecord, 0, len(fingerprints))
	for _, fingerprint := range fingerprints {
		cell := h.cells[fingerprint]
		records = append(records, PinRecord{
			Fingerprint: cell.fingerprint,
			State:       cell.state,
			Generation:  cell.generation,
		})
	}
	return records, true
}

// LiveCount reports how many live materials a host has.
func (s *PinTrustStore) LiveCount(host string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hosts[host]
	if h == nil {
		return 0
	}
	live := 0
	for _, cell := range h.cells {
		if cell.state == PinLive {
			live++
		}
	}
	return live
}

// HostGeneration reports the policy generation of one host.
func (s *PinTrustStore) HostGeneration(host string) (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hosts[host]
	if h == nil {
		return 0, false
	}
	return h.generation, true
}

// Generation reports the store-wide policy revision.
func (s *PinTrustStore) Generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.generation
}

// Compact folds retired material and rotation history out of the record
// tables. Live baselines are preserved; the store-wide generation advances.
func (s *PinTrustStore) Compact() (CompactionReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	before := 0
	dropped := 0
	for _, h := range s.hosts {
		before += len(h.cells)
		for fingerprint, cell := range h.cells {
			if cell.state == PinRetired {
				delete(h.cells, fingerprint)
				dropped++
			}
		}
	}
	after := before - dropped

	s.generation++
	report := CompactionReport{
		Generation: s.generation,
		Before:     before,
		After:      after,
		Dropped:    dropped,
	}
	s.lastCompact = report
	s.stats.Compactions++
	return report, nil
}

// LastCompaction reports the most recent compaction pass.
func (s *PinTrustStore) LastCompaction() CompactionReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastCompact
}

// PinSummary reports the shape of the stored material.
func (s *PinTrustStore) PinSummary() PinSummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	hostCount, stored, live, retired := s.totalsLocked()
	return PinSummary{Hosts: hostCount, Stored: stored, Live: live, Retired: retired}
}

// Stats reports the counters of the store. Gauges are derived from the
// current record tables so the returned snapshot always matches reality.
func (s *PinTrustStore) Stats() TrustStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	stats := s.stats
	hostCount, _, live, retired := s.totalsLocked()
	stats.Hosts = hostCount
	stats.Live = live
	stats.Retired = retired
	return stats
}

// Hosts lists the hosts the store knows about in sorted order.
func (s *PinTrustStore) Hosts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	hosts := make([]string, 0, len(s.hosts))
	for host := range s.hosts {
		hosts = append(hosts, host)
	}
	sort.Strings(hosts)
	return hosts
}

// Validate checks the internal consistency of the store.
func (s *PinTrustStore) Validate() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range s.hosts {
		if h == nil || h.cells == nil {
			return ErrInvariant
		}
		if h.generation > s.generation {
			return ErrInvariant
		}
		for fingerprint, cell := range h.cells {
			if cell.fingerprint != fingerprint {
				return ErrInvariant
			}
			if cell.state != PinLive && cell.state != PinRetired {
				return ErrInvariant
			}
			if cell.generation > h.generation {
				return ErrInvariant
			}
		}
	}
	return nil
}

// snapshotEncoder writes the opaque, versioned snapshot frame.
type snapshotEncoder struct {
	buf []byte
}

func (e *snapshotEncoder) u8(value uint8) {
	e.buf = append(e.buf, value)
}

func (e *snapshotEncoder) u16(value uint16) {
	var encoded [2]byte
	binary.BigEndian.PutUint16(encoded[:], value)
	e.buf = append(e.buf, encoded[:]...)
}

func (e *snapshotEncoder) u32(value uint32) {
	var encoded [4]byte
	binary.BigEndian.PutUint32(encoded[:], value)
	e.buf = append(e.buf, encoded[:]...)
}

func (e *snapshotEncoder) u64(value uint64) {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], value)
	e.buf = append(e.buf, encoded[:]...)
}

func (e *snapshotEncoder) text(value string) {
	e.u32(uint32(len(value)))
	e.buf = append(e.buf, value...)
}

func (s *PinTrustStore) encodeSnapshotLocked() []byte {
	e := &snapshotEncoder{}

	e.u64(uint64(s.cfg.MaxHosts))
	e.u64(uint64(s.cfg.MaxPinsPerHost))
	e.u64(uint64(s.cfg.MaxVerifyScan))
	e.u64(s.generation)

	last := s.lastCompact
	e.u64(last.Generation)
	e.u64(uint64(last.Before))
	e.u64(uint64(last.After))
	e.u64(uint64(last.Dropped))

	_, _, live, retired := s.totalsLocked()
	stats := s.stats
	stats.Hosts = len(s.hosts)
	stats.Live = live
	stats.Retired = retired
	e.u64(uint64(stats.Hosts))
	e.u64(uint64(stats.Live))
	e.u64(uint64(stats.Retired))
	e.u64(stats.Added)
	e.u64(stats.Rotations)
	e.u64(stats.Verifications)
	e.u64(stats.Accepted)
	e.u64(stats.Rejected)
	e.u64(stats.Comparisons)
	e.u64(stats.Compactions)
	e.u64(stats.Restores)

	hosts := make([]string, 0, len(s.hosts))
	for host := range s.hosts {
		hosts = append(hosts, host)
	}
	sort.Strings(hosts)
	e.u64(uint64(len(hosts)))

	for _, host := range hosts {
		h := s.hosts[host]
		e.text(host)
		e.u64(h.generation)
		fingerprints := sortedFingerprints(h)
		e.u64(uint64(len(fingerprints)))
		for _, fingerprint := range fingerprints {
			cell := h.cells[fingerprint]
			e.text(fingerprint)
			if cell.state == PinLive {
				e.u8(snapStateLive)
			} else {
				e.u8(snapStateRetired)
			}
			e.u64(cell.generation)
		}
	}
	return e.buf
}

// Snapshot exports the store as opaque bytes.
func (s *PinTrustStore) Snapshot() ([]byte, error) {
	s.mu.Lock()
	body := s.encodeSnapshotLocked()
	s.mu.Unlock()

	data := make([]byte, snapshotHeaderLen+len(body))
	data[0] = snapshotMagic0
	data[1] = snapshotMagic1
	data[2] = snapshotMagic2
	data[3] = snapshotMagic3
	binary.BigEndian.PutUint16(data[4:6], snapshotVersion)
	binary.BigEndian.PutUint32(data[6:10], uint32(len(body)))
	binary.BigEndian.PutUint32(data[10:14], crc32.ChecksumIEEE(body))
	copy(data[snapshotHeaderLen:], body)
	return data, nil
}

// snapshotDecoder is a bounds-checked reader for snapshot bodies.
type snapshotDecoder struct {
	data []byte
	pos  int
}

func (d *snapshotDecoder) take(length int) ([]byte, error) {
	if length < 0 || d.pos+length > len(d.data) {
		return nil, ErrBadSnapshot
	}
	part := d.data[d.pos : d.pos+length]
	d.pos += length
	return part, nil
}

func (d *snapshotDecoder) u8() (uint8, error) {
	part, err := d.take(1)
	if err != nil {
		return 0, err
	}
	return part[0], nil
}

func (d *snapshotDecoder) u32() (uint32, error) {
	part, err := d.take(4)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(part), nil
}

func (d *snapshotDecoder) u64() (uint64, error) {
	part, err := d.take(8)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint64(part), nil
}

func (d *snapshotDecoder) text() (string, error) {
	length, err := d.u32()
	if err != nil {
		return "", err
	}
	part, err := d.take(int(length))
	if err != nil {
		return "", err
	}
	return string(part), nil
}

func decodeSnapshot(data []byte) (*PinTrustStore, error) {
	if len(data) < snapshotHeaderLen {
		return nil, ErrBadSnapshot
	}
	if data[0] != snapshotMagic0 || data[1] != snapshotMagic1 ||
		data[2] != snapshotMagic2 || data[3] != snapshotMagic3 {
		return nil, ErrBadSnapshot
	}
	if binary.BigEndian.Uint16(data[4:6]) != snapshotVersion {
		return nil, ErrBadSnapshot
	}
	bodyLength := int(binary.BigEndian.Uint32(data[6:10]))
	crcExpected := binary.BigEndian.Uint32(data[10:14])
	if bodyLength < 0 || len(data) != snapshotHeaderLen+bodyLength {
		return nil, ErrBadSnapshot
	}
	body := data[snapshotHeaderLen:]
	if crc32.ChecksumIEEE(body) != crcExpected {
		return nil, ErrBadSnapshot
	}

	d := &snapshotDecoder{data: body}

	cfgMaxHosts, err := d.u64()
	if err != nil {
		return nil, ErrBadSnapshot
	}
	cfgMaxPins, err := d.u64()
	if err != nil {
		return nil, ErrBadSnapshot
	}
	cfgMaxScan, err := d.u64()
	if err != nil {
		return nil, ErrBadSnapshot
	}
	cfg := TrustConfig{
		MaxHosts:       int(cfgMaxHosts),
		MaxPinsPerHost: int(cfgMaxPins),
		MaxVerifyScan:  int(cfgMaxScan),
	}
	if !validTrustConfig(cfg) {
		return nil, ErrBadSnapshot
	}

	generation, err := d.u64()
	if err != nil {
		return nil, ErrBadSnapshot
	}

	compactGeneration, err := d.u64()
	if err != nil {
		return nil, ErrBadSnapshot
	}
	compactBefore, err := d.u64()
	if err != nil {
		return nil, ErrBadSnapshot
	}
	compactAfter, err := d.u64()
	if err != nil {
		return nil, ErrBadSnapshot
	}
	compactDropped, err := d.u64()
	if err != nil {
		return nil, ErrBadSnapshot
	}
	if compactGeneration > generation || compactBefore != compactAfter+compactDropped {
		return nil, ErrBadSnapshot
	}
	lastCompact := CompactionReport{
		Generation: compactGeneration,
		Before:     int(compactBefore),
		After:      int(compactAfter),
		Dropped:    int(compactDropped),
	}

	statsHosts, err := d.u64()
	if err != nil {
		return nil, ErrBadSnapshot
	}
	statsLive, err := d.u64()
	if err != nil {
		return nil, ErrBadSnapshot
	}
	statsRetired, err := d.u64()
	if err != nil {
		return nil, ErrBadSnapshot
	}
	var stats TrustStats
	stats.Hosts = int(statsHosts)
	stats.Live = int(statsLive)
	stats.Retired = int(statsRetired)
	if stats.Added, err = d.u64(); err != nil {
		return nil, ErrBadSnapshot
	}
	if stats.Rotations, err = d.u64(); err != nil {
		return nil, ErrBadSnapshot
	}
	if stats.Verifications, err = d.u64(); err != nil {
		return nil, ErrBadSnapshot
	}
	if stats.Accepted, err = d.u64(); err != nil {
		return nil, ErrBadSnapshot
	}
	if stats.Rejected, err = d.u64(); err != nil {
		return nil, ErrBadSnapshot
	}
	if stats.Comparisons, err = d.u64(); err != nil {
		return nil, ErrBadSnapshot
	}
	if stats.Compactions, err = d.u64(); err != nil {
		return nil, ErrBadSnapshot
	}
	if stats.Restores, err = d.u64(); err != nil {
		return nil, ErrBadSnapshot
	}

	hostCount, err := d.u64()
	if err != nil {
		return nil, ErrBadSnapshot
	}
	if hostCount > 1_000_000 {
		return nil, ErrBadSnapshot
	}
	hosts := make(map[string]*hostCell, int(hostCount))
	var totalLive, totalRetired int

	for hostIndex := uint64(0); hostIndex < hostCount; hostIndex++ {
		host, err := d.text()
		if err != nil || host == "" {
			return nil, ErrBadSnapshot
		}
		if _, duplicated := hosts[host]; duplicated {
			return nil, ErrBadSnapshot
		}
		hostGeneration, err := d.u64()
		if err != nil {
			return nil, ErrBadSnapshot
		}
		recordCount, err := d.u64()
		if err != nil {
			return nil, ErrBadSnapshot
		}
		if recordCount > 10_000_000 {
			return nil, ErrBadSnapshot
		}
		h := &hostCell{
			generation: hostGeneration,
			cells:      make(map[string]pinCell, int(recordCount)),
		}

		for recordIndex := uint64(0); recordIndex < recordCount; recordIndex++ {
			fingerprint, err := d.text()
			if err != nil || fingerprint == "" {
				return nil, ErrBadSnapshot
			}
			stateCode, err := d.u8()
			if err != nil {
				return nil, ErrBadSnapshot
			}
			writeGeneration, err := d.u64()
			if err != nil {
				return nil, ErrBadSnapshot
			}

			var state string
			switch stateCode {
			case snapStateLive:
				state = PinLive
				totalLive++
			case snapStateRetired:
				state = PinRetired
				totalRetired++
			default:
				return nil, ErrBadSnapshot
			}
			if writeGeneration > hostGeneration {
				return nil, ErrBadSnapshot
			}
			if _, duplicated := h.cells[fingerprint]; duplicated {
				return nil, ErrBadSnapshot
			}
			h.cells[fingerprint] = pinCell{
				fingerprint: fingerprint,
				state:       state,
				generation:  writeGeneration,
			}
		}

		if hostGeneration > generation {
			return nil, ErrBadSnapshot
		}
		hosts[host] = h
	}

	if d.pos != len(d.data) {
		return nil, ErrBadSnapshot
	}
	if stats.Hosts != len(hosts) || stats.Live != totalLive || stats.Retired != totalRetired {
		return nil, ErrBadSnapshot
	}

	return &PinTrustStore{
		cfg:         cfg,
		generation:  generation,
		hosts:       hosts,
		lastCompact: lastCompact,
		stats:       stats,
	}, nil
}

// Restore replaces the whole store with one exported earlier. The payload is
// fully decoded and validated before the live state is touched, so a rejected
// snapshot leaves the current policy and counters unchanged.
func (s *PinTrustStore) Restore(data []byte) error {
	restored, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	s.mu.Lock()
	s.cfg = restored.cfg
	s.generation = restored.generation
	s.hosts = restored.hosts
	s.lastCompact = restored.lastCompact
	s.stats = restored.stats
	s.stats.Restores++
	s.mu.Unlock()
	return nil
}
