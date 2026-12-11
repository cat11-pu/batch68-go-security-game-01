package task

import "encoding/json"

// AnchorSeam sets the wrap seam of one layer inside its strip.
func (c *ParallaxComposer) AnchorSeam(layerID string, seam int) (LayerView, error) {
	return LayerView{}, errNotImplemented
}

// Seam reports the wrap seam of one layer.
func (c *ParallaxComposer) Seam(layerID string) (int, bool) {
	return 0, false
}

// Phase reports the current phase of one layer.
func (c *ParallaxComposer) Phase(layerID string) (int, bool) {
	return 0, false
}

// RebindLayer advances one layer to a new strip generation. Older seams and
// visible segments become invalid and the phase is re-anchored at the current
// camera position.
func (c *ParallaxComposer) RebindLayer(layerID string, generation uint64) (LayerView, error) {
	return LayerView{}, errNotImplemented
}

// LayerGeneration reports the current strip generation of one layer.
func (c *ParallaxComposer) LayerGeneration(layerID string) (uint64, bool) {
	return 0, false
}

// MoveLayer changes the depth of one layer without dropping its phase or
// segments.
func (c *ParallaxComposer) MoveLayer(layerID string, depth int) (LayerView, error) {
	return LayerView{}, errNotImplemented
}

// ComposerStats reports the counters of the composer.
func (c *ParallaxComposer) ComposerStats() ComposerStats {
	return ComposerStats{}
}

// CompareCount reports how many strip records the last compose sampled.
func (c *ParallaxComposer) CompareCount() int64 {
	return 0
}

// FreezeScene exports layers, phases, seams, the camera position, the camera
// span and counters as opaque bytes.
func (c *ParallaxComposer) FreezeScene() ([]byte, error) {
	return nil, errNotImplemented
}

// ThawScene replaces the whole composer state with an exported payload after
// validating it completely. A malformed payload leaves the scene untouched.
func (c *ParallaxComposer) ThawScene(data []byte) error {
	return errNotImplemented
}

// sceneFreeze is the internal form sealed inside the opaque scene envelope. It
// carries the camera position, span, layer anchors and counters so a thawed
// composer resumes at the same accounting point.
type sceneFreeze struct {
	Limits  ComposerLimits
	CameraX int
	Span    int
	Layers  []layerFreeze
	Stats   ComposerStats
}

// layerFreeze is the serialized state of one parallax layer.
type layerFreeze struct {
	View            LayerView
	Segments        []SegmentView
	RateOriginX     int64
	RateOriginPhase int
}

// marshalSceneFreeze encodes the payload that FreezeScene seals into its opaque
// envelope.
func marshalSceneFreeze(snap sceneFreeze) ([]byte, error) {
	return json.Marshal(snap)
}
