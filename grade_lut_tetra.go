package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering stages, installing tables and evaluating
// the grading chain.
var (
	ErrInvalidConfig = errors.New("invalid grade config")
	ErrInvalidStage  = errors.New("invalid stage spec")
	ErrStageExists   = errors.New("stage already registered")
	ErrUnknownStage  = errors.New("unknown stage")
	ErrInvalidTable  = errors.New("invalid lookup table")
	ErrTableMissing  = errors.New("lookup table missing")
	ErrBadSnapshot   = errors.New("malformed grade snapshot")
)

// GradeConfig carries the frame limits and default table sizes.
type GradeConfig struct {
	MaxActiveStages    int
	MaxLookupsPerFrame int
	ShapeSize          int
	CubeSize           int
}

// StageSpec describes one grading stage of the chain.
type StageSpec struct {
	Name       string
	ShapeTable string
	CubeTable  string
	Weight     float64
	MaskID     string
	Enabled    bool
	Order      int
}

// TableSpec is one shape or cube lookup table with its version.
type TableSpec struct {
	ID        string
	Version   uint32
	Size      int
	DomainMin float64
	DomainMax float64
	Values    []float64
}

// MaskSpec is one low-resolution blend mask.
type MaskSpec struct {
	ID     string
	Size   int
	Values []float64
}

// GradeColor is the graded color of one sample.
type GradeColor struct {
	R          float64
	G          float64
	B          float64
	OutOfRange bool
	Bypassed   int
}

// FramePlan is the resolved ordered stage list of one frame.
type FramePlan struct {
	Stages       []string
	Bypassed     []string
	Skipped      []string
	Truncated    []string
	VersionPairs int
}

// TetResult is one tetrahedral interpolation result.
type TetResult struct {
	Stage    string
	Vertices [4]int
	Weights  [4]float64
	Color    GradeColor
}

// GradeStats reports lifetime counters.
type GradeStats struct {
	Evaluations    int
	StagesApplied  int
	Bypassed       int
	Clamped        int
	Truncated      int
	Lookups        int
	MaskRejections int
}

// GradeLutTetra owns stages, lookup tables, masks and the per-frame plan.
type GradeLutTetra struct {
	cfg GradeConfig
	mu  sync.Mutex
}

// NewGradeLutTetra builds a grading chain with the given limits.
func NewGradeLutTetra(cfg GradeConfig) *GradeLutTetra {
	return &GradeLutTetra{cfg: cfg}
}

// Config returns the limits the chain was built with.
func (g *GradeLutTetra) Config() GradeConfig {
	return g.cfg
}

// RegisterStage validates and installs one stage.
func (g *GradeLutTetra) RegisterStage(spec StageSpec) error {
	return errNotImplemented
}

// Stage returns one registered stage.
func (g *GradeLutTetra) Stage(name string) (StageSpec, bool) {
	return StageSpec{}, false
}

// SetShapeTable installs a one-dimensional shaping table.
func (g *GradeLutTetra) SetShapeTable(id string, version uint32, size int, values []float64) error {
	return errNotImplemented
}

// SetCubeTable installs a three-dimensional color table.
func (g *GradeLutTetra) SetCubeTable(id string, version uint32, size int, values []float64) error {
	return errNotImplemented
}

// ShapeTable returns one installed shaping table.
func (g *GradeLutTetra) ShapeTable(id string) (TableSpec, bool) {
	return TableSpec{}, false
}

// CubeTable returns one installed color table.
func (g *GradeLutTetra) CubeTable(id string) (TableSpec, bool) {
	return TableSpec{}, false
}

// SetMask installs or replaces one blend mask.
func (g *GradeLutTetra) SetMask(spec MaskSpec) error {
	return errNotImplemented
}

// PlanFrame resolves stage order, truncation and shape/cube version pairs.
func (g *GradeLutTetra) PlanFrame() (FramePlan, error) {
	return FramePlan{}, errNotImplemented
}

// Evaluate runs the grading chain for one sample.
func (g *GradeLutTetra) Evaluate(r, g0, b float64, maskID string) (GradeColor, error) {
	return GradeColor{}, errNotImplemented
}

// Tetra returns the tetrahedral vertices and normalized weights of one stage.
func (g *GradeLutTetra) Tetra(stageName string, r, g0, b float64) (TetResult, error) {
	return TetResult{}, errNotImplemented
}

// Stats reports lifetime counters.
func (g *GradeLutTetra) Stats() GradeStats {
	return GradeStats{}
}

// Snapshot exports stages, tables, masks and counters.
func (g *GradeLutTetra) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole chain state from a snapshot.
func (g *GradeLutTetra) Restore(data []byte) error {
	return errNotImplemented
}
