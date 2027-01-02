package rooms

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
)

// SecretRequest is what the id of a request begins with by which an event about something is
// written down that the user was asked for, before the id of that.
const SecretRequest = "secret:"

// AskForSecret has it stand in a conversation that a member asks the user for something that
// no model may see (internal/secrets), and returns the event. No agent there is told. What a
// coding agent asks for waits for the user as well: should they be at no page, an agent tells
// them (TellAway). What an agent asks for it can speak of itself.
func AskForSecret(ctx context.Context, tx pgx.Tx, conversation, member, request uuid.UUID, names []string, now time.Time) (int64, error) {
	p, err := enter(ctx, tx, conversation)
	if err != nil {
		return 0, err
	}
	zone, err := dbq.New(tx).UserZone(ctx)
	if err != nil {
		return 0, err
	}
	event, _, err := events.Record(ctx, tx, events.New{
		RequestID: SecretRequest + request.String(), Kind: events.KindSecret, Conversation: p.ID, Author: member, Payload: events.Secret{Request: request}, At: now, TZ: zone,
	})
	if err != nil {
		return 0, err
	}
	if c := p.coding(); c != nil && c.ID == member {
		err = waitsForUser(ctx, tx, p.ID, nil, &request, events.Waits{By: CodingNames[c.Vendor], Secrets: names}, now)
	}
	return event, err
}

// SecretSettled says what became of it, and tells whoever asked for it. That wakes as what the
// user says there does, since it is their answer. Whoever needs it no more knows that.
func SecretSettled(ctx context.Context, tx pgx.Tx, conversation, member uuid.UUID, s events.SecretSettled, now time.Time) error {
	p, err := enter(ctx, tx, conversation)
	if err != nil {
		return err
	}
	n := events.New{RequestID: SecretRequest + s.Request.String() + ":settled", Kind: events.KindSecretSettled, Payload: s, At: now}
	coding := slices.ContainsFunc(p.members, func(m dbq.MembersOfRow) bool { return m.ID == member && m.Kind == kindCoding })
	if !coding && s.State != events.SecretWithdrawn {
		return aside(ctx, tx, member, now, func(p place, member uuid.UUID) (events.Waking, error) {
			how, err := p.waking(ctx, tx, events.OnMessage, events.ByUser)
			if err != nil {
				return events.Waking{}, err
			}
			return how(member), nil
		}, func(_ uuid.UUID, _ place, room string) events.New {
			s.Room = room
			n.Payload = s
			return n
		})
	}
	q := dbq.New(tx)
	if n.Conversation, n.Author = p.ID, p.user(); s.State == events.SecretWithdrawn {
		n.Author = member
	}
	if n.TZ, err = q.UserZone(ctx); err != nil {
		return err
	}
	event, fresh, err := events.Record(ctx, tx, n)
	if err != nil || !fresh || s.State == events.SecretWithdrawn {
		return err
	}
	c := p.coding()
	if c == nil || c.ID != member || !c.Awake || p.ArchivedAt != nil {
		return nil // it is there no more, and never will be
	}
	if err := events.Hold(ctx, tx, event, member); err != nil {
		return err
	}
	if err := q.ClearCodingProblem(ctx, c.Who); err != nil { // it tries again
		return err
	}
	return q.EndWaitsForUser(ctx, dbq.EndWaitsForUserParams{ConversationID: p.ID})
}

// withdrawSecrets takes back what the user was asked for in a conversation and has not
// entered, by one member or by all, since nobody is there any more to do something with it.
func withdrawSecrets(ctx context.Context, tx pgx.Tx, conversation uuid.UUID, member *uuid.UUID, now time.Time) error {
	rows, err := dbq.New(tx).WithdrawSecrets(ctx, dbq.WithdrawSecretsParams{ConversationID: conversation, MemberID: member, Now: now})
	if err != nil {
		return fmt.Errorf("take back what was asked for in %s: %w", conversation, err)
	}
	for _, r := range rows {
		var body struct {
			Secrets []struct {
				Name string `json:"name"`
			} `json:"secrets"`
		}
		if err := json.Unmarshal(r.Body, &body); err != nil {
			return fmt.Errorf("read what secret request %s is of: %w", r.ID, err)
		}
		gone := events.SecretSettled{Request: r.ID, Number: r.Number, State: events.SecretWithdrawn}
		for _, one := range body.Secrets {
			gone.Secrets = append(gone.Secrets, one.Name)
		}
		if err := SecretSettled(ctx, tx, r.ConversationID, r.MemberID, gone, now); err != nil {
			return err
		}
	}
	return nil
}
