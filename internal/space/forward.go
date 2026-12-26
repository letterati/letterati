package space

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space/daemon"
)

// A port forward goes over the core's own connection with the daemon, on whatever way
// that leads there, so nothing on the machine is opened to the outside. The daemon
// takes a request to a port of the machine, or answers it with a file itself.

// What a request to a port or a file may come to. A missing file is ErrMissing, and
// one that cannot be read an InvalidError.
var (
	ErrNothingListens = errors.New("nothing listens at the port")
	// ErrNoAnswer means that what listens there gave none, or none in HTTP.
	ErrNoAnswer = errors.New("what listens at the port gave no answer")
	// ErrReadOnly means that a file was to be changed.
	ErrReadOnly = errors.New("files can only be read")
)

const (
	// maxHeader is how much there may be in front of an answer, and maxListing how
	// long a list of files may be.
	maxHeader  = 1 << 20
	maxListing = 4 << 20
	// maxStreams is how many requests go to one machine at once.
	maxStreams = 128
	// checkForwardWithin is how long it may take to see whether something is there.
	checkForwardWithin = 5 * time.Second
)

// ForwardTo is where a port forward leads: to a port of the machine, or to a file or
// directory at an absolute path.
type ForwardTo struct {
	Port int
	Path string
}

// Listing is what is in a directory, and Listed one of it.
type (
	Listing = daemon.Listing
	Listed  = daemon.Listed
)

func forwards(a access) *http.Transport {
	return &http.Transport{
		DialContext:        func(ctx context.Context, _, _ string) (net.Conn, error) { return a.dial(ctx) },
		DisableCompression: true, MaxConnsPerHost: maxStreams, MaxIdleConnsPerHost: 16, IdleConnTimeout: 90 * time.Second, MaxResponseHeaderBytes: maxHeader,
	}
}

// Forward takes an HTTP request to a port or a file in a Space that the agent has, and
// returns the answer, or a list of files where a directory has no page. Of a directory
// nothing is given out that is really outside it, if inside is set. The Space counts as
// used now, and not for as long as the answer takes: a page may be left open for days.
func (a Agent) Forward(r *http.Request, space uuid.UUID, to ForwardTo, inside bool) (*http.Response, *Listing, error) {
	return a.forward(r, space, daemon.Forward{Port: to.Port, Path: to.Path, Inside: inside})
}

// CheckForward fails unless there is something at a port or a path now.
func (a Agent) CheckForward(ctx context.Context, space uuid.UUID, to ForwardTo) error {
	ctx, cancel := context.WithTimeout(ctx, checkForwardWithin)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://space/", nil)
	if err != nil {
		return err
	}
	res, _, err := a.forward(r, space, daemon.Forward{Port: to.Port, Path: to.Path, Check: true})
	if err != nil {
		return err
	}
	return res.Body.Close()
}

func (a Agent) forward(r *http.Request, space uuid.UUID, to daemon.Forward) (*http.Response, *Listing, error) {
	c, used, err := a.connection(r.Context(), space, "")
	if err != nil {
		return nil, nil, err
	}
	defer used()
	out := r.Clone(r.Context())
	// The query and the path go there as they came.
	out.URL = &url.URL{Scheme: "http", Host: "space", Path: r.URL.Path, RawPath: r.URL.RawPath, RawQuery: r.URL.RawQuery, ForceQuery: r.URL.ForceQuery}
	if out.Host == "" {
		out.Host = r.URL.Host
	}
	out.Header.Set(daemon.ForwardHeader, to.String())
	res, err := c.forwards.RoundTrip(out)
	if err != nil {
		if r.Context().Err() == nil {
			c.check()
			err = fmt.Errorf("%w: %w", ErrNotConnected, err)
		}
		return nil, nil, err
	}
	what := res.Header.Get(daemon.ForwardHeader)
	res.Header.Del(daemon.ForwardHeader)
	fine := what == ""
	if to.Path != "" {
		fine = what == daemon.ForwardFile
	}
	if fine && !to.Check || what == daemon.ForwardThere && to.Check {
		return res, nil, nil
	}
	defer func() { _ = res.Body.Close() }()
	switch what {
	case daemon.ForwardListing:
		var list Listing
		if r.Method == http.MethodHead {
			return nil, &list, nil
		}
		if err := json.NewDecoder(io.LimitReader(res.Body, maxListing)).Decode(&list); err != nil {
			return nil, nil, fmt.Errorf("read a list of files: %w", err)
		}
		return nil, &list, nil
	case daemon.ForwardMissing:
		return nil, nil, &InvalidError{Reason: "there is no such file", is: ErrMissing}
	case daemon.ForwardUnreadable:
		reason, _ := io.ReadAll(io.LimitReader(res.Body, maxReason))
		return nil, nil, &InvalidError{Reason: say(strings.TrimSpace(string(reason)), maxReason)}
	case daemon.ForwardMethod:
		return nil, nil, ErrReadOnly
	case daemon.ForwardSilent:
		return nil, nil, ErrNothingListens
	}
	return nil, nil, ErrNoAnswer
}

// Starts says whether a Space is stopped for want of use, or on its way from there to
// being connected: whoever uses it can expect it soon.
func (m *Manager) Starts(id uuid.UUID) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	mc := m.machines[id]
	return mc != nil && mc.starts()
}

func (mc *machine) starts() bool {
	switch mc.live.state {
	case StateStopped, StateStarting, StatePreparing, StateConnecting:
		return mc.sleeps
	}
	return false
}

// endForwards ends the port forwards in a Space that is taken away or kept in another
// way from now on: those of one agent, or all when none is named. The agents are told.
func endForwards(ctx context.Context, tx pgx.Tx, space dbq.Space, agent uuid.UUID, now time.Time) error {
	which := dbq.EndPortForwardsParams{SpaceID: &space.ID}
	if agent != uuid.Nil {
		which.AgentID = &agent
	}
	ended, err := dbq.New(tx).EndPortForwards(ctx, which)
	if err != nil {
		return fmt.Errorf("end the port forwards in Space %s: %w", space.ID, err)
	}
	names, first := map[uuid.UUID][]string{}, map[uuid.UUID]uuid.UUID{}
	var agents []uuid.UUID
	for _, f := range ended {
		if names[f.AgentID] == nil {
			agents = append(agents, f.AgentID)
			first[f.AgentID] = f.ID
		}
		names[f.AgentID] = append(names[f.AgentID], f.Name)
	}
	for _, id := range agents {
		if err := rooms.Forwarded(ctx, tx, id, "ended:"+first[id].String(), events.Forward{About: events.ForwardsEnded, Names: names[id], Space: space.Name}, now); err != nil {
			return err
		}
	}
	return nil
}
