package slicer

import (
	"context"
	"errors"
	"fmt"
	"io"

	neofscrypto "github.com/nspcc-dev/neofs-sdk-go/crypto"
	"github.com/nspcc-dev/neofs-sdk-go/object"
)

// ReadNextChunkFunc reads sequence of data chunks.
type ReadNextChunkFunc = func() ([]byte, error)

// WriteHeaderWithChunksFunc handles object with chunked payload within some
// context.
type WriteHeaderWithChunksFunc = func(ctx context.Context, header object.Object, chunks [][]byte) error

// SplitChunkSeqOptions groups [SplitChunkSeq] options.
type SplitChunkSeqOptions struct {
	modifyLeafHeaderFn ModifyObjectHeaderFunc
}

// SetModifyLeafHeaderFunc sets optional handler of split leaf objects.
func (x *SplitChunkSeqOptions) SetModifyLeafHeaderFunc(modifyLeafHeaderFn ModifyObjectHeaderFunc) {
	x.modifyLeafHeaderFn = modifyLeafHeaderFn
}

var (
	errNilChunkWithError      = errors.New("received error with non-nil chunk")
	errEmptyChunkWithoutError = errors.New("received empty chunk without an error")
)

func newSealError(desc string, cause error) error {
	return fmt.Errorf("seal %s: %w", desc, cause)
}

func sealAndWriteObject(ctx context.Context, desc string, header *object.Object, signer neofscrypto.Signer, meta dynamicObjectMetadata, chunks [][]byte, modifyHeaderFn ModifyObjectHeaderFunc, writeFn WriteHeaderWithChunksFunc) error {
	if err := sealSplitLeafObject(signer, meta, header, chunks, modifyHeaderFn); err != nil {
		return newSealError(desc, err)
	}

	if err := writeFn(ctx, *header, chunks); err != nil {
		return fmt.Errorf("write %s: %w", desc, err)
	}

	return nil
}

// SplitChunkSeq splits incoming sequence of payload chunks into objects
// produced from given header with specified max payload length.
func SplitChunkSeq(ctx context.Context, srcHdr object.Object, signer neofscrypto.Signer, maxLeafPayloadLen uint64, readFn ReadNextChunkFunc, writeFn WriteHeaderWithChunksFunc, opts SplitChunkSeqOptions) error {
	if srcHdr.Signature() != nil {
		return errors.New("source object already has signature")
	}
	if !srcHdr.GetID().IsZero() {
		return errors.New("source object already has an ID")
	}
	if _, ok := srcHdr.PayloadChecksum(); ok {
		return errors.New("source object already has payload checksum")
	}
	if _, ok := srcHdr.PayloadHomomorphicHash(); ok { //nolint:staticcheck
		return errors.New("source object has homomorphic payload checksum")
	}
	if srcHdr.Type() == object.TypeLink {
		return fmt.Errorf("source object is of %s type", object.TypeLink)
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

	readCheckedFn := func() ([]byte, error) {
		chunk, err := readFn()
		if err != nil {
			if chunk != nil {
				return nil, errNilChunkWithError
			}
			if errors.Is(err, io.EOF) {
				return nil, nil
			}
			return nil, fmt.Errorf("read next chunk: %w", err)
		}

		if len(chunk) == 0 {
			return nil, errEmptyChunkWithoutError
		}

		return chunk, nil
	}

	var chunks [][]byte
	var lastChunkRem []byte

	for prevRead := 0; ; {
		chunk, err := readCheckedFn()
		if err != nil {
			return err
		}
		if chunk == nil {
			break
		}

		if uint64(prevRead+len(chunk)) <= maxLeafPayloadLen {
			prevRead += len(chunk)
			chunks = append(chunks, chunk)
			continue
		}

		tailSize := maxLeafPayloadLen - uint64(prevRead)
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
		return sealAndWriteObject(ctx, "small object", &srcHdr, signer, rootMeta, chunks, opts.modifyLeafHeaderFn, writeFn)
	}

	// first split child
	firstChildHdr := newChildObjectHeader(srcHdr)
	firstChildHdr.SetParent(&srcHdr)

	err := sealAndWriteObject(ctx, "first child", &firstChildHdr, signer, rootMeta, chunks, opts.modifyLeafHeaderFn, writeFn)
	if err != nil {
		return err
	}

	var splitChain []object.MeasuredObject
	extendSplitChain(&splitChain, firstChildHdr.GetID(), firstChildHdr.PayloadSize())

	childMeta := newDynamicObjectMetadata()
	chunks = nil

	// mid split children
	for prevRead := 0; ; {
		var chunk []byte
		if uint64(len(lastChunkRem)) > maxLeafPayloadLen {
			chunk = lastChunkRem
		} else {
			if len(lastChunkRem) > 0 {
				chunks = [][]byte{lastChunkRem}
				prevRead = len(lastChunkRem)
				lastChunkRem = nil
			}

			chunk, err = readCheckedFn()
			if err != nil {
				return err
			}
			if chunk == nil {
				break
			}
		}

		if uint64(prevRead+len(chunk)) <= maxLeafPayloadLen {
			prevRead += len(chunk)
			chunks = append(chunks, chunk)
			continue
		}

		tailSize := maxLeafPayloadLen - uint64(prevRead)
		if tailSize > 0 {
			chunks = append(chunks, chunk[:tailSize])
		}

		for i := range chunks {
			childMeta.accumulateNextPayloadChunk(chunks[i])
		}

		midChildHdr := newChildObjectHeader(srcHdr)
		midChildHdr.SetFirstID(firstChildHdr.GetID())
		midChildHdr.SetPreviousID(splitChain[len(splitChain)-1].ObjectID())

		err := sealAndWriteObject(ctx, "mid child", &midChildHdr, signer, childMeta, chunks, opts.modifyLeafHeaderFn, writeFn)
		if err != nil {
			return err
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
	err = sealSplitLeafObject(signer, rootMeta, &srcHdr, nil, nil)
	if err != nil {
		return newSealError("parent", err)
	}

	// last child
	for i := range chunks {
		childMeta.accumulateNextPayloadChunk(chunks[i])
	}

	lastChildHdr := newChildObjectHeader(srcHdr)
	lastChildHdr.SetFirstID(firstChildHdr.GetID())
	lastChildHdr.SetPreviousID(splitChain[len(splitChain)-1].ObjectID())
	lastChildHdr.SetParent(&srcHdr)

	err = sealAndWriteObject(ctx, "last child", &lastChildHdr, signer, childMeta, chunks, opts.modifyLeafHeaderFn, writeFn)
	if err != nil {
		return err
	}

	extendSplitChain(&splitChain, lastChildHdr.GetID(), lastChildHdr.PayloadSize())

	// linker
	var link object.Link
	link.SetObjects(splitChain)

	linkerPayload := link.Marshal()
	if uint64(len(linkerPayload)) > maxLeafPayloadLen {
		return newLinkerPayloadLimitOverflow(maxLeafPayloadLen, len(linkerPayload))
	}

	linkerHdr := newChildObjectHeader(srcHdr)
	linkerHdr.SetFirstID(firstChildHdr.GetID())
	linkerHdr.SetParent(&srcHdr)
	linkerHdr.SetType(object.TypeLink)

	childMeta.reset()
	childMeta.accumulateNextPayloadChunk(linkerPayload)

	return sealAndWriteObject(ctx, "linker", &linkerHdr, signer, childMeta, [][]byte{linkerPayload}, opts.modifyLeafHeaderFn, writeFn)
}
