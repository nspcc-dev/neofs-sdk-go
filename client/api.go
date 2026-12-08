package client

import (
	"context"
	"fmt"
)

// unifies errors of all RPC.
func rpcErr(ctx context.Context, e error) error {
	return fmt.Errorf("rpc failure: %w", wrapCtxErr(ctx, e))
}
