package im

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
)

// lastFollow is how often a platform is asked at most that does not want a name or an
// avatar. The user may have changed it there themselves, or have done something about
// what was in the way.
const lastFollow = time.Hour

// maxAvatarWait is how long a platform has to take an avatar.
const maxAvatarWait = time.Minute

// followed is something of an account that is as its agent has it.
type followed struct {
	// what is it, for the log.
	what string
	// look returns what the agent has and what the platform was last known to have,
	// which are the same when there is nothing to do, and whether there is a problem
	// written down.
	look func(ctx context.Context, q *dbq.Queries) (wants, has string, problem bool, err error)
	// give gives the platform what the agent has.
	give func(ctx context.Context, wants string) Answer
	// given writes down that the platform has it, and refused that it did not want it.
	given   func(ctx context.Context, q *dbq.Queries, wants string) (int64, error)
	refused func(ctx context.Context, q *dbq.Queries, detail string) (int64, error)
}

// names keeps an account called as its agent is.
func (s *Service) names(adapter Adapter, r dbq.ImAccount, c Connection) followed {
	return followed{
		what: "name",
		look: func(ctx context.Context, q *dbq.Queries) (string, string, bool, error) {
			is, err := q.IMAccountName(ctx, r.ID)
			return is.Agent, is.Name, is.NameProblem != nil, err
		},
		give: func(ctx context.Context, name string) Answer { return adapter.Rename(ctx, c, name) },
		given: func(ctx context.Context, q *dbq.Queries, name string) (int64, error) {
			return q.SetIMName(ctx, dbq.SetIMNameParams{ID: r.ID, Credential: r.Credential, Name: name})
		},
		refused: func(ctx context.Context, q *dbq.Queries, detail string) (int64, error) {
			return q.SetIMNameProblem(ctx, dbq.SetIMNameProblemParams{ID: r.ID, Credential: r.Credential, Problem: detail})
		},
	}
}

// avatars gives an account the avatar of its agent. One that the user gave it on the
// platform stays while the agent has none, and otherwise until the agent has another.
func (s *Service) avatars(adapter Adapter, r dbq.ImAccount, c Connection) followed {
	return followed{
		what: "avatar",
		look: func(ctx context.Context, q *dbq.Queries) (string, string, bool, error) {
			is, err := q.IMAccountAvatar(ctx, r.ID)
			if err != nil || is.Agent == nil {
				return "", "", false, err
			}
			has := ""
			if is.Given != nil {
				has = is.Given.String()
			}
			return is.Agent.String(), has, is.AvatarProblem != nil, nil
		},
		give: func(ctx context.Context, file string) Answer {
			ctx, stop := context.WithTimeout(ctx, maxAvatarWait)
			defer stop()
			return s.giveAvatar(ctx, adapter, c, uuid.MustParse(file))
		},
		given: func(ctx context.Context, q *dbq.Queries, file string) (int64, error) {
			id := uuid.MustParse(file)
			return q.SetIMAvatar(ctx, dbq.SetIMAvatarParams{ID: r.ID, Credential: r.Credential, AvatarFileID: &id})
		},
		refused: func(ctx context.Context, q *dbq.Queries, detail string) (int64, error) {
			return q.SetIMAvatarProblem(ctx, dbq.SetIMAvatarProblemParams{ID: r.ID, Credential: r.Credential, Problem: detail})
		},
	}
}

func (s *Service) giveAvatar(ctx context.Context, adapter Adapter, c Connection, id uuid.UUID) Answer {
	f, err := s.Files.Get(ctx, id)
	if err != nil {
		if ctx.Err() == nil {
			s.Log.Error("read an avatar for a messaging account", "file", id, "err", err)
		}
		return Answer{Outcome: NotNow}
	}
	return adapter.SetAvatar(ctx, c, Upload{File: events.FileOf(f), Open: func(ctx context.Context) (io.ReadCloser, error) { return s.Files.Open(ctx, id) }})
}

// follow keeps something of an account as its agent has it, from when it is connected
// on. It goes on until ctx ends, or the account is gone. The platform is asked after
// the agent's change is written down, and what came of it is written down after that,
// so that a core killed in between asks again.
func (s *Service) follow(ctx context.Context, log *slog.Logger, r dbq.ImAccount, f followed) {
	tried, wait, due := "", firstTry, time.Time{}
	for ctx.Err() == nil {
		ring, now := s.Bell.Next(), s.Clock.Now()
		q := dbq.New(s.Pool)
		wants, has, problem, err := f.look(ctx, q)
		if errors.Is(err, pgx.ErrNoRows) {
			return
		}
		sleep := longestSleep
		switch {
		case err != nil:
			if ctx.Err() == nil {
				log.Error("look what a messaging account is to have", "what", f.what, "err", err)
			}
		case wants == has:
			tried = ""
			if problem { // of one that the agent has no more
				n, err := f.given(ctx, q, wants)
				s.wrote(ctx, log, f.what, n, err)
			}
		case wants != tried || !due.After(now):
			if wants != tried {
				tried, wait = wants, firstTry
			}
			a := f.give(ctx, wants)
			if ctx.Err() != nil {
				return
			}
			if a.Outcome == Sent {
				n, err := f.given(ctx, q, wants)
				s.wrote(ctx, log, f.what, n, err) // which rings, so that it is seen to be so
				if err == nil && n > 0 {
					tried = "" // that is over: should it be wanted again, it is not one more try
				}
			} else {
				log.Warn("a messaging account could not be changed", "what", f.what, "said", a.Detail)
			}
			if a.Outcome == Refused {
				wait = lastFollow
			}
			// Trouble that passes is not worth a word, but this has lasted for an hour.
			if a.Outcome == Refused || a.Detail != "" || wait == lastFollow {
				n, err := f.refused(ctx, q, rooms.Plain(a.Detail, maxDetail))
				s.wrote(ctx, log, f.what, n, err)
			}
			due = s.Clock.Now().Add(max(wait, a.After))
			wait = min(2*wait, lastFollow)
			sleep = min(sleep, due.Sub(s.Clock.Now()))
		default:
			sleep = min(sleep, due.Sub(now))
		}
		select {
		case <-ctx.Done():
		case <-ring:
		case <-s.Clock.After(sleep):
		}
	}
}

func (s *Service) wrote(ctx context.Context, log *slog.Logger, what string, n int64, err error) {
	if err != nil && ctx.Err() == nil {
		log.Error("write down what a messaging account has", "what", what, "err", err)
	}
	if n > 0 {
		s.Changed()
	}
}
