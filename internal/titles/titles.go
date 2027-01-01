// Package titles gives the rooms that the user opens a short title. Such a room is called by
// how its first message begins, and goes on at once; a background job (internal/jobs) then
// puts a title in place of that. The model is shown the first message and nothing else.
//
// What an agent opens has the topic that the agent wrote, and never comes here. Once somebody
// has given a room a name, that stays.
package titles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/jobs"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
)

const (
	// within is how long after the room was opened it may still get its title. Later the user
	// has long known it by the name it has.
	within = time.Hour
	// shown is how much of a message the model is shown, in characters: what it is about is
	// said by then.
	shown = 4_000
	// most is how long a title may be. One that is longer is none, but an answer to what the
	// message asks.
	most = rooms.MaxTopic
)

// Kind is the job, about the id of a room.
var Kind = jobs.Kind{Name: "title", Within: within, Ask: ask, Keep: keep}

// Queue has a room get a title that the user has just opened with a message, by the models
// that an agent has, or with uuid.Nil the default ones. There is one for each room, so there
// are as many as the user opens.
func Queue(ctx context.Context, tx pgx.Tx, room, agent uuid.UUID, now time.Time) error {
	return jobs.Queue(ctx, tx, Kind, jobs.Job{Agent: agent, About: room.String()}, now)
}

func ask(ctx context.Context, db dbq.DBTX, j jobs.Job) (*llm.Request, error) {
	room, err := uuid.Parse(j.About)
	if err != nil {
		return nil, fmt.Errorf("the room to give a title: %w", err)
	}
	of, err := dbq.New(db).UntitledRoom(ctx, dbq.UntitledRoomParams{ID: &room, RequestID: rooms.UserRequest + room.String(), AgentID: j.Agent})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil // somebody has named it
	}
	if err != nil {
		return nil, fmt.Errorf("read the room to give a title: %w", err)
	}
	var said events.Message
	if err := json.Unmarshal(of.Payload, &said); err != nil {
		return nil, fmt.Errorf("read the room to give a title: %w", err)
	}
	text := []rune(said.Text)
	req := prompt.Title(of.Language, string(text[:min(len(text), shown)]))
	return &req, nil
}

func keep(ctx context.Context, tx pgx.Tx, j jobs.Job, answer string) error {
	title := clean(answer)
	if title == "" || utf8.RuneCountInString(title) > most {
		return jobs.ErrUseless
	}
	room, err := uuid.Parse(j.About)
	if err != nil {
		return err
	}
	return rooms.Entitle(ctx, tx, room, title)
}

// around are the signs that a model puts around a title.
var around = map[rune]rune{'"': '"', '\'': '\'', '`': '`', '“': '”', '‘': '’', '「': '」', '『': '』'}

// clean makes a title of an answer, without what a model puts around it. Such signs within
// it stay, for there they belong to what it says.
func clean(answer string) string {
	r := []rune(rooms.Plain(answer, len(answer)+1)) // not shortened: what is too long is no title
	for {
		r = []rune(strings.TrimRight(string(r), "。. "))
		n := len(r)
		if n < 2 {
			break
		}
		end, is := around[r[0]]
		if !is || r[n-1] != end || strings.ContainsAny(string(r[1:n-1]), string([]rune{r[0], end})) {
			break
		}
		r = []rune(strings.TrimSpace(string(r[1 : n-1])))
	}
	return string(r)
}
