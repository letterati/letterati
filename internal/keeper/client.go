package keeper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"
)

// answerWithin is how long the keeper has to say that it is there.
const answerWithin = 5 * time.Second

// Client asks a keeper. Its errors are an *Error, or that of the context.
type Client struct {
	socket string
	http   *http.Client
}

// NewClient returns a client for the keeper that listens on a socket.
func NewClient(socket string) *Client {
	return &Client{socket: socket, http: &http.Client{Transport: over(socket)}}
}

// Ping reports whether the keeper is there.
func (c *Client) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, answerWithin)
	defer cancel()
	return c.ask(ctx, http.MethodGet, "/", nil, nil)
}

// Fetch makes sure that the image the machines are made from is there, which may take
// minutes.
func (c *Client) Fetch(ctx context.Context) error {
	return c.ask(ctx, http.MethodPost, "/image", nil, nil)
}

// State says how a machine stands.
func (c *Client) State(ctx context.Context, id uuid.UUID) (m Machine, err error) {
	err = c.ask(ctx, http.MethodGet, "/machines/"+id.String(), nil, &m)
	return m, err
}

// Start makes sure that a machine is there and runs. Its image may have to be
// fetched first, which takes minutes.
func (c *Client) Start(ctx context.Context, id uuid.UUID) (m Machine, err error) {
	err = c.ask(ctx, http.MethodPost, "/machines/"+id.String()+"/start", nil, &m)
	return m, err
}

// Rebuild makes a machine anew from the newest image. Its home stays, and what
// runs there ends.
func (c *Client) Rebuild(ctx context.Context, id uuid.UUID) (m Machine, err error) {
	err = c.ask(ctx, http.MethodPost, "/machines/"+id.String()+"/rebuild", nil, &m)
	return m, err
}

// Stop stops a machine, and one that is not there is.
func (c *Client) Stop(ctx context.Context, id uuid.UUID) error {
	return c.ask(ctx, http.MethodPost, "/machines/"+id.String()+"/stop", nil, nil)
}

// Delete takes a machine away with its home and all that is in it. One that is
// gone may be deleted again.
func (c *Client) Delete(ctx context.Context, id uuid.UUID) error {
	return c.ask(ctx, http.MethodDelete, "/machines/"+id.String(), nil, nil)
}

// Run runs a script in a machine with /bin/sh.
func (c *Client) Run(ctx context.Context, id uuid.UUID, script string, input []byte) (r Ran, err error) {
	err = c.ask(ctx, http.MethodPost, "/machines/"+id.String()+"/run?script="+url.QueryEscape(script), input, &r)
	return r, err
}

// Connect opens a stream to the daemon in a machine.
func (c *Client) Connect(ctx context.Context, id uuid.UUID) (net.Conn, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://keeper/machines/"+id.String()+"/connect", nil)
	if err != nil {
		return nil, err
	}
	s, err := open(req, c.socket)
	if no, ok := errors.AsType[*engineError](err); ok {
		return nil, said(no.raw, no.message)
	}
	if err != nil {
		return nil, away(ctx, err)
	}
	return s, nil
}

func (c *Client) ask(ctx context.Context, method, path string, input []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, "http://keeper"+path, bytes.NewReader(input))
	if err != nil {
		return err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return away(ctx, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return away(ctx, err)
	}
	if res.StatusCode != http.StatusOK {
		return said(raw, res.Status)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return &Error{Kind: Refused, Detail: err.Error()}
	}
	return nil
}

// said is the keeper's refusal, or what else came in place of it.
func said(raw []byte, status string) error {
	var e Error
	if json.Unmarshal(raw, &e) != nil || e.Kind == "" {
		return &Error{Kind: Refused, Detail: status}
	}
	return &e
}

func away(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return &Error{Kind: Away, Detail: bare(err).Error()}
}
