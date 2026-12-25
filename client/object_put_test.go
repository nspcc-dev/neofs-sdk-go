package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	bearertest "github.com/nspcc-dev/neofs-sdk-go/bearer/test"
	apistatus "github.com/nspcc-dev/neofs-sdk-go/client/status"
	"github.com/nspcc-dev/neofs-sdk-go/internal/testutil"
	"github.com/nspcc-dev/neofs-sdk-go/object"
	objecttest "github.com/nspcc-dev/neofs-sdk-go/object/test"
	protoobject "github.com/nspcc-dev/neofs-sdk-go/proto/object"
	protorefs "github.com/nspcc-dev/neofs-sdk-go/proto/refs"
	protostatus "github.com/nspcc-dev/neofs-sdk-go/proto/status"
	sessiontest "github.com/nspcc-dev/neofs-sdk-go/session/test"
	"github.com/nspcc-dev/neofs-sdk-go/stat"
	"github.com/nspcc-dev/neofs-sdk-go/user"
	usertest "github.com/nspcc-dev/neofs-sdk-go/user/test"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

const signOneReqCalls = 1 // body+headers

type nFailedSigner struct {
	user.Signer
	n, count uint
}

// returns [user.Signer] failing all Sign calls starting from the n-th one.
func newNFailedSigner(base user.Signer, n uint) user.Signer {
	return &nFailedSigner{Signer: base, n: n}
}

func (x *nFailedSigner) Sign(data []byte) ([]byte, error) {
	x.count++
	if x.count < x.n {
		return x.Signer.Sign(data)
	}
	return nil, errors.New("test signer forcefully fails")
}

// cancelingSigner calls cancel on signing and lets gRPC handle it.
type cancelingSigner struct {
	user.Signer
	cancel context.CancelFunc
}

func (x cancelingSigner) Sign(data []byte) ([]byte, error) {
	x.cancel()
	time.Sleep(50 * time.Millisecond)
	return x.Signer.Sign(data)
}

type testPutObjectServer struct {
	protoobject.UnimplementedObjectServiceServer
	testCommonClientStreamServerSettings[
		*protoobject.PutRequest_Body,
		*protoobject.PutRequest,
		*protoobject.PutResponse_Body,
		*protoobject.PutResponse,
	]
	testObjectSessionServerSettings
	testBearerTokenServerSettings
	testLocalRequestServerSettings
	testContainerRevisionServerSettings

	reqHdr     *object.Object
	reqPayload []byte

	reqPayloadID         uint64
	reqPayloadLenCounter int
	reqChunkLens         []int
}

// returns [protoobject.ObjectServiceServer] supporting Put method only. Default
// implementation performs common verification of any request, and responds with
// any valid message. The message flow is also strictly controlled. Some methods
// allow to tune the behavior.
func newPutObjectServer() *testPutObjectServer { return new(testPutObjectServer) }

// makes the server to assert that any heading request carries given object
// header. By default, any header is accepted.
func (x *testPutObjectServer) checkRequestHeader(hdr object.Object) { x.reqHdr = &hdr }

// makes the server to assert that any given data is streamed as an object
// payload. By default, and if nil, any payload is accepted.
func (x *testPutObjectServer) checkRequestPayload(data []byte) { x.reqPayload = data }

func (x *testPutObjectServer) verifyHeadingMessage(req *protoobject.PutRequest, m *protoobject.PutRequest_Body_Init) error {
	if err := x.testCommonClientStreamServerSettings.verifyRequest(req); err != nil {
		return err
	}
	// meta header
	metaHdr := req.MetaHeader
	// TTL
	if err := x.verifyTTL(metaHdr); err != nil {
		return err
	}
	// session token
	if err := x.verifySessionToken(metaHdr.GetSessionToken()); err != nil {
		return err
	}
	if err := x.verifySessionTokenV2(metaHdr.GetSessionTokenV2()); err != nil {
		return err
	}
	// bearer token
	if err := x.verifyBearerToken(metaHdr.GetBearerToken()); err != nil {
		return err
	}
	if metaHdr.ValidUntilTime == 0 {
		return newInvalidRequestMetaHeaderErr(errors.New("missing valid until time"))
	}

	// body
	if m.Header == nil {
		return errors.New("missing header field")
	}
	x.reqPayloadID = m.StreamId
	if x.reqHdr == nil {
		return nil
	}
	// 1. ID
	id := x.reqHdr.GetID()
	mid := m.GetObjectId()
	if id.IsZero() {
		if mid != nil {
			return errors.New("object ID field is set while should not be")
		}
	} else {
		if mid == nil {
			return errors.New("missing object ID field")
		}
		if err := checkObjectIDTransport(id, mid); err != nil {
			return fmt.Errorf("object ID field: %w", err)
		}
	}
	// 2. signature
	// 3. header
	if err := checkObjectHeaderWithSignatureTransport(*x.reqHdr, &protoobject.HeaderWithSignature{
		Header: m.Header, Signature: m.Signature,
	}); err != nil {
		return fmt.Errorf("header with signature fields: %w", err)
	}
	// 5. container revision
	if err := x.verifyContainerRevision(m.ContainerRevision); err != nil {
		return err
	}
	// 6. stream ID
	if m.StreamId == 0 {
		return errors.New("stream ID is zero")
	}
	return nil
}

func (x *testPutObjectServer) verifyPayloadChunkMessage(req *protoobject.PutRequest, chunk []byte) error {
	if err := x.testCommonClientStreamServerSettings.verifyRequest(req); err != nil {
		return err
	}
	// meta header
	metaHdr := req.MetaHeader
	// TTL
	if err := x.verifyTTL(metaHdr); err != nil {
		return err
	}
	// session token
	if err := x.verifySessionToken(metaHdr.GetSessionToken()); err != nil {
		return err
	}
	if err := x.verifySessionTokenV2(metaHdr.GetSessionTokenV2()); err != nil {
		return err
	}
	// bearer token
	if err := x.verifyBearerToken(metaHdr.GetBearerToken()); err != nil {
		return err
	}
	if metaHdr.ValidUntilTime == 0 {
		return newInvalidRequestMetaHeaderErr(errors.New("missing valid until time"))
	}

	ln := len(chunk)
	if ln == 0 {
		return errors.New("empty payload chunk")
	}
	if ln > maxChunkLen {
		return fmt.Errorf("intermediate chunk exceeds the expected size limit: %dB > %dB", ln, maxChunkLen)
	}
	x.reqChunkLens = append(x.reqChunkLens, ln)
	if x.reqPayload == nil {
		return nil
	}
	if exp := x.reqPayload[x.reqPayloadLenCounter:]; !bytes.HasPrefix(exp, chunk) {
		return fmt.Errorf("wrong payload chunk (remains: %dB, message: %dB)", len(exp), len(chunk))
	}
	x.reqPayloadLenCounter += ln
	return nil
}

func (x *testPutObjectServer) verifyDataChunkMessage(req *protoobject.PutRequest, m *protoobject.PutRequest_Body_ChunkData) error {
	if req.MetaHeader != nil {
		return errors.New("non-empty meta header")
	}
	verifHeader := req.GetVerifyHeader()
	if verifHeader == nil {
		if !x.requireUnsigned {
			return newInvalidRequestErr(errors.New("missing verification header"))
		}
	} else {
		err := x.verifyNewSignature(req)
		if err != nil {
			return err
		}
	}

	chunk := m.Payload
	ln := len(chunk)
	if ln == 0 {
		return errors.New("empty payload chunk")
	}
	if ln > maxChunkLen {
		return fmt.Errorf("intermediate chunk exceeds the expected size limit: %dB > %dB", ln, maxChunkLen)
	}
	x.reqChunkLens = append(x.reqChunkLens, ln)
	if x.reqPayload == nil {
		return nil
	}
	if x.reqPayloadID != m.StreamId {
		return fmt.Errorf("wrong payload stream ID, initial: %d, received: %d", x.reqPayloadID, m.StreamId)
	}
	if exp := x.reqPayload[x.reqPayloadLenCounter:]; !bytes.HasPrefix(exp, chunk) {
		return fmt.Errorf("wrong payload chunk (remains: %dB, message: %dB)", len(exp), len(chunk))
	}
	x.reqPayloadLenCounter += ln
	return nil
}

func (x *testPutObjectServer) verifyRequest(req *protoobject.PutRequest) error {
	body := req.Body
	if body == nil {
		return newInvalidRequestBodyErr(errors.New("missing body"))
	}
	switch v := body.ObjectPart.(type) {
	default:
		return newErrInvalidRequestField("object part", fmt.Errorf("unsupported oneof type %T", v))
	case nil:
		return newErrMissingRequestBodyField("object part")
	case *protoobject.PutRequest_Body_Init_:
		if x.reqCounter > 1 {
			return newErrInvalidRequestField("object part", fmt.Errorf("heading part must be a 1st stream message only, "+
				"but received in #%d one", x.reqCounter))
		}
		if v.Init == nil {
			panic("nil oneof field container")
		}
		if err := x.verifyHeadingMessage(req, v.Init); err != nil {
			return newErrInvalidRequestField("heading part", err)
		}
	case *protoobject.PutRequest_Body_Chunk:
		if x.reqPayloadID != 0 {
			return newErrInvalidRequestField("object part", errors.New("deprecated chunk field sent in an ordered stream"))
		}
		if x.reqCounter <= 1 {
			return newErrInvalidRequestField("object part", errors.New("payload chunk must not be a 1st stream message"))
		}
		// nolint:staticcheck // this is a test
		if err := x.verifyPayloadChunkMessage(req, v.Chunk); err != nil {
			return newErrInvalidRequestField("chunk part", err)
		}
	case *protoobject.PutRequest_Body_PayloadChunk:
		// sequence is starting from the second request, the first one is for
		// initial header
		if uint64(x.reqCounter) != v.PayloadChunk.SequenceNumber+2 {
			return newErrInvalidRequestField("object part", fmt.Errorf("request #%d but payload sequence is %d", x.reqCounter, v.PayloadChunk.SequenceNumber))
		}
		if err := x.verifyDataChunkMessage(req, v.PayloadChunk); err != nil {
			return newErrInvalidRequestField("chunk part", err)
		}
	}
	return nil
}

func (x *testPutObjectServer) sendResponse(stream protoobject.ObjectService_PutServer) error {
	resp := &protoobject.PutResponse{
		MetaHeader: x.respMeta,
	}
	if x.respBodyForced {
		resp.Body = x.respBody
	} else {
		resp.Body = proto.Clone(validMinPutObjectResponseBody).(*protoobject.PutResponse_Body)
	}

	var err error
	resp.VerifyHeader, err = x.signResponse(resp)
	if err != nil {
		return fmt.Errorf("sign response: %w", err)
	}

	return stream.SendAndClose(resp)
}

func (x *testPutObjectServer) reset() {
	x.reqCounter, x.reqPayloadLenCounter = 0, 0
}

func (x *testPutObjectServer) Put(stream protoobject.ObjectService_PutServer) error {
	defer x.reset()
	time.Sleep(x.handlerSleepDur)
	if x.handlerErrForced {
		return x.handlerErr
	}
	ctx := stream.Context()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		req, err := stream.Recv()
		if err != nil {
			if errors.Is(err, io.EOF) {
				if x.reqCounter == 0 {
					return errors.New("stream finished without messages")
				}
				if x.reqPayload != nil && x.reqPayloadLenCounter != len(x.reqPayload) {
					return fmt.Errorf("unfinished payload (expected: %dB, received: %dB)", len(x.reqPayload), x.reqPayloadLenCounter)
				}
				break
			}
			return err
		}
		x.reqCounter++
		if err := x.verifyRequest(req); err != nil {
			return err
		}
		if x.reqErrN > 0 && x.reqCounter >= x.reqErrN {
			return x.reqErr
		}
		if x.respN > 0 && x.reqCounter >= x.respN {
			break
		}
	}
	return x.sendResponse(stream)
}

func TestClient_ObjectPut(t *testing.T) {
	ctx := context.Background()
	var anyValidOpts PrmObjectPutInit
	anyValidHdr := objecttest.Object()
	anyValidSigner := usertest.User()

	t.Run("messages", func(t *testing.T) {
		/*
			This test is dedicated for cases when user input results in sending a certain
			request to the server and receiving a specific response to it. For user input
			errors, transport, client internals, etc. see/add other tests.
		*/
		t.Run("requests", func(t *testing.T) {
			t.Run("required data", func(t *testing.T) {
				for _, tc := range []struct {
					name       string
					payloadLen uint
				}{
					{name: "no payload", payloadLen: 0},
					{name: "one byte", payloadLen: 1},
					{name: "3MB-1", payloadLen: 3<<20 - 1},
					{name: "3MB", payloadLen: 3 << 20},
					{name: "3MB+1", payloadLen: 3<<20 + 1},
					{name: "6MB-1", payloadLen: 6<<20 - 1},
					{name: "6MB", payloadLen: 6 << 20},
					{name: "6MB+1", payloadLen: 6<<20 + 1},
					{name: "10MB", payloadLen: 10 << 20},
				} {
					t.Run(tc.name, func(t *testing.T) {
						srv := newPutObjectServer()
						c := newTestObjectClient(t, srv)

						payload := testutil.RandByteSlice(tc.payloadLen)

						srv.checkRequestHeader(anyValidHdr)
						srv.checkRequestPayload(payload)
						srv.authenticateRequest(anyValidSigner)
						w, err := c.ObjectPutInit(ctx, anyValidHdr, anyValidSigner, PrmObjectPutInit{})
						require.NoError(t, err)

						chunkLen := len(payload)/10 + 1
						for len(payload) > 0 {
							ln := min(chunkLen, len(payload))
							n, err := w.Write(payload[:ln])
							require.NoError(t, err)
							require.EqualValues(t, ln, n)
							payload = payload[ln:]
						}
						require.NoError(t, w.Close())
					})
				}
			})
			t.Run("options", func(t *testing.T) {
				t.Run("container revision", func(t *testing.T) {
					t.Run("attached container revision", func(t *testing.T) {
						srv := newPutObjectServer()
						c := newTestObjectClient(t, srv)
						const rev = 5
						srv.checkContainerRevision(rev)
						w, err := c.ObjectPutInit(ctx, anyValidHdr, anyValidSigner, PrmObjectPutInit{containerRevision: new(uint64(rev))})
						require.NoError(t, err)
						_, err = w.Write([]byte{1})
						require.NoError(t, err)
						require.NoError(t, w.Close())
					})

					t.Run("missing container revision", func(t *testing.T) {
						srv := newPutObjectServer()
						c := newTestObjectClient(t, srv)
						w, err := c.ObjectPutInit(ctx, anyValidHdr, anyValidSigner, PrmObjectPutInit{})
						require.NoError(t, err)
						_, err = w.Write([]byte{1})
						require.NoError(t, err)
						require.NoError(t, w.Close())
					})

					t.Run("attached version for old server", func(t *testing.T) {
						srv := newTestDeleteObjectServer()
						cnrV := &protorefs.Version{
							Major: 2,
							Minor: 26,
						}

						c := newTestObjectClientWithVersion(t, srv, cnrV)
						_, err := c.ObjectPutInit(ctx, anyValidHdr, anyValidSigner, PrmObjectPutInit{containerRevision: new(uint64(1))})
						require.ErrorContains(t, err, unsupportedCnrRevErr(cnrV).Error())
					})
				})
				t.Run("local", func(t *testing.T) {
					srv := newPutObjectServer()
					c := newTestObjectClient(t, srv)

					opts := anyValidOpts
					opts.MarkLocal()

					srv.checkRequestLocal()
					srv.requireUnsignedRequest()
					c.SkipSignatureForLocalRequests()
					w, err := c.ObjectPutInit(ctx, anyValidHdr, anyValidSigner, opts)
					require.NoError(t, err)
					_, err = w.Write([]byte{1})
					require.NoError(t, err)
					require.NoError(t, w.Close())
				})
				t.Run("session token", func(t *testing.T) {
					srv := newPutObjectServer()
					c := newTestObjectClient(t, srv)

					st := sessiontest.ObjectSigned(usertest.User())
					opts := anyValidOpts
					opts.WithinSession(st)

					srv.checkRequestSessionToken(st)
					w, err := c.ObjectPutInit(ctx, anyValidHdr, anyValidSigner, opts)
					require.NoError(t, err)
					_, err = w.Write([]byte{1})
					require.NoError(t, err)
					require.NoError(t, w.Close())
				})
				t.Run("bearer token", func(t *testing.T) {
					srv := newPutObjectServer()
					c := newTestObjectClient(t, srv)

					bt := bearertest.Token()
					require.NoError(t, bt.Sign(usertest.User()))
					opts := anyValidOpts
					opts.WithBearerToken(bt)

					srv.checkRequestBearerToken(bt)
					w, err := c.ObjectPutInit(ctx, anyValidHdr, anyValidSigner, opts)
					require.NoError(t, err)
					_, err = w.Write([]byte{1})
					require.NoError(t, err)
					require.NoError(t, w.Close())
				})
			})
		})
		t.Run("responses", func(t *testing.T) {
			t.Run("valid", func(t *testing.T) {
				t.Run("payloads", func(t *testing.T) {
					for statusName, status := range map[string]struct {
						status *protostatus.Status
						err    error
					}{
						"ok": {nil, nil},
						"incomplete": {&protostatus.Status{
							Code:    1,
							Message: "incomplete",
							Details: make([]*protostatus.Status_Detail, 2),
						}, apistatus.ErrIncomplete},
					} {
						t.Run(statusName, func(t *testing.T) {
							for _, tc := range []struct {
								name string
								body *protoobject.PutResponse_Body
							}{
								{name: "min", body: validMinPutObjectResponseBody},
								{name: "full", body: validFullPutObjectResponseBody},
							} {
								t.Run(tc.name, func(t *testing.T) {
									srv := newPutObjectServer()
									c := newTestObjectClient(t, srv)

									srv.respondWithBodyAndStatus(tc.body, status.status)
									w, err := c.ObjectPutInit(ctx, anyValidHdr, anyValidSigner, anyValidOpts)
									require.NoError(t, err)
									_, err = w.Write([]byte{1})
									require.NoError(t, err)
									require.ErrorIs(t, w.Close(), status.err)
									require.NoError(t, checkObjectIDTransport(w.GetResult().StoredObjectID(), tc.body.GetObjectId()))
								})
							}
						})
					}
				})
				t.Run("statuses", func(t *testing.T) {
					for _, tc := range []struct {
						name string
						n    uint
					}{
						{name: "on stream init", n: 1},
						{name: "after heading request", n: 2},
						{name: "on payload transmission", n: 10},
					} {
						t.Run("interrupting/"+tc.name, func(t *testing.T) {
							test := func(ok bool) {
								t.Run(fmt.Sprintf("ok=%t", ok), func(t *testing.T) {
									srv := newPutObjectServer()
									c := newTestObjectClient(t, srv)

									var code uint32
									if !ok {
										for code == 0 {
											code = rand.Uint32()
										}
									}
									srv.respondAfterRequest(tc.n)
									if ok {
										srv.respondWithBodyAndStatus(validFullPutObjectResponseBody, nil)
									} else {
										srv.respondWithStatus(&protostatus.Status{Code: code})
									}
									ctx, cancel := context.WithTimeout(ctx, 10*time.Second) // prevent hanging
									t.Cleanup(cancel)
									w, err := c.ObjectPutInit(ctx, anyValidHdr, anyValidSigner, anyValidOpts)
									require.NoError(t, err)
									if ok {
										for range 10 {
											n, err := w.Write([]byte{1})
											require.NoError(t, err)
											require.EqualValues(t, 1, n)
											time.Sleep(50 * time.Millisecond) // give the response time to come
										}
										n, err := w.ReadFrom(bytes.NewReader([]byte{1, 2, 3}))
										require.NoError(t, err)
										require.EqualValues(t, 3, n)
										require.NoError(t, w.Close())
										require.NoError(t, checkObjectIDTransport(w.GetResult().StoredObjectID(), validFullPutObjectResponseBody.GetObjectId()))
										return
									}
									for err == nil {
										_, err = w.Write([]byte{1})
										time.Sleep(50 * time.Millisecond) // give the response time to come
									}
									{
										t.Skip("https://github.com/nspcc-dev/neofs-sdk-go/issues/648")
										require.ErrorIs(t, err, apistatus.Error)
									}
								})
							}
							test(true)
							test(false)
						})
					}
					t.Run("after stream finish", func(t *testing.T) {
						testStatusResponses(t, newPutObjectServer, newTestObjectClient, func(c *Client) error {
							w, err := c.ObjectPutInit(ctx, anyValidHdr, anyValidSigner, anyValidOpts)
							if err == nil {
								_, err = w.Write([]byte{1})
								if err == nil {
									err = w.Close()
								}
							}
							return err
						})
					})
				})
			})
			t.Run("invalid", func(t *testing.T) {
				exec := func(c *Client) error {
					w, err := c.ObjectPutInit(ctx, anyValidHdr, anyValidSigner, anyValidOpts)
					for err == nil {
						return w.Close()
					}
					return err
				}
				t.Run("format", func(t *testing.T) {
					testIncorrectUnaryRPCResponseFormat(t, "object.ObjectService", "Put", exec)
				})
				t.Run("payloads", func(t *testing.T) {
					type testcase = invalidResponseBodyTestcase[protoobject.PutResponse_Body]
					tcs := []testcase{
						{name: "missing", body: nil, assertErr: func(t testing.TB, err error) {
							require.ErrorIs(t, err, ErrMissingResponseField)
							require.EqualError(t, err, "missing body field in the response")
						}},
						{name: "empty", body: new(protoobject.PutResponse_Body), assertErr: func(t testing.TB, err error) {
							require.ErrorIs(t, err, ErrMissingResponseField)
							require.EqualError(t, err, "missing ID field in the response")
						}},
					}
					for _, tc := range invalidObjectIDProtoTestcases {
						body := proto.Clone(validFullPutObjectResponseBody).(*protoobject.PutResponse_Body)
						tc.corrupt(body.ObjectId)
						tcs = append(tcs, testcase{name: "ID/" + tc.name, body: body, assertErr: func(t testing.TB, err error) {
							require.EqualError(t, err, "invalid ID field in the response: "+tc.msg)
						},
						})
					}

					testInvalidResponseBodies(t, newPutObjectServer, newTestObjectClient, tcs, exec)
				})
			})
		})
	})
	t.Run("invalid user input", func(t *testing.T) {
		c := newClient(t)
		t.Run("missing signer", func(t *testing.T) {
			_, err := c.ObjectPutInit(ctx, anyValidHdr, nil, anyValidOpts)
			require.ErrorIs(t, err, ErrMissingSigner)
		})
	})
	t.Run("context", func(t *testing.T) {
		testContextErrors(t, newPutObjectServer, newTestObjectClient, func(ctx context.Context, c *Client) error {
			_, err := c.ObjectPutInit(ctx, anyValidHdr, anyValidSigner, anyValidOpts)
			return err
		})
	})
	t.Run("context canceled before heading request", func(t *testing.T) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()

		// heading is signed after the stream is opened
		signer := cancelingSigner{Signer: anyValidSigner, cancel: cancel}

		_, err := newTestObjectClient(t, newPutObjectServer()).ObjectPutInit(ctx, anyValidHdr, signer, anyValidOpts)
		require.ErrorContains(t, err, "header write")
		require.ErrorIs(t, err, context.Canceled)
	})
	t.Run("sign request failure", func(t *testing.T) {
		t.Run("heading", func(t *testing.T) {
			_, err := newClient(t).ObjectPutInit(ctx, anyValidHdr, usertest.FailSigner(anyValidSigner), anyValidOpts)
			require.ErrorContains(t, err, "header write")
			require.ErrorContains(t, err, "sign request")
		})
		t.Run("payload chunks", func(t *testing.T) {
			for _, n := range []int{0, 1, 10} {
				t.Run(fmt.Sprintf("after %d successes", n), func(t *testing.T) {
					srv := newPutObjectServer()
					c := newTestObjectClient(t, srv)

					okSignings := signOneReqCalls + n
					signer := newNFailedSigner(anyValidSigner, uint(okSignings+1))
					w, err := c.ObjectPutInit(ctx, anyValidHdr, signer, anyValidOpts)
					require.NoError(t, err)

					for range n {
						_, err = w.Write([]byte{1})
						require.NoError(t, err)
					}
					_, err = w.Write([]byte{1})
					require.ErrorContains(t, err, "sign request")
				})
			}
		})
	})
	t.Run("transport failure", func(t *testing.T) {
		test := func(t testing.TB, n uint, handleInit func(testing.TB, io.WriteCloser, error) error) {
			srv := newPutObjectServer()
			c := newTestObjectClient(t, srv)

			transportErr := errors.New("any transport failure")

			srv.abortHandlerAfterRequest(n, transportErr)
			w, err := c.ObjectPutInit(ctx, anyValidHdr, anyValidSigner, anyValidOpts)
			if handleInit != nil {
				err = handleInit(t, w, err)
			}
			assertObjectStreamTransportErr(t, transportErr, err)
		}
		t.Run("on stream init", func(t *testing.T) {
			t.Skip("https://github.com/nspcc-dev/neofs-sdk-go/issues/649")
			test(t, 0, func(t testing.TB, w io.WriteCloser, err error) error {
				for err == nil {
					_, err = w.Write([]byte{1})
					time.Sleep(50 * time.Millisecond) // give the response time to come
				}
				require.ErrorContains(t, err, "header write")
				return err
			})
		})
		t.Run("after heading request", func(t *testing.T) {
			test := func(t testing.TB, withPayload bool) {
				test(t, 1, func(t testing.TB, w io.WriteCloser, err error) error {
					require.NoError(t, err)
					if withPayload {
						_, err = w.Write([]byte{1}) // gRPC client stream does not ACK each request
						if err == nil {
							// wait for the response
							err = w.Close()
						} // else it has already come and reflected in err
					} else {
						err = w.Close()
					}
					return err
				})
			}
			t.Run("with payload", func(t *testing.T) { test(t, true) })
			t.Run("without payload", func(t *testing.T) { test(t, false) })
		})
		t.Run("on payload transmission", func(t *testing.T) {
			for _, n := range []uint{0, 2, 10} {
				t.Run(fmt.Sprintf("after %d successes", n), func(t *testing.T) {
					test(t, 2+n, func(t testing.TB, w io.WriteCloser, err error) error {
						require.NoError(t, err)
						for range n {
							_, err = w.Write([]byte{1})
							require.NoError(t, err)
						}
						_, err = w.Write([]byte{1}) // gRPC client stream does not ACK each request
						if err == nil {
							// wait for the response
							err = w.Close()
						} // else it has already come and reflected in err
						return err
					})
				})
			}
		})
	})
	t.Run("no response message", func(t *testing.T) {
		t.Skip("https://github.com/nspcc-dev/neofs-sdk-go/issues/649")
		assertNoResponseErr := func(t testing.TB, err error) {
			_, ok := status.FromError(err)
			require.False(t, ok)
			require.EqualError(t, err, "server finished stream without response")
		}
		test := func(t testing.TB, n uint, assertStream func(testing.TB, io.WriteCloser, error)) {
			srv := newPutObjectServer()
			c := newTestObjectClient(t, srv)

			srv.abortHandlerAfterRequest(n, nil)
			w, err := c.ObjectPutInit(ctx, anyValidHdr, anyValidSigner, anyValidOpts)
			assertStream(t, w, err)
		}

		t.Run("on stream init", func(t *testing.T) {
			test(t, 0, func(t testing.TB, _ io.WriteCloser, err error) { assertNoResponseErr(t, err) })
		})
		t.Run("after heading request", func(t *testing.T) {
			test := func(t testing.TB, withPayload bool) {
				test(t, 1, func(t testing.TB, w io.WriteCloser, err error) {
					require.NoError(t, err)
					if withPayload {
						_, err = w.Write([]byte{1}) // gRPC client stream does not ACK each request
						if err == nil {
							// wait for the response
							err = w.Close()
						} // else it has already come and reflected in err
					} else {
						err = w.Close()
					}
					assertNoResponseErr(t, err)
				})
			}
			t.Run("with payload", func(t *testing.T) { test(t, true) })
			t.Run("without payload", func(t *testing.T) { test(t, false) })
		})
		t.Run("on chunk requests", func(t *testing.T) {
			for _, n := range []uint{0, 2, 10} {
				t.Run(fmt.Sprintf("after %d successes", n), func(t *testing.T) {
					test(t, 2+n, func(t testing.TB, w io.WriteCloser, err error) {
						require.NoError(t, err)
						for range n {
							_, err = w.Write([]byte{1})
							require.NoError(t, err)
						}
						_, err = w.Write([]byte{1}) // gRPC client stream does not ACK each request
						if err == nil {
							// wait for the response
							err = w.Close()
						} // else it has already come and reflected in err
						assertNoResponseErr(t, err)
					})
				})
			}
		})
	})
	t.Run("exec statistics", func(t *testing.T) {
		bind := func() (*testPutObjectServer, *Client, *[]collectedStatItem) {
			srv := newPutObjectServer()
			svc := newDefaultObjectService(t, srv)
			var collected []collectedStatItem
			handler := func(pub []byte, endpoint string, mtd stat.Method, dur time.Duration, err error) {
				collected = append(collected, collectedStatItem{pub: pub, endpoint: endpoint, mtd: mtd, dur: dur, err: err})
			}
			c := newCustomClient(t, func(prm *PrmInit) { prm.SetStatisticCallback(handler) }, nil, svc)
			assertDialStatistics(t, collected)
			collected = nil
			return srv, c, &collected
		}
		assertCommon := func(c *[]collectedStatItem) {
			collected := *c
			for i := range collected {
				require.Equal(t, testServerStateOnDial.pub, collected[i].pub)
				require.Equal(t, testServerEndpoint, collected[i].endpoint)
				require.Positive(t, collected[i].dur)
			}
		}
		t.Run("missing signer", func(t *testing.T) {
			_, c, cl := bind()
			_, err := c.ObjectPutInit(ctx, anyValidHdr, nil, anyValidOpts)
			require.ErrorIs(t, err, ErrMissingSigner)
			assertCommon(cl)
			collected := *cl
			require.Len(t, collected, 1)
			require.Equal(t, stat.MethodObjectPut, collected[0].mtd)
			require.Equal(t, err, collected[0].err)
		})
		t.Run("sign heading request failure", func(t *testing.T) {
			_, c, cl := bind()
			_, err := c.ObjectPutInit(ctx, anyValidHdr, usertest.FailSigner(anyValidSigner), anyValidOpts)
			require.ErrorContains(t, err, "header write")
			require.ErrorContains(t, err, "sign request")
			assertCommon(cl)
			collected := *cl
			require.Len(t, collected, 2)
			require.Equal(t, stat.MethodObjectPutStream, collected[0].mtd)
			require.ErrorContains(t, collected[0].err, "sign request")
			require.Equal(t, stat.MethodObjectPut, collected[1].mtd)
			require.Equal(t, err, collected[1].err)
		})
		t.Run("sign chunk request failure", func(t *testing.T) {
			_, c, cl := bind()
			w, err := c.ObjectPutInit(ctx, anyValidHdr, newNFailedSigner(anyValidSigner, signOneReqCalls+2), anyValidOpts)
			require.NoError(t, err)
			_, err = w.Write([]byte{1})
			require.NoError(t, err)
			_, err = w.Write([]byte{1})
			require.ErrorContains(t, err, "sign request")
			err = w.Close()
			require.ErrorContains(t, err, "sign request")
			assertCommon(cl)
			collected := *cl
			require.Len(t, collected, 2)
			require.Equal(t, stat.MethodObjectPut, collected[0].mtd)
			require.NoError(t, collected[0].err)
			require.Equal(t, stat.MethodObjectPutStream, collected[1].mtd)
			require.Equal(t, err, collected[1].err)
		})
		t.Run("transport failure", func(t *testing.T) {
			srv, c, cl := bind()
			transportErr := errors.New("any transport failure")
			srv.abortHandlerAfterRequest(3, transportErr)

			w, err := c.ObjectPutInit(ctx, anyValidHdr, anyValidSigner, anyValidOpts)
			require.NoError(t, err)
			for err == nil {
				_, err = w.Write([]byte{1})
				time.Sleep(50 * time.Millisecond) // give the response time to come
			}
			err = w.Close()
			assertObjectStreamTransportErr(t, transportErr, err)
			assertCommon(cl)
			collected := *cl
			require.Len(t, collected, 2)
			require.Equal(t, stat.MethodObjectPut, collected[0].mtd)
			require.NoError(t, collected[0].err)
			require.Equal(t, stat.MethodObjectPutStream, collected[1].mtd)
			require.Equal(t, err, collected[1].err)
		})
		t.Run("OK", func(t *testing.T) {
			srv, c, cl := bind()
			const sleepDur = 100 * time.Millisecond
			// duration is pretty short overall, but most likely larger than the exec time w/o sleep
			srv.setSleepDuration(sleepDur)

			w, err := c.ObjectPutInit(ctx, anyValidHdr, anyValidSigner, anyValidOpts)
			require.NoError(t, err)
			_, err = w.Write([]byte{1})
			require.NoError(t, err)
			err = w.Close()
			require.NoError(t, err)
			assertCommon(cl)
			collected := *cl
			require.Len(t, collected, 2)
			require.Equal(t, stat.MethodObjectPut, collected[0].mtd)
			require.NoError(t, collected[0].err)
			require.Equal(t, stat.MethodObjectPutStream, collected[1].mtd)
			require.NoError(t, err, collected[1].err)
			require.Greater(t, collected[1].dur, sleepDur)
		})
	})
}

type (
	// wraps [io.Reader] hiding [io.WriterTo]. It makes [io.Copy] use [io.ReaderFrom].
	ioReaderOnly struct {
		io.Reader
	}

	// returns [io.Reader] reading at most ln bytes per Read call.
	chunkReader struct {
		r  io.Reader
		ln int
	}
)

func (x chunkReader) Read(p []byte) (int, error) {
	return x.r.Read(p[:min(len(p), x.ln)])
}

func TestDefaultObjectWriter_ReadFrom(t *testing.T) {
	var (
		anyValidOpts   PrmObjectPutInit
		ctx            = context.Background()
		anyValidHdr    = objecttest.Object()
		anyValidSigner = usertest.User()
	)

	t.Run("payloads", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			payloadLen uint
		}{
			{name: "no payload", payloadLen: 0},
			{name: "one byte", payloadLen: 1},
			// chunk length varint boundary
			{name: "127B", payloadLen: 127},
			{name: "128B", payloadLen: 128},
			{name: "3MB-1", payloadLen: 3<<20 - 1},
			{name: "3MB", payloadLen: 3 << 20},
			{name: "3MB+1", payloadLen: 3<<20 + 1},
			{name: "6MB", payloadLen: 6 << 20},
			{name: "6MB+1", payloadLen: 6<<20 + 1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var (
					srv     = newPutObjectServer()
					c       = newTestObjectClient(t, srv)
					payload = testutil.RandByteSlice(tc.payloadLen)
					hdr     = anyValidHdr
				)
				hdr.SetPayloadSize(uint64(tc.payloadLen))

				srv.checkRequestHeader(hdr)
				srv.checkRequestPayload(payload)
				srv.authenticateRequest(anyValidSigner)

				w, err := c.ObjectPutInit(ctx, hdr, anyValidSigner, anyValidOpts)
				require.NoError(t, err)

				n, err := io.Copy(w, ioReaderOnly{bytes.NewReader(payload)})
				require.NoError(t, err)
				require.EqualValues(t, tc.payloadLen, n)
				require.NoError(t, w.Close())

				t.Run("unsigned local requests", func(t *testing.T) {
					c.SkipSignatureForLocalRequests()

					opts := anyValidOpts
					opts.MarkLocal()

					srv.requireUnsignedRequest()
					srv.checkRequestLocal()

					w, err := c.ObjectPutInit(ctx, hdr, anyValidSigner, opts)
					require.NoError(t, err)

					n, err := io.Copy(w, ioReaderOnly{bytes.NewReader(payload)})
					require.NoError(t, err)
					require.EqualValues(t, tc.payloadLen, n)
					require.NoError(t, w.Close())
				})
			})
		}
	})

	t.Run("small buffer reads", func(t *testing.T) {
		var (
			srv     = newPutObjectServer()
			c       = newTestObjectClient(t, srv)
			payload = testutil.RandByteSlice(4 << 20)
			hdr     = anyValidHdr
		)
		hdr.SetPayloadSize(uint64(len(payload)))

		srv.checkRequestPayload(payload)
		w, err := c.ObjectPutInit(ctx, hdr, anyValidSigner, anyValidOpts)
		require.NoError(t, err)

		n, err := io.Copy(w, ioReaderOnly{chunkReader{r: bytes.NewReader(payload), ln: 64 << 10}})
		require.NoError(t, err)
		require.EqualValues(t, len(payload), n)
		require.NoError(t, w.Close())
		require.Equal(t, []int{3 << 20, 1 << 20}, srv.reqChunkLens)
	})

	t.Run("small sign buffer", func(t *testing.T) {
		// sign buffer smaller than a chunk message: ReadFrom allocates its own
		// buffer keeping max-size chunks
		var (
			srv     = newPutObjectServer()
			c       = newCustomClient(t, func(prm *PrmInit) { prm.SetSignMessageBufferSizes(1 << 10) }, nil, newDefaultObjectService(t, srv))
			payload = testutil.RandByteSlice(4 << 20)
			hdr     = anyValidHdr
		)
		hdr.SetPayloadSize(uint64(len(payload)))

		srv.checkRequestPayload(payload)
		srv.authenticateRequest(anyValidSigner)
		w, err := c.ObjectPutInit(ctx, hdr, anyValidSigner, anyValidOpts)
		require.NoError(t, err)

		n, err := io.Copy(w, ioReaderOnly{bytes.NewReader(payload)})
		require.NoError(t, err)
		require.EqualValues(t, len(payload), n)
		require.NoError(t, w.Close())
		require.Equal(t, []int{3 << 20, 1 << 20}, srv.reqChunkLens)
	})

	t.Run("chunk length capped by known payload size", func(t *testing.T) {
		// the header declares a size smaller than the default max chunk, so ReadFrom
		// must not allocate/emit chunks larger than that.
		var (
			srv     = newPutObjectServer()
			c       = newTestObjectClient(t, srv)
			payload = testutil.RandByteSlice(4 << 20)
			hdr     = anyValidHdr
		)
		hdr.SetPayloadSize(1 << 20)

		srv.checkRequestPayload(payload)
		w, err := c.ObjectPutInit(ctx, hdr, anyValidSigner, anyValidOpts)
		require.NoError(t, err)

		n, err := io.Copy(w, ioReaderOnly{bytes.NewReader(payload)})
		require.NoError(t, err)
		require.EqualValues(t, len(payload), n)
		require.NoError(t, w.Close())
		require.Equal(t, []int{1 << 20, 1 << 20, 1 << 20, 1 << 20}, srv.reqChunkLens)
	})

	t.Run("reader failure", func(t *testing.T) {
		var (
			srv     = newPutObjectServer()
			c       = newTestObjectClient(t, srv)
			payload = testutil.RandByteSlice(512)
			readErr = errors.New("test read failure")
			hdr     = anyValidHdr
		)
		hdr.SetPayloadSize(uint64(len(payload)))

		srv.checkRequestPayload(payload)
		w, err := c.ObjectPutInit(ctx, hdr, anyValidSigner, anyValidOpts)
		require.NoError(t, err)

		n, err := w.(io.ReaderFrom).ReadFrom(io.MultiReader(bytes.NewReader(payload), iotest.ErrReader(readErr)))
		require.ErrorIs(t, err, readErr)
		require.EqualValues(t, len(payload), n)
		require.NoError(t, w.Close())
	})

	t.Run("reader failure along with data", func(t *testing.T) {
		// like net/http request body shorter than Content-Length: the last data
		// comes along with the error, and the next read returns io.EOF
		var (
			srv     = newPutObjectServer()
			c       = newTestObjectClient(t, srv)
			payload = testutil.RandByteSlice(512)
			readErr = errors.New("test read failure")
			hdr     = anyValidHdr
		)
		hdr.SetPayloadSize(uint64(2 * len(payload)))

		srv.authenticateRequest(anyValidSigner)
		w, err := c.ObjectPutInit(ctx, hdr, anyValidSigner, anyValidOpts)
		require.NoError(t, err)

		r := &dataErrOnceReader{data: payload, err: readErr}
		n, err := w.(io.ReaderFrom).ReadFrom(r)
		require.ErrorIs(t, err, readErr)
		// the data is read, so it is counted even though it is not sent
		require.EqualValues(t, len(payload), n)
		require.Equal(t, 1, r.reads)

		require.NoError(t, w.Close())
		// the data read along with the failure is not sent
		require.Empty(t, srv.reqChunkLens)
	})

	t.Run("EOF along with data", func(t *testing.T) {
		var (
			srv     = newPutObjectServer()
			c       = newTestObjectClient(t, srv)
			payload = testutil.RandByteSlice(512)
			hdr     = anyValidHdr
		)
		hdr.SetPayloadSize(uint64(2 * len(payload)))

		srv.checkRequestPayload(payload)
		srv.authenticateRequest(anyValidSigner)
		w, err := c.ObjectPutInit(ctx, hdr, anyValidSigner, anyValidOpts)
		require.NoError(t, err)

		r := &dataErrOnceReader{data: payload, err: io.EOF}
		n, err := w.(io.ReaderFrom).ReadFrom(r)
		require.NoError(t, err)
		require.EqualValues(t, len(payload), n)
		// the reader is not touched after EOF
		require.Equal(t, 1, r.reads)
		require.NoError(t, w.Close())
	})
}

func TestDefaultObjectWriter_KeepTimeoutError(t *testing.T) {
	for _, tc := range []struct {
		name  string
		write func(*DefaultObjectWriter) error
	}{
		{name: "Write", write: func(w *DefaultObjectWriter) error {
			_, err := w.Write([]byte("Hello, world!"))
			return err
		}},
		{name: "ReadFrom", write: func(w *DefaultObjectWriter) error {
			_, err := w.ReadFrom(strings.NewReader("Hello, world!"))
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)

			var statErr error
			w := &DefaultObjectWriter{
				ctx:               ctx,
				cancelCtxStream:   cancel,
				stream:            stalledTestStream{ctx: ctx},
				singleMsgTimeout:  10 * time.Millisecond,
				streamID:          1,
				bufferPool:        &sync.Pool{New: func() any { return new([]byte) }},
				statisticCallback: func(_ time.Duration, err error) { statErr = err },
			}

			for range 2 {
				err := tc.write(w)
				require.ErrorIs(t, err, context.DeadlineExceeded)
				require.NotErrorIs(t, err, context.Canceled)
			}

			require.ErrorIs(t, w.Close(), context.DeadlineExceeded)
			require.ErrorIs(t, statErr, context.DeadlineExceeded)
			require.NotErrorIs(t, statErr, context.Canceled)
		})
	}
}

// dataErrOnceReader returns data along with err on the first read and io.EOF
// on the next ones.
type dataErrOnceReader struct {
	data  []byte
	err   error
	reads int
}

func (x *dataErrOnceReader) Read(p []byte) (int, error) {
	x.reads++
	if x.reads > 1 {
		return 0, io.EOF
	}
	return copy(p, x.data), x.err
}
