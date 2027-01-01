package gzip

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"math/rand/v2"
	"testing"
)

func randomBytes(seed uint64, n int) []byte {
	r := rand.New(rand.NewPCG(seed, 2))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

// TestAfterRandom compresses data that follows 1 MB of random bytes. An
// encoder that stops its search in random data must start it again.
func TestAfterRandom(t *testing.T) {
	random := randomBytes(1, 1<<20)
	r := rand.New(rand.NewPCG(3, 4))
	var log bytes.Buffer
	for log.Len() < 1<<20 {
		fmt.Fprintf(&log, "%d INFO id=%d path=/api/items/%d\n", r.IntN(1e6), r.IntN(1e6), r.IntN(100))
	}
	skewed := make([]byte, 1<<20)
	for i := range skewed {
		skewed[i] = byte(r.Uint32()) & byte(r.Uint32())
	}
	tests := []struct {
		name string
		data []byte
		// max is the largest size as a part of len(data)
		max float64
	}{
		{"random", randomBytes(5, 1<<20), 1.001},
		{"log", log.Bytes(), 0.45},
		{"base64", []byte(base64.StdEncoding.EncodeToString(random[:768<<10])), 0.77},
		{"skewed", skewed, 0.83},
	}
	for _, period := range []int{300, 8 << 10, 10007, 20000, windowSize} {
		tests = append(tests, struct {
			name string
			data []byte
			max  float64
		}{fmt.Sprintf("repeat %d", period), bytes.Repeat(random[:period], 1<<20/period), 0.2})
	}
	for _, tt := range tests {
		data := append(random[:len(random):len(random)], tt.data...)
		for level := HuffmanOnly; level <= BestCompression; level++ {
			if level == NoCompression || level == HuffmanOnly && tt.max < 0.5 {
				continue
			}
			out, err := Gzip(data, level)
			if err != nil {
				t.Fatal(err)
			}
			checkGunzip(t, out, data)
			limit := 1.001*float64(len(random)) + tt.max*float64(len(tt.data))
			if float64(len(out)) > limit {
				t.Errorf("%s, level %d: %d bytes, want at most %.0f", tt.name, level, len(out), limit)
			}

			var w bytes.Buffer
			z, err := NewWriterLevel(&w, level)
			if err != nil {
				t.Fatal(err)
			}
			writeChunks(t, z, r, data, 100000)
			if err := z.Close(); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(w.Bytes(), out) {
				t.Errorf("%s, level %d: the output of Writer differs from Gzip", tt.name, level)
			}
		}
	}
}

func checkGunzip(t *testing.T, comp, want []byte) {
	t.Helper()
	got, err := Gunzip(comp)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("Gunzip does not give the input back")
	}
}

func BenchmarkGzipRandom(b *testing.B) {
	noCheckCounts(b)
	data := randomBytes(1, 8<<20)
	for _, level := range []int{1, 6, 9} {
		b.Run(fmt.Sprintf("l%d", level), func(b *testing.B) {
			b.SetBytes(int64(len(data)))
			for b.Loop() {
				if _, err := Gzip(data, level); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
