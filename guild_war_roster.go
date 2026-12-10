package task

import (
	"container/heap"
	"errors"
	"sync"
)

// Errors reported by the guild war roster.
var (
	ErrRosterConfig    = errors.New("invalid roster config")
	ErrRosterArgument  = errors.New("invalid roster argument")
	ErrUnknownWar      = errors.New("unknown war")
	ErrDuplicateWar    = errors.New("war already declared")
	ErrWarLimit        = errors.New("war table full")
	ErrSeatLimit       = errors.New("seat count exceeds the configured limit")
	ErrMemberLimit     = errors.New("war member limit reached")
	ErrSeatFull        = errors.New("no free seat left")
	ErrPlayerSeated    = errors.New("player already occupies a seat")
	ErrPlayerAbsent    = errors.New("player occupies no seat")
	ErrSeatOccupied    = errors.New("seat already occupied")
	ErrRosterLocked    = errors.New("roster is locked")
	ErrWarClosed       = errors.New("war is closed")
	ErrRosterSnapshot  = errors.New("malformed roster snapshot")
	ErrRosterInvariant = errors.New("roster invariant violated")
)

// RosterConfig bounds one war roster instance.
type RosterConfig struct {
	MaxWars    int
	MaxMembers int
	MaxSeats   int
	MaxScan    int
}

// WarSpec defines one guild war.
type WarSpec struct {
	ID      string
	Seats   int32
	Members int32
}

// SeatView reports one occupied seat.
type SeatView struct {
	War      string
	Player   string
	Seat     int32
	Power    int32
	At       int64
	Revision uint64
}

// SwapReport describes one seat exchange.
type SwapReport struct {
	War         string
	LeftSeat    int32
	RightSeat   int32
	LeftPlayer  string
	RightPlayer string
	Revision    uint64
}

// WarReport reports the shape of one war roster.
type WarReport struct {
	War      string
	Members  int
	Seats    int32
	Free     int
	Locked   bool
	Closed   bool
	Revision uint64
}

// CompactionReport describes one compaction pass.
type CompactionReport struct {
	Revision uint64
	Before   int
	After    int
	Dropped  int
}

// RosterSummary reports the shape of the retained rosters.
type RosterSummary struct {
	Wars     int
	Members  int
	Seats    int
	Locked   int
	Revision uint64
}

// RosterStats counts the activity of one roster.
type RosterStats struct {
	Declared    int64
	Enlisted    int64
	Withdrawn   int64
	Swapped     int64
	Reserved    int64
	Released    int64
	Locked      int64
	Closed      int64
	Rejected    int64
	Members     int
	Seats       int
	Scanned     int
	Compacted   int64
	Compactions int64
	Restores    int64
}

// seatRow is one internal seat occupant.
type seatRow struct {
	war      string
	player   string
	seat     int32
	power    int32
	at       int64
	revision uint64
}

// rosterEvent is one internal material line.
type rosterEvent struct {
	revision uint64
	kind     string
	war      string
	player   string
	live     bool
}

// freeSeatHeap keeps the exact set of free seats ordered by seat number.
type freeSeatHeap struct {
	seats []int32
	pos   []int
}

func newFreeSeatHeap(seatCount int32) *freeSeatHeap {
	heapIndex := &freeSeatHeap{
		seats: make([]int32, 0, seatCount),
		pos:   make([]int, seatCount),
	}
	for index := range heapIndex.pos {
		heapIndex.pos[index] = -1
	}
	for seat := int32(0); seat < seatCount; seat++ {
		heapIndex.seats = append(heapIndex.seats, seat)
	}
	heap.Init(heapIndex)
	for index, seat := range heapIndex.seats {
		heapIndex.pos[seat] = index
	}
	return heapIndex
}

func (h *freeSeatHeap) Len() int { return len(h.seats) }

func (h *freeSeatHeap) Less(left, right int) bool { return h.seats[left] < h.seats[right] }

func (h *freeSeatHeap) Swap(left, right int) {
	h.seats[left], h.seats[right] = h.seats[right], h.seats[left]
	h.pos[h.seats[left]] = left
	h.pos[h.seats[right]] = right
}

func (h *freeSeatHeap) Push(value any) {
	seat := value.(int32)
	h.pos[seat] = len(h.seats)
	h.seats = append(h.seats, seat)
}

func (h *freeSeatHeap) Pop() any {
	last := len(h.seats) - 1
	seat := h.seats[last]
	h.seats = h.seats[:last]
	h.pos[seat] = -1
	return seat
}

func (h *freeSeatHeap) minimum() (int32, bool) {
	if len(h.seats) == 0 {
		return 0, false
	}
	return h.seats[0], true
}

func (h *freeSeatHeap) occupy(seat int32) {
	if seat < 0 || int(seat) >= len(h.pos) || h.pos[seat] < 0 {
		return
	}
	heap.Remove(h, h.pos[seat])
}

func (h *freeSeatHeap) release(seat int32) {
	if seat < 0 || int(seat) >= len(h.pos) || h.pos[seat] >= 0 {
		return
	}
	heap.Push(h, seat)
}

// warRecord is one internal war roster.
type warRecord struct {
	spec     WarSpec
	locked   bool
	closed   bool
	revision uint64
	seats    []*seatRow
	players  map[string]*seatRow
	free     *freeSeatHeap
}

// WarRoster arbitrates war rosters and their seat index.
type WarRoster struct {
	cfg RosterConfig

	mu         sync.Mutex
	generation uint64
	warOrder   []string
	wars       map[string]*warRecord
	events     []rosterEvent
	segments   int
	lastFold   CompactionReport
	stats      RosterStats
}

// NewWarRoster builds a usable, empty roster with the given bounds.
func NewWarRoster(cfg RosterConfig) *WarRoster {
	return &WarRoster{
		cfg:  cfg,
		wars: make(map[string]*warRecord),
	}
}

func validRosterConfig(cfg RosterConfig) bool {
	return cfg.MaxWars > 0 && cfg.MaxMembers > 0 && cfg.MaxSeats > 0 && cfg.MaxScan > 0
}

func seatViewLocked(war *warRecord, row *seatRow) SeatView {
	return SeatView{
		War:      war.spec.ID,
		Player:   row.player,
		Seat:     row.seat,
		Power:    row.power,
		At:       row.at,
		Revision: row.revision,
	}
}

func warReportLocked(war *warRecord) WarReport {
	return WarReport{
		War:      war.spec.ID,
		Members:  len(war.players),
		Seats:    war.spec.Seats,
		Free:     int(war.spec.Seats) - len(war.players),
		Locked:   war.locked,
		Closed:   war.closed,
		Revision: war.revision,
	}
}

func (r *WarRoster) rejectSeatLocked(err error) (SeatView, error) {
	r.stats.Rejected++
	return SeatView{}, err
}

func (r *WarRoster) rejectReportLocked(err error) (WarReport, error) {
	r.stats.Rejected++
	return WarReport{}, err
}

func (r *WarRoster) rejectSwapLocked(err error) (SwapReport, error) {
	r.stats.Rejected++
	return SwapReport{}, err
}

func (r *WarRoster) rejectErrorLocked(err error) error {
	r.stats.Rejected++
	return err
}

func (r *WarRoster) appendMaterialLocked(revision uint64, kind, war, player string, live bool) {
	r.events = append(r.events, rosterEvent{
		revision: revision,
		kind:     kind,
		war:      war,
		player:   player,
		live:     live,
	})
}

func (r *WarRoster) memberLimitLocked(war *warRecord) int {
	limit := int(war.spec.Members)
	if r.cfg.MaxMembers > 0 && r.cfg.MaxMembers < limit {
		limit = r.cfg.MaxMembers
	}
	return limit
}

// Config returns the bounds the roster was built with.
func (r *WarRoster) Config() RosterConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// Reconfigure replaces the bounds used by later operations.
func (r *WarRoster) Reconfigure(cfg RosterConfig) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !validRosterConfig(cfg) {
		return r.rejectErrorLocked(ErrRosterConfig)
	}
	r.cfg = cfg
	return nil
}

// DeclareWar creates one war roster with a fixed seat count.
func (r *WarRoster) DeclareWar(spec WarSpec) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !validRosterConfig(r.cfg) {
		return r.rejectErrorLocked(ErrRosterConfig)
	}
	if spec.ID == "" || spec.Seats <= 0 || spec.Members <= 0 {
		return r.rejectErrorLocked(ErrRosterArgument)
	}
	if spec.Members > spec.Seats {
		return r.rejectErrorLocked(ErrRosterArgument)
	}
	if int64(spec.Seats) > int64(r.cfg.MaxSeats) {
		return r.rejectErrorLocked(ErrSeatLimit)
	}
	if _, exists := r.wars[spec.ID]; exists {
		return r.rejectErrorLocked(ErrDuplicateWar)
	}
	if len(r.warOrder) >= r.cfg.MaxWars {
		return r.rejectErrorLocked(ErrWarLimit)
	}

	war := &warRecord{
		spec:    spec,
		seats:   make([]*seatRow, spec.Seats),
		players: make(map[string]*seatRow, spec.Members),
		free:    newFreeSeatHeap(spec.Seats),
	}
	r.wars[spec.ID] = war
	r.warOrder = append(r.warOrder, spec.ID)
	r.stats.Declared++
	return nil
}

// Wars lists the declared wars in declaration order.
func (r *WarRoster) Wars() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.warOrder...)
}

// WarState reports the shape of one war roster.
func (r *WarRoster) WarState(warID string) (WarReport, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	war, ok := r.wars[warID]
	if !ok {
		return WarReport{}, false
	}
	return warReportLocked(war), true
}

// Enlist places one player on the lowest free seat.
func (r *WarRoster) Enlist(warID, player string, power int32, at int64) (SeatView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	war, ok := r.wars[warID]
	if !ok {
		return r.rejectSeatLocked(ErrUnknownWar)
	}
	if player == "" || power <= 0 {
		return r.rejectSeatLocked(ErrRosterArgument)
	}
	if war.closed {
		return r.rejectSeatLocked(ErrWarClosed)
	}
	if war.locked {
		return r.rejectSeatLocked(ErrRosterLocked)
	}
	if _, exists := war.players[player]; exists {
		return r.rejectSeatLocked(ErrPlayerSeated)
	}

	seat, hasFree := war.free.minimum()
	r.stats.Scanned = 0
	if hasFree {
		// The maintained index gives the lowest candidate directly; the
		// candidate is the only seat examined by this selection.
		r.stats.Scanned = 1
	}
	if !hasFree {
		return r.rejectSeatLocked(ErrSeatFull)
	}
	if r.cfg.MaxScan <= 0 || r.stats.Scanned > r.cfg.MaxScan {
		return r.rejectSeatLocked(ErrRosterConfig)
	}
	if len(war.players) >= r.memberLimitLocked(war) {
		return r.rejectSeatLocked(ErrMemberLimit)
	}

	r.generation++
	revision := r.generation
	row := &seatRow{
		war:      warID,
		player:   player,
		seat:     seat,
		power:    power,
		at:       at,
		revision: revision,
	}
	war.seats[seat] = row
	war.players[player] = row
	war.free.occupy(seat)
	war.revision = revision
	r.stats.Enlisted++
	r.appendMaterialLocked(revision, "enlist", warID, player, true)
	return seatViewLocked(war, row), nil
}

// Withdraw removes one player and frees the seat.
func (r *WarRoster) Withdraw(warID, player string) (SeatView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	war, ok := r.wars[warID]
	if !ok {
		return r.rejectSeatLocked(ErrUnknownWar)
	}
	if war.closed {
		return r.rejectSeatLocked(ErrWarClosed)
	}
	if war.locked {
		return r.rejectSeatLocked(ErrRosterLocked)
	}
	row, ok := war.players[player]
	if !ok {
		return r.rejectSeatLocked(ErrPlayerAbsent)
	}

	seat := row.seat
	r.generation++
	revision := r.generation
	row.revision = revision
	delete(war.players, row.player)
	war.seats[seat] = nil
	war.free.release(seat)
	war.revision = revision
	r.stats.Withdrawn++
	r.appendMaterialLocked(revision, "withdraw", warID, row.player, false)
	return seatViewLocked(war, row), nil
}

// ReserveSeat places one player on a requested seat.
func (r *WarRoster) ReserveSeat(warID, player string, seat int32) (SeatView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	war, ok := r.wars[warID]
	if !ok {
		return r.rejectSeatLocked(ErrUnknownWar)
	}
	if player == "" || seat < 0 || int(seat) >= len(war.seats) {
		return r.rejectSeatLocked(ErrRosterArgument)
	}
	if war.closed {
		return r.rejectSeatLocked(ErrWarClosed)
	}
	if war.locked {
		return r.rejectSeatLocked(ErrRosterLocked)
	}
	if _, exists := war.players[player]; exists {
		return r.rejectSeatLocked(ErrPlayerSeated)
	}
	if war.seats[seat] != nil {
		return r.rejectSeatLocked(ErrSeatOccupied)
	}
	if len(war.players) >= r.memberLimitLocked(war) {
		return r.rejectSeatLocked(ErrMemberLimit)
	}

	r.generation++
	revision := r.generation
	row := &seatRow{
		war:      warID,
		player:   player,
		seat:     seat,
		revision: revision,
	}
	war.seats[seat] = row
	war.players[player] = row
	war.free.occupy(seat)
	war.revision = revision
	r.stats.Reserved++
	r.stats.Enlisted++
	r.appendMaterialLocked(revision, "reserve", warID, player, true)
	return seatViewLocked(war, row), nil
}

// ReleaseSeat frees one occupied seat.
func (r *WarRoster) ReleaseSeat(warID string, seat int32) (SeatView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	war, ok := r.wars[warID]
	if !ok {
		return r.rejectSeatLocked(ErrUnknownWar)
	}
	if seat < 0 || int(seat) >= len(war.seats) {
		return r.rejectSeatLocked(ErrRosterArgument)
	}
	if war.closed {
		return r.rejectSeatLocked(ErrWarClosed)
	}
	if war.locked {
		return r.rejectSeatLocked(ErrRosterLocked)
	}
	row := war.seats[seat]
	if row == nil {
		return r.rejectSeatLocked(ErrRosterArgument)
	}

	r.generation++
	revision := r.generation
	row.revision = revision
	delete(war.players, row.player)
	war.seats[seat] = nil
	war.free.release(seat)
	war.revision = revision
	r.stats.Released++
	r.appendMaterialLocked(revision, "release", warID, row.player, false)
	return seatViewLocked(war, row), nil
}

// SwapSeats exchanges the occupants of two seats.
func (r *WarRoster) SwapSeats(warID string, leftSeat, rightSeat int32) (SwapReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	war, ok := r.wars[warID]
	if !ok {
		return r.rejectSwapLocked(ErrUnknownWar)
	}
	if leftSeat < 0 || rightSeat < 0 ||
		int(leftSeat) >= len(war.seats) || int(rightSeat) >= len(war.seats) {
		return r.rejectSwapLocked(ErrRosterArgument)
	}
	if leftSeat == rightSeat {
		return r.rejectSwapLocked(ErrRosterArgument)
	}
	if war.closed {
		return r.rejectSwapLocked(ErrWarClosed)
	}
	if war.locked {
		return r.rejectSwapLocked(ErrRosterLocked)
	}

	leftRow := war.seats[leftSeat]
	rightRow := war.seats[rightSeat]
	report := SwapReport{War: warID, LeftSeat: leftSeat, RightSeat: rightSeat}
	if leftRow != nil {
		report.LeftPlayer = leftRow.player
	}
	if rightRow != nil {
		report.RightPlayer = rightRow.player
	}

	r.generation++
	revision := r.generation
	report.Revision = revision

	switch {
	case leftRow != nil && rightRow != nil:
		war.seats[leftSeat] = rightRow
		war.seats[rightSeat] = leftRow
		leftRow.seat = rightSeat
		rightRow.seat = leftSeat
		leftRow.revision = revision
		rightRow.revision = revision
	case leftRow != nil:
		leftRow.seat = rightSeat
		leftRow.revision = revision
		war.seats[rightSeat] = leftRow
		war.seats[leftSeat] = nil
		war.free.occupy(rightSeat)
		war.free.release(leftSeat)
	case rightRow != nil:
		rightRow.seat = leftSeat
		rightRow.revision = revision
		war.seats[leftSeat] = rightRow
		war.seats[rightSeat] = nil
		war.free.occupy(leftSeat)
		war.free.release(rightSeat)
	}

	war.revision = revision
	r.stats.Swapped++
	materialPlayer := report.LeftPlayer
	if materialPlayer == "" {
		materialPlayer = report.RightPlayer
	}
	r.appendMaterialLocked(revision, "swap", warID, materialPlayer, true)
	return report, nil
}

// SeatOf reports the seat of one player.
func (r *WarRoster) SeatOf(warID, player string) (SeatView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	war, ok := r.wars[warID]
	if !ok {
		return SeatView{}, false
	}
	row, ok := war.players[player]
	if !ok {
		return SeatView{}, false
	}
	return seatViewLocked(war, row), true
}

// Occupant reports the player sitting on one seat.
func (r *WarRoster) Occupant(warID string, seat int32) (SeatView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	war, ok := r.wars[warID]
	if !ok || seat < 0 || int(seat) >= len(war.seats) {
		return SeatView{}, false
	}
	row := war.seats[seat]
	if row == nil {
		return SeatView{}, false
	}
	return seatViewLocked(war, row), true
}

// RosterOf lists the occupied seats of one war in seat order.
func (r *WarRoster) RosterOf(warID string) ([]SeatView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	war, ok := r.wars[warID]
	if !ok {
		return nil, false
	}
	lineup := make([]SeatView, 0, len(war.players))
	for _, row := range war.seats {
		if row != nil {
			lineup = append(lineup, seatViewLocked(war, row))
		}
	}
	return lineup, true
}

// MemberCount reports how many players one war roster holds.
func (r *WarRoster) MemberCount(warID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	war, ok := r.wars[warID]
	if !ok {
		return 0
	}
	return len(war.players)
}

// FreeSeats reports how many seats one war roster still has.
func (r *WarRoster) FreeSeats(warID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	war, ok := r.wars[warID]
	if !ok {
		return 0
	}
	return int(war.spec.Seats) - len(war.players)
}

// LowestFreeSeat reports the first free seat of one war.
func (r *WarRoster) LowestFreeSeat(warID string) (int32, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	war, ok := r.wars[warID]
	if !ok {
		return 0, false
	}
	seat, ok := war.free.minimum()
	if ok {
		r.stats.Scanned = 1
	}
	return seat, ok
}

// LockRoster freezes the lineup of one war.
func (r *WarRoster) LockRoster(warID string) (WarReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	war, ok := r.wars[warID]
	if !ok {
		return r.rejectReportLocked(ErrUnknownWar)
	}
	if war.closed {
		return r.rejectReportLocked(ErrWarClosed)
	}
	if war.locked {
		return r.rejectReportLocked(ErrRosterLocked)
	}

	war.locked = true
	r.generation++
	revision := r.generation
	war.revision = revision
	r.stats.Locked++
	r.appendMaterialLocked(revision, "lock", warID, "", true)
	return warReportLocked(war), nil
}

// UnlockRoster reopens the lineup of one war.
func (r *WarRoster) UnlockRoster(warID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	war, ok := r.wars[warID]
	if !ok {
		return r.rejectErrorLocked(ErrUnknownWar)
	}
	if war.closed {
		return r.rejectErrorLocked(ErrWarClosed)
	}
	war.locked = false
	return nil
}

// CloseWar finishes one war and keeps its lineup for reading.
func (r *WarRoster) CloseWar(warID string) (WarReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	war, ok := r.wars[warID]
	if !ok {
		return r.rejectReportLocked(ErrUnknownWar)
	}
	if war.closed {
		return r.rejectReportLocked(ErrWarClosed)
	}

	war.closed = true
	r.generation++
	revision := r.generation
	war.revision = revision
	r.stats.Closed++
	r.appendMaterialLocked(revision, "close", warID, "", false)
	return warReportLocked(war), nil
}

// Compact folds materials of closed wars into one baseline per archived war.
func (r *WarRoster) Compact() (CompactionReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	before := len(r.events)
	retained := make([]rosterEvent, 0, before)
	baselines := make([]rosterEvent, 0, len(r.warOrder))

	for _, warID := range r.warOrder {
		war := r.wars[warID]
		if !war.closed {
			continue
		}
		hasMaterial := false
		for _, event := range r.events {
			if event.war == warID {
				hasMaterial = true
				break
			}
		}
		if hasMaterial {
			baselines = append(baselines, rosterEvent{
				revision: war.revision,
				kind:     "baseline",
				war:      warID,
				live:     true,
			})
		}
	}

	for _, event := range r.events {
		war, ok := r.wars[event.war]
		if !ok || !war.closed {
			retained = append(retained, event)
		}
	}

	r.events = append(retained, baselines...)
	r.segments = len(baselines)
	r.generation++
	report := CompactionReport{
		Revision: r.generation,
		Before:   before,
		After:    len(r.events),
		Dropped:  before - len(r.events),
	}
	if report.Dropped < 0 {
		report.Dropped = 0
	}
	r.lastFold = report
	r.stats.Compactions++
	r.stats.Compacted += int64(report.Dropped)
	return report, nil
}

// LastCompaction reports the most recent compaction pass.
func (r *WarRoster) LastCompaction() CompactionReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastFold
}

// RosterSummary reports the shape of the retained rosters.
func (r *WarRoster) RosterSummary() RosterSummary {
	r.mu.Lock()
	defer r.mu.Unlock()

	summary := RosterSummary{Wars: len(r.warOrder), Revision: r.generation}
	for _, warID := range r.warOrder {
		war := r.wars[warID]
		summary.Members += len(war.players)
		summary.Seats += len(war.players)
		if war.locked {
			summary.Locked++
		}
	}
	return summary
}

// Stats reports the counters and live gauges of the roster.
func (r *WarRoster) Stats() RosterStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.currentStatsLocked()
}

func (r *WarRoster) currentStatsLocked() RosterStats {
	stats := r.stats
	members := 0
	for _, warID := range r.warOrder {
		members += len(r.wars[warID].players)
	}
	stats.Members = members
	stats.Seats = members
	return stats
}

// Generation reports the current revision.
func (r *WarRoster) Generation() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.generation
}
