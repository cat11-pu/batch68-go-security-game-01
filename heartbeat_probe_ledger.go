package task

// ProbeRound inspects at most MaxProbePerRound peers in registration order,
// starting at the rotating cursor. Peers silent longer than IdleTimeoutMillis
// lose one probe; the miss count moves them through suspect, half-open and
// retired.
func (p *ProbeLedger) ProbeRound(now int64) (ProbeRound, error) {
	return ProbeRound{}, errNotImplemented
}

// RetirePeer marks one peer as retired so it accepts no further heartbeats.
func (p *ProbeLedger) RetirePeer(peerID string) (PeerView, error) {
	return PeerView{}, errNotImplemented
}

// LastBeatOf reports when one peer last delivered a heartbeat.
func (p *ProbeLedger) LastBeatOf(peerID string) (int64, bool) {
	return 0, false
}

// MissedOf reports how many probes one peer has missed in a row.
func (p *ProbeLedger) MissedOf(peerID string) (int, bool) {
	return 0, false
}

// StateOf reports the state of one peer.
func (p *ProbeLedger) StateOf(peerID string) (string, bool) {
	return "", false
}

// RoundOf reports one recorded probe round.
func (p *ProbeLedger) RoundOf(roundID string) (ProbeRound, bool) {
	return ProbeRound{}, false
}

// LiveCount reports how many peers are live.
func (p *ProbeLedger) LiveCount() int {
	return 0
}

// SuspectCount reports how many peers are suspect or half-open.
func (p *ProbeLedger) SuspectCount() int {
	return 0
}
