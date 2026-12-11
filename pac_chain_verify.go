package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the PAC chain verifier.
var (
	ErrInvalidArgument   = errors.New("invalid argument")
	ErrRealmUnknown      = errors.New("realm key unknown")
	ErrRealmKeyRegressed = errors.New("realm key generation must advance")
	ErrPACUnknown        = errors.New("pac buffer not found")
	ErrPACCap            = errors.New("pac buffer capacity exhausted")
	ErrPACRetired        = errors.New("pac buffer retired")
	ErrPACSealed         = errors.New("pac buffer is signed and immutable")
	ErrPACBytes          = errors.New("pac group bytes exceed the buffer budget")
	ErrParentDraft       = errors.New("parent pac is not signed")
	ErrChainBreak        = errors.New("parent pac is not part of a chain")
	ErrChainBroken       = errors.New("chain link is broken")
	ErrChainDepth        = errors.New("chain depth exceeded")
	ErrGroupDuplicate    = errors.New("group already present")
	ErrGroupUnknown      = errors.New("group not present")
	ErrGroupBudget       = errors.New("group budget exhausted")
	ErrExpansionCap      = errors.New("group expansion budget exhausted")
	ErrParentSubset      = errors.New("parent groups must remain present")
	ErrStaleSignature    = errors.New("pac signature belongs to an old realm key generation")
	ErrBadLedger         = errors.New("malformed ledger")
)

// PAC buffer and chain states.
const (
	PACDraft    = "draft"
	PACSigned   = "signed"
	PACRetired  = "retired"
	ChainIntact = "intact"
	ChainBroken = "broken"
)

const pacLedgerMagic = "gsb-batch69-pac-chain-ledger"
const pacLedgerVersion = 1

// ChainLimits bounds one PAC chain verifier. MaxGroups is the total group
// budget of one PAC buffer, MaxExpansion the number of groups one hop may add,
// MaxPACBytes the byte budget of the group names in one buffer, and
// MaxComparePerVerify the number of chain links one verification may inspect.
type ChainLimits struct {
	MaxPACs             int
	MaxGroups           int
	MaxExpansion        int
	MaxChainDepth       int
	MaxPACBytes         int
	MaxComparePerVerify int
}

// PACView is the externally visible state of one PAC buffer. Generation is the
// realm key generation attached at signing time and is zero while the buffer is
// still a draft.
type PACView struct {
	PACID      string
	Principal  string
	Realm      string
	ParentID   string
	Depth      int
	Groups     []string
	Generation uint64
	State      string
	ChainState string
}

// PACLink is one link of a PAC chain, reported from root to leaf.
type PACLink struct {
	PACID      string
	Principal  string
	Realm      string
	Generation uint64
	Depth      int
	Groups     int
	Added      int
}

// VerifyResult is the identity carried by a successfully verified chain.
type VerifyResult struct {
	PACID      string
	Principal  string
	Realm      string
	Groups     []string
	Links      int
	Generation uint64
	Valid      bool
}

// ChainStats counts the activity of one verifier.
type ChainStats struct {
	Realms       int
	PACs         int
	DraftPACs    int
	SignedPACs   int
	RetiredPACs  int
	BrokenChains int
	Verifies     int
	Rejected     int
	GroupRejects int
	StaleRejects int
	Comparisons  int
}

// pacEntry is one PAC buffer and the chain state that is not part of its public
// view.
type pacEntry struct {
	view pacView
}

// pacView is the private record of one PAC buffer.
type pacView struct {
	PACView
	added  int
	digest uint64
}

// PacChainVerifier validates a chain of PAC buffers whose group sets expand hop
// by hop and whose signatures must match the current realm key generation.
type PacChainVerifier struct {
	cfg    ChainLimits
	mu     sync.Mutex
	seq    uint64
	nextID uint64
	realms map[string]uint64
	pacs   map[string]*pacEntry
	stats  ChainStats
}

type ledgerPACRecord struct {
	View   PACView `json:"view"`
	Added  int     `json:"added"`
	Digest uint64  `json:"digest"`
}

type pacLedgerDocument struct {
	Magic     string               `json:"magic"`
	Version   int                  `json:"version"`
	Seq       uint64               `json:"seq"`
	NextPACID uint64               `json:"next_pac_id"`
	Limits    ChainLimits          `json:"limits"`
	Realms    map[string]uint64    `json:"realms"`
	Stats     ChainStats           `json:"stats"`
	Records   []ledgerPACRecord    `json:"records"`
	entries   map[string]*pacEntry `json:"-"`
}

// NewPacChainVerifier builds an empty verifier with the given bounds.
func NewPacChainVerifier(cfg ChainLimits) *PacChainVerifier {
	return &PacChainVerifier{
		cfg:    cfg,
		realms: make(map[string]uint64),
		pacs:   make(map[string]*pacEntry),
	}
}

// ApplyLimits replaces the bounds of the verifier.
func (v *PacChainVerifier) ApplyLimits(limits ChainLimits) error {
	if !validChainLimits(limits) {
		return fmt.Errorf("%w: all chain limits must be positive", ErrInvalidArgument)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.cfg = limits
	v.seq++
	return nil
}

// Limits returns the bounds the verifier was built with.
func (v *PacChainVerifier) Limits() ChainLimits {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.cfg
}

// AdvanceRealmKey sets or advances the key generation of one realm. An existing
// realm only accepts a strictly greater generation.
func (v *PacChainVerifier) AdvanceRealmKey(realm string, generation uint64) error {
	if realm == "" || generation == 0 {
		return fmt.Errorf("%w: realm and positive generation are required", ErrInvalidArgument)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	current, exists := v.realms[realm]
	if exists && generation <= current {
		return fmt.Errorf("%w: realm %q is at generation %d", ErrRealmKeyRegressed, realm, current)
	}
	v.realms[realm] = generation
	v.seq++
	return nil
}

// RealmKey reports the current key generation of one realm.
func (v *PacChainVerifier) RealmKey(realm string) (uint64, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	generation, ok := v.realms[realm]
	return generation, ok
}

// OpenPAC creates a draft PAC buffer. A root buffer has an empty parent, while
// a child buffer must name a signed parent and must repeat the parent groups
// while adding at most MaxExpansion new groups.
func (v *PacChainVerifier) OpenPAC(principal, realm, parentID string, groups []string) (PACView, error) {
	if principal == "" || realm == "" {
		return PACView{}, fmt.Errorf("%w: principal and realm are required", ErrInvalidArgument)
	}
	v.mu.Lock()
	defer v.mu.Unlock()

	if len(v.pacs) >= v.cfg.MaxPACs {
		return PACView{}, v.rejectLocked(ErrPACCap)
	}

	var parent *pacEntry
	depth := 0
	if parentID != "" {
		parent = v.pacs[parentID]
		if parent == nil {
			return PACView{}, v.rejectLocked(ErrChainBreak)
		}
		if err := v.usableParentChainLocked(parent); err != nil {
			return PACView{}, v.rejectLocked(err)
		}
		depth = parent.view.Depth + 1
		if depth > v.cfg.MaxChainDepth {
			return PACView{}, v.rejectLocked(ErrChainDepth)
		}
	}

	normalized, err := canonicalGroups(v.cfg, groups)
	if err != nil {
		return PACView{}, v.rejectGroupLocked(err)
	}

	added := 0
	if parent != nil {
		if !containsSortedSubset(normalized, parent.view.Groups) {
			return PACView{}, v.rejectGroupLocked(ErrParentSubset)
		}
		parentGroups := stringSet(parent.view.Groups)
		for _, group := range normalized {
			if _, inherited := parentGroups[group]; !inherited {
				added++
			}
		}
		if added > v.cfg.MaxExpansion {
			return PACView{}, v.rejectGroupLocked(fmt.Errorf("%w: %d new groups exceed %d", ErrExpansionCap, added, v.cfg.MaxExpansion))
		}
	}

	v.nextID++
	pacID := fmt.Sprintf("PAC-%012d", v.nextID)
	entry := &pacEntry{view: pacView{
		PACView: PACView{
			PACID:      pacID,
			Principal:  principal,
			Realm:      realm,
			ParentID:   parentID,
			Depth:      depth,
			Groups:     normalized,
			Generation: 0,
			State:      PACDraft,
			ChainState: ChainIntact,
		},
		added: added,
	}}
	v.pacs[pacID] = entry
	v.seq++
	return entry.publicView(), nil
}

// ExtendGroups adds groups to one draft PAC buffer without exceeding the
// single-hop expansion budget or the total group budget.
func (v *PacChainVerifier) ExtendGroups(pacID string, groups []string) (PACView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry := v.pacs[pacID]
	if entry == nil {
		return PACView{}, v.rejectLocked(ErrPACUnknown)
	}
	if entry.view.State != PACDraft {
		return PACView{}, v.rejectLocked(ErrPACSealed)
	}

	merged, newGroups, err := mergeGroupNames(entry.view.Groups, groups)
	if err != nil {
		return PACView{}, v.rejectGroupLocked(err)
	}
	if len(merged) > v.cfg.MaxGroups {
		return PACView{}, v.rejectGroupLocked(fmt.Errorf("%w: %d groups exceed %d", ErrGroupBudget, len(merged), v.cfg.MaxGroups))
	}
	if bytes := groupByteCount(merged); bytes > v.cfg.MaxPACBytes {
		return PACView{}, v.rejectGroupLocked(fmt.Errorf("%w: %d bytes exceed %d", ErrPACBytes, bytes, v.cfg.MaxPACBytes))
	}
	if entry.view.added+len(newGroups) > v.cfg.MaxExpansion {
		return PACView{}, v.rejectGroupLocked(fmt.Errorf("%w: hop adds %d groups, limit %d", ErrExpansionCap, entry.view.added+len(newGroups), v.cfg.MaxExpansion))
	}

	entry.view.Groups = merged
	entry.view.added += len(newGroups)
	v.seq++
	return entry.publicView(), nil
}

// TrimGroups removes groups from one draft PAC buffer while keeping every
// group inherited from the parent.
func (v *PacChainVerifier) TrimGroups(pacID string, groups []string) (PACView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry := v.pacs[pacID]
	if entry == nil {
		return PACView{}, v.rejectLocked(ErrPACUnknown)
	}
	if entry.view.State != PACDraft {
		return PACView{}, v.rejectLocked(ErrPACSealed)
	}
	if len(groups) == 0 {
		return entry.publicView(), nil
	}

	current := stringSet(entry.view.Groups)
	removals := make(map[string]struct{}, len(groups))
	for _, group := range groups {
		if group == "" {
			return PACView{}, v.rejectGroupLocked(fmt.Errorf("%w: empty group name", ErrInvalidArgument))
		}
		if _, ok := current[group]; !ok {
			return PACView{}, v.rejectGroupLocked(fmt.Errorf("%w: %q", ErrGroupUnknown, group))
		}
		removals[group] = struct{}{}
	}

	if entry.view.ParentID != "" {
		parent := v.pacs[entry.view.ParentID]
		if parent != nil {
			for _, inherited := range parent.view.Groups {
				if _, removing := removals[inherited]; removing {
					return PACView{}, v.rejectGroupLocked(ErrParentSubset)
				}
			}
		}
	}

	remaining := make([]string, 0, len(entry.view.Groups))
	for _, group := range entry.view.Groups {
		if _, remove := removals[group]; remove {
			continue
		}
		remaining = append(remaining, group)
	}
	sort.Strings(remaining)
	entry.view.Groups = remaining
	v.seq++
	return entry.publicView(), nil
}

// SignPAC moves one draft buffer to signed and attaches the current realm key
// generation.
func (v *PacChainVerifier) SignPAC(pacID string) (PACView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry := v.pacs[pacID]
	if entry == nil {
		return PACView{}, v.rejectLocked(ErrPACUnknown)
	}
	switch entry.view.State {
	case PACSigned:
		return PACView{}, v.rejectLocked(ErrPACSealed)
	case PACRetired:
		return PACView{}, v.rejectLocked(ErrPACRetired)
	case PACDraft:
	default:
		return PACView{}, v.rejectLocked(fmt.Errorf("%w: unknown pac state %q", ErrInvalidArgument, entry.view.State))
	}

	generation, ok := v.realms[entry.view.Realm]
	if !ok {
		generation = 1
		v.realms[entry.view.Realm] = generation
	}
	if entry.view.Depth > v.cfg.MaxChainDepth {
		return PACView{}, v.rejectLocked(ErrChainDepth)
	}
	if len(entry.view.Groups) > v.cfg.MaxGroups {
		return PACView{}, v.rejectGroupLocked(ErrGroupBudget)
	}
	if bytes := groupByteCount(entry.view.Groups); bytes > v.cfg.MaxPACBytes {
		return PACView{}, v.rejectGroupLocked(ErrPACBytes)
	}
	if entry.view.added > v.cfg.MaxExpansion {
		return PACView{}, v.rejectGroupLocked(ErrExpansionCap)
	}

	entry.view.Generation = generation
	entry.view.digest = pacDigest(entry)
	entry.view.State = PACSigned
	v.seq++
	return entry.publicView(), nil
}

// Verify walks one signed buffer's chain from root to leaf, checking parent
// references, group containment, chain state and signature generation.
func (v *PacChainVerifier) Verify(pacID string) (VerifyResult, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	path, err := v.verificationPathLocked(pacID)
	if err != nil {
		return VerifyResult{}, v.verifyRejectLocked(err)
	}
	target := path[0]
	if target.view.State == PACRetired {
		return VerifyResult{}, v.verifyRejectLocked(ErrPACRetired)
	}
	if target.view.State != PACSigned {
		return VerifyResult{}, v.verifyRejectLocked(ErrPACSealed)
	}

	for index := len(path) - 1; index >= 0; index-- {
		link := path[index]
		if link.view.State == PACRetired {
			return VerifyResult{}, v.verifyRejectLocked(ErrPACRetired)
		}
		if link.view.State != PACSigned {
			return VerifyResult{}, v.verifyRejectLocked(ErrPACSealed)
		}
		if link.view.ChainState != ChainIntact {
			return VerifyResult{}, v.verifyRejectLocked(ErrChainBroken)
		}
		currentGeneration, known := v.realms[link.view.Realm]
		if !known || currentGeneration != link.view.Generation {
			return VerifyResult{}, v.verifyRejectLocked(ErrStaleSignature)
		}
		if link.view.digest != pacDigest(link) {
			return VerifyResult{}, v.verifyRejectLocked(ErrBadLedger)
		}

		if index == len(path)-1 {
			if link.view.ParentID != "" || link.view.Depth != 0 {
				return VerifyResult{}, v.verifyRejectLocked(ErrChainBreak)
			}
			continue
		}

		parent := path[index+1]
		if link.view.ParentID != parent.view.PACID || link.view.Depth != parent.view.Depth+1 {
			return VerifyResult{}, v.verifyRejectLocked(ErrChainBreak)
		}
		if !containsSortedSubset(link.view.Groups, parent.view.Groups) {
			return VerifyResult{}, v.verifyRejectLocked(ErrParentSubset)
		}
	}

	groups := append([]string(nil), target.view.Groups...)
	v.stats.Verifies++
	v.stats.Comparisons += len(path)
	return VerifyResult{
		PACID:      target.view.PACID,
		Principal:  target.view.Principal,
		Realm:      target.view.Realm,
		Groups:     groups,
		Links:      len(path),
		Generation: target.view.Generation,
		Valid:      true,
	}, nil
}

// RetirePAC moves one signed buffer to retired so it no longer verifies.
func (v *PacChainVerifier) RetirePAC(pacID string) (PACView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry := v.pacs[pacID]
	if entry == nil {
		return PACView{}, v.rejectLocked(ErrPACUnknown)
	}
	if entry.view.State == PACRetired {
		return PACView{}, v.rejectLocked(ErrPACRetired)
	}
	if entry.view.State != PACSigned {
		return PACView{}, v.rejectLocked(ErrPACSealed)
	}
	entry.view.State = PACRetired
	v.seq++
	return entry.publicView(), nil
}

// PAC returns the public view of one PAC buffer.
func (v *PacChainVerifier) PAC(pacID string) (PACView, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	entry := v.pacs[pacID]
	if entry == nil {
		return PACView{}, false
	}
	return entry.publicView(), true
}

// PACs lists the buffers of one principal in identifier order.
func (v *PacChainVerifier) PACs(principal string) []PACView {
	v.mu.Lock()
	defer v.mu.Unlock()

	ids := make([]string, 0)
	for id, entry := range v.pacs {
		if entry.view.Principal == principal {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	views := make([]PACView, 0, len(ids))
	for _, id := range ids {
		views = append(views, v.pacs[id].publicView())
	}
	return views
}

// PACCount reports how many PAC buffers are held.
func (v *PacChainVerifier) PACCount() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.pacs)
}

// ChainOf reports the links from the root buffer down to one buffer.
func (v *PacChainVerifier) ChainOf(pacID string) ([]PACLink, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	path, err := v.chainPathLocked(pacID)
	if err != nil {
		return nil, err
	}
	links := make([]PACLink, 0, len(path))
	for index := len(path) - 1; index >= 0; index-- {
		entry := path[index]
		links = append(links, PACLink{
			PACID:      entry.view.PACID,
			Principal:  entry.view.Principal,
			Realm:      entry.view.Realm,
			Generation: entry.view.Generation,
			Depth:      entry.view.Depth,
			Groups:     len(entry.view.Groups),
			Added:      entry.view.added,
		})
	}
	return links, nil
}

// ExpandedGroups returns the sorted group set of one buffer after expansion.
func (v *PacChainVerifier) ExpandedGroups(pacID string) ([]string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	entry := v.pacs[pacID]
	if entry == nil {
		return nil, ErrPACUnknown
	}
	return append([]string(nil), entry.view.Groups...), nil
}

// ExpansionHeadroom reports how many groups one buffer may still add.
func (v *PacChainVerifier) ExpansionHeadroom(pacID string) (int, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	entry := v.pacs[pacID]
	if entry == nil {
		return 0, false
	}
	headroom := v.cfg.MaxExpansion - entry.view.added
	if headroom < 0 {
		headroom = 0
	}
	return headroom, true
}

// BreakChain marks one buffer's link as broken so verification fails from that
// buffer downward.
func (v *PacChainVerifier) BreakChain(pacID string) (PACView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	entry := v.pacs[pacID]
	if entry == nil {
		return PACView{}, v.rejectLocked(ErrPACUnknown)
	}
	entry.view.ChainState = ChainBroken
	v.seq++
	return entry.publicView(), nil
}

// RepairChain restores one broken link when its parent link is intact.
func (v *PacChainVerifier) RepairChain(pacID string) (PACView, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	entry := v.pacs[pacID]
	if entry == nil {
		return PACView{}, v.rejectLocked(ErrPACUnknown)
	}
	if entry.view.ParentID != "" {
		parent := v.pacs[entry.view.ParentID]
		if parent == nil {
			return PACView{}, v.rejectLocked(ErrChainBreak)
		}
		if parent.view.ChainState != ChainIntact {
			return PACView{}, v.rejectLocked(ErrChainBroken)
		}
	}
	entry.view.ChainState = ChainIntact
	v.seq++
	return entry.publicView(), nil
}

// SealPrincipal retires every signed buffer of one principal.
func (v *PacChainVerifier) SealPrincipal(principal string) (int, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	count := 0
	for _, entry := range v.pacs {
		if entry.view.Principal == principal && entry.view.State == PACSigned {
			entry.view.State = PACRetired
			count++
		}
	}
	if count > 0 {
		v.seq++
	}
	return count, nil
}

// PurgePAC removes one draft buffer that has no children and releases its slot.
func (v *PacChainVerifier) PurgePAC(pacID string) (int, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	entry := v.pacs[pacID]
	if entry == nil {
		return 0, v.rejectLocked(ErrPACUnknown)
	}
	if entry.view.State != PACDraft {
		return 0, v.rejectLocked(ErrPACSealed)
	}
	for _, candidate := range v.pacs {
		if candidate.view.ParentID == pacID {
			return 0, v.rejectLocked(fmt.Errorf("%w: pac has child buffers", ErrInvalidArgument))
		}
	}
	delete(v.pacs, pacID)
	v.seq++
	return 1, nil
}

// ActivePACs reports how many signed buffers are still active.
func (v *PacChainVerifier) ActivePACs() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	count := 0
	for _, entry := range v.pacs {
		if entry.view.State == PACSigned {
			count++
		}
	}
	return count
}

// ChainDepthOf reports the depth of one buffer, or minus one when it is
// unknown.
func (v *PacChainVerifier) ChainDepthOf(pacID string) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	entry := v.pacs[pacID]
	if entry == nil {
		return -1
	}
	return entry.view.Depth
}

// Sequence reports the next logical sequence number.
func (v *PacChainVerifier) Sequence() uint64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.seq
}

// Stats reports the counters of the verifier.
func (v *PacChainVerifier) Stats() ChainStats {
	v.mu.Lock()
	defer v.mu.Unlock()
	stats := v.stats
	for _, entry := range v.pacs {
		switch entry.view.State {
		case PACDraft:
			stats.DraftPACs++
		case PACSigned:
			stats.SignedPACs++
		case PACRetired:
			stats.RetiredPACs++
		}
		if entry.view.ChainState == ChainBroken {
			stats.BrokenChains++
		}
	}
	stats.Realms = len(v.realms)
	if stats.PACs == 0 {
		stats.PACs = len(v.pacs)
	}
	return stats
}

// ExportLedger exports realm key generations, buffers, parent references, chain
// state and counters as opaque bytes.
func (v *PacChainVerifier) ExportLedger() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	document := pacLedgerDocument{
		Magic:     pacLedgerMagic,
		Version:   pacLedgerVersion,
		Seq:       v.seq,
		NextPACID: v.nextID,
		Limits:    v.cfg,
		Realms:    make(map[string]uint64, len(v.realms)),
		Stats:     v.stats,
		Records:   make([]ledgerPACRecord, 0, len(v.pacs)),
	}
	for realm, generation := range v.realms {
		document.Realms[realm] = generation
	}
	ids := make([]string, 0, len(v.pacs))
	for id := range v.pacs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		entry := v.pacs[id]
		document.Records = append(document.Records, ledgerPACRecord{
			View:   entry.publicView(),
			Added:  entry.view.added,
			Digest: entry.view.digest,
		})
	}
	document.Stats.PACs = len(document.Records)
	data, err := json.Marshal(document)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadLedger, err)
	}
	return data, nil
}

// LoadLedger replaces the whole verifier state with an exported ledger.
func (v *PacChainVerifier) LoadLedger(data []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	document, err := decodePacLedger(data)
	if err != nil {
		return err
	}
	v.cfg = document.Limits
	v.seq = document.Seq
	v.nextID = document.NextPACID
	v.realms = document.Realms
	v.pacs = document.entries
	v.stats = document.Stats
	v.stats.PACs = len(v.pacs)
	return nil
}

func (v *PacChainVerifier) rejectLocked(err error) error {
	if err == nil {
		return nil
	}
	v.stats.Rejected++
	return err
}

func (v *PacChainVerifier) rejectGroupLocked(err error) error {
	if err == nil {
		return nil
	}
	v.stats.Rejected++
	v.stats.GroupRejects++
	return err
}

func (v *PacChainVerifier) verifyRejectLocked(err error) error {
	if err == nil {
		return nil
	}
	v.stats.Rejected++
	if errors.Is(err, ErrStaleSignature) {
		v.stats.StaleRejects++
	}
	return err
}

func (e *pacEntry) publicView() PACView {
	view := e.view.PACView
	view.Groups = append([]string(nil), e.view.Groups...)
	return view
}

func (v *PacChainVerifier) usableParentChainLocked(parent *pacEntry) error {
	path, err := v.chainPathLocked(parent.view.PACID)
	if err != nil {
		return err
	}
	for _, link := range path {
		if link.view.State == PACRetired {
			return ErrPACRetired
		}
		if link.view.State != PACSigned {
			return ErrParentDraft
		}
		if link.view.ChainState != ChainIntact {
			return ErrChainBroken
		}
	}
	return nil
}

func (v *PacChainVerifier) chainPathLocked(pacID string) ([]*pacEntry, error) {
	target := v.pacs[pacID]
	if target == nil {
		return nil, ErrPACUnknown
	}
	path := make([]*pacEntry, 0, 8)
	seen := make(map[string]struct{})
	current := target
	for current != nil {
		id := current.view.PACID
		if _, duplicate := seen[id]; duplicate {
			return nil, ErrChainBreak
		}
		seen[id] = struct{}{}
		path = append(path, current)
		if current.view.ParentID == "" {
			return path, nil
		}
		parent := v.pacs[current.view.ParentID]
		if parent == nil {
			return nil, ErrChainBreak
		}
		current = parent
	}
	return path, ErrChainBreak
}

func (v *PacChainVerifier) verificationPathLocked(pacID string) ([]*pacEntry, error) {
	target := v.pacs[pacID]
	if target == nil {
		return nil, ErrPACUnknown
	}
	limit := v.cfg.MaxComparePerVerify
	if limit <= 0 {
		return nil, ErrChainDepth
	}
	path := make([]*pacEntry, 0, min(limit, 64))
	seen := make(map[string]struct{})
	current := target
	for current != nil {
		if len(path) >= limit {
			return nil, ErrChainDepth
		}
		id := current.view.PACID
		if _, duplicate := seen[id]; duplicate {
			return nil, ErrChainBreak
		}
		seen[id] = struct{}{}
		path = append(path, current)
		if current.view.ParentID == "" {
			return path, nil
		}
		parent := v.pacs[current.view.ParentID]
		if parent == nil {
			return nil, ErrChainBreak
		}
		current = parent
	}
	return path, ErrChainBreak
}

func validChainLimits(limits ChainLimits) bool {
	return limits.MaxPACs > 0 &&
		limits.MaxGroups > 0 &&
		limits.MaxExpansion > 0 &&
		limits.MaxChainDepth > 0 &&
		limits.MaxPACBytes > 0 &&
		limits.MaxComparePerVerify > 0
}

func canonicalGroups(limits ChainLimits, groups []string) ([]string, error) {
	seen := make(map[string]struct{}, len(groups))
	normalized := make([]string, 0, len(groups))
	byteTotal := 0
	for _, group := range groups {
		if group == "" {
			return nil, fmt.Errorf("%w: group name must not be empty", ErrInvalidArgument)
		}
		if _, exists := seen[group]; exists {
			return nil, fmt.Errorf("%w: %q", ErrGroupDuplicate, group)
		}
		seen[group] = struct{}{}
		byteTotal += len(group)
		if byteTotal > limits.MaxPACBytes {
			return nil, fmt.Errorf("%w: group names use %d bytes, limit %d", ErrPACBytes, byteTotal, limits.MaxPACBytes)
		}
		normalized = append(normalized, group)
	}
	if len(normalized) > limits.MaxGroups {
		return nil, fmt.Errorf("%w: %d groups, limit %d", ErrGroupBudget, len(normalized), limits.MaxGroups)
	}
	sort.Strings(normalized)
	return normalized, nil
}

func mergeGroupNames(current, additions []string) ([]string, []string, error) {
	seen := make(map[string]struct{}, len(current)+len(additions))
	merged := make([]string, 0, len(current)+len(additions))
	for _, group := range current {
		seen[group] = struct{}{}
		merged = append(merged, group)
	}
	newGroups := make([]string, 0, len(additions))
	for _, group := range additions {
		if group == "" {
			return nil, nil, fmt.Errorf("%w: group name must not be empty", ErrInvalidArgument)
		}
		if _, exists := seen[group]; exists {
			return nil, nil, fmt.Errorf("%w: %q", ErrGroupDuplicate, group)
		}
		seen[group] = struct{}{}
		merged = append(merged, group)
		newGroups = append(newGroups, group)
	}
	sort.Strings(merged)
	return merged, newGroups, nil
}

func stringSet(groups []string) map[string]struct{} {
	set := make(map[string]struct{}, len(groups))
	for _, group := range groups {
		set[group] = struct{}{}
	}
	return set
}

func groupByteCount(groups []string) int {
	total := 0
	for _, group := range groups {
		total += len(group)
	}
	return total
}

func containsSortedSubset(child, parent []string) bool {
	parentIndex := 0
	for _, group := range child {
		if parentIndex < len(parent) && group == parent[parentIndex] {
			parentIndex++
		}
	}
	return parentIndex == len(parent)
}

func pacDigest(entry *pacEntry) uint64 {
	hash := fnv.New64a()
	fmt.Fprintf(hash, "pac-chain-v1|%s|%s|%s|%s|%d|%d|%d|%d|",
		entry.view.PACID,
		entry.view.Principal,
		entry.view.Realm,
		entry.view.ParentID,
		entry.view.Depth,
		entry.view.Generation,
		entry.view.added,
		len(entry.view.Groups),
	)
	for _, group := range entry.view.Groups {
		_, _ = hash.Write([]byte(group))
		_, _ = hash.Write([]byte{0})
	}
	return hash.Sum64()
}

func decodePacLedger(data []byte) (*pacLedgerDocument, error) {
	var document pacLedgerDocument
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty ledger", ErrBadLedger)
	}
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadLedger, err)
	}
	if document.Magic != pacLedgerMagic || document.Version != pacLedgerVersion {
		return nil, fmt.Errorf("%w: unsupported ledger format", ErrBadLedger)
	}
	if !validChainLimits(document.Limits) {
		return nil, fmt.Errorf("%w: invalid limits", ErrBadLedger)
	}
	if document.Realms == nil {
		document.Realms = make(map[string]uint64)
	}
	for realm, generation := range document.Realms {
		if realm == "" || generation == 0 {
			return nil, fmt.Errorf("%w: invalid realm generation", ErrBadLedger)
		}
	}
	if document.Stats.Rejected < 0 || document.Stats.GroupRejects < 0 || document.Stats.StaleRejects < 0 || document.Stats.Comparisons < 0 {
		return nil, fmt.Errorf("%w: invalid counters", ErrBadLedger)
	}
	if len(document.Records) > document.Limits.MaxPACs {
		return nil, fmt.Errorf("%w: pac count exceeds limits", ErrBadLedger)
	}

	entries := make(map[string]*pacEntry, len(document.Records))
	for _, record := range document.Records {
		view := record.View
		if view.PACID == "" || view.Principal == "" || view.Realm == "" {
			return nil, fmt.Errorf("%w: missing identity", ErrBadLedger)
		}
		if _, duplicate := entries[view.PACID]; duplicate {
			return nil, fmt.Errorf("%w: duplicate pac id %q", ErrBadLedger, view.PACID)
		}
		switch view.State {
		case PACDraft, PACSigned, PACRetired:
		default:
			return nil, fmt.Errorf("%w: invalid state %q", ErrBadLedger, view.State)
		}
		switch view.ChainState {
		case ChainIntact, ChainBroken:
		default:
			return nil, fmt.Errorf("%w: invalid chain state %q", ErrBadLedger, view.ChainState)
		}
		realmGeneration, known := document.Realms[view.Realm]
		if !known {
			return nil, fmt.Errorf("%w: unknown realm %q", ErrBadLedger, view.Realm)
		}
		if view.State == PACDraft {
			if view.Generation != 0 {
				return nil, fmt.Errorf("%w: draft has generation", ErrBadLedger)
			}
		} else if view.Generation == 0 || view.Generation > realmGeneration {
			return nil, fmt.Errorf("%w: invalid signature generation", ErrBadLedger)
		}
		if view.Depth < 0 || record.Added < 0 || record.Added > document.Limits.MaxExpansion {
			return nil, fmt.Errorf("%w: invalid depth or expansion", ErrBadLedger)
		}
		normalized, err := canonicalGroups(document.Limits, view.Groups)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrBadLedger, err)
		}
		view.Groups = normalized
		entry := &pacEntry{view: pacView{
			PACView: view,
			added:   record.Added,
			digest:  record.Digest,
		}}
		if view.State != PACDraft && record.Digest != pacDigest(entry) {
			return nil, fmt.Errorf("%w: signature digest mismatch for %q", ErrBadLedger, view.PACID)
		}
		entries[view.PACID] = entry
	}

	for _, entry := range entries {
		view := entry.view.PACView
		if view.ParentID == "" {
			if view.Depth != 0 {
				return nil, fmt.Errorf("%w: root depth mismatch", ErrBadLedger)
			}
			continue
		}
		parent := entries[view.ParentID]
		if parent == nil {
			return nil, fmt.Errorf("%w: missing parent %q", ErrBadLedger, view.ParentID)
		}
		if view.Depth != parent.view.Depth+1 {
			return nil, fmt.Errorf("%w: depth mismatch", ErrBadLedger)
		}
		if !containsSortedSubset(view.Groups, parent.view.Groups) {
			return nil, fmt.Errorf("%w: parent group set mismatch", ErrBadLedger)
		}
	}

	document.entries = entries
	return &document, nil
}
