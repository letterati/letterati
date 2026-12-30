package codingagent

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/space"
)

// The user signs in with the vendors' own programs, on the machine where these run. What
// they type and what those are given for it stays between them: the core shows a terminal
// or a code, and learns only whether somebody is signed in by asking the program again.

const (
	// codeWithin is how long a code may wait for the user; the vendors' run out before.
	codeWithin = 20 * time.Minute
	// taskWithin is how long after a terminal was opened to install a program or to sign
	// in the program is looked at each time that somebody wants to know, and not as it was
	// found before.
	taskWithin = time.Hour
	// maxLink is how long the address of a page to sign in on may be, and maxCode a code.
	maxLink = 2000
	maxCode = 100
)

// Program is how a program stands in a Space, and how one signs in with it there.
type Program struct {
	Standing
	// ByCode says that it is with a code, and not in a terminal.
	ByCode bool
	// Code is the one that waits, or that led to nothing; nil for none.
	Code *driver.Code
}

// codes are the sign-ins with a code. They are only known to this core: with another one
// a code still counts, and the program is found signed in.
type codes struct {
	mu   sync.Mutex
	last map[program]*code
}

type code struct {
	driver.Code
	process string
	// told is closed once there is something to show.
	told chan struct{}
}

// Programs finds out for the user how the programs stand in a Space, whoever has it. It
// starts no machine.
func (h *Host) Programs(ctx context.Context, in uuid.UUID, again bool) ([]Program, error) {
	found, err := h.lookAround(ctx, h.Spaces.ForPrograms(in).Quietly(), in, again)
	if err != nil {
		return nil, err
	}
	out := make([]Program, len(found))
	h.codes.mu.Lock()
	defer h.codes.mu.Unlock()
	for i, s := range found {
		out[i].Standing = s
		_, out[i].ByCode = h.Drivers[s.Vendor].(driver.Coder)
		if c := h.codes.last[program{in, s.Vendor}]; c != nil {
			now := c.Code
			out[i].Code = &now
		}
	}
	return out, nil
}

// Doing is something the user does with a program in a terminal of the Space it is in.
type Doing string

const (
	Installing Doing = "install"
	SigningIn  Doing = "sign_in"
)

// Terminal is the terminal of a Space in which the user does that with a program.
func (h *Host) Terminal(in uuid.UUID, what Doing, vendor string) (space.Terminals, error) {
	s, ok := setup[vendor]
	if !ok {
		return space.Terminals{}, ErrInvalid
	}
	command := ""
	switch what {
	case Installing:
		// Codex's would ask whether to start it, too: here one has it installed, and signs
		// in with a code.
		command = "export CODEX_NON_INTERACTIVE=1; " + s.install
	case SigningIn:
		// The user's browser is elsewhere: the program is to say the address, and not to
		// open a page where nobody sees it.
		command = "exec env BROWSER=true " + s.signIn
	default:
		return space.Terminals{}, ErrInvalid
	}
	return h.Spaces.TaskTerminal(in, string(what)+" "+vendor, command), nil
}

// BeginSignIn has a program ask for a code to sign in with, and returns it. While one
// waits already, it is that. ErrInvalid means that the program has none.
func (h *Host) BeginSignIn(ctx context.Context, in uuid.UUID, vendor string) (driver.Code, error) {
	d, is := h.Drivers[vendor].(driver.Coder)
	if !is {
		return driver.Code{}, ErrInvalid
	}
	as, p := h.Spaces.ForPrograms(in), program{in, vendor}
	if err := as.Ready(ctx, in); err != nil {
		return driver.Code{}, err
	}
	h.codes.mu.Lock()
	c := h.codes.last[p]
	if c == nil || c.Over {
		c = &code{process: uuid.NewString(), told: make(chan struct{})}
		if h.codes.last == nil {
			h.codes.last = map[program]*code{}
		}
		h.codes.last[p] = c
		// A page that is closed does not end it: the user may be at the vendor's.
		go h.signIn(context.WithoutCancel(ctx), as, d, p, c)
	}
	h.codes.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, callWithin)
	defer cancel()
	select {
	case <-c.told:
	case <-ctx.Done():
		return driver.Code{}, ctx.Err()
	}
	h.codes.mu.Lock()
	defer h.codes.mu.Unlock()
	return c.Code, nil
}

// signIn runs the program until its code counts no more.
func (h *Host) signIn(ctx context.Context, as space.Agent, d driver.Coder, p program, c *code) {
	ctx, cancel := context.WithTimeout(ctx, codeWithin+callWithin)
	defer cancel()
	over := errors.New("the code counts no more")
	var printed []byte
	var now driver.Code
	command, input := d.SignIn()
	_, err := as.Start(ctx, p.space, space.Command{ID: c.process, Command: command, InitialInput: []byte(input), KeepInput: true, Timeout: codeWithin})
	if err == nil {
		_, err = as.Follow(ctx, p.space, c.process, 0, func(data []byte) error {
			if printed = append(printed, data...); len(printed) > maxLooked {
				return over
			}
			if now = shown(d.SignedIn(string(printed))); now.Over {
				return over
			}
			if now.Code != "" {
				h.told(p, c, now)
			}
			return nil
		})
	}
	if !now.Over {
		// It ended without a word, or nobody could listen to it to the end.
		now.Over, now.Failed = true, cmp.Or(now.Failed, driver.ReasonOther)
	}
	if err != nil && !errors.Is(err, over) {
		h.Log.Warn("sign in with a code", "space", p.space, "vendor", p.vendor, "err", err)
	}
	h.told(p, c, now)
	if err := h.Spaces.Abandon(ctx, p.space, c.process); err != nil {
		h.Log.Warn("end the program that signed in", "space", p.space, "vendor", p.vendor, "err", err)
	}
}

// told keeps what became of a code. Once somebody is signed in, nothing of it is left,
// and what was known of the program is not so any more.
func (h *Host) told(p program, c *code, now driver.Code) {
	h.codes.mu.Lock()
	if c.Code == now {
		h.codes.mu.Unlock()
		return
	}
	c.Code = now
	select {
	case <-c.told:
	default:
		close(c.told)
	}
	if now.Over && now.Failed == "" && h.codes.last[p] == c {
		delete(h.codes.last, p)
	}
	h.codes.mu.Unlock()
	if now.Over {
		h.looks.forget(p.space)
		h.doubt(p)
	}
	h.Spaces.Notify()
}

// shown keeps what a machine says of a code within what can be: the user is sent where it
// says.
func shown(c driver.Code) driver.Code {
	if !c.Over && (c.URL != "" || c.Code != "") && (!strings.HasPrefix(c.URL, "https://") || len(c.URL) > maxLink || c.Code == "" || len(c.Code) > maxCode) {
		return driver.Code{Over: true, Failed: driver.ReasonOther}
	}
	c.URL, c.Code = space.Clean(c.URL), space.Clean(c.Code)
	return c
}

// CancelSignIn gives up a code, or forgets one that led to nothing.
func (h *Host) CancelSignIn(ctx context.Context, in uuid.UUID, vendor string) error {
	p := program{in, vendor}
	h.codes.mu.Lock()
	c := h.codes.last[p]
	delete(h.codes.last, p)
	h.codes.mu.Unlock()
	if c == nil {
		return nil
	}
	h.Spaces.Notify()
	return h.Spaces.Abandon(ctx, in, c.process)
}

// tasks are the terminals for programs that were opened and not ended. lately says that
// somebody may just have got somewhere in one, so that what was found before does not
// count.
func (h *Host) tasks(ctx context.Context, in uuid.UUID) (all []space.Task, lately bool, err error) {
	all, err = h.Spaces.Tasks(ctx, in)
	since := h.Clock.Now().Add(-taskWithin)
	return all, slices.ContainsFunc(all, func(t space.Task) bool { return t.OpenedAt.After(since) }), err
}

// finish ends the terminals in which the user is done. One that still runs is left alone,
// whatever its program says: a login that does not hold any more may count for it as one,
// and the user is there because of that.
func (h *Host) finish(ctx context.Context, in uuid.UUID, tasks []space.Task, found []Standing) {
	for _, one := range tasks {
		what, vendor, _ := strings.Cut(one.Task, " ")
		if !slices.ContainsFunc(found, func(f Standing) bool {
			return f.Vendor == vendor && (f.SignedIn || f.Installed && Doing(what) == Installing)
		}) {
			continue
		}
		t := h.Spaces.TaskTerminal(in, one.Task, "")
		all, err := t.List(ctx)
		for _, one := range all {
			if one.State != space.TerminalRunning && one.State != space.TerminalAway {
				err = errors.Join(err, t.End(ctx, one.ID))
			}
		}
		if err != nil && !errors.Is(err, space.ErrNotFound) {
			h.Log.Warn("end a terminal where all is done", "space", in, "task", one.Task, "err", err)
		}
	}
}
