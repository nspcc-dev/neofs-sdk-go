package protobuf

import (
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"syscall"

	"google.golang.org/grpc/mem"
)

// ErrInvalidWrite is returned when [io.Writer] violates its contract by
// returning a count which is negative or exceeds the data length.
var ErrInvalidWrite = errors.New("writer returned invalid count from Write")

// MemBuffer is a buffer for some protobuf message. MemBuffer must be
// initialized using [MemBufferPool].
type MemBuffer struct {
	mem.SliceBuffer
	from int
	to   int
	refs atomic.Int32
	pool *sync.Pool
}

// SetBounds seals underlying message with given bounds.
func (x *MemBuffer) SetBounds(from, to int) {
	x.from = from
	x.to = to
}

// ReadOnlyData returns final length of the underlying message. ReadOnlyData returns undefined
// value before [MemBuffer.SetBounds].
//
// ReadOnlyData implements [mem.Buffer].
func (x *MemBuffer) ReadOnlyData() []byte {
	return x.SliceBuffer[x.from:x.to]
}

// Len returns final length of the underlying message. Len returns undefined
// value before [MemBuffer.SetBounds].
//
// Len implements [mem.Buffer].
func (x *MemBuffer) Len() int {
	return x.to - x.from
}

// Ref increments ref counter for x.
//
// Ref panics if x has already been freed.
//
// Ref implements [mem.Buffer].
func (x *MemBuffer) Ref() {
	if x.refs.Add(1) <= 1 {
		panic("ref of freed buffer")
	}
}

// Free decrements ref counter for x. If counter reaches zero, x is freed, i.e.
// it is returned back to [MemBufferPool].
//
// Free panics if x has already been freed.
//
// Free implements [mem.Buffer].
func (x *MemBuffer) Free() {
	switch refs := x.refs.Add(-1); {
	case refs > 0:
	case refs == 0:
		x.pool.Put(x)
	default:
		panic("free of freed buffer")
	}
}

// MemBufferPool is a [sync.Pool] for [MemBuffer] instances.
type MemBufferPool struct {
	syncPool *sync.Pool
}

// NewBufferPool constructs MemBufferPool allocating all buffers of a given
// length.
func NewBufferPool(ln int) *MemBufferPool {
	return &MemBufferPool{
		syncPool: &sync.Pool{
			New: func() any {
				return &MemBuffer{
					SliceBuffer: make([]byte, ln),
				}
			},
		},
	}
}

// Get selects MemBuffer from x and returns it.
//
// Instant [MemBuffer.Free] call returns the buffer to x. Use [MemBuffer.Ref] /
// to prevent release.
func (x *MemBufferPool) Get() *MemBuffer {
	item := x.syncPool.Get().(*MemBuffer)
	item.pool = x.syncPool
	item.refs.Store(1)
	return item
}

// BuffersSlice is a wrapper over [mem.BufferSlice] providing protobuf reading interface.
//
// Zero instance is correct: it corresponds to empty data.
type BuffersSlice struct {
	buffers  mem.BufferSlice
	firstOff int
	lastTo   int
}

// NewBuffersSlice initializes BuffersSlice with given buffers.
func NewBuffersSlice(buffers mem.BufferSlice) BuffersSlice {
	if len(buffers) == 0 {
		return BuffersSlice{}
	}

	return BuffersSlice{
		buffers: buffers,
		lastTo:  buffers[len(buffers)-1].Len(),
	}
}

// IsEmpty checks whether x is fully read.
func (x BuffersSlice) IsEmpty() bool {
	for _, b := range x.buffersSeq2 {
		if len(b) > 0 {
			return false
		}
	}
	return true
}

// Len returns number of bytes remaining in x.
func (x BuffersSlice) Len() int {
	var ln int
	for _, b := range x.buffersSeq2 {
		ln += len(b)
	}
	return ln
}

// ReadOnlyData returns read-only buffer of data remaining in x.
func (x *BuffersSlice) ReadOnlyData() []byte {
	if len(x.buffers) == 1 {
		return x.buffers[0].ReadOnlyData()[x.firstOff:x.lastTo]
	}

	buf := make([]byte, 0, x.Len())
	for _, b := range x.buffersSeq2 {
		buf = append(buf, b...)
	}
	return buf
}

// MoveNext moves x forward n bytes and returns cut BuffersSlice. If there is
// less than n bytes left, MoveNext returns false.
func (x *BuffersSlice) MoveNext(n int) (BuffersSlice, bool) {
	if len(x.buffers) == 0 {
		return BuffersSlice{}, n == 0
	}

	for i, b := range x.buffersSeq2 {
		ln := len(b)
		if ln < n {
			n -= ln
			continue
		}

		sub := BuffersSlice{
			buffers:  x.buffers[:i+1],
			firstOff: x.firstOff,
			lastTo:   n,
		}
		if len(sub.buffers) == 1 {
			sub.lastTo += x.firstOff
		}

		x.buffers = x.buffers[i:]
		x.firstOff = sub.lastTo

		return sub, true
	}

	return BuffersSlice{}, false
}

// CopyTo copies all bytes remaining in x into buf. Returns number of bytes copied.
//
// CopyTo panics if buf cannot fit all the bytes.
func (x BuffersSlice) CopyTo(buf []byte) int {
	var n int
	for _, b := range x.buffersSeq2 {
		n2 := copy(buf[n:], b)
		if n2 < len(b) {
			panic("insufficient buffer size")
		}
		n += n2
	}
	return n
}

// syscallConn is a connection based on a system socket, e.g. [net.TCPConn].
type syscallConn interface {
	net.Conn
	syscall.Conn
}

// WriteTo implements [io.WriterTo] by writing all data in x into w. If w is a
// system socket connection, all the buffers are written via [net.Buffers], i.e.
// with vectored writes if the connection supports them.
//
// If w writes a buffer partially without an error, WriteTo stops and returns
// [io.ErrShortWrite]. If w returns an invalid count, WriteTo stops and returns
// an error, [ErrInvalidWrite] by default, and the buffer is not counted. For
// system socket connections, only the total count is checked.
func (x BuffersSlice) WriteTo(w io.Writer) (int64, error) {
	if _, ok := w.(syscallConn); ok && len(x.buffers) > 1 {
		if count := x.Count(); count > 1 {
			bufs := make(net.Buffers, count)
			x.CopyBuffers(bufs)
			ln := int64(x.Len())
			// if w does not support vectored writes, net.Buffers calls Write for
			// each buffer and does not check the counts
			n, err := bufs.WriteTo(w)
			if n < 0 || n > ln {
				if err == nil {
					err = ErrInvalidWrite
				}
				return 0, err
			}
			if err == nil && n < ln {
				err = io.ErrShortWrite
			}
			return n, err
		}
	}

	var n int64
	for _, b := range x.buffersSeq2 {
		n2, err := w.Write(b)
		if n2 < 0 || n2 > len(b) {
			// same as io.Copy
			if err == nil {
				err = ErrInvalidWrite
			}
			return n, err
		}
		n += int64(n2)
		if err == nil && n2 < len(b) {
			err = io.ErrShortWrite
		}
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// Count returns total number of underlying buffers.
func (x BuffersSlice) Count() int {
	var n int
	for _, b := range x.buffersSeq2 {
		if len(b) > 0 {
			n++
		}
	}
	return n
}

// CopyBuffers makes shallow copy of all underlying buffers into bs. Returns
// number of elements copied.
//
// CopyBuffers panics if bs length is less than [BuffersSlice.Count].
func (x BuffersSlice) CopyBuffers(bs [][]byte) int {
	var n int
	for _, b := range x.buffersSeq2 {
		if len(b) > 0 {
			bs[n] = b
			n++
		}
	}
	return n
}

// bytesSeq is an [iter.Seq] over bytes remaining in x.
func (x *BuffersSlice) bytesSeq(yield func(byte) bool) {
	for i, b := range x.buffersSeq2 {
		for j := range b {
			if !yield(b[j]) {
				if j == len(b)-1 {
					x.buffers = x.buffers[i+1:]
					x.firstOff = 0
				} else if i > 0 {
					x.buffers = x.buffers[i:]
					x.firstOff = j + 1
				} else {
					x.firstOff += j + 1
				}
				return
			}
		}
	}
}

// buffersSeq2 is an [iter.Seq2] over buffers remaining in x.
func (x *BuffersSlice) buffersSeq2(yield func(int, []byte) bool) {
	if len(x.buffers) == 0 {
		return
	}

	if len(x.buffers) == 1 {
		yield(0, x.buffers[0].ReadOnlyData()[x.firstOff:x.lastTo])
		return
	}

	if !yield(0, x.buffers[0].ReadOnlyData()[x.firstOff:]) {
		return
	}

	for i := 1; i < len(x.buffers)-1; i++ {
		if !yield(i, x.buffers[i].ReadOnlyData()) {
			return
		}
	}

	yield(len(x.buffers)-1, x.buffers[len(x.buffers)-1].ReadOnlyData()[:x.lastTo])
}
