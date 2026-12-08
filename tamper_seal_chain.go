package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while installing seals, inspecting anchors and moving
// assets into isolation.
var (
	ErrInvalidConfig    = errors.New("invalid seal chain configuration")
	ErrInvalidRequest   = errors.New("invalid seal request")
	ErrSealExists       = errors.New("seal already installed")
	ErrSealUnknown      = errors.New("seal not registered")
	ErrSealRetired      = errors.New("seal is retired in a tombstone")
	ErrAssetBound       = errors.New("asset already carries a seal")
	ErrAssetIsolated    = errors.New("asset is isolated")
	ErrSealFrozen       = errors.New("seal is frozen")
	ErrRebaselineBudget = errors.New("rebaseline budget exhausted")
	ErrSealBudget       = errors.New("seal budget exhausted")
	ErrAssetBudget      = errors.New("asset budget exhausted")
	ErrInspectionBudget = errors.New("inspection records exhausted")
	ErrBadSnapshot      = errors.New("malformed seal chain snapshot")
)

// ChainConfig carries the seal, rebaseline, lifetime and inspection limits.
type ChainConfig struct {
	MaxSeals                  int
	MaxAssets                 int
	MaxRebaselines            int
	SealLifetimeSeconds       int64
	InspectionIntervalSeconds int64
	MaxEvents                 int
}

// AnchorInput is the observed seal appearance, serial number and asset fixed
// point used to recompute the anchor digest.
type AnchorInput struct {
	Appearance string
	Serial     string
	AssetPoint string
}

// SealRecord is the ledger entry of one seal.
type SealRecord struct {
	ID            string
	AssetID       string
	AnchorDigest  string
	InstalledAt   int64
	LastInspected int64
	ExpiresAt     int64
	State         string
	Rebaselines   int
	Generation    int
}

// AssetState is the current seal state of one asset.
type AssetState struct {
	AssetID    string
	SealID     string
	State      string
	IsolatedAt int64
}

// InspectResult is the outcome of one inspection.
type InspectResult struct {
	SealID       string
	AssetID      string
	Intact       bool
	Isolated     bool
	Reason       string
	AnchorDigest string
	NextDue      int64
}

// Tombstone keeps the retired seal identity and its installation digest.
type Tombstone struct {
	SealID       string
	AssetID      string
	AnchorDigest string
	RetiredAt    int64
}

// SealEvent is one state change kept for later inspection.
type SealEvent struct {
	SealID  string
	AssetID string
	Kind    string
	Reason  string
	At      int64
}

// ChainStats reports the accumulated counters of the chain.
type ChainStats struct {
	Seals       int
	Assets      int
	Inspections int
	Intact      int
	Isolated    int
	Tombstones  int
	Rebaselines int
	Pending     int
	Events      int
}

// TamperSealChain owns the seal ledger, the asset states and the tombstones.
type TamperSealChain struct {
	cfg ChainConfig
	mu  sync.Mutex
}

// NewTamperSealChain builds an empty chain with the given limits.
func NewTamperSealChain(cfg ChainConfig) *TamperSealChain {
	return &TamperSealChain{cfg: cfg}
}

// Config returns the limits the chain was built with.
func (g *TamperSealChain) Config() ChainConfig {
	return g.cfg
}

// AnchorDigest recomputes the anchor digest from the observed seal input.
func (g *TamperSealChain) AnchorDigest(in AnchorInput) (string, error) {
	return "", errNotImplemented
}

// Install binds a new seal identity to an asset with an anchor baseline.
func (g *TamperSealChain) Install(sealID, assetID string, in AnchorInput, now int64) error {
	return errNotImplemented
}

// Inspect compares the observed anchor with the installed baseline.
func (g *TamperSealChain) Inspect(sealID string, in AnchorInput, now int64) (InspectResult, error) {
	return InspectResult{}, errNotImplemented
}

// Rebaseline replaces the anchor of an intact seal within the rebaseline
// budget.
func (g *TamperSealChain) Rebaseline(sealID string, in AnchorInput, now int64) error {
	return errNotImplemented
}

// Advance downgrades overdue intact seals to pending inspection and returns
// the number of degraded seals.
func (g *TamperSealChain) Advance(now int64) int {
	return 0
}

// SealOf returns the ledger entry of one seal.
func (g *TamperSealChain) SealOf(sealID string) (SealRecord, bool) {
	return SealRecord{}, false
}

// AssetOf returns the seal state of one asset.
func (g *TamperSealChain) AssetOf(assetID string) (AssetState, bool) {
	return AssetState{}, false
}

// Tombstones returns every retired seal in retirement order.
func (g *TamperSealChain) Tombstones() []Tombstone {
	return nil
}

// Events returns every recorded event in recording order.
func (g *TamperSealChain) Events() []SealEvent {
	return nil
}

// Stats reports the accumulated counters.
func (g *TamperSealChain) Stats() ChainStats {
	return ChainStats{}
}

// Snapshot exports the seals, the assets and the tombstones.
func (g *TamperSealChain) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole chain state from a snapshot.
func (g *TamperSealChain) Restore(data []byte) error {
	return errNotImplemented
}
