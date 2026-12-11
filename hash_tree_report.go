package task

// VerifyRange incrementally verifies the chunk range [from, to) of one file.
func (v *ChunkTreeVerifier) VerifyRange(id string, from, to int) (VerifyReport, error) {
	return VerifyReport{}, errNotImplemented
}

// FinalizeRoot computes the root digest of one sealed file.
func (v *ChunkTreeVerifier) FinalizeRoot(id string) (RootView, error) {
	return RootView{}, errNotImplemented
}

// RootOf returns the root digest of one finalized file.
func (v *ChunkTreeVerifier) RootOf(id string) (RootView, bool) {
	return RootView{}, false
}

// Abandon retires one file without producing a root digest.
func (v *ChunkTreeVerifier) Abandon(id string) (FileView, error) {
	return FileView{}, errNotImplemented
}

// Stats reports the counters of the verifier.
func (v *ChunkTreeVerifier) Stats() TreeStats {
	return TreeStats{}
}

// Scans reports how many chunk records the last submission inspected.
func (v *ChunkTreeVerifier) Scans() int64 {
	return 0
}

// FreezeState exports files, windows, frontiers, roots and counters.
func (v *ChunkTreeVerifier) FreezeState() ([]byte, error) {
	return nil, errNotImplemented
}

// ThawState replaces the whole verifier state with a frozen state.
func (v *ChunkTreeVerifier) ThawState(data []byte) error {
	return errNotImplemented
}

// frozenTree is the serialized form written by FreezeState.
type frozenTree struct {
	Limits   TreeConfig
	Seq      uint64
	Files    []FileView
	Chunks   []ChunkView
	Roots    []RootView
	Frontier map[string]int
	Stats    TreeStats
}
