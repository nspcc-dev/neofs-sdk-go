package client

import (
	"context"
	"errors"
	"fmt"
	"time"

	neofscrypto "github.com/nspcc-dev/neofs-sdk-go/crypto"
	protorefs "github.com/nspcc-dev/neofs-sdk-go/proto/refs"
	"google.golang.org/grpc/encoding"
	"google.golang.org/grpc/encoding/proto"
	"google.golang.org/grpc/mem"
)

const (
	localRequestTTL   = 1
	defaultRequestTTL = 2
)

type onlyBinarySendingCodec struct{}

func (x onlyBinarySendingCodec) Name() string {
	// may be any non-empty, conflicts are unlikely to arise
	return "neofs_binary_sender"
}

func (x onlyBinarySendingCodec) Marshal(msg any) (mem.BufferSlice, error) {
	bMsg, ok := msg.([]byte)
	if ok {
		return mem.BufferSlice{mem.SliceBuffer(bMsg)}, nil
	}

	return nil, fmt.Errorf("message is not of type %T", bMsg)
}

func (x onlyBinarySendingCodec) Unmarshal(data mem.BufferSlice, msg any) error {
	return encoding.GetCodecV2(proto.Name).Unmarshal(data, msg)
}

// Tries to make an action within given timeout canceling the context at
// expiration.
//
// Copy-pasted from https://github.com/nspcc-dev/neofs-api-go/blob/4d4eaa29436e2b1ce9bcdddd6551133c388a1cdb/rpc/grpc/init.go#L53.
// TODO: https://github.com/nspcc-dev/neofs-sdk-go/issues/640.
func dowithTimeout(ctx context.Context, timeout time.Duration, cancel context.CancelFunc, action func() error) error {
	ch := make(chan error, 1)
	go func() {
		ch <- action()
		close(ch)
	}()

	tt := time.NewTimer(timeout)

	select {
	case err := <-ch:
		return wrapCtxErr(ctx, err)
	case <-tt.C:
		cancel()
		return context.DeadlineExceeded
	}
}

func signRequestParts(signer neofscrypto.Signer, body []byte, metaHdr []byte, signedOrigin bool) ([]byte, []byte, []byte, error) {
	bodySigVal, err := signer.Sign(body)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("sign request body: %w", err)
	}
	metaHdrSigVal, err := signer.Sign(metaHdr)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("sign request meta header: %w", err)
	}
	var originVerifHdrSigVal []byte
	if signedOrigin {
		originVerifHdrSigVal, err = signer.Sign(nil)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("sign empty data: %w", err)
		}
	}
	return bodySigVal, metaHdrSigVal, originVerifHdrSigVal, nil
}

func needsOriginSig(v *protorefs.Version) bool {
	return v == nil || v.Major < 2 || (v.Major == 2 && v.Minor < 25)
}

func localFlagToTTL(local bool) uint32 {
	if local {
		return localRequestTTL
	}
	return defaultRequestTTL
}

func containerRevisionsSupported(v *protorefs.Version) bool {
	return apiVersionGE(v, 2, 27)
}

func apiVersionGE(v *protorefs.Version, mjr uint32, mnr uint32) bool {
	return v != nil && ((v.Major == mjr && v.Minor >= mnr) || v.Major > mjr)
}

func unsupportedCnrRevErr(v *protorefs.Version) error {
	const msg = "container revision was attached, but server does not support it"
	if v == nil {
		return errors.New(msg)
	}

	return fmt.Errorf(msg+" (server's version: v%d.%d)", v.Major, v.Minor)
}
