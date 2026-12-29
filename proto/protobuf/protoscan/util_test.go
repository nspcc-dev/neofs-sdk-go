package protoscan_test

import (
	"crypto/sha256"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nspcc-dev/neofs-sdk-go/checksum"
	cidtest "github.com/nspcc-dev/neofs-sdk-go/container/id/test"
	neofscryptotest "github.com/nspcc-dev/neofs-sdk-go/crypto/test"
	"github.com/nspcc-dev/neofs-sdk-go/internal/testutil"
	"github.com/nspcc-dev/neofs-sdk-go/object"
	oidtest "github.com/nspcc-dev/neofs-sdk-go/object/id/test"
	protoacl "github.com/nspcc-dev/neofs-sdk-go/proto/acl"
	iprotobuf "github.com/nspcc-dev/neofs-sdk-go/proto/protobuf"
	protorefs "github.com/nspcc-dev/neofs-sdk-go/proto/refs"
	protosession "github.com/nspcc-dev/neofs-sdk-go/proto/session"
	"github.com/nspcc-dev/neofs-sdk-go/session"
	sessionv2 "github.com/nspcc-dev/neofs-sdk-go/session/v2"
	usertest "github.com/nspcc-dev/neofs-sdk-go/user/test"
	"github.com/nspcc-dev/neofs-sdk-go/version"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/mem"
	"google.golang.org/protobuf/encoding/protowire"
)

var (
	maxInt32Varint       = []byte{255, 255, 255, 255, 7}
	int32OverflowVarint  = []byte{128, 128, 128, 128, 8}                          // 2147483648
	uint32OverflowVarint = []byte{128, 128, 128, 128, 16}                         // 4294967296
	int64OverflowVarint  = []byte{128, 128, 128, 128, 128, 128, 128, 128, 128, 1} // 18446744073709551616
	uint64OverflowVarint = []byte{255, 255, 255, 255, 255, 255, 255, 255, 255, 2} // 18446744073709551616
	negativeVarint       = []byte{255, 255, 255, 255, 255, 255, 255, 255, 255, 1} // -1
)

var (
	tagLEN42    = []byte{210, 2}
	tagVARINT42 = []byte{208, 2}
)

func newSingleBufferSlice(buf []byte) iprotobuf.BuffersSlice {
	return iprotobuf.NewBuffersSlice(mem.BufferSlice{mem.SliceBuffer(buf)})
}

func byteByByteSlice(msg []byte) iprotobuf.BuffersSlice {
	buffers := make(mem.BufferSlice, 0, len(msg)*2)
	for i := range msg {
		// add intermediate empty buffers just to make sure they cause no problems
		buffers = append(buffers, mem.SliceBuffer{}, mem.SliceBuffer([]byte{msg[i]}))
	}

	return iprotobuf.NewBuffersSlice(buffers)
}

func newTestSessionToken(t testing.TB) sessionv2.Token {
	issuer := usertest.User()

	c1, err := sessionv2.NewContext(cidtest.ID(), []sessionv2.Verb{1, math.MaxInt32})
	require.NoError(t, err)
	c2, err := sessionv2.NewContext(cidtest.ID(), []sessionv2.Verb{math.MaxInt32, 2})
	require.NoError(t, err)

	var st sessionv2.Token

	st.SetVersion(math.MaxUint32)
	require.NoError(t, st.SetAppData(testutil.RandByteSlice(1024)))
	st.SetIssuer(issuer.ID)
	st.SetIat(time.Unix(1776341940, 0))
	st.SetNbf(time.Unix(1776341941, 0))
	st.SetExp(time.Unix(1776341942, 0))
	require.NoError(t, st.SetSubjects([]sessionv2.Target{
		sessionv2.NewTargetUser(usertest.ID()),
		sessionv2.NewTargetNamed("Bob"),
	}))
	require.NoError(t, st.SetContexts([]sessionv2.Context{c1, c2}))
	st.SetFinal(true)

	require.NoError(t, st.Sign(issuer))

	return st
}

func newTestComplexSessionToken(t testing.TB) sessionv2.Token {
	root := newTestSessionToken(t)

	inter := newTestSessionToken(t)
	inter.SetOrigin(&root)

	leaf := newTestSessionToken(t)
	leaf.SetOrigin(&inter)

	return leaf
}

func newTestObject(t testing.TB, mutate func(*object.Object)) object.Object {
	owner := usertest.User()

	ver := version.New(math.MaxUint32, math.MaxUint32)

	var stV1 session.Object
	stV1.SetID(uuid.New())
	stV1.SetIssuer(owner.ID)
	stV1.SetIat(math.MaxUint64)
	stV1.SetNbf(math.MaxUint64)
	stV1.SetExp(math.MaxUint64)
	stV1.SetAuthKey(neofscryptotest.Signer().Public())
	stV1.BindContainer(cidtest.ID())
	stV1.LimitByObjects(oidtest.IDs(3)...)
	require.NoError(t, stV1.Sign(owner))

	st := newTestComplexSessionToken(t)

	var obj object.Object
	obj.SetVersion(&ver)
	obj.SetContainerID(cidtest.ID())
	obj.SetOwner(owner.ID)
	obj.SetCreationEpoch(math.MaxUint64)
	obj.SetPayloadSize(math.MaxUint64)
	obj.SetPayloadChecksum(checksum.New(math.MaxInt32, testutil.RandByteSlice(32)))
	obj.SetType(math.MaxInt32)
	obj.SetPayloadHomomorphicHash(checksum.New(math.MaxInt32, testutil.RandByteSlice(64))) //nolint:staticcheck // this is a test for a proto library
	obj.SetSessionToken(&stV1)
	obj.SetAttributes(
		object.NewAttribute("hello", "world"),
		object.NewAttribute("foo", "bar"),
	)
	obj.SetPreviousID(oidtest.ID())
	obj.SetFirstID(oidtest.ID())
	obj.SetChildren(oidtest.IDs(3)...)
	obj.SetSplitID(object.NewSplitID())
	obj.SetParentID(oidtest.ID())
	obj.SetSessionTokenV2(&st)
	obj.SetPayload(testutil.RandByteSlice(1024))
	require.NoError(t, obj.SetExpirationTime(time.Unix(1<<40, 0)))

	if mutate != nil {
		mutate(&obj)
	}

	require.NoError(t, obj.SetIDWithSignature(owner))

	return obj
}

func newTestChildObject(t testing.TB) object.Object {
	par := newTestObject(t, func(o *object.Object) {
		o.SetECPartHashes([][sha256.Size]byte{
			[sha256.Size]byte(oidtest.ID()),
			[sha256.Size]byte(oidtest.ID()),
		})
	})

	child := newTestObject(t, func(o *object.Object) {
		o.SetParent(&par)
		o.SetECPartInfo(object.NewECPartInfo(math.MaxUint32, math.MaxUint32))
	})

	return child
}

func encodePacked(s ...[]byte) []byte {
	b := slices.Concat(s...)
	return slices.Concat(protowire.AppendVarint(nil, uint64(len(b))), b)
}

func newTestUUIDV4() []byte {
	uid := uuid.New()
	return uid[:]
}

func newTestSignatureMessage() *protorefs.Signature {
	return &protorefs.Signature{
		Key:    testutil.RandByteSlice(33),
		Sign:   testutil.RandByteSlice(64),
		Scheme: protorefs.SignatureScheme(rand.Int32()),
	}
}

func newTestChecksumMessage() *protorefs.Checksum {
	return &protorefs.Checksum{
		Type: protorefs.ChecksumType(rand.Int32()),
		Sum:  testutil.RandByteSlice(128),
	}
}

func newTestVersionMessage() *protorefs.Version {
	return &protorefs.Version{
		Major: rand.Uint32(),
		Minor: rand.Uint32(),
	}
}

func newTestSessionV1TokenMessage() *protosession.SessionToken {
	return &protosession.SessionToken{
		Body: &protosession.SessionToken_Body{
			Id:      newTestUUIDV4(),
			OwnerId: usertest.ID().ProtoMessage(),
			Lifetime: &protosession.SessionToken_Body_TokenLifetime{
				Exp: rand.Uint64(),
				Nbf: rand.Uint64(),
				Iat: rand.Uint64(),
			},
			SessionKey: testutil.RandByteSlice(33),
			Context: &protosession.SessionToken_Body_Object{
				Object: &protosession.ObjectSessionContext{
					Verb: protosession.ObjectSessionContext_Verb(rand.Int32()),
					Target: &protosession.ObjectSessionContext_Target{
						Container: &protorefs.ContainerID{Value: testutil.RandByteSlice(32)},
						Objects: []*protorefs.ObjectID{
							oidtest.ID().ProtoMessage(),
							oidtest.ID().ProtoMessage(),
						},
					},
				},
			},
		},
		Signature: newTestSignatureMessage(),
	}
}

func newTestEACLMessage() *protoacl.EACLTable {
	return &protoacl.EACLTable{
		Version:     newTestVersionMessage(),
		ContainerId: cidtest.ID().ProtoMessage(),
		Records: []*protoacl.EACLRecord{
			{
				Operation: protoacl.Operation(rand.Int32()),
				Action:    protoacl.Action(rand.Int32()),
				Filters: []*protoacl.EACLRecord_Filter{
					{HeaderType: protoacl.HeaderType(rand.Int32()), MatchType: protoacl.MatchType(rand.Int32()), Key: "key1", Value: "value1"},
					{HeaderType: protoacl.HeaderType(rand.Int32()), MatchType: protoacl.MatchType(rand.Int32()), Key: "key2", Value: "value2"},
				},
				Targets: []*protoacl.EACLRecord_Target{
					{Role: protoacl.Role(rand.Int32()), Keys: [][]byte{testutil.RandByteSlice(33), testutil.RandByteSlice(33)}},
					{Role: protoacl.Role(rand.Int32()), Keys: [][]byte{testutil.RandByteSlice(33), testutil.RandByteSlice(33)}},
				},
				Comment: "hello",
			},
			{
				Operation: protoacl.Operation(rand.Int32()),
				Action:    protoacl.Action(rand.Int32()),
				Filters: []*protoacl.EACLRecord_Filter{
					{HeaderType: protoacl.HeaderType(rand.Int32()), MatchType: protoacl.MatchType(rand.Int32()), Key: "key3", Value: "value3"},
					{HeaderType: protoacl.HeaderType(rand.Int32()), MatchType: protoacl.MatchType(rand.Int32()), Key: "key4", Value: "value4"},
				},
				Targets: []*protoacl.EACLRecord_Target{
					{Role: protoacl.Role(rand.Int32()), Keys: [][]byte{testutil.RandByteSlice(33), testutil.RandByteSlice(33)}},
					{Role: protoacl.Role(rand.Int32()), Keys: [][]byte{testutil.RandByteSlice(33), testutil.RandByteSlice(33)}},
				},
				Comment: "world",
			},
		},
	}
}

func newTestBearerTokenMessage() *protoacl.BearerToken {
	return &protoacl.BearerToken{
		Body: &protoacl.BearerToken_Body{
			EaclTable: newTestEACLMessage(),
			OwnerId:   usertest.ID().ProtoMessage(),
			Lifetime: &protoacl.BearerToken_Body_TokenLifetime{
				Exp: rand.Uint64(),
				Nbf: rand.Uint64(),
				Iat: rand.Uint64(),
			},
			Issuer: usertest.ID().ProtoMessage(),
		},
		Signature: newTestSignatureMessage(),
	}
}
