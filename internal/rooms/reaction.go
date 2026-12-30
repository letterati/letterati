package rooms

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/stickers"
)

// Whoever is in a conversation can put emoji on what was said there. That is an event each
// time, with all that this one has on the message from then on (events.Reaction), and it is
// nothing that was said: it brings back no archived room, is no answer, and nobody has to
// see it. The agents there are told of it with the next thing that wakes them, unless one
// listens for it.

const (
	// maxReactions is how many emoji somebody has on one message at most.
	maxReactions = 50
	// maxReaction is how long something is that a platform has in place of an emoji.
	maxReaction = 40
)

// named is a sign of a platform's that is no emoji.
var named = regexp.MustCompile(`^\[\w{1,40}\]$`)

// shown is one as an agent is told of it: an emoji, a custom one by its id, or a platform's
// sign.
func shown(emoji string) string {
	_, _, custom := events.CustomEmoji(emoji)
	if _, ok := events.OneEmoji(emoji); !ok && !custom {
		return Plain(emoji, maxReaction)
	}
	return emoji
}

// react is a reaction that is to be recorded.
type react struct {
	event int64
	by    uuid.UUID
	emoji []string
	// pictures are those of the custom emoji, and maybe of others.
	pictures []events.File
	via      *events.Via
	// put is when that was by the platform's clock; zero for the web.
	put, at time.Time
	request string
	tz      string
}

// react records what a member has on a message from now on, and tells the agents there that
// may find the message, but for whoever it is by. It returns 0 when there is no such
// message, or when this was recorded before.
func (p place) react(ctx context.Context, tx pgx.Tx, r react, now time.Time) (int64, error) {
	e, err := dbq.New(tx).MessageIn(ctx, dbq.MessageInParams{ConversationID: p.ID, ID: r.event})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read message %d: %w", r.event, err)
	}
	author := uuid.Nil
	if e.AuthorID != nil {
		author = *e.AuthorID
	}
	row := events.FromRow(e, nil)
	of, err := events.ReplyTo(row, author)
	if err != nil {
		return 0, err
	}
	payload := events.Reaction{Emoji: r.emoji, Pictures: events.PicturesOf(r.emoji, r.pictures), Of: *of, Via: r.via, At: r.put, Whisper: of.Whisper}
	if of.Whisper {
		var m events.Message
		if err := row.Decode(&m); err != nil {
			return 0, err
		}
		payload.To = append(slices.Clone(m.To), author)
	}
	id, fresh, err := events.Record(ctx, tx, events.New{
		RequestID: r.request, Kind: events.KindReaction, Conversation: p.ID, Author: r.by, Payload: payload, At: r.at, TZ: r.tz,
	})
	if err != nil || !fresh {
		return 0, err
	}
	var may []uuid.UUID
	for _, member := range p.agents() {
		if member == r.by || p.group && of.Whisper && !slices.Contains(payload.To, member) {
			continue
		}
		if err := events.Deliver(ctx, tx, id, member); err != nil {
			return 0, err
		}
		may = append(may, member)
	}
	// Two agents that wake for each other's would go on for ever, with nobody there.
	if slices.ContainsFunc(p.members, func(m dbq.MembersOfRow) bool { return m.ID == r.by && m.Kind == kindAgent }) || len(may) == 0 {
		return id, nil
	}
	_, err = p.heed(ctx, tx, happening{on: events.OnReaction, event: id, by: r.by, only: may, what: func() (*events.Listener, error) {
		what, err := p.message(ctx, tx, r.event)
		if err != nil || what == nil {
			return nil, err
		}
		what.On = events.OnReaction
		for _, one := range r.emoji {
			what.Emoji = append(what.Emoji, shown(one))
		}
		return what, nil
	}}, now)
	if err != nil {
		return 0, err
	}
	return id, nil
}

// put is what somebody had on a message from some time on.
type put struct {
	emoji    []string
	pictures []events.File
	// recorded is when, by the core's clock, and at when they did it by the platform's,
	// which is zero for the web. request is what it was recorded by.
	recorded, at time.Time
	request      string
}

// reactions is what a member has had on a message, the latest first.
func reactions(ctx context.Context, tx pgx.Tx, message int64, by uuid.UUID) ([]put, error) {
	rows, err := dbq.New(tx).ReactionsBy(ctx, dbq.ReactionsByParams{Message: message, AuthorID: by})
	if err != nil {
		return nil, fmt.Errorf("the reactions on message %d: %w", message, err)
	}
	out := make([]put, len(rows))
	for i, r := range rows {
		var one events.Reaction
		if err := events.FromRow(r, nil).Decode(&one); err != nil {
			return nil, err
		}
		out[i] = put{emoji: one.Emoji, pictures: one.Pictures, recorded: r.OccurredAt, at: one.At, request: r.RequestID}
	}
	return out, nil
}

// had is what that was in the end.
func had(all []put) []string {
	if len(all) == 0 {
		return nil
	}
	return all[0].emoji
}

// pictured are the pictures of what that was in the end.
func pictured(all []put) []events.File {
	if len(all) == 0 {
		return nil
	}
	return all[0].pictures
}

// offered is a custom emoji that the user can put on a message, with its picture: one that
// somebody has there already, or one in the library of an agent of the conversation. It is
// empty when there is none with this id.
func (p place) offered(ctx context.Context, tx pgx.Tx, message int64, id string) (string, []events.File, error) {
	found, err := events.Reactions(ctx, tx, message)
	if err != nil {
		return "", nil, err
	}
	for _, one := range found[message] {
		for _, e := range one.Emoji {
			if is, _, ok := events.CustomEmoji(e); ok && is == id {
				return e, events.PicturesOf([]string{e}, one.Pictures), nil
			}
		}
	}
	all, err := stickers.EmojiIn(ctx, tx, p.ID)
	if err != nil {
		return "", nil, err
	}
	for _, i := range all {
		if is := i.File.Sticker; is.EmojiID == id {
			// What the agent calls it, and that it has it, is that agent's own.
			of := *is
			of.Item, of.Name = uuid.Nil, ""
			i.File.Sticker = &of
			return events.EmojiTag(id, of.Emoji), []events.File{i.File}, nil
		}
	}
	return "", nil, nil
}

// changed is when somebody last put an emoji on the message or took it back; nil when they
// never did.
func changed(all []put, emoji string) *put {
	for i := range all {
		if events.HasEmoji(all[i].emoji, emoji) != (i+1 < len(all) && events.HasEmoji(all[i+1].emoji, emoji)) {
			return &all[i]
		}
	}
	return nil
}

// SetReaction puts an emoji of the user's on a message, or takes it back, and returns all
// that are on it then, with the last event there is. Nothing is recorded when it is so
// already. A custom emoji is given by its id, as in a text. ErrInvalid means that it is no
// emoji, or a custom one that nobody has on the message and no agent there in its library, and ErrNobody that there is no such
// message or that this is no place for it: people from outside would not see it, and an
// agent that the user has parted from hears nothing more.
func (s *Store) SetReaction(ctx context.Context, conversation uuid.UUID, message int64, emoji string, on bool, tz string) (all []events.Standing, last int64, err error) {
	emoji = strings.TrimSpace(emoji) // that may be a platform's own sign, to take it back
	one, known := events.OneEmoji(emoji)
	if known {
		emoji = one
	}
	err = s.within(ctx, conversation, func(tx pgx.Tx, p place, now time.Time) error {
		q := dbq.New(tx)
		if p.outside() || p.main && len(p.agents()) == 0 {
			return ErrNobody
		}
		if _, err := q.MessageIn(ctx, dbq.MessageInParams{ConversationID: p.ID, ID: message}); errors.Is(err, pgx.ErrNoRows) {
			return ErrNobody
		} else if err != nil {
			return fmt.Errorf("read message %d: %w", message, err)
		}
		before, err := reactions(ctx, tx, message, p.user())
		if err != nil {
			return err
		}
		is, there := had(before), events.HasEmoji(had(before), emoji)
		pictures := pictured(before)
		if id, _, ok := events.CustomEmoji(emoji); ok && !there {
			known = !on // that it is gone already is as wanted
			if on {
				one, of, err := p.offered(ctx, tx, message, id)
				if err != nil {
					return err
				}
				if known = one != ""; known {
					emoji, pictures = one, append(slices.Clone(pictures), of...)
				}
			}
		}
		switch {
		case !there && !known, on && !there && len(is) >= maxReactions:
			return ErrInvalid
		case on != there:
			if is = events.WithoutEmoji(is, emoji); on {
				is = append(is, emoji)
			}
			if _, err := p.react(ctx, tx, react{event: message, by: p.user(), emoji: is, pictures: pictures, at: now, request: "react:" + uuid.NewString(), tz: events.Zone(tz)}, now); err != nil {
				return err
			}
		}
		found, err := events.Reactions(ctx, tx, message)
		if err != nil {
			return err
		}
		all = found[message]
		last, err = q.LastEvent(ctx)
		return err
	})
	return all, last, err
}

// Reacted is what somebody did on a platform about their reactions on a message, as an
// agent's account was told of it.
type Reacted struct {
	Agent uuid.UUID
	Via   events.Via
	// Message is the event of the message, in whichever conversation of the agent's.
	Message int64
	By      Speaker
	// All, Changed and Removed are as in internal/im.
	All              []string
	Changed, Removed bool
	// Pictures are those of the custom emoji among All, as far as there are any.
	Pictures []events.File
	// Request makes it count once for the account, and begins with Account as all that
	// the account is given does.
	Request, Account string
	At               time.Time
}

// after reports whether this is later than what an account is told of now, or is that
// itself, which another account was told of first.
func (e put) after(m Reacted) bool {
	if e.at.IsZero() {
		return e.recorded.After(m.At.Add(late)) // it was done on the web, by another clock
	}
	return e.at.After(m.At) || e.at.Equal(m.At) && !strings.HasPrefix(e.request, m.Account)
}

// ReactedThere writes down what somebody did about their reactions on a platform, and brings
// it to the agents that are there. What is not theirs to do in that conversation, or comes
// from somebody who may not talk with the agent, is dropped without a trace.
func ReactedThere(ctx context.Context, tx pgx.Tx, m Reacted, now time.Time) error {
	q := dbq.New(tx)
	if err := q.LockInstallation(ctx); err != nil {
		return err
	}
	if known, err := q.HasEvent(ctx, m.Request); err != nil || known {
		return err
	}
	where, err := q.WhereSaid(ctx, m.Message)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("where message %d is: %w", m.Message, err)
	}
	p, err := enter(ctx, tx, where)
	if err != nil {
		return err
	}
	var by uuid.UUID
	switch {
	case p.main:
		if !m.By.User || p.of(m.Agent) == uuid.Nil {
			return nil
		}
		by = p.user()
	case p.private:
		if m.By.User || m.By.Agent != uuid.Nil || p.shut {
			return nil
		}
		c, err := q.PrivateWith(ctx, dbq.PrivateWithParams{AgentID: m.Agent, Platform: m.Via.Platform, Account: m.By.Key})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && c.PrivateChat.ConversationID != p.ID {
			return nil
		}
		if err != nil {
			return fmt.Errorf("the private chat of agent %s: %w", m.Agent, err)
		}
		by = p.external()
	case p.group:
		if m.By.Agent != uuid.Nil || len(p.agents()) == 0 { // an agent's own was written down when it did it
			return nil
		}
		if by, err = p.whose(ctx, tx, m.Via.Platform, &m.By); err != nil {
			return err
		}
	default:
		return nil
	}
	var before []put
	if by != uuid.Nil {
		if before, err = reactions(ctx, tx, m.Message, by); err != nil {
			return err
		}
	}
	is := m.from(before)
	if events.SameEmoji(is, had(before)) {
		return nil
	}
	if p.group {
		if by, err = p.speaker(ctx, tx, m.Via.Platform, m.By, now); err != nil {
			return err
		}
	}
	r := react{event: m.Message, by: by, emoji: is, pictures: slices.Concat(m.Pictures, pictured(before)), via: &m.Via, put: m.At, at: now, request: m.Request}
	if now.Sub(m.At) > late {
		r.at = m.At
	}
	if r.tz, err = q.UserZone(ctx); err != nil {
		return err
	}
	_, err = p.react(ctx, tx, r, now)
	return err
}

// from is what somebody has on the message now who had all this before. What is older than
// what is known already changes nothing: the last thing they did counts, wherever that was.
func (m Reacted) from(before []put) []string {
	var all []string
	for _, e := range m.All {
		// Some platforms have signs of their own, by a name in brackets.
		if one, ok := events.OneEmoji(e); ok {
			e = one
		} else if id, emoji, ok := events.CustomEmoji(e); ok {
			// Not every platform says what it stands for, but its picture does.
			if of := events.PicturesOf([]string{e}, m.Pictures); emoji == "" && len(of) > 0 {
				emoji = of[0].Sticker.Emoji
			}
			e = events.EmojiTag(id, emoji)
		} else if e = strings.TrimSpace(e); !named.MatchString(e) {
			e = Plain(e, maxReaction)
		}
		if e != "" && !events.HasEmoji(all, e) {
			all = append(all, e)
		}
	}
	is := slices.Clone(had(before))
	if !m.Changed {
		if len(before) > 0 && before[0].after(m) {
			return is
		}
		// They come in no order of their own, so what was there stays where it is.
		is = slices.DeleteFunc(is, func(e string) bool { return !events.HasEmoji(all, e) })
		for _, e := range all {
			if !events.HasEmoji(is, e) {
				is = append(is, e)
			}
		}
	} else {
		for _, e := range all {
			// Only what became of this one: another may have been told of before it.
			if last := changed(before, e); last != nil && last.after(m) {
				continue
			}
			if m.Removed {
				is = events.WithoutEmoji(is, e)
			} else if !events.HasEmoji(is, e) {
				is = append(is, e)
			}
		}
	}
	return is[:min(len(is), maxReactions)]
}

// React has the agent put an emoji on a message in the conversation it is in (Replied), in
// the place of what it had there, or with none take that back. A custom one is given by its
// id, with its picture. The result has the event, unless it was so already.
func (c Call) React(ctx context.Context, tx pgx.Tx, message *events.Reply, emoji string, pictures ...events.File) (Result, error) {
	p, err := enter(ctx, tx, c.Conversation)
	if err != nil {
		return Result{}, err
	}
	switch {
	case p.shut && !message.Whisper:
		return Result{Say: "private_shut", Refused: true, Name: p.Topic}, nil
	case p.group && p.of(c.Agent) == uuid.Nil:
		return Result{Say: "group_shut", Refused: true, Name: p.Topic}, nil
	}
	before, err := reactions(ctx, tx, message.Event, c.Member)
	if err != nil {
		return Result{}, err
	}
	var is []string
	if emoji != "" {
		is = []string{emoji}
	}
	res := Result{Say: "reacted", Number: message.Event, Emoji: emoji}
	if events.SameEmoji(is, had(before)) {
		return res, nil
	}
	r := react{event: message.Event, by: c.Member, emoji: is, pictures: pictures, via: c.Via, at: c.Now, request: "react:" + c.ID}
	if r.tz, err = dbq.New(tx).UserZone(ctx); err != nil {
		return Result{}, err
	}
	id, err := p.react(ctx, tx, r, c.Now)
	if id != 0 {
		res.Events = []int64{id}
	}
	return res, err
}
