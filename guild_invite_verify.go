package task

import "fmt"

func inconsistent(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInconsistent, fmt.Sprintf(format, args...))
}

func (x *GuildInviteLedger) syncGaugesLocked() {
	x.stats.Guilds = len(x.guilds)
	x.stats.Pending = x.pendingCount
	x.stats.Members = x.memberCount
	x.stats.Due = x.pendingCount
}

func (x *GuildInviteLedger) verifyLocked() error {
	if err := validateGuildConfig(x.cfg); err != nil {
		return err
	}
	x.syncGaugesLocked()

	if x.stats.Created != x.inviteSequence {
		return inconsistent("created counter %d does not match invite sequence %d", x.stats.Created, x.inviteSequence)
	}
	if x.stats.Accepted != x.acceptOrder {
		return inconsistent("accepted counter %d does not match acceptance order %d", x.stats.Accepted, x.acceptOrder)
	}
	if x.stats.Guilds != len(x.guilds) || x.stats.Pending != x.pendingCount || x.stats.Members != x.memberCount {
		return inconsistent("stored gauges are stale")
	}

	memberTotal := 0
	globalInviteByGuild := make(map[string]int, len(x.guilds))
	for guildID, guild := range x.guilds {
		if guild == nil || guild.guildID != guildID {
			return inconsistent("guild map key %q does not match record", guildID)
		}
		if guild.members == nil || guild.pending == nil || guild.invites == nil {
			return inconsistent("guild %q has a nil index", guildID)
		}
		if len(guild.members) != len(guild.memberOrder) {
			return inconsistent("guild %q roster map and order length differ", guildID)
		}

		seenPlayers := make(map[string]struct{}, len(guild.memberOrder))
		var lastMemberSequence uint64
		for _, playerID := range guild.memberOrder {
			member := guild.members[playerID]
			if member == nil || member.playerID != playerID {
				return inconsistent("guild %q roster order contains missing player %q", guildID, playerID)
			}
			if _, duplicate := seenPlayers[playerID]; duplicate {
				return inconsistent("guild %q has duplicate member %q", guildID, playerID)
			}
			seenPlayers[playerID] = struct{}{}
			if member.sequence == 0 || member.sequence > x.memberSequence || member.sequence <= lastMemberSequence {
				return inconsistent("guild %q member %q has invalid sequence %d", guildID, playerID, member.sequence)
			}
			lastMemberSequence = member.sequence
			record := x.invites[member.inviteID]
			if record == nil || record.guildID != guildID || record.playerID != playerID || !record.accepted {
				return inconsistent("guild %q member %q points to invalid accepted invite %q", guildID, playerID, member.inviteID)
			}
			memberTotal++
		}

		pendingLinked := make(map[string]*inviteRecord)
		for record := guild.pendingHead; record != nil; record = record.guildNext {
			if record.guildID != guildID || !isPendingRecord(record) {
				return inconsistent("guild %q pending list contains invalid record", guildID)
			}
			if guild.pending[record.inviteID] != record {
				return inconsistent("guild %q pending map does not contain linked invite %q", guildID, record.inviteID)
			}
			if _, duplicate := pendingLinked[record.inviteID]; duplicate {
				return inconsistent("guild %q pending list duplicates %q", guildID, record.inviteID)
			}
			pendingLinked[record.inviteID] = record
		}
		if len(pendingLinked) != len(guild.pending) {
			return inconsistent("guild %q pending map and linked list differ", guildID)
		}
		for inviteID, record := range guild.pending {
			if record == nil || record.inviteID != inviteID || pendingLinked[inviteID] != record {
				return inconsistent("guild %q pending map has invalid invite %q", guildID, inviteID)
			}
		}

		var acceptedCount, revokedCount, expiredCount int
		for inviteID, record := range guild.invites {
			if record == nil || record.inviteID != inviteID || record.guildID != guildID || x.invites[inviteID] != record {
				return inconsistent("guild %q all-invite index has invalid invite %q", guildID, inviteID)
			}
			switch {
			case record.accepted:
				acceptedCount++
			case record.revoked:
				revokedCount++
			case record.expired:
				expiredCount++
			}
		}
		if acceptedCount != guild.accepted || revokedCount != guild.revoked || expiredCount != guild.expired {
			return inconsistent("guild %q status counters do not match invite records", guildID)
		}
	}
	if memberTotal != x.memberCount {
		return inconsistent("member total %d does not match gauge %d", memberTotal, x.memberCount)
	}

	pendingTotal := 0
	sequenceSeen := make(map[uint64]string, len(x.invites))
	pendingRecords := make(map[*inviteRecord]struct{})
	for inviteID, record := range x.invites {
		if record == nil || record.inviteID != inviteID {
			return inconsistent("global invite map has invalid key %q", inviteID)
		}
		globalInviteByGuild[record.guildID]++
		if record.sequence == 0 || record.sequence > x.inviteSequence {
			return inconsistent("invite %q has invalid sequence %d", inviteID, record.sequence)
		}
		if previous, exists := sequenceSeen[record.sequence]; exists {
			return inconsistent("invite sequence %d shared by %q and %q", record.sequence, previous, inviteID)
		}
		sequenceSeen[record.sequence] = inviteID
		guild := x.guilds[record.guildID]
		if guild == nil {
			return inconsistent("invite %q belongs to missing live guild %q", inviteID, record.guildID)
		}
		stateCount := 0
		if record.accepted {
			stateCount++
			member := guild.members[record.playerID]
			if member == nil || member.inviteID != inviteID {
				return inconsistent("accepted invite %q has no matching roster row", inviteID)
			}
		}
		if record.revoked {
			stateCount++
			if guild.pending[inviteID] != nil {
				return inconsistent("revoked invite %q remains in guild pending", inviteID)
			}
		}
		if record.expired {
			stateCount++
			if guild.pending[inviteID] != nil {
				return inconsistent("expired invite %q remains in guild pending", inviteID)
			}
		}
		if stateCount > 1 {
			return inconsistent("invite %q has multiple terminal states", inviteID)
		}
		if stateCount == 0 {
			if guild.pending[inviteID] != record {
				return inconsistent("pending invite %q is absent from guild pending", inviteID)
			}
			pendingTotal++
			pendingRecords[record] = struct{}{}
		}
	}
	if pendingTotal != x.pendingCount {
		return inconsistent("pending total %d does not match gauge %d", pendingTotal, x.pendingCount)
	}
	for guildID, guild := range x.guilds {
		if len(guild.invites) != globalInviteByGuild[guildID] {
			return inconsistent("guild %q all-invite index is incomplete", guildID)
		}
	}

	bucketEntries := 0
	bucketRecords := make(map[*inviteRecord]struct{})
	for key, bucket := range x.expiryBuckets {
		if len(bucket) == 0 {
			return inconsistent("expiry bucket %d is empty", key)
		}
		for slot, record := range bucket {
			if record == nil || record.bucketKey != key || record.bucketIndex != slot {
				return inconsistent("expiry bucket %d slot %d has stale location", key, slot)
			}
			if !isPendingRecord(record) {
				return inconsistent("expiry bucket %d contains non-pending invite %q", key, record.inviteID)
			}
			bucketEntries++
			bucketRecords[record] = struct{}{}
		}
	}
	if bucketEntries != pendingTotal || len(bucketRecords) != pendingTotal {
		return inconsistent("expiry index has %d entries for %d pending invites", bucketEntries, pendingTotal)
	}
	for record := range pendingRecords {
		if _, exists := bucketRecords[record]; !exists {
			return inconsistent("pending invite %q is missing from expiry index", record.inviteID)
		}
	}

	playerEntries := 0
	playerRecords := make(map[*inviteRecord]struct{})
	for playerID, list := range x.playerPending {
		if list == nil || list.head == nil || list.tail == nil {
			return inconsistent("player pending index %q has an empty list", playerID)
		}
		count := 0
		for record := list.head; record != nil; record = record.playerNext {
			if record.playerID != playerID || !isPendingRecord(record) {
				return inconsistent("player pending list %q contains invalid invite", playerID)
			}
			count++
			playerEntries++
			playerRecords[record] = struct{}{}
		}
		if count == 0 || list.tail.playerNext != nil {
			return inconsistent("player pending list %q is malformed", playerID)
		}
	}
	if playerEntries != pendingTotal || len(playerRecords) != pendingTotal {
		return inconsistent("player pending index has %d entries for %d pending invites", playerEntries, pendingTotal)
	}
	for record := range pendingRecords {
		if _, exists := playerRecords[record]; !exists {
			return inconsistent("pending invite %q is missing from player index", record.inviteID)
		}
	}

	historyIDs := make(map[string]struct{}, len(x.history))
	for _, record := range x.history {
		if !validToken(record.InviteID, MaxIDLength) {
			return inconsistent("history contains invalid invite identifier")
		}
		if _, duplicate := historyIDs[record.InviteID]; duplicate {
			return inconsistent("history duplicates invite %q", record.InviteID)
		}
		historyIDs[record.InviteID] = struct{}{}
	}
	return nil
}
