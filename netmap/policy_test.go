package netmap_test

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/nspcc-dev/neofs-sdk-go/netmap"
	protonetmap "github.com/nspcc-dev/neofs-sdk-go/proto/netmap"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

const (
	anyValidBackupFactor = 153493707
)

var (
	// set by init.
	anyValidReplicaDescriptors = make([]netmap.ReplicaDescriptor, 2)
	anyValidSelectors          = make([]netmap.Selector, 2)
	anyValidFilters            = make([]netmap.Filter, 2)
)

// set by init.
var validPlacementPolicy netmap.PlacementPolicy

// corresponds to validPlacementPolicy.
var validBinPlacementPolicy = []byte{
	10, 18, 8, 178, 191, 131, 208, 9, 18, 10, 115, 101, 108, 101, 99, 116, 111, 114, 95, 48, 10, 18, 8, 154, 216, 136, 171, 1, 18, 10, 115,
	101, 108, 101, 99, 116, 111, 114, 95, 49, 16, 203, 193, 152, 73, 26, 43, 10, 10, 115, 101, 108, 101, 99, 116, 111, 114, 95, 48, 16,
	148, 185, 173, 225, 6, 24, 1, 34, 11, 97, 116, 116, 114, 105, 98, 117, 116, 101, 95, 48, 42, 8, 102, 105, 108, 116, 101, 114, 95,
	48, 26, 43, 10, 10, 115, 101, 108, 101, 99, 116, 111, 114, 95, 49, 16, 225, 160, 218, 205, 5, 24, 2, 34, 11, 97, 116, 116, 114,
	105, 98, 117, 116, 101, 95, 49, 42, 8, 102, 105, 108, 116, 101, 114, 95, 49, 34, 80, 10, 8, 102, 105, 108, 116, 101, 114, 95, 48,
	24, 8, 42, 32, 10, 10, 102, 105, 108, 116, 101, 114, 95, 48, 95, 48, 18, 7, 107, 101, 121, 95, 48, 95, 48, 24, 1, 34, 7, 118,
	97, 108, 95, 48, 95, 48, 42, 32, 10, 10, 102, 105, 108, 116, 101, 114, 95, 48, 95, 49, 18, 7, 107, 101, 121, 95, 48, 95, 49, 24,
	2, 34, 7, 118, 97, 108, 95, 48, 95, 49, 34, 196, 1, 10, 8, 102, 105, 108, 116, 101, 114, 95, 49, 24, 7, 42, 44, 10, 10, 102, 105,
	108, 116, 101, 114, 95, 49, 95, 48, 18, 7, 107, 101, 121, 95, 49, 95, 48, 24, 3, 34, 19, 49, 56, 56, 57, 52, 48, 55, 55, 48, 56,
	57, 56, 53, 48, 50, 51, 49, 49, 54, 42, 44, 10, 10, 102, 105, 108, 116, 101, 114, 95, 49, 95, 49, 18, 7, 107, 101, 121, 95, 49,
	95, 49, 24, 4, 34, 19, 49, 52, 50, 57, 50, 52, 51, 48, 57, 55, 51, 49, 53, 51, 52, 52, 56, 56, 56, 42, 44, 10, 10, 102, 105,
	108, 116, 101, 114, 95, 49, 95, 50, 18, 7, 107, 101, 121, 95, 49, 95, 50, 24, 5, 34, 19, 51, 55, 50, 50, 54, 53, 54, 48, 54, 48,
	51, 49, 55, 52, 56, 50, 51, 51, 53, 42, 44, 10, 10, 102, 105, 108, 116, 101, 114, 95, 49, 95, 51, 18, 7, 107, 101, 121, 95, 49, 95,
	51, 24, 6, 34, 19, 49, 57, 53, 48, 53, 48, 52, 57, 56, 55, 55, 48, 53, 50, 56, 52, 56, 48, 53,
	58, 27, 10, 17, 174, 171, 200, 192, 1, 129, 220, 253, 162, 8, 0, 228, 221, 167, 163, 14, 0, 16, 159, 190, 208, 152, 10, 24, 1,
}

var validJSONPlacementPolicy = `
{
 "replicas": [
  {
   "count": 2583748530,
   "selector": "selector_0"
  },
  {
   "count": 358755354,
   "selector": "selector_1"
  }
 ],
 "containerBackupFactor": 153493707,
 "selectors": [
  {
   "name": "selector_0",
   "count": 1814781076,
   "clause": "SAME",
   "attribute": "attribute_0",
   "filter": "filter_0"
  },
  {
   "name": "selector_1",
   "count": 1505136737,
   "clause": "DISTINCT",
   "attribute": "attribute_1",
   "filter": "filter_1"
  }
 ],
 "filters": [
  {
   "name": "filter_0",
   "key": "",
   "op": "AND",
   "value": "",
   "filters": [
    {
     "name": "filter_0_0",
     "key": "key_0_0",
     "op": "EQ",
     "value": "val_0_0",
     "filters": []
    },
    {
     "name": "filter_0_1",
     "key": "key_0_1",
     "op": "NE",
     "value": "val_0_1",
     "filters": []
    }
   ]
  },
  {
   "name": "filter_1",
   "key": "",
   "op": "OR",
   "value": "",
   "filters": [
    {
     "name": "filter_1_0",
     "key": "key_1_0",
     "op": "GT",
     "value": "1889407708985023116",
     "filters": []
    },
    {
     "name": "filter_1_1",
     "key": "key_1_1",
     "op": "GE",
     "value": "1429243097315344888",
     "filters": []
    },
    {
     "name": "filter_1_2",
     "key": "key_1_2",
     "op": "LT",
     "value": "3722656060317482335",
     "filters": []
    },
    {
     "name": "filter_1_3",
     "key": "key_1_3",
     "op": "LE",
     "value": "1950504987705284805",
     "filters": []
    }
   ]
  }
 ],
 "subnetId": null,
 "ecRules": [],
 "initial": {
  "replicaLimits": [403838382, 2220846593, 0, 3832147684, 0],
  "maxReplicas": 2736004895,
  "preferLocal": true
 }
}
`

func init() {
	validPlacementPolicy.SetContainerBackupFactor(anyValidBackupFactor)
	// replicas
	anyValidReplicaDescriptors[0].SetSelectorName("selector_0")
	anyValidReplicaDescriptors[0].SetNumberOfObjects(2583748530)
	anyValidReplicaDescriptors[1].SetSelectorName("selector_1")
	anyValidReplicaDescriptors[1].SetNumberOfObjects(358755354)
	validPlacementPolicy.SetReplicas(anyValidReplicaDescriptors)
	// selectors
	anyValidSelectors[0].SetName("selector_0")
	anyValidSelectors[0].SetNumberOfNodes(1814781076)
	anyValidSelectors[0].SelectSame()
	anyValidSelectors[0].SetFilterName("filter_0")
	anyValidSelectors[0].SelectByBucketAttribute("attribute_0")
	anyValidSelectors[1].SetName("selector_1")
	anyValidSelectors[1].SetNumberOfNodes(1505136737)
	anyValidSelectors[1].SelectDistinct()
	anyValidSelectors[1].SetFilterName("filter_1")
	anyValidSelectors[1].SelectByBucketAttribute("attribute_1")
	validPlacementPolicy.SetSelectors(anyValidSelectors)
	// filters
	fs := make([]netmap.Filter, 2)
	subs := make([]netmap.Filter, 2)
	subs[0].SetName("filter_0_0")
	subs[0].Equal("key_0_0", "val_0_0")
	subs[1].SetName("filter_0_1")
	subs[1].NotEqual("key_0_1", "val_0_1")
	fs[0].SetName("filter_0")
	fs[0].LogicalAND(subs...)
	subs = make([]netmap.Filter, 4)
	subs[0].SetName("filter_1_0")
	subs[0].NumericGT("key_1_0", 1889407708985023116)
	subs[1].SetName("filter_1_1")
	subs[1].NumericGE("key_1_1", 1429243097315344888)
	subs[2].SetName("filter_1_2")
	subs[2].NumericLT("key_1_2", 3722656060317482335)
	subs[3].SetName("filter_1_3")
	subs[3].NumericLE("key_1_3", 1950504987705284805)
	fs[1].SetName("filter_1")
	fs[1].LogicalOR(subs...)
	validPlacementPolicy.SetFilters(fs)
	// initial
	var ip netmap.InitialPlacementPolicy
	ip.SetReplicaLimits([]uint32{403838382, 2220846593, 0, 3832147684, 0})
	ip.SetMaxReplicas(2736004895)
	ip.SetPreferLocal(true)
	validPlacementPolicy.SetInitial(ip)
}

func TestPlacementPolicy_DecodeString(t *testing.T) {
	testCases := []string{
		`REP 1 IN X
CBF 1
SELECT 2 IN SAME Location FROM * AS X`,

		`REP 1
SELECT 2 IN City FROM Good
FILTER Country EQ RU AS FromRU
FILTER @FromRU AND Rating GT 7 AS Good`,

		`REP 7 IN SPB
SELECT 1 IN City FROM SPBSSD AS SPB
FILTER City EQ SPB AND SSD EQ true OR City EQ SPB AND Rating GE 5 AS SPBSSD`,

		`REP 1
CBF 4294967295
SELECT * FROM *`,
	}

	var p netmap.PlacementPolicy

	for _, testCase := range testCases {
		require.NoError(t, p.DecodeString(testCase), testCase)

		var b strings.Builder
		require.NoError(t, p.WriteStringTo(&b))
		require.Equal(t, testCase, b.String())
	}

	invalidTestCases := []string{
		`?REP 1`,
		`REP 1 trailing garbage`,
		`REP 1 SELECT 0`,
		`REP 1 SELECT ?`,
		"REP 1\nSELECT 1 FROM MissingFilter",
		`REP 1 IN MissingSelector`,
		"REP 1\nFILTER @Missing AND Key EQ Val AS F",
		"REP 1\nFILTER @Later AND Key EQ Val AS First\nFILTER Key EQ Val AS Later",
		"REP 1\nFILTER @Self AND Key EQ Val AS Self",
		"REP 1\nFILTER Key GT Val AS F",
		"REP 1\nSELECT * FROM *",
		`REP 9`,
	}

	for i := range invalidTestCases {
		var fresh netmap.PlacementPolicy
		require.Error(t, fresh.DecodeString(invalidTestCases[i]), "#%d", i)
	}

	t.Run("receiver with invalid policy", func(t *testing.T) {
		var inv netmap.PlacementPolicy
		var r netmap.ReplicaDescriptor
		r.SetNumberOfObjects(1)
		r.SetSelectorName("MissingSelector")
		inv.SetReplicas([]netmap.ReplicaDescriptor{r})

		require.NoError(t, inv.DecodeString("REP 1"))
		var b strings.Builder
		require.NoError(t, inv.WriteStringTo(&b))
		require.Equal(t, "REP 1", b.String())
	})

	t.Run("failed decode preserves receiver", func(t *testing.T) {
		var dst netmap.PlacementPolicy
		require.NoError(t, dst.DecodeString("REP 2"))
		orig := dst.Marshal()

		require.Error(t, dst.DecodeString("REP 1 IN MissingSelector"))
		require.Equal(t, orig, dst.Marshal())
	})

	t.Run("EC", testPolicyDecodeStringEC)
}

func TestPlacementPolicy_SetContainerBackupFactor(t *testing.T) {
	var p netmap.PlacementPolicy
	require.Zero(t, p.ContainerBackupFactor())

	p.SetContainerBackupFactor(anyValidBackupFactor)
	require.EqualValues(t, anyValidBackupFactor, p.ContainerBackupFactor())

	p.SetContainerBackupFactor(anyValidBackupFactor + 1)
	require.EqualValues(t, anyValidBackupFactor+1, p.ContainerBackupFactor())
}

func TestPlacementPolicy_SetReplicas(t *testing.T) {
	var p netmap.PlacementPolicy
	require.Empty(t, p.Replicas())
	require.Zero(t, p.NumberOfReplicas())
	require.Panics(t, func() { p.ReplicaNumberByIndex(0) })

	p.SetReplicas(anyValidReplicaDescriptors)
	require.Equal(t, anyValidReplicaDescriptors, p.Replicas())
	require.EqualValues(t, 2, p.NumberOfReplicas())
	require.EqualValues(t, 2583748530, p.ReplicaNumberByIndex(0))
	require.EqualValues(t, 358755354, p.ReplicaNumberByIndex(1))
}

func TestPlacementPolicy_SetSelectors(t *testing.T) {
	var p netmap.PlacementPolicy
	require.Empty(t, p.Selectors())

	p.SetSelectors(anyValidSelectors)
	require.Equal(t, anyValidSelectors, p.Selectors())
}

func TestPlacementPolicy_SetFilters(t *testing.T) {
	var p netmap.PlacementPolicy
	require.Empty(t, p.Filters())

	p.SetFilters(anyValidFilters)
	require.Equal(t, anyValidFilters, p.Filters())
}

func TestPlacementPolicy_SetInitialPlacementPolicy(t *testing.T) {
	var p netmap.PlacementPolicy
	require.Zero(t, p.Initial())

	var ip netmap.InitialPlacementPolicy
	ip.SetReplicaLimits([]uint32{1, 2, 3})
	ip.SetMaxReplicas(3)
	ip.SetPreferLocal(true)

	p.SetInitial(ip)
	require.Equal(t, &ip, p.Initial())
}

func TestPlacementPolicy_FromProtoMessage(t *testing.T) {
	m := &protonetmap.PlacementPolicy{
		Replicas: []*protonetmap.Replica{
			{Count: 1, Selector: "selector_0"},
			{Count: 2, Selector: "selector_1"},
		},
		ContainerBackupFactor: 1,
		Selectors: []*protonetmap.Selector{
			{Name: "selector_0", Count: 1, Clause: protonetmap.Clause_SAME, Attribute: "attribute_0", Filter: "filter_0"},
			{Name: "selector_1", Count: 2, Clause: protonetmap.Clause_DISTINCT, Attribute: "attribute_1", Filter: "filter_1"},
		},
		Filters: []*protonetmap.Filter{
			{Name: "filter_0", Op: protonetmap.Operation_AND, Filters: []*protonetmap.Filter{
				{Key: "key_0_0", Op: protonetmap.Operation_EQ, Value: "val_0_0"},
				{Key: "key_0_1", Op: protonetmap.Operation_NE, Value: "val_0_1"},
			}},
			{Name: "filter_1", Key: "", Op: protonetmap.Operation_OR, Value: "", Filters: []*protonetmap.Filter{
				{Name: "filter_0"},
				{Key: "key_1_0", Op: protonetmap.Operation_GT, Value: "1889407708985023116"},
				{Key: "key_1_1", Op: protonetmap.Operation_GE, Value: "1429243097315344888"},
				{Key: "key_1_2", Op: protonetmap.Operation_LT, Value: "3722656060317482335"},
				{Key: "key_1_3", Op: protonetmap.Operation_LE, Value: "1950504987705284805"},
			}},
		},
		EcRules: []*protonetmap.PlacementPolicy_ECRule{
			{DataPartNum: 1, ParityPartNum: 2, Selector: "", MinPartNum: 2},
			{DataPartNum: 3, ParityPartNum: 4, Selector: ""},
		},
		Initial: &protonetmap.PlacementPolicy_Initial{
			ReplicaLimits: []uint32{1, 1, 1, 0},
			MaxReplicas:   1,
			PreferLocal:   true,
		},
	}

	var val netmap.PlacementPolicy
	require.NoError(t, val.FromProtoMessage(m))
	require.EqualValues(t, 1, val.ContainerBackupFactor())
	rs := val.Replicas()
	require.Len(t, rs, 2)
	require.Equal(t, "selector_0", rs[0].SelectorName())
	require.EqualValues(t, 1, rs[0].NumberOfObjects())
	require.Equal(t, "selector_1", rs[1].SelectorName())
	require.EqualValues(t, 2, rs[1].NumberOfObjects())
	ss := val.Selectors()
	require.Len(t, ss, 2)
	require.Equal(t, "selector_0", ss[0].Name())
	require.EqualValues(t, 1, ss[0].NumberOfNodes())
	require.True(t, ss[0].IsSame())
	require.Equal(t, "filter_0", ss[0].FilterName())
	require.Equal(t, "attribute_0", ss[0].BucketAttribute())
	require.Equal(t, "selector_1", ss[1].Name())
	require.EqualValues(t, 2, ss[1].NumberOfNodes())
	require.True(t, ss[1].IsDistinct())
	require.Equal(t, "filter_1", ss[1].FilterName())
	require.Equal(t, "attribute_1", ss[1].BucketAttribute())
	fs := val.Filters()
	require.Len(t, fs, 2)
	require.Equal(t, "filter_0", fs[0].Name())
	require.Zero(t, fs[0].Key())
	require.Equal(t, netmap.FilterOpAND, fs[0].Op())
	require.Zero(t, fs[0].Value())
	subs := fs[0].SubFilters()
	require.Len(t, subs, 2)
	require.Zero(t, subs[0].Name())
	require.Equal(t, "key_0_0", subs[0].Key())
	require.Equal(t, netmap.FilterOpEQ, subs[0].Op())
	require.Equal(t, "val_0_0", subs[0].Value())
	require.Empty(t, subs[0].SubFilters())
	require.Zero(t, subs[1].Name())
	require.Equal(t, "key_0_1", subs[1].Key())
	require.Equal(t, netmap.FilterOpNE, subs[1].Op())
	require.Equal(t, "val_0_1", subs[1].Value())
	require.Empty(t, subs[1].SubFilters())
	require.Equal(t, "filter_1", fs[1].Name())
	require.Zero(t, fs[1].Key())
	require.Equal(t, netmap.FilterOpOR, fs[1].Op())
	require.Zero(t, fs[1].Value())
	subs = fs[1].SubFilters()
	require.Len(t, subs, 5)
	require.Equal(t, "filter_0", subs[0].Name())
	require.Zero(t, subs[0].Key())
	require.Zero(t, subs[0].Op())
	require.Zero(t, subs[0].Value())
	require.Empty(t, subs[0].SubFilters())
	require.Zero(t, subs[1].Name())
	require.Equal(t, "key_1_0", subs[1].Key())
	require.Equal(t, netmap.FilterOpGT, subs[1].Op())
	require.Equal(t, "1889407708985023116", subs[1].Value())
	require.Empty(t, subs[1].SubFilters())
	require.Zero(t, subs[2].Name())
	require.Equal(t, "key_1_1", subs[2].Key())
	require.Equal(t, netmap.FilterOpGE, subs[2].Op())
	require.Equal(t, "1429243097315344888", subs[2].Value())
	require.Empty(t, subs[2].SubFilters())
	require.Zero(t, subs[3].Name())
	require.Equal(t, "key_1_2", subs[3].Key())
	require.Equal(t, netmap.FilterOpLT, subs[3].Op())
	require.Equal(t, "3722656060317482335", subs[3].Value())
	require.Empty(t, subs[3].SubFilters())
	require.Zero(t, subs[4].Name())
	require.Equal(t, "key_1_3", subs[4].Key())
	require.Equal(t, netmap.FilterOpLE, subs[4].Op())
	require.Equal(t, "1950504987705284805", subs[4].Value())
	require.Empty(t, subs[4].SubFilters())
	er := val.ECRules()
	require.Len(t, er, 2)
	require.EqualValues(t, 1, er[0].DataPartNum())
	require.EqualValues(t, 2, er[0].ParityPartNum())
	require.EqualValues(t, 2, er[0].MinPartNum())
	require.Zero(t, er[0].SelectorName())
	require.EqualValues(t, 3, er[1].DataPartNum())
	require.EqualValues(t, 4, er[1].ParityPartNum())
	require.Zero(t, er[1].SelectorName())
	ip := val.Initial()
	require.NotNil(t, ip)
	require.Equal(t, []uint32{1, 1, 1, 0}, ip.ReplicaLimits())
	require.EqualValues(t, 1, ip.MaxReplicas())
	require.True(t, ip.PreferLocal())

	// reset optional fields
	m2 := proto.Clone(m).(*protonetmap.PlacementPolicy)
	m2.Selectors = nil
	m2.Filters = nil
	m2.EcRules = nil
	m2.Initial = nil
	val2 := val
	require.EqualError(t, val2.FromProtoMessage(m2), `invalid REP rule #0: missing selector "selector_0"`)

	m2 = proto.Clone(m).(*protonetmap.PlacementPolicy)
	m2.Selectors = nil
	m2.Filters = nil
	m2.Replicas = nil
	m2.Initial = nil
	val2 = val
	require.NoError(t, val2.FromProtoMessage(m2))
	require.Empty(t, val2.Selectors())
	require.Empty(t, val2.Filters())
	require.Empty(t, val2.Replicas())

	t.Run("invalid", func(t *testing.T) {
		for _, tc := range []struct {
			name, err string
			corrupt   func(*protonetmap.PlacementPolicy)
		}{
			{name: "neither replicas nor EC", err: "missing both REP and EC rules",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.Replicas, m.EcRules = nil, nil }},
			{name: "replicas/nil element", err: "nil replica #1",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.Replicas[1] = nil }},
			{name: "selectors/nil element", err: "nil selector #1",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.Selectors[1] = nil }},
			{name: "selectors/negative clause", err: "invalid selector #1: negative clause -1",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.Selectors[1].Clause = -1 }},
			{name: "filters/nil element", err: "nil filter #1",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.Filters[1] = nil }},
			{name: "filters/negative op", err: "invalid filter #1: negative op -1",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.Filters[1].Op = -1 }},
			{name: "ec/nil element", err: "nil EC rule #1",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.EcRules[1] = nil }},
			{name: "ec/zero data parts", err: "invalid EC rule #1: zero data part num",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.EcRules[1].DataPartNum = 0 }},
			{name: "ec/zero parity parts", err: "invalid EC rule #1: zero parity part num",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.EcRules[1].ParityPartNum = 0 }},
			{name: "ec/too many data parts", err: "invalid EC rule #1: more than 64 total parts",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.EcRules[1].DataPartNum = 65 }},
			{name: "ec/too many parity parts", err: "invalid EC rule #1: more than 64 total parts",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.EcRules[1].ParityPartNum = 65 }},
			{name: "ec/too many total parts", err: "invalid EC rule #1: more than 64 total parts",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.EcRules[1].DataPartNum, m.EcRules[1].ParityPartNum = 32, 33 }},
			{name: "ec/minimum below data parts", err: "invalid EC rule #1: minimum part num 2 is outside [3, 7]",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.EcRules[1].MinPartNum = 2 }},
			{name: "ec/minimum above total parts", err: "invalid EC rule #1: minimum part num 8 is outside [3, 7]",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.EcRules[1].MinPartNum = 8 }},
			{name: "replicas/too many objects", err: "invalid REP rule #0: more than 8 object replicas",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.Replicas[0].Count = 9 }},
			{name: "selectors/empty filter", err: `invalid selector #0: filter not found: ""`,
				corrupt: func(m *protonetmap.PlacementPolicy) { m.Selectors[0].Filter = "" }},
			{name: "selectors/unknown filter", err: `invalid selector #0: filter not found: "missing"`,
				corrupt: func(m *protonetmap.PlacementPolicy) { m.Selectors[0].Filter = "missing" }},
			{name: "filters/reserved name", err: "invalid filter #0: filter name is invalid: '*' is reserved",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.Filters[0].Name = "*" }},
			{name: "filters/unnamed top", err: "invalid filter #0: unnamed top-level filter",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.Filters[0].Name = "" }},
			{name: "filters/unknown sub-filter ref", err: "invalid filter #1: invalid sub-filter #0: filter not found",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.Filters[1].Filters[0].Name = "missing" }},
			{name: "filters/forward sub-filter ref", err: "invalid filter #0: invalid sub-filter #2: filter not found",
				corrupt: func(m *protonetmap.PlacementPolicy) {
					m.Filters[0].Filters = append(m.Filters[0].Filters, &protonetmap.Filter{Name: "filter_1"})
				}},
			{name: "filters/named leaf sub-filter", err: "invalid filter #0: invalid sub-filter #0: filter not found",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.Filters[0].Filters[0].Name = "filter_0_0" }},
			{name: "filters/simple with sub-filters", err: "invalid filter #0: simple filter contains sub-filters",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.Filters[0].Op = protonetmap.Operation_EQ }},
			{name: "filters/non-numeric GT", err: "invalid filter #1: invalid sub-filter #1: invalid number: 'abc'",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.Filters[1].Filters[1].Value = "abc" }},
			{name: "filters/non-numeric GE", err: "invalid filter #1: invalid sub-filter #2: invalid number: 'abc'",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.Filters[1].Filters[2].Value = "abc" }},
			{name: "filters/non-numeric LT", err: "invalid filter #1: invalid sub-filter #3: invalid number: 'abc'",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.Filters[1].Filters[3].Value = "abc" }},
			{name: "filters/non-numeric LE", err: "invalid filter #1: invalid sub-filter #4: invalid number: 'abc'",
				corrupt: func(m *protonetmap.PlacementPolicy) { m.Filters[1].Filters[4].Value = "abc" }},
			{name: "filters/op zero", err: "invalid filter #0: invalid filter operation: UNKNOWN",
				corrupt: func(m *protonetmap.PlacementPolicy) {
					m.Filters[0].Op = 0
					m.Filters[0].Filters = nil
				}},
			{name: "filters/op max int32", err: "invalid filter #0: invalid filter operation: UNKNOWN",
				corrupt: func(m *protonetmap.PlacementPolicy) {
					m.Filters[0].Op = math.MaxInt32
					m.Filters[0].Filters = nil
				}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				st := val
				m := st.ProtoMessage()
				tc.corrupt(m)
				require.EqualError(t, new(netmap.PlacementPolicy).FromProtoMessage(m), tc.err)
			})
		}
	})
}

func TestPlacementPolicy_ProtoMessage(t *testing.T) {
	var val netmap.PlacementPolicy

	// zero
	m := val.ProtoMessage()
	require.Zero(t, m.GetContainerBackupFactor())
	require.Zero(t, m.GetReplicas())
	require.Zero(t, m.GetSelectors())
	require.Zero(t, m.GetFilters())
	require.Zero(t, m.GetSubnetId()) // nolint: staticcheck // must be supported still
	require.Zero(t, m.GetInitial())

	// filled
	m = validPlacementPolicy.ProtoMessage()
	require.EqualValues(t, anyValidBackupFactor, m.GetContainerBackupFactor())

	mrs := m.GetReplicas()
	require.Len(t, mrs, 2)
	require.Equal(t, "selector_0", mrs[0].GetSelector())
	require.EqualValues(t, 2583748530, mrs[0].GetCount())
	require.Equal(t, "selector_1", mrs[1].GetSelector())
	require.EqualValues(t, 358755354, mrs[1].GetCount())

	mss := m.GetSelectors()
	require.Len(t, mss, 2)
	require.Equal(t, "selector_0", mss[0].GetName())
	require.EqualValues(t, 1814781076, mss[0].GetCount())
	require.Equal(t, protonetmap.Clause_SAME, mss[0].GetClause())
	require.Equal(t, "filter_0", mss[0].GetFilter())
	require.Equal(t, "attribute_0", mss[0].GetAttribute())
	require.Equal(t, "selector_1", mss[1].GetName())
	require.EqualValues(t, 1505136737, mss[1].GetCount())
	require.Equal(t, protonetmap.Clause_DISTINCT, mss[1].GetClause())
	require.Equal(t, "filter_1", mss[1].GetFilter())
	require.Equal(t, "attribute_1", mss[1].GetAttribute())

	mfs := m.GetFilters()
	require.Len(t, mfs, 2)
	// filter#0
	require.Equal(t, "filter_0", mfs[0].GetName())
	require.Zero(t, mfs[0].GetKey())
	require.Equal(t, protonetmap.Operation_AND, mfs[0].GetOp())
	require.Zero(t, mfs[0].GetValue())
	msubs := mfs[0].GetFilters()
	require.Len(t, msubs, 2)
	// sub#0
	require.Equal(t, "filter_0_0", msubs[0].GetName())
	require.Equal(t, "key_0_0", msubs[0].GetKey())
	require.Equal(t, protonetmap.Operation_EQ, msubs[0].GetOp())
	require.Equal(t, "val_0_0", msubs[0].GetValue())
	require.Zero(t, msubs[0].GetFilters())
	// sub#1
	require.Equal(t, "filter_0_1", msubs[1].GetName())
	require.Equal(t, "key_0_1", msubs[1].GetKey())
	require.Equal(t, protonetmap.Operation_NE, msubs[1].GetOp())
	require.Equal(t, "val_0_1", msubs[1].GetValue())
	require.Zero(t, msubs[1].GetFilters())
	// filter#1
	require.Equal(t, "filter_1", mfs[1].GetName())
	require.Zero(t, mfs[1].GetKey())
	require.Equal(t, protonetmap.Operation_OR, mfs[1].GetOp())
	require.Zero(t, mfs[1].GetValue())
	msubs = mfs[1].GetFilters()
	require.Len(t, msubs, 4)
	// sub#0
	require.Equal(t, "filter_1_0", msubs[0].GetName())
	require.Equal(t, "key_1_0", msubs[0].GetKey())
	require.Equal(t, protonetmap.Operation_GT, msubs[0].GetOp())
	require.Equal(t, "1889407708985023116", msubs[0].GetValue())
	require.Zero(t, msubs[0].GetFilters())
	// sub#1
	require.Equal(t, "filter_1_1", msubs[1].GetName())
	require.Equal(t, "key_1_1", msubs[1].GetKey())
	require.Equal(t, protonetmap.Operation_GE, msubs[1].GetOp())
	require.Equal(t, "1429243097315344888", msubs[1].GetValue())
	require.Zero(t, msubs[1].GetFilters())
	// sub#2
	require.Equal(t, "filter_1_2", msubs[2].GetName())
	require.Equal(t, "key_1_2", msubs[2].GetKey())
	require.Equal(t, protonetmap.Operation_LT, msubs[2].GetOp())
	require.Equal(t, "3722656060317482335", msubs[2].GetValue())
	require.Zero(t, msubs[2].GetFilters())
	// sub#3
	require.Equal(t, "filter_1_3", msubs[3].GetName())
	require.Equal(t, "key_1_3", msubs[3].GetKey())
	require.Equal(t, protonetmap.Operation_LE, msubs[3].GetOp())
	require.Equal(t, "1950504987705284805", msubs[3].GetValue())
	require.Zero(t, msubs[3].GetFilters())

	t.Run("EC", testPolicyProtoMessageEC)
}

func TestPlacementPolicy_Marshal(t *testing.T) {
	require.Equal(t, validBinPlacementPolicy, validPlacementPolicy.Marshal())

	t.Run("EC", testPolicyMarshalEC)
}

func TestPlacementPolicy_Unmarshal(t *testing.T) {
	t.Run("invalid", func(t *testing.T) {
		t.Run("protobuf", func(t *testing.T) {
			err := new(netmap.PlacementPolicy).Unmarshal([]byte("Hello, world!"))
			require.ErrorContains(t, err, "proto")
			require.ErrorContains(t, err, "cannot parse invalid wire-format data")
		})
	})

	var val netmap.PlacementPolicy
	// zero
	require.NoError(t, val.Unmarshal(nil))
	require.Empty(t, val.ContainerBackupFactor())
	require.Empty(t, val.Replicas())
	require.Empty(t, val.Selectors())
	require.Empty(t, val.Filters())
	require.Empty(t, val.ECRules())

	// semantically invalid
	require.EqualError(t, val.Unmarshal(validBinPlacementPolicy), "invalid REP rule #0: more than 8 object replicas")

	t.Run("EC", testPolicyUnmarshalEC)
}

func TestPlacementPolicy_MarshalJSON(t *testing.T) {
	b, err := json.MarshalIndent(validPlacementPolicy, "", " ")
	require.NoError(t, err)
	require.JSONEq(t, validJSONPlacementPolicy, string(b))

	t.Run("EC", testPolicyMarshalJSONEC)
}

func TestPlacementPolicy_UnmarshalJSON(t *testing.T) {
	t.Run("invalid", func(t *testing.T) {
		t.Run("JSON", func(t *testing.T) {
			err := new(netmap.PlacementPolicy).UnmarshalJSON([]byte("Hello, world!"))
			require.ErrorContains(t, err, "proto")
			require.ErrorContains(t, err, "syntax error")
		})
	})

	var val netmap.PlacementPolicy
	// zero
	require.NoError(t, val.UnmarshalJSON([]byte("{}")))
	require.Zero(t, val.ContainerBackupFactor())
	require.Empty(t, val.Replicas())
	require.Empty(t, val.Selectors())
	require.Empty(t, val.Replicas())
	require.Zero(t, val.ECRules())

	// semantically invalid
	require.EqualError(t, val.UnmarshalJSON([]byte(validJSONPlacementPolicy)), "invalid REP rule #0: more than 8 object replicas")

	t.Run("EC", testPolicyUnmarshalJSONEC)
}

func TestPlacementPolicy_Verify(t *testing.T) {
	var policy netmap.PlacementPolicy
	require.NoError(t, policy.Verify())

	validRs, validSs := make([]netmap.ReplicaDescriptor, 2), make([]netmap.Selector, 2)
	validRs[0].SetSelectorName("SEL1")
	validSs[0].SetName("SEL1")
	validSs[0].SetFilterName("*")
	validRs[1].SetSelectorName("SEL2")
	validSs[1].SetName("SEL2")
	validSs[1].SetFilterName("*")
	validSs[0].SetNumberOfNodes(7)
	validRs[0].SetNumberOfObjects(7)
	validSs[1].SetNumberOfNodes(8)
	validRs[1].SetNumberOfObjects(8)

	var validInitial netmap.InitialPlacementPolicy
	validInitial.SetReplicaLimits([]uint32{1, 1})
	validInitial.SetMaxReplicas(1)
	validInitial.SetPreferLocal(true)

	policy.SetReplicas(validRs)
	policy.SetSelectors(validSs)
	policy.SetInitial(validInitial)
	require.NoError(t, policy.Verify())

	t.Run("too many node sets", func(t *testing.T) {
		policy.SetReplicas(make([]netmap.ReplicaDescriptor, 257))
		require.EqualError(t, policy.Verify(), "more than 256 REP rules")
	})
	t.Run("too many object replicas", func(t *testing.T) {
		rs := slices.Clone(validRs)
		rs[1].SetNumberOfObjects(9)
		policy.SetReplicas(rs)
		require.EqualError(t, policy.Verify(), "invalid REP rule #1: more than 8 object replicas")
		policy.SetReplicas(validRs)
	})
	t.Run("missing selector", func(t *testing.T) {
		ss := slices.Clone(validSs)
		ss[1].SetName("SEL3")
		policy.SetSelectors(ss)
		require.EqualError(t, policy.Verify(), `invalid REP rule #1: missing selector "SEL2"`)
		policy.SetSelectors(validSs)
	})
	t.Run("too many nodes in set", func(t *testing.T) {
		t.Run("with selectors", func(t *testing.T) {
			test := func(t *testing.T, sn, bf uint32) {
				ss := slices.Clone(validSs)
				ss[1].SetNumberOfNodes(sn)
				policy.SetContainerBackupFactor(bf)
				policy.SetSelectors(ss)
				require.EqualError(t, policy.Verify(), `invalid REP rule #1: more than 64 nodes`)
			}
			t.Run("default BF", func(t *testing.T) { test(t, 22, 0) })
			t.Run("BF=1", func(t *testing.T) { test(t, 65, 1) })
			t.Run("BF=5", func(t *testing.T) { test(t, 13, 5) })
		})
		rs := make([]netmap.ReplicaDescriptor, 2)
		rs[0].SetNumberOfObjects(4)
		rs[1].SetNumberOfObjects(5)
		policy.SetContainerBackupFactor(13)
		policy.SetReplicas(rs)
		policy.SetSelectors(nil)
		require.EqualError(t, policy.Verify(), `invalid REP rule #1: more than 64 nodes`)
	})
	t.Run("too many nodes in total", func(t *testing.T) {
		test := func(t *testing.T, bf uint32, rs []netmap.ReplicaDescriptor, ss []netmap.Selector) {
			policy.SetContainerBackupFactor(bf)
			policy.SetReplicas(rs)
			policy.SetSelectors(ss)
			require.EqualError(t, policy.Verify(), "more than 512 nodes in total")
		}
		t.Run("with selectors", func(t *testing.T) {
			t.Run("default BF", func(t *testing.T) {
				t.Run("one node in set", func(t *testing.T) {
					rs, ss := make([]netmap.ReplicaDescriptor, 171), make([]netmap.Selector, 171)
					for i := range rs {
						sName := "SEL" + strconv.Itoa(i)
						rs[i].SetSelectorName(sName)
						ss[i].SetName(sName)
						ss[i].SetFilterName("*")
						rs[i].SetNumberOfObjects(1)
						ss[i].SetNumberOfNodes(1)
					}
					test(t, 0, rs, ss)
				})
				t.Run("max nodes in set", func(t *testing.T) {
					rs, ss := make([]netmap.ReplicaDescriptor, 9), make([]netmap.Selector, 9)
					for i := range rs {
						sName := "SEL" + strconv.Itoa(i)
						rs[i].SetSelectorName(sName)
						ss[i].SetName(sName)
						ss[i].SetFilterName("*")
						rs[i].SetNumberOfObjects(1)
						ss[i].SetNumberOfNodes(21)
					}
					ss[2].SetNumberOfNodes(3)
					test(t, 0, rs, ss)
				})
			})
			t.Run("BF=1", func(t *testing.T) {
				rs, ss := make([]netmap.ReplicaDescriptor, 65), make([]netmap.Selector, 65)
				for i := range rs {
					sName := "SEL" + strconv.Itoa(i)
					rs[i].SetSelectorName(sName)
					ss[i].SetName(sName)
					ss[i].SetFilterName("*")
					rs[i].SetNumberOfObjects(1)
					ss[i].SetNumberOfNodes(8)
				}
				ss[64].SetNumberOfNodes(1)
				test(t, 1, rs, ss)
			})
			t.Run("big BF", func(t *testing.T) {
				rs, ss := make([]netmap.ReplicaDescriptor, 9), make([]netmap.Selector, 9)
				for i := range rs {
					sName := "SEL" + strconv.Itoa(i)
					rs[i].SetSelectorName(sName)
					ss[i].SetName(sName)
					ss[i].SetFilterName("*")
					rs[i].SetNumberOfObjects(1)
					ss[i].SetNumberOfNodes(1)
				}
				test(t, 64, rs, ss)
			})
		})
		rs := make([]netmap.ReplicaDescriptor, 22)
		for i := range rs {
			rs[i].SetNumberOfObjects(8)
		}
		rs[21].SetNumberOfObjects(3)
		test(t, 0, rs, nil)
	})

	t.Run("EC", testPolicyVerifyEC)

	t.Run("filters and selectors", func(t *testing.T) {
		newBase := func() netmap.PlacementPolicy {
			var p netmap.PlacementPolicy
			var r netmap.ReplicaDescriptor
			r.SetNumberOfObjects(1)
			r.SetSelectorName("S")
			var s netmap.Selector
			s.SetName("S")
			s.SetNumberOfNodes(1)
			s.SetFilterName("F")
			var f netmap.Filter
			f.SetName("F")
			f.Equal("k", "v")
			p.SetReplicas([]netmap.ReplicaDescriptor{r})
			p.SetSelectors([]netmap.Selector{s})
			p.SetFilters([]netmap.Filter{f})
			return p
		}

		for _, tc := range []struct {
			name string
			err  string
			mod  func(*netmap.PlacementPolicy)
		}{
			{
				name: "selector empty filter",
				err:  `invalid selector #0: filter not found: ""`,
				mod: func(p *netmap.PlacementPolicy) {
					ss := p.Selectors()
					ss[0].SetFilterName("")
					p.SetSelectors(ss)
				},
			},
			{
				name: "selector unknown filter",
				err:  `invalid selector #0: filter not found: "Missing"`,
				mod: func(p *netmap.PlacementPolicy) {
					ss := p.Selectors()
					ss[0].SetFilterName("Missing")
					p.SetSelectors(ss)
				},
			},
			{
				name: "reserved filter name",
				err:  "invalid filter #0: filter name is invalid: '*' is reserved",
				mod: func(p *netmap.PlacementPolicy) {
					var f netmap.Filter
					f.SetName("*")
					f.Equal("k", "v")
					p.SetFilters([]netmap.Filter{f})
				},
			},
			{
				name: "unnamed top-level filter",
				err:  "invalid filter #0: unnamed top-level filter",
				mod: func(p *netmap.PlacementPolicy) {
					var f netmap.Filter
					f.Equal("k", "v")
					p.SetFilters([]netmap.Filter{f})
				},
			},
			{
				name: "unknown sub-filter ref",
				err:  "invalid filter #0: invalid sub-filter #0: filter not found",
				mod: func(p *netmap.PlacementPolicy) {
					var ref netmap.Filter
					ref.SetName("Missing")
					var f netmap.Filter
					f.SetName("F")
					f.LogicalAND(ref)
					p.SetFilters([]netmap.Filter{f})
				},
			},
			{
				name: "forward sub-filter ref",
				err:  "invalid filter #0: invalid sub-filter #0: filter not found",
				mod: func(p *netmap.PlacementPolicy) {
					var ref netmap.Filter
					ref.SetName("Later")
					var first, later netmap.Filter
					first.SetName("F")
					first.LogicalAND(ref)
					later.SetName("Later")
					later.Equal("k", "v")
					p.SetFilters([]netmap.Filter{first, later})
				},
			},
			{
				name: "named leaf sub-filter",
				err:  "invalid filter #0: invalid sub-filter #0: filter not found",
				mod: func(p *netmap.PlacementPolicy) {
					var leaf netmap.Filter
					leaf.SetName("leaf")
					leaf.Equal("k", "v")
					var f netmap.Filter
					f.SetName("F")
					f.LogicalAND(leaf)
					p.SetFilters([]netmap.Filter{f})
				},
			},
			{
				name: "simple filter with sub-filters",
				err:  "invalid filter #0: simple filter contains sub-filters",
				mod: func(p *netmap.PlacementPolicy) {
					var leaf, f netmap.Filter
					leaf.Equal("k", "v")
					f.SetName("F")
					f.LogicalAND(leaf)
					f.Equal("k", "v")
					p.SetFilters([]netmap.Filter{f})
				},
			},
			{
				name: "non-numeric GT",
				err:  "invalid filter #0: invalid number: '-1'",
				mod: func(p *netmap.PlacementPolicy) {
					var f netmap.Filter
					f.SetName("F")
					f.NumericGT("k", -1)
					p.SetFilters([]netmap.Filter{f})
				},
			},
			{
				name: "non-numeric GE",
				err:  "invalid filter #0: invalid number: '-1'",
				mod: func(p *netmap.PlacementPolicy) {
					var f netmap.Filter
					f.SetName("F")
					f.NumericGE("k", -1)
					p.SetFilters([]netmap.Filter{f})
				},
			},
			{
				name: "non-numeric LT",
				err:  "invalid filter #0: invalid number: '-1'",
				mod: func(p *netmap.PlacementPolicy) {
					var f netmap.Filter
					f.SetName("F")
					f.NumericLT("k", -1)
					p.SetFilters([]netmap.Filter{f})
				},
			},
			{
				name: "non-numeric LE",
				err:  "invalid filter #0: invalid number: '-1'",
				mod: func(p *netmap.PlacementPolicy) {
					var f netmap.Filter
					f.SetName("F")
					f.NumericLE("k", -1)
					p.SetFilters([]netmap.Filter{f})
				},
			},
			{
				name: "unsupported op zero",
				err:  "invalid filter #0: invalid filter operation: UNKNOWN",
				mod: func(p *netmap.PlacementPolicy) {
					var f netmap.Filter
					f.SetName("F")
					p.SetFilters([]netmap.Filter{f})
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				p := newBase()
				require.NoError(t, p.Verify())
				tc.mod(&p)
				require.EqualError(t, p.Verify(), tc.err)
			})
		}
	})

	t.Run("initial", func(t *testing.T) {
		assertError := func(t *testing.T, p netmap.PlacementPolicy, err string) {
			require.EqualError(t, p.Verify(), "invalid initial: "+err)
		}

		t.Run("zero", func(t *testing.T) {
			var p netmap.PlacementPolicy

			var ip netmap.InitialPlacementPolicy
			p.SetInitial(ip)

			assertError(t, p, "missing both ReplicaLimits and MaxReplicas")
		})
		t.Run("repeats main", func(t *testing.T) {
			var p netmap.PlacementPolicy

			repRules := make([]netmap.ReplicaDescriptor, 3)
			for i := range repRules {
				repRules[i].SetNumberOfObjects(uint32(i + 1))
			}
			p.SetReplicas(repRules)

			ecRules := make([]netmap.ECRule, 4)
			for i := range ecRules {
				ecRules[i] = netmap.NewECRule(uint32(i+1), uint32(i+2))
			}
			p.SetECRules(ecRules)

			repLimits := make([]uint32, len(repRules)+len(ecRules))
			for i := range repRules {
				repLimits[i] = repRules[i].NumberOfObjects()
			}
			for i := len(repRules); i < len(repLimits); i++ {
				repLimits[i] = 1
			}

			var ip netmap.InitialPlacementPolicy
			ip.SetReplicaLimits(repLimits)
			p.SetInitial(ip)

			assertError(t, p, "does not differ from main policy")
		})
		t.Run("replica limits", func(t *testing.T) {
			t.Run("wrong len", func(t *testing.T) {
				repRules := make([]netmap.ReplicaDescriptor, 3)
				repRules[0].SetNumberOfObjects(1)
				repRules[1].SetNumberOfObjects(2)
				repRules[2].SetNumberOfObjects(3)

				var p netmap.PlacementPolicy
				p.SetReplicas(repRules)
				p.SetECRules([]netmap.ECRule{netmap.NewECRule(1, 2), netmap.NewECRule(3, 4)})

				var ip netmap.InitialPlacementPolicy
				ip.SetReplicaLimits([]uint32{1, 2, 3, 1})
				p.SetInitial(ip)

				assertError(t, p, "ReplicaLimits has len 4 while main policy has 3 REP and 2 EC rules")

				ip.SetReplicaLimits([]uint32{1, 2, 3, 1, 1, 1})
				p.SetInitial(ip)

				assertError(t, p, "ReplicaLimits has len 6 while main policy has 3 REP and 2 EC rules")
			})
			t.Run("all zeros", func(t *testing.T) {
				repRules := make([]netmap.ReplicaDescriptor, 3)
				repRules[0].SetNumberOfObjects(1)
				repRules[1].SetNumberOfObjects(2)
				repRules[2].SetNumberOfObjects(3)

				var p netmap.PlacementPolicy
				p.SetReplicas(repRules)

				ecRules := make([]netmap.ECRule, 4)
				for i := range ecRules {
					ecRules[i] = netmap.NewECRule(uint32(i+1), uint32(i+2))
				}
				p.SetECRules(ecRules)

				var ip netmap.InitialPlacementPolicy
				ip.SetReplicaLimits(make([]uint32, len(p.Replicas())+len(p.ECRules())))
				p.SetInitial(ip)

				assertError(t, p, "ReplicaLimits is all zeros")
			})
			t.Run("REP rule overflow", func(t *testing.T) {
				var p netmap.PlacementPolicy

				repRules := make([]netmap.ReplicaDescriptor, 2)
				repRules[0].SetNumberOfObjects(1)
				repRules[1].SetNumberOfObjects(7)
				p.SetReplicas(repRules)

				var ip netmap.InitialPlacementPolicy
				ip.SetReplicaLimits([]uint32{0, 8})
				p.SetInitial(ip)

				assertError(t, p, "invalid ReplicaLimits element #1: value 8 overflows main REP rule 7")
			})
			t.Run("EC rule overflow", func(t *testing.T) {
				var p netmap.PlacementPolicy
				p.SetReplicas(nil)
				p.SetECRules([]netmap.ECRule{netmap.NewECRule(1, 2), netmap.NewECRule(3, 4)})

				var ip netmap.InitialPlacementPolicy
				ip.SetReplicaLimits([]uint32{1, 2})
				p.SetInitial(ip)

				assertError(t, p, "invalid ReplicaLimits element #1: EC limit is neither 0 nor 1")
			})
		})
		t.Run("max replicas", func(t *testing.T) {
			t.Run("overflow", func(t *testing.T) {
				var p netmap.PlacementPolicy

				repRules := make([]netmap.ReplicaDescriptor, 3)
				for i := range repRules {
					repRules[i].SetNumberOfObjects(uint32(i + 1))
				}
				p.SetReplicas(repRules)

				ecRules := make([]netmap.ECRule, 3)
				for i := range ecRules {
					ecRules[i] = netmap.NewECRule(1, 2)
				}
				p.SetECRules(ecRules)

				t.Run("with replica limits", func(t *testing.T) {
					var ip netmap.InitialPlacementPolicy
					ip.SetReplicaLimits([]uint32{1, 0, 1, 0, 1, 0})
					ip.SetMaxReplicas(4)
					p.SetInitial(ip)

					assertError(t, p, "MaxReplicas 4 overflows sum limit 3")
				})

				var ip netmap.InitialPlacementPolicy
				ip.SetMaxReplicas(10)
				p.SetInitial(ip)

				assertError(t, p, "MaxReplicas 10 overflows sum limit 9")
			})
		})
		t.Run("prefer local", func(t *testing.T) {
			var p netmap.PlacementPolicy

			repRules := make([]netmap.ReplicaDescriptor, 2)
			repRules[0].SetNumberOfObjects(2)
			repRules[1].SetNumberOfObjects(2)
			p.SetReplicas(repRules)

			repLimits := make([]uint32, 2)
			repLimits[0] = 1

			var ip netmap.InitialPlacementPolicy
			ip.SetReplicaLimits(repLimits)
			ip.SetPreferLocal(true)
			p.SetInitial(ip)

			assertError(t, p, "PreferLocal is set without MaxReplicas")
		})
	})
}

func TestInitialPlacementPolicy_SetReplicaLimits(t *testing.T) {
	var ip netmap.InitialPlacementPolicy
	require.Zero(t, ip.ReplicaLimits())

	val := []uint32{1, 2, 0, 3}
	ip.SetReplicaLimits(val)
	require.Equal(t, val, ip.ReplicaLimits())
}

func TestInitialPlacementPolicy_SetMaxReplicas(t *testing.T) {
	var ip netmap.InitialPlacementPolicy
	require.Zero(t, ip.MaxReplicas())

	const val = 42
	ip.SetMaxReplicas(val)
	require.EqualValues(t, val, ip.MaxReplicas())
}

func TestInitialPlacementPolicy_SetPreferLocal(t *testing.T) {
	var ip netmap.InitialPlacementPolicy
	require.Zero(t, ip.PreferLocal())

	ip.SetPreferLocal(true)
	require.True(t, ip.PreferLocal())
}
