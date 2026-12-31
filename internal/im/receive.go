package im

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/notices"
	"github.com/letterati/letterati/internal/rooms"
)

const (
	// longestSleep is how long a loop sleeps at most, in case a ring got lost
	// with the database.
	longestSleep = 30 * time.Second
	// An account that does not receive tries again after firstTry, and then after
	// twice as long each time, until it has received for longer than lastTry. What
	// waits for somebody to decide elsewhere is asked about less often: some
	// platforms count each question.
	firstTry    = time.Second
	lastTry     = time.Minute
	lastDecided = 10 * time.Minute
	// awayAfter is for how long a platform has to be out of reach before that is
	// worth a word.
	awayAfter = 30 * time.Second
)

// errGone means that an account is not there any more, or has another credential
// now.
var errGone = errors.New("the account is gone")

// line is an account at work.
type line struct {
	sealed []byte
	stop   context.CancelFunc
	// done is closed once nothing is being sent any more.
	done chan struct{}
}

// Run lets every account receive and send until ctx ends, and then waits for what
// is being sent.
func (s *Service) Run(ctx context.Context) {
	lines := map[uuid.UUID]line{}
	defer func() {
		for _, l := range lines {
			l.stop()
			<-l.done
		}
	}()
	swept := false
	for ctx.Err() == nil {
		ring := s.Bell.Next()
		if !swept {
			err := dbq.New(s.Pool).ForsakenOutgoing(ctx, ReasonUnknown)
			swept = err == nil
		}
		rows, err := dbq.New(s.Pool).ListIMAccounts(ctx)
		if err == nil {
			for _, r := range rows {
				if r.SpokeAt != nil { // maybe to a core before this one
					s.Presence.Elsewhere(*r.SpokeAt)
				}
			}
			s.keep(ctx, lines, rows)
		} else if ctx.Err() == nil {
			s.Log.Error("look for messaging accounts", "err", err)
		}
		select {
		case <-ctx.Done():
		case <-ring:
		case <-s.Clock.After(longestSleep):
		}
	}
}

// keep starts and stops the lines, so that they are those of the accounts there
// are.
func (s *Service) keep(ctx context.Context, lines map[uuid.UUID]line, rows []dbq.ImAccount) {
	there := make(map[uuid.UUID]dbq.ImAccount, len(rows))
	for _, r := range rows {
		there[r.ID] = r
	}
	before := map[uuid.UUID]chan struct{}{}
	for id, l := range lines {
		if r, ok := there[id]; !ok || !bytes.Equal(r.Credential, l.sealed) {
			l.stop()
			before[id] = l.done
			delete(lines, id)
		}
	}
	for id, r := range there {
		adapter := s.Adapters[r.Platform]
		if _, ok := lines[id]; ok || adapter == nil {
			continue
		}
		ctx, stop := context.WithCancel(ctx)
		l := line{sealed: r.Credential, stop: stop, done: make(chan struct{})}
		lines[id] = l
		go func() {
			defer close(l.done)
			// Only one sends at a time, also when the credential changes.
			if b := before[id]; b != nil {
				<-b
			}
			s.work(ctx, adapter, r)
		}()
	}
}

// work is all that one account does.
func (s *Service) work(ctx context.Context, adapter Adapter, r dbq.ImAccount) {
	log := s.Log.With("platform", r.Platform, "account", r.Account)
	c := Connection{Account: r.Account}
	var err error
	if c.Credential, err = s.Vault.Open(sealedAs(r.Platform, r.Account), r.Credential); err != nil {
		// The key was lost: it has to be entered again.
		log.Warn("a messaging account's credential does not open", "err", err)
		s.trouble(ctx, log, r, &Trouble{Problem: ProblemRefused})
		return
	}
	var besides sync.WaitGroup
	besides.Go(func() { s.send(ctx, log, adapter, r, c) })
	besides.Go(func() { s.follow(ctx, log, r, s.names(adapter, r, c)) })
	besides.Go(func() { s.follow(ctx, log, r, s.avatars(adapter, r, c)) })
	besides.Go(func() { s.attend(ctx, log, adapter, r, c) })
	s.receive(ctx, log, adapter, r, c)
	besides.Wait()
}

// receive lets the adapter receive, again and again.
func (s *Service) receive(ctx context.Context, log *slog.Logger, adapter Adapter, r dbq.ImAccount, c Connection) {
	wait, since := firstTry, time.Time{}
	take := func(ctx context.Context, came []Incoming, cursor string) error {
		err := s.take(ctx, log, source{adapter, c, r}, came, cursor)
		if err == nil {
			since = time.Time{}
		}
		return err
	}
	for ctx.Err() == nil {
		began := s.Clock.Now()
		now, err := dbq.New(s.Pool).IMAccount(ctx, r.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return
		}
		if err == nil {
			c.Cursor = now.Cursor
			err = adapter.Receive(ctx, c, take)
		}
		if ctx.Err() != nil || errors.Is(err, errGone) {
			return
		}
		if s.Clock.Now().Sub(began) > lastTry {
			wait = firstTry
		}
		if since.IsZero() {
			since = s.Clock.Now()
		}
		log.Warn("a messaging account does not receive", "err", err)
		t, known := errors.AsType[*Trouble](err)
		if !known && s.Clock.Now().Sub(since) >= awayAfter {
			t = &Trouble{Problem: ProblemAway}
		}
		if t != nil {
			s.trouble(ctx, log, r, t)
		}
		longest := lastTry
		if t != nil && (t.Problem == ProblemUnapproved || t.Problem == ProblemDisabled) {
			longest = lastDecided
		}
		if clock.Sleep(ctx, s.Clock, min(wait, longest)) != nil {
			return
		}
		wait = min(2*wait, longest)
	}
}

// trouble writes down why an account does not receive.
func (s *Service) trouble(ctx context.Context, log *slog.Logger, r dbq.ImAccount, t *Trouble) {
	n, err := dbq.New(s.Pool).SetIMProblem(ctx, dbq.SetIMProblemParams{
		ID: r.ID, Credential: r.Credential, Problem: t.Problem, Detail: rooms.Plain(t.Detail, maxDetail),
	})
	if err != nil && ctx.Err() == nil {
		log.Error("write down what is in the way of a messaging account", "err", err)
	}
	if n > 0 {
		s.Changed()
	}
}

// taken is a message and what became of its files.
type taken struct {
	Incoming
	files []uuid.UUID
	// named are the names of those that were not fetched, of somebody who is not the
	// user, or the stickers that nobody can see.
	named []events.NamedFile
	// stickers are what some of the files are, and emoji the pictures of the custom emoji.
	stickers map[uuid.UUID]events.Sticker
	emoji    []events.File
	// voice is what became of a voice message, as events.File has it, and written what
	// was written below it: Text has what was said as well then.
	voice, written string
	// instead is what the user is told when they did not get here: then nothing of
	// the message does.
	instead string
}

// take takes in what came to an account, and how far the adapter is. Files, and the
// pictures of custom emoji that are new, are fetched before the message or the reaction that
// has them is written down. What came before that does not wait for them: were it given
// again, it would count once.
func (s *Service) take(ctx context.Context, log *slog.Logger, from source, came []Incoming, cursor string) error {
	var ready []taken
	r := from.r
	for _, m := range came {
		if m.Edited != "" {
			one, err := s.editedWith(ctx, log, from, m)
			if err != nil {
				return err
			}
			if err := s.record(ctx, log, r, append(ready, one), ""); err != nil {
				return err
			}
			ready = nil
			continue
		}
		if m.Reacted == nil && len(m.Files) == 0 && len(events.EmojiIDs(m.Text)) == 0 {
			ready = append(ready, taken{Incoming: m})
			continue
		}
		if err := s.record(ctx, log, r, ready, ""); err != nil {
			return err
		}
		ready = nil
		if m.Reacted != nil {
			one, err := s.reactedWith(ctx, log, from, m)
			if err != nil {
				return err
			}
			ready = append(ready, one)
			continue
		}
		one, wanted, err := s.fetch(ctx, log, from, m)
		if err != nil {
			return err
		}
		if wanted {
			ready = append(ready, one)
		}
	}
	return s.record(ctx, log, r, ready, cursor)
}

// record writes down what was taken.
func (s *Service) record(ctx context.Context, log *slog.Logger, r dbq.ImAccount, came []taken, cursor string) error {
	if len(came) == 0 {
		// Mostly there is nothing to write, and nobody to wake for that.
		now, err := dbq.New(s.Pool).IMAccount(ctx, r.ID)
		if err == nil && bytes.Equal(now.Credential, r.Credential) && (cursor == "" || now.Cursor == cursor) && now.Problem == "" {
			return nil
		}
	}
	return s.write(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		now, err := q.IMAccount(ctx, r.ID)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !bytes.Equal(now.Credential, r.Credential) {
			return errGone
		}
		if err != nil {
			return err
		}
		if now.Problem != "" {
			if _, err := q.SetIMProblem(ctx, dbq.SetIMProblemParams{ID: r.ID, Credential: r.Credential}); err != nil {
				return err
			}
			if err := q.HurryOutgoing(ctx, dbq.HurryOutgoingParams{AccountID: r.ID, Now: s.Clock.Now()}); err != nil {
				return err
			}
		}
		for _, m := range came {
			err := s.hear(ctx, tx, q, now, m)
			if errors.Is(err, rooms.ErrInvalid) || errors.Is(err, rooms.ErrNobody) {
				// It would be in the way for ever.
				log.Warn("a message from a platform was passed over", "err", err)
			} else if err != nil {
				return fmt.Errorf("take in a message: %w", err)
			}
			// It may have been the one that paired somebody.
			if now, err = q.IMAccount(ctx, r.ID); err != nil {
				return err
			}
		}
		if cursor == "" || now.Cursor == cursor {
			return nil
		}
		return q.SetIMCursor(ctx, dbq.SetIMCursorParams{ID: r.ID, Cursor: cursor})
	})
}

// keyOf makes a message count once.
func keyOf(r dbq.ImAccount, id string) string { return "im:" + r.Platform + ":" + r.Account + ":" + id }

// hear takes in one message. The user is heard in the main conversation, and others
// in private chats of their own, and all of them in groups. Only the user is answered, and
// whoever opens a link that was made here: anybody can write to a bot.
func (s *Service) hear(ctx context.Context, tx pgx.Tx, q *dbq.Queries, r dbq.ImAccount, m taken) error {
	if m.Reacted != nil {
		return s.reacted(ctx, tx, q, r, m)
	}
	if m.Edited != "" {
		return s.edited(ctx, tx, q, r, m)
	}
	if m.In != nil {
		return s.hearInGroup(ctx, tx, q, r, m)
	}
	key, now := keyOf(r, m.ID), s.Clock.Now()
	if m.Secret != "" {
		l, err := q.GetIMPairingLink(ctx, dbq.GetIMPairingLinkParams{SecretHash: hashed(m.Secret), AccountID: r.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		say := sayPaired
		if l.UsedAt != nil || !l.ExpiresAt.After(now) {
			if l.UsedAt != nil && r.PeerID != nil && *r.PeerID != m.From.ID {
				return nil // the user has handed it on
			}
			say = sayLinkOver
		} else {
			if err := q.UseIMPairingLink(ctx, dbq.UseIMPairingLinkParams{SecretHash: l.SecretHash, Now: now}); err != nil {
				return err
			}
			if err := s.pair(ctx, tx, q, r, m.From); err != nil {
				return err
			}
		}
		return s.tell(ctx, q, r, key, &m.From.ID, say)
	}
	if r.PeerID == nil {
		return nil // it may be the user, who has yet to show it
	}
	if *r.PeerID != m.From.ID {
		return s.hearExternal(ctx, tx, q, r, m)
	}
	a, err := q.AgentOnIM(ctx, r.AgentID)
	if err != nil {
		return err
	}
	if a.GoodbyeAt != nil {
		// Nothing gets to the agent any more, nor is it kept: it is said once in all
		// that time, however much they write.
		if err := s.tell(ctx, q, r, fmt.Sprintf("im:parted:%s:%d", r.ID, a.GoodbyeAt.UnixMicro()), nil, sayParted); err != nil {
			return err
		}
		return s.spoke(ctx, q, r, m)
	}
	if m.Other {
		if m.Group != "" {
			key = keyOf(r, "group:"+m.Group)
		}
		return s.tell(ctx, q, r, key, &m.From.ID, sayOther)
	}
	if m.instead != "" {
		sent, err := s.say(ctx, q, r, key, &m.From.ID, m.instead)
		if err == nil && sent.ID != 0 {
			s.Notices.PostIn(ctx, tx, notices.Notice{Kind: notices.File, Agent: r.AgentID, Details: notices.Details{What: unsaved[m.instead], Platform: sent.Platform}, Sent: sent})
		}
		return err
	}
	home, err := q.MainConversation(ctx, r.AgentID)
	if err != nil {
		return err
	}
	via := s.via(r)
	reply, err := repliedTo(ctx, q, r, m)
	if err != nil {
		return err
	}
	if err := rooms.Say(ctx, tx, rooms.Said{Conversation: home, Text: m.Text, Files: m.files, Named: m.named, Stickers: m.stickers, Emoji: m.emoji, Via: &via, Request: key, At: m.At, Voice: m.voice, ForwardedFrom: originOf(r, m.Forwarded), ReplyTo: reply}, now); err != nil {
		return err
	}
	if a.DormantSince != nil {
		// Once too: nobody answers until the agent goes on.
		if err := s.tell(ctx, q, r, fmt.Sprintf("im:paused:%s:%d", r.ID, a.DormantSince.UnixMicro()), nil, sayPaused); err != nil {
			return err
		}
	}
	return s.spoke(ctx, q, r, m)
}

// unsaved is why a file did not get here, by what the user is told.
var unsaved = map[string]string{sayTooBig: notices.PlatformLimit, sayTooBigHere: notices.OwnLimit, sayLost: notices.NotFetched}

// spoke says where the user was when they wrote something.
func (s *Service) spoke(ctx context.Context, q *dbq.Queries, r dbq.ImAccount, m taken) error {
	// Not when it came: it may have waited for the core to run again, or have been
	// heard before, and the user may be at the web by now.
	now := s.Clock.Now()
	if m.At.Before(now) {
		now = m.At
	}
	s.Presence.Elsewhere(now)
	return q.SetIMSpoke(ctx, dbq.SetIMSpokeParams{ID: r.ID, At: now})
}

// maxOrigin is how many characters are kept of what somebody is called whose message
// was forwarded.
const maxOrigin = 80

// originOf is where a forwarded message was first, as the conversation has it: whether
// it was one of the two who talk there is told by the accounts, never by the names,
// which anybody can choose.
func originOf(r dbq.ImAccount, o *Origin) *events.Origin {
	if o == nil {
		return nil
	}
	out := &events.Origin{Kind: o.Kind, Name: rooms.Plain(o.Name, maxOrigin), Handle: rooms.Plain(o.Handle, maxOrigin), Signature: rooms.Plain(o.Signature, maxOrigin)}
	switch {
	case o.Account == "":
	case o.Account == r.Account:
		out.By = events.OriginAgent
	case r.PeerID != nil && o.Account == *r.PeerID:
		out.By = events.OriginUser
	}
	return out
}

// repliedTo is the message that one is a reply to: one of the conversation, or something
// that Letterati said there, or else as the platform tells of it.
func repliedTo(ctx context.Context, q *dbq.Queries, r dbq.ImAccount, m taken) (*rooms.ReplyTo, error) {
	to := m.ReplyTo
	if to == nil {
		return nil, nil
	}
	out := &rooms.ReplyTo{Text: to.Text, Own: to.Own, ForwardedFrom: originOf(r, to.Forwarded)}
	known, err := q.FromPlatform(ctx, dbq.FromPlatformParams{Key: keyOf(r, ""), ID: to.ID, AccountID: r.ID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// The account may have been another one of Letterati's when that was sent.
		if text, ok := strings.CutPrefix(to.Text, "Letterati\n"); ok && !to.Own {
			out.Text, out.System = text, true
		}
	case err != nil:
		return nil, fmt.Errorf("what message is replied to: %w", err)
	case known.EventID == 0:
		out.Text, out.System = known.Text, true
	default:
		out.Event = known.EventID
	}
	if to.Part != "" {
		out.Text, out.Part = to.Part, true
	}
	return out, nil
}
