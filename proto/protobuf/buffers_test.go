package protobuf_test

import (
	"bytes"
	"errors"
	"io"
	"math"
	"net"
	"syscall"
	"testing"

	iprotobuf "github.com/nspcc-dev/neofs-sdk-go/proto/protobuf"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/mem"
	"google.golang.org/protobuf/encoding/protowire"
)

func TestBuffersSlice_Zero(t *testing.T) {
	var bs iprotobuf.BuffersSlice

	require.True(t, bs.IsEmpty())

	require.Empty(t, bs.ReadOnlyData())

	sub, ok := bs.MoveNext(0)
	require.True(t, ok)
	require.True(t, sub.IsEmpty())

	_, ok = bs.MoveNext(1)
	require.False(t, ok)

	_, _, err := bs.ParseTag()
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)

	_, err = bs.ParseLENField(0, protowire.BytesType)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)

	_, err = bs.ParseBoolField(0, protowire.VarintType)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)

	_, err = bs.ParseEnumField(0, protowire.VarintType)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)

	_, err = bs.ParseStringField(0, protowire.BytesType)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)

	_, err = bs.ParseUint32Field(0, protowire.VarintType)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)

	_, err = bs.ParseUint64Field(0, protowire.VarintType)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
}

func TestBuffersSlice_IsEmpty(t *testing.T) {
	t.Run("nil", func(t *testing.T) {
		bs := iprotobuf.NewBuffersSlice(nil)
		require.True(t, bs.IsEmpty())
	})

	t.Run("empty", func(t *testing.T) {
		bs := iprotobuf.NewBuffersSlice(mem.BufferSlice{})
		require.True(t, bs.IsEmpty())
	})

	t.Run("multiple empty", func(t *testing.T) {
		bs := iprotobuf.NewBuffersSlice(mem.BufferSlice{
			mem.SliceBuffer{},
			mem.SliceBuffer(nil),
		})
		require.True(t, bs.IsEmpty())
	})

	bs := iprotobuf.NewBuffersSlice(mem.BufferSlice{
		mem.SliceBuffer{},
		mem.SliceBuffer{1},
		mem.SliceBuffer{},
	})
	require.False(t, bs.IsEmpty())
}

func TestBuffersSlice_ReadOnlyData(t *testing.T) {
	t.Run("nil", func(t *testing.T) {
		bs := iprotobuf.NewBuffersSlice(nil)
		require.Empty(t, bs.ReadOnlyData())
	})

	t.Run("empty", func(t *testing.T) {
		bs := iprotobuf.NewBuffersSlice(mem.BufferSlice{})
		require.Empty(t, bs.ReadOnlyData())
	})

	t.Run("multiple empty", func(t *testing.T) {
		bs := iprotobuf.NewBuffersSlice(mem.BufferSlice{
			mem.SliceBuffer{},
			mem.SliceBuffer(nil),
		})
		require.Empty(t, bs.ReadOnlyData())
	})

	t.Run("single buffer", func(t *testing.T) {
		buf := mem.SliceBuffer{0, 1, 2}
		bs := iprotobuf.NewBuffersSlice(mem.BufferSlice{buf})
		got := bs.ReadOnlyData()
		require.EqualValues(t, buf, got)
		// mutate buffer to make sure it is not copied
		got[0] = 255
		require.EqualValues(t, 255, buf[0])
	})

	buf1 := mem.SliceBuffer{0, 1, 2}
	buf2 := mem.SliceBuffer{3}

	bs := iprotobuf.NewBuffersSlice(mem.BufferSlice{
		mem.SliceBuffer{},
		buf1,
		mem.SliceBuffer{},
		buf2,
		mem.SliceBuffer{},
	})

	got := bs.ReadOnlyData()
	require.Equal(t, []byte{0, 1, 2, 3}, got)
	got[0]++
	require.EqualValues(t, 0, buf1[0])
}

func TestBuffersSlice_MoveNext(t *testing.T) {
	t.Run("nil", func(t *testing.T) {
		bs := iprotobuf.NewBuffersSlice(nil)

		sub, ok := bs.MoveNext(0)
		require.True(t, ok)
		require.True(t, sub.IsEmpty())

		_, ok = bs.MoveNext(1)
		require.False(t, ok)
	})

	t.Run("empty", func(t *testing.T) {
		bs := iprotobuf.NewBuffersSlice(mem.BufferSlice{})

		sub, ok := bs.MoveNext(0)
		require.True(t, ok)
		require.True(t, sub.IsEmpty())

		_, ok = bs.MoveNext(1)
		require.False(t, ok)
	})

	t.Run("multiple empty", func(t *testing.T) {
		bs := iprotobuf.NewBuffersSlice(mem.BufferSlice{
			mem.SliceBuffer{},
			mem.SliceBuffer(nil),
		})

		sub, ok := bs.MoveNext(0)
		require.True(t, ok)
		require.True(t, sub.IsEmpty())

		_, ok = bs.MoveNext(1)
		require.False(t, ok)
	})

	t.Run("single buffer", func(t *testing.T) {
		buf := mem.SliceBuffer{0, 1, 2, 3}
		bs := iprotobuf.NewBuffersSlice(mem.BufferSlice{buf})

		sub, ok := bs.MoveNext(2)
		require.True(t, ok)
		require.Equal(t, []byte{0, 1}, sub.ReadOnlyData())
		require.Equal(t, []byte{2, 3}, bs.ReadOnlyData())

		// mutate buffer to make sure it is not copied
		sub.ReadOnlyData()[0] = 254
		require.EqualValues(t, 254, buf[0])
		bs.ReadOnlyData()[0] = 255
		require.EqualValues(t, 255, buf[2])

		sub, ok = bs.MoveNext(2)
		require.True(t, ok)
		require.Equal(t, []byte{255, 3}, sub.ReadOnlyData())

		require.True(t, bs.IsEmpty())

		_, ok = bs.MoveNext(1)
		require.False(t, ok)
	})

	t.Run("first from multiple", func(t *testing.T) {
		bs := iprotobuf.NewBuffersSlice(mem.BufferSlice{
			mem.SliceBuffer{0, 1, 2},
			mem.SliceBuffer{3, 4},
		})

		sub, ok := bs.MoveNext(1)
		require.True(t, ok)
		require.EqualValues(t, 1, sub.Len())
		require.Equal(t, []byte{0}, sub.ReadOnlyData())

		sub, ok = bs.MoveNext(2)
		require.True(t, ok)
		require.EqualValues(t, 2, sub.Len())
		require.Equal(t, []byte{1, 2}, sub.ReadOnlyData())

		require.Equal(t, []byte{3, 4}, bs.ReadOnlyData())
	})

	buf1 := mem.SliceBuffer{0, 1, 2}
	buf2 := mem.SliceBuffer{3, 4, 5}

	bs := iprotobuf.NewBuffersSlice(mem.BufferSlice{
		mem.SliceBuffer{},
		buf1,
		mem.SliceBuffer{},
		buf2,
		mem.SliceBuffer{},
	})

	sub, ok := bs.MoveNext(2)
	require.True(t, ok)
	require.Equal(t, []byte{0, 1}, sub.ReadOnlyData())
	require.Equal(t, []byte{2, 3, 4, 5}, bs.ReadOnlyData())
}

func TestBuffersSlice_ParseUint64Field(t *testing.T) {
	check := func(t *testing.T, s [][]byte) {
		buffers := make(mem.BufferSlice, len(s))
		for i := range s {
			buffers[i] = mem.SliceBuffer(s[i])
		}

		bs := iprotobuf.NewBuffersSlice(buffers)

		got, err := bs.ParseUint64Field(1, protowire.VarintType)
		require.NoError(t, err)
		require.Equal(t, uint64(math.MaxUint64), got)
	}

	t.Run("byte-by-byte", func(t *testing.T) {
		var s [][]byte
		for _, b := range maxUint64Varint {
			s = append(s,
				[]byte{},
				[]byte{b},
				[]byte{},
			)
		}

		s = append(s, []byte("anything"))

		check(t, s)
	})

	t.Run("two buffers", func(t *testing.T) {
		ln := len(maxUint64Varint)
		check(t, [][]byte{
			maxUint64Varint[:ln/2],
			append(maxUint64Varint[ln/2:], "anything"...),
		})
	})

	check(t, [][]byte{
		append(maxUint64Varint, "anything"...),
	})

	check(t, [][]byte{
		{},
		maxUint64Varint,
	})
}

func TestBuffersSlice_CopyBuffers(t *testing.T) {
	t.Run("nil", func(t *testing.T) {
		bs := iprotobuf.NewBuffersSlice(nil)
		require.Zero(t, bs.Count())
		require.Zero(t, bs.CopyBuffers(nil))
	})

	t.Run("empty", func(t *testing.T) {
		bs := iprotobuf.NewBuffersSlice(mem.BufferSlice{})
		require.Zero(t, bs.Count())
		require.Zero(t, bs.CopyBuffers(nil))
	})

	t.Run("multiple empty", func(t *testing.T) {
		bs := iprotobuf.NewBuffersSlice(mem.BufferSlice{
			mem.SliceBuffer{},
			mem.SliceBuffer(nil),
		})
		require.Zero(t, bs.Count())
		require.Zero(t, bs.CopyBuffers(nil))
	})

	t.Run("single buffer", func(t *testing.T) {
		buf := mem.SliceBuffer{0, 1, 2}
		bs := iprotobuf.NewBuffersSlice(mem.BufferSlice{buf})
		require.EqualValues(t, 1, bs.Count())

		dst := make([][]byte, 2)
		require.EqualValues(t, 1, bs.CopyBuffers(dst))
		require.True(t, bytes.Equal(dst[0], buf))
		require.Nil(t, dst[1])

		// mutate buffer to assert shallow copy
		dst[0][0] = 255
		require.EqualValues(t, 255, buf[0])
	})

	buf1 := mem.SliceBuffer{0, 1, 2}
	buf2 := mem.SliceBuffer{4, 5, 6}
	buf3 := mem.SliceBuffer{7, 8, 9}

	bs := iprotobuf.NewBuffersSlice(mem.BufferSlice{
		mem.SliceBuffer{},
		buf1,
		mem.SliceBuffer{},
		buf2,
		mem.SliceBuffer{},
		buf3,
	})
	require.EqualValues(t, 3, bs.Count())

	dst := make([][]byte, 4)
	require.EqualValues(t, 3, bs.CopyBuffers(dst))
	require.True(t, bytes.Equal(dst[0], buf1))
	require.True(t, bytes.Equal(dst[1], buf2))
	require.True(t, bytes.Equal(dst[2], buf3))
	require.Nil(t, dst[3])

	// mutate buffers to assert shallow copy
	dst[0][0] = 255
	require.EqualValues(t, 255, buf1[0])
	dst[1][0] = 255
	require.EqualValues(t, 255, buf2[0])
	dst[2][0] = 255
	require.EqualValues(t, 255, buf3[0])
}

// countingConn counts Write calls. Vectored writes bypass Write.
type countingConn struct {
	*net.TCPConn
	writes int
}

func (x *countingConn) Write(p []byte) (int, error) {
	x.writes++
	return x.TCPConn.Write(p)
}

func newTCPPipe(t *testing.T) (*countingConn, net.Conn) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()

	client, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })

	server, err := ln.Accept()
	require.NoError(t, err)
	t.Cleanup(func() { _ = server.Close() })

	return &countingConn{TCPConn: client.(*net.TCPConn)}, server
}

// badCountConn is a custom [syscall.Conn] without vectored writes support.
type badCountConn struct {
	net.Conn
	delta int
}

func (x badCountConn) SyscallConn() (syscall.RawConn, error) { panic("unimplemented") }

func (x badCountConn) Write(p []byte) (int, error) { return len(p) + x.delta, nil }

type writerFunc func([]byte) (int, error)

func (x writerFunc) Write(p []byte) (int, error) { return x(p) }

func TestBuffersSlice_WriteTo(t *testing.T) {
	newSlice := func() iprotobuf.BuffersSlice {
		bs := iprotobuf.NewBuffersSlice(mem.BufferSlice{
			mem.SliceBuffer("Hello"),
			mem.SliceBuffer(", "),
			mem.SliceBuffer("world!"),
		})
		_, ok := bs.MoveNext(1)
		require.True(t, ok)
		return bs
	}

	t.Run("plain writer", func(t *testing.T) {
		var w bytes.Buffer
		n, err := newSlice().WriteTo(&w)
		require.NoError(t, err)
		require.EqualValues(t, 12, n)
		require.Equal(t, "ello, world!", w.String())
	})

	t.Run("bad count", func(t *testing.T) {
		// "ello", ", ", "world!"
		anyErr := errors.New("any error")
		for _, tc := range []struct {
			name  string
			delta []int // added to the length of each buffer
			err   error // returned along with the last delta
			n     int64
			exp   error
		}{
			{name: "short", delta: []int{0, -1}, n: 5, exp: io.ErrShortWrite},
			{name: "short with error", delta: []int{0, -1}, err: anyErr, n: 5, exp: anyErr},
			{name: "too big", delta: []int{0, 1}, n: 4, exp: iprotobuf.ErrInvalidWrite},
			{name: "too big with error", delta: []int{0, 1}, err: anyErr, n: 4, exp: anyErr},
			{name: "negative", delta: []int{0, -3}, n: 4, exp: iprotobuf.ErrInvalidWrite},
			{name: "offsetting", delta: []int{1, -1, 0}, n: 0, exp: iprotobuf.ErrInvalidWrite},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var calls int
				n, err := newSlice().WriteTo(writerFunc(func(p []byte) (int, error) {
					var err error
					if calls == len(tc.delta)-1 {
						err = tc.err
					}
					n := len(p) + tc.delta[calls]
					calls++
					return n, err
				}))
				require.ErrorIs(t, err, tc.exp)
				require.Equal(t, tc.n, n)
			})
		}
	})

	t.Run("TCP connection", func(t *testing.T) {
		w, r := newTCPPipe(t)
		bs := newSlice()
		n, err := bs.WriteTo(w)
		require.NoError(t, err)
		require.EqualValues(t, 12, n)
		require.Zero(t, w.writes)
		require.EqualValues(t, 12, bs.Len())

		require.NoError(t, w.Close())
		got, err := io.ReadAll(r)
		require.NoError(t, err)
		require.Equal(t, "ello, world!", string(got))
	})

	t.Run("custom connection/bad count", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			delta int
			n     int64
			exp   error
		}{
			{name: "short", delta: -1, n: 9, exp: io.ErrShortWrite},
			{name: "too big", delta: 1, n: 0, exp: iprotobuf.ErrInvalidWrite},
		} {
			t.Run(tc.name, func(t *testing.T) {
				n, err := newSlice().WriteTo(badCountConn{delta: tc.delta})
				require.ErrorIs(t, err, tc.exp)
				require.Equal(t, tc.n, n)
			})
		}
	})

	t.Run("TCP connection/single non-empty buffer", func(t *testing.T) {
		w, _ := newTCPPipe(t)
		bs := iprotobuf.NewBuffersSlice(mem.BufferSlice{
			mem.SliceBuffer("Hello"),
			mem.SliceBuffer{},
		})
		n, err := bs.WriteTo(w)
		require.NoError(t, err)
		require.EqualValues(t, 5, n)
		require.NotZero(t, w.writes)
	})

	t.Run("closed TCP connection", func(t *testing.T) {
		w, _ := newTCPPipe(t)
		require.NoError(t, w.Close())
		n, err := newSlice().WriteTo(w)
		require.ErrorIs(t, err, net.ErrClosed)
		require.Zero(t, n)
	})

	t.Run("empty", func(t *testing.T) {
		var w bytes.Buffer
		n, err := iprotobuf.BuffersSlice{}.WriteTo(&w)
		require.NoError(t, err)
		require.Zero(t, n)
		require.Zero(t, w.Len())
	})
}
