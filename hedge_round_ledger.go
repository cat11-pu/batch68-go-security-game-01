package task

import (
	"encoding/binary"
	"hash/crc32"
)

const (
	hedgeExportVersion      uint32 = 1
	hedgeExportHeaderSize          = 8 + 4 + 8 + 4*8 + 12*8 + 4 + 4
	hedgeExportChecksumSize        = 4
)

var hedgeExportMagic = [8]byte{'H', 'E', 'D', 'G', 'E', 'A', 'R', 'B'}

func flightStateCode(state string) (byte, bool) {
	switch state {
	case FlightAdmitted:
		return 1, true
	case FlightRacing:
		return 2, true
	case FlightAnswered:
		return 3, true
	case FlightSealed:
		return 4, true
	case FlightExpired:
		return 5, true
	case FlightReleased:
		return 6, true
	default:
		return 0, false
	}
}

func flightStateFromCode(code byte) (string, bool) {
	switch code {
	case 1:
		return FlightAdmitted, true
	case 2:
		return FlightRacing, true
	case 3:
		return FlightAnswered, true
	case 4:
		return FlightSealed, true
	case 5:
		return FlightExpired, true
	case 6:
		return FlightReleased, true
	default:
		return "", false
	}
}

func laneStateCode(state string) (byte, bool) {
	switch state {
	case LaneLaunched:
		return 1, true
	case LaneAnswered:
		return 2, true
	case LaneSealed:
		return 3, true
	case LaneForfeited:
		return 4, true
	case LaneStale:
		return 5, true
	default:
		return 0, false
	}
}

func laneStateFromCode(code byte) (string, bool) {
	switch code {
	case 1:
		return LaneLaunched, true
	case 2:
		return LaneAnswered, true
	case 3:
		return LaneSealed, true
	case 4:
		return LaneForfeited, true
	case 5:
		return LaneStale, true
	default:
		return "", false
	}
}

func appendU8(buf []byte, value uint8) []byte {
	return append(buf, value)
}

func appendU32(buf []byte, value uint32) []byte {
	var tmp [4]byte
	binary.LittleEndian.PutUint32(tmp[:], value)
	return append(buf, tmp[:]...)
}

func appendU64(buf []byte, value uint64) []byte {
	var tmp [8]byte
	binary.LittleEndian.PutUint64(tmp[:], value)
	return append(buf, tmp[:]...)
}

func appendI64(buf []byte, value int64) []byte {
	return appendU64(buf, uint64(value))
}

func appendString(buf []byte, value string) []byte {
	buf = appendU32(buf, uint32(len(value)))
	return append(buf, value...)
}

type hedgeExportReader struct {
	data []byte
	off  int
}

func (r *hedgeExportReader) take(n int) ([]byte, error) {
	if n < 0 || r.off > len(r.data)-n {
		return nil, ErrBadExport
	}
	chunk := r.data[r.off : r.off+n]
	r.off += n
	return chunk, nil
}

func (r *hedgeExportReader) u8() (uint8, error) {
	chunk, err := r.take(1)
	if err != nil {
		return 0, err
	}
	return chunk[0], nil
}

func (r *hedgeExportReader) u32() (uint32, error) {
	chunk, err := r.take(4)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(chunk), nil
}

func (r *hedgeExportReader) u64() (uint64, error) {
	chunk, err := r.take(8)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(chunk), nil
}

func (r *hedgeExportReader) i64() (int64, error) {
	value, err := r.u64()
	if err != nil {
		return 0, err
	}
	return int64(value), nil
}

func (r *hedgeExportReader) str() (string, error) {
	length, err := r.u32()
	if err != nil {
		return "", err
	}
	chunk, err := r.take(int(length))
	if err != nil {
		return "", err
	}
	return string(chunk), nil
}

// hedgeExportSizeLocked computes the exact encoded length so the exporter can
// allocate one compact buffer instead of growing several intermediate ones.
// The caller holds a.mu.
func hedgeExportSizeLocked(a *HedgeArbiter, ids []string) int {
	size := hedgeExportHeaderSize + hedgeExportChecksumSize
	for requestID := range a.released {
		size += 4 + len(requestID)
	}
	for _, requestID := range ids {
		flight := a.flights[requestID]
		size += 4 + len(requestID)
		size += 8 + 8 + 1 + 8 + 8
		size += 4 + len(flight.view.AnsweredLane)
		size += 4 + len(flight.view.SealedLane)
		size += 8 + 4 + 4
		for _, lane := range flight.allLanes {
			size += 4 + len(lane.view.LaneID)
			size += 8 + 8 + 1 + 1 + 8 + 8
		}
	}
	return size
}

// RecordAnswer records the first response of one lane under the flight's
// current round. Later answers from the same round are rejected.
func (a *HedgeArbiter) RecordAnswer(requestID, laneID string, answer int64) (FlightView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if requestID == "" || laneID == "" {
		return FlightView{}, a.rejectLocked(ErrInvalidArgument)
	}
	flight, lookupErr := a.lookupFlightLocked(requestID)
	if lookupErr != nil {
		return FlightView{}, a.rejectLocked(lookupErr)
	}
	switch flight.view.State {
	case FlightSealed:
		return FlightView{}, a.rejectLocked(ErrFlightSealed)
	case FlightExpired:
		return FlightView{}, a.rejectLocked(ErrFlightExpired)
	case FlightReleased:
		return FlightView{}, a.rejectLocked(ErrFlightReleased)
	}

	lane, ok := a.lanes[laneID]
	if !ok || lane.view.RequestID != requestID {
		return FlightView{}, a.rejectLocked(ErrLaneMissing)
	}
	if lane.view.Round != flight.view.Round {
		return FlightView{}, a.rejectLocked(ErrStaleLane)
	}
	if lane.view.State == LaneAnswered {
		return FlightView{}, a.rejectLocked(ErrLaneAnswered)
	}
	if lane.view.State != LaneLaunched {
		return FlightView{}, a.rejectLocked(ErrLaneRetired)
	}
	if flight.view.State == FlightAnswered {
		return FlightView{}, a.rejectLocked(ErrAnswerTaken)
	}

	seq := a.nextSequenceLocked()
	lane.view.State = LaneAnswered
	lane.view.Answer = answer
	lane.view.Sequence = seq
	flight.view.State = FlightAnswered
	flight.view.AnsweredLane = laneID
	flight.view.Sequence = seq
	flight.lastSeq = seq
	a.stats.Answered++
	return flight.view, nil
}

// SealFlight seals the answered lane as the single result of the current
// round and forfeits every other live lane of that round.
func (a *HedgeArbiter) SealFlight(requestID, laneID string) (SealView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if requestID == "" || laneID == "" {
		return SealView{}, a.rejectLocked(ErrInvalidArgument)
	}
	flight, lookupErr := a.lookupFlightLocked(requestID)
	if lookupErr != nil {
		return SealView{}, a.rejectLocked(lookupErr)
	}
	switch flight.view.State {
	case FlightSealed:
		return SealView{}, a.rejectLocked(ErrFlightSealed)
	case FlightExpired:
		return SealView{}, a.rejectLocked(ErrFlightExpired)
	case FlightReleased:
		return SealView{}, a.rejectLocked(ErrFlightReleased)
	}

	lane, ok := a.lanes[laneID]
	if !ok || lane.view.RequestID != requestID {
		return SealView{}, a.rejectLocked(ErrLaneMissing)
	}
	if lane.view.Round != flight.view.Round {
		return SealView{}, a.rejectLocked(ErrStaleLane)
	}
	if flight.view.State != FlightAnswered || flight.view.AnsweredLane != laneID ||
		lane.view.State != LaneAnswered {
		return SealView{}, a.rejectLocked(ErrNotAnswered)
	}

	seq := a.nextSequenceLocked()
	forfeited := 0
	for _, other := range a.currentLanesLocked(flight) {
		if other == lane {
			continue
		}
		if other.view.State != LaneLaunched {
			continue
		}
		if other.view.Hedge {
			if flight.liveHedge > 0 {
				flight.liveHedge--
			}
			if a.liveHedgeLanes > 0 {
				a.liveHedgeLanes--
			}
		}
		other.view.State = LaneForfeited
		other.view.Sequence = seq
		a.stats.Forfeited++
		forfeited++
	}
	if lane.view.Hedge {
		if flight.liveHedge > 0 {
			flight.liveHedge--
		}
		if a.liveHedgeLanes > 0 {
			a.liveHedgeLanes--
		}
	}
	lane.view.State = LaneSealed
	lane.view.Sequence = seq
	flight.view.State = FlightSealed
	flight.view.SealedLane = laneID
	flight.view.HedgeLanes = flight.liveHedge
	flight.view.Sequence = seq
	flight.lastSeq = seq
	a.activeFlights--
	a.stats.Sealed++
	return SealView{
		RequestID: requestID,
		LaneID:    laneID,
		Round:     flight.view.Round,
		Answer:    lane.view.Answer,
		Forfeited: forfeited,
		Sequence:  seq,
	}, nil
}

// ForfeitLane retires one launched lane that lost the race.
func (a *HedgeArbiter) ForfeitLane(requestID, laneID string) (LaneView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if requestID == "" || laneID == "" {
		return LaneView{}, a.rejectLocked(ErrInvalidArgument)
	}
	flight, lookupErr := a.lookupFlightLocked(requestID)
	if lookupErr != nil {
		return LaneView{}, a.rejectLocked(lookupErr)
	}
	switch flight.view.State {
	case FlightSealed:
		return LaneView{}, a.rejectLocked(ErrFlightSealed)
	case FlightExpired:
		return LaneView{}, a.rejectLocked(ErrFlightExpired)
	case FlightReleased:
		return LaneView{}, a.rejectLocked(ErrFlightReleased)
	}

	lane, ok := a.lanes[laneID]
	if !ok || lane.view.RequestID != requestID {
		return LaneView{}, a.rejectLocked(ErrLaneMissing)
	}
	if lane.view.Round != flight.view.Round {
		return LaneView{}, a.rejectLocked(ErrStaleLane)
	}
	switch lane.view.State {
	case LaneAnswered:
		return LaneView{}, a.rejectLocked(ErrLaneAnswered)
	case LaneLaunched:
		// allowed
	default:
		return LaneView{}, a.rejectLocked(ErrLaneRetired)
	}

	seq := a.nextSequenceLocked()
	if lane.view.Hedge {
		if flight.liveHedge > 0 {
			flight.liveHedge--
		}
		if a.liveHedgeLanes > 0 {
			a.liveHedgeLanes--
		}
	}
	lane.view.State = LaneForfeited
	lane.view.Sequence = seq
	flight.view.HedgeLanes = flight.liveHedge
	flight.view.Sequence = seq
	flight.lastSeq = seq
	a.stats.Forfeited++
	return lane.view, nil
}

// staleCurrentLanesLocked stales every lane of the flight's current round.
// A lane that was already forfeited still moves to stale because the whole
// round is now void; only the live hedge counter needs a separate adjustment.
// The caller holds a.mu.
func (a *HedgeArbiter) staleCurrentLanesLocked(flight *flightEntry, seq uint64) {
	for _, lane := range a.currentLanesLocked(flight) {
		if lane.view.State == LaneStale {
			continue
		}
		if lane.view.Hedge &&
			(lane.view.State == LaneLaunched || lane.view.State == LaneAnswered) {
			if flight.liveHedge > 0 {
				flight.liveHedge--
			}
			if a.liveHedgeLanes > 0 {
				a.liveHedgeLanes--
			}
		}
		lane.view.State = LaneStale
		lane.view.Sequence = seq
		a.stats.Stale++
	}
	flight.liveHedge = 0
	flight.view.HedgeLanes = 0
}

// ExpireFlight closes one flight whose deadline passed, stales every lane of
// the current round and frees its admission slot.
func (a *HedgeArbiter) ExpireFlight(requestID string) (FlightView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if requestID == "" {
		return FlightView{}, a.rejectLocked(ErrInvalidArgument)
	}
	flight, lookupErr := a.lookupFlightLocked(requestID)
	if lookupErr != nil {
		return FlightView{}, a.rejectLocked(lookupErr)
	}
	switch flight.view.State {
	case FlightSealed:
		return FlightView{}, a.rejectLocked(ErrFlightSealed)
	case FlightExpired:
		return FlightView{}, a.rejectLocked(ErrFlightExpired)
	case FlightReleased:
		return FlightView{}, a.rejectLocked(ErrFlightReleased)
	}

	seq := a.nextSequenceLocked()
	a.staleCurrentLanesLocked(flight, seq)
	flight.view.State = FlightExpired
	flight.view.AnsweredLane = ""
	flight.view.Sequence = seq
	flight.lastSeq = seq
	a.activeFlights--
	a.stats.Expired++
	return flight.view, nil
}

// ReopenFlight admits a new round for an expired flight and stales every lane
// left from the previous round.
func (a *HedgeArbiter) ReopenFlight(requestID string, deadlineMs int64) (FlightView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if requestID == "" || deadlineMs <= 0 || deadlineMs > a.limits.MaxDeadlineMs {
		return FlightView{}, a.rejectLocked(ErrInvalidArgument)
	}
	flight, lookupErr := a.lookupFlightLocked(requestID)
	if lookupErr != nil {
		return FlightView{}, a.rejectLocked(lookupErr)
	}
	switch flight.view.State {
	case FlightExpired:
		// allowed
	case FlightSealed:
		return FlightView{}, a.rejectLocked(ErrFlightSealed)
	case FlightReleased:
		return FlightView{}, a.rejectLocked(ErrFlightReleased)
	default:
		return FlightView{}, a.rejectLocked(ErrFlightActive)
	}
	if a.activeFlights >= a.limits.MaxFlights {
		return FlightView{}, a.rejectLocked(ErrFlightCap)
	}

	seq := a.nextSequenceLocked()
	a.staleCurrentLanesLocked(flight, seq)
	flight.view.Round++
	flight.view.DeadlineMs = deadlineMs
	flight.view.State = FlightAdmitted
	flight.view.Lanes = 0
	flight.view.HedgeLanes = 0
	flight.view.AnsweredLane = ""
	flight.view.SealedLane = ""
	flight.view.Sequence = seq
	flight.lastSeq = seq
	flight.roundStart = len(flight.allLanes)
	flight.liveHedge = 0
	a.activeFlights++
	a.stats.Admitted++
	return flight.view, nil
}

// ReleaseFlight removes a sealed or expired flight from the active table.
func (a *HedgeArbiter) ReleaseFlight(requestID string) (FlightView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if requestID == "" {
		return FlightView{}, a.rejectLocked(ErrInvalidArgument)
	}
	flight, lookupErr := a.lookupFlightLocked(requestID)
	if lookupErr != nil {
		return FlightView{}, a.rejectLocked(lookupErr)
	}
	switch flight.view.State {
	case FlightReleased:
		return FlightView{}, a.rejectLocked(ErrFlightReleased)
	case FlightAdmitted, FlightRacing, FlightAnswered:
		return FlightView{}, a.rejectLocked(ErrFlightActive)
	case FlightSealed, FlightExpired:
		// allowed
	}

	seq := a.nextSequenceLocked()
	view := flight.view
	view.State = FlightReleased
	view.HedgeLanes = 0
	view.Sequence = seq
	if flight.liveHedge > 0 {
		a.liveHedgeLanes -= flight.liveHedge
		flight.liveHedge = 0
	}
	for _, lane := range flight.allLanes {
		delete(a.lanes, lane.view.LaneID)
	}
	delete(a.flights, requestID)
	a.released[requestID] = struct{}{}
	flight.view = view
	flight.lastSeq = seq
	a.stats.Released++
	return view, nil
}

// FlightOf reports the public view of one flight.
func (a *HedgeArbiter) FlightOf(requestID string) (FlightView, bool) {
	a.mu.RLock()
	flight, ok := a.flights[requestID]
	if !ok {
		a.mu.RUnlock()
		return FlightView{}, false
	}
	view := flight.view
	a.mu.RUnlock()
	return view, true
}

// LaneOf reports the public view of one lane.
func (a *HedgeArbiter) LaneOf(laneID string) (LaneView, bool) {
	a.mu.RLock()
	lane, ok := a.lanes[laneID]
	if !ok {
		a.mu.RUnlock()
		return LaneView{}, false
	}
	view := lane.view
	a.mu.RUnlock()
	return view, true
}

// LanesOf lists every lane opened for one flight, including stale rounds.
func (a *HedgeArbiter) LanesOf(requestID string) []LaneView {
	a.mu.RLock()
	flight, ok := a.flights[requestID]
	if !ok {
		a.mu.RUnlock()
		return nil
	}
	views := make([]LaneView, 0, len(flight.allLanes))
	for _, lane := range flight.allLanes {
		views = append(views, lane.view)
	}
	a.mu.RUnlock()
	return views
}

// SealedLane names the lane sealed for the current round.
func (a *HedgeArbiter) SealedLane(requestID string) string {
	a.mu.RLock()
	flight, ok := a.flights[requestID]
	if !ok {
		a.mu.RUnlock()
		return ""
	}
	laneID := flight.view.SealedLane
	a.mu.RUnlock()
	return laneID
}

// ActiveFlights counts the flights that are admitted, racing or answered.
func (a *HedgeArbiter) ActiveFlights() int {
	a.mu.RLock()
	active := a.activeFlights
	a.mu.RUnlock()
	return active
}

// FlightIDs lists every flight known to the arbiter.
func (a *HedgeArbiter) FlightIDs() []string {
	a.mu.RLock()
	ids := sortedFlightIDs(a.flights)
	a.mu.RUnlock()
	return ids
}

// Stats reports the counters of the arbiter.
func (a *HedgeArbiter) Stats() HedgeStats {
	a.mu.RLock()
	stats := a.stats
	stats.HedgeLanes = a.liveHedgeLanes
	a.mu.RUnlock()
	return stats
}

// ExportFlights exports flights, lanes, rounds and counters.
func (a *HedgeArbiter) ExportFlights() ([]byte, error) {
	a.mu.RLock()
	ids := sortedFlightIDs(a.flights)
	buf := make([]byte, 0, hedgeExportSizeLocked(a, ids))

	buf = append(buf, hedgeExportMagic[:]...)
	buf = appendU32(buf, hedgeExportVersion)
	buf = appendU64(buf, a.seq)
	buf = appendI64(buf, int64(a.limits.MaxFlights))
	buf = appendI64(buf, int64(a.limits.MaxLanes))
	buf = appendI64(buf, int64(a.limits.MaxHedgeLanes))
	buf = appendI64(buf, a.limits.MaxDeadlineMs)
	buf = appendI64(buf, int64(a.stats.Flights))
	buf = appendI64(buf, int64(a.stats.Admitted))
	buf = appendI64(buf, int64(a.stats.Racing))
	buf = appendI64(buf, int64(a.stats.Answered))
	buf = appendI64(buf, int64(a.stats.Sealed))
	buf = appendI64(buf, int64(a.stats.Expired))
	buf = appendI64(buf, int64(a.stats.Released))
	buf = appendI64(buf, int64(a.stats.Lanes))
	buf = appendI64(buf, int64(a.liveHedgeLanes))
	buf = appendI64(buf, int64(a.stats.Forfeited))
	buf = appendI64(buf, int64(a.stats.Stale))
	buf = appendI64(buf, int64(a.stats.Rejected))
	buf = appendU32(buf, uint32(len(ids)))
	releasedIDs := sortedReleasedIDs(a.released)
	buf = appendU32(buf, uint32(len(releasedIDs)))
	for _, requestID := range releasedIDs {
		buf = appendString(buf, requestID)
	}

	for _, requestID := range ids {
		flight := a.flights[requestID]
		stateCode, _ := flightStateCode(flight.view.State)
		buf = appendString(buf, requestID)
		buf = appendU64(buf, flight.view.Round)
		buf = appendI64(buf, flight.view.DeadlineMs)
		buf = appendU8(buf, stateCode)
		buf = appendI64(buf, int64(flight.view.Lanes))
		buf = appendI64(buf, int64(flight.view.HedgeLanes))
		buf = appendString(buf, flight.view.AnsweredLane)
		buf = appendString(buf, flight.view.SealedLane)
		buf = appendU64(buf, flight.view.Sequence)
		buf = appendU32(buf, uint32(flight.roundStart))
		buf = appendU32(buf, uint32(len(flight.allLanes)))
		for _, lane := range flight.allLanes {
			laneCode, _ := laneStateCode(lane.view.State)
			var flags uint8
			if lane.view.Hedge {
				flags = 1
			}
			buf = appendString(buf, lane.view.LaneID)
			buf = appendU64(buf, lane.view.Round)
			buf = appendI64(buf, int64(lane.view.Ordinal))
			buf = appendU8(buf, flags)
			buf = appendU8(buf, laneCode)
			buf = appendI64(buf, lane.view.Answer)
			buf = appendU64(buf, lane.view.Sequence)
		}
	}
	a.mu.RUnlock()
	buf = appendU32(buf, crc32.ChecksumIEEE(buf))
	return buf, nil
}

// LoadFlights replaces the whole arbiter state with an export.
func (a *HedgeArbiter) LoadFlights(data []byte) error {
	if len(data) < hedgeExportChecksumSize {
		return ErrBadExport
	}
	payload := data[:len(data)-hedgeExportChecksumSize]
	storedChecksum := binary.LittleEndian.Uint32(data[len(payload):])
	if crc32.ChecksumIEEE(payload) != storedChecksum {
		return ErrBadExport
	}
	reader := hedgeExportReader{data: payload}
	magic, err := reader.take(len(hedgeExportMagic))
	if err != nil || string(magic) != string(hedgeExportMagic[:]) {
		return ErrBadExport
	}
	version, err := reader.u32()
	if err != nil || version != hedgeExportVersion {
		return ErrBadExport
	}
	nextSequence, err := reader.u64()
	if err != nil || nextSequence == 0 {
		return ErrBadExport
	}
	maxFlights, err := reader.i64()
	if err != nil {
		return ErrBadExport
	}
	maxLanes, err := reader.i64()
	if err != nil {
		return ErrBadExport
	}
	maxHedgeLanes, err := reader.i64()
	if err != nil {
		return ErrBadExport
	}
	maxDeadlineMs, err := reader.i64()
	if err != nil {
		return ErrBadExport
	}
	stats := HedgeStats{}
	statFields := []*int{
		&stats.Flights, &stats.Admitted, &stats.Racing, &stats.Answered,
		&stats.Sealed, &stats.Expired, &stats.Released, &stats.Lanes,
		&stats.HedgeLanes, &stats.Forfeited, &stats.Stale, &stats.Rejected,
	}
	for _, field := range statFields {
		value, err := reader.i64()
		if err != nil || value < 0 {
			return ErrBadExport
		}
		*field = int(value)
	}
	if !stats.nonNegative() {
		return ErrBadExport
	}
	flightCount, err := reader.u32()
	if err != nil || uint64(flightCount) > uint64(len(reader.data))/61+1 {
		return ErrBadExport
	}
	releasedCount, err := reader.u32()
	if err != nil || uint64(releasedCount) > uint64(len(reader.data))/4+1 {
		return ErrBadExport
	}
	released := make(map[string]struct{}, int(releasedCount))
	for releasedIndex := uint32(0); releasedIndex < releasedCount; releasedIndex++ {
		requestID, err := reader.str()
		if err != nil || requestID == "" {
			return ErrBadExport
		}
		if _, exists := released[requestID]; exists {
			return ErrBadExport
		}
		released[requestID] = struct{}{}
	}

	flights := make(map[string]*flightEntry, int(flightCount))
	lanes := make(map[string]*laneEntry)
	activeFlights := 0
	liveHedgeLanes := 0
	var maxSequence uint64

	for flightIndex := uint32(0); flightIndex < flightCount; flightIndex++ {
		requestID, err := reader.str()
		if err != nil || requestID == "" {
			return ErrBadExport
		}
		round, err := reader.u64()
		if err != nil || round == 0 {
			return ErrBadExport
		}
		deadlineMs, err := reader.i64()
		if err != nil || deadlineMs <= 0 {
			return ErrBadExport
		}
		stateCode, err := reader.u8()
		if err != nil {
			return ErrBadExport
		}
		state, ok := flightStateFromCode(stateCode)
		if !ok {
			return ErrBadExport
		}
		laneCount, err := reader.i64()
		if err != nil || laneCount < 0 {
			return ErrBadExport
		}
		hedgeLaneCount, err := reader.i64()
		if err != nil || hedgeLaneCount < 0 {
			return ErrBadExport
		}
		answeredLane, err := reader.str()
		if err != nil {
			return ErrBadExport
		}
		sealedLane, err := reader.str()
		if err != nil {
			return ErrBadExport
		}
		sequence, err := reader.u64()
		if err != nil || sequence == 0 {
			return ErrBadExport
		}
		roundStart, err := reader.u32()
		if err != nil {
			return ErrBadExport
		}
		totalLanes, err := reader.u32()
		if err != nil || uint64(totalLanes) > uint64(len(reader.data))/38+1 {
			return ErrBadExport
		}
		if int(roundStart) > int(totalLanes) || laneCount != int64(totalLanes)-int64(roundStart) {
			return ErrBadExport
		}
		if _, exists := flights[requestID]; exists {
			return ErrBadExport
		}
		if sequence > maxSequence {
			maxSequence = sequence
		}
		flight := &flightEntry{
			view: FlightView{
				RequestID:    requestID,
				Round:        round,
				DeadlineMs:   deadlineMs,
				State:        state,
				Lanes:        int(laneCount),
				HedgeLanes:   int(hedgeLaneCount),
				AnsweredLane: answeredLane,
				SealedLane:   sealedLane,
				Sequence:     sequence,
			},
			lastSeq:    sequence,
			roundStart: int(roundStart),
			allLanes:   make([]*laneEntry, 0, int(totalLanes)),
		}

		answeredInCurrent := ""
		sealedInCurrent := ""
		launchedInCurrent := 0
		roundOrdinal := 0
		lastLaneRound := uint64(0)
		for laneIndex := uint32(0); laneIndex < totalLanes; laneIndex++ {
			laneID, err := reader.str()
			if err != nil || laneID == "" {
				return ErrBadExport
			}
			laneRound, err := reader.u64()
			if err != nil || laneRound == 0 || laneRound > round {
				return ErrBadExport
			}
			ordinal, err := reader.i64()
			if err != nil || ordinal < 1 {
				return ErrBadExport
			}
			flags, err := reader.u8()
			if err != nil || flags&^uint8(1) != 0 {
				return ErrBadExport
			}
			laneCode, err := reader.u8()
			if err != nil {
				return ErrBadExport
			}
			laneState, ok := laneStateFromCode(laneCode)
			if !ok {
				return ErrBadExport
			}
			answer, err := reader.i64()
			if err != nil {
				return ErrBadExport
			}
			laneSequence, err := reader.u64()
			if err != nil || laneSequence == 0 {
				return ErrBadExport
			}
			if laneSequence > maxSequence {
				maxSequence = laneSequence
			}
			if laneIndex < roundStart {
				if laneRound >= round {
					return ErrBadExport
				}
			} else if laneRound != round {
				return ErrBadExport
			}
			if laneRound != lastLaneRound {
				lastLaneRound = laneRound
				roundOrdinal = 0
			}
			roundOrdinal++
			if int64(roundOrdinal) != ordinal {
				return ErrBadExport
			}
			if _, exists := lanes[laneID]; exists {
				return ErrBadExport
			}
			lane := &laneEntry{view: LaneView{
				LaneID:    laneID,
				RequestID: requestID,
				Round:     laneRound,
				Ordinal:   int(ordinal),
				Hedge:     flags&1 != 0,
				State:     laneState,
				Answer:    answer,
				Sequence:  laneSequence,
			}}
			if laneIndex >= roundStart {
				switch laneState {
				case LaneAnswered:
					if answeredInCurrent != "" {
						return ErrBadExport
					}
					answeredInCurrent = laneID
				case LaneSealed:
					if sealedInCurrent != "" {
						return ErrBadExport
					}
					sealedInCurrent = laneID
				case LaneLaunched:
					launchedInCurrent++
				}
				if lane.view.Hedge &&
					(laneState == LaneLaunched || laneState == LaneAnswered) {
					flight.liveHedge++
					liveHedgeLanes++
				}
			}
			lanes[laneID] = lane
			flight.allLanes = append(flight.allLanes, lane)
		}

		if flight.view.HedgeLanes != flight.liveHedge {
			return ErrBadExport
		}
		switch state {
		case FlightAdmitted:
			if laneCount != 0 || answeredLane != "" || sealedLane != "" {
				return ErrBadExport
			}
		case FlightRacing:
			if answeredLane != "" || sealedLane != "" ||
				answeredInCurrent != "" || sealedInCurrent != "" {
				return ErrBadExport
			}
		case FlightAnswered:
			if sealedLane != "" || answeredLane == "" ||
				answeredLane != answeredInCurrent {
				return ErrBadExport
			}
		case FlightSealed:
			if sealedLane == "" || answeredLane != sealedLane ||
				sealedLane != sealedInCurrent || answeredInCurrent != "" ||
				launchedInCurrent != 0 {
				return ErrBadExport
			}
		case FlightExpired:
			if answeredLane != "" || sealedLane != "" ||
				answeredInCurrent != "" || sealedInCurrent != "" || launchedInCurrent != 0 {
				return ErrBadExport
			}
		case FlightReleased:
			if answeredInCurrent != "" || launchedInCurrent != 0 {
				return ErrBadExport
			}
		}
		if state == FlightAdmitted || state == FlightRacing || state == FlightAnswered {
			activeFlights++
		}
		flights[requestID] = flight
	}

	if reader.off != len(reader.data) {
		return ErrBadExport
	}
	for requestID := range released {
		if _, exists := flights[requestID]; exists {
			return ErrBadExport
		}
	}
	if stats.Flights != len(flights)+len(released) || stats.Lanes < len(lanes) ||
		stats.HedgeLanes != liveHedgeLanes || stats.Released != len(released) ||
		nextSequence <= maxSequence {
		return ErrBadExport
	}

	a.mu.Lock()
	a.limits = HedgeLimits{
		MaxFlights:    int(maxFlights),
		MaxLanes:      int(maxLanes),
		MaxHedgeLanes: int(maxHedgeLanes),
		MaxDeadlineMs: maxDeadlineMs,
	}
	a.seq = nextSequence
	a.flights = flights
	a.lanes = lanes
	a.released = released
	a.activeFlights = activeFlights
	a.liveHedgeLanes = liveHedgeLanes
	a.stats = stats
	a.stats.HedgeLanes = liveHedgeLanes
	a.mu.Unlock()
	return nil
}
