package slicer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"

	"github.com/nspcc-dev/neofs-sdk-go/checksum"
	"github.com/nspcc-dev/neofs-sdk-go/client"
	cid "github.com/nspcc-dev/neofs-sdk-go/container/id"
	neofscrypto "github.com/nspcc-dev/neofs-sdk-go/crypto"
	"github.com/nspcc-dev/neofs-sdk-go/netmap"
	"github.com/nspcc-dev/neofs-sdk-go/object"
	oid "github.com/nspcc-dev/neofs-sdk-go/object/id"
	"github.com/nspcc-dev/neofs-sdk-go/session"
	sessionv2 "github.com/nspcc-dev/neofs-sdk-go/session/v2"
	"github.com/nspcc-dev/neofs-sdk-go/user"
	"github.com/nspcc-dev/neofs-sdk-go/version"
)

var (
	// ErrIncompleteHeader indicates some fields are missing in header.
	ErrIncompleteHeader = errors.New("incomplete header")
)

// ObjectWriter represents a virtual object recorder.
type ObjectWriter interface {
	// ObjectPutInit initializes and returns a stream of writable data associated
	// with the object according to its header. Provided header includes at least
	// container, owner and object ID fields. Header length is limited to
	// [object.MaxHeaderLen].
	//
	// Signer is required and must not be nil. The operation is executed on behalf of
	// the account corresponding to the specified Signer, which is taken into account, in particular, for access control.
	ObjectPutInit(ctx context.Context, hdr object.Object, signer user.Signer, prm client.PrmObjectPutInit) (client.ObjectWriter, error)
}

// NetworkedClient represents a virtual object recorder with possibility to get actual [netmap.NetworkInfo] data.
type NetworkedClient interface {
	ObjectWriter

	NetworkInfo(ctx context.Context, prm client.PrmNetworkInfo) (netmap.NetworkInfo, error)
}

type ModifyObjectFunc = func(header *object.Object, chunks [][]byte) error

// Slicer converts input raw data streams into NeoFS objects. Working Slicer
// must be constructed via New.
type Slicer struct {
	signer user.Signer

	w ObjectWriter

	opts Options

	hdr object.Object
}

// New constructs [Slicer] which writes sliced ready-to-go objects owned by
// particular user into the specified container using provided [ObjectWriter].
// All objects are signed using provided [neofscrypto.Signer].
//
// If [ObjectWriter] returns data streams which provide [io.Closer], they are closed
// in [Slicer.Put] after the payload of any object has been written. In this
// case, [Slicer.Put] fails immediately on Close error.
//
// [NetworkedClient] parameter allows to extract all required network-depended information for default Slicer behavior
// tuning.
//
// If payload size limit is specified via [Options.SetObjectPayloadLimit],
// outgoing objects has payload not bigger than the limit. NeoFS stores the
// corresponding value in the network configuration. Ignore this option if you
// don't (want to) have access to it. By default, single object is limited by
// 1MB. Slicer uses this value to enforce the maximum object payload size limit
// described in the NeoFS Specification. If the total amount of data exceeds the
// specified limit, Slicer applies the slicing algorithm described within the
// same specification. The outcome will be a group of "small" objects containing
// a chunk of data, as well as an auxiliary linking object. All derived objects
// are written to the parameterized ObjectWriter. If the amount of data is
// within the limit, one object is produced. Note that Slicer can write multiple
// objects, but returns the root object ID only.
//
// Parameter sessionToken may be nil, if no session is used.
func New(ctx context.Context, nw NetworkedClient, signer user.Signer, cnr cid.ID, owner user.ID, sessionToken *sessionv2.Token) (*Slicer, error) {
	ni, err := nw.NetworkInfo(ctx, client.PrmNetworkInfo{})
	if err != nil {
		return nil, fmt.Errorf("network info: %w", err)
	}

	var opts Options
	opts.SetObjectPayloadLimit(ni.MaxObjectSize())
	opts.SetCurrentNeoFSEpoch(ni.CurrentEpoch())
	opts.sessionTokenV2 = sessionToken

	var hdr object.Object
	hdr.SetContainerID(cnr)
	hdr.SetType(object.TypeRegular)
	hdr.SetOwner(owner)
	hdr.SetCreationEpoch(ni.CurrentEpoch())
	if sessionToken != nil {
		hdr.SetSessionTokenV2(sessionToken)
	}
	return &Slicer{
		opts:   opts,
		w:      nw,
		signer: signer,
		hdr:    hdr,
	}, nil
}

// NewWithV1Token works like [New], but accepts v1 session token for backward compatibility.
//
// Parameter sessionToken may be nil, if no session is used.
func NewWithV1Token(ctx context.Context, nw NetworkedClient, signer user.Signer, cnr cid.ID, owner user.ID, sessionToken *session.Object) (*Slicer, error) {
	ni, err := nw.NetworkInfo(ctx, client.PrmNetworkInfo{})
	if err != nil {
		return nil, fmt.Errorf("network info: %w", err)
	}

	var opts Options
	opts.SetObjectPayloadLimit(ni.MaxObjectSize())
	opts.SetCurrentNeoFSEpoch(ni.CurrentEpoch())
	opts.sessionToken = sessionToken

	var hdr object.Object
	hdr.SetContainerID(cnr)
	hdr.SetType(object.TypeRegular)
	hdr.SetOwner(owner)
	hdr.SetCreationEpoch(ni.CurrentEpoch())
	if sessionToken != nil {
		hdr.SetSessionToken(sessionToken)
	}
	return &Slicer{
		opts:   opts,
		w:      nw,
		signer: signer,
		hdr:    hdr,
	}, nil
}

// Put creates new NeoFS object from the input data stream, associates the
// object with the configured container and writes the object via underlying
// [ObjectWriter]. After a successful write, Put returns an [oid.ID] which is a
// unique reference to the object in the container. Put sets all required
// calculated fields like payload length, checksum, etc.
//
// Put allows you to specify [object.Attribute] parameters to be written to the
// resulting object's metadata. Keys SHOULD NOT start with system-reserved
// '__NEOFS__' prefix.
//
// If data implements [io.Seeker] and the payload size is not set explicitly,
// the size is derived from the data's remaining length.
//
// See [New] for details.
func (x *Slicer) Put(ctx context.Context, data io.Reader, attrs []object.Attribute) (oid.ID, error) {
	x.hdr.SetAttributes(attrs...)
	return slice(ctx, x.w, x.hdr, data, x.signer, x.opts)
}

// InitPut works similar to [Slicer.Put] but provides [PayloadWriter] allowing
// the caller to write data himself.
func (x *Slicer) InitPut(ctx context.Context, attrs []object.Attribute) (*PayloadWriter, error) {
	x.hdr.SetAttributes(attrs...)
	return initPayloadStream(ctx, x.w, x.hdr, x.signer, x.opts)
}

// Put works similar to [Slicer.Put], but allows flexible configuration of object header.
// The method accepts [Options] for adjusting max object size, epoch, session token, etc.
func Put(ctx context.Context, ow ObjectWriter, header object.Object, signer user.Signer, data io.Reader, opts Options) (oid.ID, error) {
	return slice(ctx, ow, header, data, signer, opts)
}

// InitPut works similar to [Put], but provides [PayloadWriter] allowing
// the caller to write data himself.
func InitPut(ctx context.Context, ow ObjectWriter, header object.Object, signer user.Signer, opts Options) (*PayloadWriter, error) {
	return initPayloadStream(ctx, ow, header, signer, opts)
}

const defaultPayloadSizeLimit = 1 << 20

// childPayloadSizeLimit returns configured size limit of the child object's
// payload which defaults to 1MB.
func childPayloadSizeLimit(lim uint64) uint64 {
	if lim > 0 {
		return lim
	}
	return defaultPayloadSizeLimit
}

func slice(ctx context.Context, ow ObjectWriter, header object.Object, data io.Reader, signer user.Signer, opts Options) (oid.ID, error) {
	if !opts.payloadSizeFixed {
		if sz, ok := remainingSize(data); ok {
			opts.payloadSizeFixed = true
			opts.payloadSize = sz
		}
	}

	writer, err := initPayloadStream(ctx, ow, header, signer, opts)
	if err != nil {
		return oid.ID{}, fmt.Errorf("init writter: %w", err)
	}

	if _, err = writer.ReadFrom(data); err != nil {
		return oid.ID{}, err
	}

	if writer.payloadSizeFixed && writer.rootMeta.length < writer.payloadSize {
		return oid.ID{}, io.ErrUnexpectedEOF
	}

	if err = writer.Close(); err != nil {
		return oid.ID{}, fmt.Errorf("writer close: %w", err)
	}

	return writer.ID(), nil
}

// remainingSize returns the number of bytes left to read from data if it
// implements [io.Seeker]. The read position is left unchanged.
func remainingSize(data io.Reader) (uint64, bool) {
	s, ok := data.(io.Seeker)
	if !ok {
		return 0, false
	}
	cur, err := s.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, false
	}
	end, err := s.Seek(0, io.SeekEnd)
	if err != nil {
		return 0, false
	}
	if _, err = s.Seek(cur, io.SeekStart); err != nil {
		return 0, false
	}
	if end < cur {
		return 0, false
	}
	return uint64(end - cur), true
}

// checkHeaderData checks required header fields.
func checkHeaderData(header object.Object) error {
	containerID := header.GetContainerID()
	if containerID.IsZero() {
		return fmt.Errorf("container-id: %w", ErrIncompleteHeader)
	}

	owner := header.Owner()
	if owner.IsZero() {
		return fmt.Errorf("owner: %w", ErrIncompleteHeader)
	}

	return nil
}

func initHeader(header *object.Object, opts commonOptions) error {
	err := checkHeaderData(*header)
	if err != nil {
		return err
	}

	if opts.sessionToken != nil && opts.sessionTokenV2 != nil {
		return errors.New("both session token versions are set")
	}
	if opts.sessionToken != nil {
		header.SetSessionToken(opts.sessionToken)
		header.SetOwner(opts.sessionToken.Issuer())
	} else if opts.sessionTokenV2 != nil {
		header.SetSessionTokenV2(opts.sessionTokenV2)
		header.SetOwner(opts.sessionTokenV2.OriginalIssuer())
	}

	header.SetCreationEpoch(opts.currentNeoFSEpoch)
	currentVersion := version.Current()
	header.SetVersion(&currentVersion)

	return nil
}

func initPayloadStream(ctx context.Context, ow ObjectWriter, header object.Object, signer user.Signer, opts Options) (*PayloadWriter, error) {
	err := initHeader(&header, opts.commonOptions)
	if err != nil {
		return nil, err
	}

	var prm client.PrmObjectPutInit

	if opts.sessionToken != nil {
		prm.WithinSession(*opts.sessionToken)
	} else if opts.sessionTokenV2 != nil {
		prm.WithinSessionV2(*opts.sessionTokenV2)
	} else if opts.bearerToken != nil {
		prm.WithBearerToken(*opts.bearerToken)
	}

	header.SetCreationEpoch(opts.currentNeoFSEpoch)
	currentVersion := version.Current()
	header.SetVersion(&currentVersion)

	stubObject := newChildObjectHeader(header)

	res := &PayloadWriter{
		ctx:                ctx,
		headerObject:       header,
		stream:             ow,
		signer:             signer,
		rootMeta:           newDynamicObjectMetadata(),
		childMeta:          newDynamicObjectMetadata(),
		payloadSizeLimit:   childPayloadSizeLimit(opts.objectPayloadLimit),
		payloadSizeFixed:   opts.payloadSizeFixed,
		payloadSize:        opts.payloadSize,
		prmObjectPutInit:   prm,
		stubObject:         &stubObject,
		splitChainModifier: opts.splitChainModifier,
	}

	if res.payloadSizeFixed && res.payloadSize < res.payloadSizeLimit {
		res.payloadSizeLimit = res.payloadSize
	}

	res.payloadBuffer = opts.payloadBuffer
	res.rootMeta.reset()

	return res, nil
}

// PayloadWriter is a single-object payload stream provided by Slicer.
type PayloadWriter struct {
	ctx    context.Context
	stream ObjectWriter

	rootID       oid.ID
	headerObject object.Object

	signer user.Signer

	payloadBuffer      []byte
	extraPayloadBuffer []byte

	rootMeta  dynamicObjectMetadata
	childMeta dynamicObjectMetadata

	// max payload size of produced objects in bytes
	payloadSizeLimit uint64
	payloadSizeFixed bool
	payloadSize      uint64

	withSplit   bool
	firstObject *oid.ID

	writtenChildren  []object.MeasuredObject
	prmObjectPutInit client.PrmObjectPutInit
	stubObject       *object.Object

	splitChainModifier func(*object.Object, io.Reader) error
}

var errPayloadSizeExceeded = errors.New("payload size exceeded")

// Write writes next chunk of the object data. Concatenation of all chunks forms
// the payload of the final object. When the data is over, the PayloadWriter
// should be closed.
func (x *PayloadWriter) Write(chunk []byte) (int, error) {
	if len(chunk) == 0 {
		// not explicitly prohibited in the io.Writer documentation
		return 0, nil
	}

	if x.payloadSizeFixed && x.rootMeta.length+uint64(len(chunk)) > x.payloadSize {
		return 0, errPayloadSizeExceeded
	}

	buffered := x.rootMeta.length
	if x.withSplit {
		buffered = x.childMeta.length
	}

	if buffered+uint64(len(chunk)) <= x.payloadSizeLimit {
		// buffer data to produce as few objects as possible for better storage efficiency
		x.accumulateNextPayloadChunk(chunk)

		var n int
		payloadBufferLen := uint64(len(x.payloadBuffer))
		if payloadBufferLen > buffered {
			n = copy(x.payloadBuffer[buffered:], chunk)
			if n == len(chunk) {
				return n, nil
			}

			chunk = chunk[n:]
			buffered += uint64(n)
		}

		if x.extraPayloadBuffer == nil {
			if x.payloadSizeFixed {
				// in this case x.payloadSizeLimit >= x.payloadSize
				x.extraPayloadBuffer = make([]byte, x.payloadSizeLimit)
			} else {
				// if here for the first time, then allocate the minimum buffer sufficient for
				// writing: user may do one Write followed by Close. In such cases there is no
				// point in allocating a buffer of payloadSizeLimit size.
				// TODO(#544): support external buffer pools
				x.extraPayloadBuffer = make([]byte, len(chunk))
			}
		} else if payloadBufferLen+uint64(len(x.extraPayloadBuffer)) < x.payloadSizeLimit {
			b := make([]byte, uint64(len(x.extraPayloadBuffer))+x.payloadSizeLimit-buffered)
			copy(b, x.extraPayloadBuffer)
			x.extraPayloadBuffer = b
		}

		return n + copy(x.extraPayloadBuffer[buffered-payloadBufferLen:], chunk), nil
	}

	// at this point there is enough data to flush the buffer by sending the next
	n := int(x.payloadSizeLimit - buffered)

	x.accumulateNextPayloadChunk(chunk[:n])

	payloadBuffers := make([][]byte, 0, 3)
	if buffered > 0 {
		if len(x.payloadBuffer) > 0 {
			if uint64(len(x.payloadBuffer)) >= buffered {
				payloadBuffers = append(payloadBuffers, x.payloadBuffer[:buffered])
			} else {
				payloadBuffers = append(payloadBuffers, x.payloadBuffer, x.extraPayloadBuffer[:buffered-uint64(len(x.payloadBuffer))])
			}
		} else {
			payloadBuffers = append(payloadBuffers, x.extraPayloadBuffer[:buffered])
		}
	}

	if n > 0 {
		payloadBuffers = append(payloadBuffers, chunk[:n])
	}

	if !x.withSplit {
		// note: don't move next row, the value of this flag will be used inside writeIntermediateChild
		// to fill splitInfo in all child objects.
		x.withSplit = true

		err := x.writeIntermediateChild(x.ctx, x.rootMeta, payloadBuffers)
		if err != nil {
			return n, fmt.Errorf("write 1st child: %w", err)
		}
	} else {
		err := x.writeIntermediateChild(x.ctx, x.childMeta, payloadBuffers)
		if err != nil {
			return n, fmt.Errorf("write next child: %w", err)
		}
	}

	x.childMeta.reset()

	n2, err := x.Write(chunk[n:]) // here n > 0 so infinite recursion shouldn't occur

	return n + n2, err
}

// ReadFrom reads r until EOF as the next chunks of the object data. Returns the number of successfully
// processed bytes. When the data is over, the PayloadWriter should be closed.
// ReadFrom implements [io.ReaderFrom].
func (x *PayloadWriter) ReadFrom(r io.Reader) (int64, error) {
	var (
		writtenBytes int64
		buf          []byte
	)

	for {
		buffered := x.rootMeta.length
		if x.withSplit {
			buffered = x.childMeta.length
		}

		if buffered == x.payloadSizeLimit && uint64(len(x.payloadBuffer)) <= x.payloadSizeLimit {
			// in this case, the read buffers are exhausted, and it is unclear whether there
			// will be more data. We need to know this right away, because the format of the
			// final objects depends on it. So read to temp buffer
			buf = []byte{0}
		} else {
			var payloadBufferLen = uint64(len(x.payloadBuffer))

			if payloadBufferLen > buffered {
				buf = x.payloadBuffer[buffered:]
			} else {
				if x.extraPayloadBuffer == nil {
					// TODO(#544): support external buffer pools
					x.extraPayloadBuffer = make([]byte, x.payloadSizeLimit-payloadBufferLen)
				} else if payloadBufferLen+uint64(len(x.extraPayloadBuffer)) < x.payloadSizeLimit {
					// data may have already been written via Write which allocates the extra
					// buffer of the exact chunk size
					b := make([]byte, uint64(len(x.extraPayloadBuffer))+x.payloadSizeLimit-buffered)
					copy(b, x.extraPayloadBuffer)
					x.extraPayloadBuffer = b
				}

				buf = x.extraPayloadBuffer[buffered-payloadBufferLen:]
			}
		}

		actualRead, err := r.Read(buf)
		if actualRead > 0 {
			actualWrite, writeErr := x.Write(buf[:actualRead])
			writtenBytes += int64(actualWrite)

			if writeErr != nil {
				return writtenBytes, writeErr
			}
		}

		if err != nil {
			if errors.Is(err, io.EOF) {
				return writtenBytes, nil
			}

			return writtenBytes, fmt.Errorf("read payload chunk: %w", err)
		}
	}
}

// Close finalizes object with written payload data, saves the object and closes
// the stream. Reference to the stored object can be obtained by ID method.
func (x *PayloadWriter) Close() error {
	if x.payloadSizeFixed && x.rootMeta.length < x.payloadSize {
		return io.ErrUnexpectedEOF
	}

	buffered := x.rootMeta.length
	if x.withSplit {
		buffered = x.childMeta.length
	}

	var payloadBuffers [][]byte
	if buffered > 0 {
		if len(x.payloadBuffer) > 0 {
			if uint64(len(x.payloadBuffer)) >= buffered {
				payloadBuffers = [][]byte{x.payloadBuffer[:buffered]}
			} else {
				payloadBuffers = [][]byte{x.payloadBuffer, x.extraPayloadBuffer[:buffered-uint64(len(x.payloadBuffer))]}
			}
		} else {
			payloadBuffers = [][]byte{x.extraPayloadBuffer[:buffered]}
		}
	}

	if x.withSplit {
		return x.writeLastChild(x.ctx, x.childMeta, payloadBuffers)
	}
	return x.writeLastChild(x.ctx, x.rootMeta, payloadBuffers)
}

// ID returns unique identifier of the stored object representing its reference
// in the configured container.
//
// ID MUST NOT be called before successful Close (undefined behavior otherwise).
func (x *PayloadWriter) ID() oid.ID {
	return x.rootID
}

// writeIntermediateChild writes intermediate split-chain element with specified
// dynamicObjectMetadata to the configured ObjectWriter.
func (x *PayloadWriter) writeIntermediateChild(ctx context.Context, meta dynamicObjectMetadata, payloadBuffers [][]byte) error {
	return x._writeChild(ctx, meta, payloadBuffers, false)
}

// writeIntermediateChild writes last split-chain element with specified
// dynamicObjectMetadata to the configured ObjectWriter. If rootIDHandler is
// specified, ID of the resulting root object is passed into it.
func (x *PayloadWriter) writeLastChild(ctx context.Context, meta dynamicObjectMetadata, payloadBuffers [][]byte) error {
	return x._writeChild(ctx, meta, payloadBuffers, true)
}

func (x *PayloadWriter) _writeChild(ctx context.Context, meta dynamicObjectMetadata, payloadBuffers [][]byte, last bool) error {
	obj := *x.stubObject
	obj.ResetPreviousID()
	obj.SetParent(nil)
	obj.ResetParentID()
	obj.SetSignature(nil)
	obj.ResetID()

	if x.withSplit {
		if x.firstObject == nil {
			// first child object, has parent header,
			// does not have split chain ID
			obj.SetParent(&x.headerObject)
		} else {
			// any non-first split object, has
			// the first child object ID as a
			// split chain identifier
			obj.SetFirstID(*x.firstObject)
		}
	}
	if len(x.writtenChildren) > 0 {
		obj.SetPreviousID(x.writtenChildren[len(x.writtenChildren)-1].ObjectID())
	}
	if last {
		rootID, err := x.flushObjectMetadata(x.signer, x.rootMeta, &x.headerObject, payloadBuffers, x.withSplit)
		if err != nil {
			return fmt.Errorf("form root object: %w", err)
		}

		x.rootID = rootID

		if x.withSplit {
			obj.SetParentID(rootID)
			obj.SetParent(&x.headerObject)
		} else {
			obj = x.headerObject
		}
	}

	var id oid.ID
	var err error

	id, err = x.writeInMemObject(ctx, x.signer, x.stream, obj, payloadBuffers, meta, x.prmObjectPutInit)
	if err != nil {
		return fmt.Errorf("write formed object: %w", err)
	}

	if x.withSplit && x.firstObject == nil {
		x.firstObject = &id
	}

	extendSplitChain(&x.writtenChildren, id, meta.length)

	if x.withSplit && last {
		var linkObj object.Link
		linkObj.SetObjects(x.writtenChildren)
		obj.SetType(object.TypeLink)

		obj.ResetPreviousID()
		// we reuse already written object, we should reset these fields, to eval them one more time in writeInMemObject.
		obj.ResetID()
		obj.SetSignature(nil)

		payload := linkObj.Marshal()
		payloadAsBuffers := [][]byte{payload}

		if uint64(len(payload)) > x.payloadSizeLimit {
			return fmt.Errorf("link's payload exceeds max available size: %d > %d", uint64(len(payload)), x.payloadSizeLimit)
		}

		meta.reset()
		meta.accumulateNextPayloadChunk(payload)

		_, err = x.writeInMemObject(ctx, x.signer, x.stream, obj, payloadAsBuffers, meta, x.prmObjectPutInit)
		if err != nil {
			return fmt.Errorf("write linking object: %w", err)
		}
	}

	return nil
}

func (x *PayloadWriter) flushObjectMetadata(signer neofscrypto.Signer, meta dynamicObjectMetadata, header *object.Object, payloadBuffers [][]byte, virtualObject bool) (oid.ID, error) {
	var modifySplitChildFn ModifyObjectFunc
	if x.splitChainModifier != nil && !virtualObject {
		modifySplitChildFn = func(header *object.Object, chunks [][]byte) error {
			payloadReaders := make([]io.Reader, len(chunks))
			for i := range chunks {
				payloadReaders[i] = bytes.NewReader(chunks[i])
			}

			return x.splitChainModifier(header, io.MultiReader(payloadReaders...))
		}
	}

	err := sealSplitLeafObject(signer, meta, header, payloadBuffers, modifySplitChildFn)
	if err != nil {
		return oid.ID{}, err
	}

	return header.GetID(), nil
}

func sealSplitLeafObject(signer neofscrypto.Signer, meta dynamicObjectMetadata, header *object.Object, payloadChunks [][]byte, modifyFn ModifyObjectFunc) error {
	meta.flushToObject(header)

	if modifyFn != nil {
		err := modifyFn(header, payloadChunks)
		if err != nil {
			return fmt.Errorf("split chain modifier error: %w", err)
		}
	}

	id, err := header.CalculateID()
	if err != nil {
		return fmt.Errorf("calculate ID: %w", err)
	}

	header.SetID(id)

	var sig neofscrypto.Signature

	err = sig.Calculate(signer, id.Marshal())
	if err != nil {
		return fmt.Errorf("sign object ID: %w", err)
	}

	header.SetSignature(&sig)

	return nil
}

func sealSplitParentObject(signer neofscrypto.Signer, meta dynamicObjectMetadata, header *object.Object) error {
	return sealSplitLeafObject(signer, meta, header, nil, nil)
}

func (x *PayloadWriter) writeInMemObject(ctx context.Context, signer user.Signer, w ObjectWriter, header object.Object, payloadBuffers [][]byte, meta dynamicObjectMetadata, prm client.PrmObjectPutInit) (oid.ID, error) {
	var (
		id  oid.ID
		err error
	)

	id = header.GetID()
	if id.IsZero() || header.Signature() == nil {
		id, err = x.flushObjectMetadata(signer, meta, &header, payloadBuffers, false)

		if err != nil {
			return id, err
		}
	}

	stream, err := w.ObjectPutInit(ctx, header, signer, prm)
	if err != nil {
		return id, fmt.Errorf("init data stream for next object: %w", err)
	}

	for i := range payloadBuffers {
		_, err = stream.Write(payloadBuffers[i])
		if err != nil {
			return id, fmt.Errorf("write object payload: %w", err)
		}
	}

	if c, ok := stream.(io.Closer); ok {
		err = c.Close()
		if err != nil {
			return id, fmt.Errorf("finish object stream: %w", err)
		}
	}

	return id, nil
}

// dynamicObjectMetadata groups accumulated object metadata which depends on
// payload.
type dynamicObjectMetadata struct {
	length   uint64
	checksum hash.Hash
}

func newDynamicObjectMetadata() dynamicObjectMetadata {
	m := dynamicObjectMetadata{
		checksum: sha256.New(),
	}

	return m
}

func (x *PayloadWriter) accumulateNextPayloadChunk(chunk []byte) {
	x.rootMeta.accumulateNextPayloadChunk(chunk)
	if x.withSplit {
		x.childMeta.accumulateNextPayloadChunk(chunk)
	}
}

// accumulateNextPayloadChunk handles the next payload chunk and updates the
// accumulated metadata.
func (x *dynamicObjectMetadata) accumulateNextPayloadChunk(chunk []byte) {
	x.length += uint64(len(chunk))
	x.checksum.Write(chunk)
}

// reset resets all accumulated metadata.
func (x *dynamicObjectMetadata) reset() {
	x.length = 0
	x.checksum.Reset()
}

func (x dynamicObjectMetadata) flushToObject(obj *object.Object) {
	obj.SetPayloadChecksum(checksum.NewFromHash(checksum.SHA256, x.checksum))
	obj.SetPayloadSize(x.length)
}

func extendSplitChain(chain *[]object.MeasuredObject, id oid.ID, ln uint64) {
	var el object.MeasuredObject
	el.SetObjectSize(uint32(ln))
	el.SetObjectID(id)

	*chain = append(*chain, el)
}

func newChildObjectHeader(parent object.Object) object.Object {
	var child object.Object
	child.SetVersion(parent.Version())
	child.SetContainerID(parent.GetContainerID())
	child.SetCreationEpoch(parent.CreationEpoch())
	child.SetType(object.TypeRegular)
	child.SetOwner(parent.Owner())
	child.SetSessionTokenV2(parent.SessionTokenV2())
	child.SetSessionToken(parent.SessionToken())

	return child
}

type ReadNextChunkFunc = func() ([]byte, error)

type WriteHeaderWithChunksFunc = func(header object.Object, chunks [][]byte) error

func Copy(_ context.Context, srcHdr object.Object, signer neofscrypto.Signer, readFn ReadNextChunkFunc, writeFn WriteHeaderWithChunksFunc, opts CopyOptions) error {
	err := initHeader(&srcHdr, opts.commonOptions)
	if err != nil {
		return err
	}

	var chunks [][]byte
	var lastChunkRem []byte
	phyPayloadLimit := childPayloadSizeLimit(opts.objectPayloadLimit)

	for prevRead := 0; ; {
		chunk, err := readFn()
		if err != nil {
			if errors.Is(err, io.EOF) {
				if chunk != nil {
					return errors.New("received EOF with non-nil chunk")
				}
				break
			}
			return fmt.Errorf("read next chunk: %w", err)
		}

		if len(chunk) == 0 {
			return errors.New("empty chunk without an error")
		}

		if uint64(prevRead+len(chunk)) <= phyPayloadLimit {
			prevRead += len(chunk)
			chunks = append(chunks, chunk)
			continue
		}

		tailSize := phyPayloadLimit - uint64(prevRead)
		if tailSize > 0 {
			chunks = append(chunks, chunk[:tailSize])
		}
		lastChunkRem = chunk[tailSize:]

		break
	}

	rootMeta := newDynamicObjectMetadata()
	for i := range chunks {
		rootMeta.accumulateNextPayloadChunk(chunks[i])
	}

	if lastChunkRem == nil { // small object
		err := sealSplitLeafObject(signer, rootMeta, &srcHdr, chunks, opts.modifySplitLeafFn)
		if err != nil {
			return fmt.Errorf("seal small object: %w", err)
		}

		if err := writeFn(srcHdr, chunks); err != nil {
			return fmt.Errorf("write small object: %w", err)
		}

		return nil
	}

	// first split child
	firstChildHdr := newChildObjectHeader(srcHdr)
	firstChildHdr.SetParent(&srcHdr)

	err = sealSplitLeafObject(signer, rootMeta, &firstChildHdr, chunks, opts.modifySplitLeafFn)
	if err != nil {
		return fmt.Errorf("seal first split child: %w", err)
	}

	if err := writeFn(firstChildHdr, chunks); err != nil {
		return fmt.Errorf("write first split child: %w", err)
	}

	var splitChain []object.MeasuredObject
	extendSplitChain(&splitChain, firstChildHdr.GetID(), firstChildHdr.PayloadSize())

	childMeta := newDynamicObjectMetadata()
	chunks = nil

	// mid split children
	for prevRead := 0; ; {
		var chunk []byte
		if uint64(len(lastChunkRem)) > opts.objectPayloadLimit {
			chunk = lastChunkRem
		} else {
			if len(lastChunkRem) > 0 {
				chunks = [][]byte{lastChunkRem}
				prevRead = len(lastChunkRem)
				lastChunkRem = nil
			}

			chunk, err = readFn()
			if err != nil {
				// TODO: common part, share?
				if errors.Is(err, io.EOF) {
					if chunk != nil {
						return errors.New("received EOF with non-nil chunk")
					}
					break
				}
				return fmt.Errorf("read next chunk: %w", err)
			}

			// TODO: common part, share?
			if len(chunk) == 0 {
				return errors.New("empty chunk without an error")
			}
		}

		if uint64(prevRead+len(chunk)) <= phyPayloadLimit {
			prevRead += len(chunk)
			chunks = append(chunks, chunk)
			continue
		}

		tailSize := phyPayloadLimit - uint64(prevRead)
		if tailSize > 0 {
			chunks = append(chunks, chunk[:tailSize])
		}

		for i := range chunks {
			childMeta.accumulateNextPayloadChunk(chunks[i])
		}

		midChildHdr := newChildObjectHeader(srcHdr)
		midChildHdr.SetFirstID(firstChildHdr.GetID())
		midChildHdr.SetPreviousID(splitChain[len(splitChain)-1].ObjectID())

		err := sealSplitLeafObject(signer, childMeta, &midChildHdr, chunks, opts.modifySplitLeafFn)
		if err != nil {
			return fmt.Errorf("seal mid split child: %w", err)
		}

		if err := writeFn(midChildHdr, chunks); err != nil {
			return fmt.Errorf("write mid split child: %w", err)
		}

		extendSplitChain(&splitChain, midChildHdr.GetID(), midChildHdr.PayloadSize())

		for i := range chunks {
			rootMeta.accumulateNextPayloadChunk(chunks[i])
		}

		lastChunkRem = chunk[tailSize:]
		childMeta.reset()
		chunks = nil
		prevRead = 0
	}

	// finalize header of the parent object
	for i := range chunks {
		rootMeta.accumulateNextPayloadChunk(chunks[i])
	}

	// Note: because of the link binding, this changes firstChildHdr. If the recipient doesn't copy it, corruption will occur.
	err = sealSplitParentObject(signer, rootMeta, &srcHdr)
	if err != nil {
		return fmt.Errorf("seal split parent: %w", err)
	}

	// last child
	for i := range chunks {
		childMeta.accumulateNextPayloadChunk(chunks[i])
	}

	lastChildHdr := newChildObjectHeader(srcHdr)
	lastChildHdr.SetFirstID(firstChildHdr.GetID())
	lastChildHdr.SetPreviousID(splitChain[len(splitChain)-1].ObjectID())
	lastChildHdr.SetParent(&srcHdr)

	err = sealSplitLeafObject(signer, childMeta, &lastChildHdr, chunks, opts.modifySplitLeafFn)
	if err != nil {
		return fmt.Errorf("seal last split child: %w", err)
	}

	if err := writeFn(lastChildHdr, chunks); err != nil {
		return fmt.Errorf("write last split child: %w", err)
	}

	extendSplitChain(&splitChain, lastChildHdr.GetID(), lastChildHdr.PayloadSize())

	// linker
	var link object.Link
	link.SetObjects(splitChain)

	linkerPayload := link.Marshal()
	if uint64(len(linkerPayload)) > opts.objectPayloadLimit {
		// TODO: share error
		return fmt.Errorf("link's payload exceeds max available size: %d > %d", len(linkerPayload), opts.objectPayloadLimit)
	}

	linkerHdr := newChildObjectHeader(srcHdr)
	linkerHdr.SetFirstID(firstChildHdr.GetID())
	linkerHdr.SetParent(&srcHdr)
	linkerHdr.SetType(object.TypeLink)

	childMeta.reset()
	childMeta.accumulateNextPayloadChunk(linkerPayload)

	chunks = [][]byte{linkerPayload}

	err = sealSplitLeafObject(signer, childMeta, &linkerHdr, chunks, opts.modifySplitLeafFn)
	if err != nil {
		return fmt.Errorf("seal split linker: %w", err)
	}

	if err := writeFn(linkerHdr, chunks); err != nil {
		return fmt.Errorf("write split linker: %w", err)
	}

	return nil
}
