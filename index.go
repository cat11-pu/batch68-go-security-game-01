package task

import "hash/maphash"

// stringIndex is a compact open-addressing table from identifiers to dense
// record handles. Slot zero means empty; a stored handle is kept as handle+1
// so the zero handle remains representable.
type stringIndex struct {
	slots []uint32
	count int
	seed  maphash.Seed
	keyOf func(uint32) string
}

func newStringIndex() *stringIndex {
	return newStringIndexWithHint(16)
}

func newStringIndexWithHint(hint int) *stringIndex {
	return &stringIndex{
		slots: make([]uint32, nextPowerOfTwo(hint*10/7+1)),
		seed:  maphash.MakeSeed(),
	}
}

func nextPowerOfTwo(value int) int {
	capacity := 16
	for capacity < value {
		capacity <<= 1
	}
	return capacity
}

func buildStringIndex(count int, keyOf func(uint32) string) *stringIndex {
	index := &stringIndex{
		slots: make([]uint32, nextPowerOfTwo(count*10/7+1)),
		seed:  maphash.MakeSeed(),
		keyOf: keyOf,
	}
	for handle := uint32(0); int(handle) < count; handle++ {
		index.Put(keyOf(handle), handle)
	}
	return index
}

func (i *stringIndex) Len() int { return i.count }

func (i *stringIndex) position(key string) uint32 {
	mask := uint64(len(i.slots) - 1)
	return uint32(maphash.String(i.seed, key) & mask)
}

func (i *stringIndex) Lookup(key string) (uint32, bool) {
	if i == nil || len(i.slots) == 0 {
		return invalidHandle, false
	}
	mask := uint32(len(i.slots) - 1)
	position := i.position(key) & mask
	for {
		stored := i.slots[position]
		if stored == 0 {
			return invalidHandle, false
		}
		handle := stored - 1
		if i.keyOf == nil || i.keyOf(handle) == key {
			return handle, true
		}
		position = (position + 1) & mask
	}
}

func (i *stringIndex) Put(key string, handle uint32) {
	if i.count*10 >= len(i.slots)*7 {
		i.grow()
	}
	mask := uint32(len(i.slots) - 1)
	position := i.position(key) & mask
	for {
		stored := i.slots[position]
		if stored == 0 {
			i.slots[position] = handle + 1
			i.count++
			return
		}
		existing := stored - 1
		if i.keyOf != nil && i.keyOf(existing) == key {
			i.slots[position] = handle + 1
			return
		}
		position = (position + 1) & mask
	}
}

func (i *stringIndex) grow() {
	oldSlots := i.slots
	newSlots := make([]uint32, len(oldSlots)*2)
	i.slots = newSlots
	mask := uint32(len(newSlots) - 1)
	for _, stored := range oldSlots {
		if stored == 0 {
			continue
		}
		handle := stored - 1
		key := i.keyOf(handle)
		position := i.position(key) & mask
		for newSlots[position] != 0 {
			position = (position + 1) & mask
		}
		newSlots[position] = stored
	}
}
