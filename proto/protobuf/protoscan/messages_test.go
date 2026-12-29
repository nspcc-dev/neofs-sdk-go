package protoscan_test

import (
	"crypto/sha256"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	cidtest "github.com/nspcc-dev/neofs-sdk-go/container/id/test"
	"github.com/nspcc-dev/neofs-sdk-go/internal/testutil"
	"github.com/nspcc-dev/neofs-sdk-go/object"
	oidtest "github.com/nspcc-dev/neofs-sdk-go/object/id/test"
	protoobject "github.com/nspcc-dev/neofs-sdk-go/proto/object"
	iprotobuf "github.com/nspcc-dev/neofs-sdk-go/proto/protobuf"
	"github.com/nspcc-dev/neofs-sdk-go/proto/protobuf/protoscan"
	protorefs "github.com/nspcc-dev/neofs-sdk-go/proto/refs"
	protosession "github.com/nspcc-dev/neofs-sdk-go/proto/session"
	usertest "github.com/nspcc-dev/neofs-sdk-go/user/test"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/mem"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func TestObject(t *testing.T) {
	obj := newTestChildObject(t)

	buf := obj.Marshal()

	t.Run("ignore order", func(t *testing.T) {
		err := protoscan.ScanMessage(newSingleBufferSlice(buf), protoscan.ObjectScheme, protoscan.ScanMessageOptions{})
		require.NoError(t, err)

		err = protoscan.ScanMessage(byteByByteSlice(buf), protoscan.ObjectScheme, protoscan.ScanMessageOptions{})
		require.NoError(t, err)
	})

	ordered, err := protoscan.ScanMessageOrdered(newSingleBufferSlice(buf), protoscan.ObjectScheme, protoscan.ScanMessageOrderedOptions{})
	require.NoError(t, err)
	require.True(t, ordered)

	ordered, err = protoscan.ScanMessageOrdered(byteByByteSlice(buf), protoscan.ObjectScheme, protoscan.ScanMessageOrderedOptions{})
	require.NoError(t, err)
	require.True(t, ordered)
}

func TestObjectHeaderECFields(t *testing.T) {
	t.Run("valid", func(t *testing.T) {
		h1 := [sha256.Size]byte(oidtest.ID())
		h2 := [sha256.Size]byte(oidtest.ID())

		for _, tc := range []struct {
			name   string
			setHdr func(*object.Object)
		}{
			{
				name: "EC part info zero",
				setHdr: func(o *object.Object) {
					o.SetECPartInfo(object.NewECPartInfo(0, 0))
				},
			},
			{
				name: "EC part info max",
				setHdr: func(o *object.Object) {
					o.SetECPartInfo(object.NewECPartInfo(math.MaxUint32, math.MaxUint32))
				},
			},
			{
				name: "single EC part hash",
				setHdr: func(o *object.Object) {
					o.SetECPartHashes([][sha256.Size]byte{h1})
				},
			},
			{
				name: "multiple EC part hashes",
				setHdr: func(o *object.Object) {
					o.SetECPartHashes([][sha256.Size]byte{h1, h2})
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var obj object.Object
				tc.setHdr(&obj)
				buf := obj.Marshal()

				require.NoError(t, protoscan.ScanMessage(newSingleBufferSlice(buf), protoscan.ObjectScheme, protoscan.ScanMessageOptions{}))
				require.NoError(t, protoscan.ScanMessage(byteByByteSlice(buf), protoscan.ObjectScheme, protoscan.ScanMessageOptions{}))

				ordered, err := protoscan.ScanMessageOrdered(newSingleBufferSlice(buf), protoscan.ObjectScheme, protoscan.ScanMessageOrderedOptions{})
				require.NoError(t, err)
				require.True(t, ordered)

				ordered, err = protoscan.ScanMessageOrdered(byteByByteSlice(buf), protoscan.ObjectScheme, protoscan.ScanMessageOrderedOptions{})
				require.NoError(t, err)
				require.True(t, ordered)
			})
		}
	})

	t.Run("invalid EC part info", func(t *testing.T) {
		ecPartInfoTag := protowire.AppendTag(nil, protoobject.FieldHeaderECPartInfo, protowire.BytesType)
		wrapHeader := func(ecPartInfoBytes []byte) []byte {
			return protowire.AppendBytes(slices.Clone(ecPartInfoTag), ecPartInfoBytes)
		}

		for _, tc := range []struct {
			name string
			buf  []byte
			err  string
		}{
			{
				name: "rule index overflow",
				buf:  wrapHeader(slices.Concat(protowire.AppendTag(nil, protoobject.FieldECPartInfoRuleIndex, protowire.VarintType), uint32OverflowVarint)),
				err:  "parse EC part info (nested message) field: parse rule index (uint32) field: parse field #1 of VARINT type: value 4294967296 overflows uint32",
			},
			{
				name: "part index overflow",
				buf:  wrapHeader(slices.Concat(protowire.AppendTag(nil, protoobject.FieldECPartInfoPartIndex, protowire.VarintType), uint32OverflowVarint)),
				err:  "parse EC part info (nested message) field: parse part index (uint32) field: parse field #2 of VARINT type: value 4294967296 overflows uint32",
			},
			{
				name: "unknown nested field",
				buf:  wrapHeader(protowire.AppendVarint(protowire.AppendTag(nil, 3, protowire.VarintType), 1)),
				err:  "parse EC part info (nested message) field: unsupported field #3 of type VARINT",
			},
			{
				name: "wrong wire type",
				buf:  protowire.AppendVarint(protowire.AppendTag(nil, protoobject.FieldHeaderECPartInfo, protowire.VarintType), 1),
				err:  "parse EC part info (nested message) field: wrong type of field #14: expected LEN, got VARINT",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				err := protoscan.ScanMessage(newSingleBufferSlice(tc.buf), protoscan.ObjectHeaderScheme, protoscan.ScanMessageOptions{})
				require.EqualError(t, err, tc.err)

				_, err = protoscan.ScanMessageOrdered(byteByByteSlice(tc.buf), protoscan.ObjectHeaderScheme, protoscan.ScanMessageOrderedOptions{})
				require.EqualError(t, err, tc.err)
			})
		}
	})

	t.Run("invalid EC part hashes", func(t *testing.T) {
		validHash := oidtest.ID()
		hashTag := protowire.AppendTag(nil, protoobject.FieldHeaderECPartHashes, protowire.BytesType)
		validHashField := protowire.AppendBytes(slices.Clone(hashTag), validHash[:])

		for _, tc := range invalidSHA256Testcases {
			t.Run(tc.name, func(t *testing.T) {
				badField := protowire.AppendBytes(slices.Clone(hashTag), tc.buf)
				for _, buf := range [][]byte{
					badField,
					slices.Concat(validHashField, badField),
				} {
					want := "parse EC part hashes (bytes) field: invalid binary field of SHA256 kind: " + tc.err
					err := protoscan.ScanMessage(newSingleBufferSlice(buf), protoscan.ObjectHeaderScheme, protoscan.ScanMessageOptions{})
					require.EqualError(t, err, want)

					_, err = protoscan.ScanMessageOrdered(byteByByteSlice(buf), protoscan.ObjectHeaderScheme, protoscan.ScanMessageOrderedOptions{})
					require.EqualError(t, err, want)
				}
			})
		}

		t.Run("wrong wire type", func(t *testing.T) {
			buf := protowire.AppendVarint(protowire.AppendTag(nil, protoobject.FieldHeaderECPartHashes, protowire.VarintType), 1)
			err := protoscan.ScanMessage(newSingleBufferSlice(buf), protoscan.ObjectHeaderScheme, protoscan.ScanMessageOptions{})
			require.EqualError(t, err, "parse EC part hashes (bytes) field: wrong type of field #15: expected LEN, got VARINT")
		})
	})

	t.Run("field order", func(t *testing.T) {
		validHash := oidtest.ID()
		expField := protowire.AppendVarint(protowire.AppendTag(nil, protoobject.FieldHeaderExpirationTime, protowire.VarintType), 1)
		infoField := protowire.AppendBytes(protowire.AppendTag(nil, protoobject.FieldHeaderECPartInfo, protowire.BytesType), nil)
		hashField := protowire.AppendBytes(protowire.AppendTag(nil, protoobject.FieldHeaderECPartHashes, protowire.BytesType), validHash[:])

		for _, tc := range []struct {
			name string
			buf  []byte
		}{
			{name: "EC part info before expiration time", buf: slices.Concat(infoField, expField)},
			{name: "EC part hashes before EC part info", buf: slices.Concat(hashField, infoField)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				require.NoError(t, protoscan.ScanMessage(newSingleBufferSlice(tc.buf), protoscan.ObjectHeaderScheme, protoscan.ScanMessageOptions{}))

				ordered, err := protoscan.ScanMessageOrdered(newSingleBufferSlice(tc.buf), protoscan.ObjectHeaderScheme, protoscan.ScanMessageOrderedOptions{})
				require.NoError(t, err)
				require.False(t, ordered)
			})
		}
	})
}

func BenchmarkObject(b *testing.B) {
	obj := newTestChildObject(b)

	buf := obj.Marshal()

	bufSlice := mem.BufferSlice{mem.SliceBuffer(buf)}

	b.Run("ignore order", func(b *testing.B) {
		for b.Loop() {
			err := protoscan.ScanMessage(iprotobuf.NewBuffersSlice(bufSlice), protoscan.ObjectScheme, protoscan.ScanMessageOptions{})
			require.NoError(b, err)
		}
	})

	b.Run("check order", func(b *testing.B) {
		for b.Loop() {
			ordered, err := protoscan.ScanMessageOrdered(iprotobuf.NewBuffersSlice(bufSlice), protoscan.ObjectScheme, protoscan.ScanMessageOrderedOptions{})
			require.NoError(b, err)
			require.True(b, ordered)
		}
	})
}

func TestObjectPutRequest(t *testing.T) {
	for _, tc := range []struct {
		name string
		body *protoobject.PutRequest_Body
	}{
		{
			name: "init",
			body: &protoobject.PutRequest_Body{
				ObjectPart: &protoobject.PutRequest_Body_Init_{
					Init: &protoobject.PutRequest_Body_Init{
						ObjectId:  oidtest.ID().ProtoMessage(),
						Signature: newTestSignatureMessage(),
						Header: &protoobject.Header{
							Version:         newTestVersionMessage(),
							ContainerId:     cidtest.ID().ProtoMessage(),
							OwnerId:         usertest.ID().ProtoMessage(),
							CreationEpoch:   rand.Uint64(),
							PayloadLength:   rand.Uint64(),
							PayloadHash:     newTestChecksumMessage(),
							ObjectType:      protoobject.ObjectType(rand.Int32()),
							HomomorphicHash: newTestChecksumMessage(),
							SessionToken:    newTestSessionV1TokenMessage(),
							Attributes: []*protoobject.Header_Attribute{
								{Key: "12", Value: "34"},
								{Key: "56", Value: "78"},
							},
							Split: &protoobject.Header_Split{
								Parent:          oidtest.ID().ProtoMessage(),
								Previous:        oidtest.ID().ProtoMessage(),
								ParentSignature: newTestSignatureMessage(),
								ParentHeader: &protoobject.Header{
									Version:         newTestVersionMessage(),
									ContainerId:     cidtest.ID().ProtoMessage(),
									OwnerId:         usertest.ID().ProtoMessage(),
									CreationEpoch:   rand.Uint64(),
									PayloadLength:   rand.Uint64(),
									PayloadHash:     newTestChecksumMessage(),
									ObjectType:      protoobject.ObjectType(rand.Int32()),
									HomomorphicHash: newTestChecksumMessage(),
									SessionToken:    newTestSessionV1TokenMessage(),
									Attributes: []*protoobject.Header_Attribute{
										{Key: "12", Value: "34"},
										{Key: "56", Value: "78"},
									},
									Split: &protoobject.Header_Split{
										Parent:          oidtest.ID().ProtoMessage(),
										Previous:        oidtest.ID().ProtoMessage(),
										ParentSignature: newTestSignatureMessage(),
										Children: []*protorefs.ObjectID{
											oidtest.ID().ProtoMessage(),
											oidtest.ID().ProtoMessage(),
										},
										SplitId: newTestUUIDV4(),
										First:   &protorefs.ObjectID{Value: testutil.RandByteSlice(32)},
									},
									SessionTokenV2: newTestComplexSessionToken(t).ProtoMessage(),
									ExpirationTime: new(rand.Uint64()),
									EcPartInfo:     &protoobject.Header_ECPartInfo{RuleIndex: rand.Uint32(), PartIndex: rand.Uint32()},
									EcPartHashes: [][]byte{
										testutil.RandByteSlice(32),
										testutil.RandByteSlice(32),
									},
								},
								Children: []*protorefs.ObjectID{
									{Value: testutil.RandByteSlice(32)},
									{Value: testutil.RandByteSlice(32)},
								},
								SplitId: newTestUUIDV4(),
								First:   oidtest.ID().ProtoMessage(),
							},
							SessionTokenV2: newTestSessionToken(t).ProtoMessage(),
							ExpirationTime: new(rand.Uint64()),
							EcPartInfo:     &protoobject.Header_ECPartInfo{RuleIndex: rand.Uint32(), PartIndex: rand.Uint32()},
							EcPartHashes: [][]byte{
								testutil.RandByteSlice(32),
								testutil.RandByteSlice(32),
							},
						},
						CopiesNumber:      rand.Uint32(),
						ContainerRevision: rand.Uint64(),
						StreamId:          rand.Uint64(),
					},
				},
			},
		},
		{
			name: "chunk",
			//nolint:staticcheck
			body: &protoobject.PutRequest_Body{
				ObjectPart: &protoobject.PutRequest_Body_Chunk{
					Chunk: testutil.RandByteSlice(1024),
				},
			},
		},
		{
			name: "payload chunk",
			body: &protoobject.PutRequest_Body{
				ObjectPart: &protoobject.PutRequest_Body_PayloadChunk{
					PayloadChunk: &protoobject.PutRequest_Body_ChunkData{
						SequenceNumber: rand.Uint64(),
						StreamId:       rand.Uint64(),
						Payload:        testutil.RandByteSlice(1024),
					},
				},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := &protoobject.PutRequest{
				Body: tc.body,
				MetaHeader: &protosession.RequestMetaHeader{
					Version: newTestVersionMessage(),
					Epoch:   rand.Uint64(),
					Ttl:     rand.Uint32(),
					XHeaders: []*protosession.XHeader{
						{Key: "12", Value: "34"},
						{Key: "56", Value: "78"},
					},
					SessionToken:   newTestSessionV1TokenMessage(),
					SessionTokenV2: newTestComplexSessionToken(t).ProtoMessage(),
					BearerToken:    newTestBearerTokenMessage(),
					Origin: &protosession.RequestMetaHeader{
						Version: newTestVersionMessage(),
						Epoch:   rand.Uint64(),
						Ttl:     rand.Uint32(),
						XHeaders: []*protosession.XHeader{
							{Key: "12", Value: "34"},
							{Key: "56", Value: "78"},
						},
						MagicNumber:    rand.Uint64(), //nolint:staticcheck
						ValidUntilTime: rand.Uint64(),
					},
					MagicNumber:    rand.Uint64(), //nolint:staticcheck
					ValidUntilTime: rand.Uint64(),
				},
				VerifyHeader: &protosession.RequestVerificationHeader{
					BodySignature:   newTestSignatureMessage(),
					MetaSignature:   newTestSignatureMessage(),
					OriginSignature: newTestSignatureMessage(),
					Origin: &protosession.RequestVerificationHeader{
						BodySignature:    newTestSignatureMessage(),
						MetaSignature:    newTestSignatureMessage(),
						OriginSignature:  newTestSignatureMessage(),
						RequestSignature: newTestSignatureMessage(),
					},
					RequestSignature: newTestSignatureMessage(),
				},
			}

			b, err := proto.Marshal(req)
			require.NoError(t, err)

			chunks := slices.Collect(slices.Chunk(b, 100))
			memBuffers := make(mem.BufferSlice, len(chunks))
			for i := range chunks {
				memBuffers[i] = mem.SliceBuffer(chunks[i])
			}

			err = protoscan.ScanMessage(iprotobuf.NewBuffersSlice(memBuffers), protoscan.ObjectPutRequestScheme, protoscan.ScanMessageOptions{})
			require.NoError(t, err)

			ordered, err := protoscan.ScanMessageOrdered(iprotobuf.NewBuffersSlice(memBuffers), protoscan.ObjectPutRequestScheme, protoscan.ScanMessageOrderedOptions{})
			require.NoError(t, err)
			require.True(t, ordered)
		})
	}
}
