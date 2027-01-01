package zstd

import (
	"bytes"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"runtime"
	"strconv"
	"testing"
	"time"
)

func TestRoundTrip(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	inputs := [][]byte{nil, {1}, []byte("hello, hello, hello, zstd"), bytes.Repeat([]byte{7}, 300000)}
	for _, n := range []int{100, 1000, 5000, 70000, 200 << 10, 1 << 20, 3 << 20} {
		inputs = append(inputs, sampleData(r, n))
	}
	rnd := make([]byte, 100000)
	for i := range rnd {
		rnd[i] = byte(r.Uint32())
	}
	inputs = append(inputs, rnd)
	for _, level := range []int{1, 3} {
		for i, in := range inputs {
			comp := Encode(nil, in, level)
			got, err := Decode(comp)
			if err != nil {
				t.Fatalf("level %d, input %d (%d bytes): %v", level, i, len(in), err)
			}
			if !bytes.Equal(got, in) {
				t.Fatalf("level %d, input %d (%d bytes): round trip differs", level, i, len(in))
			}
		}
	}
}

// FASTCOMPRESS_ZSTD_ENC_BENCH names one file to compress, at the level in
// FASTCOMPRESS_ZSTD_LEVEL (default 1).
func BenchmarkEncode(b *testing.B) {
	level, _ := strconv.Atoi(os.Getenv("FASTCOMPRESS_ZSTD_LEVEL"))
	level = max(level, 1)
	f := os.Getenv("FASTCOMPRESS_ZSTD_ENC_BENCH")
	if f == "" {
		b.Skip("FASTCOMPRESS_ZSTD_ENC_BENCH not set")
	}
	src, err := os.ReadFile(f)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(src)))
	var out []byte
	for b.Loop() {
		out = Encode(out[:0], src, level)
	}
}

func FuzzRoundTrip(f *testing.F) {
	f.Add([]byte("hello, hello, hello, zstd"), byte(1))
	f.Add(bytes.Repeat([]byte("abcd"), 1000), byte(1))
	f.Fuzz(func(t *testing.T, data []byte, level byte) {
		comp := Encode(nil, data, int(level%3)+1)
		got, err := Decode(comp)
		if err != nil {
			t.Fatalf("%d bytes: %v", len(data), err)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("%d bytes: round trip differs", len(data))
		}
	})
}

// Encode appends to dst and leaves what it held.
func TestEncodeAppends(t *testing.T) {
	prefix := []byte("prefix")
	out := Encode(append([]byte(nil), prefix...), []byte("hello, zstd"), 1)
	if !bytes.HasPrefix(out, prefix) {
		t.Fatal("prefix overwritten")
	}
	got, err := Decode(out[len(prefix):])
	if err != nil || string(got) != "hello, zstd" {
		t.Fatalf("got %q, %v", got, err)
	}
}

// Moving the table base, which inputs past 1 GB do, keeps the output valid
// and the ratio close.
func TestRebase(t *testing.T) {
	r := rand.New(rand.NewPCG(13, 14))
	// past the 8 MB window of level 3, so both levels move the base
	data := sampleData(r, 12<<20)
	for _, level := range []int{1, 3} {
		plain := Encode(nil, data, level)
		old := rebaseAt
		rebaseAt = 1 << 18
		moved := Encode(nil, data, level)
		rebaseAt = old
		got, err := Decode(moved)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("level %d: round trip after rebase: %v", level, err)
		}
		if float64(len(moved)) > 1.01*float64(len(plain)) {
			t.Errorf("level %d: %d bytes with rebasing, %d without", level, len(moved), len(plain))
		}
	}
}

func writeZstd(t *testing.T, data []byte, level, chunk int) []byte {
	var buf bytes.Buffer
	w := NewWriter(&buf, level)
	for p := data; len(p) > 0; {
		n := min(chunk, len(p))
		if _, err := w.Write(p[:n]); err != nil {
			t.Fatal(err)
		}
		p = p[n:]
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestWriter(t *testing.T) {
	r := rand.New(rand.NewPCG(15, 16))
	// 20 MB slides the history of both levels
	big := sampleData(r, 20<<20)
	for _, tc := range []struct {
		data  []byte
		chunk int
	}{
		{nil, 1}, {[]byte("x"), 1}, {sampleData(r, 300<<10), 1}, {sampleData(r, 300<<10), 1000},
		{big, 1 << 20}, {big, 100003},
	} {
		for _, level := range []int{1, 3} {
			comp := writeZstd(t, tc.data, level, tc.chunk)
			got, err := Decode(comp)
			if err != nil || !bytes.Equal(got, tc.data) {
				t.Fatalf("level %d, %d bytes in %d-byte writes: %v", level, len(tc.data), tc.chunk, err)
			}
			if len(tc.data) > 1<<20 {
				got, err = readAllZstd(bytes.NewReader(comp), 64<<10)
				if err != nil || !bytes.Equal(got, tc.data) {
					t.Fatalf("level %d: Reader: %v", level, err)
				}
				// the stream costs at most 1% more than one Encode call
				if whole := Encode(nil, tc.data, level); float64(len(comp)) > 1.01*float64(len(whole)) {
					t.Errorf("level %d: %d bytes streamed, %d whole", level, len(comp), len(whole))
				}
			}
		}
	}
}

// After Flush, the output so far decodes to everything written.
func TestWriterFlush(t *testing.T) {
	r := rand.New(rand.NewPCG(17, 18))
	data := sampleData(r, 1<<20)
	var buf bytes.Buffer
	w := NewWriter(&buf, 1)
	written := 0
	for _, cut := range []int{1000, 5000, 400 << 10, 1 << 20} {
		if _, err := w.Write(data[written:cut]); err != nil {
			t.Fatal(err)
		}
		written = cut
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
		got, err := readAllZstd(bytes.NewReader(buf.Bytes()), 4096)
		if err != io.ErrUnexpectedEOF || !bytes.Equal(got, data[:cut]) {
			t.Fatalf("after Flush at %d: %d bytes, %v", cut, len(got), err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := Decode(buf.Bytes()); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("after Close: %v", err)
	}
	if _, err := w.Write([]byte("x")); err != errWriterClosed {
		t.Errorf("Write after Close: got %v", err)
	}
	if err := w.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	var buf2 bytes.Buffer
	w.Reset(&buf2, 3)
	w.Write(data[:1000])
	w.Close()
	if got, err := Decode(buf2.Bytes()); err != nil || !bytes.Equal(got, data[:1000]) {
		t.Fatalf("after Reset: %v", err)
	}
}

func FuzzWriter(f *testing.F) {
	f.Add([]byte("hello, hello, hello, zstd"), byte(1), uint16(3), uint16(7))
	f.Fuzz(func(t *testing.T, data []byte, level byte, chunk, flushAt uint16) {
		var buf bytes.Buffer
		w := NewWriter(&buf, int(level%3)+1)
		c := int(chunk%4096) + 1
		for i := 0; i < len(data); i += c {
			w.Write(data[i:min(i+c, len(data))])
			if flushAt > 0 && (i/c)%int(flushAt) == 0 {
				w.Flush()
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		got, err := Decode(buf.Bytes())
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("%d bytes: %v", len(data), err)
		}
	})
}

// For an input of a known size, the hash tables have no more entries than the
// next power of two above the size: reset fills every entry.
func TestEncodeTableSize(t *testing.T) {
	for _, c := range []struct{ level, size, short, long int }{
		{1, -1, 1 << 15, 0},
		{3, -1, 1 << 15, 1 << 17},
		{1, 0, 1 << minHashLog, 0},
		{3, 100, 1 << minHashLog, 1 << minHashLog},
		{1, 4096, 1 << 13, 0},
		{3, 4096, 1 << 13, 1 << 13},
		{3, 40000, 1 << 15, 1 << 16},
		{3, 1 << 20, 1 << 15, 1 << 17},
	} {
		var e zenc
		e.reset(c.level, c.size)
		if len(e.table) != c.short || (c.long > 0 && len(e.long) != c.long) || (c.long == 0) != (e.longLog == 0) {
			t.Errorf("level %d, size %d: tables of %d and %d entries, want %d and %d", c.level, c.size, len(e.table), len(e.long), c.short, c.long)
		}
	}
	// an encoder that held small tables gives the same output as a new one
	r := rand.New(rand.NewPCG(31, 32))
	big := sampleData(r, 300000)
	for _, level := range []int{1, 3} {
		var fresh, used zenc
		fresh.reset(level, len(big))
		want := fresh.frame(nil, big)
		for _, n := range []int{0, 50, 3000, 70000} {
			small := sampleData(r, n)
			used.reset(level, len(small))
			z := used.frame(nil, small)
			if got, err := Decode(z); err != nil || !bytes.Equal(got, small) {
				t.Fatalf("level %d, %d bytes: round trip: %v", level, n, err)
			}
			used.reset(level, len(big))
			if got := used.frame(nil, big); !bytes.Equal(got, want) {
				t.Fatalf("level %d: output after a %d-byte input differs", level, n)
			}
		}
	}
}

// resetTable fills a table of each size with the entry that is out of every
// window, also a table that held other entries.
func TestResetTable(t *testing.T) {
	var tab []uint64
	for _, log := range []uint{17, 0, 1, 2, 3, 10, 13, 15, 17, 5} {
		for i := range tab {
			tab[i] = uint64(i)<<32 | 7
		}
		tab = resetTable(tab, log)
		if len(tab) != 1<<log {
			t.Fatalf("log %d: %d entries", log, len(tab))
		}
		for i, x := range tab {
			if x != 0xc0000000 {
				t.Fatalf("log %d: entry %d is %#x", log, i, x)
			}
		}
	}
}

// The second pipelined frame of an encoder uses the blocks of the first.
func TestPipelinedKeepsBlocks(t *testing.T) {
	if runtime.GOMAXPROCS(0) < 2 {
		t.Skip("one CPU: Encode does not use the pipeline")
	}
	old := pipeMinSize
	pipeMinSize = 0
	defer func() { pipeMinSize = old }()
	r := rand.New(rand.NewPCG(33, 34))
	a, b := sampleData(r, 700000), sampleData(r, 500000)
	for _, level := range []int{1, 3} {
		var fresh, used zenc
		fresh.reset(level, len(b))
		want := fresh.frame(nil, b)
		used.reset(level, len(a))
		za := used.frame(nil, a)
		if got, err := Decode(za); err != nil || !bytes.Equal(got, a) {
			t.Fatalf("level %d: round trip of the first frame: %v", level, err)
		}
		blks := append([]*encBlk(nil), used.blks...)
		if len(blks) != pipeDepth+2 {
			t.Fatalf("level %d: %d blocks kept, want %d", level, len(blks), pipeDepth+2)
		}
		used.reset(level, len(b))
		if got := used.frame(nil, b); !bytes.Equal(got, want) {
			t.Fatalf("level %d: second frame differs from a new encoder", level)
		}
		for i, blk := range used.blks {
			if blk != blks[i] {
				t.Fatalf("level %d: block %d is new in the second frame", level, i)
			}
		}
	}
}

// The pipelined encoder writes the same bytes as the serial one.
func TestPipelinedMatchesSerial(t *testing.T) {
	r := rand.New(rand.NewPCG(21, 22))
	data := sampleData(r, 5<<20)
	for _, level := range []int{1, 3} {
		piped := Encode(nil, data, level)
		old := pipeMinSize
		pipeMinSize = math.MaxInt
		serial := Encode(nil, data, level)
		pipeMinSize = old
		if !bytes.Equal(piped, serial) {
			t.Errorf("level %d: pipelined and serial output differ", level)
		}
	}
}

type budgetWriter struct{ n int }

func (w *budgetWriter) Write(p []byte) (int, error) {
	if w.n < len(p) {
		return 0, io.ErrShortWrite
	}
	w.n -= len(p)
	return len(p), nil
}

// A failing underlying writer shows at Flush or Close, and z does not hang.
func TestWriterError(t *testing.T) {
	r := rand.New(rand.NewPCG(23, 24))
	data := sampleData(r, 2<<20)
	w := NewWriter(&budgetWriter{n: 50000}, 1)
	w.Write(data)
	if err := w.Flush(); err != io.ErrShortWrite {
		t.Errorf("Flush: got %v", err)
	}
	if _, err := w.Write(data[:10]); err != io.ErrShortWrite {
		t.Errorf("Write after the error: got %v", err)
	}
	if err := w.Close(); err != io.ErrShortWrite {
		t.Errorf("Close: got %v", err)
	}
	w = NewWriter(&budgetWriter{n: 50000}, 3)
	w.Write(data)
	if err := w.Close(); err != io.ErrShortWrite {
		t.Errorf("Close without Flush: got %v", err)
	}
}

// emitters returns the number of emitting goroutines of all Writers.
func emitters() int {
	buf := make([]byte, 1<<20)
	return bytes.Count(buf[:runtime.Stack(buf, true)], []byte("zstd.(*Writer).emitter("))
}

// Close ends the emitting goroutine also after Flush returned a write error.
func TestWriterCloseAfterError(t *testing.T) {
	if runtime.GOMAXPROCS(0) < 2 {
		t.Skip("one CPU: a Writer has no goroutine")
	}
	before := emitters()
	w := NewWriter(&budgetWriter{}, 1)
	w.Write([]byte("x"))
	if err := w.Flush(); err != io.ErrShortWrite {
		t.Fatalf("Flush: got %v", err)
	}
	if n := emitters(); n != before+1 {
		t.Fatalf("%d emitting goroutines after Flush, want %d", n, before+1)
	}
	for range 2 {
		if err := w.Close(); err != io.ErrShortWrite {
			t.Errorf("Close: got %v", err)
		}
	}
	// the goroutine returns just after Close stops waiting for it
	for end := time.Now().Add(5 * time.Second); emitters() > before; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the emitting goroutine still runs after Close")
		}
	}
	var buf bytes.Buffer
	w.Reset(&buf, 1)
	w.Write([]byte("hello"))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := Decode(buf.Bytes()); err != nil || string(got) != "hello" {
		t.Fatalf("after Reset: %q, %v", got, err)
	}
}

// sampleData returns n bytes of random runs, short periods and repeats from
// far back, as the gzip package's tests do.
func sampleData(r *rand.Rand, n int) []byte {
	b := make([]byte, 0, n)
	for len(b) < n {
		switch r.IntN(4) {
		case 0: // random bytes
			for k := r.IntN(64); k > 0; k-- {
				b = append(b, byte(r.Uint32()))
			}
		case 1: // run of one byte
			c := byte(r.Uint32())
			for k := r.IntN(300); k > 0; k-- {
				b = append(b, c)
			}
		case 2: // short period
			p := 1 + r.IntN(20)
			unit := make([]byte, p)
			for i := range unit {
				unit[i] = byte('a' + r.IntN(26))
			}
			for k := r.IntN(30); k > 0; k-- {
				b = append(b, unit...)
			}
		default: // repeat from far back
			if len(b) > 0 {
				s := r.IntN(len(b))
				k := min(r.IntN(400), len(b)-s)
				b = append(b, b[s:s+k]...)
			}
		}
	}
	return b[:n]
}
