// Package bell tells whoever waits that something changed in the database.
// It does not say what: the listener reads what it needs again, so a ring
// that is missed while reading costs nothing.
package bell

import "sync"

// Bell rings for everybody at once. The zero value is ready.
type Bell struct {
	mu sync.Mutex
	ch chan struct{}
}

// Ring wakes everybody who listens. Call it after the commit.
func (b *Bell) Ring() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ch != nil {
		close(b.ch)
		b.ch = nil
	}
}

// Next returns a channel that closes with the next ring. Take it before
// reading, or a change right after the reading goes unheard.
func (b *Bell) Next() <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ch == nil {
		b.ch = make(chan struct{})
	}
	return b.ch
}
