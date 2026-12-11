package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/maphash"
	"io"
	"math"
	"sort"
	"strconv"
	"sync"
)

// Errors reported by the holder-of-key assertion guard.
var (
	ErrConfig             = errors.New("invalid assertion guard config")
	ErrArgument           = errors.New("invalid assertion guard argument")
	ErrUnknownIDP         = errors.New("unknown identity provider")
	ErrDuplicateIDP       = errors.New("identity provider already registered")
	ErrIDPLimit           = errors.New("identity provider table full")
	ErrUnknownDevice      = errors.New("unknown device")
	ErrDuplicateDevice    = errors.New("device already registered")
	ErrDeviceLimit        = errors.New("device table full")
	ErrDeviceKeyMismatch  = errors.New("assertion is not bound to the active device key")
	ErrUnknownAssertion   = errors.New("unknown assertion")
	ErrDuplicateAssertion = errors.New("assertion already received")
	ErrAssertionLimit     = errors.New("assertion table full")
	ErrAssertionUsed      = errors.New("assertion already consumed")
	ErrAudienceMismatch   = errors.New("assertion audience does not match the device")
	ErrKeyGeneration      = errors.New("stale or future key generation")
	ErrUnknownBegin       = errors.New("unknown consume begin")
	ErrDuplicateBegin     = errors.New("assertion already has a pending consume")
	ErrConsumedLimit      = errors.New("consumed marker budget full")
	ErrSnapshot           = errors.New("malformed assertion snapshot")
	ErrInvariant          = errors.New("assertion guard invariant violated")
)

const (
	hokSnapshotMagic = "HOKSNAP1\n"
	hokSnapshotVer   = 1
	maxSweepScanned  = 64
)

// Config bounds one holder-of-key assertion guard. Every bound must be positive.
type Config struct {
	MaxIDPs       int // identity providers that may be registered
	MaxDevices    int // devices that may be registered
	MaxAssertions int // assertions that may be retained
	MaxUsed       int // consumed markers that may be held
	MaxKeyHistory int // issuer keys one provider may remember
	MaxScan       int // entries one sweep may inspect
}

// IDPView reports one identity provider and its active signing key.
type IDPView struct {
	IDPID         string
	KeyID         string
	KeyGeneration uint64
	Retired       int
	Revision      uint64
}

// KeyRotation is the outcome of one accepted issuer key rotation.
type KeyRotation struct {
	IDPID         string
	KeyID         string
	KeyGeneration uint64
	Retired       string
	Revision      uint64
}

// DeviceView reports one registered device and its holder key.
type DeviceView struct {
	DeviceID      string
	Subject       string
	Audience      string
	KeyID         string
	KeyGeneration uint64
	Assertions    int
	Revision      uint64
}

// AssertionView reports one received holder-of-key assertion.
type AssertionView struct {
	AssertionID   string
	IDPID         string
	DeviceID      string
	Subject       string
	Audience      string
	KeyGeneration uint64
	Consumed      bool
	Revision      uint64
}

// BeginView reports one opened consume phase.
type BeginView struct {
	BeginID       string
	AssertionID   string
	DeviceID      string
	KeyGeneration uint64
	Revision      uint64
}

// ConsumeReceipt is the outcome of one accepted assertion consumption.
type ConsumeReceipt struct {
	AssertionID   string
	BeginID       string
	IDPID         string
	DeviceID      string
	Subject       string
	Audience      string
	KeyGeneration uint64
	Revision      uint64
}

// UsedView reports one consumed marker.
type UsedView struct {
	AssertionID   string
	DeviceID      string
	KeyGeneration uint64
	Revision      uint64
}

// SweepReport describes one sweep over consumed markers.
type SweepReport struct {
	Swept     int
	Remaining int
	Scanned   int
	Revision  uint64
}

// Summary reports the shape of the guard.
type Summary struct {
	IDPs       int
	Devices    int
	Assertions int
	Begins     int
	Used       int
	Revision   uint64
}

// Stats counts the activity of one guard.
type Stats struct {
	IDPsRegistered     int64
	KeyRotations       int64
	DevicesRegistered  int64
	KeyRebinds         int64
	AssertionsReceived int64
	Begins             int64
	Commits            int64
	Aborts             int64
	Sweeps             int64
	Rejected           int64
	Restores           int64
	IDPs               int
	Devices            int
	Assertions         int
	OpenBegins         int
	Used               int
	Revision           uint64
}

// idpRow keeps one identity provider and its bounded issuer key ring.
type idpRow struct {
	idpid         string
	keyID         string
	keyGeneration uint64
	history       []string
	revision      uint64
}

// deviceRow keeps one device and its holder key. Audiences are interned because
// assertions need to retain the exact audience they were received for without
// duplicating the string in every assertion.
type deviceRow struct {
	deviceID      string
	subject       string
	audience      uint32
	assertions    uint32
	keyID         string
	keyGeneration uint64
	revision      uint64
}

// assertionRow is deliberately compact: the assertion identifier lives in the
// guard's arena index and the remaining external strings are represented by
// compact indexes. This keeps one million retained assertions within the
// memory budget.
type assertionRow struct {
	idp                 uint32
	device              uint32
	audience            uint32
	keyGeneration       uint32
	deviceKeyGeneration uint32
	consumed            bool
	revision            uint64
}

// beginRow keeps one opened consume phase and the generations it observed.
type beginRow struct {
	beginID             string
	assertionID         string
	assertion           uint32
	device              uint32
	keyGeneration       uint64
	deviceKeyGeneration uint64
	revision            uint64
}

// usedMarker keeps one consumed marker.
type usedMarker struct {
	assertionID   string
	deviceID      string
	keyGeneration uint64
	revision      uint64
}

// HolderOfKeyAssertionGuard arbitrates the issuer key ring, the device key ring
// and the assertion ledger. Records are stored in compact append-only slices;
// maps only hold O(1) identifier indexes. Assertions are never evicted, so a
// consumed-marker sweep cannot make an assertion consumable again.
type HolderOfKeyAssertionGuard struct {
	cfg Config

	mu                sync.Mutex
	revision          uint64
	idps              map[string]uint32
	idpRows           []idpRow
	devices           map[string]uint32
	deviceRows        []deviceRow
	audiences         []string
	audienceIDs       map[string]uint32
	generations       []uint64
	generationIDs     map[uint64]uint32
	assertionRows     []assertionRow
	assertionHashSeed maphash.Seed
	assertionHashes   []uint64
	assertionSlots    []uint32
	assertionArena    []byte
	assertionOffsets  []uint32
	begins            map[string]*beginRow
	beginByAssertion  map[uint32]string
	nextBegin         uint64
	used              map[string]*usedMarker
	usedOrder         []*usedMarker
	lastConsume       ConsumeReceipt
	lastRotation      KeyRotation
	lastSweep         SweepReport
	stats             Stats
}

// NewHolderOfKeyAssertionGuard builds an empty guard with the given bounds.
func NewHolderOfKeyAssertionGuard(cfg Config) *HolderOfKeyAssertionGuard {
	g := &HolderOfKeyAssertionGuard{
		cfg:              cfg,
		idps:             make(map[string]uint32),
		devices:          make(map[string]uint32),
		audienceIDs:      make(map[string]uint32),
		generationIDs:    make(map[uint64]uint32),
		begins:           make(map[string]*beginRow),
		beginByAssertion: make(map[uint32]string),
		nextBegin:        1,
		used:             make(map[string]*usedMarker),
	}
	g.resetAssertionIndexLocked(initialAssertionIndexSize(cfg.MaxAssertions))
	return g
}

// Config returns the bounds the guard was built with.
func (g *HolderOfKeyAssertionGuard) Config() Config {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the providers, devices, assertions, pending
// begins or consumed markers already held.
func (g *HolderOfKeyAssertionGuard) Configure(cfg Config) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validConfig(cfg) || cfg.MaxIDPs < len(g.idps) || cfg.MaxDevices < len(g.devices) ||
		cfg.MaxAssertions < len(g.assertionRows) || cfg.MaxUsed < len(g.used) {
		return g.reject(ErrConfig)
	}
	for i := range g.idpRows {
		if cfg.MaxKeyHistory < len(g.idpRows[i].history) {
			return g.reject(ErrConfig)
		}
	}
	g.cfg = cfg
	return nil
}

// Generation reports the current revision of the whole guard.
func (g *HolderOfKeyAssertionGuard) Generation() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.revision
}

// RegisterIDP registers one identity provider with its first signing key. The
// first key generation is one.
func (g *HolderOfKeyAssertionGuard) RegisterIDP(idpid, keyID string) (IDPView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if idpid == "" || keyID == "" {
		return IDPView{}, g.reject(ErrArgument)
	}
	if _, ok := g.idps[idpid]; ok {
		return IDPView{}, g.reject(ErrDuplicateIDP)
	}
	if len(g.idpRows) >= g.cfg.MaxIDPs {
		return IDPView{}, g.reject(ErrIDPLimit)
	}

	rev := g.nextRevision()
	row := idpRow{idpid: idpid, keyID: keyID, keyGeneration: 1, revision: rev}
	g.idpRows = append(g.idpRows, row)
	g.idps[idpid] = uint32(len(g.idpRows))
	g.stats.IDPsRegistered++
	return g.idpViewLocked(len(g.idpRows) - 1), nil
}

// RotateIDPKey installs a new issuer signing key. The caller must pass the key
// generation it observed; a stale or future generation is rejected and the
// previous key is retained in the bounded history.
func (g *HolderOfKeyAssertionGuard) RotateIDPKey(idpid, keyID string, generation uint64) (KeyRotation, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if idpid == "" || keyID == "" {
		return KeyRotation{}, g.reject(ErrArgument)
	}
	idx, ok := lookupIndex(g.idps, idpid)
	if !ok {
		return KeyRotation{}, g.reject(ErrUnknownIDP)
	}
	row := &g.idpRows[idx]
	if generation == 0 || generation != row.keyGeneration || row.keyGeneration == math.MaxUint64 {
		return KeyRotation{}, g.reject(ErrKeyGeneration)
	}

	oldKey := row.keyID
	row.history = appendBoundedHistory(row.history, oldKey, g.cfg.MaxKeyHistory)
	row.keyID = keyID
	row.keyGeneration++
	row.revision = g.nextRevision()
	g.stats.KeyRotations++

	rotation := KeyRotation{
		IDPID:         idpid,
		KeyID:         keyID,
		KeyGeneration: row.keyGeneration,
		Retired:       oldKey,
		Revision:      row.revision,
	}
	g.lastRotation = rotation
	return rotation, nil
}

// IDP reports one identity provider.
func (g *HolderOfKeyAssertionGuard) IDP(idpid string) (IDPView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	idx, ok := lookupIndex(g.idps, idpid)
	if !ok {
		return IDPView{}, false
	}
	return g.idpViewLocked(idx), true
}

// IDPs lists the identity provider identifiers in ascending order.
func (g *HolderOfKeyAssertionGuard) IDPs() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]string, len(g.idpRows))
	for i := range g.idpRows {
		out[i] = g.idpRows[i].idpid
	}
	sort.Strings(out)
	return out
}

// IDPCount reports how many identity providers are registered.
func (g *HolderOfKeyAssertionGuard) IDPCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.idpRows)
}

// KeyHistory lists the retired issuer keys of one provider, oldest first.
func (g *HolderOfKeyAssertionGuard) KeyHistory(idpid string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	idx, ok := lookupIndex(g.idps, idpid)
	if !ok {
		return nil
	}
	return append([]string(nil), g.idpRows[idx].history...)
}

// RegisterDevice registers one device with the subject and audience it serves
// and its first holder key.
func (g *HolderOfKeyAssertionGuard) RegisterDevice(deviceID, subject, audience, keyID string) (DeviceView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if deviceID == "" || subject == "" || audience == "" || keyID == "" {
		return DeviceView{}, g.reject(ErrArgument)
	}
	if _, ok := g.devices[deviceID]; ok {
		return DeviceView{}, g.reject(ErrDuplicateDevice)
	}
	if len(g.deviceRows) >= g.cfg.MaxDevices {
		return DeviceView{}, g.reject(ErrDeviceLimit)
	}

	audienceIdx := g.internAudienceLocked(audience)
	rev := g.nextRevision()
	g.deviceRows = append(g.deviceRows, deviceRow{
		deviceID:      deviceID,
		subject:       subject,
		audience:      audienceIdx,
		keyID:         keyID,
		keyGeneration: 1,
		revision:      rev,
	})
	g.devices[deviceID] = uint32(len(g.deviceRows))
	g.stats.DevicesRegistered++
	return g.deviceViewLocked(len(g.deviceRows) - 1), nil
}

// RebindDeviceKey installs a new holder key for one device. The caller must
// pass the device key generation it observed.
func (g *HolderOfKeyAssertionGuard) RebindDeviceKey(deviceID, keyID string, generation uint64) (DeviceView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if deviceID == "" || keyID == "" {
		return DeviceView{}, g.reject(ErrArgument)
	}
	idx, ok := lookupIndex(g.devices, deviceID)
	if !ok {
		return DeviceView{}, g.reject(ErrUnknownDevice)
	}
	row := &g.deviceRows[idx]
	if generation == 0 || generation != row.keyGeneration || row.keyGeneration == math.MaxUint64 {
		return DeviceView{}, g.reject(ErrKeyGeneration)
	}
	row.keyID = keyID
	row.keyGeneration++
	row.revision = g.nextRevision()
	g.stats.KeyRebinds++
	return g.deviceViewLocked(idx), nil
}

// Device reports one registered device.
func (g *HolderOfKeyAssertionGuard) Device(deviceID string) (DeviceView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	idx, ok := lookupIndex(g.devices, deviceID)
	if !ok {
		return DeviceView{}, false
	}
	return g.deviceViewLocked(idx), true
}

// Devices lists the device identifiers in ascending order.
func (g *HolderOfKeyAssertionGuard) Devices() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]string, len(g.deviceRows))
	for i := range g.deviceRows {
		out[i] = g.deviceRows[i].deviceID
	}
	sort.Strings(out)
	return out
}

// DeviceCount reports how many devices are registered.
func (g *HolderOfKeyAssertionGuard) DeviceCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.deviceRows)
}

// ReceiveAssertion records one holder-of-key assertion. The audience must equal
// the device audience, the issuer key generation must equal the provider's
// current generation, and the assertion is bound to the device's current holder
// key.
func (g *HolderOfKeyAssertionGuard) ReceiveAssertion(assertionID, idpid, deviceID, audience string, keyGeneration uint64) (AssertionView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if assertionID == "" || idpid == "" || deviceID == "" || audience == "" {
		return AssertionView{}, g.reject(ErrArgument)
	}
	idpIdx, ok := lookupIndex(g.idps, idpid)
	if !ok {
		return AssertionView{}, g.reject(ErrUnknownIDP)
	}
	deviceIdx, ok := lookupIndex(g.devices, deviceID)
	if !ok {
		return AssertionView{}, g.reject(ErrUnknownDevice)
	}
	if _, ok := g.findAssertionLocked(assertionID); ok {
		return AssertionView{}, g.reject(ErrDuplicateAssertion)
	}
	if len(g.assertionRows) >= g.cfg.MaxAssertions {
		return AssertionView{}, g.reject(ErrAssertionLimit)
	}
	device := &g.deviceRows[deviceIdx]
	if audience != g.audiences[device.audience] {
		return AssertionView{}, g.reject(ErrAudienceMismatch)
	}
	idp := &g.idpRows[idpIdx]
	if keyGeneration == 0 || keyGeneration != idp.keyGeneration {
		return AssertionView{}, g.reject(ErrKeyGeneration)
	}

	rev := g.nextRevision()
	keyGenRef := g.internGenerationLocked(keyGeneration)
	deviceKeyGenRef := g.internGenerationLocked(device.keyGeneration)
	assertionIdx := len(g.assertionRows)
	g.addAssertionIndexLocked(assertionID, assertionIdx)
	g.assertionRows = append(g.assertionRows, assertionRow{
		idp:                 uint32(idpIdx),
		device:              uint32(deviceIdx),
		audience:            device.audience,
		keyGeneration:       keyGenRef,
		deviceKeyGeneration: deviceKeyGenRef,
		revision:            rev,
	})
	device.assertions++
	device.revision = rev
	g.stats.AssertionsReceived++
	return g.assertionViewLocked(assertionID, assertionIdx), nil
}

// Assertion reports one received assertion.
func (g *HolderOfKeyAssertionGuard) Assertion(assertionID string) (AssertionView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	idx, ok := g.findAssertionLocked(assertionID)
	if !ok {
		return AssertionView{}, false
	}
	return g.assertionViewLocked(assertionID, idx), true
}

// Assertions lists the assertion identifiers in ascending order.
func (g *HolderOfKeyAssertionGuard) Assertions() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.assertionIDsLocked()
}

// AssertionCount reports how many assertions are retained.
func (g *HolderOfKeyAssertionGuard) AssertionCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.assertionRows)
}

// BeginConsume opens the first phase of assertion consumption. The caller must
// pass the issuer key generation it observed; the assertion must still be bound
// to the device's active holder key. Opening a phase does not consume the
// assertion.
func (g *HolderOfKeyAssertionGuard) BeginConsume(assertionID, deviceID string, keyGeneration uint64) (BeginView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if assertionID == "" || deviceID == "" {
		return BeginView{}, g.reject(ErrArgument)
	}
	assertionIdx, ok := g.findAssertionLocked(assertionID)
	if !ok {
		return BeginView{}, g.reject(ErrUnknownAssertion)
	}
	deviceIdx, ok := lookupIndex(g.devices, deviceID)
	if !ok {
		return BeginView{}, g.reject(ErrUnknownDevice)
	}
	assertion := &g.assertionRows[assertionIdx]
	if deviceIdx != int(assertion.device) {
		return BeginView{}, g.reject(ErrDeviceKeyMismatch)
	}
	if assertion.consumed {
		return BeginView{}, g.reject(ErrAssertionUsed)
	}
	if _, ok := g.beginByAssertion[uint32(assertionIdx)]; ok {
		return BeginView{}, g.reject(ErrDuplicateBegin)
	}

	idpIdx, ok := validRowIndex(assertion.idp, len(g.idpRows))
	if !ok {
		return BeginView{}, g.reject(ErrInvariant)
	}
	idp := &g.idpRows[idpIdx]
	assertionKeyGen, keyOK := generationValue(assertion.keyGeneration, g.generations)
	assertionDeviceGen, deviceGenOK := generationValue(assertion.deviceKeyGeneration, g.generations)
	if !keyOK || !deviceGenOK {
		return BeginView{}, g.reject(ErrInvariant)
	}
	if keyGeneration == 0 || keyGeneration != assertionKeyGen || keyGeneration != idp.keyGeneration {
		return BeginView{}, g.reject(ErrKeyGeneration)
	}
	device := &g.deviceRows[deviceIdx]
	if device.keyGeneration != assertionDeviceGen {
		return BeginView{}, g.reject(ErrDeviceKeyMismatch)
	}
	if device.audience != assertion.audience {
		return BeginView{}, g.reject(ErrAudienceMismatch)
	}

	beginID := g.newBeginIDLocked()
	rev := g.nextRevision()
	begin := &beginRow{
		beginID:             beginID,
		assertionID:         assertionID,
		assertion:           uint32(assertionIdx),
		device:              uint32(deviceIdx),
		keyGeneration:       keyGeneration,
		deviceKeyGeneration: device.keyGeneration,
		revision:            rev,
	}
	g.begins[beginID] = begin
	g.beginByAssertion[uint32(assertionIdx)] = beginID
	g.stats.Begins++
	return BeginView{
		BeginID:       beginID,
		AssertionID:   assertionID,
		DeviceID:      deviceID,
		KeyGeneration: keyGeneration,
		Revision:      rev,
	}, nil
}

// Begin reports one opened consume phase.
func (g *HolderOfKeyAssertionGuard) Begin(beginID string) (BeginView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	begin, ok := g.begins[beginID]
	if !ok {
		return BeginView{}, false
	}
	return g.beginViewLocked(begin), true
}

// CommitConsume finishes the second phase. The issuer key generation, the
// device holder key and the consumed marker must all still match; a rotation,
// rebind or earlier consumption between the two phases invalidates the begin.
func (g *HolderOfKeyAssertionGuard) CommitConsume(beginID string, keyGeneration uint64) (ConsumeReceipt, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if beginID == "" {
		return ConsumeReceipt{}, g.reject(ErrArgument)
	}
	begin, ok := g.begins[beginID]
	if !ok {
		return ConsumeReceipt{}, g.reject(ErrUnknownBegin)
	}
	assertionIdx, ok := validRowIndex(begin.assertion, len(g.assertionRows))
	if !ok {
		return ConsumeReceipt{}, g.reject(ErrInvariant)
	}
	assertion := &g.assertionRows[assertionIdx]
	idpIdx, ok := validRowIndex(assertion.idp, len(g.idpRows))
	if !ok {
		return ConsumeReceipt{}, g.reject(ErrInvariant)
	}
	deviceIdx, ok := validRowIndex(begin.device, len(g.deviceRows))
	if !ok || int(assertion.device) != deviceIdx {
		return ConsumeReceipt{}, g.reject(ErrInvariant)
	}

	idp := &g.idpRows[idpIdx]
	assertionKeyGen, keyOK := generationValue(assertion.keyGeneration, g.generations)
	assertionDeviceGen, deviceGenOK := generationValue(assertion.deviceKeyGeneration, g.generations)
	if !keyOK || !deviceGenOK {
		return ConsumeReceipt{}, g.reject(ErrInvariant)
	}
	if keyGeneration == 0 || keyGeneration != begin.keyGeneration ||
		keyGeneration != assertionKeyGen || keyGeneration != idp.keyGeneration {
		return ConsumeReceipt{}, g.reject(ErrKeyGeneration)
	}
	device := &g.deviceRows[deviceIdx]
	if device.keyGeneration != begin.deviceKeyGeneration ||
		device.keyGeneration != assertionDeviceGen {
		return ConsumeReceipt{}, g.reject(ErrDeviceKeyMismatch)
	}
	if device.audience != assertion.audience {
		return ConsumeReceipt{}, g.reject(ErrAudienceMismatch)
	}
	if assertion.consumed {
		return ConsumeReceipt{}, g.reject(ErrAssertionUsed)
	}
	if _, ok := g.used[begin.assertionID]; ok {
		return ConsumeReceipt{}, g.reject(ErrAssertionUsed)
	}
	if len(g.used) >= g.cfg.MaxUsed {
		return ConsumeReceipt{}, g.reject(ErrConsumedLimit)
	}

	rev := g.nextRevision()
	assertion.consumed = true
	assertion.revision = rev
	marker := &usedMarker{
		assertionID:   begin.assertionID,
		deviceID:      device.deviceID,
		keyGeneration: assertionKeyGen,
		revision:      rev,
	}
	g.used[marker.assertionID] = marker
	g.usedOrder = append(g.usedOrder, marker)
	delete(g.begins, beginID)
	delete(g.beginByAssertion, begin.assertion)
	g.stats.Commits++

	receipt := ConsumeReceipt{
		AssertionID:   begin.assertionID,
		BeginID:       beginID,
		IDPID:         idp.idpid,
		DeviceID:      device.deviceID,
		Subject:       device.subject,
		Audience:      g.audiences[assertion.audience],
		KeyGeneration: assertionKeyGen,
		Revision:      rev,
	}
	g.lastConsume = receipt
	return receipt, nil
}

// AbortConsume abandons one opened consume phase without consuming the
// assertion.
func (g *HolderOfKeyAssertionGuard) AbortConsume(beginID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if beginID == "" {
		return g.reject(ErrArgument)
	}
	begin, ok := g.begins[beginID]
	if !ok {
		return g.reject(ErrUnknownBegin)
	}
	g.nextRevision()
	delete(g.begins, beginID)
	delete(g.beginByAssertion, begin.assertion)
	g.stats.Aborts++
	return nil
}

// PendingBegins reports how many consume phases are open.
func (g *HolderOfKeyAssertionGuard) PendingBegins() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.begins)
}

// Used reports the consumed marker of one assertion.
func (g *HolderOfKeyAssertionGuard) Used(assertionID string) (UsedView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	marker, ok := g.used[assertionID]
	if !ok {
		return UsedView{}, false
	}
	return UsedView{
		AssertionID:   marker.assertionID,
		DeviceID:      marker.deviceID,
		KeyGeneration: marker.keyGeneration,
		Revision:      marker.revision,
	}, true
}

// ConsumedCount reports how many consumed markers are held.
func (g *HolderOfKeyAssertionGuard) ConsumedCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.used)
}

// SweepConsumed keeps at most the given number of the newest consumed markers
// and drops the rest. Dropping a marker never makes the assertion consumable
// again.
func (g *HolderOfKeyAssertionGuard) SweepConsumed(keep int) (SweepReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if keep < 0 || keep > g.cfg.MaxUsed {
		return SweepReport{}, g.reject(ErrArgument)
	}
	candidates := len(g.usedOrder) - keep
	if candidates < 0 {
		candidates = 0
	}
	limit := g.cfg.MaxScan
	if limit > maxSweepScanned {
		limit = maxSweepScanned
	}
	if candidates > limit {
		candidates = limit
	}
	for i := 0; i < candidates; i++ {
		marker := g.usedOrder[i]
		delete(g.used, marker.assertionID)
		g.usedOrder[i] = nil
	}
	if candidates > 0 {
		g.usedOrder = g.usedOrder[candidates:]
	}
	rev := g.nextRevision()
	g.stats.Sweeps++
	report := SweepReport{
		Swept:     candidates,
		Remaining: len(g.used),
		Scanned:   candidates,
		Revision:  rev,
	}
	// LastSweep describes the state transition; the per-call scan count is
	// returned to the caller without becoming persistent guard state.
	g.lastSweep = SweepReport{Swept: report.Swept, Remaining: report.Remaining, Revision: report.Revision}
	return report, nil
}

type hokSnapshot struct {
	Version      int                 `json:"version"`
	Config       Config              `json:"config"`
	Revision     uint64              `json:"revision"`
	NextBegin    uint64              `json:"next_begin"`
	Audiences    []string            `json:"audiences"`
	Generations  []uint64            `json:"generations"`
	IDPs         []hokSnapshotIDP    `json:"idps"`
	Devices      []hokSnapshotDevice `json:"devices"`
	Assertions   []hokSnapshotAssert `json:"assertions"`
	Begins       []hokSnapshotBegin  `json:"begins"`
	Used         []hokSnapshotUsed   `json:"used"`
	LastConsume  ConsumeReceipt      `json:"last_consume"`
	LastRotation KeyRotation         `json:"last_rotation"`
	LastSweep    SweepReport         `json:"last_sweep"`
	Stats        Stats               `json:"stats"`
}

type hokSnapshotIDP struct {
	IDPID         string   `json:"id"`
	KeyID         string   `json:"key"`
	KeyGeneration uint64   `json:"generation"`
	History       []string `json:"history"`
	Revision      uint64   `json:"revision"`
}

type hokSnapshotDevice struct {
	DeviceID      string `json:"id"`
	Subject       string `json:"subject"`
	Audience      string `json:"audience"`
	KeyID         string `json:"key"`
	KeyGeneration uint64 `json:"generation"`
	Assertions    int    `json:"assertions"`
	Revision      uint64 `json:"revision"`
}

type hokSnapshotAssert struct {
	AssertionID         string `json:"id"`
	IDPID               string `json:"idp"`
	DeviceID            string `json:"device"`
	Audience            string `json:"audience"`
	KeyGeneration       uint64 `json:"generation"`
	DeviceKeyGeneration uint64 `json:"device_generation"`
	Consumed            bool   `json:"consumed"`
	Revision            uint64 `json:"revision"`
}

type hokSnapshotBegin struct {
	BeginID             string `json:"id"`
	AssertionID         string `json:"assertion"`
	DeviceID            string `json:"device"`
	KeyGeneration       uint64 `json:"generation"`
	DeviceKeyGeneration uint64 `json:"device_generation"`
	Revision            uint64 `json:"revision"`
}

type hokSnapshotUsed struct {
	AssertionID   string `json:"assertion"`
	DeviceID      string `json:"device"`
	KeyGeneration uint64 `json:"generation"`
	Revision      uint64 `json:"revision"`
}

// Snapshot exports the whole guard as opaque bytes.
func (g *HolderOfKeyAssertionGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snap := hokSnapshot{
		Version:      hokSnapshotVer,
		Config:       g.cfg,
		Revision:     g.revision,
		NextBegin:    g.nextBegin,
		Audiences:    append([]string(nil), g.audiences...),
		Generations:  append([]uint64(nil), g.generations...),
		LastConsume:  g.lastConsume,
		LastRotation: g.lastRotation,
		LastSweep:    g.lastSweep,
		Stats:        g.statsViewLocked(),
	}
	snap.IDPs = make([]hokSnapshotIDP, 0, len(g.idpRows))
	for i := range g.idpRows {
		row := &g.idpRows[i]
		snap.IDPs = append(snap.IDPs, hokSnapshotIDP{
			IDPID:         row.idpid,
			KeyID:         row.keyID,
			KeyGeneration: row.keyGeneration,
			History:       append([]string(nil), row.history...),
			Revision:      row.revision,
		})
	}
	snap.Devices = make([]hokSnapshotDevice, 0, len(g.deviceRows))
	for i := range g.deviceRows {
		row := &g.deviceRows[i]
		snap.Devices = append(snap.Devices, hokSnapshotDevice{
			DeviceID:      row.deviceID,
			Subject:       row.subject,
			Audience:      g.audiences[row.audience],
			KeyID:         row.keyID,
			KeyGeneration: row.keyGeneration,
			Assertions:    int(row.assertions),
			Revision:      row.revision,
		})
	}
	ids := g.assertionIDsLocked()
	snap.Assertions = make([]hokSnapshotAssert, 0, len(ids))
	for _, assertionID := range ids {
		idx, _ := g.findAssertionLocked(assertionID)
		row := &g.assertionRows[idx]
		snap.Assertions = append(snap.Assertions, hokSnapshotAssert{
			AssertionID:         assertionID,
			IDPID:               g.idpRows[row.idp].idpid,
			DeviceID:            g.deviceRows[row.device].deviceID,
			Audience:            g.audiences[row.audience],
			KeyGeneration:       g.generations[row.keyGeneration],
			DeviceKeyGeneration: g.generations[row.deviceKeyGeneration],
			Consumed:            row.consumed,
			Revision:            row.revision,
		})
	}
	beginIDs := make([]string, 0, len(g.begins))
	for beginID := range g.begins {
		beginIDs = append(beginIDs, beginID)
	}
	sort.Strings(beginIDs)
	snap.Begins = make([]hokSnapshotBegin, 0, len(beginIDs))
	for _, beginID := range beginIDs {
		begin := g.begins[beginID]
		snap.Begins = append(snap.Begins, hokSnapshotBegin{
			BeginID:             begin.beginID,
			AssertionID:         begin.assertionID,
			DeviceID:            g.deviceRows[begin.device].deviceID,
			KeyGeneration:       begin.keyGeneration,
			DeviceKeyGeneration: begin.deviceKeyGeneration,
			Revision:            begin.revision,
		})
	}
	snap.Used = make([]hokSnapshotUsed, 0, len(g.usedOrder))
	for _, marker := range g.usedOrder {
		snap.Used = append(snap.Used, hokSnapshotUsed{
			AssertionID:   marker.assertionID,
			DeviceID:      marker.deviceID,
			KeyGeneration: marker.keyGeneration,
			Revision:      marker.revision,
		})
	}

	payload, err := json.Marshal(&snap)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(hokSnapshotMagic)+len(payload))
	out = append(out, hokSnapshotMagic...)
	out = append(out, payload...)
	return out, nil
}

// Restore replaces the whole guard with one exported earlier. Bounds, issuer and
// device key rings, assertions, open phases, markers and counters are restored
// together; a malformed payload is rejected atomically.
func (g *HolderOfKeyAssertionGuard) Restore(data []byte) error {
	if len(data) <= len(hokSnapshotMagic) || !bytes.HasPrefix(data, []byte(hokSnapshotMagic)) {
		return fmt.Errorf("%w: missing snapshot header", ErrSnapshot)
	}
	dec := json.NewDecoder(bytes.NewReader(data[len(hokSnapshotMagic):]))
	dec.DisallowUnknownFields()
	var snap hokSnapshot
	if err := dec.Decode(&snap); err != nil {
		return fmt.Errorf("%w: %v", ErrSnapshot, err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: trailing snapshot data", ErrSnapshot)
	}

	restored, err := buildGuardFromSnapshot(snap)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSnapshot, err)
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = restored.cfg
	g.revision = restored.revision
	g.idps = restored.idps
	g.idpRows = restored.idpRows
	g.devices = restored.devices
	g.deviceRows = restored.deviceRows
	g.audiences = restored.audiences
	g.audienceIDs = restored.audienceIDs
	g.generations = restored.generations
	g.generationIDs = restored.generationIDs
	g.assertionRows = restored.assertionRows
	g.assertionHashSeed = restored.assertionHashSeed
	g.assertionHashes = restored.assertionHashes
	g.assertionSlots = restored.assertionSlots
	g.assertionArena = restored.assertionArena
	g.assertionOffsets = restored.assertionOffsets
	g.begins = restored.begins
	g.beginByAssertion = restored.beginByAssertion
	g.nextBegin = restored.nextBegin
	g.used = restored.used
	g.usedOrder = restored.usedOrder
	g.lastConsume = restored.lastConsume
	g.lastRotation = restored.lastRotation
	g.lastSweep = restored.lastSweep
	g.stats = restored.stats
	return nil
}

func buildGuardFromSnapshot(snap hokSnapshot) (*HolderOfKeyAssertionGuard, error) {
	if snap.Version != hokSnapshotVer || !validConfig(snap.Config) {
		return nil, errors.New("invalid version or bounds")
	}
	if snap.NextBegin == 0 || snap.Stats.Revision != snap.Revision {
		return nil, errors.New("invalid revision state")
	}
	g := &HolderOfKeyAssertionGuard{
		cfg:              snap.Config,
		revision:         snap.Revision,
		idps:             make(map[string]uint32, len(snap.IDPs)),
		devices:          make(map[string]uint32, len(snap.Devices)),
		audienceIDs:      make(map[string]uint32, len(snap.Audiences)),
		generationIDs:    make(map[uint64]uint32, len(snap.Generations)),
		begins:           make(map[string]*beginRow, len(snap.Begins)),
		beginByAssertion: make(map[uint32]string, len(snap.Begins)),
		nextBegin:        snap.NextBegin,
		used:             make(map[string]*usedMarker, len(snap.Used)),
		usedOrder:        make([]*usedMarker, 0, len(snap.Used)),
		lastConsume:      snap.LastConsume,
		lastRotation:     snap.LastRotation,
		lastSweep:        snap.LastSweep,
		stats:            snap.Stats,
	}
	g.resetAssertionIndexLocked(initialAssertionIndexSize(len(snap.Assertions)))
	if len(snap.IDPs) > snap.Config.MaxIDPs || len(snap.Devices) > snap.Config.MaxDevices ||
		len(snap.Assertions) > snap.Config.MaxAssertions || len(snap.Used) > snap.Config.MaxUsed {
		return nil, errors.New("snapshot exceeds bounds")
	}
	g.audiences = append([]string(nil), snap.Audiences...)
	for i, audience := range g.audiences {
		if audience == "" {
			return nil, errors.New("empty audience")
		}
		if _, ok := g.audienceIDs[audience]; ok {
			return nil, errors.New("duplicate audience")
		}
		g.audienceIDs[audience] = uint32(i)
	}
	g.generations = append([]uint64(nil), snap.Generations...)
	for i, generation := range g.generations {
		if generation == 0 {
			return nil, errors.New("invalid generation")
		}
		if _, ok := g.generationIDs[generation]; ok {
			return nil, errors.New("duplicate generation")
		}
		g.generationIDs[generation] = uint32(i)
	}
	for i, rec := range snap.IDPs {
		if rec.IDPID == "" || rec.KeyID == "" || rec.KeyGeneration == 0 || rec.Revision == 0 ||
			len(rec.History) > snap.Config.MaxKeyHistory {
			return nil, errors.New("invalid identity provider")
		}
		if _, ok := g.idps[rec.IDPID]; ok {
			return nil, errors.New("duplicate identity provider")
		}
		for _, keyID := range rec.History {
			if keyID == "" {
				return nil, errors.New("empty retired key")
			}
		}
		g.idpRows = append(g.idpRows, idpRow{
			idpid: rec.IDPID, keyID: rec.KeyID, keyGeneration: rec.KeyGeneration,
			history: append([]string(nil), rec.History...), revision: rec.Revision,
		})
		g.idps[rec.IDPID] = uint32(i + 1)
	}
	for i, rec := range snap.Devices {
		if rec.DeviceID == "" || rec.Subject == "" || rec.Audience == "" || rec.KeyID == "" ||
			rec.KeyGeneration == 0 || rec.Assertions < 0 || uint64(rec.Assertions) > math.MaxUint32 || rec.Revision == 0 {
			return nil, errors.New("invalid device")
		}
		if _, ok := g.devices[rec.DeviceID]; ok {
			return nil, errors.New("duplicate device")
		}
		audienceIdx, ok := g.audienceIDs[rec.Audience]
		if !ok {
			return nil, errors.New("unknown device audience")
		}
		g.deviceRows = append(g.deviceRows, deviceRow{
			deviceID: rec.DeviceID, subject: rec.Subject, audience: audienceIdx,
			keyID: rec.KeyID, keyGeneration: rec.KeyGeneration,
			assertions: uint32(rec.Assertions), revision: rec.Revision,
		})
		g.devices[rec.DeviceID] = uint32(i + 1)
	}
	for i, rec := range snap.Assertions {
		if rec.AssertionID == "" || rec.IDPID == "" || rec.DeviceID == "" || rec.Audience == "" ||
			rec.KeyGeneration == 0 || rec.DeviceKeyGeneration == 0 || rec.Revision == 0 {
			return nil, errors.New("invalid assertion")
		}
		if _, ok := g.findAssertionLocked(rec.AssertionID); ok {
			return nil, errors.New("duplicate assertion")
		}
		idpIdx, ok := lookupIndex(g.idps, rec.IDPID)
		if !ok {
			return nil, errors.New("unknown assertion provider")
		}
		deviceIdx, ok := lookupIndex(g.devices, rec.DeviceID)
		if !ok {
			return nil, errors.New("unknown assertion device")
		}
		audienceIdx, ok := g.audienceIDs[rec.Audience]
		if !ok || audienceIdx != g.deviceRows[deviceIdx].audience {
			return nil, errors.New("invalid assertion audience")
		}
		keyGeneration, keyOK := g.generationIDs[rec.KeyGeneration]
		deviceKeyGeneration, deviceKeyOK := g.generationIDs[rec.DeviceKeyGeneration]
		if !keyOK || !deviceKeyOK {
			return nil, errors.New("unknown assertion generation")
		}
		g.addAssertionIndexLocked(rec.AssertionID, i)
		g.assertionRows = append(g.assertionRows, assertionRow{
			idp: uint32(idpIdx), device: uint32(deviceIdx), audience: audienceIdx,
			keyGeneration: keyGeneration, deviceKeyGeneration: deviceKeyGeneration,
			consumed: rec.Consumed, revision: rec.Revision,
		})
	}
	for _, rec := range snap.Begins {
		if rec.BeginID == "" || rec.AssertionID == "" || rec.DeviceID == "" ||
			rec.KeyGeneration == 0 || rec.DeviceKeyGeneration == 0 || rec.Revision == 0 {
			return nil, errors.New("invalid begin")
		}
		if _, ok := g.begins[rec.BeginID]; ok {
			return nil, errors.New("duplicate begin")
		}
		assertionIdx, ok := g.findAssertionLocked(rec.AssertionID)
		if !ok {
			return nil, errors.New("unknown begin assertion")
		}
		deviceIdx, ok := lookupIndex(g.devices, rec.DeviceID)
		if !ok || int(g.assertionRows[assertionIdx].device) != deviceIdx {
			return nil, errors.New("invalid begin device")
		}
		if _, ok := g.beginByAssertion[uint32(assertionIdx)]; ok {
			return nil, errors.New("duplicate pending assertion")
		}
		begin := &beginRow{
			beginID: rec.BeginID, assertionID: rec.AssertionID, assertion: uint32(assertionIdx),
			device: uint32(deviceIdx), keyGeneration: rec.KeyGeneration,
			deviceKeyGeneration: rec.DeviceKeyGeneration, revision: rec.Revision,
		}
		g.begins[rec.BeginID] = begin
		g.beginByAssertion[uint32(assertionIdx)] = rec.BeginID
	}
	for _, rec := range snap.Used {
		if rec.AssertionID == "" || rec.DeviceID == "" || rec.KeyGeneration == 0 || rec.Revision == 0 {
			return nil, errors.New("invalid used marker")
		}
		if _, ok := g.used[rec.AssertionID]; ok {
			return nil, errors.New("duplicate used marker")
		}
		assertionIdx, ok := g.findAssertionLocked(rec.AssertionID)
		if !ok {
			return nil, errors.New("unknown used assertion")
		}
		deviceIdx, ok := lookupIndex(g.devices, rec.DeviceID)
		if !ok || int(g.assertionRows[assertionIdx].device) != deviceIdx {
			return nil, errors.New("invalid used device")
		}
		marker := &usedMarker{
			assertionID: rec.AssertionID, deviceID: rec.DeviceID,
			keyGeneration: rec.KeyGeneration, revision: rec.Revision,
		}
		g.used[rec.AssertionID] = marker
		g.usedOrder = append(g.usedOrder, marker)
	}
	if err := g.validateLocked(); err != nil {
		return nil, err
	}
	g.stats.Restores++
	g.normalizeStatsLocked()
	return g, nil
}

// Validate checks the internal consistency of the guard.
func (g *HolderOfKeyAssertionGuard) Validate() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.validateLocked()
}

// Summary reports the shape of the guard.
func (g *HolderOfKeyAssertionGuard) Summary() Summary {
	g.mu.Lock()
	defer g.mu.Unlock()
	return Summary{
		IDPs:       len(g.idps),
		Devices:    len(g.devices),
		Assertions: len(g.assertionRows),
		Begins:     len(g.begins),
		Used:       len(g.used),
		Revision:   g.revision,
	}
}

// Stats reports the counters of the guard.
func (g *HolderOfKeyAssertionGuard) Stats() Stats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.statsViewLocked()
}

// LastConsume reports the most recent accepted consumption.
func (g *HolderOfKeyAssertionGuard) LastConsume() ConsumeReceipt {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lastConsume
}

// LastRotation reports the most recent accepted issuer key rotation.
func (g *HolderOfKeyAssertionGuard) LastRotation() KeyRotation {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lastRotation
}

// LastSweep reports the most recent accepted sweep.
func (g *HolderOfKeyAssertionGuard) LastSweep() SweepReport {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lastSweep
}

func (g *HolderOfKeyAssertionGuard) nextRevision() uint64 {
	g.revision++
	return g.revision
}

func (g *HolderOfKeyAssertionGuard) reject(err error) error {
	g.stats.Rejected++
	return err
}

func (g *HolderOfKeyAssertionGuard) newBeginIDLocked() string {
	for {
		id := "b" + strconv.FormatUint(g.nextBegin, 36)
		g.nextBegin++
		if _, exists := g.begins[id]; !exists {
			return id
		}
	}
}

func (g *HolderOfKeyAssertionGuard) internAudienceLocked(audience string) uint32 {
	if idx, ok := g.audienceIDs[audience]; ok {
		return idx
	}
	idx := uint32(len(g.audiences))
	g.audiences = append(g.audiences, audience)
	g.audienceIDs[audience] = idx
	return idx
}

func (g *HolderOfKeyAssertionGuard) internGenerationLocked(generation uint64) uint32 {
	if idx, ok := g.generationIDs[generation]; ok {
		return idx
	}
	idx := uint32(len(g.generations))
	g.generations = append(g.generations, generation)
	g.generationIDs[generation] = idx
	return idx
}

func generationValue(index uint32, generations []uint64) (uint64, bool) {
	idx := int(index)
	if idx < 0 || idx >= len(generations) {
		return 0, false
	}
	return generations[idx], true
}

func (g *HolderOfKeyAssertionGuard) idpViewLocked(idx int) IDPView {
	row := &g.idpRows[idx]
	return IDPView{
		IDPID: row.idpid, KeyID: row.keyID, KeyGeneration: row.keyGeneration,
		Retired: len(row.history), Revision: row.revision,
	}
}

func (g *HolderOfKeyAssertionGuard) deviceViewLocked(idx int) DeviceView {
	row := &g.deviceRows[idx]
	return DeviceView{
		DeviceID: row.deviceID, Subject: row.subject, Audience: g.audiences[row.audience],
		KeyID: row.keyID, KeyGeneration: row.keyGeneration, Assertions: int(row.assertions),
		Revision: row.revision,
	}
}

func (g *HolderOfKeyAssertionGuard) assertionViewLocked(assertionID string, idx int) AssertionView {
	row := &g.assertionRows[idx]
	idp := &g.idpRows[row.idp]
	device := &g.deviceRows[row.device]
	keyGeneration := g.generations[row.keyGeneration]
	return AssertionView{
		AssertionID: assertionID, IDPID: idp.idpid, DeviceID: device.deviceID,
		Subject: device.subject, Audience: g.audiences[row.audience],
		KeyGeneration: keyGeneration, Consumed: row.consumed, Revision: row.revision,
	}
}

func (g *HolderOfKeyAssertionGuard) beginViewLocked(begin *beginRow) BeginView {
	return BeginView{
		BeginID: begin.beginID, AssertionID: begin.assertionID,
		DeviceID: g.deviceRows[begin.device].deviceID, KeyGeneration: begin.keyGeneration,
		Revision: begin.revision,
	}
}

func initialAssertionIndexSize(hint int) int {
	const maxPreallocatedAssertions = 1_100_000
	if hint > maxPreallocatedAssertions {
		hint = maxPreallocatedAssertions
	}
	size := 1024
	if hint <= 0 {
		return size
	}
	need := hint*10/7 + 1
	for size < need {
		size <<= 1
	}
	return size
}

func (g *HolderOfKeyAssertionGuard) resetAssertionIndexLocked(size int) {
	if size < 1024 {
		size = 1024
	}
	g.assertionHashSeed = maphash.MakeSeed()
	g.assertionHashes = make([]uint64, size)
	g.assertionSlots = make([]uint32, size)
}

func (g *HolderOfKeyAssertionGuard) ensureAssertionIndexLocked(need int) {
	size := len(g.assertionSlots)
	if size > 0 && need*10 <= size*7 {
		return
	}
	newSize := 1024
	if size > 0 {
		newSize = size
	}
	for need*10 > newSize*7 {
		newSize <<= 1
	}
	rows := len(g.assertionRows)
	g.assertionHashes = make([]uint64, newSize)
	g.assertionSlots = make([]uint32, newSize)
	for i := 0; i < rows; i++ {
		id := g.assertionIDAtLocked(i)
		g.insertAssertionSlotLocked(maphash.String(g.assertionHashSeed, id), i)
	}
}

func (g *HolderOfKeyAssertionGuard) findAssertionLocked(assertionID string) (int, bool) {
	size := len(g.assertionSlots)
	if size == 0 || assertionID == "" {
		return 0, false
	}
	h := maphash.String(g.assertionHashSeed, assertionID)
	mask := uint64(size - 1)
	for slot := h & mask; ; slot = (slot + 1) & mask {
		encoded := g.assertionSlots[slot]
		if encoded == 0 {
			return 0, false
		}
		if g.assertionHashes[slot] == h {
			idx := int(encoded) - 1
			if idx >= 0 && idx < len(g.assertionRows) && g.assertionIDAtLocked(idx) == assertionID {
				return idx, true
			}
		}
	}
}

func (g *HolderOfKeyAssertionGuard) addAssertionIndexLocked(assertionID string, idx int) {
	g.ensureAssertionIndexLocked(idx + 1)
	start := uint32(len(g.assertionArena))
	g.assertionArena = append(g.assertionArena, assertionID...)
	g.assertionOffsets = append(g.assertionOffsets, start)
	h := maphash.String(g.assertionHashSeed, assertionID)
	g.insertAssertionSlotLocked(h, idx)
}

func (g *HolderOfKeyAssertionGuard) insertAssertionSlotLocked(hash uint64, idx int) {
	size := len(g.assertionSlots)
	mask := uint64(size - 1)
	for slot := hash & mask; ; slot = (slot + 1) & mask {
		if g.assertionSlots[slot] == 0 {
			g.assertionHashes[slot] = hash
			g.assertionSlots[slot] = uint32(idx + 1)
			return
		}
	}
}

func (g *HolderOfKeyAssertionGuard) assertionIDAtLocked(idx int) string {
	start := int(g.assertionOffsets[idx])
	end := len(g.assertionArena)
	if idx+1 < len(g.assertionOffsets) {
		end = int(g.assertionOffsets[idx+1])
	}
	return string(g.assertionArena[start:end])
}

func (g *HolderOfKeyAssertionGuard) validateAssertionIndexLocked() error {
	size := len(g.assertionSlots)
	if size == 0 || size&(size-1) != 0 || len(g.assertionHashes) != size ||
		len(g.assertionOffsets) != len(g.assertionRows) {
		return fmt.Errorf("%w: assertion index shape", ErrInvariant)
	}
	occupied := 0
	seen := make([]bool, len(g.assertionRows))
	for slot, encoded := range g.assertionSlots {
		if encoded == 0 {
			continue
		}
		idx := int(encoded) - 1
		if idx < 0 || idx >= len(g.assertionRows) || seen[idx] {
			return fmt.Errorf("%w: assertion index slot", ErrInvariant)
		}
		seen[idx] = true
		occupied++
		id := g.assertionIDAtLocked(idx)
		if id == "" || maphash.String(g.assertionHashSeed, id) != g.assertionHashes[slot] {
			return fmt.Errorf("%w: assertion index hash", ErrInvariant)
		}
		found, ok := g.findAssertionLocked(id)
		if !ok || found != idx {
			return fmt.Errorf("%w: assertion index lookup", ErrInvariant)
		}
	}
	if occupied != len(g.assertionRows) {
		return fmt.Errorf("%w: assertion index size", ErrInvariant)
	}
	return nil
}

func (g *HolderOfKeyAssertionGuard) assertionIDsLocked() []string {
	out := make([]string, len(g.assertionRows))
	for i := range g.assertionRows {
		out[i] = g.assertionIDAtLocked(i)
	}
	sort.Strings(out)
	return out
}

func (g *HolderOfKeyAssertionGuard) statsViewLocked() Stats {
	stats := g.stats
	stats.IDPs = len(g.idps)
	stats.Devices = len(g.devices)
	stats.Assertions = len(g.assertionRows)
	stats.OpenBegins = len(g.begins)
	stats.Used = len(g.used)
	stats.Revision = g.revision
	return stats
}

func (g *HolderOfKeyAssertionGuard) normalizeStatsLocked() {
	g.stats.IDPs = len(g.idps)
	g.stats.Devices = len(g.devices)
	g.stats.Assertions = len(g.assertionRows)
	g.stats.OpenBegins = len(g.begins)
	g.stats.Used = len(g.used)
	g.stats.Revision = g.revision
}

func (g *HolderOfKeyAssertionGuard) validateLocked() error {
	if !validConfig(g.cfg) || len(g.idpRows) > g.cfg.MaxIDPs || len(g.deviceRows) > g.cfg.MaxDevices ||
		len(g.assertionRows) > g.cfg.MaxAssertions || len(g.used) > g.cfg.MaxUsed {
		return fmt.Errorf("%w: bounds", ErrInvariant)
	}
	if len(g.idps) != len(g.idpRows) || len(g.devices) != len(g.deviceRows) {
		return fmt.Errorf("%w: table sizes", ErrInvariant)
	}
	if err := validateIndexMap("identity provider", g.idps, len(g.idpRows), func(i int) string {
		return g.idpRows[i].idpid
	}); err != nil {
		return err
	}
	if err := validateIndexMap("device", g.devices, len(g.deviceRows), func(i int) string {
		return g.deviceRows[i].deviceID
	}); err != nil {
		return err
	}
	if err := g.validateAssertionIndexLocked(); err != nil {
		return err
	}
	if len(g.audienceIDs) != len(g.audiences) {
		return fmt.Errorf("%w: audience table size", ErrInvariant)
	}
	audienceSeen := make([]bool, len(g.audiences))
	for audience, idx := range g.audienceIDs {
		idxInt := int(idx)
		if idxInt < 0 || idxInt >= len(g.audiences) || audienceSeen[idxInt] || g.audiences[idxInt] != audience {
			return fmt.Errorf("%w: audience index", ErrInvariant)
		}
		audienceSeen[idxInt] = true
	}
	if len(g.generationIDs) != len(g.generations) {
		return fmt.Errorf("%w: generation table size", ErrInvariant)
	}
	generationSeen := make([]bool, len(g.generations))
	for generation, idx := range g.generationIDs {
		idxInt := int(idx)
		if generation == 0 || idxInt < 0 || idxInt >= len(g.generations) ||
			generationSeen[idxInt] || g.generations[idxInt] != generation {
			return fmt.Errorf("%w: generation index", ErrInvariant)
		}
		generationSeen[idxInt] = true
	}
	for i := range g.idpRows {
		row := &g.idpRows[i]
		if row.idpid == "" || row.keyID == "" || row.keyGeneration == 0 || row.revision == 0 ||
			row.revision > g.revision || len(row.history) > g.cfg.MaxKeyHistory {
			return fmt.Errorf("%w: identity provider row", ErrInvariant)
		}
	}
	deviceAssertions := make([]int, len(g.deviceRows))
	for i := range g.deviceRows {
		row := &g.deviceRows[i]
		idxOK := int(row.audience) >= 0 && int(row.audience) < len(g.audiences)
		if row.deviceID == "" || row.subject == "" || row.keyID == "" || row.keyGeneration == 0 ||
			row.revision == 0 || row.revision > g.revision || !idxOK {
			return fmt.Errorf("%w: device row", ErrInvariant)
		}
	}
	for i := range g.assertionRows {
		row := &g.assertionRows[i]
		idpIdx, idpOK := validRowIndex(row.idp, len(g.idpRows))
		deviceIdx, deviceOK := validRowIndex(row.device, len(g.deviceRows))
		audienceOK := int(row.audience) >= 0 && int(row.audience) < len(g.audiences)
		keyGeneration, keyOK := generationValue(row.keyGeneration, g.generations)
		deviceKeyGeneration, deviceKeyOK := generationValue(row.deviceKeyGeneration, g.generations)
		if !idpOK || !deviceOK || !audienceOK || !keyOK || !deviceKeyOK || keyGeneration == 0 ||
			deviceKeyGeneration == 0 || row.revision == 0 || row.revision > g.revision {
			return fmt.Errorf("%w: assertion row", ErrInvariant)
		}
		if keyGeneration > g.idpRows[idpIdx].keyGeneration ||
			deviceKeyGeneration > g.deviceRows[deviceIdx].keyGeneration {
			return fmt.Errorf("%w: assertion generation", ErrInvariant)
		}
		deviceAssertions[deviceIdx]++
	}
	for i := range g.deviceRows {
		if g.deviceRows[i].assertions != uint32(deviceAssertions[i]) {
			return fmt.Errorf("%w: device assertion count", ErrInvariant)
		}
	}
	if len(g.beginByAssertion) != len(g.begins) {
		return fmt.Errorf("%w: begin index size", ErrInvariant)
	}
	for beginID, begin := range g.begins {
		assertionIdx, assertionOK := validRowIndex(begin.assertion, len(g.assertionRows))
		deviceIdx, deviceOK := validRowIndex(begin.device, len(g.deviceRows))
		if beginID == "" || begin.beginID != beginID || begin.assertionID == "" || !assertionOK || !deviceOK ||
			begin.keyGeneration == 0 || begin.deviceKeyGeneration == 0 || begin.revision == 0 ||
			begin.revision > g.revision || g.assertionRows[assertionIdx].consumed ||
			int(g.assertionRows[assertionIdx].device) != deviceIdx {
			return fmt.Errorf("%w: begin row", ErrInvariant)
		}
		assertionKeyGen, keyOK := generationValue(g.assertionRows[assertionIdx].keyGeneration, g.generations)
		assertionDeviceGen, deviceKeyOK := generationValue(g.assertionRows[assertionIdx].deviceKeyGeneration, g.generations)
		if !keyOK || !deviceKeyOK || begin.keyGeneration != assertionKeyGen ||
			begin.deviceKeyGeneration != assertionDeviceGen {
			return fmt.Errorf("%w: begin generation", ErrInvariant)
		}
		indexedID, ok := g.beginByAssertion[begin.assertion]
		if !ok || indexedID != beginID {
			return fmt.Errorf("%w: begin index", ErrInvariant)
		}
	}
	if len(g.used) != len(g.usedOrder) {
		return fmt.Errorf("%w: used table size", ErrInvariant)
	}
	var previousRevision uint64
	for i, marker := range g.usedOrder {
		if marker == nil || g.used[marker.assertionID] != marker || marker.assertionID == "" ||
			marker.deviceID == "" || marker.keyGeneration == 0 || marker.revision == 0 ||
			marker.revision > g.revision || marker.revision < previousRevision {
			return fmt.Errorf("%w: used marker", ErrInvariant)
		}
		assertionIdx, assertionOK := g.findAssertionLocked(marker.assertionID)
		deviceIdx, deviceOK := lookupIndex(g.devices, marker.deviceID)
		if !assertionOK || !deviceOK || !g.assertionRows[assertionIdx].consumed ||
			int(g.assertionRows[assertionIdx].device) != deviceIdx {
			return fmt.Errorf("%w: used marker reference %d", ErrInvariant, i)
		}
		assertionKeyGen, keyOK := generationValue(g.assertionRows[assertionIdx].keyGeneration, g.generations)
		if !keyOK || assertionKeyGen != marker.keyGeneration {
			return fmt.Errorf("%w: used marker generation %d", ErrInvariant, i)
		}
		previousRevision = marker.revision
	}
	stats := g.statsViewLocked()
	if stats.Revision != g.revision || stats.IDPs != len(g.idps) || stats.Devices != len(g.devices) ||
		stats.Assertions != len(g.assertionRows) || stats.OpenBegins != len(g.begins) ||
		stats.Used != len(g.used) {
		return fmt.Errorf("%w: stats gauges", ErrInvariant)
	}
	return nil
}

func validConfig(cfg Config) bool {
	return cfg.MaxIDPs > 0 && cfg.MaxDevices > 0 && cfg.MaxAssertions > 0 &&
		cfg.MaxUsed > 0 && cfg.MaxKeyHistory > 0 && cfg.MaxScan > 0
}

func appendBoundedHistory(history []string, keyID string, limit int) []string {
	start := 0
	if len(history) >= limit {
		start = len(history) - limit + 1
	}
	out := make([]string, 0, limit)
	out = append(out, history[start:]...)
	out = append(out, keyID)
	return out
}

func lookupIndex(index map[string]uint32, id string) (int, bool) {
	encoded, ok := index[id]
	if !ok || encoded == 0 {
		return 0, false
	}
	return int(encoded) - 1, true
}

func validIndex(encoded uint32, size int) (int, bool) {
	if encoded == 0 || uint64(encoded) > uint64(size) {
		return 0, false
	}
	return int(encoded) - 1, true
}

func validRowIndex(index uint32, size int) (int, bool) {
	idx := int(index)
	return idx, idx >= 0 && idx < size
}

func validateIndexMap(kind string, index map[string]uint32, size int, idAt func(int) string) error {
	seen := make([]bool, size)
	for id, encoded := range index {
		idx, ok := validIndex(encoded, size)
		if !ok || seen[idx] || id == "" {
			return fmt.Errorf("%w: %s index", ErrInvariant, kind)
		}
		seen[idx] = true
		if idAt != nil && idAt(idx) != id {
			return fmt.Errorf("%w: %s identifier", ErrInvariant, kind)
		}
	}
	for _, ok := range seen {
		if !ok {
			return fmt.Errorf("%w: %s row is not indexed", ErrInvariant, kind)
		}
	}
	return nil
}
