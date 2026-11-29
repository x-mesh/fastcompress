package main

import (
	"bytes"
	"fmt"
	"os"
	"testing"

	kflate "github.com/klauspost/compress/flate"
	"github.com/klauspost/compress/zstd"

	"github.com/x-mesh/fastcompress/gzip"
	fzstd "github.com/x-mesh/fastcompress/zstd"
)

// BenchmarkSmallStreams compresses the file that FASTCOMPRESS_RAW names as
// streams of 4 KB to 1 MB. Each stream is the next piece of the file: a CPU
// learns the branches of an input that it compresses again, and that hid a
// cost at the start of each stream (see posBase.restart in the gzip
// package). Every encoder uses its output buffer again.
func BenchmarkSmallStreams(b *testing.B) {
	f := os.Getenv("FASTCOMPRESS_RAW")
	if f == "" {
		b.Skip("FASTCOMPRESS_RAW not set")
	}
	raw, err := os.ReadFile(f)
	if err != nil {
		b.Fatal(err)
	}
	for _, n := range []int{4 << 10, 16 << 10, 64 << 10, 1 << 20} {
		if len(raw) < 2*n {
			continue
		}
		piece := func(i int) []byte {
			// whole pieces in turn: an offset modulo len(raw)-n gave the same
			// piece each time for a file of 2*n bytes
			o := i % (len(raw) / n) * n
			return raw[o : o+n]
		}
		run := func(name string, level int, encode func(src []byte)) {
			b.Run(fmt.Sprintf("%s/level=%d/%dK", name, level, n>>10), func(b *testing.B) {
				b.SetBytes(int64(n))
				i := 0
				for b.Loop() {
					encode(piece(i))
					i++
				}
			})
		}
		for _, level := range []int{1, 6, 9} {
			var dst []byte
			run("deflate", level, func(src []byte) {
				dst, _ = gzip.Deflate(dst[:0], src, level)
			})
			var buf bytes.Buffer
			w, err := kflate.NewWriter(&buf, level)
			if err != nil {
				b.Fatal(err)
			}
			run("deflate-klauspost", level, func(src []byte) {
				buf.Reset()
				w.Reset(&buf)
				w.Write(src)
				w.Close()
			})
		}
		for _, level := range []int{1, 3} {
			var dst []byte
			run("zstd", level, func(src []byte) {
				dst = fzstd.Encode(dst[:0], src, level)
			})
			enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.EncoderLevelFromZstd(level)), zstd.WithEncoderConcurrency(1))
			if err != nil {
				b.Fatal(err)
			}
			var kdst []byte
			run("zstd-klauspost", level, func(src []byte) {
				kdst = enc.EncodeAll(src, kdst[:0])
			})
		}
	}
}
