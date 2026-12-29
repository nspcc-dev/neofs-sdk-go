package protoscan

import (
	"fmt"

	protoacl "github.com/nspcc-dev/neofs-sdk-go/proto/acl"
	protoobject "github.com/nspcc-dev/neofs-sdk-go/proto/object"
	"github.com/nspcc-dev/neofs-sdk-go/proto/protobuf"
	protorefs "github.com/nspcc-dev/neofs-sdk-go/proto/refs"
	protosession "github.com/nspcc-dev/neofs-sdk-go/proto/session"
	protostatus "github.com/nspcc-dev/neofs-sdk-go/proto/status"
	"google.golang.org/protobuf/encoding/protowire"
)

type simpleField struct {
	num protowire.Number
	MessageField
}

func newSimpleField(num protowire.Number, name string, typ FieldType) simpleField {
	return simpleField{num: num, MessageField: NewMessageField(name, typ)}
}

func newSimpleFieldsScheme(fs ...simpleField) MessageScheme {
	m := make(map[protowire.Number]MessageField, len(fs))

	for _, f := range fs {
		if _, ok := m[f.num]; ok {
			panic(fmt.Sprintf("duplicated field with number %d", f.num))
		}

		m[f.num] = f.MessageField
	}

	return MessageScheme{Fields: m}
}

// Simple messages.
var (
	VersionScheme = newSimpleFieldsScheme(
		newSimpleField(protorefs.FieldVersionMajor, "major", FieldTypeUint32),
		newSimpleField(protorefs.FieldVersionMinor, "minor", FieldTypeUint32),
	)
	ChecksumScheme = newSimpleFieldsScheme(
		newSimpleField(protorefs.FieldChecksumType, "type", FieldTypeEnum),
		newSimpleField(protorefs.FieldChecksumValue, "value", FieldTypeBytes),
	)
	SignatureScheme = newSimpleFieldsScheme(
		newSimpleField(protorefs.FieldSignatureKey, "key", FieldTypeBytes),
		newSimpleField(protorefs.FieldSignatureValue, "value", FieldTypeBytes),
		newSimpleField(protorefs.FieldSignatureScheme, "scheme", FieldTypeEnum),
	)
	TokenLifetimeScheme = newSimpleFieldsScheme(
		newSimpleField(protosession.FieldTokenLifetimeExp, "exp", FieldTypeUint64),
		newSimpleField(protosession.FieldTokenLifetimeNbf, "nbf", FieldTypeUint64),
		newSimpleField(protosession.FieldTokenLifetimeIat, "iat", FieldTypeUint64),
	)
)

func newIDScheme(kind BinaryFieldKind) MessageScheme {
	return MessageScheme{
		Fields:       map[protowire.Number]MessageField{1: {name: "value", typ: FieldTypeBytes}},
		BinaryFields: map[protowire.Number]BinaryFieldKind{1: kind},
	}
}

// IDs.
var (
	ContainerIDScheme = newIDScheme(BinaryFieldKindSHA256)
	ObjectIDScheme    = newIDScheme(BinaryFieldKindSHA256)
	UserIDScheme      = newIDScheme(BinaryFieldKindNeo3Address)
)

// Session token.
var (
	SessionSubjectScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protosession.FieldTargetOwnerID: NewMessageField("owner", FieldTypeNestedMessage),
			protosession.FieldTargetNNSName: NewMessageField("NNS name", FieldTypeString),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protosession.FieldTargetOwnerID: UserIDScheme,
		},
	}
	SessionContextScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protosession.FieldSessionContextV2Container: NewMessageField("container", FieldTypeNestedMessage),
			protosession.FieldSessionContextV2Verbs:     NewMessageField("verbs", FieldTypeRepeatedEnum),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protosession.FieldSessionContextV2Container: ContainerIDScheme,
		},
	}
	SessionTokenBodyScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protosession.FieldSessionTokenV2BodyVersion:    NewMessageField("version", FieldTypeUint32),
			protosession.FieldSessionTokenV2BodyAppdata:    NewMessageField("appdata", FieldTypeBytes),
			protosession.FieldSessionTokenV2BodyIssuer:     NewMessageField("issuer", FieldTypeNestedMessage),
			protosession.FieldSessionTokenV2BodySubjects:   NewMessageField("subject", FieldTypeNestedMessage),
			protosession.FieldSessionTokenV2BodyLifetime:   NewMessageField("lifetime", FieldTypeNestedMessage),
			protosession.FieldSessionTokenV2BodyContexts:   NewMessageField("contexts", FieldTypeNestedMessage),
			protosession.FieldSessionTokenV2BodyFinal:      NewMessageField("final", FieldTypeBool),
			protosession.FieldSessionTokenV2BodyOriginHash: NewMessageField("origin_hash", FieldTypeBytes),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protosession.FieldSessionTokenV2BodyIssuer:   UserIDScheme,
			protosession.FieldSessionTokenV2BodySubjects: SessionSubjectScheme,
			protosession.FieldSessionTokenV2BodyLifetime: TokenLifetimeScheme,
			protosession.FieldSessionTokenV2BodyContexts: SessionContextScheme,
		},
	}
	SessionTokenScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protosession.FieldSessionTokenV2Body:      NewMessageField("body", FieldTypeNestedMessage),
			protosession.FieldSessionTokenV2Signature: NewMessageField("signature", FieldTypeNestedMessage),
			protosession.FieldSessionTokenV2Origin:    NewMessageField("origin", FieldTypeNestedMessage),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protosession.FieldSessionTokenV2Body:      SessionTokenBodyScheme,
			protosession.FieldSessionTokenV2Signature: SignatureScheme,
		},
		RecursiveField: protosession.FieldSessionTokenV2Origin,
	}
)

// Session V1.
var (
	SessionV1ContextScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protosession.FieldObjectSessionContextTargetContainer: NewMessageField("container", FieldTypeNestedMessage),
			protosession.FieldObjectSessionContextTargetObjects:   NewMessageField("objects", FieldTypeNestedMessage),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protosession.FieldObjectSessionContextTargetContainer: ContainerIDScheme,
			protosession.FieldObjectSessionContextTargetObjects:   ObjectIDScheme,
		},
	}
	SessionV1ObjectContextScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protosession.FieldObjectSessionContextVerb:   NewMessageField("verb", FieldTypeEnum),
			protosession.FieldObjectSessionContextTarget: NewMessageField("target", FieldTypeNestedMessage),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protosession.FieldObjectSessionContextTarget: SessionV1ContextScheme,
		},
	}
	SessionV1ContainerContextScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protosession.FieldContainerSessionContextVerb:        NewMessageField("verb", FieldTypeEnum),
			protosession.FieldContainerSessionContextWildcard:    NewMessageField("wildcard", FieldTypeBool),
			protosession.FieldContainerSessionContextContainerID: NewMessageField("container", FieldTypeNestedMessage),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protosession.FieldContainerSessionContextContainerID: ContainerIDScheme,
		},
	}
	SessionV1TokenBodyScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protosession.FieldSessionTokenBodyID:         NewMessageField("id", FieldTypeBytes),
			protosession.FieldSessionTokenBodyOwnerID:    NewMessageField("owner", FieldTypeNestedMessage),
			protosession.FieldSessionTokenBodyLifetime:   NewMessageField("lifetime", FieldTypeNestedMessage),
			protosession.FieldSessionTokenBodySessionKey: NewMessageField("session key", FieldTypeBytes),
			protosession.FieldSessionTokenBodyObject:     NewMessageField("object context", FieldTypeNestedMessage),
			protosession.FieldSessionTokenBodyContainer:  NewMessageField("container context", FieldTypeNestedMessage),
		},
		BinaryFields: map[protowire.Number]BinaryFieldKind{
			protosession.FieldSessionTokenBodyID: BinaryFieldKindUUIDV4,
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protosession.FieldSessionTokenBodyOwnerID:   UserIDScheme,
			protosession.FieldSessionTokenBodyLifetime:  TokenLifetimeScheme,
			protosession.FieldSessionTokenBodyObject:    SessionV1ObjectContextScheme,
			protosession.FieldSessionTokenBodyContainer: SessionV1ContainerContextScheme,
		},
	}
	SessionV1TokenScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protosession.FieldSessionTokenBody:      NewMessageField("body", FieldTypeNestedMessage),
			protosession.FieldSessionTokenSignature: NewMessageField("signature", FieldTypeNestedMessage),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protosession.FieldSessionTokenBody:      SessionV1TokenBodyScheme,
			protosession.FieldSessionTokenSignature: SignatureScheme,
		},
	}
)

// ACL.
var (
	EACLFilterScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protoacl.FieldEACLRecordFilterHeaderType: NewMessageField("header type", FieldTypeEnum),
			protoacl.FieldEACLRecordFilterMatchType:  NewMessageField("match type", FieldTypeEnum),
			protoacl.FieldEACLRecordFilterKey:        NewMessageField("key", FieldTypeString),
			protoacl.FieldEACLRecordFilterValue:      NewMessageField("value", FieldTypeString),
		},
	}
	EACLTargetScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protoacl.FieldEACLRecordTargetRole: NewMessageField("role", FieldTypeEnum),
			protoacl.FieldEACLRecordTargetKeys: NewMessageField("account", FieldTypeBytes),
		},
	}
	EACLRecordScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protoacl.FieldEACLRecordOperation: NewMessageField("operation", FieldTypeEnum),
			protoacl.FieldEACLRecordAction:    NewMessageField("action", FieldTypeEnum),
			protoacl.FieldEACLRecordFilters:   NewMessageField("filter", FieldTypeNestedMessage),
			protoacl.FieldEACLRecordTargets:   NewMessageField("record", FieldTypeNestedMessage),
			protoacl.FieldEACLRecordComment:   NewMessageField("comment", FieldTypeString),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protoacl.FieldEACLRecordFilters: EACLFilterScheme,
			protoacl.FieldEACLRecordTargets: EACLTargetScheme,
		},
	}
	EACLScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protoacl.FieldEACLTableVersion:     NewMessageField("version", FieldTypeNestedMessage),
			protoacl.FieldEACLTableContainerID: NewMessageField("container ID", FieldTypeNestedMessage),
			protoacl.FieldEACLTableRecords:     NewMessageField("record", FieldTypeNestedMessage),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protoacl.FieldEACLTableVersion:     VersionScheme,
			protoacl.FieldEACLTableContainerID: ContainerIDScheme,
			protoacl.FieldEACLTableRecords:     EACLRecordScheme,
		},
	}
	BearerTokenBodyScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protoacl.FieldBearerTokenBodyEACLTable: NewMessageField("extended ACL", FieldTypeNestedMessage),
			protoacl.FieldBearerTokenBodyOwnerID:   NewMessageField("owner ID", FieldTypeNestedMessage),
			protoacl.FieldBearerTokenBodyLifetime:  NewMessageField("lifetime", FieldTypeNestedMessage),
			protoacl.FieldBearerTokenBodyIssuer:    NewMessageField("issuer", FieldTypeNestedMessage),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protoacl.FieldBearerTokenBodyEACLTable: EACLScheme,
			protoacl.FieldBearerTokenBodyOwnerID:   UserIDScheme,
			protoacl.FieldBearerTokenBodyLifetime:  TokenLifetimeScheme,
			protoacl.FieldBearerTokenBodyIssuer:    UserIDScheme,
		},
	}
	BearerTokenScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protoacl.FieldBearerTokenBody:      NewMessageField("body", FieldTypeNestedMessage),
			protoacl.FieldBearerTokenSignature: NewMessageField("signature", FieldTypeNestedMessage),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protoacl.FieldBearerTokenBody:      BearerTokenBodyScheme,
			protoacl.FieldBearerTokenSignature: SignatureScheme,
		},
	}
)

// Object.
var (
	ObjectAttributeScheme = newSimpleFieldsScheme(
		newSimpleField(protoobject.FieldAttributeKey, "key", FieldTypeString),
		newSimpleField(protoobject.FieldAttributeValue, "value", FieldTypeString),
	)
	ObjectSplitHeaderScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protoobject.FieldHeaderSplitParent:          NewMessageField("parent", FieldTypeNestedMessage),
			protoobject.FieldHeaderSplitPrevious:        NewMessageField("previous", FieldTypeNestedMessage),
			protoobject.FieldHeaderSplitParentSignature: NewMessageField("parent signature", FieldTypeNestedMessage),
			protoobject.FieldHeaderSplitParentHeader:    NewMessageField("parent header", FieldTypeNestedMessage),
			protoobject.FieldHeaderSplitChildren:        NewMessageField("children", FieldTypeNestedMessage),
			protoobject.FieldHeaderSplitSplitID:         NewMessageField("split ID", FieldTypeBytes),
			protoobject.FieldHeaderSplitFirst:           NewMessageField("first", FieldTypeNestedMessage),
		},
		BinaryFields: map[protowire.Number]BinaryFieldKind{
			protoobject.FieldHeaderSplitSplitID: BinaryFieldKindUUIDV4,
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protoobject.FieldHeaderSplitParent:          ObjectIDScheme,
			protoobject.FieldHeaderSplitPrevious:        ObjectIDScheme,
			protoobject.FieldHeaderSplitParentSignature: SignatureScheme,
			protoobject.FieldHeaderSplitChildren:        ObjectIDScheme,
			protoobject.FieldHeaderSplitFirst:           ObjectIDScheme,
		},
		NestedMessageAliases: map[protowire.Number]SchemeAlias{
			protoobject.FieldHeaderSplitParentHeader: SchemeAliasObjectHeader,
		},
	}
	ObjectECPartInfoScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protoobject.FieldECPartInfoRuleIndex: NewMessageField("rule index", FieldTypeUint32),
			protoobject.FieldECPartInfoPartIndex: NewMessageField("part index", FieldTypeUint32),
		},
	}
	ObjectHeaderScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protoobject.FieldHeaderVersion:         NewMessageField("version", FieldTypeNestedMessage),
			protoobject.FieldHeaderContainerID:     NewMessageField("container ID", FieldTypeNestedMessage),
			protoobject.FieldHeaderOwnerID:         NewMessageField("owner ID", FieldTypeNestedMessage),
			protoobject.FieldHeaderCreationEpoch:   NewMessageField("creation epoch", FieldTypeUint64),
			protoobject.FieldHeaderPayloadLength:   NewMessageField("payload length", FieldTypeUint64),
			protoobject.FieldHeaderPayloadHash:     NewMessageField("payload hash", FieldTypeNestedMessage),
			protoobject.FieldHeaderObjectType:      NewMessageField("type", FieldTypeEnum),
			protoobject.FieldHeaderHomomorphicHash: NewMessageField("homomorphic hash", FieldTypeNestedMessage),
			protoobject.FieldHeaderSessionToken:    NewMessageField("session V1 token", FieldTypeNestedMessage),
			protoobject.FieldHeaderAttributes:      NewMessageField("attribute", FieldTypeNestedMessage),
			protoobject.FieldHeaderSplit:           NewMessageField("split", FieldTypeNestedMessage),
			protoobject.FieldHeaderSessionV2:       NewMessageField("session token", FieldTypeNestedMessage),
			protoobject.FieldHeaderExpirationTime:  NewMessageField("expiration time", FieldTypeUint64),
			protoobject.FieldHeaderECPartInfo:      NewMessageField("EC part info", FieldTypeNestedMessage),
			protoobject.FieldHeaderECPartHashes:    NewMessageField("EC part hashes", FieldTypeBytes),
		},
		BinaryFields: map[protowire.Number]BinaryFieldKind{
			protoobject.FieldHeaderECPartHashes: BinaryFieldKindSHA256,
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protoobject.FieldHeaderVersion:         VersionScheme,
			protoobject.FieldHeaderContainerID:     ContainerIDScheme,
			protoobject.FieldHeaderOwnerID:         UserIDScheme,
			protoobject.FieldHeaderPayloadHash:     ChecksumScheme,
			protoobject.FieldHeaderHomomorphicHash: ChecksumScheme,
			protoobject.FieldHeaderAttributes:      ObjectAttributeScheme,
			protoobject.FieldHeaderSessionToken:    SessionV1TokenScheme,
			protoobject.FieldHeaderSplit:           ObjectSplitHeaderScheme,
			protoobject.FieldHeaderSessionV2:       SessionTokenScheme,
			protoobject.FieldHeaderECPartInfo:      ObjectECPartInfoScheme,
		},
	}
	ObjectScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protoobject.FieldObjectID:        NewMessageField("ID", FieldTypeNestedMessage),
			protoobject.FieldObjectSignature: NewMessageField("signature", FieldTypeNestedMessage),
			protoobject.FieldObjectHeader:    NewMessageField("header", FieldTypeNestedMessage),
			protoobject.FieldObjectPayload:   NewMessageField("payload", FieldTypeBytes),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protoobject.FieldObjectID:        ObjectIDScheme,
			protoobject.FieldObjectSignature: SignatureScheme,
			protoobject.FieldObjectHeader:    ObjectHeaderScheme,
		},
	}
	ObjectHeaderWithSignatureScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protoobject.FieldHeaderWithSignatureHeader:    NewMessageField("header", FieldTypeNestedMessage),
			protoobject.FieldHeaderWithSignatureSignature: NewMessageField("signature", FieldTypeNestedMessage),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protoobject.FieldHeaderWithSignatureHeader:    ObjectHeaderScheme,
			protoobject.FieldHeaderWithSignatureSignature: SignatureScheme,
		},
	}
	ObjectSplitInfoScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protoobject.FieldSplitInfoSplitID:   NewMessageField("split ID", FieldTypeBytes),
			protoobject.FieldSplitInfoLastPart:  NewMessageField("last part", FieldTypeNestedMessage),
			protoobject.FieldSplitInfoLink:      NewMessageField("link", FieldTypeNestedMessage),
			protoobject.FieldSplitInfoFirstPart: NewMessageField("first part", FieldTypeNestedMessage),
		},
		BinaryFields: map[protowire.Number]BinaryFieldKind{
			protoobject.FieldSplitInfoSplitID: BinaryFieldKindUUIDV4,
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protoobject.FieldSplitInfoLastPart:  ObjectIDScheme,
			protoobject.FieldSplitInfoLink:      ObjectIDScheme,
			protoobject.FieldSplitInfoFirstPart: ObjectIDScheme,
		},
	}
)

// Responses.
var (
	ResponseStatusDetailScheme = newSimpleFieldsScheme(
		newSimpleField(protostatus.FieldStatusDetailID, "ID", FieldTypeUint32),
		newSimpleField(protostatus.FieldStatusDetailValue, "value", FieldTypeBytes),
	)
	ResponseStatusScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protostatus.FieldStatusCode:    NewMessageField("code", FieldTypeUint32),
			protostatus.FieldStatusMessage: NewMessageField("message", FieldTypeString),
			protostatus.FieldStatusDetails: NewMessageField("details", FieldTypeNestedMessage),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protostatus.FieldStatusDetails: ResponseStatusDetailScheme,
		},
	}
	ResponseMetaHeaderScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protosession.FieldResponseMetaHeaderVersion:  NewMessageField("version", FieldTypeNestedMessage),
			protosession.FieldResponseMetaHeaderEpoch:    NewMessageField("epoch", FieldTypeUint64),
			protosession.FieldResponseMetaHeaderTTL:      NewMessageField("TTL", FieldTypeUint32),
			protosession.FieldResponseMetaHeaderXHeaders: NewMessageField("X-headers", FieldTypeNestedMessage),
			protosession.FieldResponseMetaHeaderOrigin:   NewMessageField("origin", FieldTypeNestedMessage),
			protosession.FieldResponseMetaHeaderStatus:   NewMessageField("status", FieldTypeNestedMessage),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protosession.FieldResponseMetaHeaderVersion:  VersionScheme,
			protosession.FieldResponseMetaHeaderXHeaders: ObjectAttributeScheme,
			protosession.FieldResponseMetaHeaderStatus:   ResponseStatusScheme,
		},
		RecursiveField: protosession.FieldResponseMetaHeaderOrigin,
	}
	ResponseVerificationHeaderScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protosession.FieldResponseVerificationHeaderBodySignature:   NewMessageField("body signature", FieldTypeNestedMessage),
			protosession.FieldResponseVerificationHeaderMetaSignature:   NewMessageField("meta signature", FieldTypeNestedMessage),
			protosession.FieldResponseVerificationHeaderOriginSignature: NewMessageField("origin signature", FieldTypeNestedMessage),
			protosession.FieldResponseVerificationHeaderOrigin:          NewMessageField("origin", FieldTypeNestedMessage),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protosession.FieldResponseVerificationHeaderBodySignature:   SignatureScheme,
			protosession.FieldResponseVerificationHeaderMetaSignature:   SignatureScheme,
			protosession.FieldResponseVerificationHeaderOriginSignature: SignatureScheme,
		},
		RecursiveField: protosession.FieldResponseVerificationHeaderOrigin,
	}
	ResponseScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protobuf.FieldResponseBody:               NewMessageField("body", FieldTypeNestedMessage),
			protobuf.FieldResponseMetaHeader:         NewMessageField("meta header", FieldTypeNestedMessage),
			protobuf.FieldResponseVerificationHeader: NewMessageField("verification header", FieldTypeNestedMessage),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protobuf.FieldResponseMetaHeader:         ResponseMetaHeaderScheme,
			protobuf.FieldResponseVerificationHeader: ResponseVerificationHeaderScheme,
		},
	}
	ObjectHeadResponseBodyScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protoobject.FieldHeadResponseBodyHeader:      NewMessageField("header", FieldTypeNestedMessage),
			protoobject.FieldHeadResponseBodyShortHeader: NewMessageField("short header", FieldTypeNestedMessage),
			protoobject.FieldHeadResponseBodySplitInfo:   NewMessageField("split info", FieldTypeNestedMessage),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protoobject.FieldHeadResponseBodyHeader:    ObjectHeaderWithSignatureScheme,
			protoobject.FieldHeadResponseBodySplitInfo: ObjectSplitInfoScheme,
		},
	}
	ObjectGetResponseInitScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protoobject.FieldGetResponseBodyInitObjectID:  NewMessageField("ID", FieldTypeNestedMessage),
			protoobject.FieldGetResponseBodyInitSignature: NewMessageField("signature", FieldTypeNestedMessage),
			protoobject.FieldGetResponseBodyInitHeader:    NewMessageField("header", FieldTypeNestedMessage),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protoobject.FieldGetResponseBodyInitObjectID:  ObjectIDScheme,
			protoobject.FieldGetResponseBodyInitSignature: SignatureScheme,
			protoobject.FieldGetResponseBodyInitHeader:    ObjectHeaderScheme,
		},
	}
	ObjectGetResponseBodyScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protoobject.FieldGetResponseBodyInit:      NewMessageField("init", FieldTypeNestedMessage),
			protoobject.FieldGetResponseBodyChunk:     NewMessageField("chunk", FieldTypeBytes),
			protoobject.FieldGetResponseBodySplitInfo: NewMessageField("split info", FieldTypeNestedMessage),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protoobject.FieldGetResponseBodyInit:      ObjectGetResponseInitScheme,
			protoobject.FieldGetResponseBodySplitInfo: ObjectSplitInfoScheme,
		},
	}
	ObjectGetRangeResponseBodyScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protoobject.FieldRangeResponseBodyChunk:     NewMessageField("chunk", FieldTypeBytes),
			protoobject.FieldRangeResponseBodySplitInfo: NewMessageField("split info", FieldTypeNestedMessage),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protoobject.FieldRangeResponseBodySplitInfo: ObjectSplitInfoScheme,
		},
	}
)

// Requests.
var (
	RequestMetaHeaderScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protosession.FieldRequestMetaHeaderVersion:        NewMessageField("protocol version", FieldTypeNestedMessage),
			protosession.FieldRequestMetaHeaderEpoch:          NewMessageField("epoch", FieldTypeUint64),
			protosession.FieldRequestMetaHeaderTTL:            NewMessageField("TTL", FieldTypeUint32),
			protosession.FieldRequestMetaHeaderXHeaders:       NewMessageField("X-header", FieldTypeNestedMessage),
			protosession.FieldRequestMetaHeaderSessionToken:   NewMessageField("session V1 token", FieldTypeNestedMessage),
			protosession.FieldRequestMetaHeaderBearerToken:    NewMessageField("bearer token", FieldTypeNestedMessage),
			protosession.FieldRequestMetaHeaderOrigin:         NewMessageField("origin", FieldTypeNestedMessage),
			protosession.FieldRequestMetaHeaderMagicNumber:    NewMessageField("magic number", FieldTypeUint64),
			protosession.FieldRequestMetaHeaderSessionTokenV2: NewMessageField("session V2 token", FieldTypeNestedMessage),
			protosession.FieldRequestMetaHeaderValidUntilTime: NewMessageField("valid until time", FieldTypeUint64),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protosession.FieldRequestMetaHeaderVersion:        VersionScheme,
			protosession.FieldRequestMetaHeaderXHeaders:       ObjectAttributeScheme,
			protosession.FieldRequestMetaHeaderSessionToken:   SessionV1TokenScheme,
			protosession.FieldRequestMetaHeaderBearerToken:    BearerTokenScheme,
			protosession.FieldRequestMetaHeaderSessionTokenV2: SessionTokenScheme,
		},
		RecursiveField: protosession.FieldRequestMetaHeaderOrigin,
	}
	RequestVerificationHeaderScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protosession.FieldRequestVerificationHeaderBodySignature:    NewMessageField("body signature", FieldTypeNestedMessage),
			protosession.FieldRequestVerificationHeaderMetaSignature:    NewMessageField("meta signature", FieldTypeNestedMessage),
			protosession.FieldRequestVerificationHeaderOriginSignature:  NewMessageField("origin signature", FieldTypeNestedMessage),
			protosession.FieldRequestVerificationHeaderOrigin:           NewMessageField("origin", FieldTypeNestedMessage),
			protosession.FieldRequestVerificationHeaderRequestSignature: NewMessageField("request signature", FieldTypeNestedMessage),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protosession.FieldRequestVerificationHeaderBodySignature:    SignatureScheme,
			protosession.FieldRequestVerificationHeaderMetaSignature:    SignatureScheme,
			protosession.FieldRequestVerificationHeaderOriginSignature:  SignatureScheme,
			protosession.FieldRequestVerificationHeaderRequestSignature: SignatureScheme,
		},
		RecursiveField: protosession.FieldRequestVerificationHeaderOrigin,
	}
	ObjectPutRequestInitScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protoobject.FieldPutRequestBodyInitID:                NewMessageField("ID", FieldTypeNestedMessage),
			protoobject.FieldPutRequestBodyInitSignature:         NewMessageField("signature", FieldTypeNestedMessage),
			protoobject.FieldPutRequestBodyInitHeader:            NewMessageField("header", FieldTypeNestedMessage),
			protoobject.FieldPutRequestBodyInitCopiesNumber:      NewMessageField("copies number", FieldTypeUint64),
			protoobject.FieldPutRequestBodyInitContainerRevision: NewMessageField("container revision", FieldTypeUint64),
			protoobject.FieldPutRequestBodyInitStreamId:          NewMessageField("stream ID", FieldTypeUint64),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protoobject.FieldPutRequestBodyInitID:        ObjectIDScheme,
			protoobject.FieldPutRequestBodyInitSignature: SignatureScheme,
			protoobject.FieldGetResponseBodyInitHeader:   ObjectHeaderScheme,
		},
	}
	ObjectPutRequestChunkDataScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protoobject.FieldPutRequestBodyChunkDataSequenceNumber: NewMessageField("sequence number", FieldTypeUint64),
			protoobject.FieldPutRequestBodyChunkDataStreamId:       NewMessageField("stream ID", FieldTypeUint64),
			protoobject.FieldPutRequestBodyChunkDataPayload:        NewMessageField("stream ID", FieldTypeBytes),
		},
	}
	ObjectPutRequestBodyScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protoobject.FieldPutRequestBodyInit:         NewMessageField("init", FieldTypeNestedMessage),
			protoobject.FieldPutRequestBodyChunk:        NewMessageField("chunk", FieldTypeBytes),
			protoobject.FieldPutRequestBodyPayloadChunk: NewMessageField("payload chunk", FieldTypeNestedMessage),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protoobject.FieldPutRequestBodyInit:         ObjectPutRequestInitScheme,
			protoobject.FieldPutRequestBodyPayloadChunk: ObjectPutRequestChunkDataScheme,
		},
	}
	ObjectPutRequestScheme = MessageScheme{
		Fields: map[protowire.Number]MessageField{
			protobuf.FieldResponseBody:               NewMessageField("body", FieldTypeNestedMessage),
			protobuf.FieldResponseMetaHeader:         NewMessageField("meta header", FieldTypeNestedMessage),
			protobuf.FieldResponseVerificationHeader: NewMessageField("verification header", FieldTypeNestedMessage),
		},
		NestedMessageFields: map[protowire.Number]MessageScheme{
			protobuf.FieldResponseBody:               ObjectPutRequestBodyScheme,
			protobuf.FieldResponseMetaHeader:         RequestMetaHeaderScheme,
			protobuf.FieldResponseVerificationHeader: RequestVerificationHeaderScheme,
		},
	}
)
