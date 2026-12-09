// Command oauthstress drives thousands of real TCP connections through one
// SaslOauthbearerBinding service. Several loopback listeners share the same
// service so the load generator spreads 4-tuples across destination ports and
// stays inside the container's narrow ephemeral port range.
package main

import (
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	impl "gsb/batch68-go-safety-auth-18"
)

var stressClock = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

type frameRequest struct {
	AuthzID string   `json:"authzId"`
	Token   string   `json:"token"`
	Scopes  []string `json:"scopes"`
}

type frameResponse struct {
	OK      bool   `json:"ok"`
	State   int    `json:"state"`
	AuthzID string `json:"authzId"`
	Subject string `json:"subject"`
	Error   string `json:"error,omitempty"`
}

type countingResolver struct {
	mu    sync.Mutex
	calls int
	facts impl.TokenFacts
}

func (r *countingResolver) Resolve(string) (impl.TokenFacts, error) {
	r.mu.Lock()
	r.calls++
	facts := r.facts
	r.mu.Unlock()
	return facts, nil
}

func (r *countingResolver) Calls() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

type listenerGroup struct {
	listeners  []net.Listener
	addresses  []string
	service    *impl.SaslOauthbearerBinding
	acceptWg   sync.WaitGroup
	handlerWg  sync.WaitGroup
	nextConnID atomic.Uint64
}

func startGroup(listenerCount int, cfg impl.OauthConfig, resolver impl.TokenResolver) (*listenerGroup, error) {
	service := impl.NewSaslOauthbearerBinding(cfg, resolver)
	service.SetNow(stressClock)
	group := &listenerGroup{service: service}
	for i := 0; i < listenerCount; i++ {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			group.close()
			return nil, err
		}
		group.listeners = append(group.listeners, listener)
		group.addresses = append(group.addresses, listener.Addr().String())
		group.acceptWg.Add(1)
		go group.acceptLoop(listener)
	}
	return group, nil
}

func (g *listenerGroup) acceptLoop(listener net.Listener) {
	defer g.acceptWg.Done()
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		g.handlerWg.Add(1)
		go g.handleConn(conn)
	}
}

func (g *listenerGroup) handleConn(conn net.Conn) {
	defer g.handlerWg.Done()
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	connID := fmt.Sprintf("stress-%08x", g.nextConnID.Add(1))
	_ = g.service.Begin(connID)
	host, port := connectionEndpoint(conn)

	for {
		var request frameRequest
		if err := readFrame(conn, &request); err != nil {
			return
		}
		outcome, err := g.service.SubmitInitial(connID, impl.InitialResponse{
			AuthzID: request.AuthzID,
			Host:    host,
			Port:    port,
			Scheme:  "kafka",
			Token:   request.Token,
			Scopes:  request.Scopes,
		})
		response := frameResponse{
			OK:      err == nil,
			State:   int(outcome.State),
			AuthzID: outcome.AuthzID,
			Subject: outcome.Subject,
		}
		if err != nil {
			response.Error = err.Error()
		}
		if err := writeFrame(conn, response); err != nil {
			return
		}
	}
}

func (g *listenerGroup) waitHandlers() { g.handlerWg.Wait() }

func (g *listenerGroup) close() {
	for _, listener := range g.listeners {
		_ = listener.Close()
	}
	g.acceptWg.Wait()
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

func dialExchange(addr string, request frameRequest) (*frameResponse, error) {
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	if err := writeFrame(conn, request); err != nil {
		return nil, err
	}
	var response frameResponse
	if err := readFrame(conn, &response); err != nil {
		return nil, err
	}
	return &response, nil
}

func isTransientDialError(err error) bool {
	if err == nil {
		return false
	}
	message := err.Error()
	return strings.Contains(message, "connect:") ||
		strings.Contains(message, "cannot assign requested address") ||
		strings.Contains(message, "connection refused") ||
		strings.Contains(message, "i/o timeout")
}

func dialWithRetry(addr string, request frameRequest, attempts int) (*frameResponse, error) {
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		response, err := dialExchange(addr, request)
		if err == nil {
			return response, nil
		}
		lastErr = err
		if !isTransientDialError(err) {
			return nil, err
		}
		time.Sleep(time.Duration(5*(attempt+1)) * time.Millisecond)
	}
	return nil, lastErr
}

type stressReport struct {
	GeneratedAt          time.Time       `json:"generatedAt"`
	Connections          int             `json:"connections"`
	Listeners            int             `json:"listeners"`
	DialGate             int             `json:"dialGate"`
	Accepted             int64           `json:"accepted"`
	ServerRejected       int64           `json:"serverRejected"`
	DialFailed           int64           `json:"dialFailed"`
	ResolverCalls        int             `json:"resolverCalls"`
	CacheStats           impl.CacheStats `json:"cacheStats"`
	DurationMS           int64           `json:"durationMs"`
	GoroutinesBefore     int             `json:"goroutinesBefore"`
	GoroutinesAfter      int             `json:"goroutinesAfter"`
	GoroutineLeakBound   int             `json:"goroutineLeakBound"`
	HeapAllocBeforeBytes uint64          `json:"heapAllocBeforeBytes"`
	HeapAllocAfterBytes  uint64          `json:"heapAllocAfterBytes"`
	ErrorSamples         []string        `json:"errorSamples,omitempty"`
	Checks               []string        `json:"checks"`
	Pass                 bool            `json:"pass"`
}

func main() {
	connections := flag.Int("connections", 5000, "total real TCP connections")
	listenerCount := flag.Int("listeners", 8, "shared-service loopback listeners")
	gate := flag.Int("gate", 256, "max concurrent dialing goroutines")
	reportPath := flag.String("report", "artifacts/verification/oauthstress-5000.json", "JSON report path")
	flag.Parse()

	if *connections <= 0 || *listenerCount <= 0 || *gate <= 0 {
		fmt.Fprintln(os.Stderr, "connections, listeners and gate must be positive")
		os.Exit(2)
	}

	cfg := impl.OauthConfig{
		AllowedIssuers:  []string{"issuer.example"},
		MaxTokenBytes:   256,
		MaxHostBytes:    253,
		MaxCacheEntries: 8,
		MaxChallenges:   3,
		MaxClockSkew:    30 * time.Second,
		DefaultPorts:    map[string]int{"kafka": 9092, "https": 443},
	}
	resolver := &countingResolver{}
	group, err := startGroup(*listenerCount, cfg, resolver)
	if err != nil {
		fmt.Fprintf(os.Stderr, "start listener group: %v\n", err)
		os.Exit(2)
	}

	audiences := make([]string, 0, len(group.addresses))
	for _, address := range group.addresses {
		host, portText, splitErr := net.SplitHostPort(address)
		if splitErr != nil {
			fmt.Fprintf(os.Stderr, "bad listener address %q: %v\n", address, splitErr)
			os.Exit(2)
		}
		audiences = append(audiences, "kafka://"+net.JoinHostPort(host, portText))
	}
	resolver.facts = impl.TokenFacts{
		Issuer:    "issuer.example",
		Subject:   "alice",
		Audience:  audiences,
		Scopes:    []string{"read"},
		ExpiresAt: stressClock.Add(time.Hour),
	}

	var memBefore runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&memBefore)
	goroutinesBefore := runtime.NumGoroutine()

	report := stressReport{
		GeneratedAt:          time.Now().UTC(),
		Connections:          *connections,
		Listeners:            *listenerCount,
		DialGate:             *gate,
		GoroutinesBefore:     goroutinesBefore,
		GoroutineLeakBound:   goroutinesBefore + 32,
		HeapAllocBeforeBytes: memBefore.HeapAlloc,
		ErrorSamples:         make([]string, 0, 10),
		Checks:               make([]string, 0, 5),
	}

	var accepted, serverRejected, dialFailed atomic.Int64
	var errorMu sync.Mutex
	recordError := func(message string) {
		errorMu.Lock()
		if len(report.ErrorSamples) < 10 {
			report.ErrorSamples = append(report.ErrorSamples, message)
		}
		errorMu.Unlock()
	}

	start := time.Now()
	var wg sync.WaitGroup
	dialSlots := make(chan struct{}, *gate)
	for i := 0; i < *connections; i++ {
		address := group.addresses[i%len(group.addresses)]
		wg.Add(1)
		go func(address string) {
			defer wg.Done()
			dialSlots <- struct{}{}
			defer func() { <-dialSlots }()

			response, err := dialWithRetry(address, frameRequest{
				AuthzID: "alice",
				Token:   "burst-shared-token",
				Scopes:  []string{"read"},
			}, 12)
			if err != nil {
				dialFailed.Add(1)
				recordError(err.Error())
				return
			}
			if response.OK && response.AuthzID == "alice" && response.Subject == "alice" {
				accepted.Add(1)
				return
			}
			serverRejected.Add(1)
			if response != nil {
				recordError(fmt.Sprintf("server rejected: ok=%v state=%d error=%q", response.OK, response.State, response.Error))
			}
		}(address)
	}
	wg.Wait()
	report.DurationMS = time.Since(start).Milliseconds()

	group.waitHandlers()
	report.CacheStats = group.service.CacheStats()
	report.ResolverCalls = resolver.Calls()
	report.Accepted = accepted.Load()
	report.ServerRejected = serverRejected.Load()
	report.DialFailed = dialFailed.Load()

	group.close()
	time.Sleep(500 * time.Millisecond)
	runtime.GC()
	var memAfter runtime.MemStats
	runtime.ReadMemStats(&memAfter)
	report.GoroutinesAfter = runtime.NumGoroutine()
	report.HeapAllocAfterBytes = memAfter.HeapAlloc

	addCheck := func(name string, passed bool, detail string) {
		status := "PASS"
		if !passed {
			status = "FAIL"
			report.Pass = false
		}
		report.Checks = append(report.Checks, fmt.Sprintf("%s %s (%s)", status, name, detail))
	}
	report.Pass = true
	addCheck("all real TCP connections accepted with bound alice identity",
		report.Accepted == int64(*connections) && report.ServerRejected == 0 && report.DialFailed == 0,
		fmt.Sprintf("accepted=%d rejected=%d dialFailed=%d total=%d ms=%d",
			report.Accepted, report.ServerRejected, report.DialFailed, *connections, report.DurationMS))
	addCheck("shared unexpired token introspected exactly once across all connections",
		report.ResolverCalls == 1,
		fmt.Sprintf("calls=%d hits=%d misses=%d positive=%d",
			report.ResolverCalls, report.CacheStats.Hits, report.CacheStats.Misses, report.CacheStats.Positive))
	addCheck("positive cache stays within MaxCacheEntries",
		report.CacheStats.Positive <= cfg.MaxCacheEntries,
		fmt.Sprintf("positive=%d max=%d", report.CacheStats.Positive, cfg.MaxCacheEntries))
	addCheck("no handler/goroutine leak after full shutdown",
		report.GoroutinesAfter <= report.GoroutineLeakBound,
		fmt.Sprintf("goroutines before=%d after=%d bound=%d heapAllocBefore=%d after=%d",
			report.GoroutinesBefore, report.GoroutinesAfter, report.GoroutineLeakBound,
			report.HeapAllocBeforeBytes, report.HeapAllocAfterBytes))

	payload, marshalErr := json.MarshalIndent(report, "", "  ")
	if marshalErr != nil {
		fmt.Fprintf(os.Stderr, "marshal report: %v\n", marshalErr)
		os.Exit(2)
	}
	if *reportPath != "" {
		if err := os.MkdirAll(dirOf(*reportPath), 0o755); err == nil {
			_ = os.WriteFile(*reportPath, payload, 0o644)
		}
	}
	fmt.Println(string(payload))
	if !report.Pass {
		os.Exit(1)
	}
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
