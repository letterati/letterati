package codingagent

import (
	"bytes"
	"context"
	"sync"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/space"
)

const (
	// maxLine is the longest line that is read, and maxWaiting about how much
	// is read ahead of what has been dealt with.
	maxLine    = 64 << 20
	maxWaiting = 4 << 20
)

// printed is a line of a program's output, without its end.
type printed struct {
	text []byte
	// skipped says that it was too long; text is empty then.
	skipped bool
	// end is the offset right behind it.
	end int64
}

// reader follows what a program prints and cuts it into lines.
type reader struct {
	// ready has something in it when there is something new.
	ready chan struct{}
	stop  context.CancelFunc
	done  chan struct{}

	mu    sync.Mutex
	lines []printed
	size  int
	// taken has something in it when there is room again.
	taken chan struct{}
	over  *ending

	// These are the following goroutine's own.
	part   []byte
	skip   bool
	offset int64
}

// ending is how the following came to its end: with the process's, unless
// there is an error.
type ending struct {
	process space.Process
	err     error
}

// read follows a process from an offset that is the beginning of a line.
func read(ctx context.Context, as space.Agent, in uuid.UUID, process string, offset int64) *reader {
	ctx, cancel := context.WithCancel(ctx)
	r := &reader{ready: make(chan struct{}, 1), taken: make(chan struct{}, 1), stop: cancel, done: make(chan struct{}), offset: offset}
	go func() {
		defer close(r.done)
		end, err := as.Follow(ctx, in, process, offset, func(data []byte) error { return r.add(ctx, data) })
		r.mu.Lock()
		if err == nil && len(r.part) > 0 { // the last line has no end
			r.lines = append(r.lines, printed{text: r.part, end: r.offset})
		}
		r.over = &ending{end, err}
		r.mu.Unlock()
		tick(r.ready)
	}()
	return r
}

func tick(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// close ends the following, and waits for that.
func (r *reader) close() {
	r.stop()
	<-r.done
}

// add takes the next piece of the output, whose lines may begin and end
// anywhere.
func (r *reader) add(ctx context.Context, data []byte) error {
	for len(data) > 0 {
		piece, rest, whole := bytes.Cut(data, []byte{'\n'})
		data = rest
		r.offset += int64(len(piece))
		if r.skip = r.skip || len(r.part)+len(piece) > maxLine; r.skip {
			r.part = nil
		} else {
			r.part = append(r.part, piece...)
		}
		if !whole {
			break
		}
		r.offset++
		if err := r.put(ctx, printed{text: r.part, skipped: r.skip, end: r.offset}); err != nil {
			return err
		}
		r.part, r.skip = nil, false
	}
	return nil
}

func (r *reader) put(ctx context.Context, l printed) error {
	for {
		r.mu.Lock()
		if r.size == 0 || r.size+len(l.text) <= maxWaiting {
			r.lines, r.size = append(r.lines, l), r.size+len(l.text)
			r.mu.Unlock()
			tick(r.ready)
			return nil
		}
		r.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-r.taken:
		}
	}
}

// take returns the lines there are, and how it ended once they are the last.
func (r *reader) take() ([]printed, *ending) {
	r.mu.Lock()
	defer r.mu.Unlock()
	lines := r.lines
	r.lines, r.size = nil, 0
	tick(r.taken)
	return lines, r.over
}
