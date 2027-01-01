package zstd

import (
	"bytes"
	"math/rand/v2"
	"sync"
	"testing"
)

// A closed Writer does not use the memory that it gave back.
func TestWriterAfterClose(t *testing.T) {
	data := sampleData(rand.New(rand.NewPCG(53, 54)), 10000)
	var a, b bytes.Buffer
	w := NewWriter(&a, 3)
	w.Write(data)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	size := a.Len()
	next := NewWriter(&b, 3)
	next.Write(data[:5000])
	if n, err := w.Write(data); n != 0 || err != errWriterClosed {
		t.Errorf("Write after Close: %d, %v", n, err)
	}
	if err := w.Flush(); err != errWriterClosed {
		t.Errorf("Flush after Close: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	next.Write(data[5000:])
	if err := next.Close(); err != nil {
		t.Fatal(err)
	}
	if a.Len() != size || !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Error("the closed Writer changed the output")
	}
}

func TestWriterConcurrentStreams(t *testing.T) {
	data := sampleData(rand.New(rand.NewPCG(55, 56)), 1<<20)
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := rand.New(rand.NewPCG(57, uint64(g)))
			for range 60 {
				n := r.IntN(30000)
				if r.IntN(10) == 0 {
					n = r.IntN(400000)
				}
				from := r.IntN(len(data) - n)
				var buf bytes.Buffer
				w := NewWriter(&buf, 1+2*r.IntN(2))
				w.Write(data[from : from+n])
				if err := w.Close(); err != nil {
					t.Error(err)
					return
				}
				if got, err := Decode(buf.Bytes()); err != nil || !bytes.Equal(got, data[from:from+n]) {
					t.Errorf("%d bytes: round trip: %v", n, err)
					return
				}
			}
		}()
	}
	wg.Wait()
}
