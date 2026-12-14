package object

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	oid "github.com/nspcc-dev/neofs-sdk-go/object/id"
	protoencoding "github.com/nspcc-dev/neofs-sdk-go/proto/encoding"
	protoobject "github.com/nspcc-dev/neofs-sdk-go/proto/object"
	"github.com/nspcc-dev/neofs-sdk-go/user"
	"github.com/nspcc-dev/neofs-sdk-go/version"
)

// SearchMatchType indicates match operation on specified header.
type SearchMatchType int32

const (
	MatchUnspecified SearchMatchType = iota
	MatchStringEqual
	MatchStringNotEqual
	MatchNotPresent
	MatchCommonPrefix
	MatchNumGT
	MatchNumGE
	MatchNumLT
	MatchNumLE
)

const (
	matcherStringZero         = "MATCH_TYPE_UNSPECIFIED"
	matcherStringEqual        = "STRING_EQUAL"
	matcherStringNotEqual     = "STRING_NOT_EQUAL"
	matcherStringNotPresent   = "NOT_PRESENT"
	matcherStringCommonPrefix = "COMMON_PREFIX"
	matcherStringNumGT        = "NUM_GT"
	matcherStringNumGE        = "NUM_GE"
	matcherStringNumLT        = "NUM_LT"
	matcherStringNumLE        = "NUM_LE"
)

// String implements [fmt.Stringer] with the following string mapping:
//   - [MatchStringEqual]: STRING_EQUAL
//   - [MatchStringNotEqual]: STRING_NOT_EQUAL
//   - [MatchNotPresent]: NOT_PRESENT
//   - [MatchCommonPrefix]: COMMON_PREFIX
//   - [MatchNumGT]: NUM_GT
//   - [MatchNumGE]: NUM_GE
//   - [MatchNumLT]: NUM_LT
//   - [MatchNumLE]: NUM_LE
//   - [MatchUnspecified]: MATCH_TYPE_UNSPECIFIED
//
// All other values are base-10 integers.
//
// The mapping is consistent and resilient to lib updates. At the same time,
// please note that this is not a NeoFS protocol format.
//
// String is reverse to [SearchMatchType.DecodeString].
func (m SearchMatchType) String() string {
	switch m {
	default:
		return strconv.FormatInt(int64(m), 10)
	case 0:
		return matcherStringZero
	case MatchStringEqual:
		return matcherStringEqual
	case MatchStringNotEqual:
		return matcherStringNotEqual
	case MatchNotPresent:
		return matcherStringNotPresent
	case MatchCommonPrefix:
		return matcherStringCommonPrefix
	case MatchNumGT:
		return matcherStringNumGT
	case MatchNumGE:
		return matcherStringNumGE
	case MatchNumLT:
		return matcherStringNumLT
	case MatchNumLE:
		return matcherStringNumLE
	}
}

// DecodeString parses SearchMatchType from a string representation. It is a
// reverse action to [SearchMatchType.String].
//
// Returns true if s was parsed successfully.
func (m *SearchMatchType) DecodeString(s string) bool {
	switch s {
	default:
		n, err := strconv.ParseInt(s, 10, 32)
		if err != nil {
			return false
		}
		*m = SearchMatchType(n)
	case matcherStringZero:
		*m = 0
	case matcherStringEqual:
		*m = MatchStringEqual
	case matcherStringNotEqual:
		*m = MatchStringNotEqual
	case matcherStringNotPresent:
		*m = MatchNotPresent
	case matcherStringCommonPrefix:
		*m = MatchCommonPrefix
	case matcherStringNumGT:
		*m = MatchNumGT
	case matcherStringNumGE:
		*m = MatchNumGE
	case matcherStringNumLT:
		*m = MatchNumLT
	case matcherStringNumLE:
		*m = MatchNumLE
	}
	return true
}

// SearchFilter describes a single filter record.
type SearchFilter struct {
	header string
	value  string
	op     SearchMatchType
}

// SearchFilters is type to describe a group of filters.
type SearchFilters []SearchFilter

// Various header filters.
const (
	reservedFilterPrefix         = "$Object:"
	FilterVersion                = reservedFilterPrefix + "version"
	FilterID                     = reservedFilterPrefix + "objectID"    // Deprecated.
	FilterContainerID            = reservedFilterPrefix + "containerID" // Deprecated.
	FilterOwnerID                = reservedFilterPrefix + "ownerID"
	FilterPayloadChecksum        = reservedFilterPrefix + "payloadHash"
	FilterType                   = reservedFilterPrefix + "objectType"
	FilterPayloadHomomorphicHash = reservedFilterPrefix + "homomorphicHash" // Deprecated.
	FilterParentID               = reservedFilterPrefix + "split.parent"
	FilterSplitID                = reservedFilterPrefix + "split.splitID"
	FilterFirstSplitObject       = reservedFilterPrefix + "split.first"
	FilterCreationEpoch          = reservedFilterPrefix + "creationEpoch"
	FilterExpirationTime         = reservedFilterPrefix + "expirationTime"
	FilterPayloadSize            = reservedFilterPrefix + "payloadLength"
	FilterECPartPrefix           = reservedFilterPrefix + "ecPartInfo."
	FilterECPartRuleIndex        = FilterECPartPrefix + "ruleIndex"
	FilterECPartIndex            = FilterECPartPrefix + "partIndex"
)

// Various filters to match certain object properties.
const (
	// FilterRoot filters objects that are root: objects of TypeRegular type
	// with user data that are not system-specific. In addition to such objects, the
	// system may contain service objects that do not fall under this property
	// (like split leaves, tombstones, storage groups, etc.).
	FilterRoot = reservedFilterPrefix + "ROOT"
	// FilterPhysical filters indivisible objects that are intended to be stored
	// on the physical devices of the system. In addition to such objects, the
	// system may contain so-called "virtual" objects that exist in the system in
	// disassembled form (like "huge" user object sliced into smaller ones).
	FilterPhysical = reservedFilterPrefix + "PHY"
)

func (f SearchFilter) protoMessage() *protoobject.SearchFilter {
	return &protoobject.SearchFilter{
		MatchType: protoobject.MatchType(f.Operation()),
		Key:       f.Header(),
		Value:     f.Value(),
	}
}

// Header returns filter header value.
func (f SearchFilter) Header() string {
	return f.header
}

// Value returns filter value.
func (f SearchFilter) Value() string {
	return f.value
}

// Operation returns filter operation value.
func (f SearchFilter) Operation() SearchMatchType {
	return f.op
}

// IsNonAttribute checks if SearchFilter is non-attribute: such filter is
// related to the particular property of the object instead of its attribute.
func (f SearchFilter) IsNonAttribute() bool {
	return strings.HasPrefix(f.header, reservedFilterPrefix)
}

// NewSearchFilters constructs empty filter group.
func NewSearchFilters() SearchFilters {
	return SearchFilters{}
}

func (f *SearchFilters) addFilter(op SearchMatchType, key string, val string) {
	if *f == nil {
		*f = make(SearchFilters, 0, 1)
	}

	*f = append(*f, SearchFilter{
		header: key,
		value:  val,
		op:     op,
	})
}

// AddFilter adds a filter to group by simple plain parameters.
//
// If op is numeric (like [MatchNumGT]), value must be a base-10 integer.
func (f *SearchFilters) AddFilter(key, value string, op SearchMatchType) {
	f.addFilter(op, key, value)
}

// addFlagFilters adds filters that works like flags: they don't need to have
// specific match type or value. They processed by NeoFS nodes by the fact
// of presence in search query. E.g.: FilterRoot, FilterPhysical.
func (f *SearchFilters) addFlagFilter(key string) {
	f.addFilter(MatchUnspecified, key, "")
}

// AddObjectVersionFilter adds a filter by version.
//
// The op must not be numeric (like [MatchNumGT]).
func (f *SearchFilters) AddObjectVersionFilter(op SearchMatchType, v version.Version) {
	f.addFilter(op, FilterVersion, version.EncodeToString(v))
}

// AddObjectOwnerIDFilter adds a filter by object owner id.
//
// The m must not be numeric (like [MatchNumGT]).
func (f *SearchFilters) AddObjectOwnerIDFilter(m SearchMatchType, id user.ID) {
	f.addFilter(m, FilterOwnerID, id.EncodeToString())
}

// FromProtoMessage validates m according to the NeoFS API protocol and restores
// f from it.
//
// See also [SearchFilters.ProtoMessage].
func (f *SearchFilters) FromProtoMessage(ms []*protoobject.SearchFilter) error {
	fs := make(SearchFilters, len(ms))
	for i, m := range ms {
		if m == nil {
			return fmt.Errorf("nil filter #%d", i)
		}
		if m.MatchType < 0 {
			return fmt.Errorf("invalid filter #%d: negative match type %d", i, m.MatchType)
		}
		if m.Key == "" {
			return fmt.Errorf("invalid filter #%d: missing key", i)
		}
		fs[i] = SearchFilter{
			header: m.Key,
			value:  m.Value,
			op:     SearchMatchType(m.MatchType),
		}
	}
	*f = fs
	return nil
}

// ProtoMessage converts f into message to transmit using the NeoFS API
// protocol.
//
// See also [SearchFilters.FromProtoMessage].
func (f SearchFilters) ProtoMessage() []*protoobject.SearchFilter {
	m := make([]*protoobject.SearchFilter, len(f))
	for i := range f {
		m[i] = f[i].protoMessage()
	}
	return m
}

// AddRootFilter adds filter by objects that have been created by a user explicitly.
func (f *SearchFilters) AddRootFilter() {
	f.addFlagFilter(FilterRoot)
}

// AddPhyFilter adds filter by objects that are physically stored in the system.
func (f *SearchFilters) AddPhyFilter() {
	f.addFlagFilter(FilterPhysical)
}

// AddParentIDFilter adds filter by parent identifier.
//
// The m must not be numeric (like [MatchNumGT]).
func (f *SearchFilters) AddParentIDFilter(m SearchMatchType, id oid.ID) {
	f.addFilter(m, FilterParentID, id.EncodeToString())
}

// AddSplitIDFilter adds filter by split ID.
//
// The m must not be numeric (like [MatchNumGT]).
func (f *SearchFilters) AddSplitIDFilter(m SearchMatchType, id SplitID) {
	f.addFilter(m, FilterSplitID, id.String())
}

// AddFirstSplitObjectFilter adds filter by first object ID.
//
// The m must not be numeric (like [MatchNumGT]).
func (f *SearchFilters) AddFirstSplitObjectFilter(m SearchMatchType, id oid.ID) {
	f.addFilter(m, FilterFirstSplitObject, id.String())
}

// AddTypeFilter adds filter by object type.
//
// The m must not be numeric (like [MatchNumGT]).
func (f *SearchFilters) AddTypeFilter(m SearchMatchType, typ Type) {
	f.addFilter(m, FilterType, typ.String())
}

type fj protoobject.SearchFilter

func (x *fj) MarshalJSON() ([]byte, error) {
	return protoencoding.MarshalMessageJSON((*protoobject.SearchFilter)(x))
}

// MarshalJSON encodes [SearchFilters] to protobuf JSON format.
//
// See also [SearchFilters.UnmarshalJSON].
func (f SearchFilters) MarshalJSON() ([]byte, error) {
	fjs := make([]*fj, len(f))
	for i := range f {
		fjs[i] = (*fj)(f[i].protoMessage())
	}
	return json.Marshal(fjs)
}

func (x *fj) UnmarshalJSON(b []byte) error {
	return protoencoding.UnmarshalMessageJSON(b, (*protoobject.SearchFilter)(x))
}

// UnmarshalJSON decodes [SearchFilters] from protobuf JSON format.
//
// See also [SearchFilters.MarshalJSON].
func (f *SearchFilters) UnmarshalJSON(data []byte) error {
	var j []*fj

	if err := json.Unmarshal(data, &j); err != nil {
		return err
	}

	m := make([]*protoobject.SearchFilter, len(j))
	for i := range j {
		m[i] = (*protoobject.SearchFilter)(j[i])
	}

	return f.FromProtoMessage(m)
}

// AddPayloadHashFilter adds filter by payload hash.
//
// The m must not be numeric (like [MatchNumGT]).
func (f *SearchFilters) AddPayloadHashFilter(m SearchMatchType, sum [sha256.Size]byte) {
	f.addFilter(m, FilterPayloadChecksum, hex.EncodeToString(sum[:]))
}

// AddCreationEpochFilter adds filter by creation epoch.
func (f *SearchFilters) AddCreationEpochFilter(m SearchMatchType, epoch uint64) {
	f.addFilter(m, FilterCreationEpoch, strconv.FormatUint(epoch, 10))
}

// AddExpirationTimeFilter adds filter by object expiration time.
// The time is encoded as a base-10 Unix timestamp in seconds, ignoring sub-second precision.
func (f *SearchFilters) AddExpirationTimeFilter(m SearchMatchType, expirationTime time.Time) {
	f.addFilter(m, FilterExpirationTime, strconv.FormatInt(expirationTime.Unix(), 10))
}

// AddPayloadSizeFilter adds filter by payload size.
func (f *SearchFilters) AddPayloadSizeFilter(m SearchMatchType, size uint64) {
	f.addFilter(m, FilterPayloadSize, strconv.FormatUint(size, 10))
}
