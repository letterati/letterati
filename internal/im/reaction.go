package im

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/rooms"
)

// usual are emoji that people often react with, the first of which an agent is told when a
// platform does not take the one it wanted.
var usual = []string{"👍", "❤️", "😂", "🎉", "🙏", "🔥", "👏", "😁", "🤔", "😢", "👌", "💯", "🥰", "👎"}

// maxUsual is how many of them it is told.
const maxUsual = 10

// reacted takes in what somebody did about their reactions on a message. Which message that
// is says in which conversation it was, since not every platform tells more. Nobody is
// answered, whatever becomes of it: what cannot be taken in is dropped.
func (s *Service) reacted(ctx context.Context, tx pgx.Tx, q *dbq.Queries, r dbq.ImAccount, m taken) error {
	if r.PeerID == nil {
		return nil
	}
	a, err := q.AgentOnIM(ctx, r.AgentID)
	if err != nil || a.GoodbyeAt != nil {
		return err
	}
	message, err := knownBy(ctx, q, r, m.In, m.Reacted.Message)
	if err != nil || message == 0 {
		return err // Letterati said it itself, or it is from before the account was here
	}
	by, err := s.speaker(ctx, q, r, m.From)
	if err != nil {
		return err
	}
	now := s.Clock.Now()
	if by.User {
		// They are there, and not at the web. It is no word of theirs, though: what the agent
		// says of its own accord goes to where they last wrote.
		at := now
		if m.At.Before(now) {
			at = m.At
		}
		s.Presence.Elsewhere(at)
	}
	return rooms.ReactedThere(ctx, tx, rooms.Reacted{
		Agent: r.AgentID, Via: s.via(r), Message: message, By: by, All: m.Reacted.All, Changed: m.Reacted.Changed, Removed: m.Reacted.Removed, Pictures: m.emoji,
		Request: keyOf(r, m.ID), Account: keyOf(r, ""), At: m.At,
	}, now)
}

// knownBy is the message that a platform tells something of by its id, or 0 when it is not
// known.
func knownBy(ctx context.Context, q *dbq.Queries, r dbq.ImAccount, in *Group, id string) (message int64, err error) {
	if in != nil {
		message, err = q.FromGroupPlatform(ctx, dbq.FromGroupPlatformParams{
			Key: groupKey(r, in.ID, in.Apart), ID: id, AccountID: r.ID, Apart: in.Apart, Platform: r.Platform, ChatID: in.ID,
		})
	} else {
		message, err = q.KnownOnPlatform(ctx, dbq.KnownOnPlatformParams{Key: keyOf(r, ""), ID: id, AccountID: r.ID})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("what message a platform means: %w", err)
	}
	return message, nil
}

// reactedWith has the custom emoji of a reaction with their pictures, which are fetched when
// they are new and the message is known.
func (s *Service) reactedWith(ctx context.Context, log *slog.Logger, from source, m Incoming) (taken, error) {
	out, all := taken{Incoming: m}, strings.Join(m.Reacted.All, "")
	if len(events.EmojiIDs(all)) == 0 || from.r.PeerID == nil {
		return out, nil
	}
	on, err := knownBy(ctx, dbq.New(s.Pool), from.r, m.In, m.Reacted.Message)
	if err == nil && on != 0 {
		out.emoji = s.pictures(ctx, log, from, all)
	}
	return out, err
}

// RouteReaction is where a reaction of an agent's on a message goes besides the web: to the
// platform that the message is on, wherever the user is now, if an account of the agent's
// can still reach it there. The message is one of the conversation.
func (s *Service) RouteReaction(ctx context.Context, tx pgx.Tx, agent, conversation uuid.UUID, message int64) (Route, error) {
	q := dbq.New(tx)
	if err := q.LockInstallation(ctx); err != nil {
		return Route{}, err
	}
	rows, err := s.accounts(ctx, q, agent)
	if err != nil {
		return Route{}, err
	}
	chat, err := q.PrivateChat(ctx, conversation)
	private := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Route{}, fmt.Errorf("read private chat %s: %w", conversation, err)
	}
	group, err := q.GroupChat(ctx, conversation)
	inGroup := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Route{}, fmt.Errorf("read group %s: %w", conversation, err)
	}
	for _, r := range rows {
		if r.PeerID == nil || s.Adapters[r.Platform] == nil || private && r.Platform != chat.PrivateChat.Platform || inGroup && r.Platform != group.GroupChat.Platform {
			continue
		}
		via := s.via(r)
		to, there := Route{Via: &via, Platform: via.Name, Stuck: r.Problem != "", account: r.ID, agent: agent}, false
		switch {
		case inGroup:
			to.peer, to.group = &group.GroupChat.ChatID, true
			_, there, err = onGroupPlatform(ctx, q, r, group.GroupChat.ChatID, message)
		case private:
			to.peer = &chat.PrivateChat.PeerID
			fallthrough
		default:
			_, there, err = onPlatform(ctx, q, r, message)
		}
		if err != nil || there {
			return to, err
		}
	}
	return Route{}, nil
}

// Reacts reports whether an emoji can be put on a message where it goes, and returns some
// that can be when it cannot. On the web any can. on is what is on the message now: a
// platform with custom emoji takes one of those from an account where somebody has put it on
// the message there.
func (s *Service) Reacts(to Route, emoji string, on []events.Standing) (bool, []string) {
	if to.Via == nil || emoji == "" {
		return true, nil
	}
	limits := s.Adapters[to.Via.Platform].Limits()
	takes := limits.Reacts
	if _, _, ok := events.CustomEmoji(emoji); ok && limits.Emoji {
		if slices.ContainsFunc(on, func(one events.Standing) bool { return one.Elsewhere && events.HasEmoji(one.Emoji, emoji) }) {
			return true, nil
		}
	} else if takes(emoji) {
		return true, nil
	}
	some := slices.DeleteFunc(slices.Clone(usual), func(e string) bool { return !takes(e) })
	return false, some[:min(len(some), maxUsual)]
}

// QueueReaction writes down that a reaction is to be sent, by its event, in the transaction
// that records it. It goes behind what is waiting for the same chat, since the message may
// be among that. An empty emoji takes back what the account has on the message.
func (s *Service) QueueReaction(ctx context.Context, tx pgx.Tx, to Route, reaction, message int64, emoji string) error {
	if to.Via == nil {
		return nil
	}
	_, err := dbq.New(tx).AddOutgoing(ctx, dbq.AddOutgoingParams{
		AccountID: to.account, EventID: &reaction, Key: fmt.Sprintf("event:%d:reaction", reaction), PeerID: to.peer, ReplyTo: &message, Reaction: &emoji, Now: s.Clock.Now(),
	})
	if err != nil {
		return fmt.Errorf("write down what reaction is to be sent: %w", err)
	}
	return nil
}

// notReacted tells an agent that a reaction of its did not get to the platform. It does not
// count from then on (events.Reactions).
func (s *Service) notReacted(ctx context.Context, tx pgx.Tx, q *dbq.Queries, r dbq.ImAccount, o dbq.ImOutgoing, e dbq.EndOutgoingParams) error {
	row, err := q.EventByID(ctx, *o.EventID)
	if err != nil {
		return fmt.Errorf("read event %d: %w", *o.EventID, err)
	}
	var put events.Reaction
	if err := events.FromRow(row, nil).Decode(&put); err != nil {
		return err
	}
	about := events.IM{What: events.IMNotReacted, Via: s.via(r), Reason: e.Reason, Detail: e.Detail, Emoji: *o.Reaction, Of: &put.Of}
	key := fmt.Sprintf("im:%s:%d", events.IMNotReacted, *o.EventID)
	if o.PeerID != nil {
		return s.notThere(ctx, tx, q, *o.EventID, key, about)
	}
	return rooms.About(ctx, tx, r.AgentID, key, about, s.Clock.Now())
}
