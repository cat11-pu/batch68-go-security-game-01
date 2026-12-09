package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	impl "gsb/batch68-go-safety-auth-18"
)

var acceptanceClock = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

type wireRequest struct {
	AuthzID string   `json:"authzId"`
	Token   string   `json:"token"`
	Scopes  []string `json:"scopes"`
}

type wireResponse struct {
	OK      bool   `json:"ok"`
	State   int    `json:"state"`
	AuthzID string `json:"authzId"`
	Subject string `json:"subject"`
	Error   string `json:"error,omitempty"`
}

type scriptedResolver struct {
	mu    sync.Mutex
	calls int
	facts map[string]impl.TokenFacts
}

func (r *scriptedResolver) Resolve(token string) (impl.TokenFacts, error) {
	r.mu.Lock()
	r.calls++
	facts, ok := r.facts[token]
	r.mu.Unlock()
	if !ok {
		return impl.TokenFacts{}, errors.New("unknown token")
	}
	return facts, nil
}

func (r *scriptedResolver) Calls() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

func (r *scriptedResolver) Add(token string, facts impl.TokenFacts) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.facts == nil {
		r.facts = make(map[string]impl.TokenFacts)
	}
	r.facts[token] = facts
}

type tcpServer struct {
	listener net.Listener
	service  *impl.SaslOauthbearerBinding
	resolver *scriptedResolver
	wg       sync.WaitGroup
	nextID   atomic.Uint64
}

func startTCP(cfg impl.OauthConfig, resolver *scriptedResolver) (*tcpServer, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	service := impl.NewSaslOauthbearerBinding(cfg, resolver)
	service.SetNow(acceptanceClock)
	server := &tcpServer{listener: listener, service: service, resolver: resolver}
	go server.acceptLoop()
	return server, nil
}

func (s *tcpServer) addr() string { return s.listener.Addr().String() }

func (s *tcpServer) close() error { return s.listener.Close() }

func (s *tcpServer) waitHandlers() { s.wg.Wait() }

func (s *tcpServer) acceptLoop() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go s.handleConn(conn)
	}
}

func (s *tcpServer) handleConn(conn net.Conn) {
	defer s.wg.Done()
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))

	connID := fmt.Sprintf("tcp-%08x", s.nextID.Add(1))
	_ = s.service.Begin(connID)
	host, port := connectionEndpoint(conn)

	for {
		var request wireRequest
		if err := readFrame(conn, &request); err != nil {
			return
		}
		response, err := s.service.SubmitInitial(connID, impl.InitialResponse{
			AuthzID: request.AuthzID,
			Host:    host,
			Port:    port,
			Scheme:  "kafka",
			Token:   request.Token,
			Scopes:  request.Scopes,
		})
		wire := wireResponse{
			OK:      err == nil,
			State:   int(response.State),
			AuthzID: response.AuthzID,
			Subject: response.Subject,
		}
		if err != nil {
			wire.Error = err.Error()
		}
		if writeErr := writeFrame(conn, wire); writeErr != nil {
			return
		}
	}
}

func connectionEndpoint(conn net.Conn) (string, int) {
	if tcpAddr, ok := conn.LocalAddr().(*net.TCPAddr); ok {
		return tcpAddr.IP.String(), tcpAddr.Port
	}
	host, portText, err := net.SplitHostPort(conn.LocalAddr().String())
	if err != nil {
		return "127.0.0.1", 0
	}
	var port int
	fmt.Sscanf(portText, "%d", &port)
	return host, port
}

func writeFrame(writer io.Writer, value any) error {
	payload, err := json.Marshal(value)
	if err != nil {
		return err
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(payload)))
	if _, err := writer.Write(header[:]); err != nil {
		return err
	}
	_, err = writer.Write(payload)
	return err
}

func readFrame(reader io.Reader, value any) error {
	var header [4]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return err
	}
	size := binary.BigEndian.Uint32(header[:])
	if size == 0 || size > 1<<20 {
		return fmt.Errorf("invalid frame size %d", size)
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(reader, payload); err != nil {
		return err
	}
	return json.Unmarshal(payload, value)
}

func exchange(addr string, requests ...wireRequest) ([]wireResponse, error) {
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))

	for _, request := range requests {
		if err := writeFrame(conn, request); err != nil {
			return nil, err
		}
	}
	responses := make([]wireResponse, 0, len(requests))
	for range requests {
		var response wireResponse
		if err := readFrame(conn, &response); err != nil {
			return responses, err
		}
		responses = append(responses, response)
	}
	return responses, nil
}

func exchangeWithRetry(addr string, requests ...wireRequest) ([]wireResponse, error) {
	var lastErr error
	for attempt := 0; attempt < 8; attempt++ {
		responses, err := exchange(addr, requests...)
		if err == nil {
			return responses, nil
		}
		lastErr = err
		if !isTransientTransportError(err) {
			return responses, err
		}
		time.Sleep(time.Duration(10*(attempt+1)) * time.Millisecond)
	}
	return nil, lastErr
}

func isTransientTransportError(err error) bool {
	if err == nil {
		return false
	}
	message := err.Error()
	return strings.Contains(message, "connect:") ||
		strings.Contains(message, "cannot assign requested address") ||
		strings.Contains(message, "connection refused") ||
		strings.Contains(message, "i/o timeout")
}

func baseConfig(maxCache int) impl.OauthConfig {
	return impl.OauthConfig{
		AllowedIssuers:  []string{"issuer.example"},
		MaxTokenBytes:   256,
		MaxHostBytes:    253,
		MaxCacheEntries: maxCache,
		MaxChallenges:   3,
		MaxClockSkew:    30 * time.Second,
		DefaultPorts:    map[string]int{"kafka": 9092, "https": 443},
	}
}

func tokenFacts(subject, audience string, expiresAt time.Time, scopes ...string) impl.TokenFacts {
	return impl.TokenFacts{
		Issuer:    "issuer.example",
		Subject:   subject,
		Audience:  []string{audience},
		Scopes:    scopes,
		ExpiresAt: expiresAt,
	}
}

type classSample struct {
	Connections int     `json:"connections"`
	Rejections  int     `json:"rejections"`
	Rate        float64 `json:"rate"`
	LastError   string  `json:"lastError,omitempty"`
}

type retrySample struct {
	Connections     int     `json:"connections"`
	FirstRejected   int     `json:"firstRejected"`
	SecondClosed    int     `json:"secondClosed"`
	SuccessRate     float64 `json:"successRate"`
	FirstLastError  string  `json:"firstLastError,omitempty"`
	SecondLastError string  `json:"secondLastError,omitempty"`
}

type cacheReport struct {
	SharedConnections int             `json:"sharedConnections"`
	SharedCalls       int             `json:"sharedResolverCalls"`
	SharedStats       impl.CacheStats `json:"sharedCacheStats"`
	UniqueTokens      int             `json:"uniqueTokens"`
	UniqueCalls       int             `json:"uniqueResolverCalls"`
	MaxEntries        int             `json:"maxCacheEntries"`
	PositiveEntries   int             `json:"positiveEntries"`
	CapOK             bool            `json:"capOK"`
	OneCallOK         bool            `json:"oneCallOK"`
}

type concurrencyReport struct {
	Connections int             `json:"connections"`
	Accepted    int             `json:"accepted"`
	Rejected    int             `json:"rejected"`
	Calls       int             `json:"resolverCalls"`
	DurationMS  int64           `json:"durationMs"`
	Errors      []string        `json:"errors,omitempty"`
	CacheStats  impl.CacheStats `json:"cacheStats"`
}

type report struct {
	GeneratedAt time.Time         `json:"generatedAt"`
	Listener    string            `json:"listener"`
	Samples     int               `json:"samples"`
	Audience    classSample       `json:"audience"`
	Expired     retrySample       `json:"expired"`
	Mapping     classSample       `json:"mapping"`
	Duplicate   classSample       `json:"duplicateSecondSubmit"`
	Cache       cacheReport       `json:"cache"`
	Concurrency concurrencyReport `json:"concurrency"`
	Checks      []string          `json:"checks"`
	Pass        bool              `json:"pass"`
}

func main() {
	var reportPath string
	flag.StringVar(&reportPath, "report", "artifacts/verification/network-acceptance-report.json", "JSON report path")
	samples := flag.Int("samples", 64, "samples per rejection class")
	concurrency := flag.Int("concurrency", 500, "concurrent TCP connections")
	flag.Parse()

	rep := report{GeneratedAt: time.Now().UTC(), Samples: *samples}
	checks := make([]string, 0, 12)
	ok := true
	addCheck := func(name string, passed bool, detail string) {
		status := "PASS"
		if !passed {
			status = "FAIL"
			ok = false
		}
		checks = append(checks, fmt.Sprintf("%s %s (%s)", status, name, detail))
	}

	securityResolver := &scriptedResolver{}
	securityServer, err := startTCP(baseConfig(64), securityResolver)
	if err != nil {
		fmt.Fprintf(os.Stderr, "start security server: %v\n", err)
		os.Exit(2)
	}
	defer securityServer.close()
	rep.Listener = securityServer.addr()
	_, portText, _ := net.SplitHostPort(securityServer.addr())
	actualAudience := "kafka://127.0.0.1:" + portText
	future := acceptanceClock.Add(time.Hour)
	securityResolver.Add("aud-a", tokenFacts("alice", "kafka://host-a.example:9092", future, "read"))
	securityResolver.Add("expired", tokenFacts("alice", actualAudience, acceptanceClock.Add(-time.Minute), "read"))
	securityResolver.Add("stranger", tokenFacts("svc-stranger", actualAudience, future, "read"))
	securityResolver.Add("alice", tokenFacts("alice", actualAudience, future, "read"))

	addr := securityServer.addr()

	for i := 0; i < *samples; i++ {
		responses, err := exchange(addr, wireRequest{AuthzID: "alice", Token: "aud-a", Scopes: []string{"read"}})
		if err != nil {
			rep.Audience.LastError = err.Error()
			continue
		}
		rep.Audience.Connections++
		if len(responses) == 1 && !responses[0].OK && contains(responses[0].Error, "audience does not cover") {
			rep.Audience.Rejections++
			rep.Audience.LastError = responses[0].Error
		} else if len(responses) > 0 {
			rep.Audience.LastError = fmt.Sprintf("unexpected response %+v", responses[0])
		}
	}
	rep.Audience.Rate = rate(rep.Audience.Rejections, rep.Audience.Connections)
	addCheck("audience mismatch rejection 100%", rep.Audience.Rate == 1 && rep.Audience.Connections == *samples,
		fmt.Sprintf("%d/%d", rep.Audience.Rejections, rep.Audience.Connections))

	for i := 0; i < *samples; i++ {
		responses, err := exchange(addr,
			wireRequest{AuthzID: "alice", Token: "expired", Scopes: []string{"read"}},
			wireRequest{AuthzID: "alice", Token: "alice", Scopes: []string{"read"}},
		)
		if err != nil {
			rep.Expired.SecondLastError = err.Error()
			continue
		}
		rep.Expired.Connections++
		if len(responses) >= 1 && !responses[0].OK && contains(responses[0].Error, "token expired") {
			rep.Expired.FirstRejected++
			rep.Expired.FirstLastError = responses[0].Error
		} else if len(responses) > 0 {
			rep.Expired.FirstLastError = fmt.Sprintf("unexpected first %+v", responses[0])
		}
		if len(responses) >= 2 && !responses[1].OK && contains(responses[1].Error, "connection terminated") {
			rep.Expired.SecondClosed++
			rep.Expired.SecondLastError = responses[1].Error
		} else if len(responses) >= 2 {
			rep.Expired.SecondLastError = fmt.Sprintf("unexpected second %+v", responses[1])
		}
	}
	rep.Expired.SuccessRate = rate(rep.Expired.SecondClosed, rep.Expired.Connections)
	addCheck("expired then replacement on same TCP connection is closed",
		rep.Expired.FirstRejected == *samples && rep.Expired.SecondClosed == *samples,
		fmt.Sprintf("first=%d/%d secondTerminated=%d/%d", rep.Expired.FirstRejected, *samples, rep.Expired.SecondClosed, *samples))

	for i := 0; i < *samples; i++ {
		responses, err := exchange(addr, wireRequest{AuthzID: "alice", Token: "stranger", Scopes: []string{"read"}})
		if err != nil {
			rep.Mapping.LastError = err.Error()
			continue
		}
		rep.Mapping.Connections++
		if len(responses) == 1 && !responses[0].OK && contains(responses[0].Error, "authorization identity mapping required") {
			rep.Mapping.Rejections++
			rep.Mapping.LastError = responses[0].Error
		} else if len(responses) > 0 {
			rep.Mapping.LastError = fmt.Sprintf("unexpected response %+v", responses[0])
		}
	}
	rep.Mapping.Rate = rate(rep.Mapping.Rejections, rep.Mapping.Connections)
	addCheck("missing mapping rejection 100%", rep.Mapping.Rate == 1 && rep.Mapping.Connections == *samples,
		fmt.Sprintf("%d/%d", rep.Mapping.Rejections, rep.Mapping.Connections))

	for i := 0; i < *samples; i++ {
		responses, err := exchange(addr,
			wireRequest{AuthzID: "alice", Token: "alice", Scopes: []string{"read"}},
			wireRequest{AuthzID: "bob", Token: "alice", Scopes: []string{"write"}},
		)
		if err != nil {
			rep.Duplicate.LastError = err.Error()
			continue
		}
		rep.Duplicate.Connections++
		if len(responses) == 2 && responses[0].OK && responses[0].AuthzID == "alice" &&
			!responses[1].OK && contains(responses[1].Error, "connection already bound") {
			rep.Duplicate.Rejections++
			rep.Duplicate.LastError = responses[1].Error
		} else {
			rep.Duplicate.LastError = fmt.Sprintf("unexpected responses %+v", responses)
		}
	}
	rep.Duplicate.Rate = rate(rep.Duplicate.Rejections, rep.Duplicate.Connections)
	addCheck("same-connection second submission rejection 100%", rep.Duplicate.Rate == 1 && rep.Duplicate.Connections == *samples,
		fmt.Sprintf("%d/%d", rep.Duplicate.Rejections, rep.Duplicate.Connections))
	securityServer.waitHandlers()
	securityServer.close()

	// Cache acceptance: one shared unexpired token across many real connections.
	sharedResolver := &scriptedResolver{}
	sharedServer, err := startTCP(baseConfig(8), sharedResolver)
	if err != nil {
		fmt.Fprintf(os.Stderr, "start cache server: %v\n", err)
		os.Exit(2)
	}
	defer sharedServer.close()
	sharedAddr := sharedServer.addr()
	_, sharedPort, _ := net.SplitHostPort(sharedAddr)
	sharedAudience := "kafka://127.0.0.1:" + sharedPort
	sharedResolver.Add("shared-token", tokenFacts("alice", sharedAudience, acceptanceClock.Add(5*time.Minute), "read"))

	for i := 0; i < *concurrency; i++ {
		responses, err := exchangeWithRetry(sharedAddr, wireRequest{AuthzID: "alice", Token: "shared-token", Scopes: []string{"read"}})
		if err != nil || len(responses) != 1 || !responses[0].OK {
			continue
		}
		rep.Cache.SharedConnections++
	}
	rep.Cache.SharedCalls = sharedResolver.Calls()
	rep.Cache.SharedStats = sharedServer.service.CacheStats()
	rep.Cache.OneCallOK = rep.Cache.SharedCalls == 1 && rep.Cache.SharedConnections == *concurrency
	addCheck("same unexpired token introspected once", rep.Cache.OneCallOK,
		fmt.Sprintf("connections=%d calls=%d hits=%d misses=%d", rep.Cache.SharedConnections, rep.Cache.SharedCalls, rep.Cache.SharedStats.Hits, rep.Cache.SharedStats.Misses))
	sharedServer.waitHandlers()
	sharedServer.close()

	// Cache cap acceptance: more distinct tokens than MaxCacheEntries.
	capResolver := &scriptedResolver{}
	capServer, err := startTCP(baseConfig(8), capResolver)
	if err != nil {
		fmt.Fprintf(os.Stderr, "start cap server: %v\n", err)
		os.Exit(2)
	}
	defer capServer.close()
	capAddr := capServer.addr()
	_, capPort, _ := net.SplitHostPort(capAddr)
	capAudience := "kafka://127.0.0.1:" + capPort
	const uniqueTokens = 24
	for i := 0; i < uniqueTokens; i++ {
		token := fmt.Sprintf("unique-%02d", i)
		capResolver.Add(token, tokenFacts(fmt.Sprintf("user-%02d", i), capAudience, acceptanceClock.Add(time.Hour), "read"))
		responses, err := exchangeWithRetry(capAddr, wireRequest{AuthzID: fmt.Sprintf("user-%02d", i), Token: token, Scopes: []string{"read"}})
		if err != nil || len(responses) != 1 || !responses[0].OK {
			continue
		}
		rep.Cache.UniqueTokens++
	}
	rep.Cache.UniqueCalls = capResolver.Calls()
	rep.Cache.MaxEntries = 8
	capStats := capServer.service.CacheStats()
	rep.Cache.PositiveEntries = capStats.Positive
	rep.Cache.CapOK = capStats.Positive <= rep.Cache.MaxEntries && capStats.Positive == rep.Cache.MaxEntries
	addCheck("cache entries never exceed MaxCacheEntries", rep.Cache.CapOK,
		fmt.Sprintf("positive=%d max=%d calls=%d", rep.Cache.PositiveEntries, rep.Cache.MaxEntries, rep.Cache.UniqueCalls))
	capServer.waitHandlers()
	capServer.close()

	// Concurrent real TCP fan-out against one service and one token.
	concResolver := &scriptedResolver{}
	concServer, err := startTCP(baseConfig(8), concResolver)
	if err != nil {
		fmt.Fprintf(os.Stderr, "start concurrency server: %v\n", err)
		os.Exit(2)
	}
	defer concServer.close()
	concAddr := concServer.addr()
	_, concPort, _ := net.SplitHostPort(concAddr)
	concAudience := "kafka://127.0.0.1:" + concPort
	concResolver.Add("burst-token", tokenFacts("alice", concAudience, acceptanceClock.Add(time.Hour), "read"))

	start := time.Now()
	var wg sync.WaitGroup
	var accepted atomic.Int64
	var rejected atomic.Int64
	var failureCount atomic.Int64
	errorSet := make(chan string, *concurrency)
	dialSlots := make(chan struct{}, 512)
	for i := 0; i < *concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			dialSlots <- struct{}{}
			defer func() { <-dialSlots }()
			responses, err := exchangeWithRetry(concAddr, wireRequest{AuthzID: "alice", Token: "burst-token", Scopes: []string{"read"}})
			if err != nil {
				failureCount.Add(1)
				errorSet <- err.Error()
				return
			}
			if len(responses) == 1 && responses[0].OK {
				accepted.Add(1)
			} else {
				rejected.Add(1)
				if len(responses) == 1 {
					errorSet <- responses[0].Error
				}
			}
		}()
	}
	wg.Wait()
	close(errorSet)
	rep.Concurrency.Connections = *concurrency
	rep.Concurrency.Accepted = int(accepted.Load())
	rep.Concurrency.Rejected = int(rejected.Load()) + int(failureCount.Load())
	rep.Concurrency.Calls = concResolver.Calls()
	rep.Concurrency.DurationMS = time.Since(start).Milliseconds()
	for message := range errorSet {
		if len(rep.Concurrency.Errors) < 10 {
			rep.Concurrency.Errors = append(rep.Concurrency.Errors, message)
		}
	}
	rep.Concurrency.CacheStats = concServer.service.CacheStats()
	addCheck("concurrent TCP fan-out accepts all and introspects once",
		rep.Concurrency.Accepted == *concurrency && rep.Concurrency.Rejected == 0 && rep.Concurrency.Calls == 1,
		fmt.Sprintf("accepted=%d rejected=%d calls=%d ms=%d", rep.Concurrency.Accepted, rep.Concurrency.Rejected, rep.Concurrency.Calls, rep.Concurrency.DurationMS))
	concServer.waitHandlers()
	concServer.close()

	rep.Checks = checks
	rep.Pass = ok
	payload, _ := json.MarshalIndent(rep, "", "  ")
	if reportPath != "" {
		if err := os.MkdirAll(dirOf(reportPath), 0o755); err == nil {
			_ = os.WriteFile(reportPath, payload, 0o644)
		}
	}
	fmt.Println(string(payload))
	if !ok {
		os.Exit(1)
	}
}

func rate(numerator, denominator int) float64 {
	if denominator == 0 {
		return 0
	}
	return float64(numerator) / float64(denominator)
}

func contains(value, substring string) bool {
	return len(value) >= len(substring) && (func() bool {
		for i := 0; i+len(substring) <= len(value); i++ {
			if value[i:i+len(substring)] == substring {
				return true
			}
		}
		return false
	})()
}

func dirOf(path string) string {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '/' {
			if i == 0 {
				return "/"
			}
			return path[:i]
		}
	}
	return "."
}
