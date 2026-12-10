package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-friend-blocklist"
)

func blocklistTestConfig() impl.Config {
	return impl.Config{
		MaxPlayers:         16,
		MaxRelations:       64,
		MaxBlocksPerPlayer: 4,
		CompactBatch:       4,
	}
}

func mustAddFriend(t *testing.T, blocklist *impl.FriendBlocklist, playerID, friendID string) impl.FriendshipStamp {
	t.Helper()
	stamp, err := blocklist.AddFriend(playerID, friendID)
	if err != nil {
		t.Fatalf("AddFriend(%q, %q) failed: %v", playerID, friendID, err)
	}
	return stamp
}

func mustBlockPlayer(t *testing.T, blocklist *impl.FriendBlocklist, blockerID, blockedID string) impl.RelationStamp {
	t.Helper()
	stamp, err := blocklist.BlockPlayer(impl.BlockSeed{BlockerID: blockerID, BlockedID: blockedID})
	if err != nil {
		t.Fatalf("BlockPlayer(%q, %q) failed: %v", blockerID, blockedID, err)
	}
	return stamp
}

func TestBlocklistConfigDefaultsAndInitialState(t *testing.T) {
	blocklist := impl.NewFriendBlocklist(impl.Config{})
	want := impl.Config{
		MaxPlayers:         impl.DefaultMaxPlayers,
		MaxRelations:       impl.DefaultMaxRelations,
		MaxBlocksPerPlayer: impl.DefaultMaxBlocksPerPlayer,
		CompactBatch:       impl.DefaultCompactBatch,
	}
	if got := blocklist.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := blocklist.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1 for a fresh blocklist", got)
	}
	if got := blocklist.Capacity(); got != impl.DefaultMaxPlayers {
		t.Fatalf("Capacity() = %d, want %d", got, impl.DefaultMaxPlayers)
	}
	if err := blocklist.Configure(blocklistTestConfig()); err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
}

func TestBlocklistConfigureRejectsOutOfBounds(t *testing.T) {
	blocklist := impl.NewFriendBlocklist(blocklistTestConfig())
	bad := blocklistTestConfig()
	bad.MaxPlayers = 0
	if err := blocklist.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero players) = %v, want %v", err, impl.ErrBadConfig)
	}
	bad = blocklistTestConfig()
	bad.MaxRelations = impl.MaxRelationsLimit + 1
	if err := blocklist.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized relations) = %v, want %v", err, impl.ErrBadConfig)
	}
	bad = blocklistTestConfig()
	bad.MaxBlocksPerPlayer = impl.MaxBlocksPerPlayerLimit + 1
	if err := blocklist.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized block limit) = %v, want %v", err, impl.ErrBadConfig)
	}
	bad = blocklistTestConfig()
	bad.CompactBatch = impl.MaxCompactBatch + 1
	if err := blocklist.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized batch) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestBlocklistConstructorClipsBounds(t *testing.T) {
	blocklist := impl.NewFriendBlocklist(impl.Config{
		MaxPlayers:         impl.MaxPlayersLimit + 1,
		MaxRelations:       impl.MaxRelationsLimit + 1,
		MaxBlocksPerPlayer: impl.MaxBlocksPerPlayerLimit + 1,
		CompactBatch:       impl.MaxCompactBatch + 1,
	})
	want := impl.Config{
		MaxPlayers:         impl.MaxPlayersLimit,
		MaxRelations:       impl.MaxRelationsLimit,
		MaxBlocksPerPlayer: impl.MaxBlocksPerPlayerLimit,
		CompactBatch:       impl.MaxCompactBatch,
	}
	if got := blocklist.Config(); got != want {
		t.Fatalf("Config() = %+v, want clipped %+v", got, want)
	}
	stamp, err := blocklist.AddFriend("player-1", "player-2")
	if err != nil {
		t.Fatalf("AddFriend() failed: %v", err)
	}
	wantStamp := impl.FriendshipStamp{PlayerID: "player-1", FriendID: "player-2", Sequence: 1}
	if stamp != wantStamp {
		t.Fatalf("AddFriend() = %+v, want %+v", stamp, wantStamp)
	}
}

func TestBlocklistAddAndRemoveFriend(t *testing.T) {
	blocklist := impl.NewFriendBlocklist(blocklistTestConfig())
	stamp := mustAddFriend(t, blocklist, "alice", "bob")
	wantStamp := impl.FriendshipStamp{PlayerID: "alice", FriendID: "bob", Sequence: 1}
	if stamp != wantStamp {
		t.Fatalf("AddFriend(alice, bob) = %+v, want %+v", stamp, wantStamp)
	}
	friend, err := blocklist.IsFriend("bob", "alice")
	if err != nil {
		t.Fatalf("IsFriend(bob, alice) failed: %v", err)
	}
	if !friend {
		t.Fatalf("IsFriend(bob, alice) = false, want the friendship to be symmetric")
	}
	friends, err := blocklist.FriendsOf("alice", 10)
	if err != nil {
		t.Fatalf("FriendsOf(alice) failed: %v", err)
	}
	if !reflect.DeepEqual(friends, []impl.FriendshipStamp{wantStamp}) {
		t.Fatalf("FriendsOf(alice) = %+v, want %+v", friends, []impl.FriendshipStamp{wantStamp})
	}
	report, err := blocklist.PlayerReport("alice")
	if err != nil {
		t.Fatalf("PlayerReport(alice) failed: %v", err)
	}
	wantReport := impl.PlayerStamp{PlayerID: "alice", Friends: 1, Relations: 1}
	if report != wantReport {
		t.Fatalf("PlayerReport(alice) = %+v, want %+v", report, wantReport)
	}
	removed, err := blocklist.RemoveFriend("bob", "alice")
	if err != nil {
		t.Fatalf("RemoveFriend(bob, alice) failed: %v", err)
	}
	if removed.Sequence != 1 {
		t.Fatalf("RemoveFriend(bob, alice) = %+v, want the original friendship row", removed)
	}
	friend, err = blocklist.IsFriend("alice", "bob")
	if err != nil {
		t.Fatalf("IsFriend(alice, bob) failed: %v", err)
	}
	if friend {
		t.Fatalf("IsFriend(alice, bob) = true after removal, want false")
	}
	stats := blocklist.Stats()
	if stats.FriendsAdded != 1 || stats.FriendsRemoved != 1 || stats.Friendships != 0 || stats.Players != 2 {
		t.Fatalf("stats = %+v, want one added and one removed friendship", stats)
	}
}

func TestBlocklistAddFriendBatchAllOrNothing(t *testing.T) {
	blocklist := impl.NewFriendBlocklist(blocklistTestConfig())
	batch, err := blocklist.AddFriendBatch([]impl.FriendPair{
		{PlayerID: "player-1", FriendID: "player-2"},
		{PlayerID: "player-3", FriendID: "player-4"},
		{PlayerID: "player-5", FriendID: "player-6"},
	})
	if err != nil {
		t.Fatalf("AddFriendBatch() failed: %v", err)
	}
	if batch.Created != 3 {
		t.Fatalf("AddFriendBatch() = %+v, want three friendships", batch)
	}
	if got := blocklist.FriendshipCount(); got != 3 {
		t.Fatalf("FriendshipCount() = %d, want 3", got)
	}
	duplicate, err := blocklist.AddFriendBatch([]impl.FriendPair{
		{PlayerID: "player-7", FriendID: "player-8"},
		{PlayerID: "player-8", FriendID: "player-7"},
	})
	if !errors.Is(err, impl.ErrDuplicateInBatch) {
		t.Fatalf("AddFriendBatch(reversed duplicate) = %v, want %v", err, impl.ErrDuplicateInBatch)
	}
	if duplicate.Created != 0 {
		t.Fatalf("AddFriendBatch(reversed duplicate) = %+v, want nothing created", duplicate)
	}
	if friend, err := blocklist.IsFriend("player-7", "player-8"); err == nil && friend {
		t.Fatalf("IsFriend(player-7, player-8) = true, want the rejected batch to leave no friendship")
	}
	repeated, err := blocklist.AddFriendBatch([]impl.FriendPair{
		{PlayerID: "player-1", FriendID: "player-2"},
		{PlayerID: "player-9", FriendID: "player-10"},
	})
	if !errors.Is(err, impl.ErrAlreadyFriends) {
		t.Fatalf("AddFriendBatch(repeated) = %v, want %v", err, impl.ErrAlreadyFriends)
	}
	if repeated.Created != 0 {
		t.Fatalf("AddFriendBatch(repeated) = %+v, want nothing created", repeated)
	}
	if stats := blocklist.Stats(); stats.FriendsAdded != 3 || stats.FriendRejects != 2 {
		t.Fatalf("stats = %+v, want three friendships and two rejected batches", stats)
	}
}

func TestBlocklistBlockRemovesFriendship(t *testing.T) {
	blocklist := impl.NewFriendBlocklist(blocklistTestConfig())
	mustAddFriend(t, blocklist, "alice", "bob")

	blocked := mustBlockPlayer(t, blocklist, "alice", "bob")
	wantBlocked := impl.RelationStamp{BlockerID: "alice", BlockedID: "bob", Blocked: true, Sequence: 1}
	if blocked != wantBlocked {
		t.Fatalf("BlockPlayer(alice, bob) = %+v, want %+v", blocked, wantBlocked)
	}
	friend, err := blocklist.IsFriend("bob", "alice")
	if err != nil {
		t.Fatalf("IsFriend(bob, alice) failed: %v", err)
	}
	if friend {
		t.Fatalf("IsFriend(bob, alice) = true, want the block to remove the friendship")
	}
	isBlocked, err := blocklist.IsBlocked("alice", "bob")
	if err != nil {
		t.Fatalf("IsBlocked(alice, bob) failed: %v", err)
	}
	if !isBlocked {
		t.Fatalf("IsBlocked(alice, bob) = false, want true")
	}
	blocking, err := blocklist.Blocking("alice", 10)
	if err != nil {
		t.Fatalf("Blocking(alice) failed: %v", err)
	}
	wantBlocking := []impl.BlockEntry{{BlockerID: "alice", BlockedID: "bob", Sequence: 1}}
	if !reflect.DeepEqual(blocking, wantBlocking) {
		t.Fatalf("Blocking(alice) = %+v, want %+v", blocking, wantBlocking)
	}
	blockedBy, err := blocklist.BlockedBy("bob", 10)
	if err != nil {
		t.Fatalf("BlockedBy(bob) failed: %v", err)
	}
	if !reflect.DeepEqual(blockedBy, wantBlocking) {
		t.Fatalf("BlockedBy(bob) = %+v, want %+v", blockedBy, wantBlocking)
	}
	report, err := blocklist.PlayerReport("bob")
	if err != nil {
		t.Fatalf("PlayerReport(bob) failed: %v", err)
	}
	wantReport := impl.PlayerStamp{PlayerID: "bob", BlockedBy: 1, Relations: 1}
	if report != wantReport {
		t.Fatalf("PlayerReport(bob) = %+v, want %+v", report, wantReport)
	}
	stats := blocklist.Stats()
	if stats.BlocksAdded != 1 || stats.FriendsRemoved != 1 || stats.Blocks != 1 || stats.Friendships != 0 {
		t.Fatalf("stats = %+v, want one block and one removed friendship", stats)
	}
}

func TestBlocklistUnblockDoesNotRestoreFriendship(t *testing.T) {
	blocklist := impl.NewFriendBlocklist(blocklistTestConfig())
	mustBlockPlayer(t, blocklist, "alice", "bob")

	unblocked, err := blocklist.UnblockPlayer("alice", "bob")
	if err != nil {
		t.Fatalf("UnblockPlayer(alice, bob) failed: %v", err)
	}
	wantUnblocked := impl.RelationStamp{BlockerID: "alice", BlockedID: "bob", Blocked: false, Sequence: 1}
	if unblocked != wantUnblocked {
		t.Fatalf("UnblockPlayer(alice, bob) = %+v, want %+v", unblocked, wantUnblocked)
	}
	if _, err := blocklist.RelationOf("alice", "bob"); !errors.Is(err, impl.ErrNotBlocked) {
		t.Fatalf("RelationOf(alice, bob) = %v, want %v", err, impl.ErrNotBlocked)
	}
	friend, err := blocklist.IsFriend("alice", "bob")
	if err != nil {
		t.Fatalf("IsFriend(alice, bob) failed: %v", err)
	}
	if friend {
		t.Fatalf("IsFriend(alice, bob) = true after unblock, want the friendship to stay removed")
	}
	reblocked := mustBlockPlayer(t, blocklist, "alice", "bob")
	if reblocked.Sequence != 2 {
		t.Fatalf("BlockPlayer(alice, bob) again = %+v, want a fresh block sequence", reblocked)
	}
	stats := blocklist.Stats()
	if stats.BlocksAdded != 2 || stats.Unblocked != 1 || stats.Blocks != 1 {
		t.Fatalf("stats = %+v, want two blocks with one unblocked", stats)
	}
}

func TestBlocklistReportsAndLists(t *testing.T) {
	blocklist := impl.NewFriendBlocklist(blocklistTestConfig())
	mustAddFriend(t, blocklist, "alice", "bob")
	mustAddFriend(t, blocklist, "alice", "carol")
	mustAddFriend(t, blocklist, "bob", "carol")
	mustBlockPlayer(t, blocklist, "alice", "dave")
	mustBlockPlayer(t, blocklist, "bob", "dave")

	friends, err := blocklist.FriendsOf("alice", 10)
	if err != nil {
		t.Fatalf("FriendsOf(alice) failed: %v", err)
	}
	wantFriends := []impl.FriendshipStamp{
		{PlayerID: "alice", FriendID: "bob", Sequence: 1},
		{PlayerID: "alice", FriendID: "carol", Sequence: 2},
	}
	if !reflect.DeepEqual(friends, wantFriends) {
		t.Fatalf("FriendsOf(alice) = %+v, want %+v", friends, wantFriends)
	}
	blocking, err := blocklist.Blocking("alice", 10)
	if err != nil {
		t.Fatalf("Blocking(alice) failed: %v", err)
	}
	wantBlocking := []impl.BlockEntry{{BlockerID: "alice", BlockedID: "dave", Sequence: 1}}
	if !reflect.DeepEqual(blocking, wantBlocking) {
		t.Fatalf("Blocking(alice) = %+v, want %+v", blocking, wantBlocking)
	}
	blockedBy, err := blocklist.BlockedBy("dave", 10)
	if err != nil {
		t.Fatalf("BlockedBy(dave) failed: %v", err)
	}
	wantBlockedBy := []impl.BlockEntry{
		{BlockerID: "alice", BlockedID: "dave", Sequence: 1},
		{BlockerID: "bob", BlockedID: "dave", Sequence: 2},
	}
	if !reflect.DeepEqual(blockedBy, wantBlockedBy) {
		t.Fatalf("BlockedBy(dave) = %+v, want %+v", blockedBy, wantBlockedBy)
	}
	report, err := blocklist.PlayerReport("dave")
	if err != nil {
		t.Fatalf("PlayerReport(dave) failed: %v", err)
	}
	wantReport := impl.PlayerStamp{PlayerID: "dave", BlockedBy: 2, Relations: 2}
	if report != wantReport {
		t.Fatalf("PlayerReport(dave) = %+v, want %+v", report, wantReport)
	}
	report, err = blocklist.PlayerReport("alice")
	if err != nil {
		t.Fatalf("PlayerReport(alice) failed: %v", err)
	}
	wantReport = impl.PlayerStamp{PlayerID: "alice", Friends: 2, Blocking: 1, Relations: 3}
	if report != wantReport {
		t.Fatalf("PlayerReport(alice) = %+v, want %+v", report, wantReport)
	}
	stats := blocklist.Stats()
	if stats.Players != 4 || stats.Friendships != 3 || stats.Blocks != 2 {
		t.Fatalf("stats = %+v, want four players with three friendships and two blocks", stats)
	}
}

func TestBlocklistRejectsInvalidAndSelf(t *testing.T) {
	blocklist := impl.NewFriendBlocklist(blocklistTestConfig())
	if _, err := blocklist.AddFriend("Bad Player", "player-1"); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("AddFriend(bad player) = %v, want %v", err, impl.ErrInvalidPlayer)
	}
	if _, err := blocklist.AddFriend("player-1", "player-1"); !errors.Is(err, impl.ErrSelfRelation) {
		t.Fatalf("AddFriend(self) = %v, want %v", err, impl.ErrSelfRelation)
	}
	if _, err := blocklist.BlockPlayer(impl.BlockSeed{BlockerID: "player-1", BlockedID: "player-1"}); !errors.Is(err, impl.ErrSelfRelation) {
		t.Fatalf("BlockPlayer(self) = %v, want %v", err, impl.ErrSelfRelation)
	}
	if _, err := blocklist.BlockPlayer(impl.BlockSeed{BlockerID: "player-1", BlockedID: "bad id!"}); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("BlockPlayer(bad blocked id) = %v, want %v", err, impl.ErrInvalidPlayer)
	}
	if _, err := blocklist.AddFriendBatch(nil); !errors.Is(err, impl.ErrEmptyBatch) {
		t.Fatalf("AddFriendBatch(empty) = %v, want %v", err, impl.ErrEmptyBatch)
	}
	stats := blocklist.Stats()
	if stats.FriendRejects != 3 || stats.BlockRejects != 2 || stats.Players != 0 {
		t.Fatalf("stats = %+v, want three friend rejects and two block rejects", stats)
	}
}

func TestBlocklistRejectsDuplicatesAndBlockedRelations(t *testing.T) {
	cfg := blocklistTestConfig()
	cfg.MaxBlocksPerPlayer = 2
	blocklist := impl.NewFriendBlocklist(cfg)
	mustAddFriend(t, blocklist, "alice", "bob")
	mustAddFriend(t, blocklist, "carol", "dave")
	mustBlockPlayer(t, blocklist, "alice", "bob")

	if _, err := blocklist.BlockPlayer(impl.BlockSeed{BlockerID: "alice", BlockedID: "bob"}); !errors.Is(err, impl.ErrAlreadyBlocked) {
		t.Fatalf("BlockPlayer(duplicate) = %v, want %v", err, impl.ErrAlreadyBlocked)
	}
	if _, err := blocklist.AddFriend("alice", "bob"); !errors.Is(err, impl.ErrBlockedRelation) {
		t.Fatalf("AddFriend(blocked) = %v, want %v", err, impl.ErrBlockedRelation)
	}
	if _, err := blocklist.AddFriend("bob", "alice"); !errors.Is(err, impl.ErrBlockedRelation) {
		t.Fatalf("AddFriend(blocked reverse) = %v, want %v", err, impl.ErrBlockedRelation)
	}
	if _, err := blocklist.RemoveFriend("alice", "carol"); !errors.Is(err, impl.ErrFriendUnknown) {
		t.Fatalf("RemoveFriend(not friends) = %v, want %v", err, impl.ErrFriendUnknown)
	}
	if _, err := blocklist.UnblockPlayer("alice", "bob"); err != nil {
		t.Fatalf("UnblockPlayer(alice, bob) failed: %v", err)
	}
	if _, err := blocklist.UnblockPlayer("alice", "bob"); !errors.Is(err, impl.ErrNotBlocked) {
		t.Fatalf("UnblockPlayer(again) = %v, want %v", err, impl.ErrNotBlocked)
	}
	mustBlockPlayer(t, blocklist, "alice", "carol")
	mustBlockPlayer(t, blocklist, "alice", "dave")
	if _, err := blocklist.BlockPlayer(impl.BlockSeed{BlockerID: "alice", BlockedID: "erin"}); !errors.Is(err, impl.ErrBlockLimit) {
		t.Fatalf("BlockPlayer(over player limit) = %v, want %v", err, impl.ErrBlockLimit)
	}
	blocking, err := blocklist.Blocking("alice", 10)
	if err != nil {
		t.Fatalf("Blocking(alice) failed: %v", err)
	}
	wantBlocking := []impl.BlockEntry{
		{BlockerID: "alice", BlockedID: "carol", Sequence: 2},
		{BlockerID: "alice", BlockedID: "dave", Sequence: 3},
	}
	if !reflect.DeepEqual(blocking, wantBlocking) {
		t.Fatalf("Blocking(alice) = %+v, want %+v", blocking, wantBlocking)
	}
	stats := blocklist.Stats()
	if stats.FriendRejects != 2 || stats.BlockRejects != 2 || stats.UnblockRejects != 1 || stats.RemoveRejects != 1 {
		t.Fatalf("stats = %+v, want two friend rejects, two block rejects and one each for unblock and remove", stats)
	}
}

func TestBlocklistQueriesRejectUnknownPlayers(t *testing.T) {
	blocklist := impl.NewFriendBlocklist(blocklistTestConfig())
	mustAddFriend(t, blocklist, "alice", "bob")

	if _, err := blocklist.IsFriend("alice", "nobody"); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("IsFriend(unknown) = %v, want %v", err, impl.ErrPlayerUnknown)
	}
	if _, err := blocklist.IsBlocked("alice", "nobody"); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("IsBlocked(unknown) = %v, want %v", err, impl.ErrPlayerUnknown)
	}
	if _, err := blocklist.FriendsOf("nobody", 10); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("FriendsOf(unknown) = %v, want %v", err, impl.ErrPlayerUnknown)
	}
	if _, err := blocklist.Blocking("nobody", 10); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("Blocking(unknown) = %v, want %v", err, impl.ErrPlayerUnknown)
	}
	if _, err := blocklist.BlockedBy("nobody", 10); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("BlockedBy(unknown) = %v, want %v", err, impl.ErrPlayerUnknown)
	}
	if _, err := blocklist.PlayerReport("nobody"); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("PlayerReport(unknown) = %v, want %v", err, impl.ErrPlayerUnknown)
	}
	if _, err := blocklist.RelationOf("nobody", "alice"); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("RelationOf(unknown) = %v, want %v", err, impl.ErrPlayerUnknown)
	}
	friends, err := blocklist.FriendsOf("alice", 0)
	if err != nil {
		t.Fatalf("FriendsOf(0) failed: %v", err)
	}
	if len(friends) != 0 {
		t.Fatalf("FriendsOf(0) = %+v, want an empty list", friends)
	}
	blocking, err := blocklist.Blocking("alice", 0)
	if err != nil {
		t.Fatalf("Blocking(0) failed: %v", err)
	}
	if len(blocking) != 0 {
		t.Fatalf("Blocking(0) = %+v, want an empty list", blocking)
	}
	blockedBy, err := blocklist.BlockedBy("alice", 0)
	if err != nil {
		t.Fatalf("BlockedBy(0) failed: %v", err)
	}
	if len(blockedBy) != 0 {
		t.Fatalf("BlockedBy(0) = %+v, want an empty list", blockedBy)
	}
}

func TestBlocklistPlayerCapacityAndRetireFrees(t *testing.T) {
	cfg := blocklistTestConfig()
	cfg.MaxPlayers = 4
	blocklist := impl.NewFriendBlocklist(cfg)
	mustAddFriend(t, blocklist, "player-1", "player-2")
	mustAddFriend(t, blocklist, "player-3", "player-4")

	if _, err := blocklist.AddFriend("player-5", "player-1"); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("AddFriend(over player capacity) = %v, want %v", err, impl.ErrCapacity)
	}
	retired, err := blocklist.RetirePlayer("player-1")
	if err != nil {
		t.Fatalf("RetirePlayer(player-1) failed: %v", err)
	}
	wantRetired := impl.PlayerStamp{PlayerID: "player-1", Friends: 1, Relations: 1}
	if retired != wantRetired {
		t.Fatalf("RetirePlayer(player-1) = %+v, want %+v", retired, wantRetired)
	}
	if got := blocklist.PlayerCount(); got != 3 {
		t.Fatalf("PlayerCount() after retire = %d, want 3", got)
	}
	joined := mustAddFriend(t, blocklist, "player-5", "player-2")
	if joined.Sequence != 3 {
		t.Fatalf("AddFriend(player-5, player-2) = %+v, want the freed player slot", joined)
	}
	if got := blocklist.PlayerCount(); got != 4 {
		t.Fatalf("PlayerCount() = %d, want 4", got)
	}
	stats := blocklist.Stats()
	if stats.Retires != 1 || stats.FriendRejects != 1 || stats.Friendships != 2 {
		t.Fatalf("stats = %+v, want one retirement and two live friendships", stats)
	}
}

func TestBlocklistRelationCapacityAndRetireFrees(t *testing.T) {
	cfg := blocklistTestConfig()
	cfg.MaxRelations = 3
	blocklist := impl.NewFriendBlocklist(cfg)
	mustAddFriend(t, blocklist, "player-1", "player-2")
	mustAddFriend(t, blocklist, "player-3", "player-4")
	mustAddFriend(t, blocklist, "player-5", "player-6")

	if _, err := blocklist.AddFriend("player-1", "player-3"); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("AddFriend(over relation capacity) = %v, want %v", err, impl.ErrCapacity)
	}
	if _, err := blocklist.RemoveFriend("player-1", "player-2"); err != nil {
		t.Fatalf("RemoveFriend(player-1, player-2) failed: %v", err)
	}
	mustAddFriend(t, blocklist, "player-1", "player-3")
	if got := blocklist.RelationCount(); got != 3 {
		t.Fatalf("RelationCount() = %d, want 3", got)
	}
	if _, err := blocklist.RetirePlayer("player-3"); err != nil {
		t.Fatalf("RetirePlayer(player-3) failed: %v", err)
	}
	if got := blocklist.RelationCount(); got != 1 {
		t.Fatalf("RelationCount() after retire = %d, want 1", got)
	}
	mustAddFriend(t, blocklist, "player-7", "player-8")
	if got := blocklist.RelationCount(); got != 2 {
		t.Fatalf("RelationCount() = %d, want 2 after the retired relations are gone", got)
	}
	stats := blocklist.Stats()
	if stats.FriendRejects != 1 || stats.Friendships != 2 || stats.Retires != 1 {
		t.Fatalf("stats = %+v, want one capacity reject and one retirement", stats)
	}
}

func TestBlocklistSnapshotRestoreKeepsRelations(t *testing.T) {
	blocklist := impl.NewFriendBlocklist(blocklistTestConfig())
	mustAddFriend(t, blocklist, "alice", "bob")
	mustAddFriend(t, blocklist, "carol", "dave")
	mustBlockPlayer(t, blocklist, "alice", "carol")

	snapshot, err := blocklist.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}
	mustAddFriend(t, blocklist, "erin", "frank")
	mustBlockPlayer(t, blocklist, "bob", "dave")
	if _, err := blocklist.RotateIndex(); err != nil {
		t.Fatalf("RotateIndex() failed: %v", err)
	}

	if err := blocklist.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := blocklist.Generation(); got != 1 {
		t.Fatalf("Generation() after restore = %d, want 1", got)
	}
	if got := blocklist.PlayerCount(); got != 4 {
		t.Fatalf("PlayerCount() after restore = %d, want 4", got)
	}
	if got := blocklist.FriendshipCount(); got != 2 {
		t.Fatalf("FriendshipCount() after restore = %d, want 2", got)
	}
	if got := blocklist.BlockCount(); got != 1 {
		t.Fatalf("BlockCount() after restore = %d, want 1", got)
	}
	friend, err := blocklist.IsFriend("alice", "bob")
	if err != nil {
		t.Fatalf("IsFriend(alice, bob) failed: %v", err)
	}
	if !friend {
		t.Fatalf("IsFriend(alice, bob) = false, want the restored friendship")
	}
	blocked, err := blocklist.IsBlocked("alice", "carol")
	if err != nil {
		t.Fatalf("IsBlocked(alice, carol) failed: %v", err)
	}
	if !blocked {
		t.Fatalf("IsBlocked(alice, carol) = false, want the restored block")
	}
	blocked, err = blocklist.IsBlocked("bob", "dave")
	if err != nil {
		t.Fatalf("IsBlocked(bob, dave) failed: %v", err)
	}
	if blocked {
		t.Fatalf("IsBlocked(bob, dave) = true, want the later block to be gone")
	}
	if _, err := blocklist.PlayerReport("erin"); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("PlayerReport(erin) after restore = %v, want %v", err, impl.ErrPlayerUnknown)
	}
	reblocked := mustBlockPlayer(t, blocklist, "bob", "dave")
	if reblocked.Sequence != 2 {
		t.Fatalf("BlockPlayer(bob, dave) after restore = %+v, want the restored sequence to continue", reblocked)
	}
	if stats := blocklist.Stats(); stats.Restores != 1 || stats.BlocksAdded != 2 {
		t.Fatalf("stats = %+v, want one restore and continued blocks", stats)
	}
	if err := blocklist.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if got := blocklist.Generation(); got != 1 {
		t.Fatalf("Generation() after broken restore = %d, want the previous state kept", got)
	}
	blocked, err = blocklist.IsBlocked("bob", "dave")
	if err != nil {
		t.Fatalf("IsBlocked(bob, dave) failed: %v", err)
	}
	if !blocked {
		t.Fatalf("IsBlocked(bob, dave) = false after broken restore, want the previous block kept")
	}
}

func TestBlocklistConcurrentDistinctBlocks(t *testing.T) {
	cfg := blocklistTestConfig()
	cfg.MaxPlayers = 64
	cfg.MaxRelations = 96
	cfg.MaxBlocksPerPlayer = 8
	blocklist := impl.NewFriendBlocklist(cfg)

	const workers = 20
	for i := 0; i < workers; i++ {
		mustAddFriend(t, blocklist,
			fmt.Sprintf("player-%02d", i*2),
			fmt.Sprintf("player-%02d", i*2+1),
		)
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := blocklist.BlockPlayer(impl.BlockSeed{
				BlockerID: fmt.Sprintf("player-%02d", i),
				BlockedID: fmt.Sprintf("player-%02d", workers+i),
			})
			if err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent distinct block failed: %v", err)
	}

	stats := blocklist.Stats()
	if stats.BlocksAdded != workers || stats.Blocks != workers || stats.Friendships != workers {
		t.Fatalf("stats = %+v, want %d independent blocks over %d friendships", stats, workers, workers)
	}
	if got := blocklist.RelationCount(); got != workers*2 {
		t.Fatalf("RelationCount() = %d, want %d", got, workers*2)
	}
	for i := 0; i < workers; i++ {
		blocked, err := blocklist.IsBlocked(fmt.Sprintf("player-%02d", i), fmt.Sprintf("player-%02d", workers+i))
		if err != nil {
			t.Fatalf("IsBlocked(player-%02d) failed: %v", i, err)
		}
		if !blocked {
			t.Fatalf("IsBlocked(player-%02d) = false, want its own block", i)
		}
		report, err := blocklist.PlayerReport(fmt.Sprintf("player-%02d", workers+i))
		if err != nil {
			t.Fatalf("PlayerReport(player-%02d) failed: %v", workers+i, err)
		}
		if report.BlockedBy != 1 || report.Relations != 1 {
			t.Fatalf("PlayerReport(player-%02d) = %+v, want one incoming block", workers+i, report)
		}
	}
}
