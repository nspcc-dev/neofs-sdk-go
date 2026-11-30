package apistatus

import (
	"errors"

	protostatus "github.com/nspcc-dev/neofs-sdk-go/proto/status"
	"google.golang.org/protobuf/proto"
)

var (
	// ErrIncomplete is an instance of Incomplete error status. It's
	// expected to be used for [errors.Is] and MUST NOT be changed.
	ErrIncomplete Incomplete
)

// Incomplete describes partially successful status when some work has been
// done, but the result can't be considered completely fine. [Incomplete.Cause]
// may provide the underlying failure. The client should decide whether the
// partial result is sufficient.
type Incomplete struct {
	msg string
	dts []*protostatus.Status_Detail
}

func (x Incomplete) Error() string {
	return errMessageStatus(protostatus.IncompleteSuccess, x.msg)
}

// Is implements interface for correct checking current error type with [errors.Is].
func (x Incomplete) Is(target error) bool {
	switch target.(type) {
	default:
		return errors.Is(Error, target)
	case Incomplete, *Incomplete:
		return true
	}
}

// implements local interface defined in [ToError] func.
func (x *Incomplete) fromProtoMessage(st *protostatus.Status) {
	x.msg = st.Message
	x.dts = st.Details
}

// implements local interface defined in [FromError] func.
func (x Incomplete) protoMessage() *protostatus.Status {
	return &protostatus.Status{Code: protostatus.IncompleteSuccess, Message: x.msg, Details: x.dts}
}

// SetMessage sets message describing incomplete success details.
//
// Message should be used for debug purposes only.
func (x *Incomplete) SetMessage(msg string) {
	x.msg = msg
}

// Message returns message describing incomplete success details.
//
// Message should be used for debug purposes only. By default, it is empty.
func (x Incomplete) Message() string {
	return x.msg
}

// SetCause sets the underlying NeoFS failure status, possibly wrapped.
// If err does not encode a known failure status, the cause is unchanged.
func (x *Incomplete) SetCause(err error) {
	st := encodedStatus(err)
	if st.GetCode() < protostatus.InternalServerError {
		return
	}
	b, marshalErr := proto.Marshal(st)
	if marshalErr != nil {
		return
	}

	for i := range x.dts {
		if x.dts[i].GetId() == protostatus.DetailIncompleteCause {
			x.dts[i].Value = b
			return
		}
	}
	x.dts = append(x.dts, &protostatus.Status_Detail{Id: protostatus.DetailIncompleteCause, Value: b})
}

// Cause returns the underlying failure status, or nil if the cause detail is
// absent or cannot be decoded as a failure status. The cause is not part of the
// error chain.
func (x Incomplete) Cause() error {
	for _, d := range x.dts {
		if d.GetId() != protostatus.DetailIncompleteCause {
			continue
		}

		var st protostatus.Status
		if err := proto.Unmarshal(d.GetValue(), &st); err != nil || st.Code < protostatus.InternalServerError {
			return nil
		}
		return ToError(&st)
	}
	return nil
}

// WriteIncompleteErr writes err message to Incomplete instance.
func WriteIncompleteErr(x *Incomplete, err error) {
	x.SetMessage(err.Error())
}
