package gzip

import (
	"bytes"
	"unsafe"
)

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

	// repeats searches the shortPeriod bytes before every periodStep-th
	// position, and keeps other positions in a table of 1<<anchorBits entries.
	shortPeriod = 1024
	periodStep  = 4096
	anchorBits  = 12
)

// storeDirectly reports whether block writes buf[start:end] as a stored
// block without a search for matches. Most time for data that does not
// compress went into the search and the code lengths of blocks that were
// then stored.
//
// Byte counts alone do not show that data does not compress: random data that
// repeats has the same counts. So the block before must be a stored one, and
// the block must have no repeats.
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

// repeats reports whether it finds 8 bytes that occur twice in b within the
// window.
//
// It looks only at the positions of the zero bytes, about 1 in 256 in random
// data. The content chooses these positions, so both copies of a repeat have
// them at the same places, at any distance. bytes.IndexByte finds them much
// faster than a loop that hashes every position. A short period may have no
// zero byte, so a second search covers the short distances.
//
// The loads go through an unsafe pointer: i is at most len(b)-8, and the table
// holds only such positions.
func repeats(b []byte) bool {
	last := len(b) - 8
	for i := shortPeriod; i <= last; i += periodStep {
		if bytes.Contains(b[i-shortPeriod:i+7], b[i:i+8]) {
			return true
		}
	}
	p := unsafe.Pointer(unsafe.SliceData(b))
	// an entry is a position plus 1, and 0 is empty
	var table [1 << anchorBits]uint32
	for i := 0; i <= last; i++ {
		n := bytes.IndexByte(b[i:last+1], 0)
		if n < 0 {
			break
		}
		i += n
		v := load64(p, i)
		h := v * 0xcf1bbcdcb7a56463 >> (64 - anchorBits)
		if j := int(table[h]) - 1; j >= 0 && i-j <= windowSize && load64(p, j) == v {
			return true
		}
		table[h] = uint32(i + 1)
	}
	return false
}
