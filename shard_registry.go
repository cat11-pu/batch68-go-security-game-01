package task

import "strings"

// shardEntry keeps one mounted leak shard, the leak catalog revision that
// produced it and the suffixes it owns. Suffixes live in one sorted byte blob
// with an offset table so small shards use a compact binary search (at most
// four comparisons); larger sets add a per-shard hash for constant-time probes.
type shardEntry struct {
	revision int
	blob     string
	offsets  []uint32
	index    *shardSuffixIndex
}

// shardSuffixIndex is only allocated for shards with more suffixes than the
// direct probe bound. It keeps suffix probes constant-time without paying a
// per-shard hash cost for the common small-shard case.
type shardSuffixIndex struct {
	slots8  []uint8
	slots16 []uint16
}

func newShardEntry(revision int, suffixes []string) *shardEntry {
	var builder strings.Builder
	total := 0
	for _, suffix := range suffixes {
		total += len(suffix)
	}
	builder.Grow(total)
	offsets := make([]uint32, len(suffixes)+1)
	for i, suffix := range suffixes {
		offsets[i] = uint32(builder.Len())
		builder.WriteString(suffix)
	}
	offsets[len(suffixes)] = uint32(builder.Len())
	entry := &shardEntry{
		revision: revision,
		blob:     builder.String(),
		offsets:  offsets,
	}
	entry.buildSuffixIndex()
	return entry
}

func (s *shardEntry) buildSuffixIndex() {
	count := s.count()
	if count <= maxDirectSuffixProbes || count > 65534 {
		return
	}
	size := 64
	for size < count*4 {
		size <<= 1
	}
	mask := size - 1
	if count <= 255 {
		slots := make([]uint8, size)
		for i := 0; i < count; i++ {
			position := int(suffixHash(s.suffixAt(i))) & mask
			for slots[position] != 0 {
				position = (position + 1) & mask
			}
			slots[position] = uint8(i + 1)
		}
		s.index = &shardSuffixIndex{slots8: slots}
		return
	}
	slots := make([]uint16, size)
	for i := 0; i < count; i++ {
		position := int(suffixHash(s.suffixAt(i))) & mask
		for slots[position] != 0 {
			position = (position + 1) & mask
		}
		slots[position] = uint16(i + 1)
	}
	s.index = &shardSuffixIndex{slots16: slots}
}

func suffixHash(suffix string) uint32 {
	hash := uint32(2166136261)
	for i := 0; i < len(suffix); i++ {
		hash ^= uint32(suffix[i])
		hash *= 16777619
	}
	return hash
}

func (s *shardEntry) count() int {
	return len(s.offsets) - 1
}

func (s *shardEntry) suffixAt(index int) string {
	return s.blob[s.offsets[index]:s.offsets[index+1]]
}

const (
	credentialStateClear uint8 = iota
	credentialStateQuarantined
)

const (
	ticketStateIssued uint8 = iota
	ticketStateSettled
	ticketStateRevoked
	ticketStateExpired
)

// credentialEntry keeps one enrolled credential and its hit ledger.
type credentialEntry struct {
	account string
	hits    int
	state   uint8
}

// ticketEntry keeps one one-shot probe ticket, the credential that owns it and
// the revision it was issued under.
type ticketEntry struct {
	id           string
	revision     int32
	accountIndex uint32
	state        uint8
}

func credentialStateName(state uint8) string {
	switch state {
	case credentialStateClear:
		return CredentialClear
	case credentialStateQuarantined:
		return CredentialQuarantined
	default:
		return CredentialRemoved
	}
}

func ticketStateName(state uint8) string {
	switch state {
	case ticketStateIssued:
		return TicketIssued
	case ticketStateSettled:
		return TicketSettled
	case ticketStateRevoked:
		return TicketRevoked
	case ticketStateExpired:
		return TicketExpired
	default:
		return ""
	}
}

func parseCredentialState(state string) (uint8, bool) {
	switch state {
	case CredentialClear:
		return credentialStateClear, true
	case CredentialQuarantined:
		return credentialStateQuarantined, true
	default:
		return 0, false
	}
}

func parseTicketState(state string) (uint8, bool) {
	switch state {
	case TicketIssued:
		return ticketStateIssued, true
	case TicketSettled:
		return ticketStateSettled, true
	case TicketRevoked:
		return ticketStateRevoked, true
	case TicketExpired:
		return ticketStateExpired, true
	default:
		return 0, false
	}
}

// probeLedger is the serialized form of a credential probe desk. Shards uses
// the public view and ShardSuffixes carries the shard contents needed to
// rebuild membership on load.
type probeLedger struct {
	Limits          ProbeLimits
	CatalogRevision int
	Sequence        uint64
	Shards          []ShardView
	ShardSuffixes   map[string][]string
	Credentials     []CredentialView
	Tickets         []TicketView
}

// validProbeLimits reports whether the limits are usable.
func validProbeLimits(limits ProbeLimits) bool {
	return limits.MaxShards > 0 &&
		limits.MaxSuffixesPerShard > 0 &&
		limits.MaxCredentials > 0 &&
		limits.MaxOpenTickets > 0
}
