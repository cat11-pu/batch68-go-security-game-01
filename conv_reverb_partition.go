package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while loading impulses, convolving blocks and swapping
// impulse versions.
var (
	ErrBadConfig      = errors.New("invalid reverb configuration")
	ErrNoImpulse      = errors.New("no impulse loaded")
	ErrBlockSize      = errors.New("input block length does not match the block size")
	ErrVersionOrder   = errors.New("impulse version is older than the active version")
	ErrFenceNotPassed = errors.New("reference block fence has not passed")
	ErrBadSnapshot    = errors.New("malformed reverb snapshot")
)

// PartitionConfig carries the block size, the non-uniform partition plan and
// the crossfade length.
type PartitionConfig struct {
	BlockSize       int
	HeadPartitions  int
	HeadLength      int
	TailLength      int
	MaxPartitions   int
	MaxTaps         int
	CrossfadeBlocks int
}

// ImpulseSpec is one impulse response version handed to the convolver.
type ImpulseSpec struct {
	Samples []float64
	Version int
}

// PartitionInfo describes one frequency domain partition.
type PartitionInfo struct {
	Index   int
	Start   int
	Length  int
	Version int
	Taps    int
}

// ConvReport summarises one load, block or crossfade step.
type ConvReport struct {
	Block              int
	Outputs            int
	Version            int
	Crossfading        bool
	CrossfadeRemaining int
	Released           bool
	Underrun           bool
	Truncated          int
}

// ConvState exposes the active version, the phase and the crossfade state.
type ConvState struct {
	Version            int
	Partitions         int
	Phase              int
	Crossfading        bool
	CrossfadeRemaining int
	Overlap            int
	Underruns          int
}

// ConvStats reports the running counters of the convolver.
type ConvStats struct {
	Blocks             int
	Loads              int
	Crossfades         int
	Releases           int
	Underruns          int
	Truncations        int
	ReleasedPartitions int
}

// ConvReverbPartition owns the partition table, the convolution state and the
// impulse swap state.
type ConvReverbPartition struct {
	cfg PartitionConfig
	mu  sync.Mutex
}

// NewConvReverbPartition builds a convolver without an impulse.
func NewConvReverbPartition(cfg PartitionConfig) (*ConvReverbPartition, error) {
	return &ConvReverbPartition{cfg: cfg}, nil
}

// Config returns the configuration the convolver was built with.
func (c *ConvReverbPartition) Config() PartitionConfig {
	return c.cfg
}

// LoadImpulse installs an impulse version and builds its non-uniform
// partitions.
func (c *ConvReverbPartition) LoadImpulse(spec ImpulseSpec) (ConvReport, error) {
	return ConvReport{}, errNotImplemented
}

// ProcessBlock convolves one input block and returns the aligned output.
func (c *ConvReverbPartition) ProcessBlock(input []float64) ([]float64, ConvReport, error) {
	return nil, ConvReport{}, errNotImplemented
}

// Partitions returns the partition table in ascending partition order.
func (c *ConvReverbPartition) Partitions() []PartitionInfo {
	return nil
}

// State returns the active version, phase and crossfade state.
func (c *ConvReverbPartition) State() ConvState {
	return ConvState{}
}

// AdvanceCrossfade advances the version crossfade by one block.
func (c *ConvReverbPartition) AdvanceCrossfade() (ConvReport, error) {
	return ConvReport{}, errNotImplemented
}

// Underrun marks one missing input block; silence is padded and the phase is
// kept.
func (c *ConvReverbPartition) Underrun() error {
	return errNotImplemented
}

// Phase returns the current partition phase in blocks.
func (c *ConvReverbPartition) Phase() int {
	return 0
}

// OutputAlignment returns the sample offset between input and output.
func (c *ConvReverbPartition) OutputAlignment() int {
	return 0
}

// ReleaseVersion frees one superseded impulse version once the fence passed.
func (c *ConvReverbPartition) ReleaseVersion(version int) error {
	return errNotImplemented
}

// Reset clears the convolution state but keeps the configuration.
func (c *ConvReverbPartition) Reset() error {
	return errNotImplemented
}

// Snapshot exports the partition table, phase, overlap and counters.
func (c *ConvReverbPartition) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole convolver state from a snapshot.
func (c *ConvReverbPartition) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the block, load, crossfade, release and truncation counters.
func (c *ConvReverbPartition) Stats() ConvStats {
	return ConvStats{}
}
