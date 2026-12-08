package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while adjudicating subresource integrity declarations.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrBadDigest      = errors.New("malformed digest")
	ErrDigestBudget   = errors.New("digest budget exceeded")
	ErrBodyBudget     = errors.New("resource body budget exceeded")
	ErrRedirectBudget = errors.New("redirect budget exceeded")
	ErrOpaqueResult   = errors.New("opaque resource result")
	ErrCredentials    = errors.New("cross origin credentials mode rejected")
	ErrDigestMismatch = errors.New("no strongest digest matched")
	ErrBadSnapshot    = errors.New("malformed integrity snapshot")
)

// SriConfig bounds digest entries, body size, redirects and cache entries.
type SriConfig struct {
	MaxDigests   int
	MaxBodyBytes int
	MaxRedirects int
	CacheEntries int
}

// Digest is one declared integrity digest.
type Digest struct {
	Alg   string
	Value string
}

// FetchOutcome is the fetched resource result, including the final address and
// the redirect chain.
type FetchOutcome struct {
	FinalURL  string
	Redirects []string
	Body      []byte
	Opaque    bool
}

// ResourceRequest carries the integrity declaration and the fetched result.
type ResourceRequest struct {
	URL             string
	Digests         []Digest
	CredentialsMode string
	Fetch           FetchOutcome
}

// Verdict is the adjudication result of one resource.
type Verdict struct {
	FinalURL   string
	Algorithm  string
	Matched    bool
	Digests    int
	BodyDigest string
	Redirects  int
	Cached     bool
}

// SriStats reports request, cache and budget counters.
type SriStats struct {
	Requests         int
	Allowed          int
	Rejected         int
	CacheHits        int
	CacheStores      int
	Recomputes       int
	BudgetRejections int
}

type cacheEntry struct {
	finalURL  string
	algorithm string
	digest    string
	redirects []string
	matched   bool
}

// SriHashSelector adjudicates integrity digests and caches final results.
type SriHashSelector struct {
	cfg     SriConfig
	mu      sync.Mutex
	entries map[string]cacheEntry
	order   []string
	stats   SriStats
}

// NewSriHashSelector builds an empty selector with normalized bounds.
func NewSriHashSelector(cfg SriConfig) *SriHashSelector {
	return &SriHashSelector{cfg: cfg, entries: make(map[string]cacheEntry)}
}

// Config returns the normalized bounds of the selector.
func (s *SriHashSelector) Config() SriConfig {
	return s.cfg
}

// DigestOf computes the hex digest of a body with one supported algorithm.
func (s *SriHashSelector) DigestOf(alg string, body []byte) (string, error) {
	return "", errNotImplemented
}

// StrongestAlg returns the strongest algorithm from a non empty list.
func (s *SriHashSelector) StrongestAlg(algs []string) (string, error) {
	return "", errNotImplemented
}

// Adjudicate verifies the strongest declared digests against the final body.
func (s *SriHashSelector) Adjudicate(req ResourceRequest) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// Lookup returns the cached verdict of a final resource address.
func (s *SriHashSelector) Lookup(finalURL string) (Verdict, bool) {
	return Verdict{}, false
}

// CacheSize returns the number of cached final results.
func (s *SriHashSelector) CacheSize() int {
	return 0
}

// Purge clears the cache and returns the number of dropped entries.
func (s *SriHashSelector) Purge() int {
	return 0
}

// Stats reports request, cache and budget counters.
func (s *SriHashSelector) Stats() SriStats {
	return SriStats{}
}

// Snapshot exports cache entries and counters.
func (s *SriHashSelector) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the cache from a snapshot.
func (s *SriHashSelector) Restore(data []byte) error {
	return errNotImplemented
}
