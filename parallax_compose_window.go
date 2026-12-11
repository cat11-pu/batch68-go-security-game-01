package task

// SetCameraSpan replaces the camera span used to count visible segments.
func (c *ParallaxComposer) SetCameraSpan(span int) error {
	return errNotImplemented
}

// CameraSpan reports the current camera span.
func (c *ParallaxComposer) CameraSpan() int {
	return 0
}

// PlaceCamera places the camera at an absolute position and recomposes the
// visible segments of every layer.
func (c *ParallaxComposer) PlaceCamera(cameraX int) (CompositeFrame, error) {
	return CompositeFrame{}, errNotImplemented
}

// ShiftCamera moves the camera by a delta and recomposes the visible segments
// of every layer.
func (c *ParallaxComposer) ShiftCamera(deltaX int) (CompositeFrame, error) {
	return CompositeFrame{}, errNotImplemented
}

// ComposeFrame recomposes every layer from the current camera position and
// reports the segment and scan counts.
func (c *ParallaxComposer) ComposeFrame() (CompositeFrame, error) {
	return CompositeFrame{}, errNotImplemented
}

// LayerSegment returns one visible strip segment of a composed layer.
func (c *ParallaxComposer) LayerSegment(layerID string, ordinal int) (SegmentView, error) {
	return SegmentView{}, errNotImplemented
}

// SetRate changes one layer's parallax rate while keeping the current on-screen
// phase anchored at the current camera position.
func (c *ParallaxComposer) SetRate(layerID string, ratePPM int) (LayerView, error) {
	return LayerView{}, errNotImplemented
}

// SnapPhase places one layer at an absolute phase inside its strip span,
// anchored at the current camera position.
func (c *ParallaxComposer) SnapPhase(layerID string, phase int) (LayerView, error) {
	return LayerView{}, errNotImplemented
}
