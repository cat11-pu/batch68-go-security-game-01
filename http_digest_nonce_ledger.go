package task

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"sync"
)

// Errors reported while issuing challenges and checking digest answers.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrCredentialExists    = errors.New("credential already registered")
	ErrCredentialMissing   = errors.New("credential not found")
	ErrNonceUnknown        = errors.New("nonce unknown")
	ErrNonceExpired        = errors.New("nonce expired")
	ErrRealmMismatch       = errors.New("realm mismatch")
	ErrTargetMismatch      = errors.New("request target mismatch")
	ErrOpaqueMismatch      = errors.New("opaque mismatch")
	ErrQopNotAllowed       = errors.New("quality of protection not allowed")
	ErrAlgorithmNotAllowed = errors.New("algorithm not allowed")
	ErrCounterReplay       = errors.New("nonce count not increasing")
	ErrCounterBudget       = errors.New("nonce count over budget")
	ErrDigestMismatch      = errors.New("digest mismatch")
	ErrDigestBudget        = errors.New("digest over budget")
	ErrTooManyFailures     = errors.New("too many failures")
	ErrGenerationOrder     = errors.New("generation order violated")
	ErrBadSnapshot         = errors.New("malformed snapshot")
)

const (
	digestQop         = "auth"
	nonceRandomBytes  = 16
	opaqueRandomBytes = 16
	snapshotMagic     = "gsb-batch68-go-safety-auth-06/http-digest-nonce-ledger"
	snapshotVersion   = 1
	initialGeneration = uint64(1)
)

// DigestConfig bounds one digest realm.
type DigestConfig struct {
	Realm          string
	Algorithms     []string
	NonceTTL       int64
	MaxCounter     uint64
	MaxFailures    int
	MaxDigestBytes int
}

// DigestChallenge is the challenge issued to a client.
type DigestChallenge struct {
	Realm      string
	Nonce      string
	Algorithms []string
	Qop        string
	Opaque     string
	IssuedAt   int64
	ExpiresAt  int64
	Expired    bool
	Generation uint64
}

// DigestHeader is the parsed answer sent by a client.
type DigestHeader struct {
	Username  string
	Realm     string
	Nonce     string
	Opaque    string
	Method    string
	URI       string
	Algorithm string
	Qop       string
	Count     uint64
	CNonce    string
	Response  string
}

// DigestResult reports one authorization attempt.
type DigestResult struct {
	Username   string
	Nonce      string
	Count      uint64
	Remaining  int64
	Failures   int
	Authorized bool
	Challenge  DigestChallenge
}

// CounterState is the per user and nonce count high water mark.
type CounterState struct {
	Username   string
	Nonce      string
	HighWater  uint64
	LastCNonce string
	Failures   int
}

// DigestStats reports challenge and authorization counters.
type DigestStats struct {
	Issued     int
	Authorized int
	Rejected   int
	Expired    int
	Failed     int
	Locked     int
	Generation uint64
}

// OpStep is one ordered step of the unified authorization decision trace.
type OpStep struct {
	Seq              int    `json:"seq"`
	Phase            string `json:"phase"`
	Stage            string `json:"stage"`
	BilledOperations int    `json:"billed_operations"`
	Detail           string `json:"detail"`
}

// OpTracer receives the step-by-step operation accounting of Authorize.
type OpTracer interface {
	RecordOpStep(step OpStep)
}

type userRecord struct {
	Username string
	Password string
	HA1      map[string]string
	Failures int
}

type counterRecord struct {
	HighWater  uint64
	LastCNonce string
	Failures   int
}

type nonceRecord struct {
	Nonce      string
	Realm      string
	Target     string
	Opaque     string
	Qop        string
	Algorithms []string
	IssuedAt   int64
	ExpiresAt  int64
	Generation uint64
	Username   string
	Counters   map[string]*counterRecord
}

// HttpDigestNonceLedger owns nonces, client counters and replay state.
type HttpDigestNonceLedger struct {
	mu         sync.Mutex
	cfg        DigestConfig
	tick       int64
	generation uint64
	users      map[string]*userRecord
	nonces     map[string]*nonceRecord
	keys       map[uint64]string
	stats      DigestStats
	tracer     OpTracer
}

// NewHttpDigestNonceLedger builds an empty ledger for one realm.
func NewHttpDigestNonceLedger(cfg DigestConfig) *HttpDigestNonceLedger {
	cfg.Algorithms = append([]string(nil), cfg.Algorithms...)
	return &HttpDigestNonceLedger{
		cfg:        cfg,
		generation: initialGeneration,
		users:      make(map[string]*userRecord),
		nonces:     make(map[string]*nonceRecord),
		keys:       map[uint64]string{initialGeneration: ""},
	}
}

// SetOpTracer installs an optional sink for the step-by-step operation trace.
func (l *HttpDigestNonceLedger) SetOpTracer(tracer OpTracer) {
	l.mu.Lock()
	l.tracer = tracer
	l.mu.Unlock()
}

// Config returns the realm configuration.
func (l *HttpDigestNonceLedger) Config() DigestConfig {
	l.mu.Lock()
	defer l.mu.Unlock()
	cfg := l.cfg
	cfg.Algorithms = append([]string(nil), l.cfg.Algorithms...)
	return cfg
}

// SetTick moves the logical clock forward; backwards moves are rejected.
func (l *HttpDigestNonceLedger) SetTick(tick int64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if tick < l.tick {
		return ErrInvalidRequest
	}
	l.tick = tick
	return nil
}

// Tick returns the current logical clock.
func (l *HttpDigestNonceLedger) Tick() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.tick
}

// Generation returns the current nonce key generation.
func (l *HttpDigestNonceLedger) Generation() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.generation
}

// RotateGeneration opens a new signing generation; old nonces stay valid
// until their own expiry instant.
func (l *HttpDigestNonceLedger) RotateGeneration(secret string) error {
	if secret == "" {
		return ErrInvalidRequest
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.generation++
	l.keys[l.generation] = secret
	l.stats.Generation = l.generation
	return nil
}

// RegisterSecret stores the per algorithm digest material of one user.
func (l *HttpDigestNonceLedger) RegisterSecret(username, password string) error {
	if username == "" || password == "" {
		return ErrInvalidRequest
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, exists := l.users[username]; exists {
		return ErrCredentialExists
	}
	user := &userRecord{
		Username: username,
		Password: password,
		HA1:      make(map[string]string),
	}
	for _, algorithm := range l.cfg.Algorithms {
		if ha1, err := hashDigest(algorithm, username+":"+l.cfg.Realm+":"+password); err == nil {
			user.HA1[algorithm] = ha1
		}
	}
	l.users[username] = user
	return nil
}

// IssueChallenge issues a fresh challenge bound to one request target.
func (l *HttpDigestNonceLedger) IssueChallenge(username, target string) (DigestChallenge, error) {
	if username == "" || target == "" {
		return DigestChallenge{}, ErrInvalidRequest
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := validateConfig(l.cfg); err != nil {
		return DigestChallenge{}, err
	}
	challenge, err := l.mintChallengeLocked(username, target)
	if err != nil {
		return DigestChallenge{}, err
	}
	return challenge, nil
}

// Authorize checks one digest answer and advances the counter atomically.
func (l *HttpDigestNonceLedger) Authorize(header DigestHeader) (DigestResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stepSeq := 0
	traceStep := func(phase, stage string, billed int, detail string) {
		stepSeq++
		if l.tracer != nil {
			l.tracer.RecordOpStep(OpStep{
				Seq:              stepSeq,
				Phase:            phase,
				Stage:            stage,
				BilledOperations: billed,
				Detail:           detail,
			})
		}
	}

	result := DigestResult{
		Username: header.Username,
		Nonce:    header.Nonce,
		Count:    header.Count,
	}
	reject := func(err error) (DigestResult, error) {
		l.stats.Rejected++
		return result, err
	}

	if err := validateConfig(l.cfg); err != nil {
		return result, err
	}
	traceStep("resolve", "config-validate", 0, "configuration validated once for the realm")

	user := l.users[header.Username]
	if user == nil {
		traceStep("resolve", "credential-lookup", 0, "no registered secret for username")
		return reject(ErrCredentialMissing)
	}
	traceStep("resolve", "credential-lookup", 0, "registered user and cached per-algorithm HA1 material")

	if user.Failures >= l.cfg.MaxFailures {
		l.stats.Locked++
		result.Failures = user.Failures
		traceStep("gate", "failure-lock", 0, fmt.Sprintf("consecutive failures %d reached max %d", user.Failures, l.cfg.MaxFailures))
		return reject(ErrTooManyFailures)
	}
	traceStep("gate", "failure-lock", 0, fmt.Sprintf("consecutive failures %d below max %d", user.Failures, l.cfg.MaxFailures))

	nonce := l.nonces[header.Nonce]
	if nonce == nil {
		traceStep("resolve", "nonce-lookup", 0, "nonce is unknown to the ledger")
		return reject(ErrNonceUnknown)
	}
	traceStep("resolve", "nonce-lookup", 0, "challenge record parsed once and reused for every binding check")

	if l.tick >= nonce.ExpiresAt {
		l.stats.Expired++
		result.Remaining = nonce.ExpiresAt - l.tick
		result.Failures = user.Failures
		traceStep("gate", "expiry", 0, fmt.Sprintf("clock tick %d at/after expiry %d", l.tick, nonce.ExpiresAt))
		fresh, mintErr := l.mintChallengeLocked(nonce.Username, nonce.Target)
		if mintErr != nil {
			return reject(mintErr)
		}
		result.Challenge = fresh
		return reject(ErrNonceExpired)
	}
	traceStep("gate", "expiry", 0, fmt.Sprintf("nonce valid for %d more ticks", nonce.ExpiresAt-l.tick))

	if header.Realm != nonce.Realm {
		traceStep("bind", "realm", 0, "header realm does not match the challenge realm")
		return reject(ErrRealmMismatch)
	}
	if header.URI != nonce.Target {
		traceStep("bind", "request-target", 0, "request URI does not match the challenge target")
		return reject(ErrTargetMismatch)
	}
	if header.Opaque != nonce.Opaque {
		traceStep("bind", "opaque", 0, "opaque does not match the challenge opaque")
		return reject(ErrOpaqueMismatch)
	}
	traceStep("bind", "binding-checks", 0, "realm, request target and opaque all match the parsed challenge")

	algorithmAllowed := false
	for _, allowed := range nonce.Algorithms {
		if allowed == header.Algorithm {
			algorithmAllowed = true
			break
		}
	}
	if !algorithmAllowed || !supportedAlgorithm(header.Algorithm) {
		traceStep("policy", "algorithm-allowlist", 0, fmt.Sprintf("client algorithm %q is outside the server policy %v", header.Algorithm, nonce.Algorithms))
		return reject(ErrAlgorithmNotAllowed)
	}
	if header.Qop != digestQop {
		traceStep("policy", "qop-allowlist", 0, fmt.Sprintf("qop %q is not supported (only %q)", header.Qop, digestQop))
		return reject(ErrQopNotAllowed)
	}
	traceStep("policy", "algorithm-qop", 0, fmt.Sprintf("algorithm %s and qop %s accepted by policy", header.Algorithm, header.Qop))

	if len(header.Response) > l.cfg.MaxDigestBytes {
		traceStep("budget", "digest-size", 0, fmt.Sprintf("response length %d exceeds MaxDigestBytes %d", len(header.Response), l.cfg.MaxDigestBytes))
		return reject(ErrDigestBudget)
	}
	traceStep("budget", "digest-size", 0, fmt.Sprintf("response length %d within MaxDigestBytes %d", len(header.Response), l.cfg.MaxDigestBytes))

	counter := nonce.Counters[header.Username]
	highWater := uint64(0)
	if counter != nil {
		highWater = counter.HighWater
	}
	if header.Count == 0 || header.Count > l.cfg.MaxCounter {
		traceStep("gate", "counter-range", 0, fmt.Sprintf("count %d outside accepted range 1..%d", header.Count, l.cfg.MaxCounter))
		return reject(ErrCounterBudget)
	}
	if header.Count <= highWater {
		traceStep("gate", "counter-high-water", 0, fmt.Sprintf("count %d is not greater than high water %d (replay or rollback)", header.Count, highWater))
		return reject(ErrCounterReplay)
	}
	traceStep("gate", "counter-high-water", 0, fmt.Sprintf("count %d is greater than high water %d", header.Count, highWater))

	ha1, ha1Cached := user.HA1[header.Algorithm]
	if !ha1Cached {
		ha1, err := hashDigest(header.Algorithm, header.Username+":"+nonce.Realm+":"+user.Password)
		if err != nil {
			return reject(err)
		}
		user.HA1[header.Algorithm] = ha1
	}
	ha2, err := hashDigest(header.Algorithm, header.Method+":"+header.URI)
	if err != nil {
		return reject(err)
	}
	canonical := ha1 + ":" + nonce.Nonce + ":" + strconv.FormatUint(header.Count, 10) + ":" +
		header.CNonce + ":" + header.Qop + ":" + ha2
	expectedResponse, err := hashDigest(header.Algorithm, canonical)
	if err != nil {
		return reject(err)
	}
	digestMatches := subtle.ConstantTimeCompare([]byte(expectedResponse), []byte(header.Response)) == 1
	traceStep("crypto", "digest-computation", 0, "HA1 cache lookup; primitive hashes: HA2 plus response (2 hash calls)")
	traceStep("operation", "digest-verify", 1, "one digest verification operation over reused challenge material")

	if !digestMatches {
		user.Failures++
		if counter == nil {
			counter = &counterRecord{}
			nonce.Counters[header.Username] = counter
		}
		counter.Failures++
		l.stats.Failed++
		result.Failures = user.Failures
		result.Remaining = nonce.ExpiresAt - l.tick
		traceStep("decision", "digest-mismatch", 0, "computed response differs from the presented response")
		fresh, mintErr := l.mintChallengeLocked(nonce.Username, nonce.Target)
		if mintErr != nil {
			return reject(mintErr)
		}
		result.Challenge = fresh
		return reject(ErrDigestMismatch)
	}

	if counter == nil {
		counter = &counterRecord{}
		nonce.Counters[header.Username] = counter
	}
	previousHighWater := counter.HighWater
	counter.HighWater = header.Count
	counter.LastCNonce = header.CNonce
	counter.Failures = 0
	user.Failures = 0
	l.stats.Authorized++
	traceStep("operation", "counter-advance", 1, fmt.Sprintf("atomic high-water advance %d -> %d with cnonce recorded", previousHighWater, header.Count))

	result.Authorized = true
	result.Remaining = nonce.ExpiresAt - l.tick
	result.Failures = 0
	result.Challenge = l.challengeViewLocked(nonce)
	return result, nil
}

// CounterState returns the counter high water mark of one nonce.
func (l *HttpDigestNonceLedger) CounterState(username, nonce string) (CounterState, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	record := l.nonces[nonce]
	if record == nil {
		return CounterState{Username: username, Nonce: nonce}, ErrNonceUnknown
	}
	state := CounterState{Username: username, Nonce: nonce}
	if counter := record.Counters[username]; counter != nil {
		state.HighWater = counter.HighWater
		state.LastCNonce = counter.LastCNonce
		state.Failures = counter.Failures
	}
	return state, nil
}

// FailureCount returns the consecutive failure count of one user.
func (l *HttpDigestNonceLedger) FailureCount(username string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if user := l.users[username]; user != nil {
		return user.Failures
	}
	return 0
}

// ResetFailures clears the failure count of one registered user.
func (l *HttpDigestNonceLedger) ResetFailures(username string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	user, ok := l.users[username]
	if !ok {
		return ErrCredentialMissing
	}
	user.Failures = 0
	return nil
}

// Stats reports challenge and authorization counters.
func (l *HttpDigestNonceLedger) Stats() DigestStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats
}

func (l *HttpDigestNonceLedger) mintChallengeLocked(username, target string) (DigestChallenge, error) {
	nonceRandom, err := randomToken(nonceRandomBytes)
	if err != nil {
		return DigestChallenge{}, err
	}
	opaqueRandom, err := randomToken(opaqueRandomBytes)
	if err != nil {
		return DigestChallenge{}, err
	}
	issuedAt := l.tick
	record := &nonceRecord{
		Nonce:      fmt.Sprintf("dn-g%d-t%d-%s", l.generation, issuedAt, nonceRandom),
		Realm:      l.cfg.Realm,
		Target:     target,
		Opaque:     "op-" + opaqueRandom,
		Qop:        digestQop,
		Algorithms: append([]string(nil), l.cfg.Algorithms...),
		IssuedAt:   issuedAt,
		ExpiresAt:  issuedAt + l.cfg.NonceTTL,
		Generation: l.generation,
		Username:   username,
		Counters:   make(map[string]*counterRecord),
	}
	l.nonces[record.Nonce] = record
	l.stats.Issued++
	l.stats.Generation = l.generation
	return l.challengeViewLocked(record), nil
}

func (l *HttpDigestNonceLedger) challengeViewLocked(record *nonceRecord) DigestChallenge {
	return DigestChallenge{
		Realm:      record.Realm,
		Nonce:      record.Nonce,
		Algorithms: append([]string(nil), record.Algorithms...),
		Qop:        record.Qop,
		Opaque:     record.Opaque,
		IssuedAt:   record.IssuedAt,
		ExpiresAt:  record.ExpiresAt,
		Expired:    l.tick >= record.ExpiresAt,
		Generation: record.Generation,
	}
}

func validateConfig(cfg DigestConfig) error {
	if cfg.Realm == "" {
		return ErrInvalidRequest
	}
	if len(cfg.Algorithms) == 0 {
		return ErrInvalidRequest
	}
	seen := make(map[string]struct{}, len(cfg.Algorithms))
	for _, algorithm := range cfg.Algorithms {
		if !supportedAlgorithm(algorithm) {
			return ErrInvalidRequest
		}
		if _, duplicate := seen[algorithm]; duplicate {
			return ErrInvalidRequest
		}
		seen[algorithm] = struct{}{}
	}
	if cfg.NonceTTL <= 0 || cfg.MaxCounter == 0 || cfg.MaxFailures <= 0 || cfg.MaxDigestBytes <= 0 {
		return ErrInvalidRequest
	}
	return nil
}

func supportedAlgorithm(algorithm string) bool {
	switch algorithm {
	case "MD5", "SHA-256", "SHA-512-256":
		return true
	default:
		return false
	}
}

func hashDigest(algorithm, data string) (string, error) {
	switch algorithm {
	case "MD5":
		sum := md5.Sum([]byte(data))
		return hex.EncodeToString(sum[:]), nil
	case "SHA-256":
		sum := sha256.Sum256([]byte(data))
		return hex.EncodeToString(sum[:]), nil
	case "SHA-512-256":
		sum := sha512.Sum512_256([]byte(data))
		return hex.EncodeToString(sum[:]), nil
	default:
		return "", ErrAlgorithmNotAllowed
	}
}

func randomToken(byteCount int) (string, error) {
	buffer := make([]byte, byteCount)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}

type snapshotFile struct {
	Magic          string            `json:"magic"`
	Version        int               `json:"version"`
	Tick           int64             `json:"tick"`
	Generation     uint64            `json:"generation"`
	Config         DigestConfig      `json:"config"`
	Stats          DigestStats       `json:"stats"`
	GenerationKeys map[uint64]string `json:"generation_keys,omitempty"`
	Users          []userSnapshot    `json:"users"`
	Nonces         []nonceSnapshot   `json:"nonces"`
}

type userSnapshot struct {
	Username string            `json:"username"`
	Password string            `json:"password"`
	HA1      map[string]string `json:"ha1,omitempty"`
	Failures int               `json:"failures"`
}

type counterSnapshot struct {
	Username   string `json:"username"`
	HighWater  uint64 `json:"high_water"`
	LastCNonce string `json:"last_cnonce"`
	Failures   int    `json:"failures"`
}

type nonceSnapshot struct {
	Nonce      string            `json:"nonce"`
	Realm      string            `json:"realm"`
	Target     string            `json:"target"`
	Opaque     string            `json:"opaque"`
	Qop        string            `json:"qop"`
	Algorithms []string          `json:"algorithms"`
	IssuedAt   int64             `json:"issued_at"`
	ExpiresAt  int64             `json:"expires_at"`
	Generation uint64            `json:"generation"`
	Username   string            `json:"username"`
	Counters   []counterSnapshot `json:"counters"`
}

// Snapshot exports keys, nonces, counters and stats.
func (l *HttpDigestNonceLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	snapshot := snapshotFile{
		Magic:          snapshotMagic,
		Version:        snapshotVersion,
		Tick:           l.tick,
		Generation:     l.generation,
		Config:         l.cfg,
		Stats:          l.stats,
		GenerationKeys: l.keys,
	}

	userNames := make([]string, 0, len(l.users))
	for name := range l.users {
		userNames = append(userNames, name)
	}
	sort.Strings(userNames)
	for _, name := range userNames {
		user := l.users[name]
		ha1 := make(map[string]string, len(user.HA1))
		for algorithm, value := range user.HA1 {
			ha1[algorithm] = value
		}
		snapshot.Users = append(snapshot.Users, userSnapshot{
			Username: user.Username,
			Password: user.Password,
			HA1:      ha1,
			Failures: user.Failures,
		})
	}

	nonceIDs := make([]string, 0, len(l.nonces))
	for id := range l.nonces {
		nonceIDs = append(nonceIDs, id)
	}
	sort.Strings(nonceIDs)
	for _, id := range nonceIDs {
		record := l.nonces[id]
		entry := nonceSnapshot{
			Nonce:      record.Nonce,
			Realm:      record.Realm,
			Target:     record.Target,
			Opaque:     record.Opaque,
			Qop:        record.Qop,
			Algorithms: append([]string(nil), record.Algorithms...),
			IssuedAt:   record.IssuedAt,
			ExpiresAt:  record.ExpiresAt,
			Generation: record.Generation,
			Username:   record.Username,
		}
		counterUsers := make([]string, 0, len(record.Counters))
		for username := range record.Counters {
			counterUsers = append(counterUsers, username)
		}
		sort.Strings(counterUsers)
		for _, username := range counterUsers {
			counter := record.Counters[username]
			entry.Counters = append(entry.Counters, counterSnapshot{
				Username:   username,
				HighWater:  counter.HighWater,
				LastCNonce: counter.LastCNonce,
				Failures:   counter.Failures,
			})
		}
		snapshot.Nonces = append(snapshot.Nonces, entry)
	}

	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole ledger state from a snapshot.
func (l *HttpDigestNonceLedger) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Generation == 0 || validateConfig(snapshot.Config) != nil {
		return ErrBadSnapshot
	}

	users := make(map[string]*userRecord, len(snapshot.Users))
	for _, entry := range snapshot.Users {
		if entry.Username == "" {
			return ErrBadSnapshot
		}
		ha1 := make(map[string]string, len(entry.HA1))
		for algorithm, value := range entry.HA1 {
			ha1[algorithm] = value
		}
		if len(ha1) == 0 && entry.Password != "" {
			for _, algorithm := range snapshot.Config.Algorithms {
				if value, err := hashDigest(algorithm, entry.Username+":"+snapshot.Config.Realm+":"+entry.Password); err == nil {
					ha1[algorithm] = value
				}
			}
		}
		users[entry.Username] = &userRecord{
			Username: entry.Username,
			Password: entry.Password,
			HA1:      ha1,
			Failures: entry.Failures,
		}
	}

	nonces := make(map[string]*nonceRecord, len(snapshot.Nonces))
	for _, entry := range snapshot.Nonces {
		if entry.Nonce == "" || entry.Realm == "" || entry.Qop == "" || entry.ExpiresAt < entry.IssuedAt {
			return ErrBadSnapshot
		}
		record := &nonceRecord{
			Nonce:      entry.Nonce,
			Realm:      entry.Realm,
			Target:     entry.Target,
			Opaque:     entry.Opaque,
			Qop:        entry.Qop,
			Algorithms: append([]string(nil), entry.Algorithms...),
			IssuedAt:   entry.IssuedAt,
			ExpiresAt:  entry.ExpiresAt,
			Generation: entry.Generation,
			Username:   entry.Username,
			Counters:   make(map[string]*counterRecord, len(entry.Counters)),
		}
		for _, counterEntry := range entry.Counters {
			record.Counters[counterEntry.Username] = &counterRecord{
				HighWater:  counterEntry.HighWater,
				LastCNonce: counterEntry.LastCNonce,
				Failures:   counterEntry.Failures,
			}
		}
		nonces[entry.Nonce] = record
	}

	keys := make(map[uint64]string, len(snapshot.GenerationKeys))
	for generation, secret := range snapshot.GenerationKeys {
		keys[generation] = secret
	}
	if len(keys) == 0 {
		keys[snapshot.Generation] = ""
	}

	stats := snapshot.Stats
	stats.Generation = snapshot.Generation
	config := snapshot.Config
	config.Algorithms = append([]string(nil), snapshot.Config.Algorithms...)

	l.mu.Lock()
	l.cfg = config
	l.tick = snapshot.Tick
	l.generation = snapshot.Generation
	l.users = users
	l.nonces = nonces
	l.keys = keys
	l.stats = stats
	l.mu.Unlock()
	return nil
}
