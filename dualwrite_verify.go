package task

// VerifyStamp is the outcome of comparing the index against a replay of the
// applied change log.
type VerifyStamp struct {
	Position uint64
	Records  int
	Digest   string
	Clean    bool
}

// VerifyWindow compares the index against a replay of the applied log prefix
// and returns a stamp for the checked range.
func (x *IndexTailer) VerifyWindow(records int) (VerifyStamp, error) {
	return VerifyStamp{}, errNotImplemented
}

// ValidateParity checks every current index record against the log replay.
func (x *IndexTailer) ValidateParity() error {
	return errNotImplemented
}
