// Package im lets an agent talk with the user on messaging platforms. What is
// said there is said in the agent's main conversation: it comes in as anything
// the user says, and what the agent answers is sent there. So is what it says
// while the user is not at the web.
//
// This package knows no platform. Each has an adapter in a package below, which
// receives, sends and writes as that platform wants it, and says what that can
// take. How an account is connected differs too much to be the same for all: an
// adapter has functions of its own for that, and only what comes of it is given
// to Service.Connect.
//
// Files go along both ways. None is in memory as a whole: what comes in goes to
// the storage before the message that has it is written down, and what goes out
// is a message of its own, read from there while it is sent. What the user says in a
// voice message is written down with it, as the words of the message.
//
// Others can write to an account too, once the user is known there. What they say
// belongs to a private chat (internal/rooms), of which the user decides whether the
// agent is told. Nobody is fetched a file from or listened to who may not talk with
// it, and nothing but what the agent says ever goes to them (external.go).
//
// What comes in is written down together with how far the adapter has received,
// and what goes out before a platform is asked. So a core killed at any moment
// takes nothing twice, and sends nothing twice where that cannot be undone.
package im

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/notices"
	"github.com/letterati/letterati/internal/presence"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/speech"
	"github.com/letterati/letterati/internal/vault"
)

// Adapter speaks with one platform.
type Adapter interface {
	// Name is what the platform is called where the account of a credential is, for
	// one that has more than one name, and without a credential what it is called
	// in general. Feishu has another name in Chinese, which whoever tells of it
	// has to know; the others have one in every language.
	Name(credential []byte) string
	Limits() Limits
	// Receive takes in what is said to an account until ctx ends or something is
	// in the way, and returns that; Service calls it again after a while. It
	// calls take each time something came, and with nothing as soon as it knows
	// that the account can receive. What take was given counts once it returns
	// nil; after an error Receive returns that. While files are fetched take may
	// be at it for long.
	Receive(ctx context.Context, c Connection, take Take) error
	// Send sends one message. It is not called again before it has returned. How
	// long words may take is the adapter's to say; with a file ctx ends when
	// nothing of that moves any more.
	Send(ctx context.Context, c Connection, m Outgoing) Answer
	// React puts a reaction on a message, or takes back the one the account has there. Done
	// twice it is as done once, so what may have arrived is asked again.
	React(ctx context.Context, c Connection, r Reaction) Answer
	// Rename gives the account another name, unless it has that already. The answer is
	// Sent once it was done, Refused when the platform does not want it, and otherwise
	// it is asked again. With a Detail the user is told that it has not worked so far,
	// also when it is NotNow.
	Rename(ctx context.Context, c Connection, name string) Answer
	// SetAvatar gives the account another picture, a square JPEG, and answers as Rename
	// does. It cannot tell which one the account has, so it is only called for one that
	// the platform was not given yet, or of which nobody knows whether it was.
	SetAvatar(ctx context.Context, c Connection, picture Upload) Answer
	// CustomEmoji are these custom emoji of the platform, by their ids, to be fetched: those
	// that there are. A text and a reaction have them by their ids alone.
	CustomEmoji(ctx context.Context, c Connection, ids []string) ([]Attachment, error)
	// Leave has the account leave a group. The answer is Sent also when it is not there.
	Leave(ctx context.Context, c Connection, group string) Answer
	// HearsGroups asks whether the account is given all that is said in its groups, and
	// not only what is said to it. What that takes is set by the user on the platform.
	HearsGroups(ctx context.Context, c Connection) (bool, error)
}

// Take is given what came, in order, and what Connection.Cursor is to be from
// then on; empty leaves it as it is. A message may be given again, however long
// after: it counts once.
type Take func(ctx context.Context, came []Incoming, cursor string) error

// Limits are what a platform can take.
type Limits struct {
	// Text is how long a message may be, as Size counts it.
	Text int
	Size func(string) int
	// Repeat is for how long the platform knows Outgoing.Key: asked again with
	// the same one within that time, it does not send a second message. 0 when it
	// knows none.
	Repeat time.Duration
	// Takes says whether the platform takes a file, by its size.
	Takes func(events.File) bool
	// Stickers says whether an account can send stickers of a format, and Emoji whether it
	// can send custom emoji of this platform within words. Whether the platform lets this
	// account do so is only known when it does.
	Stickers func(format string) bool
	Emoji    bool
	// Reacts says whether an account can put an emoji on a message there, however that is
	// written (with U+FE0F behind it, or without).
	Reacts func(emoji string) bool
}

// Connection is an account as its adapter uses it.
type Connection struct {
	// Account is the platform's own id for it.
	Account    string
	Credential []byte
	// Cursor is what the adapter last gave to Take, or else Answer.Cursor; empty
	// at first, and always for an adapter that needs none.
	Cursor string
}

// Person is an account of somebody's on a platform. It is written to by its id.
// Not every platform tells what somebody is called.
type Person struct {
	ID, Name, Handle string
	// Key is the same whichever of the agents they write to; empty when ID is.
	Key string
	// Bot says that it is an account like those of the agents. Who speaks in a group in
	// the name of the group or of a channel is that, with an id nobody else has: it is not
	// known who it was.
	Bot bool
}

// Bot is an account an agent has on a platform.
type Bot struct {
	Platform string
	// Account is the platform's own id for it, Name what it is called, and Handle
	// the name that finds it there, if it has one.
	Account, Name, Handle string
	Credential            []byte
}

// Incoming is a message to an account: from one person to it alone, or one that was said
// in a group it is in. It may also be that the account came into a group or left it, or
// that a group is known by another id now.
type Incoming struct {
	// ID is the platform's own, and the same whenever it brings this message.
	ID   string
	From Person
	At   time.Time
	Text string
	// Files are what came along, in order.
	Files []Attachment
	// Secret is what a link carried that the person came by (Service.Link).
	Secret string
	// Other means that it is something besides words and files, and Group what several
	// of these have in common that were sent as one.
	Other bool
	Group string
	// Forwarded is where it was first, when the person has only passed it on; nil when
	// it is their own.
	Forwarded *Origin
	// ReplyTo is the message that it is a reply to; nil when it is none.
	ReplyTo *Replied

	// In is the group it was said in; nil when it was said to the account alone. The rest
	// is only for groups.
	In *Group
	// Meant says that it names the account, or is a reply to something the account said.
	Meant bool
	// ToAll says that it names all who are in the group.
	ToAll bool
	// Topic is the one of the group's topics that it was said in; nil in the main one, and
	// where there are none.
	Topic *Topic
	// Stands says that this is no message: the account has come into the group, or, when
	// it is false there, has left it. From is then who did that. When only In.Was is set
	// it is no message either.
	Stands *bool
	// Reacted says that this is no message either: From has put a reaction on one or taken it
	// back. In may be nil also when that is in a group, where the platform does not tell it.
	Reacted *Reacted
	// Edited says that this is no new message either: From has changed the one that the
	// platform knows by this id, as Incoming had it. Text and Files are all that it has now, At
	// is when that was, and the rest is as it was before.
	Edited string
}

// Reacted is what somebody did about the reactions on a message.
type Reacted struct {
	// Message is the platform's id of it, as Incoming or Answer had it.
	Message string
	// All are those that they have on it now, where the platform tells all of them. Where it
	// tells only what changed, Changed is set, and All is what they put on it, or, with
	// Removed, took back. A custom one is written as in a text, by its id; the emoji that it
	// stands for may be left out.
	All              []string
	Changed, Removed bool
}

// Reaction is what an account has on a message from now on.
type Reaction struct {
	// To, Group and Message are as Outgoing has them, Message as its ReplyTo.
	To      string
	Group   bool
	Message string
	// Emoji is one that Limits.Reacts takes, or a custom one that is on the message already,
	// by its id as in a text; empty to take back what is there.
	Emoji string
	// Had is Answer.ID of the reaction that the account put on it before, if that arrived.
	Had string
	// Again says that this was asked before, and that it may have arrived then.
	Again bool
}

// Group is a group that an account is in, on a platform.
type Group struct {
	// ID is the platform's own, and the same for every account.
	ID, Name string
	// Was is the id it had before this one, when that has just changed: messages have
	// other ids since then.
	Was string
	// Apart says that every account knows a message there by another id. Otherwise the
	// ID of Incoming is the same for all.
	Apart bool
}

// Topic is a topic of a group. Name is empty when the platform does not tell it with
// every message.
type Topic struct{ ID, Name string }

// Replied is a message that another one is a reply to, as the platform tells of it. ID is
// the one that Incoming or Answer had. The rest is for when Letterati does not know that:
// Text is empty where the platform does not tell it, and Own says that the person wrote
// it, and not the account. In a group From is who did, where the platform tells: it may
// be neither of the two.
type Replied struct {
	ID, Text string
	From     *Person
	// Part is what the person picked out of it, if they did not reply to all of it.
	Part      string
	Own       bool
	Forwarded *Origin
}

// Origin is where a forwarded message was first. Account is the platform's own id of
// who said it, and Kind one of those that events.Origin has; whatever the platform
// does not tell is empty.
type Origin struct{ Account, Kind, Name, Handle, Signature string }

// Attachment is a file as a platform has it.
type Attachment struct {
	// Name is what it is called; empty when it has no name there.
	Name string
	// Voice says that it is what the person recorded there to be heard as a message,
	// and not a recording of anything else.
	Voice bool
	// Sticker is what it is as a sticker or a custom emoji; nil for any other. Sent is what
	// the account has to call it by to send it again, and Still opens a still picture of one
	// that moves, if the platform has one.
	Sticker *events.Sticker
	Sent    string
	Still   func(ctx context.Context) (io.ReadCloser, int64, error)
	// Open begins to fetch it, and tells its size, or -1. An error is ErrTooBig or
	// ErrNoFile where that is certain. The reader ends with ctx.
	Open func(ctx context.Context) (io.ReadCloser, int64, error)
}

var (
	// ErrTooBig means that a platform does not give out a file since it is too big.
	ErrTooBig = errors.New("the platform gives out no file as big as this")
	// ErrNoFile means that it does not for another reason, and never will.
	ErrNoFile = errors.New("the platform does not give out this file")
)

// Upload is a file to be sent. One whose Voice is events.VoiceSaid is a voice message, in
// Opus and as long as Length says. When the platform does not take it as one the answer is
// Refused, and it is sent as nothing else.
type Upload struct {
	events.File
	// Sent is what the account called it when it last sent this file as a sticker, or was
	// given it; empty when it never was. When the platform does not know that any more, the
	// file is uploaded.
	Sent string
	// Open reads it from the beginning, as often as it is called.
	Open func(ctx context.Context) (io.ReadCloser, error)
}

// Outgoing is a message to a person, or to a group.
type Outgoing struct {
	To string
	// Group says that To is a group, and Topic is the one of its topics that it is for, by
	// Topic.ID; empty for the main one. As a reply it goes to where that message is.
	Group bool
	Topic string
	// Key is the same each time this message is sent.
	Key string
	// ReplyTo is the platform's id, as Incoming or Answer had it, for the message that this
	// one is a reply to; empty when it is none. Where that is not there any more, the
	// answer is Refused for ReasonOriginal, and nothing is sent without it.
	ReplyTo string
	// Text is Markdown, and no longer than the platform takes. A custom emoji stands in it
	// as in events.Message, always with its id.
	Text string
	// Doors are the rooms that Text ends with a link to, and Without is what it says without
	// those links, for a platform that shows them as buttons. Whatever it cannot show so, it
	// sends Text of, which has all of them. What the core says may have the page of a secret
	// that the user is to enter in the place of a room.
	Doors   []Door
	Without string
	// System means that the core says this and not the agent, in plain words. It
	// has to look other than what the agent says.
	System bool
	// File is all there is to the message, when it is not nil.
	File *Upload
}

// Answer is what came of sending a message.
type Answer struct {
	Outcome Outcome
	// ID is the platform's own for a message that was sent.
	ID string
	// Sent is what the account calls the sticker now that was sent, for Upload.Sent.
	Sent string
	// Astray says what of a message that was sent did not arrive as it was meant: a sticker
	// that became a file, or the ids of the custom emoji that became plain ones.
	Astray Astray
	// Reason is why it was refused, and Detail what the platform said.
	Reason, Detail string
	// After is how long to wait at least before it is tried again.
	After time.Duration
	// Cursor is what Connection.Cursor is to be while there is none: on some
	// platforms a chat has an id that is only known once something was sent.
	Cursor string
	// Moved is the id that the group has now: nothing was sent, and with that it is to be
	// tried again. The outcome is NotNow then.
	Moved string
}

// Astray is what became something else on its way.
type Astray struct {
	Sticker bool
	Emoji   []string
}

// Outcome is how sending a message ended.
type Outcome int

const (
	// Unknown means that it may have arrived or not.
	Unknown Outcome = iota
	Sent
	// Refused means that it did not arrive and never will.
	Refused
	// NotNow means that it did not arrive, but may later.
	NotNow
)

// Why something an agent said did not arrive.
const (
	// ReasonBlocked means that the user does not let the account write to them,
	// or is not there any more.
	ReasonBlocked = "blocked"
	// ReasonRejected means that the platform did not want it, for what Detail
	// says.
	ReasonRejected = "rejected"
	// ReasonUnknown means that it was sent, but nobody knows whether it arrived.
	ReasonUnknown = "unknown"
	// ReasonLate means that it could not be sent for as long as is tried.
	ReasonLate = "late"
	// These mean that nobody was paired any more, or that the account was gone,
	// before it was sent.
	ReasonUnpaired     = "unpaired"
	ReasonDisconnected = "disconnected"
	// ReasonUnallowed means that the account may not send files, or not put reactions on
	// messages.
	ReasonUnallowed = "unallowed"
	// ReasonNoVoice means that whoever it was for lets nobody send them voice messages, or
	// not this account.
	ReasonNoVoice = "no_voice"
	// ReasonGone means that the file is not in the storage any more.
	ReasonGone = "gone"
	// ReasonOriginal means that it was a reply, and that what it is a reply to is not
	// there any more. ReasonNeeds means that it was to follow a reply that was refused.
	ReasonOriginal = "original"
	ReasonNeeds    = "needs"
	// ReasonEmoji means that the platform does not take this emoji on this message.
	ReasonEmoji = "emoji"
	// ReasonReplaced means that a reaction was not sent, since the agent has put another one
	// in its place before that.
	ReasonReplaced = "replaced"
	// ReasonShut means that the user no longer lets somebody talk with the agent.
	ReasonShut = rooms.ReasonShut
)

// Trouble is what keeps an account from receiving. Any other error means that
// the platform cannot be reached.
type Trouble struct {
	// Problem is one of the constants below.
	Problem string
	// Detail is what the platform said, without anything that is secret.
	Detail string
}

func (t *Trouble) Error() string { return "messaging: " + t.Problem + ": " + t.Detail }

const (
	// ProblemRefused means that the credential is not valid, or not any more.
	ProblemRefused = "refused"
	// ProblemElsewhere means that another program receives with the same
	// credential, and ProblemDiverted that the platform hands all to another
	// address.
	ProblemElsewhere = "elsewhere"
	ProblemDiverted  = "diverted"
	// ProblemDisabled means that the account was switched off on the platform, and
	// ProblemUnapproved that somebody there, such as the administrator of the
	// user's organisation, has yet to allow it.
	ProblemDisabled   = "disabled"
	ProblemUnapproved = "unapproved"
	// ProblemAway means that the platform cannot be reached.
	ProblemAway = "away"
)

// ErrNone means that there is no such agent, or that it has no account on the
// platform.
var ErrNone = errors.New("there is no such account")

// TakenError means that another agent has the account already.
type TakenError struct{ Agent string }

func (e *TakenError) Error() string { return "agent " + e.Agent + " has this account already" }

// Options configures a Service.
type Options struct {
	Pool  *pgxpool.Pool
	Vault *vault.Vault
	Clock clock.Clock
	Log   *slog.Logger
	Bell  *bell.Bell
	Files *files.Store
	// Speech turns voice messages into words.
	Speech *speech.Service
	// Presence knows whether the user is at the web.
	Presence *presence.Service
	// PublicURL is where the user's browser finds the Web UI; empty when nobody said.
	PublicURL string
	// Notices are told of what did not get here; nil when nobody keeps any.
	Notices *notices.Box
	// Adapters are those there are, by the platform's name in the database.
	Adapters map[string]Adapter
}

// Service keeps the agents' accounts and carries what is said.
type Service struct {
	Options
	mu       sync.Mutex
	revision int64
}

// New returns a service.
func New(o Options) *Service { return &Service{Options: o, revision: o.Clock.Now().UnixMilli()} }

// Revision is another number whenever something about the accounts changed, or
// about what was sent.
func (s *Service) Revision() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revision
}

// Changed has the pages ask again what there is about accounts. An adapter calls it
// when something changed in how one is being connected.
func (s *Service) Changed() {
	s.mu.Lock()
	s.revision++
	s.mu.Unlock()
	s.Bell.Ring()
}

// write runs fn in a transaction that holds the installation: what is said, and
// who can hear it where, changes one after another.
func (s *Service) write(ctx context.Context, fn func(tx pgx.Tx, q *dbq.Queries) error) error {
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		return fn(tx, q)
	})
	if err == nil {
		s.Changed()
	}
	return err
}
