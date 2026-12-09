package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors reported by the rating pool.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrPlayerExists    = errors.New("player already registered")
	ErrPlayerMissing   = errors.New("player not registered")
	ErrPoolFull        = errors.New("rating segment is full")
	ErrNoOpponent      = errors.New("no eligible opponent")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// Reasons recorded on pairing results.
const (
	ReasonPaired = "paired"
	ReasonNoPeer = "no-opponent"
)

// ArenaConfig bounds one rating pool.
type ArenaConfig struct {
	SegmentCount       int
	SegmentWidth       int
	MaxRatingGap       int
	MaxComparisons     int
	MaxQueuePerSegment int
}

// ArenaTicket is the placement handed back when a player joins the pool.
type ArenaTicket struct {
	PlayerID string
	Rating   int
	Segment  int
	Epoch    uint64
}

// ArenaBout is the outcome of one pairing attempt.
type ArenaBout struct {
	Seeker   string
	Opponent string
	Segment  int
	// Comparisons is the number of opponent ratings compared during the scan.
	Comparisons int
	Epoch       uint64
}

// ReseatReport describes one redistribution of the pool across segments.
type ReseatReport struct {
	Epoch    uint64
	Segments int
	Players  int
	Moved    int
}

// ArenaStanding is the externally visible state of one player.
type ArenaStanding struct {
	PlayerID string
	Rating   int
	Segment  int
	Queued   bool
	Epoch    uint64
}

// ArenaSegment is the externally visible state of one rating segment.
type ArenaSegment struct {
	Index     int
	Low       int
	High      int
	Occupancy int
	Epoch     uint64
}

// ArenaStats counts the activity of one rating pool.
type ArenaStats struct {
	Epoch       uint64
	Admitted    int
	Dropped     int
	Paired      int
	Reseated    int
	QueueDepth  int
	Comparisons int
}

// ArenaRatingPool places players into rating segments and pairs them up.
type ArenaRatingPool struct {
	cfg      ArenaConfig
	mu       sync.Mutex
	epoch    uint64
	seq      uint64
	players  map[string]*arenaEntry
	segments []*arenaSegment
	stats    ArenaStats
}

// arenaEntry is one player and the state that is not part of the public view.
type arenaEntry struct {
	playerID  string
	rating    int
	segment   int
	joinedSeq uint64
	queued    bool
}

// arenaSegment is one rating band, its queue order and the scan position.
type arenaSegment struct {
	index  int
	low    int
	high   int
	order  []string
	cursor int
}

// NewArenaRatingPool builds an empty pool with the given bounds.
func NewArenaRatingPool(cfg ArenaConfig) *ArenaRatingPool {
	return &ArenaRatingPool{
		cfg:      cfg,
		epoch:    1,
		players:  make(map[string]*arenaEntry),
		segments: buildSegments(cfg.SegmentCount, cfg.SegmentWidth),
	}
}

func buildSegments(count, width int) []*arenaSegment {
	if count < 0 {
		count = 0
	}
	segments := make([]*arenaSegment, count)
	for i := 0; i < count; i++ {
		segments[i] = &arenaSegment{
			index: i,
			low:   i * width,
			high:  (i+1)*width - 1,
		}
	}
	return segments
}

// segmentFor maps a rating onto a segment index, clamped to the layout.
func (p *ArenaRatingPool) segmentFor(rating int) int {
	if len(p.segments) == 0 || p.cfg.SegmentWidth <= 0 {
		return -1
	}
	idx := rating / p.cfg.SegmentWidth
	if idx >= len(p.segments) {
		idx = len(p.segments) - 1
	}
	return idx
}

// Config returns the bounds the pool was built with.
func (p *ArenaRatingPool) Config() ArenaConfig {
	return p.cfg
}

// AdmitPlayer places one player into the rating segment for its rating.
func (p *ArenaRatingPool) AdmitPlayer(playerID string, rating int) (ArenaTicket, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if playerID == "" || rating < 0 {
		return ArenaTicket{}, ErrInvalidArgument
	}
	if len(p.segments) == 0 || rating >= len(p.segments)*p.cfg.SegmentWidth {
		return ArenaTicket{}, ErrInvalidArgument
	}
	if _, exists := p.players[playerID]; exists {
		return ArenaTicket{}, ErrPlayerExists
	}
	idx := p.segmentFor(rating)
	if idx < 0 {
		return ArenaTicket{}, ErrInvalidArgument
	}
	seg := p.segments[idx]
	if p.cfg.MaxQueuePerSegment > 0 && len(seg.order) >= p.cfg.MaxQueuePerSegment {
		return ArenaTicket{}, ErrPoolFull
	}

	p.seq++
	entry := &arenaEntry{
		playerID:  playerID,
		rating:    rating,
		segment:   idx,
		joinedSeq: p.seq,
		queued:    true,
	}
	p.players[playerID] = entry
	seg.order = append(seg.order, playerID)
	p.stats.Admitted++
	p.stats.QueueDepth++
	return ArenaTicket{PlayerID: playerID, Rating: rating, Segment: idx, Epoch: p.epoch}, nil
}

// removeFromSegment removes id from the segment queue, keeping the scan
// cursor pointed at the same logical candidate. Returns the removed index.
func removeFromSegment(seg *arenaSegment, id string) int {
	idx := -1
	for i, cur := range seg.order {
		if cur == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return -1
	}
	seg.order = append(seg.order[:idx], seg.order[idx+1:]...)
	if idx < seg.cursor {
		seg.cursor--
	}
	if len(seg.order) == 0 {
		seg.cursor = 0
	} else if seg.cursor >= len(seg.order) {
		seg.cursor = 0
	}
	return idx
}

// DropPlayer removes one player from the pool and its segment queue.
func (p *ArenaRatingPool) DropPlayer(playerID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	entry, exists := p.players[playerID]
	if !exists {
		return ErrPlayerMissing
	}
	if entry.queued && entry.segment >= 0 && entry.segment < len(p.segments) {
		removeFromSegment(p.segments[entry.segment], playerID)
		p.stats.QueueDepth--
	}
	delete(p.players, playerID)
	p.stats.Dropped++
	return nil
}

// PairUp pairs the seeker with an eligible opponent from its rating segment.
func (p *ArenaRatingPool) PairUp(seekerID string) (ArenaBout, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	seeker, exists := p.players[seekerID]
	if !exists || !seeker.queued {
		return ArenaBout{}, ErrPlayerMissing
	}
	seg := p.segments[seeker.segment]
	n := len(seg.order)
	budget := p.cfg.MaxComparisons
	if budget <= 0 || budget > n {
		budget = n
	}

	bout := ArenaBout{Seeker: seekerID, Segment: seeker.segment, Epoch: p.epoch}
	comparisons := 0
	scanned := 0
	matchedIdx := -1
	for i := 0; i < n && comparisons < budget; i++ {
		idx := (seg.cursor + i) % n
		candID := seg.order[idx]
		scanned = i + 1
		if candID == seekerID {
			continue
		}
		cand := p.players[candID]
		if cand == nil || !cand.queued {
			continue
		}
		comparisons++
		gap := cand.rating - seeker.rating
		if gap < 0 {
			gap = -gap
		}
		if gap <= p.cfg.MaxRatingGap {
			matchedIdx = idx
			break
		}
	}
	p.stats.Comparisons += comparisons
	bout.Comparisons = comparisons

	if matchedIdx < 0 {
		if n > 0 {
			seg.cursor = (seg.cursor + scanned) % n
		}
		return bout, ErrNoOpponent
	}

	opponentID := seg.order[matchedIdx]
	opponent := p.players[opponentID]
	seeker.queued = false
	opponent.queued = false
	removeFromSegment(seg, seekerID)
	removeFromSegment(seg, opponentID)
	p.stats.Paired++
	p.stats.QueueDepth -= 2
	bout.Opponent = opponentID
	return bout, nil
}

// ReseatBuckets redistributes every queued player across a new segment count.
func (p *ArenaRatingPool) ReseatBuckets(segmentCount int) (ReseatReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if segmentCount <= 0 {
		return ReseatReport{}, ErrInvalidArgument
	}

	queued := make([]*arenaEntry, 0, len(p.players))
	for _, entry := range p.players {
		if entry.queued {
			queued = append(queued, entry)
		}
	}
	sort.Slice(queued, func(i, j int) bool { return queued[i].joinedSeq < queued[j].joinedSeq })

	p.segments = buildSegments(segmentCount, p.cfg.SegmentWidth)
	p.cfg.SegmentCount = segmentCount
	p.epoch++

	report := ReseatReport{Epoch: p.epoch, Segments: segmentCount, Players: len(queued)}
	for _, entry := range queued {
		idx := p.segmentFor(entry.rating)
		if idx != entry.segment {
			report.Moved++
		}
		entry.segment = idx
		p.segments[idx].order = append(p.segments[idx].order, entry.playerID)
	}
	for _, entry := range p.players {
		if !entry.queued {
			entry.segment = p.segmentFor(entry.rating)
		}
	}
	p.stats.Reseated++
	return report, nil
}

// PlayerStanding reports the public view of one player.
func (p *ArenaRatingPool) PlayerStanding(playerID string) (ArenaStanding, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	entry, exists := p.players[playerID]
	if !exists {
		return ArenaStanding{}, false
	}
	return ArenaStanding{
		PlayerID: entry.playerID,
		Rating:   entry.rating,
		Segment:  entry.segment,
		Queued:   entry.queued,
		Epoch:    p.epoch,
	}, true
}

// SegmentInfo reports the public view of one rating segment.
func (p *ArenaRatingPool) SegmentInfo(index int) (ArenaSegment, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if index < 0 || index >= len(p.segments) {
		return ArenaSegment{}, false
	}
	seg := p.segments[index]
	return ArenaSegment{
		Index:     seg.index,
		Low:       seg.low,
		High:      seg.high,
		Occupancy: len(seg.order),
		Epoch:     p.epoch,
	}, true
}

// LayoutEpoch returns the current segment layout epoch.
func (p *ArenaRatingPool) LayoutEpoch() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.epoch
}

// PoolStats reports the counters of the pool.
func (p *ArenaRatingPool) PoolStats() ArenaStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	stats := p.stats
	stats.Epoch = p.epoch
	return stats
}

// snapshotPlayer is the serialized form of one pool entry.
type snapshotPlayer struct {
	PlayerID  string `json:"playerId"`
	Rating    int    `json:"rating"`
	Segment   int    `json:"segment"`
	JoinedSeq uint64 `json:"joinedSeq"`
	Queued    bool   `json:"queued"`
}

// snapshotSegment is the serialized form of one rating segment.
type snapshotSegment struct {
	Index int      `json:"index"`
	Low   int      `json:"low"`
	High  int      `json:"high"`
	Order []string `json:"order"`
}

// poolSnapshot is the serialized form of the whole pool.
type poolSnapshot struct {
	Config   ArenaConfig       `json:"config"`
	Epoch    uint64            `json:"epoch"`
	Seq      uint64            `json:"seq"`
	Stats    ArenaStats        `json:"stats"`
	Players  []snapshotPlayer  `json:"players"`
	Segments []snapshotSegment `json:"segments"`
}

// Snapshot exports segments, queue order, standings and counters.
func (p *ArenaRatingPool) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	snap := poolSnapshot{
		Config:   p.cfg,
		Epoch:    p.epoch,
		Seq:      p.seq,
		Stats:    p.stats,
		Players:  make([]snapshotPlayer, 0, len(p.players)),
		Segments: make([]snapshotSegment, 0, len(p.segments)),
	}
	for _, entry := range p.players {
		snap.Players = append(snap.Players, snapshotPlayer{
			PlayerID:  entry.playerID,
			Rating:    entry.rating,
			Segment:   entry.segment,
			JoinedSeq: entry.joinedSeq,
			Queued:    entry.queued,
		})
	}
	sort.Slice(snap.Players, func(i, j int) bool { return snap.Players[i].JoinedSeq < snap.Players[j].JoinedSeq })
	for _, seg := range p.segments {
		order := make([]string, len(seg.order))
		copy(order, seg.order)
		snap.Segments = append(snap.Segments, snapshotSegment{
			Index: seg.index,
			Low:   seg.low,
			High:  seg.high,
			Order: order,
		})
	}
	return json.Marshal(snap)
}

// Restore replaces the whole pool state with a snapshot.
func (p *ArenaRatingPool) Restore(data []byte) error {
	var snap poolSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Config.SegmentCount < 0 || snap.Config.SegmentWidth <= 0 {
		return ErrBadSnapshot
	}
	if len(snap.Segments) != snap.Config.SegmentCount {
		return ErrBadSnapshot
	}

	players := make(map[string]*arenaEntry, len(snap.Players))
	for _, sp := range snap.Players {
		if sp.PlayerID == "" {
			return ErrBadSnapshot
		}
		if _, dup := players[sp.PlayerID]; dup {
			return ErrBadSnapshot
		}
		if sp.Segment < 0 || sp.Segment >= len(snap.Segments) {
			return ErrBadSnapshot
		}
		players[sp.PlayerID] = &arenaEntry{
			playerID:  sp.PlayerID,
			rating:    sp.Rating,
			segment:   sp.Segment,
			joinedSeq: sp.JoinedSeq,
			queued:    sp.Queued,
		}
	}

	segments := make([]*arenaSegment, len(snap.Segments))
	for i, ss := range snap.Segments {
		if ss.Index != i {
			return ErrBadSnapshot
		}
		seg := &arenaSegment{index: ss.Index, low: ss.Low, high: ss.High}
		for _, id := range ss.Order {
			entry, ok := players[id]
			if !ok || !entry.queued || entry.segment != i {
				return ErrBadSnapshot
			}
			seg.order = append(seg.order, id)
		}
		segments[i] = seg
	}
	for _, entry := range players {
		if entry.queued {
			found := false
			for _, id := range segments[entry.segment].order {
				if id == entry.playerID {
					found = true
					break
				}
			}
			if !found {
				return ErrBadSnapshot
			}
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg = snap.Config
	p.epoch = snap.Epoch
	p.seq = snap.Seq
	p.players = players
	p.segments = segments
	p.stats = snap.Stats
	return nil
}
