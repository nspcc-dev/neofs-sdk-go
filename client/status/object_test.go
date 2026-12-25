package apistatus_test

import (
	"testing"

	apistatus "github.com/nspcc-dev/neofs-sdk-go/client/status"
	protostatus "github.com/nspcc-dev/neofs-sdk-go/proto/status"
	"github.com/stretchr/testify/require"
)

func TestObjectAccessDenied_WriteReason(t *testing.T) {
	const reason = "any reason"

	var st apistatus.ObjectAccessDenied

	res := st.Reason()
	require.Empty(t, res)
	require.Empty(t, apistatus.FromError(st).Details)

	st.WriteReason(reason)

	res = st.Reason()
	require.Equal(t, reason, res)
	require.Len(t, apistatus.FromError(st).Details, 1)
}

func TestQuotaExceeded_Details(t *testing.T) {
	in := &protostatus.Status{
		Code:    protostatus.QuotaExceeded,
		Message: "quota",
		Details: []*protostatus.Status_Detail{
			{Id: 1, Value: []byte("first")},
			{Id: 2, Value: []byte("second")},
		},
	}

	out := apistatus.FromError(apistatus.ToError(in))

	require.Equal(t, in.GetCode(), out.GetCode())
	require.Equal(t, in.GetMessage(), out.GetMessage())
	require.Len(t, out.GetDetails(), 2)
	require.Equal(t, uint32(1), out.GetDetails()[0].GetId())
	require.Equal(t, []byte("first"), out.GetDetails()[0].GetValue())
	require.Equal(t, uint32(2), out.GetDetails()[1].GetId())
	require.Equal(t, []byte("second"), out.GetDetails()[1].GetValue())
}
