package client

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	sync "sync"
	"time"

	"github.com/nspcc-dev/neofs-sdk-go/bearer"
	apistatus "github.com/nspcc-dev/neofs-sdk-go/client/status"
	neofscrypto "github.com/nspcc-dev/neofs-sdk-go/crypto"
	igrpc "github.com/nspcc-dev/neofs-sdk-go/internal/grpc"
	"github.com/nspcc-dev/neofs-sdk-go/object"
	oid "github.com/nspcc-dev/neofs-sdk-go/object/id"
	protoacl "github.com/nspcc-dev/neofs-sdk-go/proto/acl"
	protoencoding "github.com/nspcc-dev/neofs-sdk-go/proto/encoding"
	protoobject "github.com/nspcc-dev/neofs-sdk-go/proto/object"
	grpcprotobuf "github.com/nspcc-dev/neofs-sdk-go/proto/protobuf"
	"github.com/nspcc-dev/neofs-sdk-go/proto/refs"
	protosession "github.com/nspcc-dev/neofs-sdk-go/proto/session"
	"github.com/nspcc-dev/neofs-sdk-go/stat"
	"github.com/nspcc-dev/neofs-sdk-go/user"
	"google.golang.org/grpc"
	"google.golang.org/grpc/mem"
	"google.golang.org/protobuf/encoding/protowire"
)

var (
	// ErrNoSessionExplicitly is a special error to show auto-session is disabled.
	ErrNoSessionExplicitly = errors.New("session was removed explicitly")
)

// maxChunkLen restricts maximum byte length of the chunk
// transmitted in a single stream message. It depends on
// server settings and other message fields, but for now
// we simply assume that 3MB is large enough to reduce the
// number of messages, and not to exceed the limit
// (4MB by default for gRPC servers).
const maxChunkLen = 3 << 20

// used part of [protoobject.ObjectService_PutClient] simplifying test
// implementations.
type putObjectStream interface {
	// SendMsg is a part of [grpc.ClientStream] interface.
	SendMsg(any) error
	// CloseAndRecv finishes the stream and reads response from the server.
	CloseAndRecv() (*protoobject.PutResponse, error)
}

// shortStatisticCallback is a shorter version of [stat.OperationCallback] which is calling from [client.Client].
// The difference is the client already know some info about itself. Despite it the client doesn't know
// duration and error from writer/reader.
type shortStatisticCallback func(dur time.Duration, err error)

// PrmObjectPutInit groups parameters of ObjectPutInit operation.
type PrmObjectPutInit struct {
	sessionContainer
	bearerToken       *bearer.Token
	local             bool
	containerRevision *uint64
}

// AttachContainerRevision allows attaching container revision to the request.
// If server's revision differs, [apistatus.ErrContainerRevisionMismatch] error
// will be returned. If revision has been attached, but server does not support
// container revisions, an error will be returned.
func (x *PrmObjectPutInit) AttachContainerRevision(revision uint64) {
	x.containerRevision = &revision
}

// ResObjectPut groups the final result values of ObjectPutInit operation.
type ResObjectPut struct {
	obj oid.ID
}

// StoredObjectID returns identifier of the saved object.
func (x ResObjectPut) StoredObjectID() oid.ID {
	return x.obj
}

// ObjectWriter is designed to write one object to NeoFS system.
type ObjectWriter interface {
	io.WriteCloser
	io.ReaderFrom
	GetResult() ResObjectPut
}

// DefaultObjectWriter implements [ObjectWriter].
//
// Must be initialized using [Client.ObjectPutInit], any other usage is unsafe.
type DefaultObjectWriter struct {
	ctx             context.Context
	cancelCtxStream context.CancelFunc

	// non-zero for API 2.29+
	streamID    uint64
	chunkSeqNum uint64

	stream           putObjectStream
	singleMsgTimeout time.Duration
	streamClosed     bool

	signer            neofscrypto.Signer
	shouldSignRequest bool
	res               ResObjectPut
	err               error

	apiVersion *refs.Version
	netMagic   uint64
	opts       PrmObjectPutInit

	statisticCallback shortStatisticCallback
	startTime         time.Time // if statisticCallback is set only

	payloadSizeFromHeader uint64

	bufferPool *sync.Pool

	sessionV1TokenLen int
	sessionV1TokenMsg *protosession.SessionToken
	bearerTokenLen    int
	bearerTokenMsg    *protoacl.BearerToken
	sessionV2TokenLen int
	sessionV2TokenMsg *protosession.SessionTokenV2
	metaHdrLen        int
	// === group of vars defined if shouldSignRequest only === //
	signerPublicKeyBinary             []byte // corresponds to signer
	metaHeaderSignature               []byte
	originVerificationHeaderSignature []byte
	needSignOrigin                    bool
	// === //
}

// WithBearerToken attaches bearer token to be used for the operation.
// Should be called once before any writing steps.
func (x *PrmObjectPutInit) WithBearerToken(t bearer.Token) {
	x.bearerToken = &t
}

// MarkLocal tells the server to execute the operation locally.
func (x *PrmObjectPutInit) MarkLocal() {
	x.local = true
}

// sendRequest transmits signed req to the server recording the result in x.err.
func (x *DefaultObjectWriter) sendRequest(req any) error {
	x.err = dowithTimeout(x.ctx, x.singleMsgTimeout, x.cancelCtxStream, func() error {
		return x.stream.SendMsg(req)
	})
	if x.err != nil && errors.Is(x.err, io.EOF) {
		var resp *protoobject.PutResponse
		x.err = dowithTimeout(x.ctx, x.singleMsgTimeout, x.cancelCtxStream, func() error {
			var err error
			resp, err = x.stream.CloseAndRecv()
			return err
		})
		if x.err != nil {
			return x.err
		}

		x.err = apistatus.ToError(resp.GetMetaHeader().GetStatus())
		if x.err == nil {
			// server may finish the stream with OK ahead of the full payload,
			// e.g. if the object already exists. This is not a failure.
			x.err = x.setResultID(resp)
		}

		x.streamClosed = true
		x.cancelCtxStream()
	}
	return x.err
}

// setResultID reads object ID from resp and saves it to the result.
func (x *DefaultObjectWriter) setResultID(resp *protoobject.PutResponse) error {
	const fieldID = "ID"

	idV2 := resp.GetBody().GetObjectId()
	if idV2 == nil {
		return newErrMissingResponseField(fieldID)
	}
	if err := x.res.obj.FromProtoMessage(idV2); err != nil {
		return newErrInvalidResponseField(fieldID, err)
	}
	return nil
}

// writeHeader writes header of the object. Result means success.
// Failure reason can be received via [DefaultObjectWriter.Close].
func (x *DefaultObjectWriter) writeHeader(hdr object.Object) error {
	mh := hdr.ProtoMessage()
	mh.Payload = nil

	if x.opts.session != nil {
		x.sessionV1TokenMsg = x.opts.session.ProtoMessage()
		x.sessionV1TokenLen = x.sessionV1TokenMsg.MarshaledSize()
	}

	if x.opts.bearerToken != nil {
		x.bearerTokenMsg = x.opts.bearerToken.ProtoMessage()
		x.bearerTokenLen = x.bearerTokenMsg.MarshaledSize()
	}

	if x.opts.sessionV2 != nil {
		x.sessionV2TokenMsg = x.opts.sessionV2.ProtoMessage()
		x.sessionV2TokenLen = x.sessionV2TokenMsg.MarshaledSize()
	}

	if orderedStream(x.apiVersion) {
		for x.streamID == 0 {
			var b [8]byte
			_, _ = rand.Read(b[:])
			x.streamID = binary.LittleEndian.Uint64(b[:])
		}
	}

	var cnrRev uint64
	if x.opts.containerRevision != nil {
		cnrRev = *x.opts.containerRevision
	}

	initFldLen := mh.MarshaledSize() +
		protoencoding.SizeVarint(protoobject.FieldPutRequestBodyInitContainerRevision, cnrRev) +
		protoencoding.SizeVarint(protoobject.FieldPutRequestBodyInitStreamId, x.streamID)
	bodyLen := protoobject.CalculatePutInitRequestBodyLength(initFldLen)

	ttl := localFlagToTTL(x.opts.local)

	var validUntilTime uint64
	if validUntilIsSupported(x.apiVersion) {
		validUntilTime = uint64(time.Now().Unix() + int64(x.singleMsgTimeout/time.Second))
	}
	x.metaHdrLen = protosession.CalculateRequestMetaHeaderLength(x.apiVersion.Major, x.apiVersion.Minor, ttl, 0, nil, x.sessionV1TokenLen, x.bearerTokenLen, 0, x.sessionV2TokenLen, validUntilTime)

	bodyWithMetaHdrLen := protoencoding.CalculateRequestBodyWithMetaHeaderLength(bodyLen, x.metaHdrLen)

	// acquire buffer for body + meta header
	var reqMemBuf *grpcprotobuf.MemBuffer
	var buf []byte
	if bodyWithMetaHdrLen <= defaultRequestBufferLength {
		reqMemBuf = defaultRequestBufferPool.Get()
		buf = reqMemBuf.SliceBuffer
	} else {
		buf = make([]byte, bodyWithMetaHdrLen)
	}

	// encode body
	writeInitFldFn := func(buf []byte) int {
		off := protoencoding.WriteStablyMarshalledMessageFunc(mh)(buf)
		off += protoencoding.MarshalToVarint(buf[off:], protoobject.FieldPutRequestBodyInitContainerRevision, cnrRev)
		off += protoencoding.MarshalToVarint(buf[off:], protoobject.FieldPutRequestBodyInitStreamId, x.streamID)
		return off
	}
	off := protoobject.WritePutInitRequestBodyToRequest(buf, bodyLen, initFldLen, writeInitFldFn)

	// memorize body for signing
	signedBody := buf[off-bodyLen : off]

	// encode meta header
	writeSessionV1TokenFn := protoencoding.WriteStablyMarshalledMessageFunc(x.sessionV1TokenMsg)
	writeBearerTokenFn := protoencoding.WriteStablyMarshalledMessageFunc(x.bearerTokenMsg)
	writeSessionV2TokenFn := protoencoding.WriteStablyMarshalledMessageFunc(x.sessionV2TokenMsg)

	off += protosession.WriteRequestMetaHeaderToRequest(buf[off:], x.apiVersion.Major, x.apiVersion.Minor, ttl, 0, nil, nil, x.sessionV1TokenLen, writeSessionV1TokenFn, x.bearerTokenLen, writeBearerTokenFn, 0, x.sessionV2TokenLen, writeSessionV2TokenFn, uint64(validUntilTime))

	var reqBuffers mem.BufferSlice
	if x.shouldSignRequest {
		// append verification header
		x.needSignOrigin = needsOriginSig(x.apiVersion)
		x.signerPublicKeyBinary = neofscrypto.PublicKeyBytes(x.signer.Public())

		if multipleReqSignatures(x.apiVersion) {
			var err error
			var bodySig []byte
			bodySig, x.metaHeaderSignature, x.originVerificationHeaderSignature, err = signRequestParts(x.signer, signedBody, buf[off-x.metaHdrLen:off], x.needSignOrigin)
			if err != nil {
				if reqMemBuf != nil {
					reqMemBuf.Free()
				}
				x.err = err
				return err
			}

			reqBuffers = appendVerificationHeaderSignatures2(reqMemBuf, buf, bodyWithMetaHdrLen, x.signerPublicKeyBinary, x.signer.Scheme(), bodySig, x.metaHeaderSignature, x.originVerificationHeaderSignature)
		} else {
			sigRaw, err := signRequest(x.signer, x.apiVersion, x.netMagic, protoobject.ObjectService_Put_FullMethodName, buf[:off])
			if err != nil {
				if reqMemBuf != nil {
					reqMemBuf.Free()
				}
				x.err = err
				return x.err
			}

			reqBuffers = appendVerificationHeaderSignature(nil, reqMemBuf, buf, bodyWithMetaHdrLen, x.signerPublicKeyBinary, sigRaw, x.signer.Scheme())
		}
	} else {
		if reqMemBuf != nil {
			reqMemBuf.SetBounds(0, off)
			reqBuffers = mem.BufferSlice{reqMemBuf}
		} else {
			reqBuffers = mem.BufferSlice{mem.SliceBuffer(buf[:off])}
		}
	}

	x.err = dowithTimeout(x.ctx, x.singleMsgTimeout, x.cancelCtxStream, func() error {
		return x.stream.SendMsg(reqBuffers)
	})
	return x.err
}

// WritePayloadChunk writes chunk of the object payload. Result means success.
// Failure reason can be received via [DefaultObjectWriter.Close].
func (x *DefaultObjectWriter) Write(chunk []byte) (n int, err error) {
	if x.streamClosed {
		// server has already finished the stream, nothing to send
		return len(chunk), x.err
	}
	if x.err != nil {
		// stream is already broken, keep the original reason
		return 0, x.err
	}

	var (
		writtenBytes int
		dataChunk    protoobject.PutRequest_Body_ChunkData // API 2.29+
	)

	for ln := len(chunk); ln > 0; ln = len(chunk) {
		if ln > maxChunkLen {
			ln = maxChunkLen
		}

		// we deal with size limit overflow above, but there is another case:
		// what if method is called with "small" chunk many times? We write
		// a message to the stream on each call. Alternatively, we could use buffering.
		// In most cases, the chunk length does not vary between calls. Given this
		// assumption, as well as the length of the payload from the header, it is
		// possible to buffer the data of intermediate chunks, and send a message when
		// the allocated buffer is filled, or when the last chunk is received.
		// It is mentally assumed that allocating and filling the buffer is better than
		// synchronous sending, but this needs to be tested.
		var (
			bodyLen            int
			bodyWithMetaHdrLen int
		)
		if x.streamID == 0 {
			bodyLen = protoobject.CalculatePutChunkRequestBodyLength(chunk[:ln])
			bodyWithMetaHdrLen = protoencoding.CalculateRequestBodyWithMetaHeaderLength(bodyLen, x.metaHdrLen)
		} else {
			dataChunk.StreamId = x.streamID
			dataChunk.Payload = chunk[:ln]
			dataChunk.SequenceNumber = x.chunkSeqNum

			x.chunkSeqNum++

			bodyLen = protoobject.CalculatePutPayloadChunkRequestBodyLength(dataChunk.MarshaledSize())
			bodyWithMetaHdrLen = protoencoding.CalculateRequestBodyWithMetaHeaderLength(bodyLen, 0)
		}

		// acquire buffer for body + meta header
		bufItem := x.bufferPool.Get().(*[]byte)
		var reqMemBuf *igrpc.MemBuffer
		var buf []byte
		if len(*bufItem) >= bodyWithMetaHdrLen {
			// TODO: this is an extra alloc which can be avoided with pool of fix-size buffers. TBD within https://github.com/nspcc-dev/neofs-sdk-go/issues/666
			reqMemBuf = igrpc.NewMemBuffer(bufItem, x.bufferPool)
			buf = *bufItem
		} else {
			x.bufferPool.Put(bufItem)
			buf = make([]byte, bodyWithMetaHdrLen)
		}

		var (
			off    int
			bodyTo int
		)
		// encode body
		if x.streamID == 0 {
			off = protoobject.WritePutChunkRequestBodyToRequest(buf, chunk[:ln])
			bodyTo = off

			// encode meta header
			ttl := localFlagToTTL(x.opts.local)
			writeSessionV1TokenFn := protoencoding.WriteStablyMarshalledMessageFunc(x.sessionV1TokenMsg)
			writeBearerTokenFn := protoencoding.WriteStablyMarshalledMessageFunc(x.bearerTokenMsg)
			writeSessionV2TokenFn := protoencoding.WriteStablyMarshalledMessageFunc(x.sessionV2TokenMsg)

			var validUntilTime uint64
			if validUntilIsSupported(x.apiVersion) {
				validUntilTime = uint64(time.Now().Unix() + int64(x.singleMsgTimeout/time.Second))
			}
			off += protosession.WriteRequestMetaHeaderToRequest(buf[off:], x.apiVersion.Major, x.apiVersion.Minor, ttl, 0, nil, nil, x.sessionV1TokenLen, writeSessionV1TokenFn, x.bearerTokenLen, writeBearerTokenFn, 0, x.sessionV2TokenLen, writeSessionV2TokenFn, validUntilTime)
		} else {
			off = protoobject.WritePutPayloadChunkRequestBodyToRequest(buf, bodyLen, dataChunk.MarshaledSize(), protoencoding.WriteStablyMarshalledMessageFunc(&dataChunk))
			bodyTo = off
		}

		var reqBuffers mem.BufferSlice
		if x.shouldSignRequest {
			if multipleReqSignatures(x.apiVersion) {
				// append verification header
				bodySig, err := x.signer.Sign(buf[bodyTo-bodyLen : bodyTo])
				if err != nil {
					if reqMemBuf != nil {
						reqMemBuf.Free()
					}
					x.err = fmt.Errorf("sign body: %w", err)
					return writtenBytes, x.err
				}

				reqBuffers = appendVerificationHeaderSignatures(reqMemBuf, buf, off, x.signerPublicKeyBinary, x.signer.Scheme(), bodySig, x.metaHeaderSignature, x.originVerificationHeaderSignature)
			} else {
				var sigRaw []byte
				sigRaw, err = signRequest(x.signer, x.apiVersion, x.netMagic, protoobject.ObjectService_Put_FullMethodName, buf[:off])
				if err != nil {
					if reqMemBuf != nil {
						reqMemBuf.Free()
					}
					x.err = err
					return writtenBytes, x.err
				}

				reqBuffers = appendVerificationHeaderSignature(reqMemBuf, nil, buf, bodyWithMetaHdrLen, x.signerPublicKeyBinary, sigRaw, x.signer.Scheme())
			}
		} else {
			reqSliceBuf := mem.SliceBuffer(buf[:off])
			if reqMemBuf != nil {
				reqMemBuf.SliceBuffer = reqSliceBuf
				reqBuffers = mem.BufferSlice{reqMemBuf}
			} else {
				reqBuffers = mem.BufferSlice{reqSliceBuf}
			}
		}

		if err = x.sendRequest(reqBuffers); err != nil {
			return writtenBytes, err
		}
		if x.streamClosed {
			// server gracefully finished the stream ahead of the full payload
			return writtenBytes + len(chunk), nil
		}

		writtenBytes += len(chunk[:ln])
		chunk = chunk[ln:]
	}

	return writtenBytes, nil
}

// ReadFrom reads r until EOF and writes object payload. Returns the number of
// bytes read from r regardless of whether they have been sent. If r fails, its
// error is returned, and the data read along with the failure is not sent.
// Failure reason can be received via [DefaultObjectWriter.Close].
// ReadFrom implements [io.ReaderFrom].
func (x *DefaultObjectWriter) ReadFrom(r io.Reader) (int64, error) {
	var maxReadChunkLen = maxChunkLen
	// For the case where the object size is less than maxChunkLen, according to the object header.
	if x.payloadSizeFromHeader > 0 && x.payloadSizeFromHeader < uint64(maxReadChunkLen) {
		maxReadChunkLen = int(x.payloadSizeFromHeader)
	}

	maxChunkVarlen := protowire.SizeVarint(uint64(maxReadChunkLen))
	maxBodyFldsLen := 1 + maxChunkVarlen + maxReadChunkLen // 1 for payload tag
	if x.streamID != 0 {
		maxBodyFldsLen += 1 + binary.MaxVarintLen64 + // sequence number
			protoencoding.SizeVarint(protoobject.FieldPutRequestBodyChunkDataStreamId, x.streamID)
		maxBodyFldsLen += 1 + protowire.SizeVarint(uint64(maxBodyFldsLen)) // ChunkData tag and length
	}
	chunkOff := 1 + protowire.SizeVarint(uint64(maxBodyFldsLen)) + maxBodyFldsLen - maxReadChunkLen // 1 for body tag

	maxBodyWithMetaHdrLen := chunkOff + maxReadChunkLen
	if x.streamID == 0 {
		maxBodyWithMetaHdrLen += protoencoding.CalculateRequestMetaHeaderFieldLength(x.metaHdrLen)
	}

	var readBytes int64

	if x.streamClosed {
		return x.discard(r, readBytes)
	}
	if x.err != nil {
		// stream is already broken, keep the original reason
		return 0, x.err
	}

	for {
		// acquire buffer for body + meta header
		bufItem := x.bufferPool.Get().(*[]byte)
		var reqMemBuf *igrpc.MemBuffer
		var buf []byte
		if len(*bufItem) >= maxBodyWithMetaHdrLen {
			// TODO: this is an extra alloc which can be avoided with pool of fix-size buffers. TBD within https://github.com/nspcc-dev/neofs-sdk-go/issues/666
			reqMemBuf = igrpc.NewMemBuffer(bufItem, x.bufferPool)
			buf = *bufItem
		} else {
			x.bufferPool.Put(bufItem)
			buf = make([]byte, maxBodyWithMetaHdrLen)
		}

		actualRead, err := readFull(r, buf[chunkOff:][:maxReadChunkLen])
		// according to io.ReaderFrom, the read data is counted regardless of what
		// happens to it next
		readBytes += int64(actualRead)
		if err != nil && !errors.Is(err, io.EOF) {
			// the payload cannot be completed, so there is no point in sending the
			// data read along with the failure
			if reqMemBuf != nil {
				reqMemBuf.Free()
			}
			return readBytes, err
		}
		if actualRead > 0 {
			chunkFldOff := chunkOff - protowire.SizeVarint(uint64(actualRead)) - 1
			if x.streamID == 0 {
				protoencoding.WriteTagAndLength(buf[chunkFldOff:], protoobject.FieldPutRequestBodyChunk, actualRead)
			} else {
				protoencoding.WriteTagAndLength(buf[chunkFldOff:], protoobject.FieldPutRequestBodyChunkDataPayload, actualRead)
				chunkFldOff -= protoencoding.SizeVarint(protoobject.FieldPutRequestBodyChunkDataStreamId, x.streamID)
				protoencoding.MarshalToVarint(buf[chunkFldOff:], protoobject.FieldPutRequestBodyChunkDataStreamId, x.streamID)
				chunkFldOff -= protoencoding.SizeVarint(protoobject.FieldPutRequestBodyChunkDataSequenceNumber, x.chunkSeqNum)
				protoencoding.MarshalToVarint(buf[chunkFldOff:], protoobject.FieldPutRequestBodyChunkDataSequenceNumber, x.chunkSeqNum)
				x.chunkSeqNum++

				dataLen := chunkOff + actualRead - chunkFldOff
				chunkFldOff -= 1 + protowire.SizeVarint(uint64(dataLen))
				protoencoding.WriteTagAndLength(buf[chunkFldOff:], protoobject.FieldPutRequestBodyPayloadChunk, dataLen)
			}

			bodyLen := chunkOff + actualRead - chunkFldOff
			bodyVarlen := protowire.SizeVarint(uint64(bodyLen))
			bodyOff := chunkFldOff + -bodyVarlen - 1

			protoencoding.WriteRequestBodyTagAndLength(buf[bodyOff:], bodyLen)

			off := chunkOff + actualRead

			if x.streamID == 0 {
				// encode meta header
				ttl := localFlagToTTL(x.opts.local)
				writeSessionV1TokenFn := protoencoding.WriteStablyMarshalledMessageFunc(x.sessionV1TokenMsg)
				writeBearerTokenFn := protoencoding.WriteStablyMarshalledMessageFunc(x.bearerTokenMsg)
				writeSessionV2TokenFn := protoencoding.WriteStablyMarshalledMessageFunc(x.sessionV2TokenMsg)

				var validUntilTime uint64
				if validUntilIsSupported(x.apiVersion) {
					validUntilTime = uint64(time.Now().Unix() + int64(x.singleMsgTimeout/time.Second))
				}
				off += protosession.WriteRequestMetaHeaderToRequest(buf[off:], x.apiVersion.Major, x.apiVersion.Minor, ttl, 0, nil, nil, x.sessionV1TokenLen, writeSessionV1TokenFn, x.bearerTokenLen, writeBearerTokenFn, 0, x.sessionV2TokenLen, writeSessionV2TokenFn, validUntilTime)
			}

			var reqBuffers mem.BufferSlice
			if x.shouldSignRequest {
				if multipleReqSignatures(x.apiVersion) {
					// append verification header
					bodySig, err := x.signer.Sign(buf[chunkFldOff : chunkOff+actualRead])
					if err != nil {
						if reqMemBuf != nil {
							reqMemBuf.Free()
						}
						return readBytes, fmt.Errorf("sign body: %w", err)
					}

					reqBuffers = appendVerificationHeaderSignatures(reqMemBuf, buf[bodyOff:], off-bodyOff, x.signerPublicKeyBinary, x.signer.Scheme(), bodySig, x.metaHeaderSignature, x.originVerificationHeaderSignature)
				} else {
					// err keeps the read result (io.EOF) which is checked below, do not
					// overwrite it
					sigRaw, signErr := signRequest(x.signer, x.apiVersion, x.netMagic, protoobject.ObjectService_Put_FullMethodName, buf[bodyOff:off])
					if signErr != nil {
						if reqMemBuf != nil {
							reqMemBuf.Free()
						}
						x.err = signErr
						return readBytes, x.err
					}

					reqBuffers = appendVerificationHeaderSignature(reqMemBuf, nil, buf[bodyOff:], off-bodyOff, x.signerPublicKeyBinary, sigRaw, x.signer.Scheme())
				}
			} else {
				reqSliceBuf := mem.SliceBuffer(buf[bodyOff:off])
				if reqMemBuf != nil {
					reqMemBuf.SliceBuffer = reqSliceBuf
					reqBuffers = mem.BufferSlice{reqMemBuf}
				} else {
					reqBuffers = mem.BufferSlice{reqSliceBuf}
				}
			}

			if writeErr := x.sendRequest(reqBuffers); writeErr != nil {
				return readBytes, writeErr
			}

			if x.streamClosed {
				return x.discard(r, readBytes)
			}
		} else if reqMemBuf != nil {
			reqMemBuf.Free()
		}

		if err != nil { // io.EOF, others are handled above
			return readBytes, nil
		}
	}
}

// discard drops the rest of r after the server has finished the stream.
func (x *DefaultObjectWriter) discard(r io.Reader, written int64) (int64, error) {
	n, err := io.Copy(io.Discard, r)
	if err != nil {
		return written + n, err
	}
	return written + n, x.err
}

// readFull reads from r until b is full or r fails.
func readFull(r io.Reader, b []byte) (int, error) {
	var n int

	for n < len(b) {
		read, err := r.Read(b[n:])
		n += read

		if err != nil {
			return n, err
		}
	}

	return n, nil
}

// Close ends writing the object and returns the result of the operation
// along with the final results. Must be called after using the [DefaultObjectWriter].
//
// Exactly one return value is non-nil. By default, server status is returned in res structure.
// Any client's internal or transport errors are returned as Go built-in error.
// If Client is tuned to resolve NeoFS API statuses, then NeoFS failures
// codes are returned as error.
//
// Return errors:
//   - global (see [Client] docs)
//   - [apistatus.ErrContainerNotFound]
//   - [apistatus.ErrIncomplete]
//   - [apistatus.ErrObjectAccessDenied]
//   - [apistatus.ErrObjectLocked]
//   - [apistatus.ErrLockNonRegularObject]
//   - [apistatus.ErrQuotaExceeded]
//   - [apistatus.ErrSessionTokenNotFound]
//   - [apistatus.ErrSessionTokenExpired]
//   - [apistatus.ErrContainerRevisionMismatch]
func (x *DefaultObjectWriter) Close() error {
	if x.statisticCallback != nil {
		defer func() {
			x.statisticCallback(time.Since(x.startTime), x.err)
		}()
	}

	if x.streamClosed {
		return x.err
	}

	defer x.cancelCtxStream()

	// Ignore io.EOF error, because it is expected error for client-side
	// stream termination by the server. E.g. when stream contains invalid
	// message. Server returns an error in response message (in status).
	if x.err != nil && !errors.Is(x.err, io.EOF) {
		return x.err
	}

	var resp *protoobject.PutResponse
	if x.err = dowithTimeout(x.ctx, x.singleMsgTimeout, x.cancelCtxStream, func() error {
		var err error
		resp, err = x.stream.CloseAndRecv()
		return err
	}); x.err != nil {
		return x.err
	}

	var statusError error
	if x.err = apistatus.ToError(resp.GetMetaHeader().GetStatus()); x.err != nil {
		if !errors.Is(x.err, apistatus.ErrIncomplete) {
			return x.err
		}
		statusError = x.err
	}

	if resp.GetBody() == nil {
		x.err = newErrMissingResponseField("body")
		return x.err
	}

	const fieldID = "ID"

	idV2 := resp.GetBody().GetObjectId()
	if idV2 == nil {
		x.err = newErrMissingResponseField(fieldID)
		return x.err
	}

	x.err = x.res.obj.FromProtoMessage(idV2)
	if x.err != nil {
		x.err = newErrInvalidResponseField(fieldID, x.err)
	}
	if x.err == nil {
		x.err = statusError
	}

	return x.err
}

// GetResult returns the put operation result.
func (x *DefaultObjectWriter) GetResult() ResObjectPut {
	return x.res
}

// ObjectPutInit initiates writing an object through a remote server using NeoFS API protocol.
// Header length is limited to [object.MaxHeaderLen].
//
// The call only opens the transmission channel, explicit recording is done using the [ObjectWriter].
// Exactly one return value is non-nil. Resulting writer must be finally closed.
//
// Context is required and must not be nil. It will be used for network communication for the whole object transmission,
// including put init (this method) and subsequent object payload writes via ObjectWriter.
//
// Signer is required and must not be nil. The operation is executed on behalf of
// the account corresponding to the specified Signer, which is taken into account, in particular, for access control.
//
// Call supports container revision state check, see [PrmObjectPutInit.AttachContainerRevision].
//
// Returns errors:
//   - [ErrMissingSigner]
func (c *Client) ObjectPutInit(ctx context.Context, hdr object.Object, signer user.Signer, prm PrmObjectPutInit) (ObjectWriter, error) {
	var err error
	if c.prm.statisticCallback != nil {
		startTime := time.Now()
		defer func() {
			c.sendStatistic(stat.MethodObjectPut, time.Since(startTime), err)
		}()
	}
	var w DefaultObjectWriter
	if c.prm.statisticCallback != nil {
		w.startTime = time.Now()
		w.statisticCallback = func(dur time.Duration, err error) {
			c.sendStatistic(stat.MethodObjectPutStream, dur, err)
		}
	}

	if prm.containerRevision != nil && !containerRevisionsSupported(c.apiVersion) {
		err = unsupportedCnrRevErr(c.apiVersion)
		return nil, err
	}
	if signer == nil {
		err = ErrMissingSigner
		return nil, err
	}
	if prm.session != nil && prm.sessionV2 != nil {
		err = errSessionTokenBothVersionsSet
		return nil, err
	}

	ctx, cancel := context.WithCancel(ctx)
	stream, err := openStream(ctx, c.conn, clientStreamDesc, protoobject.ObjectService_Put_FullMethodName)
	if err != nil {
		cancel()
		err = fmt.Errorf("open stream: %w", err)
		return nil, err
	}

	w.bufferPool = c.buffers
	w.apiVersion = c.apiVersion
	w.netMagic = c.netMagic
	w.signer = signer
	w.shouldSignRequest = !prm.local || !c.skipSignatureForLocalRequests
	w.ctx = ctx
	w.cancelCtxStream = cancel
	w.stream = &grpc.GenericClientStream[protoobject.PutRequest, protoobject.PutResponse]{ClientStream: stream}
	w.singleMsgTimeout = c.streamTimeout
	w.opts = prm
	w.payloadSizeFromHeader = hdr.PayloadSize()
	if err = w.writeHeader(hdr); err != nil {
		// io.EOF only means that the stream is finished, Close returns the reason
		if closeErr := w.Close(); closeErr != nil {
			err = closeErr
		}
		err = fmt.Errorf("header write: %w", err)
		return nil, err
	}

	return &w, nil
}
