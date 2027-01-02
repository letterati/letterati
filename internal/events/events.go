// Package events records what happens, once each, and delivers it. A message
// is an event like any other.
package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
)

// Kinds, with the type of their payload.
const (
	KindLetter  = "letter"  // Letter
	KindMessage = "message" // Message
	KindNap     = "nap"     // Nap
	KindJoined  = "joined"  // Member, by whoever brought them in
	KindRemoved = "removed" // Member, by the user
	KindRenamed = "renamed" // Renamed
	KindStopped = "stopped" // Stopped
	KindPass    = "pass"    // Pass
	KindCommand = "command" // Command, by the agent that started it
	KindTurn    = "turn"    // Turn, by the coding agent
	// KindReminder is a Reminder, by the agent that set it.
	KindReminder = "reminder"
	// KindProgram is a Program, of the agent. Only that agent is told, and wakes.
	KindProgram = "program"
	// KindDaily is a Daily, of the agent. Only the user is told.
	KindDaily = "daily"
	// KindIM is an IM, of the agent. Only that agent is told.
	KindIM = "im"
	// KindRebuilt is a Rebuilt, of the agent. Only that agent is told.
	KindRebuilt = "rebuilt"
	// KindNamed is a Named, by whoever gave the agent its name. The user is told
	// and the other agents that are there, but not the agent itself.
	KindNamed = "named"
	// KindChanged is a Changed, of the agent. Only that agent is told.
	KindChanged = "changed"
	// KindAvatar is an Avatar, of the agent. Only that agent is told.
	KindAvatar = "avatar"
	// KindProfile is a Profile, of the agent that is told.
	KindProfile = "profile"
	// KindForward is a Forward, of the agent. Only that agent is told.
	KindForward = "forward"
	// KindTerminal is a Terminal, of the agent. Only that agent is told.
	KindTerminal = "terminal"
	// KindPaused is a Paused, by the user, who pauses an agent, and KindResumed a
	// Resumed, when it goes on. The other agents there are told too. The agent
	// itself is told of the second in its main conversation, and wakes.
	KindPaused  = "paused"
	KindResumed = "resumed"
	// KindGoodbye is a Goodbye, by the user. Only that agent is told, in its main
	// conversation, and wakes.
	KindGoodbye = "goodbye"
	// KindParted is a Parted, by the user, once a goodbye is over, wherever the agent
	// was. The other agents there are told, and the agent only by the next one.
	KindParted = "parted"
	// KindMet is a Met, by the user, who meets an agent again. It is told in its main
	// conversation, and wakes.
	KindMet = "met"
	// KindNudge is a Member, by the user, who asks that one to look at what it has
	// not seen. Of all who are there it alone is told, and wakes.
	KindNudge = "nudge"
	// KindAccess is an Access, of the agent. Only that agent is told.
	KindAccess = "access"
	// KindReplaced is a Replaced, of the agent. Only the user is told.
	KindReplaced = "replaced"
	// KindListener is a Listener, by the agent that listens. Only that agent is told.
	KindListener = "listener"
	// KindAwait is an Await, by the agent that waited. Only that agent was told. It is not
	// recorded any more.
	KindAwait = "await"
	// KindAway is an Away, by the agent that is told, and nobody else is.
	KindAway = "away"
	// KindInvited is an Invited, by the user, in the main conversation of the agent that
	// they brought into a group. That agent and the user are told.
	KindInvited = "invited"
	// KindGroup is a Group, of the agent. Only that agent is told.
	KindGroup = "group"
	// KindReaction is a Reaction, by whoever put it on a message or took it back. It is
	// told to the agents that are there and may find the message, and to no coding agent.
	KindReaction = "reaction"
	// KindEdited is an Edited, by whoever sent the message. It is told to the agents that
	// were told of the message, unless none had taken that in: then it says what it says now.
	KindEdited = "edited"
	// KindSecret is a Secret, by whoever asks the user for it. Only the user is told.
	KindSecret = "secret"
	// KindSecretSettled is a SecretSettled, by the user or whoever asked. That one is told, and
	// wakes.
	KindSecretSettled = "secret_settled"
)

// What a conversation is in which people from outside speak, as the database tells it
// (the function outside). It is empty for a main conversation and a room.
const (
	OutsidePrivate = "private"
	OutsideGroup   = "group"
)

// Letter is the first thing an agent ever hears: what the user wrote to
// wake it.
type Letter struct {
	To    string `json:"to"`
	Text  string `json:"text"`
	Sign  string `json:"sign,omitempty"`
	Place string `json:"place,omitempty"`
}

// Message is something said in a conversation: words, files, or both.
type Message struct {
	Text string `json:"text"`
	// Marks are the parts of the text that stand for something. JSON has them in the text,
	// as tags (Words).
	Marks []Mark `json:"-"`
	// Files are in the order they were given. What is in them is with
	// internal/files.
	Files []File `json:"files,omitempty"`
	// Emoji are the pictures of the custom emoji in the text, each once, as far as there are
	// any. The text has each as <emoji id="…">😽</emoji>, by Sticker.EmojiID and with the
	// emoji that it stands for, or, when an agent wrote it, as <emoji>name</emoji>, by
	// Sticker.Name.
	Emoji []File `json:"emoji,omitempty"`
	// To are the members it is for, where it names any. Whom it wakes goes by
	// that, and never by what the text says.
	To []uuid.UUID `json:"to,omitempty"`
	// All says that the user meant everybody in a room with several, and To is empty
	// then. A message of the user's with neither is from a room where only one was to
	// hear it, or from before there was this.
	All bool `json:"all,omitempty"`
	// Quote is the line of a file that the user speaks of, in an older message.
	Quote *Quote `json:"quote,omitempty"`
	// ReplyTo is the message that this one is a reply to; nil when it is none.
	ReplyTo *Reply `json:"reply_to,omitempty"`
	// Turn is what a coding agent did before it said this, at the end of a turn.
	Turn *Turn `json:"turn,omitempty"`
	// Continues says that an agent said this at once with the message before it, so
	// that the two count as speaking once. It is left out when it is not so, and the
	// queries ask whether it is there.
	Continues bool `json:"continues,omitempty"`
	// ForwardedFrom says that whoever sent it has only passed it on; nil when it is
	// their own.
	ForwardedFrom *Origin `json:"forwarded_from,omitempty"`
	// Via is where the user wrote it, or where it is sent as well when an agent
	// said it; nil for the web alone.
	Via *Via `json:"via,omitempty"`

	// The rest is only in private chats and groups. Whisper means that the user said it
	// to the agent, or the agent to the user, and that nobody else sees it: in a group
	// neither the people from outside nor another agent, and To has the agent when it is
	// the user's. It is left out when it is not so, and the queries ask whether it is there
	// (the function may_find).
	Whisper bool `json:"whisper,omitempty"`
	// Named are files that came along and were not fetched, and Unshown means that it
	// was something that is neither words nor a file.
	Named   []NamedFile `json:"named,omitempty"`
	Unshown bool        `json:"unshown,omitempty"`
	// Topic is the one of a group's topics that it was said in; nil in the main one, and
	// where there are none.
	Topic *Topic `json:"topic,omitempty"`
}

// Topic is a topic of a group on a messaging platform, by the platform's id for it. Name
// is empty when the platform did not tell it.
type Topic struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// Reply is a message that another one is a reply to, as it was when that was said. It is
// kept with the reply and never changes, since a context must not read otherwise later.
type Reply struct {
	// Event is that of the message. It is 0 when the conversation has no such message,
	// and the rest is then what a platform sent along of it, if anything.
	Event int64 `json:"event,omitempty"`
	// By is the member who said it: Nil when that is not known, and with System, which
	// says that these are Letterati's own words on a platform.
	By     uuid.UUID `json:"by,omitzero"`
	System bool      `json:"system,omitempty"`
	// Text is how it begins, on one line, or with Part all of what the user picked out
	// of it. Files are the names of what came with it.
	Text  string   `json:"text,omitempty"`
	Part  bool     `json:"part,omitempty"`
	Files []string `json:"files,omitempty"`
	// Sticker is what is known of the sticker that it was: its Format, which is empty when
	// nobody could see it, its Emoji, and the Name that an agent has it by. Nil for any
	// other message.
	Sticker *Sticker `json:"sticker,omitempty"`
	// Whisper and ForwardedFrom are as the message has them.
	Whisper       bool    `json:"whisper,omitempty"`
	ForwardedFrom *Origin `json:"forwarded_from,omitempty"`
}

// Reaction is what whoever it is by has on a message from then on: all of it, and not only
// what changed. What a platform did not take does not count.
type Reaction struct {
	// Emoji are in the order in which they were put there; none when all were taken back. A
	// custom one is written by its id, whoever put it there, and Pictures has the picture of
	// each of those, as far as there is one.
	Emoji    []string `json:"emoji,omitempty"`
	Pictures []File   `json:"pictures,omitempty"`
	// Of is the message. Its Event is always there.
	Of Reply `json:"of"`
	// Via is where it was put on it; nil for the web.
	Via *Via `json:"via,omitempty"`
	// At is when it was put there by the platform's own clock, which tells what came first
	// where several accounts are told of the same. It is zero for the web.
	At time.Time `json:"at,omitzero"`
	// Whisper is that of the message, and To are then all whom that is between: whoever may
	// not find it may not learn of this either, which the database asks of both in the same
	// way (the function may_find).
	Whisper bool        `json:"whisper,omitempty"`
	To      []uuid.UUID `json:"to,omitempty"`
}

const (
	// maxReplied is how much is kept of a message that is replied to, and maxPart of a
	// part that was picked out of it, in characters.
	maxReplied = 200
	maxPart    = 4000
)

// Clean makes a reply fit to be kept and its text to stand on one line.
func (r *Reply) Clean() {
	most := maxReplied
	if r.Part = r.Part && strings.TrimSpace(r.Text) != ""; r.Part {
		most = maxPart
	}
	r.Text = strings.Join(strings.Fields(oneLine(WithoutTags(r.Text, nil))), " ")
	if all := []rune(r.Text); len(all) > most {
		r.Text = string(all[:most]) + "…"
	}
}

// ReplyTo is a reply to an event, which is a message or a letter.
func ReplyTo(e Event, by uuid.UUID) (*Reply, error) {
	var m Message
	if e.Kind == KindLetter {
		// It cannot be read as a message: whom it is to is a name there.
		var l Letter
		if err := e.Decode(&l); err != nil {
			return nil, err
		}
		m.Text = l.Text
	} else if err := e.Decode(&m); err != nil {
		return nil, err
	}
	r := &Reply{Event: e.ID, By: by, Text: WithoutTags(m.Text, m.Emoji), Whisper: m.Whisper, ForwardedFrom: m.ForwardedFrom}
	for _, f := range m.Files {
		if f.Sticker != nil {
			r.Sticker = &Sticker{Format: f.Sticker.Format, Emoji: f.Sticker.Emoji, Name: f.Sticker.Name}
			continue
		}
		if f.Voice == VoiceSaid {
			continue // its words are there, and nobody gave it a name
		}
		r.Files = append(r.Files, f.Name)
	}
	for _, f := range m.Named {
		if f.Sticker {
			r.Sticker = &Sticker{Emoji: f.Emoji}
		} else if f.Name != "" {
			r.Files = append(r.Files, f.Name)
		}
	}
	r.Clean()
	return r, nil
}

// Origin is where a forwarded message was first, as far as the platform tells: with
// nothing in it, nobody knows. The names are chosen by whoever has them.
type Origin struct {
	// By is OriginUser or OriginAgent where it was one of the two in the conversation
	// who said it; empty for anybody else.
	By string `json:"by,omitempty"`
	// Kind is what the account is, one of the constants below.
	Kind string `json:"kind,omitempty"`
	Name string `json:"name,omitempty"`
	// Handle is the name that finds it on the platform, and Signature who signed it, in
	// a group or a channel.
	Handle    string `json:"handle,omitempty"`
	Signature string `json:"signature,omitempty"`
}

const (
	OriginUser  = "user"
	OriginAgent = "agent"

	OriginPerson  = "person"
	OriginBot     = "bot"
	OriginGroup   = "group"
	OriginChannel = "channel"
)

// NamedFile is a file of which nothing is known but its name, which is empty when it
// has none.
type NamedFile struct {
	Name    string `json:"name"`
	Voice   bool   `json:"voice,omitempty"`
	Sticker bool   `json:"sticker,omitempty"`
	// Emoji is the one that a sticker stands for, where the platform tells.
	Emoji string `json:"emoji,omitempty"`
}

// Quote is a line of a file where a coding agent works, as the user saw it. Only older messages
// have one: a Mark in the text has taken its place, and there can be several. Path is
// from the directory of that one if it is below it, or else absolute.
type Quote struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text,omitempty"`
	// Removed says that the line was in the file before it was changed, and that
	// Line counts there.
	Removed bool `json:"removed,omitempty"`
}

// oneLine leaves out what ends a line and what cannot be seen but moves the rest.
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return r
		case unicode.IsControl(r), unicode.In(r, unicode.Zl, unicode.Zp):
			return ' '
		case unicode.Is(unicode.Cf, r) && r != '\u200d': // that one holds emoji together
			return -1
		}
		return r
	}, strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "\uFFFD"))
}

// Via is a messaging platform. Its name is kept along with what was said, since
// nobody there may know it any more.
type Via struct {
	Platform string `json:"platform"`
	Name     string `json:"name"`
}

// MaxFiles is how many files one message may have.
const MaxFiles = 10

// File is what a message says of a file that is part of it, so that nobody has
// to look further to show the message, or to hand it on.
type File struct {
	ID uuid.UUID `json:"id"`
	// Number is what an agent calls it by.
	Number int64  `json:"number"`
	Name   string `json:"name"`
	// Type is what its first bytes say that it is, as image/png.
	Type string `json:"type"`
	Size int64  `json:"size"`
	// Width and Height are a picture's, as it is seen; zero when unknown.
	Width  int32 `json:"width,omitempty"`
	Height int32 `json:"height,omitempty"`
	// Copy is the type of the copy that a model can be shown; empty when it is
	// no picture, or none that the core can open.
	Copy string `json:"copy,omitempty"`
	// CopySize is how many bytes that has.
	CopySize int32 `json:"copy_size,omitempty"`
	// Voice says that this is a voice message of the user's, and what became of it:
	// VoiceHeard when the message has the words, or else why it has none, which is
	// VoiceSilent, VoiceLong, VoiceLate, VoiceFailed or an llm.ErrorKind. VoiceSaid says
	// that it is an agent's, which speaks the words of the message. Empty for any other file.
	Voice string `json:"voice,omitempty"`
	// Length is how long that of an agent is, in milliseconds.
	Length int64 `json:"length,omitempty"`
	// Sticker says what it is as a sticker or a custom emoji; nil for any other file. The
	// copy of one that moves is a still picture of it.
	Sticker *Sticker `json:"sticker,omitempty"`
}

// Sticker is what is known of a sticker, or of a custom emoji, besides its file.
type Sticker struct {
	// Format is one of the constants below, and Emoji the emoji that it stands for.
	Format string `json:"format"`
	Emoji  string `json:"emoji,omitempty"`
	// Platform is the one that it is from, by its name in the database, and empty for one
	// out of a Space. UniqueID is the id that its file has there for every account, EmojiID
	// that of a custom emoji, which is empty for a sticker, and Set the set it belongs to.
	Platform string `json:"platform,omitempty"`
	UniqueID string `json:"unique_id,omitempty"`
	EmojiID  string `json:"emoji_id,omitempty"`
	Set      string `json:"set,omitempty"`
	// Item is the one of the agent's library that an agent sent, and Name what it was
	// called there then.
	Item uuid.UUID `json:"item,omitzero"`
	Name string    `json:"name,omitempty"`
}

const (
	// StickerStatic is a picture, StickerAnimated a gzipped Lottie document, as Telegram
	// has them, and StickerVideo a WebM without sound.
	StickerStatic   = "static"
	StickerAnimated = "animated"
	StickerVideo    = "video"
)

// FileName makes what a file is called fit to be shown and to be one name in a
// directory: without a path, control characters and marks that turn the writing
// around, and short enough for every file system with its ending kept.
func FileName(s string) string {
	s = Clean(s)
	s = s[strings.LastIndexAny(s, `/\`)+1:]
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r), unicode.IsSpace(r), unicode.In(r, unicode.Zl, unicode.Zp):
			return ' '
		case unicode.Is(unicode.Cf, r) && r != '\u200d': // that one holds emoji together
			return -1
		}
		return r
	}, s)), " ")
	const most = 200 // bytes, of the 255 that are usual
	if len(s) > most {
		end := path.Ext(s)
		if len(end) > 20 {
			end = ""
		}
		s = strings.TrimSpace(strings.ToValidUTF8(s[:most-len(end)], "")) + end
	}
	if strings.Trim(s, ".") == "" {
		return "file"
	}
	return s
}

// Take locks files that are ready, for a message that will have them, and says
// what it is to say of them, in the order asked for. It reports false when one is
// not there, is part of another message, or is there twice.
func Take(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) ([]File, bool, error) {
	if len(ids) == 0 {
		return nil, true, nil
	}
	rows, err := dbq.New(tx).LockFiles(ctx, ids)
	if err != nil {
		return nil, false, fmt.Errorf("files for a message: %w", err)
	}
	out := make([]File, len(ids))
	for _, r := range rows {
		if i := slices.Index(ids, r.ID); r.State == "ready" {
			out[i] = FileOf(r)
		}
	}
	return out, !slices.ContainsFunc(out, func(f File) bool { return f.ID == uuid.Nil }), nil
}

// FileOf is a file as a message has it.
func FileOf(r dbq.File) File {
	f := File{ID: r.ID, Number: r.Number, Name: r.Name, Type: r.Type, Size: r.Size, Copy: r.CopyType, CopySize: r.CopySize}
	if r.Width != nil && r.Height != nil {
		f.Width, f.Height = *r.Width, *r.Height
	}
	return f
}

// What became of a voice message. Something else in the way is named as
// internal/llm does.
const (
	VoiceHeard = "heard"
	// VoiceSilent means that nobody speaks in it.
	VoiceSilent = "silent"
	// VoiceLong means that it is too long for the service, or for one message.
	VoiceLong = "long"
	// VoiceLate means that the words did not come in time.
	VoiceLate   = "late"
	VoiceFailed = "failed"
	// VoiceSaid is that of an agent. The queries ask for it by its name.
	VoiceSaid = "said"
)

// Turn is what a coding agent did until it rested, in brief and as it was when
// it did, so that a request to a model stays the same. It is an event of its own
// where the coding agent had no last word, and an agent is there to be told. The
// words are in internal/prompt; what the machine said is cleaned and cut.
type Turn struct {
	// ID is the beginning of the turn's own; empty when it did not begin.
	ID string `json:"id,omitempty"`
	// State is one of internal/codingagent/driver's, or TurnUnbegun.
	State string `json:"state"`
	// Problem is why it failed, or did not begin: one of the kinds in
	// internal/codingagent and its driver. Detail is what the vendor or the
	// machine said.
	Problem string `json:"problem,omitempty"`
	Detail  string `json:"detail,omitempty"`
	TookMS  int64  `json:"took_ms,omitempty"`
	// Commands is how many it ran, and Failed how many of these failed.
	Commands int `json:"commands,omitempty"`
	Failed   int `json:"failed,omitempty"`
	// Files are the first it changed, and More how many there are besides.
	Files []TurnFile `json:"files,omitempty"`
	More  int        `json:"more,omitempty"`
}

// TurnFile is a file that was changed, by its path from the directory the coding
// agent works in where it is within that.
type TurnFile struct {
	Path string `json:"path"`
	// Kind is create, change or delete.
	Kind    string `json:"kind"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
}

// TurnUnbegun means that the coding agent could not even begin.
const TurnUnbegun = "unbegun"

// Away is what waits for the user in rooms with a coding agent while they are at no page
// of the Web UI, for an agent to tell them of. It is told once.
type Away struct {
	Waits []Waits `json:"waits"`
}

// Waits is one thing that waits for the user: something that a coding agent asks them to
// approve or to enter, or the end of a turn that they gave it.
type Waits struct {
	Room uuid.UUID `json:"room"`
	// Topic is what the room was called when this was told, so that a request stays the
	// same.
	Topic string `json:"topic"`
	// By is what the coding agent is called, and Since when it began to wait.
	By    string    `json:"by"`
	Since time.Time `json:"since"`
	// Request is what is to be approved, a CodingRequest of internal/prompt; empty for the
	// end of a turn. That has Turn, and Last is what was said last in it.
	Request json.RawMessage `json:"request,omitempty"`
	Turn    *Turn           `json:"turn,omitempty"`
	Last    string          `json:"last,omitempty"`
	// Cut says that the request or Last is longer than it is here.
	Cut bool `json:"cut,omitempty"`
	// Secrets are what those are called that the user is to enter; empty for anything else.
	Secrets []string `json:"secrets,omitempty"`
}

// Secret is that the user is asked for something that no model may see. What it is and how it
// stands is with internal/secrets, by its id.
type Secret struct {
	Request uuid.UUID `json:"request"`
}

// SecretSettled is what became of something that the user was asked for. What they entered is
// in none of it.
type SecretSettled struct {
	Request uuid.UUID `json:"request"`
	Number  int64     `json:"number"`
	// Secrets is what each is called.
	Secrets []string `json:"secrets"`
	// State is one of the constants below.
	State string `json:"state"`
	// Files are those that were written, in the order of Secrets. The paths are whole for an
	// agent, with the Space before them. There may be some though the user declined: they were
	// written before the machine refused another.
	Files []string `json:"files,omitempty"`
	// The rest is of one that a command was to have. Space is what the Space is called, and
	// Command its beginning. ExitCode and Output are those of its end, or, when the user
	// declined, of the last time that it failed; Ran says that there are any. Hidden says that
	// it printed something that is not here, since nobody knows whether the secret is in it.
	Space    string `json:"space,omitempty"`
	Command  string `json:"command,omitempty"`
	Ran      bool   `json:"ran,omitempty"`
	ExitCode int    `json:"exit_code,omitempty"`
	Output   string `json:"output,omitempty"`
	Cut      bool   `json:"cut,omitempty"`
	Hidden   bool   `json:"hidden,omitempty"`
	// Room is what the room was called where it was asked for, when the agent is told
	// elsewhere.
	Room string `json:"room,omitempty"`
}

const (
	// SecretWritten means that they are in their files, and SecretTaken that the command had it
	// and ended well.
	SecretWritten = "written"
	SecretTaken   = "taken"
	// SecretDeclined means that the user does not enter it, and SecretWithdrawn that nobody
	// needs it any more.
	SecretDeclined  = "declined"
	SecretWithdrawn = "withdrawn"
)

// Member is who came into a room, went out of it or was nudged there.
type Member struct {
	Member uuid.UUID `json:"member"`
}

// Renamed is what a room is about from then on.
type Renamed struct {
	Topic string `json:"topic"`
}

// Stopped says that the user stopped whatever went on in a conversation just then.
// Private is a private chat, and Group a group; with Blocked the user blocked the external person. But is the
// member that archived the room it is in, which goes on with what it is at.
type Stopped struct {
	Private bool       `json:"private,omitempty"`
	Group   bool       `json:"group,omitempty"`
	Blocked bool       `json:"blocked,omitempty"`
	But     *uuid.UUID `json:"but,omitempty"`
}

// Pass is what an agent tells itself from one of its conversations in another.
// Between the main conversation and a room it is an event of the room, whichever way it
// goes.
type Pass struct {
	Text string `json:"text"`
	// ToMain means that it goes from the room to the main conversation. It is
	// left out when it does not, and the queries ask whether it is there.
	ToMain bool `json:"to_main,omitempty"`
	// Topic is what the room was called then, so that a request stays the same
	// when it is renamed.
	Topic string `json:"topic"`
	// Private means that it is no room but a private chat, and Topic the external person's name.
	// Group means that it is a group.
	Private bool `json:"private,omitempty"`
	Group   bool `json:"group,omitempty"`
	// Other is the room or private chat at the other end, when that is not the main
	// conversation. Such a pass is an event of both: this one is of the room that it goes
	// to, or with Out of the one that it comes from, and that is delivered to nobody. The
	// queries ask whether these are there.
	Other *Other `json:"other,omitempty"`
	Out   bool   `json:"out,omitempty"`
}

// Other is another room, and what it was called then. Private and Group are as in Pass.
type Other struct {
	ID      uuid.UUID `json:"id"`
	Topic   string    `json:"topic"`
	Private bool      `json:"private,omitempty"`
	Group   bool      `json:"group,omitempty"`
}

// Access tells an agent what the user decided on who may talk with it in private.
type Access struct {
	// Chat is the short id of the private chat that it is about, and Name and Platform
	// say with whom that is. They are empty when it is about everybody on whom nothing
	// is decided.
	Chat     string `json:"chat,omitempty"`
	Name     string `json:"name,omitempty"`
	Platform string `json:"platform,omitempty"`
	// Open says whether they may talk with the agent from now on, and Blocked that
	// the agent cannot write to them either.
	Open    bool `json:"open,omitempty"`
	Blocked bool `json:"blocked,omitempty"`
}

// Command is how a command of an agent's ended in a Space, after the call that
// started it was answered. Only that agent is told. What the machine said is
// cleaned and cut before it gets here; the words are in internal/prompt.
type Command struct {
	ID string `json:"id"`
	// Space is what the Space was called.
	Space string `json:"space"`
	// Command is its beginning.
	Command string `json:"command,omitempty"`
	// State is one of internal/space's, or one of the two below.
	State    string `json:"state"`
	ExitCode int    `json:"exit_code,omitempty"`
	// Reason is why it did not run, or why nobody saw it end, where the
	// machine says.
	Reason string `json:"reason,omitempty"`
	TookMS int64  `json:"took_ms,omitempty"`
	// Output is the end of what it printed, which is all of it unless Cut is
	// set. Size is how much that was, in bytes, and Path the file in the Space
	// that has it.
	Output string `json:"output,omitempty"`
	Size   int64  `json:"size,omitempty"`
	Path   string `json:"path,omitempty"`
	Cut    bool   `json:"cut,omitempty"`
	// Room is what the room was called that the command was started in, when
	// the agent is told elsewhere: it is not there any more.
	Room string `json:"room,omitempty"`
	// Code is there when it was no command in a Space but a call of the agent's own that went
	// on in the background, as at first only a program did that it wrote (run_js). Of the rest
	// it has the ID, how long it took and the Room, and Command is the beginning of what it
	// was given.
	Code *Code `json:"code,omitempty"`
}

// Code is what came of a call of an agent's that went on in the background.
type Code struct {
	// Tool is which was called; empty for run_js.
	Tool string `json:"tool,omitempty"`
	// Result is what the call would have been answered with: a line of facts, and below that
	// what there is to read.
	Result string `json:"result"`
	// Pictures are those that it shows the agent.
	Pictures []File `json:"pictures,omitempty"`
}

const (
	// CommandUnknown means that the machine knows nothing of the command.
	CommandUnknown = "unknown"
	// CommandGone means that the agent does not have the Space any more.
	CommandGone = "gone"
)

// Reminder is something an agent wanted to be woken for, at the time it chose.
// Only that agent is told, and the event happened when it was due.
type Reminder struct {
	// Number is what the agent calls it by.
	Number int32 `json:"number"`
	// Preset means that it is the one every agent has from the core.
	Preset bool      `json:"preset,omitempty"`
	Text   string    `json:"text"`
	SetAt  time.Time `json:"set_at"`
	// Repeat is one of internal/reminders', or an interval such as 1h, and Until the last
	// day it may come, as 2027-01-31, or the last minute, as 2027-01-31 Sun 18:00; both may
	// be empty.
	Repeat string `json:"repeat,omitempty"`
	Until  string `json:"until,omitempty"`
	// Next is when it comes again. One that repeats and has none came for the
	// last time.
	Next time.Time `json:"next,omitzero"`
	// Zone is the one it stays with; empty when it goes by the user's.
	Zone string `json:"zone,omitempty"`
	// LateMS is how long after its time it comes, where the core was away then.
	LateMS int64 `json:"late_ms,omitempty"`
	// Room is what the room was called that it was set in, when the agent is
	// told elsewhere: it is not there any more, or the room is archived.
	Room string `json:"room,omitempty"`
}

// Listener tells an agent that something it listens for has happened.
type Listener struct {
	// Number is what the agent calls it by, and Text what it wrote then. Once says that it
	// is over now.
	Number int32     `json:"number"`
	Text   string    `json:"text"`
	SetAt  time.Time `json:"set_at"`
	Once   bool      `json:"once,omitempty"`
	// Failed is what went wrong with its filter, so that it is over in any case.
	Failed string `json:"failed,omitempty"`
	// On is what it is, one of Listened, and By who said or did it; empty for the user.
	// Vouched says that this is an agent or a coding agent, and nobody from outside, who
	// chooses the name. It is missing in the older ones.
	On      string `json:"on"`
	By      string `json:"by,omitempty"`
	Vouched bool   `json:"vouched,omitempty"`
	// Message is what was said, or what somebody reacted to with Emoji; none when they took
	// that back. State is that of the turn that ended.
	Message int64    `json:"message,omitempty"`
	Emoji   []string `json:"emoji,omitempty"`
	State   string   `json:"state,omitempty"`
	// Said is how the message begins, or what the coding agent said last or went wrong with
	// it, and Cut that there is more. Files and Sticker are as in Reply. They are empty with
	// Here: it happened where the agent is told of this, and was told of that itself.
	Said    string   `json:"said,omitempty"`
	Cut     bool     `json:"cut,omitempty"`
	Files   []string `json:"files,omitempty"`
	Sticker *Sticker `json:"sticker,omitempty"`
	Here    bool     `json:"here,omitempty"`
	// ID and Topic are those of the conversation it happened in, or whom the private chat
	// is with.
	ID      string `json:"id"`
	Topic   string `json:"topic,omitempty"`
	Main    bool   `json:"main,omitempty"`
	Private bool   `json:"private,omitempty"`
	Group   bool   `json:"group,omitempty"`
	// Room is as in Reminder.
	Room string `json:"room,omitempty"`
}

// Await told an agent that something it waited for in a room had come true, or that it had
// waited for as long as it wanted to. Listeners have taken its place.
type Await struct {
	// Number is what the agent calls it by, and Text what it wrote then.
	Number int32     `json:"number"`
	Text   string    `json:"text"`
	SetAt  time.Time `json:"set_at"`
	// QuietMS is for how long nobody was to say anything in the room; 0 when it waited
	// for the coding agent there to stop.
	QuietMS int64 `json:"quiet_ms,omitempty"`
	// Every says that it waits on.
	Every bool `json:"every,omitempty"`
	// How is how the coding agent stopped: a state of a turn, or "asks" when it asked the
	// user to approve something. It is "expired" when nothing came true, and else empty.
	How string `json:"how,omitempty"`
	// Last is what was said last there, or what the coding agent asks for, By who said
	// it, and Cut that there is more of it.
	Last string `json:"last,omitempty"`
	By   string `json:"by,omitempty"`
	Cut  bool   `json:"cut,omitempty"`
	// Topic and ID are the room's that it waited for.
	Topic string `json:"topic"`
	ID    string `json:"id"`
	// Room is as in Reminder.
	Room string `json:"room,omitempty"`
}

// Program is what a program in a Space told an agent. The text comes from outside: it
// is never taken for something the user said.
type Program struct {
	Text string `json:"text"`
	// Space is what the Space was called.
	Space string `json:"space"`
	// Room is what the room was called that the program was started in, when the
	// agent is told elsewhere: the room is archived.
	Room string `json:"room,omitempty"`
}

// Daily says that an agent wakes by itself once a day from now on.
type Daily struct {
	// First is when it does for the first time.
	First time.Time `json:"first"`
}

// IM tells an agent what became of its account on a messaging platform, or of
// something it said that was sent there.
type IM struct {
	// What is one of the constants below.
	What string `json:"what"`
	Via  Via    `json:"via"`
	// Bot is what the agent's account is called there, and User the user's.
	Bot  string `json:"bot,omitempty"`
	User string `json:"user,omitempty"`
	// Unsent is how much of what the agent said was still to be sent, and now
	// is not.
	Unsent int `json:"unsent,omitempty"`
	// Text is the beginning of what did not arrive, or File the name of the file,
	// and Reason why: one of those in internal/im. Detail is what the platform said.
	Text   string `json:"text,omitempty"`
	File   string `json:"file,omitempty"`
	Reason string `json:"reason,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Aloud says that Text was a voice message.
	Aloud bool `json:"aloud,omitempty"`
	// Sticker is what the agent called the sticker that this is about, in the place of File,
	// and Astray are the names of the custom emoji that arrived as plain ones.
	Sticker string   `json:"sticker,omitempty"`
	Astray  []string `json:"astray,omitempty"`
	// Rest says that it was a reply, and that what the agent said at once with it was
	// not sent either.
	Rest bool `json:"rest,omitempty"`
	// Of is the message that the agent put Emoji on, or, where that is empty, wanted to
	// take its own back from; nil when this is about something else.
	Emoji string `json:"emoji,omitempty"`
	Of    *Reply `json:"of,omitempty"`
}

const (
	IMConnected    = "connected"
	IMPaired       = "paired"
	IMUnpaired     = "unpaired"
	IMDisconnected = "disconnected"
	IMNotArrived   = "not_arrived"
	// IMAstray means that something arrived, but not as it was meant: a sticker as a file, or
	// custom emoji as the emoji that they stand for.
	IMAstray = "astray"
	// IMNotReacted means that a reaction did not arrive. What the message had from the
	// agent before is still there. The queries ask for it by its name.
	IMNotReacted = "not_reacted"
)

// Rebuilt tells an agent that a Space it has is a new container: only the home
// directory is what it was. With Empty it is a new machine, and nothing is.
type Rebuilt struct {
	// Space is what the Space was called.
	Space string `json:"space"`
	Empty bool   `json:"empty,omitempty"`
}

// Named is what an agent is called from then on, as it was written.
type Named struct {
	Agent uuid.UUID `json:"agent"`
	From  string    `json:"from"`
	To    string    `json:"to"`
}

// Forward tells an agent what the user has done about its port forwards.
type Forward struct {
	About string `json:"about"`
	// Names are those it is about: one, unless they ended with a Space, whose name
	// is Space.
	Names []string `json:"names"`
	Space string   `json:"space,omitempty"`
}

// What a Forward is about.
const (
	ForwardClosed  = "closed"
	ForwardPublic  = "public"
	ForwardPrivate = "private"
	// ForwardsEnded means that the Space was taken back or deleted, or is given in
	// another way now.
	ForwardsEnded = "ended"
)

// Terminal tells an agent that the user is at the terminal of a Space that it has to
// itself: they opened it, or came back after a while. What they do there it is not told.
type Terminal struct {
	// Space is what the Space is called.
	Space string `json:"space"`
}

// Invited says that the user has brought an agent into a group on a messaging platform,
// where nothing is decided on it yet.
type Invited struct {
	// Group is the group's conversation, and Name and Platform what the group and the
	// platform are called.
	Group    uuid.UUID `json:"group"`
	Name     string    `json:"name"`
	Platform string    `json:"platform"`
}

// Group tells an agent what the user has decided on it in a group, in its main
// conversation, or, in the group, how they have changed what it keeps about that.
type Group struct {
	// Group, Name and Platform are as in Invited.
	Group    uuid.UUID `json:"group"`
	Name     string    `json:"name"`
	Platform string    `json:"platform"`
	// Access is what was decided, as internal/rooms has it; empty when that was taken back.
	Access string `json:"access,omitempty"`
	// Keeps is what the agent keeps about the group from then on, and may be empty; nil
	// when this is about the access.
	Keeps *string `json:"keeps,omitempty"`
}

// Changed tells an agent what the user has changed about it, and nothing of what
// stays.
type Changed struct {
	// Version is the one of the agent that came of it; 0 when only the handle changed,
	// which is no part of a version.
	Version int `json:"version"`
	// From and To are what it was called and is called; empty when that stays.
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`
	// About is what became of the words on who it is: ChangedPartly, ChangedAnew,
	// ChangedNone, or empty when they stay. The words themselves stand where they always
	// do, and Edits are the parts that changed, if only some did.
	About string `json:"about,omitempty"`
	Edits []Edit `json:"edits,omitempty"`
	// UserName is what it calls the user from then on, and may be empty; nil when
	// that stays. OldUserName is what it called them before.
	UserName    *string `json:"user_name,omitempty"`
	OldUserName string  `json:"old_user_name,omitempty"`
	// Restored is the version that the user took this from; 0 when they wrote it.
	Restored int `json:"restored,omitempty"`
	// Hue is the colour it has from then on; nil when that stays.
	Hue *Recoloured `json:"hue,omitempty"`
	// Public is its public memory from then on, and may be empty; nil when that stays.
	Public *string `json:"public,omitempty"`
	// Handle is the new one, and empty when there is none any more; nil when that
	// stays. OldHandle is the one before.
	Handle    *string `json:"handle,omitempty"`
	OldHandle string  `json:"old_handle,omitempty"`
	// Stale says that programs the agent started in its Spaces go by a name or handle
	// that is not its own any more.
	Stale bool `json:"stale,omitempty"`
}

// Edit is a part of a text that was another one, or that came or went: then the first or
// the second is empty.
type Edit struct {
	Was string `json:"was,omitempty"`
	Now string `json:"now,omitempty"`
}

// Recoloured is a change of colour, by its hue; nil is none.
type Recoloured struct {
	From *int `json:"from"`
	To   *int `json:"to"`
}

// Profile tells an agent what the user has changed about themselves. What stays is nil.
type Profile struct {
	Name     *Edit `json:"name,omitempty"`
	TimeZone *Edit `json:"time_zone,omitempty"`
	Bio      *Edit `json:"bio,omitempty"`
}

// Calls is what the agent calls the user from then on, where that changed.
func (c Changed) Calls() string {
	if c.UserName == nil {
		return ""
	}
	return *c.UserName
}

// NewPublic is the agent's public memory from then on, where that changed.
func (c Changed) NewPublic() string {
	if c.Public == nil {
		return ""
	}
	return *c.Public
}

// NewHandle is the agent's handle from then on, where that changed.
func (c Changed) NewHandle() string {
	if c.Handle == nil {
		return ""
	}
	return *c.Handle
}

const (
	ChangedPartly = "partly"
	ChangedAnew   = "anew"
	ChangedNone   = "none"
)

// Avatar tells an agent that the user has changed its avatar, or their own.
type Avatar struct {
	// OfUser says that it is the user's own.
	OfUser  bool `json:"of_user,omitempty"`
	Version int  `json:"version"`
	// RestoredFrom is the earlier version that was brought back; 0 when it is a new one.
	RestoredFrom int `json:"restored_from,omitempty"`
	// File is the picture; nil when there is none any more.
	File *File `json:"file,omitempty"`
}

// Paused says whom the user has paused.
type Paused struct {
	Agent uuid.UUID `json:"agent"`
}

// Resumed says who goes on after a pause.
type Resumed struct {
	Agent uuid.UUID `json:"agent"`
	// Since is when it was paused.
	Since time.Time `json:"since"`
}

// Replaced says that another model than the first of an agent's list answers from then
// on, since the first one needs the user.
type Replaced struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	// Kind is why, as internal/llm calls it, and Name what the user calls the provider, if
	// it is a compatible one.
	Kind string `json:"kind"`
	Name string `json:"name,omitempty"`
	// By is the model that answers, and ByProvider whose it is.
	By         string `json:"by"`
	ByProvider string `json:"by_provider"`
}

// GoodbyeWithin is how long an agent has at most between the user saying goodbye
// and the two having parted, whatever it is still doing then.
const GoodbyeWithin = 15 * time.Minute

// Goodbye tells an agent that the user says goodbye to it.
type Goodbye struct {
	// Words is the message the user said with it; 0 when there is none.
	Words int64 `json:"words,omitempty"`
}

// Parted says from whom the user has parted. The rest is written down only in that
// agent's main conversation, for when they meet again.
type Parted struct {
	Agent uuid.UUID `json:"agent"`
	Ended
}

// Met says whom the user has met again.
type Met struct {
	Agent uuid.UUID `json:"agent"`
	// Since is when the user had said goodbye.
	Since time.Time `json:"since"`
	Ended
}

// Ended is what came to an end when the user and an agent parted, by what it was
// called then.
type Ended struct {
	// Reminders and Listeners are those that were cancelled, Spaces those
	// that were taken back, Forwards the names of the port forwards that were closed,
	// Archived the rooms where nobody else was, and Left the others it was in.
	Reminders []string `json:"reminders,omitempty"`
	Listeners []string `json:"awaits,omitempty"` // called so before there were any
	Spaces    []string `json:"spaces,omitempty"`
	Forwards  []string `json:"forwards,omitempty"`
	Archived  []string `json:"archived,omitempty"`
	Left      []string `json:"left,omitempty"`
	// Unaware means that the agent never read that the user said goodbye: it was
	// paused, or its model could not be reached. Words are what the user said then.
	Unaware bool   `json:"unaware,omitempty"`
	Words   string `json:"words,omitempty"`
}

// Nap tells an agent that nobody has said anything for a while, so that it may
// look back. It belongs to no conversation, and no page is told of it.
type Nap struct {
	// Text is what the agent is told, kept so that a request stays the same
	// when the core words it otherwise one day.
	Text string `json:"text"`
}

// Clean leaves out what Postgres cannot keep, and the space around it.
func Clean(s string) string {
	return strings.TrimSpace(strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), ""))
}

// Zone is a zone's name, or nothing when there is no such zone.
func Zone(tz string) string {
	if _, err := time.LoadLocation(tz); err != nil {
		return ""
	}
	return tz
}

// Event is something that happened.
type Event struct {
	ID   int64
	Kind string
	// Conversation is Nil for what happened in none.
	Conversation uuid.UUID
	// Author is the person or the coding agent who did it; Nil when nobody
	// did.
	Author uuid.UUID
	// ByUser, and ByExternal for somebody who is not the user (internal/rooms), are told
	// by After, Before and internal/timeline only.
	ByUser     bool
	ByExternal bool
	Payload    json.RawMessage
	// RequestID is what whoever did it called it.
	RequestID string
	At        time.Time
	// TZ is the zone it happened in; empty when that is unknown.
	TZ string
}

// Decode reads the payload into the type of the event's kind.
func (e Event) Decode(v any) error {
	if err := json.Unmarshal(e.Payload, v); err != nil {
		return fmt.Errorf("event %d: %w", e.ID, err)
	}
	return nil
}

// Members are those the payload speaks of.
func (e Event) Members() ([]uuid.UUID, error) {
	switch e.Kind {
	case KindMessage:
		var m Message
		err := e.Decode(&m)
		if m.ReplyTo != nil && m.ReplyTo.By != uuid.Nil {
			return append(slices.Clone(m.To), m.ReplyTo.By), err
		}
		return m.To, err
	case KindReaction:
		var r Reaction
		err := e.Decode(&r)
		if r.Of.By != uuid.Nil {
			return append(slices.Clone(r.To), r.Of.By), err
		}
		return r.To, err
	case KindEdited:
		var m Edited
		err := e.Decode(&m)
		if m.Of.By != uuid.Nil {
			return []uuid.UUID{m.Of.By}, err
		}
		return nil, err
	case KindJoined, KindRemoved, KindNudge:
		var m Member
		err := e.Decode(&m)
		return []uuid.UUID{m.Member}, err
	}
	return nil, nil
}

// New is an event to record.
type New struct {
	// RequestID makes it count once.
	RequestID string
	Kind      string
	// Conversation is Nil for what happens in none.
	Conversation uuid.UUID
	// Author is the member who did it; Nil when nobody did.
	Author  uuid.UUID
	Payload any
	At      time.Time
	TZ      string
	// BecauseOf is what happened that an agent is told of this for; 0 when it is nothing
	// but itself.
	BecauseOf int64
}

// Record records an event. It reports false when its request id is known:
// then nothing happened.
func Record(ctx context.Context, tx pgx.Tx, n New) (int64, bool, error) {
	payload, err := json.Marshal(n.Payload)
	if err != nil {
		return 0, false, err
	}
	if err := dbq.New(tx).LockInstallation(ctx); err != nil {
		return 0, false, fmt.Errorf("record event %s: %w", n.RequestID, err)
	}
	var because *int64
	if n.BecauseOf != 0 {
		because = &n.BecauseOf
	}
	id, err := dbq.New(tx).InsertEvent(ctx, dbq.InsertEventParams{
		RequestID: n.RequestID, Kind: n.Kind, ConversationID: some(n.Conversation), AuthorID: some(n.Author),
		Payload: payload, OccurredAt: n.At, Tz: n.TZ, BecauseOf: because,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("record event %s: %w", n.RequestID, err)
	}
	var ids []uuid.UUID
	switch m := n.Payload.(type) {
	case Message:
		ids = fresh(m.Files)
	case Edited:
		if !m.SameFiles {
			ids = fresh(m.Files)
		}
	}
	if len(ids) > 0 {
		kept, err := dbq.New(tx).KeepFiles(ctx, dbq.KeepFilesParams{EventID: &id, Ids: ids})
		if err == nil && int(kept) != len(ids) {
			err = fmt.Errorf("only %d of its %d files were there", kept, len(ids)) // whoever calls has taken them
		}
		if err != nil {
			return 0, false, fmt.Errorf("record event %s: %w", n.RequestID, err)
		}
	}
	return id, true, nil
}

func some(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

// Deliver puts an event into a member's inbox, where it waits for the next
// reason to wake.
func Deliver(ctx context.Context, tx pgx.Tx, event int64, member uuid.UUID) error {
	return deliver(ctx, tx, dbq.DeliverParams{EventID: event, MemberID: member})
}

func deliver(ctx context.Context, tx pgx.Tx, d dbq.DeliverParams) error {
	if err := dbq.New(tx).Deliver(ctx, d); err != nil {
		return fmt.Errorf("deliver event %d: %w", d.EventID, err)
	}
	if d.DueAt == nil {
		return nil
	}
	if err := dbq.New(tx).SettleWake(ctx, d.MemberID); err != nil {
		return fmt.Errorf("schedule a wake: %w", err)
	}
	return nil
}

// Hold puts an event into the inbox of a coding agent that it is for. That one has no
// wakes: whoever looks after it finds what it has to turn to there.
func Hold(ctx context.Context, tx pgx.Tx, event int64, member uuid.UUID) error {
	return deliver(ctx, tx, dbq.DeliverParams{EventID: event, MemberID: member, Wakes: true})
}

// Wake delivers an event and wakes the member at a time, or with a wake that
// comes before it.
func Wake(ctx context.Context, tx pgx.Tx, event int64, member uuid.UUID, at time.Time) error {
	return deliver(ctx, tx, dbq.DeliverParams{EventID: event, MemberID: member, Wakes: true, DueAt: &at})
}

const (
	// longest is how many times as long as the quiet that something waits for it
	// waits at most, or a place that is never quiet would never wake anybody.
	longest = 5
	// anew is how many times the longest interval nothing has to have come for intervals to
	// begin with the shortest again. Once would not do: what goes on without end wakes a
	// member just as often as that.
	anew = 2
)

// Bring delivers an event and wakes the member in the way that it is to, but not
// before some time.
func Bring(ctx context.Context, tx pgx.Tx, event int64, member uuid.UUID, w Waking, now, earliest time.Time) error {
	switch {
	case w.How == WakeNever:
		return Deliver(ctx, tx, event, member)
	case w.How == WakeQuiet && earliest.Before(now.Add(w.Quiet)):
		due, latest, secs := now.Add(w.Quiet), now.Add(longest*w.Quiet), int32(w.Quiet/time.Second) //nolint:gosec // at most a day
		if err := dbq.New(tx).PutOff(ctx, dbq.PutOffParams{MemberID: member, QuietSeconds: secs, DueAt: &due, Now: &now}); err != nil {
			return fmt.Errorf("put a wake off: %w", err)
		}
		return deliver(ctx, tx, dbq.DeliverParams{EventID: event, MemberID: member, Wakes: true, DueAt: &due, QuietSeconds: &secs, LatestAt: &latest})
	case w.How == WakeSlow:
		return slowly(ctx, tx, event, member, w, now, earliest)
	case earliest.Before(now):
		earliest = now
	}
	return Wake(ctx, tx, event, member, earliest)
}

// slowly does so at intervals. What comes while a wake for its like is still to come waits
// for that one.
func slowly(ctx context.Context, tx pgx.Tx, event int64, member uuid.UUID, w Waking, now, earliest time.Time) error {
	last, err := dbq.New(tx).LastSlow(ctx, dbq.LastSlowParams{MemberID: member, SlowFor: w.For})
	none := errors.Is(err, pgx.ErrNoRows)
	if err != nil && !none {
		return fmt.Errorf("when member %s was to wake last: %w", member, err)
	}
	due, gap := now, time.Duration(0)
	switch was := time.Duration(last.GapSeconds) * time.Second; {
	case none, w.MaxGap > 0 && (last.Spoken || now.Sub(last.DueAt) > anew*w.MaxGap):
	case last.Waiting:
		due, gap = last.DueAt, was
	default:
		if gap = w.Gap; w.MaxGap > 0 {
			gap = min(max(gap, 2*was), w.MaxGap)
		}
		// It may have seen that one before it was to wake for it.
		if due = last.DueAt; due.After(now) {
			due = now
		}
		due = due.Add(gap)
	}
	for _, at := range []time.Time{now, earliest} {
		if due.Before(at) {
			due = at
		}
	}
	secs := int32(gap / time.Second) //nolint:gosec // at most a day
	return deliver(ctx, tx, dbq.DeliverParams{EventID: event, MemberID: member, Wakes: true, DueAt: &due, SlowFor: &w.For, GapSeconds: &secs})
}

// After lists the first events behind one, of all conversations, in order. Like
// Before it is for the user, who is not told of an agent's commands,
// reminders, messaging accounts and the like.
func After(ctx context.Context, db dbq.DBTX, id int64, most int) ([]Event, error) {
	rows, err := dbq.New(db).EventsAfter(ctx, dbq.EventsAfterParams{After: id, Most: int32(most)}) //nolint:gosec // a page
	if err != nil {
		return nil, fmt.Errorf("events after %d: %w", id, err)
	}
	out := make([]Event, len(rows))
	for i, r := range rows {
		out[i] = FromRow(r.Event, r.Author)
		out[i].ByUser, out[i].ByExternal = r.ByUser, r.ByExternal
	}
	return out, nil
}

// Before lists the last events of a conversation before one of them, in
// order, and whether there are more before those. An id of 0 is the end of the
// conversation.
func Before(ctx context.Context, db dbq.DBTX, conversation uuid.UUID, id int64, most int) ([]Event, bool, error) {
	rows, err := dbq.New(db).EventsBefore(ctx, dbq.EventsBeforeParams{ConversationID: &conversation, Before: id, Most: int32(most) + 1}) //nolint:gosec // a page
	if err != nil {
		return nil, false, fmt.Errorf("events of conversation %s: %w", conversation, err)
	}
	more := len(rows) > most
	rows = rows[:min(len(rows), most)]
	out := make([]Event, len(rows))
	for i, r := range rows {
		e := FromRow(r.Event, r.Author)
		e.ByUser, e.ByExternal = r.ByUser, r.ByExternal
		out[len(rows)-1-i] = e
	}
	return out, more, nil
}

// FromRow is an event as stored, with the person who did it.
func FromRow(r dbq.Event, author *uuid.UUID) Event {
	e := Event{ID: r.ID, Kind: r.Kind, RequestID: r.RequestID, Payload: r.Payload, At: r.OccurredAt, TZ: r.Tz}
	if r.ConversationID != nil {
		e.Conversation = *r.ConversationID
	}
	if author != nil {
		e.Author = *author
	}
	return e
}
