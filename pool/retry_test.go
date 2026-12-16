package pool

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/nspcc-dev/neofs-sdk-go/client"
	apistatus "github.com/nspcc-dev/neofs-sdk-go/client/status"
	cid "github.com/nspcc-dev/neofs-sdk-go/container/id"
	neofscrypto "github.com/nspcc-dev/neofs-sdk-go/crypto"
	neofscryptotest "github.com/nspcc-dev/neofs-sdk-go/crypto/test"
	oid "github.com/nspcc-dev/neofs-sdk-go/object/id"
	protonetmap "github.com/nspcc-dev/neofs-sdk-go/proto/netmap"
	usertest "github.com/nspcc-dev/neofs-sdk-go/user/test"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// errNodeUnavailable is what client returns when the server refuses connections.
var errNodeUnavailable = fmt.Errorf("rpc failure: %w", status.Error(codes.Unavailable, "connection refused"))

// newMockPool creates dialed Pool of mocked clients, groups are node counts
// per priority group.
func newMockPool(ctx context.Context, t testing.TB, groups ...int) (*Pool, [][]*mockClient) {
	var nodes []NodeParam
	clients := make([][]*mockClient, len(groups))
	byAddr := make(map[string]*mockClient)
	for i, n := range groups {
		for range n {
			addr := anyValidPeerAddress(uint(len(nodes)))
			c := newMockClient(addr, neofscryptotest.Signer())
			// keep failing nodes in rotation
			c.setThreshold(1 << 20)
			clients[i] = append(clients[i], c)
			byAddr[addr] = c
			nodes = append(nodes, NodeParam{priority: i + 1, address: addr, weight: 1})
		}
	}

	opts := InitParameters{
		signer:                  usertest.User().RFC6979,
		clientRebalanceInterval: time.Hour,
		nodeParams:              nodes,
	}
	opts.setClientBuilder(func(addr string) (internalClient, error) { return byAddr[addr], nil })

	p, err := NewPool(opts)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(ctx)
	require.NoError(t, p.Dial(ctx))
	t.Cleanup(func() {
		cancel()
		<-p.closedCh
	})

	return p, clients
}

func setOpErr(c *mockClient, err error) {
	c.errOnGetObject = err
	c.errOnRead = err
	c.errOnDeleteObject = err
}

func opCalls(clients []*mockClient) (total, maxPerNode uint32) {
	for _, c := range clients {
		n := c.calls.Load()
		total += n
		maxPerNode = max(maxPerNode, n)
	}
	return
}

func TestPool_RetryRead(t *testing.T) {
	usr := usertest.User()
	ctx := t.Context()

	ops := map[string]func(context.Context, *Pool) error{
		"object head": func(ctx context.Context, p *Pool) error {
			_, err := p.ObjectHead(ctx, cid.ID{}, oid.ID{}, usr, client.PrmObjectHead{})
			return err
		},
		"object get": func(ctx context.Context, p *Pool) error {
			_, _, err := p.ObjectGetInit(ctx, cid.ID{}, oid.ID{}, usr, client.PrmObjectGet{})
			return err
		},
		"object search": func(ctx context.Context, p *Pool) error {
			items, cursor, err := p.SearchObjects(ctx, cid.ID{}, nil, nil, "", usr, client.SearchObjectsOptions{})
			if err == nil {
				require.Equal(t, mockSearchItems, items)
				require.Equal(t, mockSearchCursor, cursor)
			}
			return err
		},
		"container get": func(ctx context.Context, p *Pool) error {
			_, err := p.ContainerGet(ctx, cid.ID{}, client.PrmContainerGet{})
			return err
		},
		"container list": func(ctx context.Context, p *Pool) error {
			_, err := p.ContainerList(ctx, usr.ID, client.PrmContainerList{})
			return err
		},
		"container eACL": func(ctx context.Context, p *Pool) error {
			_, err := p.ContainerEACL(ctx, cid.ID{}, client.PrmContainerEACL{})
			return err
		},
		"network info": func(ctx context.Context, p *Pool) error {
			_, err := p.NetworkInfo(ctx, client.PrmNetworkInfo{})
			return err
		},
		"netmap snapshot": func(ctx context.Context, p *Pool) error {
			_, err := p.NetMapSnapshot(ctx, client.PrmNetMapSnapshot{})
			return err
		},
		"balance get": func(ctx context.Context, p *Pool) error {
			_, err := p.BalanceGet(ctx, client.PrmBalanceGet{})
			return err
		},
	}

	for name, op := range ops {
		t.Run(name, func(t *testing.T) {
			t.Run("another node is used", func(t *testing.T) {
				p, clients := newMockPool(ctx, t, 2)
				setOpErr(clients[0][0], errNodeUnavailable)

				const n = 100
				for range n {
					require.NoError(t, op(ctx, p))
				}

				_, bad := opCalls(clients[0][:1])
				require.Positive(t, bad)
				require.LessOrEqual(t, bad, uint32(n))
				_, good := opCalls(clients[0][1:])
				require.EqualValues(t, n, good)
			})

			t.Run("lower priority node is used", func(t *testing.T) {
				p, clients := newMockPool(ctx, t, 1, 1)
				setOpErr(clients[0][0], errNodeUnavailable)

				require.NoError(t, op(ctx, p))

				total, _ := opCalls(clients[0])
				require.EqualValues(t, 1, total)
				total, _ = opCalls(clients[1])
				require.EqualValues(t, 1, total)
			})

			t.Run("all nodes are unavailable", func(t *testing.T) {
				for _, nodes := range []int{2, readAttempts, readAttempts + 2} {
					p, clients := newMockPool(ctx, t, nodes)
					for _, c := range clients[0] {
						setOpErr(c, errNodeUnavailable)
					}

					require.ErrorIs(t, op(ctx, p), errNodeUnavailable)

					total, maxPerNode := opCalls(clients[0])
					require.EqualValues(t, min(nodes, readAttempts), total)
					require.EqualValues(t, 1, maxPerNode)
				}
			})

			for name, tc := range map[string]struct {
				doneCtx bool
				err     error
			}{
				"API status":   {err: apistatus.ErrObjectNotFound},
				"timeout":      {err: fmt.Errorf("rpc failure: %w", status.Error(codes.DeadlineExceeded, "timeout"))},
				"non-gRPC":     {err: fmt.Errorf("some failure")},
				"done context": {err: errNodeUnavailable, doneCtx: true},
			} {
				t.Run("no retry/"+name, func(t *testing.T) {
					p, clients := newMockPool(ctx, t, 3)
					for _, c := range clients[0] {
						setOpErr(c, tc.err)
					}

					ctx, cancel := context.WithCancel(ctx)
					defer cancel()
					if tc.doneCtx {
						cancel()
					}
					require.ErrorIs(t, op(ctx, p), tc.err)

					total, _ := opCalls(clients[0])
					require.EqualValues(t, 1, total)
				})
			}
		})
	}

	t.Run("nil context", func(t *testing.T) {
		p, clients := newMockPool(ctx, t, 2)
		for _, c := range clients[0] {
			setOpErr(c, errNodeUnavailable)
		}

		//nolint:staticcheck,contextcheck // nil context is the case
		_, err := p.ContainerGet(nil, cid.ID{}, client.PrmContainerGet{})
		require.ErrorIs(t, err, errNodeUnavailable)

		total, _ := opCalls(clients[0])
		require.EqualValues(t, 1, total)
	})

	t.Run("client became unhealthy after selection", func(t *testing.T) {
		p, clients := newMockPool(ctx, t, 3)
		lost, bad, good := clients[0][0], clients[0][1], clients[0][2]
		lost.noClient.Store(true)
		setOpErr(bad, errNodeUnavailable)

		for range 100 {
			_, err := p.ContainerGet(ctx, cid.ID{}, client.PrmContainerGet{})
			require.NoError(t, err)
			_, err = p.ObjectDelete(ctx, cid.ID{}, oid.ID{}, usr, client.PrmObjectDelete{})
			if err != nil {
				// writes are not retried, but lost client must be skipped anyway
				require.ErrorIs(t, err, errNodeUnavailable)
			}
		}
		require.Zero(t, lost.calls.Load())

		bad.noClient.Store(true)
		good.noClient.Store(true)
		_, err := p.ContainerGet(ctx, cid.ID{}, client.PrmContainerGet{})
		require.ErrorIs(t, err, errPoolClientUnhealthy)
	})

	t.Run("no retry of write", func(t *testing.T) {
		p, clients := newMockPool(ctx, t, 3)
		for _, c := range clients[0] {
			setOpErr(c, errNodeUnavailable)
		}

		_, err := p.ObjectDelete(ctx, cid.ID{}, oid.ID{}, usr, client.PrmObjectDelete{})
		require.ErrorIs(t, err, errNodeUnavailable)

		total, _ := opCalls(clients[0])
		require.EqualValues(t, 1, total)
	})
}

func TestPool_ConnectionSelection(t *testing.T) {
	ctx := t.Context()
	const n = 200

	t.Run("node with broken transport is skipped", func(t *testing.T) {
		p, clients := newMockPool(ctx, t, 2)
		clients[0][0].transportIsDown.Store(true)

		for range n {
			c, err := p.connection()
			require.NoError(t, err)
			require.Equal(t, clients[0][1].address(), c.address())
		}

		// recovers on its own
		clients[0][0].transportIsDown.Store(false)
		require.Eventually(t, func() bool {
			c, err := p.connection()
			return err == nil && c.address() == clients[0][0].address()
		}, time.Second, time.Millisecond)
	})

	t.Run("lower priority group is preferred to broken transport", func(t *testing.T) {
		for _, first := range []int{1, 3} {
			p, clients := newMockPool(ctx, t, first, 1)
			for _, c := range clients[0] {
				c.transportIsDown.Store(true)
			}

			for range n {
				c, err := p.connection()
				require.NoError(t, err)
				require.Equal(t, clients[1][0].address(), c.address())
			}
		}
	})

	t.Run("broken transport is used when there is nothing else", func(t *testing.T) {
		p, clients := newMockPool(ctx, t, 2, 1)
		for _, group := range clients {
			for _, c := range group {
				c.transportIsDown.Store(true)
			}
		}
		clients[0][0].setUnhealthy()

		for range n {
			c, err := p.connection()
			require.NoError(t, err)
			require.Equal(t, clients[0][1].address(), c.address())
		}
	})

	t.Run("zero weight node is used only without weighted ones", func(t *testing.T) {
		p, clients := newMockPool(ctx, t, 2, 1)
		weighted, zero, lower := clients[0][0], clients[0][1], clients[1][0]
		p.innerPools[0].weights = []float64{1, 0}
		p.innerPools[0].recountWeights()

		for range n {
			c, err := p.connection()
			require.NoError(t, err)
			require.Equal(t, weighted.address(), c.address())

			c, err = p.connectionExcept([]internalClient{weighted})
			require.NoError(t, err)
			require.Equal(t, lower.address(), c.address())
		}

		weighted.setUnhealthy()
		for range n {
			c, err := p.connection()
			require.NoError(t, err)
			require.Equal(t, zero.address(), c.address())
		}
	})

	t.Run("tried nodes are skipped", func(t *testing.T) {
		p, clients := newMockPool(ctx, t, 2, 1)
		first, second, third := clients[0][0], clients[0][1], clients[1][0]

		for range n {
			c, err := p.connectionExcept([]internalClient{first})
			require.NoError(t, err)
			require.Equal(t, second.address(), c.address())

			c, err = p.connectionExcept([]internalClient{second, first})
			require.NoError(t, err)
			require.Equal(t, third.address(), c.address())
		}

		_, err := p.connectionExcept([]internalClient{first, second, third})
		require.ErrorIs(t, err, ErrUnhealthy)
	})
}

func TestClientWrapperTransportDown(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := lis.Addr().String()

	serve := func(lis net.Listener) *grpc.Server {
		srv := grpc.NewServer()
		protonetmap.RegisterNetmapServiceServer(srv, &testLocalNodeInfoServer{
			pub:  neofscrypto.PublicKeyBytes(neofscryptotest.Signer().Public()),
			addr: addr,
		})
		go func() { _ = srv.Serve(lis) }()
		return srv
	}

	srv := serve(lis)
	t.Cleanup(func() { srv.Stop() })

	w := newTestClientWrapper(t, addr)
	require.NoError(t, w.dial(t.Context()))
	require.False(t, w.transportDown())

	single, err := newWrapper(wrapperPrm{address: addr, dialTimeout: 5 * time.Second, streamTimeout: 5 * time.Second, singleNode: true})
	require.NoError(t, err)
	t.Cleanup(func() { _ = single.Close() })
	require.NoError(t, single.dial(t.Context()))

	srv.Stop()

	// the first request detects the failure
	for _, c := range []*clientWrapper{w, single} {
		_, err = c.client.EndpointInfo(t.Context(), client.PrmEndpointInfo{})
		require.Error(t, err)
		require.True(t, isRetryableReadError(t.Context(), err), err)
	}
	require.Eventually(t, func() bool {
		if w.transportDown() {
			return true
		}
		// idle connection does not reconnect without requests
		_, _ = w.client.EndpointInfo(t.Context(), client.PrmEndpointInfo{})
		return w.transportDown()
	}, 5*time.Second, 10*time.Millisecond)
	require.False(t, single.transportDown())

	// connection recovers on its own
	require.Eventually(t, func() bool {
		lis, err = net.Listen("tcp", addr)
		return err == nil
	}, 5*time.Second, 10*time.Millisecond)
	srv = serve(lis)

	require.Eventually(t, func() bool { return !w.transportDown() }, 10*time.Second, 10*time.Millisecond)
	_, err = w.client.EndpointInfo(t.Context(), client.PrmEndpointInfo{})
	require.NoError(t, err)
}
