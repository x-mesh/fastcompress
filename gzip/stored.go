package gzip

import "unsafe"

const (
	// A block shorter than this always takes the normal path.
	minStoredProbe = 16 << 10

	// looksRandom samples sampleSize bytes from each of sampleRegions parts
	// of a block. For random bytes, the sum of the squared counts of a part
	// is 80 on average with a standard deviation of 6. Text gives 130 or
	// more, and 64 equal bytes 4096.
	sampleRegions = 16
	sampleSize    = 64
	maxSquares    = 115

	// repeats puts probeStep positions in a row into its table and then
	// looks up every probeStep-th position. A repeat at any distance from
	// probeStep up to half a block then meets the table.
	probeStep = 512
	probeBits = 12
)

// storeDirectly reports whether block writes buf[start:end] as a stored
// block without a search for matches. Most time for data that does not
// compress went into the search and the code lengths of blocks that were
// then stored.
//
// Byte counts alone do not show that data does not compress: random data that
// repeats has the same counts. So the block before must be a stored one, and
// the block must have no long repeats.
func (c *compressor) storeDirectly(b []byte) bool {
	return c.stored && c.level <= 6 && len(b) >= minStoredProbe && looksRandom(b) && !repeats(b)
}

// looksRandom reports whether every part of b has evenly spread bytes.
func looksRandom(b []byte) bool {
	region := len(b) / sampleRegions
	for r := range sampleRegions {
		part := b[r*region:][:region]
		var count [256]uint8
		squares := 0
		// Two runs of bytes: the cache misses took most of the time when
		// each byte came from its own place.
		for _, run := range [2][]byte{part[:sampleSize/2], part[region/2:][:sampleSize/2]} {
			for _, v := range run {
				n := count[v]
				count[v] = n + 1
				squares += 2*int(n) + 1
			}
		}
		if squares > maxSquares {
			return false
		}
	}
	return true
}

// repeats reports whether b repeats the 8 bytes at one of the first positions
// of its halves.
//
// The loads go through an unsafe pointer. len(b) is at least minStoredProbe,
// so a half has more than probeStep+8 bytes, and every load of 8 bytes is in b.
func repeats(b []byte) bool {
	p := unsafe.Pointer(unsafe.SliceData(b))
	hash := func(v uint64) uint64 { return v * 0xcf1bbcdcb7a56463 >> (64 - probeBits) }
	// an entry 0 is position 0: a lookup compares the bytes there in vain
	var table [1 << probeBits]uint16
	insert := func(start int) {
		for i := start; i < start+probeStep; i++ {
			table[hash(load64(p, i))] = uint16(i)
		}
	}
	insert(0)
	half := len(b) / 2
	// from the middle of a step, so that a distance that is a multiple of
	// probeStep does not depend on the first position alone
	for i := probeStep * 3 / 2; i <= len(b)-8; i += probeStep {
		// The lookups pass the positions before they go in: one of them may
		// be a window after the first positions.
		if half >= 0 && i >= half+probeStep {
			insert(half)
			half = -1
		}
		v := load64(p, i)
		if load64(p, int(table[hash(v)])) == v {
			return true
		}
	}
	return false
}
