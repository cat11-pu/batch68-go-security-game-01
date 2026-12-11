package task

// OpenColumn records one empty column at base version zero.
func (c *ColumnCompactor) OpenColumn(columnID string) (ColumnView, error) {
	return ColumnView{}, errNotImplemented
}

// DropColumn forgets one column that has no page and no unsettled plan.
func (c *ColumnCompactor) DropColumn(columnID string) (ColumnView, error) {
	return ColumnView{}, errNotImplemented
}

// AppendPage stores one raw page of values in an open column. Codes are not
// assigned until a compaction plan is built.
func (c *ColumnCompactor) AppendPage(pageID, columnID string, values []string) (PageView, error) {
	return PageView{}, errNotImplemented
}

// DropPage removes one raw page that does not belong to a plan.
func (c *ColumnCompactor) DropPage(pageID string) (PageView, error) {
	return PageView{}, errNotImplemented
}

// PageOf returns the public view of one page.
func (c *ColumnCompactor) PageOf(pageID string) (PageView, bool) {
	return PageView{}, false
}

// PagesOf lists the pages of one column in identifier order.
func (c *ColumnCompactor) PagesOf(columnID string) []PageView {
	return nil
}

// PlanCompaction builds the next codebook of one column and marks every raw
// page and every encoded page from an older base version as planned.
func (c *ColumnCompactor) PlanCompaction(columnID string) (PlanView, error) {
	return PlanView{}, errNotImplemented
}

// ApplyCompaction publishes the plan codebook and rewrites every planned page
// to the plan version.
func (c *ColumnCompactor) ApplyCompaction(planID string) (PlanView, error) {
	return PlanView{}, errNotImplemented
}

// AbortCompaction returns every planned page to the state it had before the
// plan was built.
func (c *ColumnCompactor) AbortCompaction(planID string) (PlanView, error) {
	return PlanView{}, errNotImplemented
}

// PlanOf returns the public view of one compaction plan.
func (c *ColumnCompactor) PlanOf(planID string) (PlanView, bool) {
	return PlanView{}, false
}
