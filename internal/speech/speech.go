// Package speech turns what the user says aloud into words, with the services they
// have chosen for that (internal/models), one after another until one does it. Nothing
// of a recording is kept here: one that a page sends lies in a file without a name for
// as long as it takes, since a second service may have to read it again. Neither a
// recording nor its words are ever logged.
package speech

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/calls"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
)

const (
	// forAll is how long all attempts for one recording may take together: the user
	// waits for it, and so does what was written after a voice message.
	forAll = time.Minute
	// pause is how long to wait before the second round for a voice message.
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
	// Access is what it takes to call a provider, and Models are those to ask, in this
	// order; without any nothing is transcribed.
	Access func(ctx context.Context, provider string) (llm.Access, error)
	Models func(ctx context.Context) ([]llm.Target, error)
	// Dir is where a page's recording lies while it is transcribed; empty for the
	// machine's own directory for such files, which not every container has.
	Dir string
	// Within is how long all attempts for a recording may take; 0 for a minute.
	Within time.Duration
}

// Service asks for the words.
type Service struct {
	Options
	client *llm.Client
}

// New returns a service.
func New(o Options) *Service {
	o.Within = cmp.Or(o.Within, forAll)
	return &Service{Options: o, client: llm.NewClient(o.Access, o.Log)}
}

// Recording is somebody speaking.
type Recording struct {
	// Size is how many bytes it has.
	Size int64
	// Open reads it from its beginning.
	Open func(ctx context.Context) (io.ReadCloser, error)
}

// Hear asks for the words of a recording that a page made, which can be opened only once.
// Without any, nobody speaks in it. around are the conversation it is for, or the
// agents: what these are called goes along, for the spelling. An error is an *llm.Error,
// ErrTooLong or ErrUnknown where it is about the recording or a service; one of the kind
// llm.KindNotConnected without a provider means that no service is there.
func (s *Service) Hear(ctx context.Context, r Recording, around ...uuid.UUID) (string, error) {
	list, err := s.models(ctx)
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(list, func(t llm.Target) bool { return r.Size <= t.MaxRecording() }) {
		return "", ErrTooLong
	}
	r, done, err := s.keep(ctx, r)
	if err != nil {
		return "", err
	}
	defer done()
	limited, cancel := context.WithTimeout(ctx, s.Within)
	defer cancel()
	words, _, err := s.round(limited, list, r, around)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return "", &llm.Error{Kind: llm.KindUnavailable, Err: errors.New("no answer in time")}
	}
	return words, err
}

// keep reads a recording to its end into a file that has no name any more, so that it is
// gone with this process whatever happens.
func (s *Service) keep(ctx context.Context, r Recording) (Recording, func(), error) {
	from, err := r.Open(ctx)
	if err != nil {
		return Recording{}, nil, lost(ctx, err)
	}
	defer func() { _ = from.Close() }()
	f, err := os.CreateTemp(s.Dir, "recording-*")
	if err != nil {
		return Recording{}, nil, fmt.Errorf("a file for a recording: %w", err)
	}
	if err := os.Remove(f.Name()); err != nil {
		_ = f.Close()
		return Recording{}, nil, fmt.Errorf("a file for a recording: %w", err)
	}
	n, err := io.Copy(f, io.LimitReader(from, r.Size))
	if err == nil && n < r.Size {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		_ = f.Close()
		return Recording{}, nil, lost(ctx, err)
	}
	return Recording{Size: r.Size, Open: func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(io.NewSectionReader(f, 0, r.Size)), nil
	}}, func() { _ = f.Close() }, nil
}

// Message asks for the words of a voice message, and once more those services whose
// trouble may pass by itself, when none has done it. It returns what became of it, as
// events.File has it: an error only means that ctx has ended.
func (s *Service) Message(ctx context.Context, r Recording, around uuid.UUID) (words, became string, err error) {
	limited, cancel := context.WithTimeout(ctx, s.Within)
	defer cancel()
	list, err := s.models(limited)
	if err == nil {
		var again []llm.Target
		words, again, err = s.round(limited, list, r, []uuid.UUID{around})
		if len(again) > 0 && clock.Sleep(limited, s.Clock, pause) == nil {
			var second error
			if words, _, second = s.round(limited, again, r, []uuid.UUID{around}); second == nil || again[0].Same(list[0]) {
				err = second
			}
		}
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
	case errors.Is(err, context.DeadlineExceeded), limited.Err() != nil:
		return "", events.VoiceLate, nil
	case known && !errors.Is(err, errLost): // which has the service's error in it
		return "", string(e.Kind), nil
	}
	return "", events.VoiceFailed, nil
}

func (s *Service) models(ctx context.Context) ([]llm.Target, error) {
	list, err := s.Models(ctx)
	if err == nil && len(list) == 0 {
		err = &llm.Error{Kind: llm.KindNotConnected}
	}
	return list, err
}

// round asks one model after another until one has the words, or hears that there are
// none. What there is of ctx is shared among them: each has an even part of what is left
// when its turn comes, so that one that never answers leaves time for the others.
//
// When none does, the error is that of the first, which is the one the user wants;
// that a recording is too long only where it is for all. again are those that may do it
// in a moment.
func (s *Service) round(ctx context.Context, list []llm.Target, r Recording, around []uuid.UUID) (words string, again []llm.Target, err error) {
	names, err := dbq.New(s.Pool).NamesAround(ctx, around)
	if err != nil {
		return "", nil, fmt.Errorf("names to go with a recording: %w", err)
	}
	for i, t := range list {
		until, _ := ctx.Deadline()
		part := time.Until(until) / time.Duration(len(list)-i) //nolint:forbidigo // of a deadline
		limited, cancel := context.WithTimeout(ctx, part)
		words, failed := s.ask(limited, t, r, plain(names))
		if failed == nil {
			cancel()
			return words, nil, nil
		}
		if limited.Err() != nil && ctx.Err() == nil && !errors.Is(failed, errLost) {
			failed = context.DeadlineExceeded
		}
		cancel()
		if errors.Is(ctx.Err(), context.Canceled) {
			return "", nil, ctx.Err()
		}
		s.warn(t, failed)
		if err == nil || errors.Is(err, ErrTooLong) {
			err = failed
		}
		if errors.Is(failed, ErrUnknown) { // nor is it one for anybody else
			return "", nil, failed
		}
		if errors.Is(failed, errLost) { // which is not the model's doing
			return "", list[i:], failed
		}
		if ctx.Err() != nil { // no time is left for the others
			return "", nil, err
		}
		if e, ok := errors.AsType[*llm.Error](failed); ok && e.Retryable() {
			again = append(again, t)
		}
	}
	return "", again, err
}

// warn logs why a model did not do it. What a service says of that may have words of
// the user's in it.
func (s *Service) warn(t llm.Target, err error) {
	kind, status := "", 0
	if e, ok := errors.AsType[*llm.Error](err); ok {
		kind, status = string(e.Kind), e.Status
	}
	s.Log.Warn("a recording was not transcribed", "model", t.String(), "kind", kind, "status", status,
		"late", errors.Is(err, context.DeadlineExceeded), "too_long", errors.Is(err, ErrTooLong), "unread", errors.Is(err, errLost))
}

func (s *Service) ask(ctx context.Context, t llm.Target, r Recording, names []string) (string, error) {
	if r.Size > t.MaxRecording() {
		return "", ErrTooLong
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
	heard, err := calls.Do(ctx, calls.Store{Pool: s.Pool, Clock: s.Clock, Log: s.Log}, calls.Call{Purpose: calls.Hear, Model: t},
		func() (llm.Transcript, calls.Outcome, error) {
			// Without any words nobody spoke, and that is an answer, too.
			heard, err := s.client.Transcribe(ctx, t, llm.Recording{Type: kind, Size: r.Size, Data: io.MultiReader(bytes.NewReader(head), from)}, names)
			if err != nil && from.failed.Load() {
				err = lost(ctx, err) // which is not the service's doing
			}
			return heard, calls.Outcome{Usage: heard.Usage}, err
		})
	return events.Clean(heard.Text), err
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
