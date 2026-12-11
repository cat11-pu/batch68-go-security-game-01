package task

import (
	"errors"
	"sync"
)

// Errors reported by the skin palette ledger.
var (
	ErrInvalidArgument  = errors.New("invalid argument")
	ErrCharacterExists  = errors.New("character already opened")
	ErrCharacterMissing = errors.New("character not opened")
	ErrCharacterCap     = errors.New("character capacity exhausted")
	ErrPageExists       = errors.New("palette page already open")
	ErrPageMissing      = errors.New("palette page not open")
	ErrPageRetired      = errors.New("palette page retired")
	ErrPageCap          = errors.New("palette page id outside the limit")
	ErrPageCapacity     = errors.New("palette page slot capacity exceeded")
	ErrBlockLeased      = errors.New("character already holds a bone block")
	ErrBlockMissing     = errors.New("character holds no bone block")
	ErrBlockOverlap     = errors.New("bone block overlaps an existing lease")
	ErrBoneLimit        = errors.New("bone count outside the per-character limit")
	ErrStaleEpoch       = errors.New("palette epoch is stale")
	ErrBadLedger        = errors.New("malformed palette ledger")
)

// SkinLimits bounds one palette ledger.
type SkinLimits struct {
	MaxCharacters        int
	MaxPages             int
	MaxBonesPerCharacter int
	MaxPageSlots         int
	MaxComparePerBind    int
}

// CharacterView is the externally visible binding state of one skinned
// character.
type CharacterView struct {
	CharacterID string
	Bones       int
	Page        int
	Offset      int
	Epoch       uint64
	Bound       bool
}

// BoneBlockView is one bone block lease.
type BoneBlockView struct {
	CharacterID    string
	Page           int
	Offset         int
	Length         int
	PageGeneration uint64
	Epoch          uint64
	Compared       int
}

// PageView is the state of one palette page.
type PageView struct {
	Page       int
	Capacity   int
	Used       int
	Leases     int
	Generation uint64
	Retired    bool
}

// EpochView is the aggregate state after an epoch advance.
type EpochView struct {
	Epoch      uint64
	Characters int
	Bound      int
	Pages      int
}

// PaletteStats counts the activity of one ledger.
type PaletteStats struct {
	Characters int
	Pages      int
	Opened     int64
	Closed     int64
	Acquires   int64
	Releases   int64
	Rebinds    int64
	Compacts   int64
	Retires    int64
	Rejected   int64
	Compares   int64
}

// leaseRecord is the authoritative internal bone-block lease.
type leaseRecord struct {
	characterID    string
	page           int
	offset         int
	length         int
	pageGeneration uint64
	epoch          uint64
	compared       int
}

// palettePage keeps the leases of one palette page.
type palettePage struct {
	view     PageView
	leases   map[string]*leaseRecord
	ordered  []*leaseRecord
	occupied []uint64
}

// characterEntry keeps one character and its current bone block.
type characterEntry struct {
	view  CharacterView
	lease *leaseRecord
}

// SkinPaletteLedger tracks palette pages, bone block leases and the palette
// epoch of a skinned character set.
type SkinPaletteLedger struct {
	limits     SkinLimits
	mu         sync.Mutex
	epoch      uint64
	characters map[string]*characterEntry
	pages      map[int]*palettePage
	stats      PaletteStats
}

// NewSkinPaletteLedger builds an empty ledger at epoch one.
func NewSkinPaletteLedger(limits SkinLimits) *SkinPaletteLedger {
	return &SkinPaletteLedger{
		limits:     limits,
		epoch:      1,
		characters: make(map[string]*characterEntry),
		pages:      make(map[int]*palettePage),
	}
}

func validSkinLimits(limits SkinLimits) bool {
	return limits.MaxCharacters > 0 &&
		limits.MaxPages > 0 &&
		limits.MaxBonesPerCharacter > 0 &&
		limits.MaxPageSlots > 0 &&
		limits.MaxComparePerBind > 0
}

func (l *SkinPaletteLedger) rejectLocked(err error) error {
	l.stats.Rejected++
	return err
}

func validateEpochToken(epoch uint64) error {
	if epoch == 0 {
		return ErrInvalidArgument
	}
	return nil
}

func (l *SkinPaletteLedger) requireCurrentEpochLocked(epoch uint64) error {
	if epoch != l.epoch {
		return ErrStaleEpoch
	}
	return nil
}

func (l *SkinPaletteLedger) characterViewLocked(character *characterEntry) CharacterView {
	view := character.view
	if character.lease == nil {
		view.Bound = false
		view.Page = -1
		view.Offset = -1
		return view
	}

	lease := character.lease
	view.Bound = true
	view.Page = lease.page
	view.Offset = lease.offset
	view.Epoch = lease.epoch
	view.Bones = character.view.Bones
	return view
}

func (l *SkinPaletteLedger) leaseViewLocked(lease *leaseRecord) BoneBlockView {
	return BoneBlockView{
		CharacterID:    lease.characterID,
		Page:           lease.page,
		Offset:         lease.offset,
		Length:         lease.length,
		PageGeneration: lease.pageGeneration,
		Epoch:          lease.epoch,
		Compared:       lease.compared,
	}
}

// ApplyLimits replaces the bounds of the ledger. A rejected replacement
// leaves the previous bounds in force.
func (l *SkinPaletteLedger) ApplyLimits(limits SkinLimits) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !validSkinLimits(limits) {
		return l.rejectLocked(ErrInvalidArgument)
	}
	l.limits = limits
	return nil
}

// Limits returns the bounds the ledger was built with.
func (l *SkinPaletteLedger) Limits() SkinLimits {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.limits
}

// OpenCharacter records a skinned character with its skeleton bone count.
// A fresh character holds no bone block.
func (l *SkinPaletteLedger) OpenCharacter(id string, bones int) (CharacterView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if id == "" {
		return CharacterView{}, l.rejectLocked(ErrInvalidArgument)
	}
	if bones <= 0 {
		return CharacterView{}, l.rejectLocked(ErrInvalidArgument)
	}
	if bones > l.limits.MaxBonesPerCharacter {
		return CharacterView{}, l.rejectLocked(ErrBoneLimit)
	}
	if _, exists := l.characters[id]; exists {
		return CharacterView{}, l.rejectLocked(ErrCharacterExists)
	}
	if len(l.characters) >= l.limits.MaxCharacters {
		return CharacterView{}, l.rejectLocked(ErrCharacterCap)
	}

	character := &characterEntry{
		view: CharacterView{
			CharacterID: id,
			Bones:       bones,
			Page:        -1,
			Offset:      -1,
			Epoch:       l.epoch,
			Bound:       false,
		},
	}
	l.characters[id] = character
	l.stats.Opened++
	return l.characterViewLocked(character), nil
}

// CloseCharacter drops one character. A character that still holds a bone
// block cannot be closed.
func (l *SkinPaletteLedger) CloseCharacter(id string) (CharacterView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	character, exists := l.characters[id]
	if !exists {
		return CharacterView{}, l.rejectLocked(ErrCharacterMissing)
	}
	if character.lease != nil {
		return CharacterView{}, l.rejectLocked(ErrBlockLeased)
	}

	view := l.characterViewLocked(character)
	delete(l.characters, id)
	l.stats.Closed++
	return view, nil
}

// SetBoneCount changes the skeleton bone count of one character before it is
// bound to a palette page.
func (l *SkinPaletteLedger) SetBoneCount(id string, bones int, epoch uint64) (CharacterView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if err := validateEpochToken(epoch); err != nil {
		return CharacterView{}, l.rejectLocked(err)
	}
	character, exists := l.characters[id]
	if !exists {
		return CharacterView{}, l.rejectLocked(ErrCharacterMissing)
	}
	if err := l.requireCurrentEpochLocked(epoch); err != nil {
		return CharacterView{}, l.rejectLocked(err)
	}
	if character.lease != nil {
		return CharacterView{}, l.rejectLocked(ErrBlockLeased)
	}
	if bones <= 0 {
		return CharacterView{}, l.rejectLocked(ErrInvalidArgument)
	}
	if bones > l.limits.MaxBonesPerCharacter {
		return CharacterView{}, l.rejectLocked(ErrBoneLimit)
	}

	character.view.Bones = bones
	character.view.Epoch = epoch
	return l.characterViewLocked(character), nil
}

// CharacterInfo returns the public view of one character.
func (l *SkinPaletteLedger) CharacterInfo(id string) (CharacterView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	character, exists := l.characters[id]
	if !exists {
		return CharacterView{}, false
	}
	return l.characterViewLocked(character), true
}

// ListCharacters returns every character in identifier order.
func (l *SkinPaletteLedger) ListCharacters() []CharacterView {
	l.mu.Lock()
	defer l.mu.Unlock()

	ids := make([]string, 0, len(l.characters))
	for id := range l.characters {
		ids = append(ids, id)
	}
	sortStrings(ids)

	views := make([]CharacterView, 0, len(ids))
	for _, id := range ids {
		views = append(views, l.characterViewLocked(l.characters[id]))
	}
	return views
}

// CharacterBones reports the skeleton bone count of one character.
func (l *SkinPaletteLedger) CharacterBones(id string) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	character, exists := l.characters[id]
	if !exists {
		return 0, false
	}
	return character.view.Bones, true
}

// AdvanceEpoch moves the ledger to a newer palette epoch. Blocks leased under
// older epochs stay readable but no longer accept writes.
func (l *SkinPaletteLedger) AdvanceEpoch(epoch uint64) (EpochView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if epoch == 0 {
		return EpochView{}, l.rejectLocked(ErrInvalidArgument)
	}
	if epoch < l.epoch {
		return EpochView{}, l.rejectLocked(ErrStaleEpoch)
	}
	if epoch == l.epoch {
		return l.epochViewLocked(), nil
	}

	l.epoch = epoch
	return l.epochViewLocked(), nil
}

func (l *SkinPaletteLedger) epochViewLocked() EpochView {
	bound := 0
	activePages := 0
	for _, character := range l.characters {
		if character.lease != nil {
			bound++
		}
	}
	for _, page := range l.pages {
		if !page.view.Retired {
			activePages++
		}
	}
	return EpochView{
		Epoch:      l.epoch,
		Characters: len(l.characters),
		Bound:      bound,
		Pages:      activePages,
	}
}

// CurrentEpoch reports the palette epoch of the ledger.
func (l *SkinPaletteLedger) CurrentEpoch() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.epoch
}

// BonesUsed reports the bones held by every bound character.
func (l *SkinPaletteLedger) BonesUsed() int {
	l.mu.Lock()
	defer l.mu.Unlock()

	used := 0
	for _, character := range l.characters {
		if character.lease != nil {
			used += character.lease.length
		}
	}
	return used
}

// Stats reports the counters of the ledger.
func (l *SkinPaletteLedger) Stats() PaletteStats {
	l.mu.Lock()
	defer l.mu.Unlock()

	stats := l.stats
	stats.Characters = len(l.characters)
	stats.Pages = len(l.pages)
	return stats
}
