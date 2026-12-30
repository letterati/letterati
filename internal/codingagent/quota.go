package codingagent

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
)

const (
	// maxWindows is how many windows of a quota there may be, and maxPlan how many
	// characters the name of a plan or of a group of models may have.
	maxWindows = 16
	maxPlan    = 60
	// farthest is how long a window may be, and how far ahead it may begin anew.
	farthest = 366 * 24 * time.Hour
	// pressed is how long the vendor is not asked again though the user wants that.
	pressed = time.Minute
)

// Account is what a program in a Space is paid by and how much of that is used, as it
// was at a time.
type Account struct {
	Vendor string
	At     time.Time
	driver.Account
}

// Accounts are those in one of the Spaces of an agent.
type Accounts struct {
	Space space.Granted
	// Found has one for each of Vendors while the Space is connected. Otherwise it has
	// those of which something is known from before.
	Found []Account
}

// accounts remembers what was found, so that the vendors are not asked each time that
// an agent or a page wants to know. As for looks, it is the same for whoever may look.
type accounts struct {
	mu    sync.Mutex
	found map[program]*known
}

type program struct {
	space  uuid.UUID
	vendor string
}

type known struct {
	// asking has something in it while the program is asked. Who wants to know the same
	// waits for that.
	asking chan struct{}
	last   Account
	// counted is the last that had a quota.
	counted Account
}

// Accounts finds out for an agent how the programs stand in each of its Spaces, and how
// much of their quotas is used. It asks no model and starts no machine that is stopped.
// All are asked at once, so that one that is slow does not keep back the others.
func (h *Host) Accounts(ctx context.Context, agent uuid.UUID) ([]Accounts, error) {
	mine, err := h.Spaces.As(agent).Spaces(ctx)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, looksWithin)
	defer cancel()
	out := make([]Accounts, len(mine))
	var all sync.WaitGroup
	for i, s := range mine {
		as := h.Spaces.ForUser()
		if s.Mode == space.Exclusive {
			as = h.Spaces.ForOwn(agent)
		}
		found := make([]Account, len(Vendors))
		for j, vendor := range Vendors {
			all.Go(func() {
				found[j], _ = h.account(ctx, as.Quietly(), program{s.ID, vendor}, s.State == space.StateConnected, false)
			})
		}
		out[i] = Accounts{s, found}
	}
	all.Wait()
	for i := range out {
		out[i].Found = slices.DeleteFunc(out[i].Found, func(a Account) bool { return a.At.IsZero() })
	}
	return out, nil
}

// AccountIn finds out for the user what the coding agent in a room is paid by and how
// much of its quota is used, whoever has the Space where it works. It asks no model and
// starts no machine that is stopped. again asks the vendor also when what is known is of
// late, but no more than once in a while. Where the quota cannot be found out now, it is
// that of before, of the time that At says, and why says what is wrong. ErrNone means that
// the room has no coding agent with a Space, and space.ErrNotConnected that nothing is
// known of one that is not connected.
func (h *Host) AccountIn(ctx context.Context, room uuid.UUID, again bool) (a Account, why driver.Reason, err error) {
	ctx, cancel := context.WithTimeout(ctx, looksWithin)
	defer cancel()
	row, err := h.inRoom(ctx, room)
	if err != nil {
		return a, "", err
	}
	return h.accountOf(ctx, h.Spaces.ForCoding(row.ID).Quietly(), program{*row.SpaceID, row.Vendor}, again)
}

// AccountAt is as AccountIn for a program in a Space, apart from any room.
func (h *Host) AccountAt(ctx context.Context, in uuid.UUID, vendor string, again bool) (a Account, why driver.Reason, err error) {
	if h.Drivers[vendor] == nil {
		return a, "", ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, looksWithin)
	defer cancel()
	return h.accountOf(ctx, h.Spaces.ForPrograms(in).Quietly(), program{in, vendor}, again)
}

func (h *Host) accountOf(ctx context.Context, as space.Agent, p program, again bool) (a Account, why driver.Reason, err error) {
	// It also says whether anything may be done there still.
	_, away := as.Stat(ctx, p.space, "~")
	if away != nil && !errors.Is(away, space.ErrNotConnected) {
		return a, "", away
	}
	a, counted := h.account(ctx, as, p, away == nil, again)
	if a.At.IsZero() {
		return a, "", away
	}
	why = cmp.Or(a.Failure, a.Unknown)
	if why != "" && len(counted.Windows) > 0 {
		a = counted
	}
	return a, why, nil
}

// doubt forgets what was found of a program: its vendor has just said something else.
func (h *Host) doubt(p program) {
	h.accounts.mu.Lock()
	delete(h.accounts.found, p)
	h.accounts.mu.Unlock()
}

// account asks one program, unless the Space is not connected or what is known is of
// late. That is told again only of one that is signed in, and only when the vendor
// answered, if with a refusal to be asked so often: whatever else is missing, the user
// may have put right by now. again asks sooner, unless there was such a refusal. counted
// is the last answer that had a quota.
func (h *Host) account(ctx context.Context, as space.Agent, p program, connected, again bool) (a, counted Account) {
	h.accounts.mu.Lock()
	k := h.accounts.found[p]
	if k == nil {
		if h.accounts.found == nil {
			h.accounts.found = map[program]*known{}
		}
		k = &known{asking: make(chan struct{}, 1)}
		h.accounts.found[p] = k
	}
	h.accounts.mu.Unlock()
	select {
	case k.asking <- struct{}{}:
		defer func() { <-k.asking }()
	case <-ctx.Done():
		return Account{Vendor: p.vendor, At: h.Clock.Now(), Account: driver.Account{Failure: driver.ReasonLate}}, Account{}
	}

	now, late := h.Clock.Now(), remembered
	if again && k.last.Unknown != driver.ReasonTooOften {
		late = pressed
	}
	if !connected || k.last.SignedIn && now.Before(k.last.At.Add(late)) {
		return k.last, k.counted
	}
	out := Account{Vendor: p.vendor, At: now, Account: driver.Account{Failure: driver.ReasonOther}}
	if d := h.Drivers[p.vendor]; d != nil {
		out.Account = bounded(now, d.Quota(func(command, input string) (string, int, error) { return run(ctx, as, p.space, command, input) }))
	}
	switch {
	case out.Failure != "":
	case out.Unknown == "" || out.Unknown == driver.ReasonNoWay || out.Unknown == driver.ReasonTooOften:
		// Whoever is signed in now, or pays by use, has nothing of the quota of before.
		if k.last = out; len(out.Windows) > 0 || out.Unknown == "" {
			k.counted = out
		}
	}
	return out, k.counted
}

// bounded keeps what a machine says of an account within what can be: it may say
// anything.
func bounded(now time.Time, a driver.Account) driver.Account {
	a.Plan = rooms.Plain(a.Plan, maxPlan)
	a.Windows = a.Windows[:min(len(a.Windows), maxWindows)]
	for i := range a.Windows {
		w := &a.Windows[i]
		w.Group, w.Used = rooms.Plain(w.Group, maxPlan), min(max(w.Used, 0), 100)
		if w.Minutes < 0 || w.Minutes > int(farthest/time.Minute) {
			w.Minutes = 0
		}
		if !w.Resets.After(now) || w.Resets.After(now.Add(farthest)) {
			w.Resets = time.Time{}
		}
	}
	return a
}
