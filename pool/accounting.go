package pool

import (
	"context"

	"github.com/nspcc-dev/neofs-sdk-go/accounting"
	"github.com/nspcc-dev/neofs-sdk-go/client"
)

// BalanceGet requests current balance of the NeoFS account.
//
// See details in [client.Client.BalanceGet].
//
// Retried on another server if the selected one is unavailable, see [Pool].
func (p *Pool) BalanceGet(ctx context.Context, prm client.PrmBalanceGet) (accounting.Decimal, error) {
	return retryRead(ctx, p, func(c *sdkClientWrapper) (accounting.Decimal, error) {
		return c.BalanceGet(ctx, prm)
	})
}
