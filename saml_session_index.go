package task

import (
	"bytes"
	"container/heap"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported by the SAML session index.
var (
	ErrInvalidArgument = errors.New("invalid session argument")
	ErrSessionExists   = errors.New("session already exists")
	ErrSessionMissing  = errors.New("session not found")
	ErrSessionClosed   = errors.New("session already closed")
	ErrSessionExpired  = errors.New("session expired")
	ErrSubjectMissing  = errors.New("subject not found")
	ErrAssertionReused = errors.New("assertion already indexed")
	ErrSessionLimit    = errors.New("session budget exhausted")
	ErrSubjectLimit    = errors.New("subject session budget exhausted")
	ErrAssertionLimit  = errors.New("assertion budget exhausted")
	ErrClockBackwards  = errors.New("clock moved backwards")
	ErrSessionSnapshot = errors.New("malformed session snapshot")
)

var errSessionInconsistent = errors.New("session index inconsistent")

const (
	snapshotMagic   = "SSIX1"
	snapshotVersion = 1
)

// Config bounds one SAML session index.
type Config struct {
	MaxSessions   int
	MaxSubjects   int
	MaxAssertions int
	MaxScan       int
	MaxPerSubject int
}

// SessionSpec declares one session and its first assertion.
type SessionSpec struct {
	SessionID    string
	Subject      string
	NameID       string
	AssertionID  string
	IssuedAt     int64
	NotOnOrAfter int64
}

// SessionView reports one live session.
type SessionView struct {
	SessionID    string
	Subject      string
	NameID       string
	AssertionID  string
	Assertions   int
	IssuedAt     int64
	NotOnOrAfter int64
	Revision     uint64
}

// LogoutReport describes one session logout.
type LogoutReport struct {
	SessionID  string
	Subject    string
	Assertions int
	Revision   uint64
}

// BulkReport describes one logout that covers every session of one subject.
type BulkReport struct {
	Subject    string
	Sessions   int
	Assertions int
	Revision   uint64
}

// ExpireReport describes one expiry pass.
type ExpireReport struct {
	Now        int64
	Expired    int
	Assertions int
	Remaining  int
	Revision   uint64
}

// CompactionReport describes one compaction pass.
type CompactionReport struct {
	Revision uint64
	Before   int
	After    int
	Dropped  int
}

// Summary reports the shape of the session index.
type Summary struct {
	Sessions   int
	Subjects   int
	Assertions int
	Revision   uint64
}

// Stats counts the activity of one session index.
type Stats struct {
	Created     int64
	Reissued    int64
	LoggedOut   int64
	Revoked     int64
	Expired     int64
	Rejected    int64
	Sessions    int
	Assertions  int
	Scanned     int
	Compactions int64
	Restores    int64
}

// sessionRecord is one internal session row.
type sessionRecord struct {
	sessionID    string
	subject      string
	nameID       string
	notOnOrAfter int64
	issuedAt     int64
	assertions   []string
	revision     uint64
	heapIndex    int
}

type expiryHeap []*sessionRecord

func (h expiryHeap) Len() int {
	return len(h)
}

func (h expiryHeap) Less(i, j int) bool {
	left := h[i]
	right := h[j]
	if left.notOnOrAfter != right.notOnOrAfter {
		return left.notOnOrAfter < right.notOnOrAfter
	}
	return left.sessionID < right.sessionID
}

func (h expiryHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].heapIndex = i
	h[j].heapIndex = j
}

func (h *expiryHeap) Push(value any) {
	record := value.(*sessionRecord)
	record.heapIndex = len(*h)
	*h = append(*h, record)
}

func (h *expiryHeap) Pop() any {
	old := *h
	last := len(old) - 1
	record := old[last]
	old[last] = nil
	*h = old[:last]
	record.heapIndex = -1
	return record
}

// SessionStore keeps sessions, the subject index and the assertion index over
// one revision, one session budget, one assertion budget and one scan budget.
type SessionStore struct {
	cfg Config

	mu          sync.Mutex
	generation  uint64
	lastExpiry  int64
	sessions    map[string]*sessionRecord
	bySubject   map[string]map[string]struct{}
	byAssertion map[string]string
	closed      map[string]bool
	material    []uint64
	expiry      expiryHeap
	lastReport  ExpireReport
	lastFold    CompactionReport
	stats       Stats
}

type snapshotSession struct {
	SessionID    string   `json:"session_id"`
	Subject      string   `json:"subject"`
	NameID       string   `json:"name_id"`
	IssuedAt     int64    `json:"issued_at"`
	NotOnOrAfter int64    `json:"not_on_or_after"`
	Revision     uint64   `json:"revision"`
	Assertions   []string `json:"assertions"`
}

type snapshotState struct {
	Version    int               `json:"version"`
	Generation uint64            `json:"generation"`
	LastExpiry int64             `json:"last_expiry"`
	LastReport ExpireReport      `json:"last_report"`
	LastFold   CompactionReport  `json:"last_fold"`
	Stats      Stats             `json:"stats"`
	Material   []uint64          `json:"material"`
	Closed     []string          `json:"closed"`
	Sessions   []snapshotSession `json:"sessions"`
}

// NewSessionStore builds a usable, empty index with the given bounds.
func NewSessionStore(cfg Config) *SessionStore {
	return &SessionStore{
		cfg:         cfg,
		sessions:    make(map[string]*sessionRecord),
		bySubject:   make(map[string]map[string]struct{}),
		byAssertion: make(map[string]string),
		closed:      make(map[string]bool),
		expiry:      make(expiryHeap, 0),
	}
}

// Config returns the bounds the index was built with.
func (s *SessionStore) Config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// Reconfigure replaces the bounds used by later operations.
func (s *SessionStore) Reconfigure(cfg Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if cfg.MaxSessions < 0 || cfg.MaxSubjects < 0 || cfg.MaxAssertions < 0 ||
		cfg.MaxScan < 0 || cfg.MaxPerSubject < 0 {
		s.stats.Rejected++
		return ErrInvalidArgument
	}
	s.cfg = cfg
	return nil
}

// Create registers one session with its first assertion.
func (s *SessionStore) Create(spec SessionSpec) (SessionView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.stats.Scanned = 1
	if !validSessionSpec(spec) {
		s.stats.Rejected++
		return SessionView{}, ErrInvalidArgument
	}
	if _, exists := s.sessions[spec.SessionID]; exists {
		s.stats.Rejected++
		return SessionView{}, ErrSessionExists
	}
	if s.closed[spec.SessionID] {
		s.stats.Rejected++
		return SessionView{}, ErrSessionExists
	}
	if _, exists := s.byAssertion[spec.AssertionID]; exists {
		s.stats.Rejected++
		return SessionView{}, ErrAssertionReused
	}
	if s.cfg.MaxSessions > 0 && len(s.sessions) >= s.cfg.MaxSessions {
		s.stats.Rejected++
		return SessionView{}, ErrSessionLimit
	}

	subjectSet := s.bySubject[spec.Subject]
	subjectExists := subjectSet != nil && len(subjectSet) > 0
	if s.cfg.MaxSubjects > 0 && !subjectExists && len(s.bySubject) >= s.cfg.MaxSubjects {
		s.stats.Rejected++
		return SessionView{}, ErrSubjectLimit
	}
	if s.cfg.MaxPerSubject > 0 && len(subjectSet) >= s.cfg.MaxPerSubject {
		s.stats.Rejected++
		return SessionView{}, ErrSubjectLimit
	}
	if s.cfg.MaxAssertions > 0 && len(s.byAssertion) >= s.cfg.MaxAssertions {
		s.stats.Rejected++
		return SessionView{}, ErrAssertionLimit
	}

	s.generation++
	record := &sessionRecord{
		sessionID:    spec.SessionID,
		subject:      spec.Subject,
		nameID:       spec.NameID,
		issuedAt:     spec.IssuedAt,
		notOnOrAfter: spec.NotOnOrAfter,
		assertions:   []string{spec.AssertionID},
		revision:     s.generation,
		heapIndex:    -1,
	}
	s.sessions[record.sessionID] = record
	s.byAssertion[spec.AssertionID] = record.sessionID
	if subjectSet == nil {
		subjectSet = make(map[string]struct{})
		s.bySubject[spec.Subject] = subjectSet
	}
	subjectSet[record.sessionID] = struct{}{}
	heap.Push(&s.expiry, record)
	s.stats.Created++

	return sessionViewLocked(record), nil
}

// Reissue attaches one more assertion to a live session.
func (s *SessionStore) Reissue(sessionID, assertionID string, now int64) (SessionView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.stats.Scanned = 1
	if isBlank(sessionID) || isBlank(assertionID) {
		s.stats.Rejected++
		return SessionView{}, ErrInvalidArgument
	}
	record, ok := s.sessions[sessionID]
	if !ok {
		s.stats.Rejected++
		return SessionView{}, ErrSessionMissing
	}
	if now >= record.notOnOrAfter {
		s.stats.Rejected++
		return SessionView{}, ErrSessionExpired
	}
	if _, exists := s.byAssertion[assertionID]; exists {
		s.stats.Rejected++
		return SessionView{}, ErrAssertionReused
	}
	if s.cfg.MaxAssertions > 0 && len(s.byAssertion) >= s.cfg.MaxAssertions {
		s.stats.Rejected++
		return SessionView{}, ErrAssertionLimit
	}

	s.generation++
	record.revision = s.generation
	record.assertions = append(record.assertions, assertionID)
	s.byAssertion[assertionID] = record.sessionID
	s.stats.Reissued++

	return sessionViewLocked(record), nil
}

// Logout ends one session and drops its assertions from the index.
func (s *SessionStore) Logout(sessionID string, now int64) (LogoutReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.stats.Scanned = 1
	_ = now
	if isBlank(sessionID) {
		s.stats.Rejected++
		return LogoutReport{}, ErrInvalidArgument
	}
	record, ok := s.sessions[sessionID]
	if !ok {
		if s.closed[sessionID] {
			s.stats.Rejected++
			return LogoutReport{}, ErrSessionClosed
		}
		s.stats.Rejected++
		return LogoutReport{}, ErrSessionMissing
	}

	s.generation++
	assertionCount := s.removeLiveSessionLocked(record)
	s.closed[record.sessionID] = true
	s.material = append(s.material, s.generation)
	s.stats.LoggedOut++

	return LogoutReport{
		SessionID:  record.sessionID,
		Subject:    record.subject,
		Assertions: assertionCount,
		Revision:   s.generation,
	}, nil
}

// RevokeSubject ends every session of one subject.
func (s *SessionStore) RevokeSubject(subject string) (BulkReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if isBlank(subject) {
		s.stats.Rejected++
		return BulkReport{}, ErrInvalidArgument
	}
	subjectSet := s.bySubject[subject]
	if len(subjectSet) == 0 {
		s.stats.Scanned = 1
		s.stats.Rejected++
		return BulkReport{}, ErrSubjectMissing
	}

	sessionIDs := make([]string, 0, len(subjectSet))
	for sessionID := range subjectSet {
		sessionIDs = append(sessionIDs, sessionID)
	}
	sort.Strings(sessionIDs)

	records := make([]*sessionRecord, 0, len(sessionIDs))
	for _, sessionID := range sessionIDs {
		record, ok := s.sessions[sessionID]
		if !ok || record.subject != subject {
			s.stats.Rejected++
			return BulkReport{}, ErrSessionMissing
		}
		records = append(records, record)
	}

	report := BulkReport{Subject: subject, Sessions: len(records)}
	for _, record := range records {
		s.generation++
		report.Assertions += s.removeLiveSessionLocked(record)
		s.closed[record.sessionID] = true
		s.material = append(s.material, s.generation)
		s.stats.Revoked++
	}
	report.Revision = s.generation
	s.stats.Scanned = len(records)

	return report, nil
}

// Expire drops every session that reached its deadline.
func (s *SessionStore) Expire(now int64) (ExpireReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if now < s.lastExpiry {
		s.stats.Rejected++
		return ExpireReport{}, ErrClockBackwards
	}
	s.lastExpiry = now

	scanned := 0
	expired := 0
	assertionCount := 0
	for s.expiry.Len() > 0 {
		if s.cfg.MaxScan > 0 && scanned >= s.cfg.MaxScan {
			break
		}
		top := s.expiry[0]
		scanned++
		if top.notOnOrAfter > now {
			break
		}

		record := heap.Pop(&s.expiry).(*sessionRecord)
		assertionCount += s.removeLiveSessionLocked(record)
		expired++
		s.stats.Expired++
	}

	if expired > 0 {
		s.generation++
	}
	s.stats.Scanned = scanned

	report := ExpireReport{
		Now:        now,
		Expired:    expired,
		Assertions: assertionCount,
		Remaining:  len(s.sessions),
		Revision:   s.generation,
	}
	s.lastReport = report
	return report, nil
}

// SessionOf reports one session by its identifier.
func (s *SessionStore) SessionOf(sessionID string) (SessionView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.sessions[sessionID]
	if !ok {
		return SessionView{}, false
	}
	return sessionViewLocked(record), true
}

// SessionByAssertion reports the session that owns one assertion.
func (s *SessionStore) SessionByAssertion(assertionID string) (SessionView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sessionID, ok := s.byAssertion[assertionID]
	if !ok {
		return SessionView{}, false
	}
	record, ok := s.sessions[sessionID]
	if !ok {
		return SessionView{}, false
	}
	return sessionViewLocked(record), true
}

// SessionsOf lists the live sessions of one subject in ascending order.
func (s *SessionStore) SessionsOf(subject string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	subjectSet := s.bySubject[subject]
	sessionIDs := make([]string, 0, len(subjectSet))
	for sessionID := range subjectSet {
		sessionIDs = append(sessionIDs, sessionID)
	}
	sort.Strings(sessionIDs)
	return sessionIDs
}

// Subjects lists the subjects that own at least one live session.
func (s *SessionStore) Subjects() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	subjects := make([]string, 0, len(s.bySubject))
	for subject := range s.bySubject {
		if len(s.bySubject[subject]) > 0 {
			subjects = append(subjects, subject)
		}
	}
	sort.Strings(subjects)
	return subjects
}

// SubjectCount reports how many live sessions one subject owns.
func (s *SessionStore) SubjectCount(subject string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.bySubject[subject])
}

// AssertionCount reports how many assertions the index holds.
func (s *SessionStore) AssertionCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.byAssertion)
}

// ActiveSessions reports how many sessions are live.
func (s *SessionStore) ActiveSessions() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

// SoonestExpiry reports the session that reaches its deadline first.
func (s *SessionStore) SoonestExpiry() (SessionView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.expiry.Len() == 0 {
		return SessionView{}, false
	}
	s.stats.Scanned = 1
	return sessionViewLocked(s.expiry[0]), true
}

// LastExpiry reports the most recent expiry pass.
func (s *SessionStore) LastExpiry() ExpireReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastReport
}

// Summary reports the shape of the index.
func (s *SessionStore) Summary() Summary {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Summary{
		Sessions:   len(s.sessions),
		Subjects:   len(s.bySubject),
		Assertions: len(s.byAssertion),
		Revision:   s.generation,
	}
}

// Stats reports the counters of the index.
func (s *SessionStore) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()

	stats := s.stats
	stats.Sessions = len(s.sessions)
	stats.Assertions = len(s.byAssertion)
	return stats
}

// Generation reports the current revision.
func (s *SessionStore) Generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.generation
}

// Compact folds pending closed material into the current revision baseline.
func (s *SessionStore) Compact() (CompactionReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.validateLocked(); err != nil {
		return CompactionReport{}, err
	}

	before := len(s.material)
	report := CompactionReport{
		Revision: s.generation,
		Before:   before,
		After:    0,
		Dropped:  before,
	}
	if before > 0 {
		s.generation++
		report.Revision = s.generation
		s.material = s.material[:0]
	}

	s.lastFold = report
	s.stats.Compactions++
	s.stats.Scanned = 0
	return report, nil
}

// LastCompaction reports the most recent compaction pass.
func (s *SessionStore) LastCompaction() CompactionReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastFold
}

// Validate checks the internal consistency of the index.
func (s *SessionStore) Validate() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.validateLocked()
}

// Snapshot exports the index as opaque bytes.
func (s *SessionStore) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.validateLocked(); err != nil {
		return nil, err
	}

	state := snapshotState{
		Version:    snapshotVersion,
		Generation: s.generation,
		LastExpiry: s.lastExpiry,
		LastReport: s.lastReport,
		LastFold:   s.lastFold,
		Stats:      s.stats,
		Material:   append([]uint64(nil), s.material...),
		Closed:     make([]string, 0, len(s.closed)),
		Sessions:   make([]snapshotSession, 0, len(s.sessions)),
	}
	state.Stats.Sessions = len(s.sessions)
	state.Stats.Assertions = len(s.byAssertion)
	for sessionID := range s.closed {
		state.Closed = append(state.Closed, sessionID)
	}
	sort.Strings(state.Closed)
	for _, record := range s.sessions {
		state.Sessions = append(state.Sessions, snapshotSession{
			SessionID:    record.sessionID,
			Subject:      record.subject,
			NameID:       record.nameID,
			IssuedAt:     record.issuedAt,
			NotOnOrAfter: record.notOnOrAfter,
			Revision:     record.revision,
			Assertions:   append([]string(nil), record.assertions...),
		})
	}
	sort.Slice(state.Sessions, func(i, j int) bool {
		return state.Sessions[i].SessionID < state.Sessions[j].SessionID
	})

	payload, err := json.Marshal(&state)
	if err != nil {
		return nil, ErrSessionSnapshot
	}
	checksum := sha256.Sum256(payload)
	data := make([]byte, 0, len(snapshotMagic)+sha256.Size+len(payload))
	data = append(data, snapshotMagic...)
	data = append(data, checksum[:]...)
	data = append(data, payload...)
	return data, nil
}

// Restore replaces the whole index with one exported earlier.
func (s *SessionStore) Restore(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	prefixLength := len(snapshotMagic) + sha256.Size
	if len(data) < prefixLength || string(data[:len(snapshotMagic)]) != snapshotMagic {
		return ErrSessionSnapshot
	}
	payload := data[prefixLength:]
	checksum := sha256.Sum256(payload)
	if !bytes.Equal(data[len(snapshotMagic):prefixLength], checksum[:]) {
		return ErrSessionSnapshot
	}

	var state snapshotState
	if err := json.Unmarshal(payload, &state); err != nil || state.Version != snapshotVersion {
		return ErrSessionSnapshot
	}

	restored, err := s.buildRestoredLocked(&state)
	if err != nil {
		return ErrSessionSnapshot
	}
	restored.stats.Restores++

	s.generation = restored.generation
	s.lastExpiry = restored.lastExpiry
	s.sessions = restored.sessions
	s.bySubject = restored.bySubject
	s.byAssertion = restored.byAssertion
	s.closed = restored.closed
	s.material = restored.material
	s.expiry = restored.expiry
	s.lastReport = restored.lastReport
	s.lastFold = restored.lastFold
	s.stats = restored.stats
	return nil
}

func (s *SessionStore) buildRestoredLocked(state *snapshotState) (*SessionStore, error) {
	restored := &SessionStore{
		cfg:         s.cfg,
		generation:  state.Generation,
		lastExpiry:  state.LastExpiry,
		sessions:    make(map[string]*sessionRecord, len(state.Sessions)),
		bySubject:   make(map[string]map[string]struct{}),
		byAssertion: make(map[string]string),
		closed:      make(map[string]bool, len(state.Closed)),
		material:    append([]uint64(nil), state.Material...),
		expiry:      make(expiryHeap, 0, len(state.Sessions)),
		lastReport:  state.LastReport,
		lastFold:    state.LastFold,
		stats:       state.Stats,
	}

	assertionOwners := make(map[string]string, len(state.Sessions))
	for _, item := range state.Sessions {
		if isBlank(item.SessionID) || isBlank(item.Subject) || isBlank(item.NameID) || isBlank(item.Assertions[0]) {
			return nil, errSessionInconsistent
		}
		if item.NotOnOrAfter <= item.IssuedAt || item.Revision == 0 || item.Revision > state.Generation {
			return nil, errSessionInconsistent
		}
		if len(item.Assertions) == 0 {
			return nil, errSessionInconsistent
		}
		if _, duplicate := restored.sessions[item.SessionID]; duplicate {
			return nil, errSessionInconsistent
		}

		record := &sessionRecord{
			sessionID:    item.SessionID,
			subject:      item.Subject,
			nameID:       item.NameID,
			issuedAt:     item.IssuedAt,
			notOnOrAfter: item.NotOnOrAfter,
			assertions:   append([]string(nil), item.Assertions...),
			revision:     item.Revision,
			heapIndex:    -1,
		}
		restored.sessions[record.sessionID] = record
		restored.expiry = append(restored.expiry, record)

		subjectSet := restored.bySubject[record.subject]
		if subjectSet == nil {
			subjectSet = make(map[string]struct{})
			restored.bySubject[record.subject] = subjectSet
		}
		subjectSet[record.sessionID] = struct{}{}

		for _, assertionID := range record.assertions {
			if isBlank(assertionID) {
				return nil, errSessionInconsistent
			}
			if owner, exists := assertionOwners[assertionID]; exists && owner != record.sessionID {
				return nil, errSessionInconsistent
			}
			assertionOwners[assertionID] = record.sessionID
			restored.byAssertion[assertionID] = record.sessionID
		}
	}

	heap.Init(&restored.expiry)
	for index, record := range restored.expiry {
		record.heapIndex = index
	}
	for _, sessionID := range state.Closed {
		if isBlank(sessionID) {
			return nil, errSessionInconsistent
		}
		if _, live := restored.sessions[sessionID]; live {
			return nil, errSessionInconsistent
		}
		restored.closed[sessionID] = true
	}
	if err := restored.validateLocked(); err != nil {
		return nil, err
	}
	return restored, nil
}

func (s *SessionStore) removeLiveSessionLocked(record *sessionRecord) int {
	assertionCount := len(record.assertions)
	for _, assertionID := range record.assertions {
		delete(s.byAssertion, assertionID)
	}

	if subjectSet := s.bySubject[record.subject]; subjectSet != nil {
		delete(subjectSet, record.sessionID)
		if len(subjectSet) == 0 {
			delete(s.bySubject, record.subject)
		}
	}

	if record.heapIndex >= 0 && record.heapIndex < len(s.expiry) && s.expiry[record.heapIndex] == record {
		heap.Remove(&s.expiry, record.heapIndex)
	}
	delete(s.sessions, record.sessionID)
	return assertionCount
}

func (s *SessionStore) validateLocked() error {
	if s.cfg.MaxSessions < 0 || s.cfg.MaxSubjects < 0 || s.cfg.MaxAssertions < 0 ||
		s.cfg.MaxScan < 0 || s.cfg.MaxPerSubject < 0 {
		return errSessionInconsistent
	}

	assertionOwners := make(map[string]string, len(s.byAssertion))
	subjectCounts := make(map[string]int, len(s.bySubject))

	for sessionID, record := range s.sessions {
		if record == nil || sessionID == "" || record.sessionID != sessionID {
			return errSessionInconsistent
		}
		if isBlank(record.subject) || isBlank(record.nameID) {
			return errSessionInconsistent
		}
		if record.notOnOrAfter <= record.issuedAt || record.revision == 0 || record.revision > s.generation {
			return errSessionInconsistent
		}
		if len(record.assertions) == 0 {
			return errSessionInconsistent
		}

		subjectSet := s.bySubject[record.subject]
		if subjectSet == nil {
			return errSessionInconsistent
		}
		if _, exists := subjectSet[sessionID]; !exists {
			return errSessionInconsistent
		}
		subjectCounts[record.subject]++

		for _, assertionID := range record.assertions {
			if isBlank(assertionID) {
				return errSessionInconsistent
			}
			if owner, exists := assertionOwners[assertionID]; exists && owner != sessionID {
				return errSessionInconsistent
			}
			assertionOwners[assertionID] = sessionID
			owner, exists := s.byAssertion[assertionID]
			if !exists || owner != sessionID {
				return errSessionInconsistent
			}
		}

		if record.heapIndex < 0 || record.heapIndex >= len(s.expiry) || s.expiry[record.heapIndex] != record {
			return errSessionInconsistent
		}
	}

	if len(s.byAssertion) != len(assertionOwners) {
		return errSessionInconsistent
	}
	for assertionID, owner := range s.byAssertion {
		if _, exists := assertionOwners[assertionID]; !exists {
			return errSessionInconsistent
		}
		record, exists := s.sessions[owner]
		if !exists {
			return errSessionInconsistent
		}
		found := false
		for _, indexedAssertion := range record.assertions {
			if indexedAssertion == assertionID {
				found = true
				break
			}
		}
		if !found {
			return errSessionInconsistent
		}
	}

	if len(s.bySubject) != len(subjectCounts) {
		return errSessionInconsistent
	}
	for subject, subjectSet := range s.bySubject {
		if len(subjectSet) == 0 || len(subjectSet) != subjectCounts[subject] {
			return errSessionInconsistent
		}
		for sessionID := range subjectSet {
			record, exists := s.sessions[sessionID]
			if !exists || record.subject != subject {
				return errSessionInconsistent
			}
		}
	}

	for sessionID := range s.closed {
		if isBlank(sessionID) {
			return errSessionInconsistent
		}
		if _, exists := s.sessions[sessionID]; exists {
			return errSessionInconsistent
		}
	}

	if len(s.expiry) != len(s.sessions) {
		return errSessionInconsistent
	}
	for index, record := range s.expiry {
		if record == nil || record.heapIndex != index || s.sessions[record.sessionID] != record {
			return errSessionInconsistent
		}
		if index > 0 {
			parent := (index - 1) / 2
			if s.expiry.Less(index, parent) {
				return errSessionInconsistent
			}
		}
	}

	for _, revision := range s.material {
		if revision > s.generation {
			return errSessionInconsistent
		}
	}
	if s.lastReport.Revision > s.generation || s.lastFold.Revision > s.generation {
		return errSessionInconsistent
	}
	return nil
}

func validSessionSpec(spec SessionSpec) bool {
	return !isBlank(spec.SessionID) &&
		!isBlank(spec.Subject) &&
		!isBlank(spec.NameID) &&
		!isBlank(spec.AssertionID) &&
		spec.NotOnOrAfter > spec.IssuedAt
}

func sessionViewLocked(record *sessionRecord) SessionView {
	assertionID := ""
	if len(record.assertions) > 0 {
		assertionID = record.assertions[len(record.assertions)-1]
	}
	return SessionView{
		SessionID:    record.sessionID,
		Subject:      record.subject,
		NameID:       record.nameID,
		AssertionID:  assertionID,
		Assertions:   len(record.assertions),
		IssuedAt:     record.issuedAt,
		NotOnOrAfter: record.notOnOrAfter,
		Revision:     record.revision,
	}
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}
