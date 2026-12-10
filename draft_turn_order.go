package task

import (
	"errors"
	"sync"
)

// ErrNotImplemented marks every operation whose behaviour still has to be
// supplied.
var ErrNotImplemented = errors.New("not implemented")

// StepKind distinguishes the two kinds of draft submissions.
type StepKind string

// The kinds a draft step may have.
const (
	KindBan  StepKind = "ban"
	KindPick StepKind = "pick"
)

// Errors reported by the draft turn ledger.
var (
	ErrConfig          = errors.New("invalid draft config")
	ErrArgument        = errors.New("invalid draft argument")
	ErrUnknownTeam     = errors.New("unknown team")
	ErrDuplicateTeam   = errors.New("team already registered")
	ErrTeamLimit       = errors.New("team table full")
	ErrUnknownHero     = errors.New("unknown hero")
	ErrDuplicateHero   = errors.New("hero already registered")
	ErrHeroLimit       = errors.New("hero table full")
	ErrDuplicateStep   = errors.New("draft step already declared")
	ErrStepLimit       = errors.New("draft step table full")
	ErrUnknownDraft    = errors.New("unknown draft")
	ErrDuplicateDraft  = errors.New("draft already started")
	ErrDraftLimit      = errors.New("draft table full")
	ErrNoSteps         = errors.New("no draft steps are declared")
	ErrDraftComplete   = errors.New("draft has already finished")
	ErrRoundComplete   = errors.New("round is already complete")
	ErrRoundIncomplete = errors.New("round is not complete yet")
	ErrWrongKind       = errors.New("submission kind does not match the current step")
	ErrWrongTeam       = errors.New("submission team is not on the clock")
	ErrHeroTaken       = errors.New("hero has already been banned or picked")
	ErrStaleGeneration = errors.New("round generation does not match")
	ErrSnapshot        = errors.New("malformed draft snapshot")
	ErrInvariant       = errors.New("draft ledger invariant violated")
)

// Config bounds one draft turn ledger.
type Config struct {
	MaxTeams  int // teams the ledger may register
	MaxHeroes int // heroes the ledger may register
	MaxSteps  int // steps one round may declare
	MaxDrafts int // drafts the ledger may run
	MaxRounds int // rounds one draft may run
	MaxScan   int // entries one submission may inspect
}

// TeamView reports one registered team.
type TeamView struct {
	Team     string
	Bans     int
	Picks    int
	Revision uint64
}

// HeroView reports one registered hero and how often it was taken.
type HeroView struct {
	Hero     string
	Bans     int
	Picks    int
	Revision uint64
}

// StepView reports one declared draft step.
type StepView struct {
	Position int
	Kind     StepKind
	Team     string
	Revision uint64
}

// DraftView reports one running or finished draft.
type DraftView struct {
	Match      string
	Round      int
	Step       int
	Steps      int
	Generation uint64
	Active     bool
	Revision   uint64
}

// TurnView reports the slot currently on the clock.
type TurnView struct {
	Match      string
	Round      int
	Step       int
	Kind       StepKind
	Team       string
	Generation uint64
	Revision   uint64
}

// SubmitReceipt is the outcome of one accepted ban or pick.
type SubmitReceipt struct {
	Match      string
	Round      int
	Step       int
	Kind       StepKind
	Team       string
	Hero       string
	Generation uint64
	Taken      int
	Scanned    int
	Revision   uint64
}

// RoundReport describes one accepted round advance.
type RoundReport struct {
	Match      string
	Round      int
	Previous   int
	Generation uint64
	Steps      int
	Taken      int
	Scanned    int
	Revision   uint64
}

// Summary reports the shape of the ledger.
type Summary struct {
	Teams    int
	Heroes   int
	Steps    int
	Drafts   int
	Active   int
	Complete int
	Bans     int
	Picks    int
	Revision uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Teams      int64
	Heroes     int64
	Steps      int64
	Drafts     int64
	Bans       int64
	Picks      int64
	Advances   int64
	Rejected   int64
	Restores   int64
	TeamCount  int
	HeroCount  int
	StepCount  int
	DraftCount int
	BansTaken  int
	PicksTaken int
	Scanned    int
	Revision   uint64
}

// teamRow is one registered team.
type teamRow struct {
	team     string
	bans     int
	picks    int
	revision uint64
}

// heroRow is one registered hero and its lifetime counters.
type heroRow struct {
	hero     string
	bans     int
	picks    int
	revision uint64
}

// stepRow is one declared step of the round template.
type stepRow struct {
	position int
	kind     StepKind
	team     string
	revision uint64
}

// takenRow is one hero taken inside a draft.
type takenRow struct {
	hero     string
	team     string
	kind     StepKind
	round    int
	revision uint64
}

// draftRow is one running or finished draft.
type draftRow struct {
	match      string
	round      int
	step       int
	generation uint64
	active     bool
	taken      map[string]*takenRow
	revision   uint64
}

// DraftTurnOrder arbitrates the team table, the hero table and the running
// drafts. Teams and heroes are shared registries; every draft repeats the same
// declared step template, keeps its own taken-hero ledger and advances a round
// generation when a round starts. The three parts share one team cap, one hero
// cap, one step cap, one draft cap, one round cap and one revision. Every
// accepted write advances the revision by one and stamps the affected rows;
// read-only queries do not.
type DraftTurnOrder struct {
	cfg Config

	mu         sync.Mutex
	revision   uint64
	teams      map[string]*teamRow
	heroes     map[string]*heroRow
	steps      []*stepRow
	drafts     map[string]*draftRow
	lastStart  DraftView
	lastSubmit SubmitReceipt
	lastRound  RoundReport
	stats      Stats
}

// NewDraftTurnOrder builds a usable, empty ledger with the given bounds. The
// ledger starts at revision zero with no teams, no heroes, no steps and no
// drafts.
func NewDraftTurnOrder(cfg Config) *DraftTurnOrder {
	return &DraftTurnOrder{
		cfg:    cfg,
		teams:  make(map[string]*teamRow),
		heroes: make(map[string]*heroRow),
		drafts: make(map[string]*draftRow),
	}
}

// Config returns the bounds the ledger was built with.
func (d *DraftTurnOrder) Config() Config {
	return d.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and the team, hero and step caps may not fall below what is already
// registered or declared. An accepted configure leaves the revision untouched.
func (d *DraftTurnOrder) Configure(cfg Config) error {
	return ErrNotImplemented
}

// Generation reports the current revision.
func (d *DraftTurnOrder) Generation() uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return 0
}

// RegisterTeam registers one team.
func (d *DraftTurnOrder) RegisterTeam(team string) (TeamView, error) {
	return TeamView{}, ErrNotImplemented
}

// Team reports one registered team.
func (d *DraftTurnOrder) Team(team string) (TeamView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return TeamView{}, false
}

// Teams lists the registered teams in ascending identifier order.
func (d *DraftTurnOrder) Teams() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return nil
}

// TeamCount reports how many teams are registered.
func (d *DraftTurnOrder) TeamCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return 0
}

// RegisterHero registers one hero.
func (d *DraftTurnOrder) RegisterHero(hero string) (HeroView, error) {
	return HeroView{}, ErrNotImplemented
}

// Hero reports one registered hero.
func (d *DraftTurnOrder) Hero(hero string) (HeroView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return HeroView{}, false
}

// Heroes lists the registered heroes in ascending identifier order.
func (d *DraftTurnOrder) Heroes() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return nil
}

// HeroCount reports how many heroes are registered.
func (d *DraftTurnOrder) HeroCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return 0
}

// DeclareStep appends one step to the round template. Steps repeat every round
// in declaration order; the team must already be registered and the table must
// have room.
func (d *DraftTurnOrder) DeclareStep(kind StepKind, team string) error {
	return ErrNotImplemented
}

// Steps lists the declared steps in round order.
func (d *DraftTurnOrder) Steps() []StepView {
	d.mu.Lock()
	defer d.mu.Unlock()
	return nil
}

// StepCount reports how many steps one round holds.
func (d *DraftTurnOrder) StepCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return 0
}

// StartDraft opens one draft. The identifier must be new, the step template
// must be declared and the draft table must have room. A fresh draft starts at
// round one with generation one.
func (d *DraftTurnOrder) StartDraft(match string) (DraftView, error) {
	return DraftView{}, ErrNotImplemented
}

// Draft reports one draft.
func (d *DraftTurnOrder) Draft(match string) (DraftView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return DraftView{}, false
}

// Drafts lists the drafts in ascending identifier order.
func (d *DraftTurnOrder) Drafts() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return nil
}

// DraftCount reports how many drafts exist.
func (d *DraftTurnOrder) DraftCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return 0
}

// CurrentTurn reports the slot on the clock. A draft whose round is complete
// has no turn until the next round starts.
func (d *DraftTurnOrder) CurrentTurn(match string) (TurnView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return TurnView{}, false
}

// AdvanceRound moves one draft to the next round. The current round must be
// complete, the supplied generation must equal the round generation, and the
// new round resets the step cursor and starts a fresh round generation.
func (d *DraftTurnOrder) AdvanceRound(match string, generation uint64) (RoundReport, error) {
	return RoundReport{}, ErrNotImplemented
}

// Pick submits one pick for the slot on the clock. The team and the generation
// must match the running round, the hero must be registered and not yet taken.
func (d *DraftTurnOrder) Pick(match string, team string, hero string, generation uint64) (SubmitReceipt, error) {
	return SubmitReceipt{}, ErrNotImplemented
}

// Ban submits one ban for the slot on the clock. The team and the generation
// must match the running round, the hero must be registered and not yet taken.
func (d *DraftTurnOrder) Ban(match string, team string, hero string, generation uint64) (SubmitReceipt, error) {
	return SubmitReceipt{}, ErrNotImplemented
}

// Available lists the heroes one team may still take in one draft, in ascending
// identifier order. The answer reflects every ban and pick accepted so far.
func (d *DraftTurnOrder) Available(match string, team string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return nil
}

// Picked lists the heroes one team has picked in one draft.
func (d *DraftTurnOrder) Picked(match string, team string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return nil
}

// Banned lists the heroes banned in one draft.
func (d *DraftTurnOrder) Banned(match string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return nil
}

// Taken lists every hero banned or picked in one draft.
func (d *DraftTurnOrder) Taken(match string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return nil
}

// Summary reports the shape of the ledger.
func (d *DraftTurnOrder) Summary() Summary {
	d.mu.Lock()
	defer d.mu.Unlock()
	return Summary{}
}

// Stats reports the counters of the ledger.
func (d *DraftTurnOrder) Stats() Stats {
	d.mu.Lock()
	defer d.mu.Unlock()
	return Stats{}
}

// LastStart reports the most recent started draft.
func (d *DraftTurnOrder) LastStart() DraftView {
	d.mu.Lock()
	defer d.mu.Unlock()
	return DraftView{}
}

// LastSubmit reports the most recent accepted ban or pick.
func (d *DraftTurnOrder) LastSubmit() SubmitReceipt {
	d.mu.Lock()
	defer d.mu.Unlock()
	return SubmitReceipt{}
}

// LastRound reports the most recent accepted round advance.
func (d *DraftTurnOrder) LastRound() RoundReport {
	d.mu.Lock()
	defer d.mu.Unlock()
	return RoundReport{}
}

// Validate checks the internal consistency of the ledger: steps must be
// positive and ordered, every draft must stay inside the step and round bounds,
// taken heroes must be registered and taken once, and the counters must agree
// with the tables.
func (d *DraftTurnOrder) Validate() error {
	return ErrNotImplemented
}

// Snapshot exports the team and hero tables, the step template, every draft and
// its taken-hero ledger as opaque bytes.
func (d *DraftTurnOrder) Snapshot() ([]byte, error) {
	return nil, ErrNotImplemented
}

// Restore replaces the whole ledger with one exported earlier. Bounds, teams,
// heroes, steps, drafts, round generations and taken heroes are restored
// together; a malformed payload is rejected atomically.
func (d *DraftTurnOrder) Restore(data []byte) error {
	return ErrNotImplemented
}
