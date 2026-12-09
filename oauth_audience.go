package task

import (
	"net"
	"net/url"
	"strconv"
	"strings"
)

func canonicalConnectionAudience(scheme string, host string, port int, cfg OauthConfig) (string, int, error) {
	normalizedScheme := strings.ToLower(strings.TrimSpace(scheme))
	normalizedHost := strings.TrimSpace(host)
	if normalizedScheme == "" || normalizedHost == "" {
		return "", 0, ErrInvalidRequest
	}
	if cfg.MaxHostBytes > 0 && len(normalizedHost) > cfg.MaxHostBytes {
		return "", 0, ErrHostTooLong
	}
	if port < 0 || port > 65535 {
		return "", 0, ErrInvalidRequest
	}

	effectivePort := port
	if effectivePort == 0 {
		defaultPort, ok := cfg.DefaultPorts[normalizedScheme]
		if !ok || defaultPort < 1 || defaultPort > 65535 {
			return "", 0, ErrInvalidRequest
		}
		effectivePort = defaultPort
	}

	canonicalHost := canonicalHostName(normalizedHost)
	canonical := normalizedScheme + "://" + net.JoinHostPort(canonicalHost, strconv.Itoa(effectivePort))
	return canonical, effectivePort, nil
}

func canonicalHostName(host string) string {
	host = strings.TrimSpace(host)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	return strings.ToLower(host)
}

func audienceCovers(audiences []string, expected string, defaultPorts map[string]int) bool {
	expectedURL, err := url.Parse(expected)
	if err != nil || expectedURL.Host == "" {
		return false
	}
	expectedHost := canonicalHostName(expectedURL.Hostname())
	expectedPort := expectedURL.Port()

	for _, audience := range audiences {
		raw := strings.TrimSpace(audience)
		if raw == expected {
			return true
		}
		if canonical, ok := canonicalAudience(raw, defaultPorts); ok && canonical == expected {
			return true
		}
		if host, port, splitErr := net.SplitHostPort(raw); splitErr == nil {
			if port == expectedPort && canonicalHostName(host) == expectedHost {
				return true
			}
		}
	}
	return false
}

func canonicalAudience(raw string, defaultPorts map[string]int) (string, bool) {
	if !strings.Contains(raw, "://") {
		return "", false
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(parsed.Scheme)
	host := canonicalHostName(parsed.Hostname())
	if scheme == "" || host == "" {
		return "", false
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", false
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return "", false
	}

	port := 0
	if rawPort := parsed.Port(); rawPort != "" {
		parsedPort, err := strconv.Atoi(rawPort)
		if err != nil || parsedPort < 1 || parsedPort > 65535 {
			return "", false
		}
		port = parsedPort
	} else {
		defaultPort, ok := defaultPorts[scheme]
		if !ok || defaultPort < 1 || defaultPort > 65535 {
			return "", false
		}
		port = defaultPort
	}

	return scheme + "://" + net.JoinHostPort(host, strconv.Itoa(port)), true
}
