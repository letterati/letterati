package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	spacev1 "github.com/letterati/letterati/rpc/letterati/space/v1"
)

// An event is a file from the moment a program leaves it until the core has it, or
// refuses it. So none is lost while the core is away, the line is broken or the
// daemon is replaced: the command needs neither to leave one.

const (
	// MaxEvent is the longest text of one event, in bytes.
	MaxEvent = 16 << 10
	// MaxWaiting is how many events may lie on one machine, for all agents there.
	MaxWaiting = 100
	// maxEventFile is more than such an event takes: JSON writes some bytes as six.
	maxEventFile = 8 * MaxEvent
	// eventPause is how long an event waits to be seen here at most.
	eventPause = 300 * time.Millisecond
	// verdictWait is how long the command waits to hear whether the core refuses.
	verdictWait = 5 * time.Second
	// keepRefusal is how long it is kept why an event was refused, for a command
	// that has long stopped waiting to hear it.
	keepRefusal = time.Hour
)

const (
	eventSuffix   = ".json"
	refusalSuffix = ".refused"
	newEvent      = ".new-"
)

// eventFile is an event as the command leaves it. Its name is the event's id.
type eventFile struct {
	OccurredAt   time.Time `json:"occurred_at"`
	Text         string    `json:"text"`
	Agent        string    `json:"agent,omitempty"`
	Conversation string    `json:"conversation,omitempty"`
}

func (l layout) events() string { return filepath.Join(l.root, "events") }

// event is an event's file, and refusal the one that says why the agent does not
// get it. The id has passed idPattern.
func (l layout) event(id string) string   { return filepath.Join(l.events(), id+eventSuffix) }
func (l layout) refusal(id string) string { return filepath.Join(l.events(), id+refusalSuffix) }

// event is `letterati event`.
func (c *cli) event(args []string) int {
	args, ok := c.flags(c.set(), args)
	if !ok {
		return exitNotDone
	}
	text := strings.Join(args, " ")
	if len(args) == 0 {
		b, err := io.ReadAll(io.LimitReader(c.in, MaxEvent+1))
		if err != nil {
			return c.refuse("event_unread", err.Error())
		}
		text = string(b)
	}
	if len(text) > MaxEvent {
		return c.refuse("event_long", "")
	}
	text = strings.TrimSpace(strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", ""), "\uFFFD"))
	if text == "" {
		return c.refuse("event_empty", "")
	}
	waiting, err := c.l.waiting()
	if err != nil {
		return c.refuse("event_not_kept", err.Error())
	}
	if waiting >= MaxWaiting {
		return c.refuse("event_many", "")
	}
	id, err := c.l.leave(eventFile{OccurredAt: time.Now(), Text: text, Agent: c.Agent, Conversation: c.Conversation})
	if err != nil {
		return c.refuse("event_not_kept", err.Error())
	}
	for deadline := time.Now().Add(verdictWait); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(c.l.event(id)); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		// A refusal is written before the event goes.
		why, err := os.ReadFile(c.l.refusal(id))
		if err != nil {
			return exitDone
		}
		_ = os.Remove(c.l.refusal(id))
		c.print(c.err, Command+": "+string(why))
		return exitNotDone
	}
	c.print(c.err, Command+": "+c.say("event_kept"))
	return exitDone
}

// waiting counts the events that the core does not have yet.
func (l layout) waiting() (n int, err error) {
	files, err := os.ReadDir(l.events())
	for _, f := range files {
		if strings.HasSuffix(f.Name(), eventSuffix) {
			n++
		}
	}
	return n, err
}

// leave writes an event down, whole or not at all, and returns its id. Ids sort by
// time. The directory is not made here: were this root, the daemon could not get in.
func (l layout) leave(e eventFile) (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(e)
	if err != nil {
		return "", err
	}
	tmp := filepath.Join(l.events(), newEvent+id.String())
	// The daemon has to read it whoever left it, and nobody else gets into the
	// directory.
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644) //nolint:gosec // see above
	if err != nil {
		return "", err
	}
	// Whatever umask the program has.
	if err := errors.Join(f.Chmod(0o644), writeAll(f, b), f.Close()); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, l.event(id.String())); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return id.String(), nil
}

func readEvent(path string) (eventFile, error) {
	var e eventFile
	// Looked at before it is opened: opening a pipe would wait for its writer.
	info, err := os.Lstat(path)
	if err != nil {
		return e, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxEventFile {
		return e, errors.New("not the file of an event")
	}
	if ok, err := readJSON(path, &e); err != nil || !ok {
		return e, errors.Join(err, errors.New("missing or broken"))
	}
	if strings.TrimSpace(e.Text) == "" || len(e.Text) > MaxEvent || !utf8.ValidString(e.Text+e.Agent+e.Conversation) {
		return e, errors.New("no text, or too much of it")
	}
	return e, nil
}

func (s *service) FollowEvents(ctx context.Context, _ *connect.Request[spacev1.FollowEventsRequest], stream *connect.ServerStream[spacev1.FollowEventsResponse]) error {
	// What lies there now does so before the core listens, and nothing that comes
	// after its call has returned is taken for that.
	files, err := os.ReadDir(s.l.events()) // by name, and so by time
	if err != nil {
		return err
	}
	// The core's call returns now, and not with the first event.
	if err := stream.Send(&spacev1.FollowEventsResponse{}); err != nil {
		return err
	}
	// known are those that were sent, or make no sense, as long as they lie there.
	known := map[string]bool{}
	for first := true; ; first = false {
		still := map[string]bool{}
		for _, f := range files {
			id, ok := strings.CutSuffix(f.Name(), eventSuffix)
			if !ok || !idPattern.MatchString(id) {
				continue
			}
			still[id] = true
			if known[id] {
				continue
			}
			e, err := readEvent(s.l.event(id))
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				// Why, but nothing of what is in it.
				s.log.Warn("an event cannot be read", "id", id)
				continue
			}
			if err := stream.Send(&spacev1.FollowEventsResponse{Event: &spacev1.ProgramEvent{
				Id: id, OccurredAt: timestamppb.New(e.OccurredAt), Text: e.Text, Agent: e.Agent, Conversation: e.Conversation, Kept: first,
			}}); err != nil {
				return err
			}
		}
		known = still
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(eventPause):
		}
		if files, err = os.ReadDir(s.l.events()); err != nil {
			return err
		}
	}
}

func (s *service) SettleEvent(_ context.Context, req *connect.Request[spacev1.SettleEventRequest]) (*connect.Response[spacev1.SettleEventResponse], error) {
	id := req.Msg.GetId()
	if !idPattern.MatchString(id) {
		return nil, invalid("event id %q", id)
	}
	if why := req.Msg.GetRefused(); why != "" {
		if _, err := os.Lstat(s.l.event(id)); err == nil {
			if err := os.WriteFile(s.l.refusal(id), []byte(why), 0o600); err != nil {
				return nil, fmt.Errorf("write down why an event is refused: %w", err)
			}
		}
	}
	if err := os.Remove(s.l.event(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return connect.NewResponse(&spacev1.SettleEventResponse{}), nil
}

// pruneEvents removes what commands have left that were killed, or did not wait. An
// event itself is never removed for its age.
func (s *service) pruneEvents() {
	files, err := os.ReadDir(s.l.events())
	if err != nil {
		s.log.Error("list the events", "err", err)
		return
	}
	for _, f := range files {
		if !strings.HasPrefix(f.Name(), newEvent) && !strings.HasSuffix(f.Name(), refusalSuffix) {
			continue
		}
		if info, err := f.Info(); err == nil && time.Since(info.ModTime()) > keepRefusal {
			_ = os.Remove(filepath.Join(s.l.events(), f.Name()))
		}
	}
}
