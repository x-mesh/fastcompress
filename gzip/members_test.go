package gzip

import (
	"bytes"
	stdgzip "compress/gzip"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand/v2"
	"sync"
	"testing"
)

// logPiece returns n bytes of log lines.
func logPiece(r *rand.Rand, n int) []byte {
	var b bytes.Buffer
	for b.Len() < n {
		fmt.Fprintf(&b, "%d INFO id=%d path=/api/items/%d took=%dus\n", r.IntN(1e6), r.IntN(1e7), r.IntN(1000), r.IntN(5000))
	}
	return b.Bytes()[:n]
}

// randomMembers returns gzip members with stored, fixed and dynamic blocks,
// and the data in them.
func randomMembers(t testing.TB, r *rand.Rand, count int) (comp, want []byte) {
	for range count {
		var data []byte
		n := r.IntN(300)
		if r.IntN(4) == 0 {
			n = r.IntN(20000)
		}
		switch r.IntN(4) {
		case 0:
			data = randomBytes(r.Uint64(), n)
		case 1:
			data = bytes.Repeat([]byte{byte(r.Uint32())}, n)
		default:
			data = logPiece(r, n)
		}
		level := r.IntN(12) - 2
		if r.IntN(2) == 0 {
			m, err := Gzip(data, level)
			if err != nil {
				t.Fatal(err)
			}
			comp = append(comp, m...)
		} else {
			var b bytes.Buffer
			w, err := stdgzip.NewWriterLevel(&b, level)
			if err != nil {
				t.Fatal(err)
			}
			w.Name = "name"[:r.IntN(5)]
			w.Write(data)
			w.Close()
			comp = append(comp, b.Bytes()...)
		}
		want = append(want, data...)
	}
	return comp, want
}

func stdGunzipErr(src []byte) ([]byte, error) {
	z, err := stdgzip.NewReader(bytes.NewReader(src))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(z)
}

// TestGunzipMembers decodes streams of many members on several goroutines,
// some of them damaged or cut, and compares the result with compress/gzip. A
// member must not see the state of the one before it.
func TestGunzipMembers(t *testing.T) {
	var wg sync.WaitGroup
	for g := range uint64(4) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := rand.New(rand.NewPCG(g, 11))
			for i := range 60 {
				comp, want := randomMembers(t, r, 1+r.IntN(20))
				got, err := Gunzip(comp)
				if err != nil || !bytes.Equal(got, want) {
					t.Errorf("goroutine %d, stream %d: wrong data, error %v", g, i, err)
					return
				}
				for range 20 {
					bad := bytes.Clone(comp)
					if r.IntN(2) == 0 {
						bad = bad[:r.IntN(len(bad))]
					} else {
						bad[r.IntN(len(bad))] ^= 1 << r.IntN(8)
					}
					// Gunzip allocates the size that the last 4 bytes give,
					// up to 4 GB.
					if len(bad) < 4 || binary.LittleEndian.Uint32(bad[len(bad)-4:]) > 1<<20 {
						continue
					}
					want, wantErr := stdGunzipErr(bad)
					got, err := Gunzip(bad)
					if (err == nil) != (wantErr == nil) {
						t.Errorf("goroutine %d, stream %d: error %v, compress/gzip gives %v", g, i, err, wantErr)
						return
					}
					if err == nil && !bytes.Equal(got, want) {
						t.Errorf("goroutine %d, stream %d: data differs from compress/gzip", g, i)
						return
					}
				}
			}
		}()
	}
	wg.Wait()
}

// TestGunzipMemberHistory checks that a match cannot reach into the output of
// the member before.
func TestGunzipMemberHistory(t *testing.T) {
	first, err := Gzip([]byte("0123456789"), 6)
	if err != nil {
		t.Fatal(err)
	}
	// a fixed block: a match of length 3 at distance 1, and the end code
	second := append([]byte{0x1f, 0x8b, 8, 0, 0, 0, 0, 0, 0, 255}, 0x03, 0x02, 0x00)
	second = append(second, make([]byte, 40)...)
	if _, err := Gunzip(append(first, second...)); err != ErrCorrupt {
		t.Errorf("error %v, want %v", err, ErrCorrupt)
	}
}

func BenchmarkGunzipMembers(b *testing.B) {
	r := rand.New(rand.NewPCG(1, 2))
	var comp []byte
	size := 0
	for range 5000 {
		m, err := Gzip(logPiece(r, 100), 6)
		if err != nil {
			b.Fatal(err)
		}
		comp = append(comp, m...)
		size += 100
	}
	b.SetBytes(int64(size))
	b.ReportAllocs()
	for b.Loop() {
		out, err := Gunzip(comp)
		if err != nil || len(out) != size {
			b.Fatal(len(out), err)
		}
	}
}
