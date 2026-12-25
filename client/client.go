package client

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/nspcc-dev/neo-go/pkg/crypto/keys"
	neofscrypto "github.com/nspcc-dev/neofs-sdk-go/crypto"
	neofsecdsa "github.com/nspcc-dev/neofs-sdk-go/crypto/ecdsa"
	"github.com/nspcc-dev/neofs-sdk-go/internal/uriutil"
	protoaccounting "github.com/nspcc-dev/neofs-sdk-go/proto/accounting"
	protocontainer "github.com/nspcc-dev/neofs-sdk-go/proto/container"
	protonetmap "github.com/nspcc-dev/neofs-sdk-go/proto/netmap"
	protoobject "github.com/nspcc-dev/neofs-sdk-go/proto/object"
	protorefs "github.com/nspcc-dev/neofs-sdk-go/proto/refs"
	protoreputation "github.com/nspcc-dev/neofs-sdk-go/proto/reputation"
	protosession "github.com/nspcc-dev/neofs-sdk-go/proto/session"
	"github.com/nspcc-dev/neofs-sdk-go/stat"
	"github.com/nspcc-dev/neofs-sdk-go/version"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
)

const (
	// max GRPC message size.
	defaultBufferSize       = 4194304 // 4MB
	defaultStreamMsgTimeout = 10 * time.Second
)

// Client represents virtual connection to the NeoFS network to communicate
// with NeoFS server using NeoFS API protocol. It is designed to provide
// an abstraction interface from the protocol details of data transfer over
// a network in NeoFS.
//
// Client can be created using [New].
// Before executing the NeoFS operations using the Client, connection to the
// server MUST BE correctly established (see [Client.Dial] method and pay attention
// to the mandatory parameters). Using the Client before connecting have
// been established can lead to a panic. After the work, the Client SHOULD BE
// closed (see [Client.Close] method): it frees internal and system resources which were
// allocated for the period of work of the Client. Calling [Client.Dial]/[Client.Close] method
// during the communication process step strongly discouraged as it leads to
// undefined behavior.
//
// Each method which produces a NeoFS API call may return a server response.
// Status responses are returned in the result structure, and can be cast
// to built-in error instance (or in the returned error if the client is
// configured accordingly). Certain statuses can be checked using [apistatus]
// and standard [errors] packages.
// All possible responses are documented in methods, however, some may be
// returned from all of them (pay attention to the presence of the pointer sign):
//   - *[apistatus.ServerInternal] on internal server error;
//   - *[apistatus.NodeUnderMaintenance] if a server is under maintenance;
//   - *[apistatus.RequestExpired] if request is expired.
//
// Client MUST NOT be copied by value: use pointer to Client instead.
//
// See client package overview to get some examples.
type Client struct {
	prm PrmInit

	conn *grpc.ClientConn
	// based on conn
	accounting protoaccounting.AccountingServiceClient
	container  protocontainer.ContainerServiceClient
	netmap     protonetmap.NetmapServiceClient
	object     protoobject.ObjectServiceClient
	reputation protoreputation.ReputationServiceClient
	session    protosession.SessionServiceClient

	endpoint string
	nodeKey  []byte

	apiVersion *protorefs.Version
	netMagic   uint64

	buffers *sync.Pool

	streamTimeout time.Duration

	skipSignatureForLocalRequests bool
}

// New creates an instance of Client initialized with the given parameters.
//
// See docs of [PrmInit] methods for details. See also [Client.DialEndpoint]/[Client.Close].
func New(prm PrmInit) (*Client, error) {
	var c = new(Client)
	signer, err := randSigner()
	if err != nil {
		return nil, err
	}

	prm.signer = signer

	if prm.buffers != nil {
		c.buffers = prm.buffers
	} else {
		size := prm.signMessageBufferSizes
		if size == 0 {
			size = defaultBufferSize
		}

		c.buffers = newByteBufferPool(size)
	}

	if prm.streamTimeoutSet {
		if prm.streamTimeout <= 0 {
			return nil, ErrNonPositiveTimeout
		}
		c.streamTimeout = prm.streamTimeout
	} else {
		c.streamTimeout = defaultStreamMsgTimeout
	}

	c.prm = prm
	return c, nil
}

// SkipSignatureForLocalRequests configures Client to omit signatures from
// object requests with TTL=1.
//
// The caller MUST only call it when the transport authenticates the request
// author. Must be called before Client is used concurrently.
//
// Experimental: disabling signing weakens request authentication unless the
// transport authenticates request authors. It is not recommended for use by
// regular apps.
func (c *Client) SkipSignatureForLocalRequests() {
	c.skipSignatureForLocalRequests = true
}

func (c *Client) shouldSignRequest(ttl uint32) bool {
	return ttl != localRequestTTL || !c.skipSignatureForLocalRequests
}

func (c *Client) setConn(conn *grpc.ClientConn) {
	c.conn = conn
	c.accounting = protoaccounting.NewAccountingServiceClient(conn)
	c.container = protocontainer.NewContainerServiceClient(conn)
	c.netmap = protonetmap.NewNetmapServiceClient(conn)
	c.object = protoobject.NewObjectServiceClient(conn)
	c.reputation = protoreputation.NewReputationServiceClient(conn)
	c.session = protosession.NewSessionServiceClient(conn)
}

// DialEndpoint establishes a connection to the server from the NeoFS network.
// Returns an error describing failure reason. If failed, the Client
// SHOULD NOT be used.
//
// One-time method call during application start-up stage is expected.
// Calling multiple times leads to undefined behavior.
//
// See also [Client.Close].
func (c *Client) DialEndpoint(ctx context.Context, endpoint string) error {
	addr, withTLS, err := uriutil.Parse(endpoint)
	if err != nil {
		return fmt.Errorf("invalid server URI: %w", err)
	}

	c.endpoint = endpoint

	var creds credentials.TransportCredentials
	if withTLS {
		creds = credentials.NewTLS(c.prm.tlsConfig)
	} else {
		creds = insecure.NewCredentials()
	}

	// TODO: copy-pasted from neofs-api-go. Replace deprecated func with
	//  grpc.NewClient. This was not done because some options are no longer
	//  supported. Review carefully and make a proper transition.
	//nolint:staticcheck
	conn, err := grpc.DialContext(ctx, addr,
		grpc.WithTransportCredentials(creds),
		grpc.WithReturnConnectionError(),
		grpc.FailOnNonTempDialError(true),
		grpc.WithContextDialer(c.prm.customConnFunc),
		grpc.WithReadBufferSize(256*1024),
		grpc.WithWriteBufferSize(256*1024),
	)
	if err != nil {
		return fmt.Errorf("gRPC dial: %w", err)
	}

	c.setConn(conn)

	if err = c.fetchNodeKeyAndAPI(ctx); err != nil {
		_ = conn.Close()
		c.conn = nil
		return err
	}

	return nil
}

// Dial establishes a connection to the server from the NeoFS network.
// Returns an error describing failure reason. If failed, the Client
// SHOULD NOT be used.
//
// Uses the context specified by [PrmDial.SetContext] if it was called with non-nil
// argument, otherwise [context.Background] is used. Dial returns context
// errors, see [context] package docs for details.
//
// Panics if required parameters are set incorrectly, look carefully
// at the method documentation.
//
// One-time method call during application start-up stage is expected.
// Calling multiple times leads to undefined behavior.
//
// Return client errors:
//   - [ErrMissingServer]
//   - [ErrNonPositiveTimeout]
//
// See also [Client.Close].
//
// Deprecated: use [Client.DialEndpoint] instead.
//
// nolint:contextcheck
func (c *Client) Dial(prm PrmDial) error {
	if prm.endpoint == "" {
		return ErrMissingServer
	}

	if prm.timeoutDialSet {
		if prm.timeoutDial <= 0 {
			return ErrNonPositiveTimeout
		}
	} else {
		prm.timeoutDial = 5 * time.Second
	}

	if prm.streamTimeoutSet {
		if prm.streamTimeout <= 0 {
			return ErrNonPositiveTimeout
		}
		c.streamTimeout = prm.streamTimeout
	} else {
		c.streamTimeout = defaultStreamMsgTimeout
	}

	if prm.parentCtx == nil {
		prm.parentCtx = context.Background()
	}

	ctx, cancel := context.WithTimeout(prm.parentCtx, prm.timeoutDial)
	defer cancel()

	c.prm.tlsConfig = prm.tlsConfig

	return c.DialEndpoint(ctx, prm.endpoint)
}

func (c *Client) fetchNodeKeyAndAPI(ctx context.Context) error {
	endpointInfo, err := c.EndpointInfo(ctx, PrmEndpointInfo{compatAPI: true})
	if err != nil {
		return err
	}

	c.nodeKey = endpointInfo.NodeInfo().PublicKey()

	var (
		nodeAPI   = endpointInfo.LatestVersion()
		clientAPI = version.Current()
	)

	if nodeAPI.Compare(clientAPI) < 0 {
		clientAPI = nodeAPI
	}
	c.apiVersion = clientAPI.ProtoMessage()

	if newSignatureScheme(c.apiVersion) {
		netInfo, err := c.NetworkInfo(ctx, PrmNetworkInfo{})
		if err != nil {
			return err
		}

		c.netMagic = netInfo.MagicNumber()
	}

	return nil
}

// Conn returns underlying gRPC connection to the configured endpoint. Must not
// be called before successful [Client.Dial]. Conn is not intended for normal
// use, but may be required to use services not supported by the Client.
func (c *Client) Conn() *grpc.ClientConn { return c.conn }

// Close closes underlying connection to the NeoFS server. Implements [io.Closer].
// Can be called concurrently to server operations in other goroutines: in this
// case they are likely to fail due to a connection error.
//
// One-time method call during application shutdown stage (after [Client.Dial])
// is expected. Calling multiple times leads to undefined behavior.
//
// See also [Client.Dial].
func (c *Client) Close() error {
	var err error

	if c.conn != nil {
		err = c.conn.Close()
	}
	return err
}

func (c *Client) sendStatistic(m stat.Method, dur time.Duration, err error) {
	c.prm.statisticCallback(c.nodeKey, c.endpoint, m, dur, err)
}

// PrmInit groups initialization parameters of Client instances.
//
// See also [New].
type PrmInit struct {
	signer neofscrypto.Signer

	statisticCallback stat.OperationCallback

	signMessageBufferSizes uint64
	buffers                *sync.Pool

	tlsConfig *tls.Config

	streamTimeoutSet bool
	streamTimeout    time.Duration

	customConnFunc connFunc
}

// SetSignMessageBufferSizes sets single buffer size to the buffers pool inside client.
// This pool are using in GRPC message signing process and helps to reduce memory allocations.
func (x *PrmInit) SetSignMessageBufferSizes(size uint64) {
	x.signMessageBufferSizes = size
}

// SetSignMessageBuffers sets buffers which are using in GRPC message signing process and helps to reduce memory allocations.
func (x *PrmInit) SetSignMessageBuffers(buffers *sync.Pool) {
	x.buffers = buffers
}

// SetStatisticCallback makes the Client to pass [stat.OperationCallback] for the external statistic.
func (x *PrmInit) SetStatisticCallback(statisticCallback stat.OperationCallback) {
	x.statisticCallback = statisticCallback
}

// SetTLSConfig sets [tls.Config] to open TLS client connection
// to the NeoFS server. Nil (default) means insecure connection.
func (x *PrmInit) SetTLSConfig(tlsConfig *tls.Config) {
	x.tlsConfig = tlsConfig
}

// SetStreamTimeout sets the timeout for individual operations in streaming RPC.
// MUST BE positive. If not called, 10s timeout will be used by default.
func (x *PrmInit) SetStreamTimeout(timeout time.Duration) {
	x.streamTimeoutSet = true
	x.streamTimeout = timeout
}

// allows to override default gRPC dialer for testing. The func must not be nil.
func (x *PrmInit) setDialFunc(connFunc connFunc) {
	if connFunc == nil {
		panic("nil func does not override the default")
	}
	x.customConnFunc = connFunc
}

type connFunc = func(ctx context.Context, addr string) (net.Conn, error)

// PrmDial groups connection parameters for the Client.
//
// See also [Client.Dial].
//
// Deprecated: use [PrmInit] with [Client.DialEndpoint], any settings here
// currently override [PrmInit].
type PrmDial struct {
	endpoint string

	tlsConfig *tls.Config

	timeoutDialSet bool
	timeoutDial    time.Duration

	streamTimeoutSet bool
	streamTimeout    time.Duration

	parentCtx context.Context
}

// SetServerURI sets server URI in the NeoFS network.
// Required parameter.
//
// Format of the URI:
//
//	[scheme://]host[:port]
//
// Supported schemes:
//
//	grpc
//	grpcs
//
// If scheme is specified without a port, port 80 (grpc) or 443 (grpcs) is
// used by default.
//
// See also [PrmDial.SetTLSConfig].
func (x *PrmDial) SetServerURI(endpoint string) {
	x.endpoint = endpoint
}

// SetTLSConfig sets [tls.Config] to open TLS client connection
// to the NeoFS server. Nil (default) means insecure connection.
//
// See also [PrmDial.SetServerURI].
func (x *PrmDial) SetTLSConfig(tlsConfig *tls.Config) {
	x.tlsConfig = tlsConfig
}

// SetTimeout sets the timeout for connection to be established.
// MUST BE positive. If not called, 5s timeout will be used by default.
func (x *PrmDial) SetTimeout(timeout time.Duration) {
	x.timeoutDialSet = true
	x.timeoutDial = timeout
}

// SetStreamTimeout sets the timeout for individual operations in streaming RPC.
// MUST BE positive. If not called, 10s timeout will be used by default.
func (x *PrmDial) SetStreamTimeout(timeout time.Duration) {
	x.streamTimeoutSet = true
	x.streamTimeout = timeout
}

// SetContext allows to specify optional base context within which connection
// should be established.
//
// Context SHOULD NOT be nil.
func (x *PrmDial) SetContext(ctx context.Context) {
	x.parentCtx = ctx
}

// NewGRPC constructs Client from the provided gRPC connection with options.
// Resulting client is ready for RPCs, [Client.Dial] must not be called for it.
// All requests, except ops accepting signer parameter, are signed with
// randomized private key in [neofscrypto.ECDSA_DETERMINISTIC_SHA256] scheme.
//
// The signBufPool is optional. If provided, it must contain/generate objects of
// *[]byte type. By default, it pools 4MB byte slices.
//
// The streamMsgTimeout must not be negative. It defaults to 10s when zero.
//
// Experimental: the function focuses on SN system needs and is not recommended
// for use by regular apps. May be removed in future releases.
func NewGRPC(ctx context.Context, conn *grpc.ClientConn, signBufPool *sync.Pool, streamMsgTimeout time.Duration) (*Client, error) {
	if streamMsgTimeout < 0 {
		panic(fmt.Sprintf("negative stream message timeout %v", streamMsgTimeout))
	}
	if signBufPool == nil {
		signBufPool = newByteBufferPool(defaultBufferSize)
	}
	signer, err := randSigner()
	if err != nil {
		return nil, err
	}
	if streamMsgTimeout == 0 {
		streamMsgTimeout = defaultStreamMsgTimeout
	}
	c := &Client{
		prm: PrmInit{
			signer: signer,
		},
		buffers:       signBufPool,
		streamTimeout: streamMsgTimeout,
	}
	c.setConn(conn)

	err = c.fetchNodeKeyAndAPI(ctx)
	if err != nil {
		return nil, err
	}

	return c, nil
}

func randSigner() (neofscrypto.Signer, error) {
	pk, err := keys.NewPrivateKey()
	if err != nil {
		return nil, fmt.Errorf("private key: %w", err)
	}
	return neofsecdsa.SignerRFC6979(pk.PrivateKey), nil
}

func newByteBufferPool(ln uint64) *sync.Pool {
	return &sync.Pool{
		New: func() any {
			b := make([]byte, ln)
			return &b
		},
	}
}

func multipleReqSignatures(v *protorefs.Version) bool {
	return v == nil || v.Major < 2 || (v.Major == 2 && v.Minor < 26)
}

func validUntilIsSupported(v *protorefs.Version) bool {
	return v != nil && (v.Major == 2 && v.Minor >= 28 || v.Major > 2)
}

func orderedStream(v *protorefs.Version) bool {
	return apiVersionGE(v, 2, 29)
}

func newSignatureScheme(v *protorefs.Version) bool {
	return apiVersionGE(v, 2, 29)
}

func validUntilTime(ctx context.Context, v *protorefs.Version) uint64 {
	if !validUntilIsSupported(v) {
		// request must have nothing about validity time, it is the same
		// as attaching zero time
		return 0
	}

	const defaultDeadline = 300 // in seconds

	deadline, ok := ctx.Deadline()
	if !ok {
		return uint64(time.Now().Unix() + defaultDeadline)
	}

	return ceilUnixSeconds(deadline)
}

// NeoFS rejects requests at the start of the encoded second. Round up so
// the request stays valid until the precise deadline enforced locally.
func ceilUnixSeconds(deadline time.Time) uint64 {
	sec := uint64(deadline.Unix())
	if deadline.Nanosecond() != 0 {
		sec++
	}
	return sec
}
