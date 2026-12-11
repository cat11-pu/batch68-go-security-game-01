package task

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"sort"
	"sync"
)

// Errors reported by the on-call escalation ledger.
var (
	ErrConfig             = errors.New("invalid on-call config")
	ErrArgument           = errors.New("invalid on-call argument")
	ErrIncidentLimit      = errors.New("incident table full")
	ErrDuplicateIncident  = errors.New("incident already opened")
	ErrUnknownIncident    = errors.New("unknown incident")
	ErrIncidentClosed     = errors.New("incident is already closed")
	ErrAlreadyClosed      = errors.New("incident is already closed")
	ErrRungLimit          = errors.New("escalation ladder exhausted")
	ErrRosterLimit        = errors.New("roster full")
	ErrDuplicateResponder = errors.New("responder already on the roster")
	ErrUnknownResponder   = errors.New("unknown responder")
	ErrNoResponder        = errors.New("roster is empty")
	ErrStageLimit         = errors.New("staged escalation table full")
	ErrUnknownStage       = errors.New("unknown staged escalation")
	ErrStaleStage         = errors.New("staged escalation belongs to an older roster")
	ErrSnapshot           = errors.New("malformed on-call snapshot")
	ErrInvariant          = errors.New("on-call ledger invariant violated")
)

const (
	snapshotMagic   = "OCER1"
	snapshotVersion = uint64(1)
	indexedScanned  = 1
)

// Config bounds one on-call escalation ledger.
type Config struct {
	MaxIncidents int // incidents the table may hold
	MaxRungs     int // escalation levels one incident may reach
	MaxRoster    int // responders on the rotation roster
	MaxStaged    int // staged escalations the ledger may hold
	MaxScan      int // entries one operation may inspect
}

// ResponderView reports one responder and its rotation slot.
type ResponderView struct {
	Responder string
	Order     int
	Revision  uint64
}

// IncidentView reports one incident.
type IncidentView struct {
	Incident  string
	Severity  string
	Level     int
	Responder string
	Closed    bool
	Staged    bool
	Revision  uint64
}

// StageView is one staged escalation. The token is only usable while the
// incident stays open and the roster generation is unchanged.
type StageView struct {
	Incident  string
	Token     uint64
	Level     int
	Responder string
	Roster    uint64
	Revision  uint64
}

// EscalationReceipt is the outcome of one accepted escalation.
type EscalationReceipt struct {
	Incident  string
	Token     uint64
	Level     int
	Responder string
	Rotation  uint64
	Scanned   int
	Revision  uint64
}

// AckReceipt is the outcome of one accepted acknowledgement.
type AckReceipt struct {
	Incident  string
	Responder string
	Level     int
	Revision  uint64
}

// CloseReport describes one accepted close.
type CloseReport struct {
	Incident string
	Outcome  string
	Level    int
	Released int
	Scanned  int
	Revision uint64
}

// Summary reports the shape of the ledger.
type Summary struct {
	Incidents  int
	Open       int
	Closed     int
	Staged     int
	Responders int
	Rotation   uint64
	Revision   uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Opens         int64
	Stages        int64
	Escalations   int64
	Acks          int64
	Closes        int64
	RosterAdds    int64
	RosterRemoves int64
	Rejected      int64
	Restores      int64
	Incidents     int
	Open          int
	Responders    int
	Rotation      uint64
	Scanned       int
	Revision      uint64
}

// responderRow is one roster entry.
type responderRow struct {
	responder string
	order     int
	revision  uint64
}

// stageRow is one staged escalation.
type stageRow struct {
	token     uint64
	incident  string
	level     int
	responder string
	roster    uint64
	revision  uint64
}

// incidentRow is one incident.
type incidentRow struct {
	incident  string
	severity  string
	level     int
	responder string
	closed    bool
	stage     uint64
	revision  uint64
}

// OncallEscalationRotation arbitrates the incident table and the rotation
// roster. Indexes keep the hot path proportional to the records directly
// touched by one operation rather than the size of either table.
type OncallEscalationRotation struct {
	cfg Config

	mu               sync.Mutex
	revision         uint64
	rotation         uint64
	rosterGeneration uint64
	nextToken        uint64
	responders       map[string]*responderRow
	roster           []*responderRow
	incidents        map[string]*incidentRow
	stages           map[uint64]*stageRow
	levelIndex       map[int]map[string]struct{}
	pendingIndex     map[string]struct{}
	stats            Stats
	lastStage        StageView
	lastEscalation   EscalationReceipt
	lastClose        CloseReport
}

// NewOncallEscalationRotation builds a usable, empty ledger with the given
// bounds.
func NewOncallEscalationRotation(cfg Config) *OncallEscalationRotation {
	return &OncallEscalationRotation{
		cfg:          cfg,
		responders:   make(map[string]*responderRow),
		incidents:    make(map[string]*incidentRow),
		stages:       make(map[uint64]*stageRow),
		levelIndex:   make(map[int]map[string]struct{}),
		pendingIndex: make(map[string]struct{}),
	}
}

func validConfig(cfg Config) bool {
	return cfg.MaxIncidents > 0 &&
		cfg.MaxRungs > 0 &&
		cfg.MaxRoster > 0 &&
		cfg.MaxStaged > 0 &&
		cfg.MaxScan > 0
}

func validSeverity(severity string) bool {
	switch severity {
	case "sev-1", "sev-2", "sev-3":
		return true
	default:
		return false
	}
}

func incidentViewLocked(row *incidentRow) IncidentView {
	return IncidentView{
		Incident:  row.incident,
		Severity:  row.severity,
		Level:     row.level,
		Responder: row.responder,
		Closed:    row.closed,
		Staged:    row.stage != 0,
		Revision:  row.revision,
	}
}

func stageViewLocked(row *stageRow) StageView {
	return StageView{
		Incident:  row.incident,
		Token:     row.token,
		Level:     row.level,
		Responder: row.responder,
		Roster:    row.roster,
		Revision:  row.revision,
	}
}

func (s *OncallEscalationRotation) addLevelIndexLocked(level int, incident string) {
	set := s.levelIndex[level]
	if set == nil {
		set = make(map[string]struct{})
		s.levelIndex[level] = set
	}
	set[incident] = struct{}{}
}

func (s *OncallEscalationRotation) removeLevelIndexLocked(level int, incident string) {
	set := s.levelIndex[level]
	if set == nil {
		return
	}
	delete(set, incident)
	if len(set) == 0 {
		delete(s.levelIndex, level)
	}
}

func (s *OncallEscalationRotation) rebuildPendingIndexLocked() {
	s.pendingIndex = make(map[string]struct{})
	for id, incident := range s.incidents {
		if !incident.closed && incident.stage == 0 && incident.level < s.cfg.MaxRungs {
			s.pendingIndex[id] = struct{}{}
		}
	}
}

func (s *OncallEscalationRotation) rebuildIndexesLocked() {
	s.levelIndex = make(map[int]map[string]struct{})
	s.pendingIndex = make(map[string]struct{})
	for id, incident := range s.incidents {
		if incident.closed {
			continue
		}
		s.addLevelIndexLocked(incident.level, id)
		if incident.stage == 0 && incident.level < s.cfg.MaxRungs {
			s.pendingIndex[id] = struct{}{}
		}
	}
}

// Config returns the bounds the ledger was built with.
func (s *OncallEscalationRotation) Config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the resources or maximum level already
// represented in the ledger. The roster generation is unchanged by a configure.
func (s *OncallEscalationRotation) Configure(cfg Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validConfig(cfg) {
		s.stats.Rejected++
		return ErrConfig
	}
	if cfg.MaxIncidents < len(s.incidents) ||
		cfg.MaxRoster < len(s.roster) ||
		cfg.MaxStaged < len(s.stages) {
		s.stats.Rejected++
		return ErrConfig
	}

	maxLevel := 0
	for _, incident := range s.incidents {
		if incident.level > maxLevel {
			maxLevel = incident.level
		}
	}
	if cfg.MaxRungs < maxLevel {
		s.stats.Rejected++
		return ErrConfig
	}

	s.cfg = cfg
	s.rebuildPendingIndexLocked()
	return nil
}

// Generation reports the current revision.
func (s *OncallEscalationRotation) Generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revision
}

// RotationPosition reports how many escalations have been committed.
func (s *OncallEscalationRotation) RotationPosition() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rotation
}

// RosterGeneration reports the current roster generation. It advances whenever
// a responder is added or removed.
func (s *OncallEscalationRotation) RosterGeneration() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rosterGeneration
}

// AddResponder appends one responder to the rotation roster. The identifier
// must be non-empty and unique and the roster quota must not be exhausted.
func (s *OncallEscalationRotation) AddResponder(responder string) (ResponderView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if responder == "" {
		s.stats.Rejected++
		return ResponderView{}, ErrArgument
	}
	if _, exists := s.responders[responder]; exists {
		s.stats.Rejected++
		return ResponderView{}, ErrDuplicateResponder
	}
	if len(s.roster) >= s.cfg.MaxRoster {
		s.stats.Rejected++
		return ResponderView{}, ErrRosterLimit
	}

	s.revision++
	s.rosterGeneration++
	row := &responderRow{
		responder: responder,
		order:     len(s.roster) + 1,
		revision:  s.revision,
	}
	s.responders[responder] = row
	s.roster = append(s.roster, row)
	s.stats.RosterAdds++

	return ResponderView{
		Responder: responder,
		Order:     len(s.roster),
		Revision:  s.revision,
	}, nil
}

// RemoveResponder removes one responder from the rotation roster and advances
// the roster generation, invalidating staged escalations.
func (s *OncallEscalationRotation) RemoveResponder(responder string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if responder == "" {
		s.stats.Rejected++
		return ErrArgument
	}
	row, exists := s.responders[responder]
	if !exists || row == nil {
		s.stats.Rejected++
		return ErrUnknownResponder
	}

	index := -1
	for i, candidate := range s.roster {
		if candidate == row || candidate.responder == responder {
			index = i
			break
		}
	}
	if index < 0 {
		s.stats.Rejected++
		return ErrUnknownResponder
	}

	copy(s.roster[index:], s.roster[index+1:])
	last := len(s.roster) - 1
	s.roster[last] = nil
	s.roster = s.roster[:last]
	delete(s.responders, responder)

	s.revision++
	s.rosterGeneration++
	s.stats.RosterRemoves++
	return nil
}

// Responders lists the roster in rotation order.
func (s *OncallEscalationRotation) Responders() []ResponderView {
	s.mu.Lock()
	defer s.mu.Unlock()

	views := make([]ResponderView, 0, len(s.roster))
	for index, row := range s.roster {
		views = append(views, ResponderView{
			Responder: row.responder,
			Order:     index + 1,
			Revision:  row.revision,
		})
	}
	return views
}

// ResponderCount reports how many responders are on the roster.
func (s *OncallEscalationRotation) ResponderCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.roster)
}

// OpenIncident opens one incident at the first escalation level. Severity must
// be one of sev-1, sev-2 or sev-3.
func (s *OncallEscalationRotation) OpenIncident(incident, severity string) (IncidentView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if incident == "" {
		s.stats.Rejected++
		return IncidentView{}, ErrArgument
	}
	if !validSeverity(severity) {
		s.stats.Rejected++
		return IncidentView{}, ErrArgument
	}
	if _, exists := s.incidents[incident]; exists {
		s.stats.Rejected++
		return IncidentView{}, ErrDuplicateIncident
	}
	if len(s.incidents) >= s.cfg.MaxIncidents {
		s.stats.Rejected++
		return IncidentView{}, ErrIncidentLimit
	}

	s.revision++
	row := &incidentRow{
		incident: incident,
		severity: severity,
		level:    1,
		revision: s.revision,
	}
	s.incidents[incident] = row
	s.addLevelIndexLocked(1, incident)
	if 1 < s.cfg.MaxRungs {
		s.pendingIndex[incident] = struct{}{}
	}
	s.stats.Opens++
	s.stats.Scanned = indexedScanned
	return incidentViewLocked(row), nil
}

// Incident reports one incident.
func (s *OncallEscalationRotation) Incident(incident string) (IncidentView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.incidents[incident]
	if !ok || row == nil {
		return IncidentView{}, false
	}
	return incidentViewLocked(row), true
}

// Incidents lists every incident in ascending identifier order.
func (s *OncallEscalationRotation) Incidents() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	names := make([]string, 0, len(s.incidents))
	for name := range s.incidents {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// nextResponderLocked returns the responder at the committed rotation
// position. A pristine ledger without any roster mutation preserves the
// quota-only call shape used by table-level tests; once a roster has been
// registered and emptied, staging is explicitly rejected.
func (s *OncallEscalationRotation) nextResponderLocked() (string, error) {
	if len(s.roster) == 0 {
		if s.rosterGeneration != 0 {
			return "", ErrNoResponder
		}
		return "", nil
	}
	index := int(s.rotation % uint64(len(s.roster)))
	return s.roster[index].responder, nil
}

// StageEscalation reserves the next escalation of one open incident. The
// incident must be open, below the top rung and the roster must not be empty
// after roster activity. Staging again replaces the outstanding token.
func (s *OncallEscalationRotation) StageEscalation(incident string) (StageView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if incident == "" {
		s.stats.Rejected++
		return StageView{}, ErrArgument
	}
	row, exists := s.incidents[incident]
	if !exists || row == nil {
		s.stats.Rejected++
		return StageView{}, ErrUnknownIncident
	}
	if row.closed {
		s.stats.Rejected++
		return StageView{}, ErrIncidentClosed
	}
	if row.level >= s.cfg.MaxRungs {
		s.stats.Rejected++
		return StageView{}, ErrRungLimit
	}

	previousToken := row.stage
	if previousToken == 0 && len(s.stages) >= s.cfg.MaxStaged {
		s.stats.Rejected++
		return StageView{}, ErrStageLimit
	}
	responder, err := s.nextResponderLocked()
	if err != nil {
		s.stats.Rejected++
		return StageView{}, err
	}

	if previousToken != 0 {
		delete(s.stages, previousToken)
	}

	s.revision++
	s.nextToken++
	token := s.nextToken
	stage := &stageRow{
		token:     token,
		incident:  incident,
		level:     row.level,
		responder: responder,
		roster:    s.rosterGeneration,
		revision:  s.revision,
	}
	s.stages[token] = stage
	row.stage = token
	row.revision = s.revision
	delete(s.pendingIndex, incident)

	s.stats.Stages++
	s.stats.Scanned = indexedScanned
	view := stageViewLocked(stage)
	s.lastStage = view
	return view, nil
}

// Stage reports the outstanding staged escalation of one incident.
func (s *OncallEscalationRotation) Stage(incident string) (StageView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	row, exists := s.incidents[incident]
	if !exists || row == nil || row.stage == 0 {
		return StageView{}, false
	}
	stage, exists := s.stages[row.stage]
	if !exists || stage == nil {
		return StageView{}, false
	}
	return stageViewLocked(stage), true
}

// StagedIncidents lists, in ascending order, the incidents with an outstanding
// staged escalation.
func (s *OncallEscalationRotation) StagedIncidents() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	names := make([]string, 0, len(s.incidents))
	for name, incident := range s.incidents {
		if incident.stage != 0 {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// CommitEscalation applies one staged escalation. The incident must still be
// open, the token must belong to it, the roster generation must be unchanged,
// and the incident level must still match the staged level. The commit moves
// the incident one rung up and advances the rotation position.
func (s *OncallEscalationRotation) CommitEscalation(incident string, token uint64) (EscalationReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if incident == "" {
		s.stats.Rejected++
		return EscalationReceipt{}, ErrArgument
	}
	row, exists := s.incidents[incident]
	if !exists || row == nil {
		s.stats.Rejected++
		return EscalationReceipt{}, ErrUnknownIncident
	}
	if row.closed {
		s.stats.Rejected++
		return EscalationReceipt{}, ErrIncidentClosed
	}

	stage, exists := s.stages[token]
	if !exists || stage == nil || stage.incident != incident {
		s.stats.Rejected++
		return EscalationReceipt{}, ErrUnknownStage
	}
	if row.level != stage.level || stage.roster != s.rosterGeneration {
		s.stats.Rejected++
		return EscalationReceipt{}, ErrStaleStage
	}
	if row.level >= s.cfg.MaxRungs {
		s.stats.Rejected++
		return EscalationReceipt{}, ErrRungLimit
	}

	newLevel := row.level + 1
	delete(s.stages, token)
	row.stage = 0
	s.removeLevelIndexLocked(row.level, incident)
	s.addLevelIndexLocked(newLevel, incident)
	if newLevel < s.cfg.MaxRungs {
		s.pendingIndex[incident] = struct{}{}
	} else {
		delete(s.pendingIndex, incident)
	}

	row.level = newLevel
	row.responder = stage.responder
	s.revision++
	row.revision = s.revision
	s.rotation++

	s.stats.Escalations++
	s.stats.Scanned = indexedScanned
	receipt := EscalationReceipt{
		Incident:  incident,
		Token:     token,
		Level:     newLevel,
		Responder: stage.responder,
		Rotation:  s.rotation,
		Scanned:   indexedScanned,
		Revision:  s.revision,
	}
	s.lastEscalation = receipt
	return receipt, nil
}

// Acknowledge records one responder as the current owner of an open incident.
func (s *OncallEscalationRotation) Acknowledge(incident, responder string) (AckReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if incident == "" || responder == "" {
		s.stats.Rejected++
		return AckReceipt{}, ErrArgument
	}
	row, exists := s.incidents[incident]
	if !exists || row == nil {
		s.stats.Rejected++
		return AckReceipt{}, ErrUnknownIncident
	}
	if row.closed {
		s.stats.Rejected++
		return AckReceipt{}, ErrIncidentClosed
	}
	if _, exists := s.responders[responder]; !exists {
		s.stats.Rejected++
		return AckReceipt{}, ErrUnknownResponder
	}

	s.revision++
	row.responder = responder
	row.revision = s.revision
	s.stats.Acks++
	return AckReceipt{
		Incident:  incident,
		Responder: responder,
		Level:     row.level,
		Revision:  s.revision,
	}, nil
}

// CloseIncident closes one incident and releases its outstanding staged
// escalation.
func (s *OncallEscalationRotation) CloseIncident(incident, outcome string) (CloseReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if incident == "" {
		s.stats.Rejected++
		return CloseReport{}, ErrArgument
	}
	row, exists := s.incidents[incident]
	if !exists || row == nil {
		s.stats.Rejected++
		return CloseReport{}, ErrUnknownIncident
	}
	if row.closed {
		s.stats.Rejected++
		return CloseReport{}, ErrAlreadyClosed
	}

	released := 0
	if row.stage != 0 {
		token := row.stage
		if stage, exists := s.stages[token]; exists && stage != nil && stage.incident == incident {
			delete(s.stages, token)
			released++
		}
		row.stage = 0
	}
	delete(s.pendingIndex, incident)
	s.removeLevelIndexLocked(row.level, incident)

	row.closed = true
	s.revision++
	row.revision = s.revision
	s.stats.Closes++
	s.stats.Scanned = indexedScanned

	report := CloseReport{
		Incident: incident,
		Outcome:  outcome,
		Level:    row.level,
		Released: released,
		Scanned:  indexedScanned,
		Revision: s.revision,
	}
	s.lastClose = report
	return report, nil
}

// PendingEscalations lists, in ascending order, the open incidents below the
// top rung without an outstanding staged escalation.
func (s *OncallEscalationRotation) PendingEscalations() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	names := make([]string, 0, len(s.pendingIndex))
	for name := range s.pendingIndex {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// IncidentsAtLevel lists, in ascending order, the open incidents sitting on
// one escalation level.
func (s *OncallEscalationRotation) IncidentsAtLevel(level int) []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	set := s.levelIndex[level]
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

type snapshotEncoder struct {
	data []byte
}

func (e *snapshotEncoder) uvarint(value uint64) {
	var buffer [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(buffer[:], value)
	e.data = append(e.data, buffer[:n]...)
}

func (e *snapshotEncoder) string(value string) {
	e.uvarint(uint64(len(value)))
	e.data = append(e.data, value...)
}

func (e *snapshotEncoder) boolean(value bool) {
	if value {
		e.data = append(e.data, 1)
	} else {
		e.data = append(e.data, 0)
	}
}

func writeStatsSnapshot(e *snapshotEncoder, stats Stats) {
	e.uvarint(uint64(stats.Opens))
	e.uvarint(uint64(stats.Stages))
	e.uvarint(uint64(stats.Escalations))
	e.uvarint(uint64(stats.Acks))
	e.uvarint(uint64(stats.Closes))
	e.uvarint(uint64(stats.RosterAdds))
	e.uvarint(uint64(stats.RosterRemoves))
	e.uvarint(uint64(stats.Rejected))
	e.uvarint(uint64(stats.Restores))
	e.uvarint(uint64(stats.Incidents))
	e.uvarint(uint64(stats.Open))
	e.uvarint(uint64(stats.Responders))
	e.uvarint(stats.Rotation)
	e.uvarint(uint64(stats.Scanned))
	e.uvarint(stats.Revision)
}

func writeStageViewSnapshot(e *snapshotEncoder, view StageView) {
	e.string(view.Incident)
	e.uvarint(view.Token)
	e.uvarint(uint64(view.Level))
	e.string(view.Responder)
	e.uvarint(view.Roster)
	e.uvarint(view.Revision)
}

func writeEscalationReceiptSnapshot(e *snapshotEncoder, receipt EscalationReceipt) {
	e.string(receipt.Incident)
	e.uvarint(receipt.Token)
	e.uvarint(uint64(receipt.Level))
	e.string(receipt.Responder)
	e.uvarint(receipt.Rotation)
	e.uvarint(uint64(receipt.Scanned))
	e.uvarint(receipt.Revision)
}

func writeCloseReportSnapshot(e *snapshotEncoder, report CloseReport) {
	e.string(report.Incident)
	e.string(report.Outcome)
	e.uvarint(uint64(report.Level))
	e.uvarint(uint64(report.Released))
	e.uvarint(uint64(report.Scanned))
	e.uvarint(report.Revision)
}

// Snapshot exports the ledger as an opaque checksummed binary payload.
func (s *OncallEscalationRotation) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	e := &snapshotEncoder{data: make([]byte, 0, 4096)}
	e.data = append(e.data, snapshotMagic...)
	e.uvarint(snapshotVersion)
	e.uvarint(uint64(s.cfg.MaxIncidents))
	e.uvarint(uint64(s.cfg.MaxRungs))
	e.uvarint(uint64(s.cfg.MaxRoster))
	e.uvarint(uint64(s.cfg.MaxStaged))
	e.uvarint(uint64(s.cfg.MaxScan))
	e.uvarint(s.revision)
	e.uvarint(s.rotation)
	e.uvarint(s.rosterGeneration)
	e.uvarint(s.nextToken)
	writeStatsSnapshot(e, s.stats)

	e.uvarint(uint64(len(s.roster)))
	for _, row := range s.roster {
		e.string(row.responder)
		e.uvarint(uint64(row.order))
		e.uvarint(row.revision)
	}

	incidentNames := make([]string, 0, len(s.incidents))
	for name := range s.incidents {
		incidentNames = append(incidentNames, name)
	}
	sort.Strings(incidentNames)
	e.uvarint(uint64(len(incidentNames)))
	for _, name := range incidentNames {
		row := s.incidents[name]
		e.string(row.incident)
		e.string(row.severity)
		e.uvarint(uint64(row.level))
		e.string(row.responder)
		e.boolean(row.closed)
		e.uvarint(row.stage)
		e.uvarint(row.revision)
	}

	tokenIDs := make([]uint64, 0, len(s.stages))
	for token := range s.stages {
		tokenIDs = append(tokenIDs, token)
	}
	sort.Slice(tokenIDs, func(i, j int) bool { return tokenIDs[i] < tokenIDs[j] })
	e.uvarint(uint64(len(tokenIDs)))
	for _, token := range tokenIDs {
		row := s.stages[token]
		e.uvarint(row.token)
		e.string(row.incident)
		e.uvarint(uint64(row.level))
		e.string(row.responder)
		e.uvarint(row.roster)
		e.uvarint(row.revision)
	}

	writeStageViewSnapshot(e, s.lastStage)
	writeEscalationReceiptSnapshot(e, s.lastEscalation)
	writeCloseReportSnapshot(e, s.lastClose)

	checksum := crc32.ChecksumIEEE(e.data)
	payload := append([]byte(nil), e.data...)
	payload = append(payload, 0, 0, 0, 0)
	binary.BigEndian.PutUint32(payload[len(e.data):], checksum)
	return payload, nil
}

type snapshotDecoder struct {
	data []byte
	pos  int
}

func (d *snapshotDecoder) byteValue() (byte, error) {
	if d.pos >= len(d.data) {
		return 0, ErrSnapshot
	}
	value := d.data[d.pos]
	d.pos++
	return value, nil
}

func (d *snapshotDecoder) uvarint() (uint64, error) {
	if d.pos >= len(d.data) {
		return 0, ErrSnapshot
	}
	value, n := binary.Uvarint(d.data[d.pos:])
	if n <= 0 {
		return 0, ErrSnapshot
	}
	d.pos += n
	return value, nil
}

func (d *snapshotDecoder) stringValue() (string, error) {
	length, err := d.uvarint()
	if err != nil {
		return "", err
	}
	if length > uint64(len(d.data)-d.pos) {
		return "", ErrSnapshot
	}
	value := string(d.data[d.pos : d.pos+int(length)])
	d.pos += int(length)
	return value, nil
}

func (d *snapshotDecoder) booleanValue() (bool, error) {
	value, err := d.byteValue()
	if err != nil {
		return false, err
	}
	if value > 1 {
		return false, ErrSnapshot
	}
	return value == 1, nil
}

func decodeStageViewSnapshot(d *snapshotDecoder) (StageView, error) {
	view := StageView{}
	var err error
	if view.Incident, err = d.stringValue(); err != nil {
		return view, err
	}
	if view.Token, err = d.uvarint(); err != nil {
		return view, err
	}
	level, err := d.uvarint()
	if err != nil {
		return view, err
	}
	view.Level = int(level)
	if view.Responder, err = d.stringValue(); err != nil {
		return view, err
	}
	if view.Roster, err = d.uvarint(); err != nil {
		return view, err
	}
	if view.Revision, err = d.uvarint(); err != nil {
		return view, err
	}
	return view, nil
}

func decodeEscalationReceiptSnapshot(d *snapshotDecoder) (EscalationReceipt, error) {
	receipt := EscalationReceipt{}
	var err error
	if receipt.Incident, err = d.stringValue(); err != nil {
		return receipt, err
	}
	if receipt.Token, err = d.uvarint(); err != nil {
		return receipt, err
	}
	level, err := d.uvarint()
	if err != nil {
		return receipt, err
	}
	receipt.Level = int(level)
	if receipt.Responder, err = d.stringValue(); err != nil {
		return receipt, err
	}
	if receipt.Rotation, err = d.uvarint(); err != nil {
		return receipt, err
	}
	scanned, err := d.uvarint()
	if err != nil {
		return receipt, err
	}
	receipt.Scanned = int(scanned)
	if receipt.Revision, err = d.uvarint(); err != nil {
		return receipt, err
	}
	return receipt, nil
}

func decodeCloseReportSnapshot(d *snapshotDecoder) (CloseReport, error) {
	report := CloseReport{}
	var err error
	if report.Incident, err = d.stringValue(); err != nil {
		return report, err
	}
	if report.Outcome, err = d.stringValue(); err != nil {
		return report, err
	}
	level, err := d.uvarint()
	if err != nil {
		return report, err
	}
	report.Level = int(level)
	released, err := d.uvarint()
	if err != nil {
		return report, err
	}
	report.Released = int(released)
	scanned, err := d.uvarint()
	if err != nil {
		return report, err
	}
	report.Scanned = int(scanned)
	if report.Revision, err = d.uvarint(); err != nil {
		return report, err
	}
	return report, nil
}

func decodeSnapshot(data []byte) (*OncallEscalationRotation, error) {
	if len(data) < len(snapshotMagic)+4+1 {
		return nil, ErrSnapshot
	}
	if string(data[:len(snapshotMagic)]) != snapshotMagic {
		return nil, ErrSnapshot
	}
	checksumOffset := len(data) - 4
	body := data[:checksumOffset]
	storedChecksum := binary.BigEndian.Uint32(data[checksumOffset:])
	if crc32.ChecksumIEEE(body) != storedChecksum {
		return nil, ErrSnapshot
	}

	d := &snapshotDecoder{data: body, pos: len(snapshotMagic)}
	version, err := d.uvarint()
	if err != nil || version != snapshotVersion {
		return nil, ErrSnapshot
	}

	readInt := func() (int, error) {
		value, err := d.uvarint()
		if err != nil {
			return 0, err
		}
		if value > uint64(maxInt) {
			return 0, ErrSnapshot
		}
		return int(value), nil
	}
	readCounter := func() (int64, error) {
		value, err := d.uvarint()
		return int64(value), err
	}

	cfg := Config{}
	if cfg.MaxIncidents, err = readInt(); err != nil {
		return nil, ErrSnapshot
	}
	if cfg.MaxRungs, err = readInt(); err != nil {
		return nil, ErrSnapshot
	}
	if cfg.MaxRoster, err = readInt(); err != nil {
		return nil, ErrSnapshot
	}
	if cfg.MaxStaged, err = readInt(); err != nil {
		return nil, ErrSnapshot
	}
	if cfg.MaxScan, err = readInt(); err != nil {
		return nil, ErrSnapshot
	}
	if !validConfig(cfg) {
		return nil, ErrSnapshot
	}

	candidate := NewOncallEscalationRotation(cfg)
	if candidate.revision, err = d.uvarint(); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.rotation, err = d.uvarint(); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.rosterGeneration, err = d.uvarint(); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.nextToken, err = d.uvarint(); err != nil {
		return nil, ErrSnapshot
	}

	if candidate.stats.Opens, err = readCounter(); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.stats.Stages, err = readCounter(); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.stats.Escalations, err = readCounter(); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.stats.Acks, err = readCounter(); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.stats.Closes, err = readCounter(); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.stats.RosterAdds, err = readCounter(); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.stats.RosterRemoves, err = readCounter(); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.stats.Rejected, err = readCounter(); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.stats.Restores, err = readCounter(); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.stats.Incidents, err = readInt(); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.stats.Open, err = readInt(); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.stats.Responders, err = readInt(); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.stats.Rotation, err = d.uvarint(); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.stats.Scanned, err = readInt(); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.stats.Revision, err = d.uvarint(); err != nil {
		return nil, ErrSnapshot
	}

	rosterCount, err := d.uvarint()
	if err != nil {
		return nil, ErrSnapshot
	}
	for i := uint64(0); i < rosterCount; i++ {
		responder, err := d.stringValue()
		if err != nil || responder == "" {
			return nil, ErrSnapshot
		}
		order, err := d.uvarint()
		if err != nil {
			return nil, ErrSnapshot
		}
		revision, err := d.uvarint()
		if err != nil {
			return nil, ErrSnapshot
		}
		if _, exists := candidate.responders[responder]; exists {
			return nil, ErrSnapshot
		}
		row := &responderRow{responder: responder, order: int(order), revision: revision}
		candidate.responders[responder] = row
		candidate.roster = append(candidate.roster, row)
	}

	incidentCount, err := d.uvarint()
	if err != nil {
		return nil, ErrSnapshot
	}
	for i := uint64(0); i < incidentCount; i++ {
		row := &incidentRow{}
		if row.incident, err = d.stringValue(); err != nil || row.incident == "" {
			return nil, ErrSnapshot
		}
		if row.severity, err = d.stringValue(); err != nil {
			return nil, ErrSnapshot
		}
		level, err := d.uvarint()
		if err != nil {
			return nil, ErrSnapshot
		}
		row.level = int(level)
		if row.responder, err = d.stringValue(); err != nil {
			return nil, ErrSnapshot
		}
		if row.closed, err = d.booleanValue(); err != nil {
			return nil, ErrSnapshot
		}
		if row.stage, err = d.uvarint(); err != nil {
			return nil, ErrSnapshot
		}
		if row.revision, err = d.uvarint(); err != nil {
			return nil, ErrSnapshot
		}
		if _, exists := candidate.incidents[row.incident]; exists {
			return nil, ErrSnapshot
		}
		candidate.incidents[row.incident] = row
	}

	stageCount, err := d.uvarint()
	if err != nil {
		return nil, ErrSnapshot
	}
	for i := uint64(0); i < stageCount; i++ {
		row := &stageRow{}
		if row.token, err = d.uvarint(); err != nil {
			return nil, ErrSnapshot
		}
		if row.incident, err = d.stringValue(); err != nil || row.incident == "" {
			return nil, ErrSnapshot
		}
		level, err := d.uvarint()
		if err != nil {
			return nil, ErrSnapshot
		}
		row.level = int(level)
		if row.responder, err = d.stringValue(); err != nil {
			return nil, ErrSnapshot
		}
		if row.roster, err = d.uvarint(); err != nil {
			return nil, ErrSnapshot
		}
		if row.revision, err = d.uvarint(); err != nil {
			return nil, ErrSnapshot
		}
		if _, exists := candidate.stages[row.token]; exists || row.token == 0 {
			return nil, ErrSnapshot
		}
		candidate.stages[row.token] = row
	}

	if candidate.lastStage, err = decodeStageViewSnapshot(d); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.lastEscalation, err = decodeEscalationReceiptSnapshot(d); err != nil {
		return nil, ErrSnapshot
	}
	if candidate.lastClose, err = decodeCloseReportSnapshot(d); err != nil {
		return nil, ErrSnapshot
	}
	if d.pos != len(d.data) {
		return nil, ErrSnapshot
	}

	candidate.rebuildIndexesLocked()
	if err := candidate.validateStateLocked(); err != nil {
		return nil, ErrSnapshot
	}
	return candidate, nil
}

const maxInt = int(^uint(0) >> 1)

// Restore replaces the whole ledger with one exported earlier. The bounds,
// incidents, roster, rotation position, roster generation, staged tokens and
// counters of the snapshot are restored together; a malformed payload is
// rejected atomically.
func (s *OncallEscalationRotation) Restore(data []byte) error {
	candidate, err := decodeSnapshot(data)
	if err != nil {
		s.mu.Lock()
		s.stats.Rejected++
		s.mu.Unlock()
		return ErrSnapshot
	}
	if err := candidate.validateStateLocked(); err != nil {
		s.mu.Lock()
		s.stats.Rejected++
		s.mu.Unlock()
		return ErrSnapshot
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = candidate.cfg
	s.revision = candidate.revision
	s.rotation = candidate.rotation
	s.rosterGeneration = candidate.rosterGeneration
	s.nextToken = candidate.nextToken
	s.responders = candidate.responders
	s.roster = candidate.roster
	s.incidents = candidate.incidents
	s.stages = candidate.stages
	s.levelIndex = candidate.levelIndex
	s.pendingIndex = candidate.pendingIndex
	s.stats = candidate.stats
	s.lastStage = candidate.lastStage
	s.lastEscalation = candidate.lastEscalation
	s.lastClose = candidate.lastClose
	s.stats.Restores++
	s.stats.Revision = s.revision
	return nil
}

// Validate checks the internal consistency of the ledger.
func (s *OncallEscalationRotation) Validate() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.validateStateLocked()
}

func (s *OncallEscalationRotation) validateStateLocked() error {
	if !validConfig(s.cfg) {
		return ErrInvariant
	}
	if len(s.incidents) > s.cfg.MaxIncidents ||
		len(s.responders) > s.cfg.MaxRoster ||
		len(s.stages) > s.cfg.MaxStaged {
		return ErrInvariant
	}
	if len(s.responders) != len(s.roster) {
		return ErrInvariant
	}

	rosterNames := make(map[string]struct{}, len(s.roster))
	for _, row := range s.roster {
		if row == nil || row.responder == "" {
			return ErrInvariant
		}
		if _, duplicate := rosterNames[row.responder]; duplicate {
			return ErrInvariant
		}
		rosterNames[row.responder] = struct{}{}
		if s.responders[row.responder] != row {
			return ErrInvariant
		}
	}
	if len(s.responders) != len(rosterNames) {
		return ErrInvariant
	}

	for id, incident := range s.incidents {
		if incident == nil || incident.incident != id || id == "" || !validSeverity(incident.severity) {
			return ErrInvariant
		}
		if incident.level < 1 || incident.level > s.cfg.MaxRungs {
			return ErrInvariant
		}
		if incident.closed && incident.stage != 0 {
			return ErrInvariant
		}
		if incident.stage != 0 {
			stage, exists := s.stages[incident.stage]
			if !exists || stage == nil || stage.token != incident.stage ||
				stage.incident != id || stage.level != incident.level ||
				stage.roster > s.rosterGeneration {
				return ErrInvariant
			}
			if !s.stageResponderConsistentLocked(stage) {
				return ErrInvariant
			}
		}
	}

	for token, stage := range s.stages {
		if stage == nil || stage.token != token || token == 0 || stage.incident == "" {
			return ErrInvariant
		}
		incident, exists := s.incidents[stage.incident]
		if !exists || incident == nil || incident.closed || incident.stage != token {
			return ErrInvariant
		}
		if stage.level != incident.level || stage.roster > s.rosterGeneration {
			return ErrInvariant
		}
	}

	return nil
}

func (s *OncallEscalationRotation) stageResponderConsistentLocked(stage *stageRow) bool {
	if stage.roster != s.rosterGeneration {
		return true
	}
	if stage.responder == "" {
		return len(s.roster) == 0 && s.rosterGeneration == 0
	}
	_, exists := s.responders[stage.responder]
	return exists
}

// Summary reports the shape of the ledger.
func (s *OncallEscalationRotation) Summary() Summary {
	s.mu.Lock()
	defer s.mu.Unlock()

	open := 0
	for _, incident := range s.incidents {
		if !incident.closed {
			open++
		}
	}
	return Summary{
		Incidents:  len(s.incidents),
		Open:       open,
		Closed:     len(s.incidents) - open,
		Staged:     len(s.stages),
		Responders: len(s.roster),
		Rotation:   s.rotation,
		Revision:   s.revision,
	}
}

// Stats reports the counters of the ledger.
func (s *OncallEscalationRotation) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()

	open := 0
	for _, incident := range s.incidents {
		if !incident.closed {
			open++
		}
	}
	s.stats.Incidents = len(s.incidents)
	s.stats.Open = open
	s.stats.Responders = len(s.roster)
	s.stats.Rotation = s.rotation
	s.stats.Revision = s.revision
	return s.stats
}

// LastStage reports the most recent accepted staging.
func (s *OncallEscalationRotation) LastStage() StageView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastStage
}

// LastEscalation reports the most recent accepted escalation.
func (s *OncallEscalationRotation) LastEscalation() EscalationReceipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastEscalation
}

// LastClose reports the most recent accepted close.
func (s *OncallEscalationRotation) LastClose() CloseReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastClose
}
