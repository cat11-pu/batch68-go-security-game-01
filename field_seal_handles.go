package task

// FreezeSubject stops one subject from sealing, issuing handles and opening
// fields until it is thawed.
func (l *SealedFieldLedger) FreezeSubject(subject string) (SubjectView, error) {
	return SubjectView{}, errNotImplemented
}

// ThawSubject reactivates one frozen subject.
func (l *SealedFieldLedger) ThawSubject(subject string) (SubjectView, error) {
	return SubjectView{}, errNotImplemented
}

// SealField seals one field value under the current key epoch. A subject keeps
// at most one record per field; re-sealing the same value reuses that record
// and re-sealing a different value is rejected.
func (l *SealedFieldLedger) SealField(subject, field, value string) (FieldRecord, error) {
	return FieldRecord{}, errNotImplemented
}

// FieldAt returns the public view of one sealed field.
func (l *SealedFieldLedger) FieldAt(subject, field string) (FieldRecord, bool) {
	return FieldRecord{}, false
}

// IssueHandle grants one lease over a sealed field to its owning subject. The
// handle is always issued against the current key epoch.
func (l *SealedFieldLedger) IssueHandle(subject, field string, lease int) (Handle, error) {
	return Handle{}, errNotImplemented
}

// OpenField opens one sealed field through a handle. The handle must belong to
// the subject, must not be shredded, must still be inside its lease, and must
// not point at a retired key epoch.
func (l *SealedFieldLedger) OpenField(handle, subject string) (OpenResult, error) {
	return OpenResult{}, errNotImplemented
}

// RenewHandle extends one handle lease from the current tick.
func (l *SealedFieldLedger) RenewHandle(handle string, lease int) (Handle, error) {
	return Handle{}, errNotImplemented
}

// ShredHandle retires one handle. A shredded handle never opens a field again.
func (l *SealedFieldLedger) ShredHandle(handle string) (Handle, error) {
	return Handle{}, errNotImplemented
}

// HandleAt returns the public view of one handle.
func (l *SealedFieldLedger) HandleAt(handle string) (Handle, bool) {
	return Handle{}, false
}

// ExportSealed writes the ledger as an opaque payload.
func (l *SealedFieldLedger) ExportSealed() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadSealed replaces the whole ledger state with one payload. A malformed
// payload is rejected without touching the current state.
func (l *SealedFieldLedger) LoadSealed(data []byte) error {
	return errNotImplemented
}
