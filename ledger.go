package task

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"sort"
)

const (
	ledgerMagic  = "GSB-COLUMNAR-DICT-LEDGER-1\n"
	ledgerFormat = 1
)

type ledgerPayload struct {
	Format  int            `json:"format"`
	Seq     uint64         `json:"seq"`
	Limits  StoreLimits    `json:"limits"`
	Stats   StoreStats     `json:"stats"`
	Columns []ledgerColumn `json:"columns"`
	Pages   []ledgerPage   `json:"pages"`
	Plans   []ledgerPlan   `json:"plans"`
}

type ledgerColumn struct {
	View     ColumnView  `json:"view"`
	PlanSeq  uint64      `json:"plan_seq"`
	PageIDs  []string    `json:"page_ids"`
	Codebook []CodeEntry `json:"codebook"`
}

type ledgerPage struct {
	View       PageView `json:"view"`
	PlanSeq    uint64   `json:"plan_seq"`
	Values     []string `json:"values"`
	Codes      []int32  `json:"codes"`
	WasEncoded bool     `json:"was_encoded"`
}

type ledgerPlan struct {
	View   PlanView `json:"view"`
	Seq    uint64   `json:"seq"`
	Values []string `json:"values"`
	Pages  []string `json:"pages"`
}

func ledgerError(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBadLedger, fmt.Sprintf(format, args...))
}

func sortedCodeEntries(entries map[string]*CodeEntry) []*CodeEntry {
	order := make([]*CodeEntry, 0, len(entries))
	for _, entry := range entries {
		order = append(order, entry)
	}
	sort.Slice(order, func(i, j int) bool {
		return order[i].Code < order[j].Code
	})
	return order
}

func codeEntriesForSeal(order []*CodeEntry, entries map[string]*CodeEntry) []CodeEntry {
	if len(order) != len(entries) {
		order = sortedCodeEntries(entries)
	}
	result := make([]CodeEntry, 0, len(order))
	for _, entry := range order {
		result = append(result, *entry)
	}
	return result
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

// Stats reports the counters of the compactor.
func (c *ColumnCompactor) Stats() StoreStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.statsSnapshotLocked()
}

func (c *ColumnCompactor) statsSnapshotLocked() StoreStats {
	stats := c.stats
	stats.Columns = len(c.columns)
	stats.Pages = len(c.pages)
	var raw, planned, encoded int
	var values int64
	for _, page := range c.pages {
		values += int64(len(page.values))
		switch page.state {
		case pageStateRaw:
			raw++
		case pageStatePlanned:
			planned++
		case pageStateEncoded:
			encoded++
		}
	}
	stats.Raw = raw
	stats.Planned = planned
	stats.Encoded = encoded
	stats.Values = values
	return stats
}

// SealStore exports an opaque byte string that carries columns, raw page
// values, codebooks, plan membership, versions and counters. The encoding is
// not part of the API contract.
func (c *ColumnCompactor) SealStore() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	payload := ledgerPayload{
		Format: ledgerFormat,
		Seq:    c.seq,
		Limits: c.cfg,
		Stats:  c.statsSnapshotLocked(),
	}
	columnIDs := make([]string, 0, len(c.columns))
	for columnID := range c.columns {
		columnIDs = append(columnIDs, columnID)
	}
	sort.Strings(columnIDs)
	for _, columnID := range columnIDs {
		column := c.columns[columnID]
		payload.Columns = append(payload.Columns, ledgerColumn{
			View:     column.viewFor(columnID),
			PlanSeq:  column.activePlanSeq,
			PageIDs:  cloneStrings(column.pageIDs),
			Codebook: codeEntriesForSeal(c.codeOrders[columnID], column.entries),
		})
	}
	pageIDs := make([]string, 0, len(c.pages))
	for pageID := range c.pages {
		pageIDs = append(pageIDs, pageID)
	}
	sort.Strings(pageIDs)
	for _, pageID := range pageIDs {
		page := c.pages[pageID]
		payload.Pages = append(payload.Pages, ledgerPage{
			View:       page.viewFor(pageID),
			PlanSeq:    page.planSeq,
			Values:     cloneStrings(page.values),
			Codes:      cloneInt32s(c.pageCodes[pageID]),
			WasEncoded: page.wasEncoded,
		})
	}
	planIDs := make([]string, 0, len(c.plans))
	for planID := range c.plans {
		planIDs = append(planIDs, planID)
	}
	sort.Strings(planIDs)
	for _, planID := range planIDs {
		plan := c.plans[planID]
		payload.Plans = append(payload.Plans, ledgerPlan{
			View:   plan.viewFor(planID),
			Seq:    plan.seq,
			Values: cloneStrings(plan.values),
			Pages:  cloneStrings(plan.pages),
		})
	}
	body, err := json.Marshal(&payload)
	if err != nil {
		return nil, ledgerError("encode ledger: %v", err)
	}
	var buffer bytes.Buffer
	buffer.Grow(len(ledgerMagic) + 8 + len(body) + 4)
	buffer.WriteString(ledgerMagic)
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(body)))
	buffer.Write(length[:])
	buffer.Write(body)
	var checksum [4]byte
	binary.BigEndian.PutUint32(checksum[:], crc32.ChecksumIEEE(buffer.Bytes()))
	buffer.Write(checksum[:])
	return buffer.Bytes(), nil
}

// OpenStore replaces the compactor state with a sealed payload after validating
// the complete payload. A malformed payload leaves the compactor untouched.
func (c *ColumnCompactor) OpenStore(data []byte) error {
	payload, err := decodeLedger(data)
	if err != nil {
		return err
	}
	next, err := buildLedger(payload)
	if err != nil {
		return err
	}
	if err := next.validateLocked(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = payload.Limits
	c.seq = payload.Seq
	c.stats = payload.Stats
	c.columns = next.columns
	c.pages = next.pages
	c.plans = next.plans
	c.pageCodes = next.pageCodes
	c.codeOrders = next.codeOrders
	return nil
}

func decodeLedger(data []byte) (*ledgerPayload, error) {
	if len(data) < len(ledgerMagic)+8 {
		return nil, ledgerError("payload is too short")
	}
	if !bytes.HasPrefix(data, []byte(ledgerMagic)) {
		return nil, ledgerError("bad ledger magic")
	}
	position := len(ledgerMagic)
	bodyLength := int(binary.BigEndian.Uint32(data[position : position+4]))
	position += 4
	if bodyLength < 0 || position+bodyLength+4 != len(data) {
		return nil, ledgerError("ledger length does not match payload")
	}
	body := data[position : position+bodyLength]
	expectedChecksum := binary.BigEndian.Uint32(data[position+bodyLength:])
	actualChecksum := crc32.ChecksumIEEE(data[:position+bodyLength])
	if actualChecksum != expectedChecksum {
		return nil, ledgerError("ledger checksum mismatch")
	}
	var payload ledgerPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, ledgerError("decode ledger JSON: %v", err)
	}
	if payload.Format != ledgerFormat {
		return nil, ledgerError("unsupported ledger format %d", payload.Format)
	}
	return &payload, nil
}

func buildLedger(payload *ledgerPayload) (*ColumnCompactor, error) {
	compactor := NewColumnCompactor(payload.Limits)
	compactor.seq = payload.Seq
	compactor.stats = payload.Stats
	for index := range payload.Columns {
		columnData := &payload.Columns[index]
		column := &columnEntry{
			pageIDs:       cloneStrings(columnData.PageIDs),
			entries:       make(map[string]*CodeEntry, len(columnData.Codebook)),
			baseVersion:   columnData.View.BaseVersion,
			values:        columnData.View.Values,
			pending:       columnData.View.Pending,
			activePlanSeq: columnData.PlanSeq,
			state:         columnStateFromPublic(columnData.View.State),
		}
		for entryIndex := range columnData.Codebook {
			entry := columnData.Codebook[entryIndex]
			if _, exists := column.entries[entry.Value]; exists {
				return nil, ledgerError("duplicate codebook value %q", entry.Value)
			}
			entryCopy := entry
			column.entries[entry.Value] = &entryCopy
		}
		compactor.codeOrders[columnData.View.ColumnID] = sortedCodeEntries(column.entries)
		compactor.columns[columnData.View.ColumnID] = column
	}
	for index := range payload.Pages {
		pageData := &payload.Pages[index]
		compactor.pages[pageData.View.PageID] = &pageEntry{
			columnID:    pageData.View.ColumnID,
			values:      cloneStrings(pageData.Values),
			baseVersion: pageData.View.BaseVersion,
			planSeq:     pageData.PlanSeq,
			state:       pageStateFromPublic(pageData.View.State),
			wasEncoded:  pageData.WasEncoded,
		}
		if len(pageData.Codes) != 0 {
			compactor.pageCodes[pageData.View.PageID] = cloneInt32s(pageData.Codes)
		}
	}
	for index := range payload.Plans {
		planData := &payload.Plans[index]
		compactor.plans[planData.View.PlanID] = &planEntry{
			columnID: planData.View.ColumnID,
			pages:    cloneStrings(planData.Pages),
			values:   cloneStrings(planData.Values),
			seq:      planData.Seq,
			version:  planData.View.Version,
			state:    planStateFromPublic(planData.View.State),
		}
	}
	return compactor, nil
}

// Validate checks that columns, pages, plans, codebooks and counters agree.
func (c *ColumnCompactor) Validate() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.validateLocked()
}

func (c *ColumnCompactor) validateLocked() error {
	if !validLimits(c.cfg) {
		return ledgerError("invalid store limits")
	}
	if len(c.columns) > c.cfg.MaxColumns {
		return ledgerError("column count exceeds limit")
	}
	if len(c.pages) > c.cfg.MaxPages {
		return ledgerError("page count exceeds limit")
	}
	for columnID, column := range c.columns {
		if column == nil {
			return ledgerError("column map contains nil")
		}
		if column.state != columnStateOpen && column.state != columnStateCompacting {
			return ledgerError("column %q has invalid state", columnID)
		}
		seenPages := make(map[string]struct{}, len(column.pageIDs))
		var totalRows int64
		for _, pageID := range column.pageIDs {
			if pageID == "" {
				return ledgerError("column %q has an empty page id", columnID)
			}
			if _, duplicate := seenPages[pageID]; duplicate {
				return ledgerError("column %q lists page %q twice", columnID, pageID)
			}
			seenPages[pageID] = struct{}{}
			page, exists := c.pages[pageID]
			if !exists {
				return ledgerError("column %q references missing page %q", columnID, pageID)
			}
			if page.columnID != columnID {
				return ledgerError("page %q does not belong to column %q", pageID, columnID)
			}
			if len(page.values) <= 0 || len(page.values) != page.viewFor(pageID).Rows {
				return ledgerError("page %q row count is inconsistent", pageID)
			}
			if len(page.values) > c.cfg.MaxValuesPerPage {
				return ledgerError("page %q exceeds values-per-page limit", pageID)
			}
			totalRows += int64(len(page.values))
		}
		if column.values != totalRows {
			return ledgerError("column %q value total is inconsistent", columnID)
		}
		if column.baseVersion == 0 {
			if len(column.entries) != 0 || len(c.codeOrders[columnID]) != 0 {
				return ledgerError("column %q at version zero has a codebook", columnID)
			}
		} else if err := validateCodebook(columnID, column.baseVersion, column.entries, c.codeOrders[columnID], c.cfg.MaxCodebookValues); err != nil {
			return err
		}
		if column.state == columnStateCompacting {
			if column.activePlanSeq == 0 {
				return ledgerError("compacting column %q has no plan", columnID)
			}
			plan := c.plans[planIDForSeq(column.activePlanSeq)]
			if plan == nil || plan.seq != column.activePlanSeq || plan.state != planStateBuilding || plan.columnID != columnID {
				return ledgerError("column %q active plan is invalid", columnID)
			}
			if plan.version != column.baseVersion+1 {
				return ledgerError("column %q plan version is not the next base version", columnID)
			}
			if column.pending != len(plan.pages) {
				return ledgerError("column %q pending count disagrees with plan", columnID)
			}
		} else if column.activePlanSeq != 0 || column.pending != 0 {
			return ledgerError("open column %q retains pending bookkeeping", columnID)
		}
	}
	for pageID, page := range c.pages {
		if page == nil {
			return ledgerError("page map contains nil")
		}
		column := c.columns[page.columnID]
		if column == nil {
			return ledgerError("page %q references missing column", pageID)
		}
		codes := c.pageCodes[pageID]
		switch page.state {
		case pageStateRaw:
			if page.baseVersion != 0 || page.planSeq != 0 || page.wasEncoded || len(codes) != 0 {
				return ledgerError("raw page %q has encoded or plan bookkeeping", pageID)
			}
		case pageStateEncoded:
			if page.planSeq != 0 || page.wasEncoded || len(codes) != len(page.values) {
				return ledgerError("encoded page %q has incomplete encoding", pageID)
			}
			if page.baseVersion != column.baseVersion {
				return ErrPageStale
			}
			order := c.codeOrderLocked(page.columnID, column)
			for index, code := range codes {
				if code < 0 || int(code) >= len(order) || order[code].Code != code {
					return ledgerError("encoded page %q references an invalid code", pageID)
				}
				if order[code].Value != page.values[index] {
					return ledgerError("encoded page %q disagrees with its codebook", pageID)
				}
			}
		case pageStatePlanned:
			if page.planSeq == 0 {
				return ledgerError("planned page %q has no plan", pageID)
			}
			plan := c.plans[planIDForSeq(page.planSeq)]
			if plan == nil || plan.state != planStateBuilding {
				return ledgerError("planned page %q references a closed or missing plan", pageID)
			}
			if !containsString(plan.pages, pageID) {
				return ledgerError("plan %q does not contain page %q", plan.viewFor(planIDForSeq(plan.seq)).PlanID, pageID)
			}
			if page.wasEncoded {
				if page.baseVersion != column.baseVersion {
					return ErrPageStale
				}
				if len(codes) != len(page.values) {
					return ledgerError("re-encoding planned page %q keeps an incomplete previous code set", pageID)
				}
				order := c.codeOrderLocked(page.columnID, column)
				for index, code := range codes {
					if code < 0 || int(code) >= len(order) || order[code].Code != code {
						return ledgerError("re-encoding planned page %q retains an invalid previous code", pageID)
					}
					if order[code].Value != page.values[index] {
						return ledgerError("re-encoding planned page %q previous codes disagree with its ledger", pageID)
					}
				}
			} else {
				if page.baseVersion != 0 {
					return ledgerError("raw-origin planned page %q has nonzero base version", pageID)
				}
				if len(codes) != 0 {
					return ledgerError("raw-origin planned page %q already contains published codes", pageID)
				}
			}
		default:
			return ledgerError("page %q has invalid state", pageID)
		}
	}
	for planID, plan := range c.plans {
		if plan == nil || planID != planIDForSeq(plan.seq) {
			return ledgerError("plan map key and sequence disagree")
		}
		column := c.columns[plan.columnID]
		if column == nil {
			return ledgerError("plan %q references missing column", planID)
		}
		if plan.version == 0 || len(plan.pages) == 0 || len(plan.values) == 0 {
			return ledgerError("plan %q has incomplete counts", planID)
		}
		if len(plan.values) > c.cfg.MaxCodebookValues {
			return ledgerError("plan %q exceeds codebook limit", planID)
		}
		seenValues := make(map[string]struct{}, len(plan.values))
		for _, value := range plan.values {
			if _, duplicate := seenValues[value]; duplicate {
				return ledgerError("plan %q has duplicate dictionary value %q", planID, value)
			}
			seenValues[value] = struct{}{}
		}
		seenPages := make(map[string]struct{}, len(plan.pages))
		for _, pageID := range plan.pages {
			if pageID == "" {
				return ledgerError("plan %q has an empty page id", planID)
			}
			if _, duplicate := seenPages[pageID]; duplicate {
				return ledgerError("plan %q lists page %q twice", planID, pageID)
			}
			seenPages[pageID] = struct{}{}
			page, exists := c.pages[pageID]
			if !exists {
				if plan.state == planStateAborted {
					continue
				}
				return ledgerError("plan %q references invalid page %q", planID, pageID)
			}
			if page.columnID != plan.columnID {
				return ledgerError("plan %q references invalid page %q", planID, pageID)
			}
		}
		switch plan.state {
		case planStateBuilding:
			if column.activePlanSeq != plan.seq || column.state != columnStateCompacting {
				return ledgerError("building plan %q is not the column active plan", planID)
			}
			if len(plan.pages) > c.cfg.MaxPendingPages {
				return ledgerError("plan %q exceeds pending page limit", planID)
			}
			for _, pageID := range plan.pages {
				page := c.pages[pageID]
				if page.state != pageStatePlanned || page.planSeq != plan.seq {
					return ledgerError("plan %q membership is not marked planned", planID)
				}
			}
		case planStateApplied:
			if column.baseVersion == plan.version {
				order := c.codeOrderLocked(plan.columnID, column)
				if len(order) != len(plan.values) {
					return ledgerError("applied plan %q does not match current codebook size", planID)
				}
				for index, value := range plan.values {
					if order[index].Code != int32(index) || order[index].Value != value {
						return ledgerError("applied plan %q does not match the current codebook", planID)
					}
				}
			}
		case planStateAborted:
			for _, pageID := range plan.pages {
				page, exists := c.pages[pageID]
				if exists && page.planSeq == plan.seq {
					return ledgerError("aborted plan %q still owns a page", planID)
				}
			}
		default:
			return ledgerError("plan %q has invalid state", planID)
		}
	}
	return nil
}

func validateCodebook(columnID string, version uint64, entries map[string]*CodeEntry, order []*CodeEntry, maxValues int) error {
	if len(entries) > maxValues {
		return ledgerError("codebook for column %q exceeds %d entries", columnID, maxValues)
	}
	if len(order) != 0 && len(order) != len(entries) {
		return ledgerError("codebook order size disagrees with entries for column %q", columnID)
	}
	if len(order) == 0 {
		order = sortedCodeEntries(entries)
	}
	if len(order) != len(entries) {
		return ledgerError("codebook order is incomplete for column %q", columnID)
	}
	for index, entry := range order {
		if entry == nil {
			return ledgerError("codebook for column %q contains a nil entry", columnID)
		}
		if entry.ColumnID != columnID || entry.Version != version {
			return ledgerError("codebook entry %q has wrong column or version", entry.Value)
		}
		if entry.Code != int32(index) {
			return ledgerError("codebook for column %q is not contiguous at code %d", columnID, index)
		}
		source, exists := entries[entry.Value]
		if !exists || source.Code != entry.Code {
			return ledgerError("codebook value %q is not indexed consistently", entry.Value)
		}
	}
	return nil
}
