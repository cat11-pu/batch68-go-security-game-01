package task

// DeclareView advances the camera-view epoch and issues a lease for one
// texture. Only a strictly newer epoch is accepted.
func (m *MipResidencyLedger) DeclareView(epoch uint64, id string, targetLevel int) (ViewTicket, error) {
	return ViewTicket{}, errNotImplemented
}

// StageBand queues one mip band inside the staging window under a current view
// lease.
func (m *MipResidencyLedger) StageBand(ticket ViewTicket, level int) (BandView, error) {
	return BandView{}, errNotImplemented
}

// StageChain stages every level up to the lease target level and reports how
// many new bands entered the staging window.
func (m *MipResidencyLedger) StageChain(ticket ViewTicket) (int, error) {
	return 0, errNotImplemented
}

// PromoteStaged promotes one staged band into the resident table, charging its
// bytes against the resident budget.
func (m *MipResidencyLedger) PromoteStaged(ticket ViewTicket, level int, bytes int64) (BandView, error) {
	return BandView{}, errNotImplemented
}

// DropStaged releases one staged band without making it resident.
func (m *MipResidencyLedger) DropStaged(ticket ViewTicket, level int) error {
	return errNotImplemented
}

// StagedCount reports how many bands wait in the staging window.
func (m *MipResidencyLedger) StagedCount() int {
	return 0
}
