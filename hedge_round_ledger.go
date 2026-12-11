package task

// RecordAnswer records the first response of one lane under the flight's
// current round. Later answers from the same round are rejected.
func (a *HedgeArbiter) RecordAnswer(requestID, laneID string, answer int64) (FlightView, error) {
	return FlightView{}, errNotImplemented
}

// SealFlight seals the answered lane as the single result of the current
// round and forfeits every other live lane of that round.
func (a *HedgeArbiter) SealFlight(requestID, laneID string) (SealView, error) {
	return SealView{}, errNotImplemented
}

// ForfeitLane retires one launched lane that lost the race.
func (a *HedgeArbiter) ForfeitLane(requestID, laneID string) (LaneView, error) {
	return LaneView{}, errNotImplemented
}

// ExpireFlight closes one flight whose deadline passed, stales every lane of
// the current round and frees its admission slot.
func (a *HedgeArbiter) ExpireFlight(requestID string) (FlightView, error) {
	return FlightView{}, errNotImplemented
}

// ReopenFlight admits a new round for an expired flight and stales every lane
// left from the previous round.
func (a *HedgeArbiter) ReopenFlight(requestID string, deadlineMs int64) (FlightView, error) {
	return FlightView{}, errNotImplemented
}

// ReleaseFlight removes a sealed or expired flight from the active table.
func (a *HedgeArbiter) ReleaseFlight(requestID string) (FlightView, error) {
	return FlightView{}, errNotImplemented
}

// FlightOf reports the public view of one flight.
func (a *HedgeArbiter) FlightOf(requestID string) (FlightView, bool) {
	return FlightView{}, false
}

// LaneOf reports the public view of one lane.
func (a *HedgeArbiter) LaneOf(laneID string) (LaneView, bool) {
	return LaneView{}, false
}

// LanesOf lists every lane opened for one flight, including stale rounds.
func (a *HedgeArbiter) LanesOf(requestID string) []LaneView {
	return nil
}

// SealedLane names the lane sealed for the current round.
func (a *HedgeArbiter) SealedLane(requestID string) string {
	return ""
}

// ActiveFlights counts the flights that are admitted, racing or answered.
func (a *HedgeArbiter) ActiveFlights() int {
	return 0
}

// FlightIDs lists every flight known to the arbiter.
func (a *HedgeArbiter) FlightIDs() []string {
	return nil
}

// Stats reports the counters of the arbiter.
func (a *HedgeArbiter) Stats() HedgeStats {
	return HedgeStats{}
}

// ExportFlights exports flights, lanes, rounds and counters.
func (a *HedgeArbiter) ExportFlights() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadFlights replaces the whole arbiter state with an export.
func (a *HedgeArbiter) LoadFlights(data []byte) error {
	return errNotImplemented
}
