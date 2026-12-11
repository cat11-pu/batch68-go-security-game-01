package task

import (
	"math/bits"
	"sort"
)

func sortStrings(values []string) {
	sort.Strings(values)
}

func sortedPageIDs(pages map[int]*palettePage) []int {
	ids := make([]int, 0, len(pages))
	for id := range pages {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	return ids
}

func newPalettePage(view PageView) *palettePage {
	return &palettePage{
		view:     view,
		leases:   make(map[string]*leaseRecord),
		ordered:  make([]*leaseRecord, 0),
		occupied: make([]uint64, (view.Capacity+63)/64),
	}
}

// lowerBoundOffset returns the first ordered lease whose offset is at least
// start. The returned comparison count is conservative and only touches the
// ordered lease index.
func (p *palettePage) lowerBoundOffset(start int) (int, int) {
	low, high := 0, len(p.ordered)
	compared := 0
	for low < high {
		middle := (low + high) / 2
		compared++
		if p.ordered[middle].offset >= start {
			high = middle
		} else {
			low = middle + 1
		}
	}
	return low, compared
}

func (p *palettePage) insertOrdered(lease *leaseRecord) {
	index, _ := p.lowerBoundOffset(lease.offset)
	p.ordered = append(p.ordered, nil)
	copy(p.ordered[index+1:], p.ordered[index:])
	p.ordered[index] = lease
}

func (p *palettePage) removeOrdered(lease *leaseRecord) {
	for index, candidate := range p.ordered {
		if candidate != lease {
			continue
		}
		p.ordered = append(p.ordered[:index], p.ordered[index+1:]...)
		return
	}
}

// findOverlap inspects only the predecessor and the disjoint leases whose
// starts fall inside the requested interval. Because leases on a page are
// disjoint and sorted, this is sufficient and stays bounded by the block
// length plus logarithmic index probes.
func (p *palettePage) findOverlap(start, length int) (*leaseRecord, int) {
	end := start + length
	index, compared := p.lowerBoundOffset(start)

	if index > 0 {
		previous := p.ordered[index-1]
		compared++
		if previous.offset+previous.length > start {
			return previous, compared
		}
	}

	for position := index; position < len(p.ordered); position++ {
		candidate := p.ordered[position]
		if candidate.offset >= end {
			break
		}
		compared++
		if candidate.offset+candidate.length > start {
			return candidate, compared
		}
	}
	return nil, compared
}

func setOccupiedBits(bitmap []uint64, start, length int, occupied bool) {
	for position := 0; position < length; position++ {
		slot := start + position
		word := slot >> 6
		bit := uint(slot & 63)
		if occupied {
			bitmap[word] |= uint64(1) << bit
		} else {
			bitmap[word] &^= uint64(1) << bit
		}
	}
}

func (p *palettePage) markOccupied(start, length int) {
	setOccupiedBits(p.occupied, start, length, true)
}

func (p *palettePage) clearOccupied(start, length int) {
	setOccupiedBits(p.occupied, start, length, false)
}

func (p *palettePage) rebuildOccupied() {
	p.occupied = make([]uint64, (p.view.Capacity+63)/64)
	for _, lease := range p.ordered {
		p.markOccupied(lease.offset, lease.length)
	}
}

// firstFreeRun returns the lowest offset containing need consecutive free
// slots. Bitmap words are scanned; lease records are not scanned here.
func (p *palettePage) firstFreeRun(need int) (int, bool) {
	if need <= 0 || need > p.view.Capacity {
		return 0, false
	}

	runStart, runEnd := -1, 0
	for wordIndex, word := range p.occupied {
		base := wordIndex * 64
		validBits := p.view.Capacity - base
		if validBits <= 0 {
			break
		}
		if validBits < 64 {
			word |= ^uint64(0) << uint(validBits)
		}

		freeBits := ^word
		for freeBits != 0 {
			lowBit := bits.TrailingZeros64(freeBits)
			shifted := freeBits >> lowBit
			runLength := int(bits.TrailingZeros64(^shifted))
			remainingInWord := 64 - int(lowBit)
			if runLength > remainingInWord {
				runLength = remainingInWord
			}

			start := base + int(lowBit)
			end := start + runLength
			if runStart >= 0 && runEnd == start {
				runEnd = end
			} else {
				runStart = start
				runEnd = end
			}
			if runEnd-runStart >= need {
				return runStart, true
			}

			if runLength == 64 {
				freeBits = 0
			} else {
				runMask := (uint64(1)<<uint(runLength) - 1) << lowBit
				freeBits &^= runMask
			}
		}
	}
	return 0, false
}

func boundedComparisonCount(compared int) int {
	if compared <= 0 {
		return 1
	}
	return compared
}
