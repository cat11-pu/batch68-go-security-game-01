package task

import (
	"math"
	"sort"
)

// ApplyLimits replaces the bounds of the compactor. Invalid bounds leave the
// previous limits untouched.
func (c *ColumnCompactor) ApplyLimits(limits StoreLimits) error {
	if !validLimits(limits) {
		c.mu.Lock()
		c.stats.Rejected++
		c.mu.Unlock()
		return ErrInvalidArgument
	}
	c.mu.Lock()
	c.cfg = limits
	c.mu.Unlock()
	return nil
}

// Limits reports the bounds the compactor currently uses.
func (c *ColumnCompactor) Limits() StoreLimits {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// ColumnIDs lists every column known to the compactor.
func (c *ColumnCompactor) ColumnIDs() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	ids := make([]string, 0, len(c.columns))
	for columnID := range c.columns {
		ids = append(ids, columnID)
	}
	sort.Strings(ids)
	return ids
}

// PageCount reports how many pages exist across every column.
func (c *ColumnCompactor) PageCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.pages)
}

// PendingCount reports how many pages wait for a plan to be applied or
// aborted.
func (c *ColumnCompactor) PendingCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	pending := 0
	for _, page := range c.pages {
		if page.state == pageStatePlanned {
			pending++
		}
	}
	return pending
}

// OpenColumn records one empty column at base version zero.
func (c *ColumnCompactor) OpenColumn(columnID string) (ColumnView, error) {
	if columnID == "" {
		return ColumnView{}, ErrInvalidArgument
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.columns[columnID]; exists {
		c.stats.Rejected++
		return ColumnView{}, ErrColumnExists
	}
	if len(c.columns) >= c.cfg.MaxColumns {
		c.stats.Rejected++
		return ColumnView{}, ErrColumnCap
	}
	column := &columnEntry{state: columnStateOpen}
	c.columns[columnID] = column
	return column.viewFor(columnID), nil
}

// DropColumn forgets one column that has no page and no unsettled plan.
func (c *ColumnCompactor) DropColumn(columnID string) (ColumnView, error) {
	if columnID == "" {
		return ColumnView{}, ErrInvalidArgument
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	column, exists := c.columns[columnID]
	if !exists {
		c.stats.Rejected++
		return ColumnView{}, ErrColumnNotFound
	}
	if column.activePlanSeq != 0 || column.state == columnStateCompacting {
		c.stats.Rejected++
		return ColumnView{}, ErrColumnBusy
	}
	if len(column.pageIDs) != 0 {
		c.stats.Rejected++
		return ColumnView{}, ErrPageBusy
	}
	for planID, plan := range c.plans {
		if plan.columnID == columnID {
			delete(c.plans, planID)
		}
	}
	delete(c.codeOrders, columnID)
	delete(c.columns, columnID)
	return column.viewFor(columnID), nil
}

// AppendPage stores one raw page of values in an open column. Codes are not
// assigned until a compaction plan is built.
func (c *ColumnCompactor) AppendPage(pageID, columnID string, values []string) (PageView, error) {
	if pageID == "" || columnID == "" {
		return PageView{}, ErrInvalidArgument
	}
	rows := cloneStrings(values)
	if len(rows) == 0 {
		return PageView{}, ErrEmptyPage
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.pages[pageID]; exists {
		c.stats.Rejected++
		return PageView{}, ErrPageExists
	}
	column, exists := c.columns[columnID]
	if !exists {
		c.stats.Rejected++
		return PageView{}, ErrColumnNotFound
	}
	if column.activePlanSeq != 0 || column.state == columnStateCompacting {
		c.stats.Rejected++
		return PageView{}, ErrColumnBusy
	}
	if len(rows) > c.cfg.MaxValuesPerPage {
		c.stats.Rejected++
		return PageView{}, ErrValueCap
	}
	if len(c.pages) >= c.cfg.MaxPages {
		c.stats.Rejected++
		return PageView{}, ErrPageCap
	}
	page := &pageEntry{
		columnID: columnID,
		values:   rows,
		state:    pageStateRaw,
	}
	c.pages[pageID] = page
	column.pageIDs = append(column.pageIDs, pageID)
	sort.Strings(column.pageIDs)
	column.values += int64(len(rows))
	return page.viewFor(pageID), nil
}

// DropPage removes one raw page that does not belong to a plan.
func (c *ColumnCompactor) DropPage(pageID string) (PageView, error) {
	if pageID == "" {
		return PageView{}, ErrInvalidArgument
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	page, exists := c.pages[pageID]
	if !exists {
		c.stats.Rejected++
		return PageView{}, ErrPageNotFound
	}
	if page.state != pageStateRaw {
		c.stats.Rejected++
		return PageView{}, ErrPageBusy
	}
	column := c.columns[page.columnID]
	if column != nil {
		index := sort.SearchStrings(column.pageIDs, pageID)
		if index < len(column.pageIDs) && column.pageIDs[index] == pageID {
			column.pageIDs = append(column.pageIDs[:index], column.pageIDs[index+1:]...)
		}
		column.values -= int64(len(page.values))
	}
	delete(c.pages, pageID)
	return page.viewFor(pageID), nil
}

// PageOf returns the public view of one page.
func (c *ColumnCompactor) PageOf(pageID string) (PageView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	page, exists := c.pages[pageID]
	if !exists {
		return PageView{}, false
	}
	return page.viewFor(pageID), true
}

// PagesOf lists the pages of one column in identifier order.
func (c *ColumnCompactor) PagesOf(columnID string) []PageView {
	c.mu.Lock()
	defer c.mu.Unlock()
	column, exists := c.columns[columnID]
	if !exists {
		return nil
	}
	pageIDs := cloneStrings(column.pageIDs)
	sort.Strings(pageIDs)
	pages := make([]PageView, 0, len(pageIDs))
	for _, pageID := range pageIDs {
		if page, ok := c.pages[pageID]; ok {
			pages = append(pages, page.viewFor(pageID))
		}
	}
	return pages
}

// PlanCompaction builds the next codebook of one column and marks every raw
// page and every encoded page from an older base version as planned.
func (c *ColumnCompactor) PlanCompaction(columnID string) (PlanView, error) {
	if columnID == "" {
		return PlanView{}, ErrInvalidArgument
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	column, exists := c.columns[columnID]
	if !exists {
		c.stats.Rejected++
		return PlanView{}, ErrColumnNotFound
	}
	if column.activePlanSeq != 0 || column.state == columnStateCompacting {
		c.stats.Rejected++
		return PlanView{}, ErrColumnBusy
	}
	sort.Strings(column.pageIDs)
	pageIDs := column.pageIDs
	if len(pageIDs) == 0 {
		c.stats.Rejected++
		return PlanView{}, ErrNothingToCompact
	}
	if len(pageIDs) > c.cfg.MaxPendingPages {
		c.stats.Rejected++
		return PlanView{}, ErrPlanCap
	}
	totalValues := 0
	for _, pageID := range pageIDs {
		page, exists := c.pages[pageID]
		if !exists || page.columnID != columnID {
			return PlanView{}, ledgerError("column %q has missing page %q", columnID, pageID)
		}
		if page.state != pageStateRaw && page.state != pageStateEncoded {
			return PlanView{}, ledgerError("page %q has unexpected state", pageID)
		}
		totalValues += len(page.values)
	}
	nextVersion := column.baseVersion + 1
	planValues := make([]string, 0)
	seenValues := make(map[string]struct{}, totalValues)
	for _, pageID := range pageIDs {
		page := c.pages[pageID]
		for _, value := range page.values {
			if _, repeated := seenValues[value]; repeated {
				continue
			}
			if len(planValues) >= c.cfg.MaxCodebookValues || len(planValues) >= math.MaxInt32 {
				c.stats.Rejected++
				return PlanView{}, ErrCodebookCap
			}
			seenValues[value] = struct{}{}
			planValues = append(planValues, value)
		}
	}
	planValues = cloneStrings(planValues)
	planSeq := c.seq
	c.seq++
	planID := planIDForSeq(planSeq)
	plan := &planEntry{
		columnID: columnID,
		pages:    pageIDs,
		values:   planValues,
		seq:      planSeq,
		version:  nextVersion,
		state:    planStateBuilding,
	}
	for _, pageID := range pageIDs {
		page := c.pages[pageID]
		page.wasEncoded = page.state == pageStateEncoded
		page.state = pageStatePlanned
		page.planSeq = planSeq
	}
	c.plans[planID] = plan
	column.activePlanSeq = planSeq
	column.state = columnStateCompacting
	column.pending = len(pageIDs)
	c.stats.Plans++
	return plan.viewFor(planID), nil
}

type plannedRewrite struct {
	pageID string
	page   *pageEntry
	codes  []int32
}

// ApplyCompaction publishes the plan codebook and rewrites every planned page
// to the plan version.
func (c *ColumnCompactor) ApplyCompaction(planID string) (PlanView, error) {
	if planID == "" {
		return PlanView{}, ErrInvalidArgument
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	plan, exists := c.plans[planID]
	if !exists {
		c.stats.Rejected++
		return PlanView{}, ErrPlanNotFound
	}
	if plan.state != planStateBuilding {
		c.stats.Rejected++
		return PlanView{}, ErrPlanClosed
	}
	column := c.columns[plan.columnID]
	if column == nil || column.activePlanSeq != plan.seq || column.state != columnStateCompacting {
		return PlanView{}, ledgerError("plan %q is not owned by its column", planID)
	}
	if column.baseVersion+1 != plan.version || column.pending != len(plan.pages) {
		return PlanView{}, ledgerError("plan %q version or pending count is inconsistent", planID)
	}
	rewrites := make([]plannedRewrite, 0, len(plan.pages))
	reencoded := int64(0)
	codebook := make(map[string]*CodeEntry, len(plan.values))
	codeOrder := make([]*CodeEntry, len(plan.values))
	for code, value := range plan.values {
		entry := &CodeEntry{
			ColumnID: plan.columnID,
			Code:     int32(code),
			Value:    value,
			Version:  plan.version,
		}
		codebook[value] = entry
		codeOrder[code] = entry
	}
	for _, pageID := range plan.pages {
		page, exists := c.pages[pageID]
		if !exists || page.columnID != plan.columnID {
			return PlanView{}, ledgerError("plan %q references missing page %q", planID, pageID)
		}
		if page.state != pageStatePlanned || page.planSeq != plan.seq {
			return PlanView{}, ledgerError("page %q is not planned by %q", pageID, planID)
		}
		codes := make([]int32, len(page.values))
		for index, value := range page.values {
			entry := codebook[value]
			if entry == nil || entry.Code < 0 || int(entry.Code) >= len(plan.values) {
				return PlanView{}, ledgerError("plan %q has no code for value %q", planID, value)
			}
			codes[index] = entry.Code
		}
		if page.wasEncoded {
			reencoded++
		}
		rewrites = append(rewrites, plannedRewrite{pageID: pageID, page: page, codes: codes})
	}
	for index, entry := range codeOrder {
		if entry.Code != int32(index) || entry.ColumnID != plan.columnID || entry.Version != plan.version {
			return PlanView{}, ledgerError("plan %q codebook is not contiguous", planID)
		}
	}
	for _, rewrite := range rewrites {
		c.pageCodes[rewrite.pageID] = rewrite.codes
		rewrite.page.state = pageStateEncoded
		rewrite.page.baseVersion = plan.version
		rewrite.page.planSeq = 0
		rewrite.page.wasEncoded = false
	}
	column.baseVersion = plan.version
	column.state = columnStateOpen
	column.pending = 0
	column.activePlanSeq = 0
	column.entries = codebook
	c.codeOrders[plan.columnID] = codeOrder
	plan.state = planStateApplied
	plan.pages = cloneStrings(plan.pages)
	c.stats.Applies++
	c.stats.Reencoded += reencoded
	return plan.viewFor(planID), nil
}

// AbortCompaction returns every planned page to the state it had before the
// plan was built.
func (c *ColumnCompactor) AbortCompaction(planID string) (PlanView, error) {
	if planID == "" {
		return PlanView{}, ErrInvalidArgument
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	plan, exists := c.plans[planID]
	if !exists {
		c.stats.Rejected++
		return PlanView{}, ErrPlanNotFound
	}
	if plan.state != planStateBuilding {
		c.stats.Rejected++
		return PlanView{}, ErrPlanClosed
	}
	column := c.columns[plan.columnID]
	if column == nil || column.activePlanSeq != plan.seq || column.state != columnStateCompacting {
		return PlanView{}, ledgerError("plan %q is not owned by its column", planID)
	}
	for _, pageID := range plan.pages {
		page, exists := c.pages[pageID]
		if !exists || page.columnID != plan.columnID {
			return PlanView{}, ledgerError("plan %q references missing page %q", planID, pageID)
		}
		if page.state != pageStatePlanned || page.planSeq != plan.seq {
			return PlanView{}, ledgerError("page %q is not planned by %q", pageID, planID)
		}
		if page.wasEncoded {
			page.state = pageStateEncoded
			page.baseVersion = column.baseVersion
		} else {
			page.state = pageStateRaw
			page.baseVersion = 0
		}
		page.planSeq = 0
		page.wasEncoded = false
	}
	column.state = columnStateOpen
	column.pending = 0
	column.activePlanSeq = 0
	plan.state = planStateAborted
	plan.pages = cloneStrings(plan.pages)
	c.stats.Aborts++
	return plan.viewFor(planID), nil
}

// PlanOf returns the public view of one compaction plan.
func (c *ColumnCompactor) PlanOf(planID string) (PlanView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	plan, exists := c.plans[planID]
	if !exists {
		return PlanView{}, false
	}
	return plan.viewFor(planID), true
}
