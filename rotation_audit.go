package task

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// Stats reports the counters of the ledger.
func (l *RotationLedger) Stats() LedgerStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats
}

// ExportLedger exports accounts, chains, leases and counters as one opaque
// byte string.
func (l *RotationLedger) ExportLedger() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	accountIDs := make([]string, 0, len(l.accounts))
	for id := range l.accounts {
		accountIDs = append(accountIDs, id)
	}
	sort.Strings(accountIDs)

	state := ledgerState{
		Limits:   l.limits,
		Seq:      l.seq,
		Accounts: make([]AccountView, 0, len(accountIDs)),
		Chains:   make([]ChainView, 0, len(l.chains)),
		Leases:   make([]LeaseView, 0, len(l.leases)),
		Stats:    l.stats,
	}
	for _, accountID := range accountIDs {
		account := l.accounts[accountID]
		state.Accounts = append(state.Accounts, account.view)
		for _, chainID := range account.chainIDs {
			chain := l.chains[chainID]
			if chain == nil {
				continue
			}
			state.Chains = append(state.Chains, chain.view)
			for _, leaseID := range chain.leaseIDs {
				if lease := l.leases[leaseID]; lease != nil {
					state.Leases = append(state.Leases, lease.view)
				}
			}
		}
	}
	return encodeLedgerState(state)
}

// LoadLedger validates an exported ledger as a whole and atomically replaces
// the current state. A malformed or internally inconsistent payload returns
// ErrBadLedger and leaves the live ledger untouched.
func (l *RotationLedger) LoadLedger(data []byte) error {
	if len(strings.TrimSpace(string(data))) == 0 {
		return fmt.Errorf("%w: empty ledger", ErrBadLedger)
	}

	var state ledgerState
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&state); err != nil {
		return fmt.Errorf("%w: %v", ErrBadLedger, err)
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return fmt.Errorf("%w: trailing ledger data", ErrBadLedger)
		}
		return fmt.Errorf("%w: %v", ErrBadLedger, err)
	}

	if err := validateLedgerState(&state); err != nil {
		return fmt.Errorf("%w: %v", ErrBadLedger, err)
	}
	restored := buildLedgerState(&state)

	l.mu.Lock()
	defer l.mu.Unlock()
	l.limits = state.Limits
	l.seq = restored.seq
	l.accounts = restored.accounts
	l.chains = restored.chains
	l.leases = restored.leases
	l.stats = state.Stats
	return nil
}

// validateLedgerState reconciles every serialized record against the others:
// identities, references, generation/floor boundaries, lineage epochs, lease
// states and the aggregate counters. It never mutates the input.
func validateLedgerState(state *ledgerState) error {
	if !validLimits(state.Limits) {
		return fmt.Errorf("limits must all be positive")
	}

	accounts := make(map[string]AccountView, len(state.Accounts))
	for i := range state.Accounts {
		account := state.Accounts[i]
		if account.ID == "" || account.Device == "" {
			return fmt.Errorf("account with empty identity")
		}
		if _, exists := accounts[account.ID]; exists {
			return fmt.Errorf("duplicate account %q", account.ID)
		}
		if account.DeviceGeneration < 1 {
			return fmt.Errorf("account %q has invalid device generation", account.ID)
		}
		if account.Chains < 0 || account.OpenChains < 0 || account.OpenChains > account.Chains {
			return fmt.Errorf("account %q has inconsistent chain counters", account.ID)
		}
		accounts[account.ID] = account
	}
	if len(accounts) > state.Limits.MaxAccounts {
		return fmt.Errorf("account count exceeds MaxAccounts")
	}

	chains := make(map[string]ChainView, len(state.Chains))
	chainsByAccount := make(map[string][]ChainView)
	for i := range state.Chains {
		chain := state.Chains[i]
		if chain.ID == "" {
			return fmt.Errorf("chain with empty id")
		}
		if _, exists := chains[chain.ID]; exists {
			return fmt.Errorf("duplicate chain %q", chain.ID)
		}
		account, ok := accounts[chain.Account]
		if !ok {
			return fmt.Errorf("chain %q references unknown account %q", chain.ID, chain.Account)
		}
		if chain.Device == "" {
			return fmt.Errorf("chain %q has empty device", chain.ID)
		}
		if chain.DeviceGeneration < 1 || chain.Epoch < 1 || chain.Floor < 1 {
			return fmt.Errorf("chain %q has non-positive generation or epoch", chain.ID)
		}
		if chain.Floor > chain.Epoch+1 {
			return fmt.Errorf("chain %q floor %d exceeds epoch boundary %d", chain.ID, chain.Floor, chain.Epoch+1)
		}
		if chain.Rotations < 0 {
			return fmt.Errorf("chain %q has negative rotations", chain.ID)
		}
		switch chain.State {
		case ChainOpen, ChainSealed, ChainQuarantined:
		default:
			return fmt.Errorf("chain %q has unknown state %q", chain.ID, chain.State)
		}
		if chain.DeviceGeneration > account.DeviceGeneration {
			return fmt.Errorf("chain %q device generation is ahead of its account", chain.ID)
		}
		chains[chain.ID] = chain
		chainsByAccount[chain.Account] = append(chainsByAccount[chain.Account], chain)
	}

	leases := make(map[string]LeaseView, len(state.Leases))
	leasesByChain := make(map[string][]LeaseView)
	for i := range state.Leases {
		lease := state.Leases[i]
		if lease.ID == "" {
			return fmt.Errorf("lease with empty id")
		}
		if _, exists := leases[lease.ID]; exists {
			return fmt.Errorf("duplicate lease %q", lease.ID)
		}
		chain, ok := chains[lease.Chain]
		if !ok {
			return fmt.Errorf("lease %q references unknown chain %q", lease.ID, lease.Chain)
		}
		if lease.Account != chain.Account {
			return fmt.Errorf("lease %q account does not match its chain", lease.ID)
		}
		if lease.Epoch < 1 || lease.Epoch > chain.Epoch {
			return fmt.Errorf("lease %q epoch %d is outside chain %q epoch %d", lease.ID, lease.Epoch, chain.ID, chain.Epoch)
		}
		if lease.Device == "" || lease.Device != chain.Device ||
			lease.DeviceGeneration != chain.DeviceGeneration {
			return fmt.Errorf("lease %q device binding diverges from chain %q", lease.ID, chain.ID)
		}
		switch lease.State {
		case LeaseIssued, LeaseSpent, LeaseRetired:
		default:
			return fmt.Errorf("lease %q has unknown state %q", lease.ID, lease.State)
		}
		leases[lease.ID] = lease
		leasesByChain[lease.Chain] = append(leasesByChain[lease.Chain], lease)
	}

	openChains := 0
	quarantinedChains := 0
	totalRotations := 0
	retiredLeases := 0
	for chainID, chain := range chains {
		if chain.State == ChainOpen {
			openChains++
		}
		if chain.State == ChainQuarantined {
			quarantinedChains++
		}
		totalRotations += chain.Rotations

		lineage := leasesByChain[chainID]
		if len(lineage) != chain.Epoch {
			return fmt.Errorf("chain %q has %d lease records but epoch %d", chainID, len(lineage), chain.Epoch)
		}
		epochs := make(map[int]bool, len(lineage))
		issued := 0
		spent := 0
		retired := 0
		issuedEpoch := 0
		for _, lease := range lineage {
			if epochs[lease.Epoch] {
				return fmt.Errorf("chain %q has duplicate epoch %d", chainID, lease.Epoch)
			}
			epochs[lease.Epoch] = true
			switch lease.State {
			case LeaseIssued:
				issued++
				issuedEpoch = lease.Epoch
			case LeaseSpent:
				spent++
			case LeaseRetired:
				retired++
				retiredLeases++
			}
		}
		for epoch := 1; epoch <= chain.Epoch; epoch++ {
			if !epochs[epoch] {
				return fmt.Errorf("chain %q is missing epoch %d", chainID, epoch)
			}
		}
		if spent != chain.Rotations {
			return fmt.Errorf("chain %q has %d spent leases but %d rotations", chainID, spent, chain.Rotations)
		}
		if issued > 1 {
			return fmt.Errorf("chain %q has %d issued leases", chainID, issued)
		}
		if chain.State != ChainOpen && issued != 0 {
			return fmt.Errorf("terminal chain %q still has an issued lease", chainID)
		}
		if issued == 1 && issuedEpoch != chain.Epoch {
			return fmt.Errorf("chain %q live lease is not the head epoch", chainID)
		}
		if chain.State == ChainOpen && issued == 0 && chain.Floor != chain.Epoch+1 {
			return fmt.Errorf("rebound open chain %q floor must equal epoch+1", chainID)
		}
		if issued == 1 && chain.Floor > issuedEpoch {
			return fmt.Errorf("chain %q floor is above its live lease epoch", chainID)
		}
	}

	rebinds := 0
	for accountID, account := range accounts {
		accountChains := chainsByAccount[accountID]
		if account.Chains != len(accountChains) {
			return fmt.Errorf("account %q chain count does not match records", accountID)
		}
		accountOpen := 0
		for _, chain := range accountChains {
			if chain.State == ChainOpen {
				accountOpen++
			}
		}
		if account.OpenChains != accountOpen {
			return fmt.Errorf("account %q open chain count does not match records", accountID)
		}
		if len(accountChains) > state.Limits.MaxChainsPerAccount {
			return fmt.Errorf("account %q exceeds MaxChainsPerAccount", accountID)
		}
		rebinds += account.DeviceGeneration - 1
	}

	stats := state.Stats
	if stats.Accounts < 0 || stats.Chains < 0 || stats.OpenChains < 0 || stats.Leases < 0 ||
		stats.Rotations < 0 || stats.Replays < 0 || stats.Quarantined < 0 || stats.Retired < 0 ||
		stats.Rebinds < 0 || stats.Rejections < 0 || stats.FenceChecks < 0 {
		return fmt.Errorf("ledger counters must be non-negative")
	}
	if stats.Accounts != len(accounts) || stats.Chains != len(chains) || stats.Leases != len(leases) {
		return fmt.Errorf("record counters do not match serialized entities")
	}
	if stats.OpenChains != openChains || stats.Rotations != totalRotations ||
		stats.Quarantined != quarantinedChains || stats.Retired != retiredLeases ||
		stats.Rebinds != rebinds {
		return fmt.Errorf("activity counters are inconsistent with the records")
	}
	if stats.Replays > quarantinedChains {
		return fmt.Errorf("replay counter exceeds quarantined chains")
	}
	return nil
}

// restoredLedger is the fully rebuilt in-memory state of a validated ledger.
type restoredLedger struct {
	seq      uint64
	accounts map[string]*accountEntry
	chains   map[string]*chainEntry
	leases   map[string]*leaseEntry
}

// buildLedgerState reconstructs the indexed maps and canonical lineage order
// from a validated serialized state.
func buildLedgerState(state *ledgerState) *restoredLedger {
	restored := &restoredLedger{
		seq:      state.Seq,
		accounts: make(map[string]*accountEntry, len(state.Accounts)),
		chains:   make(map[string]*chainEntry, len(state.Chains)),
		leases:   make(map[string]*leaseEntry, len(state.Leases)),
	}
	for i := range state.Accounts {
		view := state.Accounts[i]
		restored.accounts[view.ID] = &accountEntry{view: view}
	}
	for i := range state.Chains {
		view := state.Chains[i]
		restored.chains[view.ID] = &chainEntry{view: view}
	}
	for i := range state.Leases {
		view := state.Leases[i]
		restored.leases[view.ID] = &leaseEntry{view: view}
	}
	for _, lease := range state.Leases {
		chain := restored.chains[lease.Chain]
		chain.leaseIDs = append(chain.leaseIDs, lease.ID)
	}
	for _, chain := range state.Chains {
		account := restored.accounts[chain.Account]
		account.chainIDs = append(account.chainIDs, chain.ID)
	}

	for _, chain := range restored.chains {
		sort.Slice(chain.leaseIDs, func(i, j int) bool {
			left := restored.leases[chain.leaseIDs[i]].view.Epoch
			right := restored.leases[chain.leaseIDs[j]].view.Epoch
			return left < right
		})
	}
	for _, account := range restored.accounts {
		sort.Slice(account.chainIDs, func(i, j int) bool {
			leftKey, leftOK := idSequence(account.chainIDs[i])
			rightKey, rightOK := idSequence(account.chainIDs[j])
			if leftOK != rightOK {
				return leftOK
			}
			if leftOK && rightOK && leftKey != rightKey {
				return leftKey < rightKey
			}
			return account.chainIDs[i] < account.chainIDs[j]
		})
		for _, chainID := range account.chainIDs {
			chain := restored.chains[chainID]
			if chain.view.State == ChainOpen && chain.view.DeviceGeneration == account.view.DeviceGeneration {
				account.liveChains++
			}
		}
	}

	for _, chain := range state.Chains {
		if sequence, ok := idSequence(chain.ID); ok && sequence > restored.seq {
			restored.seq = sequence
		}
	}
	for _, lease := range state.Leases {
		if sequence, ok := idSequence(lease.ID); ok && sequence > restored.seq {
			restored.seq = sequence
		}
	}
	return restored
}

// idSequence extracts the monotonic numeric suffix of an identifier shaped
// like "prefix-123".
func idSequence(id string) (uint64, bool) {
	dash := strings.LastIndexByte(id, '-')
	if dash <= 0 || dash == len(id)-1 {
		return 0, false
	}
	sequence, err := strconv.ParseUint(id[dash+1:], 10, 64)
	if err != nil {
		return 0, false
	}
	return sequence, true
}

// ledgerState is the serialized form written by ExportLedger.
type ledgerState struct {
	Limits   Limits
	Seq      uint64
	Accounts []AccountView
	Chains   []ChainView
	Leases   []LeaseView
	Stats    LedgerStats
}

// encodeLedgerState encodes a ledger state record.
func encodeLedgerState(state ledgerState) ([]byte, error) {
	return json.Marshal(state)
}

// validLimits reports whether the limits are usable.
func validLimits(limits Limits) bool {
	return limits.MaxAccounts > 0 && limits.MaxChainsPerAccount > 0 &&
		limits.MaxRotationsPerChain > 0 && limits.MaxFenceChecks > 0
}
