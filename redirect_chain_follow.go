// Package task implements a redirect hop ledger that stages hop offers,
// settles them against per-origin budgets and fixes the final target of an
// attempt.
package task

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"sort"
	"strings"
	"sync"
)

// Errors reported by the hop ledger.
var (
	ErrInvalidArgument   = errors.New("invalid argument")
	ErrAttemptExists     = errors.New("attempt already open")
	ErrAttemptUnknown    = errors.New("attempt not found")
	ErrAttemptTerminal   = errors.New("attempt is already terminal")
	ErrAttemptCap        = errors.New("attempt capacity exhausted")
	ErrStatusNotRedirect = errors.New("status is not a redirect")
	ErrHopLoop           = errors.New("redirect target was already visited")
	ErrHopPending        = errors.New("a hop offer is already pending")
	ErrHopBudget         = errors.New("redirect hop budget exhausted")
	ErrOriginQuota       = errors.New("origin hop quota exhausted")
	ErrSchemeDowgrade    = errors.New("redirect downgrades the scheme")
	ErrSchemeDowngrade   = ErrSchemeDowgrade
	ErrURLLength         = errors.New("url exceeds the length limit")
	ErrHopOrdinal        = errors.New("hop ordinal does not match a pending offer")
	ErrBadLedger         = errors.New("malformed ledger payload")
)

// Attempt states kept by the ledger.
const (
	AttemptPending   = "pending"
	AttemptAdvanced  = "advanced"
	AttemptCompleted = "completed"
	AttemptFailed    = "failed"
	AttemptRetired   = "retired"
)

// Leg states kept by the ledger.
const (
	LegStaged     = "staged"
	LegSettled    = "settled"
	LegRolledBack = "rolled-back"
)

// EdgeLimits bounds one hop ledger. MaxOriginHops is the lifetime hop quota of
// one target host inside the ledger, and RequireSecure refuses a redirect that
// would leave https.
type EdgeLimits struct {
	MaxAttempts   int
	MaxHops       int
	MaxOriginHops int
	MaxURLLength  int
	RequireSecure bool
}

// AttemptView is the externally visible state of one attempt. Pending is the
// number of hop offers that were staged but not settled.
type AttemptView struct {
	AttemptID string
	Method    string
	Origin    string
	Epoch     uint64
	State     string
	Hops      int
	Pending   int
	FinalURL  string
	Reason    string
}

// HopVerdict is the outcome of one staged hop offer. Compared is the number of
// visited records inspected by that decision.
type HopVerdict struct {
	AttemptID string
	Ordinal   int
	FromURL   string
	TargetURL string
	Status    int
	Method    string
	Epoch     uint64
	Compared  int
}

// Leg is one settled or rolled back redirect hop.
type Leg struct {
	AttemptID string
	Ordinal   int
	FromURL   string
	ToURL     string
	Status    int
	Method    string
	State     string
	Epoch     uint64
}

// AttemptStats counts the activity of one ledger.
type AttemptStats struct {
	Active           int
	Opened           int64
	Advanced         int64
	Completed        int64
	Failed           int64
	Retired          int64
	Offers           int64
	Settles          int64
	Rollbacks        int64
	LoopRejects      int64
	BudgetRejects    int64
	QuotaRejects     int64
	DowngradeRejects int64
	Rejected         int64
}

// HopAttemptLedger tracks per-attempt hops, the targets already visited, the
// fixed final target and the hop quota of every target host.
type HopAttemptLedger struct {
	limits     EdgeLimits
	mu         sync.Mutex
	epoch      uint64
	attempts   map[string]*attemptEntry
	originHops map[string]int
	stats      AttemptStats
}

// pendingHop carries the public verdict plus the canonical bookkeeping needed
// to settle it without reparsing the target.
type pendingHop struct {
	verdict    HopVerdict
	targetHost string
	targetKey  string
}

// attemptEntry is one attempt and the state that is not part of its public
// view. Visited records are the origin and every settled target; staged offers
// are deliberately absent until settled.
type attemptEntry struct {
	view         AttemptView
	originURL    string
	originKey    string
	legs         []Leg
	pending      *pendingHop
	visitedIndex map[string]struct{}
}

// NewHopAttemptLedger builds an empty ledger with the given limits.
func NewHopAttemptLedger(limits EdgeLimits) *HopAttemptLedger {
	return &HopAttemptLedger{
		limits:     limits,
		epoch:      1,
		attempts:   make(map[string]*attemptEntry),
		originHops: make(map[string]int),
	}
}

// ApplyLimits replaces the limits of the ledger. Invalid limits are rejected
// and leave the previous limits in place.
func (l *HopAttemptLedger) ApplyLimits(limits EdgeLimits) error {
	if !validEdgeLimits(limits) {
		return ErrInvalidArgument
	}
	l.mu.Lock()
	l.limits = limits
	l.mu.Unlock()
	return nil
}

// Limits returns the limits the ledger was built with.
func (l *HopAttemptLedger) Limits() EdgeLimits {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.limits
}

// Stats reports the counters of the ledger.
func (l *HopAttemptLedger) Stats() AttemptStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats
}

// ledgerSnapshot is the internal form sealed inside the opaque payload. It
// carries epochs, settled legs, pending offers, origin quotas and counters so a
// resumed ledger continues at the same accounting point.
type ledgerSnapshot struct {
	Limits     EdgeLimits
	Epoch      uint64
	Attempts   []attemptSnapshot
	OriginHops map[string]int
	Stats      AttemptStats
}

// attemptSnapshot preserves the pieces of an attempt that are not derivable
// from its public view, notably the origin URL and an unsettled offer.
type attemptSnapshot struct {
	View       AttemptView
	OriginURL  string
	CurrentURL string
	Legs       []Leg
	Pending    *HopVerdict
}

// ledgerEnvelope makes the payload tamper evident and lets a resumed process
// reject truncated or partially overwritten exports.
type ledgerEnvelope struct {
	Version  int             `json:"version"`
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

const ledgerPayloadVersion = 1

// marshalLedgerSnapshot encodes the payload that ExportLedger seals.
func marshalLedgerSnapshot(snap ledgerSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// ExportLedger seals attempts, legs, visited targets, origin quotas and
// counters into an opaque payload.
func (l *HopAttemptLedger) ExportLedger() ([]byte, error) {
	l.mu.Lock()
	snap := ledgerSnapshot{
		Limits:     l.limits,
		Epoch:      l.epoch,
		OriginHops: make(map[string]int, len(l.originHops)),
		Stats:      l.stats,
	}
	ids := make([]string, 0, len(l.attempts))
	for id := range l.attempts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	snap.Attempts = make([]attemptSnapshot, 0, len(ids))
	for _, id := range ids {
		entry := l.attempts[id]
		as := attemptSnapshot{
			View:       entry.view,
			OriginURL:  entry.originURL,
			CurrentURL: entry.currentURL(),
			Legs:       append([]Leg(nil), entry.legs...),
		}
		if entry.pending != nil {
			pending := entry.pending.verdict
			as.Pending = &pending
		}
		snap.Attempts = append(snap.Attempts, as)
	}
	for host, count := range l.originHops {
		snap.OriginHops[host] = count
	}
	l.mu.Unlock()

	payload, err := marshalLedgerSnapshot(snap)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	envelope := ledgerEnvelope{
		Version:  ledgerPayloadVersion,
		Payload:  payload,
		Checksum: hex.EncodeToString(sum[:]),
	}
	return json.Marshal(envelope)
}

// LoadLedger replaces the whole ledger with a payload after validating it. A
// malformed payload leaves the ledger untouched.
func (l *HopAttemptLedger) LoadLedger(data []byte) error {
	snap, err := decodeLedgerPayload(data)
	if err != nil {
		return ErrBadLedger
	}
	built, err := buildLedgerFromSnapshot(snap)
	if err != nil {
		return ErrBadLedger
	}

	l.mu.Lock()
	l.limits = built.limits
	l.epoch = built.epoch
	l.attempts = built.attempts
	l.originHops = built.originHops
	l.stats = built.stats
	l.mu.Unlock()
	return nil
}

func decodeLedgerPayload(data []byte) (ledgerSnapshot, error) {
	if len(data) == 0 {
		return ledgerSnapshot{}, ErrBadLedger
	}
	var envelope ledgerEnvelope
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&envelope); err != nil {
		return ledgerSnapshot{}, ErrBadLedger
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return ledgerSnapshot{}, ErrBadLedger
	}
	if envelope.Version != ledgerPayloadVersion || len(envelope.Payload) == 0 {
		return ledgerSnapshot{}, ErrBadLedger
	}
	sum := sha256.Sum256(envelope.Payload)
	want, err := hex.DecodeString(envelope.Checksum)
	if err != nil || len(want) != len(sum) ||
		subtle.ConstantTimeCompare(want, sum[:]) != 1 {
		return ledgerSnapshot{}, ErrBadLedger
	}

	var snap ledgerSnapshot
	payloadDecoder := json.NewDecoder(bytes.NewReader(envelope.Payload))
	payloadDecoder.DisallowUnknownFields()
	if err := payloadDecoder.Decode(&snap); err != nil {
		return ledgerSnapshot{}, ErrBadLedger
	}
	if err := payloadDecoder.Decode(&struct{}{}); err != io.EOF {
		return ledgerSnapshot{}, ErrBadLedger
	}
	return snap, nil
}

func buildLedgerFromSnapshot(snap ledgerSnapshot) (*HopAttemptLedger, error) {
	if !validEdgeLimits(snap.Limits) || snap.Epoch == 0 {
		return nil, ErrBadLedger
	}
	ledger := &HopAttemptLedger{
		limits:     snap.Limits,
		epoch:      snap.Epoch,
		attempts:   make(map[string]*attemptEntry, len(snap.Attempts)),
		originHops: make(map[string]int, len(snap.OriginHops)),
		stats:      snap.Stats,
	}
	for host, count := range snap.OriginHops {
		if host == "" || count < 0 {
			return nil, ErrBadLedger
		}
		ledger.originHops[host] = count
	}
	if ledger.stats.Active < 0 || ledger.stats.Opened < 0 || ledger.stats.Advanced < 0 ||
		ledger.stats.Completed < 0 || ledger.stats.Failed < 0 || ledger.stats.Retired < 0 ||
		ledger.stats.Offers < 0 || ledger.stats.Settles < 0 || ledger.stats.Rollbacks < 0 ||
		ledger.stats.LoopRejects < 0 || ledger.stats.BudgetRejects < 0 ||
		ledger.stats.QuotaRejects < 0 || ledger.stats.DowngradeRejects < 0 ||
		ledger.stats.Rejected < 0 {
		return nil, ErrBadLedger
	}

	active := 0
	var currentLegs int64
	computedQuota := make(map[string]int)
	for _, as := range snap.Attempts {
		view := as.View
		if view.AttemptID == "" || !validMethod(view.Method) ||
			view.Epoch == 0 || view.Epoch > snap.Epoch || view.Hops != len(as.Legs) {
			return nil, ErrBadLedger
		}
		if _, exists := ledger.attempts[view.AttemptID]; exists {
			return nil, ErrBadLedger
		}
		originParsed, err := validateStoredURL(as.OriginURL)
		if err != nil {
			return nil, err
		}
		if view.Origin != hostKey(originParsed) {
			return nil, ErrBadLedger
		}

		wantedCurrent := as.OriginURL
		previousMethod := view.Method
		if len(as.Legs) > 0 {
			previousMethod = ""
		}
		for i := range as.Legs {
			leg := as.Legs[i]
			if leg.AttemptID != view.AttemptID || leg.Epoch != view.Epoch ||
				leg.Ordinal != i+1 || leg.State != LegSettled ||
				!isRedirectStatus(leg.Status) || !validMethod(leg.Method) {
				return nil, ErrBadLedger
			}
			if _, err := validateStoredURL(leg.FromURL); err != nil {
				return nil, err
			}
			toParsed, err := validateStoredURL(leg.ToURL)
			if err != nil {
				return nil, err
			}
			if i == 0 && leg.FromURL != as.OriginURL {
				return nil, ErrBadLedger
			}
			if i > 0 && leg.FromURL != as.Legs[i-1].ToURL {
				return nil, ErrBadLedger
			}
			if previousMethod != "" && rewriteMethod(previousMethod, leg.Status) != leg.Method {
				return nil, ErrBadLedger
			}
			previousMethod = leg.Method
			wantedCurrent = leg.ToURL
			host := hostKey(toParsed)
			computedQuota[host]++
			currentLegs++
		}
		if len(as.Legs) > 0 {
			last := as.Legs[len(as.Legs)-1]
			if view.Method != last.Method {
				return nil, ErrBadLedger
			}
		}
		if as.CurrentURL != wantedCurrent {
			return nil, ErrBadLedger
		}

		entry := &attemptEntry{
			view:      view,
			originURL: as.OriginURL,
			originKey: canonicalHopURL(originParsed),
		}
		if _, err := validateStoredURL(as.CurrentURL); err != nil {
			return nil, ErrBadLedger
		}
		entry.legs = append([]Leg(nil), as.Legs...)
		if isActiveState(view.State) {
			entry.buildVisitedIndex()
		}

		switch view.State {
		case AttemptPending, AttemptAdvanced:
			active++
			if view.State == AttemptPending && view.Hops != 0 {
				return nil, ErrBadLedger
			}
			if view.State == AttemptAdvanced && view.Hops == 0 {
				return nil, ErrBadLedger
			}
			if view.FinalURL != "" || view.Reason != "" {
				return nil, ErrBadLedger
			}
		case AttemptCompleted:
			if view.Pending != 0 || as.Pending != nil ||
				view.FinalURL == "" || view.FinalURL != wantedCurrent {
				return nil, ErrBadLedger
			}
		case AttemptFailed:
			if view.Pending != 0 || as.Pending != nil || view.FinalURL != "" {
				return nil, ErrBadLedger
			}
		default:
			return nil, ErrBadLedger
		}

		if as.Pending != nil {
			pending := *as.Pending
			if view.State != AttemptPending && view.State != AttemptAdvanced {
				return nil, ErrBadLedger
			}
			if view.Pending != 1 || pending.AttemptID != view.AttemptID ||
				pending.Epoch != view.Epoch || pending.Ordinal != view.Hops+1 ||
				pending.FromURL != wantedCurrent || pending.Compared < 0 || pending.Compared > 10 ||
				!isRedirectStatus(pending.Status) || !validMethod(pending.Method) ||
				pending.Method != rewriteMethod(legMethodForPending(entry), pending.Status) {
				return nil, ErrBadLedger
			}
			targetParsed, err := validateStoredURL(pending.TargetURL)
			if err != nil {
				return nil, ErrBadLedger
			}
			if found, _ := entry.loopCheck(canonicalHopURL(targetParsed)); found {
				return nil, ErrBadLedger
			}
			entry.pending = &pendingHop{
				verdict:    pending,
				targetHost: hostKey(targetParsed),
				targetKey:  canonicalHopURL(targetParsed),
			}
		} else if view.Pending != 0 {
			return nil, ErrBadLedger
		}
		ledger.attempts[view.AttemptID] = entry
	}

	if ledger.stats.Active != active {
		return nil, ErrBadLedger
	}
	for host, count := range computedQuota {
		if ledger.originHops[host] < count {
			return nil, ErrBadLedger
		}
	}
	if ledger.stats.Settles < currentLegs {
		return nil, ErrBadLedger
	}
	return ledger, nil
}

func legMethodForPending(entry *attemptEntry) string {
	if len(entry.legs) == 0 {
		return entry.view.Method
	}
	return entry.legs[len(entry.legs)-1].Method
}

// validEdgeLimits reports whether the limits are usable.
func validEdgeLimits(limits EdgeLimits) bool {
	return limits.MaxAttempts > 0 &&
		limits.MaxHops > 0 &&
		limits.MaxOriginHops > 0 &&
		limits.MaxURLLength > 0
}

// validMethod reports whether one request method is carried by the ledger.
func validMethod(method string) bool {
	switch method {
	case "GET", "POST", "HEAD", "PUT":
		return true
	}
	return false
}

// parseHopURL reports whether one absolute http or https url is usable.
func parseHopURL(raw string) (*url.URL, bool) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || !parsed.IsAbs() {
		return nil, false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, false
	}
	return parsed, true
}

func isHTTPS(parsed *url.URL) bool {
	return strings.EqualFold(parsed.Scheme, "https")
}

func validateStoredURL(raw string) (*url.URL, error) {
	parsed, ok := parseHopURL(raw)
	if !ok {
		return nil, ErrInvalidArgument
	}
	return parsed, nil
}

func hostKey(parsed *url.URL) string {
	return strings.ToLower(parsed.Host)
}

// canonicalHopURL compares redirect targets without scheme/host case or
// fragment noise. Paths and query strings remain significant.
func canonicalHopURL(parsed *url.URL) string {
	var b strings.Builder
	b.Grow(len(parsed.Scheme) + len(parsed.Host) + len(parsed.EscapedPath()) + len(parsed.RawQuery) + 4)
	b.WriteString(strings.ToLower(parsed.Scheme))
	b.WriteString("://")
	if parsed.User != nil {
		b.WriteString(parsed.User.String())
		b.WriteByte('@')
	}
	b.WriteString(strings.ToLower(parsed.Host))
	path := parsed.EscapedPath()
	if path == "" {
		path = "/"
	}
	b.WriteString(path)
	if parsed.RawQuery != "" {
		b.WriteByte('?')
		b.WriteString(parsed.RawQuery)
	}
	return b.String()
}

func canonicalKeyOf(raw string) string {
	parsed, ok := parseHopURL(raw)
	if !ok {
		return raw
	}
	return canonicalHopURL(parsed)
}

// loopCheck reports whether key was visited and how many visited records had
// to be compared. A lookup index is built only after a chain exceeds ten
// visited records, keeping ordinary chains both allocation-light and bounded.
func (e *attemptEntry) loopCheck(key string) (bool, int) {
	if e.visitedIndex != nil {
		_, found := e.visitedIndex[key]
		return found, 1
	}
	compared := 1
	if e.originKey == key {
		return true, compared
	}
	for i := range e.legs {
		compared++
		if canonicalKeyOf(e.legs[i].ToURL) == key {
			return true, compared
		}
	}
	return false, compared
}

func (e *attemptEntry) currentURL() string {
	if len(e.legs) == 0 {
		return e.originURL
	}
	return e.legs[len(e.legs)-1].ToURL
}

func (e *attemptEntry) buildVisitedIndex() {
	if e.visitedIndex != nil || 1+len(e.legs) <= 10 {
		return
	}
	index := make(map[string]struct{}, 1+len(e.legs))
	index[e.originKey] = struct{}{}
	for i := range e.legs {
		index[canonicalKeyOf(e.legs[i].ToURL)] = struct{}{}
	}
	e.visitedIndex = index
}

func (e *attemptEntry) noteVisited(key string) {
	e.buildVisitedIndex()
	if e.visitedIndex != nil {
		e.visitedIndex[key] = struct{}{}
	}
}

// isRedirectStatus reports whether one status code redirects a request.
func isRedirectStatus(status int) bool {
	switch status {
	case 301, 302, 303, 307, 308:
		return true
	}
	return false
}

func rewriteMethod(method string, status int) string {
	switch status {
	case 301, 302, 303:
		if method == "POST" {
			return "GET"
		}
	}
	return method
}

func secureDowngrade(limits EdgeLimits, fromURL string, target *url.URL) bool {
	if !limits.RequireSecure {
		return false
	}
	if !strings.EqualFold(target.Scheme, "http") {
		return false
	}
	from, ok := parseHopURL(fromURL)
	return ok && strings.EqualFold(from.Scheme, "https")
}

func isActiveState(state string) bool {
	return state == AttemptPending || state == AttemptAdvanced
}

func isTerminalState(state string) bool {
	return state == AttemptCompleted || state == AttemptFailed || state == AttemptRetired
}

func (l *HopAttemptLedger) rejectOffer(err error) error {
	l.stats.Rejected++
	switch {
	case errors.Is(err, ErrHopLoop):
		l.stats.LoopRejects++
	case errors.Is(err, ErrHopBudget):
		l.stats.BudgetRejects++
	case errors.Is(err, ErrOriginQuota):
		l.stats.QuotaRejects++
	case errors.Is(err, ErrSchemeDowgrade):
		l.stats.DowngradeRejects++
	}
	return err
}
