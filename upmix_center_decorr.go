package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering a layout, analysing the stereo pair and
// upmixing frames.
var (
	ErrBadConfig     = errors.New("invalid upmix configuration")
	ErrChannelLimit  = errors.New("target channel count exceeds limit")
	ErrNoLayout      = errors.New("no target layout registered")
	ErrFrameMismatch = errors.New("left and right channels differ in length")
	ErrBadSnapshot   = errors.New("malformed upmix snapshot")
)

// UpmixConfig carries the extraction thresholds, the decorrelation strength,
// the low frequency limits and the peak ceiling.
type UpmixConfig struct {
	SampleRate      int
	CenterThreshold float64
	DecorrStrength  float64
	LfeGainLimit    float64
	LfeLowPassHz    float64
	PeakCeiling     float64
	MaxChannels     int
	MaxTaps         int
	FadeFrames      int
}

// CorrelationState reports the stereo correlation and the centre decision.
type CorrelationState struct {
	Correlation float64
	CenterGain  float64
	Extract     bool
}

// UpmixFrame is the result of upmixing one stereo frame.
type UpmixFrame struct {
	Channels      [][]float64
	Center        []float64
	Surround      []float64
	Lfe           []float64
	Peak          float64
	Scale         float64
	LayoutVersion int
	Fade          int
}

// ChannelState describes one output channel of the target layout.
type ChannelState struct {
	Index  int
	Name   string
	Gain   float64
	Taps   int
	Active bool
}

// LayoutInfo identifies the registered target layout and its version.
type LayoutInfo struct {
	Name     string
	Channels int
	Version  int
}

// UpmixStats reports the running counters of the upmix chain.
type UpmixStats struct {
	Frames        int
	ExtractFrames int
	LayoutChanges int
	PeakLimited   int
	FadedFrames   int
	SkippedFrames int
}

// UpmixCenterDecorr owns the layout, the centre extraction decision, the
// surround decorrelators and the low frequency gain budget.
type UpmixCenterDecorr struct {
	cfg UpmixConfig
	mu  sync.Mutex
}

// NewUpmixCenterDecorr builds an upmix chain without a registered layout.
func NewUpmixCenterDecorr(cfg UpmixConfig) (*UpmixCenterDecorr, error) {
	return &UpmixCenterDecorr{cfg: cfg}, nil
}

// Config returns the configuration the chain was built with.
func (u *UpmixCenterDecorr) Config() UpmixConfig {
	return u.cfg
}

// SetLayout registers the target layout and bumps the layout version.
func (u *UpmixCenterDecorr) SetLayout(name string, channels int) (LayoutInfo, error) {
	return LayoutInfo{}, errNotImplemented
}

// Layout returns the registered layout and its version.
func (u *UpmixCenterDecorr) Layout() LayoutInfo {
	return LayoutInfo{}
}

// AnalyzeFrame estimates the stereo correlation and the centre decision.
func (u *UpmixCenterDecorr) AnalyzeFrame(left []float64, right []float64) (CorrelationState, error) {
	return CorrelationState{}, errNotImplemented
}

// ProcessFrame upmixes one stereo frame into the registered layout.
func (u *UpmixCenterDecorr) ProcessFrame(left []float64, right []float64) (UpmixFrame, error) {
	return UpmixFrame{}, errNotImplemented
}

// Channels returns every output channel in layout order.
func (u *UpmixCenterDecorr) Channels() []ChannelState {
	return nil
}

// CenterGain returns the centre extraction gain used by the last frame.
func (u *UpmixCenterDecorr) CenterGain() float64 {
	return 0
}

// SetDecorrelation updates the surround decorrelation strength.
func (u *UpmixCenterDecorr) SetDecorrelation(strength float64) error {
	return errNotImplemented
}

// FadeRemaining returns the fade frames left after a layout change.
func (u *UpmixCenterDecorr) FadeRemaining() int {
	return 0
}

// Peak returns the peak of the last upmixed frame before scaling.
func (u *UpmixCenterDecorr) Peak() float64 {
	return 0
}

// Snapshot exports the layout, channel gains and decorrelator state.
func (u *UpmixCenterDecorr) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole upmix state from a snapshot.
func (u *UpmixCenterDecorr) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the frame, extraction, layout and peak counters.
func (u *UpmixCenterDecorr) Stats() UpmixStats {
	return UpmixStats{}
}

// Reset clears the filter state and keeps the registered layout.
func (u *UpmixCenterDecorr) Reset() error {
	return errNotImplemented
}
