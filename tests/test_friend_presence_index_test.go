package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch68-go-game-friend-presence-index"
)

func presenceTestConfig() impl.Config {
	return impl.Config{
		SessionTTL:   5,
		MaxPlayers:   32,
		MaxFriends:   16,
		BucketSpan:   1,
		MaxBuckets:   64,
		CompactBatch: 4,
	}
}

func mustOpenPresenceSession(t *testing.T, index *impl.FriendPresenceIndex, playerID, sessionID string) impl.OnlineResult {
	t.Helper()
	result, err := index.OpenSession(playerID, sessionID)
	if err != nil {
		t.Fatalf("OpenSession(%q, %q) failed: %v", playerID, sessionID, err)
	}
	return result
}

func mustAddPresenceFriend(t *testing.T, index *impl.FriendPresenceIndex, playerID, friendID string) impl.FriendshipStamp {
	t.Helper()
	stamp, err := index.AddFriend(playerID, friendID)
	if err != nil {
		t.Fatalf("AddFriend(%q, %q) failed: %v", playerID, friendID, err)
	}
	return stamp
}

func TestPresenceConfigDefaultsAndInitialClock(t *testing.T) {
	index := impl.NewFriendPresenceIndex(impl.Config{})
	want := impl.Config{
		SessionTTL:   impl.DefaultSessionTTL,
		MaxPlayers:   impl.DefaultMaxPlayers,
		MaxFriends:   impl.DefaultMaxFriends,
		BucketSpan:   impl.DefaultBucketSpan,
		MaxBuckets:   impl.DefaultMaxBuckets,
		CompactBatch: impl.DefaultCompactBatch,
	}
	if got := index.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := index.Clock(); got != 0 {
		t.Fatalf("Clock() = %d, want 0 for a fresh index", got)
	}
	if got := index.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1 for a fresh index", got)
	}
	if err := index.Configure(presenceTestConfig()); err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
}

func TestPresenceConfigureRejectsInvalidBounds(t *testing.T) {
	index := impl.NewFriendPresenceIndex(presenceTestConfig())
	bad := presenceTestConfig()
	bad.SessionTTL = 0
	if err := index.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(zero ttl) = %v, want %v", err, impl.ErrBadConfig)
	}
	bad = presenceTestConfig()
	bad.MaxFriends = impl.MaxFriendsLimit + 1
	if err := index.Configure(bad); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("Configure(oversized friends) = %v, want %v", err, impl.ErrBadConfig)
	}
}

func TestPresenceConstructorClipsOutsideBounds(t *testing.T) {
	index := impl.NewFriendPresenceIndex(impl.Config{
		SessionTTL:   impl.MaxSessionTTLLimit + 1,
		MaxPlayers:   impl.MaxPlayersLimit + 1,
		MaxFriends:   impl.MaxFriendsLimit + 1,
		BucketSpan:   impl.MaxBucketSpanLimit + 1,
		MaxBuckets:   impl.MaxBucketsLimit + 1,
		CompactBatch: impl.MaxCompactBatch + 1,
	})
	want := impl.Config{
		SessionTTL:   impl.MaxSessionTTLLimit,
		MaxPlayers:   impl.MaxPlayersLimit,
		MaxFriends:   impl.MaxFriendsLimit,
		BucketSpan:   impl.MaxBucketSpanLimit,
		MaxBuckets:   impl.MaxBucketsLimit,
		CompactBatch: impl.MaxCompactBatch,
	}
	if got := index.Config(); got != want {
		t.Fatalf("Config() = %+v, want clipped %+v", got, want)
	}
	result, err := index.OpenSession("player-1", "session-1")
	if err != nil {
		t.Fatalf("OpenSession() failed: %v", err)
	}
	wantResult := impl.OnlineResult{
		PlayerID:      "player-1",
		SessionID:     "session-1",
		OnlineFriends: 0,
		ExpiresAt:     impl.MaxSessionTTLLimit,
		Order:         1,
		Generation:    1,
	}
	if result != wantResult {
		t.Fatalf("OpenSession() = %+v, want %+v", result, wantResult)
	}
	stats := index.Stats()
	if stats.Opened != 1 || stats.Players != 1 || stats.Online != 1 || stats.Sessions != 1 {
		t.Fatalf("stats = %+v, want one online player with one session", stats)
	}
}

func TestPresenceOpenSessionMarksOnline(t *testing.T) {
	index := impl.NewFriendPresenceIndex(presenceTestConfig())
	result := mustOpenPresenceSession(t, index, "player-1", "session-1")
	want := impl.OnlineResult{
		PlayerID:      "player-1",
		SessionID:     "session-1",
		OnlineFriends: 0,
		ExpiresAt:     5,
		Order:         1,
		Generation:    1,
	}
	if result != want {
		t.Fatalf("OpenSession() = %+v, want %+v", result, want)
	}
	status, err := index.Status("player-1")
	if err != nil {
		t.Fatalf("Status() failed: %v", err)
	}
	wantStatus := impl.PlayerStamp{
		PlayerID:      "player-1",
		Online:        true,
		SessionID:     "session-1",
		Since:         0,
		ExpiresAt:     5,
		Friends:       0,
		OnlineFriends: 0,
		Sessions:      1,
	}
	if status != wantStatus {
		t.Fatalf("Status() = %+v, want %+v", status, wantStatus)
	}
	session, err := index.SessionOf("player-1")
	if err != nil {
		t.Fatalf("SessionOf() failed: %v", err)
	}
	wantSession := impl.SessionStamp{
		SessionID: "session-1",
		PlayerID:  "player-1",
		OpenedAt:  0,
		ExpiresAt: 5,
		Sequence:  1,
		Active:    true,
	}
	if session != wantSession {
		t.Fatalf("SessionOf() = %+v, want %+v", session, wantSession)
	}
	if _, err := index.OpenSession("player-1", "session-2"); !errors.Is(err, impl.ErrAlreadyOnline) {
		t.Fatalf("OpenSession(second) = %v, want %v", err, impl.ErrAlreadyOnline)
	}
	closed, err := index.CloseSession("player-1", "session-1")
	if err != nil {
		t.Fatalf("CloseSession() failed: %v", err)
	}
	wantClosed := impl.OfflineResult{PlayerID: "player-1", SessionID: "session-1", OnlineFriends: 0, Clock: 0, Generation: 1}
	if closed != wantClosed {
		t.Fatalf("CloseSession() = %+v, want %+v", closed, wantClosed)
	}
	status, err = index.Status("player-1")
	if err != nil {
		t.Fatalf("Status() after close failed: %v", err)
	}
	if status.Online || status.SessionID != "" || status.ExpiresAt != 0 {
		t.Fatalf("status = %+v, want the player offline", status)
	}
	again := mustOpenPresenceSession(t, index, "player-1", "session-2")
	if again.Order != 2 {
		t.Fatalf("reopened session = %+v, want order two", again)
	}
	stats := index.Stats()
	if stats.Opened != 2 || stats.Offlines != 1 || stats.Online != 1 || stats.Players != 1 {
		t.Fatalf("stats = %+v, want two opens and one close", stats)
	}
}

func TestPresenceAddFriendIsMutual(t *testing.T) {
	index := impl.NewFriendPresenceIndex(presenceTestConfig())
	first := mustAddPresenceFriend(t, index, "player-a", "player-b")
	wantFirst := impl.FriendshipStamp{PlayerID: "player-a", FriendID: "player-b", Friends: 1, Sequence: 1}
	if first != wantFirst {
		t.Fatalf("AddFriend() = %+v, want %+v", first, wantFirst)
	}
	second := mustAddPresenceFriend(t, index, "player-a", "player-c")
	wantSecond := impl.FriendshipStamp{PlayerID: "player-a", FriendID: "player-c", Friends: 2, Sequence: 2}
	if second != wantSecond {
		t.Fatalf("second AddFriend() = %+v, want %+v", second, wantSecond)
	}
	status, err := index.Status("player-b")
	if err != nil {
		t.Fatalf("Status(player-b) failed: %v", err)
	}
	if status.Friends != 1 || status.OnlineFriends != 0 || status.Online {
		t.Fatalf("status = %+v, want one offline friend", status)
	}
	friends, err := index.FriendsOf("player-a", 10)
	if err != nil {
		t.Fatalf("FriendsOf() failed: %v", err)
	}
	wantFriends := []impl.FriendPresence{
		{PlayerID: "player-b", Online: false, SessionID: "", Since: 0},
		{PlayerID: "player-c", Online: false, SessionID: "", Since: 0},
	}
	if !reflect.DeepEqual(friends, wantFriends) {
		t.Fatalf("FriendsOf() = %+v, want %+v", friends, wantFriends)
	}
	ok, err := index.AreFriends("player-a", "player-b")
	if err != nil || !ok {
		t.Fatalf("AreFriends(a,b) = %v/%v, want true", ok, err)
	}
	ok, err = index.AreFriends("player-b", "player-a")
	if err != nil || !ok {
		t.Fatalf("AreFriends(b,a) = %v/%v, want true", ok, err)
	}
	ok, err = index.AreFriends("player-b", "player-c")
	if err != nil || ok {
		t.Fatalf("AreFriends(b,c) = %v/%v, want false", ok, err)
	}
	stats := index.Stats()
	if stats.FriendAdds != 2 || stats.Friends != 2 || stats.Players != 3 {
		t.Fatalf("stats = %+v, want two friendships among three players", stats)
	}
}

func TestPresenceHeartbeatExtendsSession(t *testing.T) {
	index := impl.NewFriendPresenceIndex(presenceTestConfig())
	mustOpenPresenceSession(t, index, "player-1", "session-1")
	if _, err := index.Advance(2); err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}
	beat, err := index.Heartbeat("player-1")
	if err != nil {
		t.Fatalf("Heartbeat() failed: %v", err)
	}
	want := impl.OnlineResult{
		PlayerID:      "player-1",
		SessionID:     "session-1",
		OnlineFriends: 0,
		ExpiresAt:     7,
		Order:         1,
		Generation:    1,
	}
	if beat != want {
		t.Fatalf("Heartbeat() = %+v, want %+v", beat, want)
	}
	early, err := index.Advance(5)
	if err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if early.Expired != 0 {
		t.Fatalf("Advance(5) = %+v, want the extended session still active", early)
	}
	due, err := index.Advance(7)
	if err != nil {
		t.Fatalf("Advance(7) failed: %v", err)
	}
	if due.Expired != 1 || due.Clock != 7 {
		t.Fatalf("Advance(7) = %+v, want one expired session", due)
	}
	status, err := index.Status("player-1")
	if err != nil {
		t.Fatalf("Status() failed: %v", err)
	}
	if status.Online || status.SessionID != "" {
		t.Fatalf("status = %+v, want the player offline", status)
	}
	stats := index.Stats()
	if stats.Heartbeats != 1 || stats.Expired != 1 {
		t.Fatalf("stats = %+v, want one heartbeat and one expiry", stats)
	}
}

func TestPresenceAdvanceExpiresSessions(t *testing.T) {
	index := impl.NewFriendPresenceIndex(presenceTestConfig())
	mustOpenPresenceSession(t, index, "player-1", "session-1")
	mustOpenPresenceSession(t, index, "player-2", "session-2")

	upcoming, err := index.UpcomingExpiries(10)
	if err != nil {
		t.Fatalf("UpcomingExpiries() failed: %v", err)
	}
	wantUpcoming := []impl.SessionDue{
		{SessionID: "session-1", PlayerID: "player-1", ExpiresAt: 5, Sequence: 1},
		{SessionID: "session-2", PlayerID: "player-2", ExpiresAt: 5, Sequence: 2},
	}
	if !reflect.DeepEqual(upcoming, wantUpcoming) {
		t.Fatalf("UpcomingExpiries() = %+v, want %+v", upcoming, wantUpcoming)
	}
	next, err := index.NextExpiry()
	if err != nil {
		t.Fatalf("NextExpiry() failed: %v", err)
	}
	if next.SessionID != "session-1" || next.ExpiresAt != 5 {
		t.Fatalf("NextExpiry() = %+v, want session-1 at tick 5", next)
	}
	early, err := index.Advance(2)
	if err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}
	if early.Clock != 2 || early.Expired != 0 || early.Buckets != 0 {
		t.Fatalf("Advance(2) = %+v, want no expiry", early)
	}
	due, err := index.Advance(5)
	if err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if due.Clock != 5 || due.Expired != 2 || due.Buckets != 1 {
		t.Fatalf("Advance(5) = %+v, want two expired sessions from one bucket", due)
	}
	for _, playerID := range []string{"player-1", "player-2"} {
		status, err := index.Status(playerID)
		if err != nil {
			t.Fatalf("Status(%q) failed: %v", playerID, err)
		}
		if status.Online || status.SessionID != "" {
			t.Fatalf("status = %+v, want %q offline", status, playerID)
		}
	}
	if count := index.OnlineCount(); count != 0 {
		t.Fatalf("OnlineCount() = %d, want 0", count)
	}
	if _, err := index.NextExpiry(); !errors.Is(err, impl.ErrNoExpiry) {
		t.Fatalf("NextExpiry() = %v, want %v", err, impl.ErrNoExpiry)
	}
	if stats := index.Stats(); stats.Expired != 2 || stats.Online != 0 || stats.Sessions != 0 {
		t.Fatalf("stats = %+v, want two expiries", stats)
	}
}

func TestPresenceOnlineFriendsFollowSessions(t *testing.T) {
	index := impl.NewFriendPresenceIndex(presenceTestConfig())
	mustOpenPresenceSession(t, index, "player-a", "session-a")
	mustOpenPresenceSession(t, index, "player-b", "session-b")
	mustOpenPresenceSession(t, index, "player-c", "session-c")
	mustAddPresenceFriend(t, index, "player-a", "player-b")
	mustAddPresenceFriend(t, index, "player-a", "player-c")

	online, err := index.OnlineFriends("player-a", 10)
	if err != nil {
		t.Fatalf("OnlineFriends() failed: %v", err)
	}
	want := []impl.FriendPresence{
		{PlayerID: "player-b", Online: true, SessionID: "session-b", Since: 0},
		{PlayerID: "player-c", Online: true, SessionID: "session-c", Since: 0},
	}
	if !reflect.DeepEqual(online, want) {
		t.Fatalf("OnlineFriends() = %+v, want %+v", online, want)
	}
	count, err := index.CountOnlineFriends("player-a")
	if err != nil || count != 2 {
		t.Fatalf("CountOnlineFriends() = %d/%v, want 2", count, err)
	}
	all, err := index.FriendsOf("player-a", 10)
	if err != nil {
		t.Fatalf("FriendsOf() failed: %v", err)
	}
	if !reflect.DeepEqual(all, want) {
		t.Fatalf("FriendsOf() = %+v, want the same online rows", all)
	}
	if _, err := index.CloseSession("player-b", "session-b"); err != nil {
		t.Fatalf("CloseSession(player-b) failed: %v", err)
	}
	online, err = index.OnlineFriends("player-a", 10)
	if err != nil {
		t.Fatalf("OnlineFriends() after close failed: %v", err)
	}
	wantRemaining := []impl.FriendPresence{{PlayerID: "player-c", Online: true, SessionID: "session-c", Since: 0}}
	if !reflect.DeepEqual(online, wantRemaining) {
		t.Fatalf("OnlineFriends() = %+v, want %+v", online, wantRemaining)
	}
	count, err = index.CountOnlineFriends("player-a")
	if err != nil || count != 1 {
		t.Fatalf("CountOnlineFriends() = %d/%v, want 1", count, err)
	}
	status, err := index.Status("player-b")
	if err != nil {
		t.Fatalf("Status(player-b) failed: %v", err)
	}
	if status.OnlineFriends != 0 || status.Friends != 1 {
		t.Fatalf("status = %+v, want an offline friend of one", status)
	}
}

func TestPresenceOpenRejectsBadSessions(t *testing.T) {
	index := impl.NewFriendPresenceIndex(presenceTestConfig())
	if _, err := index.OpenSession("BAD ID", "session-1"); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("OpenSession(bad player) = %v, want %v", err, impl.ErrInvalidPlayer)
	}
	if _, err := index.OpenSession("player-1", ""); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("OpenSession(empty session) = %v, want %v", err, impl.ErrInvalidSession)
	}
	mustOpenPresenceSession(t, index, "player-1", "session-1")
	if _, err := index.OpenSession("player-1", "session-2"); !errors.Is(err, impl.ErrAlreadyOnline) {
		t.Fatalf("OpenSession(online player) = %v, want %v", err, impl.ErrAlreadyOnline)
	}
	if _, err := index.OpenSession("player-2", "session-1"); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("OpenSession(reused session) = %v, want %v", err, impl.ErrSessionExists)
	}
	stats := index.Stats()
	if stats.Opened != 1 || stats.OpenRejects != 4 || stats.Online != 1 {
		t.Fatalf("stats = %+v, want one open and four rejects", stats)
	}
}

func TestPresenceAddFriendRejectsBadPairs(t *testing.T) {
	index := impl.NewFriendPresenceIndex(presenceTestConfig())
	if _, err := index.AddFriend("player-a", "player-a"); !errors.Is(err, impl.ErrSelfFriend) {
		t.Fatalf("AddFriend(self) = %v, want %v", err, impl.ErrSelfFriend)
	}
	mustAddPresenceFriend(t, index, "player-a", "player-b")
	if _, err := index.AddFriend("player-a", "player-b"); !errors.Is(err, impl.ErrFriendExists) {
		t.Fatalf("AddFriend(duplicate) = %v, want %v", err, impl.ErrFriendExists)
	}
	if _, err := index.AddFriend("player-b", "player-a"); !errors.Is(err, impl.ErrFriendExists) {
		t.Fatalf("AddFriend(reversed) = %v, want %v", err, impl.ErrFriendExists)
	}
	if _, err := index.AddFriend("player-a", "BAD ID"); !errors.Is(err, impl.ErrInvalidFriend) {
		t.Fatalf("AddFriend(bad friend) = %v, want %v", err, impl.ErrInvalidFriend)
	}
	if _, err := index.AddFriend("", "player-x"); !errors.Is(err, impl.ErrInvalidPlayer) {
		t.Fatalf("AddFriend(empty player) = %v, want %v", err, impl.ErrInvalidPlayer)
	}
	stats := index.Stats()
	if stats.FriendAdds != 1 || stats.FriendRejects != 5 || stats.Friends != 1 {
		t.Fatalf("stats = %+v, want one friendship and five rejects", stats)
	}
}

func TestPresenceAdvanceRejectsClockRegression(t *testing.T) {
	index := impl.NewFriendPresenceIndex(presenceTestConfig())
	mustOpenPresenceSession(t, index, "player-1", "session-1")
	if _, err := index.Advance(5); err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if _, err := index.Advance(3); !errors.Is(err, impl.ErrClockRegression) {
		t.Fatalf("Advance(3) = %v, want %v", err, impl.ErrClockRegression)
	}
	if got := index.Clock(); got != 5 {
		t.Fatalf("Clock() = %d, want the rejected advance to keep tick 5", got)
	}
	if stats := index.Stats(); stats.Expired != 1 || stats.Clock != 5 {
		t.Fatalf("stats = %+v, want one accepted advance", stats)
	}
}

func TestPresenceCapacityRejectsAndRetireFrees(t *testing.T) {
	cfg := presenceTestConfig()
	cfg.MaxPlayers = 3
	index := impl.NewFriendPresenceIndex(cfg)
	mustOpenPresenceSession(t, index, "player-1", "session-1")
	mustOpenPresenceSession(t, index, "player-2", "session-2")
	mustOpenPresenceSession(t, index, "player-3", "session-3")
	mustAddPresenceFriend(t, index, "player-1", "player-2")

	if _, err := index.OpenSession("player-4", "session-4"); !errors.Is(err, impl.ErrCapacity) {
		t.Fatalf("OpenSession(over capacity) = %v, want %v", err, impl.ErrCapacity)
	}
	stamp, err := index.Retire("player-1")
	if err != nil {
		t.Fatalf("Retire() failed: %v", err)
	}
	want := impl.PlayerStamp{
		PlayerID:      "player-1",
		Online:        true,
		SessionID:     "session-1",
		Since:         0,
		ExpiresAt:     5,
		Friends:       1,
		OnlineFriends: 1,
		Sessions:      1,
	}
	if stamp != want {
		t.Fatalf("Retire() = %+v, want %+v", stamp, want)
	}
	if _, err := index.Status("player-1"); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("Status(retired) = %v, want %v", err, impl.ErrPlayerUnknown)
	}
	status, err := index.Status("player-2")
	if err != nil {
		t.Fatalf("Status(player-2) failed: %v", err)
	}
	if status.Friends != 0 || status.OnlineFriends != 0 || !status.Online {
		t.Fatalf("status = %+v, want player-2 online without friends", status)
	}
	fourth := mustOpenPresenceSession(t, index, "player-4", "session-4")
	if fourth.Order != 4 {
		t.Fatalf("fourth session = %+v, want order four", fourth)
	}
	if got := index.Capacity(); got != 3 {
		t.Fatalf("Capacity() = %d, want 3", got)
	}
	if count := index.PlayerCount(); count != 3 {
		t.Fatalf("PlayerCount() = %d, want 3", count)
	}
	stats := index.Stats()
	if stats.Retired != 1 || stats.Players != 3 || stats.Online != 3 {
		t.Fatalf("stats = %+v, want one retirement and three online players", stats)
	}
}

func TestPresenceFriendLimitRejectsAdd(t *testing.T) {
	cfg := presenceTestConfig()
	cfg.MaxFriends = 2
	index := impl.NewFriendPresenceIndex(cfg)
	mustAddPresenceFriend(t, index, "player-a", "player-b")
	mustAddPresenceFriend(t, index, "player-a", "player-c")

	if _, err := index.AddFriend("player-a", "player-d"); !errors.Is(err, impl.ErrFriendLimit) {
		t.Fatalf("AddFriend(over limit) = %v, want %v", err, impl.ErrFriendLimit)
	}
	mustAddPresenceFriend(t, index, "player-b", "player-c")
	batch, err := index.AddFriendBatch([]impl.FriendSeed{
		{PlayerID: "player-c", FriendID: "player-d"},
		{PlayerID: "player-c", FriendID: "player-e"},
	})
	if !errors.Is(err, impl.ErrFriendLimit) {
		t.Fatalf("AddFriendBatch(over limit) = %v, want %v", err, impl.ErrFriendLimit)
	}
	if batch.Added != 0 {
		t.Fatalf("AddFriendBatch(over limit) = %+v, want nothing added", batch)
	}
	if _, err := index.Status("player-d"); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("Status(player-d) = %v, want %v after the rejected batch", err, impl.ErrPlayerUnknown)
	}
	stats := index.Stats()
	if stats.FriendAdds != 3 || stats.FriendRejects != 2 || stats.Friends != 3 {
		t.Fatalf("stats = %+v, want three friendships and two rejects", stats)
	}
}

func TestPresenceSnapshotRestoreKeepsSessions(t *testing.T) {
	index := impl.NewFriendPresenceIndex(presenceTestConfig())
	mustOpenPresenceSession(t, index, "player-1", "session-1")
	mustOpenPresenceSession(t, index, "player-2", "session-2")
	mustAddPresenceFriend(t, index, "player-1", "player-2")

	snapshot, err := index.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}
	if _, err := index.CloseSession("player-1", "session-1"); err != nil {
		t.Fatalf("CloseSession() failed: %v", err)
	}
	mustOpenPresenceSession(t, index, "player-3", "session-3")
	if _, err := index.Retire("player-2"); err != nil {
		t.Fatalf("Retire(player-2) failed: %v", err)
	}

	if err := index.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := index.Clock(); got != 0 {
		t.Fatalf("Clock() after restore = %d, want 0", got)
	}
	if count := index.OnlineCount(); count != 2 {
		t.Fatalf("OnlineCount() after restore = %d, want 2", count)
	}
	status, err := index.Status("player-1")
	if err != nil {
		t.Fatalf("Status(player-1) failed: %v", err)
	}
	if !status.Online || status.SessionID != "session-1" || status.ExpiresAt != 5 {
		t.Fatalf("status = %+v, want the restored session", status)
	}
	status, err = index.Status("player-2")
	if err != nil {
		t.Fatalf("Status(player-2) failed: %v", err)
	}
	if !status.Online || status.Friends != 1 {
		t.Fatalf("status = %+v, want the restored friendship", status)
	}
	if _, err := index.Status("player-3"); !errors.Is(err, impl.ErrPlayerUnknown) {
		t.Fatalf("Status(player-3) after restore = %v, want unknown", err)
	}
	friends, err := index.FriendsOf("player-1", 10)
	if err != nil {
		t.Fatalf("FriendsOf() failed: %v", err)
	}
	wantFriends := []impl.FriendPresence{{PlayerID: "player-2", Online: true, SessionID: "session-2", Since: 0}}
	if !reflect.DeepEqual(friends, wantFriends) {
		t.Fatalf("FriendsOf() = %+v, want %+v", friends, wantFriends)
	}
	if _, err := index.Advance(5); err != nil {
		t.Fatalf("Advance(5) after restore failed: %v", err)
	}
	stats := index.Stats()
	if stats.Restores != 1 || stats.Expired != 2 || stats.Online != 0 {
		t.Fatalf("stats = %+v, want one restore and two expiries", stats)
	}
	if err := index.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if got := index.Clock(); got != 5 {
		t.Fatalf("Clock() after broken restore = %d, want the previous state kept", got)
	}
}

func TestPresenceConcurrentDistinctOpens(t *testing.T) {
	cfg := presenceTestConfig()
	cfg.MaxPlayers = 100
	index := impl.NewFriendPresenceIndex(cfg)

	const workers = 32
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := index.OpenSession(
				fmt.Sprintf("player-%02d", i),
				fmt.Sprintf("session-%02d", i),
			); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent distinct open failed: %v", err)
	}

	stats := index.Stats()
	if stats.Opened != workers || stats.Online != workers || stats.Sessions != workers || stats.Players != workers {
		t.Fatalf("stats = %+v, want %d independent sessions", stats, workers)
	}
	for i := 0; i < workers; i++ {
		status, err := index.Status(fmt.Sprintf("player-%02d", i))
		if err != nil {
			t.Fatalf("Status(player-%02d) failed: %v", i, err)
		}
		if !status.Online || status.SessionID != fmt.Sprintf("session-%02d", i) {
			t.Fatalf("status = %+v, want its own session", status)
		}
	}
}
