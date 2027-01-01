package events

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/db/dbq"
)

// Edited is what a message says from then on, by whoever sent it, who changed it on a
// platform. The message itself stays as it was once an agent was told of it, which then is
// told of this.
type Edited struct {
	// Of is the message as it was before. Its Event is always there.
	Of Reply `json:"of"`
	// Text, Files, Emoji and Named are all that the message has now, as in Message.
	Text  string      `json:"text"`
	Files []File      `json:"files,omitempty"`
	Emoji []File      `json:"emoji,omitempty"`
	Named []NamedFile `json:"named,omitempty"`
	// SameFiles says that Files and Named are those it had before.
	SameFiles bool `json:"same_files,omitempty"`
	Via       *Via `json:"via,omitempty"`
	// At is when that was by the platform's own clock, which tells what came first where
	// several accounts are told of the same.
	At time.Time `json:"at,omitzero"`
}

// In is a message with what this says it has now.
func (e Edited) In(m Message) Message {
	m.Marks = nil // nothing said on a platform has any
	m.Text, m.Files, m.Emoji, m.Named = e.Text, e.Files, e.Emoji, e.Named
	return m
}

// Now has the messages among some events say what they say since they were last edited, and
// returns which of them were. It is for whoever looks at them now: what an agent was told of
// is read as it was then.
func Now(ctx context.Context, db dbq.DBTX, all []Event) (map[int64]bool, error) {
	var ids []int64
	for _, e := range all {
		if e.Kind == KindMessage {
			ids = append(ids, e.ID)
		}
	}
	edited := map[int64]bool{}
	if len(ids) == 0 {
		return edited, nil
	}
	rows, err := dbq.New(db).LastEdits(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("how messages were edited: %w", err)
	}
	for _, r := range rows {
		i := slices.IndexFunc(all, func(e Event) bool { return e.ID == r.Message })
		var now Edited
		if err := json.Unmarshal(r.Payload, &now); err != nil {
			return nil, fmt.Errorf("how message %d was edited: %w", r.Message, err)
		}
		var m Message
		if err := all[i].Decode(&m); err != nil {
			return nil, err
		}
		if all[i].Payload, err = json.Marshal(now.In(m)); err != nil {
			return nil, err
		}
		edited[r.Message] = true
	}
	return edited, nil
}

// fresh are the files of a message that were not kept with one before, as a sticker of an
// agent's library is.
func fresh(files []File) []uuid.UUID {
	var ids []uuid.UUID
	for _, f := range files {
		if f.Sticker == nil || f.Sticker.Item == uuid.Nil {
			ids = append(ids, f.ID)
		}
	}
	return ids
}
