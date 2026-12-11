package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the rate bridge.
var (
	ErrInvalidArgument   = errors.New("invalid argument")
	ErrInvalidLimits     = errors.New("invalid bridge limits")
	ErrDomainExists      = errors.New("clock domain already registered")
	ErrDomainMissing     = errors.New("clock domain not registered")
	ErrDomainBusy        = errors.New("clock domain still used by converters")
	ErrDomainCapacity    = errors.New("clock domain capacity exhausted")
	ErrRateInvalid       = errors.New("nominal rate invalid")
	ErrDriftOutOfRange   = errors.New("measured drift outside the bound")
	ErrConverterExists   = errors.New("converter already bound")
	ErrConverterMissing  = errors.New("converter not bound")
	ErrConverterCapacity = errors.New("converter capacity exhausted")
	ErrConverterCycle    = errors.New("converter routing cycle")
	ErrRatioOutOfRange   = errors.New("ratio outside the configured range")
	ErrStepPending       = errors.New("converter already has a pending step")
	ErrStepMissing       = errors.New("converter has no pending step")
	ErrBlockRewind       = errors.New("block must not move backwards")
	ErrFramesInvalid     = errors.New("input frame count invalid")
	ErrEpochStale        = errors.New("clock domain epoch is stale")
	ErrBadRatioBook      = errors.New("malformed ratio book")
)

// Ratio bounds accepted in parts per million.
const (
	minRatioPPM = 100000
	maxRatioPPM = 4000000
)

// BridgeLimits bounds one rate bridge. MaxDriftPPM is the largest measured
// drift, MaxSlipPerStep the largest slip one step may carry, and
// MaxComparePerStep the number of converter records one step may inspect.
type BridgeLimits struct {
	MaxDomains        int
	MaxConverters     int
	MaxDriftPPM       int
	MaxSlipPerStep    int
	MaxComparePerStep int
}

// DomainView is the externally visible state of one clock domain.
type DomainView struct {
	DomainID      string
	NominalHz     int
	DriftPPM      int
	AnchoredBlock int
	Converters    int
	Epoch         uint64
}

// ConverterView is the externally visible state of one sample-rate converter.
type ConverterView struct {
	ConverterID  string
	SourceDomain string
	SinkDomain   string
	BaseRatioPPM int
	Slipped      int64
	Pending      bool
	Epoch        uint64
}

// StepView is the outcome of one converter step.
type StepView struct {
	ConverterID  string
	Block        int
	InputFrames  int
	OutputFrames int
	RatioPPM     int
	DriftPPM     int
	Slip         int
	Epoch        uint64
}

// BridgeStats counts the activity of one rate bridge.
type BridgeStats struct {
	Domains    int   `json:"domains"`
	Converters int   `json:"converters"`
	Registers  int64 `json:"registers"`
	Binds      int64 `json:"binds"`
	Unbinds    int64 `json:"unbinds"`
	Drifts     int64 `json:"drifts"`
	Anchors    int64 `json:"anchors"`
	Steps      int64 `json:"steps"`
	Settles    int64 `json:"settles"`
	Rejected   int64 `json:"rejected"`
	Epochs     int64 `json:"epochs"`
	Slips      int64 `json:"slips"`
	Pending    int   `json:"pending"`
	Active     int   `json:"active"`
	Compares   int64 `json:"compares"`
}

// domainRow keeps converter membership of one clock domain.
type domainRow struct {
	view       DomainView
	converters map[string]bool
}

// RateBridge adapts rates between registered clock domains. A converter step
// produces a pending result that only becomes part of the slip ledger when the
// source domain epoch still agrees.
type RateBridge struct {
	limits BridgeLimits

	mu         sync.Mutex
	domains    map[string]*domainRow
	converters map[string]*converterRow
	stats      BridgeStats
}

// converterRow keeps the step bookkeeping of one converter.
type converterRow struct {
	view      ConverterView
	lastBlock int
	pending   *StepView
}

// NewRateBridge builds an empty bridge with the given bounds.
func NewRateBridge(limits BridgeLimits) *RateBridge {
	return &RateBridge{
		limits:     limits,
		domains:    make(map[string]*domainRow),
		converters: make(map[string]*converterRow),
	}
}

// ApplyLimits replaces the bounds without discarding registered domains.
func (b *RateBridge) ApplyLimits(limits BridgeLimits) error {
	return errNotImplemented
}

// Limits returns the bounds the bridge was built with.
func (b *RateBridge) Limits() BridgeLimits {
	return BridgeLimits{}
}

// RegisterDomain records one clock domain at its nominal rate and epoch one.
func (b *RateBridge) RegisterDomain(id string, nominalHz int) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// RetireDomain removes one clock domain that is not used by any converter.
func (b *RateBridge) RetireDomain(id string) error {
	return errNotImplemented
}

// DomainInfo reports the public view of one clock domain.
func (b *RateBridge) DomainInfo(id string) (DomainView, bool) {
	return DomainView{}, false
}

// ListDomains reports every domain ordered by identifier.
func (b *RateBridge) ListDomains() []DomainView {
	return nil
}

// SetNominalRate changes the nominal rate of one clock domain.
func (b *RateBridge) SetNominalRate(id string, nominalHz int) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// MeasureDrift records the measured drift of one clock domain in parts per
// million.
func (b *RateBridge) MeasureDrift(id string, driftPPM int) (DomainView, error) {
	return DomainView{}, errNotImplemented
}
