package gzip

import (
	"bytes"
	"encoding/base64"
	"testing"
)

func TestStoreDirectly(t *testing.T) {
	random := randomBytes(7, blockSize)
	repeat := func(period int) []byte {
		return bytes.Repeat(random[:period], blockSize/period+1)[:blockSize]
	}
	// Each sample of looksRandom is random, and the parts between repeat.
	short := make([]byte, 0, blockSize)
	for s := 0; s < 16; s++ {
		if s%8 == 0 {
			short = append(short, random[s*4095:][:4095]...)
		} else {
			short = append(short, bytes.Repeat(random[s*4095:][:251], 17)[:4095]...)
		}
	}
	short = append(short, random[len(short):]...)
	// one copy of 2 KB in the block
	copied := bytes.Clone(random)
	copy(copied[45000:47000], copied[20000:])
	far := bytes.Clone(random)
	copy(far[windowSize+1:], far[:20000])
	zeros := bytes.Clone(random)
	clear(zeros[30000:36000])
	tests := []struct {
		name   string
		data   []byte
		stored bool
		level  int
		want   bool
	}{
		{"random", random, true, 6, true},
		{"shortest", random[:minStoredProbe], true, 1, true},
		{"too short", random[:minStoredProbe-1], true, 6, false},
		{"after a compressed block", random, false, 6, false},
		{"level 7", random, true, 7, false},
		{"zeros inside", zeros, true, 6, false},
		{"base64", []byte(base64.StdEncoding.EncodeToString(random))[:blockSize], true, 6, false},
		{"short repeats", short, true, 6, false},
		{"one copy", copied, true, 6, false},
		{"copy behind the window", far, true, 6, true},
		{"repeat 300", repeat(300), true, 6, false},
		{"repeat 8192", repeat(8192), true, 6, false},
		{"repeat 10007", repeat(10007), true, 6, false},
		{"repeat 32768", repeat(windowSize), true, 6, false},
	}
	for _, tt := range tests {
		c := &compressor{level: tt.level, stored: tt.stored}
		if got := c.storeDirectly(tt.data); got != tt.want {
			t.Errorf("%s: storeDirectly = %v, want %v", tt.name, got, tt.want)
		}
	}
}

// TestRepeatDistance covers every distance up to the window.
func TestRepeatDistance(t *testing.T) {
	random := randomBytes(8, blockSize)
	data := make([]byte, blockSize)
	for d := 1; d <= windowSize; d++ {
		for n := copy(data, random[:d]); n < len(data); n *= 2 {
			copy(data[n:], data[:n])
		}
		if !repeats(data) {
			t.Errorf("repeats misses the distance %d", d)
		}
	}
	for seed := range uint64(100) {
		if repeats(randomBytes(seed, blockSize)) {
			t.Errorf("repeats reports a repeat in random data, seed %d", seed)
		}
	}
}

// TestReserveStored checks that the room for stored blocks depends on the
// stream, and not on what dst held before.
func TestReserveStored(t *testing.T) {
	const before = 16 << 20
	src := append(randomBytes(10, blockSize), make([]byte, 64<<20)...)
	dst := make([]byte, before, before+blockSize+16)
	out, err := Deflate(dst, src, 6)
	if err != nil {
		t.Fatal(err)
	}
	if limit := 2 * before; cap(out) > limit {
		t.Errorf("the output has a capacity of %d bytes, want at most %d", cap(out), limit)
	}
}

// TestReserveStoredLongStream covers an int of 32 bits, where 16 times the
// written bytes is too large.
func TestReserveStoredLongStream(t *testing.T) {
	const n = 1 << 20
	c := getCompressor(6)
	c.reserveStored(n, 1<<27)
	if room := cap(c.e.bw.out); room < n || room > 2*n {
		t.Errorf("reserveStored made room for %d bytes, want about %d", room, n)
	}
}

// TestStoredReset checks that a pooled compressor does not carry the kind of
// its last block into the next stream.
func TestStoredReset(t *testing.T) {
	c := getCompressor(6)
	c.deflate(nil, randomBytes(9, 3*blockSize))
	if !c.stored {
		t.Fatal("random data did not end in a stored block")
	}
	c.reset(6)
	if c.stored {
		t.Error("reset keeps stored")
	}
}
