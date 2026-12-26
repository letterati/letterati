package im

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/rooms"
)

// lastRename is how often a platform is asked at most that does not want a name. The
// user may have changed it there themselves, which shows when it is asked, or have
// done something about what was in the way.
const lastRename = time.Hour

// rename keeps an account called as its agent is, from when it is connected on. It
// goes on until ctx ends, or the account is gone.
func (s *Service) rename(ctx context.Context, log *slog.Logger, adapter Adapter, r dbq.ImAccount, c Connection) {
	tried, wait, due := "", firstTry, time.Time{}
	for ctx.Err() == nil {
		ring, now := s.Bell.Next(), s.Clock.Now()
		is, err := dbq.New(s.Pool).IMAccountName(ctx, r.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return
		}
		sleep := longestSleep
		switch {
		case err != nil:
			if ctx.Err() == nil {
				log.Error("look what a messaging account is to be called", "err", err)
			}
		case is.Name == is.Agent:
			tried = ""
			if is.NameProblem != nil { // of a name that the agent has no more
				s.named(ctx, log, r, is.Agent)
			}
		case is.Agent != tried || !due.After(now):
			if is.Agent != tried {
				tried, wait = is.Agent, firstTry
			}
			a := adapter.Rename(ctx, c, is.Agent)
			if ctx.Err() != nil {
				return
			}
			if a.Outcome == Sent {
				s.named(ctx, log, r, is.Agent) // which rings, so that it is seen to be so
			} else {
				log.Warn("a messaging account could not be renamed", "said", a.Detail)
			}
			if a.Outcome == Refused {
				wait = lastRename
			}
			// Trouble that passes is not worth a word, but this has lasted for an hour.
			if a.Outcome == Refused || a.Detail != "" || wait == lastRename {
				s.unnamed(ctx, log, r, a.Detail)
			}
			due = s.Clock.Now().Add(max(wait, a.After))
			wait = min(2*wait, lastRename)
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

// named writes down that an account is called so now.
func (s *Service) named(ctx context.Context, log *slog.Logger, r dbq.ImAccount, name string) {
	n, err := dbq.New(s.Pool).SetIMName(ctx, dbq.SetIMNameParams{ID: r.ID, Credential: r.Credential, Name: name})
	s.wrote(ctx, log, n, err)
}

// unnamed writes down that the platform did not want its agent's name for it.
func (s *Service) unnamed(ctx context.Context, log *slog.Logger, r dbq.ImAccount, detail string) {
	n, err := dbq.New(s.Pool).SetIMNameProblem(ctx, dbq.SetIMNameProblemParams{ID: r.ID, Credential: r.Credential, Problem: rooms.Plain(detail, maxDetail)})
	s.wrote(ctx, log, n, err)
}

func (s *Service) wrote(ctx context.Context, log *slog.Logger, n int64, err error) {
	if err != nil && ctx.Err() == nil {
		log.Error("write down what a messaging account is called", "err", err)
	}
	if n > 0 {
		s.Changed()
	}
}
