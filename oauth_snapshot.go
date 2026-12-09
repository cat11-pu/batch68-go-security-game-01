package task

import (
	"bytes"
	"container/list"
	"encoding/json"
	"io"
	"sort"
	"time"
)

const (
	oauthSnapshotMagic   = "gsb/batch68-go-safety-auth-18/sasl-oauthbearer-binding"
	oauthSnapshotVersion = 1
)

type snapshotDocument struct {
	Magic        string               `json:"magic"`
	Version      int                  `json:"version"`
	SavedAt      time.Time            `json:"savedAt"`
	Now          time.Time            `json:"now"`
	Generation   uint64               `json:"generation"`
	Config       OauthConfig          `json:"config"`
	Stats        OauthStats           `json:"stats"`
	CacheStats   CacheStats           `json:"cacheStats"`
	Connections  []snapshotConnection `json:"connections"`
	Mappings     []snapshotMapping    `json:"mappings"`
	CacheEntries []snapshotCacheEntry `json:"cacheEntries"`
}

type snapshotConnection struct {
	ID         string    `json:"id"`
	State      AuthState `json:"state"`
	AuthzID    string    `json:"authzId"`
	Subject    string    `json:"subject"`
	Audience   string    `json:"audience"`
	Scheme     string    `json:"scheme"`
	Host       string    `json:"host"`
	Port       int       `json:"port"`
	Challenges int       `json:"challenges"`
}

type snapshotMapping struct {
	AuthzID string   `json:"authzId"`
	Subject string   `json:"subject"`
	Scopes  []string `json:"scopes"`
}

type snapshotCacheEntry struct {
	Key       string     `json:"key"`
	Facts     TokenFacts `json:"facts"`
	ExpiresAt time.Time  `json:"expiresAt"`
}

// Snapshot exports connection states, bindings, mappings and the cache
// generation. Negative cache entries are intentionally omitted.
func (s *SaslOauthbearerBinding) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLocked()
	now := s.nowLocked()
	s.pruneExpiredCacheLocked(now)

	doc := snapshotDocument{
		Magic:        oauthSnapshotMagic,
		Version:      oauthSnapshotVersion,
		SavedAt:      time.Now().UTC(),
		Now:          now,
		Generation:   s.generation,
		Config:       s.cfg,
		Stats:        s.stats,
		CacheStats:   CacheStats{Hits: s.cacheStats.Hits, Misses: s.cacheStats.Misses},
		Connections:  make([]snapshotConnection, 0, len(s.connections)),
		Mappings:     make([]snapshotMapping, 0, len(s.mappings)),
		CacheEntries: make([]snapshotCacheEntry, 0, len(s.cache)),
	}

	connectionIDs := make([]string, 0, len(s.connections))
	for id := range s.connections {
		connectionIDs = append(connectionIDs, id)
	}
	sort.Strings(connectionIDs)
	for _, id := range connectionIDs {
		conn := s.connections[id]
		doc.Connections = append(doc.Connections, snapshotConnection{
			ID: conn.id, State: conn.state, AuthzID: conn.authzID, Subject: conn.subject,
			Audience: conn.audience, Scheme: conn.scheme, Host: conn.host, Port: conn.port,
			Challenges: conn.challenges,
		})
	}

	mappingIDs := make([]string, 0, len(s.mappings))
	for authzID := range s.mappings {
		mappingIDs = append(mappingIDs, authzID)
	}
	sort.Strings(mappingIDs)
	for _, authzID := range mappingIDs {
		mapping := s.mappings[authzID]
		doc.Mappings = append(doc.Mappings, snapshotMapping{
			AuthzID: mapping.authzID,
			Subject: mapping.subject,
			Scopes:  append([]string(nil), mapping.scopes...),
		})
	}

	for element := s.lru.Front(); element != nil; element = element.Next() {
		entry := element.Value.(*oauthCacheEntry)
		if !entry.positive {
			continue
		}
		doc.CacheEntries = append(doc.CacheEntries, snapshotCacheEntry{
			Key:       entry.key,
			Facts:     cloneTokenFacts(entry.facts),
			ExpiresAt: entry.expiresAt,
		})
	}

	return json.Marshal(doc)
}

// Restore replaces the service state from a snapshot. Negative cache entries
// must never survive a restart.
func (s *SaslOauthbearerBinding) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var doc snapshotDocument
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&doc); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if err := validateSnapshotDocument(&doc); err != nil {
		return err
	}

	connections := make(map[string]*oauthConnection, len(doc.Connections))
	for _, item := range doc.Connections {
		connections[item.ID] = &oauthConnection{
			id: item.ID, state: item.State, authzID: item.AuthzID, subject: item.Subject,
			audience: item.Audience, scheme: item.Scheme, host: item.Host, port: item.Port,
			challenges: item.Challenges,
		}
	}

	mappings := make(map[string]*oauthMapping, len(doc.Mappings))
	for _, item := range doc.Mappings {
		mappings[item.AuthzID] = &oauthMapping{
			authzID: item.AuthzID,
			subject: item.Subject,
			scopes:  append([]string(nil), item.Scopes...),
		}
	}

	cache := make(map[string]*list.Element, len(doc.CacheEntries))
	lru := list.New()
	for _, item := range doc.CacheEntries {
		entry := &oauthCacheEntry{
			key:       item.Key,
			facts:     cloneTokenFacts(item.Facts),
			positive:  true,
			expiresAt: item.ExpiresAt,
		}
		element := lru.PushBack(entry)
		cache[item.Key] = element
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = doc.Config
	s.now = doc.Now
	s.generation = doc.Generation
	s.stats = doc.Stats
	s.cacheStats = CacheStats{Hits: doc.CacheStats.Hits, Misses: doc.CacheStats.Misses}
	s.connections = connections
	s.mappings = mappings
	s.cache = cache
	s.lru = lru
	return nil
}

func validateSnapshotDocument(doc *snapshotDocument) error {
	if doc.Magic != oauthSnapshotMagic || doc.Version != oauthSnapshotVersion {
		return ErrBadSnapshot
	}
	if doc.Now.IsZero() || doc.SavedAt.IsZero() {
		return ErrBadSnapshot
	}
	if doc.Config.MaxTokenBytes < 0 || doc.Config.MaxHostBytes < 0 ||
		doc.Config.MaxCacheEntries < 0 || doc.Config.MaxChallenges < 0 ||
		doc.Config.MaxClockSkew < 0 {
		return ErrBadSnapshot
	}
	for scheme, port := range doc.Config.DefaultPorts {
		if scheme == "" || port < 1 || port > 65535 {
			return ErrBadSnapshot
		}
	}
	if doc.Stats.Begun < 0 || doc.Stats.Accepted < 0 || doc.Stats.Rejected < 0 ||
		doc.Stats.Challenges < 0 || doc.Stats.Terminated < 0 ||
		doc.CacheStats.Hits < 0 || doc.CacheStats.Misses < 0 {
		return ErrBadSnapshot
	}

	connectionIDs := make(map[string]struct{}, len(doc.Connections))
	for _, conn := range doc.Connections {
		if conn.ID == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := connectionIDs[conn.ID]; duplicate {
			return ErrBadSnapshot
		}
		connectionIDs[conn.ID] = struct{}{}
		if conn.State < AuthUnauthenticated || conn.State > AuthTerminated {
			return ErrBadSnapshot
		}
		if conn.Challenges < 0 {
			return ErrBadSnapshot
		}
		if conn.State == AuthBound && (conn.AuthzID == "" || conn.Subject == "" || conn.Audience == "") {
			return ErrBadSnapshot
		}
	}

	mappingIDs := make(map[string]struct{}, len(doc.Mappings))
	for _, mapping := range doc.Mappings {
		if mapping.AuthzID == "" || mapping.Subject == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := mappingIDs[mapping.AuthzID]; duplicate {
			return ErrBadSnapshot
		}
		mappingIDs[mapping.AuthzID] = struct{}{}
		for _, scope := range mapping.Scopes {
			if scope == "" {
				return ErrBadSnapshot
			}
		}
	}

	cacheKeys := make(map[string]struct{}, len(doc.CacheEntries))
	for _, entry := range doc.CacheEntries {
		if len(entry.Key) != 64 || !isLowerHex(entry.Key) || entry.ExpiresAt.IsZero() {
			return ErrBadSnapshot
		}
		if _, duplicate := cacheKeys[entry.Key]; duplicate {
			return ErrBadSnapshot
		}
		cacheKeys[entry.Key] = struct{}{}
		if entry.Facts.Issuer == "" || entry.Facts.Subject == "" || len(entry.Facts.Audience) == 0 {
			return ErrBadSnapshot
		}
	}
	if doc.Config.MaxCacheEntries > 0 && len(doc.CacheEntries) > doc.Config.MaxCacheEntries {
		return ErrBadSnapshot
	}
	return nil
}

func isLowerHex(value string) bool {
	for _, r := range value {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

func cloneTokenFacts(facts TokenFacts) TokenFacts {
	facts.Audience = append([]string(nil), facts.Audience...)
	facts.Scopes = append([]string(nil), facts.Scopes...)
	return facts
}
