package pool

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/nspcc-dev/neo-go/pkg/crypto/keys"
	"github.com/nspcc-dev/neofs-sdk-go/accounting"
	"github.com/nspcc-dev/neofs-sdk-go/client"
	"github.com/nspcc-dev/neofs-sdk-go/container"
	cid "github.com/nspcc-dev/neofs-sdk-go/container/id"
	neofscrypto "github.com/nspcc-dev/neofs-sdk-go/crypto"
	"github.com/nspcc-dev/neofs-sdk-go/eacl"
	"github.com/nspcc-dev/neofs-sdk-go/internal/testutil"
	"github.com/nspcc-dev/neofs-sdk-go/netmap"
	"github.com/nspcc-dev/neofs-sdk-go/object"
	oid "github.com/nspcc-dev/neofs-sdk-go/object/id"
	"github.com/nspcc-dev/neofs-sdk-go/session"
	"github.com/nspcc-dev/neofs-sdk-go/user"
	"github.com/nspcc-dev/neofs-sdk-go/version"
)

type mockClient struct {
	signer  neofscrypto.Signer
	nodeKey []byte
	addr    string
	clientStatusMonitor

	errorOnDial          bool
	errorOnCreateSession bool
	errorOnEndpointInfo  bool
	errorOnNetworkInfo   bool
	errOnGetObject       error
	errOnPutObject       error
	errOnDeleteObject    error
	// for read operations other than object GET
	errOnRead       error
	transportIsDown atomic.Bool
	noClient        atomic.Bool

	// object GET, DELETE and operations failing with errOnRead
	calls atomic.Uint32
}

// called counts the operation finished with err.
func (m *mockClient) called(err error) error {
	m.calls.Add(1)
	m.updateErrorRate(err)
	return err
}

func (m *mockClient) transportDown() bool { return m.transportIsDown.Load() }

func (m *mockClient) DialEndpoint(_ context.Context, _ string) error {
	if m.errorOnDial {
		return errors.New("dial error")
	}
	return nil
}

func (m *mockClient) BalanceGet(_ context.Context, _ client.PrmBalanceGet) (accounting.Decimal, error) {
	return accounting.Decimal{}, m.called(m.errOnRead)
}

func (m *mockClient) ContainerPut(_ context.Context, _ container.Container, _ neofscrypto.Signer, _ client.PrmContainerPut) (cid.ID, error) {
	// TODO implement me
	panic("implement me")
}

func (m *mockClient) ContainerGet(_ context.Context, _ cid.ID, _ client.PrmContainerGet) (container.Container, error) {
	return container.Container{}, m.called(m.errOnRead)
}

func (m *mockClient) ContainerList(_ context.Context, _ user.ID, _ client.PrmContainerList) ([]cid.ID, error) {
	return nil, m.called(m.errOnRead)
}

func (m *mockClient) ContainerDelete(_ context.Context, _ cid.ID, _ neofscrypto.Signer, _ client.PrmContainerDelete) error {
	// TODO implement me
	panic("implement me")
}

func (m *mockClient) ContainerEACL(_ context.Context, _ cid.ID, _ client.PrmContainerEACL) (eacl.Table, error) {
	return eacl.Table{}, m.called(m.errOnRead)
}

func (m *mockClient) ContainerSetEACL(_ context.Context, _ eacl.Table, _ user.Signer, _ client.PrmContainerSetEACL) error {
	// TODO implement me
	panic("implement me")
}

func (*mockClient) SetContainerAttribute(context.Context, client.SetContainerAttributeParameters, neofscrypto.Signature, client.SetContainerAttributeOptions) error {
	panic("unimplemented")
}

func (*mockClient) RemoveContainerAttribute(context.Context, client.RemoveContainerAttributeParameters, neofscrypto.Signature, client.RemoveContainerAttributeOptions) error {
	panic("unimplemented")
}

func (*mockClient) AddContainerAttribute(context.Context, neofscrypto.Signer, cid.ID, string, string, uint64, *client.AddContainerAttributeOptions) error {
	panic("unimplemented")
}

func (*mockClient) DeleteContainerAttribute(context.Context, neofscrypto.Signer, cid.ID, string, uint64, *client.DeleteContainerAttributeOptions) error {
	panic("unimplemented")
}

func (m *mockClient) NetworkInfo(_ context.Context, _ client.PrmNetworkInfo) (netmap.NetworkInfo, error) {
	var ni netmap.NetworkInfo

	if err := m.called(m.errOnRead); err != nil {
		return ni, err
	}

	if m.errorOnNetworkInfo {
		err := errors.New("endpoint info")
		m.updateErrorRate(err)
		return ni, err
	}

	ni.SetRawNetworkParameter("test", []byte("value"))
	ni.SetCurrentEpoch(uint64(time.Now().Unix()))
	ni.SetMaxObjectSize(1024)

	return ni, nil
}

func (m *mockClient) NetMapSnapshot(_ context.Context, _ client.PrmNetMapSnapshot) (netmap.NetMap, error) {
	return netmap.NetMap{}, m.called(m.errOnRead)
}

func (m *mockClient) ObjectPutInit(_ context.Context, _ object.Object, _ user.Signer, _ client.PrmObjectPutInit) (client.ObjectWriter, error) {
	return nil, m.errOnPutObject
}

func (m *mockClient) ObjectGetInit(_ context.Context, _ cid.ID, _ oid.ID, _ user.Signer, _ client.PrmObjectGet) (object.Object, *client.PayloadReader, error) {
	var hdr object.Object
	var pl client.PayloadReader

	return hdr, &pl, m.called(m.errOnGetObject)
}

func (m *mockClient) ObjectHead(_ context.Context, _ cid.ID, _ oid.ID, _ user.Signer, _ client.PrmObjectHead) (*object.Object, error) {
	if err := m.called(m.errOnRead); err != nil {
		return nil, err
	}
	return new(object.Object), nil
}

func (m *mockClient) ObjectDelete(_ context.Context, _ cid.ID, _ oid.ID, _ user.Signer, _ client.PrmObjectDelete) (oid.ID, error) {
	return oid.ID{}, m.called(m.errOnDeleteObject)
}

var (
	mockSearchItems  = []client.SearchResultItem{{ID: oid.ID{1}}, {ID: oid.ID{2}}}
	mockSearchCursor = "next"
)

func (m *mockClient) SearchObjects(context.Context, cid.ID, object.SearchFilters, []string, string, neofscrypto.Signer, client.SearchObjectsOptions) ([]client.SearchResultItem, string, error) {
	if err := m.called(m.errOnRead); err != nil {
		return nil, "", err
	}
	return mockSearchItems, mockSearchCursor, nil
}

func (m *mockClient) SessionCreate(_ context.Context, signer user.Signer, _ client.PrmSessionCreate) (*client.ResSessionCreate, error) {
	if m.errorOnCreateSession {
		err := errors.New("create session")
		m.updateErrorRate(err)
		return nil, err
	}

	b := make([]byte, signer.Public().MaxEncodedSize())
	signer.Public().Encode(b)

	res := client.NewResSessionCreate(testutil.RandByteSlice(16), b)
	return &res, nil
}

func (m *mockClient) EndpointInfo(_ context.Context, _ client.PrmEndpointInfo) (*client.ResEndpointInfo, error) {
	if m.errorOnEndpointInfo {
		err := errors.New("endpoint info")
		m.updateErrorRate(err)
		return &client.ResEndpointInfo{}, err
	}

	var ni netmap.NodeInfo
	ni.SetNetworkEndpoints(m.addr)
	ni.SetPublicKey(m.nodeKey)
	res := client.NewResEndpointInfo(version.Current(), ni)

	return &res, nil
}

const mockErrorThreshold = 10

func newMockClient(addr string, signer neofscrypto.Signer) *mockClient {
	pk, err := keys.NewPrivateKey()
	if err != nil {
		panic(err)
	}
	return &mockClient{
		signer:              signer,
		nodeKey:             pk.PublicKey().Bytes(),
		addr:                addr,
		clientStatusMonitor: newClientStatusMonitor(mockErrorThreshold, 30*time.Second),
	}
}

func (m *mockClient) setThreshold(threshold uint32) {
	m.errThr.(*slidingWindow).limit = int64(threshold)
}

func (m *mockClient) errOnCreateSession() {
	m.errorOnCreateSession = true
}

func (m *mockClient) errOnEndpointInfo() {
	m.errorOnEndpointInfo = true
}

func (m *mockClient) errOnNetworkInfo() {
	m.errorOnEndpointInfo = true
}

func (m *mockClient) errOnDial() {
	m.errorOnDial = true
	m.errOnCreateSession()
	m.errOnEndpointInfo()
	m.errOnNetworkInfo()
}

func (m *mockClient) statusOnGetObject(err error) {
	m.errOnGetObject = err
}

func (m *mockClient) statusOnPutObject(err error) {
	m.errOnPutObject = err
}

func (m *mockClient) dial(context.Context) error {
	if m.errorOnDial {
		return errors.New("dial error")
	}
	return nil
}

func (m *mockClient) restartIfUnhealthy(ctx context.Context) bool {
	_, err := m.EndpointInfo(ctx, client.PrmEndpointInfo{})
	m.setHealth(err == nil)
	return err == nil
}

func (m *mockClient) getClient() (sdkClientInterface, error) {
	if m.noClient.Load() {
		return nil, errPoolClientUnhealthy
	}
	return m, nil
}

func (m *mockClient) getRawClient() (*client.Client, error) {
	return nil, errors.New("now supported to return sdkClient from mockClient")
}

func (m *mockClient) SetNodeSession(*session.Object, neofscrypto.PublicKey) {
}

func (m *mockClient) GetNodeSession(neofscrypto.PublicKey) *session.Object {
	return nil
}

func (m *mockClient) DeleteNodeSession(uuid.UUID) {
}

func (m *mockClient) ResetSessions() {
}

func (m *mockClient) Close() error { return nil }

func (m *mockClient) address() string {
	return m.addr
}
