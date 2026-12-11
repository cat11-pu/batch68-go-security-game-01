package task

import (
	"fmt"
	"sort"
	"strings"
)

// Screen compares one enrolled account against the current watchlist
// publications and opens a screening case.
func (l *ScreeningLedger) Screen(account string) (Case, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	enrolled, ok := l.accounts[account]
	if !ok {
		l.stats.Rejections++
		return Case{}, ErrAccountUnknown
	}
	if len(l.current) == 0 {
		l.stats.Rejections++
		return Case{}, ErrNoPublication
	}

	lists := make([]string, 0, len(l.current))
	for list := range l.current {
		lists = append(lists, list)
	}
	sort.Strings(lists)

	candidates := 0
	for _, list := range lists {
		candidates += len(l.current[list].byName[enrolled.view.Name])
	}
	if candidates > l.limits.MaxCandidates {
		l.stats.CandidateCaps++
		l.stats.Rejections++
		return Case{}, ErrCandidateCap
	}

	matches := 0
	selected := l.current[lists[0]]
	selectedMatched := false
	for _, list := range lists {
		pub := l.current[list]
		matchedThisList := false
		for _, index := range pub.byName[enrolled.view.Name] {
			if pub.entries[index].Country != enrolled.view.Country {
				continue
			}
			matches++
			matchedThisList = true
		}
		if matchedThisList && !selectedMatched {
			selected = pub
			selectedMatched = true
		}
	}

	pending := matches > 0
	if pending && l.stats.OpenCases >= l.limits.MaxOpenCases {
		l.stats.Rejections++
		return Case{}, ErrOpenCaseCap
	}

	var id string
	for {
		l.seq++
		id = fmt.Sprintf("case-%016d", l.seq)
		if _, exists := l.cases[id]; !exists {
			break
		}
	}
	state := CaseCleared
	if pending {
		state = CasePending
	}
	view := Case{
		ID:          id,
		Account:     account,
		List:        selected.view.List,
		ListVersion: selected.view.Version,
		Basis:       l.revision,
		Matches:     matches,
		Candidates:  candidates,
		State:       state,
	}
	l.cases[id] = &caseEntry{view: view}
	enrolled.caseIDs = append(enrolled.caseIDs, id)
	if pending {
		enrolled.pending++
	}
	l.stats.Screenings++
	l.stats.Cases = len(l.cases)
	if pending {
		l.stats.OpenCases++
	} else {
		l.stats.Cleared++
	}
	l.refreshAccountLocked(account)
	return view, nil
}

// Case returns one screening case by its identifier.
func (l *ScreeningLedger) Case(id string) (Case, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.cases[id]
	if !ok {
		return Case{}, false
	}
	return entry.view, true
}

// CasesOf lists the screening cases of one account in ascending order.
func (l *ScreeningLedger) CasesOf(account string) ([]Case, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.accounts[account]
	if !ok {
		return nil, ErrAccountUnknown
	}
	ids := append([]string(nil), entry.caseIDs...)
	sort.Strings(ids)
	out := make([]Case, 0, len(ids))
	for _, id := range ids {
		if c, ok := l.cases[id]; ok {
			out = append(out, c.view)
		}
	}
	return out, nil
}

// Adjudicate closes one pending case as cleared or blocked.
func (l *ScreeningLedger) Adjudicate(caseID, verdict, note string) (Case, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry, ok := l.cases[caseID]
	if !ok {
		return Case{}, ErrCaseUnknown
	}
	if verdict != VerdictClear && verdict != VerdictBlock {
		return Case{}, ErrInvalidVerdict
	}
	if strings.TrimSpace(note) == "" {
		return Case{}, ErrNoteRequired
	}
	if entry.view.State != CasePending {
		return Case{}, ErrCaseDecided
	}

	entry.view.Basis = l.revision
	if current, ok := l.current[entry.view.List]; ok {
		entry.view.ListVersion = current.view.Version
	}
	entry.view.Note = note
	entry.view.Verdict = verdict
	account := l.accounts[entry.view.Account]
	account.pending--
	if verdict == VerdictBlock {
		entry.view.State = CaseBlocked
		account.blocked++
	} else {
		entry.view.State = CaseCleared
	}
	l.refreshAccountLocked(entry.view.Account)
	l.refreshCaseStatsLocked()
	return entry.view, nil
}

// ReopenCase returns one cleared case to pending.
func (l *ScreeningLedger) ReopenCase(caseID, note string) (Case, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry, ok := l.cases[caseID]
	if !ok {
		return Case{}, ErrCaseUnknown
	}
	switch entry.view.State {
	case CasePending:
		return Case{}, ErrCaseOpen
	case CaseBlocked:
		return Case{}, ErrCaseDecided
	}

	entry.view.State = CasePending
	entry.view.Verdict = ""
	entry.view.Note = note
	l.accounts[entry.view.Account].pending++
	l.stats.Reopened++
	l.refreshAccountLocked(entry.view.Account)
	l.refreshCaseStatsLocked()
	return entry.view, nil
}

// OpenCases reports how many cases are still pending.
func (l *ScreeningLedger) OpenCases() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats.OpenCases
}

// BlockedAccounts reports how many accounts are currently blocked.
func (l *ScreeningLedger) BlockedAccounts() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	count := 0
	for _, account := range l.accounts {
		if account.view.State == AccountBlocked {
			count++
		}
	}
	return count
}

// CaseCount reports how many screening cases the ledger holds.
func (l *ScreeningLedger) CaseCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.cases)
}
