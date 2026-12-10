package task

import (
	"container/heap"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
)

const (
	snapshotFormat  = "gsb-batch68-guild-invite-ledger"
	snapshotVersion = 1
)

type snapshotInviteDTO struct {
	InviteID    string `json:"invite_id"`
	GuildID     string `json:"guild_id"`
	PlayerID    string `json:"player_id"`
	CreatedAt   uint64 `json:"created_at"`
	ExpiresAt   uint64 `json:"expires_at"`
	Accepted    bool   `json:"accepted"`
	Revoked     bool   `json:"revoked"`
	Expired     bool   `json:"expired"`
	Sequence    uint64 `json:"sequence"`
	BucketKey   uint64 `json:"bucket_key"`
	BucketIndex int    `json:"bucket_index"`
}

type snapshotGuildDTO struct {
	GuildID      string        `json:"guild_id"`
	Members      []MemberStamp `json:"members"`
	PendingOrder []string      `json:"pending_order"`
	Accepted     int           `json:"accepted"`
	Revoked      int           `json:"revoked"`
	Expired      int           `json:"expired"`
	Sequence     uint64        `json:"sequence"`
}

type snapshotBucketDTO struct {
	Key       uint64   `json:"key"`
	InviteIDs []string `json:"invite_ids"`
}

type snapshotPlayerPendingDTO struct {
	PlayerID  string   `json:"player_id"`
	InviteIDs []string `json:"invite_ids"`
}

type snapshotRetiredGuildDTO struct {
	GuildID  string `json:"guild_id"`
	Accepted int    `json:"accepted"`
	Revoked  int    `json:"revoked"`
	Expired  int    `json:"expired"`
	Sequence uint64 `json:"sequence"`
}

type snapshotDataDTO struct {
	Format         string                     `json:"format"`
	Version        int                        `json:"version"`
	Config         Config                     `json:"config"`
	Clock          uint64                     `json:"clock"`
	Generation     uint64                     `json:"generation"`
	InviteSequence uint64                     `json:"invite_sequence"`
	MemberSequence uint64                     `json:"member_sequence"`
	AcceptOrder    uint64                     `json:"accept_order"`
	GuildSequence  uint64                     `json:"guild_sequence"`
	ExpiryCursor   uint64                     `json:"expiry_cursor"`
	Stats          Stats                      `json:"stats"`
	Guilds         []snapshotGuildDTO         `json:"guilds"`
	Invites        []snapshotInviteDTO        `json:"invites"`
	ExpiryBuckets  []snapshotBucketDTO        `json:"expiry_buckets"`
	PlayerPending  []snapshotPlayerPendingDTO `json:"player_pending"`
	History        []InviteRecord             `json:"history"`
	RetiredGuilds  []snapshotRetiredGuildDTO  `json:"retired_guilds"`
}

type snapshotEnvelope struct {
	Format   string          `json:"format"`
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Data     json.RawMessage `json:"data"`
}

func (x *GuildInviteLedger) buildSnapshotDTOLocked() snapshotDataDTO {
	x.syncGaugesLocked()
	dto := snapshotDataDTO{
		Format:         snapshotFormat,
		Version:        snapshotVersion,
		Config:         x.cfg,
		Clock:          x.clock,
		Generation:     x.generation,
		InviteSequence: x.inviteSequence,
		MemberSequence: x.memberSequence,
		AcceptOrder:    x.acceptOrder,
		GuildSequence:  x.guildSequence,
		ExpiryCursor:   x.expiryCursor,
		Stats:          x.stats,
		History:        append([]InviteRecord(nil), x.history...),
	}

	inviteIDs := make([]string, 0, len(x.invites))
	for inviteID := range x.invites {
		inviteIDs = append(inviteIDs, inviteID)
	}
	sort.Slice(inviteIDs, func(i, j int) bool { return x.invites[inviteIDs[i]].sequence < x.invites[inviteIDs[j]].sequence })
	dto.Invites = make([]snapshotInviteDTO, 0, len(inviteIDs))
	for _, inviteID := range inviteIDs {
		record := x.invites[inviteID]
		dto.Invites = append(dto.Invites, snapshotInviteDTO{
			InviteID:    record.inviteID,
			GuildID:     record.guildID,
			PlayerID:    record.playerID,
			CreatedAt:   record.createdAt,
			ExpiresAt:   record.expiresAt,
			Accepted:    record.accepted,
			Revoked:     record.revoked,
			Expired:     record.expired,
			Sequence:    record.sequence,
			BucketKey:   record.bucketKey,
			BucketIndex: record.bucketIndex,
		})
	}

	guildIDs := make([]string, 0, len(x.guilds))
	for guildID := range x.guilds {
		guildIDs = append(guildIDs, guildID)
	}
	sort.Strings(guildIDs)
	dto.Guilds = make([]snapshotGuildDTO, 0, len(guildIDs))
	for _, guildID := range guildIDs {
		guild := x.guilds[guildID]
		guildDTO := snapshotGuildDTO{
			GuildID:  guild.guildID,
			Members:  make([]MemberStamp, 0, len(guild.memberOrder)),
			Accepted: guild.accepted,
			Revoked:  guild.revoked,
			Expired:  guild.expired,
			Sequence: guild.sequence,
		}
		for _, playerID := range guild.memberOrder {
			if member := guild.members[playerID]; member != nil {
				guildDTO.Members = append(guildDTO.Members, memberStamp(guild.guildID, member))
			}
		}
		guildDTO.PendingOrder = make([]string, 0, len(guild.pending))
		for record := guild.pendingHead; record != nil; record = record.guildNext {
			guildDTO.PendingOrder = append(guildDTO.PendingOrder, record.inviteID)
		}
		dto.Guilds = append(dto.Guilds, guildDTO)
	}

	bucketKeys := make([]uint64, 0, len(x.expiryBuckets))
	for key := range x.expiryBuckets {
		bucketKeys = append(bucketKeys, key)
	}
	sort.Slice(bucketKeys, func(i, j int) bool { return bucketKeys[i] < bucketKeys[j] })
	dto.ExpiryBuckets = make([]snapshotBucketDTO, 0, len(bucketKeys))
	for _, key := range bucketKeys {
		bucket := x.expiryBuckets[key]
		ids := make([]string, 0, len(bucket))
		for _, record := range bucket {
			if record != nil {
				ids = append(ids, record.inviteID)
			}
		}
		dto.ExpiryBuckets = append(dto.ExpiryBuckets, snapshotBucketDTO{Key: key, InviteIDs: ids})
	}

	playerIDs := make([]string, 0, len(x.playerPending))
	for playerID := range x.playerPending {
		playerIDs = append(playerIDs, playerID)
	}
	sort.Strings(playerIDs)
	dto.PlayerPending = make([]snapshotPlayerPendingDTO, 0, len(playerIDs))
	for _, playerID := range playerIDs {
		list := x.playerPending[playerID]
		ids := make([]string, 0)
		for record := list.head; record != nil; record = record.playerNext {
			ids = append(ids, record.inviteID)
		}
		dto.PlayerPending = append(dto.PlayerPending, snapshotPlayerPendingDTO{PlayerID: playerID, InviteIDs: ids})
	}

	dto.RetiredGuilds = make([]snapshotRetiredGuildDTO, 0, len(x.retired))
	for _, shell := range x.retired {
		dto.RetiredGuilds = append(dto.RetiredGuilds, snapshotRetiredGuildDTO{
			GuildID:  shell.guildID,
			Accepted: shell.accepted,
			Revoked:  shell.revoked,
			Expired:  shell.expired,
			Sequence: shell.sequence,
		})
	}
	return dto
}

func (x *GuildInviteLedger) snapshot() ([]byte, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	payload, err := json.Marshal(x.buildSnapshotDTOLocked())
	if err != nil {
		return nil, fmt.Errorf("encode guild invite snapshot: %w", err)
	}
	digest := sha256.Sum256(payload)
	image, err := json.Marshal(snapshotEnvelope{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(digest[:]),
		Data:     payload,
	})
	if err != nil {
		return nil, fmt.Errorf("encode guild invite snapshot envelope: %w", err)
	}
	return image, nil
}

func badSnapshot(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBadSnapshot, fmt.Sprintf(format, args...))
}

func decodeSnapshot(data []byte) (*GuildInviteLedger, error) {
	if len(data) == 0 {
		return nil, badSnapshot("empty image")
	}
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, badSnapshot("envelope decode: %v", err)
	}
	if envelope.Format != snapshotFormat || envelope.Version != snapshotVersion || len(envelope.Data) == 0 {
		return nil, badSnapshot("unsupported snapshot envelope")
	}
	digest := sha256.Sum256(envelope.Data)
	expected, err := hex.DecodeString(envelope.Checksum)
	if err != nil || len(expected) != sha256.Size || subtle.ConstantTimeCompare(expected, digest[:]) != 1 {
		return nil, badSnapshot("checksum mismatch")
	}
	var dto snapshotDataDTO
	if err := json.Unmarshal(envelope.Data, &dto); err != nil {
		return nil, badSnapshot("payload decode: %v", err)
	}
	if dto.Format != snapshotFormat || dto.Version != snapshotVersion {
		return nil, badSnapshot("unsupported snapshot payload")
	}
	if err := validateGuildConfig(dto.Config); err != nil {
		return nil, badSnapshot("invalid config: %v", err)
	}
	candidate := &GuildInviteLedger{
		cfg:            dto.Config,
		clock:          dto.Clock,
		generation:     dto.Generation,
		inviteSequence: dto.InviteSequence,
		memberSequence: dto.MemberSequence,
		acceptOrder:    dto.AcceptOrder,
		guildSequence:  dto.GuildSequence,
		expiryCursor:   dto.ExpiryCursor,
		guilds:         make(map[string]*guildRecord),
		invites:        make(map[string]*inviteRecord),
		expiryBuckets:  make(map[uint64][]*inviteRecord),
		expiryHeap:     make(expiryHeap, 0),
		dueHeap:        make(dueRecordHeap, 0, len(dto.Invites)),
		playerPending:  make(map[string]*playerPendingList),
		history:        append([]InviteRecord(nil), dto.History...),
		retired:        make([]*guildRecord, 0, len(dto.RetiredGuilds)),
		stats:          dto.Stats,
	}

	sequenceSeen := make(map[uint64]struct{}, len(dto.Invites))
	for _, dtoInvite := range dto.Invites {
		if !validToken(dtoInvite.InviteID, MaxIDLength) || !validToken(dtoInvite.GuildID, MaxIDLength) || !validToken(dtoInvite.PlayerID, MaxIDLength) {
			return nil, badSnapshot("invalid invite identifier")
		}
		if dtoInvite.Sequence == 0 || dtoInvite.Sequence > dto.InviteSequence {
			return nil, badSnapshot("invite sequence outside ledger sequence")
		}
		if _, exists := sequenceSeen[dtoInvite.Sequence]; exists {
			return nil, badSnapshot("duplicate invite sequence")
		}
		sequenceSeen[dtoInvite.Sequence] = struct{}{}
		if candidate.invites[dtoInvite.InviteID] != nil {
			return nil, badSnapshot("duplicate invite id")
		}
		record := &inviteRecord{
			inviteID:    dtoInvite.InviteID,
			guildID:     dtoInvite.GuildID,
			playerID:    dtoInvite.PlayerID,
			createdAt:   dtoInvite.CreatedAt,
			expiresAt:   dtoInvite.ExpiresAt,
			accepted:    dtoInvite.Accepted,
			revoked:     dtoInvite.Revoked,
			expired:     dtoInvite.Expired,
			sequence:    dtoInvite.Sequence,
			bucketKey:   dtoInvite.BucketKey,
			bucketIndex: -1,
			historyPos:  -1,
		}
		candidate.invites[record.inviteID] = record
		candidate.dueHeap = append(candidate.dueHeap, record)
	}
	heap.Init(&candidate.dueHeap)

	guildIDs := make(map[string]struct{}, len(dto.Guilds))
	for _, dtoGuild := range dto.Guilds {
		if !validToken(dtoGuild.GuildID, MaxIDLength) {
			return nil, badSnapshot("invalid guild id")
		}
		if _, exists := guildIDs[dtoGuild.GuildID]; exists {
			return nil, badSnapshot("duplicate guild")
		}
		guildIDs[dtoGuild.GuildID] = struct{}{}
		guild := newGuildRecord(dtoGuild.GuildID)
		guild.accepted = dtoGuild.Accepted
		guild.revoked = dtoGuild.Revoked
		guild.expired = dtoGuild.Expired
		guild.sequence = dtoGuild.Sequence

		memberSequences := make(map[uint64]struct{}, len(dtoGuild.Members))
		for _, member := range dtoGuild.Members {
			if !validToken(member.PlayerID, MaxIDLength) || !validToken(member.InviteID, MaxIDLength) {
				return nil, badSnapshot("invalid member identifier")
			}
			if member.GuildID != dtoGuild.GuildID || member.Sequence == 0 || member.Sequence > dto.MemberSequence {
				return nil, badSnapshot("invalid member row")
			}
			if _, exists := guild.members[member.PlayerID]; exists {
				return nil, badSnapshot("duplicate roster member")
			}
			if _, exists := memberSequences[member.Sequence]; exists {
				return nil, badSnapshot("duplicate member sequence")
			}
			memberSequences[member.Sequence] = struct{}{}
			guild.members[member.PlayerID] = &memberRecord{
				playerID: member.PlayerID,
				inviteID: member.InviteID,
				joinedAt: member.JoinedAt,
				sequence: member.Sequence,
			}
			guild.memberOrder = append(guild.memberOrder, member.PlayerID)
			candidate.memberCount++
		}

		var lastPendingSequence uint64
		pendingSeen := make(map[string]struct{}, len(dtoGuild.PendingOrder))
		for _, inviteID := range dtoGuild.PendingOrder {
			record := candidate.invites[inviteID]
			if record == nil || record.guildID != dtoGuild.GuildID || !isPendingRecord(record) {
				return nil, badSnapshot("guild pending order references invalid invite")
			}
			if _, exists := pendingSeen[inviteID]; exists {
				return nil, badSnapshot("duplicate guild pending order")
			}
			pendingSeen[inviteID] = struct{}{}
			if record.sequence <= lastPendingSequence {
				return nil, badSnapshot("guild pending order is not creation ordered")
			}
			lastPendingSequence = record.sequence
			guild.pending[inviteID] = record
			appendGuildPendingLocked(guild, record)
			candidate.pendingCount++
		}
		candidate.guilds[dtoGuild.GuildID] = guild
	}

	for _, record := range candidate.invites {
		guild := candidate.guilds[record.guildID]
		if guild == nil {
			return nil, badSnapshot("invite references missing guild")
		}
		guild.invites[record.inviteID] = record
	}

	pendingRecords := make(map[*inviteRecord]struct{})
	for _, guild := range candidate.guilds {
		for record := guild.pendingHead; record != nil; record = record.guildNext {
			pendingRecords[record] = struct{}{}
			appendPlayerPendingLocked(candidate, record)
		}
	}

	bucketSeen := make(map[string]int)
	bucketKeys := make(map[uint64]struct{}, len(dto.ExpiryBuckets))
	for _, bucketDTO := range dto.ExpiryBuckets {
		if _, exists := bucketKeys[bucketDTO.Key]; exists {
			return nil, badSnapshot("duplicate expiry bucket")
		}
		bucketKeys[bucketDTO.Key] = struct{}{}
		bucket := make([]*inviteRecord, 0, len(bucketDTO.InviteIDs))
		for slot, inviteID := range bucketDTO.InviteIDs {
			record := candidate.invites[inviteID]
			if record == nil || !isPendingRecord(record) {
				return nil, badSnapshot("expiry bucket references invalid invite")
			}
			if bucketSeen[inviteID] != 0 {
				return nil, badSnapshot("invite appears in multiple expiry buckets")
			}
			bucketSeen[inviteID]++
			record.bucketKey = bucketDTO.Key
			record.bucketIndex = slot
			bucket = append(bucket, record)
		}
		candidate.expiryBuckets[bucketDTO.Key] = bucket
		candidate.expiryHeap = append(candidate.expiryHeap, bucketDTO.Key)
	}
	heap.Init(&candidate.expiryHeap)
	for record := range pendingRecords {
		if bucketSeen[record.inviteID] != 1 {
			return nil, badSnapshot("pending invite missing from expiry buckets")
		}
	}
	for inviteID, count := range bucketSeen {
		if count != 1 || !isPendingRecord(candidate.invites[inviteID]) {
			return nil, badSnapshot("expiry bucket membership inconsistent")
		}
	}

	expectedPlayerPending := make(map[string][]string)
	for playerID, list := range candidate.playerPending {
		ids := make([]string, 0)
		for record := list.head; record != nil; record = record.playerNext {
			ids = append(ids, record.inviteID)
		}
		expectedPlayerPending[playerID] = ids
	}
	if len(dto.PlayerPending) != len(expectedPlayerPending) {
		return nil, badSnapshot("player pending index count mismatch")
	}
	for _, playerDTO := range dto.PlayerPending {
		expected, exists := expectedPlayerPending[playerDTO.PlayerID]
		if !exists || !equalStringSlices(expected, playerDTO.InviteIDs) {
			return nil, badSnapshot("player pending index mismatch")
		}
	}

	for index := range candidate.history {
		if record := candidate.invites[candidate.history[index].InviteID]; record != nil {
			record.historyPos = index
		}
	}
	retiredIDs := make(map[string]struct{}, len(dto.RetiredGuilds))
	for _, retiredDTO := range dto.RetiredGuilds {
		if !validToken(retiredDTO.GuildID, MaxIDLength) {
			return nil, badSnapshot("invalid retired guild id")
		}
		if _, exists := retiredIDs[retiredDTO.GuildID]; exists {
			return nil, badSnapshot("duplicate retired guild shell")
		}
		retiredIDs[retiredDTO.GuildID] = struct{}{}
		candidate.retired = append(candidate.retired, &guildRecord{
			guildID:  retiredDTO.GuildID,
			accepted: retiredDTO.Accepted,
			revoked:  retiredDTO.Revoked,
			expired:  retiredDTO.Expired,
			sequence: retiredDTO.Sequence,
		})
	}

	if dto.Stats.Guilds != len(candidate.guilds) || dto.Stats.Pending != candidate.pendingCount || dto.Stats.Members != candidate.memberCount {
		return nil, badSnapshot("stat gauges inconsistent")
	}
	if dto.Stats.Created != dto.InviteSequence || dto.Stats.Accepted != dto.AcceptOrder {
		return nil, badSnapshot("stat counters inconsistent")
	}
	if dto.Generation == 0 {
		return nil, badSnapshot("generation must be positive")
	}
	if err := candidate.verifyLocked(); err != nil {
		return nil, badSnapshot("invariant verification: %v", err)
	}
	return candidate, nil
}

func equalStringSlices(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func (x *GuildInviteLedger) restore(data []byte) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	candidate, err := decodeSnapshot(data)
	if err != nil {
		return err
	}
	x.cfg = candidate.cfg
	x.clock = candidate.clock
	x.generation = candidate.generation
	x.inviteSequence = candidate.inviteSequence
	x.memberSequence = candidate.memberSequence
	x.acceptOrder = candidate.acceptOrder
	x.guildSequence = candidate.guildSequence
	x.guilds = candidate.guilds
	x.invites = candidate.invites
	x.expiryBuckets = candidate.expiryBuckets
	x.expiryHeap = candidate.expiryHeap
	x.dueHeap = candidate.dueHeap
	x.expiryCursor = candidate.expiryCursor
	x.history = candidate.history
	x.retired = candidate.retired
	x.playerPending = candidate.playerPending
	x.pendingCount = candidate.pendingCount
	x.memberCount = candidate.memberCount
	x.stats = candidate.stats
	x.stats.Restores++
	return nil
}
