// Package voices keeps which voices each agent has, and has them say something. What a
// provider makes of the words is turned into the one format in which it is kept and sent
// (opus). Each time costs money, so nothing here asks twice for the same: whoever calls has
// written down before that it is asked, and does not ask again when it cannot tell what
// became of it. Neither the words nor the speech are ever logged.
package voices

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/calls"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/voices/opus"
)

const (
	// Most is how many voices an agent may have, and MaxWords how many characters may be
	// said aloud at once, which take some four minutes.
	Most     = 6
	MaxWords = prompt.MaxAloud
	// within is how long all attempts to say something may take together: the agent waits
	// for it, and so does whoever it is talking with.
	within = 2 * time.Minute

	maxID, maxName = 200, 100
)

// What was in the way besides the kinds of internal/llm.
const (
	// ProblemNone means that the agent has no voice whose provider is connected.
	ProblemNone = "none"
	// ProblemLong means that the words are too many for the provider, though not for
	// MaxWords, and ProblemLate that it did not answer in time.
	ProblemLong = "long"
	ProblemLate = "late"
	// ProblemKept means that the speech was made but could not be kept.
	ProblemKept = "kept"
)

// ErrVoices means that a list of voices is none that an agent can have.
var ErrVoices = fmt.Errorf("an agent has up to %d voices of providers that make speech, each of them once", Most)

// Voice is one that an agent has.
type Voice struct {
	Provider string
	// ID is what the provider calls it by, and Name what people do.
	ID, Name string
	// Connected says that the provider is.
	Connected bool
}

func (v Voice) target() llm.Target { return llm.Target{Provider: v.Provider, Model: v.ID} }

// Options configures a Service.
type Options struct {
	Pool   *pgxpool.Pool
	Clock  clock.Clock
	Log    *slog.Logger
	Models *models.Service
	// Files keeps what was said.
	Files *files.Store
	// Within is how long all attempts to say something may take; 0 for two minutes.
	Within time.Duration
}

// Service has the voices speak.
type Service struct {
	Options
	client *llm.Client
}

// New returns a service.
func New(o Options) *Service {
	o.Within = cmp.Or(o.Within, within)
	return &Service{Options: o, client: llm.NewClient(o.Models.Access, o.Log)}
}

// Of are the voices of an agent, connected or not, in the order in which they are taken.
func (s *Service) Of(ctx context.Context, agent uuid.UUID) ([]Voice, error) {
	rows, err := dbq.New(s.Pool).VoicesOf(ctx, agent)
	if err != nil {
		return nil, fmt.Errorf("read the voices of agent %s: %w", agent, err)
	}
	out := make([]Voice, len(rows))
	for i, r := range rows {
		out[i] = Voice{Provider: r.Provider, ID: r.Voice, Name: r.Name, Connected: r.Connected}
	}
	return out, nil
}

// All are those of every agent that has any.
func (s *Service) All(ctx context.Context) (map[uuid.UUID][]Voice, error) {
	rows, err := dbq.New(s.Pool).ListVoices(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the voices: %w", err)
	}
	out := map[uuid.UUID][]Voice{}
	for _, r := range rows {
		out[r.AgentID] = append(out[r.AgentID], Voice{Provider: r.Provider, ID: r.Voice, Name: r.Name, Connected: r.Connected})
	}
	return out, nil
}

// Speaks reports whether an agent has a voice that can be asked.
func (s *Service) Speaks(ctx context.Context, agent uuid.UUID) (bool, error) {
	list, err := s.Of(ctx, agent)
	return slices.ContainsFunc(list, func(v Voice) bool { return v.Connected }), err
}

// Set replaces the voices of an agent. One that is new to it has to be of a provider that is
// connected. None is tried, since that would cost money. An error is ErrVoices, an *llm.Error
// or models.ErrUnknown where it is about what was given.
func (s *Service) Set(ctx context.Context, agent uuid.UUID, list []Voice) error {
	if len(list) > Most {
		return ErrVoices
	}
	list = slices.Clone(list)
	for i := range list {
		v := &list[i]
		if v.ID = strings.TrimSpace(v.ID); !v.valid() {
			return ErrVoices
		}
		v.Name = strings.Join(strings.Fields(events.Clean(v.Name)), " ")
		if v.Name = cmp.Or(v.Name, v.ID); utf8.RuneCountInString(v.Name) > maxName {
			v.Name = string([]rune(v.Name)[:maxName])
		}
		if slices.ContainsFunc(list[:i], func(o Voice) bool { return o.target() == v.target() }) {
			return ErrVoices
		}
	}
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		had, err := q.VoicesOf(ctx, agent)
		if err != nil {
			return err
		}
		for _, v := range list {
			if slices.ContainsFunc(had, func(o dbq.VoicesOfRow) bool { return o.Provider == v.Provider && o.Voice == v.ID }) {
				continue
			}
			if _, err := q.GetProvider(ctx, v.Provider); errors.Is(err, pgx.ErrNoRows) {
				return &llm.Error{Kind: llm.KindNotConnected, Provider: v.Provider}
			} else if err != nil {
				return err
			}
		}
		if err := q.ClearVoices(ctx, agent); err != nil {
			return err
		}
		for i, v := range list {
			err := q.AddVoice(ctx, dbq.AddVoiceParams{AgentID: agent, Place: int32(i) + 1, Provider: v.Provider, Voice: v.ID, Name: v.Name}) //nolint:gosec // at most Most
			if e, ok := errors.AsType[*pgconn.PgError](err); ok && e.Code == "23503" {                                                       // foreign_key_violation
				return models.ErrUnknown
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	if _, refused := errors.AsType[*llm.Error](err); err != nil && !refused && !errors.Is(err, models.ErrUnknown) {
		return fmt.Errorf("set the voices of agent %s: %w", agent, err)
	}
	return err
}

func (v Voice) valid() bool {
	return llm.Speaks(v.Provider) && v.ID != "" && len(v.ID) <= maxID && utf8.ValidString(v.ID) &&
		!strings.ContainsFunc(v.ID, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

// Offered are the voices that a provider has for the user's account.
func (s *Service) Offered(ctx context.Context, provider string) ([]llm.Voice, error) {
	access, err := s.Models.Access(ctx, provider)
	if err != nil {
		return nil, err
	}
	return llm.Voices(ctx, provider, access)
}

// Try has a voice say a short sentence for the user to hear, and returns that as the
// provider made it, with its type. Nothing of it is kept.
func (s *Service) Try(ctx context.Context, v Voice, words string) (sound []byte, kind string, err error) {
	if v.ID = strings.TrimSpace(v.ID); !v.valid() {
		return nil, "", ErrVoices
	}
	limited, cancel := context.WithTimeout(ctx, s.Within)
	defer cancel()
	said, err := s.ask(limited, v, words)
	if err != nil {
		if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			err = late(v)
		}
		return nil, "", err
	}
	kind = "audio/mpeg"
	if bytes.HasPrefix(said.Sound, []byte("RIFF")) {
		kind = "audio/wav"
	}
	return said.Sound, kind, nil
}

func late(v Voice) error {
	return &llm.Error{Kind: llm.KindUnavailable, Provider: v.Provider, Err: errors.New("no answer in time")}
}

// ask has one voice speak, and notes whether it could.
func (s *Service) ask(ctx context.Context, v Voice, words string) (llm.Spoken, error) {
	said, err := s.client.Speak(ctx, v.target(), words)
	if err == nil {
		s.Models.Outages.Worked(v.target())
	} else if e, ok := errors.AsType[*llm.Error](err); ok && e.Elsewhere() {
		s.Models.Outages.Failed(v.target(), e)
	}
	return said, err
}

// Speech is something that was said aloud.
type Speech struct {
	// File is kept until a message needs it, as events.Take wants it.
	File   uuid.UUID
	Length time.Duration
}

// Speak has an agent say something with the first of its voices that can. The next is taken
// only when one failed for what may be its own. Without any speech, problem says why: a
// kind of internal/llm's or one of the constants above. An error only means that ctx has
// ended, or is the core's own.
func (s *Service) Speak(ctx context.Context, agent uuid.UUID, words string) (out Speech, problem string, err error) {
	list, err := s.Of(ctx, agent)
	if err != nil {
		return out, "", err
	}
	line := s.line(list)
	if len(line) == 0 {
		return out, ProblemNone, nil
	}
	limited, cancel := context.WithTimeout(ctx, s.Within)
	defer cancel()
	for i, v := range line {
		if i > 0 && limited.Err() != nil {
			break
		}
		if i > 0 && s.sameTrouble(v, line[:i]) {
			continue
		}
		ogg, length, failed := s.make(limited, agent, v, words, len(line)-i)
		if ctx.Err() != nil {
			return out, "", ctx.Err()
		}
		if failed == nil {
			file, err := s.Files.Take(limited, "voice.ogg", int64(len(ogg)), bytes.NewReader(ogg))
			if ctx.Err() != nil {
				return out, "", ctx.Err()
			}
			if err != nil {
				s.Log.Error("keep what an agent said aloud", "agent", agent, "err", err)
				return out, ProblemKept, nil
			}
			return Speech{File: file.ID, Length: length}, "", nil
		}
		e, ok := errors.AsType[*llm.Error](failed)
		if !ok {
			return out, "", failed
		}
		s.Log.Warn("a voice did not speak", "agent", agent, "provider", v.Provider, "kind", e.Kind, "status", e.Status, "code", e.Code, "request", e.RequestID)
		now := string(e.Kind)
		switch {
		case e.Code == llm.CodeTooLong:
			now = ProblemLong
		case errors.Is(e.Err, context.DeadlineExceeded):
			now = ProblemLate
		}
		// That of the first one is what there is to do something about.
		problem = cmp.Or(problem, now)
		if !e.Elsewhere() {
			return out, now, nil
		}
	}
	return out, problem, nil
}

// line are the voices to ask, in their order: those that are connected and not known to be
// in trouble. When all are, each is asked all the same.
func (s *Service) line(list []Voice) []Voice {
	list = slices.DeleteFunc(slices.Clone(list), func(v Voice) bool { return !v.Connected })
	well := slices.DeleteFunc(slices.Clone(list), func(v Voice) bool { _, down := s.Models.Outages.Of(v.target()); return down })
	if len(well) == 0 {
		return list
	}
	return well
}

// sameTrouble reports whether a voice need not be asked, since what kept one of those before
// it from speaking is the same with all of the provider's.
func (s *Service) sameTrouble(v Voice, before []Voice) bool {
	trouble, is := s.Models.Outages.Of(v.target())
	return is && trouble.Model == "" && slices.ContainsFunc(before, func(o Voice) bool { return o.Provider == v.Provider })
}

// make has one of an agent's voices say something and turns that into Opus. Each of several has
// an even part of the time that is left, so that one that never answers leaves some for the
// others. An error is an *llm.Error where it is about the voice.
func (s *Service) make(ctx context.Context, agent uuid.UUID, v Voice, words string, left int) ([]byte, time.Duration, error) {
	until, _ := ctx.Deadline()
	part, cancel := context.WithTimeout(ctx, time.Until(until)/time.Duration(left)) //nolint:forbidigo // of a deadline
	defer cancel()
	said, err := calls.Do(part, calls.Store{Pool: s.Pool, Clock: s.Clock, Log: s.Log}, calls.Call{Agent: agent, Purpose: calls.Speak, Model: v.target().Speaker()},
		func() (llm.Spoken, calls.Outcome, error) {
			said, err := s.ask(part, v, words)
			return said, calls.Outcome{Usage: said.Usage}, err
		})
	if errors.Is(err, context.DeadlineExceeded) {
		e := &llm.Error{Kind: llm.KindUnavailable, Provider: v.Provider, Err: err}
		s.Models.Outages.Failed(v.target(), e)
		return nil, 0, e
	}
	if err != nil {
		return nil, 0, err
	}
	ogg, length, err := opus.Encode(ctx, said.Sound)
	switch {
	case errors.Is(err, opus.ErrSound), err == nil && length <= 0:
		return nil, 0, &llm.Error{Kind: llm.KindUnavailable, Provider: v.Provider, Err: opus.ErrSound}
	case errors.Is(err, context.DeadlineExceeded):
		return nil, 0, &llm.Error{Kind: llm.KindUnavailable, Provider: v.Provider, Err: err}
	}
	return ogg, length, err
}

var (
	// fence begins a block of code, and under is the line below the head of a table.
	fence = regexp.MustCompile("(?m)^[ \t>]*(```|~~~)")
	under = regexp.MustCompile(`(?m)^[ \t>]*\|?[ \t]*:?-+:?[ \t]*(\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*$`)
)

// Unreadable reports whether a text has a table or a block of code in it, which nobody can
// read aloud.
func Unreadable(text string) bool {
	return fence.MatchString(text) || slices.ContainsFunc(under.FindAllString(text, -1), func(l string) bool { return strings.Contains(l, "|") })
}
