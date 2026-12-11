package task

// CodeOf reports the current code of one value in a column.
func (c *ColumnCompactor) CodeOf(columnID, value string) (int32, bool) {
	return 0, false
}

// ValueOf reports the value of one code in the current codebook of a column.
func (c *ColumnCompactor) ValueOf(columnID string, code int32) (string, bool) {
	return "", false
}

// DecodePage returns the original values of one encoded page. A page that is
// raw, planned or written with an older base version cannot be decoded.
func (c *ColumnCompactor) DecodePage(pageID string) ([]string, error) {
	return nil, errNotImplemented
}

// ColumnOf returns the public view of one column.
func (c *ColumnCompactor) ColumnOf(columnID string) (ColumnView, bool) {
	return ColumnView{}, false
}

// CodebookSize reports how many values the current codebook of one column
// holds.
func (c *ColumnCompactor) CodebookSize(columnID string) int {
	return 0
}

// BaseVersion reports the base version of one column.
func (c *ColumnCompactor) BaseVersion(columnID string) uint64 {
	return 0
}

// Codebook lists the current entries of one column in code order.
func (c *ColumnCompactor) Codebook(columnID string) []CodeEntry {
	return nil
}
