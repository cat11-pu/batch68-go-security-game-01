package task

// SetCameraSpan replaces the camera span used to count visible segments.
func (c *ParallaxComposer) SetCameraSpan(span int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if span <= 0 || span > c.cfg.MaxCameraSpan {
		return c.rejectLocked(ErrCameraSpan)
	}
	c.span = span
	for _, row := range c.rows {
		if row.view.Composed {
			c.layoutRowLocked(row)
		}
	}
	return nil
}

// CameraSpan reports the current camera span.
func (c *ParallaxComposer) CameraSpan() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.span
}

// PlaceCamera places the camera at an absolute position and recomposes the
// visible segments of every layer.
func (c *ParallaxComposer) PlaceCamera(cameraX int) (CompositeFrame, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cameraX = cameraX
	c.stats.CameraMoves++
	return c.composeLocked(), nil
}

// ShiftCamera moves the camera by a delta and recomposes the visible segments
// of every layer.
func (c *ParallaxComposer) ShiftCamera(deltaX int) (CompositeFrame, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cameraX += deltaX
	c.stats.CameraMoves++
	return c.composeLocked(), nil
}

// ComposeFrame recomposes every layer from the current camera position and
// reports the segment and scan counts.
func (c *ParallaxComposer) ComposeFrame() (CompositeFrame, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.composeLocked(), nil
}

// LayerSegment returns one visible strip segment of a composed layer.
func (c *ParallaxComposer) LayerSegment(layerID string, ordinal int) (SegmentView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.layers[layerID]
	if !ok {
		return SegmentView{}, ErrLayerMissing
	}
	if !row.view.Composed {
		return SegmentView{}, ErrLayerNotComposed
	}
	if ordinal < 0 || ordinal >= row.segCount {
		return SegmentView{}, ErrSegmentMissing
	}
	return segmentAt(row, c.cfg.TileWidth, row.segStart, ordinal), nil
}

// SetRate changes one layer's parallax rate while keeping the current on-screen
// phase anchored at the current camera position.
func (c *ParallaxComposer) SetRate(layerID string, ratePPM int) (LayerView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ratePPM < 0 || ratePPM > rateScale {
		return LayerView{}, c.rejectLocked(ErrRateRange)
	}
	row, ok := c.layers[layerID]
	if !ok {
		return LayerView{}, c.rejectLocked(ErrLayerMissing)
	}
	strip := row.view.StripTiles * c.cfg.TileWidth
	phase := phaseFrom(row.rateOriginX, row.rateOriginPhase, row.view.RatePPM, c.cameraX, strip)
	row.rateOriginX = int64(c.cameraX)
	row.rateOriginPhase = phase
	row.view.RatePPM = ratePPM
	row.view.Phase = phase
	c.stats.Reanchors++
	return row.view, nil
}

// SnapPhase places one layer at an absolute phase inside its strip span,
// anchored at the current camera position.
func (c *ParallaxComposer) SnapPhase(layerID string, phase int) (LayerView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	row, ok := c.layers[layerID]
	if !ok {
		return LayerView{}, c.rejectLocked(ErrLayerMissing)
	}
	strip := row.view.StripTiles * c.cfg.TileWidth
	if phase < 0 || phase >= strip {
		return LayerView{}, c.rejectLocked(ErrPhaseRange)
	}
	row.rateOriginX = int64(c.cameraX)
	row.rateOriginPhase = phase
	row.view.Phase = phase
	if row.view.Composed {
		c.layoutRowLocked(row)
	}
	c.stats.Reanchors++
	return row.view, nil
}

func (c *ParallaxComposer) composeLocked() CompositeFrame {
	totalSegments := 0
	sampled := 0
	budget := c.cfg.MaxScansPerFrame
	for _, row := range c.rows {
		strip := row.view.StripTiles * c.cfg.TileWidth
		phase := phaseFrom(row.rateOriginX, row.rateOriginPhase, row.view.RatePPM, c.cameraX, strip)
		start, count := visibleLayout(c.cfg.TileWidth, row.view.StripTiles, row.view.Seam, phase, c.span)
		row.view.Phase = phase
		row.view.VisibleSegments = count
		row.view.Composed = true
		row.segStart = start
		row.segCount = count
		totalSegments += count
		if sampled < budget {
			remaining := budget - sampled
			if count <= remaining {
				sampled += count
			} else {
				sampled += remaining
			}
		}
	}
	frame := CompositeFrame{
		CameraX:  c.cameraX,
		Span:     c.span,
		Layers:   len(c.rows),
		Segments: totalSegments,
		Scanned:  sampled,
	}
	c.lastScan = int64(sampled)
	c.stats.Scans += int64(sampled)
	c.stats.Composes++
	c.stats.Layers = len(c.rows)
	return frame
}
