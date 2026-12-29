package command_test

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/command"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/skills"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/tests3"
	"github.com/letterati/letterati/internal/timeline"
)

// thinks writes down a step of an agent.
func (b *bench) thinks(agent, member uuid.UUID, step timeline.Step) {
	b.t.Helper()
	ctx := b.t.Context()
	if err := pgx.BeginFunc(ctx, b.Pool, func(tx pgx.Tx) error {
		w, err := timeline.Write(ctx, tx, agent, member, time.Now())
		if err != nil {
			return err
		}
		in, err := w.Begin(ctx, "", "", "", "", "", skills.Standing{}, nil, nil)
		if err != nil {
			return err
		}
		_, err = w.Record(ctx, in.ID, timeline.KindStep, 0, step)
		return err
	}); err != nil {
		b.t.Fatal(err)
	}
}

// TestSelf: an agent is told of the model that answers where it is, and not of one that it
// has elsewhere or was to have. Whoever says it is this agent reads nothing of who it is.
func TestSelf(t *testing.T) {
	b := newBench(t)
	ada := b.somebody("Ada", "ada")
	b.exec("UPDATE agents SET about = 'You are afraid of deep water.' WHERE person_id = $1", ada.ID)
	b.Attach()
	b.Give(b.ID, ada.ID, space.Authorized)
	_, there := b.room(false, ada)
	_, silent := b.room(false, ada)
	b.commands.Handle("self", command.Self(command.Selves{Pool: b.Pool, Agents: b.agents, Spaces: b.Manager, IM: im.New(im.Options{Pool: b.Pool, Clock: clock.Real{}, Bell: b.Bell})}))
	b.thinks(ada.ID, there[0], timeline.Step{Provider: "openai", Model: "m-2", For: &timeline.Absent{Provider: "anthropic", Model: "m-1", Kind: llm.KindAuth}})
	b.thinks(ada.ID, ada.Member, timeline.Step{Provider: "anthropic", Model: "m-3"})
	for _, r := range []struct {
		where string
		uuid.UUID
		is string
	}{{"the room", there[0], "\nModel|m-2 (OpenAI)\nBots|none"}, {"the main conversation", ada.Member, "\nModel|m-3 (Anthropic)\n"}, {"a room it never thought in", silent[0], "\nModel|m-3 (Anthropic)\n"}} {
		if c := b.runs(ada, r.UUID, "letterati self"); c.ExitCode != 0 || !strings.Contains(cells(c.Output), r.is) || strings.Contains(c.Output, "deep water") {
			t.Errorf("in %s it says %d %q", r.where, c.ExitCode, c.Output)
		}
	}
}

// TestSelfAvatar: an agent changes its avatar with a picture in its Space, goes back, and
// looks at its own and the user's. What is no picture changes nothing.
func TestSelfAvatar(t *testing.T) {
	b := newBench(t)
	ada, eve := b.somebody("Ada", "ada"), b.somebody("Eve", "eve")
	b.Attach()
	b.Give(b.ID, ada.ID, space.Authorized)
	_, there := b.room(false, ada, eve)
	store, _ := tests3.Files(t, b.Pool, clock.Real{}, 1<<20)
	b.commands.Handle("self", command.Self(command.Selves{Agents: b.agents, Spaces: b.Manager, Files: store, IM: im.New(im.Options{Pool: b.Pool, Clock: clock.Real{}, Bell: b.Bell, Files: store})}))
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 30, 20))); err != nil {
		t.Fatal(err)
	}
	b.runs(ada, there[0], "echo "+base64.StdEncoding.EncodeToString(picture.Bytes())+" | base64 -d > me.png; echo hi > notes.png; head -c 2000000 /dev/zero > big.png")
	for _, step := range []struct {
		line string
		code int
		want string
	}{
		{"letterati self avatar list", 0, "You have no avatar"},
		{"letterati self avatar show", 1, "you have no avatar"},
		{"letterati self avatar set me.png", 0, "Your avatar is version 1 now"},
		{"letterati self avatar set me.png", 0, "Your avatar is version 2 now"},
		{"letterati self avatar restore 1", 0, "version 3 now, with the picture of version 1"},
		{"letterati self avatar restore 7", 1, "never had an avatar of version 7"},
		{"letterati self avatar set notes.png", 1, "is no PNG, JPEG or WebP picture"},
		{"letterati self avatar set big.png", 1, "too big"},
		{"letterati self avatar set none.png", 1, "there is no " + b.Machine.Home + "/none.png in this Space"},
		{"letterati self avatar list", 0, "Version|By|Picture of\n3|yourself|version 1\n2|yourself\n1|yourself"},
		{"letterati self avatar show 2", 0, b.Machine.Home + "/avatar-2.jpg"},
		{"letterati self avatar show 2", 1, "is there already"},
		{"od -An -tx1 -N2 avatar-2.jpg", 0, "ff d8"},
		{"letterati self avatar show user --to user.jpg", 1, "the user has no avatar"},
		{"letterati --agent eve self avatar set me.png", 1, "eve"},
	} {
		c := b.runs(ada, there[0], step.line)
		if c.ExitCode != step.code || !strings.Contains(cells(c.Output), step.want) {
			t.Errorf("%s: %d %q", step.line, c.ExitCode, c.Output)
		}
	}
	if all, err := b.agents.Avatars(t.Context(), eve.ID); err != nil || len(all) != 0 {
		t.Errorf("Eve, who does not have this Space, has %+v, %v", all, err)
	}
}
