package task

import (
	"errors"
	"sync"
)

// Errors reported while creating, accepting, revoking and expiring invites,
// while managing guild rosters and while restoring a snapshot.
var (
	ErrInvalidGuild     = errors.New("guild invite ledger: invalid guild id")
	ErrInvalidPlayer    = errors.New("guild invite ledger: invalid player id")
	ErrInvalidInvite    = errors.New("guild invite ledger: invalid invite id")
	ErrInviteExists     = errors.New("guild invite ledger: invite already tracked")
	ErrInviteUnknown    = errors.New("guild invite ledger: invite not tracked")
	ErrInviteAccepted   = errors.New("guild invite ledger: invite already accepted")
	ErrInviteRevoked    = errors.New("guild invite ledger: invite already revoked")
	ErrInviteExpired    = errors.New("guild invite ledger: invite already expired")
	ErrAlreadyMember    = errors.New("guild invite ledger: player already in guild")
	ErrMemberUnknown    = errors.New("guild invite ledger: player not in guild")
	ErrGuildUnknown     = errors.New("guild invite ledger: guild not tracked")
	ErrGuildFull        = errors.New("guild invite ledger: guild member limit reached")
	ErrEmptyBatch       = errors.New("guild invite ledger: empty batch")
	ErrDuplicateInBatch = errors.New("guild invite ledger: duplicate item in batch")
	ErrCapacity         = errors.New("guild invite ledger: guild capacity exhausted")
	ErrClockRegression  = errors.New("guild invite ledger: clock moved backwards")
	ErrNoExpiry         = errors.New("guild invite ledger: no pending invite")
	ErrBadConfig        = errors.New("guild invite ledger: invalid configuration")
	ErrBadSnapshot      = errors.New("guild invite ledger: malformed snapshot")
	ErrInconsistent     = errors.New("guild invite ledger: internal accounting inconsistent")
)

// Documented bounds and defaults for one invite ledger.
const (
	DefaultInviteTTL    = 1200
	MaxInviteTTLLimit   = 1000000
	DefaultMaxGuilds    = 5000
	MaxGuildsLimit      = 200000
	DefaultMaxInvites   = 50000
	MaxInvitesLimit     = 200000
	DefaultMaxMembers   = 1000
	MaxMembersLimit     = 100000
	DefaultBucketSpan   = 64
	MaxBucketSpanLimit  = 4096
	DefaultMaxBuckets   = 256
	MaxBucketsLimit     = 4096
	DefaultCompactBatch = 512
	MaxCompactBatch     = 65536
	MaxIDLength         = 64
)

// Config bounds one invite ledger. InviteTTL is how many clock ticks a new
// invite stays valid. MaxGuilds and MaxInvites are the hard ceilings on tracked
// guilds and invites, while MaxMembers is the ceiling on one guild roster.
// BucketSpan groups that many expiry ticks into one bucket of the validity index
// and MaxBuckets caps how many buckets are retained. CompactBatch bounds how many
// retired guild shells one compaction frees. A zero value is replaced by the
// documented default; the constructor clips a value outside the hard bounds,
// while Configure rejects it.
type Config struct {
	InviteTTL    int
	MaxGuilds    int
	MaxInvites   int
	MaxMembers   int
	BucketSpan   int
	MaxBuckets   int
	CompactBatch int
}

// Stats is a point-in-time counter and gauge view of one invite ledger.
type Stats struct {
	Created       uint64
	CreateRejects uint64
	Accepted      uint64
	AcceptRejects uint64
	Revoked       uint64
	Expired       uint64
	Retires       uint64
	Compactions   uint64
	Restores      uint64
	Guilds        int
	Pending       int
	Members       int
	Due           int
	Clock         uint64
	Generation    uint64
}

// InviteSeed is one invite submitted to CreateInvite or CreateInviteBatch.
// ExpiresAt is derived from the current clock and InviteTTL.
type InviteSeed struct {
	InviteID string
	GuildID  string
	PlayerID string
}

// InviteStamp is the externally visible state of one invite. Sequence is the
// creation order starting at one.
type InviteStamp struct {
	InviteID  string
	GuildID   string
	PlayerID  string
	CreatedAt uint64
	ExpiresAt uint64
	Accepted  bool
	Revoked   bool
	Expired   bool
	Sequence  uint64
}

// InviteStatus is the status view returned by Status.
type InviteStatus = InviteStamp

// AcceptResult reports one successful acceptance. Members is the guild roster
// size after the join, Order is the global acceptance order and Generation is
// the current ledger generation.
type AcceptResult struct {
	InviteID   string
	GuildID    string
	PlayerID   string
	Members    int
	Clock      uint64
	Order      uint64
	Generation uint64
}

// BatchCreate summarizes one successful CreateInviteBatch call.
type BatchCreate struct {
	Created int
}

// BatchAccept summarizes one successful AcceptInviteBatch call.
type BatchAccept struct {
	Accepted   int
	Generation uint64
}

// MemberStamp is the externally visible roster row of one guild member.
type MemberStamp struct {
	GuildID  string
	PlayerID string
	InviteID string
	JoinedAt uint64
	Sequence uint64
}

// GuildStamp aggregates the invites and members of one guild.
type GuildStamp struct {
	GuildID  string
	Members  int
	Pending  int
	Accepted int
	Revoked  int
	Expired  int
}

// DueInvite names one pending invite and its expiry tick.
type DueInvite struct {
	InviteID  string
	GuildID   string
	PlayerID  string
	ExpiresAt uint64
	Sequence  uint64
}

// ExpireResult reports one clock advance. Expired is the number of pending
// invites that expired and Buckets the number of expiry buckets visited.
type ExpireResult struct {
	Clock   uint64
	Expired int
	Buckets int
}

// InviteRecord is one line of the bounded invite history returned by
// RecentInvites.
type InviteRecord struct {
	InviteID  string
	GuildID   string
	PlayerID  string
	Accepted  bool
	Revoked   bool
	Expired   bool
	ExpiresAt uint64
	Sequence  uint64
}

// CompactResult reports one compaction. Freed and Remaining count retired guild
// shells before and after the call, Guilds is the live guild count and Pending
// is the pending invite count.
type CompactResult struct {
	Freed     int
	Remaining int
	Guilds    int
	Pending   int
}

// IndexStamp is the visible marker of one ledger generation.
type IndexStamp struct {
	Generation uint64
	Clock      uint64
	Guilds     int
	Pending    int
	Members    int
}

// inviteRecord is the private state of one invite.
type inviteRecord struct {
	inviteID    string
	guildID     string
	playerID    string
	createdAt   uint64
	expiresAt   uint64
	accepted    bool
	revoked     bool
	expired     bool
	retired     bool
	sequence    uint64
	bucketKey   uint64
	bucketIndex int
	guildPrev   *inviteRecord
	guildNext   *inviteRecord
	playerPrev  *inviteRecord
	playerNext  *inviteRecord
	historyPos  int
}

// memberRecord is the private roster row of one guild member.
type memberRecord struct {
	playerID string
	inviteID string
	joinedAt uint64
	sequence uint64
}

// guildRecord is the private state of one tracked guild.
type guildRecord struct {
	guildID     string
	members     map[string]*memberRecord
	memberOrder []string
	pending     map[string]*inviteRecord
	invites     map[string]*inviteRecord
	pendingHead *inviteRecord
	pendingTail *inviteRecord
	accepted    int
	revoked     int
	expired     int
	sequence    uint64
}

type playerPendingList struct {
	head *inviteRecord
	tail *inviteRecord
}

type expiryHeap []uint64

func (h expiryHeap) Len() int { return len(h) }

func (h expiryHeap) Less(left, right int) bool { return h[left] < h[right] }

func (h expiryHeap) Swap(left, right int) { h[left], h[right] = h[right], h[left] }

func (h *expiryHeap) Push(value any) { *h = append(*h, value.(uint64)) }

func (h *expiryHeap) Pop() any {
	last := len(*h) - 1
	key := (*h)[last]
	*h = (*h)[:last]
	return key
}

// GuildInviteLedger owns the invite ledger of every guild and the validity index
// that orders pending invites by their expiry tick. The subsystems share one
// clock, one invite and member sequence, one acceptance order, one guild and
// invite ceiling and one generation: creating an invite schedules it into the
// validity index and the guild pending list, accepting it removes it from both
// and appends the player to the guild roster, advancing the clock only walks the
// expiry buckets the cursor points at, and retiring a guild removes its invites
// and members from the ledger, the validity index and the roster at once.
type GuildInviteLedger struct {
	mu             sync.Mutex
	cfg            Config
	clock          uint64
	generation     uint64
	inviteSequence uint64
	memberSequence uint64
	acceptOrder    uint64
	guildSequence  uint64
	guilds         map[string]*guildRecord
	invites        map[string]*inviteRecord
	expiryBuckets  map[uint64][]*inviteRecord
	expiryHeap     expiryHeap
	dueHeap        dueRecordHeap
	expiryCursor   uint64
	history        []InviteRecord
	retired        []*guildRecord
	playerPending  map[string]*playerPendingList
	pendingCount   int
	memberCount    int
	stats          Stats
}

// NewGuildInviteLedger returns a ready ledger. A zero or out-of-range
// configuration is clipped to the documented defaults and hard bounds; the
// returned object is never nil.
func NewGuildInviteLedger(cfg Config) *GuildInviteLedger {
	cfg = normalizeGuildConfig(cfg)
	return &GuildInviteLedger{
		cfg:           cfg,
		generation:    1,
		guilds:        make(map[string]*guildRecord),
		invites:       make(map[string]*inviteRecord),
		expiryBuckets: make(map[uint64][]*inviteRecord),
		expiryHeap:    make(expiryHeap, 0),
		dueHeap:       make(dueRecordHeap, 0),
		playerPending: make(map[string]*playerPendingList),
	}
}

// Config returns the effective configuration of the ledger.
func (x *GuildInviteLedger) Config() Config {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.cfg
}

// Configure validates cfg and replaces the bounds used by subsequent
// operations. Unlike the constructor it rejects a value outside the hard bounds
// with ErrBadConfig and leaves the current state unchanged.
func (x *GuildInviteLedger) Configure(cfg Config) error {
	return x.configure(cfg)
}

// Clock returns the current clock tick.
func (x *GuildInviteLedger) Clock() uint64 {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.clock
}

// Generation returns the current ledger generation.
func (x *GuildInviteLedger) Generation() uint64 {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.generation
}

// CreateInvite records one pending invite. An invite ID, a guild ID and a player
// ID are each 1 to 64 lowercase letters, digits, '-' or '_'. A malformed field
// is rejected with ErrInvalidInvite, ErrInvalidGuild or ErrInvalidPlayer before
// any state change; a repeated invite ID with ErrInviteExists; a new guild
// beyond MaxGuilds or an invite beyond MaxInvites with ErrCapacity. Every
// rejected creation attempt increments CreateRejects. The first invite of a new
// guild creates the guild. The invite expires at clock plus InviteTTL and
// receives the next creation sequence.
func (x *GuildInviteLedger) CreateInvite(seed InviteSeed) (InviteStamp, error) {
	return x.createInvite(seed)
}

// CreateInviteBatch validates every seed and applies the whole batch only when
// all seeds are well formed, distinct from each other and from the tracked set,
// and the batch fits the remaining guild and invite capacity. Otherwise nothing
// is created and the corresponding error is returned. An empty batch is
// rejected with ErrEmptyBatch and every rejected batch increments CreateRejects.
func (x *GuildInviteLedger) CreateInviteBatch(seeds []InviteSeed) (BatchCreate, error) {
	return x.createInviteBatch(seeds)
}

// AcceptInvite accepts one pending invite at the current clock and appends the
// player to the guild roster. An unknown invite is rejected with
// ErrInviteUnknown, a repeated acceptance with ErrInviteAccepted, a revoked
// invite with ErrInviteRevoked, an expired invite with ErrInviteExpired, an
// already joined player with ErrAlreadyMember and a full roster with
// ErrGuildFull. Every rejected acceptance attempt increments AcceptRejects.
// Exactly one acceptance can succeed for one invite at one clock tick.
func (x *GuildInviteLedger) AcceptInvite(inviteID string) (AcceptResult, error) {
	return x.acceptInvite(inviteID)
}

// AcceptInviteBatch validates every invite first and accepts the whole batch
// only when each invite is tracked, pending, unexpired and distinct inside the
// batch, every player is not yet a member and the affected guilds can hold the
// new members. Otherwise nothing is accepted and the corresponding error is
// returned. All successful acceptances in one batch share the same clock.
func (x *GuildInviteLedger) AcceptInviteBatch(inviteIDs []string) (BatchAccept, error) {
	return x.acceptInviteBatch(inviteIDs)
}

// RevokeInvite revokes one pending invite. An unknown invite is rejected with
// ErrInviteUnknown, an accepted invite with ErrInviteAccepted, a repeated
// revocation with ErrInviteRevoked and an expired invite with ErrInviteExpired.
func (x *GuildInviteLedger) RevokeInvite(inviteID string) (InviteStamp, error) {
	return x.revokeInvite(inviteID)
}

// Status returns the visible state of one invite. An unknown invite is rejected
// with ErrInviteUnknown.
func (x *GuildInviteLedger) Status(inviteID string) (InviteStatus, error) {
	return x.status(inviteID)
}

// Remaining returns how many ticks one pending invite is still valid. A
// non-pending invite reports zero. An unknown invite is rejected with
// ErrInviteUnknown.
func (x *GuildInviteLedger) Remaining(inviteID string) (uint64, error) {
	return x.remaining(inviteID)
}

// GuildOfPlayer returns the roster row of one member. An unknown guild is
// rejected with ErrGuildUnknown and a player that is not a member with
// ErrMemberUnknown.
func (x *GuildInviteLedger) GuildOfPlayer(guildID, playerID string) (MemberStamp, error) {
	return x.guildOfPlayer(guildID, playerID)
}

// MembersOf lists the roster of one guild in join order, oldest first. An
// unknown guild is rejected with ErrGuildUnknown; a non-positive limit returns
// an empty list.
func (x *GuildInviteLedger) MembersOf(guildID string, limit int) ([]MemberStamp, error) {
	return x.membersOf(guildID, limit)
}

// PendingForGuild lists the pending invites of one guild in creation order. An
// unknown guild is rejected with ErrGuildUnknown; a non-positive limit returns
// an empty list.
func (x *GuildInviteLedger) PendingForGuild(guildID string, limit int) ([]InviteStamp, error) {
	return x.pendingForGuild(guildID, limit)
}

// PendingForPlayer lists the pending invites of one player across guilds in
// creation order. A player without pending invites gets an empty list; a
// non-positive limit returns an empty list.
func (x *GuildInviteLedger) PendingForPlayer(playerID string, limit int) ([]InviteStamp, error) {
	return x.pendingForPlayer(playerID, limit)
}

// GuildReport aggregates the invites and members of one guild. An unknown guild
// is rejected with ErrGuildUnknown.
func (x *GuildInviteLedger) GuildReport(guildID string) (GuildStamp, error) {
	return x.guildReport(guildID)
}

// NextExpiry returns the pending invite whose expiry tick comes first, with ties
// broken by creation sequence. When no invite is pending the call is rejected
// with ErrNoExpiry.
func (x *GuildInviteLedger) NextExpiry() (DueInvite, error) {
	return x.nextExpiry()
}

// UpcomingExpiries lists pending invites in expiry order, ties by creation
// sequence. A non-positive limit returns an empty list.
func (x *GuildInviteLedger) UpcomingExpiries(limit int) ([]DueInvite, error) {
	return x.upcomingExpiries(limit)
}

// Advance moves the clock forward to now, which must not be below the current
// clock; a lower value is rejected with ErrClockRegression. Only expiry buckets
// at or behind the cursor are visited and every pending invite whose expiry tick
// is at or before now becomes expired exactly once.
func (x *GuildInviteLedger) Advance(now uint64) (ExpireResult, error) {
	return x.advance(now)
}

// RecentInvites returns the invite history newest first. Only the newest
// MaxInvites invites are retained; a non-positive limit returns an empty list.
func (x *GuildInviteLedger) RecentInvites(limit int) ([]InviteRecord, error) {
	return x.recentInvites(limit)
}

// RetireGuild removes one guild, its invites and its members from the ledger,
// from the validity index and from the roster, and keeps its shell for a later
// compaction. An unknown guild is rejected with ErrGuildUnknown.
func (x *GuildInviteLedger) RetireGuild(guildID string) (GuildStamp, error) {
	return x.retireGuild(guildID)
}

// RotateIndex advances the ledger generation and returns the new marker. Expiry
// ticks, accept order and rosters are unchanged; the rotation only changes which
// generation subsequent answers are attributed to.
func (x *GuildInviteLedger) RotateIndex() (IndexStamp, error) {
	return x.rotateIndex()
}

// Compact frees up to CompactBatch retired guild shells, oldest first, and drops
// empty expiry buckets. The completed call reports the freed shells, the shells
// left for a later call, the live guild count and the pending invite count.
func (x *GuildInviteLedger) Compact() (CompactResult, error) {
	return x.compact()
}

// Capacity returns the effective tracked-guild ceiling.
func (x *GuildInviteLedger) Capacity() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.cfg.MaxGuilds
}

// GuildCount returns the number of live tracked guilds.
func (x *GuildInviteLedger) GuildCount() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return len(x.guilds)
}

// PendingCount returns the number of pending invites.
func (x *GuildInviteLedger) PendingCount() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.pendingCount
}

// MemberCount returns the number of guild members.
func (x *GuildInviteLedger) MemberCount() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.memberCount
}

// Stats returns the counters and current gauges of the ledger.
func (x *GuildInviteLedger) Stats() Stats {
	x.mu.Lock()
	defer x.mu.Unlock()
	stats := x.stats
	stats.Clock = x.clock
	stats.Generation = x.generation
	stats.Guilds = len(x.guilds)
	stats.Pending = x.pendingCount
	stats.Members = x.memberCount
	stats.Due = x.pendingCount
	return stats
}

// Verify checks that the invite ledger, the expiry buckets, the guild rosters
// and the counters agree with each other. Any disagreement is reported as
// ErrInconsistent.
func (x *GuildInviteLedger) Verify() error {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.verifyLocked()
}

// Snapshot returns one opaque, self-contained image of the ledger: the effective
// configuration, the clock, the generation, the invite and member sequences,
// every live and retired guild, every invite, the expiry buckets, the bounded
// invite history and the counters. A ledger restored from the image answers
// every check and continues every acceptance exactly like the source ledger.
func (x *GuildInviteLedger) Snapshot() ([]byte, error) {
	return x.snapshot()
}

// Restore validates a snapshot in full and only then replaces the ledger state.
// A nil, truncated, corrupted or internally inconsistent image is rejected with
// ErrBadSnapshot and leaves the ledger unchanged.
func (x *GuildInviteLedger) Restore(data []byte) error {
	return x.restore(data)
}

// normalizeGuildConfig clips a configuration into the documented bounds.
func normalizeGuildConfig(cfg Config) Config {
	if cfg.InviteTTL <= 0 {
		cfg.InviteTTL = DefaultInviteTTL
	}
	if cfg.InviteTTL > MaxInviteTTLLimit {
		cfg.InviteTTL = MaxInviteTTLLimit
	}
	if cfg.MaxGuilds <= 0 {
		cfg.MaxGuilds = DefaultMaxGuilds
	}
	if cfg.MaxGuilds > MaxGuildsLimit {
		cfg.MaxGuilds = MaxGuildsLimit
	}
	if cfg.MaxInvites <= 0 {
		cfg.MaxInvites = DefaultMaxInvites
	}
	if cfg.MaxInvites > MaxInvitesLimit {
		cfg.MaxInvites = MaxInvitesLimit
	}
	if cfg.MaxMembers <= 0 {
		cfg.MaxMembers = DefaultMaxMembers
	}
	if cfg.MaxMembers > MaxMembersLimit {
		cfg.MaxMembers = MaxMembersLimit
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

// validateGuildConfig reports whether a configuration is inside the hard bounds.
func validateGuildConfig(cfg Config) error {
	if cfg.InviteTTL < 1 || cfg.InviteTTL > MaxInviteTTLLimit {
		return ErrBadConfig
	}
	if cfg.MaxGuilds < 1 || cfg.MaxGuilds > MaxGuildsLimit {
		return ErrBadConfig
	}
	if cfg.MaxInvites < 1 || cfg.MaxInvites > MaxInvitesLimit {
		return ErrBadConfig
	}
	if cfg.MaxMembers < 1 || cfg.MaxMembers > MaxMembersLimit {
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
