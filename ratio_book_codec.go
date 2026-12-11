package task

import (
	"encoding/json"
	"sort"
)

const (
	ratioBookMagic   = "gsb.batch69.audio-resample-ratio-book"
	ratioBookVersion = 1
)

type ratioBookDTO struct {
	Magic      string             `json:"magic"`
	Version    int                `json:"version"`
	Stats      BridgeStats        `json:"stats"`
	Domains    []domainBookDTO    `json:"domains"`
	Converters []converterBookDTO `json:"converters"`
}

type domainBookDTO struct {
	View DomainView `json:"view"`
}

type converterBookDTO struct {
	View      ConverterView `json:"view"`
	LastBlock int           `json:"last_block"`
	Pending   *StepView     `json:"pending"`
}

// FreezeRatioBook serializes the domains, converters, drifts, anchors, epochs,
// pending steps, slip ledgers and counters as stable JSON bytes.
func (b *RateBridge) FreezeRatioBook() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	book := ratioBookDTO{
		Magic:   ratioBookMagic,
		Version: ratioBookVersion,
		Stats:   b.statsSnapshotLocked(),
	}

	domainIDs := make([]string, 0, len(b.domains))
	for id := range b.domains {
		domainIDs = append(domainIDs, id)
	}
	sort.Strings(domainIDs)
	for _, id := range domainIDs {
		book.Domains = append(book.Domains, domainBookDTO{View: b.domains[id].view})
	}

	converterIDs := make([]string, 0, len(b.converters))
	for id := range b.converters {
		converterIDs = append(converterIDs, id)
	}
	sort.Strings(converterIDs)
	for _, id := range converterIDs {
		row := b.converters[id]
		book.Converters = append(book.Converters, converterBookDTO{
			View:      converterViewLocked(row),
			LastBlock: row.lastBlock,
			Pending:   row.pending,
		})
	}

	data, err := json.Marshal(book)
	if err != nil {
		return nil, ErrBadRatioBook
	}
	return data, nil
}

// ThawRatioBook validates and replaces the complete bridge. A malformed or
// internally inconsistent book returns ErrBadRatioBook without changing b.
func (b *RateBridge) ThawRatioBook(data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	var book ratioBookDTO
	if err := json.Unmarshal(data, &book); err != nil {
		return ErrBadRatioBook
	}
	if book.Magic != ratioBookMagic || book.Version != ratioBookVersion {
		return ErrBadRatioBook
	}

	candidate, err := rebuildRatioBook(&book, b.limits)
	if err != nil {
		return ErrBadRatioBook
	}

	b.domains = candidate.domains
	b.converters = candidate.converters
	b.stats = candidate.stats
	return nil
}

func rebuildRatioBook(book *ratioBookDTO, limits BridgeLimits) (*RateBridge, error) {
	if len(book.Domains) > limits.MaxDomains || len(book.Converters) > limits.MaxConverters {
		return nil, ErrBadRatioBook
	}

	domains := make(map[string]*domainRow, len(book.Domains))
	for _, item := range book.Domains {
		view := item.View
		if view.DomainID == "" || view.NominalHz <= 0 || view.Epoch == 0 || view.AnchoredBlock < 0 {
			return nil, ErrBadRatioBook
		}
		if absoluteInt64(view.DriftPPM) > int64(limits.MaxDriftPPM) {
			return nil, ErrBadRatioBook
		}
		if _, exists := domains[view.DomainID]; exists {
			return nil, ErrBadRatioBook
		}
		domains[view.DomainID] = &domainRow{view: view}
	}

	converters := make(map[string]*converterRow, len(book.Converters))
	incidentCounts := make(map[string]int, len(domains))

	for _, item := range book.Converters {
		view := item.View
		if view.ConverterID == "" {
			return nil, ErrBadRatioBook
		}
		if _, exists := converters[view.ConverterID]; exists {
			return nil, ErrBadRatioBook
		}
		if view.BaseRatioPPM < minRatioPPM || view.BaseRatioPPM > maxRatioPPM {
			return nil, ErrBadRatioBook
		}
		if view.Slipped < 0 || item.LastBlock < 0 {
			return nil, ErrBadRatioBook
		}

		source, sourceExists := domains[view.SourceDomain]
		if !sourceExists {
			return nil, ErrBadRatioBook
		}
		_, sinkExists := domains[view.SinkDomain]
		if !sinkExists {
			return nil, ErrBadRatioBook
		}
		if view.SourceDomain == view.SinkDomain {
			return nil, ErrBadRatioBook
		}
		if view.Epoch == 0 || view.Epoch > source.view.Epoch {
			return nil, ErrBadRatioBook
		}
		if view.Pending != (item.Pending != nil) {
			return nil, ErrBadRatioBook
		}

		var pending *StepView
		if item.Pending != nil {
			step := *item.Pending
			if step.ConverterID != view.ConverterID ||
				step.Block <= 0 ||
				step.InputFrames <= 0 ||
				step.RatioPPM != view.BaseRatioPPM ||
				step.Epoch == 0 ||
				step.Epoch > source.view.Epoch {
				return nil, ErrBadRatioBook
			}
			expectedOutput, expectedSlip := calculateStepFrames(
				step.InputFrames,
				step.RatioPPM,
				step.DriftPPM,
			)
			if step.OutputFrames != expectedOutput || step.Slip != expectedSlip {
				return nil, ErrBadRatioBook
			}
			pending = &step
		}

		converters[view.ConverterID] = &converterRow{
			view:      view,
			lastBlock: item.LastBlock,
			pending:   pending,
		}
		source.edges = append(source.edges, domainEdge{
			converterID: view.ConverterID,
			sinkDomain:  view.SinkDomain,
		})
		incidentCounts[view.SourceDomain]++
		incidentCounts[view.SinkDomain]++
	}

	for id, domain := range domains {
		if domain.view.Converters != incidentCounts[id] {
			return nil, ErrBadRatioBook
		}
	}
	if !ratioBookGraphAcyclic(domains) {
		return nil, ErrBadRatioBook
	}

	stats := book.Stats
	stats.Domains = len(domains)
	stats.Converters = len(converters)
	stats.Active = len(converters)
	stats.Pending = 0
	for _, row := range converters {
		if row.pending != nil {
			stats.Pending++
		}
	}

	return &RateBridge{
		limits:     limits,
		domains:    domains,
		converters: converters,
		stats:      stats,
	}, nil
}

func ratioBookGraphAcyclic(domains map[string]*domainRow) bool {
	indegree := make(map[string]int, len(domains))
	queue := make([]string, 0, len(domains))

	for id := range domains {
		indegree[id] = 0
	}
	for _, domain := range domains {
		for _, edge := range domain.edges {
			indegree[edge.sinkDomain]++
		}
	}
	for id, degree := range indegree {
		if degree == 0 {
			queue = append(queue, id)
		}
	}

	processed := 0
	for len(queue) > 0 {
		id := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		processed++

		for _, edge := range domains[id].edges {
			indegree[edge.sinkDomain]--
			if indegree[edge.sinkDomain] == 0 {
				queue = append(queue, edge.sinkDomain)
			}
		}
	}
	return processed == len(domains)
}
