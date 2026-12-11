package task

import (
	"net"
	"net/url"
	"strconv"
	"strings"
)

// originEndpoint is the normalized scheme/host/port identity used by the
// published source index.
type originEndpoint struct {
	scheme   string
	host     string
	port     string
	wildcard bool
	base     string
}

// originRecord is the compact internal representation of one registered
// pattern. Exported OriginRule values are materialized only for API reads.
type originRecord struct {
	pattern     string
	credentials bool
	wildcard    bool
}

// sourceIndex is the published origin store. Every pattern is keyed by its
// canonical origin form; wildcard keys contain the leading "*." label.
// Matching uses O(1) key probes and inspects at most one stored candidate.
type sourceIndex struct {
	patterns      map[string]*originRecord
	wildcardBases map[string]struct{}
}

func newSourceIndex() *sourceIndex {
	return &sourceIndex{
		patterns:      make(map[string]*originRecord),
		wildcardBases: make(map[string]struct{}),
	}
}

func defaultPort(scheme string) string {
	switch scheme {
	case "http":
		return "80"
	case "https":
		return "443"
	default:
		return ""
	}
}

func validDomainLabel(label string) bool {
	if label == "" || len(label) > 63 {
		return false
	}
	if label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for i := 0; i < len(label); i++ {
		ch := label[i]
		if ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-' {
			continue
		}
		return false
	}
	return true
}

func validDomainHost(host string) bool {
	if net.ParseIP(host) != nil || host == "localhost" {
		return true
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if !validDomainLabel(label) {
			return false
		}
	}
	return len(labels) > 1
}

// parseOriginValue validates and normalizes an origin or source pattern. When
// enforceLength is true the configured pattern length bound is applied.
func parseOriginValue(value string, maxLength int, enforceLength bool) (originEndpoint, bool, error) {
	if value == "" {
		return originEndpoint{}, false, ErrInvalidArgument
	}
	if enforceLength && maxLength > 0 && len(value) > maxLength {
		return originEndpoint{}, false, ErrPatternTooLong
	}
	if strings.TrimSpace(value) == "" || strings.ContainsAny(value, "\x00\r\n\t ") {
		return originEndpoint{}, false, ErrInvalidArgument
	}

	parsed, err := url.Parse(value)
	if err != nil || parsed == nil {
		return originEndpoint{}, false, ErrInvalidArgument
	}
	if parsed.Scheme == "" || parsed.Host == "" || parsed.User != nil {
		return originEndpoint{}, false, ErrInvalidArgument
	}
	if parsed.Opaque != "" || parsed.Path != "" || parsed.RawPath != "" ||
		parsed.RawQuery != "" || parsed.Fragment != "" || parsed.ForceQuery {
		return originEndpoint{}, false, ErrInvalidArgument
	}

	scheme := strings.ToLower(parsed.Scheme)
	host := strings.ToLower(parsed.Hostname())
	portText := parsed.Port()
	if host == "" {
		return originEndpoint{}, false, ErrInvalidArgument
	}
	if portText != "" {
		port, parseErr := strconv.Atoi(portText)
		if parseErr != nil || port < 1 || port > 65535 {
			return originEndpoint{}, false, ErrInvalidArgument
		}
	}
	host = strings.TrimSuffix(host, ".")
	if host == "" {
		return originEndpoint{}, false, ErrInvalidArgument
	}

	isWildcard := strings.HasPrefix(host, "*.")
	base := ""
	if isWildcard {
		base = strings.TrimPrefix(host, "*.")
		if strings.ContainsAny(base, "*") || !validDomainHost(base) {
			return originEndpoint{}, false, ErrInvalidArgument
		}
	} else if strings.Contains(host, "*") || !validDomainHost(host) {
		return originEndpoint{}, false, ErrInvalidArgument
	}

	normalizedPort := portText
	if normalizedPort == defaultPort(scheme) {
		normalizedPort = ""
	}

	return originEndpoint{
		scheme:   scheme,
		host:     host,
		port:     normalizedPort,
		wildcard: isWildcard,
		base:     base,
	}, isWildcard, nil
}

func canonicalOriginString(endpoint originEndpoint) string {
	result := endpoint.scheme + "://" + endpoint.host
	if endpoint.port != "" {
		result += ":" + endpoint.port
	}
	return result
}

func canonicalWildcardString(scheme, port, base string) string {
	result := scheme + "://*." + base
	if port != "" {
		result += ":" + port
	}
	return result
}

func canonicalPatternKey(endpoint originEndpoint) string {
	if endpoint.wildcard {
		return canonicalWildcardString(endpoint.scheme, endpoint.port, endpoint.base)
	}
	return canonicalOriginString(endpoint)
}

func wildcardBaseFromKey(key string) string {
	hostPart := key
	if separator := strings.Index(key, "://"); separator >= 0 {
		hostPart = key[separator+3:]
	}
	hostPart = strings.TrimPrefix(hostPart, "*.")
	if colon := strings.LastIndex(hostPart, ":"); colon >= 0 {
		hostPart = hostPart[:colon]
	}
	return hostPart
}

func (index *sourceIndex) size() int {
	return len(index.patterns)
}

func (index *sourceIndex) has(key string) bool {
	_, exists := index.patterns[key]
	return exists
}

func (index *sourceIndex) register(key string, record *originRecord, endpoint originEndpoint) {
	record.wildcard = endpoint.wildcard
	index.patterns[key] = record
	if endpoint.wildcard {
		index.wildcardBases[endpoint.base] = struct{}{}
	}
}

// promoteDraft publishes a draft map. On the first publication the draft map
// is adopted directly, avoiding a second 100k-entry hash table during setup.
func (index *sourceIndex) promoteDraft(draft map[string]*originRecord) {
	if len(index.patterns) == 0 {
		index.patterns = draft
		for key, record := range draft {
			if record.wildcard {
				index.wildcardBases[wildcardBaseFromKey(key)] = struct{}{}
			}
		}
		return
	}
	for key, record := range draft {
		index.patterns[key] = record
		if record.wildcard {
			index.wildcardBases[wildcardBaseFromKey(key)] = struct{}{}
		}
	}
}

func (index *sourceIndex) records() []*originRecord {
	result := make([]*originRecord, 0, index.size())
	for _, record := range index.patterns {
		result = append(result, record)
	}
	return result
}

// match returns the winning published record and the number of stored patterns
// that were compared while resolving the request.
func (index *sourceIndex) match(request originEndpoint) (*originRecord, int) {
	comparisons := 0
	requestKey := canonicalOriginString(request)
	if record := index.patterns[requestKey]; record != nil {
		comparisons++
		return record, comparisons
	}

	for i := 0; i < len(request.host); i++ {
		if request.host[i] != '.' {
			continue
		}
		base := request.host[i+1:]
		wildcardKey := canonicalWildcardString(request.scheme, request.port, base)
		record := index.patterns[wildcardKey]
		if record == nil {
			continue
		}
		comparisons++
		return record, comparisons
	}
	return nil, comparisons
}

// suffixConfusion detects a registered wildcard base appearing as a bare
// string suffix without the required dot boundary. For example,
// evil-example.com reuses example.com from *.example.com.
func (index *sourceIndex) suffixConfusion(host string) bool {
	for i := 1; i < len(host); i++ {
		if host[i-1] == '.' {
			continue
		}
		if _, exists := index.wildcardBases[host[i:]]; exists {
			return true
		}
	}
	return false
}
