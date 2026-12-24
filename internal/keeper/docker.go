package keeper

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// docker speaks to the engine over its socket. It is the little of the API that
// the keeper needs, so that what holds the socket is small enough to be read.
type docker struct {
	http   *http.Client
	socket string

	mu  sync.Mutex
	api string // the version asked for, once it is known
}

// pinned is the API of Docker 24. Some later engines take none as old as that:
// then it is the oldest they do take.
const pinned = "1.43"

// dockerWithin is how long the engine has for anything but fetching an image:
// to stop a container it waits for what runs there.
const dockerWithin = 2 * time.Minute

func newDocker(socket string) *docker {
	return &docker{socket: socket, http: &http.Client{Transport: over(socket)}}
}

// over has HTTP go to a socket, whatever host it is asked for.
func over(socket string) *http.Transport {
	return &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
}

// bare is an error of HTTP's without the address that was asked for, which says
// nothing to whoever reads it.
func bare(err error) error {
	if e, ok := errors.AsType[*url.Error](err); ok {
		return e.Err
	}
	return err
}

// engineError is a refusal of the engine's, in its own words.
type engineError struct {
	status  int
	message string
	raw     []byte
}

func (e *engineError) Error() string { return e.message }

func missing(err error) bool {
	e, ok := errors.AsType[*engineError](err)
	return ok && e.status == http.StatusNotFound
}

func (d *docker) version(ctx context.Context) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.api == "" {
		var v struct{ MinAPIVersion string }
		if err := d.ask(ctx, http.MethodGet, "/version", nil, &v); err != nil {
			return "", err
		}
		d.api = pinned
		if newer(v.MinAPIVersion, pinned) {
			d.api = v.MinAPIVersion
		}
	}
	return d.api, nil
}

// newer reports whether an API version, as 1.43, is after another.
func newer(a, b string) bool {
	var x, y struct{ major, minor int }
	if _, err := fmt.Sscanf(a, "%d.%d", &x.major, &x.minor); err != nil {
		return false
	}
	_, _ = fmt.Sscanf(b, "%d.%d", &y.major, &y.minor)
	return x.major > y.major || x.major == y.major && x.minor > y.minor
}

// call asks the engine for something and reads the answer into out, if that is
// not nil.
func (d *docker) call(ctx context.Context, method, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, dockerWithin)
	defer cancel()
	v, err := d.version(ctx)
	if err != nil {
		return err
	}
	return d.ask(ctx, method, "/v"+v+path, in, out)
}

func (d *docker) ask(ctx context.Context, method, path string, in, out any) error {
	res, err := d.send(ctx, method, path, in)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if out == nil {
		_, err = io.Copy(io.Discard, res.Body)
		return err
	}
	return json.NewDecoder(res.Body).Decode(out)
}

func (d *docker) send(ctx context.Context, method, path string, in any) (*http.Response, error) {
	req, err := request(ctx, method, path, in)
	if err != nil {
		return nil, err
	}
	res, err := d.http.Do(req) //nolint:gosec // only ever to the engine's socket
	if err != nil {
		return nil, bare(err)
	}
	if res.StatusCode >= http.StatusBadRequest {
		defer func() { _ = res.Body.Close() }()
		return nil, refused(res)
	}
	return res, nil
}

func request(ctx context.Context, method, path string, in any) (*http.Request, error) {
	body := &bytes.Buffer{}
	if in != nil {
		if err := json.NewEncoder(body).Encode(in); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, body) //nolint:gosec // as in send
	if err == nil && in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, err
}

func refused(res *http.Response) error {
	var said struct{ Message string }
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if json.Unmarshal(raw, &said) != nil || said.Message == "" {
		said.Message = res.Status
	}
	return &engineError{res.StatusCode, said.Message, raw}
}

// pullIdle is how long an image may stand still while it is fetched.
const pullIdle = 5 * time.Minute

// pull fetches an image. The engine keeps the parts that are whole when it is
// broken off.
func (d *docker) pull(ctx context.Context, image string) error {
	v, err := d.version(ctx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	idle := time.AfterFunc(pullIdle, func() { cancel(errors.New("the image does not get any further")) }) //nolint:forbidigo // a network timeout
	defer idle.Stop()
	res, err := d.send(ctx, http.MethodPost, "/v"+v+"/images/create?fromImage="+url.QueryEscape(image), nil)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	// It says how it gets on, and why it failed, line by line.
	for lines := json.NewDecoder(res.Body); ; idle.Reset(pullIdle) {
		var line struct{ Error string }
		switch err := lines.Decode(&line); {
		case errors.Is(err, io.EOF):
			return nil
		case ctx.Err() != nil:
			return context.Cause(ctx)
		case err != nil:
			return err
		case line.Error != "":
			return errors.New(line.Error)
		}
	}
}

// exec runs a program in a container, and is open to what it reads and prints.
func (d *docker) exec(ctx context.Context, container string, command ...string) (id string, c *stream, err error) {
	var made struct{ ID string }
	err = d.call(ctx, http.MethodPost, "/containers/"+container+"/exec", map[string]any{
		"AttachStdin": true, "AttachStdout": true, "AttachStderr": true, "User": user, "WorkingDir": home, "Cmd": command,
	}, &made)
	if err != nil {
		return "", nil, err
	}
	v, err := d.version(ctx)
	if err != nil {
		return "", nil, err
	}
	req, err := request(ctx, http.MethodPost, "/v"+v+"/exec/"+made.ID+"/start", map[string]bool{"Detach": false, "Tty": false})
	if err != nil {
		return "", nil, err
	}
	c, err = open(req, d.socket)
	return made.ID, c, err
}

// stream is a connection that was HTTP at first.
type stream struct {
	*net.UnixConn
	r *bufio.Reader // may hold the first of what came after
}

func (s *stream) Read(p []byte) (int, error) { return s.r.Read(p) }

// open sends a request that turns its connection into a stream. The request's
// context bounds only that.
func open(req *http.Request, socket string) (*stream, error) {
	ctx := req.Context()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	s := &stream{conn.(*net.UnixConn), bufio.NewReader(conn)}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "tcp")
	err = req.Write(conn)
	var res *http.Response
	if err == nil {
		res, err = http.ReadResponse(s.r, req)
	}
	if err == nil && res.StatusCode != http.StatusSwitchingProtocols {
		err = refused(res)
		_ = res.Body.Close()
	}
	if !stop() && err == nil {
		err = ctx.Err()
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return s, nil
}

// split passes on what a program in a container prints. Both of its outputs
// come over one connection, in pieces that say whose they are.
func split(from io.Reader, stdout, stderr io.Writer) error {
	var head [8]byte
	for {
		if _, err := io.ReadFull(from, head[:]); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		to := stdout
		if head[0] == 2 {
			to = stderr
		}
		if _, err := io.CopyN(to, from, int64(binary.BigEndian.Uint32(head[4:]))); err != nil {
			return err
		}
	}
}

// full reports whether the engine failed because a disk is.
func full(err error) bool {
	return strings.Contains(err.Error(), "no space left on device") || strings.Contains(err.Error(), "disk quota exceeded")
}
