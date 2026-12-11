package task

// shardEntry keeps one mounted leak shard and the leak catalog revision that
// produced it.
type shardEntry struct {
	view     ShardView
	suffixes map[string]struct{}
}

// credentialEntry keeps one enrolled credential and its hit ledger.
type credentialEntry struct {
	view CredentialView
}

// ticketEntry keeps one one-shot probe ticket and the revision it was issued
// under.
type ticketEntry struct {
	view TicketView
}

// probeLedger is the serialized form of a credential probe desk.
type probeLedger struct {
	Limits          ProbeLimits
	CatalogRevision int
	Sequence        uint64
	Shards          []ShardView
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
