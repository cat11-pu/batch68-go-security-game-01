package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported by the exposure ramp ledger.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrShotExists      = errors.New("shot already open")
	ErrShotMissing     = errors.New("shot not open")
	ErrShotCap         = errors.New("shot capacity exhausted")
	ErrPercentile      = errors.New("percentile outside the meter band")
	ErrBandRange       = errors.New("luminance band outside the meter band")
	ErrBandRepeated    = errors.New("band already recorded for this frame")
	ErrStaleMeter      = errors.New("meter frame is not newer than the watermark")
	ErrPhase           = errors.New("shot phase does not allow the action")
	ErrTrimRange       = errors.New("exposure trim outside the configured range")
	ErrHoldExpired     = errors.New("ramp hold window exhausted")
	ErrBadLedger       = errors.New("malformed exposure ledger")
)

const (
	StageMetering = "metering"
	StageArmed    = "armed"
	StageRamping  = "ramping"
	StageSettled  = "settled"
)

// NeutralRatePPM is the adaptation rate of a freshly opened shot. One neutral
// step moves one tenth of the armed trim distance.
const NeutralRatePPM = 100000

const ppmScale = 1_000_000

type RampLimits struct {
	MaxShots          int
	MaxBand           int
	MinTrimx100       int
	MaxTrimx100       int
	HoldSteps         int
	MaxComparePerRamp int
}

type ShotView struct {
	ShotID            string
	Generation        uint64
	Percentile        int
	Bands             int
	Stage             string
	MeterFrame        uint64
	CurrentTrimx100   int
	TargetTrimx100    int
	CommittedTrimx100 int
	RatePPM           int
	HoldSteps         int
	RampSteps         int
}

type MeterReading struct {
	ShotID string
	Frame  uint64
	Band   int
	Weight int
	Bands  int
	Total  int
	Stage  string
}

type RampStep struct {
	ShotID          string
	Step            int
	CurrentTrimx100 int
	TargetTrimx100  int
	Delta           int
	Stage           string
	Compared        int
}

type RampStats struct {
	Shots    int
	Opens    int
	Closes   int
	Feeds    int64
	Arms     int64
	Steps    int64
	Commits  int64
	Aborts   int64
	Sweeps   int64
	Rejected int64
	Compares int64
}

type ExposureRampLedger struct {
	limits RampLimits
	mu     sync.Mutex
	seq    uint64
	shots  map[string]*shotEntry
	stats  RampStats
}

type shotEntry struct {
	view      ShotView
	bands     map[int]int
	bandTotal int
	committed int
	last      MeterReading
}

type rampSnapshot struct {
	Limits RampLimits
	Seq    uint64
	Shots  []shotSnapshot
	Stats  RampStats
}

type shotSnapshot struct {
	View       ShotView
	Bands      []bandSnapshot
	Committed  int
	LastFrame  uint64
	LastBand   int
	LastWeight int
}

type bandSnapshot struct {
	Band   int
	Weight int
}

func NewExposureRampLedger(limits RampLimits) *ExposureRampLedger {
	return &ExposureRampLedger{limits: limits, seq: 1, shots: make(map[string]*shotEntry)}
}

func (l *ExposureRampLedger) ApplyLimits(limits RampLimits) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validRampLimits(limits) {
		l.stats.Rejected++
		return ErrInvalidArgument
	}
	l.limits = limits
	return nil
}

func (l *ExposureRampLedger) Limits() RampLimits {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.limits
}

func (l *ExposureRampLedger) PendingRamps() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	pending := 0
	for _, shot := range l.shots {
		if shot.view.Stage == StageArmed || shot.view.Stage == StageRamping {
			pending++
		}
	}
	return pending
}

func (l *ExposureRampLedger) OpenShot(id string, percentile int) (ShotView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if id == "" {
		l.stats.Rejected++
		return ShotView{}, ErrInvalidArgument
	}
	if !validMeterPercentile(percentile) {
		l.stats.Rejected++
		return ShotView{}, ErrPercentile
	}
	if _, exists := l.shots[id]; exists {
		l.stats.Rejected++
		return ShotView{}, ErrShotExists
	}
	if l.limits.MaxShots <= 0 || l.stats.Shots >= l.limits.MaxShots {
		l.stats.Rejected++
		return ShotView{}, ErrShotCap
	}

	generation := l.seq
	l.seq++
	view := ShotView{
		ShotID:     id,
		Generation: generation,
		Percentile: percentile,
		Stage:      StageMetering,
		RatePPM:    NeutralRatePPM,
		HoldSteps:  l.limits.HoldSteps,
	}
	l.shots[id] = &shotEntry{view: view}
	l.stats.Shots++
	l.stats.Opens++
	return view, nil
}

func (l *ExposureRampLedger) CloseShot(id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.shots[id]; !ok {
		l.stats.Rejected++
		return ErrShotMissing
	}
	delete(l.shots, id)
	l.stats.Shots--
	l.stats.Closes++
	return nil
}

func (l *ExposureRampLedger) ShotInfo(id string) (ShotView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	shot, ok := l.shots[id]
	if !ok {
		return ShotView{}, false
	}
	return shot.view, true
}

func (l *ExposureRampLedger) ListShots() []ShotView {
	l.mu.Lock()
	defer l.mu.Unlock()
	views := make([]ShotView, 0, len(l.shots))
	for _, shot := range l.shots {
		views = append(views, shot.view)
	}
	sort.Slice(views, func(i, j int) bool { return views[i].ShotID < views[j].ShotID })
	return views
}

func (l *ExposureRampLedger) FeedMeter(id string, frame uint64, band, weight int) (MeterReading, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	shot, ok := l.shots[id]
	if !ok {
		return MeterReading{}, ErrShotMissing
	}
	if shot.view.Stage != StageMetering {
		l.stats.Rejected++
		return MeterReading{}, ErrPhase
	}
	if frame < shot.view.MeterFrame {
		l.stats.Rejected++
		return MeterReading{}, ErrStaleMeter
	}
	if band < 0 || band >= l.limits.MaxBand {
		l.stats.Rejected++
		return MeterReading{}, ErrBandRange
	}
	if weight <= 0 {
		l.stats.Rejected++
		return MeterReading{}, ErrInvalidArgument
	}

	if frame > shot.view.MeterFrame {
		shot.bands = make(map[int]int, 1)
		shot.bandTotal = 0
		shot.view.MeterFrame = frame
		shot.view.Bands = 0
	} else if shot.bands == nil {
		shot.bands = make(map[int]int, 1)
	}
	if _, repeated := shot.bands[band]; repeated {
		l.stats.Rejected++
		return MeterReading{}, ErrBandRepeated
	}

	shot.bands[band] = weight
	shot.bandTotal += weight
	shot.view.Bands = len(shot.bands)
	reading := MeterReading{
		ShotID: id, Frame: frame, Band: band, Weight: weight,
		Bands: shot.view.Bands, Total: shot.bandTotal, Stage: StageMetering,
	}
	shot.last = reading
	l.stats.Feeds++
	return reading, nil
}

func (l *ExposureRampLedger) ArmTrim(id string, evx100 int) (ShotView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	shot, ok := l.shots[id]
	if !ok {
		l.stats.Rejected++
		return ShotView{}, ErrShotMissing
	}
	if evx100 < l.limits.MinTrimx100 || evx100 > l.limits.MaxTrimx100 {
		l.stats.Rejected++
		return ShotView{}, ErrTrimRange
	}
	if shot.view.Stage != StageMetering {
		l.stats.Rejected++
		return ShotView{}, ErrPhase
	}
	shot.view.TargetTrimx100 = evx100
	shot.view.Stage = StageArmed
	shot.view.RampSteps = 0
	l.stats.Arms++
	return shot.view, nil
}

func (l *ExposureRampLedger) AdvanceRamp(id string, steps int) (RampStep, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if steps <= 0 {
		l.stats.Rejected++
		return RampStep{}, ErrInvalidArgument
	}
	shot, ok := l.shots[id]
	if !ok {
		l.stats.Rejected++
		return RampStep{}, ErrShotMissing
	}
	if shot.view.Stage != StageArmed && shot.view.Stage != StageRamping {
		l.stats.Rejected++
		return RampStep{}, ErrPhase
	}
	if shot.view.RampSteps+steps > shot.view.HoldSteps {
		l.stats.Rejected++
		return RampStep{}, ErrHoldExpired
	}

	compared := 1
	if compared > l.limits.MaxComparePerRamp {
		compared = l.limits.MaxComparePerRamp
	}
	l.stats.Compares += int64(compared)

	startCurrent := shot.view.CurrentTrimx100
	for i := 0; i < steps; i++ {
		advanceOneStepLocked(shot)
		shot.view.RampSteps++
		l.stats.Steps++
	}
	shot.view.Stage = StageRamping

	return RampStep{
		ShotID: id, Step: shot.view.RampSteps,
		CurrentTrimx100: shot.view.CurrentTrimx100,
		TargetTrimx100:  shot.view.TargetTrimx100,
		Delta:           shot.view.CurrentTrimx100 - startCurrent,
		Stage:           shot.view.Stage, Compared: compared,
	}, nil
}

func (l *ExposureRampLedger) CommitTrim(id string) (ShotView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	shot, ok := l.shots[id]
	if !ok {
		l.stats.Rejected++
		return ShotView{}, ErrShotMissing
	}
	if shot.view.Stage != StageArmed && shot.view.Stage != StageRamping {
		l.stats.Rejected++
		return ShotView{}, ErrPhase
	}
	shot.committed = shot.view.CurrentTrimx100
	shot.view.CommittedTrimx100 = shot.committed
	shot.view.Stage = StageSettled
	l.stats.Commits++
	return shot.view, nil
}

func (l *ExposureRampLedger) AbortTrim(id string) (ShotView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	shot, ok := l.shots[id]
	if !ok {
		l.stats.Rejected++
		return ShotView{}, ErrShotMissing
	}
	if shot.view.Stage != StageArmed && shot.view.Stage != StageRamping && shot.view.Stage != StageSettled {
		l.stats.Rejected++
		return ShotView{}, ErrPhase
	}
	resetRampToCommittedLocked(shot)
	l.stats.Aborts++
	return shot.view, nil
}

func (l *ExposureRampLedger) SetHoldSteps(id string, steps int) (ShotView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	shot, ok := l.shots[id]
	if !ok {
		l.stats.Rejected++
		return ShotView{}, ErrShotMissing
	}
	if steps <= 0 {
		l.stats.Rejected++
		return ShotView{}, ErrInvalidArgument
	}
	shot.view.HoldSteps = steps
	return shot.view, nil
}

func (l *ExposureRampLedger) HoldSteps(id string) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	shot, ok := l.shots[id]
	if !ok {
		return 0, false
	}
	return shot.view.HoldSteps, true
}

func (l *ExposureRampLedger) SetRampRate(id string, ratePPM int) (ShotView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	shot, ok := l.shots[id]
	if !ok {
		l.stats.Rejected++
		return ShotView{}, ErrShotMissing
	}
	if ratePPM <= 0 {
		l.stats.Rejected++
		return ShotView{}, ErrInvalidArgument
	}
	shot.view.RatePPM = ratePPM
	return shot.view, nil
}

func (l *ExposureRampLedger) RampRate(id string) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	shot, ok := l.shots[id]
	if !ok {
		return 0, false
	}
	return shot.view.RatePPM, true
}

func (l *ExposureRampLedger) TrimTarget(id string) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	shot, ok := l.shots[id]
	if !ok {
		return 0, false
	}
	return shot.view.TargetTrimx100, true
}

func (l *ExposureRampLedger) CurrentTrim(id string) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	shot, ok := l.shots[id]
	if !ok {
		return 0, false
	}
	return shot.view.CurrentTrimx100, true
}

func (l *ExposureRampLedger) MeterFrame(id string) (uint64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	shot, ok := l.shots[id]
	if !ok {
		return 0, false
	}
	return shot.view.MeterFrame, true
}

func (l *ExposureRampLedger) Percentile(id string) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	shot, ok := l.shots[id]
	if !ok {
		return 0, false
	}
	return shot.view.Percentile, true
}

func (l *ExposureRampLedger) SweepHolds() (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	swept := 0
	for _, shot := range l.shots {
		if (shot.view.Stage != StageArmed && shot.view.Stage != StageRamping) ||
			shot.view.RampSteps < shot.view.HoldSteps {
			continue
		}
		resetRampToCommittedLocked(shot)
		swept++
	}
	l.stats.Sweeps += int64(swept)
	return swept, nil
}

func (l *ExposureRampLedger) Stats() RampStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats
}

func (l *ExposureRampLedger) FreezeLedger() ([]byte, error) {
	l.mu.Lock()
	snap := rampSnapshot{Limits: l.limits, Seq: l.seq, Shots: make([]shotSnapshot, 0, len(l.shots)), Stats: l.stats}
	for _, shot := range l.shots {
		bands := make([]bandSnapshot, 0, len(shot.bands))
		for band, weight := range shot.bands {
			bands = append(bands, bandSnapshot{Band: band, Weight: weight})
		}
		sort.Slice(bands, func(i, j int) bool { return bands[i].Band < bands[j].Band })
		snap.Shots = append(snap.Shots, shotSnapshot{
			View: shot.view, Bands: bands, Committed: shot.committed,
			LastFrame: shot.last.Frame, LastBand: shot.last.Band, LastWeight: shot.last.Weight,
		})
	}
	l.mu.Unlock()
	sort.Slice(snap.Shots, func(i, j int) bool { return snap.Shots[i].View.ShotID < snap.Shots[j].View.ShotID })
	return marshalRampSnapshot(snap)
}

func (l *ExposureRampLedger) ThawLedger(data []byte) error {
	snap, err := unmarshalRampSnapshot(data)
	if err != nil {
		return ErrBadLedger
	}
	rebuilt, err := rebuildRampLedger(snap)
	if err != nil {
		return ErrBadLedger
	}
	l.mu.Lock()
	l.limits = snap.Limits
	l.seq = snap.Seq
	l.shots = rebuilt
	l.stats = snap.Stats
	l.mu.Unlock()
	return nil
}

func unmarshalRampSnapshot(data []byte) (rampSnapshot, error) {
	var snap rampSnapshot
	if len(data) == 0 {
		return snap, errors.New("empty ledger payload")
	}
	if err := json.Unmarshal(data, &snap); err != nil {
		return snap, err
	}
	return snap, nil
}

func rebuildRampLedger(snap rampSnapshot) (map[string]*shotEntry, error) {
	if !validRampLimits(snap.Limits) || snap.Seq == 0 {
		return nil, errors.New("invalid ledger bounds or sequence")
	}
	if snap.Stats.Shots != len(snap.Shots) || snap.Stats.Opens < 0 || snap.Stats.Closes < 0 ||
		snap.Stats.Opens < snap.Stats.Shots || snap.Stats.Closes > snap.Stats.Opens ||
		snap.Stats.Rejected < 0 || snap.Stats.Feeds < 0 ||
		snap.Stats.Arms < 0 || snap.Stats.Steps < 0 || snap.Stats.Commits < 0 || snap.Stats.Aborts < 0 ||
		snap.Stats.Sweeps < 0 || snap.Stats.Compares < 0 || len(snap.Shots) > snap.Limits.MaxShots {
		return nil, errors.New("inconsistent ledger statistics or capacity")
	}

	shots := make(map[string]*shotEntry, len(snap.Shots))
	for _, frozen := range snap.Shots {
		view := frozen.View
		if view.ShotID == "" {
			return nil, errors.New("empty frozen shot id")
		}
		if _, exists := shots[view.ShotID]; exists {
			return nil, errors.New("duplicate frozen shot")
		}
		if !validMeterPercentile(view.Percentile) {
			return nil, errors.New("invalid frozen percentile")
		}
		if view.Stage != StageMetering && view.Stage != StageArmed && view.Stage != StageRamping && view.Stage != StageSettled {
			return nil, errors.New("invalid frozen stage")
		}
		if view.Generation == 0 || view.RatePPM <= 0 || view.HoldSteps <= 0 || view.RampSteps < 0 || view.RampSteps > view.HoldSteps {
			return nil, errors.New("invalid frozen ramp window")
		}
		if !withinTrimRange(view.CurrentTrimx100, snap.Limits) || !withinTrimRange(view.TargetTrimx100, snap.Limits) ||
			!withinTrimRange(view.CommittedTrimx100, snap.Limits) || !withinTrimRange(frozen.Committed, snap.Limits) ||
			view.CommittedTrimx100 != frozen.Committed {
			return nil, errors.New("frozen trim outside configured range")
		}
		if view.Bands != len(frozen.Bands) {
			return nil, errors.New("band count does not match frozen bands")
		}
		if len(frozen.Bands) == 0 && (view.MeterFrame != 0 || frozen.LastFrame != 0 || frozen.LastBand != 0 || frozen.LastWeight != 0) {
			return nil, errors.New("empty band set has meter watermark")
		}
		if len(frozen.Bands) > 0 && (view.MeterFrame == 0 || view.MeterFrame != frozen.LastFrame) {
			return nil, errors.New("meter watermark does not match last reading")
		}
		if view.Stage == StageSettled && view.CurrentTrimx100 != view.CommittedTrimx100 {
			return nil, errors.New("settled shot commit does not match current trim")
		}
		if view.Stage == StageMetering && (view.CurrentTrimx100 != view.CommittedTrimx100 ||
			view.TargetTrimx100 != view.CommittedTrimx100 || view.RampSteps != 0) {
			return nil, errors.New("metering shot has an open ramp")
		}

		bands := make(map[int]int, len(frozen.Bands))
		total := 0
		for _, band := range frozen.Bands {
			if band.Band < 0 || band.Band >= snap.Limits.MaxBand || band.Weight <= 0 {
				return nil, errors.New("invalid frozen band")
			}
			if _, duplicate := bands[band.Band]; duplicate {
				return nil, errors.New("duplicate frozen band")
			}
			bands[band.Band] = band.Weight
			total += band.Weight
		}
		if len(frozen.Bands) > 0 {
			weight, ok := bands[frozen.LastBand]
			if frozen.LastBand < 0 || frozen.LastBand >= snap.Limits.MaxBand || frozen.LastWeight <= 0 ||
				!ok || weight != frozen.LastWeight {
				return nil, errors.New("last reading is not part of frozen bands")
			}
		}

		shots[view.ShotID] = &shotEntry{
			view:      view,
			bands:     bands,
			bandTotal: total,
			committed: frozen.Committed,
			last: MeterReading{
				ShotID: view.ShotID, Frame: frozen.LastFrame, Band: frozen.LastBand,
				Weight: frozen.LastWeight, Bands: len(bands), Total: total, Stage: view.Stage,
			},
		}
	}
	return shots, nil
}

func advanceOneStepLocked(shot *shotEntry) {
	distance := shot.view.TargetTrimx100 - shot.view.CurrentTrimx100
	if distance == 0 {
		return
	}
	absoluteDistance := distance
	if absoluteDistance < 0 {
		absoluteDistance = -absoluteDistance
	}
	move := int(int64(absoluteDistance) * int64(shot.view.RatePPM) / ppmScale)
	if move <= 0 {
		move = 1
	}
	if move > absoluteDistance {
		move = absoluteDistance
	}
	if distance > 0 {
		shot.view.CurrentTrimx100 += move
	} else {
		shot.view.CurrentTrimx100 -= move
	}
}

func resetRampToCommittedLocked(shot *shotEntry) {
	shot.view.CurrentTrimx100 = shot.committed
	shot.view.CommittedTrimx100 = shot.committed
	shot.view.TargetTrimx100 = shot.committed
	shot.view.RampSteps = 0
	shot.view.Stage = StageMetering
}

func validMeterPercentile(percentile int) bool {
	if percentile <= 0 || percentile > 100 || percentile%10 != 0 {
		return false
	}
	return true
}

func withinTrimRange(value int, limits RampLimits) bool {
	return value >= limits.MinTrimx100 && value <= limits.MaxTrimx100
}

func marshalRampSnapshot(snap rampSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

func validRampLimits(limits RampLimits) bool {
	return limits.MaxShots > 0 && limits.MaxBand > 0 &&
		limits.MinTrimx100 < limits.MaxTrimx100 && limits.HoldSteps > 0 &&
		limits.MaxComparePerRamp > 0
}
