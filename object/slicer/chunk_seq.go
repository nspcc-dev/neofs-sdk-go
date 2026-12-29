package slicer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"

	neofscrypto "github.com/nspcc-dev/neofs-sdk-go/crypto"
	"github.com/nspcc-dev/neofs-sdk-go/object"
	oid "github.com/nspcc-dev/neofs-sdk-go/object/id"
	"github.com/nspcc-dev/neofs-sdk-go/proto/protobuf"
	"google.golang.org/grpc/mem"
)

// ReadNextChunkFunc reads sequence of data chunks within user context.
type ReadNextChunkFunc = func(context.Context) (*protobuf.BuffersSlice, error)

// WriteHeaderWithChunksFunc handles object with chunked payload within some
// context.
type WriteHeaderWithChunksFunc = func(ctx context.Context, header object.Object, chunks []protobuf.BuffersSlice) error

// SplitChunkSeqOptions groups [SplitChunkSeq] options.
type SplitChunkSeqOptions struct {
	modifyLeafHeaderHook ModifyObjectHeaderHook
}

// SetModifyLeafHeaderHook sets optional hook of split leaf objects.
func (x *SplitChunkSeqOptions) SetModifyLeafHeaderHook(modifyLeafHeaderHook ModifyObjectHeaderHook) {
	x.modifyLeafHeaderHook = modifyLeafHeaderHook
}

var (
	errNilChunkWithError      = errors.New("received error with non-nil chunk")
	errEmptyChunkWithoutError = errors.New("received empty chunk without an error")
)

func newSealError(desc string, cause error) error {
	return fmt.Errorf("seal %s: %w", desc, cause)
}

func sealAndWriteObject(ctx context.Context, desc string, header *object.Object, signer neofscrypto.Signer, meta dynamicObjectMetadata, chunks []protobuf.BuffersSlice, modifyHeaderHook ModifyObjectHeaderHook, writeFn WriteHeaderWithChunksFunc) (oid.ID, error) {
	var hook func(*object.Object) error
	if modifyHeaderHook != nil {
		hook = func(hdr *object.Object) error {
			return modifyHeaderHook(hdr, chunks)
		}
	}

	id, err := sealSplitLeafObject(signer, meta, header, hook)
	if err != nil {
		return oid.ID{}, newSealError(desc, err)
	}

	if err := writeFn(ctx, *header, chunks); err != nil {
		return id, fmt.Errorf("write %s: %w", desc, err)
	}

	return id, nil
}

func checkSplitChunkSeqInput(srcHdr *object.Object, maxLeafPayloadLen uint32) error {
	if srcHdr.Signature() != nil {
		return errors.New("source object already has signature")
	}
	if !srcHdr.GetID().IsZero() {
		return errors.New("source object already has an ID")
	}
	if srcHdr.PayloadSize() != 0 {
		return errors.New("source object already has non-zero payload length")
	}
	if _, ok := srcHdr.PayloadChecksum(); ok {
		return errors.New("source object already has payload checksum")
	}
	if _, ok := srcHdr.PayloadHomomorphicHash(); ok { //nolint:staticcheck
		return errors.New("source object has homomorphic payload checksum")
	}
	if len(srcHdr.Payload()) > 0 {
		return errors.New("source object contains payload")
	}
	if srcHdr.Type() != object.TypeRegular {
		return fmt.Errorf("source object is of %s type", srcHdr.Type())
	}
	if !srcHdr.GetParentID().IsZero() {
		return errors.New("source object already has parent object ID")
	}
	if !srcHdr.GetPreviousID().IsZero() {
		return errors.New("source object already has previous split part ID")
	}
	if !srcHdr.GetFirstID().IsZero() {
		return errors.New("source object already has first split part ID")
	}
	if srcHdr.SplitID() != nil {
		return errors.New("source object already has split ID")
	}
	if len(srcHdr.Children()) > 0 {
		return errors.New("source object already has split children")
	}
	if srcHdr.Parent() != nil {
		return errors.New("source object already has parent header and/or signature")
	}
	if _, ok := srcHdr.GetECPartInfo(); ok {
		return errors.New("source object has EC part info")
	}
	if len(srcHdr.ECPartHashes()) > 0 {
		return errors.New("source object has EC part hashes")
	}

	if maxLeafPayloadLen == 0 {
		return errors.New("max leaf payload length is 0")
	}

	return nil
}

// SplitChunkSeq splits a payload read from readFn into NeoFS objects derived
// from srcHdr without copying payload bytes, signs them with signer, and passes
// each sealed header with its payload chunk slices to writeFn using ctx. If
// parent object was sealed, SplitChunkSeq returns its ID regardless of error.
//
// If the total payload does not exceed maxLeafPayloadLen (including an empty
// payload), SplitChunkSeq seals srcHdr and calls writeFn once.
//
// If the payload exceeds maxLeafPayloadLen, SplitChunkSeq emits a NeoFS split
// V2 chain in order: a first [object.TypeRegular] part carrying the unsealed
// srcHdr as parent, zero or more middle parts linked via first and previous
// IDs, a last part carrying the sealed parent srcHdr, and a final
// [object.TypeLink] object with the sealed parent and the full part list. Child
// headers inherit version, container, owner, creation epoch, and session tokens
// from srcHdr.
//
// Preconditions:
//   - maxLeafPayloadLen must be positive and large enough to fit the linking
//     object payload when splitting.
//   - srcHdr must be an unsealed, unsplit, non-EC [object.TypeRegular] header
//     with no payload (no ID, signature, payload size, checksums, split fields, or
//     EC fields).
//   - signer, readFn, and writeFn must be non-nil.
//
// readFn must return either a non-empty chunk with a nil error, (nil, [io.EOF])
// on end-of-stream, or (nil, err) on failure; empty chunks without error or
// non-nil chunks paired with any error (including [io.EOF]) are rejected.
// Because chunks are not copied, readFn must not overwrite a chunk's backing
// array while it may still be buffered for the current or next part, and
// writeFn and the modify hook must not mutate received chunk bytes.
//
// If [SplitChunkSeqOptions.SetModifyLeafHeaderHook] is set, the hook runs right
// before ID calculation and signing on every emitted object (unsplit object,
// split parts, and linking object), but not on the virtual parent header.
func SplitChunkSeq(ctx context.Context, srcHdr object.Object, signer neofscrypto.Signer, maxLeafPayloadLen uint32, readFn ReadNextChunkFunc, writeFn WriteHeaderWithChunksFunc, opts SplitChunkSeqOptions) (oid.ID, error) {
	if err := checkSplitChunkSeqInput(&srcHdr, maxLeafPayloadLen); err != nil {
		return oid.ID{}, err
	}

	readCheckedFn := func() (protobuf.BuffersSlice, error) {
		chunk, err := readFn(ctx)
		if err != nil {
			if chunk != nil {
				return protobuf.BuffersSlice{}, errNilChunkWithError
			}
			if errors.Is(err, io.EOF) {
				return protobuf.BuffersSlice{}, nil
			}
			return protobuf.BuffersSlice{}, fmt.Errorf("read next chunk: %w", err)
		}

		if chunk.Len() == 0 {
			return protobuf.BuffersSlice{}, errEmptyChunkWithoutError
		}

		return *chunk, nil
	}

	var chunks []protobuf.BuffersSlice
	var lastChunkRem protobuf.BuffersSlice

	for prevRead := uint32(0); ; {
		chunk, err := readCheckedFn()
		if err != nil {
			return oid.ID{}, err
		}

		chunkLen := chunk.Len()

		if chunkLen == 0 {
			break
		}

		untilLimit := maxLeafPayloadLen - prevRead

		if uint64(chunkLen) <= uint64(untilLimit) {
			prevRead += uint32(chunkLen)
			chunks = append(chunks, chunk)
			continue
		}

		if untilLimit > 0 {
			if uint64(untilLimit) > math.MaxInt {
				return oid.ID{}, fmt.Errorf("cannot cut chunk: offset %d overflows int", untilLimit)
			}
			tail, ok := chunk.MoveNext(int(untilLimit)) // chunk is modified similar to chunk = chunk[untilLimit:] after this
			if !ok {
				panic(fmt.Sprintf("cannot cut chunk with len=%d to offset=%d", chunkLen, untilLimit))
			}
			chunks = append(chunks, tail)
		}
		lastChunkRem = chunk

		break
	}

	rootMeta := newDynamicObjectMetadata()
	for i := range chunks {
		rootMeta.accumulateNextPayloadChunkBuffers(chunks[i])
	}

	if lastChunkRem.Len() == 0 { // small object
		return sealAndWriteObject(ctx, "small object", &srcHdr, signer, rootMeta, chunks, opts.modifyLeafHeaderHook, writeFn)
	}

	// first split child
	firstChildHdr := newChildObjectHeader(srcHdr)

	firstChildHdr.SetParent(new(srcHdr)) // copy to not corrupt 1st child's parent on further sealing

	firstChildID, err := sealAndWriteObject(ctx, "first child", &firstChildHdr, signer, rootMeta, chunks, opts.modifyLeafHeaderHook, writeFn)
	if err != nil {
		return oid.ID{}, err
	}

	var splitChain []object.MeasuredObject
	extendSplitChain(&splitChain, firstChildID, firstChildHdr.PayloadSize())

	childMeta := newDynamicObjectMetadata()
	chunks = nil

	// mid split children
	for prevRead := uint32(0); ; {
		var chunk protobuf.BuffersSlice

		if lastChunkRemLen := lastChunkRem.Len(); uint64(lastChunkRemLen) > uint64(maxLeafPayloadLen) {
			chunk = lastChunkRem
		} else {
			if lastChunkRemLen > 0 {
				chunks = []protobuf.BuffersSlice{lastChunkRem}
				prevRead = uint32(lastChunkRemLen)
				lastChunkRem = protobuf.BuffersSlice{}
			}

			chunk, err = readCheckedFn()
			if err != nil {
				return oid.ID{}, err
			}
			if chunk.Len() == 0 {
				break
			}
		}

		chunkLen := chunk.Len()
		untilLimit := maxLeafPayloadLen - prevRead

		if uint64(chunkLen) <= uint64(untilLimit) {
			prevRead += uint32(chunkLen)
			chunks = append(chunks, chunk)
			continue
		}

		if untilLimit > 0 {
			if uint64(untilLimit) > math.MaxInt {
				return oid.ID{}, fmt.Errorf("cannot cut chunk: offset %d overflows int", untilLimit)
			}
			tail, ok := chunk.MoveNext(int(untilLimit)) // chunk is modified similar to chunk = chunk[untilLimit:] after this
			if !ok {
				panic(fmt.Sprintf("cannot cut chunk with len=%d to offset=%d", chunkLen, untilLimit))
			}
			chunks = append(chunks, tail)
		}

		for i := range chunks {
			childMeta.accumulateNextPayloadChunkBuffers(chunks[i])
		}

		midChildHdr := newChildObjectHeader(srcHdr)
		midChildHdr.SetFirstID(firstChildID)
		midChildHdr.SetPreviousID(splitChain[len(splitChain)-1].ObjectID())

		midChildID, err := sealAndWriteObject(ctx, "mid child", &midChildHdr, signer, childMeta, chunks, opts.modifyLeafHeaderHook, writeFn)
		if err != nil {
			return oid.ID{}, err
		}

		extendSplitChain(&splitChain, midChildID, midChildHdr.PayloadSize())

		for i := range chunks {
			rootMeta.accumulateNextPayloadChunkBuffers(chunks[i])
		}

		lastChunkRem = chunk
		childMeta.reset()
		chunks = nil
		prevRead = 0
	}

	// finalize header of the parent object
	for i := range chunks {
		rootMeta.accumulateNextPayloadChunkBuffers(chunks[i])
	}

	parentID, err := sealSplitLeafObject(signer, rootMeta, &srcHdr, nil)
	if err != nil {
		return oid.ID{}, newSealError("parent", err)
	}

	// last child
	for i := range chunks {
		childMeta.accumulateNextPayloadChunkBuffers(chunks[i])
	}

	lastChildHdr := newChildObjectHeader(srcHdr)
	lastChildHdr.SetFirstID(firstChildID)
	lastChildHdr.SetPreviousID(splitChain[len(splitChain)-1].ObjectID())
	lastChildHdr.SetParent(&srcHdr)

	lastChildID, err := sealAndWriteObject(ctx, "last child", &lastChildHdr, signer, childMeta, chunks, opts.modifyLeafHeaderHook, writeFn)
	if err != nil {
		return parentID, err
	}

	extendSplitChain(&splitChain, lastChildID, lastChildHdr.PayloadSize())

	// linker
	var link object.Link
	link.SetObjects(splitChain)

	linkerPayload := link.Marshal()
	if uint64(len(linkerPayload)) > uint64(maxLeafPayloadLen) {
		return parentID, newLinkerPayloadLimitOverflow(uint64(maxLeafPayloadLen), len(linkerPayload))
	}

	linkerHdr := newChildObjectHeader(srcHdr)
	linkerHdr.SetFirstID(firstChildID)
	linkerHdr.SetParent(&srcHdr)
	linkerHdr.SetType(object.TypeLink)

	childMeta.reset()
	childMeta.accumulateNextPayloadChunk(linkerPayload)

	linkerPayloadBuffers := []protobuf.BuffersSlice{protobuf.NewBuffersSlice(mem.BufferSlice{mem.SliceBuffer(linkerPayload)})}

	_, err = sealAndWriteObject(ctx, "linker", &linkerHdr, signer, childMeta, linkerPayloadBuffers, opts.modifyLeafHeaderHook, writeFn)

	return parentID, err
}
