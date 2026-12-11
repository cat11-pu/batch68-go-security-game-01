package task

// PixelsUsed reports how many pixels the current sealed revision of one color
// space has already remapped.
func (g *GamutBandRemap) PixelsUsed(id string) (int64, bool) {
	return 0, false
}

// RemapFrame remaps one frame of pixels through the sealed band table. The
// space must be sealed, the revision must be the current revision, pixels must
// be positive, the band table must fit the remap scan budget and the frame must
// fit the remaining revision pixel budget. A rejected frame consumes no budget.
func (g *GamutBandRemap) RemapFrame(id string, revision uint64, pixels int) (RemapView, error) {
	return RemapView{}, errNotImplemented
}

// Stats reports the counters of the ledger.
func (g *GamutBandRemap) Stats() RemapStats {
	return g.stats
}

// ExportBandTable exports the color spaces, band tables, revisions and counters as
// an opaque byte string. The encoding is not part of the API contract.
func (g *GamutBandRemap) ExportBandTable() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadBandTable replaces the whole ledger state with an exported byte string after
// validating the complete payload. A malformed payload leaves the ledger
// untouched.
func (g *GamutBandRemap) LoadBandTable(data []byte) error {
	return errNotImplemented
}
