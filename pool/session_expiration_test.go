package pool

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nspcc-dev/neofs-sdk-go/client"
	apistatus "github.com/nspcc-dev/neofs-sdk-go/client/status"
	cid "github.com/nspcc-dev/neofs-sdk-go/container/id"
	cidtest "github.com/nspcc-dev/neofs-sdk-go/container/id/test"
	neofscrypto "github.com/nspcc-dev/neofs-sdk-go/crypto"
	neofscryptotest "github.com/nspcc-dev/neofs-sdk-go/crypto/test"
	"github.com/nspcc-dev/neofs-sdk-go/netmap"
	"github.com/nspcc-dev/neofs-sdk-go/object"
	oidtest "github.com/nspcc-dev/neofs-sdk-go/object/id/test"
	protonetmap "github.com/nspcc-dev/neofs-sdk-go/proto/netmap"
	protoobject "github.com/nspcc-dev/neofs-sdk-go/proto/object"
	protosession "github.com/nspcc-dev/neofs-sdk-go/proto/session"
	protostatus "github.com/nspcc-dev/neofs-sdk-go/proto/status"
	sessiontest "github.com/nspcc-dev/neofs-sdk-go/session/test"
	usertest "github.com/nspcc-dev/neofs-sdk-go/user/test"
	"github.com/nspcc-dev/neofs-sdk-go/version"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

// sessionTestServer rejects expired sessions. By default, PUT is rejected after
// the whole stream is received, so the client gets the failure on stream closure
// only. If rejectEarly is set, PUT is rejected right after the heading message.
type sessionTestServer struct {
	protonetmap.UnimplementedNetmapServiceServer
	protosession.UnimplementedSessionServiceServer
	protoobject.UnimplementedObjectServiceServer

	pub              []byte
	addr             string
	epoch            atomic.Uint64
	createdSessions  atomic.Uint32
	healthChecks     atomic.Uint32
	networkInfoCalls atomic.Uint32
	// V2 sessions with lower expiration (Unix time) are rejected
	minExpV2    atomic.Uint64
	rejectEarly atomic.Bool
}

func (s *sessionTestServer) LocalNodeInfo(context.Context, *protonetmap.LocalNodeInfoRequest) (*protonetmap.LocalNodeInfoResponse, error) {
	s.healthChecks.Add(1)
	return &protonetmap.LocalNodeInfoResponse{Body: &protonetmap.LocalNodeInfoResponse_Body{
		Version:  version.Current().ProtoMessage(),
		NodeInfo: &protonetmap.NodeInfo{PublicKey: s.pub, Addresses: []string{s.addr}},
	}}, nil
}

func (s *sessionTestServer) NetworkInfo(context.Context, *protonetmap.NetworkInfoRequest) (*protonetmap.NetworkInfoResponse, error) {
	s.networkInfoCalls.Add(1)
	var ni netmap.NetworkInfo
	ni.SetCurrentEpoch(s.epoch.Load())
	ni.SetMaxObjectSize(1024)
	ni.SetMagicNumber(1)
	return &protonetmap.NetworkInfoResponse{Body: &protonetmap.NetworkInfoResponse_Body{NetworkInfo: ni.ProtoMessage()}}, nil
}

func (s *sessionTestServer) Create(context.Context, *protosession.CreateRequest) (*protosession.CreateResponse, error) {
	s.createdSessions.Add(1)
	id := uuid.New()
	return &protosession.CreateResponse{Body: &protosession.CreateResponse_Body{Id: id[:], SessionKey: s.pub}}, nil
}

func (s *sessionTestServer) Put(stream protoobject.ObjectService_PutServer) error {
	req, err := stream.Recv()
	if err != nil {
		return err
	}

	for !s.rejectEarly.Load() || !s.sessionExpired(req.GetMetaHeader()) {
		if _, err = stream.Recv(); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return err
		}
	}

	resp := &protoobject.PutResponse{Body: &protoobject.PutResponse_Body{ObjectId: oidtest.ID().ProtoMessage()}}
	if s.sessionExpired(req.GetMetaHeader()) {
		resp.MetaHeader = &protosession.ResponseMetaHeader{Status: &protostatus.Status{Code: protostatus.SessionTokenExpired}}
	}
	return stream.SendAndClose(resp)
}

func (s *sessionTestServer) Delete(_ context.Context, req *protoobject.DeleteRequest) (*protoobject.DeleteResponse, error) {
	resp := &protoobject.DeleteResponse{Body: &protoobject.DeleteResponse_Body{Tombstone: oidtest.Address().ProtoMessage()}}
	if s.sessionExpired(req.GetMetaHeader()) {
		resp.MetaHeader = &protosession.ResponseMetaHeader{Status: &protostatus.Status{Code: protostatus.SessionTokenExpired}}
	}
	return resp, nil
}

func (s *sessionTestServer) sessionExpired(mh *protosession.RequestMetaHeader) bool {
	if v2 := mh.GetSessionTokenV2(); v2 != nil {
		return v2.GetBody().GetLifetime().GetExp() < s.minExpV2.Load()
	}
	return mh.GetSessionToken().GetBody().GetLifetime().GetExp() < s.epoch.Load()
}

func newSessionTestPool(t *testing.T, opts InitParameters) (*sessionTestServer, func() error, *Pool) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	s := &sessionTestServer{
		pub:  neofscrypto.PublicKeyBytes(neofscryptotest.Signer().Public()),
		addr: lis.Addr().String(),
	}
	s.epoch.Store(7)

	srv := grpc.NewServer()
	protonetmap.RegisterNetmapServiceServer(srv, s)
	protosession.RegisterSessionServiceServer(srv, s)
	protoobject.RegisterObjectServiceServer(srv, s)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	usr := usertest.User().RFC6979
	p, err := New(NewFlatNodeParams([]string{s.addr}), usr, opts)
	require.NoError(t, err)
	require.NoError(t, p.Dial(t.Context()))
	t.Cleanup(func() { _ = p.Close() })

	const payload = "payload"
	hdr := object.New(cidtest.ID(), usr.UserID())
	hdr.SetPayloadSize(uint64(len(payload)))

	put := func() error {
		w, err := p.ObjectPutInit(t.Context(), *hdr, usr, client.PrmObjectPutInit{})
		require.NoError(t, err)
		if _, err = io.Copy(w, strings.NewReader(payload)); err != nil {
			return err
		}
		return w.Close()
	}

	return s, put, p
}

func TestSessionV1Expiration(t *testing.T) {
	// a session created at epoch 7 is valid until epoch 107 incl.
	t.Run("epoch is known", func(t *testing.T) {
		s, put, p := newSessionTestPool(t, DefaultOptions())

		for _, tc := range []struct {
			epoch    uint64
			sessions uint32
		}{
			{epoch: 7, sessions: 1},
			{epoch: 106, sessions: 1},
			{epoch: 108, sessions: 2},
			{epoch: 109, sessions: 2},
			{epoch: 300, sessions: 3},
		} {
			s.epoch.Store(tc.epoch)
			_, err := p.NetworkInfo(t.Context(), client.PrmNetworkInfo{})
			require.NoError(t, err)

			require.NoError(t, put(), "epoch %d", tc.epoch)
			require.Equal(t, tc.sessions, s.createdSessions.Load(), "epoch %d", tc.epoch)
		}
	})

	t.Run("epoch is unknown", func(t *testing.T) {
		s, put, _ := newSessionTestPool(t, DefaultOptions())
		require.NoError(t, put())

		s.epoch.Store(108)
		require.ErrorIs(t, put(), apistatus.ErrSessionTokenExpired)
		require.NoError(t, put())
		require.EqualValues(t, 2, s.createdSessions.Load())
	})

	t.Run("epoch is refreshed in background", func(t *testing.T) {
		opts := DefaultOptions()
		opts.SetClientRebalanceInterval(10 * time.Millisecond)
		s, put, p := newSessionTestPool(t, opts)
		require.NoError(t, put())

		s.epoch.Store(108)
		require.Eventually(t, func() bool { return p.cache.epoch.Load() == 108 }, 5*time.Second, 10*time.Millisecond)
		require.NoError(t, put())
		require.EqualValues(t, 2, s.createdSessions.Load())
	})

	t.Run("epoch is not refreshed for V2 sessions", func(t *testing.T) {
		opts := DefaultOptions()
		opts.UseV2Sessions()
		opts.SetClientRebalanceInterval(10 * time.Millisecond)
		s, _, _ := newSessionTestPool(t, opts)

		// the client requests network info once on dial
		calls, checks := s.networkInfoCalls.Load(), s.healthChecks.Load()
		require.Eventually(t, func() bool { return s.healthChecks.Load() >= checks+3 }, 5*time.Second, 10*time.Millisecond)
		require.Equal(t, calls, s.networkInfoCalls.Load())
	})

	t.Run("late failure does not drop newer session", func(t *testing.T) {
		s, put, p := newSessionTestPool(t, DefaultOptions())
		usr := p.signer
		hdr := object.New(cidtest.ID(), usr.UserID())

		oldWriter, err := p.ObjectPutInit(t.Context(), *hdr, usr, client.PrmObjectPutInit{})
		require.NoError(t, err)

		s.epoch.Store(108)
		_, err = p.NetworkInfo(t.Context(), client.PrmNetworkInfo{})
		require.NoError(t, err)

		newWriter, err := p.ObjectPutInit(t.Context(), *hdr, usr, client.PrmObjectPutInit{})
		require.NoError(t, err)
		require.EqualValues(t, 2, s.createdSessions.Load())

		require.ErrorIs(t, oldWriter.Close(), apistatus.ErrSessionTokenExpired)
		require.NoError(t, newWriter.Close())

		require.NoError(t, put())
		require.EqualValues(t, 2, s.createdSessions.Load())
	})
}

func TestSessionInvalidation(t *testing.T) {
	openPut := func(t *testing.T, p *Pool, cnr cid.ID, prm client.PrmObjectPutInit) client.ObjectWriter {
		w, err := p.ObjectPutInit(t.Context(), *object.New(cnr, p.signer.UserID()), p.signer, prm)
		require.NoError(t, err)
		return w
	}

	t.Run("V1, late failure in another container", func(t *testing.T) {
		s, _, p := newSessionTestPool(t, DefaultOptions())
		cnr1, cnr2 := cidtest.ID(), cidtest.ID()

		old1 := openPut(t, p, cnr1, client.PrmObjectPutInit{})
		old2 := openPut(t, p, cnr2, client.PrmObjectPutInit{})
		require.EqualValues(t, 1, s.createdSessions.Load())

		s.epoch.Store(108)
		require.ErrorIs(t, old1.Close(), apistatus.ErrSessionTokenExpired)
		require.NoError(t, openPut(t, p, cnr1, client.PrmObjectPutInit{}).Close())
		require.EqualValues(t, 2, s.createdSessions.Load())

		require.ErrorIs(t, old2.Close(), apistatus.ErrSessionTokenExpired)
		require.NoError(t, openPut(t, p, cnr1, client.PrmObjectPutInit{}).Close())
		require.NoError(t, openPut(t, p, cnr2, client.PrmObjectPutInit{}).Close())
		require.EqualValues(t, 2, s.createdSessions.Load())
	})

	t.Run("V1, failure drops the session for all containers", func(t *testing.T) {
		s, _, p := newSessionTestPool(t, DefaultOptions())
		cnr1, cnr2 := cidtest.ID(), cidtest.ID()
		require.NoError(t, openPut(t, p, cnr1, client.PrmObjectPutInit{}).Close())
		require.NoError(t, openPut(t, p, cnr2, client.PrmObjectPutInit{}).Close())

		s.epoch.Store(108)
		require.ErrorIs(t, openPut(t, p, cnr1, client.PrmObjectPutInit{}).Close(), apistatus.ErrSessionTokenExpired)
		require.NoError(t, openPut(t, p, cnr2, client.PrmObjectPutInit{}).Close())
		require.EqualValues(t, 2, s.createdSessions.Load())
	})

	t.Run("V1, failure in the middle of the stream", func(t *testing.T) {
		// several messages: the first one may be sent before the server response
		// is received, the following ones cannot
		payload := make([]byte, 10<<20)

		for _, tc := range []struct {
			name  string
			write func(client.ObjectWriter) error
		}{
			{name: "Write", write: func(w client.ObjectWriter) error {
				_, err := w.Write(payload)
				return err
			}},
			{name: "ReadFrom", write: func(w client.ObjectWriter) error {
				_, err := w.ReadFrom(bytes.NewReader(payload))
				return err
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				s, put, p := newSessionTestPool(t, DefaultOptions())
				s.rejectEarly.Store(true)
				require.NoError(t, put())

				s.epoch.Store(108)
				// the writer is not closed intentionally: the session must be dropped
				// without it
				w := openPut(t, p, cidtest.ID(), client.PrmObjectPutInit{})
				require.ErrorIs(t, tc.write(w), apistatus.ErrSessionTokenExpired)

				require.NoError(t, put())
				require.EqualValues(t, 2, s.createdSessions.Load())
			})
		}
	})

	t.Run("V1, session of the caller", func(t *testing.T) {
		s, put, p := newSessionTestPool(t, DefaultOptions())
		require.NoError(t, put())

		tok := sessiontest.Object()
		tok.SetExp(s.epoch.Load() - 1)
		require.NoError(t, tok.Sign(p.signer))

		var putPrm client.PrmObjectPutInit
		putPrm.WithinSession(tok)
		require.ErrorIs(t, openPut(t, p, cidtest.ID(), putPrm).Close(), apistatus.ErrSessionTokenExpired)

		var delPrm client.PrmObjectDelete
		delPrm.WithinSession(tok)
		_, err := p.ObjectDelete(t.Context(), cidtest.ID(), oidtest.ID(), p.signer, delPrm)
		require.ErrorIs(t, err, apistatus.ErrSessionTokenExpired)

		require.NoError(t, put())
		require.EqualValues(t, 1, s.createdSessions.Load())
	})

	t.Run("V2", func(t *testing.T) {
		opts := DefaultOptions()
		opts.UseV2Sessions()
		s, _, p := newSessionTestPool(t, opts)
		cnr1, cnr2 := cidtest.ID(), cidtest.ID()
		cached := func(cnr cid.ID) bool {
			_, ok := p.cache.GetV2(cacheKeyForSessionV2(p.innerPools[0].clients[0].address(), p.signer, cnr, ""))
			return ok
		}

		p.stokenDuration = 1000
		old := openPut(t, p, cnr1, client.PrmObjectPutInit{})
		failed := openPut(t, p, cnr1, client.PrmObjectPutInit{})
		s.minExpV2.Store(uint64(time.Now().Unix()) + 5000)

		p.stokenDuration = 10000
		require.NoError(t, openPut(t, p, cnr2, client.PrmObjectPutInit{}).Close())

		// the used session is dropped, others are not
		require.ErrorIs(t, failed.Close(), apistatus.ErrSessionTokenExpired)
		require.False(t, cached(cnr1))
		require.True(t, cached(cnr2))

		// late failure does not drop newer session
		require.NoError(t, openPut(t, p, cnr1, client.PrmObjectPutInit{}).Close())
		require.ErrorIs(t, old.Close(), apistatus.ErrSessionTokenExpired)
		require.True(t, cached(cnr1))
		require.True(t, cached(cnr2))
	})
}
