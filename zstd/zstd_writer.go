package zstd

import (
	"encoding/binary"
	"errors"
	"io"
	"runtime"
	"sync"
)

var errWriterClosed = errors.New("zstd: write after Close")

// Writer compresses what is written to it into one zstd frame, which
// Close ends. Levels are as for Encode. The frame does not declare its
// content size. It keeps two windows of history: 4 MB at levels below 3,
// 16 MB from 3.
//
// With more than one CPU, a Writer emits blocks on another goroutine
// while Write finds the sequences of the next ones, and a write error from
// the underlying writer shows at the next Flush or Close. Close ends that
// goroutine.
type Writer struct {
	w     io.Writer
	level int
	e     *zenc
	buf   []byte // history, then the input not yet compressed from start
	limit int    // buf grows up to this size
	start int
	err   error

	// the emitting side, on this goroutine or another
	out    []byte
	header bool // the frame header is written
	werr   error

	ch   chan *encBlk // to the emitting goroutine; nil if there is none
	free chan *encBlk
	ack  chan struct{}
}

// writerMem is the memory of a Writer that Close gives back.
type writerMem struct {
	e        *zenc
	buf, out []byte
	free     chan *encBlk
}

var writerPool sync.Pool

// release gives the memory of z to the next Writer. No goroutine of z may
// run.
func (z *Writer) release() {
	writerPool.Put(&writerMem{z.e, z.buf[:0], z.out[:0], z.free})
	z.e, z.buf, z.out, z.free, z.w = nil, nil, nil, nil, nil
}

// NewWriter returns a Writer that writes to w at level.
func NewWriter(w io.Writer, level int) *Writer {
	z := &Writer{}
	z.Reset(w, level)
	return z
}

// Reset discards the state of z and starts a new frame to w. It keeps z's
// buffers, or takes buffers from a pool after Close.
func (z *Writer) Reset(w io.Writer, level int) {
	z.stop()
	if z.e == nil {
		if m, _ := writerPool.Get().(*writerMem); m != nil {
			z.e, z.buf, z.out, z.free = m.e, m.buf, m.out, m.free
		} else {
			z.e = &zenc{}
		}
	}
	e := z.e
	e.reset(level, -1)
	// two windows and a block: sliding the history back copies a window
	// for each window compressed
	limit := 2*e.window + zstdBlockMax
	*z = Writer{w: w, level: level, e: e, buf: z.buf[:0], limit: limit, out: z.out[:0], free: z.free}
}

// stop ends the emitting goroutine once it has emitted every block sent.
func (z *Writer) stop() {
	if z.ch != nil {
		close(z.ch)
		<-z.ack
		z.ch = nil
	}
}

func (z *Writer) Write(p []byte) (int, error) {
	if z.err != nil {
		return 0, z.err
	}
	n := len(p)
	for len(p) > 0 {
		if len(z.buf) == z.limit {
			z.slide()
		}
		if len(z.buf) == cap(z.buf) {
			z.grow(len(p))
		}
		k := copy(z.buf[len(z.buf):min(cap(z.buf), z.limit)], p)
		z.buf = z.buf[:len(z.buf)+k]
		p = p[k:]
		for len(z.buf)-z.start >= zstdBlockMax {
			z.block(z.start+zstdBlockMax, false)
		}
		if z.err != nil {
			return n - len(p), z.err
		}
	}
	return n, nil
}

// Flush compresses the input written so far into a block and writes the
// output to the underlying writer.
func (z *Writer) Flush() error {
	if z.err != nil {
		return z.err
	}
	if len(z.buf) > z.start {
		z.block(len(z.buf), false)
	}
	z.sync()
	return z.err
}

// sync waits until every block sent is written, and takes up a write
// error.
func (z *Writer) sync() {
	if z.ch != nil {
		z.ch <- nil
		<-z.ack
	}
	if z.err == nil {
		z.err = z.werr
	}
}

// Close compresses the rest of the input, ends the frame with its checksum,
// and writes the output. It does not close the underlying writer. Close
// gives z's buffers back to a pool; Reset makes z usable again.
func (z *Writer) Close() error {
	if z.err != nil {
		z.stop()
		if z.err == errWriterClosed {
			return nil
		}
		return z.err
	}
	z.block(len(z.buf), true)
	z.stop()
	if z.err == nil {
		z.err = z.werr
	}
	if z.err != nil {
		return z.err
	}
	z.out = binary.LittleEndian.AppendUint32(z.out[:0], uint32(z.e.hash.sum()))
	z.write()
	if z.werr != nil {
		z.err = z.werr
		return z.err
	}
	z.err = errWriterClosed
	z.release()
	return nil
}

// minWriterBuf is the least size of the input buffer, and a stream that
// needs more than bigWriterBuf gets a buffer of the full size.
const (
	minWriterBuf = 4 << 10
	bigWriterBuf = 1 << 20
)

// grow makes room in buf for n more bytes, or for as many as the limit
// allows. A buffer of the full size, 16 MB at level 3, took most of the time
// of a stream of a few KB.
func (z *Writer) grow(n int) {
	size := max(2*cap(z.buf), len(z.buf)+n, minWriterBuf)
	if size > bigWriterBuf {
		size = z.limit
	}
	buf := make([]byte, len(z.buf), size)
	copy(buf, z.buf)
	z.buf = buf
}

// slide keeps the last window of history and moves it to the start of buf.
func (z *Writer) slide() {
	shift := z.start - z.e.window
	if shift <= 0 {
		return
	}
	copy(z.buf, z.buf[shift:])
	z.buf = z.buf[:len(z.buf)-shift]
	z.start -= shift
	z.e.shiftTables(shift)
}

// block finds the sequences of buf[start:end] and emits the block, here or
// on the emitting goroutine.
func (z *Writer) block(end int, last bool) {
	e := z.e
	blk := z.buf[z.start:end]
	run := len(blk) > 0 && isRun(blk)
	// with no block after this one, another goroutine saves no time
	if z.ch == nil && !last && runtime.GOMAXPROCS(0) > 1 {
		z.ch = make(chan *encBlk, pipeDepth)
		z.ack = make(chan struct{})
		if z.free == nil {
			z.free = make(chan *encBlk, pipeDepth+2)
			for range pipeDepth + 2 {
				z.free <- &encBlk{}
			}
		}
		go z.emitter()
	}
	if z.ch == nil {
		if !run {
			e.find(z.buf, z.start, end)
		}
		z.emit(blk, e.lits, e.seqs, run, last)
	} else {
		b := <-z.free
		if !run {
			e.lits, e.seqs = b.lits, b.seqs
			e.find(z.buf, z.start, end)
			b.lits, b.seqs = e.lits, e.seqs
		}
		// buf slides, so the block takes a copy
		b.blk = append(b.blk[:0], blk...)
		b.run, b.last = run, last
		z.ch <- b
	}
	z.start = end
}

// emitter emits the blocks from z.ch; a nil block asks it to report that
// it has written the ones before.
func (z *Writer) emitter() {
	for b := range z.ch {
		if b == nil {
			z.ack <- struct{}{}
			continue
		}
		z.emit(b.blk, b.lits, b.seqs, b.run, b.last)
		z.free <- b
	}
	z.ack <- struct{}{}
}

// emit writes one block, with the frame header first.
func (z *Writer) emit(blk, lits []byte, seqs []encSeq, run, last bool) {
	e := z.e
	z.out = z.out[:0]
	if !z.header {
		z.out = binary.LittleEndian.AppendUint32(z.out, zstdMagic)
		z.out = append(z.out, 1<<2, byte((e.windowLog-10)<<3)) // checksum, no content size
		z.header = true
	}
	z.out = e.emit(z.out, blk, lits, seqs, run, last)
	e.hash.write(blk)
	z.write()
}

func (z *Writer) write() {
	if z.werr != nil {
		return
	}
	if _, err := z.w.Write(z.out); err != nil {
		z.werr = err
	}
}
