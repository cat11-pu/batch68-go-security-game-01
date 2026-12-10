package task

import (
	"container/heap"
	"sort"
)

type dueRecordHeap []*inviteRecord

func (h dueRecordHeap) Len() int { return len(h) }

func (h dueRecordHeap) Less(left, right int) bool {
	if h[left].expiresAt != h[right].expiresAt {
		return h[left].expiresAt < h[right].expiresAt
	}
	return h[left].sequence < h[right].sequence
}

func (h dueRecordHeap) Swap(left, right int) { h[left], h[right] = h[right], h[left] }

func (h *dueRecordHeap) Push(value any) { *h = append(*h, value.(*inviteRecord)) }

func (h *dueRecordHeap) Pop() any {
	last := len(*h) - 1
	record := (*h)[last]
	(*h)[last] = nil
	*h = (*h)[:last]
	return record
}

func validToken(value string, maxLength int) bool {
	if len(value) == 0 || len(value) > maxLength {
		return false
	}
	for index := 0; index < len(value); index++ {
		ch := value[index]
		switch {
		case ch >= 'a' && ch <= 'z':
		case ch >= '0' && ch <= '9':
		case ch == '-' || ch == '_':
		default:
			return false
		}
	}
	return true
}

func validateInviteSeed(seed InviteSeed) error {
	if !validToken(seed.InviteID, MaxIDLength) {
		return ErrInvalidInvite
	}
	if !validToken(seed.GuildID, MaxIDLength) {
		return ErrInvalidGuild
	}
	if !validToken(seed.PlayerID, MaxIDLength) {
		return ErrInvalidPlayer
	}
	return nil
}

func isPendingRecord(record *inviteRecord) bool {
	return record != nil && !record.accepted && !record.revoked && !record.expired && !record.retired
}

func inviteStamp(record *inviteRecord) InviteStamp {
	return InviteStamp{
		InviteID:  record.inviteID,
		GuildID:   record.guildID,
		PlayerID:  record.playerID,
		CreatedAt: record.createdAt,
		ExpiresAt: record.expiresAt,
		Accepted:  record.accepted,
		Revoked:   record.revoked,
		Expired:   record.expired,
		Sequence:  record.sequence,
	}
}

func memberStamp(guildID string, member *memberRecord) MemberStamp {
	return MemberStamp{
		GuildID:  guildID,
		PlayerID: member.playerID,
		InviteID: member.inviteID,
		JoinedAt: member.joinedAt,
		Sequence: member.sequence,
	}
}

func historyRecord(record *inviteRecord) InviteRecord {
	return InviteRecord{
		InviteID:  record.inviteID,
		GuildID:   record.guildID,
		PlayerID:  record.playerID,
		Accepted:  record.accepted,
		Revoked:   record.revoked,
		Expired:   record.expired,
		ExpiresAt: record.expiresAt,
		Sequence:  record.sequence,
	}
}

func (x *GuildInviteLedger) configure(cfg Config) error {
	if err := validateGuildConfig(cfg); err != nil {
		return err
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	rebucket := x.cfg.BucketSpan != cfg.BucketSpan || x.cfg.MaxBuckets != cfg.MaxBuckets
	x.cfg = cfg
	if rebucket {
		x.rebuildExpiryIndexLocked()
	}
	x.trimHistoryLocked(cfg.MaxInvites)
	return nil
}

func newGuildRecord(guildID string) *guildRecord {
	return &guildRecord{
		guildID: guildID,
		members: make(map[string]*memberRecord),
		pending: make(map[string]*inviteRecord),
		invites: make(map[string]*inviteRecord),
	}
}

func (x *GuildInviteLedger) appendHistoryLocked(record *inviteRecord) {
	record.historyPos = len(x.history)
	x.history = append(x.history, historyRecord(record))
	x.trimHistoryLocked(x.cfg.MaxInvites)
}

func (x *GuildInviteLedger) updateHistoryLocked(record *inviteRecord) {
	position := record.historyPos
	if position >= 0 && position < len(x.history) && x.history[position].InviteID == record.inviteID {
		x.history[position] = historyRecord(record)
		return
	}
	for index := range x.history {
		if x.history[index].InviteID == record.inviteID {
			x.history[index] = historyRecord(record)
			record.historyPos = index
			return
		}
	}
}

func (x *GuildInviteLedger) trimHistoryLocked(maxInvites int) {
	if maxInvites < 1 {
		maxInvites = 1
	}
	if len(x.history) <= maxInvites {
		return
	}
	drop := len(x.history) - maxInvites
	x.history = append([]InviteRecord(nil), x.history[drop:]...)
	for index := range x.history {
		if record := x.invites[x.history[index].InviteID]; record != nil {
			record.historyPos = index
		}
	}
}

func appendGuildPendingLocked(guild *guildRecord, record *inviteRecord) {
	record.guildPrev = guild.pendingTail
	record.guildNext = nil
	if guild.pendingTail != nil {
		guild.pendingTail.guildNext = record
	} else {
		guild.pendingHead = record
	}
	guild.pendingTail = record
}

func unlinkGuildPendingLocked(guild *guildRecord, record *inviteRecord) {
	if record.guildPrev != nil {
		record.guildPrev.guildNext = record.guildNext
	} else if guild.pendingHead == record {
		guild.pendingHead = record.guildNext
	}
	if record.guildNext != nil {
		record.guildNext.guildPrev = record.guildPrev
	} else if guild.pendingTail == record {
		guild.pendingTail = record.guildPrev
	}
	record.guildPrev = nil
	record.guildNext = nil
}

func appendPlayerPendingLocked(x *GuildInviteLedger, record *inviteRecord) {
	list := x.playerPending[record.playerID]
	if list == nil {
		list = &playerPendingList{}
		x.playerPending[record.playerID] = list
	}
	record.playerPrev = list.tail
	record.playerNext = nil
	if list.tail != nil {
		list.tail.playerNext = record
	} else {
		list.head = record
	}
	list.tail = record
}

func unlinkPlayerPendingLocked(x *GuildInviteLedger, record *inviteRecord) {
	list := x.playerPending[record.playerID]
	if list == nil {
		record.playerPrev = nil
		record.playerNext = nil
		return
	}
	if record.playerPrev != nil {
		record.playerPrev.playerNext = record.playerNext
	} else if list.head == record {
		list.head = record.playerNext
	}
	if record.playerNext != nil {
		record.playerNext.playerPrev = record.playerPrev
	} else if list.tail == record {
		list.tail = record.playerPrev
	}
	if list.head == nil {
		delete(x.playerPending, record.playerID)
	}
	record.playerPrev = nil
	record.playerNext = nil
}

func expiryBucketKey(expiresAt uint64, span int) uint64 {
	return expiresAt / uint64(span)
}

func (x *GuildInviteLedger) addExpiryLocked(record *inviteRecord) {
	key := expiryBucketKey(record.expiresAt, x.cfg.BucketSpan)
	bucket, exists := x.expiryBuckets[key]

	if !exists && len(x.expiryBuckets) >= x.cfg.MaxBuckets {
		minKey := uint64(0)
		found := false
		for candidate := range x.expiryBuckets {
			if !found || candidate < minKey {
				minKey = candidate
				found = true
			}
		}
		if found && key < minKey {
			oldBucket := x.expiryBuckets[minKey]
			delete(x.expiryBuckets, minKey)
			merged := make([]*inviteRecord, 0, len(oldBucket)+1)
			for _, oldRecord := range oldBucket {
				oldRecord.bucketKey = key
				oldRecord.bucketIndex = len(merged)
				merged = append(merged, oldRecord)
			}
			bucket = merged
			heap.Push(&x.expiryHeap, key)
		} else if found {
			key = minKey
			bucket = x.expiryBuckets[key]
		}
	}

	if bucket == nil {
		bucket = make([]*inviteRecord, 0, 1)
		x.expiryBuckets[key] = bucket
		heap.Push(&x.expiryHeap, key)
	}
	record.bucketKey = key
	record.bucketIndex = len(bucket)
	x.expiryBuckets[key] = append(bucket, record)
}

func (x *GuildInviteLedger) removeExpiryLocked(record *inviteRecord) {
	key := record.bucketKey
	bucket := x.expiryBuckets[key]
	if bucket == nil {
		record.bucketKey = 0
		record.bucketIndex = -1
		return
	}
	slot := record.bucketIndex
	if slot < 0 || slot >= len(bucket) || bucket[slot] != record {
		slot = -1
		for index, candidate := range bucket {
			if candidate == record {
				slot = index
				break
			}
		}
	}
	if slot < 0 {
		record.bucketKey = 0
		record.bucketIndex = -1
		return
	}

	last := len(bucket) - 1
	if slot != last {
		moved := bucket[last]
		bucket[slot] = moved
		moved.bucketIndex = slot
	}
	bucket[last] = nil
	bucket = bucket[:last]
	record.bucketKey = 0
	record.bucketIndex = -1
	if len(bucket) == 0 {
		delete(x.expiryBuckets, key)
	} else {
		x.expiryBuckets[key] = bucket
	}
}

func (x *GuildInviteLedger) rebuildExpiryIndexLocked() {
	x.expiryBuckets = make(map[uint64][]*inviteRecord)
	x.expiryHeap = make(expiryHeap, 0)
	for _, record := range x.invites {
		record.bucketKey = 0
		record.bucketIndex = -1
	}
	records := make([]*inviteRecord, 0, x.pendingCount)
	for _, record := range x.invites {
		if isPendingRecord(record) {
			records = append(records, record)
		}
	}
	sort.Slice(records, func(i, j int) bool { return records[i].sequence < records[j].sequence })
	for _, record := range records {
		x.addExpiryLocked(record)
	}
}

func (x *GuildInviteLedger) insertInviteLocked(seed InviteSeed) *inviteRecord {
	x.inviteSequence++
	record := &inviteRecord{
		inviteID:    seed.InviteID,
		guildID:     seed.GuildID,
		playerID:    seed.PlayerID,
		createdAt:   x.clock,
		expiresAt:   x.clock + uint64(x.cfg.InviteTTL),
		sequence:    x.inviteSequence,
		bucketIndex: -1,
		historyPos:  -1,
	}
	guild := x.guilds[seed.GuildID]
	x.invites[record.inviteID] = record
	guild.pending[record.inviteID] = record
	guild.invites[record.inviteID] = record
	appendGuildPendingLocked(guild, record)
	appendPlayerPendingLocked(x, record)
	x.addExpiryLocked(record)
	heap.Push(&x.dueHeap, record)
	x.pendingCount++
	x.stats.Created++
	x.appendHistoryLocked(record)
	return record
}

func (x *GuildInviteLedger) createInvite(seed InviteSeed) (InviteStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if err := validateInviteSeed(seed); err != nil {
		x.stats.CreateRejects++
		return InviteStamp{}, err
	}
	if x.invites[seed.InviteID] != nil {
		x.stats.CreateRejects++
		return InviteStamp{}, ErrInviteExists
	}
	if len(x.invites) >= x.cfg.MaxInvites {
		x.stats.CreateRejects++
		return InviteStamp{}, ErrCapacity
	}
	if x.guilds[seed.GuildID] == nil {
		if len(x.guilds) >= x.cfg.MaxGuilds {
			x.stats.CreateRejects++
			return InviteStamp{}, ErrCapacity
		}
		x.guilds[seed.GuildID] = newGuildRecord(seed.GuildID)
		x.guildSequence++
	}
	return inviteStamp(x.insertInviteLocked(seed)), nil
}

func (x *GuildInviteLedger) createInviteBatch(seeds []InviteSeed) (BatchCreate, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if len(seeds) == 0 {
		x.stats.CreateRejects++
		return BatchCreate{}, ErrEmptyBatch
	}

	seenInvites := make(map[string]struct{}, len(seeds))
	newGuilds := make(map[string]struct{})
	for index := range seeds {
		seed := seeds[index]
		if err := validateInviteSeed(seed); err != nil {
			x.stats.CreateRejects++
			return BatchCreate{}, err
		}
		if _, duplicate := seenInvites[seed.InviteID]; duplicate {
			x.stats.CreateRejects++
			return BatchCreate{}, ErrDuplicateInBatch
		}
		seenInvites[seed.InviteID] = struct{}{}
		if x.invites[seed.InviteID] != nil {
			x.stats.CreateRejects++
			return BatchCreate{}, ErrInviteExists
		}
		if x.guilds[seed.GuildID] == nil {
			newGuilds[seed.GuildID] = struct{}{}
		}
	}
	if len(x.invites)+len(seeds) > x.cfg.MaxInvites || len(x.guilds)+len(newGuilds) > x.cfg.MaxGuilds {
		x.stats.CreateRejects++
		return BatchCreate{}, ErrCapacity
	}

	for index := range seeds {
		if x.guilds[seeds[index].GuildID] == nil {
			x.guilds[seeds[index].GuildID] = newGuildRecord(seeds[index].GuildID)
			x.guildSequence++
		}
		x.insertInviteLocked(seeds[index])
	}
	return BatchCreate{Created: len(seeds)}, nil
}

func (x *GuildInviteLedger) expirePendingLocked(record *inviteRecord) {
	record.expired = true
	if guild := x.guilds[record.guildID]; guild != nil {
		delete(guild.pending, record.inviteID)
		unlinkGuildPendingLocked(guild, record)
		guild.expired++
	}
	unlinkPlayerPendingLocked(x, record)
	x.removeExpiryLocked(record)
	x.pendingCount--
	x.stats.Expired++
	x.updateHistoryLocked(record)
}

func (x *GuildInviteLedger) checkAcceptLocked(record *inviteRecord) error {
	if record.accepted {
		return ErrInviteAccepted
	}
	if record.revoked {
		return ErrInviteRevoked
	}
	if record.expired || record.expiresAt <= x.clock {
		if !record.expired {
			x.expirePendingLocked(record)
		}
		return ErrInviteExpired
	}
	guild := x.guilds[record.guildID]
	if guild == nil {
		return ErrInconsistent
	}
	if _, exists := guild.members[record.playerID]; exists {
		return ErrAlreadyMember
	}
	if len(guild.memberOrder) >= x.cfg.MaxMembers {
		return ErrGuildFull
	}
	return nil
}

func (x *GuildInviteLedger) commitAcceptLocked(record *inviteRecord) AcceptResult {
	guild := x.guilds[record.guildID]
	record.accepted = true
	delete(guild.pending, record.inviteID)
	unlinkGuildPendingLocked(guild, record)
	unlinkPlayerPendingLocked(x, record)
	x.removeExpiryLocked(record)
	x.pendingCount--
	guild.accepted++

	x.acceptOrder++
	x.memberSequence++
	member := &memberRecord{
		playerID: record.playerID,
		inviteID: record.inviteID,
		joinedAt: x.clock,
		sequence: x.memberSequence,
	}
	guild.members[record.playerID] = member
	guild.memberOrder = append(guild.memberOrder, record.playerID)
	x.memberCount++
	x.stats.Accepted++
	x.updateHistoryLocked(record)

	return AcceptResult{
		InviteID:   record.inviteID,
		GuildID:    record.guildID,
		PlayerID:   record.playerID,
		Members:    len(guild.memberOrder),
		Clock:      x.clock,
		Order:      x.acceptOrder,
		Generation: x.generation,
	}
}

func (x *GuildInviteLedger) acceptInvite(inviteID string) (AcceptResult, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	record := x.invites[inviteID]
	if record == nil {
		x.stats.AcceptRejects++
		return AcceptResult{}, ErrInviteUnknown
	}
	if err := x.checkAcceptLocked(record); err != nil {
		x.stats.AcceptRejects++
		return AcceptResult{}, err
	}
	return x.commitAcceptLocked(record), nil
}

func (x *GuildInviteLedger) acceptInviteBatch(inviteIDs []string) (BatchAccept, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if len(inviteIDs) == 0 {
		return BatchAccept{Generation: x.generation}, nil
	}

	planned := make([]*inviteRecord, 0, len(inviteIDs))
	seenIDs := make(map[string]struct{}, len(inviteIDs))
	seenPlayers := make(map[string]struct{}, len(inviteIDs))
	memberAdds := make(map[string]int)
	for _, inviteID := range inviteIDs {
		if _, duplicate := seenIDs[inviteID]; duplicate {
			x.stats.AcceptRejects++
			return BatchAccept{}, ErrDuplicateInBatch
		}
		seenIDs[inviteID] = struct{}{}
		record := x.invites[inviteID]
		if record == nil {
			x.stats.AcceptRejects++
			return BatchAccept{}, ErrInviteUnknown
		}
		if err := x.checkAcceptLocked(record); err != nil {
			x.stats.AcceptRejects++
			return BatchAccept{}, err
		}
		playerKey := record.guildID + "\x00" + record.playerID
		if _, duplicate := seenPlayers[playerKey]; duplicate {
			x.stats.AcceptRejects++
			return BatchAccept{}, ErrAlreadyMember
		}
		seenPlayers[playerKey] = struct{}{}
		memberAdds[record.guildID]++
		planned = append(planned, record)
	}
	for guildID, additions := range memberAdds {
		guild := x.guilds[guildID]
		if guild == nil || len(guild.memberOrder)+additions > x.cfg.MaxMembers {
			x.stats.AcceptRejects++
			return BatchAccept{}, ErrGuildFull
		}
	}

	for _, record := range planned {
		x.commitAcceptLocked(record)
	}
	return BatchAccept{Accepted: len(planned), Generation: x.generation}, nil
}

func (x *GuildInviteLedger) revokeInvite(inviteID string) (InviteStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	record := x.invites[inviteID]
	if record == nil {
		return InviteStamp{}, ErrInviteUnknown
	}
	if record.accepted {
		return InviteStamp{}, ErrInviteAccepted
	}
	if record.revoked {
		return InviteStamp{}, ErrInviteRevoked
	}
	if record.expired || record.expiresAt <= x.clock {
		if !record.expired {
			x.expirePendingLocked(record)
		}
		return InviteStamp{}, ErrInviteExpired
	}
	guild := x.guilds[record.guildID]
	record.revoked = true
	delete(guild.pending, record.inviteID)
	unlinkGuildPendingLocked(guild, record)
	unlinkPlayerPendingLocked(x, record)
	x.removeExpiryLocked(record)
	x.pendingCount--
	guild.revoked++
	x.stats.Revoked++
	x.updateHistoryLocked(record)
	return inviteStamp(record), nil
}

func (x *GuildInviteLedger) status(inviteID string) (InviteStatus, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	record := x.invites[inviteID]
	if record == nil {
		return InviteStatus{}, ErrInviteUnknown
	}
	return inviteStamp(record), nil
}

func (x *GuildInviteLedger) remaining(inviteID string) (uint64, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	record := x.invites[inviteID]
	if record == nil {
		return 0, ErrInviteUnknown
	}
	if !isPendingRecord(record) || record.expiresAt <= x.clock {
		return 0, nil
	}
	return record.expiresAt - x.clock, nil
}

func (x *GuildInviteLedger) guildOfPlayer(guildID, playerID string) (MemberStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	guild := x.guilds[guildID]
	if guild == nil {
		return MemberStamp{}, ErrGuildUnknown
	}
	member := guild.members[playerID]
	if member == nil {
		return MemberStamp{}, ErrMemberUnknown
	}
	return memberStamp(guildID, member), nil
}

func (x *GuildInviteLedger) membersOf(guildID string, limit int) ([]MemberStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	guild := x.guilds[guildID]
	if guild == nil {
		return nil, ErrGuildUnknown
	}
	result := make([]MemberStamp, 0)
	if limit <= 0 {
		return result, nil
	}
	for _, playerID := range guild.memberOrder {
		member := guild.members[playerID]
		if member != nil {
			result = append(result, memberStamp(guildID, member))
		}
		if len(result) >= limit {
			break
		}
	}
	return result, nil
}

func (x *GuildInviteLedger) pendingForGuild(guildID string, limit int) ([]InviteStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	guild := x.guilds[guildID]
	if guild == nil {
		return nil, ErrGuildUnknown
	}
	result := make([]InviteStamp, 0)
	if limit <= 0 {
		return result, nil
	}
	for record := guild.pendingHead; record != nil && len(result) < limit; record = record.guildNext {
		if isPendingRecord(record) && guild.pending[record.inviteID] == record {
			result = append(result, inviteStamp(record))
		}
	}
	return result, nil
}

func (x *GuildInviteLedger) pendingForPlayer(playerID string, limit int) ([]InviteStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	result := make([]InviteStamp, 0)
	if limit <= 0 {
		return result, nil
	}
	list := x.playerPending[playerID]
	if list == nil {
		return result, nil
	}
	for record := list.head; record != nil && len(result) < limit; record = record.playerNext {
		if isPendingRecord(record) {
			result = append(result, inviteStamp(record))
		}
	}
	return result, nil
}

func (x *GuildInviteLedger) guildReport(guildID string) (GuildStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	guild := x.guilds[guildID]
	if guild == nil {
		return GuildStamp{}, ErrGuildUnknown
	}
	return GuildStamp{
		GuildID:  guild.guildID,
		Members:  len(guild.memberOrder),
		Pending:  len(guild.pending),
		Accepted: guild.accepted,
		Revoked:  guild.revoked,
		Expired:  guild.expired,
	}, nil
}

func dueInvite(record *inviteRecord) DueInvite {
	return DueInvite{
		InviteID:  record.inviteID,
		GuildID:   record.guildID,
		PlayerID:  record.playerID,
		ExpiresAt: record.expiresAt,
		Sequence:  record.sequence,
	}
}

func (x *GuildInviteLedger) nextExpiry() (DueInvite, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for x.dueHeap.Len() > 0 {
		record := x.dueHeap[0]
		if !isPendingRecord(record) || x.invites[record.inviteID] != record {
			heap.Pop(&x.dueHeap)
			continue
		}
		return dueInvite(record), nil
	}
	return DueInvite{}, ErrNoExpiry
}

func (x *GuildInviteLedger) upcomingExpiries(limit int) ([]DueInvite, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	result := make([]DueInvite, 0)
	if limit <= 0 || x.dueHeap.Len() == 0 {
		return result, nil
	}
	heapCopy := append(dueRecordHeap(nil), x.dueHeap...)
	heap.Init(&heapCopy)
	for heapCopy.Len() > 0 && len(result) < limit {
		record := heap.Pop(&heapCopy).(*inviteRecord)
		if isPendingRecord(record) && x.invites[record.inviteID] == record {
			result = append(result, dueInvite(record))
		}
	}
	return result, nil
}

func (x *GuildInviteLedger) advance(now uint64) (ExpireResult, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if now < x.clock {
		return ExpireResult{Clock: x.clock}, ErrClockRegression
	}
	x.clock = now
	nowBucket := expiryBucketKey(now, x.cfg.BucketSpan)
	x.expiryCursor = nowBucket
	result := ExpireResult{Clock: now}

	dueKeys := make([]uint64, 0)
	for x.expiryHeap.Len() > 0 {
		key := heap.Pop(&x.expiryHeap).(uint64)
		if key > nowBucket {
			heap.Push(&x.expiryHeap, key)
			break
		}
		dueKeys = append(dueKeys, key)
	}

	visitedKeys := make(map[uint64]struct{}, len(dueKeys))
	for _, key := range dueKeys {
		if _, visited := visitedKeys[key]; visited {
			continue
		}
		visitedKeys[key] = struct{}{}
		bucket := x.expiryBuckets[key]
		if len(bucket) == 0 {
			delete(x.expiryBuckets, key)
			continue
		}
		result.Buckets++
		delete(x.expiryBuckets, key)

		due := make([]*inviteRecord, 0, len(bucket))
		future := make([]*inviteRecord, 0, len(bucket))
		for _, record := range bucket {
			if record == nil {
				continue
			}
			record.bucketIndex = -1
			if isPendingRecord(record) && record.expiresAt <= now {
				due = append(due, record)
			} else if isPendingRecord(record) {
				future = append(future, record)
			}
		}
		for _, record := range due {
			record.bucketKey = 0
			x.expirePendingFromBucketLocked(record)
			result.Expired++
		}
		for _, record := range future {
			x.addExpiryLocked(record)
		}
	}
	return result, nil
}

func (x *GuildInviteLedger) expirePendingFromBucketLocked(record *inviteRecord) {
	record.expired = true
	if guild := x.guilds[record.guildID]; guild != nil {
		delete(guild.pending, record.inviteID)
		unlinkGuildPendingLocked(guild, record)
		guild.expired++
	}
	unlinkPlayerPendingLocked(x, record)
	x.pendingCount--
	x.stats.Expired++
	x.updateHistoryLocked(record)
}

func (x *GuildInviteLedger) recentInvites(limit int) ([]InviteRecord, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	result := make([]InviteRecord, 0)
	if limit <= 0 {
		return result, nil
	}
	for index := len(x.history) - 1; index >= 0 && len(result) < limit; index-- {
		result = append(result, x.history[index])
	}
	return result, nil
}

func (x *GuildInviteLedger) retireGuild(guildID string) (GuildStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	guild := x.guilds[guildID]
	if guild == nil {
		return GuildStamp{}, ErrGuildUnknown
	}
	stamp := GuildStamp{
		GuildID:  guild.guildID,
		Members:  len(guild.memberOrder),
		Pending:  len(guild.pending),
		Accepted: guild.accepted,
		Revoked:  guild.revoked,
		Expired:  guild.expired,
	}

	for _, record := range guild.pending {
		record.retired = true
		unlinkPlayerPendingLocked(x, record)
		x.removeExpiryLocked(record)
	}
	x.pendingCount -= len(guild.pending)
	x.memberCount -= len(guild.memberOrder)
	for inviteID := range guild.invites {
		delete(x.invites, inviteID)
	}

	shell := &guildRecord{
		guildID:  guild.guildID,
		accepted: guild.accepted,
		revoked:  guild.revoked,
		expired:  guild.expired,
		sequence: guild.sequence,
	}
	x.retired = append(x.retired, shell)
	delete(x.guilds, guildID)
	x.stats.Retires++
	return stamp, nil
}

func (x *GuildInviteLedger) rotateIndex() (IndexStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.generation++
	return IndexStamp{
		Generation: x.generation,
		Clock:      x.clock,
		Guilds:     len(x.guilds),
		Pending:    x.pendingCount,
		Members:    x.memberCount,
	}, nil
}

func (x *GuildInviteLedger) compact() (CompactResult, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	freed := min(x.cfg.CompactBatch, len(x.retired))
	if freed > 0 {
		remaining := make([]*guildRecord, 0, len(x.retired)-freed)
		remaining = append(remaining, x.retired[freed:]...)
		x.retired = remaining
	}
	for key, bucket := range x.expiryBuckets {
		if len(bucket) == 0 {
			delete(x.expiryBuckets, key)
		}
	}
	x.stats.Compactions++
	return CompactResult{
		Freed:     freed,
		Remaining: len(x.retired),
		Guilds:    len(x.guilds),
		Pending:   x.pendingCount,
	}, nil
}
