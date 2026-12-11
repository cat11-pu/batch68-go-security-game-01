package task

import (
	"errors"
	"sort"
	"sync"
)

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

// domainEdge is one directed converter edge stored on its source domain.
type domainEdge struct {
	converterID string
	sinkDomain  string
}

// domainRow keeps the visible clock-domain state and its outbound edges.
type domainRow struct {
	view  DomainView
	edges []domainEdge
}

// converterRow keeps the step bookkeeping of one converter.
type converterRow struct {
	view      ConverterView
	lastBlock int
	pending   *StepView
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

// NewRateBridge builds an empty bridge with the given bounds.
func NewRateBridge(limits BridgeLimits) *RateBridge {
	return &RateBridge{
		limits:     limits,
		domains:    make(map[string]*domainRow),
		converters: make(map[string]*converterRow),
	}
}

func validBridgeLimits(limits BridgeLimits) bool {
	return limits.MaxDomains > 0 &&
		limits.MaxConverters > 0 &&
		limits.MaxDriftPPM >= 0 &&
		limits.MaxSlipPerStep >= 0 &&
		limits.MaxComparePerStep > 0
}

// ApplyLimits replaces the bounds without discarding registered domains.
func (b *RateBridge) ApplyLimits(limits BridgeLimits) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !validBridgeLimits(limits) {
		return ErrInvalidLimits
	}
	b.limits = limits
	return nil
}

// Limits returns the bounds the bridge was built with.
func (b *RateBridge) Limits() BridgeLimits {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.limits
}

// RegisterDomain records one clock domain at its nominal rate and epoch one.
func (b *RateBridge) RegisterDomain(id string, nominalHz int) (DomainView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if id == "" {
		return DomainView{}, ErrInvalidArgument
	}
	if nominalHz <= 0 {
		return DomainView{}, ErrRateInvalid
	}
	if _, exists := b.domains[id]; exists {
		return DomainView{}, ErrDomainExists
	}
	if len(b.domains) >= b.limits.MaxDomains {
		b.stats.Rejected++
		return DomainView{}, ErrDomainCapacity
	}

	row := &domainRow{view: DomainView{
		DomainID:  id,
		NominalHz: nominalHz,
		Epoch:     1,
	}}
	b.domains[id] = row
	b.stats.Registers++
	return row.view, nil
}

// RetireDomain removes one clock domain that is not used by any converter.
func (b *RateBridge) RetireDomain(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	row, exists := b.domains[id]
	if !exists {
		return ErrDomainMissing
	}
	if row.view.Converters != 0 {
		return ErrDomainBusy
	}
	delete(b.domains, id)
	return nil
}

// DomainInfo reports the public view of one clock domain.
func (b *RateBridge) DomainInfo(id string) (DomainView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	row, exists := b.domains[id]
	if !exists {
		return DomainView{}, false
	}
	return row.view, true
}

// ListDomains reports every domain ordered by identifier.
func (b *RateBridge) ListDomains() []DomainView {
	b.mu.Lock()
	defer b.mu.Unlock()

	ids := make([]string, 0, len(b.domains))
	for id := range b.domains {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	views := make([]DomainView, 0, len(ids))
	for _, id := range ids {
		views = append(views, b.domains[id].view)
	}
	return views
}

// SetNominalRate changes the nominal rate of one clock domain.
func (b *RateBridge) SetNominalRate(id string, nominalHz int) (DomainView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	row, exists := b.domains[id]
	if !exists {
		return DomainView{}, ErrDomainMissing
	}
	if nominalHz <= 0 {
		return DomainView{}, ErrRateInvalid
	}
	row.view.NominalHz = nominalHz
	return row.view, nil
}

// hasPathLocked reports whether a directed path from from to target exists.
// The caller must hold b.mu.
func (b *RateBridge) hasPathLocked(from, target string) bool {
	if from == target {
		return true
	}

	visited := make(map[string]struct{})
	stack := make([]string, 0, 16)
	visited[from] = struct{}{}
	stack = append(stack, from)

	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		row := b.domains[current]
		if row == nil {
			continue
		}
		for _, edge := range row.edges {
			if edge.sinkDomain == target {
				return true
			}
			if _, seen := visited[edge.sinkDomain]; !seen {
				visited[edge.sinkDomain] = struct{}{}
				stack = append(stack, edge.sinkDomain)
			}
		}
	}
	return false
}

func absoluteInt64(value int) int64 {
	if value < 0 {
		return int64(-value)
	}
	return int64(value)
}
