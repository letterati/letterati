package presence

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/db/dbq"
)

const (
	// apart is how long after a sound there is no other: what comes close together
	// is heard once.
	apart = 10 * time.Second
	// goesOn is how long after its last subagent ended a coding agent still counts as
	// being at work: it begins another turn with what that reported.
	goesOn = 3 * time.Second
	// longestSleep is how long it sleeps at most, in case a ring got lost with the
	// database.
	longestSleep = 30 * time.Second
)

// Sound is the last one that was asked for a message.
type Sound struct {
	// Number is another one for each sound; 0 when there was none yet.
	Number int64
	// Page is the only one that makes it.
	Page uuid.UUID
}

// Sound returns the last one. Whoever knew another before has a new one.
func (s *Service) Sound() Sound {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sound
}

// Run listens for what is new for the user until ctx ends. What was there before
// it began makes no sound any more.
func (s *Service) Run(ctx context.Context) {
	h := &heard{}
	for ctx.Err() == nil {
		ring := s.Bell.Next()
		if err := s.listen(ctx, h); err != nil && ctx.Err() == nil {
			s.Log.Error("look for what is new for the user", "err", err)
		}
		sleep := longestSleep
		if !h.again.IsZero() {
			sleep = min(sleep, h.again.Sub(s.Clock.Now()))
		}
		select {
		case <-ctx.Done():
		case <-ring:
		case <-s.Clock.After(sleep):
		}
	}
}

// heard is what there was when it last listened.
type heard struct {
	began bool
	last  int64
	// asked are the requests of coding agents that waited for the user.
	asked map[uuid.UUID]bool
	// coding is what is over of the coding agents.
	coding map[uuid.UUID]over
	// again is when to listen again at the latest; zero when there is no such time.
	again time.Time
}

// over is the last turn of a coding agent that is known to be over, with all that
// belongs to it, and the last thing the user said for which none could begin.
type over struct {
	turn    uuid.UUID
	unbegun int64
}

func (s *Service) listen(ctx context.Context, h *heard) error {
	q := dbq.New(s.Pool)
	last, err := q.LastEvent(ctx)
	if err != nil {
		return fmt.Errorf("the last event: %w", err)
	}
	waiting, err := q.AskedOfUser(ctx)
	if err != nil {
		return fmt.Errorf("what waits for the user: %w", err)
	}
	work, err := q.CodingWork(ctx)
	if err != nil {
		return fmt.Errorf("how it stands with the coding agents: %w", err)
	}
	var told int64
	if h.began && last > h.last {
		if told, err = q.CountToldUser(ctx, dbq.CountToldUserParams{After: h.last, Upto: last}); err != nil {
			return fmt.Errorf("what was said to the user: %w", err)
		}
	}
	now := heard{began: true, last: last, asked: make(map[uuid.UUID]bool, len(waiting)), coding: make(map[uuid.UUID]over, len(work))}
	var done, needs bool
	for _, id := range waiting {
		now.asked[id] = true
		needs = needs || h.began && !h.asked[id]
	}
	for _, c := range work {
		was := h.coding[c.ID]
		is := over{turn: c.TurnID, unbegun: max(was.unbegun, c.UnbegunEventID)}
		until, rests := s.rests(c)
		switch {
		case !rests:
			is.turn = was.turn
			if !until.IsZero() && (now.again.IsZero() || until.Before(now.again)) {
				now.again = until
			}
		case is.turn != was.turn && h.began && !c.Archived && c.AskedByUser:
			d, n := outcome(c)
			done, needs = done || d, needs || n
		}
		needs = needs || h.began && !c.Archived && is.unbegun > was.unbegun
		now.coding[c.ID] = is
	}
	*h = now
	if told > 0 {
		s.ring()
	}
	if done || needs {
		s.offer(needs)
	}
	return nil
}

// rests says whether the last turn of a coding agent is over with all that belongs
// to it. If that only takes a while longer, it says until when.
func (s *Service) rests(c dbq.CodingWorkRow) (until time.Time, rests bool) {
	switch {
	case c.TurnState == string(driver.Running):
		return time.Time{}, false
	case c.TurnState == string(driver.Failed):
		return time.Time{}, true
	case c.AtWork:
		return time.Time{}, false
	}
	if until = c.SubagentEndedAt.Add(goesOn); c.SubagentEndedAt.After(c.TurnEndedAt) && s.Clock.Now().Before(until) {
		return until, false
	}
	return time.Time{}, true
}

// outcome is what the user is to hear of a turn that is over: that it is done, or
// that it needs them. What they stopped themselves they know of, and a subagent that
// failed is for the coding agent to deal with.
func outcome(c dbq.CodingWorkRow) (done, needs bool) {
	last := c.TurnState
	if last == string(driver.Done) && c.SubagentEndedAt.After(c.TurnEndedAt) {
		last = c.SubagentState
	}
	switch {
	case last == string(driver.Stopped):
		return false, false
	case c.TurnState == string(driver.Failed), last == string(driver.Unanswered):
		return false, true
	}
	return true, false
}

// ring has one page make the sound of a message: the one the user did something at
// last, of those that can. There is none when they are at no page, or look at one:
// they see there that something came, whichever conversation it shows.
func (s *Service) ring() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, there := s.Clock.Now(), s.present()
	if slices.ContainsFunc(there, func(p page) bool { return p.Focused }) {
		return
	}
	there = slices.DeleteFunc(there, func(p page) bool { return !p.MessageSounds })
	if len(there) == 0 || !s.sounded.IsZero() && now.Sub(s.sounded) < apart {
		return
	}
	by := slices.MaxFunc(there, func(a, b page) int { return a.used.Compare(b.used) })
	s.sound, s.sounded = Sound{Number: s.sound.Number + 1, Page: by.Page}, now
	s.Bell.Ring()
}
