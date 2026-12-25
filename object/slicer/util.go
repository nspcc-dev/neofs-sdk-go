package slicer

import (
	"github.com/nspcc-dev/neofs-sdk-go/object"
	oid "github.com/nspcc-dev/neofs-sdk-go/object/id"
)

func extendSplitChain(chain *[]object.MeasuredObject, id oid.ID, ln uint64) {
	var el object.MeasuredObject
	el.SetObjectSize(uint32(ln))
	el.SetObjectID(id)

	*chain = append(*chain, el)
}
