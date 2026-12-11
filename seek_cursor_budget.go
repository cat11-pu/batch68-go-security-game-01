package task

import "encoding/json"

// Seek maps a target time onto the nearest GOP start not later than the target.
// The cursor advances through the merged table and inspects at most
// MaxComparePerSeek GOP records.
func (s *SeekIndex) Seek(id string, targetMs int) (SeekView, error) {
	return SeekView{}, errNotImplemented
}

// Locate returns the GOP whose coverage window contains one timestamp. The
// per-source tolerance may extend the window inside the source duration only.
func (s *SeekIndex) Locate(id string, timestampMs int) (GOPView, error) {
	return GOPView{}, errNotImplemented
}

// Stats reports the counters of the index.
func (s *SeekIndex) Stats() SeekStats {
	return s.stats
}

// Snapshot exports the sources, merged GOPs, tolerances and counters as an
// opaque byte string. The encoding is not part of the API contract.
func (s *SeekIndex) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole index state with a snapshot after validating the
// complete payload. A malformed payload leaves the index untouched.
func (s *SeekIndex) Restore(data []byte) error {
	return errNotImplemented
}

// seekSnapshot is the internal form sealed inside the opaque snapshot
// envelope. It carries the current generation, inherited GOPs, tolerances and
// counters so a restored index resumes at the same accounting point.
type seekSnapshot struct {
	Config  SeekConfig
	Seq     uint64
	Sources []sourceSnapshot
	Stats   SeekStats
}

// sourceSnapshot is the serialized state of one source.
type sourceSnapshot struct {
	View      SourceView
	Tolerance int
	GOPs      []GOPView
}

// marshalSeekSnapshot encodes the payload that Snapshot seals into its opaque
// envelope.
func marshalSeekSnapshot(snap seekSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}
