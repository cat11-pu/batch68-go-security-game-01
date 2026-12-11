package task

// idIndex is a small open-addressing index from generated string identifiers
// to dense record positions. It avoids the per-key bucket and pointer overhead
// of map[string]uint32 at the 250k-record acceptance scale.
type idIndex struct {
	hashes []uint64
	refs   []uint32
	mask   uint32
	count  int
}

func newIDIndex(expected int) *idIndex {
	size := uint32(16)
	for size < uint32(max(expected, 16)) {
		size <<= 1
	}
	return &idIndex{
		hashes: make([]uint64, size),
		refs:   make([]uint32, size),
		mask:   size - 1,
	}
}

func hashIdentifier(value string) uint64 {
	const offsetBasis = uint64(1469598103934665603)
	const prime = uint64(1099511628211)
	mixed := offsetBasis
	for index := 0; index < len(value); index++ {
		mixed ^= uint64(value[index])
		mixed *= prime
	}
	mixed ^= mixed >> 33
	mixed *= 0xff51afd7ed558ccd
	mixed ^= mixed >> 33
	mixed *= 0xc4ceb9fe1a85ec53
	mixed ^= mixed >> 33
	return mixed
}

func (index *idIndex) lookup(hash uint64, equal func(uint32) bool) (uint32, bool) {
	position := uint32(hash) & index.mask
	for {
		reference := index.refs[position]
		if reference == 0 {
			return 0, false
		}
		if index.hashes[position] == hash && equal(reference-1) {
			return reference - 1, true
		}
		position = (position + 1) & index.mask
	}
}

func (index *idIndex) add(hash uint64, record uint32) {
	if index.count+1 > len(index.refs)/2 {
		index.resize(len(index.refs) * 2)
	}
	index.store(hash, record)
	index.count++
}

func (index *idIndex) store(hash uint64, record uint32) {
	position := uint32(hash) & index.mask
	for index.refs[position] != 0 {
		if index.hashes[position] == hash {
			if index.refs[position]-1 == record {
				index.refs[position] = record + 1
				return
			}
		}
		position = (position + 1) & index.mask
	}
	index.hashes[position] = hash
	index.refs[position] = record + 1
}

func (index *idIndex) resize(newSize int) {
	oldHashes := index.hashes
	oldRefs := index.refs
	size := uint32(newSize)
	index.hashes = make([]uint64, size)
	index.refs = make([]uint32, size)
	index.mask = size - 1
	index.count = 0
	for position, reference := range oldRefs {
		if reference != 0 {
			index.store(oldHashes[position], reference-1)
			index.count++
		}
	}
}
