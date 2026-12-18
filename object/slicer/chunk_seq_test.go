package slicer_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/nspcc-dev/neofs-sdk-go/checksum"
	cidtest "github.com/nspcc-dev/neofs-sdk-go/container/id/test"
	neofscrypto "github.com/nspcc-dev/neofs-sdk-go/crypto"
	neofscryptotest "github.com/nspcc-dev/neofs-sdk-go/crypto/test"
	"github.com/nspcc-dev/neofs-sdk-go/internal/testutil"
	"github.com/nspcc-dev/neofs-sdk-go/object"
	oidtest "github.com/nspcc-dev/neofs-sdk-go/object/id/test"
	"github.com/nspcc-dev/neofs-sdk-go/object/slicer"
	sessiontest "github.com/nspcc-dev/neofs-sdk-go/session/test"
	usertest "github.com/nspcc-dev/neofs-sdk-go/user/test"
	"github.com/nspcc-dev/neofs-sdk-go/version"
	"github.com/stretchr/testify/require"
)

func assertResultingParentHeader(t *testing.T, srcHdr object.Object, srcPayload []byte, resHdr object.Object) {
	require.Equal(t, srcHdr.Version(), resHdr.Version())
	require.Equal(t, srcHdr.GetContainerID(), resHdr.GetContainerID())
	require.Equal(t, srcHdr.Owner(), resHdr.Owner())
	require.EqualValues(t, srcHdr.CreationEpoch(), resHdr.CreationEpoch())
	require.EqualValues(t, len(srcPayload), resHdr.PayloadSize())
	require.Equal(t, srcHdr.Type(), resHdr.Type())
	require.Equal(t, srcHdr.SessionToken(), resHdr.SessionToken())
	require.Equal(t, srcHdr.SessionTokenV2(), resHdr.SessionTokenV2())
	require.Equal(t, srcHdr.Attributes(), resHdr.Attributes())
	require.Equal(t, srcHdr.GetParentID(), resHdr.GetParentID())
	require.Equal(t, srcHdr.GetFirstID(), resHdr.GetFirstID())
	require.Equal(t, srcHdr.GetPreviousID(), resHdr.GetPreviousID())
	require.Equal(t, srcHdr.Parent(), resHdr.Parent())
	require.Equal(t, srcHdr.Children(), resHdr.Children())
	require.Equal(t, srcHdr.ExpirationTime(), resHdr.ExpirationTime())
	ecPartInfo, isECPart := srcHdr.GetECPartInfo()
	gotECPartInfo, gotIsECPart := resHdr.GetECPartInfo()
	require.Equal(t, isECPart, gotIsECPart)
	require.Equal(t, ecPartInfo, gotECPartInfo)
	require.Equal(t, srcHdr.ECPartHashes(), resHdr.ECPartHashes())

	payloadHash, ok := resHdr.PayloadChecksum()
	require.True(t, ok)
	require.Equal(t, checksum.SHA256, payloadHash.Type())
	srcPayloadHash := sha256.Sum256(srcPayload)
	require.EqualValues(t, srcPayloadHash[:], payloadHash.Value())

	_, ok = resHdr.PayloadHomomorphicHash() //nolint:staticcheck
	require.False(t, ok)

	require.EqualValues(t, len(srcPayload), resHdr.PayloadSize())
	require.NoError(t, resHdr.CheckHeaderVerificationFields())
}

func assertResultingChildObjectCommon(t *testing.T, srcHdr object.Object, partObj object.Object) {
	require.Equal(t, srcHdr.Version(), partObj.Version())
	require.Equal(t, srcHdr.GetContainerID(), partObj.GetContainerID())
	require.Equal(t, srcHdr.Owner(), partObj.Owner())
	require.EqualValues(t, srcHdr.CreationEpoch(), partObj.CreationEpoch())
	require.EqualValues(t, len(partObj.Payload()), partObj.PayloadSize())
	require.Equal(t, srcHdr.SessionToken(), partObj.SessionToken())
	require.Equal(t, srcHdr.SessionTokenV2(), partObj.SessionTokenV2())
	require.Zero(t, partObj.Attributes())
	require.Zero(t, partObj.Children())
	require.Zero(t, partObj.ExpirationTime())
	_, isECPart := partObj.GetECPartInfo()
	require.False(t, isECPart)
	require.Zero(t, partObj.ECPartHashes())
}

func assertResultingSplitParts(t *testing.T, srcHdr object.Object, srcPayload []byte, limit uint64, resObjs []object.Object) {
	require.Greater(t, uint64(len(srcPayload)), limit)

	expSplitParts := uint64(len(srcPayload)) / limit
	lastAligned := uint64(len(srcPayload))%limit == 0
	if !lastAligned {
		expSplitParts++
	}

	require.EqualValues(t, len(resObjs), expSplitParts+1) // plus linker

	// first
	firstChild := resObjs[0]
	require.EqualValues(t, limit, len(firstChild.Payload()))
	require.True(t, bytes.Equal(srcPayload[:limit], firstChild.Payload()))
	assertResultingChildObjectCommon(t, srcHdr, firstChild)
	require.Equal(t, object.TypeRegular, firstChild.Type())
	require.Zero(t, firstChild.GetParentID())
	require.Zero(t, firstChild.GetFirstID())
	require.Zero(t, firstChild.GetPreviousID())
	firstObjParent := firstChild.Parent()
	require.NotNil(t, firstObjParent)
	require.Equal(t, srcHdr, *firstObjParent)

	// mid
	for i := uint64(1); i < expSplitParts-1; i++ {
		midChild := resObjs[i]
		require.EqualValues(t, limit, len(midChild.Payload()))
		require.True(t, bytes.Equal(srcPayload[limit*i:][:limit], midChild.Payload()))
		assertResultingChildObjectCommon(t, srcHdr, midChild)
		require.Equal(t, object.TypeRegular, firstChild.Type())
		require.Zero(t, midChild.GetParentID())
		require.Equal(t, firstChild.GetID(), midChild.GetFirstID())
		require.Equal(t, resObjs[i-1].GetID(), midChild.GetPreviousID())
		require.Nil(t, midChild.Parent())
	}

	// last
	lastChild := resObjs[expSplitParts-1]
	if lastAligned {
		require.EqualValues(t, limit, len(lastChild.Payload()))
	} else {
		require.EqualValues(t, uint64(len(srcPayload))%limit, len(lastChild.Payload()))
	}
	require.True(t, bytes.Equal(srcPayload[limit*(expSplitParts-1):], lastChild.Payload()))
	assertResultingChildObjectCommon(t, srcHdr, lastChild)
	require.Equal(t, object.TypeRegular, firstChild.Type())
	require.NotZero(t, lastChild.GetParentID())
	require.Equal(t, firstChild.GetID(), lastChild.GetFirstID())
	require.Equal(t, resObjs[expSplitParts-2].GetID(), lastChild.GetPreviousID())
	lastChildParent := lastChild.Parent()
	require.NotNil(t, lastChildParent)
	assertResultingParentHeader(t, srcHdr, srcPayload, *lastChildParent)

	// link
	linker := resObjs[expSplitParts]
	assertResultingChildObjectCommon(t, srcHdr, linker)
	require.Equal(t, object.TypeLink, linker.Type())
	require.NotZero(t, linker.GetParentID())
	require.Equal(t, firstChild.GetID(), linker.GetFirstID())
	require.Zero(t, linker.GetPreviousID())
	linkerParent := linker.Parent()
	require.NotNil(t, linkerParent)
	assertResultingParentHeader(t, srcHdr, srcPayload, *linkerParent)
	require.Equal(t, *lastChildParent, *linkerParent)

	var linkElements []object.MeasuredObject
	for i := range expSplitParts {
		var el object.MeasuredObject
		el.SetObjectSize(uint32(resObjs[i].PayloadSize()))
		el.SetObjectID(resObjs[i].GetID())
		linkElements = append(linkElements, el)
	}
	var link object.Link
	link.SetObjects(linkElements)
	require.True(t, bytes.Equal(link.Marshal(), linker.Payload()))
}

func readFuncForChunks(chunks [][]byte) slicer.ReadNextChunkFunc {
	return func() ([]byte, error) {
		if len(chunks) == 0 {
			return nil, io.EOF
		}
		chunk := chunks[0]
		chunks = chunks[1:]
		return chunk, nil
	}
}

func TestSplitChunkSeq(t *testing.T) {
	ctx := context.Background()
	signer := neofscryptotest.Signer()
	nopWriter := func(context.Context, object.Object, [][]byte) error { return nil }

	t.Run("invalid input", func(t *testing.T) {
		t.Run("zero leaf length limit", func(t *testing.T) {
			err := slicer.SplitChunkSeq(ctx, object.Object{}, signer, 0, nil, nil, slicer.SplitChunkSeqOptions{})
			require.EqualError(t, err, "max leaf payload length is 0")
		})

		for _, tc := range []struct {
			name    string
			error   string
			corrupt func(*object.Object)
		}{
			{name: "header with signature", error: "source object already has signature", corrupt: func(hdr *object.Object) {
				hdr.SetSignature(new(neofscrypto.Signature))
			}},
			{name: "header with ID", error: "source object already has an ID", corrupt: func(hdr *object.Object) {
				hdr.SetID(oidtest.ID())
			}},
			{name: "header with payload checksum", error: "source object already has payload checksum", corrupt: func(hdr *object.Object) {
				hdr.SetPayloadChecksum(checksum.Checksum{})
			}},
			{name: "header with homomorphic payload checksum", error: "source object has homomorphic payload checksum", corrupt: func(hdr *object.Object) {
				hdr.SetPayloadHomomorphicHash(checksum.Checksum{}) //nolint:staticcheck
			}},
			{name: "header is linker", error: "source object is of LINK type", corrupt: func(hdr *object.Object) {
				hdr.SetType(object.TypeLink)
			}},
			{name: "header with parent ID", error: "source object already has parent object ID", corrupt: func(hdr *object.Object) {
				hdr.SetParentID(oidtest.ID())
			}},
			{name: "header with previous split part ID", error: "source object already has previous split part ID", corrupt: func(hdr *object.Object) {
				hdr.SetPreviousID(oidtest.ID())
			}},
			{name: "header with first split part ID", error: "source object already has first split part ID", corrupt: func(hdr *object.Object) {
				hdr.SetFirstID(oidtest.ID())
			}},
			{name: "header with split ID", error: "source object already has split ID", corrupt: func(hdr *object.Object) {
				hdr.SetSplitID(new(object.SplitID))
			}},
			{name: "header with split children", error: "source object already has split children", corrupt: func(hdr *object.Object) {
				hdr.SetChildren(oidtest.ID())
			}},
			{name: "header with parent", error: "source object already has parent header and/or signature", corrupt: func(hdr *object.Object) {
				hdr.SetParent(new(object.Object))
			}},
			{name: "header with EC part info", error: "source object has EC part info", corrupt: func(hdr *object.Object) {
				hdr.SetECPartInfo(object.NewECPartInfo(1, 2))
			}},
			{name: "header with EC part hashes", error: "source object has EC part hashes", corrupt: func(hdr *object.Object) {
				hdr.SetECPartHashes([][sha256.Size]byte{{}})
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var hdr object.Object
				tc.corrupt(&hdr)

				err := slicer.SplitChunkSeq(ctx, hdr, signer, 1, nil, nil, slicer.SplitChunkSeqOptions{})
				require.EqualError(t, err, tc.error)
			})
		}
	})

	t.Run("reader error", func(t *testing.T) {
		t.Run("error with non-nil chunk", func(t *testing.T) {
			err := slicer.SplitChunkSeq(ctx, object.Object{}, signer, 1, func() ([]byte, error) {
				return []byte{}, errors.New("any error")
			}, nopWriter, slicer.SplitChunkSeqOptions{})
			require.EqualError(t, err, "received error with non-nil chunk")
		})

		t.Run("empty chunk without error", func(t *testing.T) {
			err := slicer.SplitChunkSeq(ctx, object.Object{}, signer, 1, func() ([]byte, error) {
				return []byte{}, nil
			}, nopWriter, slicer.SplitChunkSeqOptions{})
			require.EqualError(t, err, "received empty chunk without an error")
		})

		readErr := errors.New("any read error")
		err := slicer.SplitChunkSeq(ctx, object.Object{}, signer, 1, func() ([]byte, error) {
			return nil, readErr
		}, nopWriter, slicer.SplitChunkSeqOptions{})
		require.ErrorIs(t, err, readErr)
		require.EqualError(t, err, "read next chunk: "+readErr.Error())
	})

	testUnsplitObject := func(t *testing.T, hdr object.Object) {
		const limit = 1000

		newWriteFunc := func() (*[]object.Object, slicer.WriteHeaderWithChunksFunc) {
			var resObjects []object.Object
			writeChunkFn := func(gotCtx context.Context, header object.Object, chunks [][]byte) error {
				header.SetPayload(slices.Concat(chunks...))
				resObjects = append(resObjects, header)
				return nil
			}
			return &resObjects, writeChunkFn
		}

		for _, tc := range []struct {
			name   string
			chunks [][]byte
		}{
			{name: "empty", chunks: [][]byte{}},
			{name: "single chunk/less than limit", chunks: [][]byte{
				testutil.RandByteSlice(limit - 1),
			}},
			{name: "single chunk/exactly limit", chunks: [][]byte{
				testutil.RandByteSlice(limit),
			}},
			{name: "multiple chunks/less than limit", chunks: [][]byte{
				testutil.RandByteSlice(40),
				testutil.RandByteSlice(30),
				testutil.RandByteSlice(20),
				testutil.RandByteSlice(9),
				testutil.RandByteSlice(1),
			}},
			{name: "multiple chunks/exactly limit", chunks: [][]byte{
				testutil.RandByteSlice(1),
				testutil.RandByteSlice(20),
				testutil.RandByteSlice(20),
				testutil.RandByteSlice(20),
				testutil.RandByteSlice(20),
				testutil.RandByteSlice(19),
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				resObjectsPtr, writeChunkFn := newWriteFunc()

				err := slicer.SplitChunkSeq(ctx, hdr, signer, limit, readFuncForChunks(tc.chunks), writeChunkFn, slicer.SplitChunkSeqOptions{})
				require.NoError(t, err)

				resObjects := *resObjectsPtr
				require.Len(t, resObjects, 1)

				srcPayload := slices.Concat(tc.chunks...)

				assertResultingParentHeader(t, hdr, srcPayload, resObjects[0])

				resPayload := resObjects[0].Payload()
				require.EqualValues(t, len(srcPayload), len(resPayload))
				require.True(t, bytes.Equal(resPayload, srcPayload))
			})
		}
	}

	t.Run("unsplit object", func(t *testing.T) {
		t.Run("min required header", func(t *testing.T) {
			testUnsplitObject(t, object.Object{})
		})
		t.Run("full allowed header", func(t *testing.T) {
			var hdr object.Object
			hdr.SetVersion(new(version.Current()))
			hdr.SetContainerID(cidtest.ID())
			hdr.SetOwner(usertest.ID())
			hdr.SetCreationEpoch(123987)
			hdr.SetType(987123)
			hdr.SetSessionTokenV2(new(sessiontest.Token()))
			hdr.SetSessionToken(new(sessiontest.Object()))

			testUnsplitObject(t, hdr)
		})
	})

	testSplitObject := func(t *testing.T, hdr object.Object) {
		const limit = 1000

		newWriteFunc := func() (*[]object.Object, slicer.WriteHeaderWithChunksFunc) {
			var resObjects []object.Object
			writeChunkFn := func(gotCtx context.Context, header object.Object, chunks [][]byte) error {
				if len(resObjects) == 0 {
					var cp object.Object
					header.CopyTo(&cp)
					header = cp
				}
				header.SetPayload(slices.Concat(chunks...))
				resObjects = append(resObjects, header)
				return nil
			}
			return &resObjects, writeChunkFn
		}

		for _, tc := range []struct {
			name   string
			chunks [][]byte
		}{
			{name: "first chunk under limit", chunks: [][]byte{
				testutil.RandByteSlice(limit - 1),
				testutil.RandByteSlice(2),
			}},
			{name: "single non-aligned chunk", chunks: [][]byte{
				testutil.RandByteSlice(limit*10 - 1),
			}},
			{name: "single aligned chunk X2", chunks: [][]byte{
				testutil.RandByteSlice(limit * 2),
			}},
			{name: "single aligned chunk X10", chunks: [][]byte{
				testutil.RandByteSlice(limit * 10),
			}},
			{name: "variadic chunks", chunks: [][]byte{
				testutil.RandByteSlice(1),
				testutil.RandByteSlice(limit - 2),
				testutil.RandByteSlice(limit),
				testutil.RandByteSlice(limit*2 + 1),
				testutil.RandByteSlice(limit),
				testutil.RandByteSlice(limit / 2),
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				resObjectsPtr, writeChunkFn := newWriteFunc()

				err := slicer.SplitChunkSeq(ctx, hdr, signer, limit, readFuncForChunks(tc.chunks), writeChunkFn, slicer.SplitChunkSeqOptions{})
				require.NoError(t, err)

				assertResultingSplitParts(t, hdr, slices.Concat(tc.chunks...), limit, *resObjectsPtr)
			})
		}
	}

	t.Run("split", func(t *testing.T) {
		t.Run("min required header", func(t *testing.T) {
			testSplitObject(t, object.Object{})
		})
		t.Run("full allowed header", func(t *testing.T) {
			var hdr object.Object
			hdr.SetVersion(new(version.Current()))
			hdr.SetContainerID(cidtest.ID())
			hdr.SetOwner(usertest.ID())
			hdr.SetCreationEpoch(123987)
			hdr.SetType(987123)
			hdr.SetSessionTokenV2(new(sessiontest.Token()))
			hdr.SetSessionToken(new(sessiontest.Object()))

			testSplitObject(t, hdr)
		})
	})
}
