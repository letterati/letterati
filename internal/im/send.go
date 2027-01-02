package im

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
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
	// What cannot be sent now is tried again after firstWait, and then after twice
	// as long each time, until giveUp after it was said.
	firstWait = 2 * time.Second
	lastWait  = 10 * time.Minute
	giveUp    = 24 * time.Hour
	// maxStart is how much of what did not arrive an agent is told.
	maxStart = 80
)

// Route is where something goes that an agent says in its main conversation,
// besides the web.
type Route struct {
	// Via is the platform it is sent to; nil when it stays on the web.
	Via *events.Via
	// Why says why it stays there: one of the constants below, or empty when the
	// agent has no account anywhere and there is nothing to tell.
	Why string
	// Platform is what the platform is called that this is about.
	Platform string
	// Away says that it is sent since the user is not at the web, and not because
	// they spoke there.
	Away bool
	// Stuck says that the platform does not let the account in now.
	Stuck bool

	account, agent uuid.UUID
	// peer is whom it is to; nil for the user. With group it is a group, topic the one of
	// its topics that it goes to, and named are what those agents are called whom it is for.
	peer  *string
	group bool
	topic string
	named []string
}

const (
	// WhyWeb means that the user is at the web now, and WhyAsked that they said there what
	// this answers.
	WhyWeb   = "web"
	WhyAsked = "asked"
	// WhyUnpaired means that the user has not shown who they are there, and
	// WhyDisconnected that the agent has no account there any more.
	WhyUnpaired     = "unpaired"
	WhyDisconnected = "disconnected"
)

// Route decides where something goes that a member says now, in the transaction
// that says it: so it is decided once, and what is said goes there whatever
// happens after that. It goes where the latest came from that the user said and
// this wake is about: what they said on the web is answered there alone, whether or not
// they are still there. Where nothing they said is behind it, it goes to a platform only
// while they are not at the web: to the one they chose for that, or else to the one they
// spoke on last, or were paired on last.
func (s *Service) Route(ctx context.Context, tx pgx.Tx, agent, member uuid.UUID) (Route, error) {
	q := dbq.New(tx)
	// Nobody disconnects it until the words are written.
	if err := q.LockInstallation(ctx); err != nil {
		return Route{}, err
	}
	r, _, err := s.route(ctx, q, agent, member)
	return r, err
}

// Settle waits, right after a start of the core, until Route can tell whether the
// user is at the web, if it has to. It is not to be called in a transaction.
func (s *Service) Settle(ctx context.Context, agent, member uuid.UUID) error {
	if s.Presence.Known() {
		return nil
	}
	if _, asks, err := s.route(ctx, dbq.New(s.Pool), agent, member); err != nil || !asks {
		return err
	}
	return s.Presence.Wait(ctx)
}

// route also returns whether that depends on where the user is.
func (s *Service) route(ctx context.Context, q *dbq.Queries, agent, member uuid.UUID) (r Route, asks bool, err error) {
	from, err := q.UserSpokeFrom(ctx, member)
	spoke := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Route{}, false, fmt.Errorf("where the user spoke: %w", err)
	}
	rows, err := s.accounts(ctx, q, agent)
	if err != nil {
		return Route{}, false, err
	}
	if from.Platform == "" {
		switch {
		case len(rows) == 0:
			return Route{}, false, nil
		case spoke:
			return Route{Why: WhyAsked}, false, nil
		case s.Presence.Present():
			return Route{Why: WhyWeb}, true, nil
		}
		to, err := chosen(ctx, q, agent, rows)
		if err != nil {
			return Route{}, false, err
		}
		from.Platform, asks = to.Platform, to.PeerID != nil
	}
	for _, a := range rows {
		if a.Platform != from.Platform {
			continue
		}
		via := s.via(a)
		if a.PeerID == nil {
			return Route{Why: WhyUnpaired, Platform: via.Name}, false, nil
		}
		return Route{Via: &via, Platform: via.Name, Away: asks, Stuck: a.Problem != "", account: a.ID, agent: agent}, asks, nil
	}
	return Route{Why: WhyDisconnected, Platform: from.Name}, false, nil
}

// chosen is which of an agent's accounts writes to the user of its own accord. rows are
// all it has, of which there is one at least.
func chosen(ctx context.Context, q *dbq.Queries, agent uuid.UUID, rows []dbq.ImAccount) (dbq.ImAccount, error) {
	platform, err := q.IMPlatformOf(ctx, agent)
	if err != nil {
		return dbq.ImAccount{}, fmt.Errorf("where agent %s is to write: %w", agent, err)
	}
	if i := slices.IndexFunc(rows, func(a dbq.ImAccount) bool { return a.Platform == platform && a.PeerID != nil }); i >= 0 {
		return rows[i], nil
	}
	// The one they spoke on last comes first.
	return rows[0], nil
}

// CanReply reports whether a message is where something goes that an agent says now, so
// that it can be said as a reply to that. Everything is on the web.
func (s *Service) CanReply(ctx context.Context, tx pgx.Tx, to Route, event int64) (bool, error) {
	if to.Via == nil {
		return true, nil
	}
	r, err := dbq.New(tx).IMAccount(ctx, to.account)
	if err != nil {
		return false, fmt.Errorf("read account %s: %w", to.account, err)
	}
	if to.group {
		_, there, err := onGroupPlatform(ctx, dbq.New(tx), r, *to.peer, event)
		return there, err
	}
	_, there, err := onPlatform(ctx, dbq.New(tx), r, event)
	return there, err
}

// onPlatform is what a platform calls a message; empty when it is yet to be sent.
func onPlatform(ctx context.Context, q *dbq.Queries, r dbq.ImAccount, event int64) (id string, there bool, err error) {
	id, err = q.OnPlatform(ctx, dbq.OnPlatformParams{Key: keyOf(r, ""), EventID: event, AccountID: r.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("where message %d is: %w", event, err)
	}
	return id, true, nil
}

// Queue writes down what is to be sent of what an agent said at once, in the
// transaction that says it. It returns the files that the platform does not take: they
// are on the web only. all are the messages, and events theirs. When one is a reply,
// whatever is sent first of it shows that, and all needs it up to the next that is one.
func (s *Service) Queue(ctx context.Context, tx pgx.Tx, to Route, all []rooms.Saying, said []int64) ([]events.File, error) {
	if to.Via == nil {
		return nil, nil
	}
	var left []events.File
	var reply, needs *int64
	add := func(o dbq.AddOutgoingParams) error {
		o.AccountID, o.PeerID, o.Topic, o.ReplyTo, o.NeedsID, o.Now = to.account, to.peer, to.topic, reply, needs, s.Clock.Now()
		id, err := dbq.New(tx).AddOutgoing(ctx, o)
		if err != nil {
			return fmt.Errorf("write down what is to be sent: %w", err)
		}
		if reply != nil && id != 0 {
			reply, needs = nil, &id
		}
		return nil
	}
	for i, one := range all {
		if one.ReplyTo != nil {
			reply, needs = &one.ReplyTo.Event, nil
		}
		text := ""
		if !one.Aloud { // of which only the recording goes there
			text = one.Text
			if to.peer == nil && !to.group { // nobody else is to learn where the user's rooms are
				var err error
				if text, err = s.addressed(ctx, dbq.New(tx), text); err != nil {
					return nil, err
				}
			}
			text = to.calling(events.EmojiByID(text, one.Emoji))
		}
		if text != "" {
			to.named = nil
		}
		some, err := s.queue(ctx, tx, to, said[i], text, one.Files, add)
		if err != nil {
			return nil, err
		}
		left = append(left, some...)
	}
	return left, nil
}

// queue is Queue for one message: its words, then its files, each by itself, and then a
// line of the core's that names those which the platform does not take.
func (s *Service) queue(ctx context.Context, tx pgx.Tx, to Route, event int64, text string, all []events.File, write func(dbq.AddOutgoingParams) error) ([]events.File, error) {
	q, limits := dbq.New(tx), s.Adapters[to.Via.Platform].Limits()
	add := func(key, text string, file *uuid.UUID) error {
		return write(dbq.AddOutgoingParams{EventID: &event, Key: key, Text: text, FileID: file})
	}
	if text != "" {
		for i, part := range Split(text, limits) {
			if err := add(fmt.Sprintf("event:%d:%d", event, i), part, nil); err != nil {
				return nil, err
			}
		}
	}
	var left []events.File
	for i, f := range all {
		if f.Sticker == nil && !limits.Takes(f) {
			left = append(left, f)
		} else if err := add(fmt.Sprintf("event:%d:file:%d", event, i), "", &f.ID); err != nil {
			return nil, err
		}
	}
	if len(left) == 0 {
		return nil, nil
	}
	a, err := q.AgentOnIM(ctx, to.agent)
	if err != nil {
		return nil, fmt.Errorf("whose files these are: %w", err)
	}
	return left, add(filesKey(event), filesLine(a.Language, a.Name, left, limits), nil)
}

// filesKey is that of the line which names files of something an agent said.
func filesKey(event int64) string { return fmt.Sprintf("event:%d:files", event) }

// tell writes down something the core says, once for a key; to nobody in
// particular for whoever is paired. It is no event, and no agent knows of it.
func (s *Service) tell(ctx context.Context, q *dbq.Queries, r dbq.ImAccount, key string, to *string, what string) error {
	_, err := s.say(ctx, q, r, key, to, what)
	return err
}

// say is tell, and returns what is sent; nothing when that was written down before.
func (s *Service) say(ctx context.Context, q *dbq.Queries, r dbq.ImAccount, key string, to *string, what string) (notices.Sent, error) {
	return s.sayOf(ctx, q, r, key, to, what, "")
}

// sayOf is say, of a group or a passkey by its name.
func (s *Service) sayOf(ctx context.Context, q *dbq.Queries, r dbq.ImAccount, key string, to *string, what, named string) (notices.Sent, error) {
	a, err := q.AgentOnIM(ctx, r.AgentID)
	if err != nil {
		return notices.Sent{}, err
	}
	id, err := q.AddOutgoing(ctx, dbq.AddOutgoingParams{AccountID: r.ID, Key: key, PeerID: to, Text: words(a.Language, what, a.Name, named), Now: s.Clock.Now()})
	if err != nil || id == 0 {
		return notices.Sent{}, err
	}
	return notices.Sent{ID: id, Platform: s.via(r).Name}, nil
}

// Trouble tells the user on the platform they spoke on that an agent cannot go
// on: on the web that is shown, and there they would wait in vain. kind is one
// of internal/llm's. It returns what is sent for that; nothing when there was nobody to
// tell.
func (s *Service) Trouble(ctx context.Context, tx pgx.Tx, agent, member uuid.UUID, kind string) (notices.Sent, error) {
	q := dbq.New(tx)
	from, err := q.UserSpokeFrom(ctx, member)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && from.Platform == "" {
		return notices.Sent{}, nil
	}
	if err != nil {
		return notices.Sent{}, err
	}
	r, err := s.find(ctx, q, agent, from.Platform)
	if errors.Is(err, ErrNone) || err == nil && r.PeerID == nil {
		return notices.Sent{}, nil
	}
	if err != nil {
		return notices.Sent{}, err
	}
	return s.say(ctx, q, r, "im:trouble:"+uuid.NewString(), nil, sayTrouble+kind)
}

// AsksForSecret tells the user on a platform that an agent asks them for something that no
// model may see, and where to enter it: not there, or the agent would read it. That is where
// they spoke that this wake is about, or, while they are at no page, where the agent writes
// of its own accord; they need not have asked for it on the web to have left since. names is
// what it is called. Via of what it returns is nil when nobody was told.
func (s *Service) AsksForSecret(ctx context.Context, tx pgx.Tx, agent, member, request uuid.UUID, names []string) (Route, error) {
	q := dbq.New(tx)
	// Nobody disconnects it until the words are written.
	if err := q.LockInstallation(ctx); err != nil {
		return Route{}, err
	}
	from, err := q.UserSpokeFrom(ctx, member)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Route{}, fmt.Errorf("where the user spoke: %w", err)
	}
	rows, err := s.accounts(ctx, q, agent)
	if err != nil || len(rows) == 0 || from.Platform == "" && s.Presence.Present() {
		return Route{}, err
	}
	to, err := chosen(ctx, q, agent, rows)
	if err != nil {
		return Route{}, err
	}
	if i := slices.IndexFunc(rows, func(a dbq.ImAccount) bool { return a.Platform == from.Platform }); i >= 0 {
		to = rows[i]
	}
	if to.PeerID == nil {
		return Route{}, nil
	}
	a, err := q.AgentOnIM(ctx, agent)
	if err != nil {
		return Route{}, err
	}
	what, where := sayToEnterWeb, ""
	if at := s.secretsAt(); at != "" {
		what, where = sayToEnter, "\n"+at+request.String()
	}
	text := words(a.Language, what, a.Name, strings.Join(names, words(a.Language, sayAnd, a.Name, ""))) + where
	if _, err := q.AddOutgoing(ctx, dbq.AddOutgoingParams{AccountID: to.ID, Key: "im:secret:" + request.String(), Text: text, Now: s.Clock.Now()}); err != nil {
		return Route{}, fmt.Errorf("write down what is to be sent: %w", err)
	}
	via := s.via(to)
	return Route{Via: &via, Platform: via.Name, Stuck: to.Problem != "", account: to.ID, agent: agent}, nil
}

// KeepsPassing tells the user that an agent has passed on between two of its conversations
// for long and does not stop, once for each time that this began. It is told wherever the
// user is, since no page of the front has it. It returns what is sent for that; nothing
// when that was done before, or when nobody is paired.
func (s *Service) KeepsPassing(ctx context.Context, tx pgx.Tx, agent uuid.UUID, between [2]uuid.UUID, since time.Time) (notices.Sent, error) {
	q := dbq.New(tx)
	rows, err := s.accounts(ctx, q, agent)
	if err != nil || len(rows) == 0 {
		return notices.Sent{}, err
	}
	r, err := chosen(ctx, q, agent, rows)
	if err != nil || r.PeerID == nil {
		return notices.Sent{}, err
	}
	slices.SortFunc(between[:], func(a, b uuid.UUID) int { return cmp.Compare(a.String(), b.String()) })
	return s.say(ctx, q, r, fmt.Sprintf("im:passing:%s:%s:%s:%d", agent, between[0], between[1], since.UnixMicro()), nil, sayToAndFro)
}

// PasskeyChanged tells the user that a passkey was added or deleted, on every platform
// where they are paired, by one agent's account on each. It returns what is sent for that
// where they spoke last; nothing when nobody is paired.
func (s *Service) PasskeyChanged(ctx context.Context, tx pgx.Tx, id uuid.UUID, name string, deleted bool) (notices.Sent, error) {
	q := dbq.New(tx)
	// Nobody disconnects one until the words are written.
	if err := q.LockInstallation(ctx); err != nil {
		return notices.Sent{}, err
	}
	rows, err := q.PairedIMAccounts(ctx)
	if err != nil {
		return notices.Sent{}, err
	}
	what := sayKeyAdded
	if deleted {
		what = sayKeyDeleted
	}
	var first notices.Sent
	for i, r := range rows {
		sent, err := s.sayOf(ctx, q, r, fmt.Sprintf("im:%s:%s:%s", what, id, r.Platform), nil, what, name)
		if err != nil {
			return notices.Sent{}, err
		}
		if i == 0 {
			first = sent
		}
	}
	return first, nil
}

// send sends what waits for an account, one after another.
func (s *Service) send(ctx context.Context, log *slog.Logger, adapter Adapter, r dbq.ImAccount, c Connection) {
	for ctx.Err() == nil {
		ring := s.Bell.Next()
		wait, err := s.next(ctx, adapter, r, c)
		if err != nil && ctx.Err() == nil {
			log.Error("send what waits for a messaging account", "err", err)
			wait = longestSleep
		}
		if wait <= 0 {
			continue
		}
		select {
		case <-ctx.Done():
		case <-ring:
		case <-s.Clock.After(min(wait, longestSleep)):
		}
	}
}

// next sends one message, and returns how long there is nothing more to do.
func (s *Service) next(ctx context.Context, adapter Adapter, r dbq.ImAccount, c Connection) (time.Duration, error) {
	q := dbq.New(s.Pool)
	row, err := q.NextOutgoing(ctx, r.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return longestSleep, nil
	}
	if err != nil {
		return 0, err
	}
	o := row.ImOutgoing
	now, repeat := s.Clock.Now(), adapter.Limits().Repeat
	var beside dbq.BesideReactionRow
	if o.Reaction != nil {
		// Done twice it is as done once, so whatever happened, it is just asked again.
		repeat = giveUp
		if beside, err = q.BesideReaction(ctx, o.ID); err != nil {
			return 0, err
		}
	}
	switch {
	case o.Reaction != nil && o.State == "waiting" && o.AskedAt == nil && beside.Replaced:
		return 0, s.end(ctx, r, o, Answer{Outcome: Refused, Reason: ReasonReplaced}, 0)
	case o.State == "sending":
		// Only this line sends for the account, so a core was killed meanwhile.
		return 0, s.end(ctx, r, o, Answer{}, repeat)
	case o.AskedAt != nil && now.Sub(*o.AskedAt) >= repeat:
		// It may have arrived, and the platform has forgotten by now.
		return 0, s.end(ctx, r, o, Answer{}, 0)
	case now.Sub(o.CreatedAt) >= giveUp:
		return 0, s.end(ctx, r, o, Answer{Outcome: Refused, Reason: ReasonLate}, 0)
	case o.DueAt.After(now):
		return o.DueAt.Sub(now), nil
	}
	m := Outgoing{Group: row.Grouped, Topic: o.Topic, Key: o.Key, Text: o.Text, System: o.EventID == nil || o.Key == filesKey(*o.EventID)}
	if o.PeerID == nil && !m.Group && !m.System && o.Text != "" {
		if m.Without, m.Doors, err = s.doors(ctx, q, r, o.Text); err != nil {
			return 0, err
		}
	}
	if m.System {
		if m.Without, m.Doors, err = s.entry(ctx, q, r, o.Text); err != nil {
			return 0, err
		}
	}
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	// Once it is said to be on its way, whether it arrives is worth waiting for,
	// even when the core stops or the account gets another credential. The adapter
	// does not take for ever, and sendFile knows what to do about a file.
	stopping := ctx.Done()
	ctx = context.WithoutCancel(ctx)
	to, err := q.BeginOutgoing(ctx, dbq.BeginOutgoingParams{ID: o.ID, Now: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	answer, reply, there := Answer{Outcome: Refused, Reason: ReasonUnpaired}, "", false
	if o.ReplyTo != nil {
		if row.Grouped {
			reply, there, err = onGroupPlatform(ctx, q, r, to, *o.ReplyTo)
		} else {
			reply, there, err = onPlatform(ctx, q, r, *o.ReplyTo)
		}
		if err != nil || o.Reaction != nil && there && reply == "" && to != "" {
			// In a group it may be another account that has yet to send the message.
			answer = Answer{Outcome: NotNow}
			to = ""
		} else if reply == "" && to != "" {
			// It did not arrive itself.
			answer.Reason, to = ReasonOriginal, ""
		}
	}
	m.To, m.ReplyTo = to, reply
	switch {
	case to != "" && o.Reaction != nil:
		answer = adapter.React(ctx, c, Reaction{To: to, Group: row.Grouped, Message: reply, Emoji: *o.Reaction, Had: beside.Had, Again: o.AskedAt != nil})
	case to != "" && o.FileID != nil:
		answer = s.sendFile(ctx, stopping, adapter, c, m, o)
	case to != "":
		answer = adapter.Send(ctx, c, m)
	}
	o.Tries++
	maybe := o.AskedAt != nil
	if o.AskedAt = cmp.Or(o.AskedAt, &now); answer.Outcome == NotNow && !maybe {
		o.AskedAt = nil
	}
	err = s.end(ctx, r, o, answer, repeat)
	for range 5 {
		if err == nil {
			break
		}
		// Forgotten, it would count as unknown.
		_ = clock.Sleep(ctx, s.Clock, firstTry)
		err = s.end(ctx, r, o, answer, repeat)
	}
	return 0, err
}

// end writes down what came of sending something. o.AskedAt says since when the
// platform may have it.
func (s *Service) end(ctx context.Context, r dbq.ImAccount, o dbq.ImOutgoing, a Answer, repeat time.Duration) error {
	return s.write(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		now := s.Clock.Now()
		if a.Outcome == NotNow || a.Outcome == Unknown && now.Sub(*o.AskedAt) < repeat {
			if o.PeerID != nil && o.EventID != nil {
				// The user may have shut them out while it was on its way, and it must not be
				// tried again then.
				shut, err := q.IsShutFor(ctx, *o.EventID)
				if err != nil {
					return err
				}
				if shut {
					e := dbq.EndOutgoingParams{ID: o.ID, State: "failed", Reason: ReasonShut}
					if o.AskedAt != nil {
						e.Reason = ReasonUnknown
					}
					return q.EndOutgoing(ctx, e)
				}
			}
			if a.Moved != "" && o.PeerID != nil && a.Moved != *o.PeerID {
				// It goes to the same group by the id that this has now, and so does what waits
				// behind it.
				if err := q.PutOffOutgoing(ctx, dbq.PutOffOutgoingParams{ID: o.ID, DueAt: now}); err != nil {
					return err
				}
				if err := rooms.MoveGroup(ctx, tx, s.via(r), *o.PeerID, rooms.Group{ID: a.Moved}, now); err != nil {
					return err
				}
				return q.MoveOutgoing(ctx, dbq.MoveOutgoingParams{Was: *o.PeerID, ChatID: a.Moved, Platform: r.Platform, Now: now})
			}
			wait := lastWait
			if o.Tries < 10 { // 2 s doubled nine times is more than ten minutes
				wait = min(wait, firstWait<<max(o.Tries-1, 0))
			}
			return q.PutOffOutgoing(ctx, dbq.PutOffOutgoingParams{ID: o.ID, DueAt: now.Add(max(wait, a.After)), Maybe: o.AskedAt != nil})
		}
		e := dbq.EndOutgoingParams{ID: o.ID, State: "sent", PlatformID: a.ID}
		if a.Outcome != Sent {
			e.State, e.Reason, e.Detail = "failed", ReasonUnknown, rooms.Plain(a.Detail, maxDetail)
			if a.Outcome == Refused {
				e.Reason = cmp.Or(a.Reason, ReasonRejected)
			}
		}
		if a.Outcome == Sent && a.Cursor != "" {
			if err := q.BeginIMCursor(ctx, dbq.BeginIMCursorParams{ID: r.ID, Cursor: a.Cursor}); err != nil {
				return err
			}
		}
		if err := q.EndOutgoing(ctx, e); err != nil || o.EventID == nil || e.Reason == ReasonReplaced {
			return err
		}
		if a.Outcome == Sent {
			return s.wentAstray(ctx, tx, q, r, o, a.Astray)
		}
		if o.Reaction != nil {
			return s.notReacted(ctx, tx, q, r, o, e)
		}
		about, key := events.IM{What: events.IMNotArrived, Via: s.via(r), Reason: e.Reason, Detail: e.Detail}, fmt.Sprint(*o.EventID)
		if o.ReplyTo != nil && a.Outcome == Refused {
			// The rest would stand there without what it is about.
			n, err := q.LeaveNeeding(ctx, dbq.LeaveNeedingParams{ID: o.ID, Reason: ReasonNeeds})
			if err != nil {
				return err
			}
			about.Rest = n > 0
		}
		if o.FileID == nil {
			// Once for each thing it said, however many parts that has.
			about.Text = rooms.Plain(events.WithoutTags(o.Text, nil), maxStart)
		} else {
			f, err := q.GetFile(ctx, *o.FileID)
			if err != nil {
				return err
			}
			about.File, key = f.Name, o.Key
			is, m, err := fileOf(ctx, q, o)
			switch {
			case err != nil:
				return err
			case is.Sticker != nil:
				about.File, about.Sticker = "", is.Sticker.Name
			case is.Voice != "":
				about.File, about.Aloud, about.Text = "", true, rooms.Plain(m.Text, maxStart)
			}
		}
		key = "im:" + events.IMNotArrived + ":" + key
		if o.PeerID != nil {
			return s.notThere(ctx, tx, q, *o.EventID, key, about)
		}
		return rooms.About(ctx, tx, r.AgentID, key, about, now)
	})
}

// Undelivered is something an agent said, words or a file, that is not, or not
// all, where it was sent to.
type Undelivered struct {
	Event int64
	// File is the name of the file that this is about; empty for the words, and for a voice
	// message, which Aloud says that it is.
	File  string
	Aloud bool
	// Reason is why; empty while it is still to be sent. Detail is what the
	// platform said.
	Reason, Detail string
}

// Undelivered are those in a conversation, the latest first.
func (s *Service) Undelivered(ctx context.Context, conversation uuid.UUID) ([]Undelivered, error) {
	rows, err := dbq.New(s.Pool).NotArrived(ctx, &conversation)
	if err != nil {
		return nil, fmt.Errorf("what did not arrive: %w", err)
	}
	out := make([]Undelivered, len(rows))
	for i, r := range rows {
		out[i] = Undelivered{Event: *r.EventID, File: r.File, Aloud: r.Aloud, Reason: r.Reason, Detail: r.Detail}
	}
	return out, nil
}
