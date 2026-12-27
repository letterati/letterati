package im

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/speech"
)

const (
	// stall is for how long nothing of a file may move until its transfer ends. How
	// long all of it takes is no matter.
	stall = time.Minute
	// fetchFor is for how long a file is tried again that cannot be fetched: what
	// came after it waits.
	fetchFor = 2 * time.Minute
)

var errStalled = errors.New("nothing of the file moved any more")

// fetch takes in the files of a message, unless nobody wants it: nobody is paired, or
// it was heard before. Of somebody who is not the user nothing is fetched unless they may
// talk with the agent.
func (s *Service) fetch(ctx context.Context, log *slog.Logger, from source, m Incoming) (out taken, wanted bool, err error) {
	q, r := dbq.New(s.Pool), from.r
	now, err := q.IMAccount(ctx, r.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, false, errGone
	}
	if err != nil || now.PeerID == nil {
		return out, false, err
	}
	out.Incoming = m
	if m.In != nil {
		return s.fetchInGroup(ctx, log, q, source{from.adapter, from.c, now}, out)
	}
	if heard, err := q.HeardOnIM(ctx, keyOf(r, m.ID)); err != nil || heard {
		return out, false, err
	}
	if *now.PeerID != m.From.ID {
		return s.fetchExternal(ctx, log, q, from, out)
	}
	if a, err := q.AgentOnIM(ctx, r.AgentID); err != nil {
		return out, false, err
	} else if a.GoodbyeAt != nil {
		if len(m.Files) > 0 {
			out.instead = sayLost // which is said only if they have met again by the time it is heard
		}
		return out, true, nil
	}
	if len(m.Files) > events.MaxFiles {
		out.instead = sayTooBig
		return out, true, nil
	}
	for _, f := range m.Files {
		// Those that are here already are cleared away when one is not, as any that nobody sent.
		if out.instead, err = s.add(ctx, log, from, &out, f); err != nil {
			return out, false, err
		}
		if out.instead != "" {
			return out, true, nil
		}
	}
	out.emoji = s.pictures(ctx, log, from, m.Text)
	if len(m.Files) == 1 && m.Files[0].Voice && len(out.files) == 1 {
		home, err := q.MainConversation(ctx, r.AgentID)
		if err != nil {
			return out, false, err
		}
		return s.listen(ctx, out, home)
	}
	return out, true, nil
}

// listen has a voice message turned into words, which are what was said. When that does
// not work the message is still one, and says why it has no words. The names that may
// come up are those of the conversation it is for.
func (s *Service) listen(ctx context.Context, m taken, conversation uuid.UUID) (taken, bool, error) {
	file, err := s.Files.Get(ctx, m.files[0])
	if err != nil {
		return m, false, err
	}
	words, became, err := s.Speech.Message(ctx, speech.Recording{Size: file.Size, Open: func(ctx context.Context) (io.ReadCloser, error) {
		return s.Files.Open(ctx, file.ID)
	}}, conversation)
	if err != nil {
		return m, false, err
	}
	// Whatever is written below it on the platform comes after what was said.
	m.voice, m.written, m.Text = became, m.Text, strings.TrimSpace(words+"\n\n"+m.Text)
	return m, true, nil
}

// fetchOne takes in a file. When it does not get here it returns what to tell the
// user; its error means that the account does not go on.
func (s *Service) fetchOne(ctx context.Context, log *slog.Logger, f Attachment) (id uuid.UUID, instead string, err error) {
	var since time.Time
	for wait := firstWait; ; wait *= 2 {
		got, moved, err := s.try(ctx, f)
		switch {
		case err == nil:
			return got.ID, "", nil
		case ctx.Err() != nil:
			return uuid.Nil, "", ctx.Err()
		case errors.Is(err, ErrTooBig):
			return uuid.Nil, sayTooBig, nil
		case errors.Is(err, files.ErrTooBig):
			return uuid.Nil, sayTooBigHere, nil
		}
		log.Warn("a file from a platform could not be fetched", "err", err)
		if since.IsZero() {
			since = moved
		}
		left := fetchFor - s.Clock.Now().Sub(since)
		if errors.Is(err, ErrNoFile) || left <= 0 {
			return uuid.Nil, sayLost, nil
		}
		if err := clock.Sleep(ctx, s.Clock, min(wait, left)); err != nil {
			return uuid.Nil, "", err
		}
	}
}

// try fetches a file once. moved is when something of it did last.
func (s *Service) try(ctx context.Context, f Attachment) (got events.File, moved time.Time, err error) {
	ctx, t := s.transfer(ctx, nil)
	defer t.end()
	defer func() {
		if err != nil && errors.Is(context.Cause(ctx), errStalled) {
			err = errStalled
		}
		_, moved = t.state()
	}()
	body, size, err := f.Open(ctx)
	if err != nil {
		return got, moved, err
	}
	defer func() { _ = body.Close() }()
	// What the storage does with it between two reads is no matter of the
	// platform's.
	t.pauses = true
	from, name := bufio.NewReaderSize(t.over(body), 512), f.Name
	if name == "" {
		head, err := from.Peek(512) // as many as http.DetectContentType looks at
		if err != nil && !errors.Is(err, io.EOF) {
			return got, moved, err
		}
		name = plain[http.DetectContentType(head)]
	}
	var still io.Reader
	if f.Still != nil {
		// Without it the file is still one that moves.
		if picture, _, err := f.Still(ctx); err == nil {
			defer func() { _ = picture.Close() }()
			still = t.over(picture)
		}
	}
	got, err = s.Files.TakeMoving(ctx, name, size, from, still)
	return got, moved, err
}

// plain is what a file is called that has no name, by what is in it. Any other is
// only called a file.
var plain = map[string]string{
	"image/jpeg": "picture.jpg", "image/png": "picture.png", "image/gif": "picture.gif", "image/webp": "picture.webp",
	"video/mp4": "video.mp4", "application/ogg": "audio.ogg", "audio/mpeg": "audio.mp3",
}

// sendFile sends a message that is a file. When the core stops, or the account
// gets another credential, one that is still on its way is broken off: it did not
// arrive, and may take long.
func (s *Service) sendFile(ctx context.Context, stopping <-chan struct{}, adapter Adapter, c Connection, m Outgoing, o dbq.ImOutgoing) Answer {
	q := dbq.New(s.Pool)
	row, err := q.GetFile(ctx, *o.FileID)
	if err != nil {
		return Answer{Outcome: NotNow}
	}
	file, before := events.FileOf(row), ""
	is, _, err := fileOf(ctx, q, o)
	if err != nil {
		return Answer{Outcome: NotNow}
	}
	file.Sticker, file.Voice, file.Length = is.Sticker, is.Voice, is.Length
	if file.Sticker != nil && o.AccountID != nil {
		if before, err = q.StickerFile(ctx, dbq.StickerFileParams{AccountID: *o.AccountID, FileID: row.ID}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Answer{Outcome: NotNow}
		}
	}
	ctx, t := s.transfer(ctx, stopping)
	defer t.end()
	gone := false
	m.File = &Upload{File: file, Sent: before, Open: func(ctx context.Context) (io.ReadCloser, error) {
		body, err := s.Files.Open(ctx, row.ID)
		if err != nil {
			gone = errors.Is(err, files.ErrNone)
			return nil, err
		}
		t.begin(row.Size)
		return struct {
			io.Reader
			io.Closer
		}{t.over(body), body}, nil
	}}
	answer := adapter.Send(ctx, c, m)
	if file.Sticker != nil && answer.Outcome == Sent && answer.Sent != "" && answer.Sent != before && o.AccountID != nil {
		// Forgotten, it is uploaded again.
		_ = q.KnowStickerFile(ctx, dbq.KnowStickerFileParams{AccountID: *o.AccountID, FileID: row.ID, PlatformID: answer.Sent})
	}
	if gone && answer.Outcome == NotNow {
		return Answer{Outcome: Refused, Reason: ReasonGone}
	}
	return answer
}

// transfer watches over a file on its way.
type transfer struct {
	clock clock.Clock
	end   func()
	// pauses says that only reading counts, and not what is done in between.
	pauses bool

	mu     sync.Mutex
	moved  time.Time
	paused bool
	left   int64 // of what is read
}

// transfer returns a context that ends when the file does not move for too long,
// and also when stopping is closed, unless all of the file has been read by then.
func (s *Service) transfer(ctx context.Context, stopping <-chan struct{}) (context.Context, *transfer) {
	ctx, cancel := context.WithCancelCause(ctx)
	t := &transfer{clock: s.Clock, end: func() { cancel(nil) }, moved: s.Clock.Now(), left: 1}
	go func() {
		for {
			wait, _ := t.state()
			if wait <= 0 {
				cancel(errStalled)
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-stopping:
				if stopping = nil; t.unread() {
					cancel(context.Canceled)
				}
			case <-s.Clock.After(wait):
			}
		}
	}()
	return ctx, t
}

// state is how long nothing may move from now on, and when something did last.
func (t *transfer) state() (time.Duration, time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.paused {
		return stall, t.moved
	}
	return stall - t.clock.Now().Sub(t.moved), t.moved
}

func (t *transfer) begin(size int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.moved, t.left = t.clock.Now(), size
}

func (t *transfer) unread() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.left > 0
}

func (t *transfer) over(r io.Reader) io.Reader { return watched{r, t} }

type watched struct {
	io.Reader
	t *transfer
}

func (w watched) Read(p []byte) (int, error) {
	w.t.mark(0, false)
	n, err := w.Reader.Read(p)
	w.t.mark(n, true)
	return n, err
}

// mark notes that reading begins or is over.
func (t *transfer) mark(n int, over bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !over || n > 0 {
		t.moved = t.clock.Now()
	}
	t.left -= int64(n)
	t.paused = over && t.pauses
}
