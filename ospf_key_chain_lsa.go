package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while installing keys, authenticating packets and deciding
// whether a link state advertisement is newer than the installed instance.
var (
	ErrBadConfig       = errors.New("invalid key chain configuration")
	ErrKeyExists       = errors.New("key identifier already installed")
	ErrKeyBudget       = errors.New("key chain budget exhausted")
	ErrUnknownKey      = errors.New("key identifier not installed")
	ErrBadKey          = errors.New("invalid key entry")
	ErrNoSendKey       = errors.New("no key active for sending")
	ErrKeyNotAccepting = errors.New("key not inside accept window")
	ErrBadDigest       = errors.New("message digest mismatch")
	ErrReplay          = errors.New("sequence below accepted high water")
	ErrSeqTooFar       = errors.New("sequence outside replay window")
	ErrBadLSA          = errors.New("invalid link state advertisement")
	ErrBadAge          = errors.New("invalid age advance")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// Actions reported by ReceiveLSA.
const (
	LSAInstalled = "installed"
	LSADiscarded = "discarded"
	LSARefreshed = "refreshed"
)

// OspfKeyEntry is one key of an interface key chain. SendFrom/SendUntil and
// AcceptFrom/AcceptUntil are logical timestamps; Material is the key material
// used to derive the protocol message digest.
type OspfKeyEntry struct {
	ID          int
	Algorithm   string
	Material    string
	SendFrom    int64
	SendUntil   int64
	AcceptFrom  int64
	AcceptUntil int64
}

// OspfKeyChainConfig carries the initial key chain, the self-originated router
// identifier and the hard limits applied to keys, clock skew, LSA age and the
// replay window.
type OspfKeyChainConfig struct {
	Keys         []OspfKeyEntry
	SelfRouter   string
	MaxKeys      int
	MaxClockSkew int64
	MaxLSAge     int
	ReplayWindow uint64
}

// OspfLSAKey identifies one link state advertisement instance.
type OspfLSAKey struct {
	Type        int
	LinkStateID string
	Origin      string
}

// OspfLSA is a link state advertisement triple: sequence number, checksum and
// age.
type OspfLSA struct {
	Type        int
	LinkStateID string
	Origin      string
	Seq         uint32
	Checksum    uint32
	Age         int
}

// OspfLSAOutcome reports the decision taken for one received advertisement.
type OspfLSAOutcome struct {
	Action    string
	Installed OspfLSA
	Previous  OspfLSA
}

// OspfStats reports counters for accepted and rejected packets and
// advertisements.
type OspfStats struct {
	PacketsAccepted int
	PacketsRejected int
	Replays         int
	LSAsInstalled   int
	LSAsDiscarded   int
	Fightbacks      int
	KeysActive      int
}

// OspfKeyChainLsa models an OSPFv2 interface key chain together with the link
// state database it protects.
type OspfKeyChainLsa struct {
	cfg OspfKeyChainConfig
	now int64
	mu  sync.Mutex
}

// NewOspfKeyChainLsa builds a key chain and an empty link state database from
// the supplied configuration.
func NewOspfKeyChainLsa(cfg OspfKeyChainConfig) (*OspfKeyChainLsa, error) {
	return nil, errNotImplemented
}

// SetNow moves the logical clock used for key windows and LSA aging.
func (o *OspfKeyChainLsa) SetNow(now int64) {
}

// InstallKey adds one key to the chain after checking its windows and the key
// budget.
func (o *OspfKeyChainLsa) InstallKey(key OspfKeyEntry) error {
	return errNotImplemented
}

// RemoveKey drops one key from the chain.
func (o *OspfKeyChainLsa) RemoveKey(id int) error {
	return errNotImplemented
}

// SendKey returns the key selected for sending at the current logical time.
func (o *OspfKeyChainLsa) SendKey() (OspfKeyEntry, error) {
	return OspfKeyEntry{}, errNotImplemented
}

// AcceptingKeyIDs returns the sorted identifiers of keys whose accept window
// contains the current logical time, accounting for the allowed clock skew.
func (o *OspfKeyChainLsa) AcceptingKeyIDs() []int {
	return nil
}

// DigestFor derives the expected protocol message digest of a payload under
// one installed key.
func (o *OspfKeyChainLsa) DigestFor(keyID int, payload string) (string, error) {
	return "", errNotImplemented
}

// Receive authenticates one protocol packet from a neighbor, checks the
// monotonic encryption sequence and advances the accepted high water.
func (o *OspfKeyChainLsa) Receive(neighbor string, keyID int, seq uint64, digest, payload string) error {
	return errNotImplemented
}

// NeighborHighWater returns the highest accepted encryption sequence of one
// neighbor.
func (o *OspfKeyChainLsa) NeighborHighWater(neighbor string) (uint64, bool) {
	return 0, false
}

// ReceiveLSA compares an advertisement against the installed instance using
// the sequence, checksum and age triple and installs it when it is newer.
func (o *OspfKeyChainLsa) ReceiveLSA(lsa OspfLSA) (OspfLSAOutcome, error) {
	return OspfLSAOutcome{}, errNotImplemented
}

// InstalledLSA returns the currently installed advertisement for one identity.
func (o *OspfKeyChainLsa) InstalledLSA(key OspfLSAKey) (OspfLSA, bool) {
	return OspfLSA{}, false
}

// AgeTick advances the age of every installed advertisement and flushes the
// instances that reach the maximum age.
func (o *OspfKeyChainLsa) AgeTick(delta int) error {
	return errNotImplemented
}

// Snapshot serialises keys, advertisements, neighbor high waters and counters.
func (o *OspfKeyChainLsa) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces keys, advertisements, high waters and counters from a
// snapshot while leaving the current logical clock untouched.
func (o *OspfKeyChainLsa) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the authentication and advertisement counters.
func (o *OspfKeyChainLsa) Stats() OspfStats {
	return OspfStats{}
}
