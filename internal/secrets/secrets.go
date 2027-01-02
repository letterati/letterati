// Package secrets has the user enter what an agent or a coding agent needs and no model may
// see, such as a key or a passphrase. Whoever asks says what it is called and where it goes:
// into a file of a Space, or to the input of a command there. What the user enters goes from
// their page through the memory of the core to that machine, and nowhere else: into no table,
// no event, no log and no error.
//
// Nobody waits for it: whoever asked is told once it is there, or that it never will be.
package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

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
	// Most is how many are asked for at once: what belongs together, such as the two halves of
	// an access key.
	Most = 8
	// MaxName is how long the name of one may be, in characters, and MaxSize what the user
	// enters for one, in bytes: a file with a certificate is no more.
	MaxName = 80
	MaxSize = 64 << 10
	// MaxCommand is how long a command may be that gets one, and maxURL an address, in
	// characters.
	MaxCommand = 4_000
	maxURL     = 2_000
)

// The states of a request in the database.
const (
	Open      = "open"
	Sending   = "sending"
	Running   = "running"
	Done      = "done"
	Declined  = "declined"
	Withdrawn = "withdrawn"
)

var (
	// ErrNone means that there is no such request, and ErrOver that it does not wait to be
	// entered any more.
	ErrNone = errors.New("nobody asked for this")
	ErrOver = errors.New("this is not waited for any more")
	// ErrValue means that something is missing of what was asked for, or too long.
	ErrValue = errors.New("something is missing or too long")
)

// Wanted is one thing that the user is asked for.
type Wanted struct {
	Name string `json:"name"`
	// Path is where it is written on the machine; empty for one that a command gets.
	Path string `json:"path,omitempty"`
	// Written says that what is there now came from here, when others could not be written.
	Written bool `json:"written,omitempty"`
}

// Asked is what whoever asks says of it.
type Asked struct {
	Secrets []Wanted `json:"secrets"`
	// URL is the page where the user can get it; may be empty.
	URL string `json:"url,omitempty"`
	// Replace says that the files that are there are to be replaced.
	Replace bool `json:"replace,omitempty"`
	// Command gets the one secret as all of its input, in Directory. It is empty when they go
	// into files.
	Command   string `json:"command,omitempty"`
	Directory string `json:"directory,omitempty"`
}

// Names is what each is called.
func (a Asked) Names() []string {
	out := make([]string, len(a.Secrets))
	for i, s := range a.Secrets {
		out[i] = s.Name
	}
	return out
}

// Clean checks what somebody asks for, apart from where it goes. wrong names the text that says
// what is wrong with it; empty when nothing is.
func (a *Asked) Clean() (wrong string) {
	if len(a.Secrets) == 0 || len(a.Secrets) > Most || a.Command != "" && len(a.Secrets) != 1 {
		return "secret_count"
	}
	seen := map[string]bool{}
	for i := range a.Secrets {
		s := &a.Secrets[i]
		if s.Name = rooms.Plain(s.Name, MaxName+1); s.Name == "" || len([]rune(s.Name)) > MaxName {
			return "secret_name"
		}
		if seen[s.Path] && s.Path != "" {
			return "secret_same_file" // the second would take the place of the first
		}
		seen[s.Path] = true
	}
	if a.URL = strings.TrimSpace(a.URL); a.URL != "" {
		at, err := url.Parse(a.URL)
		if err != nil || at.Scheme != "https" && at.Scheme != "http" || at.Host == "" || at.User != nil || len([]rune(a.URL)) > maxURL {
			return "secret_url"
		}
	}
	if len([]rune(a.Command)) > MaxCommand {
		return "secret_command" // the user is to see all of it
	}
	if hides(strings.NewReplacer("\n", "", "\t", "").Replace(a.Command)) || hides(a.Directory) || slices.ContainsFunc(a.Secrets, func(w Wanted) bool { return hides(w.Path) }) {
		return "secret_hides"
	}
	return ""
}

// hides says whether a text has something in it that a page does not show as it is, such as what
// turns the direction of the text around. The user enters a secret because of what they read
// there, so it has to be all there is. What joins letters in some scripts, and emoji, may stay.
func hides(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) && r != '\u200c' && r != '\u200d'
	})
}

// Problem is why it came to nothing the last time that the user entered it.
type Problem struct {
	// Kind is one of the constants below.
	Kind string `json:"kind"`
	// Of is which of the files it is about, by their places: with FileThere all that are there,
	// since the user is to know of each that goes.
	Of []int `json:"of,omitempty"`
	// Reason is what the machine says against it.
	Reason string `json:"reason,omitempty"`
	// ExitCode and Output are those of a command that failed, as far as they are known.
	ExitCode int    `json:"exit_code,omitempty"`
	Output   string `json:"output,omitempty"`
	Cut      bool   `json:"cut,omitempty"`
	// Hidden says that it printed something that is not here (events.SecretSettled).
	Hidden bool `json:"hidden,omitempty"`
}

const (
	// NotConnected means that the Space is not, and NoSpace that whoever asked does not have
	// it any more.
	NotConnected = "not_connected"
	NoSpace      = "no_space"
	// FileThere means that there are files now that are not to be replaced unless the user says
	// so, and Refused that the machine refused one.
	FileThere = "file_there"
	Refused   = "refused"
	// Failed means that the command did, and Interrupted that nobody knows what became of it.
	Failed      = "failed"
	Interrupted = "interrupted"
)

// Request is something that the user was asked for.
type Request struct {
	ID     uuid.UUID
	Number int64
	// Conversation is where it was asked for, and Member who asked there: Asker, an agent or
	// with ByCoding a coding agent.
	Conversation, Member, Asker uuid.UUID
	ByCoding                    bool
	// Space is where it goes, and SpaceName what that was called then.
	Space     uuid.UUID
	SpaceName string
	Asked
	State string
	// Problem is nil when there is none.
	Problem *Problem
	AskedAt time.Time
	// SettledAt is when it was over; nil before.
	SettledAt *time.Time
	// Tries is how often the user entered it.
	Tries int32
}

// process is what its command is called, another one each time that the user enters it.
func (r Request) process() string { return fmt.Sprintf("%s%s-%d", space.Unlisted, r.ID, r.Tries) }

// Full is the whole path of one of its files as whoever asked names it: an agent with the Space
// before it, and a coding agent, which knows of no other machine, without.
func (r Request) Full(s Wanted) string {
	if r.ByCoding {
		return s.Path
	}
	return r.SpaceName + ":" + s.Path
}

func read(r dbq.SecretRequest, asker uuid.UUID, byCoding bool) (Request, error) {
	out := Request{
		ID: r.ID, Number: r.Number, Conversation: r.ConversationID, Member: r.MemberID, Asker: asker, ByCoding: byCoding,
		Space: r.SpaceID, SpaceName: r.SpaceName, State: r.State, AskedAt: r.AskedAt, SettledAt: r.SettledAt, Tries: r.Tries,
	}
	err := json.Unmarshal(r.Body, &out.Asked)
	if err == nil && r.Problem != nil {
		err = json.Unmarshal(r.Problem, &out.Problem)
	}
	if err != nil {
		return out, fmt.Errorf("read secret request %s: %w", r.ID, err)
	}
	return out, nil
}

// Asking is a request to make. What is in it was checked (Clean), and that it can be written where
// it goes: the user is not to enter something in vain.
type Asking struct {
	// ID is one that whoever asks has for it, by which the same is asked once however often the
	// call comes; zero for a new one.
	ID                          uuid.UUID
	Conversation, Member, Space uuid.UUID
	SpaceName                   string
	Asked
}

// Ask asks the user for something, in the transaction that answers whoever asks. number is what
// that one calls it by, and event is where it stands in the conversation; 0 for one that was
// asked before.
func Ask(ctx context.Context, tx pgx.Tx, n Asking, now time.Time) (id uuid.UUID, number, event int64, err error) {
	body, err := json.Marshal(n.Asked)
	if err != nil {
		return id, 0, 0, err
	}
	q := dbq.New(tx)
	if err := q.LockInstallation(ctx); err != nil {
		return id, 0, 0, err
	}
	if id = n.ID; id == uuid.Nil {
		id = uuid.New()
	} else if all, err := ByID(ctx, tx, id); err != nil || len(all) > 0 {
		if err == nil {
			number = all[0].Number
		}
		return id, number, 0, err
	}
	r, err := q.AskForSecret(ctx, dbq.AskForSecretParams{ID: id, ConversationID: n.Conversation, MemberID: n.Member, SpaceID: n.Space, SpaceName: n.SpaceName, Body: body, Now: now})
	if err != nil {
		return id, 0, 0, fmt.Errorf("write down what the user is asked for: %w", err)
	}
	event, err = rooms.AskForSecret(ctx, tx, n.Conversation, n.Member, id, n.Names(), now)
	return id, r.Number, event, err
}

// ByID returns some requests.
func ByID(ctx context.Context, q dbq.DBTX, ids ...uuid.UUID) ([]Request, error) {
	rows, err := dbq.New(q).SecretsByID(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read what the user was asked for: %w", err)
	}
	out := make([]Request, len(rows))
	for i, r := range rows {
		if out[i], err = read(r.SecretRequest, r.Asker, r.ByCoding); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Waiting returns all that are not over, the first asked first.
func Waiting(ctx context.Context, q dbq.DBTX) ([]Request, error) {
	rows, err := dbq.New(q).OpenSecrets(ctx)
	if err != nil {
		return nil, fmt.Errorf("read what the user is asked for: %w", err)
	}
	out := make([]Request, len(rows))
	for i, r := range rows {
		if out[i], err = read(r.SecretRequest, r.Asker, r.ByCoding); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Of returns those of an agent that are not over.
func Of(ctx context.Context, q dbq.DBTX, agent uuid.UUID) ([]Request, error) {
	rows, err := dbq.New(q).OpenSecretsOf(ctx, agent)
	if err != nil {
		return nil, fmt.Errorf("read what agent %s asked the user for: %w", agent, err)
	}
	out := make([]Request, len(rows))
	for i, r := range rows {
		if out[i], err = read(r, agent, false); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Withdraw takes back one that an agent asked for and needs no more. ErrNone means that it has
// none of that number, and ErrOver that the user has entered it, or that it is on its way.
func Withdraw(ctx context.Context, tx pgx.Tx, agent uuid.UUID, number int64, now time.Time) (Request, error) {
	if err := dbq.New(tx).LockInstallation(ctx); err != nil {
		return Request{}, err
	}
	all, err := Of(ctx, tx, agent)
	if err != nil {
		return Request{}, err
	}
	for _, r := range all {
		if r.Number == number {
			return r, settle(ctx, tx, r, Withdrawn, []string{Open}, events.SecretSettled{State: events.SecretWithdrawn}, now)
		}
	}
	return Request{}, ErrNone
}

// settle ends a request that is in one of some states, and tells whoever asked. ErrOver means
// that it is in none of them.
func settle(ctx context.Context, tx pgx.Tx, r Request, state string, was []string, told events.SecretSettled, now time.Time) error {
	q := dbq.New(tx)
	if err := q.LockInstallation(ctx); err != nil {
		return err
	}
	_, err := q.SettleSecret(ctx, dbq.SettleSecretParams{ID: r.ID, State: state, Was: was, Now: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrOver
	}
	if err != nil {
		return fmt.Errorf("end secret request %s: %w", r.ID, err)
	}
	told.Request, told.Number, told.Secrets = r.ID, r.Number, r.Names()
	if r.Command != "" {
		told.Space, told.Command = r.SpaceName, rooms.Plain(r.Command, maxTold)
	} else {
		for _, s := range r.Secrets {
			if s.Written || state == Done {
				told.Files = append(told.Files, r.Full(s))
			}
		}
	}
	return rooms.SecretSettled(ctx, tx, r.Conversation, r.Member, told, now)
}

// maxTold is how much of a command whoever asked is told again, in characters.
const maxTold = 300

// Options configures a Service.
type Options struct {
	Pool   *pgxpool.Pool
	Clock  clock.Clock
	Log    *slog.Logger
	Bell   *bell.Bell
	Spaces *space.Manager
}

// Service takes what the user enters to the machine.
type Service struct {
	Options

	mu sync.Mutex
	// sending are the requests that are on their way from this core, and what was entered for
	// those whose command runs, so that it can be taken out of what that prints.
	sending map[uuid.UUID]bool
	entered map[uuid.UUID][]byte
}

// New returns a service; Run waits for the commands.
func New(o Options) *Service {
	return &Service{Options: o, sending: map[uuid.UUID]bool{}, entered: map[uuid.UUID][]byte{}}
}

// Get returns one; ErrNone means that there is none.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (Request, error) {
	all, err := ByID(ctx, s.Pool, id)
	if err != nil {
		return Request{}, err
	}
	if len(all) == 0 {
		return Request{}, ErrNone
	}
	return all[0], nil
}

// Decline says that the user does not enter it, and stops the command that has it.
func (s *Service) Decline(ctx context.Context, id uuid.UUID) error {
	r, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	told := events.SecretSettled{State: events.SecretDeclined}
	if p := r.Problem; p != nil && p.Kind == Failed {
		told.Ran, told.ExitCode, told.Output, told.Cut, told.Hidden = true, p.ExitCode, p.Output, p.Cut, p.Hidden
	}
	runs := r.State == Running
	err = db.InTx(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := settle(ctx, tx, r, Declined, []string{Open, Running}, told, s.Clock.Now()); err != nil {
			return err
		}
		now, err := ByID(ctx, tx, id)
		if err != nil {
			return err
		}
		if runs = runs || now[0].Tries != r.Tries; !runs || r.Command == "" { // it may have begun since
			return nil
		}
		r = now[0]
		return s.as(r).StopLater(ctx, tx, r.Space, r.process())
	})
	if err != nil {
		return err
	}
	s.Bell.Ring()
	if runs && r.Command != "" {
		s.stop(ctx, r)
	}
	return nil
}
