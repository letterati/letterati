package im

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
)

// LinkTTL is how long a link to pair with holds.
const LinkTTL = 10 * time.Minute

// maxName is how much of a name on a platform is kept, and maxDetail how much of
// what one says.
const (
	maxName   = 100
	maxDetail = 300
)

// Platform is one there is an adapter for, or was.
type Platform struct {
	ID, Name string
	// Account is the agent's there; nil when it has none.
	Account *Account
}

// Account is an agent's on a platform.
type Account struct {
	// ID is what the platform knows the account by.
	ID           string
	Name, Handle string
	// Peer is the user there; nil until they are paired.
	Peer     *Person
	PairedAt time.Time
	// Problem is what is in the way of receiving; empty when nothing is.
	Problem, Detail string
	// Misnamed says that the platform did not take the agent's name for it, and
	// NameDetail what it said.
	Misnamed   bool
	NameDetail string
	// AvatarBehind says that the platform did not take the agent's avatar for it, and
	// AvatarDetail what it said. AvatarGiven is the file of the one that it was given
	// last; uuid.Nil when there was none.
	AvatarBehind bool
	AvatarDetail string
	AvatarGiven  uuid.UUID
}

// called is what a person or an account is called, as an agent or the user reads
// it.
func called(name, handle string) string {
	switch name, handle = rooms.Plain(name, maxName), rooms.Plain(handle, maxName); {
	case handle == "":
		return name
	case name == "":
		return "@" + handle
	}
	return fmt.Sprintf("%s (@%s)", name, handle)
}

// Bot and User are what the account and the user are called there.
func (a Account) Bot() string { return called(a.Name, a.Handle) }

// User is what the user is called there; empty when nobody is paired, or when the
// platform does not tell.
func (a Account) User() string {
	if a.Peer == nil {
		return ""
	}
	return called(a.Peer.Name, a.Peer.Handle)
}

func account(r dbq.ImAccount) *Account {
	a := &Account{ID: r.Account, Name: r.Name, Handle: r.Handle, Problem: r.Problem, Detail: r.ProblemDetail}
	if r.NameProblem != nil {
		a.Misnamed, a.NameDetail = true, *r.NameProblem
	}
	if r.AvatarProblem != nil {
		a.AvatarBehind, a.AvatarDetail = true, *r.AvatarProblem
	}
	if r.AvatarFileID != nil {
		a.AvatarGiven = *r.AvatarFileID
	}
	if r.PeerID != nil {
		a.Peer = &Person{ID: *r.PeerID, Name: r.PeerName, Handle: r.PeerHandle}
		a.PairedAt = *r.PairedAt
	}
	return a
}

// name is what a platform is called; its value in the database when there is no
// adapter for it any more.
func (s *Service) name(platform string, credential []byte) string {
	if a := s.Adapters[platform]; a != nil {
		return a.Name(credential)
	}
	return platform
}

// PlatformName is what one is called by its value in the database, for no account of it.
func (s *Service) PlatformName(platform string) string { return s.name(platform, nil) }

// via is where an account is, by the name that the platform has there.
func (s *Service) via(r dbq.ImAccount) events.Via {
	// Without the key it is called what it is in general.
	credential, _ := s.Vault.Open(sealedAs(r.Platform, r.Account), r.Credential)
	return events.Via{Platform: r.Platform, Name: s.name(r.Platform, credential)}
}

// Of is every platform there is, and what an agent has there.
func (s *Service) Of(ctx context.Context, agent uuid.UUID) ([]Platform, error) {
	rows, err := s.accounts(ctx, dbq.New(s.Pool), agent)
	if err != nil {
		return nil, err
	}
	var out []Platform
	for _, id := range slices.Sorted(maps.Keys(s.Adapters)) {
		p := Platform{ID: id, Name: s.name(id, nil)}
		for _, r := range rows {
			if r.Platform == id {
				p.Name, p.Account = s.via(r).Name, account(r)
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// Standing are the platforms an agent has an account on, for it to read.
func (s *Service) Standing(ctx context.Context, tx pgx.Tx, agent uuid.UUID) ([]Platform, error) {
	rows, err := s.accounts(ctx, dbq.New(tx), agent)
	out := make([]Platform, len(rows))
	for i, r := range rows {
		out[i] = Platform{ID: r.Platform, Name: s.via(r).Name, Account: account(r)}
	}
	return out, err
}

// Chosen is the platform on which the user wants an agent to write of its own
// accord; empty for the one they spoke on last. While nobody is paired with the
// agent there it does not count.
func (s *Service) Chosen(ctx context.Context, agent uuid.UUID) (string, error) {
	platform, err := dbq.New(s.Pool).IMPlatformOf(ctx, agent)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("where agent %s is to write: %w", agent, err)
	}
	return platform, nil
}

// Choose sets that. The platform has to be one where the user is paired.
func (s *Service) Choose(ctx context.Context, agent uuid.UUID, platform string) error {
	return s.write(ctx, func(_ pgx.Tx, q *dbq.Queries) error {
		n, err := q.ChooseIMPlatform(ctx, dbq.ChooseIMPlatformParams{AgentID: agent, Platform: platform})
		if err == nil && n == 0 {
			return ErrNone
		}
		return err
	})
}

// Called is what an agent is called, and the language it is spoken to in, for an
// adapter that makes an account for it. ErrNone when it cannot have one: one
// whose first letter nobody has read may still be taken back.
func (s *Service) Called(ctx context.Context, agent uuid.UUID) (name, language string, err error) {
	a, err := awake(ctx, dbq.New(s.Pool), agent)
	return a.Name, a.Language, err
}

func awake(ctx context.Context, q *dbq.Queries, agent uuid.UUID) (dbq.AgentOnIMRow, error) {
	a, err := q.AgentOnIM(ctx, agent)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !a.Awake {
		return a, ErrNone
	}
	return a, err
}

func (s *Service) accounts(ctx context.Context, q *dbq.Queries, agent uuid.UUID) ([]dbq.ImAccount, error) {
	rows, err := q.IMAccountsOf(ctx, agent)
	if err != nil {
		return nil, fmt.Errorf("the messaging accounts of agent %s: %w", agent, err)
	}
	return rows, nil
}

// find is an agent's account on a platform; ErrNone when it has none.
func (s *Service) find(ctx context.Context, q *dbq.Queries, agent uuid.UUID, platform string) (dbq.ImAccount, error) {
	rows, err := s.accounts(ctx, q, agent)
	if err != nil {
		return dbq.ImAccount{}, err
	}
	for _, r := range rows {
		if r.Platform == platform {
			return r, nil
		}
	}
	return dbq.ImAccount{}, ErrNone
}

// about tells an agent what became of an account of its.
func (s *Service) about(ctx context.Context, tx pgx.Tx, r dbq.ImAccount, what string, unsent int32) error {
	a := account(r)
	return rooms.About(ctx, tx, r.AgentID, "im:"+what+":"+uuid.NewString(), events.IM{
		What: what, Via: s.via(r), Bot: a.Bot(), User: a.User(), Unsent: int(unsent),
	}, s.Clock.Now())
}

func sealedAs(platform, account string) string { return "im/" + platform + "/" + account }

// Connect gives an agent an account that its adapter has checked. A new
// credential for the one it has changes nothing else; another account on the same
// platform takes the place of the one before. peer is the user there, where that
// is known by now, and nil otherwise; whoever is paired so is told there.
func (s *Service) Connect(ctx context.Context, agent uuid.UUID, b Bot, peer *Person) error {
	sealed := s.Vault.Seal(sealedAs(b.Platform, b.Account), b.Credential)
	return s.write(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		if _, err := awake(ctx, q, agent); err != nil {
			return err
		}
		other, err := q.WhoseIMAccount(ctx, dbq.WhoseIMAccountParams{Platform: b.Platform, Account: b.Account, AgentID: agent})
		if err == nil {
			return &TakenError{other}
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		have, err := s.find(ctx, q, agent, b.Platform)
		switch {
		case err == nil && have.Account == b.Account:
			if err := q.RenewIMAccount(ctx, dbq.RenewIMAccountParams{ID: have.ID, Name: b.Name, Handle: b.Handle, Credential: sealed}); err != nil {
				return err
			}
			if err := q.HurryOutgoing(ctx, dbq.HurryOutgoingParams{AccountID: have.ID, Now: s.Clock.Now()}); err != nil || peer == nil {
				return err
			}
			have.Credential = sealed
			return s.greet(ctx, tx, q, have, *peer)
		case err == nil:
			if err := s.disconnect(ctx, tx, q, have); err != nil {
				return err
			}
		case !errors.Is(err, ErrNone):
			return err
		}
		n := dbq.AddIMAccountParams{ID: uuid.New(), AgentID: agent, Platform: b.Platform, Account: b.Account, Name: b.Name, Handle: b.Handle, Credential: sealed, Now: s.Clock.Now()}
		if err := q.AddIMAccount(ctx, n); err != nil {
			return err
		}
		added := dbq.ImAccount{ID: n.ID, AgentID: agent, Platform: b.Platform, Account: b.Account, Name: b.Name, Handle: b.Handle, Credential: sealed}
		if peer != nil {
			// That says that there is an account as well.
			return s.greet(ctx, tx, q, added, *peer)
		}
		return s.about(ctx, tx, added, events.IMConnected, 0)
	})
}

// pair makes somebody the user on a platform, in the place of whoever was before.
func (s *Service) pair(ctx context.Context, tx pgx.Tx, q *dbq.Queries, r dbq.ImAccount, p Person) error {
	known, now := r.PeerID != nil && *r.PeerID == p.ID, s.Clock.Now()
	if err := q.PairIMAccount(ctx, dbq.PairIMAccountParams{ID: r.ID, PeerID: &p.ID, PeerName: p.Name, PeerHandle: p.Handle, PairedAt: now}); err != nil || known {
		return err
	}
	r.PeerID, r.PeerName, r.PeerHandle, r.PairedAt = &p.ID, p.Name, p.Handle, &now
	return s.about(ctx, tx, r, events.IMPaired, 0)
}

// greet pairs somebody who has not written there, and tells them so.
func (s *Service) greet(ctx context.Context, tx pgx.Tx, q *dbq.Queries, r dbq.ImAccount, p Person) error {
	known := r.PeerID != nil && *r.PeerID == p.ID
	if err := s.pair(ctx, tx, q, r, p); err != nil || known {
		return err
	}
	return s.tell(ctx, q, r, "im:paired:"+uuid.NewString(), &p.ID, sayPaired)
}

// Link returns the secret of a link by which the user shows who they are, for the
// adapter to make the link of, and until when it holds. Whoever is paired stays
// so until somebody has opened it.
func (s *Service) Link(ctx context.Context, agent uuid.UUID, platform string) (secret string, a Account, until time.Time, err error) {
	secret, until = rand.Text(), s.Clock.Now().Add(LinkTTL)
	err = s.write(ctx, func(_ pgx.Tx, q *dbq.Queries) error {
		r, err := s.find(ctx, q, agent, platform)
		if err != nil {
			return err
		}
		a = *account(r)
		return q.AddIMPairingLink(ctx, dbq.AddIMPairingLinkParams{SecretHash: hashed(secret), AccountID: r.ID, ExpiresAt: until, Now: s.Clock.Now()})
	})
	return secret, a, until, err
}

func hashed(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// Unpair forgets who the user is on a platform. What was said stays.
func (s *Service) Unpair(ctx context.Context, agent uuid.UUID, platform string) error {
	return s.write(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		r, err := s.find(ctx, q, agent, platform)
		if err != nil || r.PeerID == nil {
			return err
		}
		unsent, err := q.DropOutgoing(ctx, dbq.DropOutgoingParams{AccountID: r.ID, Reason: ReasonUnpaired})
		if err != nil {
			return err
		}
		if err := q.UnpairIMAccount(ctx, r.ID); err != nil {
			return err
		}
		return s.about(ctx, tx, r, events.IMUnpaired, unsent)
	})
}

// Disconnect takes an account from an agent, with its credential. What was said
// stays.
func (s *Service) Disconnect(ctx context.Context, agent uuid.UUID, platform string) error {
	return s.write(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		r, err := s.find(ctx, q, agent, platform)
		if err != nil {
			return err
		}
		return s.disconnect(ctx, tx, q, r)
	})
}

func (s *Service) disconnect(ctx context.Context, tx pgx.Tx, q *dbq.Queries, r dbq.ImAccount) error {
	unsent, err := q.DropOutgoing(ctx, dbq.DropOutgoingParams{AccountID: r.ID, Reason: ReasonDisconnected})
	if err != nil {
		return err
	}
	if err := rooms.AwayFrom(ctx, tx, r.AgentID, r.Platform, s.Clock.Now()); err != nil {
		return err
	}
	if err := q.DeleteIMAccount(ctx, r.ID); err != nil {
		return err
	}
	return s.about(ctx, tx, r, events.IMDisconnected, unsent)
}
