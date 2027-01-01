// Package keeper looks after the containers that are Spaces on the Docker of
// the machine Letterati runs on. Whoever holds Docker's socket is as good as
// root there, so the core does not: a process of its own does, `letterati
// keeper`, and the core asks it for things over another socket (Client).
//
// It can be asked for little, and only by a Space's id. What a container is made
// of, such as its image, its mounts and its limits, the keeper alone decides
// from its settings: a core that somebody took over must not get the host
// through it. A script that it runs, it runs within a container.
//
// It keeps nothing itself, and does nothing unasked: a container it finds and
// cannot place may belong to a Space of a database that is only away. Whatever
// it touches has its labels, and it looks at them each time: two Letterati may
// share one Docker, each with a name of its own (Options.Name).
package keeper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// What every container has, whatever its image. The image has this user, with
// this home.
const (
	user     = "agent"
	home     = "/home/agent"
	hostname = "letterati"
	// processes is how many there may be in one, so that a program that starts
	// itself over and over does not take the host along.
	processes = 4096
)

// The labels of what is the keeper's: whose, and which Space's.
const (
	labelKeeper  = "letterati.keeper"
	labelMachine = "letterati.machine"
)

// here begins the name of an image that no registry has: it is only on this
// Docker, and never asked for elsewhere.
const here = "localhost/"

const (
	// maxInput is how much a script may be given to read. The daemon is the
	// biggest thing that goes in this way.
	maxInput = 128 << 20
	// maxPrinted is how much of what it prints is told, from the end.
	maxPrinted = 64 << 10
	// leaving is how long what is going on may take when the keeper stops.
	leaving = 8 * time.Second
	// late is how long after a machine was deleted it is not made again. A core
	// asks for that at the same time as it still asks for the machine, and one
	// that came back would never go: no Space knows it any more.
	late = time.Minute
)

// Options are what the keeper goes by. The core has no say in any of them.
type Options struct {
	// Docker is the engine's socket.
	Docker string
	// Name begins the name of whatever the keeper makes, and is on its labels.
	Name string
	// Image is what containers are made from.
	Image string
	// Memory is how much one may use, in bytes.
	Memory int64
	Log    *slog.Logger
}

// Keeper holds the engine.
type Keeper struct {
	o      Options
	docker *docker

	mu sync.Mutex
	// turns has a channel for each machine, which whoever changes it holds.
	turns map[uuid.UUID]chan struct{}
	// deleted says when, for as long as it matters.
	deleted map[uuid.UUID]time.Time
	// streams are ended when Serve ends.
	streams context.Context
	// shared is held while the network is looked for and made.
	shared sync.Mutex
}

// New returns a keeper; Serve lets the core ask it.
func New(o Options) *Keeper {
	return &Keeper{o: o, docker: newDocker(o.Docker), streams: context.Background(), turns: map[uuid.UUID]chan struct{}{}, deleted: map[uuid.UUID]time.Time{}}
}

// Machine is a container as the core is told of it.
type Machine struct {
	// ID is Docker's, and another one when the container was made anew; empty
	// when there is none.
	ID string `json:"id"`
	// Name is what the user calls it by at a shell.
	Name    string `json:"name"`
	Running bool   `json:"running"`
}

// Kind is why something could not be done.
type Kind string

const (
	// Away means that the keeper does not answer.
	Away Kind = "away"
	// Image means that the image cannot be had.
	Image Kind = "image"
	// Room means that a disk is full.
	Room Kind = "room"
	// Stopped means that the container does not run.
	Stopped Kind = "stopped"
	// Refused is all else that Docker says no to.
	Refused Kind = "refused"
)

// Error is why something could not be done, with what the system said.
type Error struct {
	Kind   Kind   `json:"kind"`
	Detail string `json:"detail"`
}

func (e *Error) Error() string { return string(e.Kind) + ": " + e.Detail }

// errForeign means that something has our name and is not ours.
var errForeign = errors.New("there is one of this name that is not Letterati's")

func (k *Keeper) name(id uuid.UUID) string { return k.o.Name + "-" + id.String() }

// volume is where the home of a machine is.
func (k *Keeper) volume(id uuid.UUID) string { return k.name(id) + "-home" }

func (k *Keeper) labels(id uuid.UUID) map[string]string {
	return map[string]string{labelKeeper: k.o.Name, labelMachine: id.String()}
}

func (k *Keeper) mine(labels map[string]string, id uuid.UUID) bool {
	return labels[labelKeeper] == k.o.Name && labels[labelMachine] == id.String()
}

// bury remembers that a machine was deleted.
func (k *Keeper) bury(id uuid.UUID) {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := time.Now() //nolint:forbidigo // no rule of the product, only a guard
	maps.DeleteFunc(k.deleted, func(_ uuid.UUID, at time.Time) bool { return now.Sub(at) > late })
	k.deleted[id] = now
}

func (k *Keeper) buried(id uuid.UUID) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	at, ok := k.deleted[id]
	return ok && time.Since(at) <= late //nolint:forbidigo // as above
}

// turn waits until nobody else changes a machine.
func (k *Keeper) turn(ctx context.Context, id uuid.UUID) (over func(), err error) {
	k.mu.Lock()
	t := k.turns[id]
	if t == nil {
		t = make(chan struct{}, 1)
		k.turns[id] = t
	}
	k.mu.Unlock()
	select {
	case t <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// A core that asked and is gone by now wants nothing any more: another may
	// have asked for the opposite since.
	if ctx.Err() != nil {
		<-t
		return nil, ctx.Err()
	}
	return func() { <-t }, nil
}

// find looks for a machine's container.
func (k *Keeper) find(ctx context.Context, id uuid.UUID) (Machine, error) {
	var c struct {
		ID     string
		State  struct{ Running bool }
		Config struct{ Labels map[string]string }
	}
	m := Machine{Name: k.name(id)}
	err := k.docker.call(ctx, http.MethodGet, "/containers/"+m.Name+"/json", nil, &c)
	if missing(err) {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	if !k.mine(c.Config.Labels, id) {
		return m, fmt.Errorf("container %s: %w", m.Name, errForeign)
	}
	m.ID, m.Running = c.ID, c.State.Running
	return m, nil
}

// ensure has a machine's container there and running, made anew if asked for.
// It goes on where another was broken off.
func (k *Keeper) ensure(ctx context.Context, id uuid.UUID, anew bool) (Machine, error) {
	m, err := k.find(ctx, id)
	if err != nil || m.Running && !anew {
		return m, err
	}
	// The image may take minutes, and nobody else has to wait for that.
	if m.ID == "" || anew {
		if err := k.image(ctx, anew); err != nil {
			return m, err
		}
	}
	over, err := k.turn(ctx, id)
	if err != nil {
		return m, err
	}
	defer over()
	if k.buried(id) {
		return Machine{}, errors.New("this machine has just been deleted")
	}
	// The engine goes on with what it was asked for when nobody waits for the
	// answer, and then somebody else's turn would begin in the middle of it.
	ctx = context.WithoutCancel(ctx)
	if m, err = k.find(ctx, id); err != nil {
		return m, err
	}
	if m.ID != "" && anew {
		if err := k.remove(ctx, m); err != nil {
			return m, err
		}
		m.ID, m.Running = "", false
	}
	made := m.ID == ""
	if made {
		if m.ID, err = k.create(ctx, id); err != nil {
			return m, err
		}
	}
	if !m.Running {
		if err := k.docker.call(ctx, http.MethodPost, "/containers/"+m.ID+"/start", nil, nil); err != nil {
			if made {
				// It never ran. The next one is made with what is set by then.
				err = errors.Join(err, k.remove(ctx, m))
			}
			return m, err
		}
		m.Running = true
		k.o.Log.Info("machine started", "space", id, "made", made)
	}
	return m, nil
}

// image makes sure that there is one to make a container from. The newest is
// asked for when one is to be made anew; if it cannot be had, the one that is
// here does.
func (k *Keeper) image(ctx context.Context, newest bool) error {
	err := k.docker.call(ctx, http.MethodGet, "/images/"+k.o.Image+"/json", nil, nil)
	if err != nil && !missing(err) {
		return err
	}
	found := err == nil
	if found && (!newest || strings.HasPrefix(k.o.Image, here)) {
		return nil
	}
	if !strings.HasPrefix(k.o.Image, here) {
		k.o.Log.Info("fetching the image", "image", k.o.Image)
		err = k.docker.pull(ctx, k.o.Image)
	}
	if err == nil || ctx.Err() != nil {
		return ctx.Err()
	}
	if found {
		k.o.Log.Warn("the newest image cannot be had; the one that is here is used", "image", k.o.Image, "err", err)
		return nil
	}
	if full(err) {
		return err
	}
	return &Error{Kind: Image, Detail: k.o.Image + ": " + err.Error()}
}

func (k *Keeper) create(ctx context.Context, id uuid.UUID) (string, error) {
	if err := k.network(ctx); err != nil {
		return "", err
	}
	var v struct{ Labels map[string]string }
	// One that is there is answered with as it is.
	err := k.docker.call(ctx, http.MethodPost, "/volumes/create", map[string]any{"Name": k.volume(id), "Labels": k.labels(id)}, &v)
	if err != nil {
		return "", err
	}
	if !k.mine(v.Labels, id) {
		return "", fmt.Errorf("volume %s: %w", k.volume(id), errForeign)
	}
	var made struct{ ID string }
	err = k.docker.call(ctx, http.MethodPost, "/containers/create?name="+k.name(id), map[string]any{
		"Image": k.o.Image, "Entrypoint": []string{"sleep", "infinity"}, "Cmd": []string{},
		"User": user, "WorkingDir": home, "Hostname": hostname, "Labels": k.labels(id),
		// What a login has, and a program that Docker starts has not.
		"Env": []string{"USER=" + user, "LOGNAME=" + user, "SHELL=/bin/bash"},
		"HostConfig": map[string]any{
			"Init": true, "RestartPolicy": map[string]any{"Name": "unless-stopped"},
			"Memory": k.o.Memory, "PidsLimit": processes, "NetworkMode": k.o.Name,
			"Mounts": []map[string]any{{"Type": "volume", "Source": k.volume(id), "Target": home}},
		},
	}, &made)
	return made.ID, err
}

// network makes sure that there is the one all machines are in. They are apart
// from each other there, and Docker keeps its networks apart from each other:
// the core's among them.
func (k *Keeper) network(ctx context.Context) error {
	k.shared.Lock()
	defer k.shared.Unlock()
	var n struct{ Labels map[string]string }
	err := k.docker.call(ctx, http.MethodGet, "/networks/"+k.o.Name, nil, &n)
	if err == nil && n.Labels[labelKeeper] != k.o.Name {
		return fmt.Errorf("network %s: %w", k.o.Name, errForeign)
	}
	if !missing(err) {
		return err
	}
	err = k.docker.call(ctx, http.MethodPost, "/networks/create", map[string]any{
		"Name": k.o.Name, "Driver": "bridge", "CheckDuplicate": true, "Labels": map[string]string{labelKeeper: k.o.Name},
		"Options": map[string]string{"com.docker.network.bridge.enable_icc": "false"},
	}, nil)
	if e, ok := errors.AsType[*engineError](err); ok && e.status == http.StatusConflict {
		// Another keeper of this name was faster: it is as good as this one's.
		return k.docker.call(ctx, http.MethodGet, "/networks/"+k.o.Name, nil, nil)
	}
	return err
}

// remove ends what runs in a container and takes it away. The home stays.
func (k *Keeper) remove(ctx context.Context, m Machine) error {
	err := k.docker.call(ctx, http.MethodDelete, "/containers/"+m.ID+"?force=1&v=1", nil, nil)
	if missing(err) {
		return nil
	}
	return err
}

func (k *Keeper) stop(ctx context.Context, id uuid.UUID) error {
	over, err := k.turn(ctx, id)
	if err != nil {
		return err
	}
	defer over()
	ctx = context.WithoutCancel(ctx)
	m, err := k.find(ctx, id)
	if err != nil || !m.Running {
		return err
	}
	k.o.Log.Info("machine stopped", "space", id)
	return k.docker.call(ctx, http.MethodPost, "/containers/"+m.ID+"/stop?t=10", nil, nil)
}

// delete takes a machine away with its home. What has its name and is not ours
// is none.
func (k *Keeper) delete(ctx context.Context, id uuid.UUID) error {
	over, err := k.turn(ctx, id)
	if err != nil {
		return err
	}
	defer over()
	k.bury(id)
	ctx = context.WithoutCancel(ctx)
	m, err := k.find(ctx, id)
	if err != nil && !errors.Is(err, errForeign) {
		return err
	}
	if m.ID != "" {
		if err := k.remove(ctx, m); err != nil {
			return err
		}
	}
	var v struct{ Labels map[string]string }
	err = k.docker.call(ctx, http.MethodGet, "/volumes/"+k.volume(id), nil, &v)
	if missing(err) || err == nil && !k.mine(v.Labels, id) {
		return nil
	}
	if err == nil {
		err = k.docker.call(ctx, http.MethodDelete, "/volumes/"+k.volume(id), nil, nil)
	}
	if err == nil {
		k.o.Log.Info("machine deleted", "space", id)
	}
	return err
}

// running is a machine something can be run in.
func (k *Keeper) running(ctx context.Context, id uuid.UUID) (Machine, error) {
	m, err := k.find(ctx, id)
	if err == nil && !m.Running {
		err = &Error{Kind: Stopped, Detail: "container " + m.Name + " does not run"}
	}
	return m, err
}

// Ran is how a script ended.
type Ran struct {
	ExitCode int    `json:"exit_code"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
}

// run runs a script in a machine, as its user.
func (k *Keeper) run(ctx context.Context, id uuid.UUID, script string, input io.Reader) (Ran, error) {
	m, err := k.running(ctx, id)
	if err != nil {
		return Ran{}, err
	}
	exec, c, err := k.docker.exec(ctx, m.ID, "/bin/sh", "-c", script)
	if err != nil {
		return Ran{}, err
	}
	defer context.AfterFunc(ctx, func() { _ = c.Close() })()
	fed := make(chan struct{})
	go func() {
		defer close(fed)
		// It may end without having read all of it.
		_, _ = io.Copy(c.UnixConn, input)
		_ = c.CloseWrite()
	}()
	var stdout, stderr tail
	err = split(c, &stdout, &stderr)
	_ = c.Close()
	<-fed
	if ctx.Err() != nil {
		return Ran{}, ctx.Err()
	}
	if err != nil {
		return Ran{}, err
	}
	// The engine may still be about to write down how it ended.
	for range 500 {
		var e struct {
			Running  bool
			ExitCode *int
		}
		if err := k.docker.call(ctx, http.MethodGet, "/exec/"+exec+"/json", nil, &e); err != nil {
			return Ran{}, err
		}
		if !e.Running && e.ExitCode != nil {
			return Ran{ExitCode: *e.ExitCode, Stdout: string(stdout), Stderr: string(stderr)}, nil
		}
		time.Sleep(10 * time.Millisecond) //nolint:forbidigo // waits for the engine
	}
	return Ran{}, errors.New("the engine does not say how the script ended")
}

// tail keeps the end of what a script prints: who wrote what is in the
// container decides how much that is.
type tail []byte

func (t *tail) Write(p []byte) (int, error) {
	*t = append(*t, p...)
	if n := len(*t) - maxPrinted; n > maxPrinted {
		*t = append(tail(nil), (*t)[n:]...)
	}
	return len(p), nil
}

// join is what connects a stream to the daemon in a machine. The core has put
// it there, and only ever changes what it does by adding to it.
const join = `exec "$HOME"/.letterati/bin/letterati-spaced join`

// connect joins a stream of the core's to the daemon, until either ends.
func (k *Keeper) connect(w http.ResponseWriter, r *http.Request, id uuid.UUID) error {
	m, err := k.running(r.Context(), id)
	if err != nil {
		return err
	}
	_, inner, err := k.docker.exec(r.Context(), m.ID, "/bin/sh", "-c", join)
	if err != nil {
		return err
	}
	defer func() { _ = inner.Close() }()
	outer, buffered, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return err
	}
	defer func() { _ = outer.Close() }()
	defer context.AfterFunc(k.streams, func() { _ = inner.Close() })()
	if _, err := io.WriteString(outer, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n"); err != nil {
		return nil //nolint:nilerr // whoever asked is gone
	}
	go func() {
		// The end of what the core says, or of the core: the program there ends
		// with it, and what it still prints is passed on until then.
		if _, err := io.Copy(inner.UnixConn, buffered); err != nil || inner.CloseWrite() != nil {
			_ = inner.Close()
		}
	}()
	_ = split(inner, outer, io.Discard)
	return nil
}

// Handler is what the core can ask for. There is no more than this.
func (k *Keeper) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) { reply(w, struct{}{}) })
	// Which image that is, the keeper knows alone.
	mux.HandleFunc("POST /image", func(w http.ResponseWriter, r *http.Request) {
		if err := k.image(r.Context(), false); err != nil {
			k.fail(w, r, uuid.Nil, err)
			return
		}
		reply(w, struct{}{})
	})
	one := func(pattern string, do func(w http.ResponseWriter, r *http.Request, id uuid.UUID) (any, error)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			id, err := uuid.Parse(r.PathValue("id"))
			// It goes into names and paths, so in one way of writing only.
			if err != nil || id.String() != r.PathValue("id") || id == uuid.Nil {
				http.Error(w, "a machine is named by a UUID", http.StatusBadRequest)
				return
			}
			res, err := do(w, r, id)
			switch {
			case err != nil:
				k.fail(w, r, id, err)
			case res != nil:
				reply(w, res)
			}
		})
	}
	one("GET /machines/{id}", func(_ http.ResponseWriter, r *http.Request, id uuid.UUID) (any, error) {
		return k.find(r.Context(), id)
	})
	one("POST /machines/{id}/start", func(_ http.ResponseWriter, r *http.Request, id uuid.UUID) (any, error) {
		return k.ensure(r.Context(), id, false)
	})
	one("POST /machines/{id}/rebuild", func(_ http.ResponseWriter, r *http.Request, id uuid.UUID) (any, error) {
		return k.ensure(r.Context(), id, true)
	})
	one("POST /machines/{id}/stop", func(_ http.ResponseWriter, r *http.Request, id uuid.UUID) (any, error) {
		return struct{}{}, k.stop(r.Context(), id)
	})
	one("DELETE /machines/{id}", func(_ http.ResponseWriter, r *http.Request, id uuid.UUID) (any, error) {
		return struct{}{}, k.delete(r.Context(), id)
	})
	one("POST /machines/{id}/run", func(w http.ResponseWriter, r *http.Request, id uuid.UUID) (any, error) {
		return k.run(r.Context(), id, r.URL.Query().Get("script"), http.MaxBytesReader(w, r.Body, maxInput))
	})
	one("POST /machines/{id}/connect", func(w http.ResponseWriter, r *http.Request, id uuid.UUID) (any, error) {
		return nil, k.connect(w, r, id)
	})
	return mux
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (k *Keeper) fail(w http.ResponseWriter, r *http.Request, id uuid.UUID, err error) {
	if r.Context().Err() != nil {
		return // nobody waits for the answer
	}
	why, ok := errors.AsType[*Error](err)
	switch {
	case ok:
	case full(err):
		why = &Error{Kind: Room, Detail: err.Error()}
	default:
		why = &Error{Kind: Refused, Detail: err.Error()}
	}
	k.o.Log.Warn("not done", "space", id, "asked", r.Pattern, "kind", why.Kind, "err", why.Detail)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusConflict)
	_ = json.NewEncoder(w).Encode(why)
}

// Serve lets whoever can open the socket ask, until ctx ends. What goes on
// then is finished first, but for the streams to the daemons: the core opens
// those again once somebody listens here.
func (k *Keeper) Serve(ctx context.Context, socket string) error {
	ln, err := listen(ctx, socket)
	if err != nil {
		return err
	}
	k.streams = ctx
	srv := &http.Server{Handler: k.Handler(), ReadHeaderTimeout: 10 * time.Second, MaxHeaderBytes: 64 << 10}
	stopped := make(chan struct{})
	defer context.AfterFunc(ctx, func() {
		defer close(stopped)
		ctx, cancel := context.WithTimeout(context.Background(), leaving)
		defer cancel()
		_ = srv.Shutdown(ctx)
		_ = srv.Close()
	})()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-stopped
	return nil
}

// listen makes the socket. In its own container the keeper is root, and the
// core, in another, is not: there it has to be open to everybody, and it is the
// volume that nobody else has. Anywhere else it is the user's alone.
func listen(ctx context.Context, socket string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		return nil, err
	}
	if NewClient(socket).Ping(ctx) == nil {
		return nil, fmt.Errorf("another keeper listens on %s", socket)
	}
	if err := os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "unix", socket)
	if err != nil {
		return nil, err
	}
	mode := os.FileMode(0o600)
	if os.Geteuid() == 0 {
		mode = 0o666
	}
	if err := os.Chmod(socket, mode); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}
