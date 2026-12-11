package task

// CodeOf reports the current code of one value in a column.
func (c *ColumnCompactor) CodeOf(columnID, value string) (int32, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	column, exists := c.columns[columnID]
	if !exists {
		return 0, false
	}
	entry, exists := column.entries[value]
	if !exists {
		return 0, false
	}
	return entry.Code, true
}

// ValueOf reports the value of one code in the current codebook of a column.
func (c *ColumnCompactor) ValueOf(columnID string, code int32) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	column, exists := c.columns[columnID]
	if !exists {
		return "", false
	}
	order := c.codeOrderLocked(columnID, column)
	if code < 0 || int(code) >= len(order) || order[code].Code != code {
		return "", false
	}
	return order[code].Value, true
}

// DecodePage returns the original values of one encoded page. A page that is
// raw, planned or written with an older base version cannot be decoded.
func (c *ColumnCompactor) DecodePage(pageID string) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	page, exists := c.pages[pageID]
	if !exists {
		return nil, ErrPageNotFound
	}
	if page.state != pageStateEncoded {
		return nil, ErrPageNotEncoded
	}
	column, exists := c.columns[page.columnID]
	if !exists {
		return nil, ledgerError("page %q has no column", pageID)
	}
	if page.baseVersion != column.baseVersion {
		return nil, ErrPageStale
	}
	codes := c.pageCodes[pageID]
	order := c.codeOrderLocked(page.columnID, column)
	if len(codes) != len(page.values) {
		return nil, ledgerError("page %q code count does not match row count", pageID)
	}
	decoded := make([]string, len(codes))
	for index, code := range codes {
		if code < 0 || int(code) >= len(order) || order[code].Code != code {
			return nil, ledgerError("page %q uses unknown code %d", pageID, code)
		}
		decoded[index] = order[code].Value
		if decoded[index] != page.values[index] {
			return nil, ledgerError("page %q does not match its codebook ledger", pageID)
		}
	}
	return decoded, nil
}

// ColumnOf returns the public view of one column.
func (c *ColumnCompactor) ColumnOf(columnID string) (ColumnView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	column, exists := c.columns[columnID]
	if !exists {
		return ColumnView{}, false
	}
	return column.viewFor(columnID), true
}

// CodebookSize reports how many values the current codebook of one column
// holds.
func (c *ColumnCompactor) CodebookSize(columnID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	column, exists := c.columns[columnID]
	if !exists {
		return 0
	}
	return len(column.entries)
}

// BaseVersion reports the base version of one column.
func (c *ColumnCompactor) BaseVersion(columnID string) uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	column, exists := c.columns[columnID]
	if !exists {
		return 0
	}
	return column.baseVersion
}

// Codebook lists the current entries of one column in code order.
func (c *ColumnCompactor) Codebook(columnID string) []CodeEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	column, exists := c.columns[columnID]
	if !exists {
		return nil
	}
	order := c.codeOrderLocked(columnID, column)
	entries := make([]CodeEntry, 0, len(order))
	for _, entry := range order {
		entries = append(entries, *entry)
	}
	return entries
}

func (c *ColumnCompactor) codeOrderLocked(columnID string, column *columnEntry) []*CodeEntry {
	if order := c.codeOrders[columnID]; len(order) == len(column.entries) {
		return order
	}
	order := sortedCodeEntries(column.entries)
	c.codeOrders[columnID] = order
	return order
}
