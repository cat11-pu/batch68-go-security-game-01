package task

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"sort"
)

const (
	snapshotFormat  = "gsb-batch68-abac-policy-compaction"
	snapshotVersion = 1
	snapshotMagic   = "abac-policy-compaction-snapshot-v1"
)

type snapshotEnvelope struct {
	Format   string          `json:"format"`
	Version  int             `json:"version"`
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

type snapshotPolicyRecord struct {
	Policy     string     `json:"policy"`
	Version    uint64     `json:"version"`
	Tombstoned bool       `json:"tombstoned"`
	Spec       PolicySpec `json:"spec"`
}

type snapshotReferenceRecord struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Policy string `json:"policy"`
}

type snapshotPayload struct {
	Magic      string                    `json:"magic"`
	Config     Config                    `json:"config"`
	Sequence   uint64                    `json:"sequence"`
	Stats      Stats                     `json:"stats"`
	TombQueue  []string                  `json:"tomb_queue"`
	Policies   []snapshotPolicyRecord    `json:"policies"`
	References []snapshotReferenceRecord `json:"references"`
}

type snapshotState struct {
	cfg       Config
	sequence  uint64
	policies  map[string]*policyEntry
	tombQueue []string
	attrs     map[string]map[string][]string
	stats     Stats
}

func encodeSnapshotLocked(s *PolicyStore) ([]byte, error) {
	stats := s.stats
	stats.Policies = len(s.policies)
	stats.Live = s.stats.Live
	stats.Tombstones = s.stats.Tombstones
	stats.Attributes = len(s.attrs)
	stats.AttributeValues = s.stats.AttributeValues
	stats.Capacity = s.cfg.MaxPolicies
	stats.Sequence = s.sequence

	policies := make([]snapshotPolicyRecord, 0, len(s.policies))
	for id, entry := range s.policies {
		policies = append(policies, snapshotPolicyRecord{
			Policy:     id,
			Version:    entry.view.Version,
			Tombstoned: entry.view.Tombstoned,
			Spec:       entry.view.Spec,
		})
	}
	sort.Slice(policies, func(i, j int) bool { return policies[i].Policy < policies[j].Policy })

	references := make([]snapshotReferenceRecord, 0)
	for key, values := range s.attrs {
		for value, policyIDs := range values {
			for _, policyID := range policyIDs {
				references = append(references, snapshotReferenceRecord{
					Key:    key,
					Value:  value,
					Policy: policyID,
				})
			}
		}
	}
	sort.Slice(references, func(i, j int) bool {
		left := references[i]
		right := references[j]
		if left.Key != right.Key {
			return left.Key < right.Key
		}
		if left.Value != right.Value {
			return left.Value < right.Value
		}
		return left.Policy < right.Policy
	})

	payload := snapshotPayload{
		Magic:      snapshotMagic,
		Config:     s.cfg,
		Sequence:   s.sequence,
		Stats:      stats,
		TombQueue:  append([]string(nil), s.tombQueue...),
		Policies:   policies,
		References: references,
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	checksum := sha256.Sum256(payloadBytes)
	envelope := snapshotEnvelope{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Payload:  payloadBytes,
		Checksum: hex.EncodeToString(checksum[:]),
	}
	return json.Marshal(envelope)
}

func decodeSnapshot(data []byte) (*snapshotState, error) {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, ErrBadSnapshot
	}
	if envelope.Format != snapshotFormat || envelope.Version != snapshotVersion ||
		len(envelope.Payload) == 0 || envelope.Checksum == "" {
		return nil, ErrBadSnapshot
	}
	expectedChecksum, err := hex.DecodeString(envelope.Checksum)
	if err != nil || len(expectedChecksum) != sha256.Size {
		return nil, ErrBadSnapshot
	}
	actualChecksum := sha256.Sum256(envelope.Payload)
	if subtle.ConstantTimeCompare(actualChecksum[:], expectedChecksum) != 1 {
		return nil, ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return nil, ErrBadSnapshot
	}
	if payload.Magic != snapshotMagic || validatePolicyConfig(payload.Config) != nil {
		return nil, ErrBadSnapshot
	}

	policies := make(map[string]*policyEntry, len(payload.Policies))
	for _, record := range payload.Policies {
		if !validPolicyIdentifier(record.Policy) || record.Version == 0 {
			return nil, ErrBadSnapshot
		}
		if _, exists := policies[record.Policy]; exists {
			return nil, ErrBadSnapshot
		}
		conditions, err := validatePolicySpec(payload.Config, record.Spec)
		if err != nil {
			return nil, ErrBadSnapshot
		}
		entry := &policyEntry{
			view: PolicyView{
				Policy:     record.Policy,
				Version:    record.Version,
				Tombstoned: record.Tombstoned,
				Spec:       clonePolicySpec(record.Spec),
			},
			indexed: 0,
		}
		if !record.Tombstoned {
			entry.indexed = len(conditions)
		}
		policies[record.Policy] = entry
	}

	tombstoneCount := 0
	for _, entry := range policies {
		if entry.view.Tombstoned {
			tombstoneCount++
		}
	}
	if len(payload.TombQueue) != tombstoneCount {
		return nil, ErrBadSnapshot
	}
	tombQueue := make([]string, 0, len(payload.TombQueue))
	queued := make(map[string]struct{}, len(payload.TombQueue))
	for _, id := range payload.TombQueue {
		entry, ok := policies[id]
		if !ok || !entry.view.Tombstoned {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := queued[id]; duplicate {
			return nil, ErrBadSnapshot
		}
		queued[id] = struct{}{}
		tombQueue = append(tombQueue, id)
	}
	for id, entry := range policies {
		if entry.view.Tombstoned {
			if _, ok := queued[id]; !ok {
				return nil, ErrBadSnapshot
			}
		}
	}

	index, valueCount, _ := buildIndexFromPolicies(policies)
	if payload.Config.MaxPolicies < len(policies) || payload.Config.MaxAttributeValues < valueCount {
		return nil, ErrBadSnapshot
	}

	referenceEdges := make(map[[3]string]struct{}, len(payload.References))
	for _, reference := range payload.References {
		if !validAttributeToken(reference.Key, MaxAttributeKeyBytes) ||
			!validAttributeToken(reference.Value, MaxAttributeValueBytes) ||
			!validPolicyIdentifier(reference.Policy) {
			return nil, ErrBadSnapshot
		}
		edge := [3]string{reference.Key, reference.Value, reference.Policy}
		if _, duplicate := referenceEdges[edge]; duplicate {
			return nil, ErrBadSnapshot
		}
		referenceEdges[edge] = struct{}{}
	}
	for key, values := range index {
		for value, policyIDs := range values {
			for _, policyID := range policyIDs {
				edge := [3]string{key, value, policyID}
				if _, ok := referenceEdges[edge]; !ok {
					return nil, ErrBadSnapshot
				}
				delete(referenceEdges, edge)
			}
		}
	}
	if len(referenceEdges) != 0 {
		return nil, ErrBadSnapshot
	}

	liveCount := len(policies) - tombstoneCount
	if payload.Stats.Policies != len(policies) ||
		payload.Stats.Live != liveCount ||
		payload.Stats.Tombstones != tombstoneCount ||
		payload.Stats.Attributes != len(index) ||
		payload.Stats.AttributeValues != valueCount {
		return nil, ErrBadSnapshot
	}

	stats := payload.Stats
	stats.Policies = len(policies)
	stats.Live = liveCount
	stats.Tombstones = tombstoneCount
	stats.Attributes = len(index)
	stats.AttributeValues = valueCount
	stats.Capacity = payload.Config.MaxPolicies
	stats.Sequence = payload.Sequence

	return &snapshotState{
		cfg:       payload.Config,
		sequence:  payload.Sequence,
		policies:  policies,
		tombQueue: tombQueue,
		attrs:     index,
		stats:     stats,
	}, nil
}
