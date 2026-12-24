package pool

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/nspcc-dev/neofs-sdk-go/accounting"
	sdkClient "github.com/nspcc-dev/neofs-sdk-go/client"
	apistatus "github.com/nspcc-dev/neofs-sdk-go/client/status"
	"github.com/nspcc-dev/neofs-sdk-go/container"
	cid "github.com/nspcc-dev/neofs-sdk-go/container/id"
	neofscrypto "github.com/nspcc-dev/neofs-sdk-go/crypto"
	"github.com/nspcc-dev/neofs-sdk-go/eacl"
	"github.com/nspcc-dev/neofs-sdk-go/internal/uriutil"
	"github.com/nspcc-dev/neofs-sdk-go/netmap"
	"github.com/nspcc-dev/neofs-sdk-go/object"
	oid "github.com/nspcc-dev/neofs-sdk-go/object/id"
	"github.com/nspcc-dev/neofs-sdk-go/session"
	"github.com/nspcc-dev/neofs-sdk-go/stat"
	"github.com/nspcc-dev/neofs-sdk-go/user"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/status"
)

const (
	// max GRPC message size.
	defaultBufferSize = 4194304 // 4MB

	defaultNodeSessionCacheSize = 100

	// readAttempts limits nodes tried by a single read operation, see [retryRead].
	readAttempts = 3
)

type sdkClientInterface interface {
	DialEndpoint(ctx context.Context, endpoint string) error

	BalanceGet(ctx context.Context, prm sdkClient.PrmBalanceGet) (accounting.Decimal, error)

	ContainerPut(ctx context.Context, cont container.Container, signer neofscrypto.Signer, prm sdkClient.PrmContainerPut) (cid.ID, error)
	ContainerGet(ctx context.Context, id cid.ID, prm sdkClient.PrmContainerGet) (container.Container, error)
	ContainerList(ctx context.Context, ownerID user.ID, prm sdkClient.PrmContainerList) ([]cid.ID, error)
	ContainerDelete(ctx context.Context, id cid.ID, signer neofscrypto.Signer, prm sdkClient.PrmContainerDelete) error
	ContainerEACL(ctx context.Context, id cid.ID, prm sdkClient.PrmContainerEACL) (eacl.Table, error)
	ContainerSetEACL(ctx context.Context, table eacl.Table, signer user.Signer, prm sdkClient.PrmContainerSetEACL) error
	SetContainerAttribute(ctx context.Context, prm sdkClient.SetContainerAttributeParameters, prmSig neofscrypto.Signature, opts sdkClient.SetContainerAttributeOptions) error
	RemoveContainerAttribute(ctx context.Context, prm sdkClient.RemoveContainerAttributeParameters, prmSig neofscrypto.Signature, opts sdkClient.RemoveContainerAttributeOptions) error
	AddContainerAttribute(ctx context.Context, signer neofscrypto.Signer, cnr cid.ID, attribute string, value string, containerRevision uint64, opts *sdkClient.AddContainerAttributeOptions) error
	DeleteContainerAttribute(ctx context.Context, signer neofscrypto.Signer, cnr cid.ID, attribute string, containerRevision uint64, opts *sdkClient.DeleteContainerAttributeOptions) error

	NetworkInfo(ctx context.Context, prm sdkClient.PrmNetworkInfo) (netmap.NetworkInfo, error)
	NetMapSnapshot(ctx context.Context, prm sdkClient.PrmNetMapSnapshot) (netmap.NetMap, error)

	ObjectPutInit(ctx context.Context, hdr object.Object, signer user.Signer, prm sdkClient.PrmObjectPutInit) (sdkClient.ObjectWriter, error)
	ObjectGetInit(ctx context.Context, containerID cid.ID, objectID oid.ID, signer user.Signer, prm sdkClient.PrmObjectGet) (object.Object, *sdkClient.PayloadReader, error)
	ObjectHead(ctx context.Context, containerID cid.ID, objectID oid.ID, signer user.Signer, prm sdkClient.PrmObjectHead) (*object.Object, error)
	ObjectDelete(ctx context.Context, containerID cid.ID, objectID oid.ID, signer user.Signer, prm sdkClient.PrmObjectDelete) (oid.ID, error)
	SearchObjects(ctx context.Context, containerID cid.ID, filters object.SearchFilters, attrs []string, cursor string, signer neofscrypto.Signer, opts sdkClient.SearchObjectsOptions) ([]sdkClient.SearchResultItem, string, error)

	SessionCreate(ctx context.Context, signer user.Signer, prm sdkClient.PrmSessionCreate) (*sdkClient.ResSessionCreate, error)

	EndpointInfo(ctx context.Context, prm sdkClient.PrmEndpointInfo) (*sdkClient.ResEndpointInfo, error)
}

type sdkClientWrapper struct {
	sdkClientInterface

	nodeSession nodeSessionContainer
	addr        string
	cache       *sessionCache
}

// NetworkInfo calls the underlying client and remembers the received epoch to
// detect expired session tokens.
func (c *sdkClientWrapper) NetworkInfo(ctx context.Context, prm sdkClient.PrmNetworkInfo) (netmap.NetworkInfo, error) {
	ni, err := c.sdkClientInterface.NetworkInfo(ctx, prm)
	if err == nil {
		c.cache.updateEpoch(ni.CurrentEpoch())
	}

	return ni, err
}

// nodeSessionContainer represents storage for a session tokens. It contains only basics session info: id, pub key, expiration.
// This tokens are used for the final session tokens creation for specific verb. This token is 1:1 for each public key in the node.
// Should be stored until token not expired.
type nodeSessionContainer interface {
	SetNodeSession(*session.Object, neofscrypto.PublicKey)
	GetNodeSession(neofscrypto.PublicKey) *session.Object
	DeleteNodeSession(uuid.UUID)
	ResetSessions()
}

// client represents virtual connection to the single NeoFS network endpoint from which Pool is formed.
// This interface is expected to have exactly one production implementation - clientWrapper.
// Others are expected to be for test purposes only.
type internalClient interface {
	clientStatus
	nodeSessionContainer
	io.Closer

	// address returns the address of the endpoint.
	address() string
	// see clientWrapper.dial.
	dial(ctx context.Context) error
	// see clientWrapper.restartIfUnhealthy.
	restartIfUnhealthy(ctx context.Context) bool

	getClient() (sdkClientInterface, error)
	getRawClient() (*sdkClient.Client, error)
}

// clientStatus provide access to some metrics for connection.
type clientStatus interface {
	// isHealthy checks if the connection can handle requests.
	isHealthy() bool
	// setUnhealthy marks client as unhealthy.
	setUnhealthy()
	// onHealthChange sets handler of health status changes. Must be called
	// before concurrent use of the client.
	onHealthChange(func())
	// transportDown checks if the connection is broken or being (re-)established.
	// Unlike the health status, it recovers on its own.
	transportDown() bool
}

// errPoolClientUnhealthy is an error to indicate that client in pool is unhealthy.
var errPoolClientUnhealthy = errors.New("pool client unhealthy")

// ErrUnhealthy can be returned from any [Pool] method when there are no good
// connections available to it and therefore no action can be performed.
// Usually this error is transient, pool tries to establish new connections if
// and when it can.
var ErrUnhealthy = errors.New("no healthy client")

type errorThrottler interface {
	Allow() bool
	Current() int64
}

// fakeThrottler doesn't limit or count any errors.
type fakeThrottler struct{}

func (fakeThrottler) Allow() bool    { return true }
func (fakeThrottler) Current() int64 { return 0 }

// clientStatusMonitor count error rate and other statistics for connection.
type clientStatusMonitor struct {
	healthy       *atomic.Bool
	healthChanged func()
	errThr        errorThrottler
}

func newClientStatusMonitor(errorThreshold uint32, thresholdWindowSize time.Duration) clientStatusMonitor {
	m := clientStatusMonitor{
		healthy: &atomic.Bool{},
		errThr:  newSlidingWindow(thresholdWindowSize, int64(errorThreshold)),
	}

	m.healthy.Store(true)
	return m
}

func newNoopClientStatusMonitor() clientStatusMonitor {
	m := clientStatusMonitor{
		healthy: &atomic.Bool{},
		errThr:  fakeThrottler{},
	}

	m.healthy.Store(true)
	return m
}

// clientWrapper is used by default, alternative implementations are intended for testing purposes only.
type clientWrapper struct {
	clientMutex sync.RWMutex
	client      *sdkClient.Client
	prm         wrapperPrm

	clientStatusMonitor
	statisticCallback stat.OperationCallback

	nodeSessionCache *sessionCache
}

// wrapperPrm is params to create clientWrapper.
type wrapperPrm struct {
	address                  string
	signer                   neofscrypto.Signer
	dialTimeout              time.Duration
	streamTimeout            time.Duration
	singleNode               bool
	errorThreshold           uint32
	errorThresholdWindowSize time.Duration
	statisticCallback        stat.OperationCallback
	buffers                  *sync.Pool
	nodeSessionCacheSize     int
	epoch                    *atomic.Uint64
}

// getNewClient returns a new [sdkClient.Client] instance using internal parameters.
func (x *wrapperPrm) getNewClient(statisticCallback stat.OperationCallback) (*sdkClient.Client, error) {
	var prmInit sdkClient.PrmInit
	prmInit.SetStatisticCallback(statisticCallback)
	prmInit.SetSignMessageBuffers(x.buffers)
	prmInit.SetStreamTimeout(x.streamTimeout)

	return sdkClient.New(prmInit)
}

// newWrapper creates a clientWrapper that implements the client interface.
func newWrapper(prm wrapperPrm) (*clientWrapper, error) {
	cacheSize := prm.nodeSessionCacheSize
	if cacheSize == 0 {
		cacheSize = defaultNodeSessionCacheSize
	}

	epoch := prm.epoch
	if epoch == nil {
		epoch = new(atomic.Uint64)
	}

	cache, err := newCache(cacheSize, epoch)
	if err != nil {
		return nil, fmt.Errorf("cacheNodeSessions: %w", err)
	}

	res := &clientWrapper{
		statisticCallback: prm.statisticCallback,
		nodeSessionCache:  cache,
	}

	if prm.singleNode {
		res.clientStatusMonitor = newNoopClientStatusMonitor()
	} else {
		res.clientStatusMonitor = newClientStatusMonitor(prm.errorThreshold, prm.errorThresholdWindowSize)
	}

	res.prm = prm

	// integrate clientWrapper middleware to handle errors and wrapped client health.
	cl, err := prm.getNewClient(res.statisticMiddleware)
	if err != nil {
		return nil, err
	}

	res.client = cl

	return res, nil
}

func (c *clientWrapper) statisticMiddleware(nodeKey []byte, endpoint string, method stat.Method, duration time.Duration, err error) {
	c.updateErrorRate(err)

	if c.statisticCallback != nil {
		c.statisticCallback(nodeKey, endpoint, method, duration, err)
	}
}

// dial establishes a connection to the server from the NeoFS network.
// Returns an error describing failure reason. If failed, the client
// SHOULD NOT be used.
func (c *clientWrapper) dial(ctx context.Context) error {
	cl, err := c.getClient()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, c.prm.dialTimeout)
	defer cancel()

	if err = cl.DialEndpoint(ctx, c.prm.address); err != nil {
		c.setUnhealthy()
		return err
	}

	return nil
}

// restartIfUnhealthy checks healthy status of client and recreate it if status is unhealthy.
// Returns current healthy status.
func (c *clientWrapper) restartIfUnhealthy(ctx context.Context) bool {
	cl, err := c.getRawClient()
	if err != nil {
		cl, err = c.prm.getNewClient(c.statisticMiddleware)
		if err != nil {
			c.setUnhealthy()
			return false
		}

		ctx, cancel := context.WithTimeout(ctx, c.prm.dialTimeout)
		defer cancel()

		if err := cl.DialEndpoint(ctx, c.prm.address); err != nil {
			c.setUnhealthy()
			return false
		}

		c.clientMutex.Lock()
		old := c.client
		c.client = cl
		c.clientMutex.Unlock()

		if old != nil {
			_ = old.Close()
		}
	}

	info, err := cl.EndpointInfo(ctx, sdkClient.PrmEndpointInfo{})
	// old nodes always report OFFLINE, so check MAINTENANCE only
	if err != nil || (!c.prm.singleNode && info.NodeInfo().IsMaintenance()) {
		c.setUnhealthy()
		return false
	}

	c.setHealthy()
	return true
}

func (c *clientWrapper) getClient() (sdkClientInterface, error) {
	return c.getRawClient()
}

func (c *clientWrapper) getRawClient() (*sdkClient.Client, error) {
	c.clientMutex.RLock()
	defer c.clientMutex.RUnlock()
	if c.isHealthy() {
		return c.client, nil
	}
	return nil, errPoolClientUnhealthy
}

// transportDown implements [clientStatus]. Always false for a single-node pool.
func (c *clientWrapper) transportDown() bool {
	if c.prm.singleNode {
		return false
	}

	c.clientMutex.RLock()
	cl := c.client
	c.clientMutex.RUnlock()

	conn := cl.Conn()
	if conn == nil {
		return false
	}

	switch conn.GetState() {
	case connectivity.TransientFailure, connectivity.Connecting:
		return true
	default:
		return false
	}
}

func (c *clientWrapper) nodeSessionKey(pubKey neofscrypto.PublicKey) string {
	return string(neofscrypto.PublicKeyBytes(pubKey))
}

func (c *clientWrapper) SetNodeSession(token *session.Object, pubKey neofscrypto.PublicKey) {
	c.nodeSessionCache.Put(c.nodeSessionKey(pubKey), *token)
}

func (c *clientWrapper) GetNodeSession(pubKey neofscrypto.PublicKey) *session.Object {
	tok, ok := c.nodeSessionCache.Get(c.nodeSessionKey(pubKey))
	if ok {
		return &tok
	}

	return nil
}

func (c *clientWrapper) DeleteNodeSession(id uuid.UUID) {
	c.nodeSessionCache.DeleteV1(id)
}

func (c *clientWrapper) ResetSessions() {
	c.nodeSessionCache.Purge()
}

func (c *clientWrapper) Close() error { return c.client.Close() }

func (c *clientWrapper) address() string {
	return c.prm.address
}

func (c *clientStatusMonitor) isHealthy() bool {
	return c.healthy.Load()
}

func (c *clientStatusMonitor) setHealthy() {
	c.setHealth(true)
}

func (c *clientStatusMonitor) setUnhealthy() {
	c.setHealth(false)
}

func (c *clientStatusMonitor) setHealth(healthy bool) {
	if c.healthy.Swap(healthy) != healthy && c.healthChanged != nil {
		c.healthChanged()
	}
}

func (c *clientStatusMonitor) onHealthChange(f func()) {
	c.healthChanged = f
}

func (c *clientStatusMonitor) updateErrorRate(err error) {
	if !isHealthCountedError(err) {
		return
	}

	if !c.errThr.Allow() {
		c.setUnhealthy()
	}
}

func isHealthCountedError(err error) bool {
	if err == nil {
		return false
	}

	// count only this API errors
	if errors.Is(err, apistatus.ErrServerInternal) ||
		errors.Is(err, apistatus.ErrWrongMagicNumber) ||
		errors.Is(err, apistatus.ErrSignatureVerification) ||
		errors.Is(err, apistatus.ErrNodeUnderMaintenance) {
		return true
	}

	// don't count another API errors
	if errors.Is(err, apistatus.Error) {
		return false
	}

	// non-status logic error that could be returned
	// from the SDK client; should not be considered
	// as a connection error
	_, isSIErr := errors.AsType[*object.SplitInfoError](err)
	return !isSIErr
}

// clientBuilder is a type alias of client constructors.
type clientBuilder = func(endpoint string) (internalClient, error)

// InitParameters contains values used to initialize connection Pool.
type InitParameters struct {
	signer                     user.Signer
	logger                     *zap.Logger
	nodeDialTimeout            time.Duration
	nodeStreamTimeout          time.Duration
	healthcheckTimeout         time.Duration
	clientRebalanceInterval    time.Duration
	sessionExpirationDuration  uint64
	errorThreshold             uint32
	errorThresholdWindowSize   time.Duration
	nodeParams                 []NodeParam
	sessionCacheSize           int
	nodeSessionCacheSize       int
	useV2Sessions              bool
	disableSessionV2Delegation bool

	clientBuilder clientBuilder

	statisticCallback stat.OperationCallback
}

// SetSigner specifies default signer to be used for the protocol communication by default.
// MUST be of [neofscrypto.ECDSA_DETERMINISTIC_SHA256] scheme, for example,
// [neofsecdsa.SignerRFC6979] can be used.
func (x *InitParameters) SetSigner(signer user.Signer) {
	x.signer = signer
}

// SetLogger specifies logger.
func (x *InitParameters) SetLogger(logger *zap.Logger) {
	x.logger = logger
}

// SetNodeDialTimeout specifies the timeout for connection to be established.
func (x *InitParameters) SetNodeDialTimeout(timeout time.Duration) {
	x.nodeDialTimeout = timeout
}

// SetNodeStreamTimeout specifies the timeout for individual operations in streaming RPC.
func (x *InitParameters) SetNodeStreamTimeout(timeout time.Duration) {
	x.nodeStreamTimeout = timeout
}

// SetHealthcheckTimeout specifies the timeout for request to node to decide if it is alive.
//
// See also [Pool.Dial].
func (x *InitParameters) SetHealthcheckTimeout(timeout time.Duration) {
	x.healthcheckTimeout = timeout
}

// SetClientRebalanceInterval specifies the interval for updating nodes health status.
// Unless V2 sessions are used (see [InitParameters.UseV2Sessions]), the current
// epoch is refreshed with the same interval to detect expired V1 session tokens,
// so raising the interval delays the detection.
//
// See also [Pool.Dial].
func (x *InitParameters) SetClientRebalanceInterval(interval time.Duration) {
	x.clientRebalanceInterval = interval
}

// SetSessionExpirationDuration specifies the session token lifetime in epochs.
func (x *InitParameters) SetSessionExpirationDuration(expirationDuration uint64) {
	x.sessionExpirationDuration = expirationDuration
}

// SetErrorThreshold specifies the number of errors on connection after which
// node is considered as unhealthy. It's ignored if pool only has a single node.
func (x *InitParameters) SetErrorThreshold(threshold uint32) {
	x.errorThreshold = threshold
}

// SetErrorThresholdWindowSize sets the time period for the sliding window.
// If the number of errors within this duration exceeds the ErrorThreshold
// (see [InitParameters.SetErrorThreshold]), the node is considered unhealthy.
// It's ignored if pool has one node only.
func (x *InitParameters) SetErrorThresholdWindowSize(window time.Duration) {
	x.errorThresholdWindowSize = window
}

// AddNode append information about the node to which you want to connect.
func (x *InitParameters) AddNode(nodeParam NodeParam) {
	x.nodeParams = append(x.nodeParams, nodeParam)
}

// setClientBuilder sets clientBuilder used for client construction.
// Wraps setClientBuilderContext without a context.
func (x *InitParameters) setClientBuilder(builder clientBuilder) {
	x.clientBuilder = builder
}

// isMissingClientBuilder checks if client constructor was not specified.
func (x *InitParameters) isMissingClientBuilder() bool {
	return x.clientBuilder == nil
}

// SetStatisticCallback makes the Pool to pass [stat.OperationCallback] for external statistic.
func (x *InitParameters) SetStatisticCallback(statisticCallback stat.OperationCallback) {
	x.statisticCallback = statisticCallback
}

// SetSessionCacheSize sets cache size for the session tokens created by the pool.
func (x *InitParameters) SetSessionCacheSize(cacheSize int) {
	x.sessionCacheSize = cacheSize
}

// SetNodeSessionCacheSize sets cache size for the basic sessions for node.
func (x *InitParameters) SetNodeSessionCacheSize(cacheSize int) {
	x.nodeSessionCacheSize = cacheSize
}

// UseV2Sessions enables new session tokens v2 for Pool internal operations.
func (x *InitParameters) UseV2Sessions() {
	x.useV2Sessions = true
}

// DisableSessionV2Delegation disables delegation of session token v2, so passed token v2 will be used as-is.
func (x *InitParameters) DisableSessionV2Delegation() {
	x.disableSessionV2Delegation = true
}

type rebalanceParameters struct {
	nodesParams             []*nodesParam
	nodeRequestTimeout      time.Duration
	clientRebalanceInterval time.Duration
}

type nodesParam struct {
	priority  int
	addresses []string
	weights   []float64
}

// NodeParam groups parameters of remote node.
type NodeParam struct {
	priority int
	address  string
	weight   float64
}

// NewNodeParam creates NodeParam using parameters.
// Address parameter MUST follow the client requirements, see [sdkClient.PrmDial.SetServerURI] for details.
func NewNodeParam(priority int, address string, weight float64) (prm NodeParam) {
	prm.SetPriority(priority)
	prm.SetAddress(address)
	prm.SetWeight(weight)

	return
}

// SetPriority specifies priority of the node.
// Negative value is allowed. In the result node groups
// with the same priority will be sorted by descent.
func (x *NodeParam) SetPriority(priority int) {
	x.priority = priority
}

// SetAddress specifies address of the node.
func (x *NodeParam) SetAddress(address string) {
	x.address = address
}

// SetWeight specifies weight of the node.
func (x *NodeParam) SetWeight(weight float64) {
	x.weight = weight
}

// Pool represents virtual connection to the NeoFS network to communicate
// with multiple NeoFS servers without thinking about switching between servers
// due to load balancing proportions or their unavailability.
// It is designed to provide a convenient abstraction from the multiple [sdkClient.Client] types.
//
// Pool can be created and initialized using [NewPool] function.
// Before executing the NeoFS operations using the Pool, connection to the
// servers MUST BE correctly established (see [Pool.Dial] method).
// Using the Pool before connecting have been established can lead to a panic.
// After the work, the Pool SHOULD BE closed (see [Pool.Close] method): it frees internal
// and system resources which were allocated for the period of work of the Pool.
// Calling [Pool.Dial]/[Pool.Close] methods during the communication process step strongly discouraged
// as it leads to undefined behavior.
//
// Pool automatically manages session tokens for operations. By default, it uses
// legacy session tokens. New session tokens v2 can be enabled using
// [InitParameters.UseV2Sessions] method. By default, session tokens v2 that passed
// via parameters to specific requests are delegated to nodes.
// To disable delegation, use [InitParameters.DisableSessionV2Delegation] method.
//
// Read-only operations are retried on other servers if the selected one is
// unavailable and the context is still alive. Timeouts, failures of an opened
// object payload stream and modifying operations are never retried.
//
// Each method which produces a NeoFS API call may return an error.
// Status of underlying server response is casted to built-in error instance.
// Certain statuses can be checked using `sdkClient` and standard `errors` packages.
//
// See pool package overview to get some examples.
type Pool struct {
	innerPools               []*innerPool
	signer                   user.Signer
	cancel                   context.CancelFunc
	closedCh                 chan struct{}
	cache                    *sessionCache
	stokenDuration           uint64
	useV2Sessions            bool
	disableDelegateSessionV2 bool
	rebalanceParams          rebalanceParameters
	clientBuilder            clientBuilder
	logger                   *zap.Logger

	statisticCallback stat.OperationCallback

	buffers *sync.Pool
}

type innerPool struct {
	lock    sync.RWMutex
	sampler *sampler
	clients []internalClient
	weights []float64 // configured, regardless of health
	// drawn are weights of the current sampler, zero ones must not be selected.
	drawn []float64
}

const (
	defaultSessionTokenExpirationDuration   = 100  // in blocks
	defaultSessionTokenV2ExpirationDuration = 3600 // in seconds
	defaultErrorThreshold                   = 100
	defaultErrorThresholdWindowSize         = 15 * time.Second

	defaultRebalanceInterval  = 25 * time.Second
	defaultHealthcheckTimeout = 4 * time.Second
	defaultDialTimeout        = 5 * time.Second
	defaultStreamTimeout      = 10 * time.Second
)

// DefaultOptions returns default option preset for Pool creation. It may be used like start point for configuration or
// like main configuration.
func DefaultOptions() InitParameters {
	params := InitParameters{
		sessionExpirationDuration: defaultSessionTokenExpirationDuration,
		errorThreshold:            defaultErrorThreshold,
		clientRebalanceInterval:   defaultRebalanceInterval,
		healthcheckTimeout:        defaultHealthcheckTimeout,
		nodeDialTimeout:           defaultDialTimeout,
		nodeStreamTimeout:         defaultStreamTimeout,
		useV2Sessions:             false,
	}

	return params
}

// New creates connection pool using simple set of endpoints and parameters.
//
// See also [DefaultOptions] and [NewFlatNodeParams] for details.
//
// Returned errors:
//   - [neofscrypto.ErrIncorrectSigner]
func New(endpoints []NodeParam, signer user.Signer, options InitParameters) (*Pool, error) {
	if len(endpoints) == 0 {
		return nil, errors.New("empty endpoints")
	}

	options.nodeParams = endpoints
	options.signer = signer

	return NewPool(options)
}

// NewFlatNodeParams converts endpoints to appropriate NodeParam.
// It is useful for situations where all endpoints are equivalent.
func NewFlatNodeParams(endpoints []string) []NodeParam {
	if len(endpoints) == 0 {
		return nil
	}

	params := make([]NodeParam, 0, len(endpoints))

	for _, addr := range endpoints {
		params = append(params, NodeParam{
			priority: 1,
			address:  addr,
			weight:   1,
		})
	}

	return params
}

// NewPool creates connection pool using parameters.
//
// Default InitParameters values, if not set:
// - SessionExpirationDuration: 100, in blocks
// - SessionCacheSize: 700
// - ErrorThreshold: 100
// - ErrorThresholdWindowSize: 15, in seconds
// - ClientRebalanceInterval: 25, in seconds
// - HealthcheckTimeout: 4, in seconds
// - NodeDialTimeout: 5, in seconds
// - NodeStreamTimeout: 10, in seconds
//
// Notice that error threshold settings are ignored if there is just one node
// configured for this pool.
//
// Returned errors:
//   - [neofscrypto.ErrIncorrectSigner]
func NewPool(options InitParameters) (*Pool, error) {
	if options.signer == nil {
		return nil, fmt.Errorf("missed required parameter 'Signer'")
	}
	if options.signer.Scheme() != neofscrypto.ECDSA_DETERMINISTIC_SHA256 {
		return nil, fmt.Errorf("%w: expected ECDSA_DETERMINISTIC_SHA256 scheme", neofscrypto.ErrIncorrectSigner)
	}

	for _, node := range options.nodeParams {
		if err := isNodeValid(node); err != nil {
			return nil, fmt.Errorf("node: %w", err)
		}
	}

	nodesParams, err := adjustNodeParams(options.nodeParams)
	if err != nil {
		return nil, err
	}
	if options.sessionCacheSize == 0 {
		options.sessionCacheSize = defaultSessionCacheSize
	}

	cache, err := newCache(options.sessionCacheSize, new(atomic.Uint64))
	if err != nil {
		return nil, fmt.Errorf("couldn't create cache: %w", err)
	}

	buffers := &sync.Pool{}
	buffers.New = func() any {
		b := make([]byte, defaultBufferSize)
		return &b
	}

	pool := &Pool{cache: cache, buffers: buffers}

	// we need our middleware integration in clientBuilder
	fillDefaultInitParams(&options, cache, pool.statisticMiddleware, pool.buffers)

	pool.signer = options.signer
	pool.logger = options.logger
	pool.stokenDuration = options.sessionExpirationDuration
	pool.useV2Sessions = options.useV2Sessions
	pool.disableDelegateSessionV2 = options.disableSessionV2Delegation
	pool.rebalanceParams = rebalanceParameters{
		nodesParams:             nodesParams,
		nodeRequestTimeout:      options.healthcheckTimeout,
		clientRebalanceInterval: options.clientRebalanceInterval,
	}
	pool.clientBuilder = options.clientBuilder
	pool.statisticCallback = options.statisticCallback

	return pool, nil
}

// Dial establishes a connection to the servers from the NeoFS network.
// It also starts a routine that checks the health of the nodes and
// restores connections to the unhealthy ones. Unless V2 sessions are used, the
// routine also refreshes the current epoch to detect expired V1 session tokens.
// Returns an error describing failure reason.
//
// If failed, the Pool SHOULD NOT be used.
//
// See also [InitParameters.SetClientRebalanceInterval].
func (p *Pool) Dial(ctx context.Context) error {
	var (
		atLeastOneHealthy bool
		err               error
	)
	inner := make([]*innerPool, len(p.rebalanceParams.nodesParams))

	for i, params := range p.rebalanceParams.nodesParams {
		clients := make([]internalClient, len(params.weights))
		for j, addr := range params.addresses {
			clients[j], err = p.clientBuilder(addr)
			if err != nil {
				return fmt.Errorf("build client for %s: %w", addr, err)
			}
		}

		inner[i] = &innerPool{
			clients: clients,
			weights: params.weights,
		}
	}

	for _, ip := range inner {
		for _, c := range ip.clients {
			if err = c.dial(ctx); err != nil {
				if p.logger != nil {
					p.logger.Warn("failed to dial client", zap.String("address", c.address()), zap.Error(err))
				}
				continue
			}

			atLeastOneHealthy = true
		}
	}

	if !atLeastOneHealthy {
		return fmt.Errorf("at least one node must be healthy")
	}

	for _, ip := range inner {
		ip.trackHealth()
	}

	ctx, cancel := context.WithCancel(ctx)
	p.cancel = cancel
	p.closedCh = make(chan struct{})
	p.innerPools = inner

	go p.startRebalance(ctx)
	return nil
}

func fillDefaultInitParams(params *InitParameters, cache *sessionCache, statisticCallback stat.OperationCallback, buffers *sync.Pool) {
	if params.sessionExpirationDuration == 0 {
		if params.useV2Sessions {
			params.sessionExpirationDuration = defaultSessionTokenV2ExpirationDuration
		} else {
			params.sessionExpirationDuration = defaultSessionTokenExpirationDuration
		}
	}

	if params.errorThreshold == 0 {
		params.errorThreshold = defaultErrorThreshold
	}
	if params.errorThresholdWindowSize == 0 {
		params.errorThresholdWindowSize = defaultErrorThresholdWindowSize
	}
	if params.sessionCacheSize == 0 {
		params.sessionCacheSize = defaultSessionCacheSize
	}

	if params.clientRebalanceInterval <= 0 {
		params.clientRebalanceInterval = defaultRebalanceInterval
	}

	if params.healthcheckTimeout <= 0 {
		params.healthcheckTimeout = defaultHealthcheckTimeout
	}

	if params.nodeDialTimeout <= 0 {
		params.nodeDialTimeout = defaultDialTimeout
	}

	if params.nodeStreamTimeout <= 0 {
		params.nodeStreamTimeout = defaultStreamTimeout
	}

	if params.isMissingClientBuilder() {
		params.setClientBuilder(func(addr string) (internalClient, error) {
			var prm = wrapperPrm{
				address:                  addr,
				signer:                   params.signer,
				dialTimeout:              params.nodeDialTimeout,
				streamTimeout:            params.nodeStreamTimeout,
				singleNode:               len(params.nodeParams) == 1,
				errorThreshold:           params.errorThreshold,
				errorThresholdWindowSize: params.errorThresholdWindowSize,
				statisticCallback:        statisticCallback,
				buffers:                  buffers,
				nodeSessionCacheSize:     params.nodeSessionCacheSize,
				epoch:                    cache.epoch,
			}
			return newWrapper(prm)
		})
	}
}

func isNodeValid(node NodeParam) error {
	_, _, err := uriutil.Parse(node.address)
	return err
}

func adjustNodeParams(nodeParams []NodeParam) ([]*nodesParam, error) {
	if len(nodeParams) == 0 {
		return nil, errors.New("no NeoFS peers configured")
	}

	nodesParamsMap := make(map[int]*nodesParam)
	for _, param := range nodeParams {
		nodes, ok := nodesParamsMap[param.priority]
		if !ok {
			nodes = &nodesParam{priority: param.priority}
		}
		nodes.addresses = append(nodes.addresses, param.address)
		nodes.weights = append(nodes.weights, param.weight)
		nodesParamsMap[param.priority] = nodes
	}

	nodesParams := make([]*nodesParam, 0, len(nodesParamsMap))
	for _, nodes := range nodesParamsMap {
		nodes.weights = adjustWeights(nodes.weights)
		nodesParams = append(nodesParams, nodes)
	}

	slices.SortFunc(nodesParams, func(a, b *nodesParam) int {
		return cmp.Compare(a.priority, b.priority)
	})

	return nodesParams, nil
}

// startRebalance runs loop to monitor connection healthy status.
func (p *Pool) startRebalance(ctx context.Context) {
	ticker := time.NewTimer(p.rebalanceParams.clientRebalanceInterval)

	for {
		select {
		case <-ctx.Done():
			close(p.closedCh)
			return
		case <-ticker.C:
			p.updateNodesHealth(ctx)
			p.refreshEpoch(ctx)
			ticker.Reset(p.rebalanceParams.clientRebalanceInterval)
		}
	}
}

// refreshEpoch requests the current epoch to detect expired V1 session tokens
// even if the user never calls [Pool.NetworkInfo]. V2 tokens expire by time, so
// they do not need it.
func (p *Pool) refreshEpoch(ctx context.Context) {
	if p.useV2Sessions {
		return
	}

	ctx, cancel := context.WithTimeout(ctx, p.rebalanceParams.nodeRequestTimeout)
	defer cancel()

	// the epoch is remembered by sdkClientWrapper
	// we skip error check intentionally, we have nothing to do with it,
	// if it happens here, even logging.
	_, _ = p.NetworkInfo(ctx, sdkClient.PrmNetworkInfo{})
}

func (p *Pool) updateNodesHealth(ctx context.Context) {
	wg := sync.WaitGroup{}
	for i := range p.innerPools {
		wg.Go(func() {
			p.updateInnerNodesHealth(ctx, i)
		})
	}
	wg.Wait()
}

func (p *Pool) updateInnerNodesHealth(ctx context.Context, i int) {
	if i > len(p.innerPools)-1 {
		return
	}
	pool := p.innerPools[i]
	options := p.rebalanceParams

	wg := sync.WaitGroup{}

	for _, cli := range pool.clients {
		wg.Go(func() {
			tctx, c := context.WithTimeout(ctx, options.nodeRequestTimeout)
			defer c()

			if !cli.restartIfUnhealthy(tctx) {
				p.cache.DeleteByPrefix(cli.address())
				cli.ResetSessions()
			}
		})
	}
	wg.Wait()
}

// trackHealth makes sampler weights follow the health of the clients.
func (p *innerPool) trackHealth() {
	for _, c := range p.clients {
		c.onHealthChange(p.recountWeights)
	}
	p.recountWeights()
}

// recountWeights updates the sampler to select healthy clients only. Zero-weight
// clients are used, equally, only if there are no other healthy ones.
func (p *innerPool) recountWeights() {
	p.lock.Lock()
	defer p.lock.Unlock()

	var (
		sum     float64
		weights = make([]float64, len(p.clients))
		equal   = make([]float64, len(p.clients))
	)
	for i, c := range p.clients {
		if c.isHealthy() {
			weights[i] = p.weights[i]
			equal[i] = 1
			sum += p.weights[i]
		}
	}
	if sum == 0 {
		weights = equal
	}

	p.drawn = weights
	p.sampler = newSampler(adjustWeights(weights), safeRand{})
}

func adjustWeights(weights []float64) []float64 {
	adjusted := make([]float64, len(weights))
	sum := 0.0
	for _, weight := range weights {
		sum += weight
	}
	if sum > 0 {
		for i, weight := range weights {
			adjusted[i] = weight / sum
		}
	}

	return adjusted
}

func (p *Pool) connection() (internalClient, error) {
	return p.connectionExcept(nil)
}

// connectionExcept selects a healthy client not in the tried list. Clients with
// broken transport are selected only if there are no others in any group.
func (p *Pool) connectionExcept(tried []internalClient) (internalClient, error) {
	for _, allowDown := range []bool{false, true} {
		for _, inner := range p.innerPools {
			cp, err := inner.connection(tried, allowDown)
			if err == nil {
				return cp, nil
			}
		}
	}

	return nil, ErrUnhealthy
}

func (p *innerPool) connection(tried []internalClient, allowDown bool) (internalClient, error) {
	p.lock.RLock() // need lock because of using p.sampler
	defer p.lock.RUnlock()

	suitable := func(cp internalClient) bool {
		return cp.isHealthy() && (allowDown || !cp.transportDown()) && !slices.Contains(tried, cp)
	}

	if len(p.clients) == 1 {
		if cp := p.clients[0]; suitable(cp) {
			return cp, nil
		}
		return nil, ErrUnhealthy
	}
	attempts := 3 * len(p.clients)
	for range attempts {
		i := p.sampler.next()
		if cp := p.clients[i]; suitable(cp) {
			return cp, nil
		}
	}

	// random sampling can miss a suitable client
	off := rand.Intn(len(p.clients))
	for i := range p.clients {
		i = (off + i) % len(p.clients)
		if p.drawn[i] == 0 {
			continue
		}
		if cp := p.clients[i]; suitable(cp) {
			return cp, nil
		}
	}

	return nil, ErrUnhealthy
}

// cacheKeyForSession generates cache key for a signed session token.
// It is used with pool methods compatible with [sdkClient.Client].
func cacheKeyForSession(address string, signer neofscrypto.Signer, verb session.ObjectVerb, cnr cid.ID) string {
	return fmt.Sprintf("%s%s%d%s", address, neofscrypto.PublicKeyBytes(signer.Public()), verb, cnr)
}

// cacheKeyForSessionV2 generates cache key for a signed session token v2.
// It is used with pool methods compatible with [sdkClient.Client].
// hash parameter should be empty string for newly created tokens,
// or contain token hash when delegating existing tokens.
func cacheKeyForSessionV2(address string, signer neofscrypto.Signer, cnr cid.ID, hash string) string {
	return fmt.Sprintf("%s%s%s%s", address, neofscrypto.PublicKeyBytes(signer.Public()), cnr, hash)
}

// checkSessionTokenErr forgets the session used in the request if the server
// rejected it. Other sessions are kept: they may be newer than the failed one or
// not related to it, e.g. when the session is provided by the caller.
func (p *Pool) checkSessionTokenErr(err error, cl nodeSessionContainer, used containerSessionParams) {
	if !errors.Is(err, apistatus.ErrSessionTokenNotFound) && !errors.Is(err, apistatus.ErrSessionTokenExpired) {
		return
	}

	if tok, err := used.GetSession(); err == nil {
		p.cache.DeleteV1(tok.ID())
		cl.DeleteNodeSession(tok.ID())
	}
	if tok, err := used.GetSessionV2(); err == nil {
		p.cache.DeleteV2(*tok)
	}
}

// RawClient returns single client instance to have possibility to work with exact one.
func (p *Pool) RawClient() (*sdkClient.Client, error) {
	conn, err := p.connection()
	if err != nil {
		return nil, err
	}

	return conn.getRawClient()
}

// Close closes the Pool and releases all the associated resources.
func (p *Pool) Close() error {
	p.cancel()
	<-p.closedCh

	es := make([]error, 0, len(p.innerPools))
	for i := range p.innerPools {
		pes := make([]error, 0, len(p.innerPools[i].clients))
		for _, c := range p.innerPools[i].clients {
			if c != nil {
				pes = append(pes, c.Close())
			}
		}
		es = append(es, errors.Join(pes...))
	}
	return errors.Join(es...)
}

func (p *Pool) sdkClient() (*sdkClientWrapper, error) {
	c, _, err := p.sdkClientExcept(nil)
	return c, err
}

// sdkClientExcept is like [Pool.sdkClient], but skips the tried clients. It
// also returns the selected client to extend the list.
func (p *Pool) sdkClientExcept(tried []internalClient) (*sdkClientWrapper, internalClient, error) {
	var lastErr error
	for {
		conn, err := p.connectionExcept(tried)
		if err != nil {
			if lastErr != nil {
				return nil, nil, lastErr
			}
			return nil, nil, fmt.Errorf("connection: %w", err)
		}

		cl, err := conn.getClient()
		if err != nil {
			// the client became unhealthy after selection, try others
			lastErr = fmt.Errorf("get client: %w", err)
			tried = append(slices.Clip(tried), conn)
			continue
		}

		return &sdkClientWrapper{
			sdkClientInterface: cl,
			nodeSession:        conn,
			addr:               conn.address(),
			cache:              p.cache,
		}, conn, nil
	}
}

// retryRead executes f on a pool node and repeats it on untried ones, up to
// [readAttempts] in total, while it fails with [isRetryableReadError]. f MUST
// be safe to repeat.
func retryRead[T any](ctx context.Context, p *Pool, f func(*sdkClientWrapper) (T, error)) (T, error) {
	var (
		triedBuf [readAttempts]internalClient
		tried    = triedBuf[:0]
		res      T
		err      error
	)

	for len(tried) < readAttempts {
		c, conn, connErr := p.sdkClientExcept(tried)
		if connErr != nil {
			if len(tried) > 0 {
				// no more nodes, return the last failure
				return res, err
			}
			return res, connErr
		}

		res, err = f(c)
		if err == nil || !isRetryableReadError(ctx, err) {
			return res, err
		}

		tried = append(tried, conn)
	}

	return res, err
}

// isRetryableReadError checks if the node was unavailable and ctx is alive.
func isRetryableReadError(ctx context.Context, err error) bool {
	return ctx != nil && ctx.Err() == nil && status.Code(err) == codes.Unavailable
}

func (p *Pool) statisticMiddleware(nodeKey []byte, endpoint string, method stat.Method, duration time.Duration, err error) {
	if p.statisticCallback != nil {
		p.statisticCallback(nodeKey, endpoint, method, duration, err)
	}
}
