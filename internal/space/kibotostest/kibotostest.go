// Package kibotostest is a Kibotos Cloud for tests: its API over HTTP, as far as
// Letterati uses it, and machines that are containers on the real Docker, in which
// commands really run. Everything about it can go wrong when a test wants it to.
//
// What Kibotos' documentation leaves open is a guess here, and marked as one.
package kibotostest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	connect "connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	kibotos "github.com/felinics/kibotos-sdk/sdks/go"
	"github.com/felinics/kibotos-sdk/sdks/go/rpc/kibotos/ctrl/v1/ctrlv1connect"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/keeper"
)

// The scopes a key can have.
const (
	Read  = "workspaces:read"
	Write = "workspaces:write"
)

// What can be asked of the service, as Fault and Asked name it.
const (
	Zones   = "zones"
	List    = "list"
	Create  = "create"
	Get     = "get"
	Wait    = "wait"
	Start   = "start"
	Stop    = "stop"
	Delete  = "delete"
	Timeout = "timeout"
	Session = "session"
	Input   = "input"
)

// Fault is something that goes wrong with what is asked for next.
type Fault struct {
	// On is what fails; empty for everything.
	On string
	// Done says that it is done all the same, and only the answer is another.
	Done bool
	// Status and Code are the answer; with Status 0 the connection breaks instead.
	Status    int
	Code      string
	Retryable bool
	// Scope is the one that is said to be lacking.
	Scope string
	// Times is how often; 0 for once, and less for as long as Mend is not called.
	Times int
}

// Key is an API key.
type Key struct {
	Organisation string
	Scopes       []string
	// Dead says that it was revoked or has expired: the answer is the same.
	Dead bool
}

// Machine is a Workspace as the service knows it.
type Machine struct {
	kibotos.WorkspaceData
	Organisation string
	// Container is what Docker calls it.
	Container string
	// Runs is how often it was started.
	Runs int

	id uuid.UUID
	// It expires so long after that was put off last.
	expires time.Time
	length  time.Duration
	// moved has something in it when somebody waits for its status.
	moved chan struct{}
}

// Service is a Kibotos Cloud.
type Service struct {
	// URL is where it listens.
	URL string
	// Machines makes the containers, and Mine is told of each before.
	Machines *keeper.Client
	Mine     func(uuid.UUID)
	Log      *slog.Logger
	Clock    clock.Clock

	mux *http.ServeMux
	ctrlv1connect.UnimplementedProcessServiceHandler

	mu   sync.Mutex
	keys map[string]*Key
	// longest is how long the machines of an organisation may run.
	longest   map[string]time.Duration
	machines  map[string]*Machine
	asked     map[string]int
	made      int
	requests  map[string]request // by organisation and idempotency key
	faults    []*Fault
	down      bool
	held      map[kibotos.WorkspaceStatus]chan struct{}
	sessions  map[string]session // by credential
	programs  map[string]*program
	kept      int
	lines     map[int]context.CancelFunc
	line      int
	drops     int               // as DropOutput has it
	furnished map[string][]byte // as Furnish has it, by path
}

type request struct{ body, id string }

type session struct {
	workspace string
	run       int
}

// New returns a service that is not listening yet: it is a handler, and URL has to be
// set to where that is reached. It ends with ctx.
func New(ctx context.Context, machines *keeper.Client, mine func(uuid.UUID), clk clock.Clock, log *slog.Logger) *Service {
	s := &Service{
		Machines: machines, Mine: mine, Clock: clk, Log: log, mux: http.NewServeMux(),
		keys: map[string]*Key{}, longest: map[string]time.Duration{}, machines: map[string]*Machine{}, asked: map[string]int{},
		requests: map[string]request{}, held: map[kibotos.WorkspaceStatus]chan struct{}{}, sessions: map[string]session{}, programs: map[string]*program{}, furnished: map[string][]byte{},
		kept: 1 << 20, lines: map[int]context.CancelFunc{},
	}
	for pattern, one := range map[string]struct {
		on, scope string
		do        func(*Key, *http.Request) (int, any)
	}{
		"GET /v1/zones":                    {Zones, "", s.zones},
		"GET /v1/workspaces":               {List, Read, s.list},
		"POST /v1/workspaces":              {Create, Write, s.create},
		"GET /v1/workspaces/{id}":          {Get, Read, s.get},
		"GET /v1/workspaces/{id}/wait":     {Wait, Read, s.wait},
		"POST /v1/workspaces/{id}/start":   {Start, Write, s.start},
		"POST /v1/workspaces/{id}/stop":    {Stop, Write, s.stop},
		"DELETE /v1/workspaces/{id}":       {Delete, Write, s.remove},
		"POST /v1/workspaces/{id}/timeout": {Timeout, Write, s.timeout},
		// The documentation has no other scope for it.
		"POST /v1/workspaces/{id}/sessions": {Session, Write, s.session},
	} {
		s.mux.HandleFunc(pattern, s.answer(one.on, one.scope, one.do))
	}
	rpc := connect.NewServer()
	ctrlv1connect.RegisterProcessServiceHandler(rpc, s)
	connecthttp.Mount(s.mux, rpc)
	go s.expire(ctx)
	return s
}

// AddKey makes an API key of an organisation, with all it takes unless scopes are
// named.
func (s *Service) AddKey(organisation string, scopes ...string) string {
	if len(scopes) == 0 {
		scopes = []string{Read, Write}
	}
	key := "kb_test_" + rand.Text()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys[key] = &Key{Organisation: organisation, Scopes: scopes}
	return key
}

// Kill revokes a key.
func (s *Service) Kill(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys[key].Dead = true
}

// Limit has the machines of an organisation run no longer than this at a time.
func (s *Service) Limit(organisation string, longest time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.longest[organisation] = longest
}

func (s *Service) most(organisation string) time.Duration {
	if d := s.longest[organisation]; d > 0 {
		return d
	}
	return 24 * time.Hour
}

// Break has something go wrong.
func (s *Service) Break(f Fault) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f.Times == 0 {
		f.Times = 1
	}
	s.faults = append(s.faults, &f)
}

// Mend ends all that goes wrong.
func (s *Service) Mend() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.faults, s.down, s.drops = nil, false, 0
}

// Leave has it answer nobody until Mend, with every connection cut.
func (s *Service) Leave() {
	s.mu.Lock()
	s.down = true
	s.mu.Unlock()
	s.Cut()
}

// Cut breaks every stream there is. The programs go on, and whoever read them can go
// on where they were.
func (s *Service) Cut() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, cut := range s.lines {
		cut()
	}
}

// Keep sets how much of what a program prints is kept for those that come back.
func (s *Service) Keep(bytes int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kept = bytes
}

// DropOutput has the next n streams that are gone on with miss a piece.
func (s *Service) DropOutput(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drops = n
}

// Furnish has every machine that is made from now on come with a program, at a path
// under the home directory.
func (s *Service) Furnish(path string, program []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.furnished[path] = program
}

// Hold keeps machines in a status, which is one on the way to another, until letGo.
func (s *Service) Hold(status kibotos.WorkspaceStatus) (letGo func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := make(chan struct{})
	s.held[status] = held
	return sync.OnceFunc(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.held, status)
		close(held)
	})
}

// Asked is how often something was asked for.
func (s *Service) Asked(what string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asked[what]
}

// Made is how many machines were ever made.
func (s *Service) Made() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.made
}

// All are the machines there are, the oldest first.
func (s *Service) All() []Machine {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Machine, 0, len(s.machines))
	for _, m := range s.machines {
		out = append(out, *m)
	}
	slices.SortFunc(out, func(a, b Machine) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// Left is how long a machine still runs unless that is put off; false when it does
// not run.
func (s *Service) Left(id string) (time.Duration, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.machines[id]
	if m == nil || m.Status != kibotos.WorkspaceStatusAvailable {
		return 0, false
	}
	return m.expires.Sub(s.Clock.Now()), true
}

// Late says that a machine that runs is closer to its end than a core lets it come,
// which puts that off when two thirds of the time are left.
func (s *Service) Late() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.machines {
		if m.Status == kibotos.WorkspaceStatusAvailable && m.expires.Sub(s.Clock.Now()) < m.length*3/5 {
			return true
		}
	}
	return false
}

// Close ends all that runs in the machines.
func (s *Service) Close() {
	s.Cut()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.down = true
	for _, p := range s.programs {
		p.stop()
	}
}

// Relabel changes a label of a machine, as its owner can.
func (s *Service) Relabel(id, key, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.machines[id]
	m.Labels = maps.Clone(m.Labels)
	m.Labels[key] = value
}

// Add makes a machine that is somebody else's.
func (s *Service) Add(organisation, name string, labels map[string]string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := &Machine{Organisation: organisation, moved: make(chan struct{})}
	m.ID, m.Name, m.Labels, m.Zone, m.Status = newID(), &name, labels, "test-1", kibotos.WorkspaceStatusStopped
	s.machines[m.ID] = m
	return m.ID
}

// Lose has a machine be gone, as when somebody else deletes it.
func (s *Service) Lose(ctx context.Context, id string) error {
	s.mu.Lock()
	m := s.machines[id]
	delete(s.machines, id)
	s.mu.Unlock()
	s.end(id, m.Runs)
	return s.Machines.Delete(ctx, m.id)
}

var ids struct {
	sync.Mutex
	last int
}

// newID sorts by when it was made.
func newID() string {
	ids.Lock()
	defer ids.Unlock()
	ids.last++
	return fmt.Sprintf("wks_%06d%s", ids.last, strings.ToLower(rand.Text()[:20]))
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

func problem(status int, code string, retryable bool, details map[string]any) (int, any) {
	if details == nil {
		details = map[string]any{}
	}
	return status, map[string]any{"error": map[string]any{
		"code": code, "message": "It was refused: " + code + ".", "status": status, "request_id": "req_test", "retryable": retryable, "details": details,
	}}
}

func write(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if body != nil {
		_ = json.NewEncoder(w).Encode(body)
	}
}

// fault returns what goes wrong with something, if it does.
func (s *Service) fault(on string) *Fault {
	for i, f := range s.faults {
		if f.On != "" && f.On != on {
			continue
		}
		if f.Times--; f.Times == 0 {
			s.faults = slices.Delete(s.faults, i, i+1)
		}
		return f
	}
	return nil
}

func (s *Service) answer(on, scope string, do func(*Key, *http.Request) (int, any)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.asked[on]++
		wrong, down := s.fault(on), s.down
		var key *Key
		if k := s.keys[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]; k != nil && !k.Dead {
			copied := *k
			key = &copied
		}
		s.mu.Unlock()
		if down {
			panic(http.ErrAbortHandler)
		}
		status, body := 0, any(nil)
		if wrong == nil || wrong.Done {
			switch {
			case key == nil:
				status, body = problem(http.StatusUnauthorized, "unauthenticated", false, nil)
			case scope != "" && !slices.Contains(key.Scopes, scope):
				// A guess: that this comes before it is looked for what is asked about.
				status, body = problem(http.StatusForbidden, "permission_denied", false, map[string]any{"required_scope": scope})
			default:
				status, body = do(key, r)
			}
		}
		if wrong != nil {
			if wrong.Status == 0 {
				panic(http.ErrAbortHandler)
			}
			var details map[string]any
			if wrong.Scope != "" {
				details = map[string]any{"required_scope": wrong.Scope}
			}
			status, body = problem(wrong.Status, wrong.Code, wrong.Retryable, details)
		}
		write(w, status, body)
	}
}

func (s *Service) zones(*Key, *http.Request) (int, any) {
	about := "Somewhere"
	return http.StatusOK, map[string]any{"data": []kibotos.Zone{
		{ID: "test-1", DisplayName: "TEST-1", Description: &about, Default: true, Status: kibotos.ZoneStatusAvailable},
		{ID: "test-2", DisplayName: "TEST-2", Status: kibotos.ZoneStatusAvailable},
	}, "next_page_token": nil}
}

func (s *Service) list(key *Key, r *http.Request) (int, any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data := []kibotos.WorkspaceData{}
	for _, m := range s.machines {
		fits := m.Organisation == key.Organisation
		for k, v := range r.URL.Query() {
			if label, ok := strings.CutPrefix(k, "label."); ok {
				fits = fits && m.Labels[label] == v[0]
			}
		}
		if fits {
			data = append(data, m.WorkspaceData)
		}
	}
	return http.StatusOK, map[string]any{"data": data, "next_page_token": nil, "unavailable_zones": []string{}}
}

func (s *Service) create(key *Key, r *http.Request) (int, any) {
	var in kibotos.CreateWorkspaceRequest
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return problem(http.StatusBadRequest, "invalid_request", false, nil)
	}
	raw, _ := json.Marshal(in)
	s.mu.Lock()
	defer s.mu.Unlock()
	same := key.Organisation + " " + r.Header.Get("Idempotency-Key")
	if before, ok := s.requests[same]; ok && r.Header.Get("Idempotency-Key") != "" {
		if before.body != string(raw) {
			return problem(http.StatusConflict, "idempotency_key_reused", false, nil)
		}
		if m := s.machines[before.id]; m != nil {
			return http.StatusAccepted, m.WorkspaceData
		}
		return problem(http.StatusNotFound, "workspace_not_found", false, nil)
	}
	zone, about := in.Zone, in.Name
	if zone == "" {
		zone = "test-1"
	}
	now := s.Clock.Now()
	m := &Machine{Organisation: key.Organisation, Runs: 1, id: uuid.New(), moved: make(chan struct{})}
	s.putOff(m, min(time.Hour, s.most(key.Organisation)))
	m.ID, m.Name, m.Labels, m.Zone, m.Status, m.CreatedAt, m.UpdatedAt = newID(), &about, in.Labels, zone, kibotos.WorkspaceStatusCreating, now, now
	m.Resources = kibotos.WorkspaceResources{Vcpus: in.Resources.Vcpus, MemoryMib: in.Resources.MemoryMib, DiskMib: in.Resources.DiskMib}
	s.machines[m.ID], s.requests[same] = m, request{string(raw), m.ID}
	s.made++
	if s.Mine != nil {
		s.Mine(m.id)
	}
	go s.become(m, kibotos.WorkspaceStatusCreating, kibotos.WorkspaceStatusAvailable, s.run(m))
	return http.StatusAccepted, m.WorkspaceData
}

// run has the container of a machine run.
func (s *Service) run(m *Machine) func(context.Context) error {
	return func(ctx context.Context) error {
		now, err := s.Machines.Start(ctx, m.id)
		s.mu.Lock()
		m.Container = now.Name
		var programs map[string][]byte
		if m.Runs == 1 {
			programs = maps.Clone(s.furnished)
		}
		s.mu.Unlock()
		for path, program := range programs {
			if err != nil {
				break
			}
			put := exec.CommandContext(ctx, "docker", "exec", "-i", "-u", "agent", now.Name, "sh", "-c",
				`cd && umask 077 && mkdir -p "$(dirname "$1")" && cat > "$1" && chmod 700 "$1"`, "sh", path)
			put.Stdin = bytes.NewReader(program)
			err = put.Run()
		}
		return err
	}
}

// become brings a machine from one status to another by what has to be done for that.
func (s *Service) become(m *Machine, from, to kibotos.WorkspaceStatus, do func(context.Context) error) {
	s.mu.Lock()
	held := s.held[from]
	s.mu.Unlock()
	if held != nil {
		<-held
	}
	err := do(context.Background())
	s.mu.Lock()
	defer s.mu.Unlock()
	if m.Status != from {
		return // it is being deleted
	}
	m.Status = to
	if err != nil {
		s.Log.Warn("a machine of the test cloud", "err", err)
		m.Status, m.Failure = kibotos.WorkspaceStatusFailed, &kibotos.Failure{Code: "internal", Message: err.Error()}
	}
	m.tell()
}

func (m *Machine) tell() {
	close(m.moved)
	m.moved = make(chan struct{})
}

// with finds a machine and does something with it; what the key does not see is not
// there.
func (s *Service) with(key *Key, r *http.Request, do func(*Machine) (int, any)) (int, any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.machines[r.PathValue("id")]
	if m == nil || m.Organisation != key.Organisation {
		return problem(http.StatusNotFound, "workspace_not_found", false, nil)
	}
	return do(m)
}

func (s *Service) get(key *Key, r *http.Request) (int, any) {
	return s.with(key, r, func(m *Machine) (int, any) { return http.StatusOK, m.WorkspaceData })
}

func (s *Service) wait(key *Key, r *http.Request) (int, any) {
	seconds, _ := strconv.Atoi(r.URL.Query().Get("timeout"))
	late := time.After(time.Duration(seconds) * time.Second)
	for {
		var moved chan struct{}
		status, body := s.with(key, r, func(m *Machine) (int, any) {
			moved = m.moved
			if slices.Contains(r.URL.Query()["status"], string(m.Status)) {
				return http.StatusOK, m.WorkspaceData
			}
			if m.Status == kibotos.WorkspaceStatusDeleting {
				return problem(http.StatusConflict, "unexpected_status", false, map[string]any{"workspace": m.WorkspaceData})
			}
			return 0, nil
		})
		if status != 0 {
			return status, body
		}
		select {
		case <-r.Context().Done():
			return problem(http.StatusRequestTimeout, "wait_timeout", true, nil)
		case <-late:
			return problem(http.StatusRequestTimeout, "wait_timeout", true, nil)
		case <-moved:
		}
	}
}

func wrongState(m *Machine) (int, any) {
	return problem(http.StatusConflict, "invalid_state", false, map[string]any{"current_status": m.Status})
}

func (s *Service) start(key *Key, r *http.Request) (int, any) {
	return s.with(key, r, func(m *Machine) (int, any) {
		if m.Status != kibotos.WorkspaceStatusStopped && m.Status != kibotos.WorkspaceStatusFailed {
			return wrongState(m)
		}
		m.Status, m.Failure, m.LastStop = kibotos.WorkspaceStatusStarting, nil, nil
		m.Runs++
		s.putOff(m, min(time.Hour, s.most(m.Organisation)))
		m.tell()
		go s.become(m, kibotos.WorkspaceStatusStarting, kibotos.WorkspaceStatusAvailable, s.run(m))
		return http.StatusAccepted, m.WorkspaceData
	})
}

func (s *Service) stop(key *Key, r *http.Request) (int, any) {
	return s.with(key, r, func(m *Machine) (int, any) {
		if m.Status != kibotos.WorkspaceStatusAvailable {
			return wrongState(m)
		}
		s.stopping(m, kibotos.WorkspaceStopCauseRequested)
		return http.StatusAccepted, m.WorkspaceData
	})
}

// stopping stops a machine, and with it all that runs there.
func (s *Service) stopping(m *Machine, why kibotos.WorkspaceStopCause) {
	m.Status, m.LastStop = kibotos.WorkspaceStatusStopping, &kibotos.WorkspaceStop{Cause: why}
	m.tell()
	id, run := m.ID, m.Runs
	go s.become(m, kibotos.WorkspaceStatusStopping, kibotos.WorkspaceStatusStopped, func(ctx context.Context) error {
		s.end(id, run)
		return s.Machines.Stop(ctx, m.id)
	})
}

func (s *Service) remove(key *Key, r *http.Request) (int, any) {
	return s.with(key, r, func(m *Machine) (int, any) {
		if m.Status != kibotos.WorkspaceStatusDeleting {
			m.Status = kibotos.WorkspaceStatusDeleting
			m.tell()
			go func() {
				s.mu.Lock()
				held := s.held[kibotos.WorkspaceStatusDeleting]
				s.mu.Unlock()
				if held != nil {
					<-held
				}
				s.end(m.ID, m.Runs)
				if m.id != uuid.Nil {
					if err := s.Machines.Delete(context.Background(), m.id); err != nil {
						s.Log.Warn("a machine of the test cloud", "err", err)
					}
				}
				s.mu.Lock()
				defer s.mu.Unlock()
				delete(s.machines, m.ID)
				m.tell()
			}()
		}
		return http.StatusAccepted, m.WorkspaceData
	})
}

func (s *Service) putOff(m *Machine, length time.Duration) {
	m.length, m.expires = length, s.Clock.Now().Add(length)
	m.Timeout = &kibotos.WorkspaceTimeout{Action: kibotos.TimeoutActionStop, ExpiresAt: m.expires}
}

func (s *Service) timeout(key *Key, r *http.Request) (int, any) {
	var in kibotos.Timeout
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return problem(http.StatusBadRequest, "invalid_request", false, nil)
	}
	return s.with(key, r, func(m *Machine) (int, any) {
		length := time.Duration(in.Seconds) * time.Second
		if m.Status != kibotos.WorkspaceStatusAvailable {
			return wrongState(m)
		}
		if length <= 0 || length > s.most(m.Organisation) {
			// A guess: the documentation says so of 0 only.
			return problem(http.StatusBadRequest, "invalid_request", false, nil)
		}
		s.putOff(m, length)
		return http.StatusOK, m.WorkspaceData
	})
}

// expire stops machines when their time is over, until ctx ends.
func (s *Service) expire(ctx context.Context) {
	for ctx.Err() == nil {
		s.mu.Lock()
		for _, m := range s.machines {
			if m.Status == kibotos.WorkspaceStatusAvailable && !s.Clock.Now().Before(m.expires) {
				s.stopping(m, kibotos.WorkspaceStopCauseExpired)
			}
		}
		s.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-s.Clock.After(time.Second):
		}
	}
}

func (s *Service) session(key *Key, r *http.Request) (int, any) {
	var in struct {
		Expected int `json:"expected_generation"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	return s.with(key, r, func(m *Machine) (int, any) {
		if m.Status != kibotos.WorkspaceStatusAvailable || in.Expected != 0 && in.Expected != m.Runs {
			return wrongState(m)
		}
		credential := rand.Text()
		s.sessions[credential] = session{m.ID, m.Runs}
		return http.StatusCreated, map[string]any{
			"id": "wss_" + rand.Text(), "credential": credential, "endpoint": s.URL, "generation": m.Runs, "workspace_id": m.ID,
			"expires_at":             time.Now().Add(15 * time.Minute),
			"max_request_body_bytes": 0,
		}
	})
}
