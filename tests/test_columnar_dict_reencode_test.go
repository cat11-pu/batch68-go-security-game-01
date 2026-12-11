package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch69-go-infra-columnar-dict-reencode"
)

func testStoreLimits() impl.StoreLimits {
	return impl.StoreLimits{
		MaxColumns:        16,
		MaxPages:          64,
		MaxValuesPerPage:  8,
		MaxCodebookValues: 64,
		MaxPendingPages:   16,
	}
}

func openTestColumn(t *testing.T, c *impl.ColumnCompactor, columnID string) impl.ColumnView {
	t.Helper()
	view, err := c.OpenColumn(columnID)
	if err != nil {
		t.Fatalf("OpenColumn(%q): %v", columnID, err)
	}
	return view
}

func appendTestPage(t *testing.T, c *impl.ColumnCompactor, pageID, columnID string, values ...string) impl.PageView {
	t.Helper()
	view, err := c.AppendPage(pageID, columnID, values)
	if err != nil {
		t.Fatalf("AppendPage(%q,%q,%v): %v", pageID, columnID, values, err)
	}
	return view
}

func planTestColumn(t *testing.T, c *impl.ColumnCompactor, columnID string) impl.PlanView {
	t.Helper()
	plan, err := c.PlanCompaction(columnID)
	if err != nil {
		t.Fatalf("PlanCompaction(%q): %v", columnID, err)
	}
	return plan
}

func applyTestPlan(t *testing.T, c *impl.ColumnCompactor, planID string) impl.PlanView {
	t.Helper()
	plan, err := c.ApplyCompaction(planID)
	if err != nil {
		t.Fatalf("ApplyCompaction(%q): %v", planID, err)
	}
	return plan
}

func TestApplyLimitsAdoptsStoreBounds(t *testing.T) {
	c := impl.NewColumnCompactor(testStoreLimits())
	want := impl.StoreLimits{
		MaxColumns:        24,
		MaxPages:          96,
		MaxValuesPerPage:  12,
		MaxCodebookValues: 100,
		MaxPendingPages:   20,
	}
	if err := c.ApplyLimits(want); err != nil {
		t.Fatalf("ApplyLimits: %v", err)
	}
	if got := c.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want the applied %+v", got, want)
	}
	bad := want
	bad.MaxCodebookValues = 0
	if err := c.ApplyLimits(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyLimits with an empty codebook bound = %v, want ErrInvalidArgument", err)
	}
	if got := c.Limits(); got != want {
		t.Fatalf("Limits() after a rejected ApplyLimits = %+v, want the previous %+v", got, want)
	}
}

func TestNewStoreStartsEmpty(t *testing.T) {
	c := impl.NewColumnCompactor(testStoreLimits())
	if list := c.ColumnIDs(); len(list) != 0 {
		t.Fatalf("ColumnIDs() = %v, want empty", list)
	}
	if _, ok := c.ColumnOf("ghost"); ok {
		t.Fatal("ColumnOf reports a column in a new store")
	}
	if _, ok := c.PageOf("ghost"); ok {
		t.Fatal("PageOf reports a page in a new store")
	}
	if _, ok := c.PlanOf("ghost"); ok {
		t.Fatal("PlanOf reports a plan in a new store")
	}
	if got := c.PageCount(); got != 0 {
		t.Fatalf("PageCount() = %d, want 0", got)
	}
	if got := c.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() = %d, want 0", got)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate on an empty store: %v", err)
	}
	if stats := c.Stats(); stats.Columns != 0 || stats.Pages != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want an empty store", stats)
	}
}

func TestNewStoreExposesConstructorLimits(t *testing.T) {
	want := testStoreLimits()
	c := impl.NewColumnCompactor(want)
	if got := c.Limits(); got != want {
		t.Fatalf("Limits() = %+v, want the constructor bounds %+v", got, want)
	}
}

func TestOpenColumnReportsEmptyColumn(t *testing.T) {
	c := impl.NewColumnCompactor(testStoreLimits())
	view := openTestColumn(t, c, "events")
	if view.ColumnID != "events" || view.BaseVersion != 0 || view.State != impl.ColumnOpen {
		t.Fatalf("OpenColumn = %+v, want an open column at base version zero", view)
	}
	if view.Pages != 0 || view.Pending != 0 || view.Codes != 0 || view.Values != 0 {
		t.Fatalf("OpenColumn = %+v, want no pages and no codes", view)
	}
	stored, ok := c.ColumnOf("events")
	if !ok || stored != view {
		t.Fatalf("ColumnOf = %+v/%v, want %+v", stored, ok, view)
	}
	if list := c.ColumnIDs(); len(list) != 1 || list[0] != "events" {
		t.Fatalf("ColumnIDs() = %v, want the opened column", list)
	}
	if stats := c.Stats(); stats.Columns != 1 || stats.Pages != 0 {
		t.Fatalf("Stats() = %+v, want one empty column", stats)
	}
}

func TestAppendPageKeepsRawValues(t *testing.T) {
	c := impl.NewColumnCompactor(testStoreLimits())
	openTestColumn(t, c, "events")
	page := appendTestPage(t, c, "p1", "events", "click", "view", "click")
	if page.PageID != "p1" || page.ColumnID != "events" || page.Rows != 3 {
		t.Fatalf("AppendPage = %+v, want a three-row page", page)
	}
	if page.State != impl.PageRaw || page.BaseVersion != 0 || page.PlanID != "" {
		t.Fatalf("AppendPage = %+v, want a raw page with no plan", page)
	}
	stored, ok := c.PageOf("p1")
	if !ok || stored != page {
		t.Fatalf("PageOf = %+v/%v, want %+v", stored, ok, page)
	}
	if pages := c.PagesOf("events"); len(pages) != 1 || pages[0] != page {
		t.Fatalf("PagesOf = %+v, want the raw page", pages)
	}
	column, ok := c.ColumnOf("events")
	if !ok || column.Pages != 1 || column.Codes != 0 || column.Values != 3 || column.State != impl.ColumnOpen {
		t.Fatalf("ColumnOf = %+v/%v, want one raw page and no codes", column, ok)
	}
	if stats := c.Stats(); stats.Pages != 1 || stats.Raw != 1 || stats.Encoded != 0 || stats.Values != 3 {
		t.Fatalf("Stats() = %+v, want one raw page with three values", stats)
	}
}

func TestPlanAndApplyEncodesPageValues(t *testing.T) {
	c := impl.NewColumnCompactor(testStoreLimits())
	openTestColumn(t, c, "events")
	appendTestPage(t, c, "p1", "events", "click", "view", "click")
	appendTestPage(t, c, "p2", "events", "view", "scroll")
	plan := planTestColumn(t, c, "events")
	if plan.PlanID == "" || plan.ColumnID != "events" || plan.Version != 1 {
		t.Fatalf("PlanCompaction = %+v, want a first-version plan", plan)
	}
	if plan.Pages != 2 || plan.Codes != 3 || plan.State != impl.PlanBuilding {
		t.Fatalf("PlanCompaction = %+v, want two pages and three distinct codes", plan)
	}
	planned, ok := c.PageOf("p1")
	if !ok || planned.State != impl.PagePlanned || planned.PlanID != plan.PlanID {
		t.Fatalf("PageOf after plan = %+v/%v, want the page planned by %q", planned, ok, plan.PlanID)
	}
	column, ok := c.ColumnOf("events")
	if !ok || column.State != impl.ColumnCompacting || column.Pending != 2 || column.Codes != 0 {
		t.Fatalf("ColumnOf during plan = %+v/%v, want a compacting column with two pending pages", column, ok)
	}
	applied := applyTestPlan(t, c, plan.PlanID)
	if applied.State != impl.PlanApplied {
		t.Fatalf("ApplyCompaction = %+v, want an applied plan", applied)
	}
	decoded, err := c.DecodePage("p1")
	if err != nil {
		t.Fatalf("DecodePage(p1): %v", err)
	}
	if len(decoded) != 3 || decoded[0] != "click" || decoded[1] != "view" || decoded[2] != "click" {
		t.Fatalf("DecodePage(p1) = %v, want the original click,view,click", decoded)
	}
	decoded2, err := c.DecodePage("p2")
	if err != nil {
		t.Fatalf("DecodePage(p2): %v", err)
	}
	if len(decoded2) != 2 || decoded2[0] != "view" || decoded2[1] != "scroll" {
		t.Fatalf("DecodePage(p2) = %v, want the original view,scroll", decoded2)
	}
	column, ok = c.ColumnOf("events")
	if !ok || column.State != impl.ColumnOpen || column.BaseVersion != 1 || column.Pending != 0 || column.Codes != 3 {
		t.Fatalf("ColumnOf after apply = %+v/%v, want base version 1 and three codes", column, ok)
	}
	if got := c.CodebookSize("events"); got != 3 {
		t.Fatalf("CodebookSize() = %d, want 3", got)
	}
	code, ok := c.CodeOf("events", "click")
	if !ok {
		t.Fatal("CodeOf lost the click code")
	}
	if value, ok := c.ValueOf("events", code); !ok || value != "click" {
		t.Fatalf("ValueOf(%d) = %q/%v, want click", code, value, ok)
	}
	if stats := c.Stats(); stats.Applies != 1 || stats.Encoded != 2 || stats.Planned != 0 {
		t.Fatalf("Stats() = %+v, want one apply and two encoded pages", stats)
	}
}

func TestSecondPlanReencodesEncodedPages(t *testing.T) {
	c := impl.NewColumnCompactor(testStoreLimits())
	openTestColumn(t, c, "events")
	appendTestPage(t, c, "p1", "events", "click", "view")
	first := planTestColumn(t, c, "events")
	applyTestPlan(t, c, first.PlanID)
	appendTestPage(t, c, "p2", "events", "view", "scroll")
	second := planTestColumn(t, c, "events")
	if second.Version != 2 {
		t.Fatalf("second plan version = %d, want 2", second.Version)
	}
	if second.Pages != 2 {
		t.Fatalf("second plan pages = %d, want the old encoded page and the new raw page", second.Pages)
	}
	applyTestPlan(t, c, second.PlanID)
	decoded1, err := c.DecodePage("p1")
	if err != nil {
		t.Fatalf("DecodePage(p1) after the second plan: %v", err)
	}
	if len(decoded1) != 2 || decoded1[0] != "click" || decoded1[1] != "view" {
		t.Fatalf("DecodePage(p1) = %v, want the original values", decoded1)
	}
	decoded2, err := c.DecodePage("p2")
	if err != nil {
		t.Fatalf("DecodePage(p2) after the second plan: %v", err)
	}
	if len(decoded2) != 2 || decoded2[0] != "view" || decoded2[1] != "scroll" {
		t.Fatalf("DecodePage(p2) = %v, want the original values", decoded2)
	}
	if got := c.BaseVersion("events"); got != 2 {
		t.Fatalf("BaseVersion() = %d, want 2", got)
	}
	if stats := c.Stats(); stats.Reencoded < 1 {
		t.Fatalf("Stats().Reencoded = %d, want the old encoded page to be counted", stats.Reencoded)
	}
}

func TestAppendRejectsDuplicateAndEmptyPage(t *testing.T) {
	c := impl.NewColumnCompactor(testStoreLimits())
	openTestColumn(t, c, "events")
	openTestColumn(t, c, "orders")
	first := appendTestPage(t, c, "p1", "events", "click")
	if _, err := c.AppendPage("p1", "orders", []string{"paid"}); !errors.Is(err, impl.ErrPageExists) {
		t.Fatalf("AppendPage with a duplicate page id = %v, want ErrPageExists", err)
	}
	if _, err := c.AppendPage("p2", "events", nil); !errors.Is(err, impl.ErrEmptyPage) {
		t.Fatalf("AppendPage with no values = %v, want ErrEmptyPage", err)
	}
	if _, err := c.AppendPage("p3", "events", []string{}); !errors.Is(err, impl.ErrEmptyPage) {
		t.Fatalf("AppendPage with an empty slice = %v, want ErrEmptyPage", err)
	}
	if got := c.PageCount(); got != 1 {
		t.Fatalf("PageCount() = %d, want the rejected pages to leave one page", got)
	}
	if stored, ok := c.PageOf("p1"); !ok || stored != first {
		t.Fatalf("PageOf(p1) = %+v/%v, want the original %+v", stored, ok, first)
	}
}

func TestDecodeRejectsRawAndPlannedPage(t *testing.T) {
	c := impl.NewColumnCompactor(testStoreLimits())
	openTestColumn(t, c, "events")
	appendTestPage(t, c, "p1", "events", "click", "view")
	if _, err := c.DecodePage("p1"); !errors.Is(err, impl.ErrPageNotEncoded) {
		t.Fatalf("DecodePage of a raw page = %v, want ErrPageNotEncoded", err)
	}
	plan := planTestColumn(t, c, "events")
	if stored, ok := c.PageOf("p1"); !ok || stored.State != impl.PagePlanned {
		t.Fatalf("PageOf after plan = %+v/%v, want a planned page", stored, ok)
	}
	if _, err := c.DecodePage("p1"); !errors.Is(err, impl.ErrPageNotEncoded) {
		t.Fatalf("DecodePage of a planned page = %v, want ErrPageNotEncoded", err)
	}
	if _, err := c.DecodePage("ghost"); !errors.Is(err, impl.ErrPageNotFound) {
		t.Fatalf("DecodePage of an unknown page = %v, want ErrPageNotFound", err)
	}
	applyTestPlan(t, c, plan.PlanID)
	if _, err := c.DecodePage("p1"); err != nil {
		t.Fatalf("DecodePage after apply: %v", err)
	}
}

func TestPlanRejectsBusyColumnAndUnknownColumn(t *testing.T) {
	c := impl.NewColumnCompactor(testStoreLimits())
	openTestColumn(t, c, "events")
	appendTestPage(t, c, "p1", "events", "click")
	if _, err := c.PlanCompaction("ghost"); !errors.Is(err, impl.ErrColumnNotFound) {
		t.Fatalf("PlanCompaction on an unknown column = %v, want ErrColumnNotFound", err)
	}
	first := planTestColumn(t, c, "events")
	if _, err := c.PlanCompaction("events"); !errors.Is(err, impl.ErrColumnBusy) {
		t.Fatalf("second PlanCompaction = %v, want ErrColumnBusy", err)
	}
	if _, err := c.AppendPage("p2", "events", []string{"view"}); !errors.Is(err, impl.ErrColumnBusy) {
		t.Fatalf("AppendPage during compaction = %v, want ErrColumnBusy", err)
	}
	if stored, ok := c.PlanOf(first.PlanID); !ok || stored.State != impl.PlanBuilding {
		t.Fatalf("PlanOf = %+v/%v, want the plan still building", stored, ok)
	}
}

func TestAbortRestoresRawPagesAndClosesPlan(t *testing.T) {
	c := impl.NewColumnCompactor(testStoreLimits())
	openTestColumn(t, c, "events")
	appendTestPage(t, c, "p1", "events", "click", "view")
	plan := planTestColumn(t, c, "events")
	aborted, err := c.AbortCompaction(plan.PlanID)
	if err != nil {
		t.Fatalf("AbortCompaction: %v", err)
	}
	if aborted.State != impl.PlanAborted {
		t.Fatalf("AbortCompaction = %+v, want an aborted plan", aborted)
	}
	stored, ok := c.PageOf("p1")
	if !ok || stored.State != impl.PageRaw || stored.PlanID != "" || stored.BaseVersion != 0 {
		t.Fatalf("PageOf after abort = %+v/%v, want the original raw page", stored, ok)
	}
	column, ok := c.ColumnOf("events")
	if !ok || column.State != impl.ColumnOpen || column.BaseVersion != 0 || column.Pending != 0 {
		t.Fatalf("ColumnOf after abort = %+v/%v, want an open column at base version zero", column, ok)
	}
	if _, err := c.AbortCompaction(plan.PlanID); !errors.Is(err, impl.ErrPlanClosed) {
		t.Fatalf("second AbortCompaction = %v, want ErrPlanClosed", err)
	}
	if _, err := c.ApplyCompaction(plan.PlanID); !errors.Is(err, impl.ErrPlanClosed) {
		t.Fatalf("ApplyCompaction of an aborted plan = %v, want ErrPlanClosed", err)
	}
	if got := c.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() = %d, want 0", got)
	}
	if stats := c.Stats(); stats.Aborts != 1 || stats.Applies != 0 {
		t.Fatalf("Stats() = %+v, want one abort and no apply", stats)
	}
}

func TestColumnPageAndCodebookQuotas(t *testing.T) {
	columnLimits := testStoreLimits()
	columnLimits.MaxColumns = 1
	columnStore := impl.NewColumnCompactor(columnLimits)
	openTestColumn(t, columnStore, "events")
	if _, err := columnStore.OpenColumn("orders"); !errors.Is(err, impl.ErrColumnCap) {
		t.Fatalf("OpenColumn over the column cap = %v, want ErrColumnCap", err)
	}

	pageLimits := testStoreLimits()
	pageLimits.MaxPages = 1
	pageStore := impl.NewColumnCompactor(pageLimits)
	openTestColumn(t, pageStore, "events")
	appendTestPage(t, pageStore, "p1", "events", "click")
	if _, err := pageStore.AppendPage("p2", "events", []string{"view"}); !errors.Is(err, impl.ErrPageCap) {
		t.Fatalf("AppendPage over the page cap = %v, want ErrPageCap", err)
	}

	valueLimits := testStoreLimits()
	valueLimits.MaxValuesPerPage = 2
	valueStore := impl.NewColumnCompactor(valueLimits)
	openTestColumn(t, valueStore, "events")
	if _, err := valueStore.AppendPage("p1", "events", []string{"click", "view", "scroll"}); !errors.Is(err, impl.ErrValueCap) {
		t.Fatalf("AppendPage over the value cap = %v, want ErrValueCap", err)
	}

	codebookLimits := testStoreLimits()
	codebookLimits.MaxCodebookValues = 2
	codebookStore := impl.NewColumnCompactor(codebookLimits)
	openTestColumn(t, codebookStore, "events")
	appendTestPage(t, codebookStore, "p1", "events", "click", "view", "scroll")
	if _, err := codebookStore.PlanCompaction("events"); !errors.Is(err, impl.ErrCodebookCap) {
		t.Fatalf("PlanCompaction over the codebook cap = %v, want ErrCodebookCap", err)
	}
	if stored, ok := codebookStore.PageOf("p1"); !ok || stored.State != impl.PageRaw {
		t.Fatalf("page after a rejected plan = %+v/%v, want it left raw", stored, ok)
	}

	planLimits := testStoreLimits()
	planLimits.MaxPendingPages = 1
	planStore := impl.NewColumnCompactor(planLimits)
	openTestColumn(t, planStore, "events")
	appendTestPage(t, planStore, "p1", "events", "click")
	appendTestPage(t, planStore, "p2", "events", "view")
	if _, err := planStore.PlanCompaction("events"); !errors.Is(err, impl.ErrPlanCap) {
		t.Fatalf("PlanCompaction over the pending page cap = %v, want ErrPlanCap", err)
	}
}

func TestWidePlanBudget(t *testing.T) {
	const columns = 60000
	limits := impl.StoreLimits{
		MaxColumns:        columns,
		MaxPages:          columns * 2,
		MaxValuesPerPage:  4,
		MaxCodebookValues: 64,
		MaxPendingPages:   4,
	}
	c := impl.NewColumnCompactor(limits)
	for i := 0; i < columns; i++ {
		columnID := fmt.Sprintf("col-%06d", i)
		if _, err := c.OpenColumn(columnID); err != nil {
			t.Fatalf("OpenColumn(%q) at %d: %v", columnID, i, err)
		}
		if _, err := c.AppendPage(columnID+"-a", columnID, []string{"alpha", "beta"}); err != nil {
			t.Fatalf("AppendPage(%q) at %d: %v", columnID, i, err)
		}
		if _, err := c.AppendPage(columnID+"-b", columnID, []string{"beta", "gamma"}); err != nil {
			t.Fatalf("AppendPage(%q) at %d: %v", columnID, i, err)
		}
	}
	durations := make([]time.Duration, 0, columns)
	for i := 0; i < columns; i++ {
		columnID := fmt.Sprintf("col-%06d", i)
		start := time.Now()
		if _, err := c.PlanCompaction(columnID); err != nil {
			t.Fatalf("PlanCompaction(%q) at %d: %v", columnID, i, err)
		}
		durations = append(durations, time.Since(start))
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100]
	if p99 > 220*time.Microsecond {
		t.Fatalf("plan p99 = %v, want <= 220us", p99)
	}
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	if stats.HeapAlloc > 72<<20 {
		t.Fatalf("heap = %d bytes, want <= 72MB for 60000 columns and 120000 pages", stats.HeapAlloc)
	}
	if got := c.PageCount(); got != columns*2 {
		t.Fatalf("PageCount() = %d, want %d", got, columns*2)
	}
}

func TestSealAndOpenStoreKeepsPendingPlan(t *testing.T) {
	c := impl.NewColumnCompactor(testStoreLimits())
	openTestColumn(t, c, "events")
	appendTestPage(t, c, "p1", "events", "click", "view")
	appendTestPage(t, c, "p2", "events", "view", "scroll")
	plan := planTestColumn(t, c, "events")
	data, err := c.SealStore()
	if err != nil {
		t.Fatalf("SealStore: %v", err)
	}
	restored := impl.NewColumnCompactor(testStoreLimits())
	if err := restored.OpenStore(data); err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	column, ok := restored.ColumnOf("events")
	if !ok || column.State != impl.ColumnCompacting || column.Pending != 2 {
		t.Fatalf("ColumnOf after load = %+v/%v, want the pending compaction", column, ok)
	}
	page, ok := restored.PageOf("p1")
	if !ok || page.State != impl.PagePlanned || page.PlanID != plan.PlanID {
		t.Fatalf("PageOf after load = %+v/%v, want the planned page", page, ok)
	}
	if _, err := restored.DecodePage("p1"); !errors.Is(err, impl.ErrPageNotEncoded) {
		t.Fatalf("DecodePage of a restored planned page = %v, want ErrPageNotEncoded", err)
	}
	applyTestPlan(t, restored, plan.PlanID)
	decoded, err := restored.DecodePage("p2")
	if err != nil {
		t.Fatalf("DecodePage(p2) after apply: %v", err)
	}
	if len(decoded) != 2 || decoded[0] != "view" || decoded[1] != "scroll" {
		t.Fatalf("DecodePage(p2) = %v, want the original view,scroll", decoded)
	}
	corrupt := append([]byte(nil), data...)
	if len(corrupt) == 0 {
		t.Fatal("SealStore returned an empty payload")
	}
	corrupt[len(corrupt)/2] ^= 0xff
	if err := restored.OpenStore(corrupt); !errors.Is(err, impl.ErrBadLedger) {
		t.Fatalf("OpenStore with a corrupt payload = %v, want ErrBadLedger", err)
	}
	if got, ok := restored.ColumnOf("events"); !ok || got.State != impl.ColumnOpen || got.BaseVersion != 1 {
		t.Fatalf("ColumnOf after a rejected load = %+v/%v, want the applied column", got, ok)
	}
}

func TestDistinctColumnsCompactConcurrently(t *testing.T) {
	limits := testStoreLimits()
	limits.MaxColumns = 64
	limits.MaxPages = 256
	c := impl.NewColumnCompactor(limits)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			columnID := fmt.Sprintf("col-%02d", i)
			if _, err := c.OpenColumn(columnID); err != nil {
				errs <- fmt.Errorf("open %s: %w", columnID, err)
				return
			}
			for j := 0; j < 2; j++ {
				pageID := fmt.Sprintf("%s-p%d", columnID, j)
				if _, err := c.AppendPage(pageID, columnID, []string{"alpha", "beta"}); err != nil {
					errs <- fmt.Errorf("append %s: %w", pageID, err)
					return
				}
			}
			plan, err := c.PlanCompaction(columnID)
			if err != nil {
				errs <- fmt.Errorf("plan %s: %w", columnID, err)
				return
			}
			if _, err := c.ApplyCompaction(plan.PlanID); err != nil {
				errs <- fmt.Errorf("apply %s: %w", columnID, err)
				return
			}
			decoded, err := c.DecodePage(columnID + "-p0")
			if err != nil {
				errs <- fmt.Errorf("decode %s: %w", columnID, err)
				return
			}
			if len(decoded) != 2 || decoded[0] != "alpha" || decoded[1] != "beta" {
				errs <- fmt.Errorf("decode %s = %v, want alpha,beta", columnID, decoded)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("distinct-column compaction: %v", err)
	}
	if t.Failed() {
		return
	}
	if got := len(c.ColumnIDs()); got != workers {
		t.Fatalf("ColumnIDs() = %d, want %d", got, workers)
	}
	if got := c.PendingCount(); got != 0 {
		t.Fatalf("PendingCount() = %d, want 0 after every apply", got)
	}
}
