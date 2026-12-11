package task

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
)

const (
	ledgerMagic   = "gsb-batch69-go-infra-breaker-probe-admission-v1"
	ledgerVersion = 1
)

type ledgerEnvelope struct {
	Magic    string          `json:"magic"`
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Data     json.RawMessage `json:"data"`
}

type ledgerSnapshot struct {
	Version int           `json:"version"`
	Config  GuardLimits   `json:"config"`
	Seq     uint64        `json:"seq"`
	Stats   GuardStats    `json:"stats"`
	Routes  []ledgerRoute `json:"routes"`
}

type ledgerRoute struct {
	View        RouteView    `json:"view"`
	Window      []byte       `json:"window"`
	Head        int          `json:"head"`
	WindowCount int          `json:"windowCount"`
	ActiveRound *ledgerRound `json:"activeRound,omitempty"`
	LastRound   *ledgerRound `json:"lastRound,omitempty"`
}

type ledgerRound struct {
	ID       string      `json:"id"`
	RouteID  string      `json:"routeID"`
	Epoch    uint64      `json:"epoch"`
	IssuedAt int64       `json:"issuedAt"`
	Capacity int         `json:"capacity"`
	Issued   int         `json:"issued"`
	Settled  int         `json:"settled"`
	Healthy  int         `json:"healthy"`
	Faulty   int         `json:"faulty"`
	Lapsed   int         `json:"lapsed"`
	Closed   bool        `json:"closed"`
	Slots    []ProbeView `json:"slots"`
}

// ExportLedger exports an opaque, checksummed byte string carrying routes,
// windows, epochs, probe rounds and counters.
func (g *RouteGuard) ExportLedger() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := g.snapshotLocked()
	payload, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	checksum := sha256.Sum256(payload)
	envelope := ledgerEnvelope{
		Magic:    ledgerMagic,
		Version:  ledgerVersion,
		Checksum: hex.EncodeToString(checksum[:]),
		Data:     payload,
	}
	return json.Marshal(envelope)
}

// LoadLedger replaces the guard state after validating the complete payload.
// A malformed or inconsistent ledger leaves the guard untouched.
func (g *RouteGuard) LoadLedger(data []byte) error {
	snapshot, err := parseLedger(data)
	if err != nil {
		return err
	}
	restored, err := restoreLedger(snapshot)
	if err != nil {
		return ErrBadLedger
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = restored.cfg
	g.seq = restored.seq
	g.routes = restored.routes
	g.probes = restored.probes
	g.stats = restored.stats
	g.activeProbes = restored.activeProbes
	return nil
}

func (g *RouteGuard) snapshotLocked() *ledgerSnapshot {
	routes := make([]ledgerRoute, 0, len(g.routes))
	for _, route := range g.routes {
		dto := ledgerRoute{
			View:        route.view,
			Window:      append([]byte(nil), route.window...),
			Head:        route.head,
			WindowCount: route.windowCount,
		}
		if route.round != nil {
			dto.ActiveRound = roundToLedger(route.round)
		}
		if route.lastRound != nil {
			dto.LastRound = roundToLedger(route.lastRound)
		}
		routes = append(routes, dto)
	}
	sort.Slice(routes, func(i, j int) bool {
		return routes[i].View.RouteID < routes[j].View.RouteID
	})
	return &ledgerSnapshot{
		Version: ledgerVersion,
		Config:  g.cfg,
		Seq:     g.seq,
		Stats:   g.stats,
		Routes:  routes,
	}
}

func roundToLedger(round *roundEntry) *ledgerRound {
	slots := make([]ProbeView, 0, len(round.slots))
	for _, probe := range round.slots {
		if probe != nil {
			slots = append(slots, probe.view)
		}
	}
	return &ledgerRound{
		ID:       round.id,
		RouteID:  round.routeID,
		Epoch:    round.epoch,
		IssuedAt: round.issuedAt,
		Capacity: round.capacity,
		Issued:   round.issued,
		Settled:  round.settled,
		Healthy:  round.healthy,
		Faulty:   round.faulty,
		Lapsed:   round.lapsed,
		Closed:   round.closed,
		Slots:    slots,
	}
}

func parseLedger(data []byte) (*ledgerSnapshot, error) {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s", ErrBadLedger, fmt.Sprintf(format, args...))
	}
	if len(data) == 0 {
		return nil, bad("empty payload")
	}

	var envelope ledgerEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, bad("invalid envelope: %v", err)
	}
	if envelope.Magic != ledgerMagic || envelope.Version != ledgerVersion {
		return nil, bad("unsupported ledger format")
	}
	if len(envelope.Data) == 0 || len(envelope.Checksum) != hex.EncodedLen(sha256.Size) {
		return nil, bad("missing ledger payload or checksum")
	}

	checksum := sha256.Sum256(envelope.Data)
	expectedChecksum, err := hex.DecodeString(envelope.Checksum)
	if err != nil || subtle.ConstantTimeCompare(expectedChecksum, checksum[:]) != 1 {
		return nil, bad("checksum mismatch")
	}

	var snapshot ledgerSnapshot
	if err := json.Unmarshal(envelope.Data, &snapshot); err != nil {
		return nil, bad("invalid ledger data: %v", err)
	}
	if snapshot.Version != ledgerVersion {
		return nil, bad("unsupported ledger version")
	}
	return &snapshot, nil
}

func restoreLedger(snapshot *ledgerSnapshot) (*RouteGuard, error) {
	if !validGuardLimits(snapshot.Config) || snapshot.Seq == 0 {
		return nil, ErrBadLedger
	}
	for _, counter := range []int64{
		snapshot.Stats.Rounds,
		snapshot.Stats.Allowed,
		snapshot.Stats.Rejected,
		snapshot.Stats.Issued,
		snapshot.Stats.Healthy,
		snapshot.Stats.Faulty,
		snapshot.Stats.Lapsed,
	} {
		if counter < 0 {
			return nil, ErrBadLedger
		}
	}

	guard := NewRouteGuard(snapshot.Config)
	guard.seq = snapshot.Seq
	seenRounds := make(map[string]struct{})

	for index := range snapshot.Routes {
		dto := &snapshot.Routes[index]
		view := dto.View
		if view.RouteID == "" || view.Epoch == 0 {
			return nil, ErrBadLedger
		}
		if _, exists := guard.routes[view.RouteID]; exists {
			return nil, ErrBadLedger
		}
		if !validRouteState(view.State) || !validProbeWindowDTO(dto, snapshot.Config.WindowSlots) {
			return nil, ErrBadLedger
		}

		route := &routeEntry{
			view:        view,
			window:      append([]byte(nil), dto.Window...),
			head:        dto.Head,
			windowCount: dto.WindowCount,
		}

		if dto.ActiveRound != nil {
			if view.State != RouteProbing || view.RoundID != dto.ActiveRound.ID {
				return nil, ErrBadLedger
			}
			round, err := restoreRound(dto.ActiveRound, view.RouteID, guard, true, seenRounds)
			if err != nil {
				return nil, err
			}
			route.round = round
		} else if view.State == RouteProbing {
			return nil, ErrBadLedger
		}
		if view.State != RouteProbing && view.RoundID != "" {
			return nil, ErrBadLedger
		}

		if dto.LastRound != nil {
			round, err := restoreRound(dto.LastRound, view.RouteID, guard, false, seenRounds)
			if err != nil {
				return nil, err
			}
			route.lastRound = round
		}

		guard.routes[view.RouteID] = route
	}

	guard.stats = snapshot.Stats
	guard.stats.Routes = len(guard.routes)
	var serving, tripped, probing int
	for _, route := range guard.routes {
		switch route.view.State {
		case RouteServing:
			serving++
		case RouteTripped:
			tripped++
		case RouteProbing:
			probing++
		}
		if route.round != nil {
			for _, probe := range route.round.slots {
				if probe != nil && probe.view.State == ProbeAdmitted {
					guard.activeProbes++
				}
			}
		}
	}
	guard.stats.Serving = serving
	guard.stats.Tripped = tripped
	guard.stats.Probing = probing
	return guard, nil
}

func validRouteState(state string) bool {
	return state == RouteServing || state == RouteTripped || state == RouteProbing
}

func validProbeWindowDTO(dto *ledgerRoute, windowSlots int) bool {
	if len(dto.Window) != windowSlots || dto.WindowCount < 0 || dto.WindowCount > windowSlots {
		return false
	}
	if dto.Head < 0 || dto.Head >= windowSlots {
		return false
	}
	failures := 0
	for _, outcome := range dto.Window {
		if outcome > 1 {
			return false
		}
		failures += int(outcome)
	}
	if dto.View.Samples != dto.WindowCount || dto.View.Failures != failures {
		return false
	}
	if dto.WindowCount < windowSlots {
		if dto.Head != dto.WindowCount {
			return false
		}
		for index := dto.WindowCount; index < len(dto.Window); index++ {
			if dto.Window[index] != 0 {
				return false
			}
		}
	}
	return true
}

func restoreRound(
	dto *ledgerRound,
	routeID string,
	guard *RouteGuard,
	active bool,
	seenRounds map[string]struct{},
) (*roundEntry, error) {
	if dto == nil || dto.ID == "" || dto.RouteID != routeID || dto.Epoch == 0 {
		return nil, ErrBadLedger
	}
	if dto.Capacity <= 0 || dto.Issued < 0 || dto.Issued > dto.Capacity || len(dto.Slots) != dto.Issued {
		return nil, ErrBadLedger
	}
	if _, exists := seenRounds[dto.ID]; exists {
		return nil, ErrBadLedger
	}
	seenRounds[dto.ID] = struct{}{}
	if active && dto.Closed {
		return nil, ErrBadLedger
	}
	if !active && !dto.Closed {
		return nil, ErrBadLedger
	}

	round := &roundEntry{
		id:       dto.ID,
		routeID:  dto.RouteID,
		epoch:    dto.Epoch,
		issuedAt: dto.IssuedAt,
		capacity: dto.Capacity,
		issued:   dto.Issued,
		settled:  dto.Settled,
		healthy:  dto.Healthy,
		faulty:   dto.Faulty,
		lapsed:   dto.Lapsed,
		closed:   dto.Closed,
		slots:    make([]*probeEntry, 0, len(dto.Slots)),
	}

	var healthy, faulty, lapsed, settled int
	for index, view := range dto.Slots {
		if view.ProbeID == "" || view.RouteID != routeID || view.RoundID != dto.ID ||
			view.Slot != index || view.Epoch != dto.Epoch {
			return nil, ErrBadLedger
		}
		if view.State != ProbeAdmitted && view.State != ProbeHealthy &&
			view.State != ProbeFaulty && view.State != ProbeLapsed {
			return nil, ErrBadLedger
		}
		if _, exists := guard.probes[view.ProbeID]; exists {
			return nil, ErrBadLedger
		}
		probe := &probeEntry{view: view, round: round}
		guard.probes[view.ProbeID] = probe
		round.slots = append(round.slots, probe)

		switch view.State {
		case ProbeHealthy:
			healthy++
			settled++
		case ProbeFaulty:
			faulty++
			settled++
		case ProbeLapsed:
			lapsed++
			settled++
		}
	}

	if round.healthy != healthy || round.faulty != faulty || round.lapsed != lapsed ||
		round.settled != settled || dto.Settled != settled {
		return nil, ErrBadLedger
	}
	return round, nil
}
