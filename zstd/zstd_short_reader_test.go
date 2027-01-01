package zstd

import (
	"bytes"
	"errors"
	"io"
	"math/rand/v2"
	"testing"
)

// shortFrame compresses src to a frame that declares its size, or to one
// of a Writer, which does not.
func shortFrame(src []byte, level int, sized bool) []byte {
	if sized {
		return Encode(nil, src, level)
	}
	var buf bytes.Buffer
	w := NewWriter(&buf, level)
	w.Write(src)
	w.Close()
	return buf.Bytes()
}

// The output of a Reader does not depend on the streams that it or another
// Reader read before, also when those were damaged or not read to the end.
func TestReaderReuse(t *testing.T) {
	r := rand.New(rand.NewPCG(61, 62))
	data := sampleData(r, 3<<20)
	type frame struct{ src, z []byte }
	var frames []frame
	for _, n := range []int{0, 1, 100, 4096, 70000, zstdBlockMax, zstdBlockMax + 1, 600000, 3 << 20} {
		for _, level := range []int{1, 3} {
			for _, sized := range []bool{true, false} {
				frames = append(frames, frame{data[:n], shortFrame(data[:n], level, sized)})
			}
		}
	}
	// several frames in one stream, of sizes that grow and shrink
	frames = append(frames, frame{
		bytes.Join([][]byte{data[:10], data[:300000], data[:0], data[:5000]}, nil),
		bytes.Join([][]byte{shortFrame(data[:10], 1, true), shortFrame(data[:300000], 3, false), shortFrame(nil, 1, true), shortFrame(data[:5000], 1, true)}, nil),
	})
	var z *Reader
	open := func(src io.Reader) error {
		if z != nil && r.IntN(2) == 0 {
			return z.Reset(src)
		}
		if z != nil && r.IntN(4) > 0 {
			z.Close()
		}
		var err error
		if z, err = NewReader(src); err != nil {
			z = nil
		}
		return err
	}
	for range 400 {
		f := frames[r.IntN(len(frames))]
		if r.IntN(2) == 0 {
			bad := bytes.Clone(f.z)
			if r.IntN(2) == 0 {
				bad = bad[:r.IntN(len(bad))]
			} else {
				bad[r.IntN(len(bad))] ^= byte(1 + r.IntN(255))
			}
			if open(bytes.NewReader(bad)) == nil {
				io.CopyN(io.Discard, z, int64(r.IntN(len(f.src)+10)))
			}
		}
		f = frames[r.IntN(len(frames))]
		if err := open(bytes.NewReader(f.z)); err != nil {
			t.Fatal(err)
		}
		var got []byte
		var err error
		if r.IntN(2) == 0 {
			got, err = io.ReadAll(z)
		} else {
			var buf bytes.Buffer
			_, err = z.WriteTo(&buf)
			got = buf.Bytes()
		}
		if err != nil || !bytes.Equal(got, f.src) {
			t.Fatalf("frame of %d bytes: %d bytes, %v", len(f.src), len(got), err)
		}
	}
}

func benchNewReaderShort(b *testing.B, sized bool) {
	const pieces, size = 256, 4096
	data := sampleData(rand.New(rand.NewPCG(65, 66)), pieces*size)
	var frames [pieces][]byte
	for k := range frames {
		frames[k] = shortFrame(data[k*size:(k+1)*size], 3, sized)
	}
	got := make([]byte, size+1)
	var src bytes.Reader
	b.SetBytes(size)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		k := i % pieces
		src.Reset(frames[k])
		z, err := NewReader(&src)
		if err != nil {
			b.Fatal(err)
		}
		n, err := io.ReadFull(z, got)
		if !errors.Is(err, io.ErrUnexpectedEOF) || !bytes.Equal(got[:n], data[k*size:(k+1)*size]) {
			b.Fatalf("stream %d: %d bytes, %v", i, n, err)
		}
		if err := z.Close(); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkNewReaderShort reads 4 KB streams, each with a new Reader, and
// compares the output with the input. The streams are 256 pieces of data in
// turn: a CPU learns the branches of an input that it reads again. The
// frames of Encode declare their size, those of a Writer do not.
func BenchmarkNewReaderShort(b *testing.B) {
	b.Run("Encode", func(b *testing.B) { benchNewReaderShort(b, true) })
	b.Run("Writer", func(b *testing.B) { benchNewReaderShort(b, false) })
}
