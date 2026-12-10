package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
)

const (
	snapshotMagic   = "GSB-GUILD-WAR-ROSTER-SNAPSHOT-1"
	snapshotVersion = 1
)

type snapshotRow struct {
	War      string `json:"war"`
	Player   string `json:"player"`
	Seat     int32  `json:"seat"`
	Power    int32  `json:"power"`
	At       int64  `json:"at"`
	Revision uint64 `json:"revision"`
}

type snapshotWar struct {
	Spec     WarSpec       `json:"spec"`
	Locked   bool          `json:"locked"`
	Closed   bool          `json:"closed"`
	Revision uint64        `json:"revision"`
	Rows     []snapshotRow `json:"rows"`
}

type snapshotEvent struct {
	Revision uint64 `json:"revision"`
	Kind     string `json:"kind"`
	War      string `json:"war"`
	Player   string `json:"player"`
	Live     bool   `json:"live"`
}

type snapshotPayload struct {
	Version    int              `json:"version"`
	Generation uint64           `json:"generation"`
	WarOrder   []string         `json:"warOrder"`
	Wars       []snapshotWar    `json:"wars"`
	Events     []snapshotEvent  `json:"events"`
	Segments   int              `json:"segments"`
	LastFold   CompactionReport `json:"lastFold"`
	Stats      RosterStats      `json:"stats"`
}

// Validate checks the internal consistency of the roster.
func (r *WarRoster) Validate() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.validateLocked()
}

func (r *WarRoster) validateLocked() error {
	if !validRosterConfig(r.cfg) {
		return fmt.Errorf("%w: invalid config", ErrRosterInvariant)
	}
	if len(r.warOrder) != len(r.wars) {
		return fmt.Errorf("%w: war order length %d disagrees with war table %d",
			ErrRosterInvariant, len(r.warOrder), len(r.wars))
	}

	orderedWars := make(map[string]struct{}, len(r.warOrder))
	for _, warID := range r.warOrder {
		if _, duplicate := orderedWars[warID]; duplicate {
			return fmt.Errorf("%w: duplicate war order entry %q", ErrRosterInvariant, warID)
		}
		orderedWars[warID] = struct{}{}
		war, ok := r.wars[warID]
		if !ok {
			return fmt.Errorf("%w: war order references unknown war %q", ErrRosterInvariant, warID)
		}
		if err := validateWarLocked(r.generation, r.cfg, war); err != nil {
			return err
		}
	}
	for warID := range r.wars {
		if _, ok := orderedWars[warID]; !ok {
			return fmt.Errorf("%w: war %q missing from order", ErrRosterInvariant, warID)
		}
	}

	for _, event := range r.events {
		if event.kind == "" || event.war == "" {
			return fmt.Errorf("%w: material line has empty kind or war", ErrRosterInvariant)
		}
		if _, ok := r.wars[event.war]; !ok {
			return fmt.Errorf("%w: material line references unknown war %q", ErrRosterInvariant, event.war)
		}
		if event.revision > r.generation {
			return fmt.Errorf("%w: material revision %d exceeds generation %d",
				ErrRosterInvariant, event.revision, r.generation)
		}
	}
	if r.lastFold.Revision > r.generation {
		return fmt.Errorf("%w: compaction revision %d exceeds generation %d",
			ErrRosterInvariant, r.lastFold.Revision, r.generation)
	}
	return nil
}

func validateWarLocked(generation uint64, cfg RosterConfig, war *warRecord) error {
	if war == nil || war.spec.ID == "" {
		return fmt.Errorf("%w: empty war record", ErrRosterInvariant)
	}
	if war.spec.Seats <= 0 || war.spec.Members <= 0 || war.spec.Members > war.spec.Seats {
		return fmt.Errorf("%w: war %q has invalid spec %+v", ErrRosterInvariant, war.spec.ID, war.spec)
	}
	if int64(war.spec.Seats) > int64(cfg.MaxSeats) {
		return fmt.Errorf("%w: war %q exceeds MaxSeats", ErrRosterInvariant, war.spec.ID)
	}
	if len(war.seats) != int(war.spec.Seats) {
		return fmt.Errorf("%w: war %q seat slice length %d disagrees with spec %d",
			ErrRosterInvariant, war.spec.ID, len(war.seats), war.spec.Seats)
	}
	if war.revision > generation {
		return fmt.Errorf("%w: war %q revision %d exceeds generation %d",
			ErrRosterInvariant, war.spec.ID, war.revision, generation)
	}
	if war.free == nil || len(war.free.pos) != int(war.spec.Seats) {
		return fmt.Errorf("%w: war %q free-seat index is incomplete", ErrRosterInvariant, war.spec.ID)
	}

	occupied := 0
	players := make(map[string]int32, len(war.players))
	for seat, row := range war.seats {
		if row == nil {
			continue
		}
		occupied++
		if row.war != war.spec.ID || row.seat != int32(seat) {
			return fmt.Errorf("%w: seat %d row identity is broken", ErrRosterInvariant, seat)
		}
		if row.revision > generation {
			return fmt.Errorf("%w: seat %d revision exceeds generation", ErrRosterInvariant, seat)
		}
		if war.players[row.player] != row {
			return fmt.Errorf("%w: player index for %q at seat %d is broken", ErrRosterInvariant, row.player, seat)
		}
		if previous, exists := players[row.player]; exists {
			return fmt.Errorf("%w: player %q occupies seats %d and %d",
				ErrRosterInvariant, row.player, previous, row.seat)
		}
		players[row.player] = row.seat
	}
	if len(war.players) != occupied {
		return fmt.Errorf("%w: war %q player map %d disagrees with occupied seats %d",
			ErrRosterInvariant, war.spec.ID, len(war.players), occupied)
	}
	for player, row := range war.players {
		if row == nil || row.player != player || row.war != war.spec.ID {
			return fmt.Errorf("%w: player map entry %q is broken", ErrRosterInvariant, player)
		}
		if row.seat < 0 || int(row.seat) >= len(war.seats) || war.seats[row.seat] != row {
			return fmt.Errorf("%w: player %q points to missing seat %d", ErrRosterInvariant, player, row.seat)
		}
	}

	freeSeen := make(map[int32]struct{}, len(war.free.seats))
	for index, seat := range war.free.seats {
		if seat < 0 || int(seat) >= len(war.seats) {
			return fmt.Errorf("%w: free heap contains out-of-range seat %d", ErrRosterInvariant, seat)
		}
		if war.seats[seat] != nil {
			return fmt.Errorf("%w: free heap marks occupied seat %d as free", ErrRosterInvariant, seat)
		}
		if war.free.pos[seat] != index {
			return fmt.Errorf("%w: free heap position for seat %d is stale", ErrRosterInvariant, seat)
		}
		if index > 0 {
			parent := (index - 1) / 2
			if war.free.seats[parent] > seat {
				return fmt.Errorf("%w: free heap ordering is broken at %d", ErrRosterInvariant, index)
			}
		}
		if _, duplicate := freeSeen[seat]; duplicate {
			return fmt.Errorf("%w: free heap contains duplicate seat %d", ErrRosterInvariant, seat)
		}
		freeSeen[seat] = struct{}{}
	}
	if len(war.free.seats)+occupied != int(war.spec.Seats) {
		return fmt.Errorf("%w: war %q free %d plus occupied %d disagrees with seats %d",
			ErrRosterInvariant, war.spec.ID, len(war.free.seats), occupied, war.spec.Seats)
	}
	for seat := range war.seats {
		if war.seats[seat] == nil {
			if _, ok := freeSeen[int32(seat)]; !ok {
				return fmt.Errorf("%w: empty seat %d is missing from free index", ErrRosterInvariant, seat)
			}
		}
	}
	return nil
}

// Snapshot exports the roster as opaque, checksummed bytes.
func (r *WarRoster) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	payload := snapshotPayload{
		Version:    snapshotVersion,
		Generation: r.generation,
		WarOrder:   append([]string(nil), r.warOrder...),
		Wars:       make([]snapshotWar, 0, len(r.warOrder)),
		Events:     make([]snapshotEvent, 0, len(r.events)),
		Segments:   r.segments,
		LastFold:   r.lastFold,
		Stats:      r.currentStatsLocked(),
	}

	for _, warID := range r.warOrder {
		war := r.wars[warID]
		snapshotWar := snapshotWar{
			Spec:     war.spec,
			Locked:   war.locked,
			Closed:   war.closed,
			Revision: war.revision,
			Rows:     make([]snapshotRow, 0, len(war.players)),
		}
		for _, row := range war.seats {
			if row == nil {
				continue
			}
			snapshotWar.Rows = append(snapshotWar.Rows, snapshotRow{
				War:      row.war,
				Player:   row.player,
				Seat:     row.seat,
				Power:    row.power,
				At:       row.at,
				Revision: row.revision,
			})
		}
		payload.Wars = append(payload.Wars, snapshotWar)
	}

	for _, event := range r.events {
		payload.Events = append(payload.Events, snapshotEvent{
			Revision: event.revision,
			Kind:     event.kind,
			War:      event.war,
			Player:   event.player,
			Live:     event.live,
		})
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(encoded)
	data := make([]byte, 0, len(snapshotMagic)+8+len(encoded)+sha256.Size)
	data = append(data, snapshotMagic...)
	var lengthBytes [8]byte
	binary.LittleEndian.PutUint64(lengthBytes[:], uint64(len(encoded)))
	data = append(data, lengthBytes[:]...)
	data = append(data, encoded...)
	data = append(data, digest[:]...)
	return data, nil
}

func decodeSnapshot(data []byte) (*snapshotPayload, error) {
	headerSize := len(snapshotMagic) + 8 + sha256.Size
	if len(data) < headerSize || string(data[:len(snapshotMagic)]) != snapshotMagic {
		return nil, ErrRosterSnapshot
	}
	offset := len(snapshotMagic)
	payloadLength := binary.LittleEndian.Uint64(data[offset : offset+8])
	offset += 8
	if payloadLength > uint64(len(data)-offset-sha256.Size) {
		return nil, ErrRosterSnapshot
	}
	payloadEnd := offset + int(payloadLength)
	if payloadEnd+sha256.Size != len(data) {
		return nil, ErrRosterSnapshot
	}
	encoded := data[offset:payloadEnd]
	digest := sha256.Sum256(encoded)
	if !bytes.Equal(digest[:], data[payloadEnd:]) {
		return nil, ErrRosterSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(encoded, &payload); err != nil || payload.Version != snapshotVersion {
		return nil, ErrRosterSnapshot
	}
	return &payload, nil
}

func buildSnapshotCandidate(payload *snapshotPayload, cfg RosterConfig) (*WarRoster, error) {
	if payload == nil || payload.Version != snapshotVersion || len(payload.WarOrder) != len(payload.Wars) {
		return nil, ErrRosterSnapshot
	}
	candidate := &WarRoster{
		cfg:        cfg,
		generation: payload.Generation,
		warOrder:   append([]string(nil), payload.WarOrder...),
		wars:       make(map[string]*warRecord, len(payload.Wars)),
		events:     make([]rosterEvent, 0, len(payload.Events)),
		segments:   payload.Segments,
		lastFold:   payload.LastFold,
	}

	ordered := make(map[string]struct{}, len(payload.WarOrder))
	for _, warID := range payload.WarOrder {
		if warID == "" {
			return nil, ErrRosterSnapshot
		}
		if _, duplicate := ordered[warID]; duplicate {
			return nil, ErrRosterSnapshot
		}
		ordered[warID] = struct{}{}
	}

	for _, snapshotWar := range payload.Wars {
		spec := snapshotWar.Spec
		if spec.ID == "" || spec.Seats <= 0 || spec.Members <= 0 || spec.Members > spec.Seats {
			return nil, ErrRosterSnapshot
		}
		if _, orderedID := ordered[spec.ID]; !orderedID {
			return nil, ErrRosterSnapshot
		}
		if int64(spec.Seats) > int64(cfg.MaxSeats) || len(candidate.warOrder) > cfg.MaxWars {
			return nil, ErrRosterSnapshot
		}
		if _, exists := candidate.wars[spec.ID]; exists {
			return nil, ErrRosterSnapshot
		}

		war := &warRecord{
			spec:     spec,
			locked:   snapshotWar.Locked,
			closed:   snapshotWar.Closed,
			revision: snapshotWar.Revision,
			seats:    make([]*seatRow, spec.Seats),
			players:  make(map[string]*seatRow, spec.Members),
			free:     newFreeSeatHeap(spec.Seats),
		}
		for _, snapshotRow := range snapshotWar.Rows {
			if snapshotRow.War != spec.ID || snapshotRow.Player == "" ||
				snapshotRow.Seat < 0 || int(snapshotRow.Seat) >= len(war.seats) ||
				snapshotRow.Revision > payload.Generation {
				return nil, ErrRosterSnapshot
			}
			if war.seats[snapshotRow.Seat] != nil {
				return nil, ErrRosterSnapshot
			}
			if _, exists := war.players[snapshotRow.Player]; exists {
				return nil, ErrRosterSnapshot
			}
			row := &seatRow{
				war:      spec.ID,
				player:   snapshotRow.Player,
				seat:     snapshotRow.Seat,
				power:    snapshotRow.Power,
				at:       snapshotRow.At,
				revision: snapshotRow.Revision,
			}
			war.seats[row.seat] = row
			war.players[row.player] = row
			war.free.occupy(row.seat)
		}
		if len(war.players) > int(spec.Members) || war.revision > payload.Generation {
			return nil, ErrRosterSnapshot
		}
		candidate.wars[spec.ID] = war
	}

	for _, event := range payload.Events {
		if event.Kind == "" || event.War == "" || event.Revision > payload.Generation {
			return nil, ErrRosterSnapshot
		}
		if _, ok := candidate.wars[event.War]; !ok {
			return nil, ErrRosterSnapshot
		}
		candidate.events = append(candidate.events, rosterEvent{
			revision: event.Revision,
			kind:     event.Kind,
			war:      event.War,
			player:   event.Player,
			live:     event.Live,
		})
	}
	if payload.LastFold.Revision > payload.Generation {
		return nil, ErrRosterSnapshot
	}
	return candidate, nil
}

// Restore replaces the whole roster with one exported earlier. A malformed
// payload leaves the current roster untouched; the target keeps its config.
func (r *WarRoster) Restore(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	payload, err := decodeSnapshot(data)
	if err != nil {
		r.stats.Rejected++
		return ErrRosterSnapshot
	}
	candidate, err := buildSnapshotCandidate(payload, r.cfg)
	if err != nil {
		r.stats.Rejected++
		return ErrRosterSnapshot
	}
	if err := candidate.Validate(); err != nil {
		r.stats.Rejected++
		return ErrRosterSnapshot
	}

	r.generation = candidate.generation
	r.warOrder = candidate.warOrder
	r.wars = candidate.wars
	r.events = candidate.events
	r.segments = candidate.segments
	r.lastFold = candidate.lastFold
	r.stats = payload.Stats
	r.stats.Restores++
	return nil
}
