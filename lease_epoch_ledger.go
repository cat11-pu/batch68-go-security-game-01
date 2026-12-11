package task

import "fmt"

// fenceRecordCount is the fixed number of epoch/floor scalar records one
// rotation reconciles in O(1): the chain floor, the presented lease epoch
// and the chain head epoch. Device binding and the rotation quota are
// separate gates and never walk the lineage.
const fenceRecordCount = 3

// nextIDLocked allocates the next opaque identifier from the monotonic
// sequence. Callers must hold l.mu.
func (l *RotationLedger) nextIDLocked(prefix string) string {
	l.seq++
	return fmt.Sprintf("%s-%d", prefix, l.seq)
}

// retireLeaseLocked moves one issued lease to the retired state and accounts
// for the retirement. Spent and already retired leases are untouched.
func (l *RotationLedger) retireLeaseLocked(lease *leaseEntry) {
	if lease.view.State != LeaseIssued {
		return
	}
	lease.view.State = LeaseRetired
	l.stats.Retired++
}

// retireChainOutstandingLocked retires every issued lease of one chain and
// returns the number of leases retired.
func (l *RotationLedger) retireChainOutstandingLocked(chain *chainEntry) int {
	retired := 0
	for _, leaseID := range chain.leaseIDs {
		lease := l.leases[leaseID]
		if lease == nil {
			continue
		}
		if lease.view.State == LeaseIssued {
			l.retireLeaseLocked(lease)
			retired++
		}
	}
	return retired
}

// moveChainTerminalLocked retires the outstanding leases of an open chain,
// marks it terminal and releases its open-chain quota at both the chain and
// account counters. The terminal counter (sealed/quarantined) is bumped by
// the caller because replay and explicit quarantine count differently.
func (l *RotationLedger) moveChainTerminalLocked(chain *chainEntry, state string) {
	l.retireChainOutstandingLocked(chain)
	chain.view.State = state
	l.stats.OpenChains--
	if account := l.accounts[chain.view.Account]; account != nil {
		account.view.OpenChains--
		if chain.view.DeviceGeneration == account.view.DeviceGeneration {
			account.liveChains--
		}
	}
}

// RebindDevice advances the device generation of one account, retires every
// outstanding lease of the previous generation and raises the floor of each
// open chain past its current head epoch. Old-generation leases then fail the
// epoch floor before any successor can be issued.
func (l *RotationLedger) RebindDevice(account, device string) (int, error) {
	if account == "" || device == "" {
		return 0, ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	acct, ok := l.accounts[account]
	if !ok {
		return 0, ErrAccountUnknown
	}

	acct.view.Device = device
	acct.view.DeviceGeneration++
	l.stats.Rebinds++
	// Every chain opened before this advance belongs to the previous device
	// generation and leaves the generation-scoped chain quota immediately;
	// its records stay open-state for reconciliation until fenced.
	acct.liveChains = 0

	retired := 0
	for _, chainID := range acct.chainIDs {
		chain := l.chains[chainID]
		if chain == nil {
			continue
		}
		retired += l.retireChainOutstandingLocked(chain)
		if chain.view.State == ChainOpen {
			chain.view.Floor = chain.view.Epoch + 1
		}
	}
	return retired, nil
}

// OpenChain opens one refresh chain for an account on its current device and
// issues the first lease at epoch one.
func (l *RotationLedger) OpenChain(account, device string) (LeaseView, error) {
	if account == "" || device == "" {
		return LeaseView{}, ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	acct, ok := l.accounts[account]
	if !ok {
		return LeaseView{}, ErrAccountUnknown
	}
	if device != acct.view.Device {
		return LeaseView{}, ErrDeviceMismatch
	}

	if acct.liveChains >= l.limits.MaxChainsPerAccount {
		return LeaseView{}, ErrChainCap
	}

	chainID := l.nextIDLocked("chain")
	leaseID := l.nextIDLocked("lease")
	deviceGeneration := acct.view.DeviceGeneration

	chainView := ChainView{
		ID:               chainID,
		Account:          account,
		Device:           device,
		DeviceGeneration: deviceGeneration,
		Epoch:            1,
		Floor:            1,
		Rotations:        0,
		State:            ChainOpen,
	}
	leaseView := LeaseView{
		ID:               leaseID,
		Chain:            chainID,
		Account:          account,
		Epoch:            1,
		Device:           device,
		DeviceGeneration: deviceGeneration,
		State:            LeaseIssued,
	}

	l.chains[chainID] = &chainEntry{
		view:     chainView,
		leaseIDs: []string{leaseID},
	}
	l.leases[leaseID] = &leaseEntry{view: leaseView}
	acct.chainIDs = append(acct.chainIDs, chainID)
	acct.view.Chains++
	acct.view.OpenChains++
	acct.liveChains++
	l.stats.Chains++
	l.stats.OpenChains++
	l.stats.Leases++

	return leaseView, nil
}

// Rotate consumes one lease, issues its successor and advances the chain
// epoch. The fence order is chain state, epoch floor, lease state, device
// generation and rotation quota; every rejection is counted and never issues
// a successor.
func (l *RotationLedger) Rotate(leaseID, device, proof string) (Rotation, error) {
	if leaseID == "" || device == "" || proof == "" {
		return Rotation{}, ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	lease, ok := l.leases[leaseID]
	if !ok {
		l.stats.Rejections++
		return Rotation{}, ErrLeaseUnknown
	}
	chain, ok := l.chains[lease.view.Chain]
	if !ok {
		l.stats.Rejections++
		return Rotation{}, ErrChainUnknown
	}

	switch chain.view.State {
	case ChainSealed:
		l.stats.Rejections++
		return Rotation{}, ErrChainSealed
	case ChainQuarantined:
		l.stats.Rejections++
		return Rotation{}, ErrChainQuarantined
	}

	// Bounded generation fence: three scalar records, no lineage scan.
	fenceChecks := fenceRecordCount
	floor := chain.view.Floor
	leaseEpoch := lease.view.Epoch
	headEpoch := chain.view.Epoch

	if leaseEpoch < floor {
		l.stats.Rejections++
		l.stats.FenceChecks += fenceChecks
		return Rotation{}, ErrStaleEpoch
	}

	// A spent lease submitted again is a replay: quarantine the whole chain
	// and retire every still-issued lease. The replay counter moves once per
	// triggering submission; later calls hit the quarantined state gate.
	if lease.view.State == LeaseSpent {
		l.moveChainTerminalLocked(chain, ChainQuarantined)
		l.stats.Quarantined++
		l.stats.Replays++
		l.stats.Rejections++
		l.stats.FenceChecks += fenceChecks
		return Rotation{}, ErrReplayDetected
	}
	if lease.view.State != LeaseIssued {
		l.stats.Rejections++
		l.stats.FenceChecks += fenceChecks
		return Rotation{}, ErrStaleEpoch
	}

	account := l.accounts[chain.view.Account]
	if account == nil || device != lease.view.Device ||
		lease.view.DeviceGeneration != account.view.DeviceGeneration {
		l.stats.Rejections++
		l.stats.FenceChecks += fenceChecks
		return Rotation{}, ErrDeviceMismatch
	}

	if chain.view.Rotations >= l.limits.MaxRotationsPerChain {
		l.stats.Rejections++
		l.stats.FenceChecks += fenceChecks
		return Rotation{}, ErrRotationCap
	}

	spentView := lease.view
	spentView.State = LeaseSpent
	lease.view.State = LeaseSpent

	nextEpoch := headEpoch + 1
	nextID := l.nextIDLocked("lease")
	nextView := LeaseView{
		ID:               nextID,
		Chain:            chain.view.ID,
		Account:          chain.view.Account,
		Epoch:            nextEpoch,
		Device:           lease.view.Device,
		DeviceGeneration: lease.view.DeviceGeneration,
		State:            LeaseIssued,
	}
	l.leases[nextID] = &leaseEntry{view: nextView}
	chain.leaseIDs = append(chain.leaseIDs, nextID)

	chain.view.Epoch = nextEpoch
	chain.view.Rotations++
	// The floor tracks the consumed generation. It never moves backwards and
	// stays below the live head, so replay of the spent lease is classified
	// by the lease-state gate while rebinding raises it past the head.
	chain.view.Floor = leaseEpoch

	l.stats.Rotations++
	l.stats.Leases++
	l.stats.FenceChecks += fenceChecks

	return Rotation{Spent: spentView, Next: nextView, FenceChecks: fenceChecks}, nil
}

// SealChain seals one rotation chain and retires its outstanding leases.
func (l *RotationLedger) SealChain(chainID string) error {
	if chainID == "" {
		return ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	chain, ok := l.chains[chainID]
	if !ok {
		return ErrChainUnknown
	}
	switch chain.view.State {
	case ChainSealed:
		return ErrChainSealed
	case ChainQuarantined:
		return ErrChainQuarantined
	}

	l.moveChainTerminalLocked(chain, ChainSealed)
	return nil
}

// QuarantineChain quarantines one rotation chain after a replay or an
// explicit security action. The reason is recorded by the caller's audit
// trail; the ledger keeps the chain and its records for reconciliation.
func (l *RotationLedger) QuarantineChain(chainID, _ string) error {
	if chainID == "" {
		return ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	chain, ok := l.chains[chainID]
	if !ok {
		return ErrChainUnknown
	}
	switch chain.view.State {
	case ChainSealed:
		return ErrChainSealed
	case ChainQuarantined:
		return ErrChainQuarantined
	}

	l.moveChainTerminalLocked(chain, ChainQuarantined)
	l.stats.Quarantined++
	return nil
}

// Chain returns the public view of one rotation chain.
func (l *RotationLedger) Chain(chainID string) (ChainView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	chain, ok := l.chains[chainID]
	if !ok {
		return ChainView{}, false
	}
	return chain.view, true
}

// ChainsOf lists the chains of one account in creation (ascending epoch
// lineage) order.
func (l *RotationLedger) ChainsOf(account string) ([]ChainView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	acct, ok := l.accounts[account]
	if !ok {
		return nil, ErrAccountUnknown
	}
	views := make([]ChainView, 0, len(acct.chainIDs))
	for _, chainID := range acct.chainIDs {
		if chain := l.chains[chainID]; chain != nil {
			views = append(views, chain.view)
		}
	}
	return views, nil
}

// Lease returns the public view of one refresh lease.
func (l *RotationLedger) Lease(leaseID string) (LeaseView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	lease, ok := l.leases[leaseID]
	if !ok {
		return LeaseView{}, false
	}
	return lease.view, true
}

// LeasesOf lists the leases of one chain by ascending epoch.
func (l *RotationLedger) LeasesOf(chainID string) ([]LeaseView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	chain, ok := l.chains[chainID]
	if !ok {
		return nil, ErrChainUnknown
	}
	views := make([]LeaseView, 0, len(chain.leaseIDs))
	for _, leaseID := range chain.leaseIDs {
		if lease := l.leases[leaseID]; lease != nil {
			views = append(views, lease.view)
		}
	}
	return views, nil
}

// Epoch reports the current epoch of one chain.
func (l *RotationLedger) Epoch(chainID string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	chain, ok := l.chains[chainID]
	if !ok {
		return 0, ErrChainUnknown
	}
	return chain.view.Epoch, nil
}

// Floor reports the lowest lease epoch one chain still accepts.
func (l *RotationLedger) Floor(chainID string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	chain, ok := l.chains[chainID]
	if !ok {
		return 0, ErrChainUnknown
	}
	return chain.view.Floor, nil
}

// Outstanding reports how many leases of one chain are still issued.
func (l *RotationLedger) Outstanding(chainID string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	chain, ok := l.chains[chainID]
	if !ok {
		return 0, ErrChainUnknown
	}
	outstanding := 0
	for _, leaseID := range chain.leaseIDs {
		lease := l.leases[leaseID]
		if lease != nil && lease.view.State == LeaseIssued {
			outstanding++
		}
	}
	return outstanding, nil
}
