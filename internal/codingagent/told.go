package codingagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
)

const (
	// maxPage is about how many characters of a turn an agent reads at once, and
	// stepsAPage how many of its steps at most.
	maxPage    = 6_000
	stepsAPage = 40
	// atOnce is how many steps are read from the database at once: each may be
	// long, and most of a page is often in a few.
	atOnce = 8
	// shortID is the least of a turn's id that finds it: what an agent is told.
	shortID = 8
)

// Now tells an agent whether the coding agent in a room is at work, at what, and
// for what it waits. It is empty when there is none in the room.
func (h *Host) Now(ctx context.Context, tx pgx.Tx, v prompt.Voice, room uuid.UUID) (string, error) {
	q := dbq.New(tx)
	all, err := h.in(ctx, q, []uuid.UUID{room})
	a := all[room]
	if err != nil || a == nil {
		return "", err
	}
	out := prompt.Coding{Say: "coding_now", Name: rooms.CodingNames[a.Vendor], Away: a.Away}
	if out.Zone, err = q.UserZone(ctx); err != nil {
		return "", err
	}
	if t := a.Turn; t != nil {
		out.Began, out.Turn.ID = t.Started, rooms.Short(t.ID)
		out.Turn.TookMS = max(0, h.Clock.Now().Sub(t.Started).Milliseconds())
		if t.At != nil {
			out.Step, _ = prompt.CodingStep{Step: fromDirectory(a.Directory, t.At.Step.Step)}.Shown()
		}
	} else {
		row, err := q.GetCodingAgent(ctx, a.ID)
		if err != nil {
			return "", err
		}
		inbox, err := q.CodingInbox(ctx, row.MemberID)
		if err != nil {
			return "", fmt.Errorf("what it has not taken: %w", err)
		}
		out.Waits = slices.ContainsFunc(inbox, isFor)
	}
	for _, r := range a.Requests {
		one, _ := asked(a.Directory, r.Request).Shown()
		out.Asked = append(out.Asked, one)
	}
	return v.Coding(out), nil
}

// Turn tells an agent the steps of a turn in a room, the last ones first and
// then backwards from the one before. It reports false when there is no such
// turn.
func (h *Host) Turn(ctx context.Context, tx pgx.Tx, v prompt.Voice, room uuid.UUID, id string, before int64) (string, bool, error) {
	none := v.Coding(prompt.Coding{Say: "coding_turn_none"})
	if id = strings.ToLower(strings.TrimSpace(id)); len(id) < shortID {
		return none, false, nil
	}
	q := dbq.New(tx)
	found, err := q.FindCodingTurn(ctx, dbq.FindCodingTurnParams{ConversationID: room, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return none, false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("find a turn in room %s: %w", room, err)
	}
	t := found.CodingTurn
	out := prompt.Coding{Say: "coding_turn", Name: rooms.CodingNames[found.Vendor], Directory: rooms.Plain(found.Directory, maxPath), Began: t.StartedAt}
	if out.Zone, err = q.UserZone(ctx); err != nil {
		return "", false, err
	}
	problem, err := readProblem(t.Problem)
	if err != nil {
		return "", false, err
	}
	end := h.Clock.Now()
	if t.EndedAt != nil {
		end = *t.EndedAt
	}
	if out.Turn, err = briefTurn(ctx, q, found.Directory, t.ID, driver.State(t.State), problem, end.Sub(t.StartedAt)); err != nil {
		return "", false, err
	}
	var steps []string
	size := 0
	before = max(before, 0)
read:
	for {
		rows, err := q.CodingStepsBefore(ctx, dbq.CodingStepsBeforeParams{TurnID: t.ID, Before: before, Most: atOnce})
		if err != nil {
			return "", false, fmt.Errorf("the steps of turn %s: %w", t.ID, err)
		}
		for _, r := range rows {
			s, err := stepOf(found.Directory, r)
			if err != nil {
				return "", false, err
			}
			text, cut := v.CodingStep(s)
			if size += utf8.RuneCountInString(text); len(steps) == stepsAPage || len(steps) > 0 && size > maxPage {
				out.Before = before
				break read
			}
			steps, before, out.Cut = append(steps, "- "+text), r.ID, out.Cut || cut
		}
		if len(rows) < atOnce {
			break
		}
	}
	slices.Reverse(steps)
	out.Text = strings.Join(steps, "\n")
	return v.Coding(out), true, nil
}

func stepOf(directory string, r dbq.CodingStepsBeforeRow) (prompt.CodingStep, error) {
	out := prompt.CodingStep{Inner: r.InnerStep, Answer: r.Answer, Reason: r.Reason}
	if err := json.Unmarshal(r.Body, &out.Step); err != nil {
		return out, fmt.Errorf("read step %d: %w", r.ID, err)
	}
	out.Step = fromDirectory(directory, out.Step)
	out.State = driver.State(r.State)
	if r.Request != nil {
		var body driver.Request
		if err := json.Unmarshal(r.Request, &body); err != nil {
			return out, fmt.Errorf("read the request of step %d: %w", r.ID, err)
		}
		one := asked(directory, body)
		out.Asked = &one
	}
	return out, nil
}

// fromDirectory is a step with the paths in it from the directory the coding
// agent works in, which is named once for them all.
func fromDirectory(directory string, s driver.Step) driver.Step {
	if s.Directory == directory {
		s.Directory = ""
	}
	s.Files = filesFrom(directory, s.Files)
	return s
}

func asked(directory string, r driver.Request) prompt.CodingRequest {
	r.Files = filesFrom(directory, r.Files)
	return prompt.CodingRequest{Request: r}
}

func filesFrom(directory string, files []driver.File) []driver.File {
	out := slices.Clone(files)
	for i := range out {
		out[i].Path = within(directory, out[i].Path)
		if out[i].From != "" {
			out[i].From = within(directory, out[i].From)
		}
	}
	return out
}
