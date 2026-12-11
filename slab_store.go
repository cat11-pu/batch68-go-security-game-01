package task

// recordSlab stores dense records in fixed-size blocks. Appending never copies
// existing records and returned pointers remain stable until the slab is
// replaced during import.
type recordSlab[T any] struct {
	blocks    [][]T
	blockSize int
	length    int
}

func newRecordSlab[T any](blockSize int) *recordSlab[T] {
	if blockSize <= 0 {
		blockSize = 4096
	}
	return &recordSlab[T]{blockSize: blockSize}
}

func (slab *recordSlab[T]) append(value T) uint32 {
	if slab.length%slab.blockSize == 0 {
		slab.blocks = append(slab.blocks, make([]T, slab.blockSize))
	}
	block := slab.blocks[slab.length/slab.blockSize]
	offset := slab.length % slab.blockSize
	block[offset] = value
	position := uint32(slab.length)
	slab.length++
	return position
}

func (slab *recordSlab[T]) at(position uint32) *T {
	return &slab.blocks[position/uint32(slab.blockSize)][position%uint32(slab.blockSize)]
}

func (slab *recordSlab[T]) len() int {
	return slab.length
}
