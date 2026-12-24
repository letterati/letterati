package presence

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/db/dbq"
)

const (
	// apart is how long after a sound there is no other: what comes close together
	// is heard once.
	apart = 10 * time.Second
	// readingAlong is how long after they last did something the user is taken to
	// look at the conversation before them. Later they may well wait for an answer
	// with their eyes elsewhere.
	readingAlong = time.Minute
	// longestSleep is how long it sleeps at most, in case a ring got lost with the
	// database.
	longestSleep = 30 * time.Second
)

// Sound is the last one that was asked for.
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
	h := &heard{asked: map[uuid.UUID]bool{}}
	for ctx.Err() == nil {
		ring := s.Bell.Next()
		if err := s.listen(ctx, h); err != nil && ctx.Err() == nil {
			s.Log.Error("look for what is new for the user", "err", err)
		}
		select {
		case <-ctx.Done():
		case <-ring:
		case <-s.Clock.After(longestSleep):
		}
	}
}

// heard is what there was when it last listened.
type heard struct {
	began bool
	last  int64
	// asked are the requests of coding agents that waited for the user.
	asked map[uuid.UUID]bool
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
	var in []uuid.UUID
	if h.began && last > h.last {
		if in, err = q.SpokenToUser(ctx, dbq.SpokenToUserParams{After: h.last, Upto: last}); err != nil {
			return fmt.Errorf("what was said to the user: %w", err)
		}
	}
	asked := make(map[uuid.UUID]bool, len(waiting))
	for _, r := range waiting {
		if asked[r.ID] = true; h.began && !h.asked[r.ID] {
			in = append(in, r.ConversationID)
		}
	}
	*h = heard{began: true, last: last, asked: asked}
	for _, conversation := range in {
		s.ring(conversation)
	}
	return nil
}

// ring has one page make a sound for something in a conversation: the one the
// user did something at last, of those that can. There is none when they are at
// no page, or have that conversation before them.
func (s *Service) ring(conversation uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, there := s.Clock.Now(), s.present()
	for _, p := range there {
		if p.Reading == conversation && now.Sub(p.used) < readingAlong {
			return
		}
	}
	there = slices.DeleteFunc(there, func(p page) bool { return !p.Sounds })
	if len(there) == 0 || !s.sounded.IsZero() && now.Sub(s.sounded) < apart {
		return
	}
	by := slices.MaxFunc(there, func(a, b page) int { return a.used.Compare(b.used) })
	s.sound, s.sounded = Sound{Number: s.sound.Number + 1, Page: by.Page}, now
	s.Bell.Ring()
}
