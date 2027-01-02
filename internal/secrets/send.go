package secrets

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/spacetools"
)

const (
	// within is how long a machine has to take it. One that was stopped starts first.
	within = 2 * time.Minute
	// lookEvery is how often Run looks for commands though nothing rang, and pause comes before
	// trying again what failed.
	lookEvery = 30 * time.Second
	pause     = 5 * time.Second
	// lastOutput is how much of the end of what a command printed is told, in characters, and
	// window how much of it is read for that, in bytes.
	lastOutput = 2_000
	window     = 64 << 10
	// masked stands where the secret was printed, and minPart is how long a part of one has to
	// be to be looked for by itself, in bytes: less than that is in every output.
	masked  = "••••"
	minPart = 4
)

// as is whoever asked, in its Spaces: what the user enters goes only where that one may work.
func (s *Service) as(r Request) space.Agent {
	if r.ByCoding {
		return s.Spaces.ForCoding(r.Asker)
	}
	return s.Spaces.As(r.Asker)
}

// Provide takes what the user entered to where it goes, in the order in which it was asked for.
// replace says that the files that are there may go. It returns the request as it is then: with
// a Problem when nothing came of it and the user can enter it again. A command may still run
// then, which Run waits for. It goes on when whoever calls is gone.
func (s *Service) Provide(ctx context.Context, id uuid.UUID, values [][]byte, replace bool) (Request, error) {
	r, err := s.Get(ctx, id)
	if err != nil {
		return r, err
	}
	if len(values) != len(r.Secrets) {
		return r, ErrValue
	}
	values = slices.Clone(values)
	for i, v := range values {
		if values[i] = clean(v); len(values[i]) == 0 || len(v) > MaxSize {
			return r, ErrValue
		}
	}
	s.mu.Lock()
	s.sending[id] = true // before the row says so, or Run takes it for one that was cut off
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.sending, id)
		s.mu.Unlock()
		s.Bell.Ring()
	}()
	n, err := dbq.New(s.Pool).SendSecret(ctx, id)
	if err != nil {
		return r, fmt.Errorf("send secret %s: %w", id, err)
	}
	if n == 0 {
		return r, ErrOver
	}
	r.tries++
	s.Bell.Ring()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), within)
	defer cancel()
	if r.Command != "" {
		err = s.start(ctx, r, values[0])
	} else {
		err = s.write(ctx, r, values, replace)
	}
	if err != nil {
		return r, err
	}
	return s.Get(ctx, id)
}

// clean is what the user entered as it is written: what stands on one line without the space
// around it, which came along as it was copied, and a whole file as it is.
func clean(v []byte) []byte {
	if t := bytes.TrimSpace(v); !bytes.ContainsAny(t, "\r\n") {
		return t
	}
	return v
}

// write writes the files, and nothing when it is known before that one of them cannot be. With
// replace the user has agreed to what the last Problem told them, and to no more: another file
// may have come there since.
func (s *Service) write(ctx context.Context, r Request, values [][]byte, replace bool) error {
	as := s.as(r)
	may := make([]bool, len(r.Secrets))
	for i, w := range r.Secrets {
		told := r.Problem != nil && r.Problem.Kind == FileThere && slices.Contains(r.Problem.Of, i)
		may[i] = r.Replace || w.Written || replace && told
	}
	var there []int
	refused := false
	for i, w := range r.Secrets {
		f, err := as.MayWrite(ctx, r.Space, w.Path)
		switch {
		case errors.Is(err, space.ErrMissing):
			continue
		case err == nil && f.Dir:
			return s.reopen(ctx, r, Problem{Kind: Refused, Of: []int{i}, Reason: "is a directory"})
		case err != nil:
			return s.reopen(ctx, r, problem(err, i))
		}
		if !r.Replace && !w.Written {
			there = append(there, i)
		}
		refused = refused || !may[i]
	}
	if refused {
		return s.reopen(ctx, r, Problem{Kind: FileThere, Of: there})
	}
	for i := range r.Secrets {
		w := &r.Secrets[i]
		_, err := as.WriteFile(ctx, r.Space, w.Path, bytes.NewReader(values[i]), 0o600, !may[i])
		s.logFile(ctx, r, *w, !may[i], err)
		if err != nil {
			if err := s.keep(ctx, r); err != nil {
				return err
			}
			p := problem(err, i)
			if p.Kind == NotConnected {
				p.Kind = Interrupted // it was there a moment ago, and may have taken it
			}
			return s.reopen(ctx, r, p)
		}
		w.Written = true
	}
	return db.InTx(ctx, s.Pool, func(tx pgx.Tx) error {
		return settle(ctx, tx, r, Done, []string{Sending}, events.SecretSettled{State: events.SecretWritten}, s.Clock.Now())
	})
}

// keep writes down which of the files are there.
func (s *Service) keep(ctx context.Context, r Request) error {
	body, err := json.Marshal(r.Asked)
	if err != nil {
		return err
	}
	return dbq.New(s.Pool).SecretWritten(ctx, dbq.SecretWrittenParams{ID: r.ID, Body: body})
}

// problem is what the user is told of an error of a Space.
func problem(err error, of int) Problem {
	if bad, is := errors.AsType[*space.InvalidError](err); is {
		if errors.Is(err, space.ErrFileExists) {
			return Problem{Kind: FileThere, Of: []int{of}}
		}
		return Problem{Kind: Refused, Of: []int{of}, Reason: bad.Reason}
	}
	switch {
	case errors.Is(err, space.ErrNotFound), errors.Is(err, space.ErrExclusive):
		return Problem{Kind: NoSpace}
	case errors.Is(err, space.ErrUncertain):
		return Problem{Kind: Interrupted}
	}
	return Problem{Kind: NotConnected}
}

// reopen has the user enter it again, and says why. Where nobody is there any more to do
// something with it, it is taken back.
func (s *Service) reopen(ctx context.Context, r Request, p Problem) error {
	return s.reopenAnd(ctx, r, p, func(context.Context, pgx.Tx) error { return nil })
}

// abandon does so with a command that may still wait for its secret, or have it: that is
// stopped, if not now then once its machine can be reached.
func (s *Service) abandon(ctx context.Context, r Request, p Problem) error {
	err := s.reopenAnd(ctx, r, p, func(ctx context.Context, tx pgx.Tx) error {
		return s.as(r).StopLater(ctx, tx, r.Space, r.process())
	})
	if err == nil {
		s.stop(ctx, r)
	}
	return err
}

func (s *Service) reopenAnd(ctx context.Context, r Request, p Problem, also func(context.Context, pgx.Tx) error) error {
	body, err := json.Marshal(p)
	if err != nil {
		return err
	}
	// It may have taken all the time there was.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), within)
	defer cancel()
	err = db.InTx(ctx, s.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		if n, err := q.ReopenSecret(ctx, dbq.ReopenSecretParams{ID: r.ID, Tries: r.tries, Problem: body}); err != nil {
			return err
		} else if n > 0 {
			if gone, err := q.IsSecretDeserted(ctx, r.ID); err != nil {
				return err
			} else if gone {
				if err := settle(ctx, tx, r, Withdrawn, []string{Open}, events.SecretSettled{State: events.SecretWithdrawn}, s.Clock.Now()); err != nil {
					return err
				}
			}
		}
		return also(ctx, tx)
	})
	if err != nil {
		return fmt.Errorf("ask for secret %s again: %w", r.ID, err)
	}
	return nil
}

// stop stops the command of a request at once, if its machine is there. That it is to be was
// written down (StopLater).
func (s *Service) stop(ctx context.Context, r Request) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), within)
	defer cancel()
	if _, err := s.as(r).Stop(ctx, r.Space, r.process()); err != nil && !errors.Is(err, space.ErrMissing) && !errors.Is(err, space.ErrNotConnected) {
		s.Log.Warn("stop a command that was to have a secret", "request", r.ID, "err", err)
	}
}

// start starts the command and gives it the secret, through a pipe: what it is started with
// would be kept on the machine with the command.
func (s *Service) start(ctx context.Context, r Request, value []byte) error {
	as, id := s.as(r), r.process()
	_, err := as.Start(ctx, r.Space, space.Command{ID: id, Command: r.Command, Directory: r.Directory, KeepInput: true})
	if errors.Is(err, space.ErrUncertain) {
		return s.abandon(ctx, r, Problem{Kind: NotConnected}) // it waits for its input, if it runs at all
	}
	if err != nil {
		return s.reopen(ctx, r, problem(err, 0))
	}
	err = as.WriteInput(ctx, r.Space, id, value, true)
	if _, ended := errors.AsType[*space.InvalidError](err); err != nil && !ended { // one that has ended says why by itself
		return s.abandon(ctx, r, Problem{Kind: Interrupted})
	}
	s.mu.Lock()
	s.entered[r.ID] = value
	s.mu.Unlock()
	if _, err := dbq.New(s.Pool).SecretRuns(ctx, dbq.SecretRunsParams{ID: r.ID, Tries: r.tries}); err != nil {
		return fmt.Errorf("write down that the command of secret %s runs: %w", r.ID, err)
	}
	return nil
}

// Run waits until ctx ends for the commands that have their secret, and has the user enter again
// what was on its way when the core was killed.
func (s *Service) Run(ctx context.Context) {
	var all sync.WaitGroup
	defer all.Wait()
	var mu sync.Mutex
	doing := map[uuid.UUID]bool{}
	for ctx.Err() == nil {
		ring := s.Bell.Next()
		rows, err := Waiting(ctx, s.Pool)
		if err != nil && ctx.Err() == nil {
			s.Log.Error("look for commands that have a secret", "err", err)
		}
		for _, r := range rows {
			s.mu.Lock()
			here := s.sending[r.ID]
			s.mu.Unlock()
			mu.Lock()
			busy := doing[r.ID]
			if !busy && !here && r.State != Open {
				doing[r.ID] = true
				all.Go(func() {
					s.insist(ctx, r)
					mu.Lock()
					defer mu.Unlock()
					delete(doing, r.ID)
				})
			}
			mu.Unlock()
		}
		select {
		case <-ctx.Done():
		case <-ring:
		case <-s.Clock.After(lookEvery):
		}
	}
}

// insist brings one to its end.
func (s *Service) insist(ctx context.Context, r Request) {
	for ctx.Err() == nil {
		// What Run has seen may be over by now, and this core be sending it.
		r, here, err := s.now(ctx, r.ID)
		switch {
		case err != nil:
		case here:
			return // Provide rings once it is through
		case r.State == Sending && r.Command == "":
			err = s.reopen(ctx, r, Problem{Kind: Interrupted})
		case r.State == Sending:
			if err = s.cutOff(ctx, r); err == nil {
				continue
			}
		case r.State == Running:
			err = s.follow(ctx, r)
		default:
			return
		}
		if err == nil {
			s.Bell.Ring()
			return
		}
		if !errors.Is(err, space.ErrNotConnected) && ctx.Err() == nil {
			s.Log.Warn("wait for a command that has a secret", "request", r.ID, "err", err)
		}
		_ = clock.Sleep(ctx, s.Clock, pause)
	}
}

// now reads one again, unless it is on its way from this core.
func (s *Service) now(ctx context.Context, id uuid.UUID) (r Request, here bool, err error) {
	// Provide says that it sends one before the row does, and is through only after the row
	// says so: with the lock held, a row that is being sent was left so by another core.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sending[id] {
		return Request{}, true, nil
	}
	r, err = s.Get(ctx, id)
	return r, false, err
}

// cutOff sees to a command that a killed core was giving the secret. It may wait for that for
// ever, or have it and be done: so it is stopped, and then it is found out how it ended, as with
// one that runs. Only after that is the user asked again, or it might run twice.
func (s *Service) cutOff(ctx context.Context, r Request) error {
	err := db.InTx(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := s.as(r).StopLater(ctx, tx, r.Space, r.process()); err != nil {
			return err
		}
		_, err := dbq.New(tx).SecretRuns(ctx, dbq.SecretRunsParams{ID: r.ID, Tries: r.tries})
		return err
	})
	if err == nil {
		s.stop(ctx, r)
	}
	return err
}

// follow waits for the end of a command that has its secret.
func (s *Service) follow(ctx context.Context, r Request) error {
	as := s.as(r)
	p, err := as.Wait(ctx, r.Space, r.process())
	if _, bad := errors.AsType[*space.InvalidError](err); bad {
		p, err = space.Process{State: space.ProcessLost}, nil
	}
	if errors.Is(err, space.ErrNotFound) || errors.Is(err, space.ErrExclusive) {
		return s.reopen(ctx, r, Problem{Kind: NoSpace})
	}
	if err != nil {
		return err
	}
	s.mu.Lock()
	value := s.entered[r.ID]
	s.mu.Unlock()
	out := Problem{Kind: Failed, ExitCode: p.ExitCode, Reason: p.Error}
	if out.Output, out.Cut, err = s.printed(ctx, as, r, value); err != nil {
		return err
	}
	// Once the core was started anew it does not know any more what to look for.
	out.Hidden = value == nil && p.OutputBytes > 0
	s.logCommand(ctx, r, p, out)
	switch {
	case p.State == space.ProcessLost, p.State == space.ProcessStopped:
		err = s.reopen(ctx, r, Problem{Kind: Interrupted})
	case p.State != space.ProcessExited || p.ExitCode != 0:
		err = s.reopen(ctx, r, out)
	default:
		err = db.InTx(ctx, s.Pool, func(tx pgx.Tx) error {
			return settle(ctx, tx, r, Done, []string{Running}, events.SecretSettled{State: events.SecretTaken, Ran: true, Output: out.Output, Cut: out.Cut, Hidden: out.Hidden}, s.Clock.Now())
		})
		if errors.Is(err, ErrOver) { // the user has declined meanwhile
			err = nil
		}
	}
	if err == nil {
		s.mu.Lock()
		delete(s.entered, r.ID)
		s.mu.Unlock()
	}
	return err
}

// printed is the end of what its command printed, without the secret; nothing when that is not
// known.
func (s *Service) printed(ctx context.Context, as space.Agent, r Request, value []byte) (string, bool, error) {
	if value == nil {
		return "", false, nil
	}
	looked := forms(value)
	most := window + len(looked[0])
	b, err := as.Output(ctx, r.Space, r.process(), -int64(most), most)
	if _, bad := errors.AsType[*space.InvalidError](err); bad {
		return "", false, nil // the file is gone
	}
	if err != nil {
		return "", false, err
	}
	out, cut := mask(b, looked, len(b) >= most)
	return out, cut, nil
}

// mask takes the forms of a secret out of what a command printed, and returns the end of that.
// When more was printed before it, it may begin in the middle of the secret, and that much is
// left out.
func mask(b []byte, looked [][]byte, more bool) (string, bool) {
	if more {
		b = b[min(len(b), len(looked[0])):]
	}
	for _, form := range looked {
		b = bytes.ReplaceAll(b, form, []byte(masked))
	}
	all := []rune(strings.TrimSpace(space.Clean(string(b))))
	return string(all[max(0, len(all)-lastOutput):]), more || len(all) > lastOutput
}

var quoted = strings.NewReplacer("\\", "\\\\", `"`, `\"`, "\n", "\\n", "\r", "\\r", "\t", "\\t")

// forms are all ways in which a secret is looked for, the longest first: itself and its lines,
// each as it is, and as programs write it into JSON, an address or a header.
func forms(value []byte) [][]byte {
	parts := [][]byte{value}
	for _, l := range bytes.FieldsFunc(value, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if l = bytes.TrimSpace(l); len(l) >= minPart && len(l) < len(value) {
			parts = append(parts, l)
		}
	}
	var out [][]byte
	for _, p := range parts {
		out = append(out, p, []byte(url.QueryEscape(string(p))), []byte(url.PathEscape(string(p))), []byte(quoted.Replace(string(p))))
		// What stands before it, such as a user's name, moves it in Base64, where three bytes
		// are four characters. So it is looked for in all three places, without its edges.
		for _, in := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
			for skip := range 3 {
				if rest := p[min(skip, len(p)):]; len(rest) >= 2*minPart {
					out = append(out, []byte(in.EncodeToString(rest[:len(rest)/3*3])))
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b []byte) int { return len(b) - len(a) })
	return out
}

// logFile and logCommand write down what was done for an agent, which the user finds with all
// else that it did in the Space. Coding agents are in no such log.
func (s *Service) logFile(ctx context.Context, r Request, w Wanted, fresh bool, err error) {
	kind, end := spacetools.KindChange, dbq.EndActionParams{State: spacetools.StateDone}
	if fresh {
		kind = spacetools.KindCreate
	}
	if bad, is := errors.AsType[*space.InvalidError](err); is {
		end.State, end.Reason = string(space.ProcessFailed), bad.Reason
	} else if err != nil {
		end.State = spacetools.StateUnknown
	}
	s.log(ctx, r, kind, w.Path, s.Clock.Now(), end)
}

func (s *Service) logCommand(ctx context.Context, r Request, p space.Process, out Problem) {
	began := p.StartedAt
	if began.IsZero() {
		began = s.Clock.Now()
	}
	state := string(p.State)
	if p.State == space.ProcessLost {
		state = spacetools.StateUnknown
	}
	s.log(ctx, r, spacetools.KindCommand, r.Command, began, dbq.EndActionParams{
		State: state, ExitCode: int32(p.ExitCode), Reason: p.Error, Output: out.Output, OutputCut: out.Cut || out.Hidden, //nolint:gosec // it came in 32 bits
	})
}

func (s *Service) log(ctx context.Context, r Request, kind, what string, began time.Time, end dbq.EndActionParams) {
	if r.ByCoding {
		return
	}
	err := db.InTx(ctx, s.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		id, err := q.LogAction(ctx, dbq.LogActionParams{
			SpaceID: r.Space, AgentID: r.Asker, MemberID: r.Member, CallID: r.process(), Kind: kind, What: what, Directory: r.Directory, Input: kind == spacetools.KindCommand, Now: began,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // the Space is deleted, and its log with it
		}
		if err != nil {
			return err
		}
		if end.ID = id; end.State != spacetools.StateUnknown {
			now := s.Clock.Now()
			end.EndedAt = &now
		}
		_, err = q.EndAction(ctx, end)
		return err
	})
	if err != nil {
		s.Log.Warn("write down what was done with a secret", "request", r.ID, "err", err)
		return
	}
	s.Spaces.Notify()
}
