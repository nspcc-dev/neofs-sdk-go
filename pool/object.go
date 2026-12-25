package pool

import (
	"context"
	"fmt"
	"io"

	"github.com/nspcc-dev/neofs-sdk-go/client"
	cid "github.com/nspcc-dev/neofs-sdk-go/container/id"
	neofscrypto "github.com/nspcc-dev/neofs-sdk-go/crypto"
	"github.com/nspcc-dev/neofs-sdk-go/object"
	oid "github.com/nspcc-dev/neofs-sdk-go/object/id"
	"github.com/nspcc-dev/neofs-sdk-go/session"
	sessionv2 "github.com/nspcc-dev/neofs-sdk-go/session/v2"
	"github.com/nspcc-dev/neofs-sdk-go/user"
)

type (
	containerSessionParams interface {
		GetSession() (*session.Object, error)
		WithinSession(session.Object)
		GetSessionV2() (*sessionv2.Token, error)
		WithinSessionV2(sessionv2.Token)
	}

	// objectWriter passes errors of the underlying writer to handleErr. Server may
	// respond with a failure at any moment of the stream, not only on its opening.
	objectWriter struct {
		client.ObjectWriter
		handleErr func(error)
	}
)

func (p *Pool) actualSigner(signer user.Signer) user.Signer {
	if signer != nil {
		return signer
	}

	return p.signer
}

// ObjectPutInit initiates writing an object through a remote server using NeoFS API protocol.
// Header length is limited to [object.MaxHeaderLen].
//
// Operation is executed within a session automatically created by [Pool] unless parameters explicitly override session settings.
//
// See details in [client.Client.ObjectPutInit].
func (p *Pool) ObjectPutInit(ctx context.Context, hdr object.Object, signer user.Signer, prm client.PrmObjectPutInit) (client.ObjectWriter, error) {
	c, err := p.sdkClient()
	if err != nil {
		return nil, err
	}

	cnr := hdr.GetContainerID()
	if cnr.IsZero() {
		return nil, cid.ErrZero
	}

	if err = p.withinContainerSession(
		ctx,
		c,
		cnr,
		p.actualSigner(signer),
		session.VerbObjectPut,
		&prm,
	); err != nil {
		return nil, fmt.Errorf("session: %w", err)
	}

	ow, err := c.ObjectPutInit(ctx, hdr, signer, prm)
	if err != nil {
		p.checkSessionTokenErr(err, c.nodeSession, &prm)
		return nil, err
	}

	return &objectWriter{
		ObjectWriter: ow,
		handleErr: func(err error) {
			p.checkSessionTokenErr(err, c.nodeSession, &prm)
		},
	}, nil
}

func (x *objectWriter) Write(p []byte) (int, error) {
	n, err := x.ObjectWriter.Write(p)
	if err != nil {
		x.handleErr(err)
	}
	return n, err
}

func (x *objectWriter) ReadFrom(r io.Reader) (int64, error) {
	n, err := x.ObjectWriter.ReadFrom(r)
	if err != nil {
		x.handleErr(err)
	}
	return n, err
}

func (x *objectWriter) Close() error {
	err := x.ObjectWriter.Close()
	if err != nil {
		x.handleErr(err)
	}
	return err
}

// ObjectGetInit initiates reading an object through a remote server using NeoFS API protocol.
//
// Operation is executed within a session automatically created by [Pool] unless parameters explicitly override session settings.
//
// See details in [client.Client.ObjectGetInit].
//
// Retried on another server if the selected one is unavailable, see [Pool].
func (p *Pool) ObjectGetInit(ctx context.Context, containerID cid.ID, objectID oid.ID, signer user.Signer, prm client.PrmObjectGet) (object.Object, *client.PayloadReader, error) {
	type result struct {
		hdr     object.Object
		payload *client.PayloadReader
	}
	res, err := retryRead(ctx, p, func(c *sdkClientWrapper) (result, error) {
		hdr, payload, err := c.ObjectGetInit(ctx, containerID, objectID, signer, prm)
		return result{hdr, payload}, err
	})
	return res.hdr, res.payload, err
}

// ObjectHead reads object header through a remote server using NeoFS API protocol.
//
// Operation is executed within a session automatically created by [Pool] unless parameters explicitly override session settings.
//
// See details in [client.Client.ObjectHead].
//
// Retried on another server if the selected one is unavailable, see [Pool].
func (p *Pool) ObjectHead(ctx context.Context, containerID cid.ID, objectID oid.ID, signer user.Signer, prm client.PrmObjectHead) (*object.Object, error) {
	return retryRead(ctx, p, func(c *sdkClientWrapper) (*object.Object, error) {
		return c.ObjectHead(ctx, containerID, objectID, signer, prm)
	})
}

// ObjectDelete marks an object for deletion from the container using NeoFS API protocol.
//
// Operation is executed within a session automatically created by [Pool] unless parameters explicitly override session settings.
//
// See details in [client.Client.ObjectDelete].
func (p *Pool) ObjectDelete(ctx context.Context, containerID cid.ID, objectID oid.ID, signer user.Signer, prm client.PrmObjectDelete) (oid.ID, error) {
	c, err := p.sdkClient()
	if err != nil {
		return oid.ID{}, err
	}
	if err = p.withinContainerSession(
		ctx,
		c,
		containerID,
		p.actualSigner(signer),
		session.VerbObjectDelete,
		&prm,
	); err != nil {
		return oid.ID{}, fmt.Errorf("session: %w", err)
	}

	id, err := c.ObjectDelete(ctx, containerID, objectID, signer, prm)
	p.checkSessionTokenErr(err, c.nodeSession, &prm)

	return id, err
}

// SearchObjects selects a suitable connection from the pool and calls
// [client.Client.SearchObjects] on it.
//
// Retried on another server if the selected one is unavailable, see [Pool].
func (p *Pool) SearchObjects(ctx context.Context, containerID cid.ID, filters object.SearchFilters, attrs []string, cursor string,
	signer neofscrypto.Signer, opts client.SearchObjectsOptions) ([]client.SearchResultItem, string, error) {
	type result struct {
		items  []client.SearchResultItem
		cursor string
	}
	res, err := retryRead(ctx, p, func(c *sdkClientWrapper) (result, error) {
		items, nextCursor, err := c.SearchObjects(ctx, containerID, filters, attrs, cursor, signer, opts)
		return result{items, nextCursor}, err
	})
	return res.items, res.cursor, err
}
