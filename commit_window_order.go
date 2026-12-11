package task

// SetWindow replaces the out-of-order commit window of one file.
func (v *ChunkTreeVerifier) SetWindow(id string, chunks int) (FileView, error) {
	return FileView{}, errNotImplemented
}

// WindowOf reports the commit window of one file.
func (v *ChunkTreeVerifier) WindowOf(id string) (int, bool) {
	return 0, false
}

// SubmitChunk records one chunk at its index, possibly out of order.
func (v *ChunkTreeVerifier) SubmitChunk(id string, index int, digest string) (ChunkView, error) {
	return ChunkView{}, errNotImplemented
}

// ChunkOf returns one submitted chunk.
func (v *ChunkTreeVerifier) ChunkOf(id string, index int) (ChunkView, bool) {
	return ChunkView{}, false
}

// PendingChunks lists submitted chunk indexes the frontier has not covered.
func (v *ChunkTreeVerifier) PendingChunks(id string) []int {
	return nil
}

// Frontier reports the contiguous committed chunk count of one file.
func (v *ChunkTreeVerifier) Frontier(id string) (int, bool) {
	return 0, false
}

// Seal closes one file to further chunk submissions.
func (v *ChunkTreeVerifier) Seal(id string) (FileView, error) {
	return FileView{}, errNotImplemented
}
