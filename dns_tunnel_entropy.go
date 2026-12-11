package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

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

// Configure replaces the bounds of the scorer. Invalid bounds are rejected
// and the previously configured bounds stay in force.
func (s *TunnelScorer) Configure(cfg TunnelConfig) error {
	if !validTunnelConfig(cfg) {
		return ErrInvalidArgument
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = cfg
	return nil
}

// Config returns the bounds the scorer was built with.
func (s *TunnelScorer) Config() TunnelConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// RegisterDomain adds one domain that may be scored.
func (s *TunnelScorer) RegisterDomain(domain string) (DomainView, error) {
	if domain == "" {
		return DomainView{}, ErrInvalidArgument
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.domains[domain]; exists {
		return DomainView{}, ErrDomainExists
	}
	if len(s.domains) >= s.cfg.MaxDomains {
		return DomainView{}, ErrDomainCap
	}
	entry := &domainEntry{view: DomainView{Domain: domain, State: DomainAllowed}}
	s.domains[domain] = entry
	s.stats.Domains++
	return entry.view, nil
}

// Domain returns the public view of one domain.
func (s *TunnelScorer) Domain(domain string) (DomainView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.domains[domain]
	if !ok {
		return DomainView{}, false
	}
	return entry.view, true
}

// Domains lists every registered domain in ascending order.
func (s *TunnelScorer) Domains() []DomainView {
	s.mu.Lock()
	defer s.mu.Unlock()
	views := make([]DomainView, 0, len(s.domains))
	for _, entry := range s.domains {
		views = append(views, entry.view)
	}
	sort.Slice(views, func(i, j int) bool { return views[i].Domain < views[j].Domain })
	return views
}

// BlockDomain marks one domain as a tunnel and stops further scoring.
func (s *TunnelScorer) BlockDomain(domain string) (DomainView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.domains[domain]
	if !ok {
		return DomainView{}, ErrDomainUnknown
	}
	if entry.blocked {
		return entry.view, ErrDomainBlocked
	}
	entry.blocked = true
	entry.view.State = DomainBlocked
	s.stats.BlockedDomains++
	return entry.view, nil
}

// UnblockDomain releases one blocked domain. Its historical query verdicts
// remain on record but no longer participate in the block decision.
func (s *TunnelScorer) UnblockDomain(domain string) (DomainView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.domains[domain]
	if !ok {
		return DomainView{}, ErrDomainUnknown
	}
	if entry.blocked {
		entry.blocked = false
		entry.view.State = DomainAllowed
		s.stats.BlockedDomains--
	}
	return entry.view, nil
}

// RemoveDomain deletes one domain with no scored queries.
func (s *TunnelScorer) RemoveDomain(domain string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.domains[domain]
	if !ok {
		return ErrDomainUnknown
	}
	if len(entry.queryIDs) > 0 {
		return ErrDomainHasQueries
	}
	delete(s.domains, domain)
	s.stats.Domains--
	if entry.blocked {
		s.stats.BlockedDomains--
	}
	return nil
}

// RotateBaseline advances the scoring baseline generation.
func (s *TunnelScorer) RotateBaseline() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.generation++
	return s.generation, nil
}

// BaselineGeneration reports the current baseline generation.
func (s *TunnelScorer) BaselineGeneration() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.generation
}

// SetThreshold replaces the score at which a domain is blocked.
func (s *TunnelScorer) SetThreshold(score int) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if score < 0 || score > s.cfg.MaxScore {
		return s.threshold, ErrThreshold
	}
	s.threshold = score
	return score, nil
}

// Threshold reports the score at which a domain is blocked.
func (s *TunnelScorer) Threshold() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.threshold
}

// SubmitQuery scores one DNS query and blocks its domain when over threshold.
// The duplicate check, validation, scoring and ledger write happen in one
// critical section so the same QueryID can only be scored once, even when
// submissions arrive concurrently.
func (s *TunnelScorer) SubmitQuery(query Query) (ScoreResult, error) {
	if query.QueryID == "" {
		return ScoreResult{QueryID: query.QueryID, Domain: query.Domain}, ErrInvalidArgument
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, duplicated := s.queries[query.QueryID]; duplicated {
		s.stats.DuplicateRejects++
		return ScoreResult{QueryID: query.QueryID, Domain: query.Domain}, ErrQueryExists
	}

	domain, known := s.domains[query.Domain]
	if !known {
		return ScoreResult{QueryID: query.QueryID, Domain: query.Domain}, ErrDomainUnknown
	}

	if query.Generation != s.generation {
		s.stats.StaleRejects++
		return ScoreResult{QueryID: query.QueryID, Domain: query.Domain}, ErrStaleBaseline
	}

	labelCount := len(query.Labels)
	if labelCount == 0 || labelCount > s.cfg.MaxLabels {
		s.stats.LengthRejects++
		return ScoreResult{QueryID: query.QueryID, Domain: query.Domain}, ErrLabelCount
	}
	for _, label := range query.Labels {
		if len(label) > s.cfg.MaxLabelLength {
			s.stats.LengthRejects++
			return ScoreResult{QueryID: query.QueryID, Domain: query.Domain}, ErrLabelTooLong
		}
	}

	if domain.blocked {
		s.stats.BlockedRejects++
		return ScoreResult{QueryID: query.QueryID, Domain: query.Domain}, ErrDomainBlocked
	}

	if len(s.queries) >= s.cfg.MaxQueries {
		return ScoreResult{QueryID: query.QueryID, Domain: query.Domain}, ErrQueryCap
	}

	score, comparisons := scoreQueryLabels(query.Labels, s.cfg.MaxLabelLength, s.cfg.MaxScore)

	result := ScoreResult{
		QueryID: query.QueryID,
		Domain:  query.Domain,
		Score:   score,
	}
	verdict := VerdictAllowed
	if score >= s.threshold {
		verdict = VerdictBlocked
		result.Blocked = true
		result.Reason = fmt.Sprintf("label score %d reached block threshold %d", score, s.threshold)
		domain.blocked = true
		domain.view.State = DomainBlocked
		s.stats.BlockedDomains++
		s.stats.Blocked++
	} else {
		s.stats.Allowed++
	}

	s.queries[query.QueryID] = &queryEntry{
		view: QueryView{
			QueryID: query.QueryID,
			Domain:  domain.view.Domain,
			Score:   score,
			State:   verdict,
		},
		labelCount: labelCount,
	}
	domain.queryIDs = append(domain.queryIDs, query.QueryID)
	domain.view.Queries++

	s.stats.Queries++
	s.stats.Comparisons += comparisons
	if score > s.stats.MaxScore {
		s.stats.MaxScore = score
	}
	s.seq++

	return result, nil
}

// QueryView returns the public view of one scored query.
func (s *TunnelScorer) QueryView(id string) (QueryView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.queries[id]
	if !ok {
		return QueryView{}, false
	}
	return entry.view, true
}

// QueriesOf lists the scored queries of one domain in submission order.
func (s *TunnelScorer) QueriesOf(domain string) []QueryView {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.domains[domain]
	if !ok {
		return nil
	}
	views := make([]QueryView, 0, len(entry.queryIDs))
	for _, id := range entry.queryIDs {
		if query, ok := s.queries[id]; ok {
			views = append(views, query.view)
		}
	}
	return views
}

// ClearQueries forgets the scored queries of one domain and releases the
// global query capacity. The domain block state is left untouched.
func (s *TunnelScorer) ClearQueries(domain string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.domains[domain]
	if !ok {
		return 0, ErrDomainUnknown
	}
	removed := len(entry.queryIDs)
	for _, id := range entry.queryIDs {
		delete(s.queries, id)
	}
	entry.queryIDs = nil
	entry.view.Queries = 0
	return removed, nil
}

// QueryCount reports how many queries are held.
func (s *TunnelScorer) QueryCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.queries)
}

// DomainCount reports how many domains are registered.
func (s *TunnelScorer) DomainCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.domains)
}

// BlockedDomainCount reports how many domains are blocked.
func (s *TunnelScorer) BlockedDomainCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for _, entry := range s.domains {
		if entry.blocked {
			count++
		}
	}
	return count
}

// ScoreOf reports the score of one query.
func (s *TunnelScorer) ScoreOf(queryID string) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.queries[queryID]
	if !ok {
		return 0, false
	}
	return entry.view.Score, true
}

// Sequence reports the number of scoring sequences committed so far.
func (s *TunnelScorer) Sequence() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seq
}

// Stats reports the counters of the scorer.
func (s *TunnelScorer) Stats() TunnelStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

// Snapshot exports domains, queries, baseline and counters.
func (s *TunnelScorer) Snapshot() ([]byte, error) {
	s.mu.Lock()
	snapshot := tunnelSnapshot{
		Config:     s.cfg,
		Seq:        s.seq,
		Generation: s.generation,
		Threshold:  s.threshold,
		Domains:    make([]domainSnapshot, 0, len(s.domains)),
		Queries:    make([]querySnapshot, 0, len(s.queries)),
		Stats:      s.stats,
	}
	for _, entry := range s.domains {
		queryIDs := make([]string, len(entry.queryIDs))
		copy(queryIDs, entry.queryIDs)
		snapshot.Domains = append(snapshot.Domains, domainSnapshot{
			View:     entry.view,
			Blocked:  entry.blocked,
			QueryIDs: queryIDs,
		})
	}
	for _, entry := range s.queries {
		snapshot.Queries = append(snapshot.Queries, querySnapshot{
			View:       entry.view,
			LabelCount: entry.labelCount,
		})
	}
	s.mu.Unlock()

	sort.Slice(snapshot.Domains, func(i, j int) bool {
		return snapshot.Domains[i].View.Domain < snapshot.Domains[j].View.Domain
	})
	sort.Slice(snapshot.Queries, func(i, j int) bool {
		return snapshot.Queries[i].View.QueryID < snapshot.Queries[j].View.QueryID
	})

	return marshalTunnelSnapshot(snapshot)
}

// Restore replaces the whole scorer state with a snapshot. All decoding and
// reconciliation happens before the live state is touched, so a rejected
// snapshot leaves the current scorer unchanged.
func (s *TunnelScorer) Restore(data []byte) error {
	var snapshot tunnelSnapshot
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if !validTunnelConfig(snapshot.Config) || snapshot.Generation < 1 || snapshot.Threshold < 0 {
		return ErrBadSnapshot
	}

	domains := make(map[string]*domainEntry, len(snapshot.Domains))
	for index := range snapshot.Domains {
		domainSnap := snapshot.Domains[index]
		domainName := domainSnap.View.Domain
		if domainName == "" {
			return ErrBadSnapshot
		}
		if _, exists := domains[domainName]; exists {
			return ErrBadSnapshot
		}
		queryIDs := make([]string, 0, len(domainSnap.QueryIDs))
		seen := make(map[string]struct{}, len(domainSnap.QueryIDs))
		for _, queryID := range domainSnap.QueryIDs {
			if queryID == "" {
				return ErrBadSnapshot
			}
			if _, duplicated := seen[queryID]; duplicated {
				return ErrBadSnapshot
			}
			seen[queryID] = struct{}{}
			queryIDs = append(queryIDs, queryID)
		}
		view := domainSnap.View
		if domainSnap.Blocked {
			view.State = DomainBlocked
		} else {
			view.State = DomainAllowed
		}
		view.Queries = len(queryIDs)
		domains[domainName] = &domainEntry{
			view:     view,
			blocked:  domainSnap.Blocked,
			queryIDs: queryIDs,
		}
	}

	queries := make(map[string]*queryEntry, len(snapshot.Queries))
	for index := range snapshot.Queries {
		querySnap := snapshot.Queries[index]
		queryID := querySnap.View.QueryID
		domainName := querySnap.View.Domain
		if queryID == "" || domainName == "" {
			return ErrBadSnapshot
		}
		if _, exists := queries[queryID]; exists {
			return ErrBadSnapshot
		}
		if querySnap.View.State != VerdictAllowed && querySnap.View.State != VerdictBlocked {
			return ErrBadSnapshot
		}
		if querySnap.View.Score < 0 {
			return ErrBadSnapshot
		}
		if _, exists := domains[domainName]; !exists {
			return ErrBadSnapshot
		}
		queries[queryID] = &queryEntry{view: querySnap.View, labelCount: querySnap.LabelCount}
	}

	for _, domain := range domains {
		for _, queryID := range domain.queryIDs {
			query, exists := queries[queryID]
			if !exists || query.view.Domain != domain.view.Domain {
				return ErrBadSnapshot
			}
		}
	}
	for queryID, query := range queries {
		domain := domains[query.view.Domain]
		referenced := false
		for _, listedID := range domain.queryIDs {
			if listedID == queryID {
				referenced = true
				break
			}
		}
		if !referenced {
			return ErrBadSnapshot
		}
	}

	blockedDomains := 0
	for _, domain := range domains {
		if domain.blocked {
			blockedDomains++
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = snapshot.Config
	s.seq = snapshot.Seq
	s.generation = snapshot.Generation
	s.threshold = snapshot.Threshold
	s.domains = domains
	s.queries = queries
	s.stats = snapshot.Stats
	s.stats.Domains = len(domains)
	s.stats.BlockedDomains = blockedDomains
	return nil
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
func marshalTunnelSnapshot(snapshot tunnelSnapshot) ([]byte, error) {
	return json.Marshal(snapshot)
}

// validTunnelConfig reports whether the bounds are usable.
func validTunnelConfig(cfg TunnelConfig) bool {
	return cfg.MaxDomains > 0 && cfg.MaxQueries > 0 && cfg.MaxLabels > 0 && cfg.MaxLabelLength > 0 && cfg.MaxScore > 0
}

// scoreQueryLabels derives one bounded score from label length and character
// distribution. It inspects each label exactly once (one comparison per
// label) and performs no allocation beyond the fixed-size frequency table, so
// scoring stays constant-bounded by the configured label count.
func scoreQueryLabels(labels []string, maxLabelLength, maxScore int) (int, int) {
	const scoreScale = 120
	totalRaw := 0
	comparisons := 0
	var frequencies [256]int

	for _, label := range labels {
		comparisons++
		length := len(label)
		if length == 0 {
			continue
		}

		distinct := 0
		maxFrequency := 0
		digits := 0
		letters := 0
		for index := 0; index < length; index++ {
			character := label[index]
			if frequencies[character] == 0 {
				distinct++
			}
			frequencies[character]++
			if frequencies[character] > maxFrequency {
				maxFrequency = frequencies[character]
			}
			switch {
			case character >= '0' && character <= '9':
				digits++
			case (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z'):
				letters++
			}
		}
		for index := 0; index < length; index++ {
			frequencies[label[index]] = 0
		}

		lengthPart := length * 25 / maxLabelLength
		distributionPart := distinct * 35 / length
		evennessPart := (length - maxFrequency) * 20 / length
		mixPart := digits * 20 / length
		if digits > 0 && letters > 0 {
			mixPart += 5
		}
		totalRaw += lengthPart + distributionPart + evennessPart + mixPart
	}

	if comparisons == 0 {
		return 0, 0
	}
	if maxScore <= 0 {
		maxScore = 1
	}
	averageRaw := totalRaw / comparisons
	score := averageRaw * maxScore / scoreScale
	if score > maxScore {
		score = maxScore
	}
	return score, comparisons
}
