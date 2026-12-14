package pool

import (
	"context"

	"github.com/nspcc-dev/neofs-sdk-go/client"
	"github.com/nspcc-dev/neofs-sdk-go/netmap"
)

// NetworkInfo requests information about the NeoFS network of which the remote server is a part.
//
// See details in [client.Client.NetworkInfo].
//
// Retried on another server if the selected one is unavailable, see [Pool].
func (p *Pool) NetworkInfo(ctx context.Context, prm client.PrmNetworkInfo) (netmap.NetworkInfo, error) {
	return retryRead(ctx, p, func(c *sdkClientWrapper) (netmap.NetworkInfo, error) {
		return c.NetworkInfo(ctx, prm)
	})
}

// NetMapSnapshot requests current network view of the remote server.
//
// See details in [client.Client.NetMapSnapshot].
//
// Retried on another server if the selected one is unavailable, see [Pool].
func (p *Pool) NetMapSnapshot(ctx context.Context, prm client.PrmNetMapSnapshot) (netmap.NetMap, error) {
	return retryRead(ctx, p, func(c *sdkClientWrapper) (netmap.NetMap, error) {
		return c.NetMapSnapshot(ctx, prm)
	})
}
