package zstd

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"hash/crc32"
	"io"
	"math/rand/v2"
	"testing"
)

// writerCase is one stream for a Writer: data in writes of chunk bytes, with
// a Flush after each flush bytes unless flush is 0.
type writerCase struct {
	name         string
	size         int
	chunk, flush int
	// digests are the first 8 bytes of the SHA-256 of the output at levels 1
	// and 3
	digests [2]string
}

var writerCases = []writerCase{
	{"empty", 0, 1, 0, [2]string{"355382acc32b8812", "429ed24358dddc6e"}},
	{"1", 1, 1, 0, [2]string{"2c19e6ab5c518438", "d7e9211fdb45da56"}},
	{"9", 9, 2, 0, [2]string{"9bbab5dee4ab0116", "d3aa4acfb38b6dc5"}},
	{"4K", 4096, 4096, 0, [2]string{"10b8141171f6c9c6", "dd682db9a893801b"}},
	{"4K by 7", 4096, 7, 0, [2]string{"10b8141171f6c9c6", "dd682db9a893801b"}},
	{"4K flush", 4096, 500, 1000, [2]string{"f5718658dfbc4849", "186934f8fbe59747"}},
	{"20K", 20000, 4096, 0, [2]string{"758bee6385e7ac43", "0ee3dff4bd2c7dbb"}},
	{"block-1", zstdBlockMax - 1, 10000, 0, [2]string{"c4243139b8f9b61d", "3e799ba4b2cb019b"}},
	{"block", zstdBlockMax, zstdBlockMax, 0, [2]string{"049e8e5b395b524e", "b0f415790d9427d3"}},
	{"block+1", zstdBlockMax + 1, 10000, 0, [2]string{"07fb65abfac7a78d", "34cff12b0d3fbee7"}},
	{"1M", 1 << 20, 32 << 10, 0, [2]string{"f7c56511402c84cb", "b6dc0b58baccbabf"}},
	{"1M flush", 1 << 20, 32 << 10, 200 << 10, [2]string{"afe9e34e47d6b0d7", "bc8ca27a211ab765"}},
	// past two windows and a block of both levels, so the history slides
	{"20M", 20 << 20, 100003, 0, [2]string{"4d011bda3281e697", "7c7f47b62126008c"}},
	{"20M in one", 20 << 20, 20 << 20, 0, [2]string{"4d011bda3281e697", "7c7f47b62126008c"}},
}

func (c *writerCase) run(t *testing.T, w *Writer, data []byte) {
	t.Helper()
	sinceFlush := 0
	for p := data[:c.size]; len(p) > 0; {
		n := min(c.chunk, len(p))
		if m, err := w.Write(p[:n]); m != n || err != nil {
			t.Fatalf("%s: Write: %d, %v", c.name, m, err)
		}
		p = p[n:]
		if sinceFlush += n; c.flush > 0 && sinceFlush >= c.flush {
			if err := w.Flush(); err != nil {
				t.Fatalf("%s: Flush: %v", c.name, err)
			}
			sinceFlush = 0
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("%s: Close: %v", c.name, err)
	}
}

// The output of a Writer depends only on the input, the level and the
// flushes: not on the writes, nor on what the Writer or another one
// compressed before.
func TestWriterOutput(t *testing.T) {
	data := sampleData(rand.New(rand.NewPCG(41, 42)), 20<<20)
	check := func(t *testing.T, c *writerCase, level int, out []byte) {
		t.Helper()
		sum := sha256.Sum256(out)
		if got, want := hex.EncodeToString(sum[:8]), c.digests[level/2]; got != want {
			t.Errorf("%s, level %d: digest %s, want %s", c.name, level, got, want)
		}
		if got, err := Decode(out); err != nil || !bytes.Equal(got, data[:c.size]) {
			t.Errorf("%s, level %d: round trip: %v", c.name, level, err)
		}
	}
	t.Run("new", func(t *testing.T) {
		t.Parallel()
		for i := range writerCases {
			for _, level := range []int{1, 3} {
				var buf bytes.Buffer
				writerCases[i].run(t, NewWriter(&buf, level), data)
				check(t, &writerCases[i], level, buf.Bytes())
			}
		}
	})
	t.Run("reset", func(t *testing.T) {
		t.Parallel()
		r := rand.New(rand.NewPCG(43, 44))
		w := NewWriter(io.Discard, 1)
		for range 60 {
			c, level := &writerCases[r.IntN(len(writerCases))], 1+2*r.IntN(2)
			if r.IntN(3) == 0 {
				// a stream left open
				w.Reset(io.Discard, 1+2*r.IntN(2))
				if _, err := w.Write(data[:r.IntN(300000)]); err != nil {
					t.Fatal(err)
				}
			}
			var buf bytes.Buffer
			w.Reset(&buf, level)
			c.run(t, w, data)
			check(t, c, level, buf.Bytes())
		}
	})
}

// BenchmarkNewWriterShort compresses 4 KB streams at level 3, each with a new
// Writer. The streams are 256 pieces of data in turn: a CPU learns the
// branches of an input that it compresses again. It fails if the output
// changes.
func BenchmarkNewWriterShort(b *testing.B) {
	const pieces, size = 256, 4096
	const shortDigest = 0xf529794c
	data := sampleData(rand.New(rand.NewPCG(45, 46)), pieces*size)
	var sums [pieces]uint32
	var buf bytes.Buffer
	b.SetBytes(size)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		k := i % pieces
		buf.Reset()
		w := NewWriter(&buf, 3)
		w.Write(data[k*size : (k+1)*size])
		if err := w.Close(); err != nil {
			b.Fatal(err)
		}
		sum := crc32.ChecksumIEEE(buf.Bytes())
		if i >= pieces && sum != sums[k] {
			b.Fatalf("stream %d: the output for piece %d changed", i, k)
		}
		sums[k] = sum
	}
	b.StopTimer()
	if b.N >= pieces {
		all := uint32(0)
		for _, s := range sums {
			all = all*16777619 ^ s
		}
		if all != shortDigest {
			b.Fatalf("digest of the output is %#x, want %#x", all, shortDigest)
		}
	}
}
