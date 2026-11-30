package apistatus_test

import (
	"errors"
	"fmt"
	"testing"

	apistatus "github.com/nspcc-dev/neofs-sdk-go/client/status"
	protostatus "github.com/nspcc-dev/neofs-sdk-go/proto/status"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestIncomplete_Message(t *testing.T) {
	const msg = "some message"

	var st apistatus.Incomplete

	require.Empty(t, st.Message())
	require.Empty(t, apistatus.FromError(st).Message)

	st.SetMessage(msg)

	require.Equal(t, msg, st.Message())
	require.Equal(t, msg, apistatus.FromError(st).Message)
}

func TestIncomplete_Cause(t *testing.T) {
	t.Run("round trip", func(t *testing.T) {
		var st apistatus.Incomplete
		st.SetMessage("partial placement")
		var denied apistatus.ObjectAccessDenied
		denied.WriteReason("write denied")
		st.SetCause(fmt.Errorf("remote node: %w", denied))

		wire, err := proto.Marshal(apistatus.FromError(st))
		require.NoError(t, err)
		var decoded protostatus.Status
		require.NoError(t, proto.Unmarshal(wire, &decoded))
		require.EqualValues(t, protostatus.IncompleteSuccess, decoded.Code)
		require.Len(t, decoded.Details, 1)
		require.EqualValues(t, protostatus.DetailIncompleteCause, decoded.Details[0].Id)

		err = apistatus.ToError(&decoded)
		require.ErrorIs(t, err, apistatus.ErrIncomplete)
		require.NotErrorIs(t, err, apistatus.ErrObjectAccessDenied)
		var inc *apistatus.Incomplete
		require.ErrorAs(t, err, &inc)
		require.Equal(t, "partial placement", inc.Message())
		require.ErrorIs(t, inc.Cause(), apistatus.ErrObjectAccessDenied)
		var cause *apistatus.ObjectAccessDenied
		require.ErrorAs(t, inc.Cause(), &cause)
		require.Equal(t, denied.Reason(), cause.Reason())
		require.Equal(t, apistatus.FromError(denied).Message, apistatus.FromError(cause).Message)
	})

	t.Run("replace cause", func(t *testing.T) {
		wire := &protostatus.Status{
			Code:    protostatus.IncompleteSuccess,
			Details: []*protostatus.Status_Detail{{Id: 42, Value: []byte("other detail")}},
		}
		var inc *apistatus.Incomplete
		require.ErrorAs(t, apistatus.ToError(wire), &inc)
		require.NoError(t, inc.Cause())
		inc.SetCause(apistatus.ErrObjectLocked)
		inc.SetCause(apistatus.ErrIncomplete)
		inc.SetCause(errors.New("not a status"))
		inc.SetCause(nil)
		require.ErrorIs(t, inc.Cause(), apistatus.ErrObjectLocked)
		inc.SetCause(apistatus.ErrBusy)
		require.ErrorIs(t, inc.Cause(), apistatus.ErrBusy)
		details := apistatus.FromError(inc).Details
		require.Len(t, details, 2)
		require.Equal(t, wire.Details[0], details[0])
	})

	for _, tc := range []struct {
		name  string
		value []byte
	}{
		{name: "empty"},
		{name: "malformed", value: []byte{0xff}},
		{name: "nested incomplete", value: []byte{0x08, protostatus.IncompleteSuccess}},
		{name: "other success code", value: []byte{0x08, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := apistatus.ToError(&protostatus.Status{
				Code: protostatus.IncompleteSuccess,
				Details: []*protostatus.Status_Detail{{
					Id: protostatus.DetailIncompleteCause, Value: tc.value,
				}},
			})
			require.ErrorIs(t, err, apistatus.ErrIncomplete)
			var inc *apistatus.Incomplete
			require.ErrorAs(t, err, &inc)
			require.NoError(t, inc.Cause())
		})
	}
}
