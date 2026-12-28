package auth

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
)

const (
	challengeTTL = 5 * time.Minute

	// ProofTTL is for how long the user may add and delete passkeys once it was proved
	// that it is them.
	ProofTTL = 10 * time.Minute

	// Anyone can begin to log in with a passkey, and each time a challenge is kept.
	beginLimit = 20

	// maxPasskeyName is in characters.
	maxPasskeyName = 64
)

var (
	// ErrPasskey means that what the browser answered proves nothing: the challenge
	// is gone or was for something else, the passkey is not known here, or the
	// signature, the origin or the verification of the user is wrong.
	ErrPasskey = errors.New("the passkey was not accepted")
	// ErrNeedsProof means that it has to be proved again that this is the user.
	ErrNeedsProof = errors.New("prove first that this is still you")
	// ErrNoPasskey means that there is no such passkey.
	ErrNoPasskey = errors.New("no such passkey")
	// ErrPasskeyExists means that this one is there already.
	ErrPasskeyExists = errors.New("this passkey was added before")
	// ErrPasskeyName means that a name is empty, too long or no text.
	ErrPasskeyName = fmt.Errorf("a passkey's name has 1 to %d characters", maxPasskeyName)
)

// Place is where passkeys are used: the host of the Web UI, by which a browser finds
// them, and its whole origin, the only one that is accepted. A page of a port forward may
// be below that host and ask a browser for the same ones; its origin is another.
type Place struct{ Host, Origin string }

// PlaceAt is the place at a public URL. It reports false where a browser would have neither
// passkeys nor notifications: without HTTPS, but for a name of this machine's own, or with
// an IP address.
func PlaceAt(publicURL string) (Place, bool) {
	u, err := url.Parse(publicURL)
	if err != nil {
		return Place{}, false
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	local := host == "localhost" || strings.HasSuffix(host, ".localhost")
	if host == "" || net.ParseIP(host) != nil || u.Scheme != "https" && !local {
		return Place{}, false
	}
	// As a browser writes it, which leaves out the port that goes without saying.
	at := Place{Host: host, Origin: u.Scheme + "://" + host}
	if port != "" && port != map[string]string{"https": "443", "http": "80"}[u.Scheme] {
		at.Origin += ":" + port
	}
	return at, true
}

// Challenge is what a browser is to sign.
type Challenge struct {
	ID string
	// Options are those of navigator.credentials, as JSON.
	Options []byte
}

// Passkey is one that the user added.
type Passkey struct {
	ID         uuid.UUID
	Host, Name string
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

// What a challenge was given out for. It is good for nothing else.
const (
	toLogIn = "login"
	toProve = "proof"
	toAdd   = "adding"
)

type challenge struct {
	purpose string
	// session is the hash of the token of the one that asked; empty for a login.
	session string
	place   Place
	expires time.Time
	data    webauthn.SessionData
}

// person is the one user there is, as go-webauthn wants to have them.
type person struct {
	name string
	keys []webauthn.Credential
}

// WebAuthnID is the same everywhere: at one host there is one Letterati, and once its
// database is lost, a new passkey takes the place of the dead one in a password manager.
func (p person) WebAuthnID() []byte                         { return []byte("letterati-owner") }
func (p person) WebAuthnName() string                       { return p.name }
func (p person) WebAuthnDisplayName() string                { return p.name }
func (p person) WebAuthnCredentials() []webauthn.Credential { return p.keys }

// party is what checks at a place. It takes nothing from a frame within another site.
func (p Place) party() (*webauthn.WebAuthn, error) {
	return webauthn.New(&webauthn.Config{RPID: p.Host, RPDisplayName: "Letterati", RPOrigins: []string{p.Origin}})
}

func (s *Service) person(ctx context.Context, at Place, name string) (person, error) {
	rows, err := dbq.New(s.pool).ListPasskeysAt(ctx, at.Host)
	if err != nil {
		return person{}, fmt.Errorf("list the passkeys: %w", err)
	}
	p := person{name: name, keys: make([]webauthn.Credential, len(rows))}
	for i, r := range rows {
		if err := json.Unmarshal(r.Credential, &p.keys[i]); err != nil {
			return person{}, fmt.Errorf("read passkey %s: %w", r.ID, err)
		}
	}
	return p, nil
}

// HasPasskey reports whether there is one to log in with at a place.
func (s *Service) HasPasskey(ctx context.Context, at Place) (bool, error) {
	return dbq.New(s.pool).HasPasskeyAt(ctx, at.Host)
}

// Passkeys returns all there are, those for other hosts as well.
func (s *Service) Passkeys(ctx context.Context) ([]Passkey, error) {
	rows, err := dbq.New(s.pool).ListPasskeys(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the passkeys: %w", err)
	}
	out := make([]Passkey, len(rows))
	for i, r := range rows {
		out[i] = passkey(r)
	}
	return out, nil
}

func passkey(r dbq.Passkey) Passkey {
	return Passkey{ID: r.ID, Host: r.Host, Name: r.Name, CreatedAt: r.CreatedAt, LastUsedAt: r.LastUsedAt}
}

// BeginPasskeyLogin gives out a challenge to log in with.
func (s *Service) BeginPasskeyLogin(at Place) (Challenge, error) {
	s.mu.Lock()
	n := s.begun.add(s.clock.Now())
	s.mu.Unlock()
	if n > beginLimit {
		if n == beginLimit+1 {
			s.log.Warn("too many logins with a passkey; refusing more for a while", "begun", beginLimit, "window", failureWindow)
		}
		return Challenge{}, ErrTooManyFailures
	}
	return s.ask(at, toLogIn, "")
}

// PasskeyLogin checks what a browser answered and opens a session, as Login does.
func (s *Service) PasskeyLogin(ctx context.Context, at Place, id, answer string) (token string, err error) {
	err = s.check(ctx, at, toLogIn, "", id, answer, func(q *dbq.Queries) error {
		token, err = s.open(ctx, q)
		return err
	})
	if err != nil {
		return "", err
	}
	s.log.Info("logged in to the Web UI with a passkey")
	return token, nil
}

// ProveByCode uses up a code to prove in the session of token that this is the user.
func (s *Service) ProveByCode(ctx context.Context, token, code string) error {
	return s.useCode(ctx, code, func(q *dbq.Queries) error { return s.proved(ctx, q, token) })
}

// BeginProof gives out a challenge to prove that with a passkey.
func (s *Service) BeginProof(at Place, token string) (Challenge, error) {
	return s.ask(at, toProve, string(hash(token)))
}

// ProveByPasskey checks what a browser answered to it.
func (s *Service) ProveByPasskey(ctx context.Context, at Place, token, id, answer string) error {
	return s.check(ctx, at, toProve, string(hash(token)), id, answer, func(q *dbq.Queries) error { return s.proved(ctx, q, token) })
}

func (s *Service) proved(ctx context.Context, q *dbq.Queries, token string) error {
	n, err := q.ProveWebSession(ctx, dbq.ProveWebSessionParams{TokenHash: hash(token), Now: s.clock.Now()})
	if err == nil && n == 0 {
		return ErrNoSession
	}
	return err
}

// recent returns ErrNeedsProof unless it was proved a short while ago.
func (s *Service) recent(ctx context.Context, token string) error {
	at, err := dbq.New(s.pool).WebSessionProved(ctx, dbq.WebSessionProvedParams{TokenHash: hash(token), Now: s.clock.Now()})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrNoSession
	case err != nil:
		return fmt.Errorf("when the session was proved: %w", err)
	case s.clock.Now().Sub(at) >= ProofTTL:
		return ErrNeedsProof
	}
	return nil
}

// BeginPasskey gives out a challenge to make a passkey with, which a password manager
// lists under account.
func (s *Service) BeginPasskey(ctx context.Context, at Place, token, account string) (Challenge, error) {
	if err := s.recent(ctx, token); err != nil {
		return Challenge{}, err
	}
	w, err := at.party()
	if err != nil {
		return Challenge{}, err
	}
	p, err := s.person(ctx, at, account)
	if err != nil {
		return Challenge{}, err
	}
	options, data, err := w.BeginRegistration(p,
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			// Without it one would have to say first who one is.
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(),
			UserVerification:   protocol.VerificationRequired,
		}),
		webauthn.WithConveyancePreference(protocol.PreferNoAttestation),
		webauthn.WithExclusions(webauthn.Credentials(p.keys).CredentialDescriptors()),
	)
	if err != nil {
		return Challenge{}, fmt.Errorf("begin to add a passkey: %w", err)
	}
	return s.give(challenge{purpose: toAdd, session: string(hash(token)), place: at, data: *data}, options.Response)
}

// AddPasskey keeps the one that a browser made, and does then in the same transaction. It
// is called after what keeps it, or fallback when nobody knows that. That this is the user
// was proved when the challenge was given out, which is not long ago.
func (s *Service) AddPasskey(ctx context.Context, at Place, token, id, answer, fallback string, then func(tx pgx.Tx, p Passkey) error) (Passkey, error) {
	c, err := s.take(at, toAdd, string(hash(token)), id)
	if err != nil {
		return Passkey{}, err
	}
	w, err := at.party()
	if err != nil {
		return Passkey{}, err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes([]byte(answer))
	if err != nil {
		return Passkey{}, s.reject(toAdd, err)
	}
	made, err := w.CreateCredential(person{}, c.data, parsed)
	if err != nil {
		return Passkey{}, s.reject(toAdd, err)
	}
	kept, err := json.Marshal(made)
	if err != nil {
		return Passkey{}, fmt.Errorf("write down a passkey: %w", err)
	}
	p := Passkey{Host: at.Host, Name: keeper(made.Authenticator.AAGUID), CreatedAt: s.clock.Now()}
	if p.Name == "" {
		if p.Name, err = passkeyName(fallback); err != nil {
			p.Name = "Passkey"
		}
	}
	if p.ID, err = uuid.NewV7(); err != nil {
		return Passkey{}, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		n, err := dbq.New(tx).AddPasskey(ctx, dbq.AddPasskeyParams{
			ID: p.ID, Host: p.Host, CredentialID: made.ID, Credential: kept, Name: p.Name, CreatedAt: p.CreatedAt,
		})
		if err != nil {
			return fmt.Errorf("keep a passkey: %w", err)
		}
		if n == 0 {
			return ErrPasskeyExists
		}
		return then(tx, p)
	})
	if err != nil {
		return Passkey{}, err
	}
	s.log.Info("a passkey was added", "passkey_id", p.ID, "host", p.Host)
	return p, nil
}

// RenamePasskey gives one another name.
func (s *Service) RenamePasskey(ctx context.Context, id uuid.UUID, name string) error {
	name, err := passkeyName(name)
	if err != nil {
		return err
	}
	n, err := dbq.New(s.pool).RenamePasskey(ctx, dbq.RenamePasskeyParams{ID: id, Name: name})
	if err == nil && n == 0 {
		return ErrNoPasskey
	}
	return err
}

// DeletePasskey deletes one, and does then in the same transaction. The sessions that were
// opened with it go on.
func (s *Service) DeletePasskey(ctx context.Context, token string, id uuid.UUID, then func(tx pgx.Tx, p Passkey) error) error {
	if err := s.recent(ctx, token); err != nil {
		return err
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		r, err := dbq.New(tx).DeletePasskey(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoPasskey
		}
		if err != nil {
			return fmt.Errorf("delete a passkey: %w", err)
		}
		return then(tx, passkey(r))
	})
	if err == nil {
		s.log.Info("a passkey was deleted", "passkey_id", id)
	}
	return err
}

func (s *Service) ask(at Place, purpose, session string) (Challenge, error) {
	w, err := at.party()
	if err != nil {
		return Challenge{}, err
	}
	options, data, err := w.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return Challenge{}, fmt.Errorf("ask for a passkey: %w", err)
	}
	return s.give(challenge{purpose: purpose, session: session, place: at, data: *data}, options.Response)
}

// check looks at what a browser signed, notes that the passkey was used, and does then in
// the same transaction.
func (s *Service) check(ctx context.Context, at Place, purpose, session, id, answer string, then func(q *dbq.Queries) error) error {
	c, err := s.take(at, purpose, session, id)
	if err != nil {
		return err
	}
	w, err := at.party()
	if err != nil {
		return err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes([]byte(answer))
	if err != nil {
		return s.reject(purpose, err)
	}
	p, err := s.person(ctx, at, "")
	if err != nil {
		return err
	}
	used, err := w.ValidateDiscoverableLogin(func(_, handle []byte) (webauthn.User, error) {
		if !bytes.Equal(handle, p.WebAuthnID()) {
			return nil, errors.New("the passkey of somebody else")
		}
		return p, nil
	}, c.data, parsed)
	if err != nil {
		return s.reject(purpose, err)
	}
	// One that is kept in sync always counts 0, which does not go back.
	if used.Authenticator.CloneWarning {
		return s.reject(purpose, errors.New("its counter went back, so there may be a copy of it"))
	}
	kept, err := json.Marshal(used)
	if err != nil {
		return fmt.Errorf("write down a passkey: %w", err)
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		n, err := q.UsePasskey(ctx, dbq.UsePasskeyParams{Host: at.Host, CredentialID: used.ID, Credential: kept, Now: s.clock.Now()})
		if err != nil {
			return fmt.Errorf("note that a passkey was used: %w", err)
		}
		if n == 0 {
			return ErrPasskey // it was deleted meanwhile
		}
		return then(q)
	})
}

// reject logs why an answer was not accepted. The browser is only told that it was not.
func (s *Service) reject(purpose string, err error) error {
	why := err.Error()
	if e, ok := errors.AsType[*protocol.Error](err); ok && e.DevInfo != "" {
		why += ": " + e.DevInfo
	}
	s.log.Warn("a passkey was not accepted", "for", purpose, "err", why)
	return ErrPasskey
}

// give keeps a challenge until it is answered.
func (s *Service) give(c challenge, options any) (Challenge, error) {
	out, err := json.Marshal(options)
	if err != nil {
		return Challenge{}, fmt.Errorf("write down the options of a passkey: %w", err)
	}
	id, now := newToken(), s.clock.Now()
	c.expires = now.Add(challengeTTL)
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.challenges, func(_ string, c challenge) bool { return !now.Before(c.expires) })
	s.challenges[id] = c
	return Challenge{ID: id, Options: out}, nil
}

// take gives a challenge back for one answer, whether that is right or not.
func (s *Service) take(at Place, purpose, session, id string) (challenge, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.challenges[id]
	delete(s.challenges, id)
	if !ok || !s.clock.Now().Before(c.expires) || c.purpose != purpose || c.session != session || c.place != at {
		return challenge{}, ErrPasskey
	}
	return c, nil
}

func passkeyName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > maxPasskeyName || strings.ContainsFunc(name, unicode.IsControl) {
		return "", ErrPasskeyName
	}
	return name, nil
}

// aaguid.json has the names of password managers and security keys, by the id with which
// each says what it is.
//
//go:embed aaguid.json
var keepersJSON []byte

var keepers = sync.OnceValue(func() (names map[string]string) {
	if err := json.Unmarshal(keepersJSON, &names); err != nil {
		panic(err) // it is built in
	}
	return names
})

// keeper is what a passkey is kept by, such as "iCloud Keychain"; empty when that is not
// known.
func keeper(aaguid []byte) string {
	id, err := uuid.FromBytes(aaguid)
	if err != nil {
		return ""
	}
	return keepers()[id.String()]
}
