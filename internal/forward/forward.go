// Package forward is the port forwards: links by which the user opens what an agent
// has in a Space, be it something that listens at a port of the machine or a file or
// directory. The agent opens and closes them, and the user closes them and alone says
// whether anybody may open one.
//
// Each link is a subdomain of a domain that is set up for that, and served by the
// core itself (http.go). What is behind it was made by an agent, or by whoever the
// agent listened to, so it must never be of one origin with Letterati's own pages:
// its scripts could then do all that the user can.
package forward

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httputil"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
)

const (
	// maxPath is how long the path may be that a link leads to, in bytes, and most how
	// many links an agent may have.
	maxPath = 4096
	most    = 100
)

// Why a link is not opened, not found or not changed. That there is nothing at a path
// is space.ErrMissing, that the agent does not have the Space space.ErrNotFound, and
// that nobody can look there now space.ErrNotConnected.
var (
	ErrNotFound = errors.New("no such port forward")
	// ErrNoDomain means that the configuration names no domain for links.
	ErrNoDomain = errors.New("no domain is set up for port forwards")
	ErrPort     = errors.New("a port is a number from 1 to 65535")
	ErrPath     = errors.New("the path is not absolute, or too long")
	ErrName     = errors.New("a name is of 1 to 63 lower-case letters, digits and hyphens, and neither begins nor ends with a hyphen")
	// ErrNoName means that none was given and that none can be made of the path.
	ErrNoName = errors.New("the path gives no name")
	// ErrTaken means that another link has the name. Whose it is may be another
	// agent's business, and is not said.
	ErrTaken = errors.New("the name is taken")
	ErrMany  = errors.New("there are too many port forwards")
)

// Forward is one link.
type Forward struct {
	ID    uuid.UUID
	Name  string
	Space uuid.UUID
	Agent uuid.UUID
	To    space.ForwardTo
	// Public says that anybody can open it. Otherwise it is the user, signed in.
	Public    bool
	CreatedAt time.Time
	// Link is empty while no domain is set up.
	Link string
	// SpaceName is only set by List, and State by Look.
	SpaceName string
	State     State
}

// State is what opening a link comes to now.
type State string

const (
	// StateAway means that nobody can tell, since the Space is not connected.
	StateAway State = "away"
	// StateThere means that something listens at the port, or that the file is there.
	StateThere   State = "there"
	StateSilent  State = "silent"
	StateMissing State = "missing"
	// StateUnreadable means that something is there which cannot be read.
	StateUnreadable State = "unreadable"
)

// Options is what a Service needs.
type Options struct {
	Pool  *pgxpool.Pool
	Clock clock.Clock
	Log   *slog.Logger
	// Bell is the one that Spaces ring.
	Bell   *bell.Bell
	Spaces *space.Manager
	// URL is that of the domain whose subdomains the links are, and PublicURL that of
	// the Web UI, where the user signs in. Both are empty when there are no links.
	URL, PublicURL string
}

// Service keeps the links, and serves them.
type Service struct {
	o Options
	// scheme, host and domain are URL's: domain has no port.
	scheme, host, domain string
	proxy                *httputil.ReverseProxy
	live                 live

	mu      sync.Mutex
	tickets map[string]ticket
}

// New returns a Service. The URLs are as the configuration has checked them.
func New(o Options) (*Service, error) {
	s := &Service{o: o, tickets: map[string]ticket{}}
	if o.URL != "" {
		u, err := url.Parse(o.URL)
		if err != nil || u.Hostname() == "" || o.PublicURL == "" {
			return nil, errors.New("the URLs for port forwards are not usable")
		}
		s.scheme, s.host, s.domain = u.Scheme, strings.ToLower(u.Host), strings.ToLower(u.Hostname())
	}
	s.proxy = s.newProxy()
	return s, nil
}

// Ready says whether a domain is set up.
func (s *Service) Ready() bool { return s.host != "" }

func (s *Service) origin(name string) string { return s.scheme + "://" + name + "." + s.host }

func (s *Service) forward(row dbq.PortForward) Forward {
	f := Forward{ID: row.ID, Name: row.Name, Space: row.SpaceID, Agent: row.AgentID, Public: row.Public, CreatedAt: row.CreatedAt}
	if row.Port != nil {
		f.To.Port = int(*row.Port)
	}
	if row.Path != nil {
		f.To.Path = *row.Path
	}
	if s.Ready() {
		f.Link = s.origin(f.Name) + "/"
	}
	return f
}

// named is a label of a domain name, as the database checks it too.
var named = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// nameOf is what a link is called that the agent gave no name: by its port, or by the
// file without what comes after the last dot. It is empty when that gives none.
func nameOf(to space.ForwardTo) string {
	if to.Path == "" {
		return "p" + strconv.Itoa(to.Port)
	}
	base := strings.TrimLeft(path.Base(to.Path), ".")
	base = strings.TrimSuffix(base, path.Ext(base))
	name := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, strings.ToLower(base))
	name = strings.Trim(name, "-")
	return strings.TrimRight(name[:min(len(name), 63)], "-")
}

// Open makes a link to something in a Space that the agent has. It begins as the
// user's alone. The same once more is the link that is there already.
func (s *Service) Open(ctx context.Context, agent, in uuid.UUID, to space.ForwardTo, name string) (Forward, error) {
	if !s.Ready() {
		return Forward{}, ErrNoDomain
	}
	if name == "" {
		if name = nameOf(to); name == "" {
			return Forward{}, ErrNoName
		}
	}
	row := dbq.InsertPortForwardParams{ID: uuid.New(), Name: name, SpaceID: in, AgentID: agent, Now: s.o.Clock.Now()}
	switch {
	case !named.MatchString(name):
		return Forward{}, ErrName
	case to.Path != "":
		if !path.IsAbs(to.Path) || len(to.Path) > maxPath || to.Path != space.Clean(to.Path) {
			return Forward{}, ErrPath
		}
		to = space.ForwardTo{Path: path.Clean(to.Path)}
		// A port may have nothing yet; whoever names a file that is not there is wrong.
		if err := s.o.Spaces.As(agent).CheckForward(ctx, in, to); err != nil {
			return Forward{}, err
		}
		row.Path = &to.Path
	case to.Port < 1 || to.Port > 65535:
		return Forward{}, ErrPort
	default:
		port := int32(to.Port) //nolint:gosec // checked above
		row.Port = &port
	}
	var out Forward
	err := db.InTx(ctx, s.o.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// Neither the agent nor the Space goes meanwhile.
		if since, err := q.HoldAgent(ctx, agent); errors.Is(err, pgx.ErrNoRows) || err == nil && since != nil {
			return space.ErrNotFound
		} else if err != nil {
			return err
		}
		if _, err := q.HoldGrant(ctx, dbq.HoldGrantParams{SpaceID: in, AgentID: agent}); errors.Is(err, pgx.ErrNoRows) {
			return space.ErrNotFound
		} else if err != nil {
			return err
		}
		if n, err := q.CountPortForwards(ctx, agent); err != nil {
			return err
		} else if n >= most {
			return ErrMany
		}
		fresh, err := q.InsertPortForward(ctx, row)
		if err != nil {
			return err
		}
		have, err := q.GetPortForwardNamed(ctx, name)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTaken // until a moment ago
		}
		if err != nil {
			return err
		}
		out = s.forward(have)
		if fresh == 0 && (out.Agent != agent || out.Space != in || out.To != to) {
			return ErrTaken
		}
		return nil
	})
	if err != nil {
		return Forward{}, fmt.Errorf("open a port forward: %w", err)
	}
	s.o.Log.Info("port forward opened", "forward", out.ID, "space", in, "agent", agent)
	s.o.Spaces.Notify()
	return out, nil
}

// List returns the links of an agent, the oldest first.
func (s *Service) List(ctx context.Context, agent uuid.UUID) ([]Forward, error) {
	rows, err := dbq.New(s.o.Pool).ListPortForwards(ctx, agent)
	if err != nil {
		return nil, fmt.Errorf("list the port forwards of agent %s: %w", agent, err)
	}
	out := make([]Forward, len(rows))
	for i, r := range rows {
		out[i] = s.forward(r.PortForward)
		out[i].SpaceName = r.Space
	}
	return out, nil
}

// Look is List, and looks at each what opening it comes to now. That is no use of the
// machine.
func (s *Service) Look(ctx context.Context, agent uuid.UUID) ([]Forward, error) {
	out, err := s.List(ctx, agent)
	if err != nil || !s.Ready() {
		return out, err
	}
	in := map[uuid.UUID][]*Forward{}
	for i := range out {
		in[out[i].Space] = append(in[out[i].Space], &out[i])
	}
	// One after another in each Space, over one connection.
	var all sync.WaitGroup
	for _, there := range in {
		all.Go(func() {
			for _, f := range there {
				f.State = s.state(ctx, f)
			}
		})
	}
	all.Wait()
	return out, ctx.Err()
}

func (s *Service) state(ctx context.Context, f *Forward) State {
	err := s.o.Spaces.As(f.Agent).Quietly().CheckForward(ctx, f.Space, f.To)
	_, said := errors.AsType[*space.InvalidError](err)
	switch {
	case err == nil:
		return StateThere
	case errors.Is(err, space.ErrNothingListens):
		return StateSilent
	case errors.Is(err, space.ErrMissing):
		return StateMissing
	case said:
		return StateUnreadable
	}
	return StateAway
}

// Close closes a link of the agent's own, by its name.
func (s *Service) Close(ctx context.Context, agent uuid.UUID, name string) (Forward, error) {
	row, err := dbq.New(s.o.Pool).DeletePortForwardOf(ctx, dbq.DeletePortForwardOfParams{Name: name, AgentID: agent})
	if errors.Is(err, pgx.ErrNoRows) {
		return Forward{}, ErrNotFound
	}
	if err != nil {
		return Forward{}, fmt.Errorf("close a port forward: %w", err)
	}
	s.changed(ctx, "port forward closed", row)
	return s.forward(row), nil
}

// CloseByUser closes any link, and tells the agent.
func (s *Service) CloseByUser(ctx context.Context, id uuid.UUID) error {
	return s.byUser(ctx, "port forward closed by the user", id, func(q *dbq.Queries) (dbq.PortForward, error) { return q.DeletePortForward(ctx, id) }, events.ForwardClosed, "closed:"+id.String())
}

// SetPublic says whether anybody can open a link, and tells the agent. Only the user
// comes here: an agent may be talked into making something public, and nobody would
// notice.
func (s *Service) SetPublic(ctx context.Context, id uuid.UUID, public bool) error {
	about := events.ForwardPrivate
	if public {
		about = events.ForwardPublic
	}
	err := s.byUser(ctx, "port forward is "+about+" now", id, func(q *dbq.Queries) (dbq.PortForward, error) {
		return q.SetPortForwardPublic(ctx, dbq.SetPortForwardPublicParams{ID: id, Public: public})
	}, about, about+":"+uuid.NewString())
	if errors.Is(err, ErrNotFound) {
		// It may be so already.
		if _, err := dbq.New(s.o.Pool).GetPortForward(ctx, id); err == nil {
			return nil
		}
	}
	return err
}

func (s *Service) byUser(ctx context.Context, done string, id uuid.UUID, change func(*dbq.Queries) (dbq.PortForward, error), about, request string) error {
	var row dbq.PortForward
	err := db.InTx(ctx, s.o.Pool, func(tx pgx.Tx) (err error) {
		if row, err = change(dbq.New(tx)); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		return rooms.Forwarded(ctx, tx, row.AgentID, request, events.Forward{About: about, Names: []string{row.Name}}, s.o.Clock.Now())
	})
	if errors.Is(err, ErrNotFound) {
		return err
	}
	if err != nil {
		return fmt.Errorf("change port forward %s: %w", id, err)
	}
	s.changed(ctx, done, row)
	return nil
}

// changed cuts off what may not go on, before whoever changed it hears that it is done.
func (s *Service) changed(ctx context.Context, done string, row dbq.PortForward) {
	s.Recheck(ctx)
	s.o.Log.Info(done, "forward", row.ID, "space", row.SpaceID, "agent", row.AgentID)
	s.o.Spaces.Notify()
}

// ticket is worth one sign-in at one link.
type ticket struct {
	forward uuid.UUID
	session []byte
	path    string
	until   time.Time
}

const (
	// ticketFor is how long a browser has to get from the Web UI to the link.
	ticketFor = time.Minute
	// maxTickets is how many there are at most: only the user gets any.
	maxTickets = 1000
)

// Enter returns where the user, who is signed in with a session, goes on to a link: to
// a path of it, signed in there as well. The address works once.
func (s *Service) Enter(ctx context.Context, session []byte, name, to string) (string, error) {
	f, err := s.find(ctx, name)
	if err != nil {
		return "", err
	}
	now, key := s.o.Clock.Now(), rand.Text()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, t := range s.tickets {
		if !now.Before(t.until) || len(s.tickets) >= maxTickets {
			delete(s.tickets, k)
		}
	}
	s.tickets[key] = ticket{forward: f.ID, session: session, path: localPath(to), until: now.Add(ticketFor)}
	return s.origin(f.Name) + enterPath + "?" + url.Values{"ticket": {key}}.Encode(), nil
}

// redeem takes a ticket, which is gone then.
func (s *Service) redeem(key string) (ticket, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tickets[key]
	delete(s.tickets, key)
	return t, ok && s.o.Clock.Now().Before(t.until)
}

// find returns the link with a name, unless none can be opened at all.
func (s *Service) find(ctx context.Context, name string) (Forward, error) {
	if !s.Ready() || !named.MatchString(name) {
		return Forward{}, ErrNotFound
	}
	row, err := dbq.New(s.o.Pool).GetPortForwardNamed(ctx, name)
	if errors.Is(err, pgx.ErrNoRows) {
		return Forward{}, ErrNotFound
	}
	if err != nil {
		return Forward{}, fmt.Errorf("look up a port forward: %w", err)
	}
	return s.forward(row), nil
}
