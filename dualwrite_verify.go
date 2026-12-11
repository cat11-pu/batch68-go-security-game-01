package task

import (
	"encoding/json"
)

// tailerExportV1 is the on-wire representation of one tailer. The position is
// persisted explicitly instead of being derived from the record count so a
// restored tailer cannot skip a continuous suffix of pending records.
type tailerExportV1 struct {
	Version  string         `json:"version"`
	Budget   CatchUpBudget  `json:"budget"`
	Seq      uint64         `json:"next_seq"`
	Gen      uint64         `json:"generation"`
	Pos      uint64         `json:"position"`
	Rewinds  int            `json:"rewinds"`
	Rejected int            `json:"rejected"`
	Records  []ChangeRecord `json:"records"`
	Index    []IndexRecord  `json:"index"`
}

// ExportTailer exports records, index entries, position and counters.
func (x *IndexTailer) ExportTailer() ([]byte, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	payload := tailerExportV1{
		Version:  "index-tailer/v1",
		Budget:   x.budget,
		Seq:      x.seq,
		Gen:      x.gen,
		Pos:      x.pos,
		Rewinds:  x.rewinds,
		Rejected: x.rejected,
		Records:  make([]ChangeRecord, 0, len(x.log)),
		Index:    make([]IndexRecord, 0, len(x.index)),
	}
	for _, record := range x.log {
		payload.Records = append(payload.Records, *record)
	}
	for _, entry := range x.index {
		payload.Index = append(payload.Index, *entry)
	}

	data, err := json.Marshal(&payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// LoadTailer replaces the whole tailer state with an export. The incoming
// state is rebuilt and cross-checked first; only a fully valid export swaps
// the live state, so a malformed payload leaves the tailer untouched.
func (x *IndexTailer) LoadTailer(data []byte) error {
	if len(data) == 0 {
		return ErrBadExport
	}

	var payload tailerExportV1
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadExport
	}
	if payload.Version != "index-tailer/v1" {
		return ErrBadExport
	}
	if !validCatchUpBudget(payload.Budget) {
		return ErrBadExport
	}
	if payload.Seq == 0 || payload.Gen == 0 {
		return ErrBadExport
	}
	if payload.Pos > uint64(len(payload.Records)) {
		return ErrBadExport
	}
	if payload.Seq != uint64(len(payload.Records))+1 {
		return ErrBadExport
	}

	log := make([]*ChangeRecord, 0, len(payload.Records))
	records := make(map[uint64]*ChangeRecord, len(payload.Records))
	for i := range payload.Records {
		record := payload.Records[i]
		if record.Seq != uint64(i)+1 {
			return ErrBadExport
		}
		if record.Key == "" || (record.Op != OpPut && record.Op != OpDelete) {
			return ErrBadExport
		}
		wantState := ChangeLogged
		if record.Seq <= payload.Pos {
			wantState = ChangeApplied
		}
		if record.State != wantState {
			return ErrBadExport
		}
		if record.Op == OpDelete && record.Value != "" {
			return ErrBadExport
		}
		stored := record
		log = append(log, &stored)
		records[stored.Seq] = &stored
	}

	// Replay the applied prefix and demand that the exported index matches it
	// entry for entry, which rejects any export whose position was reset or
	// whose index was double-written.
	rebuilt := make(map[string]*IndexRecord, len(payload.Index))
	for i := 0; i < int(payload.Pos); i++ {
		record := log[i]
		if record.Op == OpPut {
			rebuilt[record.Key] = &IndexRecord{
				Key:   record.Key,
				Value: record.Value,
				Seq:   record.Seq,
				State: IndexCurrent,
			}
		} else {
			delete(rebuilt, record.Key)
		}
	}
	if len(rebuilt) != len(payload.Index) {
		return ErrBadExport
	}
	for _, entry := range payload.Index {
		expected, ok := rebuilt[entry.Key]
		if !ok || entry.Value != expected.Value || entry.Seq != expected.Seq ||
			entry.State != IndexCurrent {
			return ErrBadExport
		}
	}

	index := make(map[string]*IndexRecord, len(rebuilt))
	for key, entry := range rebuilt {
		entryCopy := *entry
		index[key] = &entryCopy
	}

	x.mu.Lock()
	defer x.mu.Unlock()
	x.budget = payload.Budget
	x.seq = payload.Seq
	x.gen = payload.Gen
	x.pos = payload.Pos
	x.rewinds = payload.Rewinds
	x.rejected = payload.Rejected
	x.log = log
	x.records = records
	x.index = index
	return nil
}
