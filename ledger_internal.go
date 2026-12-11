package task

import (
	"sort"
	"strings"
)

func copySanctionEntries(entries []SanctionEntry) []SanctionEntry {
	out := make([]SanctionEntry, len(entries))
	copy(out, entries)
	return out
}

func (l *ScreeningLedger) refreshAccountLocked(account string) {
	entry, ok := l.accounts[account]
	if !ok {
		return
	}
	entry.view.Cases = len(entry.caseIDs)
	entry.view.OpenCases = entry.pending
	switch {
	case entry.blocked > 0:
		entry.view.State = AccountBlocked
	case entry.pending > 0:
		entry.view.State = AccountReview
	default:
		entry.view.State = AccountClear
	}
}

func (l *ScreeningLedger) refreshCaseStatsLocked() {
	l.stats.Cases = len(l.cases)
	l.stats.OpenCases = 0
	l.stats.Cleared = 0
	l.stats.Blocked = 0
	for _, entry := range l.cases {
		switch entry.view.State {
		case CasePending:
			l.stats.OpenCases++
		case CaseCleared:
			l.stats.Cleared++
		case CaseBlocked:
			l.stats.Blocked++
		}
	}
}

func (l *ScreeningLedger) refreshEntryStatsLocked() {
	l.stats.Publications = len(l.publications)
	l.stats.Entries = 0
	for _, pub := range l.current {
		l.stats.Entries += len(pub.entries)
	}
}

func (l *ScreeningLedger) reopenClearedLocked(revision int) int {
	reopened := 0
	affected := make(map[string]struct{})
	for _, entry := range l.cases {
		if entry.view.State != CaseCleared || entry.view.Basis >= revision {
			continue
		}
		if account, ok := l.accounts[entry.view.Account]; ok {
			account.pending++
		}
		entry.view.State = CasePending
		entry.view.Verdict = ""
		entry.view.Note = ""
		affected[entry.view.Account] = struct{}{}
		reopened++
	}
	for account := range affected {
		l.refreshAccountLocked(account)
	}
	l.refreshCaseStatsLocked()
	return reopened
}

func ledgerFromState(state screeningState) (*ScreeningLedger, error) {
	if !validLimits(state.Limits) || state.Revision < 0 {
		return nil, ErrBadLedger
	}
	if !validStats(state.Stats) {
		return nil, ErrBadLedger
	}

	l := NewScreeningLedger(state.Limits)
	l.seq = state.Seq
	l.revision = state.Revision

	for _, publication := range state.Publications {
		view := publication.View
		if strings.TrimSpace(view.List) == "" || view.Version <= 0 || view.Reopened < 0 {
			return nil, ErrBadLedger
		}
		switch view.State {
		case ListingCurrent, ListingSuperseded, ListingRetired:
		default:
			return nil, ErrBadLedger
		}
		if view.Entries != len(publication.Entries) {
			return nil, ErrBadLedger
		}

		byID := make(map[string]struct{}, len(publication.Entries))
		byName := make(map[string][]int, len(publication.Entries))
		for i, entry := range publication.Entries {
			if strings.TrimSpace(entry.EntryID) == "" || strings.TrimSpace(entry.Name) == "" ||
				strings.TrimSpace(entry.Program) == "" || strings.TrimSpace(entry.Country) == "" {
				return nil, ErrBadLedger
			}
			if _, exists := byID[entry.EntryID]; exists {
				return nil, ErrBadLedger
			}
			byID[entry.EntryID] = struct{}{}
			byName[entry.Name] = append(byName[entry.Name], i)
		}

		key := publicationKey{list: view.List, version: view.Version}
		if _, exists := l.publications[key]; exists {
			return nil, ErrBadLedger
		}
		l.publications[key] = &publicationEntry{
			view:    view,
			entries: copySanctionEntries(publication.Entries),
			byID:    byID,
			byName:  byName,
		}
	}

	if state.Revision != len(l.publications) {
		return nil, ErrBadLedger
	}

	byList := make(map[string][]*publicationEntry)
	for _, pub := range l.publications {
		byList[pub.view.List] = append(byList[pub.view.List], pub)
	}
	for list, pubs := range byList {
		sort.Slice(pubs, func(i, j int) bool { return pubs[i].view.Version < pubs[j].view.Version })
		for i, pub := range pubs {
			if i < len(pubs)-1 {
				if pub.view.State != ListingSuperseded {
					return nil, ErrBadLedger
				}
				pub.byID = nil
				pub.byName = nil
				continue
			}
			switch pub.view.State {
			case ListingCurrent:
				l.current[list] = pub
			case ListingRetired:
				pub.byID = nil
				pub.byName = nil
			default:
				return nil, ErrBadLedger
			}
		}
		l.latest[list] = pubs[len(pubs)-1]
	}

	for _, view := range state.Accounts {
		if strings.TrimSpace(view.ID) == "" || strings.TrimSpace(view.Name) == "" ||
			strings.TrimSpace(view.Country) == "" || view.Cases < 0 || view.OpenCases < 0 {
			return nil, ErrBadLedger
		}
		switch view.State {
		case AccountClear, AccountReview, AccountBlocked:
		default:
			return nil, ErrBadLedger
		}
		if _, exists := l.accounts[view.ID]; exists {
			return nil, ErrBadLedger
		}
		l.accounts[view.ID] = &accountEntry{view: view}
	}

	for _, view := range state.Cases {
		if strings.TrimSpace(view.ID) == "" || strings.TrimSpace(view.Account) == "" ||
			strings.TrimSpace(view.List) == "" || view.ListVersion <= 0 ||
			view.Basis < 0 || view.Basis > state.Revision ||
			view.Matches < 0 || view.Candidates < 0 || view.Matches > view.Candidates {
			return nil, ErrBadLedger
		}
		account, ok := l.accounts[view.Account]
		if !ok {
			return nil, ErrBadLedger
		}
		if _, ok := l.publications[publicationKey{list: view.List, version: view.ListVersion}]; !ok {
			return nil, ErrBadLedger
		}
		if _, exists := l.cases[view.ID]; exists {
			return nil, ErrBadLedger
		}
		switch view.State {
		case CasePending:
			if view.Verdict != "" {
				return nil, ErrBadLedger
			}
		case CaseCleared:
			if view.Verdict != "" && view.Verdict != VerdictClear {
				return nil, ErrBadLedger
			}
		case CaseBlocked:
			if view.Verdict != VerdictBlock || strings.TrimSpace(view.Note) == "" {
				return nil, ErrBadLedger
			}
		default:
			return nil, ErrBadLedger
		}
		l.cases[view.ID] = &caseEntry{view: view}
		account.caseIDs = append(account.caseIDs, view.ID)
		switch view.State {
		case CasePending:
			account.pending++
		case CaseBlocked:
			account.blocked++
		}
	}

	for id, account := range l.accounts {
		original := account.view
		sort.Strings(account.caseIDs)
		l.refreshAccountLocked(id)
		if account.view != original {
			return nil, ErrBadLedger
		}
	}

	expected := LedgerStats{
		Accounts:     len(l.accounts),
		Publications: len(l.publications),
		Cases:        len(l.cases),
	}
	for _, pub := range l.current {
		expected.Entries += len(pub.entries)
	}
	for _, entry := range l.cases {
		switch entry.view.State {
		case CasePending:
			expected.OpenCases++
		case CaseCleared:
			expected.Cleared++
		case CaseBlocked:
			expected.Blocked++
		}
	}
	if state.Stats.Accounts != expected.Accounts ||
		state.Stats.Publications != expected.Publications ||
		state.Stats.Entries != expected.Entries ||
		state.Stats.Cases != expected.Cases ||
		state.Stats.OpenCases != expected.OpenCases ||
		state.Stats.Cleared != expected.Cleared ||
		state.Stats.Blocked != expected.Blocked {
		return nil, ErrBadLedger
	}

	l.stats = state.Stats
	return l, nil
}

func validStats(stats LedgerStats) bool {
	return stats.Accounts >= 0 && stats.Publications >= 0 && stats.Entries >= 0 &&
		stats.Cases >= 0 && stats.OpenCases >= 0 && stats.Cleared >= 0 &&
		stats.Blocked >= 0 && stats.Reopened >= 0 && stats.Screenings >= 0 &&
		stats.Rejections >= 0 && stats.CandidateCaps >= 0
}
