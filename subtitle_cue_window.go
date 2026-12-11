package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

// Errors reported by the subtitle timeline composer.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrTrackExists     = errors.New("track already added")
	ErrTrackMissing    = errors.New("track not found")
	ErrTrackCap        = errors.New("track capacity exhausted")
	ErrTrackNotEmpty   = errors.New("track still holds cues")
	ErrCueExists       = errors.New("cue already added")
	ErrCueMissing      = errors.New("cue not found on the track")
	ErrCueCap          = errors.New("cue capacity exhausted")
	ErrCueOverlap      = errors.New("cue overlaps another cue on the same track")
	ErrStaleRevision   = errors.New("cue revision is stale")
	ErrFrameOutOfRange = errors.New("frame outside the timeline")
	ErrLayerCap        = errors.New("layer outside the timeline limit")
	ErrVisibleCap      = errors.New("visible cue capacity exceeded")
	ErrBadTimeline     = errors.New("malformed subtitle timeline")
)

// TimelineLimits bounds one subtitle timeline composer.
type TimelineLimits struct {
	MaxTracks          int
	MaxLayers          int
	MaxCues            int
	MaxFrames          int
	MaxVisible         int
	MaxComparePerFrame int
}

// TrackView is the externally visible state of one subtitle track.
type TrackView struct {
	TrackID  string
	Layer    int
	Priority int
	Cues     int
	Muted    bool
}

// CueView is the externally visible state of one subtitle cue.
type CueView struct {
	TrackID    string
	CueID      string
	StartFrame int
	EndFrame   int
	Revision   uint64
}

// FrameView is the composition of one timeline frame.
type FrameView struct {
	Frame    int
	Visible  []CueView
	Count    int
	Changed  int
	Compared int
}

// ComposeStats counts the activity of one composer.
type ComposeStats struct {
	Tracks      int
	Cues        int
	AddedTracks int64
	AddedCues   int64
	Removed     int64
	Moved       int64
	Trimmed     int64
	Composes    int64
	Seeks       int64
	Mutes       int64
	Rejected    int64
	Compares    int64
}

// trackEntry keeps one track and the cue records ordered by start frame and
// cue identifier. Same-track windows are always disjoint half-open intervals
// [StartFrame, EndFrame).
type trackEntry struct {
	view  TrackView
	order []*cueEntry
}

// cueEntry keeps one cue and its current revision.
type cueEntry struct {
	view CueView
}

// SubtitleTimelineComposer composes subtitle cues from several tracks at a
// playhead frame. Every frame synthesis is a full rebuild from the current
// index, so moving the playhead backwards is equivalent to moving it forwards.
type SubtitleTimelineComposer struct {
	limits TimelineLimits

	mu         sync.Mutex
	playhead   int
	trackOrder []*trackEntry
	layerOrder []*trackEntry
	tracks     map[string]*trackEntry
	cues       map[string]*cueEntry
	visible    []CueView
	stats      ComposeStats
}

const timelineEncodingKind = "gsb/batch69-go-game-subtitle-cue-window"
const timelineEncodingVersion = 1

// NewSubtitleTimelineComposer builds an empty composer at frame zero.
func NewSubtitleTimelineComposer(limits TimelineLimits) *SubtitleTimelineComposer {
	return &SubtitleTimelineComposer{
		limits: limits,
		tracks: make(map[string]*trackEntry),
		cues:   make(map[string]*cueEntry),
	}
}

func validateLimits(limits TimelineLimits) error {
	if limits.MaxTracks <= 0 || limits.MaxLayers <= 0 || limits.MaxCues <= 0 ||
		limits.MaxFrames <= 0 || limits.MaxVisible <= 0 || limits.MaxComparePerFrame <= 0 {
		return ErrInvalidArgument
	}
	return nil
}

// rejectLocked records one rejected editing request. The caller must hold c.mu.
func (c *SubtitleTimelineComposer) rejectLocked(err error) error {
	c.stats.Rejected++
	return err
}

// ApplyLimits replaces the bounds of the composer. A rejected replacement
// leaves the previous bounds in force.
func (c *SubtitleTimelineComposer) ApplyLimits(limits TimelineLimits) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := validateLimits(limits); err != nil {
		return c.rejectLocked(err)
	}
	c.limits = limits
	return nil
}

// Limits returns the bounds the composer was built with.
func (c *SubtitleTimelineComposer) Limits() TimelineLimits {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.limits
}

// Stats reports the counters of the composer.
func (c *SubtitleTimelineComposer) Stats() ComposeStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	stats := c.stats
	stats.Tracks = len(c.trackOrder)
	stats.Cues = len(c.cues)
	return stats
}

func insertTrackSorted(order []*trackEntry, entry *trackEntry) []*trackEntry {
	pos := sort.Search(len(order), func(i int) bool {
		return order[i].view.TrackID > entry.view.TrackID
	})
	order = append(order, nil)
	copy(order[pos+1:], order[pos:len(order)-1])
	order[pos] = entry
	return order
}

func removeTrackFromOrder(order []*trackEntry, target *trackEntry) []*trackEntry {
	for i, entry := range order {
		if entry == target {
			return append(order[:i], order[i+1:]...)
		}
	}
	return order
}

// layerTrackLess orders tracks for composition: layer ascending, then priority
// descending, then track identifier ascending as the deterministic tie break.
func layerTrackLess(left, right *trackEntry) bool {
	if left.view.Layer != right.view.Layer {
		return left.view.Layer < right.view.Layer
	}
	if left.view.Priority != right.view.Priority {
		return left.view.Priority > right.view.Priority
	}
	return left.view.TrackID < right.view.TrackID
}

func insertLayerSorted(order []*trackEntry, entry *trackEntry) []*trackEntry {
	pos := sort.Search(len(order), func(i int) bool {
		return layerTrackLess(entry, order[i])
	})
	order = append(order, nil)
	copy(order[pos+1:], order[pos:len(order)-1])
	order[pos] = entry
	return order
}

// insertCueSorted inserts a cue keeping the order by (start frame, cue id).
func insertCueSorted(track *trackEntry, cue *cueEntry) {
	pos := sort.Search(len(track.order), func(i int) bool {
		current := track.order[i].view
		return current.StartFrame > cue.view.StartFrame ||
			(current.StartFrame == cue.view.StartFrame && current.CueID > cue.view.CueID)
	})
	track.order = append(track.order, nil)
	copy(track.order[pos+1:], track.order[pos:len(track.order)-1])
	track.order[pos] = cue
}

func sortCueOrder(track *trackEntry) {
	sort.Slice(track.order, func(i, j int) bool {
		left := track.order[i].view
		right := track.order[j].view
		if left.StartFrame != right.StartFrame {
			return left.StartFrame < right.StartFrame
		}
		return left.CueID < right.CueID
	})
}

// trackOverlapsLocked reports whether [startFrame, endFrame) overlaps a stored
// cue on the track other than excludeCueID. The disjoint-window invariant
// means only the neighbours around the sorted insertion point can overlap.
func trackOverlapsLocked(track *trackEntry, startFrame, endFrame int, excludeCueID string) bool {
	pos := sort.Search(len(track.order), func(i int) bool {
		return track.order[i].view.StartFrame >= startFrame
	})
	for _, index := range []int{pos - 1, pos} {
		if index < 0 || index >= len(track.order) {
			continue
		}
		other := track.order[index].view
		if other.CueID == excludeCueID {
			continue
		}
		if startFrame < other.EndFrame && other.StartFrame < endFrame {
			return true
		}
	}
	return false
}

// AddTrack adds one subtitle track on a layer with a composition priority.
func (c *SubtitleTimelineComposer) AddTrack(id string, layer, priority int) (TrackView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if id == "" {
		return TrackView{}, c.rejectLocked(ErrInvalidArgument)
	}
	if _, exists := c.tracks[id]; exists {
		return TrackView{}, c.rejectLocked(ErrTrackExists)
	}
	if layer < 0 || layer >= c.limits.MaxLayers {
		return TrackView{}, c.rejectLocked(ErrLayerCap)
	}
	if len(c.trackOrder) >= c.limits.MaxTracks {
		return TrackView{}, c.rejectLocked(ErrTrackCap)
	}
	entry := &trackEntry{view: TrackView{
		TrackID:  id,
		Layer:    layer,
		Priority: priority,
	}}
	c.tracks[id] = entry
	c.trackOrder = insertTrackSorted(c.trackOrder, entry)
	c.layerOrder = insertLayerSorted(c.layerOrder, entry)
	c.stats.AddedTracks++
	return entry.view, nil
}

// RemoveTrack removes one empty subtitle track.
func (c *SubtitleTimelineComposer) RemoveTrack(id string) (TrackView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.tracks[id]
	if !ok {
		return TrackView{}, c.rejectLocked(ErrTrackMissing)
	}
	if len(entry.order) != 0 || entry.view.Cues != 0 {
		return TrackView{}, c.rejectLocked(ErrTrackNotEmpty)
	}
	view := entry.view
	delete(c.tracks, id)
	c.trackOrder = removeTrackFromOrder(c.trackOrder, entry)
	c.layerOrder = removeTrackFromOrder(c.layerOrder, entry)
	c.stats.Removed++
	return view, nil
}

// TrackInfo returns the public view of one track.
func (c *SubtitleTimelineComposer) TrackInfo(id string) (TrackView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.tracks[id]
	if !ok {
		return TrackView{}, false
	}
	return entry.view, true
}

// ListTracks returns every track in identifier order.
func (c *SubtitleTimelineComposer) ListTracks() []TrackView {
	c.mu.Lock()
	defer c.mu.Unlock()
	list := make([]TrackView, 0, len(c.trackOrder))
	for _, entry := range c.trackOrder {
		list = append(list, entry.view)
	}
	return list
}

// AddCue adds one cue to a track with an explicit frame window. Every check
// runs before any state is touched, so a rejected request leaves no
// placeholder behind.
func (c *SubtitleTimelineComposer) AddCue(trackID, cueID string, startFrame, endFrame int) (CueView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if trackID == "" || cueID == "" {
		return CueView{}, c.rejectLocked(ErrInvalidArgument)
	}
	track, ok := c.tracks[trackID]
	if !ok {
		return CueView{}, c.rejectLocked(ErrTrackMissing)
	}
	if _, exists := c.cues[cueID]; exists {
		return CueView{}, c.rejectLocked(ErrCueExists)
	}
	if startFrame < 0 || endFrame <= startFrame {
		return CueView{}, c.rejectLocked(ErrInvalidArgument)
	}
	if endFrame > c.limits.MaxFrames {
		return CueView{}, c.rejectLocked(ErrFrameOutOfRange)
	}
	if len(c.cues) >= c.limits.MaxCues {
		return CueView{}, c.rejectLocked(ErrCueCap)
	}
	if trackOverlapsLocked(track, startFrame, endFrame, "") {
		return CueView{}, c.rejectLocked(ErrCueOverlap)
	}
	cue := &cueEntry{view: CueView{
		TrackID:    track.view.TrackID,
		CueID:      cueID,
		StartFrame: startFrame,
		EndFrame:   endFrame,
		Revision:   1,
	}}
	c.cues[cueID] = cue
	insertCueSorted(track, cue)
	track.view.Cues = len(track.order)
	c.stats.AddedCues++
	return cue.view, nil
}

// RemoveCue removes one cue from its track.
func (c *SubtitleTimelineComposer) RemoveCue(trackID, cueID string) (CueView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	track, ok := c.tracks[trackID]
	if !ok {
		return CueView{}, c.rejectLocked(ErrTrackMissing)
	}
	cue, ok := c.cues[cueID]
	if !ok || cue.view.TrackID != trackID {
		return CueView{}, c.rejectLocked(ErrCueMissing)
	}
	view := cue.view
	delete(c.cues, cueID)
	for i, entry := range track.order {
		if entry == cue {
			track.order = append(track.order[:i], track.order[i+1:]...)
			break
		}
	}
	track.view.Cues = len(track.order)
	c.stats.Removed++
	return view, nil
}

// CueInfo returns the public view of one cue on a track.
func (c *SubtitleTimelineComposer) CueInfo(trackID, cueID string) (CueView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cue, ok := c.cues[cueID]
	if !ok || cue.view.TrackID != trackID {
		return CueView{}, false
	}
	return cue.view, true
}

// CuesOnTrack returns every cue of one track ordered by start frame and
// identifier.
func (c *SubtitleTimelineComposer) CuesOnTrack(trackID string) ([]CueView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	track, ok := c.tracks[trackID]
	if !ok {
		return nil, ErrTrackMissing
	}
	list := make([]CueView, 0, len(track.order))
	for _, cue := range track.order {
		list = append(list, cue.view)
	}
	return list, nil
}

// MuteTrack mutes or unmutes one track so it is skipped by composition.
func (c *SubtitleTimelineComposer) MuteTrack(trackID string, muted bool) (TrackView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	track, ok := c.tracks[trackID]
	if !ok {
		return TrackView{}, c.rejectLocked(ErrTrackMissing)
	}
	track.view.Muted = muted
	c.stats.Mutes++
	return track.view, nil
}

// timelineDTO is the deterministic opaque payload encoding.
type timelineDTO struct {
	Kind     string         `json:"kind"`
	Version  int            `json:"version"`
	Limits   TimelineLimits `json:"limits"`
	Playhead int            `json:"playhead"`
	Stats    ComposeStats   `json:"stats"`
	Tracks   []trackDTO     `json:"tracks"`
	Cues     []cueDTO       `json:"cues"`
}

type trackDTO struct {
	ID       string `json:"id"`
	Layer    int    `json:"layer"`
	Priority int    `json:"priority"`
	Muted    bool   `json:"muted"`
}

type cueDTO struct {
	TrackID    string `json:"trackId"`
	ID         string `json:"id"`
	StartFrame int    `json:"startFrame"`
	EndFrame   int    `json:"endFrame"`
	Revision   uint64 `json:"revision"`
}

type loadedTimeline struct {
	limits     TimelineLimits
	playhead   int
	stats      ComposeStats
	tracks     map[string]*trackEntry
	trackOrder []*trackEntry
	layerOrder []*trackEntry
	cues       map[string]*cueEntry
	visible    []CueView
}

// ExportTimeline exports the tracks, cues, playhead, visibility and counters
// as an opaque byte string. The encoding is not part of the API contract.
func (c *SubtitleTimelineComposer) ExportTimeline() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	dto := timelineDTO{
		Kind:     timelineEncodingKind,
		Version:  timelineEncodingVersion,
		Limits:   c.limits,
		Playhead: c.playhead,
		Stats:    c.stats,
		Tracks:   make([]trackDTO, 0, len(c.trackOrder)),
		Cues:     make([]cueDTO, 0, len(c.cues)),
	}
	dto.Stats.Tracks = len(c.trackOrder)
	dto.Stats.Cues = len(c.cues)
	for _, track := range c.trackOrder {
		dto.Tracks = append(dto.Tracks, trackDTO{
			ID:       track.view.TrackID,
			Layer:    track.view.Layer,
			Priority: track.view.Priority,
			Muted:    track.view.Muted,
		})
		for _, cue := range track.order {
			dto.Cues = append(dto.Cues, cueDTO{
				TrackID:    cue.view.TrackID,
				ID:         cue.view.CueID,
				StartFrame: cue.view.StartFrame,
				EndFrame:   cue.view.EndFrame,
				Revision:   cue.view.Revision,
			})
		}
	}
	data, err := json.Marshal(&dto)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// decodeTimeline validates the complete payload and builds a candidate state
// without touching the live composer.
func decodeTimeline(data []byte) (*loadedTimeline, error) {
	var dto timelineDTO
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&dto); err != nil {
		return nil, ErrBadTimeline
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, ErrBadTimeline
	}
	if dto.Kind != timelineEncodingKind || dto.Version != timelineEncodingVersion {
		return nil, ErrBadTimeline
	}
	if err := validateLimits(dto.Limits); err != nil {
		return nil, ErrBadTimeline
	}
	if dto.Playhead < 0 || dto.Playhead > dto.Limits.MaxFrames {
		return nil, ErrBadTimeline
	}
	if len(dto.Tracks) > dto.Limits.MaxTracks || len(dto.Cues) > dto.Limits.MaxCues {
		return nil, ErrBadTimeline
	}
	for _, value := range []int64{
		dto.Stats.AddedTracks, dto.Stats.AddedCues, dto.Stats.Removed, dto.Stats.Moved,
		dto.Stats.Trimmed, dto.Stats.Composes, dto.Stats.Seeks, dto.Stats.Mutes,
		dto.Stats.Rejected, dto.Stats.Compares,
	} {
		if value < 0 {
			return nil, ErrBadTimeline
		}
	}

	tracks := make(map[string]*trackEntry, len(dto.Tracks))
	trackOrder := make([]*trackEntry, 0, len(dto.Tracks))
	for _, trackDTO := range dto.Tracks {
		if trackDTO.ID == "" {
			return nil, ErrBadTimeline
		}
		if _, duplicate := tracks[trackDTO.ID]; duplicate {
			return nil, ErrBadTimeline
		}
		if trackDTO.Layer < 0 || trackDTO.Layer >= dto.Limits.MaxLayers {
			return nil, ErrBadTimeline
		}
		entry := &trackEntry{view: TrackView{
			TrackID:  trackDTO.ID,
			Layer:    trackDTO.Layer,
			Priority: trackDTO.Priority,
			Muted:    trackDTO.Muted,
		}}
		tracks[trackDTO.ID] = entry
		trackOrder = append(trackOrder, entry)
	}
	sort.Slice(trackOrder, func(i, j int) bool {
		return trackOrder[i].view.TrackID < trackOrder[j].view.TrackID
	})
	layerOrder := append(make([]*trackEntry, 0, len(trackOrder)), trackOrder...)
	sort.Slice(layerOrder, func(i, j int) bool {
		return layerTrackLess(layerOrder[i], layerOrder[j])
	})

	cues := make(map[string]*cueEntry, len(dto.Cues))
	for _, cueDTO := range dto.Cues {
		if cueDTO.ID == "" || cueDTO.TrackID == "" {
			return nil, ErrBadTimeline
		}
		track, ok := tracks[cueDTO.TrackID]
		if !ok {
			return nil, ErrBadTimeline
		}
		if _, duplicate := cues[cueDTO.ID]; duplicate {
			return nil, ErrBadTimeline
		}
		if cueDTO.Revision < 1 {
			return nil, ErrBadTimeline
		}
		if cueDTO.StartFrame < 0 || cueDTO.EndFrame <= cueDTO.StartFrame ||
			cueDTO.EndFrame > dto.Limits.MaxFrames {
			return nil, ErrBadTimeline
		}
		cue := &cueEntry{view: CueView{
			TrackID:    track.view.TrackID,
			CueID:      cueDTO.ID,
			StartFrame: cueDTO.StartFrame,
			EndFrame:   cueDTO.EndFrame,
			Revision:   cueDTO.Revision,
		}}
		cues[cueDTO.ID] = cue
		track.order = append(track.order, cue)
	}

	for _, track := range trackOrder {
		sortCueOrder(track)
		track.view.Cues = len(track.order)
		for i := 0; i+1 < len(track.order); i++ {
			previous := track.order[i].view
			next := track.order[i+1].view
			if previous.EndFrame > next.StartFrame {
				return nil, ErrBadTimeline
			}
		}
	}

	if dto.Stats.Tracks != len(trackOrder) || dto.Stats.Cues != len(cues) {
		return nil, ErrBadTimeline
	}

	view, _, err := composeLocked(layerOrder, dto.Limits, dto.Playhead, nil)
	if err != nil {
		return nil, ErrBadTimeline
	}

	return &loadedTimeline{
		limits:     dto.Limits,
		playhead:   dto.Playhead,
		stats:      dto.Stats,
		tracks:     tracks,
		trackOrder: trackOrder,
		layerOrder: layerOrder,
		cues:       cues,
		visible:    view.Visible,
	}, nil
}

// LoadTimeline replaces the whole composer with an opaque export after
// validating the complete payload. A malformed payload leaves the composer
// untouched.
func (c *SubtitleTimelineComposer) LoadTimeline(data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	loaded, err := decodeTimeline(data)
	if err != nil {
		return err
	}
	c.limits = loaded.limits
	c.playhead = loaded.playhead
	c.stats = loaded.stats
	c.stats.Tracks = len(loaded.trackOrder)
	c.stats.Cues = len(loaded.cues)
	c.tracks = loaded.tracks
	c.trackOrder = loaded.trackOrder
	c.layerOrder = loaded.layerOrder
	c.cues = loaded.cues
	c.visible = loaded.visible
	return nil
}
