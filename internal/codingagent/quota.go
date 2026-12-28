package codingagent

import (
	"context"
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
// an agent wants to know. As for looks, what is in an agent's own Space is kept apart,
// and the pages have nothing of any of it.
type accounts struct {
	mu    sync.Mutex
	found map[program]*known
}

type program struct {
	looker
	vendor string
}

type known struct {
	// asking has something in it while the program is asked. Who wants to know the same
	// waits for that.
	asking chan struct{}
	last   Account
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
		as, by := h.Spaces.ForUser(), looker{space: s.ID}
		if s.Mode == space.Exclusive {
			as, by.agent = h.Spaces.ForOwn(agent), agent
		}
		found := make([]Account, len(Vendors))
		for j, vendor := range Vendors {
			all.Go(func() {
				found[j] = h.account(ctx, as.Quietly(), program{by, vendor}, s.State == space.StateConnected)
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

// account asks one program, unless the Space is not connected or what is known is of
// late. That is told again only of one that is signed in, and only when the vendor
// answered, if with a refusal to be asked so often: whatever else is missing, the user
// may have put right by now.
func (h *Host) account(ctx context.Context, as space.Agent, p program, connected bool) Account {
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
		return Account{Vendor: p.vendor, At: h.Clock.Now(), Account: driver.Account{Failure: driver.ReasonLate}}
	}

	now := h.Clock.Now()
	if !connected || k.last.SignedIn && now.Before(k.last.At.Add(remembered)) {
		return k.last
	}
	out := Account{Vendor: p.vendor, At: now, Account: driver.Account{Failure: driver.ReasonOther}}
	if d := h.Drivers[p.vendor]; d != nil {
		out.Account = bounded(now, d.Quota(func(command, input string) (string, int, error) { return run(ctx, as, p.space, command, input) }))
	}
	switch {
	case out.Failure != "":
	case out.Unknown == "" || out.Unknown == driver.ReasonNoWay || out.Unknown == driver.ReasonTooOften:
		k.last = out
	}
	return out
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
