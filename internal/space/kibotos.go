package space

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	kibotos "github.com/felinics/kibotos-sdk/sdks/go"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
)

// The third kind of Space is a machine of Kibotos Cloud, there called a Workspace
// (workspace.go). The core asks for them itself, with an API key of the user's
// organisation: the account, of which there is one. The key stays in the core. No
// machine, no agent and no log gets it.

// What the user is told of the account and what hangs on it.
var (
	// ErrNoAccount means that no API key was entered.
	ErrNoAccount = errors.New("there is no account with Kibotos Cloud")
	// ErrAccountKey means that the key is none, or was revoked or has expired:
	// Kibotos does not say which.
	ErrAccountKey = errors.New("Kibotos Cloud does not accept the API key") //nolint:staticcheck // a name
	// ErrAccountRead and ErrAccountWrite mean that the key lacks a permission,
	// workspaces:read or workspaces:write.
	ErrAccountRead  = errors.New("the API key may not read Workspaces")
	ErrAccountWrite = errors.New("the API key may not change Workspaces")
	// ErrAccountAway means that nobody knows, since Kibotos Cloud did not answer.
	ErrAccountAway = errors.New("Kibotos Cloud does not answer") //nolint:staticcheck // a name
	// ErrAccountInUse means that machines are left which nobody could reach
	// without the account, and that the user has not given up.
	ErrAccountInUse = errors.New("there are machines left in this account")
)

const (
	accountSeal = "kibotos"
	maxAPIKey   = 500
	// askWithin is how long there is to find out about a key.
	askWithin = 30 * time.Second
	// nowhere is a Workspace that is not: what may not be done at all is refused
	// before anybody looks for it, and otherwise nothing comes of it.
	nowhere = "wks_00000000000000000000000000"
	// maxZones is more than there are.
	maxZones = 100
)

// Account is the account with Kibotos Cloud as the user sees it.
type Account struct {
	// Since is when the key was entered; zero without an account.
	Since time.Time
	// Spaces is how many machines Spaces have there, and Leaving how many of
	// deleted Spaces are still to be deleted.
	Spaces, Leaving int
}

// Zone is a place where machines can be made.
type Zone struct {
	ID, Name, Description string
	// Default is where one is made that names none.
	Default bool
	// Closed says that no new ones are made there.
	Closed bool
}

// cloud is a way to Kibotos Cloud with the key of an account.
type cloud struct {
	*kibotos.Client
	account uuid.UUID
	sealed  []byte
}

func (m *Manager) newCloud(key string) (*kibotos.Client, error) {
	return kibotos.NewClient(key, kibotos.WithBaseURL(m.o.Kibotos), kibotos.WithUserAgent("letterati"))
}

// cloud returns the way there with the key that is stored now.
func (m *Manager) cloud(ctx context.Context) (*cloud, error) {
	row, err := dbq.New(m.o.Pool).GetKibotosAccount(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoAccount
	}
	if err != nil {
		return nil, fmt.Errorf("read the account with Kibotos Cloud: %w", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if c := m.clouds; c != nil && c.account == row.ID && bytes.Equal(c.sealed, row.ApiKey) {
		return c, nil
	}
	key, err := m.o.Vault.Open(accountSeal, row.ApiKey)
	if err != nil {
		return nil, fmt.Errorf("%w: it was sealed with another key file", ErrAccountKey)
	}
	client, err := m.newCloud(string(key))
	if err != nil {
		return nil, err
	}
	m.clouds = &cloud{Client: client, account: row.ID, sealed: row.ApiKey}
	return m.clouds, nil
}

// accountError says of an error of Kibotos' what is the matter with a key.
func accountError(err error, lacks error) error {
	switch {
	case err == nil:
		return nil
	case kibotos.IsUnauthenticated(err):
		return ErrAccountKey
	case kibotos.HasCode(err, "permission_denied"):
		return lacks
	}
	return fmt.Errorf("%w: %w", ErrAccountAway, err)
}

// SetAccount takes an API key, in place of the one before, once it is found to do
// what is needed. That is found out without changing anything there.
func (m *Manager) SetAccount(ctx context.Context, key string) error {
	key = strings.TrimSpace(key)
	if key == "" || len(key) > maxAPIKey || strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return ErrAccountKey
	}
	c, err := m.newCloud(key)
	if err != nil {
		return err
	}
	asking, asked := context.WithTimeout(ctx, askWithin)
	defer asked()
	if _, err := c.Zones.List(asking, kibotos.ListZonesRequest{Limit: 1}); err != nil {
		return accountError(err, ErrAccountRead)
	}
	if _, err := c.Workspaces.List(asking, kibotos.ListWorkspacesRequest{Limit: 1}); err != nil {
		return accountError(err, ErrAccountRead)
	}
	// Of what may be written, this alone does nothing whatever comes of it.
	err = c.Workspaces.Ref(nowhere).SetTimeout(asking, kibotos.Timeout{Seconds: int(longestRun / time.Second)})
	if kibotos.IsUnauthenticated(err) || kibotos.HasCode(err, "permission_denied") || kibotos.IsRetryable(err) {
		return accountError(err, ErrAccountWrite)
	}
	id, err := m.sameAccount(asking, c)
	if err != nil {
		return err
	}
	err = db.InTx(ctx, m.o.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		return q.PutKibotosAccount(ctx, dbq.PutKibotosAccountParams{ID: id, ApiKey: m.o.Vault.Seal(accountSeal, []byte(key)), Now: m.o.Clock.Now()})
	})
	if err != nil {
		return fmt.Errorf("keep the account with Kibotos Cloud: %w", err)
	}
	m.o.Log.Info("kibotos cloud account entered")
	return m.lookAtWorkspaces(ctx)
}

// sameAccount returns the id of the account that a key is of, when it finds a
// machine of one there was, and a new one otherwise. Kibotos does not say whose a key
// is, so that a machine is all there is to tell it by.
func (m *Manager) sameAccount(ctx context.Context, c *kibotos.Client) (uuid.UUID, error) {
	q := dbq.New(m.o.Pool)
	known := map[string]uuid.UUID{}
	left, err := q.ListWorkspaceCleanups(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	for _, l := range left {
		known[l.WorkspaceID] = l.AccountID
	}
	rows, err := q.ListSpaces(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	for _, row := range rows {
		if c, err := decode(row); err != nil {
			return uuid.Nil, err
		} else if c.Kibotos != nil {
			known[c.Kibotos.ID] = c.Kibotos.Account
		}
	}
	delete(known, "") // of these nobody knows a machine
	for id, account := range known {
		if _, err := c.Workspaces.Get(ctx, id); err == nil {
			return account, nil
		} else if !kibotos.IsNotFound(err) {
			return uuid.Nil, accountError(err, ErrAccountRead)
		}
	}
	return uuid.New(), nil
}

// RemoveAccount forgets the key, unless Spaces have machines there. Machines that are
// still to be deleted stay behind: nobody may ever get to them again, when the key is
// lost, and yet they may cost something. The user has to say that so many are given
// up, and when there are more by now, nothing happens.
func (m *Manager) RemoveAccount(ctx context.Context, givenUp int) error {
	err := db.InTx(ctx, m.o.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// Nobody adds a Space of this kind meanwhile.
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		if n, err := q.CountKibotosMachines(ctx); err != nil {
			return err
		} else if n.Spaces > 0 || n.Leaving > int64(givenUp) {
			return ErrAccountInUse
		}
		if err := q.ForgetWorkspaceCleanups(ctx); err != nil {
			return err
		}
		if err := q.SetFirstMachine(ctx, kindContainer); err != nil {
			return err
		}
		return q.DeleteKibotosAccount(ctx)
	})
	if err != nil {
		return fmt.Errorf("remove the account with Kibotos Cloud: %w", err)
	}
	m.o.Log.Info("kibotos cloud account removed", "given_up", givenUp)
	m.Notify()
	return nil
}

// Account says which account there is. It asks nobody.
func (m *Manager) Account(ctx context.Context) (Account, error) {
	q := dbq.New(m.o.Pool)
	row, err := q.GetKibotosAccount(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, nil
	}
	if err != nil {
		return Account{}, fmt.Errorf("read the account with Kibotos Cloud: %w", err)
	}
	n, err := q.CountKibotosMachines(ctx)
	if err != nil {
		return Account{}, fmt.Errorf("count the machines in Kibotos Cloud: %w", err)
	}
	return Account{Since: row.CreatedAt, Spaces: int(n.Spaces), Leaving: int(n.Leaving)}, nil
}

// Zones lists where the account can have machines.
func (m *Manager) Zones(ctx context.Context) ([]Zone, error) {
	c, err := m.cloud(ctx)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, askWithin)
	defer cancel()
	page, err := c.Zones.List(ctx, kibotos.ListZonesRequest{Limit: maxZones})
	if err != nil {
		return nil, accountError(err, ErrAccountRead)
	}
	out := make([]Zone, len(page.Data))
	for i, z := range page.Data {
		out[i] = Zone{ID: say(z.ID, maxWord), Name: say(z.DisplayName, maxWord), Default: z.Default, Closed: z.Status != kibotos.ZoneStatusAvailable}
		if z.Description != nil {
			out[i].Description = say(*z.Description, maxWord)
		}
	}
	return out, nil
}

// FirstInCloud says whether the machine that comes with an agent's first letter is
// one of Kibotos Cloud, and not a container.
func (m *Manager) FirstInCloud(ctx context.Context) (bool, error) {
	first, err := dbq.New(m.o.Pool).GetFirstMachine(ctx)
	if err != nil {
		return false, fmt.Errorf("read what a new agent's machine is: %w", err)
	}
	return first == kindKibotos, nil
}

// SetFirstInCloud decides that for the letters from now on.
func (m *Manager) SetFirstInCloud(ctx context.Context, cloud bool) error {
	first := kindContainer
	if cloud {
		first = kindKibotos
	}
	err := db.InTx(ctx, m.o.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		if _, err := q.GetKibotosAccount(ctx); cloud && errors.Is(err, pgx.ErrNoRows) {
			return ErrNoAccount
		} else if cloud && err != nil {
			return err
		}
		return q.SetFirstMachine(ctx, first)
	})
	if err != nil {
		return fmt.Errorf("choose what a new agent's machine is: %w", err)
	}
	m.Notify()
	return nil
}

// cloudProblem says of an error of Kibotos' what kind of problem it is.
func cloudProblem(err error) error {
	kind := ProblemFailed
	switch {
	case err == nil:
		return nil
	case errors.Is(err, kibotos.ErrWorkspaceRestarted):
		kind = ProblemLost
	case errors.Is(err, ErrAccountKey), errors.Is(err, ErrNoAccount), kibotos.IsUnauthenticated(err):
		kind = ProblemAPIKey
	case kibotos.HasCode(err, "quota_exceeded", "organization_suspended"), kibotos.HasCode(err, "resource_exhausted") && !kibotos.IsRetryable(err):
		kind = ProblemLimit
	case kibotos.HasCode(err, "resource_exhausted", "capacity_unavailable", "zone_draining", "zone_unavailable"):
		kind = ProblemCapacity
	case kibotos.IsPermissionDenied(err):
		kind = ProblemPermission
	case kibotos.IsRateLimited(err), kibotos.IsConnectionError(err), kibotos.IsWaitTimeout(err), kibotos.IsRetryable(err):
		kind = ProblemCloud
	}
	if _, ok := errors.AsType[*kibotos.APIError](err); !ok && kind == ProblemFailed {
		return err // not Kibotos', or it says itself what it is
	}
	return problem(kind, err)
}
