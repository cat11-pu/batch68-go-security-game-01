package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/gob"
	"errors"
	"sort"
	"sync"
)

// Errors reported while opening and closing sessions, updating heartbeats,
// managing friendships, retiring players and restoring a snapshot.
var (
	ErrInvalidPlayer    = errors.New("friend presence index: invalid player id")
	ErrInvalidFriend    = errors.New("friend presence index: invalid friend id")
	ErrInvalidSession   = errors.New("friend presence index: invalid session id")
	ErrAlreadyOnline    = errors.New("friend presence index: player already online")
	ErrOffline          = errors.New("friend presence index: player offline")
	ErrSessionExists    = errors.New("friend presence index: session already tracked")
	ErrSessionUnknown   = errors.New("friend presence index: session not tracked")
	ErrSessionStale     = errors.New("friend presence index: session is no longer current")
	ErrPlayerUnknown    = errors.New("friend presence index: player not tracked")
	ErrFriendExists     = errors.New("friend presence index: friendship already tracked")
	ErrFriendUnknown    = errors.New("friend presence index: friendship not tracked")
	ErrSelfFriend       = errors.New("friend presence index: player cannot befriend itself")
	ErrFriendLimit      = errors.New("friend presence index: friend limit reached")
	ErrEmptyBatch       = errors.New("friend presence index: empty batch")
	ErrDuplicateInBatch = errors.New("friend presence index: duplicate item in batch")
	ErrCapacity         = errors.New("friend presence index: player capacity exhausted")
	ErrClockRegression  = errors.New("friend presence index: clock moved backwards")
	ErrNoExpiry         = errors.New("friend presence index: no active session")
	ErrBadConfig        = errors.New("friend presence index: invalid configuration")
	ErrBadSnapshot      = errors.New("friend presence index: malformed snapshot")
	ErrInconsistent     = errors.New("friend presence index: internal accounting inconsistent")
)

// Documented bounds and defaults for one presence index.
const (
	DefaultSessionTTL   = 300
	MaxSessionTTLLimit  = 1000000
	DefaultMaxPlayers   = 100000
	MaxPlayersLimit     = 200000
	DefaultMaxFriends   = 1000
	MaxFriendsLimit     = 10000
	DefaultBucketSpan   = 64
	MaxBucketSpanLimit  = 4096
	DefaultMaxBuckets   = 256
	MaxBucketsLimit     = 4096
	DefaultCompactBatch = 512
	MaxCompactBatch     = 65536
	MaxIDLength         = 64
)

// Config bounds one presence index. SessionTTL is how many clock ticks an open
// session stays active without a heartbeat. MaxPlayers is the hard ceiling on
// tracked players and MaxFriends the ceiling on friends of one player.
// BucketSpan groups that many expiry ticks into one bucket of the session index
// and MaxBuckets caps how many buckets are retained. CompactBatch bounds how many
// retired player shells one compaction frees. A zero value is replaced by the
// documented default; the constructor clips a value outside the hard bounds,
// while Configure rejects it.
type Config struct {
	SessionTTL   int
	MaxPlayers   int
	MaxFriends   int
	BucketSpan   int
	MaxBuckets   int
	CompactBatch int
}

// Stats is a point-in-time counter and gauge view of one presence index.
type Stats struct {
	Opened        uint64
	OpenRejects   uint64
	Offlines      uint64
	Heartbeats    uint64
	FriendAdds    uint64
	FriendRemoves uint64
	FriendRejects uint64
	Expired       uint64
	Retired       uint64
	Compactions   uint64
	Restores      uint64
	Players       int
	Online        int
	Sessions      int
	Friends       int
	Clock         uint64
	Generation    uint64
}

// SessionSeed is one player and session submitted to OpenSessionBatch.
type SessionSeed struct {
	PlayerID  string
	SessionID string
}

// OnlineResult reports one successful session open or heartbeat. OnlineFriends
// is the player's online friend count at that moment, Order is the global open
// order and Generation is the current index generation.
type OnlineResult struct {
	PlayerID      string
	SessionID     string
	OnlineFriends int
	ExpiresAt     uint64
	Order         uint64
	Generation    uint64
}

// BatchOnline summarizes one successful OpenSessionBatch call.
type BatchOnline struct {
	Online     int
	Generation uint64
}

// OfflineResult reports one successful session close. OnlineFriends is the
// player's online friend count after the close.
type OfflineResult struct {
	PlayerID      string
	SessionID     string
	OnlineFriends int
	Clock         uint64
	Generation    uint64
}

// FriendSeed is one friendship submitted to AddFriend or AddFriendBatch.
type FriendSeed struct {
	PlayerID string
	FriendID string
}

// BatchFriend summarizes one successful AddFriendBatch call.
type BatchFriend struct {
	Added int
}

// FriendshipStamp is the externally visible result of one friendship change.
// Friends is the player's friend count after the change and Sequence is the
// global friendship order.
type FriendshipStamp struct {
	PlayerID string
	FriendID string
	Friends  int
	Sequence uint64
}

// PlayerStamp is the externally visible state of one tracked player. Sessions
// counts how many sessions the player has opened in total.
type PlayerStamp struct {
	PlayerID      string
	Online        bool
	SessionID     string
	Since         uint64
	ExpiresAt     uint64
	Friends       int
	OnlineFriends int
	Sessions      uint64
}

// SessionStamp is the externally visible state of one session.
type SessionStamp struct {
	SessionID string
	PlayerID  string
	OpenedAt  uint64
	ExpiresAt uint64
	Sequence  uint64
	Active    bool
}

// FriendPresence is one friend row of a player's friend list.
type FriendPresence struct {
	PlayerID  string
	Online    bool
	SessionID string
	Since     uint64
}

// SessionDue names one active session and its expiry tick.
type SessionDue struct {
	SessionID string
	PlayerID  string
	ExpiresAt uint64
	Sequence  uint64
}

// AdvanceResult reports one clock advance. Expired is the number of sessions
// that expired and Buckets the number of expiry buckets visited.
type AdvanceResult struct {
	Clock   uint64
	Expired int
	Buckets int
}

// CompactResult reports one compaction. Freed and Remaining count retired player
// shells before and after the call, Players is the live player count and
// Sessions is the active session count.
type CompactResult struct {
	Freed     int
	Remaining int
	Players   int
	Sessions  int
}

// IndexStamp is the visible marker of one index generation.
type IndexStamp struct {
	Generation uint64
	Clock      uint64
	Players    int
	Online     int
	Sessions   int
}

// sessionRecord is the private state of one session.
type sessionRecord struct {
	sessionID string
	playerID  string
	openedAt  uint64
	expiresAt uint64
	sequence  uint64
	active    bool
	bucketID  uint64
	linked    bool
	prev      *sessionRecord
	next      *sessionRecord
}

// playerRecord is the private state of one tracked player.
type playerRecord struct {
	playerID     string
	sequence     uint64
	online       bool
	sessionID    string
	since        uint64
	friends      map[string]uint64
	friendOrder  []string
	sessionOpens uint64
	retired      bool
}

// expiryBucket is an intrusive doubly linked list of active sessions that share
// one expiry bucket. Keeping links on the session makes both insertion and
// removal constant time even when a bucket contains every player in the index.
type expiryBucket struct {
	head *sessionRecord
	tail *sessionRecord
}

type snapshotFriendImage struct {
	FriendID string
	Sequence uint64
}

type snapshotPlayerImage struct {
	PlayerID     string
	Sequence     uint64
	Online       bool
	SessionID    string
	Since        uint64
	SessionOpens uint64
	Retired      bool
	Friends      []snapshotFriendImage
}

type snapshotSessionImage struct {
	SessionID string
	PlayerID  string
	OpenedAt  uint64
	ExpiresAt uint64
	Sequence  uint64
	Active    bool
}

type presenceSnapshotImage struct {
	Version         uint32
	Config          Config
	Clock           uint64
	Generation      uint64
	PlayerSequence  uint64
	SessionSequence uint64
	FriendSequence  uint64
	ExpiryCursor    uint64
	Stats           Stats
	Players         []snapshotPlayerImage
	Retired         []snapshotPlayerImage
	Sessions        []snapshotSessionImage
}

var presenceSnapshotMagic = [4]byte{'F', 'P', 'I', '1'}

const presenceSnapshotVersion uint32 = 1

// FriendPresenceIndex owns the online state ledger of every tracked player and
// the session index that orders active sessions by their expiry tick. The
// subsystems share one clock, one player, session and friendship sequence, one
// tracked-player ceiling and one generation: opening a session marks the player
// online and schedules the session into the expiry index, closing it clears the
// online state and removes it from the index, advancing the clock only walks the
// expiry buckets at or behind the cursor, and retiring a player removes the
// player, its session and every friendship edge at once.
type FriendPresenceIndex struct {
	mu              sync.Mutex
	cfg             Config
	clock           uint64
	generation      uint64
	playerSequence  uint64
	sessionSequence uint64
	friendSequence  uint64
	players         map[string]*playerRecord
	sessions        map[string]*sessionRecord
	expiryBuckets   map[uint64]*expiryBucket
	expiryCursor    uint64
	retired         []*playerRecord
	stats           Stats
}

// NewFriendPresenceIndex returns a ready index. A zero or out-of-range
// configuration is clipped to the documented defaults and hard bounds; the
// returned object is never nil.
func NewFriendPresenceIndex(cfg Config) *FriendPresenceIndex {
	cfg = normalizePresenceConfig(cfg)
	return &FriendPresenceIndex{
		cfg:           cfg,
		generation:    1,
		players:       make(map[string]*playerRecord),
		sessions:      make(map[string]*sessionRecord),
		expiryBuckets: make(map[uint64]*expiryBucket),
		stats:         Stats{Generation: 1},
	}
}

// Config returns the effective configuration of the index.
func (x *FriendPresenceIndex) Config() Config {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.cfg
}

// Configure validates cfg and replaces the bounds used by subsequent
// operations. Unlike the constructor it rejects a value outside the hard bounds
// with ErrBadConfig and leaves the current state unchanged.
func (x *FriendPresenceIndex) Configure(cfg Config) error {
	if err := validatePresenceConfig(cfg); err != nil {
		return err
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	oldSpan := x.cfg.BucketSpan
	x.cfg = cfg
	if oldSpan != cfg.BucketSpan {
		x.rebuildExpiryLocked()
		x.expiryCursor = x.bucketID(x.clock)
	}
	x.pruneEmptyBucketsLocked()
	return nil
}

// Clock returns the current clock tick.
func (x *FriendPresenceIndex) Clock() uint64 {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.clock
}

// Generation returns the current index generation.
func (x *FriendPresenceIndex) Generation() uint64 {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.generation
}

// OpenSession marks one player online and opens its session. A player ID and a
// session ID are each 1 to 64 lowercase letters, digits, '-' or '_'. A malformed
// field is rejected with ErrInvalidPlayer or ErrInvalidSession; a player already
// online with ErrAlreadyOnline; a session ID already tracked with
// ErrSessionExists; a new player beyond MaxPlayers with ErrCapacity. Every
// rejected open attempt increments OpenRejects. Exactly one open can succeed for
// one player at one clock tick. The session expires at clock plus SessionTTL.
func (x *FriendPresenceIndex) OpenSession(playerID, sessionID string) (OnlineResult, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !validPresenceID(playerID) {
		x.stats.OpenRejects++
		return OnlineResult{}, ErrInvalidPlayer
	}
	if !validPresenceID(sessionID) {
		x.stats.OpenRejects++
		return OnlineResult{}, ErrInvalidSession
	}
	result, err := x.openSessionLocked(playerID, sessionID)
	if err != nil {
		x.stats.OpenRejects++
		return OnlineResult{}, err
	}
	return result, nil
}

// OpenSessionBatch validates every seed and applies the whole batch only when
// all seeds are well formed, distinct by player and session, every player is
// offline and the batch fits the remaining player budget. Otherwise nothing is
// opened and the corresponding error is returned. An empty batch is rejected
// with ErrEmptyBatch.
func (x *FriendPresenceIndex) OpenSessionBatch(sessions []SessionSeed) (BatchOnline, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if len(sessions) == 0 {
		x.stats.OpenRejects++
		return BatchOnline{}, ErrEmptyBatch
	}

	seenPlayers := make(map[string]struct{}, len(sessions))
	seenSessions := make(map[string]struct{}, len(sessions))
	newPlayers := make(map[string]struct{})
	for _, seed := range sessions {
		if !validPresenceID(seed.PlayerID) {
			x.stats.OpenRejects++
			return BatchOnline{}, ErrInvalidPlayer
		}
		if !validPresenceID(seed.SessionID) {
			x.stats.OpenRejects++
			return BatchOnline{}, ErrInvalidSession
		}
		if _, ok := seenPlayers[seed.PlayerID]; ok {
			x.stats.OpenRejects++
			return BatchOnline{}, ErrDuplicateInBatch
		}
		if _, ok := seenSessions[seed.SessionID]; ok {
			x.stats.OpenRejects++
			return BatchOnline{}, ErrDuplicateInBatch
		}
		seenPlayers[seed.PlayerID] = struct{}{}
		seenSessions[seed.SessionID] = struct{}{}
		if player := x.players[seed.PlayerID]; player != nil {
			if player.online {
				x.stats.OpenRejects++
				return BatchOnline{}, ErrAlreadyOnline
			}
		} else {
			newPlayers[seed.PlayerID] = struct{}{}
		}
		if _, ok := x.sessions[seed.SessionID]; ok {
			x.stats.OpenRejects++
			return BatchOnline{}, ErrSessionExists
		}
	}
	if len(x.players)+len(newPlayers) > x.cfg.MaxPlayers {
		x.stats.OpenRejects++
		return BatchOnline{}, ErrCapacity
	}

	for _, seed := range sessions {
		if _, err := x.openSessionLocked(seed.PlayerID, seed.SessionID); err != nil {
			// Validation above makes this unreachable; keep the failure atomic
			// if an invariant was violated by a concurrent caller.
			x.stats.OpenRejects++
			return BatchOnline{}, err
		}
	}
	return BatchOnline{Online: len(sessions), Generation: x.generation}, nil
}

// CloseSession closes one active session and marks its player offline. An
// unknown player is rejected with ErrPlayerUnknown, an unknown session with
// ErrSessionUnknown and a session that is no longer current with ErrSessionStale.
func (x *FriendPresenceIndex) CloseSession(playerID, sessionID string) (OfflineResult, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !validPresenceID(playerID) {
		return OfflineResult{}, ErrInvalidPlayer
	}
	if !validPresenceID(sessionID) {
		return OfflineResult{}, ErrInvalidSession
	}
	player := x.players[playerID]
	if player == nil {
		return OfflineResult{}, ErrPlayerUnknown
	}
	session := x.sessions[sessionID]
	if session == nil {
		return OfflineResult{}, ErrSessionUnknown
	}
	if !session.active || session.playerID != playerID || !player.online || player.sessionID != sessionID {
		return OfflineResult{}, ErrSessionStale
	}
	session.active = false
	x.unlinkSessionLocked(session)
	player.online = false
	player.sessionID = ""
	player.since = 0
	x.stats.Offlines++
	x.stats.Online--
	x.stats.Sessions--
	return OfflineResult{
		PlayerID:      playerID,
		SessionID:     sessionID,
		OnlineFriends: x.countOnlineFriendsLocked(player),
		Clock:         x.clock,
		Generation:    x.generation,
	}, nil
}

// Heartbeat extends the active session of one player to clock plus SessionTTL.
// An unknown player is rejected with ErrPlayerUnknown and an offline player with
// ErrOffline.
func (x *FriendPresenceIndex) Heartbeat(playerID string) (OnlineResult, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !validPresenceID(playerID) {
		return OnlineResult{}, ErrInvalidPlayer
	}
	player := x.players[playerID]
	if player == nil {
		return OnlineResult{}, ErrPlayerUnknown
	}
	if !player.online {
		return OnlineResult{}, ErrOffline
	}
	session := x.sessions[player.sessionID]
	if session == nil || !session.active || session.playerID != playerID {
		return OnlineResult{}, ErrInconsistent
	}
	newExpiry := saturatingAdd(x.clock, uint64(x.cfg.SessionTTL))
	if session.expiresAt != newExpiry {
		x.unlinkSessionLocked(session)
		session.expiresAt = newExpiry
		x.linkSessionLocked(session)
	}
	x.stats.Heartbeats++
	return OnlineResult{
		PlayerID:      playerID,
		SessionID:     session.sessionID,
		OnlineFriends: x.countOnlineFriendsLocked(player),
		ExpiresAt:     session.expiresAt,
		Order:         session.sequence,
		Generation:    x.generation,
	}, nil
}

// AddFriend makes two players friends in both directions. A player can not
// befriend itself (ErrSelfFriend); a repeated friendship in either direction is
// rejected with ErrFriendExists; a player already at MaxFriends with
// ErrFriendLimit. Every rejected attempt increments FriendRejects. Missing
// players are created on demand, subject to MaxPlayers.
func (x *FriendPresenceIndex) AddFriend(playerID, friendID string) (FriendshipStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !validPresenceID(playerID) {
		x.stats.FriendRejects++
		return FriendshipStamp{}, ErrInvalidPlayer
	}
	if !validPresenceID(friendID) {
		x.stats.FriendRejects++
		return FriendshipStamp{}, ErrInvalidFriend
	}
	if playerID == friendID {
		x.stats.FriendRejects++
		return FriendshipStamp{}, ErrSelfFriend
	}
	player := x.players[playerID]
	friend := x.players[friendID]
	if player != nil && friend != nil && x.areFriendsLocked(player, friend) {
		x.stats.FriendRejects++
		return FriendshipStamp{}, ErrFriendExists
	}
	newPlayers := 0
	if player == nil {
		newPlayers++
	}
	if friend == nil {
		newPlayers++
	}
	if len(x.players)+newPlayers > x.cfg.MaxPlayers {
		x.stats.FriendRejects++
		return FriendshipStamp{}, ErrCapacity
	}
	if (player != nil && len(player.friends) >= x.cfg.MaxFriends) ||
		(friend != nil && len(friend.friends) >= x.cfg.MaxFriends) {
		x.stats.FriendRejects++
		return FriendshipStamp{}, ErrFriendLimit
	}
	if player == nil {
		player = x.createPlayerLocked(playerID)
	}
	if friend == nil {
		friend = x.createPlayerLocked(friendID)
	}
	x.friendSequence++
	x.addFriendLocked(player, friend, x.friendSequence)
	x.stats.FriendAdds++
	x.stats.Friends++
	return FriendshipStamp{
		PlayerID: playerID,
		FriendID: friendID,
		Friends:  len(player.friends),
		Sequence: x.friendSequence,
	}, nil
}

// AddFriendBatch validates every pair and applies the whole batch only when all
// pairs are well formed, distinct inside the batch, not already friendships and
// fit every affected friend budget. Otherwise nothing is added and the
// corresponding error is returned. An empty batch is rejected with ErrEmptyBatch.
func (x *FriendPresenceIndex) AddFriendBatch(pairs []FriendSeed) (BatchFriend, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if len(pairs) == 0 {
		x.stats.FriendRejects++
		return BatchFriend{}, ErrEmptyBatch
	}

	seenPairs := make(map[[2]string]struct{}, len(pairs))
	degreeDelta := make(map[string]int)
	newPlayers := make(map[string]struct{})
	for _, pair := range pairs {
		if !validPresenceID(pair.PlayerID) {
			x.stats.FriendRejects++
			return BatchFriend{}, ErrInvalidPlayer
		}
		if !validPresenceID(pair.FriendID) {
			x.stats.FriendRejects++
			return BatchFriend{}, ErrInvalidFriend
		}
		if pair.PlayerID == pair.FriendID {
			x.stats.FriendRejects++
			return BatchFriend{}, ErrSelfFriend
		}
		key := friendPairKey(pair.PlayerID, pair.FriendID)
		if _, ok := seenPairs[key]; ok {
			x.stats.FriendRejects++
			return BatchFriend{}, ErrDuplicateInBatch
		}
		seenPairs[key] = struct{}{}

		player := x.players[pair.PlayerID]
		friend := x.players[pair.FriendID]
		if player != nil && friend != nil && x.areFriendsLocked(player, friend) {
			x.stats.FriendRejects++
			return BatchFriend{}, ErrFriendExists
		}
		if player == nil {
			newPlayers[pair.PlayerID] = struct{}{}
		}
		if friend == nil {
			newPlayers[pair.FriendID] = struct{}{}
		}
		degreeDelta[pair.PlayerID]++
		degreeDelta[pair.FriendID]++
	}
	if len(x.players)+len(newPlayers) > x.cfg.MaxPlayers {
		x.stats.FriendRejects++
		return BatchFriend{}, ErrCapacity
	}
	for playerID, delta := range degreeDelta {
		if player := x.players[playerID]; player != nil && len(player.friends)+delta > x.cfg.MaxFriends {
			x.stats.FriendRejects++
			return BatchFriend{}, ErrFriendLimit
		}
		if delta > x.cfg.MaxFriends {
			x.stats.FriendRejects++
			return BatchFriend{}, ErrFriendLimit
		}
	}

	for _, pair := range pairs {
		player := x.players[pair.PlayerID]
		if player == nil {
			player = x.createPlayerLocked(pair.PlayerID)
		}
		friend := x.players[pair.FriendID]
		if friend == nil {
			friend = x.createPlayerLocked(pair.FriendID)
		}
		x.friendSequence++
		x.addFriendLocked(player, friend, x.friendSequence)
	}
	x.stats.FriendAdds += uint64(len(pairs))
	x.stats.Friends += len(pairs)
	return BatchFriend{Added: len(pairs)}, nil
}

// RemoveFriend removes one friendship in both directions. An unknown player is
// rejected with ErrPlayerUnknown and a missing friendship with ErrFriendUnknown.
func (x *FriendPresenceIndex) RemoveFriend(playerID, friendID string) (FriendshipStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !validPresenceID(playerID) {
		return FriendshipStamp{}, ErrInvalidPlayer
	}
	if !validPresenceID(friendID) {
		return FriendshipStamp{}, ErrInvalidFriend
	}
	if playerID == friendID {
		return FriendshipStamp{}, ErrSelfFriend
	}
	player := x.players[playerID]
	if player == nil {
		return FriendshipStamp{}, ErrPlayerUnknown
	}
	friend := x.players[friendID]
	if friend == nil {
		return FriendshipStamp{}, ErrPlayerUnknown
	}
	sequence, ok := player.friends[friendID]
	if !ok {
		return FriendshipStamp{}, ErrFriendUnknown
	}
	if _, ok := friend.friends[playerID]; !ok {
		return FriendshipStamp{}, ErrFriendUnknown
	}
	x.removeFriendLocked(player, friend)
	x.stats.FriendRemoves++
	x.stats.Friends--
	return FriendshipStamp{
		PlayerID: playerID,
		FriendID: friendID,
		Friends:  len(player.friends),
		Sequence: sequence,
	}, nil
}

// AreFriends reports whether two tracked players are friends. An unknown player
// is rejected with ErrPlayerUnknown.
func (x *FriendPresenceIndex) AreFriends(playerID, friendID string) (bool, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !validPresenceID(playerID) {
		return false, ErrInvalidPlayer
	}
	if !validPresenceID(friendID) {
		return false, ErrInvalidFriend
	}
	player := x.players[playerID]
	if player == nil {
		return false, ErrPlayerUnknown
	}
	friend := x.players[friendID]
	if friend == nil {
		return false, ErrPlayerUnknown
	}
	return x.areFriendsLocked(player, friend), nil
}

// Status returns the visible state of one tracked player. An unknown player is
// rejected with ErrPlayerUnknown.
func (x *FriendPresenceIndex) Status(playerID string) (PlayerStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	player := x.players[playerID]
	if player == nil {
		return PlayerStamp{}, ErrPlayerUnknown
	}
	stamp := PlayerStamp{
		PlayerID:  playerID,
		Online:    player.online,
		SessionID: player.sessionID,
		Since:     player.since,
		Friends:   len(player.friends),
		Sessions:  player.sessionOpens,
	}
	if player.online {
		stamp.OnlineFriends = x.countOnlineFriendsLocked(player)
		if session := x.sessions[player.sessionID]; session != nil {
			stamp.ExpiresAt = session.expiresAt
		}
	}
	return stamp, nil
}

// SessionOf returns the active session of one player. An unknown player is
// rejected with ErrPlayerUnknown and an offline player with ErrOffline.
func (x *FriendPresenceIndex) SessionOf(playerID string) (SessionStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	player := x.players[playerID]
	if player == nil {
		return SessionStamp{}, ErrPlayerUnknown
	}
	if !player.online {
		return SessionStamp{}, ErrOffline
	}
	session := x.sessions[player.sessionID]
	if session == nil || !session.active || session.playerID != playerID {
		return SessionStamp{}, ErrInconsistent
	}
	return SessionStamp{
		SessionID: session.sessionID,
		PlayerID:  session.playerID,
		OpenedAt:  session.openedAt,
		ExpiresAt: session.expiresAt,
		Sequence:  session.sequence,
		Active:    session.active,
	}, nil
}

// FriendsOf lists the friends of one player in friendship order, oldest first.
// An unknown player is rejected with ErrPlayerUnknown; a non-positive limit
// returns an empty list.
func (x *FriendPresenceIndex) FriendsOf(playerID string, limit int) ([]FriendPresence, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	player := x.players[playerID]
	if player == nil {
		return nil, ErrPlayerUnknown
	}
	result := make([]FriendPresence, 0)
	if limit <= 0 {
		return result, nil
	}
	for _, friendID := range player.friendOrder {
		if len(result) >= limit {
			break
		}
		if _, ok := player.friends[friendID]; !ok {
			continue
		}
		friend := x.players[friendID]
		if friend == nil {
			continue
		}
		result = append(result, FriendPresence{
			PlayerID:  friendID,
			Online:    friend.online,
			SessionID: friend.sessionID,
			Since:     friend.since,
		})
	}
	return result, nil
}

// OnlineFriends lists the online friends of one player in friendship order.
// An unknown player is rejected with ErrPlayerUnknown; a non-positive limit
// returns an empty list.
func (x *FriendPresenceIndex) OnlineFriends(playerID string, limit int) ([]FriendPresence, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	player := x.players[playerID]
	if player == nil {
		return nil, ErrPlayerUnknown
	}
	result := make([]FriendPresence, 0)
	if limit <= 0 {
		return result, nil
	}
	for _, friendID := range player.friendOrder {
		if len(result) >= limit {
			break
		}
		if _, ok := player.friends[friendID]; !ok {
			continue
		}
		friend := x.players[friendID]
		if friend == nil || !friend.online {
			continue
		}
		result = append(result, FriendPresence{
			PlayerID:  friendID,
			Online:    true,
			SessionID: friend.sessionID,
			Since:     friend.since,
		})
	}
	return result, nil
}

// CountOnlineFriends returns how many friends of one player are online. An
// unknown player is rejected with ErrPlayerUnknown.
func (x *FriendPresenceIndex) CountOnlineFriends(playerID string) (int, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	player := x.players[playerID]
	if player == nil {
		return 0, ErrPlayerUnknown
	}
	return x.countOnlineFriendsLocked(player), nil
}

// UpcomingExpiries lists active sessions in expiry order, ties by session
// sequence. A non-positive limit returns an empty list.
func (x *FriendPresenceIndex) UpcomingExpiries(limit int) ([]SessionDue, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	result := make([]SessionDue, 0)
	if limit <= 0 {
		return result, nil
	}
	active := make([]*sessionRecord, 0, x.stats.Sessions)
	for _, bucket := range x.expiryBuckets {
		for session := bucket.head; session != nil; session = session.next {
			if session.active {
				active = append(active, session)
			}
		}
	}
	sort.Slice(active, func(i, j int) bool {
		if active[i].expiresAt != active[j].expiresAt {
			return active[i].expiresAt < active[j].expiresAt
		}
		return active[i].sequence < active[j].sequence
	})
	if len(active) > limit {
		active = active[:limit]
	}
	for _, session := range active {
		result = append(result, SessionDue{
			SessionID: session.sessionID,
			PlayerID:  session.playerID,
			ExpiresAt: session.expiresAt,
			Sequence:  session.sequence,
		})
	}
	return result, nil
}

// NextExpiry returns the active session whose expiry tick comes first, with ties
// broken by session sequence. When no session is active the call is rejected
// with ErrNoExpiry.
func (x *FriendPresenceIndex) NextExpiry() (SessionDue, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	var next *sessionRecord
	for _, bucket := range x.expiryBuckets {
		for session := bucket.head; session != nil; session = session.next {
			if !session.active {
				continue
			}
			if next == nil || session.expiresAt < next.expiresAt ||
				(session.expiresAt == next.expiresAt && session.sequence < next.sequence) {
				next = session
			}
		}
	}
	if next == nil {
		return SessionDue{}, ErrNoExpiry
	}
	return SessionDue{
		SessionID: next.sessionID,
		PlayerID:  next.playerID,
		ExpiresAt: next.expiresAt,
		Sequence:  next.sequence,
	}, nil
}

// Advance moves the clock forward to now, which must not be below the current
// clock; a lower value is rejected with ErrClockRegression. Only expiry buckets
// at or behind the cursor are visited and every active session whose expiry tick
// is at or before now becomes expired exactly once, clearing the online state of
// its player when it is still the current session.
func (x *FriendPresenceIndex) Advance(now uint64) (AdvanceResult, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if now < x.clock {
		return AdvanceResult{}, ErrClockRegression
	}
	x.clock = now
	x.stats.Clock = now
	targetBucket := x.bucketID(now)
	if targetBucket > x.expiryCursor {
		x.expiryCursor = targetBucket
	}

	bucketIDs := make([]uint64, 0, len(x.expiryBuckets))
	for bucketID := range x.expiryBuckets {
		if bucketID <= targetBucket {
			bucketIDs = append(bucketIDs, bucketID)
		}
	}
	sort.Slice(bucketIDs, func(i, j int) bool { return bucketIDs[i] < bucketIDs[j] })

	expired := 0
	visited := 0
	for _, bucketID := range bucketIDs {
		bucket := x.expiryBuckets[bucketID]
		if bucket == nil || bucket.head == nil {
			delete(x.expiryBuckets, bucketID)
			continue
		}
		visited++
		for session := bucket.head; session != nil; {
			next := session.next
			if !session.active {
				x.unlinkSessionLocked(session)
			} else if session.expiresAt <= now {
				session.active = false
				x.unlinkSessionLocked(session)
				player := x.players[session.playerID]
				if player != nil && player.online && player.sessionID == session.sessionID {
					player.online = false
					player.sessionID = ""
					player.since = 0
					x.stats.Online--
				}
				x.stats.Expired++
				x.stats.Sessions--
				expired++
			}
			session = next
		}
		if bucket.head == nil {
			delete(x.expiryBuckets, bucketID)
		}
	}
	x.pruneEmptyBucketsLocked()
	return AdvanceResult{Clock: now, Expired: expired, Buckets: visited}, nil
}

// Retire removes one tracked player, its active session and every friendship
// edge from the ledger, the session index and both friend lists, and keeps its
// shell for a later compaction. An unknown player is rejected with
// ErrPlayerUnknown.
func (x *FriendPresenceIndex) Retire(playerID string) (PlayerStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !validPresenceID(playerID) {
		return PlayerStamp{}, ErrInvalidPlayer
	}
	player := x.players[playerID]
	if player == nil {
		return PlayerStamp{}, ErrPlayerUnknown
	}
	stamp := PlayerStamp{
		PlayerID:  playerID,
		Online:    player.online,
		SessionID: player.sessionID,
		Since:     player.since,
		Friends:   len(player.friends),
		Sessions:  player.sessionOpens,
	}
	if player.online {
		stamp.OnlineFriends = x.countOnlineFriendsLocked(player)
		if session := x.sessions[player.sessionID]; session != nil {
			stamp.ExpiresAt = session.expiresAt
			if session.active {
				session.active = false
				x.unlinkSessionLocked(session)
				x.stats.Sessions--
			}
		}
		x.stats.Online--
	}
	for friendID := range player.friends {
		friend := x.players[friendID]
		if friend != nil {
			delete(friend.friends, playerID)
			x.removeFriendOrderEntry(friend, playerID)
		}
		x.stats.Friends--
	}
	player.friends = nil
	player.friendOrder = nil
	player.online = false
	player.sessionID = ""
	player.since = 0
	player.retired = true
	delete(x.players, playerID)
	x.retired = append(x.retired, player)
	x.stats.Players--
	x.stats.Retired++
	return stamp, nil
}

// RotateIndex advances the index generation and returns the new marker. Expiry
// ticks, friendship order and online states are unchanged; the rotation only
// changes which generation subsequent answers are attributed to.
func (x *FriendPresenceIndex) RotateIndex() (IndexStamp, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.generation++
	x.stats.Generation = x.generation
	return IndexStamp{
		Generation: x.generation,
		Clock:      x.clock,
		Players:    len(x.players),
		Online:     x.stats.Online,
		Sessions:   x.stats.Sessions,
	}, nil
}

// Compact frees up to CompactBatch retired player shells, oldest first, and
// drops empty expiry buckets. The completed call reports the freed shells, the
// shells left for a later call, the live player count and the active session
// count.
func (x *FriendPresenceIndex) Compact() (CompactResult, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	freed := x.cfg.CompactBatch
	if freed > len(x.retired) {
		freed = len(x.retired)
	}
	for i := 0; i < freed; i++ {
		x.retired[i] = nil
	}
	if freed > 0 {
		oldLen := len(x.retired)
		copy(x.retired, x.retired[freed:])
		for i := oldLen - freed; i < oldLen; i++ {
			x.retired[i] = nil
		}
		x.retired = x.retired[:oldLen-freed]
	}
	x.stats.Compactions++
	x.pruneEmptyBucketsLocked()
	return CompactResult{
		Freed:     freed,
		Remaining: len(x.retired),
		Players:   len(x.players),
		Sessions:  x.stats.Sessions,
	}, nil
}

// Capacity returns the effective tracked-player ceiling.
func (x *FriendPresenceIndex) Capacity() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.cfg.MaxPlayers
}

// PlayerCount returns the number of live tracked players.
func (x *FriendPresenceIndex) PlayerCount() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return len(x.players)
}

// OnlineCount returns the number of players currently online.
func (x *FriendPresenceIndex) OnlineCount() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.stats.Online
}

// SessionCount returns the number of active sessions.
func (x *FriendPresenceIndex) SessionCount() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.stats.Sessions
}

// Stats returns the counters and current gauges of the index.
func (x *FriendPresenceIndex) Stats() Stats {
	x.mu.Lock()
	defer x.mu.Unlock()
	stats := x.stats
	stats.Clock = x.clock
	stats.Generation = x.generation
	return stats
}

// Verify checks that the online state ledger, the session index, the friendship
// index and the counters agree with each other. Any disagreement is reported as
// ErrInconsistent.
func (x *FriendPresenceIndex) Verify() error {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.verifyLocked()
}

func (x *FriendPresenceIndex) verifyLocked() error {
	if x.stats.Players != len(x.players) ||
		x.stats.Clock != x.clock || x.stats.Generation != x.generation {
		return ErrInconsistent
	}

	onlinePlayers := 0
	friendEdges := 0
	maxPlayerSequence := uint64(0)
	for playerID, player := range x.players {
		if playerID != player.playerID || player.retired || player.sequence == 0 {
			return ErrInconsistent
		}
		if player.sequence > maxPlayerSequence {
			maxPlayerSequence = player.sequence
		}
		if player.online {
			onlinePlayers++
			session := x.sessions[player.sessionID]
			if session == nil || !session.active || session.playerID != playerID ||
				session.openedAt != player.since || player.sessionOpens == 0 {
				return ErrInconsistent
			}
		} else if player.sessionID != "" || player.since != 0 {
			return ErrInconsistent
		}
		if len(player.friends) != len(player.friendOrder) {
			return ErrInconsistent
		}
		seen := make(map[string]struct{}, len(player.friendOrder))
		for _, friendID := range player.friendOrder {
			if _, ok := seen[friendID]; ok || friendID == playerID {
				return ErrInconsistent
			}
			seen[friendID] = struct{}{}
			sequence, ok := player.friends[friendID]
			if !ok || sequence == 0 {
				return ErrInconsistent
			}
			friend := x.players[friendID]
			if friend == nil || friend.retired {
				return ErrInconsistent
			}
			reverse, ok := friend.friends[playerID]
			if !ok || reverse != sequence {
				return ErrInconsistent
			}
			if playerID < friendID {
				friendEdges++
			}
		}
	}
	if x.stats.Online != onlinePlayers || x.stats.Friends != friendEdges {
		return ErrInconsistent
	}

	activeSessions := 0
	maxSessionSequence := uint64(0)
	for sessionID, session := range x.sessions {
		if sessionID != session.sessionID || session.sequence == 0 ||
			session.expiresAt < session.openedAt || session.openedAt > x.clock {
			return ErrInconsistent
		}
		if session.sequence > maxSessionSequence {
			maxSessionSequence = session.sequence
		}
		player := x.players[session.playerID]
		if session.active {
			activeSessions++
			if session.expiresAt <= x.clock || player == nil || !player.online ||
				player.sessionID != sessionID {
				return ErrInconsistent
			}
		} else if player != nil && player.online && player.sessionID == sessionID {
			return ErrInconsistent
		}
	}
	if x.stats.Sessions != activeSessions || x.stats.Online != activeSessions ||
		x.stats.Opened != uint64(len(x.sessions)) {
		return ErrInconsistent
	}

	bucketed := make(map[*sessionRecord]struct{}, activeSessions)
	for bucketID, bucket := range x.expiryBuckets {
		if bucket == nil || bucket.head == nil {
			return ErrInconsistent
		}
		var previous *sessionRecord
		for session := bucket.head; session != nil; session = session.next {
			if session.prev != previous || !session.active || !session.linked || session.bucketID != bucketID ||
				x.bucketID(session.expiresAt) != bucketID {
				return ErrInconsistent
			}
			if _, ok := bucketed[session]; ok {
				return ErrInconsistent
			}
			bucketed[session] = struct{}{}
			previous = session
		}
		if bucket.tail != previous {
			return ErrInconsistent
		}
	}
	if len(bucketed) != activeSessions {
		return ErrInconsistent
	}

	if x.stats.Retired < uint64(len(x.retired)) {
		return ErrInconsistent
	}
	for _, shell := range x.retired {
		if shell == nil || !shell.retired || shell.online || shell.sessionID != "" ||
			shell.since != 0 || shell.sequence == 0 || len(shell.friends) != 0 {
			return ErrInconsistent
		}
		if shell.sequence > maxPlayerSequence {
			maxPlayerSequence = shell.sequence
		}
	}
	if x.playerSequence < maxPlayerSequence || x.sessionSequence < maxSessionSequence {
		return ErrInconsistent
	}
	var maxFriendSequence uint64
	for _, player := range x.players {
		for _, sequence := range player.friends {
			if sequence > maxFriendSequence {
				maxFriendSequence = sequence
			}
		}
	}
	if x.friendSequence < maxFriendSequence {
		return ErrInconsistent
	}
	return nil
}

// Snapshot returns one opaque, self-contained image of the index: the effective
// configuration, the clock, the generation, the player, session and friendship
// sequences, every live and retired player, every session, the expiry buckets and
// the counters. An index restored from the image answers every check and
// continues every session exactly like the source index.
func (x *FriendPresenceIndex) Snapshot() ([]byte, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if err := x.verifyLocked(); err != nil {
		return nil, err
	}

	image := presenceSnapshotImage{
		Version:         presenceSnapshotVersion,
		Config:          x.cfg,
		Clock:           x.clock,
		Generation:      x.generation,
		PlayerSequence:  x.playerSequence,
		SessionSequence: x.sessionSequence,
		FriendSequence:  x.friendSequence,
		ExpiryCursor:    x.expiryCursor,
		Stats:           x.stats,
	}
	image.Stats.Clock = x.clock
	image.Stats.Generation = x.generation

	image.Players = make([]snapshotPlayerImage, 0, len(x.players))
	for _, player := range x.players {
		image.Players = append(image.Players, snapshotPlayerLocked(player))
	}
	sort.Slice(image.Players, func(i, j int) bool {
		return image.Players[i].Sequence < image.Players[j].Sequence
	})
	image.Retired = make([]snapshotPlayerImage, 0, len(x.retired))
	for _, shell := range x.retired {
		image.Retired = append(image.Retired, snapshotPlayerLocked(shell))
	}
	image.Sessions = make([]snapshotSessionImage, 0, len(x.sessions))
	for _, session := range x.sessions {
		image.Sessions = append(image.Sessions, snapshotSessionImage{
			SessionID: session.sessionID,
			PlayerID:  session.playerID,
			OpenedAt:  session.openedAt,
			ExpiresAt: session.expiresAt,
			Sequence:  session.sequence,
			Active:    session.active,
		})
	}
	sort.Slice(image.Sessions, func(i, j int) bool {
		return image.Sessions[i].Sequence < image.Sessions[j].Sequence
	})

	var payload bytes.Buffer
	if err := gob.NewEncoder(&payload).Encode(image); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload.Bytes())
	result := make([]byte, 0, len(presenceSnapshotMagic)+len(sum)+payload.Len())
	result = append(result, presenceSnapshotMagic[:]...)
	result = append(result, sum[:]...)
	result = append(result, payload.Bytes()...)
	return result, nil
}

// Restore validates a snapshot in full and only then replaces the index state.
// A nil, truncated, corrupted or internally inconsistent image is rejected with
// ErrBadSnapshot and leaves the index unchanged.
func (x *FriendPresenceIndex) Restore(data []byte) error {
	headerSize := len(presenceSnapshotMagic) + sha256.Size
	if len(data) < headerSize || !bytes.Equal(data[:len(presenceSnapshotMagic)], presenceSnapshotMagic[:]) {
		return ErrBadSnapshot
	}
	wantSum := data[len(presenceSnapshotMagic):headerSize]
	payload := data[headerSize:]
	gotSum := sha256.Sum256(payload)
	if !bytes.Equal(wantSum, gotSum[:]) {
		return ErrBadSnapshot
	}
	reader := bytes.NewReader(payload)
	var image presenceSnapshotImage
	if err := gob.NewDecoder(reader).Decode(&image); err != nil || reader.Len() != 0 {
		return ErrBadSnapshot
	}
	if image.Version != presenceSnapshotVersion || validatePresenceConfig(image.Config) != nil {
		return ErrBadSnapshot
	}

	restored := &FriendPresenceIndex{
		cfg:             image.Config,
		clock:           image.Clock,
		generation:      image.Generation,
		playerSequence:  image.PlayerSequence,
		sessionSequence: image.SessionSequence,
		friendSequence:  image.FriendSequence,
		expiryCursor:    image.ExpiryCursor,
		players:         make(map[string]*playerRecord, len(image.Players)),
		sessions:        make(map[string]*sessionRecord, len(image.Sessions)),
		expiryBuckets:   make(map[uint64]*expiryBucket),
		retired:         make([]*playerRecord, 0, len(image.Retired)),
		stats:           image.Stats,
	}
	if restored.generation == 0 {
		return ErrBadSnapshot
	}
	if restored.expiryCursor > restored.bucketID(restored.clock) {
		return ErrBadSnapshot
	}

	seenPlayerSequences := make(map[uint64]struct{}, len(image.Players)+len(image.Retired))
	for _, playerImage := range image.Players {
		if playerImage.Retired || !validPresenceID(playerImage.PlayerID) || playerImage.Sequence == 0 ||
			(playerImage.Online && !validPresenceID(playerImage.SessionID)) ||
			(!playerImage.Online && playerImage.SessionID != "") {
			return ErrBadSnapshot
		}
		if _, ok := restored.players[playerImage.PlayerID]; ok {
			return ErrBadSnapshot
		}
		if _, ok := seenPlayerSequences[playerImage.Sequence]; ok {
			return ErrBadSnapshot
		}
		seenPlayerSequences[playerImage.Sequence] = struct{}{}
		restored.players[playerImage.PlayerID] = &playerRecord{
			playerID:     playerImage.PlayerID,
			sequence:     playerImage.Sequence,
			online:       playerImage.Online,
			sessionID:    playerImage.SessionID,
			since:        playerImage.Since,
			sessionOpens: playerImage.SessionOpens,
		}
	}
	for _, retiredImage := range image.Retired {
		if !retiredImage.Retired || !validPresenceID(retiredImage.PlayerID) || retiredImage.Sequence == 0 ||
			retiredImage.Online || retiredImage.SessionID != "" || retiredImage.Since != 0 ||
			len(retiredImage.Friends) != 0 {
			return ErrBadSnapshot
		}
		if _, ok := seenPlayerSequences[retiredImage.Sequence]; ok {
			return ErrBadSnapshot
		}
		seenPlayerSequences[retiredImage.Sequence] = struct{}{}
		restored.retired = append(restored.retired, &playerRecord{
			playerID:     retiredImage.PlayerID,
			sequence:     retiredImage.Sequence,
			sessionOpens: retiredImage.SessionOpens,
			retired:      true,
		})
	}

	for _, playerImage := range image.Players {
		player := restored.players[playerImage.PlayerID]
		if len(playerImage.Friends) > restored.cfg.MaxFriends {
			return ErrBadSnapshot
		}
		if len(playerImage.Friends) > 0 {
			player.friends = make(map[string]uint64, len(playerImage.Friends))
			player.friendOrder = make([]string, 0, len(playerImage.Friends))
		}
		for _, friendImage := range playerImage.Friends {
			if !validPresenceID(friendImage.FriendID) || friendImage.FriendID == playerImage.PlayerID ||
				friendImage.Sequence == 0 || friendImage.Sequence > image.FriendSequence {
				return ErrBadSnapshot
			}
			if _, ok := player.friends[friendImage.FriendID]; ok {
				return ErrBadSnapshot
			}
			if restored.players[friendImage.FriendID] == nil {
				return ErrBadSnapshot
			}
			player.friends[friendImage.FriendID] = friendImage.Sequence
			player.friendOrder = append(player.friendOrder, friendImage.FriendID)
		}
	}

	seenSessionSequences := make(map[uint64]struct{}, len(image.Sessions))
	activePlayers := make(map[string]struct{})
	for _, sessionImage := range image.Sessions {
		if !validPresenceID(sessionImage.SessionID) || !validPresenceID(sessionImage.PlayerID) ||
			sessionImage.Sequence == 0 || sessionImage.Sequence > image.SessionSequence ||
			sessionImage.OpenedAt > image.Clock || sessionImage.ExpiresAt < sessionImage.OpenedAt {
			return ErrBadSnapshot
		}
		if _, ok := restored.sessions[sessionImage.SessionID]; ok {
			return ErrBadSnapshot
		}
		if _, ok := seenSessionSequences[sessionImage.Sequence]; ok {
			return ErrBadSnapshot
		}
		seenSessionSequences[sessionImage.Sequence] = struct{}{}
		session := &sessionRecord{
			sessionID: sessionImage.SessionID,
			playerID:  sessionImage.PlayerID,
			openedAt:  sessionImage.OpenedAt,
			expiresAt: sessionImage.ExpiresAt,
			sequence:  sessionImage.Sequence,
			active:    sessionImage.Active,
		}
		restored.sessions[sessionImage.SessionID] = session
		if session.active {
			if session.expiresAt <= restored.clock {
				return ErrBadSnapshot
			}
			player := restored.players[session.playerID]
			if player == nil || !player.online || player.sessionID != session.sessionID {
				return ErrBadSnapshot
			}
			if _, ok := activePlayers[session.playerID]; ok {
				return ErrBadSnapshot
			}
			activePlayers[session.playerID] = struct{}{}
			restored.linkSessionLocked(session)
		}
	}
	if restored.playerSequence < maxSnapshotPlayerSequence(seenPlayerSequences) ||
		restored.sessionSequence < maxSnapshotSessionSequence(seenSessionSequences) {
		return ErrBadSnapshot
	}
	if err := restored.Verify(); err != nil {
		return ErrBadSnapshot
	}
	restored.stats.Restores++
	restored.stats.Clock = restored.clock
	restored.stats.Generation = restored.generation

	x.mu.Lock()
	defer x.mu.Unlock()
	x.cfg = restored.cfg
	x.clock = restored.clock
	x.generation = restored.generation
	x.playerSequence = restored.playerSequence
	x.sessionSequence = restored.sessionSequence
	x.friendSequence = restored.friendSequence
	x.players = restored.players
	x.sessions = restored.sessions
	x.expiryBuckets = restored.expiryBuckets
	x.expiryCursor = restored.expiryCursor
	x.retired = restored.retired
	x.stats = restored.stats
	return nil
}

func validPresenceID(id string) bool {
	if len(id) == 0 || len(id) > MaxIDLength {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

func saturatingAdd(a, b uint64) uint64 {
	if b > ^uint64(0)-a {
		return ^uint64(0)
	}
	return a + b
}

func friendPairKey(a, b string) [2]string {
	if a < b {
		return [2]string{a, b}
	}
	return [2]string{b, a}
}

func (x *FriendPresenceIndex) bucketID(tick uint64) uint64 {
	return tick / uint64(x.cfg.BucketSpan)
}

func (x *FriendPresenceIndex) createPlayerLocked(playerID string) *playerRecord {
	x.playerSequence++
	player := &playerRecord{playerID: playerID, sequence: x.playerSequence}
	x.players[playerID] = player
	x.stats.Players++
	return player
}

func (x *FriendPresenceIndex) openSessionLocked(playerID, sessionID string) (OnlineResult, error) {
	player := x.players[playerID]
	if player != nil && player.online {
		return OnlineResult{}, ErrAlreadyOnline
	}
	if _, ok := x.sessions[sessionID]; ok {
		return OnlineResult{}, ErrSessionExists
	}
	if player == nil {
		if len(x.players) >= x.cfg.MaxPlayers {
			return OnlineResult{}, ErrCapacity
		}
		player = x.createPlayerLocked(playerID)
	}
	x.sessionSequence++
	session := &sessionRecord{
		sessionID: sessionID,
		playerID:  playerID,
		openedAt:  x.clock,
		expiresAt: saturatingAdd(x.clock, uint64(x.cfg.SessionTTL)),
		sequence:  x.sessionSequence,
		active:    true,
	}
	x.sessions[sessionID] = session
	player.online = true
	player.sessionID = sessionID
	player.since = x.clock
	player.sessionOpens++
	x.linkSessionLocked(session)
	x.stats.Opened++
	x.stats.Online++
	x.stats.Sessions++
	return OnlineResult{
		PlayerID:      playerID,
		SessionID:     sessionID,
		OnlineFriends: x.countOnlineFriendsLocked(player),
		ExpiresAt:     session.expiresAt,
		Order:         session.sequence,
		Generation:    x.generation,
	}, nil
}

func (x *FriendPresenceIndex) linkSessionLocked(session *sessionRecord) {
	bucketID := x.bucketID(session.expiresAt)
	bucket := x.expiryBuckets[bucketID]
	if bucket == nil {
		bucket = &expiryBucket{}
		x.expiryBuckets[bucketID] = bucket
	}
	session.bucketID = bucketID
	session.linked = true
	session.prev = bucket.tail
	session.next = nil
	if bucket.tail == nil {
		bucket.head = session
	} else {
		bucket.tail.next = session
	}
	bucket.tail = session
}

func (x *FriendPresenceIndex) unlinkSessionLocked(session *sessionRecord) {
	if session == nil || !session.linked {
		return
	}
	bucket := x.expiryBuckets[session.bucketID]
	if bucket != nil {
		if session.prev == nil {
			bucket.head = session.next
		} else {
			session.prev.next = session.next
		}
		if session.next == nil {
			bucket.tail = session.prev
		} else {
			session.next.prev = session.prev
		}
		if bucket.head == nil {
			delete(x.expiryBuckets, session.bucketID)
		}
	}
	session.prev = nil
	session.next = nil
	session.bucketID = 0
	session.linked = false
}

func (x *FriendPresenceIndex) rebuildExpiryLocked() {
	for _, bucket := range x.expiryBuckets {
		for session := bucket.head; session != nil; session = session.next {
			session.prev = nil
			session.next = nil
			session.bucketID = 0
			session.linked = false
		}
	}
	x.expiryBuckets = make(map[uint64]*expiryBucket)
	for _, session := range x.sessions {
		if session.active {
			x.linkSessionLocked(session)
		}
	}
}

func (x *FriendPresenceIndex) pruneEmptyBucketsLocked() {
	for bucketID, bucket := range x.expiryBuckets {
		if bucket == nil || bucket.head == nil {
			delete(x.expiryBuckets, bucketID)
		}
	}
}

func (x *FriendPresenceIndex) countOnlineFriendsLocked(player *playerRecord) int {
	count := 0
	for _, friendID := range player.friendOrder {
		if _, ok := player.friends[friendID]; !ok {
			continue
		}
		if friend := x.players[friendID]; friend != nil && friend.online {
			count++
		}
	}
	return count
}

func (x *FriendPresenceIndex) areFriendsLocked(player, friend *playerRecord) bool {
	if player == nil || friend == nil {
		return false
	}
	_, playerKnows := player.friends[friend.playerID]
	_, friendKnows := friend.friends[player.playerID]
	return playerKnows && friendKnows
}

func (x *FriendPresenceIndex) addFriendLocked(player, friend *playerRecord, sequence uint64) {
	if player.friends == nil {
		player.friends = make(map[string]uint64)
	}
	if friend.friends == nil {
		friend.friends = make(map[string]uint64)
	}
	player.friends[friend.playerID] = sequence
	friend.friends[player.playerID] = sequence
	player.friendOrder = append(player.friendOrder, friend.playerID)
	friend.friendOrder = append(friend.friendOrder, player.playerID)
}

func (x *FriendPresenceIndex) removeFriendLocked(player, friend *playerRecord) {
	delete(player.friends, friend.playerID)
	delete(friend.friends, player.playerID)
	x.removeFriendOrderEntry(player, friend.playerID)
	x.removeFriendOrderEntry(friend, player.playerID)
}

func (x *FriendPresenceIndex) removeFriendOrderEntry(player *playerRecord, friendID string) {
	for i, current := range player.friendOrder {
		if current != friendID {
			continue
		}
		copy(player.friendOrder[i:], player.friendOrder[i+1:])
		player.friendOrder[len(player.friendOrder)-1] = ""
		player.friendOrder = player.friendOrder[:len(player.friendOrder)-1]
		return
	}
}

func snapshotPlayerLocked(player *playerRecord) snapshotPlayerImage {
	image := snapshotPlayerImage{
		PlayerID:     player.playerID,
		Sequence:     player.sequence,
		Online:       player.online,
		SessionID:    player.sessionID,
		Since:        player.since,
		SessionOpens: player.sessionOpens,
		Retired:      player.retired,
	}
	if len(player.friendOrder) > 0 {
		image.Friends = make([]snapshotFriendImage, 0, len(player.friendOrder))
		for _, friendID := range player.friendOrder {
			sequence, ok := player.friends[friendID]
			if !ok {
				continue
			}
			image.Friends = append(image.Friends, snapshotFriendImage{
				FriendID: friendID,
				Sequence: sequence,
			})
		}
	}
	return image
}

func maxSnapshotPlayerSequence(sequences map[uint64]struct{}) uint64 {
	var maximum uint64
	for sequence := range sequences {
		if sequence > maximum {
			maximum = sequence
		}
	}
	return maximum
}

func maxSnapshotSessionSequence(sequences map[uint64]struct{}) uint64 {
	var maximum uint64
	for sequence := range sequences {
		if sequence > maximum {
			maximum = sequence
		}
	}
	return maximum
}

// normalizePresenceConfig clips a configuration into the documented bounds.
func normalizePresenceConfig(cfg Config) Config {
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = DefaultSessionTTL
	}
	if cfg.SessionTTL > MaxSessionTTLLimit {
		cfg.SessionTTL = MaxSessionTTLLimit
	}
	if cfg.MaxPlayers <= 0 {
		cfg.MaxPlayers = DefaultMaxPlayers
	}
	if cfg.MaxPlayers > MaxPlayersLimit {
		cfg.MaxPlayers = MaxPlayersLimit
	}
	if cfg.MaxFriends <= 0 {
		cfg.MaxFriends = DefaultMaxFriends
	}
	if cfg.MaxFriends > MaxFriendsLimit {
		cfg.MaxFriends = MaxFriendsLimit
	}
	if cfg.BucketSpan <= 0 {
		cfg.BucketSpan = DefaultBucketSpan
	}
	if cfg.BucketSpan > MaxBucketSpanLimit {
		cfg.BucketSpan = MaxBucketSpanLimit
	}
	if cfg.MaxBuckets <= 0 {
		cfg.MaxBuckets = DefaultMaxBuckets
	}
	if cfg.MaxBuckets < 2 {
		cfg.MaxBuckets = 2
	}
	if cfg.MaxBuckets > MaxBucketsLimit {
		cfg.MaxBuckets = MaxBucketsLimit
	}
	if cfg.CompactBatch <= 0 {
		cfg.CompactBatch = DefaultCompactBatch
	}
	if cfg.CompactBatch > MaxCompactBatch {
		cfg.CompactBatch = MaxCompactBatch
	}
	return cfg
}

// validatePresenceConfig reports whether a configuration is inside the hard
// bounds.
func validatePresenceConfig(cfg Config) error {
	if cfg.SessionTTL < 1 || cfg.SessionTTL > MaxSessionTTLLimit {
		return ErrBadConfig
	}
	if cfg.MaxPlayers < 1 || cfg.MaxPlayers > MaxPlayersLimit {
		return ErrBadConfig
	}
	if cfg.MaxFriends < 1 || cfg.MaxFriends > MaxFriendsLimit {
		return ErrBadConfig
	}
	if cfg.BucketSpan < 1 || cfg.BucketSpan > MaxBucketSpanLimit {
		return ErrBadConfig
	}
	if cfg.MaxBuckets < 2 || cfg.MaxBuckets > MaxBucketsLimit {
		return ErrBadConfig
	}
	if cfg.CompactBatch < 1 || cfg.CompactBatch > MaxCompactBatch {
		return ErrBadConfig
	}
	return nil
}
