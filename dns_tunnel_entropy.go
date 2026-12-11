package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the tunnel scorer.
var (
	ErrInvalidArgument  = errors.New("invalid argument")
	ErrDomainUnknown    = errors.New("domain not registered")
	ErrDomainExists     = errors.New("domain already registered")
	ErrDomainBlocked    = errors.New("domain already blocked")
	ErrDomainCap        = errors.New("domain capacity exhausted")
	ErrDomainHasQueries = errors.New("domain still has scored queries")
	ErrQueryExists      = errors.New("query already scored")
	ErrQueryUnknown     = errors.New("query not found")
	ErrQueryCap         = errors.New("query capacity exhausted")
	ErrLabelTooLong     = errors.New("label exceeds the length limit")
	ErrLabelCount       = errors.New("label count out of range")
	ErrStaleBaseline    = errors.New("query belongs to an old baseline generation")
	ErrThreshold        = errors.New("score threshold out of range")
	ErrBadSnapshot      = errors.New("malformed snapshot")
)

// Domain and verdict states kept by the scorer.
const (
	DomainAllowed  = "allowed"
	DomainBlocked  = "blocked"
	VerdictAllowed = "allowed"
	VerdictBlocked = "blocked"
)

// TunnelConfig bounds one tunnel scorer.
type TunnelConfig struct {
	MaxDomains     int
	MaxQueries     int
	MaxLabels      int
	MaxLabelLength int
	MaxScore       int
}

// DomainView is the externally visible state of one scored domain.
type DomainView struct {
	Domain  string
	State   string
	Queries int
}

// Query is one DNS query presented for scoring.
type Query struct {
	QueryID    string
	Domain     string
	Generation int
	Labels     []string
}

// QueryView is the externally visible state of one scored query.
type QueryView struct {
	QueryID string
	Domain  string
	Score   int
	State   string
}

// ScoreResult is the outcome of one query scoring.
type ScoreResult struct {
	QueryID string
	Domain  string
	Score   int
	Blocked bool
	Reason  string
}

// TunnelStats counts the activity of one scorer.
type TunnelStats struct {
	Domains          int
	BlockedDomains   int
	Queries          int
	Allowed          int
	Blocked          int
	LengthRejects    int
	StaleRejects     int
	DuplicateRejects int
	BlockedRejects   int
	Comparisons      int
	MaxScore         int
}

// domainEntry is one domain and its block state.
type domainEntry struct {
	view     DomainView
	blocked  bool
	queryIDs []string
}

// queryEntry is one scored query and its label count.
type queryEntry struct {
	view       QueryView
	labelCount int
}

// TunnelScorer scores DNS query labels and blocks tunneling domains.
type TunnelScorer struct {
	cfg        TunnelConfig
	mu         sync.Mutex
	seq        uint64
	generation int
	threshold  int
	domains    map[string]*domainEntry
	queries    map[string]*queryEntry
	stats      TunnelStats
}

// NewTunnelScorer builds an empty scorer with the given bounds.
func NewTunnelScorer(cfg TunnelConfig) *TunnelScorer {
	return &TunnelScorer{
		cfg:        cfg,
		generation: 1,
		threshold:  cfg.MaxScore / 2,
		domains:    make(map[string]*domainEntry),
		queries:    make(map[string]*queryEntry),
	}
}

// Configure replaces the bounds of the scorer.
func (s *TunnelScorer) Configure(cfg TunnelConfig) error {
	return errNotImplemented
}

// Config returns the bounds the scorer was built with.
func (s *TunnelScorer) Config() TunnelConfig {
	return s.cfg
}

// RegisterDomain adds one domain that may be scored.
func (s *TunnelScorer) RegisterDomain(domain string) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// Domain returns the public view of one domain.
func (s *TunnelScorer) Domain(domain string) (DomainView, bool) {
	return DomainView{}, false
}

// Domains lists every registered domain in ascending order.
func (s *TunnelScorer) Domains() []DomainView {
	return nil
}

// BlockDomain marks one domain as a tunnel and stops further scoring.
func (s *TunnelScorer) BlockDomain(domain string) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// UnblockDomain releases one blocked domain.
func (s *TunnelScorer) UnblockDomain(domain string) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// RemoveDomain deletes one domain with no scored queries.
func (s *TunnelScorer) RemoveDomain(domain string) error {
	return errNotImplemented
}

// RotateBaseline advances the scoring baseline generation.
func (s *TunnelScorer) RotateBaseline() (int, error) {
	return 0, errNotImplemented
}

// BaselineGeneration reports the current baseline generation.
func (s *TunnelScorer) BaselineGeneration() int {
	return 0
}

// SetThreshold replaces the score at which a domain is blocked.
func (s *TunnelScorer) SetThreshold(score int) (int, error) {
	return 0, errNotImplemented
}

// Threshold reports the score at which a domain is blocked.
func (s *TunnelScorer) Threshold() int {
	return 0
}

// SubmitQuery scores one DNS query and blocks its domain when over threshold.
func (s *TunnelScorer) SubmitQuery(query Query) (ScoreResult, error) {
	return ScoreResult{}, errNotImplemented
}

// QueryView returns the public view of one scored query.
func (s *TunnelScorer) QueryView(id string) (QueryView, bool) {
	return QueryView{}, false
}

// QueriesOf lists the scored queries of one domain.
func (s *TunnelScorer) QueriesOf(domain string) []QueryView {
	return nil
}

// ClearQueries forgets the scored queries of one domain.
func (s *TunnelScorer) ClearQueries(domain string) (int, error) {
	return 0, errNotImplemented
}

// QueryCount reports how many queries are held.
func (s *TunnelScorer) QueryCount() int {
	return 0
}

// DomainCount reports how many domains are registered.
func (s *TunnelScorer) DomainCount() int {
	return 0
}

// BlockedDomainCount reports how many domains are blocked.
func (s *TunnelScorer) BlockedDomainCount() int {
	return 0
}

// ScoreOf reports the score of one query.
func (s *TunnelScorer) ScoreOf(queryID string) (int, bool) {
	return 0, false
}

// Sequence reports the next logical sequence number.
func (s *TunnelScorer) Sequence() uint64 {
	return 0
}

// Stats reports the counters of the scorer.
func (s *TunnelScorer) Stats() TunnelStats {
	return TunnelStats{}
}

// Snapshot exports domains, queries, baseline and counters.
func (s *TunnelScorer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole scorer state with a snapshot.
func (s *TunnelScorer) Restore(data []byte) error {
	return errNotImplemented
}

// tunnelSnapshot is the serialized form written by Snapshot.
type tunnelSnapshot struct {
	Config     TunnelConfig
	Seq        uint64
	Generation int
	Threshold  int
	Domains    []domainSnapshot
	Queries    []querySnapshot
	Stats      TunnelStats
}

// domainSnapshot is one domain inside a snapshot.
type domainSnapshot struct {
	View     DomainView
	Blocked  bool
	QueryIDs []string
}

// querySnapshot is one query inside a snapshot.
type querySnapshot struct {
	View       QueryView
	LabelCount int
}

// marshalTunnelSnapshot encodes a snapshot.
func marshalTunnelSnapshot(snap tunnelSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// validTunnelConfig reports whether the bounds are usable.
func validTunnelConfig(cfg TunnelConfig) bool {
	return cfg.MaxDomains > 0 && cfg.MaxQueries > 0 && cfg.MaxLabels > 0 && cfg.MaxLabelLength > 0 && cfg.MaxScore > 0
}
