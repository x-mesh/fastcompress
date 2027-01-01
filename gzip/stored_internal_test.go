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

// TestRepeatDistance covers every distance up to the window. Positions with the
// same hash replace each other in the table, so repeats misses a few.
func TestRepeatDistance(t *testing.T) {
	random := randomBytes(8, blockSize)
	data := make([]byte, blockSize)
	missed := 0
	for d := probeStep; d <= windowSize; d++ {
		for n := copy(data, random[:d]); n < len(data); n *= 2 {
			copy(data[n:], data[:n])
		}
		if !repeats(data) {
			missed++
		}
	}
	t.Logf("missed %d distances", missed)
	if missed > windowSize/50 {
		t.Errorf("repeats misses %d of %d distances", missed, windowSize-probeStep+1)
	}
	if repeats(random) {
		t.Error("repeats reports a repeat in random data")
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
