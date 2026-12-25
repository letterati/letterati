// Package speech turns what the user says aloud into words, with the service they
// have chosen for that (internal/models). A recording goes through as a stream:
// nothing of it is kept here, and neither it nor its words are ever logged.
package speech

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
)

const (
	// forMessage is how long a voice message may take, all attempts together: what
	// was written after it waits.
	forMessage = time.Minute
	// forPage is how long a page may wait. Sending the recording is part of that.
	forPage = 3 * time.Minute
	// pause is how long to wait before the second attempt.
	pause = 2 * time.Second
	// maxWords is how many characters may come of a voice message, so that it is no
	// longer than a message may be with what is written along with it.
	maxWords = 40_000
)

var (
	// ErrTooLong means that a recording is bigger than the service takes.
	ErrTooLong = errors.New("the recording is too long to be transcribed")
	// ErrUnknown means that something is no recording of a kind that is known.
	ErrUnknown = errors.New("this is no recording that can be transcribed")
	// errLost means that the recording itself could not be read to its end.
	errLost = errors.New("the recording could not be read")
)

// Options configures a Service.
type Options struct {
	Pool  *pgxpool.Pool
	Clock clock.Clock
	Log   *slog.Logger
	// Access is what it takes to call a provider, and Target the model to ask, with
	// no Provider when there is none.
	Access func(ctx context.Context, provider string) (llm.Access, error)
	Target func(ctx context.Context) (llm.Target, error)
	// Within is how long a voice message may take; 0 for a minute.
	Within time.Duration
}

// Service asks for the words.
type Service struct {
	Options
	client *llm.Client
}

// New returns a service.
func New(o Options) *Service {
	o.Within = cmp.Or(o.Within, forMessage)
	return &Service{Options: o, client: llm.NewClient(o.Access, o.Log)}
}

// Recording is somebody speaking.
type Recording struct {
	// Size is how many bytes it has.
	Size int64
	// Open reads it from its beginning.
	Open func(ctx context.Context) (io.ReadCloser, error)
}

// Hear asks once for the words of a recording that a page made. Without any, nobody
// speaks in it. around are the conversation it is for, or the agents: what these are
// called goes along, for the spelling. An error is an *llm.Error, ErrTooLong or
// ErrUnknown where it is about the recording or the service; one of the kind
// llm.KindNotConnected without a provider means that no service is there.
func (s *Service) Hear(ctx context.Context, r Recording, around ...uuid.UUID) (string, error) {
	limited, cancel := context.WithTimeout(ctx, forPage)
	defer cancel()
	words, err := s.once(limited, r, around)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return "", &llm.Error{Kind: llm.KindUnavailable, Err: errors.New("no answer in time")}
	}
	return words, err
}

// Message asks for the words of a voice message, and a second time when what was in
// the way passes by itself. It returns what became of it, as events.File has it: an
// error only means that ctx has ended.
func (s *Service) Message(ctx context.Context, r Recording, around uuid.UUID) (words, became string, err error) {
	limited, cancel := context.WithTimeout(ctx, s.Within)
	defer cancel()
	words, err = s.once(limited, r, []uuid.UUID{around})
	if passes(err) && clock.Sleep(limited, s.Clock, pause) == nil {
		words, err = s.once(limited, r, []uuid.UUID{around})
	}
	switch e, known := errors.AsType[*llm.Error](err); {
	case ctx.Err() != nil:
		return "", "", ctx.Err()
	case err == nil && words == "":
		return "", events.VoiceSilent, nil
	case err == nil && utf8.RuneCountInString(words) <= maxWords:
		return words, events.VoiceHeard, nil
	case err == nil, errors.Is(err, ErrTooLong):
		return "", events.VoiceLong, nil
	case limited.Err() != nil:
		return "", events.VoiceLate, nil
	case known && !errors.Is(err, errLost): // which has the service's error in it
		return "", string(e.Kind), nil
	}
	return "", events.VoiceFailed, nil
}

func passes(err error) bool {
	e, ok := errors.AsType[*llm.Error](err)
	return ok && e.Retryable() || errors.Is(err, errLost)
}

func (s *Service) once(ctx context.Context, r Recording, around []uuid.UUID) (string, error) {
	t, err := s.Target(ctx)
	if err != nil {
		return "", err
	}
	if t.Provider == "" {
		return "", &llm.Error{Kind: llm.KindNotConnected}
	}
	words, err := s.ask(ctx, t, r, around)
	if err != nil && !errors.Is(err, context.Canceled) {
		// What a service says of it may have words of the user's in it.
		kind, status := "", 0
		if e, ok := errors.AsType[*llm.Error](err); ok {
			kind, status = string(e.Kind), e.Status
		}
		s.Log.Warn("a recording was not transcribed", "model", t.String(), "kind", kind, "status", status,
			"late", errors.Is(err, context.DeadlineExceeded), "too_long", errors.Is(err, ErrTooLong), "unread", errors.Is(err, errLost))
	}
	return words, err
}

func (s *Service) ask(ctx context.Context, t llm.Target, r Recording, around []uuid.UUID) (string, error) {
	if r.Size > t.MaxRecording() {
		return "", ErrTooLong
	}
	names, err := dbq.New(s.Pool).NamesAround(ctx, around)
	if err != nil {
		return "", fmt.Errorf("names to go with a recording: %w", err)
	}
	body, err := r.Open(ctx)
	if err != nil {
		return "", lost(ctx, err)
	}
	defer func() { _ = body.Close() }()
	from := &source{Reader: body}
	head := make([]byte, 12)
	_, err = io.ReadFull(from, head)
	if from.failed.Load() {
		return "", lost(ctx, err)
	}
	kind := kindOf(head)
	if err != nil || kind == "" { // it ends before that, or is something else
		return "", ErrUnknown
	}
	words, err := s.client.Transcribe(ctx, t, llm.Recording{Type: kind, Size: r.Size, Data: io.MultiReader(bytes.NewReader(head), from)}, plain(names))
	if err != nil && from.failed.Load() {
		return "", lost(ctx, err) // which is not the service's doing
	}
	return events.Clean(words), err
}

func lost(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("%w: %w", errLost, err)
}

// source remembers whether reading the recording failed.
type source struct {
	io.Reader
	failed atomic.Bool
}

func (s *source) Read(p []byte) (int, error) {
	n, err := s.Reader.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		s.failed.Store(true)
	}
	return n, err
}

// kindOf is what a recording is by its first twelve bytes, whatever it is called.
// http.DetectContentType does not know each MP4 and MP3 that is one.
func kindOf(head []byte) string {
	switch {
	case bytes.HasPrefix(head, []byte("OggS")):
		return "audio/ogg"
	case bytes.HasPrefix(head, []byte("\x1a\x45\xdf\xa3")):
		return "audio/webm"
	case bytes.Equal(head[4:8], []byte("ftyp")):
		return "audio/mp4"
	case bytes.HasPrefix(head, []byte("ID3")), head[0] == 0xff && head[1]&0xe6 == 0xe2: // a frame of layer III
		return "audio/mpeg"
	}
	return ""
}

// plain takes out what some services refuse in a name.
func plain(names []string) []string {
	var out []string
	for _, n := range names {
		n = strings.Join(strings.FieldsFunc(n, func(r rune) bool {
			return unicode.IsSpace(r) || unicode.IsControl(r) || r == '<' || r == '>'
		}), " ")
		if n != "" {
			out = append(out, n)
		}
	}
	return out
}
