package wake

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/notation"
	"github.com/letterati/letterati/internal/reminders"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/secrets"
	"github.com/letterati/letterati/internal/timeline"
)

// callReminders tells the agents of the reminders that are due, and returns
// when to look again.
func (r *Runner) callReminders(ctx context.Context) (time.Duration, error) {
	now, sleep := r.Clock.Now(), longestSleep
	due, err := reminders.By(ctx, r.Pool, now.Add(longestSleep))
	if err != nil {
		return sleep, fmt.Errorf("look for reminders that are due: %w", err)
	}
	for _, d := range due {
		if wait := d.DueAt.Sub(now); wait > 0 {
			return wait, err
		}
		// One that cannot be told holds up no other.
		if e := r.callReminder(ctx, d, now); e != nil {
			err = errors.Join(err, fmt.Errorf("tell agent %s of reminder %d: %w", d.AgentID, d.Number, e))
		}
	}
	return sleep, err
}

func (r *Runner) callReminder(ctx context.Context, d reminders.Due, now time.Time) error {
	a, err := r.Agents.OfMember(ctx, d.MemberID)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, r.Pool, func(tx pgx.Tx) error {
		return reminders.Tell(ctx, tx, d, voice(a).Say("reminder_preset"), now)
	})
}

// givePresets gives the daily reminder to the agents that woke before there was
// one, at the clock they were made at. Nothing is said of it to the user.
func (r *Runner) givePresets(ctx context.Context) error {
	without, err := dbq.New(r.Pool).AgentsWithoutPreset(ctx)
	for _, a := range without {
		if e := pgx.BeginFunc(ctx, r.Pool, func(tx pgx.Tx) error {
			now := r.Clock.Now()
			if _, err := timeline.Write(ctx, tx, a.AgentID, a.MemberID, now); err != nil {
				return err
			}
			return reminders.Preset(ctx, tx, a.AgentID, a.MemberID, a.CreatedAt, now)
		}); e != nil {
			err = errors.Join(err, e)
		}
	}
	return err
}

// introduce tells the user when an agent that woke for the first time will wake
// by itself. It comes after whatever the agent answers to its letter, since who
// is met should speak first.
func (w *wake) introduce() error {
	if w.agent.Room {
		return nil
	}
	id := "daily:" + w.agent.ID.String()
	first, err := dbq.New(w.r.Pool).UntoldPreset(w.ctx, dbq.UntoldPresetParams{AgentID: w.agent.ID, RequestID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return w.write(func(tx pgx.Tx, _ *timeline.Writer) error {
		_, _, err := events.Record(w.ctx, tx, events.New{
			RequestID: id, Kind: events.KindDaily, Conversation: w.agent.Conversation, Author: w.agent.Member,
			Payload: events.Daily{First: first}, At: w.r.Clock.Now(), TZ: w.zone,
		})
		return err
	})
}

// reminders is what a call about the agent's reminders is made by.
func (w *wake) reminders() reminders.Call {
	return reminders.Call{Agent: w.agent.ID, Member: w.agent.Member, Now: w.r.Clock.Now(), Zone: w.zone, Here: w.outside()}
}

// remind sets one.
func (w *wake) remind(tx pgx.Tx, n reminders.New) (string, bool, error) {
	res, err := w.reminders().Set(w.ctx, tx, n)
	if err != nil {
		return "", false, err
	}
	return w.voice.Reminder(res), !res.Refused, nil
}

// listWakes tells what is to wake the agent, and outside only what it set there.
func (w *wake) listWakes(tx pgx.Tx, call rooms.Call) (string, bool, error) {
	all, err := w.reminders().List(w.ctx, tx)
	if err != nil {
		return "", false, err
	}
	others, err := call.Wakes(w.ctx, tx)
	if err != nil {
		return "", false, err
	}
	var wanted []secrets.Request
	if w.voice.AsksSecrets {
		wanted, err = secrets.Of(w.ctx, tx, w.agent.ID)
	}
	return w.voice.Wakes(all, others, wanted), true, err
}

// cancelWake takes back the reminder, the listener or what the user is to enter with an id.
func (w *wake) cancelWake(tx pgx.Tx, call rooms.Call, id string) (string, bool, error) {
	kind, number, ok := notation.ReadWake(id)
	if ok && kind == notation.Listener {
		res, err := call.CancelListener(w.ctx, tx, number)
		if err != nil {
			return "", false, err
		}
		return w.voice.Room(res), !res.Refused, nil
	}
	if ok && kind == notation.Secret && w.voice.AsksSecrets {
		return w.cancelSecret(tx, int64(number))
	}
	if !ok || kind != notation.Reminder {
		return w.voice.Say("cancel_no_id"), false, nil
	}
	res, err := w.reminders().Cancel(w.ctx, tx, number)
	if err != nil {
		return "", false, err
	}
	return w.voice.Reminder(res), !res.Refused, nil
}
